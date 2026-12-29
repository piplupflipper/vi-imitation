package editor

import (
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command"
)

// remapText は、キーの列の割り当てのテストの本文である。
const remapText = "one (two) x three four five\nsix seven\neight\nnine\nten"

// remapCase は、キーの列の割り当て maps（モードの名前から、左辺と右辺の対応）で at から steps を打った後の、本文とカーソルの期待値である。
// steps は typeSteps に渡す。
type remapCase struct {
	name  string
	maps  map[string]map[string]string
	at    buffer.Position
	steps []string
	text  string
	want  buffer.Position
}

// runRemapCases は、cases を、時間切れが typeSteps の keyTimeoutStep だけで起きるエディタで確かめる。
func runRemapCases(t *testing.T, cases []remapCase) {
	t.Helper()
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			dir := writeFiles(t, map[string]string{"a.txt": remapText + "\n"})
			h := start(t, Config{WorkDir: dir, Keymap: tt.maps, KeyTimeout: time.Hour}, "a.txt")
			h.e.do(func() { h.cur().state.SetCursor(tt.at) })
			h.typeSteps(tt.steps...)
			if got := h.text(); got != tt.text {
				t.Errorf("%q の後の本文 = %q, want %q", tt.steps, got, tt.text)
			}
			if got := h.cursor(); got != tt.want {
				t.Errorf("%q の後のカーソル = %+v, want %+v", tt.steps, got, tt.want)
			}
		})
	}
}

// normalKeys は、ノーマルモードだけの割り当てを、設定の keymap の形にする。pairs は左辺と右辺を交互に並べる。
func normalKeys(pairs ...string) map[string]map[string]string {
	m := map[string]string{}
	for i := 1; i < len(pairs); i += 2 {
		m[pairs[i-1]] = pairs[i]
	}
	return map[string]map[string]string{"normal": m}
}

