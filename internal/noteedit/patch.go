package noteedit

import (
	"errors"
	"fmt"
)

// ContextLines is how many unchanged lines a Hunk keeps on each side of a
// change. They anchor the hunk when the file has changed since, so it can
// still be merged in the right place.
const ContextLines = 3

// Patch is a reversible line patch from one version of a file (From) to
// another (To). It stores only the changed lines and their context, never
// the whole file, so Note Edits and Note History stay small in the event
// log.
type Patch struct {
	// From and To are the content hashes (see Hash) of the two versions.
	From  string `json:"from"`
	To    string `json:"to"`
	Hunks []Hunk `json:"hunks"`
}

// Hunk is one changed region with its context, like a unified diff hunk.
type Hunk struct {
	// Line is the index, from 0, in the From version of the hunk's first
	// context or deleted line.
	Line int `json:"line"`
	// Lines are the hunk's lines, each prefixed with its OpKind: ' ' for
	// context, '-' for a line of From only, '+' for a line of To only.
	// Lines keep their terminators.
	Lines []string `json:"lines"`
}

// side returns the hunk's lines as they are in From (old) or in To (new).
func (h Hunk) side(newSide bool) []string {
	var out []string
	for _, l := range h.Lines {
		switch OpKind(l[0]) {
		case OpEqual:
			out = append(out, l[1:])
		case OpDelete:
			if !newSide {
				out = append(out, l[1:])
			}
		case OpInsert:
			if newSide {
				out = append(out, l[1:])
			}
		}
	}
	return out
}

// Old returns the hunk's lines as they are in the From version.
func (h Hunk) Old() []string { return h.side(false) }

// New returns the hunk's lines as they are in the To version.
func (h Hunk) New() []string { return h.side(true) }

// Empty reports whether the patch changes nothing.
func (p Patch) Empty() bool { return len(p.Hunks) == 0 }

// MakePatch returns the patch from one text to another.
func MakePatch(from, to string) Patch {
	a, b := SplitLines(from), SplitLines(to)
	p := Patch{From: Hash([]byte(from)), To: Hash([]byte(to))}
	ops := Diff(a, b)
	// Group the changes: two changes closer than twice the context share
	// one hunk, so hunks never overlap.
	var groups [][]Op
	for i, op := range ops {
		if op.Kind == OpEqual {
			continue
		}
		if n := len(groups); n > 0 {
			g := groups[n-1]
			lastEnd := g[len(g)-1].A
			if g[len(g)-1].Kind == OpDelete {
				lastEnd += g[len(g)-1].N
			}
			if op.A-lastEnd <= 2*ContextLines {
				// Bring in the equal run between them.
				if i > 0 && ops[i-1].Kind == OpEqual && ops[i-1].A >= lastEnd {
					g = append(g, ops[i-1])
				}
				groups[n-1] = append(g, op)
				continue
			}
		}
		groups = append(groups, []Op{op})
	}
	for _, g := range groups {
		p.Hunks = append(p.Hunks, hunkOf(a, b, g))
	}
	return p
}

// hunkOf builds a hunk from a group of ops, adding up to ContextLines of
// context on each side.
func hunkOf(a, b []string, g []Op) Hunk {
	first := g[0]
	start := max(first.A-ContextLines, 0)
	h := Hunk{Line: start}
	for i := start; i < first.A; i++ {
		h.Lines = append(h.Lines, " "+a[i])
	}
	end := 0
	for _, op := range g {
		switch op.Kind {
		case OpEqual:
			for i := range op.N {
				h.Lines = append(h.Lines, " "+a[op.A+i])
			}
			end = op.A + op.N
		case OpDelete:
			for i := range op.N {
				h.Lines = append(h.Lines, "-"+a[op.A+i])
			}
			end = op.A + op.N
		case OpInsert:
			for i := range op.N {
				h.Lines = append(h.Lines, "+"+b[op.B+i])
			}
			end = op.A
		}
	}
	for i := end; i < min(end+ContextLines, len(a)); i++ {
		h.Lines = append(h.Lines, " "+a[i])
	}
	return h
}

// Reverse returns the patch that undoes p: from p.To back to p.From.
func (p Patch) Reverse() Patch {
	r := Patch{From: p.To, To: p.From}
	delta := 0
	for _, h := range p.Hunks {
		rh := Hunk{Line: h.Line + delta}
		for _, l := range h.Lines {
			switch OpKind(l[0]) {
			case OpDelete:
				rh.Lines = append(rh.Lines, string(OpInsert)+l[1:])
			case OpInsert:
				rh.Lines = append(rh.Lines, string(OpDelete)+l[1:])
			default:
				rh.Lines = append(rh.Lines, l)
			}
		}
		delta += len(h.New()) - len(h.Old())
		r.Hunks = append(r.Hunks, rh)
	}
	return r
}

// ErrMismatch is returned when a patch is applied to a text other than the
// one it was made from.
var ErrMismatch = errors.New("noteedit: the file is not the version the change was made for")

