package ui

import (
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/testenv"
)

// 記号が長く並ぶ本文の整形の時間が、長さの 2 乗で伸びない（#768）。
//
// 同じ長さの普通の本文を続けて整形した CPU の時間の何倍かで見る（testenv.CPUTime）。
// 倍数が limit を超えたときは、普通の本文から測り直し、3 回とも超えたときだけ落とす。
func TestFormatMarkdownGrowth(t *testing.T) {
	const (
		size  = 200_000
		limit = 15
	)
	measure := func(s string) time.Duration {
		return testenv.CPUTime(t, func() { FormatMarkdown(s, 78) })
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
