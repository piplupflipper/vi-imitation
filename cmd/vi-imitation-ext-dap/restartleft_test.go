//go:build linux

package main

import (
	"io"
	"strings"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
)

// この節は、アダプターの restart の request で始め直した後に、デバッグ対象が置いていった子孫を止める時点のテストである（#1154。
// 基本設計 6.4 の「デバッグ対象が残した子孫」）。
//
// 子孫を残したことは、時間を測らずに、見張りが debugger.lingering にあることで見る（wantLingering）。アダプターの終わりを待つ期限は
// 1 時間（tcpHost）なので、子孫が止まれば、期限のほかの理由で止めたことになる。

// restartDef は、restart に対応するテスト用のアダプターを、拡張機能が起動するつなぎ方 transport で使う adapters の項目である。
func restartDef(transport string) map[string]any {
	switch transport {
	case transportServerPort:
		return fakeDef(transport, "-restart", "-listen", "127.0.0.1:${port}")
	case transportClientSocket:
		return fakeDef(transport, "-restart", "-client-addr", clientAddrPlaceholder)
	}
	return fakeDef(transport, "-restart")
}

// restartByRequest は、restart の request で始め直し、次に 2 行目で止まるまで待つ。
func (h *host) restartByRequest() {
	h.t.Helper()
	h.mustExec(ext.OpDebugRestart, 0)
	h.waitSigns(bp2)
	h.waitSigns(bp2, exec2)
	h.waitMessage("デバッグを始め直した")
}

// wantLingering は、後始末の終わった s の見張りを、置いていった子 pids を期限まで残すものとして持っていることを確かめる。
// 見張りは、アダプターの終わりを後始末へ知らせる前に lingering に置くので、後始末の後なら、時間に依らずに決まる。
func (h *host) wantLingering(s *session, pids []int) {
	h.t.Helper()
	h.d.mu.Lock()
	_, ok := h.d.lingering[s.getProc()]
	h.d.mu.Unlock()
	if !ok {
		h.t.Fatal("the left children were stopped when the adapter ended, want them kept until timeouts.stop")
	}
	checkLeft(h.t, pids, true)
}

// TestRestartByRequestLeftChildren は、restart の request で始め直した後の実行でも、デバッグ対象が置いていった子孫を、アダプターと一緒には
// 止めずに残し、次のデバッグを始めた時点で止めることを、アダプターを起動するつなぎ方ごとに確かめる。
//
// req: FR-284
func TestRestartByRequestLeftChildren(t *testing.T) {
	for _, tr := range startTransports {
		t.Run(tr.transport, func(t *testing.T) {
			fake := map[string]any{}
			leaving(t, fake)
			h := tcpHost(t, restartDef(tr.transport), "launch", map[string]any{"fake": fake})
			h.mustExec(cmdStart, 0)
			h.waitSigns(bp2, exec2)
			s := h.waitSessions(1)[0]
			h.restartByRequest()
			h.mustExec(cmdContinue, 0)
			pids := h.waitLeftPIDs()
			h.waitEnded()
			h.wantLingering(s, pids)

			h.mustExec(cmdStart, 0)
			checkLeft(t, pids, false)
			h.waitSigns(bp2, exec2)
		})
	}
}

// TestRestartByRequestLeftChildrenDeadline は、restart の request で始め直した後の実行が置いていった子孫が、何もしなくても、
// disconnect の応答から timeouts.stop の後に止まることを確かめる。
//
// req: FR-284
func TestRestartByRequestLeftChildrenDeadline(t *testing.T) {
	fake := map[string]any{}
	leaving(t, fake)
	h := tcpHost(t, restartDef(transportServerPort), "launch", map[string]any{"fake": fake})
	h.d.timeouts.stop = 2 * time.Second
	h.mustExec(cmdStart, 0)
	h.waitSigns(bp2, exec2)
	s := h.waitSessions(1)[0]
	h.restartByRequest()
	h.mustExec(cmdContinue, 0)
	pids := h.waitLeftPIDs()
	h.waitEnded()
	checkLeft(t, pids, false)
	replied := s.disconnectedAt.Load()
	if replied == 0 {
		t.Fatal("no response to disconnect was recorded")
	}
	// 止まった時点より後に測るので、遅い環境でも、早く止めたときだけ期限を下回る。100 ミリ秒は、時計の誤差の分である。
	if kept := time.Since(time.Unix(0, replied)); kept < h.d.timeouts.stop-100*time.Millisecond {
		t.Errorf("the left children were stopped %v after the response to disconnect, want %v", kept, h.d.timeouts.stop)
	}
	guardState(t, s)
}

