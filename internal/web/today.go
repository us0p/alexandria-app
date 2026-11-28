package web

import (
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"

	"github.com/us0p/alexandria-app/internal/library"
)

// notice is a one-off message shown at the top of a screen.
type notice struct {
	Level string // "info" or "error"
	Text  string
}

func infoNotice(format string, args ...any) *notice {
	return &notice{Level: "info", Text: fmt.Sprintf(format, args...)}
}

func errorNotice(format string, args ...any) *notice {
	return &notice{Level: "error", Text: fmt.Sprintf(format, args...)}
}

// todayView is the opening screen.
type todayView struct {
	Notice  *notice
	Picker  bool // the native folder dialog is available
	Library *librarySummary
	Pending *pendingView
}

type librarySummary struct {
	Root     string
	Notes    int
	Topics   int
	Gaps     int
	Warnings int
}

// pendingView is the Scan diff summary shown before "Aplicar".
type pendingView struct {
	Root  string
	First bool // the first Scan of this folder
	Diff  library.Diff
}

func (s *Server) todayPage(url.Values) appView {
	return s.today(nil)
}

func (s *Server) today(n *notice) appView {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := todayView{Notice: n, Picker: s.picker != nil}
	if s.current != nil {
		lib := s.current.lib
		v.Library = &librarySummary{
			Root:     s.current.root,
			Notes:    lib.Len(),
			Topics:   len(lib.Topics()),
			Gaps:     len(lib.KnowledgeGaps()),
			Warnings: len(lib.Warnings()),
		}
	}
	if s.pending != nil {
		v.Pending = &pendingView{
			Root:  s.pending.root,
			First: s.current == nil || s.current.root != s.pending.root,
			Diff:  s.pending.result.Diff,
		}
	}
	return appView{Open: s.current != nil, Screen: "today", Today: &v}
}

func (s *Server) handlePick(w http.ResponseWriter, r *http.Request) {
	if s.picker == nil {
		s.show(w, r, s.today(errorNotice("O seletor de pastas não está disponível neste modo. Abra a Library com --library <pasta>.")))
		return
	}
	root, err := s.picker.PickFolder(r.Context())
	switch {
	case err != nil:
		s.log.Error("pick folder", "err", err)
		s.show(w, r, s.today(errorNotice("Não foi possível abrir o seletor de pastas: %v", err)))
		return
	case root == "":
		s.show(w, r, s.today(infoNotice("Nenhuma pasta escolhida.")))
		return
	}
	s.show(w, r, s.today(s.scan(root)))
}

func (s *Server) handleRescan(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	cur := s.current
	s.mu.Unlock()
	if cur == nil {
		s.show(w, r, s.today(infoNotice("Escolha a pasta da Library antes de verificar mudanças.")))
		return
	}
	s.show(w, r, s.today(s.scan(cur.root)))
}

// scan runs a Scan of root against the open Library (when it is the same
// folder) and keeps the result pending. The notice explains the outcome when
// there is nothing to apply.
func (s *Server) scan(root string) *notice {
	s.mu.Lock()
	prev := library.Snapshot{}
	if s.current != nil && s.current.root == root {
		prev = s.current.snapshot
	}
	s.mu.Unlock()

	fsys, res, err := s.scanFolder(root, prev)
	if err != nil {
		s.log.Error("scan library", "root", root, "err", err)
		return errorNotice("Não foi possível ler a pasta %s: %s.", root, describeFSError(err))
	}
	if len(res.Snapshot.Notes) == 0 && len(prev.Notes) == 0 {
		return infoNotice("Nenhuma nota encontrada em %s. A Library precisa ter arquivos .md.", root)
	}
	if res.Diff.Empty() {
		// No Note changed, so there is nothing to review; keep the new
		// Snapshot anyway, for its refreshed file times and Unreadable list.
		s.mu.Lock()
		if s.current != nil && s.current.root == root {
			s.commit(root, fsys, res.Snapshot)
		}
		s.pending = nil
		s.mu.Unlock()
		return infoNotice("Nenhuma mudança desde o último Scan.")
	}
	s.mu.Lock()
	s.pending = &pendingScan{root: root, fsys: fsys, result: res}
	s.mu.Unlock()
	return nil
}

func (s *Server) scanFolder(root string, prev library.Snapshot) (fs.FS, library.ScanResult, error) {
	fsys, err := s.open(root)
	if err != nil {
		return nil, library.ScanResult{}, err
	}
	res, err := library.Scan(fsys, prev)
	if err != nil {
		return nil, library.ScanResult{}, err
	}
	return fsys, res, nil
}

func (s *Server) handleApply(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	p := s.pending
	if p != nil {
		s.commit(p.root, p.fsys, p.result.Snapshot)
	}
	s.mu.Unlock()
	if p == nil {
		s.show(w, r, s.today(infoNotice("Não há Scan pendente para aplicar.")))
		return
	}
	w.Header().Set("HX-Push-Url", "/notes")
	s.show(w, r, s.notesPage(nil))
}

func (s *Server) handleDiscard(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.pending = nil
	s.mu.Unlock()
	s.show(w, r, s.today(nil))
}

// commit makes snap the open Library. The caller holds s.mu.
func (s *Server) commit(root string, fsys fs.FS, snap library.Snapshot) {
	s.current = &openLibrary{root: root, fsys: fsys, snapshot: snap, lib: library.New(snap)}
	s.pending = nil
}

// ErrEmptyLibrary is returned by OpenLibrary for a folder with no Notes.
var ErrEmptyLibrary = errors.New("library has no notes")

// OpenLibrary scans the folder at root and applies the Scan at once, without
// showing the diff. It backs the --library flag.
func (s *Server) OpenLibrary(root string) error {
	fsys, res, err := s.scanFolder(root, library.Snapshot{})
	if err != nil {
		return err
	}
	if len(res.Snapshot.Notes) == 0 {
		return fmt.Errorf("%s: %w", root, ErrEmptyLibrary)
	}
	s.mu.Lock()
	s.commit(root, fsys, res.Snapshot)
	s.mu.Unlock()
	return nil
}

// describeFSError says in Portuguese why a folder could not be read.
func describeFSError(err error) string {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "a pasta não existe"
	case errors.Is(err, fs.ErrPermission):
		return "sem permissão de leitura"
	case errors.Is(err, errNotAFolder):
		return "não é uma pasta"
	default:
		return err.Error()
	}
}
