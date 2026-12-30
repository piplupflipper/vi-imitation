// Package fold は、1 つのバッファの折りたためる行の範囲と、開閉の状態と、隠した行を除いた行の数え方を持つ（基本設計 6.7 の「折りたたみ」）。
//
// 範囲は拡張機能が fold/set（ext.FoldSetParams）で渡し、開閉は利用者が z のキー（internal/command の fold.go）で変える。
// 描画（internal/ui）、上下の移動とスクロール（internal/command）、表示のデータの持ち主（internal/editor）が同じ 1 つの表（Table）を読む。
// internal/ui と internal/command は同じ層で互いを import しないので、internal/scroll と同じく土台の層に置いた。
//
// # 見えている行の番号
//
// 閉じた範囲は、最初の行だけを残し、2 行目から最後の行までを隠す。隠した行の高さは 0 である。
// 高さ 0 の行を 1 行ずつたどると、すべて閉じた大きいファイルで遅くなるので、隠した行を除いて数えた行の番号（見えている行の番号）を使う。
// Table の Index がバッファの行の番号を見えている行の番号に、Line がその逆に直し、Count が見えている行の数を返す。
// どれも、閉じた範囲の数の対数の時間で済む。縦の位置の数え方（internal/scroll）は、見えている行の番号の上でそのまま使えるので、
// 折りたたみの分岐を持たない。閉じた範囲が無ければ、2 つの番号は同じである。
//
// 閉じた範囲の中の行（隠した行）は、残る行（範囲の最初の行）と同じ番号になる。
//
// 見比べている 2 つのバッファでは、両側を同時に開閉する表の組（Pair。pair.go）を使う。組の表も同じ Table で、読む側は区別しない。
//
// Table のメソッドは、レシーバーが nil でも、範囲の無い表として働く（書き換えるものを除く）。
// 1 つの Table を使うのは、イベントループの goroutine 1 つだけである。このリポジトリの他のパッケージを import しない。
package fold

import (
	"cmp"
	"maps"
	"slices"
	"sort"
)

// Span は、折りたためる行の範囲である。Start は最初の行（閉じたときに残る行）、End は最後の行の次の行である（0 から数える半開の範囲）。
type Span struct {
	Start, End int
}

// foldable は、範囲が 2 行以上かを返す。
func (s Span) foldable() bool { return s.Start >= 0 && s.End-s.Start >= 2 }

// item は、持っている範囲の 1 つと、その開閉の状態である。Span は、ShiftEdits の後は Table.sync を呼ぶまで古い（shift.go）。
type item struct {
	Span
	closed bool

	// 残りは、Table.index がある間だけ使う（shift.go）。startAt と endAt は、index の starts と ends の中の番号である。
	// usable は 2 行以上か、touched は処理中の変更の編集の行に端があったか、lost は最初の行が行ごと置き換わったかである。
	startAt, endAt        int
	usable, touched, lost bool

	// twin は、見比べの間に一緒に開閉する、もう片側の範囲である（pair.go）。無ければ nil である。
	twin *item
}

// open は、範囲を、一緒に開閉するもう片側の範囲も含めて開く。
func (it *item) open() {
	it.closed = false
	if it.twin != nil {
		it.twin.closed = false
	}
}

// head は、画面に 1 行で出す閉じた範囲（ほかの閉じた範囲の中に無いもの）である。
type head struct {
	Span
	// before は、この範囲より前の、隠した行の数である。
	before int
	// changed は、見比べの間に、隠した画面の行のうち、差分の塊に入る行の数である（pair.go）。
	changed int
	// plain は、未変更の範囲を閉じたものかである（unchanged.go）。
	plain bool
}

// hidden は、範囲が隠す行の数を返す。
func (h head) hidden() int { return h.End - h.Start - 1 }

