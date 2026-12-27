//go:build linux

package childproc_test

import (
	"errors"
	"sync"
	"syscall"
	"testing"

	"github.com/piplupflipper/vi-imitation/ext/childproc"
)

// 渡した関数を、どの goroutine から呼んでも同じスレッドの上で呼び、戻り値をそのまま返す。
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
				tids[i] = syscall.Gettid()
				return nil
			}); err != nil {
				t.Errorf("OnSpawnThread = %v, want nil", err)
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
