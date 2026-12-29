package main

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/testenv"
)

// 大きなディレクトリ（このリポジトリ）のファイルの一覧を絞り込む時間が、候補の数にほぼ比例することを確かめる。
//
// 秒数の上限で見ると、遅い機械や負荷のある機械で落ちるので、候補を 10 倍にした 1 回と、元の候補の 10 回の、CPU の時間の比で見る
// （testenv.CPUTime）。候補の数の 2 乗の処理なら、比は 10 倍になる。超えたときは両方を測り直し、3 回とも超えたときだけ落とす。
// 1 回の絞り込みは 1 打鍵の間（100 ms）に収めたい。実際の時間は、-v を付けたときの出力で見る。
//
// req: FR-106
func TestFilterGrowthOnRepository(t *testing.T) {
	const times, limit = 10, 4
	root := filepath.Join("..", "..")
	_, l := pickFileLister()
	var labels []string
	if err := l(context.Background(), root, true, func(rel string) { labels = append(labels, "r0/"+rel) }); err != nil {
		t.Fatal(err)
	}
	// 候補を 10 倍に増やして、大きなリポジトリを模す。
	var many []string
	for i := range times {
		for _, s := range labels {
			many = append(many, fmt.Sprintf("r%d%s", i, s[2:]))
		}
	}
	for _, q := range []string{"e", "edpop", "internal editor popup.go"} {
		var one, all time.Duration
		n, few := 0, 0
		for try := 0; try == 0 || try < 3 && all > limit*one; try++ {
			one = testenv.CPUTime(t, func() {
				for range times {
					_, few = filter(labels, q, defaultLimit)
				}
			})
			all = testenv.CPUTime(t, func() { _, n = filter(many, q, defaultLimit) })
		}
		t.Logf("%d 件を %q で絞って %d 件: %v（%d 件を %d 回で %v）", len(many), q, n, all, len(labels), times, one)
		if n != times*few {
			t.Errorf("%q: 一致 %d 件, want %d の %d 倍", q, n, few, times)
		}
		if all > limit*one {
			t.Errorf("%q: %d 件の絞り込みに %v かかった, want %d 件の %d 回（%v）の %d 倍以下", q, len(many), all, len(labels), times, one, limit)
		}
	}
}
