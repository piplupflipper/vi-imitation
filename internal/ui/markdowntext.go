package ui

import (
	"html"
	"regexp"
	"strings"
	"unicode"
)

// ホバー（popup/show）と補完の候補の説明の Markdown を、窓に出す本文にする処理（#151、#748。基本設計 6.7、6.3 の 2/2）。
//
// 言語サーバーは、説明文の記号をエスケープして返す（2026-12-22 に gopls v0.25.0、pyright 1.1.410、ty 0.0.39 の応答で確かめた）。
// 説明文の my_value は my\_value に、行の先頭の字下げは &nbsp; の並びになる（後者は pyright と ty）。コードの中はエスケープされない。
// このため、コードの外だけでエスケープと文字参照を解く。コードの範囲は、CommonMark のブロックの構造を行ごとに追って決める。
// 字下げの行は、リストの項目の続き（gopls は 4 つの空白で返す）とコードブロック（gopls はタブで返す）の両方があり、
// 開いているリストの項目の字下げの幅を引かないと見分けられないためである。
// 追うのは、引用、リストの項目、囲み、字下げのコード、見出し、区切りの線、段落である。HTML のブロックと表は段落として扱う。
// 記号だけの空の項目は、CommonMark では直後の空行で終わるが、ここでは終わらせず、その後の字下げの行を項目の続きとする。
// 引用とリストの項目の入れ子は、CommonMark には段数の上限が無いが、ここでは markdownMaxNest 段までとする。

// MarkdownText は、Markdown の本文 s を、窓に出す本文にして返す。
//
//   - コードの囲みの行（isFenceLine）を除き、囲みの中身の行は残す（#151）
//   - コードの外では、ASCII の記号の前のバックスラッシュを除き、; で終わる文字参照を文字に戻す（unescapeInline。#748）
//   - コード（囲みの中、字下げのコードブロック、インラインコード）は、そのまま残す。閉じの無い囲みは末尾まで囲みの中とする
//   - 強調や見出しなど、他の記法は整形しない
//
// 除く囲みの行は、囲みの開きと閉じの対応に依らない。4 つ以上の ` で開いた囲みの中の ``` の行も除くが、囲みの中のままとする。
func MarkdownText(s string) string {
	src := strings.Split(s, "\n")
	p := markdownParser{lines: append([]string(nil), src...)}
	for i := range src {
		p.line(i)
	}
	p.flush()
	out := src[:0:0]
	for i, l := range src {
		if !isFenceLine(l) {
			out = append(out, p.lines[i])
		}
	}
	return strings.Join(out, "\n")
}

