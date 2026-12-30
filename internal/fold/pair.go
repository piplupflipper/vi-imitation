package fold

import "slices"

// 見比べている 2 つのバッファの折りたたみである（FR-507、FR-508。基本設計 6.8 の「見比べの間の折りたたみ」）。
//
// Pair は、両側の表（Table）を 1 つずつ持つ。どちらも、見比べを始めたときの範囲を写した、すべて開いた表で、バッファの表とは別に開閉する。
// 片側の表を開閉すると、もう片側の表の見え方も同じ操作の中で変わる。
//
// # 閉じる行
//
// 両側の行は、画面の行（詰め物を含めて数え、両側で同じ番号の行どうしが対応する）で比べる。行と画面の行の対応は、差分を計算した側が
// RowMap で渡す。
//
//   - 範囲を閉じると、範囲の最初の画面の行を残し、次から最後の画面の行までを両側で隠す。詰め物の行も隠す
//   - 両側の範囲が同じ画面の行から始まれば、1 つの範囲（joint）として扱い、終わりは下のほうにする。関数の末尾に行を足した側の、足した行だけが
//     残るのを避けるためである。ただし、先に終わる側の、範囲の次のテキストの行からは隠さない。差分の塊の置き方によって、片側の関数の "}" が、
//     もう片側の次の関数の "}" とそろうことがあり、下のほうまで隠すと、足した関数や消した関数の全体が、前の関数と一緒に隠れるためである
//   - 残る画面の行がその側で詰め物なら、隠した中の最初のテキストの行を残る行にする（Table の heads）。テキストの行が無い側には、残る行が無い。
//     描画の側は、そこに詰め物の行を 1 行だけ描く
//   - 閉じた範囲どうしは、入れ子になるか重ならない。閉じようとする範囲が、閉じた範囲と入れ子にならずに重なれば、先に閉じていたほうを開く。
//     まとめて閉じるとき（zM）と、対応が変わって重なったときは、下から始まるほうを開く
//   - za と zc は、最初の画面の行が隠れている範囲を閉じない。隠れた中で閉じるだけで、画面が変わらないことがあるためである（toggle、closeInner）
//   - 変更の無い行の並びも、まとめて閉じられる（unchanged.go）。閉じた並びの途中から始まって外へ出る範囲は、zc で閉じる（closeInner）
//
// # 対応が古い間
//
// 行の数を変える編集の後、差分を計算し直すまでは、画面の行の対応が古い。その間は、残る行と隠した行を、バッファの行の番号のまま編集に
// 合わせてずらす（shift）。開閉するときは、先に差分を計算し直させる（ensure）。新しい対応が届いたら（SetRows）、閉じている範囲を決め直す。

// RowMap は、見比べの片側の行と、画面の行の対応である（internal/diff の Layout）。画面の行の範囲は、どれも半開である。
type RowMap interface {
	// Row は、行 line が出る画面の行の番号を返す。line について狭義に増える。
	Row(line int) int
	// LinesIn は、画面の行 [first, end) に出る行の範囲 [start, stop) を返す。無ければ start と stop は同じである。
	LinesIn(first, end int) (start, stop int)
	// Changed は、画面の行 [first, end) のうち、差分の塊に入る行（詰め物を含む）の数を返す。
	Changed(first, end int) int
}

// joint は、見比べの間に 1 つとして開閉する範囲である。Span は画面の行の範囲で、items は両側の範囲（無い側は nil）である。
// 両側にあれば、2 つの closed はいつも同じである。
type joint struct {
	Span
	items [2]*item
}

// closed は、閉じているかを返す。
func (j *joint) closed() bool {
	return j.items[0] != nil && j.items[0].closed || j.items[1] != nil && j.items[1].closed
}

// set は、開閉の状態を変える。
func (j *joint) set(closed bool) {
	for _, it := range j.items {
		if it != nil {
			it.closed = closed
		}
	}
}

