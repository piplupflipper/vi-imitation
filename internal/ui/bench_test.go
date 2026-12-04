package ui

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
)

// sameLines は、同じ行を n 行並べたテキストである。大きなバッファの描画を、メモリを使わずに測るために使う。
type sameLines struct {
	line string
	n    int
}

func (s sameLines) LineCount() int  { return s.n }
func (s sameLines) Line(int) string { return s.line }

// perLine は、各行に、幅 step バイトごとに 1 つずつ、count 個の色の範囲を付けた一覧を作る。
func perLine(lines, count, step int) *Decorations {
	styles := []string{StyleKeyword, StyleString, StyleComment, StyleType}
	hs := make([]Highlight, 0, lines*count)
	for n := range lines {
		for i := range count {
			hs = append(hs, Highlight{
				Range: buffer.Range{Start: pos(n, i*step), End: pos(n, i*step+step/2)},
				Style: styles[i%len(styles)],
			})
		}
	}
	return NewDecorations(hs, lines)
}

// benchRender は、200 × 60 の画面で、カーソルを 1 行ずつ下げながら f を描く時間を測る。
func benchRender(b *testing.B, f Frame) {
	b.Helper()
	r := &Renderer{Width: 200, Height: 60}
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		f.Cursor.Line = 5000 + i%50
		r.Render(&f)
	}
}

func BenchmarkRenderPlain(b *testing.B) {
	line := "\tfunc example(あいう int) string { return \"日本語\" } // comment"
	benchRender(b, Frame{Text: sameLines{line, 10000}})
}

func BenchmarkRenderLongLines(b *testing.B) {
	line := strings.Repeat("abcdefghij", 2200)
	benchRender(b, Frame{Text: sameLines{line, 10000}, Cursor: pos(0, 20000)})
}

// 行を折り返すとき（FR-156）の描画である。どの行も画面の幅より長いので、カーソルを 1 行下げるたびに、行の単位でスクロールする。
func BenchmarkRenderWrapLongLines(b *testing.B) {
	line := strings.Repeat("abcdefghij", 2200)
	benchRender(b, Frame{Text: sameLines{line, 10000}, Cursor: pos(0, 20000), Wrap: true})
}

// 行を折り返すとき、全角文字とタブを含む 20 万文字の 1 行の中で、カーソルを見た目の行で動かしながら描く（行の途中から描く）。
func BenchmarkRenderWrapHugeLine(b *testing.B) {
	line := strings.Repeat("abc\tあいうえお日本語 ", 20000)
	text := sameLines{line, 1}
	r := &Renderer{Width: 200, Height: 60}
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		r.Render(&Frame{Text: text, Cursor: pos(0, (i*997)%len(line)/4*4), Wrap: true})
	}
}

// BenchmarkRenderWrapHugeLine を、単語の切れ目で折り返して（FR-385）測る。
func BenchmarkRenderWrapHugeLineWordBreak(b *testing.B) {
	line := strings.Repeat("abc\tあいうえお日本語 ", 20000)
	text := sameLines{line, 1}
	r := &Renderer{Width: 200, Height: 60}
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		r.Render(&Frame{Text: text, Cursor: pos(0, (i*997)%len(line)/4*4), Wrap: true, LineLayout: LineLayout{WordBreak: true}})
	}
}

// 行の最後の見た目の行からの gk の 1 回（target の displayVertical）が WrapLines に問い合わせる数え方を、
// BenchmarkRenderWrapHugeLine と同じ 1 行で測る。
func BenchmarkWrapLinesHugeLine(b *testing.B) {
	benchWrapLinesHugeLine(b, false)
}

// BenchmarkWrapLinesHugeLine を、単語の切れ目で折り返して（FR-385）測る。
func BenchmarkWrapLinesHugeLineWordBreak(b *testing.B) {
	benchWrapLinesHugeLine(b, true)
}

func benchWrapLinesHugeLine(b *testing.B, wordBreak bool) {
	line := strings.Repeat("abc\tあいうえお日本語 ", 20000)
	r := &Renderer{Width: 200, Height: 60}
	r.Render(&Frame{Text: sameLines{line, 1}, Wrap: true, LineLayout: LineLayout{WordBreak: wordBreak}})
	l := r.WrapLines(LineLayout{TabStop: DefaultTabStop, WordBreak: wordBreak})
	b.ResetTimer()
	n := l.Column(0, line, len(line))
	for i := range b.N {
		// 行の最後の見た目の行から gk を打つ。行の最後の列、望みの列の文字、着いた文字の列を数える。
		_ = l.Column(0, line, len(line))
		at := l.ByteAt(0, line, n-l.Width()-(i%l.Width()))
		_ = l.Column(0, line, at)
	}
}

