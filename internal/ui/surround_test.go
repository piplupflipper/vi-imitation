package ui

import (
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
)

// 囲みを示す色は、書いていなければ diff.add と diff.delete の今の色を引き継ぎ、書けばその色になる。
// 一時的に見せる仮想テキストは、拡張機能の仮想テキストの後ろに足し、もとの並びは変えない（VirtualTexts.With）。
//
// req: FR-489
func TestSurroundStylesAndGhosts(t *testing.T) {
	b := buffer.New("ab\n")
	ext := NewVirtualTexts([]VirtualText{vt(0, 1, VirtualInline, "x")}, b.LineCount())
	ghost := VirtualText{Position: pos(0, 1), Chunks: []VirtualChunk{{Text: "(", Style: StyleSurroundDelete}}}
	layer := NewVirtualLayer([]VirtualText{ghost}, b.LineCount())
	add, del, own := Attr{Bg: Indexed(1)}, Attr{Bg: Indexed(2)}, Attr{Bg: Indexed(3)}
	draw := func(theme Theme, v *VirtualTexts) *Grid {
		r := &Renderer{Width: 20, Height: 6, Theme: theme}
		return r.Render(&Frame{
			Text: b, Cursor: pos(0, 1), LineLayout: LineLayout{Virtual: v},
			Highlights: []Highlight{{Range: buffer.Range{Start: pos(0, 0), End: pos(0, 1)}, Style: StyleSurroundAdd}},
		}).Grid
	}
	inherit := Theme{StyleDiffAdd: add, StyleDiffDelete: del}
	g := draw(inherit, ext.With(layer))
	if got := g.RowText(0)[:4]; got != "ax(b" {
		t.Errorf("With の行 = %q", got)
	}
	if a, d := g.At(0, 0).Attr, g.At(0, 2).Attr; a != add || d != del {
		t.Errorf("引き継いだ色 = %+v, %+v", a, d)
	}
	g = draw(Theme{StyleDiffAdd: add, StyleDiffDelete: del, StyleSurroundAdd: own, StyleSurroundDelete: own}, (*VirtualTexts)(nil).With(layer))
	if a, d := g.At(0, 0).Attr, g.At(0, 1).Attr; g.RowText(0)[:3] != "a(b" || a != own || d != own {
		t.Errorf("書いた色 = %q %+v, %+v", g.RowText(0)[:3], a, d)
	}
	if got := draw(inherit, ext).RowText(0)[:3]; got != "axb" {
		t.Errorf("With の後のもとの並び = %q", got)
	}
	if ext.With(nil) != ext {
		t.Error("空の層を足すと、もとの並びでないものを返した")
	}
}
