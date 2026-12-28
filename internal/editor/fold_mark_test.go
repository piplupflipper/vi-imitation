package editor

import (
	"fmt"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/option"
)

// markStart は、行番号の列（4 列）を出して foldGo を開き、範囲を渡してすべて閉じる。印は画面の 3 列目に出る。
// 画面の 3 行目が関数 Load の閉じた行、5 行目が関数 open の閉じた行である。
func markStart(t *testing.T) *harness {
	t.Helper()
	h := mouseStart(t, Config{Options: map[string]option.Value{option.LineNumberShow: option.BoolValue(true)}}, map[string]string{"a.go": foldGo}, "a.go")
	h.setFold(h.version(), foldGoRanges...)
	h.keys("zM")
	h.checkFold("zM", "..#-----.#--")
	return h
}

// 印を押すと、カーソルを動かさずに範囲を 1 段だけ開く。カーソルが、範囲の外、押した範囲の残る行、別の閉じた範囲の残る行のどこにあっても
// 同じである（隠した行には、カーソルは残らない。FR-468）。
// 行番号の数字の上と、印の無い行の同じ列を押すと、今までどおりその行へ移り、範囲は開かない。
//
// req: FR-466
func TestFoldMarkClick(t *testing.T) {
	for _, tc := range []struct {
		what string
		row  int // カーソルを置くために押す、本文の画面の行
		want buffer.Position
	}{
		{"範囲の外", 1, buffer.Position{Line: 0, Byte: 2}},
		{"印より下の行", 4, buffer.Position{Line: 8}},
		{"残る行", 3, buffer.Position{Line: 2, Byte: 2}},
		{"別の閉じた範囲の残る行", 5, buffer.Position{Line: 9, Byte: 2}},
	} {
		h := markStart(t)
		h.click(tc.row, 6)
		h.screenHas(tc.what, "  1 package a\n  2\n  3▸func Load(path string) error { ⋯ 5\n  9\n 10▸func open(p string) error { ⋯ 2 行 }")
		if got := h.cursor(); got != tc.want {
			t.Fatalf("%s: 押す前のカーソル = %+v, want %+v", tc.what, got, tc.want)
		}
		h.click(3, 3)
		h.checkFold(tc.what+": 印を押した後", "...#--...#--")
		if got := h.cursor(); got != tc.want || h.viewTop() != 0 {
			t.Errorf("%s: 印を押した後のカーソル = %+v（最初の行 %d）, want %+v", tc.what, got, h.viewTop(), tc.want)
		}
		h.screenHas(tc.what+": 印を押した後", "  3 func Load(path string) error {\n  4▸        if path == \"\" { ⋯ 2 行 }\n  7         return open(path)\n  8 }\n  9")
	}

	h := markStart(t)
	h.click(3, 2)
	if got := h.cursor(); got != (buffer.Position{Line: 2}) {
		t.Errorf("閉じた行の数字を押した後のカーソル = %+v, want 2:0", got)
	}
	h.click(4, 3)
	if got := h.cursor(); got != (buffer.Position{Line: 8}) {
		t.Errorf("印の無い行の印の列を押した後のカーソル = %+v, want 8:0", got)
	}
	h.click(3, 4)
	if got := h.cursor(); got != (buffer.Position{Line: 2}) {
		t.Errorf("閉じた行の本文を押した後のカーソル = %+v, want 2:0", got)
	}
	h.checkFold("印でない所を押した後", "..#-----.#--")
}

