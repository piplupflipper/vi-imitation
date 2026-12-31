package editor

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
)

// heldInput は、外部のコマンドの実行（shellJob）か、再生中の拡張機能の結果の待ち（replayWait）の間に止めた、
// キーマップの展開の残りのキーである。待ちが終わった後に続ける（resumeInput）。
// 実行できなかった、中断したときは捨てる（Vim の再生とキーマップが誤りで止まるのと同じ）。
// 利用者が続けて打ったキーと貼り付けは、ここではなく入力の列に残る（keyQueue、keyAllowed）。
type heldInput struct {
	// mapped は、キーマップの展開の途中で待ちを始めたときの、展開の残りのキーである（feedMapped）。
	mapped []remapKey
}

// any は、止めた入力があるかを返す。
func (h *heldInput) any() bool { return len(h.mapped) > 0 }

// replayWait は、マクロとドットリピートの再生の途中で、拡張機能の結果を待っている問い合わせである（FR-19。基本設計 5.4）。
// 問い合わせた client の clientView.replay に置き、イベントループの goroutine だけが触る。
//
// 再生は command.ErrQueryPending で止まり、結果が届いたら replayAnswered が command.State.ResumeReplay で続ける。
// 待つ間もイベントループは止めない。拡張機能のイベント、他の client のキー、外部のコマンドの結果などは処理を続ける。
// 問い合わせた client のキーは <C-c>（中断）のほかは処理せずに列に残し、続け終えてから処理する（keyAllowed。外部のコマンドと同じ）。
type replayWait struct {
	heldInput
	q   *exthost.Query
	tag queryTag
	// bs は、問い合わせた State のバッファである。結果はこのバッファの State に渡す。
	bs *bufferState
	// client は、問い合わせた client である。
	client *clientView
	// ref は、問い合わせた操作である。失敗を知らせる文言に使う。
	ref editcmd.Ref
	// answers は、同じ操作の中で、この問い合わせより前に届いた結果である（拡張機能のテキストオブジェクトと拡張機能のオペレーターの組など）。
	// 操作を実行し直すときに、問い合わせた順に返す（replayAnswers）。
	answers []*exthost.QueryResult
	// d と rest は、State が止めた操作と再生の残り（command.Result の Deferred と Remaining）である。
	// handleResult が holdReplay で入れる。d が nil の間は、State がまだ止まったことを返していない。
	d    *command.Deferred
	rest []command.ReplaySegment
	// repeat は、State が止まったときの、ドットリピートの値などの控えである。holdReplay が入れる。
	// 残りを続けるか止める前に、待つ間に別の client が替えた値を戻す（useHeldClient。#1209）。
	repeat command.HeldRepeat
	// interrupted は、<C-c> で問い合わせを取り消したかである。
	interrupted bool
	// key は、操作の問い合わせでなく、Sync の popupKeys のキーの view/keySync の待ちであることを表す（keysync.go。FR-315）。
	// State はキーの KeyHook の誤りとして止まるので、d は無く、rest だけを持つ。結果は keyReplayAnswered が受ける。
	key bool
	// float は、key の待ちのキーを打ったポップアップかペインである。分割したペインなら、続きをそのペインで再生する（keyReplayAnswered）。
	float *floatState
	// leftPane は、待つ間の editor/open が、端末多重化ソフトのフォーカスを float のペインから元の client へ戻したことを表す
	// （focusAfterPane。FR-105、FR-413）。利用者が続けて打つキーも元の client に入るので、続きはペインでなく元のタブで再生する（#697）。
	leftPane bool
	// held は、State が止まったことを返し、holdReplay が rest（と d）を結びつけたことを表す。
	held bool
	// selecting は、key の待ちのうち、ファインダーか一覧か木（float）で選んだ項目への拡張機能の処理の待ちであることを表す
	// （finderreplay.go。FR-19、FR-106。#676、#697）。ファインダーでは、一覧がまだ今の入力に答えていなければ、答えた一覧が届くまで view/selectSync を送らない。
	// その間は q が nil で、期限は stopTimer のタイマーが受け持つ。
	selecting bool
	// params は、selecting の待ちで送った view/selectSync の params である。送る前は nil である。
	// 拡張機能が MethodNotFound で答えたら、これを view/select で送り直すことがある（selectAnswerErr）。
	params *ext.ViewSelectParams
	// notified は、view/selectSync を知らない拡張機能なので、代わりに view/select を送り、応答を待たずに続けることを表す（sendSelectReplay）。
	notified bool
	// stopTimer は、selecting の待ちで、view/selectSync を送る前の期限のタイマーを止める関数である。無ければ nil。
	stopTimer func() bool
	// exec は、selecting の待ちの間に届いた、その拡張機能の editor/execute（キーとコマンドのファインダーで選んだもの）である。
	// 応答を受けた keyReplayAnswered が、再生の残りの先頭にキーの列として差し込んで続ける（selectedReplayRest）。無ければ nil。
	exec *ext.EditorExecuteParams
	// help は、ヘルプの語の一覧を開く :help（helpListAction）の待ちであることを表す。一覧を開けなければ、再生を止めずに、
	// 記録したときと同じく目次か語の説明を出して続ける。helpBack は、ヘルプの中で打ったときの、見ていたところの並びである。
	help     bool
	helpBack []helpVisit
	// waitScreen は、待ちを始めたときのカーソルのある画面である（replayStays）。
	waitScreen
	// opened は、待つ間に、問い合わせた拡張機能が editor/open で最後に移ったタブである。無ければ nil。
	opened *bufferState
}

