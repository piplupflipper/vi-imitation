//go:build linux

package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
)

// この節は、構成のファイル（設定の configurationFiles。FR-445）のテストである（基本設計 6.4 の「#722 の構成のファイル」）。

// TestParseConfigurationFiles は、構成のファイルのパスに、絶対パスと ~/ と ${userHome}/ で始まるものだけを受け、
// 相対パスとほかの変数を、設定の誤りにすることを確かめる。
//
// req: FR-445
func TestParseConfigurationFiles(t *testing.T) {
	s, err := parseSettings([]byte(`{"configurationFiles": ["/etc/dap.jsonc", "~/work/dap.jsonc", "${userHome}/dap.jsonc"]}`))
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"/etc/dap.jsonc", "~/work/dap.jsonc", "${userHome}/dap.jsonc"}; !slices.Equal(s.configurationFiles, want) {
		t.Errorf("configurationFiles = %q, want %q", s.configurationFiles, want)
	}
	// configurationFiles だけでは、1 組の設定の既定（dlv dap）を消さない。
	if s.legacy == nil {
		t.Error("configurationFiles removed the default dlv dap")
	}
	bad := map[string]string{
		"not array":        `{"configurationFiles": "~/dap.jsonc"}`,
		"not string":       `{"configurationFiles": [1]}`,
		"relative":         `{"configurationFiles": ["dap.jsonc"]}`,
		"dot relative":     `{"configurationFiles": ["./.vscode/dap.jsonc"]}`,
		"empty":            `{"configurationFiles": [""]}`,
		"tilde user":       `{"configurationFiles": ["~other/dap.jsonc"]}`,
		"env var":          `{"configurationFiles": ["${env:HOME}/dap.jsonc"]}`,
		"userHome inside":  `{"configurationFiles": ["/x/${userHome}/dap.jsonc"]}`,
		"workspaceFolder":  `{"configurationFiles": ["${workspaceFolder}/dap.jsonc"]}`,
		"var after prefix": `{"configurationFiles": ["~/${env:X}.jsonc"]}`,
	}
	for name, text := range bad {
		if _, err := parseSettings([]byte(text)); err == nil {
			t.Errorf("%s: parseSettings(%s) = nil error", name, text)
		}
	}

	t.Setenv("HOME", "/home/someone")
	for p, want := range map[string]string{"~/a/b.jsonc": "/home/someone/a/b.jsonc", "${userHome}/c.jsonc": "/home/someone/c.jsonc", "/etc//d.jsonc": "/etc/d.jsonc"} {
		if got, err := expandConfigFilePath(p); err != nil || got != want {
			t.Errorf("expandConfigFilePath(%q) = %q, %v, want %q", p, got, err, want)
		}
	}
}

