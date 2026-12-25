package exthost

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
)

// Host.Restart の状態ごとの動作（基本設計 5.6 の「拡張機能の起動し直し」）を確かめる。

// tracked は、起動したプロセスを記録するテスト用の拡張機能である。ID は x にする（harness.fakeState が使う）。
type tracked struct {
	spec Spec
	dir  string
}

// newTracked は、modes の順の動き方で起動する拡張機能を作る。起動の回数が modes を超えたら、最後の動き方を使う。
// 起動するスクリプトは、前に起動したプロセスがまだ生きていれば記録してから、自分のプロセス ID を記録し、
// 同じプロセスのまま拡張機能になる（exec）。
func newTracked(t *testing.T, fileType string, modes ...string) *tracked {
	t.Helper()
	tr := &tracked{dir: t.TempDir()}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var script strings.Builder
	fmt.Fprintf(&script, "#!/bin/sh\npids='%s'\n", tr.pidFile())
	fmt.Fprintf(&script, "if [ -s \"$pids\" ] && kill -0 \"$(tail -n 1 \"$pids\")\" 2>/dev/null; then echo \"$$\" >> '%s'; fi\n", tr.overlapFile())
	script.WriteString("echo \"$$\" >> \"$pids\"\ncase $(($(wc -l < \"$pids\"))) in\n")
	for i, m := range modes {
		pattern := fmt.Sprint(i + 1)
		if i == len(modes)-1 {
			pattern = "*"
		}
		fmt.Fprintf(&script, "%s) mode=%s ;;\n", pattern, m)
	}
	// -race でビルドしたプロセスは、終わる前に既定で 1 秒待つので、待たせない（GORACE）。
	fmt.Fprintf(&script, "esac\nexec env GORACE=atexit_sleep_ms=0 %s=$mode %s='%s' '%s'\n", fakeModeEnv, fakeGateEnv, tr.gateFile(), exe)

	tr.spec = fakeSpec(t, "x", modes[0], fileType)
	tr.spec.Manifest.Command = filepath.Join(tr.dir, "fake-ext-tracked")
	if err := os.WriteFile(tr.spec.Manifest.Command, []byte(script.String()), 0o700); err != nil { //nolint:gosec // テストの一時ディレクトリに置く実行用のスクリプトである。
		t.Fatal(err)
	}
	return tr
}

func (tr *tracked) pidFile() string     { return filepath.Join(tr.dir, "pids") }
func (tr *tracked) overlapFile() string { return filepath.Join(tr.dir, "overlap") }
func (tr *tracked) gateFile() string    { return filepath.Join(tr.dir, "gate") }

