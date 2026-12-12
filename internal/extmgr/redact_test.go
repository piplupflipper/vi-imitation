package extmgr

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// RedactURL は、URL に埋めた利用者の情報を、URL として読めないものからも除き、ほかの取得元はそのまま返す。
func TestRedactURL(t *testing.T) {
	for repo, want := range map[string]string{ //nolint:gosec // G101: 除くことを確かめる偽の値
		"https://user:token@host/a/b.git":                "https://host/a/b.git",
		"https://token@host/a/b.git":                     "https://host/a/b.git",
		"https://user:@host:8443/b.git?x=1#y":            "https://host:8443/b.git?x=1#y",
		"https://user:to%ken@host/b.git":                 "https://host/b.git",
		"https://user:to@ken@host/b.git":                 "https://host/b.git",
		"https://user:to ken@host/b.git":                 "https://host/b.git",
		"https://user:to/ken@host/b.git":                 "https://host/b.git",
		"https://user:to?ken@host/b.git":                 "https://host/b.git",
		"https://user:to#ken@host/b@c.git":               "https://c.git",
		"https://user:token@host":                        "https://host",
		"https://user:token@host/a@b.git":                "https://host/a@b.git",
		"ssh://git@host/b.git":                           "ssh://host/b.git",
		"https://proxy.example/https://token@host/b.git": "https://proxy.example/https://host/b.git",
		"https://host/a@b.git":                           "https://host/a@b.git",
		"https://host:8443/a@b.git":                      "https://host:8443/a@b.git",
		"https://host/a/b.git":                           "https://host/a/b.git",
		"https://[::1]:8443/a@b.git":                     "https://[::1]:8443/a@b.git",
		"git@host:a/b.git":                               "git@host:a/b.git",
		"/srv/git/a@b.git":                               "/srv/git/a@b.git",
		"/srv//git@x/b.git":                              "/srv//git@x/b.git",
		"file:///srv/git/a@b.git":                        "file:///srv/git/a@b.git",
		"":                                               "",
		"https://":                                       "https://",
		"https://user:1234/rest@host/b.git（見分けられない）": "https://user:1234/rest@host/b.git（見分けられない）",
	} {
		if got := RedactURL(repo); got != want {
			t.Errorf("RedactURL(%q) = %q, want %q", repo, got, want)
		}
	}
	text := "fatal: unable to access 'http://bob:SEC/RET@127.0.0.1:1/x.git/': rejected\nerror: mail a@b c://d"
	if got, want := redactText(text), "fatal: unable to access 'http://127.0.0.1:1/x.git/': rejected\nerror: mail a@b c://d"; got != want {
		t.Errorf("redactText = %q, want %q", got, want)
	}
}

// noProxy は、手元の閉じたポートへの接続を、利用者のプロキシに通さないための環境変数である。
var noProxy = []string{"no_proxy=*", "NO_PROXY=*"}

