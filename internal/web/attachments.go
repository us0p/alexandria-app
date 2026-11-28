package web

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/url"

	"github.com/us0p/alexandria-app/internal/library"
)

// filesPrefix is where the open Library's attachments are served.
const filesPrefix = "/library/files/"

// fileHref is the URL of the attachment at path (relative to the Library root).
func fileHref(path string) string {
	return filesPrefix + (&url.URL{Path: path}).EscapedPath()
}

// handleFile serves an image or PDF from the open Library, read-only, so the
// reader can show it. It serves only regular files inside the Library root
// (the FolderOpener rejects ".." and symlinks that escape it), never from a
// hidden folder, and only the types library.AttachmentType allows.
func (s *Server) handleFile(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	cur := s.current
	s.mu.Unlock()
	if cur == nil {
		http.Error(w, "Nenhuma Library aberta.", http.StatusNotFound)
		return
	}
	p := r.PathValue("path")
	if !fs.ValidPath(p) || p == "." {
		http.Error(w, "Caminho inválido.", http.StatusBadRequest)
		return
	}
	if library.Hidden(p) {
		http.NotFound(w, r)
		return
	}
	contentType, ok := library.AttachmentType(p)
	if !ok {
		http.Error(w, "Tipo de arquivo não permitido.", http.StatusForbidden)
		return
	}
	f, err := cur.fsys.Open(p)
	if err != nil {
		s.fileError(w, r, p, err)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		s.fileError(w, r, p, err)
		return
	}
	if !info.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	content, ok := f.(io.ReadSeeker)
	if !ok {
		data, err := io.ReadAll(f)
		if err != nil {
			s.fileError(w, r, p, err)
			return
		}
		content = bytes.NewReader(data)
	}

	h := w.Header()
	h.Set("Content-Type", contentType)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-cache")
	if contentType == "image/svg+xml" {
		// An SVG opened on its own is a document: never let it run script.
		h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	}
	http.ServeContent(w, r, info.Name(), info.ModTime(), content)
}

func (s *Server) fileError(w http.ResponseWriter, r *http.Request, p string, err error) {
	if errors.Is(err, fs.ErrNotExist) {
		http.NotFound(w, r)
		return
	}
	s.log.Warn("serve library file", "path", p, "err", err)
	http.Error(w, "Não foi possível ler o arquivo.", http.StatusNotFound)
}
