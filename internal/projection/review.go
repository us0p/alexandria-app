package projection

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/us0p/alexandria-app/internal/cache"
	"github.com/us0p/alexandria-app/internal/claims"
	"github.com/us0p/alexandria-app/internal/eventlog"
	"github.com/us0p/alexandria-app/internal/focus"
	"github.com/us0p/alexandria-app/internal/library"
	"github.com/us0p/alexandria-app/internal/questions"
	"github.com/us0p/alexandria-app/internal/review"
)

// Review projects the Question and Daily Review events: the Question Pools,
// Question Feedback, blocks, answers, Rechecks and every Claim's FSRS card.
//
// A card is never updated in place. Whenever an answer of a Claim is
// recorded, disputed or voided, the card is replayed from all the Claim's
// answers (review.Replay), so applying the log incrementally and rebuilding
// it from scratch give the same cards.
//
// It also records when each Note path was first seen in a Scan, which
// orders the queue of new Claims (oldest Note first).
//
// When a new Claim is matched to an older one (claim.matching,
// claim.match_resolved), its Questions, answers and Recheck flags move to
// the older Claim and that card is replayed, so the review history
// continues as one. Rows that arrive later for the new Claim follow it
// there too. A purged Claim's Questions, card and flags are dropped. Both
// read the claims table, so this projector must come after Claims.
type Review struct{}

// Name implements cache.Projector.
func (Review) Name() string { return "review" }

// Version implements cache.Projector.
func (Review) Version() int { return 7 }

