package ui

import (
	"strings"
	"unicode/utf8"
)

// 補完の候補の一覧（ポップアップの一覧。FR-197。基本設計 7.4）の描き方。
//
// 一覧の中身（項目、選んでいる項目、項目を並べ始めるコマンドラインの中の位置）は internal/editor が持ち、
// 描く位置と大きさはここで決める。コマンドラインの一覧は、Neovim 0.12.5 の wildoptions=pum（popupmenu.c の pum_display）と
// 同じく、コマンドラインの行の真上に、項目を並べ始める列から下へ詰めて描く（drawCompletion）。
// コマンドラインを画面の上のポップアップに出すとき（Frame.CommandLinePopup。FR-215）は、同じ中身を入力の枠のすぐ下に描く
// （cmdlinepopup.go の drawPaletteMenu。FR-217）。どちらも、項目の行は drawCompletionRows で描き、中身の作り方は変えない。

// CompletionMenu は、補完の候補の一覧である（Frame.Completion。FR-197）。
type CompletionMenu struct {
	// ID は、一覧を見分ける番号である。替わったら、一覧の中のスクロールの位置を先頭に戻す（Neovim の pum_clear）。
	ID uint64
	// Items は、項目に出す文字列である。1 項目を 1 行に出す。
	Items []string
	// Selected は、選んでいる項目の添字である。負なら選んでいない（打った語のまま）。その行を StylePopupSelected で描く。
	Selected int
	// Start は、Frame.CommandLine の中の、項目を並べ始める位置のバイト位置である。一覧の項目の文字は、コマンドラインの行の
	// この位置の文字と同じ列から始まり、その 1 列左に空白を 1 つ置く（Neovim と同じ）。
	Start int
	// Match は、打った語である。項目の先頭がこれと大文字と小文字を区別せずに同じなら、その部分を StylePopupMatch で重ねて描く
	// （Neovim 0.12.5 の PmenuMatch）。空なら重ねない。
	Match string
	// MaxHeight は、出す行の数の上限である（設定の completionMenu.height。Vim の 'pumheight'）。0 なら画面に収まるだけ出す。
	MaxHeight int
	// Kinds は、項目ごとの種類の文字列（Neovim の pum の kind の欄）である。nil か、どれも空なら欄を置かない。
	// 置くときは、項目の文字列の欄の右に 1 列を空けて並べる（書き足すテキストと入力の行の組の補完。FR-297）。
	// 欄に収まらなければ、種類の欄を省いて項目の文字列だけを出す。
	Kinds []string
	// LabelDetails は、項目ごとの、項目の文字列のすぐ後ろに空白なしで続ける補足（引数の形など。LSP の labelDetails.detail）である。
	// nil か空なら続けない。StylePopupDetail で描く（インサートモードの補完。FR-420、FR-423）。項目の文字列の欄の幅に含める。
	LabelDetails []string
	// Details は、項目ごとの補足の欄（import 先など。LSP の labelDetails.description）である。nil か、どれも空なら欄を置かない。
	// 置くときは、項目の文字列の欄の右に 1 列を空けて、種類の欄の前に並べ、StylePopupDetail で描く。
	// 幅が足りなければ、種類の欄、補足の欄の順に省く（基本設計 6.3 の 2/2 の「絞り込みとキーの応答」）。
	Details []string
}

// completionMinWidth は、一覧の項目の欄の最小の列数である（Vim と Neovim の 'pumwidth' の既定の 15）。
const completionMinWidth = 15

// completionTrunc は、欄に収まらない項目の右の端に描く記号である（Neovim 0.12.5 の 'fillchars' の trunc の既定）。
const completionTrunc = ">"

// pumState は、Renderer が描いた補完の一覧の、描画をまたいで保つ状態である。
type pumState struct {
	// id は、最後に描いた一覧の ID である。
	id uint64
	// first は、一番上の行に出す項目の添字である（Neovim の pum_first）。
	first int
	// selected、height、size は、first を最後に決めたときの選んでいる項目、行の数、項目の数である。同じなら決め直さない。
	selected, height, size int
	// valid は、前の描画で一覧を描いたかである。
	valid bool
}

