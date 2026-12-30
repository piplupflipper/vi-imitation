package editor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/config"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
)

// :buffer.saveWithoutFormat は、保存の前の拡張機能の編集（fake は fmt を FMT にする）を飛ばして書き出し、buffer/didSave は送る。
// 設定ファイルの別名とキーからも呼べる。外で変わったファイルへ書き込むかの問いに y と答えた後も飛ばす（マクロの再生の途中も同じ）。
// 続く :w は、いつもどおり保存の前の編集を適用する。
//
// req: FR-452
func TestSaveWithoutFormat(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "fmt\n"})
	path := filepath.Join(dir, "a.txt")
	specs := fakeSpecs(t)
	aliases, add := CommandAliases(specs)
	if err := add(config.CommandAlias{Name: "SaveWithoutFormat", Min: 17, Command: "buffer.saveWithoutFormat"}); err != nil {
		t.Fatal(err)
	}
	h := start(t, Config{
		WorkDir: dir, Extensions: specs, CheckInterval: -1, CommandAliases: aliases,
		KeymapCommands: map[string]map[string]config.KeymapCommand{"normal": {"<C-l>": {Name: "buffer.saveWithoutFormat"}}},
	}, "a.txt")
	h.keys(`\d`)
	h.eventually("fake の起動", func() bool { return h.state("fake") == exthost.StateRunning })

	// saved は、本文を変えずに want を書き出し、保存済みになったことを確かめる。
	saved := func(what, want string) {
		t.Helper()
		h.settle()
		var modified bool
		h.e.do(func() { modified = h.cur().buf.Modified() })
		if got := readFile(t, path); got != want+"\n" || h.text() != want || modified || h.promptText() != "" {
			t.Fatalf("%s: file = %q, text = %q, modified = %v, prompt = %q, message = %q, want %q",
				what, got, h.text(), modified, h.promptText(), h.message(), want)
		}
	}
	// asked は、書き込むかの問いが出ていて、まだ書いていないことを確かめる。
	asked := func(what string) {
		t.Helper()
		h.settle()
		if p := h.promptText(); !strings.HasPrefix(p, "警告: 読み込んだ後にファイルが変更されています") || readFile(t, path) != "X\n" {
			t.Fatalf("%s: prompt = %q, file = %q", what, p, readFile(t, path))
		}
	}

	h.keys("A1<Esc>:buffer.saveWithoutFormat<CR>")
	saved("正規の名前", "fmt1")
	h.keys("A2<Esc>:SaveWithoutFormat<CR>")
	saved("別名", "fmt12")
	h.keys("A3<Esc><C-l>")
	saved("キー", "fmt123")
	h.keys(":fake.saves<CR>")
	h.waitMessage("saves: ")
	if got, want := h.message(), "saves: save 1, save 1, save 1"; got != want {
		t.Errorf("buffer/didSave の記録 = %q, want %q", got, want)
	}

	writeExternal(t, path, "X\n")
	h.keys("A4<Esc>:SaveWithoutFormat<CR>")
	asked("外での変更")
	h.keys("y")
	saved("問いに y", "fmt1234")

	writeExternal(t, path, "X\n")
	h.keys("A5<Esc>:SaveWithoutFormat!<CR>")
	saved("!", "fmt12345")

	writeExternal(t, path, "X\n")
	h.setMacro("A6\x1b:SaveWithoutFormat\r")
	h.keys("@a")
	asked("マクロの再生")
	h.keys("y")
	saved("マクロの再生の問いに y", "fmt123456")

	h.keys(":w<CR>")
	saved(":w", "FMT123456")

	h.keys(":tab.new<CR>:buffer.saveWithoutFormat<CR>")
	h.settle()
	if msg := h.message(); !strings.HasPrefix(msg, "E32") {
		t.Errorf("名前の無いバッファ: message = %q", msg)
	}
}

// 権限の不足で書けないファイルへの :buffer.saveWithoutFormat は、権限を上げる問いに y と答えた後も、保存の前の編集を適用せずに書く。
// 外での変更の問いに続けて権限を上げる問いが出ても同じである。
//
// req: FR-452
func TestSaveWithoutFormatElevated(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root は権限の不足にならない")
	}
	dir := writeFiles(t, map[string]string{"a.txt": "abc\n"})
	ro := filepath.Join(dir, "ro")
	if err := os.Mkdir(ro, 0o700); err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(ro, "f.txt")
	if err := os.WriteFile(f, []byte("fmt\n"), 0o400); err != nil {
		t.Fatal(err)
	}
	setMode(t, ro, 0o500)
	t.Cleanup(func() { _ = os.Chmod(ro, 0o700) }) //nolint:gosec // 一時ディレクトリを消せるように書き込みを戻すだけである
	h := start(t, Config{WorkDir: dir, Extensions: fakeSpecs(t), CheckInterval: -1, ElevateCommand: []string{"/fake/doas"}}, "a.txt")
	h.keys(`\d`)
	h.eventually("fake の起動", func() bool { return h.state("fake") == exthost.StateRunning })
	b := h.attachHandover(dir, f)

	// 外で書き換え、書けない許可属性に戻す。
	setMode(t, ro, 0o700)
	writeExternal(t, f, "X\n")
	setMode(t, f, 0o400)
	setMode(t, ro, 0o500)

	b.keys("A!<Esc>:buffer.saveWithoutFormat<CR>")
	h.eventually("書き込むかの問い", func() bool {
		return h.e.confirming.prompt != nil && strings.HasPrefix(h.e.confirming.prompt.text, "警告:")
	})
	b.keys("y")
	h.eventually("権限を上げる問い", func() bool {
		return h.e.confirming.prompt != nil && strings.HasPrefix(h.e.confirming.prompt.text, "権限を上げて")
	})
	b.keys("y")
	j := b.job()
	if len(j.Commands) != 1 || string(j.Commands[0].Input) != "fmt!\n" {
		t.Fatalf("頼み = %+v", j)
	}
	// テストが tee の代わりに書く。
	setMode(t, ro, 0o700)
	setMode(t, f, 0o600)
	if err := os.WriteFile(f, j.Commands[0].Input, 0o600); err != nil {
		t.Fatal(err)
	}
	b.reply(TerminalResult{ID: j.ID})
	h.eventually("権限を上げた保存の終わり", func() bool { return h.e.shell == nil && !h.e.findPath(f).buf.Modified() })
	if got := h.bufferText("f.txt"); got != "fmt!" {
		t.Errorf("本文 = %q", got)
	}

	// 書けるようになった後の :w は、保存の前の編集を適用する。
	b.keys(":w<CR>")
	h.eventually(":w の保存", func() bool { return h.e.findPath(f).buf.Text() == "FMT!" && !h.e.findPath(f).buf.Modified() })
	if got := readFile(t, f); got != "FMT!\n" {
		t.Errorf("file = %q", got)
	}
}
