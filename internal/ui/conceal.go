package ui

import (
	"cmp"
	"math"
	"slices"
	"sort"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
)

// 隠した範囲（拡張機能の conceal/set。FR-367〜FR-369。基本設計 6.1 の「隠した範囲」）。
//
// 拡張機能が隠した範囲の文字は、画面に描かず、後ろの本文を左へ詰める（Neovim 0.12.5 の extmark の conceal に "" を付け、
// conceallevel を 3 にしたときの見え方）。行の文字を画面の列に並べる走査（lineWalk）が隠した文字を返さないので、描画、カーソルの列、
// 折り返し、望みの列、マウスの位置、検索の一致を集める範囲は、どれも隠した後の見た目で数える。Neovim 0.12.5 は、隠した文字も
// 折り返しの幅に数える（docs/vim-differences.md）。
//
// 範囲の端が文字（後に続く結合文字を含む 1 文字。glyph）の途中を指すときは、仮想テキスト（FR-231）の位置と同じく、その文字の位置として扱う。
// 始まりが文字の途中ならその文字から隠し、終わりが文字の途中ならその文字は隠さない。
// 範囲の中の位置に付けた inline の仮想テキストは隠さず、範囲の後ろの最初の見える文字の前に出す。拡張機能は、隠した範囲の始まりに
// inline の仮想テキストを置いて、範囲の代わりの文字列（Neovim の conceal の 1 文字に当たるもの）を出せる。
//
// 持ち方は仮想テキスト（virtuallayer.go）と同じく、拡張機能ごとの ConcealLayer に行ごとに分けて持ち、バッファの全体（Conceals）は
// その並びとして持つ。描画と列の数え方は、行の番号で引いた範囲を、行のテキストの文字の境界に丸めて重なりをまとめた形（concealSpans）で読む。

// ConcealLayer は、1 つの拡張機能の隠した範囲を行ごとに分けたものである。NewConcealLayer で作り、ApplyEdit で編集に合わせてずらす。
type ConcealLayer struct {
	// lines は、隠した範囲のある行を、行の番号の順に並べたものである。
	lines []concealLine
}

// concealLine は、1 つの拡張機能の、1 行の隠した範囲である。
type concealLine struct {
	line  int
	spans []byteSpan // 始まりの順。重なってもよい。どれも空でない
}

// byteSpan は、行の中のバイトの半開の範囲 [start, end) である。
type byteSpan struct{ start, end int }

// NewConcealLayer は、1 つの拡張機能の隠す範囲の一覧 rs を行ごとに分ける。lines は描くテキストの行数で、その外の行の範囲は捨てる。
// 始まりと終わりの行が違う範囲、空の範囲、負の位置を含む範囲は捨てる（拡張機能 API の ext.ConcealSetParams.Validate が断っている）。
//
// req: FR-367
func NewConcealLayer(rs []buffer.Range, lines int) *ConcealLayer {
	byLine := map[int][]byteSpan{}
	for _, r := range rs {
		n := r.Start.Line
		if n < 0 || n >= lines || r.End.Line != n || r.Start.Byte < 0 || r.End.Byte <= r.Start.Byte {
			continue
		}
		byLine[n] = append(byLine[n], byteSpan{start: r.Start.Byte, end: r.End.Byte})
	}
	l := &ConcealLayer{lines: make([]concealLine, 0, len(byLine))}
	for n, spans := range byLine {
		sortSpans(spans)
		l.lines = append(l.lines, concealLine{line: n, spans: spans})
	}
	slices.SortFunc(l.lines, func(a, b concealLine) int { return cmp.Compare(a.line, b.line) })
	return l
}

// sortSpans は、範囲を始まりの順（同じなら終わりの順）に並べる。
func sortSpans(spans []byteSpan) {
	slices.SortFunc(spans, func(a, b byteSpan) int { return cmp.Or(cmp.Compare(a.start, b.start), cmp.Compare(a.end, b.end)) })
}

// Empty は、隠した範囲が 1 つも無いかを返す。l が nil でもよい。
func (l *ConcealLayer) Empty() bool { return l == nil || len(l.lines) == 0 }

// Clip は、lines 行目以降の行の範囲を捨てる。
func (l *ConcealLayer) Clip(lines int) {
	l.lines = l.lines[:l.find(lines)]
}

// find は、行の番号が n 以上の最初の lines の添字を返す。
func (l *ConcealLayer) find(n int) int {
	i, _ := slices.BinarySearchFunc(l.lines, n, func(e concealLine, n int) int { return cmp.Compare(e.line, n) })
	return i
}

// line は、n 行目の範囲を返す。無ければ nil を返す。
func (l *ConcealLayer) line(n int) []byteSpan {
	i := l.find(n)
	if i >= len(l.lines) || l.lines[i].line != n {
		return nil
	}
	return l.lines[i].spans
}

