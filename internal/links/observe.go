package links

import (
	"cmp"
	"path"
	"slices"
	"strings"

	"github.com/us0p/alexandria-app/internal/library"
)

// Observed is a Link between two existing Notes as the Library has it now.
// Several Links from one Note to the same target are one Observed: the first
// typed one, or the first one when none is typed.
type Observed struct {
	Source   string
	SourceID string
	Target   string
	TargetID string
	Type     library.LinkType
	// Link is the Link as written, to find the lines around it.
	Link library.Link
}

// Observe returns the Links between existing Notes of lib, sorted by
// source and target. Only Notes whose body was read (Size >= 0) are looked
// at: a Note known only by its identity facts has no Links yet, and its
// items are left as they are. Knowledge Gaps, attachments (never Links to a
// Note) and a Note's Links to itself are left out.
func Observe(lib *library.Library) []Observed {
	var out []Observed
	for _, n := range lib.Notes("") {
		if n.Size < 0 {
			continue
		}
		index := map[string]int{}
		for _, l := range n.Links {
			res := lib.Resolve(n.Path, l)
			if !res.Exists || res.Target == n.Path {
				continue
			}
			if i, ok := index[res.Target]; ok {
				if out[i].Type == library.LinkUntyped && l.Type != library.LinkUntyped {
					out[i].Type, out[i].Link = l.Type, l
				}
				continue
			}
			t, _ := lib.Note(res.Target)
			index[res.Target] = len(out)
			out = append(out, Observed{Source: n.Path, SourceID: n.ID, Target: res.Target, TargetID: t.ID, Type: l.Type, Link: l})
		}
	}
	slices.SortFunc(out, func(a, b Observed) int {
		return cmp.Or(cmp.Compare(a.Source, b.Source), cmp.Compare(a.Target, b.Target))
	})
	return out
}

// Item is a Link item as recorded so far.
type Item struct {
	ID       string
	Source   string
	SourceID string
	Target   string
	TargetID string
	Type     library.LinkType
	Retired  bool
}

// Library tells Sync what it knows about a path.
type Library interface {
	// Exists reports whether a Note is at path.
	Exists(path string) bool
	// Read reports whether the Note at path was read, so its Links are
	// known.
	Read(path string) bool
}

// Sync compares the Links observed now with the items recorded so far and
// returns what to record: new items, items whose type or Note ids changed,
// Retired items that came back, and the active items to retire. An item
// whose source Note was not read is left as it is, unless one of its Notes
// is gone.
func Sync(observed []Observed, items []Item, lib Library) ([]Recorded, []Retired) {
	type pair struct{ source, target string }
	byPair := map[pair]Item{}
	for _, it := range items {
		p := pair{it.Source, it.Target}
		if cur, ok := byPair[p]; !ok || (cur.Retired && !it.Retired) {
			byPair[p] = it
		}
	}
	handled := map[string]bool{}
	var rec []Recorded
	for _, o := range observed {
		r := Recorded{Source: o.Source, SourceID: o.SourceID, Target: o.Target, TargetID: o.TargetID, Type: o.Type}
		if it, ok := byPair[pair{o.Source, o.Target}]; ok {
			handled[it.ID] = true
			if it.Retired || it.Type != o.Type || it.SourceID != o.SourceID || it.TargetID != o.TargetID {
				r.ItemID = it.ID
				rec = append(rec, r)
			}
			continue
		}
		r.ItemID = NewItemID(o.Source, o.SourceID, o.Target, o.TargetID)
		if handled[r.ItemID] {
			continue
		}
		handled[r.ItemID] = true
		rec = append(rec, r)
	}
	var ret []Retired
	for _, it := range items {
		if it.Retired || handled[it.ID] {
			continue
		}
		switch {
		case !lib.Exists(it.Source) || !lib.Exists(it.Target):
			ret = append(ret, Retired{ItemID: it.ID, Reason: ReasonNoteRemoved})
		case lib.Read(it.Source):
			ret = append(ret, Retired{ItemID: it.ID, Reason: ReasonLinkRemoved})
		}
	}
	slices.SortFunc(ret, func(a, b Retired) int { return cmp.Compare(a.ItemID, b.ItemID) })
	return rec, ret
}

// contextRadius is how many lines around the Link's line Context keeps.
const contextRadius = 2

// maxContext bounds the context sent to the LLM.
const maxContext = 1500

// Context returns the lines of a Note body around the first line that
// writes link, or "" when no line does. The lines are those the relation
// is inferred from.
func Context(body string, link library.Link) string {
	name := strings.TrimSuffix(path.Base(link.Dest), path.Ext(link.Dest))
	lines := strings.Split(body, "\n")
	hit := -1
	for i, line := range lines {
		if !strings.Contains(line, "](") && !strings.Contains(line, "[[") {
			continue
		}
		if (name != "" && strings.Contains(line, name)) || (link.Text != "" && strings.Contains(line, link.Text)) {
			hit = i
			break
		}
	}
	if hit < 0 {
		return ""
	}
	var keep []string
	for i := max(hit-contextRadius, 0); i <= min(hit+contextRadius, len(lines)-1); i++ {
		if s := strings.TrimSpace(lines[i]); s != "" {
			keep = append(keep, s)
		}
	}
	out := strings.Join(keep, "\n")
	if r := []rune(out); len(r) > maxContext {
		out = string(r[:maxContext])
	}
	return out
}
