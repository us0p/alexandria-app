package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"

	"github.com/us0p/alexandria-app/internal/claims"
	"github.com/us0p/alexandria-app/internal/embed"
	"github.com/us0p/alexandria-app/internal/projection"
	"github.com/us0p/alexandria-app/internal/workspace"
)

// Continuity is the part of a Workspace behind the Continuidade and
// Aposentadas screens: Claims recognized across Note edits, renames and
// deletions, and Retired Claims. *workspace.Workspace satisfies it; a
// Workspace without it shows those screens as unavailable.
type Continuity interface {
	Continuity(ctx context.Context) (workspace.ContinuityStatus, error)
	MatchProposals(ctx context.Context) ([]projection.MatchProposal, error)
	ResolveMatches(ctx context.Context, ds []workspace.MatchDecision) (int, error)
	RetiredClaims(ctx context.Context) ([]projection.RetiredClaim, error)
	Purge(ctx context.Context, ids, topics []string) (int, error)
	ReloadModel()
}

// SimilarityModel downloads the similarity model for "Configurações".
type SimilarityModel interface {
	// ModelStatus says whether the model is installed or downloading.
	ModelStatus() ModelStatus
	// DownloadModel starts the download in the background, unless one is
	// running, and calls onDone when it succeeds.
	DownloadModel(onDone func())
}

// ModelStatus is the state of the similarity model on this machine.
type ModelStatus struct {
	Installed   bool
	Downloading bool
	Progress    embed.DownloadProgress
	// Err is why the last download failed, or nil.
	Err error
	// Dir is where the model lives.
	Dir string
	// Bytes is roughly what a download fetches; BundledRuntime says the
	// ONNX Runtime library ships with the app, so it is not part of it.
	Bytes          int64
	BundledRuntime bool
}

func (s *Server) registerContinuity() {
	s.mux.HandleFunc("GET /continuity", s.page(s.continuityPage))
	s.mux.HandleFunc("POST /continuity/resolve", s.handleResolveMatches)
	s.mux.HandleFunc("GET /retired", s.page(s.retiredPage))
	s.mux.HandleFunc("POST /retired/purge", s.handlePurge)
	s.mux.HandleFunc("GET /settings/model", s.handleModelStatus)
	s.mux.HandleFunc("POST /settings/model/download", s.handleDownloadModel)
}

// continuityOf returns the open Library's Continuity, or nil.
func (s *Server) continuityOf() Continuity {
	c, _ := s.currentWorkspace().(Continuity)
	return c
}

// matchBadge counts the matches waiting for the user, for the top bar.
func (s *Server) matchBadge(ctx context.Context) int {
	c := s.continuityOf()
	if c == nil {
		return 0
	}
	st, err := c.Continuity(ctx)
	if err != nil {
		s.log.Error("read continuity", "err", err)
		return 0
	}
	return st.Pending
}

// continuityView is the Continuidade and Aposentadas screens.
type continuityView struct {
	Section   string // "matches" or "retired"
	Notice    *notice
	Available bool
	// ModelNotice explains why matching is off, or is nil.
	ModelNotice *notice
	Working     string
	Pending     int
	Groups      []matchGroup
	Retired     int
	Topics      []retiredTopic
}

// matchGroup is the proposals between one old Note and one new Note.
type matchGroup struct {
	// Key names the group in the form: groupKey of the two paths.
	Key                string
	OldPath, NewPath   string
	OldTitle, NewTitle string
	OldGone            bool
	// SameNote is true when the new Claims come from a new extraction of
	// the old Claims' Note (same path).
	SameNote bool
	Items    []matchItem
}

type matchItem struct {
	NewID, NewText, OldText string
	Percent                 int
	Downgraded              bool
	OldRetired              bool
}

// retiredTopic is the Retired Claims of one Topic.
type retiredTopic struct {
	// Topic is the form value: the Topic, or noTopicValue.
	Topic string
	Label string
	Items []retiredItem
}

type retiredItem struct {
	ID, Text, NotePath, NoteTitle string
	NoteGone                      bool
	Reason, When                  string
	Questions                     []string
}

// noTopicValue stands for Notes without Topics in the purge form.
const noTopicValue = "-"

var retireReasons = map[string]string{
	claims.ReasonNoteRemoved:        "a nota foi apagada",
	claims.ReasonFailedRevalidation: "a nota mudou e não sustenta mais",
	claims.ReasonNoteChanged:        "a nota mudou (regra antiga)",
}

func retireReason(r string) string {
	if l, ok := retireReasons[r]; ok {
		return l
	}
	return r
}

