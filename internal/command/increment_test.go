package command

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command/target"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/fold"
)

// incCase は、増減のキーのケースである。text の "|" がカーソルで、keys を打った後のテキストとカーソル（行:バイト）を比べる。
type incCase struct{ text, keys, want, cursor string }

// runIncCases は、cases を、語の組 words（nil なら既定）で流す。
func runIncCases(t *testing.T, words [][]string, cases []incCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(fmt.Sprintf("%q/%s", tc.text, tc.keys), func(t *testing.T) {
			s := setup(t, tc.text)
			if words != nil {
				s.IncWords = target.NewIncWords(words)
			}
			feedKeys(s, tc.keys)
			if got := s.buf.Text(); got != tc.want {
				t.Errorf("text = %q, want %q", got, tc.want)
			}
			if got := s.Cursor().String(); got != tc.cursor {
				t.Errorf("cursor = %s, want %s", got, tc.cursor)
			}
			if s.Mode() != ModeNormal {
				t.Errorf("mode = %v", s.Mode())
			}
		})
	}
}

// vimIncrementCases は、Vim 9.1 と突き合わせたケースである。
// 期待値は、2026-12-24 に `vim -Nu NONE -i NONE -n --not-a-term` で、'nrformats' を bin,hex にして取った。既定の bin,octal,hex は
// 先頭が 0 の数値を 8 進と読むので、10 進と読む FR-477 に合わせた。
var vimIncrementCases = []incCase{
	{"|retry 3 x", "<C-a>", "retry 4 x", "0:6"},
	{"a 5 |b", "<C-a>", "a 5 b", "0:4"},
	{"|a b", "<C-a>", "a b", "0:0"},
	{"|", "<C-a>", "", "0:0"},
	{"|a 5 b", "<C-a>u", "a 5 b", "0:0"},
	{"a 1|23 b", "<C-a>u", "a 123 b", "0:3"},
	{"a 1|23 b", "<C-a>u<C-r>", "a 124 b", "0:3"},
	{"|x -5", "<C-a>", "x -4", "0:3"},
	{"|x -1", "<C-a>", "x 0", "0:2"},
	{"x -|12", "<C-x>", "x -13", "0:4"},
	{"x |-12", "<C-a>", "x -11", "0:4"},
	{"|--port 8080", "<C-a>", "--port 8081", "0:10"},
	{"|x = -1", "<C-a>", "x = 0", "0:4"},
	{"|0", "<C-x>", "-1", "0:1"},
	{"|-0", "<C-a>", "1", "0:0"},
	{"|-0", "<C-x>", "-1", "0:1"},
	{"|9", "<C-a>", "10", "0:1"},
	{"|10", "<C-x>", "9", "0:0"},
	{"|-100", "<C-a>", "-99", "0:2"},
	{"|007", "<C-a>", "008", "0:2"},
	{"|099", "<C-a>", "100", "0:2"},
	{"|010", "<C-x>", "009", "0:2"},
	{"|000", "<C-x>", "-001", "0:3"},
	{"|-001", "<C-a>", "000", "0:2"},
	{"|-001", "<C-x>", "-002", "0:3"},
	{"|-0099", "<C-x>", "-0100", "0:4"},
	{"|1000", "<C-x>", "999", "0:2"},
	{"|x -0x5", "<C-a>", "x -0x6", "0:5"},
	{"|x -0x5", "<C-x>", "x -0x4", "0:5"},
	{"|0x0f", "<C-a>", "0x10", "0:3"},
	{"0x0|f", "<C-a>", "0x10", "0:3"},
	{"0|x0f", "<C-a>", "0x10", "0:3"},
	{"|0xff", "<C-a>", "0x100", "0:4"},
	{"|0x9", "<C-a>", "0xa", "0:2"},
	{"|0X9", "<C-a>", "0XA", "0:2"},
	{"|0xaB9", "<C-a>", "0xABA", "0:4"},
	{"|0xAb9", "<C-a>", "0xaba", "0:4"},
	{"|0b101", "<C-a>", "0b110", "0:4"},
	{"|0b111", "<C-a>", "0b1000", "0:5"},
	{"|0x", "<C-a>", "1x", "0:0"},
	{"|0b2", "<C-a>", "1b2", "0:0"},
	{"|日本 -5 語", "<C-a>", "日本 -4 語", "0:8"},
	{"日|本 9 語", "<C-a>", "日本 10 語", "0:8"},
	{"|5", "999999999<C-a>", "1000000004", "0:9"},
	{"|a 5", "5<C-a>.", "a 15", "0:3"},
	{"|a 5", "5<C-a>3..", "a 16", "0:3"},
	{"|a 1 2", "<C-a>w.", "a 2 3", "0:4"},
	{"|a 5\nb 7", "<C-a>j0.", "a 6\nb 8", "1:2"},
}

