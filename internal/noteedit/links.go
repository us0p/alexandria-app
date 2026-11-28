package noteedit

import (
	"fmt"
	"net/url"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/us0p/alexandria-app/internal/library"
)

// Renames is what a Scan found renamed, for rewriting the Links that broke.
type Renames struct {
	// Old and New are the Library before and after the Scan.
	Old, New *library.Library
	// Moved maps each renamed Note's old path to its new one.
	Moved map[string]string
}

// NewRenames builds Renames from the Snapshots before and after a Scan.
func NewRenames(before, after library.Snapshot, renamed []library.Rename) Renames {
	r := Renames{Old: library.New(before), New: library.New(after), Moved: map[string]string{}}
	for _, m := range renamed {
		r.Moved[m.From] = m.To
	}
	return r
}

// OldPath returns where the Note now at p was before the Scan.
func (r Renames) OldPath(p string) string {
	for from, to := range r.Moved {
		if to == p {
			return from
		}
	}
	return p
}

// Rewrite is one Link pointed at a Note's new path.
type Rewrite struct {
	// From is the Note the Link pointed to; To is where that Note is now.
	From, To string
	// Before and After are the Link target as written and as rewritten.
	Before, After string
}

// linkRef is where a Link's target is written in a file.
type linkRef struct {
	kind       library.LinkKind
	start, end int  // byte offsets of the target in the file
	angle      bool // a Markdown target written as <dest>
}

// RewriteLinks points the Links of the Note at notePath (at oldPath before
// the Scan) back at the Notes they meant, after r's renames: a Link that
// landed on a Note before the Scan and no longer lands on it (because that
// Note or this one moved) is rewritten. Markdown links keep their anchor,
// style (relative, "/"-rooted, bare name) and URL-encoding; wikilinks are
// rewritten only when the target's file name changed, since Obsidian finds
// them by name. Links in code are left alone, and so is every other byte.
func RewriteLinks(src []byte, notePath, oldPath string, r Renames) ([]byte, []Rewrite) {
	s := string(src)
	var b strings.Builder
	var rewrites []Rewrite
	last := 0
	for _, ref := range scanLinks(s) {
		raw := s[ref.start:ref.end]
		var newRaw string
		var rw Rewrite
		var ok bool
		if ref.kind == library.LinkWiki {
			newRaw, rw, ok = r.rewriteWiki(raw, notePath, oldPath)
		} else {
			newRaw, rw, ok = r.rewriteMarkdown(raw, ref.angle, notePath, oldPath)
		}
		if !ok || newRaw == raw {
			continue
		}
		b.WriteString(s[last:ref.start])
		b.WriteString(newRaw)
		last = ref.end
		rw.Before, rw.After = raw, newRaw
		rewrites = append(rewrites, rw)
	}
	if len(rewrites) == 0 {
		return src, nil
	}
	b.WriteString(s[last:])
	return []byte(b.String()), rewrites
}

// target resolves a Link before and after the Scan. ok is true when it
// landed on a Note before and that Note (maybe moved) is not where it lands
// now.
func (r Renames) target(kind library.LinkKind, dest, notePath, oldPath string) (was, want string, ok bool) {
	link := library.Link{Kind: kind, Dest: dest}
	before := r.Old.Resolve(oldPath, link)
	if !before.Exists {
		return "", "", false
	}
	want = before.Target
	if to, moved := r.Moved[want]; moved {
		want = to
	}
	if _, exists := r.New.Note(want); !exists {
		return "", "", false
	}
	if now := r.New.Resolve(notePath, link); now.Exists && now.Target == want {
		return "", "", false
	}
	return before.Target, want, true
}

