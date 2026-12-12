package extmgr

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/synctest"
	"time"
)

// 受信の行から、百分率、量、速度を読む。知らない形の行は捨てる。
//
// req: FR-401
func TestParseReceiving(t *testing.T) {
	for _, tt := range []struct {
		line string
		want Receiving
		ok   bool
	}{
		{"Receiving objects:   1% (25/2482)", Receiving{Percentage: 1}, true},
		{"Receiving objects:  25% (640/2482), 6.45 MiB | 888.00 KiB/s", Receiving{25, "6.45 MiB", "888.00 KiB/s"}, true},
		{"Receiving objects: 100% (2482/2482), 1.20 GiB | 12.34 MiB/s, done.", Receiving{100, "1.20 GiB", "12.34 MiB/s"}, true},
		{"Receiving objects: 100% (3/3), 512 bytes | 512 bytes/s, done.", Receiving{100, "512 bytes", "512 bytes/s"}, true},
		{"Receiving objects: 100% (3/3), done.", Receiving{Percentage: 100}, true},
		{"Receiving objects: 999% (3/3)", Receiving{}, false},
		{"Receiving objects:  25% (640/2482), 6.45 MiB", Receiving{}, false},
		{"Receiving objects:  25% (640/2482), ??? | 888.00 KiB/s", Receiving{}, false},
		{"Receiving objects:", Receiving{}, false},
		{"オブジェクトを受信中:  25% (640/2482)", Receiving{}, false},
		{"remote: Receiving objects:  25% (640/2482)", Receiving{}, false},
		{"remote: Counting objects:  38% (425/1118)", Receiving{}, false},
		{"Resolving deltas:  31% (487/1568)", Receiving{}, false},
		{"fatal: early EOF", Receiving{}, false},
		{"", Receiving{}, false},
	} {
		if got, ok := parseReceiving(tt.line); got != tt.want || ok != tt.ok {
			t.Errorf("parseReceiving(%q) = %+v, %v; want %+v, %v", tt.line, got, ok, tt.want, tt.ok)
		}
	}
}

// 失敗の誤りの文言から除く行は、git の経過の行だけである。取得元の知らせと誤りは残す。
func TestIsGitProgress(t *testing.T) {
	for line, want := range map[string]bool{
		"Cloning into '/tmp/src/p'...":                                     true,
		"remote: Enumerating objects: 1118, done.        ":                 true,
		"remote: Counting objects:  38% (425/1118)        ":                true,
		"remote: Compressing objects: 100% (81/81), done.":                 true,
		"remote: Total 88 (delta 2), reused 39 (delta 1), pack-reused 0":   true,
		"Receiving objects:  25% (640/2482), 6.45 MiB | 888.00 KiB/s":      true,
		"Resolving deltas:  31% (487/1568)":                                true,
		"Checking connectivity: 2482, done.":                               true,
		"Receiving objects:":                                               false,
		"remote: Repository not found.":                                    false,
		"remote: ERROR: 403":                                               false,
		"remote: Error code: 403":                                          false,
		"error: RPC failed; curl 18 transfer closed with 3 bytes expected": false,
		"fatal: early EOF":                                                 false,
		"":                                                                 false,
	} {
		if got := isGitProgress(line); got != want {
			t.Errorf("isGitProgress(%q) = %v, want %v", line, got, want)
		}
	}
}

