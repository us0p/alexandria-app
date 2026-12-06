// Package focus holds the Focus (the Topics and Notes the user chose to
// study) and the rules that say what falls inside it.
//
// The Focus is recorded as an event, and the last one in log order wins on
// every device, like the App Language. Clearing the Focus records an empty
// one.
package focus

import (
	"slices"
	"strings"

	"github.com/us0p/alexandria-app/internal/eventlog"
)

// Focus is a set of Topics and Note paths. The zero value is empty: nothing
// is filtered out. A Selection (the scope of a Focus Session) has the same
// shape.
type Focus struct {
	// Topics are Topic names.
	Topics []string `json:"topics,omitempty"`
	// Notes are Note paths, relative to the Library.
	Notes []string `json:"notes,omitempty"`
}

// Set records the user's choice of Focus. It replaces the previous one.
type Set struct {
	Focus
}

// SetKind is the focus.set event. The last one in log order wins, on every
// device (the projection applies events in eventlog.Compare order).
var SetKind = eventlog.NewKind[Set]("focus.set", 1)

// Normalize returns f with blanks removed and each list deduplicated and
// sorted, so two devices that chose the same set record the same one.
func (f Focus) Normalize() Focus {
	return Focus{Topics: tidy(f.Topics), Notes: tidy(f.Notes)}
}

func tidy(in []string) []string {
	var out []string
	for _, s := range in {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	slices.Sort(out)
	out = slices.Compact(out)
	if len(out) == 0 {
		return nil
	}
	return out
}

// Empty reports whether nothing is selected.
func (f Focus) Empty() bool { return len(f.Topics) == 0 && len(f.Notes) == 0 }

// Equal reports whether two Focus sets hold the same Topics and Notes.
func (f Focus) Equal(o Focus) bool {
	a, b := f.Normalize(), o.Normalize()
	return slices.Equal(a.Topics, b.Topics) && slices.Equal(a.Notes, b.Notes)
}

// Covers reports whether a Note, given by its path and Topics, is inside
// the Focus: it is a focused Note or has a focused Topic. An empty Focus
// covers every Note.
func (f Focus) Covers(path string, topics []string) bool {
	if f.Empty() {
		return true
	}
	if slices.Contains(f.Notes, path) {
		return true
	}
	for _, t := range topics {
		if slices.Contains(f.Topics, t) {
			return true
		}
	}
	return false
}

// CoversItem reports whether a review item is inside the Focus, given the
// paths of its Notes: a Claim has one, a Link item two, and it counts when
// either is inside. topicsOf returns a Note's Topics.
func (f Focus) CoversItem(paths []string, topicsOf func(path string) []string) bool {
	if f.Empty() {
		return true
	}
	for _, p := range paths {
		if f.Covers(p, topicsOf(p)) {
			return true
		}
	}
	return false
}
