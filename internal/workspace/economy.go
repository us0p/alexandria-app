package workspace

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/us0p/alexandria-app/internal/economy"
	"github.com/us0p/alexandria-app/internal/library"
	"github.com/us0p/alexandria-app/internal/progress"
	"github.com/us0p/alexandria-app/internal/projection"
	"github.com/us0p/alexandria-app/internal/review"
)

// Errors of the economy operations.
var (
	// ErrSwapUsed is returned when the day's swap was already used.
	ErrSwapUsed = errors.New("workspace: today's swap was already used")
	// ErrCannotSwap is returned for a mission that cannot be swapped: the
	// Daily Review, one already done, one not offered, or when no other
	// eligible mission is left.
	ErrCannotSwap = errors.New("workspace: this mission cannot be swapped")
)

// DailyMission is one of today's Daily Missions.
type DailyMission struct {
	economy.Mission
	// Done is true once it was met today, on any device.
	Done bool
	// CanSwap offers the day's swap for it.
	CanSwap bool
}

// DailyMissions are today's Daily Missions.
type DailyMissions struct {
	Day      review.Day
	Missions []DailyMission
	// Swapped is true once the day's swap was used.
	Swapped bool
	// Coins are what today's missions earned, Bonus included.
	Coins int
	Bonus bool
}

// CanSwap reports whether the day's swap is offered for a mission.
func (d DailyMissions) CanSwap() bool {
	for _, m := range d.Missions {
		if m.CanSwap {
			return true
		}
	}
	return false
}

// AllDone reports whether every mission shown is done.
func (d DailyMissions) AllDone() bool {
	for _, m := range d.Missions {
		if !m.Done {
			return false
		}
	}
	return len(d.Missions) > 0
}

// DailyMissions returns today's Daily Missions. The first look of the day
// draws them (unless another device's draw has synced) and records the
// draw, so they stay the same all day. It also records that the Daily
// Review has nothing left due, when that is so.
func (w *Workspace) DailyMissions(ctx context.Context) (DailyMissions, error) {
	w.rv.mu.Lock()
	defer w.rv.mu.Unlock()
	today := w.rv.today()
	db := w.cache.DB()
	dm, err := projection.DailyMissionsOn(ctx, db, today)
	if err != nil {
		return DailyMissions{}, err
	}
	if len(dm.Draws) == 0 {
		e, err := w.missionEligibility(ctx, today)
		if err != nil {
			return DailyMissions{}, err
		}
		d := economy.DrawMissions(string(today), w.log.LibraryID(), e)
		if _, err := record(ctx, w, economy.MissionsDrawnKind, economy.MissionsDrawn{Day: string(today), Missions: d.Missions, Order: d.Order}); err != nil {
			return DailyMissions{}, err
		}
	}
	if err := w.noteReviewCleared(ctx, today); err != nil {
		return DailyMissions{}, err
	}
	return w.dailyMissions(ctx, today)
}

func (w *Workspace) dailyMissions(ctx context.Context, today review.Day) (DailyMissions, error) {
	dm, err := projection.DailyMissionsOn(ctx, w.cache.DB(), today)
	if err != nil {
		return DailyMissions{}, err
	}
	out := DailyMissions{Day: today, Swapped: dm.Swapped, Coins: dm.Rewards.Coins(), Bonus: dm.Rewards.Bonus}
	if len(dm.Draws) == 0 {
		return out, nil
	}
	shown := dm.Draws[0]
	for _, id := range shown.Missions {
		m, ok := economy.MissionByID(id)
		if !ok {
			continue // a mission of a newer app version
		}
		_, other := shown.SwapFor(id)
		out.Missions = append(out.Missions, DailyMission{Mission: m, Done: dm.Done[id], CanSwap: !dm.Swapped && !dm.Done[id] && other})
	}
	return out, nil
}

