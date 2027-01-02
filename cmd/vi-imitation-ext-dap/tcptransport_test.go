//go:build linux

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
)

// この節は、TCP でつなぐつなぎ方（serverPort、server、connectFrom）の、終了、異常終了、接続の失敗、起動し直しのテストである
// （基本設計 6.4 の「アダプターのつなぎ方」と「終了と切断」。#985）。
//
// 終了の手順が、アダプターの終わりを期限まで待っていないことは、時間を測らずに、期限を testTimeout よりずっと長くして確かめる
// （tcpHost）。期限まで待つ形に変わると、後始末が終わらず、waitEnded が失敗する。

// tcpHost は、アダプター def と、request（launch か attach）で始める構成 cfg で拡張機能を初期化し、srcPath を開いて、
// 2 行目にブレークポイントを置いた本体の役を返す。アダプターの終わりを待つ期限（timeouts.stop と timeouts.hurry）は 1 時間にする。
func tcpHost(t *testing.T, def map[string]any, request string, cfg map[string]any) *host {
	t.Helper()
	c := map[string]any{"name": "n", "type": "fake", "request": request}
	for k, v := range cfg {
		c[k] = v
	}
	h := newHost(t, mustJSON(t, map[string]any{
		"adapters":       map[string]any{"fake": def},
		"configurations": map[string]any{"go": []any{c}},
	}))
	h.d.timeouts.stop, h.d.timeouts.hurry = time.Hour, time.Hour
	h.openFT(srcPath, "go")
	h.mustExec(cmdToggleBreakpoint, 2)
	h.waitSigns(bp2)
	return h
}

// serverPortDef は、テスト用のデバッグアダプターを serverPort で使う adapters の項目である。
func serverPortDef() map[string]any {
	return fakeDef(transportServerPort, "-listen", "127.0.0.1:${port}")
}

// logBuffer は、拡張機能のログを受け取る。
type logBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *logBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *logBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// wait は、text を含むログが書かれるまで待つ。
func (b *logBuffer) wait(t *testing.T, text string) {
	t.Helper()
	deadline := time.Now().Add(testTimeout)
	for time.Now().Before(deadline) {
		if strings.Contains(b.String(), text) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("log %q did not arrive:\n%s", text, b.String())
}

// holdPort は、127.0.0.1 の port（0 なら空いたポート）を、待ち受けずにテストの終わりまで取っておき、その番号を返す。
// このポートへの接続は必ず断られ、ほかのプロセスはこのポートで待ち受けられない。
func holdPort(t *testing.T, port int) int {
	t.Helper()
	fd, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_STREAM|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Close(fd) })
	if err = syscall.Bind(fd, &syscall.SockaddrInet4{Port: port, Addr: [4]byte{127, 0, 0, 1}}); err != nil {
		t.Fatalf("bind port %d: %v", port, err)
	}
	sa, err := syscall.Getsockname(fd)
	if err != nil {
		t.Fatal(err)
	}
	return sa.(*syscall.SockaddrInet4).Port
}

// scriptRun は、scriptDef のアダプターの起動 1 回の、プロセス ID と、渡されたポートである。
type scriptRun struct{ pid, port int }

// scriptDef は、起動のたびに dir の runs へプロセス ID とポートを書いてから、sh の script を続ける serverPort のアダプターの項目を返す。
// script では、$1 が dir、$2 がテスト用のデバッグアダプター、$3 がポートである。
// 実行ファイルを書いてすぐ起動すると text file busy で失敗することがある（#1007）ので、ファイルに書かずに sh -c で渡す。
func scriptDef(dir, script string) map[string]any {
	return map[string]any{
		"transport": transportServerPort, "command": "sh",
		"args": []string{"-c", `echo "$$ $3" >> "$1/runs"; ` + script, "sh", dir, fakeAdapter, "${port}"},
	}
}

