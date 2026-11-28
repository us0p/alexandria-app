package library

import (
	"cmp"
	"path"
	"slices"
	"strings"
)

// Library is a read-only index over one Snapshot: Notes by path and Topic,
// resolved Links, Knowledge Gaps and contract warnings.
type Library struct {
	notes    []Note // sorted by display title, then path
	byPath   map[string]int
	byBase   map[string][]string // basename -> paths, sorted
	files    map[string]bool     // attachment paths
	fileBase map[string][]string // attachment basename -> paths, sorted
	topics   []Topic
	gaps     []KnowledgeGap
	warnings []NoteWarning
}

// Topic is a tag and how many Notes carry it.
type Topic struct {
	Name  string
	Count int
}

// KnowledgeGap is a Note that Links point to but that does not exist yet.
type KnowledgeGap struct {
	// Target is the missing path, relative to the Library root. A Link
	// written as a bare file name ([x](stack.md), [[stack]]) could be filled
	// anywhere in the Library, so its Target is just that name.
	Target string
	// Sources are the paths of the Notes that link to Target, sorted.
	Sources []string
}

// NoteWarning is a contract Warning together with the Note it is about.
// A Library-level warning (WarnUnreadable) is about a path that is not a
// Note of the Library; its Title is the path.
type NoteWarning struct {
	Path  string
	Title string
	Warning
}

// Resolution is where a Link lands.
type Resolution struct {
	// Target is the path of the linked Note, or of the Knowledge Gap.
	Target string
	// Exists is false when Target is a Knowledge Gap.
	Exists bool
}

// New indexes the Notes of a Snapshot.
func New(s Snapshot) *Library {
	l := &Library{
		notes:    slices.Clone(s.Notes),
		byPath:   make(map[string]int, len(s.Notes)),
		byBase:   map[string][]string{},
		files:    make(map[string]bool, len(s.Attachments)),
		fileBase: map[string][]string{},
	}
	for _, p := range s.Attachments {
		l.files[p] = true
		l.fileBase[path.Base(p)] = append(l.fileBase[path.Base(p)], p)
	}
	slices.SortFunc(l.notes, func(a, b Note) int {
		return cmp.Or(
			cmp.Compare(strings.ToLower(a.DisplayTitle()), strings.ToLower(b.DisplayTitle())),
			cmp.Compare(a.Path, b.Path),
		)
	})
	markDuplicateIDs(l.notes)
	counts := map[string]int{}
	for i, n := range l.notes {
		l.byPath[n.Path] = i
		base := path.Base(n.Path)
		l.byBase[base] = append(l.byBase[base], n.Path)
		for _, t := range n.Topics {
			counts[t]++
		}
		for _, w := range n.Warnings {
			l.warnings = append(l.warnings, NoteWarning{Path: n.Path, Title: n.DisplayTitle(), Warning: w})
		}
	}
	for _, u := range s.Unreadable {
		l.warnings = append(l.warnings, NoteWarning{Path: u.Path, Title: u.Path, Warning: newWarning(WarnUnreadable, u.Reason)})
	}
	for _, paths := range l.byBase {
		slices.Sort(paths)
	}
	for _, paths := range l.fileBase {
		slices.Sort(paths)
	}
	for name, c := range counts {
		l.topics = append(l.topics, Topic{Name: name, Count: c})
	}
	slices.SortFunc(l.topics, func(a, b Topic) int { return cmp.Compare(a.Name, b.Name) })
	slices.SortStableFunc(l.warnings, func(a, b NoteWarning) int {
		return cmp.Compare(severityRank(b.Severity), severityRank(a.Severity))
	})
	l.gaps = l.collectGaps()
	return l
}

// markDuplicateIDs adds a WarnDuplicateID to every Note whose id another
// Note shares, naming the other paths in order. It clones the Warnings it
// changes, so the Snapshot's Notes are left untouched.
func markDuplicateIDs(notes []Note) {
	byID := map[string][]int{}
	for i, n := range notes {
		if n.ID != "" {
			byID[n.ID] = append(byID[n.ID], i)
		}
	}
	for _, idx := range byID {
		if len(idx) < 2 {
			continue
		}
		for _, i := range idx {
			var others []string
			for _, j := range idx {
				if j != i {
					others = append(others, notes[j].Path)
				}
			}
			slices.Sort(others)
			notes[i].Warnings = append(slices.Clip(notes[i].Warnings), newWarning(WarnDuplicateID, strings.Join(others, ", ")))
		}
	}
}

func severityRank(s Severity) int {
	if s == SeverityWarning {
		return 1
	}
	return 0
}

// Len is the number of Notes.
func (l *Library) Len() int { return len(l.notes) }

// Notes returns every Note, sorted by title. With a non-empty topic, only
// the Notes of that Topic.
func (l *Library) Notes(topic string) []Note {
	if topic == "" {
		return slices.Clone(l.notes)
	}
	var out []Note
	for _, n := range l.notes {
		if slices.Contains(n.Topics, topic) {
			out = append(out, n)
		}
	}
	return out
}

