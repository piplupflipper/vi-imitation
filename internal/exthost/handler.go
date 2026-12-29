package exthost

import (
	"context"
	"encoding/json"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/rpc"
)

// handler は、プロセス r の接続で、拡張機能から届いたリクエストと通知を受け取るハンドラーを作る。
// 読み取りの goroutine から呼ばれるので、Host.mu を短く持つだけで、イベントループを待たない。
func (h *Host) handler(e *extension, r *run) rpc.Handler {
	id := e.spec.Manifest.ID
	return rpc.HandlerFuncs{
		Request: func(ctx context.Context, req *rpc.Request, reply rpc.Replier) {
			if req.Method == ext.MethodEditorOpen {
				reply = h.closeWithheldBeforeReply(e, r, reply)
			}
			ev, rerr := requestEvent(ctx, id, req, reply)
			if rerr != nil {
				_ = reply(nil, rerr)
				return
			}
			h.mu.Lock()
			if r.shuttingDown {
				h.mu.Unlock()
				_ = reply(nil, &rpc.Error{Code: rpc.CodeInternalError, Message: req.Method + ": extension is shutting down"})
				return
			}
			err := h.pushLocked(ev, r)
			h.mu.Unlock()
			if err != nil {
				r.fail(err)
				_ = reply(nil, err)
			}
		},
		Notification: func(_ context.Context, n *rpc.Notification) {
			h.handleNotification(e, r, n)
		},
	}
}

func (h *Host) handleNotification(e *extension, r *run, n *rpc.Notification) {
	id := e.spec.Manifest.ID
	if n.Method == ext.MethodBufferResync {
		var p ext.BufferResyncParams
		if h.decode(id, n, &p) {
			h.resync(e, r, p)
		}
		return
	}
	ev := h.notificationEvent(id, n)
	if ev == nil {
		return
	}
	if appendEvent, ok := ev.(*ViewAppend); ok {
		h.mu.Lock()
		merged := h.mergeAppendLocked(appendEvent, r)
		h.mu.Unlock()
		if merged {
			return
		}
	}
	h.mu.Lock()
	err := h.pushLocked(ev, r)
	h.mu.Unlock()
	if err != nil {
		r.fail(err)
	}
}

// notificationEvent は、イベントループへ渡す通知の引数を読み込む。
// 未知の通知と不正な引数はログに残し、イベントを返さない。
func (h *Host) notificationEvent(id string, n *rpc.Notification) Event {
	decode := func(ev Event, params any) Event {
		if !h.decode(id, n, params) {
			return nil
		}
		return ev
	}
	switch n.Method {
	case ext.MethodDecorationSet:
		ev := &DecorationSet{Extension: id}
		return decode(ev, &ev.Params)
	case ext.MethodMessageShow:
		ev := &MessageShow{Extension: id}
		return decode(ev, &ev.Params)
	case ext.MethodDiagnosticSet:
		ev := &DiagnosticSet{Extension: id}
		return decode(ev, &ev.Params)
	case ext.MethodSignSet:
		ev := &SignSet{Extension: id}
		return decode(ev, &ev.Params)
	case ext.MethodPopupShow:
		ev := &PopupShow{Extension: id}
		return decode(ev, &ev.Params)
	case ext.MethodStatusLineSet:
		ev := &StatusLineSet{Extension: id}
		return decode(ev, &ev.Params)
	case ext.MethodProgressReport:
		ev := &ProgressReport{Extension: id}
		return decode(ev, &ev.Params)
	case ext.MethodBandSet:
		ev := &BandSet{Extension: id}
		return decode(ev, &ev.Params)
	case ext.MethodVirtualTextSet:
		ev := &VirtualTextSet{Extension: id}
		return decode(ev, &ev.Params)
	case ext.MethodGutterSet:
		ev := &GutterSet{Extension: id}
		return decode(ev, &ev.Params)
	case ext.MethodConcealSet:
		ev := &ConcealSet{Extension: id}
		return decode(ev, &ev.Params)
	case ext.MethodNoWrapSet:
		ev := &NoWrapSet{Extension: id}
		return decode(ev, &ev.Params)
	case ext.MethodFoldSet:
		ev := &FoldSet{Extension: id}
		return decode(ev, &ev.Params)
	case ext.MethodViewUpdate:
		ev := &ViewUpdate{Extension: id}
		return decode(ev, &ev.Params)
	case ext.MethodViewClose:
		ev := &ViewClose{Extension: id}
		return decode(ev, &ev.Params)
	case ext.MethodViewAppend:
		ev := &ViewAppend{Extension: id}
		return decode(ev, &ev.Params)
	default:
		h.log.Debug("unknown notification from extension", "extension", id, "method", n.Method)
		return nil
	}
}

