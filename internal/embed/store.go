package embed

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite" // registers the pure-Go "sqlite" driver
)

// Store keeps Claim embeddings on this machine, keyed by the hash of the
// text and the model id. Vectors are derived data: they are never synced
// with the Library, and a missing one is simply computed again.
type Store struct {
	db *sql.DB
}

// StorePath is the embedding cache file under the per-machine cache base.
func StorePath(cacheDir string) string {
	return filepath.Join(cacheDir, "alexandria", "embeddings.db")
}

// OpenStore opens (creating if needed) the store at path. A damaged file is
// replaced by an empty one: everything in it can be computed again.
func OpenStore(ctx context.Context, path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return nil, fmt.Errorf("embed: %w", err)
	}
	s, err := openStore(ctx, path)
	if err == nil {
		return s, nil
	}
	for _, suffix := range []string{"", "-wal", "-shm"} {
		_ = os.Remove(path + suffix)
	}
	return openStore(ctx, path)
}

func openStore(ctx context.Context, path string) (*Store, error) {
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
	if err != nil {
		return nil, fmt.Errorf("embed: open store: %w", err)
	}
	db.SetMaxOpenConns(1)
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS vectors (
		text_hash TEXT NOT NULL,
		model     TEXT NOT NULL,
		vec       BLOB NOT NULL,
		PRIMARY KEY (text_hash, model)
	)`); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("embed: open store: %w", err)
	}
	return &Store{db: db}, nil
}

// Close closes the store.
func (s *Store) Close() error { return s.db.Close() }

// TextHash is the key of a text in the store.
func TextHash(text string) string {
	h := sha256.Sum256([]byte(cleanText(text)))
	return hex.EncodeToString(h[:16])
}

// Get returns the vector of text under model, or false when it is missing.
func (s *Store) Get(ctx context.Context, model, text string) ([]float32, bool, error) {
	var blob []byte
	err := s.db.QueryRowContext(ctx, `SELECT vec FROM vectors WHERE text_hash = ? AND model = ?`, TextHash(text), model).Scan(&blob)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("embed: read vector: %w", err)
	}
	v, err := decodeVec(blob)
	if err != nil {
		return nil, false, nil //nolint:nilerr // a damaged vector is a missing one: it is computed again
	}
	return v, true, nil
}

// Put stores the vector of text under model.
func (s *Store) Put(ctx context.Context, model, text string, v []float32) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO vectors (text_hash, model, vec) VALUES (?, ?, ?)
		ON CONFLICT (text_hash, model) DO UPDATE SET vec = excluded.vec`, TextHash(text), model, encodeVec(v))
	if err != nil {
		return fmt.Errorf("embed: store vector: %w", err)
	}
	return nil
}

func encodeVec(v []float32) []byte {
	b := make([]byte, 4*len(v))
	for i, x := range v {
		binary.LittleEndian.PutUint32(b[4*i:], math.Float32bits(x))
	}
	return b
}

func decodeVec(b []byte) ([]float32, error) {
	if len(b) == 0 || len(b)%4 != 0 {
		return nil, errors.New("embed: damaged vector")
	}
	v := make([]float32, len(b)/4)
	for i := range v {
		v[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[4*i:]))
	}
	return v, nil
}
