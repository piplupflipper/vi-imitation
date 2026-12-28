package editor

import (
	"slices"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/config"
	"github.com/piplupflipper/vi-imitation/internal/input"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// keyListConfig は、本体、拡張機能、設定（キーの列、操作の ID、Ex コマンド、上書き）のキーがそろう設定である。
func keyListConfig(t *testing.T) Config {
	specs := fakeSpecs(t)
	c := &specs[0].Manifest.Contributes
	c.Operators = append(c.Operators, ext.Contribution{ID: "fake.wrap", Keys: "gz", Description: "包む"})
	return Config{
		WorkDir:       writeFiles(t, map[string]string{"a.txt": "one\ntwo\nthree\n"}),
		Extensions:    specs,
		Keymap:        map[string]map[string]string{"normal": {"Q": "dd", "s": "cl", "gz": "yy"}, "insert": {"jk": "<Esc>"}, "commandLine": {"<C-a>": "<Home>"}},
		KeymapActions: map[string]map[string]string{"normal": {"Y": "yank-line"}, "insert": {"<C-a>": "insert.line-start"}},
		KeymapCommands: map[string]map[string]config.KeymapCommand{
			"normal": {"<C-l>": {Name: "search.clearHighlight"}},
		},
	}
}

// 接頭辞で絞らないキーの一覧は、用途ごとの見出しで分かれ、どのキーもちょうど 1 回出る。
// 同じ操作のキーは 1 行にまとめ、オペレーターと、それを重ねて行を対象にするキーはまとめない。
//
// req: FR-463
func TestKeyListGroups(t *testing.T) {
	h := start(t, keyListConfig(t), "a.txt")
	var all []keyRow
	var groups []keyGroup
	h.e.do(func() {
		all = h.e.keyRows("", nil)
		groups = groupKeyRows(append(h.e.collectKeyRows("", nil), h.e.parserKeyRows()...))
	})
	type id struct {
		label, desc string
		mode        input.MapMode
		cmdline     bool
		source      keySource
	}
	idOf := func(r keyRow) id { return id{r.Label, r.Description, r.Modes, r.CommandLine, r.Source} }
	count := map[id]int{}
	for _, r := range all {
		count[idOf(r)]++
	}
	for _, g := range groups {
		for _, rs := range g.entries {
			for _, r := range rs {
				count[idOf(r)]--
			}
		}
	}
	for k, n := range count {
		if n != 0 {
			t.Errorf("%+v が、見出しに分けた一覧で %d 件足りない", k, n)
		}
	}

	const width = 76
	lines, at, headings := groupedKeyLines(groups, width, 8)
	shown := map[id]bool{}
	for i, r := range at {
		if (r == nil) != (lines[i] == "" || slices.Contains(headings, i)) {
			t.Errorf("行 %d %q の実行するキー = %v", i, lines[i], r)
		}
		if w := ui.StringWidth(lines[i], 8); w > width {
			t.Errorf("行 %d %q の幅が %d 列", i, lines[i], w)
		}
	}
	for _, g := range groups {
		for _, rs := range g.entries {
			for _, r := range rs {
				// 組のキーは、最初のキーを実行する行に、空白で区切って並ぶ。
				for i, a := range at {
					if a == &rs[0] && slices.Contains(strings.Fields(lines[i]), r.Label) {
						shown[idOf(r)] = true
					}
				}
			}
		}
	}
	for k := range count {
		if !shown[k] {
			t.Errorf("%+v が、表示の行に無い", k)
		}
	}

	var titles []string
	for _, i := range headings {
		titles = append(titles, lines[i])
	}
	want := append(input.PurposeNames(), "設定の keymap", "拡張機能 fake", "キーの一覧を出すキー", "設定の keymap が優先するキー")
	if !slices.Equal(titles, want) {
		t.Errorf("見出し = %q, want %q", titles, want)
	}
	text := "\n" + strings.Join(lines, "\n") + "\n"
	for _, want := range []string{
		"\n移動\n  h <Left>   nvo  左へ\n",
		"  w          nvo  次の単語の先頭へ\n  b          nvo  前の単語の先頭へ\n",
		"  d                nv  消す\n  dd               n   行を消す\n",
		"  guu gugu         n   行を小文字にする\n",
		"  yy             n   行をヤンクする\n",
		"  Y              n   行をヤンクする（yy）（設定）\n",
		"  jk     i  → <Esc>\n",
		"  <C-a>  c  → <Home>\n",
		"  <C-l>  n  :search.clearHighlight\n",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("一覧に %q が無い:\n%s", want, text)
		}
	}
	// 設定がどのモードでも優先するキーは最後の見出しにまとめ、拡張機能のキーなら ID を添える。一部のモードだけで優先するキーは元の見出しに残す。
	_, last, _ := strings.Cut(text, "\n設定の keymap が優先するキー\n")
	for _, want := range []string{"  Y ", "行の末尾までヤンクする（y$）\n", "  sasa ", "  sdb ", "  gzz ", "  gzgz ", "包む（行が対象）（拡張機能 fake）\n"} {
		if !strings.Contains(last, want) {
			t.Errorf("設定が優先するキーに %q が無い:\n%s", want, last)
		}
	}
	if !strings.Contains(text, "包む（n では設定の keymap が優先）") || strings.Contains(last, "包む（n では") {
		t.Errorf("ビジュアルモードで効く gz が、拡張機能の見出しに無い:\n%s", text)
	}
}

