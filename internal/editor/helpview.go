package editor

import (
	"strings"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// ヘルプの 1 画面（語の説明か、文書の節）を、窓の幅に合わせた行にする処理（#757。FR-459。基本設計 7.2）。
//
// 語の説明は、次の形に並べる。欄の名前の列は helpLabelWidth 列で、中身の折り返した行も同じ列から始める。
//
//	dd                                      キー（ノーマル）
//	行を消す
//
//	使い方    3dd のように回数を付けると、その行数が対象になる
//	関連      d  D  x  :delete
//	詳しく    レジスターと履歴
//
// 節の本文と、欄の中の Markdown は、ui.FormatMarkdown（FR-458）で整形する。

// helpRef は、ヘルプで開くもの 1 つである。word が空でなければ語の説明、空なら文書の節である。
type helpRef struct {
	word string
	// doc は、文書の docs/ からの相対パス、line は、開いてカーソルを置く文書の行である。行を含む最も内側の節を開く。
	doc  string
	line int
	// whole は、節でなく文書の全体を開くことを表す。
	whole bool
	// contents は目次を、listed は、語の一覧の行が指す種類の説明を先頭にした語の説明を開くことを表す（helplist.go）。
	contents, listed bool
}

// helpPage は、ヘルプの 1 画面の中身である。entries（語の説明）、doc（節）、contents（目次）のどれかを持つ。
type helpPage struct {
	ref      helpRef
	title    string
	entries  []helpEntry
	contents []helpContent
	// doc と from、to は、出す文書と、その行の範囲 [from, to) である。
	doc      *helpDoc
	from, to int
}

// helpLink は、画面の行の中の、開けるもの 1 つの範囲（バイトの位置）である。
type helpLink struct {
	start, end int
	// ref は、行き先である。md があれば、文書に書いてあったリンクなので、開くときに行き先を解く（session.followHelp）。
	ref helpRef
	md  *ui.MarkdownLink
	// cont は、前の行から折り返して続くリンクの続きであることを表す。次のリンクへ移るとき（<Tab>）に止まらない。
	cont bool
}

// helpLine は、画面の 1 行である。source は、節では元の文書の行、語の説明では 0 である。
type helpLine struct {
	text   string
	spans  []ui.MarkdownSpan
	links  []helpLink
	source int
}

const (
	// helpLabelWidth は、欄の名前の列の幅である（仮）。最も長い名前（操作の ID、続くキー）と、空白 2 つが入る。
	helpLabelWidth = 11
	// helpNoteIndent は、語ごとに説明を添えて並べるとき（続くキー）の、語の列の幅の上限である（仮）。
	helpNoteIndent = 16
	// helpMaxWidth は、ヘルプの本文の幅の上限である（仮）。端末多重化ソフトのポップアップが広くても、1 行を目で追える長さに抑える。
	helpMaxWidth = 100
)

// helpLines は、画面の行を足していくものである。
type helpLines struct {
	width int
	lines []helpLine
}

// layout は、画面の中身を、幅 width の行にする。画面の状態を読まないので、窓の外（一覧のプレビュー）からも使える。
//
// req: FR-459
func (p *helpPage) layout(width int) []helpLine {
	width = max(width, ui.MarkdownMinWidth)
	b := &helpLines{width: width}
	if p.doc != nil {
		b.markdown(strings.Join(p.doc.lines[p.from:p.to], "\n"), 0, p.from)
		return b.lines
	}
	if len(p.contents) > 0 {
		b.contents(p.contents)
		return b.lines
	}
	for i := range p.entries {
		if i > 0 {
			b.lines = append(b.lines, helpLine{}, helpLine{text: strings.Repeat("─", width)}, helpLine{})
		}
		b.entry(&p.entries[i])
	}
	return b.lines
}

// markdown は、Markdown の本文 text を整形した行を、indent 列字下げして足す。from は、text の最初の行の、元の文書での行である。
func (b *helpLines) markdown(text string, indent, from int) {
	pad := strings.Repeat(" ", indent)
	for _, l := range ui.FormatMarkdown(text, b.width-indent).Lines {
		out := helpLine{source: from + l.Source}
		if l.Text != "" {
			out.text = pad + l.Text
		}
		for _, s := range l.Spans {
			s.Start, s.End = s.Start+indent, s.End+indent
			out.spans = append(out.spans, s)
		}
		for i, k := range l.Links {
			link := helpLink{start: k.Start + indent, end: k.End + indent, md: &k}
			if n := len(b.lines); i == 0 && n > 0 && b.lines[n-1].source == out.source && strings.TrimSpace(l.Text[:k.Start]) == "" {
				if prev := b.lines[n-1].links; len(prev) > 0 {
					last := prev[len(prev)-1]
					link.cont = last.md != nil && last.md.Target == k.Target && last.end == len(b.lines[n-1].text)
				}
			}
			out.links = append(out.links, link)
		}
		b.lines = append(b.lines, out)
	}
}

// entry は、説明 1 つの行を足す。
func (b *helpLines) entry(h *helpEntry) {
	b.head(h.name, h.kind)
	b.markdown(h.desc, 0, 0)
	if h.warning != "" {
		b.markdown("**"+h.warning+"**", 0, 0)
	}
	if len(h.fields) > 0 {
		b.lines = append(b.lines, helpLine{})
	}
	for _, f := range h.fields {
		n := len(b.lines)
		switch {
		case len(f.text) > 0:
			b.markdown(strings.Join(f.text, "\n"), helpLabelWidth, 0)
		case f.items[0].note != "":
			b.noted(f.items)
		default:
			b.flow(f.items)
		}
		b.label(n, f.label)
	}
}

// head は、見出しの語 name と、種類 kind の行を足す。種類は右の端に寄せ、同じ行に収まらなければ次の行に置く。
func (b *helpLines) head(name, kind string) {
	for _, l := range wrapPhrases(name, b.width, 8) {
		b.lines = append(b.lines, helpLine{text: l, spans: []ui.MarkdownSpan{{End: len(l), Style: ui.StyleHelpHeading}}})
	}
	w := ui.StringWidth(kind, 8)
	last := &b.lines[len(b.lines)-1]
	gap := b.width - ui.StringWidth(last.text, 8) - w
	if gap < 2 {
		if w > b.width {
			b.markdown("*"+kind+"*", 0, 0)
			return
		}
		b.lines = append(b.lines, helpLine{})
		last, gap = &b.lines[len(b.lines)-1], b.width-w
	}
	last.text += strings.Repeat(" ", gap)
	last.spans = append(last.spans, ui.MarkdownSpan{Start: len(last.text), End: len(last.text) + len(kind), Style: ui.StyleHelpEmphasis})
	last.text += kind
}

// label は、n 行目の字下げの中に、欄の名前を書く。
func (b *helpLines) label(n int, name string) {
	l := &b.lines[n]
	old := min(helpLabelWidth, len(l.text))
	head := name + strings.Repeat(" ", max(helpLabelWidth-ui.StringWidth(name, 8), 1))
	d := len(head) - old
	l.text = head + l.text[old:]
	for i := range l.spans {
		l.spans[i].Start, l.spans[i].End = l.spans[i].Start+d, l.spans[i].End+d
	}
	for i := range l.links {
		l.links[i].start, l.links[i].end = l.links[i].start+d, l.links[i].end+d
	}
	l.spans = append([]ui.MarkdownSpan{{End: len(name), Style: ui.StyleHelpStrong}}, l.spans...)
}

// item は、行 l の終わりに、開ける語か節 it を足す。欄の幅より長ければ、折り返した行を足し、最後の行を返す。
func (b *helpLines) item(l helpLine, it helpItem) helpLine {
	for i, t := range wrapPhrases(it.text, b.width-helpLabelWidth, 8) {
		if i > 0 {
			b.lines = append(b.lines, l)
			l = helpLine{text: strings.Repeat(" ", helpLabelWidth)}
		}
		start := len(l.text)
		l.text += t
		l.links = append(l.links, helpLink{start: start, end: len(l.text), ref: it.ref, cont: i > 0})
		l.spans = append(l.spans, ui.MarkdownSpan{Start: start, End: len(l.text), Style: ui.StyleHelpLink})
		if it.ref.word != "" {
			l.spans = append(l.spans, ui.MarkdownSpan{Start: start, End: len(l.text), Style: ui.StyleHelpCode})
		}
	}
	return l
}

// flow は、開ける語か節を、空白 2 つで区切って並べ、幅で折り返した行を足す。節は 1 行に 1 つずつ置く（名前に空白があり、区切りと紛れるため）。
func (b *helpLines) flow(items []helpItem) {
	pad := strings.Repeat(" ", helpLabelWidth)
	line := helpLine{text: pad}
	for i, it := range items {
		if i > 0 {
			if it.ref.word == "" || ui.StringWidth(line.text+"  "+it.text, 8) > b.width {
				b.lines = append(b.lines, line)
				line = helpLine{text: pad}
			} else {
				line.text += "  "
			}
		}
		line = b.item(line, it)
	}
	b.lines = append(b.lines, line)
}

// noted は、開ける語を 1 行に 1 つずつ、説明を添えて並べた行を足す。長い説明は、説明の列から折り返す。
// 語のどれかが helpNoteIndent 列より長いか、説明の列が狭くなりすぎるなら、説明を語の次の行に、2 列字下げして置く。
func (b *helpLines) noted(items []helpItem) {
	col := 0
	for _, it := range items {
		col = max(col, ui.StringWidth(it.text, 8))
	}
	for _, it := range items {
		line := b.item(helpLine{text: strings.Repeat(" ", helpLabelWidth)}, it)
		at := helpLabelWidth + 2
		if col > helpNoteIndent || b.width-at-col < ui.MarkdownMinWidth {
			b.lines = append(b.lines, line)
			line = helpLine{text: strings.Repeat(" ", at)}
		} else {
			at += col
			line.text += strings.Repeat(" ", col-ui.StringWidth(it.text, 8)+2)
		}
		for i, l := range ui.FormatMarkdown(it.note, b.width-at).Lines {
			if i > 0 {
				b.lines = append(b.lines, line)
				line = helpLine{text: strings.Repeat(" ", at)}
			}
			off := len(line.text)
			line.text += l.Text
			for _, s := range l.Spans {
				line.spans = append(line.spans, ui.MarkdownSpan{Start: off + s.Start, End: off + s.End, Style: s.Style})
			}
		}
		b.lines = append(b.lines, line)
	}
}

// helpBuffer は、画面の行を、バッファの中身と、色を付ける範囲にする。
func helpBuffer(lines []helpLine) (text string, decs []ext.Decoration) {
	texts := make([]string, len(lines))
	for i, l := range lines {
		texts[i] = l.text
		for _, s := range l.spans {
			decs = append(decs, ext.Decoration{
				Range: ext.Range{Start: ext.Position{Line: i, Byte: s.Start}, End: ext.Position{Line: i, Byte: s.End}},
				Style: s.Style,
			})
		}
	}
	return floatBufferText(texts), decs
}

// linkAt は、行 l のバイトの位置 off にあるリンクを返す。
func (l helpLine) linkAt(off int) (helpLink, bool) {
	for _, k := range l.links {
		if k.start <= off && off < k.end {
			return k, true
		}
	}
	return helpLink{}, false
}

// codeAt は、行 l のバイトの位置 off にある、コードの色の付いた文字列を返す。
func (l helpLine) codeAt(off int) string {
	for _, s := range l.spans {
		if s.Style == ui.StyleHelpCode && s.Start <= off && off < s.End {
			return l.text[s.Start:s.End]
		}
	}
	return ""
}
