package main

import (
	"cmp"
	"errors"
	"path"
	"regexp"
	"slices"
	"strings"

	sitter "github.com/tree-sitter/go-tree-sitter"

	"github.com/piplupflipper/vi-imitation/ext"
)

// 折りたたみのクエリは、構文木の形で決めたまとまり（block.go）にならない書き方（YAML の入れ子の対、HTML の要素、TOML のテーブルなど）を、
// 折りたためる範囲に足す tree-sitter のクエリである（基本設計 6.1 の「折りたたみのクエリ」。FR-511、#997）。
// 足すのは折りたためる範囲（document.folds）だけで、an と in、ブロックの範囲の罫線、見出しの帯は変えない。
//
//   - キャプチャ @fold のノードの行が範囲である。1 つのパターンが複数のノードに @fold を付けたら（(a)+ @fold）、最初のノードから最後のノードまでを
//     1 つの範囲にする。ほかの名前のキャプチャは、述語（#eq? など）の引数にだけ使う
//   - 同梱のクエリは queries/<文法の名前>/folds.scm で、文法の名前（tsparser.Built.Name）が同じパーサに使う。
//     利用者は、パーサの設定の folds で差し替える（parserSpec.folds）
//   - 範囲の終わりの空行は含めない（trimBlankRows）。終わりにある、範囲の最初の行より深く字下げしていないコメントの行も含めない（queryFoldEnd）

// foldCaptureName は、折りたためる範囲のノードに付けるキャプチャの名前である。nvim-treesitter の folds.scm と同じ名前である。
const foldCaptureName = "fold"

// foldMatchLimit は、折りたたみのクエリの、同時に持つ途中の一致の数の上限である（QueryCursor.SetMatchLimit）。超えると、tree-sitter が一致の一部を捨てる。
// 利用者のクエリが、離れた 2 つのノードの組をすべて挙げるもの（(m (p) @fold (p) @fold)）だと、一致の数が並びの長さの 2 乗になる。
// 範囲を求める goroutine は 1 つなので、終わるまで、ほかのバッファの範囲も届かない。
// 鍵が 2,000 個の YAML では、上限が無いか 1024 だと 20 秒で終わらず、256 で 1.9 秒、64 で 0.14 秒だった（2026-12-28）。
const foldMatchLimit = 64

// foldQuery は、1 つの言語の折りたたみのクエリである。
type foldQuery struct {
	query *sitter.Query
	// capture は、@fold のキャプチャの番号である。
	capture uint32
	// limitLogged は、foldMatchLimit を超えたことをログに書いたかである。範囲を求める goroutine だけが触る。
	limitLogged bool
}

// newFoldQuery は、文法 grammar の折りたたみのクエリ src を解釈する。文法に無いノードの名前などの誤りがあるか、@fold が無ければ誤りを返す。
func newFoldQuery(grammar *sitter.Language, src []byte) (*foldQuery, error) {
	query, qerr := sitter.NewQuery(grammar, string(src))
	if qerr != nil {
		return nil, errors.New(qerr.Error())
	}
	i := slices.Index(query.CaptureNames(), foldCaptureName)
	if i < 0 {
		query.Close()
		return nil, errors.New("@" + foldCaptureName + " のキャプチャが無い")
	}
	return &foldQuery{query: query, capture: uint32(i)}, nil //nolint:gosec // キャプチャの番号は uint32 に収まる
}

// bundledFolds は、文法の名前 grammar の、同梱の折りたたみのクエリを返す。無ければ nil である。
func bundledFolds(grammar string) []byte {
	src, err := queryFS.ReadFile(path.Join("queries", grammar, "folds.scm"))
	if err != nil {
		return nil
	}
	return src
}

// foldCandidate は、折りたためる範囲の候補である。
type foldCandidate struct {
	ext.FoldRange
	// query は、クエリで求めたことを表す。偽なら、構文木の形で決めたまとまりである。
	query bool
	// node は、まとまりの全体のノードの ID である。クエリの範囲では使わない。
	node uintptr
}

