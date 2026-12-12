package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/tsparser"
)

// EnvTestGrammar は、描画のテストが使う tree-sitter-markdown の手元の git のリポジトリ（絶対パス）を渡す環境変数である。
// リポジトリは、既定の版（defaultGrammarVersion のコミット）を含む。無ければ、実物の文法の要るテストを飛ばす。
// テストはネットワークを使わない。CI は make check の前にリポジトリを取得してキャッシュする（.github/workflows/ci.yml）。
const EnvTestGrammar = "VI_IMITATION_TEST_MARKDOWN_GRAMMAR"

// gitTestEnv は、テストの取得元のリポジトリを作る git の環境である（利用者の git の設定を読まない）。
var gitTestEnv = []string{
	"GIT_CONFIG_GLOBAL=/dev/null",
	"GIT_CONFIG_NOSYSTEM=1",
	"GIT_AUTHOR_NAME=test",
	"GIT_AUTHOR_EMAIL=test@example.com",
	"GIT_COMMITTER_NAME=test",
	"GIT_COMMITTER_EMAIL=test@example.com",
}

// testDir は、TestMain が作るテストの一時ディレクトリである。
var testDir string

// TestMain は、XDG_CONFIG_HOME と XDG_DATA_HOME を一時ディレクトリに向けてからテストを動かす。
// 既定の置き場所（defaultGrammarEnv）が、利用者の文法の置き場所に触れないようにする。
func TestMain(m *testing.M) {
	os.Exit(runTests(m))
}

func runTests(m *testing.M) int {
	dir, err := os.MkdirTemp("", "markdown-test-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer os.RemoveAll(dir) //nolint:errcheck // テストの一時ディレクトリの後始末
	testDir = dir
	for k, v := range map[string]string{"XDG_CONFIG_HOME": filepath.Join(dir, "config"), "XDG_DATA_HOME": filepath.Join(dir, "data")} {
		if err := os.Setenv(k, v); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
	}
	return m.Run()
}

var (
	grammarsOnce sync.Once
	testLangs    grammars
	errGrammars  error
)

// realGrammar は、実物の文法の取得元（EnvTestGrammar）と、それをビルドしておく置き場所を返す。無ければテストを飛ばす。
func realGrammar(tb testing.TB) (tsparser.Env, grammarSource) {
	tb.Helper()
	repo := os.Getenv(EnvTestGrammar)
	if repo == "" {
		tb.Skipf("%s が無いので、tree-sitter-markdown の文法の要るテストを飛ばす", EnvTestGrammar)
	}
	env := tsparser.Env{
		DataDir: filepath.Join(testDir, "grammar"), LockPath: filepath.Join(testDir, "grammar", "lock.json"),
		Env: gitTestEnv, FetchTimeout: time.Minute, BuildTimeout: 5 * time.Minute,
	}
	return env, grammarSource{repo: repo, version: defaultGrammarVersion, compiler: defaultCompiler}
}

// testGrammars は、実物の文法を（初めの 1 回だけビルドして）読み込んで返す。EnvTestGrammar が無ければテストを飛ばす。
func testGrammars(tb testing.TB) grammars {
	tb.Helper()
	env, src := realGrammar(tb)
	grammarsOnce.Do(func() {
		testLangs, errGrammars = prepareGrammars(context.Background(), env, src, func(ext.ProgressReportParams) {}, func(string, ...any) {})
	})
	if errGrammars != nil {
		tb.Fatalf("文法を用意できない: %v", errGrammars)
	}
	return testLangs
}

// fakeGrammarRepo は、実物の文法の代わりに、go.mod に既にある tree-sitter-json の文法を、
// tree-sitter-markdown と同じ並び（tree-sitter-markdown/src と tree-sitter-markdown-inline/src）に置いた手元のリポジトリを作り、
// その絶対パスと、コミットのハッシュを返す。取得とビルドの流れ（進み具合、ロックファイル、2 回目の読み込み、失敗）を、
// ネットワークも実物の文法も使わずに確かめるのに使う（tree-sitter の拡張機能のテストと同じ形）。
func fakeGrammarRepo(t *testing.T) (string, string) {
	t.Helper()
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/tree-sitter/tree-sitter-json").Output()
	if err != nil {
		t.Fatalf("tree-sitter-json のモジュールが見つからない: %v", err)
	}
	g := strings.TrimSpace(string(out))
	dir := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...) //nolint:gosec // G204: テストの取得元を作る git の引数はテストが組み立てたもの
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), gitTestEnv...)
		b, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, b)
		}
		return strings.TrimSpace(string(b))
	}
	git("init", "--quiet", "--initial-branch=main")
	for _, sub := range []string{blockGrammarPath, inlineGrammarPath} {
		for _, f := range []string{"src/parser.c", "src/grammar.json", "src/tree_sitter/parser.h", "src/tree_sitter/alloc.h", "src/tree_sitter/array.h", "queries/highlights.scm"} {
			data, err := os.ReadFile(filepath.Join(g, f))
			if err != nil {
				t.Fatal(err)
			}
			p := filepath.Join(dir, sub, f)
			if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, data, 0o600); err != nil { //nolint:gosec // G703: テストの一時ディレクトリの中に、テストが決めた名前で書く
				t.Fatal(err)
			}
		}
	}
	git("add", "-A")
	git("commit", "--quiet", "-m", "grammar")
	return dir, git("rev-parse", "HEAD")
}

