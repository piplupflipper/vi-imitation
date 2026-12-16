package editor

import (
	"errors"
	"fmt"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
	"github.com/piplupflipper/vi-imitation/internal/rpc"
)

// この節は、マクロとドットリピートの再生の中で、ファインダーの項目を <CR> で選んだときの待ちを持つ（FR-19、FR-106。#676）。
//
// 再生は画面を描かずにキーを続けて解釈するので、待たないと、<CR> の後のキーが次のどちらかを追い越す。
//
//   - 今の入力に答えた一覧（view/update）。届く前の <CR> は、届いてから選ぶ（finderKey の pendingSelect）。その間に続くキーは
//     ファインダーの入力の行に入り、入力が変わって一覧が答えなくなるので、選ばれずにファインダーが開いたまま残った
//   - 選んだ項目への拡張機能の処理（editor/open など）。view/select は知らせなので、終わったことを本体は知らない。
//     続くキー（j）は、移る前の位置で働いた
//
// そこで、再生中の <CR> は再生を止め（command.ErrQueryPending）、Sync の popupKeys のキー（keysync.go）と同じ replayWait で待つ。
// 一覧が答えていれば、すぐに view/select の代わりに view/selectSync を送る。答えていなければ、答えた一覧が届いた時点
// （finderUpdate）で送る。拡張機能が候補を足し終えた（view/update の Loading が偽の）一覧なら、空でも空の項目で送り、
// 閉じるかどうかは記録のときと同じく拡張機能に任せる。
// 応答が届いたら、keyReplayAnswered が再生の残りをその時点のカーソルのあるバッファ（ふつうは、拡張機能が選んだ項目の処理の中で
// ファインダーを閉じた後の元のタブ）で続ける。
// 待つ前の入れ子の深さは、再生の残り（command.ReplaySegment.Depth）が持つので、続きもその深さで再生する。

// startSelectReplay は、再生中にファインダー f で <CR> を打ったときに、選んだ項目への拡張機能の処理を待つ replayWait を置き、
// command.ErrQueryPending を返す。view/selectSync はまだ送らない（sendSelectReplay が送る）。
// 送るまでの期限は再生の期限（Config.ReplayTimeout）で、超えたら再生を止めて知らせる。
//
// req: FR-19, FR-106
func (e *Editor) startSelectReplay(f *floatState) error {
	c := e.view
	if old := c.replay; old != nil {
		old.drop()
	}
	e.tagSeq++
	w := &replayWait{
		tag: queryTag(e.tagSeq), bs: e.cur, client: c, ref: editcmd.Ref{Extension: f.ext, ID: ext.MethodViewSelectSync},
		key: true, float: f, selecting: true,
	}
	c.replay = w
	timeout := e.replayTimeout()
	w.stopTimer = e.afterFunc(timeout, func() {
		e.later(func() {
			if c.replay != w || w.q != nil {
				return
			}
			// 待つ間に打ったキーは、止めた後に開いたままのファインダーの入力の行へ入らないように捨てる（<C-c> で止めたときに、
			// <C-c> より前の先打ちを捨てるのと同じ）。
			e.keys.drop(c)
			e.finishSelectWait(c, w, fmt.Errorf("再生の途中で拡張機能 %s のファインダーの一覧を %s 待ったので、再生を止めました", f.ext, timeout))
		})
	})
	return command.ErrQueryPending
}

// selectWaitOf は、読み込んでいる client が、ファインダー f の <CR> の待ちで、まだ view/selectSync を送っていなければ、その待ちを返す。
func (e *Editor) selectWaitOf(f *floatState) *replayWait {
	if c := e.view; c != nil {
		if w := c.replay; w != nil && w.selecting && w.float == f && w.params == nil {
			return w
		}
	}
	return nil
}

// sendSelectReplay は、待ち w の view/selectSync（params p）を送り、ファインダー f を閉じる（selectFloat の再生中の形）。
// 送れなければ再生を止める。<CR> の処理の中（State がまだ止まっていない）なら、誤りを f.keyErr で State へ返す。
//
// req: FR-19, FR-106
func (e *Editor) sendSelectReplay(w *replayWait, f *floatState, p ext.ViewSelectParams) {
	c := e.view
	// 項目を選んだことに数える（notifyView と同じ）。続く editor/open のフォーカスの扱いに使う。
	e.noteViewClient(f, viewActSelect)
	q, err := e.host.Send(f.ext, ext.MethodViewSelectSync, p, exthost.SendOptions{Tag: w.tag, Timeout: max(e.cfg.ReplayTimeout, 0)})
	if w.stopTimer != nil {
		w.stopTimer()
		w.stopTimer = nil
	}
	w.params = &p
	if err == nil {
		w.q = q
	}
	e.closeSelected(f)
	// 続きは、応答が届いた時点のカーソルのあるバッファで再生する（keyReplayAnswered）。ファインダーは、ふつう拡張機能が選んだ項目の
	// 処理の中で閉じる（view/close）ので、replayAnswered がバッファが残っているかを見る先は、閉じても残るポップアップの下のバッファにする。
	w.bs = f.base
	if err == nil {
		return
	}
	if !w.held {
		c.replay = nil
		f.keyErr = errExtension(w.ref, err)
		return
	}
	e.finishSelectWait(c, w, errExtension(w.ref, err))
}

