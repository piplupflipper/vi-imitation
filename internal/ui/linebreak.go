package ui

import "unicode/utf8"

// 単語の切れ目と禁則での折り返し（FR-385。基本設計の「行の折り返し」）。
//
// LineLayout.WordBreak が true なら、行を折り返すとき（Frame.Wrap）に、見た目の行を切る位置を「切れ目の候補」に寄せる
// （Vim の 'linebreak' に当たる）。偽なら、今までどおり文字の切れ目で切る。
//
// 切れ目の候補は、隣り合う 2 文字（本文の文字と inline の仮想テキストの文字。隠した文字は数えない）の間ごとに、lineBreaker.allow で決める。
//
//   - 空白とタブ文字の前では切らない（見た目の行の頭に空白を置かない）。空白とタブ文字の後では切れる
//   - Vim の 'breakat' の既定の記号（!@*-+;:,./?）の後では、次の文字がその記号でも空白でもなければ切れる
//   - 幅 2 の文字（和文の文字、全角の記号、絵文字）の前と後では切れる（和文は文字ごとに切れる。欧文との境目でも切れる）。
//     和文の文字どうしの間は、差し込み口（phraseBreaker）があれば、それが返す位置でだけ切れる
//   - ほかの文字（欧文の単語の文字）の間では切らない
//   - 禁則: 行頭に置かない文字（noBreakBefore）の前と、行末に置かない文字（noBreakAfter）の後では切らない
//   - 行頭から続く空白と breakat の記号（字下げ、箇条書きの "- "）の後では切らない（Neovim 0.12.5 と同じ。lineBreaker.seen）
//
// 切り方（lineBreaker.fit）は、オーナーの nvim の markdown/softwrap.lua と同じく、候補から次の候補までの塊が今の見た目の行に収まらず、
// 次の見た目の行になら収まるときだけ、塊の手前で次の見た目の行へ送る。次の見た目の行にも収まらない長い塊（URL など）は、
// 今の位置から文字の切れ目で切る。行末に置かない文字は後ろの文字と、行頭に置かない文字は前の文字と同じ塊になるので、
// 禁則は「前の文字を次の見た目の行へ送る」形で効く（行頭に置かない文字を前の行へ追い込むことはしない）。
// 空白は前の語と同じ塊になるので、語の後ろの空白が見た目の行に収まらなければ、語と一緒に送る（Neovim 0.12.5 と同じ）。
// 次の見た目の行に収まるかは、塊の後ろの空白を除いた幅で決める（空白まで入れると収まらない語は、送って、収まらない空白を次の
// 見た目の行の頭に出す。Neovim 0.12.5 と同じ）。
//
// 送った後に空いた列（隙間）は、Vim の 'linebreak' と同じく表示の列（vcol）に数え、前の文字の列として扱う（wrapper.byteAt）。
// gj、gk、マウスで隙間を指したときは前の文字へ移る（本体に無い g$ を足すときも、見た目の行の右の端の列は同じく前の文字になる）。

// breakClass は、切れ目の候補を決めるための文字の種類である。
type breakClass uint8

const (
	// breakWord は、欧文の単語の文字（幅 1 で、空白でも breakat の記号でもない文字）である。
	breakWord breakClass = iota
	// breakSpace は、空白（U+0020）とタブ文字である。
	breakSpace
	// breakAfter は、Vim の 'breakat' の既定のうち空白とタブ文字を除いた記号（!@*-+;:,./?）である。後ろで切れる。
	breakAfter
	// breakWide は、幅 2 の文字（和文の文字、全角の記号、絵文字）である。前と後ろで切れる。
	breakWide
)

// breakChar は、切れ目の候補を決めるための 1 文字である。
type breakChar struct {
	r    rune
	cls  breakClass
	off  int  // 本文の文字なら、その文字のバイトの位置
	body bool // 本文の文字か（仮想テキストの文字なら false）
}

// phraseBreaker は、和文の文字どうしの間の切れ目の候補を求める差し込み口である（FR-385）。
// 文節の切れ目を求める処理（BudouX など。#524 で後回しにした）は、この形で phraseSource に差し込む。
// 差し込まない（nil）ときは、和文のどの文字の間でも切れる（文字の切れ目で切る）。
// 欧文の単語の切れ目と禁則は、差し込んだ処理によらず lineBreaker.allow が決める。
type phraseBreaker interface {
	// breaks は、n 行目（テキスト s）の本文の、和文の文字どうしの間のうち切ってよい位置を、その位置の後ろの文字の最初のバイトで、
	// 小さい順に返す。s は隠した範囲も含む本文で、仮想テキストは含まない。行を並べるたびに 1 回呼ぶ。
	breaks(n int, s string) []int
}

