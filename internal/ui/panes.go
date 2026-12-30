package ui

import "strconv"

// signColumnWidth は、印の列の列数（仮）である。Vim の 'signcolumn' の列数（2）と同じである。
const signColumnWidth = 2

// signMark は、印の列に出す 1 つの印の色と優先順位である。
// 表記は、色の名前と同じ名前の記号（SymbolSign...。既定は defaultSymbols。設定の symbols で変えられる。FR-93）である。
type signMark struct {
	style string
	rank  int // 大きいほど優先する
}

// 印の表記と優先順位（基本設計 6.7）。
//
// 1 つの行に複数の印があれば、次の順に高いものを 1 つだけ出す。
//
//  1. executionPoint（デバッグ対象が止まった位置）
//  2. breakpoint
//  3. breakpointUnverified
//  4. 診断の印。error、warning、info、hint の順
//
// デバッガーの印を診断の印より上にするのは、デバッグ中に利用者が見る位置（止まった行と置いたブレークポイント）を、
// 編集中に出る診断で隠さないためである。止まった行のブレークポイントは "=>" に隠れるが、続行すると印が戻る。
// 既定の表記（=>、B、b、E、W、I、H）は ASCII にし、端末の文字幅（'ambiwidth'）で列がずれないようにする。
var (
	signMarks = map[SignKind]signMark{
		SignExecutionPoint:       {style: StyleSignExecutionPoint, rank: 7},
		SignBreakpoint:           {style: StyleSignBreakpoint, rank: 6},
		SignBreakpointUnverified: {style: StyleSignBreakpointUnverified, rank: 5},
	}
	diagnosticMarks = map[Severity]signMark{
		SeverityError:   {style: StyleSignDiagnosticError, rank: 4},
		SeverityWarning: {style: StyleSignDiagnosticWarning, rank: 3},
		SeverityInfo:    {style: StyleSignDiagnosticInfo, rank: 2},
		SeverityHint:    {style: StyleSignDiagnosticHint, rank: 1},
	}
)

// layout は、b に合わせて、印の列と行番号の列の幅と、行を折り返すかを決める。drawBody の最初に呼ぶ。
//
// 印の列は、Vim の 'signcolumn' の既定（auto）と同じく、印か診断が 1 つでもあれば出し、無ければ出さない。
// 行番号の列（b.LineNumbers）は、印の列の右に置き、幅は描くたびに b.Text の行数から決める（LineNumbers.width）。
func (r *Renderer) layout(b *body) {
	r.gutter = max(r.GutterWidth, 0)
	if len(b.Signs) > 0 || len(b.Diagnostics) > 0 {
		r.gutter = max(r.gutter, signColumnWidth)
	}
	lineCount := 1
	if b.Text != nil {
		lineCount = b.Text.LineCount()
	}
	r.numWidth = b.LineNumbers.width(lineCount)
	r.wrap = b.Wrap
}

// TextRows は、直前の Render でバッファの表示領域に使った行数を返す。
func (r *Renderer) TextRows() int { return r.textRows() }

// TextWidth は、直前の Render でバッファのテキストを描いた列数（本文の幅）を返す。まだ描いていなければ 0 である。
func (r *Renderer) TextWidth() int { return r.textWidth() }

// FloatRenderer は、直前の Render でポップアップ（Frame.Float）の窓の中を描いた子の Renderer を返す。窓が無ければ nil である。
// 窓の中のバッファのページ単位のスクロール（command.State.Viewport）を、窓の表示領域につなぐのに使う（internal/editor）。
func (r *Renderer) FloatRenderer() *Renderer { return r.float }

// ConsoleOutputRenderer は、直前の Render で書き足すテキストと入力の行の組（Float.Console）の出力を描いた子の Renderer を返す。
// 描いていなければ nil である。出力のバッファのページ単位のスクロールと、書き足しで古い行を捨てたときの見ている行のずらしを、
// 出力の表示領域につなぐのに使う（internal/editor。FR-274）。
func (r *Renderer) ConsoleOutputRenderer() *Renderer {
	if r.float == nil || !r.console {
		return nil
	}
	return r.floatList
}

// PreviewRenderer は、直前の Render でポップアップのプレビュー（Float.Preview）の中身を描いた子の Renderer を返す。描いていなければ nil である。
// プレビューにフォーカスを入れたときのページ単位のスクロールを、プレビューの表示領域につなぐのに使う（internal/editor）。
func (r *Renderer) PreviewRenderer() *Renderer { return r.floatPreview }

