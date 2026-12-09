package projection

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/us0p/alexandria-app/internal/cache"
	"github.com/us0p/alexandria-app/internal/eventlog"
	"github.com/us0p/alexandria-app/internal/questions"
)

// applyReported projects a Question Report. Only the first Report of a
// block position counts. Before an answer the position is skipped; after
// one the answer stays as it was and only the Question is reported. A Report excludes its Question
// from sessions (it stays in the pool, not yet Retired) and counts as
// Question Feedback evidence against Clarity or Relevance, kept with no
// block so it does not count as the block's rating.
func applyReported(ctx context.Context, tx *sql.Tx, e eventlog.Event, r questions.Reported) error {
	if !r.Reason.Valid() {
		return fmt.Errorf("%w: question report with reason %q", eventlog.ErrMalformedPayload, r.Reason)
	}
	var one int
	err := tx.QueryRowContext(ctx, `SELECT 1 FROM review_block_items WHERE block_id = ? AND position = ?`, r.BlockID, r.Position).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%w: report on unknown block %s position %d", cache.ErrSkipEvent, r.BlockID, r.Position)
	}
	if err != nil {
		return err
	}
	var taken int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM question_reports WHERE block_id = ? AND position = ?`,
		r.BlockID, r.Position).Scan(&taken); err != nil {
		return err
	}
	if taken > 0 {
		return nil
	}
	claimID, err := CanonicalClaim(ctx, tx, r.ClaimID)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO question_reports (event_id, question_id, claim_id, block_id, position, reason, comment, seq, at_ns)
		VALUES (?, ?, ?, ?, ?, ?, ?, (SELECT COUNT(*) FROM question_reports), ?) ON CONFLICT (event_id) DO NOTHING`,
		e.ID, r.QuestionID, claimID, r.BlockID, r.Position, r.Reason, r.Comment, e.At.UnixNano()); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE questions SET reported_at_ns = ? WHERE id = ? AND reported_at_ns IS NULL AND removed_at_ns IS NULL`,
		e.At.UnixNano(), r.QuestionID); err != nil {
		return err
	}
	f := r.Reason.Evidence()
	_, err = tx.ExecContext(ctx, `INSERT INTO question_feedback (event_id, question_id, answer_id, block_id, correctness, clarity, relevance, at_ns)
		VALUES (?, ?, '', '', ?, ?, ?, ?) ON CONFLICT (event_id) DO NOTHING`,
		e.ID, r.QuestionID, f.Correctness, f.Clarity, f.Relevance, e.At.UnixNano())
	return err
}

// applyRewritten adds the rewritten Question to the pool, linked to the one
// it replaces, and retires that one.
func applyRewritten(ctx context.Context, tx *sql.Tx, e eventlog.Event, r questions.Rewritten) error {
	if r.OldID == "" || r.New.ID == r.OldID {
		return fmt.Errorf("%w: rewrite of %q into %q", eventlog.ErrMalformedPayload, r.OldID, r.New.ID)
	}
	if err := applyGenerated(ctx, tx, e, r.New, r.OldID); err != nil {
		return err
	}
	return retireQuestion(ctx, tx, e, r.OldID, questions.RemovedReplaced)
}

func retireQuestion(ctx context.Context, tx *sql.Tx, e eventlog.Event, id, reason string) error {
	_, err := tx.ExecContext(ctx, `UPDATE questions SET removed_at_ns = ?, remove_reason = ? WHERE id = ? AND removed_at_ns IS NULL`,
		e.At.UnixNano(), reason, id)
	return err
}

// PendingRewrite is a reported Question still waiting for its rewrite, with
// every Report on it, oldest first.
type PendingRewrite struct {
	Question questions.Stored
	Reports  []questions.RewriteReport
}

// PendingRewrites returns the reported Questions that are not Retired yet,
// oldest Report first, one entry per Question however many times it was
// reported.
func PendingRewrites(ctx context.Context, q Querier) ([]PendingRewrite, error) {
	out, err := reportedQuestions(ctx, q)
	if err != nil {
		return nil, err
	}
	for i := range out {
		rs, err := QuestionReports(ctx, q, out[i].Question.ID)
		if err != nil {
			return nil, err
		}
		for _, r := range rs {
			out[i].Reports = append(out[i].Reports, questions.RewriteReport{Reason: r.Reason, Comment: r.Comment})
		}
		reasons, err := DisputeReasons(ctx, q, out[i].Question.ID)
		if err != nil {
			return nil, err
		}
		for _, reason := range reasons {
			out[i].Reports = append(out[i].Reports, questions.RewriteReport{Disputed: true, Comment: reason})
		}
	}
	return out, nil
}

// ReportRecord is a recorded Question Report.
type ReportRecord struct {
	ID         string
	QuestionID string
	ClaimID    string
	BlockID    string
	Position   int
	Reason     questions.ReportReason
	Comment    string
}

// QuestionReports returns the Reports on a Question, oldest first.
func QuestionReports(ctx context.Context, q Querier, questionID string) ([]ReportRecord, error) {
	rows, err := q.QueryContext(ctx, `SELECT event_id, question_id, claim_id, block_id, position, reason, comment
		FROM question_reports WHERE question_id = ? ORDER BY seq`, questionID)
	if err != nil {
		return nil, fmt.Errorf("read question reports: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []ReportRecord
	for rows.Next() {
		var r ReportRecord
		if err := rows.Scan(&r.ID, &r.QuestionID, &r.ClaimID, &r.BlockID, &r.Position, &r.Reason, &r.Comment); err != nil {
			return nil, fmt.Errorf("read question reports: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// skippedPositions marks the positions of block b that were reported instead
// of answered; a Report after an answer leaves its position answered.
func skippedPositions(ctx context.Context, q Querier, b *Block) error {
	b.Skipped = make([]bool, len(b.Items))
	rows, err := q.QueryContext(ctx, `SELECT r.position FROM question_reports r WHERE r.block_id = ?
		AND NOT EXISTS (SELECT 1 FROM review_answers a WHERE a.block_id = r.block_id AND a.position = r.position)`, b.ID)
	if err != nil {
		return fmt.Errorf("read block reports: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var pos int
		if err := rows.Scan(&pos); err != nil {
			return fmt.Errorf("read block reports: %w", err)
		}
		if pos >= 0 && pos < len(b.Skipped) {
			b.Skipped[pos] = true
		}
	}
	return rows.Err()
}

func reportedQuestions(ctx context.Context, q Querier) ([]PendingRewrite, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+questionColumns+` FROM questions q
		WHERE q.reported_at_ns IS NOT NULL AND q.removed_at_ns IS NULL ORDER BY q.reported_at_ns, q.seq`)
	if err != nil {
		return nil, fmt.Errorf("read pending rewrites: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []PendingRewrite
	for rows.Next() {
		s, err := scanQuestion(rows)
		if err != nil {
			return nil, fmt.Errorf("read pending rewrites: %w", err)
		}
		out = append(out, PendingRewrite{Question: s})
	}
	return out, rows.Err()
}

// DisputeReasons returns the reasons the user gave when disputing a
// Correction of the Question or of any Question it replaces (its rewrite
// lineage), oldest first.
func DisputeReasons(ctx context.Context, q Querier, questionID string) ([]string, error) {
	rows, err := q.QueryContext(ctx, `WITH RECURSIVE lineage(id) AS (
			SELECT ?
			UNION
			SELECT q.replaces FROM questions q JOIN lineage l ON q.id = l.id WHERE q.replaces <> ''
		)
		SELECT reason FROM question_disputes WHERE question_id IN (SELECT id FROM lineage) ORDER BY at_ns, seq`, questionID)
	if err != nil {
		return nil, fmt.Errorf("read dispute reasons: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, fmt.Errorf("read dispute reasons: %w", err)
		}
		out = append(out, s)
	}
	return out, rows.Err()
}
