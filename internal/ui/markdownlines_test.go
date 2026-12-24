package ui

import (
	"fmt"
	"math"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/piplupflipper/vi-imitation/docs"
)

// viewText は、整形した行の本文を改行でつないで返す。
func viewText(v *MarkdownView) string {
	out := make([]string, len(v.Lines))
	for i, l := range v.Lines {
		out[i] = l.Text
	}
	return strings.Join(out, "\n")
}

// checkView は、整形した結果 v の、どの文書でも成り立つこと（行の幅、範囲の位置、行の対応）を確かめる。
func checkView(t *testing.T, name, text string, v *MarkdownView, width int) {
	t.Helper()
	for i, l := range v.Lines {
		if w := StringWidth(l.Text, DefaultTabStop); w > max(width, MarkdownMinWidth) {
			t.Errorf("%s: 幅 %d の %d 行目が %d 列ある: %q", name, width, i, w, l.Text)
		}
		if strings.ContainsAny(l.Text, "\t\n") || strings.HasSuffix(l.Text, " ") {
			t.Errorf("%s: %d 行目にタブ文字、改行、行末の空白がある: %q", name, i, l.Text)
		}
		valid := utf8.ValidString(text) // 不正な UTF-8 の文書では、文字の途中かを確かめない
		span := func(start, end int) {
			if start < 0 || start >= end || end > len(l.Text) || valid && (!utf8.RuneStart(l.Text[start]) || end < len(l.Text) && !utf8.RuneStart(l.Text[end])) {
				t.Errorf("%s: %d 行目の範囲 %d〜%d が正しくない: %q", name, i, start, end, l.Text)
			}
		}
		for _, s := range l.Spans {
			span(s.Start, s.End)
			if !strings.HasPrefix(s.Style, "help.") || !IsStyleName(s.Style) {
				t.Errorf("%s: %d 行目の色の名前 %q", name, i, s.Style)
			}
		}
		for k, s := range l.Links {
			span(s.Start, s.End)
			if k > 0 && s.Start < l.Links[k-1].End {
				t.Errorf("%s: %d 行目のリンクが重なる: %+v", name, i, l.Links)
			}
		}
		if i > 0 && l.Source < v.Lines[i-1].Source {
			t.Errorf("%s: %d 行目の元の行が戻る: %d の後に %d", name, i, v.Lines[i-1].Source, l.Source)
		}
	}
	for n := range strings.Count(text, "\n") + 1 {
		row := v.Row(n)
		if len(v.Lines) == 0 {
			if row != 0 {
				t.Errorf("%s: 空の結果の Row(%d) = %d", name, n, row)
			}
			continue
		}
		first := slices.IndexFunc(v.Lines, func(l MarkdownLine) bool { return l.Source >= n })
		if first < 0 {
			first = len(v.Lines) - 1
		}
		if row != first {
			t.Errorf("%s: Row(%d) = %d, want %d", name, n, row, first)
		}
	}
}

