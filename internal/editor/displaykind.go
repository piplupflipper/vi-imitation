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
// このほかに要るのは、通知の型（exthost.DisplaySet）、状態を持つ bufferState のフィールド、描画へ渡す行である。

// displayKind は、表示のデータの 1 つの種類の処理である。
// 表の行はフィールドの名前を書かずに並べ、足し忘れた処理があればコンパイルが失敗するようにする。
type displayKind struct {
	// receive は、ev がこの種類の通知なら処理して true を返す。ほかの種類の通知なら、何もせずに false を返す。
	receive func(e *Editor, ev exthost.DisplaySet) bool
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
		on(func(e *Editor, ev *exthost.DiagnosticSet) { e.setDiagnostics(ev.Extension, ev.Params) }),
		(*bufferState).shiftAllDiagnostics, (*bufferState).removeDiagnostics, (*bufferState).clearDiagnostics, clearInTableOrder,
	},
	{
		on(func(e *Editor, ev *exthost.SignSet) { e.setSigns(ev.Extension, ev.Params) }),
		(*bufferState).shiftAllSigns, (*bufferState).removeSigns, (*bufferState).clearSigns, clearInTableOrder,
	},
	{
		on(func(e *Editor, ev *exthost.GutterSet) { e.setGutter(ev.Extension, ev.Params) }),
		(*bufferState).shiftAllGutters, (*bufferState).removeGutters, (*bufferState).clearGutters, clearInTableOrder,
	},
	{
		on(func(e *Editor, ev *exthost.DecorationSet) { e.setDecorations(ev.Extension, ev.Params) }),
		(*bufferState).shiftAllDecorations, (*bufferState).removeDecorations, (*bufferState).clearDecorations, clearAtEdge,
	},
	{
		on(func(e *Editor, ev *exthost.VirtualTextSet) { e.setVirtualTexts(ev.Extension, ev.Params) }),
		(*bufferState).shiftAllVirtualTexts, (*bufferState).removeVirtualTexts, (*bufferState).clearVirtualTexts, clearInTableOrder,
	},
	{
		on(func(e *Editor, ev *exthost.ConcealSet) { e.setConceals(ev.Extension, ev.Params) }),
		(*bufferState).shiftAllConceals, (*bufferState).removeConceals, (*bufferState).clearConceals, clearInTableOrder,
	},
	{
		on(func(e *Editor, ev *exthost.NoWrapSet) { e.setNoWraps(ev.Extension, ev.Params) }),
		(*bufferState).shiftAllNoWraps, (*bufferState).removeNoWraps, (*bufferState).clearNoWraps, clearInTableOrder,
	},
	{
		on(func(e *Editor, ev *exthost.FoldSet) { e.setFolds(ev.Extension, ev.Params) }),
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
func on[E exthost.DisplaySet](f func(e *Editor, ev E)) func(*Editor, exthost.DisplaySet) bool {
	return func(e *Editor, ev exthost.DisplaySet) bool {
		s, ok := ev.(E)
		if ok {
			f(e, s)
		}
		return ok
	}
}

// receiveDisplay は、表示のデータの通知 ev を、その種類の処理へ渡す。
func (e *Editor) receiveDisplay(ev exthost.DisplaySet) {
	for i := range displayKinds {
		if displayKinds[i].receive(e, ev) {
			return
		}
	}
	e.log.Error("表示のデータの種類の表に無い通知を捨てる", "type", fmt.Sprintf("%T", ev))
}
