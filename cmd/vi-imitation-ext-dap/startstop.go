package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/ext/expand"
	"github.com/piplupflipper/vi-imitation/ext/server"
)

// この節は、デバッグを始める操作、始め直す操作、終える操作である。

// prepJob は、デバッグを始める準備（構成の選択と値の決定。prepare）の 1 回である。
// debug.terminate と shutdown で cancel を呼んで取り消す（FR-282 の取り消し）。
type prepJob struct {
	cancel context.CancelFunc
	// afterCleanup は、すべてのセッションが終わりかけの間の debug.continue（startAfterCleanup）か debug/run（runConfiguration）で
	// 始めた準備であることを表す（#677）。
	// この準備がある間は、前のデバッグの後始末が終わってもペインを閉じない（sessionEnded）。作った後は変えない。
	afterCleanup bool
}

// continueOrStart は、本体の操作 debug.continue を処理する。デバッグ中なら続行し、始まっていなければ始める（要件定義 4.11）。
//
// すべてのセッションが終わりかけ（ending。デバッグ対象が終わり、アダプターの後始末を待っている）なら、
// 後始末を早めて終わらせてから次のデバッグを始める（startAfterCleanup。#677）。
//
// req: FR-31, FR-94, FR-440
func (d *debugger) continueOrStart(ctx context.Context, b *server.Buffer, p *ext.ProviderInvokeParams) (ext.ProviderInvokeResult, *waiter) {
	d.mu.Lock()
	running := len(d.sessions) > 0
	preparing := d.preparing != nil
	ending := d.allEndingLocked()
	d.mu.Unlock()
	if preparing {
		return d.fail("デバッグを始める準備の途中（やめるときは debug.terminate）")
	}
	if !running {
		return d.start(ctx, b, p)
	}
	if ending {
		return d.startAfterCleanup(b, p)
	}
	return d.resume(ctx, b, p)
}

// runLast は、前回と同じ launch の引数とデバッグアダプターで、デバッグを始める（本体の操作 debug.runLast）。
// 前回が無いか、デバッグ中なら失敗する。
//
// req: FR-94
func (d *debugger) runLast(_ context.Context, _ *server.Buffer, p *ext.ProviderInvokeParams) (ext.ProviderInvokeResult, *waiter) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.last == nil {
		return d.fail("前回のデバッグが無い")
	}
	if d.preparing != nil {
		return d.fail("デバッグを始める準備の途中（やめるときは debug.terminate）")
	}
	return d.startLocked(d.last, p.Sync)
}

// restart は、デバッグを始め直す（本体の操作 debug.restart）。
// デバッグ中でなければ、runLast と同じく前回の構成で始める。
// 最上位のセッションのアダプターが restart に対応していれば（supportsRestartRequest）、そのセッションへ restart を送る（FR-286）。
// 引数は、前回の構成（DAP の仕様の RestartArguments の「The latest version of the launch or attach configuration」）である。
// 対応していなければ、debug.terminate と同じ手順で終えてから、終わった後（sessionEnded）に前回の構成で始める。
// 再生中（sync）なら、始め直したデバッグ対象が最初に止まるまで応答を遅らせる（start と同じ）。
//
// req: FR-94, FR-286
func (d *debugger) restart(ctx context.Context, b *server.Buffer, p *ext.ProviderInvokeParams) (ext.ProviderInvokeResult, *waiter) {
	d.mu.Lock()
	s := d.rootLocked()
	if s == nil {
		d.mu.Unlock()
		return d.runLast(ctx, b, p)
	}
	byRequest := s.supports(func(c *capabilities) bool { return c.SupportsRestartRequest })
	// 始め直すので、前のデバッグの対象が置いていった子孫は残さずに止める（#677。main でも、始め直しは子孫を止めてから始まっていた）。
	// restart の request で始め直すなら、s は次の実行にも使う。終わることが決まっていれば（clearEnding の条件と同じ）、次の実行は無い。
	var restarted *session
	if byRequest && !s.terminated.Load() && !s.stopping.Load() {
		restarted = s
	}
	d.stopLingeringLocked(restarted)
	var w *waiter
	switch {
	case byRequest && p.Sync:
		w = d.waitStopLocked(s, true)
	case byRequest:
	default:
		d.restartPending = true
		if p.Sync {
			// 始め直すのは sessionEnded なので、waiter は終わりでは外さずに、始め直した後の停止まで残す。
			w = d.waitStopLocked(nil, true)
		}
	}
	d.mu.Unlock()
	if byRequest {
		go d.restartByRequest(s, w) //nolint:gosec // G118: ハンドラーの ctx は応答すると取り消されるので引き継がない
	} else {
		s.stopping.Store(true)
		go s.stop(context.Background(), killGrace) //nolint:gosec // ハンドラーが戻った後も止め終えるまで続けるので、ハンドラーの ctx は使わない
	}
	if w != nil {
		return ext.ProviderInvokeResult{}, w
	}
	return ok()
}

