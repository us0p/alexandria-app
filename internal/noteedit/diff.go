package noteedit

// OpKind tells what a diff operation does.
type OpKind byte

// The diff operations, written as in a unified diff.
const (
	OpEqual  OpKind = ' '
	OpDelete OpKind = '-'
	OpInsert OpKind = '+'
)

// Op is a run of lines that are equal in both texts, deleted from the first
// or inserted from the second. A and B are the run's start in each text;
// N is its length.
type Op struct {
	Kind OpKind
	A, B int
	N    int
}

// block is a run of N equal lines starting at a in the first text and at b
// in the second.
type block struct{ a, b, n int }

// maxEditDistance bounds the Myers search. Past it the diff falls back to
// deleting and inserting the whole differing middle: still correct, just
// not minimal, and it keeps a pathological pair of texts from using
// quadratic memory.
const maxEditDistance = 4000

// Diff returns the shortest edit script turning a into b (Myers' O(ND)
// algorithm), as runs of equal, deleted and inserted lines in order.
func Diff(a, b []string) []Op {
	blocks := matchingBlocks(a, b)
	var ops []Op
	i, j := 0, 0
	for _, m := range blocks {
		if m.a > i {
			ops = append(ops, Op{Kind: OpDelete, A: i, B: j, N: m.a - i})
		}
		if m.b > j {
			ops = append(ops, Op{Kind: OpInsert, A: m.a, B: j, N: m.b - j})
		}
		if m.n > 0 {
			ops = append(ops, Op{Kind: OpEqual, A: m.a, B: m.b, N: m.n})
		}
		i, j = m.a+m.n, m.b+m.n
	}
	return ops
}

// matchingBlocks returns the runs of lines a and b have in common in a
// longest common subsequence, in order, ending with the sentinel
// {len(a), len(b), 0}.
func matchingBlocks(a, b []string) []block {
	ids := map[string]int{}
	intern := func(lines []string) []int {
		out := make([]int, len(lines))
		for i, l := range lines {
			id, ok := ids[l]
			if !ok {
				id = len(ids)
				ids[l] = id
			}
			out[i] = id
		}
		return out
	}
	x, y := intern(a), intern(b)

	prefix := 0
	for prefix < len(x) && prefix < len(y) && x[prefix] == y[prefix] {
		prefix++
	}
	suffix := 0
	for suffix < len(x)-prefix && suffix < len(y)-prefix && x[len(x)-1-suffix] == y[len(y)-1-suffix] {
		suffix++
	}

	var pairs [][2]int
	for i := range prefix {
		pairs = append(pairs, [2]int{i, i})
	}
	for _, p := range myers(x[prefix:len(x)-suffix], y[prefix:len(y)-suffix]) {
		pairs = append(pairs, [2]int{p[0] + prefix, p[1] + prefix})
	}
	for i := range suffix {
		pairs = append(pairs, [2]int{len(x) - suffix + i, len(y) - suffix + i})
	}

	var blocks []block
	for _, p := range pairs {
		if n := len(blocks); n > 0 {
			last := &blocks[n-1]
			if last.a+last.n == p[0] && last.b+last.n == p[1] {
				last.n++
				continue
			}
		}
		blocks = append(blocks, block{a: p[0], b: p[1], n: 1})
	}
	return append(blocks, block{a: len(a), b: len(b)})
}

// myers returns the matched index pairs of a shortest edit script between
// a and b, in increasing order.
func myers(a, b []int) [][2]int {
	n, m := len(a), len(b)
	if n == 0 || m == 0 {
		return nil
	}
	limit := min(n+m, maxEditDistance)
	off := limit + 1
	v := make([]int, 2*limit+3)
	// trace[d] holds v[off-d-1 .. off+d+1] as it was before step d.
	var trace [][]int
	found := -1
	for d := 0; d <= limit && found < 0; d++ {
		lo, hi := off-d-1, off+d+2
		trace = append(trace, append([]int(nil), v[lo:hi]...))
		for k := -d; k <= d; k += 2 {
			var x int
			if k == -d || (k != d && v[off+k-1] < v[off+k+1]) {
				x = v[off+k+1]
			} else {
				x = v[off+k-1] + 1
			}
			y := x - k
			for x < n && y < m && a[x] == b[y] {
				x++
				y++
			}
			v[off+k] = x
			if x >= n && y >= m {
				found = d
				break
			}
		}
	}
	if found < 0 {
		return nil // too different: no common lines kept in the middle
	}

	var rev [][2]int
	x, y := n, m
	for d := found; d > 0; d-- {
		prev := trace[d]
		at := func(k int) int { return prev[k+d+1] } // v[off+k] before step d
		k := x - y
		var prevK int
		if k == -d || (k != d && at(k-1) < at(k+1)) {
			prevK = k + 1
		} else {
			prevK = k - 1
		}
		prevX := at(prevK)
		prevY := prevX - prevK
		midX := prevX
		if prevK == k-1 {
			midX = prevX + 1
		}
		midY := midX - k
		for x > midX && y > midY {
			x--
			y--
			rev = append(rev, [2]int{x, y})
		}
		x, y = prevX, prevY
	}
	for x > 0 && y > 0 {
		x--
		y--
		rev = append(rev, [2]int{x, y})
	}
	for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
		rev[i], rev[j] = rev[j], rev[i]
	}
	return rev
}
