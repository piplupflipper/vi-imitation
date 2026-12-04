package main

import (
	"bytes"
	"errors"
	"fmt"
	"slices"

	sitter "github.com/tree-sitter/go-tree-sitter"

	"github.com/piplupflipper/vi-imitation/ext"
)

// errEditOutOfRange は、編集の位置が手元の全文の外を指すことを表す。
var errEditOutOfRange = errors.New("edit out of range")

// errCancelled は、document の cancel が真を返したので、編集の適用を途中でやめたことを表す。
var errCancelled = errors.New("cancelled")

// document は、1 つのバッファのブロック用の文法の構文木と、それを作ったもとの全文である。
//
// 位置の変換: 本体の位置（ext.Position）は、行の番号と行の先頭からのバイト数の組で、どちらも 0 から数える（基本設計 4.1）。
// tree-sitter の Point も、行（Row）と行の先頭からのバイト数（Column）の組で、0 から数え、行は "\n" で区切る。
// 本体は末尾の改行を含めない全文を送り、行を "\n" で区切るので、両者は同じ値になる（tree-sitter の拡張機能の document と同じ）。
//
// 編集（applyEdits）は、構文木に Tree.Edit で知らせて全文を書き換えるだけで、解析し直さない。
// 解析し直すのは、描く前（parse）である。拡張機能 API が 0.32.0 以降の本体では、インサートモードの間も打つたびに描くので解析し直す。
// 0.32.0 より前の本体では、インサートモードの間は描かないので、打つたびには解析し直さない。
// 解析し直すときは、編集を知らせた前の構文木を渡すので、tree-sitter は変わった所の周りだけを解析し直す（増分の解析）。
//
// 末尾の改行: 本体は末尾の改行を含めない全文を送るが、tree-sitter-markdown のブロック用の文法は、最後の行が改行で終わらないと
// 誤りの木を作ることがある（2026-12-03 に、"# a" だけの全文が ERROR になった）。nvim は各行の後ろに改行を付けて解析させるので、
// 同じく全文の後ろに改行を 1 つ足して解析する（src の最後のバイト）。編集はいつもその改行より前に当たるので、位置の数え方は変わらない。
type document struct {
	parser *sitter.Parser
	tree   *sitter.Tree
	// stale は、tree に編集を知らせた後、まだ解析し直していないことを表す。
	stale bool
	// src は、全文の後ろに改行を 1 つ足したものである（document の doc の「末尾の改行」）。
	src []byte
	// lineStarts は、各行の先頭のバイト位置である。lineStarts[0] は 0 で、長さは行の数（足した改行の後ろの空の行を数えない）である。
	lineStarts []int
	// cancel は、編集の適用を途中でやめるかを返す関数である。nil なら途中でやめない。
	// 解析の goroutine は、拡張機能が終わるときに真を返す関数を入れる（extension.stopping）。
	// 溜まった編集の適用を待つと、本体が終わった後も拡張機能が残る（#556）。
	// tree-sitter の解析そのものは、パーサーの取り消しの印で途中でやめる（parseSrc の doc）。
	// 途中でやめた document は構文木を持たない（tree が nil）か、全文と食い違うので、捨てる。
	cancel func() bool
}

// newDocument は、text を全文から解析した document を作る。parser はブロック用の文法を設定したもので、document が持つ。
// cancel は document の cancel に入れる。nil でもよい。
func newDocument(parser *sitter.Parser, text string, cancel func() bool) *document {
	d := &document{parser: parser, cancel: cancel}
	d.reset(text)
	return d
}

// reset は、構文木を捨て、text を全文から解析し直す。
// パーサーの取り消しの印が立って解析を途中でやめたときは、構文木を持たない（tree が nil の）状態にする。
func (d *document) reset(text string) {
	d.closeTree()
	d.src = append([]byte(text), '\n')
	d.lineStarts = lineStartsOf(d.text())
	d.tree = d.parseSrc(nil)
	d.stale = false
}

// cancelled は、cancel が真を返すかどうかを返す。cancel が nil なら偽である。
func (d *document) cancelled() bool {
	return d.cancel != nil && d.cancel()
}

