package diff

import (
	"math/rand/v2"
	"slices"
	"testing"
)

// rowsOf は、並び l の画面の行ごとの、行の番号の列を返す。詰め物は -1 である。Fill だけから、素直に数える。
func rowsOf(l Layout) []int {
	var out []int
	for line := 0; line <= l.Lines; line++ {
		for range l.Fill(line) {
			out = append(out, -1)
		}
		if line < l.Lines {
			out = append(out, line)
		}
	}
	return out
}

// 閉じた範囲を 1 行に詰めた並び（Fold）と、画面の行の範囲を引く関数（LinesIn、HunkRows、Changed）を、画面の行を 1 行ずつ数える素直な実装と、
// 無作為なテキストと範囲で比べる。詰めた並びの行の数は両側で等しい。
//
// req: FR-507, FR-508
func TestLayoutFoldMatchesNaive(t *testing.T) {
	rng := rand.New(rand.NewPCG(996, 1)) //nolint:gosec // 再現できる無作為の入力が要る。暗号の用途ではない。
	allFill := 0
	for range 3000 {
		a, b := randomText(rng, rng.IntN(14)), randomText(rng, rng.IntN(14))
		r := Compute(Parse(a), Parse(b))
		sides := [2]Layout{r.Layout(A), r.Layout(B)}
		var closed []Span
		for row := rng.IntN(3); row < sides[0].Rows(); row += rng.IntN(4) {
			end := min(row+1+rng.IntN(6), sides[0].Rows())
			closed = append(closed, Span{row, end})
			row = end
		}
		inHunk := make([]bool, sides[0].Rows())
		for i := range r.Hunks {
			if sides[0].HunkRows(i) != sides[1].HunkRows(i) {
				t.Fatalf("%q %q: 塊 %d の画面の行 = %v と %v", a, b, i, sides[0].HunkRows(i), sides[1].HunkRows(i))
			}
			for row := sides[0].HunkRows(i).Start; row < sides[0].HunkRows(i).End; row++ {
				inHunk[row] = true
			}
		}
		for side, l := range sides {
			rows := rowsOf(l)
			// 塊の外の行は、両側で同じ行である。塊の中の行は、どちらかの側に色が付くか詰め物になる。
			for row, line := range rows {
				marked := line < 0 || slices.ContainsFunc(l.Marks, func(m Mark) bool { return m.Line == line })
				if marked != inHunk[row] {
					t.Fatalf("%q %q: 側 %d の画面の行 %d: 塊の行 = %v, want %v", a, b, side, row, inHunk[row], marked)
				}
			}
			var want []int           // 詰めた並びの、元の行の番号
			fills := map[int]int{}   // 詰めた後の詰め物の数
			hidden := map[int]bool{} // 隠した行
			index := map[int]int{}   // 行から、見えている行の番号
			pending := 0             // 次の行の上の詰め物
			emit := func(line int) {
				want = append(want, line)
				if line < 0 {
					pending++
					return
				}
				if pending > 0 {
					fills[line] = pending
				}
				pending, index[line] = 0, len(index)
			}
			for row := 0; row < len(rows); row++ {
				i := slices.IndexFunc(closed, func(s Span) bool { return s.Start == row })
				if i < 0 {
					emit(rows[row])
					continue
				}
				in := rows[row:closed[i].End]
				texts := slices.DeleteFunc(slices.Clone(in), func(l int) bool { return l < 0 })
				start, stop := l.LinesIn(row, closed[i].End)
				if stop-start != len(texts) || len(texts) > 0 && start != texts[0] {
					t.Fatalf("%q %q: 側 %d の LinesIn(%v) = %d, %d, want %v", a, b, side, closed[i], start, stop, texts)
				}
				n := 0
				for k := row; k < closed[i].End; k++ {
					if inHunk[k] {
						n++
					}
				}
				if got := l.Changed(row, closed[i].End); got != n {
					t.Fatalf("%q %q: Changed(%v) = %d, want %d", a, b, closed[i], got, n)
				}
				if len(texts) == 0 {
					emit(-1)
					allFill++
				} else {
					emit(texts[0])
					for _, line := range texts[1:] {
						hidden[line] = true
					}
				}
				row = closed[i].End - 1
			}
			if pending > 0 {
				fills[l.Lines] = pending
			}
			folded, got := l.Fold(closed)
			if len(got) != len(fills) {
				t.Fatalf("%q %q %v: 側 %d の詰め物 = %v, want %v", a, b, closed, side, got, fills)
			}
			for line, n := range fills {
				if got[line] != n {
					t.Fatalf("%q %q %v: 側 %d の詰め物 = %v, want %v", a, b, closed, side, got, fills)
				}
			}
			for i, line := range want {
				if line >= 0 {
					want[i] = index[line]
				}
			}
			if got := rowsOf(folded); !slices.Equal(got, want) || folded.Rows() != len(want) || folded.Lines+len(hidden) != l.Lines {
				t.Fatalf("%q %q %v: 側 %d = %v, want %v", a, b, closed, side, got, want)
			}
		}
		fa, _ := sides[0].Fold(closed)
		if fb, _ := sides[1].Fold(closed); fa.Rows() != fb.Rows() {
			t.Fatalf("%q %q %v: 画面の行の数 %d != %d", a, b, closed, fa.Rows(), fb.Rows())
		}
	}
	if allFill == 0 {
		t.Error("片側がすべて詰め物の範囲を試していない")
	}
}

// 変更の無い行の並び（Unchanged）を、画面の行を 1 行ずつ数える素直な実装と、無作為なテキストで比べる。両側で同じ範囲になり、
// 範囲の画面の行は、どちらの側でも詰め物でない。
//
// req: FR-533
func TestLayoutUnchangedMatchesNaive(t *testing.T) {
	rng := rand.New(rand.NewPCG(1056, 2)) //nolint:gosec // 再現できる無作為の入力が要る。暗号の用途ではない。
	found := 0
	for range 5000 {
		a, b := randomText(rng, rng.IntN(20)), randomText(rng, rng.IntN(20))
		if rng.IntN(4) == 0 {
			b = a
		}
		r := Compute(Parse(a), Parse(b))
		sides := [2]Layout{r.Layout(A), r.Layout(B)}
		n, context := sides[0].Rows(), rng.IntN(3)
		near := make([]bool, n) // 塊に入る行と、その前後に残す行
		for i := range r.Hunks {
			h := sides[0].HunkRows(i)
			for row := max(h.Start-context, 0); row < min(h.End+context, n); row++ {
				near[row] = true
			}
		}
		var want []Span
		for row := 0; row < n && len(r.Hunks) > 0; row++ {
			end := row
			for end < n && !near[end] {
				end++
			}
			if end-row >= 2 {
				want = append(want, Span{row, end})
			}
			row = end
		}
		for side, l := range sides {
			got := l.Unchanged(context)
			if !slices.Equal(got, want) {
				t.Fatalf("%q %q: 側 %d の Unchanged(%d) = %v, want %v", a, b, side, context, got, want)
			}
			rows := rowsOf(l)
			for _, u := range got {
				if slices.Contains(rows[u.Start:u.End], -1) {
					t.Fatalf("%q %q: 側 %d の %v に詰め物がある", a, b, side, u)
				}
			}
		}
		found += len(want)
	}
	if found < 100 {
		t.Errorf("試した範囲が %d 個しか無い", found)
	}
}
