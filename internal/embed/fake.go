package embed

import (
	"context"
	"hash/fnv"
	"strings"
	"unicode"
)

// FakeDim is the dimension of Fake's vectors.
const FakeDim = 64

// Fake is a deterministic Embedder for tests of the packages that match
// Claims. It hashes each lower-cased word into one of FakeDim buckets, so
// identical texts get identical vectors, texts that share words score higher
// than texts that share none, and no model file is needed. It knows nothing
// about meaning or language: a paraphrase with different words scores low.
type Fake struct{}

var _ Embedder = Fake{}

// Embed implements Embedder.
func (Fake) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out := make([][]float32, len(texts))
	for i, t := range texts {
		v := make([]float32, FakeDim)
		words := strings.FieldsFunc(strings.ToLower(t), func(r rune) bool {
			return !unicode.IsLetter(r) && !unicode.IsNumber(r)
		})
		for _, w := range words {
			h := fnv.New32a()
			_, _ = h.Write([]byte(w)) // a hash.Hash never returns an error
			v[h.Sum32()%FakeDim]++
		}
		normalize(v)
		out[i] = v
	}
	return out, nil
}
