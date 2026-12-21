package mux

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/mux/muxtest"
)

// resizeTargets の狙いの決め方（#736。ext の paneresize.go の doc と同じ規則）。
//
// req: FR-451
func TestResizeTargets(t *testing.T) {
	for _, tc := range []struct {
		name   string
		widths []int
		panes  []ResizePane
		want   []int
	}{
		// 木を合計の 25% にし、版とファイルを残りの半分ずつにする（mrreview-vi の :MrReviewLayout）。
		{"百分率と等分", []int{50, 30, 116}, []ResizePane{{Percent: 25}, {}, {}}, []int{49, 73, 74}},
		{"端数は右へ", []int{10, 10, 11}, []ResizePane{{Cells: 10}, {}, {}}, []int{10, 10, 11}},
		{"桁数", []int{40, 40}, []ResizePane{{Cells: 30}, {}}, []int{30, 50}},
		// どちらも無いペインが無ければ、最も右のペインを残りにする。
		{"最も右は残り", []int{40, 40}, []ResizePane{{Percent: 30}, {Percent: 30}}, []int{24, 56}},
		{"四捨五入", []int{99, 100}, []ResizePane{{Percent: 25}, {}}, []int{50, 149}},
	} {
		got, err := resizeTargets(tc.widths, tc.panes)
		if err != nil || !slices.Equal(got, tc.want) {
			t.Errorf("%s: resizeTargets(%v, %+v) = %v, %v, want %v", tc.name, tc.widths, tc.panes, got, err, tc.want)
		}
	}
	for _, tc := range []struct {
		widths []int
		panes  []ResizePane
	}{
		{[]int{40, 40}, []ResizePane{{Cells: 80}, {}}},
		{[]int{40, 40}, []ResizePane{{Cells: 79}, {Cells: 2}, {}}},
		{[]int{40, 40}, []ResizePane{{Percent: 100}, {}}},
		{[]int{1, 1, 1}, []ResizePane{{Cells: 2}, {}, {}}},
		{[]int{40}, []ResizePane{{}}},
	} {
		if got, err := resizeTargets(tc.widths, tc.panes); !errors.Is(err, ErrResizeLayout) {
			t.Errorf("resizeTargets(%v, %+v) = %v, %v, want ErrResizeLayout", tc.widths, tc.panes, got, err)
		}
	}
}

// mrreviewLayout は、テスト用の tmux に「シェル | 木 | 版 | ファイル」の並びを作る（mrreview-vi の並べ方。シェルは shell が真のときだけ）。
// 版は diff/start と同じく、ファイルのペインの左に Transient で開き、木は pane/open の Anchor と同じく版のペインの左に開く。
func (tt *testTmux) mrreviewLayout(t *testing.T, shell bool) (sh, tree, version string) {
	t.Helper()
	ctx := testCtx(t)
	sleep := Command{Args: []string{"sleep", "600"}}
	var err error
	if shell {
		if sh, err = tt.SplitPane(ctx, SplitOptions{Target: tt.Pane, Direction: Left, Size: 20, Command: sleep}); err != nil {
			t.Fatal(err)
		}
	}
	if version, err = tt.SplitPane(ctx, SplitOptions{Target: tt.Pane, Direction: Left, Transient: true, Command: sleep}); err != nil {
		t.Fatal(err)
	}
	if tree, err = tt.SplitPane(ctx, SplitOptions{Target: version, Direction: Left, Size: 22, Keep: tt.Pane, Command: sleep}); err != nil {
		t.Fatal(err)
	}
	return sh, tree, version
}

// resizeBy は、テスト用の tmux で、ペイン pane の幅を resize-pane -x で width にする（利用者が手で境目を動かしたことにする）。
func (tt *testTmux) resizeBy(t *testing.T, pane string, width int) {
	t.Helper()
	if _, err := tt.run(testCtx(t), "resize-pane", "-t", pane, "-x", strconv.Itoa(width)); err != nil {
		t.Fatal(err)
	}
}