// Migrate implements cache.Projector.
func (Review) Migrate(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `
	CREATE TABLE questions (
		id              TEXT PRIMARY KEY,
		claim_id        TEXT NOT NULL,
		format          TEXT NOT NULL,
		tier            TEXT NOT NULL,
		prompt          TEXT NOT NULL,
		answer          TEXT NOT NULL,
		options         TEXT NOT NULL,
		correct         INTEGER NOT NULL,
		truth           INTEGER,
		prompt_version  INTEGER NOT NULL,
		model           TEXT NOT NULL,
		input_tokens    INTEGER NOT NULL,
		output_tokens   INTEGER NOT NULL,
		total_tokens    INTEGER NOT NULL,
		generated_at_ns INTEGER NOT NULL,
		seq             INTEGER NOT NULL,
		disputes        INTEGER NOT NULL DEFAULT 0,
		removed_at_ns   INTEGER,
		remove_reason   TEXT,
		reported_at_ns  INTEGER,
		replaces        TEXT NOT NULL DEFAULT ''
	);
	CREATE INDEX questions_by_claim ON questions (claim_id);
	CREATE TABLE question_cloze_distractors (
		question_id TEXT NOT NULL,
		language    TEXT NOT NULL,
		words       TEXT NOT NULL,
		PRIMARY KEY (question_id, language)
	);
	CREATE TABLE question_feedback (
		event_id    TEXT PRIMARY KEY,
		question_id TEXT NOT NULL,
		answer_id   TEXT NOT NULL,
		block_id    TEXT NOT NULL,
		correctness INTEGER NOT NULL,
		clarity     INTEGER NOT NULL,
		relevance   INTEGER NOT NULL,
		at_ns       INTEGER NOT NULL
	);
	CREATE INDEX question_feedback_by_block ON question_feedback (block_id);
	CREATE TABLE question_reports (
		event_id    TEXT PRIMARY KEY,
		question_id TEXT NOT NULL,
		claim_id    TEXT NOT NULL,
		block_id    TEXT NOT NULL,
		position    INTEGER NOT NULL,
		reason      TEXT NOT NULL,
		comment     TEXT NOT NULL,
		seq         INTEGER NOT NULL,
		at_ns       INTEGER NOT NULL
	);
	CREATE INDEX question_reports_by_question ON question_reports (question_id, seq);
	CREATE INDEX question_reports_by_block ON question_reports (block_id, position);
	CREATE TABLE review_blocks (
		id              TEXT PRIMARY KEY,
		day             TEXT NOT NULL,
		size            INTEGER NOT NULL,
		started_at_ns   INTEGER NOT NULL,
		completed_at_ns INTEGER,
		xp              INTEGER NOT NULL DEFAULT 0,
		seq             INTEGER NOT NULL,
		kind            TEXT NOT NULL DEFAULT '',
		requested       INTEGER NOT NULL DEFAULT 0
	);
	CREATE INDEX review_blocks_by_day ON review_blocks (day);
	CREATE TABLE review_block_items (
		block_id    TEXT NOT NULL,
		position    INTEGER NOT NULL,
		claim_id    TEXT NOT NULL,
		question_id TEXT NOT NULL,
		kind        TEXT NOT NULL,
		recheck     INTEGER NOT NULL,
		PRIMARY KEY (block_id, position)
	);
	CREATE TABLE review_answers (
		id             TEXT PRIMARY KEY,
		block_id       TEXT NOT NULL,
		position       INTEGER NOT NULL,
		claim_id       TEXT NOT NULL,
		question_id    TEXT NOT NULL,
		kind           TEXT NOT NULL,
		answer         TEXT NOT NULL,
		verdict        TEXT NOT NULL,
		explanation    TEXT NOT NULL,
		prompt_version INTEGER NOT NULL,
		model          TEXT NOT NULL,
		input_tokens   INTEGER NOT NULL,
		output_tokens  INTEGER NOT NULL,
		total_tokens   INTEGER NOT NULL,
		day            TEXT NOT NULL,
		at_ns          INTEGER NOT NULL,
		seq            INTEGER NOT NULL,
		disputed_at_ns INTEGER,
		voided_at_ns   INTEGER,
		skipped        INTEGER NOT NULL DEFAULT 0
	);
	CREATE TABLE question_disputes (
		event_id    TEXT PRIMARY KEY,
		question_id TEXT NOT NULL,
		reason      TEXT NOT NULL,
		rewrite     INTEGER NOT NULL,
		seq         INTEGER NOT NULL,
		at_ns       INTEGER NOT NULL
	);
	CREATE INDEX question_disputes_by_question ON question_disputes (question_id, seq);
	CREATE INDEX review_answers_by_claim ON review_answers (claim_id, seq);
	CREATE INDEX review_answers_by_block ON review_answers (block_id, position);
	CREATE TABLE review_cards (
		claim_id       TEXT PRIMARY KEY,
		due_ns         INTEGER NOT NULL,
		stability      REAL NOT NULL,
		difficulty     REAL NOT NULL,
		state          INTEGER NOT NULL,
		reps           INTEGER NOT NULL,
		lapses         INTEGER NOT NULL,
		scheduled_days INTEGER NOT NULL,
		last_review_ns INTEGER NOT NULL
	);
	CREATE TABLE review_rechecks (
		event_id      TEXT PRIMARY KEY,
		claim_id      TEXT NOT NULL,
		question_id   TEXT NOT NULL,
		source        TEXT NOT NULL,
		flagged_at_ns INTEGER NOT NULL,
		cleared_at_ns INTEGER,
		cleared_by    TEXT
	);
	CREATE INDEX review_rechecks_by_claim ON review_rechecks (claim_id);
	CREATE TABLE focus_current (
		id       INTEGER PRIMARY KEY CHECK (id = 1),
		topics   TEXT NOT NULL,
		notes    TEXT NOT NULL,
		event_id TEXT NOT NULL,
		at_ns    INTEGER NOT NULL
	);
	CREATE TABLE review_note_age (
		path          TEXT PRIMARY KEY,
		first_seen_ns INTEGER NOT NULL
	);`)
	return err
}

