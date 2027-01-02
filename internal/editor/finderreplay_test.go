package editor

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
	"github.com/piplupflipper/vi-imitation/internal/rpc"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// setMacro は、レジスター a にキーの列 keys を入れる（@a で再生する）。
func (h *harness) setMacro(keys string) {
	h.e.do(func() { h.cur().state.Registers().Set('a', command.Register{Text: keys}) })
}

// waitReplayStopped は、送ったキーがすべて処理され、再生が待ちを含めて止まるまで待つ（上限 60 秒）。
// 条件は settle と同じで、上限だけが違う。keys は端末の入力へ送るだけなので、呼んだ時点では再生がまだ始まっていないことが多い。
// 再生の待ち（replayPending）だけを見て settle へ進むと、再生の全体を settle の上限（10 秒）で待つことになる（#832）。
func (h *harness) waitReplayStopped(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for {
		var stopped bool
		h.e.do(func() { stopped = h.e.forwarded.Load() == h.sent && h.e.keys.empty() && !h.e.replayPending() })
		if stopped {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("再生が止まらない（text=%q, message=%q）", h.text(), h.message())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// ファインダーの <CR> の待ちを挟む再帰のマクロ（<Space>flbeta<CR>j@a）は、待ちを挟まない再帰と同じく入れ子の上限（maxPlayDepth）で止まる。
// 待つ前の入れ子の深さを続き（ContinueReplay）が引き継ぐためである。<C-c> を打てば、上限より前に止まる（dev-cycle 2.2。#676）。
//
// req: FR-05, FR-19, FR-106
func TestFinderSelectRecursiveMacroStops(t *testing.T) {
	spec := buildFinder(t)
	dir := writeFiles(t, map[string]string{"a.txt": "one\nbeta line\nafter\n"})
	h := start(t, Config{WorkDir: dir, Extensions: []exthost.Spec{spec}, Options: noIcons}, "a.txt")
	h.setMacro(" flbeta\rj@a")
	var before, after uint64
	h.e.do(func() { before = h.e.floatSeq })
	h.keys("@a")
	h.waitReplayStopped(t)
	h.e.do(func() { after = h.e.floatSeq })
	if n := after - before; n < 90 || n > 101 {
		t.Errorf("上限: ファインダーを %d 回開いた（約 %d 回で止まるはず）", n, 100)
	}
	if got, line := h.text(), h.cursor().Line; got != "one\nbeta line\nafter" || line != 2 {
		t.Errorf("上限の後: %q、行 %d", got, line+1)
	}

	// <C-c> は、待ちの途中でも再生を止める。
	h.keys("gg@a")
	h.eventually("再生の待ち", func() bool { return h.e.replayPending() })
	h.keys("<C-c>")
	h.waitReplayStopped(t)
	var again uint64
	h.e.do(func() { again = h.e.floatSeq })
	if n := again - after; n >= 90 {
		t.Errorf("<C-c>: ファインダーを %d 回開いた（中断で止まらなかった）", n)
	}
}

// 再生中のファインダーの <CR> が、答えた一覧を待つ間に再生の期限（Config.ReplayTimeout）を超えたら、その位置で再生を止めて知らせる。
// 続くキー（j）は働かず、待つ間に打ったキーは捨てる（開いたままのファインダーの入力の行に入れない）。止めた後に今の入力に答えた一覧が
// 届いても選ばない。<C-c> は、一覧を待つ間でもすぐに再生を止める（#676。PR #694 のレビューの必須 2 と推奨 2）。
//
// req: FR-19, FR-106
func TestFinderSelectReplayListTimeout(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "a1\nb2\n"})
	h := start(t, Config{WorkDir: dir, Extensions: fakeSpecs(t), ReplayTimeout: 2 * time.Second}, "a.txt")
	// fake は、入力 f:hold に一覧を返さない。
	h.setMacro(":fake.syncfinder\rhold\rj")
	h.keys("@a")
	h.eventually("一覧の待ち", func() bool { return h.e.replayPending() })
	h.keysQueued("xy")
	h.waitReplayStopped(t)
	var shown bool
	var base int
	var input string
	var selections uint64
	h.e.do(func() {
		shown = h.shownPrefix("再生の途中で拡張機能 fake のファインダーの一覧を 2s 待ったので、再生を止めました")
		if f := h.floatInLoop(); f != nil {
			base, input = f.base.state.Cursor().Line, f.bs.buf.Line(0)
		}
		selections = h.e.execGrants.seq
	})
	if !shown {
		t.Errorf("期限で止めた知らせが無い（message %q）", h.message())
	}
	if base != 0 || input != "f:hold" {
		t.Errorf("期限の後: 行 %d、入力の行 %q（j は働かず、待つ間の xy は捨てるはず）", base+1, input)
	}
	// 止めた後に今の入力に答えた一覧が届いても選ばない。
	h.e.do(func() {
		f := h.floatInLoop()
		h.e.viewUpdate(&exthost.ViewUpdate{Extension: "fake", Params: ext.ViewUpdateParams{
			View: ext.ViewID(f.id), Seq: f.inputSeq, Component: ext.ViewComponent{Kind: ext.ViewFinder, Items: []ext.ViewItem{{ID: "a", Label: "apple"}}},
		}})
	})
	h.settle()
	h.e.do(func() {
		if h.e.execGrants.seq != selections {
			t.Errorf("止めた後に届いた一覧で選んだ")
		}
	})
	h.keys("<Esc>")
	h.eventually("閉じたファインダー", func() bool { return h.floatInLoop() == nil })
	if line := h.cursor().Line; line != 0 {
		t.Errorf("閉じた後の行 = %d", line+1)
	}

	// 閉じた知らせが遅れて届くと、fake の出すメッセージが「中断しました」を上書きする（#1161）。
	h.eventually("閉じた知らせ", func() bool { return h.shownPrefix("view 1 kind=0") })

	h.e.do(func() { h.e.cfg.ReplayTimeout = time.Minute })
	h.keys("@a")
	// :fake.syncfinder の応答の待ちでなく、開いたファインダーの一覧の待ちになってから打つ。
	h.eventually("一覧の待ち", func() bool { w := h.e.view.replay; return w != nil && w.selecting && w.params == nil })
	t0 := time.Now()
	h.keys("<C-c>")
	h.waitReplayStopped(t)
	if d := time.Since(t0); d > 10*time.Second {
		t.Errorf("<C-c> から止まるまで %v かかった（すぐに止まるはず）", d)
	}
	if msg := h.message(); msg != "中断しました" {
		t.Errorf("<C-c> の後: message = %q", msg)
	}
}

// 再生中のファインダーの <CR> は、拡張機能が候補を足している途中（view/update の Loading）の空の一覧では確定せず、
// 足し終えた一覧が届いてから選ぶ（rg の検索のように、最初に空の一覧が届いた後に項目が届く入力。PR #694 のレビューの裁定要 1）。
//
// req: FR-19, FR-106
func TestFinderSelectReplayWaitsLoading(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "a1\nb2\n"})
	h := start(t, Config{WorkDir: dir, Extensions: fakeSpecs(t), ReplayTimeout: 30 * time.Second}, "a.txt")
	h.setMacro(":fake.syncfinder\rprog\r")
	h.keys("@a")
	h.waitReplayStopped(t)
	shown := func(s string) bool {
		return slices.ContainsFunc(h.e.msgHistory, func(m ui.Message) bool { return strings.Contains(m.Text, s) })
	}
	h.eventually("足し終えた一覧の項目の選択", func() bool { return shown("kind=1 item=c key= seq=0 input=f:prog") })
	h.e.do(func() {
		if shown("kind=1 item=a key=") || shown("kind=1 item= key=") {
			t.Errorf("足している途中の一覧で選んだ")
		}
	})
}

