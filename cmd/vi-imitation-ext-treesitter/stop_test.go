package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
)

// largeJSON は、n 行の JSON の配列を返す。tree-sitter が解析の途中で進み具合の関数を呼ぶ大きさにするのに使う。
func largeJSON(n int) string {
	var sb strings.Builder
	sb.WriteString("[\n")
	for i := range n {
		fmt.Fprintf(&sb, "  {\"name\": \"item %d\", \"value\": %d, \"tags\": [\"a\", \"b\"]},\n", i, i)
	}
	sb.WriteString("  null\n]")
	return sb.String()
}

// TestApplyEditsCancel は、document の cancel が真を返したら、applyEdits が残りの編集を適用せずに errCancelled を返すことを確かめる。
// 溜まった編集を 1 つずつ適用している途中でも、拡張機能が終わるときは待たずにやめるためである（#556）。
//
// req: FR-387
func TestApplyEditsCancel(t *testing.T) {
	h := newTestHighlighter(t)
	d := parse(t, h, "json", `[1, 2, 3]`)
	calls := 0
	d.cancel = func() bool {
		calls++
		return calls > 2
	}
	edits := make([]ext.Edit, 10)
	for i := range edits {
		edits[i] = ext.Edit{Range: ext.Range{Start: ext.Position{Line: 0, Byte: 1}, End: ext.Position{Line: 0, Byte: 1}}, Text: "0"}
	}
	if err := d.applyEdits(edits); !errors.Is(err, errCancelled) {
		t.Fatalf("applyEdits = %v, want errCancelled", err)
	}
	if got, want := string(d.src), `[001, 2, 3]`; got != want {
		t.Errorf("src = %q, want %q (only the edits before the cancel)", got, want)
	}
}

// TestApplyEditsKeepsOldText は、applyEdits が前の全文と行の先頭の表を書き換えないことを確かめる。
// 前の全文と表は treeStore が写さずに持ち、見出しの帯やテキストオブジェクトの goroutine が読む（storedTree の doc）。
// applyEdits は 1 回だけ写してから、その写しをその場で書き換える。
func TestApplyEditsKeepsOldText(t *testing.T) {
	h := newTestHighlighter(t)
	const text = "[1,\n2,\n3]"
	d := parse(t, h, "json", text)
	src, starts := d.src, d.lineStarts
	wantStarts := slices.Clone(starts)
	edits := []ext.Edit{
		{Range: ext.Range{Start: ext.Position{Line: 0, Byte: 1}, End: ext.Position{Line: 1, Byte: 0}}, Text: "10,\n\n"},
		{Range: ext.Range{Start: ext.Position{Line: 3, Byte: 0}, End: ext.Position{Line: 3, Byte: 1}}, Text: "33"},
	}
	if err := d.applyEdits(edits); err != nil {
		t.Fatal(err)
	}
	if string(src) != text || !slices.Equal(starts, wantStarts) {
		t.Errorf("old text = %q, lineStarts = %v; want unchanged %q, %v", src, starts, text, wantStarts)
	}
	if got, want := string(d.src), applyText(text, edits); got != want {
		t.Errorf("text = %q, want %q", got, want)
	}
	if !slices.Equal(d.lineStarts, lineStartsOf(d.src)) {
		t.Errorf("lineStarts = %v, want %v", d.lineStarts, lineStartsOf(d.src))
	}
}

// TestParseCancel は、色付けのパーサーの取り消しの印（highlighter.cancelFlag）が立っていたら、全文からの解析を途中でやめて構文木を持たないことと、
// 印を下ろした後に同じ言語のパーサーで解析した別の全文が、途中でやめた解析の続きに混ざらないことを確かめる。
//
// req: FR-387
func TestParseCancel(t *testing.T) {
	h := newTestHighlighter(t)
	big := largeJSON(20000)
	atomic.StoreUintptr(h.cancelFlag, 1)
	d := newDocument(h.langs["json"], big, nil)
	if d.tree != nil {
		d.close()
		t.Fatal("tree is not nil after a cancelled parse")
	}
	if err := d.reset(big); !errors.Is(err, errCancelled) {
		t.Errorf("reset = %v, want errCancelled", err)
	}
	atomic.StoreUintptr(h.cancelFlag, 0)
	// 同じ *language のパーサーで、別の全文を解析する。途中の状態を捨てていなければ、前の全文の続きの木になる。
	small := `{"a": [1, 2]}`
	got := parse(t, h, "json", small)
	other := newTestHighlighter(t)
	want := parse(t, other, "json", small)
	if g, w := dumpTree(got.tree), dumpTree(want.tree); g != w {
		t.Errorf("tree after a cancelled parse differs\n got: %s\nwant: %s", g, w)
	}
}

