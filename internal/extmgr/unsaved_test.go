package extmgr

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

// put は、dir の下に name のファイルを書く。親のディレクトリが無ければ作る。
func put(t *testing.T, dir, name, body string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// remove は、dir の下の name を消す。
func remove(t *testing.T, dir, name string) {
	t.Helper()
	if err := os.RemoveAll(filepath.Join(dir, name)); err != nil {
		t.Fatal(err)
	}
}

// unsavedRepo は、ソースの変更を確かめるテストの取得元と、v1 と v2 のタグのコミットである。
type unsavedRepo struct {
	*repo
	c1, c2 string
}

const (
	longV1 = "long one\nsecond\nthird\n"
	longV2 = "long two\nsecond\nthird\n"
)

func newUnsavedRepo(t *testing.T) unsavedRepo {
	t.Helper()
	r := newRepo(t)
	put(t, r.dir, ".gitignore", "*.log\n")
	put(t, r.dir, "long.txt", longV1)
	put(t, r.dir, "sub/same.txt", "same\n")
	put(t, r.dir, "v1only.txt", "v1only\n")
	put(t, r.dir, "run.sh", "#!/bin/sh\n")
	if err := os.Chmod(filepath.Join(r.dir, "run.sh"), 0o700); err != nil { //nolint:gosec // G302: 実行できるファイルを取得元に置く
		t.Fatal(err)
	}
	if err := os.Symlink("run.sh", filepath.Join(r.dir, "link")); err != nil {
		t.Fatal(err)
	}
	c1 := r.commitExt("v1")
	r.git("tag", "v1")
	put(t, r.dir, "long.txt", longV2)
	put(t, r.dir, "v2only.txt", "v2only\n")
	remove(t, r.dir, "v1only.txt")
	c2 := r.commitExt("v2")
	r.git("tag", "v2")
	return unsavedRepo{r, c1, c2}
}

func (r unsavedRepo) spec(name, version string) Spec {
	return Spec{Name: name, Repo: r.dir, Version: version}
}

func (e *env) source(t *testing.T, name string) source {
	t.Helper()
	return source{t: t, dir: filepath.Join(filepath.Dir(e.opts.ExtensionsDir), "extmgr", "src", name)}
}

// setGitConfig は、Sync の git に、利用者のグローバルの設定 body を渡す。
func (e *env) setGitConfig(t *testing.T, body string) {
	t.Helper()
	cfg := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(cfg, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	e.opts.Env = append(slices.Clone(testEnv), "GIT_CONFIG_GLOBAL="+cfg)
}

// worktree は、src の .git を除くファイルの許可属性と中身を返す。symlink は、リンク先を中身とする。
func worktree(t *testing.T, src source) map[string]string {
	t.Helper()
	files := snapshot(t, src.dir)
	maps.DeleteFunc(files, func(name, _ string) bool {
		return name == "." || name == ".git" || strings.HasPrefix(name, ".git"+string(filepath.Separator))
	})
	for name := range files {
		if link, err := os.Readlink(filepath.Join(src.dir, name)); err == nil {
			files[name] = "-> " + link
		}
	}
	return files
}

// 更新で、HEAD にも目的のコミットにも無い中身が消えるときは、更新を失敗にし、ソースのファイルとインデックスを変えない（#1055）。
func TestSyncKeepsUnsavedChanges(t *testing.T) {
	t.Parallel()
	r := newUnsavedRepo(t)
	for _, tt := range []struct {
		name string
		// config は、利用者のグローバルの git の設定である。
		config  string
		prepare func(t *testing.T, src source)
		// want は、誤りの 1 行目に含む文である。
		want string
	}{
		{name: "追跡しているファイルの変更", want: `"main.go"`, prepare: func(t *testing.T, src source) {
			t.Helper()
			put(t, src.dir, "main.go", "edited")
		}},
		{name: "目的のコミットで変わらないファイルの変更", want: `"sub/same.txt"`, prepare: func(t *testing.T, src source) {
			t.Helper()
			put(t, src.dir, "sub/same.txt", "same\nmine\n")
		}},
		{name: "追跡していないファイル", want: `"note.txt"`, prepare: func(t *testing.T, src source) {
			t.Helper()
			put(t, src.dir, "note.txt", "mine")
		}},
		{name: "追跡していないファイルを出さない設定", want: `"note.txt"`, config: "[status]\n\tshowUntrackedFiles = no\n", prepare: func(t *testing.T, src source) {
			t.Helper()
			put(t, src.dir, "note.txt", "mine")
		}},
		{name: "gitignore に当たるファイル", want: `"debug.log"`, prepare: func(t *testing.T, src source) {
			t.Helper()
			put(t, src.dir, "debug.log", "mine")
		}},
		{name: "info/exclude に当たるディレクトリ", want: `"out/a/b.txt"`, prepare: func(t *testing.T, src source) {
			t.Helper()
			put(t, src.dir, ".git/info/exclude", "out\n")
			put(t, src.dir, "out/a/b.txt", "mine")
		}},
		{name: "どちらのコミットにも無いパスの空のファイル", want: `"empty"`, prepare: func(t *testing.T, src source) {
			t.Helper()
			put(t, src.dir, "empty", "")
		}},
		{name: "目的のコミットに無いファイルの切り詰め", want: `"v1only.txt"`, prepare: func(t *testing.T, src source) {
			t.Helper()
			put(t, src.dir, "v1only.txt", "v1")
		}},
		{name: "目的のコミットの中身の後に足した", want: `"v2only.txt"`, prepare: func(t *testing.T, src source) {
			t.Helper()
			put(t, src.dir, "v2only.txt", "v2only\nmine\n")
		}},
		{name: "目的のコミットのファイルの名前のディレクトリ", want: `"v2only.txt/note"`, prepare: func(t *testing.T, src source) {
			t.Helper()
			put(t, src.dir, "v2only.txt/note", "mine")
		}},
		{name: "ディレクトリの名前のファイル", want: `"sub"`, prepare: func(t *testing.T, src source) {
			t.Helper()
			remove(t, src.dir, "sub")
			put(t, src.dir, "sub", "mine")
		}},
		{name: "ディレクトリを symlink に替えた", want: `"sub"`, prepare: func(t *testing.T, src source) {
			t.Helper()
			remove(t, src.dir, "sub")
			if err := os.Symlink(t.TempDir(), filepath.Join(src.dir, "sub")); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "symlink の指す先", want: `"link"`, prepare: func(t *testing.T, src source) {
			t.Helper()
			remove(t, src.dir, "link")
			if err := os.Symlink("main.go", filepath.Join(src.dir, "link")); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "ファイルを同じ中身の symlink に替えた", want: `"long.txt"`, prepare: func(t *testing.T, src source) {
			t.Helper()
			remove(t, src.dir, "long.txt")
			if err := os.Symlink(longV1, filepath.Join(src.dir, "long.txt")); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "実行の許可属性", want: `"long.txt"`, prepare: func(t *testing.T, src source) {
			t.Helper()
			if err := os.Chmod(filepath.Join(src.dir, "long.txt"), 0o700); err != nil { //nolint:gosec // G302: 実行の許可属性を付けた変更を作る
				t.Fatal(err)
			}
		}},
		{name: "名前付きパイプ", want: `"pipe"`, prepare: func(t *testing.T, src source) {
			t.Helper()
			if err := syscall.Mkfifo(filepath.Join(src.dir, "pipe"), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "追跡しているファイルを名前付きパイプに替えた", want: `"long.txt": ` + guideChanged, prepare: func(t *testing.T, src source) {
			t.Helper()
			remove(t, src.dir, "long.txt")
			if err := syscall.Mkfifo(filepath.Join(src.dir, "long.txt"), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "入れ子の git リポジトリ", want: `"nested/": ` + guideNested, prepare: func(t *testing.T, src source) {
			t.Helper()
			put(t, src.dir, "nested/a.txt", "mine")
			(&repo{t: t, dir: filepath.Join(src.dir, "nested")}).git("init", "--quiet")
		}},
		{name: "追跡しているディレクトリの中の git リポジトリ", want: `"sub/": ` + guideNested, prepare: func(t *testing.T, src source) {
			t.Helper()
			(&repo{t: t, dir: filepath.Join(src.dir, "sub")}).git("init", "--quiet")
		}},
		{name: "大文字と小文字だけが違う名前", want: `"MAIN.go"`, prepare: func(t *testing.T, src source) {
			t.Helper()
			put(t, src.dir, "MAIN.go", "mine")
		}},
		{name: "assume-unchanged の印を付けた変更", want: `"sub/same.txt"`, prepare: func(t *testing.T, src source) {
			t.Helper()
			src.git("update-index", "--assume-unchanged", "sub/same.txt")
			put(t, src.dir, "sub/same.txt", "mine")
		}},
		{name: "skip-worktree の印を付けた変更", want: `"long.txt"`, prepare: func(t *testing.T, src source) {
			t.Helper()
			src.git("update-index", "--skip-worktree", "long.txt")
			put(t, src.dir, "long.txt", "mine")
		}},
		{name: "git add した後に作業ツリーを戻した", want: `"long.txt": ` + guideStaged, prepare: func(t *testing.T, src source) {
			t.Helper()
			put(t, src.dir, "long.txt", "mine")
			src.git("add", "long.txt")
			put(t, src.dir, "long.txt", longV1)
		}},
		{name: "git add した新しいファイルを作業ツリーから消した", want: `"note.txt": ` + guideStaged, prepare: func(t *testing.T, src source) {
			t.Helper()
			put(t, src.dir, "note.txt", "mine")
			src.git("add", "note.txt")
			remove(t, src.dir, "note.txt")
		}},
		{name: "clean のフィルターが捨てる変更", want: `"long.txt"`, prepare: func(t *testing.T, src source) {
			t.Helper()
			put(t, src.dir, ".git/info/attributes", "long.txt filter=strip\n")
			src.git("config", "filter.strip.clean", "grep -v SECRET")
			put(t, src.dir, "long.txt", longV1+"SECRET\n")
		}},
		{name: "失敗するフィルター", want: `"long.txt": git のフィルター bad が失敗した`, prepare: func(t *testing.T, src source) {
			t.Helper()
			put(t, src.dir, ".git/info/attributes", "long.txt filter=bad\n")
			src.git("config", "filter.bad.smudge", "false")
			src.git("config", "filter.bad.required", "true")
			put(t, src.dir, "long.txt", "mine")
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			if tt.config != "" {
				e.setGitConfig(t, tt.config)
			}
			e.sync(t, r.spec("hello", "v1"))
			src := e.source(t, "hello")
			tt.prepare(t, src)
			before, index := worktree(t, src), src.git("ls-files", "--stage")

			out := e.sync(t, r.spec("hello", "v2"))
			wantOutcomes(t, out, Outcome{Name: "hello", Action: ActionFailed, Commit: r.c1})
			if after := worktree(t, src); !maps.Equal(before, after) {
				t.Errorf("ソースが変わった:\n前 %q\n後 %q", before, after)
			}
			if now := src.git("ls-files", "--stage"); now != index {
				t.Errorf("インデックスが変わった:\n前 %s\n後 %s", index, now)
			}
			if head := src.git("rev-parse", "HEAD"); head != r.c1 {
				t.Errorf("HEAD = %s, want %s", head, r.c1)
			}
			e.wantRuns(t, "hello", "v1")
			e.wantLock(t, map[string]LockEntry{"hello": {Repo: r.dir, Version: "v1", Commit: r.c1}})
			if out[0].Err == nil {
				return
			}
			first, _, _ := strings.Cut(out[0].Err.Error(), "\n")
			for _, want := range []string{src.dir, tt.want, ":ext sync をやり直す"} {
				if !strings.Contains(first, want) {
					t.Errorf("誤りの 1 行目 = %q, want %q を含む", first, want)
				}
			}
		})
	}
}

// 読めないファイルとディレクトリは、中身を比べられないので失敗にする。
func TestSyncKeepsUnreadable(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root では読めないファイルを作れない")
	}
	r := newUnsavedRepo(t)
	for name, want := range map[string]string{"long.txt": `"long.txt": ` + guideUnreadable, "sub": `"sub": ` + guideUnreadable} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			e.sync(t, r.spec("hello", "v1"))
			path := filepath.Join(e.source(t, "hello").dir, name)
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(path, 0); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(path, info.Mode()) })
			out := e.sync(t, r.spec("hello", "v2"))
			wantOutcomes(t, out, Outcome{Name: "hello", Action: ActionFailed, Commit: r.c1})
			if out[0].Err != nil && !strings.Contains(out[0].Err.Error(), want) {
				t.Errorf("Err = %v, want %q を含む", out[0].Err, want)
			}
		})
	}
}

// git の設定が別の作業ツリーを指すソースは取り出さない。git は、ソースではなくそちらを書き換える。
func TestSyncOtherWorktree(t *testing.T) {
	t.Parallel()
	r := newUnsavedRepo(t)
	e := newEnv(t)
	e.sync(t, r.spec("hello", "v1"))
	other := t.TempDir()
	put(t, other, "main.go", "mine")
	e.source(t, "hello").git("config", "core.worktree", other)
	wantOutcomes(t, e.sync(t, r.spec("hello", "v2")), Outcome{Name: "hello", Action: ActionFailed, Commit: r.c1})
	if b, err := os.ReadFile(filepath.Join(other, "main.go")); err != nil || string(b) != "mine" {
		t.Errorf("別の作業ツリーの main.go = %q, %v", b, err)
	}
}

// 誤りの文は、空白、改行、日本語を含む名前を引用符で囲んで 1 行に並べ、多ければ先頭の数件と残りの件数を書く。
func TestSyncUnsavedMessage(t *testing.T) {
	t.Parallel()
	r := newUnsavedRepo(t)
	e := newEnv(t)
	e.sync(t, r.spec("hello", "v1"))
	src := e.source(t, "hello")
	for _, name := range []string{"0 a b", "1\nx", "2メモ.txt", "3", "4", "5", "6"} {
		put(t, src.dir, name, "mine")
	}
	out := e.sync(t, r.spec("hello", "v2"))
	wantOutcomes(t, out, Outcome{Name: "hello", Action: ActionFailed, Commit: r.c1})
	want := `"0 a b"、"1\nx"、"2メモ.txt" ほか 4 件: ` + guideChanged
	if out[0].Err == nil || !strings.Contains(out[0].Err.Error(), want) {
		t.Errorf("Err = %v, want %s を含む", out[0].Err, want)
	}
}

// 消える中身が無いソースは、今のコミットと違っていても更新する。利用者のブランチは残す。
func TestSyncUpdatesSavedSource(t *testing.T) {
	t.Parallel()
	r := newUnsavedRepo(t)
	for _, tt := range []struct {
		name    string
		config  string
		prepare func(t *testing.T, src source)
	}{
		{name: "変更なし"},
		{name: "改行を変換する設定", config: "[core]\n\tautocrlf = true\n"},
		{name: "改行を変換する設定で切り詰めた", config: "[core]\n\tautocrlf = true\n", prepare: func(t *testing.T, src source) {
			t.Helper()
			put(t, src.dir, "long.txt", "long two\r\nsec")
		}},
		{name: "中身を変えるフィルター", config: "[filter \"up\"]\n\tsmudge = tr a-z A-Z\n\tclean = tr A-Z a-z\n[core]\n\tattributesFile = ATTR\n"},
		{name: "追跡しているファイルを消した", prepare: func(t *testing.T, src source) {
			t.Helper()
			remove(t, src.dir, "main.go")
			remove(t, src.dir, "sub")
		}},
		{name: "目的のコミットの中身", prepare: func(t *testing.T, src source) {
			t.Helper()
			put(t, src.dir, "long.txt", longV2)
			put(t, src.dir, "v2only.txt", "v2only\n")
			src.git("add", "-A")
		}},
		{name: "目的のコミットの中身の先頭だけ", prepare: func(t *testing.T, src source) {
			t.Helper()
			put(t, src.dir, "long.txt", longV2[:12])
			put(t, src.dir, "v2only.txt", "")
		}},
		{name: "空のディレクトリ", prepare: func(t *testing.T, src source) {
			t.Helper()
			for _, dir := range []string{"empty/dir", "v2only.txt"} {
				if err := os.MkdirAll(filepath.Join(src.dir, dir), 0o750); err != nil {
					t.Fatal(err)
				}
			}
		}},
		{name: "許可属性を比べない設定", prepare: func(t *testing.T, src source) {
			t.Helper()
			src.git("config", "core.fileMode", "false")
			if err := os.Chmod(filepath.Join(src.dir, "long.txt"), 0o700); err != nil { //nolint:gosec // G302: 実行の許可属性を付けた変更を作る
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			if tt.config != "" {
				attr := filepath.Join(t.TempDir(), "attr")
				if err := os.WriteFile(attr, []byte("*.txt filter=up\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				e.setGitConfig(t, strings.ReplaceAll(tt.config, "ATTR", attr))
			}
			e.sync(t, r.spec("hello", "v1"))
			src := e.source(t, "hello")
			if tt.prepare != nil {
				tt.prepare(t, src)
			}
			wantOutcomes(t, e.sync(t, r.spec("hello", "v2")), Outcome{Name: "hello", Action: ActionUpdated, Commit: r.c2})
			e.wantRuns(t, "hello", "v2")
			if _, err := os.Stat(filepath.Join(src.dir, "v1only.txt")); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("v1only.txt が残っている: %v", err)
			}
		})
	}

	t.Run("コミット済みのブランチ", func(t *testing.T) {
		t.Parallel()
		e := newEnv(t)
		e.sync(t, r.spec("hello", "v1"))
		src := e.source(t, "hello")
		src.git("checkout", "--quiet", "-b", "dev")
		dev := (&repo{t: t, dir: src.dir}).commit(map[string]string{"main.go": "mine", "mine.txt": "mine"})
		wantOutcomes(t, e.sync(t, r.spec("hello", "v2")), Outcome{Name: "hello", Action: ActionUpdated, Commit: r.c2})
		e.wantRuns(t, "hello", "v2")
		if got := src.git("rev-parse", "refs/heads/dev"); got != dev {
			t.Errorf("dev = %s, want %s", got, dev)
		}
		if got := src.git("show", "dev:mine.txt"); got != "mine" {
			t.Errorf("dev の mine.txt = %q", got)
		}
	})
}

// 変更のある拡張機能だけを失敗にし、ほかは更新する。同じコミットのままなら、変更があっても失敗にしない。
func TestSyncUnsavedOthers(t *testing.T) {
	t.Parallel()
	r := newUnsavedRepo(t)
	e := newEnv(t)
	e.sync(t, r.spec("a", "v1"), r.spec("b", "v1"), r.spec("c", "v1"))
	src := e.source(t, "b")
	put(t, src.dir, "main.go", "edited")

	e.opts.Update = true // ロックファイルの記録を使わず、git を起動してコミットを比べる
	wantOutcomes(t, e.sync(t, r.spec("a", "v2"), r.spec("b", "v1"), r.spec("c", "v1")),
		Outcome{Name: "a", Action: ActionUpdated, Commit: r.c2},
		Outcome{Name: "b", Action: ActionUnchanged, Commit: r.c1},
		Outcome{Name: "c", Action: ActionUnchanged, Commit: r.c1})
	wantOutcomes(t, e.sync(t, r.spec("a", "v1"), r.spec("b", "v2"), r.spec("c", "v2")),
		Outcome{Name: "a", Action: ActionUpdated, Commit: r.c1},
		Outcome{Name: "b", Action: ActionFailed, Commit: r.c1},
		Outcome{Name: "c", Action: ActionUpdated, Commit: r.c2})
	if b, err := os.ReadFile(filepath.Join(src.dir, "main.go")); err != nil || string(b) != "edited" {
		t.Errorf("b の main.go = %q, %v", b, err)
	}

	// 案内どおりに要らない変更を消せば、次の Sync で更新される。
	remove(t, src.dir, "main.go")
	wantOutcomes(t, e.sync(t, r.spec("a", "v1"), r.spec("b", "v2"), r.spec("c", "v2")),
		Outcome{Name: "a", Action: ActionUnchanged, Commit: r.c1},
		Outcome{Name: "b", Action: ActionUpdated, Commit: r.c2},
		Outcome{Name: "c", Action: ActionUnchanged, Commit: r.c2})
	e.wantRuns(t, "b", "v2")
}

// 取り出しの途中で git が SIGKILL で止まったソースは、最初の取得でも更新でも、次の Sync で復帰する。
//
//   - 作業ツリーの書き換えの途中: index.lock が残り、次の Sync は失敗して、消すファイルを案内する。消せば、
//     新旧の混ざった作業ツリーと、先頭だけのファイルから復帰する
//   - インデックスを書いた後: 次の Sync がそのまま復帰する
func TestSyncRecoversInterruptedCheckout(t *testing.T) {
	t.Parallel()
	r := newUnsavedRepo(t)
	for _, first := range []bool{true, false} {
		for _, writing := range []bool{true, false} {
			t.Run(fmt.Sprintf("最初の取得=%v、書き換えの途中=%v", first, writing), func(t *testing.T) {
				t.Parallel()
				e := newEnv(t)
				done := Outcome{Name: "hello", Action: ActionInstalled, Commit: r.c2}
				if !first {
					e.sync(t, r.spec("hello", "v1"))
					done.Action = ActionUpdated
				}
				dir := t.TempDir()
				if writing {
					put(t, dir, "attr", "main.go filter=kill\n")
					e.setGitConfig(t, fmt.Sprintf("[core]\n\tattributesFile = %s\n[filter \"kill\"]\n\tsmudge = kill -9 $PPID\n", filepath.Join(dir, "attr")))
				} else {
					writeScript(t, filepath.Join(dir, "post-index-change"), "#!/bin/sh\nkill -9 $PPID\n")
					e.setGitConfig(t, fmt.Sprintf("[core]\n\thooksPath = %s\n", dir))
				}
				out := e.sync(t, r.spec("hello", "v2"))
				wantOutcomes(t, out, Outcome{Name: "hello", Action: ActionFailed})
				if out[0].Err == nil || !strings.Contains(out[0].Err.Error(), "signal: killed") {
					t.Fatalf("Err = %v, want signal: killed", out[0].Err)
				}
				e.opts.Env = testEnv

				src := e.source(t, "hello")
				lock := filepath.Join(src.dir, ".git", "index.lock")
				if _, err := os.Stat(lock); (err == nil) != writing {
					t.Fatalf("index.lock: %v", err)
				}
				if writing {
					// long.txt は main.go より先に書き終わっている。書き終わる前に止まった形にする。
					if b, err := os.ReadFile(filepath.Join(src.dir, "long.txt")); err != nil || string(b) != longV2 {
						t.Fatalf("long.txt = %q, %v; want 目的のコミットの中身", b, err)
					}
					put(t, src.dir, "long.txt", longV2[:5])
					before := worktree(t, src)
					out = e.sync(t, r.spec("hello", "v2"))
					wantOutcomes(t, out, Outcome{Name: "hello", Action: ActionFailed})
					if line, _, _ := strings.Cut(fmt.Sprint(out[0].Err), "\n"); !strings.Contains(line, lock) || !strings.Contains(line, "消してから :ext sync をやり直す") {
						t.Errorf("誤りの 1 行目 = %q, want %s を消す案内", line, lock)
					}
					if after := worktree(t, src); !maps.Equal(before, after) {
						t.Errorf("ソースが変わった:\n前 %q\n後 %q", before, after)
					}
					if err := os.Remove(lock); err != nil {
						t.Fatal(err)
					}
				}
				wantOutcomes(t, e.sync(t, r.spec("hello", "v2")), done)
				e.wantRuns(t, "hello", "v2")
				if got := src.git("status", "--porcelain", "--ignored"); got != "" {
					t.Errorf("取り出した後の git status = %s", got)
				}
			})
		}
	}
}

// 無作為な作業ツリーとインデックスで、取り出しを許したときは、前にあった中身がすべて HEAD か目的のコミットにあり、
// 許さなかったときは、コミットに無い中身があることを、コミットに入れた内容の表と比べて確かめる。
func TestCheckUnsavedRandom(t *testing.T) {
	t.Parallel()
	const seed = 1055
	rnd := rand.New(rand.NewPCG(seed, 0)) //nolint:gosec // G404: テストの入力を作る
	names := []string{"a", "b c", "d/e", "d/f", "g\nh", "日本/語", "x"}
	bodies := []string{"", "one\n", "one\ntwo\n", "one\ntwo\nthree\n", "ONE\n", "one\r\ntwo\r\n", "one\r\ntwo\n", "one", "$Id$\none\n", "one $Id$ two\n"}
	// memos は、利用者だけが書く中身である。
	memos := []string{"$Id: memo of the user $\none\n", "one $Id: memo $ two\n", "mine\n"}
	attributes := []string{"", "* text\n", "* text eol=crlf\n", "* text=auto eol=lf\n", "* ident\n", "* text eol=crlf ident\n"}
	pick := func(list []string) string { return list[rnd.IntN(len(list))] }
	allowed, refused, reformed := 0, 0, 0
	for i := range 150 {
		crlf := rnd.IntN(3) == 0
		r := newRepo(t)
		r.git("config", "core.autocrlf", "false")
		// 属性を打ち消して、bodies の中身をそのままコミットする。
		put(t, r.dir, ".git/info/attributes", "* -text -ident\n")
		// "x" は、ファイルにもディレクトリにもなる。
		commit := func() (string, map[string]string) {
			for _, name := range append(slices.Clone(names), "x") {
				remove(t, r.dir, name)
			}
			files := map[string]string{"keep": "keep $Id$\nkeep\n", ".gitattributes": pick(attributes)}
			for _, name := range names {
				if rnd.IntN(4) > 0 {
					files[name] = pick(bodies)
				}
			}
			if rnd.IntN(2) == 0 {
				delete(files, "x")
				files["x/y"] = pick(bodies)
			}
			for name, body := range files {
				put(t, r.dir, name, body)
			}
			r.git("add", "-A")
			r.git("commit", "--quiet", "--allow-empty", "-m", "commit")
			return r.git("rev-parse", "HEAD"), files
		}
		// 1 つ前の版の属性で書き出したファイルが残るように、c0、c1 の順に取り出す。
		c0, _ := commit()
		c1, head := commit()
		c2, target := commit()
		remove(t, r.dir, ".git/info/attributes")
		remove(t, r.dir, ".git/index")
		r.git("config", "core.autocrlf", fmt.Sprint(crlf))
		r.git("checkout", "--quiet", "--force", "--detach", c0)
		r.git("checkout", "--quiet", "--force", "--detach", c1)
		r.git("clean", "-ffdxq")

		// forms は、コミットの中身 body を git が書き出しうる形である。実装と別に、行ごとに組み立てる。
		forms := func(body string) []string {
			oid := blobHash([]byte(body), 40)
			var out []string
			for _, id := range []string{"$Id$", "$Id: " + oid + " $"} {
				for _, eol := range []string{"", "\r\n"} {
					var b strings.Builder
					for line := range strings.Lines(strings.ReplaceAll(body, "$Id$", id)) {
						if text, ok := strings.CutSuffix(line, "\n"); ok && eol != "" {
							line = strings.TrimSuffix(text, "\r") + eol
						}
						b.WriteString(line)
					}
					out = append(out, b.String())
				}
			}
			return out
		}

		paths := append(slices.Clone(names), "x/y", "keep", "new", ".gitattributes")
		for range rnd.IntN(4) {
			name := pick(paths)
			body := pick(bodies)
			if rnd.IntN(4) == 0 {
				body = pick(memos)
			}
			if b, ok := target[name]; ok && rnd.IntN(2) == 0 {
				b = pick(forms(b))
				body = b[:rnd.IntN(len(b)+1)]
			}
			switch name {
			case "x":
				remove(t, r.dir, "x")
			case "x/y":
				if info, err := os.Lstat(filepath.Join(r.dir, "x")); err == nil && !info.IsDir() {
					remove(t, r.dir, "x")
				}
			}
			if rnd.IntN(4) == 0 {
				remove(t, r.dir, name)
				continue
			}
			put(t, r.dir, name, body)
			if rnd.IntN(3) == 0 {
				r.git("add", "--", name)
			}
		}
		if rnd.IntN(2) == 0 {
			// 変換した後の中身がインデックスと同じファイルでは、git がインデックスの時刻を控え直す。
			r.git("status", "--porcelain")
		}
		files := map[string]string{}
		err := filepath.WalkDir(r.dir, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			if !d.IsDir() {
				b, err := os.ReadFile(path) //nolint:gosec // G122: テストの一時ディレクトリの下だけを読む
				if err != nil {
					return err
				}
				rel, _ := filepath.Rel(r.dir, path)
				files[rel] = string(b)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}

		var lost []string
		for name, body := range files {
			h, inHead := head[name]
			g, inTarget := target[name]
			if inHead && slices.Contains(forms(h), body) ||
				inTarget && slices.ContainsFunc(forms(g), func(form string) bool { return strings.HasPrefix(form, body) }) {
				if inHead && body != h {
					reformed++
				}
				continue
			}
			lost = append(lost, name)
		}
		// インデックスの項目は、git add が変換した後の中身なので、HEAD と目的のコミットを読んだインデックスの項目と比べる。
		index := strings.Split(r.git("ls-files", "--stage", "-z"), "\x00")
		var saved []string
		for _, c := range []string{c1, c2} {
			cmd := exec.Command("git", "read-tree", "--index-output=.git/saved", c) //nolint:gosec // G204: テストが組み立てた引数
			cmd.Dir, cmd.Env = r.dir, append(os.Environ(), testEnv...)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("git read-tree: %v\n%s", err, out)
			}
			cmd = exec.Command("git", "ls-files", "--stage", "-z")
			cmd.Dir, cmd.Env = r.dir, append(append(os.Environ(), testEnv...), "GIT_INDEX_FILE=.git/saved")
			out, err := cmd.Output()
			if err != nil {
				t.Fatal(err)
			}
			saved = append(saved, strings.Split(string(out), "\x00")...)
		}
		remove(t, r.dir, ".git/saved")
		for _, entry := range index {
			if entry != "" && !slices.Contains(saved, entry) {
				lost = append(lost, entry+" (index)")
			}
		}

		s := newSyncer(Options{Env: testEnv})
		before := snapshot(t, r.dir)
		cerr := s.checkUnsaved(context.Background(), r.dir, c2)
		if (cerr != nil) != (len(lost) > 0) {
			t.Fatalf("seed %d の %d 回目（crlf=%v）: checkUnsaved = %v, 消えるもの = %q\nHEAD %q\n目的 %q\n作業ツリー %q",
				seed, i, crlf, cerr, lost, head, target, files)
		}
		if after := snapshot(t, r.dir); !maps.Equal(before, after) {
			t.Fatalf("seed %d の %d 回目: checkUnsaved がソースを変えた", seed, i)
		}
		if cerr != nil {
			refused++
			continue
		}
		allowed++
		if err := s.checkout(context.Background(), r.dir, c2); err != nil {
			t.Fatalf("seed %d の %d 回目: checkout: %v", seed, i, err)
		}
		if got := r.git("ls-files", "--others"); got != "" {
			t.Fatalf("seed %d の %d 回目: 取り出した後に残ったファイル = %s", seed, i, got)
		}
		for name, body := range target {
			if b, err := os.ReadFile(filepath.Join(r.dir, name)); err != nil || !slices.Contains(forms(body), string(b)) {
				t.Fatalf("seed %d の %d 回目: 取り出した %s = %q, %v; want %q のどれか", seed, i, name, b, err, forms(body))
			}
		}
	}
	if allowed < 20 || refused < 20 || reformed < 20 {
		t.Errorf("許した %d 回、許さなかった %d 回、コミットの中身と違う形のファイル %d 件; どれも 20 以上にする", allowed, refused, reformed)
	}
}

// SHA-256 のリポジトリでも、オブジェクトの名前を git と同じに計算する。
func TestBlobHash(t *testing.T) {
	t.Parallel()
	for _, format := range []string{"sha1", "sha256"} {
		dir := t.TempDir()
		run := func(stdin string, args ...string) (string, error) {
			cmd := exec.Command("git", args...) //nolint:gosec // G204: テストが組み立てた引数
			cmd.Dir, cmd.Stdin = dir, strings.NewReader(stdin)
			cmd.Env = append(os.Environ(), testEnv...)
			out, err := cmd.CombinedOutput()
			return string(bytes.TrimSpace(out)), err
		}
		if out, err := run("", "init", "--quiet", "--object-format="+format); err != nil {
			t.Skipf("git が %s のリポジトリを作れない: %s", format, out)
		}
		for _, body := range []string{"", "a\n", strings.Repeat("x", 5000)} {
			want, err := run(body, "hash-object", "--stdin")
			if err != nil {
				t.Fatal(err)
			}
			if got := blobHash([]byte(body), len(want)); got != want {
				t.Errorf("%s: blobHash(%d バイト) = %s, want %s", format, len(body), got, want)
			}
		}
	}
}