// Table は、1 つのバッファの折りたためる範囲の全体である。ゼロ値は、範囲の無い表である。
type Table struct {
	// owners は、一覧を送った拡張機能ごとの範囲である。始まりの行の順に並ぶ。編集でずらして 2 行に満たなくなった範囲も、
	// 次の一覧で置き換わるまで残す（items には入れない）。
	owners map[string][]*item
	// items は、使っている範囲を始まりの行の順に並べたものである。どの 2 つも、始まりの行が違い、入れ子になるか重ならない。
	// parent は、items の添字ごとの、それを直に含む範囲の添字（無ければ -1）である。
	items  []*item
	parent []int
	// heads は、画面に 1 行で出す閉じた範囲を、上から並べたものである。いつも最新である。
	heads []head
	gen   uint64

	// index は、ShiftEdits が範囲をずらすための、端の列である（shift.go）。範囲の集まりが変わると捨て、次の ShiftEdits で作る。
	// stale は、範囲の Start と End、items、parent が index より古いかである。sync が直す。
	index *index
	stale bool
	// open は、閉じている範囲が 1 つも無いと分かっているかである（allOpen）。
	open bool

	// pair は、見比べの間に使う表の組で、side はその中のこの表の側である（pair.go）。見比べの間の表でなければ nil である。
	// このとき heads は、もう片側だけにある範囲を閉じて隠した行も含み、隠した行が 0 行のこともある。
	pair *Pair
	side int
}

// Set は、拡張機能 owner の一覧を spans に置き換える。lines はバッファの行の数で、それより後ろの行は切る。
//
//   - 2 行に満たない範囲、一覧の前の範囲と始まりの行が同じ範囲、始まりの行が前にある範囲と入れ子にならずに行を分け合う範囲は捨てる
//   - 始まりの行が前の一覧の範囲と同じ範囲は、開閉の状態を引き継ぐ（前の一覧に複数あるときの選び方は sources）。ほかの範囲は開いている
//   - 前の一覧の閉じた範囲が新しい一覧に無ければ、閉じたまま残す。離れた場所の入力の途中で構文木が崩れたときに、閉じた範囲が一斉に
//     開くのを避けるためである。利用者が開いた後の次の一覧で消える。新しい一覧の範囲と入れ子にならずに重なるものは残さない（開く）
//   - spans が空なら、閉じた範囲も残さずに、owner の範囲をすべて消す
//
// req: FR-464
func (t *Table) Set(owner string, spans []Span, lines int) {
	if len(spans) == 0 {
		t.Remove(owner)
		return
	}
	t.flush()
	fresh := make([]*item, 0, len(spans))
	for _, s := range spans {
		s.End = min(s.End, lines)
		if s.foldable() {
			fresh = append(fresh, &item{Span: s})
		}
	}
	sortItems(fresh)
	fresh, _ = nest(fresh, nil)
	byStart := make(map[int]*item, len(fresh))
	for _, it := range fresh {
		byStart[it.Start] = it
	}
	var kept []*item
	for _, old := range sources(t.owners[owner]) {
		if !old.closed {
			continue
		}
		if it := byStart[old.Start]; it != nil {
			it.closed = true
		} else if old.foldable() {
			kept = append(kept, old)
		}
	}
	if t.owners == nil {
		t.owners = map[string][]*item{}
	}
	t.owners[owner] = mergeKept(fresh, kept)
	t.index = nil
	t.rebuild()
}

// sources は、前の一覧の範囲 items（ずらす前の始まりの行の順）から、始まりの行ごとに、開閉の状態を引き継ぐ 1 つを選んで返す。
//
// 編集でずらすと、複数の範囲が同じ行から始まることがある。閉じた範囲の全体を消すと、空になった範囲が消した位置に残り、すぐ下の範囲が
// 同じ行へ来る。このときは 2 行以上の範囲（来たほう）を選び、空になった範囲の状態は使わない。
// どれも 2 行に満たなければ、開いているものが 1 つでもあればそれを選び（引き継がずに開く）、すべて閉じているときだけ閉じたものを選ぶ。
// 閉じた関数の全体を 1 つの編集で置き換えると範囲が空になるが、置き換えた後の関数は同じ行から始まるので、閉じたままにする。
// 複数の範囲をまとめて置き換えて状態が食い違うときは、次の一覧の範囲がどれに当たるかが分からない（上の関数を消して、下の関数を変えたかも
// しれない）ので、利用者が閉じていない範囲を閉じないことを優先する。閉じた関数の中に開いた範囲があれば、全体を置き換えると開く。
func sources(items []*item) []*item {
	var out []*item
	at := map[int]int{} // 始まりの行から、out の添字
	for _, it := range items {
		i, ok := at[it.Start]
		if !ok {
			at[it.Start] = len(out)
			out = append(out, it)
		} else if !out[i].foldable() && (it.foldable() || !it.closed) {
			out[i] = it
		}
	}
	return out
}

