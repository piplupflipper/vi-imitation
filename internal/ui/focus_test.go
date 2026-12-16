package ui

import (
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
)

// 端末がフォーカスを失ったと知らされた画面（Frame.Unfocused）のステータス行は、地の色を statuslinenc にし、モードの名前を出さない。
// ほかの部品（名前、印、ルーラー、範囲の位置）は残し、部品の色は statuslinenc の上に重ねる。Unfocused でなければ今までどおりに描く。
//
// req: FR-415
func TestStatusLineUnfocused(t *testing.T) {
	b := buffer.New("abc\n")
	r := &Renderer{Width: 40, Height: 4, Theme: DefaultTheme()}
	for _, mode := range []Mode{ModeNormal, ModeInsert, ModeVisual, ModeCommandLine} {
		focused := r.Render(&Frame{Text: b, Name: "a.go", Modified: true, Mode: mode}).Grid
		if got := focused.RowText(2); !strings.HasPrefix(got, " "+mode.String()+"  a.go [+] ") {
			t.Errorf("%v: フォーカスのある画面のステータス行 = %q", mode, got)
		}
		g := r.Render(&Frame{Text: b, Name: "a.go", Modified: true, Mode: mode, Unfocused: true}).Grid
		got := g.RowText(2)
		if strings.Contains(got, mode.String()) || !strings.HasPrefix(got, " a.go [+] ") || !strings.HasSuffix(got, " 1,1  All ") {
			t.Errorf("%v: フォーカスの無い画面のステータス行 = %q, want モードの名前を除いた並び", mode, got)
		}
		nc := DefaultTheme()[StyleStatusLineNC]
		for _, col := range []int{0, 1, 20, 39} {
			if a := g.At(2, col).Attr; a != nc {
				t.Errorf("%v: %d 列の色 = %+v, want statuslinenc の %+v", mode, col, a, nc)
			}
		}
		if a := focused.At(2, 20).Attr; a != DefaultTheme()[StyleStatusLine] {
			t.Errorf("%v: フォーカスのある画面の地の色 = %+v", mode, a)
		}
	}
	// 部品の色（背景の色を持つもの、モードごとの色、拡張機能の部品の色）は重ねず、行全体を statuslinenc の色にする。
	theme := DefaultTheme().WithColors(map[string]Attr{
		StyleStatusLineNC:         {Fg: Indexed(8), Bg: Indexed(0)},
		StyleStatusLineName:       {Fg: Indexed(1), Bg: Indexed(2), Italic: true},
		StyleStatusLineRuler:      {Bg: Indexed(4)},
		StyleStatusLineModeNormal: {Bg: Indexed(5)},
		StyleStatusLineExt:        {Bg: Indexed(6)},
	})
	r2 := &Renderer{Width: 40, Height: 4, Theme: theme, StatusLine: &StatusLine{Left: []string{"mode", "name", "x.part"}, Right: []string{"ruler"}}}
	ext := map[string]ExtPart{"x.part": {Text: "ext", Style: StyleStatusLineName}}
	g := r2.Render(&Frame{Text: b, Name: "a.go", Unfocused: true, ExtParts: ext}).Grid
	if got := g.RowText(2); !strings.HasPrefix(got, " a.go  ext ") {
		t.Errorf("ステータス行 = %q", got)
	}
	want := Attr{Fg: Indexed(8), Bg: Indexed(0)}
	for col := range 40 {
		if got := g.At(2, col).Attr; got != want {
			t.Errorf("%d 列の色 = %+v, want 行全体が statuslinenc の %+v", col, got, want)
		}
	}
	// フォーカスのある画面では今までどおり部品の色を重ねる。
	if got := r2.Render(&Frame{Text: b, Name: "a.go", ExtParts: ext}).Grid.At(2, 10).Attr; got.Bg != Indexed(2) {
		t.Errorf("フォーカスのある画面の名前の部品 = %+v, want 部品の色", got)
	}
}
