package ui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
)

// 埋め込んだロゴは、16 行と 11 行の 2 つで、どちらも書式どおりに読める（parseIntroLogo が、文字の範囲と、色の記号が表にあることを確かめる）。
// 点のあるセルは、点字の文字 1 つと 24 ビットの文字の色だけを持つ。
//
// req: FR-535
func TestIntroLogoData(t *testing.T) {
	for _, c := range []struct {
		name string
		rows int
	}{{"logo-large.txt", 16}, {"logo-small.txt", 11}} {
		data, err := introLogoFiles.ReadFile("intrologo/" + c.name)
		if err != nil {
			t.Fatal(err)
		}
		logo, err := parseIntroLogo(string(data))
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if len(logo.rows) != c.rows {
			t.Errorf("%s = %d 行, want %d", c.name, len(logo.rows), c.rows)
		}
		for i, row := range logo.rows {
			if len(row) != 76 {
				t.Errorf("%s の %d 行目 = %d 列, want 76", c.name, i, len(row))
			}
			dots := 0
			for x, cell := range row {
				if cell == (Cell{}) {
					continue
				}
				dots++
				rs := []rune(cell.Text)
				_, _, _, rgb := cell.Attr.Fg.RGB()
				if len(rs) != 1 || rs[0] <= 0x2800 || rs[0] > 0x28ff || StringWidth(cell.Text, DefaultTabStop) != 1 || cell.Width != 1 ||
					!rgb || cell.Attr != (Attr{Fg: cell.Attr.Fg}) {
					t.Errorf("%s の %d 行 %d 列 = %+v", c.name, i, x, cell)
				}
			}
			if dots == 0 {
				t.Errorf("%s の %d 行目に点が無い", c.name, i)
			}
		}
	}
	if logos := IntroLogos(); len(logos) != 2 || len(logos[0].rows) != 16 || len(logos[1].rows) != 11 {
		t.Errorf("IntroLogos() = %d 個、大きい順に 16 行と 11 行の 2 つにする", len(logos))
	}
}

// 書式と違うロゴのデータは、誤りにする。
func TestParseIntroLogoErrors(t *testing.T) {
	if logo, err := parseIntroLogo("a #010203\nb #ffffff\n\n⠁ ⣿\n ⠂\n\na b\n b\n"); err != nil || len(logo.rows) != 2 ||
		logo.rows[0][2] != (Cell{Text: "⣿", Width: 1, Attr: Attr{Fg: RGB(255, 255, 255)}}) || logo.rows[1][0] != (Cell{}) {
		t.Errorf("正しいデータ = %+v, %v", logo, err)
	}
	long := strings.Repeat("⠁", introLogoWidth+1)
	for name, data := range map[string]string{
		"空":            "",
		"部分が足りない":      "a #010203\n\n⠁\n",
		"色の形":          "a 010203\n\n⠁\n\na\n",
		"色の桁":          "a #01020\n\n⠁\n\na\n",
		"記号が 2 文字":     "ab #010203\n\n⠁\n\na\n",
		"記号の重なり":       "a #010203\na #010204\n\n⠁\n\na\n",
		"行の数":          "a #010203\n\n⠁\n⠁\n\na\n",
		"行の長さ":         "a #010203\n\n⠁⠁\n\na\n",
		"幅を超える":        "a #010203\n\n" + long + "\n\n" + strings.Repeat("a", introLogoWidth+1) + "\n",
		"表に無い色":        "a #010203\n\n⠁\n\nb\n",
		"色の無い点":        "a #010203\n\n⠁⠁\n\n a\n",
		"点の無い色":        "a #010203\n\n ⠁\n\naa\n",
		"点字でない文字":      "a #010203\n\nx\n\na\n",
		"点の無い点字（空白の形）": "a #010203\n\n\u2800\n\na\n",
	} {
		if _, err := parseIntroLogo(data); err == nil {
			t.Errorf("%s: 誤りにならない", name)
		}
	}
}

// logoTop は、s の画面の、ロゴを描いた最初の行と行の数を返す。ロゴの点が無ければ rows は 0 である。
func logoTop(s Screen) (top, rows int) {
	for y := range s.Grid.Height() {
		if strings.ContainsFunc(s.Grid.RowText(y), func(r rune) bool { return r > 0x2800 && r <= 0x28ff }) {
			if rows == 0 {
				top = y
			}
			rows++
		}
	}
	return top, rows
}

