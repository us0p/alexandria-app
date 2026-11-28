package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/us0p/alexandria-app/internal/library"
	"github.com/us0p/alexandria-app/internal/noteedit"
	"github.com/us0p/alexandria-app/internal/projection"
	"github.com/us0p/alexandria-app/internal/workspace"
)

// NoteEditor is the part of a Workspace that handles Note Edits: the Change
// Review, Edit Conflicts and Note History. *workspace.Workspace satisfies
// it; a Workspace without it shows those screens as unavailable.
type NoteEditor interface {
	ProposeMissingIDs(ctx context.Context) (int, error)
	FlagClaim(ctx context.Context, claimID, comment string) (noteedit.Edit, error)
	PendingEdits(ctx context.Context) ([]projection.EditRow, error)
	EditCounts(ctx context.Context) (pending, conflicts int, err error)
	ApproveEdits(ctx context.Context, ids []string) (workspace.Approval, error)
	EditConflicts(ctx context.Context) ([]projection.EditRow, error)
	EditConflict(ctx context.Context, id string) (workspace.ConflictState, error)
	ResolveConflict(ctx context.Context, id, fileHash string, res []noteedit.Resolution) (string, error)
	DismissConflict(ctx context.Context, id string) error
	HistoryFiles(ctx context.Context) ([]projection.HistoryFile, error)
	History(ctx context.Context, path string) ([]projection.HistoryEntry, error)
	RevertEdit(ctx context.Context, editID string) (workspace.Reversal, error)
}

func (s *Server) registerNoteEdits() {
	s.mux.HandleFunc("GET /edits", s.page(s.changeReviewPage))
	s.mux.HandleFunc("POST /edits/ids", s.handleProposeIDs)
	s.mux.HandleFunc("POST /edits/approve", s.handleApprove)
	s.mux.HandleFunc("GET /edits/conflicts", s.page(s.conflictsPage))
	s.mux.HandleFunc("POST /edits/conflicts/resolve", s.handleResolve)
	s.mux.HandleFunc("POST /edits/conflicts/dismiss", s.handleDismiss)
	s.mux.HandleFunc("GET /history", s.page(s.historyPage))
	s.mux.HandleFunc("POST /history/revert", s.handleRevert)
	s.mux.HandleFunc("POST /claims/flag", s.handleFlagClaim)
}

// editor returns the open Library's NoteEditor, or nil.
func (s *Server) editor() NoteEditor {
	ed, _ := s.currentWorkspace().(NoteEditor)
	return ed
}

// editBadge is the count of pending Change Review items and Edit Conflicts
// in the top bar.
type editBadge struct {
	Pending   int
	Conflicts int
	OOB       bool // rendered as an htmx out-of-band swap
}

func (s *Server) editBadge(ctx context.Context) *editBadge {
	ed := s.editor()
	if ed == nil {
		return nil
	}
	p, c, err := ed.EditCounts(ctx)
	if err != nil {
		s.log.Error("count note edits", "err", err)
		return nil
	}
	return &editBadge{Pending: p, Conflicts: c}
}

// editsView is the Note Edits screens: the Change Review, the Edit
// Conflicts and Note History, in the browsing layout.
type editsView struct {
	Section   string // "review", "conflicts" or "history"
	Notice    *notice
	Available bool
	Pending   int
	Conflicts int

	Files []changeFile

	ConflictList []conflictItem
	Conflict     *conflictView

	HistoryFiles []projection.HistoryFile
	HistoryPath  string
	History      []historyItem
}

type changeFile struct {
	Path  string
	Edits []changeEdit
}

type changeEdit struct {
	ID      string
	Kind    string
	Reason  string
	Comment string
	Removed int
	Added   int
	Rows    []noteedit.Row
}

type conflictItem struct {
	ID     string
	Path   string
	Kind   string
	Reason string
}

type conflictView struct {
	ID        string
	Path      string
	Kind      string
	Reason    string
	FileHash  string
	Missing   bool
	Conflicts int
	Chunks    []conflictChunk
}

