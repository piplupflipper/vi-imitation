package editor

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
)

// holdRun は、偽の時計と偽のタイマーで、プレビュー付きの一覧に移動のキーを決めた間隔で送る試験の道具である（#491）。
type holdRun struct {
	t     *testing.T
	h     *harness
	ft    *fakeTimers
	f     *floatState
	clk   *fakeClock
	state string
	// waits は、移動のキーごとに掛けたプレビューのタイマーの長さで、掛けていなければ 0 である。
	waits []time.Duration
	// opens は、プレビューを開いた時刻（最初の時刻からの長さ）である。
	opens []time.Duration
	start time.Time
	// timer は、まだ時間の来ていない、最後に掛けたプレビューのタイマーの番号で、無ければ -1 である。
	timer int
	// send は、キーを部品へ送る。down と up は、一覧のカーソルを下と上へ動かすキーである。
	send     func(string)
	down, up string
}

// holdPlaces は、startHold で開く部品の種類と場所である。
var holdPlaces = []string{"list", "finder", "pane"}

// startHold は、項目ごとに別のファイルを出す n 項目のプレビュー付きの部品を place に開き、最初の項目のプレビューを開く。
//
//   - list: 編集の client の画面の中央の一覧（j と k）
//   - finder: 編集の client の画面の中央のファインダー（入力の行で <C-n> と <C-p>）
//   - pane: 分割したペインの木（ペインの部品の client で j と k）
func startHold(t *testing.T, place string, n int) *holdRun {
	t.Helper()
	files := map[string]string{}
	var names []string
	for i := range n {
		name := fmt.Sprintf("f%03d.txt", i)
		files[name] = name + "\n"
		names = append(names, name)
	}
	dir := writeFiles(t, files)
	clk := &fakeClock{t: time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)}
	state := t.TempDir()
	term := newFakeTerm()
	term.w, term.h = 200, 12
	cfg := Config{WorkDir: dir, StateDir: state, Now: clk.now}
	var calls muxCalls
	if place == "pane" {
		calls.config(&cfg)
	}
	h := startTerm(t, term, cfg)
	ft := &fakeTimers{}
	h.e.do(func() { h.e.afterFunc = ft.after })
	h.settle()
	var items []ext.ViewItem
	for _, name := range names {
		items = append(items, ext.ViewItem{ID: name, Label: name, Preview: pvOf(dir + "/" + name)})
	}
	r := &holdRun{t: t, h: h, ft: ft, clk: clk, state: state, start: clk.now(), timer: -1, send: h.keys, down: "j", up: "k"}
	switch place {
	case "list":
		r.f = openPreviewFloat(h, ext.ViewList, items)
	case "finder":
		h.e.do(func() {
			r.f = h.e.newFinderFloat(ext.ViewComponent{Kind: ext.ViewFinder, Items: items}, "")
			r.f.center, r.f.focused = true, true
			h.e.openFloat(r.f)
		})
		r.down, r.up = "<C-n>", "<C-p>"
	case "pane":
		peer := h.attach(ClientInfo{ID: 2, Pane: "%9"})
		h.e.do(func() {
			h.e.withView(h.clientOf(peer.term), func() {
				p := h.e.newComponentFloat(ext.ViewComponent{Kind: ext.ViewTree, Title: "tree", Items: items}, "")
				// pane/open の分割したペインと同じに置く（paneOpenRequest）。
				h.e.floatSeq++
				p.id, p.pane, p.base = h.e.floatSeq, true, h.e.cur
				p.shownTab = h.e.tab()
				p.bs.state.Viewport = floatViewport{f: p, r: h.e.renderer}
				h.e.panes = append(h.e.panes, p)
				r.f = p
			})
		})
		comp := &exitTerm{fakeTerm: newFakeTerm()}
		comp.w, comp.h = 130, 20
		h.peers = append(h.peers, comp.fakeTerm)
		if err := h.e.AttachComponent(comp, ComponentInfo{View: r.f.id, Pane: true, MuxPane: "%p1"}); err != nil {
			t.Fatal(err)
		}
		cp := &compPeer{h: h, term: comp}
		r.send = cp.keys
	}
	h.eventually("プレビューのタイマー", func() bool { return ft.count() > 0 && r.f.preview.loading })
	r.fire(ft.count() - 1)
	return r
}