// ノーマルモードの <C-a> と <C-x> は、数値について Vim 9.1 と同じに動く。
//
// req: FR-477
func TestVimIncrement(t *testing.T) {
	runIncCases(t, nil, vimIncrementCases)
}

// vimVisualIncrementCases は、ビジュアルモードのケースで、期待値の取り方は vimIncrementCases と同じである。
var vimVisualIncrementCases = []incCase{
	{"a 1|2 b", "v<C-a>", "a 13 b", "0:3"},
	{"a |12 b", "v<C-a>", "a 22 b", "0:2"},
	{"|a 12 b", "v<C-a>", "a 12 b", "0:0"},
	{"a |12 b", "v<C-a>.", "a 32 b", "0:2"},
	{"|x = -12", "f1v$<C-a>", "x = -13", "0:5"},
	{"|x = -12", "f-v$<C-a>", "x = -11", "0:4"},
	{"|item-9", "f-v$<C-a>", "item-8", "0:4"},
	{"|x = -1", "f1v2<C-x>", "x = --1", "0:5"},
	{"|0x1f", "lv$<C-a>", "0x2f", "0:1"},
	{"|0x1f", "vl<C-a>", "1x1f", "0:0"},
	{"|0x1f", "v2l<C-a>", "0x2f", "0:0"},
	{"|0xff", "v2l<C-a>", "0x10f", "0:0"},
	{"|0b11", "v2l<C-a>", "0b101", "0:0"},
	{"|0xf12", "2lv$<C-a>", "0xf13", "0:2"},
	{"|10 20\n30 40", "llvj<C-a>", "10 21\n31 40", "0:2"},
	{"|99", "v$<C-a>..", "102", "0:0"},
	{"|99", "vl<C-a>.", "110", "0:0"},
	{"|1 1\n1 1\n1 1\n1 1", "Vj<C-a>jj.", "2 1\n2 1\n2 1\n2 1", "2:0"},
	{"|1 1\n1 1\n1 1\n1 1", "vj<C-a>jjl.", "2 1\n2 1\n1 2\n2 1", "2:1"},
	{"|1 1\n1 1\n1 1\n1 1", "Vj3<C-a>jj.", "4 1\n4 1\n4 1\n4 1", "2:0"},
	{"|1 1\n1 1\n1 1\n1 1", "Vj3g<C-a>jj.", "4 1\n7 1\n4 1\n7 1", "2:0"},
	{"|- 0\nx\n- 0\n- 0", "VGg<C-a>", "- 1\nx\n- 2\n- 3", "0:0"},
	{"|- 0\n- 0\n- 0", "VG2g<C-a>", "- 2\n- 4\n- 6", "0:0"},
	{"|- 0\n- 0\n- 0", "VG2g<C-x>", "- -2\n- -4\n- -6", "0:0"},
	{"|- 0\n- 0\n- 0", "VGg<C-a>u", "- 0\n- 0\n- 0", "0:0"},
	{"- 0\n- 0\n- |0", "Vkk<C-a>", "- 1\n- 1\n- 1", "0:0"},
	{"- 0\n- 0\n- |0", "vkk<C-a>", "- 1\n- 1\n- 1", "0:2"},
	{"- 0\n- 0\n- |0", "Vkk<C-a>u", "- 0\n- 0\n- 0", "0:2"},
	{"- 0\n- 0\n- |0", "Vkk<C-a>u<C-r>", "- 1\n- 1\n- 1", "0:2"},
	{"|- 0\n- 0\n- 0", "jlvj<C-a>u", "- 0\n- 0\n- 0", "1:1"},
	{"|12\n34\n\n56", "VG<C-a>", "13\n35\n\n57", "0:0"},
	{"|- 0\n- 9\n- 0", "VG<C-x>gv<C-a>", "- 0\n- 9\n- 0", "0:0"},
	{"|a b\n1", "V<C-a>", "a b\n1", "0:0"},
}

