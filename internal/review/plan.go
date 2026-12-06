package review

import (
	"slices"
	"time"
)

// Day is a local calendar day, "2006-01-02". The day boundary is local
// midnight.
type Day string

// DayOf returns the local day of t in loc.
func DayOf(t time.Time, loc *time.Location) Day {
	return Day(t.In(loc).Format(time.DateOnly))
}

// Start returns local midnight at the start of d, in loc.
func (d Day) Start(loc *time.Location) time.Time {
	t, err := time.ParseInLocation(time.DateOnly, string(d), loc)
	if err != nil {
		return time.Time{}
	}
	return t
}

// End returns local midnight at the end of d: the start of the next day.
func (d Day) End(loc *time.Location) time.Time { return d.Next().Start(loc) }

// Next returns the day after d.
func (d Day) Next() Day { return d.add(1) }

// Prev returns the day before d.
func (d Day) Prev() Day { return d.add(-1) }

func (d Day) add(n int) Day {
	t, err := time.Parse(time.DateOnly, string(d))
	if err != nil {
		return d
	}
	return Day(t.AddDate(0, 0, n).Format(time.DateOnly))
}

// InReview is a Claim that has entered review, with its replayed card.
type InReview struct {
	ClaimID string
	Card    Card
}

// PlanInput is what the Daily Review of a day is built from.
type PlanInput struct {
	// End is the end of the day (the next local midnight): a card due
	// before it is due today.
	End time.Time
	// InReview are the active Claims that have entered review.
	InReview []InReview
	// Rechecks are the active Claims with a Recheck flag.
	Rechecks []string
	// Queue are the active Claims that have not entered review, oldest Note
	// first.
	Queue []string
	// IntroducedToday counts the Claims that entered review today.
	IntroducedToday int
	// NewPerDay is the daily intake of new Claims.
	NewPerDay int
	// LinkQueue are the Link items (M8) that have not entered review, in
	// the order they were recorded. They have their own intake:
	// NewLinksPerDay minus LinksIntroducedToday. Due and Rechecked Link
	// items come in through InReview and Rechecks, like Claims.
	LinkQueue            []string
	LinksIntroducedToday int
	NewLinksPerDay       int
	// Keep, when set, limits the plan to the items it accepts (the Focus,
	// by Claim or Link item id): the rest stay due, untouched, and do not
	// use up the new-item intake.
	Keep func(itemID string) bool
}

// Item is one Claim of the Daily Review.
type Item struct {
	ClaimID string
	Kind    ItemKind
	// Recheck: a Recheck flag is on the Claim.
	Recheck bool
}

// Plan returns the Questions due today, one per Claim: the due cards
// (earliest due first), then the Rechecks of Claims that are not due, then
// today's new intake from the head of the queue, at most NewPerDay minus the
// Claims already introduced today, then the new Link items, at most
// NewLinksPerDay minus the Link items already introduced today.
func Plan(in PlanInput) []Item {
	if in.Keep != nil {
		in = filtered(in)
	}
	recheck := map[string]bool{}
	for _, id := range in.Rechecks {
		recheck[id] = true
	}
	due := slices.Clone(in.InReview)
	slices.SortStableFunc(due, func(a, b InReview) int { return a.Card.Due.Compare(b.Card.Due) })
	var out []Item
	seen := map[string]bool{}
	for _, c := range due {
		if c.Card.Due.Before(in.End) && !seen[c.ClaimID] {
			seen[c.ClaimID] = true
			out = append(out, Item{ClaimID: c.ClaimID, Kind: KindDue, Recheck: recheck[c.ClaimID]})
		}
	}
	inReview := map[string]bool{}
	for _, c := range in.InReview {
		inReview[c.ClaimID] = true
	}
	for _, id := range in.Rechecks {
		if !seen[id] {
			seen[id] = true
			kind := KindRecheck
			if !inReview[id] {
				// A Claim never reviewed has no schedule to protect.
				kind = KindNew
			}
			out = append(out, Item{ClaimID: id, Kind: kind, Recheck: true})
		}
	}
	room := max(in.NewPerDay-in.IntroducedToday, 0)
	for _, id := range in.Queue {
		if room == 0 {
			break
		}
		if seen[id] || inReview[id] {
			continue
		}
		seen[id] = true
		out = append(out, Item{ClaimID: id, Kind: KindNew})
		room--
	}
	room = max(in.NewLinksPerDay-in.LinksIntroducedToday, 0)
	for _, id := range in.LinkQueue {
		if room == 0 {
			break
		}
		if seen[id] || inReview[id] {
			continue
		}
		seen[id] = true
		out = append(out, Item{ClaimID: id, Kind: KindNew})
		room--
	}
	return out
}

// Blocks returns how many blocks n Questions make.
func Blocks(n int) int { return (n + BlockSize - 1) / BlockSize }

// NextBlock returns the items of the next block: the first BlockSize of the
// plan.
func NextBlock(plan []Item) []Item {
	return slices.Clone(plan[:min(len(plan), BlockSize)])
}

// filtered returns in with only the items in.Keep accepts.
func filtered(in PlanInput) PlanInput {
	keep := in.Keep
	in.InReview = slices.DeleteFunc(slices.Clone(in.InReview), func(c InReview) bool { return !keep(c.ClaimID) })
	in.Rechecks = slices.DeleteFunc(slices.Clone(in.Rechecks), func(id string) bool { return !keep(id) })
	in.Queue = slices.DeleteFunc(slices.Clone(in.Queue), func(id string) bool { return !keep(id) })
	in.LinkQueue = slices.DeleteFunc(slices.Clone(in.LinkQueue), func(id string) bool { return !keep(id) })
	return in
}