// conflictChunk is a stretch of the merged file: clean lines (with the
// middle of a long run folded away) or one conflict to resolve.
type conflictChunk struct {
	Clean  []string
	Folded int // lines hidden in the middle of a long clean run
	Tail   []string
	// For a conflict: Index counts from 0, Number from 1, and Rows sizes
	// the manual editor.
	Conflict bool
	Index    int
	Number   int
	Rows     int
	User     []string
	App      []string
	// UserText and AppText fill the manual editor.
	UserText string
	AppText  string
}

type historyItem struct {
	projection.HistoryEntry
	KindLabel string
	When      string
	Rows      []noteedit.Row
	Removed   int
	Added     int
	CanRevert bool
}

var kindLabels = map[noteedit.Kind]string{
	noteedit.KindAddID:       "Adicionar id",
	noteedit.KindUpdateLinks: "Atualizar Links",
	noteedit.KindCorrection:  "Correção",
	noteedit.KindRevert:      "Desfazer",
}

// legacyRevertPrefix began the reason of reverts recorded before the
// "Desfazer" label carried the verb, which showed "Desfazer: Desfaz: …".
const legacyRevertPrefix = "Desfaz: "

// editReason is the reason shown after an edit's kind label.
func editReason(k noteedit.Kind, reason string) string {
	if k == noteedit.KindRevert {
		return strings.TrimPrefix(reason, legacyRevertPrefix)
	}
	return reason
}

func kindLabel(k noteedit.Kind) string {
	if l, ok := kindLabels[k]; ok {
		return l
	}
	return string(k)
}

// editsBase starts a Note Edits screen. ok is false when no Library is
// open, and v is then the opening screen explaining why.
func (s *Server) editsBase(ctx context.Context, section string, n *notice) (NoteEditor, appView, bool) {
	s.mu.Lock()
	open := s.current != nil
	s.mu.Unlock()
	if !open {
		return nil, s.today(infoNotice("Escolha a pasta da Library para revisar as mudanças nas notas.")), false
	}
	rv := &editsView{Section: section, Notice: n}
	v := appView{Open: true, Screen: "edits", Edits: rv}
	ed := s.editor()
	if ed == nil {
		rv.Notice = infoNotice("As edições de notas não estão disponíveis neste modo.")
		return nil, v, false
	}
	rv.Available = true
	p, c, err := ed.EditCounts(ctx)
	if err != nil {
		s.log.Error("count note edits", "err", err)
	}
	rv.Pending, rv.Conflicts = p, c
	return ed, v, true
}

func (s *Server) changeReviewPage(url.Values) appView {
	return s.changeReview(context.Background(), nil)
}

// changeReview builds the Change Review: every pending Note Edit, grouped by
// file, each shown side by side.
func (s *Server) changeReview(ctx context.Context, n *notice) appView {
	ed, v, ok := s.editsBase(ctx, "review", n)
	if !ok {
		return v
	}
	rows, err := ed.PendingEdits(ctx)
	if err != nil {
		s.log.Error("read pending note edits", "err", err)
		v.Edits.Notice = errorNotice("Não foi possível ler as edições pendentes.")
		v.status = http.StatusInternalServerError
		return v
	}
	idx := map[string]int{}
	for _, r := range rows {
		i, seen := idx[r.Path]
		if !seen {
			i = len(v.Edits.Files)
			idx[r.Path] = i
			v.Edits.Files = append(v.Edits.Files, changeFile{Path: r.Path})
		}
		removed, added := r.Patch.Stats()
		v.Edits.Files[i].Edits = append(v.Edits.Files[i].Edits, changeEdit{
			ID: r.ID, Kind: kindLabel(r.Kind), Reason: editReason(r.Kind, r.Reason), Comment: r.Comment,
			Removed: removed, Added: added, Rows: noteedit.SideBySide(r.Patch),
		})
	}
	slices.SortStableFunc(v.Edits.Files, func(a, b changeFile) int { return strings.Compare(a.Path, b.Path) })
	return v
}