// 分けた一覧の <CR> は、選んだ行のキー（まとめた行では最初のキー、折り返した説明の続きの行ではその説明のキー）を、打ったのと同じく実行する。
// 見出しと空の行では何もせず、一覧を開いたままにする。
//
// req: FR-463
func TestKeyListGroupSelect(t *testing.T) {
	h := start(t, keyListConfig(t), "a.txt")
	open := func() (open bool) {
		h.settle()
		h.e.do(func() { open = h.floatInLoop() != nil })
		return open
	}
	h.keys(":keys<CR>")
	if !open() || h.cursorLine() != "  h <Left>   nvo  左へ" {
		t.Fatalf(":keys: カーソルの行 = %q（メッセージ %q）", h.cursorLine(), h.message())
	}
	for _, tt := range []struct{ keys, line string }{{"{", "移動"}, {"}", ""}, {"j", "検索"}} {
		h.keys(tt.keys + "<CR>")
		if !open() || h.cursorLine() != tt.line {
			t.Fatalf("%s<CR>: 開いている = %v、カーソルの行 = %q, want %q", tt.keys, open(), h.cursorLine(), tt.line)
		}
	}
	h.keys("/ dd <CR><CR>")
	if open() || h.text() != "two\nthree" {
		t.Errorf("dd の行の <CR>: 本文 %q、メッセージ %q", h.text(), h.message())
	}
	h.keys(":keys<CR>/ <lt>End><CR><CR>x")
	if open() || h.text() != "tw\nthree" {
		t.Errorf("$ <End> の行の <CR> の後の x: 本文 %q、メッセージ %q", h.text(), h.message())
	}
	// U <C-r> と u の行。
	h.keys(":keys<CR>/ アンドゥ$<CR><CR>")
	if open() || h.text() != "two\nthree" {
		t.Errorf("u の行の <CR>: 本文 %q、メッセージ %q", h.text(), h.message())
	}
	// gv の説明は 2 行に折り返す。続きの行でも gv を実行する。
	h.keys("0vl<Esc>:keys<CR>/ gv <CR>j")
	h.settle()
	if got := h.cursorLine(); strings.Contains(got, "gv") || !strings.HasPrefix(got, "       ") {
		t.Fatalf("gv の次の行 %q が、説明の続きでない", got)
	}
	h.keys("<CR>d")
	if open() || h.text() != "o\nthree" {
		t.Errorf("gv の続きの行の <CR> の後の d: 本文 %q、メッセージ %q", h.text(), h.message())
	}
}

