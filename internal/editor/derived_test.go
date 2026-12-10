package editor

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
)

// startDerived は、a.txt を開いた client 1（ペイン %1）の harness を、見比べの分割（Config.SplitPane）とペインの部品（Config.OpenPane）の
// 偽物を付けて動かす。
func startDerived(t *testing.T, files map[string]string) (*harness, chan diffCall, *muxCalls, string) {
	t.Helper()
	dir := writeFiles(t, files)
	calls := make(chan diffCall, 4)
	mux := &muxCalls{}
	cfg := Config{WorkDir: dir, Extensions: fakeSpecs(t), SplitPane: recordSplit(calls)}
	mux.config(&cfg)
	h := start(t, cfg, "a.txt")
	h.e.do(func() { h.e.clients[0].info = ClientInfo{ID: 1, Pane: "%1", WorkDir: dir} })
	return h, calls, mux, dir
}

// splitVersion は、client 1 で fake.headdiff base を打ち、diff/start が分割したペインに版の client（ID id、ペイン pane）を繋ぐ。
// 繋いだ client と、その client のタブの版のバッファの番号を返す。
func (h *harness) splitVersion(calls <-chan diffCall, dir string, id ClientID, pane string) (*peer, ext.BufferID) {
	h.t.Helper()
	h.keys(":fake.headdiff base<CR>")
	h.waitMessage("headdiff buf=")
	call := waitSplit(h.t, calls)
	b := h.attach(ClientInfo{ID: id, Pane: pane, WorkDir: dir, Env: call.env()})
	var version ext.BufferID
	h.eventually("版の client の見比べ", func() bool {
		c := h.clientOf(b.term)
		if c == nil || len(c.tabs) != 1 || c.tabs[0].title != "HEAD:x" {
			return false
		}
		version = c.tabs[0].id
		s, _ := h.e.diffOf(c.tabs[0])
		return s != nil
	})
	return b, version
}

// runEnded は、Run が wait までに戻ったかと、その戻り値を返す。戻っていれば、後始末（harness の Cleanup）が読めるよう戻り値を置き直す。
func (h *harness) runEnded(wait time.Duration) (bool, error) {
	select {
	case err := <-h.done:
		h.done <- err
		return true, err
	case <-time.After(wait):
		return false, nil
	}
}

// 編集の client A の diff/start で分割した版の client B と、A から pane/open で開いたペインの部品 C がある状態で、
// A の最後のタブを :q で閉じると、B と C が終わり、server が終わる（FR-400）。
// B が先に終わっても（拡張機能が版を buffer/dispose で閉じた）、A と C は残る。
//
// req: FR-400
func TestDerivedPanesCloseWithOrigin(t *testing.T) {
	h, calls, mux, dir := startDerived(t, map[string]string{"a.txt": "one\ntwo\n"})

	b, version := h.splitVersion(calls, dir, 2, "%2")
	h.keys(":fake.pane tree<CR>")
	h.eventually("OpenPane", func() bool { _, ok := mux.last(true); return ok })
	call, _ := mux.last(true)
	h.waitPaneOpened(call.view)
	c := h.attachComponent(call.view, true)
	c.waitScreen("▸ dir")

	// B が終わっても、A と C は残る。
	h.keys(fmt.Sprintf(":fake.headdiff dispose %d<CR>", version))
	h.waitMessage("headdiff dispose err=<nil>")
	h.eventually("B の終わり", func() bool { return len(b.term.exits()) == 1 })
	h.settle()
	h.e.do(func() {
		if n := len(h.e.clients); n != 1 {
			t.Errorf("B が終わった後の client = %d, want 1（A は残る）", n)
		}
		if n := len(h.e.viewOf(h.e.clients[0]).panes); n != 1 {
			t.Errorf("B が終わった後の A のペインの部品 = %d, want 1", n)
		}
	})
	if got := c.term.exits(); len(got) != 0 {
		t.Errorf("B が終わったときに C が終わった: %q", got)
	}

	// もう一度版を開き、A の :q で B と C が終わり、server が終わる。
	b, _ = h.splitVersion(calls, dir, 3, "%3")
	h.keys(":q<CR>")
	h.eventually("B の終わり", func() bool { return len(b.term.exits()) > 0 || len(h.e.clients) == 0 })
	h.eventually("C の終わり", func() bool { return len(c.term.exits()) == 1 })
	ended, err := h.runEnded(5 * time.Second)
	if !ended || err != nil {
		t.Fatalf("A の :q の後の Run = %v（戻った=%v）, want nil で戻る", err, ended)
	}
	h.e.do(func() {
		if n := len(h.e.clients); n != 0 {
			t.Errorf("Run が戻った後の client = %d", n)
		}
	})
}

