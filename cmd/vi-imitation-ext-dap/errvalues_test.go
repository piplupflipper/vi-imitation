//go:build linux

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// この節は、デバッグの構成（.vscode/launch.json、設定の構成）と inputs を読んで検査する経路の誤りの文に、
// ファイルと設定の中の値が入らないことのテストである（#730。構成のファイルの経路は conffiles_test.go の TestReadConfigFileNoValueInError）。
// 構成の env などには認証の情報を書きうるので、認証の情報に見立てた値を構成に書き、誤りの文にその値が現れないことを確かめる。

// secretValue は、認証の情報に見立てた値である。誤りの文に現れてはならない。
const secretValue = "s3cr3t-token"

// TestReadLaunchJSONNoValueInError は、JSONC として不正な .vscode/launch.json の誤りの文に、ファイルの中の値のどの部分も入らず、
// ファイルのパスと行と桁が入ることを確かめる。形の違いの誤りの文にも値が入らないことを確かめる。
func TestReadLaunchJSONNoValueInError(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, ".vscode", "launch.json")
	cases := map[string]struct{ text, pos string }{
		"bad escape": {"{\n  \"configurations\": [{\"name\": \"p\", \"env\": {\"RV_TOKEN\": \"sk-SECRET\\q-777\"}}]\n}", "2 行目"},
		"unquoted":   {"{\"configurations\": [{\"env\": {\"RV_TOKEN\": sk-SECRET-UNQUOTED}}]}", "1 行目"},
		"tab":        {"{\"configurations\": [{\"env\": {\"RV_TOKEN\": \"sk-SECRET\tTAB\"}}]}", "1 行目"},
		"newline":    {"{\"configurations\": [{\"env\": {\"RV_TOKEN\": \"sk-SECRET\nNEWLINE\"}}]}", "1 行目"},
		"unclosed":   {"{\"env\": \"sk-SECRET-OPEN", ""},
		"two values": {"{\"configurations\": []}\n\"sk-SECRET-EXTRA\"", ""},
	}
	for name, c := range cases {
		writeFile(t, p, c.text)
		_, err := readLaunchJSON(root)
		if err == nil {
			t.Errorf("%s: readLaunchJSON = nil error", name)
			continue
		}
		if !strings.Contains(err.Error(), p) {
			t.Errorf("%s: error %q does not have the path", name, err)
		}
		// 一時のディレクトリの名前は乱数を含むので、パスを除いてから確かめる。
		msg := strings.ReplaceAll(err.Error(), p, "")
		for _, part := range []string{"SECRET", "sk-", "777", "UNQUOTED", "TAB", "NEWLINE", "OPEN", "EXTRA", "RV_TOKEN"} {
			if strings.Contains(msg, part) {
				t.Errorf("%s: error %q contains %q from the file", name, msg, part)
			}
		}
		if !strings.Contains(msg, "JSONC として不正") || !strings.Contains(msg, c.pos) {
			t.Errorf("%s: error = %q, want JSONC として不正 with %q", name, msg, c.pos)
		}
	}

	// 形の違いは、項目の名前と配列の位置を出し、値は出さない。
	for name, c := range map[string]struct{ text, want string }{
		"top":            {`"sk-SECRET-TOP"`, "not an object"},
		"configurations": {`{"configurations": "sk-SECRET-STR"}`, "configurations is not an array"},
		"configuration":  {`{"configurations": [{"name": "a", "env": {"T": "sk-SECRET-ENV"}}, "sk-SECRET-ITEM"]}`, "configurations[1]"},
		"inputs":         {`{"inputs": [{"id": "a", "default": "sk-SECRET-DEF"}, "sk-SECRET-ITEM"]}`, "inputs[1]"},
		"input id":       {`{"inputs": [{"id": 3, "default": "sk-SECRET-DEF"}]}`, "inputs[0].id"},
	} {
		writeFile(t, p, c.text)
		_, err := readLaunchJSON(root)
		if err == nil || !strings.Contains(err.Error(), c.want) || strings.Contains(strings.ReplaceAll(err.Error(), p, ""), "SECRET") {
			t.Errorf("%s: error = %v, want %q without values", name, err, c.want)
		}
	}
}

