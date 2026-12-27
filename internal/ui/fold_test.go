package ui

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/fold"
)

// closedFolds は、lines 行のバッファの範囲 spans を、すべて閉じた表を返す。
func closedFolds(lines int, spans ...fold.Span) *fold.Table {
	t := &fold.Table{}
	t.Set("x", spans, lines)
	t.CloseAll()
	return t
}

// 閉じた行には、最後の行が閉じの記号か予約語で始まり、字下げが最初の行より深くないときだけ、行頭の空白を除いた残りをつなぐ。
//
// req: FR-465
func TestFoldTail(t *testing.T) {
	for _, tc := range []struct{ first, last, want string }{
		{"func a() {", "}", "}"},
		{"\tif x {", "\t}", "}"},
		{"foo(a, func() {", "})", "})"},
		{"x := []int{", "}, 3)", "}, 3)"},
		{"  <div>", "  </div>", "</div>"},
		{"if true; then", "fi", "fi"},
		{"function f()", "end", "end"},
		{"  while x do", "  end)", "end)"},
		{"IF x", "ENDIF;", "ENDIF;"},
		{"\tif x {", "        }", "}"}, // タブと空白の字下げは幅で比べる
		{"def f():", "    return 1", ""},
		{"def f():", "    )", ""}, // 本文の中の複数行の呼び出しの終わり
		{"def f(", "ending = 1", ""},
		{"- a", "end_of_list", ""},
		{"func a() {", "", ""},
		{"func a() {", "  ", ""},
	} {
		from, ok := foldTail(tc.first, tc.last)
		got := ""
		if ok {
			got = tc.last[from:]
		}
		if got != tc.want {
			t.Errorf("foldTail(%q, %q) = %q, want %q", tc.first, tc.last, got, tc.want)
		}
	}
}

// sameRows は、違う行 [from, to) のほかは両側で同じ行の、詰め物の無い見比べの、行と画面の行の対応である（fold.RowMap）。
type sameRows struct{ from, to int }

func (sameRows) Row(line int) int                  { return line }
func (sameRows) LinesIn(first, end int) (_, _ int) { return first, end }
func (r sameRows) Changed(first, end int) int      { return max(min(end, r.to)-max(first, r.from), 0) }

// 見比べの間の閉じた行には、隠した変更の行の数を出す。残る行の差分の色は、その行の文字にだけ付け、右の端までは埋めない。
// 詰め物の数は、閉じた範囲を 1 行として数えた所に描き、詰め物のためにカーソルの行が下へ出たら、範囲ごと送る。
//
// req: FR-507, FR-508
func TestFoldRenderInDiff(t *testing.T) {
	b := buffer.New("a\nfn {\n  1\n  2\n}\nb\nc\nd\n")
	tb := &fold.Table{}
	tb.Set("x", []fold.Span{{Start: 1, End: 5}}, 8)
	p := fold.NewPair(tb, nil, nil)
	p.SetRows(sameRows{1, 3}, sameRows{1, 3})
	p.Table(0).CloseAll()
	f := &Frame{Text: b, Folds: p.Table(0), Diff: &Diff{
		Lines: map[int]DiffLine{1: {Style: StyleDiffChange}, 2: {Style: StyleDiffChange}},
		Fill:  map[int]int{5: 2, 7: 1},
	}}
	r := &Renderer{Width: 30, Height: 12, Theme: diffTheme()}
	s := r.Render(f)
	fill := strings.Repeat("-", 30)
	want := []string{"a", "fn { ⋯ 3 行（変更 1 行） }", fill, fill, "b", "c", fill, "d", "~"}
	if got := rowTexts(s, len(want)); !slices.Equal(got, want) {
		t.Fatalf("rows = %q, want %q", got, want)
	}
	if head, rest := s.Grid.At(1, 0).Attr, s.Grid.At(1, 29).Attr; head.Bg != Indexed(5) || rest.Bg == Indexed(5) {
		t.Errorf("閉じた行の色 = %+v、右の端 = %+v, want 背景 5 と、背景なし", head, rest)
	}
	// 本文が 5 行の画面で、最後の行へ移る。a と閉じた行を送り、詰め物から見せる。
	r = &Renderer{Width: 30, Height: 7, Theme: diffTheme()}
	r.Render(f)
	f.Cursor = pos(7, 0)
	if got, want := rowTexts(r.Render(f), 5), []string{fill, "b", "c", fill, "d"}; !slices.Equal(got, want) {
		t.Errorf("送った後 = %q, want %q", got, want)
	}
	if line, _ := r.DiffTop(); line != 5 {
		t.Errorf("最初の行 = %d, want 5", line)
	}
}

