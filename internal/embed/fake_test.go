package embed

import (
	"context"
	"errors"
	"math"
	"testing"
)

func TestFakeIsDeterministicAndUnitLength(t *testing.T) {
	texts := []string{"Binary search needs a sorted array.", "Binary search needs a sorted array.", "", "日本語"}
	first, err := Fake{}.Embed(t.Context(), texts)
	if err != nil {
		t.Fatal(err)
	}
	again, err := Fake{}.Embed(t.Context(), texts)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != len(texts) {
		t.Fatalf("got %d vectors for %d texts", len(first), len(texts))
	}
	for i, v := range first {
		if len(v) != FakeDim {
			t.Fatalf("vector %d has dimension %d, want %d", i, len(v), FakeDim)
		}
		for k := range v {
			if v[k] != again[i][k] {
				t.Fatalf("vector %d differs between calls", i)
			}
		}
		var n float64
		for _, x := range v {
			n += float64(x) * float64(x)
		}
		want := 1.0
		if texts[i] == "" {
			want = 0 // no words, no direction
		}
		if math.Abs(n-want) > 1e-5 {
			t.Errorf("vector %d (%q) has squared norm %v, want %v", i, texts[i], n, want)
		}
	}
	if Cosine(first[0], first[1]) < 0.9999 {
		t.Error("identical texts got different vectors")
	}
}

func TestFakeRanksSharedWordsHigher(t *testing.T) {
	v, err := Fake{}.Embed(t.Context(), []string{
		"A slice is a view over an array",
		"A SLICE is a view, over an array!", // same words, other case and punctuation
		"a slice shares an array",
		"photosynthesis converts light",
	})
	if err != nil {
		t.Fatal(err)
	}
	same, overlap, none := Cosine(v[0], v[1]), Cosine(v[0], v[2]), Cosine(v[0], v[3])
	if same < 0.9999 {
		t.Errorf("same words scored %v, want 1", same)
	}
	if overlap <= none {
		t.Errorf("shared words scored %v, not above unrelated %v", overlap, none)
	}
}

func TestFakeEmptyInputAndCancellation(t *testing.T) {
	v, err := Fake{}.Embed(t.Context(), nil)
	if err != nil || len(v) != 0 {
		t.Fatalf("Embed(nil) = %v, %v; want empty, nil", v, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := (Fake{}).Embed(ctx, []string{"x"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Embed with canceled context = %v, want context.Canceled", err)
	}
}
