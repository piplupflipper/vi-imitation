package editor

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
)

// <C-c> の後始末（settleInterrupt）のテストである。

// stoppedClock は、進まない時計である。負荷で処理が遅れても、<C-c> の順番を待つ上限（interruptLimit）に当たらないようにする。
func stoppedClock() time.Time { return time.Unix(1000, 0) }

// batch は、keys がまとめて列に届いた形を作る。
func (h *harness) batch(keys string) {
	h.t.Helper()
	h.keysQueued(keys)
	h.settle()
}

// <C-c> を前後のキーと続けて送っても、間を空けて打ったときと同じ結果になる（#1160）。
// 途中のキー、挿入したテキスト、モードが残ると、続くキーが違う操作になる。
//
// req: FR-01, FR-41
func TestInterruptTypedAhead(t *testing.T) {
	for _, tt := range []struct{ keys, text string }{
		{"d<C-c>j", "one two\ntwo\nthree"},
		{"3<C-c>x", "ne two\ntwo\nthree"},
		{`"a<C-c>yyP`, "one two\none two\ntwo\nthree"},
		{"f<C-c>x", "ne two\ntwo\nthree"},
		{"cw<C-c>x", "two\ntwo\nthree"},
		{"ihello<C-c>x", "hellone two\ntwo\nthree"},
		{"vj<C-c>x", "one two\nwo\nthree"},
		{"<C-v>j<C-c>x", "one two\nwo\nthree"},
		{":s/one/X<C-c>x", "ne two\ntwo\nthree"},
		{"/two<C-c>x", "ne two\ntwo\nthree"},
		{"xx<C-c>x", " two\ntwo\nthree"},
		{"g<C-c>x", "ne two\ntwo\nthree"}, // キーの割り当て（gx）の途中
		{"ij<C-c>x", "one two\ntwo\nthree"},
		// <C-c> が 2 つある列では、2 つ目の <C-c> の印が、間のキーの処理を誤って止めない。
		{"j<C-c>ihello<C-c>", "one two\nhellotwo\nthree"},
		{"ihe<C-c>allo<C-c>x", "hellone two\ntwo\nthree"},
		{"d<C-c>cw<C-c>x", "two\ntwo\nthree"},
		{"d<C-c><C-c>j", "one two\ntwo\nthree"},
		{"<C-c><C-c>x", "ne two\ntwo\nthree"},
		{":s/a<C-c>vj<C-c>x", "one two\nwo\nthree"},
		{"g<C-c>g<C-c>x", "ne two\ntwo\nthree"},
		{"ddu<C-c>ddp<C-c>x", "two\nne two\nthree"},
	} {
		t.Run(tt.keys, func(t *testing.T) {
			var got [2]string
			for i := range got {
				h := start(t, Config{Now: stoppedClock, WorkDir: writeFiles(t, map[string]string{"a.txt": "one two\ntwo\nthree\n"}), Keymap: normalKeys("gx", "dd")}, "a.txt")
				if i == 0 {
					for _, k := range editcmd.MustParseKeys(tt.keys) {
						h.term.in <- TermEvent{Key: k}
						h.sent++
						h.settle()
					}
				} else {
					h.batch(tt.keys)
				}
				h.e.do(func() {
					st := h.cur().state
					got[i] = fmt.Sprintf("%q %v %v 途中=%v,%v message=%q", h.cur().buf.Text(), st.Cursor(), st.Mode(), st.Pending(), h.e.remap.pendingKeys(), h.messageInLoop().Text)
				})
				h.noInterruptLeft()
			}
			if got[0] != got[1] {
				t.Errorf("間を空けたとき %s\n続けたとき %s", got[0], got[1])
			}
			if !strings.HasPrefix(got[1], fmt.Sprintf("%q ", tt.text)) {
				t.Errorf("続けたとき %s, want %q", got[1], tt.text)
			}
		})
	}
}

// 処理が <C-c> で止まったときは、<C-c> より前に先打ちしたキーを捨て、後のキーは処理する。
//
// req: FR-05
func TestInterruptDropsTypedAhead(t *testing.T) {
	h := start(t, Config{Now: stoppedClock, WorkDir: writeFiles(t, map[string]string{"a.txt": "a\nb\n"})}, "a.txt")
	h.setMacro("jk")
	h.batch("999999999@add<C-c>x")
	if got := h.text(); got != "\nb" {
		t.Errorf("text = %q（dd を捨て、x を処理するはず）", got)
	}
	h.noInterruptLeft()
}

