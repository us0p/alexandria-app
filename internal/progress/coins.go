package progress

import "github.com/us0p/alexandria-app/internal/eventlog"

// CoinsEarned records Coins added to the balance. Coins are separate from
// XP; the Shop (M9) spends them.
type CoinsEarned struct {
	Amount int `json:"amount"`
	// Source names what earned them, for example CoinSourceChallenge.
	Source string `json:"source"`
	// Ref is the id of what earned them: for a Challenge, the run.
	Ref string `json:"ref,omitempty"`
	// Day is the local day they were earned on.
	Day string `json:"day"`
}

// CoinSourceChallenge is the Source of Coins earned by the first completion
// of a Challenge Level.
const CoinSourceChallenge = "challenge"

// CoinsEarnedKind is the event of Coins earned.
var CoinsEarnedKind = eventlog.NewKind[CoinsEarned]("coins.earned", 1)