// ビジュアルモードの <C-a>、<C-x>、g<C-a>、g<C-x> は、数値について Vim 9.1 と同じに動く。
//
// req: FR-480
func TestVimVisualIncrement(t *testing.T) {
	runIncCases(t, nil, vimVisualIncrementCases)
}

// $ で行末まで選んだ 1 行の選択の後の . は、ファイルの最後の行でも、文字の数によらず行末までに働く
// （期待値は 2026-12-24 に Vim 9.1 で取った）。
//
// req: FR-06
func TestVimVisualDotToLineEnd(t *testing.T) {
	runIncCases(t, nil, []incCase{
		{"abcdefg|hi", "v$d0.", "", "0:0"},
		{"abcdefg|hi", "v$gU0.", "ABCDEFGHI", "0:0"},
		{"abcdefg|hi\nx", "v$gU0.", "ABCDEFGHI\nx", "0:0"},
		{"|99", "v$<C-a>..", "102", "0:0"},
		// 改行の無い最後の行で選んでも、ほかの行では改行まで選ぶ。
		{"abc\ndef\n|xyz", "v$dgg.", "def\n", "0:0"},
		{"abc\nabcd\n|abc", "v$dk0.", "abc\n", "1:0"},
		{"abc\nabcd\n|abc", "v$cX<Esc>gg0.", "Xabcd\nX", "0:0"},
		{"abc\ndef\n|xyz", "v$gUgg.", "ABC\ndef\nXYZ", "0:0"},
	})
	// $ の後の select-all の選択は、$ で選んだものではないので、記録した文字の数に働く。
	runIncCases(t, nil, []incCase{{"|abcdefgh", "4x$<Space>a~uu0.", "ABCDefgh", "0:0"}})
}

// 数値の規則のうち、Vim 9.1 と変えたもの。- の直前が文字、数字、_ なら符号と読まず、0x などは 0 より小さくせず、0o を扱い、
// 桁数の上限を置かない。
//
// req: FR-477
func TestIncrementNumberDiffs(t *testing.T) {
	runIncCases(t, nil, []incCase{
		{"|item-9", "<C-a>", "item-10", "0:6"},
		{"|x-1", "<C-a>", "x-2", "0:2"},
		{"|日本-5", "<C-a>", "日本-6", "0:7"},
		{"|か\u3099-5", "<C-a>", "か\u3099-6", "0:7"}, // 結合文字（濁点）の後
		{"|a_-5", "<C-a>", "a_-6", "0:3"},
		{"|1-5", "l<C-a>", "1-6", "0:2"},
		{"|)-5", "<C-a>", ")-4", "0:2"},
		{"|0x0", "<C-x>", "0x0", "0:2"},
		{"|0x05", "9<C-x>", "0x00", "0:3"},
		{"|0b1", "2<C-x>", "0b0", "0:2"},
		{"|0o17", "<C-a>", "0o20", "0:3"},
		{"|0O007", "<C-a>", "0O010", "0:4"},
		{"|0o0", "<C-x>", "0o0", "0:2"},
		{"|0o8", "<C-a>", "1o8", "0:0"},
		{"1920x10|89", "<C-a>", "1920x1090", "0:8"},
		{"|18446744073709551615", "<C-a>", "18446744073709551616", "0:19"},
		{"|-99999999999999999999", "<C-x>", "-100000000000000000000", "0:21"},
		{"|0xffffffffffffffffff", "<C-a>", "0x1000000000000000000", "0:20"},
		{"|x-1", "V<C-a>", "x-2", "0:0"},
		{"|0x0\n0x5", "VG9<C-x>", "0x0\n0x0", "0:0"},
		{"|a 5 b", "$<C-a>", "a 5 b", "0:4"},
	})
}