// 列に <C-c> が 2 つあるとき、2 つ目は、1 つ目を処理した後も、間のキーで始めた処理を止める。
// 1 つ目の <C-c> が、単独で処理される、再生を止める、外部のコマンドを止める、補完の候補の待ちを止める、のどのときも同じである。
//
// req: FR-05, FR-19, FR-81, FR-199
func TestInterruptSecond(t *testing.T) {
	const loop = "999999999@a"
	for _, tt := range []struct{ name, keys, text string }{
		{"単独", "j<C-c>" + loop + "<C-c>x", "a\n"},
		{"再生", loop + "<C-c>" + loop + "<C-c>x", "\nb"},
		{"外部のコマンド", ":r !sleep 30<CR><C-c>" + loop + "<C-c>x", "\nb"},
		{"補完", ":e a<Tab><C-c><C-u>s/a/a/<CR>" + loop + "<C-c>x", "\nb"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("SHELL", "/bin/sh")
			h := start(t, Config{Now: stoppedClock, WorkDir: writeFiles(t, map[string]string{"a.txt": "a\nb\n"})}, "a.txt")
			h.setMacro("0^") // 失敗しないので、中断しない限り終わらない
			h.e.do(func() {
				h.e.wildCollect = func(ctx context.Context, _ fileQuery) ([]string, []string, error) {
					<-ctx.Done()
					return nil, nil, ctx.Err()
				}
			})
			h.keysQueued(tt.keys)
			h.eventually("2 つ目の <C-c> の中断", func() bool { return h.e.keys.empty() && h.e.shell == nil && h.e.op.completionJob == nil })
			if got := h.text(); got != tt.text {
				t.Errorf("text = %q, want %q", got, tt.text)
			}
			h.noInterruptLeft()
		})
	}
}

// <C-c> を受け取ってから上限（interruptLimit）が過ぎたら、その client の、<C-c> より前の入力だけを捨てる。
//
// req: FR-41, FR-58
func TestKeyQueueDropStale(t *testing.T) {
	a, b := &clientView{}, &clientView{}
	comp := &component{}
	t0 := time.Unix(1000, 0)
	key := func(c *clientView, r rune) keyInput { return keyInput{c: c, key: editcmd.Rune(r), at: t0} }
	intr := func(c *clientView, at time.Time) keyInput { return keyInput{c: c, key: interruptKey, at: at} }
	late := t0.Add(50 * time.Millisecond)
	for _, tt := range []struct {
		name string
		in   []keyInput
		// before と after は、t0 から上限の 1 ns 前と、上限ちょうどの時点に残る入力の番号である。
		before, after []int
	}{
		{"1 つの client", []keyInput{key(a, 'i'), key(a, 'x'), intr(a, t0), key(a, 'y')}, []int{0, 1, 2, 3}, []int{2, 3}},
		{"<C-c> が無い", []keyInput{key(a, 'i'), key(a, 'x')}, []int{0, 1}, []int{0, 1}},
		{"別の client のキーが間にある", []keyInput{key(a, 'i'), key(b, 'x'), key(a, 'x'), intr(a, t0), key(b, 'y')}, []int{0, 1, 2, 3, 4}, []int{1, 3, 4}},
		{"別の client の <C-c>", []keyInput{key(a, 'i'), key(b, 'x'), intr(b, t0), intr(a, late)}, []int{0, 1, 2, 3}, []int{0, 2, 3}},
		{"部品の client のキー", []keyInput{{c: a, comp: comp, key: editcmd.Rune('j'), at: t0}, key(a, 'x'), {c: a, comp: comp, key: interruptKey, at: t0}}, []int{0, 1, 2}, []int{2}},
		{"貼り付け", []keyInput{{c: a, paste: "text"}, {c: b, paste: "text"}, intr(a, t0), {c: a, paste: "text"}}, []int{0, 1, 2, 3}, []int{1, 2, 3}},
		{"2 つの <C-c> の 1 つ目だけが上限", []keyInput{key(a, 'i'), intr(a, t0), key(a, 'x'), intr(a, late)}, []int{0, 1, 2, 3}, []int{1, 2, 3}},
		{"2 つの <C-c> の両方が上限", []keyInput{key(a, 'i'), intr(a, t0), key(a, 'x'), intr(a, t0), key(a, 'y')}, []int{0, 1, 2, 3, 4}, []int{1, 3, 4}},
		{"時刻の無い <C-c>", []keyInput{key(a, 'i'), intr(a, time.Time{})}, []int{0, 1}, []int{0, 1}},
	} {
		for _, putBack := range []bool{false, true} {
			q := newKeyQueue()
			if putBack {
				q.putBack(tt.in...) // 列へ戻しても、時刻は元のままである
			} else {
				for _, in := range tt.in {
					if in.interrupts() {
						q.pushInterrupt(in)
					} else {
						q.push(in)
					}
				}
			}
			for _, step := range []struct {
				now  time.Time
				want []int
			}{{t0.Add(interruptLimit - 1), tt.before}, {t0.Add(interruptLimit), tt.after}} {
				q.dropStale(step.now, interruptLimit)
				var want []keyInput
				for _, i := range step.want {
					in := tt.in[i]
					in.putBack = putBack
					want = append(want, in)
				}
				if !slices.Equal(q.items, want) {
					t.Errorf("%s（列へ戻した = %v）、%v の後: %d 個, want %v 番目", tt.name, putBack, step.now.Sub(t0), len(q.items), step.want)
				}
			}
			for _, c := range []*clientView{a, b} {
				q.syncInterrupt(c)
				if want := slices.ContainsFunc(tt.in, func(in keyInput) bool { return in.c == c && in.interrupts() }); c.intr.Load() != want {
					t.Errorf("%s: 印 = %v, want %v", tt.name, !want, want)
				}
			}
		}
	}
}

