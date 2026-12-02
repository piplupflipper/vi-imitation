package editor

import (
	"testing"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// TestShiftGutter は、行番号の列の色の範囲（半開の [3, 8)。行 3〜7）が、範囲の中に行を足すと広がり、前に行を足すと下へずれ、
// 範囲の行を消すと狭まり、範囲の最後の行を消しても次の行へ広がらず（PR #507 のレビューの推奨 3）、範囲の次の行の上に足した行は範囲に入れないことと、
// 行をつなぐ編集と分ける編集で、範囲の行の中身のある行が範囲に残ること（PR #507 の再レビューの必須 1）を確かめる。
// テキストは "L01" から "L10" の 10 行（どの行も 3 バイト）で、編集は Vim のコマンドが本体に作る形（J は改行と次の行の字下げを空白 1 つに置き換える）である。
//
// req: FR-347
func TestShiftGutter(t *testing.T) {
	hs := []ext.GutterHighlight{{StartLine: 3, EndLine: 8, Number: &ext.GutterStyle{Style: "chunk.linenr"}}}
	tests := []struct {
		name       string
		eds        []buffer.Edit
		start, end int
	}{
		{"編集なし", nil, 3, 8},
		{"前に 2 行", []buffer.Edit{edit(0, 0, 0, 0, "a\nb\n")}, 5, 10},
		{"中に 1 行", []buffer.Edit{edit(5, 0, 5, 0, "x\n")}, 3, 9},
		{"最後の行の下に o", []buffer.Edit{edit(7, 1, 7, 1, "\nx")}, 3, 9},
		{"次の行の上に O", []buffer.Edit{edit(8, 0, 8, 0, "x\n")}, 3, 8},
		{"中の 2 行を消す", []buffer.Edit{edit(4, 0, 6, 0, "")}, 3, 6},
		{"最後の行を dd", []buffer.Edit{edit(7, 0, 8, 0, "")}, 3, 7},
		{"全部を消す", []buffer.Edit{edit(2, 0, 9, 0, "")}, 2, 2},
		{"範囲の行だけを消す（空の範囲）", []buffer.Edit{edit(3, 0, 8, 0, "")}, 3, 3},
		{"範囲の 3 行を 3dd（4G3dd）", []buffer.Edit{edit(5, 0, 8, 0, "")}, 3, 5},
		// 行をつなぐ編集。
		{"最後の行を次の行と J", []buffer.Edit{edit(7, 3, 8, 0, " ")}, 3, 8},
		{"最後の行の改行を :s で消す", []buffer.Edit{edit(7, 3, 8, 0, "")}, 3, 8},
		{"最初の行を前の行と kJ", []buffer.Edit{edit(2, 3, 3, 0, " ")}, 2, 7},
		{"範囲の全体を 1 行に 5J（1 つの編集）", []buffer.Edit{edit(3, 3, 7, 0, " L05 L06 L07 ")}, 3, 4},
		{"範囲の全体を 1 行に J を 4 回", []buffer.Edit{edit(3, 3, 4, 0, " "), edit(3, 7, 4, 0, " "), edit(3, 11, 4, 0, " "), edit(3, 15, 4, 0, " ")}, 3, 4},
		{"最後の行から範囲の外の 2 行まで 3J", []buffer.Edit{edit(7, 3, 9, 0, " L09 ")}, 3, 8},
		// 行を分ける編集。
		{"中の行の途中で <CR>", []buffer.Edit{edit(5, 1, 5, 1, "\n")}, 3, 9},
		{"最後の行の途中で <CR>（:s で改行を足すのも同じ形）", []buffer.Edit{edit(7, 1, 7, 1, "\n")}, 3, 9},
		{"次の行の先頭で <CR>", []buffer.Edit{edit(8, 0, 8, 0, "\n")}, 3, 8},
		// 貼り付けと置き換え。
		{"最後の行の下に複数行を p（次の行の先頭への挿入）", []buffer.Edit{edit(8, 0, 8, 0, "x\ny\n")}, 3, 8},
		{"中の行の上に複数行を P", []buffer.Edit{edit(5, 0, 5, 0, "x\ny\n")}, 3, 10},
		{"最後の 2 行を 3 行で置き換える Vp", []buffer.Edit{edit(6, 0, 8, 0, "a\nb\nc\n")}, 3, 9},
		{"最後の行の途中から次の行の途中までを置き換える", []buffer.Edit{edit(7, 1, 8, 2, "z")}, 3, 8},
	}
	for _, tt := range tests {
		got := shiftGutter(hs, tt.eds)
		if got[0].StartLine != tt.start || got[0].EndLine != tt.end || got[0].Number != hs[0].Number {
			t.Errorf("%s: %+v, want [%d, %d)", tt.name, got[0], tt.start, tt.end)
		}
	}
	if hs[0].StartLine != 3 || hs[0].EndLine != 8 {
		t.Errorf("元の一覧を変えた: %+v", hs[0])
	}
	// 1 行の範囲（行 3）を前の行と kJ でつなぐと、つないだ行 2 の 1 行の範囲になる。次の行と J でつないでも、行 3 の 1 行のまま。
	one := []ext.GutterHighlight{{StartLine: 3, EndLine: 4}}
	if got := shiftGutter(one, []buffer.Edit{edit(2, 3, 3, 0, " ")})[0]; got.StartLine != 2 || got.EndLine != 3 {
		t.Errorf("1 行の範囲を kJ: %+v, want [2, 3)", got)
	}
	if got := shiftGutter(one, []buffer.Edit{edit(3, 3, 4, 0, " ")})[0]; got.StartLine != 3 || got.EndLine != 4 {
		t.Errorf("1 行の範囲を J: %+v, want [3, 4)", got)
	}
}

// TestGutterWithheldAndReplaced は、拡張機能へ送らなくなったバッファ（不正な UTF-8 を入れた。clearWithheld）と、
// 名前の無い空のバッファを :e で使い回したバッファ（replaceBuffer）で、行番号の列の色を消すことを確かめる。
//
// req: FR-347
func TestGutterWithheldAndReplaced(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "abc\ndef\n"})
	set := func(h *harness) {
		t.Helper()
		h.e.do(func() {
			bs := h.e.cur
			if !h.e.setGutter("x", ext.GutterSetParams{Buffer: bs.id, Version: ext.Version(bs.buf.Version()), Highlights: []ext.GutterHighlight{{StartLine: 0, EndLine: 1, Number: &ext.GutterStyle{Style: "chunk.linenr"}}}}) {
				t.Fatal("色を持たない")
			}
		})
	}

	h := start(t, Config{WorkDir: dir, Extensions: fakeSpecs(t)}, "a.txt")
	h.settle()
	set(h)
	setLinewiseRegister(h, 'a', "\xff")
	h.keys(`gg"aP`)
	h.settle()
	h.e.do(func() {
		if len(h.e.cur.gutters) != 0 || h.e.frame().Gutter != nil {
			t.Errorf("送らなくなった後も行番号の列の色が残る: %+v", h.e.cur.gutters)
		}
	})

	r := start(t, Config{WorkDir: dir})
	r.settle()
	set(r)
	var id ext.BufferID
	r.e.do(func() { id = r.e.cur.id })
	r.keys(":e a.txt<CR>")
	r.settle()
	r.e.do(func() {
		if r.e.cur.id != id {
			t.Fatalf("空のバッファを使い回していない（%d から %d）", id, r.e.cur.id)
		}
		if len(r.e.cur.gutters) != 0 {
			t.Errorf(":e で読み込んだ後も行番号の列の色が残る: %+v", r.e.cur.gutters)
		}
	})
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
		if !e.setGutter("b", ext.GutterSetParams{Buffer: bs.id, Version: v, Highlights: []ext.GutterHighlight{{StartLine: 1, EndLine: 3, Number: style("chunk.linenr")}}}) {
			t.Fatal("今の番号の一覧を持たない")
		}
		// 1 つ前の版（3 行目の d を入れる前）の位置は、今の版へずらす。
		ok := e.setGutter("a", ext.GutterSetParams{Buffer: bs.id, Version: v - 1, Highlights: []ext.GutterHighlight{{StartLine: 3, EndLine: 4, Number: &ext.GutterStyle{Attr: &ext.TextAttr{Bg: "#102030"}}}}})
		if !ok {
			t.Fatal("覚えている古い番号の一覧を持たない")
		}
		got := bs.uiGutter()
		if len(got) != 2 || got[0].Number == nil || got[0].Number.Attr != (ui.Attr{Bg: ui.RGB(0x10, 0x20, 0x30)}) || got[1].Number == nil || got[1].Number.Style != "chunk.linenr" || got[1].StartLine != 1 || got[1].EndLine != 3 {
			t.Errorf("描画に渡す一覧 = %+v, want a then b", got)
		}
	})
	h.keys("ggOz<Esc>")
	h.settle()
	h.e.do(func() {
		bs := h.e.cur
		if g := bs.gutters["b"]; len(g) != 1 || g[0].StartLine != 2 || g[0].EndLine != 4 {
			t.Errorf("行を足した後の範囲 = %+v, want [2, 4)", g)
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
