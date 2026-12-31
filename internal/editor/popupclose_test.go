package editor

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/command"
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
// ポップアップもこのとき閉じ、裏のタブへ移る。続くキーはそのタブで働き、閉じたバッファへは戻らない。
// :popup で縮めたタブは、並びへ戻る。縮める前にいたタブなので、裏のタブとして移る先になる。
//
// req: FR-68, FR-70
func TestPopupClosedAfterBaseTabClosed(t *testing.T) {
	for _, tt := range []struct {
		// open は、c.txt を出しているときに、ポップアップを開くキーである。base は、その下のタブである。
		name, open, base string
		// tabs は閉じた後のタブの並び、cur はカーソルのあるタブである。
		tabs, cur string
	}{
		{"拡張機能の一覧", ":fake.popup list<CR>", "c.txt", "a.txt,b.txt", "b.txt"},
		{"縮めたタブ", ":e b.txt<CR>:e a.txt<CR>:popup<CR>", "b.txt", "a.txt,c.txt", "a.txt"},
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

// popupWithPane は、ファイル files（コンマで区切る）を順にタブで開き、ペインの部品を分割して出した編集の client に、キー open で
// ポップアップを出した状態を作る。編集の client と、ペインの部品の client を返す。
func popupWithPane(t *testing.T, h *harness, calls *muxCalls, files, open string) (*peer, *compPeer) {
	t.Helper()
	a := h.attach(ClientInfo{ID: 2, Pane: "%9"})
	for _, f := range strings.Split(files, ",") {
		a.keys(":e " + f + "<CR>")
	}
	a.keys(":fake.pane files<CR>")
	h.eventually("OpenPane", func() bool { _, ok := calls.last(true); return ok })
	call, _ := calls.last(true)
	comp := h.attachComponent(call.view, true)
	h.waitPaneOpened(call.view)
	a.keys(open)
	h.eventually("ポップアップ", func() bool { return h.e.viewOf(h.clientOf(a.term)).float != nil })
	return a, comp
}

// ペインの部品の中の :bdelete で、ポップアップが出しているバッファか、ポップアップの下のタブを閉じると、ポップアップも閉じる。
// 残ったタブ、移る先のタブ、続くキーの働くタブは、編集の client の側（ポップアップの中か、その下のタブ）で同じ :bdelete を打ったときと同じである。
// 閉じたバッファを書き換えない。ペインは開いたまま残る（#1237）。
//
// req: FR-64, FR-68, FR-70
func TestPaneBdeleteClosesPopup(t *testing.T) {
	for _, tt := range []struct {
		// open は、b.txt を出しているときにポップアップを出すキー、target は :bdelete で閉じるファイルである。
		name, open, target string
		// tabs は閉じた後のタブの並び、cur はカーソルのあるタブである。
		tabs, cur string
	}{
		{"一覧の下のタブ", ":fake.popup list<CR>", "b.txt", "a.txt,c.txt", "c.txt"},
		{"木の下のタブ", ":fake.popup tree<CR>", "b.txt", "a.txt,c.txt", "c.txt"},
		{"縮めたタブの下のタブ", ":popup<CR>", "c.txt", "a.txt,b.txt", "b.txt"},
		{"縮めたタブ", ":popup<CR>", "b.txt", "a.txt,c.txt", "c.txt"},
		{"フォーカスを外したカーソルの近くのポップアップの下のタブ", ":fake.popup text<CR>", "b.txt", "a.txt,c.txt", "c.txt"},
	} {
		for _, from := range []string{"ペイン", "編集の client"} {
			t.Run(tt.name+"/"+from, func(t *testing.T) {
				dir := writeFiles(t, map[string]string{"a.txt": "aaa\n", "b.txt": "bbb\n", "c.txt": "ccc\n"})
				var calls muxCalls
				cfg := Config{WorkDir: dir, Extensions: fakeSpecs(t)}
				calls.config(&cfg)
				h := start(t, cfg)
				a, comp := popupWithPane(t, h, &calls, "a.txt,c.txt,b.txt", tt.open)
				if strings.Contains(tt.open, "text") {
					// 一度フォーカスを入れて外すと、次のキーで閉じなくなる。
					a.keys("<C-w>w<C-w>w")
				}
				h.settle()
				var closed *bufferState
				h.e.do(func() { closed = h.e.findPath(filepath.Join(dir, tt.target)) })
				if closed == nil {
					t.Fatalf("%s が開いていない", tt.target)
				}
				if from == "ペイン" {
					comp.keys(":bdelete " + tt.target + "<CR>")
				} else {
					a.keys(":bdelete " + tt.target + "<CR>")
				}
				h.settle()
				h.e.do(func() {
					c := h.clientOf(a.term)
					v := h.e.viewOf(c)
					var tabs []string
					for _, bs := range c.tabs {
						tabs = append(tabs, filepath.Base(bs.path))
					}
					if got, cur := strings.Join(tabs, ","), filepath.Base(v.cur.path); got != tt.tabs || cur != tt.cur {
						t.Errorf("閉じた後のタブ = %s、カーソルのあるタブ = %s, want %s、%s", got, cur, tt.tabs, tt.cur)
					}
					if v.float != nil {
						t.Error("ポップアップが残っている")
					}
					if len(v.panes) != 1 {
						t.Errorf("ペイン = %d 個, want 1（開いたまま）", len(v.panes))
					}
				})
				a.keys("x")
				h.settle()
				if got, want := h.bufferText(tt.cur), strings.Repeat(tt.cur[:1], 2); got != want {
					t.Errorf("続く x の後の %s = %q, want %q", tt.cur, got, want)
				}
				h.e.do(func() {
					if got, want := closed.buf.Text(), strings.Repeat(tt.target[:1], 3); got != want {
						t.Errorf("続く x の後の、閉じた %s = %q, want %q（書き換えない）", tt.target, got, want)
					}
				})
			})
		}
	}
}

// ペインの部品の中の :bdelete で、ポップアップの下の最後のタブを閉じると、編集の client が終わり、ペインの部品の client も終わる（#1237）。
//
// req: FR-114
func TestPaneBdeleteLastTabUnderPopup(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "aaa\n"})
	var calls muxCalls
	cfg := Config{WorkDir: dir, Extensions: fakeSpecs(t)}
	calls.config(&cfg)
	h := start(t, cfg)
	a, comp := popupWithPane(t, h, &calls, "a.txt", ":fake.popup list<CR>")
	comp.keys(":bdelete a.txt<CR>")
	h.settle()
	h.e.do(func() {
		if h.clientOf(a.term) != nil {
			t.Error("最後のタブを閉じた client が残っている")
		}
	})
	if n := len(a.term.exits()); n != 1 {
		t.Errorf("編集の client へ終わりを知らせた回数 = %d, want 1", n)
	}
	if n := len(comp.term.exits()); n != 1 {
		t.Errorf("ペインの部品の client へ終わりを知らせた回数 = %d, want 1", n)
	}
}

