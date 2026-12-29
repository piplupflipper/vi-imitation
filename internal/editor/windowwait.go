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
//     残したキーはその窓が受ける。代わりも無ければ、残したキーと、続けて打つキーを捨てる（dropForWindow）
//   - 端末多重化ソフトのポップアップの中で打ったコマンドでは、打った client と、出た窓の client が違う。残したキーの宛先を、
//     出た窓へ引き継ぐ（passKeys）。部品の client の経路だけを使うので、どの端末多重化ソフトでも同じである
//   - <C-c> と <Esc> は、列の中から見つけて、待ちをやめる
//   - 期限を過ぎたか、やめた後に届いた窓は、開いてすぐ閉じたことにして、画面に出さない（refuseWindow）
//   - 待つ間に、その client に拡張機能の問いが出たら、それまでに打ったキーは窓に向けたものなので、問いの答えにせずに捨てる
//     （dropKeysForQuestion）。問いが出ている間のキーは問いが受け、答えた後のキーはまた残す
//   - 待つ間に別の client が同じ拡張機能を呼んでも、窓は待っている client に出す（windowClient）
//
// popup/open は、どのコマンドの結果かを持たない。頼んだ窓かどうかは、部品の中身で見分ける（windowWait.matches）。同じ窓を続けて
// 頼んだときは、先に頼んだものの窓とみなす（windowFor）。中身で見つからなければ、応答が届いた時点で開いている窓で決める（adoptWindow）。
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

// windowDiscards は、窓が出なかった理由の後に添える、続けて打つキーを捨てていることの知らせである。
const windowDiscards = "（続けて打ったキーは、<Esc> か <CR> まで捨てます）"

