package target

import (
	"iter"
	"slices"
	"strings"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
)

// HTML のタグの囲み（囲みの文字の t と T。FR-491、基本設計 4.8 の「タグ」）の探し方。
//
// vim-sandwich は Vim の it と at（:help tag-blocks）を呼んで探す。ここでは、同じ範囲になるように、次の規則で自前で探す。
//
//   - 開始タグは、< のすぐ後に名前（ASCII の英字で始まり、英数字と - _ . : が続く）があり、その後が空白、行末、/>、>、<?、<% のどれかで、
//     > で終わるもの、終了タグは </名前> （> の前に空白と改行を置ける）である。どちらも行をまたげる。a < b や a<b)、<https://…> はタグではない
//   - 属性の値（= の後の "…" と '…'）と、{…}（JSX とテンプレート）、<?…?>（PHP）、<%…%>（ERB など）の中の > と < は、タグの終わりにも
//     始まりにもしない
//   - 名前の大文字と小文字は区別しない。同じ名前のタグだけで入れ子を数える
//   - 名前がそこで終わっているのに、> までを読み取れない開始タグ（属性の並びの中の <、閉じていない引用符や {。attributes）は、
//     タグなのか、文中の「<b && c」のような式なのかが分からない。入れ子の数が決まらないので、間に同じ名前の読み取れない開始タグが
//     ある組は選ばない。無いものとして数えると、外側の開始タグと内側の終了タグを組にしてしまう
//   - 終了タグの無い開始タグ（<br>、<img …>、閉じ忘れ）と、<br/> の形のタグと、開始タグの無い終了タグは、無いものとして外側を探す
//   - コメント（<!-- … -->）の中のタグは、カーソルが同じコメントの中にあるときだけ、そのコメントの中どうしで組にする
//
// ファイルの種類は見ないので、Markdown のコードの囲みの中のタグも、ふつうのタグとして数える。

// tagToken は、本文の中の、タグかコメント 1 つである。
type tagToken struct {
	// name は、小文字にした名前である。コメントでは空である。
	name string
	kind tagKind
	// whole は < から > までの、label は名前の範囲である。読み取れない開始タグ（tagBroken）の whole は、< の位置の空の範囲である。
	whole, label buffer.Range
	// inner は、開始タグの属性の {…} のうち、tagScanner.at を含むものの中である。無ければ nil である。
	inner *buffer.Range
}

// tagKind は、tagToken の種類である。
type tagKind int

const (
	tagNone    tagKind = iota // タグではない
	tagComment                // コメント
	tagOpen                   // 開始タグ
	tagClosing                // 終了タグ
	tagEmpty                  // <br/> の形のタグ
	tagBroken                 // 名前がそこで終わっているのに、> までを読み取れない開始タグ
)

// TagNames は、タグの囲みの、開始タグと終了タグの中の名前の範囲である。srtt が、属性を残して名前だけを替えるのに使う。
type TagNames struct{ Open, Close buffer.Range }

// tagPair は、対応する開始タグと終了タグである。
type tagPair struct{ open, closing tagToken }

// surround は、囲みとしての範囲を返す。
func (p tagPair) surround() SurroundPair {
	return SurroundPair{Open: p.open.whole, Close: p.closing.whole, Tag: &TagNames{Open: p.open.label, Close: p.closing.label}}
}

// maxTagWaste は、読み取れないと分かるまでに読んだバイト数の合計の上限である。超えたら、属性の値、{…}、<?…?>、<%…%> のある開始タグを、
// 中を読まずに読み取れないものとして扱う（tagBroken）。閉じの無い { や引用符が並ぶ大きい本文で、< ごとに本文の終わりまで読むことを防ぐ。
const maxTagWaste = 1 << 20

// tagScanner は、本文の範囲から、タグとコメントを先頭から順に取り出す。
type tagScanner struct {
	b       *buffer.Buffer
	pos, to buffer.Position // 次に読む位置と、範囲の終わり
	// at は、囲みを探す位置である。開始タグの属性の {…} が at を含めば、tagToken.inner に入れる。
	at buffer.Position
	// noCommentEnd は、この先に --> が無いことが分かっているかである。
	noCommentEnd bool
	// waste は、読み取れないと分かるまでに、あと何バイトを読んでよいかである（初めは maxTagWaste）。
	waste int
	// read は、タグとコメントの中として読んだバイト数の合計である。
	read int
	// missing は、引用符ごとに、その位置から行末までに、\ で逃がしていない同じ引用符が無いと分かっている位置を持つ
	// （{…} の中の文字列。skipString）。同じ閉じを何度も探して、読む量が本文の大きさの 2 乗になることを防ぐ。
	missing map[byte]buffer.Position
}

