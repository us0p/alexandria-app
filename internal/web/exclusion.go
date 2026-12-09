package web

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/us0p/alexandria-app/internal/library"
	"github.com/us0p/alexandria-app/internal/workspace"
)

// ExclusionRules is what the "Regras de exclusão" card needs from an open
// Library. *workspace.Workspace satisfies it; a workspace that does not
// (the in-memory one) leaves the card out.
type ExclusionRules interface {
	// ExclusionRules returns the saved rule text.
	ExclusionRules(ctx context.Context) (string, error)
	// SetExclusionRules records the full rule text; a text with invalid
	// lines is refused with a *library.InvalidRulesError.
	SetExclusionRules(ctx context.Context, text string) error
	// PreviewExclusionRules says what saving the draft would do, recording
	// nothing.
	PreviewExclusionRules(ctx context.Context, draft string) (workspace.ExclusionPreview, error)
}

// exclusionView is the "Regras de exclusão" card with its preview.
type exclusionView struct {
	// Text is what the textarea holds.
	Text    string
	Preview *previewView
}

// previewView is the live preview beside the textarea.
type previewView struct {
	// OOB makes the fragment replace the preview already on the page.
	OOB bool
	// Excluded is the "N notes excluded" line.
	Excluded string
	// Added and Removed say how many Notes the draft excludes or includes
	// compared with the saved rules ("" when none).
	Added, Removed string
	// Retired and Restored are the Claims saving would retire or bring back.
	Retired, Restored string
	Problems          []problemView
}

type problemView struct {
	Line         int
	Text, Reason string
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

// previewOf builds the preview of a draft text; nil when the workspace keeps
// no rules.
func (s *Server) previewOf(ctx context.Context, draft string, oob bool) *previewView {
	f := s.exclusionRulesOf()
	if f == nil {
		return nil
	}
	p, err := f.PreviewExclusionRules(ctx, draft)
	if err != nil {
		s.log.Error("preview exclusion rules", "err", err)
	}
	v := &previewView{OOB: oob, Excluded: s.t("exclusion.excluded", "count", p.Excluded)}
	if p.NewlyExcluded > 0 {
		v.Added = s.t("exclusion.added", "count", p.NewlyExcluded)
	}
	if p.NewlyIncluded > 0 {
		v.Removed = s.t("exclusion.removed", "count", p.NewlyIncluded)
	}
	if p.ClaimsRetired > 0 {
		v.Retired = s.t("exclusion.retired", "count", p.ClaimsRetired)
	}
	if p.ClaimsRestored > 0 {
		v.Restored = s.t("exclusion.restored", "count", p.ClaimsRestored)
	}
	for _, pr := range p.Problems {
		v.Problems = append(v.Problems, problemView{Line: pr.Line, Text: pr.Text, Reason: s.ruleProblem(pr.Code)})
	}
	return v
}

// exclusionCard builds the card for a draft text; nil when the card is not
// available.
func (s *Server) exclusionCard(ctx context.Context, draft string) *exclusionView {
	p := s.previewOf(ctx, draft, false)
	if p == nil {
		return nil
	}
	return &exclusionView{Text: draft, Preview: p}
}

// savedExclusionCard is the card as saved, or nil.
func (s *Server) savedExclusionCard() *exclusionView {
	text, ok := s.savedRulesText(context.Background())
	if !ok {
		return nil
	}
	return s.exclusionCard(context.Background(), text)
}

// handlePreviewExclusion renders the preview of the draft; it records
// nothing.
func (s *Server) handlePreviewExclusion(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, s.t("settings.err_form"), http.StatusBadRequest)
		return
	}
	p := s.previewOf(r.Context(), r.PostFormValue("rules"), false)
	if p == nil {
		http.NotFound(w, r)
		return
	}
	s.render(w, http.StatusOK, "exclusionPreview", p)
}