// isFenceLine は、行 l がコードの囲みの行（行頭の 3 つまでの空白の後に ``` か ~~~ が続く行）かを返す。
func isFenceLine(l string) bool {
	t := strings.TrimLeft(l, " ")
	return len(l)-len(t) <= 3 && (strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~"))
}

// markdownQuote は、markdownParser.containers の中の引用を表す値である。リストの項目の幅は 2 以上なので重ならない。
const markdownQuote = 0

// markdownMaxNest は、引用とリストの項目を合わせた入れ子の段数の上限である（仮）。上限の段の中にある引用とリストの記号は、
// 新しい入れ子を開かず、段落の文として読む。段ごとに行の残りを読むので、記号が長く並ぶ本文で、時間が長さの 2 乗で伸びないようにする。
const markdownMaxNest = 20

// markdownParser は、MarkdownText と FormatMarkdown が行を順に読む間の状態である。
type markdownParser struct {
	// lines は、本文の行である。段落と見出しの行は、読み終えたときに、エスケープと文字参照を解いたものに替える（flush）。
	// out があれば替えない。
	lines []string
	// out は、読んだブロックを順に渡す先（FormatMarkdown。markdownlines.go）である。MarkdownText では nil で、渡さない。
	out *markdownFormatter
	// heading は、次の flush で終える段落が見出しなら、その段（1 から 6）で、見出しでなければ 0 である。out に渡すためだけに持つ。
	heading int
	// containers は、開いている引用（markdownQuote）と、リストの項目（中身の字下げの幅）を、外側から並べたものである。
	containers []int
	// para は、読んでいる段落の行である。インラインコードは行をまたぐので、段落の終わりまでためてから解く。
	para []markdownPiece
	// fence と fenceLen は、読んでいる囲みの文字と、開きの文字の数である。fenceLen が 0 なら囲みの外である。
	fence    byte
	fenceLen int
}

// markdownPiece は、段落の 1 行（lines の番号と、引用やリストの記号の後の、文の始まりのバイトの位置）である。
type markdownPiece struct{ line, start int }

// line は、i 行目を読む。
func (p *markdownParser) line(i int) {
	c := markdownCursor{text: p.lines[i], end: len(strings.TrimRightFunc(p.lines[i], unicode.IsSpace))}
	c.skip()
	matched := 0
	for matched < len(p.containers) && c.enter(p.containers[matched]) {
		matched++
	}
	if p.fenceLen > 0 {
		if matched == len(p.containers) {
			if ch, n, rest := fenceRun(c.rest()); c.indent() <= 3 && ch == p.fence && n >= p.fenceLen && strings.TrimSpace(rest) == "" {
				p.fenceLen = 0
			} else {
				p.out.code(p.containers, i, c.indent(), c.rest())
			}
			return
		}
		p.fenceLen = 0 // 囲みを含む引用かリストの項目が終わった
	}
	if c.blank() {
		p.closeTo(matched)
		p.out.blank(p.containers, i)
		return
	}
	// 新しく始まるブロックを、外側から順に開く。inPara は、この行が段落の続きになりうることである。
	inPara := len(p.para) > 0
	for c.indent() <= 3 {
		rest := c.rest()
		ch, n, info := fenceRun(rest)
		// 段落の直後の行にだけ効く規則（下線の見出しと、リストの始まりの制限）は、段落と同じ引用と項目の中にある行だけに当てる。
		after := inPara && matched == len(p.containers)
		switch {
		case rest[0] == '>' && matched < markdownMaxNest:
			p.closeTo(matched)
			p.containers = append(p.containers, markdownQuote)
			c.enter(markdownQuote)
			p.out.open(matched, "")
		case n >= 3 && (ch == '~' || !strings.Contains(info, "`")):
			p.closeTo(matched)
			p.fence, p.fenceLen = ch, n
			p.out.marker(p.containers, i)
			return
		case markdownHeading.MatchString(rest):
			p.closeTo(matched)
			p.para = append(p.para, markdownPiece{i, c.pos})
			p.heading = len(rest) - len(strings.TrimLeft(rest, "#"))
			p.flush()
			return
		case after && markdownUnderline.MatchString(rest):
			p.heading = 1
			if rest[0] == '-' {
				p.heading = 2
			}
			p.closeTo(matched)
			return
		case markdownRule.MatchString(rest):
			p.closeTo(matched)
			p.out.rule(p.containers, i)
			return
		default:
			marker := listMarker(rest, after)
			if marker == 0 || matched == markdownMaxNest {
				p.text(i, c.pos, matched, inPara)
				return
			}
			p.closeTo(matched)
			p.out.open(matched, strings.Repeat(" ", c.indent())+rest[:marker])
			p.containers = append(p.containers, c.enterItem(marker))
		}
		matched++
		inPara = false
		if c.blank() {
			if !p.out.marker(p.containers, i) {
				p.out.blank(p.containers, i)
			}
			return
		}
	}
	if inPara {
		p.text(i, c.pos, matched, inPara) // 字下げのコードブロックは、段落を中断しない
		return
	}
	p.closeTo(matched)
	p.out.code(p.containers, i, c.indent()-4, c.rest())
}

// text は、i 行目のバイトの位置 start からを、段落の行として加える。段落の続き（inPara）なら、引用やリストの項目の字下げが
// 足りなくても、その中の段落の続きとする（CommonMark の lazy continuation line）。
func (p *markdownParser) text(i, start, matched int, inPara bool) {
	if !inPara {
		p.closeTo(matched)
	}
	p.para = append(p.para, markdownPiece{i, start})
}

// closeTo は、読んでいる段落を終え、外側から n 個より内側の引用とリストの項目を閉じる。
func (p *markdownParser) closeTo(n int) {
	p.flush()
	p.containers = p.containers[:n]
}

// flush は、読んでいる段落を終え、その行のエスケープと文字参照を解く。out があれば、解かずに段落を渡す。
func (p *markdownParser) flush() {
	if len(p.para) == 0 {
		return
	}
	if p.out != nil {
		p.out.paragraph(p.containers, p.lines, p.para, p.heading)
		p.para, p.heading = p.para[:0], 0
		return
	}
	texts := make([]string, len(p.para))
	for i, q := range p.para {
		texts[i] = p.lines[q.line][q.start:]
	}
	// unescapeInline は改行を増やしも減らしもしないので、行の数は変わらない。
	for i, t := range strings.Split(unescapeInline(strings.Join(texts, "\n")), "\n") {
		q := p.para[i]
		p.lines[q.line] = p.lines[q.line][:q.start] + t
	}
	p.para = p.para[:0]
}

// markdownCursor は、1 行の中の読む位置である。
type markdownCursor struct {
	text string
	// end は、text の末尾の空白を除いた長さである（blank が、呼ばれるたびに残りを読み直さないため）。
	end int
	// pos と col は、次の空白でない文字のバイトの位置と列（タブ文字は 4 列ごと）である。
	pos, col int
	// start は、入っている引用とリストの項目の、中身の始まりの列である。
	start int
}

// skip は、空白とタブ文字を読み飛ばす。
func (c *markdownCursor) skip() {
	for ; c.pos < len(c.text); c.pos++ {
		switch c.text[c.pos] {
		case ' ':
			c.col++
		case '\t':
			c.col += 4 - c.col%4
		default:
			return
		}
	}
}

// rest は、次の空白でない文字からの残りを返す。
func (c *markdownCursor) rest() string { return c.text[c.pos:] }

// blank は、残りが空白だけかを返す。
func (c *markdownCursor) blank() bool { return c.pos >= c.end }

// indent は、入っている引用とリストの項目の中での、字下げの列数を返す。
func (c *markdownCursor) indent() int { return c.col - c.start }

// enter は、この行が、開いている引用かリストの項目 container の中にあれば、その中身の始まりへ進めて true を返す。
func (c *markdownCursor) enter(container int) bool {
	if container != markdownQuote {
		if !c.blank() && c.indent() < container {
			return false
		}
		c.start += container
		return true
	}
	if c.blank() || c.indent() > 3 || c.text[c.pos] != '>' {
		return false
	}
	c.pos++
	c.col++
	c.start = c.col
	if r := c.rest(); r != "" && (r[0] == ' ' || r[0] == '\t') {
		c.start++
	}
	c.skip()
	return true
}

// enterItem は、長さ marker のリストの記号の後の、項目の中身の始まりへ進め、項目の幅（中身の字下げの列数）を返す。
// 記号の後の空白が 5 列以上なら、中身は字下げのコードブロックで始まるので、幅に数える空白は 1 列だけである。
func (c *markdownCursor) enterItem(marker int) int {
	width := c.indent() + marker
	c.pos += marker
	c.col += marker
	end := c.col
	c.skip()
	if gap := c.col - end; !c.blank() && gap <= 4 {
		width += gap
	} else {
		width++
	}
	c.start += width
	return width
}

var (
	// markdownHeading、markdownUnderline、markdownRule は、# の見出し、段落を見出しにする下線、区切りの線の行である。
	markdownHeading   = regexp.MustCompile(`^#{1,6}([ \t\r]|$)`)
	markdownUnderline = regexp.MustCompile(`^(=+|-+)[ \t\r]*$`)
	markdownRule      = regexp.MustCompile(`^((\*[ \t]*){3,}|(-[ \t]*){3,}|(_[ \t]*){3,})\r?$`)
	// markdownItem は、リストの項目の始まりである。
	markdownItem = regexp.MustCompile(`^([-+*]|([0-9]{1,9})[.)])([ \t\r]|$)`)
	// markdownCharRef は、; で終わる文字参照である（桁数の上限は CommonMark と同じ）。
	markdownCharRef = regexp.MustCompile(`^&(#[0-9]{1,7}|#[xX][0-9a-fA-F]{1,6}|[A-Za-z][A-Za-z0-9]*);`)
)

// listMarker は、s がリストの項目で始まれば、その記号の長さを返す（始まらなければ 0）。
// 段落の直後の行（after）では、CommonMark と同じく、中身が空の項目と、1 でない番号の項目は始まらない。
func listMarker(s string, after bool) int {
	m := markdownItem.FindStringSubmatch(s)
	if m == nil {
		return 0
	}
	if after && (strings.TrimSpace(s[len(m[1]):]) == "" || m[2] != "" && strings.TrimLeft(m[2], "0") != "1") {
		return 0
	}
	return len(m[1])
}

// fenceRun は、s の先頭に並ぶ ` か ~ の文字と数と、その後の残りを返す。どちらでもなければ数は 0 である。
func fenceRun(s string) (ch byte, n int, rest string) {
	if s == "" || s[0] != '`' && s[0] != '~' {
		return 0, 0, s
	}
	rest = strings.TrimLeft(s, s[:1])
	return s[0], len(s) - len(rest), rest
}

// unescapeInline は、段落か見出しの文 s の、インラインコードの外にあるエスケープと文字参照を、1 回の走査で解く（#748）。
//
//   - ASCII の記号の前のバックスラッシュを除く。記号でない文字の前のもの（C:\path）は残す
//   - ; で終わる文字参照を文字に戻す（charRef）。解いた結果をもう一度は解かない（\&lt; は &lt; になる）
//   - インラインコード（同じ数の ` で囲んだ範囲。行をまたぐ）はそのまま残す。閉じの無い ` は普通の文字とする
func unescapeInline(s string) string {
	if !strings.ContainsAny(s, `\&`) {
		return s
	}
	last := lastBackticks(s)
	var b strings.Builder
	for i := 0; i < len(s); {
		n := 1
		switch s[i] {
		case '`':
			n = codeSpan(s, i, last)
		case '\\':
			if i+1 < len(s) && isASCIIPunct(s[i+1]) {
				b.WriteByte(s[i+1])
				i += 2
				continue
			}
		case '&':
			if ref := markdownCharRef.FindString(s[i:]); ref != "" {
				b.WriteString(charRef(ref))
				i += len(ref)
				continue
			}
		}
		b.WriteString(s[i : i+n])
		i += n
	}
	return b.String()
}

// lastBackticks は、s の中の ` の並びの、数ごとの最後の位置を返す。codeSpan が、閉じの無い開きのたびに s の末尾まで探さないために使う。
func lastBackticks(s string) map[int]int {
	last := map[int]int{}
	for i := 0; ; {
		j := strings.IndexByte(s[i:], '`')
		if j < 0 {
			return last
		}
		i += j
		_, n, _ := fenceRun(s[i:])
		last[n] = i
		i += n
	}
}

// codeSpan は、s の位置 i の ` で始まるインラインコードの長さを返す。閉じが無ければ、i から並ぶ ` の数を返す。
// last は lastBackticks(s) である。閉じのあるときだけ探し、探した範囲はインラインコードとして読み終えるので、全体で s を 1 回読む手間で済む。
func codeSpan(s string, i int, last map[int]int) int {
	_, open, rest := fenceRun(s[i:])
	if last[open] <= i {
		return open
	}
	for {
		var n int
		_, n, rest = fenceRun(rest[strings.IndexByte(rest, '`'):])
		if n == open {
			return len(s) - i - len(rest)
		}
	}
}

// charRef は、; で終わる文字参照 ref の文字を返す。知らない名前は ref のまま返す。
// 改行しない空白（&nbsp;）は、窓の幅で折り返せるように普通の空白にする。改行の文字（&#10;）は、行の数を変えないように空白にする。
func charRef(ref string) string {
	s := html.UnescapeString(ref)
	// html.UnescapeString は ; の無い名前も解くので、&notit; は ¬it; になる。名前の全体に当たらなかったものは、最後に ; が残る。
	if ref[1] != '#' && ref != "&semi;" && strings.HasSuffix(s, ";") {
		return ref
	}
	switch s {
	case "\u00a0", "\n", "\r":
		return " "
	}
	return s
}

// isASCIIPunct は、c が ASCII の記号（CommonMark のバックスラッシュのエスケープの対象）かを返す。
func isASCIIPunct(c byte) bool {
	return c >= '!' && c <= '/' || c >= ':' && c <= '@' || c >= '[' && c <= '`' || c >= '{' && c <= '~'
}
