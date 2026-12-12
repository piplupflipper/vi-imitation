package extmgr

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Checkout は、版を解決し、そのコミットを取得して作業ツリーをそのコミットにする。
// 2 回目は同じソースを使い、記録したコミット（pinned）があればそれを、無ければ版を解決し直したコミットを取り出す。
func TestCheckout(t *testing.T) {
	r := newRepo(t)
	first := r.commit(map[string]string{"a.txt": "1"})
	r.git("tag", "v1")
	second := r.commit(map[string]string{"a.txt": "2"})
	src := filepath.Join(t.TempDir(), "src", "p")
	opts := CheckoutOptions{Env: testEnv}
	ctx := context.Background()

	read := func() string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(src, "a.txt"))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	if got, err := Checkout(ctx, src, r.dir, "v1", "", opts); err != nil || got != first || read() != "1" {
		t.Fatalf("Checkout(v1) = %q, %v; a.txt = %q; want %q", got, err, read(), first)
	}
	if got, err := Checkout(ctx, src, r.dir, "main", "", opts); err != nil || got != second || read() != "2" {
		t.Fatalf("Checkout(main) = %q, %v; want %q", got, err, second)
	}
	// 記録したコミットがあれば、版がブランチでもそのコミットを取り出す。
	if got, err := Checkout(ctx, src, r.dir, "main", first, opts); err != nil || got != first || read() != "1" {
		t.Fatalf("Checkout(main, pinned) = %q, %v; want %q", got, err, first)
	}
	// 追跡していないファイルは消す。
	if err := os.WriteFile(filepath.Join(src, "build.o"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Checkout(ctx, src, r.dir, "v1", "", opts); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(src, "build.o")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("追跡していないファイルが残った: %v", err)
	}
	if _, err := Checkout(ctx, src, r.dir, "v9", "", opts); err == nil || !strings.Contains(err.Error(), `"v9"`) {
		t.Errorf("Checkout(v9) = %v, want an error naming the version", err)
	}
}

// historyRepo は、4 つのコミットを持つ取得元を作る。a.txt の中身は、コミットの番号（1 から 4）である。
// 2 つ目に注釈付きのタグ annotated、3 つ目にタグ light と、同じ名前のタグとブランチ both（ブランチは 4 つ目）を付け、main は 4 つ目を指す。
func historyRepo(t *testing.T) (*repo, []string) {
	t.Helper()
	r := newRepo(t)
	var commits []string
	for _, body := range []string{"1", "2", "3", "4"} {
		commits = append(commits, r.commit(map[string]string{"a.txt": body}))
	}
	r.git("tag", "-a", "-m", "annotated", "annotated", commits[1])
	r.git("tag", "light", commits[2])
	r.git("tag", "both", commits[2])
	r.git("branch", "both", commits[3])
	return r, commits
}

// source は、Checkout の取得先である。
type source struct {
	t   *testing.T
	dir string
}

func newSource(t *testing.T) source {
	t.Helper()
	return source{t: t, dir: filepath.Join(t.TempDir(), "src", "p")}
}

// git は、取得先で git を実行し、標準出力を返す。
func (s source) git(args ...string) string {
	s.t.Helper()
	return (&repo{t: s.t, dir: s.dir}).git(args...)
}

// want は、Checkout の結果 got と err、取り出した作業ツリー、取得してあるコミットの数を確かめる。
// commits が 0 なら数を確かめない。
func (s source) want(got string, err error, commit, body string, commits int) {
	s.t.Helper()
	if err != nil || got != commit {
		s.t.Fatalf("Checkout = %q, %v; want %q", got, err, commit)
	}
	if b, rerr := os.ReadFile(filepath.Join(s.dir, "a.txt")); rerr != nil || string(b) != body {
		s.t.Errorf("a.txt = %q, %v; want %q", b, rerr, body)
	}
	if head := s.git("rev-parse", "HEAD"); head != commit {
		s.t.Errorf("HEAD = %s, want %s", head, commit)
	}
	if n := s.commits(); commits != 0 && n != commits {
		s.t.Errorf("取得したコミットの数 = %d, want %d", n, commits)
	}
}

