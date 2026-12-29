package main

import "strings"

// この節は、デバッグ対象の出力から、端末の制御の並びを取り除く処理である。塊をまたぐ状態は session が持つ（session.stripEscapes）。

// maxEscapeLen は、途切れた制御の並びとして覚える長さの上限である（仮）。超えたら並びではないとみなし、ESC だけを捨てる。
const maxEscapeLen = 256

// stripEscapeSeqs は、text から制御の並びを取り除いたものと、末尾で途切れた並び（無ければ空）を返す。
func stripEscapeSeqs(text string) (out, rest string) {
	var b strings.Builder
	for i := 0; i < len(text); {
		if text[i] != 0x1b {
			b.WriteByte(text[i])
			i++
			continue
		}
		end := escapeEnd(text, i)
		if end < 0 {
			if len(text)-i <= maxEscapeLen {
				return b.String(), text[i:]
			}
			i++ // 長すぎる。ESC だけを捨てる
			continue
		}
		i = end
	}
	return b.String(), ""
}

// escapeEnd は、text[i] の ESC で始まる並びの次の位置（text[i:end] を捨てる）を返す。並びが text の中で終わっていなければ -1 を返す。
// 並びの形は ECMA-48（5th edition）の 5 章（エスケープシーケンス、制御シーケンス、制御文字列）に沿う（PR #423 の再レビューの推奨 3）。
//
//   - CSI（ESC [）: 引数のバイト 0x30〜0x3f と中間のバイト 0x20〜0x2f の後の、終わりのバイト 0x40〜0x7e まで。
//     途中にほかのバイト（制御文字、多バイト文字）が来たら、並びが壊れているとみなし、そのバイトの前までを捨てて本文に戻す
//   - 制御文字列（OSC の ESC ]、DCS の ESC P、SOS の ESC X、PM の ESC ^、APC の ESC _）: ST（ESC \）か BEL まで。
//     改行か別の ESC が来たら、壊れているとみなし、その前までを捨てる（行をまたいで本文を待たない）
//   - nF（ESC の後に中間のバイト 0x20〜0x2f が続き、終わりのバイト 0x30〜0x7e。文字集合を指す ESC ( B など）
//   - Fp、Fe、Fs（ESC と 0x30〜0x7e の 1 バイト）
//   - ESC の後が制御文字か多バイト文字なら、ESC だけを捨てる（文字の途中で切らず、不正な UTF-8 を作らない）
func escapeEnd(text string, i int) int {
	n := len(text)
	if i+1 >= n {
		return -1
	}
	c := text[i+1]
	switch {
	case c == '[':
		for j := i + 2; j < n; j++ {
			switch b := text[j]; {
			case b >= 0x40 && b <= 0x7e:
				return j + 1
			case b < 0x20 || b > 0x3f:
				return j
			}
		}
		return -1
	case c == ']' || c == 'P' || c == 'X' || c == '^' || c == '_':
		for j := i + 2; j < n; j++ {
			switch text[j] {
			case 0x07:
				return j + 1
			case '\n', '\r':
				return j
			case 0x1b:
				if j+1 >= n {
					return -1
				}
				if text[j+1] == '\\' {
					return j + 2
				}
				return j
			}
		}
		return -1
	case c >= 0x20 && c <= 0x2f:
		j := i + 2
		for j < n && text[j] >= 0x20 && text[j] <= 0x2f {
			j++
		}
		if j >= n {
			return -1
		}
		if b := text[j]; b >= 0x30 && b <= 0x7e {
			return j + 1
		}
		return j
	case c >= 0x30 && c <= 0x7e:
		return i + 2
	}
	return i + 1
}
