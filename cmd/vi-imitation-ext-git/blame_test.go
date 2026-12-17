package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// commitAs は、テストの一時のリポジトリ dir の変更をすべて、作者 author、日時 date、メッセージ msg でコミットし、コミットの名前を返す。
// msg はファイルで渡すので、不正な UTF-8 と制御文字を含んでよい。
func commitAs(t *testing.T, dir, author, date, msg string) string {
	t.Helper()
	f := filepath.Join(t.TempDir(), "msg")
	if err := os.WriteFile(f, []byte(msg), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "add", "-A")
	cmd := exec.Command("git", "commit", "-q", "--cleanup=verbatim", "-F", f) //nolint:gosec // テストの一時のリポジトリで git を実行する
	cmd.Dir = dir
	cmd.Env = append(testGitEnv(), "GIT_AUTHOR_NAME="+author, "GIT_AUTHOR_DATE="+date)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git commit: %v\n%s", err, out)
	}
	return gitOut(t, dir, "rev-parse", "HEAD")
}

// mustBlame は、blameLine の結果を返す。誤りならテストを落とす。
func mustBlame(t *testing.T, path, contents string, line int) lineBlame {
	t.Helper()
	b, err := blameLine(context.Background(), path, contents, line)
	if err != nil {
		t.Fatalf("blameLine(%d): %v", line, err)
	}
	return b
}

// カーソル行を最後に変えたコミットの、作者、作者の時間帯の日時、1 行目、パスを返す。
// 保存していない行の追加と削除があっても、渡した中身の行の番号で引け、足した行はまだコミットしていない行になる。
//
// req: FR-441
func TestBlameLine(t *testing.T) {
	isolateGit(t)
	dir := t.TempDir()
	runGit(t, dir, "init", "-q", "-b", "main")
	writeTestFiles(t, dir, map[string]string{"sub/a.txt": "one\ntwo\nthree\n"})
	first := commitAs(t, dir, "Alice", "2026-01-02T03:04:05+0900", "first\n")
	writeTestFiles(t, dir, map[string]string{"sub/a.txt": "one\nTWO\nthree\n"})
	second := commitAs(t, dir, "Bob", "2026-12-17T10:20:30-0430", "second\n\nbody\n")
	path := filepath.Join(dir, "sub", "a.txt")

	b := mustBlame(t, path, "one\nTWO\nthree\n", 1)
	if b.Commit != second || b.Author != "Bob" || b.Summary != "second" || b.Filename != "sub/a.txt" || b.Uncommitted() {
		t.Errorf("2 行目 = %+v, want %s の Bob", b, second)
	}
	if got := b.AuthorTime.Format(time.RFC3339); got != "2026-12-17T10:20:30-04:30" {
		t.Errorf("AuthorTime = %s", got)
	}
	if b.Dir != filepath.Dir(path) {
		t.Errorf("Dir = %s", b.Dir)
	}

	// 保存していない変更: 先頭に行を足し、TWO の行を消した。three（3 行目）は Alice の最初のコミットのままである。
	unsaved := "new\none\nthree\n"
	if b := mustBlame(t, path, unsaved, 2); b.Commit != first || b.Author != "Alice" {
		t.Errorf("保存していない変更の 3 行目 = %+v, want %s の Alice", b, first)
	}
	if b := mustBlame(t, path, unsaved, 0); !b.Uncommitted() {
		t.Errorf("足した行 = %+v, want まだコミットしていない行", b)
	}
	// 書き出したときの全文（末尾の改行を含む）で渡せば、最後の行はコミットの行である。
	if b := mustBlame(t, path, "one\nTWO\nthree\n", 2); b.Commit != first {
		t.Errorf("最後の行 = %+v, want %s", b, first)
	}
}

// countBlames は、このテストの間の git blame の実行の回数を数える。
func countBlames(t *testing.T) *int {
	t.Helper()
	n := new(int)
	orig := runBlame
	runBlame = func(ctx context.Context, dir, base, contents string, line int) (lineBlame, error) {
		*n++
		return orig(ctx, dir, base, contents, line)
	}
	t.Cleanup(func() { runBlame = orig })
	return n
}

