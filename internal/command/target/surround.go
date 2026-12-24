package target

import (
	"iter"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
)

// カーソルを含む囲みの探し方（基本設計 4.8）。sd、sr（FR-74、FR-75）、sdb、srb（FR-485）と、テキストオブジェクトの is、as、ib、ab（FR-486）が使う。
//
// 探し方は、囲みの種類ごとの関数（surroundFinder）に分けてある。種類を足すときは、囲みの文字から関数を引く surroundFinderOf に足し、
// 自動で探す対象にもするなら autoSurrounds にも足す。ほかに触る場所は、internal/command の surround.go の先頭にある。
//
//   - (、[、{、< は、入れ子を数え、行をまたいで探す。開きと閉じのどちらの文字でも同じ組である
//   - 引用符（"、'、`）は 1 行の中だけで探し、バックスラッシュで逃がした引用符を数えない（vim-sandwich の quoteescape）
//   - 空白とタブは、空白とタブの続きを 1 つの囲みの文字列として、1 行の中だけで探す
//   - f は関数の呼び出しで、開きは関数の名前と (、閉じは ) である。F は、引数の並びの中にカーソルがある呼び出しだけを探す
//   - i と I は、入力欄で受け取った 2 つの文字列である。正規表現でなく、文字列そのものとして探す（vim-sandwich の動きと同じ）
//   - t と T は、HTML のタグの組である（tag.go）
//   - それ以外の文字は、同じ文字の組として、行をまたいで探す

// SurroundPair は、囲み 1 つの、開きと閉じの文字列の範囲である。開きの終わりは閉じの始まりより後ろに無い。
// 改行をまたぐのは、タグの開きと閉じだけである（属性の途中と、終了タグの > の前で改行できる）。
type SurroundPair struct {
	Open, Close buffer.Range
	// DropLines は、開きと閉じを消して空白だけになった行を、行ごと消すかである（タグ。vim-sandwich の linewise が 1 のレシピ）。
	DropLines bool
	// trimBreaks は、内側から、開きのすぐ後の改行と字下げ、閉じのすぐ前の字下げと改行を除くかである（vim-sandwich の {} の skip_break）。
	trimBreaks bool
}

// Outer は、開きと閉じを含む範囲（as、ab）を返す。
func (p SurroundPair) Outer() buffer.Range {
	return buffer.Range{Start: p.Open.Start, End: p.Close.End}
}

// Inner は、開きと閉じの間の範囲（is、ib）を返す。間が無ければ、開きのすぐ後の空の範囲である。
//
// {…} では、開きが行末にあれば、次の行の最初の空白でない文字から、閉じの前が空白だけなら、前の行の最後の空白でない文字までにする。
func (p SurroundPair) Inner(b *buffer.Buffer) buffer.Range {
	r := buffer.Range{Start: p.Open.End, End: p.Close.Start}
	if !p.trimBreaks {
		return r
	}
	if r.Start.Line < p.Close.Start.Line && r.Start.Byte == len(b.Line(r.Start.Line)) {
		next := b.Line(r.Start.Line + 1)
		r.Start = buffer.Position{Line: r.Start.Line + 1, Byte: len(next) - len(strings.TrimLeft(next, " \t"))}
	}
	if l := r.End.Line; l > p.Open.End.Line && strings.Trim(b.Line(l)[:r.End.Byte], " \t") == "" {
		r.End = buffer.Position{Line: l - 1, Byte: len(strings.TrimRight(b.Line(l-1), " \t"))}
	}
	if !r.Start.Less(r.End) {
		return buffer.Range{Start: p.Open.End, End: p.Open.End}
	}
	return r
}

// lineRange は、囲みを探す行の範囲（両端を含む）である。
type lineRange struct{ first, last int }

// allLines は、バッファの全部の行の範囲を返す。
func allLines(b *buffer.Buffer) lineRange { return lineRange{0, b.LineCount() - 1} }

// whole は、最初の行の先頭から最後の行の行末までの範囲を返す。
func (l lineRange) whole(b *buffer.Buffer) buffer.Range {
	return buffer.Range{Start: buffer.Position{Line: l.first}, End: buffer.Position{Line: l.last, Byte: len(b.Line(l.last))}}
}

