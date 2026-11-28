package noteedit

import (
	"bytes"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/us0p/alexandria-app/internal/library"
)

const bom = "\xef\xbb\xbf"

// NewID returns an id for the Note at notePath in the format the Library
// already uses, YYYYMMDD-slug: the date the Note says it was created (or
// today), then its file name. When taken already has it, a -2, -3… suffix
// keeps it unique.
func NewID(notePath, created string, today time.Time, taken map[string]bool) string {
	date := today.Format("20060102")
	if d, err := time.Parse("2006-01-02", strings.TrimSpace(created)); err == nil {
		date = d.Format("20060102")
	}
	id := date + "-" + slug(strings.TrimSuffix(path.Base(notePath), path.Ext(notePath)))
	if !taken[id] {
		return id
	}
	for n := 2; ; n++ {
		if c := id + "-" + strconv.Itoa(n); !taken[c] {
			return c
		}
	}
}

// slug lowercases name and keeps letters, digits, '-' and '_', turning
// every other run of characters into one '_'.
func slug(name string) string {
	var b strings.Builder
	sep := false
	for _, r := range strings.ToLower(name) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_' {
			if sep && b.Len() > 0 {
				b.WriteByte('_')
			}
			sep = false
			b.WriteRune(r)
			continue
		}
		sep = true
	}
	if b.Len() == 0 {
		return "note"
	}
	return b.String()
}

// ErrHasID is returned when asked to add an id to a Note that has one.
var ErrHasID = errors.New("noteedit: the note already has an id")

// ErrInvalidFrontmatter is returned when a Note's frontmatter is not valid
// YAML, so it cannot be edited safely.
var ErrInvalidFrontmatter = errors.New("noteedit: the frontmatter is not valid YAML")

var idKey = regexp.MustCompile(`^id[ \t]*:`)

// AddID returns src with id in its frontmatter, every other byte kept: a
// UTF-8 BOM, the line endings (CRLF stays CRLF) and the rest of the
// frontmatter. The id goes on the first line of an existing frontmatter,
// or replaces an empty "id:" line; a Note without frontmatter gets one
// holding only the id.
func AddID(src []byte, id string) ([]byte, error) {
	s := string(src)
	head := ""
	if strings.HasPrefix(s, bom) {
		head, s = bom, s[len(bom):]
	}
	eol := lineEnding(s)
	ls := SplitLines(s)
	line := "id: " + id + eol

	var out []string
	if end, ok := frontmatterEnd(ls); ok {
		replaced := false
		for i := 1; i < end; i++ {
			if !idKey.MatchString(ls[i]) {
				continue
			}
			value := strings.TrimSpace(trimEOL(ls[i][strings.IndexByte(ls[i], ':')+1:]))
			if value != "" && value != `""` && value != "''" && value != "~" && value != "null" {
				return nil, ErrHasID
			}
			out = slices.Concat(ls[:i], []string{"id: " + id + eolOf(ls[i])}, ls[i+1:])
			replaced = true
			break
		}
		if !replaced {
			opening := ls[0]
			if eolOf(opening) == "" {
				opening += eol
			}
			out = slices.Concat([]string{opening, line}, ls[1:])
		}
	} else {
		out = slices.Concat([]string{"---" + eol, line, "---" + eol}, ls)
	}
	return []byte(head + JoinLines(out)), nil
}

// frontmatterEnd returns the index of the line closing a leading "---"
// block, with the same rules the Scan uses.
func frontmatterEnd(ls []string) (int, bool) {
	if len(ls) < 2 || strings.TrimRight(trimEOL(ls[0]), " \t") != "---" || eolOf(ls[0]) == "" {
		return 0, false
	}
	for i := 1; i < len(ls); i++ {
		if t := strings.TrimRight(trimEOL(ls[i]), " \t\r"); t == "---" || t == "..." {
			return i, true
		}
	}
	return 0, false
}

// ProposeAddID builds the Note Edit adding id to the Note at notePath, whose
// file holds src. It checks the result before proposing it: the Note must
// parse with that id and nothing else about it may change.
func ProposeAddID(notePath string, src []byte, id string, at time.Time) (Edit, error) {
	before := library.ParseNote(notePath, src, library.FileMeta{})
	if hasWarning(before, library.WarnInvalidFrontmatter) {
		return Edit{}, ErrInvalidFrontmatter
	}
	if before.ID != "" {
		return Edit{}, ErrHasID
	}
	out, err := AddID(src, id)
	if err != nil {
		return Edit{}, err
	}
	after := library.ParseNote(notePath, out, library.FileMeta{})
	if after.ID != id || after.Title != before.Title || after.Type != before.Type ||
		!slices.Equal(after.Topics, before.Topics) || !bytes.HasSuffix(src, []byte(after.Body)) ||
		hasWarning(after, library.WarnInvalidFrontmatter) {
		return Edit{}, fmt.Errorf("noteedit: adding the id to %s would change the note", notePath)
	}
	return NewEdit(KindAddID, notePath, "Adiciona o id "+id+" ao frontmatter.", src, out, at), nil
}

func hasWarning(n library.Note, code library.WarningCode) bool {
	for _, w := range n.Warnings {
		if w.Code == code {
			return true
		}
	}
	return false
}
