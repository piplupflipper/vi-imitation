package main

import (
	"cmp"
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// maxHoverMembers は、ホバーに出すクラスのメンバーの数の上限である（仮。FR-516）。超えた分は、数だけを出す。
const maxHoverMembers = 50

// classKinds は、メンバーを出す定義の SymbolKind である（LSP 3.17 の class、enum、interface、struct）。
var classKinds = map[int]bool{5: true, 10: true, 11: true, 23: true}

// methodKinds は、メソッドとして型を出すメンバーの SymbolKind である（LSP 3.17 の method、constructor、function、operator）。
var methodKinds = map[int]bool{6: true, 9: true, 12: true, 25: true}

// member は、ホバーに出すクラスの 1 つのメンバーである。
type member struct {
	name string
	// method は、メソッドかを表す。
	method bool
	// text は、出す行である。メソッドなら引数と戻り値の型（オーバーロードの宣言ごとに 1 行）、フィールドなら直前のコメントと定義の行である。
	text []string
	// decorators は、メソッドの型にファイルの中の宣言を使うときに、その前に出す "@" で始まる行である。
	decorators []string
	// source は、メソッドの、ファイルの中の名前のある行である。言語サーバーの説明に同じ行があるかを確かめるのに使う。フィールドでは空である。
	source string
}

// collectMembers は、クラスのシンボルの子 syms から、公開のメソッドとフィールドを、ファイルの中の順に返す。
//
// 公開かどうかは、python が true（Python の文書）なら、名前が "_" で始まらないことで決め、"__init__" は含める。
// ほかの言語では、言語サーバーが返したメンバーをすべて公開とみなす。メソッドとフィールドのほかの子（入れ子のクラスなど）は含めない。
//
// メソッドの型は、文書 h のメソッドの名前の位置で textDocument/hover を並べて送り、応答から作る（signatures）。
// 送るのは、先頭の maxHoverMembers 個のメンバーのうちのメソッドだけである。オーバーロードの宣言は、同じ名前のメソッドとまとめて 1 個と数える
// （ty 0.0.39 と vtsls 0.3.0 は、宣言ごとに 1 つのシンボルを返す。2026-12-29 に確認）。
// 応答に型が無いか（ty 0.0.39 は、プロパティに "property" だけを返す）、ctx が終わるまでに届かなければ、ファイルの中の宣言を使う。
// 誤りは、最初の 1 つだけを返す。誤りがあっても、メンバーはすべて返す。
//
// req: FR-516
func collectMembers(ctx context.Context, h *heldDoc, syms []documentSymbol, comment [2]string, python bool) ([]member, error) {
	var public []documentSymbol
	for _, s := range syms {
		if s.SelectionRange == nil || !methodKinds[s.Kind] && !variableKinds[s.Kind] {
			continue
		}
		if python && strings.HasPrefix(s.Name, "_") && s.Name != "__init__" {
			continue
		}
		public = append(public, s)
	}
	slices.SortStableFunc(public, func(a, b documentSymbol) int {
		p, q := a.SelectionRange.Start, b.SelectionRange.Start
		return cmp.Or(cmp.Compare(p.Line, q.Line), cmp.Compare(p.Character, q.Character))
	})
	// フィールドには行の全体を出すので、ほかのメンバーと同じ行にあるフィールドは、行の先頭のメンバーだけを残す。
	// TypeScript の、コンストラクターの引数で宣言したプロパティ（"constructor(public owner: string)"）が、これに当たる。
	line := -1
	public = slices.DeleteFunc(public, func(s documentSymbol) bool {
		same := s.SelectionRange.Start.Line == line && !methodKinds[s.Kind]
		line = s.SelectionRange.Start.Line
		return same
	})
	members := make([]member, len(public))
	hovers := make([]*request, len(public))
	var first error
	var count memberCount
	for i, s := range public {
		m := &members[i]
		m.name, m.method = s.Name, methodKinds[s.Kind]
		within := count.add(m)
		if !m.method {
			m.text = definitionLines(h.lines, h.lines.rangeFromLSP(s.whole(), h.enc), comment)
			continue
		}
		var decl string
		m.decorators, decl, m.source = declaration(h, &s, comment, python)
		m.text = []string{decl}
		if !within || first != nil {
			continue
		}
		hovers[i], first = h.send(lspHover, func(c *serverCapabilities) bool { return provides(c.HoverProvider) },
			textDocumentPositionParams{TextDocument: textDocumentIdentifier{URI: h.uri}, Position: s.SelectionRange.Start})
	}
	for i, r := range hovers {
		if r == nil {
			continue
		}
		var res *hoverResult
		if err := r.wait(ctx, &res); err != nil {
			first = cmp.Or(first, err)
			continue
		}
		if res == nil {
			continue
		}
		text, _ := hoverText(res.Contents)
		if sigs := signatures(firstCode(text), nameAt(h, public[i].SelectionRange)); len(sigs) > 0 {
			members[i].text, members[i].decorators = sigs, nil
		}
	}
	if first != nil {
		first = fmt.Errorf("members: %w", first)
	}
	return members, first
}

// memberCount は、メンバーの数を、同じ名前のメソッドを 1 個として数える。
type memberCount struct {
	n int
	// methods は、数えたメソッドの名前から、maxHoverMembers 個までに入ったかへの対応である。
	methods map[string]bool
}

// add は、m を数え、maxHoverMembers 個までに入るかを返す。
func (c *memberCount) add(m *member) bool {
	if within, ok := c.methods[m.name]; ok && m.method {
		return within
	}
	c.n++
	within := c.n <= maxHoverMembers
	if m.method {
		if c.methods == nil {
			c.methods = map[string]bool{}
		}
		c.methods[m.name] = within
	}
	return within
}

// whole は、シンボルの定義の全体の範囲を返す。無ければ名前の範囲を返す。SelectionRange が nil でないシンボルについて呼ぶ。
func (s *documentSymbol) whole() lspRange {
	if s.Range != nil {
		return *s.Range
	}
	return *s.SelectionRange
}

// nameAt は、文書 h の範囲 rg の始まりにある識別子を返す。
// シンボルの Name は、識別子と違うことがある（gopls の "(*Shop).Find"、lua-language-server の "Shop:find"）ので、本文から得る。
func nameAt(h *heldDoc, rg *lspRange) string {
	p, _ := h.lines.fromLSP(rg.Start, h.enc)
	return wordAt(h.lines[p.Line], p.Byte)
}

// kindPrefix は、言語サーバーが宣言の前に付ける種類の表示である（pyright と vtsls の "(method) "）。
var kindPrefix = regexp.MustCompile(`^\([a-z][a-z ]*\) `)

// signatures は、言語サーバーの説明のコード code から、name の関数の宣言を、1 つずつ 1 行につないで返す。
// 宣言は、オーバーロードがあれば複数になる。name の直後に引数の括弧のある宣言が無ければ nil を返す。
//
// req: FR-516
func signatures(code, name string) []string {
	if name == "" {
		return nil
	}
	called := regexp.MustCompile(`(^|[^\pL\pN_])` + regexp.QuoteMeta(name) + `\s*[(<\[]`)
	var out []string
	for _, l := range logicalLines(strings.Split(code, "\n")) {
		if l = kindPrefix.ReplaceAllString(l, ""); called.MatchString(l) {
			out = append(out, l)
		}
	}
	return out
}

// logicalLines は、括弧の中で改行された行と、字下げして続けた行（lua-language-server の "  -> string"）を、前の行につなぐ。空の行は除く。
func logicalLines(ls []string) []string {
	var out []string
	depth := 0
	for _, l := range ls {
		t := strings.TrimSpace(l)
		if t == "" {
			continue
		}
		if n := len(out) - 1; n >= 0 && (depth > 0 || t != strings.TrimRight(l, " \t\r")) {
			out[n] = joinCode(out[n], t)
		} else {
			out, depth = append(out, t), 0
		}
		depth += bracketDepth(t)
	}
	return out
}

// joinCode は、改行された宣言の行 a の後ろに、続きの行 b をつなぐ。括弧の内側には空白を置かず、閉じる括弧の前のカンマは除く。
func joinCode(a, b string) string {
	switch {
	case strings.ContainsRune(")]}", rune(b[0])):
		return strings.TrimSuffix(a, ",") + b
	case strings.HasSuffix(a, "("), strings.HasSuffix(a, "["):
		return a + b
	}
	return a + " " + b
}

// eachCode は、s の文字のうち、文字列の外にあるものを、先頭から f へ渡す。f が false を返したら終わる。
// 同じ行に閉じる引用符が無いか、閉じる引用符の直後が識別子の文字なら（Rust の <'a>(x: &'a str)）、文字列の始まりとみなさない。
func eachCode(s string, f func(i int, r rune) bool) {
	skip := 0
	for i, r := range s {
		if i < skip {
			continue
		}
		if r == '"' || r == '\'' || r == '`' {
			if n := quoted(s[i:]); n > 0 {
				skip = i + n
				continue
			}
		}
		if !f(i, r) {
			return
		}
	}
}

// quoted は、引用符で始まる s の先頭の文字列の長さ（引用符を含むバイト数）を返す。文字列とみなさなければ 0 を返す。
func quoted(s string) int {
	for i := 1; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case s[0]:
			if next, _ := utf8.DecodeRuneInString(s[i+1:]); next == '_' || unicode.IsLetter(next) || unicode.IsDigit(next) {
				return 0
			}
			return i + 1
		}
	}
	return 0
}