// } で見出しの前の空の行へ移ると、scroll.margin が 0 でも、移った先の見出しが画面に見える。
//
// req: FR-463
func TestKeyListHeadingVisible(t *testing.T) {
	h := start(t, Config{})
	h.keys(":keys<CR>")
	h.settle()
	var lines []string
	h.e.do(func() { lines = strings.Split(h.cur().buf.Text(), "\n") })
	n := 0
	for i, l := range lines {
		if l != "" {
			continue
		}
		n++
		h.keys("}")
		h.settle()
		var line int
		h.e.do(func() { line = h.cur().state.Cursor().Line })
		if line != i {
			t.Fatalf("%d 回目の } で %d 行目へ移った, want %d", n, line, i)
		}
		if s := h.term.screen(); !strings.Contains(s, " "+lines[i+1]+" ") {
			t.Errorf("%d 回目の } の後、見出し %q が画面に無い:\n%s", n, lines[i+1], s)
		}
	}
	if want := len(input.PurposeNames()); n < want-1 {
		t.Errorf("見出しの前の空の行が %d 行しか無い, want %d 以上", n, want-1)
	}
}

// 設定の keymap が上書きしたキーは、ほかのキーと 1 行にまとめず、<CR> はそのキーの上書きした先を実行する（PR #773 のレビューの必須 1）。
//
// req: FR-463
func TestKeyListGroupOverridden(t *testing.T) {
	// groups は、設定 normal の一覧の、見出しごとの行（キーの表記を空白でつないだもの）を返す。
	groups := func(h *harness) map[string][]string {
		out := map[string][]string{}
		h.e.do(func() {
			for _, g := range groupKeyRows(h.e.collectKeyRows("", nil)) {
				for _, rs := range g.entries {
					var ls []string
					for _, r := range rs {
						ls = append(ls, r.Label)
					}
					out[g.title] = append(out[g.title], strings.Join(ls, " "))
				}
			}
		})
		return out
	}
	const motion, undo, dead = "移動", "アンドゥ、繰り返し、マクロ", "設定の keymap が優先するキー"
	for _, tt := range []struct {
		name    string
		normal  map[string]string
		actions map[string]string
		want    map[string][]string // 見出しに、1 行で出るキー
		not     map[string][]string // 見出しに無い行
	}{
		{name: "上書きなし", want: map[string][]string{motion: {"h <Left>"}, undo: {"U <C-r>"}}},
		// h はオペレーターの後（dh）では効くので、キーの列で上書きしても元の見出しに残る。
		{
			name: "h だけ", normal: map[string]string{"h": "3l"},
			want: map[string][]string{motion: {"h", "<Left>"}}, not: map[string][]string{motion: {"h <Left>"}},
		},
		// 操作の ID での上書きは、上書きしたモード（n）と残りのモード（vo）の行に分かれ、n の行は効かない。
		{
			name: "h だけを操作の ID で", actions: map[string]string{"h": "right"},
			want: map[string][]string{motion: {"h", "<Left>"}, dead: {"h"}}, not: map[string][]string{motion: {"h <Left>"}},
		},
		{
			name: "U だけ", normal: map[string]string{"U": "gg"},
			want: map[string][]string{undo: {"<C-r>"}, dead: {"U"}}, not: map[string][]string{undo: {"U <C-r>", "U"}, dead: {"<C-r>"}},
		},
		{
			name: "両方", normal: map[string]string{"h": "3l", "<Left>": "2j", "U": "gg", "<C-r>": "G"},
			want: map[string][]string{motion: {"h", "<Left>"}, dead: {"U", "<C-r>"}},
			not:  map[string][]string{motion: {"h <Left>"}, dead: {"U <C-r>"}},
		},
	} {
		h := start(t, Config{Keymap: map[string]map[string]string{"normal": tt.normal}, KeymapActions: map[string]map[string]string{"normal": tt.actions}})
		got := groups(h)
		for title, ls := range tt.want {
			for _, l := range ls {
				if !slices.Contains(got[title], l) {
					t.Errorf("%s: 見出し %s に行 %q が無い: %q", tt.name, title, l, got[title])
				}
			}
		}
		for title, ls := range tt.not {
			for _, l := range ls {
				if slices.Contains(got[title], l) {
					t.Errorf("%s: 見出し %s に行 %q がある: %q", tt.name, title, l, got[title])
				}
			}
		}
	}

	h := start(t, Config{
		WorkDir: writeFiles(t, map[string]string{"a.txt": "abcdef\nb\nc\nd\ne\n"}),
		Keymap:  map[string]map[string]string{"normal": {"h": "3l", "<Left>": "2j", "U": "gg", "<C-r>": "G"}},
	}, "a.txt")
	for _, tt := range []struct {
		search     string
		line, byte int
	}{
		{"^  h  ", 0, 3}, {"^  <lt>Left>  .*nvo", 2, 0}, {"^  U  .*リドゥ", 0, 0}, {"^  <lt>C-r>  .*リドゥ", 4, 0},
	} {
		// U は gg なので、2 行目から始めて動きを見分ける。ほかは 1 行目から始める。
		h.keys(":1<CR>0")
		if strings.Contains(tt.search, "U") {
			h.keys("j")
		}
		h.keys(":keys<CR>/" + tt.search + "<CR><CR>")
		h.settle()
		var open bool
		var line, col int
		h.e.do(func() {
			c := h.cur().state.Cursor()
			open, line, col = h.floatInLoop() != nil, c.Line, c.Byte
		})
		if open || line != tt.line || col != tt.byte {
			t.Errorf("%q の行の <CR>: 開いている = %v、カーソル %d 行 %d バイト, want %d 行 %d バイト（メッセージ %q）", tt.search, open, line, col, tt.line, tt.byte, h.message())
		}
	}
}

