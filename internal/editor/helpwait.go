package editor

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
)

// ヘルプの語の一覧の窓を待つ処理（#759。FR-461。基本設計 7.2 の「ヘルプの語の一覧」）。
//
// :help を打った直後に目的の語を続けて打つので、窓が出るまでに届いたキーを元のバッファに渡すと、dd が元のファイルの行を消す。
// このため、一覧を頼んでから窓が出るまで、その client のキーを列に残す（keyAllowed）。窓が出たら、残したキーは窓が受ける。
//
//   - 終わり方は、一覧の窓が出たか、出せないと決まったかの 2 つである。拡張機能の応答だけでは、出たとみなさない。
//     拡張機能の誤り、異常終了、期限（helpListTimeout）で出せないと決まれば、目次か語の説明を出し、残したキーはその窓が受ける。
//     出すものが無ければ（E149）、残したキーを捨てる
//   - 端末多重化ソフトのポップアップの中で打った :help では、打った client と、出た窓の client が違う。残したキーの宛先を、
//     出た窓へ引き継ぐ（passKeys）。部品の client の経路だけを使うので、どの端末多重化ソフトでも同じである
//   - <C-c> と <Esc> は、列の中から見つけて、待ちをやめる
//   - 期限を過ぎたか、やめた後に届いた一覧は、開いてすぐ閉じたことにして、画面に出さない（refuseLateHelpList）
//
// ほかの拡張機能のコマンドと違い、イベントループの中で結果を待たない。一覧を開くには、拡張機能が editor/list と popup/open を頼むので、
// 待ちの間もそれを処理するためである。拡張機能には再生中（sync）として頼み、窓を開いてから応答させる。
//
// マクロの再生の中の :help は、ほかのファインダーと同じ再生の待ち（replaywait.go）を通る。

const (
	// helpListTimeout は、一覧の窓が出るのを待つ上限である（仮）。拡張機能の起動を含む。設定の起動の期限のほうが長ければ、そちらにする。
	helpListTimeout = 2 * time.Second
	// helpListForget は、待つのをやめた一覧の応答を待つ上限である。応答が届くまで、遅れて届いた一覧を見分けるために覚えておく。
	helpListForget = time.Minute
	// helpWaitNotice は、窓が出ないときに、待っていることを知らせるまでの間である。打ったキーが効かないように見えるためである。
	helpWaitNotice = 300 * time.Millisecond
)

// helpOpening は、一覧の窓を待っていることの知らせである。
const helpOpening = "ヘルプの語の一覧を開いています（<Esc> でやめる）"

// helpWait は、ヘルプの語の一覧の窓の待ちである（clientView.helpWait）。
type helpWait struct {
	heldInput
	c *clientView
	// ext は、一覧を頼んだ拡張機能、word は、一覧の入力に入れる語である。
	ext, word string
	// back は、ヘルプの中で :help を打ったときの、見ていたところの並びである（floatState.helpBack）。
	back []helpVisit
	// from は、:help を打ったポップアップかペインの部品である。タブの中で打ったなら nil である（passKeys）。
	from *floatState
	// float は、待つ間にその拡張機能が最後に開いたファインダーである。answered は、応答が届いたことを表す。
	float    *floatState
	answered bool
	// stop は、掛けたタイマーを止める。
	stop func()
}

// helpListTag は、ヘルプの語の一覧の問い合わせの exthost.SendOptions.Tag である。
type helpListTag struct{ w *helpWait }

// startHelpWait は、拡張機能 owner に、語 word の一覧を頼み、窓が出るのを待ち始める。頼めなければ誤りを返す。
func (e *Editor) startHelpWait(bs *bufferState, b *buffer.Buffer, owner, word string, cursor buffer.Position) error {
	e.syncChanges(bs, bs.state.PendingChanges())
	c := e.view
	// この拡張機能が後から頼む一覧と窓は、この client のものとして扱う（extView。query と同じ）。
	e.extClient[owner] = c
	delete(e.extFromPane, owner)
	e.notePane(owner, e.paneActive)
	w := &helpWait{c: c, ext: owner, word: word, back: e.helpTrail(), from: e.float}
	p := ext.CommandExecuteParams{
		Buffer: bs.id, Version: ext.Version(b.Version()), ID: finderHelpCommand, Cursor: toExtPos(cursor),
		Args: commandArgs(command.ActionQuery{Text: word}), Sync: true, Withheld: e.host.Withheld(bs.id),
	}
	if _, err := e.host.Send(owner, ext.MethodCommandExecute, p, exthost.SendOptions{Tag: helpListTag{w}, Timeout: helpListForget}); err != nil {
		return err
	}
	c.helpWait = w
	stop := e.stop
	after := func(d time.Duration, f func()) func() bool {
		return e.afterFunc(d, func() {
			select {
			case e.inspect <- f:
			case <-stop:
			}
		})
	}
	stopNotice := after(helpWaitNotice, func() { e.noteHelpWait(w, true) })
	stopLimit := after(max(helpListTimeout, e.startSyncTimeout()), func() { e.failHelpWait(w, exthost.ErrTimeout) })
	w.stop = func() { stopNotice(); stopLimit() }
	return nil
}

