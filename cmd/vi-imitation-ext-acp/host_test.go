package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/rpc"
)

const testTimeout = 10 * time.Second

// fakeAgent は、TestMain が testdata/fakeagent をビルドした実行ファイルのパスである。
var fakeAgent string

// extBinary は、TestMain がこの拡張機能をビルドした実行ファイルのパスである。拡張機能のプロセスを強制終了するテストで使う。
var extBinary string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "ext-acp-test-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fakeAgent = filepath.Join(dir, "fakeagent")
	out, err := exec.Command("go", "build", "-o", fakeAgent, "./testdata/fakeagent").CombinedOutput() //nolint:gosec // テスト用のエージェントを一時ディレクトリへビルドする
	if err != nil {
		fmt.Fprintf(os.Stderr, "build fakeagent: %v\n%s", err, out)
		_ = os.RemoveAll(dir)
		os.Exit(1)
	}
	extBinary = filepath.Join(dir, "vi-imitation-ext-acp")
	out, err = exec.Command("go", "build", "-o", extBinary, ".").CombinedOutput() //nolint:gosec // テストのために拡張機能を一時ディレクトリへビルドする
	if err != nil {
		fmt.Fprintf(os.Stderr, "build extension: %v\n%s", err, out)
		_ = os.RemoveAll(dir)
		os.Exit(1)
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

// hostBuffer は、本体の役が持つバッファである。
type hostBuffer struct {
	path string
	text string
	// eol は、本体の buffer.Buffer の HasTrailingNewline（読み込んだファイルが末尾の改行を持っていたか。Vim の 'endofline'）である。
	eol bool
	// fixEOL は、末尾の改行を補う設定（Vim の 'fixendofline'）である。開いたときの host.fixEOL を写す。
	fixEOL bool
	// noLines は、行の無いバッファ（無いファイルか空のファイルを開いた空のバッファ）かどうかである。書き出すと空のファイルになる。
	// 拡張機能へは、行の無いバッファの FinalNewline を false で送る（ext.BufferOpenParams の FinalNewline）。
	noLines bool
	version ext.Version
}

// finalNewline は、本体の buffer.Buffer の FinalNewline（書き出すときに改行を足すか）である。
func (b *hostBuffer) finalNewline() bool { return b.eol || b.fixEOL }

// sentFinalNewline は、拡張機能へ送る FinalNewline である。
func (b *hostBuffer) sentFinalNewline() bool { return b.finalNewline() && !b.noLines }

// hostPane は、本体の役が開いたペイン 1 つである。
type hostPane struct {
	view   ext.ViewID
	params ext.PaneOpenParams
	// text は、出力の中身（開いたときの中身と、書き足されたもの）である。
	text string
	// closed は、閉じたことを拡張機能が処理し終えた印である（closePane）。この後に届く view/append は誤りにする。
	closed bool
}

// host は、本体の役である。拡張機能の Server と io.Pipe でつなぎ、editor/open、buffer/edit、buffer/save、choice/ask、
// pane/open、editor/state、input/ask に答える。
// バッファの編集は、本体と同じく、適用したら buffer/change を送ってから応答する。
type host struct {
	t    *testing.T
	conn *rpc.Conn
	c    *client

	mu      sync.Mutex
	bufs    map[ext.BufferID]*hostBuffer
	nextBuf ext.BufferID
	// fixEOL は、これから開くバッファの末尾の改行を補う設定である。本体と同じく既定は有効で、
	// 無効にした本体（設定ファイルの項目は #9 の後）の役を試すときだけ false にする。
	fixEOL bool
	// panes は、開いた返答のペインである（開いた順。閉じたものも残す）。
	panes []*hostPane
	msgs  []ext.MessageShowParams
	opens []ext.EditorOpenParams
	edits []ext.BufferEditParams
	saves []ext.BufferSaveParams
	// state は、editor/state への応答である。Buffers は bufs から作る。
	state ext.EditorStateResult
	// stateHook は、editor/state に応答した直後に呼ぶ関数である。問い合わせてから読むまでの間の編集を試す。
	stateHook func()
	// called は、nil でなければ、exec が送る command/execute の params を書き換える。呼んだ所と editor/state の食い違いを試す。
	called func(*ext.CommandExecuteParams)
	// inputs は、届いた input/ask である。inputAnswers に積んだ応答で答える。
	inputs       chan ext.InputAskParams
	inputAnswers chan ext.InputAskResult
	// asked は、nil でなければ、届いた input/ask を inputs に積む代わりに受け、応答する時を決める。
	asked func(ext.InputAskParams, rpc.Replier)
	// asks は、届いた choice/ask である。answers に積んだ応答で答える。
	asks    chan ext.ChoiceAskParams
	answers chan ext.ChoiceAskResult
	// withdrawn は、本体の役が答える前に取り下げられた（ctx が取り消された）choice/ask の数を送る。
	withdrawn chan struct{}
}

// newHost は、settings で拡張機能を初期化した本体の役を返す。getenv を nil にすると環境変数は空とする。
func newHost(t *testing.T, s settings, getenv func(string) string) *host {
	t.Helper()
	c := newClient()
	if !testing.Verbose() {
		c.logger.SetOutput(io.Discard)
	}
	c.timeouts = timeouts{start: testTimeout, request: testTimeout, stopGrace: 500 * time.Millisecond, cancel: 300 * time.Millisecond}
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	c.getenv = getenv
	h := newHostState(t)
	h.c = c
	hostR, extW := io.Pipe()
	extR, hostW := io.Pipe()
	served := make(chan error, 1)
	go func() { served <- c.srv.Serve(context.Background(), extR, extW) }()
	h.conn = rpc.NewConn(hostR, hostW, rpc.HandlerFuncs{Notification: h.notification, Request: h.request})
	t.Cleanup(func() {
		c.stop()
		_ = h.conn.Close()
		select {
		case err := <-served:
			if err != nil {
				t.Errorf("Serve = %v, want nil", err)
			}
		case <-time.After(testTimeout):
			t.Error("Serve did not return after the host closed")
		}
	})
	h.initialize(s)
	return h
}

// newHostState は、接続の無い本体の役を作る。
func newHostState(t *testing.T) *host {
	return &host{
		t:    t,
		bufs: map[ext.BufferID]*hostBuffer{}, nextBuf: 100, fixEOL: true,
		asks: make(chan ext.ChoiceAskParams, 16), answers: make(chan ext.ChoiceAskResult, 16), withdrawn: make(chan struct{}, 16),
		inputs: make(chan ext.InputAskParams, 16), inputAnswers: make(chan ext.InputAskResult, 16),
	}
}

// initialize は、s を settings にして initialize を送る。
func (h *host) initialize(s settings) {
	h.t.Helper()
	raw, err := json.Marshal(s)
	if err != nil {
		h.t.Fatal(err)
	}
	var res ext.InitializeResult
	if err := h.conn.Call(h.ctx(), ext.MethodInitialize, ext.InitializeParams{APIVersion: ext.APIVersion, Settings: raw}, &res); err != nil {
		h.t.Fatalf("initialize: %v", err)
	}
}

func fakeSettings() settings { return settings{Agent: agentConfig{Command: fakeAgent}} }

func (h *host) ctx() context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
	h.t.Cleanup(cancel)
	return ctx
}

