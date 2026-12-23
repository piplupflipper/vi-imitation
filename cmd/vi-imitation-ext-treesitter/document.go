package main

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"sort"

	sitter "github.com/tree-sitter/go-tree-sitter"

	"github.com/piplupflipper/vi-imitation/ext"
)

// errEditOutOfRange は、編集の位置が手元の全文の外を指すことを表す。
var errEditOutOfRange = errors.New("edit out of range")

// errCancelled は、document の cancel が真を返したか、パーサーの取り消しの印が立ったので、編集の適用か解析を途中でやめたことを表す。
var errCancelled = errors.New("cancelled")

// document は、1 つのバッファの構文木と、それを作ったもとの全文である。
//
// 位置の変換: 本体の位置（ext.Position）は、行の番号と行の先頭からのバイト数の組で、どちらも 0 から数える（基本設計 4.1）。
// tree-sitter の Point も、行（Row）と行の先頭からのバイト数（Column）の組で、0 から数え、行は "\n" で区切る。
// 本体は末尾の改行を含めない全文を送り、行を "\n" で区切るので、両者は同じ値になり、変換は型を写すだけである。
// 全文の中のバイト位置は、行の先頭のバイト位置の表（lineStarts）から求める。
type document struct {
	lang *language
	tree *sitter.Tree
	// src は、tree を作ったもとの全文である。末尾の改行を含めない（ext.BufferOpenParams）。
	src []byte
	// lineStarts は、各行の先頭のバイト位置である。lineStarts[0] は 0 で、長さは行の数である。
	lineStarts []int
	// cancel は、編集の適用と色の一覧の計算を途中でやめるかを返す関数である。nil なら途中でやめない。
	// 解析の goroutine は、拡張機能が終わるときに真を返す関数を入れる（highlighter.stopping）。
	// 溜まった編集の適用と大きい全文の計算は数秒から数十秒かかることがあり、終わりを待つと、本体が終わった後も拡張機能が残る（#556）。
	// tree-sitter の解析そのものは、cancel ではなく、パーサーの取り消しの印で途中でやめる（parse の doc）。
	cancel func() bool
	// lineEdits は、applyEdits が適用した編集のうち、行の数を変えたものを、適用した順に並べたものである。
	// 折りたためる範囲（fold.go）が使う。解析の goroutine が、解析のたびに取り出して空にする。
	lineEdits []lineEdit
}

// newDocument は、text を全文から解析した document を作る。
// cancel は document の cancel に入れる。nil でもよい。
// パーサーの取り消しの印が立って解析を途中でやめたときは、構文木の無い（tree が nil の）document を返す。
func newDocument(lang *language, text string, cancel func() bool) *document {
	d := &document{lang: lang, cancel: cancel}
	_ = d.reset(text)
	return d
}

// reset は、構文木を捨て、text を全文から解析し直す。
// パーサーの取り消しの印が立って解析を途中でやめたときは、errCancelled を返し、構文木を持たない（tree が nil の）状態にする。
func (d *document) reset(text string) error {
	d.close()
	d.src = []byte(text)
	d.lineStarts = lineStartsOf(d.src)
	d.tree = d.parse(nil)
	if d.tree == nil {
		return errCancelled
	}
	return nil
}

// cancelled は、cancel が真を返すかどうかを返す。cancel が nil なら偽である。
func (d *document) cancelled() bool {
	return d.cancel != nil && d.cancel()
}

// parse は、d.src を、old（nil でもよい）を前の構文木にして解析する。
// パーサーの取り消しの印（highlighter.cancelFlag。Parser.SetCancellationFlag）が立っていたら解析を途中でやめ、
// パーサーの途中の状態を捨てて nil を返す。
// tree-sitter は、途中でやめたパーサーで次に解析すると続きから再開するので、捨てないと別の全文の解析に混ざる。
//
// 途中で止める手段に、進み具合の関数（ParseOptions.ProgressCallback）は使わない。go-tree-sitter v0.25.0 の Parser.ParseWithOptions は、
// 渡した ParseOptions を大域の表（github.com/mattn/go-pointer の store）に pointer.Save で登録したまま外さない（parser.go。Unref が無い）。
// 関数が閉じ込めた document（全文と行の頭の表）が解析のたびに残り、605 KB の JSON を 200 回開いて閉じると拡張機能の RSS が 694 MB になった（PR #557 の再レビュー）。
func (d *document) parse(old *sitter.Tree) *sitter.Tree {
	t := d.lang.parser.Parse(d.src, old)
	if t == nil {
		d.lang.parser.Reset()
	}
	return t
}

