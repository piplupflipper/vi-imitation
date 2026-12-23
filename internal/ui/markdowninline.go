package ui

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// 段落の中の記法（コード、強調、リンク、エスケープ、文字参照）を読み、記号を外した本文と、色とリンクの範囲にする処理（FR-458）。
// コードの範囲、エスケープ、文字参照の読み方は、ホバーの MarkdownText（markdowntext.go）と同じ関数を使う。
// 強調の組み合わせは、CommonMark の delimiter run の規則に従う（snake_case の _ は、語の中なので強調にならない）。

// richText は、色とリンクの範囲の付いた本文である。範囲の位置は text のバイトで、並びは MarkdownLine と同じである。
type richText struct {
	text  string
	spans []MarkdownSpan
	links []MarkdownLink
}

// newRichText は、全体に色 style を付けた本文を返す。style が空なら色を付けない。
func newRichText(s, style string) richText {
	t := richText{text: s}
	if style == "" {
		return t
	}
	return t.styled(style)
}

// styled は、全体に色 style を、今ある色の下に付けた本文を返す。
func (t richText) styled(style string) richText {
	if t.text != "" {
		t.spans = append([]MarkdownSpan{{End: len(t.text), Style: style}}, t.spans...)
	}
	return t
}

// richCutter は、richText を、前から順に切り出す。
//
// 切り出すたびに全部の範囲を見ると、行と範囲の多い段落で、時間が長さの 2 乗で伸びる（#768）。
// spans と links は Start の順に並ぶので、終わっていない範囲だけを open に残し、次の範囲は、始まりが切り出す所に入るまで見ない。
// 重なる範囲の数は色の名前の数で決まる（同じ強調の入れ子には範囲を足さない。inlineParser.build）ので、open は長くならない。
type richCutter struct {
	t    richText
	open []MarkdownSpan // 始まりを過ぎて、まだ終わっていない範囲。spans と同じ順
	span int            // 次に見る spans の添字
	link int            // 次に見る links の添字
}

// cut は、バイトの位置 from から to までの本文を、範囲を切り取って返す。from と to は、前の呼び出しの from と to 以上にする。
func (c *richCutter) cut(from, to int) richText {
	out := richText{text: c.t.text[from:to]}
	open := c.open[:0]
	for _, s := range c.open {
		if s.End > from {
			open = append(open, s)
		}
	}
	for ; c.span < len(c.t.spans) && c.t.spans[c.span].Start < to; c.span++ {
		if s := c.t.spans[c.span]; s.End > from {
			open = append(open, s)
		}
	}
	c.open = open
	for _, s := range open {
		if s.Start, s.End = max(s.Start, from)-from, min(s.End, to)-from; s.Start < s.End {
			out.spans = append(out.spans, s)
		}
	}
	for c.link < len(c.t.links) && c.t.links[c.link].End <= from {
		c.link++
	}
	for _, l := range c.t.links[c.link:] { // リンクは重ならないので、終わりの順にも並ぶ
		if l.Start >= to {
			break
		}
		if l.Start, l.End = max(l.Start, from)-from, min(l.End, to)-from; l.Start < l.End {
			out.links = append(out.links, l)
		}
	}
	return out
}

// wrap は、t を幅 width の行に分ける。wordBreak なら単語の切れ目と禁則で決めた位置（lineBreaker）で、偽なら文字の切れ目で分ける。
// 続きの行は、呼び出し側が頭に hang 列（width-2 以下）の字下げを置くので、その分だけ狭くする（返す行は字下げを含まない）。
// 行末の空白と、wordBreak のときの続きの行の頭の空白は除く。空の t は 1 行である。
func (t richText) wrap(width, hang int, wordBreak bool) []richText {
	s := t.text
	c := richCutter{t: t}
	var out []richText
	row := func(from, to int) {
		if wordBreak && len(out) > 0 {
			// 結合文字の付いた空白は残す（除くと、行頭の結合文字だけが残って幅が増える。nextGlyph）。
			trimmed := to - len(strings.TrimLeft(s[from:to], " "))
			if r, _ := utf8.DecodeRuneInString(s[trimmed:to]); trimmed > from && isComposing(r) {
				trimmed--
			}
			from = trimmed
		}
		if to = from + len(strings.TrimRight(s[from:to], " ")); from < to || len(out) == 0 {
			out = append(out, c.cut(from, to))
		}
	}
	w := wrapper{width: width, sbw: hang, rule: lineRule{wordBreak: wordBreak}}
	lb := w.breaker(0, s)
	p := wrapPos{}
	start, n := 0, 0
	for wk := w.rule.walk(0, s); wk.more(); {
		gl := w.next(&wk, p)
		if wordBreak {
			lb.fit(w, &p, gl, &wk)
		}
		// <200b> などの表記は、途中で分けられないので、収まらなければ全体を次の行へ送る。
		if p.x > w.rowStart(p.row) && p.x+gl.width > width {
			w.nextRow(&p)
		}
		if p.row > n {
			row(start, gl.off)
			start, n = gl.off, p.row
		}
		w.place(&p, gl)
	}
	row(start, len(s))
	return out
}

