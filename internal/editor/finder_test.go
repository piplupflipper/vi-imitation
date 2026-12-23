package editor

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/config"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
)

// finderOf は、読み込んでいる client のファインダーの一覧のバッファの中身と、一覧のカーソルの行と、見出しを返す。
// ファインダーを出していなければ ok が false である。イベントループの goroutine で呼ぶ。
func finderOf(e *Editor) (text string, row int, title string, ok bool) {
	if f := e.float; f != nil && f.kind == floatFinder {
		return f.list.buf.Text(), f.list.state.Cursor().Line, f.title, true
	}
	return "", 0, "", false
}

// finderList は、finderOf をイベントループの goroutine で呼ぶ。
func (h *harness) finderList() (text string, row int, title string) {
	h.e.do(func() { text, row, title, _ = finderOf(h.e) })
	return text, row, title
}

// finderText は、ファインダーの一覧のバッファの中身を返す。イベントループの goroutine で呼ぶ（eventually の中で使う）。
func finderText(e *Editor) string {
	text, _, _, _ := finderOf(e)
	return text
}

// ファインダー（入力の行と一覧の組）は、中央に出してフォーカスを入れ、入力の行をインサートモードで始める。
// 入力の行が変わるたびに番号付きの input/change を送り、拡張機能が同じ番号で返した一覧を出す。古い番号の一覧は出さない。
// 一覧のカーソルは <C-n> と <C-p> で動き、<CR> で項目の ID と入力の中身を view/select で知らせる。<Esc> はインサートモードでも閉じる。
//
// req: FR-106
func TestFinderPopup(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "hello\n"})
	h := start(t, Config{WorkDir: dir, Extensions: fakeSpecs(t)}, "a.txt")
	h.keys(":fake.popup finder<CR>")
	h.eventually("ファインダー", func() bool { _, _, _, ok := finderOf(h.e); return ok })
	var view uint64
	h.e.do(func() { view = h.e.float.id })
	h.waitPopupOpened(view)
	fi, _ := h.float()
	if fi.text != "f:" || !fi.focused || !fi.center || fi.kind != floatFinder {
		t.Fatalf("finder: %+v", fi)
	}
	var mode command.Mode
	h.e.do(func() { mode = h.e.cur.state.Mode() })
	if mode != command.ModeInsert {
		t.Errorf("finder mode = %v, want insert", mode)
	}
	if text, row, _ := h.finderList(); text != "apple\nbanana\ncherry" || row != 0 {
		t.Errorf("finder list = %q row %d", text, row)
	}
	if scr := h.term.screen(); !strings.Contains(scr, "> f:") || !strings.Contains(scr, "apple") {
		t.Errorf("finder screen:\n%s", scr)
	}

	// 打った文字は入力の行に入り、1 文字ごとに番号を進めて知らせる。拡張機能は同じ番号で絞った一覧を返す。
	h.keys("an")
	h.waitMessage("kind=2 item=f:an key= seq=2")
	h.eventually("絞った一覧", func() bool { return finderText(h.e) == "banana" })
	if _, _, title := h.finderList(); title != "finder 1" {
		t.Errorf("finder title = %q", title)
	}
	var decorated bool
	h.e.do(func() { _, decorated = h.e.float.list.decorations[popupDecorationOwner] })
	if !decorated {
		t.Errorf("finder: match highlights are not set")
	}

	// 古い番号の一覧は捨てる（基本設計 6.9）。
	h.e.do(func() {
		f := h.e.float
		h.e.viewUpdate(&exthost.ViewUpdate{Extension: "fake", Params: ext.ViewUpdateParams{
			View: ext.ViewID(f.id), Seq: f.inputSeq - 1,
			Component: ext.ViewComponent{Kind: ext.ViewFinder, Items: []ext.ViewItem{{ID: "old", Label: "stale"}}},
		}})
	})
	if text, _, _ := h.finderList(); text != "banana" {
		t.Errorf("finder list after a stale view/update = %q", text)
	}

	// 入力を戻すと一覧が戻り、カーソルは先頭の項目に置く。<C-n> と <C-p> で一覧のカーソルが動き、端で止まる。
	h.keys("<BS><BS>")
	h.eventually("戻した一覧", func() bool { return finderText(h.e) == "apple\nbanana\ncherry" })
	h.keys("<C-n><C-n><C-n><C-p>")
	h.settle()
	if _, row, _ := h.finderList(); row != 1 {
		t.Errorf("finder cursor after <C-n>x3 <C-p> = %d, want 1", row)
	}
	if fi, _ := h.float(); fi.text != "f:" {
		t.Errorf("input after cursor keys = %q", fi.text)
	}
	h.keys("<CR>")
	h.waitMessage("kind=1 item=b key= seq=0 input=f:")

	// <Esc> は、インサートモードのままでもファインダーを閉じ、元のタブへ戻る。
	h.keys("<Esc>")
	h.waitMessage("kind=0 item= key=")
	if _, ok := h.float(); ok {
		t.Errorf("<Esc> did not close the finder")
	}
	var name string
	h.e.do(func() { name, mode = h.e.bufferName(h.e.cur), h.e.cur.state.Mode() })
	if name != "a.txt" || mode != command.ModeNormal {
		t.Errorf("after closing the finder: buffer %q mode %v", name, mode)
	}
}

// buildFinder は、ファジーファインダーの拡張機能（cmd/vi-imitation-ext-finder）を一時ディレクトリへビルドし、拡張機能の定義を返す。
func buildFinder(t *testing.T) exthost.Spec {
	t.Helper()
	return buildStdExt(t, "vi-imitation-ext-finder")
}

