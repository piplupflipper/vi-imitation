package snippet

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// show は、展開した結果を、入力位置を移る順に [番号:既定の文字列] の形で並べた文字列にする。テキストの中の位置も付ける。
func show(x Expansion) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%q", x.Text)
	for _, s := range x.Stops {
		fmt.Fprintf(&b, " %d@%d%q", s.Number, s.Start, x.Text[s.Start:s.End])
		if s.Parent >= 0 {
			fmt.Fprintf(&b, "<%d", x.Stops[s.Parent].Number)
		}
	}
	return b.String()
}

// 本文の書式を読み、入れるテキストと、移る順の入力位置にする。
//
// req: FR-494
func TestExpand(t *testing.T) {
	for _, c := range []struct{ name, body, want string }{
		{"入力位置が無ければ、終わりが最後の入力位置", "<br>", `"<br>" 0@4""`},
		{"空", "", `"" 0@0""`},
		{"番号だけ", `<a href="$1">$2</a>`, `"<a href=\"\"></a>" 1@9"" 2@11"" 0@15""`},
		{"波括弧の番号", "**${1}** $0", `"**** " 1@2"" 0@5""`},
		{"既定の文字列", `[${1:text}](${2:url}) ${0}`, `"[text](url) " 1@1"text" 2@7"url" 0@12""`},
		{"最後の入力位置の既定の文字列", "a${0:b}c", `"abc" 0@1"b"`},
		{"番号の順に並べ、0 は最後", "$0 $10 $2", `"  " 2@2"" 10@1"" 0@0""`},
		{"最後の番号が終わりにあれば、最後の入力位置を足さない", "> ${1}", `"> " 1@2""`},
		{"終わりにある既定の文字列の後ろには足す", "x${1:y}", `"xy" 1@1"y" 0@2""`},
		{"選択肢は先頭の値", "- [${1| ,x|}] ${2:text}", `"- [ ] text" 1@3" " 2@6"text" 0@10""`},
		{"選択肢のエスケープ", `${1|a\,b\|c\\,d|}.`, `"a,b|c\\." 1@0"a,b|c\\" 0@7""`},
		{"空の選択肢", "${1||}.", `"." 1@0"" 0@1""`},
		{"同じ番号の 2 か所目", `$3>$3<`, `"><" 3@0"" 0@2""`},
		{"同じ番号は既定の文字列を写す", "${1:foo} $1 ${1:bar}", `"foo foo foo" 1@0"foo" 0@11""`},
		{"後ろに書いた既定の文字列も使う", "$1 ${1:foo}", `"foo foo" 1@0"foo" 0@7""`},
		{"自分を含む既定の文字列", "${1:a$1b}", `"ab" 1@0"ab" 0@2""`},
		{"入れ子", "${1:a ${2:b} c}$0", `"a b c" 1@0"a b c" 2@2"b"<1 0@5""`},
		{"入れ子の写しは入力位置にしない", "${1:${2:x}}$1", `"xx" 1@0"x" 2@0"x"<1 0@2""`},
		{"エスケープ", `\$1 \} \\ \n ${1:\}}`, `"$1 } \\ \\n }" 1@10"}" 0@11""`},
		{"ただの文字の $ と }", "$$ $ } a$", `"$$ $ } a$" 0@9""`},
		{"全角の文字", "「${1:既定}」", `"「既定」" 1@3"既定" 0@12""`},
		{"改行をそろえ、制御文字を捨てる", "a\r\nb\rc\x1b\x00d", `"a\nb\ncd" 0@6""`},
	} {
		t.Run(c.name, func(t *testing.T) {
			sn, err := Parse(c.body)
			if err != nil {
				t.Fatal(err)
			}
			if got := show(sn.Expand(Layout{})); got != c.want {
				t.Errorf("Parse(%q)\n got %s\nwant %s", c.body, got, c.want)
			}
		})
	}
}

// 読めない本文は誤りになり、変数と変換は ErrUnsupported で見分けられる。
//
// req: FR-494
func TestParseErrors(t *testing.T) {
	for _, c := range []struct {
		body        string
		unsupported bool
	}{
		{"$TM_FILENAME", true},
		{"a ${TM_FILENAME} b", true},
		{"${TM_FILENAME:x}", true},
		{"${1:$CLIPBOARD}", true},
		{"${1/a/b/}", true},
		{"${", false},
		{"${}", false},
		{"${1", false},
		{"${1:a", false},
		{"${1:a ${2:b}", false},
		{"${1|a,b", false},
		{"${1|a,b|", false},
		{"${1|a,b|x}", false},
		{"${1?}", false},
		{"$12345678901234567890", false},
		{strings.Repeat("${1:", 100) + strings.Repeat("}", 100), false},
	} {
		_, err := Parse(c.body)
		if err == nil || errors.Is(err, ErrUnsupported) != c.unsupported {
			t.Errorf("Parse(%q) = %v; want 扱わない書式かが %v の誤り", c.body, err, c.unsupported)
		}
	}
}