// TestReadConfigFile は、構成のファイルを JSONC として読み、symlink をたどり、無いファイル（壊れた symlink を含む）を誤りにせず、
// JSONC として不正なファイルと、形が違うファイル（adapters、configurationFiles、知らない項目、configurations と inputs の形）を誤りにすることを確かめる。
//
// req: FR-445
func TestReadConfigFile(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "good.jsonc")
	writeFile(t, good, `{
  // コメントと末尾のカンマを書ける
  "configurations": {
    "python": [
      { "name": "A", "type": "py", "request": "launch", "args": ["${input:args}", "${input:mode}"] },
      { "name": "B", "type": "py", "request": "attach" },
    ],
  },
  "inputs": [
    { "id": "mode", "type": "promptString" },
    { "id": "args", "type": "promptString", "split": true },
  ],
}`)
	cf, err := readConfigFile(good)
	if err != nil || cf == nil {
		t.Fatalf("readConfigFile(good) = %v, %v", cf, err)
	}
	cands := cf.candidates("~/good.jsonc", "python")
	if len(cands) != 2 || cands[0].name != "A" || cands[1].name != "B" || cands[0].label() != "A  (~/good.jsonc)" {
		t.Fatalf("candidates = %+v", cands)
	}
	// 聞く順は構成に書いた順。ファイルの inputs は split を書ける。
	if w := cands[0].written; len(w) != 2 || w[0].Arg != "args" || w[1].Arg != "mode" {
		t.Errorf("written = %v", w)
	}
	if in, ok := cands[0].inputs.find("args"); !ok || !in.split || in.check() != nil {
		t.Errorf("inputs args = %+v, %v", in, ok)
	}
	if got := cf.candidates("~/good.jsonc", "go"); len(got) != 0 {
		t.Errorf("candidates for go = %+v", got)
	}

	link := filepath.Join(dir, "link.jsonc")
	if err := os.Symlink(good, link); err != nil {
		t.Fatal(err)
	}
	if cf, err := readConfigFile(link); err != nil || cf == nil || len(cf.configurations["python"]) != 2 {
		t.Errorf("readConfigFile(symlink) = %v, %v", cf, err)
	}
	dangling := filepath.Join(dir, "dangling.jsonc")
	if err := os.Symlink(filepath.Join(dir, "none"), dangling); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{filepath.Join(dir, "missing.jsonc"), filepath.Join(dir, "nodir", "x.jsonc"), dangling} {
		if cf, err := readConfigFile(p); cf != nil || err != nil {
			t.Errorf("readConfigFile(%s) = %v, %v, want nil, nil", p, cf, err)
		}
	}

	bad := map[string]string{
		"empty":              ``,
		"broken":             `{"configurations": {`,
		"two values":         `{} {}`,
		"array":              `[]`,
		"adapters":           `{"adapters": {"py": {"command": "/bin/sh"}}}`,
		"configurationFiles": `{"configurationFiles": ["~/other.jsonc"]}`,
		"unknown":            `{"configuration": {}}`,
		"configs not object": `{"configurations": []}`,
		"configs not array":  `{"configurations": {"python": {}}}`,
		"config not object":  `{"configurations": {"python": [1]}}`,
		"inputs not array":   `{"inputs": {}}`,
		"input without id":   `{"inputs": [{"type": "promptString"}]}`,
	}
	for name, text := range bad {
		p := filepath.Join(dir, "bad.jsonc")
		writeFile(t, p, text)
		if cf, err := readConfigFile(p); err == nil {
			t.Errorf("%s: readConfigFile = %+v, nil error", name, cf)
		}
	}
	if _, err := readConfigFile(dir); err == nil {
		t.Error("readConfigFile(directory) = nil error")
	}
}

// TestReadConfigFileNoValueInError は、JSONC として不正な構成のファイルの誤りの文に、ファイルの中の値のどの部分も入らず、
// 行と桁は入ることを確かめる（PR #729 のレビューの必須 1。env に認証の情報を書きうるため）。
// 形の違いの知らせは、項目の名前は出すが値は出さない。
//
// req: FR-445
func TestReadConfigFileNoValueInError(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "secret.jsonc")
	cases := map[string]struct{ text, pos string }{
		"bad escape": {"{\n  \"configurations\": {\"python\": [{\"name\": \"p\", \"env\": {\"RV_TOKEN\": \"sk-SECRET\\q-999\"}}]}\n}", "2 行目"},
		"unquoted":   {"{\"configurations\": {\"python\": [{\"env\": {\"RV_TOKEN\": sk-SECRET-UNQUOTED}}]}}", "1 行目"},
		"tab":        {"{\"configurations\": {\"python\": [{\"env\": {\"RV_TOKEN\": \"sk-SECRET\tTAB\"}}]}}", "1 行目"},
		"newline":    {"{\"configurations\": {\"python\": [{\"env\": {\"RV_TOKEN\": \"sk-SECRET\nNL\"}}]}}", "1 行目"},
		"unclosed":   {"{\"env\": \"sk-SECRET-OPEN", ""},
	}
	for name, c := range cases {
		writeFile(t, p, c.text)
		_, err := readConfigFile(p)
		if err == nil {
			t.Errorf("%s: readConfigFile = nil error", name)
			continue
		}
		msg := err.Error()
		for _, part := range []string{"SECRET", "sk-", "999", "UNQUOTED", "TAB", "NL", "OPEN", "RV_TOKEN"} {
			if strings.Contains(msg, part) {
				t.Errorf("%s: error %q contains %q from the file", name, msg, part)
			}
		}
		if !strings.Contains(msg, "JSONC として不正") || !strings.Contains(msg, c.pos) {
			t.Errorf("%s: error = %q, want JSONC として不正 with %q", name, msg, c.pos)
		}
	}

	// 形の違いは、項目の名前を出し、値は出さない。
	writeFile(t, p, `{"oops": "sk-SECRET-VALUE", "configurations": {"python": [{"name": "x"}]}}`)
	if _, err := readConfigFile(p); err == nil || !strings.Contains(err.Error(), `"oops"`) || strings.Contains(err.Error(), "SECRET") {
		t.Errorf("unknown key: error = %v", err)
	}
	writeFile(t, p, `{"adapters": {"py": {"command": "sk-SECRET-CMD"}}}`)
	if _, err := readConfigFile(p); err == nil || strings.Contains(err.Error(), "SECRET") {
		t.Errorf("adapters: error = %v", err)
	}
	writeFile(t, p, `{"configurations": {"python": "sk-SECRET-STR"}, "inputs": [{"id": "a", "default": "sk-SECRET-DEF"}, 1]}`)
	if _, err := readConfigFile(p); err == nil || strings.Contains(err.Error(), "SECRET") {
		t.Errorf("shape: error = %v", err)
	}
	writeFile(t, p, `{"inputs": [{"id": "a", "default": "sk-SECRET-DEF"}, "sk-SECRET-ITEM"]}`)
	if _, err := readConfigFile(p); err == nil || strings.Contains(err.Error(), "SECRET") {
		t.Errorf("inputs: error = %v", err)
	}
}