// 標準のファジーファインダーの拡張機能で、<Space>ff のファイル、<Space>fg の検索（rg があれば）、<Space>fb のタブを開き、
// 打った入力で絞った一覧から選んだ先を開く。ファイルと検索の場所は、拡張機能のプロセスの作業ディレクトリでなく本体の作業ディレクトリである。
// ファイル、検索の結果、タブの項目には、ファイルの種類のアイコンが付き、キーとコマンドの項目には付かない。
//
// req: FR-106, FR-107, FR-152
func TestStandardFinder(t *testing.T) {
	spec := buildFinder(t)
	dir := writeFiles(t, map[string]string{
		"a.txt": "alpha\n", "sub/beta.go": "package sub\n\nfunc Needle() {}\n", "sub/gamma.md": "# gamma\n",
	})
	h := start(t, Config{WorkDir: dir, Extensions: []exthost.Spec{spec}}, "a.txt")
	// ファイル、検索の結果、タブの項目には、既定の表のファイルの種類のアイコン（FR-152）が付く。キーとコマンドには付かない。
	txt, gop, md := iconOf(t, "file"), iconOf(t, "fileTypes.go"), iconOf(t, "fileTypes.markdown")
	h.keys("<Space>ff")
	h.eventually("ファイルの一覧", func() bool { return finderText(h.e) != "" && !strings.Contains(h.e.float.title, "読み込み中") })
	if text, _, title := h.finderList(); text != txt+"a.txt\n"+gop+"sub/beta.go\n"+md+"sub/gamma.md" || !strings.Contains(title, "3/3") {
		t.Errorf("files: %q %q", text, title)
	}
	h.keys("sbgo")
	h.eventually("絞ったファイル", func() bool { return finderText(h.e) == gop+"sub/beta.go" })
	h.keys("<CR>")
	h.eventually("開いたファイル", func() bool { return h.e.float == nil && h.e.bufferName(h.e.cur) == filepath.Join("sub", "beta.go") })

	if _, err := exec.LookPath("rg"); err == nil {
		h.keys("<Space>fg")
		h.eventually("検索のファインダー", func() bool { _, _, _, ok := finderOf(h.e); return ok })
		h.keys("needle")
		h.eventually("検索の結果", func() bool { return finderText(h.e) == gop+"sub/beta.go:3:6: func Needle() {}" })
		h.keys("<CR>")
		h.eventually("一致の位置", func() bool {
			return h.e.float == nil && h.e.bufferName(h.e.cur) == filepath.Join("sub", "beta.go") && h.e.cur.state.Cursor() == buffer.Position{Line: 2, Byte: 5}
		})
	}

	h.keys("<Space>fb")
	h.eventually("タブの一覧", func() bool { return finderText(h.e) == txt+"a.txt\n"+gop+"sub/beta.go" })
	h.keys("a.t<CR>")
	h.eventually("移ったタブ", func() bool { return h.e.float == nil && h.e.bufferName(h.e.cur) == "a.txt" })

	// finder.resume は、最後のファインダーを最後の入力で開き直す。
	h.keys("<Space>fp")
	h.eventually("開き直したファインダー", func() bool { fi := h.e.float; return fi != nil && fi.kind == floatFinder && fi.bs.buf.Line(0) == "a.t" })
	h.keys("<Esc>")
	h.eventually("閉じたファインダー", func() bool { return h.e.float == nil })

	// キーとコマンドの候補は、選ぶと本体が打ったのと同じく実行する（editor/execute。PR #249 のレビューの必須 1）。
	h.keys("<Space>fk")
	h.eventually("キーの一覧", func() bool { _, _, _, ok := finderOf(h.e); return ok })
	h.keys("（y$）")
	h.eventually("絞ったキー", func() bool { return strings.HasPrefix(finderText(h.e), "Y ") })
	h.keys("<CR>")
	h.eventually("実行した Y", func() bool {
		r, ok := h.e.cur.state.Registers().Head()
		return h.e.float == nil && ok && r.Text == "alpha" && !r.Linewise
	})
	h.keys("<Space>fc")
	h.eventually("コマンドの一覧", func() bool { _, _, _, ok := finderOf(h.e); return ok })
	h.keys("readonly")
	h.eventually("絞ったコマンド", func() bool { return strings.HasPrefix(finderText(h.e), ":readonly") })
	h.keys("<CR>")
	h.eventually("実行した :readonly", func() bool { return h.e.float == nil && h.e.cur.buf.ReadOnly() })
	h.keys(":readonly<CR>")
}