func decodeJSON[T any](t *testing.T, raw json.RawMessage) T {
	var v T
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Errorf("decode %T: %v", v, err)
	}
	return v
}

func (h *host) notification(_ context.Context, n *rpc.Notification) {
	h.mu.Lock()
	defer h.mu.Unlock()
	switch n.Method {
	case ext.MethodViewAppend:
		p := decodeJSON[ext.ViewAppendParams](h.t, n.Params)
		for _, pn := range h.panes {
			if pn.view == p.View {
				if pn.closed {
					h.t.Errorf("view/append to the closed view %d", p.View)
				}
				pn.text += p.Text
			}
		}
	case ext.MethodMessageShow:
		h.msgs = append(h.msgs, decodeJSON[ext.MessageShowParams](h.t, n.Params))
	}
}

// request は、拡張機能からのリクエストに答える。internal/rpc はハンドラーを読み取りの goroutine から呼ぶので、
// 利用者の応答を待つ choice/ask は別の goroutine で待つ。
func (h *host) request(ctx context.Context, req *rpc.Request, reply rpc.Replier) {
	switch req.Method {
	case ext.MethodEditorOpen:
		p := decodeJSON[ext.EditorOpenParams](h.t, req.Params)
		id, v, err := h.editorOpen(p)
		if err != nil {
			_ = reply(nil, &rpc.Error{Code: rpc.CodeInvalidParams, Message: err.Error()})
			return
		}
		_ = reply(ext.EditorOpenResult{Buffer: id, Version: v}, nil)
	case ext.MethodBufferEdit:
		p := decodeJSON[ext.BufferEditParams](h.t, req.Params)
		_ = reply(h.edit(p), nil)
	case ext.MethodBufferSave:
		p := decodeJSON[ext.BufferSaveParams](h.t, req.Params)
		res, err := h.save(p)
		if err != nil {
			_ = reply(nil, &rpc.Error{Code: rpc.CodeInvalidParams, Message: err.Error()})
			return
		}
		_ = reply(res, nil)
	case ext.MethodChoiceAsk:
		h.asks <- decodeJSON[ext.ChoiceAskParams](h.t, req.Params)
		go func() {
			select {
			case a := <-h.answers:
				_ = reply(a, nil)
			case <-ctx.Done():
				h.withdrawn <- struct{}{}
				_ = reply(nil, ctx.Err())
			}
		}()
	case ext.MethodInputAsk:
		p := decodeJSON[ext.InputAskParams](h.t, req.Params)
		if h.asked != nil {
			h.asked(p, reply)
			return
		}
		h.inputs <- p
		go func() {
			select {
			case a := <-h.inputAnswers:
				_ = reply(a, nil)
			case <-ctx.Done():
				_ = reply(nil, ctx.Err())
			}
		}()
	case ext.MethodPaneOpen:
		p := decodeJSON[ext.PaneOpenParams](h.t, req.Params)
		h.mu.Lock()
		pn := &hostPane{view: ext.ViewID(len(h.panes) + 1), params: p, text: p.Component.Text}
		h.panes = append(h.panes, pn)
		h.mu.Unlock()
		_ = reply(ext.PaneOpenResult{View: pn.view, Placement: ext.PaneSplit}, nil)
	case ext.MethodEditorState:
		h.mu.Lock()
		st, hook := h.state, h.stateHook
		h.stateHook = nil
		for id, b := range h.bufs {
			st.Buffers = append(st.Buffers, ext.BufferInfo{Buffer: id, Path: b.path, FileType: "go", Version: b.version, Modified: b.version > 1})
		}
		h.mu.Unlock()
		if hook != nil {
			hook()
		}
		_ = reply(st, nil)
	default:
		_ = reply(nil, &rpc.Error{Code: rpc.CodeMethodNotFound, Message: req.Method})
	}
}

