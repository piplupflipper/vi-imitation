package command

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command/target"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/input"
)

// このファイルの表の期待値は、sandwichCases と同じく、Neovim 0.12.5 と vim-sandwich（74cf93d58ccc567d8e2310a69860f1b93af19403）の
// 既定の設定で、keys を feedkeys(keys, "xt") で入力した結果である（2026-12-24）。ただし、本体が持たないタグ（t、T）と空の行（<CR>）の
// レシピは外した。vim-sandwich と意図して変えた点のケースは、ownSurroundCases にある。

// autoCases は、sdb と srb（FR-485）である。
var autoCases = []surroundCase{
	{"[foo(b|ar)baz]", "sdb", "[foobarbaz]", "0:4"},
	{"[foo(b|ar)baz]", "2sdb", "foo(bar)baz", "0:0"},
	{"[foo(b|ar)baz]", "3sdb", "[foo(bar)baz]", "0:6"},
	{"[foo(b|ar)baz]", "srb{", "[foo{bar}baz]", "0:5"},
	{"[foo(b|ar)baz]", "2srb{", "{foo(bar)baz}", "0:1"},
	{"[foo(b|ar)baz]", "srb\"", "[foo\"bar\"baz]", "0:5"},
	{"[foo(b|ar)baz]", "sdb.", "foobarbaz", "0:0"},
	{"[a(b[c(d|)])]", "2sdb.", "a(bc(d))", "0:0"},
	{"[a(b[c(d|)])]", "sdb2.", "[ab[cd]]", "0:2"},
	{"[a(b[c(d|)])]", "srb<lt>u", "[a(b[c(d)])]", "0:6"},
	{"\"it's (a|b)\"", "sdb", "\"it's ab\"", "0:6"},
	{"\"it's a|b\"", "sdb", "it's ab", "0:0"},
	{"f(\"a|b\", c)", "2sdb", "f\"ab\", c", "0:1"},
	{"{\n  a|b\n}", "sdb", "\n  ab\n", "0:0"},
	{"a <b |c> d", "sdb", "a b c d", "0:2"},
	{"a <\nb| c> d", "sdb", "a <\nb c> d", "1:1"},
	{"(日|本)", "sdb", "日本", "0:0"},
	{"no| pair", "sdb", "no pair", "0:2"},
	{"|(ab)", "sdb", "ab", "0:0"},
	{"(ab|)", "sdb", "ab", "0:0"},
	{"(|)", "sdb", "", "0:0"},
}

// countCases は、sa の前の回数（FR-487）である。
var countCases = []surroundCase{
	{"foo b|ar baz", "2saiw([", "foo [(bar)] baz", "0:6"},
	{"foo b|ar baz", "sa2iw(", "foo (bar )baz", "0:5"},
	{"foo b|ar baz", "2sa2iw([", "foo [(bar )]baz", "0:6"},
	{"foo b|ar baz", "2saiw((", "foo ((bar)) baz", "0:6"},
	{"foo b|ar baz", "3saiw([\"", "foo \"[(bar)]\" baz", "0:7"},
	{"|foo bar baz", "2saiw([W.", "[(foo)] [(bar)] baz", "0:10"},
	{"|foo bar baz", "2saiw([u", "foo bar baz", "0:0"},
	{"a|b\ncd", "2saj([", "[\n(\nab\ncd\n)\n]", "2:0"},
	{"  a|b\n  cd", "2saj(\"", "\"  (\n  ab\n  cd\n  )\"", "1:2"},
	{"  a|b\n  cd", "2saj\"(", "  (\n  \"ab\n  cd\"\n  )", "1:3"},
	{"  a|b\n  cd", "3saj([\"", "\"  [\n  (\n  ab\n  cd\n  )\n  ]\"", "2:2"},
	{"  a|b\n  cd", "3saj(\"[", "[\n\"  (\n  ab\n  cd\n  )\"\n  ]", "2:2"},
	{"  a|b\n  cd", "2saj\"'", "  '\"ab\n  cd\"'", "0:4"},
	// . に付けた回数は、対象の回数を置き換える。
	{"|foo bar baz", "saiw(W2.", "(foo) (bar )baz", "0:7"},
}

