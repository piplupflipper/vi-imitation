package editor

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/option"
)

// startQuitAll は、a.txt を開いた client 1 と、b.txt を開いた client 2 を繋ぎ、client 2 にペインの部品（fake.pane tree）を開いて
// 部品の client を繋いだ状態を用意する。allClients は設定 quitAll.allClients の値である。
func startQuitAll(t *testing.T, allClients bool) (h *harness, b *peer, comp *compPeer, dir string) {
	t.Helper()
	dir = writeFiles(t, map[string]string{"a.txt": "A\n", "b.txt": "B\n", "c.txt": "C\n"})
	var calls muxCalls
	cfg := Config{WorkDir: dir, Extensions: fakeSpecs(t), Options: map[string]option.Value{option.QuitAllAllClients: option.BoolValue(allClients)}}
	calls.config(&cfg)
	h = start(t, cfg, "a.txt")
	b = h.attach(ClientInfo{ID: 2, Pane: "%9", Files: []string{filepath.Join(dir, "b.txt")}})
	b.keys(":fake.pane tree<CR>")
	h.eventually("OpenPane", func() bool { _, ok := calls.last(true); return ok })
	call, _ := calls.last(true)
	h.waitPaneOpened(call.view)
	comp = h.attachComponent(call.view, true)
	comp.waitScreen("▸ dir")
	return h, b, comp, dir
}

// peerMessage は、client p のメッセージの行のテキストを返す。
func (h *harness) peerMessage(p *peer) string {
	var s string
	h.e.do(func() { s = h.e.viewOf(h.clientOf(p.term)).message.Text })
	return s
}

