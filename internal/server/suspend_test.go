package server

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/protocol"
)

// server は、<C-z> を打った client が suspend を宣言していれば TerminalSuspend を送り、TerminalSuspended を受けて続ける。
// 返事が届くまでの間も、別の client は編集と終了ができる。宣言しない client には送らず、誤りにする。
//
// req: FR-453, FR-454
func TestServeSuspend(t *testing.T) {
	srv := newServer(t)
	sock := filepath.Join(privateDir(t), "s", SocketName)
	ln, err := Listen(sock)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- srv.Serve(context.Background(), ln, nil) }()
	dial := func(features ...string) protocol.ClientConn {
		t.Helper()
		c, err := protocol.Dial(sock)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
		if err := c.Send(protocol.Hello{Kind: protocol.KindEdit, Width: 80, Height: 10, Features: features}); err != nil {
			t.Fatal(err)
		}
		waitScreen(t, c, "NORMAL")
		return c
	}
	c, old := dial(protocol.FeatureSuspend), dial()

	sendKeys(t, c, "<C-z>")
	first, _ := recvType[protocol.TerminalSuspend](t, c)

	sendKeys(t, old, "iok<Esc>")
	waitScreen(t, old, "ok")
	sendKeys(t, old, "<C-z>")
	waitScreen(t, old, "扱えません")
	sendKeys(t, old, ":q!<CR>")
	if ex, _ := recvType[protocol.Exit](t, old); ex.Reason != "" {
		t.Errorf("止まっている間に終えた client = %+v", ex)
	}

	if err := c.Send(protocol.TerminalSuspended{ID: first.ID}); err != nil {
		t.Fatal(err)
	}
	sendKeys(t, c, ":suspend<CR>")
	second, _ := recvType[protocol.TerminalSuspend](t, c)
	if first.ID == 0 || second.ID == first.ID {
		t.Errorf("ID = %d、%d", first.ID, second.ID)
	}
	if err := c.Send(protocol.TerminalSuspended{ID: second.ID, Err: "シェルがありません"}); err != nil {
		t.Fatal(err)
	}
	waitScreen(t, c, "シェルがありません")
	sendKeys(t, c, ":q<CR>")
	recvType[protocol.Exit](t, c)
	if err := <-done; err != nil {
		t.Errorf("Serve = %v", err)
	}
}
