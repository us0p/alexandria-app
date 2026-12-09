package projection

import (
	"context"
	"fmt"
	"time"

	"github.com/us0p/alexandria-app/internal/questions"
)

// RewriteReason is one reason that led to the rewrite of a Question: a
// Question Report ("Pergunta ruim") or a Dispute with a reason.
type RewriteReason struct {
	// Disputed is true for a Dispute, false for a Question Report.
	Disputed bool
	// Reason is the Report's reason; empty for a Dispute.
	Reason  questions.ReportReason
	Comment string
	At      time.Time
}

// RewriteOrigin is what a rewritten Question came from: the Question it
// replaces and why that one was rewritten.
type RewriteOrigin struct {
	Previous questions.Stored
	Reasons  []RewriteReason
}

// RewriteOriginOf returns the previous version of a rewritten Question and
// the reasons that triggered its rewrite, oldest first: the Reports on the
// previous version and the Disputes of its lineage (the reasons the rewrite
// prompt received). It reports false for a Question that replaces none.
func RewriteOriginOf(ctx context.Context, q Querier, questionID string) (RewriteOrigin, bool, error) {
	cur, ok, err := QuestionByID(ctx, q, questionID)
	if err != nil || !ok || cur.Replaces == "" {
		return RewriteOrigin{}, false, err
	}
	prev, ok, err := QuestionByID(ctx, q, cur.Replaces)
	if err != nil || !ok {
		return RewriteOrigin{}, false, err
	}
	out := RewriteOrigin{Previous: prev}
	rows, err := q.QueryContext(ctx, `WITH RECURSIVE lineage(id) AS (
			SELECT ?
			UNION
			SELECT q.replaces FROM questions q JOIN lineage l ON q.id = l.id WHERE q.replaces <> ''
		)
		SELECT 0, reason, comment, at_ns, seq FROM question_reports WHERE question_id = ?
		UNION ALL
		SELECT 1, '', reason, at_ns, seq FROM question_disputes WHERE question_id IN (SELECT id FROM lineage)
		ORDER BY 4, 5`, prev.ID, prev.ID)
	if err != nil {
		return out, false, fmt.Errorf("read rewrite reasons: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var (
			kind            int
			reason, comment string
			ns, seq         int64
		)
		if err := rows.Scan(&kind, &reason, &comment, &ns, &seq); err != nil {
			return out, false, fmt.Errorf("read rewrite reasons: %w", err)
		}
		out.Reasons = append(out.Reasons, RewriteReason{
			Disputed: kind == 1, Reason: questions.ReportReason(reason), Comment: comment, At: time.Unix(0, ns),
		})
	}
	return out, true, rows.Err()
}
