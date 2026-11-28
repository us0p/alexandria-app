// Package embed turns Claims into vectors, so that the same Claim can be
// recognized after its Note is edited, renamed or recreated (M7). Two Claims
// that state the same fact, even one in Portuguese and one in English, get
// vectors with a high cosine similarity.
//
// Embedder is the seam: the app uses ONNX, a small multilingual model run by
// ONNX Runtime (ADR 0005), and tests use Fake. See
// docs/research/embeddings-spike.md for the choice of model and runtime.
package embed

import (
	"context"
	"math"
)

// Embedder turns texts into vectors.
type Embedder interface {
	// Embed returns one vector per text, in the same order. Every vector from
	// one Embedder has the same dimension and unit length, so Cosine is their
	// dot product. An empty input returns an empty result.
	Embed(ctx context.Context, texts []string) ([][]float32, error)
}

// Cosine returns the cosine similarity of a and b, from -1 to 1. It returns 0
// when either vector is zero. It panics when the lengths differ, because
// vectors from different models can never be compared.
func Cosine(a, b []float32) float32 {
	if len(a) != len(b) {
		panic("embed: cosine of vectors with different dimensions")
	}
	var dot, na, nb float64
	for i := range a {
		x, y := float64(a[i]), float64(b[i])
		dot += x * y
		na += x * x
		nb += y * y
	}
	if na == 0 || nb == 0 {
		return 0
	}
	c := dot / math.Sqrt(na*nb)
	// Rounding can push identical vectors just past 1.
	return float32(max(-1, min(1, c)))
}

// normalize scales v to unit length in place. A zero vector stays zero.
func normalize(v []float32) {
	var n float64
	for _, x := range v {
		n += float64(x) * float64(x)
	}
	if n == 0 {
		return
	}
	inv := float32(1 / math.Sqrt(n))
	for i := range v {
		v[i] *= inv
	}
}
