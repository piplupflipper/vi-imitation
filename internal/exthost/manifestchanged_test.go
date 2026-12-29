package exthost

import (
	"errors"
	"io"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/piplupflipper/vi-imitation/ext"
)

// 宣言ファイルが変わった拡張機能を起動しないこと（Config.ManifestChanged、ErrManifestChanged。基本設計 5.6）を確かめる。

// changedFlag は、Config.ManifestChanged に、テストが決めた値を返させる。
type changedFlag struct{ atomic.Bool }

func (f *changedFlag) config(c *Config) { c.ManifestChanged = func(*Spec) bool { return f.Load() } }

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

// 起動の契機でも問い合わせでも、プロセスを起動せずに無効にし、その後の契機では何も起きない。
// 宣言ファイルが元に戻れば、Reload の後に起動する。
//
// req: FR-524
func TestManifestChangedNotStarted(t *testing.T) {
	var changed changedFlag
	changed.Store(true)
	tr := newTracked(t, "", modeNormal)
	hs := newHarness(t, []Spec{tr.spec}, changed.config, true)
	if err := hs.h.Call(ctx, "x", methodState, nil, callTimeout, nil); !errors.Is(err, ErrUnavailable) {
		t.Errorf("Call = %v, want ErrUnavailable", err)
	}
	hs.waitChanges(0, "x", "starting", "disabled")
	hs.checkRefused(0)
	if started := hs.h.Activate(ext.ActivationTextObject, "x.obj"); len(started) != 0 {
		t.Errorf("Activate started %v", started)
	}
	tr.checkProcesses(t, 0, 0)

	changed.Store(false)
	from := hs.mark()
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
	var changed changedFlag
	tr := newTracked(t, "", modeNormal)
	hs := newHarness(t, []Spec{tr.spec}, changed.config, true)
	hs.startTracked()
	changed.Store(true)
	from := hs.mark()
	hs.crash("x")
	hs.waitChanges(from, "x", "restart-wait", "starting", "disabled")
	hs.checkRefused(from)
	tr.checkProcesses(t, 1, 0)
}

// 確かめてから起動するまでの間に変わっていれば、起動したプロセスを、稼働中にせずに終わらせる。
//
// req: FR-524
func TestManifestChangedWhileStarting(t *testing.T) {
	var checks atomic.Int32
	tr := newTracked(t, "", modeNormal)
	hs := newHarness(t, []Spec{tr.spec}, func(c *Config) {
		c.ManifestChanged = func(*Spec) bool { return checks.Add(1) > 1 }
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
	var changed changedFlag
	changed.Store(true)
	path := socketPath(t)
	hs := newHarness(t, []Spec{socketSpec(t, "m")}, func(c *Config) {
		changed.config(c)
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
