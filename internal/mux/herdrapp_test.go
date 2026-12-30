package mux

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/mux/muxtest"
)

// TestMain は、このテストの実行ファイルが偽の hc として起動されたら、偽の hc として動いて終わる（muxtest.RunIfHC）。
// テストを流す前に、端末多重化ソフトの判定に使う環境変数を外す（muxtest.ScrubMultiplexerEnv。本物の hc、tmux、herdr を呼ばない）。
func TestMain(m *testing.M) {
	muxtest.RunIfHC()
	muxtest.ScrubMultiplexerEnv()
	os.Exit(m.Run())
}

// newHerdrApp は、偽の hc を PATH に置き、端末 t7 にいる herdr app の層を Detect で作る。
func newHerdrApp(t *testing.T) (*HerdrApp, *muxtest.HC) {
	t.Helper()
	hc := muxtest.Install(t)
	m := Detect(envOf(map[string]string{"HC_TERMINAL_ID": "t7", "HC_TERMINAL_SOCKET": "/run/hc.sock", "PATH": os.Getenv("PATH")}))
	a, ok := m.(*HerdrApp)
	if !ok {
		t.Fatalf("Detect = %#v, want *HerdrApp", m)
	}
	return a, hc
}

// herdr app の中のペインの分割は、元の端末に依頼のラベルを書き、mod の結果のラベルを待って新しい端末の番地を返す。
// 依頼には向き、フォーカス、大きさ（#570）、作業ディレクトリと環境変数を包んだコマンドが入り、終わった後には依頼も結果も印も残らない。
// 大きさが 0 なら依頼の size も 0 である（mod は半分のまま開く）。
//
// req: FR-316
func TestHerdrAppSplitPane(t *testing.T) {
	for _, tc := range []struct {
		dir   Direction
		want  string
		focus bool
		size  int
	}{
		{Right, "right", true, 30},
		{Left, "left", false, 22},
		{Down, "down", true, 0},
	} {
		t.Run(tc.want, func(t *testing.T) {
			a, hc := newHerdrApp(t)
			hc.ServeMod(t, func(string, muxtest.Request) muxtest.Reply { return muxtest.Reply{Terminal: "t9"} })
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			pane, err := a.SplitPane(ctx, SplitOptions{
				Target:    "t8",
				Direction: tc.dir,
				Command:   Command{Args: []string{"/bin/vi-imitation", "-connect", "/s"}, Env: map[string]string{"B": "2", "A": "1"}, Dir: "/work"},
				Focus:     tc.focus,
				Size:      tc.size,
			})
			if err != nil || pane != "t9" {
				t.Fatalf("SplitPane = %q, %v; want t9, nil", pane, err)
			}
			got := hc.Served()
			if len(got) != 1 || got[0].Terminal != "t8" {
				t.Fatalf("依頼 = %+v, want 端末 t8 の依頼 1 つ", got)
			}
			want := muxtest.Request{
				ID: got[0].Request.ID, Op: "split", Direction: tc.want, Focus: tc.focus, Size: float64(tc.size),
				Argv: []string{"sh", "-c", herdrAppScript, "sh", "/work", a.Bin, "t8", got[0].Request.ID, "env", "A=1", "B=2", "/bin/vi-imitation", "-connect", "/s"},
			}
			if !reflect.DeepEqual(got[0].Request, want) {
				t.Errorf("依頼 = %+v, want %+v", got[0].Request, want)
			}
			if labels := hc.Labels(t, "t8"); len(labels) != 0 {
				t.Errorf("終わった後のラベル = %v, want なし", labels)
			}
		})
	}
}

// Keep（#584。pane/open の Anchor でカーソルのあるペインと別のペインを割る）があれば、依頼は Target の端末に書き、
// Focus が false のときだけ依頼の keep に Keep を入れる（mod がフォーカスを戻す先）。Focus が true か、Keep が Target と同じなら入れない。
//
// req: FR-393
func TestHerdrAppSplitPaneKeep(t *testing.T) {
	for _, tc := range []struct {
		name  string
		focus bool
		keep  string
		want  string
	}{
		{"keep", false, "t5", "t5"},
		{"focus", true, "t5", ""},
		{"same", false, "t8", ""},
		{"none", false, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, hc := newHerdrApp(t)
			hc.ServeMod(t, func(string, muxtest.Request) muxtest.Reply { return muxtest.Reply{Terminal: "t9"} })
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			opts := SplitOptions{Target: "t8", Direction: Left, Size: 22, Focus: tc.focus, Keep: tc.keep, Command: Command{Args: []string{"true"}}}
			if pane, err := a.SplitPane(ctx, opts); err != nil || pane != "t9" {
				t.Fatalf("SplitPane = %q, %v; want t9, nil", pane, err)
			}
			got := hc.Served()
			if len(got) != 1 || got[0].Terminal != "t8" || got[0].Request.Keep != tc.want || got[0].Request.Direction != "left" || got[0].Request.Size != 22 {
				t.Errorf("依頼 = %+v, want 端末 t8 に keep %q", got, tc.want)
			}
		})
	}
}

// Restore（#735）があれば、Left のときだけ依頼の restore に新しいペインと元のペインの桁と、閉じたペインの端末と、ほかのペインの桁を入れる。
// 右と下、New か Target が 0 のときは入れない（mod は今までどおり半分のまま開くか size で合わせる）。
// restore を読まない mod（偽の係は restore を見ずに番地だけを返す。古い mod に当たる）でも、分割は誤りにならない。
// 偽の hc の 1 回の呼び出しに 80〜100 ms を持たせ、実物に近い長さでも 1 回の依頼で済むことを見る。
//
// req: FR-450
func TestHerdrAppSplitPaneRestore(t *testing.T) {
	keep := SplitRestore{New: 84, Target: 172, Gone: "t9", Others: map[string]int{"t8": 39}}
	for _, tc := range []struct {
		name    string
		dir     Direction
		restore SplitRestore
		want    *muxtest.Restore
	}{
		{"left", Left, keep, &muxtest.Restore{New: 84, From: 172, Gone: "t9", Others: map[string]int{"t8": 39}}},
		{"left-no-gone", Left, SplitRestore{New: 84, Target: 172}, &muxtest.Restore{New: 84, From: 172}},
		{"right", Right, keep, nil},
		{"down", Down, keep, nil},
		{"zero-new", Left, SplitRestore{Target: 172, Gone: "t9"}, nil},
		{"zero-target", Left, SplitRestore{New: 84, Gone: "t9"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, hc := newHerdrApp(t)
			hc.Delay(t, 80*time.Millisecond, 100*time.Millisecond)
			hc.ServeMod(t, func(string, muxtest.Request) muxtest.Reply { return muxtest.Reply{Terminal: "t10"} })
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			opts := SplitOptions{Target: "t8", Direction: tc.dir, Transient: true, Restore: tc.restore, Command: Command{Args: []string{"true"}}}
			if pane, err := a.SplitPane(ctx, opts); err != nil || pane != "t10" {
				t.Fatalf("SplitPane = %q, %v; want t10, nil", pane, err)
			}
			got := hc.Served()
			if len(got) != 1 || got[0].Terminal != "t8" {
				t.Fatalf("依頼 = %+v, want 端末 t8 の依頼 1 つ", got)
			}
			if !reflect.DeepEqual(got[0].Request.Restore, tc.want) || got[0].Request.Size != 0 {
				t.Errorf("依頼の restore = %+v、size = %v, want %+v、0", got[0].Request.Restore, got[0].Request.Size, tc.want)
			}
		})
	}
}