// CompletionRows は、直前の Render が描いた補完の候補の一覧の行の数を返す。描いていなければ 0 を返す。
// <PageDown> と <PageUp> が送る候補の数（internal/editor）に使う（Neovim の pum_get_height）。
func (r *Renderer) CompletionRows() int {
	if !r.pum.valid {
		return 0
	}
	return r.pum.height
}

// completionPlace は、一覧の場所である。
type completionPlace struct {
	top, height int // 最初の行と行の数
	col, width  int // 項目の欄の最初の列と列数（左の空白と右のスクロールバーを除く）
	scrollbar   bool
	// kindAt は、種類の欄（CompletionMenu.Kinds）の最初の列の、col からの差である。0 なら種類の欄を置かない。
	kindAt int
	// detailAt は、補足の欄（CompletionMenu.Details）の最初の列の、col からの差である。0 なら補足の欄を置かない。
	detailAt int
}

// itemWidth は、項目 i の項目の文字列の欄の表示幅（項目の文字列と、すぐ後ろの補足 LabelDetails の和）を返す。
func (m *CompletionMenu) itemWidth(i, tabStop int) int {
	w := StringWidth(m.Items[i], tabStop)
	if i < len(m.LabelDetails) {
		w += StringWidth(m.LabelDetails[i], tabStop)
	}
	return w
}

// columnWidth は、欄の文字列 cols の表示幅の最大を返す。
func columnWidth(cols []string, tabStop int) int {
	w := 0
	for _, s := range cols {
		w = max(w, StringWidth(s, tabStop))
	}
	return w
}

// placeCompletion は、一覧の場所を決める。row は一覧の真下の行（コマンドラインの行）、col は項目を並べ始める列である。
// 出せないとき（項目が無い、1 行しか取れないのに 2 項目以上ある）は ok が false である。
// 縦と横の決め方は、Neovim 0.12.5 の pum_compute_vertical_placement と pum_compute_horizontal_placement の、
// コマンドラインで枠線の無いときと同じである。
//
// req: FR-197
func (r *Renderer) placeCompletion(m *CompletionMenu, row, col int) (completionPlace, bool) {
	return r.placeCompletionIn(m, row, col, 0, 0, r.Width)
}

// placeCompletionIn は、placeCompletion と同じ決め方で、一覧を minRow 行目から row 行目の手前までの行と、left 列から right 列の手前までの
// 列に収める。書き足すテキストと入力の行の組の補完（FR-297）が、一覧を部品の窓の中に収めるのに使う。
func (r *Renderer) placeCompletionIn(m *CompletionMenu, row, col, minRow, left, right int) (completionPlace, bool) {
	size := len(m.Items)
	var p completionPlace
	if size == 0 || row <= minRow || right <= left {
		return p, false
	}
	p.top, p.height = row-size, size
	if row-minRow < size {
		p.top, p.height = minRow, row-minRow
	}
	if m.MaxHeight > 0 && p.height > m.MaxHeight {
		p.top += p.height - m.MaxHeight
		p.height = m.MaxHeight
	}
	if p.height < 1 || (p.height == 1 && size > 1) {
		return p, false
	}
	return r.placeCompletionColumns(m, p, col, left, right)
}

// placeCompletionColumns は、縦の場所（p.top と p.height）を決めた一覧 m の、横の場所と欄を決める。col は項目を並べ始める列で、
// 一覧は left 列から right 列の手前までに収める。決め方は Neovim 0.12.5 の pum_compute_horizontal_placement と同じである。
// 幅が足りなければ、種類の欄、補足の欄の順に省く。
func (r *Renderer) placeCompletionColumns(m *CompletionMenu, p completionPlace, col, left, right int) (completionPlace, bool) {
	size := len(m.Items)
	p.scrollbar = p.height < size
	sb := 0
	if p.scrollbar {
		sb = 1
	}
	tabStop := tabStopOr(r.tabStop)
	base := 0
	for i := range m.Items {
		base = max(base, m.itemWidth(i, tabStop))
	}
	detailW := columnWidth(m.Details, tabStop)
	if detailW > 0 {
		// 項目の文字列の欄の後に 1 列を空けて補足の欄を置く（blink.cmp の既定の label と label_description の欄）。
		p.detailAt = base + 1
		base += 1 + detailW
	}
	kindW := columnWidth(m.Kinds, tabStop)
	if kindW > 0 {
		// 項目の文字列の欄（補足の欄があればその後）の後に 1 列を空けて種類の欄を置く（Neovim の pum の abbr と kind の欄）。
		p.kindAt = base + 1
		base += 1 + kindW
	}
	width := base
	if width < completionMinWidth {
		width = completionMinWidth
	} else {
		width++ // 項目の後ろに 1 列を空ける（set_pum_width_aligned_with_cursor の end_padding）
	}
	col = max(col, left)
	p.col, p.width = col, width
	avail := right - col - sb
	switch {
	case avail >= width:
	case avail > completionMinWidth:
		p.width = avail
	case avail+col-left > completionMinWidth:
		p.width = completionMinWidth + 1
		p.col = right - p.width - sb
	default:
		p.col, p.width = left, right-left-sb
	}
	if p.width <= 0 {
		return p, false
	}
	if p.kindAt > 0 && p.kindAt+kindW > p.width {
		// 種類の欄が入らなければ省き、項目の文字列だけを出す。
		p.kindAt = 0
	}
	if p.detailAt > 0 && p.kindAt == 0 && p.detailAt+detailW > p.width {
		// 種類の欄を省いても補足の欄が入らなければ、補足の欄も省く。
		p.detailAt = 0
	}
	return p, true
}