// inputCases は、囲みの文字の f、F、i、I（FR-488）である。
var inputCases = []surroundCase{
	{"a|rg", "saiwffunc<CR>", "func(arg)", "0:5"},
	{"a|rg", "2saiwffunc<CR>[", "[func(arg)]", "0:6"},
	{"a|rg", "2saiw[ffunc<CR>", "func([arg])", "0:6"},
	{"|foo bar", "saiwffn<CR>W.", "fn(foo) fn(bar)", "0:11"},
	{"|foo bar", "saiwffn<CR>u", "foo bar", "0:0"},
	{"func1(fu|nc2(arg))", "sdf", "func1(arg)", "0:6"},
	{"func1(fu|nc2(arg))", "sdF", "func2(arg)", "0:0"},
	{"func1(func2(a|rg))", "sdf", "func1(arg)", "0:6"},
	{"func1(func2(a|rg))", "2sdf", "func2(arg)", "0:0"},
	{"func1(func2(a|rg))", "sdF", "func1(arg)", "0:6"},
	{"func1(func2|(arg))", "sdF", "func2(arg)", "0:0"},
	{"x.y_1(a|, b)", "sdf", "x.a, b", "0:2"},
	{"x + (a|, b)", "sdf", "x + (a, b)", "0:6"},
	{"f((a|))", "sdf", "(a)", "0:0"},
	{"あf(a|)", "sdf", "あa", "0:3"},
	{"f(a, |b)", "srf[", "[a, b]", "0:1"},
	{"f(a, |b)", "srfg<CR>", "ga, bg", "0:1"},
	{"f(a, |b)", "srffg<CR>", "g(a, b)", "0:2"},
	{"f(a, |b)", "srFfg<CR>", "g(a, b)", "0:2"},
	{"f(\n  a|,\n  b\n)", "sdf", "\n  a,\n  b\n", "0:0"},
	{"(f(a|))", "sdf.", "(a)", "0:1"},
	{"(a|b)", "sr(ffn<CR>", "fn(ab)", "0:3"},
	{"(a|b)", "srbffn<CR>", "fn(ab)", "0:3"},

	{"w|ord", "saiwifoo<CR>bar<CR>", "foowordbar", "0:3"},
	{"w|ord", "saiwi<CR>bar<CR>", "wordbar", "0:0"},
	{"w|ord", "saiwifoo<CR><CR>", "fooword", "0:3"},
	{"w|ord a", "saiwi<lt>b><CR><lt>/b><CR>W.", "<b>word</b> <b>a</b>", "0:15"},
	{"w|ord a", "saiwi1<CR>2<CR>WsaiwI", "1word2 1a2", "0:8"},
	{"foow|ordbar", "sdifoo<CR>bar<CR>", "word", "0:0"},
	{"foow|ordbar", "srifoo<CR>bar<CR>(", "(word)", "0:1"},
	{"foow|ordbar", "srifoo<CR>bar<CR>i1<CR>2<CR>", "1word2", "0:1"},
	// 入力は、正規表現でなく文字列そのものとして探す。
	{"fxow|ordb.r", "sdif.o<CR>b.r<CR>", "fxowordb.r", "0:4"},
	{"1a2 1|b2", "sdi1<CR>2<CR>0.", "a b", "0:0"},
	{"1a2 1|b2", "sdi1<CR>2<CR>0sdI", "a b", "0:0"},
	{"xa|bx", "sdix<CR>x<CR>", "ab", "0:0"},
	{"|foow foox bar", "sdifoo<CR>bar<CR>", "w foox ", "0:0"},
	{"a **b|** c", "sdi**<CR>**<CR>", "a b c", "0:2"},
	{"(a|b)", "sr(i1<CR>2<CR>", "1ab2", "0:1"},
	{"(a|b)", "srbi1<CR>2<CR>", "1ab2", "0:1"},
	{"foo |bar baz", "2saiwffn<CR>fgn<CR>", "foo gn(fn(bar)) baz", "0:10"},
	{"foo |bar baz", "2saiwia<CR>b<CR>I", "foo aabarbb baz", "0:6"},
}

// objectCases は、テキストオブジェクトの ib、ab、is、as（FR-486）である。
var objectCases = []surroundCase{
	{"[foo(b|ar)baz]", "dib", "[foo()baz]", "0:5"},
	{"[foo(b|ar)baz]", "dab", "[foobaz]", "0:4"},
	{"[foo(b|ar)baz]", "d2ib", "[]", "0:1"},
	{"[foo(b|ar)baz]", "2dab", "", "0:0"},
	{"[foo(b|ar)baz]", "cibX<Esc>", "[foo(X)baz]", "0:5"},
	{"[foo(b|ar)baz]", "yibP", "[foo(barbar)baz]", "0:7"},
	{"[foo(b|ar)baz]", "dab.", "", "0:0"},
	{"[foo(b|ar)baz]", "dis[", "[]", "0:1"},
	{"[foo(b|ar)baz]", "das]", "", "0:0"},
	{"f(a \"b|\" c)", "dib", "f(a \"\" c)", "0:5"},
	{"f(a \"b|\" c)", "dab", "f(a  c)", "0:4"},
	{"f(a \"b|\" c)", "das\"", "f(a  c)", "0:4"},
	{"{\n  a|b\n}", "dib", "{\n  \n}", "1:1"},
	{"{\n  a|b\n}", "dis{", "{\n  \n}", "1:1"},
	{"{\n  a|b\n}", "das{", "", "0:0"},
	{"x\n{\na|\n}\ny", "das{", "x\n\ny", "1:0"},
	{"(\n  a|b\n)", "dib", "()", "0:1"},
	{"(\n  a|b\n)", "cibX<Esc>", "(X)", "0:1"},
	{"{\n  a|b\n  }", "cibX<Esc>", "{\n  X\n  }", "1:2"},
	{"g(f(a|b))", "disf", "g(f())", "0:4"},
	{"g(f(a|b))", "dasf", "g()", "0:2"},
	{"g(f(a|b))", "dasF", "g()", "0:2"},
	{"g(f(a|b))", "d2asf", "", "0:0"},
	{"xa|bx", "disx", "xx", "0:1"},
	{"xa|bx", "dasix<CR>x<CR>", "", "0:0"},
	{"1ab|2 1cd2", "disi1<CR>2<CR>W.", "12 12", "0:4"},
	{"foo (b|ar)", "saib[", "foo ([bar])", "0:6"},
	{"foo (b|ar)", "saab[", "foo [(bar)]", "0:5"},
	{"foo (b|ar)", "2saib[\"", "foo (\"[bar]\")", "0:7"},

	{"[foo(b|ar)baz]", "vibd", "[foo()baz]", "0:5"},
	{"[foo(b|ar)baz]", "vabd", "[foobaz]", "0:4"},
	{"[foo(b|ar)baz]", "vibibd", "[]", "0:1"},
	{"[foo(b|ar)baz]", "vababd", "", "0:0"},
	{"[foo(b|ar)baz]", "vibabd", "[foobaz]", "0:4"},
	{"[foo(b|ar)baz]", "v2ibd", "[]", "0:1"},
	{"[foo(b|ar)baz]", "vis[d", "[]", "0:1"},
	{"[foo(b|ar)baz]", "vas(d", "[foobaz]", "0:4"},
	{"[(|a)]", "vibd", "[]", "0:1"},
	{"[(a\nb|c\nd)]", "Vibd", "[()]", "0:2"},
	{"g(f(a|b, c))", "visfd", "g(f())", "0:4"},
	{"g(f(a|b, c))", "vasfd", "g()", "0:2"},
	{"(\n  a|b\n)", "vibd", "()", "0:1"},
	{"1ab|c2", "visi1<CR>2<CR>d", "12", "0:1"},
	{"1ab|c2", "vasi1<CR>2<CR>d", "", "0:0"},
}