// 割り当ての途中まで一致して外れたキーの列は、先頭のキーを State が解釈した後のモードで、残りのキーの割り当てを引く（#1027）。
// オペレーターの後と、文字を待つ間のキーは展開せず、列が終わった後のキーと、モードが変わった後のキーは、そのモードの割り当てで展開する。
//
// 期待値は、2026-12-29 に Vim 9.1 で、同じ割り当て（nnoremap など）と feedkeys(keys, "xt") で確かめた。
//
// req: FR-41
func TestKeymapMidCommand(t *testing.T) {
	const rest = "\nsix seven\neight\nnine\nten"
	at := func(line, col int) buffer.Position { return buffer.Position{Line: line, Byte: col} }
	dx := normalKeys("dx", "x", "w", "$")
	runRemapCases(t, []remapCase{
		{"dw", dx, at(0, 0), []string{"dw"}, "(two) x three four five" + rest, at(0, 0)},
		{"d2w", dx, at(0, 0), []string{"d2w"}, "two) x three four five" + rest, at(0, 0)},
		{"2dw", dx, at(0, 0), []string{"2dw"}, "two) x three four five" + rest, at(0, 0)},
		{"時間切れの後の w", dx, at(0, 0), []string{"d", keyTimeoutStep, "w"}, "(two) x three four five" + rest, at(0, 0)},
		{"当たる dx と w", dx, at(0, 0), []string{"dxw"}, "ne (two) x three four five" + rest, at(0, 25)},
		{"f の文字", normalKeys("fx", "x", "w", "$"), at(0, 0), []string{"fwx"}, "one (to) x three four five" + rest, at(0, 6)},
		{"t の文字", normalKeys("tx", "x", "w", "$"), at(0, 0), []string{"twx"}, "one (wo) x three four five" + rest, at(0, 5)},
		{"r の文字", normalKeys("rx", "x", "w", "$"), at(0, 0), []string{"rw"}, "wne (two) x three four five" + rest, at(0, 0)},
		{"レジスターの名前", normalKeys(`"x`, "x", "a", "$"), at(0, 0), []string{`"adw`}, "(two) x three four five" + rest, at(0, 0)},
		{"q と @ の名前", normalKeys("qx", "x", "@x", "x", "a", "$"), at(0, 0), []string{"qaxq@a"}, "e (two) x three four five" + rest, at(0, 0)},
		{"g の後", normalKeys("gx", "x", "J", "$"), at(1, 0), []string{"gJ"}, "one (two) x three four five\nsix seveneight\nnine\nten", at(1, 9)},
		{"gU の対象", normalKeys("gx", "x", "U", "$", "w", "$"), at(0, 0), []string{"gUw"}, "ONE (two) x three four five" + rest, at(0, 0)},
		{"<C-w> の後", normalKeys("<C-w>v", "x", "w", "$"), at(0, 0), []string{"<C-w>wx"}, "ne (two) x three four five" + rest, at(0, 0)},
		{"di(", normalKeys("dix", "x", "i", "$", "(", "$"), at(0, 6), []string{"di("}, "one () x three four five" + rest, at(0, 5)},
		{"da(", normalKeys("dx", "x", "a", "$", "(", "$"), at(0, 6), []string{"da("}, "one  x three four five" + rest, at(0, 4)},

		{"外れた後の別の割り当て", normalKeys("wbd", "$", "b", "$", "bx", "j"), at(0, 0), []string{"wbx"}, remapText, at(1, 4)},
		{"短い割り当てに決めた後", normalKeys("ab", "x", "abcd", "$", "c", "x"), at(0, 0), []string{"abce"}, "e (two) x three four five" + rest, at(0, 2)},
		{"オペレーターに展開した後", normalKeys("Q", "d", "Qab", "x", "a", "$", "w", "$"), at(0, 0), []string{"Qaw"}, "(two) x three four five" + rest, at(0, 0)},
		{"失敗したキーの後", normalKeys("hx", "x"), at(0, 0), []string{"hlx"}, "oe (two) x three four five" + rest, at(0, 1)},
		{"失敗した展開の後", normalKeys("Q", "hx", "Qab", "x"), at(0, 0), []string{"Qlx"}, "oe (two) x three four five" + rest, at(0, 1)},
		// iab と hab を割り当てると、キーの一覧の ia? と ha? が登録され、State は i と h の後で次のキーを待つ。
		{"3 個の割り当てと頭の重なる i", normalKeys("iab", "x"), at(0, 0), []string{"ix<Esc>"}, "xone (two) x three four five" + rest, at(0, 0)},
		{"3 個の割り当てと頭の重なる右辺", normalKeys("Q", "ix<Esc>", "iab", "x"), at(0, 0), []string{"Q"}, "xone (two) x three four five" + rest, at(0, 0)},
		{"3 個の割り当てと頭の重なる右辺の失敗", normalKeys("Q", "hx", "hab", "x"), at(0, 0), []string{"Ql"}, remapText, at(0, 1)},

		{
			"インサートモードへ移った後",
			map[string]map[string]string{"normal": {"ix": "x", "j": "$"}, "insert": {"jk": "<Esc>"}},
			at(0, 0),
			[]string{"ijkx"},
			"ne (two) x three four five" + rest, at(0, 0),
		},
		{
			"コマンドラインへ移った後",
			map[string]map[string]string{"normal": {":x": "x", "s": "$"}, "commandLine": {"s": "d"}},
			at(0, 0),
			[]string{":s<CR>"},
			"six seven\neight\nnine\nten", at(0, 0),
		},
		{
			"ビジュアルモードへ移った後",
			map[string]map[string]string{"normal": {"vx": "x", "w": "$"}, "visual": {"w": "l"}},
			at(0, 0),
			[]string{"vwd"},
			"e (two) x three four five" + rest, at(0, 0),
		},
	})
}