// Cells（#642）があれば、依頼の size に、mod に狙わせる桁数（行数。herdrAppSplitTarget）を Whole に対する百分率に直した値を入れる。
// mod（fitSplit）が元の端末の桁 Whole から作る狙い round(Whole × size / 100) が、その桁数（行数）になることも確かめる。
// 狙いは、上限に収めた桁数 c に 1 足した c + 1 で、c + 1 が上限を超えるときだけ c である（PR #646 のレビューの推奨 1 と再レビューの必須 1）。
// Cells が無ければ、今までどおり Size のままである。
// caseSplitCells で始まる行は、mod_test.mjs の同じ名前の確かめが今の mod に送る size と同じ値で、そこで出来上がりが c 以上 c + 2 以下になる。
//
// req: FR-411
func TestHerdrAppSplitPaneCells(t *testing.T) {
	for _, tc := range []struct {
		name               string
		dir                Direction
		cells, whole, size int
		wantSize           float64
		wantTarget         int
		wantDirection      string
	}{
		{"right", Right, 40, 200, 60, 20.5, 41, "right"},
		{"割り切れない", Left, 37, 97, 60, 39.1753, 38, "left"},
		{"down", Down, 13, 50, 60, 28, 14, "down"},
		{"Size の上限", Right, 80, 200, 30, 30, 60, "right"},
		{"元のペインより大きい", Down, 80, 50, 99, 96, 48, "down"},
		{"Cells なし", Right, 0, 200, 30, 30, 60, "right"},
		{"caseSplitCellsDown25", Down, 13, 25, 60, 56, 14, "down"},
		{"caseSplitCellsRight75", Right, 38, 75, 60, 52, 39, "right"},
		{"caseSplitCellsRight80Plus2", Right, 38, 80, 60, 48.75, 39, "right"},
		{"caseSplitCellsRight298Cw8", Right, 147, 298, 0, 49.6644, 148, "right"},
		{"caseSplitCellsRight294Cw8", Right, 144, 294, 0, 49.3197, 145, "right"},
		{"caseSplitCellsDown198Ch16", Down, 97, 198, 0, 49.4949, 98, "down"},
		{"caseSplitCellsRight80Close", Right, 40, 80, 60, 51.25, 41, "right"},
		{"caseSplitCellsRight80Limit", Right, 60, 80, 50, 50, 40, "right"},
		{"caseSplitCellsLeft238", Left, 37, 238, 60, 15.9664, 38, "left"},
		{"caseSplitCellsDown60", Down, 13, 60, 60, 23.3333, 14, "down"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, hc := newHerdrApp(t)
			hc.ServeMod(t, func(string, muxtest.Request) muxtest.Reply { return muxtest.Reply{Terminal: "t9"} })
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			opts := SplitOptions{Target: "t8", Direction: tc.dir, Size: tc.size, Cells: tc.cells, Whole: tc.whole, Command: Command{Args: []string{"true"}}}
			if pane, err := a.SplitPane(ctx, opts); err != nil || pane != "t9" {
				t.Fatalf("SplitPane = %q, %v; want t9, nil", pane, err)
			}
			got := hc.Served()
			if len(got) != 1 || got[0].Request.Size != tc.wantSize || got[0].Request.Direction != tc.wantDirection {
				t.Fatalf("依頼 = %+v, want size %v、向き %s", got, tc.wantSize, tc.wantDirection)
			}
			// mod の fitSplit の狙い（Math.round((total * pct) / 100)）。
			if target := int(math.Round(float64(tc.whole) * got[0].Request.Size / 100)); target != tc.wantTarget {
				t.Errorf("mod の狙い = %d, want %d", target, tc.wantTarget)
			}
		})
	}
}

// mod がペインを割った後にフォーカスだけを移せなかったら、SplitPane は新しい端末の番地と ErrFocusAfterSplit を返す。
// mod の誤りは、その文言を含む誤りになる。
func TestHerdrAppSplitPaneErrors(t *testing.T) {
	a, hc := newHerdrApp(t)
	var mu sync.Mutex
	reply := muxtest.Reply{Terminal: "t9", FocusError: "pane not found"}
	hc.ServeMod(t, func(string, muxtest.Request) muxtest.Reply {
		mu.Lock()
		defer mu.Unlock()
		return reply
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	opts := SplitOptions{Target: "t8", Direction: Left, Command: Command{Args: []string{"true"}}}
	pane, err := a.SplitPane(ctx, opts)
	if pane != "t9" || !errors.Is(err, ErrFocusAfterSplit) {
		t.Errorf("SplitPane = %q, %v; want t9 と ErrFocusAfterSplit", pane, err)
	}

	mu.Lock()
	reply = muxtest.Reply{Error: "pane.split failed"}
	mu.Unlock()
	if pane, err = a.SplitPane(ctx, opts); pane != "" || err == nil || !strings.Contains(err.Error(), "pane.split failed") {
		t.Errorf("SplitPane = %q, %v; want mod の誤り", pane, err)
	}
}

// mod が入っていない（結果が届かない）ときは、期限で ErrHerdrAppNoReply を返し、依頼のラベルを取り下げる。
//
// req: FR-316
func TestHerdrAppNoMod(t *testing.T) {
	a, hc := newHerdrApp(t)
	setWithdrawContext(t, 0)
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	_, err := a.SplitPane(ctx, SplitOptions{Target: "t8", Command: Command{Args: []string{"true"}}})
	if !errors.Is(err, ErrHerdrAppNoReply) {
		t.Fatalf("SplitPane = %v, want ErrHerdrAppNoReply", err)
	}
	if keys := requestLabels(hc.Labels(t, "t8")); len(keys) != 0 {
		t.Errorf("依頼のラベル %v が残った", keys)
	}
}

// requestLabels は、labels のうち、依頼、結果、引き受けの印のラベルの名前を名前の順に返す。
func requestLabels(labels map[string]string) []string {
	var keys []string
	for _, k := range slices.Sorted(maps.Keys(labels)) {
		if strings.HasPrefix(k, HerdrAppRequestPrefix) || strings.HasPrefix(k, HerdrAppReplyPrefix) || strings.HasPrefix(k, herdrAppClaimPrefix) {
			keys = append(keys, k)
		}
	}
	return keys
}

// endOnDoneContext は、Done が初めて呼ばれたときに終わる ctx である。HerdrApp.ask では、watchLabels が hc events の ctx を作るときに
// 初めて呼ぶので、hc events を待つ間に ctx が終わったことを、時間に頼らずに真似る。
type endOnDoneContext struct {
	context.Context
	cancel context.CancelFunc
}

// Done は、ctx を終わらせてから、そのチャネルを返す。
func (c endOnDoneContext) Done() <-chan struct{} {
	c.cancel()
	return c.Context.Done()
}

// 依頼を書く前に ctx が終わっていれば、ErrHerdrAppNoReply を返し、書いていない依頼の取り下げで hc を呼ばない。
// 取り下げをすると、server の終わりで、順を待っていた操作の数だけ hc の待ちが足される（PR #1201 のレビューの推奨 1）。
// hc events を待つ間に ctx が終わったときも同じである。
//
// req: FR-316
func TestHerdrAppAskEndedContext(t *testing.T) {
	inner, cancelInner := context.WithCancel(t.Context())
	defer cancelInner()
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	expired, cancelExpired := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancelExpired()
	for _, tc := range []struct {
		name string
		ctx  context.Context
		want error
	}{
		{"取り消し", canceled, context.Canceled},
		{"期限", expired, context.DeadlineExceeded},
		{"hc events を待つ間", endOnDoneContext{inner, cancelInner}, context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, hc := newHerdrApp(t)
			setWithdrawContext(t, 0)
			_, err := a.SplitPane(tc.ctx, SplitOptions{Target: "t8", Command: Command{Args: []string{"true"}}})
			if !errors.Is(err, ErrHerdrAppNoReply) || !errors.Is(err, tc.want) {
				t.Errorf("SplitPane = %v, want ErrHerdrAppNoReply と %v", err, tc.want)
			}
			if calls := hc.Calls(t); len(calls) != 0 {
				t.Errorf("hc の呼び出し = %v, want なし", calls)
			}
		})
	}
}

// 待つ間に mod の引き受けを見ていれば、取り下げの hc get が期限を使い切って印を読めなくても、ErrHerdrAppSlow を返す。
// ErrHerdrAppNoReply にすると、mod が動いているのに、server が 1 分の間ポップアップを mod の窓に出さない（PR #1201 の再レビューの推奨 1）。
//
// req: FR-316
func TestHerdrAppGiveUpKeepsClaim(t *testing.T) {
	a, hc := newHerdrApp(t)
	hc.SetLabels(t, "t8", map[string]string{HerdrAppRequestPrefix + "1-1": "{}", herdrAppClaimPrefix + "1-1": "aaa"})
	setWithdrawContext(t, 1)
	err := a.giveUp(t.Context(), "t8", herdrAppRequest{ID: "1-1", Op: "split"}, true, context.DeadlineExceeded, nil)
	if !errors.Is(err, ErrHerdrAppSlow) || errors.Is(err, ErrHerdrAppNoReply) || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("giveUp = %v, want 期限の誤りを添えた ErrHerdrAppSlow", err)
	}
}

