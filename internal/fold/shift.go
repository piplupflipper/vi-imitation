package fold

import (
	"cmp"
	"math"
	"slices"
	"sort"
)

// 範囲を、バッファへの編集に合わせてずらす処理である（#778）。
//
// 編集ごとにすべての範囲を写すと、編集の数と範囲の数の積の時間がかかる（4,000 個の範囲がある 2 万行のファイルの :%s で約 1 秒）。
// 1 つの編集で個別の計算が要るのは、端（範囲の始まりと終わり）が編集の行にある範囲だけで、編集より後ろの端は、増減した行数だけ動く。
// そこで、始まりと終わりを、それぞれ位置の順に並べた列（bounds）に持ち、編集の行にある端だけを二分探索で引いて計算する。後ろの端には、
// 行数を 1 つずつ足さず、「ここから後ろはすべて d 行だけ動く」とだけ覚える。覚える境目は 1 つで、次の編集の位置へ動かすときに、
// 通り過ぎた端へ足す。:%s、:g、マクロ、アンドゥの編集は隣へ順に進むので、境目の動く距離の合計は範囲の数の程度で済む。
//
// 編集そのものは溜めない。覚えるのは範囲の数に比例する 2 つの列だけなので、一覧が届かないまま編集が続いても、使うメモリは増えない。
//
// 使う範囲の並び（Table の items と parent）を並べ直すのは、端の前後の関係が変わったときだけで、閉じた範囲が無ければ、
// 開閉の操作が読むまで（Table.sync）後回しにする。画面に 1 行で出す閉じた範囲（heads）は、変更のたびに最新にする。

// Pos は、バッファの中の位置（行の番号と、行の中のバイト位置。どちらも 0 から数える）である。
type Pos struct {
	Line, Byte int
}

// less は、p が q より前かを返す。
func (p Pos) less(q Pos) bool { return p.Line < q.Line || p.Line == q.Line && p.Byte < q.Byte }

// Edit は、範囲をずらすもとになる 1 つの編集である。位置は、前の編集を適用した後のテキストの上で数える（internal/buffer の Edit と同じ）。
type Edit struct {
	// Start と End は置き換えた範囲で、NewEnd は、置き換えた後のテキストの終わりの位置である。
	Start, End, NewEnd Pos
	// AtLineEnd は、End が、適用する直前のテキストで行末だったかである。
	AtLineEnd bool
}

// flat は、編集が 1 つの行の中に収まり、行の数を変えないかを返す。
func (ed *Edit) flat() bool { return ed.Start.Line == ed.End.Line && ed.NewEnd.Line == ed.End.Line }

// shift は、位置 p を編集の後の位置へずらす。編集より前の位置は動かさず、編集の中の位置は編集の始まりに寄せ、編集の終わりから後ろの位置は、
// 増減した分だけ動かす。internal/editor の shiftPos と同じ規則である。
func (ed *Edit) shift(p Pos) Pos {
	switch {
	case p.less(ed.Start):
		return p
	case p.less(ed.End):
		return ed.Start
	case p.Line == ed.End.Line:
		return Pos{Line: ed.NewEnd.Line, Byte: ed.NewEnd.Byte + p.Byte - ed.End.Byte}
	}
	return Pos{Line: p.Line + ed.NewEnd.Line - ed.End.Line, Byte: p.Byte}
}

// shiftStart は、範囲の始まりの位置 p をずらす。最初の行が行ごと置き換わったら、lost を true にする（規則は ShiftEdits）。
func (ed *Edit) shiftStart(p Pos) (_ Pos, lost bool) {
	if ed.Start.less(p) && p.less(ed.End) {
		if p.Line == ed.End.Line {
			p = ed.End
		} else {
			lost = true
		}
	}
	return ed.shift(p), lost
}

// shiftEnd は、編集の始まりより後ろにある、範囲の終わりの位置 p をずらす。範囲の最後の行の行末への挿入では動かさない（規則は ShiftEdits）。
// 編集の始まりにある終わりは、挿入でも置き換えでも動かないので、apply が除く。
func (ed *Edit) shiftEnd(p Pos) Pos {
	if ed.Start == ed.End && ed.AtLineEnd && p == (Pos{Line: ed.Start.Line + 1}) {
		return p
	}
	return ed.shift(p)
}

