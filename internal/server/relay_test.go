package server

import (
	"fmt"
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

	input := "a\x1b\x03\x1b[A\x1b[200~p\nq\x1b[201~"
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

// 中継へ送る置き場は、上限を超えても入力を捨てずに、送り終えるまで send を待たせ、relayChunkMax ごとに分けて送る。
// close の後の send は待たずに戻る（PR #518 のレビューの推奨 3）。
//
// req: FR-356
func TestRelayOutKeepsAll(t *testing.T) {
	old := relayQueueMax
	relayQueueMax = 1000
	t.Cleanup(func() { relayQueueMax = old })
	c, s := protocol.Pipe()
	out := newRelayOut(s)
	go out.run()
	want := strings.Repeat("0123456789", 300) // 3000 バイトを、100 バイトずつ送る
	sent := make(chan struct{})
	go func() {
		defer close(sent)
		for i := 0; i < len(want); i += 100 {
			out.send([]byte(want[i : i+100]))
		}
	}()
	// 直しが壊れて送り手か受け手が止まっても、数秒で落とす（PR #518 の再レビューの推奨 2）。受け手を別の goroutine で動かし、
	// 期限を過ぎたら接続を閉じて Recv を戻す。
	var got strings.Builder
	received := make(chan error, 1)
	go func() {
		for got.Len() < len(want) {
			m, err := c.Recv()
			if err != nil {
				received <- err
				return
			}
			in, ok := m.(protocol.RelayInput)
			if !ok || len(in.Data) > relayChunkMax {
				received <- fmt.Errorf("届いたメッセージ = %T（%d バイト）", m, len(in.Data))
				return
			}
			got.Write(in.Data)
			time.Sleep(time.Millisecond) // 読むのを遅らせ、置き場を上限まで溜めさせる
		}
		received <- nil
	}()
	deadline := time.After(5 * time.Second)
	select {
	case err := <-received:
		if err != nil {
			t.Fatal(err)
		}
	case <-deadline:
		_ = c.Close()
		out.close()
		t.Fatal("5 秒のうちに送った入力が届き終わらない")
	}
	select {
	case <-sent:
	case <-deadline:
		out.close()
		t.Fatal("5 秒のうちに send が戻らない")
	}
	if got.String() != want {
		t.Errorf("届いた入力が送ったものと違う（%d バイト）", got.Len())
	}
	out.close()
	done := make(chan struct{})
	go func() {
		out.send([]byte("x"))
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("close の後の send が戻らない")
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