// 溜まったキーの処理で <C-c> の順番が上限までに来なければ、<C-c> より前のキーを捨て、<C-c> は処理する。途中のキーとモードは残らない。
//
// req: FR-41
func TestInterruptLimit(t *testing.T) {
	for _, tt := range []struct {
		name, keys string
		// spend は、1 つ目のキーの処理にかかった時間である。
		spend time.Duration
		text  string
	}{
		{"上限の手前", "ihello<C-c>x", interruptLimit - 1, "hellone two\ntwo"},
		{"上限", "ihello<C-c>x", interruptLimit, "ne two\ntwo"},
		{"途中のキー、上限の手前", "dj<C-c>x", interruptLimit - 1, ""},
		{"途中のキー、上限", "dj<C-c>x", interruptLimit, "ne two\ntwo"},
		{"割り当ての途中、上限", "gx<C-c>x", interruptLimit, "ne two\ntwo"},
		{"2 つの <C-c>、上限", "ihe<C-c>dd<C-c>x", interruptLimit, "ne two\ntwo"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			g := startGap(t, Config{WorkDir: writeFiles(t, map[string]string{"a.txt": "one two\ntwo\n"}), Keymap: normalKeys("gx", "dd")}, "a.txt")
			g.e.do(func() {
				g.keys(tt.keys)
				for g.e.forwarded.Load() != g.sent {
					time.Sleep(time.Millisecond)
				}
				// 1 つ目のキーを処理し、その間に時間がたった形を作る。
				g.e.handleKeys()
				g.clk.add(tt.spend)
			})
			g.ran()
			text, mode, _ := g.state()
			if text != tt.text || mode != command.ModeNormal {
				t.Errorf("text = %q、%v, want %q", text, mode, tt.text)
			}
			g.noInterruptLeft()
		})
	}
}

// interruptWhen は、sts のどれかが再生の次のキーへ進む前の確かめ（command.State.Interrupted）で when が真になったときに、
// client c の <C-c> が届いた形を 1 回だけ作り、作ったら *fired を真にする。late なら、その確かめの直後に届き、次のキーは処理される。
// イベントループの goroutine で呼ぶ。
func (h *harness) interruptWhen(fired *bool, c *clientView, late bool, when func() bool, sts ...*command.State) {
	for _, st := range sts {
		orig := st.Interrupted
		st.Interrupted = func() bool {
			before := orig()
			if *fired || !when() {
				return before
			}
			*fired = true
			h.e.keys.pushInterrupt(keyInput{c: c, key: interruptKey, at: h.e.cfg.Now()})
			signal(h.e.intrCh)
			if late {
				return before
			}
			return orig()
		}
	}
}

// interruptSettled は、interruptWhen の <C-c> で処理が止まり、後始末が済むまで待ち、<C-c> を後からキーとして処理していないことを確かめる。
func (h *harness) interruptSettled(fired *bool) {
	h.t.Helper()
	h.eventually("中断", func() bool { return *fired && h.e.shell == nil && !h.e.replayPending() })
	h.noInterruptLeft()
	h.e.do(func() {
		if h.e.input.key == interruptKey {
			h.t.Error("止めた後に、<C-c> をキーとして処理した")
		}
	})
}