// 見出し、語、囲み、リンク、強調の記号を外し、色の名前を付ける。記号に見える本文は変えない。
//
// req: FR-458
func TestFormatMarkdown(t *testing.T) {
	for _, tc := range []struct {
		name  string
		width int
		in    string
		want  string
		// spans は、色の付いた文字列を「名前:文字列」の形で、行の順に並べたものである。
		spans []string
	}{
		{
			name: "見出し", in: "# 題 `:w` #\n\n#### 下の段\n本文", want: "題 :w\n\n下の段\n本文",
			spans: []string{"help.heading:題 :w", "help.code::w", "help.heading:下の段"},
		},
		{name: "下線の見出し", in: "題\n===\n小さい題\n---\n本文", want: "題\n小さい題\n本文", spans: []string{"help.heading:題", "help.heading:小さい題"}},
		{name: "見出しでない #", in: "#756 と #tag\n####### 七つ", want: "#756 と #tag\n####### 七つ"},
		{name: "コード", in: "`dd` と `` `x` `` と ``` ` ```", want: "dd と `x` と `", spans: []string{"help.code:dd", "help.code:`x`", "help.code:`"}},
		{name: "閉じの無いコード", in: "`a と ``b`` と ```c", want: "`a と b と ```c", spans: []string{"help.code:b"}},
		{name: "コードの中の記号", in: "`**a** [b](c) \\_ &lt; <x>`", want: "**a** [b](c) \\_ &lt; <x>", spans: []string{"help.code:**a** [b](c) \\_ &lt; <x>"}},
		{name: "行をまたぐコード", in: "`a\nb` c", want: "a\nb c", spans: []string{"help.code:a", "help.code:b"}},
		{
			name: "強調", in: "**太い** と *斜め* と ***両方*** と __太__ と _斜_ と **a *b* c**", want: "太い と 斜め と 両方 と 太 と 斜 と a b c",
			spans: []string{"help.strong:太い", "help.emphasis:斜め", "help.emphasis:両方", "help.strong:両方", "help.strong:太", "help.emphasis:斜", "help.strong:a b c", "help.emphasis:b"},
		},
		{
			name: "強調でない記号", in: "snake_case と __init__.py と a * b * c と 2*3 と *.go と **開き", want: "snake_case と init.py と a * b * c と 2*3 と *.go と **開き",
			spans: []string{"help.strong:init"},
		},
		{name: "同じ強調の入れ子", in: "*a **b *c* d** e* **f**", want: "a b c d e f", spans: []string{"help.emphasis:a b c d e", "help.strong:b c d", "help.strong:f"}},
		// 両側で始めも終わりもできる並び（foo と bar の間）は、数の和が 3 の倍数なら組にならず、どちらも 3 の倍数なら組になる。
		{name: "3 の倍数の規則", in: "*foo**bar*\n\n**foo*bar**", want: "foo**bar\n\nfoo*bar", spans: []string{"help.emphasis:foo**bar", "help.strong:foo*bar"}},
		{name: "どちらも 3 の倍数", in: "foo***bar***baz", want: "foobarbaz", spans: []string{"help.emphasis:bar", "help.strong:bar"}},
		{name: "語の中の _", in: "my_long_name と 日本_語_ と a_ と _b", want: "my_long_name と 日本_語_ と a_ と _b"},
		{name: "山括弧", in: "<leader>l? と <C-w>h と <パス>: <理由> と <b>", want: "<leader>l? と <C-w>h と <パス>: <理由> と <b>"},
		{name: "エスケープと文字参照", in: `\*a\* \[b](c) \# &lt;x&gt; &nbsp;y \あ`, want: `*a* [b](c) # <x>  y \あ`},
		{name: "改行の指定", in: "a\\\nb  \nc", want: "a\nb\nc"},
		{name: "打ち消しと参照形式", in: "~~a~~ [b][c] [d]", want: "~~a~~ [b][c] [d]"},
		{
			name: "リンクの中のコードと強調", in: "[`:w` の **説明**](#w) を見る", want: ":w の 説明 を見る",
			spans: []string{"help.link::w の 説明", "help.code::w", "help.strong:説明"},
		},
		{
			name: "囲み", in: "前\n\n```go\n# x | y\n\tif a_b_c && *p {\n\n\n```\n後", want: "前\n\n  # x | y\n      if a_b_c && *p {\n\n\n後",
			spans: []string{"help.code.block:# x | y", "help.code.block:    if a_b_c && *p {"},
		},
		{name: "囲みの中の囲み", in: "````md\n```sh\nls\n```\n````", want: "  ```sh\n  ls\n  ```", spans: []string{"help.code.block:```sh", "help.code.block:ls", "help.code.block:```"}},
		{name: "字下げのコード", in: "a\n\n    # b\n      c", want: "a\n\n  # b\n    c", spans: []string{"help.code.block:# b", "help.code.block:  c"}},
		{
			name: "長いコード", width: 20, in: "```\nabcdefghij klmnopqrstuvw\n```", want: "  abcdefghij klmnopq\n  rstuvw",
			spans: []string{"help.code.block:abcdefghij klmnopq", "help.code.block:rstuvw"},
		},
		{name: "空行とコメント", in: "\n\na\n\n\n<!-- x -->\n\nb\n<!-- 1\n2 -->\nc\n\n", want: "a\n\nb\nc"},
		{name: "コメントでないもの", in: "<!-- a\n\n<!-- b --> c", want: "<!-- a\n\n<!-- b --> c"},
		{name: "引用と線", width: 20, in: "> a\n> - b\n\n---\n* * *", want: "│ a\n│ - b\n\n────────────────────\n────────────────────"},

		{
			name: "箇条書き", width: 24, in: "- 一つ目の項目は長いので折り返す\n  続き\n  - 入れ子の項目も長いので折り返す\n10. 番号の付いた項目も折り返す",
			want: "- 一つ目の項目は長いので\n  折り返す\n  続き\n  - 入れ子の項目も長いの\n    で折り返す\n10. 番号の付いた項目も折\n    り返す",
		},
		{
			name: "項目の中の囲みと空の項目", in: "- a\n\n  ```\n  x\n    y\n  ```\n-\n- ```\n  z\n  ```", want: "- a\n\n    x\n      y\n-\n-\n    z",
			spans: []string{"help.code.block:x", "help.code.block:  y", "help.code.block:z"},
		},
		{name: "語の切れ目と禁則", width: 20, in: "これは keymap を使う、という説明。", want: "これは keymap を使\nう、という説明。"},
		{name: "幅より長い語", width: 20, in: "abcdefghijklmnopqrstuvwxyz", want: "abcdefghijklmnopqrst\nuvwxyz"},
		{name: "狭すぎる幅", width: 3, in: "abcdefghijklmnopqrstuvwxyz", want: "abcdefghijklmnopqrst\nuvwxyz"},
		{name: "深い入れ子", width: 20, in: "- - - - - - - - 深いところの本文", want: "- - - - - 深いところ\n          の本文"},

		{
			name: "収まる表", in: "| キー | 説明 |\n|---|:-:|\n| `dd` | 行を消す |\n| `x` | [消す](#x) |",
			want:  "キー  説明\n────  ────────\ndd    行を消す\nx     消す",
			spans: []string{"help.table.head:キー", "help.table.head:説明", "help.code:dd", "help.code:x", "help.link:消す"},
		},
		{
			name: "表の中の |", in: "| a | b |\n|---|---|\n| `|` | x |\n| `a \\| b` | \\| |\n| ` | y |\n| 1 | 2 | 3 |",
			want: "a      b\n─────  ─────\n|      x\na | b  |\n`      y\n1      2 | 3", spans: []string{"help.table.head:a", "help.table.head:b", "help.code:|", "help.code:a | b"},
		},
		{name: "段落に続く表と、表に続く段落", in: "表:\n| a |\n|---|\n| b |\n後", want: "表:\na\n─\nb\n後", spans: []string{"help.table.head:a"}},
		{name: "表でないもの", in: "a | b\nc | d\n\n| a | b |\n|---|", want: "a | b\nc | d\n\n| a | b |\n|---|"},
		{
			name: "収まらない 2 列の表", width: 20, in: "| 項目 | 内容 |\n|---|---|\n| `tab.width` | タブ文字の表示幅を決める |\n| b | |",
			want:  "項目 / 内容\ntab.width\n  タブ文字の表示幅を\n  決める\nb",
			spans: []string{"help.table.head:項目", "help.table.head:内容", "help.code:tab.width"},
		},
		{
			name: "収まらない 3 列の表", width: 20, in: "- | 名 | 型 | 説明 |\n  |---|---|---|\n  | a | 整数 | 長い説明を折り返す |\n  | b | | c |",
			want: "- 名 / 型 / 説明\n  a\n    型: 整数\n    説明: 長い説明を\n    折り返す\n  b\n    説明: c",
			spans: []string{
				"help.table.head:名", "help.table.head:型", "help.table.head:説明", "help.table.head:型", "help.table.head:説明",
				"help.table.head:説明",
			},
		},
		{
			name: "収まらない表の折り返した見出しと最初の列", width: 24, in: "> | 長い名前の列 | 長い説明の列 |\n> |---|---|\n> | あいうえおかきくけこさしすせそ | とても長い説明の文がここに入る |\n> | 次 | 短い |",
			want:  "│ 長い名前の列 / 長い説\n│     明の列\n│ あいうえおかきくけこさ\n│     しすせそ\n│   とても長い説明の文が\n│   ここに入る\n│ 次\n│   短い",
			spans: []string{"help.table.head:長い名前の列", "help.table.head:長い説", "help.table.head:明の列"},
		},
		{name: "空", in: "", want: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			width := tc.width
			if width == 0 {
				width = 80
			}
			v := FormatMarkdown(tc.in, width)
			if got := viewText(v); got != tc.want {
				t.Errorf("本文\n got:\n%s\nwant:\n%s", got, tc.want)
			}
			var spans []string
			for _, l := range v.Lines {
				for _, s := range l.Spans {
					spans = append(spans, s.Style+":"+l.Text[s.Start:s.End])
				}
			}
			if !slices.Equal(spans, tc.spans) {
				t.Errorf("色\n got %q\nwant %q", spans, tc.spans)
			}
			checkView(t, tc.name, tc.in, v, width)
		})
	}
}