// withQueryFolds は、まとまりの範囲 blocks に、折りたたみのクエリの範囲を足して返す。
// limited は、一致が foldMatchLimit を超え、範囲の一部を求めていないことを表す。
// d.cancel が真を返して途中でやめたら、ok は false である。
//
// クエリの一致が 1 つのノードだけなら、そのノードのまとまりの範囲を、クエリの範囲で置き換える（2 行に満たなければ、どちらも作らない）。
// 鍵の無い TOML のテーブルは、見出しの括弧のためにまとまりにもなり、その範囲は、次のテーブルの説明のコメントを含むためである。
// 同じ行から始まっても、別のノードのまとまりは残す。
//
// 返す範囲は、どの 2 つも、入れ子になるか、1 つの行だけを分け合うか、重ならない。同じ行から始まる範囲は複数あってよい。
// 構文木のノードどうしは入れ子になるか重ならないので、外れるのは、複数のノードをつなぐパターンの範囲だけである。
// 外れたら、まとまりの範囲を残す（誤ったクエリで、今までの範囲を失わない）。クエリの範囲どうしなら、始まりの行が前のものを残す。
//
// req: FR-511
func (d *document) withQueryFolds(blocks []foldCandidate) (_ []ext.FoldRange, limited, ok bool) {
	var cands []foldCandidate
	replaced := map[uintptr]bool{} // クエリの範囲で置き換えるノード
	q := d.lang.folds
	qc := sitter.NewQueryCursor()
	defer qc.Close()
	qc.SetMatchLimit(foldMatchLimit)
	matches := qc.Matches(q.query, d.tree.RootNode(), d.src)
	n := 0
	for m := matches.Next(); m != nil; m = matches.Next() {
		if n++; n%cancelCheckEvery == 0 && d.cancelled() {
			return nil, false, false
		}
		var first, last *sitter.Node
		for i := range m.Captures {
			if m.Captures[i].Index != q.capture {
				continue
			}
			if last = &m.Captures[i].Node; first == nil {
				first = last
			}
		}
		if first == nil || last.EndPosition().Row == first.StartPosition().Row {
			continue
		}
		if first == last {
			replaced[first.Id()] = true
		}
		start := int(first.StartPosition().Row)
		if end := d.queryFoldEnd(start, last); end > start {
			cands = append(cands, foldCandidate{FoldRange: ext.FoldRange{StartLine: start, EndLine: end + 1}, query: true})
		}
	}
	for _, b := range blocks {
		if !replaced[b.node] {
			// 空行を除くのは、空行を除いたクエリの範囲と食い違わないようにするためである（空行まで続くノードは、外側のノードも空行まで続く）。
			b.EndLine = d.trimBlankRows(b.StartLine, b.EndLine-1) + 1
			cands = append(cands, b)
		}
	}
	return nestedFolds(cands), qc.DidExceedMatchLimit(), true
}

// nestedFolds は、候補 cands から、ほかの範囲と 2 行以上重なって入れ子にならないものを除く（残すものの決め方は withQueryFolds）。
func nestedFolds(cands []foldCandidate) []ext.FoldRange {
	slices.SortStableFunc(cands, func(a, b foldCandidate) int {
		return cmp.Or(cmp.Compare(a.StartLine, b.StartLine), cmp.Compare(b.EndLine, a.EndLine))
	})
	dropped := make([]bool, len(cands))
	var open []int // 見ている範囲の最初の行を含む範囲の添字で、外側から内側の順に並ぶ
	for i, r := range cands {
		for len(open) > 0 {
			top := open[len(open)-1]
			if end := cands[top].EndLine; end > r.StartLine+1 {
				if r.EndLine <= end {
					break
				}
				if r.query {
					dropped[i] = true
					break
				}
				dropped[top] = true // まとまりどうしは食い違わないので、top はクエリの範囲である。
			}
			open = open[:len(open)-1]
		}
		if !dropped[i] {
			open = append(open, i)
		}
	}
	out := make([]ext.FoldRange, 0, len(cands))
	for i, r := range cands {
		if !dropped[i] {
			out = append(out, r.FoldRange)
		}
	}
	return out
}

// blankRow は、行 row が空白だけかを返す。
func (d *document) blankRow(row int) bool {
	body, _ := d.lineBody(row)
	return isBlankBytes(body)
}

