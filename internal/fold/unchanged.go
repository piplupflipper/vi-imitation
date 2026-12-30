package fold

import (
	"slices"
	"sort"
)

// 見比べの間に、変更の無い行の並びをまとめて閉じる切り替えである（FR-533、FR-534。基本設計 6.8 の「未変更の範囲の折りたたみ」）。
//
// 閉じる対象（未変更の範囲）は、差分を計算した側が、画面の行の範囲として SetRows で渡す。変更のある行も詰め物も含まないので、両側に
// 同じ数の行がある。構文の範囲（joint）と違い、差分が変わるたびに別のものになるので、範囲ごとの開閉の状態は持たない。
// 代わりに、閉じている所（shut）を、両側の行の範囲で持つ。
//
//   - CloseUnchanged で始め、OpenUnchanged で終える。始めている間（blocks が true）は、za、zc、zo、zC、zO、zM、zR が、未変更の範囲も
//     開閉する。始めていなければ、構文の範囲だけがあるときと同じに働く
//   - 差分が変わったら、閉じている所を、新しい未変更の範囲と重なる所まで縮める（remapShuts）。広げることは無いので、変更が消えても、
//     見えている行は隠れない。広げるのは、利用者が閉じる操作だけである
//   - 閉じた構文の範囲が、閉じている所の途中から始まって外へ出るときは、閉じている所を、構文の範囲の手前までに縮める（trimShuts）
//   - 閉じた構文の範囲が、閉じている所の途中で終わるときは、残りだけを別の閉じた行として出す。構文の範囲を開くと、元の形に戻る（arrange）

// minUnchanged は、閉じる未変更の範囲の行の数の下限である。1 行を閉じても、画面の行は減らない。
const minUnchanged = 2

// shut は、閉じている未変更の範囲（その一部のことがある）である。Span は画面の行の範囲、lines は両側の行の範囲である。
// 画面の行の対応が古い間は、lines だけを編集に合わせてずらす。
type shut struct {
	Span
	lines [2]Span
}

// HidesUnchanged は、閉じた未変更の範囲が、画面に 1 つでも出ているかを返す。
func (p *Pair) HidesUnchanged() bool { return slices.Contains(p.plain, true) }

// CloseUnchanged は、未変更の範囲をすべて閉じる。閉じる範囲が無ければ、何もせずに false を返す。
//
// 閉じた構文の範囲のうち、未変更の範囲のどれか 1 つにすべて収まるものは閉じたまま残し、ほかは開く。変更のある行と、その前後に残す行を
// すべて見せるためである。
//
// req: FR-533
func (p *Pair) CloseUnchanged() bool {
	if p.ensure(); !p.valid || len(p.unchanged) == 0 {
		return false
	}
	for i := range p.joints {
		j := &p.joints[i]
		if u, ok := p.unchangedAt(j.Start); j.closed() && (!ok || u.End < j.End) {
			j.set(false)
		}
	}
	p.blocks = true
	p.shutAll()
	p.refresh()
	return true
}

// OpenUnchanged は、未変更の範囲をすべて開き、za などの対象から外す。構文の範囲の状態は変えない。
//
// req: FR-533
func (p *Pair) OpenUnchanged() {
	p.blocks, p.shuts = false, nil
	if p.valid {
		p.refresh()
	}
}

// shutAll は、すべての未変更の範囲を閉じている所にする。
func (p *Pair) shutAll() {
	p.shuts = p.shuts[:0]
	for _, u := range p.unchanged {
		p.shuts = append(p.shuts, shut{Span: u})
	}
}

// spanAt は、上から並べた、重ならない範囲 spans のうち、画面の行 row を含むものの添字を返す。無ければ -1 を返す。
func spanAt(spans []Span, row int) int {
	i := sort.Search(len(spans), func(i int) bool { return spans[i].Start > row }) - 1
	if i >= 0 && row < spans[i].End {
		return i
	}
	return -1
}

// unchangedAt は、画面の行 row を含む未変更の範囲を、ok を true にして返す。
func (p *Pair) unchangedAt(row int) (u Span, ok bool) {
	if i := spanAt(p.unchanged, row); i >= 0 {
		return p.unchanged[i], true
	}
	return Span{}, false
}

// inBlock は、画面の行 row が、za などで開閉できる未変更の範囲に入るかを返す。
func (p *Pair) inBlock(row int) bool {
	_, ok := p.unchangedAt(row)
	return p.blocks && ok
}