// surroundFinder は、位置 at の文字を含む囲みを、行の範囲 lines の中から、内側から順に返す。
type surroundFinder func(b *buffer.Buffer, at buffer.Position, lines lineRange) iter.Seq[SurroundPair]

// surroundFinderOf は、囲みの指定 sp の探し方を返す。part は、タグ（t と T）の囲みの文字列にする部分で、ほかの種類では使わない。
func surroundFinderOf(sp editcmd.Surround, part TagPart) surroundFinder {
	if sp.Entered {
		if sp.Former == sp.Latter {
			return sameSurrounds(sp.Former, false)
		}
		return textSurrounds(sp.Former, sp.Latter)
	}
	switch sp.Char {
	case '(', ')':
		return nestedSurrounds('(', ')', false)
	case '[', ']':
		return nestedSurrounds('[', ']', false)
	case '{', '}':
		return nestedSurrounds('{', '}', true)
	case '<', '>':
		return nestedSurrounds('<', '>', false)
	case ' ', '\t':
		return blankSurrounds
	case 'f':
		return callSurrounds
	case 'F':
		return outerCallSurrounds
	case 't', 'T':
		return tagSurrounds(part)
	case '"', '\'', '`':
		return sameSurrounds(string(sp.Char), true)
	}
	return sameSurrounds(string(sp.Char), false)
}

// autoSurround は、文字を指定せずに探す囲みの種類 1 つである。
type autoSurround struct {
	find surroundFinder
	// angle は、山括弧かである。< と > は比較や矢印にも使うので、カーソルの行の中だけで探す（vim-sandwich の expand_range が 0 の
	// レシピと同じ）。組のあるタグの上では、そのタグの < と > を数えない（pairedTagAt）。
	angle bool
}

// autoSurrounds は、文字を指定せずに探す囲み（sdb、srb、ib、ab）の種類を返す。同じ長さの候補では、先にあるものを選ぶ。
// part は、タグの囲みの文字列にする部分である。
//
// 関数の呼び出し、空白、任意の文字列は、vim-sandwich と同じく入れない。
func autoSurrounds(part TagPart) []autoSurround {
	return []autoSurround{
		{find: tagSurrounds(part)},
		{find: nestedSurrounds('(', ')', false)},
		{find: nestedSurrounds('[', ']', false)},
		{find: nestedSurrounds('{', '}', true)},
		{find: sameSurrounds("`", true)},
		{find: sameSurrounds("'", true)},
		{find: sameSurrounds("\"", true)},
		{find: nestedSurrounds('<', '>', false), angle: true},
	}
}

// FindSurround は、位置 at を含む、内側から n 番目の、指定 sp の囲みを返す。at が開きか閉じの文字の上にあれば、その囲みは at を含む。
// 入れ子を数えない囲み（引用符、同じ文字、空白、任意の文字列）は、vim-sandwich と同じく n が 1 のときだけ見つかる。
// part は、タグの囲みの文字列にする部分である。
//
// req: FR-74, FR-75, FR-488, FR-491
func FindSurround(b *buffer.Buffer, at buffer.Position, sp editcmd.Surround, part TagPart, n int) (SurroundPair, bool) {
	return nthSurround(surroundFinderOf(sp, part)(b, at, allLines(b)), n, acceptAll)
}

// FindNearestSurround は、位置 at を含む囲みのうち、n 番目に短いものを返す（sdb、srb）。種類は autoSurrounds のものである。
// part は、タグの囲みの文字列にする部分である。
//
// 長さは、at が囲みの内側にあれば内側の、開きか閉じの上にあれば開きと閉じを含む範囲のバイト数で比べる。
// カーソルの行の中だけで n 個見つかれば、その中から選ぶ。どちらも vim-sandwich と同じである。
//
// req: FR-485, FR-491
func FindNearestSurround(b *buffer.Buffer, at buffer.Position, part TagPart, n int) (SurroundPair, bool) {
	return nearestSurround(b, at, part, n, acceptAll)
}

func acceptAll(SurroundPair) bool { return true }

// nthSurround は、seq の囲みのうち、accept が true のものの n 番目を返す。
func nthSurround(seq iter.Seq[SurroundPair], n int, accept func(SurroundPair) bool) (SurroundPair, bool) {
	for p := range seq {
		if accept(p) {
			if n--; n <= 0 {
				return p, true
			}
		}
	}
	return SurroundPair{}, false
}