// 最後の行は、ファイルの末尾の改行の有無だけが HEAD と違っても、コミットの行になる（PR #708 のレビューの必須 1）。
//
//   - (a) HEAD に末尾の改行が無く、バッファは改行を足す（fixendofline が真の既定）
//   - (b) HEAD に末尾の改行があり、バッファは改行を足さない（nofixendofline と noeol）
//   - (c) 最後の行の文字を書き換えたか、最後に行を足したなら、まだコミットしていない行である
//   - (d) 最後でない行は、まだコミットしていない行でも、2 回目の blame を実行しない
//
// req: FR-441
func TestBlameLineFinalNewline(t *testing.T) {
	isolateGit(t)
	dir := newRepo(t, map[string]string{"noeol.txt": "x\ny", "eol.txt": "x\ny\n"})
	noeol, eol := filepath.Join(dir, "noeol.txt"), filepath.Join(dir, "eol.txt")
	n := countBlames(t)
	for _, c := range []struct {
		name, path, contents string
		line                 int
		uncommitted          bool
		blames               int
	}{
		{"(a) 改行の無いファイルに改行を足した", noeol, "x\ny\n", 1, false, 2},
		{"(a) 改行の無いファイルをそのまま", noeol, "x\ny", 1, false, 1},
		{"(b) 改行のあるファイルから改行を除いた", eol, "x\ny", 1, false, 2},
		{"(b) 改行のあるファイルをそのまま", eol, "x\ny\n", 1, false, 1},
		{"(c) 最後の行を書き換えた（改行を足す）", noeol, "x\nY\n", 1, true, 2},
		{"(c) 最後の行を書き換えた（改行を足さない）", eol, "x\nY", 1, true, 2},
		{"(c) 最後に行を足した", noeol, "x\ny\nz\n", 2, true, 2},
		{"(c) 最後に行を足した（改行を足さない）", eol, "x\ny\nz", 2, true, 2},
		{"(d) 最後でない行を書き換えた", noeol, "X\ny\n", 0, true, 1},
		{"(d) 最後でない行を書き換えた（改行のあるファイル）", eol, "X\ny", 0, true, 1},
	} {
		*n = 0
		b := mustBlame(t, c.path, c.contents, c.line)
		if b.Uncommitted() != c.uncommitted || (!c.uncommitted && b.Summary != "init") {
			t.Errorf("%s: %+v, want まだコミットしていない = %v", c.name, b, c.uncommitted)
		}
		if *n != c.blames {
			t.Errorf("%s: git blame の回数 = %d, want %d", c.name, *n, c.blames)
		}
	}
}

// 期限を過ぎた git blame は、git の文言（signal: killed）でなく、期限を過ぎたことを知らせる（PR #708 のレビューの推奨 1）。
// git.diffHead の HEAD の版の読み方の誤りの文は、期限を過ぎても今までと同じ git の文言である。
//
// req: FR-441
func TestBlameLineTimeout(t *testing.T) {
	isolateGit(t)
	dir := newRepo(t, map[string]string{"a.txt": "a\n"})
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git が無い")
	}
	bin := t.TempDir()
	// blame と cat-file のときだけ眠る git。exec で置き換えるので、止めると sleep が終わる。
	script := "#!/bin/sh\nfor a in \"$@\"; do case \"$a\" in blame|cat-file) exec sleep 5;; esac; done\nexec '" + realGit + "' \"$@\"\n"
	if err = os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o700); err != nil { //nolint:gosec // テストの一時ディレクトリに、偽の git を置く
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	orig := gitTimeout
	gitTimeout = 300 * time.Millisecond
	t.Cleanup(func() { gitTimeout = orig })

	_, err = blameLine(context.Background(), filepath.Join(dir, "a.txt"), "a\n", 0)
	if want := "git blame が 300ms 以内に終わらないので、a.txt を blame できません"; err == nil || err.Error() != want {
		t.Errorf("blame の期限切れ = %v, want %q", err, want)
	}
	_, err = readHead(context.Background(), filepath.Join(dir, "a.txt"))
	if want := "HEAD の a.txt を読めません（signal: killed）"; err == nil || err.Error() != want {
		t.Errorf("HEAD の版の期限切れ = %v, want %q（今までと同じ文）", err, want)
	}
}

// 改行が CRLF のファイル（.gitattributes の eol=crlf）も、作業ツリーと同じ CRLF の中身で渡せば、変えていない行はコミットの行になる。
//
// req: FR-441
func TestBlameLineCRLF(t *testing.T) {
	isolateGit(t)
	dir := newRepo(t, map[string]string{".gitattributes": "*.crlf text eol=crlf\n", "w.crlf": "one\ntwo\n"})
	if b := mustBlame(t, filepath.Join(dir, "w.crlf"), "one\r\ntwo\r\n", 1); b.Uncommitted() || b.Summary != "init" {
		t.Errorf("CRLF の 2 行目 = %+v, want init のコミット", b)
	}
}