// open は、バッファを開き、拡張機能へ buffer/open を送る。text は末尾の改行を含まない全文である。
func (h *host) open(id ext.BufferID, path, text string) {
	h.t.Helper()
	h.mu.Lock()
	h.bufs[id] = &hostBuffer{path: path, text: text, eol: true, fixEOL: h.fixEOL, version: 1}
	h.mu.Unlock()
	if err := h.conn.Notify(ext.MethodBufferOpen, ext.BufferOpenParams{Buffer: id, Path: path, Version: 1, Text: text}); err != nil {
		h.t.Fatalf("buffer/open: %v", err)
	}
}

// change は、利用者の編集の役として、バッファ id の全文を text にし、拡張機能へ buffer/change を送る。
func (h *host) change(id ext.BufferID, text string) {
	h.t.Helper()
	h.mu.Lock()
	b := h.bufs[id]
	edit := ext.Edit{Range: wholeRange(b.text), Text: text}
	from := b.version
	b.text = text
	b.version++
	to := b.version
	h.mu.Unlock()
	err := h.conn.Notify(ext.MethodBufferChange, ext.BufferChangeParams{Buffer: id, FromVersion: from, ToVersion: to, Edits: []ext.Edit{edit}})
	if err != nil {
		h.t.Fatalf("buffer/change: %v", err)
	}
}

func wholeRange(text string) ext.Range {
	lines := strings.Split(text, "\n")
	return ext.Range{End: ext.Position{Line: len(lines) - 1, Byte: len(lines[len(lines)-1])}}
}

