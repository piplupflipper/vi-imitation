package editor

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
)

// peekSource は、「ポップアップで見る」の対象のファイルである。0 行目に 1 行の定義、2 行目から 33 行目に、
// デコレーターの付いたクラスの定義（名前は 3 行目の 6 バイト目）、最後の 35 行目に別の定義がある。
func peekSource() []string {
	lines := []string{"limit = 1", "", "@decorator", "class Big:"}
	for i := range 30 {
		lines = append(lines, fmt.Sprintf("    line%02d = %d", i, i))
	}
	return append(lines, "", "after = 2")
}

// peek は、editor/open の peek を処理し、抜粋の本文と、抜粋の中のカーソルの位置と、見出しを返す。
func (h *harness) peek(p ext.EditorOpenParams) (text string, cursor buffer.Position, title string) {
	h.t.Helper()
	p.Peek = true
	h.e.do(func() {
		bs, _, err := h.e.editorOpen(p)
		if err != nil {
			h.t.Errorf("editor/open peek: %v", err)
			return
		}
		text, cursor, title = bs.buf.Text(), bs.view.state.Cursor(), bs.title
	})
	return text, cursor, title
}

func peekRangeOf(sl, sb, el, eb int) *ext.Range {
	return &ext.Range{Start: ext.Position{Line: sl, Byte: sb}, End: ext.Position{Line: el, Byte: eb}}
}

// 「ポップアップで見る」の抜粋は、提供者が定義の範囲を渡せば、その最初の行から最後の行までにし、カーソルを定義の名前に置く。
// 範囲を渡さないときと、範囲が移動先の位置を含まないときは、移動先の行の 3 行前から 20 行にする。
// 開いていないファイルと、開いているバッファのどちらでも同じである。
//
// req: FR-513
func TestPeekRange(t *testing.T) {
	src := peekSource()
	dir := writeFiles(t, map[string]string{"a.txt": "a\n", "closed.py": strings.Join(src, "\n") + "\n", "open.py": strings.Join(src, "\n") + "\n"})
	h := start(t, Config{WorkDir: dir}, "a.txt", "open.py")
	name := ext.Position{Line: 3, Byte: 6}
	around := [2]int{0, 20}
	for _, tt := range []struct {
		name string
		pos  ext.Position
		rg   *ext.Range
		want [2]int // 抜粋にする行の範囲（終わりを含まない）
	}{
		{"デコレーターの付いたクラス", name, peekRangeOf(2, 0, 33, 15), [2]int{2, 34}},
		{"終わりが次の行の先頭", name, peekRangeOf(2, 0, 34, 0), [2]int{2, 34}},
		// 次の行が空行だと、含めても抜粋の末尾の改行になって消えるので、空でない行でも確かめる。
		{"終わりが空でない次の行の先頭", name, peekRangeOf(2, 0, 10, 0), [2]int{2, 10}},
		{"1 行の定義", ext.Position{}, peekRangeOf(0, 0, 0, 9), [2]int{0, 1}},
		{"終わりがファイルの末尾の後", ext.Position{Line: 35}, peekRangeOf(35, 0, 99, 3), [2]int{35, 36}},
		{"範囲なし", name, nil, around},
		{"範囲なしで後ろの方", ext.Position{Line: 30}, nil, [2]int{27, 36}},
		{"位置より後の範囲", name, peekRangeOf(10, 0, 12, 3), around},
		{"位置より前の範囲", name, peekRangeOf(0, 0, 3, 6), around},
		{"空の範囲", name, peekRangeOf(3, 6, 3, 6), around},
		{"終わりが始まりより前", name, peekRangeOf(3, 0, 2, 0), around},
		{"始まりが負", name, peekRangeOf(-1, 0, 5, 0), around},
		{"位置がファイルの末尾の後", ext.Position{Line: 50}, peekRangeOf(40, 0, 60, 0), [2]int{32, 36}},
	} {
		for _, file := range []string{"closed.py", "open.py"} {
			text, cursor, title := h.peek(ext.EditorOpenParams{Path: filepath.Join(dir, file), Position: &tt.pos, PeekRange: tt.rg})
			if want := strings.Join(src[tt.want[0]:tt.want[1]], "\n"); text != want {
				t.Errorf("%s、%s: 抜粋 =\n%s\nwant\n%s", tt.name, file, text, want)
			}
			line := min(tt.pos.Line, len(src)-1)
			if cursor.Line != line-tt.want[0] || title != fmt.Sprintf("%s:%d", file, line+1) {
				t.Errorf("%s、%s: カーソル %v、見出し %q, want %d 行目, %s:%d", tt.name, file, cursor, title, line-tt.want[0], file, line+1)
			}
		}
	}
}

