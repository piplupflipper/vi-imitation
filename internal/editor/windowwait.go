package editor

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
)

// 拡張機能が開く窓を待つ処理（#791）。使うのは、ヘルプの語の一覧を開く :help（helpwait.go。FR-461）である。
//
// 窓を開くコマンドの直後には、窓に向けたキーを続けて打つ。窓は別のプロセスの拡張機能が開くので、出るまでに届いたキーを元のバッファに
// 渡すと、dd が元のファイルの行を消す。このため、頼んでから窓が出るまで、その client のキーを列に残す（keyAllowed）。
// 窓が出たら、残したキーは窓が受ける。
//
//   - 終わり方は、窓が出たか、出せないと決まったかの 2 つである。拡張機能の応答だけでは、出たとみなさない。
//     拡張機能の誤り、異常終了、期限（windowWaitTimeout）で出せないと決まれば、頼んだ側が代わりの窓を出し（windowWait.fallback）、
//     残したキーはその窓が受ける。代わりも無ければ、残したキーと、続けて打つキーを捨てる（discardKeys）
//   - 端末多重化ソフトのポップアップの中で打ったコマンドでは、打った client と、出た窓の client が違う。残したキーの宛先を、
//     出た窓へ引き継ぐ（passKeys）。部品の client の経路だけを使うので、どの端末多重化ソフトでも同じである
//   - <C-c> と <Esc> は、列の中から見つけて、待ちをやめる
//   - 期限を過ぎたか、やめた後に届いた窓は、開いてすぐ閉じたことにして、画面に出さない（refuseLateWindow）
//   - 待つ間に、その client に拡張機能の問いが出たら、それまでに打ったキーは窓に向けたものなので、問いの答えにせずに捨てる
//     （dropKeysForQuestion）。問いが出ている間のキーは問いが受け、答えた後のキーはまた残す
//   - 待つ間に別の client が同じ拡張機能を呼んでも、窓は待っている client に出す（popupClient）
//
// イベントループの中で結果を待たない。窓を開くには、拡張機能が editor/list や popup/open を頼むので、待ちの間もそれを処理するためである。
// 拡張機能には再生中（sync）として頼み、窓を開いてから応答させる。
//
// マクロの再生の中のコマンドは、この待ちでなく再生の待ち（replaywait.go）を通る。

const (
	// windowWaitTimeout は、窓が出るのを待つ上限である（仮）。拡張機能の起動を含む。設定の起動の期限のほうが長ければ、そちらにする。
	windowWaitTimeout = 2 * time.Second
	// windowWaitForget は、待つのをやめた窓の応答を待つ上限である。応答が届くまで、遅れて届いた窓を見分けるために覚えておく。
	windowWaitForget = time.Minute
	// windowWaitNotice は、窓が出ないときに、待っていることを知らせるまでの間である。打ったキーが効かないように見えるためである。
	windowWaitNotice = 300 * time.Millisecond
)

// windowWait は、拡張機能が開く窓の待ちである（clientView.windowWait）。ext から fallback までは、頼む側が startWindowWait の前に入れる。
type windowWait struct {
	heldInput
	c *clientView
	// ext は、窓を頼んだ拡張機能である。
	ext string
	// notice は、待っていることの知らせである。
	notice string
	// matches は、popup/open の params p が、この待ちの頼んだ窓かを返す。
	matches func(p *ext.PopupOpenParams) bool
	// opened は、ext が開いた窓 f が、この待ちを終えるものかを返す。終えるものなら、窓への引き継ぎもする。
	opened func(f *floatState) bool
	// fallback は、窓を出せない理由 err を知らせ、代わりの窓を出す。出すものが無ければ誤りを返す。
	fallback func(err error) error
	// from は、コマンドを打ったポップアップかペインの部品である。タブの中で打ったなら nil である（passKeys）。
	from *floatState
	// float は、待つ間に ext が最後に開いた窓である。answered は、応答が届いたことを表す。
	float    *floatState
	answered bool
	// stop は、掛けたタイマーを止める。
	stop func()
}

// windowWaitTag は、窓を頼んだ問い合わせの exthost.SendOptions.Tag である。
type windowWaitTag struct{ w *windowWait }

