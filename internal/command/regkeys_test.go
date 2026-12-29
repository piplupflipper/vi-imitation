package command

import (
	"reflect"
	"testing"
	"unicode/utf8"

	"github.com/piplupflipper/vi-imitation/internal/editcmd"
)

// 修飾キーの無い特殊キーと、修飾キーの付いたキーの内部の列は、Vim 9.1 と同じバイトになる。
// 期待値は、Vim 9.1 で "\<Del>" などの文字列のバイトを 16 進で書き出して確かめた（vim -Nu NONE -n --not-a-term。2026-12-02）。
// 修飾キーの付いたキーは、Vim が短い形にしないもの（<C-Up>、<M-Left>、<C-Tab> など）だけを並べる。
//
// req: FR-350
func TestRawTextVimBytes(t *testing.T) {
	cases := map[string]string{
		"<Del>":              "\x80kD",
		"<Up>":               "\x80ku",
		"<Down>":             "\x80kd",
		"<Left>":             "\x80kl",
		"<Right>":            "\x80kr",
		"<Home>":             "\x80kh",
		"<End>":              "\x80@7",
		"<PageUp>":           "\x80kP",
		"<PageDown>":         "\x80kN",
		"<Insert>":           "\x80kI",
		"<F1>":               "\x80k1",
		"<F2>":               "\x80k2",
		"<F9>":               "\x80k9",
		"<F10>":              "\x80k;",
		"<F11>":              "\x80F1",
		"<F12>":              "\x80F2",
		"<F13>":              "\x80F3",
		"<F19>":              "\x80F9",
		"<F20>":              "\x80FA",
		"<LeftMouse>":        "\x80\xfd\x2c",
		"<LeftDrag>":         "\x80\xfd\x2d",
		"<LeftRelease>":      "\x80\xfd\x2e",
		"<MiddleMouse>":      "\x80\xfd\x2f",
		"<MiddleDrag>":       "\x80\xfd\x30",
		"<MiddleRelease>":    "\x80\xfd\x31",
		"<RightMouse>":       "\x80\xfd\x32",
		"<RightDrag>":        "\x80\xfd\x33",
		"<RightRelease>":     "\x80\xfd\x34",
		"<ScrollWheelUp>":    "\x80\xfd\x4b",
		"<ScrollWheelDown>":  "\x80\xfd\x4c",
		"<ScrollWheelLeft>":  "\x80\xfd\x4e",
		"<ScrollWheelRight>": "\x80\xfd\x4d",
		"<2-LeftMouse>":      "\x80\xfc\x20\x80\xfd\x2c",
		"<3-LeftMouse>":      "\x80\xfc\x40\x80\xfd\x2c",
		"<4-RightMouse>":     "\x80\xfc\x60\x80\xfd\x32",
		"<C-Up>":             "\x80\xfc\x04\x80ku",
		"<C-Del>":            "\x80\xfc\x04\x80kD",
		"<M-Del>":            "\x80\xfc\x08\x80kD",
		"<M-Left>":           "\x80\xfc\x08\x80kl",
		"<C-F5>":             "\x80\xfc\x04\x80k5",
		"<C-BS>":             "\x80\xfc\x04\x80kb",
		"<C-Tab>":            "\x80\xfc\x04\t",
		"<S-CR>":             "\x80\xfc\x02\r",
		"<C-CR>":             "\x80\xfc\x04\r",
		"<S-Esc>":            "\x80\xfc\x02\x1b",
		"<C-;>":              "\x80\xfc\x04;",
		"<S-Space>":          "\x80\xfc\x02 ",
		"<C-Space>":          "\x80\xfc\x04 ",
		"<C-lt>":             "\x80\xfc\x04<",
		"<C-é>":              "\x80\xfc\x04é",
		"<M-é>":              "\x80\xfc\x08é",
		"<S-1>":              "\x80\xfc\x021",
		"<C-1>":              "\x80\xfc\x041",
		"<M-Up>":             "\x80\xfc\x08\x80ku",
		// 今までと同じ形のキー。
		"a":       "a",
		"<Esc>":   "\x1b",
		"<CR>":    "\r",
		"<Tab>":   "\t",
		"<BS>":    "\x08",
		"<C-a>":   "\x01",
		"<C-z>":   "\x1a",
		"<Space>": " ",
		"<lt>":    "<",
		"あ":       "あ",
	}
	for keys, want := range cases {
		ks := editcmd.MustParseKeys(keys)
		if got := rawText(ks); got != want {
			t.Errorf("rawText(%s) = %q, want %q", keys, got, want)
		}
		if got := keysFromText(want); !reflect.DeepEqual(got, ks) {
			t.Errorf("keysFromText(%q) = %v, want %s", want, editcmd.KeysString(got), keys)
		}
	}
}

