package editor

import (
	"github.com/piplupflipper/vi-imitation/internal/command/ex"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
)

// editorConfirm は、本体の確認の問い（Ex の確認と、本体の問い）の状態である（Editor.confirming）。本体の全体で 1 つだけ持つ。
// 問いを出している client は、拡張機能の問い（Editor.extAsk）と共用の Editor.asker が持つ。
// 読み書きするのはイベントループの goroutine だけである。3 つとも、ゼロ値（nil）から始まる。
type editorConfirm struct {
	// ex と buf は、表示中の Ex の確認の問いと、問いを出したバッファである。
	ex  *ex.Confirm
	buf *bufferState
	// prompt は、表示中の本体の問い（外で変わったファイルへの :w の確認、W11〜W13）である。
	prompt *prompt
}

// prompt は、本体が出す問い（:w の上書きの確認、W11〜W13）である。問いの間は、Ex の確認の問い（Editor.confirming の ex）と同じく、
// 拡張機能のイベントを処理せずに取っておき、外での変更も確かめない。
type prompt struct {
	text string
	// answer は、利用者のキーを受け取り、答えとして受け付けたら true を返す。受け付けないキーでは何もしない（問いは続く）。
	answer func(k editcmd.Key) bool
	// answered は、利用者が答えた後に呼ぶ。問いの取り下げ（cancelQuestions）では呼ばない。nil なら何もしない。
	answered func()
}

// asking は、確認の問い（Ex の確認か、本体の問い）を出しているかを返す。
func (e *Editor) asking() bool {
	return e.confirming.ex != nil || e.confirming.prompt != nil
}
