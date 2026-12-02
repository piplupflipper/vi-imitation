package editor

import (
	"testing"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// TestShiftGutter は、行番号の列の色の範囲が、範囲の中に行を足すと広がり、前に行を足すと下へずれ、範囲の行を消すと狭まることを確かめる。
func TestShiftGutter(t *testing.T) {
	hs := []ext.GutterHighlight{{StartLine: 3, EndLine: 7, Number: &ext.GutterStyle{Style: "chunk.linenr"}}}
	tests := []struct {
		name       string
		eds        []buffer.Edit
		start, end int
	}{
		{"編集なし", nil, 3, 7},
		{"前に 2 行", []buffer.Edit{edit(0, 0, 0, 0, "a\nb\n")}, 5, 9},
		{"中に 1 行", []buffer.Edit{edit(5, 0, 5, 0, "x\n")}, 3, 8},
		{"後ろに 1 行", []buffer.Edit{edit(8, 0, 8, 0, "x\n")}, 3, 7},
		{"中の 2 行を消す", []buffer.Edit{edit(4, 0, 6, 0, "")}, 3, 5},
		{"全部を消す", []buffer.Edit{edit(2, 0, 9, 0, "")}, 2, 2},
	}
	for _, tt := range tests {
		got := shiftGutter(hs, tt.eds)
		if got[0].StartLine != tt.start || got[0].EndLine != tt.end || got[0].Number != hs[0].Number {
			t.Errorf("%s: %+v, want %d〜%d", tt.name, got[0], tt.start, tt.end)
		}
	}
	if hs[0].StartLine != 3 || hs[0].EndLine != 7 {
		t.Errorf("元の一覧を変えた: %+v", hs[0])
	}
}

// TestGutterSet は、gutter/set の一覧を、diagnostic/set と同じ規則で持ち（古い番号はずらし、新しい番号は捨てる）、
// 編集でずらし、拡張機能の ID の順に並べて描画に渡し、空の一覧と拡張機能の異常な終わりで消すことと、
// 画面の行番号の列に色が付くことを確かめる。
//
// req: FR-347
func TestGutterSet(t *testing.T) {
	h := start(t, Config{TabLine: ui.TabLineMultiple})
	h.keys("ia<CR>b<CR>c<CR>d<Esc>")
	h.settle()
	style := func(s string) *ext.GutterStyle { return &ext.GutterStyle{Style: s} }
	h.e.do(func() {
		e := h.e
		bs := e.cur
		v := ext.Version(bs.buf.Version())
		if e.setGutter("b", ext.GutterSetParams{Buffer: bs.id, Version: v + 1, Highlights: []ext.GutterHighlight{{StartLine: 0, EndLine: 0, Number: style("x")}}}) {
			t.Error("新しい番号の一覧を持った")
		}
		if !e.setGutter("b", ext.GutterSetParams{Buffer: bs.id, Version: v, Highlights: []ext.GutterHighlight{{StartLine: 1, EndLine: 2, Number: style("chunk.linenr")}}}) {
			t.Fatal("今の番号の一覧を持たない")
		}
		// 1 つ前の版（3 行目の d を入れる前）の位置は、今の版へずらす。
		ok := e.setGutter("a", ext.GutterSetParams{Buffer: bs.id, Version: v - 1, Highlights: []ext.GutterHighlight{{StartLine: 3, EndLine: 3, Sign: &ext.GutterStyle{Attr: &ext.TextAttr{Bg: "#102030"}}}}})
		if !ok {
			t.Fatal("覚えている古い番号の一覧を持たない")
		}
		got := bs.uiGutter()
		if len(got) != 2 || got[0].Sign == nil || got[0].Sign.Attr != (ui.Attr{Bg: ui.RGB(0x10, 0x20, 0x30)}) || got[1].Number == nil || got[1].Number.Style != "chunk.linenr" || got[1].StartLine != 1 || got[1].EndLine != 2 {
			t.Errorf("描画に渡す一覧 = %+v, want a then b", got)
		}
	})
	h.keys("ggOz<Esc>")
	h.settle()
	h.e.do(func() {
		bs := h.e.cur
		if g := bs.gutters["b"]; len(g) != 1 || g[0].StartLine != 2 || g[0].EndLine != 3 {
			t.Errorf("行を足した後の範囲 = %+v, want 2〜3", g)
		}
		frame := h.e.frame()
		if len(frame.Gutter) != 2 {
			t.Errorf("Frame.Gutter = %+v", frame.Gutter)
		}
		h.e.clearExtension("a")
		if _, ok := bs.gutters["a"]; ok {
			t.Error("異常で終わった拡張機能の色が残った")
		}
		if !h.e.setGutter("b", ext.GutterSetParams{Buffer: bs.id, Version: ext.Version(bs.buf.Version())}) || len(bs.gutters["b"]) != 0 {
			t.Errorf("空の一覧で消えない: %+v", bs.gutters["b"])
		}
		if f := h.e.frame(); f.Gutter != nil {
			t.Errorf("消した後の Frame.Gutter = %+v", f.Gutter)
		}
	})
}