// startReplayWait は、読み込んでいる client の待ちを w にし、今のカーソルのある画面を w に覚える。前の待ちが残っていれば取り消す。
func (e *Editor) startReplayWait(w *replayWait) {
	c := e.view
	if old := c.replay; old != nil {
		// 1 つの client が待つのは 1 つだけである。ここに来るのは、前の待ちを State が返さなかった（holdReplay の前に失敗した）ときである。
		old.drop()
	}
	w.client, w.waitScreen = c, e.waitScreen()
	c.replay = w
}

// noteReplayOpen は、拡張機能 extID の editor/open（focus は params の Focus）が bs を開いたことを、読み込んでいる client の待ちに伝える。
// 移らなかった（入力の途中だった、別の client のタブだった）ものと、移るつもりの無いものは覚えない。
func (e *Editor) noteReplayOpen(extID string, bs *bufferState, focus bool) {
	if w := e.view.replay; w != nil && focus && w.ref.Extension == extID && e.cur == bs {
		w.opened = bs
	}
}

// replayStays は、待ち w の後の再生の残りを、待った client のカーソルのある画面で続けてよいかを返す（stays）。
// 問い合わせた拡張機能が、待つ間に開いた窓かファイルに移ったときも、続けてよい。
//
// req: FR-19
func (e *Editor) replayStays(w *replayWait) bool {
	return e.stays(w.client, &w.waitScreen, waitTarget{ext: w.ref.Extension, opened: w.opened})
}

// replayMoved は、待ち w の間に画面かバッファが替わったので、再生の残りを続けられないかを返す。
//
//   - 部品のキーと項目の選択の待ち（key）では、続きを部品のペインで再生するなら、そのペインが閉じた。ほかは、カーソルのある画面が替わった
//   - 操作の待ちでは、カーソルのある画面が替わったか、問い合わせた State のバッファの本文かカーソルが変わった（command.ErrStale）
//
// req: FR-19
func (e *Editor) replayMoved(w *replayWait) bool {
	changed := w.changed(e.screenOf(w.client, w.bs, &w.waitScreen))
	switch {
	case w.key && w.resumesInPane():
		return !slices.Contains(e.viewOf(w.client).panes, w.float)
	case w.key:
		return !e.replayStays(w)
	case e.replayLeft(w):
		return w.fromPane() || !e.replayStays(w)
	case w.fromPane():
		return changed
	}
	return changed || !e.replayStays(w)
}

// resumesInPane は、key の待ちの続きを、元のタブでなく、キーを打った分割したペインで再生するかを返す（keyReplayAnswered）。
func (w *replayWait) resumesInPane() bool {
	return w.float != nil && w.float.pane && !w.leftPane && w.exec == nil
}

