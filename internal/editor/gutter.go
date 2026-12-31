package editor

import (
	"maps"
	"slices"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// 拡張機能が行の範囲ごとに付ける、行番号の列の色（gutter/set。基本設計 6.7 の「行番号の列の色」。#397、FR-347）。
// 持ち方とずらし方は印（sign/set）と同じで、拡張機能とバッファの組ごとに一覧を持ち、編集のたびに行の番号をずらす。

// setGutter は、gutter/set の一覧を、diagnostic/set と同じ規則で、バージョン番号に応じてずらすか捨てて持つ（displayEdits）。
// 空の一覧はその組の一覧を消す。持ったかを返す。拡張機能へ送っていないバッファの一覧は捨てる（withheldBuffer）。
//
// req: FR-347
func (e *Editor) setGutter(extID string, p ext.GutterSetParams) bool {
	bs := e.findBuffer(p.Buffer)
	if bs == nil || e.withheldBuffer(p.Buffer) {
		return false
	}
	eds, ok := bs.displayEdits(p.Version, len(p.Highlights) == 0)
	if !ok {
		return false
	}
	if len(p.Highlights) == 0 {
		delete(bs.gutters, extID)
		return true
	}
	if bs.gutters == nil {
		bs.gutters = map[string][]ext.GutterHighlight{}
	}
	bs.gutters[extID] = shiftGutter(p.Highlights, eds)
	return true
}

// shiftGutter は、行の範囲を編集の列でずらした写しを返す。範囲の始まりと終わり（最後の行の次の行。半開）は、どちらも行の先頭の位置として扱い、
// 始まりは印（shiftSigns）と同じくずらす。範囲の中に行を足す編集では終わりが下へ動いて範囲が広がり、範囲の行を消す編集では狭まる。
//
//   - 終わりを最後の行の次の行で持つので、範囲の最後の行を消す（dd）と、終わりは消した行の位置へ寄り、範囲の外だった次の行には広がらない
//     （PR #507 のレビューの推奨 3。両端を含む形の前の実装と印は、消した行の位置へ寄った最後の行が次の行を指し、1 行広がった）
//   - 終わりの位置ちょうどへの挿入（範囲の次の行の上の O、次の行の先頭への入力）では終わりを動かさず、足した行は範囲に入れない
//     （shiftEnd。Neovim の extmark の end_right_gravity の既定の false と同じ）
//   - ずらした終わりが行の途中（バイトが 0 でない）なら、その行までを範囲にする。範囲の最後の行を次の行とつなぐ（J、:s で改行を消す）と、
//     終わり（次の行の先頭）はつないだ行の途中へ寄るので、つないだ行は範囲に残る（PR #507 の再レビューの必須 1。Neovim の extmark の
//     end_row と end_col でも残る）。範囲の最初の行を前の行とつなぐ（kJ）と、始まりは前の行の途中へ寄り、つないだ行が範囲の最初の行になる
//   - ずらして終わりが始まりより前になれば、始まりに揃える（空の範囲。範囲の行をすべて消したとき）。空の範囲は一覧に残し、何も描かない
//     （拡張機能が次の一覧で置き換えるまで、項目の数を変えない）
func shiftGutter(hs []ext.GutterHighlight, eds []buffer.Edit) []ext.GutterHighlight {
	out := make([]ext.GutterHighlight, len(hs))
	for i, h := range hs {
		if len(eds) > 0 {
			h.StartLine, h.EndLine = shiftLineSpan(h.StartLine, h.EndLine, eds)
		}
		out[i] = h
	}
	return out
}

// shiftLineSpan は、行の半開の範囲 [start, end) を、編集の列 eds でずらした範囲を返す（ずらし方は shiftGutter の doc）。
// 行番号の列の色（gutter/set）と、折り返さない塊（noWrap/set。nowrap.go）が使う。
func shiftLineSpan(start, end int, eds []buffer.Edit) (int, int) {
	start = shiftAll(buffer.Position{Line: start}, eds).Line
	e := buffer.Position{Line: end}
	for _, ed := range eds {
		e = shiftEnd(e, ed)
	}
	endLine := e.Line
	if e.Byte > 0 {
		endLine++
	}
	return start, max(endLine, start)
}

// shiftEnd は、範囲の終わりの位置 p を編集 ed でずらす。ed が p の位置への挿入（範囲が空で、開始が p）なら動かさず、ほかは shiftPos と同じにする。
func shiftEnd(p buffer.Position, ed buffer.Edit) buffer.Position {
	insertion := ed.Range.Start == ed.Range.End
	if insertion && ed.Range.Start == p {
		return p
	}
	return shiftPos(p, ed)
}

// shiftAllGutters は、バッファ bs のすべての拡張機能の行番号の列の色を、適用した変更 ch の編集に合わせてずらす。
func (bs *bufferState) shiftAllGutters(ch buffer.Change) {
	for id, hs := range bs.gutters {
		bs.gutters[id] = shiftGutter(hs, ch.Edits)
	}
}

// removeGutters は、拡張機能 extID の行番号の列の色を消す。
func (bs *bufferState) removeGutters(extID string) { delete(bs.gutters, extID) }

// clearGutters は、バッファ bs のすべての行番号の列の色を消す。
func (bs *bufferState) clearGutters() { bs.gutters = nil }

// uiGutter は、バッファの行番号の列の色を、拡張機能の ID の順（同じ拡張機能の中では一覧の順）に並べた描画の形にする。
// 後ろのものほど上に重ねる（composeDecorations と同じ並べ方）。
func (bs *bufferState) uiGutter() []ui.GutterHighlight {
	if len(bs.gutters) == 0 {
		return nil
	}
	attrs := map[ext.TextAttr]ui.Attr{}
	style := func(s *ext.GutterStyle) *ui.GutterStyle {
		if s == nil {
			return nil
		}
		out := &ui.GutterStyle{Style: s.Style}
		if s.Attr != nil {
			a, ok := attrs[*s.Attr]
			if !ok {
				a = uiAttr(s.Attr)
				attrs[*s.Attr] = a
			}
			out.Attr = a
		}
		return out
	}
	var out []ui.GutterHighlight
	for _, id := range slices.Sorted(maps.Keys(bs.gutters)) {
		for _, h := range bs.gutters[id] {
			out = append(out, ui.GutterHighlight{StartLine: h.StartLine, EndLine: h.EndLine, Number: style(h.Number)})
		}
	}
	return out
}
