package server_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/ext/server"
	"github.com/piplupflipper/vi-imitation/internal/rpc"
)

// completion/request は、登録したハンドラーへ、params の版の写しと一緒に届き、その結果を応答する。
// 登録していないとき、写しの版が違うとき、写しが無いときは、ハンドラーを呼ばずに OK が false の結果を応答する。
func TestCompletion(t *testing.T) {
	s := server.New()
	var calls int
	s.Completion(func(_ context.Context, b *server.Buffer, p *ext.CompletionRequestParams) (ext.CompletionRequestResult, error) {
		calls++
		line := b.Line(p.Position.Line)
		if p.Trigger.Kind == ext.CompletionTriggerCharacter && p.Trigger.Character == "!" {
			return ext.CompletionRequestResult{}, errors.New("boom")
		}
		return ext.CompletionRequestResult{OK: true, Incomplete: true, Items: []ext.CompletionItem{
			{ID: "1", Label: line[:p.Position.Byte] + "x", Start: 0, End: p.Position.Byte, Kind: string(p.Trigger.Kind)},
		}}, nil
	})
	h := start(t, s)
	h.notify(t, ext.MethodBufferOpen, ext.BufferOpenParams{Buffer: 1, Version: 4, Text: "abc\nfmt.Pr"})

	var res ext.CompletionRequestResult
	p := ext.CompletionRequestParams{
		Buffer: 1, Version: 4, Position: ext.Position{Line: 1, Byte: 6}, Seq: 1,
		Trigger: ext.CompletionTrigger{Kind: ext.CompletionInvoked},
	}
	if err := h.call(t, ext.MethodCompletionRequest, p, &res); err != nil {
		t.Fatal(err)
	}
	want := ext.CompletionRequestResult{OK: true, Incomplete: true, Items: []ext.CompletionItem{{ID: "1", Label: "fmt.Prx", Start: 0, End: 6, Kind: "invoked"}}}
	if !reflect.DeepEqual(res, want) {
		t.Errorf("result = %+v, want %+v", res, want)
	}

	for _, tt := range []struct {
		name string
		p    ext.CompletionRequestParams
	}{
		{"版が違う", ext.CompletionRequestParams{Buffer: 1, Version: 3, Seq: 2}},
		{"写しが無い", ext.CompletionRequestParams{Buffer: 9, Version: 4, Seq: 3}},
	} {
		res := ext.CompletionRequestResult{OK: true}
		if err := h.call(t, ext.MethodCompletionRequest, tt.p, &res); err != nil {
			t.Fatalf("%s: %v", tt.name, err)
		}
		if res.OK || len(res.Items) > 0 {
			t.Errorf("%s: result = %+v, want OK false", tt.name, res)
		}
	}
	if calls != 1 {
		t.Errorf("handler called %d times, want 1", calls)
	}
	p.Trigger = ext.CompletionTrigger{Kind: ext.CompletionTriggerCharacter, Character: "!"}
	if err := h.call(t, ext.MethodCompletionRequest, p, nil); err == nil {
		t.Error("err = nil, want the handler's error")
	}
}

// ハンドラーを登録していなければ、3 つのリクエストのどれにも OK が false の結果を応答する（誤りにしない）。
func TestCompletionNotRegistered(t *testing.T) {
	h := start(t, server.New())
	h.notify(t, ext.MethodBufferOpen, ext.BufferOpenParams{Buffer: 1, Version: 1, Text: "a"})
	for _, tt := range []struct {
		method string
		params any
		result interface{ ok() bool }
	}{
		{ext.MethodCompletionRequest, ext.CompletionRequestParams{Buffer: 1, Version: 1, Seq: 1}, &completionResult{OK: true}},
		{ext.MethodCompletionResolve, ext.CompletionResolveParams{Buffer: 1, Version: 1, Seq: 1, ID: "a"}, &resolveResult{OK: true}},
		{ext.MethodSignatureHelpRequest, ext.SignatureHelpParams{Buffer: 1, Version: 1, Seq: 1}, &signatureResult{OK: true}},
	} {
		if err := h.call(t, tt.method, tt.params, tt.result); err != nil {
			t.Fatalf("%s: %v", tt.method, err)
		}
		if tt.result.ok() {
			t.Errorf("%s: OK = true, want false", tt.method)
		}
	}
}

type (
	completionResult ext.CompletionRequestResult
	resolveResult    ext.CompletionResolveResult
	signatureResult  ext.SignatureHelpResult
)

func (r *completionResult) ok() bool { return r.OK }
func (r *resolveResult) ok() bool    { return r.OK }
func (r *signatureResult) ok() bool  { return r.OK }

