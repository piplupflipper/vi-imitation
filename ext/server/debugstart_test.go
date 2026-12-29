package server_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/ext/server"
	"github.com/piplupflipper/vi-imitation/internal/rpc"
)

// StartDebug は debug/start を送って本体の結果を返し、構成の形が違えば、送らずに、構成の中の値を含まない理由を付けた OK が false の
// 結果を返す。ループの上から呼ぶと ErrEditInHandler を返す。
//
// req: FR-529
func TestStartDebug(t *testing.T) {
	good := ext.DebugStartParams{FileType: "python", Configuration: json.RawMessage(`{"name":"n","type":"python","request":"launch","args":["${x}"]}`)}
	s := server.New()
	got := make(chan ext.DebugStartParams, 8)
	handle := func(req *rpc.Request, reply rpc.Replier) bool {
		if req.Method != ext.MethodDebugStart {
			return false
		}
		var p ext.DebugStartParams
		_ = json.Unmarshal(req.Params, &p)
		got <- p
		_ = reply(ext.DebugStartResult{OK: false, Reason: "提供者が無い"}, nil)
		return true
	}
	inHook := make(chan error, 1)
	s.OnBufferOpen(func(ctx context.Context, _ *server.BufferOpenEvent) {
		_, err := s.StartDebug(ctx, good)
		inHook <- err
	})
	h := startWith(t, s, handle)
	h.ping(t)
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	res, err := s.StartDebug(ctx, good)
	if err != nil || res.OK || res.Reason != "提供者が無い" {
		t.Errorf("StartDebug = %+v, %v; want the host's result", res, err)
	}
	if g := recvWithin(t, got, "debug/start"); !reflect.DeepEqual(g, good) {
		t.Errorf("params = %+v, want %+v", g, good)
	}

	for _, bad := range []string{
		``, `null`, `"SECRET"`, `["SECRET"]`, `{"name":"SECRET"`,
		`{"type":"SECRET","request":"launch"}`,
		`{"name":"","type":"SECRET","request":"launch"}`,
		`{"name":"SECRET","request":"launch"}`,
		`{"name":"SECRET","type":["SECRET"],"request":"launch"}`,
		`{"name":"SECRET","type":"SECRET"}`,
		`{"name":"SECRET","type":"SECRET","request":"SECRET"}`,
	} {
		res, err := s.StartDebug(ctx, ext.DebugStartParams{Configuration: json.RawMessage(bad)})
		if err != nil || res.OK || res.Reason == "" || strings.Contains(res.Reason, "SECRET") {
			t.Errorf("StartDebug(%s) = %+v, %v; want OK false with a reason without the values", bad, res, err)
		}
	}
	select {
	case g := <-got:
		t.Errorf("invalid params were sent: %+v", g)
	default:
	}

	h.notify(t, ext.MethodBufferOpen, ext.BufferOpenParams{Buffer: 1, Version: 1, Text: "x"})
	if err := recvWithin(t, inHook, "StartDebug in hook"); !errors.Is(err, server.ErrEditInHandler) {
		t.Errorf("StartDebug in hook = %v, want ErrEditInHandler", err)
	}
}

// debug/run は、登録したハンドラーの結果で答え、登録していなければ OK が false の結果と理由で答える。2 回登録すると panic する。
//
// req: FR-529
func TestOnDebugRun(t *testing.T) {
	p := ext.DebugStartParams{FileType: "go", Configuration: json.RawMessage(`{"name":"n"}`)}
	t.Run("登録した", func(t *testing.T) {
		s := server.New()
		var seen ext.DebugStartParams
		s.OnDebugRun(func(_ context.Context, p *ext.DebugStartParams) ext.DebugStartResult {
			seen = *p
			return ext.DebugStartResult{OK: true}
		})
		func() {
			defer func() {
				if recover() == nil {
					t.Error("2 回目の登録が panic しない")
				}
			}()
			s.OnDebugRun(func(context.Context, *ext.DebugStartParams) ext.DebugStartResult { return ext.DebugStartResult{} })
		}()
		h := start(t, s)
		var res ext.DebugStartResult
		if err := h.call(t, ext.MethodDebugRun, p, &res); err != nil {
			t.Fatal(err)
		}
		if !res.OK || !reflect.DeepEqual(seen, p) {
			t.Errorf("result = %+v, seen = %+v", res, seen)
		}
	})
	t.Run("登録していない", func(t *testing.T) {
		h := start(t, server.New())
		res := ext.DebugStartResult{OK: true}
		if err := h.call(t, ext.MethodDebugRun, p, &res); err != nil {
			t.Fatal(err)
		}
		if res.OK || res.Reason == "" {
			t.Errorf("result = %+v, want OK false with a reason", res)
		}
	})
}
