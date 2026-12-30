package diff

import "sort"

// LineKind は、片側の画面に出す行の、差分の色の種類である（基本設計 6.8 の diff.add と diff.change）。
type LineKind int

const (
	// LineChanged は、両側に行がある塊の行で、内容が違う行である（Vim の DiffChange）。
	LineChanged LineKind = iota + 1
	// LineOnlyHere は、この側にだけある行である（Vim の DiffAdd）。もう片側には、同じ位置に詰め物の行を描く。
	LineOnlyHere
)

// Mark は、片側の 1 行の差分の色である。
type Mark struct {
	// Line は、0 から数えた行の番号である。
	Line int
	Kind LineKind
	// Other は、Kind が LineChanged のとき、行の中の差分（Inline）を比べる、もう片側の行の番号である。
	// 塊の中の同じ順番の行どうしを比べる（Vim の DiffText と同じ組み方）。比べる行が無ければ -1 である。
	Other int
}

// Layout は、片側の画面の行の並び（差分の色と、詰め物の行の位置）である（基本設計 6.8。FR-99、FR-100）。
//
// 画面の行は、テキストの各行の前に、その行の上に描く詰め物の行（Vim の diff の filler）を並べたものである。
// 最後の行の下の詰め物は、行の番号 Lines（画面に出す行の数）の位置に置く。
// 0 行のテキスト（空のファイル）も、画面には空の行 1 つが出るので、Lines は 1 である。
//
// 両側の Layout は、画面の行の数（Rows）が等しく、同じ番号の画面の行どうしが対応する。
// 塊 1 つは、両側の範囲の長いほうの行数を両側で占め、短いほうの側は、塊の行の下（塊の次の行の上）に、長さの差だけ詰め物を描く。
// 0 行のテキストの側は、Hunk の doc の規則で、空の行を変えた行とし、詰め物を 1 行少なくする。
type Layout struct {
	// Lines は、この側の画面に出す行の数（テキストの行の数。0 行なら 1）である。
	Lines int
	// Marks は、色を付ける行を、行の番号の順に並べたものである。
	Marks []Mark
	// fillAt と fillCum は、詰め物を描く行の番号（昇順）と、その行までの詰め物の数の累計（その行の分を含む）である。
	fillAt  []int
	fillCum []int
	// hunks は、塊ごとの画面の行の範囲（Result.Hunks と同じ順。両側で同じ）で、hunkCum は、その塊までの行の数の累計（その塊の分を含む）である。
	hunks   []Span
	hunkCum []int
}

// Layout は、side の側の画面の行の並びを返す。
// 計算量は塊の数と、塊の中の行の数に比例する。
func (r *Result) Layout(side Side) Layout {
	n := r.lineCount(side)
	l := Layout{Lines: max(n, 1)}
	addFill := func(line, k int) {
		if k <= 0 {
			return
		}
		if m := len(l.fillAt); m > 0 && l.fillAt[m-1] == line {
			l.fillCum[m-1] += k
			return
		}
		prev := 0
		if m := len(l.fillCum); m > 0 {
			prev = l.fillCum[m-1]
		}
		l.fillAt = append(l.fillAt, line)
		l.fillCum = append(l.fillCum, prev+k)
	}
	other := side.Other()
	changed := 0
	for _, h := range r.Hunks {
		s, o := h.Span(side), h.Span(other)
		// 塊の始まりより前の詰め物は、前の塊までに足した分だけである。
		row := s.Start + l.fillThrough(l.Lines)
		rows := max(s.Len(), o.Len())
		changed += rows
		l.hunks, l.hunkCum = append(l.hunks, Span{Start: row, End: row + rows}), append(l.hunkCum, changed)
		for i := range s.Len() {
			m := Mark{Line: s.Start + i, Kind: LineOnlyHere, Other: -1}
			if i < o.Len() {
				m.Kind, m.Other = LineChanged, o.Start+i
			}
			l.Marks = append(l.Marks, m)
		}
		fill := o.Len() - s.Len()
		if n == 0 {
			// 空のファイルの側は、画面に出る空の行を変えた行にし、詰め物を 1 行少なくする（Hunk の doc）。
			l.Marks = append(l.Marks, Mark{Line: 0, Kind: LineChanged, Other: -1})
			fill--
		}
		// 塊の後ろにテキストの行が無ければ（末尾の塊と、空のファイル）、最後の行の下に描く。
		pos := s.End
		if pos >= n {
			pos = l.Lines
		}
		addFill(pos, fill)
	}
	return l
}

// Fill は、行 line の上に描く詰め物の行の数を返す。line が Lines なら、最後の行の下の詰め物の数である。
func (l Layout) Fill(line int) int {
	i := sort.SearchInts(l.fillAt, line)
	if i == len(l.fillAt) || l.fillAt[i] != line {
		return 0
	}
	if i == 0 {
		return l.fillCum[0]
	}
	return l.fillCum[i] - l.fillCum[i-1]
}

// Fills は、詰め物を描く行の番号から、その行の上に描く詰め物の行の数への対応を返す（Fill の全部）。
func (l Layout) Fills() map[int]int {
	out := make(map[int]int, len(l.fillAt))
	prev := 0
	for i, line := range l.fillAt {
		out[line] = l.fillCum[i] - prev
		prev = l.fillCum[i]
	}
	return out
}

// fillThrough は、行 line まで（line の上の分を含む）の詰め物の数の合計を返す。
func (l Layout) fillThrough(line int) int {
	i := sort.Search(len(l.fillAt), func(i int) bool { return l.fillAt[i] > line })
	if i == 0 {
		return 0
	}
	return l.fillCum[i-1]
}

