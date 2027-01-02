package editor

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
)

// 窓を開くと宣言したコマンド（宣言ファイルの opens に window を書いたもの。FR-518、FR-519。基本設計 5.4 の「窓を開くコマンド」）の待ち。
// 待つ間のキーの扱いと、待ちの終わり方は、:help と同じである（windowwait.go）。
//
// # 番号札
//
// 本体は、コマンドを頼むたびに番号札を作り、command/execute に入れて渡す。拡張機能は、そのコマンドの窓を開く popup/open か pane/open に、
// 受け取った番号札を付けて返す。届いた窓は、次のとおりに扱う。
//
//   - 待っているコマンドの番号札なら、頼んだ client に出し、残したキーを渡して待ちを終える。フォーカスを移して分割するペインでは、
//     部品の client が繋いだ時に渡す（windowpane.go。FR-531）
//   - 期限を過ぎたコマンドの番号札なら、頼んだ client に出すだけにする
//   - 利用者がやめたコマンドか、終わった client のコマンドの番号札なら、断る（refuseWindow）
//   - 番号札が無いか、知らない番号札なら、待ちと関係の無い窓として、待ちが無いときと同じに出す（extView の client）。残したキーは渡さない
//
// 成功の応答が届いた時点で、番号札の合う窓が出ていなければ、窓を開かずに終わったとみなす（opensAnswered）。
//
// 届いた順と応答の順からは、どのコマンドの窓かを推測しない。拡張機能はコマンドを並行に処理してよく、頼まれた順と違う順で窓を開き、
// 応答するので、順からは決まらない場合が残るためである。

// windowCommands は、宣言ファイルの opens で、窓か入力の行を開くと宣言したコマンドから、開くものの種類への表を作る。
func windowCommands(specs []exthost.Spec) map[editcmd.Ref]ext.OpensKind {
	out := map[editcmd.Ref]ext.OpensKind{}
	for _, s := range specs {
		for _, c := range s.Manifest.Contributes.Commands {
			if c.Opens != "" && c.Opens.Known() {
				out[editcmd.Ref{Extension: s.Manifest.ID, ID: c.ID}] = c.Opens
			}
		}
	}
	return out
}

// windowAction は、窓か入力の行を開くと宣言したコマンド ref を頼み、出るのを待ち始める。宣言していなければ、done を偽にして返す。
// 再生中は、ほかのコマンドと同じ再生の待ち（replaywait.go）を使うので、呼び出し側が呼ばない。
//
// 入力の行を開くコマンドには、sync を付けない。問いの答えはマクロに記録されないので、拡張機能は、sync が付いていれば断るためである。
//
// req: FR-518, FR-529
func (x *extQuery) windowAction(ref editcmd.Ref, b *buffer.Buffer, q command.ActionQuery) (done bool, err error) {
	opens, ok := x.e.windowCommands[ref]
	if !ok {
		return false, nil
	}
	what := "窓"
	if opens == ext.OpensInput {
		what = "入力の行"
	}
	w := &windowWait{token: x.e.newWindowToken()}
	return true, x.awaitWindow(ref, w, what, ext.MethodCommandExecute, ext.CommandExecuteParams{
		Buffer: x.bs.id, Version: ext.Version(b.Version()), ID: ref.ID, Cursor: toExtPos(q.Cursor), Count: count(q.Count, q.CountGiven),
		Args: commandArgs(q), Sync: opens == ext.OpensWindow, WindowToken: w.token, Withheld: x.e.host.Withheld(x.bs.id),
	})
}

// awaitWindow は、番号札を入れた待ち w で、操作 ref を method と params で頼み、what（窓か入力の行）が出るのを待ち始める。
// 頼めなければ、理由を知らせてから、知らせない失敗（command.ErrFailed）を返す。
func (x *extQuery) awaitWindow(ref editcmd.Ref, w *windowWait, what, method string, params any) error {
	e, bs := x.e, x.bs
	e.syncChanges(bs.bufferState, bs.state.PendingChanges())
	w.ext, w.notice = ref.Extension, fmt.Sprintf("%s の%sを待っています（<Esc> でやめる）", ref.ID, what)
	w.fallback = func(_ session, err error) error {
		switch {
		case errors.Is(err, exthost.ErrTimeout):
			return fmt.Errorf("拡張機能 %s の %s の%sが、%s 待っても出ませんでした", ref.Extension, ref.ID, what, e.windowTimeout())
		case e.host.Withheld(bs.id):
			// 拡張機能の返す理由より、バッファを送っていないことを知らせる（invokeResult と同じ）。
			return e.errWithheld(bs.id, ref)
		case errors.Is(err, command.ErrFailed):
			return err
		}
		return errExtension(ref, err)
	}
	if err := e.startWindowWait(w, method, params); err != nil {
		// 拡張機能が動いていない。理由はここで知らせるので、呼び出し側には、知らせない失敗として返す。
		e.dropForWindow(w, ref.Extension, w.fallback(e.here(), err), true)
		return command.ErrFailed
	}
	return nil
}