// TestTmuxResizePanes は、tmux の実物（tmux -L の独自のサーバー）で、「シェル | 木 | 版 | ファイル」の並びの幅を手で崩した後に、
// ResizePanes で木を木と版とファイルの合計の 25% にし、版とファイルを残りの半分ずつにできることを確かめる（#736 の受入条件 1）。
// シェルの幅と、並びの外側の境目は変わらない。その後に版を閉じて開き直しても（mrreview-vi がファイルを移る）、木は動かした後の幅のままで、
// 版とファイルは半分ずつになる（左隣の幅の覚え leftMemoOption を覚え直す。覚え直さないと、木が動かす前の幅へ戻る）。
//
// req: FR-451
func TestTmuxResizePanes(t *testing.T) {
	for _, shell := range []bool{false, true} {
		t.Run("shell="+strconv.FormatBool(shell), func(t *testing.T) {
			tt := newTestTmux(t)
			ctx := testCtx(t)
			sh, tree, version := tt.mrreviewLayout(t, shell)
			// 利用者が手で、木を広げ、版を狭める。
			tt.resizeBy(t, tree, 50)
			tt.resizeBy(t, version, 30)
			before := tt.paneWidths(t)
			total := before[tree] + before[version] + before[tt.Pane]
			cells, err := tt.ResizePanes(ctx, []ResizePane{{Pane: tree, Percent: 25}, {Pane: version}, {Pane: tt.Pane}})
			if err != nil {
				t.Fatal(err)
			}
			w := tt.paneWidths(t)
			wantTree := (total*25 + 50) / 100
			rest := total - wantTree
			want := []int{wantTree, rest / 2, rest - rest/2}
			if got := []int{w[tree], w[version], w[tt.Pane]}; !slices.Equal(got, want) || !slices.Equal(cells, want) {
				t.Errorf("幅 = %v（結果 %v）, want %v（崩した幅 %v）", got, cells, want, before)
			}
			if shell && w[sh] != before[sh] {
				t.Errorf("シェルの幅 = %d, want %d のまま", w[sh], before[sh])
			}
			resized := w
			// 版を閉じて開き直すのを 3 回くり返す。木は動かした後の幅、版とファイルは半分ずつ（1 列の内）のままである。
			for i := range 3 {
				version = tt.reopenLeft(t, version)
				w := tt.paneWidths(t)
				if w[tree] != resized[tree] || !near(w[version], resized[tt.Pane]) || !near(w[tt.Pane], resized[tt.Pane]) || (shell && w[sh] != before[sh]) {
					t.Errorf("%d 回目に開き直した幅 = %v, want 木 %d、版とファイル %d 前後（動かした後 %v）", i+1, w, resized[tree], resized[tt.Pane], resized)
				}
			}
		})
	}
}

// TestTmuxResizePanesOrder は、狭い木を合計の 80% にする（版の幅より多く動かす）ときと、広い木を 10% にするときに、境目を動かす順で
// 途中のペインが潰れず、狙いのとおりになり、シェルの幅が変わらないことを確かめる（#736。版の右の境目を先に右へ動かしてから、
// 木の右の境目を右へ動かす）。
//
// req: FR-451
func TestTmuxResizePanesOrder(t *testing.T) {
	for _, tc := range []struct {
		tree, pct int
	}{{10, 80}, {120, 10}} {
		tt := newTestTmux(t)
		ctx := testCtx(t)
		sh, tree, version := tt.mrreviewLayout(t, true)
		tt.resizeBy(t, tree, tc.tree)
		before := tt.paneWidths(t)
		total := before[tree] + before[version] + before[tt.Pane]
		if _, err := tt.ResizePanes(ctx, []ResizePane{{Pane: tree, Percent: tc.pct}, {Pane: version}, {Pane: tt.Pane}}); err != nil {
			t.Fatal(err)
		}
		w := tt.paneWidths(t)
		wantTree := (total*tc.pct + 50) / 100
		rest := total - wantTree
		if got, want := []int{w[sh], w[tree], w[version], w[tt.Pane]}, []int{before[sh], wantTree, rest / 2, rest - rest/2}; !slices.Equal(got, want) {
			t.Errorf("木 %d 列から %d%%: シェル、木、版、ファイル = %v, want %v（前 %v）", tc.tree, tc.pct, got, want, before)
		}
	}
}

// TestTmuxResizePanesWhileVersionClosed は、版を閉じている間に木とファイルの幅を変えると、次に版を開いたときに、木は変えた後の幅のままで、
// ファイルのペインを半分に割る（版とファイルが同じ幅になる）ことを確かめる（#736）。
//
// req: FR-451
func TestTmuxResizePanesWhileVersionClosed(t *testing.T) {
	tt := newTestTmux(t)
	ctx := testCtx(t)
	_, tree, version := tt.mrreviewLayout(t, false)
	if err := tt.ClosePane(ctx, version); err != nil {
		t.Fatal(err)
	}
	if _, err := tt.ResizePanes(ctx, []ResizePane{{Pane: tree, Cells: 30}, {Pane: tt.Pane}}); err != nil {
		t.Fatal(err)
	}
	w := tt.paneWidths(t)
	if w[tree] != 30 {
		t.Fatalf("木の幅 = %d, want 30（%v）", w[tree], w)
	}
	next, err := tt.SplitPane(ctx, SplitOptions{Target: tt.Pane, Direction: Left, Transient: true, Command: Command{Args: []string{"sleep", "600"}}})
	if err != nil {
		t.Fatal(err)
	}
	after := tt.paneWidths(t)
	if after[tree] != 30 || !near(after[next], after[tt.Pane]) || after[next]+after[tt.Pane]+1 != w[tt.Pane] {
		t.Errorf("版を開いた後の幅 = %v, want 木 30、版とファイルは %d 列を半分ずつ", after, w[tt.Pane])
	}
}