// Note returns the Note at path.
func (l *Library) Note(notePath string) (Note, bool) {
	i, ok := l.byPath[notePath]
	if !ok {
		return Note{}, false
	}
	return l.notes[i], true
}

// Topics returns every Topic with its Note count, sorted by name.
func (l *Library) Topics() []Topic { return slices.Clone(l.topics) }

// KnowledgeGaps returns every missing Link target, most cited first.
func (l *Library) KnowledgeGaps() []KnowledgeGap { return slices.Clone(l.gaps) }

// Warnings returns every contract Warning, the most severe first.
func (l *Library) Warnings() []NoteWarning { return slices.Clone(l.warnings) }

// Resolve finds where a Link written in the Note at from lands.
//
// A Markdown link resolves relative to the Note's folder. When nothing is
// there and the link is a bare file name, it falls back to a Note with that
// name anywhere in the Library, as Obsidian does. A wikilink resolves by
// name anywhere in the Library (or by path, when it contains a folder).
func (l *Library) Resolve(from string, link Link) Resolution {
	dest := link.Dest
	bare := !strings.Contains(dest, "/")

	if link.Kind == LinkWiki {
		if !bare {
			if p := path.Clean(strings.TrimPrefix(dest, "/")); l.has(p) {
				return Resolution{Target: p, Exists: true}
			}
		}
		if p, ok := l.byBaseName(path.Base(dest)); ok {
			return Resolution{Target: p, Exists: true}
		}
		if bare {
			return Resolution{Target: dest}
		}
		return Resolution{Target: path.Clean(strings.TrimPrefix(dest, "/"))}
	}

	var p string
	if strings.HasPrefix(dest, "/") {
		p = path.Clean(strings.TrimPrefix(dest, "/"))
	} else {
		p = path.Join(path.Dir(from), dest)
	}
	if l.has(p) {
		return Resolution{Target: p, Exists: true}
	}
	if bare {
		if found, ok := l.byBaseName(dest); ok {
			return Resolution{Target: found, Exists: true}
		}
		return Resolution{Target: dest}
	}
	return Resolution{Target: p}
}

func (l *Library) has(p string) bool {
	_, ok := l.byPath[p]
	return ok
}

// ResolveAttachment finds the image or PDF that a reference written in the
// Note at from points to, with the same rules as Resolve: a Markdown
// reference is relative to the Note's folder ("/" for the Library root) and
// falls back to a file with that name anywhere when it is a bare name; a
// wikilink or embed resolves by name anywhere, or by path when it has a
// folder. dest is decoded and has no #anchor. ok is false when no such
// attachment was found in the last Scan.
func (l *Library) ResolveAttachment(from string, kind LinkKind, dest string) (string, bool) {
	bare := !strings.Contains(dest, "/")
	var p string
	switch {
	case kind == LinkWiki || strings.HasPrefix(dest, "/"):
		p = path.Clean(strings.TrimPrefix(dest, "/"))
	default:
		p = path.Join(path.Dir(from), dest)
	}
	if l.files[p] {
		return p, true
	}
	if kind == LinkWiki || bare {
		return shortest(l.fileBase[path.Base(dest)])
	}
	return "", false
}

// byBaseName picks the Note with that file name; when several share it, the
// one with the shortest path, then the first alphabetically.
func (l *Library) byBaseName(base string) (string, bool) {
	return shortest(l.byBase[base])
}

// shortest picks the shortest of paths (sorted), the first alphabetically on
// a tie.
func shortest(paths []string) (string, bool) {
	if len(paths) == 0 {
		return "", false
	}
	best := paths[0]
	for _, p := range paths[1:] {
		if len(p) < len(best) {
			best = p
		}
	}
	return best, true
}

func (l *Library) collectGaps() []KnowledgeGap {
	sources := map[string][]string{}
	for _, n := range l.notes {
		for _, link := range n.Links {
			r := l.Resolve(n.Path, link)
			if r.Exists || strings.HasPrefix(r.Target, "../") || r.Target == ".." {
				continue
			}
			if !slices.Contains(sources[r.Target], n.Path) {
				sources[r.Target] = append(sources[r.Target], n.Path)
			}
		}
	}
	gaps := make([]KnowledgeGap, 0, len(sources))
	for target, from := range sources {
		slices.Sort(from)
		gaps = append(gaps, KnowledgeGap{Target: target, Sources: from})
	}
	slices.SortFunc(gaps, func(a, b KnowledgeGap) int {
		return cmp.Or(cmp.Compare(len(b.Sources), len(a.Sources)), cmp.Compare(a.Target, b.Target))
	})
	return gaps
}

// KnowledgeGap returns the gap with that target.
func (l *Library) KnowledgeGap(target string) (KnowledgeGap, bool) {
	for _, g := range l.gaps {
		if g.Target == target {
			return g, true
		}
	}
	return KnowledgeGap{}, false
}
