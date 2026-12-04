package ui

import (
	"cmp"
	"iter"
	"math"
	"slices"
	"strings"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
)

// 範囲の色を編集に合わせてずらす持ち方（FR-383。基本設計 6.1 の「範囲の色のずらし方」）。
//
// 1 つの拡張機能の一覧は、届いたときに表（decoTable）を 1 回だけ作る。10 万行の JSON の一覧（80 万の範囲）では作るのに数十 ms かかる（#74）ので、
// 編集のたびには作り直さない。編集では、表を変えずに、その上に次の 2 つを持ってずらす（DecoLayer）。
//
//   - segs: 今の行のうち、表の行をそのまま使える区間（今の行 [lo, hi) は表の base 行目から）。編集の範囲より後ろの区間は、増減した行の数を足すだけにする
//   - over: 編集で中身の変わった行の、ずらした後の範囲。segs に入らない行のうち、範囲のある行だけを持つ
//
// 編集の時間は、編集の範囲の始まりの行と終わりの行の範囲の数と、segs と over のうち編集より後ろのものの数に比例し、一覧の大きさに比例しない。
// segs と over の要素は、どちらも今の行ごとに高々 1 つなので、拡張機能が次の一覧を送らないまま編集が続いても、行の数と範囲の数で頭打ちになる。
// 次の一覧が届けば、層ごと置き換わる。
//
// ずらし方は、範囲を 1 つずつ丸ごとずらしたときと同じにし、仮想テキストと隠した範囲（virtuallayer.go、conceal.go）と同じく
// Neovim 0.12.5 の extmark の既定に合わせる（範囲の始まりは right_gravity、終わりは end_right_gravity が偽）。範囲の始まりへの挿入は範囲の前に、
// 終わりへの挿入は範囲の後ろに入り、内側への挿入は範囲を広げる。ずらした後に空になった範囲は捨てる（描くものが無いのは extmark と同じ）。
//
// 行をまたぐ範囲は、行ごとの部分に分けて持つ。部分の端のうち、前の行から続く行頭（contStart）は「範囲の始まりがこの行より前にある」こと、
// 次の行へ続く行末（math.MaxInt）は「範囲の終わりがこの行より後ろにある」ことを表す。範囲の本当の始まりと終わりの位置は持たないので、
// 編集で消えた位置に掛かる部分は、同じ範囲（order が同じ）の、編集の始まりの行の部分から、本当の始まりが編集の始まりより前かを決める
// （decoShift.start）。
//
// 範囲の色に固有の扱いは、1 行の中のテキストを、改行を含まないテキストで置き換える編集（r、~、gU、:s など）である。置き換えた範囲の始まりの位置は
// そのまま、終わりの位置は入れたテキストの終わりへ移し、間の位置は始まりからのバイト数を保つ（入れたテキストの長さで切る。lineRepl.pos）。
// 同じ長さの置き換えでは、どの範囲も同じ列に残る（何もしない）。extmark の既定のままでは、r で語の最初の文字を替えると、その文字が語の範囲から外れ、
// 語の全体を 1 つの編集で替えると、語の範囲が空になって消える。間の位置をバイト数で保つので、置き換えたテキストに多バイトの文字があると、
// 範囲の端が文字の途中を指すことがある。描画は、端が途中を指す文字を範囲に含める（sweep.advance。始まりも終わりも、その文字を含める側に丸める）。

// DecoLayer は、1 つの拡張機能の範囲の色の一覧を、編集に合わせてずらせる形で持つものである（このファイルの doc）。
// NewDecoLayerSeq で作り、ApplyEdits で編集に合わせてずらし、NewDecorationLayers で並べて描画に渡す。
type DecoLayer struct {
	base *decoTable
	segs []decoSeg  // lo の順。重ならない
	over []decoLine // line の順
	// spans、ends、pieces、lines は、ApplyEdit が使い回す作業の領域である（:%s のように 1 つの変更に数千の編集があっても、編集ごとに割り当てない）。
	spans, ends []decoSpan
	pieces      []linePiece
	lines       []decoLine
	// nearOver と nearSeg は、applyReplace が前に引いた over と segs の添字の次である。ApplyEdits は前から後ろへ当てるので、
	// 次の置き換えの行はその近くにある（findOverNear、findSegNear）。
	nearOver, nearSeg int
	// rest は、ApplyEdits の列のうち、まだ当てていない編集の数である。applyReplace が over と segs を伸ばすとき、
	// 残りの置き換えの分をまとめて確保するのに使う（:%s の 2.5 万の行で、伸ばすたびに写す手間が、置き換えの時間の大半だった。#543）。
	rest int
}

