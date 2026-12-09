package web

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/us0p/alexandria-app/internal/workspace"
)

// RewriteWatcher reports the progress of the background rewrite of reported
// Questions. *workspace.Workspace satisfies it; without it the page shows no
// rewrite toasts.
type RewriteWatcher interface {
	RewriteProgress(ctx context.Context, since int) (workspace.RewriteProgress, error)
}

func (s *Server) rewriteWatcher() RewriteWatcher {
	w, _ := s.currentWorkspace().(RewriteWatcher)
	return w
}

// rewriteCursor is the outcome cursor to hand to announceRewrite, read
// before the action that may queue a rewrite.
func (s *Server) rewriteCursor(ctx context.Context) int {
	rw := s.rewriteWatcher()
	if rw == nil {
		return 0
	}
	p, err := rw.RewriteProgress(ctx, 0)
	if err != nil {
		return 0
	}
	return p.Seq
}

// announceRewrite tells the page (HX-Trigger alexRewriteQueued, handled by
// rewrites.js) to follow the rewrite when the action just done started one
// that is running or already ended since the cursor.
func (s *Server) announceRewrite(w http.ResponseWriter, r *http.Request, since int) {
	rw := s.rewriteWatcher()
	if rw == nil {
		return
	}
	p, err := rw.RewriteProgress(r.Context(), since)
	if err != nil || (!p.Running && p.Done+p.Failed == 0) {
		return
	}
	w.Header().Set("HX-Trigger", `{"alexRewriteQueued":{"since":`+strconv.Itoa(since)+`}}`)
}

// rewriteStatus is the JSON rewrites.js polls.
type rewriteStatus struct {
	Pending int  `json:"pending"`
	Running bool `json:"running"`
	Seq     int  `json:"seq"`
	Done    int  `json:"done"`
	Failed  int  `json:"failed"`
}

// handleRewriteStatus answers GET /rewrites/status?since=N with the rewrite
// job's state and how many rewrites finished or failed after outcome N.
func (s *Server) handleRewriteStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	st := rewriteStatus{}
	if rw := s.rewriteWatcher(); rw != nil {
		since, _ := strconv.Atoi(r.URL.Query().Get("since"))
		p, err := rw.RewriteProgress(r.Context(), max(since, 0))
		if err != nil {
			s.log.Error("rewrite status", "err", err)
			http.Error(w, "rewrite status", http.StatusInternalServerError)
			return
		}
		st = rewriteStatus{Pending: p.Pending, Running: p.Running, Seq: p.Seq, Done: p.Done, Failed: p.Failed}
	}
	_ = json.NewEncoder(w).Encode(st)
}
