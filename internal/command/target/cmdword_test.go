package target

import "testing"

// 末尾にカーソルを置いた <C-w> の後に残る文字列は、Vim 9.1 のコマンドラインと同じである。
// 期待値は、2026-12-29 に vim -Nu NONE -n -i NONE --not-a-term で、文字列の後に <C-w> を打ち、getcmdline() で取った。
//
// req: FR-527
func TestCommandLineWordStart(t *testing.T) {
	for _, tt := range []struct{ line, want string }{
		{"", ""},
		{"  ", ""},
		{"foo", ""},
		{" foo", " "},
		{"foo  ", ""},
		{"foo bar  ", "foo "},
		{"foo\tbar\t", "foo\t"},
		{"rename foo", "rename "},
		{"rename $store", "rename $"},
		{"rename a-b_c.d", "rename a-b_c."},
		{"rename a-b_c.", "rename a-b_c"},
		{"rename a-b_c", "rename a-"},
		// 文字の種類が変わる所で止まる。
		{"rename 顧客の一覧", "rename 顧客の"},
		{"rename 顧客の", "rename 顧客"},
		{"ひらがなカタカナ漢字ｱｲｳＡＢ", "ひらがなカタカナ漢字"},
		{"名前。", "名前"},
		{"foo😀😀", "foo"},
		// 全角空白は、ASCII の空白と違って飛ばさず、空白の並びだけを消す。
		{"foo　", "foo"},
		{"foo　　", "foo"},
		{"foo　bar", "foo　"},
		{"foo　 ", "foo"},
		{"foo 　", "foo"},
		// 結合文字は、前の文字と合わせて 1 文字である。
		{"abcか\u3099", "abc"},
		{"abc e\u0301", "abc "},
		{"か\u3099x", "か\u3099"},
		// 記号の並びは 1 つの単語である。
		{"s/a b/c d/", "s/a b/c d"},
		{"'<,'>", ""},
		{"'<,'>s", "'<,'>"},
		{`foo\ `, "foo"},
	} {
		line := []rune(tt.line)
		if got := string(line[:CommandLineWordStart(line)]); got != tt.want {
			t.Errorf("%q の <C-w> = %q, want %q", tt.line, got, tt.want)
		}
	}
}
