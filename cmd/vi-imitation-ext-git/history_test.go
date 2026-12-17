package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// historySummary は、更新履歴を「<件名> <当時のパス>」の列にする。消したコミットは「<件名> -<パス>」にする。
func historySummary(cs []historyCommit) []string {
	var out []string
	for _, c := range cs {
		mark := " "
		if c.Deleted {
			mark = " -"
		}
		out = append(out, c.Subject+mark+c.Path)
	}
	return out
}

// 更新履歴は、ファイルを変えたコミットを新しい順に、名前を変える前まで辿って読み、コミットごとに当時のパスを覚える。
// マージコミットは入らない（git 2.43.0 と、2026-12-17 の CI の git 2.56.1 で通った。git log --follow の出方による）。このテストの履歴は、マージした両側の枝が同じ名前（new.txt）のまま変えているので、両側のコミットが入る
// （名前の変更が片方の枝にあるときは TestReadFileHistoryRenameOnBranch）。
// 消して足し直したファイルは、消したコミットとその前の履歴も続けて入る。他のファイルだけを変えたコミットは入らない。
//
// req: FR-442
func TestReadFileHistory(t *testing.T) {
	isolateGit(t)
	dir := newRepo(t, map[string]string{"sub/old.txt": "a\nb\nc\nd\ne\n", "other.txt": "o\n"})
	writeTestFiles(t, dir, map[string]string{"sub/old.txt": "a\nB\nc\nd\ne\n"})
	commitAs(t, dir, "Alice", "2026-01-02T03:04:05+0900", "c2\n")
	runGit(t, dir, "mv", "sub/old.txt", "new.txt")
	commitAs(t, dir, "Bob", "2026-02-03T00:00:00+0000", "rename\n")
	writeTestFiles(t, dir, map[string]string{"other.txt": "O\n"})
	commitAs(t, dir, "Bob", "2026-02-04T00:00:00+0000", "other only\n")
	runGit(t, dir, "checkout", "-q", "-b", "side")
	writeTestFiles(t, dir, map[string]string{"new.txt": "A\nB\nc\nd\ne\n"})
	commitAs(t, dir, "Carol", "2026-03-01T00:00:00+0000", "side\n")
	runGit(t, dir, "checkout", "-q", "main")
	writeTestFiles(t, dir, map[string]string{"new.txt": "a\nB\nc\nd\nE\n"})
	commitAs(t, dir, "Dave", "2026-03-02T00:00:00+0000", "main\n")
	runGit(t, dir, "merge", "-q", "--no-edit", "side")
	runGit(t, dir, "rm", "-q", "new.txt")
	commitAs(t, dir, "Eve", "2026-04-01T00:00:00+0000", "delete\n")
	writeTestFiles(t, dir, map[string]string{"new.txt": "fresh\n"})
	commitAs(t, dir, "Eve", "2026-04-02T23:30:00-0500", "readd\n")

	h, err := readFileHistory(context.Background(), filepath.Join(dir, "new.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if h.Root != dir || h.Name != "new.txt" {
		t.Errorf("Root %q Name %q", h.Root, h.Name)
	}
	want := []string{"readd new.txt", "delete -new.txt", "main new.txt", "side new.txt", "rename new.txt", "c2 sub/old.txt", "init sub/old.txt"}
	if got := historySummary(h.Commits); !slices.Equal(got, want) {
		t.Errorf("履歴 = %q, want %q", got, want)
	}
	first := h.Commits[0]
	if first.Date != "2026-04-02" || first.Author != "Eve" || !isHexName(first.Hash) || !strings.HasPrefix(first.Hash, first.Short) {
		t.Errorf("最初のコミット = %+v（日付は作者の時間帯の日付）", first)
	}
	// 名前を変える前のコミットの版は、当時のパスで読める。
	text, err := readBlob(context.Background(), comparison{root: h.Root, rev: h.Commits[5].Hash, label: h.Commits[5].Short}, h.Commits[5].Path)
	if err != nil || text != "a\nB\nc\nd\ne" {
		t.Errorf("c2 の版 = %q, %v", text, err)
	}
}

// パスの * や : を pathspec の記法として読まず、利用者の git の設定（diff.relative、diff.renames、log.showSignature、color.ui）で
// 結果が変わらない。サブディレクトリのファイルは、作業ツリーの根からのパスで読む。worktree の中ではその worktree の履歴を読み、
// 本体の環境に残った GIT_DIR などを使わない。
//
// req: FR-442
func TestReadFileHistoryPathspecAndEnv(t *testing.T) {
	isolateGit(t)
	dir := newRepo(t, map[string]string{"d/a*.txt": "star\n", "d/ab.txt": "ab\n"})
	writeTestFiles(t, dir, map[string]string{"d/ab.txt": "AB\n"})
	commitAs(t, dir, "x", "2026-01-01T00:00:00+0000", "ab only\n")
	for _, kv := range [][2]string{{"diff.relative", "true"}, {"diff.renames", "false"}, {"log.showSignature", "true"}, {"color.ui", "always"}} {
		runGit(t, dir, "config", kv[0], kv[1])
	}
	h, err := readFileHistory(context.Background(), filepath.Join(dir, "d", "a*.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if got := historySummary(h.Commits); !slices.Equal(got, []string{"init d/a*.txt"}) {
		t.Errorf("a*.txt の履歴 = %q", got)
	}

	runGit(t, dir, "branch", "feature")
	wt := filepath.Join(t.TempDir(), "wt")
	runGit(t, dir, "worktree", "add", "-q", wt, "feature")
	writeTestFiles(t, wt, map[string]string{"d/ab.txt": "wt\n"})
	commitAs(t, wt, "y", "2026-01-02T00:00:00+0000", "in worktree\n")
	other := newRepo(t, map[string]string{"x.txt": "x\n"})
	t.Setenv("GIT_DIR", filepath.Join(other, ".git"))
	t.Setenv("GIT_WORK_TREE", other)
	h, err = readFileHistory(context.Background(), filepath.Join(wt, "d", "ab.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"in worktree d/ab.txt", "ab only d/ab.txt", "init d/ab.txt"}; h.Root != wt || !slices.Equal(historySummary(h.Commits), want) {
		t.Errorf("worktree の履歴 = %s %q, want %s %q", h.Root, historySummary(h.Commits), wt, want)
	}
}

// 名前の変更が片方の枝にあるマージ（PR #709 のレビューの必須 1 の再現）。一覧は git log --follow の出方に従い、
// もう片方の枝で元の名前のまま変えたコミットは、git 2.43.0 では出ず、git 2.56.1（2026-12-17 の CI）では出た。
// これは仕様として選んだ出方ではなく --follow の限界で、git のバージョンで変わる。このテストは git のバージョンで分岐せず、
// 必ず出るコミット（名前を変えたコミットと最初のコミット）がこの順で当時のパスと一緒に出ることと、元の名前のまま変えたコミットが
// 出たときは当時のパス（元の名前）が付いてその版を読めることを確かめ、出たかどうかを t.Log に出す。
// git blame はそのコミットを出すので、git によっては blame で見つけたコミットが一覧に無いことがある。
//
// req: FR-442
func TestReadFileHistoryRenameOnBranch(t *testing.T) {
	isolateGit(t)
	dir := newRepo(t, map[string]string{"notes.txt": "a\nb\nc\n"})
	runGit(t, dir, "checkout", "-q", "-b", "side")
	runGit(t, dir, "mv", "notes.txt", "memo.txt")
	commitAs(t, dir, "A", "2026-12-02T00:00:00+0000", "rename on side\n")
	runGit(t, dir, "checkout", "-q", "main")
	writeTestFiles(t, dir, map[string]string{"notes.txt": "a\nB\nc\n"})
	modify := commitAs(t, dir, "C", "2026-12-03T00:00:00+0000", "modify old name on main\n")
	runGit(t, dir, "merge", "-q", "--no-edit", "side")
	if b, err := os.ReadFile(filepath.Join(dir, "memo.txt")); err != nil || string(b) != "a\nB\nc\n" {
		t.Fatalf("マージした memo.txt = %q, %v", b, err)
	}
	h, err := readFileHistory(context.Background(), filepath.Join(dir, "memo.txt"))
	if err != nil {
		t.Fatal(err)
	}
	// 元の名前のまま変えたコミットを除くと、名前を変えたコミット、最初のコミットの順に、当時のパスと一緒に出る。
	var rest []string
	shown := false
	for _, c := range h.Commits {
		if c.Hash != modify {
			rest = append(rest, c.Subject+" "+c.Path)
			continue
		}
		shown = true
		// 出たときは、当時のパス（元の名前）が付き、その版を読める。
		if c.Path != "notes.txt" || c.Deleted {
			t.Errorf("元の名前のまま変えたコミット = %+v, want 当時のパス notes.txt", c)
		}
		text, rerr := readBlob(context.Background(), comparison{root: h.Root, rev: c.Hash, label: c.Short}, c.Path)
		if rerr != nil || text != "a\nB\nc" {
			t.Errorf("元の名前のまま変えたコミットの版 = %q, %v", text, rerr)
		}
	}
	if want := []string{"rename on side memo.txt", "init notes.txt"}; !slices.Equal(rest, want) {
		t.Errorf("履歴 = %q, want 元の名前のまま変えたコミットを除いて %q", historySummary(h.Commits), want)
	}
	t.Logf("元の名前のまま変えたコミットは一覧に出た: %v（履歴 %q）", shown, historySummary(h.Commits))
	// 同じ行の blame は、main の側のコミットを出す。
	if b := mustBlame(t, filepath.Join(dir, "memo.txt"), "a\nB\nc\n", 1); b.Commit != modify {
		t.Errorf("2 行目の blame = %s, want %s", b.Commit, modify)
	}
}

// 利用者の git の設定 i18n.logOutputEncoding があっても、作者と件名を UTF-8 で読む（PR #709 のレビューの推奨 3）。
// 名前が空白で始まるディレクトリのファイルも、パスの空白を削らずに履歴を読む（推奨 4）。
//
// req: FR-442
func TestReadFileHistoryEncodingAndSpaces(t *testing.T) {
	isolateGit(t)
	dir := newRepo(t, map[string]string{" sp/f.txt": "one\n"})
	writeTestFiles(t, dir, map[string]string{" sp/f.txt": "two\n"})
	commitAs(t, dir, "全角の名前の人", "2026-12-17T00:00:00+0900", "日本語の件名\n")
	runGit(t, dir, "config", "i18n.logOutputEncoding", "SHIFT_JIS")
	h, err := readFileHistory(context.Background(), filepath.Join(dir, " sp", "f.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if h.Name != " sp/f.txt" || len(h.Commits) != 2 {
		t.Fatalf("履歴 = %q %q", h.Name, historySummary(h.Commits))
	}
	if c := h.Commits[0]; c.Author != "全角の名前の人" || c.Subject != "日本語の件名" || c.Path != " sp/f.txt" {
		t.Errorf("最初のコミット = %+v", c)
	}
}

// 作業ツリーの外、.git の中、コミットの無いリポジトリは、日本語の誤りにする。追跡していないファイルと、索引に足しただけのファイルは、
// 誤りでなく空の履歴にする。git が期限を過ぎたら、そのことを出す。
//
// req: FR-442
func TestReadFileHistoryErrors(t *testing.T) {
	isolateGit(t)
	ctx := context.Background()
	if _, err := readFileHistory(ctx, filepath.Join(t.TempDir(), "x.txt")); err == nil || !strings.Contains(err.Error(), "git の作業ツリーの中のファイルではありません") {
		t.Errorf("リポジトリの外: %v", err)
	}
	dir := newRepo(t, map[string]string{"a.txt": "a\n"})
	if _, err := readFileHistory(ctx, filepath.Join(dir, ".git", "config")); err == nil || !strings.Contains(err.Error(), "git の作業ツリーの中のファイルではありません") {
		t.Errorf(".git の中: %v", err)
	}
	empty := t.TempDir()
	runGit(t, empty, "init", "-q", "-b", "main")
	writeTestFiles(t, empty, map[string]string{"a.txt": "a\n"})
	if _, err := readFileHistory(ctx, filepath.Join(empty, "a.txt")); err == nil || !strings.Contains(err.Error(), "まだコミットの無いリポジトリ") {
		t.Errorf("コミットの無いリポジトリ: %v", err)
	}
	writeTestFiles(t, dir, map[string]string{"u.txt": "u\n", "staged.txt": "s\n"})
	runGit(t, dir, "add", "staged.txt")
	for _, name := range []string{"u.txt", "staged.txt"} {
		h, err := readFileHistory(ctx, filepath.Join(dir, name))
		if err != nil || len(h.Commits) != 0 {
			t.Errorf("%s: %+v, %v, want 空の履歴", name, h, err)
		}
	}

	old := gitTimeout
	gitTimeout = time.Nanosecond
	t.Cleanup(func() { gitTimeout = old })
	if _, err := readFileHistory(ctx, filepath.Join(dir, "a.txt")); err == nil || !strings.Contains(err.Error(), "以内に終わらない") {
		t.Errorf("期限を過ぎた git: %v", err)
	}
}

// git log の出力の、名前の変更（R、元と先の 2 つのパス）、消した（D）、変更の状態の無いコミット、壊れた出力を読む。
func TestParseHistory(t *testing.T) {
	h1, h2, h3, h4 := strings.Repeat("1", 40), strings.Repeat("2", 40), strings.Repeat("3", 40), strings.Repeat("4", 40)
	raw := "\x1e" + h1 + "\x001111111\x002026-01-04\x00a\x00s1\x00\nD\x00n.txt\x00" +
		"\x1e" + h2 + "\x002222222\x002026-01-03\x00b\x00s2\x00\nR087\x00o.txt\x00n.txt\x00" +
		"\x1e" + h3 + "\x003333333\x002026-01-02\x00c\x00s3\x00" +
		"\x1e" + h4 + "\x004444444\x002026-01-01\x00d\x00s4\x00\nA\x00o.txt\x00"
	got, err := parseHistory([]byte(raw), "n.txt")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"s1 -n.txt", "s2 n.txt", "s3 o.txt", "s4 o.txt"}; !slices.Equal(historySummary(got), want) {
		t.Errorf("parseHistory = %q, want %q", historySummary(got), want)
	}
	if got[1].Short != "2222222" || got[1].Date != "2026-01-03" || got[1].Author != "b" {
		t.Errorf("2 つ目 = %+v", got[1])
	}
	for _, bad := range []string{"nohash\x00", "\x1e" + h1 + "\x00x\x00", "\x1e" + h1 + "\x00a\x00b\x00c\x00d\x00\nR100\x00o.txt\x00"} {
		if _, err := parseHistory([]byte(bad), "n.txt"); err == nil {
			t.Errorf("%q を読めた", bad)
		}
	}
	if got, err := parseHistory(nil, "n.txt"); err != nil || len(got) != 0 {
		t.Errorf("空の出力: %v, %v", got, err)
	}
}
