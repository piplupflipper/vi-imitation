package editor

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// 書き足すテキストと入力の行の組の出力の折り返し（FR-503）のテスト。

// startWrapConsole は、startConsole と同じ組を、行を折り返す設定で開く。keys は、開く前に打つキー（ほかの設定）である。
// 窓の本文の幅は、端末の幅から 4 を引いた列数である（枠線と左右の余白）。
func startWrapConsole(t *testing.T, width, height, margin int, keys string) *harness {
	t.Helper()
	term := newFakeTerm()
	term.w, term.h = width, height
	h := startTerm(t, term, Config{Extensions: fakeSpecs(t), Symbols: ui.Symbols{ui.SymbolPopupBorder: "┌─┐│┘─└│"}})
	h.keys(fmt.Sprintf(":option.set mouse.enabled true<CR>:option.set scroll.margin %d<CR>:set wrap<CR>%s:fake.popup console<CR>", margin, keys))
	h.eventually("組", func() bool { return h.floatInLoop() != nil })
	var view uint64
	h.e.do(func() { view = h.floatInLoop().id })
	h.waitPopupOpened(view)
	return h
}

// outRows は、直前に描いた画面の、組の出力の行（枠線を除く。右の空白を落とす）を返す。
// 出力の最後に収まりきらない行の印（"@@@"）は、書き足しで付くことがあるので落とす。
func (h *harness) outRows() []string {
	h.t.Helper()
	h.settle()
	row, _ := h.areaCell(ui.HitConsoleOutput, 0, 0)
	rows := h.outView().rows
	var out []string
	for _, l := range strings.Split(h.term.screen(), "\n")[row : row+rows] {
		l = strings.TrimSuffix(strings.TrimRight(l, " "), "│")
		l = strings.TrimSuffix(strings.TrimRight(strings.TrimPrefix(strings.TrimLeft(l, " "), "│ "), " "), "@@@")
		out = append(out, strings.TrimRight(l, " "))
	}
	return out
}

// wrapState は、組の出力の追従の状態と縦の位置である。
type wrapState struct {
	top, skip int
	cursor    buffer.Position
	row, rows int // カーソルの見た目の行と、その行の見た目の行の数
	last      int
	high      int // 出力の行数
	reading   bool
	held      bool // ビジュアルモードかキーの列の途中に書き足され、追従を止めているか
	shown     bool // 最後の見た目の行が見えているか
	inside    bool // カーソルが窓の中か
}

// following は、末尾に追従しているか（カーソルが最後の行にあり、読んでいるのでも、選択の間に止めているのでもないか）を返す。
func (w wrapState) following() bool { return w.cursor.Line == w.last && !w.reading && !w.held }

func (h *harness) wrapState() (w wrapState) {
	h.t.Helper()
	h.settle()
	h.e.do(func() {
		f := h.floatInLoop()
		out := f.con.out
		vp, st := out.state.Viewport, out.state
		w.top, w.skip, w.cursor, w.last = vp.Top(), vp.(consoleOutViewport).Skip(), st.Cursor(), out.buf.LineCount()-1
		w.row, w.rows = h.e.consoleRow(out, w.cursor)
		w.high = vp.Rows()
		w.reading, w.held = f.readingTail(), f.followHeld
		n, at, sl := -w.skip, -1, st.ScreenLines
		for l := w.top; l <= w.last; l++ {
			if l == w.cursor.Line {
				at = n + w.row
			}
			n += sl.Rows(l, out.buf.Line(l))
			if n > 100000 {
				break
			}
		}
		w.shown, w.inside = n <= vp.Rows(), at >= 0 && at < vp.Rows()
	})
	return w
}