// リンクの範囲と行き先を、種類ごとに返す。折り返したリンクは行ごとに返す。
//
// req: FR-458
func TestFormatMarkdownLinks(t *testing.T) {
	in := "[見出し](#操作の-id) [文書](../a%20b.md#%E8%AA%9E) [外](https://example.com/a_(b)?q=1#f \"題\") ![絵](img/x.png)\n" +
		"<https://a.example/x> と https://b.example/y_z。 と（https://c.example/）と mailto:x と [空]() と [括弧](<a b.md>)\n" +
		"`[コード](x)` と [a [b] c](d.md) と [![印](i.svg)](https://e.example) と xhttps://no と https://"
	v := FormatMarkdown(in, 400)
	type link struct {
		text string
		MarkdownLink
	}
	var got []link
	for _, l := range v.Lines {
		for _, k := range l.Links {
			text := l.Text[k.Start:k.End]
			k.Start, k.End = 0, 0
			got = append(got, link{text, k})
		}
	}
	url := func(s string) MarkdownLink { return MarkdownLink{Kind: MarkdownLinkURL, Target: s} }
	want := []link{
		{"見出し", MarkdownLink{Kind: MarkdownLinkHeading, Target: "#操作の-id", Fragment: "操作の-id"}},
		{"文書", MarkdownLink{Kind: MarkdownLinkDocument, Target: "../a%20b.md#%E8%AA%9E", Path: "../a b.md", Fragment: "語"}},
		{"外", url("https://example.com/a_(b)?q=1#f")},
		{"絵", MarkdownLink{Kind: MarkdownLinkDocument, Target: "img/x.png", Path: "img/x.png"}},
		{"https://a.example/x", url("https://a.example/x")},
		{"https://b.example/y_z", url("https://b.example/y_z")},
		{"https://c.example/", url("https://c.example/")},
		{"括弧", MarkdownLink{Kind: MarkdownLinkDocument, Target: "a b.md", Path: "a b.md"}},
		{"a [b] c", MarkdownLink{Kind: MarkdownLinkDocument, Target: "d.md", Path: "d.md"}},
		{"印", url("https://e.example")},
	}
	if !slices.Equal(got, want) {
		t.Errorf("リンク\n got %+v\nwant %+v", got, want)
	}

	v = FormatMarkdown("前の文の後に [長い名前のリンクの文字列](#x) がある", 20)
	n := 0
	for _, l := range v.Lines {
		for _, k := range l.Links {
			n++
			if hit, ok := l.LinkAt(k.Start); !ok || hit.Fragment != "x" {
				t.Errorf("LinkAt(%d) = %+v, %v", k.Start, hit, ok)
			}
			if _, ok := l.LinkAt(k.End); ok {
				t.Errorf("LinkAt(%d) がリンクの後ろで当たる: %q", k.End, l.Text)
			}
		}
	}
	if n < 2 {
		t.Errorf("折り返したリンクの範囲 = %d 個: %+v", n, v.Lines)
	}
}

