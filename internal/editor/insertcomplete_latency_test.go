package editor

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
)

// TestInsertCompleteKeyLatency1000 は、候補 1000 個の答え（big0000〜big0999）の一覧を出している間に、0 と <BS> を交互に打ったときの、
// キーを端末の入力に置いてから、そのキーで変わった画面を描き終えるまでの時間を測る（#683 の受入条件。要件定義 8.1 の応答の基準）。
// 0 は本体の絞り込みだけ（「候補はすべて」の答え）、<BS> は中身が答えを求めたときに戻るので問い合わせ直し、届いた 1000 個の答えを
// 当てて描き直す（答えの当てと描き直しは次のキーの前に済ませ、キーの応答には含めない）。最初の 20 回を捨てて 300 回を測る。
// 報告する値: p50、p99（300 回の値を昇順に並べた 297 番目）、最大（ms）。
// 負荷で揺れるので、環境変数 VI_COMPLETE_LATENCY が空なら飛ばす（make check では測らない）。
//
//	VI_COMPLETE_LATENCY=1 go test -run TestInsertCompleteKeyLatency1000 -v ./internal/editor
func TestInsertCompleteKeyLatency1000(t *testing.T) {
	if os.Getenv("VI_COMPLETE_LATENCY") == "" {
		t.Skip("VI_COMPLETE_LATENCY が空")
	}
	drawn := make(chan string, 256)
	term := newFakeTerm()
	term.w, term.h = 80, 24
	term.onDraw = func() {
		select {
		case drawn <- term.screen():
		default:
		}
	}
	h := startInsertCompleteTerm(t, term, "\n", Config{})
	h.keys("ibig")
	h.eventually("1000 個", func() bool { return strings.Count(imenuOf(h.e).items, ",")+1 == ext.MaxCompletionItems })
	steps := []struct {
		key editcmd.Key
		// ruler は、そのキーの後のステータス行の位置である。
		ruler string
	}{{editcmd.Rune('0'), " 1,5 "}, {editcmd.Special(editcmd.CodeBackspace), " 1,4 "}}
	const warm, n = 20, 300
	var ds []time.Duration
	for i := range warm + n {
		s := steps[i%2]
		time.Sleep(20 * time.Millisecond) // 前のキーの問い直しの答えを当てて描き終える
		for len(drawn) > 0 {
			<-drawn
		}
		start := time.Now()
		h.term.in <- TermEvent{Key: s.key}
		h.sent++
		for scr := range drawn {
			if strings.Contains(scr, s.ruler) {
				break
			}
		}
		if i >= warm {
			ds = append(ds, time.Since(start))
		}
	}
	slices.Sort(ds)
	ms := func(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }
	t.Logf("n=%d p50=%.3f ms p99=%.3f ms max=%.3f ms", len(ds), ms(ds[len(ds)/2]), ms(ds[(len(ds)*99+99)/100-1]), ms(ds[len(ds)-1]))
}