// fire は、i 番目のタイマーの時間が来たことにし、プレビューを開き終えるまで待つ。
func (r *holdRun) fire(i int) {
	r.t.Helper()
	r.ft.fire(i)
	r.h.eventually("プレビューを開く", func() bool { return !r.f.preview.loading && r.f.preview.key != "" })
	r.opens = append(r.opens, r.clk.now().Sub(r.start))
	r.timer = -1
}

// key は、前のキーから gap の後に、一覧のカーソルを動かすキー（down なら下へ）を送る。その間にプレビューのタイマーの時間が来るなら、
// その時点で開く（本物のタイマーと同じく、掛けた長さが過ぎたら開く）。
func (r *holdRun) key(gap time.Duration, down bool) {
	r.t.Helper()
	r.idle(gap)
	n := r.ft.count()
	if down {
		r.send(r.down)
	} else {
		r.send(r.up)
	}
	r.h.settle()
	var loading bool
	r.h.e.do(func() { loading = r.f.preview.loading })
	if c := r.ft.count(); c > n && loading {
		r.timer = c - 1
		r.ft.mu.Lock()
		r.waits = append(r.waits, r.ft.ds[r.timer])
		r.ft.mu.Unlock()
		return
	}
	r.waits = append(r.waits, 0)
}

// idle は、キーを送らずに d だけ時計を進める。その間に掛けたタイマーの時間が来るなら、その時点で開く。
func (r *holdRun) idle(d time.Duration) {
	r.t.Helper()
	if r.timer >= 0 {
		r.ft.mu.Lock()
		w := r.ft.ds[r.timer]
		r.ft.mu.Unlock()
		if w <= d {
			r.clk.add(w)
			r.fire(r.timer)
			d -= w
		}
	}
	r.clk.add(d)
}

// stats は、部品の今の期間の集計（閉じたときに記録へ書くもの）の写しを返す。
func (r *holdRun) stats() listKeyStats {
	r.t.Helper()
	var st listKeyStats
	r.h.e.do(func() {
		if r.f.stats == nil {
			r.t.Fatal("no stats")
		}
		st = *r.f.stats
	})
	return st
}

// 1 回だけ押した移動と、1 回ずつ押して進む移動（350 ms ごと）は、今までどおり毎回 previewDelay で開く。
// 押し続け（listStatsRepeat より短い間が listStatsHoldRun 回続いた後）は、間が listStatsBreak 未満の間は、
// 最後の移動のキーから previewHoldDelay まで開かない。30 ms の間隔に 150 ms と 250 ms の間が混じっても途中では開かず、
// 止まった後に 1 回だけ開く。押し始め（キーの繰り返しが始まるまでの待ち）では previewDelay で 1 回開く。
// 押し続けの後に listStatsBreak 以上空けた移動は previewDelay で開く（#491）。
// 画面の中の一覧、ファインダー、分割したペインの木で同じである。
//
// req: FR-149
func TestPreviewWaitWhileHeld(t *testing.T) {
	for _, place := range holdPlaces {
		t.Run(place, func(t *testing.T) { testPreviewWaitWhileHeld(t, place) })
	}
}