// waitEnd は、Run が終わるまで待つ。終わった値は、後始末（startTermWith の Cleanup）のために置き直す。
//
// 終わらないことは、経過した時間でなく、送ったキーをすべて処理し終えたのに Run が続いていることで決める。
// 終える前の保存は fsync を含み、ディスクが遅れると何秒も掛かる（#750）。決まったら、終わらない理由が分かるように、
// メッセージの行と未保存のバッファを添えて、すぐにテストを失敗にする。
func (h *harness) waitEnd(what string) {
	h.t.Helper()
	refused := make(chan string, 1)
	go func() {
		// イベントループが保存で止まっている間は do が戻らないので、テストの goroutine とは別に確かめる。
		for {
			why, ended := h.whyRunning()
			if ended {
				return
			}
			if why != "" {
				refused <- why
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()
	select {
	case err := <-h.done:
		if err != nil {
			h.t.Errorf("%s: Run = %v", what, err)
		}
		h.done <- nil
	case why := <-refused:
		h.t.Fatalf("%s を処理し終えたのに server が終わらない: %s", what, why)
	case <-time.After(time.Minute):
		// イベントループが止まったままのときに、止まっている箇所を残して終わらせるための上限である。
		buf := make([]byte, 1<<20)
		h.t.Fatalf("%s を処理し終えない:\n%s", what, buf[:runtime.Stack(buf, true)])
	}
}

// whyRunning は、送ったキーをイベントループがすべて処理し終えたのに Run が続いていれば、クライアントごとのメッセージの行と
// 未保存のバッファを並べた文を返す。まだ処理の途中なら空を、Run が終わっていれば ended を true にして返す。
// 終える印の立った client は、キーを処理した周回の終わりに外れる（reapClients）。do の関数は次の周回から後に動くので、
// ここで Run が続いていれば、もう終わらない。
func (h *harness) whyRunning() (why string, ended bool) {
	h.e.do(func() {
		select {
		case <-h.e.finished:
			ended = true
			return
		default:
		}
		if h.e.forwarded.Load() != h.sent || !h.e.keys.empty() || h.e.replayPending() {
			return
		}
		var b strings.Builder
		for _, c := range h.clients() {
			fmt.Fprintf(&b, "client %d のメッセージ %q。", c.info.ID, h.e.viewOf(c).message.Text)
		}
		for _, bs := range h.e.bufs {
			if bs.buf.Modified() {
				fmt.Fprintf(&b, "未保存のバッファ %q。", h.e.bufferName(bs))
			}
		}
		why = b.String()
	})
	return why, ended
}

// 閉じるのを断られて Run が続くとき、whyRunning は、キーを処理し終えた時点で、断った理由を返す（#750）。
func TestWhyRunning(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "A\n"})
	h := start(t, Config{WorkDir: dir}, filepath.Join(dir, "a.txt"))
	h.keys("ix<Esc>:qa<CR>")
	h.settle()
	why, ended := h.whyRunning()
	if ended || !strings.Contains(why, "E37") || !strings.Contains(why, `未保存のバッファ "a.txt"`) {
		t.Errorf("whyRunning = %q, %v", why, ended)
	}
	h.keys(":qa!<CR>")
	h.waitEnd(":qa!")
	if why, ended := h.whyRunning(); !ended || why != "" {
		t.Errorf("終わった後の whyRunning = %q, %v", why, ended)
	}
}

// expectNoClients は、Run が戻った後に、繋いでいる client が残っていないことを確かめる。
func (h *harness) expectNoClients() {
	h.t.Helper()
	var n int
	h.e.do(func() { n = len(h.clients()) })
	if n != 0 {
		h.t.Errorf("Run の後に残った client の数 = %d", n)
	}
}

// 設定 quitAll.allClients が真なら、:qa は server に繋いだすべての編集の client を終え、server を終える（FR-399）。
// ! が無ければ、ほかの client のタブとどのタブでもないバッファの未保存の変更も確かめ、あれば名前を入れた E162 で閉じない。
// :qa! は、ほかの client が入力の途中でも終え、各 client が開いたペインの部品の client も終える（FR-61）。
//
// req: FR-399
func TestQuitAllServer(t *testing.T) {
	h, b, comp, dir := startQuitAll(t, true)

	// どのタブでもないバッファ（端末の入力が閉じた client 3 の、未保存の c.txt）も確かめる。
	c := h.attach(ClientInfo{ID: 3, Files: []string{filepath.Join(dir, "c.txt")}})
	c.keys("ix<Esc>")
	h.settle()
	c.term.closeInput()
	h.eventually("client 3 を外す", func() bool { return len(h.clients()) == 2 })
	b.keys(":qa<CR>")
	h.settle()
	if got := h.peerMessage(b); !strings.HasPrefix(got, "E162") || !strings.Contains(got, "c.txt") {
		t.Errorf("どのタブでもない未保存のバッファがあるときの :qa: message = %q", got)
	}
	// E162 で c.txt へ移ったので、:q! でそのタブを閉じて変更を捨てる。
	b.keys(":q!<CR>")
	h.settle()
	if got := h.bufferText("c.txt"); got != "<none>" {
		t.Fatalf("c.txt = %q, want 閉じた", got)
	}

	// ほかの client（client 1）のタブの未保存の変更。client 1 はインサートモードのまま（入力の途中）にする。
	h.keys("ix")
	h.settle()
	b.keys(":qa<CR>")
	h.settle()
	if got := h.peerMessage(b); !strings.HasPrefix(got, "E162") || !strings.Contains(got, "a.txt") {
		t.Errorf("ほかの client のタブが未保存のときの :qa: message = %q", got)
	}
	if got := b.term.exits(); len(got) != 0 {
		t.Errorf("未保存の :qa で終わった: %q", got)
	}
	var n int
	h.e.do(func() { n = len(h.clients()) })
	if n != 2 {
		t.Errorf("未保存の :qa の後の client の数 = %d, want 2", n)
	}

	// :qa! はすべての client と、ペインの部品の client を終え、server を終える。
	b.keys(":qa!<CR>")
	h.waitEnd(":qa!")
	if got := comp.term.exits(); len(got) != 1 {
		t.Errorf("ペインの部品の client の終わりの知らせ = %q", got)
	}
	if got, err := os.ReadFile(filepath.Join(dir, "a.txt")); err != nil || string(got) != "A\n" {
		t.Errorf(":qa! の後の a.txt = %q, %v（書き出さない）", got, err)
	}
}

// 設定 quitAll.allClients が真なら、:wqa と :xa は、ほかの client のタブの変更も書き出してから、すべての client を終える（FR-399）。
//
// req: FR-399
func TestQuitAllServerWrite(t *testing.T) {
	for _, cmd := range []string{":wqa<CR>", ":xa<CR>"} {
		t.Run(cmd, func(t *testing.T) {
			h, b, comp, dir := startQuitAll(t, true)
			b.keys("ib<Esc>")
			h.keys("ia<Esc>")
			h.settle()
			h.keys(cmd)
			h.waitEnd(cmd)
			for name, want := range map[string]string{"a.txt": "aA\n", "b.txt": "bB\n"} {
				if got, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(got) != want {
					t.Errorf("%s = %q, %v, want %q", name, got, err, want)
				}
			}
			// 最後に外す client（client 2）には終わりを知らせず、Run が戻る（server が残りの client を終える。ClientExiter）。
			h.expectNoClients()
			if got := comp.term.exits(); len(got) != 1 {
				t.Errorf("ペインの部品の client の終わりの知らせ = %q", got)
			}
		})
	}
}

// ペインの部品の client で打った :qa! は、既定では、ペインを開いた client（元の client）のタブだけを閉じて元の client を終え、
// その client のペインの部品も閉じる（FR-124、FR-61）。ほかの client は続ける。
// 設定 quitAll.allClients が真なら、すべての client を終えて server を終える（FR-399）。
//
// req: FR-399
func TestQuitAllFromPane(t *testing.T) {
	t.Run("既定", func(t *testing.T) {
		h, b, comp, _ := startQuitAll(t, false)
		comp.keys(":qa!<CR>")
		h.eventually("client 2 の終わり", func() bool { return len(h.clients()) == 1 })
		if got := b.term.exits(); len(got) != 1 {
			t.Errorf("client 2 の終わりの知らせ = %q", got)
		}
		h.eventually("ペインの部品の client の終わり", func() bool { return len(comp.term.exits()) == 1 })
		if got := h.bufferText("a.txt"); got != "A" {
			t.Errorf("client 1 の a.txt = %q, want 残す", got)
		}
	})
	t.Run("allClients", func(t *testing.T) {
		h, _, comp, _ := startQuitAll(t, true)
		comp.keys(":qa!<CR>")
		h.waitEnd("ペインの部品の client の :qa!")
		h.expectNoClients()
		if got := comp.term.exits(); len(got) != 1 {
			t.Errorf("ペインの部品の client の終わりの知らせ = %q", got)
		}
	})
	// フォーカスのある中央のポップアップの中で打った :qa! も、ポップアップを閉じてから、すべての client を終える。
	t.Run("ポップアップ", func(t *testing.T) {
		h, b, _, _ := startQuitAll(t, true)
		b.keys(":fake.popup list<CR>")
		h.eventually("ポップアップ", func() bool { f := h.e.viewOf(h.clientOf(b.term)).float; return f != nil && f.focused })
		b.keys(":qa!<CR>")
		h.waitEnd("ポップアップの中の :qa!")
		h.expectNoClients()
	})
}

// 設定 quitAll.allClients が真なら、タブを 1 つも持たない client も終える（quitServer の終える印）。
// 通常の操作では、client は最後のタブを閉じた時点で終わるので、タブの無い client は残らない。
// ここでは、端末の入力が閉じた client（loseClient）と同じ手でタブを外し、タブの無い client を作って確かめる。
//
// req: FR-399
func TestQuitAllServerClientWithoutTabs(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "A\n", "b.txt": "B\n"})
	h := start(t, Config{WorkDir: dir, Options: map[string]option.Value{option.QuitAllAllClients: option.BoolValue(true)}}, "a.txt")
	b := h.attach(ClientInfo{ID: 2, Files: []string{filepath.Join(dir, "b.txt")}})
	h.e.do(func() {
		c := h.clientOf(b.term)
		for _, bs := range c.tabs {
			bs.place = atNowhere
		}
		c.tabs = nil
	})
	h.keys(":qa!<CR>")
	h.waitEnd("タブの無い client があるときの :qa!")
	h.expectNoClients()
}

// 設定 quitAll.allClients は :qa を打つたびに読む。既定（偽）では、:qa は打った client のタブだけを閉じる（FR-124）。
//
// req: FR-399
func TestQuitAllServerOptionRead(t *testing.T) {
	h, b, _, _ := startQuitAll(t, false)
	b.keys(":qa!<CR>")
	h.eventually("client 2 の終わり", func() bool { return len(h.clients()) == 1 })
	c := h.attach(ClientInfo{ID: 3})
	h.keys(":option.set quitAll.allClients true<CR>")
	h.settle()
	c.keys(":qa!<CR>")
	h.waitEnd(":option.set の後の :qa!")
}
