package editor

import (
	"fmt"
	"slices"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
)

// 拡張機能の表示のデータ（基本設計 6.7）の、種類ごとの処理の表である。
//
// 種類を足すときは、displayKinds に 1 行を足す。通知を受け取る（handleEvent）、編集に合わせてずらす（commitChange）、
// 消す（clearWithheld、clearExtension、replaceBuffer）の処理は、この表を順に呼ぶので、直さなくてよい。
// このほかに、その種類だけのファイルの外で、次を足す。
//
//   - internal/editor: 状態を持つ bufferState のフィールドと、描画へ渡す行（lineLayout か frame）。
//     hideModes を持つ種類では、インサートモードの窓の表を選ぶ関数も足す（hidemode.go の shown*）
//   - internal/exthost: 通知の型と、その isEvent と Target（event.go。DisplaySet）、通知を読み込む case（handler.go）。
//     case を忘れると、通知は Debug の記録だけを残して捨てられ、receiveDisplay まで届かない
//   - ext: APIVersion（doc.go）

// displayKind は、表示のデータの 1 つの種類の処理である。
// 表の行はフィールドの名前を書かずに並べ、足し忘れた処理があればコンパイルが失敗するようにする。
type displayKind struct {
	// receive は、ev がこの種類の通知なら、その一覧をバッファ bs に持って true を返す。ほかの種類の通知なら、何もせずに false を返す。
	// chs は、一覧を計算した版から今までの変更である（空の一覧では nil。displayEdits）。持つかどうかは、呼ぶ前に決めてある（receiveDisplay）。
	receive func(e *Editor, bs *bufferState, ev exthost.DisplaySet, chs []buffer.Change) bool
	// shift は、適用した変更 ch の編集に合わせて、すべての拡張機能の分の位置をずらす。
	shift func(bs *bufferState, ch buffer.Change)
	// remove は、拡張機能 extID の分を消す。
	remove func(bs *bufferState, extID string)
	// clear は、すべての拡張機能の分を消す。
	clear func(bs *bufferState)
	// order は、消すときの順番の決め方である。
	order clearOrder
}

// clearOrder は、すべての種類を消すときの、種類の順番の決め方である。
type clearOrder int

const (
	// clearInTableOrder は、表の順に消す種類である。
	clearInTableOrder clearOrder = iota
	// clearAtEdge は、拡張機能の分かバッファの分を消すときは最後に、内容を置き換えるときは最初に消す種類（範囲の色）である。
	clearAtEdge
)

