package projection

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/us0p/alexandria-app/internal/challenge"
	"github.com/us0p/alexandria-app/internal/claims"
	"github.com/us0p/alexandria-app/internal/economy"
	"github.com/us0p/alexandria-app/internal/eventlog"
	"github.com/us0p/alexandria-app/internal/library"
	"github.com/us0p/alexandria-app/internal/noteedit"
	"github.com/us0p/alexandria-app/internal/progress"
	"github.com/us0p/alexandria-app/internal/questions"
	"github.com/us0p/alexandria-app/internal/review"
)

// Economy derives the Coins of Daily Missions and Achievements, the Streak
// Freezes bought and consumed, the Topic Levels and the celebrations to
// show, from the source events.
//
// Nothing it credits is recorded: each event is applied in eventlog.Compare
// order, after every other projector has applied it, and what the event
// earns is decided from the state of the log up to that event. A mission
// done, an Achievement unlocked or a Freeze bought is therefore decided
// once per merged log, the same way on every device and after any rebuild
// (the cache rebuilds when a sync delivers an event that sorts before one
// already applied). Credits have a unique key, so nothing is paid twice.
//
// Days are local days in Location. A day is over once an event of a later
// day is applied: a missed day (no exercise completed, see exerciseSources) then
// consumes a held Freeze or breaks the Streak (economy.StreakState.Miss).
// Freezes are consumed oldest first.
type Economy struct {
	// Location decides the day of events that carry none; nil is UTC.
	Location *time.Location
}

// Name implements cache.Projector.
func (Economy) Name() string { return "economy" }

// Version implements cache.Projector.
func (Economy) Version() int { return 4 }

// Migrate implements cache.Projector.
func (Economy) Migrate(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `
	CREATE TABLE economy_state (
		id          INTEGER PRIMARY KEY CHECK (id = 1),
		cursor      TEXT NOT NULL,
		first_day   TEXT NOT NULL,
		streak      INTEGER NOT NULL,
		best_streak INTEGER NOT NULL
	);
	CREATE TABLE economy_credits (
		key      TEXT PRIMARY KEY,
		amount   INTEGER NOT NULL,
		source   TEXT NOT NULL,
		ref      TEXT NOT NULL,
		day      TEXT NOT NULL,
		at_ns    INTEGER NOT NULL,
		event_id TEXT NOT NULL
	);
	CREATE INDEX economy_credits_by_day ON economy_credits (source, day);
	CREATE TABLE economy_freezes (
		event_id     TEXT PRIMARY KEY,
		day          TEXT NOT NULL,
		at_ns        INTEGER NOT NULL,
		seq          INTEGER NOT NULL,
		valid        INTEGER NOT NULL,
		refused      TEXT NOT NULL,
		price        INTEGER NOT NULL DEFAULT 100,
		consumed_day TEXT
	);
	CREATE TABLE economy_mission_draws (
		event_id TEXT PRIMARY KEY,
		day      TEXT NOT NULL,
		device   TEXT NOT NULL,
		missions TEXT NOT NULL,
		ord      TEXT NOT NULL,
		at_ns    INTEGER NOT NULL,
		seq      INTEGER NOT NULL
	);
	CREATE INDEX economy_mission_draws_by_day ON economy_mission_draws (day, seq);
	CREATE TABLE economy_mission_swaps (
		event_id TEXT PRIMARY KEY,
		day      TEXT NOT NULL,
		draw_id  TEXT NOT NULL,
		from_id  TEXT NOT NULL,
		to_id    TEXT NOT NULL,
		valid    INTEGER NOT NULL,
		at_ns    INTEGER NOT NULL
	);
	CREATE TABLE economy_mission_done (
		day      TEXT NOT NULL,
		mission  TEXT NOT NULL,
		at_ns    INTEGER NOT NULL,
		event_id TEXT NOT NULL,
		PRIMARY KEY (day, mission)
	);
	CREATE TABLE economy_achievements (
		id       TEXT PRIMARY KEY,
		at_ns    INTEGER NOT NULL,
		event_id TEXT NOT NULL
	);
	CREATE TABLE economy_gaps_closed (
		event_id TEXT NOT NULL,
		path     TEXT NOT NULL,
		at_ns    INTEGER NOT NULL,
		PRIMARY KEY (event_id, path)
	);
	CREATE TABLE economy_topic_levels (
		topic  TEXT PRIMARY KEY,
		level  INTEGER NOT NULL,
		best   INTEGER NOT NULL
	);
	CREATE TABLE economy_celebrations (
		key             TEXT PRIMARY KEY,
		kind            TEXT NOT NULL,
		ref             TEXT NOT NULL,
		level           INTEGER NOT NULL,
		at_ns           INTEGER NOT NULL,
		dismissed_at_ns INTEGER
	);
	INSERT INTO economy_state (id, cursor, first_day, streak, best_streak) VALUES (1, '', '', 0, 0);`)
	return err
}