// decoSeg は、今の行 [lo, hi) が、表の base 行目からの行と同じ範囲を持つことを表す。
type decoSeg struct{ lo, hi, base int }

// decoLine は、編集で中身の変わった 1 行の範囲である。spans は開始の順に並べる。
//
// 1 行の中の置き換え（decoShift.repl）は、範囲をすぐにはずらさず、元の範囲（fromBase なら表の baseLine 行目、そうでなければ spans）と
// 置き換えの列 reps を覚えておき、その行を初めて引いたときにずらす（settle）。:%s は数千の行を置き換えるが、描くのは窓の中の行だけなので、
// 置き換えのたびに行の範囲をなめると、キーから画面までの時間が置き換えた行の数に比例して延びる。
// reps は maxReps を超えたらその場で当てる。描かない行に、置き換えが上限なく溜まらないようにするためである。
// reps は要素の中に持つ（:%s の 2.5 万の行で、行ごとにスライスを割り当てる時間が、置き換えの時間の半分ほどだった。#543）。
type decoLine struct {
	line     int
	spans    []decoSpan
	baseLine int
	fromBase bool
	nreps    uint8 // reps のうち使っている数
	reps     [maxReps]packedRepl
}

// maxReps は、decoLine.reps に覚えておく置き換えの数の上限である。
const maxReps = 4

// lineRepl は、行の中のバイト [start, end) を n バイトのテキストで置き換えたことを表す。
type lineRepl struct{ start, end, n int }

// packedRepl は、decoLine.reps に覚えておく lineRepl である。要素を小さくするため int32 で持つ。
type packedRepl struct{ start, end, n int32 }

// pack は、r を packedRepl にする。int32 に収まらない（2 GiB を超える行の）置き換えは false を返す（覚えずにその場で当てる）。
func (r lineRepl) pack() (packedRepl, bool) {
	if max(r.start, r.end, r.n) > math.MaxInt32 {
		return packedRepl{}, false
	}
	return packedRepl{start: int32(r.start), end: int32(r.end), n: int32(r.n)}, true //nolint:gosec // 上で範囲を確かめた
}

func (p packedRepl) unpack() lineRepl {
	return lineRepl{start: int(p.start), end: int(p.end), n: int(p.n)}
}

// pos は、置き換えの前の行のバイト x（contStart と math.MaxInt を除く）を、置き換えの後の位置へずらす（このファイルの doc）。
func (r lineRepl) pos(x int) int {
	switch {
	case x <= r.start:
		return x
	case x < r.end:
		return r.start + min(x-r.start, r.n)
	}
	return x - r.end + r.start + r.n
}

// settle は、over[i] の覚えておいた置き換えを当てて、spans を今の範囲にする。
func (l *DecoLayer) settle(i int) {
	dl := &l.over[i]
	if !dl.fromBase && dl.nreps == 0 {
		return
	}
	spans := dl.spans
	if dl.fromBase {
		spans = l.base.appendLineRows(nil, dl.baseLine, false)
	}
	for _, p := range dl.reps[:dl.nreps] {
		spans = replSpans(spans, p.unpack())
	}
	dl.spans, dl.fromBase, dl.nreps = spans, false, 0
}

// replSpans は、1 行の範囲 spans を、置き換え r でずらして返す。空になった範囲は捨てる。
// spans はこの行だけのもの（表から写したか、この行のために作ったもの）なので、その場で書き換える。
// 置き換えのずらし方は位置の順を保つので、開始の順は崩れない。
func replSpans(spans []decoSpan, r lineRepl) []decoSpan {
	w := 0
	for _, sp := range spans {
		if sp.start != contStart {
			sp.start = r.pos(sp.start)
		}
		if sp.end != math.MaxInt {
			sp.end = r.pos(sp.end)
		}
		if sp.end > max(sp.start, 0) {
			spans[w] = sp
			w++
		}
	}
	return spans[:w]
}

