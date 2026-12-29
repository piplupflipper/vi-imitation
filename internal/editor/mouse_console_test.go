package editor

import (
	"fmt"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// 書き足すテキストと入力の行の組の上のホイールとクリック（FR-472）のテスト。

// startConsole は、width 列 height 行の偽の端末で、中央のポップアップに kind（fakePopup の種類）の組を開く。
// 枠線の記号を付けて、区切りの行のある窓にする。margin は設定 scroll.margin の値である。
func startConsole(t *testing.T, width, height, margin int, kind string) *harness {
	t.Helper()
	term := newFakeTerm()
	term.w, term.h = width, height
	h := startTerm(t, term, Config{Extensions: fakeSpecs(t), Symbols: ui.Symbols{ui.SymbolPopupBorder: "┌─┐│┘─└│"}})
	h.keys(fmt.Sprintf(":option.set mouse.enabled true<CR>:option.set scroll.margin %d<CR>:fake.popup %s<CR>", margin, kind))
	h.eventually("組", func() bool { return h.floatInLoop() != nil })
	var view uint64
	h.e.do(func() { view = h.floatInLoop().id })
	h.waitPopupOpened(view)
	return h
}

// appendOutput は、中央のポップアップの組の出力に text を書き足し、描き終えるのを待つ（拡張機能の view/append と同じ入り口を通す）。
// 待たないと、続けて送ったキーが描画の前に処理されることがある。余白（scroll.margin）があるときの <C-e> は、テキストが変わった後の
// 描画で位置を決め直すので（ui.Renderer.SetScrollHeld）、描いた後に処理したときと、表示領域の最初の行が変わる。
func (h *harness) appendOutput(text string) {
	h.t.Helper()
	h.appendOutputOnly(text)
	h.settle()     // 条件を確かめる関数は、書き足した周回の描画の後に動く
	h.keys("<F1>") // 割り当ての無いキー。書き足した後の画面を描かせる
}

// appendOutputOnly は、appendOutput と同じく書き足すが、後にキーを送らない。キーの列の途中（回数の後など）に書き足すときに使う。
// 送ってあるキーを処理し終えてから書き足す。do の関数は列に残ったキーを追い越すので、待たないと、キーの途中に書き足すことがある（#1104）。
func (h *harness) appendOutputOnly(text string) {
	h.t.Helper()
	h.settle()
	h.e.do(func() {
		f := h.floatInLoop()
		h.e.viewAppend(&exthost.ViewAppend{Extension: f.ext, Params: ext.ViewAppendParams{View: ext.ViewID(f.id), Child: f.child, Text: text}})
	})
}

// numbered は、"line 0" から n 行のテキストを返す。
func numbered(n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "line %d\n", i)
	}
	return b.String()
}

// areaCell は、直前に描いた画面の、種類が area で、窓の左の端から dx 列目、その種類の dy 行目のセルの位置を返す。
func (h *harness) areaCell(area ui.HitArea, dy, dx int) (row, col int) {
	h.t.Helper()
	row, col = -1, -1
	h.e.do(func() {
		r := h.e.renderer
		for y := range r.Height {
			for x := range r.Width {
				if r.HitTest(y, x, ui.HitNone).Area == area {
					row, col = y+dy, x+dx
					return
				}
			}
		}
	})
	if row < 0 {
		h.t.Fatalf("種類 %d の場所が無い:\n%s", area, h.term.screen())
	}
	return row, col
}

// outView は、中央のポップアップの組の、出力の表示領域の最初の行、行数、カーソルの位置、バッファの最後の行である。
type outView struct {
	top, rows, last int
	cursor          buffer.Position
	mode            command.Mode
}

// conInput は、打ったキーを処理し終えるまで待ってから、中央のポップアップの組の状態（出力の中身を除く）を返す。
func (h *harness) conInput() consoleInfo {
	h.t.Helper()
	h.settle()
	ci, ok := h.console()
	if !ok {
		h.t.Fatal("組を出していない")
	}
	ci.output = ""
	return ci
}