// covers は、画面の行 row が範囲に入るかを返す。
func (j *joint) covers(row int) bool { return j.Start <= row && row < j.End }

// Pair は、見比べている 2 つのバッファの折りたたみの表の組である。
type Pair struct {
	tables [2]*Table
	maps   [2]RowMap
	// valid は、maps と joints が、今の両側のテキストのものかである。
	valid bool
	// joints は、始まりの画面の行の順に並べた範囲である。始まりはどれも違う。
	joints []joint
	// groups は、画面に 1 行で出す閉じた範囲（ほかの閉じた範囲の中に無いもの）の画面の行を、上から並べたものである。
	// plain は、groups の添字ごとの、未変更の範囲を閉じたものか（unchanged.go）である。
	groups []Span
	plain  []bool
	gen    uint64
	// refreshRows は、差分を計算し直して SetRows を呼ぶ関数である。
	refreshRows func()

	// 残りは、変更の無い行の並びをまとめて閉じる切り替えの状態である（unchanged.go）。unchanged は、今の差分での未変更の範囲、
	// blocks は、切り替えを始めているか、shuts は、閉じている所を上から並べたものである。outer は、arrange の作業用の領域である。
	unchanged []Span
	blocks    bool
	shuts     []shut
	outer     []Span
}

// NewPair は、a と b の範囲を写した、すべて開いた表の組を作る。a と b は変えない（nil でもよい）。
// refreshRows は、対応が古いまま開閉するときに呼ぶ、SetRows で今の対応を渡す関数である。SetRows を 1 回呼ぶまでは、対応が古いとして扱う。
//
// req: FR-507
func NewPair(a, b *Table, refreshRows func()) *Pair {
	p := &Pair{refreshRows: refreshRows}
	for i, t := range []*Table{a, b} {
		p.tables[i] = t.opened()
		p.tables[i].pair, p.tables[i].side = p, i
	}
	return p
}

// opened は、範囲が同じで、すべて開いた表の写しを返す。
func (t *Table) opened() *Table {
	out := &Table{}
	if t == nil || len(t.owners) == 0 {
		return out
	}
	t.sync()
	out.owners = make(map[string][]*item, len(t.owners))
	for id, items := range t.owners {
		list := make([]*item, len(items))
		for i, it := range items {
			list[i] = &item{Span: it.Span}
		}
		out.owners[id] = list
	}
	out.arrange()
	return out
}

// Clear は、見比べの間の表 t の範囲をすべて消し、隠した行を見せる。もう片側だけにある閉じた範囲は、次の対応で決め直す。
// バッファの内容を別のものに替えたときに使う。
func (t *Table) Clear() {
	t.owners, t.index = nil, nil
	t.arrange()
	t.setHeads(nil)
	t.pair.valid, t.pair.shuts = false, nil
}

// Table は、side の側（0 か 1）の表を返す。
func (p *Pair) Table(side int) *Table { return p.tables[side] }

// Folded は、閉じた範囲が 1 つでもあるかを返す。残る行がどちらの側にあるかによらない。
func (p *Pair) Folded() bool { return len(p.groups) > 0 }

// Valid は、画面の行の対応が、今の両側のテキストのものかを返す。
func (p *Pair) Valid() bool { return p.valid }

// Gen は、Groups か画面の行の対応が変わるたびに進む番号である。
func (p *Pair) Gen() uint64 { return p.gen }

// Groups は、画面に 1 行で出す閉じた範囲の、画面の行の範囲を、上から並べて返す。最初の行が残り、ほかの行が隠れる。書き換えない。
func (p *Pair) Groups() []Span { return p.groups }

// GroupAt は、画面の行 row が入る閉じた範囲を、ok を true にして返す。
func (p *Pair) GroupAt(row int) (g Span, ok bool) {
	for _, g := range p.groups {
		if g.Start <= row && row < g.End {
			return g, true
		}
	}
	return Span{}, false
}

