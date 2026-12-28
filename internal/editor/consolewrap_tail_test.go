package editor

import (
	"fmt"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// 折り返した出力の、末尾への追従に戻る操作と、追従を止める操作（FR-503。PR #839 のレビュー）のテスト。

// rowsLine は、見た目の行ごとに row0 からの番号を付けた、20 列で n 行に折り返す 1 行を返す（最後の見た目の行も 20 列である）。
func rowsLine(n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "%-19s.", fmt.Sprintf("row%d", i))
	}
	return b.String()
}

// startTailConsole は、本文の幅が 20 列、出力が 8 行の組に、50 行と、rows 行に折り返す最後の行を書き足し、フォーカスを出力へ移す。
func startTailConsole(t *testing.T, margin, rows int) *harness {
	t.Helper()
	h := startWrapConsole(t, 24, 15, margin, "")
	h.appendOutput(numbered(50) + rowsLine(rows))
	h.keys("<Esc><C-w>w")
	if w := h.wrapState(); !w.shown || !w.following() || w.high != 8 || w.rows != rows {
		t.Fatalf("始め: %+v\n%s", w, h.term.screen())
	}
	return h
}

// ノーマルモードの移動としての G が最後の行に着いたら、行の高さと追従の状態によらず、行末へ移して追従する。
//
// req: FR-503
func TestConsoleWrapGoLast(t *testing.T) {
	for _, margin := range []int{0, 3} {
		for _, rows := range []int{1, 4, 8, 30} {
			for _, keys := range []string{"G", "GG", "GGG", "10kG", "10kGG", "gkG", "0G", "<C-u><C-u><C-u>G", "ggG", "100G", "gg51G", "gg52G", "4<C-y>G", "gg0qaGqgg0@a"} {
				t.Run(fmt.Sprintf("margin=%d,rows=%d,%s", margin, rows, keys), func(t *testing.T) {
					h := startTailConsole(t, margin, rows)
					if keys == "gg51G" {
						// 51 行目は、最後の行（52 行目）の手前なので、末尾へは移さない。
						h.keys(keys)
						if w := h.wrapState(); w.cursor != (buffer.Position{Line: 50}) {
							t.Errorf("最後の行に着かない G: %+v", w)
						}
						return
					}
					h.keys(keys)
					if w := h.wrapState(); !w.shown || !w.following() || w.row != w.rows-1 {
						t.Fatalf("G の後: %+v\n%s", w, h.term.screen())
					}
					h.appendOutput(strings.Repeat("z", 90))
					if w := h.wrapState(); !w.shown || !w.following() || w.row != w.rows-1 {
						t.Fatalf("書き足した後: %+v\n%s", w, h.term.screen())
					}
				})
			}
		}
	}
}

// G が引数のキーと、オペレーターの後の G では、末尾へ移さない。読んでいた所はそのままである。
// mG、'G、`G は入れていない。マークが無い（#142）ので、m などは解釈できずに捨てられ、続く G が移動として実行されるためである。
//
// req: FR-503
func TestConsoleWrapGoLastNot(t *testing.T) {
	for _, rows := range []int{6, 30} {
		for _, keys := range []string{"zG", "gG", `"G`, "fG", "tG", "rG"} {
			t.Run(fmt.Sprintf("rows=%d,%s", rows, keys), func(t *testing.T) {
				h := startTailConsole(t, 0, rows)
				h.keys("3gk")
				at := h.wrapState()
				if !at.reading {
					t.Fatalf("読んでいない: %+v", at)
				}
				h.keys(keys)
				if keys == `"G` {
					h.keys("yy") // レジスターの名前の後を終える
				}
				if w := h.wrapState(); w.cursor != at.cursor || w.top != at.top || w.skip != at.skip || !w.reading {
					t.Errorf("%s の後: %+v, 前 %+v", keys, w, at)
				}
			})
		}
	}
	// オペレーターの後とビジュアルモードの G は、ふつうの G と同じ範囲で働く。カーソルを行末へ移さず、選ぶ範囲も行末まで広げない。
	for _, c := range []struct {
		keys string
		line int // 最後の行から数えたカーソルの行
	}{{"3gkyG", 0}, {`3gk"ayG`, 0}, {"10kyG", 10}, {"10kvG", 0}, {"10kvG<Esc>", 0}, {"10kVG", 0}} {
		h := startTailConsole(t, 0, 30)
		h.keys(c.keys)
		if w := h.wrapState(); w.cursor.Line != w.last-c.line || w.row != 0 || w.following() {
			t.Errorf("%s の後: %+v", c.keys, w)
		}
	}
}

