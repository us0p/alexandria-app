package projection

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/us0p/alexandria-app/internal/economy"
	"github.com/us0p/alexandria-app/internal/review"
)

// MissionDraw is one recorded draw of a day's Daily Missions, as it stands
// after the day's swap.
type MissionDraw struct {
	ID     string
	Day    string
	Device string
	economy.Draw
}

func scanMissionDraw(row interface{ Scan(dest ...any) error }) (MissionDraw, error) {
	var (
		d               MissionDraw
		missions, order string
	)
	if err := row.Scan(&d.ID, &d.Day, &d.Device, &missions, &order); err != nil {
		return d, err
	}
	if err := json.Unmarshal([]byte(missions), &d.Missions); err != nil {
		return d, fmt.Errorf("draw %s: %w", d.ID, err)
	}
	if err := json.Unmarshal([]byte(order), &d.Order); err != nil {
		return d, fmt.Errorf("draw %s: %w", d.ID, err)
	}
	return d, nil
}

func missionDraw(ctx context.Context, q Querier, id string) (MissionDraw, bool, error) {
	d, err := scanMissionDraw(q.QueryRowContext(ctx, `SELECT event_id, day, device, missions, ord FROM economy_mission_draws WHERE event_id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return d, false, nil
	}
	if err != nil {
		return d, false, fmt.Errorf("read mission draw: %w", err)
	}
	return d, true, nil
}

func missionDraws(ctx context.Context, q Querier, day review.Day) ([]MissionDraw, error) {
	rows, err := q.QueryContext(ctx, `SELECT event_id, day, device, missions, ord FROM economy_mission_draws WHERE day = ? ORDER BY seq`, string(day))
	if err != nil {
		return nil, fmt.Errorf("read mission draws: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []MissionDraw
	for rows.Next() {
		d, err := scanMissionDraw(rows)
		if err != nil {
			return nil, fmt.Errorf("read mission draws: %w", err)
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func missionsDone(ctx context.Context, q Querier, day review.Day) (map[economy.MissionID]bool, error) {
	rows, err := q.QueryContext(ctx, `SELECT mission FROM economy_mission_done WHERE day = ?`, string(day))
	if err != nil {
		return nil, fmt.Errorf("read missions done: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[economy.MissionID]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("read missions done: %w", err)
		}
		out[economy.MissionID(id)] = true
	}
	return out, rows.Err()
}

func dayRewards(ctx context.Context, q Querier, day review.Day) (economy.DayRewards, error) {
	rows, err := q.QueryContext(ctx, `SELECT source, ref FROM economy_credits WHERE source IN (?, ?) AND day = ? ORDER BY at_ns, key`,
		CreditMission, CreditMissionBonus, string(day))
	if err != nil {
		return economy.DayRewards{}, fmt.Errorf("read mission rewards: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var r economy.DayRewards
	for rows.Next() {
		var source, ref string
		if err := rows.Scan(&source, &ref); err != nil {
			return r, fmt.Errorf("read mission rewards: %w", err)
		}
		if source == CreditMissionBonus {
			r.Bonus = true
		} else {
			r.Credited = append(r.Credited, economy.MissionID(ref))
		}
	}
	return r, rows.Err()
}

// DayMissions is what the log says of a day's Daily Missions.
type DayMissions struct {
	// Draws are the day's draws in log order; the first is the one shown.
	Draws []MissionDraw
	// Done are the missions met that day, offered or not.
	Done map[economy.MissionID]bool
	// Swapped is true once the day's swap was used.
	Swapped bool
	// Rewards are the Coins paid so far.
	Rewards economy.DayRewards
}

// DailyMissionsOn returns the Daily Missions of day d.
func DailyMissionsOn(ctx context.Context, q Querier, d review.Day) (DayMissions, error) {
	var out DayMissions
	var err error
	if out.Draws, err = missionDraws(ctx, q, d); err != nil {
		return out, err
	}
	if out.Done, err = missionsDone(ctx, q, d); err != nil {
		return out, err
	}
	if out.Rewards, err = dayRewards(ctx, q, d); err != nil {
		return out, err
	}
	var swaps int
	if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM economy_mission_swaps WHERE day = ? AND valid = 1`, string(d)).Scan(&swaps); err != nil {
		return out, fmt.Errorf("read mission swaps: %w", err)
	}
	out.Swapped = swaps > 0
	return out, nil
}

// SwapValid reports whether the mission.swapped event id was applied as the
// day's swap; known is false when no such event was projected.
func SwapValid(ctx context.Context, q Querier, eventID string) (valid, known bool, err error) {
	err = q.QueryRowContext(ctx, `SELECT valid FROM economy_mission_swaps WHERE event_id = ?`, eventID).Scan(&valid)
	if errors.Is(err, sql.ErrNoRows) {
		return false, false, nil
	}
	if err != nil {
		return false, false, fmt.Errorf("read mission swap: %w", err)
	}
	return valid, true, nil
}

// Purchase is how the log decided a Streak Freeze purchase.
type Purchase struct {
	Valid bool
	// Refused is economy.RefusedCoins or economy.RefusedLimit.
	Refused string
}

// FreezePurchase returns the decision on the shop.freeze_bought event id.
func FreezePurchase(ctx context.Context, q Querier, eventID string) (Purchase, bool, error) {
	var p Purchase
	err := q.QueryRowContext(ctx, `SELECT valid, refused FROM economy_freezes WHERE event_id = ?`, eventID).Scan(&p.Valid, &p.Refused)
	if errors.Is(err, sql.ErrNoRows) {
		return p, false, nil
	}
	if err != nil {
		return p, false, fmt.Errorf("read purchase: %w", err)
	}
	return p, true, nil
}

// FreezeLedger is the projected state of the Streak and its Freezes, as of
// the last day the log closed (Cursor): the days before it are settled.
type FreezeLedger struct {
	// Cursor is the latest day the log has reached; the days before it
	// are closed.
	Cursor review.Day
	// FirstDay is the first day of the Daily Review.
	FirstDay review.Day
	// Streak is the Streak as the log counted it, and Best the longest.
	Streak int
	Best   int
	// Held counts the valid Freezes not consumed yet.
	Held int
	// Frozen are the missed days a Freeze protected.
	Frozen map[review.Day]bool
	// Bought counts the valid purchases.
	Bought int
}

// StreakFreezes returns the FreezeLedger.
func StreakFreezes(ctx context.Context, q Querier) (FreezeLedger, error) {
	st, err := loadEconomyState(ctx, q)
	if err != nil {
		return FreezeLedger{}, err
	}
	l := FreezeLedger{Cursor: st.Cursor, FirstDay: st.FirstDay, Streak: st.Streak, Best: st.Best, Frozen: map[review.Day]bool{}}
	rows, err := q.QueryContext(ctx, `SELECT consumed_day FROM economy_freezes WHERE valid = 1`)
	if err != nil {
		return l, fmt.Errorf("read freezes: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var day sql.NullString
		if err := rows.Scan(&day); err != nil {
			return l, fmt.Errorf("read freezes: %w", err)
		}
		l.Bought++
		if day.Valid {
			l.Frozen[review.Day(day.String)] = true
		} else {
			l.Held++
		}
	}
	return l, rows.Err()
}

// Unlocked is an Achievement unlocked, and when.
type Unlocked struct {
	ID economy.AchievementID
	At time.Time
}

// UnlockedAchievements returns the unlocked Achievements by id.
func UnlockedAchievements(ctx context.Context, q Querier) (map[economy.AchievementID]time.Time, error) {
	rows, err := q.QueryContext(ctx, `SELECT id, at_ns FROM economy_achievements`)
	if err != nil {
		return nil, fmt.Errorf("read achievements: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[economy.AchievementID]time.Time{}
	for rows.Next() {
		var (
			id string
			ns int64
		)
		if err := rows.Scan(&id, &ns); err != nil {
			return nil, fmt.Errorf("read achievements: %w", err)
		}
		out[economy.AchievementID(id)] = time.Unix(0, ns).UTC()
	}
	return out, rows.Err()
}

// Celebration is a level-up or an Achievement to celebrate until the user
// dismisses it.
type Celebration struct {
	Key  string
	Kind string
	// Ref is the Achievement id or the Topic.
	Ref   string
	Level int
	At    time.Time
}

// PendingCelebrations returns the celebrations not dismissed yet, oldest
// first.
func PendingCelebrations(ctx context.Context, q Querier) ([]Celebration, error) {
	rows, err := q.QueryContext(ctx, `SELECT key, kind, ref, level, at_ns FROM economy_celebrations WHERE dismissed_at_ns IS NULL ORDER BY at_ns, key`)
	if err != nil {
		return nil, fmt.Errorf("read celebrations: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []Celebration
	for rows.Next() {
		var (
			c  Celebration
			ns int64
		)
		if err := rows.Scan(&c.Key, &c.Kind, &c.Ref, &c.Level, &ns); err != nil {
			return nil, fmt.Errorf("read celebrations: %w", err)
		}
		c.At = time.Unix(0, ns).UTC()
		out = append(out, c)
	}
	return out, rows.Err()
}

// TopicLevels returns the Topic Level of every Topic of the current Notes,
// sorted by Topic.
func TopicLevels(ctx context.Context, q Querier) ([]TopicLevel, error) {
	return topicLevelsFor(ctx, q, nil)
}

// EconomyMeasures are the counts the Achievements' progress is shown
// against.
type EconomyMeasures struct {
	MatureClaims    int
	GapsClosed      int
	LevelsCompleted int
	// TopicLevelsDone is the most levels of Timed Challenge completed in
	// one Topic.
	TopicLevelsDone int
	BestTopicLevel  int
}

// Measures reads the EconomyMeasures.
func Measures(ctx context.Context, q Querier) (EconomyMeasures, error) {
	var m EconomyMeasures
	err := q.QueryRowContext(ctx, `SELECT
		(SELECT COUNT(*) FROM review_cards k JOIN claims c ON c.id = k.claim_id WHERE `+activeClaim+` AND `+matureCondition+`),
		(SELECT COUNT(*) FROM economy_gaps_closed),
		(SELECT COUNT(*) FROM challenge_runs WHERE status = 'completed'),
		(SELECT COALESCE(MAX(n), 0) FROM (SELECT COUNT(*) AS n FROM challenge_progress WHERE kind = 'timed' AND completions > 0 GROUP BY topic)),
		(SELECT COALESCE(MAX(best), 0) FROM economy_topic_levels)`).
		Scan(&m.MatureClaims, &m.GapsClosed, &m.LevelsCompleted, &m.TopicLevelsDone, &m.BestTopicLevel)
	if err != nil {
		return m, fmt.Errorf("read economy measures: %w", err)
	}
	return m, nil
}