// <Space>fh はヘルプの語の一覧を開き、選んだ語の :help を開く（FR-148）。一覧はキー、Ex コマンド、設定の名前、操作の ID を含む。
// 同梱でない拡張機能（docs/usage.md に書かれていない）のキーの無いコマンドと、オペレーターなどの操作の ID も出て、選ぶと :help が開く
// （PR #309 のレビューの必須 1）。説明は、その語を定めた所の説明文（キーの一覧、宣言ファイルの description、操作の表）である。
//
// req: FR-148
func TestStandardFinderHelp(t *testing.T) {
	spec := buildFinder(t)
	third := exthost.Spec{Manifest: ext.Manifest{ID: "peek3p", Command: "/bin/true", Contributes: ext.Contributes{
		Commands:    []ext.Contribution{{ID: "peek3p.list", Description: "3p list"}, {ID: "peek3p.nodesc"}},
		TextObjects: []ext.Contribution{{ID: "peek3p.obj", Description: "3p obj"}, {ID: "peek3p.to"}},
	}}}
	dir := writeFiles(t, map[string]string{"a.txt": "alpha\n"})
	h := start(t, Config{WorkDir: dir, Extensions: []exthost.Spec{spec, third}}, "a.txt")
	h.keys("<Space>fh")
	h.eventually("ヘルプの語の一覧", func() bool { f := h.e.float; return f != nil && strings.HasPrefix(f.title, "ヘルプ") })
	// ファインダーが送るのは上位 300 件なので、語の一覧は本体の一覧（editor/list の help）で確かめる。
	var words []ext.ListHelpWord
	var lines []string
	h.e.do(func() { words, lines = h.e.listHelpWords(), strings.Split(h.e.helpText(), "\n") })
	kinds := map[string]string{}
	for _, w := range words {
		if _, dup := kinds[w.Word]; dup {
			t.Errorf("help word %q appears twice", w.Word)
		}
		kinds[w.Word] = w.Kind
		if _, ok := h.e.helpLine(lines, w.Word); !ok {
			t.Errorf("help word %q is not found by :help", w.Word)
		}
	}
	for w, kind := range map[string]string{
		"<C-o>": ext.HelpKindKey, "<C-p>": ext.HelpKindKey, "<Space>ff": ext.HelpKindKey, ":tabmove": ext.HelpKindCommand,
		":finder.files": ext.HelpKindCommand, "lineNumber.show": ext.HelpKindOption, "page-down": ext.HelpKindAction,
		"preview.page-down": ext.HelpKindAction, "colorscheme": ext.HelpKindOption, "leader": ext.HelpKindOption,
		":peek3p.list": ext.HelpKindCommand, "peek3p.obj": ext.HelpKindOperation,
	} {
		if kinds[w] != kind {
			t.Errorf("help word %q: kind %q, want %q", w, kinds[w], kind)
		}
	}
	descs := map[string]string{
		"w":              "次の単語の先頭へ（nvo）",
		"<C-p>":          "貼った直後に、履歴の古い項目に貼り直す（n）",
		":finder.keys":   "キーの一覧を探す",
		"<Space>ff":      "ファイルを探して開く",
		":peek3p.list":   "3p list",
		"peek3p.obj":     "3p obj",
		":peek3p.nodesc": "拡張機能 peek3p のコマンド",
		"peek3p.to":      "拡張機能 peek3p のテキストオブジェクト",
		"visual":         "文字単位のビジュアルモード",
		// 設定ファイルの最上位の名前は、docs/usage.md の「設定ファイルの項目」の表の行に当たる（:registers のコマンドの行ではない）。
		"registers":       "レジスターの履歴の件数（historySize）、1 件の最大のバイト数（maxEntryBytes）、削除を履歴に積むか（deleteToHistory）、ホストのクリップボードへ送る手段（clipboard）（レジスターと履歴）",
		"checkIntervalMs": "開いているバッファのファイルが外で変わっていないかを確かめる間隔のミリ秒。既定は 1000。0 は定期的に確かめない",
	}
	// 設定ファイルの最上位の名前は、すべて一覧に出る（docs/usage.md に書き忘れると落ちる）。
	for _, n := range config.TopLevelNames() {
		if kinds[n] != ext.HelpKindOption {
			t.Errorf("設定ファイルの項目 %q が一覧に無い（kind %q）", n, kinds[n])
		}
	}
	for _, w := range words {
		if want, ok := descs[w.Word]; ok && w.Description != want {
			t.Errorf("%s の説明 = %q, want %q", w.Word, w.Description, want)
		}
	}
	// 同梱でない拡張機能のコマンドも、選ぶと :help が開く。:help :ID と :help ID は同じ行に当たる。
	h.keys("peek3p.list")
	h.eventually("絞った第三者のコマンド", func() bool { return strings.HasPrefix(finderText(h.e), ":peek3p.list ") })
	h.keys("<CR>")
	h.eventually(":help :peek3p.list", func() bool { f := h.e.float; return f != nil && f.kind == floatText && f.title == helpTitle })
	var at string
	h.e.do(func() { at = h.e.cur.buf.Line(h.e.cur.state.Cursor().Line) })
	if !strings.HasPrefix(at, "- `:peek3p.list`（拡張機能 peek3p のコマンド）") {
		t.Errorf(":help :peek3p.list の行 = %q", at)
	}
	if i, ok := h.e.helpLine(lines, "peek3p.list"); !ok || lines[i] != at {
		t.Errorf(":help peek3p.list = %q, %v", lines[i], ok)
	}
	h.keys("<Esc><Space>fh")
	h.eventually("ヘルプの語の一覧", func() bool { f := h.e.float; return f != nil && strings.HasPrefix(f.title, "ヘルプ") })
	h.keys("tabmove")
	h.eventually("絞ったヘルプの語", func() bool { return strings.HasPrefix(finderText(h.e), ":tabmove ") })
	h.keys("<CR>")
	h.eventually(":help :tabmove", func() bool { f := h.e.float; return f != nil && f.kind == floatText && f.title == helpTitle })
	var line string
	h.e.do(func() { line = h.e.cur.buf.Line(h.e.cur.state.Cursor().Line) })
	if !strings.Contains(line, "`:tabmove") {
		t.Errorf(":help :tabmove の行 = %q", line)
	}
}