// richBuilder は、richText をつなげて 1 つにする。
type richBuilder struct {
	b     strings.Builder
	spans []MarkdownSpan
	links []MarkdownLink
}

// size は、つなげた本文のバイト数を返す。
func (b *richBuilder) size() int { return b.b.Len() }

// plain は、色の無い本文 s を後ろにつなげる。
func (b *richBuilder) plain(s string) { b.b.WriteString(s) }

// add は、t を後ろにつなげる。
func (b *richBuilder) add(t richText) {
	n := b.size()
	b.plain(t.text)
	for _, s := range t.spans {
		s.Start, s.End = s.Start+n, s.End+n
		b.spans = append(b.spans, s)
	}
	for _, l := range t.links {
		l.Start, l.End = l.Start+n, l.End+n
		b.links = append(b.links, l)
	}
}

// done は、つなげた本文を返す。
func (b *richBuilder) done() richText {
	return richText{text: b.b.String(), spans: b.spans, links: b.links}
}

// parseInline は、段落の本文 s の記法を読む。改行はそのまま残し、数を変えない。
func parseInline(s string) richText {
	p := inlineParser{src: s, last: lastBackticks(s)}
	p.brackets = p.matchBrackets()
	p.parse()
	return p.build()
}

// inlineToken は、読んだ本文の 1 切れか、強調の記号の並び（mark が 0 でない）である。
type inlineToken struct {
	rich richText
	// mark は強調の記号（* か _）、size は並ぶ数、left は、まだ強調に使っていない数である。
	mark       byte
	size, left int
	// canOpen と canClose は、強調を始められるか、終えられるかである。
	canOpen, canClose bool
	// opens と closes は、この並びで始まる強調と終わる強調の色で、記号の並びの内側（本文に近い側）から並べたものである。
	opens, closes []string
}

// inlineParser は、parseInline の状態である。
type inlineParser struct {
	src string
	// nested は、リンクの文字列の中を読んでいることである。中のリンクと URL は、リンクにしない。
	nested bool
	last   map[int]int // lastBackticks(src)
	// brackets は、対応する ] のある [ の位置から、] の位置への対応である。
	brackets map[int]int
	tokens   []inlineToken
	// looked は、pair が、組になるかを調べた始まりの数の合計である。時間は計る機械と負荷で揺れるので、テストはこの数が
	// 記号の並びの数に比例することを確かめる。整形には使わない。
	looked int
	// lit は、まだ tokens に入れていない、そのまま出す本文である。
	lit strings.Builder
}

// matchBrackets は、エスケープとコードの外の [ と ] の対応を返す。[ のたびに ] を探すと、[ の並ぶ本文で時間が長さの 2 乗になるので、先に 1 回で求める。
func (p *inlineParser) matchBrackets() map[int]int {
	out := map[int]int{}
	var open []int
	for i := 0; i < len(p.src); i++ {
		switch p.src[i] {
		case '\\':
			i++
		case '`':
			i += codeSpan(p.src, i, p.last) - 1
		case '[':
			open = append(open, i)
		case ']':
			if n := len(open); n > 0 {
				out[open[n-1]] = i
				open = open[:n-1]
			}
		}
	}
	return out
}