// gitOutput は、行の途中で切れて届いた出力をつないで読み、書き換える途中の行のログを 1 秒に 1 行までに間引き、
// 進み具合の行を除いた出力を String で返す。
//
// req: FR-401
func TestGitOutput(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var got []Receiving
		var log []string
		o := &gitOutput{progress: func(r Receiving) { got = append(got, r) }, log: func(l string) { log = append(log, l) }}
		write := func(s string) {
			t.Helper()
			if n, err := o.Write([]byte(s)); n != len(s) || err != nil {
				t.Fatalf("Write(%q) = %d, %v", s, n, err)
			}
		}
		write("remote: Welcome\r\nremote: Counting objects:  38% (425/1118)        \rremote: Counting objects:  39% (436/1118)        \r")
		write("remote: Counting objects: 100% (1118/1118), done.        \nReceiving obj")
		if len(got) != 0 {
			t.Errorf("受信の前の知らせ = %+v", got)
		}
		time.Sleep(time.Second)
		write("ects:  25% (640/2482)\rReceiving objects:  26% (650/2482), 6.45 MiB | 888.00 KiB/s\r")
		write("Receiving objects: ???\nerror: RPC failed\r\n")
		time.Sleep(time.Second)
		write("Resolving deltas:  31% (487/1568)\rfatal: early EOF\nfatal: no newline")

		first, second := Receiving{Percentage: 25}, Receiving{26, "6.45 MiB", "888.00 KiB/s"}
		if want := []Receiving{first, second, second}; !slices.Equal(got, want) {
			t.Errorf("知らせ = %+v, want %+v", got, want)
		}
		if want := []string{
			"remote: Welcome",
			"remote: Counting objects:  38% (425/1118)",
			"remote: Counting objects: 100% (1118/1118), done.",
			"Receiving objects:  25% (640/2482)",
			"Receiving objects: ???",
			"error: RPC failed",
			"Resolving deltas:  31% (487/1568)",
			"fatal: early EOF",
		}; !slices.Equal(log, want) {
			t.Errorf("ログ = %q, want %q", log, want)
		}
		if got, want := o.String(), "remote: Welcome\nReceiving objects: ???\nerror: RPC failed\nfatal: early EOF\nfatal: no newline"; got != want {
			t.Errorf("String() = %q, want %q", got, want)
		}
		write("\rReceiving objects:  27% (6")
		if got := o.String(); !strings.HasSuffix(got, "fatal: no newline\nReceiving objects:  27% (6") {
			t.Errorf("途中で切れた行のある String() = %q", got)
		}
		write("50/2482)\r * [new tag]         v1         -> v1")
		if got := o.String(); !strings.HasSuffix(got, "fatal: no newline\n") {
			t.Errorf("参照の一覧の行で終わる String() = %q", got)
		}
	})
}

// recorder は、CheckoutOptions の Progress と Log に届いたものを覚える。
type recorder struct {
	mu       sync.Mutex
	progress []Receiving
	lines    []string
}

func (r *recorder) options(o CheckoutOptions) CheckoutOptions {
	o.Progress = func(p Receiving) {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.progress = append(r.progress, p)
	}
	o.Log = func(line string) {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.lines = append(r.lines, line)
	}
	return o
}

// receives は、受信する git を起動した回数と、そのうち最後まで受信した（100% を知らせた）回数を返す。
func (r *recorder) receives() (started, finished int) {
	for i, p := range r.progress {
		if p.Percentage < 0 {
			started++
		}
		if p.Percentage == 100 && (i == 0 || r.progress[i-1].Percentage != 100) {
			finished++
		}
	}
	return started, finished
}

// logged は、parts をすべて含むログの行の数を返す。
func (r *recorder) logged(parts ...string) int {
	n := 0
	for _, l := range r.lines {
		if !slices.ContainsFunc(parts, func(p string) bool { return !strings.Contains(l, p) }) {
			n++
		}
	}
	return n
}