// 本体のすべての種類のキーと、修飾キーの組み合わせは、rawText で書いて keysFromText で読むと元のキーに戻る。
// 修飾キーの付いたキーは、Vim と違う短い形を使わないものも含めて往復する（Vim と違う点は docs/vim-differences.md）。
//
// req: FR-350
func TestRawTextRoundTrip(t *testing.T) {
	var keys []editcmd.Key
	// 名前を持つすべての特殊キーの種類を回る。editcmd に種類を足すと名前も足すので、ここに現れる（PR #508 のレビューの推奨 2）。
	codes := editcmd.Codes()
	if len(codes) < int(editcmd.CodeScrollWheelRight) {
		t.Fatalf("editcmd.Codes が %d 種類しか返さない", len(codes))
	}
	for _, c := range codes {
		keys = append(keys, editcmd.Special(c))
	}
	for _, r := range []rune{'a', 'z', 'A', '1', ';', '<', ' ', '[', '@', 'é', 'あ', 0x80, utf8.RuneError} {
		keys = append(keys, editcmd.Rune(r))
	}
	mods := []editcmd.Mod{
		0, editcmd.ModCtrl, editcmd.ModAlt, editcmd.ModShift, editcmd.ModCtrl | editcmd.ModAlt,
		editcmd.ModCtrl | editcmd.ModShift, editcmd.ModAlt | editcmd.ModShift, editcmd.ModCtrl | editcmd.ModAlt | editcmd.ModShift,
	}
	var all []editcmd.Key
	for _, k := range keys {
		for _, m := range mods {
			mk := editcmd.Key{Code: k.Code, Rune: k.Rune, Mod: m}.Normalize()
			all = append(all, mk)
			if mk.IsMousePress() {
				for n := 2; n <= 4; n++ {
					all = append(all, mk.WithClicks(n))
				}
			}
		}
	}
	for _, k := range all {
		text := rawText([]editcmd.Key{k})
		if text == k.String() && k.Code != editcmd.CodeRune {
			t.Errorf("%s を内部の列にできない", k)
		}
		if got := keysFromText(text); !reflect.DeepEqual(got, []editcmd.Key{k}) {
			t.Errorf("keysFromText(rawText(%s)) = %v（%q）", k, editcmd.KeysString(got), text)
		}
	}
	// 続けて並べても、境目がずれない。
	text := rawText(all)
	if got := keysFromText(text); !reflect.DeepEqual(got, all) {
		t.Errorf("続けた列が往復しない")
	}
}