// 引き受けを待つ上限を過ぎたら、ErrHerdrAppNoReply と「引き受けなかった」という理由を返す。最後にラベルを読んだ後、取り下げで
// 読むまでの間に mod が引き受けていれば、ErrHerdrAppSlow を返し、理由も「引き受けなかった」と言わない（PR #1201 の再レビューの推奨 2）。
// 上限を 0 にして、最初に読んだときに過ぎたことにする。mod の印は、取り下げの hc get の直前（herdrAppWithdrawContext）に書く。
//
// req: FR-316
func TestHerdrAppClaimLimit(t *testing.T) {
	old := herdrAppClaimWait
	herdrAppClaimWait = 0
	t.Cleanup(func() { herdrAppClaimWait = old })
	const unclaimed = "no mod claimed the request in 0s"
	for _, tc := range []struct {
		name    string
		claimed bool
		want    error
		why     string
	}{
		{"引き受けなし", false, ErrHerdrAppNoReply, unclaimed},
		{"取り下げの直前に引き受けた", true, ErrHerdrAppSlow, "a mod claimed the request just as the 0s limit for a claim passed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, hc := newHerdrApp(t)
			setWithdrawContext(t, 0)
			withdraw := herdrAppWithdrawContext
			first := true
			herdrAppWithdrawContext = func(ctx context.Context) (context.Context, context.CancelFunc) {
				if first && tc.claimed {
					keys := requestLabels(hc.Labels(t, "t8"))
					if len(keys) != 1 {
						t.Errorf("取り下げの前の依頼のラベル = %v, want 1 個", keys)
					} else {
						hc.SetLabels(t, "t8", map[string]string{herdrAppClaimPrefix + strings.TrimPrefix(keys[0], HerdrAppRequestPrefix): "aaa"})
					}
				}
				first = false
				return withdraw(ctx)
			}
			_, err := a.SplitPane(t.Context(), SplitOptions{Target: "t8", Command: Command{Args: []string{"true"}}})
			if !errors.Is(err, tc.want) || !strings.Contains(err.Error(), tc.why) || (tc.claimed && strings.Contains(err.Error(), unclaimed)) {
				t.Errorf("SplitPane = %v, want 「%v」と理由「%s」", err, tc.want, tc.why)
			}
			if keys := requestLabels(hc.Labels(t, "t8")); len(keys) != 0 {
				t.Errorf("残ったラベル = %v, want なし", keys)
			}
		})
	}
}

// 依頼を書く hc label の途中で ctx が終わっても、結果を待つ間に終わったときと同じ誤りを返し、依頼を取り下げる
// （#1199。hc label の誤りをそのまま返していたときは、server が mod の案内を足さず、書けていた依頼のラベルも残った）。
// hc label が終わる前に mod が引き受けたか結果を書いていれば ErrHerdrAppSlow を、そうでなければ ErrHerdrAppNoReply を返す。
// 結果に新しいペインの端末があれば、hc kill で閉じる。取り下げの hc label が失敗したら、依頼が残ったかもしれないことを誤りに含める。
// hc label は、ラベルを書いた後に、ctx の終わりで止められるまで終わらない偽物にする。書いた印のファイルを見てから、mod の代わりに
// ラベルを書き、その後に ctx を終わらせる。
//
// req: FR-316
func TestHerdrAppRequestLabelInterrupted(t *testing.T) {
	const withdrawFailed = "could not withdraw the request"
	claim := func(id string) map[string]string {
		return map[string]string{herdrAppClaimPrefix + id: "aaa", herdrAppClaimPrefix + id + ".aaa": "1"}
	}
	reply := func(id string) map[string]string {
		return map[string]string{HerdrAppReplyPrefix + id: `{"id":"` + id + `","terminal":"t9"}`}
	}
	for _, tc := range []struct {
		name string
		// mod は、依頼が書かれた後に、mod が書くラベルを返す。nil なら何も書かない。
		mod func(id string) map[string]string
		// expired は、期限を使い切ったことにする取り下げの呼び出しの番号である（setWithdrawContext）。1 はラベルを読む hc get、
		// 2 は（結果が無いとき）依頼を消す hc label である。
		expired int
		want    error
		killed  []string
		left    int
		// failed は、取り下げの失敗が誤りに入るかである。
		failed bool
	}{
		{name: "引き受けなし", want: ErrHerdrAppNoReply},
		{name: "取り下げも失敗する", expired: 2, want: ErrHerdrAppNoReply, left: 1, failed: true},
		{name: "引き受けあり", mod: claim, want: ErrHerdrAppSlow},
		{name: "結果あり", mod: reply, want: ErrHerdrAppSlow, killed: []string{"t9"}},
		// 引き受けを読めなければ、見ていない扱いにする。mod ごとの印だけが残る。
		{name: "引き受けを読めない", mod: claim, expired: 1, want: ErrHerdrAppNoReply, left: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, hc := newHerdrApp(t)
			setWithdrawContext(t, tc.expired)
			dir := t.TempDir()
			marker, bin := filepath.Join(dir, "written"), filepath.Join(dir, "hc")
			// 依頼を書く hc label（値が JSON）だけを、書いた後に止める。ほかの呼び出しは、偽の hc に替わる。
			script := "#!/bin/sh\ncase \"$1 $3\" in\n\"label " + HerdrAppRequestPrefix + "\"*=\\{*) '" + a.Bin + "' \"$@\" && : > '" + marker + "'; exec sleep 60;;\nesac\nexec '" + a.Bin + "' \"$@\"\n"
			if err := os.WriteFile(bin, []byte(script), 0o700); err != nil { //nolint:gosec // テストの偽の hc
				t.Fatal(err)
			}
			a.Bin = bin

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := make(chan error, 1)
			go func() {
				_, err := a.SplitPane(ctx, SplitOptions{Target: "t8", Command: Command{Args: []string{"true"}}})
				done <- err
			}()
			var err error
			for wait := true; wait; {
				select {
				case err = <-done:
					wait = false
				case <-time.After(5 * time.Millisecond):
					if _, serr := os.Stat(marker); serr != nil || ctx.Err() != nil {
						continue
					}
					if tc.mod != nil {
						keys := requestLabels(hc.Labels(t, "t8"))
						if len(keys) != 1 {
							t.Fatalf("書いた後の依頼のラベル = %v, want 1 個", keys)
						}
						hc.SetLabels(t, "t8", tc.mod(strings.TrimPrefix(keys[0], HerdrAppRequestPrefix)))
					}
					cancel()
				}
			}
			other := ErrHerdrAppSlow
			if errors.Is(tc.want, ErrHerdrAppSlow) {
				other = ErrHerdrAppNoReply
			}
			if !errors.Is(err, tc.want) || errors.Is(err, other) || !errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), "hc label") {
				t.Errorf("SplitPane = %v, want hc label の誤りを添えた「%v」", err, tc.want)
			}
			if got := strings.Contains(err.Error(), withdrawFailed); got != tc.failed {
				t.Errorf("SplitPane = %v, 取り下げの失敗を含む = %v, want %v", err, got, tc.failed)
			}
			if killed := hc.Killed(t); !slices.Equal(killed, tc.killed) {
				t.Errorf("hc kill = %v, want %v", killed, tc.killed)
			}
			if keys := requestLabels(hc.Labels(t, "t8")); len(keys) != tc.left {
				t.Errorf("残ったラベル = %v, want %d 個", keys, tc.left)
			}
		})
	}
}