// <CR> の時点で、今の入力に答えた一覧が既に届いていても、それが候補を足している途中（loading）の空の一覧なら、再生中の <CR> は
// 確定せずに、足し終えた一覧が届いてから選ぶ（PR #694 の再レビューで、finderKey の側の条件を外しても落ちるテストが無かった）。
//
// req: FR-19, FR-106
func TestFinderSelectReplayLoadingAtEnter(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "a1\nb2\n"})
	h := start(t, Config{WorkDir: dir, Extensions: fakeSpecs(t), ReplayTimeout: 30 * time.Second}, "a.txt")
	// fake は、開いた直後の入力に loading の空の一覧を送ってから応答し、300 ms 後に cherry の一覧を送る。入力は変えずに <CR> を打つ。
	h.setMacro(":fake.syncfinder loading\r\r")
	h.keys("@a")
	h.waitReplayStopped(t)
	shown := func(s string) bool {
		return slices.ContainsFunc(h.e.msgHistory, func(m ui.Message) bool { return strings.Contains(m.Text, s) })
	}
	h.eventually("足し終えた一覧の項目の選択", func() bool { return shown("kind=1 item=c key= seq=0 input=f:") })
	h.e.do(func() {
		if shown("kind=1 item= key=") {
			t.Errorf("足している途中の空の一覧で選んだ")
		}
	})
}