func (s *Server) handleProposeIDs(w http.ResponseWriter, r *http.Request) {
	ed := s.editor()
	if ed == nil {
		s.show(w, r, s.changeReview(r.Context(), nil))
		return
	}
	n, err := ed.ProposeMissingIDs(r.Context())
	var msg *notice
	switch {
	case err != nil:
		s.log.Error("propose missing ids", "err", err)
		msg = errorNotice("Não foi possível propor os ids: %v", err)
	case n == 0:
		msg = infoNotice("Nenhum id novo para propor: toda nota tem id ou já tem uma proposta pendente.")
	default:
		msg = infoNotice("%d %s para revisar.", n, plural(n, "id proposto", "ids propostos"))
	}
	s.show(w, r, s.changeReview(r.Context(), msg))
}

// handleApprove approves the checked edits of the checked files. Every
// other pending edit is postponed to the next Change Review.
func (s *Server) handleApprove(w http.ResponseWriter, r *http.Request) {
	ed := s.editor()
	if ed == nil {
		s.show(w, r, s.changeReview(r.Context(), nil))
		return
	}
	if err := r.ParseForm(); err != nil {
		s.show(w, r, s.changeReview(r.Context(), errorNotice("Pedido inválido.")))
		return
	}
	files := map[string]bool{}
	for _, f := range r.PostForm["file"] {
		files[f] = true
	}
	rows, err := ed.PendingEdits(r.Context())
	if err != nil {
		s.log.Error("read pending note edits", "err", err)
		s.show(w, r, s.changeReview(r.Context(), errorNotice("Não foi possível ler as edições pendentes.")))
		return
	}
	checked := r.PostForm["edit"]
	var ids []string
	postponed := 0
	for _, row := range rows {
		if files[row.Path] && slices.Contains(checked, row.ID) {
			ids = append(ids, row.ID)
		} else {
			postponed++
		}
	}
	if len(ids) == 0 {
		s.show(w, r, s.changeReview(r.Context(), infoNotice("Nenhuma edição selecionada: todas ficam para a próxima revisão.")))
		return
	}
	a, err := ed.ApproveEdits(r.Context(), ids)
	if err != nil {
		s.log.Error("approve note edits", "err", err)
	}
	s.refreshAfterEdits(r.Context(), a.Written)
	parts := []string{fmt.Sprintf("%d %s %s nas notas", a.Applied, plural(a.Applied, "edição", "edições"), plural(a.Applied, "escrita", "escritas"))}
	if a.Conflicts > 0 {
		parts = append(parts, fmt.Sprintf("%d %s em conflito com mudanças suas", a.Conflicts, plural(a.Conflicts, "ficou", "ficaram")))
	}
	if postponed > 0 {
		parts = append(parts, fmt.Sprintf("%d %s para a próxima revisão", postponed, plural(postponed, "adiada", "adiadas")))
	}
	if a.Missing > 0 {
		parts = append(parts, fmt.Sprintf("%d sem arquivo (a nota sumiu)", a.Missing))
	}
	msg := infoNotice("%s.", strings.Join(parts, "; "))
	if err != nil {
		msg = errorNotice("%s. Algumas não puderam ser escritas: %v", strings.Join(parts, "; "), err)
	}
	s.show(w, r, s.changeReview(r.Context(), msg))
}

// refreshAfterEdits scans the Library after the app wrote into it. When the
// only changes are the files just written, with the content written, the
// Scan is applied at once, so the browser shows the new text; anything
// else waits on the opening screen as usual.
func (s *Server) refreshAfterEdits(ctx context.Context, written map[string]string) {
	if len(written) == 0 {
		return
	}
	s.mu.Lock()
	cur := s.current
	s.mu.Unlock()
	if cur == nil {
		return
	}
	changed, err := s.runScan(ctx, cur.root)
	if err != nil {
		s.log.Warn("scan after note edits", "err", err)
		return
	}
	if !changed {
		return
	}
	s.mu.Lock()
	p := s.pending
	s.mu.Unlock()
	if p == nil || !onlyWritten(p.result.Diff, p.result.Snapshot.Notes, written) {
		return
	}
	if err := s.apply(ctx, p); err != nil {
		s.log.Warn("apply scan after note edits", "err", err)
	}
}

