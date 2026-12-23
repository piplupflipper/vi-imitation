package editor

import (
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/docs"
	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/input"
)

// cursorLine は、カーソルのあるバッファのカーソルの行を返す。
func (h *harness) cursorLine() string {
	var s string
	h.e.do(func() { s = h.e.cur.buf.Line(h.e.cur.state.Cursor().Line) })
	return s
}

// wrappedLine は、カーソルの行から、窓の幅で折り返した続きの行をつないだ元の行を返す（ヘルプのポップアップは長い行を折り返す）。
// 折り返しは空白を行末に残すので、続きの行を区切りなしでつなぐと元の行に戻る。最大で n 行をつなぐ。
func (h *harness) wrappedLine(n int) string {
	var s string
	h.e.do(func() {
		b, l := h.e.cur.buf, h.e.cur.state.Cursor().Line
		for i := l; i < min(l+n, b.LineCount()); i++ {
			s += b.Line(i)
		}
	})
	return s
}

// :help は docs/usage.md を、編集を禁止したファイルでないバッファの部品で、画面の中央のポップアップにフォーカスを入れて出し、
// 語の説明の行へカーソルを置く。タブは増やさない。見つからない語は E149 にする。
//
// req: FR-88, FR-89
func TestHelp(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "abc\n"})
	h := start(t, Config{WorkDir: dir}, "a.txt")
	h.keys(":help<CR>")
	h.settle()
	var title string
	var readOnly, focused, center bool
	var tabs int
	h.e.do(func() {
		title, readOnly, tabs = h.e.cur.title, h.e.cur.buf.ReadOnly(), len(h.e.view.tabs)
		if f := h.e.float; f != nil {
			focused, center = f.focused && f.bs == h.e.cur, f.center
		}
	})
	if title != helpTitle || !readOnly || tabs != 1 || !focused || !center {
		t.Fatalf(":help: title %q, read-only %v, tabs %d, focused %v, center %v, message %q", title, readOnly, tabs, focused, center, h.message())
	}
	first, _, _ := strings.Cut(docs.Usage, "\n")
	if got := h.text(); !strings.HasPrefix(got, first+"\n") {
		t.Errorf(":help text does not start with docs/usage.md: %.80q", got)
	}
	if got := h.cursorLine(); got != "# 設定と標準の拡張機能の使い方" {
		t.Errorf(":help cursor line = %q", got)
	}
	if !strings.Contains(h.term.screen(), "# 設定と標準の拡張機能の使い方") {
		t.Errorf("screen does not show the help:\n%s", h.term.screen())
	}

	// ファイルでないバッファは編集の禁止の状態で始まる（FR-88）。
	h.keys("x")
	h.settle()
	if msg := h.message(); msg != "E21: 編集を禁止したバッファは変更できません" {
		t.Errorf("x in the help: message %q", msg)
	}

	// PR #230 のレビューの入力（w、e、d、x、:e、s）は、語を含む別の単語の見出しへ飛ばず、そのキーかコマンドの行へ移る。
	for _, tt := range []struct{ word, want string }{
		{"w", "- `w`: 次の単語の先頭へ"},
		{"e", "- `e`: 単語の末尾へ"},
		{"d", "- `d`: 消す"},
		{"x", "- `x`: "},
		{"s", "`sa`、`sd`、`sr`"},
		{":e", "| `:e`、`:edit`"},
		{":w", "| `:w`、`:write`"},
		{":s", "| `:s`、`:substitute`"},
		{"readonly", "| `readonly` |"},
		{":readonly", "`:readonly`"},
		{":tabmove", "`:tabmove"},
		{"reg", "`:registers`"},
		{"registers.historySize", "historySize"},
		{"leader", "`leader`"},
		{"<lt>C-o>", "`<C-o>`"},
		{"K", "`K`"},
		// Parser が先に読むキーと、注記の箇条書きに当たっていた語（#233）。
		{"q", "- `q`: マクロの記録を始める"},
		{".", "- `.`: 直前の変更を繰り返す"},
		{"@", "- `@`: マクロを再生する"},
		{"sa", "- `sa`: "},
		{":!", "`:!`"},
		{":wqall", "`:wqall`"},
		// 操作の ID と同じ語は、説明の節があればそこに当たり、操作の ID の一覧の行には他に当たる所が無いときだけ当たる（#257 のレビューの推奨 2）。
		{"rename", "| `:rename 新しい名前` |"},
		{"references", "| `<leader>lr` | `references` |"},
		{"definition", "| `definition` |"},
		{"hover", "`hover` を打って"},
		{"undo", "| `undo` | 操作 |"},
		// 操作の ID で始まる設定の名前は、設定の名前の一覧の行に当たる（操作の ID の undo は、前方一致でこの行に当たらない。#319）。
		{"undo.persist", "| `undo.persist` | 真偽 |"},
		// 点で区切った ID は、最後の部分の JSON のキー（statusline の "right"）より一覧の行を先に当てる。
		{"insert.right", "| `insert.right` | 操作 |"},
		// ID の語は、操作の ID の節の本文（tmux の prefix の注記、書き方の規則）と、"action": "語" の行より一覧の行を先に当てる
		// （PR #258 の再レビューの推奨 2）。
		{"insert.left", "| `insert.left` | 操作 |"},
		{"toggle-case", "| `toggle-case` | オペレーター |"},
		{"toggle-case-char", "| `toggle-case-char` | 操作 |"},
		{"line-start", "| `line-start` | モーション |"},
		// page-down は、#337 でスクロールの節（docs/usage.md の「スクロール」）に説明の表ができたので、その行に当たる。
		{"page-down", "| `<C-f>` か `<PageDown>` / `<C-b>` か `<PageUp>` | `page-down` / `page-up`"},
		{"line-end", "| `line-end` | モーション |"},
		// main と同じ行に当たる語（再レビューで main と比べた 11 語。rename、references、definition、hover は上にある）。
		{"delete", "| `:d`、`:delete`（`:d`） |"},
		{"insert", "モードの名前は `normal`、`visual`、`insert`"},
		{"visual", "| `visual` | ビジュアルモードの選択の範囲 |"},
		{"format", "| `gq{モーション}` | `format` |"},
		{"debug.continue", "| `<leader>dc` | `debug.continue` |"},
		{"codeAction", "| `<leader>la` | `codeAction` |"},
		{"left", "`statusline` は、`left` と `right`"},
	} {
		h.keys(":h " + tt.word + "<CR>")
		h.settle()
		if got := h.cursorLine(); !strings.Contains(got, tt.want) {
			t.Errorf(":h %s: cursor line %q does not contain %q (message %q)", tt.word, got, tt.want, h.message())
		}
	}
	h.e.do(func() { tabs = len(h.e.view.tabs) })
	if tabs != 1 {
		t.Errorf("repeated :help made %d tabs", tabs)
	}

	h.keys(":help no-such-word-227<CR>")
	h.settle()
	if msg := h.message(); msg != "E149: no-such-word-227 のヘルプがありません" {
		t.Errorf(":help unknown: message %q", msg)
	}

	h.keys(":he<CR>")
	h.settle()
	if msg := h.message(); !strings.HasPrefix(msg, "E492") {
		t.Errorf(":he: message %q", msg)
	}

	// <Esc> で閉じてファイルのタブへ戻り、ファイルのタブから :help で、またポップアップに出す。
	h.keys("<Esc>")
	h.settle()
	var closed bool
	h.e.do(func() { closed = h.e.float == nil && h.e.cur.path != "" })
	if !closed {
		t.Errorf("<Esc> did not close the help popup")
	}
	h.keys(":help :readonly<CR>")
	h.settle()
	h.e.do(func() { title = h.e.cur.title })
	if title != helpTitle || !strings.Contains(h.cursorLine(), "`:readonly`") {
		t.Errorf(":help from a file tab: title %q, line %q", title, h.cursorLine())
	}
	// :tabopen でタブへ広げる（FR-70）。
	h.keys(":tabopen<CR>")
	h.settle()
	h.e.do(func() { title, tabs, closed = h.e.cur.title, len(h.e.view.tabs), h.e.float == nil })
	if title != helpTitle || tabs != 2 || !closed {
		t.Errorf(":tabopen: title %q, tabs %d, popup closed %v, message %q", title, tabs, closed, h.message())
	}
}

