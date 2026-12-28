// Package listtext は、一覧の部品（ファインダーなど）の、項目の表示の文字列と、絞り込みの入力を整える。
//
// CleanLabel は、項目の表示の文字列を、部品に入れられる形にする。
// ParseQuery は、絞り込みの入力を、大文字と小文字を区別するかを決めた語の列にする。
//
// 拡張機能の側の共有の部品で、標準の拡張機能（ファジーファインダー、git、LSP、DAP）が使う。
// 基本設計 2 章の土台の層（ext と同じ層）に置き、標準ライブラリだけを import する（ext も import しない）。
//
// 語が項目に一致するかの判定、点数、並べ替えは持たない。
// 対象にする範囲と並びが一覧ごとに違うので、呼び出す側が Term から決める。
package listtext

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// CleanLabel は、項目の表示の文字列 s の、部品に入れられない改行（\r と \n）を空白に、不正な UTF-8 を U+FFFD に置き換える。
//
// 置き換えるのはこの 2 つだけで、ほかの文字は残す。
// タブと、NUL（\x00）や ESC（\x1b）などの制御文字も残すので、除きたければ呼び出す側で除く。
//
// ext.ViewComponent の Validate は、Label に改行を含む項目を誤りにする。
// ファイルの名前やコマンドの出力のように、改行と不正な UTF-8 を含みうる文字列は、これで整えてから ext.ViewItem の Label に入れる。
//
// \r と \n は 1 文字ずつ空白にするので、\r\n は空白 2 つになる。
// 不正な UTF-8 は、続いたバイトをまとめて 1 つの U+FFFD にするので、バイトの長さが変わりうる。
// ext.ViewItem の Highlights のバイトの位置は、返した文字列の上で数える。
func CleanLabel(s string) string {
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "�")
	}
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' {
			return ' '
		}
		return r
	}, s)
}

// Term は、絞り込みの入力の 1 つの語である。ParseQuery が作る。
type Term struct {
	// Runes は、語の文字である。1 文字以上ある。Exact が false なら、小文字にしてある。
	Runes []rune
	// Exact は、大文字と小文字を区別することを表す（語に大文字がある）。
	// false なら、比べる相手の文字を unicode.ToLower で小文字にしてから Runes と比べる。
	Exact bool
}

// ParseQuery は、入力 q を空白で区切った語の列にする。空白だけなら空である。
//
// 語に大文字が無ければ大文字と小文字を区別せず、あれば区別する（fzf と ripgrep の smart case）。
// 判定は語ごとに行うので、「Foo bar」では Foo だけが区別する。
func ParseQuery(q string) []Term {
	var out []Term
	for _, f := range strings.Fields(q) {
		t := Term{Runes: []rune(f)}
		for _, r := range t.Runes {
			if unicode.IsUpper(r) {
				t.Exact = true
				break
			}
		}
		if !t.Exact {
			for i, r := range t.Runes {
				t.Runes[i] = unicode.ToLower(r)
			}
		}
		out = append(out, t)
	}
	return out
}
