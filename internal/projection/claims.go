package projection

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/us0p/alexandria-app/internal/claims"
	"github.com/us0p/alexandria-app/internal/eventlog"
	"github.com/us0p/alexandria-app/internal/library"
)

// Claims projects the claim events into two tables: claims (every Claim,
// Retired and superseded ones included) and claim_extractions (which Note
// versions went through extraction). It also follows renamed Notes in
// scan.applied, so a renamed Note keeps its Claims.
//
// Two devices can extract the same Note version before their logs sync.
// Events are applied in eventlog.Compare order, so the claim.note_extracted
// applied first for a version is its extraction, on every device and after
// any rebuild. Its ClaimIDs are the version's active Claims; every other
// Claim of the version is superseded (superseded_by names the winning
// event, with reason claims.SupersededDuplicate), whether it was applied
// before the winning record or after it. Later records of the version are
// ignored. A version is the same hash at the same path, or with the same
// Note id.
type Claims struct{}

// Name implements cache.Projector.
func (Claims) Name() string { return "claims" }

// Version implements cache.Projector.
func (Claims) Version() int { return 6 }

// Migrate implements cache.Projector.
func (Claims) Migrate(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `
	CREATE TABLE claims (
		id              TEXT PRIMARY KEY,
		note_path       TEXT NOT NULL,
		note_id         TEXT NOT NULL,
		note_hash       TEXT NOT NULL,
		text            TEXT NOT NULL,
		quote           TEXT NOT NULL,
		start_line      INTEGER NOT NULL,
		end_line        INTEGER NOT NULL,
		section         TEXT NOT NULL,
		prompt_version  INTEGER NOT NULL,
		model           TEXT NOT NULL,
		extracted_at_ns INTEGER NOT NULL,
		seq             INTEGER NOT NULL,
		retired_at_ns   INTEGER,
		retire_reason   TEXT,
		superseded_by   TEXT,
		supersede_reason TEXT,
		origin_hash     TEXT NOT NULL,
		retired_hash    TEXT,
		match_tier      TEXT,
		match_old       TEXT,
		match_similarity REAL,
		inherited_by    TEXT
	);
	CREATE INDEX claims_by_note ON claims (note_path, retired_at_ns);
	CREATE INDEX claims_by_version ON claims (note_hash);
	CREATE INDEX claims_by_origin ON claims (origin_hash);
	CREATE INDEX claims_by_superseder ON claims (superseded_by);
	CREATE TABLE claim_matches (
		claim_id       TEXT PRIMARY KEY,
		old_claim_id   TEXT NOT NULL,
		similarity     REAL NOT NULL,
		downgraded     INTEGER NOT NULL,
		state          TEXT NOT NULL,
		at_ns          INTEGER NOT NULL,
		resolved_at_ns INTEGER
	);
	CREATE TABLE claim_purges (
		claim_id TEXT PRIMARY KEY,
		at_ns    INTEGER NOT NULL
	);
	CREATE TABLE claim_note_meta (
		path   TEXT PRIMARY KEY,
		title  TEXT NOT NULL,
		topics TEXT NOT NULL
	);
	CREATE TABLE contradictions (
		pair_key    TEXT PRIMARY KEY,
		claim_a     TEXT NOT NULL,
		claim_b     TEXT NOT NULL,
		similarity  REAL NOT NULL,
		contradicts INTEGER NOT NULL,
		wrong       TEXT NOT NULL,
		explanation TEXT NOT NULL,
		model       TEXT NOT NULL,
		total_tokens INTEGER NOT NULL,
		at_ns       INTEGER NOT NULL,
		event_id    TEXT NOT NULL
	);
	CREATE TABLE claim_extractions (
		note_path      TEXT NOT NULL,
		note_hash      TEXT NOT NULL,
		note_id        TEXT NOT NULL,
		claims         INTEGER NOT NULL,
		dropped        INTEGER NOT NULL,
		drops          TEXT NOT NULL,
		prompt_version INTEGER NOT NULL,
		model          TEXT NOT NULL,
		input_tokens   INTEGER NOT NULL,
		output_tokens  INTEGER NOT NULL,
		total_tokens   INTEGER NOT NULL,
		at_ns          INTEGER NOT NULL,
		event_id       TEXT NOT NULL,
		PRIMARY KEY (note_path, note_hash)
	);`)
	return err
}