// ownObjectCases は、囲みのテキストオブジェクトで、vim-sandwich と意図して変えた点のケースである。期待値は設計から決めた。
var ownObjectCases = []surroundCase{
	// < は、カーソルの行の中だけで、入れ子を数えて探す（vim-sandwich は入れ子を数えず、a<b までを選ぶ）。
	{"a|b<<c>>", "dib", "ab<<c>>", "0:1"},
	{"<|a<b>c>", "dib", "<>", "0:1"},
	// 中身の無い囲みも、最も近い囲みである。cib は中への入力になり、dib は何も消さない（vim-sandwich は外側の […] の中身を消す）。
	{"[foo(|)]", "dib", "[foo()]", "0:5"},
	{"[foo(|)]", "cibX<Esc>", "[foo(X)]", "0:5"},
	{"[foo(b|ar)baz]", "dib.", "[foo()baz]", "0:5"},
	{"{|\n}", "cibX<Esc>", "{X\n}", "0:1"},
	{"[foo(|)]", "vibd", "[]", "0:1"},
	// 1 文字の引数も選べる（vim-sandwich は失敗する）。
	{"f(|a)", "disf", "f()", "0:2"},
	// 閉じの前の行の、行末の空白は選ばない。
	{"{\n  |a  \n}", "cibX<Esc>", "{\n  X  \n}", "1:2"},
	// 囲みが見つからなければ、何も変えない（vim-sandwich の gUib などは、カーソルの文字に働く）。
	{"a|b", "gUib", "ab", "0:1"},
	{"a|b", "saib(", "ab", "0:1"},
	{"a|b", "cib<Esc>", "ab", "0:1"},
	{"(f|oo)", "dis<CR>", "(foo)", "0:2"},
	// 行単位の選択からの ab は、選んだ行の終わりにある閉じを含められる。
	{"{x\n|y}", "Vabd", "", "0:0"},
}

