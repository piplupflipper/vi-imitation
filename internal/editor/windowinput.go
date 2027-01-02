package editor

import (
	"errors"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
)

// 番号札の待ち（windowopens.go）のうち、窓を開くコマンドのほかのもの（#791）。
//
//   - 入力の行を開くと宣言したコマンド（ext.OpensInput。acp.ask。FR-529）。番号札の合う問い（input/ask）が届いたら待ちを終え、
//     残したキーを、問いの答えにする。答えるときの扱いは、ほかの問いと同じである（inputask.go）
//   - 一覧を開く本体の操作（windowOperations。FR-530）。候補が 1 つなら、提供者は窓を開かずに、移動先を応答の open で返す
//
// 待つ間のキーの扱いと、待ちの終わり方は、窓を開くコマンドと同じである。

// windowOperations は、提供者が一覧の窓を開く、本体の操作の集合である。定義などへの移動は、窓を開かないので入れない（#1068）。
var windowOperations = map[ext.Operation]bool{
	ext.OpReferences: true, ext.OpDocumentSymbols: true, ext.OpWorkspaceSymbols: true,
}

// windowOperation は、一覧を開く本体の操作を、提供者 ref に params p で頼み、窓が出るのを待ち始める。
// 再生中は、ほかの操作と同じ再生の待ちを使うので、呼び出し側が呼ばない。
//
// req: FR-530
func (x *extQuery) windowOperation(ref editcmd.Ref, p ext.ProviderInvokeParams) error {
	w := &windowWait{token: x.e.newWindowToken(), moves: true}
	p.Sync, p.WindowToken, p.Withheld = true, w.token, x.e.host.Withheld(x.bs.id)
	return x.awaitWindow(ref, w, "窓", ext.MethodProviderInvoke, p)
}

// windowMoved は、提供者が、窓を開かずに、移動先を応答 res の open で返した待ち w を終え、w の client で移る。
//
// 残したキーは、一覧の絞り込みに向けて打ったものなので、移った先に渡さずに捨てて知らせる。このとき、続けて打つキーも短い間だけ捨てる。
// 何も打っていなければ、続くキーは移った先で働く。
// 移れなければ、窓を出せなかったときと同じく、開けない理由を知らせてキーを捨てる（dropForWindow）。
//
// 期限を過ぎていても移る（後から届いた窓を出すのと同じ）。利用者がやめたか、client が終わっていれば移らない。
//
// req: FR-530, FR-419
func (e *Editor) windowMoved(w *windowWait, res *ext.CommandExecuteResult) {
	c := w.c
	if w.refuse || c.detached {
		return
	}
	move := func(e session) error {
		err := exthost.ValidateCommandResult(res)
		if err == nil {
			_, _, err = e.editorOpen(*res.Open)
		}
		return err
	}
	if c.windowWait != w {
		e.withView(c, func(e session) { // 利用者は操作を続けている。拡張機能の editor/open と同じ扱いにする
			if err := move(e); err != nil {
				e.showError(w.fallback(e, err))
			}
		})
		return
	}
	e.clearWindowWait(w)
	e.useClient(c)
	e.keyActions++ // 利用者のキーで頼んだ移動である（doPendingOpens と同じ）
	err := move(e.here())
	e.keyActions--
	if err != nil {
		e.dropForWindow(w, w.ext, w.fallback(e.here(), err), true)
		return
	}
	if e.asksClient(c) || !e.dropTyped(w) && !w.any() {
		return
	}
	e.remap.reset()
	notice := "窓を出さずに、ただ 1 つの候補へ移りました" + windowDiscards
	e.discardKeys(c, &withdrawnQuestion{wait: w, window: w.ext, input: true, notice: notice, done: "窓を出さずに移ったので、続けて打ったキーを捨てました"})
	e.message = warnMessage(notice)
}

// askedQuestion は、拡張機能 extID が出そうとしている問い q の番号札の待ちを返す。無ければ nil である。
//
// req: FR-529
func (e *Editor) askedQuestion(extID string, q *extQuestion) *windowWait {
	if q.input == nil {
		return nil // choice/ask は番号札を持たない
	}
	if w := e.windowWaiting.tokens[q.input.Params.WindowToken]; w != nil && w.ext == extID {
		return w
	}
	return nil
}

// refuseQuestion は、待ち w の問い q が届いたとき、w が利用者のやめたものか、頼んだ client が終わっていれば、出さずに取り消しを応答して
// true を返す。
//
// req: FR-529
func (e *Editor) refuseQuestion(w *windowWait, q *extQuestion) bool {
	if w == nil || !w.refuse && w.c.attached() {
		return false
	}
	q.cancel()
	return true
}

// questionOpened は、待ち w の問い q を問いの列に足した後に呼び、待ちを終える。残したキーは、列から順に q の答えになる。
// 別の client が問いに答えている途中なら、q もその client に出るので、残したキーは捨てて知らせる。
//
// req: FR-529
func (e *Editor) questionOpened(w *windowWait, q *extQuestion) {
	c := w.c
	if c.windowWait != w {
		return
	}
	e.clearWindowWait(w)
	if !e.asksClient(c) || e.asking() {
		err := errors.New("別の画面で問いに答えているので、入力の行はそこに出ます")
		if e.asksClient(c) {
			err = errors.New("本体の問いに答えているので、入力の行はその後に出ます")
		}
		e.withView(c, func(e session) { e.dropForWindow(w, "", err, true) })
		return
	}
	e.keys.dropMouse(w)
	if !w.any() {
		return
	}
	// 割り当ての右辺の続き（:acp.ask<CR>質問 の「質問」）も、列のキーより先に、問いの答えにする。
	e.useClient(c)
	rest := w.mapped
	for len(rest) > 0 && len(e.extAsk.choices) > 0 && e.extAsk.choices[0] == q {
		e.choiceKey(rest[0].key)
		rest = rest[1:]
	}
	if len(rest) > 0 {
		e.resumeInput(heldInput{mapped: rest})
	}
}
