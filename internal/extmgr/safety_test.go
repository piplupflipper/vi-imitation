package extmgr

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// 設定の extensions.install に誤りがあったとき（KeepUnlisted）と、specs に誤りのある Spec があるときは、削除をしない。
// 誤りの項目の拡張機能は、入っている版のまま残る（PR #195 のレビューの必須 1）。
func TestSyncKeepUnlisted(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	c1 := r.commitExt("v1")
	e := newEnv(t)
	hello := Spec{Name: "hello", Repo: r.dir, Version: "main"}
	keep := Spec{Name: "keep", Repo: r.dir, Version: "main"}
	e.sync(t, hello, keep)

	// config が "version": "" の項目や、構文の誤りの設定から落とした結果の列を、KeepUnlisted で渡す。
	e.opts.KeepUnlisted = true
	wantOutcomes(t, e.sync(t, keep), Outcome{Name: "keep", Action: ActionUnchanged, Commit: c1})
	wantOutcomes(t, e.sync(t), nil...)
	e.wantRuns(t, "hello", "v1")
	e.wantLock(t, map[string]LockEntry{
		"hello": {Repo: r.dir, Version: "main", Commit: c1},
		"keep":  {Repo: r.dir, Version: "main", Commit: c1},
	})

	// KeepUnlisted でなくても、誤りのある Spec が 1 つでもあれば削除しない。
	e.opts.KeepUnlisted = false
	wantOutcomes(t, e.sync(t, keep, Spec{Name: "hello", Repo: r.dir, Version: ""}),
		Outcome{Name: "keep", Action: ActionUnchanged, Commit: c1},
		Outcome{Name: "hello", Action: ActionFailed})
	e.wantRuns(t, "hello", "v1")

	// 誤りが無ければ削除する。
	wantOutcomes(t, e.sync(t, keep),
		Outcome{Name: "keep", Action: ActionUnchanged, Commit: c1},
		Outcome{Name: "hello", Action: ActionRemoved})
	if got, want := eventsString(e.events), "1/2 keep 完了 変更なし hello, 2/2 hello 削除, 2/2 hello 完了 削除 hello"; got != want {
		t.Errorf("進み具合 = %s, want %s", got, want)
	}
}

// 本体の環境の GIT_DIR などは、git と go の子プロセスに渡さない（PR #195 のレビューの必須 2）。
// 渡すと、拡張機能の取得が、本体を起動した git commit のリポジトリを書き換える。
// t.Setenv を使うので並行にしない。
func TestSyncIgnoresRepoEnv(t *testing.T) {
	r := newRepo(t)
	c1 := r.commitExt("v1")
	r.git("tag", "v1")
	c2 := r.commitExt("v2")
	r.git("tag", "v2")

	victim := newRepo(t)
	vc := victim.commit(map[string]string{"a.txt": "a\n"})
	victim.git("remote", "add", "origin", "https://example.com/victim.git")
	victim.git("update-ref", "refs/remotes/origin/main", vc)
	e := newEnv(t)

	gitDir := filepath.Join(victim.dir, ".git")
	t.Setenv("GIT_DIR", gitDir)
	t.Setenv("GIT_WORK_TREE", victim.dir)
	t.Setenv("GIT_INDEX_FILE", filepath.Join(gitDir, "index"))
	t.Setenv("GIT_COMMON_DIR", gitDir)

	wantOutcomes(t, e.sync(t, Spec{Name: "hello", Repo: r.dir, Version: "v1"}), Outcome{Name: "hello", Action: ActionInstalled, Commit: c1})
	wantOutcomes(t, e.sync(t, Spec{Name: "hello", Repo: r.dir, Version: "v2"}), Outcome{Name: "hello", Action: ActionUpdated, Commit: c2})
	e.wantRuns(t, "hello", "v2")

	// victim.git は、本体の環境の GIT_DIR などをそのまま使うので、victim のリポジトリを見る。
	if got := victim.git("symbolic-ref", "HEAD"); got != "refs/heads/main" {
		t.Errorf("victim の HEAD = %s, want refs/heads/main", got)
	}
	if got := victim.git("rev-parse", "HEAD"); got != vc {
		t.Errorf("victim の HEAD のコミット = %s, want %s", got, vc)
	}
	if got := victim.git("remote", "get-url", "origin"); got != "https://example.com/victim.git" {
		t.Errorf("victim の origin = %s", got)
	}
	if got := victim.git("rev-parse", "refs/remotes/origin/main"); got != vc {
		t.Errorf("victim の origin/main = %s, want %s", got, vc)
	}
	if got := victim.git("status", "--porcelain"); got != "" {
		t.Errorf("victim の作業ツリーとインデックスが変わった:\n%s", got)
	}
}

