package editor

import (
	"errors"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
	"github.com/piplupflipper/vi-imitation/internal/rpc"
)

// setRegister は、レジスター name にキーの列 keys を入れる。
func (h *harness) setRegister(name rune, keys string) {
	h.e.do(func() { h.e.cur.state.Registers().Set(name, command.Register{Text: keys}) })
}

// waitReplayStopped は、再生が待ちを含めて止まるまで待つ（上限 60 秒）。
func (h *harness) waitReplayStopped(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for {
		var pending bool
		h.e.do(func() { pending = h.e.replayPending() })
		if !pending {
			h.settle()
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("再生が止まらない")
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
	h.setRegister('a', " flbeta\rj@a")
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
// 空の一覧（入力に一致する項目が無い）は答えた一覧として選ばないので、期限まで待つ。続くキー（j）は働かない（#676）。
// <C-c> は、一覧を待つ間でも再生を止める。
//
// req: FR-19, FR-106
func TestFinderSelectReplayListTimeout(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "a1\nb2\n"})
	h := start(t, Config{WorkDir: dir, Extensions: fakeSpecs(t), ReplayTimeout: 2 * time.Second}, "a.txt")
	h.setRegister('a', ":fake.syncfinder\rzz\rj")
	h.keys("@a")
	h.waitReplayStopped(t)
	var shown bool
	var base int
	h.e.do(func() {
		shown = h.shownPrefix("再生の途中で拡張機能 fake のファインダーの一覧を 2s 待ったので、再生を止めました")
		if f := h.e.float; f != nil {
			base = f.base.state.Cursor().Line
		}
	})
	if !shown {
		t.Errorf("期限で止めた知らせが無い（message %q）", h.message())
	}
	if base != 0 {
		t.Errorf("期限の後の行 = %d（j は働かないはず）", base+1)
	}
	// 止めた後に一覧が届いても選ばない。<Esc> で閉じて元のタブへ戻る。
	h.keys("<Esc>")
	h.eventually("閉じたファインダー", func() bool { return h.e.float == nil })
	if line := h.cursor().Line; line != 0 {
		t.Errorf("閉じた後の行 = %d", line+1)
	}

	h.setRegister('b', ":fake.syncfinder\rzz\rj")
	h.e.do(func() { h.e.cfg.ReplayTimeout = time.Minute })
	h.keys("@b")
	h.eventually("一覧の待ち", func() bool { return h.e.replayPending() })
	h.keys("<C-c>")
	h.waitReplayStopped(t)
	if msg := h.message(); msg != "中断しました" {
		t.Errorf("<C-c> の後: message = %q", msg)
	}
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
	h.setRegister('a', ":fake.syncfinder\rch\rj")
	h.keys("@a")
	h.waitReplayStopped(t)
	h.e.do(func() {
		if !h.shownPrefix("再生の途中で拡張機能 fake の view/selectSync の結果を 2s 待ったので、再生を止めました") {
			t.Errorf("期限で止めた知らせが無い（message %q）", h.e.message.Text)
		}
	})
	h.keys("<Esc>")
	h.eventually("閉じたファインダー", func() bool { return h.e.float == nil })
	if line := h.cursor().Line; line != 0 {
		t.Errorf("期限の後の行 = %d（j は働かないはず）", line+1)
	}

	// 入力 f:cherr で cherry を選ぶと、応答せずに終わる。
	h.setRegister('a', ":fake.syncfinder\rcherr\rj")
	h.keys("@a")
	h.waitReplayStopped(t)
	h.eventually("終わった拡張機能の知らせ", func() bool {
		return h.shownPrefix("拡張機能 fake の view/selectSync は使えません")
	})
	h.eventually("閉じたファインダー", func() bool { return h.e.float == nil })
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
	h.setRegister('a', ":fake.syncfinder\rdie\rj")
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
