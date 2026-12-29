package extmgr

import (
	"context"
	"errors"
	"io/fs"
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

// ソースを消す途中に、利用者の git の整理が .git にファイルを増やしても、やり直して消す（#1120）。
// やり直しでは、利用者が後から置いたファイルを消さない。
func TestSyncRemoveRetriesBusySource(t *testing.T) {
	t.Parallel()
	r := newUnsavedRepo(t)
	for _, tt := range []struct {
		name    string
		added   string // 消す途中に増えるファイル
		removed bool
	}{
		{"整理の記録", ".git/gc.log", true},
		{"利用者のファイル", "mine.txt", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			e.sync(t, r.spec("hello", "v1"))
			src := e.source(t, "hello")
			// 裏の整理が持つロックのファイルは、残す理由にしない。
			put(t, src.dir, ".git/objects/maintenance.lock", "")
			s := newSyncer(e.opts)
			calls := 0
			s.removeAll = func(path string) error {
				calls++
				if err := os.RemoveAll(path); err != nil || calls > 2 {
					return err
				}
				// .git/gc.log があると、.git を消せない。初めの 2 回で起こす。
				put(t, src.dir, ".git/gc.log", "")
				put(t, src.dir, tt.added, "")
				return &fs.PathError{Op: "unlinkat", Path: path, Err: syscall.ENOTEMPTY}
			}
			out, err := s.sync(context.Background(), nil)
			if err != nil {
				t.Fatal(err)
			}
			wantOutcomes(t, out, Outcome{Name: "hello", Action: ActionRemoved})
			if calls != 3 {
				t.Errorf("消した回数 = %d, want 3", calls)
			}
			_, serr := os.Lstat(src.dir)
			if (out[0].Warning == nil) != tt.removed || errors.Is(serr, fs.ErrNotExist) != tt.removed {
				t.Errorf("Warning = %v、ソース = %v; want 消えた = %v", out[0].Warning, serr, tt.removed)
			}
			if !tt.removed {
				wantFile(t, src.dir, tt.added, "")
			}
		})
	}
}
