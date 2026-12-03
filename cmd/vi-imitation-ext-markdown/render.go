package main

import (
	"bytes"
	"strings"

	sitter "github.com/tree-sitter/go-tree-sitter"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// view は、1 つのバッファを描くときの、窓の側の条件である。ループが窓の変化の知らせ（window/change）から作る（extension.go の viewOf）。
type view struct {
	// insert は、バッファを出している窓のどれかがインサートモードであることを表す。描かない（FR-361）。
	insert bool
	// diff は、バッファを出している窓のどれかが見比べの片側であることを表す。コードブロックの背景を塗らない
	// （render-markdown.nvim が見比べの窓でコードブロックの背景を消すのと同じ。見比べの色を隠さないため）。
	diff bool
	// minColumns は、バッファを出している窓の本文の列数の最小である。0 なら分からない。テーブルが収まるかの判定に使う（FR-363）。
	minColumns int
	// fill は、行末から窓の右の端までを塗るときの、行の頭から数えた列数である。窓の本文の列数に横のスクロールの位置を足したものの最大で、
	// 分からなければ defaultFill である。
	fill int
	// from と to は、描く行の範囲 [from, to) である（rangeOf）。
	from, to int
}

// defaultFill は、窓の大きさが分からないときの view.fill である。
const defaultFill = 200

// output は、1 回の描画の結果である。
type output struct {
	decs  []ext.Decoration
	virts []ext.VirtualText
}

// renderer は、ブロックの構文木から、装飾の範囲（decoration/set）と仮想テキスト（virtualText/set）を作る。
// 解析の goroutine からだけ使う。
type renderer struct {
	cfg *config
	inl *inlineParser

	// 以下は 1 回の描画（render）の間だけ使う。
	d        *document
	v        view
	fromByte int
	toByte   int
	out      *output
	// textBuf と segBuf は、インラインのテキストを作る作業領域である。
	textBuf []byte
	segBuf  []segment
	// tab は、描く文書のバッファのタブ文字の幅（本体の tab.width）である。0 なら ui.DefaultTabStop を使う。
	tab int
	// borders は、テーブルの上と下の罫線を重ねた行である。空行 1 つを挟んで並ぶテーブルで、前のテーブルの下の罫線を、後のテーブルの上の罫線で覆わない。
	borders map[int]bool
}

// tabStop は、描く文書のタブ文字の幅を返す。
func (r *renderer) tabStop() int {
	if r.tab > 0 {
		return r.tab
	}
	return ui.DefaultTabStop
}

// render は、文書 d を、窓の条件 v で描いた結果を返す。d は解析し直した（parse の後の）ものである。
// 描くのは v.from から v.to の前の行に掛かる要素だけである（rangeOf の doc）。
//
// req: FR-359, FR-360
func (r *renderer) render(d *document, v view) output {
	var out output
	r.d, r.v, r.out = d, v, &out
	r.fromByte = d.lineStarts[min(max(v.from, 0), d.lineCount()-1)]
	r.toByte = len(d.src)
	if v.to < d.lineCount() {
		r.toByte = d.lineStarts[max(v.to, 0)]
	}
	r.inl.begin()
	r.borders = map[int]bool{}
	r.visit(d.tree.RootNode(), 0)
	r.d, r.out = nil, nil
	if out.decs == nil {
		out.decs = []ext.Decoration{}
	}
	if out.virts == nil {
		out.virts = []ext.VirtualText{}
	}
	return out
}

// inRange は、行 row が描く範囲にあるかを返す。
func (r *renderer) inRange(row int) bool { return row >= r.v.from && row < r.v.to }

// visit は、ノード n を描き、子を順に訪ねる。lists は n を囲む箇条書き（list）の数である。
// 描く範囲に掛からないノードは、子も訪ねない。
func (r *renderer) visit(n *sitter.Node, lists int) {
	start, end := int(n.StartByte()), int(n.EndByte())
	if end < r.fromByte || start > r.toByte || (start == r.toByte && end > start) {
		return
	}
	switch n.Kind() {
	case "atx_heading":
		r.heading(n)
	case "list":
		lists++
	case "list_item":
		r.listItem(n, lists)
	case "fenced_code_block":
		r.fencedCode(n)
	case "indented_code_block":
		r.indentedCode(n)
	case "block_quote":
		if r.cfg.quote {
			r.deco(n.StartPosition(), n.EndPosition(), colorQuote)
		}
	case "block_quote_marker", "block_continuation":
		r.quoteMarkers(n)
	case "thematic_break":
		r.dash(n)
	case "minus_metadata":
		r.frontMatter(n)
	case "pipe_table":
		r.table(n)
	case "inline", "pipe_table_cell":
		r.inline(n)
	}
	// 名前の無い子（インラインの記号、テーブルの | など）は描く対象でないので訪ねない。
	for i := range n.NamedChildCount() {
		r.visit(n.NamedChild(i), lists)
	}
}

// deco は、[start, end) に色の名前 c の色を付ける範囲を足す。色が無ければ足さない。
func (r *renderer) deco(start, end sitter.Point, c colorName) {
	a := r.cfg.colors[c]
	if a == nil || (start.Row == end.Row && start.Column >= end.Column) {
		return
	}
	r.out.decs = append(r.out.decs, ext.Decoration{
		Range: ext.Range{Start: fromPoint(start), End: fromPoint(end)},
		Attr:  a,
	})
}

// overlay は、row 行目の col バイト目の文字から text を重ねる仮想テキストを足す。描く範囲の外の行には足さない。
func (r *renderer) overlay(row, col int, text string, a *ext.TextAttr) {
	r.virtual(row, col, ext.VirtualTextOverlay, text, a)
}

// virtual は、row 行目の col バイト目に、置き方 placement の仮想テキスト text を足す。描く範囲の外の行には足さない。
func (r *renderer) virtual(row, col int, placement ext.VirtualTextPlacement, text string, a *ext.TextAttr) {
	if !r.inRange(row) || text == "" {
		return
	}
	r.out.virts = append(r.out.virts, ext.VirtualText{
		Position:  ext.Position{Line: row, Byte: col},
		Placement: placement,
		Chunks:    []ext.VirtualTextChunk{{Text: text, Attr: a}},
	})
}

// fillLine は、row 行目の行末から窓の右の端までを、色 a の空白で塗る（render-markdown.nvim の見出しとコードブロックの背景の width が
// full であるのと同じ）。本体の範囲の色（decoration/set）は行末より右を塗らないので、行末に重ねる空白の仮想テキストで塗る。
//
// 空白の数は、窓の右の端（v.fill）から行の表示幅を引いたものである。行の表示幅は、タブ文字を 1 列と数えて小さめに見積もる。
// 多すぎた分は、本体が窓の右の端で切る（overlay の仮想テキストは見た目の行の右の端で切られる）。
// 行が窓の幅より長い（折り返している）ときは、窓の幅の分だけ置く。
func (r *renderer) fillLine(row int, a *ext.TextAttr) {
	if a == nil || a.Bg == "" || !r.inRange(row) {
		return
	}
	n := r.v.fill - ui.StringWidth(string(r.d.line(row)), 1)
	if n <= 0 {
		n = r.v.fill
	}
	r.overlay(row, r.d.lineLen(row), strings.Repeat(" ", n), &ext.TextAttr{Bg: a.Bg})
}

// heading は、ATX の見出しを描く。行の色（文字と背景）を付け、記号の # と後ろの空白に、レベルのアイコンを右に寄せて重ね、行末から右を背景の色で塗る
// （render-markdown.nvim の heading.position の既定の overlay と width の既定の full）。
// アイコンが # と後ろの空白の幅より広ければ、アイコンは描かない（本文を覆わないため）。
//
// req: FR-359
func (r *renderer) heading(n *sitter.Node) {
	if !r.cfg.heading || n.ChildCount() == 0 {
		return
	}
	marker := n.Child(0)
	level := headingLevel(marker.Kind())
	if level == 0 {
		return
	}
	c := colorHeading1 + colorName(level-1)
	a := r.cfg.colors[c]
	row := int(marker.StartPosition().Row)
	col := int(marker.StartPosition().Column)
	r.deco(marker.StartPosition(), sitter.Point{Row: uint(row), Column: uint(r.d.lineLen(row))}, c)
	icon := r.cfg.headingIcons[(level-1)%len(r.cfg.headingIcons)]
	// 覆う幅は、# と、本文の前の空白（タブ文字なら、本体のタブ幅で数えた列）である。本文が無ければ # と空白 1 つの幅にする。
	width := int(marker.EndByte()-marker.StartByte()) + 1
	if n.ChildCount() > 1 {
		if content := n.Child(1); content.Kind() == "inline" && content.StartPosition().Row == uint(row) {
			line := string(r.d.line(row))
			end := int(content.StartPosition().Column)
			width = ui.StringWidth(line[:end], r.tabStop()) - ui.StringWidth(line[:col], r.tabStop())
		}
	}
	if w := ui.StringWidth(icon, ui.DefaultTabStop); w <= width {
		r.overlay(row, col, strings.Repeat(" ", width-w)+icon, a)
	}
	r.fillLine(row, a)
}

// headingLevel は、見出しの記号のノードの種類（atx_h1_marker など）からレベルを返す。見出しの記号でなければ 0 である。
func headingLevel(kind string) int {
	if len(kind) == len("atx_h1_marker") && strings.HasPrefix(kind, "atx_h") && strings.HasSuffix(kind, "_marker") {
		if l := int(kind[5] - '0'); l >= 1 && l <= 6 {
			return l
		}
	}
	return 0
}

// listItem は、箇条書きの記号とチェックボックスを描く。lists は、項目を囲む箇条書きの数（1 から）である。
//
//   - チェックボックスのある項目は、記号の位置から [ ] の終わりまでに、チェックの有無のアイコンを左に寄せて重ねる。
//     render-markdown.nvim は記号を隠して [ ] にアイコンを重ねるが、本体に文字を隠す仕組みが無いので、記号の位置から重ねる。
//     アイコンの位置は nvim と同じ（記号の列）で、本文はアイコンの後ろに nvim より 3 列離れる
//   - 番号の無い箇条書き（-、*、+）は、記号の文字に、深さで選んだアイコンを重ねる（bullet.icons を深さで巡回する）
//   - 番号の付いた箇条書きは描かない（render-markdown.nvim の既定は番号をそのまま見せる）
//
// req: FR-359
func (r *renderer) listItem(n *sitter.Node, lists int) {
	if n.ChildCount() == 0 {
		return
	}
	marker := n.Child(0)
	kind := marker.Kind()
	if !strings.HasPrefix(kind, "list_marker_") {
		return
	}
	row := int(marker.StartPosition().Row)
	text := r.d.src[marker.StartByte():marker.EndByte()]
	// 記号のノードは、前に字下げの空白を含むことがある（tree-sitter-markdown の issue 127）。記号の文字の位置にする。
	lead := len(text) - len(bytes.TrimLeft(text, " \t"))
	col := int(marker.StartPosition().Column) + lead
	if n.ChildCount() > 1 {
		box := n.Child(1)
		var icon string
		var c colorName
		switch box.Kind() {
		case "task_list_marker_unchecked":
			icon, c = r.cfg.unchecked, colorUnchecked
		case "task_list_marker_checked":
			icon, c = r.cfg.checked, colorChecked
		}
		if icon != "" && r.cfg.checkbox && box.StartPosition().Row == uint(row) {
			end := int(box.EndPosition().Column)
			width := ui.StringWidth(string(r.d.line(row)[col:end]), ui.DefaultTabStop)
			if w := ui.StringWidth(icon, ui.DefaultTabStop); w <= width {
				r.overlay(row, col, icon+strings.Repeat(" ", width-w), r.cfg.colors[c])
				return
			}
		}
	}
	switch kind {
	case "list_marker_minus", "list_marker_star", "list_marker_plus":
	default:
		return
	}
	if r.cfg.bullet && lists > 0 {
		r.overlay(row, col, r.cfg.bulletIcons[(lists-1)%len(r.cfg.bulletIcons)], r.cfg.colors[colorBullet])
	}
}

// codeRows は、ノード n の掛かる行の範囲 [first, last] を返す。ノードの終わりが行の頭なら、その行は含めない。
func codeRows(n *sitter.Node) (first, last int) {
	first = int(n.StartPosition().Row)
	end := n.EndPosition()
	last = int(end.Row)
	if end.Column == 0 && last > first {
		last--
	}
	return first, last
}

// codeBody は、コードブロックの行 first から last までに、col バイト目から行末までのコードの色を付け、行末から右を背景の色で塗る。
// 見比べの窓に出ているときは、背景を塗らずに文字の色だけを付ける。
func (r *renderer) codeBody(first, last, col int) {
	a := r.cfg.colors[colorCode]
	if a != nil && r.v.diff {
		a = attrPtr(ext.TextAttr{Fg: a.Fg})
	}
	for row := max(first, r.v.from); row <= last && row < r.v.to; row++ {
		s := min(col, r.d.lineLen(row))
		if a != nil && s < r.d.lineLen(row) {
			r.out.decs = append(r.out.decs, ext.Decoration{
				Range: ext.Range{Start: ext.Position{Line: row, Byte: s}, End: ext.Position{Line: row, Byte: r.d.lineLen(row)}},
				Attr:  a,
			})
		}
		r.fillLine(row, a)
	}
}

// fencedCode は、囲みのあるコードブロックを描く。範囲の行に背景の色を付け、開きの行（``` と言語の名前）に言語の名前を重ね、
// 閉じの行の ``` を背景の色の空白で覆う。
// render-markdown.nvim（code.border の既定の hide）は、開きの行に言語のアイコンと名前を出し、閉じの行を隠す（conceal_lines）。
// 本体に行を隠す仕組みが無いので、閉じの行は背景の色の空行に見せる。言語のアイコンは、言語の表を持たないので出さない。
//
// req: FR-359
func (r *renderer) fencedCode(n *sitter.Node) {
	if !r.cfg.code {
		return
	}
	first, last := codeRows(n)
	col := int(n.StartPosition().Column)
	r.codeBody(first, last, col)
	bg := r.cfg.colors[colorCode]
	opened := false
	for i := range n.ChildCount() {
		c := n.Child(i)
		if c.Kind() != "fenced_code_block_delimiter" {
			continue
		}
		row := int(c.StartPosition().Row)
		start := int(c.StartPosition().Column)
		rest := ui.StringWidth(string(r.d.line(row)[start:]), ui.DefaultTabStop)
		if opened {
			r.overlay(row, start, strings.Repeat(" ", rest), bg)
			continue
		}
		opened = true
		info := ""
		if i+1 < n.ChildCount() {
			if s := n.Child(i + 1); s.Kind() == "info_string" {
				info = strings.TrimSpace(string(r.d.src[s.StartByte():s.EndByte()]))
			}
		}
		la := r.cfg.colors[colorCodeLanguage]
		if la == nil {
			la = bg
		}
		w := ui.StringWidth(info, ui.DefaultTabStop)
		if w > rest {
			info, w = "", 0
		}
		r.overlay(row, start, info+strings.Repeat(" ", rest-w), la)
	}
}

// indentedCode は、字下げのコードブロックの範囲の行に背景の色を付ける。
//
// req: FR-359
func (r *renderer) indentedCode(n *sitter.Node) {
	if !r.cfg.code {
		return
	}
	first, last := codeRows(n)
	r.codeBody(first, last, int(n.StartPosition().Column))
}

// quoteMarkers は、引用の記号（block_quote_marker と、続きの行の頭の block_continuation）の > に、縦線のアイコンを重ねる
// （render-markdown.nvim の quote.icon）。続きの行の頭は、引用の中でなければ空白だけなので、何も描かない。
//
// req: FR-359
func (r *renderer) quoteMarkers(n *sitter.Node) {
	if !r.cfg.quote {
		return
	}
	row := int(n.StartPosition().Row)
	col := int(n.StartPosition().Column)
	text := r.d.src[n.StartByte():n.EndByte()]
	for i, c := range text {
		if c == '\n' {
			return
		}
		if c == '>' {
			r.overlay(row, col+i, r.cfg.quoteIcon, r.cfg.colors[colorQuote])
		}
	}
}

// dash は、水平線を、行の頭から窓の右の端までの罫線で覆う（render-markdown.nvim の dash.width の既定の full）。
//
// req: FR-359
func (r *renderer) dash(n *sitter.Node) {
	if !r.cfg.dash {
		return
	}
	r.dashRow(int(n.StartPosition().Row), int(n.StartPosition().Column))
}

// dashRow は、row 行目の col バイト目から窓の右の端までを、水平線の罫線で覆う。
func (r *renderer) dashRow(row, col int) {
	w := r.v.fill - ui.StringWidth(string(r.d.line(row)[:col]), ui.DefaultTabStop)
	if w <= 0 {
		return
	}
	r.overlay(row, col, strings.Repeat(r.cfg.dashIcon, w), r.cfg.colors[colorDash])
}

// frontMatter は、文書の先頭の YAML の front matter（minus_metadata）の始まりと終わりの --- の行を、水平線と同じ罫線で覆う
// （render-markdown.nvim は、この 2 行を thematic_break として描く）。間の YAML は描かない。
//
// req: FR-359
func (r *renderer) frontMatter(n *sitter.Node) {
	if !r.cfg.dash {
		return
	}
	first, last := codeRows(n)
	for _, row := range []int{first, last} {
		if row < r.d.lineCount() && strings.TrimSpace(string(r.d.line(row))) == "---" {
			r.dashRow(row, 0)
		}
		if first == last {
			break
		}
	}
}

// inline は、ブロックの構文木の inline ノード（と pipe_table_cell ノード）のテキストをインライン用の文法で解析し、
// コードの範囲、強調、打ち消し、リンクに色と飾りを付ける。記号と URL は隠さない（段階 1。inlineKind の doc）。
//
// req: FR-364
func (r *renderer) inline(n *sitter.Node) {
	if !r.cfg.code && !r.cfg.emphasis && !r.cfg.link {
		return
	}
	text, segs := inlineText(n, r.d.src, r.textBuf[:0], r.segBuf[:0])
	r.textBuf, r.segBuf = text, segs
	if len(segs) == 0 {
		return
	}
	for _, s := range r.inl.spans(text) {
		var c colorName
		switch s.kind {
		case inlineCode:
			if !r.cfg.code {
				continue
			}
			c = colorCodeInline
		case inlineStrong:
			c = colorBold
		case inlineEmphasis:
			c = colorItalic
		case inlineStrike:
			c = colorStrikethrough
		case inlineLinkText:
			c = colorLink
		case inlineLinkDest, inlineAutolink:
			c = colorURL
		case inlineCodeDelim, inlineEmphasisDelim, inlineLinkPunct:
			continue
		}
		switch s.kind {
		case inlineStrong, inlineEmphasis, inlineStrike:
			if !r.cfg.emphasis {
				continue
			}
		case inlineLinkText, inlineLinkDest, inlineAutolink:
			if !r.cfg.link {
				continue
			}
		case inlineCode, inlineCodeDelim, inlineEmphasisDelim, inlineLinkPunct:
		}
		r.inlineDeco(segs, s.start, s.end, c)
	}
}

// inlineDeco は、つないだテキストの [start, end) を、区間ごとの全文の範囲に戻して色を付ける。
func (r *renderer) inlineDeco(segs []segment, start, end int, c colorName) {
	for _, g := range segs {
		gEnd := g.rel + (g.end - g.start)
		s, e := max(start, g.rel), min(end, gEnd)
		if s >= e {
			continue
		}
		a, b := g.start+(s-g.rel), g.start+(e-g.rel)
		r.deco(r.point(a), r.point(b), c)
	}
}

// point は、全文の中のバイト位置 off の tree-sitter の Point を返す。
func (r *renderer) point(off int) sitter.Point {
	lo, hi := 0, len(r.d.lineStarts)
	for hi-lo > 1 {
		m := (lo + hi) / 2
		if r.d.lineStarts[m] <= off {
			lo = m
		} else {
			hi = m
		}
	}
	return sitter.Point{Row: uint(lo), Column: uint(off - r.d.lineStarts[lo])}
}

// fromPoint は、tree-sitter の Point を本体の位置に写す（document の doc の「位置の変換」）。
func fromPoint(p sitter.Point) ext.Position {
	return ext.Position{Line: int(p.Row), Byte: int(p.Column)}
}
