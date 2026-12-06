package review

import (
	"cmp"
	"slices"
	"time"
)

// SessionSizes are the sizes a Focus Session can have.
var SessionSizes = []int{10, 20, 30}

// ValidSessionSize reports whether n is a size a Focus Session can have.
func ValidSessionSize(n int) bool { return slices.Contains(SessionSizes, n) }

// SessionXP is the XP of a completed Focus Session: half of what the same
// number of Questions earn in Daily Review blocks (blockXP per BlockSize
// Questions), so a full session of 10, 20 or 30 earns 10, 20 or 30 XP when a
// block earns 20. A session shorter than its size is pro-rated by the items
// it holds. Rounded down.
func SessionXP(blockXP, items, size int) int {
	if size <= 0 || items <= 0 {
		return 0
	}
	return blockXP * min(items, size) / (2 * BlockSize)
}

// SessionInput is what a Focus Session is drawn from. Every list is
// already limited to the selection.
type SessionInput struct {
	// End is the end of the local day: a card due before it is due today.
	End time.Time
	// Now is when the session starts, for the retention of seen items.
	Now time.Time
	// Size is how many Questions the session holds.
	Size int
	// InReview are the Claims and Link items that have entered review.
	InReview []InReview
	// Queue are the items that have not entered review, in the order they
	// would enter it. There is no daily limit: a Focus Session is started
	// on purpose.
	Queue []string
}

// SessionDraw is a Focus Session's draw.
type SessionDraw struct {
	// Items are the items drawn, in order: due first, then seen, then new.
	Items []Item
	// What the selection holds of each, before the size cuts it.
	DueAvailable, SeenAvailable, NewAvailable int
	// What the session takes of each.
	DueDrawn, SeenDrawn, NewDrawn int
}

// DrawSession draws a Focus Session in this order, up to Size items:
//
//  1. the items due today (earliest due first), as the Daily Review would;
//  2. the items already seen but not due, the weakest first: by current
//     retrievability (FSRS's probability of recall now, lowest first), which
//     folds in how stable the memory is and how long ago it was reviewed;
//     ties go to the lowest stability, then the most lapses, then the id;
//  3. the new items of the selection, in queue order.
func DrawSession(in SessionInput) SessionDraw {
	var d SessionDraw
	var due, seen []InReview
	inReview := map[string]bool{}
	for _, c := range in.InReview {
		if inReview[c.ClaimID] {
			continue
		}
		inReview[c.ClaimID] = true
		if c.Card.Due.Before(in.End) {
			due = append(due, c)
		} else {
			seen = append(seen, c)
		}
	}
	slices.SortStableFunc(due, func(a, b InReview) int { return a.Card.Due.Compare(b.Card.Due) })
	retention := make(map[string]float64, len(seen))
	for _, c := range seen {
		retention[c.ClaimID] = Retrievability(c.Card, in.Now)
	}
	slices.SortStableFunc(seen, func(a, b InReview) int {
		return cmp.Or(
			cmp.Compare(retention[a.ClaimID], retention[b.ClaimID]),
			cmp.Compare(a.Card.Stability, b.Card.Stability),
			cmp.Compare(b.Card.Lapses, a.Card.Lapses),
			cmp.Compare(a.ClaimID, b.ClaimID),
		)
	})
	var fresh []string
	queued := map[string]bool{}
	for _, id := range in.Queue {
		if !inReview[id] && !queued[id] {
			queued[id] = true
			fresh = append(fresh, id)
		}
	}
	d.DueAvailable, d.SeenAvailable, d.NewAvailable = len(due), len(seen), len(fresh)
	room := max(in.Size, 0)
	for _, c := range due[:min(room, len(due))] {
		d.Items = append(d.Items, Item{ClaimID: c.ClaimID, Kind: KindDue})
	}
	d.DueDrawn = len(d.Items)
	room -= d.DueDrawn
	for _, c := range seen[:min(room, len(seen))] {
		d.Items = append(d.Items, Item{ClaimID: c.ClaimID, Kind: KindSeen})
		d.SeenDrawn++
	}
	room -= d.SeenDrawn
	for _, id := range fresh[:min(room, len(fresh))] {
		d.Items = append(d.Items, Item{ClaimID: id, Kind: KindNew})
		d.NewDrawn++
	}
	return d
}

// Retrievability is the probability, from 0 to 1, that the card's Claim is
// recalled at now, from FSRS's forgetting curve. A card that was never
// reviewed has 0.
func Retrievability(c Card, now time.Time) float64 {
	r, err := scheduler.Retrievability(c, now)
	if err != nil {
		return 0
	}
	return r
}
