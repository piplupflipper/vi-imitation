package editor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
	"github.com/piplupflipper/vi-imitation/internal/option"
)

// 1 行目の shebang のインタプリタから種類を決める。env のオプションと 名前=値 は飛ばし、末尾の版の数字は除く。
// 表に無いインタプリタ、コマンドの無い shebang、shebang でない行では決めない。
//
// req: FR-406
func TestShebangFileType(t *testing.T) {
	long := strings.Repeat("a", 2*shebangMaxBytes)
	for _, tt := range []struct{ line, want string }{
		{"#!/bin/sh", "sh"},
		{"#!/bin/bash", "sh"},
		{"#!/bin/dash", "sh"},
		{"#!/bin/ksh", "sh"},
		{"#!/bin/ksh93", "sh"},
		{"#!/bin/zsh", "zsh"},
		{"#!/usr/bin/fish", "fish"},
		{"#!/usr/bin/python", "python"},
		{"#!/usr/bin/python3", "python"},
		{"#!/usr/bin/env python3.12", "python"},
		{"#!/usr/bin/env python-3.12", "python"},
		{"#!/usr/bin/env node", "javascript"},
		{"#!/usr/bin/env -S deno run --allow-read", "typescript"},
		{"#!/usr/bin/env bun", "typescript"},
		{"#!/usr/bin/lua5.4", "lua"},
		{"#!/usr/bin/env luajit", "lua"},
		{"#!/usr/bin/ruby", "ruby"},
		{"#!/usr/bin/perl -w", "perl"},
		{"#!/usr/bin/env perl5.36.0", "perl"},

		// uv は、サブコマンドが run のときだけ決める。
		{"#!/usr/bin/env -S uv run --script", "python"},
		{"#!/usr/bin/env -S uv --quiet run", "python"},
		{"#!/usr/bin/uv run", "python"},
		{"#!/usr/bin/env uv", ""},
		{"#!/usr/bin/env -S uv tool run ruff", ""},

		// env のオプションと 名前=値。
		{"#!/usr/bin/env -S python3 -u", "python"},
		{"#!/usr/bin/env -Spython3 -u", "python"},
		{"#!/usr/bin/env -iS bash -e", "sh"},
		{"#!/usr/bin/env --split-string=python3 -u", "python"},
		{"#!/usr/bin/env --split-string python3 -u", "python"},
		{"#!/usr/bin/env -S A=b C=/bin/fish bash -e", "sh"},
		{"#!/usr/bin/env -i A=b bash", "sh"},
		{"#!/usr/bin/env -u fish bash", "sh"},
		{"#!/usr/bin/env -ufish bash", "sh"},
		{"#!/usr/bin/env --unset fish --chdir=/tmp bash", "sh"},
		{"#!/usr/bin/env -S -i -- /usr/bin/python3", "python"},
		{"#!/usr/bin/env foo bash", ""},

		// 境界。
		{"", ""},
		{"#", ""},
		{"#!", ""},
		{"#! ", ""},
		{"#!/", ""},
		{"#!/bin/", ""},
		{"#!/usr/bin/3", ""},
		{"#!/usr/bin/env", ""},
		{"#!/usr/bin/env ", ""},
		{"#!/usr/bin/env -S", ""},
		{"#!/usr/bin/env -u", ""},
		{"#!/usr/bin/env A=b", ""},
		{"#! /bin/bash", "sh"},
		{"#!\t/usr/bin/env \t bash\t", "sh"},
		{"#!bash", "sh"},
		{"#!/bin/bash\r", "sh"},
		{"#!/usr/bin/env bash\r", "sh"},
		{"#!/usr/bin/env\r", ""},
		{"\xef\xbb\xbf#!/bin/bash", "sh"},
		{" #!/bin/bash", ""},
		{"# !/bin/bash", ""},
		{"/bin/bash", ""},
		{"#!/usr/bin/awk -f", ""},
		{"#!/bin/mybash", ""},
		{"#!/bin/Bash", ""},
		{"#!/bin/\xffbash", ""},
		{"\xff#!/bin/bash", ""},
		{"#!/bin/bash \xff\xfe", "sh"},
		{"#!/bin/bash" + strings.Repeat(" x", shebangMaxBytes), "sh"},
		{"#!/" + long + "/bash", ""},
		// 上限で切れた語（bash の途中までの sh など）を、別の名前と読み違えない。
		{"#!" + strings.Repeat(" ", shebangMaxBytes-2) + "shfoo", ""},
		{"#!/usr/bin/env " + strings.Repeat("-S", shebangMaxBytes) + " bash", ""},
	} {
		if got := shebangFileType(tt.line); got != tt.want {
			t.Errorf("shebangFileType(%.60q) = %q, want %q", tt.line, got, tt.want)
		}
	}
}