// onlyWritten reports whether a Scan diff holds nothing but the files the
// app just wrote, each with the content written.
func onlyWritten(d library.Diff, notes []library.Note, written map[string]string) bool {
	if len(d.Added)+len(d.Removed)+len(d.Renamed) > 0 || len(d.Changed) == 0 {
		return false
	}
	hash := make(map[string]string, len(notes))
	for _, n := range notes {
		hash[n.Path] = n.Hash
	}
	for _, p := range d.Changed {
		if h, ok := written[p]; !ok || hash[p] != h {
			return false
		}
	}
	return true
}

func (s *Server) conflictsPage(q url.Values) appView {
	return s.conflicts(context.Background(), q.Get("id"), nil)
}

// conflicts builds the Edit Conflicts screen: the list, and the conflict
// editor of the one with id.
func (s *Server) conflicts(ctx context.Context, id string, n *notice) appView {
	ed, v, ok := s.editsBase(ctx, "conflicts", n)
	if !ok {
		return v
	}
	rows, err := ed.EditConflicts(ctx)
	if err != nil {
		s.log.Error("read edit conflicts", "err", err)
		v.Edits.Notice = errorNotice("Não foi possível ler os conflitos.")
		v.status = http.StatusInternalServerError
		return v
	}
	for _, r := range rows {
		v.Edits.ConflictList = append(v.Edits.ConflictList, conflictItem{ID: r.ID, Path: r.Path, Kind: kindLabel(r.Kind), Reason: editReason(r.Kind, r.Reason)})
	}
	if id == "" && len(rows) > 0 {
		id = rows[0].ID
	}
	if id == "" {
		return v
	}
	st, err := ed.EditConflict(ctx, id)
	switch {
	case errors.Is(err, workspace.ErrUnknownEdit), errors.Is(err, workspace.ErrNotConflict):
		if v.Edits.Notice == nil {
			v.Edits.Notice = infoNotice("Este conflito já foi resolvido.")
		}
		return v
	case err != nil:
		s.log.Error("merge edit conflict", "id", id, "err", err)
		v.Edits.Notice = errorNotice("Não foi possível ler o arquivo do conflito: %v", err)
		return v
	}
	v.Edits.Conflict = conflictOf(st)
	return v
}

// foldAt is how long a clean run gets before its middle is folded away.
const foldAt = 8

func conflictOf(st workspace.ConflictState) *conflictView {
	c := &conflictView{
		ID: st.Edit.ID, Path: st.Edit.Path, Kind: kindLabel(st.Edit.Kind), Reason: editReason(st.Edit.Kind, st.Edit.Reason),
		FileHash: st.FileHash, Missing: st.Missing, Conflicts: st.Merge.Conflicts(),
	}
	i := 0
	for _, ch := range st.Merge.Chunks {
		if ch.Conflict == nil {
			lines := trimmed(ch.Lines)
			cc := conflictChunk{Clean: lines}
			if len(lines) > foldAt {
				cc.Clean, cc.Folded, cc.Tail = lines[:3], len(lines)-6, lines[len(lines)-3:]
			}
			c.Chunks = append(c.Chunks, cc)
			continue
		}
		c.Chunks = append(c.Chunks, conflictChunk{
			Conflict: true, Index: i, Number: i + 1,
			Rows: min(max(len(ch.Conflict.User), len(ch.Conflict.App))+1, 16),
			User: trimmed(ch.Conflict.User), App: trimmed(ch.Conflict.App),
			UserText: noteedit.JoinLines(ch.Conflict.User), AppText: noteedit.JoinLines(ch.Conflict.App),
		})
		i++
	}
	return c
}

func trimmed(lines []string) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = strings.TrimRight(l, "\r\n")
	}
	return out
}

