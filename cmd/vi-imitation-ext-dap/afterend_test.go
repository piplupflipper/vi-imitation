//go:build linux

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/rpc"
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
// eof なら、アダプターは標準入力の終わりで終わる（debugpy と同じ）。でなければ、シグナルを受けるまで終わらないので、
// 拡張機能は timeouts.hurry（このときは 3 秒に延ばす）の後に強制終了する。その間に待ちの間の操作を確かめる。
func endingHost(t *testing.T, eof bool) (*host, *session) {
	t.Helper()
	if !eof {
		withHurry(t, 3*time.Second)
	}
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

// TestCleanupHurriedAfterDisconnect は、何も打たなくても、disconnect の応答を受けた後はアダプターへの接続を閉じ、
// 標準入力の終わりで終わるアダプター（debugpy の代役）の後始末を timeouts.stop まで待たないことを確かめる（#677）。
//
// req: FR-440, FR-284
func TestCleanupHurriedAfterDisconnect(t *testing.T) {
	h, _ := endingHost(t, true)
	begin := time.Now()
	h.waitEnded()
	if elapsed := time.Since(begin); elapsed >= h.d.timeouts.stop {
		t.Errorf("the cleanup took %v after the debuggee exited; want it before timeouts.stop (%v)", elapsed, h.d.timeouts.stop)
	}
	// 終了コードの知らせはすぐ上書きされるので、終わりの知らせに添える（PR #701 の再レビューの推奨 1）。
	h.waitMessage("デバッグを終了した（終了コード 0）")
}

// TestEndMessageWithoutExitCodeOnTerminate は、利用者が debug.terminate で止めたときは、終わりの知らせに終了コードを添えないことを
// 確かめる（debugpy は止めた対象の終了コードを 247 のような数で送るため。PR #701 の 3 回目のレビューの推奨 1）。
//
// req: FR-284
func TestEndMessageWithoutExitCodeOnTerminate(t *testing.T) {
	h := paneHost(t, nil, map[string]any{"exitCodeOnStop": 247}, nil)
	h.mustExec(cmdToggleBreakpoint, 5)
	h.waitSigns(bp2)
	h.mustExec(cmdStart, 0)
	h.waitOpen()
	h.mustExec(cmdStop, 0)
	h.waitMessage("デバッグ対象が終了した（終了コード 247）")
	if m := h.waitMessage("デバッグを終了した"); m.Text != "デバッグを終了した" {
		t.Errorf("end message after debug.terminate = %q, want no exit code", m.Text)
	}
	h.waitEnded()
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

// twoConfigHost は、構成が 2 つ（one と two。どちらも fake の launch の引数）あり、2 行目にブレークポイントを置いた本体の役を返す。
// ui が nil でなければ、設定の ui にする。
func twoConfigHost(t *testing.T, fake, ui map[string]any) *host {
	t.Helper()
	cfg := func(name string) map[string]any {
		return map[string]any{"name": name, "type": "fake", "request": "launch", "fake": fake}
	}
	s := map[string]any{
		"adapters":       map[string]any{"fake": fakeDef(transportStdio)},
		"configurations": map[string]any{"go": []any{cfg("one"), cfg("two")}},
	}
	if ui != nil {
		s["ui"] = ui
	}
	h := newHost(t, mustJSON(t, s))
	h.openFT(srcPath, "go")
	h.mustExec(cmdToggleBreakpoint, 2)
	h.waitSigns(bp2)
	return h
}

// pickFirst は、構成の一覧が開くのを待ち、先頭の構成を選ぶ。
func (h *host) pickFirst() {
	h.t.Helper()
	p := h.waitPane()
	h.selectItem(p.id, p.params.Component.Items[0].ID)
}

// noClose は、部品 view の view/close が wait の間に届かないことを確かめる。ほかの部品の view/close は読み捨てる。
func (h *host) noClose(view ext.ViewID, wait time.Duration, what string) {
	h.t.Helper()
	deadline := time.After(wait)
	for {
		select {
		case id := <-h.closes:
			if id == view {
				h.t.Fatalf("%s: view/close %d was sent", what, view)
			}
		case <-deadline:
			return
		}
	}
}

// waitClose は、部品 view の view/close が届くまで待つ。
func (h *host) waitClose(view ext.ViewID) {
	h.t.Helper()
	deadline := time.After(testTimeout)
	for {
		select {
		case id := <-h.closes:
			if id == view {
				return
			}
		case <-deadline:
			h.t.Fatalf("view/close %d did not arrive", view)
			return
		}
	}
}

// TestPaneKeptWhilePickingAfterCleanup は、ui.autoClose が真でも、後始末の間の debug.continue で出した構成の一覧を選んでいる間に
// 前のデバッグの後始末が終わったら、ペインを閉じず（選んだら次のデバッグがそのまま使う）、一覧をやめたら今までの規則で閉じることを
// 確かめる（#677。PR #701 のレビューの必須 1）。
//
// req: FR-440, FR-277
func TestPaneKeptWhilePickingAfterCleanup(t *testing.T) {
	withHurry(t, 3*time.Second)
	h := twoConfigHost(t, map[string]any{"lingerAfterDisconnect": true}, map[string]any{"autoOpen": true, "autoClose": true})
	h.mustExec(cmdStart, 0)
	h.pickFirst()
	pane := h.waitPane()
	h.waitOpen()

	// 一覧を選ぶ間に後始末が終わっても閉じない。選ぶと次のデバッグが始まる。
	h.mustExec(cmdContinue, 0)
	h.waitMessage("デバッグ対象が終了した（終了コード 0）")
	h.mustExec(cmdContinue, 0)
	picker := h.waitPane()
	h.waitEnded()
	h.noClose(pane.id, 300*time.Millisecond, "the cleanup ended while picking")
	h.selectItem(picker.id, picker.params.Component.Items[0].ID)
	h.waitOpen()
	h.noClose(pane.id, 100*time.Millisecond, "the next debugging started")

	// 一覧をやめたら、後始末が終わっているので閉じる。
	h.mustExec(cmdContinue, 0)
	h.waitMessage("デバッグ対象が終了した（終了コード 0）")
	h.mustExec(cmdContinue, 0)
	picker = h.waitPane()
	h.waitEnded()
	h.noClose(pane.id, 300*time.Millisecond, "the cleanup ended while picking (2)")
	h.closeView(picker.id)
	h.waitMessage("デバッグの開始を取り消した")
	h.waitClose(pane.id)
}

// TestContinueWhileEndingCancelledByRestartedSession は、後始末を待つ間に終わりかけのセッションが動き直したら（clearEnding）、
// 次のデバッグを始めないことを確かめる（#677。PR #701 のレビューの推奨 2）。
//
// req: FR-440
func TestContinueWhileEndingCancelledByRestartedSession(t *testing.T) {
	h := paneHost(t, nil, nil, nil)
	h.mustExec(cmdToggleBreakpoint, 5)
	h.waitSigns(bp2)
	h.mustExec(cmdStart, 0)
	s := h.waitSessions(1)[0]
	h.waitOpen()
	// exited の event を受けた代わりに、終わりかけにする（restart の後に exited を送るアダプター）。
	s.markEnding()
	h.mustExec(cmdContinue, 0)
	h.waitAfterEnd()
	// 動き直した（restart の後の initialized か stopped を受けた）代わりに、終わりかけを下ろす。
	s.clearEnding()
	h.waitMessage("デバッグ対象が動き直したので、次のデバッグを始めない")
	h.d.mu.Lock()
	waiting := h.d.afterEnd != nil
	h.d.mu.Unlock()
	if waiting {
		t.Error("the next debugging still waits after the session ran again")
	}
	h.stopAndWait()
	time.Sleep(300 * time.Millisecond)
	if n := len(h.sessionsNow()); n != 0 {
		t.Fatalf("sessions after the session ran again and ended = %d, want 0", n)
	}
}

// TestTerminateWhilePickingAfterExited は、exited だけを受けて terminated の来ないセッションの間に debug.continue で構成の一覧を出し、
// debug.terminate を打つと、一覧をやめ、前のセッションも今までどおり終わらせることを確かめる（#677。PR #701 のレビューの推奨 4）。
//
// req: FR-440, FR-282
func TestTerminateWhilePickingAfterExited(t *testing.T) {
	h := twoConfigHost(t, nil, nil)
	h.mustExec(cmdStart, 0)
	h.pickFirst()
	s := h.waitSessions(1)[0]
	h.waitOpen()
	// exited だけを受けた代わりに、終わりかけにする。
	s.markEnding()
	h.mustExec(cmdContinue, 0)
	h.waitPane()
	h.mustExec(cmdStop, 0)
	h.waitMessage("デバッグの開始を取り消した")
	h.waitEnded()
}

// procsWithArg は、コマンド行に arg を含むプロセスの pid を返す（デバッグ対象が置いていった sh を、書くファイルのパスで探す）。
func procsWithArg(arg string) []int {
	var out []int
	entries, _ := os.ReadDir("/proc")
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || gone(pid) {
			continue
		}
		cmdline, err := os.ReadFile(filepath.Join("/proc", e.Name(), "cmdline"))
		if err == nil && strings.Contains(string(cmdline), arg) {
			out = append(out, pid)
		}
	}
	return out
}

// waitLeft は、置いていった 2 つの子（コマンド行に書くファイルのパスの頭 out を含むプロセス）が揃うまで待ち、その pid を返す。
func waitLeft(t *testing.T, out string) []int {
	t.Helper()
	deadline := time.Now().Add(testTimeout)
	var got []int
	for time.Now().Before(deadline) {
		if got = procsWithArg(out); len(got) == 2 {
			return got
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("left children with %q = %v, want 2", out, got)
	return nil
}

// leftHost は、デバッグ対象が終わる前に、delay の後にファイルを書く子を 2 つ（片方は別のセッション）置いていく偽のアダプター
// （標準入力の終わりで終わる。debugpy の代役）で、2 行目で止まってから続けて終わらせた本体の役と、書くファイルのパスの頭を返す。
// 置いていった子は、終わったときに残っていれば止める。
func leftHost(t *testing.T, delay time.Duration) (*host, string) {
	t.Helper()
	out := filepath.Join(t.TempDir(), "left")
	h := paneHost(t, nil, map[string]any{
		"lingerAfterDisconnect": true, "exitOnEOF": true, "leaveChildren": out, "leaveDelayMs": delay.Milliseconds(),
	}, nil)
	t.Cleanup(func() {
		for _, pid := range procsWithArg(out) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	})
	h.mustExec(cmdToggleBreakpoint, 5)
	h.waitSigns(bp2)
	h.mustExec(cmdStart, 0)
	h.waitOpen()
	h.mustExec(cmdContinue, 0)
	h.waitMessage("デバッグ対象が終了した（終了コード 0）")
	return h, out
}

// TestLeftChildrenKeptUntilStopTimeout は、何も打たずに後始末を早めて終えても、デバッグ対象が置いていった子孫を、
// #677 の前にアダプターが終わっていた時点（disconnect の応答から timeouts.stop の後）まで止めないことを確かめる
// （PR #701 の再レビューの必須 1）。timeouts.stop より短い仕事は終わり（ファイルを書く）、長い仕事はその時点で止まる。
//
// req: FR-284, FR-440
func TestLeftChildrenKeptUntilStopTimeout(t *testing.T) {
	t.Run("short", func(t *testing.T) {
		h, out := leftHost(t, time.Second)
		pids := waitLeft(t, out)
		h.waitEnded()
		for _, suffix := range []string{"-same", "-new"} {
			deadline := time.Now().Add(testTimeout)
			for {
				if _, err := os.Stat(out + suffix); err == nil {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("the left child did not write %s", filepath.Base(out+suffix))
				}
				time.Sleep(20 * time.Millisecond)
			}
		}
		for _, pid := range pids {
			waitGone(t, "left child", pid)
		}
	})
	t.Run("long", func(t *testing.T) {
		h, out := leftHost(t, 4*time.Second)
		pids := waitLeft(t, out)
		begin := time.Now()
		h.waitEnded()
		if elapsed := time.Since(begin); elapsed >= h.d.timeouts.stop {
			t.Errorf("the cleanup took %v; want it before timeouts.stop (%v)", elapsed, h.d.timeouts.stop)
		}
		// 後始末が終わった時点では、置いていった子はまだ動いている。
		for _, pid := range pids {
			if gone(pid) {
				t.Errorf("the left child (pid %d) was stopped when the adapter ended; want it kept until timeouts.stop", pid)
			}
		}
		// timeouts.stop の後に止まる。
		for _, pid := range pids {
			waitGone(t, "left child", pid)
		}
		if since := time.Since(begin); since < h.d.timeouts.stop-300*time.Millisecond {
			t.Errorf("the left children were stopped %v after the debuggee exited; want about timeouts.stop (%v)", since, h.d.timeouts.stop)
		}
		for _, suffix := range []string{"-same", "-new"} {
			if _, err := os.Stat(out + suffix); err == nil {
				t.Errorf("the left child wrote %s; want it stopped at timeouts.stop", filepath.Base(out+suffix))
			}
		}
	})
}

// TestAdapterExitWithLeftChildren は、アダプターが子を残して自分で終わったときの、接続の閉じ方を確かめる（#781）。
// 子が標準出力を引き継いでいなければ、見張りが子を残していても EOF に着き、終わりをすぐ知らせる。見張りの標準入出力は、
// 番号を空けずに /dev/null へ付け替わっている。子が引き継いでいれば EOF に着かないので、eofGrace で打ち切る。
//
// req: FR-284
func TestAdapterExitWithLeftChildren(t *testing.T) {
	// run は、子を残して終わるアダプターを動かし、続けてから終わりの知らせが届くまでの時間と、接続が終わった理由を返す。
	run := func(t *testing.T, inherit bool) (time.Duration, error) {
		t.Helper()
		out := filepath.Join(t.TempDir(), "left")
		h := paneHost(t, nil, map[string]any{
			"exitAtEnd": true, "leaveChildren": out, "leaveDelayMs": 60000, "leaveStdout": inherit,
		}, nil)
		t.Cleanup(func() {
			for _, pid := range procsWithArg(out) {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		})
		h.mustExec(cmdToggleBreakpoint, 5)
		h.waitSigns(bp2)
		h.mustExec(cmdStart, 0)
		h.waitOpen()
		s := h.waitSessions(1)[0]
		begin := time.Now()
		h.mustExec(cmdContinue, 0)
		h.waitMessage("デバッグを終了した（終了コード 0）")
		elapsed := time.Since(begin)
		// 終わりを知らせた時点では、見張りは子を残して動いている（止めるのは timeouts.stop の後）。
		guard := s.getProc()
		for fd := range 3 {
			to, err := os.Readlink(fmt.Sprintf("/proc/%d/fd/%d", guard.cmd.Process.Pid, fd))
			if guard.guardExited() {
				break // 遅い環境で、確かめる前に timeouts.stop が過ぎた
			}
			if err != nil || to != os.DevNull {
				t.Errorf("fd %d of the guard = %q (%v), want %s", fd, to, err, os.DevNull)
			}
		}
		c := s.getConn()
		c.mu.Lock()
		defer c.mu.Unlock()
		return elapsed, c.err
	}
	t.Run("closed", func(t *testing.T) {
		// 遅い環境でも落ちないよう、3 回のうち 1 回でも短ければよいことにする。手放していなければ、どの回も eofGrace より長い。
		var took []time.Duration
		for range 3 {
			elapsed, err := run(t, false)
			if elapsed < eofGrace/2 {
				if !errors.Is(err, io.EOF) {
					t.Errorf("the connection ended with %v, want EOF", err)
				}
				return
			}
			took = append(took, elapsed)
		}
		t.Errorf("the end was shown after %v; want it well before eofGrace (%v)", took, eofGrace)
	})
	t.Run("inherited", func(t *testing.T) {
		elapsed, err := run(t, true)
		if elapsed < eofGrace || errors.Is(err, io.EOF) {
			t.Errorf("the end was shown after %v with %v; want the wait cut at eofGrace (%v) without EOF", elapsed, err, eofGrace)
		}
	})
}

// TestLeftChildrenStoppedOnNextStart は、置いていった子孫が残っている間に debug.continue で次のデバッグを始めると、
// 子孫をその時点で止め、次のデバッグを始めることを確かめる（#677。次のデバッグとポートやファイルを取り合わないため）。
//
// req: FR-440
func TestLeftChildrenStoppedOnNextStart(t *testing.T) {
	h, out := leftHost(t, 4*time.Second)
	pids := waitLeft(t, out)
	h.waitEnded()
	h.drainOpens()
	begin := time.Now()
	h.mustExec(cmdContinue, 0)
	for _, pid := range pids {
		waitGone(t, "left child", pid)
	}
	if since := time.Since(begin); since >= h.d.timeouts.stop {
		t.Errorf("the left children were stopped %v after debug.continue; want them stopped at once", since)
	}
	h.waitOpen()
	h.stopAndWait()
}

// TestLeftChildrenExtensionKilled は、置いていった子孫を残している間に拡張機能が SIGKILL で終わっても、
// 見張りが子孫を止めて残さないことを確かめる（#677。Pdeathsig の SIGTERM）。
//
// req: FR-31
func TestLeftChildrenExtensionKilled(t *testing.T) {
	h := newHostState(t)
	cmd := exec.Command(extBinary)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "left")
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = h.conn.Close()
		_ = cmd.Wait()
		for _, pid := range procsWithArg(out) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	})
	h.conn = rpc.NewConn(stdout, stdin, rpc.HandlerFuncs{Notification: h.notification, Request: h.request})
	h.initialize(fakeSettings(t, nil, map[string]any{
		"lingerAfterDisconnect": true, "exitOnEOF": true, "leaveChildren": out, "leaveDelayMs": 60000,
	}))
	h.open(1, srcPath, srcText)
	h.mustExec(cmdToggleBreakpoint, 2)
	h.mustExec(cmdStart, 0)
	h.waitSigns(bp2, exec2)
	h.mustExec(cmdContinue, 0)
	pids := waitLeft(t, out)
	// アダプターが終わり、見張りが子孫を残している間に、拡張機能のプロセスグループへ SIGKILL を送る。
	waitFakePIDs(t, cmd.Process.Pid, 0)
	if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	for _, pid := range pids {
		waitGone(t, "left child", pid)
	}
}

// TestCleanupWaitsWithoutDisconnectReply は、disconnect の応答が来ないときは後始末を早めず、応答の期限（timeouts.stop）の後も、
// 今までどおりアダプターの終わりを timeouts.stop まで待つことを確かめる（#677。PR #701 の再レビューの推奨 3。
// アダプターがデバッグ対象を切り離す前に接続を閉じないため）。
//
// req: FR-284
func TestCleanupWaitsWithoutDisconnectReply(t *testing.T) {
	h := paneHost(t, nil, map[string]any{"noDisconnectReply": true, "exitOnEOF": true}, nil)
	h.mustExec(cmdToggleBreakpoint, 5)
	h.waitSigns(bp2)
	h.mustExec(cmdStart, 0)
	h.waitOpen()
	h.mustExec(cmdContinue, 0)
	h.waitMessage("デバッグ対象が終了した（終了コード 0）")
	begin := time.Now()
	h.waitEnded()
	if elapsed, want := time.Since(begin), 2*h.d.timeouts.stop-300*time.Millisecond; elapsed < want {
		t.Errorf("the cleanup took %v without a disconnect reply; want at least %v (the reply and the adapter waited for timeouts.stop each)", elapsed, want)
	}
}
