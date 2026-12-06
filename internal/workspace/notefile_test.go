package workspace

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestFileBytesKeepsBOMAndLineEndings(t *testing.T) {
	bom := "\xEF\xBB\xBF"
	tests := []struct {
		name, current, text, want string
	}{
		{"lf stays lf", "a\nb\n", "a\r\nx\r\n", "a\nx\n"},
		{"crlf stays crlf", "a\r\nb\r\n", "a\r\nx\nz", "a\r\nx\r\nz"},
		{"bom kept", bom + "a\n", "x\ny", bom + "x\ny"},
		{"bom and crlf kept", bom + "a\r\nb", "x\r\ny", bom + "x\r\ny"},
		{"typed bom not doubled", bom + "a\n", "\uFEFFx", bom + "x"},
		{"no bom added", "a\n", "\uFEFFx", "x"},
		{"no line break in the file means lf", "single", "a\r\nb", "a\nb"},
		{"empty text", "a\n", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := string(fileBytes([]byte(tt.current), tt.text)); got != tt.want {
				t.Errorf("fileBytes = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestEditorTextDropsBOMAndCRLF(t *testing.T) {
	if got := editorText([]byte("\xEF\xBB\xBFa\r\nb\r\n")); got != "a\nb\n" {
		t.Errorf("editorText = %q", got)
	}
}

func TestReadAndSaveNoteFile(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "sub", "n.md")
	if err := os.MkdirAll(filepath.Dir(file), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("\xEF\xBB\xBF# T\r\none\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	w := &Workspace{root: root}

	nf, err := w.ReadNoteFile(t.Context(), "sub/n.md")
	if err != nil || nf.Text != "# T\none\n" {
		t.Fatalf("ReadNoteFile = %+v, %v", nf, err)
	}
	saved, err := w.SaveNoteFile(t.Context(), "sub/n.md", "# T\r\ntwo\r\n", nf.Version)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(file)
	if string(got) != "\xEF\xBB\xBF# T\r\ntwo\r\n" {
		t.Errorf("file = %q", got)
	}
	if saved.Version == nf.Version || saved.Text != "# T\ntwo\n" {
		t.Errorf("saved = %+v", saved)
	}

	// The old version is stale now.
	_, err = w.SaveNoteFile(t.Context(), "sub/n.md", "x", nf.Version)
	if !errors.Is(err, ErrFileChanged) {
		t.Errorf("stale save error = %v, want ErrFileChanged", err)
	}
	got, _ = os.ReadFile(file)
	if string(got) != "\xEF\xBB\xBF# T\r\ntwo\r\n" {
		t.Errorf("file changed by a refused save: %q", got)
	}
}

func TestNoteFileRefusesPathsOutsideTheLibrary(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "lib")
	if err := os.Mkdir(root, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "secret.md"), []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(base, "secret.md"), filepath.Join(root, "link.md")); err != nil {
		t.Fatal(err)
	}
	w := &Workspace{root: root}
	for _, p := range []string{"../secret.md", "/etc/passwd.md", "link.md", "a/../../secret.md"} {
		if _, err := w.ReadNoteFile(t.Context(), p); err == nil {
			t.Errorf("ReadNoteFile(%q) succeeded", p)
		}
		if _, err := w.SaveNoteFile(t.Context(), p, "x", "v"); err == nil {
			t.Errorf("SaveNoteFile(%q) succeeded", p)
		}
	}
	for _, p := range []string{"", "notes.txt", "x"} {
		if _, err := w.ReadNoteFile(t.Context(), p); !errors.Is(err, ErrNotANote) {
			t.Errorf("ReadNoteFile(%q) = %v, want ErrNotANote", p, err)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(base, "secret.md")); string(b) != "secret" {
		t.Error("the file outside the Library changed")
	}
}