// 窓に収まる最後の行へキーで来たら、カーソルの列を変えずに、行の全体が入るまで窓を送る。その後の書き足しに追従する。
//
// req: FR-503
func TestConsoleWrapWholeLine(t *testing.T) {
	for _, margin := range []int{0, 3, 30} {
		for _, rows := range []int{2, 6, 8} {
			for _, keys := range []string{
				"0<C-u><C-u><C-u>20j", "010k10j", "010k/row0<CR>", "0kj", "0k^gj", "010k0vG<Esc>", "0kjzb", "0kjzz", "0kjzt", "0kj:set nolist<CR>",
			} {
				t.Run(fmt.Sprintf("margin=%d,rows=%d,%s", margin, rows, keys), func(t *testing.T) {
					h := startTailConsole(t, margin, rows)
					h.keys(keys)
					w := h.wrapState()
					if !w.shown || !w.following() || w.cursor != (buffer.Position{Line: w.last}) || !w.inside {
						t.Fatalf("来た後: %+v\n%s", w, h.term.screen())
					}
					h.keys("<F1>l")
					if again := h.wrapState(); again.top != w.top || again.skip != w.skip {
						t.Errorf("行の中で動いた後: %+v, 前 %+v", again, w)
					}
					h.appendOutput(strings.Repeat("z", 90))
					if w := h.wrapState(); !w.shown || !w.following() {
						t.Errorf("書き足した後: %+v", w)
					}
				})
			}
		}
	}
}

// ホイール、<C-e>、<C-y>、クリックは、末尾を見せるために窓を送らない。操作の後に最後の見た目の行が見えていなければ、
// カーソルが最後の行にあっても、読んでいるとして追従しない。
//
// req: FR-503
func TestConsoleWrapViewOps(t *testing.T) {
	wheel := func(h *harness, key string) {
		row, col := h.areaCell(ui.HitConsoleOutput, 0, 4)
		h.mouse(key, row, col)
	}
	for _, margin := range []int{0, 2} {
		for _, c := range []struct {
			name string
			keys string
			op   func(h *harness)
			up   int // 窓が上へ動く見た目の行の数
		}{
			{"出力でのホイール", "0kj", func(h *harness) { wheel(h, "<ScrollWheelUp>") }, 3},
			{"入力の行でのホイール", "0kj<C-w>w", func(h *harness) { wheel(h, "<ScrollWheelUp>") }, 3},
			{"C-y", "0kj", func(h *harness) { h.keys("2<C-y>") }, 2},
			{"選択の間の C-y", "0kjv", func(h *harness) { h.keys("2<C-y>") }, 2},
		} {
			t.Run(fmt.Sprintf("margin=%d,%s", margin, c.name), func(t *testing.T) {
				h := startTailConsole(t, margin, 6)
				h.keys(c.keys)
				before := h.wrapState()
				if !before.following() || !before.shown || before.row != 0 {
					t.Fatalf("始め: %+v", before)
				}
				c.op(h)
				at := h.wrapState()
				if before.top-at.top != c.up || at.shown || at.following() {
					t.Fatalf("操作の後: %+v, 前 %+v", at, before)
				}
				h.appendOutput(strings.Repeat("z", 90))
				if w := h.wrapState(); w.top != at.top || w.skip != at.skip || w.cursor != at.cursor {
					t.Errorf("書き足した後: %+v, 前 %+v", w, at)
				}
			})
		}
	}

	// 最後の行の見えている部分を押しても、窓を送らない。
	h := startTailConsole(t, 0, 6)
	h.keys("0k4<C-y>")
	before := h.wrapState()
	if before.shown || before.cursor.Line == before.last {
		t.Fatalf("始め: %+v", before)
	}
	row, col := h.areaCell(ui.HitConsoleOutput, before.high-1, 1+5)
	h.click(row, col)
	at := h.wrapState()
	if at.cursor.Line != at.last || at.top != before.top || at.skip != before.skip || !at.reading {
		t.Errorf("押した後: %+v, 前 %+v", at, before)
	}
	h.appendOutput(strings.Repeat("z", 90))
	if w := h.wrapState(); w.cursor != at.cursor || w.top != at.top {
		t.Errorf("押した後の書き足し: %+v, 前 %+v", w, at)
	}
}