func (r Renames) rewriteMarkdown(raw string, angle bool, notePath, oldPath string) (string, Rewrite, bool) {
	dest, isNote := library.NoteDestination(library.LinkMarkdown, raw)
	if !isNote {
		return "", Rewrite{}, false
	}
	was, want, ok := r.target(library.LinkMarkdown, dest, notePath, oldPath)
	if !ok {
		return "", Rewrite{}, false
	}
	rawPath, suffix := raw, ""
	if i := strings.IndexAny(raw, "#?"); i >= 0 {
		rawPath, suffix = raw[:i], raw[i:]
	}
	var p string
	switch {
	case strings.HasPrefix(rawPath, "/"):
		p = "/" + want
	case !strings.Contains(dest, "/") && path.Join(path.Dir(oldPath), dest) != was:
		// A bare name found by the Library-wide fallback: keep it bare if
		// the new name is found the same way.
		p = path.Base(want)
		if res := r.New.Resolve(notePath, library.Link{Kind: library.LinkMarkdown, Dest: p}); res.Target != want {
			p = relPath(path.Dir(notePath), want)
		}
	default:
		p = relPath(path.Dir(notePath), want)
		if strings.HasPrefix(rawPath, "./") && !strings.HasPrefix(p, "../") {
			p = "./" + p
		}
	}
	return encodeDest(p, strings.Contains(rawPath, "%"), angle) + suffix, Rewrite{From: was, To: want}, true
}

func (r Renames) rewriteWiki(raw, notePath, oldPath string) (string, Rewrite, bool) {
	target := raw
	anchor := ""
	if i := strings.IndexByte(raw, '#'); i >= 0 {
		target, anchor = raw[:i], raw[i:]
	}
	dest, isNote := library.NoteDestination(library.LinkWiki, target)
	if !isNote {
		return "", Rewrite{}, false
	}
	was, want, ok := r.target(library.LinkWiki, dest, notePath, oldPath)
	if !ok || path.Base(was) == path.Base(want) {
		return "", Rewrite{}, false
	}
	nt := path.Base(want)
	if strings.Contains(target, "/") {
		nt = want
	}
	if !strings.EqualFold(path.Ext(target), ".md") {
		nt = strings.TrimSuffix(nt, path.Ext(nt))
	}
	return nt + anchor, Rewrite{From: was, To: want}, true
}

// relPath is the relative slash path from folder dir to target.
func relPath(dir, target string) string {
	split := func(p string) []string {
		if p == "." || p == "" {
			return nil
		}
		return strings.Split(p, "/")
	}
	from, to := split(dir), split(target)
	common := 0
	for common < len(from) && common < len(to)-1 && from[common] == to[common] {
		common++
	}
	parts := slices.Repeat([]string{".."}, len(from)-common)
	return path.Join(append(parts, to[common:]...)...)
}

// encodeDest writes a path as a Markdown link destination: every segment
// URL-encoded when the original was, otherwise only what a bare
// destination cannot hold.
func encodeDest(p string, encoded, angle bool) string {
	if encoded {
		parts := strings.Split(p, "/")
		for i, s := range parts {
			parts[i] = url.PathEscape(s)
		}
		return strings.Join(parts, "/")
	}
	if angle {
		return p
	}
	return strings.NewReplacer(" ", "%20", "<", "%3C", ">", "%3E").Replace(p)
}

// scanLinks finds the targets of the Markdown links and wikilinks of a
// Note, skipping its frontmatter, fenced code blocks and code spans.
func scanLinks(s string) []linkRef {
	var refs []linkRef
	off := 0
	ls := SplitLines(strings.TrimPrefix(s, bom))
	if strings.HasPrefix(s, bom) {
		off = len(bom)
	}
	start := 0
	if end, ok := frontmatterEnd(ls); ok {
		for _, l := range ls[:end+1] {
			off += len(l)
		}
		start = end + 1
	}
	fence := ""
	for _, l := range ls[start:] {
		f := fenceOf(l)
		switch {
		case fence == "" && f != "":
			fence = f
		case fence != "":
			rest := strings.TrimSpace(strings.TrimLeft(l, " ")[len(f):])
			if f != "" && f[0] == fence[0] && len(f) >= len(fence) && rest == "" {
				fence = ""
			}
		default:
			for _, ref := range lineLinks(l) {
				ref.start += off
				ref.end += off
				refs = append(refs, ref)
			}
		}
		off += len(l)
	}
	return refs
}

// fenceOf returns the fence a line opens or closes (``` or ~~~, three or
// more, after at most three spaces), or "".
func fenceOf(l string) string {
	t := strings.TrimLeft(l, " ")
	if len(l)-len(t) > 3 {
		return ""
	}
	for _, c := range []string{"`", "~"} {
		n := len(t) - len(strings.TrimLeft(t, c))
		if n >= 3 {
			return strings.Repeat(c, n)
		}
	}
	return ""
}

