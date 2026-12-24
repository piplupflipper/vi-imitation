package command

import (
	"slices"
	"strings"

	"github.com/piplupflipper/vi-imitation/internal/command/target"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/option"
)

// 囲みの文字の t と T（HTML のタグ。FR-490、FR-491、基本設計 4.8 の「タグ」）のうち、足す文字列を決める部分である。
// 本文からタグを探す部分は internal/command/target の tag.go にある。
//
// 入力欄で受け取ったタグは、省略の書き方を展開して、開始タグの < と > の間の文字列（Surround.Former）と、終了タグの名前（Surround.Latter）に
// 分けて囲みの指定に入れる。< と > は、足すときに付ける（surroundTextOf）。タグの名前だけを替えるときは付けない（surroundReplacement）。

// jsxFileTypes は、省略の書き方の . を、class でなく className に展開するファイルの種類である（vim-sandwich の g:sandwich#jsx_filetypes）。
var jsxFileTypes = []string{"javascriptreact", "typescriptreact", "javascript.jsx", "typescript.tsx"}

// jsx は、バッファのファイルの種類が jsxFileTypes のどれかであるかを返す。
func (s *State) jsx() bool {
	if s.Ex.Options == nil {
		return false
	}
	d, _ := option.Lookup(option.FileType)
	return slices.Contains(jsxFileTypes, s.Ex.Options.Get(d).String())
}

// surroundReplacement は、見つけた囲み p を囲みの指定 next に替えるときに、替える範囲と、足す文字列を返す。
//
// タグを t に替えるときだけ、名前だけを替え、属性を残す（srtt、srbt、ビジュアルモードの srt）。そのほかの組では、囲みの全体を、
// 囲みの全体に替える。srb( は (x) に、sr(t は <p>x</p> になる。
// vim-sandwich は、srb( と srt( でタグの名前だけを括弧に替え、sr(t で < と > の無い名前を足すので、壊れたタグかタグでない文字が残る。
// 合わせていない。
//
// req: FR-491
func surroundReplacement(p target.SurroundPair, next editcmd.Surround) (target.SurroundPair, surroundText) {
	if p.Tag != nil && next.Char == 't' {
		return target.SurroundPair{Open: p.Tag.Open, Close: p.Tag.Close}, surroundText{open: next.Former, closing: next.Latter}
	}
	return p, surroundTextOf(next)
}

// tagDropsLines は、囲み p を消すときに、空白だけになった行を行ごと消すかを返す。行をまたぐタグの囲みだけで true である。
// sa が行単位の対象に、独立した行として足したタグを戻すためなので、1 行の中の組（空の行で saiwt と打って足したものや、
// 字下げのある <td></td>）では、行を残す。
//
// req: FR-491
func tagDropsLines(p target.SurroundPair) bool {
	return p.Tag != nil && p.Open.Start.Line != p.Close.End.Line
}

// expandTag は、入力欄で受け取ったタグ text の省略の書き方を展開し、開始タグの < と > の間の文字列 open と、終了タグの名前 name を返す。
//
//   - div.a.b は div class="a b"（jsx なら className="a b"）、div#x は div id="x"、a[href=x title="y z"] は a href="x" title="y z" になる
//   - 名前を省くと div になる（.a は div class="a"）
//   - 省略の書き方として読めなければ（details open のように空白を含むときなど）、text をそのまま開始タグに入れ、最初の空白までを
//     名前として終了タグに使う
//
// 名前が、タグを探すときの規則（target.IsTagName。ASCII の英字で始まり、英数字と - _ . : が続く）に合わなければ、ok は false である。
// 空白で始まる入力、"あ"、"1a"、"p<b" などで、足すと sdt で消せない。vim-sandwich はそのまま足すが、タグにならない文字を足さない。
// 展開の結果は、そのほかは vim-sandwich（autoload/sandwich/magicchar/t.vim）と同じである。ただし、[…] の中の属性の名前が className、
// element、queue、customlist のときと、[class=x] の後に .b を続けたときは、vim-sandwich の内部の変数と重なって属性が消えるか
// エラーになるので、ほかの属性と同じに扱う。
//
// req: FR-490
func expandTag(text string, jsx bool) (open, name string, ok bool) {
	b := tagBuilder{class: "class"}
	if jsx {
		b.class = "className"
	}
	if items, ok := tagItems(text); ok && b.parse(items) {
		return b.String(), b.element, target.IsTagName(b.element)
	}
	name = text
	if i := strings.IndexAny(text, " \t"); i >= 0 {
		name = text[:i]
	}
	return text, name, target.IsTagName(name)
}

