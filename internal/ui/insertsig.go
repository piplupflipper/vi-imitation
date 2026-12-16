package ui

import "fmt"

// インサートモードで、カーソルのある関数の呼び出しのシグネチャの窓（Frame.Signature。FR-428。基本設計 6.3 の 2/2 の「シグネチャの表示」と
// 「窓の置き場所」）の描き方。
//
// 窓は、補完の一覧を置いていれば一覧と反対の側（一覧が下なら上、上なら下）に置き、反対の側に 1 行も取れなければ描かない。
// 一覧を置いていなければ、カーソルの行の上に置き、上に 1 行も取れなければ下に置く。どちらもカーソルの行には重ねない。
// 説明の窓（drawInsertDoc）は一覧と同じ側に置くので、3 つの窓は重ならない。
// 窓の左の端は、カーソルの列に合わせ、画面の右の端を越えるなら左へずらす。
// シグネチャは 1 行の文字列で、窓の幅で空白の位置で折り返し（wrapWords）、いまの引数（Signature.Active）を StylePopupMatch で重ねる。
// 折り返した行が窓の行に入らなければ、入る行で切る。いまの引数の始まりの行が入らないときは、その行が窓の最初の行になるまで送る。

// シグネチャの窓の大きさ（仮。FR-428）。
const (
	// sigMaxWidth は、シグネチャの窓の列数の上限である（枠線と左右の余白を含む。説明の窓の docMaxWidth と同じ数え方。
	// 数は blink.cmp の signature.window.max_width の既定と同じ）。
	sigMaxWidth = 100
	// sigMaxRows は、シグネチャの窓の本文の行数の上限である（枠線を含まない。blink.cmp の signature.window.max_height の既定と同じ）。
	sigMaxRows = 10
)

// Signature は、インサートモードで、カーソルのある関数の呼び出しのシグネチャである（Frame.Signature。FR-428）。
type Signature struct {
	// Label は、シグネチャの 1 行の文字列（"func Println(a ...any) (n int, err error)" など）である。改行を含めない。
	Label string
	// Active は、いま入力している引数の、Label の中のバイトの範囲 [ActiveStart, ActiveEnd) があることである。
	Active                 bool
	ActiveStart, ActiveEnd int
	// Count と Index は、シグネチャの数と、Label のシグネチャの 0 から数えた番号である。Count が 2 以上なら、Label の後ろに
	// " (2/3)" の形で添える。
	Count, Index int
}

// text は、窓に出す文字列（Label と、シグネチャが複数なら番号と数）を返す。
func (s *Signature) text() string {
	if s.Count > 1 {
		return s.Label + fmt.Sprintf(" (%d/%d)", s.Index+1, s.Count)
	}
	return s.Label
}

// drawSignature は、シグネチャ s の窓を描く（FR-428）。menu は置いた補完の一覧の矩形で、hasMenu が偽なら一覧を置いていない。
// curRow と curCol はカーソルの画面の位置、rows はバッファの表示領域の行の数である。置き方はパッケージの上の節にある。
// 枠線の記号（SymbolPopupBorder）があれば枠線を描く（色は StylePopupBorder。ホバーと説明の窓と同じ）。窓の中は StylePopup である。
//
// req: FR-428
func (r *Renderer) drawSignature(g *Grid, theme Theme, s *Signature, menu rect, hasMenu bool, curRow, curCol, rows int) {
	if s == nil || s.Label == "" || curRow < 0 || curRow >= rows || r.Width <= 0 {
		return
	}
	chars, bordered := r.border()
	b := 0
	if bordered {
		b = 1
	}
	textW := min(r.Width, sigMaxWidth) - 2*b - 2
	if textW < 1 {
		return
	}
	text := s.text()
	tabStop := tabStopOr(r.tabStop)
	lines := wrapWords(0, text, textW, tabStop)
	// カーソルの行を折り返しているときは、その行の見た目の行の全部を避ける（上に置くなら最初の見た目の行の上、下に置くなら
	// 最後の見た目の行の下）。
	lineTop, lineBot := curRow, curRow
	if curRow < len(r.view) {
		lineTop = max(curRow-r.view[curRow].k, 0)
		for lineBot+1 < rows && lineBot+1 < len(r.view) && r.view[lineBot+1].line == r.view[curRow].line && r.view[lineBot+1].k > 0 {
			lineBot++
		}
	}
	above, below := lineTop, rows-lineBot-1
	var up bool
	switch {
	case hasMenu:
		menuBelow, _ := menuSide(menu, curRow, rows)
		up = menuBelow
	default:
		up = above-2*b >= 1
	}
	avail := below
	if up {
		avail = above
	}
	h := min(len(lines), sigMaxRows, avail-2*b)
	if h < 1 {
		return
	}
	first := 0
	if s.Active {
		for i, l := range lines {
			if s.ActiveStart >= l.start && (s.ActiveStart < l.end || i == len(lines)-1) {
				if i >= h {
					first = min(i, len(lines)-h)
				}
				break
			}
		}
	}
	w := 1
	for _, l := range lines[first : first+h] {
		w = max(w, StringWidth(text[l.start:l.end], tabStop))
	}
	w = min(w, textW)
	boxW := w + 2
	x0 := max(min(curCol, r.Width-boxW-b), b) // 窓の中の左の端（枠線を除く）
	top := lineBot + 1 + b
	if up {
		top = lineTop - h - b
	}
	a := theme.attr(StylePopup)
	am := a.Over(theme.attr(StylePopupMatch))
	if bordered {
		r.drawBorder(g, theme, chars, top, x0, h, boxW)
	}
	for i := range h {
		row := top + i
		l := lines[first+i]
		clearSplit(g, row, x0, x0+boxW)
		for c := range boxW {
			g.set(row, x0+c, blank(a))
		}
		// いまの引数の前、いまの引数、後ろの 3 つに分けて描く。タブ文字の幅は、窓の本文の左の端から数える。
		segs := [3][2]int{{l.start, l.end}, {l.end, l.end}, {l.end, l.end}}
		if s.Active {
			as, ae := min(max(s.ActiveStart, l.start), l.end), min(max(s.ActiveEnd, l.start), l.end)
			segs = [3][2]int{{l.start, as}, {as, ae}, {ae, l.end}}
		}
		col := 0
		for k, sg := range segs {
			sa := a
			if k == 1 {
				sa = am
			}
			col = r.drawGlyphs(g, row, x0+1, col, w, text[sg[0]:sg[1]], sa)
		}
	}
	r.hits.cover(top-b, x0-b, h+2*b, boxW+2*b)
}