// phraseSource は、単語の切れ目で切るときに使う phraseBreaker である。nil なら差し込まない。
// wrapper のフィールドにしないのは、wrapper を 1 文字ごとに値で渡すので、大きくすると切らないときの数え方も遅くなるためである
// （wrapper の doc）。文節の処理を設定で切り替えるときは、lineRule.wordBreak を種類の値に替えて、そこから引く形にする。
// 描画と数え方はイベントループの goroutine だけが呼ぶので、差し込むのも同じ goroutine で行う。
var phraseSource phraseBreaker

// noBreakBefore は、r が行頭に置かない文字（禁則）かを返す。オーナーの nvim の markdown/softwrap.lua の NO_BREAK_BEFORE に、
// 閉じ括弧と引用符（] } ｝ ’ ”）、小書きの仮名（ゎ ゕ ゖ ヮ ヵ ヶ）、繰り返しの記号（ゝ ゞ ヽ ヾ）を足した。
func noBreakBefore(r rune) bool {
	switch r {
	case '、', '。', '，', '．', ',', '.', '!', '?', '！', '？', '）', ')', '」', '』', '】', '］', '〕', '〉', '》',
		':', ';', '：', '；', '・', 'ー', 'っ', 'ゃ', 'ゅ', 'ょ', 'ぁ', 'ぃ', 'ぅ', 'ぇ', 'ぉ',
		'ッ', 'ャ', 'ュ', 'ョ', 'ァ', 'ィ', 'ゥ', 'ェ', 'ォ', '々', '…', '‥',
		']', '}', '｝', '’', '”', 'ゎ', 'ゕ', 'ゖ', 'ヮ', 'ヵ', 'ヶ', 'ゝ', 'ゞ', 'ヽ', 'ヾ':
		return true
	}
	return false
}

// noBreakAfter は、r が行末に置かない文字（禁則）かを返す。オーナーの nvim の markdown/softwrap.lua の NO_BREAK_AFTER に、
// 開き括弧と引用符（[ { ｛ ‘ “）を足した。
func noBreakAfter(r rune) bool {
	switch r {
	case '（', '(', '「', '『', '【', '［', '〔', '〈', '《', '[', '{', '｛', '‘', '“':
		return true
	}
	return false
}

// lineBreaker は、単語の切れ目で折り返すときの、1 行を並べる間の状態である（wrapper.breaker で作る）。
// 並べる側は、文字を取り出すたびに、置く前に fit を呼ぶ。
type lineBreaker struct {
	s    string
	prev breakChar
	has  bool // prev があるか（行の最初の文字の前では切らない）
	// seen は、欧文の単語の文字か幅 2 の文字を見たかである。行頭から続く空白と breakat の記号の後ろでは切らない
	// （Neovim 0.12.5 の 'linebreak' と同じ。字下げや箇条書きの記号だけの見た目の行を作らない）。
	seen   bool
	phrase []int // phraseBreaker.breaks の結果。nil なら和文のどの文字の間でも切れる
	usePh  bool  // phraseBreaker を差し込んでいるか
	pi     int   // phrase の、次に比べる添字
}

// breaker は、n 行目（テキスト s）を並べる間の lineBreaker を返す。単語の切れ目で折り返さないときは使わない（w.rule.wordBreak が偽）。
func (w wrapper) breaker(n int, s string) *lineBreaker {
	b := &lineBreaker{s: s}
	if w.rule.wordBreak && phraseSource != nil {
		b.phrase, b.usePh = phraseSource.breaks(n, s), true
	}
	return b
}

// rowsWB は、単語の切れ目で折り返すとき（FR-385）の wrapper.rows である。切らないときの rows のループに分岐を足さないため、分けて書く。
func (w wrapper) rowsWB(n int, s string) int {
	p := wrapPos{}
	wk := w.rule.walk(n, s)
	lb := w.breaker(n, s)
	for wk.more() {
		gl := w.next(&wk, p)
		lb.fit(w, &p, gl, &wk)
		w.place(&p, gl)
	}
	return w.lastRow(p) + 1
}