// visualSurroundCases は、ビジュアルモードの sa、sd、sr（FR-484）である。
var visualSurroundCases = []surroundCase{
	{"foo |bar baz", "vesa(", "foo (bar) baz", "0:5"},
	{"foo |bar baz", "ve2sa([", "foo [(bar)] baz", "0:6"},
	{"foo |bar baz", "vesaffn<CR>", "foo fn(bar) baz", "0:7"},
	{"foo |bar baz", "vesaia<CR>b<CR>", "foo abarb baz", "0:5"},
	{"foo |bar baz", "ve2saffn<CR>(", "foo (fn(bar)) baz", "0:8"},
	{"|([a]) b", "v%2srffn<CR>{", "fn({a}) b", "0:4"},
	{"|foo bar", "vesa(W.", "(foo) (bar)", "0:7"},
	{"|foo bar", "vesa(u", "foo bar", "0:0"},
	{"|ab\ncd\nef", "vjsa(", "(ab\nc)d\nef", "0:1"},
	{"|ab\ncd", "v$sa(", "(ab)\ncd", "0:1"},
	{"|ab\ncd", "Vsa(", "(\nab\n)\ncd", "1:0"},
	{"  |ab\n    cd\nef", "Vjsa{", "  {\n  ab\n    cd\n    }\nef", "1:2"},
	{"  |ab\n    cd\nef", "Vjsa\"", "  \"ab\n    cd\"\nef", "0:3"},
	{"|ab\ncd\nef", "Vj2sa([", "[\n(\nab\ncd\n)\n]\nef", "2:0"},
	{"|ab\ncd\nef", "Vsaffn<CR>", "fn(\nab\n)\ncd\nef", "1:0"},
	{"|ab\ncd\nef", "Vsa(jj.", "(\nab\n)\n(\ncd\n)\nef", "4:0"},
	{"|あい う", "vesa(", "(あい) う", "0:1"},
	{"|(foo) bar", "v%sd", "foo bar", "0:0"},
	{"|(foo) bar", "v%sr[", "[foo] bar", "0:1"},
	{"|(foo) bar", "v%srffn<CR>", "fn(foo) bar", "0:3"},
	{"|( foo ) bar", "v%sd", " foo  bar", "0:1"},
	{"x |(foo) bar", "hvf)lsd", "x(foo)bar", "0:1"},
	{"|([foo]) bar", "v%2sd", "foo bar", "0:0"},
	{"|([foo]) bar", "v%2sr{<lt>", "{<foo>} bar", "0:2"},
	{"|\"foo\" bar", "vf\"sd", "foo bar", "0:0"},
	{"|xfoox bar", "vesd", "foo bar", "0:0"},
	{"|fn(foo) bar", "vf)sd", "foo bar", "0:0"},
	{"|fn(foo) bar", "vf)sr[", "[foo] bar", "0:1"},
	{"|fn(foo) bar", "vf)srfg<CR>", "g(foo) bar", "0:2"},
	{"|fn(foo) bar", "vf)srffg<CR>", "fg(foo) bar", "0:3"},
	{"|  foo   bar", "v5lsd", " foo  bar", "0:1"},
	{"|(a) (b)", "v$sd", "a) (b", "0:0"},
	{"|(foo) (bar)", "v%sdW.", "foo bar", "0:4"},
	{"|(foo) bar", "v%sdu", "(foo) bar", "0:0"},
	{"|(foo) bar", "v%sr[u", "(foo) bar", "0:0"},
	{"|(a\nb)", "vj$sd", "a\nb", "0:0"},
	{"|foo", "v$sd", "foo", "0:2"},
	{"|(foo)\nx", "Vsd", "foo\nx", "0:0"},
	{"|(foo)\nx", "Vsr[", "[foo]\nx", "0:1"},
	{"  |(foo)\nx", "Vsd", "  foo\nx", "0:2"},
	{"|(\nfoo\n)", "Vjjsd", "foo", "0:0"},
	{"|(\nfoo\n)", "Vjjsr[", "[\nfoo\n]", "1:0"},
	{"|  {\n    foo\n  }\nx", "Vjjsd", "    foo\nx", "0:4"},
	{"|  {\n    foo\n  }\nx", "Vjjsdu", "  {\n    foo\n  }\nx", "0:2"},
	{"|{\n[\na\n]\n}", "Vjjjj2sd", "a", "0:0"},
	{"|\"\nfoo\n\"", "Vjjsd", "\nfoo\n", "0:0"},
}

// runSurroundCases は、表の各ケースのキーを打ち、バッファ、カーソル、モードを比べる。
func runSurroundCases(t *testing.T, cases []surroundCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(fmt.Sprintf("%q/%s", tc.text, tc.keys), func(t *testing.T) {
			s := setup(t, tc.text)
			feedKeys(s, tc.keys)
			if got := s.buf.Text(); got != tc.want {
				t.Errorf("text = %q, want %q", got, tc.want)
			}
			if got := s.Cursor().String(); got != tc.cursor {
				t.Errorf("cursor = %s, want %s", got, tc.cursor)
			}
			if s.Mode() != ModeNormal || s.Pending() {
				t.Errorf("mode = %v, Pending = %v", s.Mode(), s.Pending())
			}
		})
	}
}

// sdb と srb は、カーソルに最も近い囲みを対象にする。時間切れで sd に決めた後の b も、同じ意味である。
//
// req: FR-485
func TestSurroundAuto(t *testing.T) {
	runSurroundCases(t, autoCases)
	s := setup(t, "[a(b|)]")
	feedKeys(s, "sd")
	s.Flush()
	feedKeys(s, "b")
	if got := s.buf.Text(); got != "[ab]" {
		t.Errorf("sd、時間切れ、b = %q", got)
	}
	feedKeys(s, ".")
	if got := s.buf.Text(); got != "ab" {
		t.Errorf("その後の . = %q", got)
	}
}

// sa の前の回数は囲む回数で、対象の前の回数は対象の回数である。
//
// req: FR-487
func TestSurroundCount(t *testing.T) { runSurroundCases(t, countCases) }

// 囲みの文字の f、F、i、I は、入力欄で文字列を聞き、関数の呼び出しと任意の文字列を囲みにする。
//
// req: FR-488
func TestSurroundInput(t *testing.T) { runSurroundCases(t, inputCases) }

// ib と ab は最も近い囲み、is と as は指定した文字の囲みを選ぶ。ビジュアルモードでは、選択を外へ広げる。
//
// req: FR-486
func TestSurroundObject(t *testing.T) {
	runSurroundCases(t, slices.Concat(objectCases, ownObjectCases))
}

// ビジュアルモードの sa は選択を囲み、sd と sr は選択の両端の囲みを消すか替える。
//
// req: FR-484
func TestVisualSurround(t *testing.T) { runSurroundCases(t, visualSurroundCases) }

