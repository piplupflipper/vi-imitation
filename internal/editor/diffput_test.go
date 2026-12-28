package editor

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
)

// diff/start で分割したペインに、見比べていないタブ（メモなど）がある間の、差分を送る操作（FR-510。diffstart.go の diffPutBlocked）のテスト。
//
// どのテストも、a.txt（one、two）を開いた client 1（右のペイン）と、版 HEAD:x（one、TWO）の client（左のペイン）で始める。

const putRefused = "ほかのタブがあるので差分を送りません（do で取り込めます: a.txt のペイン）"

// startPut は、2 つの client を用意し、gs に dp を割り当てる。
func startPut(t *testing.T) (*harness, *peer) {
	t.Helper()
	dir := writeFiles(t, map[string]string{"a.txt": "one\ntwo\n", "memo.txt": "memo\n"})
	calls := make(chan diffCall, 4)
	h := start(t, Config{
		WorkDir: dir, Extensions: fakeSpecs(t), SplitPane: recordSplit(calls),
		Keymap: map[string]map[string]string{"normal": {"gs": "dp"}},
	}, "a.txt")
	h.e.do(func() { h.clients()[0].info = ClientInfo{ID: 1, Pane: "%1", WorkDir: dir} })
	left, _ := h.splitVersion(calls, dir, 2, "%2")
	return h, left
}

// refusals は、差分を送らなかった理由を出した回数を返す。
func (h *harness) refusals() (n int) {
	h.e.do(func() {
		for _, m := range h.e.msgHistory {
			if m.Text == putRefused {
				n++
			}
		}
	})
	return n
}

// 左のペインに見比べていないタブがあると、版のタブからの diff-put を断る。タブの中身（空、未保存、保存済み）と、
// 操作の呼び方（dp、文の中の dp、別のキー、マクロの再生）によらない。右のファイルの本文、未保存の印、アンドゥの履歴、カーソルは変わらない。
//
// req: FR-510
func TestDiffPutRefusedWithOtherTab(t *testing.T) {
	for _, memo := range []struct{ name, open string }{
		{"empty", ":tab.new<CR>"},
		{"unsaved", ":tab.new<CR>imemo<Esc>"},
		{"saved", ":e memo.txt<CR>"},
	} {
		for _, keys := range []string{"dp", "oendpoint<Esc>", "gs", "qadpq@a"} {
			t.Run(memo.name+" "+keys, func(t *testing.T) {
				h, left := startPut(t)
				left.keys(memo.open + ":bp<CR>gg]c")
				h.settle()
				if got := h.tabsOf(left); !strings.HasPrefix(got, "*HEAD:x ") {
					t.Fatalf("左のタブ = %q, want カーソルが版", got)
				}
				var before buffer.Position
				h.e.do(func() { before = h.clients()[0].tabs[0].state.Cursor() })

				left.keys(keys)
				h.settle()
				if h.refusals() == 0 {
					t.Errorf("断った理由が出ない: %q", h.clientMessage(2))
				}
				h.e.do(func() {
					bs := h.clients()[0].tabs[0]
					if got := bs.buf.Text(); got != "one\ntwo" || bs.buf.Modified() || bs.buf.CanUndo() {
						t.Errorf("a.txt = %q、未保存 = %v、アンドゥ = %v; want 変わらない", got, bs.buf.Modified(), bs.buf.CanUndo())
					}
					if got := bs.state.Cursor(); got != before {
						t.Errorf("a.txt のカーソル = %v, want %v", got, before)
					}
				})
			})
		}
	}
}

// 断ると、マクロの再生は失敗として止まり、続きのキーを実行しない。
//
// req: FR-510
func TestDiffPutRefusedStopsMacro(t *testing.T) {
	h, left := startPut(t)
	left.keys(":tab.new<CR>:bp<CR>ggqajdpkq")
	h.settle()
	n := h.refusals()
	left.keys("gg@a")
	h.settle()
	if got := h.refusals(); got != n+1 {
		t.Errorf("再生で断った回数 = %d, want 1", got-n)
	}
	h.e.do(func() {
		if got := h.e.viewOf(h.clientOf(left.term)).cur.state.Cursor().Line; got != 1 {
			t.Errorf("再生の後の左のカーソルの行 = %d, want 1（dp の後の k を実行しない）", got)
		}
	})
}