// 新しいペインのスクリプトは、自分の端末に依頼の番号のラベルを付け（mod が pane.split の戻り値に頼らずに見つける。#444）、
// 作業ディレクトリでコマンドを動かし、終わったら自分の端末を hc kill で終わらせて、同じ終了コードで終わる
// （pane.split の argv が対話のシェルの中で動いても、ペインを残さない。PR #441 のレビューの必須 3）。
// 自分の端末が依頼した元の端末と同じなら終わらせない。
//
// req: FR-316
func TestHerdrAppArgvClosesOwnTerminal(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "hc.log")
	bin := filepath.Join(dir, "hc")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\necho \"$@\" >> '"+log+"'\n"), 0o700); err != nil { //nolint:gosec // テストの偽の hc
		t.Fatal(err)
	}
	work := t.TempDir()
	for _, tc := range []struct {
		self string
		want string
	}{
		// 自分の端末に依頼の番号のラベルを付けてから動かし（#444）、終わったら自分の端末を終わらせる。
		{"t9", "label t9 " + HerdrAppSplitLabel + "=5-1\nkill t9\n"},
		{"t8", ""},
		{"", ""},
	} {
		_ = os.Remove(log)
		argv := herdrAppArgv(Command{Args: []string{"sh", "-c", `pwd > out; echo "$X" >> out; exit 3`}, Env: map[string]string{"X": "x"}, Dir: work}, bin, "t8", "5-1")
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		cmd := exec.CommandContext(ctx, argv[0], argv[1:]...) //nolint:gosec // テストで包んだコマンドを動かす
		cmd.Env = append(os.Environ(), "HC_TERMINAL_ID="+tc.self)
		err := cmd.Run()
		cancel()
		if ee, ok := errors.AsType[*exec.ExitError](err); !ok || ee.ExitCode() != 3 {
			t.Errorf("HC_TERMINAL_ID=%q: 終わり = %v, want 終了コード 3", tc.self, err)
		}
		if b, _ := os.ReadFile(filepath.Join(work, "out")); string(b) != work+"\nx\n" {
			t.Errorf("HC_TERMINAL_ID=%q: 出力 = %q, want 作業ディレクトリと環境変数", tc.self, b)
		}
		got, _ := os.ReadFile(log)
		if string(got) != tc.want {
			t.Errorf("HC_TERMINAL_ID=%q: hc の呼び出し = %q, want %q", tc.self, got, tc.want)
		}
	}
}

// setWithdrawContext は、テストの間、withdraw が hc を呼ぶときの ctx を、期限の無いものにする。expired は、始めから終わっている ctx を
// 渡す呼び出しの番号（1 から）で、その呼び出しが期限を使い切ったことにする。0 なら、どの呼び出しも偽の hc が終わるまで待つ。
// withdraw が消すものを、偽の hc が 1 回にかかる長さに依らずに確かめるためである（#1181）。返す関数は、withdraw が ctx を作った回数を返す。
func setWithdrawContext(t *testing.T, expired int) (calls func() int) {
	t.Helper()
	old := herdrAppWithdrawContext
	t.Cleanup(func() { herdrAppWithdrawContext = old })
	n := 0
	herdrAppWithdrawContext = func(ctx context.Context) (context.Context, context.CancelFunc) {
		n++
		cctx, cancel := context.WithCancel(ctx)
		if n == expired {
			cancel()
		}
		return cctx, cancel
	}
	return func() int { return n }
}

// 取り下げのときに hc を呼ぶ ctx には、herdrAppWithdrawWait 以内の期限がある（差し替えていない herdrAppWithdrawContext を見る）。
// 期限が無いと、応答しない hc を、ask と server の終わりがいつまでも待つ。
func TestHerdrAppWithdrawContextDeadline(t *testing.T) {
	ctx, cancel := herdrAppWithdrawContext(t.Context())
	defer cancel()
	latest := time.Now().Add(herdrAppWithdrawWait)
	if deadline, ok := ctx.Deadline(); !ok || deadline.After(latest) {
		t.Errorf("期限 = %v, %v; want %v 以前の期限（今から %v 以内）", deadline, ok, latest, herdrAppWithdrawWait)
	}
}

// 待ちを打ち切って取り下げるときの hc の期限は、1 回の呼び出しごとに付ける。hc get か hc kill が期限を使い切っても、最後の hc label を
// 呼び、依頼のラベルを消す（#1181。1 つの期限を分け合っていたときは、依頼が残り、mod が後から引き受けてペインを開けた）。
// hc get が期限を使い切ったときは、mod ごとの引き受けの印を読めないので、それだけが残る。
func TestHerdrAppWithdrawDeadlinePerCall(t *testing.T) {
	for _, tc := range []struct {
		name    string
		expired int
		calls   int
		want    map[string]string
	}{
		{"get", 1, 2, map[string]string{"x": "1", herdrAppClaimPrefix + "1-1.aaa": "1"}},
		{"kill", 2, 3, map[string]string{"x": "1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, hc := newHerdrApp(t)
			hc.SetLabels(t, "t8", map[string]string{
				HerdrAppRequestPrefix + "1-1": "{}", HerdrAppReplyPrefix + "1-1": `{"id":"1-1","terminal":"t9"}`,
				herdrAppClaimPrefix + "1-1": "aaa", herdrAppClaimPrefix + "1-1.aaa": "1", "x": "1",
			})
			calls := setWithdrawContext(t, tc.expired)
			// hc get が期限を使い切れば、引き受けを見ていない（claimed が false）。
			claimed, err := a.withdraw(t.Context(), "t8", HerdrAppRequestPrefix+"1-1", HerdrAppReplyPrefix+"1-1")
			if want := tc.expired != 1; err != nil || claimed != want {
				t.Errorf("withdraw = %v, %v; want %v, nil（hc label は成功した）", claimed, err, want)
			}
			if n := calls(); n != tc.calls {
				t.Errorf("期限を付けた回数 = %d, want %d（hc の呼び出しごと）", n, tc.calls)
			}
			if killed := hc.Killed(t); len(killed) != 0 {
				t.Errorf("hc kill = %v, want なし（期限を使い切った）", killed)
			}
			if labels := hc.Labels(t, "t8"); !reflect.DeepEqual(labels, tc.want) {
				t.Errorf("ラベル = %v, want %v", labels, tc.want)
			}
		})
	}
}

