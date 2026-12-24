package command

import (
	"errors"
	"slices"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command/ex"
)

// searchSurroundCases は、対象が / と ? の sa（#843）である。期待値は、autoCases などと同じ起動で取った、vim-sandwich の結果である
// （2026-12-24。タグのレシピも読み込んだ）。
var searchSurroundCases = []surroundCase{
	// パターンを <CR> で決めた後に、囲みの文字を読む。
	{"|aa bb cc", "sa/cc<CR>(", "(aa bb )cc", "0:1"},
	{"aa bb c|c", "sa?aa<CR>(", "(aa bb c)c", "0:1"},
	{"|aa bb cc", "2sa/cc<CR>([", "[(aa bb )]cc", "0:2"},
	{"|a c c c", "sa2/c<CR>(", "(a c )c c", "0:1"},
	{"|a c c c", "2sa2/c<CR>([", "[(a c )]c c", "0:2"},
	{"aa bb |cc", "sa/aa<CR>(", "(aa bb )cc", "0:1"},
	{"|aa bb\ncc dd", "sa/cc<CR>(", "(\naa bb\n)\ncc dd", "1:0"},
	{"|aa bb\ncc dd", "sa/cc<CR>\"", "\"aa bb\"\ncc dd", "0:1"},
	{"aa |bb\ncc dd", "sa/cc<CR>(", "aa (bb)\ncc dd", "0:4"},
	{"|aa bb\n  cc dd", "sa/cc<CR>(", "(aa bb\n  )cc dd", "0:1"},
	// 囲みの文字の入力欄は、パターンの入力の後に出す。
	{"|aa bb cc", "sa/cc<CR>ffn<CR>", "fn(aa bb )cc", "0:3"},
	{"|aa bb cc", "2sa/cc<CR>ffn<CR>(", "(fn(aa bb ))cc", "0:4"},
	{"|aa bb cc", "2sa/cc<CR>(ffn<CR>", "fn((aa bb ))cc", "0:4"},
	{"|aa bb cc", "sa/cc<CR>tp<CR>", "<p>aa bb </p>cc", "0:3"},
	{"|aa bb cc", "sa/cc<CR>ix<CR>y<CR>", "xaa bb ycc", "0:1"},
	{"|a cc\nb cc", "sa/cc<CR>ix<CR>y<CR>j0sa/cc<CR>I", "xa ycc\nxb ycc", "1:1"},
	// 空のパターンは、直前の検索のパターンである。
	{"|a cc\nb cc", "d/cc<CR>j0sa/<CR>(", "cc\n(b )cc", "1:1"},
	{"|cc aa cc", "*sa/<CR>(", "(cc aa )cc", "0:1"},
	// <C-g> で動かした一致は、囲みの文字を待つ間も残る。ドットリピートでは動かさない。
	{"|aa cc bb cc", "sa/cc<C-g><CR>(", "(aa cc bb )cc", "0:1"},
	{"|aa cc bb cc", "2sa/cc<C-g><CR>ffn<CR>(", "(fn(aa cc bb ))cc", "0:4"},
	{"|aa cc bb cc", "sa/cc<C-g><CR>(.", "((aa )cc bb )cc", "0:2"},
	// 見つからないか、パターンが無ければ、囲みの文字を聞かない。続く x はふつうのコマンドである。
	{"|aa bb cc", "sa/zz<CR>x", "a bb cc", "0:0"},
	{"|aa bb cc", "sa/<CR>x", "a bb cc", "0:0"},
	// 一致がカーソルの位置だけなら、囲むテキストが無いので聞かない。
	{"aa bb |cc", "sa/cc<CR>x", "aa bb c", "0:6"},
	{"aa |cc bb cc", "sa2/cc<CR>x", "aa c bb cc", "0:3"},
	// 取り消しは、パターンの入力の間でも、囲みの文字を待つ間でも、入力欄の中でも、何も変えない。
	{"|aa bb cc", "sa/cc<Esc>x", "a bb cc", "0:0"},
	{"|aa bb cc", "sa/<BS>x", "a bb cc", "0:0"},
	{"|aa bb cc", "sa/cc<CR><Esc>x", "a bb cc", "0:0"},
	{"|aa bb cc", "sa/cc<CR><Left>x", "a bb cc", "0:0"},
	{"|aa bb cc", "sa/cc<CR>f<Esc>x", "a bb cc", "0:0"},
	// 囲みの文字を待つ間に取り消しても、検索したパターンは残る。
	{"|aa bb cc cc", "sa/cc<CR><Esc>nx", "aa bb c cc", "0:6"},
	// ドットリピートは、同じパターンと同じ囲みで繰り返す。
	{"|aa cc bb cc cc", "sa/cc<CR>(.", "((aa ))cc bb cc cc", "0:2"},
	{"|aa cc bb cc cc", "sa/cc<CR>(..", "(((aa )))cc bb cc cc", "0:3"},
	{"|aa cc bb cc cc", "sa/cc<CR>(f)2.", "(aa ()cc bb )cc cc", "0:5"},
	{"|a cc\nb cc", "2sa/cc<CR>([j0.", "[(a )]cc\n[(b )]cc", "1:2"},
	{"|a cc\nb cc", "sa/cc<CR>tp k=\"v\"<CR>j0.", "<p k=\"v\">a </p>cc\n<p k=\"v\">b </p>cc", "1:9"},
	{"|aa cc bb cc cc", "sa/cc<CR>(u", "aa cc bb cc cc", "0:0"},
	{"|aa cc bb cc cc", "sa/cc<CR>(f).u", "(aa )cc bb cc cc", "0:4"},
	// マクロ。
	{"|a cc\nb cc", "qasa/cc<CR>(j0q@a", "(a )cc\n(b )cc", "1:1"},
	{"|a cc\nb cc\nd cc", "qasa/cc<CR>ffn<CR>j0q2@a", "fn(a )cc\nfn(b )cc\nfn(d )cc", "2:3"},
	{"|a cc\nb cc\nd cc", "qasa/cc<CR>ffn<CR>j0q2@au", "fn(a )cc\nb cc\nd cc", "1:0"},
}

