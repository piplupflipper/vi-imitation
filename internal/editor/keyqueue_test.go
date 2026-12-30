package editor

import (
	"math/rand"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/editcmd"
)

// 列から取り出すことと、取り出した入力を列の先頭へ戻すこと（putBack）は、列の残りを動かさず、複製もしない。
// 割り当て（jk）の途中で外れるキー（ja）が続くと、2 個取り出して 1 個戻すことを繰り返すので、残りを複製すると、
// 手間が溜まったキーの数の 2 乗になる（PR #1074 の再レビューの推奨 1）。
// 動かしていないことは、最後の入力のアドレスが変わらないことで確かめる。
func TestKeyQueuePutBackKeepsRest(t *testing.T) {
	c := &clientView{}
	any1 := func(*clientView) bool { return true }
	q := newKeyQueue()
	const n = 2000
	for i := range n {
		q.push(keyInput{c: c, key: editcmd.Rune(rune('a' + i%26))})
	}
	last := &q.items[n-1]
	taken := 0
	for len(q.items) > 2 {
		q.popFor(any1)
		in, _ := q.popFor(any1)
		q.putBack(in)
		taken++
		if at := &q.items[len(q.items)-1]; at != last {
			t.Fatalf("%d 回目の取り出しと戻しで、列の残り %d 個を動かした", taken, len(q.items))
		}
		if got := q.items[0]; !got.putBack || got.key != in.key {
			t.Fatalf("%d 回目に戻した先頭 = %+v, want %+v", taken, got, in)
		}
	}
	if taken != n-2 {
		t.Errorf("取り出しと戻しの回数 = %d, want %d", taken, n-2)
	}
}

// keyQueue は、積む、取り出す、戻す、捨てるをどの順に混ぜても、入力を複製して持つ素直な列と同じ中身になる。
// 中断の印（clientView.intr）は、その client の <C-c> が列にあるときだけ立っている（#1152）。
func TestKeyQueueModel(t *testing.T) {
	rnd := rand.New(rand.NewSource(1)) //nolint:gosec // 再現できる入力を作るためで、秘密には使わない
	clients := []*clientView{{}, {}, {}}
	for round := range 300 {
		q := newKeyQueue()
		for _, c := range clients {
			c.intr.Store(false)
		}
		var model, taken []keyInput
		next := 0
		for step := range 200 {
			c := clients[rnd.Intn(len(clients))]
			op := rnd.Intn(20)
			switch {
			case op < 7:
				for range 1 + rnd.Intn(4) {
					in := keyInput{c: c, key: editcmd.Rune(rune('a' + next%26)), mouseRow: next}
					next++
					if rnd.Intn(8) == 0 {
						in.key = interruptKey
						q.pushInterrupt(in, new(atomic.Bool), &c.intr)
					} else {
						q.push(in)
					}
					model = append(slices.Clone(model), in)
				}
			case op < 15:
				// 1 つの client のキーを止め、残りの client の最初の入力を取り出す。
				allowed := func(x *clientView) bool { return x != c }
				if op < 11 {
					allowed = func(*clientView) bool { return true }
				}
				got, ok := q.popFor(allowed)
				i := slices.IndexFunc(model, func(x keyInput) bool { return allowed(x.c) })
				if ok != (i >= 0) || ok && got != model[i] {
					t.Fatalf("round %d、step %d: popFor = %+v, %v、want %d 番目の %+v", round, step, got, ok, i, model)
				}
				if ok {
					model = slices.Delete(slices.Clone(model), i, i+1)
					taken = append(taken, got)
					q.syncInterrupt(got.c)
				}
			case op < 18:
				n := min(len(taken), 1+rnd.Intn(3))
				back := slices.Clone(taken[len(taken)-n:])
				taken = taken[:len(taken)-n]
				q.putBack(back...)
				for i := range back {
					back[i].putBack = true
				}
				model = slices.Concat(back, model)
			case op == 18:
				drop := func(x keyInput) bool { return x.c == c }
				if rnd.Intn(2) == 0 {
					q.drop(c)
				} else {
					drop = func(x keyInput) bool { return x.c == c && x.mouseRow%2 == 0 }
					q.dropDest(drop)
				}
				model = slices.DeleteFunc(slices.Clone(model), drop)
			default:
				k := editcmd.Rune('a' + rnd.Int31n(26))
				if rnd.Intn(2) == 0 {
					k = interruptKey
				}
				q.dropThrough(k, c)
				if end := slices.IndexFunc(model, func(x keyInput) bool { return x.c == c && x.key == k }); end >= 0 {
					var kept []keyInput
					for i, x := range model {
						if i > end || x.c != c {
							kept = append(kept, x)
						}
					}
					model = kept
				}
			}
			if !slices.Equal(q.items, model) {
				t.Fatalf("round %d、step %d（操作 %d）: 列 = %+v\nwant %+v", round, step, op, q.items, model)
			}
			for i, x := range clients {
				if want := slices.ContainsFunc(model, func(in keyInput) bool { return in.c == x && in.interrupts() }); x.intr.Load() != want {
					t.Fatalf("round %d、step %d（操作 %d）: client %d の中断の印 = %v, want %v", round, step, op, i, !want, want)
				}
			}
			if room := q.frontRoom(); slices.ContainsFunc(q.front[:room], func(x keyInput) bool { return x != keyInput{} }) {
				t.Fatalf("round %d、step %d: 空きに入力が残る", round, step)
			}
		}
	}
}