// 囲みの操作は、どれも 1 回の u で戻り、. で繰り返せる値になる。無名のレジスターは変えない。
//
// req: FR-484, FR-485, FR-487, FR-488
func TestSandwichUndoUnit(t *testing.T) {
	for _, keys := range []string{
		"sdb", "srb[", "2saiw([", "2saj(\"", "saiwffn<CR>", "sdf", "srffn<CR>", "vesa(", "Vj2sa([", "V2sd", "V2sr[{", "saib[", "Vsd",
	} {
		t.Run(keys, func(t *testing.T) {
			const text = "{(f(foo))}\nbar"
			s := setup(t, "{(f(f|oo))}\nbar")
			s.registers.history = []Register{{Text: "U", filled: true}}
			feedKeys(s, keys)
			if s.buf.Text() == text {
				t.Fatalf("%s が何も変えなかった", keys)
			}
			if s.dot == nil {
				t.Error("ドットリピートの対象になっていない")
			}
			if unnamed, _ := s.registers.Get(0); unnamed.Text != "U" {
				t.Errorf("無名のレジスターが %q に変わった", unnamed.Text)
			}
			feedKeys(s, "u")
			if got := s.buf.Text(); got != text {
				t.Errorf("u の後 = %q, want %q", got, text)
			}
		})
	}
}

// externalEdit は、利用者の操作でない編集（拡張機能か、ほかの client の編集）を適用し、カーソルと選択をずらす（internal/editor の applyExternal）。
func externalEdit(t *testing.T, s *State, r buffer.Range, text string) {
	t.Helper()
	ed := buffer.Edit{Range: r, Text: text}
	if _, err := s.buf.Apply(buffer.Transaction{BaseVersion: s.buf.Version(), Edits: []buffer.Edit{ed}}); err != nil {
		t.Fatal(err)
	}
	s.ShiftPositions(func(p buffer.Position) (buffer.Position, bool) {
		return ShiftPosition(p, ed), r.Start.Less(p) && p.Less(r.End)
	})
}

// 入力欄を出している間に本文が外から変わっても、ずらした後のカーソルと選択から対象を求め直し、前の位置の文字を変えない。
// 検索のパターンの入力の間も、選択をずらす。
//
// req: FR-488
func TestSurroundInputExternalEdit(t *testing.T) {
	rng := func(l1, b1, l2, b2 int) buffer.Range { return buffer.Range{Start: pos(l1, b1), End: pos(l2, b2)} }
	tests := []struct {
		name, text, before string
		edit               buffer.Range
		insert, after      string
		want               string
	}{
		{"前に行が増える", "x\nfoo |bar", "saiwf", rng(0, 0, 0, 0), "new\n", "fn<CR>", "new\nx\nfoo fn(bar)"},
		{"同じ行の前が伸びる", "foo |bar", "saiwf", rng(0, 0, 0, 0), "あ ", "fn<CR>", "あ foo fn(bar)"},
		{"2 つの入力の間", "foo |bar", "saiwi1<CR>", rng(0, 0, 0, 4), "", "2<CR>", "1bar2"},
		{"消す囲みの前", "a 1b|2", "sdi1<CR>", rng(0, 0, 0, 2), "xyz\n", "2<CR>", "xyz\nb"},
		{"消す囲みが無くなる", "a 1b|2", "sdi1<CR>", rng(0, 2, 0, 3), "", "2<CR>", "a b2"},
		{"替える囲みが別の囲みになる", "x (a|)", "sr(f", rng(0, 2, 0, 3), "((", "fn<CR>", "x (fn(a)"},
		{"文字単位の選択", "foo |bar baz", "vesaf", rng(0, 0, 0, 4), "", "fn<CR>", "fn(bar) baz"},
		{"行末までの選択", "x\nfoo |bar\ny", "v$saf", rng(0, 0, 1, 0), "", "fn<CR>", "foo fn(bar)\ny"},
		{"行単位の選択", "x\n|foo\nbar", "Vjsaf", rng(0, 0, 0, 1), "a\nb", "fn<CR>", "a\nb\nfn(\nfoo\nbar\n)"},
		{"選択の両端の囲み", "x |(foo) y", "v%srf", rng(0, 0, 0, 2), "", "fn<CR>", "fn(foo) y"},
		{"検索での選択の広げ", "x foo |bar baz", "v/", rng(0, 0, 0, 2), "", "baz<CR>d", "foo az"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := setup(t, tt.text)
			feedKeys(s, tt.before)
			if s.Mode() != ModeCommandLine {
				t.Fatalf("%s の後のモード = %v", tt.before, s.Mode())
			}
			externalEdit(t, s, tt.edit, tt.insert)
			feedKeys(s, tt.after)
			if got := s.buf.Text(); got != tt.want {
				t.Errorf("text = %q, want %q", got, tt.want)
			}
			if s.Mode() != ModeNormal {
				t.Errorf("mode = %v", s.Mode())
			}
		})
	}
}