// Checkout は、1 コミットだけの取得でも、全履歴の取得に切り替えた後でも、取得し直すときでも、受信の進み具合を知らせ、git の出力をログに渡す。
// 切り替えと取得し直しの理由は、ログの 1 行に書く。利用者の言語と端末の幅の環境変数は、読み方に影響しない。
//
// req: FR-401
func TestCheckoutReportsReceiving(t *testing.T) {
	t.Parallel()
	r, c := historyRepo(t)
	env := append(slices.Clone(testEnv), "LC_ALL=ja_JP.UTF-8", "LANGUAGE=ja", "COLUMNS=20")
	refusing := append(refusingEnv(t), "COLUMNS=20")
	for _, tt := range []struct {
		name, version     string
		env               []string
		source            func(t *testing.T) source
		started, finished int
		why               []string
	}{
		{"1 コミット", "light", env, newSource, 1, 1, nil},
		{"短縮したハッシュ", c[0][:10], env, newSource, 1, 1, []string{"全履歴の取得に切り替える", c[0][:10]}},
		{"断る取得元", c[0], refusing, newSource, 2, 1, []string{"全履歴の取得に切り替える", "fetch", "失敗した", c[0]}},
		{"欠けたソース", "light", env, func(t *testing.T) source { return partialSource(t, r, c[2], c[2]+":a.txt") }, 1, 1, []string{"取得し直す", "checkout", "失敗した"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := tt.source(t)
			var rec recorder
			// パスで書いた取得元の git clone は、受信せずにファイルを写すので、URL で書く。
			if _, err := Checkout(context.Background(), s.dir, "file://"+r.dir, tt.version, "", rec.options(CheckoutOptions{Env: tt.env})); err != nil {
				t.Fatal(err)
			}
			if started, finished := rec.receives(); started != tt.started || finished != tt.finished || rec.progress[0].Percentage >= 0 {
				t.Errorf("受信の始まり %d 回、終わり %d 回, want %d 回と %d 回: %+v", started, finished, tt.started, tt.finished, rec.progress)
			}
			if n := rec.logged("git: Receiving objects: 100%"); n != tt.finished {
				t.Errorf("受信の終わりのログ = %d 行, want %d 行: %q", n, tt.finished, rec.lines)
			}
			whys := rec.logged("切り替える") + rec.logged("取得し直す")
			if tt.why == nil && whys != 0 || tt.why != nil && (whys != 1 || rec.logged(tt.why...) != 1) {
				t.Errorf("理由のログ = %q, want %q を含む 1 行", rec.lines, tt.why)
			}
			if slices.ContainsFunc(rec.lines, func(l string) bool { return strings.ContainsAny(l, "\r\n") }) {
				t.Errorf("1 行でないログがある: %q", rec.lines)
			}
		})
	}
}

// scriptGit は、サブコマンドが fetch か clone なら sh の body を、ほかは本物の git を実行するスクリプトを作り、そのパスを返す。
func scriptGit(t *testing.T, body string) string {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(t.TempDir(), "git")
	text := fmt.Sprintf("#!/bin/sh\nfor a; do case \"$a\" in fetch|clone)\n%s\n;; esac; done\nexec '%s' \"$@\"\n", body, git)
	if err := os.WriteFile(script, []byte(text), 0o700); err != nil { //nolint:gosec // G306: テストが実行するスクリプト
		t.Fatal(err)
	}
	return script
}

// 受信に失敗したときの誤りの文言には、git の誤りだけを入れ、進み具合の行を入れない。
//
// req: FR-401
func TestCheckoutFailureOmitsProgress(t *testing.T) {
	t.Parallel()
	r, _ := historyRepo(t)
	git := scriptGit(t, `printf "Cloning into 'p'...\nremote: Enumerating objects: 1118, done.        \nremote: Counting objects:  38%% (425/1118)        \r" >&2
printf "Receiving objects:  25%% (640/2482)\rReceiving objects:  26%% (650/2482), 6.45 MiB | 888.00 KiB/s\rerror: RPC failed; curl 18\nfatal: early EOF\n" >&2
exit 128`)
	var rec recorder
	_, err := Checkout(context.Background(), newSource(t).dir, r.dir, "light", "", rec.options(CheckoutOptions{Git: git, Env: testEnv}))
	if err == nil || !strings.HasSuffix(err.Error(), ":\nerror: RPC failed; curl 18\nfatal: early EOF") {
		t.Errorf("誤り = %v, want git の誤りの 2 行", err)
	}
	if strings.Contains(fmt.Sprint(err), "objects:") || rec.logged("切り替える", "objects:") != 0 {
		t.Errorf("誤り %v かログ %q に進み具合の行がある", err, rec.lines)
	}
	if rec.logged("切り替える", "RPC failed", "early EOF") != 1 {
		t.Errorf("ログ = %q, want 切り替えの理由の 1 行", rec.lines)
	}
	if want := (Receiving{26, "6.45 MiB", "888.00 KiB/s"}); !slices.Contains(rec.progress, want) {
		t.Errorf("知らせ = %+v, want %+v を含む", rec.progress, want)
	}
}

