package projection

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/us0p/alexandria-app/internal/cache"
	"github.com/us0p/alexandria-app/internal/challenge"
	"github.com/us0p/alexandria-app/internal/eventlog"
)

// Challenges projects the Challenge events: every run with its drawn
// Questions and answers, the per-Topic Progress (completions and Personal
// Records of each level) and the runs that met the "Impecável" condition.
//
// A run's id is the id of its challenge.started event. Only the first
// answer to a position and the first challenge.finished of a run count.
//
// Progress and Rewards are never recorded, only derived: each
// challenge.finished applies its Outcome to the Topic's Progress with
// challenge.Progress.Apply, and the Reward that returns (XP, Coins, new
// record, unlock) is what the run earned. The cache applies events in
// eventlog.Compare order and rebuilds when a sync delivers an event that
// sorts before one already applied, so the Rewards are a deterministic
// function of the merged log: when two devices first-complete a level
// offline, only the run that sorts first is the first completion, and the
// level's Coins are credited once. The Coins of a run count in CoinBalance.
type Challenges struct{}

// Name implements cache.Projector.
func (Challenges) Name() string { return "challenges" }

// Version implements cache.Projector. Version 3 derives the Rewards under
// challenge.PartialXPUntilCompleted. Version 4 adds the flawless rule and the
// best score of each level (M12). Older caches rebuild.
func (Challenges) Version() int { return 4 }

// Migrate implements cache.Projector.
func (Challenges) Migrate(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `
	CREATE TABLE challenge_runs (
		id               TEXT PRIMARY KEY,
		kind             TEXT NOT NULL,
		topic            TEXT NOT NULL,
		level            INTEGER NOT NULL,
		questions        INTEGER NOT NULL,
		budget_ns        INTEGER NOT NULL,
		started_at_ns    INTEGER NOT NULL,
		seed             TEXT NOT NULL,
		seq              INTEGER NOT NULL,
		status           TEXT NOT NULL,
		finished_event   TEXT,
		finished_at_ns   INTEGER,
		day              TEXT,
		abandoned        INTEGER NOT NULL DEFAULT 0,
		outcome          TEXT,
		reward           TEXT,
		xp               INTEGER NOT NULL DEFAULT 0,
		coins            INTEGER NOT NULL DEFAULT 0,
		cleared          INTEGER NOT NULL DEFAULT 0
	);
	CREATE INDEX challenge_runs_by_status ON challenge_runs (status);
	CREATE INDEX challenge_runs_by_day ON challenge_runs (day);
	CREATE TABLE challenge_run_items (
		run_id      TEXT NOT NULL,
		position    INTEGER NOT NULL,
		claim_id    TEXT NOT NULL,
		question_id TEXT NOT NULL,
		PRIMARY KEY (run_id, position)
	);
	CREATE TABLE challenge_answers (
		run_id      TEXT NOT NULL,
		position    INTEGER NOT NULL,
		event_id    TEXT NOT NULL,
		claim_id    TEXT NOT NULL,
		question_id TEXT NOT NULL,
		response    TEXT NOT NULL,
		correct     INTEGER NOT NULL,
		at_ns       INTEGER NOT NULL,
		PRIMARY KEY (run_id, position)
	);
	CREATE TABLE challenge_progress (
		kind                TEXT NOT NULL,
		topic               TEXT NOT NULL,
		level               INTEGER NOT NULL,
		completions         INTEGER NOT NULL,
		record_combo        INTEGER,
		record_questions    INTEGER,
		record_multiplier   REAL,
		record_time_left_ns INTEGER,
		best_correct        INTEGER NOT NULL DEFAULT 0,
		best_questions      INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (kind, topic, level)
	);
	CREATE TABLE challenge_impecavel (
		event_id TEXT PRIMARY KEY,
		run_id   TEXT NOT NULL,
		kind     TEXT NOT NULL,
		topic    TEXT NOT NULL,
		level    INTEGER NOT NULL,
		at_ns    INTEGER NOT NULL
	);`)
	return err
}