// parse は、src を先頭から読んで tokens に分ける。
func (p *inlineParser) parse() {
	s := p.src
	for i := 0; i < len(s); {
		n := 0
		switch s[i] {
		case '\\':
			if i+1 < len(s) && isASCIIPunct(s[i+1]) {
				p.lit.WriteByte(s[i+1])
				n = 2
			} else if i+1 < len(s) && s[i+1] == '\n' {
				n = 1 // 行の終わりの \ は改行の指定。改行は残すので \ だけを除く
			}
		case '`':
			n = p.code(i)
		case '&':
			if ref := markdownCharRef.FindString(s[i:]); ref != "" {
				p.lit.WriteString(strings.ReplaceAll(charRef(ref), "\t", " ")) // 表示の行にタブ文字を入れない（MarkdownLine.Text）
				n = len(ref)
			}
		case '!':
			if strings.HasPrefix(s[i+1:], "[") {
				if n = p.link(i + 1); n > 0 {
					n++
				}
			}
		case '[':
			if !p.nested {
				n = p.link(i)
			}
		case '<', 'h':
			n = p.autolink(i)
		case '*', '_':
			n = p.emphasis(i)
		}
		if n == 0 {
			p.lit.WriteByte(s[i])
			n = 1
		}
		i += n
	}
	p.flush()
}

// flush は、ためた本文を tokens に入れる。
func (p *inlineParser) flush() {
	if p.lit.Len() > 0 {
		p.tokens = append(p.tokens, inlineToken{rich: richText{text: p.lit.String()}})
		p.lit.Reset()
	}
}

// push は、本文 t を tokens に入れる。
func (p *inlineParser) push(t richText) {
	p.flush()
	p.tokens = append(p.tokens, inlineToken{rich: t})
}

// code は、位置 i の ` で始まるコードを読み、長さを返す。閉じの無い ` は、そのまま出す。
func (p *inlineParser) code(i int) int {
	_, open, _ := fenceRun(p.src[i:])
	n := codeSpan(p.src, i, p.last)
	if n == open {
		p.lit.WriteString(p.src[i : i+n])
		return n
	}
	s := p.src[i+open : i+n-open]
	// ` で始まるか終わるコードを書くために前後に 1 つずつ足した空白は、出さない（CommonMark と同じ）。
	if len(s) > 2 && s[0] == ' ' && s[len(s)-1] == ' ' && strings.Trim(s, " ") != "" {
		s = s[1 : len(s)-1]
	}
	p.push(newRichText(s, StyleHelpCode))
	return n
}

// link は、位置 i の [ で始まる [文字列](行き先) を読み、長さを返す。リンクでなければ 0 を返す。
func (p *inlineParser) link(i int) int {
	end, ok := p.brackets[i]
	if !ok || !strings.HasPrefix(p.src[end+1:], "(") {
		return 0
	}
	target, n := linkTarget(p.src[end+2:])
	if n == 0 {
		return 0
	}
	label := p.src[i+1 : end]
	inner := inlineParser{src: label, nested: true, last: lastBackticks(label)}
	if !p.nested {
		// 画像の入れ子は、リンクの中の 1 段だけを読む（それより深いものは、書いてあるまま出す）。
		inner.brackets = inner.matchBrackets()
	}
	inner.parse()
	p.pushLink(inner.build(), target)
	return end + 2 + n - i
}

// pushLink は、行き先 target へのリンクの文字列 t を tokens に入れる。リンクの中と、行き先が空のときは、文字列だけを入れる。
func (p *inlineParser) pushLink(t richText, target string) {
	if !p.nested && target != "" && t.text != "" {
		t = t.styled(StyleHelpLink)
		l := newMarkdownLink(target)
		l.End = len(t.text)
		t.links = []MarkdownLink{l}
	}
	p.push(t)
}

// markdownTarget は、リンクの ( の後ろの、< > で囲んだ行き先か、空白を含まない行き先と、題と、閉じの ) である。
// 行き先の中の ( ) は、1 段の対応したものだけを読む。改行を含むものはリンクとしない（段落の行の数を変えないため）。
var markdownTarget = regexp.MustCompile(`^ *(?:<([^<>\n]*)>|((?:\\[!-/:-@\[-` + "`" + `{-~]|[^\s()\\<]|\\|\([^\s()]*\))(?:\\[!-/:-@\[-` + "`" + `{-~]|[^\s()\\]|\\|\([^\s()]*\))*)?)(?: +(?:"[^"\n]*"|'[^'\n]*'|\([^()\n]*\)))? *\)`)