// signsByLine は、表示領域に描きうる行（d.lines の先頭から rows 行）ごとに、優先順位の最も高い印を返す。印の無い行はゼロ値である。
// 閉じた範囲では、残る行の印だけを出す（Neovim 0.12.5 と同じく、隠した行の印は出さない）。
// DAP のブレークポイントと止まった位置（基本設計 6.4）は、この印で見る。
//
// req: FR-31
func (d *drawer) signsByLine(rows int) []signMark {
	if d.r.gutter == 0 {
		return nil
	}
	out := make([]signMark, rows)
	put := func(line int, m signMark) {
		if i := d.slot(line); i >= 0 && i < rows && m.rank > out[i].rank {
			out[i] = m
		}
	}
	for _, s := range d.f.Signs {
		if m, ok := signMarks[s.Kind]; ok {
			put(s.Line, m)
		}
	}
	for _, dg := range d.f.Diagnostics {
		if m, ok := diagnosticMarks[dg.Severity]; ok {
			put(min(dg.Range.Start.Line, dg.Range.End.Line), m)
		}
	}
	return out
}

// drawSign は、表示領域の row 行目の印の列を描く。印の表記は記号の設定（Renderer.Symbols）で変えられる。
//
// req: FR-93
func (d *drawer) drawSign(row int, m signMark) {
	w := min(d.r.gutter, d.r.Width)
	for c := range w {
		d.g.set(row, c, blank(Attr{}))
	}
	if m.rank == 0 {
		return
	}
	// 1 列の印は、右の 1 列を印の色の空白で埋める。
	a := d.theme.attr(m.style)
	limit := min(signColumnWidth, w)
	for c := d.r.drawText(d.g, row, 0, limit, d.r.symbol(m.style), a); c < limit; c++ {
		d.g.set(row, c, blank(a))
	}
}

// drawGutter は、表示領域の row 行目（中身は vr）の、印の列と行番号の列を描く。signs は signsByLine の結果、gs は gutterByLine の結果である。
// 印と番号は行の最初の見た目の行にだけ出し、折り返した続きの見た目の行（vr.k が 0 でない）は空ける（Vim と同じ。FR-156）。
// 拡張機能の色（gs）は、続きの見た目の行にも付ける（Neovim 0.12.5 の number_hl_group と同じ。gutter.go）。
func (d *drawer) drawGutter(row int, vr viewRow, signs []signMark, gs []gutterAttr) {
	if signs != nil {
		var m signMark
		if vr.k == 0 {
			m = signs[d.slot(vr.line)]
		}
		d.drawSign(row, m)
	}
	if d.r.numWidth > 0 {
		d.drawNumber(row, vr, d.gutterAt(gs, vr.line))
	}
}

// drawNumber は、表示領域の row 行目（中身は vr）に、バッファの vr.line 行目（0 から数える）の行番号を描く（FR-135）。
// 列は印の列の右の r.numWidth 列で、番号を最後の 1 列の手前で右に寄せ、最後の 1 列は空ける。
// 列の全体（右寄せの前の空白と最後の 1 列を含む）に StyleLineNr を付ける（Vim の LineNr と同じ）。画面の右の端で切る。
// 折り返した続きの見た目の行（vr.k が 0 でない）は、番号を書かずに StyleLineNr の空白で埋める（nvim 0.12.5 と同じ。FR-156）。
// 拡張機能の色（g.number。gutter/set）があれば、StyleLineNr の上に重ねる（Neovim 0.12.5 の number_hl_group と同じ。gutter.go）。
// 閉じた範囲の残る行（vr.fold）では、空けた最後の 1 列に折りたたみの印を描く（drawFoldMark。FR-466）。
//
// req: FR-135, FR-156, FR-347
func (d *drawer) drawNumber(row int, vr viewRow, g gutterAttr) {
	x0, w := d.r.signWidth(), d.r.numWidth
	a := d.theme.attr(StyleLineNr)
	if g.hasNumber {
		a = a.Over(g.number)
	}
	s := ""
	if vr.k == 0 {
		s = strconv.Itoa(vr.line + 1)
	}
	pad := w - 1 - len(s)
	for i := range w {
		c := blank(a)
		if k := i - pad; k >= 0 && k < len(s) {
			c = Cell{Text: s[k : k+1], Width: 1, Attr: a}
		}
		if x := x0 + i; x < d.r.Width {
			d.g.set(row, x, c)
		}
	}
	if vr.fold {
		d.drawFoldMark(row, a)
	}
}

// rowSpan は、行を折り返した画面の 1 行の、元の行の中のバイトの範囲 [start, end) である（wrapLine、wrapWords）。
type rowSpan struct {
	start, end int
}

// wrapLine は、s を幅 width の行に折り返した、行ごとのバイトの範囲を返す（Vim の 'wrap'）。空の行は 1 行にする。
// 1 文字が幅より広ければ（幅 1 の欄の全角文字）、その文字だけで 1 行にする。
func wrapLine(s string, width, tabStop int) []rowSpan {
	rows := []rowSpan{{}}
	col, rowCol := 0, 0
	for off := 0; off < len(s); {
		gl := nextGlyph(s, off, col, tabStop)
		cur := &rows[len(rows)-1]
		if gl.col+gl.width-rowCol > width && off > cur.start {
			rows = append(rows, rowSpan{start: off, end: off})
			cur = &rows[len(rows)-1]
			rowCol = gl.col
		}
		col += gl.width
		off += gl.size
		cur.end = off
	}
	return rows
}