// editorOpen は、本体の editor/open の役である。開いていないファイルは読み込み（無ければ空のバッファにし）、応答より先に buffer/open を送る。
func (h *host) editorOpen(p ext.EditorOpenParams) (ext.BufferID, ext.Version, error) {
	h.mu.Lock()
	h.opens = append(h.opens, p)
	for id, b := range h.bufs {
		if b.path == p.Path {
			h.mu.Unlock()
			return id, b.version, nil
		}
	}
	b := &hostBuffer{path: p.Path, eol: true, fixEOL: h.fixEOL, version: 1}
	data, err := os.ReadFile(p.Path)
	switch {
	case errors.Is(err, os.ErrNotExist) || (err == nil && len(data) == 0):
		// 本体と同じく、無いファイルと空のファイルは行の無いバッファにし、末尾の改行を付けない（ext.BufferOpenParams の FinalNewline）。
		b.noLines = true
	case err != nil:
		h.mu.Unlock()
		return 0, 0, err
	default:
		// 本体の buffer.New と同じく、末尾の改行の有無を記録する。
		// 末尾の改行を補う設定を無効にした本体の役（fixEOL が false）では、末尾の改行の無いファイルは FinalNewline が false のバッファになる。
		s := string(data)
		b.eol = strings.HasSuffix(s, "\n")
		b.text = strings.TrimSuffix(s, "\n")
	}
	h.nextBuf++
	id := h.nextBuf
	h.bufs[id] = b
	h.mu.Unlock()
	fn := b.sentFinalNewline()
	err = h.conn.Notify(ext.MethodBufferOpen, ext.BufferOpenParams{Buffer: id, Path: p.Path, Version: 1, Text: b.text, FinalNewline: &fn})
	return id, 1, err
}

// edit は、本体の buffer/edit の役である。BaseVersion が一致すれば適用し、応答より先に buffer/change を送る。
// 本体と同じく、Edits が空ならバージョン番号を進めず Applied を false で答え、
// 編集すると行の無いバッファでなくし、その後に noLines と endOfLine を反映する（internal/editor の applyLineState）。
// 拡張機能へ送る FinalNewline が変われば、buffer/open で送り直す。
func (h *host) edit(p ext.BufferEditParams) ext.BufferEditResult {
	h.mu.Lock()
	h.edits = append(h.edits, p)
	b := h.bufs[p.Buffer]
	if b == nil || b.version != p.Transaction.BaseVersion {
		var v ext.Version
		if b != nil {
			v = b.version
		}
		h.mu.Unlock()
		return ext.BufferEditResult{Applied: false, Version: v}
	}
	sent := b.sentFinalNewline()
	applied := len(p.Transaction.Edits) > 0
	from := b.version
	if applied {
		for _, e := range p.Transaction.Edits {
			start, end := offset(b.text, e.Range.Start), offset(b.text, e.Range.End)
			b.text = b.text[:start] + e.Text + b.text[end:]
		}
		b.version++
		b.noLines = false
	}
	if p.EndOfLine != nil {
		b.eol = *p.EndOfLine
	}
	if p.NoLines != nil {
		b.noLines = *p.NoLines && b.text == ""
	}
	text, path, to, fn := b.text, b.path, b.version, b.sentFinalNewline()
	h.mu.Unlock()
	if applied {
		_ = h.conn.Notify(ext.MethodBufferChange, ext.BufferChangeParams{Buffer: p.Buffer, FromVersion: from, ToVersion: to, Edits: p.Transaction.Edits})
	}
	if fn != sent {
		_ = h.conn.Notify(ext.MethodBufferOpen, ext.BufferOpenParams{Buffer: p.Buffer, Path: path, Version: to, Text: text, FinalNewline: &fn})
	}
	return ext.BufferEditResult{Applied: applied, Version: to}
}

// offset は、位置をテキストの先頭からのバイト数にする。
func offset(text string, p ext.Position) int {
	off := 0
	for range p.Line {
		off += strings.IndexByte(text[off:], '\n') + 1
	}
	return off + p.Byte
}

