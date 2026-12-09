package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
)

// TestTOMLHasTables は、TOML の表の見出し、鍵と値の行の鍵から、表を持つかを読むこと、
// 文字列と複数行の値の中の [ や = を見出しや鍵と読まないことを確かめる。
//
// req: FR-395
func TestTOMLHasTables(t *testing.T) {
	paths := [][]string{{"tool", "ty"}, {"tool", "pyright"}}
	for _, tc := range []struct {
		name string
		doc  string
		want []bool
	}{
		{"table", "[project]\nname = \"x\"\n\n[tool.ty]\n", []bool{true, false}},
		{"subtable", "[tool.ty.rules]\nx = \"error\"\n", []bool{true, false}},
		{"array of tables", "[[tool.ty.overrides]]\ninclude = [\"a\"]\n", []bool{true, false}},
		{"both", "[tool.pyright]\n[tool.ty]\n", []bool{true, true}},
		{"spaces and quotes", "[ tool . \"ty\" ]\n", []bool{true, false}},
		{"dotted key under tool", "[tool]\nty.environment.python = \".venv\"\n", []bool{true, false}},
		{"dotted key at top", "tool.pyright.typeCheckingMode = \"basic\"\n", []bool{false, true}},
		{"other tool", "[tool.ruff]\nline-length = 100\n[tool.tyx]\n", []bool{false, false}},
		{"comment", "# [tool.ty]\n[tool.ruff] # [tool.pyright]\n", []bool{false, false}},
		{"string", "[tool.ruff]\nx = \"[tool.ty]\"\ny = '''\n[tool.ty]\n'''\nz = \"\"\"\n[tool.pyright]\n\"\"\"\n", []bool{false, false}},
		{"multiline array", "[project]\ndeps = [\n  \"a\",\n  # x\n  \"[tool.ty]\",\n]\n[tool.ty]\n", []bool{true, false}},
		{"inline table is not read", "tool = { ty = { x = 1 } }\n", []bool{false, false}},
		{"crlf", "[project]\r\nname = \"x\"\r\n[tool.ty]\r\n", []bool{true, false}},
	} {
		if got := tomlHasTables([]byte(tc.doc), paths); !slices.Equal(got, tc.want) {
			t.Errorf("%s: tomlHasTables = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// TestVersionRange は、版の範囲の読み方と、範囲に入るかの判定を確かめる。
//
// req: FR-395
func TestVersionRange(t *testing.T) {
	for _, tc := range []struct {
		rng, v string
		want   bool
	}{
		{">=7", "7.0.2", true},
		{">=7", "6.9.9", false},
		{">=7", "7.0.0-dev.20250101", false},
		{">=7.0.0-0", "7.0.0-dev.20250101", true},
		{"<7", "7.0.0-beta", true},
		{">=5 <7", "5.9.3", true},
		{">=5 <7", "7.0.0", false},
		{"<5 || >=7", "4.9.5", true},
		{"<5 || >=7", "5.0.0", false},
		{"<5 || >=7", "7.1.0", true},
		{"5.9.3", "5.9.3", true},
		{"=5.9", "5.9.3", false},
		{">7", "7.0.0+build", false},
		{"<=v7.1", "7.1.0", true},
		{">= 7", "7.0.2", true},
		{">= 5 < 7", "7.0.0", false},
		{"< 5 || >= 7", "4.0.0", true},
	} {
		r, err := parseVersionRange(tc.rng)
		if err != nil {
			t.Fatalf("parseVersionRange(%q): %v", tc.rng, err)
		}
		v, err := parseVersion(tc.v)
		if err != nil {
			t.Fatalf("parseVersion(%q): %v", tc.v, err)
		}
		if got := r.contains(v); got != tc.want {
			t.Errorf("%q contains %q = %v, want %v", tc.rng, tc.v, got, tc.want)
		}
	}
	for _, bad := range []string{"", "^7", "~7.1", ">=7.x", ">=7 ||", "7.0.0.1", ">=a", ">=", ">=7 <"} {
		if _, err := parseVersionRange(bad); err == nil {
			t.Errorf("parseVersionRange(%q): err = nil", bad)
		}
	}
}

// TestParseSettingsConditional は、同じファイルの種類に条件付きの候補を複数書けること、条件の無い候補が 2 つなら誤りにすること、
// 条件付きの候補だけでは既定の言語サーバーを外さないこと、条件と commandSearch の書き方の誤りを確かめる。
//
// req: FR-395, FR-396
func TestParseSettingsConditional(t *testing.T) {
	c, err := parseSettings(json.RawMessage(`{"servers": {
		"pyright": {"command": "pyright-langserver", "fileTypes": ["python"]},
		"ty": {"command": "ty", "fileTypes": ["python"], "commandSearch": "python",
			"when": {"toml": {"file": "pyproject.toml", "tables": {"tool.ty": true, "tool.pyright": false}}}},
		"basedpyright": {"command": "basedpyright", "fileTypes": ["python"],
			"when": {"toml": {"file": "pyproject.toml", "tables": {"tool.basedpyright": true}}}},
		"gopls-new": {"command": "gopls", "fileTypes": ["go"],
			"when": {"toml": {"file": "x.toml", "tables": {"a": true}}, "npm": {"package": "@scope/p", "version": ">=1 <2"}}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if c.byFileType["python"] != "pyright" || !slices.Equal(c.conditional["python"], []string{"basedpyright", "ty"}) {
		t.Errorf("python: byFileType %q, conditional %v", c.byFileType["python"], c.conditional["python"])
	}
	if c.byFileType["go"] != "go" || c.servers["go"] == nil || !slices.Equal(c.conditional["go"], []string{"gopls-new"}) {
		t.Errorf("go: byFileType %q, conditional %v; want the default go kept as the fallback", c.byFileType["go"], c.conditional["go"])
	}
	for _, bad := range []string{
		`{"a": {"command": "a", "fileTypes": ["x"]}, "b": {"command": "b", "fileTypes": ["x"]}}`,
		`{"a": {"command": "a", "when": {}}}`,
		`{"a": {"command": "a", "when": {"toml": {"file": "a/b.toml", "tables": {"x": true}}}}}`,
		`{"a": {"command": "a", "when": {"toml": {"file": "b.toml", "tables": {}}}}}`,
		`{"a": {"command": "a", "when": {"toml": {"file": "b.toml", "tables": {"tool.": true}}}}}`,
		`{"a": {"command": "a", "when": {"npm": {"package": "typescript", "version": "^7"}}}}`,
		`{"a": {"command": "a", "when": {"npm": {"package": "", "version": ">=7"}}}}`,
		`{"a": {"command": "a", "commandSearch": "venv"}}`,
	} {
		if _, err := parseSettings(json.RawMessage(`{"servers": ` + bad + `}`)); err == nil {
			t.Errorf("servers %s: err = nil", bad)
		}
	}
}

// waitEnv は、ログ path から、プロセス pid の "env" の行を待って返す。
func (h *host) waitEnv(path string, pid int) map[string]string {
	h.t.Helper()
	e := h.waitLogFile(path, "env", func(e logEntry) bool { return e.Kind == "env" && e.Pid == pid })
	return decode[map[string]string](h.t, e.Value)
}

// linkFakeLS は、h.dir の下の name に、fakels へのシンボリックリンクを作り、そのパスを返す。
func (h *host) linkFakeLS(name string) string {
	h.t.Helper()
	path := filepath.Join(h.dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		h.t.Fatal(err)
	}
	if err := os.Symlink(fakeLS, path); err != nil {
		h.t.Fatal(err)
	}
	return path
}

// write は、h.dir の下のファイル name に text を書く。途中のディレクトリも作る。
func (h *host) write(name, text string) {
	h.t.Helper()
	path := filepath.Join(h.dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		h.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		h.t.Fatal(err)
	}
}

// TestSelectByTOML は、pyproject.toml の宣言で pyright と ty を選ぶこと（オーナーの nvim の規則）を確かめる。
//
//   - uv のワークスペースのメンバー（宣言の無い pyproject.toml）のファイルは、ワークスペースの根の [tool.ty] に届いて ty を選ぶ
//   - ty は、仮想環境の bin から探した実行ファイルで、VIRTUAL_ENV に根の .venv を渡して起動する
//   - 両方の宣言があるプロジェクトと、宣言の無いプロジェクトは pyright を選び、ty を起動しない
//   - lsp.root の表示に、選んだ理由（どのファイルのどの宣言か）が出る
//
// req: FR-395, FR-396, FR-397
func TestSelectByTOML(t *testing.T) {
	t.Setenv("VIRTUAL_ENV", "")
	dir := t.TempDir()
	pyrightLog, tyLog := filepath.Join(dir, "pyright.log"), filepath.Join(dir, "ty.log")
	h := startHost(t, hostOptions{maxRestarts: -1, servers: map[string]any{
		"pyright": fakeServer(pyrightLog, []string{"python"}, map[string]any{"rootMarkers": []string{"pyproject.toml"}}),
		"ty": fakeServer(tyLog, []string{"python"}, map[string]any{
			"command":       "fakels-ty",
			"commandSearch": "python",
			"pythonVenvEnv": true,
			"rootMarkers":   []string{"pyproject.toml"},
			"when": map[string]any{"toml": map[string]any{
				"file": "pyproject.toml", "tables": map[string]bool{"tool.ty": true, "tool.pyright": false},
			}},
		}),
	}})
	h.write("ws/pyproject.toml", "[tool.uv.workspace]\nmembers = [\"pkg\"]\n\n[tool.ty.environment]\npython-version = \"3.12\"\n")
	h.write("ws/pkg/pyproject.toml", "[project]\nname = \"pkg\"\n")
	h.touch("ws/.venv/bin/python", 0o700)
	tyExe := h.linkFakeLS("ws/.venv/bin/fakels-ty")
	h.write("both/pyproject.toml", "[tool.ty]\n[tool.pyright]\n")
	h.write("none/pyproject.toml", "[project]\nname = \"none\"\n")

	m := h.openAs(1, "ws/pkg/m.py", "python", "m")
	_, pid := h.didOpenOf(tyLog, pathToURI(m))
	if got, want := h.rootURIOf(tyLog, pid), pathToURI(filepath.Join(h.dir, "ws/pkg")); got != want {
		t.Errorf("rootUri of ty = %q, want %q", got, want)
	}
	env := h.waitEnv(tyLog, pid)
	if env["virtualEnv"] != filepath.Join(h.dir, "ws/.venv") || env["exe"] != tyExe {
		t.Errorf("ty env = %v, want VIRTUAL_ENV %s and exe %s", env, filepath.Join(h.dir, "ws/.venv"), tyExe)
	}
	if res := h.runRoot(1, ""); !res.OK {
		t.Fatalf("lsp.root = %+v", res)
	}
	msg := receive(t, h.msgs, "message/show")
	for _, want := range []string{"条件に合った", filepath.Join(h.dir, "ws/pyproject.toml"), "[tool.ty]", "VIRTUAL_ENV に " + filepath.Join(h.dir, "ws/.venv")} {
		if !strings.Contains(msg.Text, want) {
			t.Errorf("lsp.root message = %q, want %q in it", msg.Text, want)
		}
	}

	b := h.openAs(2, "both/b.py", "python", "b")
	h.didOpenOf(pyrightLog, pathToURI(b))
	if res := h.runRoot(2, ""); !res.OK {
		t.Fatalf("lsp.root = %+v", res)
	}
	if msg := receive(t, h.msgs, "message/show"); !strings.Contains(msg.Text, "pyright") || !strings.Contains(msg.Text, "条件付きの候補に合わなかった") ||
		!strings.Contains(msg.Text, "[tool.pyright] と [tool.ty]") {
		t.Errorf("lsp.root message of pyright = %q", msg.Text)
	}
	n := h.openAs(3, "none/n.py", "python", "n")
	h.didOpenOf(pyrightLog, pathToURI(n))

	// ty を起動したのは ws/pkg の 1 つだけで、pyright は ws/pkg のファイルを受け取らない。
	time.Sleep(100 * time.Millisecond)
	if pids := startedPids(tyLog); len(pids) != 1 {
		t.Errorf("ty processes = %v, want 1", pids)
	}
	for _, e := range readLogFile(pyrightLog) {
		if e.Kind == lspDidOpen && decode[didOpenParams](t, e.Value).TextDocument.URI == pathToURI(m) {
			t.Errorf("pyright received %s", m)
		}
	}
}

// TestReselectOnMarkers は、node_modules の無い worktree で開いたファイル（vtsls を選ぶ）が、依存を入れた後も、
// :e! に当たる buffer/open の送り直しと新しく開くファイルでは vtsls のまま（結果を覚えている）で、
// lsp.root --markers を打つと、呼んだバッファと同じ根の vtsls のバッファ（.ts と .tsx）が tsgo へ移り、
// languageId を tsgo の設定で作り直し、受け持ちの無くなった vtsls を止め、lsp.root の理由が新しいものになることを確かめる。
// 同じ根の別の言語サーバーのバッファ（.json）と、別の根の vtsls のバッファは動かさないことも確かめる。
//
// req: FR-395
func TestReselectOnMarkers(t *testing.T) {
	dir := t.TempDir()
	vtslsLog, tsgoLog, jsonLog := filepath.Join(dir, "vtsls.log"), filepath.Join(dir, "tsgo.log"), filepath.Join(dir, "json.log")
	ts := []string{"typescript", "typescriptreact"}
	h := startHost(t, hostOptions{maxRestarts: -1, servers: map[string]any{
		"vtsls": fakeServer(vtslsLog, ts, map[string]any{"languageId": "x-vtsls"}),
		"tsgo": fakeServer(tsgoLog, ts, map[string]any{
			"command": "fakels-tsc", "commandSearch": "node",
			"when": map[string]any{"npm": map[string]any{"package": "typescript", "version": ">= 7.0.0-0"}},
		}),
		"jsonls": fakeServer(jsonLog, []string{"json"}, nil),
	}})
	h.touch("wt/.git", 0o600)
	h.write("wt/packages/new/package.json", "{}")
	h.write("wt/packages/other/package.json", "{}")
	a := h.openAs(1, "wt/packages/new/a.ts", "typescript", "a")
	_, vpid := h.didOpenOf(vtslsLog, pathToURI(a))
	// 同じ根の .tsx と、同じ根の別の言語サーバーの .json と、別の根の .ts。
	e := h.openAs(3, "wt/packages/new/e.tsx", "typescriptreact", "e")
	if _, pid := h.didOpenOf(vtslsLog, pathToURI(e)); pid != vpid {
		t.Errorf("e.tsx went to %d, want vtsls %d", pid, vpid)
	}
	j := h.openAs(4, "wt/packages/new/c.json", "json", "j")
	_, jpid := h.didOpenOf(jsonLog, pathToURI(j))
	o := h.openAs(5, "wt/packages/other/o.ts", "typescript", "o")
	_, opid := h.didOpenOf(vtslsLog, pathToURI(o))

	// 依存を入れる（pnpm install に当たる）。
	h.write("wt/packages/new/node_modules/typescript/package.json", `{"name": "typescript", "version": "7.0.2"}`)
	h.linkFakeLS("wt/packages/new/node_modules/.bin/fakels-tsc")

	// 送り直しと新しく開くファイルでは選び直さない。
	if err := h.conn.Notify(ext.MethodBufferOpen, ext.BufferOpenParams{Buffer: 1, Path: a, FileType: "typescript", Version: 1, Text: "a"}); err != nil {
		t.Fatal(err)
	}
	b := h.openAs(2, "wt/packages/new/b.ts", "typescript", "b")
	if _, pid := h.didOpenOf(vtslsLog, pathToURI(b)); pid != vpid {
		t.Errorf("b.ts went to %d, want vtsls %d", pid, vpid)
	}

	if res := h.runRoot(2, rootArgMarkers); !res.OK {
		t.Fatalf("lsp.root --markers = %+v", res)
	}
	if msg := receive(t, h.msgs, "message/show"); !strings.Contains(msg.Text, "vtsls から tsgo に選び直し") || !strings.Contains(msg.Text, "バッファ 3 個") {
		t.Errorf("lsp.root --markers message = %q", msg.Text)
	}
	for p, lang := range map[string]string{a: "typescript", b: "typescript", e: "typescriptreact"} {
		open, _ := h.didOpenOf(tsgoLog, pathToURI(p))
		if open.TextDocument.LanguageID != lang {
			t.Errorf("languageId of %s in tsgo = %q, want %s", p, open.TextDocument.LanguageID, lang)
		}
	}
	h.waitLogFile(vtslsLog, "shutdown of vtsls", func(e logEntry) bool { return e.Kind == lspShutdown && e.Pid == vpid })
	// 別の言語サーバーの .json と、別の根の vtsls は動かさない。
	time.Sleep(100 * time.Millisecond)
	for _, en := range readLogFile(jsonLog) {
		if en.Kind == lspShutdown || en.Kind == lspDidClose || en.Pid != jpid {
			t.Errorf("jsonls was touched: %s by %d", en.Kind, en.Pid)
		}
	}
	for _, en := range readLogFile(vtslsLog) {
		if en.Pid == opid && (en.Kind == lspShutdown || en.Kind == lspDidClose) {
			t.Errorf("vtsls of the other root received %s", en.Kind)
		}
	}
	for _, en := range readLogFile(tsgoLog) {
		if en.Kind == lspDidOpen && decode[didOpenParams](t, en.Value).TextDocument.URI == pathToURI(o) {
			t.Errorf("o.ts of the other root moved to tsgo")
		}
	}
	if res := h.runRoot(1, ""); !res.OK {
		t.Fatalf("lsp.root = %+v", res)
	}
	if msg := receive(t, h.msgs, "message/show"); !strings.Contains(msg.Text, "tsgo") || !strings.Contains(msg.Text, "条件に合った") {
		t.Errorf("lsp.root message after reselecting = %q", msg.Text)
	}
}

// TestSelectByNPM は、node_modules の typescript の版で言語サーバーを選び、選んだ言語サーバーを
// pnpm のワークスペースのメンバーの node_modules/.bin の実行ファイルで起動することを確かめる。
// 条件付きの候補がどれも合わず、条件の無い候補も無いファイルの種類では、言語サーバーを起動しないことも確かめる。
//
// req: FR-395, FR-396
func TestSelectByNPM(t *testing.T) {
	dir := t.TempDir()
	vtslsLog, tsgoLog, onlyLog := filepath.Join(dir, "vtsls.log"), filepath.Join(dir, "tsgo.log"), filepath.Join(dir, "only.log")
	ts7 := map[string]any{"npm": map[string]any{"package": "typescript", "version": ">=7"}}
	h := startHost(t, hostOptions{maxRestarts: -1, servers: map[string]any{
		"vtsls": fakeServer(vtslsLog, []string{"typescript"}, nil),
		"tsgo": fakeServer(tsgoLog, []string{"typescript"}, map[string]any{
			"command": "fakels-tsc", "commandSearch": "node", "when": ts7,
		}),
		"only": fakeServer(onlyLog, []string{"javascript"}, map[string]any{"when": ts7}),
	}})
	h.touch("repo/.git", 0o600)
	h.write("repo/package.json", "{}")
	h.write("repo/packages/new/package.json", "{}")
	h.write("repo/packages/new/node_modules/typescript/package.json", `{"name": "typescript", "version": "7.0.2"}`)
	tscExe := h.linkFakeLS("repo/packages/new/node_modules/.bin/fakels-tsc")
	h.write("repo/packages/old/package.json", "{}")
	h.write("repo/packages/old/node_modules/typescript/package.json", `{"name": "typescript", "version": "5.9.3"}`)

	a := h.openAs(1, "repo/packages/new/src/a.ts", "typescript", "a")
	_, pid := h.didOpenOf(tsgoLog, pathToURI(a))
	if env := h.waitEnv(tsgoLog, pid); env["exe"] != tscExe {
		t.Errorf("tsgo exe = %q, want %q", env["exe"], tscExe)
	}
	if res := h.runRoot(1, ""); !res.OK {
		t.Fatalf("lsp.root = %+v", res)
	}
	if msg := receive(t, h.msgs, "message/show"); !strings.Contains(msg.Text, "7.0.2 が >=7 に入る") {
		t.Errorf("lsp.root message = %q", msg.Text)
	}
	o := h.openAs(2, "repo/packages/old/o.ts", "typescript", "o")
	h.didOpenOf(vtslsLog, pathToURI(o))

	// javascript の候補は条件付きの only だけで、typescript 5 のメンバーでは合わないので、言語サーバーを使わない。
	h.openAs(3, "repo/packages/old/j.js", "javascript", "j")
	if res := h.runRoot(3, ""); res.OK {
		t.Errorf("lsp.root on a buffer without a language server = %+v", res)
	}
	receive(t, h.msgs, "message/show")
	if pids := startedPids(onlyLog); len(pids) != 0 {
		t.Errorf("only was started: %v", pids)
	}
}
