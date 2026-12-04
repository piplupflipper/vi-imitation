package main

import (
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	sitter "github.com/tree-sitter/go-tree-sitter"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// concealSample は、記号と URL を隠す要素をひととおり含む Markdown である。日本語の本文で、記号と本文が空白を挟まずに隣り合う行を含む。
const concealSample = "# 見出し **強調** と [リンク](https://example.com)\n" +
	"\n" +
	"これは**強調**と`コード`の行\n" +
	"\n" +
	"本文の段落。**太字** と *斜体* と _下線斜体_ と ~~打ち消し~~ と `code` と [リンク](https://example.com) がある。\n" +
	"\n" +
	"画像 ![絵の説明](img/a.png) と <https://auto.example.com> と <me@example.com> と参照 [文字][ref] と [短縮][] と [shortcut] がある。\n" +
	"\n" +
	"GitHub [repo](https://github.com/piplupflipper/vi-imitation) と題付き [t](https://e.com \"題\") と相対 [doc](docs/usage.md) 。\n" +
	"\n" +
	"エスケープ \\*星\\* と `` a`b `` と ` 空白 ` と行末の強調 **bold**\n" +
	"\n" +
	"複数行の **強調が\n" +
	"次の行へ続く** と [リンクの\n" +
	"文字](https://x.example.com)\n" +
	"\n" +
	"> 引用の中の **強調** と [リンク](https://q.example.com)\n" +
	"\n" +
	"- 箇条書きの `コード` と **強調**\n" +
	"\n" +
	"| 名前 | 値 | 説明 |\n" +
	"|:-----|---:|:----:|\n" +
	"| **あ** | `1` | [全角の説明](https://example.com) |\n" +
	"| bb | 22 | ~~x~~ |\n" +
	"\n" +
	"脚注 [^1] と wiki [[ページ]] と [x] がある。\n" +
	"\n" +
	"[![バッジ](https://img.shields.io/badge/x.svg)](https://github.com/o/r)\n" +
	"\n" +
	"行をまたぐ参照 [文字][参照の\n" +
	"名前] の後ろ\n" +
	"\n" +
	"[ref]: https://ref.example.com"

// concealRenderer は、本体が範囲を隠せるときの renderer を作る。
func concealRenderer(t testing.TB, cfg *config) *renderer {
	t.Helper()
	r := newTestRenderer(t, cfg)
	r.concealing = true
	return r
}

// TestRenderConceal は、記号と URL を隠し、リンクの前にアイコンを置いた画面が、オーナーの nvim（render-markdown.nvim の
// コミット d0eec75532054052517b493f70d9e804fb40a35c と nvim-treesitter の markdown_inline の query）で描いた画面と同じになることを確かめる。
// 期待値は、2026-12-04 に同じ文書をオーナーの nvim で開き、tmux の capture-pane で読んだもの（nvim は隠した文字も折り返しの幅に
// 数えるので、折り返しの位置だけを除いた）である。nvim と違えた所は、行の横に書く。
//
// req: FR-378, FR-379, FR-380
func TestRenderConceal(t *testing.T) {
	d := newTestDocument(t, concealSample)
	r := concealRenderer(t, defaultConfig(true))
	got := screen(t, d, r.render(d, wideView(200)), 200)
	want := []string{
		"󰲡 見出し 強調 と 󰖟 リンク",
		"",
		"これは強調とコードの行",
		"",
		"本文の段落。太字 と 斜体 と 下線斜体 と 打ち消し と code と 󰖟 リンク がある。",
		"",
		"画像 󰥶 絵の説明 と 󰖟 https://auto.example.com と 󰀓 me@example.com と参照 󰌹 文字 と 短縮 と shortcut がある。",
		"",
		"GitHub 󰊤 repo と題付き 󰖟 t \"題\" と相対 󰌹 doc 。",
		"",
		"エスケープ *星* と a`b と 空白 と行末の強調 bold",
		"",
		"複数行の 強調が",
		"次の行へ続く と 󰖟 リンクの",
		"文字",
		"",
		"▋ 引用の中の 強調 と 󰖟 リンク",
		"",
		"● 箇条書きの コード と 強調",
		"┌──────┬────┬──────────────┐",
		"│ 名前 │ 値 │     説明     │",
		"├━─────┼───━┼━────────────━┤",
		"│ あ   │  1 │ 󰖟 全角の説明 │",
		"│ bb   │ 22 │      x       │",
		"└──────┴────┴──────────────┘",
		// nvim は脚注を 󰯔 ¹、wiki のリンクを 󱗖 ページ に描く。この拡張機能は描かないので、記号を見せたままにする。
		"脚注 [^1] と wiki [[ページ]] と x がある。",
		"",
		// 画像を包むリンクのアイコンは、外側のリンクの URL で選ぶ（PR #531 のレビューが nvim で確かめた形）。
		"󰊤 󰖟 バッジ",
		"",
		"行をまたぐ参照 󰌹 文字",
		" の後ろ",
		"",
		"[ref]: https://ref.example.com",
	}
	if !slices.Equal(got, want) {
		t.Errorf("画面が違う:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// TestRenderConcealRanges は、隠す範囲がどれも 1 行の中に収まり、改行を含まず、インラインの記号の位置を指すことを確かめる。
// 行をまたぐ強調とリンク（「複数行の **強調が」から始まる段落）は、行ごとに記号を隠す。
//
// req: FR-378
func TestRenderConcealRanges(t *testing.T) {
	d := newTestDocument(t, concealSample)
	r := concealRenderer(t, defaultConfig(true))
	out := r.render(d, wideView(200))
	p := ext.ConcealSetParams{Conceals: out.conceals}
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, c := range out.conceals {
		line := string(d.line(c.Range.Start.Line))
		s := line[c.Range.Start.Byte:c.Range.End.Byte]
		if s == "" || strings.ContainsAny(s, "\n") {
			t.Errorf("隠す範囲 %+v が %q", c.Range, s)
		}
	}
	row := slices.Index(strings.Split(concealSample, "\n"), "文字](https://x.example.com)")
	var got []string
	for _, c := range out.conceals {
		if c.Range.Start.Line == row {
			got = append(got, string(d.line(row)[c.Range.Start.Byte:c.Range.End.Byte]))
		}
	}
	if want := []string{"]", "(", "https://x.example.com", ")"}; !slices.Equal(got, want) {
		t.Errorf("行をまたぐリンクの 2 行目で隠す文字 = %q, want %q", got, want)
	}
	// 参照の名前は 1 つの範囲が改行を含むので、行ごとに分けて隠す（hideText の切り分け）。
	lines := strings.Split(concealSample, "\n")
	first := slices.Index(lines, "行をまたぐ参照 [文字][参照の")
	for row, want := range map[int][]string{first: {"[", "]", "[参照の"}, first + 1: {"名前]"}} {
		got = nil
		for _, c := range out.conceals {
			if c.Range.Start.Line == row {
				got = append(got, string(d.line(row)[c.Range.Start.Byte:c.Range.End.Byte]))
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("行をまたぐ参照の名前の行 %d で隠す文字 = %q, want %q", row, got, want)
		}
	}
}

// TestRenderConcealFill は、見出しの行末から右を塗る空白の数を、隠した後の幅（隠す範囲を除き、アイコンを足した幅）で数えることを確かめる。
// 生のテキストの幅で数えると、隠した分だけ窓の右の端に届かない。
//
// req: FR-380
func TestRenderConcealFill(t *testing.T) {
	text := "# **a** [b](http://x)"
	d := newTestDocument(t, text)
	for _, named := range []bool{false, true} {
		r := concealRenderer(t, defaultConfig(named))
		out := r.render(d, wideView(40))
		// 隠した後の見た目は "󰲡 a 󰖟 b" の 7 列である（# と空白の 2 列、a、空白、アイコンの 2 列、b）。
		var fill string
		for _, v := range out.virts {
			if v.Placement == ext.VirtualTextOverlay && v.Position.Byte == len(text) {
				fill = v.Chunks[0].Text
			}
		}
		if len(fill) != 40-7 {
			t.Errorf("named %v: 行末から右を塗る空白 = %d 個, want %d", named, len(fill), 40-7)
		}
		// アイコンは見出しの背景の上に描く。
		var inline, over []ext.VirtualText
		for i, v := range out.virts {
			switch {
			case v.Placement == ext.VirtualTextInline:
				inline = append(inline, v)
			case v.Placement == ext.VirtualTextOverlay && v.HLMode == ext.VirtualTextCombine:
				over = append(over, v)
				if i+1 >= len(out.virts) || out.virts[i+1].Placement != ext.VirtualTextInline || out.virts[i+1].Position != v.Position {
					t.Errorf("named %v: 重ねる overlay の次が同じ位置の inline でない: %+v", named, out.virts)
				}
			}
		}
		if len(inline) != 1 {
			t.Fatalf("named %v: inline の仮想テキスト = %+v", named, inline)
		}
		c := inline[0].Chunks[0]
		if !named {
			if a := c.Attr; a == nil || a.Bg != legacyColors[colorHeading1].Bg || a.Fg != legacyColors[colorLink].Fg || !a.Underline || c.Style != "" || len(over) != 0 {
				t.Errorf("見出しの中のアイコンの色 = %+v（overlay %+v）", c, over)
			}
			continue
		}
		// 本体の色の名前では、見出しの色の inline の上に、リンクの色の combine の overlay を同じ文字列で重ねる。
		if c.Style != ui.StyleMarkdownHeading1 || c.Attr != nil || len(over) != 1 ||
			over[0].Chunks[0].Style != ui.StyleMarkdownLink || over[0].Chunks[0].Text != c.Text || over[0].Chunks[0].Attr != nil {
			t.Errorf("見出しの中のアイコン = %+v（overlay %+v）", c, over)
		}
	}
}

// TestRenderConcealTable は、記号を含むセル（全角の文字を含む）のテーブルで、列の幅と窓に収まるかを、隠した後の幅で数えることを確かめる。
//
// req: FR-380
func TestRenderConcealTable(t *testing.T) {
	text := "| **名前** | `値` |\n|---|:-:|\n| [長い全角のリンク](https://example.com/x) | ~~1~~ |\n| あ | **22** |"
	d := newTestDocument(t, text)
	r := concealRenderer(t, defaultConfig(true))
	// 1 列目の幅は、" 󰖟 長い全角のリンク " の 20 列（空白、アイコンの 2 列、全角の 8 文字、空白）である。
	// 2 列目は中央寄せで、幅は " 値 " と " 22 " の 4 列である。
	want := []string{
		"│ 名前" + strings.Repeat(" ", 15) + "│ 値 │",
		"├" + strings.Repeat("─", 20) + "┼━──━┤",
		"│ 󰖟 長い全角のリンク │ 1  │",
		"│ あ" + strings.Repeat(" ", 17) + "│ 22 │",
	}
	// 生のテキストで数えると 1 列目だけで 43 列あるが、隠した後は 27 列に収まる。
	v := wideView(80)
	v.minColumns = 27
	got := screen(t, d, r.render(d, v), 80)
	if !slices.Equal(got, want) {
		t.Errorf("画面が違う:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	for i, line := range got {
		if w := ui.StringWidth(line, ui.DefaultTabStop); w != 27 {
			t.Errorf("行 %d の幅 = %d, want 27: %q", i, w, line)
		}
	}
	v.minColumns = 26
	if got := screen(t, d, r.render(d, v), 80); strings.HasPrefix(got[0], "│") {
		t.Errorf("26 列の窓で描いた:\n%s", strings.Join(got, "\n"))
	}
}

// TestRenderConcealSettings は、要素ごとの conceal と link.icons の設定と、本体が範囲を隠せないとき（concealing が偽）に、
// 隠さずアイコンも出さないことを確かめる。
//
// req: FR-381
func TestRenderConcealSettings(t *testing.T) {
	text := "**a** `b` [c](http://d) \\*"
	for _, tt := range []struct {
		settings   string
		concealing bool
		want       string
	}{
		{"", true, "a b 󰖟 c *"},
		{"", false, text},
		{`{"emphasis": {"conceal": false}}`, true, "**a** b 󰖟 c \\*"},
		{`{"code": {"conceal": false}}`, true, "a `b` 󰖟 c *"},
		{`{"link": {"conceal": false}}`, true, "a b 󰖟 [c](http://d) *"},
		{`{"link": {"icons": false}}`, true, "a b c *"},
		{`{"link": {"enabled": false}}`, true, "a b [c](http://d) *"},
		{`{"emphasis": {"enabled": false}, "code": {"enabled": false}}`, true, "**a** `b` 󰖟 c \\*"},
	} {
		cfg, problems := parseSettings([]byte(tt.settings), true)
		if len(problems) > 0 {
			t.Fatalf("%s: %v", tt.settings, problems)
		}
		d := newTestDocument(t, text)
		r := newTestRenderer(t, cfg)
		r.concealing = tt.concealing
		if got := screen(t, d, r.render(d, wideView(80)), 80)[0]; got != tt.want {
			t.Errorf("設定 %s（concealing %v）: %q, want %q", tt.settings, tt.concealing, got, tt.want)
		}
	}
	if _, problems := parseSettings([]byte(`{"table": {"conceal": true}}`), true); len(problems) == 0 {
		t.Error("table.conceal を誤りにしない")
	}
}

// TestLinkIcon は、URL の形でアイコンを選ぶ表が、render-markdown.nvim の link.custom の既定と同じ判定をすることを確かめる。
//
// req: FR-379
func TestLinkIcon(t *testing.T) {
	const web, github, youtube, wiki = "\U000f059f ", "\U000f02a4 ", "\U000f05c3 ", "\U000f05ac "
	for dest, want := range map[string]string{
		"https://example.com":                        web,
		"http://example.com":                         web,
		"https://github.com/a/b":                     github,
		"https://www.github.com/a":                   github,
		"https://api.github.com/a":                   github,
		"https://notgithub.com/a":                    web,
		"github.com/a":                               github,
		"https://www.youtube.com/watch":              youtube,
		"https://youtube-nocookie.com/x":             youtube,
		"https://youtu.be/x":                         youtube,
		"https://ja.wikipedia.org/wiki/x":            wiki,
		"https://example.com/?u=https://github.com/": web,
		"docs/usage.md":                              iconHyperlink,
		"":                                           iconHyperlink,
	} {
		if got := linkIcon(dest, iconHyperlink); got != want {
			t.Errorf("linkIcon(%q) = %q, want %q", dest, got, want)
		}
	}
}

// TestCodeSpans は、長い段落を切る行を選ぶためのコードの範囲の見つけ方が、インライン用の文法のコードの範囲と同じになることを確かめる。
func TestCodeSpans(t *testing.T) {
	r := newTestRenderer(t, defaultConfig(true))
	texts := []string{
		"a `b` c",
		"a ``b`c`` d `e`",
		"閉じない `a と ``b`` と `c`",
		"エスケープ \\`a` と `b`",
		"二重のエスケープ \\\\`a` と `b`",
		"エスケープした 2 つ \\``a`` と `b`",
		"行を\nまたぐ `コード\nの範囲` と `x`",
		"中の \\ は文字 `a\\` と `b`",
		"```",
		"``a`",
		"`a``",
		"x ```a`` b` c",
		"x ```a`` b``` c `d`",
		"`a`` b `c` d``",
		"エスケープでない \\a `b`",
	}
	// 決めの漏れを探すために、`、\、*、_、<、>、改行、文字を並べた文字列を足す（種は固定）。
	// リンクの [ と ] は入れない。[ と ] の中の ` は、文法がリンクの読みを優先して、この決めと違うことがある（codeSpans の doc）。
	rng := rand.New(rand.NewPCG(535, 1)) //nolint:gosec // 再現できる無作為な文字列を作るためで、暗号の用途ではない
	alphabet := []string{"`", "`", "``", "\\", "*", "_", "<", ">", "\n", "a", "あ", " "}
	for range 3000 {
		var b strings.Builder
		for range rng.IntN(24) {
			b.WriteString(alphabet[rng.IntN(len(alphabet))])
		}
		texts = append(texts, b.String())
	}
	for _, text := range texts {
		var want []byteRange
		for _, s := range r.inl.parse([]byte(text)) {
			if s.kind == inlineCode {
				want = append(want, byteRange{s.start, s.end})
			}
		}
		if got := codeSpans([]byte(text), 0); !slices.Equal(got, want) {
			t.Errorf("codeSpans(%q) = %v, want %v（インライン用の文法）", text, got, want)
		}
	}
}

// hiddenOn は、隠す範囲のうち row 行目のものの文字を、前から順に返す。
func hiddenOn(d *document, out output, row int) []string {
	var got []string
	for _, c := range out.conceals {
		if c.Range.Start.Line == row {
			got = append(got, string(d.line(row)[c.Range.Start.Byte:c.Range.End.Byte]))
		}
	}
	slices.Sort(got)
	return got
}

// TestRenderListCodeSpan は、箇条書きと引用の続きの行の字下げが、行をまたぐコードの範囲の中にあるとき、その字下げを隠さず、
// コードの色も付けないことを確かめる（#538 の 1 つ目の入力）。
// ブロック用の文法は、怠惰な続きの行（記号の後ろに空白が 2 つある項目の、字下げが 2 列の行など）に block_continuation を作らず、
// 項目の中身より深い字下げの行では block_continuation の後ろに残りの空白を置く。どちらも、字下げがインラインのテキストに残る。
// 直す前は、コードの中身の末尾の空白として、閉じの ` の前の字下げの空白を隠した。開きの後ろの空白は、中身の空白なので隠す。
//
// req: FR-364, FR-378
func TestRenderListCodeSpan(t *testing.T) {
	for _, tt := range []struct {
		name, text string
		// row は、閉じの ` の行、indent はその行の字下げのバイト数である。
		row, indent int
	}{
		// PR #537 のレビューの行（続きの行が "  `コード` "）。
		{"怠惰な続きの行", "-  項目 ` 前の行\n  `コード` ", 1, 2},
		{"字下げの深い続きの行", "-  項目 ` 前の行\n     `コード` ", 1, 5},
		{"入れ子の箇条書きの深い字下げ", "- a\n  -  項目 ` 前の行\n      `コード` ", 2, 6},
		{"引用の中の箇条書きの怠惰な続きの行", "> -  項目 ` 前の行\n  `コード` ", 1, 2},
		{"引用の中の箇条書きの深い字下げ", "> -  項目 ` 前の行\n>      `コード` ", 1, 7},
		{"引用の深い字下げ", "> 項目 ` 前の行\n>    `コード` ", 1, 5},
		{"引用の怠惰な続きの行", "> 項目 ` 前の行\n   `コード` ", 1, 3},
	} {
		d := newTestDocument(t, tt.text)
		r := concealRenderer(t, defaultConfig(true))
		out := r.render(d, wideView(100))
		if got, want := hiddenOn(d, out, tt.row), []string{"`"}; !slices.Equal(got, want) {
			t.Errorf("%s: %d 行目で隠す文字 = %q, want %q", tt.name, tt.row, got, want)
		}
		// 開きの行では、開きの ` と後ろの空白を隠す。
		if got, want := hiddenOn(d, out, tt.row-1), []string{" ", "`"}; !slices.Equal(got, want) {
			t.Errorf("%s: %d 行目で隠す文字 = %q, want %q", tt.name, tt.row-1, got, want)
		}
		for _, c := range out.decs {
			if painted(c, r.cfg.colors[colorQuote]) {
				continue
			}
			for row := c.Range.Start.Line; row <= c.Range.End.Line; row++ {
				if row == tt.row && (row > c.Range.Start.Line || c.Range.Start.Byte < tt.indent) && (row < c.Range.End.Line || c.Range.End.Byte > 0) {
					t.Errorf("%s: 色 %+v が %d 行目の字下げに掛かる", tt.name, c.Range, row)
				}
			}
		}
	}
}

// TestRenderCodeBlockNextLine は、箇条書きと引用の中のコードブロックの色と背景を、コードブロックの後ろの行に付けないことを確かめる（#538 の 2 つ目の入力）。
// ブロック用の文法は、コードブロックのノードに次の行の頭の字下げと > を含める。直す前は、次の行にもコードブロックの列からコードの色を付け、
// 字下げのコードブロックの後ろの行では、全角の文字の途中（{3 6}）から行末まで色が付いた。
//
// req: FR-359
func TestRenderCodeBlockNextLine(t *testing.T) {
	for _, tt := range []struct {
		name, text string
		// next は、コードブロックの後ろの行である。
		next int
	}{
		// PR #537 のレビューの行。記号の後ろに空白が 5 つある項目は、字下げのコードブロックになる。
		{"箇条書きの中の字下げのコードブロック", "- a\n\n-     x\n  ~~打消~~ *斜体* **強調** \\* `コード` ", 3},
		{"箇条書きの中の囲みのあるコードブロック", "- ```\n  a\n  ```\n  後ろの行", 3},
		{"引用の中の囲みのあるコードブロック", "> ```\n> a\n> ```\n> 後ろの行", 3},
		{"引用の中の字下げのコードブロック", ">     a\n> 後ろの行", 1},
	} {
		d := newTestDocument(t, tt.text)
		r := concealRenderer(t, defaultConfig(true))
		out := r.render(d, wideView(100))
		isCode := func(c ext.Decoration) bool {
			return painted(c, r.cfg.colors[colorCode]) || painted(c, r.cfg.colors[colorCodeText])
		}
		for _, c := range out.decs {
			if isCode(c) && c.Range.End.Line >= tt.next {
				t.Errorf("%s: コードの色 %+v を %d 行目に付けた", tt.name, c.Range, tt.next)
			}
		}
		for _, v := range out.virts {
			if v.Position.Line == tt.next && v.Placement == ext.VirtualTextOverlay && strings.TrimSpace(v.Chunks[0].Text) == "" {
				t.Errorf("%s: %d 行目の行末から右を塗った: %+v", tt.name, tt.next, v)
			}
		}
		// コードブロックの最後の行（閉じの ``` の行を含む）には色を付ける。
		last := func(c ext.Decoration) bool {
			return isCode(c) && c.Range.Start.Line == tt.next-1
		}
		if !slices.ContainsFunc(out.decs, last) {
			t.Errorf("%s: コードブロックの最後の行 %d に色を付けない", tt.name, tt.next-1)
		}
	}
}

// indentLead は、行の頭の字下げと引用の記号（空白とタブ文字と >）のバイト数である。
func indentLead(line []byte) int {
	return len(line) - len(strings.TrimLeft(string(line), " \t>"))
}

// checkIndentRanges は、描画の結果の隠す範囲とインラインの色が、行の中に収まり、文字の境目を指し、行の頭の字下げと引用の記号に掛からないことを確かめる。
// 引用の色（行の頭から付ける）は除く。
func checkIndentRanges(t *testing.T, d *document, r *renderer, out output, label string) {
	t.Helper()
	inLine := func(row, col int) bool {
		line := d.line(row)
		return col <= len(line) && (col == len(line) || utf8.RuneStart(line[col]))
	}
	for _, c := range out.conceals {
		row := c.Range.Start.Line
		if c.Range.End.Line != row || !inLine(row, c.Range.Start.Byte) || !inLine(row, c.Range.End.Byte) ||
			c.Range.Start.Byte < indentLead(d.line(row)) {
			t.Fatalf("%s: 隠す範囲 %+v が、行 %q の中に収まらないか、字下げに掛かる", label, c.Range, d.line(row))
		}
	}
	for _, c := range out.decs {
		if painted(c, r.cfg.colors[colorQuote]) {
			continue
		}
		s, e := c.Range.Start, c.Range.End
		if !inLine(s.Line, s.Byte) || (e.Line < d.lineCount() && !inLine(e.Line, e.Byte)) {
			t.Fatalf("%s: 色 %+v が行の中に収まらない", label, c.Range)
		}
		for row := s.Line; row <= e.Line && row < d.lineCount(); row++ {
			from, to := 0, d.lineLen(row)
			if row == s.Line {
				from = s.Byte
			}
			if row == e.Line {
				to = e.Byte
			}
			if from < to && from < indentLead(d.line(row)) {
				t.Fatalf("%s: 色 %+v が、%d 行目 %q の字下げに掛かる", label, c.Range, row, d.line(row))
			}
		}
	}
}

// indentWords は、無作為な段落の行の中身に並べる語である。行をまたぐコードの範囲と強調ができるように、組にならない記号を含める。
var indentWords = []string{"`コード`", "`", "``", "~~打消~~", "*斜体*", "**強調**", "\\*", "*", "_", "あ", "a", "[リンク](http://x)", " ", " "}

// indentParagraph は、無作為な箇条書きと引用の段落を n 行作る。続きの行の頭には、項目の中身の字下げより浅いものと深いもの（4 列未満の差）を混ぜる。
// 行の中身は全角の文字か、1 つの ` と全角の文字で始め、コードブロックと見出しにしない。` で始まる続きの行は、前の行から続くコードの範囲を
// 字下げのすぐ後ろで閉じる（PR #539 のレビューの例 "-  項目 ` 前の行\n  `コード` の後ろ"）。閉じの前の字下げの空白を隠す誤りを通る。
// ` の後ろを全角の文字にするのは、``` の囲みのあるコードブロックにしないためである。
func indentParagraph(rng *rand.Rand, n int) string {
	kinds := []struct{ first, cont string }{
		{"- ", "  "}, {"-  ", "  "}, {"10) ", "    "}, {"- a\n  - ", "    "}, {"> ", "> "}, {"> - ", ">   "}, {"> > ", "> > "},
	}
	k := kinds[rng.IntN(len(kinds))]
	lines := make([]string, n)
	for i := range lines {
		p := k.cont
		switch {
		case i == 0:
			p = k.first
		case rng.IntN(4) == 0:
			p = strings.TrimRight(p, " ") + strings.Repeat(" ", rng.IntN(4))
		}
		var b strings.Builder
		b.WriteString(p)
		if i > 0 && rng.IntN(3) == 0 {
			b.WriteString("`")
		}
		b.WriteString("あ")
		for range 1 + rng.IntN(8) {
			b.WriteString(indentWords[rng.IntN(len(indentWords))])
			if rng.IntN(2) == 0 {
				b.WriteString(" ")
			}
		}
		lines[i] = b.String()
	}
	return strings.Join(lines, "\n")
}

// TestRenderIndentRandom は、無作為な箇条書きと引用の段落（入れ子、全角の文字、行をまたぐコードの範囲と強調を含む）で、隠す範囲と色が
// 行の中に収まり、字下げと引用の記号に掛からないことを確かめる（#538）。段落の全体を解析する経路と、長い段落を区切りで切る経路の両方を見る。
//
// req: FR-364, FR-378
func TestRenderIndentRandom(t *testing.T) {
	rng := rand.New(rand.NewPCG(538, 1)) //nolint:gosec // 再現できる無作為な文字列を作るためで、暗号の用途ではない
	for i := range 1500 {
		d := newTestDocument(t, indentParagraph(rng, 2+rng.IntN(8)))
		r := concealRenderer(t, defaultConfig(true))
		out := r.render(d, wideView(100))
		checkIndentRanges(t, d, r, out, fmt.Sprintf("短い段落 %d", i))
		checkBoundaries(t, d, out, fmt.Sprintf("短い段落 %d", i))
	}
	cut := 0
	for i := range 20 {
		text := indentParagraph(rng, 2*chunkLines+rng.IntN(2*chunkLines))
		if len(text) <= longInlineBytes {
			t.Fatalf("長い段落が %d バイト", len(text))
		}
		d := newTestDocument(t, text)
		r := concealRenderer(t, defaultConfig(true))
		checkIndentRanges(t, d, r, r.render(d, wideView(100)), fmt.Sprintf("長い段落 %d の全体", i))
		for _, from := range []int{0, chunkLines - 30, chunkLines + 70} {
			r := concealRenderer(t, defaultConfig(true))
			checkIndentRanges(t, d, r, r.render(d, rangeView(from, from+120)), fmt.Sprintf("長い段落 %d の [%d,%d)", i, from, from+120))
			for k := range r.inl.used {
				if len(k) < len(text)/2 {
					cut++
					break
				}
			}
		}
	}
	if cut == 0 {
		t.Error("長い段落を区切りで切らなかった")
	}
}

// paragraphLines は、line(i) の行を、空行を挟まずに n 行つないだ段落を返す。
func paragraphLines(n int, line func(i int) string) string {
	lines := make([]string, n)
	for i := range lines {
		lines[i] = line(i)
	}
	return strings.Join(lines, "\n")
}

// rowsOf は、描画の結果のうち、[from, to) の行に掛かる色と仮想テキストと隠す範囲を返す。
func rowsOf(o output, from, to int) output {
	var p output
	for _, x := range o.decs {
		if x.Range.End.Line >= from && x.Range.Start.Line < to {
			p.decs = append(p.decs, x)
		}
	}
	for _, x := range o.virts {
		if x.Position.Line >= from && x.Position.Line < to {
			p.virts = append(p.virts, x)
		}
	}
	for _, x := range o.conceals {
		if x.Range.Start.Line >= from && x.Range.Start.Line < to {
			p.conceals = append(p.conceals, x)
		}
	}
	return p
}

// rangeView は、[from, to) の行を描く、幅 100 の窓の条件である。
func rangeView(from, to int) view {
	v := wideView(100)
	v.from, v.to = from, to
	return v
}

// TestRenderLongParagraph は、longInlineBytes を超える長い段落（1 つの inline ノード）を、段落の頭から chunkLines 行ごとの区切りのうち、
// 描く範囲に掛かる区切りの組だけでインラインの解析をして描くことを確かめる（#535）。
// 強調とコードが行ごとに閉じた段落では、描く範囲の行の色、隠す範囲、アイコンは、段落の全体を解析したもの（範囲を文書の全体にした描画）と同じで、
// 色は描く範囲の行にだけ付ける。段落の全体を解析すると、色が段落の全体に付いて落ちる。
// 区切りの境目をまたぐコードの範囲があっても、その途中では切らない。切ると描く範囲のコードの組がずれて落ちる。
//
// req: FR-360, FR-364, FR-378
func TestRenderLongParagraph(t *testing.T) {
	// 描く範囲 [from, to) は、区切り [2*chunkLines, 3*chunkLines) の中にある。区切りの中の描く範囲の外の行にも色を付けない。
	const from, to = 2*chunkLines + 10, 3*chunkLines - 10
	text := paragraphLines(3000, func(i int) string {
		switch i {
		case 2*chunkLines - 1:
			// 区切りの境目をまたぐコードの範囲。切ると、後ろのコードの組が段落の終わりまでずれる（cutLines）。
			return "行をまたぐ `コードが"
		case 2 * chunkLines:
			return "続く` の後ろ"
		}
		return fmt.Sprintf("[issue %d](https://example.com/%d) の説明 **強調%d** と `c%d`", i, i, i, i)
	})
	d := newTestDocument(t, text)
	r := concealRenderer(t, defaultConfig(true))
	got := r.render(d, rangeView(from, to))
	want := rowsOf(concealRenderer(t, defaultConfig(true)).render(d, wideView(100)), from, to)
	if len(got.decs) == 0 || len(got.virts) == 0 || len(got.conceals) == 0 {
		t.Fatalf("描く範囲に色 %d、アイコン %d、隠す範囲 %d, want どれも 1 つ以上", len(got.decs), len(got.virts), len(got.conceals))
	}
	if g := rowsOf(got, from, to); !reflect.DeepEqual(g, want) {
		t.Errorf("描く範囲の描画が、段落の全体を解析したものと違う（色 %d/%d、アイコン %d/%d、隠す範囲 %d/%d）",
			len(g.decs), len(want.decs), len(g.virts), len(want.virts), len(g.conceals), len(want.conceals))
	}
	for _, x := range got.decs {
		if x.Range.End.Line < from || x.Range.Start.Line >= to {
			t.Fatalf("描く範囲の外の %d〜%d 行目に色を付けた", x.Range.Start.Line, x.Range.End.Line)
		}
	}
	// 段落の中を編集しても、描く範囲の区切りだけを解析し直して同じに描く。
	at := ext.Position{Line: from + 100, Byte: 0}
	if err := d.applyEdits([]ext.Edit{{Range: ext.Range{Start: at, End: at}, Text: "x"}}); err != nil {
		t.Fatal(err)
	}
	d.parse()
	g := rowsOf(r.render(d, rangeView(from, to)), from, to)
	if w := rowsOf(concealRenderer(t, defaultConfig(true)).render(d, wideView(100)), from, to); !reflect.DeepEqual(g, w) {
		t.Errorf("編集の後の描く範囲の描画が、段落の全体を解析したものと違う")
	}
}

// TestRenderLongParagraphChunks は、組にならない区切りが繰り返す長い段落（PR #537 のレビューの入力）で、描く範囲を 1 行ずつずらしても、
// 同じ区切りの組の中では、見えている行の色と隠す範囲が変わらないことを確かめる。描く範囲から直に切る行を決めると、1 行ずらすだけで、
// 見えている行の隠す * が入れ替わった（[380,620) と [381,621)）。
// この段落では、切った区切りの解析は段落の全体の解析と違いうる（render.go の inline の「長い段落」）ので、全体の解析とは比べない。
//
// req: FR-360, FR-378
func TestRenderLongParagraphChunks(t *testing.T) {
	text := paragraphLines(1000, func(i int) string { return fmt.Sprintf("ファイル *.go と %d", i) })
	d := newTestDocument(t, text)
	r := concealRenderer(t, defaultConfig(true))
	// 描く範囲 [from, from+240) は、from が [chunkLines, 2*chunkLines-40] の間、区切り [chunkLines, 3*chunkLines) の組に掛かる。
	// 見る行 [2*chunkLines, 2*chunkLines+40) は、どの from でも描く範囲に入る。
	const seeFrom, seeTo = 2 * chunkLines, 2*chunkLines + 40
	base := rowsOf(r.render(d, rangeView(chunkLines, chunkLines+240)), seeFrom, seeTo)
	if len(base.conceals) == 0 {
		t.Fatal("見る行に隠す範囲が無い")
	}
	for from := chunkLines + 1; from <= 2*chunkLines-40; from++ {
		if got := rowsOf(r.render(d, rangeView(from, from+240)), seeFrom, seeTo); !reflect.DeepEqual(got, base) {
			t.Fatalf("描く範囲 [%d,%d) の見る行の描画が、[%d,%d) と違う（隠す範囲 %d/%d）",
				from, from+240, chunkLines, chunkLines+240, len(got.conceals), len(base.conceals))
		}
	}
}

// TestRenderParagraphThreshold は、longInlineBytes ちょうどの段落は切らずに全体を解析し、1 バイト上の段落は区切りで切ることを確かめる。
// 解析したテキスト（インライン用の文法の結果を覚えた鍵）の長さで見る。
func TestRenderParagraphThreshold(t *testing.T) {
	for _, c := range []struct {
		size int
		cut  bool
	}{{longInlineBytes, false}, {longInlineBytes + 1, true}} {
		// 1 行 9 バイト（改行を含む）の行を並べ、最後の行で大きさを合わせる。200 行の区切りを超える行の数にする。
		lines := (c.size - 1) / 9
		text := strings.Repeat("abcd *ef\n", lines)
		text += strings.Repeat("x", c.size-len(text))
		if len(text) != c.size || lines <= chunkLines {
			t.Fatalf("段落の大きさ %d、行の数 %d", len(text), lines)
		}
		d := newTestDocument(t, text)
		r := concealRenderer(t, defaultConfig(true))
		r.render(d, rangeView(chunkLines+10, chunkLines+50))
		longest := 0
		for k := range r.inl.used {
			longest = max(longest, len(k))
		}
		if got := longest < c.size; got != c.cut {
			t.Errorf("%d バイトの段落: 解析したテキストの最長 %d バイト, want 切る = %v", c.size, longest, c.cut)
		}
	}
}

// TestRenderSmallParagraph は、longInlineBytes 以下の段落は切らずに全体を解析することを確かめる。
// 組にならない区切りが繰り返す段落でも、描く範囲の行の描画は、段落の全体を解析したものと同じになる。
//
// req: FR-360, FR-378
func TestRenderSmallParagraph(t *testing.T) {
	text := paragraphLines(chunkLines+50, func(i int) string { return fmt.Sprintf("*.go %d", i) })
	if len(text) > longInlineBytes {
		t.Fatalf("段落が %d バイトで、longInlineBytes（%d）を超える", len(text), longInlineBytes)
	}
	d := newTestDocument(t, text)
	want := concealRenderer(t, defaultConfig(true)).render(d, wideView(100))
	for _, from := range []int{0, 1, chunkLines - 10, chunkLines, chunkLines + 1} {
		to := from + 40
		got := rowsOf(concealRenderer(t, defaultConfig(true)).render(d, rangeView(from, to)), from, to)
		if w := rowsOf(want, from, to); !reflect.DeepEqual(got, w) {
			t.Errorf("描く範囲 [%d,%d) の描画が、段落の全体を解析したものと違う（隠す範囲 %d/%d）", from, to, len(got.conceals), len(w.conceals))
		}
	}
}

// codeOn は、描画の結果のコードの色（背景と文字）のうち、row 行目から始まるものの始まりのバイト位置を返す。無ければ -1 である。
func codeOn(r *renderer, out output, row int) int {
	for _, c := range out.decs {
		if c.Range.Start.Line == row && (painted(c, r.cfg.colors[colorCode]) || painted(c, r.cfg.colors[colorCodeText])) {
			return c.Range.Start.Byte
		}
	}
	return -1
}

// TestRenderCodeBlockShallowLine は、コードブロックの中身の行の字下げが、ノードの始まりの列より浅いとき、コードの色を文字の境目から
// 付けることを確かめる（#540）。直す前は、ノードの始まりの列のバイト位置（全角の文字の途中）から付けた。
//
// req: FR-359
func TestRenderCodeBlockShallowLine(t *testing.T) {
	for _, tt := range []struct {
		name, text string
		// row は中身の行、want はその行のコードの色の始まり（-1 は色を付けないこと）である。
		row, want int
	}{
		// PR #539 のレビューの入力。囲みは列 1 から始まる、箇条書きの外のコードブロックになる。直す前は {2 1} から付けた。
		{"字下げの無い中身の行", "- a\n ```\nあい\n ```", 2, 0},
		{"閉じない囲み", "- a\n ```\nあい", 2, 0},
		{"引用の記号の後ろの空白を省いた行", "> ```\n>あい\n> ```", 1, 1},
		{"入れ子の引用", "> > ```\n> >あい\n> > ```", 1, 3},
		// 列が文字の境目を指す行は、render-markdown.nvim と同じく列から付ける。
		{"列が境目を指す行", "- a\n ```\nxあい\n ```", 2, 1},
		{"列より深い行", "- a\n ```\n  あい\n ```", 2, 1},
		// issue の入力。箇条書きの中の囲みは、字下げの無い行で箇条書きと一緒に終わり、その行は段落になる（CommonMark と同じ）。
		{"箇条書きの中の囲みの後ろの字下げの無い行", "- a\n  ```\nあい", 2, -1},
	} {
		d := newTestDocument(t, tt.text)
		r := concealRenderer(t, defaultConfig(true))
		out := r.render(d, wideView(100))
		if got := codeOn(r, out, tt.row); got != tt.want {
			t.Errorf("%s: %d 行目 %q のコードの色の始まり = %d, want %d", tt.name, tt.row, d.line(tt.row), got, tt.want)
		}
		checkBoundaries(t, d, out, tt.name)
	}
}

// checkBoundaries は、描画の結果の色の範囲と隠す範囲の端と、仮想テキストの位置が、行の中に収まり、文字の境目を指すことを確かめる。
// 範囲の終わりは、最後の行の次の行の頭でもよい。
func checkBoundaries(t *testing.T, d *document, out output, label string) {
	t.Helper()
	at := func(p ext.Position) bool {
		if p.Line == d.lineCount() {
			return p.Byte == 0
		}
		if p.Line < 0 || p.Line > d.lineCount() || p.Byte < 0 {
			return false
		}
		line := d.line(p.Line)
		return p.Byte <= len(line) && (p.Byte == len(line) || utf8.RuneStart(line[p.Byte]))
	}
	for _, c := range out.decs {
		if !at(c.Range.Start) || !at(c.Range.End) {
			t.Fatalf("%s: 色 %+v が、行の中に収まらないか、文字の途中を指す（%q）", label, c.Range, d.src)
		}
	}
	for _, c := range out.conceals {
		if !at(c.Range.Start) || !at(c.Range.End) {
			t.Fatalf("%s: 隠す範囲 %+v が、行の中に収まらないか、文字の途中を指す（%q）", label, c.Range, d.src)
		}
	}
	for _, v := range out.virts {
		if v.Position.Line >= d.lineCount() || !at(v.Position) {
			t.Fatalf("%s: 仮想テキストの位置 %+v が、行の中に収まらないか、文字の途中を指す（%q）", label, v.Position, d.src)
		}
	}
}

// codeBlockDocument は、箇条書きと引用の中のコードブロック（囲みのあるもの、字下げのもの、閉じないもの）を含む無作為な文書を作る。
// 中身の行の頭には、入れ物の続きの字下げのほか、それより浅いもの、深いもの、タブ文字、空白を省いた > を混ぜ、中身を全角の文字や記号で始める。
func codeBlockDocument(rng *rand.Rand) string {
	kinds := []struct{ first, cont string }{
		{"", ""},
		{"- ", "  "},
		{"-  ", "   "},
		{"10) ", "    "},
		{"- a\n  - ", "    "},
		{"> ", "> "},
		{"> - ", ">   "},
		{"> > ", "> > "},
		{"\t- ", "\t  "},
		{"- ", "\t"},
	}
	pads := []string{"", " ", "  ", "   ", "\t"}
	fences := []string{"```", "````", "~~~", "```go", "    ", "\t"}
	words := []string{"あ", "い", "a", "x", "`コード`", "**強調**", "> ", ">", "- ", "```", " ", "\t", "[リンク](http://x)"}
	text := func() string {
		var b strings.Builder
		for range 1 + rng.IntN(4) {
			b.WriteString(words[rng.IntN(len(words))])
		}
		return b.String()
	}
	lead := func(k struct{ first, cont string }) string {
		switch rng.IntN(6) {
		case 0:
			return ""
		case 1:
			return strings.TrimRight(k.cont, " \t") + pads[rng.IntN(len(pads))]
		case 2:
			return strings.ReplaceAll(k.cont, "> ", ">")
		case 3:
			return k.cont + pads[rng.IntN(len(pads))]
		}
		return k.cont
	}
	var lines []string
	for range 1 + rng.IntN(3) {
		k := kinds[rng.IntN(len(kinds))]
		if rng.IntN(2) == 0 {
			lines = append(lines, k.first+text())
			k.first = lead(k)
		}
		fence := fences[rng.IntN(len(fences))]
		lines = append(lines, k.first+pads[rng.IntN(len(pads))]+fence+text())
		for range 1 + rng.IntN(4) {
			lines = append(lines, lead(k)+text())
		}
		if rng.IntN(3) > 0 && strings.Trim(fence, " \t") != "" {
			lines = append(lines, lead(k)+pads[rng.IntN(len(pads))]+strings.TrimRight(fence, "go"))
		}
		if rng.IntN(2) == 0 {
			lines = append(lines, "")
		}
	}
	return strings.Join(lines, "\n")
}

// TestRenderCodeBlockRandom は、箇条書きと引用の中のコードブロックを含む無作為な文書で、色の範囲と隠す範囲の端と仮想テキストの位置が、
// 行の中に収まり、文字の境目を指すことを確かめる（#540）。直す前は、中身の行の字下げがノードの始まりの列より浅い文書で、コードの色が
// 全角の文字の途中から始まった。
//
// req: FR-359, FR-378
func TestRenderCodeBlockRandom(t *testing.T) {
	rng := rand.New(rand.NewPCG(540, 1)) //nolint:gosec // 再現できる無作為な文字列を作るためで、暗号の用途ではない
	shallow, docs := 0, 0
	for i := range 3000 {
		d := newTestDocument(t, codeBlockDocument(rng))
		r := concealRenderer(t, defaultConfig(true))
		out := r.render(d, wideView(100))
		checkBoundaries(t, d, out, fmt.Sprintf("文書 %d", i))
		if n := midCodeRows(d, d.tree.RootNode()); n > 0 {
			shallow += n
			docs++
		}
	}
	t.Logf("ノードの始まりの列が中身の行の文字の途中を指す行: %d 行（%d 文書）", shallow, docs)
	// 直す前の誤りの形（ノードの始まりの列が中身の行の文字の途中を指す行）を通ったことを確かめる。
	if shallow == 0 {
		t.Error("ノードの始まりの列が中身の行の文字の途中を指す文書を作らなかった")
	}
}

// midCodeRows は、n の下のコードブロックのうち、ノードの始まりの列が中身の行の文字の途中を指す行の数を返す。
func midCodeRows(d *document, n *sitter.Node) int {
	count := 0
	if k := n.Kind(); k == "fenced_code_block" || k == "indented_code_block" {
		first, last := codeRows(n, d.src)
		col := int(n.StartPosition().Column)
		for row := first; row <= last && row < d.lineCount(); row++ {
			if line := d.line(row); col < len(line) && !utf8.RuneStart(line[col]) {
				count++
			}
		}
	}
	for i := range n.NamedChildCount() {
		count += midCodeRows(d, n.NamedChild(i))
	}
	return count
}
