package scroll

import (
	"math/rand/v2"
	"testing"
)

// heights は、行ごとの高さを並べた Lines である。
type heights []int

func (h heights) LineCount() int { return len(h) }
func (h heights) Rows(l int) int { return h[l] }

// flat は、行 l の k 番目の見た目の行の、バッファの先頭からの行数を返す。
func (h heights) flat(l, k int) int {
	for i := range l {
		k += h[i]
	}
	return k
}

// pos は、バッファの先頭から n 行目の見た目の行の、行と、その中の見た目の行を返す。
func (h heights) pos(n int) (l, k int) {
	for n >= h[l] {
		n -= h[l]
		l++
	}
	return l, n
}

// 見た目の行の単位の縦の位置は、行の高さを足して作った 1 本の並びの上の位置と、いつも同じに動く。
// KeepVisible は、カーソルを余白を残して窓に入れ、入っていれば動かさない。InView が返す位置では、KeepVisible は動かさない。
//
// req: FR-503
func TestSmoothMatchesFlatRows(t *testing.T) {
	rng := rand.New(rand.NewPCG(830, 1)) //nolint:gosec // 再現できる乱数でよい
	for i := range 20000 {
		lines := make(heights, 1+rng.IntN(12))
		for l := range lines {
			lines[l] = 1 + rng.IntN(1+rng.IntN(30))
		}
		total := lines.flat(len(lines), 0)
		v := &View{Lines: lines, Height: 1 + rng.IntN(12), Margin: rng.IntN(8), Smooth: true}
		if rng.IntN(2) == 0 {
			v.Marker = 3
		}
		v.Top = rng.IntN(len(lines))
		v.Skip = rng.IntN(lines[v.Top])
		h := v.Height
		at := func() int { return lines.flat(v.Top, v.Skip) }

		v.LimitEnd()
		start, n, down := at(), rng.IntN(40), rng.IntN(2) == 0
		want := max(start-n, 0)
		if down {
			// 最後の見た目の行の上に、余白か、印の下でない 1 行を残す。
			keep := min(v.Margin, (h-1)/2)
			want = max(min(start+n, total-1-keep), 0)
			if _, k := lines.pos(want); keep == 0 && v.Marker > 0 && h > 1 && k > 0 && want == total-1 {
				want--
			}
		}
		if moved := v.ScrollRows(down, n); at() != want || moved != (want != start) {
			t.Fatalf("%d: ScrollRows(%v, %d): %d から %d（%v）, want %d", i, down, n, start, at(), moved, want)
		}
		if got := v.TailShown(); got != (at()+h >= total) {
			t.Fatalf("%d: TailShown = %v: 最初の行 %d 窓 %d 全体 %d", i, got, at(), h, total)
		}
		if l, k := v.Edge(true); lines.flat(l, k) != min(at()+h, total)-1 {
			t.Fatalf("%d: Edge = %d,%d", i, l, k)
		}

		cl := rng.IntN(len(lines))
		ck, x := rng.IntN(lines[cl]), rng.IntN(6)
		// 窓の中へ入れたカーソルは、窓を動かさない。
		l, k := v.InView(cl, ck)
		if row := lines.flat(l, k) - at(); row < 0 || row >= h {
			t.Fatalf("%d: InView は窓の外 %d", i, row)
		}
		before := at()
		if h > 1 || v.Skip == 0 {
			v.KeepVisible(l, k, x, v.Margin)
			if at() != before {
				t.Fatalf("%d: InView の位置で窓が動いた: %d から %d（窓 %d 余白 %d 全体 %d）", i, before, at(), h, v.Margin, total)
			}
		}

		v.KeepVisible(cl, ck, x, v.Margin)
		c, so := lines.flat(cl, ck), min(v.Margin, (h-1)/2)
		row := c - at()
		if row < min(so, c) || row > h-1-min(so, total-1-c) {
			t.Fatalf("%d: KeepVisible の後のカーソルは窓の %d 行目（窓 %d 余白 %d 全体 %d カーソル %d）", i, row, h, so, total, c)
		}
		if v.Skip > 0 && row == 0 && x < v.Marker && h > 1 {
			t.Fatalf("%d: カーソルが印の下にある", i)
		}
		before = at()
		v.KeepVisible(cl, ck, x, v.Margin)
		if at() != before {
			t.Fatalf("%d: 2 回目の KeepVisible で動いた", i)
		}

		v.Fill()
		if want := min(before, max(total-h, 0)); at() != want {
			t.Fatalf("%d: Fill = %d, want %d", i, at(), want)
		}
	}
}

// 末尾のカーソルに合わせると、窓の大きさによらず、最後の見た目の行が窓の一番下に来る（中身が窓より少なければ先頭から見せる）。
//
// req: FR-503
func TestSmoothTail(t *testing.T) {
	for _, lines := range []heights{{1}, {30}, {1, 30}, {30, 1}, {3, 30, 2, 1}, {5, 5, 5}} {
		for h := 1; h < 12; h++ {
			for _, margin := range []int{0, 5, 100} {
				v := &View{Lines: lines, Height: h, Margin: margin, Smooth: true, Marker: 3}
				last := len(lines) - 1
				v.KeepVisible(last, lines[last]-1, 50, margin)
				if got, want := lines.flat(v.Top, v.Skip), max(lines.flat(len(lines), 0)-h, 0); got != want {
					t.Errorf("%v 窓 %d 余白 %d: 最初の行 %d, want %d", lines, h, margin, got, want)
				}
			}
		}
	}
}
