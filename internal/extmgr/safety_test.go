package extmgr

import (
	"context"
	"errors"
	"os"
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

// 取得したソースが壊れていたら、消して clone し直す。
func TestSyncBrokenSource(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	r.commitExt("v1")
	r.git("tag", "v1")
	c2 := r.commitExt("v2")
	r.git("tag", "v2")
	e := newEnv(t)
	e.sync(t, Spec{Name: "hello", Repo: r.dir, Version: "v1"})
	head := filepath.Join(filepath.Dir(e.opts.ExtensionsDir), "extmgr", "src", "hello", ".git", "HEAD")
	if err := os.WriteFile(head, []byte("garbage\n"), 0o600); err != nil {
		t.Fatal(err)
	}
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

// 取り出しが、根のツリーの欠けでない理由（前の git が強制終了して残したロックのファイル、書き込めないディレクトリ）で失敗したら、
// ソースに触らずに失敗にする。利用者がソースで作ったブランチとコミット、未コミットの変更、追跡していないファイルを残す（PR #716 のレビューの必須 1）。
func TestSyncKeepsSourceOnCheckoutFailure(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root では書き込み不可のディレクトリを作れない")
	}
	for _, tt := range []struct {
		name     string
		lock     string
		readOnly bool
	}{
		{"index.lock", "index.lock", false},
		{"HEAD.lock", "HEAD.lock", false},
		{"index.lock と書き込み不可のソース", "index.lock", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := newRepo(t)
			r.commitExt("v1")
			r.git("tag", "v1")
			r.commitExt("v2")
			r.git("tag", "v2")
			e := newEnv(t)
			e.sync(t, Spec{Name: "hello", Repo: r.dir, Version: "v1"})

			src := source{t: t, dir: filepath.Join(filepath.Dir(e.opts.ExtensionsDir), "extmgr", "src", "hello")}
			srcRepo := &repo{t: t, dir: src.dir}
			src.git("checkout", "--quiet", "-b", "dev")
			dev := srcRepo.commit(map[string]string{"mine.txt": "mine"})
			for name, body := range map[string]string{"main.go": "edited", "note.txt": "untracked"} {
				if err := os.WriteFile(filepath.Join(src.dir, name), []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(src.dir, ".git", tt.lock), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			if tt.readOnly {
				if err := os.Chmod(src.dir, 0o555); err != nil { //nolint:gosec // G302: 書き込めないディレクトリを作るテスト
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(src.dir, 0o755) }) //nolint:gosec // G302: t.TempDir の後始末のために戻す
			}

			wantOutcomes(t, e.sync(t, Spec{Name: "hello", Repo: r.dir, Version: "v2"}), Outcome{Name: "hello", Action: ActionFailed})
			e.wantRuns(t, "hello", "v1")
			if got := src.git("rev-parse", "dev"); got != dev {
				t.Errorf("ブランチ dev = %s, want %s", got, dev)
			}
			if got := src.git("symbolic-ref", "--short", "HEAD"); got != "dev" {
				t.Errorf("ソースのブランチ = %s, want dev", got)
			}
			for _, d := range []string{refetchDir(src.dir), replacedDir(src.dir)} {
				if _, err := os.Stat(d); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("%s がある: %v", d, err)
				}
			}
			if tt.lock == "HEAD.lock" {
				// git checkout は、作業ツリーを書き換えてから HEAD を書けずに失敗する（main と同じ git の振る舞い）。
				// ブランチとコミットが残ることだけを見る。
				return
			}
			for name, want := range map[string]string{"main.go": "edited", "note.txt": "untracked", "mine.txt": "mine"} {
				if b, err := os.ReadFile(filepath.Join(src.dir, name)); err != nil || string(b) != want {
					t.Errorf("%s = %q, %v; want %q", name, b, err, want)
				}
			}
		})
	}
}

// 根のツリーのオブジェクトの置き場所を読めないときは、git cat-file -e が「無い」と同じ終了コードを返すが、欠けとはみなさず、
// ソースを入れ替えずに失敗にする。
func TestSyncUnreadableTreeKeepsSource(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root では読めないディレクトリを作れない")
	}
	r := newRepo(t)
	r.commitExt("v1")
	r.git("tag", "v1")
	c2 := r.commitExt("v2")
	r.git("tag", "v2")
	e := newEnv(t)
	e.sync(t, Spec{Name: "hello", Repo: r.dir, Version: "v1"})
	src := source{t: t, dir: filepath.Join(filepath.Dir(e.opts.ExtensionsDir), "extmgr", "src", "hello")}
	src.git("fetch", "--quiet", "--no-tags", r.dir, c2)
	marker := filepath.Join(src.dir, ".git", "marker")
	if err := os.WriteFile(marker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	tree := src.git("rev-parse", c2+"^{tree}")
	objDir := filepath.Join(src.dir, ".git", "objects", tree[:2])
	if err := os.Chmod(objDir, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(objDir, 0o755) }) //nolint:gosec // G302: t.TempDir の後始末のために戻す
	lock := e.lock(t)
	lock.Extensions["hello"] = LockEntry{Repo: r.dir, Version: "v2", Commit: c2}
	if err := writeLock(e.opts.LockPath, &lock); err != nil {
		t.Fatal(err)
	}

	out := e.sync(t, Spec{Name: "hello", Repo: r.dir, Version: "v2"})
	wantOutcomes(t, out, Outcome{Name: "hello", Action: ActionFailed})
	if !strings.Contains(out[0].Err.Error(), "調べられない") {
		t.Errorf("誤り = %v, want ツリーを調べられない", out[0].Err)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Errorf("ソースを入れ替えた: %v", err)
	}
	e.wantRuns(t, "hello", "v1")
}