// 元の文書の行から表示の行を引ける。表示から外した行は、その後の行になる。
//
// req: FR-458
func TestMarkdownViewRow(t *testing.T) {
	in := "# 題\n\n\n```\ncode\n```\n\n長い段落の行を幅で折り返して二行にする\n| 名 | 長い説明の列 |\n|---|---|\n| a | 幅に収まらない説明 |\n\n"
	v := FormatMarkdown(in, 20)
	want := []string{"題", "", "  code", "  code", "  code", "", "", "長い段落の行を幅で折", "名 / 長い説明の列", "a", "a", "  幅に収まらない説明", "  幅に収まらない説明"}
	for i, w := range want {
		if got := v.Lines[v.Row(i)].Text; got != w {
			t.Errorf("Row(%d) = %d（%q）, want %q\n%s", i, v.Row(i), got, w, viewText(v))
		}
	}
	if v.Row(-1) != 0 || v.Row(100) != len(v.Lines)-1 {
		t.Errorf("範囲の外の行 = %d, %d", v.Row(-1), v.Row(100))
	}
	if got := FormatMarkdown("<!-- x -->", 20); len(got.Lines) != 0 || got.Row(0) != 0 {
		t.Errorf("空の結果 = %+v", got)
	}
}

// 見出しの Anchor は GitHub と同じ規則で作り、同じ見出しには番号を付ける。
//
// req: FR-458
func TestMarkdownHeadings(t *testing.T) {
	v := FormatMarkdown("# `:w` と Snake_case の ID（FR-91）\n## A-b, c\n### a-b c\n###### A-b c\n", 40)
	want := []MarkdownHeading{
		{1, ":w と Snake_case の ID（FR-91）", "w-と-snake_case-の-idfr-91", 0},
		{2, "A-b, c", "a-b-c", 1},
		{3, "a-b c", "a-b-c-1", 2},
		{6, "A-b c", "a-b-c-2", 3},
	}
	if !slices.Equal(v.Headings, want) {
		t.Errorf("見出し\n got %+v\nwant %+v", v.Headings, want)
	}
	if h, ok := v.Heading("A-B-C-1"); !ok || h.Source != 2 {
		t.Errorf("Heading = %+v, %v", h, ok)
	}
	if _, ok := v.Heading("無い"); ok {
		t.Error("無い見出しが見つかる")
	}
}

// usageSections は、docs/usage.md の節（見出しから次の見出しの手前まで。小見出しの節を含まない）を返す。
func usageSections() []string {
	lines := strings.Split(docs.Usage(), "\n")
	hs := docs.Headings(docs.Usage())
	out := make([]string, len(hs))
	for i, h := range hs {
		end := len(lines)
		if i+1 < len(hs) {
			end = hs[i+1].Line
		}
		out[i] = strings.Join(lines[h.Line:end], "\n")
	}
	return out
}

