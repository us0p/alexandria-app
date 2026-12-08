package web

import (
	"context"
	"errors"
	"net/http"
	"net/url"

	"github.com/us0p/alexandria-app/internal/claims"
	"github.com/us0p/alexandria-app/internal/llm"
	"github.com/us0p/alexandria-app/internal/workspace"
)

// claimsView is the Claims of one Note, shown in the reader pane.
type claimsView struct {
	Path        string
	Status      workspace.Status
	StatusLabel string
	Claims      []claims.Claim
	Dropped     int
	Tokens      int
	// Problem explains a failure or a pause; ProblemLevel is "error" or
	// "info".
	Problem      string
	ProblemLevel string
	Settings     bool // the problem is fixed in Configurações
	Excluded     bool
	Poll         bool
	Retry        bool
	// Translating: the Claims are shown in their original language while
	// they are translated into the App Language.
	Translating bool
	// CanFlag offers "A nota está errada aqui" on each Claim; Flag is the
	// outcome of the last flag.
	CanFlag bool
	Flag    *notice
}

// statusLabel names the extraction state of a Note.
func (s *Server) statusLabel(st workspace.Status) string {
	return s.t("claims.status." + string(st))
}

func (s *Server) currentWorkspace() Workspace {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.current == nil {
		return nil
	}
	return s.current.ws
}

// claimsFor builds the Claims view of the Note at path.
func (s *Server) claimsFor(ctx context.Context, path string) (*claimsView, int) {
	v := &claimsView{Path: path}
	ws := s.currentWorkspace()
	if ws == nil {
		v.Problem, v.ProblemLevel = s.t("claims.pick_library"), "info"
		return v, http.StatusOK
	}
	x, err := ws.Extraction(ctx, path)
	if errors.Is(err, workspace.ErrUnknownNote) {
		v.Problem, v.ProblemLevel = s.t("claims.not_scanned"), "info"
		return v, http.StatusNotFound
	}
	if err != nil {
		s.log.Error("read extraction", "path", path, "err", err)
		v.Problem, v.ProblemLevel = s.t("claims.read_status_error"), "error"
		return v, http.StatusInternalServerError
	}
	if x.ExcludedByRule {
		v.Problem, v.ProblemLevel = s.t("claims.excluded_by_rule"), "info"
		return v, http.StatusOK
	}
	v.Status, v.StatusLabel = x.Status, s.statusLabel(x.Status)
	v.Excluded = x.Excluded
	switch x.Status {
	case workspace.StatusDone:
		v.Dropped, v.Tokens = x.Dropped, x.Usage.Total
		cs, err := ws.NoteClaims(ctx, path)
		if err != nil {
			s.log.Error("read claims", "path", path, "err", err)
			v.Problem, v.ProblemLevel = s.t("claims.read_error"), "error"
			return v, http.StatusInternalServerError
		}
		v.Claims = cs
		v.CanFlag = s.editor() != nil
		if pendingClaims(cs, s.language()) {
			running, err := s.translateNote(ws, path)
			v.Translating, v.Poll = running, v.Poll || running
			if err != nil && v.Problem == "" {
				v.Problem, v.ProblemLevel = s.describeLLMError(err), "info"
				v.Settings = settingsFixes(err)
			}
		}
	case workspace.StatusFailed:
		v.Problem, v.ProblemLevel, v.Retry = s.describeLLMError(x.Err), "error", true
	case workspace.StatusRunning:
		v.Poll = true
	default:
		switch {
		case x.Excluded:
			v.Problem, v.ProblemLevel = s.t("claims.excluded"), "info"
		case x.Err != nil:
			v.Problem, v.ProblemLevel = s.describeLLMError(x.Err), "info"
			v.Settings = settingsFixes(x.Err)
			v.Poll = !errors.Is(x.Err, workspace.ErrExtractionOff)
		default:
			v.Poll = true
		}
	}
	return v, http.StatusOK
}

// settingsFixes reports whether the user fixes err in Configurações.
func settingsFixes(err error) bool {
	switch llm.KindOf(err) {
	case llm.KindNotConfigured, llm.KindAuth, llm.KindBudget, llm.KindBadRequest:
		return !errors.Is(err, workspace.ErrExtractionOff)
	}
	return false
}

// handleClaimsPanel serves the Claims panel alone, for htmx polling.
func (s *Server) handleClaimsPanel(w http.ResponseWriter, r *http.Request) {
	if !isHTMX(r) {
		// Opened as a document (reload, restored history): show the whole
		// screen, never the bare panel without the top bar.
		http.Redirect(w, r, claimsHref("", r.URL.Query().Get("path")), http.StatusSeeOther)
		return
	}
	v, status := s.claimsFor(r.Context(), r.URL.Query().Get("path"))
	s.render(w, okForHTMX(r, status), "claims", v)
}

func (s *Server) handleRetryClaims(w http.ResponseWriter, r *http.Request) {
	path := r.FormValue("path")
	if ws := s.currentWorkspace(); ws != nil {
		ws.RetryExtraction(path)
	}
	v, status := s.claimsFor(r.Context(), path)
	if v.Status == workspace.StatusFailed {
		// The retry is queued; show it as waiting rather than failed.
		v.Status, v.StatusLabel, v.Problem, v.Retry, v.Poll = workspace.StatusPending, s.statusLabel(workspace.StatusPending), "", false, true
	}
	s.render(w, okForHTMX(r, status), "claims", v)
}

// okForHTMX turns an error status into 200 for htmx, which swaps only 2xx
// responses; the view explains the error itself.
func okForHTMX(r *http.Request, status int) int {
	if isHTMX(r) {
		return http.StatusOK
	}
	return status
}

// progressView is the extraction summary on the opening screen.
type progressView struct {
	workspace.Progress
	Problem  string
	Settings bool
	Poll     bool
}

func (s *Server) progress(ctx context.Context) *progressView {
	ws := s.currentWorkspace()
	if ws == nil {
		return nil
	}
	p, err := ws.ExtractionProgress(ctx)
	if err != nil {
		s.log.Error("read extraction progress", "err", err)
		return nil
	}
	if !p.Enabled {
		return nil
	}
	v := &progressView{Progress: p}
	if p.Paused != nil {
		v.Problem, v.Settings = s.describeLLMError(p.Paused), settingsFixes(p.Paused)
	}
	v.Poll = p.Running != "" || (p.Remaining() > 0 && (p.Paused == nil || !v.Settings))
	return v
}

func (s *Server) handleProgress(w http.ResponseWriter, r *http.Request) {
	s.render(w, http.StatusOK, "claimsProgress", s.progress(r.Context()))
}

func claimsHref(topic, path string) string {
	q := url.Values{"path": {path}, "view": {"claims"}}
	if topic != "" {
		q.Set("topic", topic)
	}
	return "/notes?" + q.Encode()
}

func claimsPanelHref(path string) string { return "/claims?" + url.Values{"path": {path}}.Encode() }