// 対象は、カーソルの下のもの、無ければ右側で最も近いものを、種類によらずに選ぶ。
//
// req: FR-477, FR-478, FR-479
func TestIncrementTargetChoice(t *testing.T) {
	runIncCases(t, nil, []incCase{
		{"|debug: true # 3", "<C-a>", "debug: false # 3", "0:11"},
		{"|retry 3 true", "<C-a>", "retry 4 true", "0:6"},
		{"debug: true # |3", "<C-a>", "debug: true # 4", "0:14"},
		{"debug: tr|ue # 3", "<C-a>", "debug: false # 3", "0:11"},
		{"debug: true| # 3", "<C-a>", "debug: true # 4", "0:14"},
		{"|v 2026-12-31 1", "<C-a>", "v 2027-01-01 1", "0:11"},
		{"|1 2026-12-31", "<C-a>", "2 2026-12-31", "0:0"},
	})
	// 始まりが同じなら長いものを選ぶ。
	runIncCases(t, [][]string{{"1st", "2nd"}, {"&&", "||"}, {"&&=", "||="}}, []incCase{
		{"x| 1st", "<C-a>", "x 2nd", "0:4"},
		{"x| 1th", "<C-a>", "x 2th", "0:2"},
		{"a| && b", "<C-a>", "a || b", "0:3"},
		{"a| &&= b", "<C-a>", "a ||= b", "0:4"},
	})
}

// 語は、全体が一致したときに、大文字と小文字の形を保って、組の中の次か前の語にする。
//
// req: FR-478
func TestIncrementWords(t *testing.T) {
	runIncCases(t, nil, []incCase{
		{"|true", "<C-a>", "false", "0:4"},
		{"|false", "<C-x>", "true", "0:3"},
		{"|True", "<C-a>", "False", "0:4"},
		{"|TRUE", "<C-a>", "FALSE", "0:4"},
		{"|tRuE", "<C-a>", "tRuE", "0:0"},
		{"|true", "2<C-a>", "true", "0:3"},
		{"|true", "3<C-a>", "false", "0:4"},
		{"|true", "<C-a>.", "true", "0:3"},
		{"|true", "999999999<C-x>", "false", "0:4"},
		{"|is_true", "<C-a>", "is_true", "0:0"},
		{"|trueish", "<C-a>", "trueish", "0:0"},
		{"|日true", "<C-a>", "日true", "0:0"},
		{"|(true)", "<C-a>", "(false)", "0:5"},
		{"|yes", "<C-a>", "yes", "0:0"},
		{"|true", "<C-a>u", "true", "0:0"},
		{"|true\nTrue\nx\nfalse", "VG<C-a>", "false\nFalse\nx\ntrue", "0:0"},
		{"|xtrue", "lv$<C-a>", "xtrue", "0:1"}, // 選択の外の文字でも、語の境界を見る
		{"|trueish", "v3l<C-a>", "trueish", "0:0"},
		{"|true", "vl<C-a>", "true", "0:0"},
	})
	runIncCases(t, [][]string{{"debug", "info", "warn", "error"}, {"月", "火"}, {"Foo", "bAr"}, {"foo", "x"}, {"&&", "||"}, {"a b", "c"}}, []incCase{
		{"|debug", "<C-a>", "info", "0:3"},
		{"|debug", "<C-x>", "error", "0:4"},
		{"|error", "<C-a>", "debug", "0:4"},
		{"|Warn", "2<C-a>", "Debug", "0:4"},
		{"|debug", "6<C-x>", "warn", "0:3"},
		{"|true", "<C-a>", "true", "0:0"}, // 書いた組は、既定の組を置き換える
		{"|5月", "l<C-a>", "5月", "0:1"},
		{"|(月)", "<C-a>", "(火)", "0:1"},
		{"|月曜", "<C-a>", "月曜", "0:0"},
		{"|Foo", "<C-a>", "bAr", "0:2"}, // 設定の表記に一致すれば、設定の表記のまま入れる
		{"|foo", "<C-a>", "x", "0:0"},   // 後の組でも、完全な一致を優先する
		{"|FOO", "<C-a>", "BAR", "0:2"}, // 形だけの一致は、先に書いた組を使う
		{"|a&&b", "<C-a>", "a||b", "0:2"},
		{"|a b", "<C-a>", "c", "0:0"},
		{"|C", "<C-a>", "A B", "0:2"},
	})
	runIncCases(t, [][]string{}, []incCase{{"|true 1", "<C-a>", "true 2", "0:5"}})
}