// git ls-remote、git fetch、git clone のどれが失敗しても、誤りの文言とログに、取得元の URL に埋めた利用者の情報が出ない。
// git に渡す引数の URL は変えない。
//
// req: FR-401
func TestCheckoutHidesCredentials(t *testing.T) {
	t.Parallel()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	hash := strings.Repeat("1", 40)
	for _, tt := range []struct {
		// answer は、git ls-remote の代わりに実行する sh のコマンドである。空なら本物を実行し、閉じたポートなので失敗する。
		name, answer string
		// fails は、誤りかログに失敗が出る git のサブコマンドである。
		fails []string
	}{
		{"問い合わせ", "", []string{"ls-remote"}},
		{"切り替えた後の clone", "exit 0", []string{"clone"}},
		{"1 コミットの fetch と clone", "printf '" + hash + "\\trefs/heads/main\\n'; exit 0", []string{"fetch", "clone"}},
	} {
		for i, userinfo := range []string{"bob:SECRET", "SECRET", "bob:SEC%RETSECRET", "bob:SEC@RETSECRET", "bob:SEC/RETSECRET"} {
			// テストの名前は一時ディレクトリのパスに入るので、利用者の情報を名前に入れない。
			t.Run(fmt.Sprintf("%s/%d", tt.name, i), func(t *testing.T) {
				t.Parallel()
				repo := "http://" + userinfo + "@127.0.0.1:1/x.git"
				dir := t.TempDir()
				script, args := filepath.Join(dir, "git"), filepath.Join(dir, "args")
				body := fmt.Sprintf("#!/bin/sh\necho \"$*\" >>'%s'\nfor a; do case \"$a\" in ls-remote) %s\n;; esac; done\nexec '%s' \"$@\"\n", args, tt.answer, git)
				if tt.answer == "" {
					body = fmt.Sprintf("#!/bin/sh\necho \"$*\" >>'%s'\nexec '%s' \"$@\"\n", args, git)
				}
				if werr := os.WriteFile(script, []byte(body), 0o700); werr != nil { //nolint:gosec // G306: テストが実行するスクリプト
					t.Fatal(werr)
				}
				var rec recorder
				opts := rec.options(CheckoutOptions{Git: script, Env: append(slices.Clone(testEnv), noProxy...)})
				_, cerr := Checkout(context.Background(), newSource(t).dir, repo, "main", "", opts)
				if cerr == nil {
					t.Fatal("Checkout = nil, want an error")
				}
				out := cerr.Error() + "\n" + strings.Join(rec.lines, "\n")
				for _, secret := range []string{"SEC", "RET", "bob"} {
					if strings.Contains(out, secret) {
						t.Errorf("誤りかログに %q がある:\n%s", secret, out)
					}
				}
				for _, sub := range tt.fails {
					if !strings.Contains(out, sub) {
						t.Errorf("誤りとログに git %s の失敗が無い（試したい形になっていない）:\n%s", sub, out)
					}
				}
				if data, rerr := os.ReadFile(args); rerr != nil || !strings.Contains(string(data), repo) {
					t.Errorf("git に渡した引数 = %q, %v; want %q を含む", data, rerr, repo)
				}
			})
		}
	}
}

// 取得元に認証を断られると、git は誤りの文言にユーザー名の側の情報を付けた URL を出す。トークンをユーザー名に書く形（https://token@host/...）でも出さない。
//
// req: FR-401
func TestCheckoutHidesTokenInGitOutput(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	repo := strings.Replace(srv.URL, "://", "://SECRET@", 1) + "/x.git"
	env := append(slices.Clone(testEnv), noProxy...)
	env = append(env, "GIT_ASKPASS=", "SSH_ASKPASS=")
	var rec recorder
	_, err := Checkout(context.Background(), newSource(t).dir, repo, "main", "", rec.options(CheckoutOptions{Env: env}))
	if err == nil || !strings.Contains(err.Error(), "'"+srv.URL+"'") {
		t.Fatalf("誤り = %v, want %s を読めない理由", err, srv.URL)
	}
	if out := err.Error() + strings.Join(rec.lines, "\n"); strings.Contains(out, "SECRET") {
		t.Errorf("誤りかログにトークンがある:\n%s", out)
	}
}

// Sync の誤りの文言にも、取得元の URL に埋めた利用者の情報が出ない。
func TestSyncHidesCredentials(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.opts.Env = append(slices.Clone(e.opts.Env), noProxy...)
	out := e.sync(t, Spec{Name: "hello", Repo: "http://bob:SECRET@127.0.0.1:1/x.git", Version: "main"}) //nolint:gosec // G101: 除くことを確かめる偽の値
	if len(out) != 1 || out[0].Err == nil || !strings.Contains(out[0].Err.Error(), "clone --quiet --no-checkout -- http://127.0.0.1:1/x.git") {
		t.Fatalf("Sync = %+v, want git clone の失敗", out)
	}
	if strings.Contains(out[0].Err.Error(), "SECRET") || strings.Contains(out[0].Err.Error(), "bob") {
		t.Errorf("誤りに利用者の情報がある: %v", out[0].Err)
	}
}
