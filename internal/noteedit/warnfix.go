package noteedit

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/us0p/alexandria-app/internal/library"
)

// The Note Edit kinds that fix a contract Warning. A missing id reuses
// KindAddID.
const (
	// KindFixDuplicateID gives a Note a fresh id because another Note
	// keeps the one it had.
	KindFixDuplicateID Kind = "fix-duplicate-id"
	// KindAddTitle adds the "# " heading a Note lacks.
	KindAddTitle Kind = "add-title"
	// KindAddTopics adds the tags a Note lacks.
	KindAddTopics Kind = "add-topics"
	// KindFixType replaces an unknown type with a valid one, or removes it.
	KindFixType Kind = "fix-type"
	// KindFixFrontmatter repairs frontmatter that is not valid YAML.
	KindFixFrontmatter Kind = "fix-frontmatter"
)

// Errors of the Warning fixes.
var (
	// ErrNoFix: nothing can be proposed for this Note.
	ErrNoFix = errors.New("noteedit: no fix to propose")
	// ErrCannotRepair: the frontmatter cannot be repaired safely.
	ErrCannotRepair = errors.New("noteedit: the frontmatter cannot be repaired safely")
	// ErrUnsafe: the change would alter more of the Note than intended.
	ErrUnsafe = errors.New("noteedit: the fix would change more than intended")
	// ErrWarningGone: the Note no longer has the Warning the fix is for.
	ErrWarningGone = errors.New("noteedit: the note no longer has this warning")
)

// shape is what a Note's parse says about it, to check that a fix changed
// only what it meant to.
type shape struct {
	ID, Title, Status, Created, Body string
	Type                             library.NoteType
	Topics                           []string
}

func shapeOf(n library.Note) shape {
	return shape{ID: n.ID, Title: n.Title, Status: n.Status, Created: n.Created, Body: n.Body, Type: n.Type, Topics: n.Topics}
}

func (a shape) equal(b shape) bool {
	return a.ID == b.ID && a.Title == b.Title && a.Status == b.Status && a.Created == b.Created &&
		a.Body == b.Body && a.Type == b.Type && slices.Equal(a.Topics, b.Topics)
}

// verify parses src and out and checks that out differs from src only as
// want says, and that out has no invalid frontmatter.
func verify(notePath string, src, out []byte, want func(*shape)) error {
	before := library.ParseNote(notePath, src, library.FileMeta{})
	after := library.ParseNote(notePath, out, library.FileMeta{})
	w := shapeOf(before)
	want(&w)
	if !shapeOf(after).equal(w) || hasWarning(after, library.WarnInvalidFrontmatter) {
		return fmt.Errorf("%w: %s", ErrUnsafe, notePath)
	}
	return nil
}

// ---- frontmatter key editing ----

// keySpan finds the lines of the top-level key in the frontmatter whose
// closing line is ls[end]: [from, to).
func keySpan(ls []string, end int, key string) (from, to int, ok bool) {
	re := regexp.MustCompile(`^` + regexp.QuoteMeta(key) + `[ \t]*:`)
	for i := 1; i < end; i++ {
		if !re.MatchString(ls[i]) {
			continue
		}
		to = i + 1
		for to < end {
			t := trimEOL(ls[to])
			if t != "" && (t[0] == ' ' || t[0] == '\t' || t == "-" || strings.HasPrefix(t, "- ")) {
				to++
				continue
			}
			break
		}
		return i, to, true
	}
	return 0, 0, false
}

// setKey returns src with the frontmatter key set to the given lines (each
// without terminator): replaced where it is, or added before the closing
// "---", or in a new frontmatter when the Note has none. nil lines remove
// the key. Every other byte is kept.
func setKey(src []byte, key string, value []string) ([]byte, bool) {
	s := string(src)
	head := ""
	if strings.HasPrefix(s, bom) {
		head, s = bom, s[len(bom):]
	}
	eol := lineEnding(s)
	ls := SplitLines(s)
	add := make([]string, len(value))
	for i, v := range value {
		add[i] = v + eol
	}
	end, hasFM := frontmatterEnd(ls)
	if !hasFM {
		if value == nil {
			return nil, false
		}
		out := slices.Concat([]string{"---" + eol}, add, []string{"---" + eol}, ls)
		return []byte(head + JoinLines(out)), true
	}
	from, to, found := keySpan(ls, end, key)
	var out []string
	switch {
	case found:
		out = slices.Concat(ls[:from], add, ls[to:])
	case value == nil:
		return nil, false
	default:
		out = slices.Concat(ls[:end], add, ls[end:])
	}
	return []byte(head + JoinLines(out)), true
}

var needsQuote = regexp.MustCompile("[,\\[\\]{}:#&*!|>'\"%@`]|^[-?\\s]|\\s$")

func yamlScalar(s string) string {
	if s == "" || needsQuote.MatchString(s) {
		return strconv.Quote(s)
	}
	return s
}

// ---- no LLM ----

// DuplicateIDKeeper picks which of the Notes sharing an id keeps it: the
// one with the oldest "created" date (a valid YYYY-MM-DD; a missing or
// invalid date counts as newest), then the one whose path sorts first.
// Both facts come from the files, so every device picks the same Note.
func DuplicateIDKeeper(group []library.Note) (library.Note, bool) {
	if len(group) == 0 {
		return library.Note{}, false
	}
	date := func(n library.Note) string {
		if d, err := time.Parse("2006-01-02", strings.TrimSpace(n.Created)); err == nil {
			return d.Format("2006-01-02")
		}
		return "9999-99-99"
	}
	sorted := slices.Clone(group)
	slices.SortFunc(sorted, func(a, b library.Note) int {
		if c := strings.Compare(date(a), date(b)); c != 0 {
			return c
		}
		return strings.Compare(a.Path, b.Path)
	})
	return sorted[0], true
}