// :help の文書の後には、読み込んだ拡張機能の操作の説明文（宣言ファイルの description）の節が付く。
//
// req: FR-89
func TestHelpExtensions(t *testing.T) {
	specs := fakeSpecs(t)
	specs[0].Manifest.Contributes.TextObjects[0].Description = "行のテスト用の説明"
	c := &specs[0].Manifest.Contributes
	c.Commands = append(c.Commands, ext.Contribution{ID: "fake.leader", Keys: "<Leader>z"})
	h := start(t, Config{Extensions: specs, Leader: ","})
	h.keys(":help fake.line<CR>")
	h.settle()
	if got, want := h.wrappedLine(2), "- `fake.line`（拡張機能 fake のテキストオブジェクト。キーは `il`）: 行のテスト用の説明"; !strings.HasPrefix(got, want) {
		t.Errorf(":help fake.line: cursor line %q (message %q)", got, h.message())
	}
	// 宣言の <Leader> は、キーの一覧と同じく設定の leader に置き換えて出す。
	h.keys(":help fake.leader<CR>")
	h.settle()
	if got, want := h.wrappedLine(2), "- `:fake.leader`（拡張機能 fake のコマンド。キーは `,z`）"; !strings.HasPrefix(got, want) {
		t.Errorf(":help fake.leader: cursor line %q (message %q)", got, h.message())
	}
	// コマンドは :ID の形で書くので、本体の Ex コマンドと同じく :help :ID でも引ける（PR #309 のレビューの必須 1）。
	h.keys("<Esc>:help :fake.leader<CR>")
	h.settle()
	if got, want := h.wrappedLine(2), "- `:fake.leader`（拡張機能 fake のコマンド。キーは `,z`）"; !strings.HasPrefix(got, want) {
		t.Errorf(":help :fake.leader: cursor line %q (message %q)", got, h.message())
	}
}