// 最後の行の先頭と末尾のどちらからでも、<C-u> と <C-b>（回数付きを含む）で、出力の先頭まで上へ戻れる。末尾を見せる規則は、
// 上へ送った窓を引き戻さない。カーソルは、余白があっても、打つ前より下へ動かない。末尾が見えなくなったら、書き足しに追従しない。
//
// req: FR-503
func TestConsoleWrapPageBack(t *testing.T) {
	for _, high := range []int{8, 11} {
		for _, margin := range []int{0, 3, 5} {
			for _, rows := range []int{high - 2, high, high + 4} {
				for _, start := range []string{"0kj", "G"} {
					for _, key := range []string{"<C-u>", "2<C-u>", "<C-b>", "2<C-b>"} {
						t.Run(fmt.Sprintf("high=%d,margin=%d,rows=%d,%s%s", high, margin, rows, start, key), func(t *testing.T) {
							h := startWrapConsole(t, 24, high+7, margin, "")
							h.appendOutput(numbered(20) + rowsLine(rows))
							h.keys("<Esc><C-w>w" + start)
							before := h.wrapState()
							if before.high != high || before.rows != rows {
								t.Fatalf("始め: %+v", before)
							}
							h.keys(key)
							first := h.wrapState()
							if first.top == before.top && first.skip == before.skip || !first.shown && first.following() {
								t.Fatalf("1 回目: %+v, 前 %+v", first, before)
							}
							h.appendOutput("more")
							if w := h.wrapState(); !first.shown && (w.top != first.top || w.skip != first.skip || w.cursor != first.cursor) {
								t.Fatalf("書き足した後: %+v, 前 %+v", w, first)
							}
							for i := 0; ; i++ {
								w := h.wrapState()
								if before.cursor.Less(w.cursor) || !w.inside {
									t.Fatalf("%d 回目: カーソルが下へ動いた: %+v, 前 %+v", i+1, w, before)
								}
								if w.top == 0 && w.skip == 0 {
									break
								}
								if i > 60 {
									t.Fatalf("先頭まで進まない: %+v", w)
								}
								before = w
								h.keys(key)
							}
						})
					}
				}
			}
		}
	}
}

// 追従しているときに窓が低くなるか狭くなり、カーソルと末尾が同時に入らなくなったら、カーソルを行末へ移して末尾を見せる。
// 選択の間は、選ぶ範囲を変えないために、カーソルを動かさず、読んでいるとする。
//
// req: FR-503
func TestConsoleWrapShrink(t *testing.T) {
	for _, visual := range []bool{false, true} {
		h := startTailConsole(t, 0, 6)
		h.keys("0kj")
		if visual {
			h.keys("v")
		}
		h.term.in <- TermEvent{Resize: true, Width: 24, Height: 11}
		h.eventually("大きさ", func() bool { return h.e.renderer.Height == 11 })
		w := h.wrapState()
		switch {
		case visual && (w.cursor.Byte != 0 || !w.reading):
			t.Errorf("選択の間: %+v", w)
		case !visual && (!w.shown || w.row != w.rows-1 || !w.following()):
			t.Errorf("低くした後: %+v", w)
		}
	}
}

