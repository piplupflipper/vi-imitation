package editor

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
)

// この節は、ポップアップを閉じるとき（closeFloat）の後始末のうち、順序か有無が利用者か拡張機能に見えるものを確かめる。

// 部品を閉じると、拡張機能には、部品のために作ったバッファの buffer/close が先に、閉じた知らせ（view/closed）が後に届く。
// 閉じた知らせを受けた拡張機能から見て、閉じた部品のバッファは残っていない。
func TestPopupClosedAfterItsBuffers(t *testing.T) {
	h := start(t, Config{Extensions: fakeSpecs(t)})
	var tab ext.BufferID
	h.e.do(func() { tab = h.cur().id })
	for _, tt := range []struct {
		kind, close string
		// buffers は、部品のために作るバッファの数である。
		buffers int
	}{
		{"list", "<Esc>", 1},
		{"finder", "<Esc>", 2},
		{"console", "<Esc><Esc>", 2},
	} {
		h.keys(":fake.popup " + tt.kind + "<CR>")
		h.eventually(tt.kind+" のポップアップ", func() bool { return h.floatInLoop() != nil })
		var view uint64
		h.e.do(func() {
			view = h.floatInLoop().id
			if n := len(h.e.bufs); n != 1+tt.buffers {
				t.Errorf("%s: 開いている間のバッファ = %d 個, want %d", tt.kind, n, 1+tt.buffers)
			}
		})
		h.waitPopupOpened(view)
		h.keys(tt.close)
		head := fmt.Sprintf("view %d open=", view)
		h.eventually(tt.kind+" の閉じた知らせ", func() bool { return strings.Contains(h.outputOf("viewclosed"), head) })
		if out, want := h.outputOf("viewclosed"), fmt.Sprintf("%s[%d]\n", head, tab); !strings.Contains(out, want) {
			t.Errorf("%s: 閉じた知らせを受けた時点で開いているバッファ = %q, want %q（タブだけ）", tt.kind, out, want)
		}
	}
}

// 中央のポップアップを開いている間に、ペインの部品の中の :bdelete で、ポップアップの下のタブを閉じられる。
// その後でポップアップを閉じると、残っているタブの最初のものへ戻り、続くキーはそのタブで働く。閉じたバッファへは戻らない。
// :popup で縮めたタブを閉じるときは、縮めたタブを並びへ戻す前に、戻る先を決める。
//
// req: FR-68, FR-70
func TestPopupClosedAfterBaseTabClosed(t *testing.T) {
	for _, tt := range []struct {
		// open は、c.txt を出しているときに、ポップアップを開くキーである。base は、その下のタブである。
		name, open, base string
		// tabs は閉じた後のタブの並び、cur はカーソルのあるタブである。
		tabs, cur string
	}{
		{"拡張機能の一覧", ":fake.popup list<CR>", "c.txt", "a.txt,b.txt", "a.txt"},
		{"縮めたタブ", ":e b.txt<CR>:e a.txt<CR>:popup<CR>", "b.txt", "a.txt,c.txt", "c.txt"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := writeFiles(t, map[string]string{"a.txt": "aaa\n", "b.txt": "bbb\n", "c.txt": "ccc\n"})
			var calls muxCalls
			cfg := Config{WorkDir: dir, Extensions: fakeSpecs(t)}
			calls.config(&cfg)
			h := start(t, cfg)
			a := h.attach(ClientInfo{ID: 2, Pane: "%9"})
			a.keys(":e a.txt<CR>:e b.txt<CR>:e c.txt<CR>:fake.pane files<CR>")
			h.eventually("OpenPane", func() bool { _, ok := calls.last(true); return ok })
			call, _ := calls.last(true)
			comp := h.attachComponent(call.view, true)
			h.waitPaneOpened(call.view)
			// float は、元の client のポップアップを返す。イベントループの goroutine で呼ぶ。
			float := func() *floatState { return h.e.viewOf(h.clientOf(a.term)).float }
			a.keys(tt.open)
			h.eventually("ポップアップ", func() bool { f := float(); return f != nil && f.focused && filepath.Base(f.base.path) == tt.base })
			comp.keys(":bdelete " + tt.base + "<CR>")
			h.settle()
			if got := h.bufferText(tt.base); got != "<none>" {
				t.Fatalf("ペインの :bdelete の後の %s = %q, want 閉じている", tt.base, got)
			}
			a.keys("<Esc>")
			h.eventually("ポップアップを閉じる", func() bool { return float() == nil })
			a.keys("x")
			h.settle()
			h.e.do(func() {
				var tabs []string
				for _, bs := range h.clientOf(a.term).tabs {
					tabs = append(tabs, filepath.Base(bs.path))
				}
				cur := filepath.Base(h.e.viewOf(h.clientOf(a.term)).cur.path)
				if got := strings.Join(tabs, ","); got != tt.tabs || cur != tt.cur {
					t.Errorf("閉じた後のタブ = %s、カーソルのあるタブ = %s, want %s、%s", got, cur, tt.tabs, tt.cur)
				}
			})
			if got, want := h.bufferText(tt.cur), strings.Repeat(tt.cur[:1], 2); got != want {
				t.Errorf("続く x の後の %s = %q, want %q", tt.cur, got, want)
			}
		})
	}
}

