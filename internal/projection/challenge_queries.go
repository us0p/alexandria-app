package projection

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/us0p/alexandria-app/internal/challenge"
)

func jsonText(v any) (string, error) {
	b, err := json.Marshal(v)
	return string(b), err
}

// ChallengeRun is a run as recorded: its draw and answers and, once it
// has ended, its Outcome and Reward.
type ChallengeRun struct {
	ID        string
	Challenge challenge.Challenge
	Budget    time.Duration
	StartedAt time.Time
	// Seed is the run's seed, which fixes the order of each Question's options.
	Seed   uint64
	Status challenge.Status
	Items  []challenge.Item
	// Answers are the answers given in time, in order.
	Answers []ChallengeAnswer
	// Set once the run has ended.
	Day       string
	Abandoned bool
	Outcome   *challenge.Outcome
	Reward    *challenge.Reward
}

// ChallengeAnswer is one recorded answer of a run.
type ChallengeAnswer struct {
	Position   int
	ClaimID    string
	QuestionID string
	Response   string
	Correct    bool
	At         time.Duration
}

// Finished reports whether the run has ended.
func (r ChallengeRun) Finished() bool { return r.Status != challenge.StatusInProgress }

// Run rebuilds the run's rules state (challenge.Resume) from the record.
func (r ChallengeRun) Run() (challenge.Run, error) {
	ids := make([]string, len(r.Items))
	for i, it := range r.Items {
		ids[i] = it.QuestionID
	}
	answers := make([]challenge.Answer, len(r.Answers))
	for i, a := range r.Answers {
		answers[i] = challenge.Answer{QuestionID: a.QuestionID, Correct: a.Correct, At: a.At}
	}
	return challenge.Resume(r.Challenge, ids, r.Budget, answers)
}

const challengeRunColumns = `id, kind, topic, level, budget_ns, started_at_ns, status, seed, COALESCE(day, ''), abandoned, COALESCE(outcome, ''), COALESCE(reward, '')`

func scanChallengeRun(row interface{ Scan(dest ...any) error }) (ChallengeRun, error) {
	var (
		r               ChallengeRun
		budget, started int64
		outcome, reward string
		status, kind    string
		seed            string
		level           int
	)
	if err := row.Scan(&r.ID, &kind, &r.Challenge.Topic, &level, &budget, &started, &status, &seed, &r.Day, &r.Abandoned, &outcome, &reward); err != nil {
		return r, err
	}
	r.Seed, _ = strconv.ParseUint(seed, 10, 64)
	r.Challenge.Kind, r.Challenge.Level = challenge.Kind(kind), challenge.Level(level)
	r.Budget, r.StartedAt, r.Status = time.Duration(budget), time.Unix(0, started).UTC(), challenge.Status(status)
	if outcome != "" {
		r.Outcome = &challenge.Outcome{}
		if err := json.Unmarshal([]byte(outcome), r.Outcome); err != nil {
			return r, fmt.Errorf("challenge run %s: outcome: %w", r.ID, err)
		}
	}
	if reward != "" {
		r.Reward = &challenge.Reward{}
		if err := json.Unmarshal([]byte(reward), r.Reward); err != nil {
			return r, fmt.Errorf("challenge run %s: reward: %w", r.ID, err)
		}
	}
	return r, nil
}