// newTagScanner は、範囲 r を先頭から読む tagScanner を返す。
func newTagScanner(b *buffer.Buffer, r buffer.Range) *tagScanner {
	return &tagScanner{b: b, pos: r.Start, to: r.End, waste: maxTagWaste, missing: map[byte]buffer.Position{}}
}

// text は、行 l の、範囲の終わりまでのテキストを返す。
func (s *tagScanner) text(l int) string {
	line := s.b.Line(l)
	if l == s.to.Line {
		return line[:s.to.Byte]
	}
	return line
}

// next は、次のタグ（読み取れない開始タグを含む）かコメントを返す。範囲の終わりまでに無ければ、ok は false である。
// 読み取れない開始タグの後は、その < のすぐ後から読み直す。
func (s *tagScanner) next() (t tagToken, ok bool) {
	for {
		line := s.text(s.pos.Line)
		i := strings.IndexByte(line[s.pos.Byte:], '<')
		if i < 0 {
			if s.pos.Line >= s.to.Line {
				return tagToken{}, false
			}
			s.pos = buffer.Position{Line: s.pos.Line + 1}
			continue
		}
		start := buffer.Position{Line: s.pos.Line, Byte: s.pos.Byte + i}
		if strings.HasPrefix(line[start.Byte:], "<!--") && !s.noCommentEnd {
			if end, ok := s.commentEnd(buffer.Position{Line: start.Line, Byte: start.Byte + len("<!--")}); ok {
				s.pos = end
				return tagToken{kind: tagComment, whole: buffer.Range{Start: start, End: end}}, true
			}
			s.noCommentEnd = true
		}
		s.pos = buffer.Position{Line: start.Line, Byte: start.Byte + 1}
		switch t := s.tag(start); t.kind {
		case tagNone:
		case tagBroken:
			return t, true
		case tagComment, tagOpen, tagClosing, tagEmpty:
			s.pos = t.whole.End
			return t, true
		}
	}
}

// commentEnd は、位置 p から後ろの最初の --> の直後の位置を返す。
func (s *tagScanner) commentEnd(p buffer.Position) (buffer.Position, bool) {
	for ; p.Line <= s.to.Line; p = (buffer.Position{Line: p.Line + 1}) {
		rest := s.text(p.Line)[p.Byte:]
		if i := strings.Index(rest, "-->"); i >= 0 {
			s.read += i
			return buffer.Position{Line: p.Line, Byte: p.Byte + i + len("-->")}, true
		}
		s.read += len(rest) + 1
	}
	return buffer.Position{}, false
}

// tag は、start の < から始まるタグを読む。タグでなければ、kind は tagNone である。
func (s *tagScanner) tag(start buffer.Position) tagToken {
	line := s.text(start.Line)
	i := start.Byte + 1
	closing := i < len(line) && line[i] == '/'
	if closing {
		i++
	}
	n := tagNameLen(line[i:])
	if n == 0 {
		return tagToken{}
	}
	t := tagToken{name: strings.ToLower(line[i : i+n]), label: textRange(start.Line, i, n), whole: buffer.Range{Start: start, End: start}}
	r := tagReader{s: s, line: start.Line, text: line, i: i + n}
	if closing {
		t.kind = r.closingEnd()
	} else {
		t.kind = r.attributes()
	}
	s.read += r.read
	if t.kind == tagNone || t.kind == tagBroken {
		s.waste -= r.read
		return t
	}
	t.whole.End = buffer.Position{Line: r.line, Byte: r.i}
	t.inner = r.inner
	return t
}

// IsTagName は、s の全体が、タグとして探せる名前（ASCII の英字で始まり、英数字と - _ . : が続く）かを返す。
func IsTagName(s string) bool { return s != "" && tagNameLen(s) == len(s) }

// tagNameLen は、s の先頭にあるタグの名前の長さを返す。無ければ 0 である。
func tagNameLen(s string) int {
	n := 0
	for ; n < len(s); n++ {
		c := s[n]
		letter := 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z'
		if !letter && (n == 0 || (c < '0' || '9' < c) && strings.IndexByte("-_.:", c) < 0) {
			break
		}
	}
	return n
}

