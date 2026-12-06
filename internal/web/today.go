package web

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"

	"github.com/us0p/alexandria-app/internal/eventlog"
	"github.com/us0p/alexandria-app/internal/library"
)

// notice is a one-off message shown at the top of a screen.
type notice struct {
	Level string // "info" or "error"
	Text  string
	// Href and HrefText add a link after the text, when both are set.
	Href, HrefText string
}

// todayView is the opening screen.
type todayView struct {
	Notice   *notice
	Picker   bool // the native folder dialog is available
	Library  *librarySummary
	Pending  *pendingView
	Progress *progressView
	Review   *dashboardReview
	Economy  *dashboardEconomy
	// Reread is the "Para reler" column.
	Reread *rereadView
}

type librarySummary struct {
	Root     string
	Notes    int
	Topics   int
	Gaps     int
	Warnings int
	// Doubts counts the open Doubts.
	Doubts int
}

// pendingView is the Scan diff summary shown before "Aplicar".
type pendingView struct {
	Root  string
	First bool // the first Scan of this folder
	Diff  library.Diff
}

func (s *Server) todayPage(url.Values) appView {
	if s.firstRunPending() {
		return s.welcome(stepLanguage, nil, "")
	}
	return s.today(nil)
}

func (s *Server) today(n *notice) appView { return s.todayWith(n, nil) }

// todayWith is Hoje with the Focus picker or the Focus Session setup open
// on the Daily Review card.
func (s *Server) todayWith(n *notice, panel *focusPanel) appView {
	progress := s.progress(context.Background())
	daily := s.dashboardReview(context.Background())
	if daily != nil && daily.Problem == "" {
		daily.Focus = s.focusCardFor(context.Background(), panel)
	}
	econ := s.dashboardEconomy(context.Background())
	reread := s.rereadColumn(context.Background(), todayDay(daily))
	doubts := s.doubtOpenCount(context.Background())
	s.mu.Lock()
	defer s.mu.Unlock()
	if n == nil {
		n = s.startup
	}
	v := todayView{Notice: n, Picker: s.picker != nil, Progress: progress, Review: daily, Economy: econ, Reread: reread}
	if s.current != nil {
		lib := s.current.lib
		v.Library = &librarySummary{
			Root:     s.current.root,
			Notes:    lib.Len(),
			Topics:   len(lib.Topics()),
			Gaps:     len(lib.KnowledgeGaps()),
			Warnings: len(lib.Warnings()),
			Doubts:   doubts,
		}
	}
	if s.pending != nil {
		v.Pending = &pendingView{
			Root:  s.pending.root,
			First: s.pending.first,
			Diff:  s.pending.result.Diff,
		}
	}
	return appView{Open: s.current != nil, Screen: "today", Today: &v}
}

func (s *Server) handlePick(w http.ResponseWriter, r *http.Request) {
	if s.picker == nil {
		s.show(w, r, s.today(s.fail("today.no_picker")))
		return
	}
	root, err := s.picker.PickFolder(r.Context())
	switch {
	case err != nil:
		s.log.Error("pick folder", "err", err)
		s.show(w, r, s.today(s.fail("today.picker_error", "err", err)))
		return
	case root == "":
		s.show(w, r, s.today(s.info("today.no_folder")))
		return
	}
	s.show(w, r, s.today(s.scan(r.Context(), root)))
}

func (s *Server) handleRescan(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	cur := s.current
	s.mu.Unlock()
	if cur == nil {
		s.show(w, r, s.today(s.info("today.pick_before_scan")))
		return
	}
	s.show(w, r, s.today(s.scan(r.Context(), cur.root)))
}

// readFolderError wraps a failure to read the Library folder.
type readFolderError struct{ err error }

func (e readFolderError) Error() string { return e.err.Error() }
func (e readFolderError) Unwrap() error { return e.err }

// openWorkspaceError wraps a failure to open the Library's saved state.
type openWorkspaceError struct{ err error }

func (e openWorkspaceError) Error() string { return "open library state: " + e.err.Error() }
func (e openWorkspaceError) Unwrap() error { return e.err }

// scan runs a Scan of root and explains the outcome as a notice, or returns
// nil when a diff is waiting for "Aplicar".
func (s *Server) scan(ctx context.Context, root string) *notice {
	changed, err := s.runScan(ctx, root)
	if err != nil {
		return s.scanNotice(root, err)
	}
	if !changed {
		return s.info("today.no_changes")
	}
	return nil
}

// scanNotice explains why root could not be scanned.
func (s *Server) scanNotice(root string, err error) *notice {
	var rf readFolderError
	switch {
	case errors.Is(err, eventlog.ErrLibraryInUse):
		return s.fail("scan.in_use")
	case errors.Is(err, ErrEmptyLibrary):
		return s.info("scan.empty", "root", root)
	case errors.As(err, &rf):
		s.log.Error("scan library", "root", root, "err", err)
		return s.fail("scan.read_error", "root", root, "reason", s.describeFSError(err))
	default:
		s.log.Error("open library", "root", root, "err", err)
		return s.fail("scan.open_error", "root", root, "err", err)
	}
}

