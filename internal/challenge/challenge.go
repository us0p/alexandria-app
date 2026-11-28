// Package challenge holds the pure rules of the Timed Challenge and the
// Connection Challenge: Challenge Levels, which Questions a run may draw, the
// time budget, the Combo multiplier, XP, Coins, Personal Records and unlocks.
//
// Nothing here reads a clock or a random source. The caller passes elapsed
// times and an RNG, and every value is a plain struct with JSON tags, so the
// caller can record it as an event payload. See docs/challenge-rules.md.
package challenge

import (
	"errors"
	"fmt"
)

// Kind says what a Challenge's Questions are about. The rules are the same
// for every Kind; only the question source differs.
type Kind string

// Challenge kinds.
const (
	// KindTimed is the Timed Challenge: Questions about Claims.
	KindTimed Kind = "timed"
	// KindConnection is the Connection Challenge: Questions about Links
	// between Notes in the Topic.
	KindConnection Kind = "connection"
)

// Source returns the question source a Challenge of this Kind draws from.
func (k Kind) Source() Source {
	if k == KindConnection {
		return SourceLink
	}
	return SourceClaim
}

// Valid reports whether k is a known Kind.
func (k Kind) Valid() bool { return k == KindTimed || k == KindConnection }

// Level is a Challenge Level, 1 to 3.
type Level int

// The three Challenge Levels.
const (
	Level1 Level = 1
	Level2 Level = 2
	Level3 Level = 3
)

// LevelSpec is what a Challenge Level asks for and awards.
type LevelSpec struct {
	Level Level `json:"level"`
	// Questions is how many distinct Questions a run draws.
	Questions int `json:"questions"`
	// BaseXP is the XP of a completed run before the Combo multiplier.
	BaseXP int `json:"baseXp"`
	// TimeSharePercent is the share of the reading time the level allows.
	TimeSharePercent int `json:"timeSharePercent"`
}

// Levels lists the Challenge Levels in unlock order.
var Levels = [...]LevelSpec{
	{Level: Level1, Questions: 10, BaseXP: 30, TimeSharePercent: 100},
	{Level: Level2, Questions: 15, BaseXP: 60, TimeSharePercent: 85},
	{Level: Level3, Questions: 20, BaseXP: 90, TimeSharePercent: 70},
}

// Valid reports whether l is one of the three Challenge Levels.
func (l Level) Valid() bool { return l >= Level1 && l <= Level3 }

// Spec returns the definition of level l. It returns the zero LevelSpec for
// an invalid level.
func (l Level) Spec() LevelSpec {
	if !l.Valid() {
		return LevelSpec{}
	}
	return Levels[l-1]
}

// FirstCompletionCoins is the Coins earned the first time a level is
// completed for a Topic. Later completions earn no Coins.
const FirstCompletionCoins = 50

// Challenge identifies what a run is about: one Kind, one Topic, one Level.
type Challenge struct {
	Kind  Kind   `json:"kind"`
	Topic string `json:"topic"`
	Level Level  `json:"level"`
}

// Errors returned by the package.
var (
	ErrInvalidChallenge = errors.New("challenge: invalid challenge")
	ErrLevelLocked      = errors.New("challenge: level is locked")
	ErrWrongDraw        = errors.New("challenge: draw does not fit the level")
	ErrRunOver          = errors.New("challenge: run is over")
	ErrRunNotOver       = errors.New("challenge: run is not over")
	ErrTimeUp           = errors.New("challenge: time ran out")
	ErrTimeBackwards    = errors.New("challenge: answer time went backwards")
	ErrOtherProgress    = errors.New("challenge: outcome belongs to another Topic or Kind")
)

// Validate reports whether c names a known Kind, a Topic and a valid Level.
func (c Challenge) Validate() error {
	switch {
	case !c.Kind.Valid():
		return fmt.Errorf("%w: unknown kind %q", ErrInvalidChallenge, c.Kind)
	case c.Topic == "":
		return fmt.Errorf("%w: no topic", ErrInvalidChallenge)
	case !c.Level.Valid():
		return fmt.Errorf("%w: level %d", ErrInvalidChallenge, c.Level)
	}
	return nil
}
