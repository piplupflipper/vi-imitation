package editor

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// focus は、偽の端末 term からフォーカスの通知を送る。キーではないので、h.sent に数えない。
func focusEvent(term *fakeTerm, focused bool) {
	term.in <- TermEvent{Focus: true, Focused: focused}
}

// statusAttrOf は、偽の端末 term の最後の画面の、ステータス行（下から 2 行目）の右端のセルの色を返す。
func statusAttrOf(term *fakeTerm) ui.Attr {
	term.mu.Lock()
	defer term.mu.Unlock()
	g := term.last.Grid
	if g == nil || g.Height() < 2 {
		return ui.Attr{}
	}
	return g.At(g.Height()-2, g.Width()-1).Attr
}

// statusRowOf は、偽の端末 term の最後の画面の、ステータス行（下から 2 行目）を返す。
func statusRowOf(term *fakeTerm) string {
	lines := strings.Split(term.screen(), "\n")
	if len(lines) < 2 {
		return ""
	}
	return lines[len(lines)-2]
}

// waitUnfocused は、偽の端末 term の画面のステータス行が、フォーカスの無いもの（unfocused）かあるものになるまで待つ。
func (h *harness) waitUnfocused(term *fakeTerm, unfocused bool) {
	h.t.Helper()
	nc, sl := ui.DefaultTheme()[ui.StyleStatusLineNC], ui.DefaultTheme()[ui.StyleStatusLine]
	h.eventually("ステータス行の色", func() bool {
		a := statusAttrOf(term)
		if unfocused {
			return a == nc
		}
		return a == sl
	})
}

// 端末のフォーカスを失ったと知らされた client の画面は、ステータス行を statuslinenc の色にし、モードの名前を出さない。
// フォーカスを得たと知らされたら戻す。通知を 1 回も受けていない client の画面は、今までどおりに描く。
//
// req: FR-415, FR-416
func TestTermFocusStatusLine(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "one\ntwo\n"})
	h := start(t, Config{WorkDir: dir}, "a.txt")
	h.settle()
	h.waitUnfocused(h.term, false)
	before := h.term.screen()
	name := " " + filepath.Join(dir, "a.txt") + " "
	if !strings.HasPrefix(statusRowOf(h.term), " NORMAL "+name) {
		t.Fatalf("通知を受ける前のステータス行 = %q", statusRowOf(h.term))
	}

	focusEvent(h.term, false)
	h.waitUnfocused(h.term, true)
	if row := statusRowOf(h.term); strings.Contains(row, "NORMAL") || !strings.HasPrefix(row, name) {
		t.Errorf("フォーカスを失った画面のステータス行 = %q", row)
	}
	focusEvent(h.term, true)
	h.waitUnfocused(h.term, false)
	if got := h.term.screen(); got != before {
		t.Errorf("フォーカスを得た画面が、通知を受ける前と違う:\n%s\nwant\n%s", got, before)
	}

	// インサートモードで失っても、モードの名前を出さない。
	h.keys("A")
	h.settle()
	h.eventually("INSERT", func() bool { return strings.Contains(statusRowOf(h.term), "INSERT") })
	focusEvent(h.term, false)
	h.waitUnfocused(h.term, true)
	if row := statusRowOf(h.term); strings.Contains(row, "INSERT") {
		t.Errorf("インサートモードでフォーカスを失った画面のステータス行 = %q", row)
	}
}