// SetRows は、画面の行の対応を a と b に替え、閉じている範囲を新しい対応で決め直す。両側の表は、対応を求めたテキストまでずらしてあること。
//
// 同じ画面の行から始まるようになった 2 つの範囲は、どちらかが閉じていれば両方を閉じる。
//
// unchanged は、CloseUnchanged が閉じる、変更の無い行の並びの画面の行の範囲である。上から並べ、重ならず、詰め物の行を含まないこと。
//
// req: FR-507
func (p *Pair) SetRows(a, b RowMap, unchanged ...Span) {
	p.maps, p.valid, p.unchanged = [2]RowMap{a, b}, true, unchanged
	p.remapShuts()
	p.join()
}

// Invalidate は、画面の行の対応が古くなったことを知らせる。
func (p *Pair) Invalidate() { p.valid = false }

// ensure は、画面の行の対応が古ければ、計算し直させる。
func (p *Pair) ensure() {
	if !p.valid && p.refreshRows != nil {
		p.refreshRows()
	}
}

// join は、両側の範囲を画面の行の上で組にし（joints）、隠した行を決め直す。
func (p *Pair) join() {
	for _, t := range p.tables {
		if t.stale {
			t.flush()
			t.arrange()
		}
		for _, items := range t.owners {
			for _, it := range items {
				it.twin = nil
			}
		}
	}
	clear(p.joints)
	p.joints = p.joints[:0]
	var rows [2][]Span
	for side, t := range p.tables {
		rows[side] = make([]Span, len(t.items))
		for i, it := range t.items {
			rows[side][i] = Span{Start: p.maps[side].Row(it.Start), End: p.maps[side].Row(it.End-1) + 1}
		}
	}
	a, b := p.tables[0].items, p.tables[1].items
	for i, k := 0, 0; i < len(a) || k < len(b); {
		switch {
		case k == len(b) || i < len(a) && rows[0][i].Start < rows[1][k].Start:
			p.joints = append(p.joints, joint{Span: rows[0][i], items: [2]*item{a[i], nil}})
			i++
		case i == len(a) || rows[1][k].Start < rows[0][i].Start:
			p.joints = append(p.joints, joint{Span: rows[1][k], items: [2]*item{nil, b[k]}})
			k++
		default:
			// 終わりは、それぞれの側の、範囲の次の行の手前までに収める。後で終わる側では、その側の終わりより下なので、下のほうの終わりになる。
			s := rows[0][i]
			s.End = min(max(s.End, rows[1][k].End), p.maps[0].Row(a[i].End), p.maps[1].Row(b[k].End))
			a[i].twin, b[k].twin = b[k], a[i]
			j := joint{Span: s, items: [2]*item{a[i], b[k]}}
			j.set(j.closed())
			p.joints = append(p.joints, j)
			i, k = i+1, k+1
		}
	}
	p.resolve()
	p.refresh()
}

// resolve は、閉じた範囲どうしが入れ子にならずに重なっていれば、下から始まるほうを開く。
func (p *Pair) resolve() {
	var open []int // まだ終わっていない閉じた範囲の添字。後ろほど内側
	for i := range p.joints {
		j := &p.joints[i]
		if !j.closed() {
			continue
		}
		for n := len(open); n > 0 && p.joints[open[n-1]].End <= j.Start; n = len(open) {
			open = open[:n-1]
		}
		if n := len(open); n > 0 && p.joints[open[n-1]].End < j.End {
			j.set(false)
			continue
		}
		open = append(open, i)
	}
}

// refresh は、開閉の状態から、groups と両側の表の heads を作り直す。
func (p *Pair) refresh() {
	p.gen++
	p.arrange()
	p.setShutLines()
	for side, t := range p.tables {
		m := p.maps[side]
		heads := make([]head, 0, len(p.groups))
		for i, g := range p.groups {
			if start, stop := m.LinesIn(g.Start, g.End); start < stop {
				heads = append(heads, head{Span: Span{Start: start, End: stop}, changed: m.Changed(g.Start+1, g.End), plain: p.plain[i]})
			}
		}
		t.setHeads(heads)
	}
}