// missionEligibility is what decides which missions can be drawn today.
func (w *Workspace) missionEligibility(ctx context.Context, today review.Day) (economy.Eligibility, error) {
	plan, _, _, err := w.plan(ctx, today)
	if err != nil {
		return economy.Eligibility{}, err
	}
	e := economy.Eligibility{Due: len(plan)}
	topics, err := w.topicChallenges(ctx)
	if err != nil {
		return e, err
	}
	for _, t := range topics {
		for _, l := range t.Levels {
			e.LevelPlayable = e.LevelPlayable || l.Playable()
		}
		// A Connection level is playable for some Topic (M8): unlocked,
		// with enough seen Link items.
		for _, l := range t.Connection {
			e.ConnectionPlayable = e.ConnectionPlayable || l.Playable()
		}
	}
	rechecks, err := projection.OpenRechecks(ctx, w.cache.DB())
	if err != nil {
		return e, err
	}
	linkRechecks, err := projection.OpenLinkRechecks(ctx, w.cache.DB())
	if err != nil {
		return e, err
	}
	e.Rechecks = len(rechecks) + len(linkRechecks)
	snap, _ := w.Applied()
	e.Gaps = len(library.New(snap).KnowledgeGaps())
	return e, nil
}

// noteReviewCleared records that today's Daily Review has nothing left
// due, once a day. While extraction is still working, the Claims it brings
// may be due, so nothing is recorded yet. The caller holds w.rv.mu.
func (w *Workspace) noteReviewCleared(ctx context.Context, today review.Day) error {
	dm, err := projection.DailyMissionsOn(ctx, w.cache.DB(), today)
	if err != nil || dm.Done[economy.MissionDailyReview] {
		return err
	}
	p, err := w.ExtractionProgress(ctx)
	if err != nil {
		return err
	}
	if p.Enabled && p.Paused == nil && (p.Running != "" || p.Remaining() > 0) {
		return nil
	}
	plan, _, _, err := w.plan(ctx, today)
	if err != nil || len(plan) > 0 {
		return err
	}
	_, err = record(ctx, w, economy.ReviewClearedKind, economy.ReviewCleared{Day: string(today)})
	return err
}

// SwapMission uses the day's one swap on mission from: it is replaced by
// the next eligible mission of the day's draw.
func (w *Workspace) SwapMission(ctx context.Context, from economy.MissionID) (DailyMissions, error) {
	w.rv.mu.Lock()
	defer w.rv.mu.Unlock()
	today := w.rv.today()
	dm, err := projection.DailyMissionsOn(ctx, w.cache.DB(), today)
	if err != nil {
		return DailyMissions{}, err
	}
	if dm.Swapped {
		return w.dailyMissions(ctx, today)
	}
	if len(dm.Draws) == 0 || dm.Done[from] {
		return DailyMissions{}, ErrCannotSwap
	}
	draw := dm.Draws[0]
	to, ok := draw.SwapFor(from)
	if !ok {
		return DailyMissions{}, ErrCannotSwap
	}
	e, err := record(ctx, w, economy.MissionSwappedKind, economy.MissionSwapped{Day: string(today), DrawID: draw.ID, From: from, To: to})
	if err != nil {
		return DailyMissions{}, err
	}
	valid, _, err := projection.SwapValid(ctx, w.cache.DB(), e.ID)
	if err != nil {
		return DailyMissions{}, err
	}
	out, err := w.dailyMissions(ctx, today)
	if err == nil && !valid {
		err = ErrSwapUsed
	}
	return out, err
}

// freezeSet is the Freezer of the days a Streak Freeze protected.
type freezeSet map[review.Day]bool

func (f freezeSet) Frozen(d review.Day) bool { return f[d] }

// freezes returns the days Freezes protected and the Freezes still held
// today. The log settles a day once a later day's event is applied; the
// days it has not settled yet are settled here the same way, without
// recording anything, so the dashboard is right before the day's first
// event.
func (w *Workspace) freezes(ctx context.Context, today review.Day, facts progress.DayFacts) (freezeSet, int, error) {
	l, err := projection.StreakFreezes(ctx, w.cache.DB())
	if err != nil {
		return nil, 0, err
	}
	frozen := freezeSet(maps.Clone(l.Frozen))
	st := economy.StreakState{Days: l.Streak, Held: l.Held}
	for d := l.Cursor; d != "" && d < today; d = d.Next() {
		if st.Days == 0 || l.FirstDay == "" || d < l.FirstDay || facts.Completed(d) {
			continue
		}
		var consumed bool
		if st, consumed = st.Miss(); consumed {
			frozen[d] = true
		}
	}
	return frozen, st.Held, nil
}

