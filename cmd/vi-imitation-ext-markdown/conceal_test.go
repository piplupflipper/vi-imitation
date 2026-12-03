package main

import (
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"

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
	r := concealRenderer(t, defaultConfig())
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
	r := concealRenderer(t, defaultConfig())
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
	r := concealRenderer(t, defaultConfig())
	out := r.render(d, wideView(40))
	// 隠した後の見た目は "󰲡 a 󰖟 b" の 7 列である（# と空白の 2 列、a、空白、アイコンの 2 列、b）。
	var fill string
	for _, v := range out.virts {
		if v.Placement == ext.VirtualTextOverlay && v.Position.Byte == len(text) {
			fill = v.Chunks[0].Text
		}
	}
	if len(fill) != 40-7 {
		t.Errorf("行末から右を塗る空白 = %d 個, want %d", len(fill), 40-7)
	}
	// アイコンは見出しの背景の上に描く。
	for _, v := range out.virts {
		if v.Placement == ext.VirtualTextInline {
			if a := v.Chunks[0].Attr; a == nil || a.Bg != defaultColors[colorHeading1].Bg || a.Fg != defaultColors[colorLink].Fg {
				t.Errorf("見出しの中のアイコンの色 = %+v", a)
			}
		}
	}
}

// TestRenderConcealTable は、記号を含むセル（全角の文字を含む）のテーブルで、列の幅と窓に収まるかを、隠した後の幅で数えることを確かめる。
//
// req: FR-380
func TestRenderConcealTable(t *testing.T) {
	text := "| **名前** | `値` |\n|---|:-:|\n| [長い全角のリンク](https://example.com/x) | ~~1~~ |\n| あ | **22** |"
	d := newTestDocument(t, text)
	r := concealRenderer(t, defaultConfig())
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
		cfg, problems := parseSettings([]byte(tt.settings))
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
	if _, problems := parseSettings([]byte(`{"table": {"conceal": true}}`)); len(problems) == 0 {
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
	r := newTestRenderer(t, defaultConfig())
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

// TestRenderLongParagraph は、空行を挟まない長い段落（1 つの inline ノード）を、描く範囲の周りの行だけでインラインの解析をして描くことを確かめる（#535）。
// 描く範囲の行の色、隠す範囲、アイコンは、段落の全体を解析したもの（範囲を文書の全体にした描画）と同じで、
// 色は描く範囲の上と下の inlineSlack 行より外に付けない。段落の全体を解析すると、色が段落の全体に付いて落ちる。
// 解析に使う行の端をまたぐコードの範囲があっても、その途中では切らない。切ると描く範囲のコードの組がずれて落ちる。
//
// req: FR-360, FR-364, FR-378
func TestRenderLongParagraph(t *testing.T) {
	var b strings.Builder
	const n = 3000
	for i := range n {
		if i > 0 {
			b.WriteString("\n")
		}
		switch i {
		case 1400 - inlineSlack - 1:
			// 解析に使う行の始まりをまたぐコードの範囲。切ると、後ろのコードの組が段落の終わりまでずれる（cutLines）。
			b.WriteString("行をまたぐ `コードが")
		case 1400 - inlineSlack:
			b.WriteString("続く` の後ろ")
		default:
			fmt.Fprintf(&b, "[issue %d](https://example.com/%d) の説明 **強調%d** と `c%d`", i, i, i, i)
		}
	}
	text := b.String()
	d := newTestDocument(t, text)
	full := concealRenderer(t, defaultConfig()).render(d, wideView(100))
	v := wideView(100)
	v.from, v.to = 1400, 1600
	r := concealRenderer(t, defaultConfig())
	got := r.render(d, v)
	in := func(line int) bool { return line >= v.from && line < v.to }
	pick := func(o output) (decs []ext.Decoration, virts []ext.VirtualText, conceals []ext.Conceal) {
		for _, x := range o.decs {
			if in(x.Range.Start.Line) {
				decs = append(decs, x)
			}
		}
		for _, x := range o.virts {
			if in(x.Position.Line) {
				virts = append(virts, x)
			}
		}
		for _, x := range o.conceals {
			if in(x.Range.Start.Line) {
				conceals = append(conceals, x)
			}
		}
		return decs, virts, conceals
	}
	gd, gv, gc := pick(got)
	wd, wv, wc := pick(full)
	if len(gd) == 0 || len(gv) == 0 || len(gc) == 0 {
		t.Fatalf("描く範囲に色 %d、アイコン %d、隠す範囲 %d, want どれも 1 つ以上", len(gd), len(gv), len(gc))
	}
	if !reflect.DeepEqual(gd, wd) || !reflect.DeepEqual(gv, wv) || !reflect.DeepEqual(gc, wc) {
		t.Errorf("描く範囲の描画が、段落の全体を解析したものと違う（色 %d/%d、アイコン %d/%d、隠す範囲 %d/%d）", len(gd), len(wd), len(gv), len(wv), len(gc), len(wc))
	}
	for _, x := range got.decs {
		// 上の端は、またいだコードの範囲の始まりの行まで広がる。
		if l := x.Range.Start.Line; l < v.from-inlineSlack-1 || l >= v.to+inlineSlack {
			t.Fatalf("描く範囲から inlineSlack 行より外の %d 行目に色を付けた", l)
		}
	}
	// 段落の中を編集しても、描く範囲の周りだけを解析し直して同じに描く。
	at := ext.Position{Line: 1500, Byte: 0}
	if err := d.applyEdits([]ext.Edit{{Range: ext.Range{Start: at, End: at}, Text: "x"}}); err != nil {
		t.Fatal(err)
	}
	d.parse()
	gd, gv, gc = pick(r.render(d, v))
	wd, wv, wc = pick(concealRenderer(t, defaultConfig()).render(d, wideView(100)))
	if !reflect.DeepEqual(gd, wd) || !reflect.DeepEqual(gv, wv) || !reflect.DeepEqual(gc, wc) {
		t.Errorf("編集の後の描く範囲の描画が、段落の全体を解析したものと違う")
	}
}