// newWindowToken は、新しい番号札を作る。本体が動いている間は、同じ値を 2 度作らない。
func (e *Editor) newWindowToken() string {
	e.windowWaiting.tokenSeq++
	return fmt.Sprintf("window-%d", e.windowWaiting.tokenSeq)
}

// keepWindowToken は、待ち w を番号札で引けるようにする。待つのをやめた後と、応答が届いた後の窓も見分けられるように、応答が届いて、
// 頼んでから windowWaitForget が過ぎるまで残す。過ぎた後に届いた窓は、知らない番号札の窓になる。
func (e *Editor) keepWindowToken(w *windowWait) {
	maps.DeleteFunc(e.windowWaiting.tokens, func(_ string, o *windowWait) bool {
		return o.answered && o.c.windowWait != o && time.Since(o.at) > windowWaitForget
	})
	e.windowWaiting.tokens[w.token] = w
}

// opensAnswered は、番号札のある、待っている途中の待ち w への応答 res（err があれば失敗）を受ける。
// 番号札の合う窓か問いが出ていれば、待ちは終わっているので（settleWindow、questionOpened）、開きかけのペイン（windowpane.go）のほかで
// ここに来たなら、開かずに終わっている。開きかけのペインなら、応答に依らず、部品の client が繋ぐまで待ち続ける。
//
//   - 一覧を開く操作の提供者が、移動先を返したなら、移る（windowMoved）
//   - 番号札の無い窓が出ているなら、それが頼んだ窓かを決められないので、残したキーだけを捨てる。続けて打つキーは、出ている窓が受ける
//   - 頼む前から出ていた自分の窓を閉じたなら、残したキーを、閉じた後の画面に渡す
//   - ほかは、残したキーと、続けて打つキーを捨てる
//
// req: FR-519
func (e *Editor) opensAnswered(w *windowWait, res *ext.CommandExecuteResult, err error) {
	if w.float != nil {
		return
	}
	switch {
	case err != nil:
	case !res.OK:
		err = command.ErrFailed
	case w.moves && res.Transaction == nil && res.Open != nil:
		e.windowMoved(w, res)
		return
	case res.Transaction != nil || res.Open != nil:
		err = errors.New("窓か入力の行を開くコマンドの応答の transaction と open は使えません")
	case e.openedSince(w) != nil:
		held := w.heldInput
		e.clearWindowWait(w)
		if !e.asksClient(w.c) && (e.dropTyped(w) || held.any()) {
			e.withView(w.c, func(e session) {
				e.message = warnMessage("出ている窓が頼んだものか分からないので、窓が出る前に打ったキーを捨てました")
			})
		}
		e.passKeys(w)
		return
	case w.closed:
		e.endWindowWait(w)
		return
	default:
		err = command.ErrFailed
	}
	e.failWindowWait(w, err)
}

// openedSince は、待ち w を頼んだ後に、その拡張機能が開いて w の client に出ている、キーを受ける窓を返す。無ければ nil である。
func (e *Editor) openedSince(w *windowWait) *floatState {
	v := e.viewOf(w.c)
	since := func(f *floatState) bool { return f != nil && f.ext == w.ext && f.takesKeys() && f.id > w.since }
	if since(v.float) {
		return v.float
	}
	if i := slices.IndexFunc(v.panes, since); i >= 0 {
		return v.panes[i]
	}
	return nil
}

// windowClosing は、拡張機能が client c の自分の窓 f を閉じることを、c の待ちに伝える。閉じる前に呼ぶ（closedByUser）。
// 頼んだ後に開いた窓なら、伝えない。利用者は開くつもりで打っているので、残したキーを閉じた後の画面に渡すと、元のバッファを編集する。
//
// req: FR-519
func (e *Editor) windowClosing(f *floatState, c *clientView) {
	if w := c.windowWait; w != nil && w.ext == f.ext && f.id <= w.since {
		w.closed = true
	}
}