// <CR> の時点で、今の入力に答えた一覧が既に届いていて、それが候補を足している途中（loading）の空でない一覧なら、再生中の <CR> は
// 途中の項目を選ばずに、loading が偽の一覧が届いてから選ぶ（PR #694 の 3 回目のレビューの推奨。finderKey の側の、空でない途中の一覧の条件）。
//
// req: FR-19, FR-106
func TestFinderSelectReplayLoadingItemsAtEnter(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "a1\nb2\n"})
	h := start(t, Config{WorkDir: dir, Extensions: fakeSpecs(t), ReplayTimeout: 30 * time.Second}, "a.txt")
	// fake は、開いた直後の入力に apple だけの loading の一覧を送ってから応答し、300 ms 後に cherry だけの一覧を送る。
	h.setMacro(":fake.syncfinder loadingitems\r\r")
	h.keys("@a")
	h.waitReplayStopped(t)
	shown := func(s string) bool {
		return slices.ContainsFunc(h.e.msgHistory, func(m ui.Message) bool { return strings.Contains(m.Text, s) })
	}
	h.eventually("足し終えた一覧の項目の選択", func() bool { return shown("kind=1 item=c key= seq=0 input=f:") })
	h.e.do(func() {
		if shown("kind=1 item=a key=") {
			t.Errorf("足している途中の一覧の項目を選んだ")
		}
	})
}

// pane/open の中央のポップアップ（選んだら本体が閉じる closeOnSelect）のファインダーでも、再生中の <CR> は、拡張機能が選んだ項目を
// 開き終えるまで待ってから、続くキー（j）を開いた先で働かせる。閉じてバッファが替わっても、待ちを State へ返すためである（#676）。
//
// req: FR-19, FR-106
func TestFinderSelectReplayCloseOnSelect(t *testing.T) {
	opened := fakeOpenedPath(os.Getpid())
	if err := os.WriteFile(opened, []byte("o1\no2\no3\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(opened) })
	dir := writeFiles(t, map[string]string{"a.txt": "a1\nb2\nc3\n"})
	h := start(t, Config{WorkDir: dir, Extensions: fakeSpecs(t), ReplayTimeout: 30 * time.Second}, "a.txt")
	// fake は、banana（b）を選ぶと opened を開き終えてから応答する。入力を変えずに <C-n> で banana へ移って <CR> を打つので、
	// 一覧は今の入力に答えていて、<CR> の処理の中で選んで閉じる（バッファが替わる）。
	h.setMacro(":fake.syncfinder pane\r\x0e\rj")
	h.keys("@a")
	h.waitReplayStopped(t)
	h.eventually("開いた先", func() bool { return h.floatInLoop() == nil && h.cur().path == opened })
	if line := h.cursor().Line; line != 1 {
		t.Errorf("開いた先の行 = %d（開いた後に j が働いて 2 行目のはず）", line+1)
	}
	h.e.do(func() {
		if got := h.e.findPath(filepath.Join(dir, "a.txt")).view.state.Cursor().Line; got != 0 {
			t.Errorf("a.txt の行 = %d（j は開く前の a.txt で働かないはず）", got+1)
		}
	})
}

// 再生中のファインダーの <CR> で送った view/selectSync に拡張機能が応答しなければ、再生の期限で止めて知らせる。
// 拡張機能が応答の前に終わったら、その位置で止めて知らせる。一覧を待つ間に終わったら（ファインダーが閉じた）、止めて知らせる（#676）。
// どの場合も、続くキー（j）は働かない。
//
// req: FR-19, FR-106
func TestFinderSelectReplayNoAnswer(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "a1\nb2\nc3\n"})
	h := start(t, Config{WorkDir: dir, Extensions: fakeSpecs(t), ReplayTimeout: 2 * time.Second}, "a.txt")
	// fake は、入力 f:ch で cherry を選ぶと応答しない。
	h.setMacro(":fake.syncfinder\rch\rj")
	h.keys("@a")
	h.waitReplayStopped(t)
	h.e.do(func() {
		if !h.shownPrefix("再生の途中で拡張機能 fake の view/selectSync の結果を 2s 待ったので、再生を止めました") {
			t.Errorf("期限で止めた知らせが無い（message %q）", h.messageInLoop().Text)
		}
	})
	h.keys("<Esc>")
	h.eventually("閉じたファインダー", func() bool { return h.floatInLoop() == nil })
	if line := h.cursor().Line; line != 0 {
		t.Errorf("期限の後の行 = %d（j は働かないはず）", line+1)
	}

	// 入力 f:cherr で cherry を選ぶと、応答せずに終わる。
	h.setMacro(":fake.syncfinder\rcherr\rj")
	h.keys("@a")
	h.waitReplayStopped(t)
	h.eventually("終わった拡張機能の知らせ", func() bool {
		return h.shownPrefix("拡張機能 fake の view/selectSync は使えません")
	})
	h.eventually("閉じたファインダー", func() bool { return h.floatInLoop() == nil })
	if line := h.cursor().Line; line != 0 {
		t.Errorf("拡張機能が終わった後の行 = %d（j は働かないはず）", line+1)
	}
}