// tagReader は、タグの名前の後を、行をまたいで 1 バイトずつ読む。
type tagReader struct {
	s    *tagScanner
	line int
	text string // 行 line のテキスト
	i    int    // 次に読む位置
	read int
	// inner は、属性の {…} のうち、tagScanner.at を含むものの中である（tagToken.inner）。
	inner *buffer.Range
}

// next は、次のバイトを返す。行の終わりでは '\n' を返して次の行へ移る。範囲の終わりでは ok が false である。
func (r *tagReader) next() (c byte, ok bool) {
	r.read++
	if r.i < len(r.text) {
		r.i++
		return r.text[r.i-1], true
	}
	if !r.nextLine() {
		return 0, false
	}
	return '\n', true
}

func (r *tagReader) nextLine() bool {
	if r.line >= r.s.to.Line {
		return false
	}
	r.line++
	r.text, r.i = r.s.text(r.line), 0
	return true
}

func tagSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' }

// closingEnd は、終了タグの名前の後を > まで読む。空白と改行のほかがあれば、タグではない。
func (r *tagReader) closingEnd() tagKind {
	for {
		c, ok := r.next()
		switch {
		case ok && c == '>':
			return tagClosing
		case !ok || !tagSpace(c):
			return tagNone
		}
	}
}

// attributes は、開始タグの名前の後を > まで読み、種類（tagOpen、tagEmpty、tagBroken、tagNone）を返す。
//
// 引用符の値と {…} を閉じた直後は、空白、行末、/、>、{、<?、<% だけを認め、ほかの文字が続けば tagBroken にする。
// 閉じていない引用符や { が、後ろの別の引用符や } と対になると、離れた > までを 1 つの開始タグと読み、間の本文ごと消してしまう。
// その多くは、対になった文字の直後が属性の区切りでない（title="a>word</div><p class="q"> の 2 つ目の " の後の q）ので、ここで分かる。
// 後ろの値が、続けてよい文字で始まるとき（href="/a"）は、skipQuoted が見分ける。
func (r *tagReader) attributes() tagKind {
	switch c, ok := r.next(); {
	case !ok, tagSpace(c):
		// 名前はここで終わっている。この後で > までを読み取れなければ、tagBroken である。
	case c == '<' && r.templateEnd(c) != "":
		// <div<?= $a ?>> は、名前のすぐ後に <?…?> を書いた開始タグである。
		if !r.skipTemplate(c) {
			return tagBroken
		}
	case c == '>':
		return tagOpen
	case c == '/':
		// 名前のすぐ後の / は、/> だけを認める（<https://…> をタグとして読まない）。<br/> は組にならないので、囲みを探すだけなら
		// 読まなくても同じだが、選択の両端がタグかを見るとき（TagsAtEdges）に要る。
		if c, ok := r.next(); ok && c == '>' {
			return tagEmpty
		}
		return tagNone
	default:
		return tagNone // <a) など。名前がここで終わっていない
	}
	var (
		equal bool // 直前（空白を除く）が = か
		value bool // 引用符の無い値の中か
		slash bool // 直前が、値の中でない / か
	)
	for closed := false; ; { // closed は、引用符の値か {…} を閉じた直後か
		c, ok := r.next()
		after := closed
		closed = false
		switch {
		case !ok:
			return tagBroken
		case after && !tagSpace(c) && strings.IndexByte("/>{<", c) < 0:
			return tagBroken
		case c == '<':
			if !r.skipTemplate(c) {
				return tagBroken
			}
			equal, value, slash = false, value || equal, false
		case c == '>':
			if slash {
				return tagEmpty
			}
			return tagOpen
		case tagSpace(c):
			value, slash = false, false
		case value:
		case equal && (c == '"' || c == '\''):
			if !r.skipQuoted(c) {
				return tagBroken
			}
			equal, slash, closed = false, false, true
		case c == '{':
			start := buffer.Position{Line: r.line, Byte: r.i}
			if !r.skipBraces() {
				return tagBroken
			}
			if end := (buffer.Position{Line: r.line, Byte: r.i - 1}); !r.s.at.Less(start) && r.s.at.Less(end) {
				r.inner = &buffer.Range{Start: start, End: end}
			}
			equal, slash, closed = false, false, true
		case equal:
			equal, value = false, true
		default:
			equal, slash = c == '=', c == '/'
		}
	}
}