// Apply implements cache.Projector.
func (Review) Apply(ctx context.Context, tx *sql.Tx, e eventlog.Event) error {
	if q, ok, err := questions.GeneratedKind.Decode(e); err != nil || ok {
		if err != nil {
			return err
		}
		return applyGenerated(ctx, tx, e, q, "")
	}
	if d, ok, err := questions.DistractorsKind.Decode(e); err != nil || ok {
		if err != nil {
			return err
		}
		return applyDistractors(ctx, tx, d)
	}
	if r, ok, err := questions.ReportedKind.Decode(e); err != nil || ok {
		if err != nil {
			return err
		}
		return applyReported(ctx, tx, e, r)
	}
	if r, ok, err := questions.RewrittenKind.Decode(e); err != nil || ok {
		if err != nil {
			return err
		}
		return applyRewritten(ctx, tx, e, r)
	}
	if r, ok, err := questions.RetiredKind.Decode(e); err != nil || ok {
		if err != nil {
			return err
		}
		return retireQuestion(ctx, tx, e, r.QuestionID, r.Reason)
	}
	if f, ok, err := questions.FeedbackKind.Decode(e); err != nil || ok {
		if err != nil {
			return err
		}
		return applyFeedback(ctx, tx, e, f)
	}
	if s, ok, err := focus.SetKind.Decode(e); err != nil || ok {
		if err != nil {
			return err
		}
		return applyFocus(ctx, tx, e, s.Focus)
	}
	if b, ok, err := review.BlockStartedKind.Decode(e); err != nil || ok {
		if err != nil {
			return err
		}
		return applyBlockStarted(ctx, tx, e, b)
	}
	if a, ok, err := review.AnsweredKind.Decode(e); err != nil || ok {
		if err != nil {
			return err
		}
		return applyAnswered(ctx, tx, e, a)
	}
	if d, ok, err := review.DisputedKind.Decode(e); err != nil || ok {
		if err != nil {
			return err
		}
		return applyDisputed(ctx, tx, e, d)
	}
	if c, ok, err := review.BlockCompletedKind.Decode(e); err != nil || ok {
		if err != nil {
			return err
		}
		// A block with no real answer (every position reported or skipped)
		// closes but awards no XP, whatever the event says. The block moves
		// to the local day it was completed on (the event's Day; blocks
		// completed before it carry the day they started): a Focus Session
		// can be resumed on a later day, and the exercise counts for the Streak,
		// the XP and the Missions on the day it was finished.
		_, err = tx.ExecContext(ctx, `UPDATE review_blocks SET completed_at_ns = ?,
			xp = CASE WHEN EXISTS (SELECT 1 FROM review_answers a WHERE a.block_id = review_blocks.id AND a.skipped = 0) THEN ? ELSE 0 END,
			day = CASE WHEN ? = '' THEN day ELSE ? END
			WHERE id = ? AND completed_at_ns IS NULL`,
			e.At.UnixNano(), c.XP, c.Day, c.Day, c.BlockID)
		return err
	}
	if r, ok, err := review.RecheckFlaggedKind.Decode(e); err != nil || ok {
		if err != nil {
			return err
		}
		claimID, err := CanonicalClaim(ctx, tx, r.ClaimID)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO review_rechecks (event_id, claim_id, question_id, source, flagged_at_ns) VALUES (?, ?, ?, ?, ?)
			ON CONFLICT (event_id) DO NOTHING`, e.ID, claimID, r.QuestionID, r.Source, e.At.UnixNano())
		return err
	}
	if m, ok, err := claims.MatchingKind.Decode(e); err != nil || ok {
		if err != nil {
			return err
		}
		return moveMatched(ctx, tx, m.ClaimID)
	}
	if m, ok, err := claims.MatchResolvedKind.Decode(e); err != nil || ok {
		if err != nil {
			return err
		}
		return moveMatched(ctx, tx, m.ClaimID)
	}
	if p, ok, err := claims.PurgedKind.Decode(e); err != nil || ok {
		if err != nil {
			return err
		}
		return dropPurged(ctx, tx, p)
	}
	scan, ok, err := library.ScanAppliedKind.Decode(e)
	if err != nil || !ok {
		return err
	}
	for _, r := range scan.Renamed {
		if _, err := tx.ExecContext(ctx, `UPDATE OR REPLACE review_note_age SET path = ? WHERE path = ?`, r.To, r.From); err != nil {
			return err
		}
	}
	for _, n := range scan.Notes {
		if _, err := tx.ExecContext(ctx, `INSERT INTO review_note_age (path, first_seen_ns) VALUES (?, ?) ON CONFLICT (path) DO NOTHING`, n.Path, e.At.UnixNano()); err != nil {
			return err
		}
	}
	return nil
}

func applyGenerated(ctx context.Context, tx *sql.Tx, e eventlog.Event, q questions.Question, replaces string) error {
	if q.ID == "" || q.ClaimID == "" || !q.Format.Valid() {
		return fmt.Errorf("%w: question without id, Claim or format", eventlog.ErrMalformedPayload)
	}
	options, err := json.Marshal(q.Options)
	if err != nil {
		return err
	}
	var truth any
	if q.Truth != nil {
		truth = *q.Truth
	}
	claimID, err := CanonicalClaim(ctx, tx, q.ClaimID)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO questions
		(id, claim_id, format, tier, prompt, answer, options, correct, truth, prompt_version, model, input_tokens, output_tokens, total_tokens, generated_at_ns, replaces, seq)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, (SELECT COUNT(*) FROM questions))
		ON CONFLICT (id) DO NOTHING`,
		q.ID, claimID, q.Format, q.Tier, q.Prompt, q.Answer, string(options), q.Correct, truth, q.PromptVersion, q.Model,
		q.Usage.Input, q.Usage.Output, q.Usage.Total, e.At.UnixNano(), replaces)
	return err
}