// 取得したソースに、使うコミットはあるが、その根のツリーが欠けていれば（受信の途中で止まった git fetch の跡）、
// 取り出しの前に気づき、ソースを消して取得し直す（PR #711 のレビューの推奨 3）。
// git 2.43.0 の git checkout は、根のツリーが無いと何も取り出さずに成功を返すので、取り出した後では気づけない。
// git の版に依らずに確かめるため、取得し直す（clone）より前に、そのコミットを取り出そうとしていないことを見る。
func TestSyncRecoversMissingTree(t *testing.T) {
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

	// 別の環境で v2 に上げたロックファイルを受け取り、手元のソースには v2 のコミットを受信する途中で止まった跡がある形にする。
	// ロックファイルのコミットがソースにあるので、Sync は取得しない。
	src := source{t: t, dir: filepath.Join(filepath.Dir(e.opts.ExtensionsDir), "extmgr", "src", "hello")}
	src.git("fetch", "--quiet", "--no-tags", r.dir, c2)
	src.removeObject(c2 + "^{tree}")
	lock := e.lock(t)
	lock.Extensions["hello"] = LockEntry{Repo: r.dir, Version: "v2", Commit: c2}
	if err := writeLock(e.opts.LockPath, &lock); err != nil {
		t.Fatal(err)
	}

	// 取得元に届かなければ、ソースを変えずに失敗にし、取得し直せない理由を誤りの 1 行目に書く。
	moved := r.dir + "-moved"
	if err := os.Rename(r.dir, moved); err != nil {
		t.Fatal(err)
	}
	out := e.sync(t, Spec{Name: "hello", Repo: r.dir, Version: "v2"})
	wantOutcomes(t, out, Outcome{Name: "hello", Action: ActionFailed})
	if first := strings.SplitN(out[0].Err.Error(), "\n", 2)[0]; !strings.Contains(first, "取得し直せない") {
		t.Errorf("誤りの 1 行目 = %q, want 取得し直せない理由", first)
	}
	src.git("cat-file", "-e", c2+"^{commit}")
	if _, err := os.Stat(refetchDir(src.dir)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("%s が残った: %v", refetchDir(src.dir), err)
	}
	e.wantRuns(t, "hello", "v1")
	if err := os.Rename(moved, r.dir); err != nil {
		t.Fatal(err)
	}

	// 取得し直したものを置けなければ、退けたソースを元の場所に戻す。
	marker := filepath.Join(src.dir, ".git", "marker")
	if err := os.WriteFile(marker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	s := newSyncer(e.opts)
	s.rename = func(oldpath, newpath string) error {
		if oldpath == refetchDir(src.dir) {
			return errors.New("injected")
		}
		return os.Rename(oldpath, newpath)
	}
	out, err := s.sync(context.Background(), []Spec{{Name: "hello", Repo: r.dir, Version: "v2"}})
	if err != nil {
		t.Fatal(err)
	}
	wantOutcomes(t, out, Outcome{Name: "hello", Action: ActionFailed})
	if _, err := os.Stat(marker); err != nil {
		t.Errorf("退けたソースを戻していない: %v", err)
	}
	for _, d := range []string{refetchDir(src.dir), replacedDir(src.dir)} {
		if _, err := os.Stat(d); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s が残った: %v", d, err)
		}
	}
	log()

	wantOutcomes(t, e.sync(t, Spec{Name: "hello", Repo: r.dir, Version: "v2"}), Outcome{Name: "hello", Action: ActionUpdated, Commit: c2})
	e.wantRuns(t, "hello", "v2")
	calls := log()
	cloned := false
	for _, line := range calls {
		f := strings.Fields(line)
		cloned = cloned || slices.Contains(f, "clone")
		if !cloned && slices.Contains(f, "checkout") {
			t.Errorf("取得し直す前に取り出した: git %s\n記録: %q", line, calls)
		}
	}
	if !cloned {
		t.Errorf("取得し直していない: %q", calls)
	}
	if _, err := os.Stat(refetchDir(src.dir)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("%s が残った: %v", refetchDir(src.dir), err)
	}
}