// linkTarget は、リンクの ( の後ろの s から、行き先と、閉じの ) までの長さを返す。リンクの形でなければ長さは 0 である。
func linkTarget(s string) (target string, n int) {
	m := markdownTarget.FindStringSubmatch(s)
	if m == nil {
		return "", 0
	}
	return unescapeInline(m[1] + m[2]), len(m[0])
}

var (
	// markdownAutolink は、< > で囲んだ URL である。<leader> や <パス> のような語と区別するため、決まったスキームだけを読む。
	markdownAutolink = regexp.MustCompile(`^<((?:https?://|mailto:)[^\s<>]+)>`)
	// markdownBareURL は、囲まずに書いた URL である。和文が続けて書かれるので、ASCII の文字だけを URL とする。
	markdownBareURL = regexp.MustCompile("^https?://[!-;=?-_a-~]+")
)

// autolink は、位置 i から始まる URL（< > で囲んだものか、囲まないもの）を読み、長さを返す。URL でなければ 0 を返す。
func (p *inlineParser) autolink(i int) int {
	s := p.src[i:]
	if m := markdownAutolink.FindStringSubmatch(s); m != nil {
		p.pushLink(richText{text: m[1]}, m[1])
		return len(m[0])
	}
	if i > 0 && isASCIIAlnum(p.src[i-1]) {
		return 0
	}
	u := markdownBareURL.FindString(s)
	// 文の終わりの記号と、URL の中に対応する ( の無い ) は、URL に含めない（GitHub と同じ）。
	// 1 文字除くたびに括弧を数え直さないように、閉じの余りの数を持つ（除く文字に ( は無い）。
	extra := strings.Count(u, ")") - strings.Count(u, "(")
	for u != "" {
		c := u[len(u)-1]
		if c == ')' && extra > 0 {
			extra--
		} else if !strings.ContainsRune("?!.,:;*_~'\"]", rune(c)) {
			break
		}
		u = u[:len(u)-1]
	}
	if _, host, _ := strings.Cut(u, "://"); host == "" {
		return 0
	}
	p.pushLink(richText{text: u}, u)
	return len(u)
}

// isASCIIAlnum は、c が ASCII の英数字かを返す。
func isASCIIAlnum(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z'
}

// emphasis は、位置 i から並ぶ * か _ を tokens に入れ、並ぶ数を返す。
func (p *inlineParser) emphasis(i int) int {
	s := p.src
	c := s[i]
	n := len(s[i:]) - len(strings.TrimLeft(s[i:], s[i:i+1]))
	before, _ := utf8.DecodeLastRuneInString(s[:i])
	after, _ := utf8.DecodeRuneInString(s[i+n:])
	beforeSpace, afterSpace := i == 0 || unicode.IsSpace(before), i+n == len(s) || unicode.IsSpace(after)
	beforePunct, afterPunct := isMarkdownPunct(before), isMarkdownPunct(after)
	left := !afterSpace && (!afterPunct || beforeSpace || beforePunct)
	right := !beforeSpace && (!beforePunct || afterSpace || afterPunct)
	t := inlineToken{mark: c, size: n, left: n, canOpen: left, canClose: right}
	if c == '_' {
		t.canOpen = left && (!right || beforePunct)
		t.canClose = right && (!left || afterPunct)
	}
	p.flush()
	p.tokens = append(p.tokens, t)
	return n
}

// isMarkdownPunct は、r が強調の規則での記号（Unicode の P と S）かを返す。
func isMarkdownPunct(r rune) bool { return unicode.IsPunct(r) || unicode.IsSymbol(r) }

