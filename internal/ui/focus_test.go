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
	// 部品の色は statuslinenc の上に重ねる。
	theme := DefaultTheme().WithColors(map[string]Attr{
		StyleStatusLineNC:   {Fg: Indexed(8)},
		StyleStatusLineName: {Italic: true},
	})
	g := (&Renderer{Width: 30, Height: 4, Theme: theme}).Render(&Frame{Text: b, Name: "a.go", Unfocused: true}).Grid
	if got, want := g.At(2, 1).Attr, (Attr{Fg: Indexed(8), Italic: true}); got != want {
		t.Errorf("名前の部品 = %+v, want %+v", got, want)
	}
	if got, want := g.At(2, 25).Attr, (Attr{Fg: Indexed(8)}); got != want {
		t.Errorf("地の色 = %+v, want %+v", got, want)
	}
}