var (
	testCodeOrTarget = regexp.MustCompile("`[^`]*`|\\]\\([^)\\s]*\\)")
	testDelimiter    = regexp.MustCompile(`^[-|: ]+$`)
	testEscapedPipe  = strings.NewReplacer(`\|`, "|")
)

// plainSource は、文書の 1 行 l から、整形で外す記号とリンクの行き先と空白を除いた文字を返す。整形とは別に、行ごとの置き換えだけで作る。
func plainSource(l string) string {
	l = testCodeOrTarget.ReplaceAllStringFunc(l, func(m string) string {
		if m[0] == '`' {
			return m
		}
		return ""
	})
	return plainChars(testEscapedPipe.Replace(l))
}

// plainChars は、s から、空白と、整形で外すことのある記号を除く。
func plainChars(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || strings.ContainsRune("`#*|[]\\", r) {
			return -1
		}
		return r
	}, s)
}

// isSubsequence は、want の文字がこの順に got に出てくるかを返す。
func isSubsequence(want, got string) bool {
	for _, r := range want {
		i := strings.IndexRune(got, r)
		if i < 0 {
			return false
		}
		got = got[i+utf8.RuneLen(r):]
	}
	return true
}

// docs/usage.md の全部の節を整形して、どの行も幅を超えず、本文の文字が欠けないことを確かめる。
// 文字は元の行ごとに比べる。コードの囲みの中は空白を除いた全部の文字、囲みの外は plainSource の文字が同じ順に出る。
// 組み替えた表は、列の見出しを添えるので、元の行の文字がこの順に含まれることを確かめる。
//
// req: FR-458
func TestFormatMarkdownUsage(t *testing.T) {
	sections := usageSections()
	if len(sections) < 100 {
		t.Fatalf("節が %d 個しか無い", len(sections))
	}
	for _, width := range []int{40, 78, 120} {
		for _, text := range sections {
			lines := strings.Split(text, "\n")
			name := fmt.Sprintf("%s（幅 %d）", lines[0], width)
			v := FormatMarkdown(text, width)
			checkView(t, name, text, v, width)
			got := make([]string, len(lines))
			for _, l := range v.Lines {
				got[l.Source] += l.Text
			}
			fence := false
			for i, l := range lines {
				switch {
				case strings.HasPrefix(l, "```"):
					fence = !fence
					if got[i] != "" {
						t.Errorf("%s: 囲みの行 %d が出ている: %q", name, i, got[i])
					}
				case fence:
					if g, w := strings.Join(strings.Fields(got[i]), ""), strings.Join(strings.Fields(l), ""); g != w {
						t.Errorf("%s: 囲みの中の %d 行目\n got %q\nwant %q", name, i, g, w)
					}
				case strings.HasPrefix(l, "<!--"):
					if got[i] != "" {
						t.Errorf("%s: コメントの行 %d が出ている: %q", name, i, got[i])
					}
				case strings.HasPrefix(l, "|"):
					if !testDelimiter.MatchString(l) && !isSubsequence(plainSource(l), plainChars(got[i])) {
						t.Errorf("%s: 表の %d 行目の文字が欠けた\n got %q\n 元 %q", name, i, got[i], l)
					}
				default:
					if g, w := plainChars(got[i]), plainSource(l); g != w {
						t.Errorf("%s: %d 行目\n got %q\nwant %q", name, i, g, w)
					}
				}
			}
		}
	}
}

// 組み替えた表の最初の列が折り返すと、続きの行は、次の行の始まり（字下げなし）とも、残りの列（2 列）とも違う 4 列の字下げになる。
// docs/usage.md の「配色」の、属性の項目の表を幅 40 で整形した形で確かめる。
//
// req: FR-458
func TestFormatMarkdownUsageStackedTable(t *testing.T) {
	section, ok := docs.Section(docs.Usage(), "配色")
	if !ok {
		t.Fatal("「配色」の節が無い")
	}
	start := strings.Index(section, "| 項目 | 値 |")
	if start < 0 {
		t.Fatal("属性の項目の表が無い")
	}
	table, _, _ := strings.Cut(section[start:], "\n\n")
	got := viewText(FormatMarkdown(table, 40))
	for _, want := range []string{
		"項目 / 値\nfg、bg、sp\n  文字の色、",
		"\nbold、italic、underline、undercurl、\n    reverse\n  太字、斜体、下線、波線、文字と背景の色\n  の入れ替え。真偽値",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("整形した表に無い:\n%s\n\n全体:\n%s", want, got)
		}
	}
}

