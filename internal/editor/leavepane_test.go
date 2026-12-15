package editor

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// 分割したペインの部品の中で打った popupKeys のキー（view/key、view/keySync）への応答の editor/open は、LeavePane を付けたときだけ、
// 端末多重化ソフトのフォーカスを部品のペインから元の client のペインへ移す（FR-413。#653）。付けなければ部品のペインに残す。
// 移す条件は、一覧と木の項目を選んだ後（view/select）と同じで、キーの後の最初の editor/open だけ、その後に利用者がキーを打っていないこと、
// 上限（paneFocusWindow）の内、部品のペインがまだアクティブなこと、である。中央のポップアップのキーと、部品の操作の無いときに届いた
// LeavePane では移さない。マクロの再生の view/keySync への応答でも移す。
//
// req: FR-413
func TestPaneKeyLeavePane(t *testing.T) {
	var calls muxCalls
	cfg := Config{Extensions: fakeSpecs(t)}
	opened := fakeOpenedPath(os.Getpid())
	if err := os.WriteFile(opened, []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(opened) })
	calls.config(&cfg)
	var mu sync.Mutex
	var focused [][2]string
	cfg.FocusPane = func(from, pane string) error {
		mu.Lock()
		defer mu.Unlock()
		focused = append(focused, [2]string{from, pane})
		return nil
	}
	// active は、偽の端末多重化ソフトで部品のペインがアクティブかである。asked は PaneFocused に渡されたペインの数である。
	active, asked := true, 0
	cfg.PaneFocused = func(string) (bool, error) {
		mu.Lock()
		defer mu.Unlock()
		asked++
		return active, nil
	}
	focusCount := func() int {
		mu.Lock()
		defer mu.Unlock()
		return len(focused)
	}
	askedCount := func() int {
		mu.Lock()
		defer mu.Unlock()
		return asked
	}
	h := start(t, cfg)
	// 上限の内に届いたかは、時計に任せず順序で決める（TestPaneSelectionGoesToOpener と同じ。#313）。
	h.e.do(func() { h.e.paneFocus = time.Hour })
	a := h.attach(ClientInfo{ID: 2, Pane: "%9"})
	a.keys(":fake.pane files<CR>")
	h.eventually("OpenPane", func() bool { _, ok := calls.last(true); return ok })
	call, _ := calls.last(true)
	comp := h.attachComponent(call.view, true)
	comp.waitScreen("opened.txt")
	t.Cleanup(func() {
		_ = os.Remove(fakeReleasePath(os.Getpid(), "slow"))
		_ = os.Remove(fakeReleasePath(os.Getpid(), "late"))
	})

	// count は、メッセージの履歴のうち text で始まるものの数である。イベントループの goroutine で呼ぶ。
	count := func(text string) int {
		n := 0
		for _, m := range h.e.msgHistory {
			if strings.HasPrefix(m.Text, text) {
				n++
			}
		}
		return n
	}
	// press は、部品のペインで keys を打ち、拡張機能が開いた知らせ want（"picked leave <項目>" か "picked <項目>"）を待つ。
	// between は、打った後、開いた知らせを待つ前に行う。開いたファイルは、ペインを開いた client のタブにある。
	press := func(keys, want string, between func()) {
		t.Helper()
		var before int
		h.e.do(func() { before = count(want) })
		comp.keys(keys)
		between()
		h.eventually(want, func() bool { return count(want) == before+1 })
		h.settle()
		var path string
		h.e.do(func() { path = h.e.viewOf(h.clientOf(a.term)).cur.path })
		if path != opened {
			t.Errorf("%s: ペインを開いた client のタブ = %q, want %q", keys, path, opened)
		}
	}
	none := func() {}
	// keyed は、拡張機能が項目 item の zl（fake.leave）の知らせを受けたか（OnView の message/show がイベントループに届いたか）を返す。
	keyed := func(item string) bool {
		return slices.ContainsFunc(h.e.msgHistory, func(m ui.Message) bool {
			return strings.HasSuffix(m.Text, "item="+item+" key=fake.leave")
		})
	}
	release := func(item string) {
		t.Helper()
		if err := os.WriteFile(fakeReleasePath(os.Getpid(), item), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	wantFocus := func(what string, n int) {
		t.Helper()
		time.Sleep(100 * time.Millisecond)
		if got := focusCount(); got != n {
			t.Errorf("%s: FocusPane calls = %d, want %d", what, got, n)
		}
	}

	// LeavePane を付けた editor/open は、ペインを開いた client のペインへフォーカスを移す。
	press("ggzl", "picked leave open", none)
	h.eventually("フォーカスの移動", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(focused) == 1 && focused[0] == [2]string{"%9", "%9"}
	})

	// LeavePane を付けない editor/open（同じ view/key の後）では移さない（DAP のペインのキーと同じ）。
	press("ggx", "picked open", none)
	wantFocus("LeavePane の無い editor/open", 1)

	// キーの後に利用者が別の client でキーを打ったら、移さない。
	press("ggjzl", "picked leave slow", func() {
		h.eventually("slow の知らせ", func() bool { return keyed("slow") })
		h.keys("ixy<Esc>")
		h.settle()
		release("slow")
	})
	wantFocus("キーの後に別の client で打った", 1)

	// キーから上限を過ぎて届いたら、移さない。
	press("ggjjzl", "picked leave late", func() {
		h.eventually("late の知らせ", func() bool { return keyed("late") })
		var marked bool
		h.e.do(func() {
			var m paneMark
			if m, marked = h.e.extFromPane["fake"]; marked {
				m.at = m.at.Add(-2 * h.e.paneFocusLimit())
				h.e.extFromPane["fake"] = m
			}
		})
		if !marked {
			t.Fatal("late の zl の後に、フォーカスを移す印が立っていない")
		}
		release("late")
	})
	wantFocus("上限を過ぎて届いた", 1)

	// 部品のペインがもうアクティブでなければ（キーを打たずに別の window へ移った）、移さない。
	mu.Lock()
	active = false
	mu.Unlock()
	before := askedCount()
	press("ggzl", "picked leave open", none)
	h.eventually("PaneFocused の問い合わせ", func() bool { return askedCount() > before })
	wantFocus("部品のペインから離れた", 1)
	mu.Lock()
	active = true
	mu.Unlock()

	// マクロの記録の中の zl（view/key）でも、再生の zl（Sync なので view/keySync）への応答でも移す。
	// 記録を終える q は、開いた後に打つ（先に打つと、利用者のキーとして印を下ろす）。
	press("qbggzl", "picked leave open", none)
	h.eventually("記録の中の zl の後のフォーカスの移動", func() bool { return focusCount() == 2 })
	comp.keys("q")
	h.settle()
	press("@b", "picked leave open sync", none)
	h.eventually("再生の zl の後のフォーカスの移動", func() bool { return focusCount() == 3 })

	// 部品の操作の無いときに届いた LeavePane（ペインを開いた client のコマンドの応答）では移さない。
	a.keys(fmt.Sprintf(`:fake.openp {"path":%q,"focus":true,"leavePane":true}<CR>`, opened))
	if out := h.waitOutputDone("openp", 1); !strings.Contains(out, "err=<nil>") {
		t.Errorf("fake.openp: %q", out)
	}
	wantFocus("部品の操作の無いときの LeavePane", 3)

	// 中央のポップアップの中のキーへの応答では、LeavePane を付けても移さない。
	a.keys(":fake.popup files<CR>")
	h.eventually("中央のポップアップ", func() bool {
		f := h.e.viewOf(h.clientOf(a.term)).float
		return f != nil && f.ext == "fake" && f.kind == floatList && !f.pane
	})
	var popBefore int
	h.e.do(func() { popBefore = count("picked leave open") })
	a.keys("zl")
	h.eventually("中央のポップアップの zl", func() bool { return count("picked leave open") == popBefore+1 })
	wantFocus("中央のポップアップのキー", 3)
}

