package projection

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/us0p/alexandria-app/internal/claims"
	"github.com/us0p/alexandria-app/internal/eventlog"
	"github.com/us0p/alexandria-app/internal/library"
	"github.com/us0p/alexandria-app/internal/reread"
	"github.com/us0p/alexandria-app/internal/review"
)

// Rereads projects the Reread events into the rereads table: every Reread
// added, open until a reread.cleared names it, or names its Claim and is
// applied after it in log order. Because both are replayed from the sorted
// log, every device and every rebuild agree on which Rereads are open.
//
// A renamed Note keeps its Rereads (scan.applied moves them to the new
// path); a Note removed from the Library takes its Rereads with it. A Claim
// that continues as an older one (claim.matching, claim.match_resolved)
// takes its Rereads along. This projector must come after Claims.
type Rereads struct{}

// Name implements cache.Projector.
func (Rereads) Name() string { return "rereads" }

// Version implements cache.Projector.
func (Rereads) Version() int { return 2 }

// Migrate implements cache.Projector.
func (Rereads) Migrate(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `
	CREATE TABLE rereads (
		id            TEXT PRIMARY KEY,
		claim_id      TEXT NOT NULL,
		question_id   TEXT NOT NULL,
		source_kind   TEXT NOT NULL,
		topic         TEXT NOT NULL,
		level         INTEGER NOT NULL,
		note_path     TEXT NOT NULL,
		section       TEXT NOT NULL,
		start_line    INTEGER NOT NULL,
		end_line      INTEGER NOT NULL,
		verdict       TEXT NOT NULL,
		prompt        TEXT NOT NULL,
		response      TEXT NOT NULL,
		expected      TEXT NOT NULL DEFAULT '',
		explanation   TEXT NOT NULL DEFAULT '',
		day           TEXT NOT NULL,
		at_ns         INTEGER NOT NULL,
		cleared_at_ns INTEGER,
		cleared_by    TEXT
	);
	CREATE INDEX rereads_by_note ON rereads (note_path);
	CREATE INDEX rereads_by_claim ON rereads (claim_id);`)
	return err
}

// Apply implements cache.Projector.
func (Rereads) Apply(ctx context.Context, tx *sql.Tx, e eventlog.Event) error {
	if a, ok, err := reread.AddedKind.Decode(e); err != nil || ok {
		if err != nil {
			return err
		}
		return applyRereadAdded(ctx, tx, e, a)
	}
	if c, ok, err := reread.ClearedKind.Decode(e); err != nil || ok {
		if err != nil {
			return err
		}
		return applyRereadCleared(ctx, tx, e, c)
	}
	if m, ok, err := claims.MatchingKind.Decode(e); err != nil || ok {
		if err != nil {
			return err
		}
		return moveRereads(ctx, tx, m.ClaimID)
	}
	if m, ok, err := claims.MatchResolvedKind.Decode(e); err != nil || ok {
		if err != nil {
			return err
		}
		return moveRereads(ctx, tx, m.ClaimID)
	}
	scan, ok, err := library.ScanAppliedKind.Decode(e)
	if err != nil || !ok {
		return err
	}
	for _, p := range scan.Removed {
		if _, err := tx.ExecContext(ctx, `DELETE FROM rereads WHERE note_path = ?`, p); err != nil {
			return err
		}
	}
	for _, r := range scan.Renamed {
		if _, err := tx.ExecContext(ctx, `UPDATE rereads SET note_path = ? WHERE note_path = ?`, r.To, r.From); err != nil {
			return err
		}
	}
	return nil
}

func applyRereadAdded(ctx context.Context, tx *sql.Tx, e eventlog.Event, a reread.Added) error {
	if a.NotePath == "" || a.ClaimID == "" || a.Day == "" || !a.Verdict.Valid() || a.Verdict == review.Correct {
		return fmt.Errorf("%w: reread without Note, Claim, day or a wrong or partial verdict", eventlog.ErrMalformedPayload)
	}
	claimID, err := CanonicalClaim(ctx, tx, a.ClaimID)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO rereads
		(id, claim_id, question_id, source_kind, topic, level, note_path, section, start_line, end_line, verdict, prompt, response, expected, explanation, day, at_ns)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO NOTHING`,
		e.ID, claimID, a.QuestionID, a.Source.Kind, a.Source.Topic, a.Source.Level, a.NotePath, strings.TrimSpace(a.Section),
		a.StartLine, a.EndLine, a.Verdict, a.Prompt, a.Response, a.Expected, a.Explanation, a.Day, e.At.UnixNano())
	return err
}

func applyRereadCleared(ctx context.Context, tx *sql.Tx, e eventlog.Event, c reread.Cleared) error {
	if !c.By.Valid() {
		return fmt.Errorf("%w: reread cleared by %q", eventlog.ErrMalformedPayload, c.By)
	}
	const clearOpen = `UPDATE rereads SET cleared_at_ns = ?, cleared_by = ? WHERE cleared_at_ns IS NULL AND `
	for _, id := range c.RereadIDs {
		if _, err := tx.ExecContext(ctx, clearOpen+`id = ?`, e.At.UnixNano(), c.By, id); err != nil {
			return err
		}
	}
	if c.ClaimID == "" {
		return nil
	}
	claimID, err := CanonicalClaim(ctx, tx, c.ClaimID)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, clearOpen+`claim_id = ?`, e.At.UnixNano(), c.By, claimID)
	return err
}

func moveRereads(ctx context.Context, tx *sql.Tx, from string) error {
	to, err := CanonicalClaim(ctx, tx, from)
	if err != nil || to == from {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE rereads SET claim_id = ? WHERE claim_id = ?`, to, from)
	return err
}