// 回数とレジスターの後でも、キーの列の割り当てを引く。回数の途中の 0 は回数の続きで、0 の割り当てを引かない（#634）。
// 右辺が : で始まれば、回数はコマンドラインの範囲（.,.+2）になる。
//
// 期待値は、TestKeymapMidCommand と同じく、2026-12-29 に Vim 9.1 で確かめた。
//
// req: FR-41
func TestKeymapAfterCount(t *testing.T) {
	const rest = "\nsix seven\neight\nnine\nten"
	at := func(line, col int) buffer.Position { return buffer.Position{Line: line, Byte: col} }
	visual := func(lhs, rhs string) map[string]map[string]string {
		return map[string]map[string]string{"normal": {"w": "$"}, "visual": {lhs: rhs}}
	}
	runRemapCases(t, []remapCase{
		{"3w", normalKeys("w", "l"), at(0, 0), []string{"3wx"}, "one(two) x three four five" + rest, at(0, 3)},
		{"3<F2>", normalKeys("<F2>", "x"), at(0, 0), []string{"3<F2>"}, " (two) x three four five" + rest, at(0, 0)},
		{"右辺の回数がつながる", normalKeys("<F2>", "3x"), at(0, 0), []string{"2<F2>"}, "five" + rest, at(0, 0)},
		{"右辺の <Esc> が回数を捨てる", normalKeys("<F2>", "<Esc>x"), at(0, 0), []string{"3<F2>"}, "ne (two) x three four five" + rest, at(0, 0)},
		{"初めの 0 と、回数の中の 0", normalKeys("0", "x"), at(0, 8), []string{"030x"}, "one (two" + rest, at(0, 7)},
		{"10", normalKeys("0", "$"), at(0, 0), []string{"10x"}, "x three four five" + rest, at(0, 0)},
		{"1 と 0", normalKeys("1", "x", "0", "$"), at(0, 0), []string{"10x"}, "ne (two) x three four fiv" + rest, at(0, 24)},
		{"0 で始まる長い割り当て", normalKeys("0x", "$"), at(0, 0), []string{"10x"}, "x three four five" + rest, at(0, 0)},
		{"数字の列の割り当て", normalKeys("10", "$"), at(0, 0), []string{"210lx"}, "one (two) x three four five\nsix seve\neight\nnine\nten", at(1, 7)},
		{"レジスターの後の回数", normalKeys("3", "x"), at(0, 0), []string{`"a3dd`}, "six seven\neight\nnine\nten", at(0, 0)},
		{"レジスターと回数の後", normalKeys("d", "x"), at(0, 0), []string{`"a3dd`}, "(two) x three four five" + rest, at(0, 0)},
		{"回数とレジスターの後の 0", normalKeys("0", "x"), at(0, 8), []string{`3"a0`}, "one (two three four five" + rest, at(0, 8)},
		{"オペレーターの後の回数", normalKeys("0", "x", "l", "$"), at(0, 8), []string{"d10l"}, "one (twofour five" + rest, at(0, 8)},
		{"オペレーターへの展開", normalKeys("d", `"_d`), at(0, 0), []string{"3dd"}, "nine\nten", at(0, 0)},
		{"回数の後に外れた割り当て", normalKeys("dx", "x", "w", "$"), at(0, 0), []string{"3dw"}, ") x three four five" + rest, at(0, 0)},
		{"回数の後の時間切れ", normalKeys("gx", "x", "g", "l"), at(0, 0), []string{"3g", keyTimeoutStep, "x"}, "one(two) x three four five" + rest, at(0, 3)},
		{"ビジュアルモード", visual("w", "l"), at(0, 0), []string{"v3wd"}, "(two) x three four five" + rest, at(0, 0)},
		{"ビジュアルモードの 0", visual("0", "l"), at(0, 0), []string{"v10ld"}, " three four five" + rest, at(0, 0)},
		{"範囲になる回数", normalKeys("<F2>", ":s/^/A/<CR>"), at(0, 0), []string{"3<F2>"}, "Aone (two) x three four five\nAsix seven\nAeight\nnine\nten", at(2, 0)},
		{"マクロとドットリピート", normalKeys("<F2>", "x"), at(0, 0), []string{"qa2<F2>q", "@a", "."}, "wo) x three four five" + rest, at(0, 0)},
	})
}

