package projection

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/us0p/alexandria-app/internal/claims"
)

// ClaimState is a Claim with what continuity needs to know about it.
type ClaimState struct {
	claims.Claim
	Seq          int
	OriginHash   string
	Retired      bool
	RetireReason string
	// RetiredHash is the Note version whose Revalidation retired it.
	RetiredHash string
	// Matched is true once the Claim went through matching.
	Matched bool
	// Inherited is true when a new Claim inherited this one since it was
	// last Retired: no other new Claim can inherit it until it is Retired
	// again.
	Inherited bool
}

const claimStateColumns = `id, note_path, note_id, note_hash, text, quote, start_line, end_line, section, prompt_version, model,
	seq, origin_hash, retired_at_ns IS NOT NULL, COALESCE(retire_reason, ''), COALESCE(retired_hash, ''), match_tier IS NOT NULL,
	inherited_by IS NOT NULL`

// LiveClaims returns every Claim that is active or Retired, but neither
// superseded nor purged, in extraction order: the Claims a new one can
// match, and the ones that need an embedding.
func LiveClaims(ctx context.Context, q Querier) ([]ClaimState, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+claimStateColumns+` FROM claims WHERE superseded_by IS NULL ORDER BY seq`)
	if err != nil {
		return nil, fmt.Errorf("read claims: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []ClaimState
	for rows.Next() {
		var c ClaimState
		if err := rows.Scan(&c.ID, &c.NotePath, &c.NoteID, &c.NoteHash, &c.Text, &c.Quote, &c.StartLine, &c.EndLine, &c.Section, &c.PromptVersion, &c.Model,
			&c.Seq, &c.OriginHash, &c.Retired, &c.RetireReason, &c.RetiredHash, &c.Matched, &c.Inherited); err != nil {
			return nil, fmt.Errorf("read claims: %w", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// Aliases returns the Claims that continue as the Claim with that id
// (matched to it) and still live in another Note: where it can move when
// its own Note no longer has it.
func Aliases(ctx context.Context, q Querier, id string) ([]claims.Claim, error) {
	rows, err := q.QueryContext(ctx, `SELECT id, note_path, note_id, note_hash, text, quote, start_line, end_line, section, prompt_version, model
		FROM claims WHERE superseded_by = ? AND supersede_reason = ? ORDER BY seq DESC`, id, SupersededMatched)
	if err != nil {
		return nil, fmt.Errorf("read aliases: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []claims.Claim
	for rows.Next() {
		var c claims.Claim
		if err := rows.Scan(&c.ID, &c.NotePath, &c.NoteID, &c.NoteHash, &c.Text, &c.Quote, &c.StartLine, &c.EndLine, &c.Section, &c.PromptVersion, &c.Model); err != nil {
			return nil, fmt.Errorf("read aliases: %w", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// NoteMeta is what the app remembers about a Note path, even after the Note
// is gone.
type NoteMeta struct {
	Title  string
	Topics []string
	// Gone is true when no current Note has the path.
	Gone bool
}

func noteMeta(ctx context.Context, q Querier, path string) (NoteMeta, error) {
	var (
		m      NoteMeta
		topics sql.NullString
		title  sql.NullString
		live   int
	)
	err := q.QueryRowContext(ctx, `SELECT (SELECT title FROM claim_note_meta WHERE path = ?), (SELECT topics FROM claim_note_meta WHERE path = ?),
		(SELECT COUNT(*) FROM notes WHERE path = ?)`, path, path, path).Scan(&title, &topics, &live)
	if err != nil {
		return m, fmt.Errorf("read note: %w", err)
	}
	m.Title, m.Gone = title.String, live == 0
	if topics.Valid {
		if err := json.Unmarshal([]byte(topics.String), &m.Topics); err != nil {
			return m, fmt.Errorf("read note topics: %w", err)
		}
	}
	return m, nil
}

// NoteTitle returns the title of the Note at path, or the file name without
// its extension when the Note has none.
func NoteTitle(ctx context.Context, q Querier, notePath string) (string, error) {
	m, err := noteMeta(ctx, q, notePath)
	if err != nil {
		return "", err
	}
	if m.Title == "" {
		return strings.TrimSuffix(path.Base(notePath), path.Ext(notePath)), nil
	}
	return m.Title, nil
}

// MatchProposal is a new Claim that probably states the same fact as an
// older one, waiting for the user to confirm.
type MatchProposal struct {
	New        claims.Claim
	Old        claims.Claim
	NewNote    NoteMeta
	OldNote    NoteMeta
	OldRetired bool
	Similarity float64
	Downgraded bool
}

// PendingMatches returns the proposals waiting for the user, by Note: for
// each old Claim only the best one (highest similarity, then the earliest
// extracted new Claim). The next best is offered once it is rejected.
func PendingMatches(ctx context.Context, q Querier) ([]MatchProposal, error) {
	out, err := pendingMatchRows(ctx, q)
	if err != nil {
		return nil, err
	}
	for i := range out {
		if out[i].NewNote, err = noteMeta(ctx, q, out[i].New.NotePath); err != nil {
			return nil, err
		}
		if out[i].OldNote, err = noteMeta(ctx, q, out[i].Old.NotePath); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func pendingMatchRows(ctx context.Context, q Querier) ([]MatchProposal, error) {
	rows, err := q.QueryContext(ctx, `SELECT similarity, downgraded,
		n_id, n_path, n_note_id, n_hash, n_text, n_quote, n_start, n_end, n_section,
		o_id, o_path, o_note_id, o_hash, o_text, o_quote, o_start, o_end, o_section, o_retired
		FROM (SELECT m.similarity, m.downgraded, n.seq AS n_seq,
			n.id AS n_id, n.note_path AS n_path, n.note_id AS n_note_id, n.note_hash AS n_hash, n.text AS n_text, n.quote AS n_quote,
			n.start_line AS n_start, n.end_line AS n_end, n.section AS n_section,
			o.id AS o_id, o.note_path AS o_path, o.note_id AS o_note_id, o.note_hash AS o_hash, o.text AS o_text, o.quote AS o_quote,
			o.start_line AS o_start, o.end_line AS o_end, o.section AS o_section, o.retired_at_ns IS NOT NULL AS o_retired,
			ROW_NUMBER() OVER (PARTITION BY o.id ORDER BY m.similarity DESC, n.seq, n.id) AS rank
			FROM claim_matches m JOIN claims n ON n.id = m.claim_id JOIN claims o ON o.id = m.old_claim_id
			WHERE m.state = ? AND n.superseded_by IS NULL AND n.retired_at_ns IS NULL AND o.superseded_by IS NULL)
		WHERE rank = 1
		ORDER BY o_path, n_path, n_seq`, MatchPending)
	if err != nil {
		return nil, fmt.Errorf("read match proposals: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []MatchProposal
	for rows.Next() {
		var p MatchProposal
		if err := rows.Scan(&p.Similarity, &p.Downgraded,
			&p.New.ID, &p.New.NotePath, &p.New.NoteID, &p.New.NoteHash, &p.New.Text, &p.New.Quote, &p.New.StartLine, &p.New.EndLine, &p.New.Section,
			&p.Old.ID, &p.Old.NotePath, &p.Old.NoteID, &p.Old.NoteHash, &p.Old.Text, &p.Old.Quote, &p.Old.StartLine, &p.Old.EndLine, &p.Old.Section, &p.OldRetired); err != nil {
			return nil, fmt.Errorf("read match proposals: %w", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// RetiredClaim is a Retired Claim with its Questions, for the Retired view.
type RetiredClaim struct {
	claims.Claim
	Reason    string
	At        time.Time
	Note      NoteMeta
	Questions []string
}

// RetiredClaims returns the Retired Claims that were not purged nor
// restored, the most recently retired first.
func RetiredClaims(ctx context.Context, q Querier) ([]RetiredClaim, error) {
	out, err := retiredRows(ctx, q)
	if err != nil {
		return nil, err
	}
	for i := range out {
		if out[i].Note, err = noteMeta(ctx, q, out[i].NotePath); err != nil {
			return nil, err
		}
		if out[i].Questions, err = questionPrompts(ctx, q, out[i].ID); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func retiredRows(ctx context.Context, q Querier) ([]RetiredClaim, error) {
	rows, err := q.QueryContext(ctx, `SELECT id, note_path, note_id, note_hash, text, quote, start_line, end_line, section, retire_reason, retired_at_ns
		FROM claims WHERE retired_at_ns IS NOT NULL AND superseded_by IS NULL ORDER BY retired_at_ns DESC, seq`)
	if err != nil {
		return nil, fmt.Errorf("read retired claims: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []RetiredClaim
	for rows.Next() {
		var (
			r  RetiredClaim
			ns int64
		)
		if err := rows.Scan(&r.ID, &r.NotePath, &r.NoteID, &r.NoteHash, &r.Text, &r.Quote, &r.StartLine, &r.EndLine, &r.Section, &r.Reason, &ns); err != nil {
			return nil, fmt.Errorf("read retired claims: %w", err)
		}
		r.At = time.Unix(0, ns).UTC()
		out = append(out, r)
	}
	return out, rows.Err()
}

func questionPrompts(ctx context.Context, q Querier, claimID string) ([]string, error) {
	rows, err := q.QueryContext(ctx, `SELECT prompt FROM questions WHERE claim_id = ? ORDER BY seq`, claimID)
	if err != nil {
		return nil, fmt.Errorf("read questions: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// Contradiction is a judged pair of Claims.
type Contradiction struct {
	Key         string
	ClaimA      string
	ClaimB      string
	Similarity  float64
	Contradicts bool
	Wrong       string
	Explanation string
	At          time.Time
}

// Contradictions returns every judged pair, the most recent first.
func Contradictions(ctx context.Context, q Querier) ([]Contradiction, error) {
	rows, err := q.QueryContext(ctx, `SELECT pair_key, claim_a, claim_b, similarity, contradicts, wrong, explanation, at_ns FROM contradictions ORDER BY at_ns DESC`)
	if err != nil {
		return nil, fmt.Errorf("read contradictions: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []Contradiction
	for rows.Next() {
		var (
			c  Contradiction
			ns int64
		)
		if err := rows.Scan(&c.Key, &c.ClaimA, &c.ClaimB, &c.Similarity, &c.Contradicts, &c.Wrong, &c.Explanation, &ns); err != nil {
			return nil, fmt.Errorf("read contradictions: %w", err)
		}
		c.At = time.Unix(0, ns).UTC()
		out = append(out, c)
	}
	return out, rows.Err()
}
