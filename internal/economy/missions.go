package economy

import (
	"crypto/sha256"
	"encoding/binary"
	"math/rand/v2"
	"slices"
)

// MissionID names a Daily Mission.
type MissionID string

// The Daily Missions.
const (
	// MissionDailyReview is always the first mission of the day.
	MissionDailyReview MissionID = "daily_review"
	MissionTwoBlocks   MissionID = "two_blocks"
	MissionAnyLevel    MissionID = "any_level"
	MissionComboLevel  MissionID = "combo_level"
	// MissionConnection waits for the Connection Challenge (M8): it is
	// never eligible until Eligibility.ConnectionPlayable is set.
	MissionConnection   MissionID = "connection_level"
	MissionRechecks     MissionID = "rechecks"
	MissionCloseGap     MissionID = "close_gap"
	MissionAddKnowledge MissionID = "add_knowledge"
)

// Mission is a Daily Mission as the user reads it.
type Mission struct {
	ID    MissionID
	Title string
	// Detail says when it counts as done.
	Detail string
}

// Missions lists every Daily Mission, the Daily Review first.
var Missions = []Mission{
	{MissionDailyReview, "Concluir a Daily Review", "Responda tudo o que está para hoje. Conta também quando não há nada para revisar."},
	{MissionTwoBlocks, "Responder 2 blocos da Daily Review", "Complete dois blocos da Daily Review hoje."},
	{MissionAnyLevel, "Completar qualquer nível de Timed Challenge", "Complete um nível de Timed Challenge antes de o tempo acabar."},
	{MissionComboLevel, "Completar um nível com combo ≥ 50%", "Termine um nível com um Combo de pelo menos metade das perguntas."},
	{MissionConnection, "Completar um nível de Connection Challenge", "Complete um nível de Connection Challenge."},
	{MissionRechecks, "Resolver todos os Rechecks", "Responda na Daily Review cada pergunta marcada para Recheck."},
	{MissionCloseGap, "Fechar uma Knowledge Gap", "Escreva a nota que um Link já aponta e aplique o Scan."},
	{MissionAddKnowledge, "Adicionar conhecimento", "Adicione ou altere uma nota que renda pelo menos 3 Claims novas."},
}

// MissionByID returns a Daily Mission.
func MissionByID(id MissionID) (Mission, bool) {
	for _, m := range Missions {
		if m.ID == id {
			return m, true
		}
	}
	return Mission{}, false
}

// The numbers of the Daily Missions.
const (
	// MissionsPerDay is how many missions a day offers.
	MissionsPerDay = 3
	// MissionCoins is what each completed mission earns.
	MissionCoins = 10
	// AllMissionsBonus is earned once all three missions of a day are
	// done, so a day earns at most 40 Coins.
	AllMissionsBonus = 10
	// TwoBlocksMinDue is how many items must be due for
	// MissionTwoBlocks to be offered.
	TwoBlocksMinDue = 20
	// MinNewClaims is how many new Claims MissionAddKnowledge asks of
	// one Note.
	MinNewClaims = 3
)

// Eligibility is what the day looks like when its missions are drawn.
type Eligibility struct {
	// Due counts the items of today's Daily Review.
	Due int
	// LevelPlayable: some Timed Challenge level is unlocked and not
	// blocked.
	LevelPlayable bool
	// ConnectionPlayable: the same for the Connection Challenge (M8).
	ConnectionPlayable bool
	// Rechecks counts the pending Rechecks.
	Rechecks int
	// Gaps counts the open Knowledge Gaps.
	Gaps int
}

// Eligible reports whether a mission can be drawn on such a day.
func (e Eligibility) Eligible(id MissionID) bool {
	switch id {
	case MissionTwoBlocks:
		return e.Due >= TwoBlocksMinDue
	case MissionAnyLevel, MissionComboLevel:
		return e.LevelPlayable
	case MissionConnection:
		return e.ConnectionPlayable
	case MissionRechecks:
		return e.Rechecks > 0
	case MissionCloseGap:
		return e.Gaps > 0
	case MissionAddKnowledge:
		return true
	default:
		return false
	}
}