// 入力欄は、問いの文と打った中身を返し、入力の間も選択を出す。取り消すと、本文、カーソル、選択、ドットリピートの対象、バージョン番号の
// どれも変えずに、始めたモードへ戻る。入力の履歴には積まない。貼り付けたテキストも入力になる。
//
// req: FR-488
func TestSurroundInputField(t *testing.T) {
	s := setup(t, "|foo bar")
	feedKeys(s, "x")
	dot, version := s.dot, s.buf.Version()
	prompt := func() string {
		p, ok := s.InputPrompt()
		if !ok {
			return "無し"
		}
		return p + s.CommandLine() + string(s.CommandLineType())
	}
	for _, tt := range []struct{ keys, want string }{
		{"saiwf", "関数名: @"},
		{"fn", "関数名: fn@"},
		{"<Esc>", "無し"},
		{"saiwi", "前の文字列: @"},
		{"a", "前の文字列: a@"},
		{"<CR>", "後ろの文字列: @"},
		{"b", "後ろの文字列: b@"},
		{"<Esc>", "無し"},
		{"sdi", "前の文字列: @"},
		{"<BS>", "無し"},
		{":", "無し"},
		{"<Esc>/", "無し"},
		{"<Esc>", "無し"},
	} {
		feedKeys(s, tt.keys)
		if got := prompt(); got != tt.want {
			t.Errorf("%s の後の入力欄 = %q, want %q", tt.keys, got, tt.want)
		}
	}
	if s.dot != dot || s.buf.Version() != version || s.Mode() != ModeNormal || s.Cursor() != pos(0, 0) {
		t.Errorf("取り消しの後: dot が変わった = %v, version %d → %d, mode %v, cursor %v", s.dot != dot, version, s.buf.Version(), s.Mode(), s.Cursor())
	}
	if cmd, search := s.Histories(s.historySize()); len(cmd)+len(search) != 0 {
		t.Errorf("履歴 = %v %v", cmd, search)
	}

	feedKeys(s, "vesaffn")
	start, end, linewise, ok := s.ShownSelection()
	if !ok || linewise || start != pos(0, 0) || end != pos(0, 1) {
		t.Errorf("入力の間の選択 = %v %v %v %v", start, end, linewise, ok)
	}
	feedKeys(s, "<Esc>")
	if a, b, _, ok := s.Selection(); !ok || a != start || b != end || s.Mode() != ModeVisual {
		t.Errorf("取り消しの後の選択 = %v %v %v, mode %v", a, b, ok, s.Mode())
	}
	feedKeys(s, "saf")
	s.Paste("g.h")
	feedKeys(s, "<CR>")
	if got := s.buf.Text(); got != "g.h(oo) bar" {
		t.Errorf("貼り付けた関数名 = %q", got)
	}
	// 入力の途中に Ex コマンドの実行を求められたら、入力を取り消してから実行する。
	feedKeys(s, "saiwf")
	s.ExecuteCommandLine("s/bar/baz/")
	if got := s.buf.Text(); got != "g.h(oo) baz" || s.Mode() != ModeNormal || prompt() != "無し" {
		t.Errorf("入力の途中の Ex コマンド = %q, mode %v, 入力欄 %s", got, s.Mode(), prompt())
	}
}

// 入力欄への貼り付けは、末尾の改行を全部捨て、途中の改行を空白 1 つにし、ほかの文字を変えない。改行では確定しない。
// マクロの記録と再生、ドットリピートでも同じ結果になる。
//
// req: FR-488
func TestSurroundInputPaste(t *testing.T) {
	tests := []struct {
		name, before, paste string
		// shown は、貼った直後の入力欄の中身である。
		shown, after, want string
	}{
		{"末尾の改行", "saiwf", "fn\n", "fn", "<CR>", "fn(word) one"},
		{"末尾の続く改行", "saiwf", "fn\n\n\n", "fn", "<CR>", "fn(word) one"},
		{"末尾の CRLF", "saiwf", "fn\r\n", "fn", "<CR>", "fn(word) one"},
		{"末尾の CR", "saiwf", "fn\r", "fn", "<CR>", "fn(word) one"},
		{"貼った後に打つ", "saiwf", "fn\n", "fn", "x<CR>", "fnx(word) one"},
		{"改行だけ", "saiwf", "\n", "", "fn<CR>", "fn(word) one"},
		{"CRLF だけ", "saiwf", "\r\n\r\n", "", "fn<CR>", "fn(word) one"},
		{"途中の改行", "saiwi", "<b>\nx", "<b> x", "<CR>c<CR>", "<b> xwordc one"},
		{"途中の CRLF", "saiwi", "<b>\r\nx\r\n", "<b> x", "<CR>c<CR>", "<b> xwordc one"},
		{"途中の続く改行", "saiwi", "a\n\nb", "a  b", "<CR>c<CR>", "a  bwordc one"},
		{"先頭の改行", "saiwi", "\na", " a", "<CR>c<CR>", " awordc one"},
		{"後ろの文字列", "saiwia<CR>", "</b>\n", "</b>", "<CR>", "aword</b> one"},
		{"ほかの文字", "saiwi", "  あ\ti  \n", "  あ\ti  ", "<CR>c<CR>", "  あ\ti  wordc one"},
		{"ビジュアルモード", "vesaf", "fn\n", "fn", "<CR>", "fn(word) one"},
		{"探す囲み", "sdi", "w\n", "w", "<CR>d<CR>", "or one"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := setup(t, "|word one")
			feedKeys(s, "qq"+tt.before)
			res := s.Paste(tt.paste)
			if _, ok := s.InputPrompt(); !ok || s.CommandLine() != tt.shown || len(res.Changes) != 0 || res.Err != nil {
				t.Fatalf("貼った後: 入力欄 %v, 中身 %q, want %q, 変更 %d, err %v", ok, s.CommandLine(), tt.shown, len(res.Changes), res.Err)
			}
			feedKeys(s, tt.after+"q")
			if got := s.buf.Text(); got != tt.want {
				t.Fatalf("text = %q, want %q", got, tt.want)
			}
			feedKeys(s, "u0@q")
			if got := s.buf.Text(); got != tt.want {
				t.Errorf("再生の後の text = %q, want %q", got, tt.want)
			}
		})
	}

	s := setup(t, "|word one")
	feedKeys(s, "saiwf")
	s.Paste("fn\n")
	feedKeys(s, "<CR>W.")
	if got, want := s.buf.Text(), "fn(word) fn(one)"; got != want {
		t.Errorf(". の後の text = %q, want %q", got, want)
	}
}