// commits は、取得先にあるコミットのオブジェクトの数を返す（参照からたどれないものも数える）。
func (s source) commits() int {
	s.t.Helper()
	types := s.git("cat-file", "--batch-all-objects", "--batch-check=%(objecttype)")
	return strings.Count(types+"\n", "commit\n")
}

// loggingGit は、引数を 1 行ずつ記録してから本物の git を実行するスクリプトを作り、そのパスと、記録を読んで空にする関数を返す。
func loggingGit(t *testing.T) (string, func() []string) {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	script, log := filepath.Join(dir, "git"), filepath.Join(dir, "log")
	body := fmt.Sprintf("#!/bin/sh\necho \"$*\" >>'%s'\nexec '%s' \"$@\"\n", log, git)
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil { //nolint:gosec // G306: テストが実行するスクリプト
		t.Fatal(err)
	}
	return script, func() []string {
		t.Helper()
		data, err := os.ReadFile(log)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(log); err != nil {
			t.Fatal(err)
		}
		return strings.Split(strings.TrimSpace(string(data)), "\n")
	}
}

// networkCalls は、git の引数の記録のうち、取得元とやり取りするもの（clone、ls-remote、origin からの fetch）のサブコマンドを返す。
func networkCalls(log []string) []string {
	var calls []string
	for _, line := range log {
		f := strings.Fields(line)
		switch {
		case slices.Contains(f, "clone"):
			calls = append(calls, "clone")
		case slices.Contains(f, "ls-remote"):
			calls = append(calls, "ls-remote")
		case slices.Contains(f, "fetch") && slices.Contains(f, "origin"):
			calls = append(calls, "fetch")
		}
	}
	return calls
}

// refusingEnv は、コミットのハッシュを名指しした取得に応じない取得元を表す環境変数である。
// git の通信の版 0 では、取得元（git upload-pack）は、参照の指すもの以外を求められると断る。
func refusingEnv(t *testing.T) []string {
	t.Helper()
	cfg := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(cfg, []byte("[protocol]\n\tversion = 0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return append(slices.Clone(testEnv), "GIT_CONFIG_GLOBAL="+cfg)
}

// Checkout は、版の書き方とロックファイルの記録の有無によらず、使う 1 コミットだけを取得する。
// 版はタグ、ブランチ、コミットのハッシュの順に探し、注釈付きのタグはコミットまでたどる。
func TestCheckoutFetchesOneCommit(t *testing.T) {
	t.Parallel()
	r, c := historyRepo(t)
	for _, tt := range []struct {
		name, version, pinned, want, body string
	}{
		{"タグ", "light", "", c[2], "3"},
		{"注釈付きのタグ", "annotated", "", c[1], "2"},
		{"ブランチ", "main", "", c[3], "4"},
		{"同じ名前のタグとブランチ", "both", "", c[2], "3"},
		{"完全なハッシュ", c[0], "", c[0], "1"},
		{"ロックファイルの記録", "main", c[1], c[1], "2"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := newSource(t)
			git, log := loggingGit(t)
			got, err := Checkout(context.Background(), s.dir, r.dir, tt.version, tt.pinned, CheckoutOptions{Git: git, Env: testEnv})
			s.want(got, err, tt.want, tt.body, 1)
			if calls := networkCalls(log()); !slices.Equal(calls, []string{"ls-remote", "fetch"}) {
				t.Errorf("取得元とのやり取り = %v", calls)
			}
		})
	}
}

// Checkout は、1 コミットだけの取得ができないとき（短縮したハッシュなど ls-remote で決められない版、
// コミットを名指しした取得に応じない取得元）に、全履歴の取得に切り替える。
func TestCheckoutFallsBackToFullHistory(t *testing.T) {
	t.Parallel()
	r, c := historyRepo(t)
	refusing := refusingEnv(t)
	for _, tt := range []struct {
		name, version, pinned, want, body string
		env                               []string
		commits                           int
	}{
		{"短縮したハッシュ", c[0][:10], "", c[0], "1", testEnv, 4},
		{"ブランチの祖先", "main~2", "", c[1], "2", testEnv, 4},
		{"断る取得元の完全なハッシュ", c[0], "", c[0], "1", refusing, 4},
		{"断る取得元のロックファイルの記録", "main", c[1], c[1], "2", refusing, 4},
		// タグとブランチは名前で求めるので、断る取得元でも 1 コミットだけで済む。
		{"断る取得元の注釈付きのタグ", "annotated", "", c[1], "2", refusing, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			opts := CheckoutOptions{Env: tt.env}
			s := newSource(t)
			got, err := Checkout(ctx, s.dir, r.dir, tt.version, tt.pinned, opts)
			s.want(got, err, tt.want, tt.body, tt.commits)

			// 1 コミットだけを取得してあるソースからも切り替わる。
			s = newSource(t)
			got, err = Checkout(ctx, s.dir, r.dir, "main", "", opts)
			s.want(got, err, c[3], "4", 1)
			got, err = Checkout(ctx, s.dir, r.dir, tt.version, tt.pinned, opts)
			s.want(got, err, tt.want, tt.body, 0)
		})
	}
}