// templateEnd は、読んだばかりの文字 c（< か {）と次の文字が、テンプレートの始まり（<?、<%、{%、{{）なら、閉じの文字列を返す。
// そうでなければ空を返す。
func (r *tagReader) templateEnd(c byte) string {
	if r.i >= len(r.text) {
		return ""
	}
	switch string(c) + r.text[r.i:r.i+1] {
	case "<?":
		return "?>"
	case "<%":
		return "%>"
	case "{%":
		return "%}"
	case "{{":
		return "}}"
	}
	return ""
}

// skipTemplate は、読んだばかりの c がテンプレートの始まりなら（templateEnd）、閉じの直後まで進む。始まりでないか、閉じが無ければ、
// 進まずに false を返す。
//
// 閉じより先に、同じ始まりの記号か </ が出たら、閉じていないとみなす。文字として書いた {{（title="{{"）が、後ろの別の {{ x }} の
// 閉じと対になって、間の本文ごと読み飛ばすことを防ぐ。次の同じ記号で止まるので、同じ所を何度も読むこともない。
func (r *tagReader) skipTemplate(c byte) bool {
	end := r.templateEnd(c)
	if end == "" {
		return false
	}
	start := string(c) + r.text[r.i:r.i+1]
	back := *r
	r.i++
	for r.s.waste >= 0 {
		for ; r.i < len(r.text); r.i++ {
			rest := r.text[r.i:]
			if strings.HasPrefix(rest, end) {
				r.i += len(end)
				r.read += len(end)
				return true
			}
			if strings.HasPrefix(rest, start) || strings.HasPrefix(rest, "</") {
				r.line, r.text, r.i = back.line, back.text, back.i
				return false
			}
			r.read++
		}
		r.read++
		if !r.nextLine() {
			break
		}
	}
	r.line, r.text, r.i = back.line, back.text, back.i
	return false
}

// skipQuoted は、閉じの引用符 q の直後まで進む。無ければ false を返す。値の中の、閉じている <?…?>、<%…%>、{%…%}、{{…}} は、
// 中に同じ引用符があっても読み飛ばす（class="<?php echo "a"; ?>"、href="{% url "home" %}"）。閉じていなければ、ただの文字とする。
//
// 値が > を含み、閉じの直前（空白と改行を除く）が = のときも、false を返す。閉じ忘れた引用符が、後ろの属性の始まりの引用符と対になると、
// 自分のタグの > と、後ろの属性の = を含んで、必ずこの形になる（title="a>word</div><a href="/p">）。
func (r *tagReader) skipQuoted(q byte) bool {
	var (
		angle bool // 値に > があったか
		last  byte // 値の、空白と改行を除く最後の文字
	)
	value := func(text string) {
		angle = angle || strings.IndexByte(text, '>') >= 0
		if text = strings.TrimRight(text, " \t"); text != "" {
			last = text[len(text)-1]
		}
	}
	for r.s.waste >= 0 {
		rest := r.text[r.i:]
		n := strings.IndexAny(rest, string(q)+"<{")
		if n < 0 {
			value(rest)
			r.read += len(rest) + 1
			if !r.nextLine() {
				return false
			}
			continue
		}
		value(rest[:n])
		r.i += n + 1
		r.read += n + 1
		if rest[n] == q {
			return !angle || last != '='
		}
		last = rest[n]
		r.skipTemplate(rest[n])
	}
	return false
}

// skipString は、{…} の中で、読んだばかりの引用符 q の文字列を読み飛ばす。同じ行に閉じ（\ で逃がしていない q）が無ければ、
// 引用符をただの文字とし、進まない（{/* don't */}）。
//
// 閉じが無かった位置より後ろの q は、どれも \ で逃がしたものなので、そこから探しても閉じは無い（missing）。
func (r *tagReader) skipString(q byte) {
	from := buffer.Position{Line: r.line, Byte: r.i}
	if p, ok := r.s.missing[q]; ok && p.Line == from.Line && p.Byte <= from.Byte {
		return
	}
	for i := r.i; i < len(r.text); i++ {
		switch r.text[i] {
		case '\\':
			i++
		case q:
			r.read += i + 1 - r.i
			r.i = i + 1
			return
		}
	}
	r.read += len(r.text) - r.i
	r.s.missing[q] = from
}