// Checkout を受信の途中で取り消すと、git のプロセスグループが終わり、標準エラー出力を読む goroutine も終わってから返る。
//
// req: FR-401
func TestCheckoutCancelStopsReading(t *testing.T) {
	// ほかのテストの goroutine と分けるため、並行に動かさない。
	r, _ := historyRepo(t)
	pidFile := filepath.Join(t.TempDir(), "pid")
	git := scriptGit(t, fmt.Sprintf(`echo $$ >'%s'
(while :; do printf 'Receiving objects:  25%%%% (640/2482)\r' >&2; done) &
wait`, pidFile))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var rec recorder
	opts := rec.options(CheckoutOptions{Git: git, Env: testEnv})
	record := opts.Progress
	// reading は、子プロセスの出力を写し終えていない os/exec の goroutine があるかと、すべての goroutine のスタックを返す。
	reading := func() (bool, string) {
		buf := make([]byte, 1<<20)
		stacks := string(buf[:runtime.Stack(buf, true)])
		return strings.Contains(stacks, "os/exec.(*Cmd).writerDescriptor"), stacks
	}
	opts.Progress = func(p Receiving) {
		record(p)
		if len(rec.progress) == 10 {
			if ok, stacks := reading(); !ok {
				t.Errorf("読んでいる間の goroutine を見つけられない（見分け方が合っていない）:\n%s", stacks)
			}
			cancel()
		}
	}
	if _, err := Checkout(ctx, newSource(t).dir, r.dir, "light", "", opts); !errors.Is(err, context.Canceled) {
		t.Fatalf("Checkout = %v, want context.Canceled", err)
	}
	n := len(rec.progress)
	if ok, stacks := reading(); ok {
		t.Errorf("git の出力を読む goroutine が残っている:\n%s", stacks)
	}
	data, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); !errors.Is(syscall.Kill(-pid, 0), syscall.ESRCH); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("git のプロセスグループ %d が残っている", pid)
		}
	}
	if len(rec.progress) != n {
		t.Errorf("Checkout が返った後に進み具合が届いた: %d 件から %d 件", n, len(rec.progress))
	}
}

// git が終わった後も、プロセスグループの外へ出た孫が標準エラー出力を握って書き続けるときは、
// waitDelay の後に読むのをやめて返り、その後は知らせない。
func TestCheckoutStopsReadingEscapedChild(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("setsid"); err != nil {
		t.Skip("setsid が無い")
	}
	r, _ := historyRepo(t)
	// 孫は、口が閉じれば SIGPIPE で終わる。閉じなくても 60 秒で終わる。
	git := scriptGit(t, `setsid timeout 60 sh -c 'while :; do printf "Receiving objects:  25%% (640/2482)\r" >&2; sleep 0.01; done' &
sleep 0.1
kill -9 $$`)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var rec recorder
	opts := rec.options(CheckoutOptions{Git: git, Env: testEnv})
	record := opts.Progress
	opts.Progress = func(p Receiving) {
		record(p)
		if p.Percentage >= 0 {
			cancel()
		}
	}
	start := time.Now()
	if _, err := Checkout(ctx, newSource(t).dir, r.dir, "light", "", opts); !errors.Is(err, context.Canceled) {
		t.Fatalf("Checkout = %v, want context.Canceled", err)
	}
	// waitDelay より早く返ったら、孫が口を握っていない（試したい形になっていない）。
	if d := time.Since(start); d < waitDelay || d > 4*waitDelay {
		t.Errorf("返るまで %v かかった, want %v を少し超えるまで", d, waitDelay)
	}
	n := len(rec.progress)
	time.Sleep(100 * time.Millisecond)
	if len(rec.progress) != n {
		t.Errorf("Checkout が返った後に進み具合が届いた: %d 件から %d 件", n, len(rec.progress))
	}
}

