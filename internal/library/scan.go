package library

import (
	"cmp"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"
)

// Snapshot is the state of the Library as of one Scan: every Note, sorted by
// path. It is a plain value, so it can be serialized and persisted.
type Snapshot struct {
	Notes []Note `json:"notes"`
}

func (s Snapshot) byPath() map[string]Note {
	m := make(map[string]Note, len(s.Notes))
	for _, n := range s.Notes {
		m[n.Path] = n
	}
	return m
}

// Rename is a Note found at a new path: with the same id or, for a Note
// without an id, with the identical content hash.
type Rename struct {
	// ID is the Note's id, or "" when the rename was matched by content hash.
	ID   string `json:"id,omitempty"`
	From string `json:"from"`
	To   string `json:"to"`
	// Changed is true when the content changed as well.
	Changed bool `json:"changed,omitempty"`
}

// Diff is what changed in the Library between two Scans. Every list holds
// paths, sorted. A renamed Note appears only in Renamed.
type Diff struct {
	Added   []string `json:"added,omitempty"`
	Changed []string `json:"changed,omitempty"`
	Removed []string `json:"removed,omitempty"`
	Renamed []Rename `json:"renamed,omitempty"`
}

// Empty reports whether nothing changed.
func (d Diff) Empty() bool {
	return len(d.Added) == 0 && len(d.Changed) == 0 && len(d.Removed) == 0 && len(d.Renamed) == 0
}

// ScanResult is the outcome of a Scan: the new Snapshot and how it differs
// from the previous one. Nothing is applied until the caller keeps Snapshot.
type ScanResult struct {
	Snapshot Snapshot
	Diff     Diff
}

// Scan walks the Library in fsys and compares it with prev. It reads only
// .md files and skips hidden folders and files (.obsidian, .alexandria,
// .git…). A file whose size and modification time match prev is not read
// again; a file whose content hash matches prev is not reported as Changed.
func Scan(fsys fs.FS, prev Snapshot) (ScanResult, error) {
	old := prev.byPath()
	var next []Note
	var d Diff

	err := fs.WalkDir(fsys, ".", func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		hidden := p != "." && strings.HasPrefix(e.Name(), ".")
		if e.IsDir() {
			if hidden {
				return fs.SkipDir
			}
			return nil
		}
		if hidden || !e.Type().IsRegular() || !strings.EqualFold(path.Ext(p), ".md") {
			return nil
		}
		info, err := e.Info()
		if err != nil {
			return err
		}
		meta := FileMeta{Size: info.Size(), ModTime: info.ModTime()}

		before, seen := old[p]
		if seen && before.Size == meta.Size && before.ModTime.Equal(meta.ModTime) {
			next = append(next, before)
			return nil
		}
		src, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		n := ParseNote(p, src, meta)
		switch {
		case !seen:
			d.Added = append(d.Added, p)
		case before.Hash == n.Hash:
			// Touched but not edited: keep the parsed Note, refresh what the
			// next Scan compares against.
			before.Size, before.ModTime = meta.Size, meta.ModTime
			n = before
		default:
			d.Changed = append(d.Changed, p)
		}
		next = append(next, n)
		return nil
	})
	if err != nil {
		return ScanResult{}, fmt.Errorf("scan library: %w", err)
	}

	current := make(map[string]Note, len(next))
	for _, n := range next {
		current[n.Path] = n
	}
	for _, n := range prev.Notes {
		if _, ok := current[n.Path]; !ok {
			d.Removed = append(d.Removed, n.Path)
		}
	}
	slices.SortFunc(next, func(a, b Note) int { return cmp.Compare(a.Path, b.Path) })
	d = pairRenames(d, old, current)
	return ScanResult{Snapshot: Snapshot{Notes: next}, Diff: d}, nil
}

// pairRenames turns a Removed and an Added Note into one Rename. Notes with
// an id pair by id first; the Notes without an id that are left pair by
// identical content hash. When an id or a hash appears several times, the
// paths pair up one to one in path order.
func pairRenames(d Diff, old, current map[string]Note) Diff {
	slices.Sort(d.Added)
	slices.Sort(d.Changed)
	slices.Sort(d.Removed)

	removedByID := map[string][]string{}
	removedByHash := map[string][]string{}
	for _, p := range d.Removed {
		if n := old[p]; n.ID != "" {
			removedByID[n.ID] = append(removedByID[n.ID], p)
		} else {
			removedByHash[n.Hash] = append(removedByHash[n.Hash], p)
		}
	}
	renamedFrom := map[string]bool{}
	var added []string
	for _, p := range d.Added {
		n := current[p]
		var from string
		if n.ID != "" {
			from = take(removedByID, n.ID)
		} else {
			from = take(removedByHash, n.Hash)
		}
		if from == "" {
			added = append(added, p)
			continue
		}
		renamedFrom[from] = true
		d.Renamed = append(d.Renamed, Rename{ID: n.ID, From: from, To: p, Changed: old[from].Hash != n.Hash})
	}
	var removed []string
	for _, p := range d.Removed {
		if !renamedFrom[p] {
			removed = append(removed, p)
		}
	}
	d.Added, d.Removed = added, removed
	slices.SortFunc(d.Renamed, func(a, b Rename) int { return cmp.Compare(a.To, b.To) })
	return d
}

// take removes and returns the first path queued under key, or "".
func take(queue map[string][]string, key string) string {
	paths := queue[key]
	if len(paths) == 0 {
		return ""
	}
	queue[key] = paths[1:]
	return paths[0]
}
