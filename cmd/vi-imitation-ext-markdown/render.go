package main

import (
	"bytes"
	"slices"
	"strings"
	"unicode/utf8"

	sitter "github.com/tree-sitter/go-tree-sitter"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// view は、1 つのバッファを描くときの、窓の側の条件である。ループが窓の変化の知らせ（window/change）から作る（extension.go の viewOf）。
type view struct {
	// insert は、バッファを出している窓のどれかがインサートモードで、本体がインサートモードの窓で描かないことを任されない
	// （拡張機能 API が hideAPIVersion より古い）ことを表す。描かない（FR-361）。新しい本体では立てない。
	insert bool
	// diff は、バッファを出している窓のどれかが見比べの片側であることを表す。コードブロックの背景を塗らない
	// （render-markdown.nvim が見比べの窓でコードブロックの背景を消すのと同じ。見比べの色を隠さないため）。
	diff bool
	// minColumns は、バッファを出している窓の本文の列数の最小である。0 なら分からない。テーブルが収まるかの判定に使う（FR-363、FR-390）。
	minColumns int
	// fill は、行末から窓の右の端までを塗るときの、行の頭から数えた列数である。窓の本文の列数に横のスクロールの位置を足したものの最大で、
	// 分からなければ defaultFill である。
	fill int
	// from と to は、描く行の範囲 [from, to) である（rangeOf）。
	from, to int
}

// defaultFill は、窓の大きさが分からないときの view.fill である。
const defaultFill = 200

// longInlineBytes は、インラインのノードを切って解析する大きさの下限である。これ以下のノードは全体を解析する（renderer.inline の「長い段落」）。
// この大きさの段落を全体で解析しても、編集から装飾が付き直すまでが docs/basic-design.md の編集と同じ程度（約 10 ms）に収まる（#535 の計測）。
const longInlineBytes = 4 << 10

// chunkLines は、長い段落を切る区切りの行の数である。区切りは段落の頭から数え、描く範囲に掛かる区切りの組を解析する（renderer.cutLines）。
const chunkLines = 200

// output は、1 回の描画の結果である。
type output struct {
	decs  []ext.Decoration
	virts []ext.VirtualText
	// conceals は、隠す範囲（conceal/set）である。renderer.concealing が偽なら空である。
	conceals []ext.Conceal
	// noWraps は、折り返さずに描かせる行の塊（noWrap/set。幅に収まらないテーブルの行）である。renderer.noWrapping が偽なら空である。
	noWraps []ext.NoWrapRegion
}

// empty は、描いたものが無いかを返す。
func (o output) empty() bool {
	return len(o.decs) == 0 && len(o.virts) == 0 && len(o.conceals) == 0 && len(o.noWraps) == 0
}

// emptyOutput は、描いたものを消すときに送る、空の一覧の組である。
func emptyOutput() output {
	return output{decs: []ext.Decoration{}, virts: []ext.VirtualText{}, conceals: []ext.Conceal{}, noWraps: []ext.NoWrapRegion{}}
}

// renderer は、ブロックの構文木から、装飾の範囲（decoration/set）と仮想テキスト（virtualText/set）と隠す範囲（conceal/set）を作る。
// 解析の goroutine からだけ使う。
type renderer struct {
	cfg *config
	inl *inlineParser
	// concealing は、記号と URL を隠し、リンクのアイコンを出すかである（段階 2。#530）。本体が範囲を隠せる（拡張機能 API 0.31.0 以降）
	// ときに拡張機能が true にする。偽なら、記号と URL を隠さず、リンクのアイコンも出さない。
	concealing bool
	// noWrapping は、窓の幅に収まらないテーブルも描き、その行を折り返さない塊（noWrap/set）として送るかである（FR-390。#565）。
	// 本体が行の塊を折り返さずに描ける（拡張機能 API 0.34.0 以降）ときに拡張機能が true にする。偽なら、収まらないテーブルは素のまま見せる。
	noWrapping bool

	// 以下は 1 回の描画（render）の間だけ使う。
	d        *document
	v        view
	fromByte int
	toByte   int
	// cut は、いま描いているインラインのノードを切って解析したかである。切ったノードの色は、描く範囲の行にだけ付ける（inlineDeco）。
	cut bool
	out *output
	// textBuf と segBuf は、インラインのテキストを作る作業領域である。
	textBuf []byte
	segBuf  []segment
	// tab は、描く文書のバッファのタブ文字の幅（本体の tab.width）である。0 なら ui.DefaultTabStop を使う。
	tab int
	// bottom は、直前に描いたテーブルの下の罫線を重ねた空行と、そのテーブルの形である。空行 1 つを挟んで並ぶテーブルで、
	// 後のテーブルが、その空行の罫線を 2 つのテーブルをまとめた罫線に置き換えるのに使う（renderer.table）。
	bottom tableBottom
	// hidden は、行ごとの、隠す範囲（行の頭からのバイト位置）である。行末から右を塗る空白の数を、隠した後の幅で数えるのに使う。
	hidden map[int][]byteRange
	// fills は、行末から右を塗る行と色である。行の幅は、隠す範囲とアイコンが出そろった描画の終わりに数える（flushFills）。
	fills []fill
	// marks と icons は、インラインの隠す範囲とアイコンを集める作業領域である。
	marks []byteRange
	icons []textIcon
}

// byteRange は、[start, end) のバイトの範囲である。
type byteRange struct{ start, end int }

// textIcon は、インラインのテキストの at バイト目に置くアイコンである。
type textIcon struct {
	at   int
	text string
}

// fill は、行末から右を塗る 1 行である。
type fill struct {
	row int
	p   paint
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
	r.bottom = tableBottom{row: -1, virt: -1}
	r.hidden = map[int][]byteRange{}
	r.fills = r.fills[:0]
	r.visit(d.tree.RootNode(), 0)
	r.flushFills()
	r.d, r.out = nil, nil
	if out.decs == nil {
		out.decs = []ext.Decoration{}
	}
	if out.virts == nil {
		out.virts = []ext.VirtualText{}
	}
	if out.conceals == nil {
		out.conceals = []ext.Conceal{}
	}
	if out.noWraps == nil {
		out.noWraps = []ext.NoWrapRegion{}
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

// deco は、[start, end) に色の種類 c の色を付ける範囲を足す。色が無ければ足さない。
func (r *renderer) deco(start, end sitter.Point, c colorName) {
	p := r.cfg.colors[c]
	if p.none() || (start.Row == end.Row && start.Column >= end.Column) {
		return
	}
	r.out.decs = append(r.out.decs, ext.Decoration{
		Range: ext.Range{Start: fromPoint(start), End: fromPoint(end)},
		Style: p.style,
		Attr:  p.attr,
	})
}

// overlay は、row 行目の col バイト目の文字から text を重ねる仮想テキストを足す。描く範囲の外の行には足さない。
func (r *renderer) overlay(row, col int, text string, p paint) {
	r.virtual(row, col, ext.VirtualTextOverlay, text, p)
}

// virtual は、row 行目の col バイト目に、置き方 placement の仮想テキスト text を足す。描く範囲の外の行には足さない。
func (r *renderer) virtual(row, col int, placement ext.VirtualTextPlacement, text string, p paint) {
	if !r.inRange(row) || text == "" {
		return
	}
	r.out.virts = append(r.out.virts, ext.VirtualText{
		Position:  ext.Position{Line: row, Byte: col},
		Placement: placement,
		Chunks:    []ext.VirtualTextChunk{p.chunk(text)},
	})
}

// fillLine は、row 行目の行末から窓の右の端までを、色の種類 p の空白で塗る（render-markdown.nvim の見出しとコードブロックの背景の width が
// full であるのと同じ）。本体の範囲の色（decoration/set）は行末より右を塗らないので、行末に重ねる空白の仮想テキストで塗る。
// 本体の色の名前で付けるときは、名前の色の全体（背景のほか、下線などの飾りも）で塗る。直の色で付けるとき（古い本体）は、背景の色だけで塗り、
// 背景の色が無ければ塗らない（#548 より前と同じ）。
//
// 空白の数は、窓の右の端（v.fill）から行の表示幅を引いたものである。行の表示幅は、タブ文字を 1 列と数えて小さめに見積もる。
// 多すぎた分は、本体が窓の右の端で切る（overlay の仮想テキストは見た目の行の右の端で切られる）。
// 行が窓の幅より長い（折り返している）ときは、窓の幅の分だけ置く。
// 行の表示幅は、隠す範囲を除き、inline の仮想テキスト（リンクのアイコン）を足した、隠した後の見た目で数える（FR-380）。
// 見出しの本文の隠す範囲とアイコンは、見出しを描いた後に訪ねるインラインのノードで決まるので、描画の終わりに置く（flushFills）。
func (r *renderer) fillLine(row int, p paint) {
	if p.none() || !r.inRange(row) {
		return
	}
	if p.attr != nil {
		if p.attr.Bg == "" {
			return
		}
		p.attr = &ext.TextAttr{Bg: p.attr.Bg}
	}
	r.fills = append(r.fills, fill{row: row, p: p})
}

// flushFills は、fillLine で覚えた行の行末から右を塗る空白を置く。
//
// req: FR-380
func (r *renderer) flushFills() {
	if len(r.fills) == 0 {
		return
	}
	added := map[int]int{}
	for _, v := range r.out.virts {
		if v.Placement == ext.VirtualTextInline {
			for _, c := range v.Chunks {
				added[v.Position.Line] += ui.StringWidth(c.Text, 1)
			}
		}
	}
	for _, f := range r.fills {
		line := r.d.line(f.row)
		w := ui.StringWidth(string(line), 1) + added[f.row]
		hs := mergeRanges(r.hidden[f.row])
		r.hidden[f.row] = hs
		for _, h := range hs {
			w -= ui.StringWidth(string(line[h.start:h.end]), 1)
		}
		n := r.v.fill - w
		if n <= 0 {
			n = r.v.fill
		}
		r.overlay(f.row, len(line), strings.Repeat(" ", n), f.p)
	}
}

// mergeRanges は、範囲を始まりの順に並べ、重なりをまとめた列を返す。rs を並べ替える。
func mergeRanges(rs []byteRange) []byteRange {
	if len(rs) < 2 {
		return rs
	}
	slices.SortFunc(rs, func(a, b byteRange) int { return a.start - b.start })
	out := rs[:1]
	for _, h := range rs[1:] {
		last := &out[len(out)-1]
		if h.start <= last.end {
			last.end = max(last.end, h.end)
			continue
		}
		out = append(out, h)
	}
	return out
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
	p := r.cfg.colors[c]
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
		r.overlay(row, col, strings.Repeat(" ", width-w)+icon, p)
	}
	r.fillLine(row, p)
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
//     render-markdown.nvim は記号を隠して [ ] にアイコンを重ねるが、段階 1（#522）は本体に文字を隠す仕組みが無かったので、記号の位置から重ねる
//     （記号を隠すのは、段階 2 の #530 の範囲に入れなかった）。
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
//
// ブロック用の文法は、箇条書きと引用の中のコードブロックと字下げのコードブロックのノードに、次の行の頭の字下げと > を含めることがある
// （次の行の block_continuation の子や、続く段落の前の空白）。ノードの最後の行の、行の頭からノードの終わりまでが空白とタブ文字と > だけなら、
// その行も含めない。含めると、コードブロックの後ろの行（同じ項目の続きの段落など）に、コードブロックの列からコードの色と背景を付けてしまう（#538）。
// コードブロックの中の行は改行で終わるので、ノードが行の途中で終わるのは、この形のときだけである。
// 根拠は、2026-12-04 に構文木を出して確かめた次の形である（#538）。
//   - 箇条書きの中の字下げのコードブロック（"-     x\n  後ろ"）: indented_code_block が {0 6}-{1 2} で、最後の子が次の行の block_continuation "  "
//   - 箇条書きと引用の中の囲みのあるコードブロック（"- ```\n  a\n  ```\n  後ろ"、"> ```\n> a\n> ```\n> 後ろ"）: fenced_code_block が {0 2}-{3 2} で、
//     最後の子が次の行の block_continuation（"  " と "> "）
//   - 引用の後ろの字下げのコードブロック: indented_code_block が、子を持たずに次の行の頭の空白（"\n   "）で終わる
//   - 空行を挟んで続く箇条書きの中の字下げのコードブロック（"-     a\n      b\n\n  c"）: 空行の後ろの行の block_continuation "  " で終わる
//   - 閉じない囲み（"> ```\n> a\nnext"、"- ```\n  a\n\nnext" など）は、行の頭（列 0）で終わる
func codeRows(n *sitter.Node, src []byte) (first, last int) {
	first = int(n.StartPosition().Row)
	end := n.EndPosition()
	last = int(end.Row)
	if last > first {
		endByte := int(n.EndByte())
		if len(bytes.Trim(src[endByte-int(end.Column):endByte], " \t>")) == 0 {
			last--
		}
	}
	return first, last
}

// codeBody は、コードブロックの行 first から last までに、col バイト目から行末までのコードの背景（code）と文字（code.text）の色を付け、
// 行末から右を背景の色で塗る。見比べの窓に出ているときは、背景を付けず、塗らずに、文字の色だけを付ける。
// 背景と文字の色を別の範囲にするのは、見比べの窓で背景だけを外すためである（本体の色の名前の色から背景だけを除いて付けることはできない）。
// 2 つの範囲は同じ重ねる順なので、一覧の後の文字の色が背景の上に重なり、1 つの範囲に両方を付けたのと同じに見える。
//
// 色の始まりは、col が行の文字の途中を指せば、その文字の始まりに戻す（codeStart）。
func (r *renderer) codeBody(first, last, col int) {
	bg, fg := r.cfg.colors[colorCode], r.cfg.colors[colorCodeText]
	if r.v.diff {
		bg = paint{}
	}
	for row := max(first, r.v.from); row <= last && row < r.v.to; row++ {
		s := codeStart(r.d.line(row), col)
		if s < r.d.lineLen(row) {
			for _, p := range []paint{bg, fg} {
				if p.none() {
					continue
				}
				r.out.decs = append(r.out.decs, ext.Decoration{
					Range: ext.Range{Start: ext.Position{Line: row, Byte: s}, End: ext.Position{Line: row, Byte: r.d.lineLen(row)}},
					Style: p.style,
					Attr:  p.attr,
				})
			}
		}
		r.fillLine(row, bg)
	}
}

// codeStart は、コードブロックの行 line に色を付け始めるバイト位置を返す。ノードの始まりの列 col を行の長さで切り、文字の途中なら
// その文字の始まりに戻す（本体が範囲の端と仮想テキストの位置の文字の途中を、その文字の位置として扱うのと同じ。FR-231、FR-368）。
//
// ノードの始まりの列は、コードブロックの開きの行の列なので、中身の行の字下げがそれより浅いと、中身の文字の途中を指すことがある（#540）。
// 囲みが 1 列の字下げで始まり、中身の行が字下げなしで書かれた形（"- a\n ```\nあい" の 3 行目。囲みは箇条書きの外の、列 1 から始まる
// コードブロックになる）と、引用の記号の後ろの空白を省いた形（"> ```\n>あい" の 2 行目）で起きる。
// 文字の始まりに戻すので、その文字にも色が付く。render-markdown.nvim（d0eec75 の code.lua の background）は列をそのまま extmark に渡し、
// nvim はその文字に色を付けず、次の文字から付ける。列が文字の境目を指す行（"- a\n ```\nxあい" の x など）の色は、nvim と同じく列からにする。
func codeStart(line []byte, col int) int {
	s := min(col, len(line))
	for s > 0 && s < len(line) && !utf8.RuneStart(line[s]) {
		s--
	}
	return s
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
	first, last := codeRows(n, r.d.src)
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
	first, last := codeRows(n, r.d.src)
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
	first, last := codeRows(n, r.d.src)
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
// コードの範囲、強調、打ち消し、リンクに色と飾りを付ける。
// 本体が範囲を隠せる（concealing）なら、記号と URL を隠し、リンクの前にアイコンを置く（段階 2。inlineMarks）。
//
// 長い段落: longInlineBytes を超えるノードは、段落の頭から chunkLines 行ごとの区切りのうち、描く範囲に掛かる区切りの組だけを解析する（cutLines）。
// 空行を挟まない 1 万行の段落は 1 つの inline ノードになり、描くたびに全体（約 700 KB）を解析し直すと、1 回の編集に約 0.8 秒かかった（#535）。
// 切ったノードでは、見えている行の強調とコードの組が、段落の全体を解析したもの（nvim と同じ）と違うことがある。
// インライン用の文法は組を段落の頭から順に決めるので、切った所より前に組にならない区切りが残っていると、その違いが段落の終わりまで伝わる。
// 確かめた形は、組にならない区切りが繰り返す段落（`ファイル *.go と N` の行を 1000 行並べたもの）と、開きを有効にする同じ長さの ` の並びが
// 切った範囲の後ろにしかないコード（段落の途中の行の 2 つの ` と、段落の最後の 2 つの ` の間に、ほかの長さ 2 の並びが無いもの）である。区切りの組が変わらない間（描く範囲が同じ区切りの中で動く間）は、
// 結果は変わらない。見えている行の上と下の余白を含む描く範囲が区切りの境目をまたいで、解析する区切りの組が変わると、
// 見えている行の中に境目が無くても、見えている行の隠す記号が入れ替わることがある。
//
// req: FR-364, FR-378, FR-379
func (r *renderer) inline(n *sitter.Node) {
	if !r.cfg.code && !r.cfg.emphasis && !r.cfg.link {
		return
	}
	lo, hi := r.cutLines(n)
	r.cut = lo > 0 || hi < len(r.d.src)
	defer func() { r.cut = false }()
	text, segs := inlineText(n, r.d.src, lo, hi, r.textBuf[:0], r.segBuf[:0])
	r.textBuf, r.segBuf = text, segs
	if len(segs) == 0 {
		return
	}
	spans := r.inl.spans(text)
	r.marks, r.icons = r.inlineMarks(text, spans, r.marks[:0], r.icons[:0])
	for _, m := range r.marks {
		r.hideText(segs, m.start, m.end)
	}
	if len(r.icons) > 0 {
		base, over := r.iconPaints(n)
		for _, ic := range r.icons {
			if off, ok := docOffset(segs, ic.at); ok {
				p := r.point(off)
				row, col := int(p.Row), int(p.Column)
				if !over.none() && r.inRange(row) {
					// 同じ位置の inline より先に置いた overlay は、inline の文字の上に重なる（ext.VirtualTextSetParams の doc）。
					r.out.virts = append(r.out.virts, ext.VirtualText{
						Position: ext.Position{Line: row, Byte: col}, Placement: ext.VirtualTextOverlay,
						Chunks: []ext.VirtualTextChunk{over.chunk(ic.text)}, HLMode: ext.VirtualTextCombine,
					})
				}
				r.virtual(row, col, ext.VirtualTextInline, ic.text, base)
			}
		}
	}
	for _, s := range spans {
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
		case inlineCodeDelim, inlineEmphasisDelim, inlineLinkPunct, inlineLinkTitle, inlineEscape, inlineLink:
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
		case inlineCode, inlineCodeDelim, inlineEmphasisDelim, inlineLinkPunct, inlineLinkTitle, inlineEscape, inlineLink:
		}
		r.inlineDeco(segs, s.start, s.end, c)
	}
}

// cutLines は、全文の [start, end) のインラインのノードを解析するときに使う全文の範囲 [lo, hi) を返す（inline の「長い段落」）。
// ノードが longInlineBytes 以下なら、切らない（全文の全体を返す）。
// 超えれば、ノードの頭の行から chunkLines 行ごとの区切りのうち、描く範囲 [from, to) に掛かる区切りの組を選ぶ。描く範囲から直に決めないのは、
// 描く範囲が少し動くたびに切る行が動き、見えている行の結果が入れ替わらないようにするためである（区切りの組が同じなら、解析するテキストも同じ）。
// 選んだ区切りの組がノードの全体を覆えば、切らない。
// 端がコードの範囲（codeSpans）の中に落ちるなら、その範囲を含む行まで広げる。
// コードの範囲を切ると、切った後ろの閉じの ` が開きになり、その後ろのコードの組が段落の終わりまでずれるためである。
func (r *renderer) cutLines(n *sitter.Node) (lo, hi int) {
	start, end := int(n.StartByte()), int(n.EndByte())
	if end-start <= longInlineBytes {
		return 0, len(r.d.src)
	}
	first, last := int(n.StartPosition().Row), int(n.EndPosition().Row)
	from, to := max(r.v.from, first), min(r.v.to, last+1)
	c0 := first + (from-first)/chunkLines*chunkLines
	c1 := first + ((max(to, from+1)-1-first)/chunkLines+1)*chunkLines
	if c0 <= first && c1 > last {
		return 0, len(r.d.src)
	}
	lo, hi = start, end
	if c0 > first {
		lo = r.d.lineStarts[c0]
	}
	if c1 <= last {
		hi = r.d.lineStarts[c1]
	}
	spans := codeSpans(r.d.src[start:end], start)
	// inside は、位置 at を中に含む（端を除く）コードの範囲を返す。
	inside := func(at int) (byteRange, bool) {
		i, _ := slices.BinarySearchFunc(spans, at, func(s byteRange, at int) int { return s.end - 1 - at })
		if i < len(spans) && spans[i].start < at && at < spans[i].end {
			return spans[i], true
		}
		return byteRange{}, false
	}
	for {
		s, ok := inside(lo)
		if !ok {
			break
		}
		lo = r.d.lineStarts[r.point(s.start).Row]
	}
	for {
		s, ok := inside(hi)
		if !ok {
			break
		}
		hi = len(r.d.src)
		if row := int(r.point(s.end-1).Row) + 1; row < r.d.lineCount() {
			hi = r.d.lineStarts[row]
		}
	}
	return lo, hi
}

// inlineMarks は、インラインのテキスト text の範囲 spans から、隠す範囲とリンクのアイコン（どれも text の中の位置）を作り、
// hides と icons に足して返す。renderer.concealing が偽なら何も足さない。隠すものは、nvim の markdown_inline の query
// （nvim-treesitter の queries/markdown_inline/highlights.scm の conceal）と render-markdown.nvim の既定に合わせた（#530）。
//
//   - 強調と打ち消しの区切り（*、_、~）と、エスケープと強制改行の \（設定の emphasis.conceal）
//   - インラインのコードの `。中身が空白で始まって空白で終わるときは、その空白も 1 つずつ（render-markdown.nvim の code の hide_spaces。設定の code.conceal）
//   - リンクと画像の !、[、]、(、URL、)、参照のリンクの参照の名前、<> で囲んだ URL とメールアドレスの < と >（設定の link.conceal）。
//     題（"題"）は隠さない（nvim と同じ）
//   - アイコン（設定の link.icons）は、inline のリンク、画像、参照のリンク（[文字][ref]）、<> で囲んだ URL とメールアドレスの始まりに置く。
//     [文字][] と [文字] には置かない（render-markdown.nvim と同じ）
//
// req: FR-378, FR-379
func (r *renderer) inlineMarks(text []byte, spans []inlineSpan, hides []byteRange, icons []textIcon) ([]byteRange, []textIcon) {
	if !r.concealing {
		return hides, icons
	}
	emph := r.cfg.emphasis && r.cfg.emphasisConceal
	code := r.cfg.code && r.cfg.codeConceal
	link := r.cfg.link && r.cfg.linkConceal
	icon := r.cfg.link && r.cfg.linkIcons
	for i, s := range spans {
		switch s.kind {
		case inlineEmphasisDelim, inlineEscape:
			if emph {
				hides = append(hides, byteRange{s.start, s.end})
			}
		case inlineCodeDelim:
			if code {
				hides = append(hides, byteRange{s.start, s.end})
			}
		case inlineCode:
			if code {
				hides = appendCodeSpaces(hides, text, s)
			}
		case inlineLinkPunct, inlineLinkDest:
			if link {
				hides = append(hides, byteRange{s.start, s.end})
			}
		case inlineAutolink:
			if link && s.end-s.start >= 2 {
				hides = append(hides, byteRange{s.start, s.start + 1}, byteRange{s.end - 1, s.end})
			}
		case inlineLink:
			if icon {
				icons = append(icons, textIcon{at: s.start, text: linkSpanIcon(text, spans[i+1:], s)})
			}
		case inlineStrong, inlineEmphasis, inlineStrike, inlineLinkText, inlineLinkTitle:
		}
	}
	return hides, icons
}

// iconPaints は、インラインのノード n の中のリンクのアイコンの色を返す。リンクの色（link）で、見出しの中なら見出しの背景を重ねる
// （render-markdown.nvim はアイコンを hl_mode の combine で置くので、見出しの背景の上に描かれる）。
// base は inline のアイコンの色で、over が空でなければ、同じアイコンを over の色の combine の overlay で上に重ねる。
//
//   - 古い本体（直の色）: リンクの色の背景を見出しの背景にした 1 つの直の色を base にする（#548 より前と同じ）
//   - 本体の色の名前: 1 つの文字列に 2 つの名前は付けられず、inline の仮想テキストの combine は下のセルが無いので replace と同じである
//     （ext.VirtualTextCombine の doc）。見出しの中では、base を見出しの色にし、その上に、リンクの色の combine の overlay を重ねる。
//     リンクの色に背景が無ければ、文字の色と下線はリンクの色、背景は見出しの色になり、直の色のときと同じに見える
func (r *renderer) iconPaints(n *sitter.Node) (base, over paint) {
	link := r.cfg.colors[colorLink]
	p := n.Parent()
	if !r.cfg.heading || p == nil || p.Kind() != "atx_heading" || p.ChildCount() == 0 {
		return link, paint{}
	}
	level := headingLevel(p.Child(0).Kind())
	if level == 0 {
		return link, paint{}
	}
	h := r.cfg.colors[colorHeading1+colorName(level-1)]
	if r.cfg.named {
		return h, link
	}
	if h.attr == nil || h.attr.Bg == "" {
		return link, paint{}
	}
	var merged ext.TextAttr
	if link.attr != nil {
		merged = *link.attr
	}
	merged.Bg = h.attr.Bg
	return paint{attr: &merged}, paint{}
}

// appendCodeSpaces は、コードの範囲 s の開きと閉じの区切りの ` の数が同じで、中身が空白で始まって空白で終わり、空白だけでないとき、
// 開きの後ろと閉じの前の空白を 1 つずつ hides に足す（render-markdown.nvim の code.lua の hide_spaces）。
//
// 閉じの前の空白が、行の頭の字下げ（中身の改行と閉じの間に空白とタブ文字しか無い）なら、閉じの側は隠さない。
// ブロック用の文法は、箇条書きの続きの行の字下げを、項目の中身の字下げより浅い行（怠惰な続きの行）や深い行で、block_continuation に
// 含めないことがあり、その字下げがインラインのテキストに残る（#538）。CommonMark は段落の行の頭の空白を中身に数えないので、
// この空白はコードの中身の空白ではない。隠すと、見た目の字下げが 1 つ減り、カーソルがその空白に乗らなくなる。
// nvim（render-markdown.nvim）はバッファの文字列で中身を見るので、この空白を隠す。開きの側は、行の頭の字下げになりえないので変えない。
func appendCodeSpaces(hides []byteRange, text []byte, s inlineSpan) []byteRange {
	t := text[s.start:s.end]
	open := len(t) - len(bytes.TrimLeft(t, "`"))
	closing := len(t) - len(bytes.TrimRight(t, "`"))
	if open == 0 || open != closing || open+closing >= len(t) {
		return hides
	}
	body := t[open : len(t)-closing]
	if body[0] != ' ' || body[len(body)-1] != ' ' || len(bytes.TrimSpace(body)) == 0 {
		return hides
	}
	hides = append(hides, byteRange{s.start + open, s.start + open + 1})
	if rest := bytes.TrimRight(body, " \t"); rest[len(rest)-1] == '\n' {
		return hides
	}
	return append(hides, byteRange{s.end - closing - 1, s.end - closing})
}

// linkSpanIcon は、リンクの範囲 s のアイコンを返す。rest は、spans の s より後ろの範囲で、s の中の URL（inlineLinkDest）を探すのに使う。
func linkSpanIcon(text []byte, rest []inlineSpan, s inlineSpan) string {
	switch s.link {
	case linkEmail:
		return iconEmail
	case linkReference:
		return iconHyperlink
	case linkURI:
		return linkIcon(string(text[s.start+1:max(s.end-1, s.start+1)]), iconHyperlink)
	case linkInline, linkImage:
	}
	fallback := iconHyperlink
	if s.link == linkImage {
		fallback = iconImage
	}
	// 画像を包むリンク（[![説明](画像の URL)](リンクの URL)）は、内側の画像の URL ではなく、外側のリンクの URL で選ぶ
	// （render-markdown.nvim と同じ。PR #531 のレビューの推奨 1）。入れ子のリンクの範囲の中の URL は飛ばす。
	nested := -1
	for _, d := range rest {
		if d.start >= s.end {
			break
		}
		if d.start < nested {
			continue
		}
		if d.kind == inlineLink {
			nested = d.end
			continue
		}
		if d.kind == inlineLinkDest {
			return linkIcon(string(text[d.start:d.end]), fallback)
		}
	}
	return fallback
}

// hideText は、つないだテキストの [start, end) を、区間ごとの全文の範囲に戻し、行ごとに分けて隠す（改行は隠さない）。
// 描く範囲の外の行は隠さない。
func (r *renderer) hideText(segs []segment, start, end int) {
	for _, g := range segs {
		gEnd := g.rel + (g.end - g.start)
		s, e := max(start, g.rel), min(end, gEnd)
		if s >= e {
			continue
		}
		a, b := g.start+(s-g.rel), g.start+(e-g.rel)
		for a < b {
			p := r.point(a)
			row := int(p.Row)
			lineEnd := r.d.lineStarts[row] + r.d.lineLen(row)
			stop := min(b, lineEnd)
			if stop > a && r.inRange(row) {
				col := int(p.Column)
				r.hidden[row] = append(r.hidden[row], byteRange{col, col + stop - a})
				r.out.conceals = append(r.out.conceals, ext.Conceal{Range: ext.Range{
					Start: ext.Position{Line: row, Byte: col}, End: ext.Position{Line: row, Byte: col + stop - a},
				}})
			}
			// 行の終わりの改行を飛ばす。
			a = max(stop, lineEnd+1)
		}
	}
}

// docOffset は、つないだテキストの位置 at の、全文の中のバイト位置を返す。at が区間の外（除いた範囲）なら ok が false である。
func docOffset(segs []segment, at int) (int, bool) {
	for _, g := range segs {
		if at >= g.rel && at < g.rel+(g.end-g.start) {
			return g.start + (at - g.rel), true
		}
	}
	return 0, false
}

// inlineDeco は、つないだテキストの [start, end) を、区間ごとの全文の範囲に戻して色を付ける。
// 切って解析したノード（cut）では、描く範囲の行に掛からない色は付けない（切った端の近くの組を失った色を送らない）。
func (r *renderer) inlineDeco(segs []segment, start, end int, c colorName) {
	for _, g := range segs {
		gEnd := g.rel + (g.end - g.start)
		s, e := max(start, g.rel), min(end, gEnd)
		if s >= e {
			continue
		}
		a, b := g.start+(s-g.rel), g.start+(e-g.rel)
		if r.cut && (b <= r.fromByte || a >= r.toByte) {
			continue
		}
		r.decoText(a, b, c)
	}
}

// decoText は、全文の [a, b) に色 c を付ける。行の頭の字下げ（行の頭から、空白とタブ文字と > だけが続く所の空白とタブ文字）には付けず、
// そこで範囲を分ける。
// ブロック用の文法は、箇条書きの怠惰な続きの行の字下げや、block_continuation より深い字下げを、インラインのノードの区間に残す（#538）。
// その区間に掛かる色（行をまたぐコードの範囲など）が字下げに付くと、字下げがコードの背景で塗られる。
// 字下げの無い範囲は、分けずに 1 つの範囲で付ける（直す前と同じ）。
func (r *renderer) decoText(a, b int, c colorName) {
	a = r.skipIndent(a, b)
	row := int(r.point(a).Row) + 1
	for ; row < r.d.lineCount() && r.d.lineStarts[row] < b; row++ {
		ls := r.d.lineStarts[row]
		if ws := r.skipIndent(ls, b); ws > ls {
			r.deco(r.point(a), r.point(ls), c)
			a = ws
		}
	}
	if a < b {
		r.deco(r.point(a), r.point(b), c)
	}
}

// skipIndent は、全文の位置 at が行の頭の字下げの中（行の頭から at の前までが、空白とタブ文字と > だけ）なら、at から limit の前までの
// 空白とタブ文字を飛ばした位置を返す。字下げの中でなければ at を返す。
func (r *renderer) skipIndent(at, limit int) int {
	ls := r.d.lineStarts[r.point(at).Row]
	if len(bytes.Trim(r.d.src[ls:at], " \t>")) > 0 {
		return at
	}
	for at < limit && (r.d.src[at] == ' ' || r.d.src[at] == '\t') {
		at++
	}
	return at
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