// itemLimit は、場所 p の項目の文字列の欄の列数（補足の欄か種類の欄の手前の空白まで）を返す。
func (p completionPlace) itemLimit() int {
	switch {
	case p.detailAt > 0:
		return p.detailAt - 1
	case p.kindAt > 0:
		return p.kindAt - 1
	}
	return p.width
}

// scrollCompletion は、選んでいる項目 sel が見えるように、一番上の行の項目 first を決め直して返す。
// Neovim 0.12.5 の pum_set_selected と同じ決め方（選んでいる項目の上と下に、行の数の半分と 3 の小さい方の行を残す）である。
func scrollCompletion(first, sel, height, size int) int {
	if sel >= 0 && sel < size {
		context := height / 2
		scrollOffset := sel - height
		switch {
		case first > sel-4:
			if first > sel-2 {
				first -= height - 2
				if first < 0 {
					first = 0
				} else if first > sel {
					first = sel
				}
			} else {
				first = sel
			}
		case first < scrollOffset+5:
			if first < scrollOffset+3 {
				first = max(first+height-2, scrollOffset+1)
			} else {
				first = scrollOffset + 1
			}
		}
		context = min(context, 3)
		if height > 2 {
			if first > sel-context {
				first = max(sel-context, 0)
			} else if first < sel+context-height+1 {
				first = sel + context - height + 1
			}
		}
		first = min(first, size-height)
	}
	return max(min(first, size-height), 0)
}

// drawCompletion は、一覧 m を、row 行目（コマンドラインの行）の真上に、項目を col 列から並べて描く。
// 選んでいる項目は StylePopupSelected、ほかは StylePopup で描き、打った語に当たる先頭を StylePopupMatch で重ねる。
// 項目が行の数より多ければ、右の端の列にスクロールバー（StylePopupScrollbar の溝と StylePopupThumb のつまみ）を描く。
// 欄に収まらない項目は、収まる所まで描いて右の端に completionTrunc を描く。
//
// req: FR-197
func (r *Renderer) drawCompletion(g *Grid, theme Theme, m *CompletionMenu, row, col int) {
	p, ok := r.placeCompletion(m, row, col)
	if !ok {
		r.pum.valid = false
		return
	}
	left := p.col
	if p.col > 0 {
		left = p.col - 1 // 項目の左の空白
	}
	right := p.col + p.width
	if p.scrollbar {
		right++
	}
	r.drawCompletionRows(g, theme, m, p, left, right, theme.attr(StylePopup))
	r.hits.cover(p.top, left, p.height, right-left)
}