// startWindowWait は、拡張機能 w.ext に method と params で窓を頼み、読み込んでいる client で窓が出るのを待ち始める。
// 頼めなければ誤りを返す。バッファの変更は、呼び出し側が params を作る前に送っておく（syncChanges）。
func (e *Editor) startWindowWait(w *windowWait, method string, params any) error {
	c := e.view
	// この拡張機能が後から頼む一覧と窓は、この client のものとして扱う（extView。query と同じ）。
	e.extClient[w.ext] = c
	delete(e.extFromPane, w.ext)
	e.notePane(w.ext, e.paneActive)
	w.c, w.from = c, e.float
	if _, err := e.host.Send(w.ext, method, params, exthost.SendOptions{Tag: windowWaitTag{w}, Timeout: windowWaitForget}); err != nil {
		return err
	}
	c.windowWait = w
	stop := e.stop
	after := func(d time.Duration, f func()) func() bool {
		return e.afterFunc(d, func() {
			select {
			case e.inspect <- f:
			case <-stop:
			}
		})
	}
	stopNotice := after(windowWaitNotice, func() { e.noteWindowWait(w, true) })
	stopLimit := after(max(windowWaitTimeout, e.startSyncTimeout()), func() { e.failWindowWait(w, exthost.ErrTimeout) })
	w.stop = func() { stopNotice(); stopLimit() }
	return nil
}

// noteWindowWait は、待ち w の間、待っていることをメッセージの行に出す（on が true）か、出していれば消す。
func (e *Editor) noteWindowWait(w *windowWait, on bool) {
	if !w.c.attached() || on && w.c.windowWait != w {
		return
	}
	e.withView(w.c, func() {
		switch {
		case on:
			e.message = infoMessage(w.notice)
		case e.message.Text == w.notice:
			e.message = noMessage
		}
	})
}

// windowAnswered は、窓を頼んだ問い合わせの結果 r を受ける。窓を開いてから応答した拡張機能なら、ここで待ちを終える。
func (e *Editor) windowAnswered(w *windowWait, r *exthost.QueryResult) {
	e.lateWindows = slices.DeleteFunc(e.lateWindows, func(o *windowWait) bool { return o == w })
	if w.c.windowWait != w {
		return
	}
	var res ext.CommandExecuteResult
	err := r.Decode(&res)
	if err == nil && !res.OK {
		err = errors.New("拡張機能が窓を開きませんでした")
	}
	if err != nil {
		e.failWindowWait(w, err)
		return
	}
	w.answered = true
	if w.float != nil {
		e.endWindowWait(w)
	}
}

// windowOpened は、読み込んでいる client に、拡張機能 extID が窓 f を開いたことを、待ちに伝える。
func (e *Editor) windowOpened(extID string, f *floatState) {
	w := e.view.windowWait
	if w == nil || w.ext != extID || !w.opened(f) {
		return
	}
	w.float = f
	if w.answered {
		e.endWindowWait(w)
	}
}

// popupClient は、popup/open の ev の窓を出す client を返す。
//
// ふつうは、その拡張機能へ最後に問い合わせを始めた client である（extView）。ただし、まだ窓の出ていない待ちがその窓を頼んでいれば、
// 待っている client にする。待つ間に別の client が同じ拡張機能を呼ぶと、extView は後から呼んだ client を返し、待っている client に
// 窓が出なくなるためである。
//
// req: FR-461
func (e *Editor) popupClient(ev *exthost.PopupOpenRequest) *clientView {
	for _, c := range e.clients {
		if w := c.windowWait; w != nil && w.ext == ev.Extension && w.float == nil && c.attached() && w.matches(&ev.Params) {
			return c
		}
	}
	return e.extView(ev.Extension)
}