func (s *Server) continuityBase(ctx context.Context, section string, n *notice) (Continuity, appView, bool) {
	s.mu.Lock()
	open := s.current != nil
	s.mu.Unlock()
	if !open {
		return nil, s.today(infoNotice("Escolha a pasta da Library para ver a continuidade das Claims.")), false
	}
	cv := &continuityView{Section: section, Notice: n}
	v := appView{Open: true, Screen: "continuity", Continuity: cv}
	c := s.continuityOf()
	if c == nil {
		cv.Notice = infoNotice("A continuidade das Claims não está disponível neste modo.")
		return nil, v, false
	}
	cv.Available = true
	st, err := c.Continuity(ctx)
	if err != nil {
		s.log.Error("read continuity", "err", err)
	}
	cv.Pending, cv.Working = st.Pending, st.Working
	if !st.ModelReady {
		cv.ModelNotice = infoNotice("Sem o modelo de similaridade, Claims de notas apagadas, renomeadas ou divididas não são reconhecidas e contradições não são procuradas. Baixe o modelo em Configurações.")
	}
	return c, v, true
}

func (s *Server) continuityPage(url.Values) appView {
	return s.continuityScreen(context.Background(), nil)
}

func (s *Server) continuityScreen(ctx context.Context, n *notice) appView {
	c, v, ok := s.continuityBase(ctx, "matches", n)
	if !ok {
		return v
	}
	ps, err := c.MatchProposals(ctx)
	if err != nil {
		s.log.Error("read match proposals", "err", err)
		v.Continuity.Notice = errorNotice("Não foi possível ler as Claims reconhecidas.")
		return v
	}
	v.Continuity.Groups = groupProposals(ps)
	return v
}

// groupKey names the group of a proposal: its old and new Note paths.
func groupKey(p projection.MatchProposal) string { return p.Old.NotePath + "\n" + p.New.NotePath }

func groupProposals(ps []projection.MatchProposal) []matchGroup {
	var out []matchGroup
	index := map[[2]string]int{}
	for _, p := range ps {
		key := [2]string{p.Old.NotePath, p.New.NotePath}
		i, ok := index[key]
		if !ok {
			i = len(out)
			index[key] = i
			out = append(out, matchGroup{
				Key: groupKey(p), OldPath: p.Old.NotePath, NewPath: p.New.NotePath,
				OldTitle: p.OldNote.Title, NewTitle: p.NewNote.Title, OldGone: p.OldNote.Gone,
				SameNote: p.Old.NotePath == p.New.NotePath,
			})
		}
		out[i].Items = append(out[i].Items, matchItem{
			NewID: p.New.ID, NewText: p.New.Text, OldText: p.Old.Text,
			Percent: int(p.Similarity*100 + 0.5), Downgraded: p.Downgraded, OldRetired: p.OldRetired,
		})
	}
	return out
}

// handleResolveMatches records the user's decisions: per Claim ("accept"
// and "reject" hold Claim ids) or for whole groups ("acceptGroup" and
// "rejectGroup" hold groupKey), or for everything
// ("all" = "accept" or "reject").
func (s *Server) handleResolveMatches(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	c := s.continuityOf()
	if c == nil || r.ParseForm() != nil {
		s.show(w, r, s.continuityScreen(ctx, errorNotice("Não foi possível registrar a decisão.")))
		return
	}
	ps, err := c.MatchProposals(ctx)
	if err != nil {
		s.log.Error("read match proposals", "err", err)
		s.show(w, r, s.continuityScreen(ctx, errorNotice("Não foi possível ler as Claims reconhecidas.")))
		return
	}
	accept, reject := r.PostForm["accept"], r.PostForm["reject"]
	acceptGroups, rejectGroups := r.PostForm["acceptGroup"], r.PostForm["rejectGroup"]
	all := r.PostFormValue("all")
	var ds []workspace.MatchDecision
	for _, p := range ps {
		group := groupKey(p)
		switch {
		case slices.Contains(accept, p.New.ID), slices.Contains(acceptGroups, group), all == "accept":
			ds = append(ds, workspace.MatchDecision{ClaimID: p.New.ID, Accept: true})
		case slices.Contains(reject, p.New.ID), slices.Contains(rejectGroups, group), all == "reject":
			ds = append(ds, workspace.MatchDecision{ClaimID: p.New.ID, Accept: false})
		}
	}
	n, err := c.ResolveMatches(ctx, ds)
	if err != nil {
		s.log.Error("resolve matches", "err", err)
		s.show(w, r, s.continuityScreen(ctx, errorNotice("Não foi possível registrar a decisão.")))
		return
	}
	accepted := 0
	for _, d := range ds {
		if d.Accept {
			accepted++
		}
	}
	msg := fmt.Sprintf("%d %s: %d %s, %d %s.", n, plural(n, "decisão registrada", "decisões registradas"),
		accepted, plural(accepted, "restaurada com o histórico", "restauradas com o histórico"), n-accepted, plural(n-accepted, "mantida como nova", "mantidas como novas"))
	if n == 0 {
		msg = "Nenhuma Claim selecionada."
	}
	s.show(w, r, s.continuityScreen(ctx, infoNotice("%s", msg)))
}

func (s *Server) retiredPage(url.Values) appView {
	return s.retiredScreen(context.Background(), nil)
}

