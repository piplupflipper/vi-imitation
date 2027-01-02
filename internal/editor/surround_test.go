package editor

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/option"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// addAttr と delAttr は、試験で色の名前 surround.add と surround.delete に付ける色である。
var (
	addAttr = ui.Attr{Bg: ui.RGB(1, 2, 3)}
	delAttr = ui.Attr{Bg: ui.RGB(7, 8, 9)}
)

// startSurround は、a.txt に text を書いて、surround.highlightMs を ms（負なら書かない）にしたエディタを起動し、タイマーを偽物に差し替える。
func startSurround(t *testing.T, text string, ms int) (*harness, *fakeTimers) {
	t.Helper()
	cfg := Config{
		WorkDir: writeFiles(t, map[string]string{"a.txt": text}),
		Colors:  map[string]ui.Attr{ui.StyleSurroundAdd: addAttr, ui.StyleSurroundDelete: delAttr},
	}
	if ms >= 0 {
		cfg.Options = map[string]option.Value{option.SurroundHighlightMs: option.IntValue(ms)}
	}
	h := start(t, cfg, "a.txt")
	ft := &fakeTimers{}
	h.e.do(func() { h.e.afterFunc = ft.after })
	h.settle()
	return h, ft
}

// rowText は、画面の row 行目の文字を、行末の空白を除いて返す。
func rowText(h *harness, row int) string {
	h.term.mu.Lock()
	defer h.term.mu.Unlock()
	if h.term.last.Grid == nil {
		return ""
	}
	return strings.TrimRight(h.term.last.Grid.RowText(row), " ")
}

// surroundRow は、画面のバッファの n 行目（1 から数える）の文字と、足した囲みの色と消した囲みの色のセルの印を返す。
func surroundRow(h *harness, n int) string {
	return rowText(h, n) + "|" + searchMarks(h.term, n, addAttr) + "|" + searchMarks(h.term, n, delAttr)
}

// 足した囲みは、足した位置に色を付けて示し、消した囲みは、消した位置に色の付いた文字列を残して示す。時間が来たら消す。
// 本文は先に変えてあり、示している間に打ったキーは、変えた後の本文に働く。消した囲みは、次のキーを受けた時点で示すのをやめる。
//
// req: FR-489
func TestSurroundHighlight(t *testing.T) {
	h, ft := startSurround(t, "foo bar baz\n", -1)
	want := func(step, row string, timers int) {
		t.Helper()
		h.settle()
		h.eventually(step+" "+row, func() bool { return surroundRow(h, 1) == row })
		if got := ft.count(); got != timers {
			t.Errorf("%s: タイマー = %d, want %d", step, got, timers)
		}
	}
	h.keys("wsaiw(")
	want("saiw(", "foo (bar) baz|    ^   ^|", 1)
	ft.fire(0)
	want("時間が来た", "foo (bar) baz||", 1)

	h.keys("sr(ffn<CR>")
	want("sr(f", "foo fn(bar) baz|    ^^^   ^|", 2)

	h.keys("sdf")
	want("sdf", "foo fn(bar) baz||    ^^^   ^", 3)
	if got := h.text(); got != "foo bar baz" {
		t.Errorf("示している間の本文 = %q", got)
	}
	ft.fire(2)
	want("時間が来た", "foo bar baz||", 3)

	// 示している間のキーは、変えた後の本文に働く。
	h.keys("usdfx")
	h.settle()
	if got := h.text(); got != "foo ar baz" {
		t.Errorf("sdfx = %q", got)
	}
	want("sdfx", "foo ar baz||", 4)
	h.keys("uusdf")
	want("sdf", "foo fn(bar) baz||    ^^^   ^", 5)
	h.keys("l") // 本文を変えないキーでも、消した囲みを示すのをやめる
	want("l", "foo bar baz||", 5)
	ft.fire(4) // 止めたタイマーが後から来ても、何も起きない
	want("止めたタイマー", "foo bar baz||", 5)

	// . では示し、マクロの再生の中では示さない。
	h.keys("0saiw(W.")
	want(".", "(foo) (bar) baz|      ^   ^|", 7)
	h.keys("u0qasd(q")
	want("qasd(q", "foo bar baz||", 8)
	h.keys("u@a")
	want("@a", "foo bar baz||", 8)

	ft.mu.Lock()
	defer ft.mu.Unlock()
	for i, d := range ft.ds {
		if d != 200*time.Millisecond {
			t.Errorf("%d 番目のタイマー = %v, want 200ms（既定）", i, d)
		}
	}
}

