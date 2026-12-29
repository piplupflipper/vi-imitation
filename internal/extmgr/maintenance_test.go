package extmgr

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

// traceGit は、git の起動の記録（GIT_TRACE）をファイルに書かせる環境変数と、記録を返す関数を返す。
func traceGit(t *testing.T) (env []string, read func() string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "trace")
	return append(slices.Clone(testEnv), "GIT_TRACE="+path), func() string {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
}

// startsMaintenance は、git の起動の記録に、自動の整理（git maintenance run --auto、git gc --auto）の起動があることを返す。
func startsMaintenance(trace string) bool {
	return strings.Contains(trace, "maintenance run") || strings.Contains(trace, "gc --auto")
}

// Sync と Checkout が動かす git は、裏で動く自動の整理を起動しない（#1120）。
// 整理は git が終わった後も .git を書き換えるので、続く取り出しや、ソースを消す処理と重なる。
func TestStartsNoMaintenance(t *testing.T) {
	t.Parallel()
	t.Run("止めない git fetch は起動する", func(t *testing.T) {
		t.Parallel()
		// 記録の読み方が、この git の版で合っていることを確かめる。
		r := newRepo(t)
		r.commitExt("v1")
		env, trace := traceGit(t)
		dir := newRepo(t).dir
		if _, err := newSyncer(Options{Env: env}).git(context.Background(), dir, "fetch", "--quiet", r.dir); err != nil {
			t.Fatal(err)
		}
		if !startsMaintenance(trace()) {
			t.Errorf("整理の起動が記録に無い:\n%s", trace())
		}
	})
	t.Run("Sync", func(t *testing.T) {
		t.Parallel()
		r := newRepo(t)
		r.commitExt("v1")
		r.git("tag", "v1")
		e := newEnv(t)
		env, trace := traceGit(t)
		e.opts.Env = env
		wantOutcomes(t, e.sync(t, Spec{Name: "hello", Repo: r.dir, Version: "v1"}), Outcome{Name: "hello", Action: ActionInstalled})
		c2 := r.commitExt("v2")
		wantOutcomes(t, e.sync(t, Spec{Name: "hello", Repo: r.dir, Version: "main"}), Outcome{Name: "hello", Action: ActionUpdated, Commit: c2})

		// 取得元の参照から辿れない、ロックファイルのコミットを名指しして取得する。
		r.git("config", "uploadpack.allowAnySHA1InWant", "true")
		r.git("commit", "--quiet", "--amend", "-m", "rewritten")
		for _, dir := range []string{e.source(t, "hello").dir, filepath.Join(e.opts.ExtensionsDir, "hello")} {
			remove(t, dir, ".")
		}
		wantOutcomes(t, e.sync(t, Spec{Name: "hello", Repo: r.dir, Version: "main"}), Outcome{Name: "hello", Action: ActionInstalled, Commit: c2})
		wantOutcomes(t, e.sync(t), Outcome{Name: "hello", Action: ActionRemoved})
		if got := trace(); startsMaintenance(got) || !strings.Contains(got, c2) {
			t.Errorf("整理を起動したか、%s の取得が無い:\n%s", c2, got)
		}
	})
	t.Run("Checkout", func(t *testing.T) {
		t.Parallel()
		r, c := historyRepo(t)
		s := newSource(t)
		env, trace := traceGit(t)
		// 初めは 1 コミットだけの取得、短縮したハッシュは全履歴の取得になる。2 つ目の短縮したハッシュは、git fetch で受け取る。
		for _, version := range []string{"main", c[0][:10], "next"} {
			if version == "next" {
				version = r.commit(map[string]string{"f": "next"})[:10]
			}
			if _, err := Checkout(context.Background(), s.dir, r.dir, version, "", CheckoutOptions{Env: env}); err != nil {
				t.Fatal(err)
			}
		}
		if got := trace(); startsMaintenance(got) || !strings.Contains(got, "fetch --progress --tags") {
			t.Errorf("整理を起動したか、全履歴の git fetch が無い:\n%s", got)
		}
	})
}

// busyRemove は、removeAll の代わりに、初めの busy 回は、消した後に .git/gc.log を作り直して「空でない」で失敗する関数を返す。
// 消す途中に、裏の整理が .git へファイルを足した形である。during は、1 回目の失敗の直前に呼ぶ。calls は、呼んだパスである。
func busyRemove(t *testing.T, busy int, during func()) (removeAll func(string) error, calls *[]string) {
	t.Helper()
	calls = &[]string{}
	return func(path string) error {
		*calls = append(*calls, path)
		if err := os.RemoveAll(path); err != nil || len(*calls) > busy {
			return err
		}
		put(t, strings.TrimSuffix(path, ".git"), ".git/gc.log", "")
		if len(*calls) == 1 && during != nil {
			during()
		}
		return &fs.PathError{Op: "unlinkat", Path: path, Err: syscall.ENOTEMPTY}
	}, calls
}

