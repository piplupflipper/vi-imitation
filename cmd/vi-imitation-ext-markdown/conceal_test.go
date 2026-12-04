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
	r := concealRenderer(t, defaultConfig())
	got := r.render(d, rangeView(from, to))
	want := rowsOf(concealRenderer(t, defaultConfig()).render(d, wideView(100)), from, to)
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
	if w := rowsOf(concealRenderer(t, defaultConfig()).render(d, wideView(100)), from, to); !reflect.DeepEqual(g, w) {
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
	r := concealRenderer(t, defaultConfig())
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
		r := concealRenderer(t, defaultConfig())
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
	want := concealRenderer(t, defaultConfig()).render(d, wideView(100))
	for _, from := range []int{0, 1, chunkLines - 10, chunkLines, chunkLines + 1} {
		to := from + 40
		got := rowsOf(concealRenderer(t, defaultConfig()).render(d, rangeView(from, to)), from, to)
		if w := rowsOf(want, from, to); !reflect.DeepEqual(got, w) {
			t.Errorf("描く範囲 [%d,%d) の描画が、段落の全体を解析したものと違う（隠す範囲 %d/%d）", from, to, len(got.conceals), len(w.conceals))
		}
	}
}