// skipBraces は、読んだばかりの { に対応する } の直後まで進む。無ければ false を返す。
// 中の "…"、'…'、`…` は読み飛ばし、その中の { と } を数えない（skipString）。
func (r *tagReader) skipBraces() bool {
	for depth := 1; r.s.waste >= 0; {
		c, ok := r.next()
		switch {
		case !ok:
			return false
		case c == '{':
			depth++
		case c == '}':
			if depth--; depth == 0 {
				return true
			}
		case c == '"' || c == '\'' || c == '`':
			r.skipString(c)
		}
	}
	return false
}

// enclosingTags は、位置 at を含むタグの組を、範囲 r の中から、内側（開始タグが at に近いもの）から順に返す。
// at が開始タグか終了タグの上にあれば、その組も at を含む。
//
// 範囲を先頭から 1 回だけ読む。at より前では、名前ごとに閉じていない開始タグを覚え、at より後ろでは、名前ごとに対応する開始タグの無い
// 終了タグを、要る分だけ読む。このため、相手の無いタグがいくつあっても、読む量は範囲の大きさに比例する。
//
// at が、コメントか、開始タグの属性の {…}（JSX の fallback={<b>x</b>} など）の中にあれば、先に、その中どうしの組を返す。
//
// 読み取れない開始タグ（tagBroken）があるときは、決められない組を返さない。
//
//   - 間に同じ名前の読み取れない開始タグがある組と、その外側の同じ名前の組は返さない
//   - at より前に、閉じていない読み取れない開始タグがあり、対応する終了タグが at より後ろにあれば、at はその要素の中にある。
//     それより前に始まる組は、名前が違っても返さない。中の要素でなく、外側の別の要素に働くことを防ぐためである。
//     対応する終了タグが無ければ、文中の「<b && c」のような、タグでないものとみなす
//
// req: FR-491
func enclosingTags(b *buffer.Buffer, at buffer.Position, r buffer.Range) iter.Seq[tagPair] {
	return func(yield func(tagPair) bool) { visitEnclosingTags(b, at, r, yield) }
}

// openTag は、at より前の、閉じていない開始タグ 1 つである。
type openTag struct {
	tagToken
	// depth は、同じ名前の、これより後ろにある、組にする開始タグの数である。at より後ろの、対応する開始タグの無い終了タグのうち、
	// depth 番目（0 から）が、これの終了タグである。読み取れない開始タグでは、間に挟まる、組にしない開始タグ（dirty）を数えない。
	// その分の終了タグがどちらのものかは決められないので、読み取れない要素の中にあるとみなす側に倒す。
	depth int
}

// visitEnclosingTags は、enclosingTags の組を yield に渡す。外側を探すのをやめるとき（yield が false を返したか、at が読み取れない
// 開始タグの要素の中にあるとき）に false を返す。
func visitEnclosingTags(b *buffer.Buffer, at buffer.Position, r buffer.Range, yield func(tagPair) bool) bool {
	s := newTagScanner(b, r)
	s.at = at
	// opens は、閉じていない開始タグ（読み取れないものを含む）を、名前ごとに先頭から並べたものである。そのうち始めの dirty 個は、
	// 後ろに同じ名前の読み取れない開始タグが出たので、組にしない。
	opens, dirty := map[string][]tagToken{}, map[string]int{}
	t, ok := s.next()
	for ; ok; t, ok = s.next() {
		if at.Less(t.whole.Start) || t.kind == tagClosing && at.Less(t.whole.End) {
			break // at より後ろのタグ。at の上の終了タグも、ここから数える
		}
		if t.kind == tagComment && at.Less(t.whole.End) {
			in := buffer.Range{Start: t.whole.Start, End: t.whole.End}
			in.Start.Byte += len("<!--")
			in.End.Byte -= len("-->")
			t.inner = &in
		}
		if t.inner != nil && !visitEnclosingTags(b, at, *t.inner, yield) {
			return false
		}
		switch t.kind {
		case tagNone, tagComment, tagEmpty:
		case tagClosing:
			if n := len(opens[t.name]); n > 0 {
				opens[t.name] = opens[t.name][:n-1]
				dirty[t.name] = min(dirty[t.name], n-1)
			}
		case tagOpen, tagBroken:
			if t.kind == tagBroken {
				dirty[t.name] = len(opens[t.name])
			}
			opens[t.name] = append(opens[t.name], t)
		}
	}
	var before []openTag
	for name, ts := range opens {
		clean := 0 // 組にする開始タグの数
		for i, o := range slices.Backward(ts) {
			if o.kind == tagBroken {
				before = append(before, openTag{o, clean})
				break // これより前のものは、これが要素なら外側で、要素でなければ、終了タグが足りない
			}
			if i >= dirty[name] {
				before = append(before, openTag{o, clean})
				clean++
			}
		}
	}
	slices.SortFunc(before, func(x, y openTag) int {
		if x.whole.Start.Less(y.whole.Start) {
			return 1
		}
		return -1
	})
	nested, closes := map[string]int{}, map[string][]tagToken{}
	limit := map[string]int{} // 後ろに読み取れない開始タグが出た名前の、それより前にあった終了タグの数
	for _, o := range before {
		n, limited := limit[o.name]
		for ; ok && len(closes[o.name]) <= o.depth && (!limited || o.kind == tagBroken); t, ok = s.next() {
			if len(opens[t.name]) == 0 {
				continue
			}
			switch t.kind {
			case tagNone, tagComment, tagEmpty:
			case tagBroken:
				if _, ok := limit[t.name]; !ok {
					limit[t.name] = len(closes[t.name])
				}
				n, limited = limit[o.name]
			case tagOpen:
				nested[t.name]++
			case tagClosing:
				if nested[t.name] > 0 {
					nested[t.name]--
				} else {
					closes[t.name] = append(closes[t.name], t)
				}
			}
		}
		found := len(closes[o.name]) > o.depth
		switch {
		case o.kind == tagBroken && found:
			return false
		case o.kind == tagBroken, !found, limited && o.depth >= n:
			continue // 終了タグが無いか、決められない
		}
		if !yield(tagPair{open: o.tagToken, closing: closes[o.name][o.depth]}) {
			return false
		}
	}
	return true
}