// ロゴは、案内の行と合わせて、上と下に 1 行、左と右に 1 列の余りを残して収まるうち、最も大きいものを選ぶ。
// 収まるものが無ければ案内の行だけを描く。同じ Renderer で大きさを変えると、選び直す。
//
// req: FR-535
func TestIntroLogoChoice(t *testing.T) {
	lines := introOf("one", "", "two", "three", "", "four", "five") // 本体の案内と同じ 7 行
	wide := introOf(strings.Repeat("w", 80), "", "two", "three", "", "four", "five")
	r := &Renderer{}
	for _, c := range []struct {
		lines       []IntroLine
		clear       bool
		width, rows int // 画面の幅と、表示領域の行の数
		logo        int // 選ぶロゴの行の数。0 なら案内の行だけ
		shown       bool
	}{
		{lines, false, 78, 26, 16, true},
		{lines, false, 78, 25, 11, true},
		{lines, false, 77, 26, 0, true},
		{lines, false, 78, 21, 11, true},
		{lines, false, 78, 20, 0, true},
		{lines, false, 77, 21, 0, true},
		{lines, false, 200, 60, 16, true},
		{lines, false, 78, 9, 0, true},
		{lines, false, 78, 8, 0, false},
		{wide, false, 82, 26, 16, true},
		{wide, false, 81, 26, 0, false},
		{lines, true, 78, 26, 16, true},
		{lines, true, 78, 25, 11, true},
		{lines, true, 78, 20, 0, true},
		{lines, true, 77, 26, 0, true},
		{lines, true, 78, 8, 0, true},
		{wide, true, 81, 26, 0, true},
	} {
		name := fmt.Sprintf("%d 列 %d 行（clear = %v）", c.width, c.rows, c.clear)
		r.Width, r.Height = c.width, c.rows+2
		s := r.Render(&Frame{Text: buffer.New(""), Intro: &Intro{Lines: c.lines, Logos: IntroLogos(), Clear: c.clear}})
		top, rows := logoTop(s)
		text := s.Grid.String()
		if rows != c.logo || strings.Contains(text, "three") != c.shown {
			t.Errorf("%s: ロゴ = %d 行, want %d。案内を出す = %v:\n%s", name, rows, c.logo, c.shown, text)
			continue
		}
		if c.logo == 0 {
			continue
		}
		// 全体を行の中ほどに置き、ロゴと案内の行の間を 1 行空ける。
		if want := (c.rows - (c.logo + 1 + len(c.lines))) / 2; top != want {
			t.Errorf("%s: ロゴの最初の行 = %d, want %d:\n%s", name, top, want, text)
		}
		if first := strings.TrimSpace(c.lines[0].Text); !strings.Contains(s.Grid.RowText(top+c.logo+1), first) {
			t.Errorf("%s: 案内の最初の行が、ロゴの下に 1 行を空けた行に無い:\n%s", name, text)
		}
	}
}

// ロゴは、幅 76 列の枠ごと中ほどに寄せ、点のあるセルだけをデータの色で描く。点の無いセルには、下に描いたものが残る。
//
// req: FR-535
func TestRenderIntroLogo(t *testing.T) {
	logo := IntroLogos()[1]
	r := &Renderer{Width: 91, Height: 23} // 表示領域は 21 行。左の余りは (91-76)/2 = 7 列
	lines := introOf("one", "", "two", "three", "", "four", "five")
	render := func(logos []*IntroLogo) *Grid {
		return r.Render(&Frame{Text: buffer.New(""), Intro: &Intro{Lines: lines, Logos: logos}}).Grid
	}
	got := render(IntroLogos())
	plain := r.Render(&Frame{Text: buffer.New("")}).Grid
	for i, row := range logo.rows {
		for x := range r.Width {
			want := plain.At(1+i, x)
			if x >= 7 && x < 7+introLogoWidth && row[x-7].Text != "" {
				want = row[x-7]
			}
			if c := got.At(1+i, x); c != want {
				t.Fatalf("%d 行 %d 列 = %+v, want %+v", 1+i, x, c, want)
			}
		}
	}
	// 候補を渡さなければ描かない。
	if s := render(nil).String(); strings.ContainsRune(s, '⣿') || !strings.Contains(s, "three") {
		t.Errorf("候補が無いときの画面:\n%s", s)
	}
}
