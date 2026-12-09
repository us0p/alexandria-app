// Package reread holds the rules of the Reread list: a passage of a Note the
// user should read again because they answered a Question about it wrong or
// partially, in a Daily Review or a Challenge.
//
// Everything is an event (ADR 0004), so every device converges on the same
// list. A Reread is added by a wrong or partial answer, and it is cleared
// when the user marks it as reread, or when the same Claim is later answered
// correctly in either kind of session.
//
// The package is pure: it defines the event payloads and merges the open
// Rereads into the list items the UI shows. The projection stores the rows
// and the workspace records the events.
package reread

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"
	"time"

	"github.com/us0p/alexandria-app/internal/eventlog"
	"github.com/us0p/alexandria-app/internal/review"
)

// SourceKind says which kind of session raised a Reread.
type SourceKind string

// The source kinds.
const (
	SourceReview    SourceKind = "review"
	SourceChallenge SourceKind = "challenge"
)

// Source is what raised a Reread: the Daily Review, or a Challenge with its
// Topic and Challenge Level (for the label "Challenge, Topic, level 2").
type Source struct {
	Kind  SourceKind `json:"kind"`
	Topic string     `json:"topic,omitempty"`
	Level int        `json:"level,omitempty"`
}

// Added records a Reread: a wrong or partial answer to a Question about a
// passage. The event's id is the Reread's id and its time is when it
// arrived. A Question about a Link records one Added per Note.
type Added struct {
	Source     Source `json:"source"`
	QuestionID string `json:"questionId"`
	// ClaimID is the Claim the Question is about, or the Link item's id.
	ClaimID string `json:"claimId"`
	// NotePath, Section and StartLine..EndLine say where to reread. Section
	// is the heading ("" before the first heading, or for a Link); lines
	// count from 1 in the Note body, and are 0 when the whole Note is meant.
	NotePath  string         `json:"notePath"`
	Section   string         `json:"section,omitempty"`
	StartLine int            `json:"startLine,omitempty"`
	EndLine   int            `json:"endLine,omitempty"`
	Verdict   review.Verdict `json:"verdict"`
	// Prompt and Response are what the user was asked and what they
	// answered, so the reader can show them beside the passage.
	Prompt   string `json:"prompt,omitempty"`
	Response string `json:"response,omitempty"`
	// Expected is the Question's expected answer, in the Question's
	// language; Explanation is why the answer was wrong, as the Correction
	// wrote it ("" for a Skip, a Challenge, or an event written before
	// they were recorded).
	Expected    string `json:"expected,omitempty"`
	Explanation string `json:"explanation,omitempty"`
	// Day is the local day it arrived ("2006-01-02"), which groups the list.
	Day string `json:"day"`
}

// ClearedBy says how a Reread left the list.
type ClearedBy string

// The ways a Reread is cleared.
const (
	// ClearedMarked: the user marked it as reread.
	ClearedMarked ClearedBy = "marked"
	// ClearedReview: the Claim was answered correctly in a Daily Review.
	ClearedReview ClearedBy = "review"
	// ClearedChallenge: the Claim was answered correctly in a Challenge.
	ClearedChallenge ClearedBy = "challenge"
)

// Valid reports whether c is a known way.
func (c ClearedBy) Valid() bool {
	return c == ClearedMarked || c == ClearedReview || c == ClearedChallenge
}

// Cleared records that Rereads left the list. Either RereadIDs names them
// (the user marked a list item), or ClaimID names a Claim answered
// correctly, which clears every Reread of it that is open when the event is
// applied in log order: a Reread added later, or on another device after
// the correct answer in log order, stays.
type Cleared struct {
	By        ClearedBy `json:"by"`
	RereadIDs []string  `json:"rereadIds,omitempty"`
	ClaimID   string    `json:"claimId,omitempty"`
}

// The Reread events.
var (
	AddedKind   = eventlog.NewKind[Added]("reread.added", 1)
	ClearedKind = eventlog.NewKind[Cleared]("reread.cleared", 1)
)

// Record is an open Reread as projected: its payload with its id and the
// time it arrived.
type Record struct {
	ID string
	At time.Time
	Added
}

