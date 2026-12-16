package ui

import (
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
)

// renderInsertMenu は、width 列 10 行の画面に、行 lines のバッファをカーソル cur のインサートモードで描き、一覧 m を重ねる。
func renderInsertMenu(width int, lines string, cur buffer.Position, m *CompletionMenu) Screen {
	const height = 10
	theme := Theme{}
	for k, v := range completionTheme {
		theme[k] = v
	}
	theme[StylePopupDetail] = Attr{Fg: Indexed(5)}
	r := &Renderer{Width: width, Height: height, Theme: theme}
	return r.Render(&Frame{Text: buffer.New(lines), Mode: ModeInsert, Cursor: cur, InsertCompletion: m})
}

// 一覧は、カーソルの行の下に、置き換える範囲の始まりの文字の列から並べる。下に入らなければ、上と下の取れる行の多い方に置く。
// 1 行には、名前、すぐ後ろの補足（popup.detail）、1 列空けた補足の欄（popup.detail）、1 列空けた種類を並べ、
// 選んでいる項目の左に > を置く（FR-420、FR-423。基本設計 6.3 の 2/2 の「窓の置き場所」）。
//
// req: FR-420
func TestRenderInsertMenu(t *testing.T) {
	m := &CompletionMenu{
		ID: 1, Items: []string{"rand", "rand"}, LabelDetails: []string{"(n)", ""}, Details: []string{"math/rand", "crypto/rand"},
		Kinds: []string{"module", "module"}, Selected: 1, Start: 4, Match: "ran",
	}
	// 10 行の画面の本文は 8 行（ステータス行とコマンドラインを除く）。カーソルは 2 行目の "x = ran" の末尾。
	s := renderInsertMenu(60, "a\nx = ran\nb\n", buffer.Position{Line: 1, Byte: 7}, m)
	got := rowTexts(s, 10)
	// 左の 1 列目は、下の本文（b と ~）のままである。
	if want := "b   rand(n) math/rand   module"; !strings.HasPrefix(got[2], want) {
		t.Errorf("1 行目 = %q, want %q", got[2], want)
	}
	if want := "~  >rand    crypto/rand module"; !strings.HasPrefix(got[3], want) {
		t.Errorf("2 行目 = %q, want %q", got[3], want)
	}
	normal, sel := completionTheme[StylePopup], completionTheme[StylePopupSelected]
	detail := normal.Over(Attr{Fg: Indexed(5)})
	for _, tt := range []struct {
		row, col int
		want     Attr
	}{
		{2, 4, normal.Over(Attr{Bold: true})}, // 打った語に当たる r
		{2, 7, normal},                        // d
		{2, 8, detail},                        // (n)
		{2, 12, detail},                       // math/rand
		{2, 24, normal},                       // module
		{3, 3, sel},                           // > の印
		{3, 12, sel},                          // 選んでいる項目の補足は選んだ色のまま
	} {
		if a := s.Grid.At(tt.row, tt.col).Attr; a != tt.want {
			t.Errorf("(%d, %d) の色 = %+v, want %+v", tt.row, tt.col, a, tt.want)
		}
	}

	// 下に 2 行が入らない（カーソルが本文の最後の行）なら、上に置く。
	text := strings.Repeat("l\n", 7) + "x = ran\n"
	s = renderInsertMenu(60, text, buffer.Position{Line: 7, Byte: 7}, m)
	got = rowTexts(s, 10)
	if !strings.HasPrefix(got[5], "l   rand(n)") || !strings.HasPrefix(got[6], "l  >rand") || got[7] != "x = ran" {
		t.Errorf("上に置いた画面 = %q", got)
	}

	// 狭い画面では、種類の欄、補足の欄の順に省く。
	s = renderInsertMenu(24, "a\nx = ran\n", buffer.Position{Line: 1, Byte: 7}, m)
	if got := s.Grid.RowText(2); strings.Contains(got, "module") || !strings.Contains(got, "math/rand") {
		t.Errorf("種類を省いた行 = %q", got)
	}
	s = renderInsertMenu(16, "a\nx = ran\n", buffer.Position{Line: 1, Byte: 7}, m)
	if got := s.Grid.RowText(2); strings.Contains(got, "math") || !strings.Contains(got, "rand(n)") {
		t.Errorf("補足の欄も省いた行 = %q", got)
	}
}

// 名前の欄に上限（MaxItemWidth）を置くと、長い名前（gopls の rand.Int の引数の形）が 1 つあっても、名前の末尾を … で切って、
// どの行にも補足と種類の欄を出す（100 列）。40 列でも、3 つの rand の import 先を見分けられる（#683 のレビューの裁定要 1）。
//
// req: FR-420
func TestRenderInsertMenuLongName(t *testing.T) {
	long := "(rand io.Reader, max *big.Int) (n *big.Int, err error)"
	m := &CompletionMenu{
		ID: 1, Items: []string{"rand.Int", "rand", "rand", "rand"}, LabelDetails: []string{long, "", "", ""},
		Details: []string{"crypto/rand", "math/rand", "crypto/rand", "math/rand/v2"}, Kinds: []string{"function", "module", "module", "module"},
		Selected: -1, Start: 4, Match: "ran", MaxItemWidth: 40,
	}
	s := renderInsertMenu(100, "a\nx = ran\n", buffer.Position{Line: 1, Byte: 7}, m)
	got := rowTexts(s, 10)
	if !strings.Contains(got[2], "rand.Int(rand io.Reader, max *big.Int) …") || !strings.Contains(got[2], "crypto/rand") || !strings.Contains(got[2], "function") {
		t.Errorf("長い名前の行 = %q", got[2])
	}
	for i, want := range []string{"math/rand", "crypto/rand", "math/rand/v2"} {
		if row := got[3+i]; !strings.Contains(row, want) || !strings.Contains(row, "module") {
			t.Errorf("%d 行目 = %q, want %s と module", 3+i, row, want)
		}
	}
	s = renderInsertMenu(40, "a\nx = ran\n", buffer.Position{Line: 1, Byte: 7}, m)
	got = rowTexts(s, 10)
	for i, want := range []string{"math/rand ", "crypto/rand ", "math/rand/v2 "} {
		if row := got[3+i]; !strings.Contains(row, want) {
			t.Errorf("40 列の %d 行目 = %q, want %q", 3+i, row, want)
		}
	}
	if !strings.Contains(got[2], "…") {
		t.Errorf("40 列の長い名前の行 = %q", got[2])
	}
}

// 上にも下にも 1 行しか取れず、候補が 2 つ以上なら出さない。候補が 1 つなら 1 行で出す。
//
// req: FR-420
func TestPlaceInsertMenuSmall(t *testing.T) {
	r := &Renderer{Width: 40, Height: 5}
	m := &CompletionMenu{Items: []string{"a", "b"}}
	if _, ok := r.placeInsertMenu(m, 1, 0, 3); ok {
		t.Error("1 行ずつしか取れないのに出した")
	}
	m.Items = []string{"a"}
	if p, ok := r.placeInsertMenu(m, 1, 0, 3); !ok || p.top != 2 || p.height != 1 {
		t.Errorf("1 つの候補 = %+v, %v", p, ok)
	}
	m.Items = []string{"a", "b", "c", "d"}
	m.MaxHeight = 2
	if p, ok := r.placeInsertMenu(m, 0, 0, 3); !ok || p.top != 1 || p.height != 2 || !p.scrollbar {
		t.Errorf("上限で切った候補 = %+v, %v", p, ok)
	}
}