func (s *Server) retiredScreen(ctx context.Context, n *notice) appView {
	c, v, ok := s.continuityBase(ctx, "retired", n)
	if !ok {
		return v
	}
	rs, err := c.RetiredClaims(ctx)
	if err != nil {
		s.log.Error("read retired claims", "err", err)
		v.Continuity.Notice = errorNotice("Não foi possível ler as Claims aposentadas.")
		return v
	}
	v.Continuity.Retired = len(rs)
	v.Continuity.Topics = groupRetired(rs)
	return v
}

// groupRetired groups Retired Claims by Topic, alphabetically, with Notes
// without Topics last. A Claim of a Note with several Topics shows under
// each.
func groupRetired(rs []projection.RetiredClaim) []retiredTopic {
	byTopic := map[string][]retiredItem{}
	for _, r := range rs {
		it := retiredItem{
			ID: r.ID, Text: r.Text, NotePath: r.NotePath, NoteTitle: r.Note.Title, NoteGone: r.Note.Gone,
			Reason: retireReason(r.Reason), When: r.At.Local().Format("02/01/2006 15:04"), Questions: r.Questions,
		}
		topics := r.Note.Topics
		if len(topics) == 0 {
			topics = []string{noTopicValue}
		}
		for _, t := range topics {
			byTopic[t] = append(byTopic[t], it)
		}
	}
	out := make([]retiredTopic, 0, len(byTopic))
	for t, items := range byTopic {
		label := t
		if t == noTopicValue {
			label = "Sem tópico"
		}
		out = append(out, retiredTopic{Topic: t, Label: label, Items: items})
	}
	sort.Slice(out, func(i, j int) bool {
		if (out[i].Topic == noTopicValue) != (out[j].Topic == noTopicValue) {
			return out[j].Topic == noTopicValue
		}
		return strings.ToLower(out[i].Label) < strings.ToLower(out[j].Label)
	})
	return out
}

// handlePurge purges the Retired Claims in "claim" and every one of the
// Topics in "topic".
func (s *Server) handlePurge(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	c := s.continuityOf()
	if c == nil || r.ParseForm() != nil {
		s.show(w, r, s.retiredScreen(ctx, errorNotice("Não foi possível apagar.")))
		return
	}
	var topics []string
	for _, t := range r.PostForm["topic"] {
		if t == noTopicValue {
			t = workspace.NoTopic
		}
		topics = append(topics, t)
	}
	n, err := c.Purge(ctx, r.PostForm["claim"], topics)
	if err != nil {
		s.log.Error("purge", "err", err)
		s.show(w, r, s.retiredScreen(ctx, errorNotice("Não foi possível apagar.")))
		return
	}
	msg := fmt.Sprintf("%d %s de vez, com %s.", n, plural(n, "Claim apagada", "Claims apagadas"), plural(n, "suas perguntas", "as suas perguntas"))
	if n == 0 {
		msg = "Nada para apagar."
	}
	s.show(w, r, s.retiredScreen(ctx, infoNotice("%s", msg)))
}

// modelView is the similarity model section of "Configurações".
type modelView struct {
	Available   bool
	Installed   bool
	Downloading bool
	File        string
	Index       int
	Files       int
	Percent     int
	DoneMB      int64
	TotalMB     int64
	Err         string
	Dir         string
	// SizeMB is the download size; BundledRuntime says it leaves out the
	// ONNX Runtime library, which ships with the app.
	SizeMB         int64
	BundledRuntime bool
}

func (s *Server) modelView() *modelView {
	if s.model == nil {
		return &modelView{}
	}
	st := s.model.ModelStatus()
	v := &modelView{
		Available: true, Installed: st.Installed, Downloading: st.Downloading, Dir: st.Dir,
		File: st.Progress.File, Index: st.Progress.Index, Files: st.Progress.Files,
		DoneMB: st.Progress.Done >> 20, TotalMB: st.Progress.Total >> 20,
		SizeMB: (st.Bytes + 1<<19) >> 20, BundledRuntime: st.BundledRuntime,
	}
	if st.Progress.Total > 0 {
		v.Percent = int(st.Progress.Done * 100 / st.Progress.Total)
	}
	if st.Err != nil {
		v.Err = st.Err.Error()
		if errors.Is(st.Err, embed.ErrChecksum) {
			v.Err = "o arquivo baixado não confere com a soma de verificação esperada; nada foi instalado"
		}
	}
	return v
}

func (s *Server) handleModelStatus(w http.ResponseWriter, _ *http.Request) {
	s.render(w, http.StatusOK, "similarityModel", s.modelView())
}

func (s *Server) handleDownloadModel(w http.ResponseWriter, _ *http.Request) {
	if s.model != nil {
		s.model.DownloadModel(func() {
			if c := s.continuityOf(); c != nil {
				c.ReloadModel()
			}
		})
	}
	s.render(w, http.StatusOK, "similarityModel", s.modelView())
}
