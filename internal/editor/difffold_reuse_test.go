package editor

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
)

// 拡張機能の diff/start で割ったペインでの、見比べの間の折りたたみ（FR-507）を、ペインの使い回し（FR-509）と、dp を断る条件（FR-510）と
// 合わせて確かめる。比べる元の側（左）は diffFoldA、ファイルの側（右）は diffFoldB である。

// foldVersion は、拡張機能が buffer/create で作ったのと同じ、編集を禁止した、中身が diffFoldA のバッファを作り、番号を返す。
func (h *harness) foldVersion() (id ext.BufferID) {
	h.e.do(func() {
		bs := h.e.newBuffer(buffer.New(diffFoldA), "", "")
		bs.title, bs.creator = "HEAD:x", "fake"
		bs.buf.SetReadOnly(true)
		id = bs.id
	})
	return id
}

// startFoldVersion は、a.txt を開いた client 1 と、diff/start が左に割ったペインの client 2 を用意し、両側の括弧の範囲を送る。
// client 2 には、利用者が開いた名前の無いタブ（メモ）も持たせ、カーソルは比べる元のタブに置く。
func startFoldVersion(t *testing.T) (h *harness, left *peer, calls chan diffCall, version ext.BufferID) {
	t.Helper()
	h, calls, _, dir := startDerived(t, map[string]string{"a.txt": diffFoldB, "b.txt": diffFoldB})
	version = h.foldVersion()
	if !h.startDiffOf(version, "a.txt").Split {
		t.Fatal("初めの diff/start がペインを割らない")
	}
	left = h.attach(ClientInfo{ID: 2, Pane: "%2", WorkDir: dir, Env: waitSplit(t, calls).env()})
	left.keys(":tab.new<CR>:bp<CR>")
	h.settle()
	h.sendBraces()
	return h, left, calls, version
}

// 使い回したペインで次の見比べを始めると、前の見比べでの開閉を引き継がず、両側がすべて開いて始まる。片側の za は、もう片側も開閉する。
// 前の見比べで使ったファイルに戻ったときと、前の見比べの 2 つのバッファで始め直したときも同じである。
//
// req: FR-507, FR-509
func TestDiffFoldReusedPane(t *testing.T) {
	h, left, calls, version := startFoldVersion(t)
	// check は、すべて開いて始まり、右で閉じて左で開けることを確かめる。最後に両側をすべて閉じて、次の見比べへ移る。
	check := func(what string) {
		t.Helper()
		h.noSplit(calls, 2)
		h.sendBraces()
		if got, want := h.tabsOf(left), "*HEAD:x"; !strings.Contains(got, want) {
			t.Errorf("%s: 左のタブ = %q, want カーソルが比べる元", what, got)
		}
		h.e.do(func() { h.checkDiffMask(what+"の初め", openA, openB) })
		h.keys("4Gza")
		h.settle()
		h.e.do(func() { h.checkDiffMask(what+"の右の za", loadA, loadB) })
		left.keys("3Gza")
		h.settle()
		h.e.do(func() { h.checkDiffMask(what+"の左の za", openA, openB) })
		left.keys("zM")
		h.settle()
		h.e.do(func() { h.checkDiffMask(what+"の左の zM", allA, allB) })
	}
	check("割ったペイン")

	next := func(file string) {
		t.Helper()
		h.e.do(func() { h.e.closeBufferState(h.e.findBuffer(version)) })
		h.keys(":e " + file + "<CR>")
		h.settle()
		version = h.foldVersion()
		if h.startDiffOf(version, filepath.Base(file)).Split {
			t.Fatalf("%s: ペインを割った", file)
		}
	}
	next("b.txt")
	check("使い回したペイン")

	// a.txt は、初めの見比べで使ったバッファである。見比べていない間に閉じておいても、見比べはすべて開いて始まる。
	h.keys(":e a.txt<CR>zM")
	h.settle()
	next("a.txt")
	check("前に使ったファイル")

	// 前の見比べの 2 つのバッファで始め直す。
	h.keys(":diffoff<CR>")
	h.settle()
	h.e.do(func() {
		if got := maskOf(h.e.viewOf(h.clients()[0]).cur.bufferState); got != allB {
			t.Errorf("見比べを終えた後の a.txt = %s, want 始める前の %s", got, allB)
		}
	})
	if h.startDiffOf(version, "a.txt").Split {
		t.Fatal("始め直し: ペインを割った")
	}
	check("始め直し")
}

// 割ったペインに利用者のほかのタブがある間は、閉じた行の上の dp も断る。残る行に差分があっても、差分が全部隠れていても同じで、
// どのバッファも、閉じた範囲も変わらず、断る理由が出る。ほかのタブを閉じると、残る行の差分は送り、隠れた差分は変えない。
//
// req: FR-507, FR-510
func TestDiffFoldPutRefused(t *testing.T) {
	const refused = "ほかのタブがあるので差分を送りません"
	for _, tc := range []struct {
		name, keys   string
		maskA, maskB string
		// sent は、ほかのタブを閉じた後の dp が、差分を送るかである。
		sent bool
	}{
		{"残る行に差分がある", "8Gzc", ".......#--........", openB, true},
		{"差分が全部隠れている", "4Gzc", loadA, loadB, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, left, _, _ := startFoldVersion(t)
			texts := func() (out []string) {
				h.e.do(func() {
					for _, bs := range h.e.bufs {
						out = append(out, bs.buf.Text())
					}
				})
				return out
			}
			before := strings.Join(texts(), "\x00")
			left.keys(tc.keys + "dp")
			h.settle()
			if got := h.clientMessage(2); !strings.Contains(got, refused) {
				t.Errorf("左のメッセージ = %q, want %q", got, refused)
			}
			if got := strings.Join(texts(), "\x00"); got != before {
				t.Errorf("断ったのに、バッファが変わった: %q", got)
			}
			h.e.do(func() { h.checkDiffMask("断った後", tc.maskA, tc.maskB) })

			// メモのタブを閉じて、同じ行で打つ。
			left.keys(":bn<CR>:q<CR>")
			h.settle()
			before = strings.Join(texts(), "\x00")
			left.keys("dp")
			h.settle()
			if got := h.clientMessage(2); strings.Contains(got, refused) {
				t.Errorf("ほかのタブが無いのに断った: %q", got)
			}
			if got := strings.Join(texts(), "\x00"); (got != before) != tc.sent {
				t.Errorf("送ったか = %v, want %v", got != before, tc.sent)
			}
			if got := strings.Contains(h.bufferText("a.txt"), "func gone() {\n  g\n}"); got != tc.sent {
				t.Errorf("a.txt に gone があるか = %v, want %v", got, tc.sent)
			}
		})
	}
}