// replayLeft は、待ち w の間に、問い合わせた State のバッファを離れたので、止めた操作を実行し直さずに、残りだけをカーソルのあるバッファで
// 続けるかを返す。実行し直すと、残りのキーが、画面に出ていないバッファを書き換える（#1150）。
//
//   - バッファが閉じた（ファイラを閉じるコマンドなど。#1149）
//   - 問い合わせた拡張機能が、別のファイルへ移った。名前の無い空のバッファを使い回したときは、バッファが同じでも移ったとみなす
//
// 分割したペインの中で始めた待ちでは、カーソルのあるタブが替わっても、続きはペインで再生するので、ペインが開いていれば偽を返す。
// 問い合わせた拡張機能が、タブを替えずに窓だけを開いたとき（ファインダー）も、実行し直した操作が窓へ移る（invokeResult）ので偽を返す。
func (e *Editor) replayLeft(w *replayWait) bool {
	if !slices.Contains(e.bufs, w.bs) {
		return true
	}
	v := e.viewOf(w.client)
	return !w.fromPane() && w.opened != nil && v.tab() == w.opened && (w.opened != w.home || w.home.path != w.homePath)
}

// errReplayMoved は、待ち w の間にカーソルのある画面が替わったので、再生の残りを続けないことを、利用者へ知らせる誤りである。
func errReplayMoved(w *replayWait) error {
	return fmt.Errorf("拡張機能 %s の %s の結果を待つ間に、カーソルのある画面が替わったので、再生を止めました", w.ref.Extension, w.ref.ID)
}

// errReplayPaneClosed は、待ちを始めた分割したペインが待つ間に閉じたので、再生の残りを続けないことを、利用者へ知らせる誤りである。
func errReplayPaneClosed(w *replayWait) error {
	return fmt.Errorf("拡張機能 %s の処理を待つ間にペインが閉じたので、再生を止めました", w.ref.Extension)
}

// drop は、待ちを結果を受けずに捨てる。送った問い合わせは取り消し（届く結果は replayFor が引けずに捨てる）、
// view/selectSync を送る前の期限のタイマーは止める。
func (w *replayWait) drop() {
	if w.q != nil {
		w.q.Cancel()
	}
	if w.stopTimer != nil {
		w.stopTimer()
		w.stopTimer = nil
	}
}

// cancelReplay は、client c の待ち w を取り消し、取り消しの結果で止めた再生を終えさせる（replayAnswered）。
// 送った問い合わせは取り消し、結果は後から届く。view/selectSync を送る前（q が nil）なら、ここで取り消しの結果を渡す。
func (e *Editor) cancelReplay(c *clientView, w *replayWait) {
	if w.q != nil {
		w.q.Cancel()
		return
	}
	e.finishSelectWait(c, w, context.Canceled)
}

// replayAnswers は、再生の途中で止めた操作を実行し直す間に、届いた結果を問い合わせた順に返す（extQuery.call）。
// 返し終えた後の問い合わせは、送って、それまでの結果と一緒に replayWait に持たせる。
type replayAnswers struct {
	list []*exthost.QueryResult
	used int
}

// next は、次に返す結果を返す。method が問い合わせたときと違えば（実行し直した操作が別の問い合わせをした）、誤りにする。
func (a *replayAnswers) next(method string) (*exthost.QueryResult, error) {
	if a.used >= len(a.list) {
		return nil, nil
	}
	r := a.list[a.used]
	a.used++
	if r.Method != "" && r.Method != method {
		return nil, fmt.Errorf("再生の続きで、問い合わせが %s から %s に変わりました", r.Method, method)
	}
	return r, nil
}

// consumed は、返し終えた結果を返す。
func (a *replayAnswers) consumed() []*exthost.QueryResult {
	if a == nil {
		return nil
	}
	return slices.Clone(a.list[:a.used])
}

// sendReplay は、再生中の問い合わせを送り、結果を待たずに command.ErrQueryPending を返す（FR-19）。
// 期限は Config.ReplayTimeout である。結果は replayAnswered が受ける。
//
// req: FR-19
func (e *Editor) sendReplay(bs *bufferState, ref editcmd.Ref, method string, params any, tag queryTag, prev *replayAnswers) error {
	q, err := e.host.Send(ref.Extension, method, params, exthost.SendOptions{Tag: tag, Timeout: max(e.cfg.ReplayTimeout, 0)})
	if err != nil {
		return errExtension(ref, err)
	}
	e.startReplayWait(&replayWait{q: q, tag: tag, bs: bs, ref: ref, answers: prev.consumed()})
	return command.ErrQueryPending
}