// tagItems は、省略の書き方を、名前や値の文字列と、記号（. # [ ] = と、[…] の中の空白）に分ける。
// […] の外の空白と、閉じていない [ と引用符があれば、ok は false である。
func tagItems(text string) (items []string, ok bool) {
	in := false // […] の中か
	for i := 0; i < len(text); {
		stops := " \t#.["
		if in {
			stops = "] \t=\"'"
		}
		n := strings.IndexAny(text[i:], stops)
		if n < 0 {
			n = len(text) - i
		}
		if n == 0 {
			switch c := text[i]; {
			case !in && (c == ' ' || c == '\t'):
				return nil, false
			case in && (c == ' ' || c == '\t'):
				n = len(leadingBlank(text[i:]))
			case c == '"' || c == '\'':
				end := strings.IndexByte(text[i+1:], c)
				if end < 0 {
					return nil, false
				}
				n = end + 2
			default:
				in = c == '[' || in && c != ']'
				n = 1
			}
		}
		items = append(items, text[i:i+n])
		i += n
	}
	return items, !in
}

// tagOperator は、tagItems の要素 item が記号かを返す。
func tagOperator(item string) bool {
	switch item {
	case "[", "]", "#", ".", "=":
		return true
	}
	return strings.Trim(item, " \t") == ""
}

// tagAttr は、開始タグの属性 1 つである。values は空白でつなぐ（class）。
type tagAttr struct {
	name   string
	values []string
}

// tagBuilder は、省略の書き方の要素から、開始タグを組み立てる。
type tagBuilder struct {
	element string
	class   string // . が表す属性の名前（class か className）
	attrs   []*tagAttr
}

// attr は、名前 name の属性を返す。無ければ足す。
func (b *tagBuilder) attr(name string) *tagAttr {
	if i := slices.IndexFunc(b.attrs, func(a *tagAttr) bool { return a.name == name }); i >= 0 && name != "" {
		return b.attrs[i]
	}
	b.attrs = append(b.attrs, &tagAttr{name: name})
	return b.attrs[len(b.attrs)-1]
}

// parse は、要素の列を読む。省略の書き方として読めなければ false を返す。
func (b *tagBuilder) parse(items []string) bool {
	b.element = "div"
	if len(items) > 0 && !tagOperator(items[0]) {
		b.element, items = items[0], items[1:]
	}
	for len(items) > 0 {
		op := items[0]
		items = items[1:]
		switch op {
		case "#", ".":
			value := ""
			if len(items) > 0 && !tagOperator(items[0]) {
				value, items = items[0], items[1:]
			}
			if op == "#" {
				b.attr("id").values = []string{value}
			} else {
				a := b.attr(b.class)
				a.values = append(a.values, value)
			}
		case "[":
			end := slices.Index(items, "]")
			if end < 0 {
				return false
			}
			b.brackets(items[:end])
			items = items[end+1:]
		default:
			return false
		}
	}
	return true
}

// brackets は、[…] の中の要素の列から、属性を足す。値の無い属性は、値を空にする。
func (b *tagBuilder) brackets(items []string) {
	// value は、items の先頭が = なら、続く値を取る。= の後の空白は、値が無いものとして読み飛ばす。
	value := func() string {
		if len(items) == 0 || items[0] != "=" {
			return ""
		}
		items = items[1:]
		if len(items) == 0 || items[0] == "=" {
			return ""
		}
		v := items[0]
		items = items[1:]
		if tagOperator(v) {
			return ""
		}
		return v
	}
	for len(items) > 0 {
		switch {
		case items[0] == "=":
			b.attr("").values = []string{value()}
		case tagOperator(items[0]):
			items = items[1:]
		default:
			name := items[0]
			items = items[1:]
			b.attr(name).values = []string{value()}
		}
	}
}

// String は、開始タグの < と > の間の文字列を返す。引用符で囲んでいない値は " で囲む。
func (b *tagBuilder) String() string {
	out := b.element
	for _, a := range b.attrs {
		v := strings.Join(slices.DeleteFunc(slices.Clone(a.values), func(v string) bool { return v == "" }), " ")
		if len(v) < 2 || v[0] != '"' && v[0] != '\'' || v[0] != v[len(v)-1] {
			v = `"` + v + `"`
		}
		out += " " + a.name + "=" + v
	}
	return out
}