// waitRuns は、dir の runs に n 回以上の起動が書かれるまで待ち、書かれたすべての起動を返す。
func waitRuns(t *testing.T, dir string, n int) []scriptRun {
	t.Helper()
	deadline := time.Now().Add(testTimeout)
	var data []byte
	for time.Now().Before(deadline) {
		data, _ = os.ReadFile(filepath.Join(dir, "runs"))
		if strings.Count(string(data), "\n") >= n {
			var runs []scriptRun
			for line := range strings.Lines(string(data)) {
				var r scriptRun
				if _, err := fmt.Sscanf(line, "%d %d\n", &r.pid, &r.port); err != nil {
					t.Fatalf("runs line %q: %v", line, err)
				}
				runs = append(runs, r)
			}
			return runs
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("adapter runs = %q, want %d lines", data, n)
	return nil
}

// TestServerPortEnd は、serverPort のアダプターが、接続の終わりの後も次の接続を待ち続けても、デバッグの終わりに、アダプターが自分で
// 終わるのを待たずに止め、アダプターも見張りもデバッグ対象も残さないことを確かめる。
//
//   - terminate: debug.terminate。disconnect に応答しても接続を閉じないアダプターを、接続を閉じる前に、SIGTERM で止める
//   - exited: デバッグ対象が最後まで動いた。terminated を受けて送る disconnect の後に、同じく止める
//   - dropped: アダプターが接続だけを閉じた。disconnect を送らないので、止めるのは session.run である
//
// req: FR-284
func TestServerPortEnd(t *testing.T) {
	for _, tc := range []struct {
		name string
		fake map[string]any
		op   ext.Operation
		want []string
	}{
		{"terminate", map[string]any{"keepConn": true}, cmdStop, []string{"デバッグを終了した"}},
		{"exited", map[string]any{"keepConn": true}, cmdContinue, []string{"デバッグ対象が終了した（終了コード 0）", "デバッグを終了した（終了コード 0）"}},
		{"dropped", map[string]any{"dropOn": "continue"}, cmdContinue, []string{"デバッグアダプターが異常終了した"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.fake["child"] = true
			h := tcpHost(t, serverPortDef(), "launch", map[string]any{"fake": tc.fake})
			var log logBuffer
			h.d.logger.SetOutput(&log)
			h.mustExec(cmdStart, 0)
			adapter, child := h.waitPID("adapter"), h.waitPID("child")
			h.waitSigns(bp2, exec2)
			h.nextMessages("デバッグを開始した（n、launch）", "停止した（breakpoint）")
			s := h.waitSessions(1)[0]

			h.mustExec(tc.op, 0)
			h.nextMessages(tc.want...)
			h.waitEnded()
			h.waitSigns(bp2)
			if tc.name != "dropped" {
				h.waitOutput("disconnect terminateDebuggee=true after launch")
				log.wait(t, "SIGTERM: connection open=true")
			}
			waitGone(t, "adapter", adapter)
			waitGone(t, "debuggee", child)
			guardState(t, s)
		})
	}
}

// leaving は、偽のデバッグアダプターの項目 fake に、デバッグ対象が終わる（か、dropOn で接続を閉じる）前に、終わらない子を 2 つ置いていく
// 指定を足す。置いていった子は、テストの終わりに残っていれば止める。
func leaving(t *testing.T, fake map[string]any) {
	t.Helper()
	out := filepath.Join(t.TempDir(), "left")
	fake["leaveChildren"], fake["leaveDelayMs"] = out, time.Hour.Milliseconds()
	t.Cleanup(func() {
		for _, pid := range procsWithArg(out) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	})
}

// waitLeftPIDs は、置いていった 2 つの子の pid を、アダプターの出力から読む。子が既に止まっていても読める。
func (h *host) waitLeftPIDs() []int {
	h.t.Helper()
	return []int{h.waitPID("left -same"), h.waitPID("left -new")}
}

// checkLeft は、置いていった子 pids が、kept なら動いていること、でなければ止まることを確かめる。
func checkLeft(t *testing.T, pids []int, kept bool) {
	t.Helper()
	for _, pid := range pids {
		if !kept {
			waitGone(t, "left child", pid)
		} else if gone(pid) {
			t.Errorf("the left child (pid %d) was stopped with the adapter, want it kept until timeouts.stop", pid)
		}
	}
}

// checkLingering は、終わった s のアダプターの見張りが、置いていった子 pids を残していることを確かめる。
// 見張りは、アダプターだけが終わったときに標準出力を /dev/null へ付け替えてから終わりを知らせ、子孫も一緒に止めるときは付け替えない
// （releaseStdio）。子が動いているかだけを見ると、一緒に止めていても、止まる前に確かめたときに見逃す。
func checkLingering(t *testing.T, s *session, pids []int) {
	t.Helper()
	to, err := os.Readlink(fmt.Sprintf("/proc/%d/fd/1", s.getProc().cmd.Process.Pid))
	if err != nil || to != os.DevNull {
		t.Errorf("stdout of the guard = %q (%v), want %s (the guard keeps the left children)", to, err, os.DevNull)
	}
	checkLeft(t, pids, true)
}

// TestServerPortLeftChildren は、serverPort のアダプターを、終わるのを待たずに止めても、デバッグ対象が置いていった子孫を、一緒には止めず、
// ほかのつなぎ方と同じ時点で止めることを確かめる（#1096）。アダプターを待つ期限は 1 時間（tcpHost）なので、待つ形に変わると waitEnded が
// 失敗する。
//
//   - replied: disconnect の応答を受けた
//   - closed: disconnect に応答せずに、接続を閉じた
//   - dropped: disconnect を送る前に、接続だけを閉じた
//
// どの場面でも、次のデバッグを始めると、その時点で止まる。
//
// req: FR-284
func TestServerPortLeftChildren(t *testing.T) {
	for name, fake := range map[string]map[string]any{
		"replied": {"keepConn": true},
		"closed":  {"dropOn": "disconnect"},
		"dropped": {"dropOn": "continue"},
	} {
		t.Run(name, func(t *testing.T) {
			leaving(t, fake)
			h := tcpHost(t, serverPortDef(), "launch", map[string]any{"fake": fake})
			h.mustExec(cmdStart, 0)
			adapter := h.waitPID("adapter")
			h.waitSigns(bp2, exec2)
			s := h.waitSessions(1)[0]
			h.mustExec(cmdContinue, 0)
			pids := h.waitLeftPIDs()
			h.waitEnded()
			waitGone(t, "adapter", adapter)
			checkLingering(t, s, pids)

			h.mustExec(cmdStart, 0)
			checkLeft(t, pids, false)
			h.waitSigns(bp2, exec2)
		})
	}
}

// TestReleaseProcAtomic は、セッションがアダプターの使い手から抜けたことの記録（session.released）と、使い手の数（adapterProc.users）の
// 減少の間の状態を、ほかの goroutine に見せないことを、同じセッションを終える 2 つの goroutine（disconnect と run）を重ねて確かめる
// （#1267）。見えたときに起きる誤りは、2 つのどちらを先に行うかで違う。
//
//   - 記録が先: 後の側が、自分のほかに使い手が残っていると誤り、アダプターの終わりを待たずに戻る。run が先に戻ると、アダプターが終わる前に
//     後始末が終わり、デバッグ対象が置いていった子孫を、次のデバッグの開始で止められない
//   - 減少が先: 2 つの goroutine がどちらも、まだ抜けていないと見て、1 つのセッションの分を 2 回減らす。同じアダプターを使うほかの
//     セッションが残っていても、アダプターを止める
//
// 使い手の数を読み書きする排他制御をテストが持っておき、数を減らせない間に、2 つの goroutine を進めるだけ進める。その間に記録だけが
// 見えれば前の誤り、放した後に、ほかの使い手の分まで減っていれば後の誤りである。見えるか減りすぎたときだけ失敗にするので、遅い環境で
// 2 つが重ならなくても、正しいコードを失敗にはしない。
// アダプターには、シグナルを送っても何も起きないように、終わったプロセスを使う。
func TestReleaseProcAtomic(t *testing.T) {
	cmd := exec.Command("true")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	for name, stop := range map[string]func(s *session){
		"stopServerPortAdapter": func(s *session) { s.stopServerPortAdapter(testTimeout) },
		"killWithin":            func(s *session) { s.killWithin(testTimeout) },
	} {
		t.Run(name, func(t *testing.T) {
			s := newSession(newDebugger(), &runSpec{})
			p := newAdapterProc(cmd)
			s.proc = p
			p.acquire() // 同じアダプターを使う、ほかのセッションの分
			p.mu.Lock()
			var stops sync.WaitGroup
			for range 2 {
				stops.Go(func() { stop(s) })
			}
			for range 100 {
				if s.procMu.TryLock() {
					recorded := s.released == p
					s.procMu.Unlock()
					if recorded {
						t.Error("the session is recorded as released while it is still counted as a user of the adapter")
						break
					}
				}
				time.Sleep(time.Millisecond)
			}
			p.mu.Unlock()
			p.markDone()
			stops.Wait()
			p.mu.Lock()
			defer p.mu.Unlock()
			if p.users != 1 {
				t.Errorf("users of the adapter = %d after one of the two sessions stopped, want 1", p.users)
			}
		})
	}
}

// TestServerPortWrapper は、serverPort のアダプターを、子として起動して待つシェル（exec しないラッパー）で包んでも、シェルだけでなく
// アダプターも、disconnect の応答の後にすぐ止めること、デバッグ対象が置いていった子孫は残すことを確かめる（#1096）。
//
// アダプターが残ると、接続を開いたままなので、拡張機能は eofGrace まで待ってから接続を閉じ、終わりの知らせが遅れる。
// 遅れは、時間を測らずに、接続がアダプターの側から終わった（EOF）ことで見る。
//
// req: FR-284
func TestServerPortWrapper(t *testing.T) {
	for _, tc := range []struct {
		name  string
		op    ext.Operation
		leave bool
	}{
		{"terminate", cmdStop, false},
		{"exited", cmdContinue, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := map[string]any{"keepConn": true}
			if tc.leave {
				leaving(t, fake)
			}
			h := tcpHost(t, scriptDef(t.TempDir(), `"$2" -listen "127.0.0.1:$3"; exit 0`), "launch", map[string]any{"fake": fake})
			h.mustExec(cmdStart, 0)
			adapter := h.waitPID("adapter")
			h.waitSigns(bp2, exec2)
			s := h.waitSessions(1)[0]
			h.mustExec(tc.op, 0)
			var pids []int
			if tc.leave {
				pids = h.waitLeftPIDs()
			}
			h.waitEnded()
			waitGone(t, "adapter under the wrapper", adapter)
			c := s.getConn()
			c.mu.Lock()
			err := c.err
			c.mu.Unlock()
			if !errors.Is(err, io.EOF) && !errors.Is(err, syscall.ECONNRESET) {
				t.Errorf("the connection ended with %v, want it ended by the adapter", err)
			}
			if tc.leave {
				checkLingering(t, s, pids)
			}
		})
	}
}

// TestPortHolders は、portHolders が、ポートで待ち受けるプロセスと、受けた接続を持つプロセスを返し、そのポートへ繋いだ側と、
// 関わりの無いプロセスを返さないことを、IPv4 と IPv6 で確かめる。
func TestPortHolders(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:0", "[::1]:0"} {
		t.Run(addr, func(t *testing.T) {
			ln, err := net.Listen("tcp", addr)
			if err != nil {
				t.Skipf("cannot listen on %s: %v", addr, err)
			}
			defer ln.Close() //nolint:errcheck // テストの終わりに閉じるだけ
			port := ln.Addr().(*net.TCPAddr).Port
			self := os.Getpid()
			// 親のプロセス（go test など）は、このポートに関わらない。
			pids := []int{os.Getppid(), self}
			check := func(what string, port int, want ...int) {
				t.Helper()
				if got := portHolders(pids, port); !slices.Equal(got, want) {
					t.Errorf("%s: portHolders = %v, want %v", what, got, want)
				}
			}
			check("listening", port, self)

			client, err := net.Dial("tcp", ln.Addr().String())
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close() //nolint:errcheck // テストの終わりに閉じるだけ
			served, err := ln.Accept()
			if err != nil {
				t.Fatal(err)
			}
			_ = ln.Close()
			check("accepted", port, self)
			_ = served.Close()
			// 残っているのは、そのポートへ繋いだ側だけである。
			check("connected to the port", port)
		})
	}
}