// 設定が 0 なら示さない。ビジュアルモードの複数の囲みと、行ごと足した囲みも示す。
//
// req: FR-484, FR-489
func TestSurroundHighlightOption(t *testing.T) {
	h, ft := startSurround(t, "([a]) b\n", 0)
	h.keys("sd(saiw{")
	h.settle()
	if n := ft.count(); n != 0 || h.e.flash != nil {
		t.Errorf("設定が 0 のタイマー = %d, flash = %v", n, h.e.flash)
	}
	h.keys("uu:option.set surround.highlightMs 50<CR>0v%2sd")
	h.settle()
	h.eventually("v%2sd", func() bool { return surroundRow(h, 1) == "([a]) b||^^ ^^" })
	h.keys("uVsa(")
	h.settle()
	h.eventually("Vsa(", func() bool {
		return surroundRow(h, 1) == "(|^|" && surroundRow(h, 2) == "([a]) b||" && surroundRow(h, 3) == ")|^|"
	})
}

// 足したタグは色で示し、消したタグは消した位置に残して示す。属性の途中で改行した開始タグは、1 行にして示す。行ごと消したタグは示さない。
//
// req: FR-489, FR-490, FR-491
func TestTagHighlight(t *testing.T) {
	h, _ := startSurround(t, "word\n<p\n  id=\"a\">x</p>\n", -1)
	want := func(step string, rows ...string) {
		t.Helper()
		h.settle()
		for i, row := range rows {
			h.eventually(step+" "+row, func() bool { return surroundRow(h, i+1) == row })
		}
	}
	h.keys("saiwtb<CR>")
	want("saiwtb", "<b>word</b>|^^^    ^^^^|", "<p||")
	h.keys("srttu<CR>")
	want("srttu", "<u>word</u>| ^       ^|")
	h.keys("jsdt")
	want("sdt", "<u>word</u>||", `<p   id="a">x</p>||^^^^^^^^^^^^ ^^^^`)
	if got := h.text(); got != "<u>word</u>\nx" {
		t.Errorf("示している間の本文 = %q", got)
	}
	h.keys("Vsatdiv<CR>")
	want("Vsat", "<u>word</u>||", "<div>|^^^^^|", "x||") // </div> の行は、画面の下に隠れる
	h.keys("sdt")
	want("行ごと消す sdt", "<u>word</u>||", "x||")
}

// 省略の書き方の . は、ファイルの種類が JSX か TSX なら className になる。
//
// req: FR-490
func TestTagClassNameByFile(t *testing.T) {
	h := start(t, Config{WorkDir: writeFiles(t, map[string]string{"a.txt": "foo\n"})}, "a.txt")
	for _, tt := range []struct{ fileType, want string }{
		{"typescriptreact", `<p className="x">foo</p>`}, {"javascriptreact", `<p className="x">foo</p>`}, {"html", `<p class="x">foo</p>`},
	} {
		h.keys(":option.set filetype " + tt.fileType + "<CR>saiwtp.x<CR>")
		h.settle()
		if got := h.text(); got != tt.want {
			t.Errorf("%s: %q, want %q", tt.fileType, got, tt.want)
		}
		h.keys("u")
	}
}

// 囲みの関数名と文字列の入力欄は、コマンドラインの行に、問いの文と打った中身を出す。設定 commandLine.popup が真なら、
// : と同じく画面の上のポップアップに出す。
//
// req: FR-488
func TestSurroundInputDraw(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "foo bar\n"})
	h := start(t, Config{WorkDir: dir}, "a.txt")
	last := func() string {
		_, rows := h.term.Size()
		return rowText(h, rows-1)
	}
	for _, tt := range []struct{ keys, want string }{
		{"saiwf", "関数名:"}, {"fn", "関数名: fn"}, {"<Esc>", ""}, {"saiwi", "前の文字列:"}, {"a b<CR>", "後ろの文字列:"}, {"c", "後ろの文字列: c"},
	} {
		h.keys(tt.keys)
		h.settle()
		h.eventually(tt.keys, func() bool { return last() == tt.want })
	}
	h.keys("<CR>")
	h.settle()
	if got := h.text(); got != "a bfooc bar" {
		t.Errorf("text = %q", got)
	}
	h.keys("u:option.set commandLine.popup true<CR>saiwffn")
	h.settle()
	h.eventually("ポップアップ", func() bool {
		return !strings.Contains(last(), "関数名") && strings.Contains(rowText(h, 3), "関数名: fn")
	})
}