func (p Economy) loc() *time.Location {
	if p.Location == nil {
		return time.UTC
	}
	return p.Location
}

// economyState is the economy_state row.
type economyState struct {
	Cursor   review.Day
	FirstDay review.Day
	Streak   int
	Best     int
}

func loadEconomyState(ctx context.Context, q Querier) (economyState, error) {
	var (
		s             economyState
		cursor, first string
	)
	err := q.QueryRowContext(ctx, `SELECT cursor, first_day, streak, best_streak FROM economy_state WHERE id = 1`).Scan(&cursor, &first, &s.Streak, &s.Best)
	if err != nil {
		return s, fmt.Errorf("read economy state: %w", err)
	}
	s.Cursor, s.FirstDay = review.Day(cursor), review.Day(first)
	return s, nil
}

func (s economyState) save(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `UPDATE economy_state SET cursor = ?, first_day = ?, streak = ?, best_streak = ? WHERE id = 1`,
		string(s.Cursor), string(s.FirstDay), s.Streak, s.Best)
	return err
}

// applier applies one event.
type applier struct {
	ctx context.Context
	tx  *sql.Tx
	e   eventlog.Event
	loc *time.Location
	st  economyState
}

func (a *applier) day() review.Day { return review.DayOf(a.e.At, a.loc) }

// Apply implements cache.Projector.
func (p Economy) Apply(ctx context.Context, tx *sql.Tx, e eventlog.Event) error {
	st, err := loadEconomyState(ctx, tx)
	if err != nil {
		return err
	}
	a := &applier{ctx: ctx, tx: tx, e: e, loc: p.loc(), st: st}
	if err := a.advance(a.day()); err != nil {
		return err
	}
	if err := a.apply(); err != nil {
		return err
	}
	return a.st.save(ctx, tx)
}

//nolint:gocyclo // one dispatch per event type
func (a *applier) apply() error {
	e := a.e
	if _, ok, err := review.BlockStartedKind.Decode(e); err != nil || ok {
		if err != nil {
			return err
		}
		return a.blockStarted()
	}
	if c, ok, err := review.BlockCompletedKind.Decode(e); err != nil || ok {
		if err != nil {
			return err
		}
		return a.blockCompleted(c)
	}
	if ans, ok, err := review.AnsweredKind.Decode(e); err != nil || ok {
		if err != nil {
			return err
		}
		return a.answered(ans)
	}
	if d, ok, err := review.DisputedKind.Decode(e); err != nil || ok {
		if err != nil {
			return err
		}
		return a.claimMayHaveMatured(d.AnswerID)
	}
	if f, ok, err := questions.FeedbackKind.Decode(e); err != nil || ok {
		if err != nil {
			return err
		}
		return a.claimMayHaveMatured(f.AnswerID)
	}
	if f, ok, err := challenge.FinishedKind.Decode(e); err != nil || ok {
		if err != nil {
			return err
		}
		return a.challengeFinished(f)
	}
	if _, ok, err := challenge.ImpecavelMetKind.Decode(e); err != nil || ok {
		if err != nil {
			return err
		}
		return a.unlock("impecavel")
	}
	if s, ok, err := library.ScanAppliedKind.Decode(e); err != nil || ok {
		if err != nil {
			return err
		}
		return a.scanApplied(s)
	}
	if x, ok, err := claims.NoteExtractedKind.Decode(e); err != nil || ok {
		if err != nil {
			return err
		}
		return a.noteExtracted(x)
	}
	if _, ok, err := claims.RetiredKind.Decode(e); err != nil || ok {
		if err != nil {
			return err
		}
		// The Claim may have moved to the Note it was matched in instead
		// (M7), and its Note may be gone: every Topic is recomputed.
		return a.allTopicLevels()
	}
	if _, ok, err := claims.MatchingKind.Decode(e); err != nil || ok {
		if err != nil {
			return err
		}
		return a.claimsMerged()
	}
	if _, ok, err := claims.MatchResolvedKind.Decode(e); err != nil || ok {
		if err != nil {
			return err
		}
		return a.claimsMerged()
	}
	if ap, ok, err := noteedit.AppliedKind.Decode(e); err != nil || ok {
		if err != nil {
			return err
		}
		// A correction proposed for a Contradiction resolves it; any
		// other correction is the user's.
		switch {
		case ap.Source == noteedit.SourceContradiction:
			return a.unlock("contradiction")
		case ap.Kind == noteedit.KindCorrection:
			return a.unlock("content_corrected")
		}
		return nil
	}
	if d, ok, err := economy.MissionsDrawnKind.Decode(e); err != nil || ok {
		if err != nil {
			return err
		}
		return a.missionsDrawn(d)
	}
	if s, ok, err := economy.MissionSwappedKind.Decode(e); err != nil || ok {
		if err != nil {
			return err
		}
		return a.missionSwapped(s)
	}
	if c, ok, err := economy.ReviewClearedKind.Decode(e); err != nil || ok {
		if err != nil {
			return err
		}
		return a.missionDone(review.Day(c.Day), economy.MissionDailyReview)
	}
	if b, ok, err := economy.FreezeBoughtKind.Decode(e); err != nil || ok {
		if err != nil {
			return err
		}
		return a.freezeBought(b)
	}
	d, ok, err := economy.CelebrationsDismissedKind.Decode(e)
	if err != nil || !ok {
		return err
	}
	for _, key := range d.Keys {
		if _, err := a.tx.ExecContext(a.ctx, `UPDATE economy_celebrations SET dismissed_at_ns = ? WHERE key = ? AND dismissed_at_ns IS NULL`,
			e.At.UnixNano(), key); err != nil {
			return err
		}
	}
	return nil
}

