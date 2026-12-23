package ui

import (
	"cmp"
	"slices"
	"sort"
)

// 折り返さない塊（拡張機能の noWrap/set。FR-388、FR-389。基本設計 6.7 の「行の折り返し」の「折り返さない塊」）。
//
// 行を折り返すとき（Frame.Wrap）でも、拡張機能が指定した行の塊は折り返さず、折り返さないときの行と同じく 1 つの見た目の行に描いて
// 右の端で切る（drawUnwrapped）。塊は、窓の全体の横の位置（Renderer.left。折り返すときは 0）とは別に、塊ごとに横の位置（左の端の列）を持ち、
// 塊のどの行もその位置から描く。Markdown のテーブルの行を 1 つの塊にすれば、罫線の列は縦にそろったまま横にずれる。
//
//   - 塊の行の高さは 1 である（Renderer.height、WrapLines.Rows）。縦のスクロール、gj と gk、ページ単位のスクロールは、この高さで数える
//   - カーソルが塊の行にあれば、描画のたびに、塊の位置を折り返さないときの横のスクロールと同じ規則（followLeft）で動かす。
//     カーソルが塊を出ても、塊の位置は保つ（Vim の leftcol が、カーソルが短い行へ移っても戻らないのと同じ考え）
//   - 塊の行の列（WrapLines の Column と ByteAt。望みの列、gj と gk、マウスで押した位置）は、塊の左の端から数える。
//     Column は、その文字を見せるように塊の位置を動かした後の位置（followLeft）から数える。カーソルを画面の外へ動かした直後
//     （描画で塊の位置が追いつく前）に望みの列を決めても、描画の後の位置からの列になり、続く j と k で同じ列に移るためである
//   - ルーラーの列は、行の先頭からの表示の列（折り返さないときと同じ）である
//   - 左右に切れていることを示す記号（Vim の listchars の extends と precedes）は描かない（全角文字が端に掛かるときの "<" と ">" は描く）
//
// 塊の位置は、塊の項目（NoWrapBlock）が持つ。拡張機能とバッファの組ごとの項目の並びは持ち主（internal/editor）が持ち、編集に合わせて
// 行の番号をずらす。バッファは 1 つの client のタブにしか出ない（FR-62）ので、項目の位置は、その窓と塊の組の位置になる。
// 重なる塊（行を共有する塊。拡張機能が別でもよい）は、つないだ全体を 1 つの塊（noWrapGroup）として扱い、同じ位置から描く。

// NoWrapBlock は、1 つの拡張機能が指定した、折り返さない塊の 1 つである。Start は塊の最初の行、End は最後の行の次の行（半開）である。
// 持ち主は、バッファへの編集に合わせて Start と End をずらし、ずらしたら NoWraps.Changed を呼ぶ。
type NoWrapBlock struct {
	Start, End int
	// left は、塊の左の端の列（行の先頭を 0 とする表示の列）である。重なる塊をつないだ塊（noWrapGroup）の中では、どれも同じ値にする。
	left int
}

// NewNoWrapBlock は、行の範囲 [start, end) の塊を作る。横の位置は左の端（0 列）である。
func NewNoWrapBlock(start, end int) *NoWrapBlock {
	return &NoWrapBlock{Start: start, End: end}
}

// InheritNoWrapLeft は、同じ拡張機能とバッファの組の一覧を置き換えるときに、新しい塊 blocks のそれぞれへ、前の塊 old のうち行の重なる
// 最初の塊の横の位置を引き継ぐ。拡張機能は編集のたびに一覧を送り直すので、引き継がないと、テーブルに 1 文字入れるたびに左の端へ戻る。
// 重なる前の塊が無ければ、左の端のままにする。
//
// req: FR-389
func InheritNoWrapLeft(old, blocks []*NoWrapBlock) {
	for _, b := range blocks {
		for _, o := range old {
			if o.Start < b.End && b.Start < o.End {
				b.left = o.left
				break
			}
		}
	}
}

// noWrapGroup は、重なる塊をつないだ 1 つの塊である。行の範囲は [start, end) で、blocks がつないだ塊である。
type noWrapGroup struct {
	start, end int
	blocks     []*NoWrapBlock
}

// left は、塊の横の位置を返す。
func (g *noWrapGroup) left() int { return g.blocks[0].left }

// setLeft は、塊の横の位置を left（負なら 0）にする。つないだ塊のどれにも書く。
func (g *noWrapGroup) setLeft(left int) {
	for _, b := range g.blocks {
		b.left = max(left, 0)
	}
}

// NoWraps は、1 つのバッファの折り返さない塊の全体（拡張機能ごとの塊の並び）である。LineLayout.NoWrap に入れて渡し、描画、望みの列、
// 見た目の行の数え方が同じ値を読む。nil は塊が無いことを表す。
//
// 中身は持ち主が SetLayers と Changed で変える。表示の位置を決め直すかの判定（topKey）は、変えるたびに進む世代の番号（Gen）で見分ける。
type NoWraps struct {
	layers [][]*NoWrapBlock
	// groups は、重なる塊をつないだ塊を、始まりの行の順に並べたものである。どの 2 つも行を共有しない。Changed で作り直す。
	groups []noWrapGroup
	gen    uint64
}

// SetLayers は、拡張機能ごとの塊の並びを layers にする。layers の中身は、この後も持ち主が行をずらしてよく、ずらしたら Changed を呼ぶ。
func (v *NoWraps) SetLayers(layers [][]*NoWrapBlock) {
	v.layers = append(v.layers[:0], layers...)
	v.Changed()
}