// Apply implements cache.Projector.
func (Claims) Apply(ctx context.Context, tx *sql.Tx, e eventlog.Event) error {
	if c, ok, err := claims.ExtractedKind.Decode(e); err != nil || ok {
		if err != nil {
			return err
		}
		// A Claim of a version that already has its extraction, and that
		// is not one of its Claims (those were applied before it), comes
		// from a duplicate extraction.
		winner, found, err := extractionOf(ctx, tx, c.NotePath, c.NoteID, c.NoteHash)
		if err != nil {
			return err
		}
		var by, reason any
		if found {
			by, reason = winner, claims.SupersededDuplicate
		}
		if purged, err := isPurged(ctx, tx, c.ID); err != nil || purged {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO claims
			(id, note_path, note_id, note_hash, text, quote, start_line, end_line, section, prompt_version, model, extracted_at_ns, seq, superseded_by, supersede_reason, origin_hash)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, (SELECT COALESCE(MAX(seq), -1) + 1 FROM claims), ?, ?, ?)
			ON CONFLICT (id) DO NOTHING`,
			c.ID, c.NotePath, c.NoteID, c.NoteHash, c.Text, c.Quote, c.StartLine, c.EndLine, c.Section, c.PromptVersion, c.Model, e.At.UnixNano(), by, reason, c.NoteHash)
		return err
	}
	if r, ok, err := claims.RetiredKind.Decode(e); err != nil || ok {
		if err != nil {
			return err
		}
		return retire(ctx, tx, e, r, "")
	}
	if r, ok, err := claims.RestoredKind.Decode(e); err != nil || ok {
		if err != nil {
			return err
		}
		return restoreIgnored(ctx, tx, r)
	}
	if x, ok, err := claims.NoteExtractedKind.Decode(e); err != nil || ok {
		if err != nil {
			return err
		}
		return applyExtraction(ctx, tx, e, x)
	}
	if handled, err := applyContinuity(ctx, tx, e); handled || err != nil {
		return err
	}
	scan, ok, err := library.ScanAppliedKind.Decode(e)
	if err != nil || !ok {
		return err
	}
	if err := applyNoteMeta(ctx, tx, scan); err != nil {
		return err
	}
	for _, r := range scan.Renamed {
		if _, err := tx.ExecContext(ctx, `UPDATE claims SET note_path = ? WHERE note_path = ? AND (retired_at_ns IS NULL OR retire_reason = ?)`, r.To, r.From, claims.ReasonIgnoredFolder); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE OR REPLACE claim_extractions SET note_path = ? WHERE note_path = ?`, r.To, r.From); err != nil {
			return err
		}
	}
	return nil
}

// extractionOf returns the event id of the extraction of a Note version:
// the same hash, at the same path or with the same Note id.
func extractionOf(ctx context.Context, tx *sql.Tx, path, noteID, hash string) (string, bool, error) {
	var id string
	err := tx.QueryRowContext(ctx, `SELECT event_id FROM claim_extractions
		WHERE note_hash = ? AND (note_path = ? OR (note_id <> '' AND note_id = ?))
		ORDER BY at_ns LIMIT 1`, hash, path, noteID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("find extraction: %w", err)
	}
	return id, true, nil
}

// applyExtraction records x as the extraction of its Note version, unless
// the version already has one, and supersedes the version's Claims that x
// did not keep.
func applyExtraction(ctx context.Context, tx *sql.Tx, e eventlog.Event, x claims.NoteExtracted) error {
	if _, found, err := extractionOf(ctx, tx, x.NotePath, x.NoteID, x.NoteHash); err != nil || found {
		return err
	}
	if err := supersedeLosers(ctx, tx, e, x); err != nil {
		return err
	}
	// Revalidation: the outcome for the Claims of earlier versions.
	for _, k := range x.Kept {
		if err := relocate(ctx, tx, k); err != nil {
			return err
		}
	}
	for _, r := range x.Retired {
		if err := retire(ctx, tx, e, r, x.NoteHash); err != nil {
			return err
		}
	}
	return nil
}