// finishSelectWait は、view/selectSync を送る前の待ち w を、誤り err で終える（期限、<C-c>、ファインダーが閉じた、送れなかった）。
// 再生はその位置で止まり、keyReplayAnswered が err を知らせる（<C-c> なら中断として）。w が c の待ちでなくなっていれば何もしない。
func (e *Editor) finishSelectWait(c *clientView, w *replayWait, err error) {
	if c.replay != w || w.q != nil {
		return
	}
	w.drop()
	if f := w.float; f != nil {
		// 止めた後に一覧が届いても選ばない。
		f.pendingSelect = false
	}
	e.replayAnswered(c, &exthost.QueryResult{Tag: w.tag, Err: err})
}

// selectClosed は、ファインダー f が閉じたときに呼び、f の <CR> が答えた一覧を待っていた（view/selectSync を送る前の）なら、
// 再生を止めて知らせる（拡張機能が view/close で閉じた、拡張機能が終わった、など）。
func (e *Editor) selectClosed(f *floatState) {
	w := e.selectWaitOf(f)
	if w == nil {
		return
	}
	// 閉じたので、続き（ここでは止めること）はカーソルのあるバッファで行う。
	w.bs = e.cur
	e.finishSelectWait(e.view, w, fmt.Errorf("拡張機能 %s のファインダーが、選ぶ前に閉じたので、再生を止めました", f.ext))
}

// runSelectedExec は、待ち w の間に届いた editor/execute（キーとコマンドのファインダーで選んだもの。w.exec）を、待ちの外で実行する
// （keyReplayAnswered が、再生の残りを続ける前に呼ぶ）。待ちの中で実行すると、キーマップの展開の残り（:delete<CR> の delete<CR>）が
// 待ちに預けられて再生の残りの後に回り、2 つ目からのキー（gJ の J）は捨てられた（PR #694 のレビューの必須 1）。
// 実行が新しい待ちを始めたら（外部のコマンドなど）、再生の残りをその待ちに預けて true を返す。預けられない待ちなら再生を止めて true を返す。
// 待ちを始めなければ false を返し、呼び出し側が残りを続ける。
//
// req: FR-19, FR-107
func (e *Editor) runSelectedExec(c *clientView, w *replayWait) bool {
	e.editorExecute(*w.exec)
	if e.suspension() == nil {
		return false
	}
	switch {
	case e.shell != nil && e.shell.client == c && !e.shell.reclaimed:
		e.shell.replay = append(e.shell.replay, w.rest...)
	case c.replay != nil && c.replay.held:
		c.replay.rest = append(c.replay.rest, w.rest...)
	default:
		next := e.cur
		_ = e.handleResult(next, next.state.AbortReplay(w.rest, errors.New("ファインダーで選んだものの実行が入力を待っているので、再生を止めました")))
		return true
	}
	e.resumeInput(w.heldInput)
	return true
}

// selectAnswerErr は、view/selectSync の待ち w への結果の誤り rerr を、利用者に知らせる誤りにする（keyReplayAnswered）。
// 送る前に止めた（finishSelectWait）誤りは、そのまま知らせる。拡張機能が view/selectSync を知らなければ（API 0.43.0 までの
// ext/server で作った拡張機能）、view/select を送り直して nil を返す（待たずに続ける。0.43.0 までの本体と同じ振る舞い）。
func (e *Editor) selectAnswerErr(w *replayWait, rerr error) error {
	var re *rpc.Error
	switch {
	case w.params == nil:
		return rerr
	case errors.As(rerr, &re) && re.Code == rpc.CodeMethodNotFound:
		e.sendViewNotify(w.float, ext.MethodViewSelect, *w.params)
		return nil
	}
	return errExtension(w.ref, rerr)
}

// selectWaitFor は、読み込んでいる client の待ちが、拡張機能 extID への view/selectSync の応答の待ちかを返す。
// その拡張機能が、選んだ項目への処理として送る editor/execute は、待っている間でも受け付ける（editorExecuteRequest）。
func (e *Editor) selectWaitFor(extID string) bool {
	c := e.view
	return c != nil && c.replay != nil && c.replay.selecting && c.replay.params != nil && c.replay.ref.Extension == extID
}