// listText は、フォーカスのあるポップアップの見出しと、バッファの中身の前に改行を足したものを返す。
func (h *harness) listText() (head, text string) {
	h.e.do(func() {
		if f := h.e.float; f != nil {
			head = f.title
		}
		text = "\n" + h.e.cur.buf.Text()
	})
	return head, text
}

// 接頭辞の後の ? で、その接頭辞で始まるキーの一覧を、一覧の部品（編集を禁止したファイルでないバッファ）で画面の中央のポップアップに出す。
// 一覧は、本体の既定のキー、LSP と DAP の既定のキー、利用者のキーマップ、拡張機能の contributes から作る。
// :keys は、引数の接頭辞（無ければすべて）で絞った一覧を出す。
//
// req: FR-88, FR-90
func TestKeyList(t *testing.T) {
	specs := fakeSpecs(t)
	specs[0].Manifest.Contributes.TextObjects[0].Description = "行のテスト用の説明"
	cfg := Config{
		Extensions: specs,
		Keymap:     map[string]map[string]string{"normal": {"<Leader>lx": ":w<CR>", ",gs": ":w<CR>", "<Leader>la": "dd", "s": "cl"}},
	}
	h := start(t, cfg)

	h.keys("<Space>l?")
	h.settle()
	var title string
	var readOnly, list bool
	h.e.do(func() {
		title, readOnly = h.e.cur.title, h.e.cur.buf.ReadOnly()
		list = h.e.float != nil && h.e.float.kind == floatList && h.e.float.focused && h.e.float.center
	})
	if title != keyListTitle || !readOnly || !list {
		t.Fatalf("<Space>l?: title %q, read-only %v, list popup %v, message %q", title, readOnly, list, h.message())
	}
	head, text := h.listText()
	if !strings.HasPrefix(head, "LSP のキーの一覧（<Space>l で始まるものと LSP の操作。") {
		t.Errorf("<Space>l? head = %q", head)
	}
	for _, want := range []string{
		"コードアクション（LSP）（設定の keymap が優先）", "→ dd",
		"<Space>lx", "設定", "→ :w<CR>",
		"<Space>l?", "LSP のキーの一覧",
		"\n<C-]> ",
		// <leader>l で始まらない LSP の操作のキー（#227 のオーケストレータの決定）。
		"\nK ", "\ngq ", "\n<C-]> ", "整形する（LSP）",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("<Space>l? list lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "<Space>dc") {
		t.Errorf("<Space>l? list has <Space>dc:\n%s", text)
	}
	// 大文字と小文字を区別しない順（同じなら小文字が先）で、? の行は末尾に置く。
	order := []string{"\n<Space>ld ", "\n<Space>lD ", "\n<Space>le ", "\n<Space>lE ", "\n<Space>lx ", "\n<Space>l? "}
	for i := 1; i < len(order); i++ {
		if a, b := strings.Index(text, order[i-1]), strings.Index(text, order[i]); a < 0 || b < 0 || a > b {
			t.Errorf("%q (%d) should come before %q (%d):\n%s", order[i-1], a, order[i], b, text)
		}
	}
	// 一覧の行は、表示の文字列のほかに、キーの列と操作を持つ。
	var rows []keyRow
	h.e.do(func() { rows = h.e.keyRows(input.KeyGroupLSP, editcmd.MustParseKeys("<Space>l")) })
	var builtin, user *keyRow
	for i := range rows {
		if rows[i].Label == "<Space>la" && rows[i].Source == sourceBuiltin {
			builtin = &rows[i]
		}
		if rows[i].Label == "<Space>la" && rows[i].Source == sourceUser {
			user = &rows[i]
		}
	}
	if builtin == nil || builtin.Ref.ID != "codeAction" || !builtin.Ref.Provider() || builtin.Kind != input.BindAction || builtin.Overridden != input.MapNormal {
		t.Errorf("builtin <Space>la row = %+v", builtin)
	}
	if user == nil || editcmd.KeysString(user.RHS) != "dd" || user.Modes != input.MapNormal || user.Overridden != 0 {
		t.Errorf("user <Space>la row = %+v", user)
	}

	// 一覧の中で打った ? も、前の一覧を閉じて新しい一覧に替える。タブは増やさない。
	h.keys("<Space>d?")
	h.settle()
	var tabs int
	h.e.do(func() { tabs = len(h.e.view.tabs) })
	if _, text = h.listText(); !strings.Contains(text, "<Space>dc") || strings.Contains(text, "<Space>la") || tabs != 1 {
		t.Errorf("<Space>d?: tabs %d, text:\n%s", tabs, text)
	}

	// 既定のキーに無い接頭辞の ? も、登録の接頭辞から作る（g?、利用者のキーマップの ,g?）。
	h.keys("g?")
	h.settle()
	if _, text = h.listText(); !strings.Contains(text, "gg") || !strings.Contains(text, "gq") || strings.Contains(text, "<Space>") {
		t.Errorf("g?: text:\n%s", text)
	}
	h.keys(",g?")
	h.settle()
	if _, text = h.listText(); !strings.Contains(text, ",gs") {
		t.Errorf(",g?: text %q, message %q", text, h.message())
	}

	h.keys(":keys<CR>")
	h.settle()
	head, text = h.listText()
	for _, want := range []string{"q{レジスター}", "il", "拡張機能 fake", "行のテスト用の説明", "fake.slow", "sr", "囲みを替える"} {
		if !strings.Contains(text, want) {
			t.Errorf(":keys lacks %q:\n%s", want, text)
		}
	}
	if !strings.HasPrefix(head, "キーの一覧（すべて。") {
		t.Errorf(":keys head = %q", head)
	}
	// 利用者のキーマップの s は、sa、sd、sr の手前の部分なので、それらの行も効かないキーの見出しにまとめる（#233、FR-463）。
	if _, dead, _ := strings.Cut(text, "\n設定の keymap が優先で、効かないキー\n"); !strings.Contains(dead, "囲みを替える（sr{前の文字}{後の文字}）") {
		t.Errorf(":keys: sr is not marked as overridden by s:\n%s", text)
	}
	h.keys(":keys <lt>Leader>d<CR>")
	h.settle()
	if head, _ = h.listText(); !strings.HasPrefix(head, "キーの一覧（<Space>d で始まるもの。") {
		t.Errorf(":keys <Leader>d: %q", head)
	}
	// zz は #337 で既定のキー（scroll-cursor-center）になったので、割り当ての無い zx で確かめる。
	h.keys(":keys zx<CR>")
	h.settle()
	if msg := h.message(); msg != "zx で始まるキーはありません" {
		t.Errorf(":keys zx: message %q", msg)
	}

	h.keys("x")
	h.settle()
	if msg := h.message(); msg != "E21: 編集を禁止したバッファは変更できません" {
		t.Errorf("x in the key list: message %q", msg)
	}
}

// それ自体が操作のキー（d）の後の ? は、キーの一覧ではなく ? の検索のまま動く。
func TestKeyListKeepsSearch(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "abc\nxfoo\nbar\n"})
	h := start(t, Config{WorkDir: dir}, "a.txt")
	h.keys("Gd?foo<CR>")
	h.settle()
	// 終わりが行頭の exclusive な範囲なので、前の行の末尾までを消す（Vim の :help o_v の規則）。
	if got := h.text(); got != "abc\nx\nbar" {
		t.Errorf("d?foo: text %q, message %q", got, h.message())
	}
}

