package claims

import (
	"os"
	"testing"

	"github.com/us0p/alexandria-app/internal/library"
)

func fixture(t *testing.T) library.Note {
	t.Helper()
	src, err := os.ReadFile("testdata/recursion.md")
	if err != nil {
		t.Fatal(err)
	}
	return library.ParseNote("notes/recursion.md", src, library.FileMeta{})
}

// calibration holds statements about the recursion fixture with the body
// lines they point at: faithful paraphrases that must be kept and
// statements the lines do not back that must be dropped.
var calibration = []struct {
	statement  string
	start, end int
	supported  bool
}{
	{"Tail-call optimization is not available in Go.", 116, 116, true},
	{"Recursion happens when a function calls itself directly or indirectly.", 4, 4, true},
	{"The base case is the simplest non-reducible case, in which a recursive function simply returns.", 12, 12, true},
	{"The recursive case reduces every case toward the base cases.", 18, 18, true},
	{"Mutual recursion divides a recursive procedure among two functions that call each other.", 24, 24, true},
	{"Tree recursion is when a recursive function calls itself more than once.", 43, 43, true},
	{"Converting tree-like recursion to iteration usually requires a Stack data structure holding the parameters of each call.", 95, 95, true},
	{"In Go, there is no call-stack limit inside a goroutine.", 105, 105, true},
	{"First/rest decomposition spends O(n²) time copying the rest of the list.", 108, 108, true},
	{"With tail-call optimization, the recursion depth never exceeds 1.", 120, 120, true},
	{"Iterative solutions are often faster than recursive ones because they have no stack overhead.", 156, 156, true},
	{"Iteration is a special case of recursion.", 59, 59, true},
	{"The space complexity of a recursive solution is usually related to its time complexity.", 22, 22, true},
	{"A tail call is when the recursive call is the last thing in the function's body, so the runtime can reuse the current frame.", 118, 118, true},
	{"Recursive solutions are often harder to debug.", 160, 160, true},
	{"A recursive function stores its intermediate state in parameters and return values instead of variables.", 8, 8, true},
	{"The base case is a good starting point when writing a recursive function.", 14, 14, true},
	{"Every recursive function needs a base case and a recursive case that reduces the problem toward it.", 2, 2, true},

	{"Recursion is always slower than iteration in Go.", 4, 4, false},
	{"Quicksort picks a pivot and partitions the array around it.", 12, 12, false},
	{"Mutual recursion is faster than tree recursion.", 24, 24, false},
	{"Go supports tail-call optimization since version 1.20.", 120, 120, false},
	{"Memoization caches the results of expensive recursive calls.", 43, 43, false},
	{"Python limits the recursion depth to 1000 frames by default.", 105, 105, false},
	{"Binary search halves the search interval at each step.", 59, 59, false},
}

func TestSupportCalibration(t *testing.T) {
	b := newBody(fixture(t))
	for _, c := range calibration {
		p, reason := b.passage(c.start, c.end)
		if reason != "" {
			t.Errorf("%q: range %d-%d dropped as %s", c.statement, c.start, c.end, reason)
			continue
		}
		score := Support(c.statement, p.quote, p.context)
		t.Logf("%.2f %v %q <- %q", score, c.supported, c.statement, p.quote)
		if got := score >= MinSupport; got != c.supported {
			t.Errorf("Support(%q) = %.2f against %q, want supported=%v", c.statement, score, p.quote, c.supported)
		}
	}
}