func (h *harness) outView() (v outView) {
	h.settle()
	h.e.do(func() {
		st := h.floatInLoop().con.out.state
		v = outView{
			top: st.Viewport.Top(), rows: st.Viewport.Rows(), last: h.floatInLoop().con.out.buf.LineCount() - 1,
			cursor: st.Cursor(), mode: st.Mode(),
		}
	})
	return v
}

// フォーカスが入力の行にあるときのホイールは、出力、区切りの行、入力の行のどの上でも出力を送り、入力の行の中身、カーソル、モードと
// フォーカスを変えない。ステータス行とコマンドラインの行の上でも同じである。最後の行が見えなくなったら書き足しに追従せず、
// 見ている行も動かさない。下へ送って最後の行が見えたら、また追従する。下へは、最後の行が一番下の行に見える位置までしか送らない。
//
// req: FR-472
func TestConsoleWheel(t *testing.T) {
	for _, margin := range []int{0, 5, 30} {
		for _, insert := range []bool{true, false} {
			for _, height := range []int{8, 9, 11, 24} {
				t.Run(fmt.Sprintf("margin=%d,insert=%v,height=%d", margin, insert, height), func(t *testing.T) {
					h := startConsole(t, 60, height, margin, "console")
					h.appendOutput(numbered(60))
					h.keys("typed text<Left><Left>")
					if !insert {
						h.keys("<Esc>")
					}
					before := h.conInput()
					start := h.outView()
					if start.cursor.Line != start.last || start.top+start.rows-1 != start.last {
						t.Fatalf("送る前: %+v\n%s", start, h.term.screen())
					}
					top := start.top
					for _, area := range []ui.HitArea{
						ui.HitConsoleOutput, ui.HitConsoleSeparator, ui.HitConsoleInput, ui.HitStatusLine, ui.HitCommandLine,
					} {
						row, col := h.areaCell(area, 0, 4)
						h.mouse("<ScrollWheelUp>", row, col)
						top -= 3
						if v := h.outView(); v.top != top || v.cursor.Line >= v.last || v.cursor.Line < v.top || v.cursor.Line >= v.top+v.rows {
							t.Fatalf("種類 %d の上のホイールの後: %+v, want top %d", area, v, top)
						}
					}
					same := func(when string) {
						t.Helper()
						ci := h.conInput()
						if ci.input != before.input || ci.cursor != before.cursor || ci.mode != before.mode || ci.outFocus {
							t.Errorf("%s: 入力の行が変わった: %+v, 前 %+v", when, ci, before)
						}
					}
					same("上へ送った後")
					h.appendOutput("more 1\nmore 2\n")
					if v := h.outView(); v.top != top || v.cursor.Line >= v.last {
						t.Errorf("上へ送った後の書き足し: %+v, want top %d", v, top)
					}
					row, col := h.areaCell(ui.HitConsoleOutput, 0, 4)
					for range 8 {
						h.mouse("<ScrollWheelDown>", row, col)
						if v := h.outView(); (v.top+v.rows-1 >= v.last) != (v.cursor.Line == v.last) || v.top+v.rows-1 > v.last {
							t.Fatalf("下へ送る途中: %+v", v)
						}
					}
					// 送りすぎても、最後の行が一番下の行にある位置で止まる。
					if v := h.outView(); v.cursor.Line != v.last || v.top+v.rows-1 != v.last {
						t.Fatalf("下へ送った後: %+v", v)
					}
					h.appendOutput(numbered(30))
					if v := h.outView(); v.cursor.Line != v.last || v.top+v.rows-1 < v.last {
						t.Errorf("下へ戻した後の書き足し: %+v", v)
					}
					same("書き足した後")
				})
			}
		}
	}
}

