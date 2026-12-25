package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/rpc"
)

// この節は、デバッグアダプターとの DAP の送受信である。
//
// DAP のメッセージの区切りは、本体との JSON-RPC と同じ Content-Length ヘッダーの形式なので、
// 区切りの読み書きは internal/rpc の ReadMessage と WriteMessage を使う。
// 中身は JSON-RPC ではなく、DAP 独自の request、response、event の 3 種類で、
// どれも seq と type を持つ（DAP の仕様の Base Protocol の ProtocolMessage）。
// 仕様: https://microsoft.github.io/debug-adapter-protocol/specification

// maxDAPMessageSize は、デバッグアダプターから受け取る 1 件のメッセージの本文の上限である。
// 本体との接続の既定値（rpc.DefaultMaxMessageSize）に揃える。
const maxDAPMessageSize = rpc.DefaultMaxMessageSize

// reverseRequestEvent は、逆向きの request を、session の event の列へ積むときの名前の前置きである
// （後ろに request の command を付ける。DAP の event の名前と重ならない）。body は、その request の引数である。
const reverseRequestEvent = "$reverseRequest:"

// lateFailureEvent は、待っていない request への失敗の応答を onEvent へ渡すときの名前の前置きである（後ろに command を付ける）。
const lateFailureEvent = "$lateFailure:"

// failureEvent は、待っている request への失敗の応答を、call へ渡す前に onEvent へ知らせるときの名前の前置きである（後ろに command を付ける）。
// call の戻りと event の処理は別の goroutine なので、失敗の応答と event のどちらが先に届いたかは、読み取りの goroutine でしか分からない。
const failureEvent = "$failure:"

// errDAPClosed は、デバッグアダプターとの接続が終わっていることを表す。
var errDAPClosed = errors.New("dap: connection closed")

// dapMessage は、受け取った 1 件のメッセージである。type によって使う項目が違う。
type dapMessage struct {
	Seq  int    `json:"seq"`
	Type string `json:"type"`
	// Command は、request と response のコマンドの名前である。
	Command string `json:"command,omitempty"`
	// Arguments は、request の引数である。
	Arguments json.RawMessage `json:"arguments,omitempty"`
	// RequestSeq は、response が答える request の seq である。
	RequestSeq int `json:"request_seq,omitempty"`
	// Success は、response が成功かどうかである。
	Success bool `json:"success,omitempty"`
	// Message は、失敗の response の短い説明（"cancelled"、"notStopped" など）である。
	Message string `json:"message,omitempty"`
	// Body は、response と event の本体である。
	Body json.RawMessage `json:"body,omitempty"`
	// Event は、event の種類である。
	Event string `json:"event,omitempty"`
}

// dapRequest は、送る request である。
type dapRequest struct {
	Seq       int    `json:"seq"`
	Type      string `json:"type"`
	Command   string `json:"command"`
	Arguments any    `json:"arguments,omitempty"`
}

// dapResponse は、デバッグアダプターからの逆向きの request（runInTerminal など）へ送る response である。
type dapResponse struct {
	Seq        int    `json:"seq"`
	Type       string `json:"type"`
	RequestSeq int    `json:"request_seq"`
	Success    bool   `json:"success"`
	Command    string `json:"command"`
	Message    string `json:"message,omitempty"`
}

// dapError は、デバッグアダプターが success が false の response を返したことを表す。
type dapError struct {
	Command string
	// Message は、response の message である。
	Message string
	// Format は、body.error.format（仕様の ErrorResponse の Message）である。無ければ空。
	Format string
}

func (e *dapError) Error() string {
	text := e.Format
	if text == "" {
		text = e.Message
	}
	if text == "" {
		text = "request failed"
	}
	return fmt.Sprintf("dap: %s: %s", e.Command, text)
}

// dapConn は、デバッグアダプターとの 1 本の接続である。
//
// 読み取りは、newDAPConn が起動する 1 つの goroutine が行う。
// event は受け取った順に onEvent へ渡す。onEvent は読み取りの goroutine から呼ばれるので、
// その中で call の応答を待ってはならない（応答を読む goroutine が止まる）。
// 逆向きの request は onRequest へ渡し、onRequest が false を返したら（引き受けないなら）、
// 読み取りの goroutine が success を false にした response を返す（runInTerminal は作らない。FR-288）。
// 引き受けた request（startDebugging。FR-285）には、引き受けた側が後から respond で応答する。
//
// call は複数の goroutine から並行に呼んでよい。書き込みは mu で直列にする。
type dapConn struct {
	w         io.Writer
	closer    io.Closer
	onEvent   func(event string, body json.RawMessage)
	onRequest func(seq int, command string, args json.RawMessage) bool

	mu      sync.Mutex
	seq     int
	pending map[int]chan *dapMessage
	err     error
	done    chan struct{}
}

// newDAPConn は、r から読み、w へ書く接続を作り、読み取りを始める。
// closer は、close で閉じるもの（子プロセスの標準入力やソケット）で、nil でもよい。
// onRequest は nil でもよく、nil ならどの逆向きの request も断る。
func newDAPConn(r io.Reader, w io.Writer, closer io.Closer, onEvent func(string, json.RawMessage), onRequest func(int, string, json.RawMessage) bool) *dapConn {
	c := &dapConn{
		w:         w,
		closer:    closer,
		onEvent:   onEvent,
		onRequest: onRequest,
		pending:   make(map[int]chan *dapMessage),
		done:      make(chan struct{}),
	}
	go c.readLoop(bufio.NewReader(r))
	return c
}

// done を閉じた後は err を書き換えない。
func (c *dapConn) finish(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	select {
	case <-c.done:
		return
	default:
	}
	c.err = err
	close(c.done)
	for seq, ch := range c.pending {
		close(ch)
		delete(c.pending, seq)
	}
}

