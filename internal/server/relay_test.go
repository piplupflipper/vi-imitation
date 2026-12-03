package server

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/protocol"
)

// screensModes は、c に届いた画面を文字列にして送るチャネル（screens と同じ）を返し、届いた protocol.InputMode の Raw を modes へ送る。
func screensModes(modes chan<- bool) func(protocol.ClientConn) <-chan string {
	return func(c protocol.ClientConn) <-chan string {
		out := make(chan string, 64)
		go func() {
			defer close(out)
			for {
				m, err := c.Recv()
				if err != nil {
					return
				}
				switch m := m.(type) {
				case protocol.Draw:
					select {
					case out <- m.Screen.Grid.String():
					default:
					}
				case protocol.InputMode:
					modes <- m.Raw
				}
			}
		}()
		return out
	}
}

// waitMode は、InputMode が want で届くまで待つ。
func waitMode(t *testing.T, modes <-chan bool, want bool) {
	t.Helper()
	select {
	case got := <-modes:
		if got != want {
			t.Fatalf("InputMode の Raw = %v, want %v", got, want)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("InputMode（Raw %v）が届かない", want)
	}
}

// herdr app の中で、生の入力（protocol.FeatureRawInput）を宣言した client が :terminal.popup を打つと、server は窓の端末で中継
// （RelayFlag <中継の ID> -connect <ソケット> -- <コマンド>）を起動させる（#517）。0 でない終了コードで窓を残すのは中継が行うので、
// sh のスクリプトでは包まない。環境変数（HC_TERMINAL_ID、VI_IMITATION_IN_POPUP）は今までどおり中継に渡し、中継がコマンドに引き継ぐ。
// 中継が繋いだら、client に生の入力を頼み（InputMode の Raw）、client が送った生の入力（<Esc>、<C-c>、矢印、貼り付けの括弧付きの入力）を
// そのまま中継へ送る。窓のコマンドが終わったら、client に解読に戻すよう頼み、client のキーをまた編集に使う。
//
// req: FR-356
func TestTerminalPopupHerdrAppRelay(t *testing.T) {
	hc := inHerdrApp(t)
	t.Setenv("SHELL", "/bin/sh")
	w := newFakeWindows(t, hc)
	hc.ServeMod(t, w.handle)
	modes := make(chan bool, 16)
	c, ch, srv, dir := startHerdrAppServerWith(t, []string{protocol.FeatureRawInput}, screensModes(modes))
	waitPopupReady(t, srv)

	input := "a\x1b\x03\x1b[A\x1b[200~p\nq\x1b[201~\x1b[<0;3;4M"
	sendKeys(t, c, ":terminal.popup head -c "+strconv.Itoa(len(input))+" > out.txt; echo $HC_TERMINAL_ID $VI_IMITATION_IN_POPUP > env.txt; exit 3<CR>")
	req := w.waitPopups(t, 1)[0]
	if !slices.Contains(req.Argv, RelayFlag) || strings.Contains(strings.Join(req.Argv, " "), "dd bs=1 count=1") {
		t.Errorf("argv = %q, want 中継で、sh のスクリプトで包まない", req.Argv)
	}
	waitMode(t, modes, true)
	if err := c.Send(protocol.Event{Raw: input}); err != nil {
		t.Fatal(err)
	}
	w.waitClosed(t, 1)
	if b, err := os.ReadFile(filepath.Join(dir, "out.txt")); err != nil || string(b) != input {
		t.Errorf("窓のコマンドが読んだ入力 = %q, %v; want %q", b, err, input)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "env.txt")); err != nil || strings.TrimSpace(string(b)) != "t7 1" {
		t.Errorf("窓のコマンドの環境変数 = %q, %v; want t7 1", b, err)
	}
	w.mu.Lock()
	codes := slices.Clone(w.relayCodes)
	w.mu.Unlock()
	if !slices.Equal(codes, []int{3}) {
		t.Errorf("中継の中のコマンドの終了コード = %v, want [3]", codes)
	}
	waitMode(t, modes, false)
	sendKeys(t, c, "x:w<CR>")
	waitScreenText(t, ch, "書き込みました")
	if b, err := os.ReadFile(filepath.Join(dir, "a.txt")); err != nil || string(b) != "ne\ntwo\n" {
		t.Errorf("a.txt = %q, %v, want 窓が閉じた後の x だけが効いた ne\\ntwo\\n", b, err)
	}

	// 中継が server に繋げなくても、コマンドは窓で動く。client に生の入力は頼まない。
	time.Sleep(time.Second)
	w.mu.Lock()
	w.relayNoConnect = true
	w.mu.Unlock()
	sendKeys(t, c, ":terminal.popup echo ok > out2.txt<CR>")
	w.waitPopups(t, 2)
	w.waitClosed(t, 2)
	if b, err := os.ReadFile(filepath.Join(dir, "out2.txt")); err != nil || strings.TrimSpace(string(b)) != "ok" {
		t.Errorf("繋がない中継のコマンドの出力 = %q, %v; want ok", b, err)
	}
	select {
	case m := <-modes:
		t.Errorf("中継が繋いでいないのに InputMode（Raw %v）を送った", m)
	case <-time.After(500 * time.Millisecond):
	}
}

// 待つもののない中継の ID で繋いだ中継は、理由の無い終わりの知らせで断る（中継はコマンドを動かし続ける）。
//
// req: FR-356
func TestServeRelayUnknown(t *testing.T) {
	_, _, srv, _ := startHerdrAppServerAt(t)
	sock, _ := srv.sock.Load().(string)
	c, err := protocol.Dial(sock)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	if err = c.Send(protocol.Hello{Kind: protocol.KindRelay, View: 999, Width: 80, Height: 24}); err != nil {
		t.Fatal(err)
	}
	m, err := c.Recv()
	if err != nil {
		t.Fatalf("Recv: %v", err)
	}
	if x, ok := m.(protocol.Exit); !ok || x.Reason != "" {
		t.Errorf("届いたメッセージ = %+v, want 理由の無い終わりの知らせ", m)
	}
}
