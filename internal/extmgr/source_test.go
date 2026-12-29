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
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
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
			if got := src.git("remote", "get-url", "origin"); got != r.dir {
				t.Errorf("origin = %s, want %s", got, r.dir)
			}
			if upstream && src.git("remote", "get-url", "upstream") != r.dir {
				t.Error("upstream が変わった")
			}
		})
	}
}

// 使えないソースは、中身を変えずに失敗にする。案内のとおりに操作すると、更新が進む（#1061）。
func TestSyncKeepsUnusableSource(t *testing.T) {
	t.Parallel()
	const reclone = "消してから :ext sync をやり直すと取得し直す"
	r := newUnsavedRepo(t)
	moved := newUnsavedRepo(t) // 取得元の URL を変えるときの、別の場所の同じ中身の取得元
	removeSource := func(t *testing.T, src source) { t.Helper(); remove(t, src.dir, ".") }
	for _, tt := range []struct {
		name    string
		prepare func(t *testing.T, src source)
		// want は、誤りの 1 行目に含む文である。
		want   string
		follow func(t *testing.T, src source)
		// moved は、設定の repo を変えて更新することを表す。
		moved, root bool
	}{
		{name: "HEAD を読めない", want: reclone, follow: removeSource, prepare: func(t *testing.T, src source) {
			t.Helper()
			put(t, src.dir, ".git/HEAD", "")
		}},
		{name: "HEAD が無い", want: reclone, follow: removeSource, prepare: func(t *testing.T, src source) {
			t.Helper()
			remove(t, src.dir, ".git/HEAD")
		}},
		{name: "設定を読めない", want: reclone, follow: removeSource, prepare: func(t *testing.T, src source) {
			t.Helper()
			put(t, src.dir, ".git/config", "[broken\n")
		}},
		{name: "git が対応していない形式", want: reclone, follow: removeSource, prepare: func(t *testing.T, src source) {
			t.Helper()
			put(t, src.dir, ".git/config", "[core]\n\trepositoryformatversion = 99\n")
		}},
		{name: ".git が無い", want: reclone, follow: removeSource, prepare: func(t *testing.T, src source) {
			t.Helper()
			remove(t, src.dir, ".git")
		}},
		{name: ".git がファイル", want: reclone, follow: removeSource, prepare: func(t *testing.T, src source) {
			t.Helper()
			remove(t, src.dir, ".git")
			put(t, src.dir, ".git", "gitdir: /nonexistent\n")
		}},
		{name: ".git に入れない", root: true, want: reclone, prepare: func(t *testing.T, src source) {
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
			remove(t, src.dir, ".")
		}},
		{name: "ソースがファイル", want: reclone, follow: removeSource, prepare: func(t *testing.T, src source) {
			t.Helper()
			remove(t, src.dir, ".")
			if err := os.WriteFile(src.dir, []byte("mine"), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "ソースが切れた symlink", want: reclone, follow: removeSource, prepare: func(t *testing.T, src source) {
			t.Helper()
			remove(t, src.dir, ".")
			if err := os.Symlink("/nonexistent", src.dir); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "ソースが空のディレクトリへの symlink", want: reclone, prepare: func(t *testing.T, src source) {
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
		{name: "origin の URL が複数", moved: true, want: "git remote remove origin を実行してから :ext sync をやり直す", prepare: func(t *testing.T, src source) {
			t.Helper()
			src.git("remote", "set-url", "--add", "origin", "/other")
		}, follow: func(t *testing.T, src source) { t.Helper(); src.git("remote", "remove", "origin") }},
		{name: "config.lock が残っている", moved: true, want: "このファイルを消してから :ext sync をやり直す", prepare: func(t *testing.T, src source) {
			t.Helper()
			put(t, src.dir, ".git/config.lock", "")
		}, follow: func(t *testing.T, src source) { t.Helper(); remove(t, src.dir, ".git/config.lock") }},
		{name: "config.lock が残っていて、origin が無い", want: "このファイルを消してから :ext sync をやり直す", prepare: func(t *testing.T, src source) {
			t.Helper()
			src.git("remote", "remove", "origin")
			put(t, src.dir, ".git/config.lock", "")
		}, follow: func(t *testing.T, src source) { t.Helper(); remove(t, src.dir, ".git/config.lock") }},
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
			spec, commit := r.spec("hello", "v2"), r.c2
			if tt.moved {
				spec, commit = moved.spec("hello", "v2"), moved.c2
			}

			before := map[string]string{}
			if _, err := os.Stat(src.dir); err == nil {
				before = snapshot(t, src.dir)
			}
			link, _ := os.Readlink(src.dir)
			out := e.sync(t, spec)
			wantOutcomes(t, out, Outcome{Name: "hello", Action: ActionFailed, Commit: r.c1})
			after := map[string]string{}
			if _, err := os.Stat(src.dir); err == nil {
				after = snapshot(t, src.dir)
			}
			if now, _ := os.Readlink(src.dir); !maps.Equal(before, after) || now != link {
				t.Errorf("ソースが変わった:\n前 %q %q\n後 %q %q", link, before, now, after)
			}
			first, _, _ := strings.Cut(fmt.Sprint(out[0].Err), "\n")
			if !strings.Contains(first, src.dir) || !strings.Contains(first, tt.want) {
				t.Errorf("誤りの 1 行目 = %q, want %s と %q を含む", first, src.dir, tt.want)
			}
			e.wantRuns(t, "hello", "v1")

			tt.follow(t, src)
			wantOutcomes(t, e.sync(t, spec), Outcome{Name: "hello", Action: ActionUpdated, Commit: commit})
			e.wantRuns(t, "hello", "v2")
		})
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
		for _, command := range []string{"remote", "config", "rev-parse"} {
			t.Run(tt.name+"/"+command, func(t *testing.T) {
				t.Parallel()
				e := newEnv(t)
				e.sync(t, r.spec("hello", "v1"))
				src := e.source(t, "hello")
				src.git("remote", "remove", "origin")
				put(t, src.dir, "note.txt", "mine")
				before := snapshot(t, src.dir)

				git := filepath.Join(t.TempDir(), "git")
				writeScript(t, git, fmt.Sprintf("#!/bin/sh\nif [ \"$1\" = %s ]; then %s; fi\nexec git \"$@\"\n", command, tt.body))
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
				if after := snapshot(t, src.dir); !maps.Equal(before, after) {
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
