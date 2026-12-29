package exthost

import (
	"context"
	"errors"
	"io"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/rpc"
)

// 宣言ファイルが変わった拡張機能を起動しないことと、確かめが戻らないときの扱い（Config.CheckManifest。基本設計 5.6）を確かめる。

// manifestCheck は、テストが結果と、戻る時点を決める Config.CheckManifest である。
type manifestCheck struct {
	// changed は、変わったと答えるかである。
	changed atomic.Bool
	// stuck は、true の間に呼んだものを、answer を受け取るか ctx が終わるまで戻さない。応答の止まったファイルシステムの代わりである。
	stuck  atomic.Bool
	answer chan struct{}
	// waiting は、戻さずに待たせた回数である。
	waiting atomic.Int32
}

func newManifestCheck() *manifestCheck { return &manifestCheck{answer: make(chan struct{})} }

func (m *manifestCheck) config(c *Config) {
	c.CheckManifest = func(ctx context.Context, _ *Spec) error {
		if m.stuck.Load() {
			m.waiting.Add(1)
			select {
			case <-m.answer:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		if m.changed.Load() {
			return ErrManifestChanged
		}
		return nil
	}
}

// waitStuck は、確かめを 1 回待たせるまで待つ。
func (m *manifestCheck) waitStuck(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(waitTimeout)
	for m.waiting.Load() < 1 {
		if time.Now().After(deadline) {
			t.Fatal("no manifest check is waiting")
		}
		time.Sleep(time.Millisecond)
	}
}

// release は、待たせている 1 回を戻し、この後の呼び出しは待たせない。
func (m *manifestCheck) release() {
	m.stuck.Store(false)
	m.answer <- struct{}{}
}

// checkRefused は、from 番目以降の最後の状態の変化が、ErrManifestChanged による無効であることを確かめる。
func (hs *harness) checkRefused(from int) {
	hs.t.Helper()
	hs.mu.Lock()
	defer hs.mu.Unlock()
	for _, ev := range slices.Backward(hs.events[from:]) {
		if sc, ok := ev.(*StateChange); ok {
			if sc.State != StateDisabled || !errors.Is(sc.Err, ErrManifestChanged) {
				hs.t.Errorf("last change = %s (%v), want disabled by ErrManifestChanged", sc.State, sc.Err)
			}
			return
		}
	}
	hs.t.Error("no state change")
}

// waitRestartRefused は、RestartRefused が届くまで待ち、その理由を返す。
func (hs *harness) waitRestartRefused() error {
	hs.t.Helper()
	return hs.waitEvent("restart refused", func(ev Event) bool { _, ok := ev.(*RestartRefused); return ok }).(*RestartRefused).Err
}

// 起動の契機でも問い合わせでも、プロセスを起動せずに無効にし、その後の契機では何も起きない。問い合わせの誤りは理由を包む。
// 宣言ファイルが元に戻れば、Reload の後に起動する。
//
// req: FR-524
func TestManifestChangedNotStarted(t *testing.T) {
	m := newManifestCheck()
	m.changed.Store(true)
	tr := newTracked(t, "", modeNormal)
	hs := newHarness(t, []Spec{tr.spec}, m.config, true)
	for range 2 {
		if err := hs.h.Call(ctx, "x", methodState, nil, callTimeout, nil); !errors.Is(err, ErrUnavailable) || !errors.Is(err, ErrManifestChanged) {
			t.Errorf("Call = %v, want ErrUnavailable and ErrManifestChanged", err)
		}
	}
	hs.waitChanges(0, "x", "starting", "disabled")
	hs.checkRefused(0)
	if started := hs.h.Activate(ext.ActivationTextObject, "x.obj"); len(started) != 0 {
		t.Errorf("Activate started %v", started)
	}
	from := hs.mark()
	hs.restart("x")
	hs.waitChanges(from, "x", "starting+", "disabled+")
	hs.checkRefused(from)
	tr.checkProcesses(t, 0, 0)

	m.changed.Store(false)
	from = hs.mark()
	if err := hs.h.Reload("x"); err != nil {
		t.Fatal(err)
	}
	hs.waitChanges(from, "x", "not-started")
	hs.startTracked()
	tr.checkProcesses(t, 1, 1)
}

// 異常で終わった後の再起動でも、待ち時間の後に確かめて起動しない。
//
// req: FR-524
func TestManifestChangedAfterCrash(t *testing.T) {
	m := newManifestCheck()
	tr := newTracked(t, "", modeNormal)
	hs := newHarness(t, []Spec{tr.spec}, m.config, true)
	hs.startTracked()
	m.changed.Store(true)
	from := hs.mark()
	hs.crash("x")
	hs.waitChanges(from, "x", "restart-wait", "starting", "disabled")
	hs.checkRefused(from)
	tr.checkProcesses(t, 1, 0)
}

// 連続の失敗の上限に達したときに宣言ファイルが変わっていれば、Restart でも戻らないので、そのことを無効の理由にする。
//
// req: FR-524
func TestManifestChangedAtLastFailure(t *testing.T) {
	m := newManifestCheck()
	tr := newTracked(t, "", modeNormal)
	hs := newHarness(t, []Spec{tr.spec}, func(c *Config) { m.config(c); c.MaxFailures = 1 }, true)
	hs.startTracked()
	m.changed.Store(true)
	from := hs.mark()
	hs.crash("x")
	hs.waitChanges(from, "x", "restart-wait", "disabled")
	hs.checkRefused(from)
}

// 確かめてから起動するまでの間に変わっていれば、起動したプロセスを、稼働中にせずに終わらせる。
//
// req: FR-524
func TestManifestChangedWhileStarting(t *testing.T) {
	var checks atomic.Int32
	tr := newTracked(t, "", modeNormal)
	hs := newHarness(t, []Spec{tr.spec}, func(c *Config) {
		c.CheckManifest = func(context.Context, *Spec) error {
			if checks.Add(1) > 1 {
				return ErrManifestChanged
			}
			return nil
		}
	}, true)
	hs.h.Activate(ext.ActivationTextObject, "x.obj")
	hs.waitChanges(0, "x", "starting", "disabled")
	hs.checkRefused(0)
	tr.checkProcesses(t, -1, 0)
}

// 起動の契機 socket の拡張機能でも起動せず、受け付けた接続を閉じる。
//
// req: FR-524
func TestManifestChangedSocket(t *testing.T) {
	m := newManifestCheck()
	m.changed.Store(true)
	path := socketPath(t)
	hs := newHarness(t, []Spec{socketSpec(t, "m")}, func(c *Config) {
		m.config(c)
		c.SocketPath = path
	}, true)
	for range 2 {
		if line, err := dialLine(t, path); !errors.Is(err, io.EOF) {
			t.Errorf("read = %q, %v; want EOF", line, err)
		}
	}
	hs.waitChanges(0, "m", "starting", "disabled")
	hs.checkRefused(0)
}

// 動いている拡張機能の Restart は、宣言ファイルが変わっていれば、プロセスを止めずに、そのことを知らせる。
//
// req: FR-505, FR-524
func TestRestartRefusedByManifest(t *testing.T) {
	m := newManifestCheck()
	tr := newTracked(t, "", modeNormal)
	hs := newHarness(t, []Spec{tr.spec}, m.config, true)
	hs.startTracked()
	m.changed.Store(true)
	from := hs.mark()
	hs.restart("x")
	if err := hs.waitRestartRefused(); !errors.Is(err, ErrManifestChanged) {
		t.Errorf("reason = %v, want ErrManifestChanged", err)
	}
	hs.fakeState() // 前のプロセスが応答する
	hs.waitChanges(from, "x")
	tr.checkProcesses(t, 1, 1)
}

// 確かめが戻らない間、Restart はすぐに戻り、プロセスは動き続け、問い合わせは停止中と同じく断る。
// Restart を重ねても、確かめるのも起動し直すのも 1 回である。
//
// req: FR-505, FR-524
func TestRestartWhileChecking(t *testing.T) {
	m := newManifestCheck()
	tr := newTracked(t, "", modeNormal)
	hs := newHarness(t, []Spec{tr.spec}, m.config, true)
	hs.startTracked()
	m.stuck.Store(true)
	from := hs.mark()
	hs.restart("x")
	m.waitStuck(t)
	hs.restart("x")
	if err := hs.h.Call(ctx, "x", methodState, nil, callTimeout, nil); !errors.Is(err, ErrUnavailable) {
		t.Errorf("Call while checking = %v, want ErrUnavailable", err)
	}
	if st := hs.state("x"); st != StateRunning {
		t.Errorf("state while checking = %s, want running", st)
	}
	m.release()
	hs.waitChanges(from, "x", "stopping", "not-started+", "starting+", "running+")
	if n := m.waiting.Load(); n != 1 {
		t.Errorf("checks that waited = %d, want 1", n)
	}
	tr.checkProcesses(t, 2, 1)
}

// 確かめが戻らない間も、前のプロセスは動いているので、保存の前の処理（SendWillSave）は前のプロセスへ届く（基本設計 5.6）。
// 同じ間の Send は、停止中と同じく断る。
//
// req: FR-505
func TestWillSaveWhileChecking(t *testing.T) {
	m := newManifestCheck()
	tr := newTracked(t, "", modeNormal)
	tr.spec.Manifest.SaveHook = true
	hs := newHarness(t, []Spec{tr.spec}, m.config, true)
	if err := hs.h.OpenBuffer(snapshot(1, "", buffer.New("a"))); err != nil {
		t.Fatal(err)
	}
	hs.startTracked()
	m.stuck.Store(true)
	hs.restart("x")
	m.waitStuck(t)
	if _, err := hs.h.Send("x", ext.MethodMotionResolve, ext.MotionResolveParams{Buffer: 1}, SendOptions{}); !errors.Is(err, ErrUnavailable) {
		t.Errorf("Send while checking = %v, want ErrUnavailable", err)
	}
	if _, err := hs.h.SendWillSave("x", ext.BufferWillSaveParams{Buffer: 1}, SendOptions{Tag: "save"}); err != nil {
		t.Fatalf("SendWillSave while checking = %v", err)
	}
	qr := hs.waitEvent("the result of buffer/willSave", func(ev Event) bool {
		q, ok := ev.(*QueryResult)
		return ok && q.Tag == "save"
	}).(*QueryResult)
	// 偽の拡張機能は buffer/willSave を知らないので、届けば MethodNotFound で答える。届かなければ、別の誤り（ErrUnavailable）になる。
	var re *rpc.Error
	if !errors.As(qr.Err, &re) || re.Code != rpc.CodeMethodNotFound {
		t.Errorf("result = %v, want the answer of the extension", qr.Err)
	}
	m.release()
}

// 確かめの途中にほかの指示か異常が来たら、後の指示か、そのときの状態に従う。
//
// req: FR-505, FR-524
func TestRestartInterruptedWhileChecking(t *testing.T) {
	for _, tt := range []struct {
		name string
		do   func(*harness)
		// before は、do だけで起きる変化、after は、その後に確かめが戻ったときに起きる変化である。released は、確かめを戻すかである。
		before, after []string
		released      bool
		starts, alive int
	}{
		{"Disable", func(hs *harness) { _ = hs.h.Disable("x") }, []string{"stopping", "disabled"}, nil, false, 1, 0},
		{"Reload", func(hs *harness) { _ = hs.h.Reload("x") }, []string{"stopping", "not-started"}, nil, false, 1, 0},
		{
			"異常終了",
			func(hs *harness) {
				hs.h.mu.Lock()
				conn := hs.h.exts["x"].run.conn
				hs.h.mu.Unlock()
				_ = conn.Call(ctx, methodExit, nil, nil)
			},
			[]string{"restart-wait"},
			[]string{"not-started+", "starting+", "running+"},
			true, 2, 1,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := newManifestCheck()
			tr := newTracked(t, "", modeNormal)
			hs := newHarness(t, []Spec{tr.spec}, func(c *Config) { m.config(c); longDelay(c) }, true)
			hs.startTracked()
			m.stuck.Store(true)
			from := hs.mark()
			hs.restart("x")
			m.waitStuck(t)
			tt.do(hs)
			hs.waitChanges(from, "x", tt.before...)
			if tt.released {
				m.release()
			}
			hs.waitChanges(from, "x", slices.Concat(tt.before, tt.after)...)
			tr.checkProcesses(t, tt.starts, tt.alive)
		})
	}
}

// 確かめが戻らないときは、期限（InitTimeout）で待つのをやめる。動いているものは止めず、起動するものは異常として数える。
//
// req: FR-505, FR-524
func TestManifestCheckTimeout(t *testing.T) {
	m := newManifestCheck()
	tr := newTracked(t, "", modeNormal)
	hs := newHarness(t, []Spec{tr.spec}, func(c *Config) { m.config(c); longDelay(c) }, true)
	hs.startTracked()
	m.stuck.Store(true)
	from := hs.mark()
	hs.restart("x")
	if err := hs.waitRestartRefused(); !errors.Is(err, ErrManifestCheck) || errors.Is(err, ErrManifestChanged) {
		t.Errorf("reason = %v, want ErrManifestCheck", err)
	}
	m.stuck.Store(false)
	hs.fakeState()
	hs.waitChanges(from, "x")

	hs.crash("x")
	hs.waitChanges(from, "x", "restart-wait")
	m.stuck.Store(true)
	hs.restart("x")
	hs.waitChanges(from, "x", "restart-wait", "not-started+", "starting+", "restart-wait+")
	hs.waitEvent("the reason of the failed start", func(ev Event) bool {
		sc, ok := ev.(*StateChange)
		return ok && sc.State == StateRestartWait && errors.Is(sc.Err, ErrManifestCheck)
	})
	tr.checkProcesses(t, 1, 0)
}

// 確かめが戻らない間に Host を閉じても、期限を待たずに戻る。起動の前と、Restart で止める前のどちらでも同じである。
//
// req: FR-524
func TestCloseWhileCheckingManifest(t *testing.T) {
	for _, running := range []bool{false, true} {
		m := newManifestCheck()
		tr := newTracked(t, "", modeNormal)
		hs := newHarness(t, []Spec{tr.spec}, func(c *Config) { m.config(c); c.InitTimeout = time.Hour }, true)
		if running {
			hs.startTracked()
		}
		m.stuck.Store(true)
		hs.restart("x")
		m.waitStuck(t)
		done := make(chan error, 1)
		go func() { done <- hs.h.Close() }()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("running=%v: Close = %v", running, err)
			}
		case <-time.After(waitTimeout):
			t.Fatalf("running=%v: Close did not return", running)
		}
		tr.checkProcesses(t, -1, 0)
	}
}
