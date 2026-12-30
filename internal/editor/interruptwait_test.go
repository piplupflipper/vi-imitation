package editor

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
)

// client B が拡張機能の答えを待つ間（Editor.wait）と、B のマクロの再生の間に、別の client A が打った <C-c> のテストである（#1146）。
// B の待ちの長さに頼らないように、応答しないテキストオブジェクト fake.hang（ih）で待たせ、B の <C-c> で終わらせる。

// startWaitPair は、A（a.txt）と B（b.txt）を繋ぎ、拡張機能を起動したエディタを返す。
func startWaitPair(t *testing.T) (h *harness, b *peer, dir string) {
	t.Helper()
	t.Setenv("SHELL", "/bin/sh")
	dir = writeFiles(t, map[string]string{"a.txt": "abc\n", "b.txt": "def\nghi\n"})
	h = start(t, Config{WorkDir: dir, Extensions: fakeSpecs(t), SyncTimeout: durationPtr(time.Minute), StartSyncTimeout: time.Minute, ReplayTimeout: time.Minute}, "a.txt")
	b = h.attach(ClientInfo{ID: 2, Files: []string{filepath.Join(dir, "b.txt")}})
	b.keys("dil")
	h.settle()
	h.eventually("拡張機能の起動", func() bool { return strings.HasPrefix(h.bufferTextInLoop("b.txt"), "\n") })
	return h, b, dir
}

// hang は、B に応答しない問い合わせをさせ、イベントループが Editor.wait に入るまで待つ。
// Editor.wait の間は e.do を受け取らないので、列が空になった後に e.do が戻らないことで見分ける。
func (h *harness) hang(b *peer) {
	h.t.Helper()
	b.keys("dih")
	h.eventuallyOff("B の問い合わせ", func() bool { return h.e.forwarded.Load() == h.sent && h.e.keys.empty() })
	if h.tryDo(func() {}, 200*time.Millisecond) {
		h.t.Fatal("B が問い合わせを待っていない")
	}
}

// stillWaiting は、B の問い合わせ（かマクロの再生）が続いていて、イベントループがほかの処理をしないことを確かめる。
func (h *harness) stillWaiting(what string) {
	h.t.Helper()
	if h.tryDo(func() {}, 200*time.Millisecond) {
		h.t.Fatalf("%s: B の処理が終わった", what)
	}
}

// interruptA は、A の <C-c> を送り、列に届くまで待つ。
func (h *harness) interruptA() {
	h.t.Helper()
	h.keys("<C-c>")
	h.eventuallyOff("A の <C-c>", func() bool { return h.e.forwarded.Load() == h.sent })
}

// peerOf は、clientOf をイベントループの goroutine で呼ぶ。
func (h *harness) peerOf(term Terminal) (c *clientView) {
	h.e.do(func() { c = h.clientOf(term) })
	return c
}

// messageOf は、client c のメッセージの行の本文を返す。
func (h *harness) messageOf(c *clientView) (s string) {
	h.e.do(func() { s = h.e.viewOf(c).message.Text })
	return s
}

// noInterruptLeft は、どの client にも <C-c> の印が残っていないことを確かめる。
func (h *harness) noInterruptLeft() {
	h.t.Helper()
	h.settle()
	h.e.do(func() {
		for _, c := range h.clients() {
			if c.intr.Load() {
				h.t.Errorf("client %d の <C-c> の印が残った", c.info.ID)
			}
		}
	})
}

