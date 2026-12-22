package ui

// インサートモードの補完の一覧で選んでいる候補の説明の窓（Frame.InsertCompletionDoc。FR-427。基本設計 6.3 の 2/2 の「説明の表示」と
// 「窓の置き場所」）の描き方。
//
// 窓は、一覧と同じカーソルの行の側に、一覧の右に置く。右に docMinWidth 列が取れなければ左に置き、どちらにも取れなければ出さない。
// 縦は、一覧が下なら一覧の上端から下へ、一覧が上なら一覧の下端から上へ伸ばすので、カーソルの行に重ならない。
// 本文は、ホバー（internal/editor の showPopup）と同じく、Markdown ならコードの囲みの行を除いてコードの外のエスケープと文字参照を
// 解き（MarkdownText）、窓の幅で空白の位置で折り返す（WrapText）。折り返しは窓の幅が決まる描画のときに行い、同じ本文と幅の間は覚えた行を使い回す。

// 説明の窓の大きさ（仮。FR-427）。
const (
	// docMaxWidth は、説明の窓の列数の上限である（枠線と左右の余白を含む。ホバーの窓の popupMaxWidth と同じ）。
	docMaxWidth = popupMaxWidth
	// docMaxRows は、説明の窓の本文の行数の上限である（枠線を含まない。blink.cmp の completion.documentation.window.max_height の
	// 既定と同じ）。
	docMaxRows = 20
	// docMinWidth は、説明の窓を一覧の右か左に置くのに要る列数である（枠線と左右の余白を含む）。
	docMinWidth = 20
)

// CompletionDoc は、インサートモードの補完の一覧で選んでいる候補の説明である（Frame.InsertCompletionDoc。FR-427）。
type CompletionDoc struct {
	// ID は、本文を見分ける番号である。本文が替わるたびに替わる（折り返した行を覚え直す鍵）。
	ID uint64
	// Text は、説明の本文である。Markdown なら、描くときに MarkdownText で窓に出す本文にする。
	Text     string
	Markdown bool
	// Scroll は、窓の最初の行に出す、折り返した行の番号である。窓に収まる範囲に詰めて描く。
	Scroll int
}

// docState は、説明の窓の、描画をまたいで保つものである（Renderer.idoc）。
type docState struct {
	// id、width、tabStop は、lines を折り返したときの本文の ID、幅、タブ文字の幅である。valid が偽なら覚えていない。
	id             uint64
	width, tabStop int
	valid          bool
	lines          []string
	// view は、直前の描画で置いた窓である（CompletionDocView）。
	view docView
}

// docView は、直前の描画で置いた説明の窓の、本文の ID、窓の本文の行数、折り返した行の数、最初に出した行の番号である。
type docView struct {
	id                   uint64
	height, total, first int
	ok                   bool
}

// CompletionDocView は、直前の Render で説明の窓（Frame.InsertCompletionDoc）を置いたかと、置いた窓の本文の ID、本文の行数、
// 折り返した行の数を返す。internal/editor が、説明を送るキー（<C-f>、<C-b>）を、窓を出している間だけ扱うために使う。
func (r *Renderer) CompletionDocView() (id uint64, height, total int, ok bool) {
	v := r.idoc.view
	return v.id, v.height, v.total, v.ok
}

// docLines は、説明 d を幅 width で折り返した行を返す。同じ本文と幅とタブ文字の幅なら、前に折り返した行を返す。
func (r *Renderer) docLines(d *CompletionDoc, width int) []string {
	tabStop := tabStopOr(r.tabStop)
	c := &r.idoc
	if c.valid && c.id == d.ID && c.width == width && c.tabStop == tabStop {
		return c.lines
	}
	text := d.Text
	if d.Markdown {
		text = MarkdownText(text)
	}
	c.id, c.width, c.tabStop, c.valid = d.ID, width, tabStop, true
	c.lines = WrapText(text, width, tabStop)
	return c.lines
}

// menuSide は、置いた一覧 menu がカーソルの行（curRow）の下にあるか（below）と、一覧の側で、一覧の端から取れる行の数（space）を返す
// （基本設計 6.3 の 2/2 の「窓の置き場所」）。一覧が下なら一覧の上端から表示領域（rows 行）の下の端まで、上なら表示領域の上の端から
// 一覧の下端までの行の数で、どちらもカーソルの行を含まない。説明の窓と、一覧の側を数えるほかの窓が使う。
func menuSide(menu rect, curRow, rows int) (below bool, space int) {
	if menu.top > curRow {
		return true, rows - menu.top
	}
	return false, menu.top + menu.h
}

// drawInsertDoc は、説明 d の窓を、置いた一覧 menu（左の空白とスクロールバーを含む矩形）の横に描く（FR-427）。
// curRow はカーソルの行、rows はバッファの表示領域の行の数である。置き方はパッケージの上の節にある。
// 枠線の記号（SymbolPopupBorder）があれば枠線を描く（色は StylePopupBorder。ホバーと同じ）。窓の中は StylePopup である。
// 本文が窓の行に収まらなければ、右の余白の列にスクロールバー（StylePopupScrollbar と StylePopupThumb）を描く。
//
// req: FR-427
func (r *Renderer) drawInsertDoc(g *Grid, theme Theme, d *CompletionDoc, menu rect, curRow, rows int) {
	chars, bordered := r.border()
	b := 0
	if bordered {
		b = 1
	}
	right, left := r.Width-(menu.left+menu.w), menu.left
	avail, onRight := right, true
	switch {
	case right >= docMinWidth:
	case left >= docMinWidth:
		avail, onRight = left, false
	default:
		return
	}
	textW := min(avail, docMaxWidth) - 2*b - 2
	if textW < 1 {
		return
	}
	lines := r.docLines(d, textW)
	if len(lines) == 0 {
		return
	}
	below, space := menuSide(menu, curRow, rows)
	h := min(len(lines), docMaxRows, space-2*b)
	if h < 1 {
		return
	}
	tabStop := tabStopOr(r.tabStop)
	w := 1
	for _, l := range lines {
		w = max(w, StringWidth(l, tabStop))
	}
	w = min(w, textW)
	boxW := w + 2
	x0 := menu.left + menu.w + b
	if !onRight {
		x0 = menu.left - boxW - b
	}
	top := menu.top + b
	if !below {
		top = menu.top + menu.h - h - b
	}
	first := max(min(d.Scroll, len(lines)-h), 0)
	a := theme.attr(StylePopup)
	if bordered {
		r.drawBorder(g, theme, chars, top, x0, h, boxW)
	}
	thumbPos, thumbH := 0, 0
	if len(lines) > h {
		thumbH = max(h*h/len(lines), 1)
		thumbPos = first * (h - thumbH) / (len(lines) - h)
	}
	for i := range h {
		row := top + i
		clearSplit(g, row, x0, x0+boxW)
		for c := range boxW {
			g.set(row, x0+c, blank(a))
		}
		r.drawGlyphs(g, row, x0+1, 0, w, lines[first+i], a) // タブ文字の幅は、窓の本文の左の端から数える
		if thumbH > 0 {
			sa := theme.attr(StylePopupScrollbar)
			if i >= thumbPos && i < thumbPos+thumbH {
				sa = theme.attr(StylePopupThumb)
			}
			g.set(row, x0+boxW-1, blank(sa))
		}
	}
	r.hits.cover(top-b, x0-b, h+2*b, boxW+2*b)
	r.idoc.view = docView{id: d.ID, height: h, total: len(lines), first: first, ok: true}
}
