package projection

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"

	fsrs "github.com/open-spaced-repetition/go-fsrs/v4"

	"github.com/us0p/alexandria-app/internal/applang"
	"github.com/us0p/alexandria-app/internal/focus"
	"github.com/us0p/alexandria-app/internal/library"
	"github.com/us0p/alexandria-app/internal/links"
	"github.com/us0p/alexandria-app/internal/llm"
	"github.com/us0p/alexandria-app/internal/questions"
	"github.com/us0p/alexandria-app/internal/review"
)

const activeClaim = `c.retired_at_ns IS NULL AND c.superseded_by IS NULL`

const questionColumns = `q.id, q.claim_id, q.format, q.tier, q.prompt, q.answer, q.options, q.correct, q.truth, q.prompt_version, q.model,
	q.input_tokens, q.output_tokens, q.total_tokens, q.seq, q.disputes, q.removed_at_ns IS NOT NULL,
	(SELECT COUNT(*) FROM review_answers a WHERE a.question_id = q.id), q.reported_at_ns IS NOT NULL AND q.removed_at_ns IS NULL, q.replaces`

func scanQuestion(rows interface{ Scan(dest ...any) error }) (questions.Stored, error) {
	var (
		s       questions.Stored
		options string
		truth   sql.NullBool
	)
	err := rows.Scan(&s.ID, &s.ClaimID, &s.Format, &s.Tier, &s.Prompt, &s.Answer, &options, &s.Correct, &truth, &s.PromptVersion, &s.Model,
		&s.Usage.Input, &s.Usage.Output, &s.Usage.Total, &s.Seq, &s.Disputes, &s.Removed, &s.Uses, &s.Reported, &s.Replaces)
	if err != nil {
		return s, err
	}
	if truth.Valid {
		t := truth.Bool
		s.Truth = &t
	}
	if err := json.Unmarshal([]byte(options), &s.Options); err != nil {
		return s, fmt.Errorf("options of question %s: %w", s.ID, err)
	}
	return s, nil
}

