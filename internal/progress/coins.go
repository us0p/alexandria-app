package progress

import "github.com/us0p/alexandria-app/internal/eventlog"

// CoinsEarned records Coins added to the balance. Coins are separate from
// XP; the Shop (M9) spends them.
//
// Coins that follow from another event must be derived from that event by
// its projection, never recorded as a CoinsEarned next to it: two appends
// can be split by a crash, and two devices can each record the same reward
// offline. A Challenge's Coins are derived from challenge.finished this way
// (projection.Challenges). The sources of M9 (Daily Missions, Achievements)
// must do the same from their own events, crediting a reward once per
// merged log in eventlog.Compare order. This Kind stays for Coins that no
// other event implies.
type CoinsEarned struct {
	Amount int `json:"amount"`
	// Source names what earned them.
	Source string `json:"source"`
	// Ref is the id of what earned them.
	Ref string `json:"ref,omitempty"`
	// Day is the local day they were earned on.
	Day string `json:"day"`
}

// CoinSourceChallenge is the Source of the CoinsEarned that versions before
// the derived Rewards recorded after a run's first completion. The ledger
// ignores them: the Challenge projection derives those Coins from the run.
const CoinSourceChallenge = "challenge"

// CoinsEarnedKind is the event of Coins earned.
var CoinsEarnedKind = eventlog.NewKind[CoinsEarned]("coins.earned", 1)
