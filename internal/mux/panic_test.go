package mux

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// envPanicChild は、TestPanicHook が自分自身を子プロセスとして起動し、goroutine を panic させるための環境変数である。
// panic は他の goroutine の recover で捕まえられずにプロセスを終わらせるので、子プロセスで起こす。
const envPanicChild = "VI_IMITATION_MUX_PANIC_CHILD"

// TestPanicHook は、Detect に渡した WithPanicHook の関数を、この層が起こす goroutine の panic で呼んでから panic を続けることを
// 確かめる（#914、基本設計 8 章）。
func TestPanicHook(t *testing.T) {
	if os.Getenv(envPanicChild) == "1" {
		hook := WithPanicHook(func() { fmt.Fprintln(os.Stderr, "hook called") })
		tm, ok := Detect(envOf(map[string]string{"TMUX": "/nonexistent,1,0", "TMUX_PANE": "%1"}), hook).(*Tmux)
		if !ok {
			t.Fatal("tmux の層にならない")
		}
		go tm.abandonPopup(&tmuxPopup{exited: make(chan struct{})}, t.TempDir(), func() bool { panic("boom") })
		time.Sleep(10 * time.Second)
		t.Fatal("panic で終わらなかった")
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestPanicHook$") //nolint:gosec // テストの実行ファイル自身を起動する
	// panic で終わる子は一時ディレクトリを消せないので、このテストの一時ディレクトリの下に作らせる。
	cmd.Env = append(os.Environ(), envPanicChild+"=1", "TMPDIR="+t.TempDir())
	out, err := cmd.CombinedOutput()
	var ee *exec.ExitError
	if !errors.As(err, &ee) || ee.ExitCode() != 2 {
		t.Fatalf("子プロセスの終了 = %v, want panic の終了コード 2。出力:\n%s", err, out)
	}
	hook, pnc := strings.Index(string(out), "hook called"), strings.Index(string(out), "panic: boom")
	if hook < 0 || pnc < 0 || hook > pnc {
		t.Errorf("フックの出力が panic の出力より前に無い:\n%s", out)
	}
}

// TestDetectPanicHook は、herdr app の層にも WithPanicHook の関数が渡ることを確かめる（#914）。
func TestDetectPanicHook(t *testing.T) {
	called := false
	m := Detect(envOf(map[string]string{"HC_TERMINAL_ID": "t7", "HC_TERMINAL_SOCKET": "/run/hc.sock"}), WithPanicHook(func() { called = true }))
	a, ok := m.(*HerdrApp)
	if !ok || a.onPanic == nil {
		t.Fatalf("Detect = %#v, want フックを持つ herdr app の層", m)
	}
	if a.onPanic(); !called {
		t.Error("渡した関数でない")
	}
}