// tagSurrounds は、タグの囲みを探す（囲みの文字の t と T）。
//
// req: FR-491
func tagSurrounds(b *buffer.Buffer, at buffer.Position, lines lineRange) iter.Seq[SurroundPair] {
	return func(yield func(SurroundPair) bool) {
		for p := range enclosingTags(b, at, lines.whole(b)) {
			if !yield(p.surround()) {
				return
			}
		}
	}
}

// TagSurroundAt は、範囲 r がちょうどタグの囲み 1 つ（開始タグの < から、対応する終了タグの > まで）なら、その囲みを返す。
// ビジュアルモードの sd と sr が使う。
//
// req: FR-491
func TagSurroundAt(b *buffer.Buffer, r buffer.Range) (SurroundPair, bool) {
	p, ok := innermostTag(b, r.Start, r)
	return p.surround(), ok && p.open.whole.Start == r.Start && p.closing.whole.End == r.End
}

// innermostTag は、enclosingTags の最初の組を返す。
func innermostTag(b *buffer.Buffer, at buffer.Position, r buffer.Range) (pair tagPair, ok bool) {
	enclosingTags(b, at, r)(func(p tagPair) bool {
		pair, ok = p, true
		return false
	})
	return pair, ok
}

// TagsAtEdges は、範囲 r が、タグで始まり、別のタグで終わるかを返す。両端の < と > は、別々のタグのものである。
// タグの種類（開始タグ、終了タグ、<br/> の形、始まりでは読み取れない開始タグも）は問わず、コメントもタグと同じに扱う。
//
// req: FR-491
func TagsAtEdges(b *buffer.Buffer, r buffer.Range) bool {
	s := newTagScanner(b, r)
	first, ok := s.next()
	if !ok || first.whole.Start != r.Start {
		return false
	}
	last := first
	for t, ok := s.next(); ok; t, ok = s.next() {
		last = t
	}
	return last.whole.Start != r.Start && last.whole.End == r.End
}

// pairedTagAt は、範囲 r が、位置 at を含む組の、開始タグか終了タグ 1 つとちょうど同じかを返す。
// 最も近い囲みを探すときに、組のあるタグの < と > を、山括弧の囲みとして数えないために使う。
func pairedTagAt(b *buffer.Buffer, at buffer.Position, r buffer.Range) bool {
	if newTagScanner(b, r).tag(r.Start).whole != r {
		return false
	}
	// at はタグ r の上にあるので、組があれば、それが最も内側である。
	p, ok := innermostTag(b, at, allLines(b).whole(b))
	return ok && (p.open.whole == r || p.closing.whole == r)
}