// applyDistractors keeps the first words recorded for a Question in a
// language: the choices of a cloze must not change once they were shown.
func applyDistractors(ctx context.Context, tx *sql.Tx, d questions.ClozeDistractors) error {
	if d.QuestionID == "" || len(d.Words) == 0 {
		return fmt.Errorf("%w: cloze distractors without a question or words", eventlog.ErrMalformedPayload)
	}
	words, err := json.Marshal(d.Words)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO question_cloze_distractors (question_id, language, words) VALUES (?, ?, ?)
		ON CONFLICT (question_id, language) DO NOTHING`, d.QuestionID, string(d.Language), string(words))
	return err
}

func applyFeedback(ctx context.Context, tx *sql.Tx, e eventlog.Event, f questions.Feedback) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO question_feedback (event_id, question_id, answer_id, block_id, correctness, clarity, relevance, at_ns)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT (event_id) DO NOTHING`,
		e.ID, f.QuestionID, f.AnswerID, f.BlockID, f.Correctness, f.Clarity, f.Relevance, e.At.UnixNano())
	if err != nil || !f.Low() {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE questions SET removed_at_ns = ?, remove_reason = ? WHERE id = ? AND removed_at_ns IS NULL`,
		e.At.UnixNano(), questions.RemovedLowCorrectness, f.QuestionID); err != nil {
		return err
	}
	// Void the answer the Feedback was given after: by its id, or the
	// Question's answer in that block.
	var claimID string
	err = tx.QueryRowContext(ctx, `UPDATE review_answers SET voided_at_ns = ?
		WHERE voided_at_ns IS NULL AND question_id = ? AND (id = ? OR (? = '' AND block_id = ?))
		RETURNING claim_id`, e.At.UnixNano(), f.QuestionID, f.AnswerID, f.AnswerID, f.BlockID).Scan(&claimID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return replayCard(ctx, tx, claimID)
}

func applyBlockStarted(ctx context.Context, tx *sql.Tx, e eventlog.Event, b review.BlockStarted) error {
	res, err := tx.ExecContext(ctx, `INSERT INTO review_blocks (id, day, size, started_at_ns, kind, requested, seq) VALUES (?, ?, ?, ?, ?, ?, (SELECT COUNT(*) FROM review_blocks))
		ON CONFLICT (id) DO NOTHING`, e.ID, b.Day, len(b.Items), e.At.UnixNano(), b.Kind, b.Size)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil
	}
	for i, it := range b.Items {
		claimID, err := CanonicalClaim(ctx, tx, it.ClaimID)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO review_block_items (block_id, position, claim_id, question_id, kind, recheck) VALUES (?, ?, ?, ?, ?, ?)`,
			e.ID, i, claimID, it.QuestionID, it.Kind, it.Recheck); err != nil {
			return err
		}
	}
	return nil
}

