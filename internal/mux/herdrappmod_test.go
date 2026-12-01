package mux

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"
)

// modTestParallel は、TestHerdrAppModNode が同時に動かす node の数である（#479）。
// 確かめはほぼ偽の herdr の待ち（sleep）で、2026-12-01 の手元の計測では、全体を 1 つの node で流した 277 秒のうち CPU を使ったのは約 2 秒だった。
// 並べても CPU の負荷はほとんど増えないので、go test の -parallel（GOMAXPROCS。CI の ubuntu-latest では 4）によらずに決める。
const modTestParallel = 8

// modTestCaseTimeout は、1 つの確かめの node の期限である。2026-12-01 の手元の計測で最も長い確かめは約 24 秒である。
const modTestCaseTimeout = 120 * time.Second

// herdr app の mod（herdr-app-mod/main.js）を、偽の herdr の上で node で動かして確かめる（herdr-app-mod/testdata/mod_test.mjs。#465）。
// 知らせのラベルで依頼を処理する間に探索の hc ls と hc get を打たないこと、処理の間に同じ端末へ書かれた次の依頼を見落とさないこと、
// 調べるための記録の行の文脈が並んだ処理で入れ替わらないこと、知らせを使えなければ探索で拾うことを見る。
// #469 で、探索の hc ls の途中に届いた知らせの依頼を探索の終わりを待たずに引き受けること、知らせで待てる間は探索の間隔を縮めないこと、
// 記録の書き出しを待たずに次の依頼に知らせで気づくこと、並んで動く探索が開いている途中の窓を閉じないことを足した。
// #473 で、中央のポップアップの窓の大きさを、見積もった画面の大きさに対する依頼の百分率にすること（全画面、左右に割った、上下に割った
// 場面で、画素が期待どおりで、繰り返し開いても変わらず、見積もった画面と偽の herdr app の本当のタブの領域を超えないこと、全画面を見た後は
// 割ったタブからも同じ画素で開くこと、画面が小さくなった・最大化を変えた・窓が切り詰められた・横か縦だけ狭めた・文字の大きさを変えた
// 後に、古い値で開くのが 1 回で収まること、上限、窓を出した後の取り直しが次の依頼を遅らせないこと）を足した。
// #477 で、窓を端末の領域の中央に置くこと（サイドバーが左、右、隠れている、畳まれているときに、窓の中心が端末の領域の中心になり、
// herdr app の窓の外へ出ず、同じ状態なら同じ位置で、窓が出るまでの長さが伸びないこと、測り直しの窓にも位置を渡すこと、layout() が投げる、
// 形が違う、Promise を返す、伸びる兄弟がある、窓が herdr app の窓より大きいときは位置を渡さずに窓を開くこと、長い材料から先に外す項目）を足した。
// #479 で、読み込んだ直後の最初の探索の途中に届いた知らせの依頼の処理の間にも、探索の hc ls を打たないことを足した。
//
// 確かめ（mod_test.mjs の CASES）ごとに、別の node と一時ディレクトリで、modTestParallel 個ずつ並べて流す（#479。1 つの node で
// 順に流すと、CI で約 280 秒かかっていた）。確かめごとのサブテストになるので、-run TestHerdrAppModNode/<確かめの名前> で 1 つだけ流せる。
// node が無ければ飛ばす。CI（環境変数 CI がある）では、飛ばさずに失敗にする（GitHub Actions の ubuntu-latest には node がある）。
//
// req: FR-334, FR-325
func TestHerdrAppModNode(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		if os.Getenv("CI") != "" {
			t.Fatalf("node が無い: %v", err)
		}
		t.Skipf("node が無い: %v", err)
	}
	const script, mod = "herdr-app-mod/testdata/mod_test.mjs", "herdr-app-mod/main.js"
	list, err := exec.CommandContext(t.Context(), node, script, mod, t.TempDir(), "--list").Output() //nolint:gosec // テストの道具を動かす
	if err != nil {
		t.Fatalf("node mod_test.mjs --list = %v", err)
	}
	names := strings.Fields(string(list))
	if len(names) == 0 {
		t.Fatal("確かめが無い")
	}
	sem := make(chan struct{}, modTestParallel)
	var wg sync.WaitGroup
	for _, name := range names {
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			// t.Run は、ほかの goroutine から同時に呼んでよい（testing の Run の説明）。t.Parallel は使わない（-parallel に縛られる）。
			t.Run(name, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(context.Background(), modTestCaseTimeout)
				defer cancel()
				cmd := exec.CommandContext(ctx, node, script, mod, t.TempDir(), "--case", name) //nolint:gosec // テストの道具を動かす
				out, err := cmd.CombinedOutput()
				t.Logf("%s", out)
				if err != nil {
					t.Fatalf("node mod_test.mjs --case %s = %v", name, err)
				}
			})
		})
	}
	wg.Wait()
}
