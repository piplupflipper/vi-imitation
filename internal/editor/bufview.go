package editor

import "github.com/piplupflipper/vi-imitation/internal/command"

// bufView は、1 つの client が 1 つのバッファを見せている表示である。カーソル、選択、モードと、表示を持つ client は、ここに置く。
// 本文、パス、設定の値、診断、折りたたみなど、バッファに付くものは、埋め込んだ bufferState が持つ。
//
// どのバッファも、表示をちょうど 1 つ持つ（bufferState.view）。newBuffer が組で作り、どちらも後から替えない。
// このため、表示どうしの比較と、バッファどうしの比較は、同じ結果になる。画面に出さないバッファ（FR-109）と、ポップアップとペインの部品の
// バッファも表示を持ち、owner が nil である。
//
// 関数の引数とフィールドの型は、次のとおりに決める。
//
//   - カーソル、選択、モード、State、持ち主の client のどれかを読み書きするものは、*bufView にする
//   - 本文、パス、設定の値など、バッファに付くものだけを読み書きするものは、*bufferState にする
//   - どのタブでもないバッファも受けるもの（Editor.bufs、findBuffer、applyExternal、closeBufferState など）は、*bufferState にし、
//     表示が要る所で bufferState.view を使う
type bufView struct {
	*bufferState
	// state は、表示の編集の状態である。名前の無い空のバッファを使い回すときは、作り直す（replaceBuffer）。
	state *command.State
	// owner は、この表示をタブに持つ編集の client である（FR-62。tabs.go）。どのタブでもなければ nil。
	owner *clientView
}

// tabOwner は、表示 v をタブに持つ client を返す（FR-62）。タブでないか、v が nil なら nil を返す。
func (v *bufView) tabOwner() *clientView {
	if v == nil {
		return nil
	}
	return v.owner
}

// inTab は、表示 v がどれかの client のタブかを返す。
func (v *bufView) inTab() bool { return v.tabOwner() != nil }

// tabOwner は、バッファ bs をタブに持つ client を返す。どのタブでもなければ nil を返す。
func (bs *bufferState) tabOwner() *clientView { return bs.view.tabOwner() }

// inTab は、バッファ bs がどれかの client のタブかを返す。
func (bs *bufferState) inTab() bool { return bs.view.inTab() }

// bufferOrNil は、表示 v のバッファを返す。v が nil なら nil を返す。
// nil になりうる表示（裏のタブ、プレビューなど）を、バッファと比べるときに使う。
func (v *bufView) bufferOrNil() *bufferState {
	if v == nil {
		return nil
	}
	return v.bufferState
}

// viewOrNil は、バッファ bs の表示を返す。bs が nil なら nil を返す。
// 探して見つからなかったバッファ（findBuffer など）を、表示を受ける所へそのまま渡すときに使う。
func (bs *bufferState) viewOrNil() *bufView {
	if bs == nil {
		return nil
	}
	return bs.view
}

// buffersOf は、表示の並び vs のバッファを、同じ順に並べた新しいスライスを返す。
func buffersOf(vs []*bufView) []*bufferState {
	out := make([]*bufferState, len(vs))
	for i, v := range vs {
		out[i] = v.bufferState
	}
	return out
}
