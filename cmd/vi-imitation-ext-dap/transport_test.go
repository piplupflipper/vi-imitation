package main

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// この節は、つなぎ方の種類ごとの型（adapterLink）を、session と debugger を作らずに試すテストである。

// checkStream は、st へ書いたものが peer に届き、peer が書いたものを st から読めることを確かめる。
func checkStream(t *testing.T, st adapterStream, peer io.ReadWriter) {
	t.Helper()
	pass := func(name string, w io.Writer, r io.Reader) {
		t.Helper()
		if _, err := io.WriteString(w, "ping"); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
		buf := make([]byte, 4)
		if _, err := io.ReadFull(r, buf); err != nil || string(buf) != "ping" {
			t.Fatalf("read %s = %q, %v", name, buf, err)
		}
	}
	pass("to the adapter", st.w, peer)
	pass("from the adapter", peer, st.r)
}

// TestStdioLink は、stdioLink が、子プロセスの標準入出力の口をそのまま接続にし、閉じると両方の口を閉じることを確かめる。
func TestStdioLink(t *testing.T) {
	inR, inW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer inR.Close() //nolint:errcheck // テストの終わりに閉じるだけ
	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer outW.Close() //nolint:errcheck // テストの終わりに閉じるだけ
	var l adapterLink = &stdioLink{stdinW: inW, stdoutR: outR}
	st, err := l.open(testTimeout)
	if err != nil {
		t.Fatal(err)
	}
	checkStream(t, st, struct {
		io.Reader
		io.Writer
	}{inR, outW})
	// ソケットを持たないので、closeSocket は接続を閉じない。
	l.closeSocket()
	if _, err := io.WriteString(st.w, "x"); err != nil {
		t.Errorf("write after closeSocket: %v", err)
	}
	if err := st.closer.Close(); err != nil {
		t.Errorf("close: %v", err)
	}
	for name, f := range map[string]*os.File{"stdin": inW, "stdout": outR} {
		if err := f.Close(); !errors.Is(err, os.ErrClosed) {
			t.Errorf("%s: second close = %v, want os.ErrClosed (closed by the closer)", name, err)
		}
	}
}

// newClientSocketLink は、一時のディレクトリのソケットで待ち受ける clientSocketLink と、ソケットのパスを返す。
func newClientSocketLink(t *testing.T) (*clientSocketLink, string) {
	t.Helper()
	dir, err := os.MkdirTemp("", "vi-imitation-ext-dap-test-")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "dap.sock")
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		_ = os.RemoveAll(dir)
		t.Fatal(err)
	}
	l := &clientSocketLink{ln: ln, sockDir: dir}
	t.Cleanup(l.closeSocket)
	return l, path
}

// waitingInAccept は、TestClientSocketLink が起動した goroutine が、clientSocketLink.open の Accept の中で接続を待っている
// （入出力待ちで止まっている）かを、すべての goroutine のスタックから調べて返す。
func waitingInAccept() bool {
	buf := make([]byte, 1<<20)
	for s := range strings.SplitSeq(string(buf[:runtime.Stack(buf, true)]), "\n\n") {
		header, frames, _ := strings.Cut(s, "\n")
		if strings.Contains(header, "[IO wait") && strings.Contains(frames, "net.(*UnixListener).Accept(") &&
			strings.Contains(frames, ".(*clientSocketLink).open(") && strings.Contains(frames, ".TestClientSocketLink.") {
			return true
		}
	}
	return false
}

// TestClientSocketLink は、clientSocketLink が、アダプターからの接続を期限まで待ち、受け付けても受け付けなくても、待ち受けるソケットを
// 閉じて置いたディレクトリを消すことと、待っている間の closeSocket が待ちを終わらせることを確かめる。
func TestClientSocketLink(t *testing.T) {
	sockGone := func(t *testing.T, l *clientSocketLink) {
		t.Helper()
		if _, err := os.Stat(l.sockDir); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the socket dir remains: %v", err)
		}
	}
	t.Run("accept", func(t *testing.T) {
		l, path := newClientSocketLink(t)
		peer, err := net.Dial("unix", path)
		if err != nil {
			t.Fatal(err)
		}
		defer peer.Close() //nolint:errcheck // テストの終わりに閉じるだけ
		st, err := l.open(testTimeout)
		if err != nil {
			t.Fatal(err)
		}
		defer st.closer.Close() //nolint:errcheck // テストの終わりに閉じるだけ
		sockGone(t, l)
		// 受け付けた後に何回呼んでも、受け付けた接続は閉じない。
		l.closeSocket()
		l.closeSocket()
		checkStream(t, st, peer)
	})
	t.Run("timeout", func(t *testing.T) {
		l, _ := newClientSocketLink(t)
		_, err := l.open(10 * time.Millisecond)
		if !errors.Is(err, os.ErrDeadlineExceeded) || !strings.HasPrefix(err.Error(), "accept connection from adapter: ") {
			t.Errorf("open = %v, want the deadline error of the accept", err)
		}
		sockGone(t, l)
	})
	t.Run("closeWhileWaiting", func(t *testing.T) {
		l, _ := newClientSocketLink(t)
		done := make(chan error, 1)
		go func() {
			_, err := l.open(testTimeout)
			done <- err
		}()
		for deadline := time.Now().Add(testTimeout); !waitingInAccept(); runtime.Gosched() {
			if time.Now().After(deadline) {
				t.Fatal("open did not start waiting for a connection")
			}
		}
		l.closeSocket()
		select {
		case err := <-done:
			if !errors.Is(err, net.ErrClosed) || !strings.HasPrefix(err.Error(), "accept connection from adapter: ") {
				t.Errorf("open = %v, want net.ErrClosed from the accept", err)
			}
		case <-time.After(testTimeout):
			t.Fatal("open did not return after closeSocket")
		}
		sockGone(t, l)
	})
}