func applyAnswered(ctx context.Context, tx *sql.Tx, e eventlog.Event, a review.Answered) error {
	// Only the first answer to a block's Question counts: a second one
	// (from another device answering the same block) is ignored.
	var day string
	err := tx.QueryRowContext(ctx, `SELECT day FROM review_blocks WHERE id = ?`, a.BlockID).Scan(&day)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%w: answer to unknown block %s", cache.ErrSkipEvent, a.BlockID)
	}
	if err != nil {
		return err
	}
	var exists int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM review_answers WHERE block_id = ? AND position = ?`, a.BlockID, a.Position).Scan(&exists); err != nil {
		return err
	}
	if exists > 0 {
		return nil
	}
	if a.ClaimID, err = CanonicalClaim(ctx, tx, a.ClaimID); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO review_answers
		(id, block_id, position, claim_id, question_id, kind, answer, verdict, explanation, prompt_version, model, input_tokens, output_tokens, total_tokens, day, at_ns, skipped, seq)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, (SELECT COUNT(*) FROM review_answers))
		ON CONFLICT (id) DO NOTHING`,
		e.ID, a.BlockID, a.Position, a.ClaimID, a.QuestionID, a.Kind, a.Answer, a.Verdict, a.Explanation, a.PromptVersion, a.Model,
		a.Usage.Input, a.Usage.Output, a.Usage.Total, day, e.At.UnixNano(), a.Skip)
	if err != nil {
		return err
	}
	// Any answer applied after a flag clears it: events are applied in log
	// order, so a flag still open here was raised before this answer.
	if _, err := tx.ExecContext(ctx, `UPDATE review_rechecks SET cleared_at_ns = ?, cleared_by = ?
		WHERE claim_id = ? AND cleared_at_ns IS NULL`, e.At.UnixNano(), e.ID, a.ClaimID); err != nil {
		return err
	}
	return replayCard(ctx, tx, a.ClaimID)
}

func applyDisputed(ctx context.Context, tx *sql.Tx, e eventlog.Event, d review.Disputed) error {
	var claimID, questionID string
	err := tx.QueryRowContext(ctx, `UPDATE review_answers SET disputed_at_ns = ?
		WHERE id = ? AND disputed_at_ns IS NULL AND verdict <> ?
		RETURNING claim_id, question_id`, e.At.UnixNano(), d.AnswerID, review.Correct).Scan(&claimID, &questionID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE questions SET disputes = disputes + 1 WHERE id = ?`, questionID); err != nil {
		return err
	}
	if reason := strings.TrimSpace(d.Reason); reason != "" {
		if _, err := tx.ExecContext(ctx, `INSERT INTO question_disputes (event_id, question_id, reason, rewrite, seq, at_ns)
			VALUES (?, ?, ?, ?, (SELECT COUNT(*) FROM question_disputes), ?) ON CONFLICT (event_id) DO NOTHING`,
			e.ID, questionID, reason, d.Rewrite, e.At.UnixNano()); err != nil {
			return err
		}
	}
	if d.Rewrite {
		// Queued for the background rewrite exactly like a Question Report:
		// excluded from sessions until its replacement exists.
		if _, err := tx.ExecContext(ctx, `UPDATE questions SET reported_at_ns = ? WHERE id = ? AND reported_at_ns IS NULL AND removed_at_ns IS NULL`,
			e.At.UnixNano(), questionID); err != nil {
			return err
		}
	}
	return replayCard(ctx, tx, claimID)
}

// moveMatched moves the review rows of a Claim that now continues as an
// older one (see Claims) to that Claim, and replays its card.
func moveMatched(ctx context.Context, tx *sql.Tx, from string) error {
	to, err := CanonicalClaim(ctx, tx, from)
	if err != nil || to == from {
		return err
	}
	for _, stmt := range []string{
		`UPDATE questions SET claim_id = ? WHERE claim_id = ?`,
		`UPDATE review_answers SET claim_id = ? WHERE claim_id = ?`,
		`UPDATE review_block_items SET claim_id = ? WHERE claim_id = ?`,
		`UPDATE review_rechecks SET claim_id = ? WHERE claim_id = ?`,
	} {
		if _, err := tx.ExecContext(ctx, stmt, to, from); err != nil {
			return fmt.Errorf("move matched claim: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM review_cards WHERE claim_id = ?`, from); err != nil {
		return err
	}
	var answered int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM review_answers WHERE claim_id = ?`, to).Scan(&answered); err != nil {
		return err
	}
	if answered == 0 {
		return nil
	}
	return replayCard(ctx, tx, to)
}

// dropPurged drops the Questions, card and Recheck flags of the purged
// Claims. Answers stay: they are the history of past days and blocks.
func dropPurged(ctx context.Context, tx *sql.Tx, p claims.Purged) error {
	for _, id := range p.ClaimIDs {
		var purged int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM claim_purges WHERE claim_id = ?`, id).Scan(&purged); err != nil {
			return err
		}
		if purged == 0 {
			continue
		}
		for _, stmt := range []string{
			`DELETE FROM questions WHERE claim_id = ?`,
			`DELETE FROM review_cards WHERE claim_id = ?`,
			`DELETE FROM review_rechecks WHERE claim_id = ?`,
		} {
			if _, err := tx.ExecContext(ctx, stmt, id); err != nil {
				return fmt.Errorf("purge claim: %w", err)
			}
		}
	}
	return nil
}