// 改行の文字のキーは、貼り付けのほかに、: への貼り付けを記録したマクロの再生が入力欄の中で続いたときと、設定のキーマップに
// 改行の文字を書いたときに、入力欄へ届く。どちらでも、本文に改行も CR も入れない。
//
// req: FR-488
func TestSurroundInputNewlineKeys(t *testing.T) {
	s := setup(t, "|word one")
	// q は「@b、: への貼り付け、<CR>」である。記録の後に b を入力欄を開く列に替えると、再生では : から後ろが入力欄に入る。
	setB := func(text string) {
		if !s.registers.Set('b', Register{Text: text}) {
			t.Fatal("レジスター b に書けない")
		}
	}
	setB("0")
	feedKeys(s, "qq@b:")
	s.Paste("a\nb\n")
	feedKeys(s, "<CR>q")
	setB("saiwf")
	feedKeys(s, "@q")
	if got, want := s.buf.Text(), ":a b(word) one"; got != want {
		t.Errorf("再生の後の text = %q, want %q", got, want)
	}

	for _, tt := range []struct{ keys, want string }{
		{"fn\r", "fn(word) one"},
		{"fn\n", "fn(word) one"},
		{"f\rn\r\n", "f n(word) one"},
	} {
		s := setup(t, "|word one")
		feedKeys(s, "saiwf")
		for _, r := range tt.keys {
			s.Feed(editcmd.Rune(r))
		}
		feedKeys(s, "<CR>")
		if got := s.buf.Text(); got != tt.want {
			t.Errorf("%q: text = %q, want %q", tt.keys, got, tt.want)
		}
	}
}

// 編集を禁止したバッファでは、囲みを変える操作を、入力欄を出す前に断る。囲みのテキストオブジェクトでのヤンクと選択は使える。
//
// req: FR-486, FR-488
func TestSurroundReadOnly(t *testing.T) {
	for _, keys := range []string{"saiwf", "2saiwf", "sdi", "sdb", "sr(f", "vesaf", "vesd"} {
		s := setup(t, "f(a|b)")
		s.buf.SetReadOnly(true)
		rs := feedKeys(s, keys)
		if err := rs[len(rs)-1].Err; !errors.Is(err, buffer.ErrReadOnly) || s.Mode() == ModeCommandLine || s.Pending() {
			t.Errorf("%s: err = %v, mode %v, Pending %v", keys, err, s.Mode(), s.Pending())
		}
	}
	s := setup(t, "f(a|b)")
	s.buf.SetReadOnly(true)
	feedKeys(s, "yisi(<CR>)<CR>")
	if got, _ := s.registers.Get(0); got.Text != "ab" {
		t.Errorf("yisi( ) = %q", got.Text)
	}
}

// 直前に i で入力した囲み（I）は、同じ Shared を使うバッファと client の間で 1 つである。
//
// req: FR-58, FR-488
func TestSurroundLastInputTakeOver(t *testing.T) {
	a := setup(t, "|foo")
	feedKeys(a, "saiwi1<CR>2<CR>")
	b := setup(t, "|bar")
	b.Attach(a.Shared)
	feedKeys(b, "saiwI")
	if got := b.buf.Text(); got != "1bar2" {
		t.Errorf("移った先の saiwI = %q", got)
	}
}

// 拡張機能の結果を待つために再生を止めている間に、別の client の操作で直前の囲みが替わっても、続きの I は止めたときの囲みを使う。
//
// req: FR-19, FR-488
func TestSurroundLastInputResume(t *testing.T) {
	// どのマクロも、途中の gD（拡張機能の操作。行を複製する）で止まる。
	for _, macro := range []string{
		"saiwi1\r2\rgDsaiwI",                    // 足した囲み
		"saiwi1\r2\rsdi1\r2\rsaiwi1\r2\rgD0sdI", // 探した囲み
	} {
		newState := func(ext Extensions) *State {
			s := New(newBuffer("foo\nbar"), input.NewParser(extKeymap(t)), testOperations)
			s.Extensions = ext
			if !s.registers.Set('a', Register{Text: macro}) {
				t.Fatal("レジスター a に書けない")
			}
			return s
		}
		// 待たずに続ける実装での結果を、期待値にする。
		sync := newState(&fakeExt{})
		if rs := feedKeys(sync, "@a"); rs[1].Err != nil {
			t.Fatalf("%q: err = %v", macro, rs[1].Err)
		}

		inner := &fakeExt{}
		s := newState(&pendingExt{inner: inner})
		r := feedKeys(s, "@a")[1]
		if !errors.Is(r.Err, ErrQueryPending) {
			t.Fatalf("%q: 再生が gD で止まらない: err = %v", macro, r.Err)
		}
		other := setup(t, "|x")
		other.Attach(s.Shared)
		feedKeys(other, "saiwi5<CR>6<CR>sdi5<CR>6<CR>")
		if r, _ = resumeAll(t, s, inner, r); r.Err != nil {
			t.Errorf("%q: 続きの err = %v", macro, r.Err)
		}
		if got, want := s.buf.Text(), sync.buf.Text(); got != want {
			t.Errorf("%q: text = %q, want %q", macro, got, want)
		}
	}
}

