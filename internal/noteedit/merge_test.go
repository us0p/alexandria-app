package noteedit

import (
	"errors"
	"testing"
)

func TestMerge3(t *testing.T) {
	tests := []struct {
		name            string
		base, user, app string
		// want is the merged text when clean.
		want      string
		conflicts int
	}{
		{name: "nothing changed", base: "a b c", user: "a b c", app: "a b c", want: "a b c"},
		{name: "only the app changed", base: "a b c", user: "a b c", app: "a X c", want: "a X c"},
		{name: "only the user changed", base: "a b c", user: "a Y c", app: "a b c", want: "a Y c"},
		{name: "both changed the same way", base: "a b c", user: "a X c", app: "a X c", want: "a X c"},
		{name: "changes far apart", base: "a b c d e f", user: "U b c d e f", app: "a b c d e A", want: "U b c d e A"},
		{name: "app inserts, user deletes elsewhere", base: "a b c d e", user: "a b c d", app: "A a b c d e", want: "A a b c d"},
		{name: "both deleted the same line", base: "a b c", user: "a c", app: "a c", want: "a c"},
		{name: "same line changed differently", base: "a b c", user: "a Y c", app: "a X c", conflicts: 1},
		{name: "touching changes conflict", base: "a b c d", user: "a Y c d", app: "a b X d", conflicts: 1},
		{name: "user deleted what the app changed", base: "a b c", user: "a c", app: "a X c", conflicts: 1},
		{name: "both inserted at the same place", base: "a c", user: "a U c", app: "a A c", conflicts: 1},
		{name: "two separate conflicts", base: "a b c d e f g", user: "a U c d e V g", app: "a A c d e B g", conflicts: 2},
		{name: "empty base", base: "", user: "u", app: "a", conflicts: 1},
		{name: "empty base, same text", base: "", user: "a", app: "a", want: "a"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := Merge3(lines(tt.base), lines(tt.user), lines(tt.app))
			if got := m.Conflicts(); got != tt.conflicts {
				t.Fatalf("conflicts = %d, want %d (%+v)", got, tt.conflicts, m.Chunks)
			}
			if tt.conflicts > 0 {
				if _, err := m.Text(); !errors.Is(err, ErrUnresolved) {
					t.Errorf("Text of a conflicting merge: err = %v", err)
				}
				return
			}
			got, err := m.Text()
			if err != nil {
				t.Fatal(err)
			}
			if want := JoinLines(lines(tt.want)); got != want {
				t.Errorf("merged = %q, want %q", got, want)
			}
		})
	}
}

func TestMerge3ConflictSides(t *testing.T) {
	m := Merge3(lines("a b c"), lines("a Y c"), lines("a X c"))
	if len(m.Chunks) != 3 {
		t.Fatalf("chunks = %+v", m.Chunks)
	}
	c := m.Chunks[1].Conflict
	if c == nil || JoinLines(c.Base) != "b\n" || JoinLines(c.User) != "Y\n" || JoinLines(c.App) != "X\n" {
		t.Fatalf("conflict = %+v", c)
	}
}

func TestResolve(t *testing.T) {
	m := Merge3(lines("a b c d e f g"), lines("a U c d e V g"), lines("a A c d e B g"))
	tests := []struct {
		name string
		res  []Resolution
		want string
	}{
		{"keep mine", []Resolution{{Take: TakeUser}, {Take: TakeUser}}, "a\nU\nc\nd\ne\nV\ng\n"},
		{"use the app's", []Resolution{{Take: TakeApp}, {Take: TakeApp}}, "a\nA\nc\nd\ne\nB\ng\n"},
		{"mixed and manual", []Resolution{{Take: TakeApp}, {Take: TakeManual, Text: "M1\r\nM2"}}, "a\nA\nc\nd\ne\nM1\nM2\ng\n"},
		{"manual empty deletes", []Resolution{{Take: TakeUser}, {Take: TakeManual, Text: ""}}, "a\nU\nc\nd\ne\ng\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := m.Resolve(tt.res)
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("Resolve = %q, want %q", got, tt.want)
			}
		})
	}
	if _, err := m.Resolve([]Resolution{{Take: TakeUser}}); !errors.Is(err, ErrUnresolved) {
		t.Errorf("too few resolutions: err = %v", err)
	}
	if _, err := m.Resolve([]Resolution{{Take: TakeUser}, {}}); !errors.Is(err, ErrUnresolved) {
		t.Errorf("missing choice: err = %v", err)
	}
}

func TestResolveManualKeepsCRLFAndMissingFinalNewline(t *testing.T) {
	m := Merge3([]string{"a\r\n", "b"}, []string{"a\r\n", "u"}, []string{"a\r\n", "x"})
	got, err := m.Resolve([]Resolution{{Take: TakeManual, Text: "m\r\nn\r\n"}})
	if err != nil {
		t.Fatal(err)
	}
	if want := "a\r\nm\r\nn"; got != want {
		t.Errorf("Resolve = %q, want %q", got, want)
	}
	m = Merge3([]string{"a\r\n", "b\r\n"}, []string{"a\r\n", "u\r\n"}, []string{"a\r\n", "x\r\n"})
	got, _ = m.Resolve([]Resolution{{Take: TakeManual, Text: "m\nn"}})
	if want := "a\r\nm\r\nn\r\n"; got != want {
		t.Errorf("Resolve = %q, want %q", got, want)
	}
}