// 言語サーバーの本文では、知らない名前の変数を、名前を入れて読む。入力位置の中では文字だけ、外では、番号のある入力位置の後、$0 の前に
// 移る入力位置にする。変数を使わない本文は Parse と同じに読む。
//
// req: FR-496
func TestParseServer(t *testing.T) {
	const a, b = "1000000000", "1000000001" // 変数の入力位置の番号
	for _, c := range []struct{ name, body, want string }{
		{"入力位置の中（SCSS の mixin）", "foo(${1:$a}, ${2:$b})", `"foo(a, b)" 1@4"a" 2@7"b" 0@9""`},
		{"- を含む名前と、可変の引数", "foo(${1:$my-color}, ${2:$rest...})", `"foo(my-color, rest...)" 1@4"my-color" 2@14"rest..." 0@22""`},
		{"入力位置の中の、波括弧の名前と既定", "${1:${a} ${b:x}}", `"a x" 1@0"a x" 0@3""`},
		{"入力位置の中の、既定の中の入力位置", "${1:${a:x$2}}", `"x" 1@0"x" 2@1""<1`},
		{"外は、番号の後、$0 の前", "$b $0 ${a} $1", `"b  a " 1@5"" ` + a + `@0"b" ` + b + `@3"a" 0@2""`},
		{"$0 が無い", "f($a)", `"f(a)" ` + a + `@2"a" 0@4""`},
		{"同じ名前の 2 か所目は文字だけ", "$a $a ${1:$a}", `"a a a" 1@4"a" ` + a + `@0"a" 0@5""`},
		{"既定の文字列", "${a:x y}.", `"x y." ` + a + `@0"x y" 0@4""`},
		{"空の既定", "${a:}.", `"." ` + a + `@0"" 0@1""`},
		{"後ろに書いた既定も使う", "$a ${a:x}", `"x x" ` + a + `@0"x" 0@3""`},
		{"変数の既定の中の変数は文字だけ", "${a:<$b>}", `"<b>" ` + a + `@0"<b>" 0@3""`},
		{"変数の表の名前に続く文字があれば別の名前", "$UUIDs", `"UUIDs" ` + a + `@0"UUIDs" 0@5""`},
		{"エスケープ", `rgb(\$color, ${1:\$a})`, `"rgb($color, $a)" 1@12"$a" 0@15""`},
		{"選択肢の中の $", "${1|$a,b|}", `"$a" 1@0"$a" 0@2""`},
		{"変数の無い本文", "$$ ${1:a ${2:b}}$0", `"$$ a b" 1@3"a b" 2@5"b"<1 0@6""`},
	} {
		sn, err := ParseServer(c.body)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if got := show(sn.Expand(Layout{})); got != c.want {
			t.Errorf("%s: ParseServer(%q)\n got %s\nwant %s", c.name, c.body, got, c.want)
		}
	}
	for _, c := range []struct {
		body        string
		unsupported bool
	}{
		{"$TM_FILENAME", true},
		{"${TM_FILENAME:x}", true},
		{"${1:$CLIPBOARD}", true},
		{"${a:$UUID}", true},
		{"$CURRENT_YEAR", true},
		{"$TM_DIRECTORY_BASE", true}, // VS Code の表にだけある名前
		{"${1/a/b/}", true},
		{"${a/x/y/}", true},
		{"${1:${a/x/y/}}", true},
		{"${a", false},
		{"${a:x", false},
		{"${a?}", false},
		{strings.Repeat("${a:", 100) + strings.Repeat("}", 100), false},
	} {
		if _, err := ParseServer(c.body); err == nil || errors.Is(err, ErrUnsupported) != c.unsupported {
			t.Errorf("ParseServer(%q) = %v; want 扱わない書式かが %v の誤り", c.body, err, c.unsupported)
		}
	}
	// 設定のスニペットの読み方（Parse）は、知らない名前も扱わない。
	for _, body := range []string{"$a", "${a}", "${a:x}", "${1:$a}"} {
		if _, err := Parse(body); !errors.Is(err, ErrUnsupported) {
			t.Errorf("Parse(%q) = %v; want ErrUnsupported", body, err)
		}
	}
}

// 既定の文字列の写しを重ねて指数で延びる本文は、展開せずに誤りにする。
//
// req: FR-494
func TestParseBomb(t *testing.T) {
	var b strings.Builder
	for i := 1; i <= 40; i++ {
		fmt.Fprintf(&b, "${%d:x$%d$%d}", i, i+1, i+1)
	}
	if _, err := Parse(b.String()); err == nil {
		t.Error("誤りにならない")
	}
}