// 参照の一覧の行だけを除き、失敗の理由の行と取得元の知らせは残す。
func TestGitRefLine(t *testing.T) {
	for line, want := range map[string]bool{
		"From https://github.com/tree-sitter/tree-sitter-bash":                                       true,
		"From /srv/git/with space":                                                                   true,
		" * branch            v0.25.1    -> FETCH_HEAD":                                              true,
		" * [new tag]         v1         -> v1":                                                      true,
		" * [new branch]      topic      -> origin/topic":                                            true,
		"   f1e1f31..233d324  main       -> origin/main":                                             true,
		" + f1e1f31...233d324 main       -> origin/main  (forced update)":                            true,
		" t [tag update]      n2         -> n2":                                                      true,
		" - [deleted]         (none)     -> origin/gone":                                             true,
		" = [up to date]      v1         -> v1":                                                      true,
		"   refs/remotes/origin/HEAD has become dangling after refs/remotes/origin/gone was deleted": true,
		"Auto packing the repository in background for optimum performance.":                         true,
		`See "git help gc" for manual housekeeping.`:                                                 true,
		" ! [rejected]        v1         -> v1  (would clobber existing tag)":                        false,
		" ! [new tag]         v1         -> v1  (unable to update local ref)":                        false,
		"error: fetching ref refs/tags/u7 failed: reference already exists":                          false,
		"error: cannot lock ref 'refs/tags/a -> b': Unable to create":                                false,
		"fatal: couldn't find remote ref main":                                                       false,
		"remote: From now on -> use the new URL":                                                     false,
		"warning: redirecting to https://host/new.git/":                                              false,
		"": false,
	} {
		if got := gitRefLine.MatchString(line); got != want {
			t.Errorf("gitRefLine.MatchString(%q) = %v, want %v", line, got, want)
		}
	}
}

// 全履歴で取得済みのソースを新しくするとき、git fetch が出す参照の一覧は、成功したときのログにも、失敗の誤りの文言にも入らない。
// 失敗の誤りには、git の理由の行だけが残る。
//
// req: FR-401
func TestCheckoutOmitsRefList(t *testing.T) {
	t.Parallel()
	r, c := historyRepo(t)
	s := newSource(t)
	ctx := context.Background()
	opts := CheckoutOptions{Env: testEnv}
	// 短縮したハッシュなので、全履歴を取得する。
	got, err := Checkout(ctx, s.dir, r.dir, c[0][:10], "", opts)
	s.want(got, err, c[0], "1", 4)

	for i := range 30 {
		r.git("tag", fmt.Sprintf("u%d", i))
	}
	var rec recorder
	got, err = Checkout(ctx, s.dir, r.dir, c[1][:10], "", rec.options(opts))
	s.want(got, err, c[1], "2", 4)
	if s.git("tag", "--list", "u7") != "u7" {
		t.Error("2 回目の取得でタグが増えない（試したい形になっていない）")
	}
	if n := rec.logged("->") + rec.logged("git: From"); n != 0 {
		t.Errorf("参照の一覧のログ = %d 行: %q", n, rec.lines)
	}

	for i := range 30 {
		r.git("tag", fmt.Sprintf("w%d", i))
	}
	if err = os.WriteFile(filepath.Join(s.dir, ".git", "refs", "tags", "w7.lock"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	rec = recorder{}
	_, err = Checkout(ctx, s.dir, r.dir, c[2][:10], "", rec.options(opts))
	if err == nil {
		t.Fatal("タグのロックが残っているのに誤りが無い")
	}
	_, detail, _ := strings.Cut(err.Error(), "\n")
	// git 2.56.1 は、更新できなかった参照を " ! [new tag] ..." の行でも出す（2.53.0 は出さない）。これは失敗の理由なので残す。
	inList := func(l string) bool {
		l = strings.TrimPrefix(l, "git: ")
		return strings.HasPrefix(l, "From ") || strings.Contains(l, "->") && !strings.HasPrefix(l, " ! ")
	}
	if !strings.Contains(detail, "refs/tags/w7") || slices.ContainsFunc(strings.Split(detail, "\n"), inList) {
		t.Errorf("誤り = %v, want 失敗の理由だけ", err)
	}
	if slices.ContainsFunc(rec.lines, inList) {
		t.Errorf("失敗したときのログ = %q, want 参照の一覧の無いもの", rec.lines)
	}
}

// writeGitCatalog は、git の翻訳のファイル（GNU gettext の .mo）を dir/ja/LC_MESSAGES/git.mo に書く。
// translations は、英語の文から訳への表である。
func writeGitCatalog(t *testing.T, dir string, translations map[string]string) {
	t.Helper()
	entries := maps.Clone(translations)
	entries[""] = "Content-Type: text/plain; charset=UTF-8\n"
	ids := slices.Sorted(maps.Keys(entries))
	// 見出し（7 語）、原文の表、訳の表（どちらも長さと位置の組）、文字列の順に並べる。文字列の後ろには NUL を置く。
	const header = 7 * 4
	n := uint32(len(ids)) //nolint:gosec // G115: テストが渡す数語の表
	words := []uint32{0x950412de, 0, n, header, header + 8*n, 0, header + 16*n}
	var text []byte
	table := func(get func(id string) string) {
		for _, id := range ids {
			v := get(id)
			words = append(words, uint32(len(v)), header+16*n+uint32(len(text))) //nolint:gosec // G115: 同上
			text = append(append(text, v...), 0)
		}
	}
	table(func(id string) string { return id })
	table(func(id string) string { return entries[id] })
	data, err := binary.Append(nil, binary.LittleEndian, words)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "ja", "LC_MESSAGES", "git.mo")
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, append(data, text...), 0o600); err != nil {
		t.Fatal(err)
	}
}