// フォーカスの通知はキーではない。インサートモードで受けても文字にならず、マクロの記録とドットリピートに残らず、
// キーの待ち（g の後、回数、オペレーターの後）と、キーマップの曖昧な並びの待ちを取り消さない（Vim 9.1 と Neovim 0.12.5 と同じ）。
//
// req: FR-415
func TestTermFocusIsNotKey(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "one\ntwo\nthree\nfour\n"})
	cfg := Config{
		WorkDir:    dir,
		Keymap:     map[string]map[string]string{"insert": {"jk": "<Esc>"}},
		KeyTimeout: time.Hour, // 時間切れでは確定させない
	}
	h := start(t, cfg, "a.txt")
	// toggle は、フォーカスを失って得る通知を送り、画面に映るまで待つ（通知を処理した後に次のキーを送る）。
	toggle := func() {
		t.Helper()
		focusEvent(h.term, false)
		h.waitUnfocused(h.term, true)
		focusEvent(h.term, true)
		h.waitUnfocused(h.term, false)
	}
	line := func() int {
		var n int
		h.e.do(func() { n = h.e.cur.state.Cursor().Line })
		return n
	}

	// g の後の待ち。
	h.keys("Gg")
	h.settle()
	toggle()
	h.keys("g")
	h.settle()
	if got := line(); got != 0 {
		t.Errorf("g と通知と g の後の行 = %d, want 0", got)
	}
	// 回数の後の待ち。
	h.keys("G2")
	h.settle()
	toggle()
	h.keys("k")
	h.settle()
	if got := line(); got != 1 {
		t.Errorf("G2 と通知と k の後の行 = %d, want 1", got)
	}
	// オペレーターの後の待ち。
	h.keys("ggd")
	h.settle()
	toggle()
	h.keys("j")
	h.settle()
	if got := h.text(); got != "three\nfour" {
		t.Fatalf("d と通知と j の後 = %q", got)
	}
	h.keys("u")
	h.settle()

	// インサートモードでは文字にならない。キーマップの曖昧な並び（jk の j）の待ちも取り消さない。
	h.keys("A")
	h.settle()
	toggle()
	h.keys("x")
	h.keys("j")
	h.settle()
	toggle()
	h.keys("k")
	h.settle()
	h.eventually("ノーマルモード", func() bool { return h.e.cur.state.Mode() == command.ModeNormal })
	if got := h.text(); got != "onex\ntwo\nthree\nfour" {
		t.Fatalf("インサートモードで通知を受けた後 = %q", got)
	}

	// マクロの記録に残らない。記録したマクロとドットリピートは、通知の無いキーだけを繰り返す。
	h.keys("jqaA")
	h.settle()
	toggle()
	h.keys("y<Esc>")
	h.settle()
	toggle()
	h.keys("q")
	h.settle()
	var reg string
	h.e.do(func() {
		r, _ := h.e.cur.state.Registers().Get('a')
		reg = r.Text
	})
	if reg != "Ay\x1b" {
		t.Errorf("マクロの記録 = %q, want %q", reg, "Ay\x1b")
	}
	h.keys("j@aj.")
	h.settle()
	if got := h.text(); got != "onex\ntwoy\nthreey\nfoury" {
		t.Errorf("マクロとドットリピートの後 = %q", got)
	}
}

// 分割したペインの部品の client の画面は、その部品の client の端末の通知で、ステータス行をフォーカスの無いものにする。
// 元の編集の client の端末の通知は、部品の client の画面に効かず、部品の client の通知は元の client の画面に効かない。
//
// req: FR-417
func TestTermFocusComponentPane(t *testing.T) {
	var calls muxCalls
	cfg := Config{Extensions: fakeSpecs(t)}
	calls.config(&cfg)
	h := start(t, cfg)
	peer := h.attach(ClientInfo{ID: 2, Pane: "%9"})
	peer.keys(":fake.pane tree<CR>")
	h.eventually("OpenPane", func() bool { _, ok := calls.last(true); return ok })
	call, _ := calls.last(true)
	h.waitPaneOpened(call.view)
	comp := h.attachComponent(call.view, true)
	comp.waitScreen("▸ dir")
	h.waitUnfocused(comp.term.fakeTerm, false)
	if row := statusRowOf(comp.term.fakeTerm); !strings.Contains(row, "NORMAL") {
		t.Fatalf("部品の client の通知を受ける前のステータス行 = %q", row)
	}

	focusEvent(comp.term.fakeTerm, false)
	h.waitUnfocused(comp.term.fakeTerm, true)
	if row := statusRowOf(comp.term.fakeTerm); strings.Contains(row, "NORMAL") {
		t.Errorf("フォーカスを失った部品の client のステータス行 = %q", row)
	}
	h.settle()
	if row := statusRowOf(peer.term.fakeTerm); !strings.Contains(row, "NORMAL") || statusAttrOf(peer.term.fakeTerm) != ui.DefaultTheme()[ui.StyleStatusLine] {
		t.Errorf("部品の client の通知で、元の client の画面が変わった: %q", row)
	}

	focusEvent(comp.term.fakeTerm, true)
	h.waitUnfocused(comp.term.fakeTerm, false)
	focusEvent(peer.term.fakeTerm, false)
	h.waitUnfocused(peer.term.fakeTerm, true)
	h.settle()
	if row := statusRowOf(comp.term.fakeTerm); !strings.Contains(row, "NORMAL") || statusAttrOf(comp.term.fakeTerm) != ui.DefaultTheme()[ui.StyleStatusLine] {
		t.Errorf("元の client の通知で、部品の client の画面が変わった: %q", row)
	}
}
