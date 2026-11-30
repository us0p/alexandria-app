package web

import (
	"net/http"
	"strings"
)

// notePanelPrefix starts the id of the panel of every Note tab (tabs.js
// creates them). htmx sends the id of the request target in HX-Target, so a
// boosted link clicked inside a Note tab is answered with the tab fragment.
const notePanelPrefix = "tabpanel-note-"

// notesOrTab serves GET /notes: the Notes screen, or only the Note fragment
// when the request comes from inside a Note tab.
func (s *Server) notesOrTab(w http.ResponseWriter, r *http.Request) {
	if isHTMX(r) && strings.HasPrefix(r.Header.Get("HX-Target"), notePanelPrefix) {
		s.handleNoteTab(w, r)
		return
	}
	s.page(s.notesPage)(w, r)
}

// handleNoteTab serves the content of a Note tab: the Note reader (with the
// excerpt of ?lines=) and nothing of the app shell. It reuses the Notes
// screen, so the Note is found, rendered and highlighted exactly as there.
func (s *Server) handleNoteTab(w http.ResponseWriter, r *http.Request) {
	v := s.notesPage(r.URL.Query())
	status := v.status
	if status == 0 || isHTMX(r) {
		// htmx swaps only 2xx responses; the fragment explains the error.
		status = http.StatusOK
	}
	b := v.Browse
	if b == nil {
		b = &browseView{}
	}
	s.render(w, status, "noteTab", b)
}
