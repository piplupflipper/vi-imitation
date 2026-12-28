package editor

import (
	"fmt"
	"os"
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
		return h.floatInLoop() != nil && h.floatInLoop().ext == "fake" && h.floatInLoop().kind == floatText && h.floatInLoop().focused
	})
	var view uint64
	h.e.do(func() { view = h.floatInLoop().id })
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
	h.eventually("一覧のポップアップ", func() bool { return h.floatInLoop() != nil && h.floatInLoop().kind == floatList })
	h.e.do(func() { view = h.floatInLoop().id })
	h.waitPopupOpened(view)
	h.keys("x")
	h.waitMessage(fmt.Sprintf("view %d kind=3 item=one key=fake.pick", view))
	if m := h.message(); strings.Contains(m, "cursor=") {
		t.Errorf("一覧の view/key に cursor が入った: %q", m)
	}
}

// view/key の seq は、位置を数えた中身を置いた view/update の Seq である（開いたときの中身は 0 で省く）。拡張機能が描き直しの
// view/update を送る前に打ったキーは、前の中身の位置と前の Seq で届き、描き直した後に打ったキーは、新しい中身の位置と新しい Seq で届く。
// 描き直した後のカーソルは前と同じバイトに置き、全角の文字の途中なら文字の先頭へ、短くなった行なら最後の文字の先頭へ寄せる
// （PR #645 のレビューの必須 1 と推奨 1）。
//
// req: FR-412
func TestViewKeyTextCursorRedraw(t *testing.T) {
	h := start(t, Config{Extensions: fakeSpecs(t)})
	release := func(n int) {
		t.Helper()
		path := fakeReleasePath(os.Getpid(), fmt.Sprint("redraw", n))
		t.Cleanup(func() { _ = os.Remove(path) })
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	h.keys(":fake.popup wtext<CR>")
	h.eventually("テキストのポップアップ", func() bool {
		return h.floatInLoop() != nil && h.floatInLoop().ext == "fake" && h.floatInLoop().kind == floatText && h.floatInLoop().focused
	})
	var view uint64
	h.e.do(func() { view = h.floatInLoop().id })
	h.waitPopupOpened(view)

	// zr で描き直しを頼んだが、拡張機能がまだ送っていない間の x は、前の中身（Seq 0）の位置で届く。
	h.keys("$zrx")
	h.waitMessage(fmt.Sprintf("view %d kind=3 item= key=fake.pick cursor=0:10", view))
	release(1)
	h.eventually("1 回目の描き直し", func() bool { return popupText(h.e) == "abcdeあいう\nxy" })
	// 0:10 は、新しい中身では全角の文字（い。8〜10 バイト）の途中なので、文字の先頭の 8 に寄る。
	h.keys("x")
	h.waitMessage(fmt.Sprintf("view %d kind=3 item= key=fake.pick seq=1 input= cursor=0:8", view))
	// 描き直しが無いまま打ったキーは、同じ Seq で届く。
	h.keys("jx")
	h.waitMessage(fmt.Sprintf("view %d kind=3 item= key=fake.pick seq=1 input= cursor=1:1", view))

	h.keys("kzr")
	h.waitMessage(fmt.Sprintf("view %d kind=3 item= key=fake.redraw seq=1 input= cursor=0:8", view))
	release(2)
	h.eventually("2 回目の描き直し", func() bool { return popupText(h.e) == "ab" })
	// 短くなった行では、最後の文字の先頭に寄る。
	h.keys("x")
	h.waitMessage(fmt.Sprintf("view %d kind=3 item= key=fake.pick seq=2 input= cursor=0:1", view))
}

// Markdown の部品の cursor は、本体が除いたコードの囲みの行も数えた元の Text の行で、色の範囲（Highlights）と同じ数え方である。
// 元の Text に当たる行が無い所（囲みの行しか無いときに本体が置いた空の行）では cursor を省く（PR #645 のレビューの必須 2）。
//
// req: FR-412
func TestViewKeyTextCursorMarkdown(t *testing.T) {
	h := start(t, Config{Extensions: fakeSpecs(t)})
	open := func(kind string) uint64 {
		t.Helper()
		var prev uint64
		h.e.do(func() {
			if h.floatInLoop() != nil {
				prev = h.floatInLoop().id
			}
		})
		h.keys(":fake.popup " + kind + "<CR>")
		h.eventually(kind, func() bool {
			return h.floatInLoop() != nil && h.floatInLoop().id != prev && h.floatInLoop().ext == "fake" && h.floatInLoop().kind == floatText && h.floatInLoop().focused
		})
		var view uint64
		h.e.do(func() { view = h.floatInLoop().id })
		h.waitPopupOpened(view)
		return view
	}
	view := open("mdtext")
	if got := popupText(h.e); got != "foo.py\nbar.py" {
		t.Fatalf("Markdown の部品の中身 = %q", got)
	}
	h.keys("x")
	h.waitMessage(fmt.Sprintf("view %d kind=3 item= key=fake.pick cursor=1:0", view))
	h.keys("G$x")
	h.waitMessage(fmt.Sprintf("view %d kind=3 item= key=fake.pick cursor=3:5", view))

	h.keys("<Esc>")
	view = open("mdfence")
	h.keys("x")
	h.waitMessage(fmt.Sprintf("view %d kind=3 item= key=fake.pick", view))
	if m := h.message(); strings.Contains(m, "cursor=") {
		t.Errorf("元の行が無い所の view/key に cursor が入った: %q", m)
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