// Apply implements cache.Projector.
func (Challenges) Apply(ctx context.Context, tx *sql.Tx, e eventlog.Event) error {
	if s, ok, err := challenge.StartedKind.Decode(e); err != nil || ok {
		if err != nil {
			return err
		}
		return applyChallengeStarted(ctx, tx, e, s)
	}
	if a, ok, err := challenge.AnsweredKind.Decode(e); err != nil || ok {
		if err != nil {
			return err
		}
		return applyChallengeAnswered(ctx, tx, e, a)
	}
	if f, ok, err := challenge.FinishedKind.Decode(e); err != nil || ok {
		if err != nil {
			return err
		}
		return applyChallengeFinished(ctx, tx, e, f)
	}
	m, ok, err := challenge.ImpecavelMetKind.Decode(e)
	if err != nil || !ok {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO challenge_impecavel (event_id, run_id, kind, topic, level, at_ns) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (event_id) DO NOTHING`, e.ID, m.RunID, m.Challenge.Kind, m.Challenge.Topic, m.Challenge.Level, e.At.UnixNano())
	return err
}

func applyChallengeStarted(ctx context.Context, tx *sql.Tx, e eventlog.Event, s challenge.Started) error {
	if err := s.Challenge.Validate(); err != nil || len(s.Items) == 0 {
		return fmt.Errorf("%w: challenge run without a valid challenge or questions", eventlog.ErrMalformedPayload)
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO challenge_runs (id, kind, topic, level, questions, budget_ns, started_at_ns, seed, seq, status)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, (SELECT COUNT(*) FROM challenge_runs), ?)
		ON CONFLICT (id) DO NOTHING`,
		e.ID, s.Challenge.Kind, s.Challenge.Topic, s.Challenge.Level, len(s.Items), int64(s.Budget), s.StartedAt.UnixNano(),
		fmt.Sprint(s.Seed), challenge.StatusInProgress)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil
	}
	for i, it := range s.Items {
		if _, err := tx.ExecContext(ctx, `INSERT INTO challenge_run_items (run_id, position, claim_id, question_id) VALUES (?, ?, ?, ?)`,
			e.ID, i, it.ClaimID, it.QuestionID); err != nil {
			return err
		}
	}
	return nil
}

func applyChallengeAnswered(ctx context.Context, tx *sql.Tx, e eventlog.Event, a challenge.Answered) error {
	var status string
	err := tx.QueryRowContext(ctx, `SELECT status FROM challenge_runs WHERE id = ?`, a.RunID).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%w: answer to unknown challenge run %s", cache.ErrSkipEvent, a.RunID)
	}
	if err != nil || status != string(challenge.StatusInProgress) {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO challenge_answers (run_id, position, event_id, claim_id, question_id, response, correct, at_ns)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT (run_id, position) DO NOTHING`,
		a.RunID, a.Position, e.ID, a.ClaimID, a.QuestionID, a.Response, a.Correct, int64(a.At))
	return err
}

// applyChallengeFinished ends a run and derives its Reward from the
// Topic's Progress as it stands at this point of the log.
func applyChallengeFinished(ctx context.Context, tx *sql.Tx, e eventlog.Event, f challenge.Finished) error {
	o := f.Outcome
	var (
		kind, topic string
		level       int
		finished    sql.NullString
	)
	err := tx.QueryRowContext(ctx, `SELECT kind, topic, level, finished_event FROM challenge_runs WHERE id = ?`, f.RunID).Scan(&kind, &topic, &level, &finished)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%w: end of unknown challenge run %s", cache.ErrSkipEvent, f.RunID)
	}
	if err != nil || finished.Valid {
		return err // already finished: the first end counts
	}
	if kind != string(o.Challenge.Kind) || topic != o.Challenge.Topic || challenge.Level(level) != o.Challenge.Level {
		return fmt.Errorf("%w: outcome of %s/%s level %d for a %s/%s level %d run", cache.ErrSkipEvent,
			o.Challenge.Kind, o.Challenge.Topic, o.Challenge.Level, kind, topic, level)
	}
	p, err := ChallengeProgress(ctx, tx, o.Challenge.Kind, o.Challenge.Topic)
	if err != nil {
		return err
	}
	// A run the rules refuse (a locked level, which no device starts) still
	// ends: it earns nothing and leaves the Progress as it is.
	next, reward, err := p.Apply(o)
	if err != nil {
		next, reward = p, challenge.Reward{}
	}
	status := challenge.StatusTimedOut
	if o.Completed {
		status = challenge.StatusCompleted
	}
	outcome, err := jsonText(o)
	if err != nil {
		return err
	}
	rewardText, err := jsonText(reward)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE challenge_runs SET status = ?, finished_event = ?, finished_at_ns = ?, day = ?, abandoned = ?,
			outcome = ?, reward = ?, xp = ?, coins = ?, cleared = ?
		WHERE id = ?`,
		status, e.ID, e.At.UnixNano(), f.Day, f.Abandoned, outcome, rewardText, reward.XP, reward.Coins, o.Clears(), f.RunID); err != nil {
		return err
	}
	return saveProgress(ctx, tx, next)
}

