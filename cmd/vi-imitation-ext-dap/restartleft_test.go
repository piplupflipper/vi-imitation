//go:build linux

package main

import (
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

// TestRestartWhileEndingStopsLeftChildren は、終わることが決まったセッションを始め直すと、restart に対応するアダプターでも、置いていった
// 子孫を残さない（noLinger を立てる）ことを確かめる。そのセッションに、次の実行は無いためである。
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
		})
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