// nearestSurround は、FindNearestSurround の、候補を accept で絞れる形である。
func nearestSurround(b *buffer.Buffer, at buffer.Position, part TagPart, n int, accept func(SurroundPair) bool) (SurroundPair, bool) {
	type candidate struct {
		pair SurroundPair
		size int
	}
	here := lineRange{at.Line, at.Line}
	for _, lines := range []lineRange{here, allLines(b)} {
		var found []candidate
		for _, k := range autoSurrounds(part) {
			in := lines
			if k.angle {
				in = here
			}
			left := n
			for p := range k.find(b, at, in) {
				if !accept(p) || k.angle && pairedTagAt(b, at, p.Outer()) {
					continue
				}
				// {…} の中の字下げの上でも内側として測るように、Inner でなく、開きと閉じの間の全体を使う。
				// Inner で測ると、({ の後の字下げの上で { と ( が同じ長さになり、外側の ( を選んでしまう（vim-sandwich はこの動き）。
				r := buffer.Range{Start: p.Open.End, End: p.Close.Start}
				if at.Less(r.Start) || !at.Less(r.End) {
					r = p.Outer()
				}
				found = append(found, candidate{p, rangeSize(b, r)})
				if left--; left <= 0 {
					break // 外側の囲みほど長いので、n 番目より外は選ばれない
				}
			}
		}
		if len(found) >= n {
			slices.SortStableFunc(found, func(x, y candidate) int { return x.size - y.size })
			return found[max(n, 1)-1].pair, true
		}
	}
	return SurroundPair{}, false
}

// rangeSize は、範囲 r のバイト数（改行を 1 と数える）を返す。
func rangeSize(b *buffer.Buffer, r buffer.Range) int {
	n := r.End.Byte - r.Start.Byte
	for l := r.Start.Line; l < r.End.Line; l++ {
		n += len(b.Line(l)) + 1
	}
	return n
}

// SurroundQuery は、囲みのテキストオブジェクトの範囲を決める入力である。
type SurroundQuery struct {
	// At は、カーソルの位置である。
	At buffer.Position
	// Surround は、囲みの指定である。Auto が true なら使わず、最も近い囲みを探す。
	Surround editcmd.Surround
	Auto     bool
	// Around は、開きと閉じを含めるか（as、ab）である。
	Around bool
	// Count は、内側から何番目の囲みかである。0 は 1 として扱う。
	Count int
	// Selection は、ビジュアルモードの今の選択である。ビジュアルモードでなければ nil である。
	Selection *buffer.Range
}

// SurroundObject は、囲みのテキストオブジェクトの範囲を返す。無ければ ok は false である。
//
// ビジュアルモードでは、今の選択より外へ広がる範囲だけを候補にするので、vibib は外側の囲みへ広がる（vim-sandwich と同じ）。
// 中身の無い囲みの内側は選べないので、ビジュアルモードでは飛ばす。
// オペレーターの後では、中身の無い囲みの内側を空の範囲にする。cib は囲みの中への入力になり、dib は何も消さない。
// vim-sandwich は中身の無い囲みを飛ばすので、foo[bar(|)] の cib が […] の中身を消す。最も近い囲みでないものを消さないように変えた。
//
// req: FR-486
func SurroundObject(b *buffer.Buffer, q SurroundQuery) (r buffer.Range, ok bool) {
	span := func(p SurroundPair) buffer.Range {
		if q.Around {
			return p.Outer()
		}
		return p.Inner(b)
	}
	accept := acceptAll
	if sel := q.Selection; sel != nil {
		accept = func(p SurroundPair) bool {
			r := span(p)
			before, after := r.Start.Less(sel.Start), sel.End.Less(r.End)
			switch {
			case r.Start == r.End:
				return false
			case q.Around:
				return before && !r.End.Less(sel.End) || after && !sel.Start.Less(r.Start)
			}
			return before || after
		}
	}
	n := max(q.Count, 1)
	var p SurroundPair
	if q.Auto {
		p, ok = nearestSurround(b, q.At, TagWhole, n, accept)
	} else {
		p, ok = nthSurround(surroundFinderOf(q.Surround, TagWhole)(b, q.At, allLines(b)), n, accept)
	}
	if !ok {
		return buffer.Range{}, false
	}
	return span(p), true
}

