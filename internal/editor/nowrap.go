package editor

import (
	"maps"
	"slices"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// 拡張機能が指定した、行を折り返す窓でも折り返さずに描く行の塊（noWrap/set。基本設計 6.7 の「行の折り返し」の「折り返さない塊」。
// FR-388、FR-389）。
//
// 持ち方は隠した範囲（conceal.go）と同じく、拡張機能とバッファの組ごとに塊の並び（bufferState.noWrapLayers）を持ち、バッファの全体の表
// （bufferState.noWrapView。ui.NoWraps）を、描画と見た目の行の数え方（lineLayout）に渡す。
//
//   - 一覧が届いたら、その拡張機能の並びだけを作り直す。版の番号の扱いは診断と同じで、古い版の一覧は今の版へずらす（displayEdits）。
//     新しい塊は、前の並びの重なる塊の横の位置を引き継ぐ（ui.InheritNoWrapLeft）
//   - 編集のたびに、どの塊も、行番号の列の色（gutter.go）と同じ規則で行の番号をずらす（commitChange の shiftAllNoWraps）
//   - 拡張機能が止まったとき（clearExtension）、バッファを拡張機能へ送らなくなったとき（clearWithheld）、名前の無い空のバッファを
//     使い回したとき（replaceBuffer）は消す。隠した範囲と同じ契機である
//   - hideModes に insert を書いた一覧は、インサートモードの窓では使わない（hidemode.go。noWrapInsert）
//
// 塊の横の位置（左の端の列）は塊の項目（ui.NoWrapBlock）が持ち、描画（ui.Renderer）がカーソルに合わせて動かす。
// 拡張機能へは知らせない（window/change の範囲に入れない）。markdown の描画の拡張機能は、塊の行の全体を描いて送るので、
// 本体がどこまで横にずらしたかを知らなくても描ける。要る拡張機能が出てきたら、window/change の省ける項目として足す。

// setNoWraps は、noWrap/set の一覧を、diagnostic/set と同じ規則で、バージョン番号に応じてずらすか捨てて持つ（displayEdits）。
// 空の一覧はその組の一覧を消す。拡張機能へ送っていないバッファの一覧は捨てる（withheldBuffer）。
// バッファの外の行は切り、空になった塊は捨てる。
//
// req: FR-388
func (e *Editor) setNoWraps(extID string, p ext.NoWrapSetParams) {
	bs := e.findBuffer(p.Buffer)
	if bs == nil || e.withheldBuffer(p.Buffer) {
		return
	}
	eds, ok := bs.displayEdits(p.Version, len(p.Regions) == 0)
	if !ok {
		return
	}
	if len(p.Regions) == 0 {
		bs.removeNoWraps(extID)
		return
	}
	bs.noWrapHide = markHide(bs.noWrapHide, extID, hidesInInsert(p.HideModes))
	lines := bs.buf.LineCount()
	blocks := make([]*ui.NoWrapBlock, 0, len(p.Regions))
	for _, r := range p.Regions {
		start, end := r.StartLine, r.EndLine
		if len(eds) > 0 {
			start, end = shiftLineSpan(start, end, eds)
		}
		start, end = min(start, lines), min(end, lines)
		if start < end {
			blocks = append(blocks, ui.NewNoWrapBlock(start, end))
		}
	}
	ui.InheritNoWrapLeft(bs.noWrapLayers[extID], blocks)
	if bs.noWrapLayers == nil {
		bs.noWrapLayers = map[string][]*ui.NoWrapBlock{}
	}
	bs.noWrapLayers[extID] = blocks
	bs.setNoWrapLayers()
}

// shiftAllNoWraps は、バッファ bs のすべての拡張機能の折り返さない塊の行を、適用した変更 ch の編集に合わせてずらす（shiftLineSpan）。
// ずらして空になった塊は、拡張機能が次の一覧で置き換えるまで並びに残し、描画では使わない（ui.NoWraps.Changed）。
//
// req: FR-388
func (bs *bufferState) shiftAllNoWraps(ch buffer.Change) {
	if len(bs.noWrapLayers) == 0 || len(ch.Edits) == 0 {
		return
	}
	for _, blocks := range bs.noWrapLayers {
		for _, b := range blocks {
			b.Start, b.End = shiftLineSpan(b.Start, b.End, ch.Edits)
		}
	}
	if bs.noWrapView != nil {
		bs.noWrapView.Changed()
	}
	if bs.noWrapInsert != nil {
		bs.noWrapInsert.Changed()
	}
}

// removeNoWraps は、拡張機能 extID の折り返さない塊を消す。消すものが無ければ何もしない。
func (bs *bufferState) removeNoWraps(extID string) {
	if _, ok := bs.noWrapLayers[extID]; !ok {
		return
	}
	delete(bs.noWrapLayers, extID)
	delete(bs.noWrapHide, extID)
	bs.setNoWrapLayers()
}

// clearNoWraps は、バッファ bs のすべての折り返さない塊を消す。
func (bs *bufferState) clearNoWraps() {
	bs.noWrapLayers = nil
	bs.noWrapView = nil
	bs.noWrapHide = nil
	bs.noWrapInsert = nil
}

// setNoWrapLayers は、拡張機能ごとの塊の並びを、拡張機能の ID の順に並べて noWrapView にする。塊が無くなれば noWrapView を nil にする
// （塊の無いバッファの描画と数え方は、今までと同じ道を通る）。インサートモードの窓では使わない一覧（noWrapHide）があれば、
// それを除いた表を noWrapInsert にする（hidemode.go。隠した範囲の setConcealLayers と同じ）。
func (bs *bufferState) setNoWrapLayers() {
	layers := make([][]*ui.NoWrapBlock, 0, len(bs.noWrapLayers))
	var shown [][]*ui.NoWrapBlock
	for _, id := range slices.Sorted(maps.Keys(bs.noWrapLayers)) {
		layers = append(layers, bs.noWrapLayers[id])
		if !bs.noWrapHide[id] {
			shown = append(shown, bs.noWrapLayers[id])
		}
	}
	bs.noWrapView = setNoWrapView(bs.noWrapView, layers)
	if len(bs.noWrapHide) > 0 {
		bs.noWrapInsert = setNoWrapView(bs.noWrapInsert, shown)
	} else {
		bs.noWrapInsert = nil
	}
}

// setNoWrapView は、v（nil なら新しく作る）の並びを layers にして返す。塊が無ければ nil を返す。
func setNoWrapView(v *ui.NoWraps, layers [][]*ui.NoWrapBlock) *ui.NoWraps {
	if v == nil {
		v = &ui.NoWraps{}
	}
	v.SetLayers(layers)
	if v.Empty() {
		return nil
	}
	return v
}