// 待ちの後の再生の続きの途中に <C-c> が届いたら、続きを止め、「中断しました」を残す（#1161）。
// 前は、<C-c> が列に残り、後で <Esc> として処理して「中断しました」を消した。
//
// req: FR-19, FR-81
func TestInterruptDuringResume(t *testing.T) {
	for _, tt := range []struct{ name, macro, text string }{
		{"拡張機能のコマンド", ":fake.upper\rjx", "A1\nb2\nc3"},
		{"拡張機能のテキストオブジェクト", "dizjx", "\nb2\nc3"},
		{"外部のコマンド", ":r !echo x\rjx", "a1\nx\nb2\nc3"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("SHELL", "/bin/sh")
			h := start(t, Config{WorkDir: writeFiles(t, map[string]string{"a.txt": "a1\nb2\nc3\n"}), Extensions: fakeSpecs(t), ReplayTimeout: time.Minute}, "a.txt")
			h.setMacro(tt.macro)
			var fired bool
			h.e.do(func() {
				bs := h.cur()
				h.interruptWhen(&fired, h.e.view, false, func() bool { return bs.buf.Text() == tt.text }, bs.state)
			})
			h.keys("@a")
			h.interruptSettled(&fired)
			h.expectInterrupted()
			if got := h.text(); got != tt.text {
				t.Errorf("text = %q, want %q（続きの jx は働かない）", got, tt.text)
			}
		})
	}
	// ファインダーの項目を選んだ後の続き（keyReplayAnswered）。
	t.Run("ファインダーの選択", func(t *testing.T) {
		h := start(t, Config{WorkDir: writeFiles(t, map[string]string{"a.txt": "a1\nb2\nc3\n"}), Extensions: fakeSpecs(t), ReplayTimeout: time.Minute}, "a.txt")
		h.setMacro(":fake.syncfinder\rhold\rjjj")
		h.keys("@a")
		h.eventually("一覧の待ち", func() bool { w := h.e.view.replay; return w != nil && w.selecting && w.params == nil })
		var fired bool
		h.e.do(func() {
			f, c := h.floatInLoop(), h.e.view
			h.interruptWhen(&fired, c, false, func() bool { return c.replay == nil }, f.base.state, f.bs.state)
			h.e.viewUpdate(&exthost.ViewUpdate{Extension: "fake", Params: ext.ViewUpdateParams{
				View: ext.ViewID(f.id), Seq: f.inputSeq, Component: ext.ViewComponent{Kind: ext.ViewFinder, Items: []ext.ViewItem{{ID: "a", Label: "apple"}}},
			}})
		})
		h.interruptSettled(&fired) // メッセージは、fake の閉じた知らせが後から上書きするので比べない
	})
}

// 待ちの後の続きの中で、また待ちを始めたのと同じ頃に <C-c> が届いたら、その待ちを中断する。
//
// req: FR-19, FR-81
func TestInterruptNextWaitOfResume(t *testing.T) {
	typed := func(st *command.State, line string) bool {
		return st.Mode() == command.ModeCommandLine && st.CommandLine() == line
	}
	for _, tt := range []struct {
		name, macro string
		when        func(st *command.State) bool // 次のキーで 2 つ目の待ちを始めるか
	}{
		{"外部のコマンドの後の外部のコマンド", ":r !echo x\r:r !sleep 30\rjx", func(st *command.State) bool { return typed(st, "r !sleep 30") }},
		{"拡張機能の応答の後の外部のコマンド", ":fake.upper\r:r !sleep 30\rjx", func(st *command.State) bool { return typed(st, "r !sleep 30") }},
		{"外部のコマンドの後の拡張機能の応答", ":r !echo x\rcihjx", nil},
		{"拡張機能の応答の後の拡張機能の応答", ":fake.upper\rcihjx", nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("SHELL", "/bin/sh")
			h := start(t, Config{WorkDir: writeFiles(t, map[string]string{"a.txt": "a1\nb2\nc3\n"}), Extensions: fakeSpecs(t), ReplayTimeout: time.Minute}, "a.txt")
			h.setMacro(tt.macro)
			var fired bool
			h.e.do(func() {
				st, pending := h.cur().state, 0
				when := func() bool {
					if tt.when != nil {
						return tt.when(st)
					}
					// c の後と ci の後の 2 回目の確かめの、次のキー（h）で待つ。
					if st.Mode() == command.ModeNormal && st.Pending() {
						pending++
					}
					return pending == 2
				}
				h.interruptWhen(&fired, h.e.view, true, when, st)
			})
			began := time.Now()
			h.keys("@a")
			h.interruptSettled(&fired)
			h.expectInterrupted()
			if d := waited(began); d > 9*time.Second {
				t.Errorf("止まるまで %v（2 つ目の待ちを中断していない）", d)
			}
			h.e.do(func() {
				if st := h.cur().state; st.Mode() != command.ModeNormal || st.Pending() || h.e.shell != nil || h.e.replayPending() {
					t.Errorf("mode = %v, 途中 = %v, 待ち = %v, %v", st.Mode(), st.Pending(), h.e.shell != nil, h.e.replayPending())
				}
			})
		})
	}
}