// A の <C-c> は、B の待ちの間に A の外部のコマンドを止め、B の問い合わせを取り消さない。
// B の <C-c> は、B の問い合わせだけを取り消し、A の外部のコマンドを止めない。
//
// req: FR-17, FR-58, FR-81
func TestInterruptShellDuringOtherWait(t *testing.T) {
	h, b, dir := startWaitPair(t)
	bc := h.peerOf(b.term)
	// 止まったことを、イベントループの外から見分ける。sh が終わると、書き続けていた beat が増えなくなる。
	h.keys(":r !touch started; while :; do echo x >>beat; sleep 0.01; done<CR>")
	waitFile(t, filepath.Join(dir, "started"))
	beating := func() bool {
		before := len(readFile(t, filepath.Join(dir, "beat")))
		time.Sleep(300 * time.Millisecond)
		return len(readFile(t, filepath.Join(dir, "beat"))) > before
	}
	waitFile(t, filepath.Join(dir, "beat"))

	h.hang(b)
	b.keys("<C-c>")
	h.eventually("B の取り消し", func() bool { return strings.Contains(h.e.viewOf(bc).message.Text, "fake.hang が失敗しました") })
	if !beating() {
		t.Fatal("B の <C-c> で、A の外部のコマンドが止まった")
	}

	h.hang(b)
	h.interruptA()
	h.eventuallyOff("B の待ちの間の、A の外部のコマンドの中断", func() bool { return !beating() })
	h.stillWaiting("A の <C-c>")
	b.keys("<C-c>")
	h.eventually("A の外部のコマンドの終わり", func() bool { return h.e.shell == nil })
	if msg := h.messageOf(h.peerOf(h.term)); msg != "中断しました" {
		t.Errorf("A の message = %q", msg)
	}
	h.noInterruptLeft()
}

// 待っている B の端末が閉じても、問い合わせの結果か期限まで待ち、残りの入力をすべて処理してから B を外す。
// 待ちの間に受けた A の <C-c> は失わない。
//
// req: FR-17, FR-58, FR-81
func TestWaitingClientGone(t *testing.T) {
	t.Run("別の client の <C-c>", func(t *testing.T) {
		h, b, _ := startWaitPair(t)
		a := h.peerOf(h.term)
		// 端末が閉じた B の待ちは、期限で終わる。
		h.e.do(func() { h.e.cfg.SyncTimeout = durationPtr(3 * time.Second) })
		// A の待ちは、Run に戻ってから中断する補完の候補にする。外部のコマンドの中断は、待ちの間に済むためである。
		release := h.holdCompletion()
		defer release()
		h.hang(b)
		h.interruptA()
		h.stillWaiting("A の <C-c>")
		b.term.closeInput()
		h.eventually("B の終わり", func() bool { return len(h.clients()) == 1 })
		h.eventually("A の補完の中断", func() bool { return a.completionJob == nil })
		h.noInterruptLeft()
	})
	// 打ったキーの残り（列）と、キーの割り当ての右辺の残り（feedMapped）を、結果を待ってから処理して保存する。
	// fake.slow（iz）は slowDelay の後に答える。
	for _, tt := range []struct {
		name, keys string
		alone      bool // client が 1 つだけである（終わると Run が戻る）
	}{
		{"列の残り", "jdiz:w<CR>", false},
		{"列の残り、client が 1 つ", "jdiz:w<CR>", true},
		{"割り当ての残り", "<C-k>", false},
		{"割り当ての残り、client が 1 つ", "<C-k>", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := writeFiles(t, map[string]string{"a.txt": "abc\n", "b.txt": "def\nghi\n"})
			h := start(t, Config{
				WorkDir: dir, Extensions: fakeSpecs(t), Keymap: normalKeys("<C-k>", "jdiz:w<CR>"),
				SyncTimeout: durationPtr(time.Minute), StartSyncTimeout: time.Minute,
			}, map[bool]string{false: "a.txt", true: "b.txt"}[tt.alone])
			if tt.alone {
				h.keys(tt.keys)
				h.term.closeInput()
				if err := h.waitRun("端末が閉じても終わらない"); !errors.Is(err, ErrTerminalLost) {
					t.Errorf("Run = %v", err)
				}
			} else {
				b := h.attach(ClientInfo{ID: 2, Files: []string{filepath.Join(dir, "b.txt")}})
				b.keys(tt.keys)
				b.term.closeInput()
				h.eventually("B の終わり", func() bool { return len(h.clients()) == 1 })
			}
			if got := readFile(t, filepath.Join(dir, "b.txt")); got != "def\n\n" {
				t.Errorf("b.txt = %q, want %q", got, "def\n\n")
			}
		})
	}
	// 再生の途中の :w が、保存の前の問い合わせの応答を待つ間に端末が閉じても、再生の残りを処理して保存する。
	t.Run("再生の残り", func(t *testing.T) {
		// fake は、1 行目が willSaveProgress なら、ファイル release ができるまで答えない。fmt は FMT に整形する。
		dir := writeFiles(t, map[string]string{"a.txt": "abc\n", "b.txt": "willSaveProgress\nfmt\n"})
		h := start(t, Config{WorkDir: dir, Extensions: fakeSpecs(t), Host: exthost.Config{WillSaveTimeout: time.Minute}}, "a.txt")
		b := h.attach(ClientInfo{ID: 2, Files: []string{filepath.Join(dir, "b.txt")}})
		b.keys(`\d`)
		h.eventually("拡張機能の稼働", func() bool { return h.state("fake") == exthost.StateRunning })
		h.settle()
		h.e.do(func() { h.cur().state.Registers().Set('a', command.Register{Text: ":w\rdd:w\r"}) })
		b.keys("@a")
		h.eventuallyOff("再生の始まり", func() bool { return h.e.forwarded.Load() == h.sent && h.e.keys.empty() })
		h.stillWaiting("保存の前の待ち")
		b.term.closeInput()
		h.stillWaiting("端末が閉じた後")
		writeExternal(t, filepath.Join(dir, "release"), "")
		h.eventually("B の終わり", func() bool { return len(h.clients()) == 1 })
		if got := readFile(t, filepath.Join(dir, "b.txt")); got != "FMT\n" {
			t.Errorf("b.txt = %q, want %q", got, "FMT\n")
		}
	})
}

