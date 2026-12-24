package main

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/ext/server"
)

// この節は、式の評価（debug.evaluate。evaluate.go）とウォッチ式への追加（debug.watch）が使う式を、エディタの側から取り出す処理である。

// 式を取り出せないことを、利用者に知らせる文である。
var (
	errNoExpression      = errors.New("カーソルの位置に式が無い")
	errEmptySelection    = errors.New("選んだ範囲に式が無い")
	errPartialExpression = errors.New("カーソルの手前が変数の名前でない（添字や関数の呼び出しなど）ので、式を決められない。ビジュアルモードで式を選ぶ")
	// errNoText は、本体がバッファを送っていないので式を取り出せないことを表す。理由は本体が知らせるので、拡張機能からは知らせない。
	errNoText = errors.New("the buffer is not available")
)

// expression は、操作の引数 p から式を取り出す。コマンドラインの引数（:debug.evaluate 式）、選んだ範囲（ビジュアルモード）、
// カーソルの位置（exprAt）の順に、あるものを使う。選んだ範囲と引数は、改行を空白にし、前後の空白を除く。
//
// req: FR-481, FR-482, FR-483
func expression(b *server.Buffer, p *ext.ProviderInvokeParams) (string, error) {
	text, err := argsText(p)
	if err != nil {
		return "", err
	}
	if text = strings.TrimSpace(flatten(text)); text != "" {
		return text, nil
	}
	if b == nil {
		return "", errNoText
	}
	if p.Range != nil {
		text, err = b.Slice(*p.Range)
		if err != nil {
			return "", err
		}
		if text = strings.TrimSpace(flatten(text)); text == "" {
			return "", errEmptySelection
		}
		return text, nil
	}
	if p.Cursor.Line < 0 || p.Cursor.Line >= b.LineCount() {
		return "", errNoExpression
	}
	line := b.Line(p.Cursor.Line)
	expr, start, err := exprAt(line, p.Cursor.Byte)
	if err == nil && strings.TrimSpace(line[:start]) == "" && continued(b.Line, p.Cursor.Line) {
		return "", errPartialExpression
	}
	return expr, err
}

// continued は、行 line の頭の名前へ、前の行から式が続くかを返す。前の行へさかのぼり、コメントを除いてコードの残る最初の行の終わりが
// つなぎ（endsWithJoint）なら、続くとみなす。空の行とコメントだけの行は飛ばす。at は、行の番号から行の中身を返す関数である。
// Go は、「.」を行の終わりに置く形でしか、つなぎの所で式を改行できない。次の行の名前だけを評価すると、別の変数の値を黙って出しうる。
//
//   - 行からは、「//」以降、行の頭か空白の後の「#」以降、「/* … */」を除く（stripComments）
//   - 「*/」で終わり、その行で始まっていないコメントは、「/*」のある行まで飛ばす。間の文がピリオドで終わっていても、つなぎとみなさない
//   - 「*」の後が空白か行の終わりの行は、コメントの途中の行として飛ばす
//
// 構文木を持たないので、次の形は見分けられない。改行した式は、選んで評価するのが確実である。
//
//   - 続くのに評価する: 文字列の中に「//」「/*」か、空白の後の「#」のある行（get("http://x").）がつなぎで終わるとき。
//     「* b.」のように掛け算で始まる行がつなぎで終わるとき。名前の手前に「/* c */ val」のようにコメントがあるとき
//   - 続かないのに断る: 印の無い文の行（「*」を付けない複数行のコメントや docstring の途中、「--」のコメント）がピリオドで終わり、
//     その次の行の名前を評価するとき
//
// req: FR-481
func continued(at func(int) string, line int) bool {
	for i := line - 1; i >= 0; i-- {
		code, inComment := stripComments(at(i))
		for inComment {
			if i--; i < 0 {
				return false
			}
			if strings.Contains(at(i), "/*") {
				code, inComment = stripComments(at(i))
			}
		}
		if code == "" || code == "*" || strings.HasPrefix(code, "* ") || strings.HasPrefix(code, "*\t") {
			continue
		}
		return endsWithJoint(code)
	}
	return false
}

// stripComments は、行 s からコメントと前後の空白を除いた残りを返す。inComment は、前の行から続くコメントを閉じただけの行（「*/」で終わる）で、
// 残りがまだ決まらないことを表す。
func stripComments(s string) (code string, inComment bool) {
	for i := 0; i < len(s); i++ {
		switch {
		case strings.HasPrefix(s[i:], "/*"):
			n := strings.Index(s[i+2:], "*/")
			if n < 0 {
				return strings.TrimSpace(s[:i]), false // 次の行へ続くコメントの始まり
			}
			s = s[:i] + s[i+2+n+2:]
			i--
		case strings.HasPrefix(s[i:], "*/"):
			if strings.TrimSpace(s[i+2:]) == "" {
				return "", true
			}
			s, i = s[i+2:], -1
		case strings.HasPrefix(s[i:], "//"), s[i] == '#' && (i == 0 || s[i-1] == ' ' || s[i-1] == '\t'):
			return strings.TrimSpace(s[:i]), false
		}
	}
	return strings.TrimSpace(s), false
}