// 非同期のハンドラーが言語サーバーの答えを待つ間も、ループは ping と buffer/change を処理する。
// 写しは戻った後に読むなら Clone を取る。2 回目の登録は panic する。
func TestCompletionAsync(t *testing.T) {
	s := server.New()
	type pending struct {
		b     *server.Buffer
		reply func(ext.CompletionRequestResult, error)
	}
	pend := make(chan pending, 1)
	s.CompletionAsync(func(_ context.Context, b *server.Buffer, _ *ext.CompletionRequestParams, reply func(ext.CompletionRequestResult, error)) {
		pend <- pending{b.Clone(), reply}
	})
	func() {
		defer func() {
			if recover() == nil {
				t.Error("2 回目の登録が panic しない")
			}
		}()
		s.Completion(func(context.Context, *server.Buffer, *ext.CompletionRequestParams) (ext.CompletionRequestResult, error) {
			return ext.CompletionRequestResult{}, nil
		})
	}()
	h := start(t, s)
	h.notify(t, ext.MethodBufferOpen, ext.BufferOpenParams{Buffer: 1, Version: 1, Text: "ab"})
	f, err := h.conn.Go(ext.MethodCompletionRequest, ext.CompletionRequestParams{Buffer: 1, Version: 1, Position: ext.Position{Byte: 2}, Seq: 1})
	if err != nil {
		t.Fatal(err)
	}
	pd := <-pend
	h.notify(t, ext.MethodBufferChange, ext.BufferChangeParams{Buffer: 1, FromVersion: 1, ToVersion: 2, Edits: []ext.Edit{{Range: ext.Range{End: ext.Position{Byte: 2}}, Text: "zz"}}})
	h.ping(t)
	select {
	case <-f.Ready():
		t.Fatal("answered before reply")
	default:
	}
	line := pd.b.Line(0)
	pd.reply(ext.CompletionRequestResult{OK: true, Items: []ext.CompletionItem{{Label: line, Start: 0, End: 2}}}, nil)
	var res ext.CompletionRequestResult
	if err := f.Result(&res); err != nil {
		t.Fatal(err)
	}
	if !res.OK || len(res.Items) != 1 || res.Items[0].Label != "ab" {
		t.Errorf("result = %+v, want the item from the clone of version 1", res)
	}
}

// completion/resolve と signatureHelp/request も、params の版の写しと一緒にハンドラーへ届く。同期と非同期のどちらでも登録できる。
func TestCompletionResolveAndSignatureHelp(t *testing.T) {
	s := server.New()
	s.CompletionResolveAsync(func(_ context.Context, b *server.Buffer, p *ext.CompletionResolveParams, reply func(ext.CompletionResolveResult, error)) {
		doc := p.ID + ":" + b.Line(0)
		go reply(ext.CompletionResolveResult{
			OK: true, Documentation: doc, Format: ext.PopupMarkdown,
			Edits: &[]ext.Edit{{Text: "import x\n"}},
		}, nil)
	})
	s.SignatureHelp(func(_ context.Context, b *server.Buffer, p *ext.SignatureHelpParams) (ext.SignatureHelpResult, error) {
		if p.Trigger.Kind != ext.SignatureHelpRetrigger {
			return ext.SignatureHelpResult{OK: true}, nil
		}
		return ext.SignatureHelpResult{OK: true, Label: b.Line(0), Active: &ext.SignatureParameter{Start: 2, End: 3}}, nil
	})
	h := start(t, s)
	h.notify(t, ext.MethodBufferOpen, ext.BufferOpenParams{Buffer: 1, Version: 5, Text: "f(a, b)"})

	var rr ext.CompletionResolveResult
	if err := h.call(t, ext.MethodCompletionResolve, ext.CompletionResolveParams{Buffer: 1, Version: 5, Seq: 2, ID: "7"}, &rr); err != nil {
		t.Fatal(err)
	}
	if !rr.OK || rr.Documentation != "7:f(a, b)" || rr.Format != ext.PopupMarkdown || rr.Edits == nil || len(*rr.Edits) != 1 {
		t.Errorf("resolve = %+v", rr)
	}
	rr = ext.CompletionResolveResult{OK: true}
	if err := h.call(t, ext.MethodCompletionResolve, ext.CompletionResolveParams{Buffer: 1, Version: 4, Seq: 2, ID: "7"}, &rr); err != nil || rr.OK {
		t.Errorf("resolve at an old version = %+v, %v, want OK false", rr, err)
	}

	var sr ext.SignatureHelpResult
	p := ext.SignatureHelpParams{
		Buffer: 1, Version: 5, Position: ext.Position{Byte: 3}, Seq: 1,
		Trigger: ext.SignatureHelpTrigger{Kind: ext.SignatureHelpRetrigger, Character: "a"},
	}
	if err := h.call(t, ext.MethodSignatureHelpRequest, p, &sr); err != nil {
		t.Fatal(err)
	}
	if !sr.OK || sr.Label != "f(a, b)" || sr.Active == nil || *sr.Active != (ext.SignatureParameter{Start: 2, End: 3}) {
		t.Errorf("signatureHelp = %+v", sr)
	}
	p.Version = 6
	sr = ext.SignatureHelpResult{OK: true}
	if err := h.call(t, ext.MethodSignatureHelpRequest, p, &sr); err != nil || sr.OK {
		t.Errorf("signatureHelp at a future version = %+v, %v, want OK false", sr, err)
	}
}

