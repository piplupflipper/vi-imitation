package ui

import (
	"runtime"
	"syscall"
	"testing"
	"time"
)

// threadCPU は、いまのスレッドが使った CPU の時間を返す。
func threadCPU(t *testing.T) time.Duration {
	t.Helper()
	var u syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_THREAD, &u); err != nil {
		t.Fatal(err)
	}
	return time.Duration(u.Utime.Nano() + u.Stime.Nano())
}

// 記号が長く並ぶ本文の整形の時間が、長さの 2 乗で伸びない（#768）。
//
// 秒数の上限で見ると、遅い機械、負荷、競合の検出（-race）で落ちるので、同じ長さの普通の本文を続けて整形した時間の何倍かで見る。
// 機械の速さと -race の遅さは、両方の時間に掛かるので倍数には出ない。ほかのプロセスに待たされた時間は、スレッドの CPU の時間に入らない。
// 倍数が limit を超えたときは、普通の本文から測り直し、3 回とも超えたときだけ落とす。
func TestFormatMarkdownGrowth(t *testing.T) {
	const (
		size  = 200_000
		limit = 15
	)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	measure := func(s string) time.Duration {
		start := threadCPU(t)
		FormatMarkdown(s, 78)
		return threadCPU(t) - start
	}
	plain := longInput{before: "word `code` word "}.text(size)
	base := measure(plain)
	for _, in := range longInputs {
		times := max(in.times, 1)
		s := in.text(size * times)
		ratio := float64(measure(s)) / float64(base) / float64(times)
		for try := 1; try < 3 && ratio > limit; try++ {
			base = measure(plain)
			ratio = float64(measure(s)) / float64(base) / float64(times)
		}
		t.Logf("%s: 普通の本文の %.1f 倍", in.name, ratio)
		if ratio > limit {
			t.Errorf("%s: %d バイトの整形に、同じ長さの普通の本文の %.0f 倍の時間がかかった, want %d 倍以下", in.name, len(s), ratio, limit)
		}
	}
}