// キーの一覧の <CR> は、ポップアップを閉じてから、カーソルの行のキーを打ったのと同じく実行する（#236）。
// 回数のように引数を続けるキーと、ノーマルモードでないキーは実行せずに知らせる。
//
// req: FR-90
func TestKeyListSelect(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "one\ntwo\nthree\n"})
	cfg := Config{WorkDir: dir, Keymap: map[string]map[string]string{"normal": {"<Leader>zz": "dd"}}}
	h := start(t, cfg, "a.txt")
	h.keys("<Space>z?")
	h.settle()
	if _, text := h.listText(); !strings.HasPrefix(text, "\n<Space>zz  n  設定  → dd\n") {
		t.Fatalf("<Space>z?: %q (message %q)", text, h.message())
	}
	h.keys("<CR>")
	h.settle()
	var closed bool
	h.e.do(func() { closed = h.e.float == nil })
	if got := h.text(); got != "two\nthree" || !closed {
		t.Errorf("<CR> on <Space>zz: text %q, popup closed %v, message %q", got, closed, h.message())
	}

	h.keys(":keys<CR>/1〜9<CR><CR>")
	h.settle()
	if msg := h.message(); !strings.Contains(msg, "一覧からは実行できません") {
		t.Errorf("<CR> on {回数} (a parser key): message %q", msg)
	}
}

