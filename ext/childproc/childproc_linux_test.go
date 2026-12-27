//go:build linux

package childproc_test

import (
	"errors"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext/childproc"
)

// 渡した関数を、どの goroutine から呼んでも同じスレッドの上で呼び、戻り値をそのまま返す。
//
// スレッドを固定しなければ、f の中で眠って goroutine がスレッドを手放し、その間にほかの goroutine が CPU を使うと、
// ランタイムは別のスレッドで再開しうる。固定していれば、眠る長さと CPU を使う長さによらず、同じスレッドで再開する。
// このため、下の時間は固定を外した誤りを見つけやすくするだけで、遅い機械でも、正しいコードを失敗にはしない。
func TestOnSpawnThread(t *testing.T) {
	want := errors.New("boom")
	if err := childproc.OnSpawnThread(func() error { return want }); !errors.Is(err, want) {
		t.Errorf("OnSpawnThread = %v, want %v", err, want)
	}

	const n = 20
	tids := make([]int, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			if err := childproc.OnSpawnThread(func() error {
				time.Sleep(time.Millisecond)
				tids[i] = syscall.Gettid()
				return nil
			}); err != nil {
				t.Errorf("OnSpawnThread = %v, want nil", err)
			}
			for start := time.Now(); time.Since(start) < 5*time.Millisecond; {
				continue // CPU を使い続け、眠っている f のスレッドをほかの goroutine に使わせる
			}
		})
	}
	wg.Wait()
	for i, tid := range tids {
		if tid == 0 || tid != tids[0] {
			t.Errorf("%d 番目のスレッド = %d, want %d", i, tid, tids[0])
		}
	}
}