// 折り返した出力は、最後の見た目の行まで見せて追従する。最後の行が窓より高くても、行の途中に少しずつ書き足しても、
// 高い行の後に短い行が続いても同じで、短い行の上には高い行の終わりが見える。
//
// req: FR-503
func TestConsoleWrapFollow(t *testing.T) {
	for _, margin := range []int{0, 3} {
		h := startWrapConsole(t, 24, 12, margin, "") // 本文の幅は 20、出力は 5 行
		want := func(when string, rows ...string) {
			t.Helper()
			if got := h.outRows(); !slices.Equal(got, rows) {
				t.Fatalf("余白 %d, %s: %q, want %q\n%s", margin, when, got, rows, h.term.screen())
			}
		}
		want("開いた後", "welcome", "", "", "", "")
		h.appendOutput("abcdefghijklmnopqrstuvwxyz")
		want("折り返した行", "welcome", "abcdefghijklmnopqrst", "uvwxyz", "", "")
		for i := range 10 {
			h.appendOutput(strings.Repeat(string(rune('0'+i)), 20))
			if w := h.wrapState(); !w.shown || w.row != w.rows-1 {
				t.Fatalf("余白 %d, 行の途中の書き足し %d: %+v", margin, i, w)
			}
		}
		// 26 文字の後なので、数字は見た目の行の 6 列目で替わる。
		want("窓より高い行", "<<<55566666666666666", "66666677777777777777", "77777788888888888888", "88888899999999999999", "999999")
		h.appendOutput("\nshort\n")
		want("高い行の後の短い行", "<<<66677777777777777", "77777788888888888888", "88888899999999999999", "999999", "short")
		h.appendOutput(strings.Repeat("x", 45) + "\n")
		want("さらに折り返す行", "<<<999", "short", strings.Repeat("x", 20), strings.Repeat("x", 20), "xxxxx")
	}
}

// 全角文字、タブ文字、単語の切れ目、続きの行の記号は、本文と同じ規則で折り返す。色の範囲は、折り返した続きの行にも付く。
//
// req: FR-503
func TestConsoleWrapLayout(t *testing.T) {
	h := startWrapConsole(t, 24, 15, 0, ":option.set tab.width 8<CR>")
	h.appendOutput("a日本語の文章が続きます\n123456789012345678\tzz\n")
	want := []string{"welcome", "a日本語の文章が続き>", "ます", "123456789012345678", "    zz", "", "", ""}
	if got := h.outRows(); !slices.Equal(got, want) {
		t.Errorf("文字の切れ目: %q, want %q", got, want)
	}
	h.appendOutput("hello wonderful world again\n")
	h.keys("<Esc>:set linebreak<CR>")
	if got := h.outRows(); !slices.Contains(got, "hello wonderful") || !slices.Contains(got, "world again") {
		t.Errorf("単語の切れ目: %q", got)
	}
	h.e.do(func() {
		h.e.appendFloatText(h.floatInLoop(), strings.Repeat("c", 30)+"\n", []ext.ViewSpan{{Start: 18, End: 24, Style: "keyword"}})
	})
	h.eventually("色の層", func() bool { return h.floatInLoop().con.out.decoView != nil })
	h.keys("<F1>")
	h.settle()
	row, col := -1, -1
	for i, l := range strings.Split(h.term.screen(), "\n") {
		if j := strings.Index(l, strings.Repeat("c", 20)); j >= 0 {
			row, col = i, len([]rune(l[:j]))
		}
	}
	if row < 0 {
		t.Fatalf("書き足した行が無い:\n%s", h.term.screen())
	}
	h.term.mu.Lock()
	defer h.term.mu.Unlock()
	plain := h.term.last.Grid.At(row, col).Attr
	for i := range 30 {
		if got := h.term.last.Grid.At(row+i/20, col+i%20).Attr != plain; got != (i >= 18 && i < 24) {
			t.Errorf("%d 文字目に色が付いているか = %v", i, got)
		}
	}
}

