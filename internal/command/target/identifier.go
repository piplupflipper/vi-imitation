package target

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
)

// IdentifierAt は、カーソルの位置 at の文字を含む識別子（Unicode の文字、数字、_ の続く範囲）を返す。
// at の文字が識別子の文字でなければ（空白、記号、行末、空の行）、隣に識別子があっても空を返す。
//
// * と #（WordPattern）と違い、漢字とひらがなのように文字の種類が変わる所では切らない。名前の変更（<leader>ln）が、コマンドラインに
// 入れる現在の名前に使うためである。名前の一部だけを入れると、直さずに <CR> を打ったときに、その一部の名前へ変わる。
//
// LSP の拡張機能は、新しい名前が今の名前と同じかを、同じ取り方の関数（cmd/vi-imitation-ext-lsp の wordAt）で判定する。
// 片方だけを変えると、直さずに打った <CR> で名前が変わる。cmd/vi-imitation-ext-lsp の TestRenameUnchangedName が、2 つの結果を比べる。
//
// req: FR-520
func IdentifierAt(b *buffer.Buffer, at buffer.Position) string {
	line := b.Line(at.Line)
	r, _ := utf8.DecodeRuneInString(line[at.Byte:])
	if !isIdentifierRune(r) {
		return ""
	}
	other := func(r rune) bool { return !isIdentifierRune(r) }
	start := 0
	if i := strings.LastIndexFunc(line[:at.Byte], other); i >= 0 {
		_, n := utf8.DecodeRuneInString(line[i:])
		start = i + n
	}
	if n := strings.IndexFunc(line[at.Byte:], other); n >= 0 {
		return line[start : at.Byte+n]
	}
	return line[start:]
}

// isIdentifierRune は、r が識別子の文字（Unicode の文字、10 進の数字、_）かを返す。
func isIdentifierRune(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }
