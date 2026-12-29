package server_test

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/ext/server"
	"github.com/piplupflipper/vi-imitation/internal/rpc"
)

// StartInput は、本体が問いを受け取ってから、利用者の答えを待たずに戻る。本体が問いを断ったら、その誤りを返す。
//
// req: FR-529
func TestStartInput(t *testing.T) {
	for _, refused := range []bool{false, true} {
		t.Run(fmt.Sprintf("断る=%v", refused), func(t *testing.T) {
			s := server.New()
			var asked atomic.Pointer[rpc.Replier]
			h := startWith(t, s, func(req *rpc.Request, reply rpc.Replier) bool {
				switch req.Method {
				case ext.MethodInputAsk:
					time.Sleep(20 * time.Millisecond) // 本体が処理するまでの間
					asked.Store(&reply)
					if refused {
						_ = reply(nil, &rpc.Error{Code: rpc.CodeInvalidParams, Message: "refused"})
					}
				case ext.MethodEditorState:
					_ = reply(ext.EditorStateResult{}, nil)
				default:
					return false
				}
				return true
			})
			h.ping(t) // Serve が動き出すのを待つ。
			ctx, cancel := context.WithTimeout(context.Background(), timeout)
			defer cancel()
			q, err := s.StartInput(ctx, ext.InputAskParams{Title: "名前: ", WindowToken: "t"})
			if refused {
				if err == nil || q != nil {
					t.Fatalf("StartInput = %v, want the refusal", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			reply := asked.Load()
			if reply == nil {
				t.Fatal("本体が問いを受け取る前に戻った")
			}
			select {
			case <-q.Answered():
				t.Error("答えの前に Answered が閉じた")
			default:
			}
			_ = (*reply)(ext.InputAskResult{Value: "a"}, nil)
			if res, err := q.Answer(ctx); err != nil || res.Value != "a" {
				t.Errorf("Answer = %+v, %v", res, err)
			}
			<-q.Answered()
		})
	}
}

// Settle は、本体が応答の前に送った知らせを、OnView が処理し終えてから戻る。応答は知らせと別の goroutine へ渡るので、
// OnView に時間がかかると、応答を受けただけでは、まだ処理していない。
//
// req: FR-518, FR-519
func TestSettle(t *testing.T) {
	s := server.New()
	var handled atomic.Int64
	s.OnView(func(context.Context, *server.ViewEvent) {
		time.Sleep(20 * time.Millisecond)
		handled.Add(1)
	})
	var onLoop error
	s.Command("loop", func(ctx context.Context, _ *server.Buffer, _ *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
		onLoop = s.Settle(ctx)
		return ext.CommandExecuteResult{OK: true}, nil
	})
	var h *host
	h = startWith(t, s, func(req *rpc.Request, reply rpc.Replier) bool {
		if req.Method != ext.MethodEditorState {
			return false
		}
		_ = h.conn.Notify(ext.MethodViewClosed, ext.ViewClosedParams{View: 1})
		_ = reply(ext.EditorStateResult{}, nil)
		return true
	})
	h.ping(t) // Serve が動き出すのを待つ。
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	for want := int64(1); want <= 5; want++ {
		if err := s.Settle(ctx); err != nil {
			t.Fatal(err)
		}
		if n := handled.Load(); n != want {
			t.Fatalf("Settle が戻った時点で処理した知らせ = %d, want %d", n, want)
		}
	}
	if err := h.call(t, ext.MethodCommandExecute, ext.CommandExecuteParams{ID: "loop", Withheld: true}, nil); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(onLoop, server.ErrEditInHandler) {
		t.Errorf("ループの上の Settle = %v, want ErrEditInHandler", onLoop)
	}
}