// 日付は、カーソルのある部分を増減し、手前からは日を増減する。
//
// req: FR-479
func TestIncrementDates(t *testing.T) {
	runIncCases(t, nil, []incCase{
		{"|2026-12-31", "<C-a>", "2027-12-31", "0:3"},
		{"2026-|12-31", "<C-a>", "2027-01-31", "0:6"},
		{"2026-12-|31", "<C-a>", "2027-01-01", "0:9"},
		{"2026|-12-31", "<C-x>", "2026-11-30", "0:6"},
		{"2026-12|-31", "<C-x>", "2026-12-30", "0:9"},
		{"|on 2026/12/31", "<C-a>", "on 2027/01/01", "0:12"},
		{"|on 2027/01/01", "<C-x>", "on 2026/12/31", "0:12"},
		{"2026-|01-31", "<C-a>", "2026-02-28", "0:6"},
		{"2024-0|2-29", "12<C-a>", "2025-02-28", "0:6"},
		{"|2024-02-29", "<C-a>", "2025-02-28", "0:3"},
		{"|2024-02-29", "4<C-a>", "2028-02-29", "0:3"},
		{"2026-|01-15", "13<C-x>", "2024-12-15", "0:6"},
		{"2026-|12-31", "<C-a>..", "2027-03-28", "0:6"},
		{"|x 2026-12-31", "<C-a>.u", "x 2027-01-01", "0:11"},
		// 年が 4 桁に収まらなければ、変えない。
		{"|9999-12-31", "<C-a>", "9999-12-31", "0:0"},
		{"9999-|12-31", "<C-a>", "9999-12-31", "0:5"},
		{"9999-12-|31", "<C-a>", "9999-12-31", "0:8"},
		{"|0001-01-01", "<C-x>", "0001-01-01", "0:0"},
		{"0001-01-|01", "<C-x>", "0001-01-01", "0:8"},
		{"|2026-12-31", "999999999<C-a>", "2026-12-31", "0:0"},
		{"2026-12-|31", "999999999<C-x>", "2026-12-31", "0:8"},
		// 日付と重なる数値は対象にしない。日付の前の - は、符号と読まない。
		{"| -2026-12-31", "<C-a>", " -2027-01-01", "0:11"},
		{" |-2026-12-31", "<C-a>", " -2027-01-01", "0:11"},
		{" -|2026-12-31", "<C-a>", " -2027-12-31", "0:5"},
		{"|[x]-2026-12-31", "<C-x>", "[x]-2026-12-30", "0:13"},
		{"| -2026-12-31\n -2026-12-31", "VGg<C-a>", " -2027-01-01\n -2027-01-02", "0:0"},
		{"|-2026/12/31 -5", "$<C-a>", "-2026/12/31 -4", "0:13"},
		{"|-2026-12-31-5", "$<C-a>", "-2026-12-31-6", "0:12"},
		{"| -2026-13-31", "<C-a>", " -2025-13-31", "0:5"},
		{" |-2026-12-31", "v4l<C-a>", " -2025-12-31", "0:1"},
		{"|2026-12-31 -2026-12-31", "f 3<C-a>", "2026-12-31 -2027-01-03", "0:21"},
		// 日付でないものは、数値として扱う。
		{"2026-|13-45", "<C-a>", "2026-14-45", "0:6"},
		{"2026-02-|29", "<C-a>", "2026-02-30", "0:9"},
		{"2026-|12/31", "<C-a>", "2026-13/31", "0:6"},
		{"12026-|12-31", "<C-a>", "12026-13-31", "0:7"},
		{"2026-|12-311", "<C-a>", "2026-13-311", "0:6"},
		{"0000-|12-31", "<C-a>", "0000-13-31", "0:6"},
		{"|12/31", "<C-a>", "13/31", "0:1"},
		// ビジュアルモードでは日を増減する。日付の一部だけを選べば、日付とは読まない。
		{"|2026-12-30\n2026-12-30\n9999-12-31\n2026-12-30", "VGg<C-a>", "2026-12-31\n2027-01-01\n9999-12-31\n2027-01-03", "0:0"},
		{"2026-|12-31", "vl<C-a>", "2026-13-31", "0:5"},
		{"|x 2026-12-31", "fxv$<C-a>", "x 2027-01-01", "0:0"},
		{"|12026-12-31", "lv$<C-a>", "12027-12-31", "0:1"},
	})
}

