package web

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/us0p/alexandria-app/internal/library"
)

// IgnoredFolders is what the "Pastas estudadas" card needs from an open
// Library. *workspace.Workspace satisfies it; a workspace that does not
// (the in-memory one) leaves the card out.
type IgnoredFolders interface {
	// IgnoredFolders returns the Ignored Folders, relative to the Library.
	IgnoredFolders(ctx context.Context) ([]string, error)
	// ActiveClaimCounts returns the active Claims of each Note, by path.
	ActiveClaimCounts(ctx context.Context) (map[string]int, error)
	// SetIgnoredFolders records the full set of Ignored Folders.
	SetIgnoredFolders(ctx context.Context, folders []string) error
}

// foldersView is the "Pastas estudadas" card.
type foldersView struct {
	Rows []folderRow
}

type folderRow struct {
	ID         int
	Path, Name string
	Depth      int
	// Ignored is the state shown: unchecked. Inherited rows are ignored by
	// a parent and cannot be toggled; KeepStudied then keeps the row's own
	// choice in the form, so including the parent again restores it.
	Ignored, Inherited, KeepStudied bool
	NotesLabel                      string
	// Retire says how many Claims saving would retire, for a folder newly
	// unchecked; "" otherwise.
	Retire string
}

func (s *Server) ignoredFoldersOf() IgnoredFolders {
	f, _ := s.currentWorkspace().(IgnoredFolders)
	return f
}

// notePaths lists the Notes of the open Library.
func (s *Server) notePaths() []string {
	s.mu.Lock()
	cur := s.current
	s.mu.Unlock()
	if cur == nil {
		return nil
	}
	var out []string
	for _, n := range cur.lib.Notes("") {
		out = append(out, n.Path)
	}
	return out
}

// foldersCard builds the card for the folders in pending (the form's state
// while the user is choosing, or the saved set). ok is false when the card
// is not available.
func (s *Server) foldersCard(ctx context.Context, pending []string) (*foldersView, bool) {
	f := s.ignoredFoldersOf()
	if f == nil {
		return nil, false
	}
	saved, err := f.IgnoredFolders(ctx)
	if err != nil {
		s.log.Error("read ignored folders", "err", err)
		return nil, false
	}
	counts, err := f.ActiveClaimCounts(ctx)
	if err != nil {
		s.log.Error("read claim counts", "err", err)
		counts = nil
	}
	notes := s.notePaths()
	v := &foldersView{}
	for i, n := range library.FolderTree(notes, pending) {
		row := folderRow{
			ID: i, Path: n.Path, Name: n.Name, Depth: n.Depth,
			Ignored: n.Ignored, Inherited: n.Inherited, KeepStudied: n.Inherited && !n.Own,
			NotesLabel: s.t("folders.notes", "count", n.Notes),
		}
		if n.Own && !library.InIgnoredFolder(pending, n.Path) && !slices.Contains(saved, n.Path) && !library.InIgnoredFolder(saved, n.Path) {
			if c := retireCount(notes, counts, n.Path, saved); c > 0 {
				row.Retire = s.t("folders.retire", "count", c)
			}
		}
		v.Rows = append(v.Rows, row)
	}
	return v, true
}

// retireCount is how many active Claims live in the Notes under folder
// that are not ignored already.
func retireCount(notes []string, counts map[string]int, folder string, saved []string) int {
	total := 0
	for _, p := range notes {
		if strings.HasPrefix(p, folder+"/") && !library.InIgnoredFolder(saved, p) {
			total += counts[p]
		}
	}
	return total
}

// formIgnored reads the card's form: every folder of the tree whose box is
// not checked is ignored.
func (s *Server) formIgnored(r *http.Request) ([]string, error) {
	if err := r.ParseForm(); err != nil {
		return nil, err
	}
	studied := map[string]bool{}
	for _, p := range r.PostForm["studied"] {
		studied[p] = true
	}
	var saved []string
	if f := s.ignoredFoldersOf(); f != nil {
		saved, _ = f.IgnoredFolders(r.Context())
	}
	var out []string
	for _, n := range library.FolderTree(s.notePaths(), saved) {
		if !studied[n.Path] {
			out = append(out, n.Path)
		}
	}
	return out, nil
}

// handlePreviewFolders re-renders the card with the choice so far and how
// many Claims saving would retire.
func (s *Server) handlePreviewFolders(w http.ResponseWriter, r *http.Request) {
	pending, err := s.formIgnored(r)
	if err != nil {
		http.Error(w, s.t("settings.err_form"), http.StatusBadRequest)
		return
	}
	v, ok := s.foldersCard(r.Context(), pending)
	if !ok {
		http.NotFound(w, r)
		return
	}
	s.render(w, http.StatusOK, "foldersCard", v)
}

// handleSaveFolders records the Ignored Folders.
func (s *Server) handleSaveFolders(w http.ResponseWriter, r *http.Request) {
	f := s.ignoredFoldersOf()
	if f == nil {
		s.show(w, r, s.settingsScreen(nil, ""))
		return
	}
	pending, err := s.formIgnored(r)
	if err != nil {
		s.show(w, r, s.settingsScreen(s.fail("folders.save_error", "err", err), ""))
		return
	}
	if err := f.SetIgnoredFolders(r.Context(), pending); err != nil {
		s.log.Error("save ignored folders", "err", err)
		s.show(w, r, s.settingsScreen(s.fail("folders.save_error", "err", err), ""))
		return
	}
	s.show(w, r, s.settingsScreen(s.info("folders.saved"), ""))
}
