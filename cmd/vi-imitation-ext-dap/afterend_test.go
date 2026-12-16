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

// endingHost は、debugpy 1.8.22 のように disconnect に応答した後も自分では終わらないアダプターで、2 行目で止まってから
// 続けてデバッグ対象を終わらせ、後始末（timeouts.stop の後の強制終了）を待っている間の本体の役と、そのセッションを返す。
func endingHost(t *testing.T) (*host, *session) {
	t.Helper()
	h := paneHost(t, nil, map[string]any{"lingerAfterDisconnect": true}, nil)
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

// TestContinueWhileEndingStartsAfterCleanup は、デバッグ対象が終わってからアダプターの後始末が終わるまでの間に
// debug.continue を打つと、後始末の終わりを待って次のデバッグを 1 回で始めることを確かめる（#677）。
// 待つ間は進み具合を出し、もう一度打っても重ねて始めない。
//
// req: FR-440
func TestContinueWhileEndingStartsAfterCleanup(t *testing.T) {
	h, old := endingHost(t)
	h.drainOpens()
	h.mustExec(cmdContinue, 0)
	h.waitProgress(ext.ProgressBegin, false)
	h.mustExec(cmdContinue, 0)
	h.waitMessage("前のデバッグの後始末を待っている")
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
	h, _ := endingHost(t)
	h.mustExec(cmdContinue, 0)
	h.waitProgress(ext.ProgressBegin, false)
	h.mustExec(cmdStop, 0)
	h.waitProgress(ext.ProgressEnd, true)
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
	h, old := endingHost(t)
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
	h, _ := endingHost(t)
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
	h.waitProgress(ext.ProgressBegin, false)
	cancel()
	if err := <-done; err == nil {
		t.Error("the cancelled replay returned no error")
	}
	h.waitProgress(ext.ProgressEnd, true)
	h.waitEnded()
	time.Sleep(300 * time.Millisecond)
	if n := len(h.sessionsNow()); n != 0 {
		t.Fatalf("sessions after the interrupted wait = %d, want 0", n)
	}
}
