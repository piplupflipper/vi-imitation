package extmgr

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// 取得元（origin）の無いソースは、消さずに origin を足して続ける。利用者のブランチ、コミット、リモートは残る（#1061）。
func TestSyncRestoresOrigin(t *testing.T) {
	t.Parallel()
	r := newUnsavedRepo(t)
	for _, tt := range []struct {
		name    string
		version string
		prepare func(src source)
	}{
		{"origin を消した", "v2", func(src source) { src.git("remote", "remove", "origin") }},
		{"origin を消した、ブランチの版", "main", func(src source) { src.git("remote", "remove", "origin") }},
		{"origin の名前を変えた", "v2", func(src source) { src.git("remote", "rename", "origin", "upstream") }},
		// origin を足す途中で止まった形である。
		{"URL だけが無い", "main", func(src source) {
			src.git("remote", "remove", "origin")
			src.git("config", "remote.origin.fetch", defaultFetchSpec)
		}},
		// 直接 clone していた版が、URL を書いた後で止まった形である。
		{"fetch の設定だけが無い", "main", func(src source) { src.git("config", "--unset-all", "remote.origin.fetch") }},
		{"別の URL の origin", "main", func(src source) { src.git("remote", "set-url", "origin", "/nonexistent") }},
		{"worktree ごとの設定にある", "main", func(src source) {
			src.git("remote", "remove", "origin")
			src.git("config", "extensions.worktreeConfig", "true")
			src.git("config", "--worktree", "remote.origin.fetch", defaultFetchSpec)
			src.git("config", "--worktree", "remote.origin.url", r.dir)
		}},
		{"worktree ごとの設定を使うが、origin が無い", "main", func(src source) {
			src.git("remote", "remove", "origin")
			src.git("config", "extensions.worktreeConfig", "true")
		}},
		{"include にある", "main", func(src source) {
			src.git("remote", "remove", "origin")
			src.git("config", "--file", ".git/included", "remote.origin.fetch", defaultFetchSpec)
			src.git("config", "--file", ".git/included", "remote.origin.url", r.dir)
			src.git("config", "include.path", "included")
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			// 全体の設定の fetch の行を、ソースの設定と取り違えない（PR #1072 のレビュー）。
			e.setGitConfig(t, "[remote \"origin\"]\n\tfetch = +refs/pull/*/head:refs/remotes/origin/pr/*\n")
			e.sync(t, r.spec("hello", "v1"))
			src := e.source(t, "hello")
			src.git("checkout", "--quiet", "-b", "dev")
			dev := (&repo{t: t, dir: src.dir}).commit(map[string]string{"main.go": "mine"})
			src.git("config", "user.note", "mine")
			tt.prepare(src)
			upstream := strings.Contains(src.git("remote"), "upstream")
			// 遠隔追跡ブランチが残っていて版を解決できることに頼らないように、消しておく。
			for ref := range strings.Lines(src.git("for-each-ref", "--format=%(refname)", "refs/remotes/origin")) {
				src.git("update-ref", "-d", strings.TrimSpace(ref))
			}

			// 未コミットの変更があれば、origin を足した後の確かめが失敗にし、どれも残る。
			put(t, src.dir, "note.txt", "mine")
			out := e.sync(t, r.spec("hello", tt.version))
			wantOutcomes(t, out, Outcome{Name: "hello", Action: ActionFailed, Commit: r.c1})
			if !strings.Contains(fmt.Sprint(out[0].Err), `"note.txt": `+guideChanged) {
				t.Errorf("Err = %v, want note.txt の案内", out[0].Err)
			}
			wantFile(t, src.dir, "note.txt", "mine")
			remove(t, src.dir, "note.txt")

			wantOutcomes(t, e.sync(t, r.spec("hello", tt.version)), Outcome{Name: "hello", Action: ActionUpdated, Commit: r.c2})
			e.wantRuns(t, "hello", "v2")
			if got := src.git("rev-parse", "refs/heads/dev"); got != dev {
				t.Errorf("dev = %s, want %s", got, dev)
			}
			if got := src.git("config", "user.note"); got != "mine" {
				t.Errorf("利用者の設定 = %q", got)
			}
			// 既にある設定を、重ねて書かない。
			for key, want := range map[string]string{"remote.origin.url": r.dir, "remote.origin.fetch": defaultFetchSpec} {
				if got := src.git("config", "--get-all", key); got != want {
					t.Errorf("%s = %q, want %q だけ", key, got, want)
				}
			}
			if upstream && src.git("remote", "get-url", "upstream") != r.dir {
				t.Error("upstream が変わった")
			}
		})
	}
}

// fixGuide は、原因がソース自体にあると確かめられないときの、誤りの 1 行目の終わりである。
const fixGuide = "）。誤りを直してから、:ext sync をやり直す"