// Remove は、拡張機能 owner の範囲を消す。隠していた行は見えるようになる。
//
// req: FR-464
func (t *Table) Remove(owner string) {
	if _, ok := t.owners[owner]; !ok {
		return
	}
	t.flush()
	delete(t.owners, owner)
	t.index = nil
	t.rebuild()
}

// Shift は、すべての範囲を、バッファへの編集に合わせてずらす。shift は、編集の前の範囲を編集の後の範囲へ写す関数である。
// 開閉の状態は変えない。
//
// すべての範囲を 1 つずつ写して並べ直すので、範囲の数だけの時間がかかる。バッファへの編集には ShiftEdits を使う。
// テストは、この素直な形を ShiftEdits と比べる基準に使う。
//
// req: FR-464
func (t *Table) Shift(shift func(start, end int) (int, int)) {
	if t == nil || len(t.owners) == 0 {
		return
	}
	t.flush()
	changed := false
	for _, items := range t.owners {
		for _, it := range items {
			start, end := shift(it.Start, it.End)
			if start != it.Start || end != it.End {
				it.Start, it.End = start, end
				changed = true
			}
		}
	}
	if changed {
		t.index = nil
		t.rebuild()
	}
}

// sortItems は、範囲を始まりの行の順に並べる。始まりの行が同じものの順は変えない。
func sortItems(items []*item) {
	slices.SortStableFunc(items, func(a, b *item) int { return cmp.Compare(a.Start, b.Start) })
}

// nest は、始まりの行の順に並んだ items から、前の範囲と始まりの行が同じ範囲と、前の範囲と入れ子にならずに行を分け合う範囲を除いて返す。
// 返す範囲は items を書き換えて詰める。parent は、返す範囲ごとの、それを直に含む範囲の添字（無ければ -1）で、渡した parent の領域を使い回す。
func nest(items []*item, parent []int) (_ []*item, _ []int) {
	out := items[:0]
	parent = parent[:0]
	top := -1 // 開いている（まだ終わっていない）最も内側の範囲の添字
	for _, it := range items {
		for top >= 0 && out[top].End <= it.Start {
			top = parent[top]
		}
		if top >= 0 && (out[top].Start == it.Start || out[top].End < it.End) {
			continue
		}
		out, parent = append(out, it), append(parent, top)
		top = len(out) - 1
	}
	clear(items[len(out):]) // 除いた範囲を手放す
	return out, parent
}

// mergeKept は、新しい一覧の範囲 fresh と、前の一覧から残す閉じた範囲 kept（どちらも始まりの行の順で、それぞれの中では入れ子になるか
// 重ならない。2 つの間で始まりの行は重ならない）を、始まりの行の順に並べて返す。fresh と入れ子にならずに重なる kept は除く。
func mergeKept(fresh, kept []*item) []*item {
	if len(kept) == 0 {
		return fresh
	}
	isKept := make(map[*item]bool, len(kept))
	for _, it := range kept {
		isKept[it] = true
	}
	all := append(slices.Clone(fresh), kept...)
	sortItems(all)
	drop := map[*item]bool{}
	var open []*item // まだ終わっていない範囲。後ろほど内側
	for _, it := range all {
		for n := len(open); n > 0 && open[n-1].End <= it.Start; n = len(open) {
			open = open[:n-1]
		}
		if isKept[it] {
			if n := len(open); n > 0 && open[n-1].End < it.End {
				drop[it] = true
				continue
			}
		} else {
			for n := len(open); n > 0 && open[n-1].End < it.End; n = len(open) {
				drop[open[n-1]] = true // fresh どうしは重ならないので、除くのは kept だけである
				open = open[:n-1]
			}
		}
		open = append(open, it)
	}
	return slices.DeleteFunc(all, func(it *item) bool { return drop[it] })
}

