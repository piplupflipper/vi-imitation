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

// removeObject は、取得先のばらのオブジェクトのうち rev が指すものを消す。
func (s source) removeObject(rev string) {
	s.t.Helper()
	h := s.git("rev-parse", "--verify", rev)
	if err := os.Remove(filepath.Join(s.dir, ".git", "objects", h[:2], h[2:])); err != nil {
		s.t.Fatal(err)
	}
}

// partialSource は、取得元 r のコミット commit のオブジェクトをばらで持ち、missing が指すものだけが欠けたソースを作る。
// 受信したオブジェクトを git が 1 つずつ書く途中で止まった形である。何も取り出していない。
func partialSource(t *testing.T, r *repo, commit, missing string) source {
	t.Helper()
	s := newSource(t)
	if err := os.MkdirAll(s.dir, 0o750); err != nil {
		t.Fatal(err)
	}
	s.git("init", "--quiet")
	s.git("remote", "add", "origin", r.dir)
	s.git("fetch", "--quiet", "--depth", "1", "--no-tags", "origin", commit)
	s.removeObject(missing)
	return s
}

// moveAway は、取得元 r を動かして届かなくする。
func (r *repo) moveAway() {
	r.t.Helper()
	moved := r.dir + "-moved"
	if err := os.Rename(r.dir, moved); err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() { _ = os.RemoveAll(moved) })
}

// wantNoRefetchDir は、取得し直す間のディレクトリが残っていないことを確かめる。
func (s source) wantNoRefetchDir() {
	s.t.Helper()
	if _, err := os.Stat(refetchDir(s.dir)); !errors.Is(err, os.ErrNotExist) {
		s.t.Errorf("%s が残った: %v", refetchDir(s.dir), err)
	}
}

// Checkout は、コミットはあるが中身の欠けたソースを、1 回だけ取得し直す。
// 取得し直せなければ、その理由を誤りの 1 行目に書き、ソースを残す。
// 根のツリーの欠けには、取り出しの前に気づく（git の版によっては、取り出しが失敗を返さない。#623）。
func TestCheckoutRecoversPartialSource(t *testing.T) {
	t.Parallel()
	const treeUnreadable = "ツリーが読めない"
	for _, tt := range []struct {
		name, missing string
		// beforeCheckout は、取り出しの前に欠けに気づき、取得し直す理由のログに treeUnreadable が出ることである。
		beforeCheckout bool
	}{
		{"ツリーが無い", "^{tree}", true},
		{"ファイルの中身が無い", ":a.txt", false},
	} {
		for _, pin := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/記録=%v", tt.name, pin), func(t *testing.T) {
				t.Parallel()
				ctx := context.Background()
				r, c := historyRepo(t)
				git, log := loggingGit(t)
				// Log は Checkout が返った後には呼ばれないので、返った後に読む。
				var logged []string
				opts := CheckoutOptions{Git: git, Env: testEnv, Log: func(line string) { logged = append(logged, line) }}
				pinned := ""
				if pin {
					pinned = c[2]
				}
				s := partialSource(t, r, c[2], c[2]+tt.missing)
				got, err := Checkout(ctx, s.dir, r.dir, "light", pinned, opts)
				s.want(got, err, c[2], "3", 1)
				s.wantNoRefetchDir()
				if n := len(slices.DeleteFunc(networkCalls(log()), func(c string) bool { return c != "fetch" })); n != 1 {
					t.Errorf("取得の回数 = %d, want 1", n)
				}
				found := slices.ContainsFunc(logged, func(line string) bool { return strings.Contains(line, treeUnreadable) })
				if found != tt.beforeCheckout {
					t.Errorf("ログに %q がある = %v, want %v\nログ: %q", treeUnreadable, found, tt.beforeCheckout, logged)
				}
				opts.Log = nil

				// Local のソースに揃ったコミットがあれば、取得元に届かなくても、記録のコミットはそこから写す。
				broken := partialSource(t, r, c[2], c[2]+tt.missing)
				r.moveAway()
				if _, err = Checkout(ctx, broken.dir, r.dir, "light", pinned, opts); err == nil || !strings.Contains(strings.SplitN(err.Error(), "\n", 2)[0], "ls-remote") {
					t.Errorf("届かない取得元の誤り = %v, want 1 行目に ls-remote の失敗", err)
				}
				if n := broken.commits(); n != 1 {
					t.Errorf("取得し直せないのにソースが変わった: コミットの数 = %d", n)
				}
				broken.wantNoRefetchDir()
				if pin {
					opts.Local = []string{s.dir}
					got, err = Checkout(ctx, broken.dir, r.dir, "light", pinned, opts)
					broken.want(got, err, c[2], "3", 1)
				}
			})
		}
	}
}