// A の続きの途中に届いた <C-c> は、打った client の処理だけを止める。別の client B の待ちと、A の続きのどちらにも、互いの <C-c> は効かない。
//
// req: FR-19, FR-58, FR-81
func TestInterruptResumeOtherClient(t *testing.T) {
	for _, tt := range []struct {
		name string
		byB  bool // B が <C-c> を打つ
		text string
	}{
		{"A の <C-c>", false, "abc\nx"},
		{"B の <C-c>", true, "abc"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h, b, _ := startWaitPair(t)
			ac, bc := h.peerOf(h.term), h.peerOf(b.term)
			h.setMacro("dihx") // B は、再生の途中で fake.hang の応答を待つ
			b.keys("@a")
			h.eventually("B の待ち", func() bool { return bc.replay != nil })
			h.keys("l")
			h.settleOther()
			h.setMacro(":r !echo x\rdd")
			var fired bool
			h.e.do(func() {
				bs, c := h.cur(), ac
				if tt.byB {
					c = bc
				}
				h.interruptWhen(&fired, c, false, func() bool { return bs.buf.Text() == "abc\nx" }, bs.state)
			})
			h.keys("@a")
			h.eventually("A の続きの終わり", func() bool {
				return fired && h.e.shell == nil && h.bufferTextInLoop("a.txt") == tt.text
			})
			if msg := h.messageOf(ac); (msg == "中断しました") == tt.byB {
				t.Errorf("A の message = %q", msg)
			}
			if tt.byB {
				h.eventually("B の待ちの中断", func() bool { return bc.replay == nil })
			} else {
				h.e.do(func() {
					if bc.replay == nil {
						t.Error("A の <C-c> で、B の待ちが終わった")
					}
				})
				b.keys("<C-c>")
			}
			h.noInterruptLeft()
		})
	}
}

// 再生の待ちの間に画面が替わったか、ペインが閉じて、残りを止めて知らせる（errReplayMoved、leftReplayErr、errReplayPaneClosed）ときも、
// 同じ頃に届いた <C-c> の印とキーは残らず、残りのキー（x）はどのファイルも書き換えない。
// 結果より先に届いた <C-c> は、中断として扱う。止めて知らせる処理の途中に届いた <C-c> は、止めた後に打ったキーとして処理する。
//
// req: FR-19
func TestInterruptDuringReplayNotice(t *testing.T) {
	const closed = "拡張機能 steps の処理を待つ間にペインが閉じたので、再生を止めました"
	for _, tt := range []struct {
		name, macro string
		pane        bool // a.txt のペインの部品の中で再生する
		ready       func(h *harness, w *replayWait) bool
		move        bool // 待つ間に、ほかの拡張機能の代わりに b.txt へ移る
		notice      string
	}{
		{name: "待ちを始めたバッファが残り、画面だけが替わった", macro: ":steps.do hold\rx", move: true, notice: "拡張機能 steps の steps.do " + replayMoved},
		{
			name: "バッファを離れ、使えない結果が届いた", macro: ":steps.do open=B hold edit\rx",
			ready: func(h *harness, _ *replayWait) bool { return filepath.Base(h.cur().path) == "b.txt" }, notice: "拡張機能 steps の steps.do " + replayMoved,
		},
		{
			name: "項目の選択を待つ間に、画面が替わった", macro: ":steps.arm close hold\r:steps.do popup=list\r\rx", move: true,
			ready: func(h *harness, w *replayWait) bool {
				return w.ref.ID == ext.MethodViewSelectSync && h.floatInLoop() == nil
			},
			notice: "拡張機能 steps の " + ext.MethodViewSelectSync + " " + replayMoved,
		},
		{
			name: "コマンドを待つ間に、ペインが閉じた", macro: ":steps.do close hold\rx", pane: true,
			ready: func(h *harness, _ *replayWait) bool { return len(h.e.panes) == 0 }, notice: closed,
		},
	} {
		for _, during := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s、処理の途中=%v", tt.name, during), func(t *testing.T) {
				dir := writeFiles(t, map[string]string{"a.txt": "abc\n", "b.txt": "123\n"})
				b := filepath.Join(dir, "b.txt")
				var calls muxCalls
				cfg := Config{Now: stoppedClock, WorkDir: dir, Extensions: []exthost.Spec{fakeStepsSpec(t)}, ReplayTimeout: 30 * time.Second}
				calls.config(&cfg)
				h := start(t, cfg)
				p := h.attach(ClientInfo{ID: 2, Pane: "%9", Files: []string{filepath.Join(dir, "a.txt")}})
				c := h.peerOf(p.term)
				p.keys("yy") // クリップボードへ送るものを作る（onClipboard）
				h.settle()
				play := p.keys
				if tt.pane {
					p.keys(":steps.do pane=list<CR>")
					h.eventually("OpenPane", func() bool { _, ok := calls.last(true); return ok })
					call, _ := calls.last(true)
					comp := h.attachComponent(call.view, true)
					comp.waitScreen("first")
					play = comp.keys
				}
				h.setMacro(strings.ReplaceAll(tt.macro, "=B", "="+b))
				play("@a")
				h.eventually("待ち", func() bool { return c.replay != nil && (tt.ready == nil || tt.ready(h, c.replay)) })
				if tt.move {
					h.openElsewhere(t, b)
				}
				fired := false
				push := func() {
					fired = true
					// 知らせ（intrCh）は送らず、Run が先に結果を取り出した形にする。
					h.e.keys.pushInterrupt(keyInput{c: c, key: interruptKey, at: stoppedClock()})
				}
				h.e.do(func() {
					if during {
						p.term.onClipboard = push
						h.e.clipPushes = 0
					} else {
						push()
					}
				})
				releaseSteps(t)
				h.eventually("再生の終わり", func() bool { return fired && c.replay == nil })
				h.noInterruptLeft()
				h.e.do(func() {
					if got := h.shownPrefix(tt.notice); got != during {
						t.Errorf("止めた知らせ = %v, want %v（message %q）", got, during, h.e.viewOf(c).message.Text)
					}
					if got := h.e.viewOf(c).message.Text; !during && got != "中断しました" {
						t.Errorf("message = %q", got)
					}
					if !h.e.keys.empty() {
						t.Error("列にキーが残った")
					}
				})
				if a, b := h.bufferText("a.txt"), h.bufferText("b.txt"); a != "abc" || b != "123" && b != "<none>" {
					t.Errorf("a.txt = %q, b.txt = %q（どちらも変わらないはず）", a, b)
				}
			})
		}
	}
}

