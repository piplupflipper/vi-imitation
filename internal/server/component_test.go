package server

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/editor"
	"github.com/piplupflipper/vi-imitation/internal/mux"
	"github.com/piplupflipper/vi-imitation/internal/protocol"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// popupMux は、ポップアップを開いた回数だけ数え、閉じたペインを記録する、kind の端末多重化ソフトの偽物である。
type popupMux struct {
	mux.None
	kind   mux.Kind
	closed []string
}

func (m *popupMux) Kind() mux.Kind                                    { return m.kind }
func (m *popupMux) OpenPopup(context.Context, mux.PopupOptions) error { return nil }
func (m *popupMux) ClosePopup(_ context.Context, target string) error {
	m.closed = append(m.closed, target)
	return nil
}

// closeComponentPopup は、tmux では、その部品のために開いたポップアップだけを 1 回閉じる。display-popup -C は、誰が開いたかを問わず
// 閉じるので、同じペインに次に開いたもの（:terminal.popup のものを含む）を閉じてはならない。tmux のほかでは閉じない（#1143）。
//
// req: FR-67
func TestCloseComponentPopup(t *testing.T) {
	for _, kind := range []mux.Kind{mux.KindTmux, mux.KindHerdr} {
		m, s := &popupMux{kind: kind}, &Server{}
		open := func(target string, view uint64) {
			t.Helper()
			if err := s.openPopupRetry(m, mux.PopupOptions{Target: target}, view); err != nil {
				t.Fatal(err)
			}
		}
		open("%1", 1)
		open("%2", 2)
		s.closeComponentPopup(1)
		s.closeComponentPopup(1)
		open("%1", 3)
		s.closeComponentPopup(1)
		open("%2", 0)
		s.closeComponentPopup(2)
		var want []string
		if kind == mux.KindTmux {
			want = []string{"%1"}
		}
		if !slices.Equal(m.closed, want) {
			t.Errorf("%v で閉じたポップアップ = %q, want %q", kind, m.closed, want)
		}
	}
}

// 端末多重化ソフトのポップアップの幅は、本体が渡した百分率（プレビューを出す部品の preview.windowWidthPercent）で、
// 渡さなければ既定の 80% である。高さは 80% のままである。
//
// req: FR-149
func TestPopupOptions(t *testing.T) {
	for _, tt := range []struct{ in, want int }{{0, popupWidth}, {90, 90}, {100, 100}, {120, 100}} {
		got := popupOptions("%1", editor.PopupOptions{Width: tt.in})
		if got.Target != "%1" || got.Width != tt.want || got.Height != popupHeight {
			t.Errorf("popupOptions(%d) = %+v, want width %d", tt.in, got, tt.want)
		}
	}
}

// herdr app の mod から結果が届かない誤りには、mod が入っていない場合に加えて、表示しているレイアウトに mod のブロックが無い場合を
// 挙げ、手順は使い方の節の名前で指す（#619）。案内は 1 行で、全画面のペインに接頭辞と並べても収まる表示幅にする（PR #620 のレビュー）。
// 元の誤りは errors.Is で引ける。ほかの誤りはそのまま返す。
//
// req: FR-316
func TestHerdrHintNoReply(t *testing.T) {
	base := fmt.Errorf("%w (split t1): no mod claimed the request in 10s", mux.ErrHerdrAppNoReply)
	got := herdrHint(base)
	if !errors.Is(got, mux.ErrHerdrAppNoReply) {
		t.Fatalf("herdrHint = %v, want ErrHerdrAppNoReply を包む", got)
	}
	msg := got.Error()
	for _, want := range []string{"herdr app に vi-imitation の mod が入っていないか", "表示中のレイアウトに mod のブロックが無いか", "herdr app が動いていません", "使い方の「herdr app に mod を入れる」", base.Error()} {
		if !strings.Contains(msg, want) {
			t.Errorf("herdrHint = %q, want %q を含む", msg, want)
		}
	}
	if strings.Contains(msg, "\n") {
		t.Errorf("herdrHint = %q, want 1 行", msg)
	}
	// 238 桁は、mod のテスト（mod_test.mjs）が全画面のペインとして使う桁である。前に付く接頭辞（pane/open の失敗の
	// 「ペインを開けないので、中央のポップアップに出します: 」）を足しても、案内の終わり（節の名前）まで収まること。
	const full, prefix = 238, "ペインを開けないので、中央のポップアップに出します: "
	if w := ui.StringWidth(prefix+herdrAppNoReplyHint, 0); w > full {
		t.Errorf("接頭辞と案内の表示幅 = %d, want %d 以下", w, full)
	}
	other := errors.New("other")
	if got := herdrHint(other); got == nil || got.Error() != other.Error() {
		t.Errorf("herdrHint(other) = %v, want そのまま", got)
	}
	if got := herdrHint(nil); got != nil {
		t.Errorf("herdrHint(nil) = %v, want nil", got)
	}
}

// 中央のポップアップを開いた編集の client がペインを知っていれば、server は Config.OpenPopup で部品の client を起動させる。
// ソケットで繋いだポップアップの部品の client（Hello の View）は、部品を開いた元の client に繋がり、部品の画面を受け取る。
// 部品の client で打ったキーは元の client の操作になり、<Esc> で部品を閉じると、部品の client は理由の無い終わりの知らせを受ける。
//
// req: FR-67
func TestServeComponentClient(t *testing.T) {
	views := make(chan uint64, 4)
	srv, err := New(editor.Config{OpenPopup: func(_ string, view uint64, _ string, _ editor.PopupOptions) error {
		views <- view
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Close(ctx)
	})
	sock := filepath.Join(privateDir(t), "s", SocketName)
	ln, err := Listen(sock)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- srv.Serve(context.Background(), ln, nil) }()
	c, err := protocol.Dial(sock)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	if err = c.Send(protocol.Hello{Kind: protocol.KindEdit, Width: 60, Height: 12, Pane: "%1"}); err != nil {
		t.Fatal(err)
	}
	waitScreen(t, c, "[No Name]")
	sendKeys(t, c, ":h K<CR>")
	var view uint64
	select {
	case view = <-views:
	case <-time.After(10 * time.Second):
		t.Fatal("OpenPopup was not called")
	}

	popup, err := protocol.Dial(sock)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = popup.Close() }()
	if err = popup.Send(protocol.Hello{Kind: protocol.KindPopup, Width: 50, Height: 10, View: view}); err != nil {
		t.Fatal(err)
	}
	d, scr := recvType[protocol.Draw](t, popup)
	if d.Screen.Grid.Width() != 50 || !strings.Contains(scr, "K") {
		t.Fatalf("popup screen (%d columns):\n%s", d.Screen.Grid.Width(), scr)
	}
	sendKeys(t, popup, "<Esc>")
	if ex, _ := recvType[protocol.Exit](t, popup); ex.Reason != "" {
		t.Errorf("popup client exit = %+v, want no reason", ex)
	}
	// 終わりの知らせの後も、部品の client が接続を閉じるまで、閉じる前に端末へ届いていたキーを受け、元の client で働かせる（#1143）。
	sendKeys(t, popup, "ilate<Esc>")
	waitScreen(t, c, "late")
	_ = popup.Close()
	// 閉じた後は、元の client で編集を続けられる。
	sendKeys(t, c, "aok<Esc>")
	waitScreen(t, c, "lateok")
	sendKeys(t, c, ":q!<CR>")
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Serve = %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Serve did not return")
	}
}