// Key is what makes two Rereads the same list item: the same Note and the
// same section heading. A Note with no headings (or a passage before the
// first one) has the empty heading, so all its Rereads merge into one item.
// Headings are compared as written, after trimming spaces; the same heading
// text under two parents is one section, as a Claim records only its
// heading.
func Key(notePath, section string) string {
	return notePath + "\x00" + strings.TrimSpace(section)
}

// ItemID is the stable id of the list item for a Note section, safe in a
// URL. It changes if the Note is renamed, which the UI treats like any
// other stale id: the item is not found.
func ItemID(notePath, section string) string {
	sum := sha256.Sum256([]byte(Key(notePath, section)))
	return hex.EncodeToString(sum[:8])
}

// Item is one entry of the Reread list: every open Reread of a Note section
// merged into one.
type Item struct {
	ID       string
	NotePath string
	Section  string
	// StartLine and EndLine span every merged passage (0 when none has
	// lines).
	StartLine, EndLine int
	// Verdict is the worst of the merged ones: wrong over partial.
	Verdict review.Verdict
	// Count is how many Rereads were merged.
	Count int
	// Day is the local day the first of them arrived; FirstAt and LatestAt
	// are the times of the first and the latest.
	Day      string
	FirstAt  time.Time
	LatestAt time.Time
	// Sources are the distinct sources, in order of arrival.
	Sources []Source
	// Rereads are the merged ones, oldest first.
	Rereads []Record
}

// IDs returns the ids of the merged Rereads, which MarkReread clears.
func (i Item) IDs() []string {
	ids := make([]string, len(i.Rereads))
	for n, r := range i.Rereads {
		ids[n] = r.ID
	}
	return ids
}

// Worse returns the worse of two verdicts: wrong, then partial, then
// anything else.
func Worse(a, b review.Verdict) review.Verdict {
	if rank(b) > rank(a) {
		return b
	}
	return a
}

func rank(v review.Verdict) int {
	switch v {
	case review.Wrong:
		return 2
	case review.Partial:
		return 1
	}
	return 0
}

// Merge collapses the open Rereads into list items by Key. Rereads are
// ordered by time, then id, before merging, so the result is the same on
// every device. The items come in order of their first Reread; see ByDay for
// the list's order.
func Merge(open []Record) []Item {
	sorted := slices.Clone(open)
	slices.SortStableFunc(sorted, func(a, b Record) int {
		if c := a.At.Compare(b.At); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	var items []Item
	at := map[string]int{}
	for _, r := range sorted {
		k := Key(r.NotePath, r.Section)
		n, ok := at[k]
		if !ok {
			n = len(items)
			at[k] = n
			items = append(items, Item{
				ID: ItemID(r.NotePath, r.Section), NotePath: r.NotePath, Section: strings.TrimSpace(r.Section),
				Day: r.Day, FirstAt: r.At,
			})
		}
		it := &items[n]
		it.Count++
		it.Verdict = Worse(it.Verdict, r.Verdict)
		it.LatestAt = r.At
		if r.StartLine > 0 && (it.StartLine == 0 || r.StartLine < it.StartLine) {
			it.StartLine = r.StartLine
		}
		it.EndLine = max(it.EndLine, r.EndLine, r.StartLine)
		if !slices.Contains(it.Sources, r.Source) {
			it.Sources = append(it.Sources, r.Source)
		}
		it.Rereads = append(it.Rereads, r)
	}
	return items
}

// DayGroup is the items that first arrived on one local day.
type DayGroup struct {
	Day   string
	Items []Item
}

// ByDay groups items by the local day they first arrived, newest day first,
// and each day's items newest first (by their latest Reread, then id).
func ByDay(items []Item) []DayGroup {
	sorted := slices.Clone(items)
	slices.SortStableFunc(sorted, func(a, b Item) int {
		if c := strings.Compare(b.Day, a.Day); c != 0 {
			return c
		}
		if c := b.LatestAt.Compare(a.LatestAt); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	var out []DayGroup
	for _, it := range sorted {
		if n := len(out); n == 0 || out[n-1].Day != it.Day {
			out = append(out, DayGroup{Day: it.Day})
		}
		g := &out[len(out)-1]
		g.Items = append(g.Items, it)
	}
	return out
}