// Shop is the Shop: what the user holds and whether a Streak Freeze can
// be bought.
type Shop struct {
	Coins int
	// Held counts the Streak Freezes held; Max is the most allowed.
	Held  int
	Max   int
	Price int
	// Refusal says why a Freeze cannot be bought now, or is nil.
	Refusal error
}

// Missing is how many Coins short of the price the balance is, 0 when the
// price is covered or when the refusal is not about Coins (the maximum of
// Freezes is held: buying is impossible whatever the balance).
func (s Shop) Missing() int {
	if s.Max > 0 && s.Held >= s.Max {
		return 0
	}
	return max(0, s.Price-s.Coins)
}

// CanBuy reports whether a Streak Freeze can be bought.
func (s Shop) CanBuy() bool { return s.Refusal == nil }

// Shop returns the Shop.
func (w *Workspace) Shop(ctx context.Context) (Shop, error) {
	w.rv.mu.Lock()
	defer w.rv.mu.Unlock()
	return w.shop(ctx)
}

func (w *Workspace) shop(ctx context.Context) (Shop, error) {
	today := w.rv.today()
	coins, err := projection.CoinBalance(ctx, w.cache.DB())
	if err != nil {
		return Shop{}, err
	}
	plan, _, _, err := w.plan(ctx, today)
	if err != nil {
		return Shop{}, err
	}
	completed, _, err := projection.CompletedDays(ctx, w.cache.DB())
	if err != nil {
		return Shop{}, err
	}
	facts := &dayFacts{today: today, dueToday: len(plan) > 0, completed: completed}
	_, held, err := w.freezes(ctx, today, facts)
	if err != nil {
		return Shop{}, err
	}
	return Shop{Coins: coins, Held: held, Max: economy.MaxFreezes, Price: economy.FreezePrice, Refusal: economy.CheckFreezePurchase(coins, held, economy.FreezePrice)}, nil
}

// BuyFreeze buys a Streak Freeze. The purchase is recorded, and its
// validity is what the log decides at its place: it fails with
// economy.ErrInsufficientCoins or economy.ErrFreezeLimit, before recording
// when this device already sees why, or after when the projection refuses
// it.
func (w *Workspace) BuyFreeze(ctx context.Context) (Shop, error) {
	w.rv.mu.Lock()
	defer w.rv.mu.Unlock()
	s, err := w.shop(ctx)
	if err != nil {
		return s, err
	}
	if s.Refusal != nil {
		return s, s.Refusal
	}
	e, err := record(ctx, w, economy.FreezeBoughtKind, economy.FreezeBought{Day: string(w.rv.today()), Price: economy.FreezePrice})
	if err != nil {
		return s, err
	}
	p, ok, err := projection.FreezePurchase(ctx, w.cache.DB(), e.ID)
	if err != nil {
		return s, err
	}
	if s, err = w.shop(ctx); err != nil {
		return s, err
	}
	switch {
	case !ok:
		return s, fmt.Errorf("purchase %s was not projected", e.ID)
	case p.Refused == economy.RefusedLimit:
		return s, economy.ErrFreezeLimit
	case p.Refused == economy.RefusedCoins:
		return s, economy.ErrInsufficientCoins
	}
	return s, nil
}

// AchievementStatus is an Achievement with where the user stands.
type AchievementStatus struct {
	economy.Achievement
	Unlocked bool
	At       time.Time
	// Progress and Goal show how close it is (Progress is capped at
	// Goal).
	Progress int
	Goal     int
}