// pane/open の Anchor で版の client B のペインを割って開いたペインの部品 C は、B ではなく元の client A のものである。
// B が終わっても C は残り、A が終わると C は閉じる（mrreview-vi は版のペインを Anchor にして木を開き、版のペインをファイルを移るたびに閉じる）。
//
// req: FR-400
func TestDerivedPaneAnchorStaysWithOrigin(t *testing.T) {
	h, calls, mux, dir := startDerived(t, map[string]string{"a.txt": "one\ntwo\n"})

	b, version := h.splitVersion(calls, dir, 2, "%2")
	h.keys(fmt.Sprintf(":fake.pane at %d left tree<CR>", version))
	h.eventually("OpenPane", func() bool { _, ok := mux.last(true); return ok })
	call, _ := mux.last(true)
	if call.from != "%2" {
		t.Fatalf("OpenPane の割るペイン = %q, want %%2（B のペイン）", call.from)
	}
	h.waitPaneOpened(call.view)
	c := h.attachComponent(call.view, true)
	c.waitScreen("▸ dir")

	h.keys(fmt.Sprintf(":fake.headdiff dispose %d<CR>", version))
	h.waitMessage("headdiff dispose err=<nil>")
	h.eventually("B の終わり", func() bool { return len(b.term.exits()) == 1 })
	h.settle()
	if got := c.term.exits(); len(got) != 0 {
		t.Fatalf("B が終わったときに、B のペインを割った C が終わった: %q", got)
	}

	// 版を開き直して（ファイルを移った）、A が終わると C も閉じる。
	b, _ = h.splitVersion(calls, dir, 3, "%3")
	h.keys(":q<CR>")
	h.eventually("C の終わり", func() bool { return len(c.term.exits()) == 1 })
	h.eventually("B の終わり", func() bool { return len(b.term.exits()) > 0 || len(h.e.clients) == 0 })
	if ended, _ := h.runEnded(5 * time.Second); !ended {
		t.Error("A の :q の後に Run が戻らない")
	}
}

// 版の client B に未保存の変更のあるタブがあれば、元の client A が終わっても B は終わらずに残り、B のメッセージの行に知らせる。
// 変更が無ければ、利用者が B で開いたほかのタブも閉じて B を終わらせる。
//
// req: FR-400
func TestDerivedPaneKeepsUnsaved(t *testing.T) {
	h, calls, _, dir := startDerived(t, map[string]string{"a.txt": "one\ntwo\n", "b.txt": "beta\n", "c.txt": "gamma\n"})

	// 変更の無いほかのタブは閉じる。A は 2 つ目の client（ID 4）として残し、server を終わらせずに確かめる。
	keep := h.attach(ClientInfo{ID: 4, Pane: "%4", WorkDir: dir})
	b, _ := h.splitVersion(calls, dir, 2, "%2")
	b.keys(fmt.Sprintf(":e %s<CR>", filepath.Join(dir, "c.txt")))
	h.settle()
	h.keys(":q<CR>")
	h.eventually("B の終わり", func() bool { return len(b.term.exits()) == 1 })
	h.e.do(func() {
		if slices.ContainsFunc(h.e.bufs, func(bs *bufferState) bool { return filepath.Base(bs.path) == "c.txt" || bs.title == "HEAD:x" }) {
			t.Error("B で開いたタブのバッファが残った")
		}
		if n := len(h.e.clients); n != 1 || h.clientOf(keep.term) == nil {
			t.Errorf("client = %d, want 関係の無い client 4 だけ", n)
		}
	})

	// 未保存の変更があれば残す。元の client を client 4 にするため、client 4 で版を開く。
	keep.keys(fmt.Sprintf(":e %s<CR>", filepath.Join(dir, "a.txt")))
	h.settle()
	keep.keys(":fake.headdiff base<CR>")
	call := waitSplit(t, calls)
	b = h.attach(ClientInfo{ID: 3, Pane: "%3", WorkDir: dir, Env: call.env()})
	h.eventually("版の client の見比べ", func() bool { return len(h.e.diff.sessions) == 1 })
	b.keys(fmt.Sprintf(":e %s<CR>", filepath.Join(dir, "b.txt")))
	b.keys("ix<Esc>")
	h.settle()
	other := h.attach(ClientInfo{ID: 5, Pane: "%5", WorkDir: dir})
	keep.keys(":q<CR>")
	h.eventually("client 4 の終わり", func() bool { return len(keep.term.exits()) == 1 })
	h.settle()
	if got := b.term.exits(); len(got) != 0 {
		t.Fatalf("未保存の変更のある B が終わった: %q", got)
	}
	h.e.do(func() {
		cb := h.clientOf(b.term)
		if cb == nil {
			t.Fatal("B が外れた")
		}
		if msg := h.e.viewOf(cb).message.Text; !strings.Contains(msg, "client 4 が終わりましたが、未保存の変更がある") || !strings.Contains(msg, "b.txt") {
			t.Errorf("B のメッセージ = %q", msg)
		}
		if cb.origin != nil {
			t.Error("残した B に元の client の印が残った")
		}
	})
	if got := other.term.exits(); len(got) != 0 {
		t.Errorf("関係の無い client 5 が終わった: %q", got)
	}
}