// ペインの部品の client とポップアップの部品の client の画面にも、入力欄を出す。書き足すテキストと入力の行の組の入力の行でも、
// 入力欄への貼り付けは、末尾の改行を捨てる（入力の行への貼り付けのように、空白にしない）。
//
// req: FR-488
func TestSurroundInputComponents(t *testing.T) {
	for _, pane := range []bool{true, false} {
		t.Run(fmt.Sprintf("pane=%v", pane), func(t *testing.T) {
			var calls muxCalls
			cfg := Config{Extensions: fakeSpecs(t)}
			calls.config(&cfg)
			h := start(t, cfg)
			peer := h.attach(ClientInfo{ID: 2, Pane: "%9"})
			open := ":fake.popup console<CR>"
			if pane {
				open = ":fake.pane console<CR>"
			}
			peer.keys(open)
			h.eventually("部品を開く呼び出し", func() bool { _, ok := calls.last(pane); return ok })
			call, _ := calls.last(pane)
			if pane {
				h.waitPaneOpened(call.view)
			} else {
				h.waitPopupOpened(call.view)
			}
			comp := h.attachComponent(call.view, pane)
			comp.waitScreen("welcome")

			comp.keys("word<Esc>saiwf")
			comp.waitScreen("関数名:")
			comp.term.in <- TermEvent{Paste: "fn\n"}
			h.sent++
			comp.waitScreen("関数名: fn")
			comp.keys("<CR>")
			comp.waitScreen("fn(word)")
			if strings.Contains(comp.term.screen(), "関数名") {
				t.Errorf("確定した後も入力欄を出している:\n%s", comp.term.screen())
			}
		})
	}
}

// 入力欄への貼り付けは、末尾の改行を捨て、改行では確定しない。: への貼り付けの改行は、今までどおり文字 CR として入る。
//
// req: FR-488
func TestSurroundInputPaste(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "word one\n"})
	h := start(t, Config{WorkDir: dir}, "a.txt")
	line := func() (s string) {
		h.e.do(func() { s = h.cur().state.CommandLine() })
		return s
	}
	h.keys("saiwf")
	h.paste("fn\n")
	h.settle()
	if got := line(); got != "fn" || h.text() != "word one" {
		t.Errorf("貼った後: 入力欄 %q, 本文 %q", got, h.text())
	}
	h.keys("<CR>")
	h.settle()
	if got := h.text(); got != "fn(word) one" {
		t.Errorf("text = %q", got)
	}
	h.keys(":")
	h.paste("a\n")
	h.settle()
	if got := line(); got != "a\r" {
		t.Errorf(": に貼った後の中身 = %q", got)
	}
}

// 入力欄を出している間に、本文が外から変わっても、ずらした後の位置を囲む。
//
// req: FR-488
func TestSurroundInputWhileEdited(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "x\nfoo bar\n"})
	h := start(t, Config{WorkDir: dir}, "a.txt")
	for _, tt := range []struct{ before, want string }{
		{"jwsaiwf", "new\nx\nfoo fn(bar)"},
		{"uGwvesaf", "new\nnew\nx\nfoo fn(bar)"},
	} {
		h.keys(tt.before)
		h.settle()
		h.e.do(func() {
			bs := h.cur()
			tx := buffer.Transaction{BaseVersion: bs.buf.Version(), Edits: []buffer.Edit{{Text: "new\n"}}}
			if _, err := h.e.applyExternal(bs.bufferState, tx); err != nil {
				t.Error(err)
			}
			if bs.state.Mode() != command.ModeCommandLine {
				t.Errorf("%s: mode = %v", tt.before, bs.state.Mode())
			}
		})
		h.keys("fn<CR>")
		h.settle()
		if got := h.text(); got != tt.want {
			t.Errorf("%s: text = %q, want %q", tt.before, got, tt.want)
		}
	}
}