// parseSrc は、d.src を、old（nil でもよい）を前の構文木にして解析する。
// パーサーの取り消しの印（extension.cancelFlag。Parser.SetCancellationFlag）が立っていたら解析を途中でやめ、
// パーサーの途中の状態を捨てて nil を返す。
// tree-sitter は、途中でやめたパーサーで次に解析すると続きから再開するので、捨てないと別の全文の解析に混ざる。
//
// 途中で止める手段に、進み具合の関数（ParseOptions.ProgressCallback）は使わない。go-tree-sitter v0.25.0 の Parser.ParseWithOptions は、
// 渡した ParseOptions を大域の表（github.com/mattn/go-pointer の store）に登録したまま外さず、関数が閉じ込めた document が解析のたびに残る
// （tree-sitter の拡張機能の document.parse の doc。PR #557 の再レビュー）。
func (d *document) parseSrc(old *sitter.Tree) *sitter.Tree {
	t := d.parser.Parse(d.src, old)
	if t == nil {
		d.parser.Reset()
	}
	return t
}

// closeTree は、構文木の C のメモリを解放する。
func (d *document) closeTree() {
	if d.tree != nil {
		d.tree.Close()
		d.tree = nil
	}
}

// close は、構文木とパーサーの C のメモリを解放する。
func (d *document) close() {
	d.closeTree()
	d.parser.Close()
}

// applyEdits は、buffer/change の編集を、逐次の数え方（ext.BufferChangeParams）のまま先頭から 1 つずつ、構文木と全文に適用する。
// 解析し直しは parse まで遅らせる。
// 編集の位置が全文の外を指すときは errEditOutOfRange を包んだ誤りを返す。呼び出し側は reset で解析し直す。
// cancel が真を返したら、残りの編集を適用せずに errCancelled を返す。そのときの document は全文と食い違うので、捨てる。
//
// req: FR-358
func (d *document) applyEdits(edits []ext.Edit) error {
	for i, e := range edits {
		if d.cancelled() {
			return errCancelled
		}
		ie, err := d.inputEdit(e)
		if err != nil {
			return fmt.Errorf("edit %d: %w", i, err)
		}
		d.tree.Edit(&ie)
		d.splice(e, int(ie.StartByte), int(ie.OldEndByte))
		d.stale = true
	}
	return nil
}

// splice は、全文の [start, oldEnd) を e.Text に置き換え、行の頭の表を、編集の行の分だけ直す。
//
// 編集 1 件ごとに全文を写し直して行の頭を数え直すと、1 回の buffer/change の編集の数と全文の大きさの積に比例する
// （1 万行の文書で :g/^$/d の約 2600 件の編集に 387 ms かかり、6 割が行の頭の数え直しだった。2026-12-04 の BenchmarkManyEdits）。
// 全文はその場で詰めるか広げ、行の頭の表は、編集の始まりの行より後ろを、消した行と足した行の分だけ入れ替えてずらす。
func (d *document) splice(e ext.Edit, start, oldEnd int) {
	oldLen := len(d.src)
	delta := len(e.Text) - (oldEnd - start)
	if delta > 0 {
		d.src = append(d.src, make([]byte, delta)...)
	}
	copy(d.src[start+len(e.Text):], d.src[oldEnd:oldLen])
	copy(d.src[start:], e.Text)
	d.src = d.src[:oldLen+delta]

	first, last := e.Range.Start.Line, e.Range.End.Line
	var added []int
	for i := 0; i < len(e.Text); i++ {
		if e.Text[i] == '\n' {
			added = append(added, start+i+1)
		}
	}
	tail := d.lineStarts[last+1:]
	for i := range tail {
		tail[i] += delta
	}
	d.lineStarts = slices.Replace(d.lineStarts, first+1, last+1, added...)
}

// parse は、編集を知らせた後なら、前の構文木を渡して増分で解析し直す。
//
// req: FR-358
func (d *document) parse() {
	if !d.stale {
		return
	}
	old := d.tree
	d.tree = d.parseSrc(old)
	old.Close()
	d.stale = false
}