// マクロの再生中のファインダーの <CR> が、答えた一覧を待つ間に、拡張機能がファインダーを閉じたら、再生を止める。
// 待つ間に打ったキー（x）は、ファインダーの下のタブに戻った後に、そのタブで働く。再生の残り（j）は働かない。
//
// req: FR-19, FR-106
func TestFinderClosedInReplayKeepsTypedKeys(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "abc\ndef\n"})
	h := start(t, Config{WorkDir: dir, Extensions: fakeSpecs(t), ReplayTimeout: time.Minute}, "a.txt")
	// fake は、入力 f:hold に一覧を返さない。
	h.setMacro(":fake.syncfinder\rhold\rj")
	h.keys("@a")
	h.eventually("一覧の待ち", func() bool { w := h.e.view.replay; return w != nil && w.selecting && w.held && w.params == nil })
	h.keysQueued("x")
	h.e.do(func() {
		h.e.viewClose(&exthost.ViewClose{Extension: "fake", Params: ext.ViewCloseParams{View: ext.ViewID(h.floatInLoop().id)}})
	})
	h.waitReplayStopped(t)
	h.eventually("止めた知らせ", func() bool {
		return h.shownPrefix("拡張機能 fake のファインダーが、選ぶ前に閉じたので、再生を止めました")
	})
	if _, ok := h.float(); ok {
		t.Error("ファインダーが残っている")
	}
	if got, line := h.bufferText("a.txt"), h.cursor().Line; got != "bc\ndef" || line != 0 {
		t.Errorf("a.txt = %q、行 %d, want %q、行 1（待つ間の x は働き、残りの j は働かない）", got, line+1, "bc\ndef")
	}
}

// 補完の候補を待っている組（書き足すテキストと入力の行の組）を閉じたら、拡張機能への問い合わせを取り消す。
//
// req: FR-297
func TestConsoleCloseCancelsCompletion(t *testing.T) {
	term := newFakeTerm()
	term.w, term.h = 80, 24
	// 問い合わせの期限でも取り消しが届くので、期限を長くする。
	h := startTerm(t, term, Config{Extensions: fakeSpecs(t), Host: exthost.Config{SendTimeout: time.Hour}})
	h.keys(":fake.popup complete<CR>")
	h.eventually("組", func() bool { return h.floatInLoop() != nil })
	var view uint64
	h.e.do(func() { view = h.floatInLoop().id })
	h.waitPopupOpened(view)
	h.keys("watch")
	h.eventually("問い合わせ", func() bool {
		for _, m := range h.e.msgHistory {
			if strings.HasSuffix(m.Text, " text=watch cursor=5") {
				return true
			}
		}
		return false
	})
	// 利用者がインサートモードを抜けると、閉じる前に取り消すので、拡張機能の側から閉じる。
	h.e.do(func() {
		h.e.viewClose(&exthost.ViewClose{Extension: "fake", Params: ext.ViewCloseParams{View: ext.ViewID(view)}})
	})
	h.waitShown("complete cancelled text=watch")
}