// close は、構文木の C のメモリを解放する。
func (d *document) close() {
	if d.tree != nil {
		d.tree.Close()
		d.tree = nil
	}
}

// applyEdits は、buffer/change の編集を、逐次の数え方（ext.BufferChangeParams）のまま先頭から 1 つずつ、構文木と全文に適用し、増分で解析し直す。
//
// 各編集は直前の編集までを適用した全文で数えてあるので、適用するたびに数え直さずに、
// tree-sitter の InputEdit（開始・古い終わり・新しい終わりのバイト位置と Point）が得られる（基本設計 6.1）。
// 編集の位置が全文の外を指すときは errEditOutOfRange を包んだ誤りを返す。そのときの構文木と全文は途中までの編集を適用したものなので、呼び出し側は reset で解析し直す。
// cancel が真を返したら編集の途中で、パーサーの取り消しの印が立ったら解析の途中でやめて errCancelled を返す。
// そのときの document は使えない（構文木が nil か、全文と食い違う）。
//
// 全文と行の先頭の表は、最初に 1 回だけ写し、以後はその写しをその場で書き換える（splice）。
// 前の全文と表は treeStore と共有していて（storedTree の doc）、書き換えると別の goroutine が読む全文が変わるためである。
// 1 つの編集の適用は、全文の後ろを詰めるか広げる memmove と、行の先頭の表の後ろをずらす分で、全文の長さに比例する。
// 編集が多いと全体は編集の数と全文の長さの積になるので、呼び出し側（highlighter.process）は、
// 編集が maxIncrementalEdits を超えたら、これを呼ばずに最後の全文から解析し直す。
//
// req: FR-35
func (d *document) applyEdits(edits []ext.Edit) error {
	if len(edits) > 0 {
		d.src = slices.Clone(d.src)
		d.lineStarts = slices.Clone(d.lineStarts)
	}
	for i, e := range edits {
		if d.cancelled() {
			return errCancelled
		}
		if err := d.applyEdit(e); err != nil {
			return fmt.Errorf("edit %d: %w", i, err)
		}
	}
	old := d.tree
	d.tree = d.parse(old)
	old.Close()
	if d.tree == nil {
		return errCancelled
	}
	return nil
}

// applyEdit は、1 つの編集を構文木と全文に適用する。構文木の解析し直しはしない。
// d.src と d.lineStarts をその場で書き換えるので、applyEdits が写した後に呼ぶ。
func (d *document) applyEdit(e ext.Edit) error {
	ie, err := d.inputEdit(e)
	if err != nil {
		return err
	}
	newEnd := endPosition(e.Range.Start, e.Text)
	if e.Range.Start.Line != e.Range.End.Line || newEnd.Line != e.Range.End.Line {
		d.lineEdits = append(d.lineEdits, lineEdit{start: e.Range.Start, end: e.Range.End, newEnd: newEnd, atLineEnd: e.Range.End.Byte == d.lineLen(e.Range.End.Line)})
	}
	d.tree.Edit(&ie)
	d.splice(e, int(ie.StartByte), int(ie.OldEndByte))
	return nil
}

// splice は、全文の [start, oldEnd) を e.Text に置き換え、行の先頭の表を、編集の行の分だけ直す。
// 全文はその場で詰めるか広げ、行の先頭の表は、編集の始まりの行より後ろを、消した行と足した行の分だけ入れ替えてずらす
// （markdown の描画の拡張機能の document.splice と同じ形）。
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

// inputEdit は、いまの全文に対する編集 e を、tree-sitter の InputEdit に写す。
// 開始と古い終わりは編集の範囲そのもの、新しい終わりは開始の位置に e.Text を挿入した直後の位置である。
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

// lineLen は、line 行目の長さ（改行を含まない）を返す。
func (d *document) lineLen(line int) int {
	if line+1 < len(d.lineStarts) {
		return d.lineStarts[line+1] - 1 - d.lineStarts[line]
	}
	return len(d.src) - d.lineStarts[line]
}

// position は、全文の中のバイト位置 off を、本体の位置に写す。
func (d *document) position(off int) ext.Position {
	// off を含む行は、先頭が off 以下の最後の行である。
	line := sort.Search(len(d.lineStarts), func(i int) bool { return d.lineStarts[i] > off }) - 1
	return ext.Position{Line: line, Byte: off - d.lineStarts[line]}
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
