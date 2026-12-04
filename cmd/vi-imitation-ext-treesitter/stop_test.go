package main

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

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

// TestParseCancel は、document の cancel が真を返したら、全文からの解析を途中でやめて構文木を持たないことと、
// 同じ言語のパーサーで次に解析した別の全文が、途中でやめた解析の続きに混ざらないことを確かめる。
//
// req: FR-387
func TestParseCancel(t *testing.T) {
	h := newTestHighlighter(t)
	big := largeJSON(20000)
	d := newDocument(h.langs["json"], big, func() bool { return true })
	if d.tree != nil {
		d.close()
		t.Fatal("tree is not nil after a cancelled parse")
	}
	if err := d.reset(big); !errors.Is(err, errCancelled) {
		t.Errorf("reset = %v, want errCancelled", err)
	}
	// 同じ *language のパーサーで、別の全文を解析する。途中の状態を捨てていなければ、前の全文の続きの木になる。
	small := `{"a": [1, 2]}`
	got := parse(t, h, "json", small)
	other := newTestHighlighter(t)
	want := parse(t, other, "json", small)
	if g, w := dumpTree(got.tree), dumpTree(want.tree); g != w {
		t.Errorf("tree after a cancelled parse differs\n got: %s\nwant: %s", g, w)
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

// TestServeManyEdits は、maxIncrementalEdits を超える編集が 1 回の buffer/change に並んだときも、
// 届く一覧が、編集の後の全文を全文から解析した一覧と一致することを確かめる（全文から解析し直す経路。#556）。
//
// req: FR-35
func TestServeManyEdits(t *testing.T) {
	conn, got := connect(t)
	text := largeJSON(200)
	if err := conn.Notify(ext.MethodBufferOpen, ext.BufferOpenParams{Buffer: 1, Version: 1, FileType: "json", Text: text}); err != nil {
		t.Fatal(err)
	}
	receive(t, got)
	// :%s/a/あ/g と同じ形の編集を、逐次の数え方で並べる（行 i の最初の "a" を "あ" に）。
	var edits []ext.Edit
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		if j := strings.IndexByte(l, 'a'); j >= 0 {
			edits = append(edits, ext.Edit{Range: ext.Range{Start: ext.Position{Line: i, Byte: j}, End: ext.Position{Line: i, Byte: j + 1}}, Text: "あ"})
		}
	}
	if len(edits) <= maxIncrementalEdits {
		t.Fatalf("test needs more than %d edits, have %d", maxIncrementalEdits, len(edits))
	}
	if err := conn.Notify(ext.MethodBufferChange, ext.BufferChangeParams{Buffer: 1, FromVersion: 1, ToVersion: 2, Edits: edits}); err != nil {
		t.Fatal(err)
	}
	p := receive(t, got)
	after := applyText(text, edits)
	h := newTestHighlighter(t)
	if want := parse(t, h, "json", after).decorations(); p.Version != 2 || !slices.Equal(p.Decorations, want) {
		t.Errorf("version %d, decorations equal = %v, want version 2 and equal", p.Version, slices.Equal(p.Decorations, want))
	}
}
