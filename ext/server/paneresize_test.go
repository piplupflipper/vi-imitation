package server_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/ext/server"
	"github.com/piplupflipper/vi-imitation/internal/rpc"
)

// ResizePanes は pane/resize を送って本体の結果を返し、params が誤っていれば送らずに誤りを返す（#736）。
// 本体が ext.ErrorCodePaneUnsupported で断れば、IsPaneUnsupported が真になる。
func TestResizePanes(t *testing.T) {
	s := server.New()
	got := make(chan ext.PaneResizeParams, 4)
	var unsupported atomic.Bool
	handle := func(req *rpc.Request, reply rpc.Replier) bool {
		if req.Method != ext.MethodPaneResize {
			return false
		}
		var p ext.PaneResizeParams
		_ = json.Unmarshal(req.Params, &p)
		got <- p
		if unsupported.Load() {
			_ = reply(nil, &rpc.Error{Code: ext.ErrorCodePaneUnsupported, Message: "no multiplexer"})
			return true
		}
		_ = reply(ext.PaneResizeResult{Cells: []int{30, 85, 85}}, nil)
		return true
	}
	h := startWith(t, s, handle)
	h.ping(t)
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	p := ext.PaneResizeParams{Panes: []ext.PaneSize{{View: 2, Percent: 15}, {Buffer: 3}, {Buffer: 4}}}
	res, err := s.ResizePanes(ctx, p)
	if err != nil || !slices.Equal(res.Cells, []int{30, 85, 85}) {
		t.Errorf("ResizePanes = %+v, %v; want the host's result", res, err)
	}
	if g := recvWithin(t, got, "pane/resize"); !reflect.DeepEqual(g, p) {
		t.Errorf("params = %+v, want %+v", g, p)
	}
	if _, err = s.ResizePanes(ctx, ext.PaneResizeParams{Panes: []ext.PaneSize{{View: 2}}}); err == nil {
		t.Error("ResizePanes with one pane = nil, want an error")
	}
	select {
	case g := <-got:
		t.Errorf("invalid params were sent: %+v", g)
	default:
	}

	unsupported.Store(true)
	_, err = s.ResizePanes(ctx, p)
	if !server.IsPaneUnsupported(err) {
		t.Errorf("ResizePanes = %v; want IsPaneUnsupported", err)
	}
	<-got
}

// IsPaneUnsupported は、code が ext.ErrorCodePaneUnsupported の誤りの応答（包んだものを含む）だけを見分ける。
func TestIsPaneUnsupported(t *testing.T) {
	e := &rpc.Error{Code: ext.ErrorCodePaneUnsupported, Message: "x"}
	for _, tc := range []struct {
		err  error
		want bool
	}{
		{e, true},
		{fmt.Errorf("wrapped: %w", e), true},
		{&rpc.Error{Code: rpc.CodeMethodNotFound, Message: "x"}, false},
		{errors.New("x"), false},
		{nil, false},
	} {
		if got := server.IsPaneUnsupported(tc.err); got != tc.want {
			t.Errorf("IsPaneUnsupported(%v) = %v, want %v", tc.err, got, tc.want)
		}
	}
}