func BenchmarkRenderManyDecorations(b *testing.B) {
	line := strings.Repeat("abcd ", 40)
	benchRender(b, Frame{Text: sameLines{line, 10000}, Decorations: perLine(10000, 60, 3)})
}

func BenchmarkRenderDenseDecorationsScrolled(b *testing.B) {
	line := strings.Repeat("ab", 1000)
	f := Frame{Text: sameLines{line, 1000}, Decorations: perLine(1000, 500, 4), Cursor: pos(0, 1500)}
	r := &Renderer{Width: 200, Height: 60}
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		f.Cursor.Line = 500 + i%50
		r.Render(&f)
	}
}

// spanning は、perLine(lines, 8, 4) の一覧に、ranges 個の行をまたぐ範囲を足した一覧である。
// i 個目の範囲は、i 行目の途中から、末尾から i 行目の途中までにまたがる（ほぼ全体）。
func spanning(lines, ranges int) []Highlight {
	styles := []string{StyleKeyword, StyleString, StyleComment, StyleType}
	var hs []Highlight
	for n := range lines {
		for i := range 8 {
			hs = append(hs, Highlight{Range: buffer.Range{Start: pos(n, i*4), End: pos(n, i*4+2)}, Style: styles[i%len(styles)]})
		}
	}
	for i := range ranges {
		hs = append(hs, Highlight{Range: buffer.Range{Start: pos(i, 3), End: pos(lines-1-i, 5)}, Style: styles[i%len(styles)]})
	}
	return hs
}

// 1 行の中の範囲だけの一覧（行をまたぐ範囲が無い、ふつうの場合）。
func BenchmarkNewDecorationsSingleLine100k(b *testing.B) {
	hs := spanning(100_000, 0)
	b.ReportAllocs()
	for b.Loop() {
		NewDecorations(hs, 100_000)
	}
}

// ほぼ全体にまたがる範囲が 100 個ある一覧。前は行ごとに展開したので、表が 100 × 10 万要素になった（#80）。
func BenchmarkNewDecorationsMultiline100k(b *testing.B) {
	hs := spanning(100_000, 100)
	b.ReportAllocs()
	for b.Loop() {
		NewDecorations(hs, 100_000)
	}
}

// 一致の多い長い行（PR #276 のレビューの推奨 1 の、約 917 KB の行を 8 行と同じ形）を、80 × 16 の画面に描く時間を測る。
// 一致を探すのは表示の右の端までなので、一致の数（1 行に約 13 万）でなく、見えている列の範囲に比例する。
func BenchmarkRenderSearchLongLines(b *testing.B) {
	line := strings.Repeat("foo xy ", 131072)
	for _, tt := range []struct {
		name    string
		pattern string
		left    int
	}{
		{"o", "o", 0},
		{"y_foo", "y foo", 0},
		{"zzq", "zzq", 0},
		{"none", "", 0},
		{"o_scrolled", "o", 450000},
	} {
		b.Run(tt.name, func(b *testing.B) {
			f := Frame{Text: sameLines{line, 8}, Cursor: pos(0, tt.left)}
			if tt.pattern != "" {
				f.Search = regexp.MustCompile(tt.pattern)
			}
			r := &Renderer{Width: 80, Height: 16}
			b.ReportAllocs()
			b.ResetTimer()
			for i := range b.N {
				f.Cursor.Line = i % 8
				r.Render(&f)
			}
		})
	}
}

func BenchmarkRenderMultilineDecorations(b *testing.B) {
	line := strings.Repeat("abcd ", 40)
	benchRender(b, Frame{Text: sameLines{line, 10000}, Decorations: NewDecorations(spanning(10000, 100), 10000)})
}