// trimBlankRows は、行 start から end までの範囲の、終わりの空行を除いた最後の行を返す。
func (d *document) trimBlankRows(start, end int) int {
	for end > start && d.blankRow(end) {
		end--
	}
	return end
}

// queryFoldEnd は、行 start から始まり、ノード last で終わる範囲の最後の行を返す。
//
//   - last が、行頭の空白の直後で終わるなら（TOML のテーブルは次の見出しの行の頭、閉じのタグを省いた HTML の <p> は次のタグの手前で終わる）、その行を含めない
//   - 終わりの空行を含めない
//   - 終わりにある、行の最初から始まるコメントのうち、行 start より深く字下げしていないものを含めない。YAML と TOML の文法は、
//     次の鍵や見出しの上に書いた説明のコメントを、前のまとまりの中に入れる。含めると、前のまとまりを閉じたときに、次のまとまりの説明が隠れる
func (d *document) queryFoldEnd(start int, last *sitter.Node) int {
	// 字下げを比べるだけなので、タブ文字の幅は何でもよい。
	const tab = 8
	end := int(last.EndPosition().Row)
	if isBlankBytes(d.src[d.lineStarts[end]:last.EndByte()]) {
		end--
	}
	for end = d.trimBlankRows(start, end); end > start && d.indentWidth(end, tab) <= d.indentWidth(start, tab) && d.commentRow(last, end); {
		end = d.trimBlankRows(start, end-1)
	}
	return end
}

// commentRow は、行 row が、ノード n の中の 1 つのコメント（文法の extra のノード）だけからなるかを返す。n そのもののコメントは、範囲の中身なので数えない。
func (d *document) commentRow(n *sitter.Node, row int) bool {
	body, _ := d.lineBody(row)
	from := 0
	for from < len(body) && isSpaceByte(body[from]) {
		from++
	}
	p := sitter.Point{Row: uint(row), Column: uint(from)}
	c := n.NamedDescendantForPointRange(p, p)
	if c == nil || c.Id() == n.Id() || !c.IsExtra() || c.StartPosition() != p {
		return false
	}
	// INI の文法のように、コメントのノードが行末の改行を含むことがある。
	return isBlankBytes(d.src[min(int(c.EndByte()), d.lineStarts[row]+len(body)) : d.lineStarts[row]+len(body)])
}

// missingNewline は、最後の字句として改行を補ったノードの S 式の終わりである。tree-sitter は、名前の無い正規表現の字句を
// <規則の名前>_token<番号> と名付ける。改行の字句の名前は、INI の文法では section_name_token2、Make の文法では _thing_token1、
// Dockerfile の文法では "\n" である。補った字句は子として現れないことがある（INI と Make）ので、S 式で見る。
var missingNewline = regexp.MustCompile(`\(MISSING "(\n|\w+_token[0-9]+)"\)+$`)

// broken は、構文木に誤りがあるかを返す。
//
// 折りたたみのクエリを持つ言語では、全文の終わりの改行が足りないだけの木を、誤りが無いとみなす。INI、Make、Dockerfile の文法は、
// 最後の行にも改行を求めるが、本体の全文は末尾の改行を含まない（document.src）ので、正しいファイルの木がいつも誤りを持つ。
// 誤りがあるとみなすと、節やルールの最後に行を足しても、広がった範囲を送らなくなる（trustedFolds）。
//
// req: FR-511
func (d *document) broken() bool {
	n := d.tree.RootNode()
	if d.lang.folds == nil {
		return n.HasError()
	}
	// 誤りを含む子をたどり、誤りが 1 か所だけなら、それを含むいちばん内側のノードで見る。
	for n.HasError() && !n.IsError() {
		var bad *sitter.Node
		cursor := n.Walk()
		for ok := cursor.GotoFirstChild(); ok; ok = cursor.GotoNextSibling() {
			if c := cursor.Node(); c.HasError() {
				if bad != nil {
					cursor.Close()
					return true
				}
				bad = c
			}
		}
		cursor.Close()
		if bad == nil {
			sexp := n.ToSexp()
			return int(n.EndByte()) < len(d.src) || strings.Count(sexp, "(MISSING ") > 1 || !missingNewline.MatchString(sexp)
		}
		n = bad
	}
	return n.HasError()
}
