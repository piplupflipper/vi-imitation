package editor

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
)

// この節は、再生の待ちの間に、待ちを始めたバッファが閉じずに、カーソルのある画面だけが替わったときの、残りのキーの扱いを確かめる（FR-19。#1150）。
// 拡張機能は、replayclose_test.go の fakeSteps である。

// openElsewhere は、ほかの拡張機能か MCP の editor/open の代わりに、読み込んでいる client で path へ移る。
func (h *harness) openElsewhere(t *testing.T, path string) {
	t.Helper()
	h.e.do(func() {
		if _, _, err := h.e.editorOpen(ext.EditorOpenParams{Path: path, Focus: true}); err != nil {
			t.Error(err)
		}
	})
}

// 待つ間に、問い合わせた拡張機能が別のファイルへ移ったら、残りのキー（x）を移った先で働かせ、ほかの拡張機能か MCP が画面を替えたら、
// 再生を止めて知らせる。どちらでも、画面に出ていない a.txt を書き換えない。
// マクロ、キーマップの右辺の中のマクロ、キーマップの右辺の中の . の繰り返しのどれでも同じである。
//
// req: FR-19
func TestReplayAfterTabSwitched(t *testing.T) {
	for _, tt := range []struct {
		name, steps string
		// other は、待つ間に起きる、ほかの拡張機能などの操作である。tab は b.txt へ移り、window は別の窓を開く。
		other string
		a, b  string
		// moved は、カーソルのある画面が替わったので止めたことを表す。
		moved bool
	}{
		{name: "同じ拡張機能が別のファイルを開く", steps: "open=b.txt", a: "abc", b: "23"},
		{name: "同じ拡張機能が今のファイルを開く", steps: "open=a.txt", a: "bc", b: "<none>"},
		{name: "同じ拡張機能が別のファイルを開き、編集を返す", steps: "open=b.txt edit", a: "abc", b: "123", moved: true},
		{name: "同じ拡張機能が別のファイルを開き、失敗を返す", steps: "open=b.txt fail", a: "abc", b: "123"},
		{name: "ほかの拡張機能が別のファイルへ移る", steps: "hold", other: "tab", a: "abc", b: "123", moved: true},
		{name: "同じ拡張機能が開いた後に、ほかの拡張機能が別のファイルへ移る", steps: "open=c.txt hold", other: "tab", a: "abc", b: "123", moved: true},
		{name: "ほかの拡張機能が窓を開く", steps: "hold", other: "window", a: "abc", b: "<none>", moved: true},
	} {
		for _, by := range []string{"マクロ", "キーマップの中のマクロ", "キーマップの中の ."} {
			t.Run(tt.name+"、"+by, func(t *testing.T) {
				dir := writeFiles(t, map[string]string{"a.txt": "abc\n", "b.txt": "123\n", "c.txt": "c\n"})
				p := func(name string) string { return filepath.Join(dir, name) }
				cfg := Config{WorkDir: dir, Extensions: []exthost.Spec{fakeStepsSpec(t)}, ReplayTimeout: 30 * time.Second}
				cfg.Keymap = map[string]map[string]string{"normal": {"Q": "@ax", "S": ".x"}}
				h := start(t, cfg, "a.txt")
				h.keys("<Space>r") // . の対象にする（覚えた操作が無いので、何もしない）
				h.settle()
				steps := tt.steps
				for _, name := range []string{"a.txt", "b.txt", "c.txt"} {
					steps = strings.ReplaceAll(steps, "="+name, "="+p(name))
				}
				h.keys(":steps.arm " + steps + "<CR>")
				h.settle()
				switch by {
				case "マクロ":
					h.setMacro(" rx")
					h.keys("@a")
				case "キーマップの中のマクロ":
					h.setMacro(" r")
					h.keys("Q")
				default:
					h.keys("S")
				}
				if tt.other != "" {
					h.eventually("待ち", func() bool {
						return h.e.replayPending() && (!strings.Contains(tt.steps, "open=") || h.cur().path == p("c.txt"))
					})
					if tt.other == "tab" {
						h.openElsewhere(t, p("b.txt"))
					} else {
						h.e.do(func() { h.e.openTextFloat("ほかの窓", "text", true) })
					}
					releaseSteps(t)
				}
				h.waitReplayStopped(t)
				h.settle()
				if a, b := h.bufferText("a.txt"), h.bufferText("b.txt"); a != tt.a || b != tt.b {
					t.Errorf("a.txt = %q, b.txt = %q, want %q, %q（message %q）", a, b, tt.a, tt.b, h.message())
				}
				h.e.do(func() {
					if got := h.shownPrefix("拡張機能 steps の steps.run " + replayMoved); got != tt.moved {
						t.Errorf("止めた知らせ = %v, want %v（message %q）", got, tt.moved, h.messageInLoop().Text)
					}
				})
			})
		}
	}
}