// ノーマルモードの空でない行に対象が無いか、増減できなければ、失敗してマクロの再生を止め、ドットリピートの対象も変えない。
// 空の行と、ビジュアルモードで対象が無いときは、失敗にしない（どちらも Vim 9.1 と同じ）。0x0 の <C-x> のように結果が同じだけのときも同じである。
//
// req: FR-477, FR-480
func TestIncrementFails(t *testing.T) {
	for _, tc := range []struct {
		text, keys string
		fail       bool
	}{
		{"a 5 |b", "<C-a>", true},
		{"|  ", "<C-a>", true},
		{"|", "<C-x>", false},
		{"|", "V<C-x>", false},
		{"|a b", "V<C-a>", false},
		{"|a b", "v<C-a>", false},
		{"|a b", "Vg<C-x>", false},
		{"9999-12-|31", "<C-a>", true},
		{"|9999-12-31", "V<C-a>", true},
		{"|9999-12-31\n1", "Vj<C-a>", false},
		{"|port0", "<C-x>", false},
		{"|0x0", "<C-x>", false},
		{"|0x0", "V<C-x>", false},
		{"|a\n1", "VG<C-a>", false},
	} {
		s := setup(t, tc.text)
		rs := feedKeys(s, tc.keys)
		if err := rs[len(rs)-1].Err; errors.Is(err, ErrFailed) != tc.fail {
			t.Errorf("%q %s: err = %v, 失敗 %v のはず", tc.text, tc.keys, err, tc.fail)
		}
		if s.Mode() != ModeNormal {
			t.Errorf("%q %s: mode = %v", tc.text, tc.keys, s.Mode())
		}
	}
	s := setup(t, "|a b")
	feedKeys(s, "qa<C-a>xqu")
	if got := s.buf.Text(); got != "a b" {
		t.Fatalf("前提: text = %q", got)
	}
	feedKeys(s, "@a")
	if got := s.buf.Text(); got != "a b" {
		t.Errorf("失敗した <C-a> の後も再生を続けた: %q", got)
	}
	s = setup(t, "|abc")
	feedKeys(s, "x<C-a>.")
	if got := s.buf.Text(); got != "c" {
		t.Errorf("失敗した <C-a> の後の . の結果 = %q, want c", got)
	}
}

// 行ごとに増やすマクロは、空の行と、ビジュアルモードでは対象の無い行も越えて進む。失敗にしなかった操作は、対象が無くても . が繰り返す。
// 対象の無いビジュアルモードの操作の後も、カーソルは選択の始まり（行単位では行の先頭）へ移す。
// 期待値は、2026-12-24 に vimIncrementCases と同じ方法で取った。
//
// req: FR-477, FR-480
func TestVimIncrementNoTarget(t *testing.T) {
	runIncCases(t, nil, []incCase{
		{"|a1\n\nb1\nc1", "qa0<C-a>jq3@a", "a2\n\nb2\nc2", "3:1"},
		{"|a1\nzz\nb1\nc1", "qa0<C-a>jq3@a", "a2\nzz\nb1\nc1", "1:0"},
		{"|a1\n  \nb1\nc1", "qa0<C-a>jq3@a", "a2\n  \nb1\nc1", "1:0"},
		{"|a1\n\nb1\nc1", "qaV<C-a>jq3@a", "a2\n\nb2\nc2", "3:0"},
		{"|a1\nzz\nb1\nc1", "qaV<C-a>jq3@a", "a2\nzz\nb2\nc2", "3:0"},
		{"|a1\nzz\nb1\nc1", "qaVg<C-x>jq3@a", "a0\nzz\nb0\nc0", "3:0"},
		{"|abc\n\n5 a", "xj3<C-a>j.", "bc\n\n8 a", "2:0"},
		{"|abc\n5 a\n6", "xV3<C-a>j.", "bc\n8 a\n6", "1:0"},
		{"b\na|b", "vk<C-a>", "b\nab", "0:0"},
		{"abc\na|b", "Vk<C-a>", "abc\nab", "0:0"},
	})
}