// closeWithheldBeforeReply は、editor/open の応答の関数 reply を包み、
// 開いたバッファが拡張機能へ送っていないもの（不正な UTF-8 を含むもの、大きすぎるもの）なら、応答より先に要求した拡張機能へ buffer/close を送る。
//
// 拡張機能は、editor/open の応答を受け取った後に複製を待つ（ext/server の WaitBuffer）。
// 送っていないバッファの buffer/open は届かないので、代わりに buffer/close を同じ接続で先に送り、待ちを誤りで終わらせる（基本設計 5.3、6.7）。
// 拡張機能はそのバッファの複製を持っていないので、buffer/close で捨てるものは無い。
// 宣言ファイルの noBufferSync の拡張機能も、どのバッファの buffer/open も受け取らないので、同じく先に buffer/close を送る（#367）。
func (h *Host) closeWithheldBeforeReply(e *extension, r *run, reply rpc.Replier) rpc.Replier {
	return func(result any, err error) error {
		if res, ok := result.(ext.EditorOpenResult); ok && err == nil {
			h.mu.Lock()
			if d, open := h.docs[res.Buffer]; open && (d.withheld() || !e.syncsBuffers()) && e.run == r && e.state == StateRunning {
				h.notifyLocked(e.spec.Manifest.ID, r, ext.MethodBufferClose, ext.BufferCloseParams{Buffer: res.Buffer})
			}
			h.mu.Unlock()
		}
		return reply(result, err)
	}
}