// TestServerPortLeftChildrenDeadline は、serverPort で、デバッグ対象が置いていった子孫が、何もしなくても、disconnect の応答から
// timeouts.stop の後に止まることを確かめる（#1096）。
//
// req: FR-284
func TestServerPortLeftChildrenDeadline(t *testing.T) {
	fake := map[string]any{}
	leaving(t, fake)
	h := tcpHost(t, serverPortDef(), "launch", map[string]any{"fake": fake})
	h.d.timeouts.stop = 2 * time.Second
	h.mustExec(cmdStart, 0)
	h.waitSigns(bp2, exec2)
	s := h.waitSessions(1)[0]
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

// TestServerPortNoReply は、serverPort のアダプターが disconnect に応答しないとき、応答の期限の後に、アダプターの終わりを待たずに、
// デバッグ対象が置いていった子孫も一緒に止めることを確かめる。デバッグ対象が終わったかが分からないためである。
// timeouts.stop は 1 時間のままにし、応答を待つ期限は、session.stop に渡す ctx で短くする。
//
// req: FR-284
func TestServerPortNoReply(t *testing.T) {
	fake := map[string]any{"noDisconnectReply": true}
	leaving(t, fake)
	h := tcpHost(t, serverPortDef(), "launch", map[string]any{"fake": fake})
	h.mustExec(cmdStart, 0)
	adapter := h.waitPID("adapter")
	h.waitSigns(bp2, exec2)
	s := h.waitSessions(1)[0]
	h.mustExec(cmdContinue, 0)
	pids := h.waitLeftPIDs()
	h.waitOutput("disconnect ignored")
	checkLeft(t, pids, true)

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	s.stop(ctx, killGrace)
	h.waitEnded()
	waitGone(t, "adapter", adapter)
	checkLeft(t, pids, false)
}

// TestServerPortCrash は、つながった後に serverPort のアダプターのプロセスが先に終わったとき、利用者に知らせて実行位置の印を消し、
// もう一度始められること、置いていかれたデバッグ対象が、次のデバッグを始めた後に残らないことを確かめる。
//
// req: FR-284
func TestServerPortCrash(t *testing.T) {
	h := tcpHost(t, serverPortDef(), "launch", map[string]any{"fake": map[string]any{"child": true, "crashOn": "continue"}})
	h.mustExec(cmdStart, 0)
	adapter, child := h.waitPID("adapter"), h.waitPID("child")
	h.waitSigns(bp2, exec2)
	h.mustExec(cmdContinue, 0)
	if m := h.waitMessage("デバッグアダプターが異常終了した"); m.Level != ext.MessageError {
		t.Errorf("level = %q, want error", m.Level)
	}
	h.waitEnded()
	h.waitSigns(bp2)
	waitGone(t, "adapter", adapter)

	h.mustExec(cmdStart, 0)
	if again := h.waitPID("adapter"); again == adapter {
		t.Errorf("adapter pid = %d again, want another process", again)
	}
	h.waitSigns(bp2, exec2)
	waitGone(t, "debuggee of the crashed adapter", child)
}

// TestServerPortRespawn は、決めたポートを、アダプターが待ち受ける前にほかのプロセスに取られ、アダプターが待ち受けられずに終わったとき、
// ポートを選び直して起動し直し、2 つ目のアダプターにつながってデバッグが始まることを確かめる。起動し直したことはログにだけ書く。
//
// 起動し直しは session.run の goroutine が行い、その間に、1 つ目のアダプターの終わりを待つ goroutine が session.link を読む。
// 起動し直すときに session.link を代入し直すと、-race で流したこのテストがデータ競合を報告する（adapterLink の doc）。
//
// req: FR-279
func TestServerPortRespawn(t *testing.T) {
	dir := t.TempDir()
	// 1 つ目は、テストがポートを取る（taken を置く）まで待ってから、テスト用のデバッグアダプターになる。
	h := tcpHost(t, scriptDef(dir, `if mkdir "$1/first" 2>/dev/null; then while [ ! -e "$1/taken" ]; do sleep 0.01; done; fi; `+
		`exec "$2" -listen "127.0.0.1:$3"`), "launch", nil)
	var log logBuffer
	h.d.logger.SetOutput(&log)
	h.mustExec(cmdStart, 0)
	first := waitRuns(t, dir, 1)[0]
	holdPort(t, first.port)
	writeFile(t, filepath.Join(dir, "taken"), "")

	adapter := h.waitPID("adapter")
	h.waitSigns(bp2, exec2)
	h.nextMessages("デバッグを開始した（n、launch）", "停止した（breakpoint）")
	runs := waitRuns(t, dir, 2)
	if len(runs) != 2 || runs[1].pid != adapter || runs[1].port == first.port {
		t.Errorf("adapter runs = %v, connected to pid %d; want the second run on another port", runs, adapter)
	}
	waitGone(t, "first adapter", first.pid)
	want := fmt.Sprintf("adapter exited before listening on 127.0.0.1:%d; retrying with another port", first.port)
	if n := strings.Count(log.String(), want); n != 1 {
		t.Errorf("log has %q %d times, want once:\n%s", want, n, log.String())
	}

	h.stopAndWait()
	h.nextMessages("デバッグを終了した")
	waitGone(t, "second adapter", adapter)
}

// TestServerPortRespawnOnce は、起動し直したアダプターも待ち受ける前に終わったら、もう起動し直さず、2 つ目のポートを添えて、
// 開始に失敗したことを知らせて終わることを確かめる。
//
// req: FR-279
func TestServerPortRespawnOnce(t *testing.T) {
	dir := t.TempDir()
	h := tcpHost(t, scriptDef(dir, "exit 1"), "launch", nil)
	var log logBuffer
	h.d.logger.SetOutput(&log)
	h.mustExec(cmdStart, 0)
	m := h.waitMessage("デバッグを開始できない")
	h.waitEnded()
	runs := waitRuns(t, dir, 2)
	if len(runs) != 2 {
		t.Fatalf("adapter runs = %v, want 2", runs)
	}
	want := fmt.Sprintf("デバッグを開始できない: adapter exited before listening on 127.0.0.1:%d", runs[1].port)
	if m.Text != want || m.Level != ext.MessageError {
		t.Errorf("message = %+v, want %q as an error", m, want)
	}
	if n := strings.Count(log.String(), "retrying with another port"); n != 1 {
		t.Errorf("log has %d retries, want 1:\n%s", n, log.String())
	}
	for _, r := range runs {
		waitGone(t, "adapter", r.pid)
	}
}

// openFuncLink は、接続を作る処理だけを openFunc に替えた adapterLink である。
type openFuncLink struct {
	stdioLink
	openFunc func(timeout time.Duration) (adapterStream, error)
}

func (l *openFuncLink) open(timeout time.Duration) (adapterStream, error) { return l.openFunc(timeout) }

// TestOpenLink は、session.openLink が、アダプターが待ち受ける前に終わったときだけ、1 回だけ起動し直すこと、起動し直しの前と後を
// 1 つの期限で数えること、起動し直す関数を持たないセッション（serverPort の子のセッション）では起動し直さないことを確かめる。
func TestOpenLink(t *testing.T) {
	const timeout = time.Millisecond
	exited, other := adapterExitedError{endpoint{host: "127.0.0.1", port: 1}}, errors.New("other")
	for _, tc := range []struct {
		name       string
		err        error
		canRespawn bool
		opens      int
	}{
		{"exited", exited, true, 2},
		{"exitedChild", exited, false, 1},
		{"other", other, true, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHost(t, "")
			var log logBuffer
			h.d.logger.SetOutput(&log)
			s := newSession(h.d, &runSpec{name: "n"})
			var opens []time.Duration
			s.link = &openFuncLink{openFunc: func(d time.Duration) (adapterStream, error) {
				opens = append(opens, d)
				return adapterStream{}, tc.err
			}}
			respawns := 0
			if tc.canRespawn {
				s.respawn = func() error {
					respawns++
					time.Sleep(2 * timeout)
					return nil
				}
			}
			if _, err := s.openLink(timeout); !errors.Is(err, tc.err) {
				t.Errorf("openLink = %v, want %v", err, tc.err)
			}
			if len(opens) != tc.opens || opens[0] != timeout {
				t.Fatalf("open was called with %v, want %d calls from %v", opens, tc.opens, timeout)
			}
			if tc.opens == 2 && opens[1] > 0 {
				t.Errorf("open after the respawn got %v, want no time left", opens[1])
			}
			if want := tc.opens - 1; respawns != want || strings.Count(log.String(), "retrying with another port") != want {
				t.Errorf("respawned %d times, want %d with a log for each:\n%s", respawns, want, log.String())
			}
		})
	}
}