// ファインダーを開くキーを記録したマクロを再生すると、拡張機能が応答の前にポップアップを開き、再生の残りのキーはファインダーに入る。
// 元のバッファは書き換わらない（PR #249 のレビューの必須 2）。
//
// req: FR-106, FR-05
func TestFinderMacro(t *testing.T) {
	spec := buildFinder(t)
	dir := writeFiles(t, map[string]string{"a.txt": "alpha\n", "b.txt": "beta\n"})
	h := start(t, Config{WorkDir: dir, Extensions: []exthost.Spec{spec}, Options: noIcons}, "a.txt")
	h.keys("qb<Space>ff")
	h.eventually("記録中のファインダー", func() bool { _, _, _, ok := finderOf(h.e); return ok })
	h.keys("xx<Esc>q")
	h.eventually("閉じたファインダー", func() bool { return h.e.float == nil })
	var before uint64
	h.e.do(func() { before = h.e.floatSeq })
	h.keys("0@b")
	h.settle()
	h.eventually("再生の後", func() bool { return h.e.float == nil && h.e.floatSeq == before+1 })
	var text string
	var modified bool
	h.e.do(func() { text, modified = h.e.cur.buf.Text(), h.e.cur.buf.Modified() })
	if text != "alpha" || modified {
		t.Errorf("after @b: %q modified=%v", text, modified)
	}

	// 選ぶところまで記録したマクロは、再生でも同じファイルを開く。
	h.keys("qc<Space>ff")
	h.eventually("記録中のファインダー", func() bool { return finderText(h.e) == "a.txt\nb.txt" })
	h.keys("b.t<CR>")
	h.eventually("開いた b.txt", func() bool { return h.e.float == nil && h.e.bufferName(h.e.cur) == "b.txt" })
	h.keys("q:b a.txt<CR>")
	h.eventually("a.txt", func() bool { return h.e.bufferName(h.e.cur) == "a.txt" })
	h.keys("@c")
	h.eventually("再生で開いた b.txt", func() bool { return h.e.float == nil && h.e.bufferName(h.e.cur) == "b.txt" })
	h.e.do(func() { text = h.e.findPath(filepath.Join(dir, "a.txt")).buf.Text() })
	if text != "alpha" {
		t.Errorf("a.txt after @c: %q", text)
	}
}

// ファインダーの <CR> の後にキーが続くマクロ（qa<Space>fl で語を打って <CR> の後に j）を再生すると、<CR> は答えた一覧が届いてから選び、
// 拡張機能が選んだ行へ移し終えてから j を働かせる。j がファインダーの入力の行に入って、ファインダーが開いたまま残ることは無い（#676）。
// 回数付きの再生（3@a）も、1 回ごとに待つ。
//
// req: FR-19, FR-106
func TestFinderMacroKeysAfterSelect(t *testing.T) {
	spec := buildFinder(t)
	dir := writeFiles(t, map[string]string{"a.txt": "one\ntwo\nalpha line\nafter alpha\nbeta line\nafter b\nx1\nx2\nx3\nx4\n"})
	h := start(t, Config{WorkDir: dir, Extensions: []exthost.Spec{spec}, Options: noIcons}, "a.txt")
	h.keys("qa<Space>fl")
	h.eventually("記録中のファインダー", func() bool { return strings.Contains(finderText(h.e), "beta line") })
	h.keys("beta")
	h.eventually("絞った一覧", func() bool { return finderText(h.e) == "5: beta line" })
	h.keys("<CR>")
	h.eventually("選んだ行", func() bool { return h.e.float == nil && h.e.cur.state.Cursor().Line == 4 })
	h.keys("jq")
	h.settle()
	if got := h.cursor().Line; got != 5 {
		t.Fatalf("記録の後の行 = %d", got)
	}
	// 記録の中身は、打ったキーのままである。
	var rec string
	h.e.do(func() { r, _ := h.e.cur.state.Registers().Get('a'); rec = r.Text })
	if rec != " flbeta\rj" {
		t.Errorf("記録 = %q", rec)
	}
	replayed := func(what string) {
		t.Helper()
		h.eventually(what, func() bool { return h.e.float == nil && !h.e.replayPending() })
		h.settle()
	}
	h.keys("gg@a")
	replayed("@a の後")
	if got, mode := h.cursor().Line, h.mode(); got != 5 || mode != command.ModeNormal {
		t.Errorf("@a の後: 行 %d、モード %v（6 行目のノーマルモードのはず）", got+1, mode)
	}

	// <CR> の後に dd、ix<Esc> が続くマクロも、選んだ行で働く。3@a は 1 回ごとに選んでから続ける。
	set := func(keys string) {
		h.e.do(func() { h.e.cur.state.Registers().Set('a', command.Register{Text: keys}) })
	}
	set(" flbeta\rix\x1b")
	h.keys("gg3@a")
	replayed("3@a（ix<Esc>）の後")
	if got := h.text(); got != "one\ntwo\nalpha line\nafter alpha\nxxxbeta line\nafter b\nx1\nx2\nx3\nx4" {
		t.Errorf("3@a（ix<Esc>）の後: %q", got)
	}
	set(" flxxxbeta\rdd")
	h.keys("gg@a")
	replayed("@a（dd）の後")
	if got, line := h.text(), h.cursor().Line; got != "one\ntwo\nalpha line\nafter alpha\nafter b\nx1\nx2\nx3\nx4" || line != 4 {
		t.Errorf("@a（dd）の後: %q、行 %d", got, line+1)
	}
}

