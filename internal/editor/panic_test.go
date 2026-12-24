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

// envPanicCase は、TestPanicHook が自分自身を子プロセスとして起動し、名前の場合の goroutine を panic させるための環境変数である。
// panic は他の goroutine の recover で捕まえられずにプロセスを終わらせるので、子プロセスで起こす。
const envPanicCase = "VI_IMITATION_EDITOR_PANIC_CASE"

// panicCases は、Editor の外の goroutine（標準ライブラリが起こすもの）の中で panic を起こす場合である。
var panicCases = map[string]func(e *Editor){
	// Editor.afterFunc の既定が掛けるタイマー。
	"startTimer": func(e *Editor) {
		e.startTimer(time.Millisecond, func() { panic("boom") })
	},
	// 外部のコマンドの出力を写す os/exec の goroutine が呼ぶ Write。上限を超えたときに呼ぶ cancel で panic させる。
	"limitedBuffer.Write": func(e *Editor) {
		cmd := exec.Command("/bin/sh", "-c", "echo hi")
		cmd.Stdout = &limitedBuffer{cancel: func() { panic("boom") }, recoverPanic: e.recoverPanic}
		_ = cmd.Run()
	},
}

// TestPanicHook は、panicCases の goroutine の panic で、Config.OnPanic（端末を戻す関数）を呼んでから panic を続け、
// プロセスが終わることを確かめる（#914、基本設計 8 章）。go の文で起こす goroutine が recoverPanic を defer していることは、
// internal/server の TestGoroutinesRecoverPanic がソースを読んで確かめる。
func TestPanicHook(t *testing.T) {
	if name := os.Getenv(envPanicCase); name != "" {
		panicCases[name](&Editor{cfg: Config{OnPanic: func() { fmt.Fprintln(os.Stderr, "hook called") }}})
		time.Sleep(10 * time.Second)
		t.Fatal("panic で終わらなかった")
	}
	for name := range panicCases {
		t.Run(name, func(t *testing.T) {
			cmd := exec.Command(os.Args[0], "-test.run=^TestPanicHook$") //nolint:gosec // テストの実行ファイル自身を起動する
			// panic で終わる子は、TestMain の一時ディレクトリを消せないので、テストの一時ディレクトリの下に作らせる。
			cmd.Env = append(os.Environ(), envPanicCase+"="+name, "TMPDIR="+t.TempDir())
			out, err := cmd.CombinedOutput()
			var ee *exec.ExitError
			if !errors.As(err, &ee) || ee.ExitCode() != 2 {
				t.Fatalf("子プロセスの終了 = %v, want panic の終了コード 2。出力:\n%s", err, out)
			}
			hook, pnc := strings.Index(string(out), "hook called"), strings.Index(string(out), "panic: boom")
			if hook < 0 || pnc < 0 || hook > pnc {
				t.Errorf("フックの出力が panic の出力より前に無い:\n%s", out)
			}
		})
	}
}