// gateWriter は、拡張機能のログの書き込み先で、line を含む書き込みを、release を閉じるまで止める。止めたら reached を閉じる。
// 止めている間は、ログを書くほかの goroutine も待つ。
type gateWriter struct {
	line             string
	reached, release chan struct{}
	once             sync.Once
}

func (g *gateWriter) Write(p []byte) (int, error) {
	if strings.Contains(string(p), g.line) {
		g.once.Do(func() {
			close(g.reached)
			<-g.release
		})
	}
	return len(p), nil
}

// checkGuardGone は、終わった s の、今のアダプターの見張りが残っていないことを確かめる。見張りは、アダプターを止めてから終わる。
// 残っていれば、見張りに止めさせてから、テストを失敗にする。
func checkGuardGone(t *testing.T, s *session) {
	t.Helper()
	p := s.getProc()
	select {
	case <-p.guardDone:
	case <-time.After(testTimeout):
		p.stopDescendants()
		<-p.guardDone
		t.Fatal("the adapter remains after the session ended")
	}
}

// TestServerPortStopWhileRespawning は、待ち受ける前に終わったアダプターを起動し直している間に debug.terminate を受けたとき、
// 起動し直したアダプターも止めること、開始の失敗を知らせず、もう一度始められることを確かめる（#1091）。
//
// 起動し直す直前のログの書き込みを止めている間に、debug.terminate に 1 つ目のアダプターの使い手から抜けさせ、その後に起動し直させる。
//
// req: FR-284
func TestServerPortStopWhileRespawning(t *testing.T) {
	dir := t.TempDir()
	// 1 つ目は待ち受けずに終わり、2 つ目は待ち受けずに動き続ける。3 つ目は、もう一度始めたときのテスト用のデバッグアダプターである。
	h := tcpHost(t, scriptDef(dir, `if mkdir "$1/first" 2>/dev/null; then exit 1; fi; `+
		`if mkdir "$1/second" 2>/dev/null; then exec sleep 600; fi; exec "$2" -listen "127.0.0.1:$3"`), "launch", nil)
	gate := &gateWriter{line: "retrying with another port", reached: make(chan struct{}), release: make(chan struct{})}
	h.d.logger.SetOutput(gate)
	openGate := sync.OnceFunc(func() { close(gate.release) })
	t.Cleanup(openGate)
	h.mustExec(cmdStart, 0)
	select {
	case <-gate.reached:
	case <-time.After(testTimeout):
		t.Fatal("the adapter was not respawned")
	}
	s := h.waitSessions(1)[0]
	first := s.getProc()
	h.mustExec(cmdStop, 0)
	deadline := time.Now().Add(testTimeout)
	for !first.idle() {
		if time.Now().After(deadline) {
			t.Fatal("debug.terminate did not release the first adapter")
		}
		time.Sleep(time.Millisecond)
	}
	openGate()
	h.waitEnded()
	if s.getProc() == first {
		t.Fatal("the adapter was not respawned after the stop")
	}
	checkGuardGone(t, s)

	// 見張りが 2 つ目を起動する前に止まっていれば、次に起動するものが 2 つ目になるので、先に印を置いておく。
	if err := os.Mkdir(filepath.Join(dir, "second"), 0o700); err != nil && !os.IsExist(err) {
		t.Fatal(err)
	}
	h.mustExec(cmdStart, 0)
	h.waitSigns(bp2, exec2)
	h.nextMessages("デバッグを開始した（n、launch）", "停止した（breakpoint）")
}