// ソースを消す途中に、利用者の git の整理が .git にファイルを足しても、移した先でやり直して消す（#1120）。
// 消している間に、利用者がソースの場所に置いたものには触らない（PR #1125 のレビュー）。
func TestSyncRemoveBusySource(t *testing.T) {
	t.Parallel()
	r := newUnsavedRepo(t)
	outside := t.TempDir()
	put(t, outside, "file", "outside")
	if err := os.Symlink(outside, filepath.Join(r.dir, "outside")); err != nil {
		t.Fatal(err)
	}
	r.git("add", "outside")
	r.git("commit", "--quiet", "-m", "symlink")

	for _, tt := range []struct {
		name string
		// place は、消している間にソースの場所 src に利用者のものを置き、変わってはならないディレクトリを返す。
		place func(t *testing.T, src source) string
	}{
		{"何も置かない", nil},
		{"手元の clone への symlink", func(t *testing.T, src source) string {
			t.Helper()
			mine := source{t: t, dir: filepath.Join(t.TempDir(), "mine")}
			r.git("clone", "--quiet", r.dir, mine.dir)
			mine.commitAll("mine")
			if err := os.Symlink(mine.dir, src.dir); err != nil {
				t.Fatal(err)
			}
			return mine.dir
		}},
		{"新しいリポジトリ", func(t *testing.T, src source) string {
			t.Helper()
			put(t, src.dir, "mine.txt", "mine")
			src.git("init", "--quiet")
			src.commitAll("mine")
			return src.dir
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			e.sync(t, r.spec("hello", "main"))
			src := e.source(t, "hello")
			// 裏の整理が持つロックのファイルは、残す理由にしない。
			put(t, src.dir, ".git/objects/maintenance.lock", "")
			var mine string
			var before map[string]string
			s := newSyncer(e.opts)
			var calls *[]string
			s.removeAll, calls = busyRemove(t, 2, func() {
				if tt.place != nil {
					remove(t, src.dir, ".")
					mine = tt.place(t, src)
					before = snapshot(t, mine)
				}
			})
			out, err := s.sync(context.Background(), nil)
			if err != nil {
				t.Fatal(err)
			}
			wantOutcomes(t, out, Outcome{Name: "hello", Action: ActionRemoved})
			if out[0].Warning != nil || len(*calls) != 3 {
				t.Errorf("Warning = %v、消したパス = %q; want 警告なしで 3 回", out[0].Warning, *calls)
			}
			_, serr := os.Lstat(src.dir)
			if tt.place == nil {
				if !errors.Is(serr, fs.ErrNotExist) {
					t.Errorf("ソース: %v, want 無い", serr)
				}
			} else if after := snapshot(t, mine); serr != nil || !maps.Equal(before, after) {
				t.Errorf("利用者のものが変わった（%v）:\n前 %q\n後 %q", serr, before, after)
			}
			wantFile(t, outside, "file", "outside")
			assertNoLeftovers(t, e)
		})
	}
}