// 囲みを変えた結果は、足した囲みと消した囲みの位置を、変えた後のテキストの位置で知らせる。何も変えなければ知らせない。
//
// req: FR-489
func TestSurroundedResult(t *testing.T) {
	tests := []struct {
		text, keys string
		// added は、足した囲みの文字列を、位置の順でなく知らせた順に並べたもの、deleted は「位置 文字列」である。
		added, deleted []string
	}{
		{"foo |bar", "saiw(", []string{"(", ")"}, nil},
		{"foo |bar", "3saiw([\"", []string{"\"[(", ")]\""}, nil},
		{"  |a\n  b", "2saj(\"", []string{"\"  (", ")\""}, nil},
		{"  |a\n  b", "2saj\"(", []string{"(", "\"", "\"", ")"}, nil},
		{"  |a", "Vsa\"", []string{"\"", "\""}, nil},
		{"(|a)", "sr(ffn<CR>", []string{"fn(", ")"}, nil},
		{"|([a]) x", "v%2sr{<lt>", []string{"{", "}", "<", ">"}, nil},
		{"x (|a) y", "sd(", nil, []string{"0:2 (", "0:3 )"}},
		{"(\n|a\n)", "sdb", nil, []string{"0:0 (", "2:0 )"}},
		{"|([a]) x", "v%2sd", nil, []string{"0:0 (", "0:0 [", "0:1 ]", "0:1 )"}},
		{"|(a) x", "Vsd", nil, nil},
		{"|{\na\n}", "Vjjsd", nil, []string{}},
		{"|a b", "sd(", nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.keys, func(t *testing.T) {
			s := setup(t, tt.text)
			var su *Surrounded
			for _, r := range feedKeys(s, tt.keys) {
				if r.Surrounded != nil {
					su = r.Surrounded
				}
			}
			if tt.added == nil && tt.deleted == nil {
				if su != nil {
					t.Fatalf("Surrounded = %+v", su)
				}
				return
			}
			if su == nil {
				t.Fatal("Surrounded が無い")
			}
			var added, deleted []string
			for _, r := range su.Added {
				text, err := s.buf.Slice(r)
				if err != nil {
					t.Fatal(err)
				}
				added = append(added, text)
			}
			for _, d := range su.Deleted {
				deleted = append(deleted, d.At.String()+" "+d.Text)
			}
			if !slices.Equal(added, tt.added) || !slices.Equal(deleted, tt.deleted) || su.Version != s.buf.Version() || su.Replayed {
				t.Errorf("added = %q, deleted = %q, version = %d（今 %d）, replayed = %v; want %q, %q",
					added, deleted, su.Version, s.buf.Version(), su.Replayed, tt.added, tt.deleted)
			}
		})
	}
	// マクロの再生の中では Replayed が真で、ドットリピートでは偽である。
	s := setup(t, "|a b c")
	feedKeys(s, "qasaiw(Wq")
	if r := s.Feed(editcmd.Rune('.')); r.Surrounded == nil || r.Surrounded.Replayed {
		t.Errorf(". の Surrounded = %+v", r.Surrounded)
	}
	feedKeys(s, "W@")
	if r := s.Feed(editcmd.Rune('a')); r.Surrounded == nil || !r.Surrounded.Replayed {
		t.Errorf("@a の Surrounded = %+v", r.Surrounded)
	}
}

// 拡張機能のテキストオブジェクトを対象にする sa も、入力欄で受け取った関数名で囲む。
//
// req: FR-488
func TestSurroundInputExtObject(t *testing.T) {
	km := defaultKeymap()
	ref := editcmd.Ref{Extension: "x", ID: "word"}
	if err := km.Bind(input.Binding{Kind: input.BindTextObject, Keys: editcmd.MustParseKeys("iz"), Ref: ref}); err != nil {
		t.Fatal(err)
	}
	s := setupKeymap(t, "foo |bar baz", km)
	s.Extensions = wordObject{}
	feedKeys(s, "saizffn<CR>")
	if got := s.buf.Text(); got != "fn(foo) bar baz" {
		t.Errorf("saizffn<CR> = %q", got)
	}
}

// wordObject は、テキストオブジェクトをいつもバッファの最初の 3 文字にする拡張機能である。
type wordObject struct{ Extensions }

func (wordObject) TextObject(editcmd.Ref, *buffer.Buffer, target.Request, QueryInfo) (target.Span, error) {
	return target.Span{Start: pos(0, 0), End: pos(0, 3), Kind: target.Exclusive}, nil
}

// 大きなファイルの中の、対応する囲みの無い位置の sdb は、ほかの行の囲みを消さず、本文を変えない。
// かかる時間と、行を読む回数は、ここでは確かめない。
//
// req: FR-485
func TestSurroundAutoLargeFile(t *testing.T) {
	text := strings.Repeat("a (b) [c] {d} 'e' \"f\"\n", 20000) + "|x\n" + strings.Repeat("a (b) [c] {d}\n", 20000) + "y"
	s := setup(t, text)
	before := s.buf.Version()
	feedKeys(s, "sdb")
	if s.buf.Version() != before {
		t.Error("囲みの無い位置の sdb が本文を変えた")
	}
}