// pair は、強調の記号の始まりと終わりを組にする（CommonMark の process emphasis）。
//
// 組になる始まりが見つからなかった終わりのたびに、前の始まりを全部見ると、組にならない記号の並ぶ本文で、時間が長さの 2 乗で伸びる（#768）。
// 始まりが終わり t と組になるか（opensFor）は、t については bottomKey だけで決まるので、見つからなかったときに、その bottomKey では
// t より前の始まりが組にならないことを bottom に覚え、次からは見ない（cmark 67e0430 の src/inlines.c の process_emphasis の openers_bottom と同じ）。
// 見つかったときに飛ばした始まりは open から除くので、調べる回数（looked）は、全体で記号の並びの数に比例する。
func (p *inlineParser) pair() {
	var open []int             // 組になっていない、強調を始められる記号の並びの添字
	var bottom [bottomKeys]int // bottomKey ごとの、これより前の添字の始まりが組にならないと分かっている添字
	for i := range p.tokens {
		t := &p.tokens[i]
		if t.mark == 0 {
			continue
		}
		for t.canClose && t.left > 0 {
			k := len(open) - 1
			key := t.bottomKey()
			for k >= 0 && open[k] >= bottom[key] {
				p.looked++
				if p.tokens[open[k]].opensFor(t) {
					break
				}
				k--
			}
			if k < 0 || open[k] < bottom[key] {
				bottom[key] = i
				break
			}
			o := &p.tokens[open[k]]
			n, style := 1, StyleHelpEmphasis
			if o.left >= 2 && t.left >= 2 {
				n, style = 2, StyleHelpStrong
			}
			o.opens, t.closes = append(o.opens, style), append(t.closes, style)
			o.left, t.left = o.left-n, t.left-n
			if open = open[:k+1]; o.left == 0 {
				open = open[:k]
			}
		}
		if t.canOpen && t.left > 0 {
			open = append(open, i)
		}
	}
}

// bottomKeys は、bottomKey の値の数である（記号の種類の 2 通り、始められるかの 2 通り、数を 3 で割った余りの 3 通り）。
const bottomKeys = 2 * 2 * 3

// bottomKey は、opensFor が、終わりの側の記号の並び（opensFor の t）について見るもの（記号の種類、始められるか、数を 3 で割った余り）を
// 1 つの数にする。この数が同じ並びは、同じ始まりと組になる。opensFor の条件を変えるときは、ここも合わせる。
func (o *inlineToken) bottomKey() int {
	key := o.size % 3
	if o.canOpen {
		key += 3
	}
	if o.mark == '_' {
		key += 6
	}
	return key
}

// opensFor は、記号の並び o で始まる強調を、並び t で終えられるかを返す。両側で始めも終わりもできる並びは、数の和が 3 の倍数だと
// 組にならない（CommonMark の rule of 3）。
func (o *inlineToken) opensFor(t *inlineToken) bool {
	if o.mark != t.mark {
		return false
	}
	return !o.canClose && !t.canOpen || (o.size+t.size)%3 != 0 || o.size%3 == 0 && t.size%3 == 0
}

// build は、強調の記号を組にし、tokens をつなげた本文を返す。組にならなかった記号は、そのまま出す。
// 同じ種類の強調の中の強調は、見え方を変えないので範囲を足さない。足すと、強調が深く入れ子になった本文で、折り返した行のそれぞれが
// 全部の段の範囲を持ち、時間が長さの 2 乗で伸びる。
func (p *inlineParser) build() richText {
	p.pair()
	var b richBuilder
	var open []int             // 開いている強調の、b.spans の添字。範囲を足さなかったものは -1
	nested := map[string]int{} // 開いている強調の、色の名前ごとの数
	for _, t := range p.tokens {
		for _, style := range t.closes {
			if n := open[len(open)-1]; n >= 0 {
				b.spans[n].End = b.size()
			}
			nested[style]--
			open = open[:len(open)-1]
		}
		if t.mark == 0 {
			b.add(t.rich)
			continue
		}
		b.plain(strings.Repeat(string(rune(t.mark)), t.left))
		for i := len(t.opens) - 1; i >= 0; i-- {
			style := t.opens[i]
			if nested[style]++; nested[style] > 1 {
				open = append(open, -1)
				continue
			}
			open = append(open, len(b.spans))
			b.spans = append(b.spans, MarkdownSpan{Start: b.size(), Style: style})
		}
	}
	return b.done()
}