// 折り返した出力の中を上へ動いて読んでいる間は、書き足されても見ている行が動かない。最後の行の中で動いたときも、入力の行にフォーカスを
// 置いたままホイールで送ったときも同じである。G、下へのホイール、入力の行の送信で、末尾への追従に戻る。
//
// req: FR-503
func TestConsoleWrapReading(t *testing.T) {
	line := func(n int) string { // 見た目の行ごとに番号を付けた、n 行に折り返す 1 行
		var b strings.Builder
		for i := range n {
			fmt.Fprintf(&b, "%-20s", fmt.Sprintf("row%d", i))
		}
		return b.String()
	}
	for _, margin := range []int{0, 2} {
		for _, c := range []struct {
			name string
			up   func(h *harness)
			back func(h *harness)
		}{
			{"gk", func(h *harness) { h.keys("<Esc><C-w>w3gk") }, func(h *harness) { h.keys("G") }},
			{"1 行の gk", func(h *harness) { h.keys("<Esc><C-w>wgk") }, func(h *harness) { h.keys("G") }},
			{"C-u", func(h *harness) { h.keys("<Esc><C-w>w<C-u><C-u>") }, func(h *harness) { h.keys("G") }},
			{"C-y", func(h *harness) { h.keys("<Esc><C-w>w4<C-y>") }, func(h *harness) { h.keys("$") }},
			{"k", func(h *harness) { h.keys("<Esc><C-w>wk") }, func(h *harness) { h.keys("G") }},
			{"wheel", func(h *harness) {
				row, col := h.areaCell(ui.HitConsoleOutput, 0, 4)
				h.mouse("<ScrollWheelUp>", row, col)
			}, func(h *harness) {
				row, col := h.areaCell(ui.HitConsoleOutput, 0, 4)
				for range 60 {
					h.mouse("<ScrollWheelDown>", row, col)
				}
			}},
			{"submit", func(h *harness) {
				row, col := h.areaCell(ui.HitConsoleOutput, 0, 4)
				h.mouse("<ScrollWheelUp>", row, col)
			}, func(h *harness) { h.keys("x<CR>") }},
		} {
			t.Run(fmt.Sprintf("%s,margin=%d", c.name, margin), func(t *testing.T) {
				h := startWrapConsole(t, 24, 15, margin, "") // 出力は 8 行
				h.appendOutput(line(30))
				if w := h.wrapState(); !w.shown {
					t.Fatalf("始め: %+v", w)
				}
				c.up(h)
				before, at := h.outRows(), h.wrapState()
				for i, s := range []string{"tail", line(3), line(20) + "\nnext\n", line(2)} {
					h.appendOutput(s)
					got := h.outRows()
					w := h.wrapState()
					if w.top != at.top || w.skip != at.skip || w.cursor != at.cursor || !slices.Equal(got, before) {
						t.Fatalf("書き足し %d で動いた: %+v, 前 %+v\n%q\n%q", i, w, at, got, before)
					}
				}
				c.back(h)
				if c.name == "C-y" {
					h.keys("G")
				}
				h.settle()
				h.appendOutput("more")
				if w := h.wrapState(); !w.shown || w.row != w.rows-1 || w.cursor.Line != w.last {
					t.Fatalf("戻した後: %+v\n%s", w, h.term.screen())
				}
			})
		}
	}
}

// 上の行から最後の行へ戻ると、その行の全体が窓に入るなら追従し、窓より高ければ読み進めている途中として追従しない。
// ビジュアルモードの間は追従せず、選択も広げない。抜けたときに動いていなければ追従に戻り、最後の行の中で上へ動いていれば戻らない。
//
// req: FR-503
func TestConsoleWrapReturn(t *testing.T) {
	h := startWrapConsole(t, 24, 15, 0, "")
	h.appendOutput("one\n" + strings.Repeat("a", 50))
	h.keys("<Esc><C-w>wkj")
	h.appendOutput("bbbb")
	if w := h.wrapState(); !w.shown || w.cursor.Line != w.last || w.row != w.rows-1 {
		t.Errorf("低い行へ戻った後: %+v", w)
	}
	h.appendOutput("\n" + strings.Repeat("c", 300))
	h.keys("k0j")
	at := h.wrapState()
	h.appendOutput("dddd")
	if w := h.wrapState(); w.top != at.top || w.skip != at.skip || w.cursor != at.cursor {
		t.Errorf("高い行へ入った後: %+v, 前 %+v", w, at)
	}
	h.keys("G")

	// 選択の間に行が伸びても、選択の終わりは動かない。
	h.keys("v")
	at = h.wrapState()
	h.appendOutput(strings.Repeat("e", 100))
	if w := h.wrapState(); w.cursor != at.cursor || w.top != at.top || w.skip != at.skip {
		t.Errorf("選択の間: %+v, 前 %+v", w, at)
	}
	h.keys("<Esc>")
	if w := h.wrapState(); !w.shown || w.row != w.rows-1 {
		t.Errorf("選択を抜けた後: %+v", w)
	}
	h.keys("vgk")
	h.appendOutput(strings.Repeat("f", 100))
	h.keys("<Esc>")
	at = h.wrapState()
	h.appendOutput(strings.Repeat("g", 100))
	if w := h.wrapState(); w.cursor != at.cursor || w.top != at.top || w.skip != at.skip {
		t.Errorf("選択の中で上へ動いた後: %+v, 前 %+v", w, at)
	}
}