// RereadItem is one entry of the Reread list, with its Note's title.
type RereadItem struct {
	reread.Item
	// NoteTitle is the Note's title, or its file name when the Note has no
	// title row.
	NoteTitle string
}

// RereadDay is the Rereads that first arrived on one local day.
type RereadDay struct {
	Day   string
	Items []RereadItem
}

const openRereadColumns = `r.id, r.claim_id, r.question_id, r.source_kind, r.topic, r.level, r.note_path, r.section, r.start_line,
	r.end_line, r.verdict, r.prompt, r.response, r.expected, r.explanation, r.day, r.at_ns, COALESCE(n.title, '')`

// openRereads reads the open Rereads, optionally of one Note, with the title
// of each Note.
func openRereads(ctx context.Context, q Querier, notePath string) ([]reread.Record, map[string]string, error) {
	query := `SELECT ` + openRereadColumns + ` FROM rereads r LEFT JOIN notes n ON n.path = r.note_path WHERE r.cleared_at_ns IS NULL`
	var args []any
	if notePath != "" {
		query += ` AND r.note_path = ?`
		args = append(args, notePath)
	}
	rows, err := q.QueryContext(ctx, query+` ORDER BY r.at_ns, r.id`, args...)
	if err != nil {
		return nil, nil, fmt.Errorf("read rereads: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var (
		out    []reread.Record
		titles = map[string]string{}
	)
	for rows.Next() {
		var (
			r     reread.Record
			ns    int64
			title string
		)
		if err := rows.Scan(&r.ID, &r.ClaimID, &r.QuestionID, &r.Source.Kind, &r.Source.Topic, &r.Source.Level, &r.NotePath, &r.Section,
			&r.StartLine, &r.EndLine, &r.Verdict, &r.Prompt, &r.Response, &r.Expected, &r.Explanation, &r.Day, &ns, &title); err != nil {
			return nil, nil, fmt.Errorf("read rereads: %w", err)
		}
		r.At = time.Unix(0, ns).UTC()
		if title == "" {
			title = strings.TrimSuffix(path.Base(r.NotePath), path.Ext(r.NotePath))
		}
		titles[r.NotePath] = title
		out = append(out, r)
	}
	return out, titles, rows.Err()
}

func withTitles(items []reread.Item, titles map[string]string) []RereadItem {
	out := make([]RereadItem, len(items))
	for i, it := range items {
		out[i] = RereadItem{Item: it, NoteTitle: titles[it.NotePath]}
	}
	return out
}

// RereadList returns the open Rereads merged by Note section and grouped by
// the local day each item first arrived, newest day first and, within a
// day, the item with the latest Reread first.
func RereadList(ctx context.Context, q Querier) ([]RereadDay, error) {
	open, titles, err := openRereads(ctx, q, "")
	if err != nil {
		return nil, err
	}
	var out []RereadDay
	for _, g := range reread.ByDay(reread.Merge(open)) {
		out = append(out, RereadDay{Day: g.Day, Items: withTitles(g.Items, titles)})
	}
	return out, nil
}

// RereadsOfNote returns the open Reread items of one Note (one per section),
// each with its merged Rereads, so the reader can show the passage with the
// Question prompt and the user's answer. Same order as the list.
func RereadsOfNote(ctx context.Context, q Querier, notePath string) ([]RereadItem, error) {
	open, titles, err := openRereads(ctx, q, notePath)
	if err != nil {
		return nil, err
	}
	var out []RereadItem
	for _, g := range reread.ByDay(reread.Merge(open)) {
		out = append(out, withTitles(g.Items, titles)...)
	}
	return out, nil
}

// RereadItemByID returns an open list item by its id.
func RereadItemByID(ctx context.Context, q Querier, id string) (RereadItem, bool, error) {
	open, titles, err := openRereads(ctx, q, "")
	if err != nil {
		return RereadItem{}, false, err
	}
	for _, it := range reread.Merge(open) {
		if it.ID == id {
			return withTitles([]reread.Item{it}, titles)[0], true, nil
		}
	}
	return RereadItem{}, false, nil
}

// LastExplanation returns the explanation of the latest attempt at a
// Question, or "" when there is none or when that attempt was a skip: a
// Reread whose last attempt was skipped has nothing to explain. It lets a
// Reread recorded before explanations were kept still say why it was wrong.
func LastExplanation(ctx context.Context, q Querier, questionID string) (string, error) {
	var s string
	err := q.QueryRowContext(ctx, `SELECT CASE WHEN skipped = 0 THEN explanation ELSE '' END FROM review_answers
		WHERE question_id = ? ORDER BY seq DESC LIMIT 1`, questionID).Scan(&s)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return s, err
}

// HasOpenReread reports whether a Claim (or Link item) has an open Reread.
func HasOpenReread(ctx context.Context, q Querier, claimID string) (bool, error) {
	claimID, err := CanonicalClaim(ctx, q, claimID)
	if err != nil {
		return false, err
	}
	var n int
	err = q.QueryRowContext(ctx, `SELECT COUNT(*) FROM rereads WHERE claim_id = ? AND cleared_at_ns IS NULL`, claimID).Scan(&n)
	return n > 0, err
}