// TestServerPortStopBeforeListening は、アダプターが待ち受ける前に debug.terminate を受けたとき、止めたアダプターの終わりを受けて
// 起動し直しても、起動し直したアダプターを残さないことを確かめる（#1091）。
//
// 接続の試し直しは、debug.terminate による取り消しと、アダプターの終わりの両方を受け取れるとき、どちらを採るかが決まっていない。
// 両方がそろうまで接続を試させないようにし、アダプターの終わりを採って起動し直すまで繰り返す。
//
// req: FR-284
func TestServerPortStopBeforeListening(t *testing.T) {
	h := tcpHost(t, scriptDef(t.TempDir(), "exec sleep 600"), "launch", nil)
	h.mustExec(cmdStart, 0)
	// 1 回目は、構成を h.d.last に入れるためのもので、起動し直しが起きるかは問わない。
	h.waitSessions(1)
	h.stopAndWait()

	// どちらを採るかは半々なので、起動し直しが 1 回も起きない確率は 2 の -64 乗である。
	for range 64 {
		h.d.mu.Lock()
		s, err := spawn(h.d, h.d.last)
		if err != nil {
			h.d.mu.Unlock()
			t.Fatal(err)
		}
		h.d.addSessionLocked(s)
		h.d.mu.Unlock()
		stopped := make(chan struct{})
		l := s.link.(*serverPortLink)
		dialTCP := l.dialTCP
		l.dialTCP = func(ctx context.Context, addr string) (net.Conn, error) {
			<-stopped
			return dialTCP(ctx, addr)
		}
		first := s.getProc()
		go s.run()
		h.mustExec(cmdStop, 0)
		select {
		case <-first.done:
		case <-time.After(testTimeout):
			t.Error("debug.terminate did not stop the first adapter")
		}
		close(stopped)
		h.waitEnded()
		checkGuardGone(t, s)
		if s.getProc() != first {
			return
		}
	}
	t.Fatal("the adapter was never respawned")
}

