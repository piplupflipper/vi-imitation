package mux

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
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
// #476 で、結果の直後に書いた依頼も探索を待たずに引き受けること（先回りの待ち）、hc events の最初の行がどの形でも、先回りの待ちを
// 使わない基準の mod より引き受けが遅くならないこと、処理できない依頼の印が残っても待ちがすぐ戻り続けないことを足した。
// #498 で、窓を開いたタブから別のタブへ移ると窓を隠して端末を残し、戻ると同じ端末を同じ大きさと位置の窓に出し直すこと、隠している間に
// 本体が閉じる・端末が終わる・出し直しが投げる・元のタブが閉じられたときに端末を残さず次の窓が開くこと、行って戻るを続けて繰り返すこと、
// 割ったタブから開いた窓、別のタブに窓が 2 つあるときを足した。
// #570 で、大きさ（size）のある split の後に、計算した px で pane.resize を呼び、右、左（入れ替えの後）、下で新しいペインが狙いの桁と行に
// なること、仮の 1 桁から測り直して 2 回目で合わせ、次の split は測った 1 桁で 1 回で合わせること、大きさが無ければ呼ばないこと、
// pane.resize が誤りになる・逆に動く・元の端末の桁と行を知らないときも、割ったペインを返すこと、新しい端末がペインに合わせる前の桁
// （200 桁、80 桁）を返す間はそれを使わず、合わせ終わらなければ動かさないこと、フォーカスを合わせるより先に戻すことを足した。
// #642 で、本体が pane/open の cells から作る小数の size で割らせると、新しいペインが頼んだ桁数（行数）以上、2 足した桁数以下
// （上限に当たるときは上限）になることを、mod の 1 桁の見込みが外れる場面を含めて足した（mod は変えていない。PR #646 のレビューの推奨 1 と
// 再レビューの必須 1）。
// #735 で、restore のある left の split の後に、新しいペイン（版）と元のペイン（ファイル）が狙いの桁になること（「木、版、ファイル」の並びで
// 版を閉じて開き直すことを 3 回くり返し、閉じた版の幅が木へ全部渡る、木とファイルに分かれる、ファイルへ全部渡る、木が無い、偽の hc の 1 回が
// 90 ms で版のペインが依頼の後に閉じる、1 桁が見込みと違う、開いている間に境目を動かした、の各場面で、ファイルと木は閉じる直前の桁のまま、
// 版は 1 桁の内）、閉じた後に画面の幅が変わったら（0.7、0.85、0.95 倍）木を動かさずに比で分けること、利用者が版を直接閉じても木が戻ることと、
// server が閉じた後の広がった幅を覚えても木を潰さないこと（PR #739 のレビューの必須 1）、前の版のペインが割った後に閉じる場面でも閉じ切るのを
// 待ってから割ること（推奨 2）、開き直して 0.3 秒後に閉じることを 5 回くり返しても結果の diag から作った幅で合うこと（再レビューの必須 1）、
// 1 桁が見込みより小さく左隣を狭めすぎたら戻すこと（再レビューの推奨 1）、前の版のペインが閉じなければ待った後に合わせずに割ること、restore を読まない mod では今までどおり半分で割ることを
// 足した。
// #736 で、resize の依頼で、「シェル、木、版、ファイル」の並びの木、版、ファイルを、木を合計の百分率、版とファイルを残りの半分ずつにでき
// （木は狙いの桁、版とファイルは 1 桁の内、シェルの幅とシェルと木の間の境目は変わらない。1 桁が見込みと違う、偽の hc の 1 回が約 90 ms、
// 版の幅より多く動かす、の場面を含む）、隣り合っていない端末と、ペインの無い端末を誤りにし、resize を知らない mod は unknown op をすぐ返し、
// resize の後に版を閉じて開き直しても resize の後の幅に戻ることを足した。PR #743 のレビューの必須 1 で、隣り合っていない並び（間にシェル、
// 逆の順、版と木の順、上下に割った列をまたぐ、木を 1 桁だけ広げる）を断り、どのペインも動かす前の桁のままであること（途中の境目を
// 動かした後に分かった場面を含む）と、1 桁 4〜6 px でも合うこと、版とファイル、木とファイルだけを指す場面を足した。PR #743 の
// 再レビューの必須 1 で、端末の桁の知らせが端末ごとに遅れても（150 ms、300 ms、400 ms）、隣り合っていれば断らずに狙いの桁にし、
// 間にシェルがあれば遅れがあっても断って元の桁に戻すことを足した。
// #793 で、2 台の PC の herdr app の mod（別々に読み込んだ 2 つ）を同じマシンに向けても、split と resize を 1 つの mod だけが処理すること
// （hc の 1 往復が、両方 80 ms、両方 160 ms（split だけ）、80 ms と 160 ms の場面）、互いの印を見て両方が降りても 1 つだけが引き受け直し、
// 1 つが処理している最中には引き受け直さず、引き受け直しが上限で止まること、終わった後と本体が待ちを打ち切った後に印が残らないこと、
// 引き受けの hc label が書けたのに誤りになっても 1 つだけが処理すること、降りる hc label が誤りなら引き受け直さないこと、古い mod が後から
// 印を上書きしたら新しい mod が降りること（この 3 つは PR #796 のレビューの推奨 1 と 3）、
// 中央のポップアップは今までどおり両方が処理すること、mod が 1 つのときの hc の呼び出しの回数と順が変わらないことを足した。くり返しの回数は
// CI の時間のために少なくしてあり、環境変数 MOD_TEST_PAIR_ROUNDS で増やせる。
//
// 確かめ（mod_test.mjs の CASES）ごとに、別の node と一時ディレクトリで、modTestParallel 個ずつ並べて流す（#479。1 つの node で
// 順に流すと、CI で約 280 秒かかっていた）。確かめごとのサブテストになるので、-run TestHerdrAppModNode/<確かめの名前> で 1 つだけ流せる。
// node が無ければ飛ばす。CI（環境変数 CI がある）では、飛ばさずに失敗にする（GitHub Actions の ubuntu-latest には node がある）。
//
// req: FR-334, FR-325, FR-450, FR-451, FR-473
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
	names, err := modTestNames(string(list))
	if err != nil {
		t.Fatal(err)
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
				// 手元で一部を流すための MOD_TEST_ONLY を渡さない（残っていると、名前の合わない確かめが流れずに通る。PR #482 のレビューの推奨 2）。
				cmd.Env = slices.DeleteFunc(os.Environ(), func(kv string) bool { return strings.HasPrefix(kv, "MOD_TEST_ONLY=") })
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

// modTestNames は、mod_test.mjs の --list の出力 out を、確かめの名前の列にする（PR #482 のレビューの推奨 2）。
// 空の行（名前の無い確かめ）、英数字と _ と - 以外を含む名前、重なった名前があるか、名前が 1 つも無ければ誤りを返す。
// 誤りにしないと、その確かめはサブテストにならないか、同じ名前の確かめがまとめて流れ、確かめが流れないまま通る。
func modTestNames(out string) ([]string, error) {
	var names []string
	seen := map[string]bool{}
	for i, line := range strings.Split(strings.TrimSuffix(out, "\n"), "\n") {
		valid := line != "" && strings.IndexFunc(line, func(r rune) bool {
			return (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '_' && r != '-'
		}) < 0
		if !valid {
			return nil, fmt.Errorf("mod_test.mjs --list の %d 行目 %q は確かめの名前でない", i+1, line)
		}
		if seen[line] {
			return nil, fmt.Errorf("mod_test.mjs --list の確かめの名前 %q が重なっている", line)
		}
		seen[line] = true
		names = append(names, line)
	}
	if len(names) == 0 {
		return nil, errors.New("mod_test.mjs --list に確かめが無い")
	}
	return names, nil
}

// --list の名前の確かめ（PR #482 のレビューの推奨 2）。
func TestModTestNames(t *testing.T) {
	if got, err := modTestNames("caseA\ncase-b_2\n"); err != nil || !slices.Equal(got, []string{"caseA", "case-b_2"}) {
		t.Errorf("modTestNames = %q, %v", got, err)
	}
	for _, out := range []string{"", "\n", "caseA\n\ncaseB\n", "caseA\ncaseA\n", "case A\n", "caseA\n\n"} {
		if got, err := modTestNames(out); err == nil {
			t.Errorf("modTestNames(%q) = %q, want 誤り", out, got)
		}
	}
}