// TestReadConfigFileSpecial は、通常のファイルでないもの（FIFO、symlink の先の FIFO、デバイス）を、開いて読まずに誤りにすることを確かめる
// （PR #729 のレビューの推奨 1。FIFO を読むと始める準備が終わらない）。symlink の先が通常のファイルなら読む（TestReadConfigFile）。
//
// req: FR-445
func TestReadConfigFileSpecial(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, "fifo.jsonc")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.jsonc")
	if err := os.Symlink(fifo, link); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{fifo, link, os.DevNull} {
		done := make(chan error, 1)
		go func() {
			_, err := readConfigFile(p)
			done <- err
		}()
		select {
		case err := <-done:
			if err == nil || !strings.Contains(err.Error(), "通常のファイルでない") {
				t.Errorf("readConfigFile(%s) = %v, want not a regular file", p, err)
			}
		case <-time.After(2 * time.Second):
			// 読みに入って止まった。テストの終わりに書き手を開いて解く。
			t.Errorf("readConfigFile(%s) blocked", p)
			if f, err := os.OpenFile(fifo, os.O_WRONLY, 0); err == nil {
				_ = f.Close()
			}
			if err := <-done; err != nil {
				t.Logf("readConfigFile(%s) after unblocking: %v", p, err)
			}
		}
	}
}

// noMessage は、しばらくの間、text を含む message/show が届かないことを確かめる。
func (h *host) noMessage(text string) {
	h.t.Helper()
	deadline := time.After(150 * time.Millisecond)
	for {
		select {
		case m := <-h.msgs:
			if strings.Contains(m.Text, text) {
				h.t.Errorf("message/show %q", m.Text)
			}
		case <-deadline:
			return
		}
	}
}