// setHeads は、画面に 1 行で出す閉じた範囲を heads に替える。before はここで数える。並びが変わっていれば、世代の番号を進める。
func (t *Table) setHeads(heads []head) {
	hidden, changed := 0, len(heads) != len(t.heads)
	for i := range heads {
		h := &heads[i]
		h.before = hidden
		hidden += h.hidden()
		changed = changed || t.heads[i].Span != h.Span
	}
	t.heads = heads
	if changed {
		t.gen++
	}
}

// shift は、表 t の側のバッファの、行の数を変える編集 edits に合わせて、次の対応が届くまで使う残る行と隠した行をずらす。
// 規則は ShiftEdits と同じで、ずらした後に前の範囲と行を分け合うものは開く。
func (p *Pair) shift(t *Table, edits []Edit) {
	p.valid = false
	p.shiftShuts(t.side, edits)
	if len(t.heads) == 0 {
		return
	}
	spans := make([]Span, len(t.heads))
	for i, h := range t.heads {
		spans[i] = h.Span
	}
	heads := make([]head, 0, len(spans))
	end := 0
	for i, s := range ShiftSpans(spans, edits) {
		if s.End > s.Start && s.Start >= end {
			heads = append(heads, head{Span: s, changed: t.heads[i].changed, plain: t.heads[i].plain})
			end = s.End
		}
	}
	t.setHeads(heads)
}

// chain は、side の側の行 line の開閉に関わる範囲の添字を、外側から順に返す。その側の、line を含む範囲と、line を隠しているか line に残る行が
// ある閉じた範囲（もう片側だけにあるものを含む）である。
func (p *Pair) chain(side, line int) []int {
	if !p.valid {
		return nil
	}
	row := p.maps[side].Row(line)
	var out []int
	for i := range p.joints {
		j := &p.joints[i]
		if j.Start > row {
			break
		}
		it := j.items[side]
		if it != nil && it.Start <= line && line < it.End || j.covers(row) && j.closed() {
			out = append(out, i)
		}
	}
	return out
}

// has は、side の側の行 line の開閉に関わる範囲があるかを返す。
func (p *Pair) has(side, line int) bool {
	return p.valid && (len(p.chain(side, line)) > 0 || p.inBlock(p.maps[side].Row(line)))
}

// step は、Table の step の、見比べの間の動きである。
//
// chain には、終わりを上のほうにしたために line を隠していない閉じた範囲と、最初の行が隠れている範囲も入る。1 段だけ閉じるときの選び方は
// closeInner に、za が最初の 1 段で開くか閉じるかは toggle にある。
//
// req: FR-507, FR-534
func (p *Pair) step(side, line int, opening, recurse bool) (changed bool) {
	if !p.valid {
		return false
	}
	chain, row := p.chain(side, line), p.maps[side].Row(line)
	if opening {
		if i := p.coverAt(row); i >= 0 {
			p.openShut(i, recurse)
			return true
		}
		i := p.outermost(side, line, chain)
		if i < 0 {
			return false
		}
		s := p.joints[i].Span
		p.joints[i].set(false)
		for k := i + 1; recurse && k < len(p.joints) && p.joints[k].Start < s.End; k++ {
			p.joints[k].set(false)
		}
		if recurse {
			p.openShutsIn(s)
		}
		p.settle()
		return true
	}
	if !recurse {
		_, ok := p.closeInner(side, line, chain, false)
		return ok
	}
	if s, ok := p.openBlock(row); ok {
		p.shutBlock(s)
		changed = true
	}
	for _, i := range chain {
		if !p.joints[i].closed() {
			p.close(i)
			changed = true
		}
	}
	return changed
}