// ペインの部品の中のキーへの応答の editor/open でも、Peek（ポップアップで見る）なら LeavePane を読まず、フォーカスは部品のペインに残す
// （FR-413。PR #654 のレビューの推奨 2）。写しのポップアップは、ペインを開いた client の画面に出る。
//
// req: FR-413
func TestPaneKeyLeavePanePeek(t *testing.T) {
	var calls muxCalls
	cfg := Config{Extensions: fakeSpecs(t)}
	opened := fakeOpenedPath(os.Getpid())
	if err := os.WriteFile(opened, []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(opened) })
	calls.config(&cfg)
	var mu sync.Mutex
	focused := 0
	cfg.FocusPane = func(string, string) error {
		mu.Lock()
		defer mu.Unlock()
		focused++
		return nil
	}
	cfg.PaneFocused = func(string) (bool, error) { return true, nil }
	h := start(t, cfg)
	h.e.do(func() { h.e.paneFocus = time.Hour })
	a := h.attach(ClientInfo{ID: 2, Pane: "%9"})
	a.keys(":fake.pane files<CR>")
	h.eventually("OpenPane", func() bool { _, ok := calls.last(true); return ok })
	call, _ := calls.last(true)
	comp := h.attachComponent(call.view, true)
	comp.waitScreen("opened.txt")

	comp.keys("ggzp")
	h.waitMessage("picked peek err=<nil>")
	h.eventually("写しのポップアップ", func() bool {
		f := h.e.viewOf(h.clientOf(a.term)).float
		return f != nil && f.peek != nil
	})
	time.Sleep(100 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if focused != 0 {
		t.Errorf("Peek の後の FocusPane calls = %d, want 0", focused)
	}
}