// 印を押した後に、操作の後の折りたたみの扱い（settleFold。FR-468）が、カーソルの行の範囲やほかの範囲を余分に開くことも、カーソルを
// 動かすことも無い。見えているすべての行にカーソルを置き、4 つのモードで、見えているすべての印を 1 つずつ押して確かめる。
//
// req: FR-466, FR-468
func TestFoldMarkOpensOnlyPressed(t *testing.T) {
	// opened は、印を押した範囲の残る行ごとの、開いた後のその範囲の見え方である（中の if は閉じたまま）。
	opened := map[int]string{2: ".#--..", 3: "...", 9: "..."}
	pressed := 0
	h := markStart(t)
	for _, state := range []string{"zM", "zM3Gzo"} {
		for _, mode := range []string{"", "v", "V", "i"} {
			for row := 1; row <= 8; row++ {
				for line := range opened {
					h.keys("<Esc>" + state)
					h.settle()
					if strings.HasPrefix(h.screenRow(row), "~") {
						break
					}
					h.click(row, 4)
					h.keys(mode)
					h.settle()
					mark := 1
					for mark <= 9 && !strings.HasPrefix(h.screenRow(mark), fmt.Sprintf("%3d▸", line+1)) {
						mark++
					}
					if mark > 9 {
						continue // 中の範囲で見えていないか、モードに入ったときに開いた
					}
					what := fmt.Sprintf("%s、画面の %d 行目で %q、%d 行目の印", state, row, mode, line+1)
					cur, m, mask := h.cursor(), h.mode(), h.foldMask()
					h.click(mark, 3)
					h.checkFold(what, mask[:line]+opened[line]+mask[line+len(opened[line]):])
					if h.cursor() != cur || h.mode() != m {
						t.Errorf("%s: 押した後 = %+v %v, want %+v %v", what, h.cursor(), h.mode(), cur, m)
					}
					pressed++
				}
			}
		}
	}
	if pressed < 80 {
		t.Errorf("印を押した組 = %d, want 80 以上", pressed)
	}
}

// 行単位の選択の端にある閉じた範囲は、全体を選んだものとして見せる（FR-469）。印を押して開くと、za と同じく、選択は残る行だけになる。
// 選択に入っていない範囲の印を押しても、選択は変わらない。
//
// req: FR-466, FR-469
func TestFoldMarkLinewiseSelection(t *testing.T) {
	for _, tc := range []struct {
		what string
		open func(h *harness)
		want string
	}{
		{"選んだ範囲の印", func(h *harness) { h.click(3, 3) }, strings.Replace(foldGo, "func Load(path string) error {\n", "", 1)},
		{"za", func(h *harness) { h.keys("za") }, strings.Replace(foldGo, "func Load(path string) error {\n", "", 1)},
		{"別の範囲の印", func(h *harness) { h.click(5, 3) }, "package a\n\n\nfunc open(p string) error {\n\treturn nil\n}\n"},
	} {
		h := markStart(t)
		h.keys("3GV")
		h.settle()
		tc.open(h)
		h.keys("d")
		h.settle()
		if got := strings.TrimSuffix(h.text(), "\n"); got != strings.TrimSuffix(tc.want, "\n") {
			t.Errorf("%s: d の後 = %q, want %q", tc.what, got, tc.want)
		}
	}
}

// 印を押しても、ビジュアルモードの選択と、インサートモードの入力（アンドゥの単位）は続く。
//
// req: FR-466
func TestFoldMarkModes(t *testing.T) {
	h := markStart(t)
	h.keys("vll")
	h.settle()
	h.click(3, 3)
	h.checkFold("ビジュアルモード", "...#--...#--")
	if h.mode() != command.ModeVisual || h.cursor() != (buffer.Position{Line: 0, Byte: 2}) {
		t.Fatalf("ビジュアルモードで印を押した後 = %v %+v", h.mode(), h.cursor())
	}
	h.keys("d")
	h.settle()
	if got := h.cursorLine(); got != "kage a" {
		t.Errorf("印を押した後の d = %q, want 選択だけを消した行", got)
	}

	h = markStart(t)
	h.keys("iAB")
	h.settle()
	h.click(3, 3)
	h.checkFold("インサートモード", "...#--...#--")
	if h.mode() != command.ModeInsert || h.cursor() != (buffer.Position{Line: 0, Byte: 2}) {
		t.Fatalf("インサートモードで印を押した後 = %v %+v", h.mode(), h.cursor())
	}
	h.keys("CD<Esc>")
	h.settle()
	if got := h.cursorLine(); got != "ABCDpackage a" {
		t.Errorf("印を押した後の入力 = %q", got)
	}
	h.keys("u")
	h.settle()
	if got := h.cursorLine(); got != "package a" {
		t.Errorf("1 回のアンドゥの後 = %q, want 印の前の入力も戻る", got)
	}
}

