package main

import (
	"strings"

	sitter "github.com/tree-sitter/go-tree-sitter"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// テーブルの罫線の文字（render-markdown.nvim の pipe_table.border の既定）。
const (
	tableTopLeft, tableTopMid, tableTopRight = "┌", "┬", "┐"
	tableMidLeft, tableMidMid, tableMidRight = "├", "┼", "┤"
	tableBotLeft, tableBotMid, tableBotRight = "└", "┴", "┘"
	tableVertical, tableHorizontal           = "│", "─"
	// tableAlign は、区切りの行のセルの寄せ方の印である（pipe_table.alignment_indicator の既定）。
	tableAlign = "━"
)

// 空行 1 つを挟んで並ぶ 2 つのテーブルの間に描く、まとめた二重線の罫線の文字である（#608）。
// up は前のテーブルの列の境目（上から縦線が来る位置）、down は後のテーブルの列の境目（下へ縦線が出る位置）、cross は両方が重なる位置である。
// 右端は、2 つの右端が同じなら right、前のテーブルが長ければ rightUp、後のテーブルが長ければ rightDown である。
const (
	mergedLeft, mergedHorizontal              = "╞", "═"
	mergedUp, mergedDown, mergedCross         = "╧", "╤", "╪"
	mergedRight, mergedRightUp, mergedRightDn = "╡", "╛", "╕"
)

// tableBottom は、テーブルの下の罫線を重ねた空行と、そのテーブルの形である。
type tableBottom struct {
	// row は、下の罫線を重ねた空行である。-1 なら無い。
	row int
	// virt は、下の罫線の仮想テキストの、renderer.out.virts の添字である。描く範囲の外で足さなかったなら -1 である。
	virt int
	// widths は列の幅、indent は字下げ（最初の | の前の表示幅）である。
	widths []int
	indent int
	// wide は、テーブルを折り返さない塊（FR-390）にしたかである。
	wide bool
}

// align は、テーブルの列の寄せ方である。
type align int

const (
	alignNone align = iota
	alignLeft
	alignRight
	alignCenter
)

// tableRow は、テーブルの 1 行である。
type tableRow struct {
	row int
	// pipes は、行の | のバイト位置（行の頭から）である。セル c は pipes[c]+1 から pipes[c+1] の前までである。
	pipes []int
	// widths は、セルの表示幅である。
	widths []int
	// head は見出しの行、delim は区切りの行であることを表す。
	head, delim bool
}

// table は、テーブルを描く（render-markdown.nvim の pipe_table.cell の既定の padded）。
//
//   - 各行の | に縦の罫線を重ね、区切りの行の - を横の罫線にし、寄せ方の : の位置に印を置く
//   - セルの幅を列ごとの最大にそろえる。足りない幅は、セルの寄せ方に合わせて、セルの前か後ろ（中央寄せなら両方）に inline の仮想テキストの空白を差し込む。
//     列の幅は、セルの表示幅（前後の空白を含む）の最大になる。セルの表示幅は、インラインの記号と URL を隠した後の幅に、
//     リンクのアイコンの幅を足したものである（cellMarks。FR-380）
//   - テーブルの前と後ろの行が空行なら、そこに上と下の罫線を重ねる（pipe_table.border_virtual の既定の false と同じ。空行でなければ描かない。
//     本体に本文に無い行を差し込む仕組みが無いので、nvim のように仮想の行には描かない）
//   - 空行 1 つを挟んで 2 つのテーブルが並ぶなら、間の空行に、前のテーブルの下と後のテーブルの上の罫線を 1 本にまとめた二重線の罫線（mergedBorder）を
//     markdown.table.head の色で描く（#608）。どちらかのテーブルが折り返さない塊になるときと、2 つの字下げが違うときは、まとめずに前のテーブルの下の罫線を描く
//
// 描いた幅が、バッファを出している窓の本文の列数（の最小）を超えるテーブルは、本体が行の塊を折り返さずに描ける（noWrapping）なら、
// 収まるテーブルと同じく描き、テーブルの行を 1 つの折り返さない塊（noWrap/set）として out.noWraps に足す（FR-390。#525 の裁定）。
// 塊は、上と下の罫線をこのテーブルが重ねた空行を含む。前のテーブルの下の罫線を描いた空行は、前のテーブルの側に残すので含めない。
// 本体は塊の行をそろえて横へずらすので、塊の横の位置を知らずに行の全体を描けばよい（基本設計 6.7 の「折り返さない塊」）。
// 窓の幅に収まるテーブルは塊にしない。窓の幅が変われば、窓の条件（view）が変わって描き直すので、塊の一覧も送り直す。
//
// 次のテーブルは描かず、素のまま見せる。
//
//   - 本体が行の塊を折り返さずに描けない（noWrapping が偽）ときに、描いた幅が窓の本文の列数（の最小）を超えるもの
//   - 行の頭か終わりに | の無い行や、セルの数が見出しの行と違う行のあるもの。ただし、表の後ろに空行を挟まずに続く、| で始まらない行は、
//     表に含めずに本文のまま見せ、その前までの行を描く（render-markdown.nvim と同じ）
//
// req: FR-363, FR-380, FR-390
func (r *renderer) table(n *sitter.Node) {
	if !r.cfg.table {
		return
	}
	rows, aligns, ok := r.tableRows(n)
	if !ok {
		return
	}
	cols := len(aligns)
	widths := make([]int, cols)
	for _, tr := range rows {
		for c, w := range tr.widths {
			widths[c] = max(widths[c], w)
		}
	}
	first := rows[0]
	indent := ui.StringWidth(string(r.d.line(first.row)[:first.pipes[0]]), ui.DefaultTabStop)
	total := indent + cols + 1
	for _, w := range widths {
		total += w
	}
	wide := r.v.minColumns > 0 && total > r.v.minColumns
	if wide && !r.noWrapping {
		return
	}
	head, body := r.cfg.colors[colorTableHead], r.cfg.colors[colorTableRow]
	for _, tr := range rows {
		a := body
		if tr.head || tr.delim {
			a = head
		}
		if tr.head && len(tr.pipes) > 1 {
			r.deco(sitter.Point{Row: uint(tr.row), Column: uint(tr.pipes[0] + 1)}, sitter.Point{Row: uint(tr.row), Column: uint(tr.pipes[len(tr.pipes)-1])}, colorTableHead)
		}
		// 同じ位置の inline と overlay は一覧の順に描かれ、先の overlay は inline の文字に重なる（ext.VirtualTextSetParams の doc）。
		// | の位置に差し込む空白の後ろの | に罫線を重ねるために、inline の空白を先に並べ、overlay を後に並べる。
		for c := range cols {
			start, end := tr.pipes[c]+1, tr.pipes[c+1]
			w, want := tr.widths[c], widths[c]
			if tr.delim {
				r.virtual(tr.row, end, ext.VirtualTextInline, cut(delimiterCell(want, aligns[c]), w, want), a)
				continue
			}
			pad := want - w
			left := 0
			switch aligns[c] {
			case alignRight:
				left = pad
			case alignCenter:
				left = pad / 2
			case alignNone, alignLeft:
			}
			r.virtual(tr.row, start, ext.VirtualTextInline, strings.Repeat(" ", left), paint{})
			r.virtual(tr.row, end, ext.VirtualTextInline, strings.Repeat(" ", pad-left), paint{})
		}
		for i, p := range tr.pipes {
			ch := tableVertical
			if tr.delim {
				ch = pick(i, len(tr.pipes), tableMidLeft, tableMidMid, tableMidRight)
			}
			r.overlay(tr.row, p, ch, a)
			if tr.delim && i+1 < len(tr.pipes) {
				r.overlay(tr.row, p+1, cut(delimiterCell(widths[i], aligns[i]), 0, tr.widths[i]), a)
			}
		}
	}
	prefix := strings.Repeat(" ", indent)
	// 空行 1 つを挟んで 2 つのテーブルが並ぶと、その空行が前のテーブルの下と後のテーブルの上の罫線の両方の場所になる。
	// 本体に行を差し込む仕組みが無いので、2 本を 1 本にまとめた二重線の罫線（mergedBorder）に置き換える（#608）。
	// 文書の順に訪ねるので、前のテーブルが先に下の罫線を描き、renderer.bottom に形を残している。
	// 2 つのテーブルのどちらかが折り返さない塊になるときと、字下げが違うときは、境目の位置が合わないのでまとめず、前のテーブルの下の罫線を残す。
	// [startLine, endLine) は、折り返さない塊にする行（罫線を重ねた空行を含む）である。
	startLine, endLine := first.row, rows[len(rows)-1].row+1
	if above := first.row - 1; above >= 0 && r.blank(above) {
		switch prev := r.bottom; {
		case prev.row != above:
			r.overlay(above, 0, prefix+border(widths, tableTopLeft, tableTopMid, tableTopRight), head)
			startLine = above
		case !prev.wide && !wide && prev.indent == indent && prev.virt >= 0:
			// 同じ位置の overlay を 2 つ並べたときに描かれる順は、ext.VirtualTextSetParams の doc に定めが無いので、前の罫線を一覧から差し替える。
			r.out.virts[prev.virt].Chunks = []ext.VirtualTextChunk{head.chunk(prefix + mergedBorder(prev.widths, widths))}
		}
	}
	r.bottom = tableBottom{row: -1, virt: -1}
	if below := rows[len(rows)-1].row + 1; below < r.d.lineCount() && r.blank(below) {
		r.bottom = tableBottom{row: below, virt: -1, widths: widths, indent: indent, wide: wide}
		n := len(r.out.virts)
		r.overlay(below, 0, prefix+border(widths, tableBotLeft, tableBotMid, tableBotRight), body)
		if len(r.out.virts) > n {
			r.bottom.virt = n
		}
		endLine = below + 1
	}
	if wide {
		r.out.noWraps = append(r.out.noWraps, ext.NoWrapRegion{StartLine: startLine, EndLine: endLine})
	}
}

// tableRows は、テーブルのノード n の行を読み、行と列ごとの寄せ方を返す。描けない形（table の doc）なら ok が false である。
func (r *renderer) tableRows(n *sitter.Node) (rows []tableRow, aligns []align, ok bool) {
	for i := range n.ChildCount() {
		c := n.Child(i)
		tr := tableRow{row: int(c.StartPosition().Row)}
		switch c.Kind() {
		case "pipe_table_header":
			tr.head = true
		case "pipe_table_delimiter_row":
			tr.delim = true
		case "pipe_table_row":
		default:
			continue
		}
		k := c.ChildCount()
		// 表の後ろに空行を挟まずに続く本文の行は、文法では表の行（| の無い pipe_table_row）になる。
		// render-markdown.nvim と同じく、その行から後ろを表に含めず、本文のまま見せる。
		if !tr.head && !tr.delim && k > 0 && c.Child(0).Kind() != "|" {
			break
		}
		if c.EndPosition().Row != c.StartPosition().Row || k < 2 {
			return nil, nil, false
		}
		if c.Child(0).Kind() != "|" || c.Child(k-1).Kind() != "|" {
			return nil, nil, false
		}
		line := r.d.line(tr.row)
		for j := range k {
			if g := c.Child(j); g.Kind() == "|" {
				tr.pipes = append(tr.pipes, int(g.StartPosition().Column))
			}
		}
		for j := 0; j+1 < len(tr.pipes); j++ {
			cell := line[tr.pipes[j]+1 : tr.pipes[j+1]]
			tr.widths = append(tr.widths, ui.StringWidth(string(cell), ui.DefaultTabStop))
			if tr.delim {
				aligns = append(aligns, alignOf(strings.TrimSpace(string(cell))))
			}
		}
		if !tr.delim {
			r.cellMarks(c, &tr)
		}
		rows = append(rows, tr)
	}
	if len(rows) < 2 || !rows[0].head || !rows[1].delim || len(aligns) == 0 {
		return nil, nil, false
	}
	for _, tr := range rows {
		if len(tr.widths) != len(aligns) {
			return nil, nil, false
		}
	}
	return rows, aligns, true
}

// cellMarks は、テーブルの行のノード c のセル（pipe_table_cell）の中で隠す範囲とリンクのアイコン（renderer.inlineMarks）の幅を、
// tr のセルの表示幅から引き、足す。列の幅と、窓に収まるかの判定を、隠した後の見た目で数えるためである（FR-380）。
// 隠す範囲とアイコンそのものは、後でセルのノードを訪ねたとき（renderer.inline）に置く。インラインの解析の結果は覚えてあるので、2 回は解析しない。
//
// req: FR-380
func (r *renderer) cellMarks(c *sitter.Node, tr *tableRow) {
	if !r.concealing {
		return
	}
	line := r.d.line(tr.row)
	lineStart := r.d.lineStarts[tr.row]
	// cellOf は、行の頭からのバイト位置 col のセルの番号を返す。セルの外なら -1 である。
	cellOf := func(col int) int {
		for j := 0; j+1 < len(tr.pipes); j++ {
			if col > tr.pipes[j] && col < tr.pipes[j+1] {
				return j
			}
		}
		return -1
	}
	for i := range c.NamedChildCount() {
		cell := c.NamedChild(i)
		if cell.Kind() != "pipe_table_cell" {
			continue
		}
		text, segs := inlineText(cell, r.d.src, 0, len(r.d.src), r.textBuf[:0], r.segBuf[:0])
		r.textBuf, r.segBuf = text, segs
		if len(segs) == 0 {
			continue
		}
		r.marks, r.icons = r.inlineMarks(text, r.inl.spans(text), r.marks[:0], r.icons[:0])
		for _, m := range mergeRanges(r.marks) {
			a, ok := docOffset(segs, m.start)
			if !ok {
				continue
			}
			col := a - lineStart
			end := min(col+(m.end-m.start), len(line))
			if j := cellOf(col); j >= 0 && col < end {
				tr.widths[j] -= ui.StringWidth(string(line[col:end]), ui.DefaultTabStop)
			}
		}
		for _, ic := range r.icons {
			if a, ok := docOffset(segs, ic.at); ok {
				if j := cellOf(a - lineStart); j >= 0 {
					tr.widths[j] += ui.StringWidth(ic.text, ui.DefaultTabStop)
				}
			}
		}
	}
}

// alignOf は、区切りの行のセルの文字列（前後の空白を除いたもの）から寄せ方を返す。
func alignOf(cell string) align {
	left, right := strings.HasPrefix(cell, ":"), strings.HasSuffix(cell, ":") && len(cell) > 1
	switch {
	case left && right:
		return alignCenter
	case left:
		return alignLeft
	case right:
		return alignRight
	}
	return alignNone
}

// delimiterCell は、区切りの行の幅 width のセルの罫線を返す。寄せ方の側の端に印を置く。
func delimiterCell(width int, a align) string {
	cells := make([]string, width)
	for i := range cells {
		cells[i] = tableHorizontal
	}
	if width > 0 && (a == alignLeft || a == alignCenter) {
		cells[0] = tableAlign
	}
	if width > 0 && (a == alignRight || a == alignCenter) {
		cells[width-1] = tableAlign
	}
	return strings.Join(cells, "")
}

// cut は、表示幅 1 の文字だけから成る s の、from 文字目から to 文字目の前までを返す。
func cut(s string, from, to int) string {
	rs := []rune(s)
	from, to = min(max(from, 0), len(rs)), min(max(to, 0), len(rs))
	if from >= to {
		return ""
	}
	return string(rs[from:to])
}

// border は、列の幅 widths の上か下の罫線を返す。
func border(widths []int, left, mid, right string) string {
	var b strings.Builder
	b.WriteString(left)
	for i, w := range widths {
		if i > 0 {
			b.WriteString(mid)
		}
		b.WriteString(strings.Repeat(tableHorizontal, w))
	}
	b.WriteString(right)
	return b.String()
}

// mergedBorder は、列の幅 upper のテーブルの下の罫線と、その下に空行 1 つを挟んで並ぶ列の幅 lower のテーブルの上の罫線を、
// 1 本にまとめた二重線の罫線を返す（#608）。2 つのテーブルの字下げは同じとする。
// 横線は ═、前のテーブルの列の境目は ╧、後のテーブルの列の境目は ╤、両方が重なる位置は ╪、左端は ╞ である。
// 右端は、2 つの右端が同じ位置なら ╡、前のテーブルが長ければ ╛、後のテーブルが長ければ ╕ で、短いほうの右端の位置は、ほかの列の境目と同じに描く。
// 列の幅が同じ 2 つのテーブルでも、区切りの行（├───┼───┤）と見分けられるように二重線にする。
//
// req: FR-363
func mergedBorder(upper, lower []int) string {
	// edges は、列の境目（左端と右端を含む）の、罫線の頭からの列である。
	edges := func(widths []int) map[int]bool {
		out := map[int]bool{0: true}
		col := 0
		for _, w := range widths {
			col += w + 1
			out[col] = true
		}
		return out
	}
	up, down := edges(upper), edges(lower)
	upEnd, downEnd := len(upper), len(lower)
	for _, w := range upper {
		upEnd += w
	}
	for _, w := range lower {
		downEnd += w
	}
	var b strings.Builder
	for col := 0; col <= max(upEnd, downEnd); col++ {
		switch {
		case col == 0:
			b.WriteString(mergedLeft)
		case upEnd == downEnd && col == upEnd:
			b.WriteString(mergedRight)
		case col == upEnd && col > downEnd:
			b.WriteString(mergedRightUp)
		case col == downEnd && col > upEnd:
			b.WriteString(mergedRightDn)
		case up[col] && down[col]:
			b.WriteString(mergedCross)
		case up[col]:
			b.WriteString(mergedUp)
		case down[col]:
			b.WriteString(mergedDown)
		default:
			b.WriteString(mergedHorizontal)
		}
	}
	return b.String()
}

// pick は、n 個の並びの i 番目に、最初なら first、最後なら last、間なら mid を返す。
func pick(i, n int, first, mid, last string) string {
	switch i {
	case 0:
		return first
	case n - 1:
		return last
	}
	return mid
}

// blank は、row 行目が空行（空白だけの行を含む）かを返す。
func (r *renderer) blank(row int) bool {
	return strings.TrimSpace(string(r.d.line(row))) == ""
}