// Draw is a day's Daily Missions.
type Draw struct {
	// Missions are the day's missions, MissionDailyReview first.
	Missions []MissionID
	// Order is every eligible mission but the Daily Review, shuffled: the
	// drawn ones come first, and a swap takes the next one not offered.
	Order []MissionID
}

// DrawMissions draws a day's missions: the Daily Review, then two of the
// missions eligible that day, by a shuffle seeded with the day and the
// Library id. The same day, Library and eligibility give the same draw on
// every device.
func DrawMissions(day, libraryID string, e Eligibility) Draw {
	var pool []MissionID
	for _, m := range Missions {
		if m.ID != MissionDailyReview && e.Eligible(m.ID) {
			pool = append(pool, m.ID)
		}
	}
	slices.Sort(pool)
	sum := sha256.Sum256([]byte("alexandria/daily-missions\x00" + libraryID + "\x00" + day))
	r := rand.New(rand.NewPCG(binary.LittleEndian.Uint64(sum[:8]), binary.LittleEndian.Uint64(sum[8:16]))) //nolint:gosec // a deterministic draw, not a secret
	r.Shuffle(len(pool), func(i, j int) { pool[i], pool[j] = pool[j], pool[i] })
	d := Draw{Missions: []MissionID{MissionDailyReview}, Order: pool}
	d.Missions = append(d.Missions, pool[:min(MissionsPerDay-1, len(pool))]...)
	return d
}

// SwapFor returns the mission that replaces from: the first in the draw's
// Order that is not offered yet. ok is false when from cannot be swapped
// (the Daily Review, or a mission not offered) or nothing is left.
func (d Draw) SwapFor(from MissionID) (MissionID, bool) {
	if from == MissionDailyReview || !slices.Contains(d.Missions, from) {
		return "", false
	}
	for _, id := range d.Order {
		if !slices.Contains(d.Missions, id) {
			return id, true
		}
	}
	return "", false
}

// Swapped returns the draw with from replaced by to, in place.
func (d Draw) Swapped(from, to MissionID) Draw {
	out := Draw{Missions: slices.Clone(d.Missions), Order: d.Order}
	if i := slices.Index(out.Missions, from); i >= 0 {
		out.Missions[i] = to
	}
	return out
}

// DayRewards are what a day's missions have earned so far.
type DayRewards struct {
	// Credited are the missions paid MissionCoins, at most
	// MissionsPerDay.
	Credited []MissionID
	// Bonus is true once AllMissionsBonus was paid.
	Bonus bool
}

// Coins is the total of a day's rewards.
func (r DayRewards) Coins() int {
	n := len(r.Credited) * MissionCoins
	if r.Bonus {
		n += AllMissionsBonus
	}
	return n
}

// Settle returns what a day's missions earn now that were not paid yet.
//
// draws are the day's draws as they stand after a swap: usually one, but
// two devices that drew offline with a different eligibility each have
// theirs, and a mission completed on any device counts. Every mission
// offered by any draw and done pays MissionCoins, up to MissionsPerDay of
// them, and the bonus is paid once the missions of one draw are all done.
// A day never earns more than 40 Coins.
func Settle(draws [][]MissionID, done func(MissionID) bool, paid DayRewards) (pay []MissionID, bonus bool) {
	count := len(paid.Credited)
	for _, missions := range draws {
		for _, id := range missions {
			if count >= MissionsPerDay {
				break
			}
			if done(id) && !slices.Contains(paid.Credited, id) && !slices.Contains(pay, id) {
				pay = append(pay, id)
				count++
			}
		}
	}
	if paid.Bonus {
		return pay, false
	}
	for _, missions := range draws {
		all := len(missions) > 0
		for _, id := range missions {
			all = all && done(id)
		}
		if all {
			return pay, true
		}
	}
	return pay, false
}
