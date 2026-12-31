//go:build linux

package main

import (
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
)

// この節は、止まった位置を出し終える前に続行かステップ実行を打ったときと、続行かステップ実行に失敗したときの、実行位置の印のテストである
// （#1127）。

// resumeWhileStopping は、op を打った後、op の request を送る前に、止まった位置（3 行目）を出し終えた本体の役と、そのセッションを返す。
//
// 停止は、threadId の無い stopped で作る。拡張機能は、止まった位置を出す前と、op の request を送る前に、threads でスレッドを問い合わせるので、
// 2 つの threads をアダプターに保留させ、停止の分だけに応答させる。op の分は保留したままなので、呼び出し元が setThreads で応答させる。
// デバッグ対象は、動き出した後は止まらない。
func resumeWhileStopping(t *testing.T, op ext.Operation) (*host, *session) {
	t.Helper()
	h, s := stoppedHost(t, map[string]any{"noThreadId": true, "stopDelayMs": 600_000})
	h.adapterCall(s, "setThreads", map[string]any{"mode": "hold"})
	h.mustExec(ext.OpDebugPause, 0)
	h.waitHeldThreads(s, 1)
	h.mustExec(op, 0)
	h.waitHeldThreads(s, 2)
	h.adapterCall(s, "setThreads", map[string]any{"mode": "hold", "release": 1})
	h.waitMessage("停止した（pause）: " + srcPath + ":3")
	h.waitExec(exec2)
	return h, s
}

// waitHeldThreads は、偽のアダプターが保留している threads（setThreads の hold）が n 件になるまで待つ。
func (h *host) waitHeldThreads(s *session, n int) {
	h.t.Helper()
	var res struct {
		Count int `json:"count"`
	}
	for deadline := time.Now().Add(testTimeout); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		if err := s.getConn().call(h.ctx(), "heldThreads", nil, &res); err != nil {
			h.t.Fatalf("heldThreads: %v", err)
		}
		if res.Count == n {
			return
		}
	}
	h.t.Fatalf("held threads = %d, want %d", res.Count, n)
}

// execState は、s が止まっているかと、実行位置（無ければゼロ値）を返す。
func (h *host) execState(s *session) (halted bool, exec execPoint) {
	h.d.mu.Lock()
	defer h.d.mu.Unlock()
	if s.exec != nil {
		exec = *s.exec
	}
	return s.stopState.halted, exec
}

// TestResumeWhileStopping は、続行かステップ実行を打った後、request を送る前に、止まった位置を出し終えても、動き出したら実行位置の印を
// 消すことを確かめる。
//
// req: FR-31
func TestResumeWhileStopping(t *testing.T) {
	for op, command := range resumeCommands {
		t.Run(command, func(t *testing.T) {
			h, s := resumeWhileStopping(t, op)
			h.adapterCall(s, "setThreads", map[string]any{})
			// アダプターが request を受けた時点で、拡張機能は、動いていることを記録し終えている。
			h.waitOutput(command + " thread=1")
			if halted, exec := h.execState(s); halted || exec != (execPoint{}) {
				t.Fatalf("after %s: halted = %v, exec = %+v, want running without an execution point", command, halted, exec)
			}
			h.waitSigns(bp2, bp5)
			h.stopAndWait()
		})
	}
}

// TestResumeFailureKeepsStop は、続行かステップ実行に失敗したら、止まった位置の印と、スレッドの選択を、打つ前のままにすることを確かめる。
//
// req: FR-31
func TestResumeFailureKeepsStop(t *testing.T) {
	check := func(t *testing.T, h *host, s *session, thread int) {
		t.Helper()
		if halted, exec := h.execState(s); !halted || exec != (execPoint{path: srcPath, line: 2}) {
			t.Errorf("halted = %v, exec = %+v, want stopped at line 2", halted, exec)
		}
		if sel := h.d.currentSelection(); sel.session != s || sel.thread != thread {
			t.Errorf("selection = %+v, want thread %d", sel, thread)
		}
		h.stopAndWait()
	}
	// アダプターが request を断る（選んだスレッドは続けられない）。消した印を戻す。
	t.Run("refused", func(t *testing.T) {
		h, s := stoppedHost(t, map[string]any{"anyThread": false})
		h.pickWorker(s)
		h.mustExec(cmdNext, 0)
		h.waitMessage("next に失敗した")
		h.waitSigns(bp2, bp5)
		h.waitSigns(bp2, bp5, exec2)
		check(t, h, s, 2)
	})
	// request を送る前に、スレッドの問い合わせに失敗する。その前に出し終えた印を残す。
	t.Run("whileStopping", func(t *testing.T) {
		h, s := resumeWhileStopping(t, cmdContinue)
		h.adapterCall(s, "setThreads", map[string]any{"mode": "fail"})
		h.waitMessage("continue に失敗した")
		check(t, h, s, 1)
	})
}