// hider は、i 番目の範囲の最初の画面の行を隠している、最も外側の閉じた範囲の添字を返す。隠れていなければ -1 を返す。
//
// 閉じた範囲どうしは入れ子になるか重ならないので、返す範囲は groups の 1 つである。groups は refresh まで古いので、開閉の途中でも
// 使えるように、今の状態から求める。
func (p *Pair) hider(i int) int {
	row := p.joints[i].Start
	for k := range i {
		if j := &p.joints[k]; j.closed() && j.covers(row) {
			return k
		}
	}
	return -1
}

// toggle は、閉じた範囲に入っていない行 line の za である。line を含むその側の範囲のうち、最も内側のものを 1 つ選び、次の順で決める。
//
//   - 最初の画面の行が隠れていれば、それを隠している範囲を開き、選んだ範囲の状態は変えない。閉じると、隠れた中で閉じるだけになり、
//     画面が変わらないことがある
//   - 閉じていれば、開く。line は、終わりを上のほうにしたために見えている、範囲の末尾の行である
//   - どちらでもなければ、閉じる
//
// line が、開いた未変更の範囲（openBlock）の最初の行なら、その範囲を閉じる。za で開いた後に同じ行でもう一度打つと、元に戻る。
// 未変更の範囲のほかの行では、構文の範囲を先に選び、無いときだけ未変更の範囲を閉じる。
//
// どの場合も、画面に 1 行で出す閉じた範囲の並び（groups）が必ず変わる。line を含む範囲が無ければ、found を false にして返す。
// 前後の閉じた範囲に挟まれて 1 行だけ見えている未変更の範囲の行では、found を true にして、何も変えない。
// count が 2 以上なら、開くか閉じるかを最初の 1 段で決め、残りの段で続ける。閉じるときは、最初の行が見えている範囲だけを選ぶ。
//
// req: FR-507, FR-534
func (p *Pair) toggle(side, line, count int) (found bool) {
	if !p.has(side, line) {
		return false
	}
	chain, row, opening := p.chain(side, line), p.maps[side].Row(line), true
	if s, ok := p.openBlock(row); ok && (s.Start == row || len(chain) == 0) {
		p.shutBlock(s)
		opening = false
	} else if len(chain) == 0 {
		return true
	} else {
		i := chain[len(chain)-1]
		if h := p.hidingShut(p.joints[i].Span); h >= 0 {
			p.openShut(h, false)
		} else if k := p.hider(i); k >= 0 {
			p.joints[k].set(false)
		} else if p.joints[i].closed() {
			p.joints[i].set(false)
		} else {
			p.close(i)
			opening = false
		}
		p.settle()
	}
	for range count - 1 {
		ok := false
		if opening {
			ok = p.step(side, line, true, false)
		} else {
			_, ok = p.closeInner(side, line, p.chain(side, line), true)
		}
		if !ok {
			break
		}
	}
	p.refresh()
	return true
}

// closeInner は、side の側の行 line の chain の中の、最も内側の開いた範囲を閉じ、その側の範囲の最後の行を返す。
// 無ければ、line を含む開いた未変更の範囲（openBlock）を閉じ、それも無ければ ok を false にして返す。
//
// 最初の行が閉じた構文の範囲に隠れているものと、全体が閉じている未変更の範囲に入るものは、閉じても画面が変わらないことがあるので選ばない。
// 閉じた行の上では、閉じた範囲の中の範囲がこれに当たるので、その 1 つ外を閉じることになる。
// 閉じている未変更の範囲の途中から始まって外へ出るものは、zC と同じく閉じる。未変更の範囲は、その手前までに縮む（trimShuts）。
// za では、隠れた行から始まるものを選ばない（shown が true）。za は、先に未変更の範囲を開くためである（toggle）。
//
// req: FR-534
func (p *Pair) closeInner(side, line int, chain []int, shown bool) (last int, ok bool) {
	for _, i := range slices.Backward(chain) {
		j := &p.joints[i]
		h := p.hidingShut(j.Span)
		if !j.closed() && (h < 0 || !shown && j.End > p.groups[h].End) && p.hider(i) < 0 {
			p.close(i)
			return j.items[side].End - 1, true
		}
	}
	s, ok := p.openBlock(p.maps[side].Row(line))
	if !ok {
		return 0, false
	}
	p.shutBlock(s)
	_, stop := p.maps[side].LinesIn(s.Start, s.End)
	return stop - 1, true
}