// columnWB は、単語の切れ目で折り返すとき（FR-385）の wrapper.column である。切らないときの column のループに文字ごとの分岐を
// 足さないため、分けて書く。
//
// req: FR-385
func (w wrapper) columnWB(n int, s string, byteOff int) int {
	p := wrapPos{}
	wk := w.rule.walk(n, s)
	lb := w.breaker(n, s)
	for wk.more() {
		gl := w.next(&wk, p)
		lb.fit(w, &p, gl, &wk)
		first, _, _ := w.place(&p, gl)
		switch {
		case gl.virt != 0:
			if gl.off >= len(s) && byteOff >= len(s) {
				return w.vcol(first)
			}
		case byteOff < gl.off+gl.size:
			if gl.kind == glyphTab {
				return w.vcol(p) - 1
			}
			return w.vcol(first)
		}
	}
	return w.vcol(p)
}

// cursorRowsWB は、単語の切れ目で折り返すとき（FR-385）の wrapper.cursorRows である。描くたびにカーソルの行の全体を数えるので、
// 切らないときの cursorRows のループに分岐を足さないため、分けて書く。
func (w wrapper) cursorRowsWB(n int, s string, byteOff int, tabLast bool) (at int, cur wrapPos, rows int) {
	p := wrapPos{}
	at = -1
	var gap wrapPos
	gapped := false
	wk := w.rule.walk(n, s)
	lb := w.breaker(n, s)
	for wk.more() {
		gl := w.next(&wk, p)
		lb.fit(w, &p, gl, &wk)
		first, _, _ := w.place(&p, gl)
		if gl.virt != 0 {
			if !gapped {
				gap, gapped = first, true
			}
			if at < 0 && gl.off >= len(s) && byteOff >= len(s) {
				at, cur = len(s), gap
			}
			continue
		}
		if at < 0 && byteOff < gl.off+gl.size {
			at, cur = gl.off, first
			switch {
			case !tabLast && gapped:
				cur = gap
			case tabLast && gl.kind == glyphTab:
				cur = wrapPos{row: p.row, x: p.x - 1}
			}
		}
		gapped = false
	}
	if at < 0 {
		at, cur = len(s), w.eol(p)
	}
	return at, cur, w.lastRow(p) + 1
}

// byteAtWB は、単語の切れ目で折り返すとき（FR-385）の wrapper.byteAt である。
// 送った後に見た目の行の後ろに空いた列（隙間）は、その前の本文の文字の列として数える（Vim の 'linebreak' は、隙間を切れ目の前の
// 文字の幅に含める）。前が仮想テキストの文字なら、後の文字の列として数える（仮想テキストの列と同じ）。
//
// req: FR-232, FR-385
func (w wrapper) byteAtWB(n int, s string, col int) int {
	p := wrapPos{}
	wk := w.rule.walk(n, s)
	lb := w.breaker(n, s)
	last := 0
	prevBody := false
	for wk.more() {
		gl := w.next(&wk, p)
		if gap, broke := lb.fit(w, &p, gl, &wk); broke && prevBody && col < (gap.row+1)*w.width {
			return last
		}
		w.place(&p, gl)
		if col < w.vcol(p) {
			if gl.virt == 0 || gl.off < len(s) {
				return gl.off
			}
			return last
		}
		prevBody = gl.virt == 0
		if prevBody {
			last = gl.off
		}
	}
	return last
}

// char は、文字 gl の breakChar を返す。本文の文字は本文から、仮想テキストの文字は表記から種類を決める
// （空白の記号を描くときのタブ文字のように、表記が元の文字と違うものがあるため）。
func (b *lineBreaker) char(gl glyph) breakChar {
	c := breakChar{off: gl.off, body: gl.virt == 0}
	switch {
	case c.body && b.s[gl.off] < utf8.RuneSelf:
		c.r = rune(b.s[gl.off])
	case c.body:
		c.r, _ = utf8.DecodeRuneInString(b.s[gl.off:])
	case gl.kind == glyphTab:
		c.r = '\t'
	case gl.kind == glyphText:
		c.r, _ = utf8.DecodeRuneInString(gl.text)
	default:
		c.r = 'x'
	}
	switch {
	case c.r == ' ' || c.r == '\t':
		c.cls = breakSpace
	case isBreakAtMark(c.r):
		c.cls = breakAfter
	case gl.kind == glyphText && gl.width == 2:
		c.cls = breakWide
	default:
		c.cls = breakWord
	}
	return c
}

