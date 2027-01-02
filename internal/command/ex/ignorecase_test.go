package ex

import (
	"slices"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/option"
	"github.com/piplupflipper/vi-imitation/internal/pattern"
)

// caseOptions は、設定の search.ignoreCase と search.smartCase を ignore と smart にした、設定の口の偽物を返す。
func caseOptions(ignore, smart bool) *fakeOptions {
	return &fakeOptions{vals: map[string]option.Value{
		option.SearchIgnoreCase: option.BoolValue(ignore), option.SearchSmartCase: option.BoolValue(smart),
	}}
}

// Ex コマンドのパターン（:s、:g、:v、パターンのアドレス、空のパターン）は、設定の search.ignoreCase と search.smartCase に従う。
// :s の i と I は設定より優先し、その :s だけに効く。
// 期待値は、2026-12-24 に Vim 9.1 と Neovim 0.12.5 で、同じ 4 行のバッファに同じコマンドを打って確かめた（(?-i) は \C に読み替えた）。
// ただし、[[:upper:]]oo の行は Vim と違う（Vim は FOO にも一致する。docs/vim-differences.md）。
//
// req: FR-474, FR-475
func TestIgnoreCase(t *testing.T) {
	const (
		off   = "off"
		smart = "smart"
		ic    = "ic"
		scs   = "scs"
	)
	for _, tt := range []struct {
		opts, cmdline string
		want          string
	}{
		{smart, "g/foo/s/$/!/", "Foo! foo! FOO! Foo!"},
		{smart, "g/Foo/s/$/!/", "Foo! foo FOO Foo!"},
		{ic, "g/Foo/s/$/!/", "Foo! foo! FOO! Foo!"},
		{off, "g/foo/s/$/!/", "Foo foo! FOO Foo"},
		{scs, "g/foo/s/$/!/", "Foo foo! FOO Foo"},
		{smart, `g/\Soo/s/$/!/`, "Foo! foo! FOO! Foo!"},
		{smart, "g/[A-Z]oo/s/$/!/", "Foo! foo FOO Foo!"},
		{smart, "g/[[:upper:]]oo/s/$/!/", "Foo! foo FOO Foo!"},
		{smart, "g/(?-i)foo/s/$/!/", "Foo foo! FOO Foo"},
		{smart, "v/foo/d", "Foo foo FOO Foo"},
		{smart, "v/Foo/d", "Foo Foo"},
		{smart, "%s/foo/X/", "X X X X"},
		{off, "%s/foo/X/", "Foo X FOO Foo"},
		{smart, "%s/foo/X/I", "Foo X FOO Foo"},
		{ic, "%s/Foo/X/I", "X foo FOO X"},
		{smart, "%s/Foo/X/i", "X X X X"},
		{off, "%s/Foo/X/i", "X X X X"},
		{smart, "%s/Foo/X/Ii", "X X X X"},
		{smart, "%s/Foo/X/iI", "X foo FOO X"},
		{smart, "%s/(?-i)Foo/X/i", "X foo FOO X"},
		// 1 行目から探すと、区別しなければ 2 行目、区別すれば 4 行目に当たる。
		{smart, "/foo/d", "Foo FOO Foo"},
		{ic, "/Foo/d", "Foo FOO Foo"},
		{smart, "/Foo/d", "Foo foo FOO"},
		// i は、直前のパターンに残らない。
		{smart, "s/Foo/Foo/i|%s//X/", "X foo FOO X"},
		{smart, "s/foo/foo/I|%s//X/", "Foo foo FOO Foo"}, // 1 行目に foo が無く、E486 で止まる
		{smart, "2s/foo/foo/I|%s//X/", "X X X X"},
		// 設定は、使うたびに読む。
		{smart, "2s/foo/foo/|set noignorecase|%s//X/", "Foo X FOO Foo"},
		{smart, "s/Foo/Foo/|set nosmartcase|%s//X/", "X X X X"},
		{off, "2s/foo/foo/|set ignorecase smartcase|%s//X/", "X X X X"},
		{off, "s/Foo/Foo/|set ic scs|%s//X/", "X foo FOO X"},
	} {
		opts := map[string]*fakeOptions{
			off: caseOptions(false, false), smart: caseOptions(true, true), ic: caseOptions(true, false), scs: caseOptions(false, true),
		}[tt.opts]
		b := buffer.New("Foo\nfoo\nFOO\nFoo\n")
		_, _ = Execute(b, &State{Options: opts}, 0, tt.cmdline)
		var got []string
		for i := range b.LineCount() {
			got = append(got, b.Line(i))
		}
		if s := strings.Join(got, " "); s != tt.want {
			t.Errorf("%s :%s = %q, want %q", tt.opts, tt.cmdline, s, tt.want)
		}
	}
}