// handleResolve writes an Edit Conflict as the user resolved it: one
// choice per conflicting hunk ("take-N"), with the typed text ("text-N")
// for a manual one.
func (s *Server) handleResolve(w http.ResponseWriter, r *http.Request) {
	ed := s.editor()
	id := r.FormValue("id")
	if ed == nil {
		s.show(w, r, s.conflicts(r.Context(), id, nil))
		return
	}
	n, _ := strconv.Atoi(r.FormValue("conflicts"))
	res := make([]noteedit.Resolution, 0, n)
	for i := range n {
		take := noteedit.Take(r.FormValue("take-" + strconv.Itoa(i)))
		if take != noteedit.TakeUser && take != noteedit.TakeApp && take != noteedit.TakeManual {
			s.show(w, r, s.conflicts(r.Context(), id, errorNotice("Escolha o que fazer com o trecho %d.", i+1)))
			return
		}
		res = append(res, noteedit.Resolution{Take: take, Text: r.FormValue("text-" + strconv.Itoa(i))})
	}
	hash, err := ed.ResolveConflict(r.Context(), id, r.FormValue("hash"), res)
	switch {
	case errors.Is(err, workspace.ErrFileChanged):
		s.show(w, r, s.conflicts(r.Context(), id, infoNotice("O arquivo mudou enquanto você resolvia. Confira os trechos de novo.")))
		return
	case errors.Is(err, noteedit.ErrUnresolved):
		s.show(w, r, s.conflicts(r.Context(), id, infoNotice("O arquivo mudou e agora tem outros trechos em conflito. Confira de novo.")))
		return
	case err != nil:
		s.log.Error("resolve edit conflict", "id", id, "err", err)
		s.show(w, r, s.conflicts(r.Context(), id, errorNotice("Não foi possível salvar: %v", err)))
		return
	}
	msg := infoNotice("Você manteve a sua versão; a nota ficou como estava.")
	if hash != "" {
		msg = infoNotice("Conflito resolvido e nota salva.")
		s.refreshAfterEdits(r.Context(), map[string]string{r.FormValue("path"): hash})
	}
	w.Header().Set("HX-Push-Url", "/edits/conflicts")
	s.show(w, r, s.conflicts(r.Context(), "", msg))
}

func (s *Server) handleDismiss(w http.ResponseWriter, r *http.Request) {
	ed := s.editor()
	id := r.FormValue("id")
	if ed == nil {
		s.show(w, r, s.conflicts(r.Context(), id, nil))
		return
	}
	msg := infoNotice("Edição descartada; a nota ficou como estava.")
	if err := ed.DismissConflict(r.Context(), id); err != nil && !errors.Is(err, workspace.ErrNotConflict) {
		s.log.Error("dismiss edit conflict", "id", id, "err", err)
		msg = errorNotice("Não foi possível descartar: %v", err)
	}
	w.Header().Set("HX-Push-Url", "/edits/conflicts")
	s.show(w, r, s.conflicts(r.Context(), "", msg))
}

func (s *Server) historyPage(q url.Values) appView {
	return s.history(context.Background(), q.Get("path"), nil)
}

// history builds Note History: the files the app edited and, for the one
// at path, every edit it applied, side by side.
func (s *Server) history(ctx context.Context, path string, n *notice) appView {
	ed, v, ok := s.editsBase(ctx, "history", n)
	if !ok {
		return v
	}
	files, err := ed.HistoryFiles(ctx)
	if err != nil {
		s.log.Error("read note history", "err", err)
		v.Edits.Notice = errorNotice("Não foi possível ler o histórico.")
		v.status = http.StatusInternalServerError
		return v
	}
	v.Edits.HistoryFiles = files
	if path == "" && len(files) > 0 {
		path = files[0].Path
	}
	if path == "" {
		return v
	}
	v.Edits.HistoryPath = path
	entries, err := ed.History(ctx, path)
	if err != nil {
		s.log.Error("read note history", "path", path, "err", err)
		v.Edits.Notice = errorNotice("Não foi possível ler o histórico de %s.", path)
		return v
	}
	for _, e := range entries {
		removed, added := e.Patch.Stats()
		e.Reason = editReason(e.Kind, e.Reason)
		v.Edits.History = append(v.Edits.History, historyItem{
			HistoryEntry: e, KindLabel: kindLabel(e.Kind), When: e.At.Local().Format("02/01/2006 15:04"),
			Rows: noteedit.SideBySide(e.Patch), Removed: removed, Added: added,
			CanRevert: e.RevertedBy == "",
		})
	}
	return v
}

