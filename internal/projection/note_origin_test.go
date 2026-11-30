package projection_test

import (
	"testing"

	"github.com/us0p/alexandria-app/internal/library"
	"github.com/us0p/alexandria-app/internal/projection"
)

func TestNoteOriginOf(t *testing.T) {
	h := newReviewHarness(t)
	untitled := facts("dir/pilha.md", "h2")
	untitled.Title, untitled.Topics = "", nil
	put(h, library.ScanAppliedKind, library.ScanApplied{Notes: []library.NoteFacts{facts("a.md", "h1"), untitled}})
	tests := []struct {
		name string
		path string
		want projection.NoteOrigin
	}{
		{"title and first topic", "a.md", projection.NoteOrigin{Title: "T a.md", Topic: "go"}},
		{"no title falls back to the file name, no topic", "dir/pilha.md", projection.NoteOrigin{Title: "pilha"}},
		{"unknown note", "gone.md", projection.NoteOrigin{Title: "gone"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := projection.NoteOriginOf(t.Context(), h.db(), tt.path)
			if err != nil || got != tt.want {
				t.Errorf("origin = %+v, %v; want %+v", got, err, tt.want)
			}
		})
	}
}
