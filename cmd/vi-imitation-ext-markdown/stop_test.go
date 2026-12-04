package main

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
)

// largeMarkdown は、n 個の節の Markdown を返す。tree-sitter が解析の途中で進み具合の関数を呼ぶ大きさにするのに使う。
func largeMarkdown(n int) string {
	var sb strings.Builder
	for i := range n {
		fmt.Fprintf(&sb, "## 節 %d\n\nこれは **強調** と `コード` の段落 %d で、[リンク](https://example.com/%d) を含む。\n\n", i, i, i)
	}
	return sb.String()
}

// TestApplyEditsCancel は、document の cancel が真を返したら、applyEdits が残りの編集を適用せずに errCancelled を返すことを確かめる（#556）。
//
// req: FR-387
func TestApplyEditsCancel(t *testing.T) {
	d := newTestDocument(t, "# a\n")
	calls := 0
	d.cancel = func() bool {
		calls++
		return calls > 2
	}
	edits := make([]ext.Edit, 10)
	for i := range edits {
		edits[i] = ext.Edit{Range: ext.Range{Start: ext.Position{Line: 0, Byte: 2}, End: ext.Position{Line: 0, Byte: 2}}, Text: "x"}
	}
	if err := d.applyEdits(edits); !errors.Is(err, errCancelled) {
		t.Fatalf("applyEdits = %v, want errCancelled", err)
	}
	if got, want := string(d.text()), "# xxa\n"; got != want {
		t.Errorf("text = %q, want %q (only the edits before the cancel)", got, want)
	}
}

// TestParseCancel は、パーサーの取り消しの印（extension.cancelFlag。blockParser が付ける）が立っていたら全文からの解析を途中でやめて構文木を持たないことと、
// パーサーの途中の状態を捨て、印を下ろした後に同じパーサーで解析した別の全文が、途中でやめた解析の続きに混ざらないことを確かめる。
//
// req: FR-387
func TestParseCancel(t *testing.T) {
	g := testGrammars(t)
	x := newExtension()
	t.Cleanup(x.close)
	atomic.StoreUintptr(x.cancelFlag, 1)
	d := newDocument(x.blockParser(g.block), largeMarkdown(5000), nil)
	t.Cleanup(d.close)
	if d.tree != nil {
		t.Fatal("tree is not nil after a cancelled parse")
	}
	// 同じパーサーで、別の全文を解析し直す。
	atomic.StoreUintptr(x.cancelFlag, 0)
	small := "# a\n\n- b\n"
	d.reset(small)
	want := newTestDocument(t, small)
	if g, w := d.tree.RootNode().ToSexp(), want.tree.RootNode().ToSexp(); g != w {
		t.Errorf("tree after a cancelled parse differs\n got: %s\nwant: %s", g, w)
	}
}

// TestStopDuringProcess は、解析の goroutine が job を処理している途中で止まるよう知らせると、
// 残りの編集を適用せず、描いたものも送らずに戻ることを確かめる。
// 本体が終わって接続が切れた後に、溜まった編集を処理し終えるまで拡張機能が残らないようにするためである（#556）。
//
// req: FR-387
func TestStopDuringProcess(t *testing.T) {
	env, src := realGrammar(t)
	testGrammars(t)
	var (
		mu      sync.Mutex
		hold    bool
		entered = make(chan struct{})
		release = make(chan struct{})
	)
	h := connectWith(t, ext.APIVersion, "", func(x *extension) {
		x.grammarEnv = env
		x.grammarSourceOverride = &src
		x.processHook = func() {
			mu.Lock()
			wait := hold
			hold = false
			mu.Unlock()
			if wait {
				close(entered)
				<-release
			}
		}
	})
	h.open(1, "markdown", largeMarkdown(200))
	h.window(ext.ModeNormal)
	before, _ := h.counts()
	mu.Lock()
	hold = true
	mu.Unlock()
	var edits []ext.Edit
	for range 500 {
		edits = append(edits, ext.Edit{Range: ext.Range{Start: ext.Position{Line: 0, Byte: 0}, End: ext.Position{Line: 0, Byte: 0}}, Text: "x"})
	}
	if err := h.conn.Notify(ext.MethodBufferChange, ext.BufferChangeParams{Buffer: 1, FromVersion: 1, ToVersion: 2, Edits: edits}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(testTimeout):
		t.Fatal("解析の goroutine が job を取り出さない")
	}
	// close と同じく止まるよう知らせてから、処理を続けさせる。
	x := h.x
	close(x.stop)
	close(release)
	select {
	case <-x.done:
	case <-time.After(testTimeout):
		t.Fatal("止まるよう知らせた後も、解析の goroutine が戻らない")
	}
	// 解析の goroutine が書いた通知は、この ping の応答より前に届く（sync の doc）。
	if err := h.call(ext.MethodPing, nil, nil); err != nil {
		t.Fatal(err)
	}
	if after, _ := h.counts(); after != before {
		t.Errorf("止まるよう知らせた後に decoration/set を %d 回送った, want 0", after-before)
	}
	if s := x.docs[1]; s != nil && strings.HasPrefix(string(s.doc.text()), strings.Repeat("x", len(edits))) {
		t.Error("止まるよう知らせた後も、残りの編集を適用した")
	}
	// 後始末（connectWith の Cleanup の close）が stop を二度閉じないように作り直す。解析の goroutine は戻っている。
	x.stop = make(chan struct{})
}
