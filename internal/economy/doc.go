// Package economy holds the rules of Daily Missions, Achievements and the
// Shop. It is pure: what happened comes in as values.
//
// Nothing here records Coins. Every Coin is derived by projection.Economy
// from the source events, in eventlog.Compare order, so a reward is
// credited once per merged log and a crash cannot keep an action and lose
// its reward. The events of this package are facts (a draw, a swap, a
// purchase, a dismissal), never credits.
package economy