// 補完の一覧を出しているときのホイールは、一覧、入力の行の中身、カーソル、インサートモードを変えない。一覧の上のクリックとホイールは何もしない。
//
// req: FR-472
func TestConsoleMouseMenu(t *testing.T) {
	h := startConsole(t, 60, 16, 0, "complete")
	h.appendOutput(numbered(60))
	h.keys("al")
	h.waitMenu("alpha,alps")
	h.keys("<C-n>")
	before, start := h.cmenu(), h.outView()
	row, col := h.areaCell(ui.HitConsoleOutput, 0, 30)
	h.mouse("<ScrollWheelUp>", row, col)
	if v := h.outView(); v.top != start.top-3 {
		t.Errorf("ホイールの後: %+v, 前 %+v", v, start)
	}
	if mi := h.cmenu(); mi != before {
		t.Errorf("ホイールの後の一覧: %+v, want %+v", mi, before)
	}
	row, col = -1, -1
	for i, l := range strings.Split(h.term.screen(), "\n") {
		if j := strings.Index(l, "alpha"); j >= 0 {
			row, col = i, len([]rune(l[:j]))+1
		}
	}
	if row < 0 {
		t.Fatalf("一覧が無い:\n%s", h.term.screen())
	}
	at := h.outView()
	h.click(row, col)
	h.mouse("<ScrollWheelUp>", row, col)
	if v := h.outView(); v != at {
		t.Errorf("一覧の上を押した後: %+v, want %+v", v, at)
	}
	if mi := h.cmenu(); mi != before {
		t.Errorf("一覧の上を押した後の一覧: %+v, want %+v", mi, before)
	}
	// 出力を押すと、一覧を閉じ、入力の行のインサートモードを終えて移る。
	row, col = h.areaCell(ui.HitConsoleOutput, 0, 30)
	h.click(row, col)
	if ci, _ := h.console(); !ci.outFocus || ci.mode != command.ModeNormal || ci.input != "al" {
		t.Errorf("出力を押した後: %+v", ci)
	}
	if mi := h.cmenu(); mi.items != "" {
		t.Errorf("出力を押した後の一覧: %+v", mi)
	}
}