// noteHelpWait は、待ち w の間、待っていることをメッセージの行に出す（on が true）か、出していれば消す。
func (e *Editor) noteHelpWait(w *helpWait, on bool) {
	if !w.c.attached() || on && w.c.helpWait != w {
		return
	}
	e.withView(w.c, func() {
		switch {
		case on:
			e.message = infoMessage(helpOpening)
		case e.message.Text == helpOpening:
			e.message = noMessage
		}
	})
}

// helpTrail は、読み込んでいる client がヘルプの窓を出していれば、一覧から選んだ後に戻れるように、見ていたところの並びを返す。
func (e *Editor) helpTrail() []helpVisit {
	f := e.helpFloat()
	if f == nil {
		return nil
	}
	return append(slices.Clone(f.help.back), e.helpVisit(f))
}

// helpListAnswered は、一覧の問い合わせの結果 r を受ける。窓を開いてから応答した拡張機能なら、ここで待ちを終える。
func (e *Editor) helpListAnswered(w *helpWait, r *exthost.QueryResult) {
	e.help.late = slices.DeleteFunc(e.help.late, func(o *helpWait) bool { return o == w })
	if w.c.helpWait != w {
		return
	}
	var res ext.CommandExecuteResult
	err := r.Decode(&res)
	if err == nil && !res.OK {
		err = errors.New("拡張機能が一覧を開きませんでした")
	}
	if err != nil {
		e.failHelpWait(w, err)
		return
	}
	w.answered = true
	if w.float != nil {
		e.endHelpWait(w)
	}
}

// helpListOpened は、読み込んでいる client に、拡張機能 extID がファインダー f を開いたことを、待ちに伝える。
func (e *Editor) helpListOpened(extID string, f *floatState) {
	w := e.view.helpWait
	if w == nil || w.ext != extID || f.kind != floatFinder {
		return
	}
	f.helpBack = w.back
	w.float = f
	if w.answered {
		e.endHelpWait(w)
	}
}

// passKeys は、待ち w を始めた部品の client で受けたキーを、出た窓に受けさせる。
//
// 端末多重化ソフトのポップアップとペインの中で打ったキーは、打った部品を宛先として覚えている（keyInput.comp）。一覧は新しい窓として
// 開くので、そのままでは、残したキーを閉じたポップアップか、元のペインに渡してしまう。
//
//   - ポップアップは、一覧に替わって閉じる。その client が終わるまでに受けるキーも、出た窓が受ける（floatState.next）
//   - ペインは開いたままなので、残したキーだけを移す。後から打つキーは、利用者がペインに戻って打ったものである
func (e *Editor) passKeys(w *helpWait) {
	from, to := w.from, e.viewOf(w.c).float
	switch {
	case from == nil || to == nil || from == to:
	case !from.pane:
		from.next = to
	case from.remote != nil:
		e.keys.detach(from.remote)
	}
}

// endHelpWait は、窓が出たので待ち w を終え、残したキーを窓に受けさせる。
func (e *Editor) endHelpWait(w *helpWait) {
	e.clearHelpWait(w)
	if w.c.detached {
		return
	}
	e.passKeys(w)
	if len(w.mapped) == 0 && w.paste == "" {
		return
	}
	e.useClient(w.c)
	e.resumeInput(w.heldInput)
	e.afterFloatKey()
}

// failHelpWait は、一覧を出せない理由 err で待ち w を終え、代わりに目次か語の説明を出す。出すものが無ければ、残したキーを捨てる。
// 窓が出ていて応答だけが無いなら、窓が出たものとして終える。
func (e *Editor) failHelpWait(w *helpWait, err error) {
	c := w.c
	if c.helpWait != w {
		return
	}
	if w.float != nil && !c.detached && e.viewOf(c).float == w.float {
		e.endHelpWait(w)
		return
	}
	e.clearHelpWait(w)
	if errors.Is(err, exthost.ErrTimeout) && !w.answered {
		e.help.late = append(e.help.late, w)
	}
	if c.detached {
		return
	}
	e.useClient(c)
	e.noteHelpListFailed(w.word, err)
	if err := e.openHelp(w.word); err != nil {
		e.keys.drop(c)
		e.remap.reset()
		e.showError(err)
		return
	}
	e.passKeys(w)
	e.resumeInput(w.heldInput)
}

