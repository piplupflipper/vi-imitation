package command

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/testenv"
)

// 10000 件ずつの並びでも、SetHistories は件数の 2 乗の時間にならない（元の形は 10000 件で約 0.37 秒かかった）。
//
// 元の形（uniqueHistoryRef）で同じ並びの重複を 1 回除いた CPU の時間の、4 分の 1 以下であることで見る（testenv.CPUTime）。
// 超えたときは両方を測り直し、3 回とも超えたときだけ落とす。
//
// req: FR-449
func TestSetHistoriesGrowth(t *testing.T) {
	big := make([]HistoryEntry, 10000)
	for i := range big {
		big[i] = HistoryEntry{Text: fmt.Sprint("echo ", i), Delim: ':', Time: time.Unix(int64(i), 0)}
	}
	s := setup(t, "|abc")
	var got, ref time.Duration
	for range 3 {
		got = testenv.CPUTime(t, func() { s.SetHistories(big, slices.Clone(big), s.historySize()) })
		ref = testenv.CPUTime(t, func() { uniqueHistoryRef(big) })
		if 4*got <= ref {
			t.Logf("SetHistories %v、元の形 %v", got, ref)
			return
		}
	}
	t.Errorf("%d 件ずつの SetHistories に %v かかった, want 元の形の %v の 4 分の 1 以下", len(big), got, ref)
}
