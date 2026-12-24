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
//   - 開始タグは、< のすぐ後に名前（ASCII の英字で始まり、英数字と - _ . : が続く）があり、その後が空白、行末、/>、> のどれかで、> で終わるもの、
//     終了タグは </名前> （> の前に空白と改行を置ける）である。どちらも行をまたげる。a < b や a<b)、<https://…> はタグではない
//   - 属性の値（= の後の "…" と '…'）と、{…}（JSX とテンプレート）の中の > と < は、タグの終わりにも始まりにもしない
//   - 名前の大文字と小文字は区別しない。同じ名前のタグだけで入れ子を数える
//   - 終了タグの無い開始タグ（<br>、<img …>、閉じ忘れ）と、<br/> の形のタグと、開始タグの無い終了タグは、無いものとして外側を探す
//   - コメント（<!-- … -->）の中のタグは、カーソルが同じコメントの中にあるときだけ、そのコメントの中どうしで組にする
//
// ファイルの種類は見ないので、Markdown のコードの囲みの中のタグも、ふつうのタグとして数える。

// tagToken は、本文の中の、タグかコメント 1 つである。
type tagToken struct {
	// name は、小文字にした名前である。コメントでは空である。
	name string
	// whole は < から > までの、label は名前の範囲である。
	whole, label buffer.Range
	closing      bool // 終了タグか
	empty        bool // <br/> の形か
}

// TagPart は、タグの囲みのうち、囲みの文字列として扱う部分である。操作によって違う（sdt はタグの全体、srtt はタグの名前だけ）。
type TagPart int

const (
	// TagWhole は、開始タグと終了タグの全体である。
	TagWhole TagPart = iota
	// TagName は、開始タグと終了タグの中の名前だけである。属性と < と > は、囲みの中身の側に残る。
	TagName
)

// tagPair は、対応する開始タグと終了タグである。
type tagPair struct{ open, closing tagToken }

// surround は、囲みとしての範囲を返す。part が TagName なら、開きと閉じはタグの名前だけになる。
func (p tagPair) surround(part TagPart) SurroundPair {
	if part == TagName {
		return SurroundPair{Open: p.open.label, Close: p.closing.label}
	}
	return SurroundPair{Open: p.open.whole, Close: p.closing.whole, DropLines: true}
}

// maxTagWaste は、タグでないと分かるまでに読んだバイト数の合計の上限である。超えたら、属性の値と {…} のあるタグを読むのをやめる。
// 閉じの無い { や引用符が並ぶ大きい本文で、< ごとに本文の終わりまで読むことを防ぐ。
const maxTagWaste = 1 << 20

// tagScanner は、本文の範囲から、タグとコメントを先頭から順に取り出す。
type tagScanner struct {
	b       *buffer.Buffer
	pos, to buffer.Position // 次に読む位置と、範囲の終わり
	// noCommentEnd は、この先に --> が無いことが分かっているかである。
	noCommentEnd bool
	// waste は、タグでないと分かるまでに、あと何バイトを読んでよいかである（初めは maxTagWaste）。
	waste int
	// read は、タグとコメントの中として読んだバイト数の合計である。
	read int
}

// newTagScanner は、範囲 r を先頭から読む tagScanner を返す。
func newTagScanner(b *buffer.Buffer, r buffer.Range) *tagScanner {
	return &tagScanner{b: b, pos: r.Start, to: r.End, waste: maxTagWaste}
}

// text は、行 l の、範囲の終わりまでのテキストを返す。
func (s *tagScanner) text(l int) string {
	line := s.b.Line(l)
	if l == s.to.Line {
		return line[:s.to.Byte]
	}
	return line
}

// next は、次のタグかコメントを返す。範囲の終わりまでに無ければ、ok は false である。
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
				return tagToken{whole: buffer.Range{Start: start, End: end}}, true
			}
			s.noCommentEnd = true
		}
		if t, ok := s.tag(start); ok {
			s.pos = t.whole.End
			return t, true
		}
		s.pos = buffer.Position{Line: start.Line, Byte: start.Byte + 1}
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

