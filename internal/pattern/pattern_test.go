package pattern

import (
	"math/rand/v2"
	"regexp"
	"strings"
	"testing"
)

// 大文字の数え方。どのパターンも Go の regexp が受け付けることを確かめてから、HasUpper の結果を見る。
//
// req: FR-474
func TestHasUpper(t *testing.T) {
	for _, tt := range []struct {
		pat  string
		want bool
	}{
		{"", false},
		{"foo", false},
		{"Foo", true},
		{"foO", true},
		{"日本語", false},
		{"é", false},
		{"É", true},
		{"Ⅷ", true},
		// 記法の中の大文字は数えない。
		{`\Soo`, false},
		{`\W\D\B\S`, false},
		{`\Afoo`, false},
		{`\x4A`, false},
		{`\x{4A}`, false},
		{`\x4aB`, true},
		{`\x{4A}B`, true},
		{`\pL`, false},
		{`\pLu`, false}, // \pL の後の u
		{`\PLB`, true},
		{`\p{Greek}`, false},
		{`\p{L}`, false},
		{`(?P<Name>foo)`, false},
		{`(?<Name>foo)`, false},
		{`(?P<Name>Foo)`, true},
		{`(?U)foo`, false},
		{`(?U:foo)`, false},
		{`(?U:Foo)`, true},
		{`(?i)Foo`, true},
		// \ の数え間違い。
		{`a\\S`, true},
		{`a\\\S`, false},
		{`a\\\\S`, true},
		{`\\x4A`, true},
		{`\\pL`, true},
		{`\\Qa\\E`, true},
		// \Q と \E の間は、\ も文字そのもの。
		{`\QFoo\E`, true},
		{`\Qfoo\E`, false},
		{`\Qfoo`, false},
		{`\Qa\S\E`, true},
		{`\Qa\\Eb`, false}, // \E は最初のもの。\Q の中は a\
		{`\Qfoo\E\S`, false},
		{`\Qfoo\EF`, true},
		{`\Q[\E\S]`, false},
		// 文字クラスの中。
		{`[A-Z]oo`, true},
		{`[a-z]oo`, false},
		{`[^A]`, true},
		{`[\S]`, false},
		{`[\\S]`, true},
		{`[\x41-\x5A]`, false},
		{`[\x41-Z]`, true},
		{`[]A]`, true},
		{`[^]A]`, true},
		{`[]a]\S`, false},
		{`[]a]S`, true},
		{`[a\]]S`, true},
		{`[a\]\S]`, false},
		{`[(?P<n>]`, true},
		{`[É]`, true},
		{`[\pL]`, false},
		{`[\p{Greek}a]`, false},
		// 大文字だけの文字クラスとその否定。
		{`[[:upper:]]oo`, true},
		{`[a[:upper:]]`, true},
		{`[^[:upper:]]`, true},
		{`[[:^upper:]]`, true},
		{`\p{Lu}`, true},
		{`\p{^Lu}`, true},
		{`\P{Lu}`, true},
		{`[\p{Lu}]`, true},
		{`\p{Lt}`, true},
		{`[[:alpha:]]`, false},
		{`[[:lower:]]`, false},
		{`[[:word:][:digit:]]`, false},
		{`\p{Ll}`, false},
		{`\p{Any}`, false},
		// - の後の [ は範囲の終わりの文字で、[:upper:] を始めない。\d の後の - は範囲を作らない。
		{`[+-[:upper:]]`, false},
		{`[\d-[:upper:]]`, true},
		{`[a-]S`, true},
		{`[a-]\S`, false},
	} {
		if _, err := regexp.Compile(tt.pat); err != nil {
			t.Errorf("%q は正しいパターンでない: %v", tt.pat, err)
			continue
		}
		if got := HasUpper(tt.pat); got != tt.want {
			t.Errorf("HasUpper(%q) = %v, want %v", tt.pat, got, tt.want)
		}
	}
}