// 閉じた行の最初の行と閉じの部分は、それぞれの行の色のまま描き、隠した行の数だけに fold の色を付ける。
// 閉じた行より下の行の診断、範囲の色、印、行番号の列の色、選択は、隠した行の分ずれずに付く。隠した行の印は出さない。
//
// req: FR-465
func TestFoldRenderColors(t *testing.T) {
	b := buffer.New("a\nfn {\n  1\n  2\n}\nbcd\nefg\n")
	keyword, comment, visual := Attr{Fg: Indexed(1)}, Attr{Fg: Indexed(2)}, Attr{Bg: Indexed(3)}
	yank, chunk := Attr{Bg: Indexed(4)}, Attr{Fg: Indexed(5)}
	theme := Theme{StyleKeyword: keyword, StyleComment: comment, StyleVisual: visual, StyleYank: yank, StyleChunkLineNr: chunk}
	at := func(l1, b1, l2, b2 int) buffer.Range { return buffer.Range{Start: pos(l1, b1), End: pos(l2, b2)} }
	f := &Frame{
		Text: b, Folds: closedFolds(7, fold.Span{Start: 1, End: 5}), LineNumbers: LineNumbers{Show: true, MinWidth: 2},
		Decorations: NewDecorations([]Highlight{{Range: at(1, 0, 1, 2), Style: StyleKeyword}, {Range: at(4, 0, 4, 1), Style: StyleKeyword}}, 7),
		Highlights:  []Highlight{{Range: at(5, 1, 5, 2), Style: StyleYank}, {Range: at(2, 0, 3, 3), Style: StyleYank}},
		Signs:       []Sign{{Line: 5, Kind: "breakpoint"}, {Line: 3, Kind: "breakpoint"}},
		Gutter:      []GutterHighlight{{StartLine: 3, EndLine: 6, Number: &GutterStyle{Style: StyleChunkLineNr}}},
	}
	r := &Renderer{Width: 30, Height: 8, Theme: theme}
	s := r.Render(f)
	x := r.textLeft()
	rows := rowTexts(s, 5)
	want := []string{"  1 a", "  2▸fn { ⋯ 3 行 }", rows[2], "  7 efg", "~"}
	for i := range want {
		if rows[i] != want[i] {
			t.Errorf("%d 行目 = %q, want %q", i, rows[i], want[i])
		}
	}
	for _, c := range []struct {
		what     string
		row, col int
		want     Attr
	}{
		{"最初の行の構文の色", 1, x, keyword},
		{"最初の行の色の無い所", 1, x + 3, Attr{}},
		{"⋯", 1, x + 5, comment},
		{"行", 1, x + 9, comment},
		{"閉じの部分の構文の色", 1, x + 12, keyword},
		{"閉じた行の下の行の範囲の色", 2, x + 1, yank},
		{"閉じた行の下の行の番号の色", 2, 3, chunk},
		{"範囲の外の行の番号", 3, 3, Attr{}},
	} {
		if got := s.Grid.At(c.row, c.col).Attr; got != c.want {
			t.Errorf("%s = %+v, want %+v（%q）", c.what, got, c.want, s.Grid.At(c.row, c.col).Text)
		}
	}
	if s.Grid.At(2, 0).Text == " " || s.Grid.At(1, 0).Text != " " {
		t.Errorf("印の列 = %q %q, want 閉じた行の下の行だけに印", s.Grid.At(1, 0).Text, s.Grid.At(2, 0).Text)
	}

	// 閉じた範囲をまたぐ文字単位の選択は、最初の行、隠した行の数、閉じの部分のすべてに掛かる。範囲の後の行は、その行の選択だけに掛かる。
	f.Mode, f.Cursor = ModeVisual, pos(5, 1)
	f.Selection = Selection{Active: true, Start: pos(1, 1), End: pos(5, 1)}
	s = r.Render(f)
	for col, want := range map[int]bool{0: false, 1: true, 3: true, 5: true, 9: true, 12: true} {
		if got := s.Grid.At(1, x+col).Attr.Bg == visual.Bg; got != want {
			t.Errorf("閉じた行の %d 列目の選択 = %v, want %v", col, got, want)
		}
	}
	if s.Grid.At(2, x).Attr.Bg != visual.Bg || s.Grid.At(3, x).Attr.Bg == visual.Bg {
		t.Error("閉じた行の下の行の選択がずれている")
	}
}