// requestEvent は、拡張機能 id から届いたリクエストを、イベントループへ渡すイベントにする。
// ctx は、rpc のハンドラーに渡された ctx で、取り消しと接続の終了と応答で終わる。イベントの Done にする。
// 知らないメソッドか、読めない params なら、応答に使う誤りを返す。
func requestEvent(ctx context.Context, id string, req *rpc.Request, reply rpc.Replier) (Event, *rpc.Error) {
	ro := replyOnce{reply: reply, done: ctx.Done()}
	decode := func(ev Event, params any) (Event, *rpc.Error) {
		if err := decodeRequest(req, params); err != nil {
			return nil, err
		}
		return ev, nil
	}
	switch req.Method {
	case ext.MethodBufferEdit:
		ev := &EditRequest{Extension: id, reply: reply, done: ctx.Done()}
		return decode(ev, &ev.Params)
	case ext.MethodEditorState:
		ev := &EditorStateRequest{Extension: id, replyOnce: ro}
		return decode(ev, &ev.Params)
	case ext.MethodEditorOpen:
		ev := &EditorOpenRequest{Extension: id, replyOnce: ro}
		return decode(ev, &ev.Params)
	case ext.MethodBufferSave:
		ev := &BufferSaveRequest{Extension: id, replyOnce: ro}
		return decode(ev, &ev.Params)
	case ext.MethodDiagnosticList:
		ev := &DiagnosticListRequest{Extension: id, replyOnce: ro}
		return decode(ev, &ev.Params)
	case ext.MethodChoiceAsk:
		ev := &ChoiceAskRequest{Extension: id, replyOnce: ro}
		return decode(ev, &ev.Params)
	case ext.MethodInputAsk:
		ev := &InputAskRequest{Extension: id, replyOnce: ro}
		return decode(ev, &ev.Params)
	case ext.MethodPopupOpen:
		ev := &PopupOpenRequest{Extension: id, replyOnce: ro}
		return decode(ev, &ev.Params)
	case ext.MethodBufferCreate:
		ev := &BufferCreateRequest{Extension: id, replyOnce: ro}
		return decode(ev, &ev.Params)
	case ext.MethodBufferUpdate:
		ev := &BufferUpdateRequest{Extension: id, replyOnce: ro}
		return decode(ev, &ev.Params)
	case ext.MethodBufferDispose:
		ev := &BufferDisposeRequest{Extension: id, replyOnce: ro}
		return decode(ev, &ev.Params)
	case ext.MethodDiffStart:
		ev := &DiffStartRequest{Extension: id, replyOnce: ro}
		return decode(ev, &ev.Params)
	case ext.MethodPaneOpen:
		ev := &PaneOpenRequest{Extension: id, replyOnce: ro}
		return decode(ev, &ev.Params)
	case ext.MethodEditorList:
		ev := &EditorListRequest{Extension: id, replyOnce: ro}
		return decode(ev, &ev.Params)
	case ext.MethodEditorExecute:
		ev := &EditorExecuteRequest{Extension: id, replyOnce: ro}
		return decode(ev, &ev.Params)
	case ext.MethodOptionSet:
		ev := &OptionSetRequest{Extension: id, replyOnce: ro}
		return decode(ev, &ev.Params)
	case ext.MethodOptionGet:
		ev := &OptionGetRequest{Extension: id, replyOnce: ro}
		return decode(ev, &ev.Params)
	case ext.MethodRegisterSet:
		ev := &RegisterSetRequest{Extension: id, replyOnce: ro}
		return decode(ev, &ev.Params)
	case ext.MethodBreakpointEdit:
		ev := &BreakpointEditRequest{Extension: id, replyOnce: ro}
		return decode(ev, &ev.Params)
	case ext.MethodDebugStart:
		ev := &DebugStartRequest{Extension: id, replyOnce: ro}
		return decode(ev, &ev.Params)
	case ext.MethodPaneResize:
		ev := &PaneResizeRequest{Extension: id, replyOnce: ro}
		return decode(ev, &ev.Params)
	}
	return nil, &rpc.Error{Code: rpc.CodeMethodNotFound, Message: "method not found: " + req.Method}
}

// validateParams は、それぞれの引数の型が定める検査を行う。
func validateParams(v any) error {
	if p, ok := v.(interface{ Validate() error }); ok {
		return p.Validate()
	}
	return nil
}

// decodeRequest は、引数が省かれたときや null のときも、ゼロ値に対して検査を行う。
func decodeRequest(req *rpc.Request, v any) *rpc.Error {
	if len(req.Params) != 0 && string(req.Params) != "null" {
		if err := json.Unmarshal(req.Params, v); err != nil {
			return &rpc.Error{Code: rpc.CodeInvalidParams, Message: req.Method + ": " + err.Error()}
		}
	}
	if err := validateParams(v); err != nil {
		return &rpc.Error{Code: rpc.CodeInvalidParams, Message: req.Method + ": " + err.Error()}
	}
	return nil
}

// decode は、通知の params を v へ読み込む。読めない引数や検査での誤りを記録する。
func (h *Host) decode(id string, n *rpc.Notification, v any) bool {
	if err := json.Unmarshal(n.Params, v); err != nil {
		h.log.Warn("invalid notification params from extension", "extension", id, "method", n.Method, "error", err)
		return false
	}
	if err := validateParams(v); err != nil {
		h.log.Warn("invalid "+n.Method+" from extension", "extension", id, "error", err)
		return false
	}
	return true
}
