package editor

import (
	"slices"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/config"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/input"
)

// 既定のキー <leader>ln と、設定の keymap で操作 rename を割り当てたキー（<F3>）は、提供者を呼ばずに、
// コマンドラインに :rename と現在の名前を入れて止まる（#659、#726）。
// 新しい名前に直して <CR> で、提供者へ rename を問い合わせる。
// rename の提供者が無いバッファでは、コマンドラインに入らず、打った時点で「rename の提供者がありません」を出す。
// :rename を手で打ったときと、設定の keymap の展開（"<F2>": ":rename "）は、書いた文字だけが入り、<CR> の後に提供者を選ぶ。
//
// req: FR-94, FR-95, FR-520
func TestRenameKeyCommandLine(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.provft": "abc\ndef\n", "b.txt": "xyz\n"})
	cfg := Config{
		WorkDir: dir, Extensions: providerSpecs(t), FileTypes: map[string]string{".provft": "provft"},
		Keymap:        map[string]map[string]string{"normal": {"<F2>": ":rename "}},
		KeymapActions: map[string]map[string]string{"normal": {"<F3>": "rename"}},
	}
	h := start(t, cfg, "a.provft")
	cmdline := func() (command.Mode, string) {
		var m command.Mode
		var s string
		h.e.do(func() { m, s = h.cur().state.Mode(), h.cur().state.CommandLine() })
		return m, s
	}

	for _, key := range []string{"<Space>ln", "<F3>"} {
		// 提供者のあるバッファ: コマンドラインに :rename と現在の名前が入って止まる。<Esc> で何も問い合わせずに戻る。
		h.keys(key)
		h.settle()
		if m, s := cmdline(); m != command.ModeCommandLine || s != "rename abc" {
			t.Fatalf("%s: mode %v, cmdline %q, message %q", key, m, s, h.message())
		}
		if row := h.screenRow(5); row != ":rename abc" {
			t.Errorf("%s: 最後の行 = %q", key, row)
		}
		h.keys("x<Esc>")
		h.settle()
		if m, s := cmdline(); m != command.ModeNormal || s != "" || strings.Contains(h.message(), "rename") {
			t.Errorf("%s<Esc>: mode %v, cmdline %q, message %q", key, m, s, h.message())
		}
		// 名前を直して <CR> で、提供者へ問い合わせる。
		h.keys(key + "<BS>New<CR>")
		want := `lspx rename cursor=0:0 range=- args={"text":"abNew"} withheld=false`
		h.eventually(key+"<BS>New<CR>", func() bool { return h.messageInLoop().Text == want })
		h.e.do(func() { h.clearMessageTextInLoop() })
	}
	// 設定の keymap の展開（<F2>）は、書いた文字のとおりに入る。
	h.keys("<F2>")
	h.settle()
	if m, s := cmdline(); m != command.ModeCommandLine || s != "rename " {
		t.Errorf("<F2>: mode %v, cmdline %q", m, s)
	}
	h.keys("<Esc>")

	// 提供者の無いバッファ: <Space>ln と <F3> はコマンドラインに入らず、打った時点で知らせる。
	h.keys(":e b.txt<CR>")
	h.settle()
	for _, key := range []string{"<Space>ln", "<F3>"} {
		h.e.do(func() { h.clearMessageTextInLoop() })
		h.keys(key)
		h.settle()
		if m, s := cmdline(); m != command.ModeNormal || s != "" || !strings.Contains(h.message(), "rename の提供者がありません") {
			t.Errorf("b.txt の %s: mode %v, cmdline %q, message %q", key, m, s, h.message())
		}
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
// 設定の keymap で操作 rename を割り当てたキー（<F3>）の :help は、既定のキーと同じ説明を出し、Ex コマンドを割り当てたキー（<F4>）は
// 実行するコマンドを出す。
//
// req: FR-88, FR-90, FR-95, FR-520
func TestRenameKeyListAndHelp(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "abc\n"})
	h := start(t, Config{
		WorkDir:        dir,
		KeymapActions:  map[string]map[string]string{"normal": {"<F3>": "rename"}},
		KeymapCommands: map[string]map[string]config.KeymapCommand{"normal": {"<F4>": {Name: "search.clearHighlight"}}},
	}, "a.txt")

	var rows []keyRow
	h.e.do(func() { rows = h.e.keyRows(input.KeyGroupLSP, editcmd.MustParseKeys("<Space>l")) })
	var row *keyRow
	for i := range rows {
		if rows[i].Label == "<Space>ln" {
			row = &rows[i]
		}
	}
	if row == nil || row.Source != sourceBuiltin || row.Extension != "" || !row.Ref.CommandLine() || row.Ref.ID != "rename <identifier>" {
		t.Fatalf("<Space>ln row = %+v", row)
	}
	const desc = "名前を変える（LSP）。コマンドラインに :rename と現在の名前を入れる"
	h.keys("<Space>l?")
	h.settle()
	if _, text := h.listText(); !strings.Contains(text, desc) || strings.Contains(text, " cmdline") || strings.Contains(text, "<identifier>") {
		t.Errorf("<Space>l? list:\n%s", text)
	}
	// 設定の keymap で操作 rename を割り当てたキーも、<Space>l で始まらないが LSP の操作のキーなので、LSP の一覧に出る。DAP の一覧には出ない。
	for group, want := range map[string]bool{input.KeyGroupLSP: true, input.KeyGroupDAP: false} {
		h.e.do(func() { rows = h.e.keyRows(group, editcmd.MustParseKeys("<Space>")) })
		got := slices.ContainsFunc(rows, func(r keyRow) bool {
			return r.Label == "<F3>" && r.Source == sourceUser && r.Description == desc
		})
		if got != want {
			t.Errorf("%s の一覧の <F3> の行 = %v, want %v", group, got, want)
		}
	}

	for _, tt := range []struct {
		word  string
		wants []string
	}{
		{"<Space>ln", []string{"<Space>ln ", "\n" + desc + "\n", "\n操作の ID  rename\n"}},
		{"<F3>", []string{"<F3> ", "\n" + desc + "\n", "\n操作の ID  rename\n", "\n出どころ   設定の keymap\n"}},
		{"<F4>", []string{"<F4> ", "\n:search.clearHighlight を実行する\n"}},
	} {
		h.keys(":help " + strings.Replace(tt.word, "<", "<lt>", 1) + "<CR>")
		h.settle()
		for _, want := range tt.wants {
			if got := h.text(); !strings.Contains(got, want) {
				t.Errorf(":help %s lacks %q, message %q:\n%s", tt.word, want, h.message(), got)
			}
		}
	}
}