// A の外部のコマンドが終わった後に、B の待ちの間に届いた A の <C-c> は、次に A が始めるコマンドを中断しない。
// 終わりを A の画面に入れる前（結果が届いているが、B の待ちで処理していない）と、入れた後の両方を確かめる。
//
// req: FR-58, FR-81
func TestInterruptAfterShellDuringOtherWait(t *testing.T) {
	for _, handled := range []bool{false, true} {
		h, b, dir := startWaitPair(t)
		h.keys(":r !touch started; while [ ! -e go ]; do sleep 0.01; done; touch ended<CR>")
		waitFile(t, filepath.Join(dir, "started"))
		finish := func() {
			writeExternal(t, filepath.Join(dir, "go"), "")
			waitFile(t, filepath.Join(dir, "ended"))
		}
		if handled {
			finish()
			h.eventually("外部のコマンドの終わり", func() bool { return h.e.shell == nil })
		}
		h.hang(b)
		if !handled {
			finish()
			time.Sleep(100 * time.Millisecond) // 子プロセスの終わりを受け取らせる
		}
		h.interruptA()
		h.stillWaiting("A の <C-c>")
		b.keys("<C-c>")
		h.noInterruptLeft()
		h.keys(":r !sleep 0.1; echo done<CR>")
		h.eventually("次のコマンドの結果", func() bool { return strings.Contains(h.bufferTextInLoop("a.txt"), "done") })
		if msg := h.messageOf(h.peerOf(h.term)); strings.Contains(msg, "中断") {
			t.Errorf("終わりを処理済み = %v: 次のコマンドの後の message = %q", handled, msg)
		}
	}
}

// holdCompletion は、A にファイル名の補完の候補を集めさせ、release を呼ぶまで集め終えないようにする。
func (h *harness) holdCompletion() (release func()) {
	h.t.Helper()
	started, end := make(chan struct{}), make(chan struct{})
	h.e.do(func() {
		h.e.wildCollect = func(context.Context, fileQuery) ([]string, []string, error) {
			close(started)
			<-end
			return nil, nil, nil
		}
	})
	h.keys(":e a<Tab>")
	<-started
	return func() { close(end) }
}

