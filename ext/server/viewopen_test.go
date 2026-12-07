package server_test

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/ext/server"
	"github.com/piplupflipper/vi-imitation/internal/rpc"
)

// 本体が pane/open と popup/open に応答した直後に、その ID の部品の知らせ（Wait の pane/open で本体が溜めた view/closed と
// view/tabChange など）を送っても、OpenPaneThen と OpenPopupThen の opened で ID を覚えた拡張機能は、OnView でその ID を
// 照らして取りこぼさない（#575。PR #576 の再レビューの必須 1）。応答と知らせは ext/server の中で別の goroutine へ渡るので、
// 何度も繰り返して確かめる。
//
// req: FR-392
func TestOpenViewThenHoldsEarlyNotes(t *testing.T) {
	for _, method := range []string{ext.MethodPaneOpen, ext.MethodPopupOpen} {
		t.Run(method, func(t *testing.T) {
			for _, note := range []struct {
				method string
				params func(ext.ViewID) any
			}{
				{ext.MethodViewClosed, func(v ext.ViewID) any { return ext.ViewClosedParams{View: v} }},
				{ext.MethodViewTabChange, func(v ext.ViewID) any { return ext.ViewTabChangeParams{View: v, Buffer: 1, Path: "/b.txt"} }},
			} {
				t.Run(note.method, func(t *testing.T) {
					testOpenViewThen(t, method, note.method, note.params)
				})
			}
		})
	}
}

func testOpenViewThen(t *testing.T, method, noteMethod string, params func(ext.ViewID) any) {
	t.Helper()
	const rounds = 50
	s := server.New()
	var mu sync.Mutex
	known := map[ext.ViewID]bool{}
	got := make(chan string, rounds)
	s.OnView(func(_ context.Context, e *server.ViewEvent) {
		mu.Lock()
		k := known[e.View]
		mu.Unlock()
		got <- fmt.Sprintf("view %d known=%v", e.View, k)
	})
	var h *host
	var next ext.ViewID
	h = startWith(t, s, func(req *rpc.Request, reply rpc.Replier) bool {
		if req.Method != method {
			return false
		}
		next++
		v := next
		var result any = ext.PaneOpenResult{View: v, Placement: ext.PaneSplit}
		if method == ext.MethodPopupOpen {
			result = ext.PopupOpenResult{View: v}
		}
		// 本体と同じく、応答の直後に同じ接続で知らせを送る。
		_ = reply(result, nil)
		_ = h.conn.Notify(noteMethod, params(v))
		return true
	})
	h.ping(t) // Serve が動き出すのを待つ。
	remember := func(v ext.ViewID) {
		mu.Lock()
		known[v] = true
		mu.Unlock()
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	comp := ext.ViewComponent{Kind: ext.ViewList, Items: []ext.ViewItem{{ID: "a", Label: "A"}}}
	for i := range rounds {
		var v ext.ViewID
		var err error
		if method == ext.MethodPaneOpen {
			var r ext.PaneOpenResult
			r, err = s.OpenPaneThen(ctx, ext.PaneOpenParams{Component: comp, Wait: true}, remember)
			v = r.View
		} else {
			var r ext.PopupOpenResult
			r, err = s.OpenPopupThen(ctx, ext.PopupOpenParams{Component: comp}, remember)
			v = r.View
		}
		if err != nil {
			t.Fatalf("%d 回目: %v", i, err)
		}
		select {
		case msg := <-got:
			if want := fmt.Sprintf("view %d known=true", v); msg != want {
				t.Fatalf("%d 回目: OnView = %q, want %q（ID を覚える前に知らせを渡した）", i, msg, want)
			}
		case <-time.After(timeout):
			t.Fatalf("%d 回目: 知らせが OnView に届かない", i)
		}
	}
}

// 応答を待つ呼び出しがある間に届いた、応答で受け取っていない ID の知らせは、OnView へ渡さずに溜め、
// 待つ呼び出しが無くなった後に渡す（溜めた知らせを捨てない）。
//
// req: FR-392
func TestOpenViewHeldNotesFlush(t *testing.T) {
	s := server.New()
	got := make(chan ext.ViewID, 4)
	s.OnView(func(_ context.Context, e *server.ViewEvent) { got <- e.View })
	release := make(chan struct{})
	var h *host
	h = startWith(t, s, func(req *rpc.Request, reply rpc.Replier) bool {
		if req.Method != ext.MethodPaneOpen {
			return false
		}
		go func() {
			// 応答の前に、応答で返さない ID 99 の知らせを送る（ID を照らせない知らせ）。
			_ = h.conn.Notify(ext.MethodViewClosed, ext.ViewClosedParams{View: 99})
			<-release
			_ = reply(ext.PaneOpenResult{View: 5}, nil)
		}()
		return true
	})
	h.ping(t) // Serve が動き出すのを待つ。
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := s.OpenPaneThen(ctx, ext.PaneOpenParams{Component: ext.ViewComponent{Kind: ext.ViewText}, Wait: true}, func(ext.ViewID) {})
		done <- err
	}()
	select {
	case v := <-got:
		t.Fatalf("応答の前に view %d の知らせを渡した", v)
	case <-time.After(200 * time.Millisecond):
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	select {
	case v := <-got:
		if v != 99 {
			t.Errorf("渡した知らせ = view %d, want 99", v)
		}
	case <-time.After(timeout):
		t.Fatal("溜めた知らせを渡さない")
	}
}