// handleSaveExclusion records the Exclusion Rules of the textarea. Invalid
// lines are shown and nothing is saved.
func (s *Server) handleSaveExclusion(w http.ResponseWriter, r *http.Request) {
	f := s.exclusionRulesOf()
	if f == nil {
		s.show(w, r, s.settingsScreen(nil, ""))
		return
	}
	if err := r.ParseForm(); err != nil {
		s.show(w, r, s.settingsScreen(s.fail("settings.err_form"), ""))
		return
	}
	draft := r.PostFormValue("rules")
	err := f.SetExclusionRules(r.Context(), draft)
	var n *notice
	var invalid *library.InvalidRulesError
	switch {
	case errors.As(err, &invalid):
		n = s.fail("exclusion.invalid")
	case err != nil:
		s.log.Error("save exclusion rules", "err", err)
		n = s.fail("exclusion.save_error", "err", err)
	default:
		n = s.info("exclusion.saved")
	}
	v := s.settingsScreen(n, "")
	if err != nil && v.Settings != nil {
		// Keep what the user typed so they can fix it.
		v.Settings.Exclusion = s.exclusionCard(r.Context(), draft)
	}
	s.show(w, r, v)
}

// ruleLine is the rule line that excludes exactly this folder or Note.
func ruleLine(e library.TreeEntry) string {
	line := library.FolderRule(e.Path)
	if e.IsDir {
		return line
	}
	return strings.TrimSuffix(line, "/")
}

// Pick states of an entry of the picker.
const (
	pickOff    = iota // not excluded
	pickOn            // excluded by its own exact line: can be unticked
	pickByRule        // excluded by another line: shown dimmed, locked
)

// pickState says how the picker shows an entry for the lines of the draft.
func pickState(e library.TreeEntry, lines []string) int {
	switch {
	case !e.Excluded:
		return pickOff
	case e.Line >= 1 && e.Line <= len(lines) && strings.TrimSpace(lines[e.Line-1]) == ruleLine(e):
		return pickOn
	default:
		return pickByRule
	}
}

// pickChange is what applying the picker does to the rule text.
type pickChange struct {
	Add, Remove []string
}

// applyPicks turns the ticks of the picker into a new rule text: a ticked
// entry that is not excluded gets its line appended, and an unticked entry
// that its own exact line excludes loses that line. Entries a pattern
// excludes are locked and ignored. picked holds the paths ticked.
func applyPicks(text string, entries []library.TreeEntry, picked map[string]bool) (string, pickChange) {
	text = library.NormalizeRulesText(text)
	lines := strings.Split(text, "\n")
	var ch pickChange
	drop := map[string]bool{}
	seen := map[string]bool{}
	for _, e := range entries {
		line := ruleLine(e)
		switch st := pickState(e, lines); {
		case st == pickOff && picked[e.Path] && !seen[line]:
			seen[line] = true
			ch.Add = append(ch.Add, line)
		case st == pickOn && !picked[e.Path]:
			drop[line] = true
			ch.Remove = append(ch.Remove, line)
		}
	}
	if len(ch.Add) == 0 && len(ch.Remove) == 0 {
		return text, ch
	}
	var kept []string
	for _, l := range lines {
		if !drop[strings.TrimSpace(l)] {
			kept = append(kept, l)
		}
	}
	out := strings.TrimRight(strings.Join(kept, "\n"), "\n")
	for _, l := range ch.Add {
		if out != "" {
			out += "\n"
		}
		out += l
	}
	return out, ch
}

// pickerView is the modal that chooses what to exclude.
type pickerView struct {
	Rules   string
	Root    []*pickNode
	Empty   bool
	Summary string
}

// pickNode is one folder or Note of the picker's tree.
type pickNode struct {
	Path, Name string
	ID         int
	IsDir      bool
	Notes      string
	// Ticked shows the box checked; Locked says another line excludes the
	// entry, so it is dimmed and cannot be unticked here.
	Ticked, Locked bool
	// Reason names the line that excludes a locked entry.
	Reason   string
	Children []*pickNode
}