// 再生中のファインダーの <CR> が答えた一覧を待つ間に拡張機能が終わったら（ファインダーが閉じた）、止めて知らせる（#676）。
//
// req: FR-19, FR-106
func TestFinderSelectReplayExtDiesWhileListing(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "a1\nb2\nc3\n"})
	h := start(t, Config{WorkDir: dir, Extensions: fakeSpecs(t), ReplayTimeout: 30 * time.Second}, "a.txt")
	// fake は、<CR> の input/change（f:die）で、一覧を返さずに終わる。
	h.setMacro(":fake.syncfinder\rdie\rj")
	h.keys("@a")
	h.waitReplayStopped(t)
	h.eventually("一覧を待つ間に閉じた知らせ", func() bool {
		return h.shownPrefix("拡張機能 fake のファインダーが、選ぶ前に閉じたので、再生を止めました")
	})
	if line := h.cursor().Line; line != 0 {
		t.Errorf("一覧を待つ間に終わった後の行 = %d（j は働かないはず）", line+1)
	}
}

// view/selectSync を知らない拡張機能（API 0.43.0 までの ext/server で作ったもの）が MethodNotFound で答えたら、
// view/select を送り直して、待たずに再生を続ける（0.43.0 までの本体と同じ）。ほかの誤りは、その操作の失敗として知らせる（#676）。
//
// req: FR-19, FR-106
func TestFinderSelectAnswerErr(t *testing.T) {
	h := start(t, Config{Extensions: fakeSpecs(t)})
	h.e.do(func() {
		f := &floatState{ext: "fake", id: 1}
		w := &replayWait{ref: editcmd.Ref{Extension: "fake", ID: ext.MethodViewSelectSync}, float: f, selecting: true}
		notFound := &rpc.Error{Code: rpc.CodeMethodNotFound, Message: "method not found: view/selectSync"}
		if err := h.e.selectAnswerErr(w, notFound); err == nil || !errors.Is(err, notFound) {
			t.Errorf("送る前の誤り = %v（そのまま返すはず）", err)
		}
		w.params = &ext.ViewSelectParams{View: 1, Item: "a"}
		if err := h.e.selectAnswerErr(w, notFound); err != nil {
			t.Errorf("MethodNotFound = %v（続けるはず）", err)
		}
		other := &rpc.Error{Code: rpc.CodeInternalError, Message: "boom"}
		if err := h.e.selectAnswerErr(w, other); err == nil || !errors.Is(err, other) {
			t.Errorf("ほかの誤り = %v", err)
		}
	})
}