// ProposeFixDuplicateID builds the Note Edit giving the Note at notePath the
// id newID in place of the one it shares with other Notes.
func ProposeFixDuplicateID(notePath string, src []byte, newID, reason string, at time.Time) (Edit, error) {
	before := library.ParseNote(notePath, src, library.FileMeta{})
	if hasWarning(before, library.WarnInvalidFrontmatter) {
		return Edit{}, ErrInvalidFrontmatter
	}
	if before.ID == "" {
		return Edit{}, ErrWarningGone
	}
	out, ok := setKey(src, "id", []string{"id: " + yamlScalar(newID)})
	if !ok {
		return Edit{}, ErrUnsafe
	}
	if err := verify(notePath, src, out, func(s *shape) { s.ID = newID }); err != nil {
		return Edit{}, err
	}
	return NewEdit(KindFixDuplicateID, notePath, reason, src, out, at), nil
}

var lowerHeading = regexp.MustCompile(`^( {0,3})#{2,6}([ \t].*)$`)

var atxHeading = regexp.MustCompile(`^ {0,3}#{1,6}[ \t]+(.*?)[ \t]*(?:[ \t]#+)?[ \t]*$`)

// TitleFor returns the title to give a Note that has none: the text of its
// first heading of any level, else its file name humanized. fromHeading
// says which.
func TitleFor(notePath, body string) (title string, fromHeading bool) {
	fence := ""
	for _, l := range strings.Split(body, "\n") {
		l = strings.TrimRight(l, "\r")
		t := strings.TrimLeft(l, " ")
		if fence != "" {
			if strings.HasPrefix(t, fence) {
				fence = ""
			}
			continue
		}
		if strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~") {
			fence = t[:3]
			continue
		}
		if m := atxHeading.FindStringSubmatch(l); m != nil && strings.TrimSpace(m[1]) != "" {
			return strings.TrimSpace(m[1]), true
		}
	}
	return HumanizeName(notePath), false
}

// HumanizeName turns a file name into a title: no folder or extension,
// "_" and "-" as spaces, the first letter capitalised ("go_maps.md" is
// "Go maps").
func HumanizeName(notePath string) string {
	base := strings.TrimSuffix(path.Base(notePath), path.Ext(notePath))
	base = strings.Join(strings.Fields(strings.NewReplacer("_", " ", "-", " ").Replace(base)), " ")
	if base == "" {
		return "Nota"
	}
	r, size := utf8.DecodeRuneInString(base)
	return string(unicode.ToUpper(r)) + base[size:]
}

// ProposeAddTitle builds the Note Edit that gives the Note a title: the
// heading that opens the body is promoted to "# " in place when it is of
// level 2 or lower, otherwise a "# " heading is inserted at the top of the
// body. The reason is built by the caller from fromHeading.
func ProposeAddTitle(notePath string, src []byte, reason func(title string, fromHeading bool) string, at time.Time) (Edit, error) {
	before := library.ParseNote(notePath, src, library.FileMeta{})
	if before.Title != "" {
		return Edit{}, ErrWarningGone
	}
	title, fromHeading := TitleFor(notePath, before.Body)
	s := string(src)
	head := ""
	if strings.HasPrefix(s, bom) {
		head, s = bom, s[len(bom):]
	}
	eol := lineEnding(s)
	ls := SplitLines(s)
	at0 := 0
	if end, ok := frontmatterEnd(ls); ok {
		at0 = end + 1
		if eolOf(ls[end]) == "" {
			ls[end] += eol
		}
	}
	if at0 > 0 && at0 >= len(ls) && len(ls) > 0 && eolOf(ls[len(ls)-1]) == "" {
		ls[len(ls)-1] += eol
	}
	// A heading of level 2 or lower that opens the body becomes the title in
	// place, instead of a second heading above it.
	first := at0
	for first < len(ls) && strings.TrimSpace(ls[first]) == "" {
		first++
	}
	if first < len(ls) {
		line := trimEOL(ls[first])
		m, t := lowerHeading.FindStringSubmatch(line), atxHeading.FindStringSubmatch(line)
		if m != nil && t != nil && strings.TrimSpace(t[1]) != "" {
			ls[first] = m[1] + "#" + m[2] + eolOf(ls[first])
			promoted := strings.TrimSpace(t[1])
			out := []byte(head + JoinLines(ls))
			wantBody := JoinLines(ls[at0:])
			if err := verify(notePath, src, out, func(s *shape) { s.Title, s.Body = promoted, wantBody }); err != nil {
				return Edit{}, err
			}
			return NewEdit(KindAddTitle, notePath, reason(promoted, true), src, out, at), nil
		}
	}
	out := []byte(head + JoinLines(slices.Concat(ls[:at0], []string{"# " + title + eol, eol}, ls[at0:])))
	wantBody := "# " + title + eol + eol + before.Body
	if err := verify(notePath, src, out, func(s *shape) { s.Title, s.Body = title, wantBody }); err != nil {
		return Edit{}, err
	}
	return NewEdit(KindAddTitle, notePath, reason(title, fromHeading), src, out, at), nil
}
