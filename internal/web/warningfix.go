package web

import (
	"errors"
	"io/fs"
	"net/http"
	"strings"

	"github.com/us0p/alexandria-app/internal/library"
	"github.com/us0p/alexandria-app/internal/noteedit"
	"github.com/us0p/alexandria-app/internal/workspace"
)

// fixedView is the Avisos list after a fix was asked for, with the edit
// badge swapped out of band.
type fixedView struct {
	Browse *browseView
	Badge  *editBadge
}

// showFixed renders the Warnings list with the result of a fix.
func (s *Server) showFixed(w http.ResponseWriter, r *http.Request, n *notice) {
	v := s.warningsPage(nil)
	if v.Browse == nil {
		s.show(w, r, v)
		return
	}
	v.Browse.Selected = r.FormValue("sel")
	v.Browse.ListNotice = n
	s.render(w, http.StatusOK, "warningFixed", fixedView{Browse: v.Browse, Badge: s.oobBadge(r.Context())})
}

func (s *Server) handleWarningFix(w http.ResponseWriter, r *http.Request) {
	path, code := r.FormValue("path"), library.WarningCode(r.FormValue("code"))
	var n *notice
	if ed := s.editor(); ed == nil {
		n = s.info("edits.unavailable")
	} else {
		_, err := ed.SuggestWarningFix(r.Context(), path, code)
		n = s.fixNotice(err, path)
	}
	s.showFixed(w, r, n)
}

func (s *Server) handleWarningFixAll(w http.ResponseWriter, r *http.Request) {
	code := library.WarningCode(r.FormValue("code"))
	var n *notice
	if ed := s.editor(); ed == nil {
		n = s.info("edits.unavailable")
	} else {
		b, err := ed.SuggestWarningFixes(r.Context(), code)
		n = s.batchNotice(b, err)
	}
	s.showFixed(w, r, n)
}

func (s *Server) fixNotice(err error, path string) *notice {
	switch {
	case err == nil:
		return s.info("fix.proposed", "path", path)
	case errors.Is(err, workspace.ErrAlreadyPending):
		return s.info("fix.already_pending", "path", path)
	case errors.Is(err, workspace.ErrKeepsID):
		return s.info("fix.keeps_id")
	case errors.Is(err, workspace.ErrWarningGone), errors.Is(err, noteedit.ErrWarningGone), errors.Is(err, noteedit.ErrHasID):
		return s.info("fix.gone")
	case errors.Is(err, workspace.ErrNoFix):
		return s.info("fix.no_fix")
	case errors.Is(err, noteedit.ErrNoFix):
		return s.info("fix.no_change")
	case errors.Is(err, noteedit.ErrCannotRepair):
		return s.info("fix.cannot_repair")
	case errors.Is(err, noteedit.ErrInvalidFrontmatter):
		return s.info("fix.frontmatter_first")
	case errors.Is(err, noteedit.ErrUnsafe):
		return s.info("fix.unsafe")
	case errors.Is(err, fs.ErrNotExist):
		return s.info("fix.gone")
	}
	s.log.Warn("suggest warning fix", "path", path, "err", err)
	return &notice{Level: "error", Text: s.describeLLMError(err)}
}

func (s *Server) batchNotice(b workspace.FixBatch, err error) *notice {
	var parts []string
	if b.Proposed > 0 {
		parts = append(parts, s.t("fix.batch_proposed", "count", b.Proposed))
	}
	if b.AlreadyPending > 0 {
		parts = append(parts, s.t("fix.batch_pending", "count", b.AlreadyPending))
	}
	if b.Skipped > 0 {
		parts = append(parts, s.t("fix.batch_skipped", "count", b.Skipped))
	}
	joined := strings.Join(parts, "; ")
	switch {
	case errors.Is(err, workspace.ErrNoFix):
		return s.info("fix.no_fix")
	case err != nil:
		s.log.Warn("suggest warning fixes", "err", err)
		text := s.describeLLMError(err)
		if joined != "" {
			text = s.t("fix.batch_error", "parts", joined, "err", text)
		}
		return &notice{Level: "error", Text: text}
	case joined == "":
		return s.info("fix.batch_none")
	}
	return s.info("fix.batch_summary", "parts", joined)
}