// Changed は、塊の行の範囲を変えたことを知らせ、重なる塊をつなぎ直して、世代の番号を進める。
// 空の塊（Start と End が同じ）は除く。つないだ塊の横の位置は、つないだうちの最初の塊（始まりの行が最も小さいもの）の位置にそろえる。
//
// req: FR-388
func (v *NoWraps) Changed() {
	v.gen++
	var all []*NoWrapBlock
	for _, l := range v.layers {
		for _, b := range l {
			if b.Start < b.End {
				all = append(all, b)
			}
		}
	}
	slices.SortStableFunc(all, func(a, b *NoWrapBlock) int { return cmp.Compare(a.Start, b.Start) })
	v.groups = v.groups[:0]
	for _, b := range all {
		if k := len(v.groups) - 1; k >= 0 && b.Start < v.groups[k].end {
			g := &v.groups[k]
			g.end = max(g.end, b.End)
			g.blocks = append(g.blocks, b)
			continue
		}
		v.groups = append(v.groups, noWrapGroup{start: b.Start, end: b.End, blocks: []*NoWrapBlock{b}})
	}
	for i := range v.groups {
		g := &v.groups[i]
		g.setLeft(g.left())
	}
}

// Empty は、塊が 1 つも無いかを返す。v が nil でもよい。
func (v *NoWraps) Empty() bool { return v == nil || len(v.groups) == 0 }

// Gen は、中身の世代の番号である。中身を変えるたびに進む。v が nil なら 0 を返す。
func (v *NoWraps) Gen() uint64 {
	if v == nil {
		return 0
	}
	return v.gen
}

// group は、行 n を含む塊を返す。無ければ nil を返す。v が nil でもよい。時間は塊の数の対数に比例する。
func (v *NoWraps) group(n int) *noWrapGroup {
	if v == nil {
		return nil
	}
	i := sort.Search(len(v.groups), func(i int) bool { return v.groups[i].end > n })
	if i < len(v.groups) && v.groups[i].start <= n {
		return &v.groups[i]
	}
	return nil
}

// followLeft は、折り返さない行の横の位置 left から、カーソルの文字（最初の列 start、カーソルを置く列 col、占める最後の列の次の列 end）を、
// 左右に siso 列の余白を残して幅 w の表示領域に見せる横の位置を返す。
// 'sidescroll' が 0 の既定に合わせ、余白を残した範囲から出たら、カーソルを幅の半分の位置に置く（Neovim の curs_columns）。
// 窓の全体の横のスクロール（Renderer.scroll）と、折り返さない塊の横の位置（FR-389）が、同じ規則で動く。
func followLeft(left, start, col, end, w, siso int) int {
	siso = max(siso, 0)
	if start-left-siso < 0 || end-left-(w-siso) > 0 {
		return max(col-w/2, 0)
	}
	return left
}

// block は、行を折り返すときに、行 n が折り返さない塊の行なら、その塊を返す。折り返さないときと、塊の外の行では nil を返す。
func (r *Renderer) block(n int) *noWrapGroup {
	if !r.wrap {
		return nil
	}
	return r.nowrap.group(n)
}

// followBlock は、カーソルが折り返さない塊の行にあれば、その塊の横の位置を、カーソルが左右の余白を残して見えるように動かす（FR-389）。
// ただし、空の行（行末のセルしか無い行。#565 の罫線を重ねる行）では動かさず、カーソルを本文の 0 列目に描く（cursorScreen）。
// 塊の外からその行を通って塊へ入るたびに、位置が左の端へ戻らないためである（PR #566 のレビューの推奨 1 へのオーケストレータの決め）。
//
// req: FR-389
func (r *Renderer) followBlock(cur cursorPlace) {
	g := r.block(cur.line)
	if g == nil || !cur.nowrap || cur.blank || cur.fold {
		return
	}
	if w := r.textWidth(); w > 0 {
		g.setLeft(followLeft(g.left(), cur.start, cur.col, cur.end, w, r.margins.Columns))
	}
}

// NoWrapBlock は、直前の描画で行を折り返していて、行 n が折り返さない塊（FR-388）の行なら、塊の最初の行 start、最後の行の次の行 end、
// 塊の横の位置 left を ok を true にして返す。マウスの横のホイール（internal/command の mouse.go。FR-389）が使う。
func (r *Renderer) NoWrapBlock(n int) (start, end, left int, ok bool) {
	g := r.block(n)
	if g == nil {
		return 0, 0, 0, false
	}
	return g.start, g.end, g.left(), true
}

// SetNoWrapLeft は、行 n を含む折り返さない塊の横の位置を left（負なら 0）にする。塊の行でなければ何もしない。
// 次の描画は、カーソルがその塊の行にあり、左右の余白を残して見えていれば、位置を動かさない。
//
// req: FR-389
func (r *Renderer) SetNoWrapLeft(n, left int) {
	if g := r.block(n); g != nil {
		g.setLeft(left)
	}
}

// NoWrapColumn と NoWrapByteAt は、直前の描画の行の並べ方で、行を折り返さないときの列（Columns の Column と ByteAt と同じ数え方。
// 塊の左の端でなく行の先頭から数える）を返す。マウスの横のホイールが、塊の行の長さとカーソルの文字の列を数えるのに使う。
func (r *Renderer) NoWrapColumn(n int, line string, byteOff int) int {
	_, col, _ := r.rule.plainCell(n, line, byteOff)
	return col
}

// NoWrapByteAt は、NoWrapColumn の逆で、行の先頭から数えた列 col を占める文字の位置を返す。
func (r *Renderer) NoWrapByteAt(n int, line string, col int) int {
	return r.rule.plainByteAt(n, line, max(col, 0))
}