// TestServerPortLink は、serverPortLink が、アダプターが待ち受けるまで間を置いて接続を試し直すこと、アダプターが待ち受ける前に終わったら
// adapterExitedError を返すこと、期限と取り消しで戻ること、closeSocket で接続を閉じないことを確かめる。
func TestServerPortLink(t *testing.T) {
	refused := errors.New("refused")
	// link は、待ち受けている ln へ繋ぐ serverPortLink を返す。接続を試すたびに、何回目か（1 から）を渡して before を呼び、
	// 誤りが返れば、繋がずにその誤りにする。
	link := func(ctx context.Context, t *testing.T, exited <-chan struct{}, before func(n int) error) (l *serverPortLink, ln net.Listener) {
		t.Helper()
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = ln.Close() })
		l = newServerPortLink(ctx, &endpoint{host: "127.0.0.1", port: ln.Addr().(*net.TCPAddr).Port}, exited)
		dialTCP, n := l.dialTCP, 0
		l.dialTCP = func(ctx context.Context, addr string) (net.Conn, error) {
			if n++; n > 100 {
				t.Fatal("open keeps retrying")
			}
			if err := before(n); err != nil {
				return nil, err
			}
			return dialTCP(ctx, addr)
		}
		return l, ln
	}
	// checkOpen は、l.open が ln への接続を返し、closeSocket がその接続を閉じないことを確かめる。
	checkOpen := func(t *testing.T, l *serverPortLink, ln net.Listener) {
		t.Helper()
		st, err := l.open(testTimeout)
		if err != nil {
			t.Fatal(err)
		}
		defer st.closer.Close() //nolint:errcheck // テストの終わりに閉じるだけ
		peer, err := ln.Accept()
		if err != nil {
			t.Fatal(err)
		}
		defer peer.Close() //nolint:errcheck // テストの終わりに閉じるだけ
		l.closeSocket()
		checkStream(t, st, peer)
	}
	t.Run("connect", func(t *testing.T) {
		// アダプターの終わりは、接続に失敗した後にだけ見る。
		exited := make(chan struct{})
		close(exited)
		l, ln := link(t.Context(), t, exited, func(int) error { return nil })
		checkOpen(t, l, ln)
	})
	t.Run("retry", func(t *testing.T) {
		var tried []time.Time
		l, ln := link(t.Context(), t, nil, func(n int) error {
			tried = append(tried, time.Now())
			if n < 3 {
				return refused
			}
			return nil
		})
		checkOpen(t, l, ln)
		if len(tried) != 3 {
			t.Fatalf("open tried %d times, want 3", len(tried))
		}
		for i := 1; i < len(tried); i++ {
			if d := tried[i].Sub(tried[i-1]); d < dialRetryInterval {
				t.Errorf("attempt %d came %v after the previous one, want at least %v", i+1, d, dialRetryInterval)
			}
		}
	})
	t.Run("exited", func(t *testing.T) {
		exited := make(chan struct{})
		l, _ := link(t.Context(), t, exited, func(n int) error {
			if n == 2 {
				close(exited)
			}
			return refused
		})
		_, err := l.open(testTimeout)
		if e, ok := errors.AsType[adapterExitedError](err); !ok || e.dial != *l.dial || err.Error() != "adapter exited before listening on "+l.dial.String() {
			t.Errorf("open = %v, want adapterExitedError with %s", err, l.dial)
		}
	})
	t.Run("timeout", func(t *testing.T) {
		l, _ := link(t.Context(), t, nil, func(int) error { return refused })
		_, err := l.open(10 * time.Millisecond)
		if !errors.Is(err, refused) || !strings.HasPrefix(err.Error(), "connect to adapter "+l.dial.String()+": ") {
			t.Errorf("open = %v, want the error of the last attempt with the address", err)
		}
	})
	t.Run("cancel", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		// 2 回目を試す前に取り消す。待ち受けているポートなので、取り消しが届かなければ繋がる。
		l, _ := link(ctx, t, nil, func(n int) error {
			if n == 1 {
				return refused
			}
			cancel()
			return nil
		})
		_, err := l.open(testTimeout)
		if !errors.Is(err, context.Canceled) || !strings.HasPrefix(err.Error(), "connect to adapter "+l.dial.String()+": ") {
			t.Errorf("open = %v, want the cancellation with the address", err)
		}
	})
}