// save は、本体の buffer/save の役である。Version が一致すればファイルへ書き出す。
func (h *host) save(p ext.BufferSaveParams) (ext.BufferSaveResult, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.saves = append(h.saves, p)
	b := h.bufs[p.Buffer]
	if b == nil {
		return ext.BufferSaveResult{}, fmt.Errorf("unknown buffer %d", p.Buffer)
	}
	if p.Version != nil && *p.Version != b.version {
		return ext.BufferSaveResult{Saved: false, Version: b.version}, nil
	}
	data := b.text
	switch {
	case b.noLines:
		data = ""
	case b.finalNewline():
		data += "\n"
	}
	if err := os.WriteFile(b.path, []byte(data), 0o600); err != nil {
		return ext.BufferSaveResult{}, err
	}
	return ext.BufferSaveResult{Saved: true, Version: b.version}, nil
}

// exec は、コマンド id を args で実行する。バッファ 1 を開いていなければ開く。
func (h *host) exec(id string, args any) ext.CommandExecuteResult {
	h.t.Helper()
	h.mu.Lock()
	b, ok := h.bufs[1]
	h.mu.Unlock()
	if !ok {
		h.open(1, "", "")
		h.mu.Lock()
		b = h.bufs[1]
		h.mu.Unlock()
	}
	h.mu.Lock()
	p := ext.CommandExecuteParams{Buffer: 1, Version: b.version, ID: id, Cursor: h.state.Cursor}
	h.mu.Unlock()
	if id == cmdAsk {
		p.WindowToken = "window-1" // 宣言ファイルの opens に input を書いてある
	}
	if h.called != nil {
		h.called(&p)
	}
	if args != nil {
		raw, err := json.Marshal(args)
		if err != nil {
			h.t.Fatal(err)
		}
		p.Args = raw
	}
	var res ext.CommandExecuteResult
	if err := h.conn.Call(h.ctx(), ext.MethodCommandExecute, p, &res); err != nil {
		h.t.Fatalf("command/execute %s: %v", id, err)
	}
	return res
}

// prompt は、fakeagent の操作 o をプロンプトとして送り、受け付けられたことを確かめる。
func (h *host) prompt(o map[string]any) {
	h.t.Helper()
	text, err := json.Marshal(o)
	if err != nil {
		h.t.Fatal(err)
	}
	if res := h.exec(cmdPrompt, promptArgs{Text: string(text)}); !res.OK {
		h.t.Fatalf("%s %s: ok = false; messages = %v", cmdPrompt, text, h.messages())
	}
}

// outputText は、開いた順に並べた、ペインの出力の中身である。
func (h *host) outputText() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	var sb strings.Builder
	for _, p := range h.panes {
		sb.WriteString(p.text)
	}
	return sb.String()
}

// pane は、i 番目に開いたペインの写しを返す。開いていなければ、開くまで待つ。
func (h *host) pane(i int) hostPane {
	h.t.Helper()
	h.waitFor(func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		return len(h.panes) > i
	})
	h.mu.Lock()
	defer h.mu.Unlock()
	return *h.panes[i]
}

// paneCount は、これまでに開いたペインの数である。
func (h *host) paneCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.panes)
}

// closePane は、利用者が i 番目のペインを閉じた役をし、拡張機能が view/closed を処理するまで待つ。
//
// 拡張機能が view/closed を処理する前に送った view/append は、閉じた後に届きうる。誤りではなく、本体は捨てる
// （internal/editor の viewAppend）。誤りにするのは、処理した後に送ったものだけである（notification）。
// 2 つを分けるために、view/closed の後に ping を送り、応答が届いてから閉じた印を付ける。拡張機能は届いた順に処理し、
// 接続は送った順に届けるので、処理する前に送った view/append は、すべて ping の応答より先に届く。
//
// 開き終えたペイン（拡張機能が pane/open の応答を処理したもの）にだけ使う。開いている途中の view/closed は、ext/server が
// 溜めて後で処理する（holdView）ので、ping の応答が先に届く。
func (h *host) closePane(i int) {
	h.t.Helper()
	v := h.pane(i).view
	if err := h.conn.Notify(ext.MethodViewClosed, ext.ViewClosedParams{View: v}); err != nil {
		h.t.Fatal(err)
	}
	if err := h.conn.Call(h.ctx(), ext.MethodPing, ext.PingParams{}, nil); err != nil {
		h.t.Fatalf("ping: %v", err)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.panes[i].closed = true
}

// submit は、利用者が最初のペインの入力の行で text を送った役をする。
func (h *host) submit(text string) {
	h.t.Helper()
	if err := h.conn.Notify(ext.MethodViewSelect, ext.ViewSelectParams{View: h.pane(0).view, Item: text}); err != nil {
		h.t.Fatal(err)
	}
}

// selectRange は、バッファ 1 で範囲 rs を mode で選んだ状態にする。
func (h *host) selectRange(mode ext.Mode, rs ...ext.Range) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.state.Buffer, h.state.Mode, h.state.Selections = 1, mode, rs
	if len(rs) > 0 {
		h.state.Cursor = rs[0].Start
	}
}