// TestRestartByRequestTwiceLeftChildren は、restart の request で続けて始め直し、始め直すたびに前の実行が子を置いていっても、
// デバッグを終えた後、次のデバッグを始めるか、拡張機能が終わると、どの実行の子もその時点で止まることを確かめる。
//
// req: FR-284
func TestRestartByRequestTwiceLeftChildren(t *testing.T) {
	for name, next := range map[string]func(h *host){
		"start":    func(h *host) { h.mustExec(cmdStart, 0) },
		"shutdown": func(h *host) { h.shutdown() },
	} {
		t.Run(name, func(t *testing.T) {
			fake := map[string]any{"leaveOnRestart": true}
			leaving(t, fake)
			h := tcpHost(t, restartDef(transportServerPort), "launch", map[string]any{"fake": fake})
			h.mustExec(cmdStart, 0)
			h.waitSigns(bp2, exec2)
			s := h.waitSessions(1)[0]
			var pids []int
			for range 2 {
				h.restartByRequest()
				pids = append(pids, h.waitLeftPIDs()...)
			}
			h.stopAndWait()
			h.wantLingering(s, pids)
			next(h)
			checkLeft(t, pids, false)
		})
	}
}

// TestRestartWhileEndingStopsLeftChildren は、終わりかけのセッションを始め直すと、restart に対応するアダプターでも、restart を送らずに終えて
// から始めることと、置いていった子孫を残さない（noLinger を立てる）ことを確かめる。そのセッションに、次の実行は無いためである。
// アダプターが disconnect に応答しないので、始め直す時点で、後始末は終わっていない。
//
// req: FR-284
func TestRestartWhileEndingStopsLeftChildren(t *testing.T) {
	for name, end := range map[string]ext.Operation{
		"terminated": cmdContinue, // デバッグ対象が自分で終わった
		"stopping":   cmdStop,     // 利用者が終わらせた
	} {
		t.Run(name, func(t *testing.T) {
			h := tcpHost(t, restartDef(transportStdio), "launch", map[string]any{"fake": map[string]any{"noDisconnectReply": true}})
			h.mustExec(cmdStart, 0)
			h.waitSigns(bp2, exec2)
			s := h.waitSessions(1)[0]
			h.mustExec(end, 0)
			h.waitOutput("disconnect ignored")
			if s.noLinger.Load() {
				t.Fatal("noLinger is set before the restart")
			}
			h.mustExec(ext.OpDebugRestart, 0)
			if !s.noLinger.Load() {
				t.Error("noLinger is not set by restarting an ending session")
			}
			h.d.mu.Lock()
			pending := h.d.restartPending
			h.d.mu.Unlock()
			if !pending {
				t.Error("the ending session was restarted by a request, want the next session started after it ends")
			}
		})
	}
}