// ロックファイルが symlink なら、symlink を残してリンク先を書き換える（PR #195 のレビューの必須 3）。
func TestSyncLockSymlink(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	c1 := r.commitExt("v1")
	e := newEnv(t)
	realLock := filepath.Join(t.TempDir(), "dotfiles", LockFileName)
	if err := os.MkdirAll(filepath.Dir(realLock), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(realLock, []byte(`{"version": 1, "extensions": {}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realLock, e.opts.LockPath); err != nil {
		t.Fatal(err)
	}
	e.sync(t, Spec{Name: "hello", Repo: r.dir, Version: "main"})
	fi, err := os.Lstat(e.opts.LockPath)
	if err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("ロックファイル = %v, %v; want symlink のまま", fi, err)
	}
	data, err := os.ReadFile(realLock)
	if err != nil || !strings.Contains(string(data), c1) {
		t.Errorf("リンク先 = %s, %v; want %s を含む", data, err, c1)
	}
	entries, err := os.ReadDir(filepath.Dir(e.opts.LockPath))
	if err != nil || len(entries) != 1 {
		t.Errorf("ロックファイルのディレクトリ = %v, %v; want symlink だけ", entries, err)
	}
}

// 取得したソースが壊れていたら、消さずに失敗にし、案内どおりに消してやり直すと clone し直す（#1061）。
func TestSyncBrokenSource(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	r.commitExt("v1")
	r.git("tag", "v1")
	c2 := r.commitExt("v2")
	r.git("tag", "v2")
	e := newEnv(t)
	e.sync(t, Spec{Name: "hello", Repo: r.dir, Version: "v1"})
	src := e.source(t, "hello")
	put(t, src.dir, ".git/HEAD", "garbage\n")
	put(t, src.dir, "note.txt", "mine")
	before := snapshot(t, src.dir)
	out := e.sync(t, Spec{Name: "hello", Repo: r.dir, Version: "v2"})
	wantOutcomes(t, out, Outcome{Name: "hello", Action: ActionFailed})
	if after := snapshot(t, src.dir); !maps.Equal(before, after) {
		t.Errorf("ソースが変わった:\n前 %q\n後 %q", before, after)
	}
	if first, _, _ := strings.Cut(fmt.Sprint(out[0].Err), "\n"); !strings.Contains(first, src.dir) || !strings.Contains(first, "ソースを消して、:ext sync をやり直す") {
		t.Errorf("誤りの 1 行目 = %q, want ソースを消してやり直す案内", first)
	}
	remove(t, src.dir, ".")
	wantOutcomes(t, e.sync(t, Spec{Name: "hello", Repo: r.dir, Version: "v2"}), Outcome{Name: "hello", Action: ActionUpdated, Commit: c2})
	e.wantRuns(t, "hello", "v2")
}

// 同じ WorkDir で別の Sync が動いていれば ErrBusy を返す。前の Sync の途中のディレクトリ（tmp/）は始めに消す。
func TestSyncBusyAndCleanup(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	work := filepath.Join(filepath.Dir(e.opts.ExtensionsDir), "extmgr")
	unlock, err := lockWorkDir(work)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Sync(context.Background(), nil, e.opts); !errors.Is(err, ErrBusy) {
		t.Errorf("err = %v, want ErrBusy", err)
	}
	unlock()

	leftover := filepath.Join(work, "tmp", "hello-123", "ext")
	if err := os.MkdirAll(leftover, 0o750); err != nil {
		t.Fatal(err)
	}
	e.sync(t)
	if _, err := os.Stat(filepath.Join(work, "tmp")); !os.IsNotExist(err) {
		t.Errorf("tmp が残っている: %v", err)
	}
}

// specs に並べたものどうしで宣言ファイルの ID が重なれば、本体が使わない方（名前の順で後）の Warning に書く。
func TestSyncDuplicateID(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	r.commitExt("v1")
	e := newEnv(t)
	out := e.sync(t, Spec{Name: "b", Repo: r.dir, Version: "main"}, Spec{Name: "a", Repo: r.dir, Version: "main"})
	if out[0].ID != "hello" || out[1].ID != "hello" {
		t.Errorf("ID = %q, %q; want hello", out[0].ID, out[1].ID)
	}
	if out[1].Warning != nil || out[0].Warning == nil || !strings.Contains(out[0].Warning.Error(), "本体は b を使わない") {
		t.Errorf("Warning = %v, %v; want b にだけ", out[0].Warning, out[1].Warning)
	}
}

// 取得したソースの .git が git のリポジトリとして読めなくても、置き場所を含む利用者のリポジトリ（dotfiles など）を変えず、
// ソースを消して取得し直す（#614。Checkout の TestCheckoutLeavesOuterRepoAlone と同じ形）。
func TestSyncLeavesOuterRepoAlone(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	c1 := r.commitExt("v1")
	r.git("tag", "v1")
	for _, tt := range []struct {
		name      string
		emptyHead bool
	}{
		{"空の .git", false},
		{"空の HEAD", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			outer := newRepo(t)
			head := outer.commit(map[string]string{"work.txt": "committed"})
			outer.git("remote", "add", "origin", "/outer/origin")
			work := filepath.Join(outer.dir, "work.txt")
			if err := os.WriteFile(work, []byte("uncommitted"), 0o600); err != nil {
				t.Fatal(err)
			}
			e := newEnv(t)
			e.opts.ExtensionsDir = filepath.Join(outer.dir, "data", "extensions")
			src := source{t: t, dir: filepath.Join(outer.dir, "data", "extmgr", "src", "hello")}
			if err := os.MkdirAll(filepath.Join(src.dir, ".git"), 0o750); err != nil {
				t.Fatal(err)
			}
			if tt.emptyHead {
				src.git("init", "--quiet")
				if err := os.WriteFile(filepath.Join(src.dir, ".git", "HEAD"), nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			got, err := Sync(context.Background(), []Spec{{Name: "hello", Repo: r.dir, Version: "v1"}}, e.opts)
			if b, rerr := os.ReadFile(work); rerr != nil || string(b) != "uncommitted" {
				t.Errorf("未コミットの変更 = %q, %v", b, rerr)
			}
			if url, now := outer.git("remote", "get-url", "origin"), outer.git("rev-parse", "HEAD"); url != "/outer/origin" || now != head {
				t.Errorf("外のリポジトリの origin = %s、HEAD = %s, want /outer/origin と %s", url, now, head)
			}
			if branch := outer.git("symbolic-ref", "--short", "HEAD"); branch != "main" {
				t.Errorf("外のリポジトリのブランチ = %s, want main", branch)
			}
			if err != nil {
				t.Fatalf("Sync: %v", err)
			}
			wantOutcomes(t, got, Outcome{Name: "hello", Action: ActionInstalled, Commit: c1})
			e.wantRuns(t, "hello", "v1")
			if now := src.git("rev-parse", "HEAD"); now != c1 {
				t.Errorf("ソースの HEAD = %s, want %s", now, c1)
			}
		})
	}
}

// snapshot は、dir の下のファイルの許可属性と中身（読めなければ印）を、dir からの相対パスごとに返す。
func snapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		rel, _ := filepath.Rel(dir, path)
		if err != nil {
			files[rel] = "<読めない>"
			return fs.SkipDir
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		v := info.Mode().String()
		if d.Type().IsRegular() {
			if b, rerr := os.ReadFile(path); rerr == nil { //nolint:gosec // G122: テストの一時ディレクトリの下だけを読む
				v += " " + string(b)
			} else {
				v += " <読めない>"
			}
		}
		files[rel] = v
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// packTree は、src のツリー tree をパックに入れ、ばらのオブジェクトを消す。
func packTree(t *testing.T, src source, tree string) {
	t.Helper()
	cmd := exec.Command("git", "pack-objects", "--quiet", filepath.Join(".git", "objects", "pack", "pack")) //nolint:gosec // G204: テストが組み立てた引数
	cmd.Dir = src.dir
	cmd.Env = append(os.Environ(), testEnv...)
	cmd.Stdin = strings.NewReader(tree + "\n")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git pack-objects: %v\n%s", err, out)
	}
	src.removeObject(tree)
}

// Sync は、ソースの取り出しに失敗しそうなとき、ソースに触らずに失敗にする。利用者がソースで作ったブランチとコミットを残す。
//
//   - 根のツリーを読めない（無い、置き場所のディレクトリを読めない、持つパックを読めない、objects/info/alternates の先が無い）:
//     取り出しの前に気づき、git checkout を打たない。ソースのファイルと .git の中身はどれも変わらない。
//     根のツリーが無いときは、残すものを移してからソースを消すよう案内する（#614、#718）。
//     原因がソース自体にあると確かめられないほかの 3 つでは、消す案内を出さない（#1061）。
//     git 2.43.0 の git checkout は、根のツリーが無いと何も取り出さずに成功を返して作業ツリーを空にするので、取り出した後では遅い。
//     git の版に依らずに確かめるため、git checkout を打っていないことを git の呼び出しの記録で見る
//   - 前の git が強制終了して残したロックのファイル、書き込めないディレクトリ: 取り出しが失敗する（PR #716 のレビューの必須 1）。
//     誤りの 1 行目で、ロックのファイルを消してからやり直すよう案内する（#1055）。
//     未コミットの変更があると、取り出しの前に失敗にするので（TestSyncKeepsUnsavedChanges）、ここでは置かない
//
// 根のツリーが無いソースとロックのファイルが残ったソースは、案内どおりに消してやり直すと入る。
func TestSyncKeepsSource(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root では読めないファイルと書き込めないディレクトリを作れない")
	}
	for _, tt := range []struct {
		name string
		// treeUnreadable は、ロックファイルを v2 の記録にし、v2 のコミットをソースに受信してから、prepare で根のツリーを読めなくすることである。
		treeUnreadable bool
		// lock は、.git に置くロックのファイルの名前である。
		lock     string
		readOnly bool
		prepare  func(t *testing.T, src source, tree string)
	}{
		{name: "根のツリーが無い", treeUnreadable: true, prepare: func(t *testing.T, src source, tree string) {
			t.Helper()
			src.removeObject(tree)
		}},
		{name: "根のツリーの置き場所を読めない", treeUnreadable: true, prepare: func(t *testing.T, src source, tree string) {
			t.Helper()
			dir := filepath.Join(src.dir, ".git", "objects", tree[:2])
			if err := os.Chmod(dir, 0o000); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(dir, 0o755) }) //nolint:gosec // G302: t.TempDir の後始末のために戻す
		}},
		{name: "根のツリーを持つパックを読めない", treeUnreadable: true, prepare: func(t *testing.T, src source, tree string) {
			t.Helper()
			packTree(t, src, tree)
			files, _ := filepath.Glob(filepath.Join(src.dir, ".git", "objects", "pack", "pack-*"))
			if len(files) == 0 {
				t.Fatal("パックができない")
			}
			for _, f := range files {
				if err := os.Chmod(f, 0o000); err != nil {
					t.Fatal(err)
				}
			}
		}},
		{name: "alternates の先が無い", treeUnreadable: true, prepare: func(t *testing.T, src source, tree string) {
			t.Helper()
			src.removeObject(tree)
			alt := filepath.Join(src.dir, ".git", "objects", "info", "alternates")
			if err := os.MkdirAll(filepath.Dir(alt), 0o750); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(alt, []byte(filepath.Join(t.TempDir(), "gone", "objects")+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "index.lock", lock: "index.lock"},
		{name: "HEAD.lock", lock: "HEAD.lock"},
		{name: "index.lock と書き込み不可のソース", lock: "index.lock", readOnly: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := newRepo(t)
			r.commitExt("v1")
			r.git("tag", "v1")
			c2 := r.commitExt("v2")
			r.git("tag", "v2")
			e := newEnv(t)
			git, log := loggingGit(t)
			e.opts.Git = git
			e.sync(t, Spec{Name: "hello", Repo: r.dir, Version: "v1"})

			src := source{t: t, dir: filepath.Join(filepath.Dir(e.opts.ExtensionsDir), "extmgr", "src", "hello")}
			src.git("checkout", "--quiet", "-b", "dev")
			dev := (&repo{t: t, dir: src.dir}).commit(map[string]string{"mine.txt": "mine"})
			if tt.treeUnreadable {
				for name, body := range map[string]string{"main.go": "edited", "note.txt": "untracked"} {
					if err := os.WriteFile(filepath.Join(src.dir, name), []byte(body), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				// 別の環境で v2 に上げたロックファイルを受け取り、手元のソースには v2 のコミットがある形にする。
				// ロックファイルのコミットがソースにあるので、Sync は取得しない。
				src.git("fetch", "--quiet", "--no-tags", r.dir, c2)
				lock := e.lock(t)
				lock.Extensions["hello"] = LockEntry{Repo: r.dir, Version: "v2", Commit: c2}
				if err := writeLock(e.opts.LockPath, &lock); err != nil {
					t.Fatal(err)
				}
				tt.prepare(t, src, src.git("rev-parse", c2+"^{tree}"))
			}
			if tt.lock != "" {
				if err := os.WriteFile(filepath.Join(src.dir, ".git", tt.lock), nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if tt.readOnly {
				if err := os.Chmod(src.dir, 0o555); err != nil { //nolint:gosec // G302: 書き込めないディレクトリを作るテスト
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(src.dir, 0o755) }) //nolint:gosec // G302: t.TempDir の後始末のために戻す
			}
			before := snapshot(t, src.dir)
			log()

			out := e.sync(t, Spec{Name: "hello", Repo: r.dir, Version: "v2"})
			wantOutcomes(t, out, Outcome{Name: "hello", Action: ActionFailed})
			e.wantRuns(t, "hello", "v1")
			calls := log()
			// オブジェクトを読めなくした形でも読めるように、git でなくファイルで見る。
			for name, want := range map[string]string{filepath.Join("refs", "heads", "dev"): dev + "\n", "HEAD": "ref: refs/heads/dev\n"} {
				if b, err := os.ReadFile(filepath.Join(src.dir, ".git", name)); err != nil || string(b) != want {
					t.Errorf(".git/%s = %q, %v; want %q", name, b, err, want)
				}
			}
			if _, err := os.Stat(refetchDir(src.dir)); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("%s がある: %v", refetchDir(src.dir), err)
			}
			first, _, _ := strings.Cut(fmt.Sprint(out[0].Err), "\n")
			switch {
			case tt.treeUnreadable:
				for _, line := range calls {
					if slices.Contains(strings.Fields(line), "checkout") {
						t.Errorf("根のツリーを読めないのに取り出した: git %s", line)
					}
				}
				if after := snapshot(t, src.dir); !maps.Equal(before, after) {
					t.Errorf("ソースが変わった:\n前 %q\n後 %q", before, after)
				}
				guide := fixGuide
				if tt.name == "根のツリーが無い" {
					guide = "のコミット " + c2 + " のツリーを読めない（受信の途中で止まったなど）。" + unusableSourceText
				} else if strings.Contains(first, "消") {
					t.Errorf("誤りの 1 行目 = %q, want 消す案内を含まない", first)
				}
				for _, want := range []string{src.dir, guide} {
					if !strings.Contains(first, want) {
						t.Errorf("誤りの 1 行目 = %q, want %q を含む", first, want)
					}
				}
				if strings.Contains(out[0].Err.Error(), r.dir) {
					t.Errorf("誤りに取得元が出た: %v", out[0].Err)
				}
			case tt.lock == "HEAD.lock":
				// git checkout は、作業ツリーを書き換えてから HEAD を書けずに失敗する（main と同じ git の振る舞い）。
				// ブランチとコミットが残ることだけを見る。
			default:
				for name, want := range map[string]string{"main.go": extFiles("v1")["main.go"], "mine.txt": "mine"} {
					if b, err := os.ReadFile(filepath.Join(src.dir, name)); err != nil || string(b) != want {
						t.Errorf("%s = %q, %v; want %q", name, b, err, want)
					}
				}
			}

			// 案内どおりに消してやり直すと入る。
			gone := src.dir
			switch {
			case tt.lock != "":
				gone = filepath.Join(src.dir, ".git", tt.lock)
				if !strings.Contains(first, gone) || !strings.Contains(first, "消してから :ext sync をやり直す") {
					t.Errorf("誤りの 1 行目 = %q, want %s を消す案内", first, gone)
				}
				if err := os.Chmod(src.dir, 0o755); err != nil { //nolint:gosec // G302: 書き込み不可にしたディレクトリを戻す
					t.Fatal(err)
				}
			case tt.name != "根のツリーが無い":
				return
			}
			if err := os.RemoveAll(gone); err != nil {
				t.Fatal(err)
			}
			wantOutcomes(t, e.sync(t, Spec{Name: "hello", Repo: r.dir, Version: "v2"}), Outcome{Name: "hello", Action: ActionUpdated, Commit: c2})
			e.wantRuns(t, "hello", "v2")
		})
	}
}
