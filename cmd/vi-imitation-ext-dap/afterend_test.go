package main

import (
	"context"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
)

// waitProgress は、後始末を待つ間の進み具合（afterEndToken）のうち、種類が kind のものが届くまで待つ。
// 終わり（ProgressEnd）なら、失敗の印が failed と違えば失敗にする。
func (h *host) waitProgress(kind ext.ProgressKind, failed bool) {
	h.t.Helper()
	deadline := time.After(testTimeout)
	for {
		select {
		case p := <-h.progress:
			if p.Token != afterEndToken || p.Kind != kind {
				continue
			}
			if kind == ext.ProgressEnd && p.Failed != failed {
				h.t.Fatalf("progress/report end failed = %v, want %v", p.Failed, failed)
			}
			return
		case <-deadline:
			h.t.Fatalf("progress/report %s did not arrive", kind)
			return
		}
	}
}

// noProgress は、後始末を待つ間の進み具合が届いていないことを確かめる。
func (h *host) noProgress(what string) {
	h.t.Helper()
	for {
		select {
		case p := <-h.progress:
			if p.Token == afterEndToken {
				h.t.Errorf("%s: progress/report %+v was sent; want none for a short wait", what, p)
			}
		default:
			return
		}
	}
}

// endingHost は、debugpy 1.8.22 のように disconnect に応答した後も自分では終わらないアダプターで、2 行目で止まってから
// 続けてデバッグ対象を終わらせ、後始末を待っている間の本体の役と、そのセッションを返す。
// eof なら、アダプターは標準入力の終わりで終わる（debugpy と同じ）。でなければ、シグナルを受けるまで終わらない。
func endingHost(t *testing.T, eof bool) (*host, *session) {
	t.Helper()
	h := paneHost(t, nil, map[string]any{"lingerAfterDisconnect": true, "exitOnEOF": eof}, nil)
	// 2 行目だけで止まり、続けると終わる。
	h.mustExec(cmdToggleBreakpoint, 5)
	h.waitSigns(bp2)
	h.mustExec(cmdStart, 0)
	old := h.waitSessions(1)[0]
	h.waitOpen()
	h.mustExec(cmdContinue, 0)
	h.waitMessage("デバッグ対象が終了した（終了コード 0）")
	if !old.ending.Load() {
		t.Fatal("the session is not ending after the debuggee exited")
	}
	return h, old
}

// sessionsNow は、今のセッションの列の複製である。
func (h *host) sessionsNow() []*session {
	h.d.mu.Lock()
	defer h.d.mu.Unlock()
	return append([]*session(nil), h.d.sessions...)
}

