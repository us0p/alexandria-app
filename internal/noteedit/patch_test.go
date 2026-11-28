package noteedit

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
)

func numbered(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("line %d\n", i+1)
	}
	return out
}

func TestMakePatchApplyAndReverse(t *testing.T) {
	base := numbered(30)
	edited := append([]string(nil), base...)
	edited[1] = "changed 2\n"
	edited = append(edited[:20], append([]string{"inserted\n"}, edited[20:]...)...)
	edited = edited[:len(edited)-1] // drop the last line
	from, to := JoinLines(base), JoinLines(edited)

	p := MakePatch(from, to)
	if len(p.Hunks) != 3 {
		t.Fatalf("hunks = %d, want 3: %+v", len(p.Hunks), p.Hunks)
	}
	got, err := p.Apply([]byte(from))
	if err != nil || string(got) != to {
		t.Fatalf("Apply = %q, %v", got, err)
	}
	back, err := p.Reverse().Apply([]byte(to))
	if err != nil || string(back) != from {
		t.Fatalf("Reverse().Apply = %q, %v", back, err)
	}
	if _, err := p.Apply([]byte(to)); !errors.Is(err, ErrMismatch) {
		t.Errorf("Apply on the wrong version: err = %v", err)
	}
}

func TestMakePatchKeepsOnlyContext(t *testing.T) {
	base := numbered(100)
	edited := append([]string(nil), base...)
	edited[50] = "x\n"
	p := MakePatch(JoinLines(base), JoinLines(edited))
	if len(p.Hunks) != 1 || len(p.Hunks[0].Lines) != 2+2*ContextLines {
		t.Fatalf("hunk = %+v", p.Hunks)
	}
	if p.Hunks[0].Line != 50-ContextLines {
		t.Errorf("hunk line = %d", p.Hunks[0].Line)
	}
}

func TestMakePatchMergesCloseChanges(t *testing.T) {
	base := numbered(30)
	edited := append([]string(nil), base...)
	edited[10], edited[15] = "a\n", "b\n"
	p := MakePatch(JoinLines(base), JoinLines(edited))
	if len(p.Hunks) != 1 {
		t.Fatalf("hunks = %d, want 1", len(p.Hunks))
	}
}

func TestPatchRandomRoundTrip(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	for range 300 {
		a := make([]string, r.IntN(40))
		for i := range a {
			a[i] = fmt.Sprintf("%d\n", r.IntN(6))
		}
		b := append([]string(nil), a...)
		for range r.IntN(5) {
			switch i := r.IntN(len(b) + 1); r.IntN(3) {
			case 0:
				b = append(b[:i], append([]string{"new\n"}, b[i:]...)...)
			case 1:
				if i < len(b) {
					b = append(b[:i], b[i+1:]...)
				}
			default:
				if i < len(b) {
					b[i] = "chg\n"
				}
			}
		}
		from, to := JoinLines(a), JoinLines(b)
		p := MakePatch(from, to)
		got, err := p.Apply([]byte(from))
		if err != nil || string(got) != to {
			t.Fatalf("Apply(%q -> %q) = %q, %v", from, to, got, err)
		}
		back, err := p.Reverse().Apply([]byte(to))
		if err != nil || string(back) != from {
			t.Fatalf("Reverse(%q -> %q) = %q, %v", from, to, back, err)
		}
		m := MergePatch(p, []byte(from))
		if txt, err := m.Text(); err != nil || txt != to {
			t.Fatalf("MergePatch on From = %q, %v; want %q", txt, err, to)
		}
	}
}

func TestMergePatch(t *testing.T) {
	base := strings.Join([]string{
		"---", "tags: [go]", "---", "# Title", "", "Para one.", "", "Para two.", "", "Para three.", "", "Para four.", "", "End.",
	}, "\n") + "\n"
	app := strings.Replace(base, "Para two.", "Para TWO.", 1)
	p := MakePatch(base, app)

	tests := []struct {
		name      string
		current   string
		want      string
		conflicts int
	}{
		{name: "file unchanged", current: base, want: app},
		{name: "user edited elsewhere", current: strings.Replace(base, "End.", "The end.", 1), want: strings.Replace(app, "End.", "The end.", 1)},
		{name: "user inserted lines above", current: strings.Replace(base, "# Title\n", "# Title\n\nNew intro.\n", 1), want: strings.Replace(app, "# Title\n", "# Title\n\nNew intro.\n", 1)},
		{name: "user made the same change", current: app, want: app},
		{name: "user changed the same line", current: strings.Replace(base, "Para two.", "Para 2.", 1), conflicts: 1},
		{name: "user deleted the line", current: strings.Replace(base, "Para two.\n", "", 1), conflicts: 1},
		{name: "user rewrote the context too", current: strings.Replace(base, "Para one.\n\nPara two.\n\nPara three.", "All new.", 1), conflicts: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := MergePatch(p, []byte(tt.current))
			if got := m.Conflicts(); got != tt.conflicts {
				t.Fatalf("conflicts = %d, want %d: %+v", got, tt.conflicts, m.Chunks)
			}
			if tt.conflicts > 0 {
				mine, err := m.Resolve(repeat(Resolution{Take: TakeUser}, tt.conflicts))
				if err != nil || mine != tt.current {
					t.Errorf("keeping mine = %q, %v; want the current file", mine, err)
				}
				return
			}
			got, err := m.Text()
			if err != nil || got != tt.want {
				t.Errorf("merged = %q, %v\nwant %q", got, err, tt.want)
			}
		})
	}
}

func TestMergePatchRepeatedLinesPicksNearest(t *testing.T) {
	block := []string{"x\n", "y\n", "z\n", "w\n", "v\n"}
	var base []string
	for range 4 {
		base = append(base, block...)
		base = append(base, "sep\n")
	}
	app := append([]string(nil), base...)
	app[13] = "Z\n" // the third block's z
	p := MakePatch(JoinLines(base), JoinLines(app))
	// The user adds a line at the top: everything shifts by one.
	current := append([]string{"top\n"}, base...)
	got, err := MergePatch(p, []byte(JoinLines(current))).Text()
	want := JoinLines(append([]string{"top\n"}, app...))
	if err != nil || got != want {
		t.Errorf("merged = %q, %v\nwant %q", got, err, want)
	}
}

func TestMergePatchAtFileEdges(t *testing.T) {
	base := "a\nb\nc\n"
	head := MakePatch(base, "id\na\nb\nc\n")
	got, err := MergePatch(head, []byte("a\nb\nc\nuser\n")).Text()
	if err != nil || got != "id\na\nb\nc\nuser\n" {
		t.Errorf("insertion at the start = %q, %v", got, err)
	}
	tail := MakePatch(base, "a\nb\nc\nd\n")
	got, err = MergePatch(tail, []byte("user\na\nb\nc\n")).Text()
	if err != nil || got != "user\na\nb\nc\nd\n" {
		t.Errorf("insertion at the end = %q, %v", got, err)
	}
}

func repeat(r Resolution, n int) []Resolution {
	out := make([]Resolution, n)
	for i := range out {
		out[i] = r
	}
	return out
}
