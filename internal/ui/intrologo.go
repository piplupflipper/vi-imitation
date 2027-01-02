package ui

import (
	"embed"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

// introLogoFiles は、起動の案内のロゴのデータである（FR-535）。点字の文字と 24 ビットの色で描いた「vii」の絵で、
// 起動のときに絵を計算しないように、行ごとの文字とセルごとの色をファイルに書いてある。
//
// ファイルは、空の行で区切った 3 つの部分からなる（parseIntroLogo が読む）。
//
//  1. 色の表。1 行が「記号 1 文字、空白 1 つ、#rrggbb」である
//  2. 点字の文字（U+2801〜U+28FF）の行。点の無いセルは空白である
//  3. 色の記号の行。行の数は 2 と同じで、2 と同じ位置のセルの色を 1 の記号で指す。点の無いセルは空白である
//
// 2 と 3 の行は、行末の空白を落としてある。幅の introLogoWidth 列に足りない分は空白とみなす。
//
//go:embed intrologo/logo-large.txt intrologo/logo-small.txt
var introLogoFiles embed.FS

// introLogoWidth は、ロゴの枠の幅（列の数）である。どのロゴも、絵の左右の空きを含めてこの幅で中央に寄せる。
const introLogoWidth = 76

// IntroLogo は、起動の案内の上に出すロゴである（Intro.Logos）。作った後は変えないので、複数の画面で共有してよい。
type IntroLogo struct {
	// rows は、行ごとのセルである。どの行も introLogoWidth 個で、点の無いセルは Text が空である。
	rows [][]Cell
}

// IntroLogos は、本体に埋め込んだロゴを、大きい順（16 行、11 行）に返す。最初に呼んだときに 1 回だけ読む。
// 埋め込んだデータの形はテストで確かめるので、読めないデータは無い。あれば、そのロゴを除いて返す（起動を止めない）。
var IntroLogos = sync.OnceValue(func() []*IntroLogo {
	var logos []*IntroLogo
	for _, name := range []string{"logo-large.txt", "logo-small.txt"} {
		data, err := introLogoFiles.ReadFile("intrologo/" + name)
		if err != nil {
			continue
		}
		if logo, err := parseIntroLogo(string(data)); err == nil {
			logos = append(logos, logo)
		}
	}
	return logos
})

// parseIntroLogo は、ロゴのデータ（書式は introLogoFiles の doc）を読む。
// 部分の数、行の数、幅、文字の範囲が書式と違うか、点のあるセルの色の記号が表に無いか、点の無いセルに色の記号があれば、誤りを返す。
func parseIntroLogo(data string) (*IntroLogo, error) {
	parts := strings.Split(strings.TrimSuffix(data, "\n"), "\n\n")
	if len(parts) != 3 {
		return nil, fmt.Errorf("intro logo has %d parts, want 3", len(parts))
	}
	colors := map[rune]Color{}
	for _, line := range strings.Split(parts[0], "\n") {
		key, hex, ok := strings.Cut(line, " #")
		n, err := strconv.ParseUint(hex, 16, 24)
		if !ok || err != nil || len(hex) != 6 || utf8.RuneCountInString(key) != 1 {
			return nil, fmt.Errorf("invalid intro logo color %q", line)
		}
		r, _ := utf8.DecodeRuneInString(key)
		if _, dup := colors[r]; dup {
			return nil, fmt.Errorf("duplicate intro logo color %q", key)
		}
		colors[r] = RGB(uint8(n>>16&0xff), uint8(n>>8&0xff), uint8(n&0xff))
	}
	glyphs, keys := strings.Split(parts[1], "\n"), strings.Split(parts[2], "\n")
	if len(glyphs) != len(keys) {
		return nil, fmt.Errorf("intro logo has %d glyph rows and %d color rows", len(glyphs), len(keys))
	}
	logo := &IntroLogo{rows: make([][]Cell, len(glyphs))}
	for i := range glyphs {
		gs, ks := []rune(glyphs[i]), []rune(keys[i])
		if len(gs) > introLogoWidth || len(ks) != len(gs) {
			return nil, fmt.Errorf("intro logo row %d has %d glyphs and %d colors", i, len(gs), len(ks))
		}
		logo.rows[i] = make([]Cell, introLogoWidth)
		for x, r := range gs {
			if r == ' ' && ks[x] == ' ' {
				continue
			}
			color, ok := colors[ks[x]]
			if r <= 0x2800 || r > 0x28ff || !ok {
				return nil, fmt.Errorf("invalid intro logo cell %q with color %q at row %d column %d", r, ks[x], i, x)
			}
			logo.rows[i][x] = Cell{Text: string(r), Width: 1, Attr: Attr{Fg: color}}
		}
	}
	return logo, nil
}

// draw は、ロゴを、g の top 行 left 列を左上にして描く。点の無いセルは描かず、下に描いたものを残す。
// 全体が収まる位置で呼ぶ（pickIntroLogo）。
func (l *IntroLogo) draw(g *Grid, top, left int) {
	for i, row := range l.rows {
		for x, c := range row {
			if c.Text == "" {
				continue
			}
			clearSplit(g, top+i, left+x, left+x+1)
			g.set(top+i, left+x, c)
		}
	}
}

// pickIntroLogo は、logos（大きい順）のうち、高さ textRows 行、幅 textWidth 列の案内の行の上に 1 行を空けて置いたときに、
// 上と下に 1 行、左と右に 1 列の余りを残して area に収まる最初のものを返す。どれも収まらなければ nil を返す。
// 描くたびに選ぶので、端末の大きさを変えると選び直す。
//
// req: FR-535
func pickIntroLogo(logos []*IntroLogo, area textArea, textRows, textWidth int) *IntroLogo {
	if area.width < max(introLogoWidth, textWidth)+2 {
		return nil
	}
	for _, l := range logos {
		if area.rows >= len(l.rows)+1+textRows+2 {
			return l
		}
	}
	return nil
}
