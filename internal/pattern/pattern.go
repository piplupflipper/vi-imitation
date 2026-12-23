// Package pattern は、検索のパターンの大文字と小文字を区別するかの判定と、コンパイルを持つ（基本設計 6.7 の「大文字と小文字の区別」）。
//
// 基本設計 2 章の土台の層に置き、他のパッケージを import しない。
// 検索（internal/command/target）、Ex コマンド（internal/command/ex）、一致の色付けとスクロールバーの印（internal/editor）が、
// どれもここを通ってパターンをコンパイルするので、同じパターンについて同じ一致を指す。
// 設定の値（search.ignoreCase と search.smartCase）は読まず、呼び出し側が Case で渡す。
package pattern

import (
	"errors"
	"regexp"
	"regexp/syntax"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Pattern は、検索のパターンと、それを決めた操作の種類である。
// 直前の検索のパターン（ex.State.LastPattern）は、どこで写すときもこの値のまま写す。
type Pattern struct {
	// Text は、Go の regexp（RE2）の文法のパターンである（FR-09）。空なら、パターンは無い。
	// 打ったままの文字列で、大文字と小文字を区別しないための (?i) は足さない。画面と検索の履歴に出すのもこの文字列である。
	Text string
	// Word は、* か # がカーソルの単語から決めたパターンであることを表す。search.smartCase を見ない（FR-476）。
	Word bool
}

// Case は、大文字と小文字の区別を決める設定の値である。ゼロ値は常に区別する（本体の既定）。
type Case struct {
	// Ignore は search.ignoreCase（Vim の 'ignorecase'）、Smart は search.smartCase（Vim の 'smartcase'）の値である。
	Ignore, Smart bool
}

// Ignores は、パターン p の一致で大文字と小文字を区別しないかを返す。
// Ignore が偽なら区別する。真なら区別しないが、Smart も真で、p に大文字があれば（HasUpper）区別する。
// * と # が決めたパターン（p.Word）では、Vim と同じく Smart を見ない。
//
// req: FR-474, FR-476
func (c Case) Ignores(p Pattern) bool {
	return c.Ignore && (p.Word || !c.Smart || !HasUpper(p.Text))
}

// ignorePrefix は、大文字と小文字を区別しないように、パターンの前に足すフラグである。
// パターンの中の (?-i) は、このフラグより後にあるので優先する。
const ignorePrefix = "(?i)"

// Compile は、パターン text をコンパイルする。ignoreCase なら大文字と小文字を区別しない。
// パターンの中に書いた (?i) と (?-i) は、ignoreCase より優先する。
// 誤りの文は、足したフラグを含まず、text だけをコンパイルしたときと同じになる（Go の誤りの文は、式の全体を引用することがある）。
//
// req: FR-474
func Compile(text string, ignoreCase bool) (*regexp.Regexp, error) {
	if !ignoreCase {
		return regexp.Compile(text)
	}
	re, err := regexp.Compile(ignorePrefix + text)
	if err == nil {
		return re, nil
	}
	if _, plain := regexp.Compile(text); plain != nil {
		return nil, plain
	}
	// text だけなら正しい。フラグを足して式の大きさの上限だけを超えたときのための経路で、そうなる式は見つかっていない。
	var se *syntax.Error
	if errors.As(err, &se) {
		return nil, &syntax.Error{Code: se.Code, Expr: strings.TrimPrefix(se.Expr, ignorePrefix)}
	}
	return nil, err
}

// HasUpper は、パターン text に大文字があるかを、search.smartCase の数え方で返す。
//
//   - 文字そのものとして書いた大文字を数える。文字クラス（[A-Z]）の中と、\Q と \E の間と、ASCII でない大文字も数える
//   - 正規表現の記法の中の大文字は数えない（\S、\B、\x4A、\pL、\p{Greek}、(?P<Name>…) の名前、(?U) など）
//   - 大文字だけに一致する文字クラス（[[:upper:]]、\p{Lu}）と、その否定（[[:^upper:]]、\P{Lu}）は、大文字があるものとする。
//     (?i) を足すと小文字にも一致する（否定では大文字にも一致する）ようになり、書いた意味が失われるためである
//
// text を regexp/syntax（Perl のフラグ）と同じ順に読む。正しくないパターンの結果は決めないが、最後まで読んで返る。
//
// req: FR-474
func HasUpper(text string) bool {
	for text != "" {
		n, upper := token(text)
		if upper {
			return true
		}
		text = text[n:]
	}
	return false
}

// token は、文字クラスの外の t の先頭の 1 要素を読み、そのバイト数（1 以上）と、大文字があるかを返す。
func token(t string) (n int, upper bool) {
	switch {
	case strings.HasPrefix(t, `\Q`):
		// \E が無ければ、最後までが文字そのものになる。
		lit, rest, _ := strings.Cut(t[2:], `\E`)
		return len(t) - len(rest), strings.ContainsFunc(lit, isUpper)
	case t[0] == '\\':
		return escape(t)
	case t[0] == '[':
		return class(t)
	case strings.HasPrefix(t, "(?"):
		// (?P<Name>、(?<Name>、(?flags)、(?flags: のどれか。
		if i := strings.IndexAny(t, ">:)"); i >= 0 {
			return i + 1, false
		}
		return len(t), false
	}
	r, size := utf8.DecodeRuneInString(t)
	return size, isUpper(r)
}

// escape は、t の先頭の "\" の組を読む。大文字があるとするのは、大文字だけの \p と \P だけである。
func escape(t string) (n int, upper bool) {
	if len(t) < 2 {
		return len(t), false
	}
	switch t[1] {
	case 'x':
		if strings.HasPrefix(t[2:], "{") {
			return through(t, '}'), false
		}
		return min(4, len(t)), false // \x4A
	case 'p', 'P':
		if strings.HasPrefix(t[2:], "{") {
			n = through(t, '}')
		} else {
			_, size := utf8.DecodeRuneInString(t[2:])
			n = 2 + size // \pL
		}
		return n, onlyUpper(t[:n])
	}
	_, size := utf8.DecodeRuneInString(t[1:])
	return 1 + size, false
}

// class は、t の先頭の文字クラス（[…]）を読む。
func class(t string) (n int, upper bool) {
	i := 1
	if strings.HasPrefix(t[i:], "^") {
		i++
	}
	for first := true; i < len(t) && (first || t[i] != ']'); first = false { // 先頭の ] は文字そのもの
		rest := t[i:]
		if strings.HasPrefix(rest, "[:") {
			if j := strings.Index(rest[2:], ":]"); j >= 0 { // [:upper:]
				name := rest[:2+j+2]
				if onlyUpper("[" + name + "]") {
					return i + len(name), true
				}
				i += len(name)
				continue
			}
		}
		size, up := classChar(rest)
		i += size
		if up {
			return i, true
		}
		if len(rest) >= 2 && rest[0] == '\\' && strings.IndexByte("dDsSwWpP", rest[1]) >= 0 {
			continue // 文字の集まりなので、続く - は範囲を作らない
		}
		if r := t[i:]; len(r) >= 2 && r[0] == '-' && r[1] != ']' { // 範囲の終わり。[ でも文字そのもの
			size, up = classChar(r[1:])
			i += 1 + size
			if up {
				return i, true
			}
		}
	}
	return min(i+1, len(t)), false
}

// classChar は、文字クラスの中の t の先頭の 1 文字か "\" の組を読む。
func classChar(t string) (n int, upper bool) {
	if t[0] == '\\' {
		return escape(t)
	}
	r, size := utf8.DecodeRuneInString(t)
	return size, isUpper(r)
}

// through は、t の先頭から最初の c までのバイト数を返す。無ければ t の全体の長さを返す。
func through(t string, c byte) int {
	if i := strings.IndexByte(t, c); i >= 0 {
		return i + 1
	}
	return len(t)
}

// isUpper は、r が大文字かを返す。小文字への変換で変わる文字（Ⅷ など）も、Vim と同じく大文字とする。
func isUpper(r rune) bool { return unicode.IsUpper(r) || unicode.ToLower(r) != r }

// onlyUpper は、文字の集まり expr（\p{Lu}、[[:upper:]] など）か、その否定が、大文字だけの集まりかを返す。
// 受け付ける名前は Go の版で増える（\p{Uppercase_Letter} など）ので、名前の表を持たず、Go が解釈した文字の範囲で決める。
func onlyUpper(expr string) bool {
	re, err := syntax.Parse(expr, syntax.Perl)
	if err != nil || re.Op != syntax.OpCharClass {
		return false
	}
	return allUpper(re.Rune) || allUpper(complement(re.Rune))
}

// allUpper は、範囲（始まりと終わりの組の並び）の文字がすべて大文字かを返す。範囲が無ければ偽である。
func allUpper(ranges []rune) bool {
	for i := 0; i < len(ranges); i += 2 {
		for r := ranges[i]; r <= ranges[i+1]; r++ {
			if !isUpper(r) {
				return false
			}
		}
	}
	return len(ranges) > 0
}

// complement は、小さい順に並んだ範囲に入らない文字の範囲を返す。
func complement(ranges []rune) []rune {
	var out []rune
	next := rune(0)
	for i := 0; i < len(ranges); i += 2 {
		if next < ranges[i] {
			out = append(out, next, ranges[i]-1)
		}
		next = ranges[i+1] + 1
	}
	if next <= unicode.MaxRune {
		out = append(out, next, unicode.MaxRune)
	}
	return out
}
