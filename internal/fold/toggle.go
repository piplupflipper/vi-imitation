package fold

import "slices"

// 開閉の操作である。動きは Neovim 0.12.5 の src/nvim/fold.c（setManualFoldWin、setFoldRepeat、opFoldRange、foldOpenNested）に合わせた。
// 本体は 'foldlevel' を持たないので、zM と zR は、すべての範囲を閉じる、開く、とする（Neovim で zM と zR だけを使ったときと同じ見え方になる）。
//
// line を含む範囲が無ければ、found を false にして返す。呼び出し側は、Neovim の E490 に当たる誤りにする。
// 範囲があって、開閉の状態が変わらなかったとき（開いている範囲の上の Open など）は、found を true にして何もしない。

// Open は、行 line を含む閉じた範囲を、外側から count 段だけ開く（zo）。開いた範囲の中の閉じた範囲は、閉じたままにする。
//
// req: FR-467
func (t *Table) Open(line, count int) (found bool) { return t.repeat(line, count, true) }

// Close は、行 line を含む開いている範囲を、内側から count 段だけ閉じる（zc）。line が閉じた範囲に入っていれば、その 1 つ外の範囲を閉じる。
//
// req: FR-467
func (t *Table) Close(line, count int) (found bool) { return t.repeat(line, count, false) }

// Toggle は、行 line が閉じた範囲に入っていれば Open を、そうでなければ Close を行う（za）。
// 見比べの間は、閉じた範囲に入っていない行でも、Close でなく開くことがある（Pair の toggle）。
//
// req: FR-467
func (t *Table) Toggle(line, count int) (found bool) {
	t.ready()
	_, closed := t.ClosedAt(line)
	if t != nil && t.pair != nil && !closed {
		return t.pair.toggle(t.side, line, count)
	}
	return t.repeat(line, count, closed)
}

// ready は、開閉を変える前に呼ぶ。見比べの間の表では、画面の行の対応が古ければ、計算し直させる（pair.go）。
func (t *Table) ready() {
	if t != nil && t.pair != nil {
		t.pair.ensure()
	}
}

// has は、行 line の開閉に関わる範囲があるかを返す。
func (t *Table) has(line int) bool {
	if t != nil && t.pair != nil {
		return t.pair.has(t.side, line)
	}
	return t.inner(line) >= 0
}

// repeat は、行 line の範囲を 1 段ずつ、count 段だけ開くか閉じる。変える範囲が無くなれば止める。
func (t *Table) repeat(line, count int, opening bool) (found bool) {
	t.ready()
	if !t.has(line) {
		return false
	}
	changed := false
	for range max(count, 1) {
		if !t.step(line, opening, false) {
			break
		}
		changed = true
	}
	if changed {
		t.refresh()
	}
	return true
}

// OpenRecursive は、行 line を隠している範囲と、その中のすべての範囲を開く（zO）。
//
// req: FR-467
func (t *Table) OpenRecursive(line int) (found bool) { return t.recurse(line, true) }

// CloseRecursive は、行 line を含むすべての範囲を閉じる（zC）。line を含まない範囲の状態は変えない。
//
// req: FR-467
func (t *Table) CloseRecursive(line int) (found bool) { return t.recurse(line, false) }

// recurse は、OpenRecursive（opening が true）と CloseRecursive である。
func (t *Table) recurse(line int, opening bool) (found bool) {
	t.ready()
	if !t.has(line) {
		return false
	}
	if t.step(line, opening, true) {
		t.refresh()
	}
	return true
}

// Range は、行 first から last まで（両端を含む）の範囲を、開く（opening が true）か閉じる（ビジュアルモードの zo、zc、zO、zC）。
// recurse でなければ、行ごとに 1 段だけ変え、変えた範囲の行は 1 回だけ数える。見比べの間に 1 段だけ閉じる動きは、Pair の closeRange にある。
//
// req: FR-467
func (t *Table) Range(first, last int, opening, recurse bool) (found bool) {
	t.ready()
	if t != nil && t.pair != nil && !opening && !recurse {
		return t.pair.closeRange(t.side, first, last)
	}
	changed := false
	for line := first; line <= last; {
		next := line
		if opening && !recurse {
			// 1 段だけ開くときは、開く範囲の後ろから続ける。
			next = t.closedEnd(line)
		}
		if t.has(line) {
			found = true
			changed = t.step(line, opening, recurse) || changed
		}
		if !opening && !recurse {
			// 1 段だけ閉じるときは、閉じた範囲の後ろから続ける。
			next = t.closedEnd(line)
		}
		line = next + 1
	}
	if changed {
		t.refresh()
	}
	return found
}