func (c *dapConn) readLoop(r *bufio.Reader) {
	for {
		body, err := rpc.ReadMessage(r, maxDAPMessageSize)
		if err != nil {
			c.finish(err)
			return
		}
		var m dapMessage
		if err := json.Unmarshal(body, &m); err != nil {
			c.finish(fmt.Errorf("dap: invalid message: %w", err))
			return
		}
		switch m.Type {
		case "response":
			c.mu.Lock()
			ch, ok := c.pending[m.RequestSeq]
			delete(c.pending, m.RequestSeq)
			c.mu.Unlock()
			if ok {
				if !m.Success && c.onEvent != nil {
					c.onEvent(failureEvent+m.Command, nil)
				}
				ch <- &m
			} else if !m.Success && c.onEvent != nil {
				// 待っていない request への失敗の応答（dlv 1.27.2 の restart は、成功の応答の後にビルドに失敗すると、
				// 同じ request_seq へ失敗の応答をもう 1 つ送る。service/dap/server.go の onRestartRequest）。
				// 黙って捨てずに、lateFailureEvent の名前で onEvent へ渡す。body は誤りの文（JSON の文字列）である。
				text, _ := json.Marshal(responseError(m.Command, &m).Error())
				c.onEvent(lateFailureEvent+m.Command, text)
			}
		case "event":
			if c.onEvent != nil {
				c.onEvent(m.Event, m.Body)
			}
		case "request":
			if c.onRequest == nil || !c.onRequest(m.Seq, m.Command, m.Arguments) {
				_ = c.respond(m.Seq, m.Command, errors.New("not supported by vi-imitation-ext-dap"))
			}
		default:
			// 知らない種類のメッセージは捨てる。
		}
	}
}

// respond は、seq の逆向きの request（command）へ応答する。err が nil なら success を true にし、そうでなければ err の文を message にする。
func (c *dapConn) respond(seq int, command string, err error) error {
	return c.write(func(s int) any {
		r := dapResponse{Seq: s, Type: "response", RequestSeq: seq, Success: err == nil, Command: command}
		if err != nil {
			r.Message = err.Error()
		}
		return r
	})
}

// write は、次の seq を振ってメッセージを書く。
func (c *dapConn) write(build func(seq int) any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.writeLocked(build)
}

func (c *dapConn) writeLocked(build func(seq int) any) error {
	select {
	case <-c.done:
		return errDAPClosed
	default:
	}
	c.seq++
	body, err := json.Marshal(build(c.seq))
	if err != nil {
		return err
	}
	return rpc.WriteMessage(c.w, body)
}

// call は、request を送り、response を待つ。
// 成功なら body を result へ読み込む（result が nil なら読まない）。
// 失敗の response なら *dapError を、接続が終わったら errDAPClosed を包んだ誤りを、ctx が終わったら ctx.Err() を返す。
func (c *dapConn) call(ctx context.Context, command string, args, result any) error {
	ch := make(chan *dapMessage, 1)
	seq := 0
	c.mu.Lock()
	err := c.writeLocked(func(s int) any {
		seq = s
		c.pending[s] = ch
		return dapRequest{Seq: s, Type: "request", Command: command, Arguments: args}
	})
	if err != nil {
		if seq != 0 {
			delete(c.pending, seq)
		}
		c.mu.Unlock()
		return fmt.Errorf("dap: send %s: %w", command, err)
	}
	c.mu.Unlock()

	select {
	case m, ok := <-ch:
		if !ok {
			return fmt.Errorf("dap: %s: %w", command, errDAPClosed)
		}
		if !m.Success {
			return responseError(command, m)
		}
		if result == nil || len(m.Body) == 0 {
			return nil
		}
		if err := json.Unmarshal(m.Body, result); err != nil {
			return fmt.Errorf("dap: %s: invalid body: %w", command, err)
		}
		return nil
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, seq)
		c.mu.Unlock()
		return ctx.Err()
	}
}

// responseError は、失敗の response m を、command の *dapError にする。body.error.format があれば、それを誤りの文に使う。
func responseError(command string, m *dapMessage) *dapError {
	e := &dapError{Command: command, Message: m.Message}
	var body struct {
		Error *struct {
			Format string `json:"format"`
		} `json:"error"`
	}
	if json.Unmarshal(m.Body, &body) == nil && body.Error != nil {
		e.Format = body.Error.Format
	}
	return e
}

// close は、接続を閉じる。読み取りの goroutine は、相手の終了か読み取りの誤りで終わる。
// 書き込みが相手の読み取りを待って mu を持ったまま止まっていることがあるので、先に closer を閉じて書き込みを終わらせる。
func (c *dapConn) close() {
	if c.closer != nil {
		_ = c.closer.Close()
	}
	c.finish(errDAPClosed)
}

// closeAfterEOF は、相手のプロセスが終わった接続を、届いているメッセージを読み終えてから閉じる（#781）。
// すぐに close を呼ぶと、相手が終わる直前に書いた、まだ読んでいないメッセージ（最後の output、exited、terminated、disconnect の応答）を失う。
// 書き込み口を持つプロセスがほかに無ければ、読み取りはすぐ終わり（EOF）に着く。相手の子孫が書き込み口を引き継いで開いたままにしていると
// 終わりに着かないので、grace で打ち切って閉じる。戻るまで待つので、別の goroutine で呼ぶ。
func (c *dapConn) closeAfterEOF(grace time.Duration) {
	t := time.NewTimer(grace)
	defer t.Stop()
	select {
	case <-c.done:
	case <-t.C:
	}
	c.close()
}

// doneCh は、接続が終わると閉じる。
func (c *dapConn) doneCh() <-chan struct{} { return c.done }