// TestLaunchJSONErrorMessage は、JSONC として不正な .vscode/launch.json で始めたときの知らせ（メッセージの行と :messages に出る文）に、
// ファイルの中の値が入らず、行と桁が入ることを確かめる。
func TestLaunchJSONErrorMessage(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, ".git"), 0o750); err != nil {
		t.Fatal(err)
	}
	lj := filepath.Join(root, ".vscode", "launch.json")
	writeFile(t, lj, "{\n  \"configurations\": [\n    {\"name\": \"L\", \"type\": \"fake\", \"request\": \"launch\", \"env\": {\"API_TOKEN\": \"s3cr3t\\q-token\"}}\n  ]\n}")
	file := filepath.Join(root, "main.go")
	writeFile(t, file, srcText)
	h := newHost(t, mustJSON(t, map[string]any{
		"adapters":       map[string]any{"fake": fakeDef(transportStdio)},
		"configurations": map[string]any{"go": []any{map[string]any{"name": "S", "type": "fake", "request": "launch"}}},
	}))
	h.openFT(file, "go")
	h.mustExec(cmdToggleBreakpoint, 2)
	h.mustExec(cmdStart, 0)
	m := h.waitMessage("launch.json を読めない")
	text := strings.ReplaceAll(m.Text, lj, "")
	for _, part := range []string{"s3cr3t", "-token", "API_TOKEN"} {
		if strings.Contains(text, part) {
			t.Errorf("message %q contains %q from the file", m.Text, part)
		}
	}
	if !strings.Contains(m.Text, lj+": JSONC として不正（3 行目の ") {
		t.Errorf("message = %q, want the path and the position", m.Text)
	}
	// 設定の構成だけを候補にして始める（今までどおり）。
	h.waitArgs("launch")
	h.waitSigns(bp2, exec2)
	h.stopAndWait()
}

// TestStartErrorNoValue は、構成を選んだ後の検査の文（type、request、connectFrom の port、inputs の default と type、envFile、
// resolveCommand が返した request）に、構成と inputs の中の値が入らず、項目の名前が入ることを確かめる。
func TestStartErrorNoValue(t *testing.T) {
	dir := t.TempDir()
	// envFile のパスも構成の中の値なので、認証の情報に見立てた値をパスに入れる。
	badEnv := filepath.Join(dir, secretValue, "bad.env")
	writeFile(t, badEnv, "A=1\n"+secretValue+"\n")
	missingEnv := filepath.Join(dir, secretValue, "missing.env")
	fake := func(name string, extra map[string]any) map[string]any {
		c := map[string]any{"name": name, "type": "fake", "request": "launch"}
		for k, v := range extra {
			c[k] = v
		}
		return c
	}
	rcRequest := `echo '{"configuration":{"request":"` + secretValue + `"}}'`
	cases := []struct {
		config map[string]any
		want   string
	}{
		{map[string]any{"name": "type", "type": secretValue, "request": "launch"}, "構成 type の type"},
		{map[string]any{"name": "request", "type": "fake", "request": secretValue}, "構成 request の request が launch か attach でない"},
		{map[string]any{"name": "port", "type": "py", "request": "attach", "connect": map[string]any{"port": secretValue}}, "構成 port の connect: port が 1〜65535 の数でない"},
		{map[string]any{"name": "portobj", "type": "py", "request": "attach", "connect": map[string]any{"port": map[string]any{"k": secretValue}}}, "構成 portobj の connect: port が数でも文字列でもない"},
		{fake("default", map[string]any{"program": "${input:def}"}), "${input:def}（default が options の値に無い）"},
		{fake("kind", map[string]any{"program": "${input:kind}"}), "${input:kind}（type が promptString でも pickString でもない）"},
		{fake("envmissing", map[string]any{"envFile": missingEnv}), "構成 envmissing を始めない: envFile を読めない"},
		{fake("envline", map[string]any{"envFile": badEnv}), "構成 envline を始めない: envFile の 2 行目が 名前=値 でない"},
		{fake("rcrequest", map[string]any{"resolveCommand": map[string]any{"command": []any{"sh", "-c", rcRequest}}}), "resolveCommand が返した request が launch か attach でない"},
	}
	configs := make([]any, len(cases))
	for i, c := range cases {
		configs[i] = c.config
	}
	h := newHost(t, mustJSON(t, map[string]any{
		"adapters": map[string]any{
			"fake": fakeDef(transportStdio),
			"py":   map[string]any{"transport": "stdio", "command": "/nonexistent/adapter", "connectFrom": "connect"},
		},
		"configurations": map[string]any{"python": configs},
		"inputs": []any{
			map[string]any{"id": "def", "type": "pickString", "options": []any{"a", "b"}, "default": secretValue},
			map[string]any{"id": "kind", "type": secretValue},
		},
	}))
	h.openFT(srcPath, "python")
	for _, c := range cases {
		name, _ := c.config["name"].(string)
		h.mustExec(cmdStart, 0)
		p := h.waitPane()
		h.selectItem(p.id, p.itemID(t, name+"  (設定)"))
		m := h.waitMessage("構成 " + name)
		if strings.Contains(m.Text, secretValue) {
			t.Errorf("%s: message %q contains the value %q", name, m.Text, secretValue)
		}
		if !strings.Contains(m.Text, c.want) {
			t.Errorf("%s: message = %q, want %q", name, m.Text, c.want)
		}
	}
}