// 空の行の <C-a> は失敗しないので、自分を呼ぶマクロは対象の無いことでは止まらない。入れ子の上限と、中断（<C-c>）で止まる。
//
// req: FR-477
func TestIncrementEmptyLineMacroStops(t *testing.T) {
	for _, keys := range []string{"<C-a>@a", "V<C-a>@a"} {
		s := setup(t, "|")
		s.registers.named[0] = Register{Text: rawText(editcmd.MustParseKeys(keys)), keys: editcmd.MustParseKeys(keys), filled: true}
		before := s.KeysFed()
		rs := feedKeys(s, "@a")
		if err := rs[len(rs)-1].Err; !errors.Is(err, ErrFailed) || !strings.Contains(err.Error(), "nested") {
			t.Errorf("%s: err = %v, want 入れ子の上限", keys, err)
		}
		if n := s.KeysFed() - before; n < maxPlayDepth || n > 5*maxPlayDepth {
			t.Errorf("%s: 解釈したキー = %d", keys, n)
		}
		if s.Mode() != ModeNormal {
			t.Errorf("%s: mode = %v", keys, s.Mode())
		}

		calls := 0
		s.Interrupted = func() bool { calls++; return calls >= 20 }
		rs = feedKeys(s, "999999999@a")
		if err := rs[len(rs)-1].Err; !errors.Is(err, ErrInterrupted) {
			t.Errorf("%s: err = %v, want 中断", keys, err)
		}
		if s.Mode() != ModeNormal || s.buf.Text() != "" {
			t.Errorf("%s: 中断の後: mode = %v, text = %q", keys, s.Mode(), s.buf.Text())
		}
	}
}

// 数字の直前が、文字、数字、_ か、符号と読まない - なら、結果を 0 で止める。それ以外では負の数にする。
//
// req: FR-477, FR-480
func TestIncrementStopsAtZero(t *testing.T) {
	runIncCases(t, nil, []incCase{
		{"|port0", "<C-x>", "port0", "0:4"},
		{"|port0", "<C-x><C-a>", "port1", "0:4"},
		{"|port5", "10<C-x>", "port0", "0:4"},
		{"|port007", "9<C-x>", "port000", "0:6"},
		{"|a_1", "2<C-x>", "a_0", "0:2"},
		{"|日本1", "2<C-x>", "日本0", "0:6"},
		{"|item-0", "<C-x>", "item-0", "0:5"},
		{"|item-3", "5<C-x>", "item-0", "0:5"},
		{"|2026-13-01", "$5<C-x>", "2026-13-00", "0:9"},
		{"|item-3\nitem-3\nitem-3\nitem-3\nitem-3", "VGg<C-x>", "item-2\nitem-1\nitem-0\nitem-0\nitem-0", "0:0"},
		{"a 1|2 b", "v5<C-x>", "a 10 b", "0:3"}, // 選択の外の数字も、直前の文字として見る
		{"port|0", "v<C-x>", "port0", "0:4"},
		// 負の符号と読み戻せる所
		{"|x = 0", "<C-x>", "x = -1", "0:5"},
		{"|x = -1", "<C-x>", "x = -2", "0:5"},
		{"v1.|0", "<C-x>", "v1.-1", "0:4"},
		{"v1.|0", "<C-x><C-a>", "v1.0", "0:3"},
		{"|(0)", "<C-x>", "(-1)", "0:2"},
		{"|\xff0", "<C-x>", "\xff-1", "0:2"},
	})
}

// 1 回の操作は、アンドゥの 1 単位である。編集の範囲は、変わる部分だけである。
//
// req: FR-477, FR-480
func TestIncrementEdits(t *testing.T) {
	for _, tc := range []struct{ text, keys, want string }{
		{"|a 129 b", "<C-a>", "0:3-0:5=30"},
		{"|a 100 b", "<C-x>", "0:2-0:5=99"},
		{"|a 199 b", "<C-a>", "0:2-0:5=200"},
		{"|x -1", "<C-a>", "0:2-0:4=0"},
		{"|true", "<C-a>", "0:0-0:3=fals"},
		{"|x 2026-12-30", "<C-a>", "0:11-0:12=1"},
		{"|1\nx\n3", "VG<C-a>", "0:0-0:1=2 2:0-2:1=4"},
		{"|0x0", "<C-x>", ""},
	} {
		s := setup(t, tc.text)
		before := s.buf.Text()
		var got []string
		for _, r := range feedKeys(s, tc.keys) {
			for _, ch := range r.Changes {
				for _, e := range ch.Edits {
					got = append(got, fmt.Sprintf("%v-%v=%s", e.Range.Start, e.Range.End, e.Text))
				}
			}
		}
		if g := strings.Join(got, " "); g != tc.want {
			t.Errorf("%q %s: edits = %s, want %s", tc.text, tc.keys, g, tc.want)
		}
		feedKeys(s, "u")
		if got := s.buf.Text(); got != before {
			t.Errorf("%q %s: u の後 = %q", tc.text, tc.keys, got)
		}
	}
}