// 右の端に収まらない閉じた行は、文字の途中で分けずに切る。字下げのある最後の行と、タブのある行もつなぐ。
//
// req: FR-465
func TestFoldRenderClip(t *testing.T) {
	b := buffer.New("\tif x {\n\t\t1\n\t}; y\n")
	want := map[int]string{30: "        if x { ⋯ 2 行 }; y", 23: "        if x { ⋯ 2 行 }", 21: "        if x { ⋯ 2 行", 20: "        if x { ⋯ 2", 12: "        if x"}
	for w, text := range want {
		for _, wrap := range []bool{false, true} {
			r := newRenderer(w, 5)
			s := r.Render(&Frame{Text: b, Folds: closedFolds(3, fold.Span{Start: 0, End: 3}), Wrap: wrap})
			if got := rowTexts(s, 2); got[0] != text || got[1] != "~" {
				t.Errorf("幅 %d wrap=%v: %q, want %q", w, wrap, got, text)
			}
		}
	}
}

// 最後の行を隠した閉じた行の下の "~" の行を押すと、残る行の位置として解く。閉じた行の「⋯」の上も残る行の列で、ルーラーの範囲の位置は、
// 最後の行まで見えていれば All になる。
//
// req: FR-465
func TestFoldHitAndPosition(t *testing.T) {
	b := buffer.New("a\nb {\n1\n2\n3\n4\n5\n6\n}\n")
	r := newRenderer(30, 7)
	r.Render(&Frame{Text: b, Folds: closedFolds(9, fold.Span{Start: 1, End: 9})})
	for row, want := range map[int]Hit{
		0: {Area: HitText, Line: 0, Col: 7, Tab: -1},
		1: {Area: HitText, Line: 1, Col: 7, Tab: -1},
		3: {Area: HitText, Line: 1, Col: 7, Below: true, Tab: -1},
	} {
		if got := r.HitTest(row, 7, HitNone); got != want {
			t.Errorf("%d 行目 = %+v, want %+v", row, got, want)
		}
	}
	if got := r.position(9); got != "All" {
		t.Errorf("position = %q, want All", got)
	}
	if r.Botline() != 9 {
		t.Errorf("Botline = %d, want 9", r.Botline())
	}
}

// 閉じた範囲の残る行だけに、行番号の列の右の端の 1 列に印を描く。開いている範囲の行、行番号の列を出していないとき、記号が空のときは描かない。
// 本文の幅は変わらない。本文が長くて「⋯ N 行」が切れても、印は出る。
//
// req: FR-466
func TestFoldMark(t *testing.T) {
	b := buffer.New("a {\n1\n}\nあいうえおかきくけこ {\n1\n}\nb {\n1\n}\n")
	folds := &fold.Table{}
	folds.Set("x", []fold.Span{{Start: 0, End: 3}, {Start: 3, End: 6}, {Start: 6, End: 9}}, 9)
	folds.CloseAll()
	folds.Open(6, 1)
	show := LineNumbers{Show: true, MinWidth: 4}
	for _, tc := range []struct {
		what    string
		numbers LineNumbers
		symbols Symbols
		want    []string
	}{
		{"既定", show, nil, []string{"  1▸a { ⋯ 2 行 }", "  4▸あいうえおかきく", "  7 b {", "  8 1"}},
		{"行番号の列を出さない", LineNumbers{}, nil, []string{"a { ⋯ 2 行 }", "あいうえおかきくけこ", "b {", "1"}},
		{"別の記号", show, Symbols{SymbolFoldMark: "+"}, []string{"  1+a { ⋯ 2 行 }", "  4+あいうえおかきく", "  7 b {", "  8 1"}},
		{"空の記号", show, Symbols{SymbolFoldMark: ""}, []string{"  1 a { ⋯ 2 行 }", "  4 あいうえおかきく", "  7 b {", "  8 1"}},
		{"検査を通らない 2 列の記号", show, Symbols{SymbolFoldMark: "全"}, []string{"  1 a { ⋯ 2 行 }", "  4 あいうえおかきく", "  7 b {", "  8 1"}},
	} {
		for _, wrap := range []bool{false, true} {
			r := &Renderer{Width: 20, Height: 8, Symbols: tc.symbols}
			s := r.Render(&Frame{Text: b, Folds: folds, LineNumbers: tc.numbers, Wrap: wrap})
			for i, want := range tc.want {
				if got := rowTexts(s, 4)[i]; got != want {
					t.Errorf("%s wrap=%v: %d 行目 = %q, want %q", tc.what, wrap, i, got, want)
				}
			}
			mark := tc.numbers.Show && (tc.symbols == nil || tc.symbols[SymbolFoldMark] == "+")
			for row := range 4 {
				for col := range 20 {
					want := HitText
					if mark && row < 2 && col == 3 {
						want = HitFoldMark
					}
					if h := r.HitTest(row, col, HitNone); h.Area != want {
						t.Errorf("%s wrap=%v: (%d,%d) = %+v, want 種類 %d", tc.what, wrap, row, col, h, want)
					}
				}
			}
		}
	}

	r := &Renderer{Width: 20, Height: 8}
	r.Render(&Frame{Text: b, Folds: folds, LineNumbers: show})
	if h := r.HitTest(1, 3, HitNone); h != (Hit{Area: HitFoldMark, Line: 3, Tab: -1}) {
		t.Errorf("印の位置 = %+v, want 3 行目の印", h)
	}
	if h := r.HitTest(1, 3, HitText); h != (Hit{Area: HitText, Line: 3, Tab: -1}) {
		t.Errorf("ドラッグの間の印の位置 = %+v, want 3 行目の本文", h)
	}
	// 上の端の帯に隠れた印は、帯の行に当たる行が無くても押せない。
	r.Render(&Frame{Text: b, Folds: folds, LineNumbers: show, Cursor: pos(6, 0), Band: &Band{Lines: []BandLine{{Text: "band", Line: -1}}}})
	if h := r.HitTest(0, 3, HitNone); h.Area != HitText {
		t.Errorf("帯の下の印 = %+v, want 本文", h)
	}
}

