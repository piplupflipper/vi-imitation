package server

import (
	"errors"
	"os"
	"strconv"
	"sync"

	"github.com/piplupflipper/vi-imitation/internal/protocol"
)

// herdr app の :terminal.popup の中継（#517。FR-356。基本設計 1.3 の「任意のコマンドのポップアップ」）。
//
// herdr app の中で :terminal.popup を打った client が生の入力（protocol.FeatureRawInput）を扱えれば（editor が
// editor.PopupOptions.Relay を渡す）、runPopup は窓の端末で利用者のコマンドを直接動かさず、本体の実行ファイルを中継
// （RelayFlag <中継の ID> -connect <ソケット> -- <コマンド>）として起動する。中継は自分の pty でコマンドを動かし、
// このソケットに Hello（protocol.KindRelay）で繋ぐ。serveRelay は、中継の ID の Relay を呼んで、中継へ生の入力を送る関数を editor に渡す。

// RelayFlag は、中継を起動するときに本体の実行ファイルに渡すオプションの名前である（cmd/vi-imitation）。
const RelayFlag = "-popup-relay"

// relayQueueMax は、中継へまだ送っていない生の入力の上限（バイト数）である（仮）。超えたら、捨てずに、送り終えて下回るまで send を待たせる
// （PR #518 のレビューの推奨 3。捨てると貼り付けの途中で切れる）。send を呼ぶのは打った client の入力を読む goroutine なので、
// 待つ間はその client の入力だけが止まり、イベントループとほかの client は止まらない。
// 中のコマンドが入力を読まない間に、大きな貼り付けを繰り返しても、server のメモリを使い切らないためである。
var relayQueueMax = 8 << 20

// relayChunkMax は、1 件の protocol.RelayInput に載せるバイト数の上限である（仮。Hello の標準入力の塊と同じ 1 MiB）。
// 溜まった入力はこの大きさに分けて送る。
const relayChunkMax = 1 << 20

// relayCommand は、中継の ID id で argv を動かす中継のコマンドの引数を返す。ソケットで待ち受けていないか、本体の実行ファイルのパスを得られなければ誤りを返す。
func (s *Server) relayCommand(id uint64, argv []string) ([]string, error) {
	sock, _ := s.sock.Load().(string)
	if sock == "" {
		return nil, errors.New("server のソケットで待ち受けていない")
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	return append([]string{exe, RelayFlag, strconv.FormatUint(id, 10), "-connect", sock, "--"}, argv...), nil
}

// serveRelay は、中継の接続 conn を、Hello の View の中継を待つ editor.PopupOptions.Relay に繋ぐ（#517）。admit の goroutine で、
// 中継の接続が終わるまで動く。待つものが無ければ（窓のコマンドが先に終わった、知らない ID）理由の無い終わりの知らせで断る
// （中継はコマンドを動かし続け、窓を押せば窓の入力で操作できる）。
// 繋いだら、Relay を中継へ送る関数で呼び、中継の接続が切れたら（中のコマンドが終わった）nil で呼ぶ。server が終わるときは、
// 理由の無い終わりの知らせを送って閉じる。
//
// req: FR-356
func (s *Server) serveRelay(a *acceptor, conn protocol.ServerConn, h protocol.Hello) {
	v, ok := s.relays.LoadAndDelete(h.View)
	relayFn, _ := v.(func(func([]byte)))
	if !ok || relayFn == nil {
		s.log.Info("待つもののない中継を断った", "relay", h.View)
		s.reject(conn, "")
		return
	}
	s.trace("relay", "relay", h.View, "cols", h.Width, "rows", h.Height)
	out := newRelayOut(conn)
	out.onPanic = s.onPanic
	go out.run()
	relayFn(out.send)
	gone := make(chan struct{})
	go func() {
		defer close(gone)
		defer recoverPanic(s.onPanic)
		for {
			if _, err := conn.Recv(); err != nil {
				return // 中継は Hello の後に何も送らない。接続が切れるか、こちらが閉じるまで読む
			}
		}
	}()
	select {
	case <-gone:
	case <-a.done:
	}
	relayFn(nil)
	out.close()
	s.reject(conn, "")
	s.trace("relay_done", "relay", h.View)
}

// relayOut は、中継へ生の入力を送る置き場である。send はイベントループの外（editor の入力を読む goroutine）から呼ぶ。
// run が、溜まった入力を relayChunkMax ごとの protocol.RelayInput に分けて送る。
type relayOut struct {
	conn protocol.ServerConn
	// onPanic は、run の goroutine の panic で呼ぶ関数である（recoverPanic）。run の前に決める。
	onPanic func()
	mu      sync.Mutex
	// room は、置き場が空いたか、閉じたことを send に知らせる（mu で守る）。
	room *sync.Cond
	buf  []byte
	// closed は、close の後であることを表す。以後の send は捨てる。
	closed bool
	wake   chan struct{}
	done   chan struct{}
}

func newRelayOut(conn protocol.ServerConn) *relayOut {
	r := &relayOut{conn: conn, wake: make(chan struct{}, 1), done: make(chan struct{})}
	r.room = sync.NewCond(&r.mu)
	return r
}

// send は、b を送る置き場に足す。置き場が relayQueueMax 以上なら、run が送り出して下回るか、close されるまで待つ。
// b は捨てずに、まとめて足す（1 回の貼り付けを途中で切らない）。close の後は捨てる。
func (r *relayOut) send(b []byte) {
	r.mu.Lock()
	for !r.closed && len(r.buf) >= relayQueueMax {
		r.room.Wait()
	}
	if r.closed {
		r.mu.Unlock()
		return
	}
	r.buf = append(r.buf, b...)
	r.mu.Unlock()
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// close は、以後の send を捨て、待っている send を戻し、run を終わらせる。
func (r *relayOut) close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.closed {
		r.closed = true
		close(r.done)
		r.room.Broadcast()
	}
}

// run は、置き場の入力を中継へ送る。close か、送れなくなったら終わる（送れなくなったら close して、待っている send を戻す）。
func (r *relayOut) run() {
	defer r.close()
	defer recoverPanic(r.onPanic)
	for {
		select {
		case <-r.done:
			return
		case <-r.wake:
		}
		r.mu.Lock()
		b := r.buf
		r.buf = nil
		r.room.Broadcast()
		r.mu.Unlock()
		for len(b) > 0 {
			n := min(len(b), relayChunkMax)
			if err := r.conn.Send(protocol.RelayInput{Data: b[:n]}); err != nil {
				return
			}
			b = b[n:]
		}
	}
}