// ApplyEdit は、バッファに適用した編集 ed に合わせて、範囲をずらす。変えたかを返す。
// 編集の範囲の行の範囲は、始まりと終わりをずらして行ごとに分け直し、編集の範囲より後ろの行は、増減した行の数を行の番号に足す。
//
// ずらし方は Neovim 0.12.5 の extmark の既定（始まりは right_gravity、終わりは end_right_gravity が偽）に合わせる。
// 範囲の始まりへの挿入は範囲の前に、終わりへの挿入は範囲の後ろに入り、どちらも隠さない。範囲の内側への挿入は範囲を広げて隠す。
// ずらした後に空になった範囲と、改行を入れて始まりと終わりの行が分かれた範囲は捨てる（後者は、拡張機能が一覧を送り直すまで隠さない）。
//
// req: FR-367
func (l *ConcealLayer) ApplyEdit(ed buffer.Edit) bool {
	if l.Empty() {
		return false
	}
	s, e := ed.Range.Start, ed.Range.End
	newEnd := editEnd(ed)
	delta := newEnd.Line - e.Line
	i0, i1 := l.find(s.Line), l.find(e.Line+1)
	if i0 == i1 && delta == 0 {
		return false
	}
	for i := i1; i < len(l.lines); i++ {
		l.lines[i].line += delta
	}
	if i0 == i1 {
		return true
	}
	byLine := map[int][]byteSpan{}
	for _, cl := range l.lines[i0:i1] {
		for _, sp := range cl.spans {
			a := shiftVirtual(buffer.Position{Line: cl.line, Byte: sp.start}, ed, newEnd)
			b := shiftLeft(buffer.Position{Line: cl.line, Byte: sp.end}, ed, newEnd)
			if a.Line != b.Line || b.Byte <= a.Byte {
				continue
			}
			byLine[a.Line] = append(byLine[a.Line], byteSpan{start: a.Byte, end: b.Byte})
		}
	}
	moved := make([]concealLine, 0, len(byLine))
	for n, spans := range byLine {
		sortSpans(spans)
		moved = append(moved, concealLine{line: n, spans: spans})
	}
	slices.SortFunc(moved, func(a, b concealLine) int { return cmp.Compare(a.line, b.line) })
	l.lines = slices.Replace(l.lines, i0, i1, moved...)
	return true
}

// shiftLeft は、範囲の終わりの位置 p を、編集 ed（入れたテキストの終わりは newEnd）の後のテキストの位置へずらす。
// shiftVirtual と違い、編集の範囲の中か端の位置は、範囲の始まり（入れたテキストの前）に寄せる（Neovim の extmark の end_right_gravity が偽のとき）。
func shiftLeft(p buffer.Position, ed buffer.Edit, newEnd buffer.Position) buffer.Position {
	s, end := ed.Range.Start, ed.Range.End
	switch {
	case !s.Less(p):
		return p
	case !end.Less(p):
		return s
	case p.Line == end.Line:
		return buffer.Position{Line: newEnd.Line, Byte: newEnd.Byte + p.Byte - end.Byte}
	}
	return buffer.Position{Line: p.Line + newEnd.Line - end.Line, Byte: p.Byte}
}

// Conceals は、1 つのバッファの隠した範囲の全体（拡張機能ごとの ConcealLayer の並び）である。
// LineLayout.Conceal に入れて渡し、描画、望みの列、折り返しの数え方が同じ値を読む。nil は隠した範囲が無いことを表す。
//
// 中身は持ち主が SetLayers と Changed で変える。表示の位置を決め直すかの判定（topKey）は、変えるたびに進む世代の番号（Gen）で見分ける。
type Conceals struct {
	layers []*ConcealLayer
	gen    uint64
	// memo は、行の番号ごとの、最後に引いた行のテキストと、そのテキストの文字の境界に丸めた範囲の覚えである。Changed で捨てる。
	memo map[int]concealMemo
}

// concealMemo は、Conceals.spans の覚えである。
type concealMemo struct {
	text  string
	spans []byteSpan
}

// NewConceals は、1 つの拡張機能の範囲 rs だけからなる Conceals を返す（NewConcealLayer と SetLayers の組）。
// lines は描くテキストの行数である。範囲が無ければ nil を返す。
func NewConceals(rs []buffer.Range, lines int) *Conceals {
	l := NewConcealLayer(rs, lines)
	if l.Empty() {
		return nil
	}
	c := &Conceals{}
	c.SetLayers([]*ConcealLayer{l})
	return c
}

// SetLayers は、拡張機能ごとの範囲の並びを layers にする。空の ConcealLayer は除く。layers の中身は、この後も持ち主が ApplyEdit で
// 変えてよく、変えたら Changed を呼ぶ。
func (c *Conceals) SetLayers(layers []*ConcealLayer) {
	c.layers = c.layers[:0]
	for _, l := range layers {
		if !l.Empty() {
			c.layers = append(c.layers, l)
		}
	}
	c.Changed()
}

