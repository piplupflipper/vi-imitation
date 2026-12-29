package editor

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
)

// <C-c> の後始末（settleInterrupt）のテストである。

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
	} {
		t.Run(tt.keys, func(t *testing.T) {
			var got [2]string
			for i := range got {
				h := start(t, Config{WorkDir: writeFiles(t, map[string]string{"a.txt": "one two\ntwo\nthree\n"}), Keymap: normalKeys("gx", "dd")}, "a.txt")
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
	h := start(t, Config{WorkDir: writeFiles(t, map[string]string{"a.txt": "a\nb\n"})}, "a.txt")
	h.setMacro("jk")
	h.batch("999999999@add<C-c>x")
	if got := h.text(); got != "\nb" {
		t.Errorf("text = %q（dd を捨て、x を処理するはず）", got)
	}
	h.noInterruptLeft()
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
			h.e.keys.pushInterrupt(keyInput{c: c, key: interruptKey, at: h.e.cfg.Now()}, &h.e.interrupt, &c.intr)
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

// settleOther は、ほかの client が再生の途中で待っている間に、送ったキーを処理し終えるまで待つ（settle は、どの client の待ちも終わるまで待つ）。
func (h *harness) settleOther() {
	h.t.Helper()
	h.eventually("キーの処理", func() bool { return h.e.forwarded.Load() == h.sent && h.e.keys.empty() })
}