// rebuild は、拡張機能ごとの範囲を 1 つに並べ直し（items と parent）、隠した行の数え方（heads）を作り直す。
// 別の拡張機能の範囲と入れ子にならないものと、始まりの行が同じものは、始まりの行の順（同じなら拡張機能の ID の順）で後のものを使わない。
// 範囲の Start と End は最新でなければならない（flush）。
func (t *Table) rebuild() {
	t.arrange()
	switch {
	case t.pair == nil:
		t.refresh()
	case t.pair.valid:
		t.pair.join()
	}
}

// arrange は、rebuild の、拡張機能ごとの範囲を 1 つに並べ直す部分である。
// 閉じた範囲があると変更のたびに呼ぶことがあるので、items と parent の領域を使い回す。
func (t *Table) arrange() {
	t.stale = false
	n := len(t.items)
	all := t.items[:0]
	for _, id := range slices.Sorted(maps.Keys(t.owners)) {
		for _, it := range t.owners[id] {
			if it.foldable() {
				all = append(all, it)
			}
		}
	}
	if len(all) < n {
		clear(t.items[len(all):n]) // 使わなくなった範囲を手放す
	}
	sortItems(all)
	t.items, t.parent = nest(all, t.parent)
}

// refresh は、開閉の状態から heads を作り直し、変わっていれば世代の番号を進める。開閉の状態を変えたら、いつも呼ぶ。
// 見比べの間の表では、もう片側の表の heads も作り直す。画面の行の対応が古い間は、新しい対応が届いたときに作り直すので、何もしない。
func (t *Table) refresh() {
	if t.pair != nil {
		if t.pair.valid {
			t.pair.refresh()
		}
		return
	}
	old := t.heads // 同じ領域に書くので、書く前に比べる
	t.heads, t.open = old[:0], false
	changed := false
	end, hidden := 0, 0
	for _, it := range t.items {
		if !it.closed || it.Start < end {
			continue
		}
		h := head{Span: it.Span, before: hidden}
		i := len(t.heads)
		changed = changed || i >= len(old) || old[i] != h
		t.heads = append(t.heads, h)
		hidden += h.hidden()
		end = it.End
	}
	if changed || len(t.heads) != len(old) {
		t.gen++
	}
}

// Empty は、折りたためる範囲が 1 つも無いかを返す。見比べの間の表では、両側に無いかを返す。
// 変更の無い行の並びをまとめて閉じる切り替えを始めていれば、未変更の範囲も数える。
func (t *Table) Empty() bool {
	if t != nil && t.pair != nil {
		p := t.pair
		return p.tables[0].none() && p.tables[1].none() && (!p.blocks || len(p.unchanged) == 0)
	}
	return t.none()
}

// none は、この表に、使える範囲が 1 つも無いかを返す。
func (t *Table) none() bool {
	if t != nil && t.stale {
		return t.index.usable == 0 // 2 行以上の範囲があれば、少なくとも最初の 1 つは使う
	}
	return t == nil || len(t.items) == 0
}

// Folded は、閉じた範囲（隠した行）が 1 つでもあるかを返す。
func (t *Table) Folded() bool { return t != nil && len(t.heads) > 0 }

// Gen は、画面に 1 行で出す閉じた範囲の並びの世代の番号である。並びが変わるたびに進み、閉じた範囲が無ければ 0 である。
// 描画が、縦の位置を決め直すかの判定に使う。開いている範囲と、閉じた範囲の中の範囲は縦の位置に影響しないので、それだけが変わっても進めない。
// 拡張機能は編集のたびに一覧を送り直すので、進めると、範囲が無いバッファなら動かない画面が、一覧の届くたびに動くためである。
func (t *Table) Gen() uint64 {
	if !t.Folded() {
		return 0
	}
	return t.gen
}