// docs/usage.md の見出しへのリンクは、どれも、文書の全体を整形した結果の見出しに当たる。
//
// req: FR-458
func TestFormatMarkdownUsageLinks(t *testing.T) {
	v := FormatMarkdown(docs.Usage(), 78)
	if got, want := len(v.Headings), len(docs.Headings(docs.Usage())); got != want {
		t.Errorf("見出し = %d 個, want %d", got, want)
	}
	n := 0
	for i, l := range v.Lines {
		for _, k := range l.Links {
			if k.Kind != MarkdownLinkHeading {
				continue
			}
			n++
			h, ok := v.Heading(k.Fragment)
			if !ok {
				t.Errorf("%d 行目のリンク %q の見出しが無い", l.Source+1, k.Target)
				continue
			}
			if row := v.Lines[v.Row(h.Source)]; row.Source != h.Source || !strings.HasPrefix(h.Text, row.Text) {
				t.Errorf("%d 行目の %q の見出しの行 = %q", i, k.Target, row.Text)
			}
		}
	}
	if n < 200 {
		t.Errorf("見出しへのリンクが %d 個しか無い", n)
	}
}

// docs/usage/ のファイルの中のリンクは、つないだ文書を docs/usage.md に置いた形で書いてあり、先が実在する。
// :help は、つないだ文書の見出しと、docs/usage.md を起点にしたパスでリンクを解くので（internal/editor の resolveHelpLink）、
// 分けたファイルからの相対パス（../debugging.md、03-appearance.md#配色）で書くと、リンクを開けない。
func TestUsageFileLinks(t *testing.T) {
	read := func(file string) *MarkdownView {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		return FormatMarkdown(string(data), 1000)
	}
	files, err := filepath.Glob("../../docs/usage/*.md")
	if err != nil {
		t.Fatal(err)
	}
	usage := FormatMarkdown(docs.Usage(), 1000)
	n := 0
	for _, file := range files {
		name := "docs/usage/" + filepath.Base(file)
		for _, l := range read(file).Lines {
			for _, k := range l.Links {
				switch k.Kind {
				case MarkdownLinkURL:
					continue
				case MarkdownLinkHeading:
					if _, ok := usage.Heading(k.Fragment); !ok {
						t.Errorf("%s: %q の見出しが、つないだ文書に無い", name, k.Target)
					}
				case MarkdownLinkDocument:
					p := path.Clean(k.Path)
					if p == "usage.md" || strings.HasPrefix(p, "usage/") {
						t.Errorf("%s: %q は使い方の文書の中を指す。節へは #見出し で張る", name, k.Target)
						break
					}
					_, statErr := os.Stat(filepath.Join("../../docs", p))
					if statErr != nil || path.IsAbs(p) || strings.HasPrefix(p, "../docs/") {
						t.Errorf("%s: %q の先が無い。使い方の文書の節へは #見出し で、ほかの文書へは docs/ からの相対パスで張る", name, k.Target)
						break
					}
					if k.Fragment == "" {
						break
					}
					if _, ok := read(filepath.Join("../../docs", p)).Heading(k.Fragment); !ok {
						t.Errorf("%s: %q の見出しが、先の文書に無い", name, k.Target)
					}
				}
				n++
			}
		}
	}
	t.Logf("確かめたリンクは %d 個", n)
	if n < 200 {
		t.Errorf("リンクが %d 個しか無い", n)
	}
}

// 使い方の文書の目次（docs/usage.md）のリンクは、どれも、リンクの文字と同じ見出しに当たる。
// アンカーの無いリンクは、ファイルの最初の見出しに当たる。目次の項目の過不足は、docs の TestUsageFiles が確かめる。
func TestUsageIndexAnchors(t *testing.T) {
	index, err := os.ReadFile("../../docs/usage.md")
	if err != nil {
		t.Fatal(err)
	}
	views := map[string]*MarkdownView{}
	n := 0
	for _, m := range regexp.MustCompile(`(?m)^ *- \[(.+)\]\((usage/[^)#]+)(?:#([^)]*))?\)$`).FindAllStringSubmatch(string(index), -1) {
		n++
		title, file, fragment := strings.ReplaceAll(m[1], "`", ""), m[2], m[3]
		v := views[file]
		if v == nil {
			data, err := os.ReadFile("../../docs/" + file) //nolint:gosec // リポジトリの目次に書いたパスである
			if err != nil {
				t.Fatal(err)
			}
			v = FormatMarkdown(string(data), 78)
			views[file] = v
		}
		h, ok := v.Headings[0], true
		if fragment != "" {
			h, ok = v.Heading(fragment)
		}
		if !ok || h.Text != title {
			t.Errorf("目次の「%s」のリンク %s#%s の見出し = %q, %v", title, file, fragment, h.Text, ok)
		}
	}
	if n == 0 {
		t.Error("目次にリンクが無い")
	}
}

