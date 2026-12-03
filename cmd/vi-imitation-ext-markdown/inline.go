package main

import (
	sitter "github.com/tree-sitter/go-tree-sitter"
)

// inlineKind は、インライン用の文法の構文木から取り出す範囲の種類である。
//
// 段階 1 は、範囲に色と飾りを付けるだけで、記号（*、`、[、] など）とリンクの URL は隠さない（#521）。
// 段階 2（#523）で本体に範囲を隠す API が入ったら、記号（inlineCodeDelim、inlineEmphasisDelim、inlineLinkPunct）と
// URL（inlineLinkDest）の範囲を、隠す範囲の計算にもそのまま使う。このため、色を付ける範囲と記号の範囲を分けて取り出す。
type inlineKind uint8

const (
	// inlineCode は、コードの範囲（code_span）の全体である。区切りの ` を含む。
	inlineCode inlineKind = iota
	// inlineCodeDelim は、コードの範囲の区切り（code_span_delimiter）である。
	inlineCodeDelim
	// inlineEmphasis、inlineStrong、inlineStrike は、強調（emphasis）、強い強調（strong_emphasis）、打ち消し（strikethrough）の全体である。
	// 区切りの記号を含む。
	inlineEmphasis
	inlineStrong
	inlineStrike
	// inlineEmphasisDelim は、強調と打ち消しの区切り（emphasis_delimiter。* と _ と ~ の 1 文字ずつ）である。
	inlineEmphasisDelim
	// inlineLinkText は、リンクの文字列（link_text）と画像の説明（image_description）である。
	inlineLinkText
	// inlineLinkDest は、リンクの URL（link_destination）である。
	inlineLinkDest
	// inlineLinkPunct は、リンクと画像の記号（!、[、]、(、)）と、参照リンクの参照の名前（link_label）と題（link_title）である。
	inlineLinkPunct
	// inlineAutolink は、<> で囲んだ URL とメールアドレス（uri_autolink、email_autolink）である。< と > を含む。
	inlineAutolink
)

// inlineSpan は、インラインの範囲である。start と end は、解析したテキストの中のバイト位置である。
type inlineSpan struct {
	kind       inlineKind
	start, end int
}

// linkNodes は、リンクと画像のノードの種類である。子の記号と URL を取り出す。
var linkNodes = map[string]bool{
	"inline_link": true, "image": true, "full_reference_link": true, "collapsed_reference_link": true, "shortcut_link": true,
}

// inlineParser は、インライン用の文法で、ブロックの構文木の inline ノード（と pipe_table_cell ノード）のテキストを解析する。
//
// nvim-treesitter（queries/markdown/injections.scm）と同じく、ノードごとに別々に解析する（ノードをつないで 1 つの木にしない）。
// 1 つの段落の閉じない * や ` が、別の段落の記号と組にならないようにするためである。
// 描くたびにすべてのノードを解析し直さないように、結果をテキストごとに覚える（cache）。編集で変わったノードだけが新しいテキストになり、
// 解析し直される。覚えた結果のうち、1 回の描画（begin から次の begin まで）で使わなかったものは捨てる。
// 解析の goroutine からだけ使う。
type inlineParser struct {
	parser *sitter.Parser
	// cache は前の描画で使った結果、used は今の描画で使った結果である。
	cache, used map[string][]inlineSpan
	// parsed は、これまでに解析した回数である（覚えた結果を使った回は数えない）。テストが確かめる。
	parsed int
}

// newInlineParser は、インライン用の文法を設定したパーサーで inlineParser を作る。
func newInlineParser(parser *sitter.Parser) *inlineParser {
	return &inlineParser{parser: parser, cache: map[string][]inlineSpan{}, used: map[string][]inlineSpan{}}
}

// close は、パーサーの C のメモリを解放する。
func (p *inlineParser) close() { p.parser.Close() }

