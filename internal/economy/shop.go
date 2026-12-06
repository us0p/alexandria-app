package economy

import "errors"

// The Shop's only item.
const (
	// FreezePrice is what a Streak Freeze costs when bought now. Since M12
	// each purchase event records the price it was made at.
	FreezePrice = 300
	// LegacyFreezePrice is the price of the purchases recorded before M12,
	// which carry no price: they stay valid, and cost what they cost then.
	LegacyFreezePrice = 100
	// MaxFreezes is how many Streak Freezes a user can hold.
	MaxFreezes = 2
)

// Why a Streak Freeze purchase is refused.
var (
	ErrInsufficientCoins = errors.New("economy: not enough Coins")
	ErrFreezeLimit       = errors.New("economy: already holding the most Streak Freezes")
)

// Refusal reasons, as the projection records them.
const (
	RefusedCoins = "coins"
	RefusedLimit = "limit"
)

// CheckFreezePurchase decides a purchase from the balance and the Freezes
// held at the point of the log where it was made.
func CheckFreezePurchase(balance, held, price int) error {
	switch {
	case held >= MaxFreezes:
		return ErrFreezeLimit
	case balance < price:
		return ErrInsufficientCoins
	}
	return nil
}

// PriceOf is the price a purchase was made at: the one it records, or
// LegacyFreezePrice for a purchase from before M12.
func PriceOf(b FreezeBought) int {
	if b.Price > 0 {
		return b.Price
	}
	return LegacyFreezePrice
}

// RefusalReason names a CheckFreezePurchase error for the projection, or
// "".
func RefusalReason(err error) string {
	switch {
	case errors.Is(err, ErrFreezeLimit):
		return RefusedLimit
	case errors.Is(err, ErrInsufficientCoins):
		return RefusedCoins
	}
	return ""
}

// StreakState is the Streak with the Freezes that protect it, as it stands
// at the end of a day.
type StreakState struct {
	Days int
	Held int
}

// Miss applies a missed day: one with no exercise completed. A Streak of 0 has nothing to lose, so it stays. Otherwise a
// held Freeze is consumed and the Streak survives, or, with none held, the
// Streak breaks.
func (s StreakState) Miss() (next StreakState, consumed bool) {
	switch {
	case s.Days == 0:
		return s, false
	case s.Held > 0:
		s.Held--
		return s, true
	default:
		s.Days = 0
		return s, false
	}
}