// Checkout は、全履歴のソースに、新しいコミットだけが欠けた形で残っていても、取得し直す。
// 途中で強制終了した取得し直しの跡は、次の Checkout で消す。
func TestCheckoutRecoversPartialUpdate(t *testing.T) {
	t.Parallel()
	r, _ := historyRepo(t)
	s := newSource(t)
	(&repo{t: t, dir: t.TempDir()}).git("clone", "--quiet", "--no-checkout", r.dir, s.dir)
	next := r.commit(map[string]string{"a.txt": "5"})
	s.git("fetch", "--quiet", "--depth", "1", "--no-tags", r.dir, next)
	s.removeObject(next + ":a.txt")
	if err := os.MkdirAll(filepath.Join(refetchDir(s.dir), ".git"), 0o750); err != nil {
		t.Fatal(err)
	}
	got, err := Checkout(context.Background(), s.dir, r.dir, "main", "", CheckoutOptions{Env: testEnv})
	s.want(got, err, next, "5", 1)
	s.wantNoRefetchDir()
}

// Checkout は、取得し直しの要らないソースでも、前の取得し直しが途中で強制終了した跡を始めに消す。
func TestCheckoutRemovesRefetchDir(t *testing.T) {
	t.Parallel()
	r, c := historyRepo(t)
	s := newSource(t)
	got, err := Checkout(context.Background(), s.dir, r.dir, "light", "", CheckoutOptions{Env: testEnv})
	s.want(got, err, c[2], "3", 1)
	if err = os.MkdirAll(filepath.Join(refetchDir(s.dir), ".git"), 0o750); err != nil {
		t.Fatal(err)
	}
	got, err = Checkout(context.Background(), s.dir, r.dir, "light", c[2], CheckoutOptions{Env: testEnv})
	s.want(got, err, c[2], "3", 1)
	s.wantNoRefetchDir()
}

// Checkout は、Local のソースの中身が欠けていれば、そこから写さずに取得元から取得する。
func TestCheckoutPartialLocal(t *testing.T) {
	t.Parallel()
	r, c := historyRepo(t)
	for _, missing := range []string{"^{tree}", ":a.txt"} {
		local := partialSource(t, r, c[2], c[2]+missing)
		git, log := loggingGit(t)
		s := newSource(t)
		got, err := Checkout(context.Background(), s.dir, r.dir, "light", c[2], CheckoutOptions{Git: git, Env: testEnv, Local: []string{local.dir}})
		s.want(got, err, c[2], "3", 1)
		if calls := networkCalls(log()); !slices.Equal(calls, []string{"ls-remote", "fetch"}) {
			t.Errorf("%s: 取得元とのやり取り = %v", missing, calls)
		}
	}
}