// 窓を待つ間に <C-c> と <Esc> が続けて届き、<Esc> で待ちをやめたら、一緒に捨てた <C-c> の印も下ろす（#1152）。
// 印が残ると、キーを挟まずに始まる問い合わせ（拡張機能と MCP の buffer/save の、保存の前の整形）が中断し、整形しないまま保存する。
//
// req: FR-461
func TestEscapeWindowWaitClearsInterrupt(t *testing.T) {
	for _, keys := range []string{"<C-c><Esc>", "x<C-c>y<Esc>", "<C-c><C-c><Esc>"} {
		t.Run(keys, func(t *testing.T) {
			g := gates{t: t, dir: t.TempDir()}
			dir := writeFiles(t, map[string]string{"a.txt": "fmt\ntwo\n"})
			specs := append(helpFinderSpecs(t, helpFinderGate+g.path("list")), fakeSpecs(t)...)
			h := start(t, Config{Now: stoppedClock, WorkDir: dir, Extensions: specs, StartSyncTimeout: time.Minute, Host: exthost.Config{WillSaveTimeout: time.Minute}}, "a.txt")
			h.keys(`\d`) // fake を起動しておく
			h.eventually("拡張機能の稼働", func() bool { return h.state("fake") == exthost.StateRunning })
			h.settle()
			h.keys(":help<CR>")
			h.eventually("窓の待ち", func() bool { return h.e.view.windowWait != nil })
			h.e.do(func() {
				c := h.e.view
				for _, k := range editcmd.MustParseKeys(keys) {
					in := keyInput{c: c, key: k, at: stoppedClock()}
					if in.interrupts() {
						h.e.keys.pushInterrupt(in)
					} else {
						h.e.keys.push(in)
					}
				}
				h.e.handleKeys() // Run が、中断の知らせ（intrCh）より先に、キーの知らせを受けた形
				if c.windowWait != nil || c.intr.Load() {
					t.Errorf("待ち = %v、印 = %v（どちらも残らないはず）", c.windowWait != nil, c.intr.Load())
				}
				bs := h.cur()
				if _, err := h.e.save(bs, bs.path, false); err != nil {
					t.Error(err)
				}
			})
			if got := readFile(t, filepath.Join(dir, "a.txt")); got != "FMT\ntwo\n" {
				t.Errorf("保存した a.txt = %q（整形が中断した）", got)
			}
			h.noInterruptLeft()
		})
	}
}

// 再生の途中で開いたポップアップを端末多重化ソフトで開けなければ、<C-c> を打ったときと同じく再生を止める。
// <C-c> は打っていないので、中断の印は立てない（#1152）。
//
// req: FR-19
func TestReplayStopsWhenPopupFails(t *testing.T) {
	var calls muxCalls
	cfg := Config{WorkDir: writeFiles(t, map[string]string{"a.txt": "abc\n"}), Extensions: []exthost.Spec{fakeStepsSpec(t)}, ReplayTimeout: time.Minute}
	calls.config(&cfg)
	fail := make(chan struct{})
	cfg.OpenPopup = func(string, uint64, string, PopupOptions) error {
		<-fail
		return errors.New("no popup")
	}
	h := start(t, cfg)
	p := h.attach(ClientInfo{ID: 2, Pane: "%9", Files: []string{filepath.Join(cfg.WorkDir, "a.txt")}})
	c := h.peerOf(p.term)
	p.keys("l") // レジスターは操作中の client の State が持つので、c を操作中にする
	h.settle()
	h.setMacro(":steps.do popup=list hold\rx")
	p.keys("@a")
	h.eventually("ポップアップの後の待ち", func() bool { return c.replay != nil && h.e.viewOf(c).float != nil })
	close(fail)
	h.eventually("再生の中断", func() bool { return c.replay == nil })
	h.e.do(func() {
		if c.intr.Load() {
			t.Error("打っていない <C-c> の印が立った")
		}
	})
	releaseSteps(t)
	h.settle()
	if got := h.bufferText("a.txt"); got != "abc" {
		t.Errorf("a.txt = %q（残りの x は働かないはず）", got)
	}
}