// 最後の行を離れて戻るキーの列のどこで出力が書き足されても、戻った後は追従していて、次の書き足しで末尾へ移る（#1104）。
// k と j の間に書き足されると、j の後のカーソルは最後の行の途中の見た目の行に残るが、追従は続く。
//
// req: FR-503
func TestConsoleWrapReturnDuringAppend(t *testing.T) {
	for _, c := range []struct {
		keys []string
		text string // キーの途中に書き足すテキスト
	}{
		{[]string{"k", "j"}, "bbbb"},
		{[]string{"k", "0", "j"}, strings.Repeat("b", 30)},
		{[]string{"2", "k", "2", "j"}, "bbbb"},
		{[]string{"k", "G"}, "bbbb\nnew"},
		{[]string{"g", "k", "G"}, "bbbb\nnew"},
		{[]string{"v", "<Esc>"}, "bbbb\nnew"},
	} {
		for at := range len(c.keys) + 1 {
			before, after := strings.Join(c.keys[:at], ""), strings.Join(c.keys[at:], "")
			t.Run(fmt.Sprintf("%s,%q,%s", before, c.text, after), func(t *testing.T) {
				h := startWrapConsole(t, 24, 15, 0, "")
				h.appendOutput("one\n" + strings.Repeat("a", 50))
				h.keys("<Esc><C-w>w" + before)
				h.appendOutputOnly(c.text)
				h.keys(after)
				if w := h.wrapState(); !w.shown || !w.following() {
					t.Fatalf("戻った後: %+v\n%s", w, h.term.screen())
				}
				h.appendOutput("next")
				if w := h.wrapState(); !w.shown || !w.following() || w.row != w.rows-1 {
					t.Errorf("次の書き足しの後: %+v\n%s", w, h.term.screen())
				}
			})
		}
	}
}

// 折り返した行のヤンクに、折り返しの改行は入らない。見た目の行をまたぐ検索と選択と、続きの行のクリックは、見た目の位置と合う。
//
// req: FR-503
func TestConsoleWrapSelectSearchClick(t *testing.T) {
	h := startWrapConsole(t, 24, 15, 0, "")
	text := "日本語abcdefghijklmnopqrstuvwxyz0123456789"
	h.appendOutput(text + "\nend\n")
	reg := func() (s string) {
		h.settle()
		h.e.do(func() {
			r, _ := h.floatInLoop().con.out.state.Registers().Get('a')
			s = r.Text
		})
		return s
	}
	h.keys(`<Esc><C-w>wggj"ayy`)
	if got := reg(); got != text+"\n" && got != text {
		t.Errorf("yy = %q", got)
	}
	h.keys(`0vgj"ay`)
	// 1 行目は 日本語（6 列）と a から n まで。その下の 0 列目は o である。
	if got := reg(); got != "日本語abcdefghijklmno" {
		t.Errorf("vgjy = %q", got)
	}
	h.keys("gg/mnopq<CR>")
	if w := h.wrapState(); w.cursor != (buffer.Position{Line: 1, Byte: strings.Index(text, "mnopq")}) {
		t.Errorf("検索の後: %+v", w)
	}
	for _, c := range []struct {
		dy, dx int
		want   string
	}{{1, 1 + 2, "本"}, {1, 1 + 19, "n"}, {2, 1, "o"}, {2, 1 + 5, "t"}, {3, 1, "8"}, {3, 1 + 10, "9"}} {
		row, col := h.areaCell(ui.HitConsoleOutput, c.dy, c.dx)
		h.click(row, col)
		if w := h.wrapState(); w.cursor != (buffer.Position{Line: 1, Byte: strings.Index(text, c.want)}) {
			t.Errorf("%d 行 %d 列を押した後: %+v, want %s", c.dy, c.dx, w.cursor, c.want)
		}
	}
	// ドラッグで、見た目の行をまたいで選ぶ。
	row, col := h.areaCell(ui.HitConsoleOutput, 1, 1+6)
	h.mouse("<LeftMouse>", row, col)
	h.mouse("<LeftDrag>", row+2, col-6)
	h.mouse("<LeftRelease>", row+2, col-6)
	h.keys(`"ay`)
	if got := reg(); got != "abcdefghijklmnopqrstuvwxyz012345678" {
		t.Errorf("ドラッグの後のヤンク = %q", got)
	}
}