// 消しきれないか、取り消したら、残ったものは tmp の下にあり、次の Sync が片付ける。元の場所には残骸を置かない。
func TestSyncRemoveLeftover(t *testing.T) {
	t.Parallel()
	r := newUnsavedRepo(t)
	t.Run("消しきれない", func(t *testing.T) {
		t.Parallel()
		e := newEnv(t)
		e.sync(t, r.spec("hello", "v1"))
		s := newSyncer(e.opts)
		var calls *[]string
		s.removeAll, calls = busyRemove(t, removeRetries+1, nil)
		out, err := s.sync(context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		wantOutcomes(t, out, Outcome{Name: "hello", Action: ActionRemoved})
		left := (*calls)[0]
		if want := "消しきれなかった。残りは " + left + " にあり、次の :ext sync で消す: "; len(*calls) != removeRetries+1 || !strings.Contains(fmt.Sprint(out[0].Warning), want) {
			t.Errorf("Warning = %v（%d 回）, want %s を含む", out[0].Warning, len(*calls), want)
		}
		wantFile(t, left, ".git/gc.log", "")
		if _, err := os.Lstat(e.source(t, "hello").dir); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("ソース: %v, want 無い", err)
		}
		if out := e.sync(t); len(out) != 0 {
			t.Errorf("次の Sync = %+v, want 何もしない", out)
		}
		assertNoLeftovers(t, e)
	})
	t.Run("取り消し", func(t *testing.T) {
		t.Parallel()
		e := newEnv(t)
		e.sync(t, r.spec("hello", "v1"))
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		s := newSyncer(e.opts)
		var calls *[]string
		s.removeAll, calls = busyRemove(t, removeRetries+1, cancel)
		out, err := s.sync(ctx, nil)
		if !errors.Is(err, context.Canceled) || len(*calls) != 1 {
			t.Fatalf("Sync = %v（%d 回）, want 1 回目の後の context.Canceled", err, len(*calls))
		}
		wantOutcomes(t, out, Outcome{Name: "hello", Action: ActionFailed})
		out = e.sync(t)
		wantOutcomes(t, out, Outcome{Name: "hello", Action: ActionRemoved})
		if out[0].Warning != nil {
			t.Errorf("次の Sync の Warning = %v", out[0].Warning)
		}
		assertNoLeftovers(t, e)
	})
	t.Run("次の Sync でも消せない", func(t *testing.T) {
		t.Parallel()
		if os.Geteuid() == 0 {
			t.Skip("root では消せないディレクトリを作れない")
		}
		e := newEnv(t)
		left := filepath.Join(filepath.Dir(e.opts.ExtensionsDir), "extmgr", "tmp", "removed-1")
		put(t, left, "sub/file", "")
		if err := os.Chmod(filepath.Join(left, "sub"), 0o500); err != nil { //nolint:gosec // G302: 中を消せないディレクトリを作る
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(filepath.Join(left, "sub"), 0o700) }) //nolint:gosec // G302: t.TempDir の後始末のために戻す
		wantOutcomes(t, e.sync(t, r.spec("hello", "v1")), Outcome{Name: "hello", Action: ActionInstalled, Commit: r.c1})
		wantOutcomes(t, e.sync(t), Outcome{Name: "hello", Action: ActionRemoved})
	})
}

// ソースの中に書き込めないディレクトリがあると、次の Sync でも消せない。残った場所と、手で消す手順を知らせる（PR #1125 の再レビュー）。
// 裏の整理の「空でない」が先に出たときと、取り消したときも、同じである。
func TestSyncRemoveReadOnlySource(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root では消せないディレクトリを作れない")
	}
	r := newUnsavedRepo(t)
	for _, tt := range []struct {
		name         string
		busy, cancel bool
	}{
		{name: "許可の誤りだけ"},
		{name: "空でない誤りの後", busy: true},
		{name: "取り消し", cancel: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			e.sync(t, r.spec("hello", "v1"))
			if err := os.Chmod(filepath.Join(e.source(t, "hello").dir, "sub"), 0o500); err != nil { //nolint:gosec // G302: 中を消せないディレクトリを作る
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			s := newSyncer(e.opts)
			var left string
			s.removeAll = func(path string) error {
				first := left == ""
				left = path
				t.Cleanup(func() { _ = os.Chmod(filepath.Join(path, "sub"), 0o700) }) //nolint:gosec // G302: t.TempDir の後始末のために戻す
				if first && tt.busy {
					return &fs.PathError{Op: "unlinkat", Path: path, Err: syscall.ENOTEMPTY}
				}
				if tt.cancel {
					cancel()
				}
				return os.RemoveAll(path)
			}
			out, err := s.sync(ctx, nil)
			if tt.cancel != errors.Is(err, context.Canceled) || (!tt.cancel && err != nil) {
				t.Fatalf("Sync = %v", err)
			}
			got := out[0].Warning
			if tt.cancel {
				wantOutcomes(t, out, Outcome{Name: "hello", Action: ActionFailed})
				got = out[0].Err
			} else {
				wantOutcomes(t, out, Outcome{Name: "hello", Action: ActionRemoved})
			}
			want := "消しきれなかった。残りは " + left + " にある。誤りの原因（許可など）を直してから、このディレクトリを手で消す: "
			if msg := fmt.Sprint(got); !strings.Contains(msg, want) || !errors.Is(got, fs.ErrPermission) || strings.Contains(msg, "次の :ext sync") {
				t.Errorf("知らせ = %v\nwant %s と許可の誤り", got, want)
			}
			wantFile(t, left, "sub/same.txt", "same\n")

			// 次の Sync は、消せないものが残っていても続け、もう一度は知らせない。
			for _, o := range e.sync(t) {
				if o.Action != ActionRemoved || o.Warning != nil {
					t.Errorf("次の Sync = %+v", o)
				}
			}
			wantFile(t, left, "sub/same.txt", "same\n")
		})
	}
}