func testPreviewWaitWhileHeld(t *testing.T, place string) {
	ms := time.Millisecond
	r := startHold(t, place, 40)

	// 単発の移動は previewDelay で開く。
	r.key(2*time.Second, true)
	r.idle(2 * time.Second)
	if w := r.waits[0]; w != previewDelay {
		t.Errorf("single move waits %v, want %v", w, previewDelay)
	}
	if len(r.opens) != 2 {
		t.Fatalf("opens = %v, want 2 (the first item and the single move)", r.opens)
	}

	// 1 回ずつ押して中身を見ながら進む（350 ms ごと）。押し続けに入らず、毎回 previewDelay で開く。
	for range 5 {
		r.key(350*ms, true)
	}
	r.idle(2 * time.Second)
	for i, w := range r.waits[1:] {
		if w != previewDelay {
			t.Errorf("step %d of 350 ms steps waits %v, want %v", i+1, w, previewDelay)
		}
	}
	if len(r.opens) != 7 {
		t.Fatalf("opens with 350 ms steps = %v, want 7", r.opens)
	}

	// 押し始めの 1 つ目のキーの後、キーの繰り返しが始まるまで 300 ms 空き、その後 30 ms の間隔に 150 ms と 250 ms の間が混じる。
	// 押し始めでは previewDelay で 1 回開く。30 ms の間が 2 回続いた後は押し続けで、途中では開かない。
	base := len(r.waits)
	gaps := []time.Duration{2000, 300, 30, 30, 30, 150, 30, 30, 250, 30, 30, 30, 150, 30, 250, 30}
	stopAt := time.Duration(0)
	for _, g := range gaps {
		r.key(g*ms, true)
		stopAt = r.clk.now().Sub(r.start)
	}
	if len(r.opens) != 8 {
		t.Errorf("opens while holding = %v, want 8 (one at the start of the hold)", r.opens)
	}
	for i, w := range r.waits[base:] {
		want := previewHoldDelay
		if i < 3 { // 押し始めのキー、繰り返しの 1 つ目、30 ms の間の 1 回目（まだ 1 回）
			want = previewDelay
		}
		if w != want {
			t.Errorf("key %d of the hold waits %v, want %v", i, w, want)
		}
	}
	r.idle(2 * time.Second)
	if len(r.opens) != 9 {
		t.Fatalf("opens after stopping = %v, want 9", r.opens)
	}
	if got := r.opens[8] - stopAt; got != previewHoldDelay {
		t.Errorf("opened %v after the last key, want %v", got, previewHoldDelay)
	}
	var want, got string
	r.h.e.do(func() { want, got = r.h.e.previewKey(cursorPreview(r.f)), r.f.preview.key })
	if got != want {
		t.Errorf("opened %q, want the cursor item %q", got, want)
	}
	// 記録の「途中で開いた数」は、350 ms ごとの移動と押し始めの 1 回も数える（開いてから listStatsMidHold の内に次のキーが来た）。
	if st := r.stats(); st.previewOpens != 9 {
		t.Errorf("previewOpens %d, want 9", st.previewOpens)
	}

	// 押し続けの後でも、listStatsBreak 以上空けた移動は previewDelay で開く。
	r.key(listStatsBreak, true)
	r.idle(2 * time.Second)
	if w := r.waits[len(r.waits)-1]; w != previewDelay || len(r.opens) != 10 {
		t.Errorf("a move after a break waits %v, opens %d; want %v, 10", w, len(r.opens), previewDelay)
	}
}

// 押し続けの後に 500 ms 空けずに 1 回ずつ押す・刻むと、100 ms 以上の間が 2 回続いたところで押し続けを抜け、
// 2 回目のキーから previewDelay で開く（1 回目のキーは押し続けの扱いで previewHoldDelay）。
// 速く 3 回打った（150、90、90 ms）後の刻みも同じである（#491）。
//
// req: FR-149
func TestPreviewWaitAfterHold(t *testing.T) {
	ms := time.Millisecond
	hold := slices.Repeat([]time.Duration{30 * ms}, 10)
	steps := func(g time.Duration, n int) []time.Duration { return slices.Repeat([]time.Duration{g}, n) }
	cases := []struct {
		name string
		// gaps は、最初のキー（前に 2 s 空ける）の後の間の列である。
		gaps []time.Duration
		// waits は、各キーの待ちの長さで、h は previewHoldDelay、d は previewDelay である。
		waits string
		// opens は、最初の項目を含めて開いた数である。
		opens int
	}{
		// 押し続けの後に 400 ms ごと 6 回: 1 回目は 300 ms（400 ms の間に開く）、2 回目から 100 ms で開く。
		// 押し続けの止めた所と 1 回目で 1 回ずつ開く。
		{"hold-then-400ms", slices.Concat(hold, steps(400*ms, 6)), "dd" + strings.Repeat("h", 10) + strings.Repeat("d", 5), 1 + 2 + 5},
		// 押し続けの後に 180 ms ごと 11 回: 1 回目は 300 ms で開かず、2 回目から開く。
		{"hold-then-180ms", slices.Concat(hold, steps(180*ms, 11)), "dd" + strings.Repeat("h", 10) + strings.Repeat("d", 10), 1 + 10},
		// 速く 3 回打った後に 140〜190 ms で刻む: 90 ms の 2 回目で入り、140 ms は押し続けの揺れ、170 ms で抜ける。
		// 開くのは、1 つ目のキー（次まで 150 ms）と、抜けた後の 4 回。
		{"jjj-then-steps", []time.Duration{150 * ms, 90 * ms, 90 * ms, 140 * ms, 170 * ms, 190 * ms, 160 * ms, 150 * ms}, "dddhhdddd", 1 + 1 + 4},
		// 境目: ちょうど 100 ms は遅い間に数え（2 回続くと抜ける）、99 ms は速い間である。
		{"exactly-100ms", []time.Duration{30 * ms, 30 * ms, 30 * ms, 100 * ms, 100 * ms}, "ddhhhd", 1 + 1},
		{"99ms", []time.Duration{30 * ms, 30 * ms, 30 * ms, 99 * ms, 99 * ms}, "ddhhhh", 1 + 1},
		// 境目: ちょうど 500 ms で切れ目として抜け、499 ms は押し続けの揺れである（どちらも前のキーの 300 ms の間に 1 回開く）。
		{"exactly-500ms", []time.Duration{30 * ms, 30 * ms, 30 * ms, 500 * ms}, "ddhhd", 1 + 2},
		{"499ms", []time.Duration{30 * ms, 30 * ms, 30 * ms, 499 * ms}, "ddhhh", 1 + 2},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := startHold(t, "list", 40)
			r.key(2*time.Second, true)
			for _, g := range c.gaps {
				r.key(g, true)
			}
			r.idle(2 * time.Second)
			var got strings.Builder
			for _, w := range r.waits {
				if s, ok := map[time.Duration]string{previewHoldDelay: "h", previewDelay: "d"}[w]; ok {
					got.WriteString(s)
					continue
				}
				got.WriteString(w.String())
			}
			if got.String() != c.waits {
				t.Errorf("waits = %s, want %s", got.String(), c.waits)
			}
			if len(r.opens) != c.opens {
				t.Errorf("opens = %v, want %d", r.opens, c.opens)
			}
		})
	}
}