// :set wrap と :set nowrap は、開いている組にも効く。末尾に追従していれば、切り替えた後も末尾を見せる。折り返しをやめたら、
// 行の先頭から見せる。端末の幅と高さが変わったら、新しい幅で折り返し直して末尾を見せる。
//
// req: FR-503
func TestConsoleWrapToggleAndResize(t *testing.T) {
	h := startWrapConsole(t, 24, 15, 0, "")
	var b strings.Builder
	for i := range 20 {
		fmt.Fprintf(&b, "%-30d|\n", i)
	}
	h.appendOutput(b.String())
	if w := h.wrapState(); !w.shown || w.row != 1 {
		t.Fatalf("始め: %+v", w)
	}
	h.keys("<Esc>:set nowrap<CR>")
	if got := h.outRows(); !slices.Equal(got, []string{"12", "13", "14", "15", "16", "17", "18", "19"}) {
		t.Errorf("nowrap: %q", got)
	}
	h.appendOutput("20\n")
	if got := h.outRows(); got[7] != "20" {
		t.Errorf("nowrap の書き足し: %q", got)
	}
	h.keys(":set wrap<CR>")
	if got := h.outRows(); got[7] != "20" || got[6] != "          |" || got[5] != "19" {
		t.Errorf("wrap: %q", got)
	}
	// 利用者が最後の行へ動かしたカーソルは、列を変えない。
	h.keys("<C-w>wkj:set nowrap<CR>")
	if got := h.outRows(); got[7] != "20" || got[0] != "13" {
		t.Errorf("動かした後の nowrap: %q", got)
	}
	h.keys(":set wrap<CR><C-w>w")
	h.appendOutput(strings.Repeat("z", 400))
	for _, size := range [][2]int{{44, 14}, {20, 14}, {20, 20}, {30, 9}, {60, 30}} {
		h.term.in <- TermEvent{Resize: true, Width: size[0], Height: size[1]}
		h.eventually("大きさ", func() bool { return h.e.renderer.Width == size[0] && h.e.renderer.Height == size[1] })
		h.keys("<F1>")
		got := h.outRows()
		if w := h.wrapState(); !w.shown || !strings.HasSuffix(got[len(got)-1], "z") {
			t.Errorf("%v: %+v %q", size, w, got)
		}
	}
}

// 行数の上限を超えて古い行を捨てても、読んでいる所は動かず、追従しているときは末尾の下が空かない。
//
// req: FR-503
func TestConsoleWrapDrop(t *testing.T) {
	h := startWrapConsole(t, 24, 15, 0, "")
	var b strings.Builder
	for i := range ext.ViewTextMaxLines - 1 {
		fmt.Fprintf(&b, "%d %s\n", i, strings.Repeat("w", i%7*10))
	}
	h.appendOutput(b.String())
	h.appendOutput(strings.Repeat("s\n", 6))
	if got := h.outRows(); got[0] == "" || got[7] != "s" || got[2] != "s" || got[1] == "s" {
		t.Errorf("追従しているとき: %q", got)
	}
	h.keys("<Esc><C-w>w500k3gk")
	before := h.outRows()
	for range 3 {
		h.appendOutput(strings.Repeat("t\n", 100))
		if got := h.outRows(); !slices.Equal(got, before) {
			t.Fatalf("捨てた後: %q, 前 %q", got, before)
		}
	}
	h.e.do(func() {
		if n := h.floatInLoop().con.out.buf.LineCount(); n != ext.ViewTextMaxLines {
			t.Errorf("行の数 = %d", n)
		}
	})
}

