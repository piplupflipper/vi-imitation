package editor

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// chattySpecs は、ファイルの種類 go のバッファを開くと message/show を続けて送る拡張機能（言語サーバーの拡張機能の代役）を返す。
func chattySpecs(t *testing.T) []exthost.Spec {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	m := ext.Manifest{
		ID: "chatty", Command: exe, Args: []string{fakeExtFlag, fakeChatty},
		Activation: []ext.Activation{{On: ext.ActivationFileType, Pattern: "go"}},
	}
	if _, err := ext.ValidateManifests([]ext.Manifest{m}); err != nil {
		t.Fatal(err)
	}
	return []exthost.Spec{{Manifest: m, Dir: t.TempDir()}}
}

// 起動したときの設定の誤り（古いコマンドを keymap に書いたもの）は、Go のファイルを開いた直後から届く拡張機能の知らせで消えない（#211）。
// 知らせは履歴に残り、利用者が次のキーを打った後は、これまでどおりメッセージの行に出る。
// :messages は、設定の誤りと拡張機能の知らせを古い順に出す。
func TestConfigErrorSurvivesExtMessages(t *testing.T) {
	dir := writeFiles(t, map[string]string{"main.go": "package main\n"})
	km := map[string]map[string]string{"normal": {"<Space>d": ":dap.toggleBreakpoint<CR>"}}
	h := start(t, Config{WorkDir: dir, Keymap: km, Extensions: chattySpecs(t)}, "main.go")
	inHistory := func(text string) bool {
		return slices.ContainsFunc(h.e.msgHistory, func(m ui.Message) bool { return m.Text == text })
	}
	h.eventually("拡張機能の知らせ", func() bool { return inHistory("chatty: loading 3") })
	if msg := h.message(); !strings.Contains(msg, ":dap.toggleBreakpoint は無くなったコマンド") {
		t.Fatalf("起動したときの誤りが消えた: message = %q", msg)
	}

	// 次のキーで誤りが消えた後は、拡張機能の知らせが出る。
	h.keys("l")
	h.settle()
	h.e.do(func() {
		h.e.handleEvent(&exthost.MessageShow{Extension: "chatty", Params: ext.MessageShowParams{Level: ext.MessageInfo, Text: "chatty: ready"}})
	})
	if msg := h.message(); msg != "chatty: ready" {
		t.Errorf("キーの後の知らせ: message = %q", msg)
	}

	// 偽の端末は小さいので、履歴の全件が画面の半分に収まる高さにする（収まらないときは TestMessagesKeepsNewest）。
	h.e.do(func() { h.e.renderer.Height = 40 })
	h.keys(":messages<CR>")
	h.settle()
	want := []string{"keymap.normal の <Space>d の右辺の :dap.toggleBreakpoint は無くなったコマンド", "chatty: loading 1", "chatty: loading 3", "chatty: ready"}
	msg := h.message()
	last := -1
	for _, w := range want {
		i := strings.Index(msg, w)
		if i <= last {
			t.Fatalf(":messages に %q が古い順に無い:\n%s", w, msg)
		}
		last = i
	}
	h.keys("<CR>:mes<CR>")
	h.settle()
	if got := h.message(); got != msg {
		t.Errorf(":mes = %q, want %q", got, msg)
	}
}

// :messages は、画面の半分に収まらなければ新しい側を残し、古い側を 1 行にまとめる（#229 のレビューの推奨 3）。
// :ext sync の失敗も履歴に残る（推奨 6）。
func TestMessagesKeepsNewest(t *testing.T) {
	h := start(t, Config{})
	h.e.do(func() {
		for i := range 40 {
			h.e.noteMessage(ui.Message{Text: fmt.Sprintf("m%d", i+1), Level: ui.MessageError})
		}
		h.e.extSyncFinished(extSyncResult{err: errors.New("boom")})
	})
	h.keys("<CR>:messages<CR>")
	h.settle()
	msg := h.message()
	lines := strings.Split(msg, "\n")
	var height int
	h.e.do(func() { height = h.e.renderer.Height })
	if len(lines) > max(height/2, 2) || !strings.HasPrefix(lines[0], "（前の ") ||
		lines[len(lines)-1] != "拡張機能の取得に失敗しました: boom" || lines[len(lines)-2] != "m40" {
		t.Errorf("height = %d, :messages =\n%s", height, msg)
	}
}

// 拡張機能の知らせは、メッセージの行に出ている本体の誤りを上書きしない。拡張機能の誤りどうしは上書きする。
func TestExtMessageKeepsEditorError(t *testing.T) {
	h := start(t, Config{})
	show := func(level ext.MessageLevel, text string) {
		h.e.do(func() {
			h.e.handleEvent(&exthost.MessageShow{Extension: "x", Params: ext.MessageShowParams{Level: level, Text: text}})
		})
	}
	h.keys(":nosuch<CR>")
	h.settle()
	show(ext.MessageInfo, "info")
	if msg := h.message(); !strings.HasPrefix(msg, "E492") {
		t.Errorf("本体の誤りの後の知らせ: message = %q", msg)
	}
	h.keys("l")
	h.settle()
	show(ext.MessageError, "ext error 1")
	show(ext.MessageInfo, "ext info 2")
	if msg := h.message(); msg != "ext info 2" {
		t.Errorf("拡張機能の誤りの後の知らせ: message = %q", msg)
	}
}