// benchSubstitute は、1 万行に 1 行 10 個の範囲を付けた層を作り、:%s のようにすべての行の全体を 1 つずつ長さの違うテキストで置き換える
// 1 万の編集の変更（前から後ろ）を当て、窓の 40 行を引く（置き換えを当てる settle）までの時間を測る（FR-383）。
// undo が true なら、置き換えを当てた後の層（すべての行が over で、置き換えを覚えている）に、それを戻すアンドゥの変更（後ろから前）を当てて、
// 40 行を引くまでを測る。層を作る時間は測らない。
func benchSubstitute(b *testing.B, undo bool) {
	const lines = 10000
	hs := make([]Highlight, 0, lines*10)
	for n := range lines {
		for i := range 10 {
			hs = append(hs, Highlight{Range: buffer.Range{Start: pos(n, i*4), End: pos(n, i*4+2)}, Style: StyleKeyword})
		}
	}
	sub, back := make([]buffer.Edit, lines), make([]buffer.Edit, lines)
	for n := range sub {
		sub[n] = buffer.Edit{Range: buffer.Range{Start: pos(n, 0), End: pos(n, 40)}, Text: strings.Repeat("x", 38)}
		back[lines-1-n] = buffer.Edit{Range: buffer.Range{Start: pos(n, 0), End: pos(n, 38)}, Text: strings.Repeat("y", 40)}
	}
	var dst []decoSpan
	b.ReportAllocs()
	for b.Loop() {
		b.StopTimer()
		l := NewDecoLayerSeq(slices.Values(hs), lines)
		eds := sub
		if undo {
			l.ApplyEdits(sub)
			eds = back
		}
		b.StartTimer()
		l.ApplyEdits(eds)
		for n := 5000; n < 5040; n++ {
			dst = l.appendRaw(dst[:0], n, true)
		}
	}
}

func BenchmarkDecoLayerSubstitute10k(b *testing.B)     { benchSubstitute(b, false) }
func BenchmarkDecoLayerSubstituteUndo10k(b *testing.B) { benchSubstitute(b, true) }

// benchSubstituteJSON は、5 万行に 1 行 3 個の範囲を付けた層（tree-sitter の色の付いた 5 万行の JSON に近い）に、2 行に 1 行の全体を
// 長さの違うテキストで置き換える 2.5 万の編集の変更（:%s/a/あ/g の形）を当て、窓の 40 行を引くまでの時間を測る（#543）。
// undo が true なら、置き換えを当てた後の層に、それを戻すアンドゥの変更（後ろから前）を当てて、40 行を引くまでを測る。
func benchSubstituteJSON(b *testing.B, undo bool) {
	const lines = 50000
	hs := make([]Highlight, 0, lines*3)
	for n := range lines {
		for i := range 3 {
			hs = append(hs, Highlight{Range: buffer.Range{Start: pos(n, 4+i*6), End: pos(n, 8+i*6)}, Style: StyleKeyword})
		}
	}
	var sub, back []buffer.Edit
	for n := 0; n < lines; n += 2 {
		sub = append(sub, buffer.Edit{Range: buffer.Range{Start: pos(n, 0), End: pos(n, 24)}, Text: strings.Repeat("x", 26)})
	}
	for n := lines - 2; n >= 0; n -= 2 {
		back = append(back, buffer.Edit{Range: buffer.Range{Start: pos(n, 0), End: pos(n, 26)}, Text: strings.Repeat("y", 24)})
	}
	var dst []decoSpan
	b.ReportAllocs()
	for b.Loop() {
		b.StopTimer()
		l := NewDecoLayerSeq(slices.Values(hs), lines)
		eds := sub
		if undo {
			l.ApplyEdits(sub)
			eds = back
		}
		b.StartTimer()
		l.ApplyEdits(eds)
		for n := 25000; n < 25040; n++ {
			dst = l.appendRaw(dst[:0], n, true)
		}
	}
}

func BenchmarkDecoLayerSubstituteJSON50k(b *testing.B)     { benchSubstituteJSON(b, false) }
func BenchmarkDecoLayerSubstituteUndoJSON50k(b *testing.B) { benchSubstituteJSON(b, true) }

// BenchmarkDecoLayerTyping は、1 万行の層の 5000 行目で 1 文字ずつ 100 文字を打つ（100 の変更）時間を測る（FR-383）。
func BenchmarkDecoLayerTyping(b *testing.B) {
	const lines = 10000
	hs := make([]Highlight, 0, lines*10)
	for n := range lines {
		for i := range 10 {
			hs = append(hs, Highlight{Range: buffer.Range{Start: pos(n, i*4), End: pos(n, i*4+2)}, Style: StyleKeyword})
		}
	}
	b.ReportAllocs()
	for b.Loop() {
		b.StopTimer()
		l := NewDecoLayerSeq(slices.Values(hs), lines)
		b.StartTimer()
		for i := range 100 {
			l.ApplyEdits([]buffer.Edit{{Range: buffer.Range{Start: pos(5000, 5+i), End: pos(5000, 5+i)}, Text: "a"}})
		}
	}
}