// view/update で出力を置き換えると、追従しているときは新しい中身の末尾を見せ、短くなっても末尾の下を空けない。
// 最後の行の中を読んでいる間は追従しない。Tail を立てた置き換えは、読んでいても末尾を見せる。
//
// req: FR-503, FR-274
func TestConsoleWrapUpdate(t *testing.T) {
	h := startWrapConsole(t, 24, 15, 0, "")
	h.appendOutput(numbered(50))
	update := func(text string, tail bool) {
		t.Helper()
		h.settle()
		h.e.do(func() {
			h.e.setFloatContent(h.floatInLoop(), ext.ViewComponent{Kind: ext.ViewConsole, Text: text, Tail: tail, Prompt: "> "})
		})
		h.keys("<F1>")
	}
	update(numbered(10), false)
	if got := h.outRows(); got[0] != "line 2" || got[7] != "line 9" {
		t.Errorf("短くした後: %q", got)
	}
	tall := strings.Repeat("a", 400)
	update(tall, false)
	if w := h.wrapState(); !w.shown || w.row != w.rows-1 {
		t.Errorf("高い行に替えた後: %+v", w)
	}
	h.keys("<Esc><C-w>w4gk")
	at := h.wrapState()
	update(tall+strings.Repeat("b", 100), false)
	if w := h.wrapState(); w.top != at.top || w.skip != at.skip || w.cursor != at.cursor {
		t.Errorf("読んでいる間の置き換え: %+v, 前 %+v", w, at)
	}
	update(tall+strings.Repeat("c", 100), true)
	if w := h.wrapState(); !w.shown || w.row != w.rows-1 || w.reading {
		t.Errorf("Tail を立てた置き換え: %+v", w)
	}
	// 読んでいる間に中身が縮んで、カーソルが行末に丸められたら、追従に戻る。
	h.keys("2gk")
	update("short", false)
	if w := h.wrapState(); !w.following() || !w.shown {
		t.Errorf("縮んだ後: %+v", w)
	}
	// 読んでいる間に幅が広がり、カーソルが最後の見た目の行に入っても、動かないキーでは追従に戻らない。
	update(strings.Repeat("d", 190), true)
	h.keys("gk")
	h.term.in <- TermEvent{Resize: true, Width: 64, Height: 15}
	h.eventually("大きさ", func() bool { return h.e.renderer.Width == 64 })
	h.keys("<F1>")
	if w := h.wrapState(); !w.reading {
		t.Errorf("幅を広げて動かないキーを打った後: %+v", w)
	}
}