// 対応表で決まらないファイルだけを、開いたときに 1 行目から判定する。対応表（既定と設定の fileTypes）で決まったものは変えない。
// 種類の段（comment.string）も、判定した種類のものになる。
//
// req: FR-406
func TestOpenDetectsShebang(t *testing.T) {
	files := map[string]string{
		"empty": "", "oneline": "#!/bin/bash", "crlf": "#!/bin/bash\r\necho\r\n", "bom": "\xef\xbb\xbf#!/bin/bash\necho\n",
		"second": "\n#!/bin/bash\n", "py": "#!/usr/bin/env python3\n", "fish": "#!/usr/bin/env fish\n", "unknown": "#!/usr/bin/awk -f\n",
		"a.py": "#!/bin/bash\n", "a.noext": "#!/bin/bash\n", "Justfile": "#!/bin/bash\n",
	}
	dir := writeFiles(t, files)
	// 最初のファイルは起動したときの名前の無いバッファを使い回し、後のファイルは新しいバッファになる。
	h := start(t, Config{WorkDir: dir, FileTypes: map[string]string{"Justfile": "just"}})
	for _, tt := range []struct{ name, want, comment string }{
		{"fish", "fish", "# %s"},
		{"empty", "", ""},
		{"oneline", "sh", "# %s"},
		{"crlf", "sh", "# %s"},
		{"bom", "sh", "# %s"},
		{"second", "", ""},
		{"py", "python", "# %s"},
		{"unknown", "", ""},
		{"a.py", "python", "# %s"},
		{"a.noext", "sh", "# %s"},
		{"Justfile", "just", ""},
	} {
		h.keys(":e " + tt.name + "<CR>")
		h.settle()
		h.e.do(func() {
			bs := h.e.cur
			if filepath.Base(bs.path) != tt.name || bs.fileType() != tt.want || bs.option(option.CommentString).String() != tt.comment {
				t.Errorf("%s: path %q, 種類 %q, comment.string %q, want %q, %q", tt.name, bs.path, bs.fileType(), bs.option(option.CommentString), tt.want, tt.comment)
			}
		})
	}
}

// 1 行目を変えても、:w しても種類は変わらず、:e で開き直すと判定し直す（Neovim 0.12.5 と同じ）。
// :set filetype= で決めた種類は、:e で開き直すまで残る。
//
// req: FR-406
func TestShebangRedetect(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a": ""})
	h := start(t, Config{WorkDir: dir}, "a")
	want := func(what, ft string) {
		t.Helper()
		h.settle()
		h.e.do(func() {
			if got := h.e.cur.fileType(); got != ft {
				t.Errorf("%s: 種類 = %q, want %q", what, got, ft)
			}
		})
	}
	want("空のファイル", "")
	h.keys("i#!/bin/bash<Esc>")
	want("入力の後", "")
	h.keys(":w<CR>")
	want(":w の後", "")
	h.keys(":e<CR>")
	want(":e の後", "sh")
	h.keys(":set filetype=lua<CR>:w<CR>")
	want(":set filetype=lua の後の :w", "lua")
	h.keys("cc#!/usr/bin/python3<Esc>:w<CR>")
	want("1 行目を変えた後の :w", "lua")
	h.keys(":e<CR>")
	want("もう一度の :e の後", "python")
}