// holdReplay は、バッファ bs の State が再生中の問い合わせのために止めた（command.ErrQueryPending）結果 res を、待っている問い合わせに
// 結びつける。bs は、待ちの間に閉じる部品のことがあるので、ドットリピートの値などはここで控える。
// 結びつく問い合わせが無ければ、State が止めた操作を続ける手立てが無いので、誤りを返す。
func (e *Editor) holdReplay(bs *bufferState, res command.Result) error {
	w := e.view.replay
	if w == nil || w.held || (res.Deferred == nil) != w.key {
		return errors.New("再生の続きを待てません（内部の誤り）")
	}
	w.d = res.Deferred
	w.rest = res.Remaining
	w.repeat = bs.state.HoldRepeat()
	w.held = true
	return nil
}

// dropOrphanReplay は、問い合わせを送ったのに State が止まったことを返さなかった（誤りに変えた）待ちを取り消す。
// handleResult が、ErrQueryPending でない結果を扱った後に呼ぶ。
func (e *Editor) dropOrphanReplay() {
	if c := e.view; c != nil && c.replay != nil && !c.replay.held {
		e.log.Warn("再生中の問い合わせの結果を待たずに捨てる", "ext", c.replay.ref.Extension, "id", c.replay.ref.ID)
		c.replay.drop()
		c.replay = nil
	}
}

// replayTimeout は、再生中の問い合わせの期限を返す（Config.ReplayTimeout。0 以下なら exthost の Config.SendTimeout）。
func (e *Editor) replayTimeout() time.Duration {
	switch {
	case e.cfg.ReplayTimeout > 0:
		return e.cfg.ReplayTimeout
	case e.cfg.Host.SendTimeout > 0:
		return e.cfg.Host.SendTimeout
	}
	return exthost.DefaultSendTimeout
}

// replayFor は、Tag が tag の問い合わせを待っている client を返す。無ければ nil。
func (e *Editor) replayFor(tag any) *clientView {
	for _, c := range e.clients {
		if c.replay != nil && c.replay.tag == tag {
			return c
		}
	}
	return nil
}

// replayPending は、どれかの client が再生中の拡張機能の結果を待っているかを返す。
func (e *Editor) replayPending() bool {
	return slices.ContainsFunc(e.clients, func(c *clientView) bool { return c.replay != nil })
}

// interruptReplay は、再生中の拡張機能の結果を待っている client の <C-c> の印が立っていれば、問い合わせを取り消す。
// 印は下ろさない（キーの列の <C-c> までの先打ちは、取り消しの結果が届いた後に replayAnswered が捨てる）。
func (e *Editor) interruptReplay() {
	for _, c := range e.clients {
		if w := c.replay; w != nil && c.intr.Load() && !w.interrupted {
			w.interrupted = true
			e.cancelReplay(c, w)
		}
	}
}

// useHeldClient は、待ち w の結果を扱う前に、待った client c を操作中の client にし（useClient）、待つ間に別の client が替えた
// ドットリピートの値などを、再生を止めたときの値へ戻す（#1209）。
//
// 戻す先は、useClient が別の client の値を引き継いだ State、つまり c のカーソルのあるバッファの State である。待ちを始めたバッファの
// State とは限らない（待つ間にポップアップが開いたか閉じた、別のファイルへ移った、ペインの中で始めた）。続きがほかのバッファへ移るときは、
// 必ずこの State から値を引き継ぐ（command.State.TakeOver）ので、続きを再生する State を先に決めなくてよい。
// 操作を実行し直す State には、command.State.ResumeReplay が別に戻す。
//
// req: FR-19, FR-58
func (e *Editor) useHeldClient(c *clientView, w *replayWait) {
	e.useClient(c)
	e.cur.state.RestoreRepeat(w.repeat)
}