// マクロの再生の途中でキーの一覧のポップアップを出したら、再生の残りのキーはポップアップの中で動く（Vim のマクロのキーがカーソルのあるバッファへ入るのと同じ）。
//
// req: FR-90
func TestKeyListInMacro(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "abc\n"})
	h := start(t, Config{WorkDir: dir}, "a.txt")
	// b レジスターに <Space>d?jj を入れて再生する。
	h.e.do(func() { h.e.cur.state.Registers().Set('b', command.Register{Text: " d?jj"}) })
	h.keys("@b")
	h.settle()
	var title string
	var line int
	h.e.do(func() { title, line = h.e.cur.title, h.e.cur.state.Cursor().Line })
	if title != keyListTitle || line != 2 {
		t.Errorf("@b: title %q, cursor line %d, message %q", title, line, h.message())
	}
}

// よく使う語の :help は、その語の説明の行に着地する。登録のあるキーは、文書の無関係な表や文（git の変更一覧の A、C コンパイラの cc）でなく、
// 「本体のキー」か「読み込んだ拡張機能の操作」の節の行に当て、オペレーターと対象を組み合わせた列は、対象のキーの行に当てる（#755）。
//
// req: FR-456
func TestHelpWordLines(t *testing.T) {
	specs := fakeSpecs(t)
	c := &specs[0].Manifest.Contributes
	c.Operators = append(c.Operators, ext.Contribution{ID: "fake.wrap", Keys: "gz", Description: "包む"})
	h := start(t, Config{Extensions: specs})
	var lines []string
	h.e.do(func() { lines = strings.Split(h.e.helpText(), "\n") })
	const wrap = "- `fake.wrap`（拡張機能 fake のオペレーター。キーは `gz`、行を対象にするキーは `gzz`、`gzgz`）: 包む"
	for _, tt := range []struct{ word, want string }{
		{"dd", "- `dd`: 行を消す（n）"},
		{"yy", "- `yy`: 行をヤンクする（n）"},
		{"cc", "- `cc`: 行を消して入力する（n）"},
		{"guu", "- `guu`: 行を小文字にする（n）"},
		{"gcc", "- `gcc`: 行のコメントを切り替える"},
		{"p", "- `p`: カーソルの後に貼る（n）"},
		{"x", "- `x`: 選択を消す（v）。カーソルの文字を消す（n）"},
		{"A", "- `A`: 行の末尾から入力する"},
		{"D", "- `D`: "},
		{"h", "- `h`: 左へ"},
		{"ciw", "- `iw`: 単語（vo）"},
		{"d$", "- `$`: 行の末尾へ"},
		{"yiw", "- `iw`: 単語（vo）"},
		{"dfx", "- `f`: 行の中で右の {文字} へ"},
		// ノーマルモードの > は対象を待たない操作で、>> は 2 回ずれる。そのことを書いた行に当たる。
		{">>", "ノーマルモードの `>` と `<` は、次のキーを待たずに"},
		{"<<", "ノーマルモードの `>` と `<` は、次のキーを待たずに"},
		{"gz", wrap},
		{"gzz", wrap},
		{"gzgz", wrap},
		{"fake.wrap", wrap},
		{"gzil", "- `fake.line`（拡張機能 fake のテキストオブジェクト。キーは `il`）"},
		{":w", "| `:w`、`:write`（`:w`） |"},
		{":q", "| `:q`、`:quit`（`:q`） |"},
	} {
		i, ok := h.e.helpLine(lines, tt.word)
		if !ok || !strings.HasPrefix(lines[i], tt.want) {
			t.Errorf(":help %s = %q, %v, want %q", tt.word, lines[i], ok, tt.want)
		}
	}
	h.keys(":help ciw<CR>")
	h.settle()
	if got := h.cursorLine(); got != "- `iw`: 単語（vo）" {
		t.Errorf(":help ciw: cursor line %q (message %q)", got, h.message())
	}

	// ヘルプの語の一覧（:finder.help）にも、行を対象にするキーが目的の語の説明と一緒に出る。
	var words []ext.ListHelpWord
	h.e.do(func() { words = h.e.listHelpWords() })
	descs := map[string]string{}
	for _, w := range words {
		if w.Kind == ext.HelpKindKey {
			descs[w.Word] = w.Description
		}
	}
	for w, want := range map[string]string{"dd": "行を消す（n）", "gugu": "行を小文字にする（n）", "gzz": "包む（行が対象）"} {
		if descs[w] != want {
			t.Errorf("help word %q: description %q, want %q", w, descs[w], want)
		}
	}
}