// TestTmuxResizePanesLayoutErrors は、隣り合っていない並び、逆の順、ほかの window のペイン、1 桁に満たない狙いを、
// どの境目も動かさずに ErrResizeLayout で断ることを確かめる（#736）。
//
// req: FR-451
func TestTmuxResizePanesLayoutErrors(t *testing.T) {
	tt := newTestTmux(t)
	ctx := testCtx(t)
	sh, tree, version := tt.mrreviewLayout(t, true)
	other, err := tt.run(ctx, "new-window", "-d", "-P", "-F", "#{pane_id}", "-t", tt.session, "sleep 600")
	if err != nil {
		t.Fatal(err)
	}
	before := tt.paneWidths(t)
	for _, panes := range [][]ResizePane{
		{{Pane: sh}, {Pane: version}},
		{{Pane: tt.Pane}, {Pane: version}},
		{{Pane: tree}, {Pane: stripSpace(other)}},
		{{Pane: tree, Cells: 500}, {Pane: version}},
		{{Pane: tree}},
	} {
		if _, err := tt.ResizePanes(ctx, panes); !errors.Is(err, ErrResizeLayout) {
			t.Errorf("ResizePanes(%+v) = %v, want ErrResizeLayout", panes, err)
		}
	}
	if w := tt.paneWidths(t); !maps.Equal(w, before) {
		t.Errorf("断った後の幅 = %v, want 変わらない %v", w, before)
	}
}