// 出力を押すと、入力の行のインサートモードを終えてフォーカスを出力へ移し、押した位置へカーソルを置く。続くドラッグと続けてのクリックは
// 出力の中を選ぶ。全角文字、タブ文字、行末より右、最後の行より下の扱いは FR-181 と同じである。
// 入力の行を押すと、出力のビジュアルモードを終えて入力の行へ戻る。前置きの上は入力の行の先頭にする。
//
// req: FR-472
func TestConsoleClick(t *testing.T) {
	h := startConsole(t, 60, 16, 0, "console")
	h.appendOutput("日本語 text\n\ttab\nabc def ghi\n")
	h.keys("typed日本")
	// 出力は welcome、日本語 text、タブの行、abc def ghi の 4 行。窓の左の端の 1 列は余白である。
	for _, c := range []struct {
		dy, dx int
		want   buffer.Position
	}{
		{1, 1 + 3, buffer.Position{Line: 1, Byte: 3}},   // 本 の右の半分
		{2, 1 + 5, buffer.Position{Line: 2, Byte: 0}},   // タブ文字の途中
		{2, 1 + 9, buffer.Position{Line: 2, Byte: 2}},   // tab の a
		{3, 1 + 30, buffer.Position{Line: 3, Byte: 10}}, // 行末より右
		{3, 0, buffer.Position{Line: 3, Byte: 0}},       // 左の余白
		{5, 1 + 4, buffer.Position{Line: 3, Byte: 4}},   // 最後の行より下
	} {
		row, col := h.areaCell(ui.HitConsoleOutput, c.dy, c.dx)
		h.click(row, col)
		if ci, _ := h.console(); !ci.outFocus || ci.mode != command.ModeNormal || ci.input != "typed日本" {
			t.Fatalf("出力を押した後: %+v", ci)
		}
		if v := h.outView(); v.cursor != c.want || v.mode != command.ModeNormal {
			t.Errorf("(%d, %d) を押した後 = %+v, want %+v", c.dy, c.dx, v.cursor, c.want)
		}
		// 入力の行を押して戻る。モードは、離れるときに終えたのでノーマルモードである。
		row, col = h.areaCell(ui.HitConsoleInput, 0, 1+2+7)
		h.click(row, col)
		if ci, _ := h.console(); ci.outFocus || ci.mode != command.ModeNormal || ci.cursor != len("typed日") {
			t.Fatalf("入力の行を押した後: %+v", ci)
		}
		h.keys("A")
	}

	// 既にフォーカスのある入力の行を押しても、インサートモードのままカーソルだけを移す。前置きの上は先頭にする。
	row, col := h.areaCell(ui.HitConsoleInput, 0, 1+2+2)
	h.click(row, col)
	if ci, _ := h.console(); ci.cursor != 2 || ci.mode != command.ModeInsert || ci.outFocus {
		t.Errorf("インサートモードで入力の行を押した後: %+v", ci)
	}
	row, col = h.areaCell(ui.HitConsoleInput, 0, 1)
	h.click(row, col)
	if ci, _ := h.console(); ci.cursor != 0 || ci.mode != command.ModeInsert {
		t.Errorf("前置きを押した後: %+v", ci)
	}
	// 区切りの行は、押しても何もしない。
	row, col = h.areaCell(ui.HitConsoleSeparator, 0, 5)
	h.click(row, col)
	if ci, _ := h.console(); ci.cursor != 0 || ci.mode != command.ModeInsert || ci.outFocus {
		t.Errorf("区切りの行を押した後: %+v", ci)
	}

	// 入力の行から出力を押してそのままドラッグすると、出力の中を選ぶ。入力の行まで動かしても、出力の中に留まる。
	row, col = h.areaCell(ui.HitConsoleOutput, 3, 1+4)
	h.mouse("<LeftMouse>", row, col)
	h.mouse("<LeftDrag>", row, col+2)
	if v := h.outView(); v.mode != command.ModeVisual || v.cursor != (buffer.Position{Line: 3, Byte: 6}) {
		t.Errorf("ドラッグの途中: %+v", v)
	}
	inRow, _ := h.areaCell(ui.HitConsoleInput, 0, 0)
	h.mouse("<LeftDrag>", inRow, col+2)
	h.mouse("<LeftRelease>", inRow, col+2)
	if ci, _ := h.console(); !ci.outFocus || ci.input != "typed日本" {
		t.Errorf("入力の行までドラッグした後: %+v", ci)
	}
	if v := h.outView(); v.mode != command.ModeVisual || v.cursor.Line != 3 {
		t.Errorf("入力の行までドラッグした後の出力: %+v", v)
	}
	// 選んだまま入力の行を押すと、選択を終えて戻る。
	row, col = h.areaCell(ui.HitConsoleInput, 0, 1+2)
	h.click(row, col)
	if v := h.outView(); v.mode != command.ModeNormal {
		t.Errorf("入力の行を押した後の出力: %+v", v)
	}
	// 1 回目のクリックで出力へ移った後の 2 回目のクリックは、出力の単語を選ぶ。
	row, col = h.areaCell(ui.HitConsoleOutput, 3, 1+5)
	h.click(row, col)
	h.mouse("<2-LeftMouse>", row, col)
	h.keys("\"ay")
	h.settle()
	var got string
	h.e.do(func() {
		r, _ := h.cur().state.Registers().Get('a')
		got = r.Text
	})
	if got != "def" {
		t.Errorf("ダブルクリックで選んだ単語 = %q", got)
	}
}

// 出力にフォーカスがあるときのホイールは、読んでいるカーソルを最後の行へ飛ばさず、ほかのバッファと同じく動かす。追従はカーソルの行で決まる。
//
// req: FR-472
func TestConsoleWheelOutputFocused(t *testing.T) {
	h := startConsole(t, 60, 16, 0, "console")
	h.appendOutput(numbered(60))
	h.keys("<Esc><C-w>w")
	start := h.outView()
	h.keys("3k")
	row, col := h.areaCell(ui.HitConsoleInput, 0, 4)
	h.mouse("<ScrollWheelUp>", row, col)
	if v := h.outView(); v.top != start.top-3 || v.cursor.Line != start.last-3 {
		t.Fatalf("上へ送った後: %+v, 前 %+v", v, start)
	}
	h.mouse("<ScrollWheelDown><ScrollWheelDown><ScrollWheelDown>", row, col)
	if v := h.outView(); v.top != start.top || v.cursor.Line != start.last-3 {
		t.Errorf("最後の行が見えるまで戻した後: %+v, want 最初の行 %d、カーソルは %d 行目のまま", v, start.top, start.last-3)
	}
	h.appendOutput("more\n")
	if v := h.outView(); v.top != start.top || v.cursor.Line != start.last-3 {
		t.Errorf("カーソルが最後の行に無いときの書き足し: %+v", v)
	}
	if ci, _ := h.console(); !ci.outFocus {
		t.Errorf("フォーカスが移った: %+v", ci)
	}
}