// 開いているバッファが、提供者が範囲を求めた後に変わっていれば、範囲を使わず、移動先の行の 3 行前から 20 行にする。
// 提供者がバージョン番号を付けていれば番号で、付けていなければ保存していない変更の有無で決める。
//
// req: FR-513
func TestPeekRangeStale(t *testing.T) {
	src := peekSource()
	dir := writeFiles(t, map[string]string{"open.py": strings.Join(src, "\n") + "\n"})
	h := start(t, Config{WorkDir: dir}, "open.py")
	path := filepath.Join(dir, "open.py")
	var id ext.BufferID
	var before ext.Version
	h.e.do(func() { id, before = h.cur().id, ext.Version(h.cur().buf.Version()) })
	check := func(what string, p ext.EditorOpenParams, first, last string) {
		t.Helper()
		p.Position, p.PeekRange = &ext.Position{Line: 3, Byte: 6}, peekRangeOf(2, 0, 33, 15)
		text, _, _ := h.peek(p)
		lines := strings.Split(text, "\n")
		if lines[0] != first || lines[len(lines)-1] != last {
			t.Errorf("%s: 抜粋は %q から %q まで, want %q から %q", what, lines[0], lines[len(lines)-1], first, last)
		}
	}
	check("同じバージョン", ext.EditorOpenParams{Buffer: &id, Version: &before}, "@decorator", src[33])
	check("変更の無いバッファ", ext.EditorOpenParams{Path: path}, "@decorator", src[33])

	// 先頭に 1 行を足すと、2 行目は空の行になる。古い範囲のままでは、空の行から、最後の行の無いクラスを出す。
	h.keys("Onew<Esc>")
	h.settle()
	var after ext.Version
	h.e.do(func() { after = ext.Version(h.cur().buf.Version()) })
	check("古いバージョン", ext.EditorOpenParams{Buffer: &id, Version: &before}, "new", src[18])
	check("保存していない変更", ext.EditorOpenParams{Path: path}, "new", src[18])
	check("今のバージョン", ext.EditorOpenParams{Buffer: &id, Version: &after}, "", src[32])
}

// 移動先が抜粋の最後の空行なら、カーソルを抜粋の最後の行に置く。空行は、抜粋のバッファの末尾の改行になり、行として残らない。
//
// req: FR-110, FR-513
func TestPeekLastBlankLine(t *testing.T) {
	const src = "x\ny\n\n"
	dir := writeFiles(t, map[string]string{"closed.txt": src, "open.txt": src, "blank.txt": "\n\n"})
	h := start(t, Config{WorkDir: dir}, "open.txt")
	for _, tt := range []struct {
		name string
		pos  ext.Position
		rg   *ext.Range
	}{
		{"範囲なし", ext.Position{Line: 2}, nil},
		{"範囲なしで末尾の後", ext.Position{Line: 9, Byte: 4}, nil},
		{"範囲の最後の行", ext.Position{Line: 2}, peekRangeOf(0, 0, 3, 0)},
	} {
		for _, file := range []string{"closed.txt", "open.txt"} {
			text, cursor, title := h.peek(ext.EditorOpenParams{Path: filepath.Join(dir, file), Position: &tt.pos, PeekRange: tt.rg})
			if text != "x\ny" || cursor.Line != 1 || title != file+":3" {
				t.Errorf("%s、%s: 抜粋 %q、カーソル %v、見出し %q, want \"x\\ny\", 1 行目, %s:3", tt.name, file, text, cursor, title, file)
			}
		}
	}
	// 空行だけの抜粋は、空の 1 行になる。
	for _, rg := range []*ext.Range{nil, peekRangeOf(1, 0, 2, 0)} {
		if text, cursor, _ := h.peek(ext.EditorOpenParams{Path: filepath.Join(dir, "blank.txt"), Position: &ext.Position{Line: 1}, PeekRange: rg}); text != "" || cursor != (buffer.Position{}) {
			t.Errorf("空行だけ、範囲 %+v: 抜粋 %q、カーソル %v", rg, text, cursor)
		}
	}
}

// 長い定義の抜粋は、画面の高さの 40% の窓に、定義の最初の行から出す。<C-w>w でフォーカスを入れると、最後の行までスクロールできる。
// :tabopen で広げると、本物のファイルの、定義の名前の位置へ移る。
//
// req: FR-110, FR-513, FR-514
func TestPeekRangeScroll(t *testing.T) {
	src := peekSource()
	dir := writeFiles(t, map[string]string{"a.txt": "a\n", "b.py": strings.Join(src, "\n") + "\n"})
	term := newFakeTerm()
	term.w, term.h = 80, 50
	h := startTerm(t, term, Config{WorkDir: dir}, "a.txt")
	open := func() {
		h.peek(ext.EditorOpenParams{Path: filepath.Join(dir, "b.py"), Position: &ext.Position{Line: 3, Byte: 6}, PeekRange: peekRangeOf(2, 0, 34, 0)})
	}
	open()
	shown := strings.Contains
	// 窓は 20 行で、見出しと「（残り N 行）」の行を除いた 18 行に、定義の最初の行（2 行目）から line15（19 行目）までを出す。
	h.waitScreen("定義の最初の行", func(scr string) bool {
		return shown(scr, "@decorator") && shown(scr, "class Big:") && shown(scr, "line15") && !shown(scr, "line16") && shown(scr, "（残り 14 行）")
	})
	if scr := h.term.screen(); shown(scr, "limit = 1") {
		t.Errorf("定義より前の行を出した:\n%s", scr)
	}
	h.keys("<C-w>wG")
	h.waitScreen("定義の最後の行", func(scr string) bool { return shown(scr, "line29") && !shown(scr, "@decorator") })
	if fi, ok := h.float(); !ok || !fi.focused {
		t.Errorf("<C-w>wG: %+v %v, want フォーカスあり", fi, ok)
	}
	h.keys(":tabopen<CR>")
	h.settle()
	var path string
	h.e.do(func() { path = h.cur().path })
	if _, ok := h.float(); ok || filepath.Base(path) != "b.py" || h.cursor() != (buffer.Position{Line: 3, Byte: 6}) {
		t.Errorf(":tabopen: popup open %v, path %q, cursor %v, message %q", ok, path, h.cursor(), h.message())
	}
}