func (s *Server) handleRevert(w http.ResponseWriter, r *http.Request) {
	ed := s.editor()
	id, path := r.FormValue("id"), r.FormValue("path")
	if ed == nil {
		s.show(w, r, s.history(r.Context(), path, nil))
		return
	}
	rev, err := ed.RevertEdit(r.Context(), id)
	switch {
	case errors.Is(err, workspace.ErrAlreadyReverted):
		s.show(w, r, s.history(r.Context(), path, infoNotice("Esta edição já foi desfeita.")))
	case err != nil:
		s.log.Error("revert note edit", "id", id, "err", err)
		s.show(w, r, s.history(r.Context(), path, errorNotice("Não foi possível desfazer: %v", err)))
	case rev.Conflict:
		w.Header().Set("HX-Push-Url", "/edits/conflicts?"+url.Values{"id": {rev.RevertID}}.Encode())
		s.show(w, r, s.conflicts(r.Context(), rev.RevertID,
			infoNotice("Você mudou as mesmas linhas depois desta edição. Escolha, trecho a trecho, o que fica.")))
	default:
		s.refreshAfterEdits(r.Context(), map[string]string{path: rev.Hash})
		s.show(w, r, s.history(r.Context(), path, infoNotice("Edição desfeita na nota.")))
	}
}

// handleFlagClaim proposes a correction for a Claim the user flagged as
// wrong ("A nota está errada aqui").
func (s *Server) handleFlagClaim(w http.ResponseWriter, r *http.Request) {
	path := r.FormValue("path")
	ed := s.editor()
	var msg *notice
	if ed == nil {
		msg = infoNotice("As correções não estão disponíveis neste modo.")
	} else {
		_, err := ed.FlagClaim(r.Context(), r.FormValue("claim"), r.FormValue("comment"))
		msg = flagNotice(err)
		if err != nil && msg.Level == "error" {
			s.log.Warn("propose correction", "claim", r.FormValue("claim"), "err", err)
		}
	}
	v, status := s.claimsFor(r.Context(), path)
	v.Flag = msg
	s.render(w, okForHTMX(r, status), "claimsFlagged", flaggedView{Claims: v, Badge: s.oobBadge(r.Context())})
}

type flaggedView struct {
	Claims *claimsView
	Badge  *editBadge
}

func (s *Server) oobBadge(ctx context.Context) *editBadge {
	b := s.editBadge(ctx)
	if b != nil {
		b.OOB = true
	}
	return b
}

func flagNotice(err error) *notice {
	switch {
	case err == nil:
		return infoNotice("Correção proposta. Ela espera por você na Revisão de mudanças.")
	case errors.Is(err, noteedit.ErrNoCorrection):
		return infoNotice("O modelo não encontrou o que corrigir neste trecho. Explique no comentário o que está errado e tente de novo.")
	case errors.Is(err, noteedit.ErrNoteChanged):
		return infoNotice("A nota mudou desde que esta Claim foi extraída. Aplique o Scan e espere a nova extração.")
	case errors.Is(err, workspace.ErrUnknownClaim), errors.Is(err, workspace.ErrClaimRetired):
		return infoNotice("Esta Claim não está mais ativa.")
	default:
		return errorNotice("%s", describeLLMError(err))
	}
}

func historyHref(path string) string { return "/history?" + url.Values{"path": {path}}.Encode() }

func conflictHref(id string) string { return "/edits/conflicts?" + url.Values{"id": {id}}.Encode() }