// directTransports は、既に動いているアダプターへ TCP で直に繋ぐ 2 つのつなぎ方（server と connectFrom）で、127.0.0.1 の port へ
// attach する本体の役を作る関数である。
var directTransports = map[string]func(t *testing.T, port int, fake map[string]any) *host{
	"server": func(t *testing.T, port int, fake map[string]any) *host {
		t.Helper()
		return tcpHost(t, map[string]any{"transport": transportServer, "host": "127.0.0.1", "port": port}, "attach", map[string]any{"fake": fake})
	},
	"connectFrom": func(t *testing.T, port int, fake map[string]any) *host {
		t.Helper()
		def := map[string]any{"transport": transportStdio, "command": "/nonexistent/adapter", "connectFrom": "connect"}
		return tcpHost(t, def, "attach", map[string]any{"fake": fake, "connect": map[string]any{"host": "127.0.0.1", "port": port}})
	},
}

// TestDirectEnd は、既に動いているアダプターへ直に繋いだデバッグが終わるとき、アダプターの終わりを待たずに接続を閉じ、
// アダプターを止めずに、同じアダプターへもう一度繋げることを確かめる。場面は TestServerPortEnd と同じ 3 つである。
//
// req: FR-284
func TestDirectEnd(t *testing.T) {
	for _, tc := range []struct {
		name string
		fake map[string]any
		op   ext.Operation
		want []string
	}{
		// attach なので、止まっているデバッグ対象を、disconnect の前に続行させる。続行の後は動き続ける。
		{"terminate", map[string]any{"keepConn": true, "runForever": true}, cmdStop, []string{"デバッグを終了した"}},
		{"exited", map[string]any{"keepConn": true}, cmdContinue, []string{"デバッグ対象が終了した（終了コード 0）", "デバッグを終了した（終了コード 0）"}},
		{"dropped", map[string]any{"dropOn": "continue"}, cmdContinue, []string{"デバッグアダプターが異常終了した"}},
	} {
		for transport, start := range directTransports {
			t.Run(transport+"/"+tc.name, func(t *testing.T) {
				port, server := startFakeServer(t)
				h := start(t, port, tc.fake)
				h.mustExec(cmdStart, 0)
				h.waitSigns(bp2, exec2)
				h.nextMessages("デバッグを開始した（n、attach）", "停止した（breakpoint）")

				h.mustExec(tc.op, 0)
				h.nextMessages(tc.want...)
				h.waitEnded()
				h.waitSigns(bp2)
				if tc.name != "dropped" {
					h.waitOutput("disconnect terminateDebuggee=false after attach")
				}

				h.drainOutputs()
				h.mustExec(cmdStart, 0)
				if pid := h.waitPID("adapter"); pid != server.Process.Pid {
					t.Errorf("adapter pid = %d, want the running adapter %d", pid, server.Process.Pid)
				}
				h.waitSigns(bp2, exec2)
			})
		}
	}
}

// drainOutputs は、届いたデバッグ対象の出力を読み捨てる。
func (h *host) drainOutputs() {
	for {
		select {
		case <-h.outputs:
		default:
			return
		}
	}
}

// TestDirectConnectRefused は、既に動いているアダプターへ直に繋ぐつなぎ方で、待ち受けていないポートへの接続を 1 回だけ試し、
// 接続の期限（timeouts.initialize。1 時間にする）を待たずに、開始に失敗したことを知らせて終わることを確かめる。
func TestDirectConnectRefused(t *testing.T) {
	for transport, start := range directTransports {
		t.Run(transport, func(t *testing.T) {
			port := holdPort(t, 0)
			h := start(t, port, nil)
			h.d.timeouts.initialize = time.Hour
			h.mustExec(cmdStart, 0)
			m := h.waitMessage("デバッグを開始できない")
			want := fmt.Sprintf("デバッグを開始できない: connect to adapter 127.0.0.1:%d: ", port)
			if !strings.HasPrefix(m.Text, want) || !strings.Contains(m.Text, "connection refused") || m.Level != ext.MessageError {
				t.Errorf("message = %+v, want %q with the refusal as an error", m, want)
			}
			h.waitEnded()
		})
	}
}

// openAsync は、l.open(timeout) を別の goroutine で呼び、その誤りを受け取る通り道を返す。接続できたら、接続を閉じる。
func openAsync(l adapterLink, timeout time.Duration) <-chan error {
	done := make(chan error, 1)
	go func() {
		st, err := l.open(timeout)
		if err == nil {
			_ = st.closer.Close()
		}
		done <- err
	}()
	return done
}