// 本文に書かれたキーの表記は、文字として読む。内部の列として読めない 0x80 と不正な UTF-8 は、1 バイトを U+FFFD の文字にする。
//
// req: FR-350
func TestKeysFromTextLiteral(t *testing.T) {
	bad := editcmd.Rune(utf8.RuneError)
	cases := map[string][]editcmd.Key{
		"<Del>":    editcmd.MustParseKeys("<lt>Del>"),
		"<Up>x":    editcmd.MustParseKeys("<lt>Up>x"),
		"\u0080kD": {editcmd.Rune(0x80), editcmd.Rune('k'), editcmd.Rune('D')},
		"\x80":     {bad},
		"\x80k":    {bad, editcmd.Rune('k')},
		"\x80zzx":  editcmd.MustParseKeys("�zzx"),
		// 知らない KS_EXTRA の値。0xfd は 1 バイトの U+FFFD、0x01 は <C-a> として読む。
		"\x80\xfd\x01": append([]editcmd.Key{bad, bad}, editcmd.MustParseKeys("<C-a>")...),
		// 修飾キーの後にキーが無いか、読めないバイトが続く。0x04 は <C-d> として読む。
		"\x80\xfc\x04":     append([]editcmd.Key{bad, bad}, editcmd.MustParseKeys("<C-d>")...),
		"\x80\xfc\x04\xff": append([]editcmd.Key{bad, bad}, append(editcmd.MustParseKeys("<C-d>"), bad)...),
		"\xff\x80kD":       {bad, editcmd.Special(editcmd.CodeDelete)},
		// Vim の <BS>（kb）と <M-> のビット（0x10）も読む。
		"\x80kb":        {editcmd.Special(editcmd.CodeBackspace)},
		"\x80\xfc\x10x": editcmd.MustParseKeys("<M-x>"),
		// 修飾キーの列は重ねない。外側の列は読めない 0x80 として扱い、内側の列から読み直す（Shift を落とさない）。
		"\x80\xfc\x04\x80\xfc\x02x": append([]editcmd.Key{bad, bad}, editcmd.MustParseKeys("<C-d>X")...),
	}
	for text, want := range cases {
		if got := keysFromText(text); !reflect.DeepEqual(got, want) {
			t.Errorf("keysFromText(%q) = %v, want %v", text, editcmd.KeysString(got), editcmd.KeysString(want))
		}
	}
}

// 壊れた内部の列が並んだテキストも、長さに比例する時間で読む（PR #508 のレビューの必須 2）。
// 直す前は、修飾キーの列を入れ子に読み直したので、"\x80\xfc\x04" の繰り返しの 192,000 バイトに 18.4 秒かかった（レビューの測定）。
// 時間で見ると、遅い機械や負荷のある機械で落ちるので、キーを読む関数を呼んだ回数で見る（#1116）。
// 1 つのキーにつき、修飾キーの列の外側と内側の 2 回までである。重ねて読み直す実装では、回数が長さの 2 乗に比例する。
//
// req: FR-350
func TestKeysFromTextLinear(t *testing.T) {
	const size = 1 << 15
	repeat := func(unit string) string {
		b := make([]byte, 0, size+len(unit))
		for len(b) < size {
			b = append(b, unit...)
		}
		return string(b)
	}
	inputs := map[string]string{
		"修飾キーの列の繰り返し":     repeat("\x80\xfc\x04"),
		"修飾キーの列の後に修飾キーの列": repeat("\x80\xfc\x04\x80\xfc"),
		"途中で切れた列":         repeat("\x80\xfc"),
		"0x80 だけ":         repeat("\x80"),
		"読める修飾キーの列":       repeat("\x80\xfc\x04\x80kl"),
	}
	for name, text := range inputs {
		r := rawKeyReader{text: text}
		keys := r.all()
		if limit := 2 * len(keys); r.reads > limit {
			t.Errorf("%s: %d バイト（キー %d 個）の解読で %d 回読んだ, want %d 回以下", name, len(text), len(keys), r.reads, limit)
		}
		if len(keys) == 0 || len(keys) > len(text) {
			t.Errorf("%s: キーの数 %d", name, len(keys))
		}
	}
}

// 本文に <Del> と書かれた行を取り込んだマクロは、<Del> を 5 文字の文字として打つ（Vim 9.1 と同じ。2026-12-02 に確かめた）。
//
// req: FR-350
func TestMacroLiteralKeyNotation(t *testing.T) {
	s := setup(t, "|abc\nA<Del>")
	feedKeys(s, `j0"ay$k0@a<Esc>`)
	if got := s.buf.Text(); got != "abc<Del>\nA<Del>" {
		t.Errorf("text = %q", got)
	}
}