// tag は、start の < から始まるタグを読む。タグでなければ ok は false である。
func (s *tagScanner) tag(start buffer.Position) (t tagToken, ok bool) {
	line := s.text(start.Line)
	i := start.Byte + 1
	if i < len(line) && line[i] == '/' {
		t.closing = true
		i++
	}
	n := tagNameLen(line[i:])
	if n == 0 {
		return t, false
	}
	t.name = strings.ToLower(line[i : i+n])
	t.label = textRange(start.Line, i, n)
	r := tagReader{s: s, line: start.Line, text: line, i: i + n}
	if t.closing {
		ok = r.closingEnd()
	} else {
		t.empty, ok = r.attributes()
	}
	s.read += r.read
	if !ok {
		s.waste -= r.read
		return t, false
	}
	t.whole = buffer.Range{Start: start, End: buffer.Position{Line: r.line, Byte: r.i}}
	return t, true
}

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

// closingEnd は、終了タグの名前の後を > まで読む。空白と改行のほかがあれば false を返す。
func (r *tagReader) closingEnd() bool {
	for {
		c, ok := r.next()
		if !ok || c == '>' {
			return ok
		}
		if !tagSpace(c) {
			return false
		}
	}
}

// attributes は、開始タグの名前の後を > まで読む。empty は、/> で終わったかである。
func (r *tagReader) attributes() (empty, ok bool) {
	var (
		equal bool // 直前（空白を除く）が = か
		value bool // 引用符の無い値の中か
		slash bool // 直前が、値の中でない / か
	)
	for first := true; ; first = false {
		c, ok := r.next()
		switch {
		case !ok || c == '<':
			return false, false
		case c == '>':
			return slash, true
		case first && c == '/':
			// 名前のすぐ後の / は、/> だけを認める（<https://…> をタグとして読まない）。
			end, ok := r.next()
			return true, ok && end == '>'
		case first && !tagSpace(c):
			return false, false // <a) など。名前がここで終わっていない
		case tagSpace(c):
			value, slash = false, false
		case value:
		case equal && (c == '"' || c == '\''):
			if !r.skipQuoted(c) {
				return false, false
			}
			equal, slash = false, false
		case c == '{':
			if !r.skipBraces() {
				return false, false
			}
			equal, slash = false, false
		case equal:
			equal, value = false, true
		default:
			equal, slash = c == '=', c == '/'
		}
	}
}

// skipQuoted は、閉じの引用符 q の直後まで進む。無ければ false を返す。
func (r *tagReader) skipQuoted(q byte) bool {
	for r.s.waste >= 0 {
		if n := strings.IndexByte(r.text[r.i:], q); n >= 0 {
			r.i += n + 1
			r.read += n + 1
			return true
		}
		r.read += len(r.text) - r.i + 1
		if !r.nextLine() {
			return false
		}
	}
	return false
}