// passKeys は、待ち w を始めた部品の client で受けたキーを、出た窓に受けさせる。
//
// 端末多重化ソフトのポップアップとペインの中で打ったキーは、打った部品を宛先として覚えている（keyInput.comp）。頼んだ窓は新しい窓として
// 開くので、そのままでは、残したキーを閉じたポップアップか、元のペインに渡してしまう。
//
//   - ポップアップは、頼んだ窓に替わって閉じる。その client が終わるまでに受けるキーも、出た窓が受ける（floatState.next）
//   - ペインは開いたままなので、残したキーだけを移す。後から打つキーは、利用者がペインに戻って打ったものである
func (e *Editor) passKeys(w *windowWait) {
	from, to := w.from, e.viewOf(w.c).float
	switch {
	case from == nil || to == nil || from == to:
	case !from.pane:
		from.next = to
	case from.remote != nil:
		e.keys.detach(from.remote)
	}
}

// endWindowWait は、窓が出たので待ち w を終え、残したキーを窓に受けさせる。
func (e *Editor) endWindowWait(w *windowWait) {
	e.clearWindowWait(w)
	if w.c.detached {
		return
	}
	e.keys.dropMouse(w.c)
	e.passKeys(w)
	if len(w.mapped) == 0 && w.paste == "" {
		return
	}
	e.useClient(w.c)
	e.resumeInput(w.heldInput)
	e.afterFloatKey()
}

// failWindowWait は、窓を出せない理由 err で待ち w を終え、代わりの窓を出す。出すものが無ければ、残したキーを捨て、窓に向けて
// 打ち続けたキーも短い間だけ捨てる（discardKeys）。窓が出ていて応答だけが無いなら、窓が出たものとして終える。
func (e *Editor) failWindowWait(w *windowWait, err error) {
	c := w.c
	if c.windowWait != w {
		return
	}
	if w.float != nil && !c.detached && e.viewOf(c).float == w.float {
		e.endWindowWait(w)
		return
	}
	e.clearWindowWait(w)
	if errors.Is(err, exthost.ErrTimeout) && !w.answered {
		e.lateWindows = append(e.lateWindows, w)
	}
	if c.detached {
		return
	}
	e.useClient(c)
	if err = w.fallback(err); err != nil {
		e.dropTyped(c)
		e.remap.reset()
		e.showError(err)
		e.discardKeys(&withdrawnQuestion{
			c: c, input: true, notice: err.Error() + "（続けて打ったキーは、<Esc> か <CR> まで捨てます）",
			done: "窓が出なかったので、続けて打ったキーを捨てました",
		})
		return
	}
	e.keys.dropMouse(c)
	e.passKeys(w)
	e.resumeInput(w.heldInput)
}

// cancelWindowWait は、利用者がやめたので待ち w を終える。窓が出ていれば閉じる。
// マクロの記録中なら、再生でも窓を閉じるように <Esc> を記録する。
func (e *Editor) cancelWindowWait(w *windowWait) {
	c := w.c
	e.clearWindowWait(w)
	if w.float == nil && !w.answered {
		e.lateWindows = append(e.lateWindows, w)
	}
	if c.detached {
		return
	}
	e.useClient(c)
	if w.float != nil && e.float == w.float {
		e.closeFloat(true)
	}
	e.remap.reset()
	if e.float == nil && e.cur.state.Recording() != 0 {
		e.feedKey(editcmd.Esc)
	}
}

// clearWindowWait は、待ち w を外し、残したキーを処理できるようにする。
func (e *Editor) clearWindowWait(w *windowWait) {
	w.c.windowWait = nil
	w.stop()
	e.noteWindowWait(w, false)
	if !e.keys.empty() {
		signal(e.keys.ready)
	}
}

// asksClient は、拡張機能の問いを client c に出しているかを返す。activeChoice と違い、取り下げられた問いを片付けない。
func (e *Editor) asksClient(c *clientView) bool { return len(e.choices) > 0 && e.asker == c }

// dropKeysForQuestion は、拡張機能の問いを client c に出す前に呼ぶ。c が窓を待っていれば、それまでに打ったキーを捨てる。
// 窓に向けて打ったもので、残しておくと、問いの答えになるためである。それまでに <Esc> か <C-c> を打っていれば、待ちもやめる。
//
// req: FR-461
func (e *Editor) dropKeysForQuestion(c *clientView) {
	if c == nil || c.windowWait == nil {
		return
	}
	e.interruptWindowWait()
	e.escapeWindowWait()
	typed := e.dropTyped(c)
	if w := c.windowWait; w != nil {
		typed = typed || len(w.mapped) > 0 || w.paste != ""
		w.heldInput = heldInput{}
	}
	if typed {
		e.withView(c, func() {
			e.message = warnMessage("問いが出たので、窓が出る前に打ったキーを捨てました")
		})
	}
}

