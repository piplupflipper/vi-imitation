package editor

import (
	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
)

// テストから、拡張機能 extID の表示のデータの通知を、届いたときと同じ処理（receiveDisplay）へ渡す補助の関数である。持ったかを返す。

func (e *Editor) setDiagnostics(extID string, p ext.DiagnosticSetParams) bool {
	return e.receiveDisplay(&exthost.DiagnosticSet{Extension: extID, Params: p})
}

func (e *Editor) setSigns(extID string, p ext.SignSetParams) bool {
	return e.receiveDisplay(&exthost.SignSet{Extension: extID, Params: p})
}

func (e *Editor) setGutter(extID string, p ext.GutterSetParams) bool {
	return e.receiveDisplay(&exthost.GutterSet{Extension: extID, Params: p})
}

func (e *Editor) setDecorations(extID string, p ext.DecorationSetParams) {
	e.receiveDisplay(&exthost.DecorationSet{Extension: extID, Params: p})
}

func (e *Editor) setVirtualTexts(extID string, p ext.VirtualTextSetParams) bool {
	return e.receiveDisplay(&exthost.VirtualTextSet{Extension: extID, Params: p})
}

func (e *Editor) setConceals(extID string, p ext.ConcealSetParams) bool {
	return e.receiveDisplay(&exthost.ConcealSet{Extension: extID, Params: p})
}

func (e *Editor) setNoWraps(extID string, p ext.NoWrapSetParams) {
	e.receiveDisplay(&exthost.NoWrapSet{Extension: extID, Params: p})
}

func (e *Editor) setFolds(extID string, p ext.FoldSetParams) {
	e.receiveDisplay(&exthost.FoldSet{Extension: extID, Params: p})
}
