package embed

import (
	"math"
	"slices"
	"testing"
)

func TestNewBatchPadsToLongestRow(t *testing.T) {
	b := newBatch([][]int{{0, 5, 2}, {0, 2}, {0, 7, 8, 9, 2}}, 1)
	if b.rows != 3 || b.cols != 5 {
		t.Fatalf("batch is %dx%d, want 3x5", b.rows, b.cols)
	}
	wantIDs := []int64{
		0, 5, 2, 1, 1,
		0, 2, 1, 1, 1,
		0, 7, 8, 9, 2,
	}
	wantMask := []int64{
		1, 1, 1, 0, 0,
		1, 1, 0, 0, 0,
		1, 1, 1, 1, 1,
	}
	if !slices.Equal(b.ids, wantIDs) {
		t.Errorf("ids = %v, want %v", b.ids, wantIDs)
	}
	if !slices.Equal(b.mask, wantMask) {
		t.Errorf("mask = %v, want %v", b.mask, wantMask)
	}
}

func TestNewBatchEmpty(t *testing.T) {
	b := newBatch(nil, 1)
	if b.rows != 0 || b.cols != 0 || len(b.ids) != 0 {
		t.Fatalf("empty batch = %+v", b)
	}
}

func TestMeanPoolIgnoresPadding(t *testing.T) {
	// Two rows, three token slots, dimension 2. Row 0 has two real tokens,
	// row 1 has one; padding slots hold large values that must be ignored.
	b := newBatch([][]int{{0, 2}, {0}}, 1)
	b.cols = 3
	b.mask = []int64{1, 1, 0, 1, 0, 0}
	hidden := []float32{
		3, 0, 1, 4, 99, 99, // row 0: mean (2, 2) -> (0.707, 0.707)
		0, -5, 99, 99, 99, 99, // row 1: (0, -5) -> (0, -1)
	}
	got := meanPool(hidden, b, 2)
	want := [][]float32{{float32(1 / math.Sqrt2), float32(1 / math.Sqrt2)}, {0, -1}}
	for r := range want {
		for k := range want[r] {
			if math.Abs(float64(got[r][k]-want[r][k])) > 1e-6 {
				t.Fatalf("meanPool = %v, want %v", got, want)
			}
		}
	}
}

func TestMeanPoolRowWithoutTokensIsZero(t *testing.T) {
	b := batch{rows: 1, cols: 2, ids: []int64{1, 1}, mask: []int64{0, 0}}
	got := meanPool([]float32{5, 5, 5, 5}, b, 2)
	if got[0][0] != 0 || got[0][1] != 0 {
		t.Fatalf("meanPool of an all-padding row = %v, want zero", got[0])
	}
}

func TestTruncate(t *testing.T) {
	tests := []struct {
		name  string
		ids   []int
		limit int
		want  []int
	}{
		{"shorter than limit", []int{0, 5, 2}, 4, []int{0, 5, 2}},
		{"exactly the limit", []int{0, 5, 6, 2}, 4, []int{0, 5, 6, 2}},
		{"keeps end marker", []int{0, 5, 6, 7, 8, 2}, 4, []int{0, 5, 6, 2}},
		{"limit too small to apply", []int{0, 5, 2}, 1, []int{0, 5, 2}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := slices.Clone(tt.ids)
			if got := truncate(in, tt.limit); !slices.Equal(got, tt.want) {
				t.Errorf("truncate(%v, %d) = %v, want %v", tt.ids, tt.limit, got, tt.want)
			}
			if !slices.Equal(in, tt.ids) {
				t.Errorf("truncate modified its input: %v", in)
			}
		})
	}
}

func TestCleanText(t *testing.T) {
	tests := map[string]string{
		"  multiple   spaces ":    "multiple spaces",
		"tab\tand\nnewline":       "tab and newline",
		"já normal":               "já normal",
		"":                        "",
		" \t\n ":                  "",
		"nbsp\u00a0counts as one": "nbsp counts as one",
	}
	for in, want := range tests {
		if got := cleanText(in); got != want {
			t.Errorf("cleanText(%q) = %q, want %q", in, got, want)
		}
	}
}