// Checkout は、全履歴で取得してあるソースに記録のコミットがあれば、取得元に届かなくてもそれを使う。
// 取得が要るのに届かなければ、問い合わせを 1 回だけして、ソースを消さずに誤りを返す。
func TestCheckoutUnreachable(t *testing.T) {
	t.Parallel()
	r, c := historyRepo(t)
	s := newSource(t)
	(&repo{t: t, dir: t.TempDir()}).git("clone", "--quiet", "--no-checkout", r.dir, s.dir)
	if err := os.Rename(r.dir, r.dir+"-moved"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(r.dir + "-moved") })
	git, log := loggingGit(t)
	opts := CheckoutOptions{Git: git, Env: testEnv}
	got, err := Checkout(context.Background(), s.dir, r.dir, "main", c[1], opts)
	s.want(got, err, c[1], "2", 4)
	if calls := networkCalls(log()); len(calls) != 0 {
		t.Errorf("取得元とのやり取り = %v, want 無し", calls)
	}

	for _, tt := range []struct{ name, dir, version, pinned string }{
		{"全履歴のソースと別の版", s.dir, "light", ""},
		{"全履歴のソースと無いコミット", s.dir, "main", strings.Repeat("0", 40)},
		{"空のソース", newSource(t).dir, "main", c[1]},
	} {
		if _, err := Checkout(context.Background(), tt.dir, r.dir, tt.version, tt.pinned, opts); err == nil {
			t.Errorf("%s: 取得元に届かないのに誤りが無い", tt.name)
		}
		if calls := networkCalls(log()); !slices.Equal(calls, []string{"ls-remote"}) {
			t.Errorf("%s: 取得元とのやり取り = %v, want ls-remote だけ", tt.name, calls)
		}
	}
	if n := s.commits(); n != 4 {
		t.Errorf("残っているコミットの数 = %d, want 4", n)
	}
}

// Checkout は、前の取得が強制終了で止まった跡（受信の途中のパックと、git のロックのファイル）を消し、そのソースに取得する。
func TestCheckoutRemovesLeftovers(t *testing.T) {
	t.Parallel()
	r, c := historyRepo(t)
	s := newSource(t)
	if err := os.MkdirAll(s.dir, 0o750); err != nil {
		t.Fatal(err)
	}
	s.git("init", "--quiet")
	s.git("remote", "add", "origin", r.dir)
	leave := func() []string {
		t.Helper()
		var files []string
		for _, f := range []string{"objects/pack/tmp_pack_abc123", "objects/pack/tmp_idx_abc123", "shallow.lock", "index.lock"} {
			p := filepath.Join(s.dir, ".git", f)
			if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
			files = append(files, p)
		}
		return files
	}
	gone := func(files []string) {
		t.Helper()
		for _, f := range files {
			if _, err := os.Stat(f); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("%s が残った: %v", f, err)
			}
		}
	}
	files := leave()
	got, err := Checkout(context.Background(), s.dir, r.dir, "light", "", CheckoutOptions{Env: testEnv})
	s.want(got, err, c[2], "3", 1)
	gone(files)
	// 取得してあるソースに別の版を取得するときも同じである。
	files = leave()
	got, err = Checkout(context.Background(), s.dir, r.dir, "main", "", CheckoutOptions{Env: testEnv})
	s.want(got, err, c[3], "4", 2)
	gone(files)
}

