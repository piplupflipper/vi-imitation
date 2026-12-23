package ui

import (
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// Markdown の文書を、窓の幅に合わせた表示用の行に整形する処理（#756。FR-458。基本設計 7.2 の「Markdown の整形」）。
//
// ブロックの構造（見出し、リスト、引用、コードの囲み、段落）は、ホバーの MarkdownText と同じ markdownParser が読み、読んだ順に
// markdownFormatter へ渡す。段落の中の記法は markdowninline.go、表は markdowntable.go が読む。折り返しは linebreak.go を使う。
//
// 使い方: FormatMarkdown に本文と窓の本文の幅を渡し、返った MarkdownView の Lines を上から順にバッファの行にする。
//
//	v := ui.FormatMarkdown(text, width)
//	for i, l := range v.Lines {
//		// l.Text が i 行目の本文。l.Spans の Start と End は、ext.Decoration の Range のバイトの位置（Position.Byte）にそのまま使える
//	}
//	cursor := v.Row(source)                         // 元の文書の source 行目に当たる表示の行
//	link, ok := v.Lines[row].LinkAt(cursorByte)     // カーソルの下のリンク

// MarkdownMinWidth は、FormatMarkdown が受け付ける幅の最小である（仮）。これより狭い幅は、この幅として整形する。
const MarkdownMinWidth = 20

const (
	// markdownMinText は、リストの字下げや引用の線を除いて、本文に残す列数の最小である（仮）。入れ子が深く、字下げを引くと
	// これより狭くなる行は、字下げを左から削る。
	markdownMinText = 10
	// markdownCodeIndent は、コードの囲みの中身を字下げする列数である（仮）。囲みの行を出さないので、色の無い端末でも本文と見分けられるようにする。
	markdownCodeIndent = 2
	// markdownQuoteBar は、引用の行の頭に、> の代わりに出す線である。
	markdownQuoteBar = "│ "
	// markdownRuleRune は、区切りの線と、表の見出しの下の線の文字である。
	markdownRuleRune = "─"
)

// MarkdownView は、FormatMarkdown が Markdown の文書を整形した結果である。作った後は変えない。
type MarkdownView struct {
	// Lines は、表示の行である。空の文書では空である。
	Lines []MarkdownLine
	// Headings は、文書の見出しを、出てくる順に並べたものである。
	Headings []MarkdownHeading
	// rows は、元の文書の行ごとの表示の行である（Row）。
	rows []int
}

// MarkdownLine は、表示の 1 行である。
type MarkdownLine struct {
	// Text は、行の本文である。表示幅（StringWidth）は、FormatMarkdown に渡した幅（MarkdownMinWidth 以上）を超えない。
	// タブ文字と改行を含まないので、幅はバッファのタブ幅の設定に依らない。行末に空白は無い。
	Text string
	// Spans は、色を付ける範囲である。範囲は重なることがあり、後のものを上に重ねる（ext.Decoration の一覧の、同じ Priority の範囲と同じ順）。
	// 色の無い本文には範囲が無い。
	Spans []MarkdownSpan
	// Links は、リンクの範囲を、左から順に並べたものである。範囲は互いに重ならない。
	Links []MarkdownLink
	// Source は、この行の元になった、文書の行の番号（0 から数える）である。折り返した行と、組み替えた表の行は、同じ番号が続く。
	Source int
}

// MarkdownSpan は、MarkdownLine.Text の中の、色を付ける範囲である。
type MarkdownSpan struct {
	// Start と End は、範囲の始まりと終わり（終わりを含まない）の、Text の中のバイトの位置である。文字の途中は指さない。
	Start, End int
	// Style は、色を付ける対象の名前（StyleHelpHeading など、"help." で始まる名前）である。
	Style string
}

// MarkdownLinkKind は、リンクの行き先の種類である。
type MarkdownLinkKind int

const (
	// MarkdownLinkHeading は、同じ文書の見出しへのリンク（#操作の-id）である。行き先は Fragment にある。
	MarkdownLinkHeading MarkdownLinkKind = iota
	// MarkdownLinkDocument は、ほかの文書へのリンク（development.md、../README.md#使い方）である。行き先は Path と Fragment にある。
	MarkdownLinkDocument
	// MarkdownLinkURL は、スキームで始まる URL（https://…、mailto:…）である。行き先は Target にある。
	MarkdownLinkURL
)

// MarkdownLink は、MarkdownLine.Text の中のリンクの範囲と行き先である。折り返したリンクは、行ごとに、同じ行き先の MarkdownLink になる。
type MarkdownLink struct {
	// Start と End は、範囲の始まりと終わり（終わりを含まない）の、Text の中のバイトの位置である。
	Start, End int
	// Kind は、行き先の種類である。
	Kind MarkdownLinkKind
	// Target は、文書に書いてあった行き先の全体である。
	Target string
	// Path は、Kind が MarkdownLinkDocument のときの、# より前の部分である。リンクを書いた文書のあるディレクトリからの相対パスで、
	// パーセントエンコーディングを解いてある。ほかの種類では空である。
	Path string
	// Fragment は、行き先の文書の中の見出しを指す、# より後の部分である。パーセントエンコーディングを解いてあり、行き先の文書を
	// FormatMarkdown に渡した結果の、MarkdownHeading.Anchor と比べられる（MarkdownView.Heading）。
	// 書いていないときと、Kind が MarkdownLinkURL のときは空である。
	Fragment string
}

// MarkdownHeading は、文書の見出しの 1 つである。
type MarkdownHeading struct {
	// Level は、見出しの段（# の数。1 から 6）である。
	Level int
	// Text は、記号を外した見出しの文字列である。折り返す前の全体である。
	Text string
	// Anchor は、この見出しを指すリンクの # より後の部分である。GitHub と同じ規則で作る（headingAnchor。同じ見出しの 2 つ目からは
	// "-1"、"-2" が付く）。番号は渡した文書の中で数えるので、文書の一部だけを整形したときは、文書の全体での番号と違うことがある。
	Anchor string
	// Source は、見出しの行の、文書の行の番号（0 から数える）である。表示の行は MarkdownView.Row で引く。
	Source int
}

// FormatMarkdown は、Markdown の文書 text を、幅 width（窓の本文の列数）の表示用の行に整形する。
// 画面の状態を読まないので、同じ引数には同じ結果を返す。
//
//   - 見出しの #、コードの `、強調の * と _、リンクの行き先、コードの囲みの行、HTML のコメントだけの行は出さない。
//     コードの中では、どの記号もそのまま出す。エスケープ（\_）と文字参照（&nbsp;）は、コードの外だけで文字に戻す
//   - 段落の改行は残し、文書の 1 行を表示の新しい行で始める。続く空行は 1 行にまとめ、文書の最初と最後の空行は出さない
//   - 幅を超える行は、単語の切れ目と禁則で折り返す（linebreak.go）。1 つの語が幅より長ければ、文字の切れ目で切る。
//     リストの項目の続きの行は、項目の本文の位置に字下げする
//   - コードの囲みの中身は 2 列字下げし、幅を超えれば文字の切れ目で折り返す。タブ文字は 4 列ごとの空白にする
//   - 表は、幅に収まれば列をそろえる。収まらなければ、行ごとに、最初の列と、字下げした残りの列に組み替える（markdowntable.go）
//   - 引用の > は縦の線に、区切りの線（---）は幅いっぱいの線にする
//
// 次の記法は読まず、書いてあるまま出す: 打ち消し（~~）、参照形式のリンク（[a][b]）、HTML のタグ、脚注。
// 閉じの無いコードと強調、<leader> のような山括弧の語も、書いてあるまま出す。
//
// req: FR-458
func FormatMarkdown(text string, width int) *MarkdownView {
	lines := strings.Split(text, "\n")
	f := &markdownFormatter{width: max(width, MarkdownMinWidth), view: &MarkdownView{rows: make([]int, len(lines))}, anchors: map[string]int{}}
	for i := range f.view.rows {
		f.view.rows[i] = -1
	}
	p := markdownParser{lines: lines, out: f}
	for i := range lines {
		p.line(i)
	}
	p.flush()
	f.finish()
	return f.view
}

// Row は、元の文書の source 行目（0 から数える）の内容が始まる表示の行（Lines の添字）を返す。
// 見出し、段落の行、リストの項目、コードの行、表の行のどれでも引ける。
// 表示から外した行（コードの囲みの行、まとめた空行など）では、その後の最初の表示の行を返し、後に無ければ最後の表示の行を返す。
// source が範囲の外なら、最初か最後の行とみなす。Lines が空なら 0 を返す。
//
// req: FR-458
func (v *MarkdownView) Row(source int) int {
	return v.rows[min(max(source, 0), len(v.rows)-1)]
}

// Heading は、リンクの Fragment が指す見出しを返す。大文字と小文字は区別しない。無ければ ok は false である。
//
// req: FR-458
func (v *MarkdownView) Heading(fragment string) (h MarkdownHeading, ok bool) {
	for _, h := range v.Headings {
		if strings.EqualFold(h.Anchor, fragment) {
			return h, true
		}
	}
	return MarkdownHeading{}, false
}

// LinkAt は、バイトの位置 off の文字を含むリンクを返す。リンクの上でなければ ok は false である。
func (l MarkdownLine) LinkAt(off int) (link MarkdownLink, ok bool) {
	for _, k := range l.Links {
		if k.Start <= off && off < k.End {
			return k, true
		}
	}
	return MarkdownLink{}, false
}

// markdownFormatter は、markdownParser が読んだブロックを受け取り、表示の行を足していく。
// markdownParser が呼ぶメソッド（open、marker、blank、code、rule、paragraph）は、nil なら何もしない（MarkdownText）。
type markdownFormatter struct {
	width int
	view  *MarkdownView
	// markers は、開いている引用とリストの項目（markdownParser.containers）ごとの、まだ出していないリストの記号（前の字下げを含む）である。
	markers []string
	// blankLast は、最後に足した行が空行（blank）かである。
	blankLast bool
	// anchors は、見出しの Anchor の、番号を付ける前の名前ごとの出てきた数である。
	anchors map[string]int
}

// open は、外側から depth 番目（0 から数える）の引用かリストの項目が始まることを受け取る。marker はリストの記号で、引用なら空である。
func (f *markdownFormatter) open(depth int, marker string) {
	if f != nil {
		f.markers = append(f.markers[:depth], marker)
	}
}

// marker は、まだ出していないリストの記号があれば、記号だけの行を足して true を返す（中身の無い項目と、コードの囲みで始まる項目）。
func (f *markdownFormatter) marker(containers []int, source int) bool {
	if f == nil || strings.Join(f.markers[:len(containers)], "") == "" {
		return false
	}
	f.emit(containers, source, 0, richText{}, false)
	return true
}

// blank は、空行を足す。空行が続くときと、文書の最初では足さない。
func (f *markdownFormatter) blank(containers []int, source int) {
	if f == nil || f.blankLast || len(f.view.Lines) == 0 {
		return
	}
	f.emit(containers, source, 0, richText{}, false)
	f.blankLast = true
}

// code は、コードの 1 行を足す。indent は s の前の字下げの列数（負なら 0 とみなす）である。
func (f *markdownFormatter) code(containers []int, source, indent int, s string) {
	if f == nil {
		return
	}
	s = expandTabs(strings.Repeat(" ", max(indent, 0)) + strings.TrimRightFunc(s, unicode.IsSpace))
	f.emit(containers, source, markdownCodeIndent, newRichText(s, StyleHelpCodeBlock), false)
}

// expandTabs は、s のタブ文字を、4 列ごとの位置までの空白に替える（CommonMark と同じ幅。markdownCursor.skip）。
func expandTabs(s string) string {
	var b strings.Builder
	col := 0
	for {
		text, rest, found := strings.Cut(s, "\t")
		b.WriteString(text)
		if !found {
			return b.String()
		}
		col += StringWidth(text, DefaultTabStop)
		n := 4 - col%4
		b.WriteString(strings.Repeat(" ", n))
		col += n
		s = rest
	}
}

// rule は、区切りの線を足す。
func (f *markdownFormatter) rule(containers []int, source int) {
	if f != nil {
		f.emit(containers, source, 0, newRichText(strings.Repeat(markdownRuleRune, f.room(containers)), ""), false)
	}
}

// paragraph は、段落か見出し（level が 1 以上）の行 para を受け取る。lines は文書の行である。
// 段落の行の並びから、HTML のコメントだけの行を除き、表を分け、残りの続く行ごとに、段落の中の記法を読む。
func (f *markdownFormatter) paragraph(containers []int, lines []string, para []markdownPiece, level int) {
	texts := make([]string, len(para))
	for i, q := range para {
		// 段落の中のタブ文字は空白と同じなので、幅がタブ幅の設定に依らないように空白にする。
		texts[i] = strings.TrimRightFunc(strings.ReplaceAll(lines[q.line][q.start:], "\t", " "), unicode.IsSpace)
	}
	if level > 0 {
		f.heading(containers, texts, para, level)
		return
	}
	start := 0
	text := func(end int) {
		if start < end {
			f.text(containers, parseInline(strings.Join(texts[start:end], "\n")), para[start:end])
		}
	}
	comments := commentEnds(texts)
	for i := 0; i < len(texts); {
		n := 0
		if strings.HasPrefix(texts[i], "<!--") && comments[i] > 0 {
			n = comments[i] - i
			text(i)
		} else if n = tableLines(texts[i:]); n > 0 {
			text(i)
			f.table(containers, texts[i:i+n], para[i:i+n])
		} else {
			i++
			continue
		}
		i += n
		start = i
	}
	text(len(texts))
}

// text は、段落の中の記法を読んだ t を、改行で分けて足す。t の行は para と同じ数である（parseInline は改行の数を変えない）。
func (f *markdownFormatter) text(containers []int, t richText, para []markdownPiece) {
	c := richCutter{t: t}
	start := 0
	for i, q := range para {
		end := len(t.text)
		if n := strings.IndexByte(t.text[start:], '\n'); n >= 0 && i < len(para)-1 {
			end = start + n
		}
		f.emit(containers, q.line, 0, c.cut(start, end), true)
		start = min(end+1, len(t.text))
	}
}

// markdownClosing は、# の見出しの終わりに書ける、閉じの # の並びである（CommonMark の closing sequence）。
var markdownClosing = regexp.MustCompile(`(^| )#+$`)

// heading は、段 level の見出しを足す。
func (f *markdownFormatter) heading(containers []int, texts []string, para []markdownPiece, level int) {
	if markdownHeading.MatchString(texts[0]) {
		s := strings.TrimSpace(strings.TrimLeft(texts[0], "#"))
		texts[0] = strings.TrimSpace(markdownClosing.ReplaceAllString(s, ""))
	}
	t := parseInline(strings.Join(texts, "\n"))
	if t.text == "" {
		return
	}
	plain := strings.ReplaceAll(t.text, "\n", " ")
	anchor := headingAnchor(plain)
	n := f.anchors[anchor]
	f.anchors[anchor]++
	if n > 0 {
		anchor += "-" + strconv.Itoa(n)
	}
	f.view.Headings = append(f.view.Headings, MarkdownHeading{Level: level, Text: plain, Anchor: anchor, Source: para[0].line})
	f.text(containers, t.styled(StyleHelpHeading), para)
}

// headingAnchor は、見出しの文字列 s を指すリンクの # より後の部分を、GitHub と同じ規則で作る。
// 小文字にし、空白を - に替え、文字と数字と _ と - のほかの記号を除く。
func headingAnchor(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == ' ':
			return '-'
		case r == '-', unicode.In(r, unicode.L, unicode.M, unicode.Nd, unicode.Pc):
			return r
		}
		return -1
	}, strings.ToLower(s))
}