// TestConfigurationFiles は、構成のファイルの構成を、設定の構成の後に、出どころをそのパスにして候補にし、
// ファイルの inputs と resolveCommand を使って始め、始めるたびに読み直し、無いファイルは黙って読み飛ばし、
// 不正なファイルはそのファイルの構成を出さずに始める前に知らせることを確かめる。
//
// req: FR-445
func TestConfigurationFiles(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := t.TempDir()
	stdin := filepath.Join(dir, "stdin.json")
	work := filepath.Join(home, "work.jsonc")
	// 構成のファイルの構成は、resolveCommand を書ける（利用者の設定の構成として扱う）。
	writeFile(t, work, `{
  "configurations": {
    "python": [
      {
        "name": "F", "type": "fake", "request": "launch", "mode": "${input:mode}",
        "resolveCommand": { "command": ["sh", "-c", "cat > `+stdin+`; echo '{\"configuration\":{\"program\":\"/resolved\"}}'"] },
      },
    ],
    "go": [{ "name": "other filetype", "type": "fake", "request": "launch" }],
  },
  "inputs": [{ "id": "mode", "type": "promptString", "description": "モード" }],
}`)
	linked := filepath.Join(dir, "linked.jsonc")
	writeFile(t, linked, `{"configurations": {"python": [{"name": "L", "type": "fake", "request": "launch"}]}}`)
	if err := os.Symlink(linked, filepath.Join(home, "link.jsonc")); err != nil {
		t.Fatal(err)
	}
	h := newHost(t, mustJSON(t, map[string]any{
		"adapters":           map[string]any{"fake": fakeDef(transportStdio)},
		"configurations":     map[string]any{"python": []any{map[string]any{"name": "S", "type": "fake", "request": "launch"}}},
		"configurationFiles": []any{"~/missing.jsonc", "~/work.jsonc", "${userHome}/link.jsonc"},
	}))
	h.openFT(srcPath, "python")
	h.mustExec(cmdToggleBreakpoint, 2)

	h.mustExec(cmdStart, 0)
	p := h.waitPane()
	if want := []string{"S  (設定)", "F  (~/work.jsonc)", "L  (${userHome}/link.jsonc)"}; !slices.Equal(p.labels(), want) {
		t.Fatalf("items = %q, want %q", p.labels(), want)
	}
	h.noMessage("構成のファイル")
	h.selectItem(p.id, p.itemID(t, "F  (~/work.jsonc)"))
	if q := h.waitInputAsk(); q.Title != "モード: " {
		t.Errorf("input/ask = %+v, want the file's inputs", q)
	}
	h.inputAnswers <- ext.InputAskResult{Value: "fast"}
	args := h.waitArgs("launch")
	if args["program"] != "/resolved" || args["mode"] != "fast" || args["resolveCommand"] != nil {
		t.Errorf("launch args = %v", args)
	}
	if b, err := os.ReadFile(stdin); err != nil || !strings.Contains(string(b), `"mode":"fast"`) {
		t.Errorf("resolveCommand stdin = %q, %v", b, err)
	}
	h.waitSigns(bp2, exec2)
	h.stopAndWait()

	// 始めるたびに読み直す。
	writeFile(t, linked, `{"configurations": {"python": [{"name": "L2", "type": "fake", "request": "launch", "stopOnEntry": true}]}}`)
	h.mustExec(cmdStart, 0)
	p = h.waitPane()
	if want := []string{"S  (設定)", "F  (~/work.jsonc)", "L2  (${userHome}/link.jsonc)"}; !slices.Equal(p.labels(), want) {
		t.Fatalf("items after rewriting = %q, want %q", p.labels(), want)
	}
	h.selectItem(p.id, p.itemID(t, "L2  (${userHome}/link.jsonc)"))
	if args := h.waitArgs("launch"); args["stopOnEntry"] != true {
		t.Errorf("launch args = %v, want the rewritten configuration", args)
	}
	h.waitSigns(bp2, exec2)
	h.stopAndWait()

	// 不正なファイルと形の違うファイルは、そのファイルの構成を出さずに、始める前に知らせる。
	writeFile(t, work, `{"configurations": {"python": [{"env": {"RV_TOKEN": "sk-SECRET\q-999"}}]}}`)
	writeFile(t, linked, `{"adapters": {"fake": {"command": "/bin/sh"}}, "configurations": {"python": [{"name": "X", "type": "fake", "request": "launch"}]}}`)
	h.mustExec(cmdStart, 0)
	m := h.waitMessage(configFileError)
	for _, want := range []string{"~/work.jsonc: JSONC として不正", "${userHome}/link.jsonc: adapters は書けない"} {
		if !strings.Contains(m.Text, want) {
			t.Errorf("message = %q, want %q", m.Text, want)
		}
	}
	if strings.Contains(m.Text, "missing") {
		t.Errorf("message = %q, mentions the missing file", m.Text)
	}
	// 誤りの文に、ファイルの中の値を入れない（PR #729 のレビューの必須 1）。
	if strings.Contains(m.Text, "SECRET") || strings.Contains(m.Text, "/bin/sh") || !strings.Contains(m.Text, "1 行目") {
		t.Errorf("message = %q, want the position without values", m.Text)
	}
	// 知らせたときは、候補が 1 つ（設定の S）でも一覧で選ばせる（知らせが開始の知らせで消えないように）。
	p = h.waitPane()
	if want := []string{"S  (設定)"}; !slices.Equal(p.labels(), want) {
		t.Fatalf("items with broken files = %q, want %q", p.labels(), want)
	}
	h.selectItem(p.id, p.itemID(t, "S  (設定)"))
	h.waitArgs("launch")
	h.waitSigns(bp2, exec2)
	h.stopAndWait()
}

// TestConfigurationFilesNoCandidate は、不正な構成のファイルのほかに候補が無ければ、「構成が無い」の代わりにファイルの誤りを理由にして始めないことを確かめる。
//
// req: FR-445
func TestConfigurationFilesNoCandidate(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, "bad.jsonc")
	writeFile(t, bad, `{"oops": 1}`)
	h := newHost(t, mustJSON(t, map[string]any{
		"adapters":           map[string]any{"fake": fakeDef(transportStdio)},
		"configurationFiles": []any{bad},
	}))
	h.openFT(srcPath, "python")
	h.mustExec(cmdStart, 0)
	m := h.waitMessage(configFileError)
	if !strings.Contains(m.Text, `知らない項目 "oops"`) {
		t.Errorf("message = %q", m.Text)
	}
	select {
	case p := <-h.panes:
		t.Errorf("pane/open %+v", p.params)
	case <-time.After(150 * time.Millisecond):
	}
}