// Changed は、並びの ConcealLayer のどれかを変えたことを知らせ、覚えを捨てて、世代の番号を進める。
func (c *Conceals) Changed() {
	c.gen++
	clear(c.memo)
}

// Empty は、隠した範囲が 1 つも無いかを返す。c が nil でもよい。
func (c *Conceals) Empty() bool {
	if c == nil {
		return true
	}
	for _, l := range c.layers {
		if !l.Empty() {
			return false
		}
	}
	return true
}

// Gen は、中身の世代の番号である。中身を変えるたびに進む。c が nil なら 0 を返す。
func (c *Conceals) Gen() uint64 {
	if c == nil {
		return 0
	}
	return c.gen
}

// spans は、n 行目（テキスト s）の隠す範囲を、s の文字の境界に丸め、重なりと隣り合いをまとめて、始まりの順に並べて返す。無ければ nil を返す。
// c が nil でもよい。
//
// 丸め方は FR-231 の仮想テキストの位置と同じく、文字の途中を指す端をその文字の位置にする（始まりも終わりも、その文字の最初のバイトへ寄せる）。
// 丸めた後の範囲は、範囲の中に最初のバイトがある文字をちょうど含む。行の長さより後ろは行の長さで切る。
// s は行の先頭からの部分でもよい（Columns の doc）。そのときは部分の外を切る。
//
// 同じ行を同じテキストで続けて引くと、前の結果を返す。時間は、範囲のある行では行の長さに比例し、範囲の無い行では拡張機能の数と、
// 範囲のある行の数の対数に比例する。
//
// req: FR-368
func (c *Conceals) spans(n int, s string) []byteSpan {
	if c == nil {
		return nil
	}
	var raw []byteSpan
	count := 0
	for _, l := range c.layers {
		if sp := l.line(n); sp != nil {
			raw = sp
			count++
		}
	}
	if count == 0 {
		return nil
	}
	if m, ok := c.memo[n]; ok && m.text == s {
		return m.spans
	}
	if count > 1 {
		raw = nil
		for _, l := range c.layers {
			raw = append(raw, l.line(n)...)
		}
		sortSpans(raw)
	}
	out := alignSpans(raw, s)
	if c.memo == nil {
		c.memo = map[int]concealMemo{}
	}
	c.memo[n] = concealMemo{text: s, spans: out}
	return out
}

// alignSpans は、始まりの順に並べた範囲 raw を、行 s の文字の境界に丸め（Conceals.spans の doc）、空になったものを捨て、
// 重なるか隣り合う範囲をまとめる。
// 隣り合う範囲をまとめても、どの文字を隠すかは変わらない（どちらかの範囲に最初のバイトがある文字が、まとめた範囲に最初のバイトがある文字である）。
func alignSpans(raw []byteSpan, s string) []byteSpan {
	starts := glyphStarts(s)
	floor := func(b int) int {
		if b >= len(s) {
			return len(s)
		}
		// starts の中で b 以下の最大のもの。starts[0] は 0 である。
		return starts[sort.SearchInts(starts, b+1)-1]
	}
	var out []byteSpan
	for _, r := range raw {
		a, b := floor(r.start), floor(r.end)
		if a >= b {
			continue
		}
		if k := len(out) - 1; k >= 0 && a <= out[k].end {
			out[k].end = max(out[k].end, b)
			continue
		}
		out = append(out, byteSpan{start: a, end: b})
	}
	return out
}

// glyphStarts は、行 s の文字（後に続く結合文字を含む 1 文字。nextGlyph と同じ区切り）の最初のバイトの位置を、先頭から並べて返す。
// 空の行では 0 だけを返す。
func glyphStarts(s string) []int {
	out := []int{0}
	for off := 0; off < len(s); {
		off += nextGlyph(s, off, 0, DefaultTabStop).size
		if off < len(s) {
			out = append(out, off)
		}
	}
	return out
}

// Hidden は、n 行目（テキスト line）の byteOff の位置の文字（byteOff を最初のバイトか途中に含む文字）を隠しているかを返す。
// c が nil でもよい。行の長さ以上の byteOff は隠していない。
// internal/command の State.Conceal に差し込み、ノーマルモードとビジュアルモードのカーソルを隠した文字の上に置かないのに使う（FR-370）。
func (c *Conceals) Hidden(n int, line string, byteOff int) bool {
	spans := c.spans(n, line)
	if len(spans) == 0 || byteOff < 0 || byteOff >= len(line) {
		return false
	}
	i := sort.Search(len(spans), func(i int) bool { return spans[i].end > byteOff })
	return i < len(spans) && spans[i].start <= byteOff
}

// noConceal は、lineWalk の、次に隠す範囲の始まりが無いことを表す値である。
const noConceal = math.MaxInt