// runScan scans root against its last applied Scan. The Library's saved
// state is opened first if it is not open yet; a Library with saved state
// becomes the open one at once, so it can be browsed while its diff waits.
// changed is false when there is nothing to apply.
func (s *Server) runScan(ctx context.Context, root string) (changed bool, err error) {
	fsys, err := s.open(root)
	if err != nil {
		return false, readFolderError{err}
	}
	ws := s.workspaceFor(root)
	var res library.ScanResult
	if ws == nil {
		// Read the folder before opening its state, so a wrong folder gets
		// no .alexandria/ written into it.
		first, err := library.Scan(fsys, library.Snapshot{})
		if err != nil {
			return false, readFolderError{err}
		}
		if len(first.Snapshot.Notes) == 0 {
			return false, fmt.Errorf("%s: %w", root, ErrEmptyLibrary)
		}
		if ws, err = s.workspaces(ctx, root); err != nil {
			return false, openWorkspaceError{err}
		}
		res = first
		if prev, has := ws.Applied(); has {
			if res, err = library.Scan(fsys, prev); err != nil {
				_ = ws.Close()
				return false, readFolderError{err}
			}
		}
	} else {
		prev, _ := ws.Applied()
		if res, err = library.Scan(fsys, prev); err != nil {
			return false, readFolderError{err}
		}
		if len(res.Snapshot.Notes) == 0 && len(prev.Notes) == 0 {
			return false, fmt.Errorf("%s: %w", root, ErrEmptyLibrary)
		}
	}

	_, has := ws.Applied()
	snap, err := ws.Observe(res)
	if err != nil {
		s.log.Warn("keep scan snapshot", "root", root, "err", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	old := []Workspace{ws}
	if s.current != nil {
		old = append(old, s.current.ws)
	}
	if s.pending != nil {
		old = append(old, s.pending.ws)
	}
	defer func() { s.closeUnused(old...) }()
	if has {
		s.setCurrent(root, fsys, snap, ws)
	}
	if res.Diff.Empty() {
		s.pending = nil
		return false, nil
	}
	s.pending = &pendingScan{root: root, fsys: fsys, result: res, ws: ws, first: !has}
	return true, nil
}

// workspaceFor returns the open workspace of root, if any.
func (s *Server) workspaceFor(root string) Workspace {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case s.current != nil && s.current.root == root:
		return s.current.ws
	case s.pending != nil && s.pending.root == root:
		return s.pending.ws
	}
	return nil
}

// closeUnused closes the workspaces that neither the open Library nor the
// pending Scan uses any more. The caller holds s.mu.
func (s *Server) closeUnused(wss ...Workspace) {
	seen := map[Workspace]bool{}
	for _, ws := range wss {
		if ws == nil || seen[ws] {
			continue
		}
		seen[ws] = true
		if (s.current != nil && s.current.ws == ws) || (s.pending != nil && s.pending.ws == ws) {
			continue
		}
		if err := ws.Close(); err != nil {
			s.log.Warn("close library", "err", err)
		}
	}
}

func (s *Server) handleApply(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	p := s.pending
	s.mu.Unlock()
	if p == nil {
		s.show(w, r, s.today(s.info("today.nothing_pending")))
		return
	}
	if err := s.apply(r.Context(), p); err != nil {
		s.log.Error("apply scan", "root", p.root, "err", err)
		s.show(w, r, s.today(s.fail("today.apply_error", "err", err)))
		return
	}
	w.Header().Set("HX-Push-Url", "/notes")
	s.show(w, r, s.notesPage(nil))
}

func (s *Server) handleDiscard(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	if p := s.pending; p != nil {
		s.pending = nil
		s.closeUnused(p.ws)
	}
	s.mu.Unlock()
	s.show(w, r, s.today(nil))
}

// setCurrent makes snap the open Library. The caller holds s.mu and closes
// the workspace it replaces with closeUnused.
func (s *Server) setCurrent(root string, fsys fs.FS, snap library.Snapshot, ws Workspace) {
	s.current = &openLibrary{root: root, fsys: fsys, snapshot: snap, lib: library.New(snap), ws: ws}
	s.startup = nil
	s.refreshLanguage(context.Background(), ws)
	s.onOpen(root)
}

// ErrEmptyLibrary is returned by OpenLibrary for a folder with no Notes.
var ErrEmptyLibrary = errors.New("library has no notes")

// OpenLibrary opens the Library at root on startup. The first time, its Scan
// is applied at once, without showing the diff. After that, the Library
// opens as of its last applied Scan and any change since then waits on the
// opening screen for "Aplicar". When it fails, the opening screen explains
// why.
func (s *Server) OpenLibrary(root string) error {
	ctx := context.Background()
	_, err := s.runScan(ctx, root)
	if err != nil {
		s.mu.Lock()
		s.startup = s.scanNotice(root, err)
		s.mu.Unlock()
		return err
	}
	s.mu.Lock()
	p := s.pending
	s.mu.Unlock()
	if p == nil || !p.first {
		return nil
	}
	if err := s.apply(ctx, p); err != nil {
		return fmt.Errorf("apply first scan: %w", err)
	}
	return nil
}

// apply records the pending Scan p and makes it the open Library.
func (s *Server) apply(ctx context.Context, p *pendingScan) error {
	if err := p.ws.ApplyScan(ctx, p.result); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	old := s.current
	s.setCurrent(p.root, p.fsys, p.result.Snapshot, p.ws)
	if s.pending == p {
		s.pending = nil
	}
	if old != nil {
		s.closeUnused(old.ws)
	}
	return nil
}

// Close releases the open Libraries.
func (s *Server) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var wss []Workspace
	if s.current != nil {
		wss = append(wss, s.current.ws)
	}
	if s.pending != nil {
		wss = append(wss, s.pending.ws)
	}
	s.current, s.pending = nil, nil
	s.closeUnused(wss...)
	return nil
}

// describeFSError says why a folder could not be read.
func (s *Server) describeFSError(err error) string {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return s.t("scan.reason_missing")
	case errors.Is(err, fs.ErrPermission):
		return s.t("scan.reason_permission")
	case errors.Is(err, errNotAFolder):
		return s.t("scan.reason_not_folder")
	default:
		return err.Error()
	}
}