// displayKinds は、表示のデータの種類の表である。並びは、編集に合わせてずらす順（commitChange）である。
var displayKinds = [...]displayKind{
	{
		on(func(_ *Editor, bs *bufferState, ev *exthost.DiagnosticSet, chs []buffer.Change) {
			bs.setDiagnostics(ev.Extension, ev.Params, chs)
		}),
		(*bufferState).shiftAllDiagnostics, (*bufferState).removeDiagnostics, (*bufferState).clearDiagnostics, clearInTableOrder,
	},
	{
		on(func(_ *Editor, bs *bufferState, ev *exthost.SignSet, chs []buffer.Change) {
			bs.setSigns(ev.Extension, ev.Params, chs)
		}),
		(*bufferState).shiftAllSigns, (*bufferState).removeSigns, (*bufferState).clearSigns, clearInTableOrder,
	},
	{
		on(func(_ *Editor, bs *bufferState, ev *exthost.GutterSet, chs []buffer.Change) {
			bs.setGutter(ev.Extension, ev.Params, chs)
		}),
		(*bufferState).shiftAllGutters, (*bufferState).removeGutters, (*bufferState).clearGutters, clearInTableOrder,
	},
	{
		on(func(e *Editor, bs *bufferState, ev *exthost.DecorationSet, _ []buffer.Change) {
			bs.setDecorations(e, ev.Extension, ev.Params) // 層を作り始めるときに、変更を引き直す（startDecoBuild）
		}),
		(*bufferState).shiftAllDecorations, (*bufferState).removeDecorations, (*bufferState).clearDecorations, clearAtEdge,
	},
	{
		on(func(_ *Editor, bs *bufferState, ev *exthost.VirtualTextSet, chs []buffer.Change) {
			bs.setVirtualTexts(ev.Extension, ev.Params, chs)
		}),
		(*bufferState).shiftAllVirtualTexts, (*bufferState).removeVirtualTexts, (*bufferState).clearVirtualTexts, clearInTableOrder,
	},
	{
		on(func(_ *Editor, bs *bufferState, ev *exthost.ConcealSet, chs []buffer.Change) {
			bs.setConceals(ev.Extension, ev.Params, chs)
		}),
		(*bufferState).shiftAllConceals, (*bufferState).removeConceals, (*bufferState).clearConceals, clearInTableOrder,
	},
	{
		on(func(_ *Editor, bs *bufferState, ev *exthost.NoWrapSet, chs []buffer.Change) {
			bs.setNoWraps(ev.Extension, ev.Params, chs)
		}),
		(*bufferState).shiftAllNoWraps, (*bufferState).removeNoWraps, (*bufferState).clearNoWraps, clearInTableOrder,
	},
	{
		on(func(e *Editor, bs *bufferState, ev *exthost.FoldSet, chs []buffer.Change) {
			bs.setFolds(e, ev.Extension, ev.Params, chs)
		}),
		(*bufferState).shiftAllFolds, (*bufferState).removeFolds, (*bufferState).clearFolds, clearInTableOrder,
	},
}

// displayKindsEdgeLast は、displayKinds を、clearAtEdge の種類を最後へ移して並べたものである（clearWithheld、clearExtension）。
// displayKindsEdgeFirst は、最初へ移して並べたものである（replaceBuffer）。
var displayKindsEdgeLast, displayKindsEdgeFirst = edgeOrders(displayKinds[:])

// edgeOrders は、kinds を、clearAtEdge の種類を最後へ移した並びと、最初へ移した並びにして返す。ほかの種類の順は変えない。
func edgeOrders(kinds []displayKind) (last, first []displayKind) {
	var edge, rest []displayKind
	for _, k := range kinds {
		if k.order == clearAtEdge {
			edge = append(edge, k)
		} else {
			rest = append(rest, k)
		}
	}
	return slices.Concat(rest, edge), slices.Concat(edge, rest)
}

// on は、通知の型が E のときだけ f を呼ぶ、displayKind.receive の関数を作る。
func on[E exthost.DisplaySet](f func(e *Editor, bs *bufferState, ev E, chs []buffer.Change)) func(*Editor, *bufferState, exthost.DisplaySet, []buffer.Change) bool {
	return func(e *Editor, bs *bufferState, ev exthost.DisplaySet, chs []buffer.Change) bool {
		s, ok := ev.(E)
		if ok {
			f(e, bs, s, chs)
		}
		return ok
	}
}

// receiveDisplay は、表示のデータの通知 ev の一覧を持つかを決め、持つなら、その種類の処理へ渡す。持ったかを返す。
//
// どの種類も、バッファが無いか、拡張機能へ送っていないバッファ（withheldBuffer）の一覧は捨て、残りを、バージョン番号に応じて
// 持つか捨てる（displayEdits）。種類ごとの処理には、バッファと、一覧をずらすための変更を渡す。
func (e *Editor) receiveDisplay(ev exthost.DisplaySet) bool {
	t := ev.Target()
	bs := e.findBuffer(t.Buffer)
	if bs == nil || e.withheldBuffer(t.Buffer) {
		return false
	}
	chs, ok := bs.displayEdits(t.Version, t.Empty)
	if !ok {
		return false
	}
	for i := range displayKinds {
		if displayKinds[i].receive(e, bs, ev, chs) {
			return true
		}
	}
	e.log.Error("表示のデータの種類の表に無い通知を捨てる", "type", fmt.Sprintf("%T", ev))
	return false
}