// ShiftEdits は、すべての範囲を、1 つの変更の編集の列 edits（適用した順）に合わせてずらす。開閉の状態は変えない。
//
// 範囲は、最初の行の先頭から、最後の行の次の行の先頭までの位置として、編集を 1 つずつ当ててずらす。終わりが行の途中に来たら、
// その行まで範囲に含める。規則は、折り返さない塊（internal/editor の shiftLineSpan）に、折りたたみだけの次の 2 つを足したものである。
//
//   - 範囲の最後の行の行末への挿入（最後の行の上の o、最後の行の下への貼り付け、アンドゥでの行の戻し）で足した行は、範囲に入れない。
//     Neovim 0.12.5 の折りたたみと同じである。中の行の行末と、最後の行の途中への挿入では、範囲が広がる
//   - 範囲の最初の行が、その前から始まる編集で行ごと置き換わったら、範囲は空にする（残る行が無いため）。範囲の終わりが編集の後ろに
//     残ると、編集の始まりの行から始まる別の範囲になり、置き換えた部分の全体を隠してしまうためである（整形で複数の関数をまとめて置き換えたとき）。
//     最初の行の途中で終わる編集なら、残った部分の行を最初の行にする
//
// 時間は、編集ごとに、範囲の数の対数と、編集の行に端がある範囲の数と、前の編集の位置との間にある端の数である。
// 閉じた範囲があるときは、編集の行より後ろの、画面に 1 行で出す閉じた範囲の数を足す。端の前後の関係が変わる変更では、並べ直す時間も足す。
//
// req: FR-464
func (t *Table) ShiftEdits(edits []Edit) {
	if t == nil || len(t.owners) == 0 || !movesLines(edits) {
		return
	}
	if t.index == nil {
		var all []*item
		for _, items := range t.owners {
			all = append(all, items...)
		}
		t.index = newIndex(all)
	}
	same := t.index.shift(edits)
	t.moved = true
	t.stale = t.stale || !same
	switch {
	case t.allOpen(): // heads は空のままである
	case t.stale:
		t.sync()
	default:
		t.moveHeads(edits[0].Start.Line)
	}
}

// ShiftSpans は、範囲 spans を編集の列 edits に合わせてずらした写しを、同じ順に返す。複数の変更の編集を続けて渡してよい。
// 規則は ShiftEdits と同じだが、終わりを行の境目に直すのは、すべての編集を当てた後の 1 回だけである。
//
// req: FR-464
func ShiftSpans(spans []Span, edits []Edit) []Span {
	out := slices.Clone(spans)
	if !movesLines(edits) {
		return out
	}
	items := make([]*item, len(spans))
	for i, s := range spans {
		// 「末尾まで」のつもりの大きい行の番号に行数を足しても、桁があふれて並びが崩れないようにする。
		items[i] = &item{Span: Span{Start: min(s.Start, math.MaxInt/2), End: min(s.End, math.MaxInt/2)}}
	}
	x := newIndex(items)
	x.shift(edits)
	x.flush()
	for i, it := range items {
		out[i] = it.Span
	}
	return out
}

// movesLines は、編集の列 edits が、行の先頭にある位置の行の番号を変えうるかを返す。
// すべての編集が 1 つの行の中に収まるなら、範囲の端の行は変わらない（1 文字の入力で何もしないための判定である）。
func movesLines(edits []Edit) bool {
	return slices.ContainsFunc(edits, func(ed Edit) bool { return !ed.flat() })
}

// sync は、ShiftEdits が後回しにした分を items に反映する。items と parent と、範囲の Start と End を読む前に呼ぶ。
func (t *Table) sync() {
	if t == nil {
		return
	}
	t.flush()
	if t.stale {
		t.rebuild()
	}
}

// flush は、ずらした後の端の行を、範囲の Start と End に書く。
func (t *Table) flush() {
	if t.moved {
		t.index.flush()
		t.moved = false
	}
}

// allOpen は、閉じている範囲が 1 つも無いかを返す。2 行に満たなくなった範囲と、ほかの範囲と合わずに使っていない範囲も見る。
func (t *Table) allOpen() bool {
	if len(t.heads) > 0 {
		return false
	}
	if !t.open {
		t.open = !slices.ContainsFunc(t.index.starts.list, func(b bound) bool { return b.it.closed })
	}
	return t.open
}

// moveHeads は、端の前後の関係が変わらない変更の後に、heads の行の番号を最新にする。line は、編集の始まりの行である。
func (t *Table) moveHeads(line int) {
	i := sort.Search(len(t.heads), func(i int) bool { return t.heads[i].End >= line })
	hidden, changed := 0, false
	if i > 0 {
		hidden = t.heads[i-1].before + t.heads[i-1].hidden()
	}
	for ; i < len(t.heads); i++ {
		it := t.headItems[i]
		h := head{Span: Span{Start: t.index.starts.at(it.startAt).Line, End: t.index.ends.at(it.endAt).Line}, before: hidden}
		if t.heads[i] != h {
			t.heads[i], changed = h, true
		}
		hidden += h.hidden()
	}
	if changed {
		t.gen++
	}
}