// キーで、最後の行が一番下の行より上に来るまで送ってあるときは、下へのホイールで何も動かさない（引き戻さない）。上へは今までどおり送り、
// 最後の行が見えている間は追従を止めない。上下の余白（scroll.margin）があっても、送った後の描画で表示領域を動かさない。
//
// req: FR-472
func TestConsoleWheelPastTail(t *testing.T) {
	for _, margin := range []int{0, 5} {
		for _, outFocus := range []bool{false, true} {
			t.Run(fmt.Sprintf("margin=%d,outFocus=%v", margin, outFocus), func(t *testing.T) {
				h := startConsole(t, 60, 24, margin, "console")
				h.appendOutput(numbered(60))
				h.keys("<Esc><C-w>w14<C-e>")
				if !outFocus {
					h.keys("<C-w>w")
				}
				start := h.outView()
				if start.top+start.rows-1 != start.last+14 || start.cursor.Line != start.last {
					t.Fatalf("キーで送った後: %+v\n%s", start, h.term.screen())
				}
				row, col := h.areaCell(ui.HitConsoleOutput, 0, 4)
				h.mouse("<ScrollWheelDown><ScrollWheelDown>", row, col)
				h.keys("<F1>")
				if v := h.outView(); v != start {
					t.Errorf("下へのホイールの後: %+v, want %+v", v, start)
				}
				h.mouse("<ScrollWheelUp>", row, col)
				h.keys("<F1>")
				if v := h.outView(); v.top != start.top-3 || v.cursor.Line != start.last {
					t.Errorf("上へのホイールの後: %+v, 前 %+v", v, start)
				}
			})
		}
	}
}

// 出力にフォーカスが無く、読んでいたカーソルが最後の行より上にあるときは、上へのホイールで追従を始めない（カーソルを最後の行へ飛ばさない）。
// 下へのホイールは、表示領域が動かなくても、最後の行が見えているので追従を始める。
//
// req: FR-472
func TestConsoleWheelParkedCursor(t *testing.T) {
	h := startConsole(t, 60, 16, 0, "console")
	h.appendOutput("a\nb\nc\nd\n")
	h.keys("<Esc><C-w>w2k<C-w>w")
	start := h.outView()
	if start.cursor.Line != start.last-2 || start.top != 0 {
		t.Fatalf("送る前: %+v", start)
	}
	row, col := h.areaCell(ui.HitConsoleOutput, 0, 4)
	h.mouse("<ScrollWheelUp>", row, col)
	if v := h.outView(); v != start {
		t.Errorf("上へのホイールの後: %+v, want %+v", v, start)
	}
	h.mouse("<ScrollWheelDown>", row, col)
	if v := h.outView(); v.top != 0 || v.cursor.Line != v.last {
		t.Errorf("下へのホイールの後: %+v", v)
	}
}