// endsWithJoint は、コメントと前後の空白を除いた行 prev の終わりが、つなぎ（「.」「?.」「->」「::」）かを返す。
// 「..」と「...」、小数の「1.」、空白の後の「->」（ラムダ式の矢印）はつなぎではない。
func endsWithJoint(prev string) bool {
	switch {
	case strings.HasSuffix(prev, "::"):
		return true
	case strings.HasSuffix(prev, "->"):
		return !strings.HasSuffix(prev, " ->") && !strings.HasSuffix(prev, "\t->")
	case strings.HasSuffix(prev, ".."), !strings.HasSuffix(prev, "."):
		return false
	}
	dot := len(prev) - 1
	start := identStart(prev, dot)
	return start == dot || !startsWithDigit(prev[start:dot]) || strings.HasSuffix(prev[:start], ".") // t.0. の 0 は数値でない
}

// identRune は、r が識別子の文字か（Unicode の文字、数字、_、$）を返す。
// 前の文字に重なる結合文字（濁点を分けて書いた「か゛」の濁点など）も、名前の途中で切らないように含める。
func identRune(r rune) bool {
	return r == '_' || r == '$' || unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r)
}

// identStart は、line の end の直前まで続く識別子の始まりの位置を返す。直前が識別子の文字でなければ end である。
func identStart(line string, end int) int {
	return len(strings.TrimRightFunc(line[:end], identRune))
}

// isNamePath は、式 expr が、識別子を「.」と「?.」でつないだだけの形（long、user.profile.name、user?.name）かを返す。
// 値のポップアップの K（valuePopup）が、評価し直してよい式かを決めるのに使う。関数の呼び出し、代入、演算子、添字、空白を含む式は、
// 評価がデバッグ対象の値を変えうるか、変えないと言い切れないので、false にする。
func isNamePath(expr string) bool {
	for _, name := range strings.Split(strings.ReplaceAll(expr, "?.", "."), ".") {
		if name == "" || startsWithDigit(name) || identStart(name, len(name)) != 0 {
			return false
		}
	}
	return true
}

// startsWithDigit は、s が数字で始まる（識別子でなく数値である）かを返す。
func startsWithDigit(s string) bool {
	r, _ := utf8.DecodeRuneInString(s)
	return unicode.IsDigit(r)
}

// exprAt は、行 line のバイトの位置 at にある識別子と、その手前に「.」か「?.」でつながる識別子をつないだ式を返す
// （user.profile.name の profile の上なら user.profile）。at が識別子の上に無いときと、数値の上のときは errNoExpression を返す。
//
// つなぎの手前が識別子でないとき（foo().bar、a[0].b、行の先頭の .bar）は、bar だけを評価すると別の変数の値を黙って出しうるので、
// errPartialExpression を返す。「->」と「::」でつながる名前（C の p->x など）と、「.#」の名前（JavaScript の this.#x）も、
// 手前を落とした式になるので同じに扱う。「..」に続く名前（...args、0..n）は、つなぎではないので、その名前だけを式にする。
// つなぎの後ろに空白のある式（b. val）は見分けられず、val だけを式にする。
// 式が行の頭から始まるとき、前の行から続いているかは、呼び出し側が start（式の始まりのバイトの位置）と continued で確かめる。
//
// req: FR-481
func exprAt(line string, at int) (expr string, start int, err error) {
	if at < 0 || at >= len(line) {
		return "", 0, errNoExpression
	}
	for at > 0 && !utf8.RuneStart(line[at]) {
		at--
	}
	end := at + len(line[at:]) - len(strings.TrimLeftFunc(line[at:], identRune))
	start = identStart(line, at)
	if end == at || startsWithDigit(line[start:end]) {
		return "", 0, errNoExpression
	}
	for {
		head := line[:start]
		switch {
		case strings.HasSuffix(head, "->"), strings.HasSuffix(head, ".#"), strings.HasSuffix(head, "::") && identStart(head, len(head)-2) < len(head)-2:
			return "", 0, errPartialExpression
		case strings.HasSuffix(head, ".."), !strings.HasSuffix(head, "."):
			return line[start:end], start, nil
		}
		dot := len(strings.TrimSuffix(strings.TrimSuffix(head, "."), "?"))
		prev := identStart(line, dot)
		if prev == dot || startsWithDigit(line[prev:dot]) {
			return "", 0, errPartialExpression
		}
		start = prev
	}
}
