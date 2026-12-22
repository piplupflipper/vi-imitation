package exthost

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
)

// stallHostEnv があれば、TestStalledHostProcess は、止められる側の本体として動く。
const stallHostEnv = "EXTHOST_STALL_HOST"

// stallPrefix は、止められる側の本体が拡張機能のプロセス ID を書く行の先頭である。
const stallPrefix = "stall-ext-pid="

// TestStalledHostProcess は、TestPingWhileHostStopped が別のプロセスとして起動する本体である。
// 標準入力から 1 行読むたびに、拡張機能に問い合わせて、そのプロセス ID を書く。
func TestStalledHostProcess(t *testing.T) {
	if os.Getenv(stallHostEnv) == "" {
		t.Skip("TestPingWhileHostStopped が起動する")
	}
	hs := newHarness(t, []Spec{fakeSpec(t, "x", modeNormal, "")}, func(c *Config) { c.PingTimeout = 2 * time.Second }, true)
	hs.h.Activate(ext.ActivationTextObject, "x.obj")
	hs.waitState("x", StateRunning)
	for in := bufio.NewScanner(os.Stdin); in.Scan(); {
		fmt.Printf("\n%s%d\n", stallPrefix, hs.fakeState().PID)
	}
}

// 応答待ちの ping がある間に本体が期限より長く止まっても、続いた後に応答すれば、拡張機能を強制終了しない
// （1 つのプロセスの構成での <C-z>。基本設計 5.2）。
//
// req: FR-453
func TestPingWhileHostStopped(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestStalledHostProcess$") //nolint:gosec // テストの実行ファイル自身を本体として起動する
	cmd.Env = append(os.Environ(), stallHostEnv+"=1")
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	extPID := 0
	t.Cleanup(func() {
		// 止めたまま失敗しても残さない。
		if extPID > 0 {
			_ = syscall.Kill(extPID, syscall.SIGCONT)
		}
		_ = cmd.Process.Signal(syscall.SIGCONT)
		_ = in.Close()
		kill := time.AfterFunc(10*time.Second, func() { _ = cmd.Process.Kill() })
		defer kill.Stop()
		if err := cmd.Wait(); err != nil {
			t.Errorf("本体のプロセス: %v", err)
		}
	})
	lines := bufio.NewScanner(out)
	ask := func() int {
		t.Helper()
		if _, err := in.Write([]byte("\n")); err != nil {
			t.Fatal(err)
		}
		for lines.Scan() {
			if s, ok := strings.CutPrefix(lines.Text(), stallPrefix); ok {
				pid, err := strconv.Atoi(s)
				if err != nil {
					t.Fatal(err)
				}
				return pid
			}
		}
		t.Fatal("本体のプロセスが拡張機能の ID を書かずに終わった")
		return 0
	}
	signal := func(pid int, sig syscall.Signal) {
		t.Helper()
		if err := syscall.Kill(pid, sig); err != nil {
			t.Fatal(err)
		}
	}
	extPID = ask()
	// 拡張機能を止めて、次の ping（間隔は 100 ms）を応答待ちにし、期限（2 秒）の前に本体を止める。
	signal(extPID, syscall.SIGSTOP)
	time.Sleep(400 * time.Millisecond)
	signal(cmd.Process.Pid, syscall.SIGSTOP)
	time.Sleep(2500 * time.Millisecond)
	signal(cmd.Process.Pid, syscall.SIGCONT)
	// 続いた直後には応答が無く、少し後に届く。
	time.Sleep(300 * time.Millisecond)
	if err := syscall.Kill(extPID, syscall.SIGCONT); err != nil {
		t.Fatalf("続いた直後に拡張機能を強制終了した: %v", err)
	}
	if got := ask(); got != extPID {
		t.Errorf("続いた後の拡張機能のプロセス = %d, want %d のまま", got, extPID)
	}
}