// connectFake は、手元のリポジトリ repo の版 version を取得元にし、置き場所を dataDir にした拡張機能につなぐ。
func connectFake(t *testing.T, dataDir, repo, version string) *host {
	t.Helper()
	return connectWith(t, ext.APIVersion, "", func(x *extension) {
		x.grammarEnv = tsparser.Env{
			DataDir: dataDir, LockPath: filepath.Join(dataDir, "lock.json"), Env: gitTestEnv,
			FetchTimeout: time.Minute, BuildTimeout: 5 * time.Minute,
		}
		x.grammarSourceOverride = &grammarSource{repo: repo, version: version, compiler: defaultCompiler}
	})
}

// TestMakefileGrammarCommit は、テストのために取得する文法のコミット（Makefile の MARKDOWN_TEST_GRAMMAR_COMMIT と CI のキャッシュの鍵）が、
// 拡張機能の既定の版と同じことを確かめる。版を上げたときの直し忘れを見つける。
func TestMakefileGrammarCommit(t *testing.T) {
	for _, path := range []string{"../../Makefile", "../../.github/workflows/ci.yml"} {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(b), defaultGrammarVersion) {
			t.Errorf("%s に既定の版のコミット %s が無い", path, defaultGrammarVersion)
		}
	}
}

// TestGrammarFetchBuildAndReuse は、最初に Markdown のバッファを開いたときに 2 つの文法を取得してビルドし、進み具合を知らせ、
// ロックファイルにコミットを記録することと、次の起動ではビルドしたものを読み込むだけにすること（進み具合を出さない）を確かめる。
//
// req: FR-357, FR-401
func TestGrammarFetchBuildAndReuse(t *testing.T) {
	repo, commit := fakeGrammarRepo(t)
	dataDir := filepath.Join(t.TempDir(), "markdown")
	h := connectFake(t, dataDir, repo, commit)
	h.open(1, "markdown", "# a")
	h.mu.Lock()
	progress := h.progress
	msgs := h.msgs
	h.mu.Unlock()
	var begins []string
	for _, p := range progress {
		if p.Kind == ext.ProgressBegin {
			begins = append(begins, p.Message)
			if p.Title != grammarProgressTitle {
				t.Errorf("進み具合の表題 = %q, want %q", p.Title, grammarProgressTitle)
			}
		}
		if p.Kind == ext.ProgressEnd && p.Failed {
			t.Errorf("用意に失敗した: %+v", p)
		}
	}
	// 取得とビルドの段階ごとに始め直す（FR-401）。
	if want := []string{
		"パーサ markdown を取得している", "パーサ markdown をビルドしている（cc）",
		"パーサ markdown_inline を取得している", "パーサ markdown_inline をビルドしている（cc）",
	}; !slices.Equal(begins, want) {
		t.Errorf("進み具合の始まり = %q, want %q", begins, want)
	}
	// 百分率は、受信の間の report にだけある。
	if !slices.ContainsFunc(progress, func(p ext.ProgressReportParams) bool { return p.Percentage != nil }) ||
		slices.ContainsFunc(progress, func(p ext.ProgressReportParams) bool { return p.Percentage != nil && p.Kind != ext.ProgressReport }) {
		t.Errorf("進み具合 = %+v, want 受信の間だけの百分率", progress)
	}
	if len(msgs) != 0 {
		t.Errorf("知らせ = %+v, want 無し", msgs)
	}
	l, err := tsparser.ReadLock(filepath.Join(dataDir, "lock.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{blockGrammarName, inlineGrammarName} {
		if e := l.Parsers[name]; e.Commit != commit || e.Repo != repo {
			t.Errorf("ロックファイルの %s = %+v, want コミット %s", name, e, commit)
		}
	}
	// 次の起動は、取得もビルドもせずに読み込む（進み具合を出さない）。
	h2 := connectFake(t, dataDir, repo, commit)
	h2.open(1, "markdown", "# a")
	h2.mu.Lock()
	defer h2.mu.Unlock()
	if len(h2.progress) != 0 || len(h2.msgs) != 0 {
		t.Errorf("2 回目の起動の進み具合と知らせ = %+v %+v, want 無し", h2.progress, h2.msgs)
	}
}

// TestGrammarFetchedOnce は、2 つの文法を用意するときに、取得元からの取得が、版の書き方（コミットのハッシュとブランチ）によらず
// 問い合わせ 1 回と 1 コミットの取得 1 回だけになることと、強制終了で止まった前の取得の跡が残ったソースからも用意できることを確かめる。
//
// req: FR-357
func TestGrammarFetchedOnce(t *testing.T) {
	repo, commit := fakeGrammarRepo(t)
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	for _, version := range []string{commit, "main"} {
		dir := t.TempDir()
		// 引数を 1 行ずつ記録してから本物の git を実行する。
		script, log := filepath.Join(dir, "git"), filepath.Join(dir, "log")
		body := fmt.Sprintf("#!/bin/sh\necho \"$*\" >>'%s'\nexec '%s' \"$@\"\n", log, git)
		if err := os.WriteFile(script, []byte(body), 0o700); err != nil { //nolint:gosec // G306: テストが実行するスクリプト
			t.Fatal(err)
		}
		env := tsparser.Env{
			DataDir: filepath.Join(dir, "markdown"), LockPath: filepath.Join(dir, "markdown", "lock.json"), Git: script, Env: gitTestEnv,
			FetchTimeout: time.Minute, BuildTimeout: 5 * time.Minute,
		}
		// 全履歴の clone の途中で止まったソースの形にする。
		src := filepath.Join(env.DataDir, "src", blockGrammarName)
		for _, args := range [][]string{{"init", "--quiet", src}, {"-C", src, "remote", "add", "origin", repo}} {
			if out, err := exec.Command(git, args...).CombinedOutput(); err != nil { //nolint:gosec // G204: テストが組み立てた引数
				t.Fatalf("git %v: %v\n%s", args, err, out)
			}
		}
		stale := filepath.Join(src, ".git", "objects", "pack", "tmp_pack_abc123")
		if err := os.WriteFile(stale, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}

		grammar := grammarSource{repo: repo, version: version, compiler: defaultCompiler}
		if _, err := prepareGrammars(context.Background(), env, grammar, func(ext.ProgressReportParams) {}, t.Logf); err != nil {
			t.Fatalf("%s: %v", version, err)
		}
		data, err := os.ReadFile(log)
		if err != nil {
			t.Fatal(err)
		}
		var queries, fetches int
		for line := range strings.Lines(string(data)) {
			f := strings.Fields(line)
			switch {
			case slices.Contains(f, "ls-remote"):
				queries++
			case slices.Contains(f, "clone"), slices.Contains(f, "fetch") && slices.Contains(f, "origin"):
				fetches++
			}
		}
		if queries != 1 || fetches != 1 {
			t.Errorf("%s: 取得元への問い合わせ %d 回、取得 %d 回, want 1 回ずつ\n%s", version, queries, fetches, data)
		}
		if _, err := os.Stat(stale); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s: 前の取得の跡が残った: %v", version, err)
		}
	}
}