// bound は、範囲 it の端（始まりか終わり）の位置である。Byte が 0 でないのは、1 つの変更の編集を当てている途中だけである。
type bound struct {
	Pos
	it *item
}

// bounds は、範囲の端を位置の順に並べた列である。from 番目から後ろの端の行の番号には、まだ足していない delta がある。
// 端を写す規則は位置の順を変えないので、編集を当てても並びは変わらない。
type bounds struct {
	list        []bound
	from, delta int
}

// at は、i 番目の端の位置を返す。
func (l *bounds) at(i int) Pos {
	p := l.list[i].Pos
	if i >= l.from {
		p.Line += l.delta
	}
	return p
}

// set は、i 番目の端の位置を p にする。
func (l *bounds) set(i int, p Pos) {
	if i >= l.from {
		p.Line -= l.delta
	}
	l.list[i].Pos = p
}

// search は、位置が p 以上の最初の端の番号を返す。
func (l *bounds) search(p Pos) int {
	return sort.Search(len(l.list), func(i int) bool { return !l.at(i).less(p) })
}

// seek は、from を i へ動かす。間の端に、足していなかった行数を足すか、足した行数を戻す。
func (l *bounds) seek(i int) {
	if l.delta != 0 {
		for k := l.from; k < i; k++ {
			l.list[k].Line += l.delta
		}
		for k := i; k < l.from; k++ {
			l.list[k].Line -= l.delta
		}
	}
	l.from = i
}

// move は、i 番目から後ろの端を d 行だけ動かす。
func (l *bounds) move(i, d int) {
	if d != 0 {
		l.seek(i)
		l.delta += d
	}
}

// index は、範囲の集まりを編集に合わせてずらすための、端の列である。
type index struct {
	starts, ends bounds
	// usable は、2 行以上の範囲の数である。
	usable int
	// touched は、処理中の変更の編集の行に端があった範囲である。
	touched []*item
	// lines は、keeps が使う、変更の前の端の行である（毎回作り直さないために残す）。
	lines []int
}

// newIndex は、範囲 items の端の列を作る。items の順は問わない。
func newIndex(items []*item) *index {
	x := &index{}
	x.starts.list, x.ends.list = make([]bound, len(items)), make([]bound, len(items))
	for i, it := range items {
		x.starts.list[i] = bound{Pos: Pos{Line: it.Start}, it: it}
		x.ends.list[i] = bound{Pos: Pos{Line: it.End}, it: it}
		it.usable = it.foldable()
		if it.usable {
			x.usable++
		}
	}
	byLine := func(a, b bound) int { return cmp.Compare(a.Line, b.Line) }
	slices.SortFunc(x.starts.list, byLine)
	slices.SortFunc(x.ends.list, byLine)
	for i := range items {
		x.starts.list[i].it.startAt, x.ends.list[i].it.endAt = i, i
	}
	return x
}

// flush は、端の行を、範囲の Start と End に書く。
func (x *index) flush() {
	x.starts.seek(len(x.starts.list))
	x.ends.seek(len(x.ends.list))
	x.starts.delta, x.ends.delta = 0, 0
	for i := range x.starts.list {
		b, e := &x.starts.list[i], &x.ends.list[i]
		b.it.Start, e.it.End = b.Line, e.Line
	}
}

// shift は、編集の列 edits を順に当てて、端を行の境目に直す。範囲の端の前後の関係も、2 行以上かどうかも変わっていないと分かれば、
// same を true にして返す。そのときは、使う範囲の並びと入れ子が変わらない。
func (x *index) shift(edits []Edit) (same bool) {
	if len(edits) != 1 {
		// 編集が複数ある変更は、1 回の操作に 1 つなので、調べずに変わったとする。
		for i := range edits {
			x.apply(&edits[i])
		}
		x.settle()
		return false
	}
	// 編集の行とその次の行より外の端は、互いの前後の関係を保って動くので、その中の端だけを比べる。
	ed := &edits[0]
	near := func(l *bounds) (lo, hi int) {
		return l.search(Pos{Line: ed.Start.Line}), l.search(Pos{Line: ed.End.Line + 2})
	}
	s, sEnd := near(&x.starts)
	e, eEnd := near(&x.ends)
	x.lines = x.lines[:0]
	for i := s; i < sEnd; i++ {
		x.lines = append(x.lines, x.starts.at(i).Line)
	}
	for i := e; i < eEnd; i++ {
		x.lines = append(x.lines, x.ends.at(i).Line)
	}
	x.apply(ed)
	return x.settle() && x.keeps(s, e, x.lines[:sEnd-s], x.lines[sEnd-s:])
}