// closedEnd は、行 line が閉じた範囲に入っていれば、最も外側の閉じた範囲の最後の行を、そうでなければ line を返す。
// 開閉の途中（refresh の前）でも、今の状態で答える。
func (t *Table) closedEnd(line int) int {
	if t != nil && t.pair != nil {
		return t.pair.closedEnd(t.side, line)
	}
	for _, i := range t.chain(line) {
		if t.items[i].closed {
			return t.items[i].End - 1
		}
	}
	return line
}

// step は、行 line の範囲を 1 段だけ（recurse なら zO と zC の範囲を）開くか閉じ、状態が変わったかを返す。heads は作り直さない。
func (t *Table) step(line int, opening, recurse bool) (changed bool) {
	if t.pair != nil {
		return t.pair.step(t.side, line, opening, recurse)
	}
	last := -1 // 閉じた範囲に入るまでの、最も内側の開いている範囲
	for _, i := range t.chain(line) {
		it := t.items[i]
		if !opening && recurse {
			changed = changed || !it.closed
			it.closed = true
			continue
		}
		if it.closed {
			if !opening {
				break
			}
			it.closed = false
			for k := i + 1; recurse && k < len(t.items) && t.items[k].Start < it.End; k++ {
				t.items[k].closed = false
			}
			return true
		}
		last = i
	}
	if !opening && !recurse && last >= 0 {
		t.items[last].closed = true
		return true
	}
	return changed
}

// OpenAll は、すべての範囲を開く（zR）。
//
// req: FR-467
func (t *Table) OpenAll() { t.setAll(false) }

// CloseAll は、すべての範囲を、中の範囲も含めて閉じる（zM）。
//
// req: FR-467
func (t *Table) CloseAll() { t.setAll(true) }

// setAll は、すべての範囲の状態を closed にする。編集で使えなくなって items に入っていない範囲も、アンドゥで戻ったときのために変える。
// 見比べの間の表では、両側のすべての範囲を変える。変更の無い行の並びをまとめて閉じる切り替えを始めていれば、未変更の範囲も変える。
//
// req: FR-534
func (t *Table) setAll(closed bool) {
	if t == nil || len(t.owners) == 0 && t.pair == nil {
		return
	}
	t.ready()
	tables := []*Table{t}
	if t.pair != nil {
		tables = t.pair.tables[:]
	}
	for _, t := range tables {
		t.sync()
		for _, items := range t.owners {
			for _, it := range items {
				it.closed = closed
			}
		}
	}
	if p := t.pair; p != nil && p.valid {
		p.resolve()
		p.shuts = nil
		if closed && p.blocks {
			p.shutAll()
		}
	}
	t.refresh()
}

// ClosedStarts は、閉じた範囲の最初の行を、上から順に、重ねずに返す。閉じた範囲の中の閉じた範囲と、編集で使えなくなって items に
// 入っていない範囲も含める。
func (t *Table) ClosedStarts() []int {
	if t == nil || len(t.owners) == 0 {
		return nil
	}
	t.sync()
	var out []int
	for _, items := range t.owners {
		for _, it := range items {
			if it.closed {
				out = append(out, it.Start)
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// OpenAt は、最初の行が starts のどれかである範囲を開く。それを含む範囲と、その中の範囲の状態は変えない。ClosedStarts と同じく、
// 使えなくなった範囲も含める。
func (t *Table) OpenAt(starts map[int]bool) {
	if t == nil || len(starts) == 0 {
		return
	}
	t.ready()
	t.sync()
	for _, items := range t.owners {
		for _, it := range items {
			if starts[it.Start] {
				it.open()
			}
		}
	}
	t.refresh()
}

// Reveal は、行 line が隠れない（残る行でもない）ように、line を含む閉じた範囲だけを開き、開いたかを返す（Vim の zv）。
// 検索やジャンプで着いた行を見せるのに使う。
func (t *Table) Reveal(line int) (opened bool) {
	if _, ok := t.ClosedAt(line); !ok {
		return false
	}
	if p := t.pair; p != nil {
		if p.ensure(); !p.valid {
			return false
		}
		row := p.maps[t.side].Row(line)
		return p.openWhere(func(s Span) bool { return s.Start <= row && row < s.End })
	}
	for _, i := range t.chain(line) {
		t.items[i].closed = false
	}
	t.refresh()
	return true
}

// Show は、行 line が隠した行なら、見えるまで、範囲を外側から 1 段ずつ開く。残る行なら何もしない。
func (t *Table) Show(line int) {
	for t.Head(line) != line {
		if !t.Open(line, 1) {
			return
		}
	}
}