// Checkout は、使うコミットが Local のソースにあれば、取得元に届かなくてもそこから写し、Local のソースを変えない。
func TestCheckoutLocal(t *testing.T) {
	t.Parallel()
	r, c := historyRepo(t)
	ctx := context.Background()
	first, second, third := newSource(t), newSource(t), newSource(t)
	got, err := Checkout(ctx, first.dir, r.dir, "light", "", CheckoutOptions{Env: testEnv})
	first.want(got, err, c[2], "3", 1)
	git, log := loggingGit(t)
	opts := CheckoutOptions{Git: git, Env: testEnv, Local: []string{filepath.Join(t.TempDir(), "none"), first.dir}}

	// 版を解決するための問い合わせだけをして、取得はしない。
	got, err = Checkout(ctx, second.dir, r.dir, "both", "", opts)
	second.want(got, err, c[2], "3", 1)
	if calls := networkCalls(log()); !slices.Equal(calls, []string{"ls-remote"}) {
		t.Errorf("取得元とのやり取り = %v, want ls-remote だけ", calls)
	}
	// Local に無いコミットは取得元から取得し、Local の作業ツリーは変えない。
	got, err = Checkout(ctx, second.dir, r.dir, "main", "", opts)
	second.want(got, err, c[3], "4", 2)
	first.want(c[2], nil, c[2], "3", 1)

	if err = os.RemoveAll(r.dir); err != nil {
		t.Fatal(err)
	}
	got, err = Checkout(ctx, third.dir, r.dir, "light", c[2], opts)
	third.want(got, err, c[2], "3", 1)
	first.want(c[2], nil, c[2], "3", 1)
}

// Sync は、Checkout と違い、これまでどおり全履歴を取得する。
func TestSyncFetchesFullHistory(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	c1 := r.commitExt("v1")
	r.git("tag", "v1")
	r.commitExt("v2")
	e := newEnv(t)
	git, log := loggingGit(t)
	e.opts.Git = git
	s := source{t: t, dir: filepath.Join(filepath.Dir(e.opts.ExtensionsDir), "extmgr", "src", "hello")}

	wantOutcomes(t, e.sync(t, Spec{Name: "hello", Repo: r.dir, Version: "v1"}), Outcome{Name: "hello", Action: ActionInstalled, Commit: c1})
	if calls := networkCalls(log()); !slices.Equal(calls, []string{"clone"}) {
		t.Errorf("初めの取得元とのやり取り = %v, want clone", calls)
	}
	if n := s.commits(); n != 2 {
		t.Errorf("clone したコミットの数 = %d, want 2", n)
	}
	r.commitExt("v3")
	c4 := r.commitExt("v4")
	wantOutcomes(t, e.sync(t, Spec{Name: "hello", Repo: r.dir, Version: "main"}), Outcome{Name: "hello", Action: ActionUpdated, Commit: c4})
	if calls := networkCalls(log()); !slices.Equal(calls, []string{"fetch"}) {
		t.Errorf("2 回目の取得元とのやり取り = %v, want fetch", calls)
	}
	if n := s.commits(); n != 4 {
		t.Errorf("fetch した後のコミットの数 = %d, want 4", n)
	}
}

// Checkout は、git の引数に紛れる値と相対パスの取得元を、git を起動する前に拒む。
func TestCheckoutRejects(t *testing.T) {
	src := filepath.Join(t.TempDir(), "src")
	for _, tt := range []struct{ repo, version, pinned string }{
		{"", "v1", ""},
		{"-oops", "v1", ""},
		{"relative/repo", "v1", ""},
		{"/abs", "", ""},
		{"/abs", "--force", ""},
		{"/abs", "v1", "abc"},
	} {
		if _, err := Checkout(context.Background(), src, tt.repo, tt.version, tt.pinned, CheckoutOptions{Env: testEnv}); err == nil {
			t.Errorf("Checkout(%q, %q, %q) = nil, want an error", tt.repo, tt.version, tt.pinned)
		}
	}
	if _, err := Checkout(context.Background(), src, "/abs", "v1", "", CheckoutOptions{Git: "no-such-git-command"}); !errors.Is(err, ErrGitNotFound) {
		t.Errorf("Checkout with a missing git = %v, want ErrGitNotFound", err)
	}
	if _, err := os.Stat(src); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("拒んだのに %s を作った: %v", src, err)
	}
}