// 高い行の途中で窓の外へドラッグすると、はみ出した見た目の行だけ窓が送られ、窓の端の見た目の行の、押している列まで選ぶ。
//
// req: FR-503, FR-183
func TestConsoleWrapDragOutside(t *testing.T) {
	h := startTailConsole(t, 0, 30)
	h.keys("0")
	h.keys("12gjzt")
	before := h.wrapState()
	if before.skip == 0 || before.reading == false {
		t.Fatalf("始め: %+v", before)
	}
	row, col := h.areaCell(ui.HitConsoleOutput, 3, 1+4)
	h.mouse("<LeftMouse>", row, col)
	h.mouse("<LeftDrag>", row+4+2, col) // 出力の最後の行の 2 行下
	w := h.wrapState()
	if w.top != before.top || w.skip != before.skip+2 || w.cursor.Byte != (w.skip+w.high-1)*20+4 {
		t.Errorf("下へのドラッグ: %+v, 前 %+v", w, before)
	}
	h.mouse("<LeftDrag>", row-3-1, col) // 出力の最初の行の 1 行上
	if up := h.wrapState(); up.skip != w.skip-1 || up.cursor.Byte != up.skip*20+4 {
		t.Errorf("上へのドラッグ: %+v, 前 %+v", up, w)
	}
	h.mouse("<LeftRelease>", row, col)
}

// 読んでいる間に幅が変わったら、窓の最初の行を、前と同じ文字のあたりから見せる。
//
// req: FR-503
func TestConsoleWrapWidthKeepsPlace(t *testing.T) {
	h := startTailConsole(t, 0, 60)
	h.keys("0")
	h.keys("30gjzt<C-e>")
	before := h.wrapState()
	byteAt := before.skip * 20
	for _, width := range []int{44, 34, 24} { // 本文の幅は 40、30、20
		h.term.in <- TermEvent{Resize: true, Width: width, Height: 15}
		h.eventually("大きさ", func() bool { return h.e.renderer.Width == width })
		w := h.wrapState()
		if got := w.skip * (width - 4); got > byteAt || got <= byteAt-3*(width-4) {
			t.Errorf("幅 %d: 窓の最初の行は %d バイト目から（前は %d）: %+v", width, got, byteAt, w)
		}
	}
}

// 見た目の行の右の端に全角文字が入らない行でも、<C-y> は 1 回に見た目の 1 行だけ送る。窓の一番下の見た目の行へ移したカーソルが、
// 次の見た目の行へ送られた全角文字に載ると、カーソルを入れるために窓が戻る。
//
// req: FR-503
func TestConsoleWrapWideColumn(t *testing.T) {
	h := startWrapConsole(t, 24, 15, 0, "")
	// 1 行は、a と全角 9 文字（19 列。右の端の 1 列が余る）と、全角 5 文字の 2 行に折り返す。
	h.appendOutput(strings.Repeat("a"+strings.Repeat("あ", 14)+"\n", 30))
	h.keys("<Esc><C-w>w$")
	at := func(w wrapState) int { return w.top*2 + w.skip }
	for i := range 6 {
		before := h.wrapState()
		h.keys("<C-y><F1>")
		if w := h.wrapState(); at(w) != at(before)-1 || !w.inside {
			t.Fatalf("%d 回目の <C-y>: %+v, 前 %+v", i, w, before)
		}
	}
}

// 選択の間に最後の行が伸びた後、選択の中で上下に動いて元の位置へ戻ったら、抜けたときに追従へ戻る。
//
// req: FR-503, FR-272
func TestConsoleWrapHeldReturn(t *testing.T) {
	h := startTailConsole(t, 0, 6)
	h.keys("v")
	h.appendOutput(strings.Repeat("z", 60))
	h.keys("gkgj<Esc>")
	if w := h.wrapState(); !w.shown || !w.following() || w.row != w.rows-1 {
		t.Errorf("元の位置へ戻って抜けた後: %+v", w)
	}
	h.e.do(func() {
		if m := h.floatInLoop().con.out.state.Mode(); m != command.ModeNormal {
			t.Errorf("モード = %v", m)
		}
	})
}