// dropTyped は、列に残した client c の入力をすべて捨て、捨てたものがあったかを返す。<C-c> も捨てるので、その印を下ろす。
func (e *Editor) dropTyped(c *clientView) bool {
	had := e.keys.has(c)
	e.keys.drop(c)
	if e.keys.interrupted(c) {
		e.interrupt.Store(false)
		c.intr.Store(false)
	}
	return had
}

// dropMouse は、列から client c のマウスの出来事を捨てる。待つ間に受けた出来事の位置は、窓が出る前の画面のものだからである。
func (q *keyQueue) dropMouse(c *clientView) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.items = slices.DeleteFunc(q.items, func(k keyInput) bool { return k.c == c && k.paste == "" && k.key.IsMouse() })
}

// interruptWindowWait は、窓を待っている client の <C-c> の印が立っていれば、待ちをやめ、<C-c> までに打ったキーを捨てる。
// 問いを出している client の <C-c> は、問いへの答え（取り消し）なので、待ちをやめない。
func (e *Editor) interruptWindowWait() {
	for _, c := range e.clients {
		w := c.windowWait
		if w == nil || e.asksClient(c) || !e.keys.interrupted(c) {
			continue
		}
		e.interrupt.Store(false)
		c.intr.Store(false)
		e.keys.dropThrough(interruptKey, c)
		e.cancelWindowWait(w)
		if !c.detached {
			e.reportError(command.ErrInterrupted)
		}
	}
}

// escapeWindowWait は、窓を待っている client が <Esc> を打っていれば、待ちをやめ、<Esc> までに打ったキーを捨てる。
// 窓が出ていれば <Esc> は窓を閉じるので、待つ間の <Esc> も同じ結果にする。問いを出している client の <Esc> は、問いへの答えである。
func (e *Editor) escapeWindowWait() {
	for _, c := range e.clients {
		if w := c.windowWait; w != nil && !e.asksClient(c) && e.keys.contains(editcmd.Esc, c) {
			e.keys.dropThrough(editcmd.Esc, c)
			e.cancelWindowWait(w)
		}
	}
}

// windowExtensionStopped は、拡張機能 extID が止まったので、その窓を待っていれば代わりのものを出し、遅れて届く窓を忘れる。
func (e *Editor) windowExtensionStopped(extID string) {
	e.lateWindows = slices.DeleteFunc(e.lateWindows, func(w *windowWait) bool { return w.ext == extID })
	for _, c := range slices.Clone(e.clients) {
		if w := c.windowWait; w != nil && w.ext == extID {
			w.float = nil // 止まった拡張機能の窓は閉じてある（closeExtensionFloats）
			e.failWindowWait(w, exthost.ErrUnavailable)
		}
	}
}

// refuseLateWindow は、popup/open の ev が、待つのをやめた窓なら、開かずに true を返す。
// 拡張機能には、開いてすぐ閉じたと知らせる。誤りで答えると、拡張機能が開けなかったことを画面に出すためである。
//
// 同じ窓を続けて頼んだときは、先に頼んだものから届くので、やめたものの数だけ断る。
func (e *Editor) refuseLateWindow(ev *exthost.PopupOpenRequest) bool {
	i := slices.IndexFunc(e.lateWindows, func(w *windowWait) bool { return w.ext == ev.Extension && w.matches(&ev.Params) })
	if i < 0 {
		return false
	}
	e.lateWindows = slices.Delete(e.lateWindows, i, i+1)
	e.floatSeq++
	id := ext.ViewID(e.floatSeq)
	_ = ev.Reply(ext.PopupOpenResult{View: id})
	if err := e.host.Notify(ev.Extension, ext.MethodViewClosed, ext.ViewClosedParams{View: id}); err != nil && !errors.Is(err, context.Canceled) {
		e.log.Warn("部品の知らせを送れない", "extension", ev.Extension, "err", err)
	}
	return true
}