// 強調の記号を組にするときに調べる始まりの数が、記号の並びの数に比例する（#768）。
// 時間で見ると、遅い機械や負荷のある機械で落ちるので、数で見る。前の始まりを全部調べる実装では、
// 組にならない記号の並ぶ本文（_a の後に b* など）で、並びの数の 2 乗に比例する数になる。
func TestPairLooksLinear(t *testing.T) {
	const n = 5000
	for name, s := range map[string]string{
		"_a と b*":    strings.Repeat("_a ", n) + strings.Repeat("b* ", n),
		"*a と b_":    strings.Repeat("*a ", n) + strings.Repeat("b_ ", n),
		"3 の倍数の規則":   strings.Repeat("**a ", n) + strings.Repeat("b*c", n),
		"始まりと終わりの両方": strings.Repeat("a*b**c***d_ _e__ ", n),
		"組になるもの":     strings.Repeat("*a ", n) + strings.Repeat("a* ", n),
		"飛ばすもの":      strings.Repeat("*a _b _c d* ", n),
	} {
		p := inlineParser{src: s, last: lastBackticks(s)}
		p.parse()
		p.pair()
		marks := 0
		for _, k := range p.tokens {
			if k.mark != 0 {
				marks++
			}
		}
		// 1 つの始まりは、bottomKey ごとに 1 回と、組になるか open から除かれるまでに 1 回しか調べない。
		if limit := (bottomKeys + 2) * marks; marks < n || p.looked > limit {
			t.Errorf("%s: 記号の並び %d 個に対して %d 回調べた, want %d 回以下", name, marks, p.looked, limit)
		}
	}
}

// longInput は、同じ文字列が長く並ぶ本文の形である。head の後に、before を並べ、同じ数だけ after を並べ、tail で終わる。
type longInput struct {
	name, head, before, after, tail string
	// times は、TestFormatMarkdownGrowth で測る長さの倍率である（0 なら 1）。並ぶ数の 2 乗の処理でも 1 回が速く、短いと見分けられないものを長くする。
	times int
}

// text は、n バイトほどの本文を返す。
func (in longInput) text(n int) string {
	k := n / (len(in.before) + len(in.after))
	return in.head + strings.Repeat(in.before, k) + strings.Repeat(in.after, k) + in.tail
}

// longInputs は、読み方によっては、整形の時間が長さの 2 乗で伸びる本文である。
var longInputs = []longInput{
	{name: "閉じの無い [", before: "["},
	{name: "[ と ]", before: "[", after: "]"},
	{name: "閉じの無いリンク", before: "[a]("},
	{name: "入れ子の画像", before: "![", after: "](a)"},
	{name: "` の数の違い", before: "` `` ``` "},
	{name: "入れ子の強調", before: "*a ", after: "a* "},
	{name: "組にならない強調", before: "_a ", after: "a* "},
	{name: "閉じの無いコメント", before: "<!--\n"},
	{name: "後ろに本文のあるコメント", before: "<!--\n", tail: "--> a"},
	{name: "URL の後の閉じ括弧", head: "https://a", before: ")", times: 4},
	{name: "行ごとの色の範囲", before: "`a`\n"},
	{name: "行ごとのリンク", before: "[a](b)\n"},
	{name: "1 行の色の範囲", before: "**a** `b` "},
	{name: "表", head: "a | b\n-|-\n", before: "`c` | *d*\n"},
	{name: "コードのタブ", before: "\ta"},
}

// 記号が長く並ぶ本文でも、行が幅を超えず、範囲と行の対応が正しい。
// 時間が長さに比例することは、TestFormatMarkdownGrowth（markdowngrowth_linux_test.go）で確かめる。
func TestFormatMarkdownLongInput(t *testing.T) {
	for _, in := range longInputs {
		s := in.text(20000)
		checkView(t, in.name, s, FormatMarkdown(s, 78), 78)
	}
}

// 列の多い表に短い行が並んでも、足りないセルを作らない（作ると、使うメモリが長さの 2 乗で増える。#768）。
func TestTableShortRowsMemory(t *testing.T) {
	const n = 2000
	s := strings.Repeat("|a", n) + "|\n" + strings.Repeat("|-", n) + "|\n" + strings.Repeat("|b\n", n)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	v := FormatMarkdown(s, 78)
	runtime.ReadMemStats(&after)
	// 足りないセルを作ると、n × n 個のセル（1 個 64 バイト）で 256 MB を超える。
	if got := (after.TotalAlloc - before.TotalAlloc) >> 20; got > 64 {
		t.Errorf("%d 列 %d 行の表に %d MB 使った, want 64 MB 以下", n, n, got)
	}
	if last := v.Lines[len(v.Lines)-1]; last.Text != "b" {
		t.Errorf("最後の行 = %q", last.Text)
	}
}

