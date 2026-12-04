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
// segs と over は、拡張機能が次の一覧を送るまでの編集の数だけ増え、次の一覧で表ごと置き換わる。
//
// ずらし方は、仮想テキストと隠した範囲（virtuallayer.go、conceal.go）と同じく Neovim 0.12.5 の extmark の既定に合わせる
// （範囲の始まりは right_gravity、終わりは end_right_gravity が偽）。範囲の始まりへの挿入は範囲の前に、終わりへの挿入は範囲の後ろに入り、
// 内側への挿入は範囲を広げる。ずらした後に空になった範囲は捨てる。範囲の色に固有の扱いは次の 2 つである。
//
//   - 行をまたぐ範囲は、行ごとの部分に分けて持つので、部分の端のうち行頭（contStart）と行末（math.MaxInt）は、範囲の端ではなく内側として扱う。
//     行をまたぐ範囲の途中の行の行頭に行を足すと（行単位の P など）、足した行も範囲に入る
//   - 1 行の中のテキストを、改行を含まないテキストで置き換える編集（r、~、gU、:s など）では、置き換えた範囲の始まりの位置はそのまま、終わりの位置は
//     入れたテキストの終わりへ移し、間の位置は始まりからのバイト数を保つ（入れたテキストの長さで切る）。同じ長さの置き換えでは、どの範囲も同じ列に残る。
//     extmark の既定のままでは、r で語の最初の文字を替えると、その文字が語の範囲から外れ、:s で語の全体を替えると、語の範囲が空になって消える

// DecoLayer は、1 つの拡張機能の範囲の色の一覧を、編集に合わせてずらせる形で持つものである（このファイルの doc）。
// NewDecoLayerSeq で作り、ApplyEdits で編集に合わせてずらし、NewDecorationLayers で並べて描画に渡す。
type DecoLayer struct {
	base *decoTable
	segs []decoSeg  // lo の順。重ならない
	over []decoLine // line の順
	// spans と pieces は、ApplyEdit が使い回す作業の領域である（:%s のように 1 つの変更に数千の編集があっても、編集ごとに割り当てない）。
	spans  []decoSpan
	pieces []linePiece
	lines  []decoLine
}

// decoSeg は、今の行 [lo, hi) が、表の base 行目からの行と同じ範囲を持つことを表す。
type decoSeg struct{ lo, hi, base int }

// decoLine は、編集で中身の変わった 1 行の範囲である。spans は開始の順に並べる。
//
// 1 行の中の置き換え（decoShift.repl）は、範囲をすぐにはずらさず、元の範囲（fromBase なら表の baseLine 行目、そうでなければ spans）と
// 置き換えの列 reps を覚えておき、その行を初めて引いたときにずらす（settle）。:%s は数千の行を置き換えるが、描くのは窓の中の行だけなので、
// 置き換えのたびに行の範囲をなめると、キーから画面までの時間が置き換えた行の数に比例して延びる。
type decoLine struct {
	line     int
	spans    []decoSpan
	fromBase bool
	baseLine int
	reps     []lineRepl
}

// lineRepl は、行の中のバイト [start, end) を n バイトのテキストで置き換えたことを表す。
type lineRepl struct{ start, end, n int }

// pos は、置き換えの前の行のバイト x（contStart と math.MaxInt を除く）を、置き換えの後の位置へずらす（decoShift.replaced と同じ規則）。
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
	if !dl.fromBase && len(dl.reps) == 0 {
		return
	}
	spans := dl.spans
	if dl.fromBase {
		spans = l.base.appendLine(nil, dl.baseLine)
	}
	// spans はこの行だけのもの（表から写したか、この行のために作ったもの）なので、その場で書き換える。
	// 置き換えのずらし方は位置の順を保つので、開始の順は崩れない。
	for _, r := range dl.reps {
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
		spans = spans[:w]
	}
	dl.spans, dl.fromBase, dl.reps = spans, false, nil
}

