package web

import (
	"bytes"
	"context"
	"errors"
	"html/template"
	"net/http"
	"net/url"

	"github.com/us0p/alexandria-app/internal/workspace"
)

// The side panel is the column beside the Correction of the Daily Review
// (below it on medium and narrow windows). It holds tabs; each tab is a pane
// of HTML the server renders. This file is the component's API:
//
//	panel := sidePanel{Active: "note", Tabs: []panelTab{ s.notePanelTab(...), ... }}
//	s.renderPanel(w, panel)
//
// A new tab (the conversation, the model's proposed Note change) builds its
// pane with s.paneHTML("template name", data) and appends a panelTab; the
// "sidePanel" template, panel.js and the CSS need no change. The panel is
// requested with hx-get into #side-panel and is not kept when the page moves
// to the next Question (the screen swap removes it).

// sidePanel is the data of the "sidePanel" template.
type sidePanel struct {
	// Active is the Key of the tab that shows first.
	Active string
	Tabs   []panelTab
}

// panelTab is one tab and its pane.
type panelTab struct {
	// Key names the tab in element ids; it is unique in the panel.
	Key   string
	Label string
	// Body is the pane's content, rendered by paneHTML.
	Body template.HTML
}

// NoteFileEditor reads and writes the file of a Note for the editor in the
// side panel (ADR 0009). *workspace.Workspace satisfies it.
type NoteFileEditor interface {
	ReadNoteFile(ctx context.Context, path string) (workspace.NoteFile, error)
	SaveNoteFile(ctx context.Context, path, text, version string) (workspace.NoteFile, error)
}

func (s *Server) noteFileEditor() NoteFileEditor {
	e, _ := s.currentWorkspace().(NoteFileEditor)
	return e
}

func (s *Server) registerSidePanel() {
	s.mux.HandleFunc("GET /review/panel", s.handlePanel)
	s.mux.HandleFunc("GET /review/panel/note", s.handleNotePane)
	s.mux.HandleFunc("POST /review/panel/note", s.handleSaveNote)
}

// paneHTML renders the named template as the body of a tab.
func (s *Server) paneHTML(name string, data any) template.HTML {
	var buf bytes.Buffer
	if err := s.views[s.language()].ExecuteTemplate(&buf, name, data); err != nil {
		s.log.Error("render pane", "pane", name, "err", err)
		return ""
	}
	return template.HTML(buf.String()) //nolint:gosec // the output of an html/template
}

// notePane is the "notePane" template: the editor of one Note's file.
type notePane struct {
	Path    string
	Text    string
	Version string
	Notice  *notice
	// Changed is true when the file changed on disk after the editor loaded
	// it: the text is the user's, unsaved, and "Recarregar" is offered.
	Changed bool
	// Failed hides the editor: the file could not be read.
	Failed bool
	// OOB renders the pane as an out-of-band swap of the open editor
	// (#note-pane), to refresh it from another response.
	OOB bool
	// ReloadHref reloads the file from disk into the editor.
	ReloadHref string
}

func newNotePane(path string) notePane {
	return notePane{Path: path, ReloadHref: "/review/panel/note?" + url.Values{"path": {path}}.Encode()}
}

// notePaneFor loads the file into an editor pane.
func (s *Server) notePaneFor(ctx context.Context, path string) notePane {
	p := newNotePane(path)
	ed := s.noteFileEditor()
	if ed == nil {
		p.Failed, p.Notice = true, s.fail("panel.note_unavailable")
		return p
	}
	f, err := ed.ReadNoteFile(ctx, path)
	if err != nil {
		s.log.Warn("read note for the side panel", "path", path, "err", err)
		p.Failed, p.Notice = true, s.fail("panel.note_unavailable")
		return p
	}
	p.Text, p.Version = f.Text, f.Version
	return p
}

// notePanelTab is the "Nota" tab.
func (s *Server) notePanelTab(p notePane) panelTab {
	return panelTab{Key: "note", Label: s.t("panel.tab_note"), Body: s.paneHTML("notePane", p)}
}

func (s *Server) renderPanel(w http.ResponseWriter, p sidePanel) {
	s.render(w, http.StatusOK, "sidePanel", p)
}

// handlePanel opens the side panel of a Correction: the "Conversa" tab for
// the conversation at ?chat= (a Ref), first, and the "Nota" tab for the Note
// at ?path=. ?tab=chat opens on the conversation ("Conversar"); otherwise the
// Note shows first, as "Editar nota" asks. A panel with neither a Ref nor a
// path is the editor of an empty path, which says it cannot open it.
func (s *Server) handlePanel(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	path, ref := q.Get("path"), q.Get("chat")
	var p sidePanel
	if ref != "" {
		if tab, ok := s.chatTab(r.Context(), ref); ok {
			p.Tabs = append(p.Tabs, tab)
			p.Active = tab.Key
		}
	}
	if path != "" || len(p.Tabs) == 0 {
		note := s.notePanelTab(s.notePaneFor(r.Context(), path))
		p.Tabs = append(p.Tabs, note)
		if q.Get("tab") != "chat" || len(p.Tabs) == 1 {
			p.Active = note.Key
		}
	}
	s.renderPanel(w, p)
}

// handleNotePane reloads the editor from disk ("Recarregar").
func (s *Server) handleNotePane(w http.ResponseWriter, r *http.Request) {
	s.render(w, http.StatusOK, "notePane", s.notePaneFor(r.Context(), r.URL.Query().Get("path")))
}

// handleSaveNote writes the text typed in the editor straight to the Note's
// file, unless the file changed on disk since the editor loaded it. It is
// not a Note Edit: nothing goes to Change Review or Note History.
func (s *Server) handleSaveNote(w http.ResponseWriter, r *http.Request) {
	path, version, text := r.PostFormValue("path"), r.PostFormValue("version"), r.PostFormValue("text")
	p := newNotePane(path)
	p.Text, p.Version = text, version
	ed := s.noteFileEditor()
	if ed == nil {
		p.Failed, p.Notice = true, s.fail("panel.note_unavailable")
		s.render(w, http.StatusOK, "notePane", p)
		return
	}
	saved, err := ed.SaveNoteFile(r.Context(), path, text, version)
	switch {
	case err == nil:
		p.Text, p.Version = saved.Text, saved.Version
		p.Notice = s.info("panel.note_saved")
		// The next Scan picks the change up like any other edit; run it now
		// so the Claims are revalidated and the Note reader shows the text.
		s.refreshAfterEdits(r.Context(), map[string]string{path: saved.Version})
	case errors.Is(err, workspace.ErrFileChanged):
		p.Changed, p.Notice = true, s.fail("panel.note_changed")
	default:
		s.log.Warn("save note from the side panel", "path", path, "err", err)
		p.Notice = s.fail("panel.note_save_error")
	}
	s.render(w, http.StatusOK, "notePane", p)
}