// waitOpen は、openAsync で呼んだ open が戻るのを待ち、その誤りを返す。
func waitOpen(t *testing.T, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(testTimeout):
		t.Fatal("open did not return")
		return nil
	}
}

// stalledPort は、127.0.0.1 の、接続の要求に応えないポートを返す。テストの終わりまで取っておく。
// 待ち受けて受け付けずに、受け付けを待つ接続の列が埋まるまで繋ぐ。列が埋まると、Linux は接続の要求を捨てるので、次の接続は、
// 期限か取り消しまで終わらない。
//
// 列に入る数は、カーネルの版と設定で変わりうるので決め打ちせず、短い期限の中で 2 回続けてつながらないことを確かめてから戻る。
// 1 回では、機械が遅くて期限を過ぎただけのことがある。
// 埋まった列への接続を、捨てずに断るカーネルの設定（tcp(7) の tcp_abort_on_overflow）では、この場面を作れないことがある。
// 断られたら、テストを飛ばす。
func stalledPort(t *testing.T) int {
	t.Helper()
	fd, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_STREAM|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Close(fd) })
	if err = syscall.Bind(fd, &syscall.SockaddrInet4{Addr: [4]byte{127, 0, 0, 1}}); err != nil {
		t.Fatal(err)
	}
	if err = syscall.Listen(fd, 1); err != nil {
		t.Fatal(err)
	}
	sa, err := syscall.Getsockname(fd)
	if err != nil {
		t.Fatal(err)
	}
	port := sa.(*syscall.SockaddrInet4).Port
	const maxConns = 16
	for conns, stalled := 0, 0; stalled < 2; {
		c, err := net.DialTimeout("tcp", endpoint{host: "127.0.0.1", port: port}.String(), 100*time.Millisecond)
		var ne net.Error
		switch {
		case err == nil:
			t.Cleanup(func() { _ = c.Close() })
			stalled = 0
			if conns++; conns > maxConns {
				t.Fatalf("port %d still accepts connections after %d of them", port, conns)
			}
		case errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ECONNRESET):
			t.Skipf("the kernel rejects connections to a full queue instead of dropping them (see tcp_abort_on_overflow in tcp(7)): %v", err)
		case errors.As(err, &ne) && ne.Timeout():
			stalled++
		default:
			t.Fatal(err)
		}
	}
	return port
}

// connecting は、directLink.open を呼んだ goroutine が、TCP の接続の完了を待っている（入出力待ちで止まっている）かを、
// すべての goroutine のスタックから調べて返す。
// 接続の途中であることは、Go の標準ライブラリの内部の関数の名前 net.(*netFD).connect で見分ける（Go 1.27.4 で確かめた）。
// Go の更新でこの名前が変わると、いつも偽を返す。
func connecting() bool {
	buf := make([]byte, 1<<20)
	for s := range strings.SplitSeq(string(buf[:runtime.Stack(buf, true)]), "\n\n") {
		header, frames, _ := strings.Cut(s, "\n")
		if strings.Contains(header, "[IO wait") && strings.Contains(frames, "net.(*netFD).connect(") &&
			strings.Contains(frames, ".(*directLink).open(") {
			return true
		}
	}
	return false
}

// TestDirectLink は、directLink が、session を作らずに、待ち受けているアダプターへ繋ぐこと、待ち受けていないポートでは期限を待たずに
// 失敗すること、応えないポートでは期限か取り消しで戻ることを確かめる。
func TestDirectLink(t *testing.T) {
	link := func(ctx context.Context, port int) (*directLink, string) {
		ep := endpoint{host: "127.0.0.1", port: port}
		return &directLink{ctx: ctx, dial: ep}, fmt.Sprintf("connect to adapter 127.0.0.1:%d: ", port)
	}
	t.Run("connect", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close() //nolint:errcheck // テストの終わりに閉じるだけ
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		l, _ := link(ctx, ln.Addr().(*net.TCPAddr).Port)
		st, err := l.open(testTimeout)
		if err != nil {
			t.Fatal(err)
		}
		defer st.closer.Close() //nolint:errcheck // テストの終わりに閉じるだけ
		peer, err := ln.Accept()
		if err != nil {
			t.Fatal(err)
		}
		defer peer.Close() //nolint:errcheck // テストの終わりに閉じるだけ
		// 繋いだ後の closeSocket と取り消しは、接続を閉じない。
		l.closeSocket()
		cancel()
		checkStream(t, st, peer)
	})
	t.Run("refused", func(t *testing.T) {
		l, prefix := link(t.Context(), holdPort(t, 0))
		err := waitOpen(t, openAsync(l, time.Hour))
		if !errors.Is(err, syscall.ECONNREFUSED) || !strings.HasPrefix(err.Error(), prefix) {
			t.Errorf("open = %v, want %q with ECONNREFUSED", err, prefix)
		}
	})
	t.Run("timeout", func(t *testing.T) {
		l, prefix := link(t.Context(), stalledPort(t))
		err := waitOpen(t, openAsync(l, 10*time.Millisecond))
		var ne net.Error
		if !errors.As(err, &ne) || !ne.Timeout() || !strings.HasPrefix(err.Error(), prefix) {
			t.Errorf("open = %v, want %q with a timeout", err, prefix)
		}
	})
	t.Run("cancel", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		l, prefix := link(ctx, stalledPort(t))
		done := openAsync(l, time.Hour)
		for deadline := time.Now().Add(testTimeout); !connecting(); runtime.Gosched() {
			if time.Now().After(deadline) {
				t.Fatalf("no goroutine waits in net.(*netFD).connect under directLink.open: open did not start waiting for the connection, "+
					"or %s renamed that internal function (see connecting)", runtime.Version())
			}
		}
		cancel()
		if err := waitOpen(t, done); !errors.Is(err, context.Canceled) || !strings.HasPrefix(err.Error(), prefix) {
			t.Errorf("open = %v, want %q with the cancellation", err, prefix)
		}
	})
}