// 印を押してから離すまでに動かしても、何も選ばない。同じ位置の 2 回目から 4 回目のクリックは、開いた行を選ばず、カーソルも動かさない。
// ほかの位置から始めたドラッグは、印の上でも選択を続け、範囲を開かない。印の上のホイールは表示領域を送る。
//
// req: FR-466
func TestFoldMarkDragAndClicks(t *testing.T) {
	h := markStart(t)
	still := func(what, mask string) {
		t.Helper()
		h.checkFold(what, mask)
		if h.mode() != command.ModeNormal || h.cursor() != (buffer.Position{}) {
			t.Errorf("%s = %v %+v, want ノーマルモードの 0:0", what, h.mode(), h.cursor())
		}
	}
	h.mouse("<LeftMouse>", 3, 3)
	h.mouse("<LeftDrag>", 5, 10)
	h.mouse("<LeftDrag>", 11, 10)
	still("印からのドラッグ", "...#--...#--")
	h.mouse("<LeftRelease>", 5, 10)
	still("離した後", "...#--...#--")

	h.keys("zM")
	h.settle()
	h.click(3, 3)
	for _, k := range []string{"<2-LeftMouse>", "<3-LeftMouse>", "<4-LeftMouse>"} {
		h.mouse(k, 3, 3)
		h.mouse("<LeftDrag>", 5, 10)
		h.mouse("<LeftRelease>", 5, 10)
		still(k, "...#--...#--")
	}
	// 続けて押した後の、別の 1 回目と 2 回目のクリックは、今までどおり働く。
	h.click(3, 3)
	if got := h.cursor(); got != (buffer.Position{Line: 2}) {
		t.Errorf("開いた行の 1 回目のクリック = %+v, want 2:0", got)
	}
	h.mouse("<2-LeftMouse>", 3, 3)
	if h.mode() != command.ModeVisual || h.cursor() != (buffer.Position{Line: 2, Byte: 3}) {
		t.Errorf("開いた行の 2 回目のクリック = %v %+v, want func を選ぶ", h.mode(), h.cursor())
	}

	h.keys("<Esc>zMgg")
	h.settle()
	h.mouse("<LeftMouse>", 1, 6)
	h.mouse("<LeftDrag>", 3, 3)
	h.checkFold("本文から印へのドラッグ", "..#-----.#--")
	if h.mode() != command.ModeVisual || h.cursor() != (buffer.Position{Line: 2}) {
		t.Errorf("本文から印へのドラッグ = %v %+v, want 2 行目までの選択", h.mode(), h.cursor())
	}
	h.mouse("<LeftRelease>", 3, 3)
	h.keys("<Esc>gg")
	h.settle()
	h.mouse("<ScrollWheelDown>", 3, 3)
	if top := h.viewTop(); top == 0 {
		t.Error("印の上のホイールで表示領域を送らない")
	}
}

// 1 回目のクリックで表示領域が動き、同じ位置に印が来たら、2 回目と 3 回目のクリックは、行を選ばずに、カーソルを動かさず範囲を開く。
//
// req: FR-466
func TestFoldMarkSecondClick(t *testing.T) {
	for _, key := range []string{"<2-LeftMouse>", "<3-LeftMouse>"} {
		h := mouseStart(t, Config{Options: map[string]option.Value{
			option.LineNumberShow: option.BoolValue(true), option.ScrollMargin: option.IntValue(2),
		}}, map[string]string{"a.txt": strings.Repeat("x\n", 60)}, "a.txt")
		h.setFold(h.version(), ext.FoldRange{StartLine: 10, EndLine: 20})
		h.keys("zM")
		h.settle()
		// 下の端の行を押すと、余白の 2 行のために表示領域が 2 行動き、11 行目の印が押した位置に来る。
		h.click(9, 3)
		if row := h.screenRow(9); !strings.HasPrefix(row, " 11▸") {
			t.Fatalf("1 回目のクリックの後の下の端の行 = %q, want 11 行目の印", row)
		}
		h.mouse(key, 9, 3)
		if mask := h.foldMask(); mask[10] != '.' {
			t.Errorf("%s: 範囲が開いていない: %s", key, mask)
		}
		if h.mode() != command.ModeNormal || h.cursor() != (buffer.Position{Line: 8}) {
			t.Errorf("%s = %v %+v, want ノーマルモードの 8:0", key, h.mode(), h.cursor())
		}
	}
}