// Row は、行 line が出る画面の行の番号（最初の画面の行を 0 とする）を返す。line の上の詰め物の行は、この番号の直前に並ぶ。
func (l Layout) Row(line int) int {
	return line + l.fillThrough(line)
}

// Rows は、画面の行の数（行と、すべての詰め物の行）を返す。
func (l Layout) Rows() int {
	return l.Lines + l.fillThrough(l.Lines)
}

// LineAtRow は、画面の行 row が、どの行の上の詰め物か、その行そのものかを返す。
// line は、row 以降で最初に出る行で、fill は、row から line の直前までの詰め物の行の数（row が line そのものなら 0）である。
// 表示の最初の画面の行を row にするスクロールの位置（行 line の上の詰め物を下から fill 行だけ見せる）を、両側でそろえるのに使う（FR-100）。
// row が最後の行より後ろ（最後の行の下の詰め物か、画面の行の外）なら、最後の行と 0 を返す。負なら 0 行目と、その上の詰め物の全部を返す。
func (l Layout) LineAtRow(row int) (line, fill int) {
	if row < 0 {
		return 0, l.Fill(0)
	}
	// Row は line について狭義に増えるので、Row(line) >= row となる最初の行を二分探索で求める。
	line = sort.Search(l.Lines, func(i int) bool { return l.Row(i) >= row })
	if line >= l.Lines {
		return l.Lines - 1, 0
	}
	return line, l.Row(line) - row
}

// LinesIn は、画面の行 [first, end) に出る行の範囲 [start, stop) を返す。詰め物の行だけなら、start と stop は同じである。
func (l Layout) LinesIn(first, end int) (start, stop int) {
	start = sort.Search(l.Lines, func(i int) bool { return l.Row(i) >= first })
	stop = start + sort.Search(l.Lines-start, func(i int) bool { return l.Row(start+i) >= end })
	return start, stop
}

// HunkRows は、i 番目の塊（Result.Hunks）が占める画面の行の範囲を返す。両側で同じである。
func (l Layout) HunkRows(i int) Span { return l.hunks[i] }

// Unchanged は、塊に入らない画面の行の並びから、塊の前後の context 行を除いて残る、2 行以上の範囲を、上から並べて返す。両側で同じである。
// 塊が無ければ nil を返す。詰め物の行は塊に入るので、返す範囲の行は、両側ともテキストの行である。
// 範囲の決め方は、Neovim 0.12.5 の foldmethod=diff（context は 'diffopt' の context）と同じである。
//
// req: FR-533
func (l Layout) Unchanged(context int) []Span {
	if len(l.hunks) == 0 {
		return nil
	}
	var out []Span
	start := 0
	add := func(end int) {
		if end-start >= 2 {
			out = append(out, Span{Start: start, End: end})
		}
	}
	for _, h := range l.hunks {
		add(h.Start - context)
		start = h.End + context
	}
	add(l.Rows())
	return out
}

// Changed は、画面の行 [first, end) のうち、塊に入る行（詰め物を含む）の数を返す。両側で同じである。
func (l Layout) Changed(first, end int) int {
	// through は、画面の行 row より前の、塊に入る行の数である。
	through := func(row int) int {
		i := sort.Search(len(l.hunks), func(i int) bool { return l.hunks[i].End >= row })
		n := 0
		if i > 0 {
			n = l.hunkCum[i-1]
		}
		if i < len(l.hunks) {
			n += max(row-l.hunks[i].Start, 0)
		}
		return n
	}
	return through(max(end, first)) - through(first)
}

// Fold は、折りたたんだ画面の行の範囲 closed（上から並べ、重ならない）を、それぞれ 1 行に詰めた並びと、詰めた後の詰め物の数を返す
// （FR-507。基本設計 6.8 の「見比べの間の折りたたみ」）。
//
// 閉じた範囲の 1 行は、範囲の中にこの側の行があれば最初の行で、無ければ詰め物の行である。範囲の中のほかの行と詰め物は隠す。
// folded の行の番号は、隠した行を除いて数えた番号（fold.Table の Index）で、Marks と塊は持たない。fills は、詰め物を描く行の番号
// （詰める前の番号）から、その行の上に描く詰め物の行の数への対応（Fills と同じ形）である。
// 両側の folded は、画面の行の数が等しく、同じ番号の画面の行どうしが対応する。
//
// req: FR-507
func (l Layout) Fold(closed []Span) (folded Layout, fills map[int]int) {
	// hides は、閉じた範囲 g が隠す、この側の行の数である。
	hides := func(g Span) int {
		start, stop := l.LinesIn(g.Start, g.End)
		return max(stop-start-1, 0)
	}
	fills = make(map[int]int, len(l.fillAt))
	next, hidden, prev, cum := 0, 0, 0, 0
	for i, line := range l.fillAt {
		// 行 line の上の詰め物が占める画面の行は [start, end) である。
		start, end := line+prev, line+l.fillCum[i]
		prev = l.fillCum[i]
		for ; next < len(closed) && closed[next].End <= start; next++ {
			hidden += hides(closed[next])
		}
		n, before := end-start, hidden
		for k := next; k < len(closed) && closed[k].Start < end; k++ {
			g := closed[k]
			n -= min(g.End, end) - max(g.Start, start)
			switch {
			case g.Start >= start && g.End <= end:
				n++ // この側の行が無い
			case g.End <= end:
				before += hides(g)
			}
		}
		if n > 0 {
			cum += n
			folded.fillAt, folded.fillCum = append(folded.fillAt, line-before), append(folded.fillCum, cum)
			fills[line] = n
		}
	}
	for ; next < len(closed); next++ {
		hidden += hides(closed[next])
	}
	folded.Lines = l.Lines - hidden
	return folded, fills
}