// 本体の環境に GIT_DIR などが残っていても、ファイルを含むリポジトリで blame する。worktree の中のファイルは、その worktree で blame する。
//
// req: FR-441
func TestBlameLineRepoEnvAndWorktree(t *testing.T) {
	isolateGit(t)
	dir := newRepo(t, map[string]string{"a.txt": "main\n"})
	wt := filepath.Join(t.TempDir(), "wt")
	runGit(t, dir, "worktree", "add", "-q", "-b", "topic", wt)
	writeTestFiles(t, wt, map[string]string{"a.txt": "topic\n"})
	topic := commitAs(t, wt, "Carol", "2026-12-01T00:00:00+0000", "topic\n")

	other := newRepo(t, map[string]string{"a.txt": "other\n"})
	t.Setenv("GIT_DIR", filepath.Join(other, ".git"))
	t.Setenv("GIT_WORK_TREE", other)
	t.Setenv("GIT_INDEX_FILE", filepath.Join(other, ".git", "index"))
	if b := mustBlame(t, filepath.Join(wt, "a.txt"), "topic\n", 0); b.Commit != topic || b.Author != "Carol" {
		t.Errorf("worktree の行 = %+v, want %s の Carol", b, topic)
	}
	if b := mustBlame(t, filepath.Join(dir, "a.txt"), "main\n", 0); b.Summary != "init" {
		t.Errorf("主の作業ツリーの行 = %+v, want init", b)
	}
}

// 使えないときは、画面に出せる日本語の理由を返す。
//
// req: FR-441
func TestBlameLineErrors(t *testing.T) {
	isolateGit(t)
	ctx := context.Background()
	dir := newRepo(t, map[string]string{"a.txt": "a\n"})
	writeTestFiles(t, dir, map[string]string{"untracked.txt": "u\n"})
	empty := t.TempDir()
	runGit(t, empty, "init", "-q", "-b", "main")
	writeTestFiles(t, empty, map[string]string{"added.txt": "x\n"})
	runGit(t, empty, "add", "added.txt")
	outside := t.TempDir()
	bare := filepath.Join(t.TempDir(), "bare.git")
	runGit(t, dir, "clone", "-q", "--bare", dir, bare)

	for _, c := range []struct {
		name, path, contents, msg string
	}{
		{"追跡していない", filepath.Join(dir, "untracked.txt"), "u\n", "untracked.txt は git が追跡していないファイルなので、blame できません"},
		{"リポジトリの外", filepath.Join(outside, "x.txt"), "x\n", "git の作業ツリーの中のファイルではありません（"},
		{".git の中", filepath.Join(dir, ".git", "HEAD"), "ref: refs/heads/main\n", "git の作業ツリーの中のファイルではありません（.git の中か、bare のリポジトリです）"},
		{"bare のリポジトリ", filepath.Join(bare, "HEAD"), "ref: refs/heads/main\n", "git の作業ツリーの中のファイルではありません（.git の中か、bare のリポジトリです）"},
		{"コミットの無いリポジトリ", filepath.Join(empty, "added.txt"), "x\n", "まだコミットの無いリポジトリなので、added.txt を blame できません"},
		{"空のファイル", filepath.Join(dir, "a.txt"), "", "1 行目は、ファイルの行ではないので blame できません"},
	} {
		_, err := blameLine(ctx, c.path, c.contents, 0)
		if err == nil || !strings.Contains(err.Error(), c.msg) {
			t.Errorf("%s: %v, want %q を含む", c.name, err, c.msg)
		}
	}

	// git が無いときは、そのことを返す。
	t.Setenv("PATH", t.TempDir())
	if _, err := blameLine(ctx, filepath.Join(dir, "a.txt"), "a\n", 0); err == nil || err.Error() != "git のコマンドが見つかりません" {
		t.Errorf("git が無い: %v", err)
	}
}

// 索引に足しただけ（まだコミットしていない）のファイルの行は、まだコミットしていない行である。
//
// req: FR-441
func TestBlameLineStaged(t *testing.T) {
	isolateGit(t)
	dir := newRepo(t, map[string]string{"a.txt": "a\n"})
	writeTestFiles(t, dir, map[string]string{"staged.txt": "s\n"})
	runGit(t, dir, "add", "staged.txt")
	if b := mustBlame(t, filepath.Join(dir, "staged.txt"), "s\n", 0); !b.Uncommitted() {
		t.Errorf("索引に足しただけの行 = %+v, want まだコミットしていない行", b)
	}
}