// 印の色は fold.mark で、書いていなければ fold、comment の順に引き継ぐ。行番号の列の色と、拡張機能の色（gutter/set）の上に重ね、背景は残す。
// 印を描いても、ほかのセルの文字と色（番号、拡張機能の色、診断とブレークポイントの印、本文）は変わらない。
//
// req: FR-466
func TestFoldMarkColors(t *testing.T) {
	b := buffer.New("a {\n1\n}\nb {\n1\n}\nc\n")
	f := &Frame{
		Text: b, Folds: closedFolds(7, fold.Span{Start: 0, End: 3}, fold.Span{Start: 3, End: 6}), LineNumbers: LineNumbers{Show: true, MinWidth: 4},
		Signs:       []Sign{{Line: 0, Kind: SignBreakpoint}},
		Diagnostics: []Diagnostic{{Range: buffer.Range{Start: pos(3, 0), End: pos(3, 1)}, Severity: SeverityError}},
		Gutter:      []GutterHighlight{{StartLine: 3, EndLine: 7, Number: &GutterStyle{Style: StyleChunkLineNr}}},
	}
	base := Theme{
		StyleLineNr: {Fg: Indexed(1), Bg: Indexed(2)}, StyleChunkLineNr: {Fg: Indexed(3), Bg: Indexed(4)}, StyleComment: {Fg: Indexed(5)},
		StyleSignBreakpoint: {Fg: Indexed(6)}, StyleSignDiagnosticError: {Fg: Indexed(7)},
	}
	for _, tc := range []struct {
		what string
		add  map[string]Attr
		fg   Color
	}{
		{"comment を引き継ぐ", nil, Indexed(5)},
		{"fold を引き継ぐ", map[string]Attr{StyleFold: {Fg: Indexed(8)}}, Indexed(8)},
		{"fold.mark を書く", map[string]Attr{StyleFold: {Fg: Indexed(8)}, StyleFoldMark: {Fg: Indexed(9)}}, Indexed(9)},
	} {
		theme := base.WithColors(tc.add)
		s := (&Renderer{Width: 30, Height: 6, Theme: theme}).Render(f)
		plain := (&Renderer{Width: 30, Height: 6, Theme: theme, Symbols: Symbols{SymbolFoldMark: ""}}).Render(f)
		for row := range 6 {
			for col := range 30 {
				got, want := s.Grid.At(row, col), plain.Grid.At(row, col)
				if row < 2 && col == 5 {
					want.Text, want.Attr.Fg = "▸", tc.fg
				}
				if got != want {
					t.Errorf("%s: (%d,%d) = %+v, want %+v", tc.what, row, col, got, want)
				}
			}
		}
		if a, c := plain.Grid.At(0, 5).Attr.Bg, plain.Grid.At(1, 5).Attr.Bg; a != Indexed(2) || c != Indexed(4) {
			t.Errorf("%s: 印の無いときの背景 = %+v %+v", tc.what, a, c)
		}
		if a, c := plain.Grid.At(0, 0).Text, plain.Grid.At(1, 0).Text; a != "B" || c != "E" {
			t.Errorf("%s: 印の列 = %q %q, want B E", tc.what, a, c)
		}
	}
}