// キーの一覧は、オペレーターを重ねて行を対象にするキーを、オペレーターと同じ出どころで出し、設定が上書きしたものには印を付ける。
// dd の行の <CR> は、dd を打ったのと同じく動く（#755）。
//
// req: FR-456
func TestKeyListLineKeys(t *testing.T) {
	specs := fakeSpecs(t)
	c := &specs[0].Manifest.Contributes
	c.Operators = append(c.Operators, ext.Contribution{ID: "fake.wrap", Keys: "gz", Description: "包む"})
	dir := writeFiles(t, map[string]string{"a.txt": "one\ntwo\nthree\n"})
	h := start(t, Config{
		WorkDir: dir, Extensions: specs,
		Keymap:        map[string]map[string]string{"normal": {"yy": "yw"}},
		KeymapActions: map[string]map[string]string{"normal": {"X": "delete", "c": "undo"}},
	}, "a.txt")
	var rows []keyRow
	h.e.do(func() { rows = h.e.keyRows("", nil) })
	got := map[string]keyRow{}
	for _, r := range rows {
		if r.RHS == nil {
			got[r.Label] = r
		}
	}
	for label, want := range map[string]keyRow{
		"dd":  {Source: sourceBuiltin, Description: "行を消す"},
		"yy":  {Source: sourceBuiltin, Description: "行をヤンクする", Overridden: input.MapNormal},
		"cc":  {Source: sourceBuiltin, Description: "行を消して入力する", Overridden: input.MapNormal},
		"XX":  {Source: sourceUser, Description: "行を消す"},
		"gzz": {Source: sourceExtension, Extension: "fake", Description: "包む（行が対象）"},
	} {
		r := got[label]
		if r.Source != want.Source || r.Extension != want.Extension || r.Description != want.Description || r.Overridden != want.Overridden || r.Modes != input.MapNormal || !r.Line {
			t.Errorf("row %s = %+v, want %+v", label, r, want)
		}
	}
	// 重ねていないオペレーターの行と、登録のある gcc の行には、行を対象にするキーの印を付けない。
	if got["d"].Line || got["gcc"].Line {
		t.Errorf("Line of d = %v, gcc = %v", got["d"].Line, got["gcc"].Line)
	}

	h.keys(":keys dd<CR>")
	h.settle()
	if _, text := h.listText(); text != "\ndd  n  本体  行を消す" {
		t.Fatalf(":keys dd: %q (message %q)", text, h.message())
	}
	h.keys("<CR>")
	h.settle()
	if got := h.text(); got != "two\nthree" {
		t.Errorf("<CR> on dd: text %q, message %q", got, h.message())
	}
	// ドットリピートの対象とレジスターも、dd を打ったときと同じになる。
	h.keys(".P")
	h.settle()
	if got := h.text(); got != "two\nthree" {
		t.Errorf(".P after dd: text %q, message %q", got, h.message())
	}
}