// commentEnds は、段落の行ごとに、その行から HTML のコメントが始まるときの、コメントの終わりの次の行の番号を返す。
// コメントの後に本文が続くものと、段落の中で閉じないものは、本文を隠さないようにコメントとみなさず、0 にする。
// 始まりのたびに終わりを探すと、<!-- だけの行の並びで時間が長さの 2 乗で伸びるので、先に後ろから 1 回で求める（#768）。
func commentEnds(lines []string) []int {
	out := make([]int, len(lines))
	end := 0
	for i := len(lines) - 1; i >= 0; i-- {
		if n := strings.Index(lines[i], "-->"); n >= 0 {
			if end = 0; n+len("-->") == len(lines[i]) {
				end = i + 1
			}
		}
		out[i] = end
	}
	return out
}

// room は、引用とリストの項目 containers の中で、本文に使える列数を返す。
func (f *markdownFormatter) room(containers []int) int {
	n := 0
	for _, w := range containers {
		if w == markdownQuote {
			w = StringWidth(markdownQuoteBar, DefaultTabStop)
		}
		n += w
	}
	return f.width - min(n, f.width-markdownMinText)
}

// prefix は、引用とリストの項目 containers の中の行の頭に置く、引用の線、リストの記号、字下げを返す。first は最初の行、rest は続きの行の
// ものである。記号は 1 回だけ返す。indent は、その内側でさらに字下げする列数である。
func (f *markdownFormatter) prefix(containers []int, indent int) (first, rest string) {
	var a, b strings.Builder
	for i, w := range containers {
		if w == markdownQuote {
			a.WriteString(markdownQuoteBar)
			b.WriteString(markdownQuoteBar)
			continue
		}
		m := f.markers[i]
		f.markers[i] = ""
		a.WriteString(m)
		a.WriteString(strings.Repeat(" ", max(w-len(m), 0)))
		b.WriteString(strings.Repeat(" ", w))
	}
	pad := strings.Repeat(" ", indent)
	return f.clip(a.String() + pad), f.clip(b.String() + pad)
}

