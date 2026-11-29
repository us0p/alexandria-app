package library

import (
	"path"
	"slices"
	"strings"
	"time"

	"github.com/us0p/alexandria-app/internal/eventlog"
)

// NoteFacts are the identity facts of one Note version: enough to tell
// versions apart and list the Note, never its body. Bodies stay in the
// Library folder, which is canonical; copying them into the synced log would
// only bloat it.
type NoteFacts struct {
	Path    string    `json:"path"`
	ID      string    `json:"id,omitempty"`
	Hash    string    `json:"hash"`
	Size    int64     `json:"size"`
	ModTime time.Time `json:"modTime"`
	Title   string    `json:"title,omitempty"`
	Topics  []string  `json:"topics,omitempty"`
}

// Facts returns the identity facts of n.
func (n Note) Facts() NoteFacts {
	return NoteFacts{Path: n.Path, ID: n.ID, Hash: n.Hash, Size: n.Size, ModTime: n.ModTime, Title: n.Title, Topics: slices.Clone(n.Topics)}
}

// IdentityOnly returns a Note that holds only these facts. A Scan given it
// as prev always reads the file again (Size is -1), so the body is filled in,
// and the file is still reported unchanged when its hash matches.
func (f NoteFacts) IdentityOnly() Note {
	return Note{Path: f.Path, ID: f.ID, Hash: f.Hash, Size: -1, ModTime: f.ModTime, Title: f.Title, Topics: slices.Clone(f.Topics)}
}

// ScanApplied records that the user applied a Scan: the Note versions it
// added or changed (including the new path of a renamed Note), the paths it
// removed and the renames it found.
type ScanApplied struct {
	Notes   []NoteFacts `json:"notes,omitempty"`
	Removed []string    `json:"removed,omitempty"`
	Renamed []Rename    `json:"renamed,omitempty"`
	// ClosedGaps lists the Notes of this Scan, added or renamed, whose
	// path was a Knowledge Gap before it: Links already pointed there.
	// Recording it with the Scan keeps the fact and the Scan together.
	ClosedGaps []string `json:"closedGaps,omitempty"`
}

// ScanAppliedKind is the scan.applied event.
var ScanAppliedKind = eventlog.NewKind[ScanApplied]("scan.applied", 1)

// NewScanApplied builds the event payload of a Scan about to be applied.
func NewScanApplied(res ScanResult) ScanApplied {
	byPath := res.Snapshot.byPath()
	var paths []string
	paths = append(paths, res.Diff.Added...)
	paths = append(paths, res.Diff.Changed...)
	for _, r := range res.Diff.Renamed {
		paths = append(paths, r.To)
	}
	slices.Sort(paths)
	ev := ScanApplied{Removed: slices.Clone(res.Diff.Removed), Renamed: slices.Clone(res.Diff.Renamed)}
	for _, p := range paths {
		if n, ok := byPath[p]; ok {
			ev.Notes = append(ev.Notes, n.Facts())
		}
	}
	return ev
}

// ClosedGaps returns the paths a Scan's diff adds (new Notes and the new
// paths of renamed ones) that were Knowledge Gaps in before, sorted. A Gap
// of a bare file name ([x](stack.md), [[stack]]) is filled by a Note of
// that name anywhere in the Library, as Resolve finds it.
func ClosedGaps(before Snapshot, diff Diff) []string {
	var added []string
	added = append(added, diff.Added...)
	for _, r := range diff.Renamed {
		added = append(added, r.To)
	}
	if len(added) == 0 {
		return nil
	}
	var out []string
	for _, g := range New(before).KnowledgeGaps() {
		bare := !strings.Contains(g.Target, "/")
		for _, a := range added {
			if a == g.Target || (bare && path.Base(a) == g.Target) {
				out = append(out, a)
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}