// Apply applies p to text, which must be exactly the From version.
func (p Patch) Apply(text []byte) ([]byte, error) {
	if Hash(text) != p.From {
		return nil, ErrMismatch
	}
	lines := SplitLines(string(text))
	var out []string
	cursor := 0
	for _, h := range p.Hunks {
		old := h.Old()
		if h.Line < cursor || h.Line+len(old) > len(lines) || !equalLines(lines[h.Line:h.Line+len(old)], old) {
			return nil, fmt.Errorf("%w: hunk at line %d does not match", ErrMismatch, h.Line+1)
		}
		out = append(out, lines[cursor:h.Line]...)
		out = append(out, h.New()...)
		cursor = h.Line + len(old)
	}
	out = append(out, lines[cursor:]...)
	res := []byte(JoinLines(out))
	if Hash(res) != p.To {
		return nil, fmt.Errorf("%w: result does not match", ErrMismatch)
	}
	return res, nil
}

// MergePatch merges p into current, a text that may have changed since
// p.From: a three-way merge where base is From, the user's version is
// current and the app's version is To.
//
// The patch carries only the changed lines and their context, not all of
// From, so the merge runs hunk by hunk: each hunk's From lines are found in
// current, by their content near where they were, and Merge3 merges that
// window (base = the hunk's From lines, user = what current has there, app
// = the hunk's To lines). Everything outside the windows is lines p does
// not change, so current's version of them is kept, exactly as a full
// diff3 would. When current is From itself, the result is To.
func MergePatch(p Patch, current []byte) Merge {
	lines := SplitLines(string(current))
	var m Merge
	addClean := func(ls []string) {
		if len(ls) == 0 {
			return
		}
		if n := len(m.Chunks); n > 0 && m.Chunks[n-1].Conflict == nil {
			m.Chunks[n-1].Lines = append(m.Chunks[n-1].Lines, ls...)
			return
		}
		m.Chunks = append(m.Chunks, Chunk{Lines: append([]string(nil), ls...)})
	}
	cursor, shift := 0, 0
	for _, h := range p.Hunks {
		base, app := h.Old(), h.New()
		s, e := locate(lines, cursor, h.Line+shift, h)
		addClean(lines[cursor:s])
		for _, c := range Merge3(base, lines[s:e], app).Chunks {
			if c.Conflict != nil {
				m.Chunks = append(m.Chunks, c)
				continue
			}
			addClean(c.Lines)
		}
		cursor, shift = e, s-h.Line
	}
	addClean(lines[cursor:])
	return m
}

// locate finds the window of lines, at or after cursor, that holds hunk h
// in current: [s, e). It tries the hunk's whole From side first, nearest
// to where it is expected; then its leading and trailing context as
// separate anchors, so a change inside the window is still placed; and
// failing both, the expected place itself.
func locate(lines []string, cursor, expected int, h Hunk) (s, e int) {
	base := h.Old()
	if at, ok := find(lines, base, cursor, expected); ok {
		return at, at + len(base)
	}
	lead, trail := contextRuns(h)
	s = -1
	switch {
	case len(lead) > 0:
		if at, ok := find(lines, lead, cursor, expected); ok {
			s = at
		}
	case h.Line == 0:
		s = cursor // the hunk starts the file
	}
	from := cursor
	if s >= 0 {
		from = s + len(lead)
	}
	e = -1
	switch {
	case len(trail) > 0:
		if at, ok := find(lines, trail, from, expected+len(base)-len(trail)); ok {
			e = at + len(trail)
		}
	case isTail(h):
		e = len(lines) // the hunk ends the file
	}
	switch {
	case s >= 0 && e >= s:
		return s, e
	case s >= 0:
		return s, min(s+len(base), len(lines))
	case e >= cursor:
		return max(e-len(base), cursor), e
	}
	s = min(max(expected, cursor), len(lines))
	return s, min(s+len(base), len(lines))
}

// isTail reports whether h reaches the end of its From text: it has no
// trailing context because there was nothing after it.
func isTail(h Hunk) bool {
	return len(h.Lines) > 0 && OpKind(h.Lines[len(h.Lines)-1][0]) != OpEqual
}

// contextRuns returns the hunk's leading and trailing context lines.
func contextRuns(h Hunk) (lead, trail []string) {
	i := 0
	for i < len(h.Lines) && OpKind(h.Lines[i][0]) == OpEqual {
		lead = append(lead, h.Lines[i][1:])
		i++
	}
	if i == len(h.Lines) {
		return lead, nil
	}
	j := len(h.Lines)
	for j > i && OpKind(h.Lines[j-1][0]) == OpEqual {
		j--
	}
	for _, l := range h.Lines[j:] {
		trail = append(trail, l[1:])
	}
	return lead, trail
}

// find returns the start of the occurrence of want in lines, at or after
// from, that is nearest to expected.
func find(lines, want []string, from, expected int) (int, bool) {
	best, found := 0, false
	for at := from; at+len(want) <= len(lines); at++ {
		if !equalLines(lines[at:at+len(want)], want) {
			continue
		}
		if !found || abs(at-expected) < abs(best-expected) {
			best, found = at, true
		}
	}
	return best, found
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}