// ask は、acp.ask を呼び、出た input/ask を返す。acp.ask は、番号札を付けた input/ask を送った後、答えを待たずに応答する。
func (h *host) ask() ext.InputAskParams {
	h.t.Helper()
	if res := h.exec(cmdAsk, nil); !res.OK {
		h.t.Fatalf("%s: ok = false; messages = %v", cmdAsk, h.messages())
	}
	select {
	case p := <-h.inputs:
		if p.WindowToken != "window-1" {
			h.t.Errorf("windowToken = %q", p.WindowToken)
		}
		return p
	default:
		h.t.Fatalf("input/ask had not arrived when %s was answered; messages = %v", cmdAsk, h.messages())
		return ext.InputAskParams{}
	}
}

// question は、選んだ範囲について、fakeagent の操作 o を質問として送る。
func (h *host) question(o map[string]any) {
	h.t.Helper()
	text, err := json.Marshal(o)
	if err != nil {
		h.t.Fatal(err)
	}
	h.ask()
	h.inputAnswers <- ext.InputAskResult{Value: string(text)}
}

func (h *host) messages() []ext.MessageShowParams {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]ext.MessageShowParams(nil), h.msgs...)
}

// waitOutput は、ペインの出力の中身が text を含むまで待ち、その時点の内容を返す。
func (h *host) waitOutput(text string) string {
	h.t.Helper()
	deadline := time.Now().Add(testTimeout)
	for time.Now().Before(deadline) {
		if out := h.outputText(); strings.Contains(out, text) {
			return out
		}
		time.Sleep(5 * time.Millisecond)
	}
	h.t.Fatalf("output %q did not arrive; output = %q", text, h.outputText())
	return ""
}

// waitFor は、cond が true を返すまで待つ。
func (h *host) waitFor(cond func() bool) {
	h.t.Helper()
	deadline := time.Now().Add(testTimeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	h.t.Fatal("the condition did not hold before the timeout")
}

// waitIdle は、処理中のプロンプトと質問と、質問の入力の待ちが無くなるまで待つ。
func (h *host) waitIdle() {
	h.t.Helper()
	h.waitFor(func() bool {
		h.c.mu.Lock()
		defer h.c.mu.Unlock()
		return h.c.work.turn == nil && h.c.question.turn == nil && h.c.asking == nil
	})
}

// waitMessage は、text を含む message/show が届くまで待つ。
func (h *host) waitMessage(text string) ext.MessageShowParams {
	h.t.Helper()
	deadline := time.Now().Add(testTimeout)
	for time.Now().Before(deadline) {
		for _, m := range h.messages() {
			if strings.Contains(m.Text, text) {
				return m
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	h.t.Fatalf("message/show %q did not arrive; seen = %v", text, h.messages())
	return ext.MessageShowParams{}
}

// waitAsk は、choice/ask が届くまで待つ。
func (h *host) waitAsk() ext.ChoiceAskParams {
	h.t.Helper()
	select {
	case p := <-h.asks:
		return p
	case <-time.After(testTimeout):
		h.t.Fatal("choice/ask did not arrive")
		return ext.ChoiceAskParams{}
	}
}

// bufferText は、本体の役が持つバッファ id の全文と版を返す。
func (h *host) bufferText(id ext.BufferID) (string, ext.Version) {
	h.mu.Lock()
	defer h.mu.Unlock()
	b := h.bufs[id]
	return b.text, b.version
}