// キーとコマンドのファインダー（<Space>fk、<Space>fc）で選んだものは、再生でも、その実行（editor/execute）を終えてから続くキーを働かせる。
// 2 つのキーのキー（gJ）の 2 つ目を捨てたり、コマンド（:delete）のコマンドラインに続くキーが混ざったりしない（PR #694 のレビューの必須 1）。
// 回数付きの再生（3@a）も、1 回ごとに実行してから続ける。
//
// req: FR-19, FR-107
func TestFinderMacroExecuteThenKeys(t *testing.T) {
	spec := buildFinder(t)
	lines := "one\ntwo\nthree\nfour\nfive\nsix\nseven\neight\nnine\nten\neleven\ntwelve"
	// コマンドとキーの場面は、本体を起動し直して分ける（待ちを挟んだ再生は 1 回の u で全体が戻らないので、u で戻して続けると、
	// 戻し終える前の中身を基準にして揺れた）。
	var h *harness
	reset := func(t *testing.T) {
		dir := writeFiles(t, map[string]string{"a.txt": lines + "\n"})
		h = start(t, Config{WorkDir: dir, Extensions: []exthost.Spec{spec}, Options: noIcons}, "a.txt")
	}
	replayed := func(what string) {
		h.t.Helper()
		h.eventually(what, func() bool { return h.e.float == nil && !h.e.replayPending() })
		h.settle()
	}
	record := func(name, open, query string) {
		h.t.Helper()
		h.keys("gg")
		h.keys("q" + name + open)
		h.eventually("記録中のファインダー", func() bool { return finderText(h.e) != "" })
		h.keys(query)
		h.eventually("絞った一覧", func() bool { f := h.e.float; return f != nil && f.listSeq >= f.inputSeq && len(f.rows) > 0 })
		h.keys("<CR>")
		// 選んだものの実行（editor/execute）は、ファインダーが閉じた後に届く。実行の結果（元のバッファの変化）を待ってから続くキーを打つ。
		// 閉じたことだけを待つと、-race の下では実行より先に j が進み、記録が食い違った（PR #694 の再レビューの推奨 5）。
		h.eventually("選んだものの実行", func() bool { return h.e.float == nil && h.e.cur.buf.Text() != lines })
		h.keys("jq")
		h.settle()
	}
	type state struct {
		text string
		line int
	}
	now := func() state { return state{h.text(), h.cursor().Line} }

	// 記録した後に u で戻すのは、選んだものの実行の 1 つの変更だけなので、1 回の u で戻る。
	undone := func() {
		h.t.Helper()
		h.keys("u")
		h.eventually("戻した中身", func() bool { return h.e.cur.buf.Text() == lines })
		h.settle()
	}

	// コマンド :delete（1 行目を消して、j で 2 行目へ）。
	for _, count := range []string{"", "3"} {
		t.Run("コマンド "+count+"@b", func(t *testing.T) {
			reset(t)
			record("b", "<Space>fc", "delete")
			rec := now()
			if rec != (state{strings.TrimPrefix(lines, "one\n"), 1}) {
				t.Fatalf(":delete の記録の後 = %+v", rec)
			}
			undone()
			h.keys("gg" + count + "@b")
			replayed(count + "@b（:delete）の後")
			want := rec
			if count == "3" {
				want = state{"two\nfour\nsix\nseven\neight\nnine\nten\neleven\ntwelve", 3}
			}
			if got := now(); got != want {
				t.Errorf("%s@b（:delete）の後 = %+v、want %+v", count, got, want)
			}
		})
	}

	// キー gJ（1 行目と 2 行目をつないで、j で 2 行目へ）。
	for _, count := range []string{"", "3"} {
		t.Run("キー "+count+"@a", func(t *testing.T) {
			reset(t)
			record("a", "<Space>fk", "gJ")
			rec := now()
			if !strings.HasPrefix(rec.text, "onetwo\nthree\n") || rec.line != 1 {
				t.Fatalf("gJ の記録の後 = %+v", rec)
			}
			undone()
			h.keys("gg" + count + "@a")
			replayed(count + "@a（gJ）の後")
			if count == "" {
				if got := now(); got != rec {
					t.Errorf("@a（gJ）の後 = %+v、記録の後 = %+v", got, rec)
				}
				return
			}
			if got := now(); !strings.HasPrefix(got.text, "onetwo\nthreefour\nfivesix\nseven\n") || got.line != 3 {
				t.Errorf("3@a（gJ）の後 = %+v", got)
			}
		})
	}
}