// bracketDepth は、s の開く括弧の数から閉じる括弧の数を引いて返す。文字列の中の括弧は数えない。
func bracketDepth(s string) int {
	n := 0
	eachCode(s, func(_ int, r rune) bool {
		switch r {
		case '(', '[':
			n++
		case ')', ']':
			n--
		}
		return true
	})
	return n
}

// declaration は、文書 h の中のメソッド s の宣言の、引数と戻り値の型までを、1 行につないで decl に返す。本体と、コメントは除く。
// decorators は、宣言の前にある "@" で始まる行（デコレーター）、source は、名前のある行である。
//
// 宣言の終わりは、括弧の対応で決める。maxDefinitionLines 行までに閉じなければ、名前のある行だけにする。
// comment は、コメントの記号の前と後ろで、分からなければ空である。python は、本体が ":" で始まる言語かを表す（trimBody）。
//
// req: FR-516
func declaration(h *heldDoc, s *documentSymbol, comment [2]string, python bool) (decorators []string, decl, source string) {
	at := h.lines.rangeFromLSP(*s.SelectionRange, h.enc).Start.Line
	for _, l := range h.lines[min(h.lines.rangeFromLSP(s.whole(), h.enc).Start.Line, at):at] {
		if l = strings.TrimSpace(l); strings.HasPrefix(l, "@") {
			decorators = append(decorators, l)
		}
	}
	source = strings.TrimSpace(h.lines[at])
	decl = cutComment(source, comment[0])
	joined, depth := decl, bracketDepth(decl)
	for _, l := range h.lines[at+1 : min(at+maxDefinitionLines, len(h.lines))] {
		if depth <= 0 {
			break
		}
		if l = cutComment(strings.TrimSpace(l), comment[0]); l != "" {
			joined = joinCode(joined, l)
			depth += bracketDepth(l)
		}
	}
	if depth <= 0 {
		decl = joined
	}
	return decorators, trimBody(decl, python), source
}

