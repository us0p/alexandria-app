package library

import (
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/us0p/alexandria-app/internal/eventlog"
)

// ExclusionRulesSet records the Exclusion Rules of the Library: the whole
// rule text, in .gitignore syntax, relative to the Library root. The last
// record in the log wins and replaces the whole text (ADR 0010).
type ExclusionRulesSet struct {
	Text string `json:"text"`
}

// ExclusionRulesKind is the library.exclusion_rules_set event.
var ExclusionRulesKind = eventlog.NewKind[ExclusionRulesSet]("library.exclusion_rules_set", 1)

// IgnoredFolders is the first version of the choice (M12): a set of whole
// folders. Old logs hold it; RulesFromFolders turns it into rules.
type IgnoredFolders struct {
	Folders []string `json:"folders"`
}

// IgnoredFoldersKind is the library.ignored_folders_set event, no longer
// written but still replayed.
var IgnoredFoldersKind = eventlog.NewKind[IgnoredFolders]("library.ignored_folders_set", 1)

// NormalizeFolders cleans a set of folders: paths are cleaned and made
// relative, the root itself and empty entries are dropped, duplicates and
// folders under another listed folder are removed, and the result is sorted.
func NormalizeFolders(folders []string) []string {
	var clean []string
	for _, f := range folders {
		f = strings.Trim(path.Clean(strings.ReplaceAll(strings.TrimSpace(f), "\\", "/")), "/")
		if f == "" || f == "." || f == ".." || strings.HasPrefix(f, "../") {
			continue
		}
		clean = append(clean, f)
	}
	slices.Sort(clean)
	clean = slices.Compact(clean)
	var out []string
	for _, f := range clean {
		if len(out) > 0 && strings.HasPrefix(f, out[len(out)-1]+"/") {
			continue
		}
		out = append(out, f)
	}
	return out
}