// checkAlive は、s のアダプターが request に応答することを確かめる。
func (h *host) checkAlive(s *session) {
	h.t.Helper()
	if err := s.getConn().call(h.ctx(), "threads", nil, nil); err != nil {
		h.t.Errorf("threads to the parent session: %v", err)
	}
}

// TestChildSessionServerPortExited は、serverPort の子のセッションが、親と共に使うアダプターの終わりを受け取り、接続の期限まで
// 試し直さずに失敗することを確かめる。終わりを受け取らなければ、期限が過ぎた後に、接続を断られた誤りになる。
func TestChildSessionServerPortExited(t *testing.T) {
	h := newHost(t, "")
	parent, err := spawn(h.d, startSpec(transportServerPort, "", "sh", "-c", "exit 1"))
	if err != nil {
		t.Fatal(err)
	}
	defer parent.kill()
	select {
	case <-parent.getProc().done:
	case <-time.After(testTimeout):
		t.Fatal("the adapter did not exit")
	}
	dial := *parent.link.(*serverPortLink).dial
	holdPort(t, dial.port)
	h.d.mu.Lock()
	child, err := spawnChild(h.d, parent, "launch", map[string]any{})
	h.d.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	defer child.kill()
	if err := child.connect(30 * time.Second); !errors.Is(err, adapterExitedError{dial}) {
		t.Errorf("connect = %v, want %v", err, adapterExitedError{dial})
	}
}

// TestChildSessionServerPortEnd は、serverPort の子のセッションのデバッグ対象が終わったとき、子の接続だけを閉じ、親と共に使う
// アダプターを止めないこと、最後に残った親を終えるとアダプターを止めることを確かめる。
//
// req: FR-284, FR-285
func TestChildSessionServerPortEnd(t *testing.T) {
	h := tcpHost(t, serverPortDef(), "launch", map[string]any{"fake": map[string]any{
		"startDebugging": true, "childConfig": map[string]any{"type": "fake", "name": "child", "fake": map[string]any{"keepConn": true}},
	}})
	h.mustExec(cmdStart, 0)
	adapter := h.waitPID("adapter")
	h.waitSigns(bp2, exec2)
	root := h.waitSessions(2)[0]

	h.mustExec(cmdContinue, 0)
	h.waitMessage("デバッグ対象が終了した（child、終了コード 0）")
	if left := h.waitSessions(1)[0]; left != root {
		t.Fatalf("session %d remains, want the parent %d", left.id, root.id)
	}
	h.checkAlive(root)

	h.stopAndWait()
	waitGone(t, "adapter", adapter)
	guardState(t, root)
}

// TestChildSessionServerPortLeftChildren は、serverPort の子のセッションのデバッグ対象が置いていった子孫を、子のセッションが終わっても
// 止めないこと、最後に残った親を終えるときは、debug.terminate では残し、debug.restart と拡張機能の終わりでは、すぐ止めることを確かめる
// （#1096）。
//
// req: FR-284, FR-285
func TestChildSessionServerPortLeftChildren(t *testing.T) {
	for _, tc := range []struct {
		name string
		end  func(h *host)
		kept bool
	}{
		{"terminate", (*host).stopAndWait, true},
		{"restart", func(h *host) { h.mustExec(ext.OpDebugRestart, 0) }, false},
		{"shutdown", func(h *host) { h.shutdown() }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := map[string]any{"keepConn": true}
			leaving(t, fake)
			h := tcpHost(t, serverPortDef(), "launch", map[string]any{"fake": map[string]any{
				"startDebugging": true, "childConfig": map[string]any{"type": "fake", "name": "child", "fake": fake},
			}})
			h.mustExec(cmdStart, 0)
			adapter := h.waitPID("adapter")
			h.waitSigns(bp2, exec2)
			root := h.waitSessions(2)[0]
			h.mustExec(cmdContinue, 0)
			pids := h.waitLeftPIDs()
			if left := h.waitSessions(1)[0]; left != root {
				t.Fatalf("session %d remains, want the parent %d", left.id, root.id)
			}
			h.checkAlive(root)
			checkLeft(t, pids, true)

			tc.end(h)
			waitGone(t, "adapter", adapter)
			if tc.kept {
				checkLingering(t, root, pids)
			} else {
				checkLeft(t, pids, false)
			}
		})
	}
}

// TestChildSessionConnectFromEnd は、親のアダプターの待ち受けへ直に繋いだ子のセッション（debugpy の子のプロセスの形）の
// デバッグ対象が終わったとき、子の接続を閉じて子のセッションだけを終え、親のアダプターを止めないことを確かめる。
//
// req: FR-284, FR-285
func TestChildSessionConnectFromEnd(t *testing.T) {
	h := connectFromChild(t, nil, map[string]any{"moveBy": 1, "keepConn": true})
	h.d.timeouts.stop, h.d.timeouts.hurry = time.Hour, time.Hour
	h.mustExec(cmdStart, 0)
	adapter := h.waitPID("adapter")
	h.waitSigns(bp2, bp5, exec2, exec3)
	ss := h.waitSessions(2)
	root, child := ss[0], ss[1]
	if !h.d.selectSession(child) {
		t.Fatal("selectSession(child) = false")
	}
	h.mustExec(cmdContinue, 0)
	h.waitSigns(bp2, bp5, exec2, exec6)

	h.mustExec(cmdContinue, 0)
	h.waitMessage("デバッグ対象が終了した（Subprocess 1、終了コード 0）")
	if left := h.waitSessions(1)[0]; left != root {
		t.Fatalf("session %d remains, want the parent %d", left.id, root.id)
	}
	h.checkAlive(root)

	h.stopAndWait()
	waitGone(t, "adapter", adapter)
}