// replayCard recomputes a Claim's card from all its answers.
func replayCard(ctx context.Context, tx *sql.Tx, claimID string) error {
	answers, err := claimAnswers(ctx, tx, claimID)
	if err != nil {
		return err
	}
	c := review.Replay(answers)
	_, err = tx.ExecContext(ctx, `INSERT INTO review_cards (claim_id, due_ns, stability, difficulty, state, reps, lapses, scheduled_days, last_review_ns)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (claim_id) DO UPDATE SET due_ns = excluded.due_ns, stability = excluded.stability, difficulty = excluded.difficulty,
			state = excluded.state, reps = excluded.reps, lapses = excluded.lapses, scheduled_days = excluded.scheduled_days,
			last_review_ns = excluded.last_review_ns`,
		claimID, unixNano(c.Due), c.Stability, c.Difficulty, int(c.State), int64(c.Reps), int64(c.Lapses), int64(c.ScheduledDays), unixNano(c.LastReview)) //nolint:gosec // FSRS counters are small
	return err
}

// unixNano stores the zero time as 0, so "due at once" round-trips.
func unixNano(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixNano()
}

func fromUnixNano(ns int64) time.Time {
	if ns == 0 {
		return time.Time{}
	}
	return time.Unix(0, ns).UTC()
}

func claimAnswers(ctx context.Context, q Querier, claimID string) ([]review.Answer, error) {
	rows, err := q.QueryContext(ctx, `SELECT id, at_ns, kind, verdict, disputed_at_ns IS NOT NULL, voided_at_ns IS NOT NULL
		FROM review_answers WHERE claim_id = ? ORDER BY seq`, claimID)
	if err != nil {
		return nil, fmt.Errorf("read answers: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []review.Answer
	for rows.Next() {
		var (
			a  review.Answer
			ns int64
		)
		if err := rows.Scan(&a.ID, &ns, &a.Kind, &a.Verdict, &a.Disputed, &a.Voided); err != nil {
			return nil, fmt.Errorf("read answers: %w", err)
		}
		a.At = fromUnixNano(ns)
		out = append(out, a)
	}
	return out, rows.Err()
}

// applyFocus keeps the last Focus: events are applied in log order, so the
// last one applied is the one every device agrees on.
func applyFocus(ctx context.Context, tx *sql.Tx, e eventlog.Event, f focus.Focus) error {
	f = f.Normalize()
	topics, err := json.Marshal(append([]string{}, f.Topics...))
	if err != nil {
		return err
	}
	notes, err := json.Marshal(append([]string{}, f.Notes...))
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO focus_current (id, topics, notes, event_id, at_ns) VALUES (1, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET topics = excluded.topics, notes = excluded.notes, event_id = excluded.event_id, at_ns = excluded.at_ns`,
		string(topics), string(notes), e.ID, e.At.UnixNano())
	return err
}