// 押し続けの後に移動のキーでない変化（拡張機能が項目を替えた、ファインダーの絞り込み）でカーソルの項目が替わったときは、
// 最後の移動のキーから previewHoldDelay までの残りを待つ（previewDelay より短くしない）。タイマーを掛けた時点から数えない（#491）。
//
// req: FR-149
func TestPreviewWaitRemainder(t *testing.T) {
	ms := time.Millisecond
	r := startHold(t, "list", 40)
	r.key(2*time.Second, true)
	for range 5 {
		r.key(30*ms, true)
	}
	if w := r.waits[len(r.waits)-1]; w != previewHoldDelay {
		t.Fatalf("hold waits %v, want %v", w, previewHoldDelay)
	}
	// change は、時計を d 進めてから、項目の並びはそのままにプレビューに出すものを 1 つずらし（拡張機能が項目を替えた）、
	// カーソルの項目に出すものを替えて、掛けたタイマーの長さを返す。
	change := func(d time.Duration) time.Duration {
		t.Helper()
		r.clk.add(d)
		n := r.ft.count()
		r.h.e.do(func() {
			rows := r.f.rows
			items := make([]ext.ViewItem, 0, len(rows))
			for i, row := range rows {
				items = append(items, ext.ViewItem{ID: row.id, Label: row.id, Preview: rows[(i+1)%len(rows)].preview})
			}
			r.h.e.setFloatContent(r.f, ext.ViewComponent{Kind: ext.ViewList, Items: items})
		})
		r.h.eventually("項目を替えた後のタイマー", func() bool { return r.ft.count() > n })
		r.ft.mu.Lock()
		defer r.ft.mu.Unlock()
		return r.ft.ds[len(r.ft.ds)-1]
	}
	if w := change(150 * ms); w != 150*ms {
		t.Errorf("150 ms after the last move key, waits %v, want 150ms", w)
	}
	if w := change(time.Second); w != previewDelay {
		t.Errorf("1 s after the last move key, waits %v, want %v", w, previewDelay)
	}
}

// 集計を途中で書き出して数え直しても（listFlushKeys）、押し続けの状態を引き継ぎ、待ちは previewHoldDelay のままである（#491）。
//
// req: FR-149
func TestPreviewWaitAcrossFlush(t *testing.T) {
	r := startHold(t, "list", 40)
	r.h.e.do(func() { r.h.e.listFlushKeys = 3 })
	r.key(2*time.Second, true)
	for range 8 {
		r.key(30*time.Millisecond, true)
	}
	for i, w := range r.waits[3:] {
		if w != previewHoldDelay {
			t.Errorf("key %d waits %v, want %v", i+3, w, previewHoldDelay)
		}
	}
	if lines, raw := readListStats(t, r.state); len(lines) < 2 || !lines[0].Partial {
		t.Errorf("no partial lines:\n%s", raw)
	}
}