// skipBraces は、読んだばかりの { に対応する } の直後まで進む。無ければ false を返す。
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
// req: FR-491
func enclosingTags(b *buffer.Buffer, at buffer.Position, r buffer.Range) iter.Seq[tagPair] {
	return func(yield func(tagPair) bool) {
		s := newTagScanner(b, r)
		opens := map[string][]tagToken{}
		t, ok := s.next()
		for ; ok; t, ok = s.next() {
			if at.Less(t.whole.Start) || t.closing && at.Less(t.whole.End) {
				break // at より後ろのタグ。at の上の終了タグも、ここから数える
			}
			switch {
			case t.name == "":
				if at.Less(t.whole.End) {
					in := buffer.Range{Start: t.whole.Start, End: t.whole.End}
					in.Start.Byte += len("<!--")
					in.End.Byte -= len("-->")
					for p := range enclosingTags(b, at, in) {
						if !yield(p) {
							return
						}
					}
				}
			case t.closing:
				if n := len(opens[t.name]); n > 0 {
					opens[t.name] = opens[t.name][:n-1]
				}
			case !t.empty:
				opens[t.name] = append(opens[t.name], t)
			}
		}
		var before []tagToken
		for _, ts := range opens {
			before = append(before, ts...)
		}
		slices.SortFunc(before, func(x, y tagToken) int {
			if x.whole.Start.Less(y.whole.Start) {
				return 1
			}
			return -1
		})
		depth, used, closes := map[string]int{}, map[string]int{}, map[string][]tagToken{}
		for _, o := range before {
			for ; ok && len(closes[o.name]) <= used[o.name]; t, ok = s.next() {
				switch {
				case t.name == "" || t.empty || len(opens[t.name]) == 0:
				case !t.closing:
					depth[t.name]++
				case depth[t.name] > 0:
					depth[t.name]--
				default:
					closes[t.name] = append(closes[t.name], t)
				}
			}
			n := used[o.name]
			if n >= len(closes[o.name]) {
				continue // 終了タグが無い
			}
			used[o.name]++
			if !yield(tagPair{open: o, closing: closes[o.name][n]}) {
				return
			}
		}
	}
}

// tagSurrounds は、タグの囲みを探す（囲みの文字の t と T）。part は、囲みの文字列にする部分である。
//
// req: FR-491
func tagSurrounds(part TagPart) surroundFinder {
	return func(b *buffer.Buffer, at buffer.Position, lines lineRange) iter.Seq[SurroundPair] {
		return func(yield func(SurroundPair) bool) {
			for p := range enclosingTags(b, at, lines.whole(b)) {
				if !yield(p.surround(part)) {
					return
				}
			}
		}
	}
}

// TagSurroundAt は、範囲 r がちょうどタグの囲み 1 つ（開始タグの < から、対応する終了タグの > まで）なら、その囲みを、タグの全体（whole）と
// 名前（name）のそれぞれで返す。ビジュアルモードの sd と sr が使う。
//
// req: FR-491
func TagSurroundAt(b *buffer.Buffer, r buffer.Range) (whole, name SurroundPair, ok bool) {
	p, ok := innermostTag(b, r.Start, r)
	return p.surround(TagWhole), p.surround(TagName), ok && p.open.whole.Start == r.Start && p.closing.whole.End == r.End
}

// innermostTag は、enclosingTags の最初の組を返す。
func innermostTag(b *buffer.Buffer, at buffer.Position, r buffer.Range) (pair tagPair, ok bool) {
	enclosingTags(b, at, r)(func(p tagPair) bool {
		pair, ok = p, true
		return false
	})
	return pair, ok
}

// TagsAtEdges は、範囲 r が、開始タグで始まり、別の終了タグで終わるかを返す。両端の < と > は、別々のタグのものである。
func TagsAtEdges(b *buffer.Buffer, r buffer.Range) bool {
	s := newTagScanner(b, r)
	first, ok := s.tag(r.Start)
	if !ok || first.closing {
		return false
	}
	for l := r.End.Line; l >= first.whole.End.Line; l-- {
		if i := strings.LastIndexByte(s.text(l), '<'); i >= 0 {
			last, ok := s.tag(buffer.Position{Line: l, Byte: i})
			return ok && last.closing && last.whole.End == r.End
		}
	}
	return false
}

// pairedTagAt は、範囲 r が、位置 at を含む組の、開始タグか終了タグ 1 つとちょうど同じかを返す。
// 最も近い囲みを探すときに、組のあるタグの < と > を、山括弧の囲みとして数えないために使う。
func pairedTagAt(b *buffer.Buffer, at buffer.Position, r buffer.Range) bool {
	if t, ok := newTagScanner(b, r).tag(r.Start); !ok || t.whole != r {
		return false
	}
	// at はタグ r の上にあるので、組があれば、それが最も内側である。
	p, ok := innermostTag(b, at, allLines(b).whole(b))
	return ok && (p.open.whole == r || p.closing.whole == r)
}