// TestDecorationsCancel は、document の cancel が真を返したら、色の一覧を作る計算（クエリの走査、塗り、範囲の組み立て）を
// 途中でやめて nil を返すことを確かめる。20 万行の JSON ではこの計算が数秒かかり、待つと拡張機能が終わるのが遅れる（#556 のレビューの必須 1）。
// cancel を何回目の呼び出しから真にするかを変えて、計算のどの段でもやめることを確かめる。
//
// req: FR-387
func TestDecorationsCancel(t *testing.T) {
	h := newTestHighlighter(t)
	d := parse(t, h, "json", largeJSON(20000))
	calls := 0
	d.cancel = func() bool { calls++; return false }
	if d.decorations() == nil {
		t.Fatal("decorations = nil without cancel")
	}
	total := calls
	if total < 3 {
		t.Fatalf("cancel was called %d times, want the computation to look at it often", total)
	}
	for _, after := range []int{0, total / 2, total - 1} {
		calls = 0
		d.cancel = func() bool { calls++; return calls > after }
		if decs := d.decorations(); decs != nil {
			t.Errorf("cancel after %d of %d calls: decorations = %d ranges, want nil", after, total, len(decs))
		}
	}
}

// TestProcessStopping は、解析の goroutine に止まるよう知らせた後は、process が編集を適用せず、一覧も送らないことを確かめる。
// 本体が終わって接続が切れた後に、溜まった job を処理し終えるまで拡張機能が残らないようにするためである（#556）。
//
// req: FR-387
func TestProcessStopping(t *testing.T) {
	h := newTestHighlighter(t)
	sent := 0
	h.send = func(ext.DecorationSetParams) error { sent++; return nil }
	d := newDocument(h.langs["json"], `[1, 2, 3]`, h.stopping)
	h.docs[1] = d
	close(h.stop)
	edits := []ext.Edit{{Range: ext.Range{Start: ext.Position{Line: 0, Byte: 1}, End: ext.Position{Line: 0, Byte: 2}}, Text: "9"}}
	h.process(1, &job{edits: edits, version: 2})
	if sent != 0 {
		t.Errorf("decoration/set sent %d times after stop, want 0", sent)
	}
	if _, ok := h.docs[1]; ok {
		t.Error("document is kept after a cancelled job")
	}
}

// replaceA は、text の最初の n 行のうち "a" を含む行の最初の "a" を "あ" に置き換える編集を、逐次の数え方で並べて返す（:%s/a/あ/ の形）。
func replaceA(text string, n int) []ext.Edit {
	var edits []ext.Edit
	for i, l := range strings.Split(text, "\n") {
		if len(edits) == n {
			break
		}
		if j := strings.IndexByte(l, 'a'); j >= 0 {
			edits = append(edits, ext.Edit{Range: ext.Range{Start: ext.Position{Line: i, Byte: j}, End: ext.Position{Line: i, Byte: j + 1}}, Text: "あ"})
		}
	}
	return edits
}

// shortLinesJSON は、"a" だけの要素を n 行並べた JSON の配列を返す。maxIncrementalEdits を超える編集を、小さい全文で作るのに使う。
func shortLinesJSON(n int) string {
	return "[\n" + strings.Repeat("\"a\",\n", n) + "null\n]"
}

// manyEditsTimeout は、maxIncrementalEdits を超える編集の一覧が届くのを待つ上限である。
// make check はテストを並べて -cover で流すので、testTimeout より長く取る。
const manyEditsTimeout = 60 * time.Second