// applyReplace は、n 行目のバイト [start, end) を k バイトのテキストで置き換えた編集（decoShift.repl）を、その行に覚えさせる（settle）。
func (l *DecoLayer) applyReplace(n, start, end, k int) bool {
	r := lineRepl{start: start, end: end, n: k}
	i, ok := l.findOver(n)
	if ok {
		l.over[i].reps = append(l.over[i].reps, r)
		return true
	}
	j := l.findSeg(n)
	if j >= len(l.segs) || l.segs[j].lo > n {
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
	l.segs = slices.Replace(l.segs, j, j+1, mid...)
	l.over = slices.Insert(l.over, i, decoLine{line: n, fromBase: true, baseLine: sg.base + n - sg.lo, reps: []lineRepl{r}})
	return true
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
func (l *DecoLayer) appendRaw(dst []decoSpan, n int) []decoSpan {
	if i, ok := l.findOver(n); ok {
		l.settle(i)
		return append(dst, l.over[i].spans...)
	}
	if j := l.findSeg(n); j < len(l.segs) && l.segs[j].lo <= n {
		sg := l.segs[j]
		return l.base.appendLine(dst, sg.base+n-sg.lo)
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
// 後ろから前へ並んだ列（アンドゥ）は、前から後ろへの列に直してから当てる（ascendingEdits）。
//
// req: FR-383
func (l *DecoLayer) ApplyEdits(eds []buffer.Edit) bool {
	changed := false
	for _, ed := range ascendingEdits(eds) {
		if l.ApplyEdit(ed) {
			changed = true
		}
	}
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
	sh := decoShift{ed: ed, newEnd: editEnd(ed)}
	sh.repl = s.Line == e.Line && s.Byte < e.Byte && ed.Text != "" && !strings.Contains(ed.Text, "\n")
	if sh.repl {
		return l.applyReplace(s.Line, s.Byte, e.Byte, len(ed.Text))
	}
	delta := sh.newEnd.Line - e.Line

	tmp := l.appendRaw(l.spans[:0], s.Line)
	had := len(tmp) > 0
	pieces := sh.shiftLine(l.pieces[:0], s.Line, tmp)
	if e.Line != s.Line {
		tmp = l.appendRaw(tmp[:0], e.Line)
		had = had || len(tmp) > 0
		pieces = sh.shiftLine(pieces, e.Line, tmp)
	}
	l.spans, l.pieces = tmp[:0], pieces[:0]
	i0, _ := l.findOver(s.Line)
	i1, _ := l.findOver(e.Line + 1)
	if delta == 0 && !had && i0 == i1 {
		// 行の数が変わらず、編集の範囲の行に範囲が無い。
		return false
	}

	// segs: 編集の範囲の行 [s.Line, e.Line] を除き、後ろの区間に増減した行の数を足す。
	j0 := l.findSeg(s.Line)
	j1 := l.findSeg(e.Line)
	if j1 < len(l.segs) && l.segs[j1].lo <= e.Line {
		j1++
	}
	var mid []decoSeg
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

// decoShift は、1 つの編集で範囲の端をずらす手順である。
type decoShift struct {
	ed     buffer.Edit
	newEnd buffer.Position // 入れたテキストの終わり（editEnd）
	repl   bool            // 1 行の中のテキストを、改行を含まないテキストで置き換える編集か
}

// linePiece は、ずらした後の行と、その行の範囲である。
type linePiece struct {
	line int
	sp   decoSpan
}

// shiftLine は、今の n 行目の範囲 spans をずらし、ずらした後の行ごとの部分を dst へ足して返す。
func (sh *decoShift) shiftLine(dst []linePiece, n int, spans []decoSpan) []linePiece {
	for _, sp := range spans {
		a, b := sh.start(n, sp.start), sh.end(n, sp.end)
		dst = appendPieces(dst, a, b, sp)
	}
	return dst
}

// start は、n 行目の範囲の始まりのバイト x をずらした位置を返す。
func (sh *decoShift) start(n, x int) buffer.Position {
	s := sh.ed.Range.Start
	if x == contStart {
		// 前の行から続く範囲の行頭は、範囲の内側として扱う。編集の範囲の始まりの行より後ろ（編集で消えた位置）なら、範囲の始まりに寄せる。
		switch {
		case n <= s.Line:
			return buffer.Position{Line: n, Byte: contStart}
		case s.Byte == 0:
			return buffer.Position{Line: s.Line, Byte: contStart}
		}
		return s
	}
	p := buffer.Position{Line: n, Byte: x}
	if sh.repl {
		return sh.replaced(p)
	}
	return shiftVirtual(p, sh.ed, sh.newEnd)
}

// end は、n 行目の範囲の終わりのバイト x をずらした位置を返す。
func (sh *decoShift) end(n, x int) buffer.Position {
	s, e := sh.ed.Range.Start, sh.ed.Range.End
	if x == math.MaxInt {
		// 次の行へ続く範囲の行末は、範囲の内側として扱う。編集の範囲の終わりの行の行末は、入れたテキストの終わりの行の行末に移り、
		// それより前の行の行末（編集で消えた改行）は、範囲の始まりに寄せる。
		switch {
		case n == e.Line:
			return buffer.Position{Line: sh.newEnd.Line, Byte: math.MaxInt}
		case n < s.Line:
			return buffer.Position{Line: n, Byte: math.MaxInt}
		}
		return s
	}
	p := buffer.Position{Line: n, Byte: x}
	if sh.repl {
		return sh.replaced(p)
	}
	return shiftLeft(p, sh.ed, sh.newEnd)
}

// replaced は、1 行の中の置き換え（decoShift.repl）で、位置 p をずらした位置を返す（このファイルの doc）。
// 置き換えは 1 行の中なので、p は置き換えた行の位置である。ApplyEdit は置き換えをすぐにはずらさず（applyReplace）、行を引いたときに
// 同じ規則（lineRepl.pos）でずらす。
func (sh *decoShift) replaced(p buffer.Position) buffer.Position {
	s, e := sh.ed.Range.Start, sh.ed.Range.End
	return buffer.Position{Line: p.Line, Byte: lineRepl{start: s.Byte, end: e.Byte, n: len(sh.ed.Text)}.pos(p.Byte)}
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

// ascendingEdits は、逐次の座標の編集の列 eds が後ろから前へ並んでいれば（どの編集も、範囲の終わりが直前の編集の範囲の始まり以前）、
// 同じテキストになる、前から後ろへ並んだ逐次の座標の列に直して返す。そうでなければ eds をそのまま返す。
// アンドゥは、変更の逆の編集を逆の順に当てる（buffer の Undo）ので、:%s の後の u は後ろから前へ並ぶ。前から後ろへ当てると、
// 新しく作る over と segs が列の末尾に足されるので、編集の数の 2 乗の手間にならない。
func ascendingEdits(eds []buffer.Edit) []buffer.Edit {
	if len(eds) < 2 {
		return eds
	}
	for i := 1; i < len(eds); i++ {
		if eds[i-1].Range.Start.Less(eds[i].Range.End) {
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
