package command

import (
	"testing"
)

// 不正な UTF-8 のバイト（貼ったマクロの特殊キーの 0x80 など）は、1 バイトを 1 文字として、カーソルが乗れ、x で消せ、
// モーション、オペレーター、ビジュアルモードの選択が通る（#259 の PR #508 のレビューの必須 1）。
// 期待値は Vim 9.1（vim -Nu NONE -n --not-a-term）で、同じ行で `exe "normal " . keys` を流して確かめた（2026-12-02）。
// カーソルは 0 始まりのバイトの位置である。
//
// req: FR-350
func TestInvalidUTF8Cursor(t *testing.T) {
	const a = "li\x80kDx\x1b"       // 貼った <Del> のマクロ
	const b = "ab \x80\x80 cd\x80e" // 不正なバイトが続くものと、語の途中にあるもの
	cases := []struct {
		line, keys string
		col        int
		want       string
	}{
		{a, "0l", 1, a},
		{a, "0ll", 2, a},
		{a, "0lll", 3, a},
		{a, "0llll", 4, a},
		{a, "$h", 5, a},
		{a, "$hh", 4, a},
		{a, "$hhh", 3, a},
		{a, "$hhhh", 2, a},
		{a, "$hhhhh", 1, a},
		{a, "0w", 2, a},
		{a, "0ww", 3, a},
		{a, "0e", 1, a},
		{a, "0ee", 2, a},
		{a, "$b", 3, a},
		{a, "$bb", 2, a},
		{a, "0lx", 1, "l\x80kDx\x1b"},
		{a, "0llx", 2, "likDx\x1b"},
		{a, "0l3x", 1, "lDx\x1b"},
		{a, "0fkxx", 3, "li\x80x\x1b"},
		{a, "0llrZ", 2, "liZkDx\x1b"},
		{a, "0ll~", 3, a},
		{a, "0llaQ<Esc>", 3, "li\x80QkDx\x1b"},
		{a, "0lliQ<Esc>", 2, "liQ\x80kDx\x1b"},
		{a, "0lli<Right>Q<Esc>", 3, "li\x80QkDx\x1b"},
		{a, "0llvld", 2, "liDx\x1b"},
		{a, "0lvlld", 1, "lDx\x1b"},
		{a, "$", 6, a},
		{a, "0ll$", 6, a},
		{a, "0lldiw", 2, "likDx\x1b"},
		{a, "0llyl$p", 7, a + "\x80"},
		{b, "0w", 3, b},
		{b, "0ww", 6, b},
		{b, "0www", 8, b},
		{b, "0e", 1, b},
		{b, "0ee", 4, b},
		{b, "0eee", 7, b},
		{b, "0lll", 3, b},
		{b, "0llll", 4, b},
		{b, "$b", 8, b},
		{b, "$bb", 6, b},
		{b, "0llldw", 3, "ab cd\x80e"},
		{b, "0lllde", 3, "ab  cd\x80e"},
		{b, "0lllx", 3, "ab \x80 cd\x80e"},
		{b, "0lllviwd", 3, "ab  cd\x80e"},
	}
	for _, c := range cases {
		s := setup(t, "|"+c.line+"\nend")
		feedKeys(s, c.keys)
		if got := s.line(0); got != c.want || s.cursor.Byte != c.col || s.cursor.Line != 0 {
			t.Errorf("%q で %s: 行 %q、カーソル %v, want %q、0:%d", c.line, c.keys, got, s.cursor, c.want, c.col)
		}
	}
}
