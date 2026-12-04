package main

import (
	"slices"

	sitter "github.com/tree-sitter/go-tree-sitter"
)

// inlineKind は、インライン用の文法の構文木から取り出す範囲の種類である。
//
// 色を付ける範囲（inlineCode、inlineStrong など）と、隠す範囲（inlineCodeDelim、inlineEmphasisDelim、inlineLinkPunct、
// inlineLinkDest、inlineEscape）と、リンクのアイコンを置く位置（inlineLink）を分けて取り出す。
// 段階 1（#522）は色だけを付け、段階 2（#530）で、本体が範囲を隠せる（conceal/set）ときに記号と URL を隠す（render.go の inline）。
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
	// inlineLinkPunct は、リンクと画像の記号（!、[、]、(、)）と、参照リンクの参照の名前（link_label。[ と ] を含む）である。
	// 脚注（[^1]）、callout（[!NOTE]）、wiki のリンク（[[ページ]]）の shortcut_link の [ と ] は含めない（render-markdown.nvim は
	// 別の要素として描くが、この拡張機能は描かないので、記号を見せたままにする）。
	inlineLinkPunct
	// inlineLinkTitle は、リンクと画像の題（link_title。" を含む）である。nvim の markdown_inline の query は題を隠さない。
	inlineLinkTitle
	// inlineAutolink は、<> で囲んだ URL とメールアドレス（uri_autolink、email_autolink）である。< と > を含む。
	inlineAutolink
	// inlineEscape は、バックスラッシュのエスケープ（backslash_escape）と強制改行（hard_line_break）の \ の 1 文字である。
	inlineEscape
	// inlineLink は、アイコンを置くリンクの全体である（inline_link、image、full_reference_link、uri_autolink、email_autolink。
	// render-markdown.nvim がアイコンを置く要素）。link に要素の種類を入れる。
	inlineLink
)

// linkType は、inlineLink の要素の種類である。アイコンを選ぶのに使う。
type linkType uint8

const (
	linkInline linkType = iota
	linkImage
	linkReference
	linkURI
	linkEmail
)

// inlineSpan は、インラインの範囲である。start と end は、解析したテキストの中のバイト位置である。
type inlineSpan struct {
	kind       inlineKind
	link       linkType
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
	collectInline(tree.RootNode(), "", text, &out)
	return out
}

// linkTypes は、アイコンを置くリンクのノードの種類である。
var linkTypes = map[string]linkType{
	"inline_link": linkInline, "image": linkImage, "full_reference_link": linkReference,
	"uri_autolink": linkURI, "email_autolink": linkEmail,
}

// plainShortcut は、shortcut_link のノード n が、[ と ] を隠してよい普通のリンクかを返す。
// 脚注（[^1]）、callout（[!NOTE]）、wiki のリンク（[[ページ]] の内側の [ページ]）は、記号を見せたままにする（inlineLinkPunct の doc）。
func plainShortcut(n *sitter.Node, text []byte) bool {
	start, end := int(n.StartByte()), int(n.EndByte())
	if end-start >= 3 && (text[start+1] == '^' || text[start+1] == '!') {
		return false
	}
	return start == 0 || end >= len(text) || text[start-1] != '[' || text[end] != ']'
}

// collectInline は、ノード n とその子孫から範囲を取り出して out に足す。parent は n の親の種類、text は解析したテキストである。
func collectInline(n *sitter.Node, parent string, text []byte, out *[]inlineSpan) {
	kind := n.Kind()
	add := func(k inlineKind) {
		*out = append(*out, inlineSpan{kind: k, start: int(n.StartByte()), end: int(n.EndByte())})
	}
	if t, ok := linkTypes[kind]; ok {
		*out = append(*out, inlineSpan{kind: inlineLink, link: t, start: int(n.StartByte()), end: int(n.EndByte())})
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
	case "link_label":
		add(inlineLinkPunct)
		return
	case "link_title":
		add(inlineLinkTitle)
		return
	case "!", "[", "]", "(", ")":
		if linkNodes[parent] {
			add(inlineLinkPunct)
		}
		return
	case "shortcut_link":
		if !plainShortcut(n, text) {
			// 記号を見せたまま、文字列にだけリンクの色を付ける。
			for i := range n.ChildCount() {
				if c := n.Child(i); c.Kind() == "link_text" {
					*out = append(*out, inlineSpan{kind: inlineLinkText, start: int(c.StartByte()), end: int(c.EndByte())})
				}
			}
			return
		}
	case "backslash_escape":
		*out = append(*out, inlineSpan{kind: inlineEscape, start: int(n.StartByte()), end: int(n.StartByte()) + 1})
		return
	case "hard_line_break":
		if text[n.StartByte()] == '\\' {
			*out = append(*out, inlineSpan{kind: inlineEscape, start: int(n.StartByte()), end: int(n.StartByte()) + 1})
		}
		return
	}
	for i := range n.ChildCount() {
		collectInline(n.Child(i), kind, text, out)
	}
}

