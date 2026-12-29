package testenv

import (
	"runtime"
	"syscall"
	"testing"
	"time"
)

// CPUTime は、f を呼ぶ間に、呼び出し元のスレッドが使った CPU の時間を返す。
//
// 計算の時間が、入力の大きさの 2 乗で伸びないことを、同じ機械で測った別の計算との比で確かめるのに使う。
// 秒数の上限で見ると、遅い機械、負荷、競合の検出（-race）で落ちる（#768、#1116）。比なら、機械の速さと -race の遅さは両方に掛かり、
// ほかのプロセスに待たされた時間は、スレッドの CPU の時間に入らない。f が起こした goroutine の時間は入らない。
func CPUTime(t testing.TB, f func()) time.Duration {
	t.Helper()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	start := threadCPU(t)
	f()
	return threadCPU(t) - start
}

// threadCPU は、いまのスレッドが使った CPU の時間を返す。
func threadCPU(t testing.TB) time.Duration {
	t.Helper()
	var u syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_THREAD, &u); err != nil {
		t.Fatal(err)
	}
	return time.Duration(u.Utime.Nano() + u.Stime.Nano())
}
