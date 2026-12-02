package editor

import (
	"maps"
	"slices"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// 拡張機能が行の範囲ごとに付ける、行番号の列と印の列の色（gutter/set。基本設計 6.7 の「行番号の列の色」。#397、FR-347）。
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

// shiftGutter は、行の範囲を編集の列でずらした写しを返す。範囲の始まりと終わりは、どちらも行の先頭の位置として扱う（shiftSigns と同じ）。
// 範囲の中に行を足す編集では終わりが下へ動いて範囲が広がり、範囲の行を消す編集では狭まる。ずらして終わりが始まりより前になれば、始まりに揃える。
func shiftGutter(hs []ext.GutterHighlight, eds []buffer.Edit) []ext.GutterHighlight {
	out := make([]ext.GutterHighlight, len(hs))
	for i, h := range hs {
		if len(eds) > 0 {
			h.StartLine = shiftAll(buffer.Position{Line: h.StartLine}, eds).Line
			h.EndLine = max(shiftAll(buffer.Position{Line: h.EndLine}, eds).Line, h.StartLine)
		}
		out[i] = h
	}
	return out
}

// shiftAllGutters は、バッファ bs のすべての拡張機能の行番号の列の色を、編集の列 eds に合わせてずらす。
func (bs *bufferState) shiftAllGutters(eds []buffer.Edit) {
	for id, hs := range bs.gutters {
		bs.gutters[id] = shiftGutter(hs, eds)
	}
}

// uiGutter は、バッファの行番号の列と印の列の色を、拡張機能の ID の順（同じ拡張機能の中では一覧の順）に並べた描画の形にする。
// 後ろのものほど上に重ねる（decoSources と同じ並べ方）。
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
			out = append(out, ui.GutterHighlight{StartLine: h.StartLine, EndLine: h.EndLine, Number: style(h.Number), Sign: style(h.Sign)})
		}
	}
	return out
}