// 文字を入れない写しを重ねた本文（テキストの大きさの上限に当たらない）も、たどる部分の数の上限で止めて誤りにする。
// 短い本文でも仕事の量は 1 段ごとに 2 倍になるので、上限が無いと終わらない。時間でなく、たどった数で確かめる。
//
// req: FR-494
func TestParseEmptyBomb(t *testing.T) {
	body := func(n int) string {
		var b strings.Builder
		for i := 1; i <= n; i++ {
			fmt.Fprintf(&b, "${%d:$%d$%d}", i, i+1, i+1)
		}
		return b.String()
	}
	for _, n := range []int{20, 40, 1000} {
		p := &parser{src: body(n), sn: &Snippet{defaults: map[int][]node{}}}
		nodes, err := p.sequence(0)
		if err != nil {
			t.Fatal(err)
		}
		p.sn.nodes = nodes
		// 上限を超えたら、戻る途中の各段で 1 つずつ数えるだけで終わる。段の数は、番号の数までである。
		if r := p.sn.render(); !r.over || r.visited > maxNodes+n+1 {
			t.Errorf("n=%d: over=%v、たどった数 %d", n, r.over, r.visited)
		}
		if _, err := Parse(body(n)); err == nil || errors.Is(err, ErrUnsupported) {
			t.Errorf("n=%d: Parse = %v", n, err)
		}
	}
	if _, err := Parse(body(8)); err != nil {
		t.Errorf("小さい重なりが誤りになる: %v", err)
	}
}

// 2 行目以降を確定した行の字下げに合わせ、タブ文字を字下げの 1 段にする。入力位置は、書き直した後の位置を指す。
//
// req: FR-494
func TestExpandLayout(t *testing.T) {
	spaces := Layout{Base: 2, Width: 4, Indent: func(w int) string { return strings.Repeat(" ", w) }, Tab: "    "}
	tabs := Layout{Base: 8, Width: 4, Indent: func(w int) string {
		return strings.Repeat("\t", w/8) + strings.Repeat(" ", w%8)
	}, Tab: "\t"}
	for _, c := range []struct {
		name, body string
		l          Layout
		want       string
	}{
		{"スペース", "<p>\n\t$1\n</p>", spaces, `"<p>\n      \n  </p>" 1@10"" 0@17""`},
		{"タブ文字と、段の幅の違い", "<p>\n\t$1\n</p>", tabs, `"<p>\n\t    \n\t</p>" 1@9"" 0@15""`},
		{"2 段", "a\n\t\tb", spaces, `"a\n          b" 0@13""`},
		{"空の行には字下げを足さない", "a\n\nb", spaces, `"a\n\n  b" 0@6""`},
		{"入力位置だけの行には足す", "a\n$1\nb", spaces, `"a\n  \n  b" 1@4"" 0@8""`},
		{"行の途中のタブ文字", "a\t$1b", spaces, `"a    b" 1@5"" 0@6""`},
		{"1 行目の先頭のタブ文字", "\ta\n\tb", spaces, `"    a\n      b" 0@13""`},
		{"字下げのタブ文字の間の入力位置", "a\n$1\tb", spaces, `"a\n      b" 1@4"" 0@9""`},
		{"行をまたぐ既定の文字列", "${1:a\n\tb}c", spaces, `"a\n      bc" 1@0"a\n      b" 0@10""`},
		{"字下げを渡さない", "a\n\t$1b", Layout{}, `"a\n\tb" 1@3"" 0@4""`},
	} {
		t.Run(c.name, func(t *testing.T) {
			sn, err := Parse(c.body)
			if err != nil {
				t.Fatal(err)
			}
			if got := show(sn.Expand(c.l)); got != c.want {
				t.Errorf("%q\n got %s\nwant %s", c.body, got, c.want)
			}
		})
	}
}

// どんな本文でも、読めれば、入力位置はテキストの中の文字の境目を指し、最後の入力位置がある。
func FuzzParse(f *testing.F) {
	for _, s := range []string{"${1:a ${2|x,y|}}\n\t$0", `\$${3}$3`, "全\t$1角\r\n", "$a", "${1/x/y/}"} {
		f.Add(s)
	}
	l := Layout{Base: 3, Width: 2, Indent: func(w int) string { return strings.Repeat(" ", w) }, Tab: "  "}
	f.Fuzz(func(t *testing.T, body string) {
		sn, err := ParseServer(body) // Parse が読める本文は、すべて同じに読む
		if err != nil {
			if _, perr := Parse(body); perr == nil {
				t.Fatalf("%q: Parse だけが読める: %v", body, err)
			}
			return
		}
		x := sn.Expand(l)
		bounds := []int{len(x.Text)}
		for i := range x.Text {
			bounds = append(bounds, i)
		}
		if len(x.Stops) == 0 {
			t.Fatal("入力位置が無い")
		}
		for _, s := range x.Stops {
			if s.Start > s.End || !slices.Contains(bounds, s.Start) || !slices.Contains(bounds, s.End) {
				t.Fatalf("%q: 入力位置 %+v が %q の文字の境目でない", body, s, x.Text)
			}
		}
	})
}