// restartByRequest は、s へ restart を送る（FR-286）。送る前に、実行位置の印を消し、世代を進める。
// 失敗したら知らせ、再生中の waiter に失敗を届ける。
func (d *debugger) restartByRequest(s *session, w *waiter) {
	ctx, cancel := context.WithTimeout(context.Background(), d.timeouts.launch)
	defer cancel()
	c := s.getConn()
	if c == nil {
		return
	}
	d.mu.Lock()
	s.stopState.restart(time.Now())
	s.gen.Add(1)
	d.pane.markDirty(secThreads, secScopes, secWatches)
	d.mu.Unlock()
	d.clearExecution(s)
	if err := c.call(ctx, "restart", restartArguments{Arguments: expand.Plain(s.spec.config)}, nil); err != nil {
		d.logf("restart: %v", err)
		d.dropStopWaiter(w)
		w.resolve(ext.ProviderInvokeResult{OK: false})
		d.showError(fmt.Sprintf("restart に失敗した: %v", err))
		return
	}
	d.showInfo(fmt.Sprintf("デバッグを始め直した（%s）", s.spec.name))
}

// start は、デバッグを始める（基本設計 6.4 の開始の流れ）。
//
// 再生中（sync）でなければ、受け付けたことだけを応答し、構成の選択と値の決定（prepare）を別の goroutine で行う。
// 候補の一覧、choice/ask、${pickProcess}、resolveCommand は、利用者の応答や外部のコマンドを待つので、
// ext/server のメッセージを処理する goroutine の上で行わない（dev-cycle 2.2）。結果は message/show で知らせる。
//
// 再生中（sync）は、一覧も問いも出さず、前回に値を決め終えた構成で始める。前回が無ければ失敗させる（FR-280）。
// デバッグ対象が最初に止まるか、止まらずに終わるまで応答を遅らせる（startLocked）。
//
// req: FR-31, FR-19, FR-280
func (d *debugger) start(_ context.Context, b *server.Buffer, p *ext.ProviderInvokeParams) (ext.ProviderInvokeResult, *waiter) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if p.Sync {
		if d.last == nil {
			return d.fail("再生の中では構成を選べない（前回のデバッグが無い）")
		}
		return d.startLocked(d.last, true)
	}
	if d.preparing != nil || len(d.sessions) > 0 {
		return d.fail("デバッグは既に始まっている")
	}
	// 本体が不正な UTF-8 のためにバッファを送っていない（p.Withheld）なら b は nil で、ファイルに対応しないバッファと同じに扱う。
	inv := newInvocation(b, p)
	d.beginPrepareLocked(func(ctx context.Context) (*runSpec, error) { return d.prepare(ctx, inv) })
	return ok()
}

// hurryPreviousLocked は、次のデバッグを始める前に、終わりかけのセッションがあればその後始末を timeouts.stop まで待たずに早め
// （session.hurry）、前のデバッグの対象が置いていった子孫を、次のデバッグと取り合わないよう、残さずに止める（#677）。
// セッションがあるときは、すべてが終わりかけ（allEndingLocked）であることを確かめてから、mu を持って呼ぶ。
func (d *debugger) hurryPreviousLocked() {
	for _, s := range d.sessions {
		s.hurry()
	}
	d.stopLingeringLocked(nil)
}

// beginPrepareLocked は、prepare で値を決めてデバッグを始める準備を、別の goroutine で始める（prepareAndStart）。
// すべてのセッションが終わりかけなら、後始末の後に始める（prepJob.afterCleanup）。
// 始める準備の途中でないことと、動いているセッションが無いことを確かめてから、mu を持って呼ぶ。
func (d *debugger) beginPrepareLocked(prepare func(context.Context) (*runSpec, error)) {
	d.hurryPreviousLocked()
	ctx, cancel := context.WithCancel(context.Background())
	job := &prepJob{cancel: cancel, afterCleanup: len(d.sessions) > 0}
	d.preparing = job
	go d.prepareAndStart(ctx, job, prepare)
}

