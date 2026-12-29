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
	"slices"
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

const (
	refsReason = "利用者が作ったか、取得したものと見分けられない参照がある: "
	headReason = "HEAD が、:ext sync が取り出したと確かめられないコミットを指している。このコミットを残すなら、設定に戻す前に、このディレクトリで git branch <名前> を実行する。"
)

// 設定から外した拡張機能のソースに、利用者のものがあれば、ソースを残して場所と理由を知らせる（#1061）。
// 拡張機能の削除は成功とし、ロックファイルの記録も消す。次の Sync は、同じ知らせを繰り返さない。
//
// req: FR-528
func TestSyncRemoveKeepsUsersSource(t *testing.T) {
	t.Parallel()
	r := newTaggedRepo(t)
	const (
		refs     = refsReason
		contents = "コミットに無い中身がある: "
		settings = "利用者が .git に足したものがある: "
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
		{name: "取得元のコミットを指すブランチ", want: []string{refs + `ブランチ "dev"。要らなければ`}, prepare: func(_ *testing.T, _ *env, src source) {
			src.git("branch", "dev", "v2")
		}},
		{name: "取得元のコミットを指す軽いタグ", want: []string{refs + `タグ "mine"。要らなければ`}, prepare: func(_ *testing.T, _ *env, src source) {
			src.git("tag", "mine", "v1")
		}},
		{name: "動かして戻した git clone のブランチ", want: []string{refs + `ブランチ "main"。要らなければ`}, prepare: func(_ *testing.T, _ *env, src source) {
			src.git("checkout", "--quiet", "main")
			src.commitAll("mine")
			src.git("reset", "--quiet", "--hard", r.c2)
			src.git("checkout", "--quiet", "--detach", "v1")
		}},
		{name: "ブランチを作らないコミット", want: []string{"残した。" + headReason + "要らなければ"}, prepare: func(t *testing.T, _ *env, src source) {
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
		{name: "コミットの無いブランチ", want: []string{"残した。" + contents + `"new.txt"、`}, prepare: func(t *testing.T, _ *env, src source) {
			t.Helper()
			src.git("checkout", "--quiet", "--orphan", "fresh")
			put(t, src.dir, "new.txt", "mine")
		}},
		{name: "入れ子の git リポジトリ", want: []string{contents + `"nested/"`}, prepare: func(_ *testing.T, _ *env, src source) {
			src.git("init", "--quiet", "nested")
		}},
		{name: "コミットと中身", want: []string{headReason + contents + `"new.txt"。要らなければ`}, prepare: func(t *testing.T, _ *env, src source) {
			t.Helper()
			src.commitAll("mine")
			put(t, src.dir, "new.txt", "mine")
		}},
		{name: "フック", want: []string{settings + `"hooks/pre-commit"`}, prepare: func(t *testing.T, _ *env, src source) {
			t.Helper()
			writeScript(t, filepath.Join(src.dir, ".git", "hooks", "pre-commit"), "#!/bin/sh\n")
		}},
		{name: "足したリモート", want: []string{settings + `"remote.fork.url"。要らなければ`}, prepare: func(_ *testing.T, _ *env, src source) {
			src.git("remote", "add", "fork", "https://user:secret@example.com/fork")
		}},
		{name: "URL を変えた origin", want: []string{"残した。origin の URL が、:ext sync の書いたものと違う。要らなければ"}, prepare: func(t *testing.T, _ *env, src source) {
			t.Helper()
			fork := filepath.Join(t.TempDir(), "fork.git")
			src.git("clone", "--quiet", "--bare", r.dir, fork)
			src.git("remote", "set-url", "origin", fork)
			src.commitAll("mine")
			src.git("push", "--quiet", "origin", "HEAD:refs/heads/mine")
			src.git("checkout", "--quiet", "--detach", "v1")
		}},
		{name: "利用者のリポジトリからの git clone", want: []string{refs + `ブランチ "main"。` + headReason}, prepare: func(t *testing.T, _ *env, src source) {
			t.Helper()
			mine := source{t: t, dir: filepath.Join(t.TempDir(), "mine")}
			src.git("clone", "--quiet", r.dir, mine.dir)
			mine.commitAll("mine")
			remove(t, src.dir, ".")
			mine.git("clone", "--quiet", mine.dir, src.dir)
			src.git("remote", "set-url", "origin", r.dir)
			src.git("fetch", "--quiet", "--prune")
			src.git("tag", "--delete", "side", "sidenote", "v1", "v2", "v2note")
			src.git("checkout", "--quiet", "--detach", r.c1)
		}},
		{name: "除くファイルと属性の設定", want: []string{settings + `"info/exclude"、"info/attributes"`}, prepare: func(t *testing.T, _ *env, src source) {
			t.Helper()
			put(t, src.dir, ".git/info/exclude", "mine\n")
			put(t, src.dir, ".git/info/attributes", "*.txt text\n")
		}},
		{name: "別の作業ツリー", want: []string{refs + `git worktree "wt"。要らなければ`}, prepare: func(t *testing.T, _ *env, src source) {
			t.Helper()
			src.git("worktree", "add", "--quiet", "--detach", filepath.Join(t.TempDir(), "wt"))
		}},
		{name: "リベースの途中", want: []string{settings + `"rebase-merge"`}, prepare: func(_ *testing.T, _ *env, src source) {
			src.commitAll("mine")
			src.git("-c", "sequence.editor=echo break >", "rebase", "--quiet", "--interactive", "HEAD")
			src.git("checkout", "--quiet", "--detach", "v1")
		}},
		{name: "利用者の、取得元のコミットの取り出し", want: []string{"残した。" + headReason + "要らなければ"}, prepare: func(_ *testing.T, _ *env, src source) {
			src.git("checkout", "--quiet", "--detach", "v2")
		}},
		{name: "取り出しの前からあり、取り出しで変わったフック", want: []string{settings + `"hooks/post-merge"。要らなければ`}, config: "[filter \"hook\"]\n\tsmudge = \"echo hook >.git/hooks/post-merge; cat\"\n", prepare: func(t *testing.T, e *env, src source) {
			t.Helper()
			put(t, src.dir, ".git/hooks/post-merge", "mine\n")
			put(t, src.dir, ".git/info/attributes", "v2only.txt filter=hook\n")
			wantOutcomes(t, e.sync(t, r.spec("hello", "v2"), r.spec("other", "v1")),
				Outcome{Name: "hello", Action: ActionUpdated}, Outcome{Name: "other", Action: ActionUnchanged})
			wantFile(t, src.dir, ".git/hooks/post-merge", "hook\n")
			remove(t, src.dir, ".git/info/attributes")
		}},
		{name: "自分のコミットを version に書いたもの", want: []string{headReason}, prepare: func(t *testing.T, e *env, src source) {
			t.Helper()
			mine := src.commitAll("mine")
			wantOutcomes(t, e.sync(t, r.spec("hello", mine), r.spec("other", "v1")),
				Outcome{Name: "hello", Action: ActionUpdated, Commit: mine}, Outcome{Name: "other", Action: ActionUnchanged})
		}},
		{name: "読めない記録", want: []string{refs + `タグ "side"、タグ "sidenote"、タグ "v1" ほか 2 件`}, prepare: func(t *testing.T, _ *env, src source) {
			t.Helper()
			put(t, src.dir, ".git/"+sourceRecordFileName, `{"refs":`)
		}},
		{name: "core.worktree", want: []string{settings + `"core.worktree"`}, prepare: func(t *testing.T, _ *env, src source) {
			t.Helper()
			src.git("config", "core.worktree", t.TempDir())
		}},
		{name: "欠けたオブジェクトを取得する設定", want: []string{settings + `"remote.origin.promisor"`}, prepare: func(_ *testing.T, _ *env, src source) {
			src.git("config", "remote.origin.promisor", "true")
		}},
		{name: "記録の無いタグ", want: []string{"残した。" + refs + `タグ "side"、タグ "sidenote"、タグ "v1" ほか 2 件。` + headReason + "要らなければ"}, prepare: func(t *testing.T, _ *env, src source) {
			t.Helper()
			remove(t, src.dir, ".git/"+sourceRecordFileName)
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
		{name: "git がシグナルで終わる", want: []string{unknown + "git for-each-ref", "signal: killed"}, prepare: func(t *testing.T, e *env, _ source) {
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

// 取得元が履歴を書き換えるかブランチを消すと、利用者の参照の指すコミットは取得元から失われる。
// 最後に取得した情報では取得元にあるように見えても、利用者の参照があれば、ソースを残す（PR #1112 のレビュー）。
func TestSyncRemoveKeepsRefsAfterOriginChanges(t *testing.T) {
	t.Parallel()
	rewrite := func(r unsavedRepo) {
		r.git("tag", "--delete", "v2", "v2note")
		r.git("commit", "--quiet", "--amend", "-m", "rewritten")
	}
	for _, tt := range []struct {
		name, want string
		change     func(t *testing.T, e *env, r unsavedRepo, src source)
	}{
		{"書き換えを取得した後に、前のコミットに付けたブランチ", `ブランチ "keep-old"`, func(_ *testing.T, _ *env, r unsavedRepo, src source) {
			rewrite(r)
			src.git("fetch", "--quiet")
			src.git("branch", "keep-old", r.c2)
		}},
		{"書き換えを取得した後に、前のコミットに付けたタグ", `タグ "keep-old"`, func(_ *testing.T, _ *env, r unsavedRepo, src source) {
			rewrite(r)
			src.git("fetch", "--quiet")
			src.git("tag", "keep-old", r.c2)
		}},
		{"書き換えを取得していない", `ブランチ "keep-old"`, func(_ *testing.T, _ *env, r unsavedRepo, src source) {
			src.git("branch", "keep-old", "origin/main")
			rewrite(r)
		}},
		{"取得元へ送ったブランチを、取得元が消した", `ブランチ "dev"`, func(_ *testing.T, _ *env, r unsavedRepo, src source) {
			src.git("checkout", "--quiet", "-b", "dev")
			src.commitAll("mine")
			src.git("push", "--quiet", "origin", "dev")
			src.git("checkout", "--quiet", "--detach", "main")
			r.git("branch", "-D", "dev")
		}},
		{"取得元へ送ったタグを、更新の後に取得元が消した", `タグ "mine"`, func(t *testing.T, e *env, r unsavedRepo, src source) {
			t.Helper()
			src.commitAll("mine")
			src.git("tag", "mine")
			src.git("push", "--quiet", "origin", "mine")
			r.commitExt("v3")
			e.opts.Update = true
			wantOutcomes(t, e.sync(t, r.spec("hello", "main")), Outcome{Name: "hello", Action: ActionUpdated})
			r.git("tag", "--delete", "mine")
		}},
		{"git pull したブランチ", `ブランチ "main"`, func(_ *testing.T, _ *env, r unsavedRepo, src source) {
			r.commitExt("v3")
			src.git("checkout", "--quiet", "main")
			src.git("pull", "--quiet")
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := newTaggedRepo(t)
			e := newEnv(t)
			e.sync(t, r.spec("hello", "main"))
			src := e.source(t, "hello")
			tt.change(t, e, r, src)
			before := snapshot(t, src.dir)
			out := e.sync(t)
			wantOutcomes(t, out, Outcome{Name: "hello", Action: ActionRemoved})
			if want := "残した。" + refsReason + tt.want + "。要らなければ"; !strings.Contains(fmt.Sprint(out[0].Warning), want) {
				t.Errorf("Warning = %v\nwant %s を含む", out[0].Warning, want)
			}
			if after := snapshot(t, src.dir); !maps.Equal(before, after) {
				t.Errorf("ソースが変わった:\n前 %q\n後 %q", before, after)
			}
		})
	}
}

// 利用者がブランチを作らずにコミットして取得元へ送り、取得元がそのブランチを消しても、HEAD が指していればソースを残す。
// reflog の行と期限切れによらない（PR #1112 の再レビュー）。
func TestSyncRemoveKeepsSentHead(t *testing.T) {
	t.Parallel()
	send := func(src source, message string) string {
		src.git("checkout", "--quiet", "--detach")
		mine := src.commitAll(message)
		src.git("push", "--quiet", "origin", "HEAD:refs/heads/dev")
		return mine
	}
	for _, tt := range []struct {
		name   string
		change func(t *testing.T, e *env, r unsavedRepo, src source) string // HEAD の、利用者のコミットを返す
	}{
		{"reflog の早送りの行に似た件名", func(_ *testing.T, _ *env, _ unsavedRepo, src source) string {
			return send(src, "docs: Fast-forward")
		}},
		{"reflog の期限が切れた後の、同じコミットの Sync", func(t *testing.T, e *env, r unsavedRepo, src source) string {
			t.Helper()
			mine := send(src, "mine")
			src.git("reflog", "expire", "--expire=now", "--all")
			wantOutcomes(t, e.sync(t, r.spec("hello", "dev")), Outcome{Name: "hello", Action: ActionUpdated, Commit: mine})
			return mine
		}},
		{"作った行だけの期限切れ", func(_ *testing.T, _ *env, _ unsavedRepo, src source) string {
			mine := send(src, "mine")
			src.git("checkout", "--quiet", "--detach", "v1")
			src.git("reflog", "expire", "--expire=now", "--all")
			src.git("checkout", "--quiet", "--detach", mine)
			return mine
		}},
		{"消した git worktree で作ったコミット", func(t *testing.T, _ *env, _ unsavedRepo, src source) string {
			t.Helper()
			wt := source{t: t, dir: filepath.Join(t.TempDir(), "wt")}
			src.git("worktree", "add", "--quiet", "--detach", wt.dir)
			mine := send(wt, "mine")
			src.git("worktree", "remove", wt.dir)
			src.git("checkout", "--quiet", "--detach", "origin/dev")
			return mine
		}},
		{"URL を戻した fork のコミット", func(t *testing.T, _ *env, r unsavedRepo, src source) string {
			t.Helper()
			fork := &repo{t: t, dir: filepath.Join(t.TempDir(), "fork")}
			r.git("clone", "--quiet", r.dir, fork.dir)
			mine := fork.commitExt("fork")
			src.git("remote", "set-url", "origin", fork.dir)
			src.git("fetch", "--quiet")
			src.git("checkout", "--quiet", "--detach", "origin/main")
			src.git("remote", "set-url", "origin", r.dir)
			return mine
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := newTaggedRepo(t)
			e := newEnv(t)
			e.sync(t, r.spec("hello", "v1"))
			src := e.source(t, "hello")
			mine := tt.change(t, e, r, src)
			for ref := range strings.FieldsSeq(r.git("for-each-ref", "--format=%(refname)", "refs/heads/dev")) {
				r.git("update-ref", "-d", ref)
			}
			out := e.sync(t)
			wantOutcomes(t, out, Outcome{Name: "hello", Action: ActionRemoved})
			if want := "残した。" + headReason + "要らなければ"; !strings.Contains(fmt.Sprint(out[0].Warning), want) {
				t.Fatalf("Warning = %v\nwant %s を含む", out[0].Warning, want)
			}
			if got := src.git("rev-parse", "HEAD"); got != mine {
				t.Errorf("HEAD = %s, want %s", got, mine)
			}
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
		{name: "取得元が履歴を書き換えて、タグとブランチを消した後", version: "main", prepare: func(t *testing.T, e *env, r unsavedRepo, src source) {
			t.Helper()
			r.git("checkout", "--quiet", "--orphan", "fresh")
			r.git("commit", "--quiet", "-m", "fresh")
			r.git("branch", "--force", "main")
			r.git("checkout", "--quiet", "main")
			r.git("tag", "--delete", "v2", "v2note", "side", "sidenote")
			e.opts.Update = true
			wantOutcomes(t, e.sync(t, r.spec("hello", "main")), Outcome{Name: "hello", Action: ActionUpdated})
			src.git("reflog", "expire", "--expire=now", "--all")
		}},
		{name: "取得元が書き換えた後の、利用者の git fetch", version: "main", prepare: func(t *testing.T, _ *env, r unsavedRepo, src source) {
			t.Helper()
			r.git("tag", "--delete", "v2", "v2note")
			r.git("commit", "--quiet", "--amend", "-m", "rewritten")
			src.git("fetch", "--quiet", "--prune")
		}},
		{name: "取得元が書き換えた後の、失敗した更新", version: "main", prepare: func(t *testing.T, e *env, r unsavedRepo, src source) {
			t.Helper()
			r.git("tag", "--delete", "v2", "v2note")
			r.git("commit", "--quiet", "--amend", "-m", "rewritten")
			wantOutcomes(t, e.sync(t, r.spec("hello", "nosuch")), Outcome{Name: "hello", Action: ActionFailed})
			put(t, src.dir, "x", "")
			r.git("tag", "next")
			wantOutcomes(t, e.sync(t, r.spec("hello", "next")), Outcome{Name: "hello", Action: ActionFailed})
			remove(t, src.dir, "x")
		}},
		{name: "ロックファイルの、取得元の参照から辿れないコミット", version: "main", prepare: func(t *testing.T, e *env, r unsavedRepo, src source) {
			t.Helper()
			r.git("tag", "--delete", "v2", "v2note")
			r.git("config", "uploadpack.allowAnySHA1InWant", "true")
			r.git("commit", "--quiet", "--amend", "-m", "rewritten")
			remove(t, src.dir, ".")
			remove(t, e.opts.ExtensionsDir, "hello")
			wantOutcomes(t, e.sync(t, r.spec("hello", "main")), Outcome{Name: "hello", Action: ActionInstalled, Commit: r.c2})
		}},
		{name: "届かない取得元に変えた後", prepare: func(t *testing.T, e *env, _ unsavedRepo, _ source) {
			t.Helper()
			wantOutcomes(t, e.sync(t, Spec{Name: "hello", Repo: filepath.Join(t.TempDir(), "none"), Version: "v1"}), Outcome{Name: "hello", Action: ActionFailed})
		}},
		{name: "ビルドの通らない、タグの無い取得元に変えた後", prepare: func(t *testing.T, e *env, _ unsavedRepo, _ source) {
			t.Helper()
			fork := newRepo(t)
			files := extFiles("fork")
			files["main.go"] = "package main\n\nfunc main() { undefined() }\n"
			fork.commit(files)
			wantOutcomes(t, e.sync(t, Spec{Name: "hello", Repo: fork.dir, Version: "main"}), Outcome{Name: "hello", Action: ActionFailed})
		}},
		{name: "取得元のタグとブランチが多い", version: "main", prepare: func(t *testing.T, e *env, r unsavedRepo, _ source) {
			t.Helper()
			var input strings.Builder
			for i := range 2000 {
				fmt.Fprintf(&input, "create refs/tags/t%d %s\ncreate refs/heads/b%d %s\n", i, r.c1, i, r.c2)
			}
			s := newSyncer(e.opts)
			if err := s.runInput(context.Background(), r.dir, strings.NewReader(input.String()), nil, &bytes.Buffer{}, &bytes.Buffer{}, "git", "update-ref", "--stdin"); err != nil {
				t.Fatal(err)
			}
			r.commitExt("v3")
			e.opts.Update = true
			wantOutcomes(t, e.sync(t, r.spec("hello", "main")), Outcome{Name: "hello", Action: ActionUpdated})
		}},
		{name: "取り出しの途中でフックを置くフィルター", config: "[filter \"hook\"]\n\tsmudge = \"echo hook >.git/hooks/post-merge; cat\"\n[core]\n\tattributesFile = TEMPLATE/attributes\n", prepare: func(t *testing.T, e *env, r unsavedRepo, src source) {
			t.Helper()
			wantFile(t, src.dir, ".git/hooks/post-merge", "hook\n")
			wantOutcomes(t, e.sync(t, r.spec("hello", "v2")), Outcome{Name: "hello", Action: ActionUpdated})
		}},
		{name: "全体の設定で取得するメモ", version: "main", config: "[remote \"origin\"]\n\tfetch = +refs/notes/*:refs/notes/*\n", prepare: func(t *testing.T, e *env, r unsavedRepo, src source) {
			t.Helper()
			for _, note := range []string{"one", "two"} {
				r.git("notes", "add", "--force", "-m", note, r.c1)
				r.commitExt(note)
				e.opts.Update = true
				wantOutcomes(t, e.sync(t, r.spec("hello", "main")), Outcome{Name: "hello", Action: ActionUpdated})
				if got := src.git("notes", "show", r.c1); got != note {
					t.Fatalf("メモ = %q, want %q", got, note)
				}
			}
		}},
		{name: "分かれたインデックス", config: "[core]\n\tsplitIndex = true\n"},
		{name: "reflog を書かない設定", config: "[core]\n\tlogAllRefUpdates = false\n"},
		{name: "ほかのリモートの名前", version: "main", config: "[clone]\n\tdefaultRemoteName = upstream\n"},
		{name: "ほかのリモートの名前で取得した、記録とタグの無いソース", config: "[clone]\n\tdefaultRemoteName = upstream\n", prepare: func(t *testing.T, e *env, r unsavedRepo, src source) {
			t.Helper()
			remove(t, src.dir, ".")
			r.git("tag", "--delete", "v1", "v2", "v2note", "side", "sidenote")
			r.git("clone", "--quiet", "--origin", "upstream", r.dir, src.dir)
			r.commitExt("v3")
			wantOutcomes(t, e.sync(t, r.spec("hello", "main")), Outcome{Name: "hello", Action: ActionUpdated})
		}},
		{name: "ブランチの設定を足す設定", config: "[branch]\n\tautoSetupRebase = always\n"},
		{name: "取得した後に変えたテンプレート", config: "[init]\n\ttemplateDir = TEMPLATE\n", prepare: func(_ *testing.T, e *env, _ unsavedRepo, _ source) {
			e.opts.Env = testEnv
		}},
		{name: "フィルターのキャッシュと、git の知らないファイル", prepare: func(t *testing.T, _ *env, _ unsavedRepo, src source) {
			t.Helper()
			put(t, src.dir, ".git/lfs/objects/x", "cache")
			put(t, src.dir, ".git/unknown", "")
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
				put(t, dir, "attributes", "long.txt filter=hook\n")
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

// 取得元の変更、Sync、利用者の操作を無作為に混ぜたソースを消したなら、次のことが成り立つ。どれも、実装と別に、操作の記録から求める。
//
//   - 利用者が作った参照が 1 つも無い
//   - HEAD のコミットは、取得元にあったことがある。利用者がこのソースで作ったものなら、Sync が取得元のブランチとして取り出している
//   - 作業ツリーとインデックスの中身は、すべて取得元にあったことがある
//
// 逆に、利用者が HEAD にも参照にもファイルにも触っていないソースは、取得元の変更と Sync の結果によらず、いつも消す。
func TestDiscardSourceRandom(t *testing.T) {
	t.Parallel()
	const seed = 1061
	rnd := rand.New(rand.NewPCG(seed, 0)) //nolint:gosec // G404: テストの入力を作る
	// ビルドの代わりに、空の実行ファイルを置く。
	fakeGo := filepath.Join(t.TempDir(), "go")
	writeScript(t, fakeGo, "#!/bin/sh\nwhile [ \"$1\" != -o ]; do shift; done\n: >\"$2\"\n")
	ctx := context.Background()
	user := newSyncer(Options{Env: userEnv})
	deleted, kept := 0, 0
	for i := range 60 {
		r := newUnsavedRepo(t)
		e := newEnv(t)
		e.opts.Go = fakeGo
		s := newSyncer(e.opts)
		src := e.source(t, "hello")
		// ever は、取得元に一度でもあったものをすべて持つリポジトリである。
		ever := newRepo(t)
		archive := func() { ever.git("fetch", "--quiet", "--no-tags", r.dir, "+refs/*:refs/ever/*") }
		archive()
		e.sync(t, r.spec("hello", []string{"v1", "v2", "main"}[rnd.IntN(3)]))

		var ops []string
		refs := map[string]bool{}    // 利用者が作った参照
		commits := map[string]bool{} // 利用者がこのソースで作ったコミット
		taken := map[string]bool{}   // Sync が HEAD をほかから動かして取り出したコミット
		var sent []string            // 利用者のコミットを送った、取得元のブランチ
		touched := false             // 利用者が、参照、HEAD、ファイルのどれかを変えたか
		// try は、失敗してもよい git をソースで実行する。
		try := func(args ...string) bool {
			_, err := user.git(ctx, src.dir, args...)
			return err == nil
		}
		userOps, originOps := rnd.IntN(3) > 0, rnd.IntN(4) > 0
		for n := range 1 + rnd.IntN(7) {
			name, body := fmt.Sprintf("n%d", n), fmt.Sprintf("mine %d %d\n", i, n)
			choices := []string{"sync", "update", "update", "fetch", "gc"}
			changes := []string{
				"edit", "new", "stage", "commit", "branch", "tag", "note tag", "stash", "push", "pull", "unref", "restore", "worktree",
				"checkout", "send", "send", "expire", "sent worktree",
			}
			if originOps {
				choices = append(choices, "origin commit", "origin rewrite", "origin branch", "origin delete", "origin tag")
			}
			if userOps {
				choices = append(choices, changes...)
			}
			op := choices[rnd.IntN(len(choices))]
			before := src.git("rev-parse", "HEAD")
			switch op {
			case "origin commit":
				r.commitExt("origin " + body)
			case "origin rewrite":
				r.git("commit", "--quiet", "--amend", "-m", "rewritten "+body)
			case "origin branch":
				r.git("branch", "--force", "o"+name)
			case "origin delete":
				for ref := range strings.FieldsSeq(r.git("for-each-ref", "--format=%(refname)")) {
					if ref != "refs/heads/main" && rnd.IntN(2) == 0 {
						r.git("update-ref", "-d", ref)
					}
				}
			case "origin tag":
				tree := r.git("rev-parse", "HEAD^{tree}")
				r.git("tag", "-a", "-m", body, "o"+name, r.git("commit-tree", "-m", body, tree))
			case "sync", "update":
				e.opts.Update = op == "update"
				versions := append([]string{"v1", "v2", "main", "main", "nosuch"}, sent...)
				if _, err := Sync(ctx, []Spec{r.spec("hello", versions[rnd.IntN(len(versions))])}, e.opts); err != nil {
					t.Fatal(err)
				}
				if now := src.git("rev-parse", "HEAD"); now != before {
					taken[now] = true
				}
			case "fetch":
				// 利用者の git fetch で届いたタグは、利用者のものと見分けられない。
				tags := src.git("tag")
				try("fetch", "--quiet", "--prune", "origin")
				touched = touched || src.git("tag") != tags
			case "checkout":
				targets := []string{"v1", "origin/main"}
				for _, name := range sent {
					targets = append(targets, "origin/"+name)
				}
				try("checkout", "--quiet", "--detach", targets[rnd.IntN(len(targets))])
			case "send":
				// ブランチを作らずにコミットして、取得元へ送る。件名は、reflog の早送りの行に似せる。
				src.git("checkout", "--quiet", "--detach")
				commits[src.commitAll(body+": Fast-forward")] = true
				if try("push", "--quiet", "origin", "HEAD:refs/heads/"+name) {
					sent = append(sent, name)
				}
			case "expire":
				src.git("reflog", "expire", "--expire=now", "--all")
			case "sent worktree":
				// コミットを作った reflog は、git worktree と一緒に消える。
				wt := source{t: t, dir: filepath.Join(t.TempDir(), name)}
				src.git("worktree", "add", "--quiet", "--detach", wt.dir)
				commits[wt.commitAll(body)] = true
				if try("push", "--quiet", "origin", wt.git("rev-parse", "HEAD")+":refs/heads/"+name) {
					sent = append(sent, name)
				}
				src.git("worktree", "remove", "--force", wt.dir)
				try("checkout", "--quiet", "--detach", "origin/"+name)
			case "gc":
				src.git("gc", "--quiet")
			case "edit":
				put(t, src.dir, "long.txt", body)
			case "new":
				put(t, src.dir, name, body)
			case "stage":
				put(t, src.dir, name, body)
				src.git("add", name)
				remove(t, src.dir, name)
			case "commit":
				commits[src.commitAll(body)] = true
			case "branch":
				src.git("checkout", "--quiet", "-b", name)
				refs["refs/heads/"+name] = true
			case "tag":
				src.git("tag", name)
				refs["refs/tags/"+name] = true
			case "note tag":
				src.git("tag", "-a", "-m", body, name)
				refs["refs/tags/"+name] = true
			case "stash":
				if try("stash", "--quiet", "--include-untracked") && try("rev-parse", "--verify", "refs/stash") {
					refs["refs/stash"] = true
				}
			case "push":
				if try("push", "--quiet", "origin", "HEAD:refs/heads/"+name) {
					try("push", "--quiet", "origin", "--tags")
				}
			case "pull":
				if try("checkout", "--quiet", "main") {
					main := src.git("rev-parse", "main")
					try("pull", "--quiet", "--ff-only")
					refs["refs/heads/main"] = refs["refs/heads/main"] || src.git("rev-parse", "main") != main
				}
			case "unref":
				// 参照をすべて消し、HEAD だけを残す。
				src.git("checkout", "--quiet", "--detach")
				for ref := range refs {
					try("update-ref", "-d", ref)
				}
				clear(refs)
			case "restore":
				src.git("reset", "--quiet", "--hard")
				src.git("clean", "-ffdxq")
			case "worktree":
				src.git("worktree", "add", "--quiet", "--detach", filepath.Join(t.TempDir(), name))
				refs["worktrees/"+name] = true
			}
			if op == "commit" && try("symbolic-ref", "--quiet", "HEAD") {
				refs[src.git("symbolic-ref", "HEAD")] = true
			}
			archive()
			touched = touched || slices.Contains(changes, op)
			ops = append(ops, fmt.Sprintf("%s (%.7s)", op, before))
		}

		var problems []string
		for ref, exists := range refs {
			if exists {
				problems = append(problems, "利用者の参照 "+ref)
			}
		}
		head := src.git("rev-parse", "HEAD")
		if commits[head] && !taken[head] {
			problems = append(problems, "利用者のコミット "+head)
		}
		objects := []string{head}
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
		err := s.runInput(ctx, ever.dir, strings.NewReader(strings.Join(objects, "\n")+"\n"), nil, &found, &bytes.Buffer{}, "git", "cat-file", "--batch-check")
		if err != nil {
			t.Fatal(err)
		}
		for line := range strings.Lines(found.String()) {
			if oid, ok := strings.CutSuffix(line, " missing\n"); ok {
				problems = append(problems, "取得元に無い "+oid)
			}
		}

		e.opts.Update = false
		out := e.sync(t)
		wantOutcomes(t, out, Outcome{Name: "hello", Action: ActionRemoved})
		_, serr := os.Lstat(src.dir)
		if (out[0].Warning == nil) != errors.Is(serr, fs.ErrNotExist) {
			t.Fatalf("seed %d の %d 回目 %q: Warning = %v、ソース = %v", seed, i, ops, out[0].Warning, serr)
		}
		if out[0].Warning == nil {
			deleted++
			if len(problems) > 0 {
				t.Fatalf("seed %d の %d 回目 %q: 消した。%q", seed, i, ops, problems)
			}
			continue
		}
		kept++
		if !touched {
			t.Fatalf("seed %d の %d 回目 %q: 利用者が触っていないソースを残した: %v", seed, i, ops, out[0].Warning)
		}
	}
	if deleted < 15 || kept < 15 {
		t.Errorf("消した %d 回、残した %d 回; どちらも 15 以上にする", deleted, kept)
	}
}