// 要素を無作為に並べたパターンで、大文字のある要素が 1 つでもあることと HasUpper の結果が一致する。
// 要素の切れ目を読み違えると、記法の中の大文字を数えるか、文字の大文字を読み飛ばす。
//
// req: FR-474
func TestHasUpperTokens(t *testing.T) {
	plain := []string{
		"a", "é", `\\`, `\S`, `\W`, `\B`, `\x4A`, `\x{4A}`, `\pL`, `\p{Greek}`, `\Qa[\\E`, `(?:b)`, `(?U)`, `(?s:c)`, `(?<N>x)`,
		`[a-c]`, `[\S\\]`, `[]b]`, `[^\]]`, `[[:alpha:]]`, `[+-[]`, `\[`, `\(`, "x*", "|", ".", "^", "$",
	}
	upper := []string{"S", "É", `\QB\E`, `[A-Z]`, `[\\S]`, `[]Q]`, `[[:upper:]]`, `\p{Lu}`, `(?:E)`, `(?U:P)`}
	rnd := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // テストの入力を作るだけで、暗号には使わない
	checked := 0
	for range 20000 {
		var sb strings.Builder
		want := false
		for range 1 + rnd.IntN(6) {
			if rnd.IntN(8) == 0 {
				sb.WriteString(upper[rnd.IntN(len(upper))])
				want = true
			} else {
				sb.WriteString(plain[rnd.IntN(len(plain))])
			}
		}
		pat := sb.String()
		if _, err := regexp.Compile(pat); err != nil {
			continue // 同じ名前のグループが 2 つあるものなど
		}
		checked++
		if got := HasUpper(pat); got != want {
			t.Fatalf("HasUpper(%q) = %v, want %v", pat, got, want)
		}
	}
	if checked < 10000 {
		t.Errorf("正しいパターンが %d 件しか無い", checked)
	}
}

// 正しくないパターンでも、範囲の外を読まずに返る。区別しないときの誤りの有無と文は、text だけをコンパイルしたときと同じになる。
//
// req: FR-474
func TestInvalidPattern(t *testing.T) {
	parts := []string{
		`\`, "[", "]", "(", ")", "(?", "(?P<", "{", "}", "p", "P", "x", "Q", "E", "^", "-", ":", "[:", ":]", "a", "S", "é", "\xff", "*", "+", "i", "1", ",",
	}
	rnd := rand.New(rand.NewPCG(3, 4)) //nolint:gosec // テストの入力を作るだけで、暗号には使わない
	for range 50000 {
		var sb strings.Builder
		for range rnd.IntN(8) {
			sb.WriteString(parts[rnd.IntN(len(parts))])
		}
		pat := sb.String()
		HasUpper(pat)
		_, plain := Compile(pat, false)
		_, folded := Compile(pat, true)
		switch {
		case (plain == nil) != (folded == nil):
			t.Fatalf("%q: 区別する = %v, 区別しない = %v", pat, plain, folded)
		case plain != nil && plain.Error() != folded.Error():
			t.Fatalf("%q: 誤りの文 = %q, want %q", pat, folded, plain)
		}
	}
	for _, pat := range []string{"foo(", "(", strings.Repeat("(", 2000), "foo\xff", "a{1001}", `\c`} {
		_, err := Compile(pat, true)
		if err == nil || strings.Contains(err.Error(), "(?i)") {
			t.Errorf("Compile(%.20q) の誤り = %.80v", pat, err)
		}
	}
}

// 設定の値とパターンから、区別しないかを決める。パターンの中の (?i) と (?-i) は、決めた結果より優先する。
//
// req: FR-474, FR-476
func TestCase(t *testing.T) {
	off, smartOnly := Case{}, Case{Smart: true}
	ignore, smart := Case{Ignore: true}, Case{Ignore: true, Smart: true}
	word := func(s string) Pattern { return Pattern{Text: s, Word: true} }
	typed := func(s string) Pattern { return Pattern{Text: s} }
	for _, tt := range []struct {
		c    Case
		p    Pattern
		want string // Foo、foo、FOO のうち一致するもの
	}{
		{off, typed("foo"), "foo"},
		{off, word(`\bFoo\b`), "Foo"},
		{smartOnly, typed("foo"), "foo"},
		{smartOnly, word(`\bFoo\b`), "Foo"},
		{ignore, typed("foo"), "Foo foo FOO"},
		{ignore, typed("Foo"), "Foo foo FOO"},
		{smart, typed("foo"), "Foo foo FOO"},
		{smart, typed("Foo"), "Foo"},
		{smart, typed(`\Soo`), "Foo foo FOO"},
		{smart, typed("[A-Z]oo"), "Foo"},
		{smart, typed("[[:upper:]]oo"), "Foo"},
		{smart, word(`\bFoo\b`), "Foo foo FOO"},
		{smart, typed("(?-i)foo"), "foo"},
		{ignore, typed("(?-i)Foo"), "Foo"},
		{smart, typed("(?i)Foo"), "Foo foo FOO"},
		{off, typed("(?i)Foo"), "Foo foo FOO"},
		{ignore, typed("x|foo"), "Foo foo FOO"},
	} {
		re, err := Compile(tt.p.Text, tt.c.Ignores(tt.p))
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, s := range []string{"Foo", "foo", "FOO"} {
			if re.MatchString(s) {
				got = append(got, s)
			}
		}
		if s := strings.Join(got, " "); s != tt.want {
			t.Errorf("%+v %+v = %q, want %q", tt.c, tt.p, s, tt.want)
		}
	}
}
