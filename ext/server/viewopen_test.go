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
					if n := testOpenViewThen(t, method, note.method, note.params, true); n != 0 {
						t.Errorf("OpenPaneThen と OpenPopupThen の opened で覚えても、50 回中 %d 回 ID を覚える前に知らせを渡した", n)
					}
				})
			}
		})
	}
}

// 対照: opened を使わずに、OpenPane と OpenPopup が戻ってから少し後に ID を覚える拡張機能は、応答の直後に届く知らせを、
// ID を覚える前に受け取る（PR #576 の再レビュー 2 の推奨 1）。TestOpenViewThenHoldsEarlyNotes が、ext/server の保留だけでなく
// opened の順の保証を確かめていることを示す。
//
// req: FR-392
func TestOpenViewPlainMissesEarlyNotes(t *testing.T) {
	for _, method := range []string{ext.MethodPaneOpen, ext.MethodPopupOpen} {
		t.Run(method, func(t *testing.T) {
			params := func(v ext.ViewID) any { return ext.ViewClosedParams{View: v} }
			if n := testOpenViewThen(t, method, ext.MethodViewClosed, params, false); n == 0 {
				t.Error("戻った後に ID を覚える形でも、50 回とも ID を覚えた後に知らせを渡した（対照が効いていない）")
			}
		})
	}
}

// testOpenViewThen は、偽の本体が method の応答の直後にその ID の noteMethod の知らせを送る形で、部品を 50 回開き、
// OnView がその ID を覚える前に知らせを受け取った回数を返す。then なら opened で ID を覚え、そうでなければ戻ってから 10ms 後に覚える。
func testOpenViewThen(t *testing.T, method, noteMethod string, params func(ext.ViewID) any, then bool) int {
	t.Helper()
	const rounds = 50
	missed := 0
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
	opened := remember
	if !then {
		opened = nil
	}
	for i := range rounds {
		var v ext.ViewID
		var err error
		if method == ext.MethodPaneOpen {
			var r ext.PaneOpenResult
			r, err = s.OpenPaneThen(ctx, ext.PaneOpenParams{Component: comp, Wait: true}, opened)
			v = r.View
		} else {
			var r ext.PopupOpenResult
			r, err = s.OpenPopupThen(ctx, ext.PopupOpenParams{Component: comp}, opened)
			v = r.View
		}
		if err != nil {
			t.Fatalf("%d 回目: %v", i, err)
		}
		if !then {
			// 戻り値を受け取ってから ID を覚えるまでに、ほかの処理を挟む拡張機能の代わり。
			time.Sleep(10 * time.Millisecond)
			remember(v)
		}
		select {
		case msg := <-got:
			if want := fmt.Sprintf("view %d known=true", v); msg != want {
				missed++
			}
		case <-time.After(timeout):
			t.Fatalf("%d 回目: 知らせが OnView に届かない", i)
		}
	}
	return missed
}

// CloseView で閉じた部品は、本体が view/closed を送らないので、ext/server は CloseView のときに、応答で覚えた ID を忘れる
// （PR #576 の再レビュー 2 の必須 1）。OpenPopup と CloseView をくり返しても、覚えた ID は増えない。
//
// req: FR-392
func TestCloseViewForgetsView(t *testing.T) {
	s := server.New()
	var next ext.ViewID
	h := startWith(t, s, func(req *rpc.Request, reply rpc.Replier) bool {
		switch req.Method {
		case ext.MethodPopupOpen:
			next++
			_ = reply(ext.PopupOpenResult{View: next}, nil)
		case ext.MethodPaneOpen:
			next++
			_ = reply(ext.PaneOpenResult{View: next}, nil)
		default:
			return false
		}
		return true
	})
	h.ping(t)
	// 本体の役の読み取りを止めないよう、届いた view/close を捨てる。
	go func() {
		for range h.notes {
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	comp := ext.ViewComponent{Kind: ext.ViewText}
	for i := range 100 {
		var v ext.ViewID
		var err error
		switch i % 3 {
		case 0:
			var r ext.PopupOpenResult
			r, err = s.OpenPopup(ctx, ext.PopupOpenParams{Component: comp})
			v = r.View
		case 1:
			var r ext.PopupOpenResult
			r, err = s.OpenPopupThen(ctx, ext.PopupOpenParams{Component: comp}, func(ext.ViewID) {})
			v = r.View
		default:
			var r ext.PaneOpenResult
			r, err = s.OpenPaneThen(ctx, ext.PaneOpenParams{Component: comp}, func(ext.ViewID) {})
			v = r.View
		}
		if err != nil {
			t.Fatalf("%d 回目: %v", i, err)
		}
		if err := s.CloseView(v); err != nil {
			t.Fatalf("CloseView(%d) = %v", v, err)
		}
	}
	if n := s.KnownViews(); n != 0 {
		t.Errorf("CloseView の後に覚えている ID = %d, want 0", n)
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