// openGate は、shutdown を受け取った modeGated の拡張機能を終わらせる。
func (tr *tracked) openGate(t *testing.T) {
	t.Helper()
	if err := os.WriteFile(tr.gateFile(), nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

// pids は、起動したプロセスの ID を、起動した順に返す。
func (tr *tracked) pids(t *testing.T) []int {
	t.Helper()
	data, err := os.ReadFile(tr.pidFile())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var pids []int
	for f := range strings.FieldsSeq(string(data)) {
		var pid int
		if _, err := fmt.Sscan(f, &pid); err != nil {
			t.Fatal(err)
		}
		pids = append(pids, pid)
	}
	return pids
}

// checkProcesses は、これまでに starts 個のプロセスが起動し（負なら数を見ない）、前のプロセスが終わる前に起動したものが無く、
// 最後の alive 個（0 か 1）のほかは残っていないことを確かめる。
func (tr *tracked) checkProcesses(t *testing.T, starts, alive int) {
	t.Helper()
	pids := tr.pids(t)
	if starts >= 0 && len(pids) != starts {
		t.Errorf("started %d processes %v, want %d", len(pids), pids, starts)
	}
	if data, err := os.ReadFile(tr.overlapFile()); err == nil {
		t.Errorf("processes started before the previous one ended: %s", data)
	}
	for _, pid := range pids[:max(0, len(pids)-alive)] {
		if !processGone(pid) {
			t.Errorf("process %d is still alive", pid)
		}
	}
}

// changesSince は、from 番目以降の、拡張機能 id の状態の変化を順に返す。ByRestart が真の変化には、状態の名前の後に + を付ける。
func (hs *harness) changesSince(from int, id string) []string {
	hs.mu.Lock()
	defer hs.mu.Unlock()
	var changes []string
	for _, ev := range hs.events[from:] {
		if sc, ok := ev.(*StateChange); ok && sc.Extension == id {
			s := sc.State.String()
			if sc.ByRestart {
				s += "+"
			}
			changes = append(changes, s)
		}
	}
	return changes
}

// waitChanges は、from 番目以降の拡張機能 id の状態の変化が len(want) 件になるまで待ち、want と同じかを確かめる。
func (hs *harness) waitChanges(from int, id string, want ...string) {
	hs.t.Helper()
	deadline := time.Now().Add(waitTimeout)
	var got []string
	for time.Now().Before(deadline) {
		if got = hs.changesSince(from, id); len(got) >= len(want) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !slices.Equal(got, want) {
		hs.t.Fatalf("state changes = %v, want %v", got, want)
	}
}

// restart は、Host.Restart を呼び、誤りならテストを失敗させる。
func (hs *harness) restart(id string) {
	hs.t.Helper()
	if err := hs.h.Restart(id); err != nil {
		hs.t.Fatal(err)
	}
}

// crash は、稼働中の拡張機能 id のプロセスを異常終了させる。
func (hs *harness) crash(id string) {
	hs.t.Helper()
	if err := hs.h.Call(ctx, id, methodExit, nil, callTimeout, nil); !errors.Is(err, ErrUnavailable) {
		hs.t.Fatalf("test/exit: %v, want ErrUnavailable", err)
	}
}

// startTracked は、拡張機能 x を起動の契機で起動し、稼働中になるまで待つ。
func (hs *harness) startTracked() {
	hs.t.Helper()
	from := hs.mark()
	hs.h.Activate(ext.ActivationTextObject, "x.obj")
	hs.waitChanges(from, "x", "starting", "running")
}

// longDelay は、再起動の待ち時間が過ぎないようにする設定である。
func longDelay(c *Config) {
	c.RestartDelay = time.Hour
	c.MaxRestartDelay = time.Hour
}

// 未起動の拡張機能は、起動の契機を待たずに起動する。
//
// req: FR-505
func TestRestartNotStarted(t *testing.T) {
	tr := newTracked(t, "", modeNormal)
	hs := newHarness(t, []Spec{tr.spec}, nil, true)
	hs.restart("x")
	if st := hs.state("x"); st != StateStarting {
		t.Errorf("state right after Restart = %s, want starting", st)
	}
	hs.waitChanges(0, "x", "starting+", "running+")
	tr.checkProcesses(t, 1, 1)

	// 稼働中になった後の異常と、自動の再起動は、起動し直しによる変化ではない。
	from := hs.mark()
	hs.crash("x")
	hs.waitChanges(from, "x", "restart-wait", "starting", "running")

	if err := hs.h.Restart("nope"); !errors.Is(err, ErrUnknownExtension) {
		t.Errorf("Restart(unknown) = %v, want ErrUnknownExtension", err)
	}
}

// 無効の拡張機能は、すぐに起動する。
//
// req: FR-505
func TestRestartDisabled(t *testing.T) {
	tr := newTracked(t, "", modeNormal)
	hs := newHarness(t, []Spec{tr.spec}, nil, true)
	if err := hs.h.Disable("x"); err != nil {
		t.Fatal(err)
	}
	hs.restart("x")
	if st := hs.state("x"); st != StateStarting {
		t.Errorf("state right after Restart = %s, want starting", st)
	}
	hs.waitChanges(0, "x", "disabled", "starting+", "running+")
	tr.checkProcesses(t, 1, 1)
}

// 稼働中の拡張機能は、正常に止め、プロセスが終わってから、未起動を経て起動する。開いているバッファの全文を送り直す。
//
// req: FR-505
func TestRestartRunning(t *testing.T) {
	tr := newTracked(t, "", modeNormal)
	hs := newHarness(t, []Spec{tr.spec}, nil, true)
	if err := hs.h.OpenBuffer(BufferSnapshot{ID: 1, Version: 7, Text: "abc\ndef"}); err != nil {
		t.Fatal(err)
	}
	hs.startTracked()
	before := hs.fakeState().PID

	from := hs.mark()
	hs.restart("x")
	hs.waitChanges(from, "x", "stopping", "not-started+", "starting+", "running+")
	s := hs.fakeState()
	if s.PID == before {
		t.Errorf("the process %d was not replaced", before)
	}
	if b := s.Buffers[1]; b.Version != 7 || b.Text != "abc\ndef" {
		t.Errorf("buffer after Restart = %+v, want version 7 and the whole text", b)
	}
	tr.checkProcesses(t, 2, 1)
	if log := hs.log.String(); strings.Contains(log, logSIGTERM) {
		t.Errorf("SIGTERM was sent to an extension that exits on shutdown:\n%s", log)
	}
}

// 起動中の拡張機能も、止めてから起動する。
func TestRestartStarting(t *testing.T) {
	tr := newTracked(t, "", modeNoInit, modeNormal)
	hs := newHarness(t, []Spec{tr.spec}, func(c *Config) {
		c.InitTimeout = time.Minute
		c.ShutdownTimeout = 50 * time.Millisecond
	}, true)
	hs.h.Activate(ext.ActivationTextObject, "x.obj")
	// スクリプトがプロセス ID を記録し、2 回目の起動が次の動き方になるのを待つ。
	hs.waitLog("fake extension started mode=" + modeNoInit)
	hs.restart("x")
	hs.waitChanges(0, "x", "starting", "stopping", "not-started+", "starting+", "running+")
	tr.checkProcesses(t, 2, 1)
}

// 再起動待ちの拡張機能は、残りの待ち時間を待たずに起動する。
//
// req: FR-505
func TestRestartWhileWaiting(t *testing.T) {
	tr := newTracked(t, "", modeNormal)
	hs := newHarness(t, []Spec{tr.spec}, longDelay, true)
	hs.startTracked()
	from := hs.mark()
	hs.crash("x")
	hs.waitChanges(from, "x", "restart-wait")
	hs.restart("x")
	hs.waitChanges(from, "x", "restart-wait", "not-started+", "starting+", "running+")
	tr.checkProcesses(t, 2, 1)
}

// 再起動の待ち時間が過ぎてから、supervise が次の起動へ移すまでの間に指示が来ても、自動の再起動のプロセスを起動せずに従う。
func TestRestartAfterDelayElapsed(t *testing.T) {
	const delay = 100 * time.Millisecond
	tr := newTracked(t, "", modeNormal)
	hs := newHarness(t, []Spec{tr.spec}, func(c *Config) {
		c.RestartDelay = delay
		c.MaxRestartDelay = delay
		c.MaxFailures = 1000
	}, true)
	hs.startTracked()
	e := hs.h.exts["x"]
	for range 100 {
		hs.crash("x")
		from := hs.mark()
		hs.h.mu.Lock()
		if e.state != StateRestartWait {
			// 異常をまだ処理していないか、もう起動した。稼働中になるのを待ってやり直す。
			hs.h.mu.Unlock()
			for hs.state("x") != StateRunning {
				time.Sleep(time.Millisecond)
			}
			continue
		}
		// ロックを持ったまま待ち時間を過ぎさせ、supervise がロックを待っているところへ指示を出す。
		time.Sleep(2 * delay)
		starts := len(tr.pids(t))
		hs.h.restartLocked(e)
		hs.h.mu.Unlock()
		deadline := time.Now().Add(waitTimeout)
		for time.Now().Before(deadline) && hs.state("x") != StateRunning {
			time.Sleep(time.Millisecond)
		}
		hs.waitEvent("the restarted extension to run", func(ev Event) bool {
			sc, ok := ev.(*StateChange)
			return ok && sc.State == StateRunning && sc.ByRestart
		})
		if got := hs.changesSince(from, "x"); slices.Contains(got, "starting") {
			t.Errorf("state changes = %v; an automatic restart started before the user's restart", got)
		}
		tr.checkProcesses(t, starts+1, 1)
		return
	}
	t.Fatal("could not observe the restart wait")
}

// 起動し直したプロセスが稼働中になる前に異常で終わったら、その再起動待ちだけを起動し直しによる変化とし、後は自動の再起動に任せる。
// 連続の失敗の回数は、起動し直しで 0 に戻る。
func TestRestartFails(t *testing.T) {
	tr := newTracked(t, "", modeExit)
	hs := newHarness(t, []Spec{tr.spec}, nil, true)
	// MaxFailures は 3 である。
	fail := []string{"starting+", "restart-wait+", "starting", "restart-wait", "starting", "restart-wait", "disabled"}
	hs.restart("x")
	hs.waitChanges(0, "x", fail...)
	hs.mu.Lock()
	for _, ev := range hs.events {
		if sc, ok := ev.(*StateChange); ok && sc.State == StateRestartWait && !errors.Is(sc.Err, errExited) {
			t.Errorf("reason of %s = %v, want exited", sc.State, sc.Err)
		}
	}
	hs.mu.Unlock()

	from := hs.mark()
	hs.restart("x")
	hs.waitChanges(from, "x", fail...)
	tr.checkProcesses(t, 6, 0)
}

// 稼働中から起動し直したときも、止めたことを失敗に数えず、連続の失敗の回数を 0 に戻す。
//
// req: FR-505
func TestRestartResetsFailures(t *testing.T) {
	tr := newTracked(t, "", modeNormal)
	hs := newHarness(t, []Spec{tr.spec}, nil, true)
	hs.startTracked()
	crash := func() {
		t.Helper()
		from := hs.mark()
		hs.crash("x")
		hs.waitChanges(from, "x", "restart-wait", "starting", "running")
	}
	// MaxFailures は 3 なので、数え直さなければ、起動し直した後の 1 回目の失敗で無効になる。
	crash()
	crash()
	from := hs.mark()
	hs.restart("x")
	hs.waitChanges(from, "x", "stopping", "not-started+", "starting+", "running+")
	crash()
	crash()
	from = hs.mark()
	hs.crash("x")
	hs.waitChanges(from, "x", "restart-wait", "disabled")
}

// 止めている間に来た指示は、最後のものに従う。プロセスは二重に起動しない。
func TestRestartOverlap(t *testing.T) {
	restarted := []string{"not-started+", "starting+", "running+"}
	tests := []struct {
		name string
		// ops は、稼働中から順に呼ぶ指示である。1 つ目で停止中になる。
		ops []string
		// fileType は、起動の契機のファイルの種類である。空でなければ、その種類のバッファを開いておく。
		fileType string
		want     []string
		// starts は、起動するプロセスの数である。
		starts, alive int
	}{
		{"Restart", []string{"restart", "restart", "restart"}, "", restarted, 2, 1},
		{"Disable", []string{"restart", "disable"}, "", []string{"disabled"}, 1, 0},
		{"Reload", []string{"restart", "reload"}, "", []string{"not-started"}, 1, 0},
		{"ReloadFileType", []string{"restart", "reload"}, "go", []string{"not-started", "starting", "running"}, 2, 1},
		{"AfterDisable", []string{"disable", "restart"}, "", restarted, 2, 1},
		{"AfterReload", []string{"reload", "restart"}, "", restarted, 2, 1},
		{"DisableThenRestart", []string{"restart", "disable", "restart"}, "", restarted, 2, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tr := newTracked(t, tt.fileType, modeGated)
			hs := newHarness(t, []Spec{tr.spec}, func(c *Config) { c.ShutdownTimeout = time.Minute }, true)
			// Close を待たせないように、最後に終わってよいことにする（newHarness の後始末より先に動く）。
			t.Cleanup(func() { tr.openGate(t) })
			hs.startTracked()
			if tt.fileType != "" {
				if err := hs.h.OpenBuffer(BufferSnapshot{ID: 1, Version: 1, Text: "x", FileType: tt.fileType}); err != nil {
					t.Fatal(err)
				}
			}
			from := hs.mark()
			do := map[string]func(string) error{"restart": hs.h.Restart, "disable": hs.h.Disable, "reload": hs.h.Reload}
			for _, op := range tt.ops {
				if err := do[op]("x"); err != nil {
					t.Fatal(err)
				}
				if st := hs.state("x"); st != StateStopping {
					t.Fatalf("state after %s = %s, want stopping", op, st)
				}
			}
			// 止めている間の操作は、待たずに失敗する。
			if _, err := hs.h.Send("x", methodState, nil, SendOptions{}); !errors.Is(err, ErrUnavailable) {
				t.Errorf("Send while stopping: %v, want ErrUnavailable", err)
			}
			tr.openGate(t)
			hs.waitChanges(from, "x", append([]string{"stopping"}, tt.want...)...)
			tr.checkProcesses(t, tt.starts, tt.alive)
		})
	}
}

// 起動し直したプロセスが稼働中になる前に Disable か Reload が来たら、その後の変化は起動し直しによるものにしない。
func TestRestartCancelledWhileStarting(t *testing.T) {
	for _, tt := range []struct {
		name string
		op   func(*Host, string) error
		want string
	}{
		{"Disable", (*Host).Disable, "disabled"},
		{"Reload", (*Host).Reload, "not-started"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tr := newTracked(t, "", modeNoInit)
			hs := newHarness(t, []Spec{tr.spec}, func(c *Config) {
				c.InitTimeout = time.Minute
				c.ShutdownTimeout = 50 * time.Millisecond
			}, true)
			hs.restart("x")
			if err := tt.op(hs.h, "x"); err != nil {
				t.Fatal(err)
			}
			hs.waitChanges(0, "x", "starting+", "stopping", tt.want)
			tr.checkProcesses(t, -1, 0)

			// 次に起動の契機か指示で起動したときの区別も、前の指示から引き継がない。
			from := hs.mark()
			if tt.want == "not-started" {
				hs.h.Activate(ext.ActivationTextObject, "x.obj")
				hs.waitChanges(from, "x", "starting")
			}
		})
	}
}

// 再起動待ちから起動し直す途中の Disable でも、プロセスを残さずに無効になる。
func TestRestartWhileWaitingThenDisable(t *testing.T) {
	tr := newTracked(t, "", modeNormal)
	hs := newHarness(t, []Spec{tr.spec}, longDelay, true)
	hs.startTracked()
	from := hs.mark()
	hs.crash("x")
	hs.waitChanges(from, "x", "restart-wait")
	hs.restart("x")
	if err := hs.h.Disable("x"); err != nil {
		t.Fatal(err)
	}
	// supervise が次を起動する前なら再起動待ちから、起動した後なら停止中を経て、無効になる。
	hs.waitState("x", StateDisabled)
	if st := hs.state("x"); st != StateDisabled {
		t.Errorf("state = %s, want disabled", st)
	}
	tr.checkProcesses(t, -1, 0)
}

// 起動し直しの途中に Host を閉じたら、新しいプロセスを起動せずに終わる。
func TestRestartThenClose(t *testing.T) {
	tr := newTracked(t, "", modeGated)
	hs := newHarness(t, []Spec{tr.spec}, func(c *Config) { c.ShutdownTimeout = time.Minute }, true)
	t.Cleanup(func() { tr.openGate(t) })
	hs.startTracked()
	hs.restart("x")
	closed := make(chan error, 1)
	go func() { closed <- hs.h.Close() }()
	<-hs.h.ctx.Done()
	if err := hs.h.Restart("x"); !errors.Is(err, ErrClosed) {
		t.Errorf("Restart after Close = %v, want ErrClosed", err)
	}
	tr.openGate(t)
	select {
	case err := <-closed:
		if err != nil {
			t.Errorf("Close = %v", err)
		}
	case <-time.After(waitTimeout):
		t.Fatal("Close did not return")
	}
	tr.checkProcesses(t, 1, 0)
}

// 止め終わった時点で Host が閉じ始めていたら、起動中へ移さない。
func TestRestartClosingGuard(t *testing.T) {
	tr := newTracked(t, "", modeNormal)
	hs := newHarness(t, []Spec{tr.spec}, nil, true)
	e := hs.h.exts["x"]
	hs.h.mu.Lock()
	hs.h.closing = true
	e.after = stopRestart
	hs.h.stoppedLocked(e)
	st, r := e.state, e.run
	hs.h.closing = false
	hs.h.mu.Unlock()
	if st != StateNotStarted || r != nil {
		t.Errorf("state = %s (run %v), want not-started without a process", st, r)
	}
	if err := hs.h.Close(); err != nil {
		t.Fatal(err)
	}
	tr.checkProcesses(t, 0, 0)
}

// shutdown も SIGTERM も無視する拡張機能でも、SIGKILL で終わらせてから次を起動する。
func TestRestartUnresponsive(t *testing.T) {
	tr := newTracked(t, "", modeStubborn, modeNormal)
	hs := newHarness(t, []Spec{tr.spec}, func(c *Config) {
		c.ShutdownTimeout = 100 * time.Millisecond
		c.TerminateTimeout = 100 * time.Millisecond
	}, true)
	hs.startTracked()
	from := hs.mark()
	hs.restart("x")
	hs.waitChanges(from, "x", "stopping", "not-started+", "starting+", "running+")
	hs.waitLog(logSIGTERM)
	hs.waitLog(logSIGKILL)
	tr.checkProcesses(t, 2, 1)
}

// 指示と異常終了を無作為な順で重ねても、固まらず、二重に起動せず、最後の Restart で稼働中になる。
func TestRestartRandomOverlap(t *testing.T) {
	seed := uint64(time.Now().UnixNano())
	t.Logf("seed %d", seed)
	rnd := rand.New(rand.NewPCG(seed, 0)) //nolint:gosec // テストの順序を決めるだけの乱数である。
	tr := newTracked(t, "go", modeNormal)
	hs := newHarness(t, []Spec{tr.spec}, func(c *Config) {
		c.RestartDelay = time.Millisecond
		c.MaxFailures = 1000
	}, true)
	if err := hs.h.OpenBuffer(BufferSnapshot{ID: 1, Version: 1, Text: "x", FileType: "go"}); err != nil {
		t.Fatal(err)
	}
	for range 60 {
		var err error
		switch rnd.IntN(5) {
		case 0, 1:
			err = hs.h.Restart("x")
		case 2:
			err = hs.h.Reload("x")
		case 3:
			err = hs.h.Disable("x")
		case 4:
			// 稼働中でなければ失敗してよい。戻った後に、残りのリクエストが新しいプロセスへ届くことは無い。
			_ = hs.h.Call(ctx, "x", methodExit, nil, 100*time.Millisecond, nil)
		}
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Duration(rnd.IntN(10)) * time.Millisecond)
	}
	hs.restart("x")
	deadline := time.Now().Add(waitTimeout)
	for hs.state("x") != StateRunning {
		if time.Now().After(deadline) {
			t.Fatalf("state = %s, want running", hs.state("x"))
		}
		time.Sleep(time.Millisecond)
	}
	if s := hs.fakeState(); s.Buffers[1].Text != "x" {
		t.Errorf("buffers after Restart = %v", s.Buffers)
	}
	tr.checkProcesses(t, -1, 1)
	if err := hs.h.Close(); err != nil {
		t.Fatal(err)
	}
	tr.checkProcesses(t, -1, 0)
}

