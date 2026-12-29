package extmgr

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// commitAll は、src の作業ツリーをすべてコミットし、コミットのハッシュを返す。
func (s source) commitAll(message string) string {
	s.t.Helper()
	s.git("add", "-A")
	s.git("commit", "--quiet", "--allow-empty", "-m", message)
	return s.git("rev-parse", "HEAD")
}

// newTaggedRepo は、注釈付きのタグ v1 と、ブランチから辿れないコミットを指すタグ side と sidenote のある取得元を作る。
func newTaggedRepo(t *testing.T) unsavedRepo {
	t.Helper()
	r := newUnsavedRepo(t)
	r.git("tag", "-a", "-m", "note", "v2note", r.c2)
	r.git("checkout", "--quiet", "--detach")
	r.commit(map[string]string{"side.txt": "side\n"})
	r.git("tag", "side")
	r.git("tag", "-a", "-m", "side", "sidenote")
	r.git("checkout", "--quiet", "main")
	return r
}

// 設定から外した拡張機能のソースに、利用者のものがあれば、ソースを残して場所と理由を知らせる（#1061）。
// 拡張機能の削除は成功とし、ロックファイルの記録も消す。次の Sync は、同じ知らせを繰り返さない。
//
// req: FR-528
func TestSyncRemoveKeepsUsersSource(t *testing.T) {
	t.Parallel()
	r := newTaggedRepo(t)
	const (
		refs     = "取得元にあると確かめられないコミットかタグがある: "
		contents = "コミットに無い中身がある: "
		settings = "取得と取り出しでは作らないものが .git にある: "
		unknown  = "変更の有無を確かめられない: "
	)
	for _, tt := range []struct {
		name    string
		config  string // 利用者の全体の設定
		prepare func(t *testing.T, e *env, src source)
		want    []string
	}{
		{name: "ブランチのコミット", want: []string{refs + `ブランチ "dev"。要らなければ`}, prepare: func(_ *testing.T, _ *env, src source) {
			src.git("checkout", "--quiet", "-b", "dev")
			src.commitAll("mine")
			src.git("checkout", "--quiet", "--detach", "v1")
		}},
		{name: "選んでいる途中のブランチのコミット", want: []string{refs + `ブランチ "dev"`}, prepare: func(t *testing.T, _ *env, src source) {
			t.Helper()
			src.git("checkout", "--quiet", "-b", "dev")
			put(t, src.dir, "main.go", "mine")
			src.commitAll("mine")
		}},
		{name: "ブランチを作らないコミット", want: []string{refs + "HEAD"}, prepare: func(t *testing.T, _ *env, src source) {
			t.Helper()
			put(t, src.dir, "main.go", "mine")
			src.commitAll("mine")
		}},
		{name: "コミットを指すタグ", want: []string{refs + `タグ "mine"`}, prepare: func(_ *testing.T, _ *env, src source) {
			src.commitAll("mine")
			src.git("tag", "mine")
			src.git("checkout", "--quiet", "--detach", "v1")
		}},
		{name: "取得元のコミットを指す注釈付きのタグ", want: []string{refs + `タグ "memo"`}, prepare: func(_ *testing.T, _ *env, src source) {
			src.git("tag", "-a", "-m", "mine", "memo", "v1")
		}},
		{name: "取得元のタグを付け替えたもの", want: []string{refs + `タグ "side"`}, prepare: func(_ *testing.T, _ *env, src source) {
			src.commitAll("mine")
			src.git("tag", "--force", "side")
			src.git("checkout", "--quiet", "--detach", "v1")
		}},
		{name: "ファイルを指すタグ", want: []string{refs + `タグ "blob"`}, prepare: func(t *testing.T, _ *env, src source) {
			t.Helper()
			put(t, src.dir, "x", "mine")
			src.git("tag", "blob", src.git("hash-object", "-w", "x"))
			remove(t, src.dir, "x")
		}},
		{name: "stash", want: []string{refs + "stash"}, prepare: func(t *testing.T, _ *env, src source) {
			t.Helper()
			put(t, src.dir, "main.go", "mine")
			src.git("stash", "--quiet")
		}},
		{name: "コミットに付けたメモ", want: []string{refs + `"refs/notes/commits"`}, prepare: func(_ *testing.T, _ *env, src source) {
			src.git("notes", "add", "-m", "mine")
		}},
		{name: "多くのブランチ", want: []string{refs + `ブランチ "b0"、ブランチ "b1"、ブランチ "b2" ほか 2 件`}, prepare: func(_ *testing.T, _ *env, src source) {
			for i := range 5 {
				src.git("checkout", "--quiet", "-b", fmt.Sprintf("b%d", i), "v1")
				src.commitAll(fmt.Sprint("mine ", i))
			}
			src.git("checkout", "--quiet", "--detach", "v1")
		}},
		{name: "置き換えた参照で隠れたコミット", want: []string{`ブランチ "dev"`}, prepare: func(_ *testing.T, _ *env, src source) {
			src.git("checkout", "--quiet", "-b", "dev")
			mine := src.commitAll("mine")
			src.git("checkout", "--quiet", "--detach", "v1")
			src.git("replace", mine, r.c1)
		}},
		{name: "変えたファイル", want: []string{contents + `"main.go"。要らなければ`}, prepare: func(t *testing.T, _ *env, src source) {
			t.Helper()
			put(t, src.dir, "main.go", "mine")
		}},
		{name: "追跡していないファイル", want: []string{contents + `"a.log"、"new.txt"`}, prepare: func(t *testing.T, _ *env, src source) {
			t.Helper()
			put(t, src.dir, "new.txt", "mine")
			put(t, src.dir, "a.log", "mine")
		}},
		{name: "git add した内容", want: []string{contents + `"main.go"`}, prepare: func(t *testing.T, _ *env, src source) {
			t.Helper()
			put(t, src.dir, "main.go", "mine")
			src.git("add", "main.go")
			put(t, src.dir, "main.go", extFiles("v1")["main.go"])
		}},
		{name: "変更を隠す印", want: []string{contents + `"main.go"`}, prepare: func(t *testing.T, _ *env, src source) {
			t.Helper()
			src.git("update-index", "--assume-unchanged", "main.go")
			put(t, src.dir, "main.go", "mine")
		}},
		{name: "コミットの無いブランチ", want: []string{contents}, prepare: func(_ *testing.T, _ *env, src source) {
			src.git("checkout", "--quiet", "--orphan", "fresh")
		}},
		{name: "入れ子の git リポジトリ", want: []string{contents + `"nested/"`}, prepare: func(_ *testing.T, _ *env, src source) {
			src.git("init", "--quiet", "nested")
		}},
		{name: "コミットと中身", want: []string{refs + "HEAD。" + contents + `"new.txt"。要らなければ`}, prepare: func(t *testing.T, _ *env, src source) {
			t.Helper()
			src.commitAll("mine")
			put(t, src.dir, "new.txt", "mine")
		}},
		{name: "フック", want: []string{settings + `"hooks/pre-commit"`}, prepare: func(t *testing.T, _ *env, src source) {
			t.Helper()
			writeScript(t, filepath.Join(src.dir, ".git", "hooks", "pre-commit"), "#!/bin/sh\n")
		}},
		{name: "足したリモート", want: []string{settings + `"remote.fork.url"、"remote.fork.fetch"`}, prepare: func(_ *testing.T, _ *env, src source) {
			src.git("remote", "add", "fork", "https://user:secret@example.com/fork")
		}},
		{name: "URL を変えた origin", want: []string{settings + `"remote.origin.url"`}, prepare: func(t *testing.T, _ *env, src source) {
			t.Helper()
			// 利用者のリポジトリへ送って取得したコミットは、リモートの追跡のブランチから辿れる。
			fork := filepath.Join(t.TempDir(), "fork.git")
			src.git("clone", "--quiet", "--bare", r.dir, fork)
			src.git("remote", "set-url", "origin", fork)
			src.commitAll("mine")
			src.git("push", "--quiet", "origin", "HEAD:refs/heads/mine")
			src.git("checkout", "--quiet", "--detach", "v1")
		}},
		{name: "利用者のリポジトリからの git clone", want: []string{refs + `ブランチ "main"。要らなければ`}, prepare: func(t *testing.T, _ *env, src source) {
			t.Helper()
			mine := source{t: t, dir: filepath.Join(t.TempDir(), "mine")}
			src.git("clone", "--quiet", r.dir, mine.dir)
			mine.commitAll("mine")
			remove(t, src.dir, ".")
			mine.git("clone", "--quiet", mine.dir, src.dir)
			src.git("remote", "set-url", "origin", r.dir)
			src.git("fetch", "--quiet", "--prune")
			src.git("tag", "--delete", "side", "sidenote", "v2note")
			src.git("checkout", "--quiet", "--detach", r.c1)
		}},
		{name: "除くファイルの設定", want: []string{settings + `"info/exclude"`}, prepare: func(t *testing.T, _ *env, src source) {
			t.Helper()
			put(t, src.dir, ".git/info/exclude", "mine\n")
		}},
		{name: "別の作業ツリー", want: []string{settings + `"worktrees/"`}, prepare: func(t *testing.T, _ *env, src source) {
			t.Helper()
			wt := source{t: t, dir: filepath.Join(t.TempDir(), "wt")}
			src.git("worktree", "add", "--quiet", "--detach", wt.dir)
			wt.commitAll("mine")
		}},
		{name: "リベースの途中", want: []string{settings + `"rebase-merge/"`}, prepare: func(_ *testing.T, _ *env, src source) {
			src.commitAll("mine")
			src.git("-c", "sequence.editor=echo break >", "rebase", "--quiet", "--interactive", "HEAD")
			src.git("checkout", "--quiet", "--detach", "v1")
		}},
		{name: "残ったロックのファイル", want: []string{settings + `"index.lock"`}, prepare: func(t *testing.T, _ *env, src source) {
			t.Helper()
			put(t, src.dir, ".git/index.lock", "")
		}},
		{name: "core.worktree", want: []string{settings + `"core.worktree"`}, prepare: func(t *testing.T, _ *env, src source) {
			t.Helper()
			src.git("config", "core.worktree", t.TempDir())
		}},
		{name: "欠けたオブジェクトを取得する設定", want: []string{settings + `"remote.origin.promisor"`}, prepare: func(_ *testing.T, _ *env, src source) {
			src.git("config", "remote.origin.promisor", "true")
		}},
		{name: "記録の無い、取得元のブランチから辿れないタグ", want: []string{refs + `タグ "sidenote"、タグ "v2note"、タグ "side"`}, prepare: func(t *testing.T, _ *env, src source) {
			t.Helper()
			remove(t, src.dir, ".git/"+originRefsFileName)
		}},
		{name: "取得元が消したタグ", want: []string{refs + `タグ "sidenote"。要らなければ`}, prepare: func(t *testing.T, e *env, src source) {
			t.Helper()
			// 取得元の履歴を変えるので、別の取得元に替える。
			own := newTaggedRepo(t)
			remove(t, src.dir, ".")
			e.sync(t, own.spec("hello", "v1"), r.spec("other", "v1"))
			own.git("tag", "--delete", "sidenote")
			e.opts.Update = true
			e.sync(t, own.spec("hello", "v2"), r.spec("other", "v1"))
			if got := src.git("tag", "--list", "sidenote"); got != "sidenote" {
				t.Fatalf("ソースのタグ = %q", got)
			}
		}},
		{name: "消えたオブジェクトを指すブランチ", want: []string{unknown}, prepare: func(t *testing.T, _ *env, src source) {
			t.Helper()
			put(t, src.dir, ".git/refs/heads/dev", strings.Repeat("1", 40)+"\n")
		}},
		{name: "壊れたブランチ", want: []string{unknown + "warning: ignoring broken ref refs/heads/dev"}, prepare: func(t *testing.T, _ *env, src source) {
			t.Helper()
			put(t, src.dir, ".git/refs/heads/dev", "broken\n")
		}},
		{name: "壊れた設定", want: []string{unknown + "fatal: bad config line"}, prepare: func(t *testing.T, _ *env, src source) {
			t.Helper()
			put(t, src.dir, ".git/config", "[core\n")
		}},
		{name: "git を起動できない", want: []string{unknown}, prepare: func(t *testing.T, e *env, _ source) {
			t.Helper()
			e.opts.Git = filepath.Join(t.TempDir(), "git")
		}},
		{name: "git がシグナルで終わる", want: []string{unknown + "git --no-replace-objects for-each-ref", "signal: killed"}, prepare: func(t *testing.T, e *env, _ source) {
			t.Helper()
			e.opts.Git = filepath.Join(t.TempDir(), "git")
			writeScript(t, e.opts.Git, "#!/bin/sh\ncase \"$*\" in *for-each-ref*) kill -9 $$ ;; esac\nexec git \"$@\"\n")
		}},
		{name: "失敗するフィルター", want: []string{unknown + `"long.txt"（`}, config: "[filter \"f\"]\n\tsmudge = false\n\trequired = true\n", prepare: func(t *testing.T, _ *env, src source) {
			t.Helper()
			put(t, src.dir, ".git/info/attributes", "long.txt filter=f\n")
			put(t, src.dir, "long.txt", "mine")
		}},
		{name: ".git が無い", want: []string{"git のリポジトリでない"}, prepare: func(t *testing.T, _ *env, src source) {
			t.Helper()
			remove(t, src.dir, ".git")
		}},
		{name: "ディレクトリでない", want: []string{"git のリポジトリでない"}, prepare: func(t *testing.T, _ *env, src source) {
			t.Helper()
			remove(t, src.dir, ".")
			if err := os.WriteFile(src.dir, []byte("mine"), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "git worktree のソース", want: []string{".git が別の場所のリポジトリを指している"}, prepare: func(t *testing.T, _ *env, src source) {
			t.Helper()
			remove(t, src.dir, ".")
			r.git("worktree", "add", "--quiet", "--detach", src.dir, "v1")
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if tt.name != "git worktree のソース" { // 取得元に git worktree を足すので、ほかと同時に動かさない
				t.Parallel()
			}
			e := newEnv(t)
			if tt.config != "" {
				e.setGitConfig(t, tt.config)
			}
			e.sync(t, r.spec("hello", "v1"), r.spec("other", "v1"))
			src := e.source(t, "hello")
			tt.prepare(t, e, src)
			before := snapshot(t, src.dir)

			out := e.sync(t, r.spec("other", "v1"))
			wantOutcomes(t, out, Outcome{Name: "other", Action: ActionUnchanged}, Outcome{Name: "hello", Action: ActionRemoved})
			msg := fmt.Sprint(out[1].Warning)
			for _, want := range append(tt.want, "ソースを "+src.dir+" に残した。") {
				if !strings.Contains(msg, want) {
					t.Errorf("Warning = %s\nwant %s を含む", msg, want)
				}
			}
			if strings.Contains(msg, "\n") || strings.Contains(msg, "secret") {
				t.Errorf("Warning = %q, want 認証の情報を含まない 1 行", msg)
			}
			if after := snapshot(t, src.dir); !maps.Equal(before, after) {
				t.Errorf("ソースが変わった:\n前 %q\n後 %q", before, after)
			}
			if _, err := os.Stat(filepath.Join(e.opts.ExtensionsDir, "hello")); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("拡張機能が残っている: %v", err)
			}
			if _, ok := e.lock(t).Extensions["hello"]; ok {
				t.Error("ロックファイルに記録が残っている")
			}
			wantOutcomes(t, e.sync(t, r.spec("other", "v1")), Outcome{Name: "other", Action: ActionUnchanged})
		})
	}
}

// 利用者のものが無いソースは、知らせずに消す。Sync と git が作る状態を、利用者のものと取り違えない。
func TestSyncRemoveDeletesCleanSource(t *testing.T) {
	t.Parallel()
	template := t.TempDir()
	writeScript(t, filepath.Join(template, "post-checkout"), "#!/bin/sh\n")
	for _, tt := range []struct {
		name    string
		config  string
		version string // 空なら v1
		prepare func(t *testing.T, e *env, r unsavedRepo, src source)
	}{
		{name: "取得したまま"},
		{name: "ブランチの版", version: "main"},
		{name: "取得元のブランチから辿れないタグの版", version: "side"},
		{name: "取得元のブランチから辿れない注釈付きのタグの版", version: "sidenote"},
		{name: "利用者のテンプレートのフックと設定", config: "[init]\n\ttemplateDir = TEMPLATE\n"},
		{name: "改行を変換する設定", config: "[core]\n\tautocrlf = true\n"},
		{name: "更新した後", prepare: func(t *testing.T, e *env, r unsavedRepo, _ source) {
			t.Helper()
			// 取得元に、ブランチから辿れないタグが増える。
			r.git("checkout", "--quiet", "--detach")
			r.commitExt("v3")
			r.git("tag", "-a", "-m", "v3", "v3")
			r.git("checkout", "--quiet", "main")
			wantOutcomes(t, e.sync(t, r.spec("hello", "v3")), Outcome{Name: "hello", Action: ActionUpdated})
		}},
		{name: "ビルドに失敗した後", prepare: func(t *testing.T, e *env, r unsavedRepo, _ source) {
			t.Helper()
			r.commit(map[string]string{"main.go": "package main\n\nfunc main() { undefined() }\n"})
			wantOutcomes(t, e.sync(t, r.spec("hello", "main")), Outcome{Name: "hello", Action: ActionFailed})
		}},
		{name: "取得元が履歴を書き換えた後", version: "main", prepare: func(t *testing.T, e *env, r unsavedRepo, _ source) {
			t.Helper()
			r.git("commit", "--quiet", "--amend", "-m", "rewritten")
			r.git("tag", "--force", "v2")
			r.git("tag", "--force", "-a", "-m", "note", "v2note")
			e.opts.Update = true
			wantOutcomes(t, e.sync(t, r.spec("hello", "main")), Outcome{Name: "hello", Action: ActionUpdated})
		}},
		{name: "取得元を変えた後", version: "main", prepare: func(t *testing.T, e *env, r unsavedRepo, _ source) {
			t.Helper()
			moved := &repo{t: t, dir: filepath.Join(t.TempDir(), "moved")}
			r.git("clone", "--quiet", r.dir, moved.dir)
			moved.commitExt("moved")
			wantOutcomes(t, e.sync(t, Spec{Name: "hello", Repo: moved.dir, Version: "main"}), Outcome{Name: "hello", Action: ActionUpdated})
		}},
		{name: "整理したソース", prepare: func(_ *testing.T, _ *env, _ unsavedRepo, src source) {
			src.git("gc", "--quiet", "--prune=now")
		}},
		{name: "取得元のコミットを指すブランチとタグ", prepare: func(_ *testing.T, _ *env, _ unsavedRepo, src source) {
			src.git("branch", "dev", "v2")
			src.git("tag", "mine", "v1")
		}},
		{name: "取得元へ送ったブランチ", prepare: func(t *testing.T, _ *env, _ unsavedRepo, src source) {
			t.Helper()
			src.git("checkout", "--quiet", "-b", "dev")
			put(t, src.dir, "main.go", "mine")
			src.commitAll("mine")
			src.git("push", "--quiet", "--set-upstream", "origin", "dev")
		}},
		{name: "消したファイルと空のディレクトリ", prepare: func(t *testing.T, _ *env, _ unsavedRepo, src source) {
			t.Helper()
			remove(t, src.dir, "main.go")
			if err := os.Mkdir(filepath.Join(src.dir, "empty"), 0o750); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "空のディレクトリ", prepare: func(t *testing.T, _ *env, _ unsavedRepo, src source) {
			t.Helper()
			remove(t, src.dir, ".")
			if err := os.Mkdir(src.dir, 0o750); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "途中で止まった git clone の跡", prepare: func(t *testing.T, _ *env, _ unsavedRepo, src source) {
			t.Helper()
			remove(t, src.dir, ".")
			if err := os.Mkdir(src.dir, 0o750); err != nil {
				t.Fatal(err)
			}
			src.git("init", "--quiet")
		}},
		{name: "ソースが無い", prepare: func(t *testing.T, _ *env, _ unsavedRepo, src source) {
			t.Helper()
			remove(t, src.dir, ".")
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := newTaggedRepo(t)
			e := newEnv(t)
			if tt.config != "" {
				dir := t.TempDir()
				put(t, dir, "config", "[alias]\n\tst = status\n")
				put(t, dir, "hooks/post-checkout", "#!/bin/sh\n")
				put(t, dir, "info/exclude", "*.swp\n")
				e.setGitConfig(t, strings.ReplaceAll(tt.config, "TEMPLATE", dir))
			}
			version := tt.version
			if version == "" {
				version = "v1"
			}
			wantOutcomes(t, e.sync(t, r.spec("hello", version)), Outcome{Name: "hello", Action: ActionInstalled})
			src := e.source(t, "hello")
			if tt.prepare != nil {
				tt.prepare(t, e, r, src)
			}
			out := e.sync(t)
			wantOutcomes(t, out, Outcome{Name: "hello", Action: ActionRemoved})
			if out[0].Warning != nil {
				t.Errorf("Warning = %v", out[0].Warning)
			}
			if _, err := os.Lstat(src.dir); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("ソースが残っている: %v", err)
			}
		})
	}
}

// 読めないファイルと、フィルターが終わらないファイルは、変更の有無を確かめられないので、理由を書いてソースを残す。
func TestSyncRemoveKeepsUnverified(t *testing.T) {
	t.Parallel()
	r := newUnsavedRepo(t)
	e := newEnv(t)
	e.sync(t, r.spec("slow", "v1"), r.spec("unreadable", "v1"))
	slow, unreadable := e.source(t, "slow"), e.source(t, "unreadable")
	put(t, slow.dir, "long.txt", "mine")
	put(t, slow.dir, ".git/info/attributes", "long.txt filter=slow\n")
	e.setGitConfig(t, "[filter \"slow\"]\n\tsmudge = sleep 1000\n")
	sub := filepath.Join(unreadable.dir, "sub")
	if err := os.Chmod(sub, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(sub, 0o700) }) //nolint:gosec // G302: テストの一時ディレクトリを消せるようにする

	s := newSyncer(e.opts)
	s.filterTimeout = time.Second
	out, err := s.sync(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	wantOutcomes(t, out, Outcome{Name: "slow", Action: ActionRemoved}, Outcome{Name: "unreadable", Action: ActionRemoved})
	wantFile(t, slow.dir, "long.txt", "mine")
	if want := `変更の有無を確かめられない: "long.txt"（git のフィルター slow が 1 秒以内に終わらないので`; !strings.Contains(fmt.Sprint(out[0].Warning), want) {
		t.Errorf("Warning = %v, want %s を含む", out[0].Warning, want)
	}
	if os.Geteuid() == 0 {
		return // root はどのディレクトリも読める
	}
	if _, err := os.Lstat(sub); err != nil {
		t.Errorf("sub: %v", err)
	}
	if want := `変更の有無を確かめられない: "sub"（`; !strings.Contains(fmt.Sprint(out[1].Warning), want) {
		t.Errorf("Warning = %v, want %s を含む", out[1].Warning, want)
	}
}

// symlink のソースは、リンクだけを消し、先のものを変えない。
func TestSyncRemoveSymlinkedSource(t *testing.T) {
	t.Parallel()
	r := newUnsavedRepo(t)
	e := newEnv(t)
	e.sync(t, r.spec("hello", "v1"))
	src := e.source(t, "hello")
	mine := source{t: t, dir: filepath.Join(t.TempDir(), "mine")}
	if err := os.Rename(src.dir, mine.dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(mine.dir, src.dir); err != nil {
		t.Fatal(err)
	}
	mine.commitAll("mine")
	put(t, mine.dir, "new.txt", "mine")
	before := snapshot(t, mine.dir)
	out := e.sync(t)
	wantOutcomes(t, out, Outcome{Name: "hello", Action: ActionRemoved})
	if out[0].Warning != nil {
		t.Errorf("Warning = %v", out[0].Warning)
	}
	if _, err := os.Lstat(src.dir); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("リンクが残っている: %v", err)
	}
	if after := snapshot(t, mine.dir); !maps.Equal(before, after) {
		t.Errorf("リンクの先が変わった:\n前 %q\n後 %q", before, after)
	}
}

// 残したソースは、同じ名前を設定に戻すと使う。取得元が違っても、利用者のブランチは残る。未コミットの変更があれば、更新と同じく失敗にする。
func TestSyncReusesKeptSource(t *testing.T) {
	t.Parallel()
	r, moved := newUnsavedRepo(t), newRepo(t)
	c3 := moved.commitExt("moved")
	for _, tt := range []struct {
		name, greeting, commit string
		spec                   Spec
	}{
		{"同じ取得元", "v2", r.c2, r.spec("hello", "v2")},
		{"違う取得元", "moved", c3, Spec{Name: "hello", Repo: moved.dir, Version: "main"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			e.sync(t, r.spec("hello", "v1"))
			src := e.source(t, "hello")
			src.git("checkout", "--quiet", "-b", "dev")
			dev := src.commitAll("mine")
			put(t, src.dir, "new.txt", "mine")
			if out := e.sync(t); out[0].Warning == nil {
				t.Fatal("ソースを残した知らせが無い")
			}

			out := e.sync(t, tt.spec)
			wantOutcomes(t, out, Outcome{Name: "hello", Action: ActionFailed})
			if !strings.Contains(fmt.Sprint(out[0].Err), `"new.txt": `+guideChanged) {
				t.Errorf("Err = %v, want new.txt の直し方", out[0].Err)
			}
			wantFile(t, src.dir, "new.txt", "mine")

			remove(t, src.dir, "new.txt")
			wantOutcomes(t, e.sync(t, tt.spec), Outcome{Name: "hello", Action: ActionInstalled, Commit: tt.commit})
			e.wantRuns(t, "hello", tt.greeting)
			if got := src.git("rev-parse", "refs/heads/dev"); got != dev {
				t.Errorf("dev = %s, want %s", got, dev)
			}
			// もう一度外しても、ブランチを残す。
			if out := e.sync(t); out[0].Warning == nil || src.git("rev-parse", "refs/heads/dev") != dev {
				t.Errorf("もう一度外した結果 = %+v", out)
			}
		})
	}
}

// ソースを確かめている間に取り消したら、ソースとロックファイルの記録を残し、次の Sync が続きを行う。
func TestSyncRemoveCanceled(t *testing.T) {
	t.Parallel()
	r := newUnsavedRepo(t)
	e := newEnv(t)
	e.sync(t, r.spec("hello", "v1"))
	ctx, cancel := context.WithCancel(context.Background())
	opts := e.opts
	opts.Progress = func(ev Event) {
		if ev.Phase == PhaseRemove {
			cancel()
		}
	}
	out, err := Sync(ctx, nil, opts)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	wantOutcomes(t, out, Outcome{Name: "hello", Action: ActionFailed})
	if _, err := os.Stat(e.source(t, "hello").dir); err != nil {
		t.Errorf("ソース: %v", err)
	}
	wantOutcomes(t, e.sync(t), Outcome{Name: "hello", Action: ActionRemoved})
	if _, err := os.Stat(e.source(t, "hello").dir); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("ソースが残っている: %v", err)
	}
}

// 無作為に操作したソースを消したなら、消す前にあったコミットとファイルの中身が、すべて取得元のリポジトリにある。
// 何も操作しなかったソースは、いつも消す。
func TestDiscardSourceRandom(t *testing.T) {
	t.Parallel()
	const seed = 1061
	rnd := rand.New(rand.NewPCG(seed, 0)) //nolint:gosec // G404: テストの入力を作る
	deleted, kept := 0, 0
	r := newTaggedRepo(t)
	for i := range 80 {
		s := newSyncer(Options{ExtensionsDir: filepath.Join(t.TempDir(), "extensions"), Env: testEnv})
		src := source{t: t, dir: s.srcDir("x")}
		ctx := context.Background()
		if err := s.clone(ctx, src.dir, r.dir); err != nil {
			t.Fatal(err)
		}
		src.git("checkout", "--quiet", "--detach", []string{"v1", "v2", "side", "sidenote", "origin/main"}[rnd.IntN(5)])
		var ops []string
		for n := range rnd.IntN(5) {
			name := fmt.Sprintf("n%d-%d", i, n)
			body := fmt.Sprintf("mine %d %d\n", i, n)
			dirty := src.git("status", "--porcelain") != ""
			op := []string{"edit", "edit back", "new", "stage", "commit", "branch", "tag", "note tag", "stash", "push", "fetch", "origin tag", "checkout", "delete branches", "gc"}[rnd.IntN(15)]
			switch op {
			case "edit":
				put(t, src.dir, "long.txt", body)
			case "edit back":
				put(t, src.dir, "long.txt", src.git("show", "HEAD:long.txt")+"\n")
			case "new":
				put(t, src.dir, name, body)
			case "stage":
				put(t, src.dir, name, body)
				src.git("add", name)
				remove(t, src.dir, name)
			case "commit":
				src.commitAll(body)
			case "branch":
				src.git("checkout", "--quiet", "-b", name)
			case "tag":
				src.git("tag", name)
			case "note tag":
				src.git("tag", "-a", "-m", body, name)
			case "stash":
				src.git("stash", "--quiet", "--include-untracked")
			case "push":
				src.git("push", "--quiet", "origin", "HEAD:refs/heads/"+name)
			case "fetch":
				if _, err := s.fetch(ctx, &target{spec: Spec{Name: "x", Repo: r.dir}}); err != nil {
					t.Fatal(err)
				}
			case "origin tag":
				r.git("tag", "-a", "-m", body, "o"+name, "side")
			case "checkout":
				if dirty {
					continue
				}
				src.git("checkout", "--quiet", "--detach", "v1")
			case "delete branches":
				if dirty {
					continue
				}
				src.git("checkout", "--quiet", "--detach")
				for b := range strings.FieldsSeq(src.git("for-each-ref", "--format=%(refname:short)", "refs/heads")) {
					src.git("branch", "--quiet", "-D", b)
				}
			case "gc":
				src.git("gc", "--quiet")
			}
			ops = append(ops, op)
		}

		// 消えると困るものを、実装と別に、取得元のリポジトリにあるかで決める。
		var objects []string
		objects = append(objects, strings.Fields(src.git("rev-list", "--all", "HEAD"))...)
		objects = append(objects, strings.Fields(src.git("for-each-ref", "--format=%(objectname)"))...)
		for line := range strings.Lines(src.git("ls-files", "--stage")) {
			objects = append(objects, strings.Fields(line)[1])
		}
		for name := range worktree(t, src) {
			path := filepath.Join(src.dir, name)
			if fi, err := os.Lstat(path); err == nil && fi.Mode().IsRegular() {
				b, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				objects = append(objects, blobHash(b, 40))
			}
		}
		var found bytes.Buffer
		err := s.runInput(ctx, r.dir, strings.NewReader(strings.Join(objects, "\n")+"\n"), nil, &found, &bytes.Buffer{}, "git", "cat-file", "--batch-check")
		if err != nil {
			t.Fatal(err)
		}
		var lost []string
		for line := range strings.Lines(found.String()) {
			if oid, ok := strings.CutSuffix(line, " missing\n"); ok {
				lost = append(lost, oid)
			}
		}

		err = s.discardSource(ctx, "x", r.dir)
		_, serr := os.Lstat(src.dir)
		if (err == nil) != errors.Is(serr, fs.ErrNotExist) {
			t.Fatalf("seed %d の %d 回目 %q: discardSource = %v、ソース = %v", seed, i, ops, err, serr)
		}
		if err == nil {
			deleted++
			if len(lost) > 0 {
				t.Fatalf("seed %d の %d 回目 %q: 取得元に無い %q があるのに消した", seed, i, ops, lost)
			}
			continue
		}
		kept++
		if len(ops) == 0 {
			t.Fatalf("seed %d の %d 回目: 操作していないソースを残した: %v", seed, i, err)
		}
	}
	if deleted < 20 || kept < 20 {
		t.Errorf("消した %d 回、残した %d 回; どちらも 20 以上にする", deleted, kept)
	}
}