// 移す直前にソースが無くなっていれば、消し終えたものとして扱い、知らせない。
func TestSyncRemoveVanishedSource(t *testing.T) {
	t.Parallel()
	r := newUnsavedRepo(t)
	for _, name := range []string{"確かめた後", "名前の変更の直前"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			e.sync(t, r.spec("hello", "v1"))
			src, moved := e.source(t, "hello"), filepath.Join(t.TempDir(), "moved")
			s := newSyncer(e.opts)
			if name == "確かめた後" {
				// 作業ツリーを最後に確かめる git ls-files の後で、ソースを移す。
				s.opts.Git = filepath.Join(t.TempDir(), "git")
				writeScript(t, s.opts.Git, fmt.Sprintf("#!/bin/sh\ngit \"$@\"; code=$?\ncase \"$*\" in *ls-files*) mv '%s' '%s' ;; esac\nexit $code\n", src.dir, moved))
			} else {
				s.rename = func(oldpath, newpath string) error {
					if err := os.Rename(oldpath, moved); err != nil {
						t.Error(err)
					}
					return os.Rename(oldpath, newpath)
				}
			}
			out, err := s.sync(context.Background(), nil)
			if err != nil {
				t.Fatal(err)
			}
			wantOutcomes(t, out, Outcome{Name: "hello", Action: ActionRemoved})
			if out[0].Warning != nil {
				t.Errorf("Warning = %v", out[0].Warning)
			}
			wantFile(t, moved, "main.go", extFiles("v1")["main.go"])
			assertNoLeftovers(t, e)
		})
	}
}

// 移せないソースと、確かめている間に置き換わったソースは、消さずに残し、場所と理由を知らせる。
func TestSyncRemoveKeepsUnmovedSource(t *testing.T) {
	t.Parallel()
	r := newUnsavedRepo(t)
	for _, tt := range []struct {
		name, want string
		prepare    func(t *testing.T, e *env, s *syncer, src source)
	}{
		{"別のファイルシステム", "消すために移せない: ", func(_ *testing.T, _ *env, s *syncer, _ source) {
			s.rename = func(oldpath, newpath string) error {
				return &os.LinkError{Op: "rename", Old: oldpath, New: newpath, Err: syscall.EXDEV}
			}
		}},
		{"移す先の親が無い", "消すために移せない: ", func(_ *testing.T, _ *env, s *syncer, _ source) {
			s.rename = func(oldpath, newpath string) error {
				return os.Rename(oldpath, filepath.Join(newpath, "none", "x"))
			}
		}},
		{"書き込めない置き場所", "消すために移せない: ", func(t *testing.T, _ *env, _ *syncer, src source) {
			t.Helper()
			if os.Geteuid() == 0 {
				t.Skip("root では書き込めないディレクトリを作れない")
			}
			dir := filepath.Dir(src.dir)
			if err := os.Chmod(dir, 0o500); err != nil { //nolint:gosec // G302: 書き込めないディレクトリを作る
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(dir, 0o700) }) //nolint:gosec // G302: t.TempDir の後始末のために戻す
		}},
		{"確かめている間に symlink に替えた", "確かめている間に、別のものに置き換わった", func(t *testing.T, _ *env, s *syncer, src source) {
			t.Helper()
			// 作業ツリーを最後に確かめる git ls-files の後で、ソースを移して symlink を置く。
			git, moved := filepath.Join(t.TempDir(), "git"), filepath.Join(t.TempDir(), "moved")
			writeScript(t, git, fmt.Sprintf("#!/bin/sh\ngit \"$@\"; code=$?\ncase \"$*\" in *ls-files*) mv '%s' '%s'; ln -s '%s' '%s' ;; esac\nexit $code\n", src.dir, moved, moved, src.dir))
			s.opts.Git = git
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			e.sync(t, r.spec("hello", "v1"))
			src := e.source(t, "hello")
			s := newSyncer(e.opts)
			s.removeAll = func(path string) error {
				t.Errorf("%s を消そうとした", path)
				return nil
			}
			tt.prepare(t, e, s, src)
			before, err := os.ReadFile(filepath.Join(src.dir, ".git", "HEAD"))
			if err != nil {
				t.Fatal(err)
			}
			out, err := s.sync(context.Background(), nil)
			if err != nil {
				t.Fatal(err)
			}
			wantOutcomes(t, out, Outcome{Name: "hello", Action: ActionRemoved})
			if want := "ソースを " + src.dir + " に残した。" + tt.want; !strings.Contains(fmt.Sprint(out[0].Warning), want) {
				t.Errorf("Warning = %v, want %s を含む", out[0].Warning, want)
			}
			wantFile(t, src.dir, ".git/HEAD", string(before))
			wantFile(t, src.dir, "main.go", extFiles("v1")["main.go"])
			assertNoLeftovers(t, e)
		})
	}
}