// QuestionPool returns every Question of a Claim, removed ones included, in
// generation order.
func QuestionPool(ctx context.Context, q Querier, claimID string) ([]questions.Stored, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+questionColumns+` FROM questions q WHERE q.claim_id = ? ORDER BY q.seq`, claimID)
	if err != nil {
		return nil, fmt.Errorf("read question pool: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []questions.Stored
	for rows.Next() {
		s, err := scanQuestion(rows)
		if err != nil {
			return nil, fmt.Errorf("read question pool: %w", err)
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// QuestionByID returns a stored Question.
func QuestionByID(ctx context.Context, q Querier, id string) (questions.Stored, bool, error) {
	s, err := scanQuestion(q.QueryRowContext(ctx, `SELECT `+questionColumns+` FROM questions q WHERE q.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return s, false, nil
	}
	if err != nil {
		return s, false, fmt.Errorf("read question: %w", err)
	}
	return s, true, nil
}

// ClozeDistractors returns the wrong words recorded for a cloze Question as
// shown in lang, or nil when none were recorded.
func ClozeDistractors(ctx context.Context, q Querier, questionID string, lang applang.Language) ([]string, error) {
	var words string
	err := q.QueryRowContext(ctx, `SELECT words FROM question_cloze_distractors WHERE question_id = ? AND language = ?`, questionID, string(lang)).Scan(&words)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read cloze distractors: %w", err)
	}
	var out []string
	if err := json.Unmarshal([]byte(words), &out); err != nil {
		return nil, fmt.Errorf("cloze distractors of %s: %w", questionID, err)
	}
	return out, nil
}

// TopicClaimTexts returns the texts of the active Claims of a Topic's Notes
// in the order they were extracted, and with topic "" those of every Note.
func TopicClaimTexts(ctx context.Context, q Querier, topic string) ([]string, error) {
	query := `SELECT c.text FROM claims c WHERE ` + activeClaim + ` ORDER BY c.seq`
	args := []any{}
	if topic != "" {
		query = `SELECT c.text FROM claims c WHERE ` + activeClaim + `
			AND EXISTS (SELECT 1 FROM notes n JOIN json_each(n.topics) t WHERE n.path = c.note_path AND t.type = 'text' AND t.value = ?)
			ORDER BY c.seq`
		args = append(args, topic)
	}
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("read claim texts: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil {
			return nil, fmt.Errorf("read claim texts: %w", err)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// LastQuestion returns the Question of a Claim's latest answer, or "".
func LastQuestion(ctx context.Context, q Querier, claimID string) (string, error) {
	var id string
	err := q.QueryRowContext(ctx, `SELECT question_id FROM review_answers WHERE claim_id = ? ORDER BY seq DESC LIMIT 1`, claimID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read last question: %w", err)
	}
	return id, nil
}

const cardColumns = `k.claim_id, k.due_ns, k.stability, k.difficulty, k.state, k.reps, k.lapses, k.scheduled_days, k.last_review_ns`

func scanCard(row interface{ Scan(dest ...any) error }) (review.InReview, error) {
	var (
		r                   review.InReview
		due, last           int64
		state               int
		reps, lapses, sched int64
	)
	if err := row.Scan(&r.ClaimID, &due, &r.Card.Stability, &r.Card.Difficulty, &state, &reps, &lapses, &sched, &last); err != nil {
		return r, err
	}
	r.Card.Due, r.Card.LastReview = fromUnixNano(due), fromUnixNano(last)
	r.Card.State = fsrs.State(state) //nolint:gosec // stored from an fsrs.State

	r.Card.Reps, r.Card.Lapses, r.Card.ScheduledDays = uint64(reps), uint64(lapses), uint64(sched) //nolint:gosec // stored from uint64
	return r, nil
}

// ReviewCards returns the cards of the active Claims that have entered
// review.
func ReviewCards(ctx context.Context, q Querier) ([]review.InReview, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+cardColumns+` FROM review_cards k JOIN claims c ON c.id = k.claim_id WHERE `+activeClaim+` ORDER BY c.seq`)
	if err != nil {
		return nil, fmt.Errorf("read cards: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []review.InReview
	for rows.Next() {
		r, err := scanCard(rows)
		if err != nil {
			return nil, fmt.Errorf("read cards: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// CardOf returns the card of a Claim, or a new card when it has not
// entered review.
func CardOf(ctx context.Context, q Querier, claimID string) (review.Card, error) {
	r, err := scanCard(q.QueryRowContext(ctx, `SELECT `+cardColumns+` FROM review_cards k WHERE k.claim_id = ?`, claimID))
	if errors.Is(err, sql.ErrNoRows) {
		return review.Replay(nil), nil
	}
	if err != nil {
		return review.Card{}, fmt.Errorf("read card: %w", err)
	}
	return r.Card, nil
}

// ReviewQueue returns the active Claims that have not entered review, oldest
// Note first (by when its path was first seen in a Scan), then in
// extraction order.
func ReviewQueue(ctx context.Context, q Querier) ([]string, error) {
	rows, err := q.QueryContext(ctx, `SELECT c.id FROM claims c LEFT JOIN review_note_age n ON n.path = c.note_path
		WHERE `+activeClaim+` AND NOT EXISTS (SELECT 1 FROM review_answers a WHERE a.claim_id = c.id)
		ORDER BY COALESCE(n.first_seen_ns, 9223372036854775807), c.note_path, c.seq`)
	if err != nil {
		return nil, fmt.Errorf("read review queue: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("read review queue: %w", err)
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// Recheck is an open Recheck flag.
type Recheck struct {
	ClaimID    string
	QuestionID string
}

// OpenRechecks returns the Recheck flags not cleared yet, on active Claims,
// oldest first, one per Claim.
func OpenRechecks(ctx context.Context, q Querier) ([]Recheck, error) {
	rows, err := q.QueryContext(ctx, `SELECT r.claim_id, r.question_id FROM review_rechecks r JOIN claims c ON c.id = r.claim_id
		WHERE r.cleared_at_ns IS NULL AND `+activeClaim+` ORDER BY r.flagged_at_ns, r.event_id`)
	if err != nil {
		return nil, fmt.Errorf("read rechecks: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []Recheck
	seen := map[string]bool{}
	for rows.Next() {
		var r Recheck
		if err := rows.Scan(&r.ClaimID, &r.QuestionID); err != nil {
			return nil, fmt.Errorf("read rechecks: %w", err)
		}
		if !seen[r.ClaimID] {
			seen[r.ClaimID] = true
			out = append(out, r)
		}
	}
	return out, rows.Err()
}

// IntroducedOn counts the Claims whose first answer was given in a block of
// day d: the Claims that entered review that day. Link items have their own
// intake (LinksIntroducedOn).
func IntroducedOn(ctx context.Context, q Querier, d review.Day) (int, error) {
	var n int
	err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM review_answers a
		WHERE a.day = ? AND a.claim_id NOT LIKE 'link:%' AND `+inDailyBlock+`
			AND a.seq = (SELECT MIN(b.seq) FROM review_answers b WHERE b.claim_id = a.claim_id)`, string(d)).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("count introduced claims: %w", err)
	}
	return n, nil
}

// AnswerRecord is a recorded answer and its Correction.
type AnswerRecord struct {
	ID          string
	BlockID     string
	Position    int
	ClaimID     string
	QuestionID  string
	Kind        review.ItemKind
	Answer      string
	Verdict     review.Verdict
	Explanation string
	Model       string
	Usage       llm.Usage
	At          time.Time
	Disputed    bool
	Voided      bool
	// Skipped is true for a skip ("Pular"): a Wrong answer with no response
	// that the model never corrected.
	Skipped bool
}

// Effective is the verdict that counts: correct after a Dispute.
func (a AnswerRecord) Effective() review.Verdict {
	if a.Disputed {
		return review.Correct
	}
	return a.Verdict
}

const answerColumns = `id, block_id, position, claim_id, question_id, kind, answer, verdict, explanation, model,
	input_tokens, output_tokens, total_tokens, at_ns, disputed_at_ns IS NOT NULL, voided_at_ns IS NOT NULL, skipped`

func scanAnswer(row interface{ Scan(dest ...any) error }) (AnswerRecord, error) {
	var (
		a  AnswerRecord
		ns int64
	)
	err := row.Scan(&a.ID, &a.BlockID, &a.Position, &a.ClaimID, &a.QuestionID, &a.Kind, &a.Answer, &a.Verdict, &a.Explanation, &a.Model,
		&a.Usage.Input, &a.Usage.Output, &a.Usage.Total, &ns, &a.Disputed, &a.Voided, &a.Skipped)
	a.At = fromUnixNano(ns)
	return a, err
}

// AnswerByID returns a recorded answer.
func AnswerByID(ctx context.Context, q Querier, id string) (AnswerRecord, bool, error) {
	a, err := scanAnswer(q.QueryRowContext(ctx, `SELECT `+answerColumns+` FROM review_answers WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return a, false, nil
	}
	if err != nil {
		return a, false, fmt.Errorf("read answer: %w", err)
	}
	return a, true, nil
}

// Block is a block of the Daily Review with its answers so far.
type Block struct {
	ID      string
	Day     review.Day
	Items   []review.BlockItem
	Answers []*AnswerRecord // aligned with Items; nil when unanswered
	// Skipped is aligned with Items: true for a Question the user
	// reported (a Question Report) instead of answering it.
	Skipped   []bool
	Completed bool
	// Kind is review.BlockDaily or review.BlockFocus, and Requested the
	// size a Focus Session was asked for (0 for the Daily Review).
	Kind      review.BlockKind
	Requested int
	XP        int
	// Rated counts the Question Feedback given after the block.
	Rated int
}

// countedBlock is the SQL predicate of a block that counts as completed for
// the Streak, the Streak Freezes, the Daily Missions and the Achievements:
// it is closed and at least one position was really answered, that is,
// neither reported nor skipped. A block whose every Question was reported or
// skipped closes, so the user can move on, but earns nothing.
const countedBlock = `completed_at_ns IS NOT NULL AND EXISTS (SELECT 1 FROM review_answers a WHERE a.block_id = review_blocks.id AND a.skipped = 0)`

// countedRun is countedBlock for a Challenge run (table challenge_runs): it
// was played to its end, completed or timed out (not abandoned), and at
// least one Question was really answered.
const countedRun = `finished_event IS NOT NULL AND abandoned = 0 AND EXISTS (SELECT 1 FROM challenge_answers a WHERE a.run_id = challenge_runs.id)`

// inDailyBlock is the SQL predicate of a review_answers row (alias a) given
// in a Daily Review block. A Focus Session's answers are not: the Claims
// they bring in do not use the daily intake of new Claims.
const inDailyBlock = `NOT EXISTS (SELECT 1 FROM review_blocks fb WHERE fb.id = a.block_id AND fb.kind = 'focus')`

// exerciseSources lists where a day's completed exercises come from, as
// SELECTs of their local day (column day). A day counts for the Streak, and
// is not missed by the Streak Freezes, when any source has a row for it.
// The Focus Session is a block of kind "focus", so countedBlock already
// counts it: a session with a real answer counts for the Streak, and one of
// only skips and Reports does not.
var exerciseSources = []string{
	`SELECT day FROM review_blocks WHERE ` + countedBlock,
	`SELECT day FROM challenge_runs WHERE ` + countedRun,
}

// exerciseDays is the SQL of every exercise completed, one row per exercise.
func exerciseDays() string { return strings.Join(exerciseSources, " UNION ALL ") }

// exercisesOn counts the exercises completed on day d.
func exercisesOn(ctx context.Context, q Querier, d review.Day) (int, error) {
	var n int
	if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM (`+exerciseDays()+`) WHERE day = ?`, string(d)).Scan(&n); err != nil {
		return 0, fmt.Errorf("read exercises of %s: %w", d, err)
	}
	return n, nil
}

// Answered counts the answered items.
func (b Block) Answered() int {
	n := 0
	for _, a := range b.Answers {
		if a != nil {
			n++
		}
	}
	return n
}

// Real counts the items really answered: skips ("Pular") do not count, nor
// do the Questions reported. A block with none earns no XP and does not
// count for the Streak or the Missions.
func (b Block) Real() int {
	n := 0
	for _, a := range b.Answers {
		if a != nil && !a.Skipped {
			n++
		}
	}
	return n
}

// Resolved counts the items answered or skipped by a Question Report.
func (b Block) Resolved() int {
	n := 0
	for i, a := range b.Answers {
		if a != nil || b.IsSkipped(i) {
			n++
		}
	}
	return n
}

// IsSkipped reports whether the item at pos was skipped by a Report.
func (b Block) IsSkipped(pos int) bool { return pos >= 0 && pos < len(b.Skipped) && b.Skipped[pos] }

// Next returns the position of the first item neither answered nor skipped,
// or -1.
func (b Block) Next() int {
	for i, a := range b.Answers {
		if a == nil && !b.IsSkipped(i) {
			return i
		}
	}
	return -1
}

// BlockByID returns a block with its items and answers.
func BlockByID(ctx context.Context, q Querier, id string) (Block, bool, error) {
	var (
		b         Block
		day       string
		completed sql.NullInt64
	)
	err := q.QueryRowContext(ctx, `SELECT id, day, completed_at_ns, xp, (SELECT COUNT(*) FROM question_feedback f WHERE f.block_id = review_blocks.id), kind, requested
		FROM review_blocks WHERE id = ?`, id).Scan(&b.ID, &day, &completed, &b.XP, &b.Rated, &b.Kind, &b.Requested)
	if errors.Is(err, sql.ErrNoRows) {
		return b, false, nil
	}
	if err != nil {
		return b, false, fmt.Errorf("read block: %w", err)
	}
	b.Day, b.Completed = review.Day(day), completed.Valid
	if err := blockItems(ctx, q, &b); err != nil {
		return b, false, err
	}
	if err := skippedPositions(ctx, q, &b); err != nil {
		return b, false, err
	}
	return b, true, nil
}

func blockItems(ctx context.Context, q Querier, b *Block) error {
	rows, err := q.QueryContext(ctx, `SELECT claim_id, question_id, kind, recheck FROM review_block_items WHERE block_id = ? ORDER BY position`, b.ID)
	if err != nil {
		return fmt.Errorf("read block items: %w", err)
	}
	for rows.Next() {
		var it review.BlockItem
		if err := rows.Scan(&it.ClaimID, &it.QuestionID, &it.Kind, &it.Recheck); err != nil {
			_ = rows.Close()
			return fmt.Errorf("read block items: %w", err)
		}
		b.Items = append(b.Items, it)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return fmt.Errorf("read block items: %w", err)
	}
	b.Answers = make([]*AnswerRecord, len(b.Items))
	rows, err = q.QueryContext(ctx, `SELECT `+answerColumns+` FROM review_answers WHERE block_id = ? ORDER BY position`, b.ID)
	if err != nil {
		return fmt.Errorf("read block answers: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		a, err := scanAnswer(rows)
		if err != nil {
			return fmt.Errorf("read block answers: %w", err)
		}
		if a.Position >= 0 && a.Position < len(b.Answers) {
			b.Answers[a.Position] = &a
		}
	}
	return rows.Err()
}

// OpenBlock returns the latest Daily Review block of day d that is not
// completed.
func OpenBlock(ctx context.Context, q Querier, d review.Day) (Block, bool, error) {
	var id string
	err := q.QueryRowContext(ctx, `SELECT id FROM review_blocks WHERE day = ? AND kind = '' AND completed_at_ns IS NULL ORDER BY seq DESC LIMIT 1`, string(d)).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return Block{}, false, nil
	}
	if err != nil {
		return Block{}, false, fmt.Errorf("read open block: %w", err)
	}
	return BlockByID(ctx, q, id)
}

// OpenFocusSession returns the latest Focus Session that is not completed,
// of any day: a session stays open until it is finished.
func OpenFocusSession(ctx context.Context, q Querier) (Block, bool, error) {
	var id string
	err := q.QueryRowContext(ctx, `SELECT id FROM review_blocks WHERE kind = 'focus' AND completed_at_ns IS NULL ORDER BY seq DESC LIMIT 1`).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return Block{}, false, nil
	}
	if err != nil {
		return Block{}, false, fmt.Errorf("read open focus session: %w", err)
	}
	return BlockByID(ctx, q, id)
}

// CurrentFocus returns the Focus the user saved: empty when none was
// recorded or it was cleared.
func CurrentFocus(ctx context.Context, q Querier) (focus.Focus, error) {
	var topics, notes string
	err := q.QueryRowContext(ctx, `SELECT topics, notes FROM focus_current WHERE id = 1`).Scan(&topics, &notes)
	if errors.Is(err, sql.ErrNoRows) {
		return focus.Focus{}, nil
	}
	if err != nil {
		return focus.Focus{}, fmt.Errorf("read focus: %w", err)
	}
	var f focus.Focus
	if err := json.Unmarshal([]byte(topics), &f.Topics); err != nil {
		return f, fmt.Errorf("focus topics: %w", err)
	}
	if err := json.Unmarshal([]byte(notes), &f.Notes); err != nil {
		return f, fmt.Errorf("focus notes: %w", err)
	}
	return f.Normalize(), nil
}

// ItemNotes returns, for every active Claim and every Link item, the paths
// of the Notes it comes from: one for a Claim, the two Notes of a Link item.
func ItemNotes(ctx context.Context, q Querier) (map[string][]string, error) {
	out := map[string][]string{}
	rows, err := q.QueryContext(ctx, `SELECT c.id, c.note_path FROM claims c WHERE `+activeClaim)
	if err != nil {
		return nil, fmt.Errorf("read claim notes: %w", err)
	}
	for rows.Next() {
		var id, p string
		if err := rows.Scan(&id, &p); err != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("read claim notes: %w", err)
		}
		out[id] = []string{p}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, fmt.Errorf("read claim notes: %w", err)
	}
	rows, err = q.QueryContext(ctx, `SELECT id, source_path, target_path FROM link_items`)
	if err != nil {
		return nil, fmt.Errorf("read link notes: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id, s, t string
		if err := rows.Scan(&id, &s, &t); err != nil {
			return nil, fmt.Errorf("read link notes: %w", err)
		}
		out[id] = []string{s, t}
	}
	return out, rows.Err()
}

// DayTotals are the Daily Review totals of a day.
type DayTotals struct {
	BlocksCompleted int
	XP              int
	// Answered counts the answers given in the day's blocks.
	Answered int
}

// TotalsOn returns the totals of day d.
func TotalsOn(ctx context.Context, q Querier, d review.Day) (DayTotals, error) {
	var t DayTotals
	err := q.QueryRowContext(ctx, `SELECT COUNT(*) FILTER (WHERE kind = ''), COALESCE(SUM(xp), 0) FROM review_blocks WHERE day = ? AND `+countedBlock, string(d)).
		Scan(&t.BlocksCompleted, &t.XP)
	if err != nil {
		return t, fmt.Errorf("read day totals: %w", err)
	}
	if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM review_answers WHERE day = ?`, string(d)).Scan(&t.Answered); err != nil {
		return t, fmt.Errorf("read day totals: %w", err)
	}
	return t, nil
}

// TotalXP returns the XP of every completed block.
func TotalXP(ctx context.Context, q Querier) (int, error) {
	var xp int
	if err := q.QueryRowContext(ctx, `SELECT COALESCE(SUM(xp), 0) FROM review_blocks WHERE completed_at_ns IS NOT NULL`).Scan(&xp); err != nil {
		return 0, fmt.Errorf("read xp: %w", err)
	}
	return xp, nil
}

// CompletedDays returns the days with at least one completed exercise (see
// exerciseSources), and the first day the user did any or started a block
// ("" when none).
func CompletedDays(ctx context.Context, q Querier) (map[review.Day]bool, review.Day, error) {
	rows, err := q.QueryContext(ctx, `SELECT DISTINCT day FROM (`+exerciseDays()+`)`)
	if err != nil {
		return nil, "", fmt.Errorf("read completed days: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[review.Day]bool{}
	for rows.Next() {
		var d string
		if err := rows.Scan(&d); err != nil {
			return nil, "", fmt.Errorf("read completed days: %w", err)
		}
		out[review.Day(d)] = true
	}
	if err := rows.Err(); err != nil {
		return nil, "", fmt.Errorf("read completed days: %w", err)
	}
	var first sql.NullString
	if err := q.QueryRowContext(ctx, `SELECT MIN(day) FROM (SELECT day FROM review_blocks UNION ALL `+exerciseDays()+`)`).Scan(&first); err != nil {
		return nil, "", fmt.Errorf("read first day: %w", err)
	}
	return out, review.Day(first.String), nil
}

// ClaimHistories returns, for every Claim that ever became active, when it
// was active, its answers and its Recheck flags: what decides whether a
// past day had anything due.
func ClaimHistories(ctx context.Context, q Querier) ([]review.ClaimHistory, error) {
	out, err := claimSpans(ctx, q)
	if err != nil {
		return nil, err
	}
	return withAnswersAndRechecks(ctx, q, out)
}

// ItemHistories returns the histories of every review item: the Claims
// (ClaimHistories) and the Link items (M8), whose answers and Recheck flags
// share the Review tables under the item id. A past day where only Link
// items were due is a day with something due, for the Streak and its
// Freezes.
func ItemHistories(ctx context.Context, q Querier) ([]review.ClaimHistory, error) {
	out, err := claimSpans(ctx, q)
	if err != nil {
		return nil, err
	}
	ls, err := linkSpans(ctx, q)
	if err != nil {
		return nil, err
	}
	return withAnswersAndRechecks(ctx, q, append(out, ls...))
}

func claimSpans(ctx context.Context, q Querier) ([]review.ClaimHistory, error) {
	rows, err := q.QueryContext(ctx, `SELECT id, extracted_at_ns, COALESCE(retired_at_ns, 0) FROM claims WHERE superseded_by IS NULL ORDER BY seq`)
	if err != nil {
		return nil, fmt.Errorf("read claim histories: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []review.ClaimHistory
	for rows.Next() {
		var (
			h         review.ClaimHistory
			from, end int64
		)
		if err := rows.Scan(&h.ClaimID, &from, &end); err != nil {
			return nil, fmt.Errorf("read claim histories: %w", err)
		}
		h.Active = review.Span{From: fromUnixNano(from), Until: fromUnixNano(end)}
		out = append(out, h)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read claim histories: %w", err)
	}
	return out, nil
}

// linkSpans returns when each Link item could be asked: from the moment it
// was recorded, its relation was known (typed, or first inferred) and both
// its Notes had a Claim, until it was Retired. An item answered earlier
// than that was askable by its first answer. An item never askable is left
// out: it never waited to enter review.
func linkSpans(ctx context.Context, q Querier) ([]review.ClaimHistory, error) {
	rows, err := q.QueryContext(ctx, `SELECT l.id, l.type, l.recorded_at_ns, COALESCE(l.retired_at_ns, 0),
			(SELECT MIN(r.at_ns) FROM link_relations r WHERE r.item_id = l.id),
			(SELECT MIN(c.extracted_at_ns) FROM claims c WHERE c.note_path = l.source_path),
			(SELECT MIN(c.extracted_at_ns) FROM claims c WHERE c.note_path = l.target_path),
			(SELECT MIN(a.at_ns) FROM review_answers a WHERE a.claim_id = l.id)
		FROM link_items l ORDER BY l.seq`)
	if err != nil {
		return nil, fmt.Errorf("read link histories: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []review.ClaimHistory
	for rows.Next() {
		var (
			id                       string
			typ                      library.LinkType
			recorded, retired        int64
			inferred, source, target sql.NullInt64
			answered                 sql.NullInt64
		)
		if err := rows.Scan(&id, &typ, &recorded, &retired, &inferred, &source, &target, &answered); err != nil {
			return nil, fmt.Errorf("read link histories: %w", err)
		}
		from, known := recorded, source.Valid && target.Valid
		from = max(from, source.Int64, target.Int64)
		if links.RelationOf(typ) == "" {
			known = known && inferred.Valid
			from = max(from, inferred.Int64)
		}
		switch {
		case answered.Valid && (!known || answered.Int64 < from):
			from = answered.Int64
		case !known:
			continue
		}
		out = append(out, review.ClaimHistory{ClaimID: id, Active: review.Span{From: fromUnixNano(from), Until: fromUnixNano(retired)}})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read link histories: %w", err)
	}
	return out, nil
}

// withAnswersAndRechecks fills in the answers and Recheck flags of the
// histories, by item id.
func withAnswersAndRechecks(ctx context.Context, q Querier, out []review.ClaimHistory) ([]review.ClaimHistory, error) {
	index := make(map[string]int, len(out))
	for i, h := range out {
		index[h.ClaimID] = i
	}
	rows, err := q.QueryContext(ctx, `SELECT claim_id, id, at_ns, kind, verdict, disputed_at_ns IS NOT NULL, voided_at_ns IS NOT NULL FROM review_answers ORDER BY seq`)
	if err != nil {
		return nil, fmt.Errorf("read claim histories: %w", err)
	}
	for rows.Next() {
		var (
			claimID string
			a       review.Answer
			ns      int64
		)
		if err := rows.Scan(&claimID, &a.ID, &ns, &a.Kind, &a.Verdict, &a.Disputed, &a.Voided); err != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("read claim histories: %w", err)
		}
		a.At = fromUnixNano(ns)
		if i, ok := index[claimID]; ok {
			out[i].Answers = append(out[i].Answers, a)
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, fmt.Errorf("read claim histories: %w", err)
	}

	rows, err = q.QueryContext(ctx, `SELECT claim_id, flagged_at_ns, COALESCE(cleared_at_ns, 0) FROM review_rechecks ORDER BY flagged_at_ns`)
	if err != nil {
		return nil, fmt.Errorf("read claim histories: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var (
			claimID   string
			from, end int64
		)
		if err := rows.Scan(&claimID, &from, &end); err != nil {
			return nil, fmt.Errorf("read claim histories: %w", err)
		}
		if i, ok := index[claimID]; ok {
			out[i].Rechecks = append(out[i].Rechecks, review.Span{From: fromUnixNano(from), Until: fromUnixNano(end)})
		}
	}
	return out, rows.Err()
}

// NoteOrigin is where a Note stands for the Question screen: its title (the
// file name when it has none) and its first Topic, "" when it has none.
type NoteOrigin struct {
	Title string
	Topic string
}

// NoteOriginOf returns the title and first Topic of the Note at path. A
// Note that is not in the cache yields its file name and no Topic.
func NoteOriginOf(ctx context.Context, q Querier, notePath string) (NoteOrigin, error) {
	var title, topics string
	err := q.QueryRowContext(ctx, `SELECT title, topics FROM notes WHERE path = ?`, notePath).Scan(&title, &topics)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return NoteOrigin{}, fmt.Errorf("read note origin: %w", err)
	}
	var list []string
	if topics != "" {
		if err := json.Unmarshal([]byte(topics), &list); err != nil {
			return NoteOrigin{}, fmt.Errorf("topics of %s: %w", notePath, err)
		}
	}
	o := NoteOrigin{Title: title}
	if o.Title == "" {
		o.Title = strings.TrimSuffix(path.Base(notePath), path.Ext(notePath))
	}
	if len(list) > 0 {
		o.Topic = list[0]
	}
	return o, nil
}
