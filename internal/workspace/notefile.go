package workspace

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path"
	"strings"

	"github.com/us0p/alexandria-app/internal/noteedit"
)

// ErrNotANote is returned for a path that is not a Markdown file.
var ErrNotANote = errors.New("workspace: not a Markdown note")

// bom is the UTF-8 byte order mark some editors put at the start of a file.
var bom = []byte{0xEF, 0xBB, 0xBF}

// NoteFile is a Note's file as the in-app editor shows it. Text has "\n"
// line endings and no byte order mark; Version identifies the bytes on
// disk it was read from, and a save must send it back (ADR 0009).
type NoteFile struct {
	Path    string
	Text    string
	Version string
}

func checkNotePath(rel string) error {
	if rel == "" || !strings.EqualFold(path.Ext(rel), ".md") {
		return fmt.Errorf("%q: %w", rel, ErrNotANote)
	}
	return nil
}

// ReadNoteFile reads the file of the Note at rel for editing. The path goes
// through an os.Root, so ".." and symlinks cannot reach outside the Library.
func (w *Workspace) ReadNoteFile(_ context.Context, rel string) (NoteFile, error) {
	if err := checkNotePath(rel); err != nil {
		return NoteFile{}, err
	}
	raw, err := w.readNote(rel)
	if err != nil {
		return NoteFile{}, err
	}
	return NoteFile{Path: rel, Text: editorText(raw), Version: noteedit.Hash(raw)}, nil
}

// SaveNoteFile writes text, as typed in the editor, over the Note's file.
// This is the user's own edit: it is not a Note Edit and not part of Note
// History (ADR 0009). The file must still be the version the editor loaded,
// otherwise nothing is written and the error wraps ErrFileChanged. The
// file's byte order mark and line endings are kept. The returned NoteFile is
// what is now on disk.
func (w *Workspace) SaveNoteFile(_ context.Context, rel, text, version string) (NoteFile, error) {
	if err := checkNotePath(rel); err != nil {
		return NoteFile{}, err
	}
	w.writeMu.Lock()
	defer w.writeMu.Unlock()
	current, err := w.readNote(rel)
	if err != nil {
		return NoteFile{}, err
	}
	if noteedit.Hash(current) != version {
		return NoteFile{}, fmt.Errorf("%s: %w", rel, ErrFileChanged)
	}
	out := fileBytes(current, text)
	if !bytes.Equal(out, current) {
		if err := w.writeNote(rel, out, version); err != nil {
			return NoteFile{}, err
		}
	}
	return NoteFile{Path: rel, Text: editorText(out), Version: noteedit.Hash(out)}, nil
}

// editorText is a file's text as the editor shows it.
func editorText(raw []byte) string {
	s := string(bytes.TrimPrefix(raw, bom))
	return strings.ReplaceAll(s, "\r\n", "\n")
}

// fileBytes turns the editor's text into the bytes of the file that was
// loaded as current: same BOM, same line endings. Browsers submit a
// textarea with "\r\n", so every ending is normalized first.
func fileBytes(current []byte, text string) []byte {
	text = strings.TrimPrefix(text, "\uFEFF")
	text = strings.ReplaceAll(text, "\r\n", "\n")
	body := bytes.TrimPrefix(current, bom)
	if i := bytes.IndexByte(body, '\n'); i > 0 && body[i-1] == '\r' {
		text = strings.ReplaceAll(text, "\n", "\r\n")
	}
	var out []byte
	if bytes.HasPrefix(current, bom) {
		out = append(out, bom...)
	}
	return append(out, text...)
}