// openBlock は、閉じた範囲に入っていない画面の行 row を含む未変更の範囲を、ok を true にして返す。前後の閉じた構文の範囲と
// 重なる所は除く。row が閉じた範囲に入っているか、除いた後の範囲が短くて閉じられなければ、ok は false である。
func (p *Pair) openBlock(row int) (s Span, ok bool) {
	s, ok = p.unchangedAt(row)
	if !p.blocks || !ok || spanAt(p.groups, row) >= 0 {
		return Span{}, false
	}
	for i, g := range p.groups {
		switch {
		case p.plain[i]:
		case g.Start < s.Start:
			s.Start = max(s.Start, g.End)
		case g.End > s.End:
			s.End = min(s.End, g.Start)
		}
	}
	return s, s.End-s.Start >= minUnchanged
}

// shutBlock は、画面の行の範囲 s（openBlock の結果）を閉じる。同じ未変更の範囲の中の、s と重なるか隣り合う閉じている所とは、1 つにする。
//
// req: FR-534
func (p *Pair) shutBlock(s Span) {
	u, _ := p.unchangedAt(s.Start)
	kept := p.shuts[:0:0]
	for _, o := range p.shuts {
		if o.End < s.Start || s.End < o.Start || o.End <= u.Start || u.End <= o.Start {
			kept = append(kept, o)
			continue
		}
		s = Span{Start: min(s.Start, o.Start), End: max(s.End, o.End)}
	}
	i := sort.Search(len(kept), func(i int) bool { return kept[i].Start > s.Start })
	p.shuts = slices.Insert(kept, i, shut{Span: s})
	p.arrange()
}

// openShut は、groups の i 番目に出している、閉じている所を開く。ちょうど同じ行を閉じている構文の範囲も、開かないと画面が変わらないので開く。
// recurse なら、中の構文の範囲もすべて開く。
//
// req: FR-534
func (p *Pair) openShut(i int, recurse bool) {
	g := p.groups[i]
	// 前の構文の範囲と重なる所を除いて出していることがあるので、終わりで見分ける。
	p.shuts = slices.DeleteFunc(p.shuts, func(s shut) bool { return s.End == g.End })
	for k := range p.joints {
		if j := &p.joints[k]; j.Span == g || recurse && g.Start <= j.Start && j.Start < g.End {
			j.set(false)
		}
	}
	p.arrange()
}

// openShutsIn は、画面の行の範囲 s に始まる閉じている所を開く。
func (p *Pair) openShutsIn(s Span) {
	p.shuts = slices.DeleteFunc(p.shuts, func(o shut) bool { return s.Start <= o.Start && o.Start < s.End })
}

// coverAt は、画面の行 row が入る、画面に 1 行で出す閉じた範囲が、閉じている所（shuts）のものなら、groups の中の添字を返す。
// 構文の範囲のものか、閉じた範囲に入っていなければ -1 を返す。
func (p *Pair) coverAt(row int) int {
	if len(p.shuts) == 0 {
		return -1
	}
	if i := spanAt(p.groups, row); i >= 0 && p.plain[i] {
		return i
	}
	return -1
}

// hidingShut は、構文の範囲 j の最初の画面の行を隠しているか、j の全体を 1 行にしている閉じている所の、groups の中の添字を返す。
// 無ければ -1 を返す。閉じた行から始まり、それより下まで続く範囲は、最初の行が見えているので、隠れていないとする。
func (p *Pair) hidingShut(j Span) int {
	if i := p.coverAt(j.Start); i >= 0 && (p.groups[i].Start < j.Start || j.End <= p.groups[i].End) {
		return i
	}
	return -1
}

// settle は、開閉の状態を変えた後に、続く処理が groups を読めるようにする。まとめて閉じる切り替えを始めていなければ、何もしない
// （groups は refresh が作り直す）。
func (p *Pair) settle() {
	if p.blocks {
		p.arrange()
	}
}

// trimShuts は、画面に 1 行で出す閉じた構文の範囲 outer（上から並べ、重ならない）のうち、閉じている所の途中から始まって外へ出るものの
// 手前までに、閉じている所を縮める。短くなって閉じられないものは除く。
//
// 縮めずに隠したままにすると、閉じた構文の範囲の残る行が見えない。
//
// req: FR-534
func (p *Pair) trimShuts(outer []Span) {
	kept := p.shuts[:0]
	for _, s := range p.shuts {
		if i := spanAt(outer, s.End-1); i >= 0 && s.Start < outer[i].Start && s.End < outer[i].End {
			s.End = outer[i].Start
		}
		if s.End-s.Start >= minUnchanged {
			kept = append(kept, s)
		}
	}
	p.shuts = kept
}

