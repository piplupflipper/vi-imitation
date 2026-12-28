package editor

import (
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/input"
)

// 既定のキー <leader>ln は、操作 rename を呼ばずに、コマンドラインに :rename と空白を入れて止まる（#659）。
// 新しい名前を打って <CR> で、提供者へ rename を問い合わせる。
// rename の提供者が無いバッファでは、コマンドラインに入らず、打った時点で「rename の提供者がありません」を出す。
// :rename を手で打ったときと、設定の keymap の展開（"<F2>": ":rename "）は、今までどおり <CR> の後に提供者を選ぶ。
//
// req: FR-94, FR-95
func TestRenameKeyCommandLine(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.provft": "abc\ndef\n", "b.txt": "xyz\n"})
	cfg := Config{
		WorkDir: dir, Extensions: providerSpecs(t), FileTypes: map[string]string{".provft": "provft"},
		Keymap: map[string]map[string]string{"normal": {"<F2>": ":rename "}},
	}
	h := start(t, cfg, "a.provft")
	cmdline := func() (command.Mode, string) {
		var m command.Mode
		var s string
		h.e.do(func() { m, s = h.cur().state.Mode(), h.cur().state.CommandLine() })
		return m, s
	}

	// 提供者のあるバッファ: コマンドラインに :rename が入って止まる。<Esc> で何も問い合わせずに戻る。
	h.keys("<Space>ln")
	h.settle()
	if m, s := cmdline(); m != command.ModeCommandLine || s != "rename " {
		t.Fatalf("<Space>ln: mode %v, cmdline %q, message %q", m, s, h.message())
	}
	h.keys("abc<Esc>")
	h.settle()
	if m, s := cmdline(); m != command.ModeNormal || s != "" || strings.Contains(h.message(), "rename") {
		t.Errorf("<Esc>: mode %v, cmdline %q, message %q", m, s, h.message())
	}
	// 新しい名前を打って <CR> で、提供者へ問い合わせる。
	h.keys("<Space>lnnewName<CR>")
	want := `lspx rename cursor=0:0 range=- args={"text":"newName"} withheld=false`
	h.eventually("<Space>lnnewName<CR>", func() bool { return h.messageInLoop().Text == want })

	// 提供者の無いバッファ: <Space>ln はコマンドラインに入らず、打った時点で知らせる。
	h.keys(":e b.txt<CR>")
	h.settle()
	h.e.do(func() { h.clearMessageTextInLoop() })
	h.keys("<Space>ln")
	h.settle()
	if m, s := cmdline(); m != command.ModeNormal || s != "" || !strings.Contains(h.message(), "rename の提供者がありません") {
		t.Errorf("b.txt の <Space>ln: mode %v, cmdline %q, message %q", m, s, h.message())
	}
	// :rename を手で打ったときは、<CR> の後に同じ文言になる。
	h.e.do(func() { h.clearMessageTextInLoop() })
	h.keys(":rename foo")
	h.settle()
	if m, _ := cmdline(); m != command.ModeCommandLine {
		t.Errorf("b.txt の :rename foo: mode %v", m)
	}
	h.keys("<CR>")
	h.settle()
	if msg := h.message(); !strings.Contains(msg, "rename の提供者がありません") {
		t.Errorf("b.txt の :rename foo<CR>: message %q", msg)
	}
	// 設定の keymap の展開（<F2>）は、提供者の有無を見ずにコマンドラインに入る。
	h.keys("<F2>")
	h.settle()
	if m, s := cmdline(); m != command.ModeCommandLine || s != "rename " {
		t.Errorf("b.txt の <F2>: mode %v, cmdline %q", m, s)
	}
	h.keys("<Esc>")
	h.settle()
}

// <leader>ln は本体の既定のキーなので、キーの一覧（<Space>l?）の行の出どころは本体で、:help の「本体のキー」の節にも行が出る
// （拡張機能の操作として扱わない。#659 のレビューの推奨 1）。
//
// req: FR-88, FR-90, FR-95
func TestRenameKeyListAndHelp(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "abc\n"})
	h := start(t, Config{WorkDir: dir}, "a.txt")

	var rows []keyRow
	h.e.do(func() { rows = h.e.keyRows(input.KeyGroupLSP, editcmd.MustParseKeys("<Space>l")) })
	var row *keyRow
	for i := range rows {
		if rows[i].Label == "<Space>ln" {
			row = &rows[i]
		}
	}
	if row == nil || row.Source != sourceBuiltin || row.Extension != "" || !row.Ref.CommandLine() || row.Ref.ID != "rename " {
		t.Fatalf("<Space>ln row = %+v", row)
	}
	h.keys("<Space>l?")
	h.settle()
	if _, text := h.listText(); !strings.Contains(text, "名前を変える（LSP）。コマンドラインに :rename を入れる") || strings.Contains(text, " cmdline") {
		t.Errorf("<Space>l? list:\n%s", text)
	}

	h.keys(":help <lt>Space>ln<CR>")
	h.settle()
	for _, want := range []string{"<Space>ln ", "\n名前を変える（LSP）。コマンドラインに :rename を入れる\n", "\n操作の ID  rename\n"} {
		if got := h.text(); !strings.Contains(got, want) {
			t.Errorf(":help <Space>ln lacks %q, message %q:\n%s", want, h.message(), got)
		}
	}
}