// 起動の契機 socket の拡張機能を起動し直すと、待ち受けを新しいプロセスへ引き継ぐ。
// 再起動待ちの間に本体が受け付けた接続は、閉じずに新しいプロセスへ引き継ぐ。
func TestRestartSocket(t *testing.T) {
	path := socketPath(t)
	hs := newHarness(t, []Spec{socketSpec(t, "mcp")}, func(c *Config) {
		c.SocketPath = path
		longDelay(c)
	}, true)

	// 接続が無くても起動する。
	hs.restart("mcp")
	hs.waitChanges(0, "mcp", "starting+", "running+")
	pid1, n := answer(t, path)
	if n != 0 {
		t.Errorf("inherited %d connections, want 0", n)
	}

	from := hs.mark()
	hs.restart("mcp")
	hs.waitChanges(from, "mcp", "stopping", "not-started+", "starting+", "running+")
	pid2, n := answer(t, path)
	if pid2 == pid1 || n != 0 {
		t.Errorf("after Restart: pid %d (inherited %d), want a new process with 0 connections", pid2, n)
	}

	from = hs.mark()
	hs.crash("mcp")
	hs.waitChanges(from, "mcp", "restart-wait")
	c, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	deadline := time.Now().Add(waitTimeout)
	for pending := 0; pending == 0; {
		if time.Now().After(deadline) {
			t.Fatal("the host did not accept the connection")
		}
		time.Sleep(time.Millisecond)
		hs.h.mu.Lock()
		pending = len(hs.h.sock.pending)
		hs.h.mu.Unlock()
	}
	hs.restart("mcp")
	hs.waitChanges(from, "mcp", "restart-wait", "not-started+", "starting+", "running+")
	_ = c.SetReadDeadline(time.Now().Add(waitTimeout))
	line, err := bufio.NewReader(c).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}
	var pid3 int
	if _, err := fmt.Sscanf(line, "%d %d\n", &pid3, &n); err != nil {
		t.Fatalf("answer to the pending connection = %q: %v", line, err)
	}
	if pid3 == pid2 || n != 1 {
		t.Errorf("pending connection answered by pid %d (inherited %d), want a new process with 1 connection", pid3, n)
	}
}

