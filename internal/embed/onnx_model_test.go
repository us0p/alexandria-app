//go:build embedmodel

// These tests run the real model. Fetch it once with `make embed-model`, then
// run `make test-embed`. Set ALEXANDRIA_EMBED_DIR to use another folder.

package embed

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"
)

func modelDir(tb testing.TB) string {
	tb.Helper()
	if d := os.Getenv("ALEXANDRIA_EMBED_DIR"); d != "" {
		return d
	}
	return filepath.Join("..", "..", ".models", "embed")
}

func modelConfig(tb testing.TB) ONNXConfig {
	tb.Helper()
	d := modelDir(tb)
	return ONNXConfig{
		RuntimePath:   filepath.Join(d, RuntimeLibrary()),
		ModelPath:     filepath.Join(d, "model.onnx"),
		TokenizerPath: filepath.Join(d, "tokenizer.json"),
	}
}

func openModel(tb testing.TB) *ONNX {
	tb.Helper()
	e, err := NewONNX(modelConfig(tb))
	if err != nil {
		tb.Fatalf("%v (run `make embed-model` first)", err)
	}
	tb.Cleanup(func() {
		if err := e.Close(); err != nil {
			tb.Error(err)
		}
	})
	return e
}

type reference struct {
	Text string    `json:"text"`
	IDs  []int     `json:"ids"`
	Head []float32 `json:"head"`
}

// testdata/reference.json was produced by the Hugging Face tokenizers and
// onnxruntime Python packages from the same files: token ids and the first
// dimensions of each mean-pooled, normalized vector.
func loadReference(t *testing.T) []reference {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "reference.json"))
	if err != nil {
		t.Fatal(err)
	}
	var refs []reference
	if err := json.Unmarshal(b, &refs); err != nil {
		t.Fatal(err)
	}
	return refs
}

func TestONNXMatchesReference(t *testing.T) {
	e := openModel(t)
	refs := loadReference(t)
	texts := make([]string, len(refs))
	for i, r := range refs {
		texts[i] = r.Text
	}
	vecs, err := e.Embed(t.Context(), texts)
	if err != nil {
		t.Fatal(err)
	}
	for i, r := range refs {
		enc, err := e.tk.EncodeSingle(cleanText(r.Text), true)
		if err != nil {
			t.Fatal(err)
		}
		if got := enc.GetIds(); !slices.Equal(got, r.IDs) {
			t.Errorf("tokens of %q = %v, want %v", r.Text, got, r.IDs)
		}
		for k, want := range r.Head {
			if math.Abs(float64(vecs[i][k]-want)) > 1e-4 {
				t.Errorf("vector of %q starts %v, want %v", r.Text, vecs[i][:len(r.Head)], r.Head)
				break
			}
		}
	}
}

// Claims in Portuguese and English. Paraphrases must score clearly above
// pairs that state unrelated facts, in either language.
func TestONNXSeparatesParaphrasesFromUnrelatedClaims(t *testing.T) {
	e := openModel(t)
	claims := []string{
		"A slice in Go is a view over an underlying array.",                  // 0
		"Em Go, um slice é uma visão sobre um array subjacente.",             // 1
		"Binary search runs in logarithmic time on a sorted array.",          // 2
		"On sorted input, binary search takes O(log n) time.",                // 3
		"UTF-8 codifica cada caractere Unicode usando de um a quatro bytes.", // 4
		"UTF-8 encodes every Unicode code point in one to four bytes.",       // 5
		"Uma função recursiva precisa de um caso base para terminar.",        // 6
		"Sem caso base, a recursão nunca para.",                              // 7
		"Photosynthesis converts light energy into chemical energy in plants.",
		"O Brasil conquistou a Copa do Mundo cinco vezes.",
	}
	v, err := e.Embed(t.Context(), claims)
	if err != nil {
		t.Fatal(err)
	}
	paraphrase := map[[2]int]bool{{0, 1}: true, {2, 3}: true, {4, 5}: true, {6, 7}: true}
	minPara, maxOther := float32(1), float32(-1)
	for i := range v {
		for j := i + 1; j < len(v); j++ {
			c := Cosine(v[i], v[j])
			if paraphrase[[2]int{i, j}] {
				minPara = min(minPara, c)
			} else {
				maxOther = max(maxOther, c)
			}
		}
	}
	t.Logf("lowest paraphrase %.3f, highest other pair %.3f", minPara, maxOther)
	if minPara < 0.55 || maxOther > 0.35 || minPara-maxOther < 0.2 {
		t.Errorf("paraphrases do not separate: lowest paraphrase %.3f, highest other pair %.3f", minPara, maxOther)
	}
}

func TestONNXVectorDoesNotDependOnOtherTexts(t *testing.T) {
	e := openModel(t)
	other := openModel(t) // a second embedder shares the loaded runtime
	texts := []string{"curto", "a much longer sentence, with more tokens than the others", "médio texto aqui"}
	together, err := e.Embed(t.Context(), texts)
	if err != nil {
		t.Fatal(err)
	}
	for i := range texts {
		alone, err := other.Embed(t.Context(), texts[i:i+1])
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(alone[0], together[i]) {
			t.Errorf("text %d: vector alone differs from the vector among others (cosine %v)",
				i, Cosine(alone[0], together[i]))
		}
	}
}

func TestONNXLongTextIsTruncated(t *testing.T) {
	e := openModel(t)
	long := ""
	for range 300 {
		long += "palavra "
	}
	v, err := e.Embed(t.Context(), []string{long})
	if err != nil {
		t.Fatal(err)
	}
	if len(v) != 1 || len(v[0]) != 384 {
		t.Fatalf("got %d vectors of dim %d, want 1 of 384", len(v), len(v[0]))
	}
}

func TestONNXEmptyInputAndCancellation(t *testing.T) {
	e := openModel(t)
	v, err := e.Embed(t.Context(), nil)
	if err != nil || len(v) != 0 {
		t.Fatalf("Embed(nil) = %v, %v", v, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := e.Embed(ctx, []string{"x"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Embed with canceled context = %v, want context.Canceled", err)
	}
}

func TestONNXConcurrentUse(t *testing.T) {
	e := openModel(t)
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := range 8 {
		wg.Go(func() {
			_, err := e.Embed(t.Context(), []string{"Claim número", time.Duration(i).String()})
			errs <- err
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
}

func BenchmarkONNXOneClaim(b *testing.B) {
	e := openModel(b)
	for b.Loop() {
		if _, err := e.Embed(b.Context(), []string{"Em Go, um slice é uma visão sobre um array subjacente."}); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkONNXBatchOf32Claims(b *testing.B) {
	e := openModel(b)
	texts := make([]string, 32)
	for i := range texts {
		texts[i] = "Binary search runs in logarithmic time on a sorted array."
	}
	for b.Loop() {
		if _, err := e.Embed(b.Context(), texts); err != nil {
			b.Fatal(err)
		}
	}
}
