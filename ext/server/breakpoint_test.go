package server_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/ext/server"
	"github.com/piplupflipper/vi-imitation/internal/rpc"
)

// EditBreakpoints は breakpoint/edit を送って本体の結果を返し、パスと行が誤っていれば送らずに OK が false の結果を返す。
// ループの上から呼ぶと ErrEditInHandler を返す。
//
// req: FR-443
func TestEditBreakpoints(t *testing.T) {
	s := server.New()
	got := make(chan ext.BreakpointEditParams, 4)
	handle := func(req *rpc.Request, reply rpc.Replier) bool {
		if req.Method != ext.MethodBreakpointEdit {
			return false
		}
		var p ext.BreakpointEditParams
		_ = json.Unmarshal(req.Params, &p)
		got <- p
		_ = reply(ext.BreakpointEditResult{OK: false, Reason: "提供者が無い"}, nil)
		return true
	}
	inHook := make(chan error, 1)
	s.OnBufferOpen(func(ctx context.Context, _ *server.BufferOpenEvent) {
		_, err := s.EditBreakpoints(ctx, ext.BreakpointEditParams{})
		inHook <- err
	})
	h := startWith(t, s, handle)
	h.ping(t)
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	p := ext.BreakpointEditParams{
		Add:    []ext.BreakpointLocation{{Path: "/a/b.py", Line: 3, Condition: "x"}},
		Remove: []ext.BreakpointLocation{{Path: "/a/c.py", Line: 1}},
	}
	res, err := s.EditBreakpoints(ctx, p)
	if err != nil || res.OK || res.Reason != "提供者が無い" {
		t.Errorf("EditBreakpoints = %+v, %v; want the host's result", res, err)
	}
	if g := recvWithin(t, got, "breakpoint/edit"); !reflect.DeepEqual(g, p) {
		t.Errorf("params = %+v, want %+v", g, p)
	}

	for _, bad := range []ext.BreakpointEditParams{
		{Add: []ext.BreakpointLocation{{Path: "b.py", Line: 1}}},
		{Remove: []ext.BreakpointLocation{{Path: "/a/b.py", Line: 0}}},
	} {
		res, err := s.EditBreakpoints(ctx, bad)
		if err != nil || res.OK || res.Reason == "" {
			t.Errorf("EditBreakpoints(%+v) = %+v, %v; want OK false with a reason", bad, res, err)
		}
	}
	select {
	case g := <-got:
		t.Errorf("invalid params were sent: %+v", g)
	default:
	}

	h.notify(t, ext.MethodBufferOpen, ext.BufferOpenParams{Buffer: 1, Version: 1, Text: "x"})
	if err := recvWithin(t, inHook, "EditBreakpoints in hook"); !errors.Is(err, server.ErrEditInHandler) {
		t.Errorf("EditBreakpoints in hook = %v, want ErrEditInHandler", err)
	}
}

// breakpoint/apply は、登録したハンドラーの結果で答え、登録していなければ OK が false の結果と理由で答える。
// 2 回登録すると panic する。
//
// req: FR-443
func TestOnBreakpointApply(t *testing.T) {
	t.Run("登録した", func(t *testing.T) {
		s := server.New()
		var seen ext.BreakpointEditParams
		s.OnBreakpointApply(func(_ context.Context, p *ext.BreakpointEditParams) ext.BreakpointEditResult {
			seen = *p
			return ext.BreakpointEditResult{OK: true}
		})
		func() {
			defer func() {
				if recover() == nil {
					t.Error("2 回目の登録が panic しない")
				}
			}()
			s.OnBreakpointApply(func(context.Context, *ext.BreakpointEditParams) ext.BreakpointEditResult {
				return ext.BreakpointEditResult{}
			})
		}()
		h := start(t, s)
		p := ext.BreakpointEditParams{Add: []ext.BreakpointLocation{{Path: "/a/b.py", Line: 2}}}
		var res ext.BreakpointEditResult
		if err := h.call(t, ext.MethodBreakpointApply, p, &res); err != nil {
			t.Fatal(err)
		}
		if !res.OK || !reflect.DeepEqual(seen, p) {
			t.Errorf("result = %+v, seen = %+v", res, seen)
		}
	})
	t.Run("登録していない", func(t *testing.T) {
		h := start(t, server.New())
		res := ext.BreakpointEditResult{OK: true}
		if err := h.call(t, ext.MethodBreakpointApply, ext.BreakpointEditParams{}, &res); err != nil {
			t.Fatal(err)
		}
		if res.OK || res.Reason == "" {
			t.Errorf("result = %+v, want OK false with a reason", res)
		}
	})
}