// clip は、行の頭 s を、本文に markdownMinText 列を残す長さまで左から削る。s の文字はどれも 1 列である。
func (f *markdownFormatter) clip(s string) string {
	over := StringWidth(s, DefaultTabStop) - (f.width - markdownMinText)
	for i := range s {
		if over <= 0 {
			return s[i:]
		}
		over--
	}
	return s
}

// emit は、文書の source 行目から作った t を、幅で折り返して表示の行に足す。wordBreak なら単語の切れ目で、偽なら文字の切れ目で折り返す。
func (f *markdownFormatter) emit(containers []int, source, indent int, t richText, wordBreak bool) {
	f.emitHanging(containers, source, indent, 0, t, wordBreak)
}

// emitHanging は、emit と同じく t を足し、折り返した続きの行を、最初の行よりさらに hang 列字下げする。
// 字下げは markdownMinText を割ってもそのまま付けるので、hang は小さい値（markdownMinText-6 以下。6 は <200b> の表記の幅）にする。
func (f *markdownFormatter) emitHanging(containers []int, source, indent, hang int, t richText, wordBreak bool) {
	first, rest := f.prefix(containers, indent)
	if f.view.rows[source] < 0 {
		f.view.rows[source] = len(f.view.Lines)
	}
	f.blankLast = false
	for i, row := range t.wrap(f.width-StringWidth(rest, DefaultTabStop), hang, wordBreak) {
		head := rest + strings.Repeat(" ", hang)
		if i == 0 {
			head = first
		}
		var b richBuilder
		b.plain(head)
		b.add(row)
		out := b.done()
		f.view.Lines = append(f.view.Lines, MarkdownLine{
			Text: strings.TrimRight(out.text, " "), Spans: out.spans, Links: out.links, Source: source,
		})
	}
}