// addRepl は、over[i] に置き換え r を覚えさせる。覚えている数が maxReps に達していれば、先に当てる。
// int32 に収まらない置き換えは、覚えずにその場で当てる。
func (l *DecoLayer) addRepl(i int, r lineRepl) {
	dl := &l.over[i]
	p, ok := r.pack()
	if !ok || dl.nreps == maxReps {
		l.settle(i)
	}
	if !ok {
		dl.spans = replSpans(dl.spans, r)
		return
	}
	dl.reps[dl.nreps] = p
	dl.nreps++
}

// applyReplace は、n 行目のバイト [start, end) を k バイトのテキストで置き換えた編集（decoShift.repl）を、その行に覚えさせる（settle）。
func (l *DecoLayer) applyReplace(n, start, end, k int) bool {
	if end-start == k {
		return false // 同じ長さの置き換えは、どの位置も動かさない（lineRepl.pos が恒等になる）
	}
	r := lineRepl{start: start, end: end, n: k}
	i, ok := l.findOverNear(n)
	l.nearOver = i + 1
	if ok {
		l.addRepl(i, r)
		return true
	}
	j := l.findSegNear(n)
	if j >= len(l.segs) || l.segs[j].lo > n {
		l.nearOver, l.nearSeg = i, j
		return false // 範囲の無い行
	}
	sg := l.segs[j]
	var buf [2]decoSeg
	mid := buf[:0]
	if sg.lo < n {
		mid = append(mid, decoSeg{lo: sg.lo, hi: n, base: sg.base})
	}
	if sg.hi > n+1 {
		mid = append(mid, decoSeg{lo: n + 1, hi: sg.hi, base: sg.base + n + 1 - sg.lo})
	}
	l.nearSeg = j + len(mid) - 1 // n より後ろの区間（あれば）
	if len(mid) == 2 && len(l.segs) == cap(l.segs) {
		l.segs = slices.Grow(l.segs, l.rest)
	}
	l.segs = slices.Replace(l.segs, j, j+1, mid...)
	if len(l.over) == cap(l.over) {
		l.over = slices.Grow(l.over, l.rest)
	}
	l.over = slices.Insert(l.over, i, decoLine{line: n, fromBase: true, baseLine: sg.base + n - sg.lo})
	l.addRepl(i, r)
	return true
}

// findOverNear は、findOver と同じ値を返す。前に引いた位置（nearOver）とその次を先に確かめ、合わなければ二分探索する。
func (l *DecoLayer) findOverNear(n int) (int, bool) {
	for _, i := range [2]int{l.nearOver, l.nearOver + 1} {
		if i >= 0 && i <= len(l.over) && (i == 0 || l.over[i-1].line < n) && (i == len(l.over) || l.over[i].line >= n) {
			return i, i < len(l.over) && l.over[i].line == n
		}
	}
	return l.findOver(n)
}

// findSegNear は、findSeg と同じ値を返す。前に引いた位置（nearSeg）とその次を先に確かめ、合わなければ二分探索する。
func (l *DecoLayer) findSegNear(n int) int {
	for _, j := range [2]int{l.nearSeg, l.nearSeg + 1} {
		if j >= 0 && j <= len(l.segs) && (j == 0 || l.segs[j-1].hi <= n) && (j == len(l.segs) || l.segs[j].hi > n) {
			return j
		}
	}
	return l.findSeg(n)
}

// NewDecoLayerSeq は、1 つの一覧 hs の DecoLayer を作る。lines は、一覧の元にしたテキストの行数である。表の作り方は NewDecorations と同じである。
// イベントループの外で作ってよい（作った後に ApplyEdits で変えるのは持ち主の goroutine だけにする）。
func NewDecoLayerSeq(hs iter.Seq[Highlight], lines int) *DecoLayer {
	l := &DecoLayer{base: newDecoTable(hs, lines)}
	if lines > 0 {
		l.segs = []decoSeg{{lo: 0, hi: lines}}
	}
	return l
}

// appendRaw は、今の n 行目の範囲を、開始の順に dst へ足して返す。前の行から続く範囲の start は contStart のまま返す。
// dedup なら、表の行の、行をまたぐ範囲の間の行の部分を色の種類ごとにまとめる（描画のため。decoTable.appendLineRows）。
func (l *DecoLayer) appendRaw(dst []decoSpan, n int, dedup bool) []decoSpan {
	if i, ok := l.findOver(n); ok {
		l.settle(i)
		return append(dst, l.over[i].spans...)
	}
	if j := l.findSeg(n); j < len(l.segs) && l.segs[j].lo <= n {
		sg := l.segs[j]
		return l.base.appendLineRows(dst, sg.base+n-sg.lo, dedup)
	}
	return dst
}

