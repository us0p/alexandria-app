package noteedit

import (
	"errors"
	"fmt"
	"strings"
)

// Merge is the result of a three-way merge: the merged text as a sequence
// of chunks, some of them clean, the others Edit Conflicts the user has to
// resolve.
type Merge struct {
	Chunks []Chunk
}

// Chunk is a run of merged lines, or a conflict when Conflict is set.
type Chunk struct {
	Lines    []string
	Conflict *Conflict
}

// Conflict is a place where the user and the app changed the same lines
// (or touching ones) differently since Base.
type Conflict struct {
	// Base is what both started from.
	Base []string
	// User is the user's version: what the file has now.
	User []string
	// App is the version the app wants to write.
	App []string
}

// Clean reports whether the merge has no conflict.
func (m Merge) Clean() bool { return m.Conflicts() == 0 }

// Conflicts counts the conflicting chunks.
func (m Merge) Conflicts() int {
	n := 0
	for _, c := range m.Chunks {
		if c.Conflict != nil {
			n++
		}
	}
	return n
}

// ErrUnresolved is returned when a merge with conflicts is turned into text
// without a resolution for each of them.
var ErrUnresolved = errors.New("noteedit: unresolved conflict")

// Text returns the merged text of a clean merge.
func (m Merge) Text() (string, error) {
	if !m.Clean() {
		return "", ErrUnresolved
	}
	return m.Resolve(nil)
}

// Take says how one conflict is resolved.
type Take string

// The three ways of resolving a conflict, matching the buttons of the
// conflict editor.
const (
	// TakeUser keeps the user's version ("manter a minha").
	TakeUser Take = "user"
	// TakeApp uses the app's version ("usar a do app").
	TakeApp Take = "app"
	// TakeManual uses text the user typed ("editar manualmente").
	TakeManual Take = "manual"
)

// Resolution resolves one conflict. Text is used with TakeManual.
type Resolution struct {
	Take Take
	Text string
}

// Resolve returns the merged text with the conflicts resolved in order, one
// Resolution each. Manual text may come from a browser form, which sends
// "\r\n" line breaks: it is rewritten with the line ending of the
// conflict's lines and ends with one when they did.
func (m Merge) Resolve(res []Resolution) (string, error) {
	if len(res) != m.Conflicts() {
		return "", fmt.Errorf("%w: %d conflicts, %d resolutions", ErrUnresolved, m.Conflicts(), len(res))
	}
	eol := m.lineEnding()
	var b strings.Builder
	i := 0
	for _, c := range m.Chunks {
		if c.Conflict == nil {
			b.WriteString(JoinLines(c.Lines))
			continue
		}
		r := res[i]
		i++
		switch r.Take {
		case TakeUser:
			b.WriteString(JoinLines(c.Conflict.User))
		case TakeApp:
			b.WriteString(JoinLines(c.Conflict.App))
		case TakeManual:
			b.WriteString(manualText(r.Text, c.Conflict, eol))
		default:
			return "", fmt.Errorf("%w: conflict %d has no choice", ErrUnresolved, i)
		}
	}
	return b.String(), nil
}

// lineEnding is the line terminator the merged texts use.
func (m Merge) lineEnding() string {
	for _, c := range m.Chunks {
		sides := [][]string{c.Lines}
		if c.Conflict != nil {
			sides = [][]string{c.Conflict.User, c.Conflict.App, c.Conflict.Base}
		}
		for _, side := range sides {
			for _, l := range side {
				if e := eolOf(l); e != "" {
					return e
				}
			}
		}
	}
	return "\n"
}

// manualText normalizes text typed for conflict c: its line breaks become
// eol, and it ends with one when c's last line did.
func manualText(text string, c *Conflict, eol string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	last := ""
	for _, side := range [][]string{c.User, c.App, c.Base} {
		if len(side) > 0 {
			last = side[len(side)-1]
			break
		}
	}
	text = strings.TrimRight(text, "\n")
	if text == "" {
		return ""
	}
	if eol != "\n" {
		text = strings.ReplaceAll(text, "\n", eol)
	}
	if eolOf(last) != "" || last == "" {
		text += eol
	}
	return text
}

// Merge3 merges two versions of a text that both started from base: the
// user's (the file as it is now) and the app's. Lines only one side
// changed take that side's version; lines both changed the same way are
// taken once; lines both changed differently, or changes that touch each
// other, are a Conflict. It is the classic diff3 algorithm: the stretches
// where all three agree, from two Myers diffs against base, split the texts
// into stable and unstable regions.
func Merge3(base, user, app []string) Merge {
	var m Merge
	add := func(lines []string) {
		if len(lines) == 0 {
			return
		}
		if n := len(m.Chunks); n > 0 && m.Chunks[n-1].Conflict == nil {
			m.Chunks[n-1].Lines = append(m.Chunks[n-1].Lines, lines...)
			return
		}
		m.Chunks = append(m.Chunks, Chunk{Lines: append([]string(nil), lines...)})
	}

	iz, iu, ia := 0, 0, 0
	for _, s := range syncRegions(base, user, app) {
		baseR, userR, appR := base[iz:s.base], user[iu:s.user], app[ia:s.app]
		if len(userR) > 0 || len(appR) > 0 || len(baseR) > 0 {
			switch {
			case equalLines(userR, appR):
				add(userR)
			case equalLines(userR, baseR):
				add(appR)
			case equalLines(appR, baseR):
				add(userR)
			default:
				m.Chunks = append(m.Chunks, Chunk{Conflict: &Conflict{
					Base: append([]string(nil), baseR...),
					User: append([]string(nil), userR...),
					App:  append([]string(nil), appR...),
				}})
			}
		}
		add(base[s.base : s.base+s.n])
		iz, iu, ia = s.base+s.n, s.user+s.n, s.app+s.n
	}
	return m
}

// syncRegion is a run of n lines all three texts share, starting at base,
// user and app in each.
type syncRegion struct{ base, user, app, n int }

// syncRegions intersects the matching blocks of base↔user and base↔app,
// ending with an empty sentinel at the end of all three.
func syncRegions(base, user, app []string) []syncRegion {
	mu, ma := matchingBlocks(base, user), matchingBlocks(base, app)
	var out []syncRegion
	iu, ia := 0, 0
	for iu < len(mu) && ia < len(ma) {
		u, a := mu[iu], ma[ia]
		lo := max(u.a, a.a)
		hi := min(u.a+u.n, a.a+a.n)
		if hi > lo {
			out = append(out, syncRegion{base: lo, user: u.b + lo - u.a, app: a.b + lo - a.a, n: hi - lo})
		}
		if u.a+u.n < a.a+a.n {
			iu++
		} else {
			ia++
		}
	}
	return append(out, syncRegion{base: len(base), user: len(user), app: len(app)})
}
