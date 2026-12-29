package target

import (
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
)

// IdentifierAt は、カーソルのある識別子の全体を返し、文字の種類が変わる所で切らない。
// カーソルが識別子の上に無ければ、隣や先に識別子があっても空を返す。
//
// req: FR-520
func TestIdentifierAt(t *testing.T) {
	for _, tt := range []struct {
		line string
		at   int
		want string
	}{
		{"foo bar", 0, "foo"},
		{"foo bar", 2, "foo"},
		{"foo bar", 3, ""},
		{"foo bar", 4, "bar"},
		{"foo bar", 7, ""},
		{"a.b", 1, ""},
		{"foo_bar2", 4, "foo_bar2"},
		{"x 名前", 5, "名前"},
		{"test顧客の一覧()", 4, "test顧客の一覧"},
		{"test顧客の一覧()", 10, "test顧客の一覧"},
		{"test_正常系の場合", 0, "test_正常系の場合"},
		{"カナ漢字かな", 6, "カナ漢字かな"},
		{"$store", 1, "store"},
		{"$store", 0, ""},
		{"my-box", 0, "my"},
		{"\xffab\xff", 1, "ab"},
		{"", 0, ""},
	} {
		if got := IdentifierAt(buffer.New(tt.line+"\n"), buffer.Position{Byte: tt.at}); got != tt.want {
			t.Errorf("IdentifierAt(%q, %d) = %q, want %q", tt.line, tt.at, got, tt.want)
		}
	}
}
