package complete

import (
	"unicode/utf8"

	"github.com/piplupflipper/vi-imitation/internal/editcmd"
)

// 候補を入れるキー。
var (
	keyBS  = editcmd.Special(editcmd.CodeBackspace)
	keyDel = editcmd.Special(editcmd.CodeDelete)
)

// Units は、マクロの再生で、記録した <BS> と <Del> の 1 つが消す単位である（基本設計 6.3 の「アンドゥの単位と記録」）。
// Prev は text の at の前の 1 単位の始まりを、Next は at からの 1 単位の終わりを返す（端なら at のまま）。
// 入力の先のキーの解釈と同じ単位にする。nil なら 1 符号位置である（バッファのインサートモードの <BS> と <Del>）。
type Units struct {
	Prev, Next func(text string, at int) int
}

// prev は、text の at の前の 1 単位の始まりを返す。
func (u Units) prev(text string, at int) int {
	if u.Prev != nil {
		return u.Prev(text, at)
	}
	_, size := utf8.DecodeLastRuneInString(text[:at])
	return at - size
}

// next は、text の at からの 1 単位の終わりを返す。
func (u Units) next(text string, at int) int {
	if u.Next != nil {
		return u.Next(text, at)
	}
	_, size := utf8.DecodeRuneInString(text[at:])
	return at + size
}

// ReplaceKeys は、1 行の中身 text のカーソル at の周りの範囲 [start, end) を ins で置き換えるキーの列を返す（FR-297）。
// keys は、その場で解釈させる列で、<BS> と <Del> の 1 つで 1 符号位置を消す。
// record は、マクロに記録する列で、再生ではキーを入力の先の解釈に通すので、<BS> と <Del> を units の単位で数える
// （PR #428 の再レビューの必須。REPL の入力の行は結合文字を前の文字と一緒にした 1 文字を消すので、符号位置で数えると、
// "x é" の "é"（e と U+0301）を置き換えた記録の再生が、前の空白まで消した）。
// 範囲の始まりが 1 単位の途中にあれば、その単位の始まりまで消してから、消しすぎた分を入れ直す。
// 範囲の終わりが 1 単位の途中にあれば、その単位の終わりまで消す。どちらでも、その場と再生で同じ中身になる。
// units が 1 符号位置なら、record と keys は同じ列になる。
//
// req: FR-297
func ReplaceKeys(text string, start, at, end int, ins string, units Units) (record, keys []editcmd.Key) {
	from := at
	for from > start {
		from = units.prev(text, from)
		record = append(record, keyBS)
	}
	to := at
	for to < end {
		to = units.next(text, to)
		record = append(record, keyDel)
	}
	for range utf8.RuneCountInString(text[from:at]) {
		keys = append(keys, keyBS)
	}
	for range utf8.RuneCountInString(text[at:to]) {
		keys = append(keys, keyDel)
	}
	var typed []editcmd.Key
	for _, r := range text[from:start] + ins {
		typed = append(typed, editcmd.Rune(r))
	}
	return append(record, typed...), append(keys, typed...)
}