// interruptAll は、st の再生の 1 個目のキーを処理する直前に、<C-c> の入力 ins が順に届いた形を 1 回だけ作り、作ったら *fired を真にする。
// late なら、中断の確かめの直後に届き、1 個目のキーは処理される。イベントループの goroutine で呼ぶ。
func (h *harness) interruptAll(fired *bool, st *command.State, late bool, ins ...keyInput) {
	orig, checks := st.Interrupted, 0
	st.Interrupted = func() bool {
		before := orig()
		// 再生は、くり返しの始めと、1 個目のキーの前に確かめる（command.State の playKeys）。
		if checks++; *fired || checks < 2 {
			return before
		}
		*fired = true
		for _, in := range ins {
			in.key, in.at = interruptKey, h.e.cfg.Now()
			h.e.keys.pushInterrupt(in)
		}
		signal(h.e.intrCh)
		if late {
			return before
		}
		return orig()
	}
}

// expectOperating は、c が、読み込んでいる client で、操作中の client でもあることを確かめる。片方だけが c だと、処理の続きが、c の画面の
// 状態と、別の client のキーのタイマー（armKeyTimer）を組み合わせて使う。
func (h *harness) expectOperating(c *clientView) {
	h.t.Helper()
	h.e.do(func() {
		if h.e.view != c || h.e.op != c {
			h.t.Errorf("読み込んでいる client = %d、操作中の client = %d, want どちらも %d", h.e.view.info.ID, h.e.op.info.ID, c.info.ID)
		}
	})
}

