package editor

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
)

// この節は、移動先の行の抜粋を出す「ポップアップで見る」（FR-110）である。

// peekLinesBefore と peekLinesTotal は、定義の範囲が分からないときに「ポップアップで見る」の抜粋に入れる、
// 移動先の行より前の行数と、全体の行数である。
const (
	peekLinesBefore = 3
	peekLinesTotal  = 20
)

// peekLines は、「ポップアップで見る」の抜粋にする行の範囲 [start, end) を返す。n は移動先の行数、at は移動先の行である。
//
// 提供者が定義の範囲（ext.EditorOpenParams.PeekRange）を渡していれば、その最初の行から最後の行までにする。
// 範囲の終わりが行の先頭なら、その行には定義の文字が無いので含めない。ファイルの末尾を越える終わりは、末尾までにする。
//
// 次のときは範囲を使わず、移動先の行の peekLinesBefore 行前から peekLinesTotal 行にする。関係の無い行を定義の全体として見せないためである。
//
//   - 範囲が移動先の位置を含まない（終わりが始まりより前のときと、空の範囲を含む）
//   - 移動先の位置がファイルの末尾より後にある
//   - 範囲が src（移動先の開いているバッファ。無ければ nil）の今の中身のものと言えない（peekRangeStale）
//
// req: FR-513
func peekLines(p *ext.EditorOpenParams, src *bufferState, n, at int) (start, end int) {
	if r := p.PeekRange; r != nil && !peekRangeStale(p, src) {
		s, e, pos := fromExtPos(r.Start), fromExtPos(r.End), fromExtPos(*p.Position)
		if s.Line >= 0 && !pos.Less(s) && pos.Less(e) && pos.Line < n {
			end = e.Line + 1
			if e.Byte <= 0 {
				end = e.Line
			}
			return s.Line, min(end, n)
		}
	}
	start = max(at-peekLinesBefore, 0)
	return start, min(start+peekLinesTotal, n)
}

// peekRangeStale は、p.PeekRange が、移動先の開いているバッファ src の今の中身を指すと言えないかを返す。
// 提供者がバージョン番号を付けていれば、今の番号と違うときである。付けていなければ、提供者はディスクのファイルで範囲を求めたとみなし、
// 保存していない変更があるときである。開いていないファイル（src が nil）は、ディスクの今の中身を抜粋にするので、古いとは扱わない。
func peekRangeStale(p *ext.EditorOpenParams, src *bufferState) bool {
	switch {
	case src == nil:
		return false
	case p.Version != nil:
		return uint64(*p.Version) != src.buf.Version()
	}
	return src.buf.Modified()
}

// peekSource は、editor/open の peek の移動先の、開いているバッファ src（無ければ nil）、パス path（ファイルでないバッファなら空）、
// 行 lines を返す。移動先が開いているバッファなら、その今の行を返す。開いていなければファイルを読む。
// 知らないバッファか、読めないファイルなら誤りを返す。
func (e *Editor) peekSource(p *ext.EditorOpenParams) (src *bufferState, path string, lines []string, err error) {
	path = p.Path
	if p.Buffer != nil {
		src = e.findBuffer(*p.Buffer)
		if src == nil {
			return nil, "", nil, invalidParams("unknown buffer %d", *p.Buffer)
		}
		path = src.path
	} else {
		src = e.findPath(e.absPath(p.Path))
	}
	if src != nil {
		for i := range src.buf.LineCount() {
			lines = append(lines, src.buf.Line(i))
		}
		return src, path, lines, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, "", nil, fmt.Errorf("%s を読めない: %w", path, err)
	}
	return nil, path, strings.Split(strings.TrimSuffix(string(data), "\n"), "\n"), nil
}

// peekOpen は、editor/open の peek（FR-110）を処理する。移動先の行の抜粋（peekLines）を、編集を禁止したファイルでないバッファとして、
// 読み込んでいる client のカーソルの近くのポップアップに出し、その抜粋のバッファを返す。カーソルは移動先の位置に置く。
// 移動先の行は peekSource が読む。
// :tabopen で広げると、抜粋を閉じて本物のファイルを開き、移動先の位置へ移る（expandFloat）。
//
// req: FR-110
func (e *Editor) peekOpen(p ext.EditorOpenParams) (*bufferState, error) {
	if e.inFocusedPopup() {
		e.showError(errFocusedPopup)
		return nil, errFocusedPopup
	}
	src, path, lines, err := e.peekSource(&p)
	if err != nil {
		return nil, err
	}
	pos := *p.Position
	at := min(max(pos.Line, 0), max(len(lines)-1, 0))
	start, end := peekLines(&p, src, len(lines), at)
	name := path
	if name == "" && src != nil {
		name = e.bufferName(src)
	} else if rel, err := filepath.Rel(e.workDir(), path); err == nil && filepath.IsLocal(rel) {
		name = rel
	}
	title := fmt.Sprintf("%s:%d", name, at+1)
	bs := e.newPopupBuffer(title, strings.Join(lines[start:end], "\n"), e.detectFileType(path, lines[0]), true)
	bs.role = roleExcerpt
	// 抜粋の最後の空行は、バッファが末尾の改行として扱うので、行に残らない。そこが移動先なら、残った最後の行に置く。
	line := min(at-start, bs.buf.LineCount()-1)
	bs.state.SetCursor(buffer.Position{Line: line, Byte: min(max(pos.Byte, 0), len(bs.buf.Line(line)))})
	target := ext.EditorOpenParams{Position: p.Position, Focus: true}
	if path != "" {
		target.Path = path
	} else {
		id := src.id
		target.Buffer = &id
	}
	f := &floatState{floatContent: &floatContent{kind: floatText, bs: bs}, title: title, scratch: true, transient: true, peek: &target}
	e.openFloat(f)
	return bs.bufferState, nil
}