// どんな本文でも、行が幅を超えず、範囲と行の対応が正しい。
func FuzzFormatMarkdown(f *testing.F) {
	for _, s := range []string{"# a\n- `b`\n  > c", "| a | b |\n|--|--|\n| `|` | \\| |", "**a *b** c* [d](e) ![f](g)", "```\n\tx\n", "\xff\u200b\u3099 [\n](a)", "> - \n1. - a\n\n      b"} {
		f.Add(s, 24)
	}
	// 空白に付いた結合文字の前で折り返す
	f.Add("6\x15\x15\x156\x82ooo\x89o \u3099\xe3o\x99\x8eYe\xe3", 219)
	f.Add("a&#9;b&#10;c", 40)
	f.Fuzz(func(t *testing.T, s string, width int) {
		width %= 200
		checkView(t, "fuzz", s, FormatMarkdown(s, width), width)
	})
}

// contrast は、#rrggbb の数の 2 色のコントラスト比（WCAG の相対輝度）を返す。
func contrast(a, b [3]uint8) float64 {
	lum := func(c [3]uint8) float64 {
		var v [3]float64
		for i, x := range c {
			if v[i] = float64(x) / 255; v[i] <= 0.03928 {
				v[i] /= 12.92
			} else {
				v[i] = math.Pow((v[i]+0.055)/1.055, 2.4)
			}
		}
		return 0.2126*v[0] + 0.7152*v[1] + 0.0722*v[2]
	}
	x, y := lum(a), lum(b)
	return (max(x, y) + 0.05) / (min(x, y) + 0.05)
}

// 整形した文書の色の名前は、設定の colors に書け、既定では、popup の背景の上で読める文字の色になる。
// コードの囲みと表の見出しは、書いていなければ、コードと見出しの色を引き継ぐ。
//
// req: FR-91, FR-458
func TestHelpStyles(t *testing.T) {
	// xterm の既定の 16 色のうち、確かめるもの
	xterm := map[Color][3]uint8{Indexed(8): {0x7f, 0x7f, 0x7f}, Indexed(11): {0xff, 0xff, 0}, Indexed(14): {0, 0xff, 0xff}, Indexed(15): {0xff, 0xff, 0xff}}
	def := DefaultTheme()
	names := []string{StyleHelpHeading, StyleHelpCode, StyleHelpCodeBlock, StyleHelpLink, StyleHelpTableHead, StyleHelpStrong, StyleHelpEmphasis}
	for _, n := range names {
		if !IsStyleName(n) {
			t.Errorf("IsStyleName(%q) = false", n)
		}
		a := def.attr(StylePopup).Over(def.attr(n))
		fg, ok1 := xterm[a.Fg]
		bg, ok2 := xterm[a.Bg]
		if !ok1 || !ok2 {
			t.Errorf("%s の色 %+v が表に無い", n, a)
			continue
		}
		if r := contrast(fg, bg); r < 3 {
			t.Errorf("%s と popup の背景のコントラスト比 = %.2f, want 3 以上", n, r)
		}
		if def.attr(n) == (Attr{}) {
			t.Errorf("%s は既定で本文と見分けられない", n)
		}
	}
	scheme := def.WithColors(map[string]Attr{StyleHelpCode: {Fg: RGB(1, 2, 3)}, StyleHelpHeading: {Fg: RGB(4, 5, 6)}})
	if scheme.attr(StyleHelpCodeBlock) != (Attr{Fg: RGB(1, 2, 3)}) || scheme.attr(StyleHelpTableHead) != (Attr{Fg: RGB(4, 5, 6)}) {
		t.Errorf("引き継いだ色 = %+v, %+v", scheme.attr(StyleHelpCodeBlock), scheme.attr(StyleHelpTableHead))
	}
}

// BenchmarkFormatMarkdown は、docs/usage.md の最も長い節（見出しから次の見出しの手前まで）と、小見出しの節を含めた最も長い
// 2 段目の節と、文書の全体を整形する時間を測る。
func BenchmarkFormatMarkdown(b *testing.B) {
	longest := func(texts []string) string {
		return slices.MaxFunc(texts, func(x, y string) int { return len(x) - len(y) })
	}
	var chapters []string
	for _, h := range docs.Headings(docs.Usage()) {
		if h.Level == 2 {
			s, _ := docs.Section(docs.Usage(), h.Title)
			chapters = append(chapters, s)
		}
	}
	for _, bc := range []struct{ name, text string }{
		{"節", longest(usageSections())}, {"2段目の節", longest(chapters)}, {"全体", docs.Usage()},
	} {
		title, _, _ := strings.Cut(bc.text, "\n")
		b.Logf("%s: %s（%d 行、%d バイト）", bc.name, title, strings.Count(bc.text, "\n")+1, len(bc.text))
		for _, width := range []int{40, 78, 120} {
			b.Run(fmt.Sprintf("%s/%d", bc.name, width), func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					FormatMarkdown(bc.text, width)
				}
			})
		}
	}
}