// 待つ間に、ほかの拡張機能か MCP が b.txt へ移り、その後に、問い合わせた拡張機能が自分の窓を開いたら、再生を止めて知らせる。
// 残りのキーが窓を閉じると、続く x が、見えない a.txt か、意図しない b.txt を書き換えるためである。
//
// req: FR-19
func TestReplayAfterTabSwitchedUnderWindow(t *testing.T) {
	for _, tt := range []struct{ name, macro, ref string }{
		{"コマンドが一覧を開く", ":steps.do hold popup=list\r\x1bx", "steps.do"},
		{"コマンドがファインダーを開く", ":steps.do hold popup=finder\r\x1b\x1bx", "steps.do"},
		{"項目を選ぶと別の窓を開く", ":steps.arm close hold popup=input\r:steps.do popup=list\r\r\x1bx", ext.MethodViewSelectSync},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := writeFiles(t, map[string]string{"a.txt": "abc\n", "b.txt": "123\n"})
			h := start(t, Config{WorkDir: dir, Extensions: []exthost.Spec{fakeStepsSpec(t)}, ReplayTimeout: 30 * time.Second}, "a.txt")
			h.keys(":steps.arm<CR>") // 拡張機能を起動しておく
			h.settle()
			h.setMacro(tt.macro)
			h.keys("@a")
			h.eventually("窓の無い待ち", func() bool {
				w := h.e.view.replay
				return w != nil && w.ref.ID == tt.ref && h.floatInLoop() == nil && (tt.ref == "steps.do" || h.e.floatSeq > 0)
			})
			h.openElsewhere(t, filepath.Join(dir, "b.txt"))
			releaseSteps(t)
			h.waitReplayStopped(t)
			h.settle()
			if a, b := h.bufferText("a.txt"), h.bufferText("b.txt"); a != "abc" || b != "123" {
				t.Errorf("a.txt = %q, b.txt = %q（どちらも変わらないはず）", a, b)
			}
			h.eventually("止めた知らせ", func() bool { return h.shownPrefix("拡張機能 steps の " + tt.ref + " " + replayMoved) })
			h.e.do(func() {
				if h.floatInLoop() == nil {
					t.Error("止めた後に、開いた窓が残っていない")
				}
			})
		})
	}
}

// 名前の無い空のバッファからの待ちで、問い合わせた拡張機能がそのバッファを使い回して別のファイルを開いても、残りのキーを開いたファイルで
// 働かせる。待ちを始めたときのタブと、バッファが同じでファイルが違う場面である。
//
// req: FR-19
func TestReplayAfterTabReused(t *testing.T) {
	dir := writeFiles(t, map[string]string{"b.txt": "123\n"})
	h := start(t, Config{WorkDir: dir, Extensions: []exthost.Spec{fakeStepsSpec(t)}, ReplayTimeout: 30 * time.Second})
	h.setMacro(":steps.do open=" + filepath.Join(dir, "b.txt") + "\rx")
	h.keys("@a")
	h.waitReplayStopped(t)
	h.settle()
	if got := h.bufferText("b.txt"); got != "23" {
		t.Errorf("b.txt = %q, want %q（message %q）", got, "23", h.message())
	}
}

