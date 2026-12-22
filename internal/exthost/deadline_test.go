package exthost

import (
	"testing"
	"time"
)

// deadline は、刻みどおりに時刻が進めば期限で切れ、刻みの間が大きく空いたら（本体が止まっていたら）数え直す。
func TestDeadline(t *testing.T) {
	const total, step = 2 * time.Second, 100 * time.Millisecond
	d := newDeadline(total)
	d.stop()
	now := d.last
	advance := func(by time.Duration) bool {
		now = now.Add(by)
		return d.expired(now)
	}
	for i := range 19 {
		if advance(step) {
			t.Fatalf("%v で切れた, want %v", time.Duration(i+1)*step, total)
		}
	}
	// 期限の直前に 1 分止まっていても切れず、続いた後に期限の全体を待つ
	if advance(time.Minute) {
		t.Fatal("止まっていた時間を数えて切れた")
	}
	for i := range 19 {
		if advance(step) {
			t.Fatalf("続いてから %v で切れた, want %v", time.Duration(i+1)*step, total)
		}
	}
	if !advance(step) {
		t.Error("期限で切れない")
	}
}
