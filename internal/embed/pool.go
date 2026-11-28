package embed

import "strings"

// batch is a padded, rectangular batch of token ids, ready for the model.
type batch struct {
	rows, cols int
	ids        []int64 // rows*cols, padded with the pad id
	mask       []int64 // 1 for a real token, 0 for padding
}

// newBatch pads tokenized texts to the longest one.
func newBatch(tokens [][]int, padID int64) batch {
	cols := 0
	for _, t := range tokens {
		cols = max(cols, len(t))
	}
	b := batch{
		rows: len(tokens),
		cols: cols,
		ids:  make([]int64, len(tokens)*cols),
		mask: make([]int64, len(tokens)*cols),
	}
	for r, t := range tokens {
		row := b.ids[r*cols : (r+1)*cols]
		for c := range row {
			if c < len(t) {
				row[c] = int64(t[c])
				b.mask[r*cols+c] = 1
			} else {
				row[c] = padID
			}
		}
	}
	return b
}

// meanPool averages the hidden state of each row's real tokens and scales the
// result to unit length: the pooling sentence-transformers models are trained
// with. hidden is the model output, shaped [rows, cols, dim].
func meanPool(hidden []float32, b batch, dim int) [][]float32 {
	out := make([][]float32, b.rows)
	for r := range b.rows {
		v := make([]float32, dim)
		var n float32
		for c := range b.cols {
			if b.mask[r*b.cols+c] == 0 {
				continue
			}
			n++
			h := hidden[(r*b.cols+c)*dim : (r*b.cols+c+1)*dim]
			for k := range v {
				v[k] += h[k]
			}
		}
		if n > 0 {
			for k := range v {
				v[k] /= n
			}
		}
		normalize(v)
		out[r] = v
	}
	return out
}

// truncate keeps at most limit tokens, keeping the final special token (the
// end-of-sequence marker added by the tokenizer) in last place.
func truncate(ids []int, limit int) []int {
	if limit < 2 || len(ids) <= limit {
		return ids
	}
	out := make([]int, limit)
	copy(out, ids[:limit-1])
	out[limit-1] = ids[len(ids)-1]
	return out
}

// cleanText collapses runs of whitespace into single spaces and trims the
// ends. Tokenizers disagree on repeated whitespace, and it never carries
// meaning in a Claim.
func cleanText(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