// ChallengeRunByID returns a run with its items and answers.
func ChallengeRunByID(ctx context.Context, q Querier, id string) (ChallengeRun, bool, error) {
	r, err := scanChallengeRun(q.QueryRowContext(ctx, `SELECT `+challengeRunColumns+` FROM challenge_runs WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return r, false, nil
	}
	if err != nil {
		return r, false, fmt.Errorf("read challenge run: %w", err)
	}
	if err := challengeRunDetails(ctx, q, &r); err != nil {
		return r, false, err
	}
	return r, true, nil
}

func challengeRunDetails(ctx context.Context, q Querier, r *ChallengeRun) error {
	rows, err := q.QueryContext(ctx, `SELECT claim_id, question_id FROM challenge_run_items WHERE run_id = ? ORDER BY position`, r.ID)
	if err != nil {
		return fmt.Errorf("read challenge items: %w", err)
	}
	for rows.Next() {
		var it challenge.Item
		if err := rows.Scan(&it.ClaimID, &it.QuestionID); err != nil {
			_ = rows.Close()
			return fmt.Errorf("read challenge items: %w", err)
		}
		r.Items = append(r.Items, it)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return fmt.Errorf("read challenge items: %w", err)
	}
	rows, err = q.QueryContext(ctx, `SELECT position, claim_id, question_id, response, correct, at_ns FROM challenge_answers WHERE run_id = ? ORDER BY position`, r.ID)
	if err != nil {
		return fmt.Errorf("read challenge answers: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var (
			a  ChallengeAnswer
			at int64
		)
		if err := rows.Scan(&a.Position, &a.ClaimID, &a.QuestionID, &a.Response, &a.Correct, &at); err != nil {
			return fmt.Errorf("read challenge answers: %w", err)
		}
		a.At = time.Duration(at)
		r.Answers = append(r.Answers, a)
	}
	return rows.Err()
}

// OpenChallengeRuns returns the ids of the runs still in progress, oldest
// first.
func OpenChallengeRuns(ctx context.Context, q Querier) ([]string, error) {
	rows, err := q.QueryContext(ctx, `SELECT id FROM challenge_runs WHERE status = ? ORDER BY seq`, challenge.StatusInProgress)
	if err != nil {
		return nil, fmt.Errorf("read open challenge runs: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("read open challenge runs: %w", err)
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// ChallengeXPOn returns the XP the runs that ended on day d earned.
func ChallengeXPOn(ctx context.Context, q Querier, day string) (int, error) {
	var xp int
	if err := q.QueryRowContext(ctx, `SELECT COALESCE(SUM(xp), 0) FROM challenge_runs WHERE day = ?`, day).Scan(&xp); err != nil {
		return 0, fmt.Errorf("read challenge xp: %w", err)
	}
	return xp, nil
}

// ChallengeXPTotal returns the XP every run earned.
func ChallengeXPTotal(ctx context.Context, q Querier) (int, error) {
	var xp int
	if err := q.QueryRowContext(ctx, `SELECT COALESCE(SUM(xp), 0) FROM challenge_runs WHERE finished_event IS NOT NULL`).Scan(&xp); err != nil {
		return 0, fmt.Errorf("read challenge xp: %w", err)
	}
	return xp, nil
}

// ImpecavelRuns returns the ids of the runs that met the "Impecável"
// condition, oldest first.
func ImpecavelRuns(ctx context.Context, q Querier) ([]string, error) {
	rows, err := q.QueryContext(ctx, `SELECT run_id FROM challenge_impecavel ORDER BY at_ns, event_id`)
	if err != nil {
		return nil, fmt.Errorf("read impecável: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("read impecável: %w", err)
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// TopicClaims is a Topic with its active Claims and those the user has
// answered at least once in the Daily Review.
type TopicClaims struct {
	Topic  string
	Claims int
	// Seen lists the seen Claims, in extraction order.
	Seen []string
}

// ChallengeTopics returns every Topic of the current Notes, sorted by name,
// with its active Claims and the ones already seen in the Daily Review.
func ChallengeTopics(ctx context.Context, q Querier) ([]TopicClaims, error) {
	rows, err := q.QueryContext(ctx, `SELECT t.value, c.id,
			c.id IS NOT NULL AND EXISTS (SELECT 1 FROM review_answers a WHERE a.claim_id = c.id)
		FROM notes n JOIN json_each(n.topics) t
		LEFT JOIN claims c ON c.note_path = n.path AND c.retired_at_ns IS NULL AND c.superseded_by IS NULL
		WHERE t.type = 'text'
		ORDER BY t.value, c.seq`)
	if err != nil {
		return nil, fmt.Errorf("read topic claims: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []TopicClaims
	for rows.Next() {
		var (
			topic string
			claim sql.NullString
			seen  bool
		)
		if err := rows.Scan(&topic, &claim, &seen); err != nil {
			return nil, fmt.Errorf("read topic claims: %w", err)
		}
		if len(out) == 0 || out[len(out)-1].Topic != topic {
			out = append(out, TopicClaims{Topic: topic})
		}
		tc := &out[len(out)-1]
		if claim.Valid {
			tc.Claims++
			if seen {
				tc.Seen = append(tc.Seen, claim.String)
			}
		}
	}
	return out, rows.Err()
}