// cutComment は、行 l の、コメントの記号 mark から後ろを除く。文字列の中の記号は数えない。mark が空なら l のまま返す。
func cutComment(l, mark string) string {
	cut := len(l)
	eachCode(l, func(i int, _ rune) bool {
		if mark == "" || !strings.HasPrefix(l[i:], mark) {
			return true
		}
		cut = i
		return false
	})
	return strings.TrimRight(l[:cut], " \t")
}

// trimBody は、関数の宣言 decl の、引数の括弧より後ろにある、本体の始まりから後ろを除く。引数の括弧が無いか、閉じていなければ decl のまま返す。
//
// 本体の始まりは、python が true なら、括弧の外の最初の ":" である。後ろのコメントも一緒に除かれる。
// ほかの言語では、最初の "{" か ";" とする。ただし、型の一部の "{"（":"、"|"、"&" の後ろの TypeScript のオブジェクトの型と、
// Go の "interface{}" のように後ろに何かが続く "{}"）は、対応する "}" まで読み飛ばす。末尾の ":" は、どの言語でも除く。
func trimBody(decl string, python bool) string {
	params, ok := parameters(decl)
	if !ok {
		return decl
	}
	from := strings.Index(decl, "(") + len(params) + 2
	rest := decl[from:]
	cut, depth, braces := len(rest), 0, 0
	eachCode(rest, func(i int, r rune) bool {
		switch {
		case braces > 0:
			braces += strings.Count(string(r), "{") - strings.Count(string(r), "}")
		case strings.ContainsRune("([", r):
			depth++
		case strings.ContainsRune(")]", r):
			depth--
		case depth > 0:
		case python && r == ':', !python && r == ';':
			cut = i
		case !python && r == '{':
			before, after := strings.TrimRight(rest[:i], " "), strings.TrimSpace(rest[i+1:])
			if strings.HasSuffix(before, ":") || strings.HasSuffix(before, "|") || strings.HasSuffix(before, "&") ||
				strings.HasPrefix(after, "}") && after != "}" {
				braces = 1
			} else {
				cut = i
			}
		}
		return cut == len(rest)
	})
	return strings.TrimRight(strings.TrimSuffix(decl[:from+cut], ":"), " ")
}