// 不正な UTF-8 を含む行と、多バイト文字の行と、行末でも、対象だけを変える。
//
// req: FR-477, FR-478, FR-480
func TestIncrementInvalidUTF8(t *testing.T) {
	runIncCases(t, nil, []incCase{
		{"|\xff\xe3 -5\xff", "<C-a>", "\xff\xe3 -4\xff", "0:4"},
		{"|\xff-5", "<C-a>", "\xff-4", "0:2"}, // 不正なバイトは文字ではないので、- は符号である
		{"|\xe3true\xff", "<C-a>", "\xe3false\xff", "0:5"},
		{"|\xff2026-12-31\xff", "V<C-a>", "\xff2027-01-01\xff", "0:0"},
		{"|あ1い2", "<C-a>", "あ2い2", "0:3"},
		{"あ1|い2", "<C-a>", "あ1い3", "0:7"},
		{"あ1い|2", "<C-a>", "あ1い3", "0:7"},
		{"|あ1い2", "lvl<C-a>", "あ2い2", "0:3"},
	})
}

// 編集を禁止したバッファでは、どのキーも断る。
//
// req: FR-85
func TestIncrementReadOnly(t *testing.T) {
	for _, keys := range []string{"<C-a>", "<C-x>", "V<C-a>", "Vg<C-x>"} {
		s := setup(t, "|1")
		s.buf.SetReadOnly(true)
		rs := feedKeys(s, keys)
		if err := rs[len(rs)-1].Err; !errors.Is(err, buffer.ErrReadOnly) || s.buf.Text() != "1" {
			t.Errorf("%s: err = %v, text = %q", keys, err, s.buf.Text())
		}
	}
}

// 閉じた範囲の行では、範囲を開いてから変える。行単位の選択は範囲の全体に働き、隠した行を変えるなら開く。
// 隠した行に対象が無ければ、範囲は閉じたままで、残る行だけを変える。
//
// req: FR-469, FR-477, FR-480
func TestIncrementFolds(t *testing.T) {
	for _, tc := range []struct{ text, keys, want, view string }{
		{"1\n2\n3\n4", "<C-a>", "1\n3\n3\n4", ".... 2,0 normal"},
		{"1\n2\n3\n4", "V<C-a>", "1\n3\n4\n4", ".... 2,0 normal"},
		{"1\nx\n3\n4", "V<C-a>", "1\nx\n4\n4", ".... 2,0 normal"},
		{"1\n2\nx\n4", "V<C-a>", "1\n3\nx\n4", ".#-. 2,0 normal"},
		{"1\nx\nx\n4", "V<C-a>", "1\nx\nx\n4", ".#-. 2,0 normal"},
		{"1\nx\nx\n4", "<C-a>", "1\nx\nx\n4", ".#-. 2,0 normal"},
		{"1\n0\n0\n0", "Vjg<C-a>", "1\n1\n2\n3", ".... 2,0 normal"},
	} {
		s := setup(t, tc.text)
		tb := &fold.Table{}
		tb.Set("x", []fold.Span{{Start: 1, End: 3}}, 4)
		s.Folds = func() *fold.Table { return tb }
		s.SetCursor(pos(1, 0))
		feedKeys(s, "zc"+tc.keys)
		if got := s.buf.Text(); got != tc.want {
			t.Errorf("%q %s: text = %q, want %q", tc.text, tc.keys, got, tc.want)
		}
		if got := foldView(s, tb); got != tc.view {
			t.Errorf("%q %s: %s, want %s", tc.text, tc.keys, got, tc.view)
		}
	}
}