// Achievements lists every Achievement, in catalog order, with progress.
func (w *Workspace) Achievements(ctx context.Context) ([]AchievementStatus, error) {
	db := w.cache.DB()
	unlocked, err := projection.UnlockedAchievements(ctx, db)
	if err != nil {
		return nil, err
	}
	m, err := projection.Measures(ctx, db)
	if err != nil {
		return nil, err
	}
	t, err := w.ReviewToday(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]AchievementStatus, 0, len(economy.Achievements))
	for _, a := range economy.Achievements {
		s := AchievementStatus{Achievement: a, Goal: a.Target}
		s.At, s.Unlocked = unlocked[a.ID]
		switch a.Group {
		case economy.GroupStreak:
			s.Progress = t.Streak.Days
		case economy.GroupMatureClaims:
			s.Progress = m.MatureClaims
		case economy.GroupGapsClosed:
			s.Progress = m.GapsClosed
		case economy.GroupFirstLevel:
			s.Progress = min(m.LevelsCompleted, 1)
		case economy.GroupTopicLevels:
			s.Progress, s.Goal = m.TopicLevelsDone, 3
		case economy.GroupTopicMax:
			s.Progress, s.Goal = m.BestTopicLevel, progress.MaxTopicLevel
		}
		if s.Unlocked {
			s.Progress = s.Goal
		}
		s.Progress = min(s.Progress, s.Goal)
		out = append(out, s)
	}
	return out, nil
}

// Celebration is a level-up or Achievement to celebrate until dismissed.
type Celebration struct {
	Key string
	// Title and Detail say what happened, in Portuguese.
	Title  string
	Detail string
	// Achievement names the Achievement celebrated, or is "" for a level-up;
	// Topic and Level say which Topic reached which Level. The interface
	// writes its own text from them, in the App Language.
	Achievement economy.AchievementID
	Topic       string
	Level       int
	// Coins are what it earned.
	Coins int
	// Impecavel celebrates with the Impecável gradient; LevelUp is a Topic
	// Level up.
	Impecavel bool
	LevelUp   bool
}

// Celebrations returns the celebrations not dismissed yet, oldest first.
func (w *Workspace) Celebrations(ctx context.Context) ([]Celebration, error) {
	cs, err := projection.PendingCelebrations(ctx, w.cache.DB())
	if err != nil {
		return nil, err
	}
	out := make([]Celebration, 0, len(cs))
	for _, c := range cs {
		switch c.Kind {
		case projection.CelebrationAchievement:
			a, ok := economy.AchievementByID(economy.AchievementID(c.Ref))
			if !ok {
				continue
			}
			out = append(out, Celebration{Key: c.Key, Title: "Conquista: " + a.Title, Detail: a.Detail, Achievement: a.ID, Coins: a.Coins, Impecavel: a.ID == "impecavel"})
		case projection.CelebrationTopicLevel:
			out = append(out, Celebration{
				Key: c.Key, Title: fmt.Sprintf("%s subiu para o nível %d", c.Ref, c.Level),
				Detail: "Mais Claims deste Topic viraram Mature Claims.", Topic: c.Ref, Level: c.Level, LevelUp: true,
			})
		}
	}
	return out, nil
}

// DismissCelebrations records that the user closed these celebrations, so
// no device shows them again. Keys that are not pending are ignored.
func (w *Workspace) DismissCelebrations(ctx context.Context, keys []string) error {
	cs, err := projection.PendingCelebrations(ctx, w.cache.DB())
	if err != nil {
		return err
	}
	var pending []string
	for _, c := range cs {
		if slices.Contains(keys, c.Key) {
			pending = append(pending, c.Key)
		}
	}
	if len(pending) == 0 {
		return nil
	}
	_, err = record(ctx, w, economy.CelebrationsDismissedKind, economy.CelebrationsDismissed{Keys: pending})
	return err
}

// TopicLevels returns the Topic Level of every Topic, by Topic.
func (w *Workspace) TopicLevels(ctx context.Context) (map[string]projection.TopicLevel, error) {
	levels, err := projection.TopicLevels(ctx, w.cache.DB())
	if err != nil {
		return nil, err
	}
	out := make(map[string]projection.TopicLevel, len(levels))
	for _, l := range levels {
		out[l.Topic] = l
	}
	return out, nil
}