// replayAnswered は、client c が待っていた再生中の問い合わせの結果 r で、止めた再生を続ける（command.State.ResumeReplay）。
// 結果を得られなかった（期限を超えた、拡張機能が終わった、<C-c> で取り消した）ら、その操作を失敗にして再生を止める。
// 中断したときは、外部のコマンドと同じく <C-c> までの先打ちのキーを捨てる。残ったキーは、この後に処理する。
// 待つ間に止めたキーマップの展開の残りは、再生を続け終えた後に続ける（resumeInput）。
// 待つ間に問い合わせた State のバッファを離れていれば（replayLeft）、残りをカーソルのあるバッファで続けるか、止めて知らせる（leftReplayErr）。
//
// req: FR-19
func (e *Editor) replayAnswered(c *clientView, r *exthost.QueryResult) {
	e.noteWaits()
	w := c.replay
	c.replay = nil
	// 結果が届いたのと同じ頃に <C-c> を打っていた（Run が intrCh より先に結果を取り出した）ら、結果が届いていても中断として扱う。
	// 中断の印だけを下ろして続けると、待ちを挟む再帰のマクロが <C-c> で止まらない（PR #249 の 4 回目の確認の必須）。
	interrupted := e.takeInterrupt(c) || w.interrupted
	if !e.keys.empty() {
		signal(e.keys.ready)
	}
	bs := w.bs
	if !w.held || c.detached {
		return
	}
	defer e.settleInterrupt(c) // 続きの途中に届いた <C-c>（keyReplayAnswered の続きを含む）
	defer e.typedBy(c)()       // 再生するキーも、利用者のキーである（closedByUser）
	if e.settleTyped(c, &w.waitScreen, e.replayMoved(w), false) {
		defer e.noteTypedDropped()
	}
	if w.key {
		// Sync の popupKeys のキーの待ち（keysync.go。FR-315）。
		e.keyReplayAnswered(c, w, r, interrupted)
		return
	}
	e.useHeldClient(c, w)
	// 再生の続きが、待つ間に開いたポップアップの入力の行へ打った（ファインダー。#246）なら、キーの後と同じく input/change で知らせる。
	defer e.afterFloatKey()
	var err error
	switch {
	case interrupted:
		err = command.ErrInterrupted
	case c.inputClosed:
		// 端末の入力が閉じた（端末多重化ソフトのペインが消えた、client が切れた）ら、続けずに止める（PR #249 の 4 回目の確認の必須）。
		err = errors.New("端末が閉じたので、再生を止めました")
	case w.help:
		// 結果の誤りも、実行し直す :help が受けて、代わりのものを出す（helpListAction）。
		if f := e.float; f != nil && f.ext == w.ref.Extension && f.kind == floatFinder {
			f.helpBack = w.helpBack
		}
	case r.Err == nil:
	case e.host.Withheld(bs.id):
		err = e.errWithheld(bs.id, w.ref)
	case errors.Is(r.Err, exthost.ErrTimeout):
		// 操作の失敗と見分けられるように、再生の期限（Config.ReplayTimeout）で待つのをやめたことを書く（#229 のレビューの推奨 4）。
		err = fmt.Errorf("再生の途中で拡張機能 %s の %s の結果を %s 待ったので、再生を止めました", w.ref.Extension, w.ref.ID, e.replayTimeout())
	default:
		err = errExtension(w.ref, r.Err)
	}
	var res command.Result
	if !e.replayLeft(w) {
		if err == nil && !w.fromPane() && !e.replayStays(w) {
			err = errReplayMoved(w) // ほかの拡張機能などが、カーソルのある画面を替えた（#1150）
		}
		x := &extQuery{e: e, bs: bs, replay: &replayAnswers{list: append(slices.Clone(w.answers), r)}}
		res = bs.state.ResumeReplay(*w.d, x, w.rest, err)
	} else {
		if err == nil {
			err = e.leftReplayErr(w, r)
		}
		bs = e.cur
		if err != nil {
			res = bs.state.AbortReplay(w.rest, err)
		} else {
			res = bs.state.ContinueReplay(w.rest)
		}
	}
	if errors.Is(res.Err, command.ErrStale) {
		res.Err = fmt.Errorf("拡張機能 %s の %s の結果を待つ間にバッファかカーソルが変わったので、再生を止めました", w.ref.Extension, w.ref.ID)
	}
	if res.Err != nil && len(res.Remaining) == 0 && e.cur != bs && (interrupted || e.replayStays(w)) {
		// 再生が止まった。ResumeReplay は bs の State の . の対象を再生した値にするが、待つ間にポップアップが開いていれば、続けて打つキーは
		// カーソルのあるバッファの State の値を使うので、そちらの対象も同じにする（FR-57、#1210）。誤りは handleResult が知らせる。
		// ほかの拡張機能などがタブを替えて止まった（中断でない）ときは、ここでは扱わない（#1230）。
		_ = e.cur.state.AbortReplay(w.rest, res.Err)
	}
	if e.handleResult(bs, res) != nil && e.suspension() == nil {
		// 失敗は handleResult が知らせた。展開の残りは捨てる。
		// 続きの中でまた待ちを始めた（ErrQueryPending、ErrShellPending）ときは、失敗ではないので、resumeInput が待ちに引き継ぐ。
		e.remap.reset()
		return
	}
	e.resumeInput(w.heldInput)
}