// waitAfterEnd は、後始末を待つ次のデバッグ（afterEnd）が置かれるまで待つ。
func (h *host) waitAfterEnd() {
	h.t.Helper()
	deadline := time.Now().Add(testTimeout)
	for time.Now().Before(deadline) {
		h.d.mu.Lock()
		waiting := h.d.afterEnd != nil
		h.d.mu.Unlock()
		if waiting {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	h.t.Fatal("the next debugging did not start waiting for the cleanup")
}

// TestContinueWhileEndingStartsAfterCleanup は、デバッグ対象が終わってからアダプターの後始末が終わるまでの間に
// debug.continue を打つと、後始末を早めて（接続を閉じ、アダプターは標準入力の終わりで終わる）、timeouts.stop を待たずに
// 次のデバッグを 1 回で始めることを確かめる（#677）。待ちが短いので進み具合は出さない。
//
// req: FR-440
func TestContinueWhileEndingStartsAfterCleanup(t *testing.T) {
	h, old := endingHost(t, true)
	h.drainOpens()
	begin := time.Now()
	h.mustExec(cmdContinue, 0)
	h.waitOpen()
	if elapsed := time.Since(begin); elapsed >= h.d.timeouts.stop {
		t.Errorf("the next debugging stopped %v after debug.continue; want it before timeouts.stop (%v)", elapsed, h.d.timeouts.stop)
	}
	ss := h.sessionsNow()
	if len(ss) != 1 || ss[0] == old || ss[0].id != old.id+1 {
		t.Fatalf("sessions after the cleanup = %d; want exactly one new session", len(ss))
	}
	h.noProgress("a cleanup hurried by closing the input")
	h.stopAndWait()
}

// TestContinueWhileEndingKillsLingeringAdapter は、接続を閉じても終わらないアダプターは、hurryWait の後に強制終了して
// 次のデバッグを始めること、待つ間は進み具合を出すこと、もう一度打っても重ねて始めないことを確かめる（#677）。
//
// req: FR-440
func TestContinueWhileEndingKillsLingeringAdapter(t *testing.T) {
	h, old := endingHost(t, false)
	h.drainOpens()
	h.mustExec(cmdContinue, 0)
	h.waitAfterEnd()
	h.mustExec(cmdContinue, 0)
	h.waitMessage("前のデバッグの後始末を待っている")
	h.waitProgress(ext.ProgressBegin, false)
	if ss := h.sessionsNow(); len(ss) != 1 || ss[0] != old {
		t.Fatalf("sessions while waiting = %d, want only the ending one", len(ss))
	}
	h.waitProgress(ext.ProgressEnd, false)
	h.waitOpen()
	ss := h.sessionsNow()
	if len(ss) != 1 || ss[0] == old || ss[0].id != old.id+1 {
		t.Fatalf("sessions after the cleanup = %d; want exactly one new session", len(ss))
	}
	h.stopAndWait()
}

// TestContinueWhileEndingCancelledByTerminate は、後始末を待つ間に debug.terminate を打つと、次のデバッグを始めないことを確かめる（#677）。
//
// req: FR-440
func TestContinueWhileEndingCancelledByTerminate(t *testing.T) {
	h, _ := endingHost(t, false)
	h.mustExec(cmdContinue, 0)
	h.waitAfterEnd()
	h.mustExec(cmdStop, 0)
	h.waitMessage("次のデバッグの開始をやめた")
	h.waitEnded()
	time.Sleep(300 * time.Millisecond)
	if n := len(h.sessionsNow()); n != 0 {
		t.Fatalf("sessions after the cancelled wait = %d, want 0", n)
	}
}

// TestContinueWhileEndingReplay は、再生中（sync）に後始末を待つ間の debug.continue が、後始末の後に前回の構成で始め、
// 始めたデバッグ対象が最初に止まるまで応答を遅らせることを確かめる（#677。FR-19）。
//
// req: FR-440, FR-19
func TestContinueWhileEndingReplay(t *testing.T) {
	h, old := endingHost(t, true)
	h.drainOpens()
	res := h.replay(cmdContinue, 0)
	if !res.OK || res.Open == nil || res.Open.Position == nil {
		t.Fatalf("replayed debug.continue = %+v; want the first stop of the next debugging", res)
	}
	h.noOpen("replayed debug.continue while ending")
	if ss := h.sessionsNow(); len(ss) != 1 || ss[0] == old {
		t.Fatalf("sessions after the replay = %d; want one new session", len(ss))
	}
	h.stopAndWait()
}

// TestContinueWhileEndingReplayInterrupted は、再生中に後始末を待つ間に本体が待つのをやめる（<C-c> の $/cancel）と、
// 次のデバッグを始めないことを確かめる（#677）。
//
// req: FR-440
func TestContinueWhileEndingReplayInterrupted(t *testing.T) {
	h, _ := endingHost(t, false)
	ctx, cancel := context.WithCancel(h.ctx())
	defer cancel()
	h.mu.Lock()
	v := h.versions[1]
	h.mu.Unlock()
	done := make(chan error, 1)
	go func() {
		p := ext.ProviderInvokeParams{Operation: cmdContinue, Buffer: 1, Version: v, Sync: true}
		var res ext.ProviderInvokeResult
		done <- h.conn.Call(ctx, ext.MethodProviderInvoke, p, &res)
	}()
	h.waitAfterEnd()
	cancel()
	if err := <-done; err == nil {
		t.Error("the cancelled replay returned no error")
	}
	h.waitMessage("次のデバッグの開始をやめた")
	h.waitEnded()
	time.Sleep(300 * time.Millisecond)
	if n := len(h.sessionsNow()); n != 0 {
		t.Fatalf("sessions after the interrupted wait = %d, want 0", n)
	}
}