// memberLines は、メンバーの行を並べて返す。言語サーバーの説明 text に既にあるメンバーは除く。class は、カーソルの位置のクラスの名前である。
//
// メソッドの型の行は、既に出したものを除く。オーバーロードのシンボルが宣言ごとに分かれ、どのシンボルの説明にも複数の宣言が入る
// 言語サーバーで、同じ行を繰り返さないためである（ty 0.0.39 は、n 番目の宣言に、1 番目から n 番目までの型を返す）。
//
// maxHoverMembers 個を超えたら、残りの数を最後の行に書く。数は、除いた後のメンバーを、memberCount と同じく数えたものである。
//
// req: FR-516
func memberLines(ms []member, text, class string) []string {
	have := map[string]bool{}
	for _, l := range strings.Split(text, "\n") {
		have[squeeze(l)] = true
	}
	code := logicalLines(strings.Split(firstCode(text), "\n"))
	seen := map[string]bool{}
	var count memberCount
	var out []string
	for _, m := range ms {
		ls := m.text
		if m.method {
			if m.source != "" && have[squeeze(m.source)] {
				continue
			}
			ls = nil
			for _, l := range m.text {
				if k := squeeze(l); !have[k] && !seen[k] && (m.name != "__init__" || !constructs(code, class, l)) {
					seen[k] = true
					ls = append(ls, l)
				}
			}
			if len(ls) == 0 {
				continue
			}
			ls = slices.Concat(m.decorators, ls)
		} else if !slices.ContainsFunc(ls, func(l string) bool { return !have[squeeze(l)] }) {
			continue
		}
		if count.add(&m) {
			out = append(out, ls...)
		}
	}
	if rest := count.n - maxHoverMembers; rest > 0 {
		out = append(out, fmt.Sprintf("（ほか %d 個）", rest))
	}
	return out
}

// squeeze は、行を比べるために、空白の並びを 1 つの空白にし、両端の空白と末尾の区切りを除く。
// gopls は、構造体のフィールドの行を、ファイルの中と違う幅でそろえて返す。
func squeeze(l string) string {
	return strings.TrimRight(strings.Join(strings.Fields(l), " "), ",;")
}

// constructs は、言語サーバーの説明のコード code に、メソッド __init__ の宣言 init と同じ引数の、クラス class の呼び出しの形
// （"class Shop(owner: str)"）があるかを返す。init の最初の引数（self）は、呼び出しの形に無いので除いて比べる。
func constructs(code []string, class, init string) bool {
	params, ok := parameters(init)
	if !ok || class == "" {
		return false
	}
	_, params, _ = strings.Cut(params, ",")
	return slices.ContainsFunc(code, func(l string) bool {
		_, call, ok := strings.Cut(l, "class "+class+"(")
		got, closed := parameters("(" + call)
		return ok && closed && got == strings.TrimSpace(params)
	})
}

// parameters は、宣言 decl の最初の括弧の中を返す。括弧が無いか、閉じていなければ ok は false である。
func parameters(decl string) (params string, ok bool) {
	start := strings.Index(decl, "(")
	if start < 0 {
		return "", false
	}
	depth := 0
	eachCode(decl[start:], func(i int, r rune) bool {
		depth += bracketDepth(string(r))
		if depth == 0 {
			params, ok = decl[start+1:start+i], true
		}
		return !ok
	})
	return params, ok
}