// 設定で d と gq に元と同じ操作を割り当て直すと、本体の dd、gqq、gqgq の行にも、d と gq の行と同じ上書きの印が付く。
// 別のキー（X）に delete を割り当てただけなら、本体の dd は効いたままなので付かない（PR #760 のレビューの推奨 1）。
//
// req: FR-456
func TestKeyListLineKeysSameAction(t *testing.T) {
	list := func(actions map[string]string, prefix string) string {
		h := start(t, Config{KeymapActions: map[string]map[string]string{"normal": actions}})
		h.keys(":keys " + prefix + "<CR>")
		h.settle()
		_, text := h.listText()
		return text
	}
	const mark = "（設定の keymap が優先）"
	text := list(map[string]string{"d": "delete", "gq": "format"}, "d")
	for _, want := range []string{"\ndd  n  本体  行を消す" + mark, "\ndd  n  設定  行を消す"} {
		if !strings.Contains(text+"\n", want+"\n") {
			t.Errorf("d = delete: list lacks %q:\n%s", want, text)
		}
	}
	text = list(map[string]string{"d": "delete", "gq": "format"}, "gq")
	for _, want := range []string{"\ngqq   n  本体  行を整形する（LSP）" + mark, "\ngqgq  n  本体  行を整形する（LSP）" + mark, "\ngqq   n  設定  行を整形する（LSP）"} {
		if !strings.Contains(text+"\n", want+"\n") {
			t.Errorf("gq = format: list lacks %q:\n%s", want, text)
		}
	}
	if text = list(map[string]string{"X": "delete"}, "d"); text != "\nd   nv  本体  消す\ndd  n   本体  行を消す" {
		t.Errorf("X = delete: list = %s", text)
	}
}