// ペインの部品でキーを処理している間に、A の <C-c> と、補完の候補、窓、ファインダーの一覧のどれかを待っている別の client B の <C-c> が
// 届いても、A をペインから元のタブへ戻す（#1194）。戻さないと、A がタブで打つキーが、ペインのバッファか、A の別のタブを編集する。
// A がタブでキーを処理していたときも含めて、A を操作中の client のままにする。
//
// req: FR-58, FR-115
func TestInterruptPaneWithOtherWait(t *testing.T) {
	const other = "def\nghi"
	const completion, window, list = "補完", "窓", "再生中のファインダーの一覧"
	for _, wait := range []string{completion, window, list} {
		for _, tt := range []struct {
			name, keys, macro string
			late              bool // <C-c> は、何も止めない
			timeout           bool // keys の後に、キーの時間切れで確定する
			inTab             bool // A は、ペインでなくタブで打つ
		}{
			{name: "再生を止めた", keys: "99999@a", macro: "0$"},
			{name: "止めるものが無い", keys: "@a", macro: "0", late: true},
			{name: "時間切れで確定したキー", keys: "Q", macro: "0$", timeout: true},
			{name: "タブで再生を止めた", keys: "99999@a", macro: "0$", inTab: true},
		} {
			t.Run(wait+"、"+tt.name, func(t *testing.T) {
				gate := gates{t: t, dir: t.TempDir()}
				dir := writeFiles(t, map[string]string{"a.txt": opensText + "\n", "b.txt": other + "\n", "c.txt": "c\n"})
				cfg := Config{
					WorkDir: dir, Keymap: normalKeys("Q", "99999@a", "Qx", "dd"), StartSyncTimeout: time.Minute,
					Extensions: append(helpFinderSpecs(t, helpFinderGate+gate.path("list")), fakeSpecs(t)...),
				}
				var calls muxCalls
				calls.config(&cfg)
				g := startGap(t, cfg, "b.txt")
				peer := g.attach(ClientInfo{ID: 2, Pane: "%9", Files: []string{filepath.Join(dir, "c.txt"), filepath.Join(dir, "a.txt")}})
				bc, ac := g.clientPair(peer)
				g.a = ac
				peer.keys(":e a.txt<CR>") // 並びの先頭でないタブにする
				peer.keys(":fake.pane input<CR>")
				g.eventually("ペイン", func() bool { _, ok := calls.last(true); return ok && len(g.e.viewOf(ac).panes) == 1 })
				call, _ := calls.last(true)
				g.waitPaneOpened(call.view)
				comp := g.attachComponent(call.view, true)

				switch wait {
				case completion:
					defer g.holdCompletion()()
				case window:
					g.keys(":help<CR>")
				case list:
					g.keys("l")
					g.settle()
					g.setMacro(":fake.syncfinder\rhold\r")
					g.keys("@a")
					g.eventually("一覧の待ち", func() bool { return bc.replay != nil && bc.replay.selecting && bc.replay.params == nil })
				}
				waiting := func() bool { return bc.completionJob != nil || bc.windowWait != nil || bc.replay != nil }
				g.eventually("B の待ち", waiting)
				peer.keys("l") // レジスターは操作中の client の State が持つので、A を操作中にする
				g.settleOther()
				g.setMacro(tt.macro)
				var fired bool
				var pane, tab *bufferState
				g.e.do(func() {
					f := g.e.viewOf(ac).panes[0]
					tab, pane = g.cur(), f.bs
					if tt.inTab {
						g.interruptAll(&fired, tab.state, tt.late, keyInput{c: bc}, keyInput{c: ac})
						return
					}
					g.interruptAll(&fired, pane.state, tt.late, keyInput{c: bc}, keyInput{c: ac, comp: f.remote})
				})
				if tt.inTab {
					peer.keys(tt.keys)
				} else {
					comp.keys(tt.keys)
				}
				g.settleOther()
				if tt.timeout {
					g.step("~")
				}
				g.eventually("両方の中断", func() bool { return fired && !waiting() && g.e.keys.empty() })
				g.noInterruptLeft()
				g.expectOperating(ac)

				check := func(what, wantTab, wantPane string) {
					t.Helper()
					g.settle()
					g.e.do(func() {
						if v := g.e.viewOf(ac); v.cur != tab || v.float != nil {
							t.Errorf("%s: カーソルのあるバッファ = %q、ペインがポップアップのまま = %v（元のタブに戻るはず）", what, v.cur.path, v.float != nil)
						}
						got := []string{tab.buf.Text(), pane.buf.Text(), g.bufferTextInLoop("c.txt"), g.bufferTextInLoop("b.txt")}
						if want := []string{wantTab, wantPane, "c", other}; !slices.Equal(got, want) {
							t.Errorf("%s: タブ、ペイン、A の別のタブ、B のタブ = %q, want %q", what, got, want)
						}
					})
				}
				check("中断の後", opensText, "old")
				peer.keys("iZ<Esc>")
				check("タブで打ったキー", "oZne\ntwo\nthree", "old")
				comp.keys("0iY<Esc>")
				check("ペインで打ったキー", "oZne\ntwo\nthree", "Yold")
			})
		}
	}
}

// ペインの部品の client が繋ぐまで止めていたキー（passToPane）を、ペインで処理している間に、2 つの client の <C-c> が届いたときも、
// A を元のタブへ戻す（#1194）。
//
// req: FR-58, FR-531
func TestInterruptPassToPaneWithOtherWait(t *testing.T) {
	m := startFilerSplit(t, map[string]map[string]string{"normal": {"<F2>": ":filer.pane<CR>99999@a"}})
	bc := m.h.peerOf(m.h.term)
	defer m.h.holdCompletion()()
	m.peer.keys("l") // レジスターは操作中の client の State が持つので、A を操作中にする
	m.h.settleOther()
	m.h.setMacro("0$")
	m.peer.keys("<F2>")
	m.waiting()
	view := m.view()
	var fired bool
	m.h.e.do(func() {
		m.h.interruptAll(&fired, m.h.e.viewOf(m.c).panes[0].bs.state, false, keyInput{c: bc}, keyInput{c: m.c})
	})
	m.done <- nil
	comp := m.h.attachComponent(view, true)
	m.h.eventually("両方の中断", func() bool { return fired && bc.completionJob == nil && m.c.windowWait == nil })
	m.h.noInterruptLeft()
	m.h.expectOperating(m.c)
	m.peer.keys("x")
	m.h.settle()
	if got := m.h.bufferText("a.txt"); got != "oe\ntwo\nthree" {
		t.Errorf("タブで打った x の後の a.txt = %q", got)
	}
	comp.keys("j")
	m.h.eventually("木のカーソル b.txt", func() bool { return m.tree() == "b.txt" })
}

// settleOther は、ほかの client が再生の途中で待っている間に、送ったキーを処理し終えるまで待つ（settle は、どの client の待ちも終わるまで待つ）。
func (h *harness) settleOther() {
	h.t.Helper()
	h.eventually("キーの処理", func() bool { return h.e.forwarded.Load() == h.sent && h.e.keys.empty() })
}