// surroundObject は、オペレーターの後の is、as（auto なら ib、ab）を返す。
func surroundObject(around, auto bool) TextObjectFunc {
	return func(b *buffer.Buffer, req Request) (Span, error) {
		r, ok := SurroundObject(b, SurroundQuery{At: req.Cursor, Surround: req.Surround, Auto: auto, Around: around, Count: req.count1()})
		if !ok {
			return Span{}, ErrNoTarget
		}
		return Span{Start: r.Start, End: r.End, Kind: Exclusive, Exact: true}, nil
	}
}

// textRange は、位置 p から始まる長さ n バイトの、行の中の範囲を返す。
func textRange(line, b, n int) buffer.Range {
	return buffer.Range{Start: buffer.Position{Line: line, Byte: b}, End: buffer.Position{Line: line, Byte: b + n}}
}

// nestedSurrounds は、入れ子を数える括弧（1 バイトの o と c）の組を探す。
// 括弧は ASCII なので、UTF-8 の多バイト文字の途中のバイトと取り違えない。
func nestedSurrounds(o, c byte, trimBreaks bool) surroundFinder {
	return func(b *buffer.Buffer, at buffer.Position, lines lineRange) iter.Seq[SurroundPair] {
		return func(yield func(SurroundPair) bool) {
			// カーソルの上の閉じ括弧は、カーソルを含む組の閉じなので、その手前から開きを探す。
			// 開き括弧は、カーソルを含む組の開きなので、その後から閉じを探す。
			back, fwd := at, at
			if line := b.Line(at.Line); at.Byte < len(line) {
				switch line[at.Byte] {
				case c:
					back.Byte--
				case o:
					fwd.Byte++
				}
			}
			for {
				open, ok := unmatchedBackward(b, back, o, c, lines.first)
				if !ok {
					return
				}
				closing, ok := unmatchedForward(b, fwd, o, c, lines.last)
				if !ok {
					return
				}
				p := SurroundPair{
					Open: textRange(open.Line, open.Byte, 1), Close: textRange(closing.Line, closing.Byte, 1), trimBreaks: trimBreaks,
				}
				if !yield(p) {
					return
				}
				back, fwd = open, closing
				back.Byte--
				fwd.Byte++
			}
		}
	}
}

// unmatchedBackward は、位置 p（その文字を含む）から前へ、対応する c の無い最初の o を探す。行 first より前は見ない。
func unmatchedBackward(b *buffer.Buffer, p buffer.Position, o, c byte, first int) (buffer.Position, bool) {
	depth := 0
	for l := p.Line; l >= first; l-- {
		line := b.Line(l)
		i := len(line) - 1
		if l == p.Line {
			i = min(p.Byte, i)
		}
		for ; i >= 0; i-- {
			switch line[i] {
			case c:
				depth++
			case o:
				if depth == 0 {
					return buffer.Position{Line: l, Byte: i}, true
				}
				depth--
			}
		}
	}
	return buffer.Position{}, false
}

// unmatchedForward は、位置 p（その文字を含む）から後ろへ、対応する o の無い最初の c を探す。行 last より後は見ない。
func unmatchedForward(b *buffer.Buffer, p buffer.Position, o, c byte, last int) (buffer.Position, bool) {
	depth := 0
	for l := p.Line; l <= last; l++ {
		line := b.Line(l)
		i := 0
		if l == p.Line {
			i = p.Byte
		}
		for ; i < len(line); i++ {
			switch line[i] {
			case o:
				depth++
			case c:
				if depth == 0 {
					return buffer.Position{Line: l, Byte: i}, true
				}
				depth--
			}
		}
	}
	return buffer.Position{}, false
}