// finish は、文書の最後の空行を除き、表示から外した行の Row を決める。
func (f *markdownFormatter) finish() {
	v := f.view
	if f.blankLast {
		v.Lines = v.Lines[:len(v.Lines)-1]
	}
	last := max(len(v.Lines)-1, 0)
	next := last
	for i := len(v.rows) - 1; i >= 0; i-- {
		if v.rows[i] >= 0 {
			next = min(v.rows[i], last)
		}
		v.rows[i] = next
	}
}

// markdownScheme は、URL の始まりのスキームである。1 文字のもの（C:\path）はスキームとみなさない。
var markdownScheme = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]+:`)

// newMarkdownLink は、行き先 target の種類を決めて、範囲の無い MarkdownLink を返す。
func newMarkdownLink(target string) MarkdownLink {
	if markdownScheme.MatchString(target) {
		return MarkdownLink{Kind: MarkdownLinkURL, Target: target}
	}
	path, fragment, _ := strings.Cut(target, "#")
	l := MarkdownLink{Kind: MarkdownLinkDocument, Target: target, Path: unescapePercent(path), Fragment: unescapePercent(fragment)}
	if path == "" {
		l.Kind = MarkdownLinkHeading
	}
	return l
}

// unescapePercent は、s のパーセントエンコーディングを解く。形が正しくなければ s のまま返す。
func unescapePercent(s string) string {
	if u, err := url.PathUnescape(s); err == nil {
		return u
	}
	return s
}
