package web

import (
	"context"
	"net/http"
	"path"
	"strings"

	"github.com/us0p/alexandria-app/internal/library"
)

// ExclusionRules is what the "Pastas estudadas" card needs from an open
// Library. *workspace.Workspace satisfies it; a workspace that does not
// (the in-memory one) leaves the card out. U8 replaces the card with the
// rules editor; until then the card writes its choice as rules.
type ExclusionRules interface {
	// ExclusionRules returns the saved rule text.
	ExclusionRules(ctx context.Context) (string, error)
	// ActiveClaimCounts returns the active Claims of each Note, by path.
	ActiveClaimCounts(ctx context.Context) (map[string]int, error)
	// SetExclusionRules records the full rule text.
	SetExclusionRules(ctx context.Context, text string) error
}

// foldersView is the "Pastas estudadas" card.
type foldersView struct {
	Rows []folderRow
}

type folderRow struct {
	ID         int
	Path, Name string
	Depth      int
	// Excluded is the state shown: unchecked. Inherited rows are excluded by
	// a parent and cannot be toggled; KeepStudied then keeps the row's own
	// choice in the form, so including the parent again restores it.
	Excluded, Inherited, KeepStudied bool
	NotesLabel                       string
	// Retire says how many Claims saving would retire, for a folder newly
	// unchecked; "" otherwise.
	Retire string
}

func (s *Server) exclusionRulesOf() ExclusionRules {
	f, _ := s.currentWorkspace().(ExclusionRules)
	return f
}

// savedRules returns the Library's saved Exclusion Rules, parsed; nil when
// the workspace keeps none.
func (s *Server) savedRules(ctx context.Context) *library.Rules {
	text, ok := s.savedRulesText(ctx)
	if !ok {
		return nil
	}
	rs, _ := library.ParseRules(text)
	return rs
}

func (s *Server) savedRulesText(ctx context.Context) (string, bool) {
	f := s.exclusionRulesOf()
	if f == nil {
		return "", false
	}
	text, err := f.ExclusionRules(ctx)
	if err != nil {
		s.log.Error("read exclusion rules", "err", err)
		return "", false
	}
	return text, true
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

// foldersCard builds the card for the rule text in pending (the form's
// state while the user is choosing, or the saved text). ok is false when
// the card is not available.
func (s *Server) foldersCard(ctx context.Context, pending string) (*foldersView, bool) {
	f := s.exclusionRulesOf()
	if f == nil {
		return nil, false
	}
	savedText, ok := s.savedRulesText(ctx)
	if !ok {
		return nil, false
	}
	saved, _ := library.ParseRules(savedText)
	next, _ := library.ParseRules(pending)
	counts, err := f.ActiveClaimCounts(ctx)
	if err != nil {
		s.log.Error("read claim counts", "err", err)
		counts = nil
	}
	notes := s.notePaths()
	v := &foldersView{}
	excluded := map[string]bool{}
	for _, e := range library.Tree(notes, next) {
		if !e.IsDir {
			continue
		}
		excluded[e.Path] = e.Excluded
		inherited := e.Excluded && path.Dir(e.Path) != "." && excluded[path.Dir(e.Path)]
		own := e.Excluded && !inherited
		row := folderRow{
			ID: len(v.Rows), Path: e.Path, Name: e.Name, Depth: e.Depth,
			Excluded: e.Excluded, Inherited: inherited, KeepStudied: inherited && !own,
			NotesLabel: s.t("folders.notes", "count", e.Notes),
		}
		if own && !saved.Excludes(e.Path+"/x.md") {
			if c := retireCount(notes, counts, e.Path, saved); c > 0 {
				row.Retire = s.t("folders.retire", "count", c)
			}
		}
		v.Rows = append(v.Rows, row)
	}
	return v, true
}

// retireCount is how many active Claims live in the Notes under folder
// that the saved rules do not exclude already.
func retireCount(notes []string, counts map[string]int, folder string, saved *library.Rules) int {
	total := 0
	for _, p := range notes {
		if strings.HasPrefix(p, folder+"/") && !saved.Excludes(p) {
			total += counts[p]
		}
	}
	return total
}

// formRules reads the card's form into a rule text: the saved lines stay,
// except the ones that name a single folder of the tree, which are
// rebuilt from the boxes: every folder whose box is not checked is excluded
// (unless another saved line already excludes it).
func (s *Server) formRules(r *http.Request) (string, error) {
	if err := r.ParseForm(); err != nil {
		return "", err
	}
	studied := map[string]bool{}
	for _, p := range r.PostForm["studied"] {
		studied[p] = true
	}
	savedText, _ := s.savedRulesText(r.Context())
	saved, _ := library.ParseRules(savedText)
	var dirs []string
	folderLines := map[string]bool{}
	for _, e := range library.Tree(s.notePaths(), saved) {
		if e.IsDir {
			dirs = append(dirs, e.Path)
			folderLines[library.FolderRule(e.Path)] = true
		}
	}
	var kept []string
	for _, l := range strings.Split(library.NormalizeRulesText(savedText), "\n") {
		if !folderLines[l] {
			kept = append(kept, l)
		}
	}
	keptRules, _ := library.ParseRules(strings.Join(kept, "\n"))
	var unchecked []string
	for _, d := range dirs {
		if !studied[d] && !keptRules.Excludes(d+"/x.md") {
			unchecked = append(unchecked, d)
		}
	}
	text := strings.TrimRight(strings.Join(kept, "\n"), "\n")
	if more := library.RulesFromFolders(unchecked); more != "" {
		if text != "" {
			text += "\n"
		}
		text += more
	}
	return text, nil
}

// handlePreviewFolders re-renders the card with the choice so far and how
// many Claims saving would retire.
func (s *Server) handlePreviewFolders(w http.ResponseWriter, r *http.Request) {
	pending, err := s.formRules(r)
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

// handleSaveFolders records the Exclusion Rules the card describes.
func (s *Server) handleSaveFolders(w http.ResponseWriter, r *http.Request) {
	f := s.exclusionRulesOf()
	if f == nil {
		s.show(w, r, s.settingsScreen(nil, ""))
		return
	}
	pending, err := s.formRules(r)
	if err != nil {
		s.show(w, r, s.settingsScreen(s.fail("folders.save_error", "err", err), ""))
		return
	}
	if err := f.SetExclusionRules(r.Context(), pending); err != nil {
		s.log.Error("save exclusion rules", "err", err)
		s.show(w, r, s.settingsScreen(s.fail("folders.save_error", "err", err), ""))
		return
	}
	s.show(w, r, s.settingsScreen(s.info("folders.saved"), ""))
}