// 端末多重化ソフトのポップアップを開けない知らせが、利用者が項目を選んだ後、拡張機能の答えより先に届いても、拡張機能の答えは
// メッセージの行に出る（#1133）。ほかの拡張機能の知らせには上書きさせない。どちらも履歴に残る。
//
// req: FR-67
func TestPopupNoticeYieldsToOwner(t *testing.T) {
	opened, late := fakeOpenedPath(os.Getpid()), fakeReleasePath(os.Getpid(), "late")
	for _, tt := range []struct {
		name, notice string
		err          error
	}{
		{"開けない", "端末多重化ソフトのポップアップを開けないので、この画面の中に出します: no popup", errors.New("no popup")},
		{"部品の client が繋がない", "端末多重化ソフトのポップアップに部品が出ないので、この画面の中に出します", nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if err := os.WriteFile(opened, []byte("x\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _, _ = os.Remove(opened), os.Remove(late) })
			gate := make(chan struct{})
			release := sync.OnceFunc(func() { close(gate) })
			h := start(t, Config{
				Extensions: fakeSpecs(t), PopupAwaitRemote: tt.err == nil, PopupAwaitTimeout: time.Millisecond,
				OpenPopup: func(string, uint64, string, PopupOptions) error {
					<-gate
					return tt.err
				},
			})
			t.Cleanup(release)
			peer := h.attach(ClientInfo{ID: 2, Pane: "%9"})
			message := func() string { return h.e.viewOf(h.clientOf(peer.term)).message.Text }
			peer.keys(":fake.popup files<CR>")
			var view uint64
			h.eventually("ポップアップ", func() bool {
				f := h.e.viewOf(h.clientOf(peer.term)).float
				if f != nil {
					view = f.id
				}
				return f != nil
			})
			h.waitPopupOpened(view)
			// late は、テストがファイルを作るまで答えない（答えは "picked late"）。
			peer.keys("G<CR>")
			h.eventually("選んだ知らせ", func() bool { return strings.HasSuffix(message(), "item=late key=") })
			release()
			h.eventually("開けない知らせ", func() bool { return message() == tt.notice })
			h.e.do(func() {
				h.e.handleEvent(&exthost.MessageShow{Extension: "other", Params: ext.MessageShowParams{Level: ext.MessageWarning, Text: "other"}})
				if got := message(); got != tt.notice {
					t.Errorf("ほかの拡張機能の知らせの後 = %q", got)
				}
			})
			if err := os.WriteFile(late, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			// 答えの後に、閉じた知らせ（fake が出す "view … kind=0"）が続けて届くこともある。どちらも、開けない知らせの代わりに出る。
			h.eventually("選んだ項目への答え", func() bool { return h.shownPrefix("picked late") && message() != tt.notice })
			h.e.do(func() {
				if got := message(); got != "picked late" && !strings.Contains(got, "kind=0") {
					t.Errorf("答えの後 = %q", got)
				}
				if !h.shownPrefix(tt.notice) || !h.shownPrefix("other") {
					t.Errorf("履歴 = %v", h.e.msgHistory)
				}
			})
		})
	}
}

// 利用者が項目を選ぶ前に届いた、ポップアップを開けない知らせは、開いた拡張機能の知らせにも上書きさせない。
//
// req: FR-67
func TestPopupNoticeKeptBeforeSelect(t *testing.T) {
	const notice = "端末多重化ソフトのポップアップを開けないので、この画面の中に出します: no popup"
	h := start(t, Config{Extensions: fakeSpecs(t), OpenPopup: func(string, uint64, string, PopupOptions) error { return errors.New("no popup") }})
	peer := h.attach(ClientInfo{ID: 2, Pane: "%9"})
	peer.keys(":fake.popup files<CR>")
	h.waitShown(notice)
	h.e.do(func() {
		h.e.handleEvent(&exthost.MessageShow{Extension: "fake", Params: ext.MessageShowParams{Level: ext.MessageWarning, Text: "from owner"}})
		if got := h.e.viewOf(h.clientOf(peer.term)).message.Text; got != notice {
			t.Errorf("message = %q", got)
		}
	})
}

// hit-enter の問いで待っている本体の複数行のメッセージ（:ls の一覧）は、後から届いた本体の知らせ（diff/start で分割したペインの
// client が繋いだときの「見比べます」）と拡張機能の message/show で上書きしない。知らせは履歴に残り、:messages で見られる。
// 利用者がキーを打って一覧を消した後は、これまでどおり出る（#381 の続き。main の CI で TestChangesLastClientInTmux が揺れた）。
func TestLaterMessageKeepsHitEnter(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n"})
	h := start(t, Config{WorkDir: dir}, "a.txt", "b.txt")
	h.keys(":ls<CR>")
	h.eventually(":ls の一覧", func() bool { return h.e.hitEnter() && strings.Contains(h.messageInLoop().Text, `"b.txt"`) })
	listing := h.message()
	h.e.do(func() {
		h.e.showLaterMessage(infoMessage("later"))
		h.e.handleEvent(&exthost.MessageShow{Params: ext.MessageShowParams{Level: ext.MessageInfo, Text: "from ext"}})
	})
	if msg := h.message(); msg != listing {
		t.Errorf("後から届いた知らせで一覧が替わった: %q", msg)
	}
	var history []string
	h.e.do(func() {
		for _, m := range h.e.msgHistory {
			history = append(history, m.Text)
		}
	})
	if !slices.Contains(history, "later") || !slices.Contains(history, "from ext") {
		t.Errorf("履歴 = %q, want later と from ext を含む", history)
	}
	h.keys("<CR>")
	h.eventually("一覧が消える", func() bool { return h.messageInLoop().Text == "" })
	h.e.do(func() { h.e.showLaterMessage(infoMessage("later 2")) })
	if msg := h.message(); msg != "later 2" {
		t.Errorf("一覧を消した後の知らせ: message = %q", msg)
	}
}