// 切り替えの部品の子（DAP のペインの REPL）の出力も折り返す。見えていない間に書き足しても、設定を変えても、出し直したときに
// 末尾を見せる。読んでいた子は、出し直しても見ている所が変わらない。ほかの子（テキストの部品）は折り返さない。
//
// req: FR-503, FR-270
func TestConsoleWrapSwitcher(t *testing.T) {
	term := newFakeTerm()
	term.w, term.h = 44, 15
	h := startTerm(t, term, Config{Extensions: fakeSpecs(t)})
	h.keys(":set wrap<CR>")
	openSwitcher(t, h, "switcher")
	add := func(child, text string) {
		t.Helper()
		h.settle()
		h.e.do(func() {
			f := h.floatInLoop()
			h.e.viewAppend(&exthost.ViewAppend{Extension: f.ext, Params: ext.ViewAppendParams{View: ext.ViewID(f.id), Child: child, Text: text}})
		})
	}
	show := func(child string) {
		t.Helper()
		h.settle()
		h.e.do(func() { h.e.selectChild(h.floatInLoop(), h.floatInLoop().sw.index(child), true) })
		h.keys("<F1>")
		h.settle()
	}
	add("repl", strings.Repeat("a", 900)+"END")
	show("repl")
	if w := h.wrapState(); !w.shown || !strings.Contains(h.term.screen(), "END") {
		t.Fatalf("初めて出した後: %+v\n%s", w, h.term.screen())
	}
	show("tree")
	add("repl", strings.Repeat("b", 200)+"\n"+strings.Repeat("c", 500)+"LAST")
	show("repl")
	if w := h.wrapState(); !w.shown || !strings.Contains(h.term.screen(), "LAST") {
		t.Errorf("見えていない間の書き足し: %+v\n%s", w, h.term.screen())
	}
	h.keys("<C-w>w5gk")
	at := h.wrapState()
	show("tree")
	add("repl", strings.Repeat("d", 300)+"\nmore\n")
	show("repl")
	if w := h.wrapState(); w.top != at.top || w.skip != at.skip || w.cursor != at.cursor {
		t.Errorf("読んでいた子を出し直した後: %+v, 前 %+v", w, at)
	}
	h.keys("G")
	show("out")
	add("out", strings.Repeat("e", 200)+"\n")
	h.keys("<F1>")
	h.settle()
	if n := strings.Count(h.term.screen(), strings.Repeat("e", 30)); n != 1 {
		t.Errorf("テキストの子が折り返した（%d 行）:\n%s", n, h.term.screen())
	}
	h.keys(":set nowrap<CR>")
	show("repl")
	if got := h.term.screen(); !strings.Contains(got, "more") || strings.Contains(got, "<<<") {
		t.Errorf("見えていない間の nowrap:\n%s", got)
	}
}

