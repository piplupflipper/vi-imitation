package main

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// sample は、要素をひととおり含む Markdown である。日本語（全角の文字）を見出し、箇条書き、テーブルに置く。
const sample = "# 見出し 1 Heading\n" +
	"\n" +
	"## 見出し 2\n" +
	"\n" +
	"### 見出し 3\n" +
	"\n" +
	"本文の段落。**太字** と *斜体* と ~~打ち消し~~ と `code` と [リンク](https://example.com) がある。\n" +
	"\n" +
	"- 箇条書き 1\n" +
	"  - 入れ子 2\n" +
	"    - 入れ子 3\n" +
	"      - 入れ子 4\n" +
	"        - 入れ子 5\n" +
	"* 星\n" +
	"+ 足す\n" +
	"\n" +
	"1. 番号 1\n" +
	"2. 番号 2\n" +
	"\n" +
	"- [ ] 未完了のタスク\n" +
	"- [x] 完了したタスク\n" +
	"\n" +
	"```go\n" +
	"func main() {}\n" +
	"```\n" +
	"\n" +
	"> 引用の行\n" +
	"> 2 行目\n" +
	">> 入れ子の引用\n" +
	"\n" +
	"---\n" +
	"\n" +
	"| 名前 | 値 | 説明 |\n" +
	"|:-----|---:|:----:|\n" +
	"| あ | 1 | 全角の説明 |\n" +
	"| bb | 22 | x |\n" +
	"\n" +
	"最後の行。"

// newTestRenderer は、cfg で描く renderer を作る。
func newTestRenderer(t testing.TB, cfg *config) *renderer {
	t.Helper()
	r := &renderer{cfg: cfg, inl: newInlineParser(newParser(testGrammars(t).inline))}
	t.Cleanup(r.inl.close)
	return r
}

// newTestDocument は、text を解析した文書を作る。
func newTestDocument(t testing.TB, text string) *document {
	t.Helper()
	d := newDocument(newParser(testGrammars(t).block), text)
	t.Cleanup(d.close)
	return d
}

// wideView は、文書の全体を、幅 fill の窓で描く条件である。
func wideView(fill int) view {
	return view{from: 0, to: 1 << 30, fill: fill, minColumns: fill}
}

// screen は、本体が仮想テキストを本文に重ねて描いた結果の文字列を、行ごとに返す（色は見ない）。
// 本体の描き方（internal/ui の virtual.go）のうち、この拡張機能が使う形だけを写す。
//
//   - inline: 位置の文字の前に差し込む。同じ位置の inline は一覧の順に並べる
//   - overlay: 位置の文字（その位置の inline の後ろ）の列から、本文を右へずらさずに重ねる。行末より右にもはみ出して描き、width 列で切る
//   - 全角の文字の半分だけを覆ったら、残りの半分は空白にする
//   - 隠す範囲（conceal/set）の文字は描かない。範囲の中の位置の inline は、範囲の後ろの最初の見える文字の前に出る
func screen(t testing.TB, d *document, out output, width int) []string {
	t.Helper()
	lines := make([]string, d.lineCount())
	for row := range d.lineCount() {
		text := string(d.line(row))
		hidden := map[int]bool{}
		for _, c := range out.conceals {
			if c.Range.Start.Line != row || c.Range.End.Line != row {
				if c.Range.Start.Line == row || c.Range.End.Line == row {
					t.Fatalf("行 %d の隠す範囲が 2 行にまたがる: %+v", row, c)
				}
				continue
			}
			if c.Range.End.Byte > len(text) {
				t.Fatalf("行 %d の隠す範囲が行末より後ろ: %+v", row, c)
			}
			for b := c.Range.Start.Byte; b < c.Range.End.Byte; b++ {
				hidden[b] = true
			}
		}
		var inl, ovl []ext.VirtualText
		for _, v := range out.virts {
			if v.Position.Line != row {
				continue
			}
			switch v.Placement {
			case ext.VirtualTextInline:
				inl = append(inl, v)
			case ext.VirtualTextOverlay:
				ovl = append(ovl, v)
			case ext.VirtualTextEOL:
				t.Fatalf("eol の仮想テキストは使わない: %+v", v)
			}
		}
		slices.SortStableFunc(inl, func(a, b ext.VirtualText) int { return a.Position.Byte - b.Position.Byte })
		// cells は、1 列ずつのセルの文字である。全角の文字は、左のセルに文字を、右のセルに "" を置く。
		var cells []string
		// colAt は、本文のバイト位置の文字の列である（その位置の inline の後ろ）。
		colAt := map[int]int{}
		put := func(s string) {
			for _, r := range s {
				c := string(r)
				cells = append(cells, c)
				if ui.StringWidth(c, ui.DefaultTabStop) == 2 {
					cells = append(cells, "")
				}
			}
		}
		vi := 0
		for off := 0; ; {
			for vi < len(inl) && inl[vi].Position.Byte <= off {
				put(inl[vi].Chunks[0].Text)
				vi++
			}
			colAt[off] = len(cells)
			if off >= len(text) {
				break
			}
			_, size := utf8.DecodeRuneInString(text[off:])
			if !hidden[off] {
				put(text[off : off+size])
			}
			off += size
		}
		for _, v := range ovl {
			col, ok := colAt[v.Position.Byte]
			if !ok {
				t.Fatalf("行 %d の overlay の位置 %d が文字の境目でない", row, v.Position.Byte)
			}
			for _, r := range v.Chunks[0].Text {
				c := string(r)
				w := ui.StringWidth(c, ui.DefaultTabStop)
				if col+w > width {
					break
				}
				for len(cells) < col+w {
					cells = append(cells, " ")
				}
				// 覆う列に掛かる全角の文字の残りの半分を空白にする。
				if cells[col] == "" && col > 0 {
					cells[col-1] = " "
				}
				if end := col + w; end < len(cells) && cells[end] == "" {
					cells[end] = " "
				}
				cells[col] = c
				if w == 2 {
					cells[col+1] = ""
				}
				col += w
			}
		}
		lines[row] = strings.TrimRight(strings.Join(cells, ""), " ")
	}
	return lines
}