// advance closes the days before today that are not closed yet.
func (a *applier) advance(today review.Day) error {
	if a.st.Cursor == "" || today <= a.st.Cursor {
		if a.st.Cursor == "" {
			a.st.Cursor = today
		}
		return nil
	}
	for d := a.st.Cursor; d < today; d = d.Next() {
		if a.st.Streak == 0 || a.st.FirstDay == "" || d < a.st.FirstDay {
			continue // nothing to protect: missing the day changes nothing
		}
		done, err := exercisesOn(a.ctx, a.tx, d)
		if err != nil {
			return err
		}
		if done > 0 {
			continue
		}
		held, err := heldFreezes(a.ctx, a.tx)
		if err != nil {
			return err
		}
		next, consumed := economy.StreakState{Days: a.st.Streak, Held: held}.Miss()
		a.st.Streak = next.Days
		if consumed {
			if _, err := a.tx.ExecContext(a.ctx, `UPDATE economy_freezes SET consumed_day = ?
				WHERE event_id = (SELECT event_id FROM economy_freezes WHERE valid = 1 AND consumed_day IS NULL ORDER BY seq LIMIT 1)`, string(d)); err != nil {
				return err
			}
		}
	}
	a.st.Cursor = today
	return nil
}

func heldFreezes(ctx context.Context, q Querier) (int, error) {
	var n int
	err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM economy_freezes WHERE valid = 1 AND consumed_day IS NULL`).Scan(&n)
	return n, err
}

func (a *applier) blockStarted() error {
	if a.st.FirstDay != "" {
		return nil
	}
	var first sql.NullString
	if err := a.tx.QueryRowContext(a.ctx, `SELECT MIN(day) FROM review_blocks`).Scan(&first); err != nil {
		return err
	}
	a.st.FirstDay = review.Day(first.String)
	return nil
}

// exerciseCounted counts a day in the Streak when the exercise that just
// closed is the first of the day (every source counted: exerciseSources).
func (a *applier) exerciseCounted(day review.Day) error {
	if a.st.FirstDay == "" || day < a.st.FirstDay {
		a.st.FirstDay = day
	}
	n, err := exercisesOn(a.ctx, a.tx, day)
	if err != nil {
		return err
	}
	if n == 1 {
		a.st.Streak++
		a.st.Best = max(a.st.Best, a.st.Streak)
		return a.unlockReached(economy.GroupStreak, a.st.Streak)
	}
	return nil
}

// blockCompleted counts the day in the Streak on its first completed exercise,
// and the second completed block meets MissionTwoBlocks.
func (a *applier) blockCompleted(c review.BlockCompleted) error {
	var (
		day  string
		kind review.BlockKind
		at   sql.NullInt64
	)
	err := a.tx.QueryRowContext(a.ctx, `SELECT day, kind, completed_at_ns FROM review_blocks WHERE id = ?`, c.BlockID).Scan(&day, &kind, &at)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && at.Int64 != a.e.At.UnixNano()) {
		return nil // unknown block, or completed before: this event changed nothing
	}
	if err != nil {
		return err
	}
	var n int
	if err := a.tx.QueryRowContext(a.ctx, `SELECT COUNT(*) FROM review_blocks WHERE day = ? AND `+countedBlock, day).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return nil // every Question was reported: the block closed, but earns nothing
	}
	var mine int
	if err := a.tx.QueryRowContext(a.ctx, `SELECT COUNT(*) FROM review_blocks WHERE id = ? AND `+countedBlock, c.BlockID).Scan(&mine); err != nil {
		return err
	}
	if mine > 0 {
		if err := a.exerciseCounted(review.Day(day)); err != nil {
			return err
		}
	}
	if kind != review.BlockDaily {
		return nil // a Focus Session counts for the Streak, not for the Daily Review's missions
	}
	var daily int
	if err := a.tx.QueryRowContext(a.ctx, `SELECT COUNT(*) FROM review_blocks WHERE day = ? AND kind = '' AND `+countedBlock, day).Scan(&daily); err != nil {
		return err
	}
	if daily >= 2 {
		return a.missionDone(review.Day(day), economy.MissionTwoBlocks)
	}
	return nil
}

// answered settles what a new answer changes: a Claim may have matured,
// and the last pending Recheck may be resolved.
func (a *applier) answered(ans review.Answered) error {
	var day string
	err := a.tx.QueryRowContext(a.ctx, `SELECT day FROM review_answers WHERE id = ?`, a.e.ID).Scan(&day)
	if errors.Is(err, sql.ErrNoRows) {
		return nil // a second answer to the same Question: ignored
	}
	if err != nil {
		return err
	}
	var cleared, open int
	if err := a.tx.QueryRowContext(a.ctx, `SELECT COUNT(*) FROM review_rechecks WHERE cleared_by = ?`, a.e.ID).Scan(&cleared); err != nil {
		return err
	}
	if cleared > 0 {
		// Open Rechecks of active Claims and of askable Link items (M8).
		if err := a.tx.QueryRowContext(a.ctx, `SELECT COUNT(*) FROM review_rechecks r WHERE r.cleared_at_ns IS NULL AND (
			EXISTS (SELECT 1 FROM claims c WHERE c.id = r.claim_id AND `+activeClaim+`)
			OR EXISTS (SELECT 1 FROM link_items l JOIN notes s ON s.path = l.source_path JOIN notes t ON t.path = l.target_path
				WHERE l.id = r.claim_id AND l.retired_at_ns IS NULL
					AND `+fmt.Sprintf(hasActiveClaim, "l.source_path")+` AND `+fmt.Sprintf(hasActiveClaim, "l.target_path")+`))`).Scan(&open); err != nil {
			return err
		}
		if open == 0 {
			if err := a.missionDone(review.Day(day), economy.MissionRechecks); err != nil {
				return err
			}
		}
	}
	if err := a.matureClaims(); err != nil {
		return err
	}
	return a.topicLevelsOfClaim(ans.ClaimID)
}

// claimMayHaveMatured follows a Dispute or a voided answer, which replay a
// Claim's card.
func (a *applier) claimMayHaveMatured(answerID string) error {
	var claimID string
	err := a.tx.QueryRowContext(a.ctx, `SELECT claim_id FROM review_answers WHERE id = ?`, answerID).Scan(&claimID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := a.matureClaims(); err != nil {
		return err
	}
	return a.topicLevelsOfClaim(claimID)
}

// matureCondition is review.Mature in SQL, over review_cards k.
var matureCondition = fmt.Sprintf(`k.reps > 0 AND k.state <> 0 AND k.stability >= %d`, review.MatureStability)

func (a *applier) matureClaims() error {
	var n int
	if err := a.tx.QueryRowContext(a.ctx, `SELECT COUNT(*) FROM review_cards k JOIN claims c ON c.id = k.claim_id
		WHERE `+activeClaim+` AND `+matureCondition).Scan(&n); err != nil {
		return err
	}
	return a.unlockReached(economy.GroupMatureClaims, n)
}

func (a *applier) challengeFinished(f challenge.Finished) error {
	var finished sql.NullString
	err := a.tx.QueryRowContext(a.ctx, `SELECT finished_event FROM challenge_runs WHERE id = ?`, f.RunID).Scan(&finished)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && finished.String != a.e.ID) {
		return nil // unknown run, or not the end that counts
	}
	if err != nil {
		return err
	}
	o := f.Outcome
	day := review.Day(f.Day)
	if day == "" {
		day = a.day()
	}
	var counted int
	if err := a.tx.QueryRowContext(a.ctx, `SELECT COUNT(*) FROM challenge_runs WHERE id = ? AND `+countedRun, f.RunID).Scan(&counted); err != nil {
		return err
	}
	if counted > 0 {
		if err := a.exerciseCounted(day); err != nil {
			return err
		}
	}
	// The "combo of half" mission is the one a run in time with mistakes
	// still feeds: a flawless rule would make it the same as "any level".
	if o.Completed && o.Challenge.Kind == challenge.KindTimed && o.Questions > 0 && o.Combo*2 >= o.Questions {
		if err := a.missionDone(day, economy.MissionComboLevel); err != nil {
			return err
		}
	}
	// Every other mission and Achievement needs a completed level (M12:
	// flawless; Outcome.Clears), so a run with mistakes earns XP and no more.
	if !o.Clears() {
		return nil
	}
	switch o.Challenge.Kind {
	case challenge.KindTimed:
		if err := a.missionDone(day, economy.MissionAnyLevel); err != nil {
			return err
		}
	case challenge.KindConnection:
		if err := a.missionDone(day, economy.MissionConnection); err != nil {
			return err
		}
		if err := a.unlock("first_connection"); err != nil {
			return err
		}
	}
	if err := a.unlock("first_level"); err != nil {
		return err
	}
	if o.Flawless || (o.Questions > 0 && o.Combo == o.Questions) {
		if err := a.unlock("first_flawless"); err != nil {
			return err
		}
	}
	var levels int
	if err := a.tx.QueryRowContext(a.ctx, `SELECT COUNT(*) FROM challenge_progress WHERE kind = ? AND topic = ? AND completions > 0`,
		challenge.KindTimed, o.Challenge.Topic).Scan(&levels); err != nil {
		return err
	}
	if levels >= len(challenge.Levels) {
		return a.unlock("topic_levels")
	}
	return nil
}

func (a *applier) scanApplied(s library.ScanApplied) error {
	for _, path := range s.ClosedGaps {
		if _, err := a.tx.ExecContext(a.ctx, `INSERT INTO economy_gaps_closed (event_id, path, at_ns) VALUES (?, ?, ?) ON CONFLICT DO NOTHING`,
			a.e.ID, path, a.e.At.UnixNano()); err != nil {
			return err
		}
	}
	if len(s.ClosedGaps) > 0 {
		if err := a.missionDone(a.day(), economy.MissionCloseGap); err != nil {
			return err
		}
		var n int
		if err := a.tx.QueryRowContext(a.ctx, `SELECT COUNT(*) FROM economy_gaps_closed`).Scan(&n); err != nil {
			return err
		}
		if err := a.unlockReached(economy.GroupGapsClosed, n); err != nil {
			return err
		}
	}
	var topics []string
	for _, n := range s.Notes {
		topics = append(topics, n.Topics...)
	}
	return a.topicLevels(topics)
}

// noteExtracted meets MissionAddKnowledge when the extraction that counts
// for a Note version yields MinNewClaims Claims whose text no earlier
// version of the Note had.
func (a *applier) noteExtracted(x claims.NoteExtracted) error {
	var winner string
	err := a.tx.QueryRowContext(a.ctx, `SELECT event_id FROM claim_extractions WHERE note_path = ? AND note_hash = ?`, x.NotePath, x.NoteHash).Scan(&winner)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && winner != a.e.ID) {
		return nil
	}
	if err != nil {
		return err
	}
	if len(x.ClaimIDs) >= economy.MinNewClaims {
		ids, err := json.Marshal(x.ClaimIDs)
		if err != nil {
			return err
		}
		var fresh int
		if err := a.tx.QueryRowContext(a.ctx, `SELECT COUNT(*) FROM claims c WHERE c.id IN (SELECT value FROM json_each(?))
			AND NOT EXISTS (SELECT 1 FROM claims o WHERE o.note_path = c.note_path AND o.note_hash <> c.note_hash AND o.text = c.text)`,
			string(ids)).Scan(&fresh); err != nil {
			return err
		}
		if fresh >= economy.MinNewClaims {
			if err := a.missionDone(a.day(), economy.MissionAddKnowledge); err != nil {
				return err
			}
		}
	}
	if len(x.Kept) > 0 || len(x.Retired) > 0 {
		// Revalidation kept or retired Claims of earlier versions, and a
		// retired one may have moved to another Note instead.
		return a.allTopicLevels()
	}
	return a.topicLevelsOfNote(x.NotePath)
}

// claimsMerged follows a match applied or accepted (M7): the new Claim
// continues as the old one, which may be restored from Retired with its
// card, so the Mature count and the Topic Levels can change without an
// answer.
func (a *applier) claimsMerged() error {
	if err := a.matureClaims(); err != nil {
		return err
	}
	return a.allTopicLevels()
}

// allTopicLevels recomputes the Topic Level of every Topic.
func (a *applier) allTopicLevels() error {
	levels, err := topicLevelsFor(a.ctx, a.tx, nil)
	if err != nil {
		return err
	}
	return a.recordTopicLevels(levels)
}

func (a *applier) topicLevelsOfClaim(claimID string) error {
	// An answer to a Claim matched to an older one counts for the Claim it
	// continues as (the Review projector moved it there).
	claimID, err := CanonicalClaim(a.ctx, a.tx, claimID)
	if err != nil {
		return err
	}
	var path string
	err = a.tx.QueryRowContext(a.ctx, `SELECT note_path FROM claims WHERE id = ?`, claimID).Scan(&path)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return a.topicLevelsOfNote(path)
}

func (a *applier) topicLevelsOfNote(path string) error {
	var topics string
	err := a.tx.QueryRowContext(a.ctx, `SELECT topics FROM notes WHERE path = ?`, path).Scan(&topics)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var list []string
	if err := json.Unmarshal([]byte(topics), &list); err != nil {
		return fmt.Errorf("%w: topics of %s: %w", eventlog.ErrMalformedPayload, path, err)
	}
	return a.topicLevels(list)
}

// topicLevels recomputes the Topic Level of topics. A Topic that reaches a
// level above its best so far is celebrated; the first time a Topic is
// seen sets its best without a celebration. MaxTopicLevel unlocks
// "topic_max".
func (a *applier) topicLevels(topics []string) error {
	if len(topics) == 0 {
		return nil
	}
	levels, err := topicLevelsFor(a.ctx, a.tx, topics)
	if err != nil {
		return err
	}
	return a.recordTopicLevels(levels)
}

// recordTopicLevels records the Topic Levels computed, celebrating a level
// above a Topic's best.
func (a *applier) recordTopicLevels(levels []TopicLevel) error {
	for _, tl := range levels {
		var best int
		err := a.tx.QueryRowContext(a.ctx, `SELECT best FROM economy_topic_levels WHERE topic = ?`, tl.Topic).Scan(&best)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			best = tl.Level
		case err != nil:
			return err
		case tl.Level > best:
			best = tl.Level
			if err := a.celebrate("topic_level:"+tl.Topic+":"+fmt.Sprint(tl.Level), CelebrationTopicLevel, tl.Topic, tl.Level); err != nil {
				return err
			}
		}
		if _, err := a.tx.ExecContext(a.ctx, `INSERT INTO economy_topic_levels (topic, level, best) VALUES (?, ?, ?)
			ON CONFLICT (topic) DO UPDATE SET level = excluded.level, best = excluded.best`, tl.Topic, tl.Level, best); err != nil {
			return err
		}
		if tl.Level == progress.MaxTopicLevel {
			if err := a.unlock("topic_max"); err != nil {
				return err
			}
		}
	}
	return nil
}

func (a *applier) missionsDrawn(d economy.MissionsDrawn) error {
	if d.Day == "" || len(d.Missions) == 0 {
		return fmt.Errorf("%w: a draw without a day or missions", eventlog.ErrMalformedPayload)
	}
	missions, err := jsonText(d.Missions)
	if err != nil {
		return err
	}
	order, err := jsonText(d.Order)
	if err != nil {
		return err
	}
	if _, err := a.tx.ExecContext(a.ctx, `INSERT INTO economy_mission_draws (event_id, day, device, missions, ord, at_ns, seq)
		VALUES (?, ?, ?, ?, ?, ?, (SELECT COUNT(*) FROM economy_mission_draws)) ON CONFLICT DO NOTHING`,
		a.e.ID, d.Day, a.e.Device, missions, order, a.e.At.UnixNano()); err != nil {
		return err
	}
	return a.settleDay(review.Day(d.Day))
}

// missionSwapped applies the first valid swap of a day: of a mission of an
// existing draw of that day, not done yet, for one the draw does not offer.
func (a *applier) missionSwapped(s economy.MissionSwapped) error {
	valid, err := a.validSwap(s)
	if err != nil {
		return err
	}
	if _, err := a.tx.ExecContext(a.ctx, `INSERT INTO economy_mission_swaps (event_id, day, draw_id, from_id, to_id, valid, at_ns)
		VALUES (?, ?, ?, ?, ?, ?, ?) ON CONFLICT DO NOTHING`, a.e.ID, s.Day, s.DrawID, s.From, s.To, valid, a.e.At.UnixNano()); err != nil {
		return err
	}
	if !valid {
		return nil
	}
	draw, _, err := missionDraw(a.ctx, a.tx, s.DrawID)
	if err != nil {
		return err
	}
	missions, err := jsonText(draw.Swapped(s.From, s.To).Missions)
	if err != nil {
		return err
	}
	if _, err := a.tx.ExecContext(a.ctx, `UPDATE economy_mission_draws SET missions = ? WHERE event_id = ?`, missions, s.DrawID); err != nil {
		return err
	}
	return a.settleDay(review.Day(s.Day))
}

func (a *applier) validSwap(s economy.MissionSwapped) (bool, error) {
	var swaps int
	if err := a.tx.QueryRowContext(a.ctx, `SELECT COUNT(*) FROM economy_mission_swaps WHERE day = ? AND valid = 1`, s.Day).Scan(&swaps); err != nil {
		return false, err
	}
	if swaps > 0 {
		return false, nil
	}
	draw, ok, err := missionDraw(a.ctx, a.tx, s.DrawID)
	if err != nil || !ok || draw.Day != s.Day {
		return false, err
	}
	if _, known := economy.MissionByID(s.To); !known || s.From == economy.MissionDailyReview || s.To == economy.MissionDailyReview {
		return false, nil
	}
	done, err := missionsDone(a.ctx, a.tx, review.Day(s.Day))
	if err != nil {
		return false, err
	}
	return containsMission(draw.Missions, s.From) && !containsMission(draw.Missions, s.To) && !done[s.From], nil
}

func containsMission(ids []economy.MissionID, id economy.MissionID) bool {
	for _, x := range ids {
		if x == id {
			return true
		}
	}
	return false
}

// missionDone records that a mission was met on day, then pays it if it
// is offered.
func (a *applier) missionDone(day review.Day, id economy.MissionID) error {
	if day == "" {
		return nil
	}
	res, err := a.tx.ExecContext(a.ctx, `INSERT INTO economy_mission_done (day, mission, at_ns, event_id) VALUES (?, ?, ?, ?) ON CONFLICT DO NOTHING`,
		string(day), id, a.e.At.UnixNano(), a.e.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil
	}
	return a.settleDay(day)
}

// settleDay credits what the day's missions earned and were not paid yet
// (economy.Settle).
func (a *applier) settleDay(day review.Day) error {
	draws, err := missionDraws(a.ctx, a.tx, day)
	if err != nil || len(draws) == 0 {
		return err
	}
	done, err := missionsDone(a.ctx, a.tx, day)
	if err != nil {
		return err
	}
	paid, err := dayRewards(a.ctx, a.tx, day)
	if err != nil {
		return err
	}
	sets := make([][]economy.MissionID, len(draws))
	for i, d := range draws {
		sets[i] = d.Missions
	}
	pay, bonus := economy.Settle(sets, func(id economy.MissionID) bool { return done[id] }, paid)
	for _, id := range pay {
		if err := a.credit("mission:"+string(day)+":"+string(id), economy.MissionCoins, CreditMission, string(id), day); err != nil {
			return err
		}
	}
	if bonus {
		return a.credit("mission_bonus:"+string(day), economy.AllMissionsBonus, CreditMissionBonus, string(day), day)
	}
	return nil
}

// The sources of economy credits.
const (
	CreditMission      = "mission"
	CreditMissionBonus = "mission_bonus"
	CreditAchievement  = "achievement"
)

func (a *applier) credit(key string, amount int, source, ref string, day review.Day) error {
	_, err := a.tx.ExecContext(a.ctx, `INSERT INTO economy_credits (key, amount, source, ref, day, at_ns, event_id) VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (key) DO NOTHING`, key, amount, source, ref, string(day), a.e.At.UnixNano(), a.e.ID)
	return err
}

// unlockReached unlocks every tier of group that value reaches.
func (a *applier) unlockReached(group economy.Group, value int) error {
	for _, ach := range economy.Reached(group, value) {
		if err := a.unlock(ach.ID); err != nil {
			return err
		}
	}
	return nil
}

// unlock unlocks an Achievement once: it credits its Coins and is
// celebrated.
func (a *applier) unlock(id economy.AchievementID) error {
	ach, ok := economy.AchievementByID(id)
	if !ok {
		return fmt.Errorf("unknown Achievement %s", id)
	}
	res, err := a.tx.ExecContext(a.ctx, `INSERT INTO economy_achievements (id, at_ns, event_id) VALUES (?, ?, ?) ON CONFLICT DO NOTHING`,
		id, a.e.At.UnixNano(), a.e.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil
	}
	if err := a.credit("achievement:"+string(id), ach.Coins, CreditAchievement, string(id), a.day()); err != nil {
		return err
	}
	return a.celebrate("achievement:"+string(id), CelebrationAchievement, string(id), 0)
}

// The kinds of celebration.
const (
	CelebrationAchievement = "achievement"
	CelebrationTopicLevel  = "topic_level"
)

func (a *applier) celebrate(key, kind, ref string, level int) error {
	_, err := a.tx.ExecContext(a.ctx, `INSERT INTO economy_celebrations (key, kind, ref, level, at_ns) VALUES (?, ?, ?, ?, ?) ON CONFLICT DO NOTHING`,
		key, kind, ref, level, a.e.At.UnixNano())
	return err
}

// freezeBought decides a purchase at its place in the log: with the Coins
// and Freezes held as of this event.
func (a *applier) freezeBought(b economy.FreezeBought) error {
	balance, err := CoinBalance(a.ctx, a.tx)
	if err != nil {
		return err
	}
	held, err := heldFreezes(a.ctx, a.tx)
	if err != nil {
		return err
	}
	price := economy.PriceOf(b)
	check := economy.CheckFreezePurchase(balance, held, price)
	day := b.Day
	if day == "" {
		day = string(a.day())
	}
	_, err = a.tx.ExecContext(a.ctx, `INSERT INTO economy_freezes (event_id, day, at_ns, seq, valid, refused, price)
		VALUES (?, ?, ?, (SELECT COUNT(*) FROM economy_freezes), ?, ?, ?) ON CONFLICT DO NOTHING`,
		a.e.ID, day, a.e.At.UnixNano(), check == nil, economy.RefusalReason(check), price)
	return err
}

// TopicLevel is where a Topic stands.
type TopicLevel struct {
	Topic  string
	Claims int
	Mature int
	Level  int
}

// topicLevelsFor computes the Topic Level of the Topics given, or of every
// Topic when topics is nil, sorted by Topic.
func topicLevelsFor(ctx context.Context, q Querier, topics []string) ([]TopicLevel, error) {
	where := ""
	var args []any
	if topics != nil {
		ph := make([]string, len(topics))
		for i, t := range topics {
			ph[i], args = "?", append(args, t)
		}
		where = ` AND t.value IN (` + strings.Join(ph, ", ") + `)`
	}
	rows, err := q.QueryContext(ctx, `SELECT t.value, COUNT(c.id), COALESCE(SUM(CASE WHEN `+matureCondition+` THEN 1 ELSE 0 END), 0)
		FROM notes n JOIN json_each(n.topics) t
		LEFT JOIN claims c ON c.note_path = n.path AND `+activeClaim+`
		LEFT JOIN review_cards k ON k.claim_id = c.id
		WHERE t.type = 'text'`+where+`
		GROUP BY t.value ORDER BY t.value`, args...)
	if err != nil {
		return nil, fmt.Errorf("read topic levels: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []TopicLevel
	for rows.Next() {
		var tl TopicLevel
		if err := rows.Scan(&tl.Topic, &tl.Claims, &tl.Mature); err != nil {
			return nil, fmt.Errorf("read topic levels: %w", err)
		}
		tl.Level = progress.TopicLevel(tl.Claims, tl.Mature)
		out = append(out, tl)
	}
	return out, rows.Err()
}
