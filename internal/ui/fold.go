package ui

import (
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/piplupflipper/vi-imitation/internal/fold"
)

// 折りたたみ（拡張機能の fold/set と、za などの開閉。FR-464、FR-465。基本設計 6.7 の「折りたたみ」）の描き方。
//
// 範囲と開閉の状態は internal/fold の表（Frame.Folds）が持つ。描画は、閉じた範囲の最初の行だけを描き、残りの行を高さ 0 として飛ばす。
//
//   - 閉じた行は「最初の行 ⋯ N 行 最後の行の閉じの部分」の 1 行である（drawFold）。N は隠した行の数で、最後の行も数える。
//     見比べの間は、隠した変更の行の数も出す（FR-508）
//   - 閉じた行は、行を折り返す窓でも折り返さず、行の先頭から描いて右の端で切る。折り返さない窓が横にスクロールしていても、先頭から描く
//     （Neovim 0.12.5 の折りたたんだ行と同じ。2026-12-23 に確かめた）
//   - カーソルが閉じた範囲にあれば、本文の 0 列目に描き、窓を横にスクロールさせない（同上）
//   - 表示の位置は、隠した行を除いて数えた行の番号（fold.Table の Index）で数える。縦の位置の数え方（internal/scroll）とスクロールバーは、
//     範囲の 2 行目からを除いたバッファと同じ結果になる
//   - 行番号の列を出していれば、閉じた行の、行番号の列の右の端の 1 列（ほかの行では空けている列）に印（SymbolFoldMark）を描く（FR-466）。
//     本文が長くて「⋯ N 行」が右の端で切れても、印で閉じていると分かる。開いている範囲の行には描かない。
//     印を押すと範囲を開く（HitTest の HitFoldMark）
//
// 表示領域の行ごとの色と印（診断、範囲の色、選択、印の列、行番号の列の色）は、表示領域の最初の行から下へ並ぶ見える行の番号
// （drawer.lines）で引く。バッファの行の番号の差では引けないためである。

// foldEllipsis は、閉じた行の、最初の行の後に出す、隠した行の数の文字列の始まりである。
const foldEllipsis = "⋯"

// foldMarkColumn は、折りたたみの印（FR-466）を描く画面の列（行番号の列の右の端）と、印の文字列を返す。
// 行番号の列を出していないか、画面の幅に収まらないか、記号が空（CheckSymbol を通っていない、幅が 1 でない値を含む）なら ok は false である。
func (r *Renderer) foldMarkColumn() (col int, mark string, ok bool) {
	col, mark = r.signWidth()+r.numWidth-1, r.symbol(SymbolFoldMark)
	return col, mark, r.numWidth > 0 && col < r.Width && StringWidth(mark, DefaultTabStop) == 1
}

// drawFoldMark は、閉じた行を描く表示領域の row 行目の行番号の列に、折りたたみの印を描く。
// 色は、行番号の列の色 a（StyleLineNr と拡張機能の色）の上に StyleFoldMark を重ねる。
//
// req: FR-466
func (d *drawer) drawFoldMark(row int, a Attr) {
	if col, mark, ok := d.r.foldMarkColumn(); ok {
		d.g.set(row, col, Cell{Text: mark, Width: 1, Attr: a.Over(d.theme.attr(StyleFoldMark))})
	}
}

// onFoldMark は、表示領域の row 行目の col 列目が、直前の Render が描いた折りたたみの印の上かを返す。
// 上の端の帯（FR-237）に隠れた印は、押せないので false にする。
//
// req: FR-466
func (r *Renderer) onFoldMark(row, col int) bool {
	if row < 0 || row >= min(r.textRows(), len(r.view)) || !r.view[row].fold || r.hits.band.contains(row, col) {
		return false
	}
	x, _, ok := r.foldMarkColumn()
	return ok && col == x
}

// foldEndWords は、閉じた範囲の最後の行の始まりにあれば閉じの行とみなす予約語である（shell、Lua、Ruby、Vim script、CMake など）。
// どれも小文字にして比べる。
var foldEndWords = map[string]bool{
	"end": true, "fi": true, "done": true, "esac": true, "od": true,
	"endif": true, "endfor": true, "endforeach": true, "endwhile": true, "endfunction": true, "endfunc": true, "endmacro": true,
	"endtry": true, "endcase": true, "endmodule": true, "endclass": true, "endblock": true,
}

// foldTail は、範囲の最後の行 last のうち、閉じた行につなぐ部分の始まりのバイトの位置を返す。つながないなら ok は false である。
//
// つなぐのは、行頭の空白を除いた残りが、閉じの記号（}、)、]、</）か予約語（foldEndWords）で始まる行だけである。
// さらに、字下げが最初の行 first より深ければつながない。Python のように閉じの行が無い言語でも、最後の文が複数行の呼び出しなら最後の行は
// ")" になるが、その字下げは範囲の最初の行より深く、範囲を閉じる記号ではないためである。言語の名前は見ない。
//
// req: FR-465
func foldTail(first, last string) (from int, ok bool) {
	body := strings.TrimLeft(last, " \t")
	from = len(last) - len(body)
	if body == "" || StringWidth(last[:from], DefaultTabStop) > StringWidth(first[:len(first)-len(strings.TrimLeft(first, " \t"))], DefaultTabStop) {
		return 0, false
	}
	if strings.ContainsRune("})]", rune(body[0])) || strings.HasPrefix(body, "</") {
		return from, true
	}
	n := strings.IndexFunc(body, func(r rune) bool {
		return r != '_' && (r < 'A' || r > 'Z') && (r < 'a' || r > 'z') && (r < '0' || r > '9') && r < utf8.RuneSelf
	})
	if n < 0 {
		n = len(body)
	}
	return from, foldEndWords[strings.ToLower(body[:n])]
}