// ownSearchSurroundCases は、vim-sandwich と意図して変えた点である（docs/vim-differences.md の「vim-sandwich との違い」）。
var ownSearchSurroundCases = []surroundCase{
	// 行の先頭の一致がカーソルの位置だけのときも、聞かない（vim-sandwich は 1 文字を囲んで "xcxc bb"）。
	{"|cc bb", "sa/cc<CR>x", "c bb", "0:0"},
	// 繰り返す位置で一致がカーソルの位置だけなら、何も変えない。
	{"|a cc", "sa/cc<CR>(fc.", "(a )cc", "0:4"},
	// 囲みの文字の途中の <Esc> は、全体を取り消す（vim-sandwich は "(aa bb )cc"）。
	{"|aa bb cc", "2sa/cc<CR>(<Esc>", "aa bb cc", "0:0"},
	// 一致の前の空の行を、範囲に含める（vim-sandwich は "a(a)\n\nbb"）。
	{"a|a\n\nbb", "sa/bb<CR>(", "a(a\n)\nbb", "0:2"},
}

// 対象が / と ? の sa は、パターンを決めた後に囲みの文字を読む。結果は vim-sandwich と一致する。
//
// req: FR-73, FR-487, FR-488, FR-490
func TestSurroundSearch(t *testing.T) {
	runSurroundCases(t, slices.Concat(searchSurroundCases, ownSearchSurroundCases))
}

// マクロが囲みの文字の前で終われば、再生の後に打つ文字を囲みの文字として読む。入力の途中で終われば、続きを打てる
// （vim-sandwich と同じ。2026-12-24 に、レジスターを setreg で文字単位にして確かめた）。
//
// req: FR-05, FR-73
func TestSurroundSearchPartialMacro(t *testing.T) {
	for _, tc := range []struct{ macro, keys, want string }{
		{"sa/cc\r", "@a(", "(aa )cc bb cc cc"},
		{"2sa/cc\r(", "@a[", "[(aa )]cc bb cc cc"},
		{"sa/cc\rf", "@afoo<CR>", "foo(aa )cc bb cc cc"},
		{"sa/c", "@ac<CR>(", "(aa )cc bb cc cc"},
	} {
		s := setup(t, "|aa cc bb cc cc")
		if !s.registers.Set('a', Register{Text: tc.macro}) {
			t.Fatal("レジスター a に書けない")
		}
		feedKeys(s, tc.keys)
		if got := s.buf.Text(); got != tc.want || s.Pending() || s.Mode() != ModeNormal {
			t.Errorf("%q %s = %q, want %q（Pending %v, mode %v）", tc.macro, tc.keys, got, tc.want, s.Pending(), s.Mode())
		}
	}
}