// 同梱の設定の例の "<F2>": ":rename " を回数の後に打つと、Vim と同じく、範囲の付いたコマンドラインで止まる。
// 続けて打った名前は、本文でなくコマンドラインに入る（#634）。
//
// req: FR-41
func TestKeymapCommandLineAfterCount(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": remapText + "\n"})
	h := start(t, Config{WorkDir: dir, Keymap: normalKeys("<F2>", ":rename "), KeyTimeout: time.Hour}, "a.txt")
	h.typeSteps("3<F2>foo")
	h.e.do(func() {
		if st := h.cur().state; st.Mode() != command.ModeCommandLine || st.CommandLine() != ".,.+2rename foo" {
			t.Errorf("3<F2>foo の後: モード %v、コマンドライン %q", st.Mode(), st.CommandLine())
		}
	})
	if got := h.text(); got != remapText {
		t.Errorf("本文 = %q", got)
	}
}

// 割り当ての途中まで一致して外れたキーの列を記録したマクロとドットリピートは、打ったときと同じ操作を繰り返す。
//
// req: FR-41
func TestKeymapMidCommandRepeat(t *testing.T) {
	const rest = "\nsix seven\neight\nnine\nten"
	dx := normalKeys("dx", "x", "w", "$")
	runRemapCases(t, []remapCase{
		{"マクロ", dx, buffer.Position{}, []string{"qadwq", "@a"}, "two) x three four five" + rest, buffer.Position{}},
		{"3 個の割り当てと頭の重なる i のマクロ", normalKeys("iab", "x"), buffer.Position{}, []string{"qaix<Esc>q", "@a"}, "xxone (two) x three four five" + rest, buffer.Position{}},
		{"ドットリピート", dx, buffer.Position{}, []string{"dw", "."}, "two) x three four five" + rest, buffer.Position{}},
	})
}

// 割り当ての途中まで一致して外れたキーが外部のコマンドを始めたら、残りのキーはコマンドが終わった後に、その時点のモードの割り当てで展開する。
// 残りのキーが別の割り当ての途中なら、続くキーを待ち、時間切れで確定させる。
//
// req: FR-41, FR-81
func TestKeymapMidCommandShell(t *testing.T) {
	maps := map[string]map[string]string{"commandLine": {"<CR>x": "<Esc>"}, "normal": {"j": "dd", "Q": "gg", "Qx": "x"}}
	for _, tt := range []struct {
		keys string
		more []string
		want string
	}{
		{":r !echo new<CR>j", nil, "one\ntwo\nthree"},
		{":r !echo new<CR>Q", []string{"x"}, "one\new\ntwo\nthree"},
		{":r !echo new<CR>Q", []string{keyTimeoutStep, "x"}, "ne\nnew\ntwo\nthree"},
	} {
		dir := writeFiles(t, map[string]string{"a.txt": "one\ntwo\nthree\n"})
		h := start(t, Config{WorkDir: dir, Keymap: maps, KeyTimeout: time.Hour}, "a.txt")
		h.keys(tt.keys)
		h.waitShell()
		h.typeSteps(tt.more...)
		if got := h.text(); got != tt.want {
			t.Errorf("%q、%q の後の本文 = %q, want %q", tt.keys, tt.more, got, tt.want)
		}
	}
}

// 割り当ての途中のキーを溜めている間の貼り付けは、溜めたキーをすべて確定させてから入れる。
// 先頭のキーを確定させた残り（jj の 2 個目の j）が別の割り当ての途中でも、貼り付けの前に確定させる。
//
// req: FR-41
func TestKeymapMidCommandPaste(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "one\ntwo\nthree\n"})
	h := start(t, Config{WorkDir: dir, Keymap: normalKeys("jjx", "x", "jx", "x"), KeyTimeout: time.Hour}, "a.txt")
	h.typeSteps("jj")
	h.term.in <- TermEvent{Paste: "Z"}
	h.sent++
	h.settle()
	if got, want := h.text(), "one\ntwo\nZthree"; got != want {
		t.Errorf("jj と貼り付けの後の本文 = %q, want %q", got, want)
	}
}