// 見比べていないタブが無ければ送る。ほかのタブを開いている間だけ断り、閉じれば送れる。
// 断る間も、左の ]c と、右のファイルのペインの do は使える。
//
// req: FR-510
func TestDiffPutAllowedWithoutOtherTab(t *testing.T) {
	h, left := startPut(t)
	text := func(want string) {
		t.Helper()
		h.settle()
		if got := h.bufferText("a.txt"); got != want {
			t.Errorf("a.txt = %q, want %q", got, want)
		}
	}
	left.keys("gg]cdp")
	text("one\nTWO")
	h.keys("u")
	text("one\ntwo")

	left.keys(":tab.new<CR>:bp<CR>gg]c")
	h.settle()
	if got := h.clientLine(1); got != 1 {
		t.Errorf("]c の後の左のカーソルの行 = %d, want 1", got)
	}
	left.keys(".")
	text("one\ntwo")
	left.keys("dp")
	text("one\ntwo")
	h.keys("<Esc>ggjdo")
	text("one\nTWO")
	h.keys("u")
	text("one\ntwo")

	left.keys(":bn<CR>:q<CR>")
	h.settle()
	if got, want := h.tabsOf(left), "*HEAD:x"; got != want {
		t.Fatalf("左のタブ = %q, want %q", got, want)
	}
	left.keys("gg]cdp")
	text("one\nTWO")
}

// 見比べを終えた前の版（拡張機能が buffer/create で作ったバッファ）だけが残っていても、送る。
// 続けて利用者がタブを開くと断る（前の版があっても、空のタブ、ファイルのタブのどちらでも）。
//
// req: FR-510
func TestDiffPutIgnoresExtensionTabs(t *testing.T) {
	for _, memo := range []string{"", ":tab.new<CR>", ":e memo.txt<CR>"} {
		t.Run("memo="+memo, func(t *testing.T) {
			h, left := startPut(t)
			h.keys(":diffoff<CR>:fake.headdiff wait base<CR>")
			h.waitMessage("split=false err=<nil>")
			if got, want := h.tabsOf(left), "HEAD:x *HEAD:x"; got != want {
				t.Fatalf("左のタブ = %q, want %q", got, want)
			}
			want, refused := "one\nTWO", 0
			if memo != "" {
				left.keys(memo + ":bp<CR>")
				want, refused = "one\ntwo", 1
			}
			left.keys("gg]cdp")
			h.settle()
			if got := h.bufferText("a.txt"); got != want {
				t.Errorf("a.txt = %q, want %q", got, want)
			}
			if got := h.refusals(); got != refused {
				t.Errorf("断った回数 = %d, want %d", got, refused)
			}
		})
	}
}

// 見比べているファイルのタブを別の client へ送り、元の client が終わった後も、未保存のメモを持って残った左のペインからは送らない。
//
// req: FR-510
func TestDiffPutRefusedAfterOriginEnds(t *testing.T) {
	h, left := startPut(t)
	h.attach(ClientInfo{ID: 3, Pane: "%3"})
	left.keys(":tab.new<CR>imemo<Esc>:bp<CR>")
	h.settle()
	h.keys("<Esc>:tab.sendall 3<CR>")
	h.eventually("元の client の終わり", func() bool { return h.e.findClient(1) == nil })
	if n := h.diffSessions(); n != 1 {
		t.Fatalf("見比べの組 = %d, want 1（見比べは続く）", n)
	}
	h.e.do(func() {
		if c := h.clientOf(left.term); c == nil || c.origin != nil {
			t.Fatal("左の client が、元の client の印を外して残っていない")
		}
	})
	left.keys("<Esc>gg]coendpoint<Esc>")
	h.settle()
	if got := h.bufferText("a.txt"); got != "one\ntwo" {
		t.Errorf("a.txt = %q, want 変わらない", got)
	}
	if h.refusals() == 0 {
		t.Error("断った理由が出ない")
	}
}

// 利用者が :diffsplit で始めた見比べでは、ほかのタブがあっても、どちらの側からも送れる。右のファイルのペインにほかのタブがあるときも同じである。
//
// req: FR-510
func TestDiffPutAllowedInUserDiff(t *testing.T) {
	h, b, dir, _ := startDiffPair(t, map[string]string{"a.txt": "one\ntwo\n", "b.txt": "one\nTWO\n"})
	b.keys(":tab.new<CR>:bp<CR>ggjdp")
	h.settle()
	if got := h.bufferText("a.txt"); got != "one\nTWO" {
		t.Errorf(":diffsplit の client からの dp の後の a.txt = %q", got)
	}
	h.keys("u:e " + filepath.Join(dir, "c.txt") + "<CR>:bp<CR>ggjdp")
	h.settle()
	if got := h.bufferText("b.txt"); got != "one\ntwo" {
		t.Errorf("元の client からの dp の後の b.txt = %q", got)
	}
}