// TestAcceptsRestart は、restart の request で始め直せるかを、アダプターの対応、セッションの終わりかけ、アダプターのプロセスの終わり、
// 接続の終わりで決めることを確かめる。
//
// req: FR-286
func TestAcceptsRestart(t *testing.T) {
	for _, tc := range []struct {
		name string
		set  func(s *session)
		want bool
	}{
		{"running", func(*session) {}, true},
		{"not supported", func(s *session) { s.caps.Store(&capabilities{}) }, false},
		{"not initialized", func(s *session) { s.caps.Store(nil) }, false},
		{"exited or terminated event", func(s *session) { s.markEnding() }, false},
		{"restarted after the exited event", func(s *session) { s.markEnding(); s.clearEnding() }, true},
		{"stopping", func(s *session) { s.stopping.Store(true) }, false},
		{"adapter exited", func(s *session) { s.markProcDone() }, false},
		{"connection closed", func(s *session) { s.conn.close() }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, w := io.Pipe()
			defer w.Close() //nolint:errcheck // テストの終わりに閉じるだけ
			s := newSession(newDebugger(), &runSpec{})
			s.caps.Store(&capabilities{SupportsRestartRequest: true})
			s.conn = newDAPConn(r, io.Discard, r, nil, nil)
			tc.set(s)
			if got := s.acceptsRestart(); got != tc.want {
				t.Errorf("acceptsRestart = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestRestartAfterAdapterExit は、アダプターのプロセスが終わった後、終わりの知らせの前に始め直すと、終わったアダプターへ restart を
// 送らずに、次のデバッグを始めることを確かめる。
//
// 置いていった子孫がアダプターの標準出力（DAP の接続）を引き継ぐので、セッションは、接続の終わりを eofGrace まで待って残る。その間に
// 始め直す。遅い環境で、始め直す前にセッションが終わっていれば、前回の構成で始めるので、同じく次のデバッグが始まる。
//
//   - firstRun: 一度も始め直していない実行のデバッグ対象が終わり、アダプターも自分で終わった
//   - afterRestart: restart の request で始め直した後の実行で、同じく終わった
//   - crashed: 始め直した後の実行で、アダプターが terminated を送らずに終わった
//
// req: FR-94, FR-286
func TestRestartAfterAdapterExit(t *testing.T) {
	for _, tc := range []struct {
		name    string
		fake    map[string]any
		restart bool
		end     ext.Operation
	}{
		{"firstRun", map[string]any{"exitAtEnd": true}, false, cmdContinue},
		{"afterRestart", map[string]any{"exitAtEnd": true}, true, cmdContinue},
		{"crashed", map[string]any{"leaveOnRestart": true, "crashOn": "next"}, true, cmdNext},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.fake["leaveStdout"] = true
			leaving(t, tc.fake)
			h := tcpHost(t, restartDef(transportStdio), "launch", map[string]any{"fake": tc.fake})
			h.mustExec(cmdStart, 0)
			h.waitSigns(bp2, exec2)
			s := h.waitSessions(1)[0]
			if tc.restart {
				h.restartByRequest()
			}
			h.mustExec(tc.end, 0)
			pids := h.waitLeftPIDs()
			h.waitSigns(bp2)
			h.waitState("the exit of the adapter", s.exited)

			h.mustExec(ext.OpDebugRestart, 0)
			h.waitNextSession(s)
			checkLeft(t, pids, false)
		})
	}
}

// waitNextSession は、s の次のセッションが始まり、2 行目で止まるまで待つ。restart の失敗が知らされたら失敗にする。
func (h *host) waitNextSession(s *session) {
	h.t.Helper()
	for deadline := time.Now().Add(testTimeout); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		for len(h.msgs) > 0 {
			if m := <-h.msgs; strings.Contains(m.Text, "restart に失敗した") {
				h.t.Fatalf("message/show %q, want the next session started", m.Text)
			}
		}
		if ss := h.sessionsNow(); len(ss) == 1 && ss[0] != s {
			if halted, exec := h.execState(ss[0]); halted && exec.line == 2 && exec.path != "" {
				return
			}
		}
	}
	h.t.Fatal("the next session did not stop")
}

// TestRestartRightAfterEnd は、デバッグ対象が自分で終わった直後と、debug.terminate の直後に始め直すと、restart に対応するアダプターでも、
// 次のデバッグが始まることを確かめる。
//
// req: FR-94, FR-286
func TestRestartRightAfterEnd(t *testing.T) {
	for _, tr := range startTransports {
		for name, end := range map[string]func(h *host){
			"exited":     func(h *host) { h.mustExec(cmdContinue, 0); h.waitMessage("デバッグ対象が終了した") },
			"terminated": func(h *host) { h.mustExec(cmdStop, 0) },
		} {
			t.Run(tr.transport+"/"+name, func(t *testing.T) {
				h := tcpHost(t, restartDef(tr.transport), "launch", nil)
				h.mustExec(cmdStart, 0)
				h.waitSigns(bp2, exec2)
				s := h.waitSessions(1)[0]
				end(h)
				h.mustExec(ext.OpDebugRestart, 0)
				h.waitNextSession(s)
			})
		}
	}
}

// TestRestartByRequestStopsPreviousRun は、restart の request で始め直すと、前の実行の子のセッション（アダプターを別に起動したもの）が
// 置いていった子孫を、残さずに止めることを確かめる。
//
//   - ended: 始め直す前に終わっていた子のセッションの分は、始め直した時点で止める
//   - running: 始め直した後に終わった子のセッションの分は、そのアダプターが終わった時点で止める
//
// req: FR-284
func TestRestartByRequestStopsPreviousRun(t *testing.T) {
	start := func(t *testing.T) (*host, *session) {
		t.Helper()
		fake := map[string]any{}
		leaving(t, fake)
		h := tcpHost(t, restartDef(transportStdio), "launch", map[string]any{"fake": map[string]any{
			"startDebugging": true, "childConfig": map[string]any{"type": "fake", "name": "child", "fake": fake},
		}})
		h.mustExec(cmdStart, 0)
		h.waitSigns(bp2, exec2)
		return h, h.waitSessions(2)[1]
	}
	t.Run("ended", func(t *testing.T) {
		h, child := start(t)
		h.mustExec(cmdContinue, 0)
		pids := h.waitLeftPIDs()
		h.waitSessions(1)
		h.wantLingering(child, pids)
		h.mustExec(ext.OpDebugRestart, 0)
		checkLeft(t, pids, false)
	})
	t.Run("running", func(t *testing.T) {
		h, child := start(t)
		h.mustExec(ext.OpDebugRestart, 0)
		h.waitMessage("デバッグを始め直した")
		if !h.d.selectSession(child) {
			t.Fatal("selectSession(child) = false")
		}
		h.mustExec(cmdContinue, 0)
		checkLeft(t, h.waitLeftPIDs(), false)
	})
}