// drawCompletionRows は、一覧 m の項目を、場所 p に描く（drawCompletion と drawPaletteMenu が使う）。
// 各行の left 列から right 列の手前までを、選んでいる項目なら StylePopupSelected、ほかは normal の空白で塗ってから、
// 項目の文字を p の欄に描く。項目が行の数より多ければ、欄の右の列（p.col + p.width）にスクロールバーを描く。
// 一覧の送り方（一番上の行の項目）は、描画をまたいで r.pum に保つ。
// マウスの出来事の位置を解くための一覧の場所（r.hits.cover）は残さない。呼び出し側が、枠線や左の空白を含めた一覧の全体の場所を残す
// （残さないと、一覧の上の押下が下の本文へ通り抜ける。mouse.go の covers）。
func (r *Renderer) drawCompletionRows(g *Grid, theme Theme, m *CompletionMenu, p completionPlace, left, right int, normal Attr) {
	size := len(m.Items)
	st := &r.pum
	if !st.valid || st.id != m.ID {
		*st = pumState{id: m.ID, selected: -2}
	}
	if st.selected != m.Selected || st.height != p.height || st.size != size {
		st.first = scrollCompletion(st.first, m.Selected, p.height, size)
		st.selected, st.height, st.size = m.Selected, p.height, size
	}
	st.valid = true
	first := max(min(st.first, size-p.height), 0)
	thumbPos, thumbHeight := 0, 1
	if p.scrollbar {
		thumbHeight = max(p.height*p.height/size, 1)
		rng := size - p.height
		thumbPos = (first*(p.height-thumbHeight) + rng/2) / rng
	}
	selected := theme.attr(StylePopupSelected)
	match := theme.attr(StylePopupMatch)
	for i := range p.height {
		idx := first + i
		y := p.top + i
		a := normal
		if idx == m.Selected {
			a = selected
		}
		clearSplit(g, y, left, right)
		for x := left; x < right; x++ {
			g.set(y, x, blank(a))
		}
		ip := p
		// 項目の文字列は補足の欄か種類の欄の手前の空白までに収め、補足と種類は欄の位置から描く。
		ip.width = p.itemLimit()
		if p.kindAt > 0 && idx < len(m.Kinds) {
			r.drawText(g, y, p.col+p.kindAt, p.col+p.width, m.Kinds[idx], a)
		}
		da := a
		if idx != m.Selected {
			// 補足は名前より目立たない色で描く。選んでいる項目は、選んだ色のまま描く（背景を選んだ色から変えない）。
			da = a.Over(theme.attr(StylePopupDetail))
		}
		if p.detailAt > 0 && idx < len(m.Details) {
			end := p.col + p.width
			if p.kindAt > 0 {
				end = p.col + p.kindAt - 1
			}
			r.drawText(g, y, p.col+p.detailAt, end, m.Details[idx], da)
		}
		ld := ""
		if idx < len(m.LabelDetails) {
			ld = m.LabelDetails[idx]
		}
		r.drawCompletionItem(g, y, ip, m.Items[idx], ld, m.Match, a, a.Over(match), da)
		if p.scrollbar {
			sa := theme.attr(StylePopupScrollbar)
			if i >= thumbPos && i < thumbPos+thumbHeight {
				sa = theme.attr(StylePopupThumb)
			}
			g.set(y, p.col+p.width, blank(sa))
		}
	}
}

// drawCompletionItem は、項目 text と、そのすぐ後ろの補足 detail（空なら無い）を row 行目の欄 p に描く。
// text の先頭が leader と大文字と小文字を区別せずに同じなら、その部分を ma で描く。補足は da で描く。
// 欄に収まらなければ、右の端の列を completionTrunc にする（右の端が全角文字の右半分なら、左半分を空白にする）。
func (r *Renderer) drawCompletionItem(g *Grid, row int, p completionPlace, text, detail, leader string, a, ma, da Attr) {
	tabStop := tabStopOr(r.tabStop)
	limit := p.col + p.width
	matched := 0
	if leader != "" && len(text) >= len(leader) && strings.EqualFold(text[:len(leader)], leader) && utf8.ValidString(text[:len(leader)]) {
		matched = len(leader)
	}
	trunc := StringWidth(text, tabStop)+StringWidth(detail, tabStop) > p.width
	end := r.drawText(g, row, p.col, limit, text[:matched], ma)
	if end == p.col+StringWidth(text[:matched], tabStop) {
		end = r.drawText(g, row, end, limit, text[matched:], a)
		if detail != "" && end == p.col+StringWidth(text, tabStop) {
			r.drawText(g, row, end, limit, detail, da)
		}
	}
	if trunc && p.width > 0 {
		x := limit - 1
		if p.width > 1 && g.At(row, x).Width == 0 {
			g.set(row, x-1, blank(a))
		}
		g.set(row, x, Cell{Text: completionTrunc, Width: 1, Attr: a})
	}
}