// TestHerdrAppResizePanes は、herdr app の層が、各端末の桁を hc get で読んで狙いを決め、最初の端末に resize の依頼（端末、狙い、
// 今の桁）を書き、mod の結果の桁を返すことを確かめる（#736）。偽の hc の 1 回は 80〜100 ms にする。
// mod が resize を知らなければ（古い mod の unknown op）ErrHerdrAppModOutdated を、結果の layout が真なら ErrResizeLayout を包んだ
// 誤りを返し、固まらない。狙いが 1 桁に満たなければ、mod に頼まずに ErrResizeLayout を返す。
//
// req: FR-451
func TestHerdrAppResizePanes(t *testing.T) {
	a, hc := newHerdrApp(t)
	hc.Delay(t, 80*time.Millisecond, 100*time.Millisecond)
	for term, c := range map[string]int{"t2": 50, "t9": 30, "t1": 116} {
		if err := hc.SetCols(term, c); err != nil {
			t.Fatal(err)
		}
	}
	var mode atomic.Int32
	hc.ServeMod(t, func(_ string, req muxtest.Request) muxtest.Reply {
		switch mode.Load() {
		case 1:
			return muxtest.Reply{Error: "unknown op resize"}
		case 2:
			return muxtest.Reply{Error: "terminals t2 and t9 are not side by side", Layout: true}
		}
		var cells []int
		for _, p := range req.Panes {
			cells = append(cells, p.Cells)
		}
		return muxtest.Reply{Cells: cells}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	panes := []ResizePane{{Pane: "t2", Percent: 25}, {Pane: "t9"}, {Pane: "t1"}}
	cells, err := a.ResizePanes(ctx, panes)
	if err != nil || !slices.Equal(cells, []int{49, 73, 74}) {
		t.Fatalf("ResizePanes = %v, %v; want [49 73 74]", cells, err)
	}
	got := hc.Served()
	want := []muxtest.ResizePane{{Terminal: "t2", Cells: 49, Now: 50}, {Terminal: "t9", Cells: 73, Now: 30}, {Terminal: "t1", Cells: 74, Now: 116}}
	if len(got) != 1 || got[0].Terminal != "t2" || got[0].Request.Op != "resize" || !slices.Equal(got[0].Request.Panes, want) {
		t.Errorf("依頼 = %+v, want 端末 t2 の resize %+v", got, want)
	}

	mode.Store(1)
	if _, err := a.ResizePanes(ctx, panes); !errors.Is(err, ErrHerdrAppModOutdated) {
		t.Errorf("古い mod の ResizePanes = %v, want ErrHerdrAppModOutdated", err)
	}
	mode.Store(2)
	if _, err := a.ResizePanes(ctx, panes); !errors.Is(err, ErrResizeLayout) {
		t.Errorf("並んでいない ResizePanes = %v, want ErrResizeLayout", err)
	}
	n := len(hc.Served())
	if _, err := a.ResizePanes(ctx, []ResizePane{{Pane: "t2", Cells: 300}, {Pane: "t1"}}); !errors.Is(err, ErrResizeLayout) {
		t.Errorf("収まらない ResizePanes = %v, want ErrResizeLayout", err)
	}
	if len(hc.Served()) != n {
		t.Error("収まらない ResizePanes で mod に頼んだ")
	}
}

// TestTmuxResizePanesZoomed は、window をズームしているときは、ズーム中であることが分かる誤り（ErrResizeLayout）で断り、ズームを解かず、
// 幅も変えないことを確かめる（#736。PR #743 のレビューの推奨 3。直す前は「並んでいない」と答えた）。
//
// req: FR-451
func TestTmuxResizePanesZoomed(t *testing.T) {
	tt := newTestTmux(t)
	ctx := testCtx(t)
	_, tree, version := tt.mrreviewLayout(t, true)
	before := tt.paneWidths(t)
	if _, err := tt.run(ctx, "resize-pane", "-Z", "-t", tt.Pane); err != nil {
		t.Fatal(err)
	}
	_, err := tt.ResizePanes(ctx, []ResizePane{{Pane: tree, Percent: 25}, {Pane: version}, {Pane: tt.Pane}})
	if !errors.Is(err, ErrResizeLayout) || !strings.Contains(err.Error(), "zoomed") {
		t.Errorf("ズーム中の ResizePanes = %v, want ズーム中と分かる ErrResizeLayout", err)
	}
	if got := tt.query(t, tt.Pane, "#{window_zoomed_flag}"); got != "1" {
		t.Errorf("window_zoomed_flag = %s, want 1（ズームを解かない）", got)
	}
	if _, err := tt.run(ctx, "resize-pane", "-Z", "-t", tt.Pane); err != nil {
		t.Fatal(err)
	}
	if w := tt.paneWidths(t); !maps.Equal(w, before) {
		t.Errorf("ズームを解いた後の幅 = %v, want 変わらない %v", w, before)
	}
}

// TestTmuxResizePanesColumn は、木の列を上下に割った（木の下にシェル）並びで、木、版、ファイルを指すと、指していないシェルの幅が
// 変わるので、動かす前に ErrResizeLayout で断ることを確かめる（#736。PR #743 の再レビューの必須 2。直す前は、シェルが 60 列から 50 列に
// 変わった）。ウィンドウ全体が上下に割れていて、上の段に木、版、ファイルが並ぶときは、3 つが同じ左右の分割の子なので動かせ、
// 下の段のペインの幅は変わらない。
//
// req: FR-451
func TestTmuxResizePanesColumn(t *testing.T) {
	t.Run("木の列を上下に割った", func(t *testing.T) {
		tt := newTestTmux(t)
		ctx := testCtx(t)
		_, tree, version := tt.mrreviewLayout(t, false)
		if _, err := tt.run(ctx, "split-window", "-v", "-d", "-t", tree, "sleep 600"); err != nil {
			t.Fatal(err)
		}
		tt.resizeBy(t, tree, 60)
		before := tt.paneWidths(t)
		_, err := tt.ResizePanes(ctx, []ResizePane{{Pane: tree, Percent: 25}, {Pane: version}, {Pane: tt.Pane}})
		if !errors.Is(err, ErrResizeLayout) {
			t.Errorf("ResizePanes = %v, want ErrResizeLayout", err)
		}
		if w := tt.paneWidths(t); !maps.Equal(w, before) {
			t.Errorf("断った後の幅 = %v, want 変わらない %v", w, before)
		}
	})
	t.Run("上の段に並ぶ", func(t *testing.T) {
		tt := newTestTmux(t)
		ctx := testCtx(t)
		out, err := tt.run(ctx, "split-window", "-v", "-f", "-d", "-l", "10", "-P", "-F", "#{pane_id}", "-t", tt.Pane, "sleep 600")
		if err != nil {
			t.Fatal(err)
		}
		bottom := stripSpace(out)
		_, tree, version := tt.mrreviewLayout(t, false)
		tt.resizeBy(t, tree, 60)
		before := tt.paneWidths(t)
		total := before[tree] + before[version] + before[tt.Pane]
		if _, err := tt.ResizePanes(ctx, []ResizePane{{Pane: tree, Percent: 25}, {Pane: version}, {Pane: tt.Pane}}); err != nil {
			t.Fatal(err)
		}
		w := tt.paneWidths(t)
		wantTree := (total*25 + 50) / 100
		rest := total - wantTree
		if got, want := []int{w[tree], w[version], w[tt.Pane], w[bottom]}, []int{wantTree, rest / 2, rest - rest/2, before[bottom]}; !slices.Equal(got, want) {
			t.Errorf("木、版、ファイル、下の段 = %v, want %v（前 %v）", got, want, before)
		}
	})
}

// stripSpace は、tmux の出力の末尾の改行を除く。
func stripSpace(s string) string {
	for len(s) > 0 && (s[len(s)-1] == '\n' || s[len(s)-1] == ' ') {
		s = s[:len(s)-1]
	}
	return s
}