// cancelHelpWait は、利用者がやめたので待ち w を終える。窓が出ていれば閉じる。
// マクロの記録中なら、再生でも一覧を閉じるように <Esc> を記録する。
func (e *Editor) cancelHelpWait(w *helpWait) {
	c := w.c
	e.clearHelpWait(w)
	if w.float == nil && !w.answered {
		e.help.late = append(e.help.late, w)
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

// clearHelpWait は、待ち w を外し、残したキーを処理できるようにする。
func (e *Editor) clearHelpWait(w *helpWait) {
	w.c.helpWait = nil
	w.stop()
	e.noteHelpWait(w, false)
	if !e.keys.empty() {
		signal(e.keys.ready)
	}
}

// interruptHelpWait は、一覧の窓を待っている client の <C-c> の印が立っていれば、待ちをやめ、<C-c> までに打ったキーを捨てる。
func (e *Editor) interruptHelpWait() {
	for _, c := range e.clients {
		w := c.helpWait
		if w == nil || !e.keys.interrupted(c) {
			continue
		}
		e.interrupt.Store(false)
		c.intr.Store(false)
		e.keys.dropThrough(interruptKey, c)
		e.cancelHelpWait(w)
		if !c.detached {
			e.reportError(command.ErrInterrupted)
		}
	}
}

// escapeHelpWait は、一覧の窓を待っている client が <Esc> を打っていれば、待ちをやめ、<Esc> までに打ったキーを捨てる。
// 窓が出ていれば <Esc> は窓を閉じるので、待つ間の <Esc> も同じ結果にする。
func (e *Editor) escapeHelpWait() {
	for _, c := range e.clients {
		if w := c.helpWait; w != nil && e.keys.contains(editcmd.Esc, c) {
			e.keys.dropThrough(editcmd.Esc, c)
			e.cancelHelpWait(w)
		}
	}
}

// helpExtensionStopped は、拡張機能 extID が止まったので、その一覧を待っていれば代わりのものを出し、遅れて届く一覧を忘れる。
func (e *Editor) helpExtensionStopped(extID string) {
	e.help.late = slices.DeleteFunc(e.help.late, func(w *helpWait) bool { return w.ext == extID })
	for _, c := range slices.Clone(e.clients) {
		if w := c.helpWait; w != nil && w.ext == extID {
			w.float = nil // 止まった拡張機能の窓は閉じてある（closeExtensionFloats）
			e.failHelpWait(w, exthost.ErrUnavailable)
		}
	}
}

// refuseLateHelpList は、popup/open の ev が、待つのをやめた一覧なら、開かずに true を返す。
// 拡張機能には、開いてすぐ閉じたと知らせる。誤りで答えると、拡張機能が開けなかったことを画面に出すためである。
//
// 同じ拡張機能のほかのファインダー（<Space>ff）は、見出しと入力の中身で見分ける。同じ語の一覧を続けて頼んだときは、
// 先に頼んだものから届くので、やめたものの数だけ断る。
func (e *Editor) refuseLateHelpList(ev *exthost.PopupOpenRequest) bool {
	c := ev.Params.Component
	i := slices.IndexFunc(e.help.late, func(w *helpWait) bool {
		return w.ext == ev.Extension && c.Kind == ext.ViewFinder && c.Text == w.word && strings.HasPrefix(c.Title, helpListTitle)
	})
	if i < 0 {
		return false
	}
	e.help.late = slices.Delete(e.help.late, i, i+1)
	e.floatSeq++
	id := ext.ViewID(e.floatSeq)
	_ = ev.Reply(ext.PopupOpenResult{View: id})
	if err := e.host.Notify(ev.Extension, ext.MethodViewClosed, ext.ViewClosedParams{View: id}); err != nil && !errors.Is(err, context.Canceled) {
		e.log.Warn("部品の知らせを送れない", "extension", ev.Extension, "err", err)
	}
	return true
}

// helpListTitle は、標準のファインダーの、ヘルプの語の一覧の見出しの始まりである（cmd/vi-imitation-ext-finder の listItems）。
const helpListTitle = "ヘルプ"
