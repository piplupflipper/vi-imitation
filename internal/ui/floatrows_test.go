package ui

import (
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
)

// カーソルの近くのポップアップの行数の上限は、画面の高さの 40%（端数は切り捨て）と 12 行の大きい方である。
//
// req: FR-514
func TestPopupMaxRows(t *testing.T) {
	for height, want := range map[int]int{0: 12, 20: 12, 30: 12, 32: 12, 33: 13, 50: 20, 51: 20, 80: 32} {
		if got := popupMaxRows(height); got != want {
			t.Errorf("popupMaxRows(%d) = %d, want %d", height, got, want)
		}
	}
}

// 中身の長いポップアップは、上限の行数（FR-514）の窓が収まるならカーソルの下に、収まらなければ下と上の広い方に置く。
// 置く側にも収まらなければ、置ける行数の高さにする。高さは、枠線と見出しを含めて数えるので、枠線の有無で変わらない。上限は、タブの行を含む端末の行数から決める。
// 中央のポップアップは、上限に依らず表示領域に収まるまで使う。
//
// req: FR-514
func TestPopupRowsByHeight(t *testing.T) {
	long := strings.Repeat("popup\n", 200)
	text := buffer.New(strings.Repeat("text\n", 100))
	var tabs []Tab
	// window は、カーソルを表示領域の cursor 行目に置いて描き、窓の最初の画面の行と行数を返す。窓の色（反転）の行を数える。
	window := func(height, cursor int, bordered, center bool) (top, rows int) {
		theme := testTheme()
		theme[StylePopup] = Attr{Reverse: true}
		theme[StyleTabLineSelected], theme[StyleTabLineFill] = Attr{}, Attr{}
		r := &Renderer{Width: 40, Height: height, Theme: theme}
		if bordered {
			r.Symbols = Symbols{SymbolPopupBorder: "┌─┐│┘─└│"}
		}
		fl := textFloat(long)
		fl.Title, fl.Center = "title", center
		s := r.Render(&Frame{Text: text, Cursor: pos(cursor, 0), Float: fl, Tabs: tabs})
		top = -1
		// 最後の 2 行は、ステータス行とコマンドラインである。
		for row := range height - 2 {
			reversed := false
			for col := range s.Grid.Width() {
				reversed = reversed || s.Grid.At(row, col).Attr.Reverse
			}
			if !reversed {
				continue
			}
			if top < 0 {
				top = row
			}
			rows++
		}
		return top, rows
	}
	type place struct {
		height, cursor, top, rows int
	}
	check := func(tt place) {
		t.Helper()
		for _, bordered := range []bool{false, true} {
			if top, rows := window(tt.height, tt.cursor, bordered, false); top != tt.top || rows != tt.rows {
				t.Errorf("画面 %d 行、カーソル %d 行目、タブの行 %d、枠線 %v: 窓は %d 行目から %d 行, want %d 行目から %d 行",
					tt.height, tt.cursor, len(tabs), bordered, top, rows, tt.top, tt.rows)
			}
		}
	}
	for _, tt := range []place{
		// 20 行の画面（表示領域は 18 行）。中央では、上限の 12 行を置けない。
		{20, 0, 1, 12},
		{20, 8, 9, 9},
		{20, 9, 0, 9},
		{20, 17, 5, 12},
		{30, 0, 1, 12},
		{30, 14, 15, 12},
		// 上限の行数の窓が下にちょうど収まる行と、1 行足りない行。50 行と 80 行の画面でも同じ境目を置く。
		{30, 15, 16, 12},
		{30, 16, 4, 12},
		{30, 27, 15, 12},
		{50, 0, 1, 20},
		{50, 24, 25, 20},
		{50, 27, 28, 20},
		{50, 28, 8, 20},
		{50, 47, 27, 20},
		{80, 0, 1, 32},
		{80, 39, 40, 32},
		{80, 45, 46, 32},
		{80, 46, 14, 32},
		{80, 77, 45, 32},
	} {
		check(tt)
	}
	for _, bordered := range []bool{false, true} {
		if top, rows := window(50, 0, bordered, true); top != 0 || rows != 48 {
			t.Errorf("中央、枠線 %v: 窓は %d 行目から %d 行, want 0 行目から 48 行", bordered, top, rows)
		}
	}
	// タブの行を出すと、表示領域は 1 行減って 1 行下がるが、上限は変わらない。
	tabs = []Tab{{Name: "a", Current: true}}
	for _, tt := range []place{
		{20, 0, 2, 12},
		// カーソルの上と下の行数が同じなので、下に置く。
		{20, 8, 10, 8},
		{20, 16, 5, 12},
		{30, 0, 2, 12},
		{30, 13, 15, 12},
		{30, 26, 15, 12},
		{50, 0, 2, 20},
		{50, 24, 26, 20},
		{50, 26, 28, 20},
		{50, 27, 8, 20},
		{50, 46, 27, 20},
		{80, 0, 2, 32},
		{80, 38, 40, 32},
		{80, 76, 45, 32},
	} {
		check(tt)
	}
}