// folded は、行 n が閉じた範囲に入っているかを返す（残る行を含む）。
func (r *Renderer) folded(n int) bool {
	_, ok := r.folds.ClosedAt(n)
	return ok
}

// collectLines は、表示領域の最初の行から下へ並ぶ見える行の番号を、表示領域の行数より 1 つ多く d.lines に入れる
// （見比べの詰め物の行は、表示領域の下の行に付くことがある）。バッファの最後の行より後ろも、そのまま続けて数える。
func (d *drawer) collectLines(rows int) {
	d.lines = make([]int, rows+1)
	n := d.r.top
	for i := range d.lines {
		d.lines[i] = n
		n = d.r.folds.Next(n)
	}
}

// slot は、行 line が、d.lines の何番目かを返す。無ければ（表示領域の外か、隠した行）-1 である。
func (d *drawer) slot(line int) int {
	if i := d.slotFrom(line); i < len(d.lines) && d.lines[i] == line {
		return i
	}
	return -1
}

// slotFrom は、d.lines のうち line 以上の最初の行の添字を返す。無ければ len(d.lines) である。
func (d *drawer) slotFrom(line int) int {
	if len(d.lines) == 0 || line <= d.lines[0] {
		return 0
	}
	if !d.r.folds.Folded() {
		return min(line-d.lines[0], len(d.lines))
	}
	return sort.SearchInts(d.lines, line)
}

// slots は、行 first から last まで（両端を含む）のうち、表示領域の rows 行に描きうるバッファの行の、d.lines での範囲 [lo, hi) を返す。
func (d *drawer) slots(first, last, rows int) (lo, hi int) {
	last = min(last, d.text.LineCount()-1)
	if last < first || len(d.lines) == 0 || last < d.lines[0] || first > d.lines[len(d.lines)-1] {
		return 0, 0
	}
	return d.slotFrom(first), min(d.slotFrom(last+1), rows)
}

// drawFold は、閉じた範囲 s を、表示領域の row 行目に 1 行で描く。最初の行は、ふつうの行と同じ色で行の先頭から描く。
// その後に、空白と「⋯ N 行」（StyleFold）を、続けて空白と最後の行の閉じの部分（foldTail）を最後の行の色で描き、右の端で切る。
// 行末の記号（whitespace.eol）と行末の仮想テキストは描かない。隠した行に付いた診断、範囲の色、印は出さない。
//
// 選択は、最初の行と最後の行にはそれぞれの行の選択を、間には、隠した行に掛かる選択と、行単位の選択を重ねる。
//
// 見比べの間に、隠した行（もう片側だけにある行を含む）に変更があれば、「⋯ N 行」の後に「（変更 M 行）」を続ける。
// もう片側だけにある範囲を閉じると、この側では隠した行が無く、「⋯ 0 行」になることがある。
//
// 変更の無い行の並びを閉じた行（fold.Table の Unchanged）には、最後の行の閉じの部分をつながない。並びは構文のまとまりではなく、
// 最初の行と最後の行の括弧が対応しないためである。
//
// req: FR-465, FR-508, FR-533
func (d *drawer) drawFold(row int, s fold.Span) {
	idx := d.slot(s.Start)
	w, x0 := d.r.textWidth(), d.r.textLeft()
	x := d.drawPart(row, linePart{line: s.Start, idx: idx, fold: true})
	mid := Attr{}
	if sel := d.f.Selection; sel.Active {
		from, to := sel.Start, sel.End
		if to.Less(from) {
			from, to = to, from
		}
		if from.Line < s.End && to.Line >= s.Start && (sel.Linewise || to.Line > s.Start) {
			mid = d.theme.attr(StyleVisual)
		}
	}
	put := func(text string, a Attr) {
		if x < w {
			x = d.r.drawTextFrom(d.g, row, x0+x, x0+w, text, a.Over(mid)) - x0
		}
	}
	put(" ", Attr{})
	n := fmt.Sprintf("%s %d 行", foldEllipsis, s.End-s.Start-1)
	if c := d.r.folds.Changed(s.Start); c > 0 {
		n += fmt.Sprintf("（変更 %d 行）", c)
	}
	put(n, d.theme.attr(StyleFold))
	last := s.End - 1
	if last >= d.text.LineCount() || last == s.Start || d.r.folds.Unchanged(s.Start) {
		return
	}
	text := d.text.Line(last)
	if from, ok := foldTail(d.text.Line(s.Start), text); ok {
		put(" ", Attr{})
		col, _, _ := d.r.rule.plainCell(last, text, from)
		d.drawPart(row, linePart{line: last, idx: -1, left: col - x, clip: x, fold: true})
	}
}
