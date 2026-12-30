package ui

// インサートモードの補完の候補の一覧（Frame.InsertCompletion。FR-420。基本設計 6.3 の 2/2 の「窓の置き場所」）の描き方。
//
// 一覧は、カーソルの行の下に、項目を並べ始める位置（CompletionMenu.Start。出す候補の置き換える範囲の始まりの最小）の文字を描いた
// 画面の列から並べる。下に入らなければ、カーソルの行の上と下の取れる行の多い方に置く（Neovim 0.12.5 の pum_compute_vertical_placement の、
// カーソルの行に置くときのもの）。カーソルの行を折り返しているときは、その行の見た目の行の全部を避ける（シグネチャの窓と同じ。
// cursorLineRows）。横の決め方と項目の行の描き方は、コマンドラインの一覧（completion.go）と同じである。
// 選んでいない項目は StylePopup で描き、選んでいる項目の左の空白の列に印 consoleMenuMark を置く（色を出せない端末のため。
// 書き足すテキストと入力の行の組の一覧と同じ）。

// placeInsertMenu は、インサートモードの補完の一覧 m の場所を決める。lineTop と lineBot はカーソルの行の最初と最後の見た目の行
// （折り返さなければどちらもカーソルの行。cursorLineRows）、col は項目を並べ始める列、rows はバッファの表示領域の行の数である。
// どの場所もカーソルの行の見た目の行に重ねない。1 行しか取れないのに 2 項目以上あるときは出さない（placeCompletionIn と同じ）。
//
// req: FR-420
func (r *Renderer) placeInsertMenu(m *CompletionMenu, lineTop, lineBot, col, rows int) (completionPlace, bool) {
	size := len(m.Items)
	var p completionPlace
	if size == 0 || lineTop < 0 || lineBot >= rows || lineTop > lineBot || r.Width <= 0 {
		return p, false
	}
	want := size
	if m.MaxHeight > 0 {
		want = min(want, m.MaxHeight)
	}
	below, above := rows-lineBot-1, lineTop
	switch {
	case below >= want:
		p.top, p.height = lineBot+1, want
	case above > below:
		p.height = min(want, above)
		p.top = lineTop - p.height
	default:
		p.top, p.height = lineBot+1, below
	}
	if p.height < 1 || (p.height == 1 && size > 1) {
		return p, false
	}
	return r.placeCompletionColumns(m, p, col, 0, r.Width)
}

// drawInsertMenu は、インサートモードの補完の一覧 m を、カーソルの画面の位置（curRow 行目、curCol 列目）に合わせて描く。
// 項目を並べ始める列は、カーソルの行の m.Start の文字を描いた画面の列（startColumn）で、m.Start がカーソルの位置ならカーソルの列である。
// 置いた一覧の矩形（左の空白とスクロールバーを含む）を返す。置けなければ ok が false である。
//
// req: FR-420
func (r *Renderer) drawInsertMenu(g *Grid, theme Theme, m *CompletionMenu, text Text, c *Content, curRow, curCol, rows int) (rect, bool) {
	col := curCol
	if text != nil && c.Cursor.Line >= 0 && c.Cursor.Line < text.LineCount() {
		line, at := text.Line(c.Cursor.Line), c.Cursor.Byte
		if start := m.Start; start >= 0 && start < at && at <= len(line) {
			col = r.startColumn(c.Cursor.Line, line, start)
		}
	}
	lineTop, lineBot := r.cursorLineRows(curRow, rows)
	p, ok := r.placeInsertMenu(m, lineTop, lineBot, max(col, 0), rows)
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

// startColumn は、カーソルの行（line 行目、テキスト s）のバイトの位置 b の文字を描いた画面の列を返す（補完の一覧の左の端。
// 基本設計 6.3 の 2/2 の「窓の置き場所」）。カーソルの位置と同じ数え方（placeColumnAt、wrapper.cursorRows）で、行の文字と一緒に並べた
// inline の仮想テキスト（インレイヒント）、隠した範囲（FR-367）、全角文字、タブ文字、横のスクロールの位置を数える。
// b の文字の前に inline の仮想テキストがあれば、仮想テキストの後の文字の列にする（置き換える文字の列。インサートモードのカーソルと違う）。
// 行を折り返すときは、b の文字の見た目の行の中の列で、b の文字がカーソルと別の見た目の行にあってもその列にする（行は数えない）。
// 描画のたびに、一覧を出していて b がカーソルより前のときだけ、カーソルの行を 1 回たどる。
//
// req: FR-420
func (r *Renderer) startColumn(line int, s string, b int) int {
	if r.wrap && r.block(line) == nil {
		// 文字の上に置く（ノーマルモードの置き方）。タブ文字は最後のセルになるので、タブ文字だけはインサートモードの置き方で最初のセルにする。
		tabLast := b >= len(s) || s[b] != '\t'
		_, c, _ := r.wrapper().cursorRows(line, s, b, tabLast)
		return r.textLeft() + c.x
	}
	p := r.placeColumnAt(line, s, b, false)
	if g := r.block(line); g != nil {
		return r.textLeft() + p.start - g.left()
	}
	return r.textLeft() + p.start - r.left
}

// cursorLineRows は、表示領域（rows 行）の curRow 行目にあるカーソルの、バッファの行の最初と最後の見た目の行を返す。
// 行を折り返していなければ、どちらも curRow である。カーソルの行を重ねない窓（一覧とシグネチャの窓）が、行の全体を避けるのに使う
// （基本設計 6.3 の 2/2 の「窓の置き場所」）。
func (r *Renderer) cursorLineRows(curRow, rows int) (top, bot int) {
	top, bot = curRow, curRow
	if curRow < 0 || curRow >= len(r.view) {
		return top, bot
	}
	top = max(curRow-r.view[curRow].k, 0)
	for bot+1 < rows && bot+1 < len(r.view) && r.view[bot+1].line == r.view[curRow].line && r.view[bot+1].k > 0 {
		bot++
	}
	return top, bot
}