// 替えた先のバッファに閉じた範囲があれば、カーソルの行を、見えている行で数えて表示領域の中ほどに置く。
//
// req: FR-465
func TestFoldEnterBuffer(t *testing.T) {
	text := ""
	for i := range 100 {
		text += fmt.Sprintf("%d\n", i)
	}
	b := buffer.New(text)
	folds := closedFolds(100, fold.Span{Start: 10, End: 40}, fold.Span{Start: 45, End: 60})
	r := newRenderer(20, 13) // 表示領域は 11 行
	r.Render(&Frame{Text: b})
	r.EnterBuffer(100, 62)
	r.Render(&Frame{Text: b, Folds: folds, Cursor: pos(62, 0)})
	// 62 行目の上に見える 5 行は、61、60、45、44、43 行目である。
	if r.Top() != 43 {
		t.Errorf("最初の行 = %d, want 43", r.Top())
	}
	// 行を折り返すときも同じである。隠した行が 2 行だけの範囲で、数え方の違いが、続く余白の決め直しで消えないようにする。
	r = newRenderer(20, 13)
	r.Render(&Frame{Text: b, Wrap: true})
	r.EnterBuffer(100, 62)
	r.Render(&Frame{Text: b, Wrap: true, Folds: closedFolds(100, fold.Span{Start: 10, End: 13}), Cursor: pos(62, 0)})
	if r.Top() != 57 {
		t.Errorf("折り返すときの最初の行 = %d, want 57", r.Top())
	}
}

// 折り返さない塊の行が閉じた範囲の残る行なら、カーソルが残る行の右の端より先にあっても、塊の横の位置を動かさない。
//
// req: FR-465, FR-389
func TestFoldInNoWrapBlock(t *testing.T) {
	r := newRenderer(20, 10)
	f := &Frame{Text: nowrapText(), Cursor: pos(1, 25), Wrap: true, LineLayout: LineLayout{NoWrap: nowraps([2]int{1, 4})}}
	f.Folds = closedFolds(5, fold.Span{Start: 1, End: 3})
	s := r.Render(f)
	if got := rowTexts(s, 4); got[2] != "| aaaa | bbbb | cccc" || got[3] != "+------+------+-----" {
		t.Errorf("画面 = %q", got)
	}
	if _, _, left, _ := r.NoWrapBlock(3); left != 0 || s.Cursor.Col != 0 {
		t.Errorf("塊の横の位置 = %d、カーソルの列 = %d, want 0 と 0", left, s.Cursor.Col)
	}
}

// 1 万行に 1,000 個の範囲がある大きいファイルの描画を、範囲が無いとき、すべて開いているとき、すべて閉じているときで測る。
func BenchmarkRenderFolds(b *testing.B) {
	line := "\tfunc example(あいう int) string { return \"日本語\" } // comment"
	var spans []fold.Span
	for i := range 1000 {
		spans = append(spans, fold.Span{Start: i * 10, End: i*10 + 9})
	}
	open := &fold.Table{}
	open.Set("x", spans, 10000)
	for _, bc := range []struct {
		name  string
		folds *fold.Table
	}{{"none", nil}, {"open", open}, {"closed", closedFolds(10000, spans...)}} {
		for _, wrap := range []bool{false, true} {
			b.Run(fmt.Sprintf("%s/wrap=%v", bc.name, wrap), func(b *testing.B) {
				r := &Renderer{Width: 200, Height: 60}
				f := Frame{Text: sameLines{line, 10000}, Folds: bc.folds, Wrap: wrap}
				b.ReportAllocs()
				b.ResetTimer()
				for i := range b.N {
					f.Cursor.Line = bc.folds.Line(1000 + i%50)
					r.Render(&f)
				}
			})
		}
	}
}
