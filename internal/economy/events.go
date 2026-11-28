package economy

import "github.com/us0p/alexandria-app/internal/eventlog"

// MissionsDrawn records a day's Daily Missions, drawn by the first device
// that showed the day. A device that already sees a draw of the day uses
// it. Two devices that draw offline each record theirs; every draw counts
// (see Settle).
type MissionsDrawn struct {
	Day      string      `json:"day"`
	Missions []MissionID `json:"missions"`
	Order    []MissionID `json:"order"`
}

// MissionSwapped records the day's one swap: From in the draw DrawID (the
// id of its mission.drawn) is replaced by To. Only the first valid swap of
// a day, in log order, counts.
type MissionSwapped struct {
	Day    string    `json:"day"`
	DrawID string    `json:"drawId"`
	From   MissionID `json:"from"`
	To     MissionID `json:"to"`
}

// ReviewCleared records that a device saw nothing left due in the Daily
// Review of Day: the fact behind MissionDailyReview. What is due depends
// on settings no event holds (the daily intake of new Claims), so the
// device that saw it says so.
type ReviewCleared struct {
	Day string `json:"day"`
}

// FreezeBought records a Streak Freeze bought in the Shop. Whether it is
// valid (enough Coins, fewer than MaxFreezes held) is decided by the
// projection at its place in the log, so two devices buying offline
// cannot overspend.
type FreezeBought struct {
	Day string `json:"day"`
}

// CelebrationsDismissed records that the user closed celebration banners,
// so they do not come back on another device.
type CelebrationsDismissed struct {
	Keys []string `json:"keys"`
}

// The economy's events. None of them is a credit of Coins.
var (
	MissionsDrawnKind         = eventlog.NewKind[MissionsDrawn]("mission.drawn", 1)
	MissionSwappedKind        = eventlog.NewKind[MissionSwapped]("mission.swapped", 1)
	ReviewClearedKind         = eventlog.NewKind[ReviewCleared]("mission.review_cleared", 1)
	FreezeBoughtKind          = eventlog.NewKind[FreezeBought]("shop.freeze_bought", 1)
	CelebrationsDismissedKind = eventlog.NewKind[CelebrationsDismissed]("celebration.dismissed", 1)
)

// EditKindContradiction is the Note Edit kind of a correction that
// resolves a Contradiction. Contradictions arrive in M7; the Achievement
// unlocks on an applied Note Edit of this kind.
const EditKindContradiction = "contradiction"