// acceptedConn は、acceptLoop が受け付けた接続の代わりに acceptedLocked へ渡す接続を作り、接続した側と受け付けた側を返す。
// 本体が待ち受けている path と同じディレクトリの、別の待ち受けで作るので、受け付ける順序をテストで決められる。
func acceptedConn(t *testing.T, path string) (client net.Conn, accepted *net.UnixConn) {
	t.Helper()
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: filepath.Join(filepath.Dir(path), "other.sock"), Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	client, err = net.Dial("unix", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	accepted, err = ln.AcceptUnix()
	if err != nil {
		t.Fatal(err)
	}
	return client, accepted
}

// 停止中に受け付けて残した接続は、最後の指示が Disable か Reload なら、プロセスを起動せずに閉じる。
func TestStopSocketClosesAcceptedConnection(t *testing.T) {
	tests := []struct {
		name string
		// after は、停止中の Disable か Reload が替える移り先である。
		after stopTarget
		want  string
	}{{"Disable", stopDisable, "disabled"}, {"Reload", stopReload, "not-started"}}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := socketPath(t)
			hs := newHarness(t, []Spec{socketSpec(t, "mcp")}, func(c *Config) { c.SocketPath = path }, true)
			client, accepted := acceptedConn(t, path)

			// ロックを持っている間は、起動の goroutine は takeSocketFiles へ進めない。
			e := hs.h.exts["mcp"]
			hs.h.mu.Lock()
			hs.h.restartLocked(e)
			hs.h.restartLocked(e)
			hs.h.acceptedLocked(hs.h.sock, accepted)
			pending := len(hs.h.sock.pending)
			// 停止中の Host.Disable と Host.Reload が、ロックの中で行うことと同じである。
			hs.h.requestStopLocked(e, tt.after)
			hs.h.mu.Unlock()
			if pending != 1 {
				t.Fatalf("pending connections while stopping = %d, want 1", pending)
			}

			hs.waitChanges(0, "mcp", "starting+", "stopping", tt.want)
			_ = client.SetReadDeadline(time.Now().Add(waitTimeout))
			if data, err := io.ReadAll(client); err != nil || len(data) != 0 {
				t.Errorf("read from the accepted connection = %q, %v; want EOF without an answer", data, err)
			}
			if strings.Contains(hs.log.String(), "fake extension started") {
				t.Error("a process was started for the stopped extension")
			}
		})
	}
}