// コミットの短い名前とメッセージの全文（複数の段落）を読み、ポップアップの本文にする。
// 作者とメッセージの不正な UTF-8 は U+FFFD に替え、制御文字と長い行はそのまま渡す。
//
// req: FR-441
func TestBlameTextFromRepo(t *testing.T) {
	isolateGit(t)
	dir := t.TempDir()
	runGit(t, dir, "init", "-q", "-b", "main")
	writeTestFiles(t, dir, map[string]string{"a.txt": "a\n"})
	long := strings.Repeat("長い行 ", 200)
	msg := "subject \x1b[31mred\n\nparagraph 1\n" + long + "\n\nparagraph \xff 2\n\n\n"
	commit := commitAs(t, dir, "Dan \xfe\x1b", "2026-12-17T09:08:07+0900", msg)

	b := mustBlame(t, filepath.Join(dir, "a.txt"), "a\n", 0)
	c, err := readCommit(context.Background(), b.Dir, b.Commit)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(commit, c.Short) || len(c.Short) < 7 {
		t.Errorf("Short = %q, want %s の先頭", c.Short, commit)
	}
	// git 2.43.0 は、UTF-8 でない作者とメッセージを Latin-1 とみなして UTF-8 に直して出し（\xfe は þ になる）、作者の制御文字を落とす。
	// どの版の git でも壊れないことを確かめるため、ここでは不正なバイトの替え方を決め打ちにせず、UTF-8 として正しいことを見る。
	got := blameText(b, c)
	if !utf8.ValidString(got) {
		t.Errorf("blameText が不正な UTF-8 を含む: %q", got)
	}
	if !strings.HasPrefix(got, c.Short+"  Dan ") || !strings.HasSuffix(got, " 2") ||
		!strings.Contains(got, "  2026-12-17 09:08 +0900\n\nsubject \x1b[31mred\n\nparagraph 1\n"+long+"\n\nparagraph ") {
		t.Errorf("blameText = %q", got)
	}
}

// まだコミットしていない行は、そのことだけを出す。メッセージが空のコミットは、1 行目だけを出す。
//
// req: FR-441
func TestBlameText(t *testing.T) {
	at := time.Date(2026, 12, 17, 1, 2, 3, 0, time.FixedZone("", -(4*60+30)*60))
	if got := blameText(lineBlame{Commit: strings.Repeat("0", 40)}, commitInfo{}); got != uncommittedText {
		t.Errorf("まだコミットしていない行 = %q", got)
	}
	b := lineBlame{Commit: strings.Repeat("a", 40), Author: "Eve", AuthorTime: at}
	if got := blameText(b, commitInfo{Short: "aaaaaaa"}); got != "aaaaaaa  Eve  2026-12-17 01:02 -0430" {
		t.Errorf("メッセージが空 = %q", got)
	}
	// 作者とメッセージの不正な UTF-8 は U+FFFD に替え、制御文字はそのまま渡す。
	b.Author = "E\xffve\x01"
	if got, want := blameText(b, commitInfo{Short: "aaaaaaa", Message: "s\x1b\xfe\n\nb\xc3"}),
		"aaaaaaa  E�ve\x01  2026-12-17 01:02 -0430\n\ns\x1b�\n\nb�"; got != want {
		t.Errorf("不正な UTF-8 = %q, want %q", got, want)
	}
}

func TestParseBlamePorcelain(t *testing.T) {
	out := "0123456789abcdef0123456789abcdef01234567 3 3 1\n" +
		"author A B\nauthor-mail <a@b>\nauthor-time 1797471277\nauthor-tz -0130\n" +
		"committer C\nsummary  s  u m \nboundary\nprevious 1111111111111111111111111111111111111111 old.txt\nfilename new name.txt\n\tline\n"
	b, err := parseBlamePorcelain([]byte(out))
	if err != nil {
		t.Fatal(err)
	}
	if b.Author != "A B" || b.AuthorMail != "<a@b>" || b.Summary != " s  u m " || b.Filename != "new name.txt" {
		t.Errorf("parse = %+v", b)
	}
	if _, off := b.AuthorTime.Zone(); off != -90*60 || b.AuthorTime.Unix() != 1797471277 {
		t.Errorf("AuthorTime = %v", b.AuthorTime)
	}
	for _, bad := range []string{"", "fatal: x\n", "zzzz 1 1 1\n"} {
		if _, err := parseBlamePorcelain([]byte(bad)); err == nil {
			t.Errorf("%q: 誤りにならない", bad)
		}
	}
}

func TestZoneOf(t *testing.T) {
	for _, c := range []struct {
		tz  string
		off int
	}{{"+0900", 9 * 3600}, {"-0430", -(4*3600 + 30*60)}, {"+0000", 0}, {"", 0}, {"0900", 0}, {"+09x0", 0}} {
		if _, off := time.Unix(0, 0).In(zoneOf(c.tz)).Zone(); off != c.off {
			t.Errorf("zoneOf(%q) の差 = %d, want %d", c.tz, off, c.off)
		}
	}
}