// 再生中にキーとコマンドのファインダーで選んだものは、再生の残りの先頭に差し込んだキーとして、再生と同じ経路で解釈する
// （PR #694 の再レビューの必須 1、必須 2、推奨 1、推奨 3）。
//
//   - 選んだコマンドが別のファインダーを開く（:finder.lines）: 残りのキーはそのファインダーへ流れ、記録と同じ結果になる。元のバッファは書き換えない
//   - 選んだキーが自分を呼ぶマクロ（<F5> → @b）: 待つ前の入れ子の深さから数えて、入れ子の上限で止まる。<C-c> でも止まる
//   - 選んだキーが誤りになる（<F10> → :nosuchcmd）: 同じキーを直に打つマクロと同じく、E492 で再生を止める
//   - 選んだキーが外部のコマンドを始める（<F6> → :r !echo hi）: 外部のコマンドの待ちの後に残りを続け、記録と同じ結果になる
//
// req: FR-19, FR-107
func TestFinderMacroSelectedInReplay(t *testing.T) {
	spec := buildFinder(t)
	lines := "one\ntwo\nthree\nfour\nfive\nsix\nseven\neight\nnine\nten\neleven\ntwelve"
	type state struct {
		text string
		line int
	}
	// setup は、場面ごとに本体を起動し直す（1 つの場面が落ちても、ほかの場面を確かめられるように）。
	setup := func(t *testing.T) (h *harness, replayed func(string), now func() state, choose func(string, func() bool)) {
		dir := writeFiles(t, map[string]string{"a.txt": lines + "\n"})
		h = start(t, Config{
			WorkDir: dir, Extensions: []exthost.Spec{spec}, Options: noIcons, ReplayTimeout: 30 * time.Second,
			Keymap: map[string]map[string]string{"normal": {"<F5>": "@b", "<F6>": ":r !echo hi<CR>", "<F10>": ":nosuchcmd<CR>"}},
		}, "a.txt")
		replayed = func(what string) {
			t.Helper()
			h.waitReplayStopped(t)
			h.eventually(what, func() bool { return !h.e.replayPending() })
			h.settle()
		}
		now = func() state { return state{h.text(), h.cursor().Line} }
		choose = func(query string, done func() bool) {
			t.Helper()
			h.eventually("記録中のファインダー", func() bool { return finderText(h.e) != "" })
			h.keys(query)
			h.eventually("絞った一覧", func() bool { f := h.e.float; return f != nil && f.listSeq >= f.inputSeq && len(f.rows) > 0 })
			h.keys("<CR>")
			h.eventually("選んだものの実行", done)
		}
		return h, replayed, now, choose
	}

	// 選んだコマンドが行のファインダーを開く。記録では、そのファインダーで x を含む six を選び、その行を消す。
	t.Run("ファインダーを開くコマンド", func(t *testing.T) {
		h, replayed, now, choose := setup(t)
		h.keys("qa<Space>fc")
		choose("finder.lines", func() bool { f := h.e.float; return f != nil && strings.Contains(f.title, "行") })
		choose("x", func() bool { return h.e.float == nil && h.e.cur.state.Cursor().Line == 5 })
		h.keys("ddq")
		h.settle()
		rec := now()
		if rec != (state{strings.Replace(lines, "six\n", "", 1), 5}) {
			t.Fatalf("記録の後 = %+v", rec)
		}
		h.keys("ugg@a")
		replayed("@a（:finder.lines）の後")
		if got := now(); got != rec {
			t.Errorf("@a（:finder.lines）の後 = %+v、記録の後 = %+v", got, rec)
		}
	})

	// 選んだキーが外部のコマンドを始める。記録では、1 行目の下に hi を読み込み、j で 3 行目へ移る。
	t.Run("外部のコマンド", func(t *testing.T) {
		h, replayed, now, choose := setup(t)
		h.keys("ggqd<Space>fk")
		choose("F6", func() bool { return h.e.float == nil && h.e.cur.buf.Text() != lines })
		h.keys("jq")
		h.settle()
		rec := now()
		if rec != (state{"one\nhi\n" + strings.TrimPrefix(lines, "one\n"), 2}) {
			t.Fatalf("外部のコマンドの記録の後 = %+v", rec)
		}
		h.keys("ugg@d")
		replayed("@d（:r !echo hi）の後")
		// 外部のコマンドの待ちは再生の拡張機能の待ち（replayPending）ではないので、その終わりも待つ。
		h.eventually("外部のコマンドの後の続き", func() bool { return h.e.shell == nil && !h.e.replayPending() })
		h.settle()
		if got := now(); got != rec {
			t.Errorf("@d（:r !echo hi）の後 = %+v、記録の後 = %+v", got, rec)
		}
	})

	// 選んだキーが誤りになる。直に打つマクロと同じく E492 で止まり、続く j は働かない。
	t.Run("誤り", func(t *testing.T) {
		h, replayed, _, _ := setup(t)
		h.e.do(func() { h.e.cur.state.Registers().Set('c', command.Register{Text: " fk<F10>\rj"}) })
		h.keys("gg@c")
		replayed("@c（:nosuchcmd）の後")
		if line := h.cursor().Line; line != 0 || !strings.HasPrefix(h.message(), "E492") {
			t.Errorf("@c（:nosuchcmd）の後: 行 %d、message %q（E492 で止まり 1 行目のはず）", line+1, h.message())
		}
	})

	// 選んだキーが自分を呼ぶマクロ。入れ子の上限で止まる。
	t.Run("自分を呼ぶマクロ", func(t *testing.T) {
		h, replayed, _, _ := setup(t)
		h.e.do(func() { h.e.cur.state.Registers().Set('b', command.Register{Text: "A.\x1b fk<F5>\r"}) })
		h.keys("gg@b")
		replayed("@b（自分を呼ぶ）の後")
		dots := func() int {
			var n int
			h.e.do(func() { n = strings.Count(h.e.cur.buf.Line(0), ".") })
			return n
		}
		n := dots()
		if n < 90 || n > 101 {
			t.Errorf("上限: 1 行目の . が %d 個（約 100 個で止まるはず）", n)
		}
		// 待ちを挟んだ再生は 1 回の u で全体が戻らないので、戻さずに、2 回目の再生で増えた数を数える。
		base := dots()
		h.keys("gg@b")
		h.eventually("再生の待ち", func() bool { return h.e.replayPending() })
		h.keys("<C-c>")
		replayed("<C-c> の後")
		if m := dots() - base; m >= 90 {
			t.Errorf("<C-c>: 1 行目の . が %d 個（中断で止まらなかった）", m)
		}
	})
}

