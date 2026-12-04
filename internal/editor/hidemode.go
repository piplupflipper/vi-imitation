package editor

import (
	"slices"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// インサートモードの窓で描かない一覧（decoration/set、virtualText/set、conceal/set の hideModes。#528。FR-382。
// 基本設計 6.1 の「インサートモードの窓で描かない一覧」）。
//
// 拡張機能が hideModes に insert を書いた一覧は、インサートモードの窓では無いものとして扱う。
// 範囲の色、仮想テキスト、隠した範囲のどれも、拡張機能ごとの一覧（decorations、virtLayers、concealLayers）は消さずに持ち、
// 編集のたびにずらす処理（仮想テキストと隠した範囲）もこれまでと同じにする。そのうえで、バッファごとに 2 つの表を持つ。
//
//   - インサートモードでない窓の表（decoView、virtView、concealView）は、すべての一覧から作る
//   - インサートモードの窓の表（decoInsert、virtInsert、concealInsert）は、描かない一覧を除いて作る。描かない一覧が無ければ持たない
//     （範囲の色は decoView と同じものを指す）
//
// 描画（frame の Decorations、lineLayout の Virtual と Conceal）、列の数え方（望みの列、折り返し、gj と gk、マウスの位置）と、
// カーソルを隠した文字に置かない規則（concealQuery）は、どれも shown* で、そのときのモードの表を引く。
// モードが変わったときに作り直す処理は無いので、インサートモードを抜けた窓は、拡張機能との往復を待たずに、持っている一覧で描く。
// 仮想テキストと隠した範囲の 2 つの表は同じ層（ui.VirtualLayer、ui.ConcealLayer）を指すので、ずらすのは 1 回で、覚えを捨てる（Changed）のだけを 2 回にする。
//
// 窓のモードは、窓に出しているバッファ（client のタブ）の State のモードで見る。バッファをタブに持つ client は 1 つ（FR-62）で、
// そのバッファのキーはその State が受けるので、これが窓ごとのモードになる。フォーカスのあるポップアップの中でインサートモードにしても
// （ポップアップの入力の行など）、下のタブのバッファの State はインサートモードでないので、タブは素にしない。

// hidesInInsert は、一覧の hideModes（ext の hidemode.go）が、インサートモードの窓で描かないことを表すかを返す。
// 名前は exthost が Validate で確かめてある（0.32.0 の本体が知るのは insert だけ）。
//
// req: FR-382
func hidesInInsert(ms []ext.Mode) bool {
	return slices.Contains(ms, ext.ModeInsert)
}

// markHide は、拡張機能 extID の一覧をインサートモードの窓で描かないか（hide）を、m に書いて返す。m は nil でもよい。
func markHide(m map[string]bool, extID string, hide bool) map[string]bool {
	if !hide {
		delete(m, extID)
		return m
	}
	if m == nil {
		m = map[string]bool{}
	}
	m[extID] = true
	return m
}

// inInsert は、バッファ bs を出している窓が、インサートモードかを返す（このファイルの doc の「窓のモード」）。
func (bs *bufferState) inInsert() bool {
	return bs.state != nil && bs.state.Mode() == command.ModeInsert
}

// shownDecorations は、インサートモードの窓（insert が true）か、そうでない窓に描く範囲の色の表を返す。
//
// req: FR-382
func (bs *bufferState) shownDecorations(insert bool) *ui.Decorations {
	if insert && bs.decoSplit {
		return bs.decoInsert
	}
	return bs.decoView
}

// shownVirtual は、インサートモードの窓（insert が true）か、そうでない窓に描く仮想テキストの表を返す。無ければ nil である。
//
// req: FR-382
func (bs *bufferState) shownVirtual(insert bool) *ui.VirtualTexts {
	if insert && len(bs.virtHide) > 0 {
		return bs.virtInsert
	}
	return bs.virtView
}

// shownConceals は、インサートモードの窓（insert が true）か、そうでない窓の隠した範囲の表を返す。無ければ nil である。
//
// req: FR-382
func (bs *bufferState) shownConceals(insert bool) *ui.Conceals {
	if insert && len(bs.concealHide) > 0 {
		return bs.concealInsert
	}
	return bs.concealView
}

// buildDecorationViews は、src の一覧から、インサートモードでない窓の表と、インサートモードの窓の表を作る。イベントループの外で呼ぶ。
// インサートモードで描かない一覧（decoSource.hide）が無ければ、split を false にし、インサートモードの窓の表は作らない（nil）。
// どの一覧も描かないなら、split が true で、インサートモードの窓の表は nil である。
//
// req: FR-382
func buildDecorationViews(src []decoSource, lines int) (view, insert *ui.Decorations, split bool) {
	view = buildDecorations(src, lines)
	if !slices.ContainsFunc(src, func(s decoSource) bool { return s.hide }) {
		return view, nil, false
	}
	shown := slices.DeleteFunc(slices.Clone(src), func(s decoSource) bool { return s.hide })
	if len(shown) == 0 {
		return view, nil, true
	}
	return view, buildDecorations(shown, lines), true
}