// 押した部品の外へドラッグしても、押した部品の中の選択のままである。出力の途中の行から入力の行までドラッグすると、はみ出した行の分だけ
// 出力を送って、見えている最後の行まで選ぶ。入力の行から出力までドラッグすると、入力の行の中を選ぶ。
//
// req: FR-472
func TestConsoleDragOutside(t *testing.T) {
	h := startConsole(t, 60, 16, 0, "console")
	h.appendOutput(numbered(60))
	h.keys("typed text")
	outRow, col := h.areaCell(ui.HitConsoleOutput, 2, 1+3)
	inRow, _ := h.areaCell(ui.HitConsoleInput, 0, 0)
	h.mouse("<ScrollWheelUp><ScrollWheelUp><ScrollWheelUp>", outRow, col)
	start := h.outView()
	h.mouse("<LeftMouse>", outRow, col)
	h.mouse("<LeftDrag>", inRow, col)
	// 出力の下の端から入力の行までは、区切りの行を含めて 2 行はみ出している。
	want := outView{
		top: start.top + 2, rows: start.rows, last: start.last, mode: command.ModeVisual,
		cursor: buffer.Position{Line: start.top + 2 + start.rows - 1, Byte: 3},
	}
	if v := h.outView(); v != want {
		t.Errorf("入力の行までドラッグした後: %+v, want %+v", v, want)
	}
	h.mouse("<LeftRelease>", inRow, col)

	inRow, col = h.areaCell(ui.HitConsoleInput, 0, 1+2+6)
	h.mouse("<LeftMouse>", inRow, col)
	h.mouse("<LeftDrag>", outRow, col-3)
	h.mouse("<LeftRelease>", outRow, col-3)
	if ci := h.conInput(); ci.outFocus || ci.mode != command.ModeVisual || ci.cursor != 3 || ci.input != "typed text" {
		t.Errorf("入力の行から出力までドラッグした後: %+v", ci)
	}
}

// 出力が窓に収まっているとき、空のとき、窓が低くて出力の行が無いときのホイールとクリックは、誤りにならず、追従も止めない。
//
// req: FR-472
func TestConsoleMouseSmall(t *testing.T) {
	for _, margin := range []int{0, 5} {
		h := startConsole(t, 60, 16, margin, "complete") // 出力は空で始まる
		row, col := h.areaCell(ui.HitConsoleOutput, 0, 4)
		h.mouse("<ScrollWheelUp><ScrollWheelDown>", row, col)
		h.click(row+1, col)
		if ci, _ := h.console(); !ci.outFocus || ci.outLine != 0 {
			t.Errorf("空の出力を押した後: %+v", ci)
		}
		row, col = h.areaCell(ui.HitConsoleInput, 0, 4)
		h.click(row, col)
		h.appendOutput("a\nb\nc\n")
		row, col = h.areaCell(ui.HitConsoleOutput, 0, 4)
		h.mouse("<ScrollWheelUp>", row, col)
		if v := h.outView(); v.top != 0 || v.cursor.Line != v.last {
			t.Errorf("収まっている出力の上のホイール（余白 %d）: %+v", margin, v)
		}
		h.mouse("<ScrollWheelDown>", row, col)
		if v := h.outView(); v.top != 0 || v.cursor.Line != v.last {
			t.Errorf("収まっている出力の下へのホイール（余白 %d）: %+v", margin, v)
		}
	}

	h := startConsole(t, 60, 6, 0, "console") // 枠線の中は 1 行で、入力の行だけになる
	h.appendOutput(numbered(20))
	row, col := h.areaCell(ui.HitConsoleInput, 0, 4)
	h.mouse("<ScrollWheelUp><ScrollWheelDown><ScrollWheelUp>", row, col)
	if v := h.outView(); v.cursor.Line != v.last {
		t.Errorf("出力の行が無い窓のホイール: %+v", v)
	}
	h.click(row, col)
	if ci, _ := h.console(); ci.outFocus || ci.mode != command.ModeInsert {
		t.Errorf("出力の行が無い窓のクリック: %+v", ci)
	}
}