// windowWait は、拡張機能が開く窓の待ちである。待っている間は clientView.windowWait に置く。
// ext から fallback までは、頼む側が startWindowWait の前に入れる。
type windowWait struct {
	heldInput
	c *clientView
	// ext は、窓を頼んだ拡張機能である。
	ext string
	// notice は、待っていることの知らせである。
	notice string
	// matches は、開く部品 c が、この待ちの頼んだ窓かを返す。
	matches func(c *ext.ViewComponent) bool
	// opened は、開いた窓 f に、この待ちが持つものを引き継ぐ。
	opened func(f *floatState)
	// fallback は、窓を出せない理由 err を知らせ、代わりの窓を出す。出すものが無ければ誤りを返す。
	fallback func(err error) error
	// from は、コマンドを打ったポップアップかペインの部品である。タブの中で打ったなら nil である（passKeys）。
	from *floatState
	// float は、待つ間に開いた、この待ちの窓である。answered は、応答が届いたことを表す。
	float    *floatState
	answered bool
	// other は、待つ間に ext がこの client に最後に開いたファインダーのうち、matches に合わないものである（adoptWindow）。無ければ nil。
	other *floatState
	// served は、この待ちの窓とみなしたものが届いたこと、refuse は、届いても断ること（やめたか、期限を過ぎた）を表す。
	served, refuse bool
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
	e.windowWaits = append(e.windowWaits, w)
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

// forgetWindowWait は、待ち w を、届いた窓を見分けるための列から外す。
func (e *Editor) forgetWindowWait(w *windowWait) {
	e.windowWaits = slices.DeleteFunc(e.windowWaits, func(o *windowWait) bool { return o == w })
}

// windowAnswered は、窓を頼んだ問い合わせの結果 r を受ける。窓を開いてから応答した拡張機能なら、ここで待ちを終える。
func (e *Editor) windowAnswered(w *windowWait, r *exthost.QueryResult) {
	w.answered = true
	if w.c.windowWait != w {
		e.forgetWindowWait(w)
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
	e.settleWindow(w)
}

// windowFor は、拡張機能 extID が開こうとしている部品 c を頼んだ待ちを返す。無ければ nil である。
// 待っている途中のものと、待つのをやめたが応答がまだのもののうち、先に頼んだものから選ぶ。
func (e *Editor) windowFor(extID string, c *ext.ViewComponent) *windowWait {
	for _, w := range e.windowWaits {
		if w.ext == extID && !w.served && w.matches(c) {
			return w
		}
	}
	return nil
}

// windowClient は、拡張機能 extID の窓を出す client を返す。w は、その窓を頼んだ待ち（windowFor）である。
//
// ふつうは、その拡張機能へ最後に問い合わせを始めた client である（extView）。w があれば、頼んだ client にする。待つ間に別の client が
// 同じ拡張機能を呼ぶと、extView は後から呼んだ client を返し、待っている client に窓が出なくなるためである。
//
// req: FR-461
func (e *Editor) windowClient(extID string, w *windowWait) *clientView {
	if w != nil && w.c.attached() {
		return w.c
	}
	return e.extView(extID)
}

// windowOpened は、読み込んでいる client に開いた窓 f が、待ち w の窓であることを覚える。w が nil なら、中身で見分けられる待ちの窓では
// ないので、その client が待っていれば、後で決めるために覚える（adoptWindow）。待ちを終えるのは settleWindow である。
func (e *Editor) windowOpened(w *windowWait, f *floatState) {
	if w == nil {
		if o := e.view.windowWait; o != nil && o.ext == f.ext && f.kind == floatFinder {
			o.other = f
		}
		return
	}
	w.served = true
	w.float = f
	w.opened(f)
}

// adoptWindow は、待ち w の窓が中身で見つかっていないとき、w を頼んだ後に、その拡張機能が同じ client に開いたファインダーが
// まだ開いていれば、w の窓とみなす。成功の応答が届いた時点か、期限を過ぎた時点で呼ぶ。拡張機能は窓を開いてから応答するので、
// 応答が届いたなら、頼んだ窓は開いている。標準のファインダーに代わる拡張機能が、違う見出しの一覧を出しても、キーを渡すためである。
//
// 複数開いていたら、最後のものを選ぶ。先に頼んだコマンド（<Space>ff）の窓は、先に開くので除ける。拡張機能がコマンドを並行に処理して
// 順が替わると、除けない。このときも、残したキーは <Space>ff の窓の入力に入り、元のバッファには入らない。
// 中身で見分けられる一覧（標準のファインダー）では、この選び方を使わないので、取り違えない。
func (e *Editor) adoptWindow(w *windowWait) {
	if w.float != nil || w.other == nil || e.viewOf(w.c).float != w.other {
		return
	}
	w.served = true
	w.float = w.other
	w.opened(w.float)
}

// settleWindow は、待ち w の窓が出て、応答も届いていれば、待ちを終える。w が nil なら何もしない。
// 終えると操作中の client が替わるので、窓を開くリクエストのための withView の外で呼ぶ。
func (e *Editor) settleWindow(w *windowWait) {
	if w == nil || w.c.windowWait != w || !w.answered {
		return
	}
	e.adoptWindow(w)
	if w.float != nil {
		e.endWindowWait(w)
	}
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
	if !w.any() {
		return
	}
	e.useClient(w.c)
	e.resumeInput(w.heldInput)
	e.afterFloatKey()
}

// failWindowWait は、窓を出せない理由 err で待ち w を終え、代わりの窓を出す。出すものが無ければ、残したキーを捨て、窓に向けて
// 打ち続けたキーも短い間だけ捨てる（dropForWindow）。窓が出ていて応答だけが無いなら、窓が出たものとして終える。
func (e *Editor) failWindowWait(w *windowWait, err error) {
	c := w.c
	if c.windowWait != w {
		return
	}
	if errors.Is(err, exthost.ErrTimeout) && !c.detached {
		e.adoptWindow(w)
	}
	if w.float != nil && !c.detached && e.viewOf(c).float == w.float {
		e.endWindowWait(w)
		return
	}
	w.refuse = true
	e.clearWindowWait(w)
	if c.detached {
		return
	}
	e.useClient(c)
	if err = w.fallback(err); err != nil {
		e.dropForWindow(c, w.heldInput, err)
		return
	}
	e.keys.dropMouse(c)
	e.passKeys(w)
	e.resumeInput(w.heldInput)
}

// dropForWindow は、窓も代わりのものも出ないと決まった client c（読み込んでいる client）で、理由 err を知らせ、窓に向けて打ったキー
// （列に残したものと、待ちに止めた held）を捨てる。続けて打つキーも、取り下げた問いの後と同じく短い間だけ捨てる（discardKeys）。
// 打っている途中で待ちが終わると、残りのキーが元のバッファを編集するためである。
//
// c に問いを出している間は、何も捨てない。窓に向けたキーは、問いを出したときに捨ててあり（dropKeysForQuestion）、列にあるのは
// 問いへの答えである。
//
// req: FR-461
func (e *Editor) dropForWindow(c *clientView, held heldInput, err error) {
	e.showError(err)
	if e.asksClient(c) {
		return
	}
	typed := e.dropTyped(c) || held.any()
	e.remap.reset()
	notice := err.Error() + windowDiscards
	e.discardKeys(c, &withdrawnQuestion{input: true, notice: notice, done: "窓が出なかったので、続けて打ったキーを捨てました"})
	if typed {
		e.message = warnMessage(notice)
	}
}

// cancelWindowWait は、利用者がやめたか、client が終わったので待ち w を終える。窓が出ていれば閉じる。
// マクロの記録中なら、再生でも窓を閉じるように <Esc> を記録する。
func (e *Editor) cancelWindowWait(w *windowWait) {
	c := w.c
	w.refuse = true
	e.clearWindowWait(w)
	if c.detached {
		return
	}
	e.useClient(c)
	e.adoptWindow(w)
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
	if w.answered {
		e.forgetWindowWait(w)
	}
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
		typed = typed || w.any()
		w.heldInput = heldInput{}
	}
	if typed {
		e.withView(c, func() {
			e.message = warnMessage("問いが出たので、窓が出る前に打ったキーを捨てました")
		})
	}
}

// dropTyped は、列に残した client c の入力をすべて捨て、捨てたものがあったかを返す。<C-c> も捨てるので、その印を下ろす。
// 下ろさないと、次の拡張機能の問い合わせが、利用者の打っていない <C-c> で中断する。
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
	for _, c := range slices.Clone(e.clients) {
		if w := c.windowWait; w != nil && w.ext == extID {
			w.float = nil // 止まった拡張機能の窓は閉じてある（closeExtensionFloats）
			e.failWindowWait(w, exthost.ErrUnavailable)
		}
	}
	e.windowWaits = slices.DeleteFunc(e.windowWaits, func(w *windowWait) bool { return w.ext == extID })
}

// refuseWindow は、待ち w の窓を拡張機能が開こうとしたとき、w が待つのをやめたものなら、開かずに true を返す。
// 拡張機能には、開いてすぐ閉じたと知らせる。誤りで答えると、拡張機能が開けなかったことを画面に出すためである。
// reply は、部品の番号をリクエストに応答する。
//
// req: FR-461
func (e *Editor) refuseWindow(w *windowWait, reply func(ext.ViewID) error) bool {
	if w == nil || !w.refuse {
		return false
	}
	w.served = true
	e.floatSeq++
	id := ext.ViewID(e.floatSeq)
	_ = reply(id)
	if err := e.host.Notify(w.ext, ext.MethodViewClosed, ext.ViewClosedParams{View: id}); err != nil && !errors.Is(err, context.Canceled) {
		e.log.Warn("部品の知らせを送れない", "extension", w.ext, "err", err)
	}
	return true
}