// 利用者が :diffsplit で開いた client は、元の client が終わっても残る（Vim で見比べの片方の窓を :q で閉じても、もう片方は残るのと同じ）。
//
// req: FR-400
func TestDerivedDiffsplitStays(t *testing.T) {
	h, b, _, _ := startDiffPair(t, map[string]string{"a.txt": "one\n", "b.txt": "two\n"})
	h.keys(":q<CR>")
	h.eventually("A の終わり", func() bool { return len(h.e.clients) == 1 })
	h.settle()
	if got := b.term.exits(); len(got) != 0 {
		t.Errorf(":diffsplit の client が終わった: %q", got)
	}
	if ended, _ := h.runEnded(100 * time.Millisecond); ended {
		t.Error(":diffsplit の client が残っているのに Run が戻った")
	}
}

// 元の client の接続が切れ、その client の未保存のバッファをどのタブでもないバッファとして残したとき、版の client が最後の client なら閉じない。
// 閉じると server が終わり、残した変更を失うためである（ext-git の TestChangesLastClientInTmux と同じ並び）。
//
// req: FR-400
func TestDerivedPaneKeepsLostUnsaved(t *testing.T) {
	h, calls, _, dir := startDerived(t, map[string]string{"a.txt": "one\ntwo\n", "b.txt": "beta\n"})

	a := h.attach(ClientInfo{ID: 4, Pane: "%4", WorkDir: dir, Files: []string{filepath.Join(dir, "b.txt")}})
	a.keys(":fake.headdiff base<CR>")
	call := waitSplit(t, calls)
	b := h.attach(ClientInfo{ID: 2, Pane: "%2", WorkDir: dir, Env: call.env()})
	h.eventually("版の client の見比べ", func() bool { return len(h.e.diff.sessions) == 1 })
	h.keys(":q<CR>") // client 1 を終わらせ、A と B だけにする
	a.keys("ix<Esc>")
	h.settle()

	a.term.closeInput()
	h.eventually("A の外れ", func() bool { return h.clientOf(a.term) == nil })
	h.settle()
	if got := b.term.exits(); len(got) != 0 {
		t.Fatalf("A の未保存のバッファが残っているのに、最後の client の B が終わった: %q", got)
	}
	h.e.do(func() {
		cb := h.clientOf(b.term)
		if cb == nil {
			t.Fatal("B が外れた")
		}
		if msg := h.e.viewOf(cb).message.Text; !strings.Contains(msg, "未保存のバッファが残っている") || !strings.Contains(msg, "b.txt") {
			t.Errorf("B のメッセージ = %q", msg)
		}
	})
}

// 元の client の接続が切れた（端末多重化ソフトでペインを閉じた）ときも、版の client を閉じる。
// 版の client が、さらに拡張機能に版のペインを開かせていたら、それも閉じる。
//
// req: FR-400
func TestDerivedPanesCloseOnLostAndChain(t *testing.T) {
	h, calls, _, dir := startDerived(t, map[string]string{"a.txt": "one\ntwo\n", "b.txt": "beta\n", "c.txt": "gamma\n"})

	a := h.attach(ClientInfo{ID: 4, Pane: "%4", WorkDir: dir, Files: []string{filepath.Join(dir, "b.txt")}})
	a.keys(":fake.headdiff base<CR>")
	call := waitSplit(t, calls)
	b := h.attach(ClientInfo{ID: 2, Pane: "%2", WorkDir: dir, Env: call.env()})
	h.eventually("版の client の見比べ", func() bool { return len(h.e.diff.sessions) == 1 })
	// 版の client B で、拡張機能にさらに版のペインを開かせる（B で開いた c.txt のタブと見比べる）。
	b.keys(fmt.Sprintf(":e %s<CR>:fake.headdiff base<CR>", filepath.Join(dir, "c.txt")))
	call = waitSplit(t, calls)
	b2 := h.attach(ClientInfo{ID: 3, Pane: "%3", WorkDir: dir, Env: call.env()})
	h.eventually("2 つ目の見比べ", func() bool { return len(h.e.diff.sessions) == 2 })
	h.e.do(func() {
		if cb, cb2 := h.clientOf(b.term), h.clientOf(b2.term); cb2 == nil || cb2.origin != cb {
			t.Error("B で開かせた版の client の元の client が B でない")
		}
	})

	a.term.closeInput()
	h.eventually("B の終わり", func() bool { return len(b.term.exits()) == 1 })
	h.eventually("B が開かせた版の client の終わり", func() bool { return len(b2.term.exits()) == 1 })
	h.e.do(func() {
		if n := len(h.e.clients); n != 1 {
			t.Errorf("client = %d, want client 1 だけ", n)
		}
	})
}
