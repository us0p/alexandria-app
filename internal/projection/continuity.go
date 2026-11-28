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

// The continuity side of the Claims projector (M7): Revalidation
// relocations, matching new Claims to older ones, the user's decisions on
// proposed matches, Purge and judged Contradictions.
//
// A Claim that would retire (its Note removed, or Revalidation failed)
// while a Claim matched to it lives in the current version of another
// Note moves there instead: the content moved, or the Note was split. The
// projection decides it from the notes table, so the order in which the
// Notes were processed does not matter and every device agrees.
//
// A match makes two Claims one knowledge item. The new Claim is superseded
// by the old one with SupersededMatched, and the old one carries on: when
// it was Retired it is restored at the new Claim's source (the new Claim
// was extracted from, and grounded in, the Note as it is now). The Review
// projector, applied after this one, moves the new Claim's Questions,
// answers and Recheck flags to the old Claim and replays its card.
//
// Continuity is one-to-one: an old Claim is inherited by at most one new
// Claim. Several new Claims can propose the same old Claim; the user is
// offered only the best of them (highest similarity, then the earliest
// extracted), and the next best once that one is rejected. The first match
// applied in log order, automatic or accepted, inherits the old Claim
// (inherited_by), and every other proposal for it closes. Only when the
// old Claim is Retired again (its Note changed or went away since) can a
// new Claim inherit it again.

// SupersededMatched is the supersede reason of a Claim that was matched to
// an older one and continues as it.
const SupersededMatched = "matched"

// Match states.
const (
	MatchPending  = "pending"
	MatchAccepted = "accepted"
	MatchRejected = "rejected"
	// MatchClosed: another new Claim inherited the old one first.
	MatchClosed = "closed"
)

