package main

import (
	"slices"

	sitter "github.com/tree-sitter/go-tree-sitter"

	"github.com/piplupflipper/vi-imitation/ext"
)

// capture は、ハイライトのクエリが捕まえた 1 つの範囲である。
type capture struct {
	start, end int // 全文の中のバイト位置
	pattern    uint
	style      styleID
}

// decorations は、構文木にハイライトのクエリを流し、色を付ける範囲の一覧を返す。
//
// 範囲は互いに重ならず、全文の先頭から順に並ぶ。隣り合う同じ色の範囲は 1 つにつなぐ。
// 範囲は行をまたぐことがある（複数行のコメントや raw 文字列）。
//
// 1 つの位置に複数のキャプチャが重なるときは、次のように決める。既定は、tree-sitter の公式のハイライト（tree-sitter-highlight）に合わせた。
//
//   - 同じ範囲を複数のパターンが捕まえたら、言語の優先の順（language.precedence）で 1 つを採る。
//     既定の precedenceFirst は、クエリの中で先に書かれたパターンを採る。
//     Go のクエリでは、関数の呼び出しの名前は (identifier) @variable より前の @function が採られる。
//     precedenceLast は、後に書かれたパターンを採る（FR-402）
//   - 同じパターンが同じ範囲に複数のキャプチャを付けたら（(comment) @comment @spell など）、優先の順によらず、先に返ったキャプチャを採る。
//     ただし、色を付けない名前（styleFor が noStyle を返す）は飛ばし、次に返ったキャプチャを採る。
//     tree-sitter-make の (word) @clean @constant.builtin の @clean のように、条件を書くためだけの名前が先にあっても、色が付く（FR-407）
//   - 採ったパターンのキャプチャがどれも色を付けない名前なら、その範囲には色を付けない（外側のキャプチャの色が残る）。ほかのパターンの色は使わない
//   - 採ったキャプチャが外側の色を消す名前（styleFor が clearStyle を返す。文字列に埋め込んだ式の @embedded など）なら、
//     その範囲を本文の色に戻す。範囲は一覧に入らず、外側の色の範囲はその前と後ろに分かれる（FR-405）
//   - 範囲が入れ子になっていれば、内側のキャプチャの色を採る（文字列の中のエスケープなど）
//
// document の cancel が真を返したら、途中でやめて nil を返す（#556。cancelCheckEvery の doc）。
// 呼び出し側は、nil を返したら一覧を送らない。
//
// req: FR-35
func (d *document) decorations() []ext.Decoration {
	paint := d.paint(0, len(d.src))
	if paint == nil && len(d.src) > 0 {
		return nil
	}
	decs := []ext.Decoration{}
	for i, n := 0, 0; i < len(paint); n++ {
		if n%cancelCheckEvery == cancelCheckEvery-1 && d.cancelled() {
			return nil
		}
		j := i + 1
		for j < len(paint) && paint[j] == paint[i] {
			j++
		}
		if paint[i] != noStyle {
			decs = append(decs, ext.Decoration{
				Range: ext.Range{Start: d.position(i), End: d.position(j)},
				Style: paint[i].String(),
			})
		}
		i = j
	}
	return decs
}

// paint は、全文の中のバイト位置の範囲 [from, to) の 1 バイトごとの色を、decorations の doc の規則で決めて返す。
// 返す列の添字 i は、バイト位置 from+i の色である。
// 範囲に掛かるキャプチャだけを使うが、範囲に掛かるキャプチャの重なりの決め方は全文と同じなので、全文で決めた色と同じになる。
// 見出しの帯（sticky.go）の行に、本文と同じ色を付けるのに使う。
// 色の無い所は noStyle である。外側の色を消した所も noStyle にし、clearStyle は返さない。
//
// document の cancel が真を返したら、途中でやめて nil を返す。
//
// req: FR-405
func (d *document) paint(from, to int) []styleID {
	caps, ok := d.captures(from, to)
	if !ok {
		return nil
	}
	paint := make([]styleID, max(to-from, 0))
	// 外側の範囲を先に、内側の範囲を後に塗る。
	slices.SortFunc(caps, func(a, b capture) int {
		if a.start != b.start {
			return a.start - b.start
		}
		return b.end - a.end
	})
	if d.cancelled() {
		return nil
	}
	for k, c := range caps {
		if k%cancelCheckEvery == cancelCheckEvery-1 && d.cancelled() {
			return nil
		}
		style := c.style
		switch style {
		case noStyle:
			continue
		case clearStyle:
			style = noStyle
		}
		for i := max(c.start, from); i < min(c.end, to); i++ {
			paint[i-from] = style
		}
	}
	return paint
}

// captures は、ハイライトのクエリのキャプチャのうち、範囲 [from, to) に掛かるものを、同じ範囲については言語の優先の順（decorations の doc）で採った 1 つだけにして返す。
// 範囲が全文なら、すべてのキャプチャである。幅が 0 の範囲（構文の誤りを補った MISSING のノードなど）は除く。
//
// QueryCursor.Captures ではなく Matches を使うのは、go-tree-sitter v0.25.0 の QueryCaptures.Next が
// 1 つのキャプチャごとに C.malloc した領域を解放しないためである。
// document の cancel が真を返したら、途中でやめて nil, false を返す。
//
// req: FR-402, FR-407
func (d *document) captures(from, to int) ([]capture, bool) {
	qc := sitter.NewQueryCursor()
	defer qc.Close()
	if from > 0 || to < len(d.src) {
		qc.SetByteRange(uint(from), uint(to))
	}
	type span struct{ start, end int }
	best := map[span]capture{}
	matches := qc.Matches(d.lang.query, d.tree.RootNode(), d.src)
	n := 0
	for m := matches.Next(); m != nil; m = matches.Next() {
		if n++; n%cancelCheckEvery == 0 && d.cancelled() {
			return nil, false
		}
		for _, c := range m.Captures {
			s := span{int(c.Node.StartByte()), int(c.Node.EndByte())}
			if s.start >= s.end || s.end <= from || s.start >= to {
				continue
			}
			if prev, ok := best[s]; ok {
				// 同じパターンの、色を付けない名前の後のキャプチャは採り直す。
				skipped := prev.pattern == m.PatternIndex && prev.style == noStyle
				if !skipped && !d.lang.precedence.prefers(m.PatternIndex, prev.pattern) {
					continue
				}
			}
			best[s] = capture{start: s.start, end: s.end, pattern: m.PatternIndex, style: d.lang.styles[c.Index]}
		}
	}
	caps := make([]capture, 0, len(best))
	for _, c := range best {
		caps = append(caps, c)
	}
	return caps, true
}

// cancelCheckEvery は、色の一覧を作る計算（decorations、paint、captures）が document の cancel を見る間隔の件数である。
// 計算は全文の長さに比例し、20 万行（14 MB）の JSON で数秒かかる（#556 のレビュー）。途中で見ないと、拡張機能が終わるのが遅れる。
// cancel は channel を 1 回見るだけなので、間隔は小さくてよい。
const cancelCheckEvery = 1024