// setShutLines は、閉じている所の両側の行の範囲を、今の対応で決め直す。
func (p *Pair) setShutLines() {
	for i := range p.shuts {
		s := &p.shuts[i]
		for side, m := range p.maps {
			s.lines[side].Start, s.lines[side].End = m.LinesIn(s.Start, s.End)
		}
	}
}

// arrange は、閉じた構文の範囲と閉じている所から、画面に 1 行で出す閉じた範囲（groups と plain）を作り直す。
func (p *Pair) arrange() {
	outer := p.outer[:0]
	for i := range p.joints {
		if j := &p.joints[i]; j.closed() && (len(outer) == 0 || outer[len(outer)-1].End <= j.Start) {
			outer = append(outer, j.Span)
		}
	}
	p.outer = outer
	p.trimShuts(outer)
	p.groups, p.plain = p.groups[:0], p.plain[:0]
	end := 0 // 並べた範囲の終わり
	add := func(s Span, plain bool) {
		p.groups, p.plain = append(p.groups, s), append(p.plain, plain)
		end = s.End
	}
	for i, k := 0, 0; i < len(outer) || k < len(p.shuts); {
		if k < len(p.shuts) {
			// 同じ行から始まるなら、長いほうを出す。
			if s := p.shuts[k].Span; i == len(outer) || s.Start < outer[i].Start || s.Start == outer[i].Start && s.End >= outer[i].End {
				k++
				// 前の構文の範囲と重なる所は、その範囲の 1 行に入る。
				if s.Start = max(s.Start, end); s.End-s.Start >= minUnchanged {
					add(s, true)
				}
				continue
			}
		}
		if outer[i].Start >= end {
			add(outer[i], false)
		}
		i++
	}
}

// remapShuts は、画面の行の対応と未変更の範囲が新しくなったときに、閉じている所を決め直す。両側の行の範囲のどちらにも入り、
// 新しい未変更の範囲に入る所だけを残す。新しい変更と、その前後に残す行は見えるようになる。
//
// req: FR-534
func (p *Pair) remapShuts() {
	if len(p.shuts) == 0 {
		return
	}
	var out []shut
	for _, s := range p.shuts {
		r := Span{End: maxRow}
		for side, m := range p.maps {
			l := s.lines[side]
			if l.End <= l.Start {
				r.End = 0 // 片側の行がすべて消えたか、行ごと置き換わった
				break
			}
			r.Start, r.End = max(r.Start, m.Row(l.Start)), min(r.End, m.Row(l.End-1)+1)
		}
		if n := len(out); n > 0 {
			r.Start = max(r.Start, out[n-1].End)
		}
		i := sort.Search(len(p.unchanged), func(i int) bool { return p.unchanged[i].End > r.Start })
		for ; i < len(p.unchanged) && p.unchanged[i].Start < r.End; i++ {
			u := p.unchanged[i]
			if c := (Span{Start: max(u.Start, r.Start), End: min(u.End, r.End)}); c.End-c.Start >= minUnchanged {
				out = append(out, shut{Span: c})
			}
		}
	}
	p.shuts = out
}

// maxRow は、画面の行の番号の上限の代わりに使う値である。
const maxRow = int(^uint(0) >> 1)

// shiftShuts は、閉じている所の、side の側の行の範囲を、その側の編集 edits に合わせてずらす。
func (p *Pair) shiftShuts(side int, edits []Edit) {
	if len(p.shuts) == 0 {
		return
	}
	spans := make([]Span, len(p.shuts))
	for i, s := range p.shuts {
		spans[i] = s.lines[side]
	}
	for i, s := range ShiftSpans(spans, edits) {
		p.shuts[i].lines[side] = s
	}
}

// Unchanged は、残る行が line である閉じた範囲が、未変更の範囲を閉じたものかを返す。見比べの間の表でなければ false である。
//
// req: FR-533
func (t *Table) Unchanged(line int) bool {
	i := t.headAt(line)
	return i >= 0 && t.heads[i].Start == line && t.heads[i].plain
}
