package noteedit

import (
	"fmt"
	"math/rand/v2"
	"reflect"
	"strings"
	"testing"
)

// lines turns "a b c" into lines "a\n", "b\n", "c\n".
func lines(s string) []string {
	if s == "" {
		return nil
	}
	var out []string
	for _, f := range strings.Fields(s) {
		out = append(out, f+"\n")
	}
	return out
}

func TestSplitAndJoinLinesRoundTrip(t *testing.T) {
	for _, s := range []string{"", "a", "a\n", "a\nb", "a\r\nb\r\n", "\n\n", "x\ny\n\nz"} {
		got := JoinLines(SplitLines(s))
		if got != s {
			t.Errorf("JoinLines(SplitLines(%q)) = %q", s, got)
		}
	}
	if got := SplitLines("a\r\nb"); !reflect.DeepEqual(got, []string{"a\r\n", "b"}) {
		t.Errorf("SplitLines kept %q", got)
	}
}

// apply rebuilds b from a and a diff, checking every Equal run.
func apply(t *testing.T, a, b []string, ops []Op) []string {
	t.Helper()
	var out []string
	for _, op := range ops {
		switch op.Kind {
		case OpEqual:
			if !equalLines(a[op.A:op.A+op.N], b[op.B:op.B+op.N]) {
				t.Fatalf("equal run %+v differs", op)
			}
			out = append(out, a[op.A:op.A+op.N]...)
		case OpInsert:
			out = append(out, b[op.B:op.B+op.N]...)
		}
	}
	return out
}

func editCount(ops []Op) int {
	n := 0
	for _, op := range ops {
		if op.Kind != OpEqual {
			n += op.N
		}
	}
	return n
}

func TestDiffIsMinimal(t *testing.T) {
	tests := []struct {
		a, b  string
		edits int
	}{
		{"", "", 0},
		{"a", "", 1},
		{"", "a b", 2},
		{"a b c", "a b c", 0},
		{"a b c", "a x c", 2},
		{"a b c a b b a", "c b a b a c", 5}, // Myers' paper example: D = 5
		{"a b c d", "d c b a", 6},
		{"x a b c", "a b c x", 2},
	}
	for _, tt := range tests {
		a, b := lines(tt.a), lines(tt.b)
		ops := Diff(a, b)
		if got := apply(t, a, b, ops); !equalLines(got, b) {
			t.Errorf("Diff(%q, %q) rebuilds %q", tt.a, tt.b, got)
		}
		if n := editCount(ops); n != tt.edits {
			t.Errorf("Diff(%q, %q) has %d edits, want %d", tt.a, tt.b, n, tt.edits)
		}
	}
}

func TestDiffRandomTextsRebuild(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	word := func() string { return string(rune('a' + r.IntN(4))) }
	for range 300 {
		var a, b []string
		for range r.IntN(30) {
			a = append(a, word()+"\n")
		}
		for range r.IntN(30) {
			b = append(b, word()+"\n")
		}
		ops := Diff(a, b)
		if got := apply(t, a, b, ops); !equalLines(got, b) {
			t.Fatalf("Diff(%q, %q) rebuilds %q", a, b, got)
		}
		// Never worse than deleting and inserting everything that is not
		// a common prefix or suffix.
		if n := editCount(ops); n > len(a)+len(b) {
			t.Fatalf("%d edits for %d+%d lines", n, len(a), len(b))
		}
	}
}

func TestDiffAgreesWithLCSLength(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	for range 200 {
		a := make([]string, r.IntN(15))
		b := make([]string, r.IntN(15))
		for i := range a {
			a[i] = fmt.Sprint(r.IntN(3))
		}
		for i := range b {
			b[i] = fmt.Sprint(r.IntN(3))
		}
		common := 0
		for _, op := range Diff(a, b) {
			if op.Kind == OpEqual {
				common += op.N
			}
		}
		if want := lcsLen(a, b); common != want {
			t.Fatalf("Diff(%v, %v) keeps %d lines, LCS is %d", a, b, common, want)
		}
	}
}

func lcsLen(a, b []string) int {
	dp := make([][]int, len(a)+1)
	for i := range dp {
		dp[i] = make([]int, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				dp[i][j] = dp[i+1][j+1] + 1
			} else {
				dp[i][j] = max(dp[i+1][j], dp[i][j+1])
			}
		}
	}
	return dp[0][0]
}
