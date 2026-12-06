package library

import (
	"path"
	"slices"
	"strings"

	"github.com/us0p/alexandria-app/internal/eventlog"
)

// IgnoredFolders records the Ignored Folders of the Library: every folder
// the user excluded from studying, as paths relative to the Library root
// with "/" separators. The last record in the log wins and replaces the
// whole set (ADR 0010).
type IgnoredFolders struct {
	Folders []string `json:"folders"`
}

// IgnoredFoldersKind is the library.ignored_folders_set event.
var IgnoredFoldersKind = eventlog.NewKind[IgnoredFolders]("library.ignored_folders_set", 1)

// NormalizeFolders cleans a set of Ignored Folders: paths are cleaned and
// made relative, the root itself and empty entries are dropped, duplicates
// and folders under another listed folder are removed (a child of an
// Ignored Folder is ignored anyway), and the result is sorted.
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

// InIgnoredFolder reports whether the Note at notePath lies in one of the
// Ignored Folders, at any depth. A folder matches whole path segments:
// "refs" does not ignore "refs2/a.md".
func InIgnoredFolder(ignored []string, notePath string) bool {
	for _, f := range ignored {
		if f != "" && strings.HasPrefix(notePath, f+"/") {
			return true
		}
	}
	return false
}

// FolderNode is one folder of the Library's folder tree.
type FolderNode struct {
	// Path is relative to the Library root; Name is its last segment.
	Path, Name string
	Depth      int
	// Notes counts the Notes in the folder and in every folder below it.
	Notes int
	// Own is true when the folder itself is listed as ignored. Ignored is
	// true when it or one of its parents is; Inherited is true when a
	// parent is.
	Own, Ignored, Inherited bool
}

// FolderTree lists the folders that hold Notes, parents before children and
// siblings in path order, with their Note counts and whether they are
// ignored. An Ignored Folder that holds no Note any more still appears, so
// the user can include it again.
func FolderTree(notePaths, ignored []string) []FolderNode {
	counts := map[string]int{}
	for _, p := range notePaths {
		for dir := path.Dir(p); dir != "." && dir != "/" && dir != ""; dir = path.Dir(dir) {
			counts[dir]++
		}
	}
	for _, f := range ignored {
		for dir := f; dir != "." && dir != "" && dir != "/"; dir = path.Dir(dir) {
			if _, ok := counts[dir]; !ok {
				counts[dir] = 0
			}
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
	out := make([]FolderNode, 0, len(paths))
	for _, p := range paths {
		inherited, own := InIgnoredFolder(ignored, p), slices.Contains(ignored, p)
		out = append(out, FolderNode{
			Path: p, Name: path.Base(p), Depth: strings.Count(p, "/"), Notes: counts[p],
			Own: own, Ignored: inherited || own, Inherited: inherited,
		})
	}
	return out
}