// lineLinks finds the link targets in one line outside code spans.
func lineLinks(l string) []linkRef {
	code := codeSpans(l)
	inCode := func(i int) bool {
		for _, c := range code {
			if i >= c[0] && i < c[1] {
				return true
			}
		}
		return false
	}
	var refs []linkRef
	for i := 0; i < len(l); i++ {
		if inCode(i) {
			continue
		}
		switch {
		case strings.HasPrefix(l[i:], "[["):
			end := strings.Index(l[i+2:], "]]")
			if end <= 0 {
				continue
			}
			inner := l[i+2 : i+2+end]
			if strings.ContainsAny(inner, "[]\n") {
				continue
			}
			t := inner
			if j := strings.IndexByte(t, '|'); j >= 0 {
				t = t[:j]
			}
			lead := len(t) - len(strings.TrimLeft(t, " \t"))
			t = strings.TrimSpace(t)
			if t != "" {
				s := i + 2 + lead
				refs = append(refs, linkRef{kind: library.LinkWiki, start: s, end: s + len(t)})
			}
			i += 2 + end + 1
		case strings.HasPrefix(l[i:], "]("):
			if ref, ok := markdownTarget(l, i+2); ok {
				refs = append(refs, ref)
				i = ref.end
			}
		}
	}
	return refs
}

// markdownTarget reads a link destination starting at i, just after "](".
func markdownTarget(l string, i int) (linkRef, bool) {
	for i < len(l) && (l[i] == ' ' || l[i] == '\t') {
		i++
	}
	if i < len(l) && l[i] == '<' {
		end := strings.IndexAny(l[i+1:], ">\n")
		if end < 0 || l[i+1+end] != '>' {
			return linkRef{}, false
		}
		return linkRef{kind: library.LinkMarkdown, start: i + 1, end: i + 1 + end, angle: true}, true
	}
	depth, j := 0, i
	for ; j < len(l); j++ {
		c := l[j]
		if c == '\\' && j+1 < len(l) {
			j++
			continue
		}
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' {
			break
		}
		if c == '(' {
			depth++
		}
		if c == ')' {
			if depth == 0 {
				break
			}
			depth--
		}
	}
	if j == i {
		return linkRef{}, false
	}
	return linkRef{kind: library.LinkMarkdown, start: i, end: j}, true
}

// codeSpans returns the [start, end) byte ranges of the code spans of a
// line: a run of backticks up to the next run of the same length.
func codeSpans(l string) [][2]int {
	var spans [][2]int
	for i := 0; i < len(l); {
		if l[i] != '`' {
			i++
			continue
		}
		n := 0
		for i+n < len(l) && l[i+n] == '`' {
			n++
		}
		closeAt := -1
		for j := i + n; j < len(l); {
			if l[j] != '`' {
				j++
				continue
			}
			m := 0
			for j+m < len(l) && l[j+m] == '`' {
				m++
			}
			if m == n {
				closeAt = j + m
				break
			}
			j += m
		}
		if closeAt < 0 {
			i += n
			continue
		}
		spans = append(spans, [2]int{i, closeAt})
		i = closeAt
	}
	return spans
}

// ProposeLinkUpdates builds the Note Edit rewriting the Links of the Note
// at notePath (whose file holds src) after r's renames. ok is false when no
// Link needs it. It checks that the Note keeps the same number of Links.
func ProposeLinkUpdates(notePath string, src []byte, r Renames, at time.Time) (Edit, bool, error) {
	out, rewrites := RewriteLinks(src, notePath, r.OldPath(notePath), r)
	if len(rewrites) == 0 {
		return Edit{}, false, nil
	}
	before := library.ParseNote(notePath, src, library.FileMeta{})
	after := library.ParseNote(notePath, out, library.FileMeta{})
	if len(before.Links) != len(after.Links) {
		return Edit{}, false, fmt.Errorf("noteedit: rewriting the links of %s would change how many there are", notePath)
	}
	var moved []string
	for _, rw := range rewrites {
		if s := rw.From + " → " + rw.To; !slices.Contains(moved, s) {
			moved = append(moved, s)
		}
	}
	reason := fmt.Sprintf("Atualiza %d %s para %s: %s.", len(rewrites), pluralWord(len(rewrites), "Link", "Links"),
		pluralWord(len(moved), "a nota renomeada", "as notas renomeadas"), strings.Join(moved, ", "))
	return NewEdit(KindUpdateLinks, notePath, reason, src, out, at), true, nil
}

func pluralWord(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