// ペインの部品の中で再生したマクロの :bdelete が、ポップアップの下のタブを閉じても、再生の残り（jdd）はペインで働く。
// 移った先のタブの本文を書き換えない（#1237）。
func TestPaneBdeleteKeepsReplayInPane(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "a1\na2\n", "b.txt": "bbb\n"})
	var calls muxCalls
	cfg := Config{WorkDir: dir, Extensions: fakeSpecs(t)}
	calls.config(&cfg)
	h := start(t, cfg)
	a, comp := popupWithPane(t, h, &calls, "a.txt,b.txt", ":fake.popup list<CR>")
	h.e.do(func() {
		h.e.viewOf(h.clientOf(a.term)).cur.state.Registers().Set('a', command.Register{Text: ":bdelete b.txt\rjdd"})
	})
	comp.keys("@a")
	h.settle()
	if got := h.bufferText("b.txt"); got != "<none>" {
		t.Fatalf("再生した :bdelete の後の b.txt = %q, want 閉じている", got)
	}
	if got, want := h.bufferText("a.txt"), "a1\na2"; got != want {
		t.Errorf("再生の後の a.txt = %q, want %q（残りのキーはペインで働く）", got, want)
	}
	h.e.do(func() {
		v := h.e.viewOf(h.clientOf(a.term))
		if len(v.panes) != 1 {
			t.Fatalf("ペイン = %d 個, want 1", len(v.panes))
		}
		if line := v.panes[0].bs.state.Cursor().Line; line != 1 {
			t.Errorf("ペインのカーソルの行 = %d, want 2（再生の残りの j）", line+1)
		}
	})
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