// TestServeManyEdits は、1 回の buffer/change の編集の数が maxIncrementalEdits ちょうどなら 1 件ずつ適用し、
// 1 つ超えたら最後の全文から解析し直し（wholeParses で経路を確かめる）、どちらの後も、続く少ない編集を増分で適用できて、
// 届く一覧が、編集の後の全文を全文から解析した一覧と一致することを確かめる（#556）。
//
// req: FR-35
func TestServeManyEdits(t *testing.T) {
	var h *highlighter
	conn, got, _, _ := connectWithProgress(t, func(x *highlighter) { h = x }, nil)
	text := shortLinesJSON(4*maxIncrementalEdits + 10) // 置き換えた行は次から選ばれないので、編集の合計より多く並べる
	if err := conn.Notify(ext.MethodBufferOpen, ext.BufferOpenParams{Buffer: 1, Version: 1, FileType: "json", Text: text}); err != nil {
		t.Fatal(err)
	}
	receive(t, got)
	ref := newTestHighlighter(t)
	v := ext.Version(1)
	for _, step := range []struct {
		n    int
		full bool
	}{
		{maxIncrementalEdits, false},
		{maxIncrementalEdits + 1, true},
		{3, false},
		{2 * maxIncrementalEdits, true},
		{1, false},
	} {
		edits := replaceA(text, step.n)
		if len(edits) != step.n {
			t.Fatalf("test text has only %d lines with a, want %d", len(edits), step.n)
		}
		before := h.wholeParses.Load()
		if err := conn.Notify(ext.MethodBufferChange, ext.BufferChangeParams{Buffer: 1, FromVersion: v, ToVersion: v + 1, Edits: edits}); err != nil {
			t.Fatal(err)
		}
		v++
		p := receiveWithin(t, got, manyEditsTimeout)
		text = applyText(text, edits)
		if full := h.wholeParses.Load() > before; full != step.full {
			t.Errorf("%d edits: reparsed the whole text = %v, want %v", step.n, full, step.full)
		}
		if want := parse(t, ref, "json", text).decorations(); p.Version != v || !slices.Equal(p.Decorations, want) {
			t.Errorf("%d edits: version %d, decorations equal = %v, want version %d and equal", step.n, p.Version, slices.Equal(p.Decorations, want), v)
		}
	}
}

// TestServeResetAndManyEdits は、全文の送り直し（buffer/open）と maxIncrementalEdits を超える編集が 1 つの job にまとまったとき、
// 最後の全文から 1 回だけ解析して、その一覧を送ることを確かめる（#556 のレビューの推奨 4）。
// 解析の goroutine を decoration/set の送信で止めている間に送り直しと編集を送り、1 つの job にまとめさせる。
//
// req: FR-35
func TestServeResetAndManyEdits(t *testing.T) {
	var h *highlighter
	conn, got, _, _ := connectWithProgress(t, func(x *highlighter) { h = x }, nil)
	text := shortLinesJSON(2*maxIncrementalEdits + 10)
	if err := conn.Notify(ext.MethodBufferOpen, ext.BufferOpenParams{Buffer: 1, Version: 1, FileType: "json", Text: text}); err != nil {
		t.Fatal(err)
	}
	receive(t, got)
	// 解析の goroutine は手が空いている（一覧を送り終えた）ので、送る関数を差し替えてよい。
	gate, entered := make(chan struct{}), make(chan struct{})
	var once sync.Once
	send := h.send
	h.send = func(p ext.DecorationSetParams) error {
		once.Do(func() {
			close(entered)
			<-gate
		})
		return send(p)
	}
	one := replaceA(text, 1)
	if err := conn.Notify(ext.MethodBufferChange, ext.BufferChangeParams{Buffer: 1, FromVersion: 1, ToVersion: 2, Edits: one}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(testTimeout):
		t.Fatal("decoration/set of version 2 was not sent")
	}
	resent := applyText(text, one)
	if err := conn.Notify(ext.MethodBufferOpen, ext.BufferOpenParams{Buffer: 1, Version: 3, FileType: "json", Text: resent}); err != nil {
		t.Fatal(err)
	}
	edits := replaceA(resent, maxIncrementalEdits+1)
	if err := conn.Notify(ext.MethodBufferChange, ext.BufferChangeParams{Buffer: 1, FromVersion: 3, ToVersion: 4, Edits: edits}); err != nil {
		t.Fatal(err)
	}
	// ループが送り直しと編集を受け取り、1 つの job に積み終えるまで待つ。
	ctx, cancel := context.WithTimeout(context.Background(), manyEditsTimeout)
	defer cancel()
	if err := conn.Call(ctx, ext.MethodPing, ext.PingParams{}, nil); err != nil {
		t.Fatal(err)
	}
	before := h.wholeParses.Load()
	close(gate)
	if p := receiveWithin(t, got, manyEditsTimeout); p.Version != 2 {
		t.Fatalf("first decoration/set version = %d, want 2", p.Version)
	}
	p := receiveWithin(t, got, manyEditsTimeout)
	if n := h.wholeParses.Load() - before; n != 1 {
		t.Errorf("reparsed the whole text %d times for the reset and the edits, want 1", n)
	}
	ref := newTestHighlighter(t)
	if want := parse(t, ref, "json", applyText(resent, edits)).decorations(); p.Version != 4 || !slices.Equal(p.Decorations, want) {
		t.Errorf("version %d, decorations equal = %v, want version 4 and equal", p.Version, slices.Equal(p.Decorations, want))
	}
}