// 無作為な書き足し、キー、ホイール、クリック、大きさの変化の後で、カーソルは窓の中にあり、追従していればいつも最後の見た目の行が見え、
// 追従していなければ書き足しで見ている所が動かず、何もしないキーで縦の位置が変わらない。
//
// req: FR-503
func TestConsoleWrapRandom(t *testing.T) {
	keys := []string{
		"gk", "gj", "k", "j", "3gk", "5gj", "<C-u>", "<C-d>", "<C-b>", "<C-f>", "<C-y>", "<C-e>", "4<C-y>", "4<C-e>",
		"G", "gg", "zt", "zz", "zb", "$", "0", "v", "V", "<Esc>", "g$", "20l", "20h", "12j", "Gkj", "Gk<C-e>j<C-b>", "GG", "G<C-u><C-u>40j", "G30k030j", "2<C-u>", "2<C-b>",
	}
	texts := []string{
		"word ", "日本語の文章。", "\t", "\n", strings.Repeat("long ", 60) + "\n", strings.Repeat("長い", 200), "x\ny\nz\n", strings.Repeat("a", 6000),
		"\n" + strings.Repeat("mid ", 30), numbered(30) + strings.Repeat("中くらい", 12),
	}
	for seed := range uint64(6) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			rng := rand.New(rand.NewPCG(seed, 830)) //nolint:gosec // 再現できる乱数でよい
			set := ""
			if seed%2 == 1 {
				set = ":set linebreak<CR>"
			}
			h := startWrapConsole(t, 24+rng.IntN(40), 9+rng.IntN(16), int(seed%4)*2, set)
			h.keys("<Esc><C-w>w")
			// ノーマルモードの <Esc> は中央のポップアップを閉じるので、選択の間だけ打つ。
			visual := func() (on bool) {
				h.settle()
				h.e.do(func() { on = h.floatInLoop().con.out.state.Mode() != command.ModeNormal })
				return on
			}
			for i := range 100 {
				before := h.wrapState()
				var op string
				appended := false
				switch rng.IntN(11) {
				case 10:
					op = "クリック"
					row, col := h.areaCell(ui.HitConsoleOutput, rng.IntN(before.high), 1+rng.IntN(18))
					h.click(row, col)
				case 0, 1, 2, 3:
					op, appended = texts[rng.IntN(len(texts))], true
					h.appendOutput(op)
				case 4:
					op = "<ScrollWheelUp>"
					if rng.IntN(2) == 0 {
						op = "<ScrollWheelDown>"
					}
					row, col := h.areaCell(ui.HitConsoleOutput, 1, 5)
					h.mouse(op, row, col)
				case 5:
					op = "<C-w>w"
					if visual() {
						h.keys("<Esc>")
					}
					h.keys(op)
				case 6:
					w, ht := 24+rng.IntN(40), 9+rng.IntN(16)
					op = fmt.Sprintf("大きさ %dx%d", w, ht)
					h.term.in <- TermEvent{Resize: true, Width: w, Height: ht}
					h.eventually(op, func() bool { return h.e.renderer.Width == w && h.e.renderer.Height == ht })
				default:
					op = keys[rng.IntN(len(keys))]
					var focused bool
					h.e.do(func() { focused = h.floatInLoop().con.outFocus })
					if !focused || op == "<Esc>" && !visual() {
						continue
					}
					h.keys(op)
				}
				after := h.wrapState()
				if !after.inside {
					t.Fatalf("%d %.20q: カーソルが窓の外: %+v, 前 %+v", i, op, after, before)
				}
				if after.following() && !after.shown {
					t.Fatalf("%d %.20q: 追従しているのに末尾が見えない: %+v, 前 %+v", i, op, after, before)
				}
				if (strings.HasSuffix(op, "<C-u>") || strings.HasSuffix(op, "<C-b>")) && !strings.Contains(op, "j") {
					// 上へ送る操作は、出力の先頭でなければ窓を上へ動かし、カーソルを下へ動かさない。
					if before.cursor.Less(after.cursor) || after.top == before.top && after.skip == before.skip && (before.top > 0 || before.skip > 0) {
						t.Fatalf("%d %.20q: 上へ動かない: %+v, 前 %+v", i, op, after, before)
					}
				}
				if strings.HasSuffix(op, "G") && !visual() && (!after.following() || after.row != after.rows-1) {
					t.Fatalf("%d %.20q: 末尾へ戻らない: %+v, 前 %+v", i, op, after, before)
				}
				if appended {
					follow := before.cursor.Line == before.last && !before.reading && !visual()
					if follow && (!after.shown || after.cursor.Line != after.last || after.row != after.rows-1) {
						t.Fatalf("%d %.20q: 追従しない: %+v, 前 %+v", i, op, after, before)
					}
					// 選択の間に行末の後にいたカーソルへ、見た目の行をまたぐタブ文字が書き足されると、カーソルの見た目の行そのものが変わる。
					tab := op == "\t" && after.row != before.row && after.cursor == before.cursor
					if !follow && !tab && (after.top != before.top || after.skip != before.skip || after.cursor != before.cursor) {
						t.Fatalf("%d %.20q: 読んでいる所が動いた: %+v, 前 %+v", i, op, after, before)
					}
				}
				h.keys("<F1>")
				if again := h.wrapState(); again != after {
					t.Fatalf("%d %.20q: 描き直しで動いた: %+v, 前 %+v", i, op, again, after)
				}
			}
		})
	}
}

// 折り返さない設定では、組の出力の追従とカーソルの列は今までどおりである。
//
// req: FR-272, FR-503
func TestConsoleNoWrapUnchanged(t *testing.T) {
	h := startConsole(t, 24, 15, 0, "console")
	h.appendOutput(strings.Repeat("a", 100) + "\n" + strings.Repeat("b", 100))
	h.e.do(func() {
		out := h.floatInLoop().con.out.state
		if c := out.Cursor(); c != (buffer.Position{Line: 2}) {
			t.Errorf("カーソル = %+v", c)
		}
		out.FeedUnrecorded(editcmd.Rune('$'))
	})
	h.appendOutput("bbb\nc\n")
	if got := h.outRows(); !slices.Equal(got[:4], []string{"welcome", strings.Repeat("a", 20), strings.Repeat("b", 20), "c"}) {
		t.Errorf("出力 = %q", got)
	}
}
