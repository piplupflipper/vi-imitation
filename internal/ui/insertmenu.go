package ui

// インサートモードの補完の候補の一覧（Frame.InsertCompletion。FR-420。基本設計 6.3 の 2/2 の「窓の置き場所」）の描き方。
//
// 一覧は、カーソルの行の下に、項目を並べ始める位置（CompletionMenu.Start。出す候補の置き換える範囲の始まりの最小）の文字の列から
// 並べる。下に入らなければ、カーソルの行の上と下の取れる行の多い方に置く（Neovim 0.12.5 の pum_compute_vertical_placement の、
// カーソルの行に置くときのもの）。横の決め方と項目の行の描き方は、コマンドラインの一覧（completion.go）と同じである。
// 選んでいない項目は StylePopup で描き、選んでいる項目の左の空白の列に印 consoleMenuMark を置く（色を出せない端末のため。
// 書き足すテキストと入力の行の組の一覧と同じ）。

// placeInsertMenu は、インサートモードの補完の一覧 m の場所を決める。curRow はカーソルの行、col は項目を並べ始める列、rows は
// バッファの表示領域の行の数である。どの場所もカーソルの行に重ねない。1 行しか取れないのに 2 項目以上あるときは出さない
// （placeCompletionIn と同じ）。
//
// req: FR-420
func (r *Renderer) placeInsertMenu(m *CompletionMenu, curRow, col, rows int) (completionPlace, bool) {
	size := len(m.Items)
	var p completionPlace
	if size == 0 || curRow < 0 || curRow >= rows || r.Width <= 0 {
		return p, false
	}
	want := size
	if m.MaxHeight > 0 {
		want = min(want, m.MaxHeight)
	}
	below, above := rows-curRow-1, curRow
	switch {
	case below >= want:
		p.top, p.height = curRow+1, want
	case above > below:
		p.height = min(want, above)
		p.top = curRow - p.height
	default:
		p.top, p.height = curRow+1, below
	}
	if p.height < 1 || (p.height == 1 && size > 1) {
		return p, false
	}
	return r.placeCompletionColumns(m, p, col, 0, r.Width)
}

// drawInsertMenu は、インサートモードの補完の一覧 m を、カーソルの画面の位置（curRow 行目、curCol 列目）に合わせて描く。
// 項目を並べ始める列は、カーソルの列から、カーソルの行の m.Start からカーソルまでの文字の表示幅を引いた列である。
// 置いた一覧の矩形（左の空白とスクロールバーを含む）を返す。置けなければ ok が false である。
//
// req: FR-420
func (r *Renderer) drawInsertMenu(g *Grid, theme Theme, m *CompletionMenu, text Text, f *Frame, curRow, curCol, rows int) (rect, bool) {
	col := curCol
	if text != nil && f.Cursor.Line >= 0 && f.Cursor.Line < text.LineCount() {
		line, at := text.Line(f.Cursor.Line), f.Cursor.Byte
		if start := m.Start; start >= 0 && start <= at && at <= len(line) {
			col -= StringWidth(line[start:at], tabStopOr(r.tabStop))
		}
	}
	p, ok := r.placeInsertMenu(m, curRow, max(col, 0), rows)
	if !ok {
		r.pum.valid = false
		return rect{}, false
	}
	l := p.col
	if p.col > 0 {
		l = p.col - 1 // 項目の左の空白
	}
	rt := p.col + p.width
	if p.scrollbar {
		rt++
	}
	r.drawCompletionRows(g, theme, m, p, l, rt, theme.attr(StylePopup))
	first := max(min(r.pum.first, len(m.Items)-p.height), 0)
	if i := m.Selected - first; m.Selected >= 0 && i >= 0 && i < p.height && l < p.col {
		g.set(p.top+i, l, Cell{Text: consoleMenuMark, Width: 1, Attr: theme.attr(StylePopupSelected)})
	}
	r.hits.cover(p.top, l, p.height, rt-l)
	return rect{top: p.top, left: l, h: p.height, w: rt - l}, true
}