// inputEdit は、いまの全文に対する編集 e を、tree-sitter の InputEdit に写す。
func (d *document) inputEdit(e ext.Edit) (sitter.InputEdit, error) {
	start, err := d.offset(e.Range.Start)
	if err != nil {
		return sitter.InputEdit{}, err
	}
	oldEnd, err := d.offset(e.Range.End)
	if err != nil {
		return sitter.InputEdit{}, err
	}
	if oldEnd < start {
		return sitter.InputEdit{}, fmt.Errorf("%w: end %d:%d is before start %d:%d", errEditOutOfRange, e.Range.End.Line, e.Range.End.Byte, e.Range.Start.Line, e.Range.Start.Byte)
	}
	return sitter.InputEdit{
		StartByte:      uint(start),
		OldEndByte:     uint(oldEnd),
		NewEndByte:     uint(start + len(e.Text)),
		StartPosition:  toPoint(e.Range.Start),
		OldEndPosition: toPoint(e.Range.End),
		NewEndPosition: toPoint(endPosition(e.Range.Start, e.Text)),
	}, nil
}

// offset は、位置 p の全文の中のバイト位置を返す。行末（改行の直前）までを指せる。
func (d *document) offset(p ext.Position) (int, error) {
	if p.Line < 0 || p.Line >= len(d.lineStarts) || p.Byte < 0 || p.Byte > d.lineLen(p.Line) {
		return 0, fmt.Errorf("%w: %d:%d", errEditOutOfRange, p.Line, p.Byte)
	}
	return d.lineStarts[p.Line] + p.Byte, nil
}

// tooLarge は、全文が maxBytes を超えるか、maxLineBytes を超える行があれば、その理由を返す。収まっていれば空である。
// 行の長さは行の頭の表から数えるので、時間は行の数に比例する。
//
// req: FR-377
func (d *document) tooLarge(maxBytes, maxLineBytes int) string {
	if n := len(d.src) - 1; n > maxBytes {
		return fmt.Sprintf("バッファが %d バイトで、上限（maxBytes）の %d バイトを超える", n, maxBytes)
	}
	for i := range d.lineStarts {
		if n := d.lineLen(i); n > maxLineBytes {
			return fmt.Sprintf("%d 行目が %d バイトで、1 行の上限（maxLineBytes）の %d バイトを超える", i+1, n, maxLineBytes)
		}
	}
	return ""
}

// text は、全文（足した末尾の改行を除いたもの）を返す。返す列は src と共有するので、変えない。
func (d *document) text() []byte { return d.src[:len(d.src)-1] }

// lineCount は、行の数を返す。
func (d *document) lineCount() int { return len(d.lineStarts) }

// lineLen は、line 行目の長さ（改行を含まない）を返す。
func (d *document) lineLen(line int) int {
	if line+1 < len(d.lineStarts) {
		return d.lineStarts[line+1] - 1 - d.lineStarts[line]
	}
	return len(d.src) - 1 - d.lineStarts[line]
}

// line は、line 行目のテキスト（改行を含まない）を返す。返す列は src と共有するので、変えない。
func (d *document) line(line int) []byte {
	s := d.lineStarts[line]
	return d.src[s : s+d.lineLen(line)]
}

// lineStartsOf は、src の各行の先頭のバイト位置を返す。
func lineStartsOf(src []byte) []int {
	starts := make([]int, 1, bytes.Count(src, []byte{'\n'})+1)
	for i, c := range src {
		if c == '\n' {
			starts = append(starts, i+1)
		}
	}
	return starts
}

// endPosition は、start に text を挿入したときの、挿入したテキストの直後の位置を返す。
func endPosition(start ext.Position, text string) ext.Position {
	n := 0
	last := -1
	for i := 0; i < len(text); i++ {
		if text[i] == '\n' {
			n++
			last = i
		}
	}
	if n == 0 {
		return ext.Position{Line: start.Line, Byte: start.Byte + len(text)}
	}
	return ext.Position{Line: start.Line + n, Byte: len(text) - last - 1}
}

// toPoint は、本体の位置を tree-sitter の Point に写す（document の doc の「位置の変換」）。
func toPoint(p ext.Position) sitter.Point {
	return sitter.Point{Row: uint(p.Line), Column: uint(p.Byte)}
}