// 切り替えの部品の子の組でもホイールとクリックが効き、見出しの行の子の名前のクリックは子を切り替える。
//
// req: FR-472
func TestConsoleMouseSwitcher(t *testing.T) {
	h := startConsole(t, 80, 16, 0, "switcher")
	h.keys("R")
	h.settle()
	h.appendOutput(numbered(60))
	start := h.outView()
	row, col := h.areaCell(ui.HitConsoleInput, 0, 4)
	h.mouse("<ScrollWheelUp>", row, col)
	if v := h.outView(); v.top != start.top-3 {
		t.Errorf("ホイールの後: %+v, 前 %+v", v, start)
	}
	h.keys("iabc")
	row, col = h.areaCell(ui.HitConsoleOutput, 1, 1)
	h.click(row, col)
	if si, _ := h.switcher(); si.sel != "repl" || !si.curIsOut || si.mode != command.ModeNormal {
		t.Errorf("出力を押した後: %+v", si)
	}
	row, col = h.areaCell(ui.HitChild, 0, 2)
	h.click(row, col)
	if si, _ := h.switcher(); si.sel != "tree" {
		t.Errorf("見出しの行を押した後: %+v", si)
	}
	h.keys("R")
	h.settle()
	if si, _ := h.switcher(); si.sel != "repl" || !si.curIsOut {
		t.Errorf("戻った後: %+v", si)
	}
}

// 分割したペインの組でも、その client の画面の位置でホイールとクリックが効く。
//
// req: FR-472
func TestConsoleMousePane(t *testing.T) {
	var calls muxCalls
	cfg := Config{Extensions: fakeSpecs(t)}
	calls.config(&cfg)
	h := start(t, cfg)
	peer := h.attach(ClientInfo{ID: 2, Pane: "%9"})
	peer.keys(":option.set mouse.enabled true<CR>:fake.pane console<CR>")
	h.eventually("OpenPane", func() bool { _, ok := calls.last(true); return ok })
	call, _ := calls.last(true)
	h.waitPaneOpened(call.view)
	comp := h.attachComponent(call.view, true)
	comp.waitScreen("welcome")
	comp.keys("flood 60<CR>")
	comp.waitScreen("line 59")
	comp.keys("typing")
	h.settle()
	var pane *floatState
	h.e.do(func() { pane = h.e.viewOf(h.clientOf(peer.term)).panes[0] })
	mouse := func(key string, area ui.HitArea) {
		t.Helper()
		row := -1
		h.e.do(func() {
			r := pane.remote.r
			for y := range r.Height {
				if row < 0 && r.HitTest(y, 5, ui.HitNone).Area == area {
					row = y
				}
			}
		})
		if row < 0 {
			t.Fatalf("種類 %d の場所が無い:\n%s", area, comp.term.screen())
		}
		for _, k := range editcmd.MustParseKeys(key) {
			comp.term.in <- TermEvent{Key: k, MouseRow: row, MouseCol: 5}
			h.sent++
		}
		h.settle()
	}
	state := func() (ci consoleInfo, top int) {
		h.e.do(func() { ci, top = consoleOf(pane), pane.con.out.state.Viewport.Top() })
		return ci, top
	}
	_, top := state()
	mouse("<ScrollWheelUp>", ui.HitConsoleInput)
	if ci, got := state(); got != top-3 || ci.input != "typing" || ci.mode != command.ModeInsert || ci.outFocus {
		t.Errorf("ペインのホイールの後: top %d（前 %d）、%+v", got, top, ci)
	}
	// ステータス行とコマンドラインの行の上でも、入力の行にいるまま出力を送る。
	mouse("<ScrollWheelUp>", ui.HitStatusLine)
	mouse("<ScrollWheelUp>", ui.HitCommandLine)
	if ci, got := state(); got != top-9 || ci.input != "typing" || ci.mode != command.ModeInsert || ci.outFocus {
		t.Errorf("ペインのステータス行とコマンドラインの行の上のホイールの後: top %d（前 %d）、%+v", got, top, ci)
	}
	mouse("<LeftMouse><LeftRelease>", ui.HitConsoleOutput)
	if ci, got := state(); !ci.outFocus || ci.mode != command.ModeNormal || ci.outLine != got {
		t.Errorf("ペインの出力を押した後: top %d、%+v", got, ci)
	}
	mouse("<LeftMouse><LeftRelease>", ui.HitConsoleInput)
	if ci, _ := state(); ci.outFocus || ci.cursor != 2 {
		t.Errorf("ペインの入力の行を押した後: %+v", ci)
	}
}