// FolderRule is the Exclusion Rule line that excludes exactly one folder
// of the Library: anchored at the root, so "notes" does not also exclude
// "work/notes". Characters special in the syntax are escaped.
func FolderRule(folder string) string {
	var b strings.Builder
	b.WriteByte('/')
	for _, r := range folder {
		if strings.ContainsRune(`\*?[`, r) {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String() + "/"
}

// RulesFromFolders is the rule text equivalent to a set of Ignored Folders:
// one line per folder.
func RulesFromFolders(folders []string) string {
	var lines []string
	for _, f := range NormalizeFolders(folders) {
		lines = append(lines, FolderRule(f))
	}
	return strings.Join(lines, "\n")
}

// RuleProblem is one invalid line of a rule text.
type RuleProblem struct {
	// Line is the 1-based line number in the text.
	Line   int
	Text   string
	Reason string
	// Code names the kind of problem (ProblemEmpty, ProblemEmptySegment,
	// ProblemMalformed) so the interface can explain it in the App Language.
	Code string
}

// The kinds of invalid rule line.
const (
	ProblemEmpty        = "empty"
	ProblemEmptySegment = "empty_segment"
	ProblemMalformed    = "malformed"
)

// InvalidRulesError reports every invalid line of a rule text.
type InvalidRulesError struct{ Problems []RuleProblem }

func (e *InvalidRulesError) Error() string {
	var parts []string
	for _, p := range e.Problems {
		parts = append(parts, fmt.Sprintf("line %d (%q): %s", p.Line, p.Text, p.Reason))
	}
	return "invalid exclusion rules: " + strings.Join(parts, "; ")
}

type rule struct {
	line    int
	negate  bool
	dirOnly bool
	segs    []string
}

// Rules is a parsed rule text. The zero value and nil exclude nothing.
type Rules struct {
	rules []rule
}

// NormalizeRulesText unifies line endings so the same text is stored
// whatever editor wrote it.
func NormalizeRulesText(text string) string {
	return strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
}

// ParseRules parses a rule text in .gitignore syntax: blank lines and lines
// starting with "#" are skipped, "!" includes again, a trailing "/" matches
// folders only, a leading or inner "/" anchors the pattern to the Library
// root, otherwise it matches at any depth, and "*", "?", "[...]" and "**"
// are wildcards. Invalid lines are reported and left out of the rules.
func ParseRules(text string) (*Rules, []RuleProblem) {
	var rs Rules
	var problems []RuleProblem
	for i, raw := range strings.Split(NormalizeRulesText(text), "\n") {
		r, ok, reason := parseRule(raw)
		if reason != "" {
			problems = append(problems, RuleProblem{Line: i + 1, Text: raw, Reason: reason, Code: problemCode(reason)})
			continue
		}
		if ok {
			r.line = i + 1
			rs.rules = append(rs.rules, r)
		}
	}
	return &rs, problems
}

// problemCode classifies a parseRule reason.
func problemCode(reason string) string {
	switch reason {
	case "empty pattern":
		return ProblemEmpty
	case "empty path segment":
		return ProblemEmptySegment
	default:
		return ProblemMalformed
	}
}

func parseRule(raw string) (r rule, ok bool, reason string) {
	line := raw
	// Trailing spaces are dropped unless escaped with a backslash.
	for strings.HasSuffix(line, " ") && !strings.HasSuffix(line, `\ `) {
		line = line[:len(line)-1]
	}
	if line == "" || strings.HasPrefix(line, "#") {
		return r, false, ""
	}
	if strings.HasPrefix(line, "!") {
		r.negate = true
		line = line[1:]
	}
	if strings.HasSuffix(line, "/") {
		r.dirOnly = true
		line = strings.TrimRight(line, "/")
	}
	anchored := strings.Contains(line, "/")
	line = strings.TrimLeft(line, "/")
	if line == "" {
		return r, false, "empty pattern"
	}
	segs := strings.Split(line, "/")
	for i, s := range segs {
		if s == "" {
			return r, false, "empty path segment"
		}
		if s == "**" {
			continue
		}
		s = strings.ReplaceAll(s, "[!", "[^")
		segs[i] = s
		if _, err := path.Match(s, ""); err != nil {
			return r, false, "malformed pattern: " + err.Error()
		}
	}
	if !anchored {
		segs = append([]string{"**"}, segs...)
	}
	r.segs = segs
	return r, true, ""
}

// ValidateRules returns the invalid lines of a rule text.
func ValidateRules(text string) []RuleProblem {
	_, problems := ParseRules(text)
	return problems
}

// matchSegs reports whether the pattern matches the whole path (its segments).
func matchSegs(pat, p []string) bool {
	if len(pat) == 0 {
		return len(p) == 0
	}
	if pat[0] == "**" {
		if len(pat) == 1 {
			return len(p) > 0 // a trailing "**" matches what is inside
		}
		for i := 0; i <= len(p); i++ {
			if matchSegs(pat[1:], p[i:]) {
				return true
			}
		}
		return false
	}
	if len(p) == 0 {
		return false
	}
	if ok, err := path.Match(pat[0], p[0]); err != nil || !ok {
		return false
	}
	return matchSegs(pat[1:], p[1:])
}

// decide applies the rules to one entry: the last rule that matches wins.
func (rs *Rules) decide(segs []string, isDir bool) (excluded bool, line int) {
	if rs == nil {
		return false, 0
	}
	for _, r := range rs.rules {
		if r.dirOnly && !isDir {
			continue
		}
		if matchSegs(r.segs, segs) {
			excluded, line = !r.negate, r.line
		}
	}
	if !excluded {
		line = 0
	}
	return excluded, line
}

// Match reports whether the rules exclude the entry at p (relative to the
// Library root, "/" separated; isDir says whether it is a folder), and the
// line of the rule that does. Like git, an entry inside an excluded folder
// stays excluded whatever "!" lines say: line is then the folder's rule.
func (rs *Rules) Match(p string, isDir bool) (excluded bool, line int) {
	segs := strings.Split(strings.Trim(p, "/"), "/")
	if len(segs) == 1 && segs[0] == "" {
		return false, 0
	}
	for i := 1; i < len(segs); i++ {
		if ex, l := rs.decide(segs[:i], true); ex {
			return true, l
		}
	}
	return rs.decide(segs, isDir)
}

// Excludes reports whether the Note at notePath is excluded.
func (rs *Rules) Excludes(notePath string) bool {
	ex, _ := rs.Match(notePath, false)
	return ex
}

// TreeEntry is one folder or Note of the Library tree.
type TreeEntry struct {
	// Path is relative to the Library root; Name is its last segment.
	Path, Name string
	Depth      int
	IsDir      bool
	// Notes counts the Notes in the folder and below it (1 for a Note).
	Notes int
	// Excluded says whether the rules exclude the entry; Line is the line
	// of the rule that does (0 when none).
	Excluded bool
	Line     int
}

// Tree lists the folders and Notes of the Library, parents before children
// and siblings in path order, with whether the rules exclude each one and
// which line does.
func Tree(notePaths []string, rs *Rules) []TreeEntry {
	counts := map[string]int{}
	isDir := map[string]bool{}
	for _, p := range notePaths {
		counts[p] = 1
		for dir := path.Dir(p); dir != "." && dir != "/" && dir != ""; dir = path.Dir(dir) {
			counts[dir]++
			isDir[dir] = true
		}
	}
	paths := make([]string, 0, len(counts))
	for p := range counts {
		paths = append(paths, p)
	}
	// Segment-wise order keeps a folder right before its children even
	// when a sibling name sorts between them ("a", "a-b", "a/x").
	slices.SortFunc(paths, func(a, b string) int {
		return slices.Compare(strings.Split(a, "/"), strings.Split(b, "/"))
	})
	out := make([]TreeEntry, 0, len(paths))
	for _, p := range paths {
		ex, line := rs.Match(p, isDir[p])
		out = append(out, TreeEntry{
			Path: p, Name: path.Base(p), Depth: strings.Count(p, "/"), IsDir: isDir[p], Notes: counts[p],
			Excluded: ex, Line: line,
		})
	}
	return out
}
