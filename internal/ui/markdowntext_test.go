package ui

import (
	"strings"
	"testing"
	"time"
)

// MarkdownText は、コードの囲みの行を除き（#151）、コードの外のエスケープと文字参照だけを解く（#748）。
//
// req: FR-30, FR-427
func TestMarkdownText(t *testing.T) {
	for _, tc := range []struct{ name, in, want string }{
		// 囲みの行
		{"囲み", "```go\nfunc add(a, b int) int\n```", "func add(a, b int) int"},
		{"囲みと本文", "```go\nfunc f()\n```\n\n---\n\ndoc `x`", "func f()\n\n---\n\ndoc `x`"},
		{"~ の囲み", "~~~\nx\n~~~", "x"},
		{"4 つの空白の後は囲みの行でない", "   ```\nx\n    ```", "x\n    ```"},
		{"行の途中の ```", "a ``` b", "a ``` b"},
		{"空", "", ""},

		// エスケープ
		{"エスケープ", `my\_value \*star\* \<b> \[x] \\`, `my_value *star* <b> [x] \`},
		{"ASCII の記号の全部", "\\!\\\"\\#\\$\\%\\&\\'\\(\\)\\*\\+\\,\\-\\.\\/\\:\\;\\<\\=\\>\\?\\@\\[\\\\\\]\\^\\_\\`\\{\\|\\}\\~", "!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~"},
		{"記号でない文字の前", `C:\path \1 \あ \ x`, `C:\path \1 \あ \ x`},
		{"行の終わりのバックスラッシュ", "a\\\nb\\", "a\\\nb\\"},
		{"見出し", "# my\\_value\nb\\_c", "# my_value\nb_c"},
		{"他の記法は整形しない", "**b** [a\\_b](u) - x  \n| a\\_b |", "**b** [a_b](u) - x  \n| a_b |"},

		// 文字参照
		{"文字参照", "&lt;b&gt; &amp; &quot; &#95; &#x5F; &#X5f;", "<b> & \" _ _ _"},
		{"改行しない空白は普通の空白", "&nbsp;&#160;&#xA0;x", "   x"},
		{"; の無いものと知らない名前", "&copy &nbsp &foo; &notit; & &; &#; &#x; &#12345678;", "&copy &nbsp &foo; &notit; & &; &#; &#x; &#12345678;"},
		{"; になる文字参照", "&semi;&#59;", ";;"},
		{"改行の文字参照は行を増やさない", "a&#10;b&NewLine;c&#13;d\ne", "a b c d\ne"},
		{"二重に解かない", `\&lt; &#92;_ &amp;lt; \\_`, `&lt; \_ &lt; \_`},

		// 囲みの中
		{"囲みの中", "```python\ns = \"\\\\_\" # \\_ &lt;\n```\na\\_b", "s = \"\\\\_\" # \\_ &lt;\na_b"},
		{"囲みの中の空行と字下げ", "```\na\\_b\n\n    c\\_d\n```\ne\\_f", "a\\_b\n\n    c\\_d\ne_f"},
		{"閉じの無い囲み", "a\\_b\n```\nc\\_d\n\ne\\_f", "a_b\nc\\_d\n\ne\\_f"},
		{"長い囲みの中の短い囲みの行", "````\n```\na\\_b\n```\nc\\_d\n````\ne\\_f", "a\\_b\nc\\_d\ne_f"},
		{"違う文字の囲みの行", "~~~\n```\na\\_b\n~~~\nc\\_d", "a\\_b\nc_d"},
		{"文字の続く行は閉じでない", "```\na\\_b\n``` x\nc\\_d\n```\ne\\_f", "a\\_b\nc\\_d\ne_f"},
		{"閉じの後の空白と、続けて開く囲み（ty）", "Ex:    \n```````````python\na\\_b\n\n```````````\n```````````python\nc\\_d\n```````````  \n- e\\_f", "Ex:    \na\\_b\n\nc\\_d\n- e_f"},
		{"リストの項目の中の囲み", "- a\n\n    ```\n    b\\_c\n\n    d\\_e\n    ```\n\n  f\\_g", "- a\n\n    ```\n    b\\_c\n\n    d\\_e\n    ```\n\n  f_g"},
		{"項目が終われば囲みも終わる", "- ```\n  a\\_b\n\nc\\_d", "- ```\n  a\\_b\n\nc_d"},
		{"CRLF の囲み", "```\r\na\\_b\r\n```\r\nc\\_d\r\n", "a\\_b\r\nc_d\r\n"},

		// インラインコード
		{"インラインコード", "`a\\_b` c\\_d `&lt;`", "`a\\_b` c_d `&lt;`"},
		{"2 つ以上のバッククォート", "``a\\_b ` c\\_d`` e\\_f", "``a\\_b ` c\\_d`` e_f"},
		{"行をまたぐ", "x `a\\_b\nc\\_d` e\\_f", "x `a\\_b\nc\\_d` e_f"},
		{"リストの項目の中で行をまたぐ", "- x `a\\_b\n  c\\_d` e\\_f", "- x `a\\_b\n  c\\_d` e_f"},
		{"閉じの無いバッククォート", "`a\\_b\n\nc\\_d ``e\\_f`", "`a_b\n\nc_d ``e_f`"},
		{"エスケープしたバッククォートは開かない", "\\`a\\_b\\` `c\\_d\\`", "`a_b` `c\\_d\\`"},

		{"閉じの無い数の後の、別の数", "`a\\_x ``b\\_c`` d\\_e", "`a_x ``b\\_c`` d_e"},
		{"閉じの無い数が続いた後の、別の数", "`` a\\_b ``` c\\_d `e\\_f` g\\_h", "`` a_b ``` c_d `e\\_f` g_h"},
		{"エスケープで数の減った開き", "\\``a\\_b`` `c\\_d", "``a\\_b`` `c_d"},

		// 字下げのコードブロックと、リストの項目の続き
		{"項目の字下げが足りない段落の続き", "- x `a\\_b\nc\\_d` e", "- x `a\\_b\nc\\_d` e"},
		{"下線の見出しの後のコード", "a\n===\n    b\\_c", "a\n===\n    b\\_c"},
		{"記号の後の空白が 5 列以上の項目", "-      a\\_b", "-      a\\_b"},
		{"タブの字下げ（gopls）", "Path:\n\n\tx := \"a\\_b\" // &lt;\n\n\ty\\_z\n\nc\\_d", "Path:\n\n\tx := \"a\\_b\" // &lt;\n\n\ty\\_z\n\nc_d"},
		{"4 つの空白の字下げ", "a\n\n    b\\_c\n   d\\_e", "a\n\n    b\\_c\n   d_e"},
		{"本文の先頭と見出しの後", "\ta\\_b\n# h\n\tc\\_d", "\ta\\_b\n# h\n\tc\\_d"},
		{"段落の続きの字下げはコードでない", "a\n    b\\_c\n\td\\_e", "a\n    b_c\n\td_e"},
		{"項目の続きの段落（gopls）", "  - item\\_one\n\n    para\\_in\n\n    1\\. num\\_one\n\na\\_b", "  - item_one\n\n    para_in\n\n    1. num_one\n\na_b"},
		{"項目の中のコード", "- a\\_b\n\n      c\\_d\n\n  e\\_f", "- a_b\n\n      c\\_d\n\n  e_f"},
		{"番号の項目", " 1. a\\_b\n 2. c\\_d\n\n    e\\_f\n\n        g\\_h", " 1. a_b\n 2. c_d\n\n    e_f\n\n        g\\_h"},
		{"入れ子の項目", "- a\n  - b\n\n    c\\_d\n\n        e\\_f", "- a\n  - b\n\n    c_d\n\n        e\\_f"},
		{"項目が終わった後のコード", "- a\n\nb\n\n    c\\_d", "- a\n\nb\n\n    c\\_d"},
		{"段落を中断しない番号", "a\n2. b\n\n    c\\_d", "a\n2. b\n\n    c\\_d"},
		{"区切りの線は項目でない", "* * *\n\n    a\\_b", "* * *\n\n    a\\_b"},
		{"文字参照の字下げ（pyright）", "Args:  \n&nbsp;&nbsp;&nbsp;&nbsp;arg\\_one: the first\\_arg", "Args:  \n    arg_one: the first_arg"},

		// 引用
		{"引用", "> a\\_b `c\\_d\n> e\\_f`\n>\n>     g\\_h\n\ni\\_j", "> a_b `c\\_d\n> e\\_f`\n>\n>     g\\_h\n\ni_j"},
		{"引用の中の囲み", "> ```\n> a\\_b\n> ```\n> c\\_d", "> ```\n> a\\_b\n> ```\n> c_d"},

		// 入れ子の上限。上限の段の中のコードは残し、上限を超える記号は段落の文にするので、その後の字下げはコードにならない
		{"上限の段の項目の中のコード", nest("- ", 0) + "     a\\_b", nest("- ", 0) + "     a\\_b"},
		{"上限を超える項目", nest("- ", 0) + "-      a\\_b", nest("- ", 0) + "-      a_b"},
		{"上限の段の引用の中のコード", nest(">", 0) + "     a\\_b", nest(">", 0) + "     a\\_b"},
		{"上限を超える引用", nest(">", 0) + ">     a\\_b", nest(">", 0) + ">     a_b"},
		{"上限の段から戻った後の項目", nest("- ", 5) + "x\n\n-      a\\_b", nest("- ", 5) + "x\n\n-      a\\_b"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := MarkdownText(tc.in); got != tc.want {
				t.Errorf("MarkdownText(%q)\n got %q\nwant %q", tc.in, got, tc.want)
			}
		})
	}
}