// codeSpans は、text の中のコードの範囲を、インライン用の文法（tree-sitter-markdown の inline の scanner.c の parse_leaf_delimiter）と
// 同じ決めで探し、前から順に返す。範囲は text の中のバイト位置に base を足したものである。
// インライン用の文法で解析せずに、長い段落を切ってよい行を選ぶのに使う（renderer.cutLines）。
//
//   - コードの範囲の外の \ と ASCII の記号の 2 文字は、エスケープとして読み飛ばす
//   - 長さ L の ` の並びは、後ろのどこかに長さがちょうど L の並びがあるときだけ開きになる。無ければ並びの全体を文字として読み飛ばす
//   - 開いた後は、長さが L 以上の最初の並びの終わりで閉じる（文法は並びの末尾の L 文字を閉じとして読む）
//
// リンクの [ と ] の中の ` は、文法がリンクの読みを優先して、この決めと違うことがある（2026-12-04 に、` と \ と [ と ] を並べた
// 3000 個の文字列で比べて 2 個が違った。[ と ] を除くと違わない。TestCodeSpans）。違うと、切る行がコードの範囲の途中に落ちうる。
// 強調とリンクは、切っても組を失うのは端の近くだけだが、コードの範囲は開きの先読みが段落の終わりまで届くので、切ると後ろのコードの組がずれる。
func codeSpans(text []byte, base int) []byteRange {
	// runs は ` の並び（前後が ` でないもの）の始まりと長さ、byLen は長さごとの並びの始まりの位置（昇順）である。
	type run struct{ pos, n int }
	var runs []run
	byLen := map[int][]int{}
	for i := 0; i < len(text); {
		if text[i] != '`' {
			i++
			continue
		}
		j := i
		for j < len(text) && text[j] == '`' {
			j++
		}
		runs = append(runs, run{i, j - i})
		byLen[j-i] = append(byLen[j-i], i)
		i = j
	}
	var out []byteRange
	k := 0 // runs の中で、i より後ろで始まる最初の並びを探す位置
	for i := 0; i < len(text); {
		switch {
		case text[i] == '\\' && i+1 < len(text) && isASCIIPunct(text[i+1]):
			i += 2
			continue
		case text[i] != '`':
			i++
			continue
		}
		end := i
		for end < len(text) && text[end] == '`' {
			end++
		}
		l := end - i
		same := byLen[l]
		if m, _ := slices.BinarySearch(same, end); m == len(same) {
			i = end
			continue
		}
		for k < len(runs) && runs[k].pos < end {
			k++
		}
		for runs[k].n < l {
			k++
		}
		closeEnd := runs[k].pos + runs[k].n
		out = append(out, byteRange{base + i, base + closeEnd})
		i = closeEnd
	}
	return out
}

// isASCIIPunct は、c が ASCII の記号（CommonMark のエスケープできる文字）かを返す。
func isASCIIPunct(c byte) bool {
	return c >= '!' && c <= '/' || c >= ':' && c <= '@' || c >= '[' && c <= '`' || c >= '{' && c <= '~'
}

// segment は、インラインのテキストを作るために切り出した、全文の 1 つの区間である。
// rel は、つないだテキストの中でのこの区間の開始のバイト位置である。
type segment struct {
	start, end int // 全文の中のバイト位置
	rel        int
}

// inlineText は、ブロックの構文木の inline ノード n のテキストを、名前のある子のノード（引用の行の頭の > などの block_continuation）の範囲を除いてつなぎ、
// つないだテキストと、区間の表を返す（nvim の言語の埋め込みで、include-children を付けない injection.content と同じ範囲）。
// 全文の [lo, hi) の外は除く（renderer.inline の「長い段落」）。ノードの全体を使うときは、lo を 0、hi を全文の長さにする。
func inlineText(n *sitter.Node, src []byte, lo, hi int, buf []byte, segs []segment) ([]byte, []segment) {
	start := int(n.StartByte())
	end := int(n.EndByte())
	add := func(s, e int) {
		s, e = max(s, lo), min(e, hi)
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