// findOver は、行の番号が n 以上の最初の over の添字と、それが n 行目かを返す。
func (l *DecoLayer) findOver(n int) (int, bool) {
	return slices.BinarySearchFunc(l.over, n, func(e decoLine, n int) int { return cmp.Compare(e.line, n) })
}

// findSeg は、hi が n より大きい最初の segs の添字を返す。
func (l *DecoLayer) findSeg(n int) int {
	i, _ := slices.BinarySearchFunc(l.segs, n, func(e decoSeg, n int) int {
		if e.hi <= n {
			return -1
		}
		return 1
	})
	return i
}

// ApplyEdits は、バッファに適用した 1 つの変更の編集の列 eds（逐次の座標）に合わせて、範囲をずらす。変えたかを返す。
// 後ろから前へ離れて並んだ列（アンドゥ）は、前から後ろへの列に直してから当てる（ascendingEdits）。
//
// req: FR-383
func (l *DecoLayer) ApplyEdits(eds []buffer.Edit) bool {
	changed := false
	eds = ascendingEdits(eds)
	for k, ed := range eds {
		l.rest = len(eds) - k
		if l.ApplyEdit(ed) {
			changed = true
		}
	}
	l.rest = 0
	return changed
}

// ApplyEdit は、バッファに適用した編集 ed に合わせて、範囲をずらす。変えたかを返す。
// 編集の範囲の始まりの行と終わりの行の範囲をずらして、ずらした後の行ごとに分け直す（over）。
// 範囲の間の行の範囲は、どれも編集で消えた位置に収まるので、空になって捨てる。範囲より後ろの行は、segs と over の行の番号に増減した行の数を足す。
//
// req: FR-383
func (l *DecoLayer) ApplyEdit(ed buffer.Edit) bool {
	s, e := ed.Range.Start, ed.Range.End
	if e.Less(s) {
		return false
	}
	if s.Line == e.Line && s.Byte < e.Byte && ed.Text != "" && !strings.Contains(ed.Text, "\n") {
		return l.applyReplace(s.Line, s.Byte, e.Byte, len(ed.Text))
	}
	sh := decoShift{ed: ed, newEnd: editEnd(ed)}
	delta := sh.newEnd.Line - e.Line

	starts := l.appendRaw(l.spans[:0], s.Line, false)
	sh.startLine = starts
	pieces := sh.shiftLine(l.pieces[:0], s.Line, starts)
	ends := l.ends[:0]
	if e.Line != s.Line {
		ends = l.appendRaw(ends, e.Line, false)
		pieces = sh.shiftLine(pieces, e.Line, ends)
	}
	l.spans, l.ends, l.pieces = starts[:0], ends[:0], pieces[:0]
	i0, _ := l.findOver(s.Line)
	i1, _ := l.findOver(e.Line + 1)
	if delta == 0 && len(starts) == 0 && len(ends) == 0 && i0 == i1 && e.Line-s.Line <= 1 {
		// 行の数が変わらず、編集の範囲の行に範囲が無い（間の行が無いので、捨てる範囲も無い）。
		return false
	}

	// segs: 編集の範囲の行 [s.Line, e.Line] を除き、後ろの区間に増減した行の数を足す。
	j0 := l.findSeg(s.Line)
	j1 := l.findSeg(e.Line)
	if j1 < len(l.segs) && l.segs[j1].lo <= e.Line {
		j1++
	}
	var buf [2]decoSeg
	mid := buf[:0]
	if j0 < j1 {
		if f := l.segs[j0]; f.lo < s.Line {
			mid = append(mid, decoSeg{lo: f.lo, hi: s.Line, base: f.base})
		}
		if g := l.segs[j1-1]; g.hi > e.Line+1 {
			mid = append(mid, decoSeg{lo: sh.newEnd.Line + 1, hi: g.hi + delta, base: g.base + e.Line + 1 - g.lo})
		}
	}
	if delta != 0 {
		for k := j1; k < len(l.segs); k++ {
			l.segs[k].lo += delta
			l.segs[k].hi += delta
		}
		for k := i1; k < len(l.over); k++ {
			l.over[k].line += delta
		}
	}
	l.segs = slices.Replace(l.segs, j0, j1, mid...)
	// over: 編集の範囲の行の分を、ずらした後の行 [s.Line, newEnd.Line] の分に替える。
	l.lines = groupPieces(l.lines[:0], pieces)
	l.over = slices.Replace(l.over, i0, i1, l.lines...)
	clear(l.lines) // over へ写したので、作業の領域から範囲を指さない
	return true
}