func saveProgress(ctx context.Context, tx *sql.Tx, p challenge.Progress) error {
	for i, lp := range p.Levels {
		if lp.Completions == 0 && lp.Record == nil && lp.BestQuestions == 0 {
			continue
		}
		var combo, questions, timeLeft, mult any
		if r := lp.Record; r != nil {
			combo, questions, timeLeft, mult = r.Combo, r.Questions, int64(r.TimeLeft), r.Multiplier
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO challenge_progress (kind, topic, level, completions, record_combo, record_questions, record_multiplier, record_time_left_ns, best_correct, best_questions)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (kind, topic, level) DO UPDATE SET completions = excluded.completions, record_combo = excluded.record_combo,
				record_questions = excluded.record_questions, record_multiplier = excluded.record_multiplier,
				record_time_left_ns = excluded.record_time_left_ns, best_correct = excluded.best_correct,
				best_questions = excluded.best_questions`,
			p.Kind, p.Topic, i+1, lp.Completions, combo, questions, mult, timeLeft, lp.BestCorrect, lp.BestQuestions)
		if err != nil {
			return err
		}
	}
	return nil
}

// ChallengeProgress returns the Progress of a Kind and Topic.
func ChallengeProgress(ctx context.Context, q Querier, k challenge.Kind, topic string) (challenge.Progress, error) {
	all, err := challengeProgressWhere(ctx, q, `WHERE kind = ? AND topic = ?`, k, topic)
	if err != nil {
		return challenge.Progress{}, err
	}
	if p, ok := all[topic]; ok {
		return p, nil
	}
	return challenge.NewProgress(k, topic), nil
}

// AllChallengeProgress returns the Progress of every Topic challenged with
// Kind k, by Topic.
func AllChallengeProgress(ctx context.Context, q Querier, k challenge.Kind) (map[string]challenge.Progress, error) {
	return challengeProgressWhere(ctx, q, `WHERE kind = ?`, k)
}

func challengeProgressWhere(ctx context.Context, q Querier, where string, args ...any) (map[string]challenge.Progress, error) {
	rows, err := q.QueryContext(ctx, `SELECT kind, topic, level, completions, record_combo, record_questions, record_multiplier, record_time_left_ns, best_correct, best_questions
		FROM challenge_progress `+where, args...)
	if err != nil {
		return nil, fmt.Errorf("read challenge progress: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]challenge.Progress{}
	for rows.Next() {
		var (
			kind, topic          string
			level, completions   int
			combo, n, timeLeftNs sql.NullInt64
			mult                 sql.NullFloat64
			bestCorrect, bestOf  int
		)
		if err := rows.Scan(&kind, &topic, &level, &completions, &combo, &n, &mult, &timeLeftNs, &bestCorrect, &bestOf); err != nil {
			return nil, fmt.Errorf("read challenge progress: %w", err)
		}
		if !challenge.Level(level).Valid() {
			continue
		}
		p, ok := out[topic]
		if !ok {
			p = challenge.NewProgress(challenge.Kind(kind), topic)
		}
		lp := &p.Levels[level-1]
		lp.Completions, lp.BestCorrect, lp.BestQuestions = completions, bestCorrect, bestOf
		if combo.Valid {
			lp.Record = &challenge.Record{Combo: int(combo.Int64), Questions: int(n.Int64), Multiplier: mult.Float64, TimeLeft: time.Duration(timeLeftNs.Int64)}
		}
		out[topic] = p
	}
	return out, rows.Err()
}
