package main

import (
	"cmp"
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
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
	// text は、出す行である。メソッドなら引数と戻り値の型、フィールドなら直前のコメントと定義の行である。
	text []string
	// source は、メソッドの、ファイルの中の宣言を 1 行につないだものである。言語サーバーの説明に同じ行があるかを確かめるのに使う。
	// フィールドでは空である。
	source string
}

// collectMembers は、クラスのシンボルの子 syms から、公開のメソッドとフィールドを、ファイルの中の順に返す。
//
// 公開かどうかは、python が true（Python の文書）なら、名前が "_" で始まらないことで決め、"__init__" は含める。
// ほかの言語では、言語サーバーが返したメンバーをすべて公開とみなす。メソッドとフィールドのほかの子（入れ子のクラスなど）は含めない。
//
// メソッドの型は、文書 h のメソッドの名前の位置で textDocument/hover を並べて送り、応答から作る（signatures）。
// 送るのは、先頭の maxHoverMembers 個のメンバーのうちのメソッドだけである。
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
	for i, s := range public {
		members[i].name = s.Name
		if !methodKinds[s.Kind] {
			members[i].text = definitionLines(h.lines, h.lines.rangeFromLSP(s.whole(), h.enc), comment)
			continue
		}
		members[i].text, members[i].source = declaration(h, &s)
		if i >= maxHoverMembers || first != nil {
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
			members[i].text = sigs
		}
	}
	if first != nil {
		first = fmt.Errorf("members: %w", first)
	}
	return members, first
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

// bracketDepth は、s の開く括弧の数から閉じる括弧の数を引いて返す。文字列とコメントの中の括弧も数える。
func bracketDepth(s string) int {
	n := 0
	for _, r := range s {
		switch r {
		case '(', '[':
			n++
		case ')', ']':
			n--
		}
	}
	return n
}

// declaration は、文書 h の中のメソッド s の宣言を、1 行につないで decl に返す。
// text は、宣言の前にある "@" で始まる行（デコレーター）の後ろに、decl を付けたものである。
// 宣言の終わりは、括弧の対応で決める。maxDefinitionLines 行までに閉じなければ（文字列の中に括弧があるときなど）、名前のある行だけにする。
// 本体の始まりの ":" と "{" は除く。
func declaration(h *heldDoc, s *documentSymbol) (text []string, decl string) {
	at := h.lines.rangeFromLSP(*s.SelectionRange, h.enc).Start.Line
	for _, l := range h.lines[min(h.lines.rangeFromLSP(s.whole(), h.enc).Start.Line, at):at] {
		if l = strings.TrimSpace(l); strings.HasPrefix(l, "@") {
			text = append(text, l)
		}
	}
	decl = strings.TrimSpace(h.lines[at])
	depth := bracketDepth(decl)
	joined := decl
	for _, l := range h.lines[at+1 : min(at+maxDefinitionLines, len(h.lines))] {
		if depth <= 0 {
			break
		}
		if l = strings.TrimSpace(l); l != "" {
			joined = joinCode(joined, l)
			depth += bracketDepth(l)
		}
	}
	if depth <= 0 {
		decl = joined
	}
	for _, end := range []string{"{}", "{", ":"} {
		if cut, ok := strings.CutSuffix(decl, end); ok {
			decl = strings.TrimRight(cut, " ")
			break
		}
	}
	return append(text, decl), decl
}

// memberLines は、メンバーの行を並べて返す。言語サーバーの説明 text に既にあるメンバーは除く。class は、カーソルの位置のクラスの名前である。
// maxHoverMembers 個を超えたら、残りの数を最後の行に書く。
//
// req: FR-516
func memberLines(ms []member, text, class string) []string {
	have := map[string]bool{}
	for _, l := range strings.Split(text, "\n") {
		have[squeeze(l)] = true
	}
	known := func(ls ...string) bool {
		return !slices.ContainsFunc(ls, func(l string) bool { return !have[squeeze(l)] })
	}
	code := logicalLines(strings.Split(firstCode(text), "\n"))
	var out []string
	shown, rest := 0, 0
	for _, m := range ms {
		switch {
		case known(m.text...), m.source != "" && known(m.source):
		case m.name == "__init__" && slices.ContainsFunc(m.text, func(l string) bool { return constructs(code, class, l) }):
		case shown == maxHoverMembers:
			rest++
		default:
			shown++
			out = append(out, m.text...)
		}
	}
	if rest > 0 {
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
	for i, r := range decl[start:] {
		depth += bracketDepth(string(r))
		if depth == 0 {
			return decl[start+1 : start+i], true
		}
	}
	return "", false
}