// noteTypedDropped は、再生を止めた知らせに、待つ間に打ったキーも捨てたことを添える（settleTyped）。
func (e *Editor) noteTypedDropped() {
	const what = "待つ間に画面が替わったので、その前に打ったキーを捨てました"
	if e.message.Text == "" {
		e.message = warnMessage(what)
		return
	}
	e.message.Text += "（" + what + "）"
}

// leftReplayErr は、待つ間に問い合わせた State のバッファを離れた（replayLeft）待ち w への結果 r を読み、再生の残りを続けないなら、その理由を返す。
//
//   - 操作の失敗（ok が偽）は、ほかの操作の失敗と同じく、知らせずに止める（command.ErrFailed）
//   - 分割したペインの中で始めた待ちでは、ペインが閉じると、続きのキーの受け手が決まらないので止める（#697 と同じ）
//   - 編集、範囲、移動先を返す結果は、当てる先が画面に無いので止める。command/execute と provider/invoke の open は、editor/open と同じく移る
//   - カーソルのある画面が、手で同じキーを打ったときと違えば止める（replayStays）
//
// req: FR-19
func (e *Editor) leftReplayErr(w *replayWait, r *exthost.QueryResult) error {
	if r.Err != nil {
		return errExtension(w.ref, r.Err)
	}
	if w.fromPane() {
		return errReplayPaneClosed(w)
	}
	if r.Method != ext.MethodCommandExecute && r.Method != ext.MethodProviderInvoke {
		return errReplayMoved(w)
	}
	var res ext.CommandExecuteResult
	if err := r.Decode(&res); err != nil {
		return errExtension(w.ref, err)
	}
	if !res.OK {
		return fmt.Errorf("%w: extension %s command %s failed", command.ErrFailed, w.ref.Extension, w.ref.ID)
	}
	if err := exthost.ValidateCommandResult(&res); err != nil {
		return errExtension(w.ref, err)
	}
	if res.Transaction != nil || !e.replayStays(w) {
		return errReplayMoved(w)
	}
	if res.Open != nil {
		if err := e.openFromCommand(w.ref.Extension, w.bs, *res.Open, true); err != nil && !errors.Is(err, command.ErrBufferSwitched) {
			return err
		}
	}
	return nil
}

// suspension は、操作中の client（読み込んでいる client）が、外部のコマンドの実行か再生中の拡張機能の結果か補完の候補を待っていれば、
// 待つ間に止めた入力の置き場を返す。待っていなければ nil。
// feedMapped は、これが nil でなくなったら、残りのキーをここへ移す（keepFeeding）。
func (e *Editor) suspension() *heldInput {
	c := e.view
	// 外部のコマンドの子孫が起動した待つだけの client のタブを編集している間（FR-117 の reclaimed）は、その client は待っていない。
	// このとき e.shell は前から動いているもので、このキーで始めたものではない。
	if e.shell != nil && e.shell.client == c && !e.shell.reclaimed {
		return &e.shell.heldInput
	}
	if c != nil && c.replay != nil {
		return &c.replay.heldInput
	}
	if c != nil && c.completionJob != nil {
		// 補完の候補を集めている（completion.go。FR-199）。
		return &c.completionJob.heldInput
	}
	if c != nil && c.resolveWait != nil {
		// インサートモードの補完で確定した候補の解決の答えを待っている（insertcomplete.go。FR-425）。
		return &c.resolveWait.heldInput
	}
	if c != nil && c.windowWait != nil {
		// 拡張機能の窓を待っている（windowwait.go。FR-461）。
		return &c.windowWait.heldInput
	}
	return nil
}

// resumeInput は、待ちが終わった後に、止めていたキーマップの展開の残りを続ける。
// 続きの中でまた待ちを始めたら、まだ続けていないものをその待ちに引き継ぐ。
func (e *Editor) resumeInput(in heldInput) {
	if h := e.suspension(); h != nil {
		h.mapped = append(h.mapped, in.mapped...)
		return
	}
	if !e.remap.pendingKeys() {
		// 待ちの後の State の途中のキーは、展開か再生の残りなので、次のキーとの間を数えない（settleBefore）。
		e.op.keyAt = time.Time{}
	}
	e.feedMapped(in.mapped)
	if e.suspension() == nil {
		// 待ちの間に時間が来た契機は知らせていない（holdReady）ので、入力を続け終えた時点から待ち直す（cursorhold.go。FR-171）。
		e.armHold()
	}
}