// closeRange は、Table の Range の、行 first から last までを 1 段だけ閉じるとき（選択の zc）の、見比べの間の動きである。
//
// 閉じた範囲の行は、隠さずに残した末尾も含めて数え終えたものとし、その側の範囲の最後の行の次から続ける。残った末尾を続けて数えると、
// 1 回の zc で中の for なども閉じるためである。
//
// req: FR-507
func (p *Pair) closeRange(side, first, last int) (found bool) {
	if !p.valid {
		return false
	}
	changed := false
	for line := first; line <= last; {
		found = found || p.has(side, line)
		end, ok := p.closeInner(side, line, p.chain(side, line), false)
		next := p.closedEnd(side, line)
		if ok {
			changed = true
			next = max(next, end)
		}
		line = next + 1
	}
	if changed {
		p.refresh()
	}
	return found
}

// outermost は、chain の中の、行 line を隠しているか line に残る行がある、最も外側の閉じた範囲の添字を返す。
// 無ければ、line を含む閉じた範囲（終わりを上のほうにしたので、line を隠していないもの）を返し、それも無ければ -1 を返す。
func (p *Pair) outermost(side, line int, chain []int) int {
	row, found := p.maps[side].Row(line), -1
	for _, i := range chain {
		if j := &p.joints[i]; j.closed() {
			if j.covers(row) {
				return i
			}
			if found < 0 {
				found = i
			}
		}
	}
	return found
}

// close は、i 番目の範囲を閉じる。入れ子にならずに重なる閉じた範囲は、先に開く。
//
// req: FR-507
func (p *Pair) close(i int) {
	j := p.joints[i].Span
	for k := range p.joints {
		o := &p.joints[k]
		if o.Start >= j.End {
			break
		}
		if o.Start < j.Start && j.Start < o.End && o.End < j.End || j.Start < o.Start && j.End < o.End {
			o.set(false)
		}
	}
	p.joints[i].set(true)
	p.settle()
}

// closedEnd は、Table の closedEnd の、見比べの間の動きである。閉じている未変更の範囲の行では、その最後の行を返す。
func (p *Pair) closedEnd(side, line int) int {
	if p.valid {
		if i := p.coverAt(p.maps[side].Row(line)); i >= 0 {
			_, stop := p.maps[side].LinesIn(p.groups[i].Start, p.groups[i].End)
			return stop - 1
		}
	}
	chain := p.chain(side, line)
	if i := p.outermost(side, line, chain); i >= 0 && p.joints[i].covers(p.maps[side].Row(line)) {
		_, stop := p.maps[side].LinesIn(p.joints[i].Start, p.joints[i].End)
		return stop - 1
	}
	return line
}

// openWhere は、閉じた範囲のうち f が true を返すものを開き、開いたかを返す。
func (p *Pair) openWhere(f func(s Span) bool) (opened bool) {
	for i := range p.joints {
		if j := &p.joints[i]; j.closed() && f(j.Span) {
			j.set(false)
			opened = true
		}
	}
	n := len(p.shuts)
	p.shuts = slices.DeleteFunc(p.shuts, func(s shut) bool { return f(s.Span) })
	opened = opened || len(p.shuts) < n
	if opened {
		p.refresh()
	}
	return opened
}

// ShowRow は、画面の行 row が隠れていれば、見えるまで範囲を開く。row から始まる範囲は閉じたままにする。
//
// req: FR-508
func (p *Pair) ShowRow(row int) {
	if p.ensure(); p.valid {
		p.openWhere(func(s Span) bool { return s.Start < row && row < s.End })
	}
}
