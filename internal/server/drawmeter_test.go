package server

import (
	"net"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/editor"
	"github.com/piplupflipper/vi-imitation/internal/protocol"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// waitFrames は、m が n 個の画面を数えるまで待ち、数を返す（数え直す）。
func waitFrames(t *testing.T, m *editor.DrawMeter, n int) (frames int, bytes int64, maxBytes int, unknown bool, keyMax time.Duration) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	var got struct {
		frames   int
		bytes    int64
		maxBytes int
		unknown  bool
		keyMax   time.Duration
	}
	for time.Now().Before(deadline) {
		f, b, mb, u, k := m.Take()
		got.frames += f
		got.bytes += b
		got.maxBytes = max(got.maxBytes, mb)
		got.unknown = got.unknown || u
		got.keyMax = max(got.keyMax, k)
		if got.frames >= n {
			return got.frames, got.bytes, got.maxBytes, got.unknown, got.keyMax
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("frames = %d, want %d", got.frames, n)
	return
}

// DrawMetered で置いた画面は、送り終えたら DrawMeter に数える。ソケットの接続では送ったメッセージの大きさを数え、
// キーを受けた時刻から送り終えるまでを測る。Draw で置いた画面は数えない（#491）。
func TestClientTermDrawMetered(t *testing.T) {
	sc, cc := net.Pipe()
	client := protocol.NewClientSocket(cc)
	ct := newClientTerm()
	ct.attach(1, protocol.NewServerSocket(sc), protocol.Hello{Kind: protocol.KindPopup, Width: 4, Height: 2})
	recv := make(chan int, 10)
	go func() {
		for {
			m, err := client.Recv()
			if err != nil {
				close(recv)
				return
			}
			if _, ok := m.(protocol.Draw); ok {
				recv <- 1
			}
		}
	}()
	m := &editor.DrawMeter{}
	keyAt := time.Now().Add(-50 * time.Millisecond)
	if err := ct.DrawMetered(ui.Screen{Grid: ui.NewGrid(4, 2)}, m, keyAt); err != nil {
		t.Fatal(err)
	}
	<-recv
	frames, bytes, maxBytes, unknown, keyMax := waitFrames(t, m, 1)
	if frames != 1 || bytes <= 0 || int64(maxBytes) != bytes || unknown || keyMax < 50*time.Millisecond {
		t.Errorf("meter = %d %d %d %v %v; want one frame with its size and a delay of 50 ms or more", frames, bytes, maxBytes, unknown, keyMax)
	}
	// Draw で置いた画面は数えない。
	if err := ct.Draw(ui.Screen{Grid: ui.NewGrid(4, 2)}); err != nil {
		t.Fatal(err)
	}
	<-recv
	if err := ct.DrawMetered(ui.Screen{Grid: ui.NewGrid(4, 2)}, m, time.Time{}); err != nil {
		t.Fatal(err)
	}
	<-recv
	if frames, _, _, _, keyMax := waitFrames(t, m, 1); frames != 1 || keyMax != 0 {
		t.Errorf("after Draw and a metered frame without a key: frames %d, keyMax %v", frames, keyMax)
	}
	_ = cc.Close()
	ct.finish("")
}

// 1 つのプロセスの中の接続（Pipe）は、送ったメッセージの大きさが分からない。
func TestClientTermDrawMeteredPipe(t *testing.T) {
	c, s := protocol.Pipe()
	ct := newClientTerm()
	ct.attach(1, s, protocol.Hello{Kind: protocol.KindEdit, Width: 4, Height: 2})
	go func() {
		for {
			if _, err := c.Recv(); err != nil {
				return
			}
		}
	}()
	m := &editor.DrawMeter{}
	if err := ct.DrawMetered(ui.Screen{Grid: ui.NewGrid(4, 2)}, m, time.Now()); err != nil {
		t.Fatal(err)
	}
	if frames, bytes, _, unknown, _ := waitFrames(t, m, 1); frames != 1 || bytes != 0 || !unknown {
		t.Errorf("frames %d, bytes %d, unknown %v; want one frame of an unknown size", frames, bytes, unknown)
	}
	_ = c.Close()
	ct.finish("")
}