// ヘルプとキーの一覧のポップアップは、ノーマルモードの q で閉じて元のタブへ戻る。キーの列の途中と検索の入力の中の q では閉じない（#755）。
//
// req: FR-457
func TestHelpCloseKey(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "abc\n", "b.txt": "b\n"})
	h := start(t, Config{WorkDir: dir, Extensions: fakeSpecs(t)}, "a.txt", "b.txt")
	// shown は、フォーカスのあるポップアップが出ているかと、記録中のレジスターを返す。
	shown := func() (open bool, rec rune) {
		h.settle()
		h.e.do(func() { open, rec = h.e.float != nil && h.e.float.focused, h.e.cur.state.Recording() })
		return open, rec
	}
	for _, name := range []string{":help w<CR>", ":keys<CR>", "g?"} {
		// 閉じない q の後に <Esc>（途中の列を捨てる）を挟まず、列が終わっているものはそのまま次へ進む。
		for _, keys := range []string{"fq", "Tq", `"qyy`, `"aq<Esc>`, "3q<Esc>", "/q<CR>", "/q<Esc>", ":q<Esc>", "vq<Esc>"} {
			h.keys(name + keys)
			if open, rec := shown(); !open || rec != 0 {
				t.Errorf("%s%s: open %v, recording %q", name, keys, open, rec)
			}
			h.keys("q")
			if open, rec := shown(); open || rec != 0 {
				t.Errorf("%s%s and q: open %v, recording %q", name, keys, open, rec)
			}
		}
	}
	var path string
	h.e.do(func() { path = h.e.cur.path })
	if !strings.HasSuffix(path, "b.txt") || h.text() != "b" {
		t.Errorf("after q: buffer %q, text %q", path, h.text())
	}

	// ほかのポップアップ（拡張機能の一覧、:popup で縮めたタブ）と、:tabopen でタブへ広げたヘルプでは、q は今までどおりマクロの記録である。
	for _, tt := range []struct{ open, end string }{
		{":fake.popup list<CR>", "<Esc>"},
		{":popup<CR>", "<Esc>"},
		{":help<CR>:tabopen<CR>", ":bdelete<CR>"},
	} {
		var before uint64
		h.e.do(func() { before = h.e.floatSeq })
		h.keys(tt.open)
		h.eventually(tt.open, func() bool { return h.e.floatSeq > before })
		h.settle()
		h.keys("qa")
		if _, rec := shown(); rec != 'a' {
			t.Errorf("%sqa: recording %q, want a (message %q)", tt.open, rec, h.message())
		}
		h.keys("q" + tt.end)
		if open, rec := shown(); open || rec != 0 {
			t.Errorf("%sqaq%s: open %v, recording %q", tt.open, tt.end, open, rec)
		}
	}
}

// マクロを記録している間の q は、ヘルプの中でも記録を終えるだけで閉じない。もう一度の q で閉じるが、それは記録に入らない。
// 閉じるところまで記録するには <Esc> を使う。レジスターに書いた q を再生したときは、打ったときと同じく閉じ、残りは元のタブで続ける（#755）。
//
// req: FR-457, FR-05
func TestHelpCloseKeyInMacro(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "abc\n"})
	h := start(t, Config{WorkDir: dir}, "a.txt")
	state := func() (open bool, rec rune, reg string) {
		h.settle()
		h.e.do(func() {
			open, rec = h.e.float != nil, h.e.cur.state.Recording()
			r, _ := h.e.cur.state.Registers().Get('a')
			reg = r.Text
		})
		return open, rec, reg
	}
	h.keys("qa:help w<CR>jq")
	if open, rec, reg := state(); !open || rec != 0 || reg != ":help w\rj" {
		t.Errorf("q while recording: open %v, recording %q, register %q", open, rec, reg)
	}
	h.keys("q")
	if open, rec, reg := state(); open || rec != 0 || reg != ":help w\rj" {
		t.Errorf("q after recording: open %v, recording %q, register %q", open, rec, reg)
	}
	h.keys("@a")
	if open, _, _ := state(); !open {
		t.Errorf("@a did not leave the help open (message %q)", h.message())
	}
	h.keys("q")

	h.e.do(func() { h.e.cur.state.Registers().Set('a', command.Register{Text: ":help w\rqx"}) })
	h.keys("@a")
	if open, rec, _ := state(); open || rec != 0 || h.text() != "bc" {
		t.Errorf("@a with q: open %v, recording %q, text %q, message %q", open, rec, h.text(), h.message())
	}
}