// prepareAndStart は、prepare で構成を選んで値を決め、アダプターにつないでデバッグを始める。beginPrepareLocked が別の goroutine で呼ぶ。
func (d *debugger) prepareAndStart(ctx context.Context, job *prepJob, prepare func(context.Context) (*runSpec, error)) {
	defer job.cancel()
	spec, err := prepare(ctx)
	d.mu.Lock()
	current := d.preparing == job
	if current {
		d.preparing = nil
	}
	if err == nil && current {
		if d.allEndingLocked() && d.afterEnd == nil {
			// 前のデバッグの後始末がまだ終わっていない（startAfterCleanup）。終わったら sessionEnded が始める（#677）。
			job := &afterEndJob{spec: spec}
			d.afterEnd = job
			d.watchAfterEndLocked(job)
		} else {
			d.startLocked(spec, false)
		}
	}
	// 後始末の間に始めた準備（#677）が、始めずに終わった（一覧をやめた、debug.terminate、始められなかった）。前のデバッグの
	// 後始末が既に終わっていれば、sessionEnded がこの準備のために閉じずにおいたペインを、今までの自動で閉じる規則（FR-277）で閉じる。
	if job.afterCleanup && len(d.sessions) == 0 && d.preparing == nil && d.afterEnd == nil && d.settings.ui.autoClose {
		d.pane.requestClose()
	}
	d.mu.Unlock()
	if err == nil {
		return
	}
	var se *startError
	switch {
	case errors.As(err, &se) && se.cancelled, !current:
		d.showInfo(errStartCancelled.msg)
	default:
		d.showError(err.Error())
	}
}

// startLocked は、spec のアダプターにつなぎ（spawn）、デバッグを始め、spec を前回の構成として覚える。mu を持って呼ぶ。
// sync なら、デバッグ対象が最初に止まるか、デバッグが終わるまで応答を遅らせる waiter を返す。
// waiter は mu を持ったまま、セッションを動かし始める前に置くので、最初の停止を取りこぼさない。
func (d *debugger) startLocked(spec *runSpec, sync bool) (ext.ProviderInvokeResult, *waiter) {
	if len(d.sessions) > 0 {
		return d.fail("デバッグは既に始まっている")
	}
	d.stopLingeringLocked(nil)
	s, err := spawn(d, spec)
	if err != nil {
		return d.fail(fmt.Sprintf("デバッグアダプター %s を起動できない: %v", spec.adapter.name, err))
	}
	d.addSessionLocked(s)
	d.last = spec
	if d.settings.ui.autoOpen {
		// launch か attach を送る前に開く（FR-277）。開くのはペインの goroutine で、セッションの開始を待たせない。
		d.pane.requestOpen()
	}
	var w *waiter
	if sync {
		w = d.waitStopLocked(s, true)
	} else if d.stopWaiter != nil && d.waitScope == nil {
		// debug.restart（再生中）が始め直すのを待っている。始め直したセッションとその子孫の停止を待たせる。
		d.waitScope, d.waitTree = s, true
	}
	go s.run()
	if w != nil {
		return ext.ProviderInvokeResult{}, w
	}
	return ok()
}

// stop は、デバッグを終える（基本設計 6.4。本体の操作 debug.terminate）。disconnect は別の goroutine で送る。
// 最上位のセッションを終え、その前に子のセッションをすべて終える（FR-285）。
// 再生中（sync）なら、終え終わる（session.stop が戻る）まで応答を遅らせる。
//
// req: FR-31, FR-94
func (d *debugger) stop(_ context.Context, _ *server.Buffer, p *ext.ProviderInvokeParams) (ext.ProviderInvokeResult, *waiter) {
	d.mu.Lock()
	s := d.rootLocked()
	d.restartPending = false
	job := d.preparing
	d.preparing = nil
	after := d.afterEnd
	d.afterEnd = nil
	d.mu.Unlock()
	if job != nil {
		// 始める準備の途中（一覧、問い、resolveCommand）なら、取り消して始めない（FR-282）。知らせは prepareAndStart が出す。
		job.cancel()
		if !job.afterCleanup || s == nil || s.stopping.Load() {
			return ok()
		}
		// 前のデバッグの後始末の間に始めた準備（#677）なら、前のデバッグも今までどおり終わらせる（exited だけを受けて
		// terminated の来ないアダプターで、終わりかけのまま残さない。PR #701 のレビューの推奨 4）。
	}
	if after != nil {
		// 前のデバッグの後始末を待っていた（#677）。次のデバッグを始めない。
		d.endAfterEnd(after, "次のデバッグの開始をやめた")
		if s != nil && s.stopping.Load() {
			// 前のデバッグは既に終わらせている途中なので、重ねて終わらせない。
			return ok()
		}
	}
	if s == nil {
		return d.fail("デバッグを始めていない")
	}
	s.stopping.Store(true)
	if !p.Sync {
		go s.stop(context.Background(), killGrace) //nolint:gosec // ハンドラーが戻った後も止め終えるまで続けるので、ハンドラーの ctx は使わない
		return ok()
	}
	w := newWaiter()
	go func() { //nolint:gosec // G118: 応答した後も止め終えるまで続けるので、ハンドラーの ctx は使わない
		s.stop(context.Background(), killGrace)
		w.resolve(ext.ProviderInvokeResult{OK: true})
	}()
	return ext.ProviderInvokeResult{}, w
}