// TestGrammarFailure は、文法を用意できない（取得元が無い）ときに、素の Markdown のまま（何も描かずに）見せ、理由を 1 回だけ知らせ、
// 開き直しでは用意し直さないことと、コマンド markdown.render.toggle で用意し直すことを確かめる。
//
// req: FR-357
func TestGrammarFailure(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "no-such-repo")
	h := connectFake(t, filepath.Join(t.TempDir(), "markdown"), missing, defaultGrammarVersion)
	h.open(1, "markdown", "# a")
	h.open(2, "markdown", "# b")
	messages := func() []string {
		h.mu.Lock()
		defer h.mu.Unlock()
		var out []string
		for _, m := range h.msgs {
			out = append(out, m.Text)
		}
		return out
	}
	if got := messages(); len(got) != 1 || !strings.Contains(got[0], "文法を用意できない") || !strings.Contains(got[0], toggleCommand) {
		t.Fatalf("知らせ = %q, want 理由を 1 回", got)
	}
	if d, v := h.counts(); d != 0 || v != 0 {
		t.Errorf("用意できないのに描いた: %d, %d", d, v)
	}
	var res ext.CommandExecuteResult
	if err := h.call(ext.MethodCommandExecute, ext.CommandExecuteParams{ID: toggleCommand, Buffer: 1, Version: 1}, &res); err != nil || !res.OK {
		t.Fatalf("command/execute: %v %+v", err, res)
	}
	h.sync()
	if got := messages(); len(got) != 2 {
		t.Errorf("用意し直した後の知らせ = %q, want もう 1 回", got)
	}
}