// 標準のファインダーで一致する項目の無い入力の <CR> は、記録のときと同じく空の項目で選び、ファインダーは開いたまま残る。
// 再生でも、拡張機能が足し終えた空の一覧で確定するので、期限まで待たずに続くキー（<Esc> で閉じた後の j）を働かせる
// （PR #694 のレビューの必須 2）。
//
// req: FR-19, FR-106
func TestFinderMacroEmptyList(t *testing.T) {
	spec := buildFinder(t)
	dir := writeFiles(t, map[string]string{"a.txt": "one\ntwo\nthree\n"})
	h := start(t, Config{WorkDir: dir, Extensions: []exthost.Spec{spec}, Options: noIcons, ReplayTimeout: time.Minute}, "a.txt")
	h.keys("qa<Space>fl")
	h.eventually("記録中のファインダー", func() bool { return finderText(h.e) != "" })
	h.keys("zzz")
	h.eventually("空の一覧", func() bool { f := h.e.float; return f != nil && f.listSeq >= f.inputSeq && len(f.rows) == 0 })
	h.keys("<CR>")
	h.settle()
	var open bool
	h.e.do(func() { open = h.e.float != nil })
	if !open {
		t.Fatal("記録のときに、空の一覧の <CR> でファインダーが閉じた")
	}
	h.keys("<Esc>jq")
	h.settle()
	if line, mode := h.cursor().Line, h.mode(); line != 1 || mode != command.ModeNormal {
		t.Fatalf("記録の後: 行 %d、モード %v", line+1, mode)
	}
	h.keys("gg")
	t0 := time.Now()
	h.keys("@a")
	h.eventually("再生の後", func() bool { return h.e.float == nil && !h.e.replayPending() })
	h.settle()
	if d := time.Since(t0); d > 10*time.Second {
		t.Errorf("再生に %v かかった（期限まで待たないはず）", d)
	}
	if line, mode := h.cursor().Line, h.mode(); line != 1 || mode != command.ModeNormal {
		t.Errorf("@a の後: 行 %d、モード %v（2 行目のノーマルモードのはず）", line+1, mode)
	}
}

