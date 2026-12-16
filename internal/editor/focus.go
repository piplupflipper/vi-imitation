package editor

import "sync/atomic"

// 端末のフォーカスの通知（基本設計 1.2 の「端末のフォーカス」。FR-415〜FR-417）。
//
// client は端末にフォーカスの通知（DECSET 1004）を求め、端末（tmux の focus-events など）が送る CSI I と CSI O を、
// キーにせずに TermEvent.Focus で届ける。forwardInput は、それをキーの列に積まず、届いた端末のフォーカスの状態（termFocus）だけを変えて、
// イベントループに描き直させる（focusCh）。キーの列を通らないので、インサートモードで文字にならず、マクロの記録とドットリピートに残らず、
// キーの待ち（g の後、回数、オペレーターの途中）と曖昧なキーの列の時間切れの待ちを取り消さない（Vim 9.1 と Neovim 0.12.5 と同じ）。
//
// 状態は端末ごとに 1 つで、編集の client の端末は clientView.focus に、部品の client の端末は component.focus に置く。
// 描くときは、その画面を出す端末の状態だけを見る（部品の client の画面は、元の編集の client の状態を引き継がない）。
// 通知を 1 回も受けていない端末（端末か端末多重化ソフトが通知を送らない）は、フォーカスがあるものとして今までどおりに描く（FR-416）。
// ただし、pane/open でフォーカスを移さずに開いたペインの部品の client は、tmux が通知を送る設定なら、初めの状態を「失った」にする
// （floatState.startUnfocused。FR-417。tmux は、フォーカスの無いペインのプログラムが通知を求めても、失った通知を送らない）。
// 「最後にキーを打った client」で決める表示（scrollbar.currentOnly など）は、この状態を使わない（#669 では変えない）。

// termFocus は、1 つの端末のフォーカスの状態である。入力を読む goroutine（forwardInput）が書き、イベントループが読む。ゼロ値は「通知を受けていない」である。
type termFocus struct {
	v atomic.Int32
}

// termFocus の値。
const (
	focusUnknown int32 = iota // 通知を 1 回も受けていない
	focusIn                   // 最後の通知がフォーカスを得た（CSI I）
	focusOut                  // 最後の通知がフォーカスを失った（CSI O）
)

// set は、フォーカスの通知 focused を覚え、状態が変わったかを返す。
func (f *termFocus) set(focused bool) bool {
	v := focusOut
	if focused {
		v = focusIn
	}
	return f.v.Swap(v) != v
}

// lost は、最後に受けた通知がフォーカスを失ったものかを返す。通知を受けていなければ false である（FR-416）。
func (f *termFocus) lost() bool { return f.v.Load() == focusOut }

// noteFocus は、端末 term（comp が nil なら編集の client c の端末、そうでなければ部品の client comp の端末）のフォーカスの通知 focused を覚え、
// 変わったらイベントループに描き直させる。入力を読む goroutine（forwardInput）から呼ぶ。
//
// req: FR-415, FR-417
func (e *Editor) noteFocus(c *clientView, comp *component, focused bool) {
	f := &c.focus
	if comp != nil {
		f = &comp.focus
	}
	if f.set(focused) {
		signal(e.focusCh)
	}
}