// TestRenderSample は、要素をひととおり含む文書を描いた画面が、render-markdown.nvim の既定で描いた画面
// （2026-12-03 にオーナーの nvim を tmux で動かして capture-pane で読んだもの）と同じになることを確かめる。
// 描くのは、範囲を隠せない本体（拡張機能 API 0.31.0 より前。renderer.concealing が偽）のときの画面である。隠せるときは TestRenderConceal。
// nvim と違えた所（記号を隠さないことによる違い）は、行の横に書く。
//
// req: FR-359, FR-363
func TestRenderSample(t *testing.T) {
	d := newTestDocument(t, sample)
	r := newTestRenderer(t, defaultConfig())
	got := screen(t, d, r.render(d, wideView(40)), 40)
	want := []string{
		"󰲡 見出し 1 Heading",
		"",
		" 󰲣 見出し 2",
		"",
		"  󰲥 見出し 3",
		"",
		// nvim は記号と URL を隠す（段階 2）。
		"本文の段落。**太字** と *斜体* と ~~打ち消し~~ と `code` と [リンク](https://example.com) がある。",
		"",
		"● 箇条書き 1",
		"  ○ 入れ子 2",
		"    ◆ 入れ子 3",
		"      ◇ 入れ子 4",
		"        ● 入れ子 5",
		"● 星",
		"● 足す",
		"",
		"1. 番号 1",
		"2. 番号 2",
		"",
		// nvim は - と [ ] の後ろの空白を隠すので、本文はアイコンの 2 列後ろから始まる。
		"󰄱     未完了のタスク",
		"󰱒     完了したタスク",
		"",
		// nvim はアイコンを付け、閉じの行を隠す。
		"go",
		"func main() {}",
		"",
		"",
		"▋ 引用の行",
		"▋ 2 行目",
		"▋▋ 入れ子の引用",
		"",
		strings.Repeat("─", 40),
		"┌──────┬────┬────────────┐",
		"│ 名前 │ 値 │    説明    │",
		"├━─────┼───━┼━──────────━┤",
		"│ あ   │  1 │ 全角の説明 │",
		"│ bb   │ 22 │     x      │",
		"└──────┴────┴────────────┘",
		"最後の行。",
	}
	if !slices.Equal(got, want) {
		t.Errorf("画面が違う:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// TestRenderLastLine は、改行で終わらない最後の行の要素を描くことを確かめる（document の doc の「末尾の改行」。
// 改行を足さずに解析すると、"# a" だけの全文が誤りの木になった）。
//
// req: FR-359
func TestRenderLastLine(t *testing.T) {
	for text, want := range map[string]string{
		"# a":           "󰲡 a",
		"x\n\n- a":      "● a",
		"x\n\n---":      strings.Repeat("─", 10),
		"x\n\n> a":      "▋ a",
		"x\n\n- [ ] a":  "󰄱     a",
		"x\n\n```\na\n": "",
	} {
		d := newTestDocument(t, text)
		r := newTestRenderer(t, defaultConfig())
		got := screen(t, d, r.render(d, wideView(10)), 10)
		if got[len(got)-1] != want {
			t.Errorf("%q の最後の行 = %q, want %q", text, got[len(got)-1], want)
		}
	}
}

// TestRenderEdges は、PR #527 のレビューで nvim と違った形を確かめる。
//
//   - 直後に本文が続くテーブルは、本文の行を除いて描き、本文はそのまま見せる
//   - 空行 1 つを挟んで並ぶ 2 つのテーブルは、間の空行に前のテーブルの下の罫線を描く
//   - 先頭の front matter の --- の 2 行を罫線にする
//
// req: FR-359, FR-363
func TestRenderEdges(t *testing.T) {
	for _, tt := range []struct {
		text string
		want []string
	}{
		{
			"| a | b |\n|---|---|\n| 1 | 2 |\n本文が直後に続く",
			[]string{"│ a │ b │", "├───┼───┤", "│ 1 │ 2 │", "本文が直後に続く"},
		},
		{
			"| a |\n|---|\n| 1 |\n\n| b |\n|---|\n| 2 |",
			[]string{"│ a │", "├───┤", "│ 1 │", "└───┘", "│ b │", "├───┤", "│ 2 │"},
		},
		{
			"---\ntitle: x\n---\n\n本文",
			[]string{strings.Repeat("─", 10), "title: x", strings.Repeat("─", 10), "", "本文"},
		},
	} {
		d := newTestDocument(t, tt.text)
		r := newTestRenderer(t, defaultConfig())
		if got := screen(t, d, r.render(d, wideView(10)), 10); !slices.Equal(got, tt.want) {
			t.Errorf("%q の画面:\n%s\nwant:\n%s", tt.text, strings.Join(got, "\n"), strings.Join(tt.want, "\n"))
		}
	}
}

// TestRenderHeadingTab は、# の後ろがタブ文字の見出しで、アイコンを本文の直前に置くことを確かめる。
// 覆う幅は、本体のタブ文字の幅（tab.width）で数えた、# から本文の前までの列である。
//
// req: FR-359
func TestRenderHeadingTab(t *testing.T) {
	d := newTestDocument(t, "#\tタブ")
	r := newTestRenderer(t, defaultConfig())
	for _, tab := range []int{4, 8} {
		r.tab = tab
		out := r.render(d, wideView(40))
		if len(out.virts) == 0 || out.virts[0].Placement != ext.VirtualTextOverlay {
			t.Fatalf("tab %d: アイコンが無い: %+v", tab, out.virts)
		}
		want := strings.Repeat(" ", tab-2) + "󰲡 "
		if got := out.virts[0].Chunks[0].Text; got != want {
			t.Errorf("tab %d: アイコン = %q, want %q", tab, got, want)
		}
	}
}

// TestRenderOverlayWidth は、重ねる仮想テキストが、重ねる本文の文字の幅を超えないことを確かめる
// （本体に文字を隠す仕組みが無いので、超えると本文が欠ける）。行末から右を塗る空白と、水平線と、テーブルの上と下の罫線は、本文の外に描くので除く。
//
// req: FR-359
func TestRenderOverlayWidth(t *testing.T) {
	d := newTestDocument(t, sample)
	r := newTestRenderer(t, defaultConfig())
	out := r.render(d, wideView(40))
	for _, v := range out.virts {
		if v.Placement != ext.VirtualTextOverlay {
			continue
		}
		line := string(d.line(v.Position.Line))
		text := v.Chunks[0].Text
		if v.Position.Byte == len(line) || strings.TrimSpace(line) == "" || strings.HasPrefix(text, "─") {
			continue
		}
		rest := ui.StringWidth(line[v.Position.Byte:], ui.DefaultTabStop)
		// 見出しの # 1 つは、後ろの空白と合わせてアイコンの 2 列を覆う。
		if w := ui.StringWidth(text, ui.DefaultTabStop); w > rest {
			t.Errorf("行 %d のバイト %d の %q（幅 %d）が、本文の残り（幅 %d）を超える", v.Position.Line, v.Position.Byte, text, w, rest)
		}
	}
}

// TestRenderColors は、要素ごとの色の範囲を確かめる。
//
// req: FR-359, FR-364
func TestRenderColors(t *testing.T) {
	d := newTestDocument(t, sample)
	cfg := defaultConfig()
	r := newTestRenderer(t, cfg)
	out := r.render(d, wideView(40))
	colorAt := func(token string) []*ext.TextAttr {
		t.Helper()
		off := strings.Index(sample, token)
		if off < 0 {
			t.Fatalf("%q が無い", token)
		}
		var got []*ext.TextAttr
		for _, dec := range out.decs {
			s, err := d.offset(dec.Range.Start)
			if err != nil {
				t.Fatal(err)
			}
			e, err := d.offset(dec.Range.End)
			if err != nil {
				t.Fatal(err)
			}
			if s <= off && off+len(token) <= e {
				got = append(got, dec.Attr)
			}
		}
		return got
	}
	tests := []struct {
		token string
		want  colorName
	}{
		{"見出し 1", colorHeading1},
		{"見出し 2", colorHeading2},
		{"**太字**", colorBold},
		{"*斜体*", colorItalic},
		{"~~打ち消し~~", colorStrikethrough},
		{"`code`", colorCodeInline},
		{"リンク", colorLink},
		{"https://example.com", colorURL},
		{"func main", colorCode},
		{"引用の行", colorQuote},
		{"名前", colorTableHead},
	}
	for _, tt := range tests {
		if got := colorAt(tt.token); !slices.Contains(got, cfg.colors[tt.want]) {
			t.Errorf("%q の色 = %v, want %s（%+v）", tt.token, got, colorNames[tt.want], *cfg.colors[tt.want])
		}
	}
	// 行末から右を塗る空白は、見出しとコードブロックの行にだけ置く。
	fills := map[int]string{}
	for _, v := range out.virts {
		if v.Placement == ext.VirtualTextOverlay && v.Position.Byte == d.lineLen(v.Position.Line) && strings.TrimSpace(v.Chunks[0].Text) == "" && v.Chunks[0].Attr != nil {
			fills[v.Position.Line] = v.Chunks[0].Attr.Bg
		}
	}
	wantFills := map[int]string{0: "#3a4850", 2: "#232830", 4: "#232830", 22: "#1e2132", 23: "#1e2132", 24: "#1e2132"}
	for row, bg := range wantFills {
		if fills[row] != bg {
			t.Errorf("行 %d の行末から右の背景 = %q, want %q", row, fills[row], bg)
		}
	}
	if len(fills) != len(wantFills) {
		t.Errorf("行末から右を塗る行 = %v, want %v", fills, wantFills)
	}
}

// TestRenderRange は、描く行の範囲の外の行に仮想テキストを置かないことと、範囲に掛かる要素は描くことを確かめる。
//
// req: FR-360
func TestRenderRange(t *testing.T) {
	d := newTestDocument(t, sample)
	r := newTestRenderer(t, defaultConfig())
	v := wideView(40)
	v.from, v.to = 23, 25 // コードブロックの本文と閉じの行
	out := r.render(d, v)
	for _, vt := range out.virts {
		if vt.Position.Line < 23 || vt.Position.Line >= 25 {
			t.Errorf("範囲の外の行 %d に仮想テキストがある: %+v", vt.Position.Line, vt)
		}
	}
	if len(out.virts) == 0 || len(out.decs) == 0 {
		t.Errorf("範囲に掛かるコードブロックを描かない: %+v", out)
	}
}

// TestRenderTableTooWide は、窓の本文の列数に収まらないテーブルを素のまま見せることを確かめる。
//
// req: FR-363
func TestRenderTableTooWide(t *testing.T) {
	text := "| 名前 | 値 |\n|---|---|\n| とても長いセルの中身 | 1 |"
	d := newTestDocument(t, text)
	r := newTestRenderer(t, defaultConfig())
	// 描いた幅は、| の 3 列と、セルの幅の最大の 22 列（" とても長いセルの中身 "）と 4 列（" 値 "）で、29 列である。
	for _, tt := range []struct {
		columns int
		drawn   bool
	}{{29, true}, {28, false}, {0, true}} {
		v := wideView(80)
		v.minColumns = tt.columns
		got := screen(t, d, r.render(d, v), 80)
		if drawn := strings.HasPrefix(got[0], "│"); drawn != tt.drawn {
			t.Errorf("列数 %d: 描いた = %v, want %v:\n%s", tt.columns, drawn, tt.drawn, strings.Join(got, "\n"))
		}
	}
}

// TestRenderTableMalformed は、行の頭か終わりに | の無いテーブルと、セルの数がそろわないテーブルを描かないことを確かめる。
//
// req: FR-363
func TestRenderTableMalformed(t *testing.T) {
	for _, text := range []string{
		"a | b\n--|--\n1 | 2",
		"| a | b |\n|---|---|\n| 1 |",
		"| a | b |\n|---|---|\n| 1 | 2 | 3 |",
	} {
		d := newTestDocument(t, text)
		r := newTestRenderer(t, defaultConfig())
		got := screen(t, d, r.render(d, wideView(80)), 80)
		if want := strings.Split(text, "\n"); !slices.Equal(got, want) {
			t.Errorf("%q を描いた:\n%s", text, strings.Join(got, "\n"))
		}
	}
}

// TestRenderSettings は、要素ごとに描かない設定と、記号と色の設定が効くことを確かめる。
//
// req: FR-365
func TestRenderSettings(t *testing.T) {
	cfg, problems := parseSettings([]byte(`{
		"heading": { "icons": ["H "] },
		"bullet": { "enabled": false },
		"checkbox": { "unchecked": "☐", "checked": "☑" },
		"code": { "enabled": false },
		"quote": { "icon": "┃" },
		"dash": { "enabled": false },
		"table": { "enabled": false },
		"emphasis": { "enabled": false },
		"link": { "enabled": false },
		"colors": { "heading1": { "fg": "#ff0000" } }
	}`))
	if len(problems) > 0 {
		t.Fatal(problems)
	}
	d := newTestDocument(t, sample)
	r := newTestRenderer(t, cfg)
	out := r.render(d, wideView(40))
	got := screen(t, d, out, 40)
	for row, want := range map[int]string{
		0:  "H 見出し 1 Heading",
		2:  " H 見出し 2",
		8:  "- 箇条書き 1",
		19: "☐     未完了のタスク",
		22: "```go",
		26: "┃ 引用の行",
		30: "---",
		32: "| 名前 | 値 | 説明 |",
	} {
		if got[row] != want {
			t.Errorf("行 %d = %q, want %q", row, got[row], want)
		}
	}
	for _, dec := range out.decs {
		if a := dec.Attr; a.Bold || a.Italic || a.Underline || a.Bg == "#1e2132" {
			t.Errorf("描かない設定の要素に色がある: %+v %+v", dec.Range, *a)
		}
	}
	if out.decs[0].Attr.Fg != "#ff0000" || out.decs[0].Attr.Bg != "" {
		t.Errorf("heading1 の色 = %+v, want 設定の色だけ", *out.decs[0].Attr)
	}
}

// TestRenderDiff は、見比べの窓に出ているバッファのコードブロックの背景を塗らないことを確かめる。
//
// req: FR-366
func TestRenderDiff(t *testing.T) {
	d := newTestDocument(t, sample)
	r := newTestRenderer(t, defaultConfig())
	v := wideView(40)
	v.diff = true
	out := r.render(d, v)
	for _, dec := range out.decs {
		if dec.Range.Start.Line >= 22 && dec.Range.Start.Line <= 24 && dec.Attr.Bg != "" {
			t.Errorf("コードブロックの行 %d に背景がある: %+v", dec.Range.Start.Line, *dec.Attr)
		}
	}
	for _, vt := range out.virts {
		if vt.Position.Line == 23 {
			t.Errorf("コードブロックの本文の行に仮想テキストがある: %+v", vt)
		}
	}
}

// TestRenderNested は、引用と箇条書きの中の要素（入れ子の引用の中のコードブロック、箇条書きの中のテーブル）を描くことを確かめる。
//
// req: FR-359, FR-363
func TestRenderNested(t *testing.T) {
	text := "> ```sh\n> echo 1\n> ```\n\n- 項目\n\n  | a | b |\n  |---|---|\n  | 1 | 22 |\n"
	d := newTestDocument(t, text)
	r := newTestRenderer(t, defaultConfig())
	got := screen(t, d, r.render(d, wideView(30)), 30)
	want := []string{
		"▋ sh",
		"▋ echo 1",
		"▋",
		"",
		"● 項目",
		"  ┌───┬────┐",
		"  │ a │ b  │",
		"  ├───┼────┤",
		"  │ 1 │ 22 │",
		"  └───┴────┘",
	}
	if !slices.Equal(got, want) {
		t.Errorf("画面が違う:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