// ファインダーを開く再帰のマクロ（qa<Space>ff<Esc>@aq の後の @a）は、待ちを挟まない再帰と同じく入れ子の上限（maxPlayDepth）で止まる。
// <C-c> を打てば、上限より前に止まる（PR #249 の 4 回目の確認の必須）。
//
// req: FR-05, FR-106
func TestFinderRecursiveMacroStops(t *testing.T) {
	spec := buildFinder(t)
	dir := writeFiles(t, map[string]string{"a.txt": "alpha\n"})
	h := start(t, Config{WorkDir: dir, Extensions: []exthost.Spec{spec}}, "a.txt")
	h.keys("qa<Space>ff")
	h.eventually("記録中のファインダー", func() bool { _, _, _, ok := finderOf(h.e); return ok })
	h.keys("<Esc>@aq")
	h.eventually("閉じたファインダー", func() bool { return h.e.float == nil })
	stopped := func(what string) uint64 {
		t.Helper()
		var seq uint64
		deadline := time.Now().Add(60 * time.Second)
		for {
			var done bool
			h.e.do(func() { done, seq = h.e.float == nil && !h.e.replayPending(), h.e.floatSeq })
			if done {
				time.Sleep(300 * time.Millisecond)
				var again uint64
				h.e.do(func() { done, again = h.e.float == nil && !h.e.replayPending(), h.e.floatSeq })
				if done && again == seq {
					return seq
				}
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s: 再生が止まらない（ポップアップを %d 回開いた）", what, seq)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	var before uint64
	h.e.do(func() { before = h.e.floatSeq })
	h.keys("@a")
	after := stopped("上限")
	if n := after - before; n < 90 || n > 101 {
		t.Errorf("上限: ポップアップを %d 回開いた（約 %d 回で止まるはず）", n, 100)
	}
	if got := h.text(); got != "alpha" {
		t.Errorf("text = %q", got)
	}
	h.keys("@a<C-c>")
	if n := stopped("<C-c>") - after; n >= 90 {
		t.Errorf("<C-c>: ポップアップを %d 回開いた（中断で止まらなかった）", n)
	}
}

// 拡張機能の結果の待ち（再生中の command/execute。PR #231）を挟む再帰のマクロも、入れ子の上限で止まる（PR #249 の 4 回目の確認の必須）。
//
// req: FR-05, FR-19
func TestReplayWaitRecursiveMacroStops(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "alpha\n"})
	h := start(t, Config{WorkDir: dir, Extensions: fakeSpecs(t)}, "a.txt")
	h.keys(`qa\u@aq`)
	h.settle()
	h.keys("@a")
	deadline := time.Now().Add(60 * time.Second)
	for {
		var done bool
		h.e.do(func() { done = !h.e.replayPending() })
		if done {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("再生が止まらない")
		}
		time.Sleep(20 * time.Millisecond)
	}
	h.settle()
	if got := h.text(); got != "ALPHA" {
		t.Errorf("text = %q", got)
	}
}

// editor/execute は、その拡張機能のポップアップで利用者が選んだことへの応答として 1 回だけ、利用者がノーマルモードで入力の途中で
// ないときだけ実行する。選んだ後にその client がキーを打ったら、その選択の番号は使えない。
// command は、コマンドの一覧の名前と完全に一致するものだけを受け付ける（PR #249 の再レビューの必須と 3 回目の確認の推奨。
// 入力はレビューで確かめたもの）。
//
// req: FR-107
func TestEditorExecuteGuard(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "alpha\nbeta\n"})
	h := start(t, Config{WorkDir: dir, Extensions: fakeSpecs(t)}, "a.txt")
	// selectWith は、fake.exec で x を覚えさせてから、偽の拡張機能の一覧を開いて keys で選ぶ。拡張機能は選んだ後に x を送る。
	selectWith := func(x, keys string) {
		t.Helper()
		h.keys(":fake.exec " + x + "<CR>")
		h.keys(":fake.popup list<CR>")
		h.eventually("一覧", func() bool { return h.e.float != nil && h.e.float.ext == "fake" })
		h.keys(keys)
	}
	check := func(what, want string) {
		t.Helper()
		h.settle()
		if got := h.text(); got != want {
			t.Errorf("%s: text = %q, want %q", what, got, want)
		}
	}
	const notSelected = "利用者が選んだ項目への応答としてだけ"

	// 選んでいないのに頼まれた実行は断る。
	h.keys(`:fake.exec {"keys":"x","selection":99,"now":true}<CR>`)
	h.waitMessage(notSelected)
	check("選んでいない", "alpha\nbeta")

	// 選んだ後に、届く前にキーを打ったら断る。インサートモードの x を文字として入れず（A）、:write を本文に入れず（Go）、
	// 動いた先の行で x を実行しない（j。レビューの再現）。
	// 届く前かは時間で決めない。拡張機能は hold で差し止め、打ったキーを処理し終えてから送らせる（#313）。
	// 断った知らせは、前の回の知らせと取り違えないように、履歴の数が増えるのを待つ。
	refusals := func() int {
		n := 0
		h.e.do(func() {
			for _, m := range h.e.msgHistory {
				if strings.Contains(m.Text, notSelected) {
					n++
				}
			}
		})
		return n
	}
	t.Cleanup(func() { _ = os.Remove(fakeReleasePath(os.Getpid(), "exec")) })
	for _, tt := range []struct{ x, after, want string }{
		{`{"keys":"x","hold":true}`, "A", "alpha\nbeta"},
		{`{"command":"write","hold":true}`, "Go", "alpha\nbeta\n"},
		{`{"keys":"x","hold":true}`, "j", "alpha\nbeta"},
	} {
		selectWith(tt.x, "j<CR>")
		h.eventually("選んで閉じた一覧", func() bool { return h.e.float == nil })
		h.keys(tt.after)
		h.settle()
		before := refusals()
		if err := os.WriteFile(fakeReleasePath(os.Getpid(), "exec"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		h.eventuallyOff("断った知らせ", func() bool { return refusals() > before })
		check(tt.x+" "+tt.after, tt.want)
		h.keys("<Esc>")
		if tt.after == "Go" {
			h.keys("u")
		}
		h.keys("gg")
	}

	// 選んだ後もフォーカスのあるポップアップが開いている（拡張機能が閉じなかった）なら断る。
	selectWith(`{"keys":"x"}`, "<CR>")
	h.waitMessage("入力の途中か待っている間")
	h.keys("<Esc>")
	check("開いたままのポップアップ", "alpha\nbeta")

	// 範囲、引数、| の付いたコマンドは断る。
	for _, c := range []string{`s/alpha/PWNED/`, `w | q`, `%d`} {
		selectWith(fmt.Sprintf(`{"command":%q}`, c), "j<CR>")
		h.waitMessage("コマンドの一覧にありません")
		check(c, "alpha\nbeta")
	}

	// 選んだことへの応答なら実行する。同じ選択でもう一度は断る。
	selectWith(`{"keys":"x","twice":true}`, "j<CR>")
	h.waitMessage(notSelected)
	check("実行と 2 回目", "lpha\nbeta")
	var modified bool
	h.e.do(func() { modified = h.e.cur.buf.Modified() })
	if !modified {
		t.Errorf("x did not modify the buffer")
	}
}

// 拡張機能は、editor/list で本体が持つ一覧（タブ、コマンド、キーの一覧、レジスターの履歴、ジャンプリスト）を問い合わせられる。
//
// req: FR-107
func TestEditorList(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "one\ntwo\nthree\n", "b.txt": "bee\n"})
	h := start(t, Config{WorkDir: dir, Extensions: fakeSpecs(t)}, "a.txt", "b.txt")
	for _, tt := range []struct {
		keys string
		list ext.EditorListKind
		want []string
	}{
		// テストの client の ClientInfo.ID は 0 である（client の番号は本体のほかの表示と同じ ClientInfo.ID。PR #249 のレビューの必須 3）。
		{"", ext.ListTabs, []string{`"name":"a.txt","client":0,"own":true`, `"name":"b.txt","client":0,"own":true,"current":true`}},
		{"", ext.ListCommands, []string{`{"name":"write","short":"w"}`, `{"name":"fake.list","extension":"fake"}`, `{"name":"help"}`}},
		{"", ext.ListKeys, []string{`{"keys":"gg","modes":"nvo","source":"builtin"`, `"source":"extension","extension":"fake"`}},
		{"yy", ext.ListRegisters, []string{`{"text":"bee","linewise":true}`}},
		{":b a.txt<CR>G", ext.ListJumps, []string{`"name":"b.txt","position":{"line":0,"byte":0},"text":"bee"},{`, `"name":"a.txt","position":{"line":0,"byte":0},"text":"one"}]}`}},
		{"<C-o>", ext.ListJumps, []string{`"name":"a.txt","position":{"line":0,"byte":0},"text":"one","current":true`}},
	} {
		if tt.keys != "" {
			h.keys(tt.keys)
		}
		h.keys(":fake.list " + string(tt.list) + "<CR>")
		h.waitMessage("list {")
		msg := h.message()
		for _, w := range tt.want {
			if !strings.Contains(msg, w) {
				t.Errorf("%s: %s does not contain %s", tt.list, msg, w)
			}
		}
		h.keys("<Esc>")
		h.settle()
	}
}
