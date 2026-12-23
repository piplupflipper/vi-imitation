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
	return exprAt(b.Line(p.Cursor.Line), p.Cursor.Byte)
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
//
// req: FR-481
func exprAt(line string, at int) (string, error) {
	if at < 0 || at >= len(line) {
		return "", errNoExpression
	}
	for at > 0 && !utf8.RuneStart(line[at]) {
		at--
	}
	end := at + len(line[at:]) - len(strings.TrimLeftFunc(line[at:], identRune))
	start := identStart(line, at)
	if end == at || startsWithDigit(line[start:end]) {
		return "", errNoExpression
	}
	for {
		head := line[:start]
		switch {
		case strings.HasSuffix(head, "->"), strings.HasSuffix(head, ".#"), strings.HasSuffix(head, "::") && identStart(head, len(head)-2) < len(head)-2:
			return "", errPartialExpression
		case strings.HasSuffix(head, ".."), !strings.HasSuffix(head, "."):
			return line[start:end], nil
		}
		dot := len(strings.TrimSuffix(strings.TrimSuffix(head, "."), "?"))
		prev := identStart(line, dot)
		if prev == dot || startsWithDigit(line[prev:dot]) {
			return "", errPartialExpression
		}
		start = prev
	}
}