// headAt は、始まりの行が line 以下の最後の閉じた範囲の添字を返す。無ければ -1 である。
func (t *Table) headAt(line int) int {
	if t == nil {
		return -1
	}
	return sort.Search(len(t.heads), func(i int) bool { return t.heads[i].Start > line }) - 1
}

// ClosedAt は、行 line が閉じた範囲に入っていれば、画面に 1 行で出すその範囲（最も外側の閉じた範囲）を ok を true にして返す。
// line が残る行（範囲の最初の行）でも、隠した行でもよい。
func (t *Table) ClosedAt(line int) (s Span, ok bool) {
	if i := t.headAt(line); i >= 0 && line < t.heads[i].End {
		return t.heads[i].Span, true
	}
	return Span{}, false
}

// Changed は、残る行が line である閉じた範囲が隠した画面の行のうち、差分の塊に入る行（詰め物を含む）の数を返す。
// 見比べの両側で同じ数になる。見比べの間の表でなければ 0 である。
//
// req: FR-508
func (t *Table) Changed(line int) int {
	if i := t.headAt(line); i >= 0 && t.heads[i].Start == line {
		return t.heads[i].changed
	}
	return 0
}

// Head は、行 line を描く行を返す。line が閉じた範囲に入っていれば、残る行（範囲の最初の行）で、そうでなければ line である。
func (t *Table) Head(line int) int {
	if s, ok := t.ClosedAt(line); ok {
		return s.Start
	}
	return line
}

// Next は、行 line の下に見える行を返す。line が閉じた範囲に入っていれば、範囲の最後の行の次の行である。
// バッファの最後の行の下では、行の数以上の番号を返す。
func (t *Table) Next(line int) int {
	if s, ok := t.ClosedAt(line); ok {
		return s.End
	}
	return line + 1
}

// Prev は、行 line の上に見える行を返す。閉じた範囲なら、残る行である。最初の行の上では -1 を返す。
func (t *Table) Prev(line int) int { return t.Head(t.Head(line) - 1) }

// Index は、バッファの行 line の、見えている行の番号（隠した行を除いて 0 から数える）を返す。
// line が隠した行なら、残る行の番号である。バッファの最後の行より後ろの行も、そのまま続けて数える。
//
// req: FR-465
func (t *Table) Index(line int) int {
	i := t.headAt(line)
	if i < 0 {
		return line
	}
	h := t.heads[i]
	if line < h.End {
		return h.Start - h.before
	}
	return line - h.before - h.hidden()
}

// Line は、Index の逆で、見えている行の番号 index の、バッファの行の番号を返す。
//
// req: FR-465
func (t *Table) Line(index int) int {
	if t == nil {
		return index
	}
	i := sort.Search(len(t.heads), func(i int) bool { return t.heads[i].Start-t.heads[i].before >= index })
	if i < len(t.heads) && t.heads[i].Start-t.heads[i].before == index {
		return t.heads[i].Start
	}
	if i == 0 {
		return index
	}
	h := t.heads[i-1]
	return index + h.before + h.hidden()
}

// Count は、行の数が lines のバッファの、見えている行の数を返す。
func (t *Table) Count(lines int) int {
	if !t.Folded() {
		return lines
	}
	h := t.heads[len(t.heads)-1]
	return lines - h.before - h.hidden()
}

// inner は、行 line を含む最も内側の範囲の添字を返す。無ければ -1 である。
func (t *Table) inner(line int) int {
	if t == nil {
		return -1
	}
	t.sync()
	i := sort.Search(len(t.items), func(i int) bool { return t.items[i].Start > line }) - 1
	for i >= 0 && t.items[i].End <= line {
		i = t.parent[i]
	}
	return i
}

// chain は、行 line を含む範囲の添字を、外側から順に返す。
func (t *Table) chain(line int) []int {
	var out []int
	for i := t.inner(line); i >= 0; i = t.parent[i] {
		out = append(out, i)
	}
	slices.Reverse(out)
	return out
}