// sameSurrounds は、前と後ろが同じ文字列 d の囲みを探す。
//
// カーソルが d の上にあれば、Vim の i" と同じく、行の頭から数えて奇数番目なら開き、偶数番目なら閉じとして組を作る。
// d の上になければ、カーソルの手前の最も近い d と、後ろの最も近い d を組にする。
// quote（引用符）なら 1 行の中だけで探し、バックスラッシュで逃がした引用符を数えない。
func sameSurrounds(d string, quote bool) surroundFinder {
	return func(b *buffer.Buffer, at buffer.Position, lines lineRange) iter.Seq[SurroundPair] {
		return func(yield func(SurroundPair) bool) {
			if quote {
				lines = lineRange{at.Line, at.Line}
			}
			open, okOpen := textBefore(b, at, d, quote, lines.first)
			closing, okClose := textAfter(b, at, d, quote, lines.last)
			ds := occurrences(b.Line(at.Line), d, quote)
			if i := covering(ds, at.Byte, len(d)); i >= 0 {
				on := textRange(at.Line, ds[i], len(d))
				if i%2 == 1 {
					closing, okClose = on, true
					open, okOpen = textBefore(b, on.Start, d, quote, lines.first)
				} else {
					open, okOpen = on, true
					closing, okClose = textAfter(b, on.End, d, quote, lines.last)
				}
			}
			if okOpen && okClose {
				yield(SurroundPair{Open: open, Close: closing})
			}
		}
	}
}

// textSurrounds は、前の文字列 former と後ろの文字列 latter（違う文字列）の囲みを探す。入れ子は数えない。
//
// カーソルがどちらかの文字列の上にあれば、その文字列を開きか閉じにする。両方が重なる（片方がもう片方を含む）ときは、長いほうにする。
func textSurrounds(former, latter string) surroundFinder {
	return func(b *buffer.Buffer, at buffer.Position, lines lineRange) iter.Seq[SurroundPair] {
		return func(yield func(SurroundPair) bool) {
			line := b.Line(at.Line)
			fs, ls := occurrences(line, former, false), occurrences(line, latter, false)
			f, l := covering(fs, at.Byte, len(former)), covering(ls, at.Byte, len(latter))
			var open, closing buffer.Range
			var okOpen, okClose bool
			switch {
			case l >= 0 && (f < 0 || len(latter) > len(former)):
				closing, okClose = textRange(at.Line, ls[l], len(latter)), true
				open, okOpen = textBefore(b, closing.Start, former, false, lines.first)
			case f >= 0:
				open, okOpen = textRange(at.Line, fs[f], len(former)), true
				closing, okClose = textAfter(b, open.End, latter, false, lines.last)
			default:
				open, okOpen = textBefore(b, at, former, false, lines.first)
				closing, okClose = textAfter(b, at, latter, false, lines.last)
			}
			if okOpen && okClose {
				yield(SurroundPair{Open: open, Close: closing})
			}
		}
	}
}

// occurrences は、行の中の d の位置（バイト）を、重ならないように先頭から順に返す。escape なら、奇数個のバックスラッシュの後の d を除く。
// d が空なら nil を返す。
func occurrences(line, d string, escape bool) []int {
	if d == "" {
		return nil
	}
	var out []int
	backslashes := 0
	for i := 0; i < len(line); {
		if strings.HasPrefix(line[i:], d) && (!escape || backslashes%2 == 0) {
			out = append(out, i)
			backslashes = 0
			i += len(d)
			continue
		}
		if line[i] == '\\' {
			backslashes++
		} else {
			backslashes = 0
		}
		_, w := utf8.DecodeRuneInString(line[i:])
		i += w
	}
	return out
}

// covering は、長さ n の文字列の位置の一覧 ds のうち、バイト at を含むものの添字を返す。無ければ -1 である。
func covering(ds []int, at, n int) int {
	return slices.IndexFunc(ds, func(d int) bool { return d <= at && at < d+n })
}

// textBefore は、位置 p より前で終わる（p で終わるものを含む）最も近い d を、行 first まで戻って探す。
func textBefore(b *buffer.Buffer, p buffer.Position, d string, escape bool, first int) (buffer.Range, bool) {
	for l := p.Line; l >= first; l-- {
		for _, i := range slices.Backward(occurrences(b.Line(l), d, escape)) {
			if l < p.Line || i+len(d) <= p.Byte {
				return textRange(l, i, len(d)), true
			}
		}
	}
	return buffer.Range{}, false
}

// textAfter は、位置 p から後ろで始まる（p で始まるものを含む）最も近い d を、行 last まで探す。
func textAfter(b *buffer.Buffer, p buffer.Position, d string, escape bool, last int) (buffer.Range, bool) {
	for l := p.Line; l <= last; l++ {
		for _, i := range occurrences(b.Line(l), d, escape) {
			if l > p.Line || i >= p.Byte {
				return textRange(l, i, len(d)), true
			}
		}
	}
	return buffer.Range{}, false
}

