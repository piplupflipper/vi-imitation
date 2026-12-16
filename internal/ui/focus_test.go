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

// 既定の色では、フォーカスのあるペインと無いペインのステータス行を、太字の有無のほかに帯の色で見分けられる（#699）。
// statuslinenc は文字の色を 16 色の 8 番にして反転するので、帯（反転した背景）が 8 番の灰色になる。statusline は反転で、
// 帯は端末の文字の色である。利用者が statuslinenc を書けば、既定の属性と混ぜずにその色で描く（FR-91）。
//
// req: FR-415
func TestDefaultStatusLineNCBand(t *testing.T) {
	sl, nc := DefaultTheme()[StyleStatusLine], DefaultTheme()[StyleStatusLineNC]
	if want := (Attr{Fg: Indexed(8), Reverse: true}); nc != want {
		t.Fatalf("既定の statuslinenc = %+v, want %+v", nc, want)
	}
	slNoBold, ncNoBold := sl, nc
	slNoBold.Bold, ncNoBold.Bold = false, false
	if slNoBold == ncNoBold {
		t.Errorf("既定の statusline %+v と statuslinenc %+v が太字のほかに違わない", sl, nc)
	}
	// 反転した帯の色は、反転の前の文字の色である。2 つの帯の色が違うこと（statusline は端末の既定の色、statuslinenc は 8 番）。
	if !sl.Reverse || !nc.Reverse || sl.Fg == nc.Fg {
		t.Errorf("帯の色: statusline %+v、statuslinenc %+v, want どちらも反転で、反転の前の文字の色が違う", sl, nc)
	}

	b := buffer.New("abc\n")
	r := &Renderer{Width: 40, Height: 6, Theme: DefaultTheme()}
	focused := r.Render(&Frame{Text: b, Name: "a.go"}).Grid
	unfocused := r.Render(&Frame{Text: b, Name: "a.go", Unfocused: true}).Grid
	if f, u := focused.At(4, 20).Attr, unfocused.At(4, 20).Attr; f != sl || u != nc {
		t.Errorf("ステータス行の地の色: フォーカスあり %+v、なし %+v, want %+v と %+v", f, u, sl, nc)
	}
	// 出力の欄の下の行も、同じ statuslinenc の帯で描く。
	g := r.Render(&Frame{Text: b, Name: "a.go", Output: &Output{Title: "acp", Lines: []string{"x"}}}).Grid
	found := false
	for row := range 6 {
		if strings.Contains(g.RowText(row), "[出力] acp") {
			found = true
			if a := g.At(row, 0).Attr; a != nc {
				t.Errorf("出力の欄の下の行の色 = %+v, want statuslinenc の %+v", a, nc)
			}
		}
	}
	if !found {
		t.Errorf("出力の欄の下の行が無い")
	}

	// 利用者が statuslinenc を書けば（config.example.jsonc の値）、その色だけで描く。
	user := Attr{Fg: RGB(0x3e, 0x44, 0x5e), Bg: RGB(0x0f, 0x11, 0x17)}
	r.Theme = DefaultTheme().WithColors(map[string]Attr{StyleStatusLineNC: user})
	if a := r.Render(&Frame{Text: b, Name: "a.go", Unfocused: true}).Grid.At(4, 20).Attr; a != user {
		t.Errorf("statuslinenc を書いたときの色 = %+v, want %+v", a, user)
	}
}