// 名前の無いバッファは、名前を付けて書き出すときに 1 行目から判定する。:set filetype= で決めた種類と、名前で決まる種類を優先する。
//
// req: FR-406
func TestWriteDetectsShebang(t *testing.T) {
	for _, tt := range []struct{ keys, name, want string }{
		{"", "a", "sh"},
		{":set filetype=lua<CR>", "a", "lua"},
		{"", "a.py", "python"},
	} {
		dir := t.TempDir()
		h := start(t, Config{WorkDir: dir})
		h.keys("i#!/bin/bash<Esc>" + tt.keys)
		h.settle()
		h.e.do(func() {
			if got := h.e.cur.fileType(); tt.keys == "" && got != "" {
				t.Errorf("名前の無いバッファの種類 = %q, want 空", got)
			}
		})
		h.keys(":w " + tt.name + "<CR>")
		h.eventually("書き出し", func() bool { _, err := os.Stat(filepath.Join(dir, tt.name)); return err == nil })
		h.settle()
		h.e.do(func() {
			if got := h.e.cur.fileType(); got != tt.want {
				t.Errorf("%s:w %s の後の種類 = %q, want %q", tt.keys, tt.name, got, tt.want)
			}
		})
	}
}

// shebang で決まった種類も、その種類を契機にする拡張機能を起動する（拡張子で決まったときと同じ）。
//
// req: FR-406
func TestShebangActivatesExtension(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a": "#!/usr/bin/env python3\n"})
	specs := fakeSpecs(t)
	found := false
	for i := range specs {
		for j, a := range specs[i].Manifest.Activation {
			if a.On == ext.ActivationFileType && a.Pattern == "fakeft" {
				specs[i].Manifest.Activation[j].Pattern = "python"
				found = true
			}
		}
	}
	if !found {
		t.Fatal("fakeft を契機にする拡張機能が無い")
	}
	h := start(t, Config{WorkDir: dir, Extensions: specs}, "a")
	h.eventually("ftx の起動", func() bool { return h.state("ftx") == exthost.StateRunning })
}

// 一覧のプレビューと「ポップアップで見る」は、読んだ中身の 1 行目から種類を決める（写しに 1 行目が入らなくてもファイルの 1 行目を見る）。
// 一覧のアイコンは、パスだけから決めるので shebang を見ない。
//
// req: FR-406
func TestPreviewDetectsShebang(t *testing.T) {
	dir := previewDir(t)
	p := filepath.Join(dir, "script")
	if err := os.WriteFile(p, []byte("#!/bin/bash\n"+strings.Repeat("echo\n", 50)), 0o600); err != nil {
		t.Fatal(err)
	}
	h, ft := startPreview(t, dir, 200, 20, nil, "b.txt")
	items := []ext.ViewItem{{ID: "s", Label: "script", File: &ext.ViewFile{Path: p}, Preview: pvOf(p)}}
	f := openPreviewFloat(h, ext.ViewList, items)
	h.e.do(func() { f.bs.state.SetCursor(buffer.Position{}) })
	fireLast(h, ft, 0)
	var key string
	h.e.do(func() { key = h.e.previewKey(f.rows[0].preview) })
	waitPreview(h, f, key)
	h.e.do(func() {
		if pv := f.preview; pv.bs == nil || pv.bs.fileType() != "sh" {
			t.Errorf("プレビュー: %+v, want 種類 sh", pv)
		}
		if got, want := f.bs.buf.Line(0), iconOf(t, "file")+"script"; got != want {
			t.Errorf("一覧の行 = %q, want %q", got, want)
		}
	})
	h.keys("<Esc>")
	h.settle()
	h.e.do(func() {
		bs, err := h.e.peekOpen(ext.EditorOpenParams{Path: p, Position: &ext.Position{Line: 40}})
		if err != nil || bs.buf.Line(0) != "echo" || bs.fileType() != "sh" {
			t.Errorf("ポップアップで見る: %v, %+v, want 種類 sh", err, bs)
		}
	})
}