// nest は、引用かリストの記号 marker を、入れ子の上限より over 個多く並べたものである。
func nest(marker string, over int) string { return strings.Repeat(marker, markdownMaxNest+over) }

// 記号が長く並ぶ本文でも、時間が長さの 2 乗で伸びない（PR #749 のレビューの必須 1）。
// 2 乗で伸びると数分かかり、長さに比例すれば 1 秒ほどで終わる大きさにして、間に余裕を取った上限の時間で見分ける。
// 1 行に並ぶリストの記号は、段ごとに行の残りを読むので長さに比例しても遅く、負荷が高いと上限に近づくため、ほかより短くする。
func TestMarkdownTextLongInput(t *testing.T) {
	const size, limit = 1 << 20, time.Minute
	for name, s := range map[string]string{
		"1 行に並ぶリストの記号":   strings.Repeat("- ", size/8) + "x",
		"閉じの無いバッククォート":   strings.Repeat("\\``", size/3),
		"リストの記号の後の多くの空行": strings.Repeat("+ ", size/4) + "x" + strings.Repeat("\n", size/2),
		"1 行に並ぶ引用の記号と空白": strings.Repeat(">", size/2) + strings.Repeat(" ", size/2),
	} {
		t.Run(name, func(t *testing.T) {
			done := make(chan struct{})
			go func() {
				MarkdownText(s)
				close(done)
			}()
			select {
			case <-done:
			case <-time.After(limit):
				t.Fatalf("%d バイトの本文が %v で終わらない", len(s), limit)
			}
		})
	}
}

// 本文にエスケープも文字参照も無ければ、囲みの行を除くほかは変えない。どんな本文でも、残す行の数は囲みの行を除いた数である。
func FuzzMarkdownText(f *testing.F) {
	f.Add("- a\n\n  > `b\\_c\n```\n\t&#10;")
	f.Add("1. \n-\t\t```\n>\t~~~\r\n&lt;")
	f.Fuzz(func(t *testing.T, s string) {
		var kept []string
		for l := range strings.SplitSeq(s, "\n") {
			if !isFenceLine(l) {
				kept = append(kept, l)
			}
		}
		got := MarkdownText(s)
		if want := strings.Join(kept, "\n"); strings.Count(got, "\n") != strings.Count(want, "\n") || !strings.ContainsAny(s, `\&`) && got != want {
			t.Errorf("MarkdownText(%q) = %q", s, got)
		}
	})
}