// isBreakAtMark は、r が Vim の 'breakat' の既定（" ^I!@*-+;:,./?"）のうち、空白とタブ文字を除いた記号かを返す。
func isBreakAtMark(r rune) bool {
	switch r {
	case '!', '@', '*', '-', '+', ';', ':', ',', '.', '/', '?':
		return true
	}
	return false
}

// allow は、prev の後ろ、cur の前を切れ目の候補にするかを返す（このファイルの doc の規則）。
// pi は phrase の次に比べる添字で、cur の位置まで進める。
//
// req: FR-385
func (b *lineBreaker) allow(prev, cur breakChar, pi *int) bool {
	switch {
	case cur.cls == breakSpace:
		return false
	case prev.cls == breakSpace:
	case prev.cls == breakAfter && cur.cls != breakAfter:
	case prev.cls == breakWide && cur.cls == breakWide:
		if b.usePh && prev.body && cur.body && !b.inPhrase(cur.off, pi) {
			return false
		}
	case prev.cls == breakWide || cur.cls == breakWide:
	default:
		return false
	}
	return !noBreakBefore(cur.r) && !noBreakAfter(prev.r)
}

// inPhrase は、off が phrase の切れ目の位置かを返す。*pi を off より前の位置の後ろまで進める。
func (b *lineBreaker) inPhrase(off int, pi *int) bool {
	i := *pi
	for i < len(b.phrase) && b.phrase[i] < off {
		i++
	}
	*pi = i
	return i < len(b.phrase) && b.phrase[i] == off
}

// fit は、走査 wk から取り出した次の文字 gl を p に置く前に呼び、gl の前が切れ目の候補で、gl から次の候補までの塊が
// 今の見た目の行に収まらず次の見た目の行になら収まるなら、p を次の見た目の行へ進める。進めたら、進める前の位置（隙間の始まり）を
// gap で返す（broke）。gl はまだ置いていない文字で、wk は gl の後ろを指す（塊の残りを数えるために複製して読む。wk は進めない）。
//
// 塊の幅は、gl を今の位置に置いたときの列で数える（タブ文字の幅もその列で決める）。gl は候補の後ろの文字なので空白でもタブ文字でもなく、
// 送っても幅は変わらない。塊の残りのタブ文字の幅は送った後に変わることがあるが、そのときも wrapper.place が右の端で切るので、
// 見た目の行が本文の幅を超えることは無い。
//
// req: FR-385
func (b *lineBreaker) fit(w wrapper, p *wrapPos, gl glyph, wk *lineWalk) (gap wrapPos, broke bool) {
	cur := b.char(gl)
	prev, cand := b.prev, b.has && b.seen
	b.prev, b.has = cur, true
	if cand {
		cand = b.allow(prev, cur, &b.pi)
	}
	if cur.cls == breakWord || cur.cls == breakWide {
		b.seen = true
	}
	if !cand || p.x <= w.rowStart(p.row) || p.x >= w.width {
		return gap, false
	}
	room, cont := w.width-p.x, w.width-w.sbw
	// 塊の幅を、塊の終わり（次の候補）に着くか、次の見た目の行にも収まらないと分かるまで数える。
	// 塊の後ろの空白（trail）は、今の見た目の行に収まるかには数え、次の見た目の行に収まるかには数えない
	// （語が収まれば送り、収まらない空白は次の見た目の行の頭へ出す。Neovim 0.12.5 と同じ）。
	unit, trail := gl.width, 0
	la := *wk
	pi := b.pi
	last := cur
	v := w.vcol(*p) + unit
	for unit-trail <= cont && la.more() {
		g := la.next(v)
		c := b.char(g)
		if b.allow(last, c, &pi) {
			break
		}
		unit += g.width
		v += g.width
		if c.cls == breakSpace {
			trail += g.width
		} else {
			trail = 0
		}
		last = c
	}
	if unit <= room || unit-trail > cont {
		return gap, false
	}
	gap = *p
	w.nextRow(p)
	return gap, true
}