// supersedeLosers records x as the extraction of its version and
// supersedes the version's Claims it did not keep.
func supersedeLosers(ctx context.Context, tx *sql.Tx, e eventlog.Event, x claims.NoteExtracted) error {
	drops, err := json.Marshal(x.Drops)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO claim_extractions
		(note_path, note_hash, note_id, claims, dropped, drops, prompt_version, model, input_tokens, output_tokens, total_tokens, at_ns, event_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		x.NotePath, x.NoteHash, x.NoteID, x.Claims, x.Dropped, string(drops), x.PromptVersion, x.Model,
		x.Usage.Input, x.Usage.Output, x.Usage.Total, e.At.UnixNano(), e.ID)
	if err != nil {
		return err
	}
	if x.ClaimIDs == nil {
		// A record from before ClaimIDs: it does not say which Claims it
		// kept, so the ones already applied stay.
		return nil
	}
	kept, err := json.Marshal(x.ClaimIDs)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE claims SET superseded_by = ?, supersede_reason = ?
		WHERE origin_hash = ? AND (note_path = ? OR (note_id <> '' AND note_id = ?))
			AND superseded_by IS NULL AND id NOT IN (SELECT value FROM json_each(?))`,
		e.ID, claims.SupersededDuplicate, x.NoteHash, x.NotePath, x.NoteID, string(kept))
	return err
}

// NoteClaims returns the active Claims of the Note at path, in the order
// they were extracted.
func NoteClaims(ctx context.Context, q Querier, path string) ([]claims.Claim, error) {
	rows, err := q.QueryContext(ctx, `SELECT id, note_path, note_id, note_hash, text, quote, start_line, end_line, section, prompt_version, model
		FROM claims WHERE note_path = ? AND retired_at_ns IS NULL AND superseded_by IS NULL ORDER BY seq`, path)
	if err != nil {
		return nil, fmt.Errorf("read claims: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []claims.Claim
	for rows.Next() {
		var c claims.Claim
		if err := rows.Scan(&c.ID, &c.NotePath, &c.NoteID, &c.NoteHash, &c.Text, &c.Quote, &c.StartLine, &c.EndLine, &c.Section, &c.PromptVersion, &c.Model); err != nil {
			return nil, fmt.Errorf("read claims: %w", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ActiveClaims returns every Claim that has not retired and was not
// superseded.
func ActiveClaims(ctx context.Context, q Querier) ([]claims.Active, error) {
	rows, err := q.QueryContext(ctx, `SELECT id, note_path, note_hash FROM claims WHERE retired_at_ns IS NULL AND superseded_by IS NULL ORDER BY seq`)
	if err != nil {
		return nil, fmt.Errorf("read claims: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []claims.Active
	for rows.Next() {
		var a claims.Active
		if err := rows.Scan(&a.ID, &a.NotePath, &a.NoteHash); err != nil {
			return nil, fmt.Errorf("read claims: %w", err)
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// PendingExtractions returns the current Note versions that have not gone
// through extraction, sorted by path. The extraction queue is derived from
// it, so it resumes after a restart.
func PendingExtractions(ctx context.Context, q Querier) ([]library.NoteFacts, error) {
	notes, err := CurrentNotes(ctx, q)
	if err != nil {
		return nil, err
	}
	done, err := extractedVersions(ctx, q)
	if err != nil {
		return nil, err
	}
	var out []library.NoteFacts
	for _, n := range notes {
		if !done[[2]string{n.Path, n.Hash}] {
			out = append(out, n)
		}
	}
	return out, nil
}

func extractedVersions(ctx context.Context, q Querier) (map[[2]string]bool, error) {
	rows, err := q.QueryContext(ctx, `SELECT note_path, note_hash FROM claim_extractions`)
	if err != nil {
		return nil, fmt.Errorf("read extractions: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[[2]string]bool{}
	for rows.Next() {
		var k [2]string
		if err := rows.Scan(&k[0], &k[1]); err != nil {
			return nil, fmt.Errorf("read extractions: %w", err)
		}
		out[k] = true
	}
	return out, rows.Err()
}

// Extraction returns the extraction record of a Note version.
func Extraction(ctx context.Context, q Querier, path, hash string) (claims.NoteExtracted, bool, error) {
	var (
		x     claims.NoteExtracted
		drops string
	)
	err := q.QueryRowContext(ctx, `SELECT note_path, note_hash, note_id, claims, dropped, drops, prompt_version, model, input_tokens, output_tokens, total_tokens
		FROM claim_extractions WHERE note_path = ? AND note_hash = ?`, path, hash).
		Scan(&x.NotePath, &x.NoteHash, &x.NoteID, &x.Claims, &x.Dropped, &drops, &x.PromptVersion, &x.Model, &x.Usage.Input, &x.Usage.Output, &x.Usage.Total)
	if errors.Is(err, sql.ErrNoRows) {
		return x, false, nil
	}
	if err != nil {
		return x, false, fmt.Errorf("read extraction: %w", err)
	}
	if err := json.Unmarshal([]byte(drops), &x.Drops); err != nil {
		return x, false, fmt.Errorf("read extraction: drops: %w", err)
	}
	return x, true, nil
}

// restoreIgnored makes the Claims that an Ignored Folder retired active
// again. They keep their id, so their Questions and history come back.
func restoreIgnored(ctx context.Context, tx *sql.Tx, r claims.Restored) error {
	for _, id := range r.ClaimIDs {
		if _, err := tx.ExecContext(ctx, `UPDATE claims SET retired_at_ns = NULL, retire_reason = NULL, retired_hash = NULL
			WHERE id = ? AND retire_reason = ? AND superseded_by IS NULL`, id, claims.ReasonIgnoredFolder); err != nil {
			return err
		}
	}
	return nil
}

// IgnoredRetired returns the Claims retired because their Note lies in an
// Ignored Folder.
func IgnoredRetired(ctx context.Context, q Querier) ([]claims.Active, error) {
	rows, err := q.QueryContext(ctx, `SELECT id, note_path, note_hash FROM claims
		WHERE retired_at_ns IS NOT NULL AND retire_reason = ? AND superseded_by IS NULL ORDER BY seq`, claims.ReasonIgnoredFolder)
	if err != nil {
		return nil, fmt.Errorf("read claims: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []claims.Active
	for rows.Next() {
		var a claims.Active
		if err := rows.Scan(&a.ID, &a.NotePath, &a.NoteHash); err != nil {
			return nil, fmt.Errorf("read claims: %w", err)
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
