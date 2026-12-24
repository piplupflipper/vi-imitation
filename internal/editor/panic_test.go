package editor

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// envPanicChild は、TestTimerPanicHook が自分自身を子プロセスとして起動し、タイマーの関数を panic させるための環境変数である。
// panic は他の goroutine の recover で捕まえられずにプロセスを終わらせるので、子プロセスで起こす。
const envPanicChild = "VI_IMITATION_EDITOR_PANIC_CHILD"

// TestTimerPanicHook は、Editor.afterFunc の既定（startTimer）が、関数の panic で Config.OnPanic を呼んでから panic を続けることを
// 確かめる（#914、基本設計 8 章）。ほかの goroutine が recoverPanic を defer していることは、internal/server の
// TestGoroutinesRecoverPanic がソースを読んで確かめる。
func TestTimerPanicHook(t *testing.T) {
	if os.Getenv(envPanicChild) == "1" {
		e := &Editor{cfg: Config{OnPanic: func() { fmt.Fprintln(os.Stderr, "hook called") }}}
		e.startTimer(time.Millisecond, func() { panic("boom") })
		time.Sleep(10 * time.Second)
		t.Fatal("panic で終わらなかった")
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestTimerPanicHook$") //nolint:gosec // テストの実行ファイル自身を起動する
	// panic で終わる子は、TestMain の一時ディレクトリを消せないので、テストの一時ディレクトリの下に作らせる。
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