// 利用者の言語で git の出力が訳される環境でも、受信の進み具合を読み、参照の一覧を除く。
// 訳は、テストが作る小さい翻訳のファイルを、環境変数 GIT_TEXTDOMAINDIR で git に読ませて起こす。
//
// 次のどれかのときは、訳が効かず試せないので飛ばす。確かめるのは、LC_ALL を変えた本物の git fetch の出力に訳が出るかである。
//
//   - git が翻訳の機能なし（NO_GETTEXT）でビルドされている
//   - ロケール ja_JP.UTF-8 も en_US.UTF-8 も入っていない（C.UTF-8 だけでは、gettext は訳さない）。訳す言語は環境変数 LANGUAGE で選ぶので、どちらでもよい
//
// req: FR-401
func TestCheckoutReadsTranslatedGit(t *testing.T) {
	t.Parallel()
	r, c := historyRepo(t)
	catalog := t.TempDir()
	const receiving = "オブジェクトを受信中"
	writeGitCatalog(t, catalog, map[string]string{"Receiving objects": receiving, "From %.*s\n": "取得元 %.*s\n"})
	var env []string
	for _, locale := range []string{"ja_JP.UTF-8", "en_US.UTF-8"} {
		e := append(slices.Clone(testEnv), "GIT_TEXTDOMAINDIR="+catalog, "LC_ALL="+locale, "LANGUAGE=ja")
		cmd := exec.Command("git", "-c", "fetch.unpackLimit=1", "fetch", "--progress", "--depth", "1", "file://"+r.dir, "light") //nolint:gosec // G204: テストが組み立てた引数
		cmd.Dir = newRepo(t).dir
		cmd.Env = append(os.Environ(), e...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git fetch: %v\n%s", err, out)
		}
		if strings.Contains(string(out), receiving) {
			env = e
			break
		}
	}
	if env == nil {
		t.Skip("git の出力の翻訳が効かない環境である")
	}
	for _, version := range []string{"light", c[0][:10]} {
		var rec recorder
		if _, err := Checkout(context.Background(), newSource(t).dir, "file://"+r.dir, version, "", rec.options(CheckoutOptions{Env: env})); err != nil {
			t.Fatal(err)
		}
		if started, finished := rec.receives(); started != 1 || finished != 1 || rec.logged(receiving) != 0 || rec.logged("取得元 ") != 0 {
			t.Errorf("%s: 受信の始まり %d 回、終わり %d 回, want 1 回ずつ: %q", version, started, finished, rec.lines)
		}
	}
}

// reason は、複数の行の誤りを 1 行にし、長いものは残りの行の数だけを書く。
func TestReason(t *testing.T) {
	if got, want := reason(errors.New("git が失敗した:\na\nb")), "git が失敗した: a / b"; got != want {
		t.Errorf("reason = %q, want %q", got, want)
	}
	if got, want := reason(errors.New("1\n2\n3\n4\n5\n6\n7")), "1 / 2 / 3 / 4 / 5 / （ほか 2 行）"; got != want {
		t.Errorf("reason = %q, want %q", got, want)
	}
}