// 印を押して範囲を開いた後の縦の位置は、Neovim 0.12.5 で :{行}foldopen を打った後と同じである。カーソルが表示領域に収まる間は動かさず、
// 押し出されるときはカーソルが入るまで送る。期待値は、2026-12-23 に 9 行の窓で取った。
//
// req: FR-466
func TestFoldMarkPosition(t *testing.T) {
	type at struct{ top, cursor int } // 最初の行とカーソルの行（1 から数える）
	for _, tc := range []struct {
		what   string
		margin int
		folds  []ext.FoldRange
		keys   string
		before at
		mark   int // 印を押す閉じた範囲の残る行（1 から数える）
		after  at
	}{
		{
			"カーソルが印の上", 0,
			[]ext.FoldRange{{StartLine: 3, EndLine: 5}, {StartLine: 12, EndLine: 27}, {StartLine: 31, EndLine: 44}, {StartLine: 46, EndLine: 60}},
			"zM25Gzt3j",
			at{13, 30},
			32,
			at{13, 30},
		},
		{
			"カーソルが残る行", 0,
			[]ext.FoldRange{{StartLine: 0, EndLine: 2}, {StartLine: 2, EndLine: 12}, {StartLine: 14, EndLine: 22}, {StartLine: 22, EndLine: 35}, {StartLine: 39, EndLine: 44}},
			"zM15Gztj",
			at{15, 23},
			23,
			at{15, 23},
		},
		{
			"カーソルが下に押し出される", 0,
			[]ext.FoldRange{{StartLine: 6, EndLine: 20}, {StartLine: 22, EndLine: 25}, {StartLine: 26, EndLine: 35}, {StartLine: 42, EndLine: 57}},
			"zM26Gzt4j",
			at{26, 38},
			27,
			at{30, 38},
		},
		{
			"余白のために送る", 2,
			[]ext.FoldRange{{StartLine: 5, EndLine: 11}, {StartLine: 17, EndLine: 20}, {StartLine: 24, EndLine: 37}, {StartLine: 43, EndLine: 53}},
			"zM33Gzt6j",
			at{25, 43},
			25,
			at{39, 43},
		},
		{
			"残る行にいて余白のために送る", 2,
			[]ext.FoldRange{{StartLine: 3, EndLine: 14}, {StartLine: 19, EndLine: 23}, {StartLine: 30, EndLine: 38}, {StartLine: 38, EndLine: 49}, {StartLine: 53, EndLine: 60}},
			"zM47Gzt5j",
			at{30, 54},
			54,
			at{31, 54},
		},
	} {
		h := mouseStart(t, Config{Options: map[string]option.Value{
			option.LineNumberShow: option.BoolValue(true), option.ScrollMargin: option.IntValue(tc.margin),
		}}, map[string]string{"a.txt": strings.Repeat("x\n", 60)}, "a.txt")
		h.setFold(h.version(), tc.folds...)
		h.keys(tc.keys)
		h.settle()
		now := func() at { return at{h.viewTop() + 1, h.cursor().Line + 1} }
		if got := now(); got != tc.before {
			t.Fatalf("%s: 押す前 = %+v, want %+v", tc.what, got, tc.before)
		}
		for row := 1; row <= 9; row++ {
			if strings.HasPrefix(h.screenRow(row), fmt.Sprintf("%3d▸", tc.mark)) {
				h.click(row, 3)
				break
			}
		}
		if got := now(); got != tc.after {
			t.Errorf("%s: 押した後 = %+v, want %+v", tc.what, got, tc.after)
		}
		if mask := h.foldMask(); mask[tc.mark-1] != '.' {
			t.Errorf("%s: 印を押した範囲が開いていない: %s", tc.what, mask)
		}
	}
}

// フォーカスのあるカーソルの近くのポップアップの外の印を押すと、フォーカスを元のタブへ戻し、カーソルを動かさずに範囲を開く。
//
// req: FR-466
func TestFoldMarkOutsidePopup(t *testing.T) {
	h := markStart(t)
	h.e.do(func() {
		f := h.e.newComponentFloat(ext.ViewComponent{Kind: ext.ViewText, Text: "popup"}, "")
		f.focused = true
		h.e.openFloat(f)
		h.e.render()
	})
	h.click(5, 3)
	var focused bool
	h.e.do(func() { focused = h.floatInLoop() != nil && h.floatInLoop().focused })
	if focused {
		t.Fatalf("印を押した後もポップアップにフォーカスがある:\n%s", h.term.screen())
	}
	h.checkFold("ポップアップの外の印", "..#-----....")
	if got := h.cursor(); got != (buffer.Position{}) || h.mode() != command.ModeNormal {
		t.Errorf("ポップアップの外の印を押した後 = %+v %v, want 0:0", got, h.mode())
	}
	h.mouse("<2-LeftMouse>", 5, 3)
	if got := h.cursor(); got != (buffer.Position{}) || h.mode() != command.ModeNormal {
		t.Errorf("続けて押した後 = %+v %v, want 0:0", got, h.mode())
	}
}