// 分割したペインで項目を選び、拡張機能が開いたファイルへフォーカスが戻った後に、ほかの拡張機能か MCP が別のファイルへ移ったら、
// 残りのキーを元のタブで働かせずに、再生を止めて知らせる。移らなければ、開いたファイルで続ける。
//
// req: FR-19, FR-105, FR-115
func TestReplayAfterTabSwitchedFromPane(t *testing.T) {
	for _, other := range []bool{false, true} {
		dir := writeFiles(t, map[string]string{"a.txt": "abc\n", "b.txt": "123\n", "c.txt": "xyz\n"})
		p := func(name string) string { return filepath.Join(dir, name) }
		var calls muxCalls
		cfg := Config{WorkDir: dir, Extensions: []exthost.Spec{fakeStepsSpec(t)}, ReplayTimeout: 30 * time.Second}
		calls.config(&cfg)
		cfg.FocusPane = func(string, string) error { return nil }
		cfg.PaneFocused = func(string) (bool, error) { return true, nil }
		h := start(t, cfg)
		h.e.do(func() { h.e.paneFocus = time.Hour })
		peer := h.attach(ClientInfo{ID: 2, Pane: "%9", Files: []string{p("a.txt")}})
		peer.keys(":steps.arm open=" + p("c.txt") + " hold<CR>:steps.do pane=list<CR>")
		h.eventually("OpenPane", func() bool { _, ok := calls.last(true); return ok })
		call, _ := calls.last(true)
		comp := h.attachComponent(call.view, true)
		comp.waitScreen("first")
		h.setMacro("\rx")
		comp.keys("@a")
		h.eventually("開いた後の待ち", func() bool {
			return h.e.replayPending() && h.e.viewOf(h.clientOf(peer.term)).cur.path == p("c.txt")
		})
		wantC := "yz"
		if other {
			wantC = "xyz"
			h.e.do(func() {
				h.e.withView(h.clientOf(peer.term), func(e session) {
					if _, _, err := e.editorOpen(ext.EditorOpenParams{Path: p("b.txt"), Focus: true}); err != nil {
						t.Error(err)
					}
				})
			})
		}
		releaseSteps(t)
		h.waitReplayStopped(t)
		h.settle()
		if b := h.bufferText("b.txt"); other && b != "123" {
			t.Errorf("b.txt = %q（変わらないはず）", b)
		}
		if c := h.bufferText("c.txt"); c != wantC {
			t.Errorf("ほかが移る = %v: c.txt = %q, want %q", other, c, wantC)
		}
		h.e.do(func() {
			if got := h.shownPrefix("拡張機能 steps の " + ext.MethodViewSelectSync + " " + replayMoved); got != other {
				t.Errorf("止めた知らせ = %v, want %v", got, other)
			}
		})
	}
}

// 項目を選んだ後の待ちの間に、ほかの拡張機能か MCP が別のファイルへ移ったら、残りのキーを働かせずに、再生を止めて知らせる。
//
// req: FR-19, FR-105
func TestReplayAfterTabSwitchedOnSelect(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "abc\n", "b.txt": "123\n"})
	h := start(t, Config{WorkDir: dir, Extensions: []exthost.Spec{fakeStepsSpec(t)}, ReplayTimeout: 30 * time.Second}, "a.txt")
	h.setMacro(":steps.arm close hold\r:steps.do popup=list\r\rx")
	h.keys("@a")
	h.eventually("閉じた後の待ち", func() bool { return h.e.floatSeq > 0 && h.floatInLoop() == nil && h.e.replayPending() })
	h.openElsewhere(t, filepath.Join(dir, "b.txt"))
	releaseSteps(t)
	h.waitReplayStopped(t)
	h.settle()
	if a, b := h.bufferText("a.txt"), h.bufferText("b.txt"); a != "abc" || b != "123" {
		t.Errorf("a.txt = %q, b.txt = %q（どちらも変わらないはず）", a, b)
	}
	h.eventually("止めた知らせ", func() bool {
		return h.shownPrefix("拡張機能 steps の " + ext.MethodViewSelectSync + " " + replayMoved)
	})
}
