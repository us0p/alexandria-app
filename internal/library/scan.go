package library

import (
	"cmp"
	"errors"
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
	// Attachments are the paths of the images and PDFs in the Library
	// (see AttachmentType), sorted. They are listed, never read.
	Attachments []string `json:"attachments,omitempty"`
	// Unreadable are the files and folders the Scan could not read and
	// skipped, sorted by path.
	Unreadable []Unreadable `json:"unreadable,omitempty"`
}

// Unreadable is a file or folder of the Library that a Scan skipped because
// it could not be read.
type Unreadable struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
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
//
// A file or folder that cannot be read is skipped and listed in
// Snapshot.Unreadable; the Notes prev had there are kept as they were, so a
// passing read error does not report them Removed. Only failing to read the
// Library root fails the Scan.
func Scan(fsys fs.FS, prev Snapshot) (ScanResult, error) {
	old := prev.byPath()
	var next []Note
	var unreadable []Unreadable
	var attachments []string
	var d Diff
	skip := func(p string, err error) {
		unreadable = append(unreadable, Unreadable{Path: p, Reason: readReason(err)})
	}

	err := fs.WalkDir(fsys, ".", func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			if p == "." {
				return err
			}
			skip(p, err)
			if e != nil && e.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		hidden := p != "." && strings.HasPrefix(e.Name(), ".")
		if e.IsDir() {
			if hidden {
				return fs.SkipDir
			}
			return nil
		}
		if hidden || !e.Type().IsRegular() {
			return nil
		}
		if _, ok := AttachmentType(p); ok {
			attachments = append(attachments, p)
			return nil
		}
		if !strings.EqualFold(path.Ext(p), ".md") {
			return nil
		}
		info, err := e.Info()
		if err != nil {
			skip(p, err)
			return nil
		}
		meta := FileMeta{Size: info.Size(), ModTime: info.ModTime()}

		before, seen := old[p]
		if seen && before.Size == meta.Size && before.ModTime.Equal(meta.ModTime) {
			next = append(next, before)
			return nil
		}
		src, err := fs.ReadFile(fsys, p)
		if err != nil {
			skip(p, err)
			return nil
		}
		n := ParseNote(p, src, meta)
		switch {
		case !seen:
			d.Added = append(d.Added, p)
		case before.Hash == n.Hash:
			// Touched but not edited: not a change. Keep the freshly parsed
			// Note, so a prev that holds only identity facts (no Body, see
			// IdentityOnly) is filled in from the file.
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
		if _, ok := current[n.Path]; ok {
			continue
		}
		if under(n.Path, unreadable) {
			next = append(next, n)
			current[n.Path] = n
			continue
		}
		d.Removed = append(d.Removed, n.Path)
	}
	slices.SortFunc(next, func(a, b Note) int { return cmp.Compare(a.Path, b.Path) })
	slices.Sort(attachments)
	slices.SortFunc(unreadable, func(a, b Unreadable) int { return cmp.Compare(a.Path, b.Path) })
	d = pairRenames(d, old, current)
	return ScanResult{Snapshot: Snapshot{Notes: next, Attachments: attachments, Unreadable: unreadable}, Diff: d}, nil
}

// under reports whether p is one of the skipped paths or inside one.
func under(p string, skipped []Unreadable) bool {
	for _, u := range skipped {
		if p == u.Path || strings.HasPrefix(p, u.Path+"/") {
			return true
		}
	}
	return false
}

// readReason is the cause of a read error, without the path it is about.
func readReason(err error) string {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err.Error()
	}
	return err.Error()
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