// begin は、1 回の描画の始まりである。前の描画で使わなかった結果を捨てる。
func (p *inlineParser) begin() {
	p.cache, p.used = p.used, p.cache
	clear(p.used)
}

// spans は、text をインライン用の文法で解析し、範囲を返す。返す列は覚えた結果と共有するので、変えない。
//
// req: FR-364
func (p *inlineParser) spans(text []byte) []inlineSpan {
	if s, ok := p.used[string(text)]; ok {
		return s
	}
	key := string(text)
	s, ok := p.cache[key]
	if !ok {
		s = p.parse(text)
	}
	p.used[key] = s
	return s
}

// parse は、text を解析して範囲を取り出す。
func (p *inlineParser) parse(text []byte) []inlineSpan {
	p.parsed++
	tree := p.parser.Parse(text, nil)
	defer tree.Close()
	var out []inlineSpan
	collectInline(tree.RootNode(), "", &out)
	return out
}

// collectInline は、ノード n とその子孫から範囲を取り出して out に足す。parent は n の親の種類である。
func collectInline(n *sitter.Node, parent string, out *[]inlineSpan) {
	kind := n.Kind()
	add := func(k inlineKind) {
		*out = append(*out, inlineSpan{kind: k, start: int(n.StartByte()), end: int(n.EndByte())})
	}
	switch kind {
	case "code_span":
		add(inlineCode)
		for i := range n.ChildCount() {
			if c := n.Child(i); c.Kind() == "code_span_delimiter" {
				*out = append(*out, inlineSpan{kind: inlineCodeDelim, start: int(c.StartByte()), end: int(c.EndByte())})
			}
		}
		// コードの範囲の中は、ほかの記号として扱わない。
		return
	case "emphasis":
		add(inlineEmphasis)
	case "strong_emphasis":
		add(inlineStrong)
	case "strikethrough":
		// ~~a~~ は、外の strikethrough の中に ~a~ の strikethrough が入れ子になる。外の 1 つだけを打ち消しの範囲にする。
		if parent != "strikethrough" {
			add(inlineStrike)
		}
	case "emphasis_delimiter":
		add(inlineEmphasisDelim)
		return
	case "uri_autolink", "email_autolink":
		add(inlineAutolink)
		return
	case "link_text", "image_description":
		if linkNodes[parent] {
			add(inlineLinkText)
		}
	case "link_destination":
		add(inlineLinkDest)
		return
	case "link_label", "link_title":
		add(inlineLinkPunct)
		return
	case "!", "[", "]", "(", ")":
		if linkNodes[parent] {
			add(inlineLinkPunct)
		}
		return
	}
	for i := range n.ChildCount() {
		collectInline(n.Child(i), kind, out)
	}
}

// segment は、インラインのテキストを作るために切り出した、全文の 1 つの区間である。
// rel は、つないだテキストの中でのこの区間の開始のバイト位置である。
type segment struct {
	start, end int // 全文の中のバイト位置
	rel        int
}

// inlineText は、ブロックの構文木の inline ノード n のテキストを、名前のある子のノード（引用の行の頭の > などの block_continuation）の範囲を除いてつなぎ、
// つないだテキストと、区間の表を返す（nvim の言語の埋め込みで、include-children を付けない injection.content と同じ範囲）。
func inlineText(n *sitter.Node, src []byte, buf []byte, segs []segment) ([]byte, []segment) {
	start := int(n.StartByte())
	end := int(n.EndByte())
	add := func(s, e int) {
		if e > s {
			segs = append(segs, segment{start: s, end: e, rel: len(buf)})
			buf = append(buf, src[s:e]...)
		}
	}
	at := start
	// ブロック用の文法の inline ノードは、インラインの記号（*、`、[ など）を名前の無い子として持つ。除くのは名前のある子（block_continuation）だけである。
	for i := range n.NamedChildCount() {
		c := n.NamedChild(i)
		add(at, int(c.StartByte()))
		at = max(at, int(c.EndByte()))
	}
	add(at, end)
	return buf, segs
}