// 1 回目の起動し直しの goroutine が本体の Accept を止める前に、2 回目の指示が来ても、
// 本体が受け付けた接続は、止めるプロセスに渡さず、閉じずに、最後に起動するプロセスへ引き継ぐ。
func TestRestartSocketAcceptedBeforeStop(t *testing.T) {
	tests := []struct {
		name string
		// between は、接続を、2 回の Restart の間（起動中）に受け付けることを表す。偽なら 2 回の後（停止中）に受け付ける。
		between bool
	}{{"Starting", true}, {"Stopping", false}}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := socketPath(t)
			hs := newHarness(t, []Spec{socketSpec(t, "mcp")}, func(c *Config) { c.SocketPath = path }, true)

			client, accepted := acceptedConn(t, path)

			// ロックを持っている間は、起動の goroutine は takeSocketFiles へ進めない。
			e := hs.h.exts["mcp"]
			hs.h.mu.Lock()
			hs.h.restartLocked(e)
			if tt.between {
				hs.h.acceptedLocked(hs.h.sock, accepted)
			}
			hs.h.restartLocked(e)
			if !tt.between {
				hs.h.acceptedLocked(hs.h.sock, accepted)
			}
			hs.h.mu.Unlock()

			hs.waitChanges(0, "mcp", "starting+", "stopping", "not-started+", "starting+", "running+")
			_ = client.SetReadDeadline(time.Now().Add(waitTimeout))
			line, err := bufio.NewReader(client).ReadString('\n')
			if err != nil {
				t.Fatalf("answer to the accepted connection = %q: %v", line, err)
			}
			var pid, n int
			if _, err := fmt.Sscanf(line, "%d %d\n", &pid, &n); err != nil {
				t.Fatalf("answer to the accepted connection = %q: %v", line, err)
			}
			if running, _ := answer(t, path); pid != running || n != 1 {
				t.Errorf("accepted connection answered by pid %d (inherited %d), want the running process %d with 1 connection", pid, n, running)
			}
		})
	}
}