// 設定なしの一覧に、最後の行が全角の 4 文字より短い折り返しは無い（「く」だけの行など。PR #773 のレビューの推奨 1）。
func TestKeyListNoShortLastLine(t *testing.T) {
	h := start(t, Config{})
	h.keys(":keys<CR>")
	h.settle()
	var groups []keyGroup
	h.e.do(func() { groups = groupKeyRows(append(h.e.collectKeyRows("", nil), h.e.parserKeyRows()...)) })
	lines, at, _ := groupedKeyLines(groups, 76, 8)
	for i := 1; i < len(lines); i++ {
		if at[i] == nil || at[i] != at[i-1] || (i+1 < len(at) && at[i+1] == at[i]) {
			continue // 続きの行のうち、最後の行だけを見る
		}
		if w := ui.StringWidth(strings.TrimSpace(lines[i]), 8); w < minLastLine {
			t.Errorf("%q の続きの行 %q が %d 列しか無い", lines[i-1], lines[i], w)
		}
	}
}

// wrapPhrases は、欧文の単語の途中で切らず、句読点を行の頭に置かずに、幅に収まる行に分ける。文字は落とさない。
// 最後の行が短ければ、行の数を増やさずに前の行の文字を送る。
func TestWrapPhrases(t *testing.T) {
	for _, tt := range []struct {
		s     string
		width int
		want  []string
	}{
		{"", 10, []string{""}},
		{"左へ", 10, []string{"左へ"}},
		{"HEAD との差分を見る", 10, []string{"HEAD との", "差分を見る"}},
		{"いろはに、ほへと", 8, []string{"いろは", "に、ほ", "へと"}},
		{"画面の中ほどに置く", 16, []string{"画面の中ほ", "どに置く"}},
		{"表示を mouse.lines だけ", 14, []string{"表示を mouse.", "lines だけ"}},
	} {
		if got := wrapPhrases(tt.s, tt.width, 8); !slices.Equal(got, tt.want) {
			t.Errorf("wrapPhrases(%q, %d) = %q, want %q", tt.s, tt.width, got, tt.want)
		}
	}
}