// decoShift は、1 つの編集（1 行の中の置き換えを除く）で範囲の端をずらす手順である。
type decoShift struct {
	ed     buffer.Edit
	newEnd buffer.Position // 入れたテキストの終わり（editEnd）
	// startLine は、編集の範囲の始まりの行の範囲（ずらす前）である。行をまたぐ範囲の始まりが編集の始まりより前かを決めるのに使う（start）。
	startLine []decoSpan
}

// linePiece は、ずらした後の行と、その行の範囲である。
type linePiece struct {
	line int
	sp   decoSpan
}

// shiftLine は、今の n 行目の範囲 spans をずらし、ずらした後の行ごとの部分を dst へ足して返す。
func (sh *decoShift) shiftLine(dst []linePiece, n int, spans []decoSpan) []linePiece {
	for _, sp := range spans {
		a, b := sh.start(n, sp), sh.end(n, sp.end)
		dst = appendPieces(dst, a, b, sp)
	}
	return dst
}

// start は、n 行目の範囲 sp の始まりをずらした位置を返す。
//
// 前の行から続く部分の行頭（contStart）は、範囲の本当の始まり S がこの行より前にあることだけを表す。
// n が編集の範囲の始まりの行以前なら、S は編集の始まりより前なので動かさない（行頭のまま前の行から続く）。
// n がそれより後ろ（編集の終わりの行）なら、S が編集の始まり s より前のときだけ、範囲は編集の始まりの行から続いていて、s の前の部分を
// 始まりの行の部分が持つ。そのときは s に寄せ（入れたテキストも範囲に入る。s が行頭なら前の行から続く行頭のまま）、
// そうでなければ（S が編集で消えた位置にあった）、extmark の始まりと同じく入れたテキストの後ろ（newEnd）へ移す。
// S が s より前かは、同じ範囲（order が同じ）の始まりの行の部分が、行末まで続き、s より前から始まるかで決める。
func (sh *decoShift) start(n int, sp decoSpan) buffer.Position {
	s := sh.ed.Range.Start
	if sp.start != contStart {
		return shiftVirtual(buffer.Position{Line: n, Byte: sp.start}, sh.ed, sh.newEnd)
	}
	if n <= s.Line {
		return buffer.Position{Line: n, Byte: contStart}
	}
	if !slices.ContainsFunc(sh.startLine, func(o decoSpan) bool {
		return o.order == sp.order && o.end == math.MaxInt && (o.start == contStart || o.start < s.Byte)
	}) {
		return sh.newEnd
	}
	if s.Byte == 0 {
		return buffer.Position{Line: s.Line, Byte: contStart}
	}
	return s
}

// end は、n 行目の範囲の終わりのバイト x をずらした位置を返す。
func (sh *decoShift) end(n, x int) buffer.Position {
	s, e := sh.ed.Range.Start, sh.ed.Range.End
	if x == math.MaxInt {
		// 次の行へ続く範囲の行末は、範囲の本当の終わりがこの行より後ろにあることを表す。編集の範囲の終わりの行の行末は、
		// 入れたテキストの終わりの行の行末に移る。それより前の行の行末（編集で消えた改行）は、範囲の始まりに寄せる
		// （本当の終わりが編集の終わりより後ろなら、その部分は終わりの行の部分が持つ）。
		switch {
		case n == e.Line:
			return buffer.Position{Line: sh.newEnd.Line, Byte: math.MaxInt}
		case n < s.Line:
			return buffer.Position{Line: n, Byte: math.MaxInt}
		}
		return s
	}
	return shiftLeft(buffer.Position{Line: n, Byte: x}, sh.ed, sh.newEnd)
}

