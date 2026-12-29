package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/ext/server"
)

// この節は、動いているデバッグ対象への続行、ステップ実行、一時停止の操作である。

// resumeCommands は、続行とステップ実行の操作から、DAP の request の名前への対応である。
var resumeCommands = map[ext.Operation]string{
	ext.OpDebugContinue: "continue",
	ext.OpDebugStepOver: "next",
	ext.OpDebugStepIn:   "stepIn",
	ext.OpDebugStepOut:  "stepOut",
}

// pause は、実行中のデバッグ対象を一時停止する（本体の操作 debug.pause）。止まったことは stopped の event で知らせる。
// pause は、今のセッションの選んでいるスレッドへ送る（FR-285）。
// 再生中（sync）なら、止まるまで応答を遅らせる。
// 再生中で既に止まっていれば、pause を送らずにすぐに応答する。送ると、デバッグアダプターによっては stopped の event が後から届き、
// 再生の次の操作（続行など）の停止として取り違えるためである。
//
// req: FR-94, FR-19, FR-285
func (d *debugger) pause(_ context.Context, _ *server.Buffer, p *ext.ProviderInvokeParams) (ext.ProviderInvokeResult, *waiter) {
	d.mu.Lock()
	s := d.cur
	ready := s != nil && s.configured
	stopped := s != nil && s.stopState.halted
	var w *waiter
	if ready && p.Sync && !stopped {
		w = d.waitStopLocked(s, false)
	}
	d.mu.Unlock()
	if s == nil || !ready {
		return d.fail("デバッグを始めていない")
	}
	if p.Sync && stopped {
		return ok()
	}
	go func() { //nolint:gosec // G118: ハンドラーの ctx は応答すると取り消されるので引き継がない
		ctx, cancel := context.WithTimeout(context.Background(), d.timeouts.request)
		defer cancel()
		target, tid, err := d.pauseTarget(ctx, s)
		if err == nil {
			d.mu.Lock()
			if w != nil && d.stopWaiter == w {
				d.waitScope = target
			}
			d.mu.Unlock()
			err = target.pause(ctx, tid)
		}
		if err != nil && !errors.Is(err, errDAPClosed) {
			d.logf("pause: %v", err)
			d.dropStopWaiter(w)
			w.resolve(ext.ProviderInvokeResult{OK: false})
			if errors.Is(err, errNoThreads) {
				d.showError("一時停止できるスレッドが無い（どのセッションの threads も空）")
				return
			}
			d.showError(fmt.Sprintf("pause に失敗した: %v", err))
		}
	}()
	if w != nil {
		return ext.ProviderInvokeResult{}, w
	}
	return ok()
}

// errNoThreads は、一時停止を送れるスレッドが、どのセッションにも無いことを表す。
var errNoThreads = errors.New("no threads to pause")

// pauseTarget は、一時停止を送るセッションとスレッドを決める。s がスレッドを選んでいればそれにする。
// 選んでいなければ（一度も止まっていない）、s、後に始めたセッションの順に threads を問い合わせ、スレッドを持つ最初のセッションの
// 最初のスレッドにする。vscode-js-debug の親のセッションはデバッグ対象を持たず、threads が空なので、一度も止まる前の一時停止は、
// 子のセッションへ送る（PR #414 のレビューの推奨 1）。どのセッションにもスレッドが無ければ errNoThreads を返す。
func (d *debugger) pauseTarget(ctx context.Context, s *session) (*session, int, error) {
	d.mu.Lock()
	if s.stopState.hasThread {
		tid := s.stopState.thread
		d.mu.Unlock()
		return s, tid, nil
	}
	cands := []*session{s}
	for i := len(d.sessions) - 1; i >= 0; i-- {
		if x := d.sessions[i]; x != s && x.configured {
			cands = append(cands, x)
		}
	}
	d.mu.Unlock()
	for _, x := range cands {
		c := x.getConn()
		if c == nil {
			continue
		}
		var res threadsResponse
		if err := c.call(ctx, "threads", nil, &res); err != nil {
			d.logf("session %d: threads: %v", x.id, err)
			continue
		}
		if len(res.Threads) > 0 {
			return x, res.Threads[0].ID, nil
		}
	}
	return nil, 0, errNoThreads
}

// resume は、続行とステップ実行の操作（debug.continue、debug.stepOver、debug.stepIn、debug.stepOut）を、
// DAP の continue、next、stepIn、stepOut で送る（基本設計 6.4）。
// 送る前に実行位置の印を消す。DAP の仕様では、続行を意味する request の後に continued の event は届かないためである。
// request が失敗したら、印を戻して利用者に知らせる。
//
// 送る先は、今のセッションが止まっていればそのセッション、止まっていなければ止まっているセッション（targetLocked）の、
// 選んでいるスレッドである（FR-285）。今のセッションが動き出した後も、ほかに止まっているセッションを続けられる。
// 再生中（sync）なら、そのセッションのデバッグ対象が次に止まるか、そのセッションが終わるまで応答を遅らせ、止まった位置を応答の open で返す
// （showStopped）。DAP の request の応答は、デバッグ対象が動き始めたことしか表さない（next の応答の後に stopped の event が届く）ので、
// request の応答で答えると、再生の次のステップ実行が、まだ動いているデバッグ対象へ届いて失敗する（#210）。
//
// req: FR-31, FR-94, FR-19, FR-285
func (d *debugger) resume(_ context.Context, _ *server.Buffer, p *ext.ProviderInvokeParams) (ext.ProviderInvokeResult, *waiter) {
	command := resumeCommands[p.Operation]
	d.mu.Lock()
	s, changed := d.targetLocked()
	ready := s != nil && s.configured
	var w *waiter
	if ready && p.Sync {
		// request を送る前に置き、request の応答より先に届く stopped の event も取りこぼさない。
		w = d.waitStopLocked(s, false)
	}
	sel := d.selectionLocked()
	d.mu.Unlock()
	if changed {
		d.notifySelect(sel)
		d.showInfo(fmt.Sprintf("今のセッションが動いているので、止まっているセッション %s へ %s を送る", s.label(), command))
	}
	if !ready {
		return d.fail("デバッグを始めていない")
	}
	prev := d.clearExecution(s)
	go func() { //nolint:gosec // G118: ハンドラーの ctx は応答すると取り消されるので引き継がない
		ctx, cancel := context.WithTimeout(context.Background(), d.timeouts.request)
		defer cancel()
		if err := s.resume(ctx, command); err != nil {
			d.logf("%s: %v", command, err)
			if errors.Is(err, errDAPClosed) {
				// デバッグアダプターが終わった。知らせるのは後始末（sessionEnded）で、waiter もそこで結果を受け取る。
				return
			}
			d.dropStopWaiter(w)
			w.resolve(ext.ProviderInvokeResult{OK: false})
			d.restoreExecution(s, prev)
			d.showError(fmt.Sprintf("%s に失敗した: %v", command, err))
		}
	}()
	if w != nil {
		return ext.ProviderInvokeResult{}, w
	}
	return ok()
}