// keeps は、変更の前に starts と ends の行にあった、始まりの s 番目からと終わりの e 番目からの端が、互いの前後の関係を保っているかを返す。
func (x *index) keeps(s, e int, starts, ends []int) bool {
	first, old, now := true, 0, 0
	for i, k := 0, 0; i < len(starts) || k < len(ends); {
		var o, n int
		if k == len(ends) || i < len(starts) && starts[i] <= ends[k] {
			o, n = starts[i], x.starts.at(s+i).Line
			i++
		} else {
			o, n = ends[k], x.ends.at(e+k).Line
			k++
		}
		if !first && cmp.Compare(old, o) != cmp.Compare(now, n) {
			return false
		}
		first, old, now = false, o, n
	}
	return true
}

// apply は、編集 ed を当てる。編集の行にある端は 1 つずつ写し、後ろの端は、増減した行数だけまとめて動かす。
func (x *index) apply(ed *Edit) {
	insertion := ed.Start == ed.End
	d := ed.NewEnd.Line - ed.End.Line
	past := Pos{Line: ed.Start.Line, Byte: ed.Start.Byte + 1} // 編集の始まりより後ろの最初の位置

	// 編集の始まりにある範囲の始まりは、挿入なら後ろへ動き、置き換えなら動かない。
	from := past
	if insertion {
		from = ed.Start
	}
	i := x.starts.search(from)
	for ; i < len(x.starts.list); i++ {
		p := x.starts.at(i)
		if p.Line > ed.End.Line {
			break
		}
		it := x.starts.list[i].it
		p, lost := ed.shiftStart(p)
		x.starts.set(i, p)
		it.lost = it.lost || lost
		x.touch(it)
	}
	x.starts.move(i, d)

	// 編集の始まりにある範囲の終わりは動かない。編集の次の行の先頭にある終わり（最後の行が編集の行の範囲）は、行末への挿入では動かず、
	// ほかの編集では 2 行以上かどうかが変わりうるので、これも 1 つずつ見る。それより後ろの終わりの範囲では、どちらも起きない。
	limit := Pos{Line: ed.End.Line + 1, Byte: 1}
	i = x.ends.search(past)
	for ; i < len(x.ends.list); i++ {
		p := x.ends.at(i)
		if !p.less(limit) {
			break
		}
		x.ends.set(i, ed.shiftEnd(p))
		x.touch(x.ends.list[i].it)
	}
	x.ends.move(i, d)
}

func (x *index) touch(it *item) {
	if !it.touched {
		it.touched = true
		x.touched = append(x.touched, it)
	}
}

// settle は、変更の編集をすべて当てた後に、編集の行に端があった範囲を行の範囲に直す。
// 終わりの並びも、2 行以上かどうかも変わらなければ、same を true にして返す。
func (x *index) settle() (same bool) {
	for _, it := range x.touched {
		x.starts.set(it.startAt, Pos{Line: x.starts.at(it.startAt).Line})
		if p := x.ends.at(it.endAt); p.Byte > 0 {
			x.ends.set(it.endAt, Pos{Line: p.Line + 1})
		}
	}
	// 空にする範囲と、終わりが始まりより前になった範囲は、終わりを始まりの行にする。終わりの順が変わるので、動く区間だけを並べ直す。
	empty := func(it *item) (line int, ok bool) {
		s, e := x.starts.at(it.startAt).Line, x.ends.at(it.endAt).Line
		return s, e < s || it.lost && e > s
	}
	lo, hi := len(x.ends.list), 0
	for _, it := range x.touched {
		if line, ok := empty(it); ok {
			i := x.ends.search(Pos{Line: line})
			lo, hi = min(lo, it.endAt, i), max(hi, it.endAt+1, i)
		}
	}
	same = lo >= hi
	if !same {
		for _, it := range x.touched {
			if line, ok := empty(it); ok {
				x.ends.set(it.endAt, Pos{Line: line})
			}
		}
		x.ends.seek(lo) // 並べ直す区間の端の行を、同じずれで比べられるようにする
		part := x.ends.list[lo:hi]
		slices.SortStableFunc(part, func(a, b bound) int { return cmp.Compare(a.Line, b.Line) })
		for i := range part {
			part[i].it.endAt = lo + i
		}
	}
	for _, it := range x.touched {
		usable := Span{Start: x.starts.at(it.startAt).Line, End: x.ends.at(it.endAt).Line}.foldable()
		if usable != it.usable {
			it.usable, same = usable, false
			if usable {
				x.usable++
			} else {
				x.usable--
			}
		}
		it.touched, it.lost = false, false
	}
	clear(x.touched)
	x.touched = x.touched[:0]
	return same
}
