package noteedit

// RowKind tells how a side-by-side row differs between before and after.
type RowKind string

// The kinds of side-by-side rows.
const (
	RowSame    RowKind = "same"
	RowChanged RowKind = "changed"
	RowRemoved RowKind = "removed"
	RowAdded   RowKind = "added"
	// RowGap stands for unchanged lines the patch does not carry.
	RowGap RowKind = "gap"
)

// Row is one line of a side-by-side diff: the line before (Left) and after
// (Right) the change, without terminators, with their numbers from 1. A
// side that has no line has number 0.
type Row struct {
	Kind    RowKind
	LeftNo  int
	Left    string
	RightNo int
	Right   string
}

// SideBySide lays p out as rows: context lines on both sides, deleted
// lines paired with the lines inserted in their place, and a gap row for
// the unchanged lines between hunks.
func SideBySide(p Patch) []Row {
	var rows []Row
	delta := 0
	for i, h := range p.Hunks {
		if i > 0 || h.Line > 0 {
			rows = append(rows, Row{Kind: RowGap})
		}
		left, right := h.Line+1, h.Line+1+delta
		var dels, ins []string
		flush := func() {
			for j := range max(len(dels), len(ins)) {
				r := Row{Kind: RowChanged}
				if j < len(dels) {
					r.LeftNo, r.Left = left, trimEOL(dels[j])
					left++
				}
				if j < len(ins) {
					r.RightNo, r.Right = right, trimEOL(ins[j])
					right++
				}
				switch {
				case j >= len(ins):
					r.Kind = RowRemoved
				case j >= len(dels):
					r.Kind = RowAdded
				}
				rows = append(rows, r)
			}
			dels, ins = nil, nil
		}
		for _, l := range h.Lines {
			switch OpKind(l[0]) {
			case OpDelete:
				dels = append(dels, l[1:])
			case OpInsert:
				ins = append(ins, l[1:])
			default:
				flush()
				rows = append(rows, Row{Kind: RowSame, LeftNo: left, Left: trimEOL(l[1:]), RightNo: right, Right: trimEOL(l[1:])})
				left++
				right++
			}
		}
		flush()
		delta += len(h.New()) - len(h.Old())
	}
	return rows
}

// Stats counts the lines a patch removes and adds.
func (p Patch) Stats() (removed, added int) {
	for _, h := range p.Hunks {
		for _, l := range h.Lines {
			switch OpKind(l[0]) {
			case OpDelete:
				removed++
			case OpInsert:
				added++
			}
		}
	}
	return removed, added
}
