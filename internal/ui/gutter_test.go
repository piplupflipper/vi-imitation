package ui

import (
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
)

// TestRenderGutterNumber は、拡張機能が行の範囲に付けた行番号の列の色（Frame.Gutter の Number）を、
// Neovim 0.12.5 の number_hl_group と同じく描くことを確かめる（期待値は gutter.go の doc の、2026-12-02 に nvim --clean で確かめた振る舞い）。
//
//   - 色は linenr の上に重ね、色に背景が無ければ linenr の背景が残る。列の全体（右寄せの前の空白と右の空けた 1 列）に付ける
//   - 行を折り返した続きの見た目の行の行番号の列にも付ける
//   - 範囲の外の行と "~" の行には付けない
//   - 後の範囲ほど上に重ね、直の色は名前の色の上に重ねる
//   - 行番号の列を出していなければ描かず、本文の左の端も動かない
//
// req: FR-347
func TestRenderGutterNumber(t *testing.T) {
	theme := testTheme()
	theme[StyleLineNr] = Attr{Fg: Indexed(11), Bg: Indexed(12)}
	theme[StyleChunkLineNr] = Attr{Fg: RGB(0x80, 0x6d, 0x9c)}
	b := buffer.New("a\nb\n" + strings.Repeat("x", 14) + "\nd\n")
	gutter := []GutterHighlight{
		{StartLine: 1, EndLine: 2, Number: &GutterStyle{Style: StyleChunkLineNr}},
		{StartLine: 3, EndLine: 3, Number: &GutterStyle{Style: StyleChunkLineNr, Attr: Attr{Bold: true}}},
		{StartLine: 3, EndLine: 9, Number: &GutterStyle{Attr: Attr{Fg: RGB(1, 2, 3)}}},
	}
	r := &Renderer{Width: 12, Height: 9, Theme: theme}
	s := r.Render(&Frame{Text: b, LineNumbers: LineNumbers{Show: true, MinWidth: 4}, Wrap: true, Gutter: gutter})
	checkRows(t, "折り返す", s, []string{"  1 a", "  2 b", "  3 xxxxxxxx", "    xxxxxx", "  4 d", "~"})
	lineNr := theme[StyleLineNr]
	chunk := Attr{Fg: RGB(0x80, 0x6d, 0x9c), Bg: Indexed(12)}
	want := []Attr{
		lineNr, chunk, chunk, chunk, // 0 行目は範囲の外。続きの見た目の行（3 行目）にも付く
		{Fg: RGB(1, 2, 3), Bg: Indexed(12), Bold: true}, // 後の範囲を上に重ねる
	}
	for row, a := range want {
		for c := range 4 {
			if got := s.Grid.At(row, c).Attr; got != a {
				t.Errorf("%d 行目 %d 列目の色 = %+v, want %+v", row, c, got, a)
			}
		}
	}
	if got := s.Grid.At(5, 0).Attr; got != theme[StyleNonText] {
		t.Errorf("~ の行の色 = %+v", got)
	}

	s = r.Render(&Frame{Text: b, Gutter: gutter})
	if got := rowTexts(s, 1)[0]; got != "a" || s.Grid.At(1, 0).Attr != (Attr{}) {
		t.Errorf("行番号の列を出さないとき = %q %+v, want the text at the left edge without colors", got, s.Grid.At(1, 0).Attr)
	}
}

// TestRenderGutterFiller は、見比べの詰め物の行の行番号の列に、詰め物の下の行の行番号の列の色を付けることを確かめる
// （Neovim 0.12.5 と同じ。表示の最初の行の上の詰め物と、表示領域の最後の行の詰め物を含む）。
//
// req: FR-347
func TestRenderGutterFiller(t *testing.T) {
	theme := testTheme()
	theme[StyleLineNr] = Attr{Fg: Indexed(11)}
	mark := Attr{Fg: Indexed(13)}
	b := buffer.New("a\nb\nc\nd\n")
	f := &Frame{
		Text: b, LineNumbers: LineNumbers{Show: true, MinWidth: 4},
		Diff:   &Diff{Fill: map[int]int{1: 2, 3: 1}},
		Gutter: []GutterHighlight{{StartLine: 1, EndLine: 1, Number: &GutterStyle{Attr: mark}}, {StartLine: 3, EndLine: 3, Number: &GutterStyle{Attr: mark}}},
	}
	r := &Renderer{Width: 12, Height: 8, Theme: theme}
	s := r.Render(f)
	// 0: a、1〜2: b の上の詰め物、3: b、4: c、5: d の上の詰め物（d は表示領域の外）
	colored := []bool{false, true, true, true, false, true}
	for row, on := range colored {
		want := theme[StyleLineNr]
		if on {
			want = mark
		}
		if got := s.Grid.At(row, 0).Attr; got != want {
			t.Errorf("%d 行目（%q）の行番号の列の色 = %+v, want %+v", row, rowTexts(s, 6)[row], got, want)
		}
	}
}

