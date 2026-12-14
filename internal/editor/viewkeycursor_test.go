package editor

import (
	"fmt"
	"strings"
	"testing"
)

// textCursorCases は、fakePopup の wtext（"あいう x\n\nend\n"）の中で打つキーと、続く x（popupKeys の fake.pick）の view/key の
// cursor の組である。全角の文字は UTF-8 のバイトで数え、行末は最後の文字の先頭、空の行は 0 である。
var textCursorCases = []struct{ keys, want string }{
	{"x", "cursor=0:0"},
	{"llx", "cursor=0:6"},   // 3 つ目の全角の文字（う）の先頭
	{"$x", "cursor=0:10"},   // 全角の文字を含む行の行末（x の先頭）
	{"jx", "cursor=1:0"},    // 空の行
	{"Gx", "cursor=2:0"},    // 最終行
	{"$x", "cursor=2:2"},    // 最終行の行末
	{"ggwx", "cursor=0:10"}, // 全角の文字の並びを w で越えた先
}

// 中央のポップアップに出したテキストの部品の中で popupKeys のキーを打つと、view/key の cursor に、打った時点のカーソルの行と
// 行の中のバイトを入れる。マクロの再生中の Sync のキー（view/keySync）にも入れる。一覧の部品の view/key には入れない。
//
// req: FR-412
func TestViewKeyTextCursorPopup(t *testing.T) {
	h := start(t, Config{Extensions: fakeSpecs(t)})
	h.keys(":fake.popup wtext<CR>")
	h.eventually("テキストのポップアップ", func() bool {
		return h.e.float != nil && h.e.float.ext == "fake" && h.e.float.kind == floatText && h.e.float.focused
	})
	var view uint64
	h.e.do(func() { view = h.e.float.id })
	h.waitPopupOpened(view)
	for _, c := range textCursorCases {
		h.keys(c.keys)
		h.waitMessage(fmt.Sprintf("view %d kind=3 item= key=fake.pick %s", view, c.want))
	}

	// 再生中の Sync のキー（zy）は view/keySync で送り、同じく打った時点の位置を入れる。
	h.keys("qa0zyq")
	h.waitMessage(fmt.Sprintf("view %d kind=3 item= key=fake.yank cursor=0:0", view))
	h.keys("G@a")
	h.waitMessage(fmt.Sprintf("view %d kind=3 item= key=fake.yank cursor=2:0 sync", view))

	// 一覧の部品の view/key には cursor を入れない。
	h.keys("<Esc>:fake.popup list<CR>")
	h.eventually("一覧のポップアップ", func() bool { return h.e.float != nil && h.e.float.kind == floatList })
	h.e.do(func() { view = h.e.float.id })
	h.waitPopupOpened(view)
	h.keys("x")
	h.waitMessage(fmt.Sprintf("view %d kind=3 item=one key=fake.pick", view))
	if m := h.message(); strings.Contains(m, "cursor=") {
		t.Errorf("一覧の view/key に cursor が入った: %q", m)
	}
}

// 切り替えの部品のテキストの子の中で打ったキーの view/key にも、子の ID と一緒にカーソルの位置を入れる。
// 一覧の子と木の子には入れない。
//
// req: FR-412
func TestViewKeyTextCursorSwitcher(t *testing.T) {
	h := startSwitcher(t)
	view := openSwitcher(t, h, "switcher")
	h.keys("L")
	h.settle()
	h.keys("x")
	h.waitSeen(fmt.Sprintf("view %d kind=3 item=one key=fake.pick child=list", view))
	if h.seen("child=list cursor=") {
		t.Error("一覧の子の view/key に cursor が入った")
	}
	h.keys("]v")
	h.settle()
	h.keys("$x")
	h.waitSeen(fmt.Sprintf("view %d kind=3 item= key=fake.pick child=out cursor=0:4", view))
}

// 分割したペイン（pane/open）に出したテキストの部品の中で、部品の client から popupKeys のキーを打つと、
// view/key の cursor に、打った時点のカーソルの位置を入れる。
//
// req: FR-412
func TestViewKeyTextCursorPane(t *testing.T) {
	var calls muxCalls
	cfg := Config{Extensions: fakeSpecs(t)}
	calls.config(&cfg)
	h := start(t, cfg)
	peer := h.attach(ClientInfo{ID: 2, Pane: "%9"})
	peer.keys(":fake.pane wtext<CR>")
	h.eventually("OpenPane", func() bool { _, ok := calls.last(true); return ok })
	call, _ := calls.last(true)
	h.waitPaneOpened(call.view)
	comp := h.attachComponent(call.view, true)
	comp.waitScreen("end")
	for _, c := range textCursorCases {
		comp.keys(c.keys)
		h.waitMessage(fmt.Sprintf("view %d kind=3 item= key=fake.pick %s", call.view, c.want))
	}
}