// 使えないソースは、中身を変えずに失敗にする。直すか、消してやり直すと、更新が進む。
// 消す案内を出すのは、原因がソース自体にあると確かめられたときだけである（#1061）。
func TestSyncKeepsUnusableSource(t *testing.T) {
	t.Parallel()
	const reclone = "）。" + unusableSourceText
	r := newUnsavedRepo(t)
	removeSource := func(t *testing.T, src source) { t.Helper(); remove(t, src.dir, ".") }
	for _, tt := range []struct {
		name    string
		prepare func(t *testing.T, src source)
		// want は、誤りの 1 行目で、ソースのパスに続く文である。guide は、1 行目の終わりである。
		want, guide string
		follow      func(t *testing.T, src source)
		// root は、root で動くと準備できないことを表す。
		root bool
	}{
		{name: "HEAD を読めない", want: "を git のリポジトリとして読めない（fatal: not a git repository: '.git'", guide: reclone, follow: removeSource, prepare: func(t *testing.T, src source) {
			t.Helper()
			put(t, src.dir, ".git/HEAD", "")
		}},
		{name: "HEAD が無い", want: "を git のリポジトリとして読めない（fatal: not a git repository: '.git'", guide: reclone, follow: removeSource, prepare: func(t *testing.T, src source) {
			t.Helper()
			remove(t, src.dir, ".git/HEAD")
		}},
		{name: "設定の書き損じを直す", want: "を git のリポジトリとして読めない（fatal: bad config line 1 in file .git/config", guide: reclone, prepare: func(t *testing.T, src source) {
			t.Helper()
			put(t, src.dir, ".git/config", "[broken\n")
		}, follow: func(t *testing.T, src source) {
			t.Helper()
			put(t, src.dir, ".git/config", "[core]\n\trepositoryformatversion = 0\n")
			if got := src.git("show", "dev:main.go"); got != "mine" {
				t.Errorf("直した後の dev の main.go = %q", got)
			}
		}},
		{name: "git が対応していない形式", want: "を git のリポジトリとして読めない（fatal: ", guide: reclone, follow: removeSource, prepare: func(t *testing.T, src source) {
			t.Helper()
			put(t, src.dir, ".git/config", "[core]\n\trepositoryformatversion = 99\n")
		}},
		{name: ".git が無い", want: "の .git を読めない（no such file or directory", guide: fixGuide, follow: removeSource, prepare: func(t *testing.T, src source) {
			t.Helper()
			remove(t, src.dir, ".git")
		}},
		{name: ".git がファイル", want: "で git が失敗した（fatal: ", guide: fixGuide, follow: removeSource, prepare: func(t *testing.T, src source) {
			t.Helper()
			remove(t, src.dir, ".git")
			put(t, src.dir, ".git", "gitdir: /nonexistent\n")
		}},
		{name: ".git に入れない", root: true, want: "で git が失敗した（fatal: ", guide: fixGuide, prepare: func(t *testing.T, src source) {
			t.Helper()
			if err := os.Chmod(filepath.Join(src.dir, ".git"), 0); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(filepath.Join(src.dir, ".git"), 0o755) }) //nolint:gosec // G302: t.TempDir の後始末のために戻す
		}, follow: func(t *testing.T, src source) {
			t.Helper()
			if err := os.Chmod(filepath.Join(src.dir, ".git"), 0o755); err != nil { //nolint:gosec // G302: 変えた許可属性を戻す
				t.Fatal(err)
			}
		}},
		{name: "ソースがファイル", want: "を読めない（not a directory", guide: fixGuide, follow: removeSource, prepare: func(t *testing.T, src source) {
			t.Helper()
			remove(t, src.dir, ".")
			if err := os.WriteFile(src.dir, []byte("mine"), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "ソースが切れた symlink", want: "を読めない（no such file or directory", guide: fixGuide, follow: removeSource, prepare: func(t *testing.T, src source) {
			t.Helper()
			remove(t, src.dir, ".")
			if err := os.Symlink("/nonexistent", src.dir); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "ソースが空のディレクトリへの symlink", want: "を使えない（source is a symlink to an empty directory", guide: fixGuide, prepare: func(t *testing.T, src source) {
			t.Helper()
			remove(t, src.dir, ".")
			if err := os.Symlink(t.TempDir(), src.dir); err != nil {
				t.Fatal(err)
			}
		}, follow: func(t *testing.T, src source) {
			t.Helper()
			if err := os.Remove(src.dir); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if tt.root && os.Geteuid() == 0 {
				t.Skip("root では入れないディレクトリを作れない")
			}
			e := newEnv(t)
			e.sync(t, r.spec("hello", "v1"))
			src := e.source(t, "hello")
			src.git("checkout", "--quiet", "-b", "dev")
			(&repo{t: t, dir: src.dir}).commit(map[string]string{"main.go": "mine"})
			tt.prepare(t, src)
			before := map[string]string{}
			if _, err := os.Stat(src.dir); err == nil {
				before = snapshot(t, src.dir)
			}
			link, _ := os.Readlink(src.dir)
			out := e.sync(t, r.spec("hello", "v2"))
			wantOutcomes(t, out, Outcome{Name: "hello", Action: ActionFailed, Commit: r.c1})
			after := map[string]string{}
			if _, err := os.Stat(src.dir); err == nil {
				after = snapshot(t, src.dir)
			}
			if now, _ := os.Readlink(src.dir); !maps.Equal(before, after) || now != link {
				t.Errorf("ソースが変わった:\n前 %q %q\n後 %q %q", link, before, now, after)
			}
			first, _, _ := strings.Cut(fmt.Sprint(out[0].Err), "\n")
			if !strings.Contains(first, "ソース "+src.dir+" "+tt.want) || !strings.HasSuffix(first, tt.guide) {
				t.Errorf("誤りの 1 行目 = %q, want %q で始まり、%q で終わる", first, tt.want, tt.guide)
			}
			e.wantRuns(t, "hello", "v1")

			tt.follow(t, src)
			wantOutcomes(t, e.sync(t, r.spec("hello", "v2")), Outcome{Name: "hello", Action: ActionUpdated, Commit: r.c2})
			e.wantRuns(t, "hello", "v2")
		})
	}
}

// 壊れていないソースでは、どの git の失敗でも、ソースを消す案内を出さない。誤りを直してやり直すと、更新が進む（PR #1072 のレビュー）。
func TestSyncRemoveGuideNeedsProof(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root では読めないファイルとディレクトリを作れない")
	}
	r := newUnsavedRepo(t)
	chmod := func(t *testing.T, path string, mode os.FileMode) {
		t.Helper()
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
	}
	// killOn は、引数の初めが args の git を、シグナルで終わらせる。
	killOn := func(args string) func(*testing.T, *env, source) {
		return func(t *testing.T, e *env, _ source) {
			t.Helper()
			e.opts.Git = filepath.Join(t.TempDir(), "git")
			writeScript(t, e.opts.Git, fmt.Sprintf("#!/bin/sh\ncase \"$*\" in '%s'*) kill -9 $$ ;; esac\nexec git \"$@\"\n", args))
		}
	}
	restoreGit := func(_ *testing.T, e *env, _ source) { e.opts.Git = "" }
	object := func(src source) string {
		oid := src.git("rev-parse", "HEAD:long.txt")
		return filepath.Join(src.dir, ".git", "objects", oid[:2], oid[2:])
	}
	for _, tt := range []struct {
		name            string
		prepare, follow func(t *testing.T, e *env, src source)
		// want は、誤りの 1 行目に含む文である。
		want string
		// edited は、オブジェクトを読んで比べさせるために、long.txt を変えておくことを表す。
		edited bool
	}{
		{name: "親のディレクトリに入れない", want: "を読めない（permission denied" + fixGuide, prepare: func(t *testing.T, _ *env, src source) {
			t.Helper()
			chmod(t, filepath.Dir(src.dir), 0o600)
			t.Cleanup(func() { _ = os.Chmod(filepath.Dir(src.dir), 0o755) }) //nolint:gosec // G302: t.TempDir の後始末のために戻す
		}, follow: func(t *testing.T, _ *env, src source) { t.Helper(); chmod(t, filepath.Dir(src.dir), 0o755) }},
		{name: "rev-parse がシグナルで終わる", want: "（signal: killed）" + fixGuide, prepare: killOn("rev-parse --git-dir"), follow: restoreGit},
		{name: "git がいつも失敗する", want: "で git が失敗した（fatal: broken git" + fixGuide, prepare: func(t *testing.T, e *env, _ source) {
			t.Helper()
			e.opts.Git = filepath.Join(t.TempDir(), "git")
			writeScript(t, e.opts.Git, "#!/bin/sh\necho 'fatal: broken git' >&2\nexit 128\n")
		}, follow: restoreGit},
		{name: "ツリーを確かめる cat-file がシグナルで終わる", want: "（signal: killed）" + fixGuide, prepare: killOn("cat-file -e"), follow: restoreGit},
		{name: "中身を読む cat-file がシグナルで終わる", want: `"long.txt": ` + guideGitFailed, edited: true, prepare: killOn("cat-file blob"), follow: restoreGit},
		{name: "オブジェクトのファイルを読めない", want: `"long.txt": ` + guideGitFailed, edited: true, prepare: func(t *testing.T, _ *env, src source) {
			t.Helper()
			// git clone は、手元の取得元のオブジェクトをハードリンクする。許可属性の変更がほかのテストの取得元に及ばないように、複製に替える。
			data, err := os.ReadFile(object(src))
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(object(src)); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(object(src), data, 0); err != nil { //nolint:gosec // G703: テストの一時ディレクトリの中の、git のオブジェクトを書き直す
				t.Fatal(err)
			}
		}, follow: func(t *testing.T, _ *env, src source) { t.Helper(); chmod(t, object(src), 0o444) }},
		{name: "ソースの設定が読み込む、外の設定の書き損じ", want: "で git が失敗した（fatal: bad config line 1 in file ", prepare: func(t *testing.T, _ *env, src source) {
			t.Helper()
			outside := filepath.Join(filepath.Dir(filepath.Dir(src.dir)), "outside")
			src.git("config", "include.path", outside)
			if err := os.WriteFile(outside, []byte("[broken\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, follow: func(t *testing.T, _ *env, src source) {
			t.Helper()
			remove(t, filepath.Dir(filepath.Dir(src.dir)), "outside")
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			e.sync(t, r.spec("hello", "v1"))
			src := e.source(t, "hello")
			src.git("branch", "dev")
			if tt.edited {
				put(t, src.dir, "long.txt", "mine")
			}
			tt.prepare(t, e, src)
			out := e.sync(t, r.spec("hello", "v2"))
			wantOutcomes(t, out, Outcome{Name: "hello", Action: ActionFailed, Commit: r.c1})
			text := fmt.Sprint(out[0].Err)
			first, _, _ := strings.Cut(text, "\n")
			if !strings.Contains(first, tt.want) || !strings.Contains(first, "をやり直す") {
				t.Errorf("誤りの 1 行目 = %q, want %q を含む", first, tt.want)
			}
			for _, bad := range []string{"ソースを消", "ディレクトリを消"} {
				if strings.Contains(text, bad) {
					t.Errorf("Err = %v, want %q を含まない", text, bad)
				}
			}

			tt.follow(t, e, src)
			if tt.edited {
				wantFile(t, src.dir, "long.txt", "mine")
				remove(t, src.dir, "long.txt")
			}
			wantOutcomes(t, e.sync(t, r.spec("hello", "v2")), Outcome{Name: "hello", Action: ActionUpdated, Commit: r.c2})
			if got := src.git("rev-parse", "dev"); got != r.c1 {
				t.Errorf("dev = %s, want %s", got, r.c1)
			}
		})
	}
}

// 原因がソース自体にあると確かめられない失敗では、git の誤りを 1 行目に出し、ソースやリモートを消す案内を出さない。
// 残ったロックのファイルは、消すファイルを案内する。誤りを直してやり直すと、更新が進む（PR #1072 のレビュー）。
func TestSyncGitErrorGuide(t *testing.T) {
	t.Parallel()
	r := newUnsavedRepo(t)
	moved := newUnsavedRepo(t) // 取得元の URL を変えるときの、別の場所の同じ中身の取得元
	removeOrigin := func(src source) { src.git("remote", "remove", "origin") }
	chmod := func(t *testing.T, src source, mode os.FileMode) {
		t.Helper()
		if err := os.Chmod(filepath.Join(src.dir, ".git"), mode); err != nil {
			t.Fatal(err)
		}
	}
	for _, tt := range []struct {
		name    string
		prepare func(t *testing.T, e *env, src source)
		// want は、誤りの 1 行目で、「git が失敗した（」に続く git の文である。
		want   string
		follow func(t *testing.T, e *env, src source)
		// repo は、設定の repo である。空なら、初めと同じ取得元にする。
		repo string
		root bool
	}{
		{name: "config.lock が残っていて、origin が無い", want: "error: could not lock config file .git/config: File exists", prepare: func(t *testing.T, _ *env, src source) {
			t.Helper()
			removeOrigin(src)
			put(t, src.dir, ".git/config.lock", "")
		}, follow: func(t *testing.T, _ *env, src source) { t.Helper(); remove(t, src.dir, ".git/config.lock") }},
		{name: "config.lock が残っていて、repo が違う", repo: moved.dir, want: "error: could not lock config file .git/config: File exists", prepare: func(t *testing.T, _ *env, src source) {
			t.Helper()
			put(t, src.dir, ".git/config.lock", "")
		}, follow: func(t *testing.T, _ *env, src source) { t.Helper(); remove(t, src.dir, ".git/config.lock") }},
		{name: ".git に書き込めない", root: true, want: "error: could not lock config file .git/config: Permission denied", prepare: func(t *testing.T, _ *env, src source) {
			t.Helper()
			removeOrigin(src)
			chmod(t, src, 0o555)
			t.Cleanup(func() { _ = os.Chmod(filepath.Join(src.dir, ".git"), 0o755) }) //nolint:gosec // G302: t.TempDir の後始末のために戻す
		}, follow: func(t *testing.T, _ *env, src source) { t.Helper(); chmod(t, src, 0o755) }},
		// 書き込みの上限を 0 にした git で、一杯のディスクの代わりにする。
		{name: "ディスクが一杯", want: "error: failed to write new configuration file", prepare: func(t *testing.T, e *env, src source) {
			t.Helper()
			removeOrigin(src)
			e.opts.Git = filepath.Join(t.TempDir(), "git")
			writeScript(t, e.opts.Git, "#!/bin/sh\ntrap '' XFSZ\nulimit -f 0\nexec git \"$@\"\n")
		}, follow: func(t *testing.T, e *env, _ source) { t.Helper(); e.opts.Git = "" }},
		{name: "全体の設定の書き損じ", want: "fatal: bad config line 1 in file ", prepare: func(t *testing.T, e *env, _ source) {
			t.Helper()
			e.setGitConfig(t, "[broken\n")
		}, follow: func(t *testing.T, e *env, _ source) { t.Helper(); e.opts.Env = testEnv }},
		// ソースの外では git が動くが、原因はソースに無い。
		{name: "ソースだけで読む全体の設定の書き損じ", want: "fatal: bad config line 1 in file ", prepare: func(t *testing.T, e *env, _ source) {
			t.Helper()
			bad := filepath.Join(t.TempDir(), "bad")
			if err := os.WriteFile(bad, []byte("[broken\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			e.setGitConfig(t, fmt.Sprintf("[includeIf \"gitdir:**/src/hello/.git\"]\n\tpath = %s\n", bad))
		}, follow: func(t *testing.T, e *env, _ source) { t.Helper(); e.opts.Env = testEnv }},
		{name: "取得元に届かない", repo: "/nonexistent", want: "fatal: '/nonexistent' does not appear to be a git repository", prepare: func(t *testing.T, _ *env, src source) {
			t.Helper()
			removeOrigin(src)
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if tt.root && os.Geteuid() == 0 {
				t.Skip("root では書き込めないディレクトリを作れない")
			}
			e := newEnv(t)
			e.sync(t, r.spec("hello", "v1"))
			src := e.source(t, "hello")
			src.git("checkout", "--quiet", "-b", "dev")
			dev := (&repo{t: t, dir: src.dir}).commit(map[string]string{"main.go": "mine"})
			tt.prepare(t, e, src)
			spec, commit := r.spec("hello", "v2"), r.c2
			if tt.repo != "" {
				spec.Repo = tt.repo
			}
			if tt.repo == moved.dir {
				commit = moved.c2
			}
			files := worktree(t, src)

			out := e.sync(t, spec)
			wantOutcomes(t, out, Outcome{Name: "hello", Action: ActionFailed, Commit: r.c1})
			first, rest, _ := strings.Cut(fmt.Sprint(out[0].Err), "\n")
			if lock := filepath.Join(src.dir, ".git", "config.lock"); strings.HasPrefix(tt.name, "config.lock") {
				// ロックの案内の次の行に、git の誤りがある。
				if !strings.Contains(first, lock+" が残っている") || !strings.Contains(first, "ほかの git が動いていなければ、このファイルを消してから :ext sync をやり直す") {
					t.Errorf("誤りの 1 行目 = %q, want %s を消す案内", first, lock)
				}
				first, _, _ = strings.Cut(rest, "\n")
			}
			if want := "ソース " + src.dir + " で git が失敗した（" + tt.want; !strings.Contains(first, want) || !strings.HasSuffix(first, fixGuide) {
				t.Errorf("誤りの行 = %q, want %q を含む", first, want)
			}
			for _, bad := range []string{"消", "remote remove"} {
				if strings.Contains(first, bad) {
					t.Errorf("誤りの 1 行目 = %q, want %q を含まない", first, bad)
				}
			}
			if after := worktree(t, src); !maps.Equal(files, after) {
				t.Errorf("作業ツリーが変わった:\n前 %q\n後 %q", files, after)
			}
			wantFile(t, src.dir, ".git/HEAD", "ref: refs/heads/dev\n")
			wantFile(t, src.dir, ".git/refs/heads/dev", dev+"\n")

			if tt.follow == nil {
				spec.Repo = r.dir
			} else {
				tt.follow(t, e, src)
			}
			wantOutcomes(t, e.sync(t, spec), Outcome{Name: "hello", Action: ActionUpdated, Commit: commit})
			e.wantRuns(t, "hello", "v2")
		})
	}
}

// ソースが git worktree のときは、もとのリポジトリに残った config.lock を案内する（PR #1072 のレビュー）。
func TestSyncWorktreeSource(t *testing.T) {
	t.Parallel()
	r := newUnsavedRepo(t)
	e := newEnv(t)
	e.sync(t, r.spec("hello", "v1"))
	src := e.source(t, "hello")
	main := source{t: t, dir: filepath.Join(t.TempDir(), "main")}
	if err := os.Rename(src.dir, main.dir); err != nil {
		t.Fatal(err)
	}
	main.git("remote", "rename", "origin", "mine")
	main.git("worktree", "add", "--quiet", "--detach", src.dir)
	put(t, main.dir, ".git/config.lock", "")
	out := e.sync(t, r.spec("hello", "v2"))
	wantOutcomes(t, out, Outcome{Name: "hello", Action: ActionFailed, Commit: r.c1})
	if first, _, _ := strings.Cut(fmt.Sprint(out[0].Err), "\n"); !strings.Contains(first, filepath.Join(main.dir, ".git", "config.lock")+" が残っている") {
		t.Errorf("誤りの 1 行目 = %q, want もとのリポジトリの config.lock", first)
	}
	remove(t, main.dir, ".git/config.lock")
	wantOutcomes(t, e.sync(t, r.spec("hello", "v2")), Outcome{Name: "hello", Action: ActionUpdated, Commit: r.c2})
	if got := main.git("remote", "get-url", "mine"); got != r.dir {
		t.Errorf("利用者のリモート = %s, want %s", got, r.dir)
	}
}

// git が使う URL を設定の repo にできないときは、別の取得元から取得せずに失敗にする。案内のとおりに直すと進む。
func TestSyncAmbiguousOrigin(t *testing.T) {
	t.Parallel()
	r, other := newUnsavedRepo(t), newUnsavedRepo(t)
	for name, tt := range map[string]struct{ prepare, follow func(src source) }{
		"URL が複数": {
			func(src source) { src.git("remote", "set-url", "--add", "origin", "/other") },
			func(src source) { src.git("config", "--unset-all", "remote.origin.url") },
		},
		"include の URL": {
			func(src source) {
				src.git("remote", "remove", "origin")
				put(src.t, src.dir, ".git/config", "[include]\n\tpath = included\n"+
					"[core]\n\trepositoryformatversion = 0\n")
				src.git("config", "--file", ".git/included", "remote.origin.url", "/other")
			},
			func(src source) { remove(src.t, src.dir, ".git/included") },
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			e.sync(t, r.spec("hello", "v1"))
			src := e.source(t, "hello")
			tt.prepare(source{t: t, dir: src.dir})
			out := e.sync(t, other.spec("hello", "v2"))
			wantOutcomes(t, out, Outcome{Name: "hello", Action: ActionFailed, Commit: r.c1})
			if want := "git config --show-origin --get-all remote.origin.url を実行し"; !strings.Contains(fmt.Sprint(out[0].Err), want) {
				t.Errorf("Err = %v, want %q を含む", out[0].Err, want)
			}
			if got := src.git("config", "--get-all", "remote.origin.url"); !strings.Contains(got, "/other") {
				t.Errorf("利用者の URL が消えた: %q", got)
			}
			tt.follow(source{t: t, dir: src.dir})
			wantOutcomes(t, e.sync(t, other.spec("hello", "v2")), Outcome{Name: "hello", Action: ActionUpdated, Commit: other.c2})
			e.wantRuns(t, "hello", "v2")
		})
	}
}

// partial clone のソースで origin を消すと、欠けたオブジェクトを取得できないので失敗にし、ブランチとコミットを残す（PR #1072 のレビュー）。
func TestSyncPartialCloneWithoutOrigin(t *testing.T) {
	t.Parallel()
	r := newUnsavedRepo(t)
	r.git("config", "uploadpack.allowFilter", "true")
	r.git("config", "uploadpack.allowAnySHA1InWant", "true")
	e := newEnv(t)
	e.sync(t, r.spec("hello", "v1"))
	src := e.source(t, "hello")
	remove(t, src.dir, ".")
	parent := &repo{t: t, dir: filepath.Dir(src.dir)}
	parent.git("clone", "--quiet", "--no-checkout", "--filter=blob:none", "file://"+r.dir, src.dir)
	src.git("checkout", "--quiet", "--detach", "v1")
	src.git("checkout", "--quiet", "-b", "dev")
	dev := (&repo{t: t, dir: src.dir}).commit(map[string]string{"mine.txt": "mine"})
	src.git("remote", "remove", "origin")

	out := e.sync(t, r.spec("hello", "v2"))
	wantOutcomes(t, out, Outcome{Name: "hello", Action: ActionFailed, Commit: r.c1})
	first, _, _ := strings.Cut(fmt.Sprint(out[0].Err), "\n")
	if !strings.Contains(first, "で git が失敗した（") || !strings.HasSuffix(first, fixGuide) || strings.Contains(first, "消") {
		t.Errorf("誤りの 1 行目 = %q", first)
	}
	if got := src.git("rev-parse", "refs/heads/dev"); got != dev {
		t.Errorf("dev = %s, want %s", got, dev)
	}
	if got := src.git("show", "dev:mine.txt"); got != "mine" {
		t.Errorf("dev の mine.txt = %q", got)
	}
}

// git を起動できないか、git がシグナルで終わったか、取り消されたときは、ソースを壊れたものとみなさず、消さない（#1061）。
func TestSyncKeepsSourceWhenGitDies(t *testing.T) {
	t.Parallel()
	r := newUnsavedRepo(t)
	for _, tt := range []struct {
		name, body string
		cancel     bool
	}{
		{"シグナル", "kill -9 $$", false},
		{"取り消し", "sleep 1000", true},
		// 1 回目の起動で自分を消すので、次からは起動できない。
		{"起動できない", `rm "$0"; exit 0`, false},
	} {
		// どの git の起動で起きても消さないように、サブコマンドを変えて確かめる。
		for _, command := range []string{"rev-parse", "config", "fetch"} {
			t.Run(tt.name+"/"+command, func(t *testing.T) {
				t.Parallel()
				e := newEnv(t)
				e.sync(t, r.spec("hello", "v1"))
				src := e.source(t, "hello")
				src.git("remote", "remove", "origin")
				put(t, src.dir, "note.txt", "mine")
				// 足した origin の設定のほかは、.git の中も変わらない。
				files := func() map[string]string {
					m := snapshot(t, src.dir)
					delete(m, filepath.Join(".git", "config"))
					return m
				}
				before := files()

				git := filepath.Join(t.TempDir(), "git")
				writeScript(t, git, fmt.Sprintf("#!/bin/sh\nfor a; do if [ \"$a\" = %s ]; then %s; fi; done\nexec git \"$@\"\n", command, tt.body))
				e.opts.Git = git
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				if tt.cancel {
					time.AfterFunc(500*time.Millisecond, cancel)
				}
				out, err := Sync(ctx, []Spec{r.spec("hello", "v2")}, e.opts)
				if tt.cancel != errors.Is(err, context.Canceled) || (!tt.cancel && err != nil) {
					t.Fatalf("Sync: %v", err)
				}
				wantOutcomes(t, out, Outcome{Name: "hello", Action: ActionFailed, Commit: r.c1})
				if strings.Contains(fmt.Sprint(out[0].Err), "消して") {
					t.Errorf("Err = %v, want 消す案内を含まない", out[0].Err)
				}
				if after := files(); !maps.Equal(before, after) {
					t.Errorf("ソースが変わった:\n前 %q\n後 %q", before, after)
				}
			})
		}
	}
}

// 途中で止まった clone の跡からは、次の Sync で復帰する（#1061）。
// 直接 src に clone していた版が残す跡は、git clone を無作為な時点で止めて残った形（2026-12-29、git 2.43.0）から作る。
func TestSyncRecoversInterruptedClone(t *testing.T) {
	t.Parallel()
	r := newUnsavedRepo(t)
	const url, spec = "[remote \"origin\"]\n\turl = /nonexistent\n", "\tfetch = " + defaultFetchSpec + "\n"
	const core = "[core]\n\trepositoryformatversion = 0\n\tfilemode = true\n\tbare = false\n\tlogallrefupdates = true\n"
	for _, tt := range []struct {
		name string
		init bool
		// files は、ソースに置くファイルである。中身が "-" ならファイルを消し、"/" で終わる名前はディレクトリを作る。
		files map[string]string
	}{
		{name: "空のディレクトリ"},
		{name: "空の .git", files: map[string]string{".git/": ""}},
		{name: "HEAD の前", init: true, files: map[string]string{".git/HEAD": "-", ".git/config": "-", ".git/refs": "-", ".git/objects": "-"}},
		{name: "HEAD を書く途中", init: true, files: map[string]string{".git/HEAD": "-", ".git/HEAD.lock": ""}},
		{name: "設定を書く途中", init: true, files: map[string]string{".git/config.lock": core}},
		{name: "URL の前", init: true},
		{name: "fetch の設定の前", init: true, files: map[string]string{".git/config": core + url}},
		{name: "fetch の設定を書く途中", init: true, files: map[string]string{".git/config": core + url, ".git/config.lock": core + url + spec}},
		{name: "受信の前", init: true, files: map[string]string{".git/config": core + url + spec}},
		{name: "受信の途中", init: true, files: map[string]string{".git/config": core + url + spec, ".git/objects/pack/tmp_pack_abc": "PACK", ".git/objects/12/tmp_obj_abc": "x"}},
		{name: "HEAD が無く、受信の途中のオブジェクトがある", init: true, files: map[string]string{".git/HEAD": "-", ".git/objects/pack/tmp_pack_abc": "PACK"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			src := e.source(t, "hello")
			if err := os.MkdirAll(src.dir, 0o750); err != nil {
				t.Fatal(err)
			}
			if tt.init {
				src.git("init", "--quiet")
			}
			for name, body := range tt.files {
				switch {
				case strings.HasSuffix(name, "/"):
					if err := os.MkdirAll(filepath.Join(src.dir, name), 0o750); err != nil {
						t.Fatal(err)
					}
				case body == "-":
					remove(t, src.dir, name)
				default:
					put(t, src.dir, name, body)
				}
			}
			wantOutcomes(t, e.sync(t, r.spec("hello", "main")), Outcome{Name: "hello", Action: ActionInstalled, Commit: r.c2})
			e.wantRuns(t, "hello", "v2")
		})
	}
}

// clone は一時のディレクトリで行うので、途中で止まってもソースのディレクトリは残らない。残った一時のディレクトリは、次の Sync が消す。
func TestSyncCloneIsAtomic(t *testing.T) {
	t.Parallel()
	r := newUnsavedRepo(t)
	e := newEnv(t)
	src := e.source(t, "hello")
	root := filepath.Dir(src.dir)
	seen := filepath.Join(t.TempDir(), "seen")
	git := filepath.Join(t.TempDir(), "git")
	// clone が終わった時点の src の一覧を控えてから、git を強制終了した形にする。
	writeScript(t, git, fmt.Sprintf("#!/bin/sh\ngit \"$@\"\nif [ \"$1\" = clone ]; then ls -A '%s' >'%s'; kill -9 $$; fi\n", root, seen))
	e.opts.Git = git
	wantOutcomes(t, e.sync(t, r.spec("hello", "v1")), Outcome{Name: "hello", Action: ActionFailed})
	if b, err := os.ReadFile(seen); err != nil || strings.TrimSpace(string(b)) != clonePrefix+"hello" {
		t.Errorf("clone の間の src = %q, %v; want %shello だけ", b, err, clonePrefix)
	}
	if entries, err := os.ReadDir(root); err != nil || len(entries) != 0 {
		t.Errorf("失敗した後の src = %v, %v; want 空", entries, err)
	}

	// 本体ごと強制終了すると、一時のディレクトリが残る。設定に並べなくなった拡張機能のものも消す。
	e.opts.Git = ""
	put(t, root, clonePrefix+"hello/.git/HEAD", "x")
	put(t, root, clonePrefix+"gone/.git/HEAD", "x")
	wantOutcomes(t, e.sync(t, r.spec("hello", "v1")), Outcome{Name: "hello", Action: ActionInstalled, Commit: r.c1})
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 1 || entries[0].Name() != "hello" {
		t.Errorf("src = %v, %v; want hello だけ", entries, err)
	}
}

// 利用者のものがありうるリポジトリは、clone の跡とみなさない（#1061）。
func TestIsCloneLeftover(t *testing.T) {
	t.Parallel()
	for name, prepare := range map[string]func(t *testing.T, src source){
		"作業ツリーのファイル":        func(t *testing.T, src source) { t.Helper(); put(t, src.dir, "note.txt", "") },
		"空のディレクトリ":          func(t *testing.T, src source) { t.Helper(); put(t, src.dir, "dir/x", ""); remove(t, src.dir, "dir/x") },
		"利用者のフック":           func(t *testing.T, src source) { t.Helper(); put(t, src.dir, ".git/hooks/pre-commit", "x") },
		"利用者の設定":            func(t *testing.T, src source) { t.Helper(); src.git("config", "user.name", "me") },
		"利用者のリモート":          func(t *testing.T, src source) { t.Helper(); src.git("remote", "add", "fork", "/fork") },
		"利用者の info/exclude": func(t *testing.T, src source) { t.Helper(); put(t, src.dir, ".git/info/exclude", "# x\nmine\n") },
		"git add した内容": func(t *testing.T, src source) {
			t.Helper()
			put(t, src.dir, "note.txt", "x")
			src.git("add", "note.txt")
			remove(t, src.dir, "note.txt")
		},
		"コミット": func(t *testing.T, src source) {
			t.Helper()
			src.git("commit", "--quiet", "--allow-empty", "-m", "mine")
		},
		"HEAD の無いリポジトリのコミット": func(t *testing.T, src source) {
			t.Helper()
			src.git("commit", "--quiet", "--allow-empty", "-m", "mine")
			remove(t, src.dir, ".git/HEAD")
			remove(t, src.dir, ".git/logs")
			remove(t, src.dir, ".git/refs")
		},
		"symlink の .git": func(t *testing.T, src source) {
			t.Helper()
			moved := filepath.Join(t.TempDir(), "git")
			if err := os.Rename(filepath.Join(src.dir, ".git"), moved); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(moved, filepath.Join(src.dir, ".git")); err != nil {
				t.Fatal(err)
			}
		},
		".git の中の symlink": func(t *testing.T, src source) {
			t.Helper()
			remove(t, src.dir, ".git/description")
			if err := os.Symlink("/nonexistent", filepath.Join(src.dir, ".git", "description")); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			src := newSource(t)
			if err := os.MkdirAll(src.dir, 0o750); err != nil {
				t.Fatal(err)
			}
			src.git("init", "--quiet")
			if !isCloneLeftover(src.dir) {
				t.Fatal("git init しただけのリポジトリを、clone の跡とみなさない")
			}
			prepare(t, src)
			if isCloneLeftover(src.dir) {
				t.Error("利用者のものがあるのに、clone の跡とみなした")
			}
		})
	}
}