// TestRenderGutterSign は、拡張機能が行の範囲に付けた印の列の色（Frame.Gutter の Sign）を、印の列を出しているときだけ、
// 列の全体に付け、印の記号の色はその上に重ねることと、色のためだけには印の列を出さないことを確かめる。
//
// req: FR-347
func TestRenderGutterSign(t *testing.T) {
	theme := testTheme()
	theme[StyleSignBreakpoint] = Attr{Fg: Indexed(1)}
	bg := Attr{Bg: Indexed(14)}
	b := buffer.New("a\nb\nc\n")
	gutter := []GutterHighlight{{StartLine: 0, EndLine: 1, Sign: &GutterStyle{Attr: bg}}}
	r := &Renderer{Width: 12, Height: 6, Theme: theme}
	s := r.Render(&Frame{Text: b, Gutter: gutter})
	if got := rowTexts(s, 1)[0]; got != "a" {
		t.Errorf("印が無いとき = %q, want no sign column", got)
	}
	s = r.Render(&Frame{Text: b, Gutter: gutter, Signs: []Sign{{Line: 1, Kind: SignBreakpoint}}})
	checkRows(t, "印", s, []string{"  a", "B b", "  c"})
	for _, c := range []struct {
		row, col int
		want     Attr
	}{
		{0, 0, bg}, {0, 1, bg}, {1, 0, Attr{Fg: Indexed(1), Bg: Indexed(14)}}, {1, 1, Attr{Fg: Indexed(1), Bg: Indexed(14)}}, {2, 0, Attr{}},
	} {
		if got := s.Grid.At(c.row, c.col).Attr; got != c.want {
			t.Errorf("%d 行目 %d 列目の色 = %+v, want %+v", c.row, c.col, got, c.want)
		}
	}
}

// TestVirtualTextOffsetCombine は、overlay の Offset と Combine（#397）を確かめる。
// ブロックの範囲の罫線（FR-265）の空の行の縦線を、行末から右へずらして描くと、行末の記号と選択の色が残り（PR #396 のレビューの推奨 1）、
// Combine の縦線のセルには選択の色が重なる。タブ文字の途中の列にずらすと、タブ文字の記号の前の部分が残る。
// 行を折り返すときも同じ列に描き、横にスクロールしたときは本文と一緒に動く。
//
// req: FR-348
func TestVirtualTextOffsetCombine(t *testing.T) {
	theme := testTheme()
	theme[StyleChunk] = Attr{Fg: Indexed(13)}
	theme[StyleVisual] = Attr{Bg: Indexed(8)}
	theme[StyleWhitespace] = Attr{Fg: Indexed(9)}
	b := buffer.New("\t\tx\n\n\t\ty\n")
	over := func(line, b, off int, text string) VirtualText {
		return VirtualText{Position: pos(line, b), Placement: VirtualOverlay, Offset: off, Combine: true, Chunks: []VirtualChunk{{Text: text, Style: StyleChunk}}}
	}
	v := NewVirtualTexts([]VirtualText{over(0, 1, 0, "|"), over(1, 0, 4, "|"), over(2, 0, 6, "|")}, b.LineCount())
	r := &Renderer{Width: 20, Height: 6, Theme: theme, Symbols: lcs(map[string]string{"eol": "$", "tab": ">-"})}
	f := &Frame{
		Text: b, LineLayout: LineLayout{TabStop: 4, Whitespace: true, Virtual: v}, Cursor: pos(2, 2), Mode: ModeVisualLine,
		Selection: Selection{Active: true, Linewise: true, Start: pos(0, 0), End: pos(2, 0)},
	}
	for _, wrap := range []bool{false, true} {
		f.Wrap = wrap
		s := r.Render(f)
		checkRows(t, "罫線", s, []string{">---|---x$", "$   |", ">--->-|-y$"})
		sel := theme[StyleVisual]
		for _, c := range []struct {
			row, col int
			want     Attr
		}{
			{1, 0, theme[StyleNonText].Over(sel)},                            // 空の行の行末の記号と選択の色が残る
			{0, 4, theme[StyleWhitespace].Over(sel).Over(theme[StyleChunk])}, // 縦線のセルに選択の色が重なる
			{1, 4, theme[StyleChunk]},                                        // 行末より右のセルの下には色が無い
			{2, 6, theme[StyleWhitespace].Over(sel).Over(theme[StyleChunk])}, // 2 つ目のタブ文字の途中の列
			{2, 4, theme[StyleWhitespace].Over(sel)},                         // ずらした列より前のタブ文字の記号は残る
		} {
			if got := s.Grid.At(c.row, c.col).Attr; got != c.want {
				t.Errorf("wrap %v: %d 行目 %d 列目の色 = %+v, want %+v", wrap, c.row, c.col, got, c.want)
			}
		}
	}
	// 横にスクロールすると（左の端が 6 列目）、本文と一緒に左へ動き、左の端より左に出た縦線（0 行目と 1 行目）は描かない。
	// 空の行の行末の記号は、Vim と同じく画面の 0 列目に描く。
	r.Width = 5
	f.Wrap = false
	checkRows(t, "横のスクロール", r.Render(f), []string{"--x$", "$", "|-y$"})
}