// 登録は種類ごとに 1 つだけで、同期と非同期の重複は panic する。
func TestCompletionRegisterPanics(t *testing.T) {
	mustPanic := func(name string, f func()) {
		t.Helper()
		defer func() {
			if r, _ := recover().(string); !strings.Contains(r, "registered twice") {
				t.Errorf("%s: recover = %v", name, r)
			}
		}()
		f()
	}
	s := server.New()
	s.CompletionResolve(func(context.Context, *server.Buffer, *ext.CompletionResolveParams) (ext.CompletionResolveResult, error) {
		return ext.CompletionResolveResult{}, nil
	})
	mustPanic("resolve の重複", func() {
		s.CompletionResolveAsync(func(context.Context, *server.Buffer, *ext.CompletionResolveParams, func(ext.CompletionResolveResult, error)) {
		})
	})
	s.SignatureHelpAsync(func(context.Context, *server.Buffer, *ext.SignatureHelpParams, func(ext.SignatureHelpResult, error)) {
	})
	mustPanic("signatureHelp の重複", func() {
		s.SignatureHelp(func(context.Context, *server.Buffer, *ext.SignatureHelpParams) (ext.SignatureHelpResult, error) {
			return ext.SignatureHelpResult{}, nil
		})
	})
}

// 取り消した問い合わせに ctx.Err() で答えると、処理する前に取り消したものと同じ RequestCancelled（-32800）の誤りになる。
// ハンドラーのほかの誤りは、今までどおり内部の誤りになる。
func TestCompletionCancelled(t *testing.T) {
	s := server.New()
	started := make(chan struct{}, 1)
	s.CompletionAsync(func(ctx context.Context, _ *server.Buffer, _ *ext.CompletionRequestParams, reply func(ext.CompletionRequestResult, error)) {
		started <- struct{}{}
		go func() {
			<-ctx.Done()
			reply(ext.CompletionRequestResult{}, fmt.Errorf("lsp: %w", ctx.Err()))
		}()
	})
	h := start(t, s)
	h.notify(t, ext.MethodBufferOpen, ext.BufferOpenParams{Buffer: 1, Version: 1, Text: "a"})
	// 本体の役は、取り消した後も応答を受け取るため、取り消しの通知を Future.Cancel でなく直に送る。
	f, err := h.conn.Go(ext.MethodCompletionRequest, ext.CompletionRequestParams{Buffer: 1, Version: 1, Position: ext.Position{Byte: 1}, Seq: 1})
	if err != nil {
		t.Fatal(err)
	}
	<-started
	h.notify(t, rpc.CancelMethod, rpc.CancelParams{ID: f.ID()})
	var rerr *rpc.Error
	if err := f.Result(nil); !errors.As(err, &rerr) || rerr.Code != -32800 || !strings.Contains(rerr.Message, "request cancelled") {
		t.Errorf("err = %v, want RequestCancelled", err)
	}
}

// 版の違いで OK を false にしたことは、違いが続く間は最初の 1 回だけ、rpc の誤りの包みを付けずに記録へ書く。
// 版の合った問い合わせで違いが解けたら、次の違いをまた 1 回書く。
func TestCompletionStaleLoggedOnce(t *testing.T) {
	s := server.New()
	s.Completion(func(context.Context, *server.Buffer, *ext.CompletionRequestParams) (ext.CompletionRequestResult, error) {
		return ext.CompletionRequestResult{OK: true}, nil
	})
	h := start(t, s)
	h.notify(t, ext.MethodBufferOpen, ext.BufferOpenParams{Buffer: 1, Version: 1, Text: "a"})
	ask := func(v ext.Version, wantOK bool) {
		t.Helper()
		var res ext.CompletionRequestResult
		if err := h.call(t, ext.MethodCompletionRequest, ext.CompletionRequestParams{Buffer: 1, Version: v, Seq: 1}, &res); err != nil || res.OK != wantOK {
			t.Fatalf("version %d: result = %+v, %v", v, res, err)
		}
	}
	for range 3 {
		ask(99, false)
	}
	out := h.log.String()
	if strings.Count(out, "does not match the replica") != 1 || strings.Contains(out, "remote error") {
		t.Errorf("ErrorLog = %q", out)
	}
	ask(1, true)
	ask(98, false)
	ask(97, false)
	if out := h.log.String(); strings.Count(out, "does not match the replica") != 2 {
		t.Errorf("違いが解けた後の ErrorLog = %q", out)
	}
}
