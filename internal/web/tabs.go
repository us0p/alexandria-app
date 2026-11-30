package web

import (
	"net/http"
)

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