// 待ちを打ち切って取り下げるときに、mod が既に結果を書いていれば、開いたペインを hc kill で閉じ、依頼と結果のラベルを消す
// （PR #441 のレビューの推奨 3）。
func TestHerdrAppWithdrawClosesLatePane(t *testing.T) {
	a, hc := newHerdrApp(t)
	setWithdrawContext(t, 0)
	hc.SetLabels(t, "t8", map[string]string{
		HerdrAppRequestPrefix + "1-1": "{}", HerdrAppReplyPrefix + "1-1": `{"id":"1-1","terminal":"t9"}`,
		herdrAppClaimPrefix + "1-1": "other", "x": "1",
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := a.withdraw(ctx, "t8", HerdrAppRequestPrefix+"1-1", HerdrAppReplyPrefix+"1-1"); err != nil {
		t.Errorf("withdraw = %v", err)
	}
	if killed := hc.Killed(t); !slices.Equal(killed, []string{"t9"}) {
		t.Errorf("hc kill = %v, want [t9]", killed)
	}
	if labels := hc.Labels(t, "t8"); !reflect.DeepEqual(labels, map[string]string{"x": "1"}) {
		t.Errorf("ラベル = %v, want x だけ", labels)
	}
}

// 待ちを打ち切って取り下げるときに、mod ごとの引き受けの印もすべて消す（#793）。番号の前が同じだけの、ほかの依頼の印は消さない。
func TestHerdrAppWithdrawClearsModClaims(t *testing.T) {
	a, hc := newHerdrApp(t)
	setWithdrawContext(t, 0)
	other := map[string]string{
		HerdrAppRequestPrefix + "1-10": "{}", herdrAppClaimPrefix + "1-10": "aaa", herdrAppClaimPrefix + "1-10.aaa": "1",
	}
	labels := maps.Clone(other)
	maps.Copy(labels, map[string]string{
		HerdrAppRequestPrefix + "1-1": "{}", herdrAppClaimPrefix + "1-1": "bbb",
		herdrAppClaimPrefix + "1-1.aaa": "1", herdrAppClaimPrefix + "1-1.bbb": "1",
	})
	hc.SetLabels(t, "t8", labels)
	if _, err := a.withdraw(t.Context(), "t8", HerdrAppRequestPrefix+"1-1", HerdrAppReplyPrefix+"1-1"); err != nil {
		t.Errorf("withdraw = %v", err)
	}
	if got := hc.Labels(t, "t8"); !reflect.DeepEqual(got, other) {
		t.Errorf("ラベル = %v, want %v", got, other)
	}
}

// hc は、Detect のときに環境の PATH から決めた絶対パスで呼び、後で PATH が変わっても引き直さない（PR #441 のレビューの必須 1）。
// PATH に hc が無ければ、どの操作も hc を呼ばずに誤りを返す。
func TestHerdrAppBinFixedAtDetect(t *testing.T) {
	a, hc := newHerdrApp(t)
	if want := filepath.Join(hc.BinDir, "hc"); a.Bin != want {
		t.Fatalf("Bin = %q, want %q", a.Bin, want)
	}
	t.Setenv("PATH", t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := a.ClosePane(ctx, "t9"); err != nil {
		t.Fatalf("ClosePane = %v", err)
	}
	if killed := hc.Killed(t); !slices.Equal(killed, []string{"t9"}) {
		t.Errorf("hc kill = %v, want [t9]（Detect の hc で呼ぶ）", killed)
	}
	none, ok := Detect(envOf(map[string]string{"HC_TERMINAL_ID": "t7", "HC_TERMINAL_SOCKET": "/s", "PATH": t.TempDir()})).(*HerdrApp)
	if !ok || none.Bin != "" {
		t.Fatalf("Detect（PATH に hc なし）= %#v, want Bin が空の HerdrApp", none)
	}
	if err := none.ClosePane(ctx, "t9"); err == nil {
		t.Error("ClosePane（hc なし）= nil, want 誤り")
	}
}

// mod が引き受けた（引き受けの印を付けた）後は、引き受けを待つ上限（HerdrAppWait）を過ぎても「mod が入っていない」にせず、
// 結果か ctx の期限まで待つ。期限を過ぎたら ErrHerdrAppSlow（ErrHerdrAppNoReply ではない）を返す（#448 のレビューの推奨 1）。
// 引き受けなければ、引き受けを待つ上限で ErrHerdrAppNoReply を返す。
//
// req: FR-316
func TestHerdrAppSlowModAfterClaim(t *testing.T) {
	old := herdrAppClaimWait
	herdrAppClaimWait = 300 * time.Millisecond
	t.Cleanup(func() { herdrAppClaimWait = old })

	a, hc := newHerdrApp(t)
	var mu sync.Mutex
	delay := 900 * time.Millisecond
	hc.ServeMod(t, func(string, muxtest.Request) muxtest.Reply {
		mu.Lock()
		d := delay
		mu.Unlock()
		time.Sleep(d)
		return muxtest.Reply{Terminal: "t9"}
	})
	opts := SplitOptions{Target: "t8", Command: Command{Args: []string{"true"}}}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if pane, err := a.SplitPane(ctx, opts); err != nil || pane != "t9" {
		t.Fatalf("SplitPane（引き受けの後に遅い mod）= %q, %v; want t9, nil", pane, err)
	}

	mu.Lock()
	delay = 3 * time.Second
	mu.Unlock()
	short, cancelShort := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancelShort()
	if _, err := a.SplitPane(short, opts); !errors.Is(err, ErrHerdrAppSlow) || errors.Is(err, ErrHerdrAppNoReply) {
		t.Errorf("SplitPane（期限を過ぎる遅い mod）= %v, want ErrHerdrAppSlow", err)
	}
}

// 待つ間に印のラベルが消えても（mod が別の依頼を片付けて消した）、本体が付け直し、mod が依頼を見つける。
func TestHerdrAppRemarksPending(t *testing.T) {
	a, hc := newHerdrApp(t)
	// 最初の依頼の直後に印だけを消す。偽の係はその後に動かす。
	done := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, err := a.SplitPane(ctx, SplitOptions{Target: "t8", Command: Command{Args: []string{"true"}}})
		done <- err
	}()
	deadline := time.Now().Add(2 * time.Second)
	for hc.Labels(t, "t8")[HerdrAppPendingLabel] == "" {
		if time.Now().After(deadline) {
			t.Fatal("依頼の印が付かない")
		}
		time.Sleep(10 * time.Millisecond)
	}
	hc.SetLabels(t, "t8", map[string]string{HerdrAppPendingLabel: "0"})
	hc.ServeMod(t, func(string, muxtest.Request) muxtest.Reply { return muxtest.Reply{Terminal: "t9"} })
	if err := <-done; err != nil {
		t.Errorf("SplitPane = %v, want nil（印を付け直して mod が見つける）", err)
	}
}

// フォーカスの移動と、フォーカスがあるかの問い合わせは mod に頼み、ペインを閉じるのは hc kill で行う。
// Unit は、herdr app が付けるタブのラベル（herdr.tab）から作り、無ければ端末の番地で代える。中央のポップアップは持たない。
//
// req: FR-316
func TestHerdrAppOtherOperations(t *testing.T) {
	a, hc := newHerdrApp(t)
	hc.ServeMod(t, func(_ string, req muxtest.Request) muxtest.Reply {
		return muxtest.Reply{Focused: req.Op == "focused" && req.Terminal == "t3"}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := a.FocusPane(ctx, "t7", "t3"); err != nil {
		t.Fatalf("FocusPane = %v", err)
	}
	if err := a.FocusPane(ctx, "", "t3"); !errors.Is(err, ErrNoTarget) {
		t.Errorf("FocusPane(from が空) = %v, want ErrNoTarget", err)
	}
	if f, err := a.PaneFocused(ctx, "t3"); err != nil || !f {
		t.Errorf("PaneFocused(t3) = %v, %v; want true", f, err)
	}
	if f, err := a.PaneFocused(ctx, "t4"); err != nil || f {
		t.Errorf("PaneFocused(t4) = %v, %v; want false", f, err)
	}
	var ops []string
	for _, s := range hc.Served() {
		ops = append(ops, s.Terminal+": "+s.Request.Op+" "+s.Request.Terminal)
	}
	if want := []string{"t7: focus t3", "t3: focused t3", "t4: focused t4"}; !slices.Equal(ops, want) {
		t.Errorf("依頼 = %v, want %v", ops, want)
	}

	if err := a.ClosePane(ctx, "t9"); err != nil {
		t.Fatalf("ClosePane = %v", err)
	}
	if killed := hc.Killed(t); !slices.Equal(killed, []string{"t9"}) {
		t.Errorf("hc kill = %v, want [t9]", killed)
	}

	if p, err := a.CurrentPane(ctx); err != nil || p != "t7" {
		t.Errorf("CurrentPane = %q, %v; want t7", p, err)
	}
	if u, err := a.Unit(ctx); err != nil || u != "/run/hc.sock:t7" {
		t.Errorf("Unit（タブのラベルなし）= %q, %v; want /run/hc.sock:t7", u, err)
	}
	hc.SetLabels(t, "t7", map[string]string{"herdr.tab": "tb1"})
	if u, err := a.Unit(ctx); err != nil || u != "/run/hc.sock:tb1" {
		t.Errorf("Unit = %q, %v; want /run/hc.sock:tb1", u, err)
	}
}

// herdr app の中の中央のポップアップは、元の端末に popup の依頼を書き、mod の結果を待って戻る（#452）。
// 依頼には、環境変数を env で足したコマンド、作業ディレクトリ、大きさの百分率が入り、KeepOnFailure なら 0 でないときにキーを待つ
// スクリプトで包む。終わった後には依頼も結果も印も残らない。ClosePopup は、元の端末に popup_close の依頼を書く。
//
// req: FR-325
func TestHerdrAppOpenPopup(t *testing.T) {
	a, hc := newHerdrApp(t)
	hc.ServeMod(t, func(string, muxtest.Request) muxtest.Reply { return muxtest.Reply{Terminal: "t20"} })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := Command{Args: []string{"/bin/sh", "-c", "git log"}, Env: map[string]string{"B": "2", "A": "1"}, Dir: "/work"}
	if err := a.OpenPopup(ctx, PopupOptions{Target: "t8", Width: 90, Height: 80, Command: cmd}); err != nil {
		t.Fatalf("OpenPopup = %v", err)
	}
	if err := a.OpenPopup(ctx, PopupOptions{Target: "t8", Command: cmd, KeepOnFailure: true}); err != nil {
		t.Fatalf("OpenPopup(KeepOnFailure) = %v", err)
	}
	if err := a.ClosePopup(ctx, "t8"); err != nil {
		t.Fatalf("ClosePopup = %v", err)
	}
	got := hc.Served()
	if len(got) != 3 {
		t.Fatalf("依頼 = %+v, want 3 つ", got)
	}
	want := []muxtest.Request{
		{ID: got[0].Request.ID, Op: "popup", Argv: []string{"env", "A=1", "B=2", "/bin/sh", "-c", "git log"}, Cwd: "/work", Width: 90, Height: 80},
		{ID: got[1].Request.ID, Op: "popup", Argv: []string{"env", "A=1", "B=2", "sh", "-c", keepScript, "sh", "/bin/sh", "-c", "git log"}, Cwd: "/work"},
		{ID: got[2].Request.ID, Op: "popup_close"},
	}
	for i, s := range got {
		if s.Terminal != "t8" || !reflect.DeepEqual(s.Request, want[i]) {
			t.Errorf("依頼 %d = %+v, want 端末 t8 の %+v", i, s, want[i])
		}
	}
	if labels := hc.Labels(t, "t8"); len(labels) != 0 {
		t.Errorf("終わった後のラベル = %v, want なし", labels)
	}
	if err := a.OpenPopup(ctx, PopupOptions{Command: cmd}); !errors.Is(err, ErrNoTarget) {
		t.Errorf("OpenPopup(Target が空) = %v, want ErrNoTarget", err)
	}
	if err := a.OpenPopup(ctx, PopupOptions{Target: "t8", Width: 120, Command: cmd}); err == nil {
		t.Error("OpenPopup(幅 120) = nil, want 誤り")
	}
}

// OpenPopupTerminal は、mod が書き返した窓の端末の番地を返す。WaitTerminal は、その端末が終わる（hc get の state が live でない）まで待ち、
// ctx が終わったら ctx.Err() を返す。
//
// req: FR-325
func TestHerdrAppWaitTerminal(t *testing.T) {
	a, hc := newHerdrApp(t)
	hc.ServeMod(t, func(string, muxtest.Request) muxtest.Reply { return muxtest.Reply{Terminal: "t20"} })
	old := herdrAppWaitPoll
	herdrAppWaitPoll = 20 * time.Millisecond
	t.Cleanup(func() { herdrAppWaitPoll = old })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	term, err := a.OpenPopupTerminal(ctx, PopupOptions{Target: "t8", Command: Command{Args: []string{"true"}}})
	if err != nil || term != "t20" {
		t.Fatalf("OpenPopupTerminal = %q, %v; want t20", term, err)
	}
	done := make(chan error, 1)
	go func() { done <- a.WaitTerminal(ctx, term) }()
	select {
	case err := <-done:
		t.Fatalf("端末が動いている間に WaitTerminal が戻った: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	before := len(hc.Calls(t))
	if err := hc.Finish("t20"); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("WaitTerminal = %v, want nil", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("端末が終わっても WaitTerminal が戻らない")
	}
	// 消えた端末の hc get は、標準出力の JSON に not_found を出して 1 で終わる（本物の hc と同じ）。WaitTerminal はそれを読んで、
	// 誤りが続く（herdrAppWaitFails 回）のを待たずに戻る（PR #453 の再レビューの推奨 1）。
	gets := 0
	for _, c := range hc.Calls(t)[before:] {
		if len(c) > 1 && c[0] == "get" && c[1] == "t20" {
			gets++
		}
	}
	if gets > 2 {
		t.Errorf("消えた後の hc get = %d 回, want 1 回（途中の 1 回を含めて 2 回まで）", gets)
	}
	short, scancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer scancel()
	if err := a.WaitTerminal(short, "t21"); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("WaitTerminal（期限）= %v, want DeadlineExceeded", err)
	}
}

// mod が窓を既に開いていれば（Busy）、OpenPopup は ErrPopupBusy を返す。mod が popup を知らなければ（古い mod。unknown op）、
// OpenPopup と ClosePopup は ErrHerdrAppModOutdated を返す。mod が入っていなければ ErrHerdrAppNoReply を返す。
//
// req: FR-325
func TestHerdrAppOpenPopupErrors(t *testing.T) {
	a, hc := newHerdrApp(t)
	var mu sync.Mutex
	reply := muxtest.Reply{Busy: true, Error: "a vi-imitation popup is already open"}
	hc.ServeMod(t, func(string, muxtest.Request) muxtest.Reply {
		mu.Lock()
		defer mu.Unlock()
		return reply
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	opts := PopupOptions{Target: "t8", Command: Command{Args: []string{"true"}}}
	if err := a.OpenPopup(ctx, opts); !errors.Is(err, ErrPopupBusy) {
		t.Errorf("OpenPopup = %v, want ErrPopupBusy", err)
	}
	mu.Lock()
	reply = muxtest.Reply{Error: "unknown op popup"}
	mu.Unlock()
	if err := a.OpenPopup(ctx, opts); !errors.Is(err, ErrHerdrAppModOutdated) {
		t.Errorf("OpenPopup（古い mod）= %v, want ErrHerdrAppModOutdated", err)
	}
	if err := a.ClosePopup(ctx, "t8"); !errors.Is(err, ErrHerdrAppModOutdated) {
		t.Errorf("ClosePopup（古い mod）= %v, want ErrHerdrAppModOutdated", err)
	}

	b, _ := newHerdrApp(t)
	nctx, ncancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer ncancel()
	if err := b.OpenPopup(nctx, opts); !errors.Is(err, ErrHerdrAppNoReply) {
		t.Errorf("OpenPopup（mod なし）= %v, want ErrHerdrAppNoReply", err)
	}
}

// PopupSupported は、mod に hello を問い、答えの操作に popup があるかを返す。hello を知らない mod（#452 より前）なら false と nil、
// mod が入っていなければ false と ErrHerdrAppNoReply を返す。
//
// req: FR-326
func TestHerdrAppPopupSupported(t *testing.T) {
	a, hc := newHerdrApp(t)
	var mu sync.Mutex
	reply := muxtest.Reply{Ops: []string{"split", "popup"}}
	hc.ServeMod(t, func(_ string, req muxtest.Request) muxtest.Reply {
		if req.Op != "hello" {
			return muxtest.Reply{Error: "unexpected op " + req.Op}
		}
		mu.Lock()
		defer mu.Unlock()
		return reply
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if ok, err := a.PopupSupported(ctx, "t7"); !ok || err != nil {
		t.Errorf("PopupSupported = %v, %v; want true", ok, err)
	}
	for _, r := range []muxtest.Reply{{Ops: []string{"split"}}, {Error: "unknown op hello"}} {
		mu.Lock()
		reply = r
		mu.Unlock()
		if ok, err := a.PopupSupported(ctx, "t7"); ok || err != nil {
			t.Errorf("PopupSupported（%+v）= %v, %v; want false, nil", r, ok, err)
		}
	}
	if ok, err := a.PopupSupported(ctx, ""); ok || !errors.Is(err, ErrNoTarget) {
		t.Errorf("PopupSupported(空) = %v, %v; want ErrNoTarget", ok, err)
	}

	b, _ := newHerdrApp(t)
	nctx, ncancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer ncancel()
	if ok, err := b.PopupSupported(nctx, "t7"); ok || !errors.Is(err, ErrHerdrAppNoReply) {
		t.Errorf("PopupSupported（mod なし）= %v, %v; want false と ErrHerdrAppNoReply", ok, err)
	}
}

// InPane は、herdr app の窓の端末（hc run で起動した別の端末。中の HC_TERMINAL_ID はその端末）で動かすコマンドの HC_TERMINAL_ID を、
// 下のペインの端末にする。OpenPopup が env で足すので、hc run の入れた値より後に効き、中で Detect すると下のペインを自分のペインとする。
//
// 中のコマンドには、ポップアップの中にいる印 EnvInPopup も届く（FR-354）。
//
// req: FR-327, FR-354
func TestInPaneHerdrApp(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh が無い")
	}
	m := &HerdrApp{Bin: "/bin/hc", Socket: "/run/hc.sock", Terminal: "t7"}
	show := []string{"sh", "-c", `printf '%s\n%s\n%s\n' "$HC_TERMINAL_ID" "$HC_TERMINAL_SOCKET" "$` + EnvInPopup + `"`}
	c := InPane(m, "t8", Command{Args: show, Env: map[string]string{"A": "1"}})
	if c.Env["A"] != "1" {
		t.Errorf("元の環境変数を落とした: %v", c.Env)
	}
	argv := herdrAppEnvArgv(c)
	cmd := exec.CommandContext(testCtx(t), argv[0], argv[1:]...) //nolint:gosec // InPane と OpenPopup が包んだコマンドを試す
	// hc run が窓の端末に入れる環境の代わり。
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HC_TERMINAL_ID=t20", "HC_TERMINAL_SOCKET=/run/hc.sock"}
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("出力 = %q", out)
	}
	// 窓の中のコマンドは、ポップアップの中にいる印を受ける（FR-354）。
	if lines[2] != "1" {
		t.Errorf("%s = %q, want 1", EnvInPopup, lines[2])
	}
	got := Detect(envOf(map[string]string{"HC_TERMINAL_ID": lines[0], "HC_TERMINAL_SOCKET": lines[1]}))
	if want := (&HerdrApp{Socket: "/run/hc.sock", Terminal: "t8"}); !reflect.DeepEqual(got, want) {
		t.Errorf("Detect = %#v, want %#v", got, want)
	}
}

// countCalls は、偽の hc が受けた呼び出しのうち、before 番目より後の、端末 term への cmd の数を返す。
func countCalls(t *testing.T, hc *muxtest.HC, before int, cmd, term string) int {
	t.Helper()
	n := 0
	for _, c := range hc.Calls(t)[before:] {
		if len(c) > 1 && c[0] == cmd && c[1] == term {
			n++
		}
	}
	return n
}

// mod への依頼は、hc events --terminal で元の端末のラベルの変化を待ち、mod の引き受けの印と結果を、hc get で読みに行かずに知らせで読む。
// 各段の長さを WithHerdrAppTiming の HerdrAppTiming に書く。hc events を使えなければ、今までどおり hc get で読みに行き、Events は false になる。
//
// req: FR-334, FR-335
func TestHerdrAppAskEvents(t *testing.T) {
	a, hc := newHerdrApp(t)
	hc.ServeMod(t, func(string, muxtest.Request) muxtest.Reply { return muxtest.Reply{} })
	old := herdrAppWatchPoll
	herdrAppWatchPoll = time.Minute
	t.Cleanup(func() { herdrAppWatchPoll = old })
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	before := len(hc.Calls(t))
	var tm HerdrAppTiming
	if err := a.FocusPane(WithHerdrAppTiming(ctx, &tm), "t7", "t3"); err != nil {
		t.Fatalf("FocusPane = %v", err)
	}
	if !tm.Events || tm.Op != "focus" || tm.Written <= 0 || tm.Replied < tm.Written || tm.Claimed <= 0 || tm.Claimed > tm.Replied {
		t.Errorf("長さ = %+v, want hc events で待ち、書く、引き受け、結果の順", tm)
	}
	if n := countCalls(t, hc, before, "get", "t7"); n != 0 {
		t.Errorf("hc get = %d 回, want 0（hc events の知らせで読む）", n)
	}
	if n := countCalls(t, hc, before, "events", "--json"); n != 1 {
		t.Errorf("hc events = %d 回, want 1", n)
	}

	hc.NoEvents(t, true)
	before = len(hc.Calls(t))
	tm = HerdrAppTiming{}
	if err := a.FocusPane(WithHerdrAppTiming(ctx, &tm), "t7", "t3"); err != nil {
		t.Fatalf("FocusPane（hc events なし）= %v", err)
	}
	if tm.Events || tm.Replied <= 0 {
		t.Errorf("長さ（hc events なし）= %+v, want Events が false で結果を読む", tm)
	}
	if n := countCalls(t, hc, before, "get", "t7"); n == 0 {
		t.Error("hc events が無いのに hc get で読みに行かない")
	}
	if labels := hc.Labels(t, "t7"); len(labels) != 0 {
		t.Errorf("終わった後のラベル = %v, want なし", labels)
	}
}

// mod が結果に書いた窓の大きさの材料（diag）を、HerdrAppTiming の Diag にそのまま写す。herdrAppDiagMax を超えれば写さず、超えたことを書く。
// 依頼の terminal も Terminal に書く（#473）。
func TestHerdrAppAskDiag(t *testing.T) {
	a, hc := newHerdrApp(t)
	var mu sync.Mutex
	diag := json.RawMessage(`{"win0":{"c":116,"r":30}}`)
	hc.ServeMod(t, func(string, muxtest.Request) muxtest.Reply {
		mu.Lock()
		defer mu.Unlock()
		return muxtest.Reply{Diag: diag}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var tm HerdrAppTiming
	if err := a.FocusPane(WithHerdrAppTiming(ctx, &tm), "t7", "t3"); err != nil {
		t.Fatalf("FocusPane = %v", err)
	}
	if string(tm.Diag) != string(diag) || tm.Terminal != "t3" {
		t.Errorf("Diag = %s、Terminal = %q, want %s と t3", tm.Diag, tm.Terminal, diag)
	}

	mu.Lock()
	diag = json.RawMessage(`{"x":"` + strings.Repeat("a", herdrAppDiagMax) + `"}`)
	mu.Unlock()
	tm = HerdrAppTiming{}
	if err := a.FocusPane(WithHerdrAppTiming(ctx, &tm), "t7", "t3"); err != nil {
		t.Fatalf("FocusPane（長い diag）= %v", err)
	}
	if !strings.Contains(string(tm.Diag), "diag too long") {
		t.Errorf("Diag（長い）= %.80s, want 超えたことを表す誤り", tm.Diag)
	}
}

// hc events で待つと、hc get で herdrAppPoll（100 ms）ごとに読みに行くより早く結果に気づく（#465）。
// 偽の係は 20 ms ごとに依頼を探すので、依頼から結果までの中央値は、読みに行く形では herdrAppPoll の刻みに揃い、hc events では係の間隔に近くなる。
//
// req: FR-334
func TestHerdrAppAskEventsFaster(t *testing.T) {
	a, hc := newHerdrApp(t)
	hc.ServeMod(t, func(string, muxtest.Request) muxtest.Reply { return muxtest.Reply{} })
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	median := func() time.Duration {
		var ds []time.Duration
		for range 7 {
			var tm HerdrAppTiming
			if err := a.FocusPane(WithHerdrAppTiming(ctx, &tm), "t7", "t3"); err != nil {
				t.Fatalf("FocusPane = %v", err)
			}
			ds = append(ds, tm.Replied-tm.Written)
		}
		slices.Sort(ds)
		return ds[len(ds)/2]
	}
	withEvents := median()
	hc.NoEvents(t, true)
	polling := median()
	t.Logf("書いてから結果を読むまでの中央値: hc events %v、読みに行く形 %v", withEvents, polling)
	if withEvents >= polling {
		t.Errorf("hc events で待っても早くならない（%v >= %v）", withEvents, polling)
	}
}

// StartTerminal は、mod に頼まずに、このホストの hc run で、herdr.* のラベルの無い（画面に出さない）端末としてコマンドを起動し、
// 端末の番地を返す。--bg、--json、--no-parent、--no-notify、--rm と、渡したラベル、作業ディレクトリを付け、環境変数は env で足す。
// hc run が失敗したら誤りを返す。
//
// req: FR-332
func TestHerdrAppStartTerminal(t *testing.T) {
	a, hc := newHerdrApp(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := Command{Args: []string{"/bin/vi-imitation", "-popup", "4611686018427387905", "-connect", "/run/s"}, Env: map[string]string{"A": "1"}, Dir: "/work"}
	term, err := a.StartTerminal(ctx, cmd, map[string]string{HerdrAppStandbyLabel: "42"})
	if err != nil || term != "t100" {
		t.Fatalf("StartTerminal = %q, %v; want t100", term, err)
	}
	runs, err := hc.Runs()
	if err != nil || len(runs) != 1 {
		t.Fatalf("hc run = %+v, want 1 回", runs)
	}
	wantOpts := []string{"--bg", "--json", "--no-parent", "--no-notify", "--rm", "--label", HerdrAppStandbyLabel + "=42", "--cwd", "/work"}
	wantArgv := []string{"env", "A=1", "/bin/vi-imitation", "-popup", "4611686018427387905", "-connect", "/run/s"}
	if !reflect.DeepEqual(runs[0].Options, wantOpts) || !reflect.DeepEqual(runs[0].Argv, wantArgv) {
		t.Errorf("hc run = %+v, want オプション %q と argv %q", runs[0], wantOpts, wantArgv)
	}
	for k := range hc.Labels(t, "t100") {
		if strings.HasPrefix(k, "herdr.") {
			t.Errorf("端末にラベル %s を付けた（タブに取り込まれる）", k)
		}
	}
	if len(hc.Served()) != 0 {
		t.Errorf("mod に頼んだ: %+v", hc.Served())
	}
	hc.FailRun(t, true)
	// 誤りは、本物の hc と同じく標準出力の JSON に出る。その理由を誤りの文言に入れる（PR #462 のレビューの推奨 2）。
	if _, err := a.StartTerminal(ctx, cmd, nil); err == nil || !strings.Contains(err.Error(), "failed: fake hc run: failed") {
		t.Errorf("hc run が失敗したときの誤り = %v, want 標準出力の JSON の理由を含む", err)
	}
	if _, err := a.StartTerminal(ctx, Command{}, nil); err == nil {
		t.Error("空のコマンドで誤りを返さない")
	}
}

// ShowPopupTerminal は、mod に popup_show を頼み、既に動いている端末を窓に出させる。依頼には端末の番地と大きさの百分率が入る。
// mod が Busy を返せば ErrPopupBusy、popup_show を知らなければ ErrHerdrAppModOutdated、窓を開いている途中に閉じられたら ErrPopupClosed、
// mod が無ければ ErrHerdrAppNoReply を包んだ誤りを返す。
// ModOps は、mod の知っている操作を返す。
//
// req: FR-332
func TestHerdrAppShowPopupTerminal(t *testing.T) {
	a, hc := newHerdrApp(t)
	var mu sync.Mutex
	reply := muxtest.Reply{}
	hc.ServeMod(t, func(_ string, req muxtest.Request) muxtest.Reply {
		if req.Op == "hello" {
			return muxtest.Reply{Ops: []string{"popup", HerdrAppShowOp}}
		}
		mu.Lock()
		defer mu.Unlock()
		return reply
	})
	// 偽の係は必ず結果を書くので、期限を付けずに結果を待つ。依頼 6 つで 1 つの期限を分け合うと、機械が遅いときに途中で期限が切れる（#1199）。
	ctx := t.Context()
	if ops, err := a.ModOps(ctx, "t8"); err != nil || !slices.Contains(ops, HerdrAppShowOp) {
		t.Errorf("ModOps = %q, %v; want popup_show を含む", ops, err)
	}
	if err := a.ShowPopupTerminal(ctx, PopupOptions{Target: "t8", Width: 90, Height: 80}, "t100"); err != nil {
		t.Fatalf("ShowPopupTerminal = %v", err)
	}
	got := hc.Served()
	if len(got) != 2 {
		t.Fatalf("依頼 = %+v, want 2 つ", got)
	}
	want := muxtest.Request{ID: got[1].Request.ID, Op: HerdrAppShowOp, Terminal: "t100", Width: 90, Height: 80}
	if got[1].Terminal != "t8" || !reflect.DeepEqual(got[1].Request, want) {
		t.Errorf("依頼 = %+v, want 端末 t8 の %+v", got[1], want)
	}
	for _, c := range []struct {
		reply muxtest.Reply
		want  error
	}{
		{muxtest.Reply{Busy: true, Error: "a vi-imitation popup is already open"}, ErrPopupBusy},
		{muxtest.Reply{Error: "unknown op popup_show"}, ErrHerdrAppModOutdated},
		{muxtest.Reply{Error: "popup closed while opening"}, ErrPopupClosed},
	} {
		mu.Lock()
		reply = c.reply
		mu.Unlock()
		if err := a.ShowPopupTerminal(ctx, PopupOptions{Target: "t8"}, "t100"); !errors.Is(err, c.want) {
			t.Errorf("ShowPopupTerminal（%+v）= %v, want %v", c.reply, err, c.want)
		}
	}
	// 窓を閉じた以外の誤り（端末が無い）は ErrPopupClosed にしない。
	mu.Lock()
	reply = muxtest.Reply{Error: "hc label: no terminal"}
	mu.Unlock()
	if err := a.ShowPopupTerminal(ctx, PopupOptions{Target: "t8"}, "t100"); err == nil || errors.Is(err, ErrPopupClosed) {
		t.Errorf("ShowPopupTerminal（端末が無い）= %v, want ErrPopupClosed でない誤り", err)
	}
	if err := a.ShowPopupTerminal(ctx, PopupOptions{Target: "t8"}, ""); err == nil {
		t.Error("端末が空で誤りを返さない")
	}
	if err := a.ShowPopupTerminal(ctx, PopupOptions{}, "t100"); !errors.Is(err, ErrNoTarget) {
		t.Errorf("ShowPopupTerminal(Target が空) = %v, want ErrNoTarget", err)
	}

	b, _ := newHerdrApp(t)
	nctx, ncancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer ncancel()
	if err := b.ShowPopupTerminal(nctx, PopupOptions{Target: "t8"}, "t100"); !errors.Is(err, ErrHerdrAppNoReply) {
		t.Errorf("ShowPopupTerminal（mod なし）= %v, want ErrHerdrAppNoReply", err)
	}
}