// 2026-12-02 のオーナーの記録（list-keys.log の 2 行）の間隔の分布を真似た列では、押し続けの途中でプレビューを開かない
// （記録の previewOpensMidHold が 0）。止まった後には、押し続けの区切りごとに 1 回だけ開く（#491）。
//
// 記録は幅ごとの数しか持たないので、幅の中の値は決めて置いた。200〜500 ms の幅の 2 つは 220 ms と 280 ms にした
// （previewHoldDelay 以上の間は、押し続けの途中でも開く）。切れ目（500 ms 以上）は、開いてから次のキーまでが
// listStatsMidHold を超えるよう 800 ms 以上にした。
// 直す前（いつも previewDelay で開く）は、217 桁の列で開いた数 9 と途中で開いた数 4 になり、記録と同じ数になる。
//
// req: FR-149
func TestPreviewWaitRecordedHold(t *testing.T) {
	ms := time.Millisecond
	repeat := func(v time.Duration, n int) []time.Duration { return slices.Repeat([]time.Duration{v * ms}, n) }
	cases := []struct {
		name string
		// segs は、切れ目で分けた押し続けの、キーの間隔の列である。最初のキーの前は切れ目である。
		segs [][]time.Duration
		gaps []int
		// opens は、プレビューを開く数（最初の項目を含む）である。
		opens int
	}{
		{
			// 217 桁の窓: 移動のキー 64、間隔 9、42、5、2、2、切れ目 3。
			name: "217cols",
			segs: [][]time.Duration{
				slices.Concat(repeat(30, 6), []time.Duration{120 * ms}, repeat(35, 5), repeat(10, 3), []time.Duration{220 * ms}, repeat(40, 4)),
				slices.Concat(repeat(45, 8), repeat(60, 2), repeat(20, 3), []time.Duration{180 * ms}, repeat(28, 5)),
				slices.Concat(repeat(33, 7), repeat(80, 3), []time.Duration{280 * ms}, repeat(15, 3), repeat(48, 3)),
				slices.Concat(repeat(26, 4)),
			},
			// 記録では開いた 9 回のうち 4 回が途中で、残りの 5 回は最初の項目と 4 つの区切りの後と数が合うので、
			// 100 ms を超える 4 つの間は押し続けの途中に置いた。
			gaps:  []int{9, 42, 5, 2, 2},
			opens: 5,
		},
		{
			// 116 桁の窓: 移動のキー 32、間隔 2、24、2、0、1、切れ目 2。プレビューを開いた 5 回のうち途中は 0 回だったので、
			// 200〜500 ms の 1 つは押し続けの途中の揺れではない。押し始めのキーの繰り返しの待ち（450 ms）として、区切りの最初に置いた。
			// 最初のキーは単発なので previewDelay で開き、開いてから次のキーまでが listStatsMidHold を超える（記録と同じく開いた 5 回）。
			name: "116cols",
			segs: [][]time.Duration{
				slices.Concat(repeat(30, 10), repeat(12, 2)),
				slices.Concat(repeat(40, 8), repeat(70, 2)),
				slices.Concat([]time.Duration{450 * ms}, repeat(36, 6)),
			},
			gaps:  []int{2, 24, 2, 0, 1},
			opens: 5,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := startHold(t, "list", 70)
			down := true
			moved := 0
			for i, seg := range c.segs {
				r.key(time.Duration(800+400*i)*ms, down)
				moved++
				for _, g := range seg {
					// 一覧の端で止まらないよう、端の手前で向きを変える。
					if moved%60 == 0 {
						down = !down
					}
					r.key(g, down)
					moved++
				}
			}
			r.idle(2 * time.Second)
			r.h.keys("<Esc>")
			r.h.settle()
			lines, raw := readListStats(t, r.state)
			if len(lines) != 1 {
				t.Fatalf("lines = %d, want 1:\n%s", len(lines), raw)
			}
			l := lines[0]
			if !slices.Equal(l.Gaps, c.gaps) || l.Breaks != len(c.segs)-1 {
				t.Fatalf("gaps %v, breaks %d; want %v, %d (the sequence does not follow the record)", l.Gaps, l.Breaks, c.gaps, len(c.segs)-1)
			}
			if l.MidHold != 0 {
				t.Errorf("previewOpensMidHold = %d, want 0 (opens at %v)", l.MidHold, r.opens)
			}
			if l.PreviewOpens != c.opens {
				t.Errorf("previewOpens = %d, want %d (opens at %v)", l.PreviewOpens, c.opens, r.opens)
			}
		})
	}
}