// blankSurrounds は、空白とタブの続きの囲みを、カーソルの行の中で探す（vim-sandwich の sd<Space>）。
// カーソルが空白の上にあれば、その続きを開きとし、次の続きを閉じとする。
// 空白の上になければ、カーソルの手前の最も近い続きを開き、後ろの最も近い続きを閉じとする。
func blankSurrounds(b *buffer.Buffer, at buffer.Position, _ lineRange) iter.Seq[SurroundPair] {
	return func(yield func(SurroundPair) bool) {
		line := b.Line(at.Line)
		var open buffer.Range
		found := false
		for i := 0; i < len(line); {
			n := len(line[i:]) - len(strings.TrimLeft(line[i:], " \t"))
			if n == 0 {
				i++
				continue
			}
			r := textRange(at.Line, i, n)
			if i > at.Byte {
				if found {
					yield(SurroundPair{Open: open, Close: r})
				}
				return
			}
			open, found = r, true
			i += n
		}
	}
}

// callSurrounds は、関数の呼び出しを探す（囲みの文字の f）。開きは関数の名前と (、閉じは ) である。
// カーソルが関数の名前の上にあれば、その呼び出しから始める。名前の無い括弧は飛ばす。
//
// req: FR-488
func callSurrounds(b *buffer.Buffer, at buffer.Position, lines lineRange) iter.Seq[SurroundPair] {
	return func(yield func(SurroundPair) bool) {
		from := at
		if open, ok := callHead(b.Line(at.Line), at.Byte); ok {
			from.Byte = open
		}
		for p := range nestedSurrounds('(', ')', false)(b, from, lines) {
			if name, ok := CallName(b.Line(p.Open.Start.Line), p.Open.Start.Byte); ok {
				p.Open.Start.Byte = name
				if !yield(p) {
					return
				}
			}
		}
	}
}

// outerCallSurrounds は、引数の並びの中にカーソルがある、関数の呼び出しを探す（囲みの文字の F）。
// カーソルが関数の名前か、その括弧の上にある呼び出しは飛ばす。1 つも無ければ、vim-sandwich と同じく f と同じものを探す。
//
// req: FR-488
func outerCallSurrounds(b *buffer.Buffer, at buffer.Position, lines lineRange) iter.Seq[SurroundPair] {
	return func(yield func(SurroundPair) bool) {
		found := false
		for p := range nestedSurrounds('(', ')', false)(b, at, lines) {
			if at == p.Open.Start || at == p.Close.Start {
				continue
			}
			name, ok := CallName(b.Line(p.Open.Start.Line), p.Open.Start.Byte)
			if !ok {
				continue
			}
			found = true
			p.Open.Start.Byte = name
			if !yield(p) {
				return
			}
		}
		if !found {
			callSurrounds(b, at, lines)(yield)
		}
	}
}

// CallName は、行 line の open の位置の ( が関数の呼び出しの括弧なら、関数の名前の始まりの位置を返す。
//
// 名前は、( のすぐ前の、単語の文字の続きの中で、英字か _ で始まる単語から ( までである（vim-sandwich の \<\h\k* と同じ）。
// x.g(1) では g、あf(1) では f から、1f(1) には名前が無い。
func CallName(line string, open int) (start int, ok bool) {
	i := open
	for i > 0 {
		r, w := utf8.DecodeLastRuneInString(line[:i])
		if classOf(r, false) < classWord {
			break
		}
		i -= w
	}
	prev := classBlank
	for i < open {
		r, w := utf8.DecodeRuneInString(line[i:])
		cls := classOf(r, false)
		if cls != prev && (r == '_' || 'a' <= r && r <= 'z' || 'A' <= r && r <= 'Z') {
			return i, true
		}
		prev = cls
		i += w
	}
	return 0, false
}

// callHead は、行 line の at の位置が、関数の呼び出しの名前の上なら、その ( の位置を返す。
func callHead(line string, at int) (open int, ok bool) {
	i := at
	for i < len(line) {
		r, w := utf8.DecodeRuneInString(line[i:])
		if classOf(r, false) < classWord {
			break
		}
		i += w
	}
	if i == at || i >= len(line) || line[i] != '(' {
		return 0, false
	}
	start, ok := CallName(line, i)
	return i, ok && start <= at
}