// 再生中の拡張機能の待ち、補完の候補の待ち、窓の待ちは、B の待ちの間に届いた A の <C-c> で、B の待ちが終わった時点で中断する。
//
// req: FR-19, FR-58, FR-199
func TestInterruptOtherWaitsAfterWait(t *testing.T) {
	t.Run("再生", func(t *testing.T) {
		h, b, _ := startWaitPair(t)
		a := h.peerOf(h.term)
		h.keys("l") // レジスターは操作中の client の State が持つので、A を操作中にする
		h.settle()
		h.e.do(func() { h.cur().state.Registers().Set('a', command.Register{Text: "dihx"}) })
		h.keys("@a")
		h.eventually("A の待ち", func() bool { return a.replay != nil })
		h.hang(b)
		h.interruptA()
		h.stillWaiting("A の <C-c>")
		b.keys("<C-c>")
		h.eventually("A の再生の中断", func() bool { return a.replay == nil })
		if msg := h.messageOf(a); msg != "中断しました" {
			t.Errorf("A の message = %q", msg)
		}
		if got := h.bufferText("a.txt"); got != "abc" {
			t.Errorf("a.txt = %q（中断した後の x を再生した）", got)
		}
		h.noInterruptLeft()
	})
	t.Run("補完", func(t *testing.T) {
		h, b, _ := startWaitPair(t)
		a := h.peerOf(h.term)
		release := h.holdCompletion()
		defer release()
		h.hang(b)
		h.interruptA()
		h.stillWaiting("A の <C-c>")
		b.keys("<C-c>")
		h.eventually("A の補完の中断", func() bool { return a.completionJob == nil })
		h.noInterruptLeft()
	})
}

// 窓の待ちも、B の待ちの間に届いた A の <C-c> で、B の待ちが終わった時点で中断する。
//
// req: FR-58, FR-461
func TestInterruptWindowWaitAfterWait(t *testing.T) {
	g := gates{t: t, dir: t.TempDir()}
	dir := writeFiles(t, map[string]string{"a.txt": "abc\n", "b.txt": "def\nghi\n"})
	specs := append(helpFinderSpecs(t, helpFinderGate+g.path("list")), fakeSpecs(t)...)
	h := start(t, Config{WorkDir: dir, Extensions: specs, SyncTimeout: durationPtr(time.Minute), StartSyncTimeout: time.Minute}, "a.txt")
	b := h.attach(ClientInfo{ID: 2, Files: []string{filepath.Join(dir, "b.txt")}})
	a := h.peerOf(h.term)
	b.keys("dil")
	h.eventually("拡張機能の起動", func() bool { return strings.HasPrefix(h.bufferTextInLoop("b.txt"), "\n") })
	h.keys(":help<CR>")
	h.eventually("A の窓の待ち", func() bool { return a.windowWait != nil })
	h.hang(b)
	h.interruptA()
	h.stillWaiting("A の <C-c>")
	b.keys("<C-c>")
	h.eventually("A の窓の待ちの中断", func() bool { return a.windowWait == nil })
	if msg := h.messageOf(a); msg != "中断しました" {
		t.Errorf("A の message = %q", msg)
	}
	h.noInterruptLeft()
	g.open("list")
	h.eventually("遅れて届いた一覧", func() bool { return len(h.e.windowWaiting.waits) == 0 })
}

// B のマクロの再生は、A の <C-c> では止まらず、B の <C-c> で止まる。
// B の端末が閉じた後は、B の <C-c> を打てないので、A の <C-c> で止まる。
//
// req: FR-58
func TestInterruptMacroOfOtherClient(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n"})
	h := start(t, Config{WorkDir: dir}, "a.txt")
	b := h.attach(ClientInfo{ID: 2, Files: []string{filepath.Join(dir, "b.txt")}})
	bc := h.peerOf(b.term)
	b.keys("qa:s/b/bb/<CR>q")
	h.settle()
	replay := func() {
		t.Helper()
		b.keys("999999999@a")
		h.eventuallyOff("再生の始まり", func() bool { return h.e.forwarded.Load() == h.sent && h.e.keys.empty() })
	}
	replay()
	h.interruptA()
	h.stillWaiting("A の <C-c>（再生）")
	b.keys("<C-c>")
	h.settle()
	if msg := h.messageOf(bc); msg != "中断しました" {
		t.Errorf("B の message = %q", msg)
	}
	h.noInterruptLeft()

	replay()
	b.term.closeInput()
	h.stillWaiting("端末が閉じた後の再生")
	h.interruptA()
	h.eventually("B の終わり", func() bool { return len(h.clients()) == 1 })
	h.noInterruptLeft()
}