func applyContinuity(ctx context.Context, tx *sql.Tx, e eventlog.Event) (bool, error) {
	if m, ok, err := claims.MatchingKind.Decode(e); err != nil || ok {
		if err != nil {
			return true, err
		}
		return true, applyMatching(ctx, tx, e, m)
	}
	if r, ok, err := claims.MatchResolvedKind.Decode(e); err != nil || ok {
		if err != nil {
			return true, err
		}
		return true, applyResolved(ctx, tx, e, r)
	}
	if p, ok, err := claims.PurgedKind.Decode(e); err != nil || ok {
		if err != nil {
			return true, err
		}
		return true, applyPurged(ctx, tx, e, p)
	}
	if j, ok, err := claims.ContradictionJudgedKind.Decode(e); err != nil || ok {
		if err != nil {
			return true, err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO contradictions
			(pair_key, claim_a, claim_b, similarity, contradicts, wrong, explanation, model, total_tokens, at_ns, event_id)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT (pair_key) DO NOTHING`,
			j.Key(), j.ClaimA, j.ClaimB, j.Similarity, j.Contradicts, j.Wrong, j.Explanation, j.Model, j.Usage.Total, e.At.UnixNano(), e.ID)
		return true, err
	}
	return false, nil
}

func isPurged(ctx context.Context, tx *sql.Tx, id string) (bool, error) {
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM claim_purges WHERE claim_id = ?`, id).Scan(&n); err != nil {
		return false, err
	}
	return n > 0, nil
}

// relocate moves a Claim to the source k gives (Revalidation).
func relocate(ctx context.Context, tx *sql.Tx, k claims.Kept) error {
	_, err := tx.ExecContext(ctx, `UPDATE claims SET note_path = ?, note_id = ?, note_hash = ?, start_line = ?, end_line = ?, quote = ?, section = ?
		WHERE id = ? AND superseded_by IS NULL`,
		k.NotePath, k.NoteID, k.NoteHash, k.StartLine, k.EndLine, k.Quote, k.Section, k.ClaimID)
	return err
}

// retire retires an active Claim, unless a Claim matched to it lives in
// the current version of another Note (its content moved there, or the
// Note was split): it then moves there instead. retiredHash is the Note
// version whose Revalidation retired it, or "". Once Retired, a new Claim
// may inherit it again.
func retire(ctx context.Context, tx *sql.Tx, e eventlog.Event, r claims.Retired, retiredHash string) error {
	var (
		k    claims.Kept
		path string
	)
	err := tx.QueryRowContext(ctx, `SELECT note_path FROM claims WHERE id = ? AND retired_at_ns IS NULL AND superseded_by IS NULL`, r.ClaimID).Scan(&path)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	err = tx.QueryRowContext(ctx, `SELECT a.note_path, a.note_id, a.note_hash, a.start_line, a.end_line, a.quote, a.section
		FROM claims a JOIN notes n ON n.path = a.note_path AND n.hash = a.note_hash
		WHERE a.superseded_by = ? AND a.supersede_reason = ? AND a.note_path <> ? ORDER BY a.seq DESC LIMIT 1`, r.ClaimID, SupersededMatched, path).
		Scan(&k.NotePath, &k.NoteID, &k.NoteHash, &k.StartLine, &k.EndLine, &k.Quote, &k.Section)
	switch {
	case err == nil:
		k.ClaimID = r.ClaimID
		return relocate(ctx, tx, k)
	case !errors.Is(err, sql.ErrNoRows):
		return err
	}
	var hash any
	if retiredHash != "" {
		hash = retiredHash
	}
	_, err = tx.ExecContext(ctx, `UPDATE claims SET retired_at_ns = ?, retire_reason = ?, retired_hash = ?, inherited_by = NULL WHERE id = ?`,
		e.At.UnixNano(), r.Reason, hash, r.ClaimID)
	return err
}

// CanonicalClaim follows matches from id to the Claim it continues as.
func CanonicalClaim(ctx context.Context, q Querier, id string) (string, error) {
	for range 16 {
		var by, reason sql.NullString
		err := q.QueryRowContext(ctx, `SELECT superseded_by, supersede_reason FROM claims WHERE id = ?`, id).Scan(&by, &reason)
		if errors.Is(err, sql.ErrNoRows) {
			return id, nil
		}
		if err != nil {
			return "", fmt.Errorf("follow claim matches: %w", err)
		}
		if !by.Valid || reason.String != SupersededMatched {
			return id, nil
		}
		id = by.String
	}
	return id, nil
}

func applyMatching(ctx context.Context, tx *sql.Tx, e eventlog.Event, m claims.Matching) error {
	tier := m.Tier
	if tier == claims.TierConfirm && m.Similarity < claims.MatchConfirm {
		// Recorded under an older, lower threshold: simply a new Claim.
		tier = claims.TierNew
	}
	res, err := tx.ExecContext(ctx, `UPDATE claims SET match_tier = ?, match_old = ?, match_similarity = ?
		WHERE id = ? AND match_tier IS NULL AND superseded_by IS NULL`, tier, m.OldClaimID, m.Similarity, m.ClaimID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil // superseded, purged or already matched (another device)
	}
	at := e.At.UnixNano()
	switch tier {
	case claims.TierSame:
		merged, err := merge(ctx, tx, m.ClaimID, m.OldClaimID, at)
		if err != nil || merged {
			return err
		}
		// The old Claim is gone or another Claim inherited it first.
		_, err = tx.ExecContext(ctx, `UPDATE claims SET match_tier = ? WHERE id = ?`, claims.TierNew, m.ClaimID)
		return err
	case claims.TierConfirm:
		state := MatchPending
		taken, err := inherited(ctx, tx, m.OldClaimID)
		if err != nil {
			return err
		}
		if taken {
			state = MatchClosed
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO claim_matches (claim_id, old_claim_id, similarity, downgraded, state, at_ns)
			VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT (claim_id) DO NOTHING`, m.ClaimID, m.OldClaimID, m.Similarity, m.Downgraded, state, at)
		return err
	}
	return nil
}

// inherited reports whether a new Claim already inherited the old Claim
// (followed to the Claim it continues as) since it was last Retired.
func inherited(ctx context.Context, tx *sql.Tx, oldID string) (bool, error) {
	root, err := CanonicalClaim(ctx, tx, oldID)
	if err != nil {
		return false, err
	}
	var taken bool
	err = tx.QueryRowContext(ctx, `SELECT inherited_by IS NOT NULL FROM claims WHERE id = ?`, root).Scan(&taken)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return taken, err
}

func applyResolved(ctx context.Context, tx *sql.Tx, e eventlog.Event, r claims.MatchResolved) error {
	state := MatchRejected
	if r.Accept {
		state = MatchAccepted
	}
	at := e.At.UnixNano()
	res, err := tx.ExecContext(ctx, `UPDATE claim_matches SET state = ?, resolved_at_ns = ?
		WHERE claim_id = ? AND old_claim_id = ? AND state = ?`, state, at, r.ClaimID, r.OldClaimID, MatchPending)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 || !r.Accept {
		return nil
	}
	merged, err := merge(ctx, tx, r.ClaimID, r.OldClaimID, at)
	if err != nil || merged {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE claim_matches SET state = ? WHERE claim_id = ?`, MatchClosed, r.ClaimID)
	return err
}

// merge makes the new Claim continue as the old one, unless the old one
// is gone or another new Claim inherited it since it was last Retired. at
// is when.
func merge(ctx context.Context, tx *sql.Tx, newID, oldID string, at int64) (bool, error) {
	root, err := CanonicalClaim(ctx, tx, oldID)
	if err != nil {
		return false, err
	}
	var (
		retired   bool
		supersede sql.NullString
		taken     bool
	)
	err = tx.QueryRowContext(ctx, `SELECT retired_at_ns IS NOT NULL, superseded_by, inherited_by IS NOT NULL FROM claims WHERE id = ?`, root).
		Scan(&retired, &supersede, &taken)
	if errors.Is(err, sql.ErrNoRows) || root == newID {
		return false, nil // the old Claim was purged
	}
	if err != nil {
		return false, err
	}
	if supersede.Valid || taken {
		return false, nil // a duplicate extraction never continues; one heir only
	}
	var nc claims.Claim
	err = tx.QueryRowContext(ctx, `SELECT note_path, note_id, note_hash, text, quote, start_line, end_line, section, prompt_version, model
		FROM claims WHERE id = ? AND superseded_by IS NULL`, newID).
		Scan(&nc.NotePath, &nc.NoteID, &nc.NoteHash, &nc.Text, &nc.Quote, &nc.StartLine, &nc.EndLine, &nc.Section, &nc.PromptVersion, &nc.Model)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if retired {
		// Restored at the new source, in the new wording: the new Claim
		// was extracted from the Note as it is now.
		if _, err := tx.ExecContext(ctx, `UPDATE claims SET note_path = ?, note_id = ?, note_hash = ?, text = ?, quote = ?, start_line = ?, end_line = ?,
			section = ?, prompt_version = ?, model = ?, retired_at_ns = NULL, retire_reason = NULL, retired_hash = NULL WHERE id = ?`,
			nc.NotePath, nc.NoteID, nc.NoteHash, nc.Text, nc.Quote, nc.StartLine, nc.EndLine, nc.Section, nc.PromptVersion, nc.Model, root); err != nil {
			return false, err
		}
	}
	// The other proposals for the old Claim close.
	if _, err := tx.ExecContext(ctx, `UPDATE claims SET inherited_by = ? WHERE id = ?`, newID, root); err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE claim_matches SET state = ?, resolved_at_ns = ?
		WHERE state = ? AND old_claim_id IN (?, ?) AND claim_id <> ?`, MatchClosed, at, MatchPending, oldID, root, newID); err != nil {
		return false, err
	}
	// The new Claim, and any Claim that already continued as it, now
	// continue as the old one.
	_, err = tx.ExecContext(ctx, `UPDATE claims SET superseded_by = ?, supersede_reason = ?
		WHERE id = ? OR (superseded_by = ? AND supersede_reason = ?)`, root, SupersededMatched, newID, newID, SupersededMatched)
	return err == nil, err
}

func applyPurged(ctx context.Context, tx *sql.Tx, e eventlog.Event, p claims.Purged) error {
	for _, id := range p.ClaimIDs {
		// Only a Retired Claim can be purged; an active one (restored
		// since, on another device) stays.
		res, err := tx.ExecContext(ctx, `DELETE FROM claims WHERE id = ? AND retired_at_ns IS NOT NULL AND superseded_by IS NULL`, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO claim_purges (claim_id, at_ns) VALUES (?, ?) ON CONFLICT (claim_id) DO NOTHING`, id, e.At.UnixNano()); err != nil {
			return err
		}
		// The Claims that continued as it go with it.
		if _, err := tx.ExecContext(ctx, `DELETE FROM claims WHERE superseded_by = ? AND supersede_reason = ?`, id, SupersededMatched); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM claim_matches WHERE claim_id = ? OR old_claim_id = ?`, id, id); err != nil {
			return err
		}
	}
	return nil
}

// applyNoteMeta remembers every Note's title and Topics, even after the
// Note is removed, so Retired Claims can be grouped by Topic.
func applyNoteMeta(ctx context.Context, tx *sql.Tx, scan library.ScanApplied) error {
	for _, n := range scan.Notes {
		topics, err := json.Marshal(n.Topics)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO claim_note_meta (path, title, topics) VALUES (?, ?, ?)
			ON CONFLICT (path) DO UPDATE SET title = excluded.title, topics = excluded.topics`, n.Path, n.Title, string(topics)); err != nil {
			return err
		}
	}
	return nil
}