// appendPieces は、ずらした後の始まり a と終わり b の範囲（色と順は sp のもの）を、行ごとの部分に分けて dst へ足して返す。空の範囲は捨てる。
func appendPieces(dst []linePiece, a, b buffer.Position, sp decoSpan) []linePiece {
	piece := func(line, start, end int) {
		sp.start, sp.end = start, end
		dst = append(dst, linePiece{line: line, sp: sp})
	}
	switch {
	case a.Line == b.Line:
		if b.Byte > max(a.Byte, 0) {
			piece(a.Line, a.Byte, b.Byte)
		}
	case a.Line < b.Line:
		piece(a.Line, a.Byte, math.MaxInt)
		for m := a.Line + 1; m < b.Line; m++ {
			piece(m, contStart, math.MaxInt)
		}
		if b.Byte > 0 {
			piece(b.Line, contStart, b.Byte)
		}
	}
	return dst
}

// groupPieces は、ずらした後の部分を行ごとにまとめ、行の順に並べて返す。同じ範囲（order が同じ）の部分が重なるか隣り合えば 1 つにする
// （行をまたぐ範囲の 2 つの行の部分が、行をつなぐ編集で 1 つの行に来たとき）。行は out の後ろへ足して返す。pieces は並べ替える。
func groupPieces(out []decoLine, pieces []linePiece) []decoLine {
	if len(pieces) == 0 {
		return out
	}
	slices.SortFunc(pieces, func(a, b linePiece) int {
		return cmp.Or(cmp.Compare(a.line, b.line), cmp.Compare(a.sp.order, b.sp.order), cmp.Compare(a.sp.start, b.sp.start))
	})
	spans := make([]decoSpan, 0, len(pieces))
	for i := 0; i < len(pieces); {
		line, from := pieces[i].line, len(spans)
		for ; i < len(pieces) && pieces[i].line == line; i++ {
			sp := pieces[i].sp
			if k := len(spans) - 1; k >= from && spans[k].order == sp.order && sp.start <= spans[k].end {
				spans[k].end = max(spans[k].end, sp.end)
				continue
			}
			spans = append(spans, sp)
		}
		ls := slices.Clip(spans[from:])
		slices.SortStableFunc(ls, compareStart)
		out = append(out, decoLine{line: line, spans: ls})
	}
	return out
}

// ascendingEdits は、逐次の座標の編集の列 eds が後ろから前へ離れて並んでいれば（どの編集も、範囲の終わりが直前の編集の範囲の始まりより前）、
// 同じテキストになる、前から後ろへ並んだ逐次の座標の列に直して返す。そうでなければ eds をそのまま返す。
// アンドゥは、変更の逆の編集を逆の順に当てる（buffer の Undo）ので、:%s の後の u は後ろから前へ並ぶ。前から後ろへ当てると、
// 新しく作る over と segs が列の末尾に足されるので、編集の数の 2 乗の手間にならない。
// 接した列（ある編集の終わりと直前の編集の始まりが同じ位置。cl で打った語のアンドゥ）は直さない。並べ直すと、同じ位置への挿入と削除の順が入れ替わり、
// 挿入がまだ消していない範囲の内側に入って、1 つずつ当てたときと範囲の広がり方が変わるためである（PR #542 のレビューの必須 2）。
func ascendingEdits(eds []buffer.Edit) []buffer.Edit {
	if len(eds) < 2 {
		return eds
	}
	for i := 1; i < len(eds); i++ {
		if !eds[i].Range.End.Less(eds[i-1].Range.Start) {
			return eds
		}
	}
	// 後ろから前へ並んだ列の位置は、どれも元のテキストの位置である（後の編集は、先に当てた編集より前にあるため）。
	// 前の編集から当て、後の編集の位置は、直前に当てた編集の終わり（元の位置 end と当てた後の位置 newEnd）より後ろとしてずらす。
	out := make([]buffer.Edit, 0, len(eds))
	var end, newEnd buffer.Position
	after := func(p buffer.Position) buffer.Position {
		if p.Line == end.Line {
			return buffer.Position{Line: newEnd.Line, Byte: newEnd.Byte + p.Byte - end.Byte}
		}
		return buffer.Position{Line: p.Line + newEnd.Line - end.Line, Byte: p.Byte}
	}
	for i := len(eds) - 1; i >= 0; i-- {
		ed := eds[i]
		end0 := ed.Range.End
		if len(out) > 0 {
			ed.Range.Start, ed.Range.End = after(ed.Range.Start), after(ed.Range.End)
		}
		out = append(out, ed)
		end, newEnd = end0, editEnd(ed)
	}
	return out
}
