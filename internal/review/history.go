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

// ClaimHistory is what decides whether a past day had anything due for a
// Claim: when it was active, its answers and its Recheck flags.
type ClaimHistory struct {
	ClaimID string
	// Active is from extraction to retirement.
	Active   Span
	Answers  []Answer
	Rechecks []Span
}

// AnythingDue reports whether the Daily Review of day d had anything in it:
// a Claim that was active that day and was due, flagged for Recheck, or
// still waiting to enter review (the intake always takes at least one). The
// answers given on d itself do not matter: the question is what was due
// when the day began.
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
