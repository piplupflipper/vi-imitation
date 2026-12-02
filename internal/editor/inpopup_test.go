package editor

import (
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// startInPopup は、a.txt を開いた下の client 1（ペイン %1）と、その上の :terminal.popup のポップアップの中の client 2
// （同じペイン %1 を知らせ、ClientInfo.InPopup の印を持つ。b.txt を開く）を用意する。
// cfg には、端末多重化ソフトの層の偽物（OpenPane、OpenPopup、FocusPane など）を入れておく。
func startInPopup(t *testing.T, cfg Config) (*harness, *peer) {
	t.Helper()
	dir := writeFiles(t, map[string]string{"a.txt": "alpha\n", "b.txt": "beta\n", "c.txt": "gamma\n"})
	cfg.WorkDir = dir
	h := start(t, cfg, "a.txt")
	h.e.do(func() { h.e.clients[0].info = ClientInfo{ID: 1, Pane: "%1", WorkDir: dir} })
	in := h.attach(ClientInfo{ID: 2, Pane: "%1", InPopup: true, WorkDir: dir, Files: []string{filepath.Join(dir, "b.txt")}})
	h.settle()
	return h, in
}

// #325 の 1 件目の再現: ポップアップの中の client が拡張機能のペイン（pane/open。:filer.pane など）を開くと、
// 端末多重化ソフトのペインをポップアップの裏の下のペインの隣に開き、ポップアップを閉じるまで操作できなかった。
// 印のある client では Config.OpenPane を呼ばず、端末多重化ソフトの外と同じく、その client の画面の中央のポップアップに出す（FR-123）。
//
// req: FR-354
func TestInPopupClientPaneOpensCenter(t *testing.T) {
	var calls muxCalls
	cfg := Config{Extensions: fakeSpecs(t)}
	calls.config(&cfg)
	h, in := startInPopup(t, cfg)
	in.keys(":fake.pane tree<CR>")
	h.eventually("中の client の画面の中央のポップアップ", func() bool {
		f := h.e.viewOf(h.clientOf(in.term)).float
		return f != nil && f.center && !f.pane
	})
	h.eventually("中の client の画面の木", func() bool { return strings.Contains(in.term.screen(), "▸ dir") })
	h.settle()
	calls.mu.Lock()
	panes, popups := len(calls.panes), len(calls.popups)
	calls.mu.Unlock()
	if panes != 0 || popups != 0 {
		t.Errorf("OpenPane = %d, OpenPopup = %d; want どちらも 0（ポップアップの中の client）", panes, popups)
	}
	if s := h.term.screen(); strings.Contains(s, "▸ dir") {
		t.Errorf("下の client の画面に出た:\n%s", s)
	}
}

// 中央のポップアップ（ファインダーなど。FR-67）も、ポップアップの中の client からは端末多重化ソフトのポップアップに頼まず、
// その client の画面の中央に描く。印の無い client は、同じペインでも端末多重化ソフトに頼む（比べのため）。
//
// req: FR-354
func TestInPopupClientCenterPopupDrawnInside(t *testing.T) {
	var calls muxCalls
	cfg := Config{Extensions: fakeSpecs(t)}
	calls.config(&cfg)
	h, in := startInPopup(t, cfg)
	in.keys(":fake.popup list<CR>")
	h.eventually("中の client の画面のポップアップ", func() bool { return strings.Contains(in.term.screen(), "close me") })
	h.settle()
	if _, ok := calls.last(false); ok {
		t.Error("ポップアップの中の client の中央のポップアップを、端末多重化ソフトに頼んだ")
	}
	// 下の client（印なし）からは、今までどおり頼む。
	h.keys(":fake.popup list<CR>")
	h.eventually("下の client の OpenPopup", func() bool { _, ok := calls.last(false); return ok })
	if call, _ := calls.last(false); call.from != "%1" {
		t.Errorf("OpenPopup from = %q, want %%1", call.from)
	}
}

// #325 の 2 件目の再現: ポップアップの中の client で下の client のタブのファイルを開くと「そのペインへ移ります」と出たが、
// 同じペインなので移らなかった。印のある client からは Config.FocusPane を呼ばず、「… は client 1 のタブです」だけを出す。
// 逆向き（下の client が、中の client のタブのファイルを開く）も、中の client のペインへは移さない。
//
// req: FR-63, FR-354
func TestInPopupClientFocusOwner(t *testing.T) {
	var mu sync.Mutex
	var focused [][2]string
	cfg := Config{FocusPane: func(from, to string) error {
		mu.Lock()
		defer mu.Unlock()
		focused = append(focused, [2]string{from, to})
		return nil
	}}
	h, in := startInPopup(t, cfg)
	in.keys(":e a.txt<CR>")
	h.eventually("中の client の知らせ", func() bool {
		return h.clientMessageInLoop(2) == "a.txt は client 1 のタブです"
	})
	h.keys(":e b.txt<CR>")
	h.eventually("下の client の知らせ", func() bool {
		return h.clientMessageInLoop(1) == "b.txt は client 2 のタブです"
	})
	time.Sleep(50 * time.Millisecond) // FocusPane は別の goroutine で呼ばれるので、呼ばれるなら呼ばれるまで待つ
	mu.Lock()
	defer mu.Unlock()
	if len(focused) != 0 {
		t.Errorf("FocusPane = %v, want 呼ばない", focused)
	}
}

// 見比べのペインの分割（:diffsplit）は、ポップアップの中の client からは断る。断りの文言は、端末多重化ソフトの外の文言
// （errOutsideMux）でなく、ポップアップの中ではペインを分けられないことが分かるもの（PR #514 のレビューの推奨 1）。
// 中の client の :diffthis は、相手を待っているタブが無ければ、下の client がいても待つ側にならずに断る（推奨 2。
// ポップアップが開いている間は下の client にキーを打てないため）。下の client が先に :diffthis していれば、その場で見比べ始める。
//
// req: FR-354
func TestInPopupClientDiffSplit(t *testing.T) {
	const refusal = "ポップアップの中では見比べのペインを分けられず"
	calls := make(chan diffCall, 1)
	h, in := startInPopup(t, Config{SplitPane: recordSplit(calls)})
	// a.txt は下の client のタブで、分割せずに見比べ始めるので、誰も開いていない c.txt を渡す。
	in.keys(":diffsplit c.txt<CR>")
	h.eventually(":diffsplit の断り", func() bool { return strings.HasPrefix(h.clientMessageInLoop(2), refusal) })
	h.e.do(func() {
		if h.e.canSplit(h.clientOf(in.term)) {
			t.Error("canSplit = true, want false（ポップアップの中の client）")
		}
		if !h.e.canSplit(h.e.clients[0]) {
			t.Error("下の client の canSplit = false")
		}
	})
	select {
	case c := <-calls:
		t.Errorf("SplitPane を呼んだ: %+v", c)
	default:
	}

	// 下の client がいても、相手を待っているタブが無ければ、中の client の :diffthis は待つ側にならずに断る。
	// 前の断りが残らないよう、先にメッセージの行を消す。
	h.e.do(func() { h.e.viewOf(h.clientOf(in.term)).message = ui.Message{} })
	in.keys(":diffthis<CR>")
	h.eventually(":diffthis の断り", func() bool { return strings.HasPrefix(h.clientMessageInLoop(2), refusal) })
	h.e.do(func() {
		if h.e.diff.this != nil {
			t.Errorf("中の client のタブが相手を待つ側になった: %s", h.e.diff.this.path)
		}
	})

	// 下の client が先に :diffthis していれば、中の client の :diffthis でその場で見比べ始める。
	h.keys(":diffthis<CR>")
	h.eventually("下の client の待ち", func() bool { return h.e.diff.this != nil })
	in.keys(":diffthis<CR>")
	h.eventually("見比べの始まり", func() bool { return len(h.e.diff.sessions) == 1 })
}

// ポップアップの中の client の :terminal.popup は、ポップアップを重ねず、端末多重化ソフトの外と同じく :! として
// その client の端末を子プロセスへ渡して動かす。Config.RunPopup は呼ばない。
//
// req: FR-168, FR-354
func TestInPopupClientTerminalPopup(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "abc\n", "b.txt": "xyz\n"})
	rec := &popupRecorder{}
	h := start(t, Config{WorkDir: dir, RunPopup: rec.run}, "a.txt")
	h.e.do(func() { h.e.clients[0].info = ClientInfo{ID: 1, Pane: "%5", WorkDir: dir} })
	b := h.attachHandoverInfo(ClientInfo{ID: 2, WorkDir: dir, Pane: "%5", InPopup: true, Files: []string{filepath.Join(dir, "b.txt")}})
	b.keys(":terminal.popup git log --oneline<CR>")
	j := b.job()
	if len(j.Commands) != 1 || j.Commands[0].Shell != "git log --oneline" || !j.Prompt {
		t.Errorf("頼み = %+v, want :! と同じ頼み", j)
	}
	b.reply(TerminalResult{ID: j.ID})
	h.eventually("実行の終わり", func() bool { return h.e.shell == nil })
	if calls := rec.list(); len(calls) != 0 {
		t.Errorf("ポップアップの中の client で RunPopup を呼んだ: %+v", calls)
	}
}