// 検索は、パターンの <CR> で行う。見つかれば、囲みの文字を待つ前に、直前の検索のパターンと通知とジャンプリストを変える。
// 見つからなければ、その場で E486 で失敗し、囲みの文字を待たない。無名のレジスターと、取り消したときのドットリピートの対象は変えない。
//
// req: FR-03, FR-73
func TestSurroundSearchResult(t *testing.T) {
	s := setup(t, "|aa bb cc")
	nav := &jumpCountNav{}
	s.Navigator = nav
	s.registers.history = []Register{{Text: "U", filled: true}}
	rs := feedKeys(s, "sa/cc<CR>")
	if m := rs[len(rs)-1].Message; m.Text != "/cc" {
		t.Errorf("<CR> の後の通知 = %+v", m)
	}
	if s.LastSearch().Pattern != "cc" || nav.marks != 1 || !s.Pending() || s.Cursor().String() != "0:0" || s.buf.Text() != "aa bb cc" {
		t.Errorf("<CR> の後: 検索 %+v、ジャンプ %d、Pending %v、カーソル %s、本文 %q",
			s.LastSearch(), nav.marks, s.Pending(), s.Cursor(), s.buf.Text())
	}
	feedKeys(s, "(")
	if reg, _ := s.registers.Get(0); reg.Text != "U" {
		t.Errorf("無名のレジスター = %q", reg.Text)
	}

	s = setup(t, "|aa bb cc")
	rs = feedKeys(s, "saiw[sa/zz<CR>")
	var e *ex.Error
	if err := rs[len(rs)-1].Err; !errors.As(err, &e) || e.Code != "E486" || s.Pending() || s.Mode() != ModeNormal {
		t.Errorf("見つからないとき: err = %v、Pending %v、mode %v", err, s.Pending(), s.Mode())
	}
	feedKeys(s, "sa/cc<CR><Esc>w.")
	if got := s.buf.Text(); got != "[aa[]] bb cc" {
		t.Errorf("取り消した後の . = %q", got)
	}
}

// 囲みの文字を待つ間に本文が外から変わっても、ずらした後のカーソルから検索し直し、前の位置の文字を変えない。一致が無くなれば失敗する。
//
// req: FR-73
func TestSurroundSearchExternalEdit(t *testing.T) {
	for _, tc := range []struct {
		name         string
		edit         buffer.Range
		insert, want string
	}{
		{"前に行が増える", buffer.Range{}, "x\n", "x\nfoo (bar )cc"},
		{"範囲の中が伸びる", buffer.Range{Start: pos(0, 6), End: pos(0, 6)}, "あ", "foo (baあr )cc"},
		{"一致が無くなる", buffer.Range{Start: pos(0, 8), End: pos(0, 10)}, "d", "foo bar d"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := setup(t, "foo |bar cc")
			feedKeys(s, "sa/cc<CR>")
			externalEdit(t, s, tc.edit, tc.insert)
			feedKeys(s, "(")
			if got := s.buf.Text(); got != tc.want || s.Pending() {
				t.Errorf("text = %q, want %q（Pending %v）", got, tc.want, s.Pending())
			}
		})
	}
}

// 編集を禁止したバッファでは、パターンを決めた時点で断り、囲みの文字を待たない（d/ と同じ）。
//
// req: FR-73
func TestSurroundSearchReadOnly(t *testing.T) {
	s := setup(t, "|aa cc")
	s.buf.SetReadOnly(true)
	rs := feedKeys(s, "sa/cc<CR>")
	if err := rs[len(rs)-1].Err; !errors.Is(err, buffer.ErrReadOnly) || s.Pending() || s.Mode() != ModeNormal {
		t.Errorf("err = %v、Pending %v、mode %v", err, s.Pending(), s.Mode())
	}
}