// draftTree lists the Library tree as the draft text would exclude it.
func (s *Server) draftTree(draft string) []library.TreeEntry {
	rs, _ := library.ParseRules(draft)
	return library.Tree(s.notePaths(), rs)
}

func (s *Server) pickerOf(draft string) *pickerView {
	entries := s.draftTree(draft)
	lines := strings.Split(library.NormalizeRulesText(draft), "\n")
	v := &pickerView{Rules: draft, Empty: len(entries) == 0}
	var stack []*pickNode
	for i, e := range entries {
		st := pickState(e, lines)
		n := &pickNode{
			Path: e.Path, Name: e.Name, ID: i, IsDir: e.IsDir,
			Ticked: st != pickOff, Locked: st == pickByRule,
		}
		if e.IsDir {
			n.Notes = s.t("exclusion.picker_notes", "count", e.Notes)
		}
		if n.Locked && e.Line >= 1 && e.Line <= len(lines) {
			n.Reason = s.t("exclusion.picker_by", "rule", strings.TrimSpace(lines[e.Line-1]))
		}
		for len(stack) > e.Depth {
			stack = stack[:len(stack)-1]
		}
		if len(stack) == 0 {
			v.Root = append(v.Root, n)
		} else {
			parent := stack[len(stack)-1]
			parent.Children = append(parent.Children, n)
		}
		stack = append(stack, n)
	}
	v.Summary = s.pickSummary(pickChange{})
	return v
}

// pickSummary is the footer text: how many lines will be added and removed.
func (s *Server) pickSummary(ch pickChange) string {
	var parts []string
	if len(ch.Add) > 0 {
		parts = append(parts, s.t("exclusion.picker_add", "count", len(ch.Add)))
	}
	if len(ch.Remove) > 0 {
		parts = append(parts, s.t("exclusion.picker_remove", "count", len(ch.Remove)))
	}
	if len(parts) == 0 {
		return s.t("exclusion.picker_none")
	}
	return strings.Join(parts, " · ")
}

func pickedSet(r *http.Request) map[string]bool {
	m := map[string]bool{}
	for _, p := range r.PostForm["pick"] {
		m[p] = true
	}
	return m
}

// handleExclusionPicker renders the modal for the draft in the textarea.
func (s *Server) handleExclusionPicker(w http.ResponseWriter, r *http.Request) {
	if s.exclusionRulesOf() == nil {
		http.NotFound(w, r)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, s.t("settings.err_form"), http.StatusBadRequest)
		return
	}
	s.render(w, http.StatusOK, "exclusionPicker", s.pickerOf(r.PostFormValue("rules")))
}

// handlePickerSummary renders the footer text for the ticks so far.
func (s *Server) handlePickerSummary(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, s.t("settings.err_form"), http.StatusBadRequest)
		return
	}
	draft := r.PostFormValue("rules")
	_, ch := applyPicks(draft, s.draftTree(draft), pickedSet(r))
	s.render(w, http.StatusOK, "exclusionPickerSummary", s.pickSummary(ch))
}

// handlePickerApply writes the ticks into the textarea (the new text comes
// back as the textarea, with the preview refreshed). Nothing is saved.
func (s *Server) handlePickerApply(w http.ResponseWriter, r *http.Request) {
	if s.exclusionRulesOf() == nil {
		http.NotFound(w, r)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, s.t("settings.err_form"), http.StatusBadRequest)
		return
	}
	draft := r.PostFormValue("rules")
	text, _ := applyPicks(draft, s.draftTree(draft), pickedSet(r))
	s.render(w, http.StatusOK, "exclusionApplied", &exclusionView{Text: text, Preview: s.previewOf(r.Context(), text, true)})
}

// ruleProblem explains an invalid rule line in the App Language.
func (s *Server) ruleProblem(code string) string {
	switch code {
	case library.ProblemEmpty:
		return s.t("exclusion.problem_empty")
	case library.ProblemEmptySegment:
		return s.t("exclusion.problem_empty_segment")
	default:
		return s.t("exclusion.problem_malformed")
	}
}