// * と # が決めた直前のパターンは、空のパターン（:%s//X/、:g//、:// のアドレス）でも search.smartCase を見ない。
// 空のパターンで使った後も、その扱いは残る。同じ文字列でも、打ったパターンは search.smartCase を見る。
// 期待値は、2026-12-24 に Vim 9.1 と Neovim 0.12.5 で確かめた。
//
// req: FR-476
func TestIgnoreCaseWord(t *testing.T) {
	word := pattern.Pattern{Text: `\bFoo\b`, Word: true}
	for _, tt := range []struct {
		cmdline  string
		want     []string
		wantLast pattern.Pattern
	}{
		{"%s//X/", []string{"X", "X", "X", "X"}, word},
		{"g//s/$/!/", []string{"Foo!", "foo!", "FOO!", "Foo!"}, pattern.Pattern{Text: "$"}},
		{"//d", []string{"Foo", "FOO", "Foo"}, word},
		{"%s//X/I", []string{"X", "foo", "FOO", "X"}, word},
		{`%s/\bFoo\b/X/`, []string{"X", "foo", "FOO", "X"}, pattern.Pattern{Text: `\bFoo\b`}},
	} {
		b := buffer.New("Foo\nfoo\nFOO\nFoo\n")
		st := &State{Options: caseOptions(true, true), Last: &Last{Pattern: word}}
		if _, err := Execute(b, st, 0, tt.cmdline); err != nil {
			t.Errorf(":%s: %v", tt.cmdline, err)
		}
		var got []string
		for i := range b.LineCount() {
			got = append(got, b.Line(i))
		}
		if !slices.Equal(got, tt.want) || st.Last.Pattern != tt.wantLast {
			t.Errorf(":%s = %q, 直前のパターン %+v, want %q, %+v", tt.cmdline, got, st.Last.Pattern, tt.want, tt.wantLast)
		}
	}
	// :s の記録（~ と、未実装の & が使う）も、* のパターンであることとフラグを持つ。
	st := &State{Options: caseOptions(true, true), Last: &Last{Pattern: word}}
	if _, err := Execute(buffer.New("Foo\n"), st, 0, "s//X/I"); err != nil {
		t.Fatal(err)
	}
	if s := st.Last.Substitute; s.Pattern != word || s.Case != CaseMatch {
		t.Errorf("LastSubstitute = %+v", s)
	}
}

// 誤りの文には、打ったままのパターンを出し、区別しないために足すフラグを出さない。
//
// req: FR-474
func TestIgnoreCaseErrorText(t *testing.T) {
	for _, tt := range []struct{ cmdline, code string }{
		{"s/foo(/x/", "E383"},
		{"s/foo(/x/i", "E383"},
		{"g/(/d", "E383"},
		{"/a\xff/", "E383"},
		{"s/zzz/x/", "E486"},
		{"/zzz/", "E486"},
		{"g/zzz/d", "E486"},
		{"v/foo/d", ""},
	} {
		st := &State{Options: caseOptions(true, true)}
		_, err := Execute(buffer.New("foo\nbar\n"), st, 0, tt.cmdline)
		if code := errCode(t, err); code != tt.code {
			t.Errorf(":%s の誤り = %v, want %s", tt.cmdline, err, tt.code)
		}
		if err != nil && strings.Contains(err.Error(), "(?i)") {
			t.Errorf(":%s の誤りに (?i) が出た: %v", tt.cmdline, err)
		}
	}
}

// :set は、Vim の長い名前と短い名前を受け付ける。
//
// req: FR-474
func TestIgnoreCaseOption(t *testing.T) {
	for _, tt := range []struct {
		cmdline string
		want    []string
	}{
		{"set ignorecase smartcase", []string{"search.ignoreCase=true", "search.smartCase=true"}},
		{"set ic scs", []string{"search.ignoreCase=true", "search.smartCase=true"}},
		{"set noignorecase", []string{"search.ignoreCase=false"}},
		{"set noic noscs", []string{"search.ignoreCase=false", "search.smartCase=false"}},
		{"set ic!", []string{"search.ignoreCase=true"}},
	} {
		opts := &fakeOptions{}
		if _, err := Execute(buffer.New("a\n"), &State{Options: opts}, 0, tt.cmdline); err != nil || !slices.Equal(opts.sets, tt.want) {
			t.Errorf(":%s: sets = %q, err = %v, want %q", tt.cmdline, opts.sets, err, tt.want)
		}
	}
}