// TestGrammarLateReady は、文法の用意ができる前に開いて編集したバッファを、用意ができた後に最新の全文で描くことを確かめる。
//
// req: FR-357, FR-358
func TestGrammarLateReady(t *testing.T) {
	env, src := realGrammar(t)
	testGrammars(t)
	release := make(chan struct{})
	h := connectWith(t, ext.APIVersion, "", func(x *extension) {
		x.grammarEnv = env
		x.grammarSourceOverride = &src
		// 用意の goroutine を、バッファを開いて編集し終えるまで止める。
		x.prepareHook = func() { <-release }
	})
	if err := h.conn.Notify(ext.MethodBufferOpen, ext.BufferOpenParams{Buffer: 1, FileType: "markdown", Version: 1, Text: "a"}); err != nil {
		t.Fatal(err)
	}
	if err := h.conn.Notify(ext.MethodBufferChange, ext.BufferChangeParams{Buffer: 1, FromVersion: 1, ToVersion: 2, Edits: []ext.Edit{
		{Range: ext.Range{Start: ext.Position{Line: 0, Byte: 0}, End: ext.Position{Line: 0, Byte: 0}}, Text: "# "},
	}}); err != nil {
		t.Fatal(err)
	}
	// ping の応答が届けば、ループは 2 つの通知を処理し終えている。解析の goroutine が複製を覚え終えるのを待つ。
	if err := h.call(ext.MethodPing, nil, nil); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(testTimeout)
	for {
		h.x.mu.Lock()
		n := len(h.x.pending) + len(h.x.waitingIDs)
		waiting := h.x.waitingIDs[1] && len(h.x.pending) == 0 && !h.x.busy
		h.x.mu.Unlock()
		if waiting || time.Now().After(deadline) {
			if !waiting {
				t.Fatalf("バッファが文法を待たない（%d）", n)
			}
			break
		}
		time.Sleep(time.Millisecond)
	}
	if d, v := h.counts(); d != 0 || v != 0 {
		t.Fatalf("文法の用意の前に描いた: %d, %d", d, v)
	}
	close(release)
	h.sync()
	decs, virts := h.last()
	if decs.Version != 2 || len(virts.VirtualTexts) == 0 || !strings.Contains(virts.VirtualTexts[0].Chunks[0].Text, "󰲡") {
		t.Errorf("用意ができた後の一覧: %+v %+v", decs, virts)
	}
}