// Checkout は、受信したオブジェクトを、数が少なくても、利用者の設定によらず、ばらで書かずにパックにする。
func TestCheckoutKeepsPack(t *testing.T) {
	t.Parallel()
	r, c := historyRepo(t)
	cfg := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(cfg, []byte("[fetch]\n\tunpackLimit = 500\n[transfer]\n\tunpackLimit = 500\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := newSource(t)
	got, err := Checkout(context.Background(), s.dir, r.dir, "light", "", CheckoutOptions{Env: append(slices.Clone(testEnv), "GIT_CONFIG_GLOBAL="+cfg)})
	s.want(got, err, c[2], "3", 1)
	if out := s.git("count-objects"); !strings.HasPrefix(out, "0 objects") {
		t.Errorf("ばらのオブジェクト = %s, want 0", out)
	}
}

// Checkout は、src の .git が git のリポジトリとして読めなくても、src を含む利用者のリポジトリを変えず、src を作り直す。
// 置き場所が symlink 越しでも同じである。
func TestCheckoutLeavesOuterRepoAlone(t *testing.T) {
	t.Parallel()
	r, c := historyRepo(t)
	for _, tt := range []struct {
		name            string
		emptyHead, link bool
	}{
		{"空の .git", false, false},
		{"空の HEAD", true, false},
		{"symlink 越し", false, true},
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
			data := filepath.Join(outer.dir, "data")
			if err := os.MkdirAll(filepath.Join(data, "src", "p", ".git"), 0o750); err != nil {
				t.Fatal(err)
			}
			if tt.link {
				link := filepath.Join(t.TempDir(), "data")
				if err := os.Symlink(data, link); err != nil {
					t.Fatal(err)
				}
				data = link
			}
			s := source{t: t, dir: filepath.Join(data, "src", "p")}
			if tt.emptyHead {
				s.git("init", "--quiet")
				if err := os.WriteFile(filepath.Join(s.dir, ".git", "HEAD"), nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			got, err := Checkout(context.Background(), s.dir, r.dir, "light", "", CheckoutOptions{Env: testEnv})
			if b, rerr := os.ReadFile(work); rerr != nil || string(b) != "uncommitted" {
				t.Errorf("未コミットの変更 = %q, %v", b, rerr)
			}
			if url, now := outer.git("remote", "get-url", "origin"), outer.git("rev-parse", "HEAD"); url != "/outer/origin" || now != head {
				t.Errorf("外のリポジトリの origin = %s、HEAD = %s, want /outer/origin と %s", url, now, head)
			}
			if branch := outer.git("symbolic-ref", "--short", "HEAD"); branch != "main" {
				t.Errorf("外のリポジトリのブランチ = %s, want main", branch)
			}
			s.want(got, err, c[2], "3", 1)
		})
	}
}

// Checkout は、全履歴の取得に切り替えるとき、何も取り出していないリポジトリを消して clone する。
// SHA-256 のリポジトリからは、git init で作った SHA-1 のリポジトリへ取得できないので、消さなければ成り立たない。
func TestCheckoutSHA256(t *testing.T) {
	t.Parallel()
	r := &repo{t: t, dir: t.TempDir()}
	r.git("init", "--quiet", "--initial-branch=main", "--object-format=sha256")
	commit := r.commit(map[string]string{"a.txt": "1"})
	s := newSource(t)
	got, err := Checkout(context.Background(), s.dir, r.dir, "main", "", CheckoutOptions{Env: testEnv})
	s.want(got, err, commit, "1", 1)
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

// Sync は、Checkout と違い、これまでどおり全履歴を取得し、git に進み具合を出させない。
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
	quiet := func(lines []string) []string {
		t.Helper()
		for _, l := range lines {
			if f := strings.Fields(l); (f[0] == "clone" || f[0] == "fetch") && (f[1] != "--quiet" || slices.Contains(f, "--progress")) {
				t.Errorf("git の引数 = %q, want --quiet", l)
			}
		}
		return networkCalls(lines)
	}
	if calls := quiet(log()); !slices.Equal(calls, []string{"clone"}) {
		t.Errorf("初めの取得元とのやり取り = %v, want clone", calls)
	}
	if n := s.commits(); n != 2 {
		t.Errorf("clone したコミットの数 = %d, want 2", n)
	}
	r.commitExt("v3")
	c4 := r.commitExt("v4")
	wantOutcomes(t, e.sync(t, Spec{Name: "hello", Repo: r.dir, Version: "main"}), Outcome{Name: "hello", Action: ActionUpdated, Commit: c4})
	if calls := quiet(log()); !slices.Equal(calls, []string{"fetch"}) {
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
		{"-https://bob:SECRET@host/x.git", "v1", ""},
		{"relative/repo", "v1", ""},
		{"/abs", "", ""},
		{"/abs", "--force", ""},
		{"/abs", "v1", "abc"},
	} {
		if _, err := Checkout(context.Background(), src, tt.repo, tt.version, tt.pinned, CheckoutOptions{Env: testEnv}); err == nil || strings.Contains(err.Error(), "SECRET") {
			t.Errorf("Checkout(%q, %q, %q) = %v, want an error without credentials", tt.repo, tt.version, tt.pinned, err)
		}
	}
	if _, err := Checkout(context.Background(), src, "/abs", "v1", "", CheckoutOptions{Git: "no-such-git-command"}); !errors.Is(err, ErrGitNotFound) {
		t.Errorf("Checkout with a missing git = %v, want ErrGitNotFound", err)
	}
	if _, err := os.Stat(src); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("拒んだのに %s を作った: %v", src, err)
	}
}
