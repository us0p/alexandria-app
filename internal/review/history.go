package review

import "time"

// Span is a time interval; a zero Until means it is still open.
type Span struct {
	From, Until time.Time
}

// overlaps reports whether s overlaps [start, end).
func (s Span) overlaps(start, end time.Time) bool {
	return s.From.Before(end) && (s.Until.IsZero() || s.Until.After(start))
}

// ClaimHistory is what decides whether a past day had anything due for one
// review item: when it was active, its answers and its Recheck flags. The
// item is a Claim or a Link item (M8); ClaimID holds the item id, as the
// Review tables do.
type ClaimHistory struct {
	ClaimID string
	// Active is from extraction to retirement for a Claim, and from when it
	// could be asked to retirement for a Link item.
	Active   Span
	Answers  []Answer
	Rechecks []Span
}

// AnythingDue reports whether the Daily Review of day d had anything in it:
// an item (a Claim or a Link item) that was active that day and was due,
// flagged for Recheck, or still waiting to enter review (each intake always
// takes at least one). history must hold both kinds of item: a day where
// only Link items were due is a due day, so missing it breaks the Streak or
// consumes a Freeze. The answers given on d itself do not matter: the
// question is what was due when the day began.
func AnythingDue(d Day, loc *time.Location, history []ClaimHistory) bool {
	start, end := d.Start(loc), d.End(loc)
	for _, h := range history {
		if !h.Active.overlaps(start, end) {
			continue
		}
		for _, r := range h.Rechecks {
			if r.overlaps(start, end) {
				return true
			}
		}
		entered := false
		for _, a := range h.Answers {
			if a.At.Before(start) {
				entered = true
				break
			}
		}
		if !entered {
			return true
		}
		if ReplayBefore(h.Answers, start).Due.Before(end) {
			return true
		}
	}
	return false
}
