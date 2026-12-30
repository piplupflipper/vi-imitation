package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// writeScript は、dir/rel に、本文 body の sh のスクリプトを実行できるファイルとして書き、そのパスを返す。
func writeScript(t *testing.T, dir, rel, body string) string {
	t.Helper()
	p := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil { //nolint:gosec // テストの整形ツールは実行できるファイルにする
		t.Fatal(err)
	}
	return p
}

// 実行ファイルの名前は、ファイルのディレクトリから上へ、各ディレクトリの node_modules/.bin と .venv/bin を探し、無ければ PATH から探す。
// 近いディレクトリの依存を先に使い、実行できないファイルは飛ばす。絶対パスと ~/ で始まるパスは、そのまま使う。
//
// req: FR-175
func TestFindCommand(t *testing.T) {
	root := t.TempDir()
	pathDir := filepath.Join(root, "bin")
	t.Setenv("PATH", pathDir)
	t.Setenv("HOME", root)
	inPath := writeScript(t, root, "bin/fmt", "cat")
	top := writeScript(t, root, "proj/node_modules/.bin/fmt", "cat")
	venv := writeScript(t, root, "proj/pkg/.venv/bin/fmt", "cat")
	// 実行できない（実行の権限の無い）ファイルは飛ばす。
	writeScript(t, root, "proj/pkg/sub/node_modules/.bin/fmt", "cat")
	if err := os.Chmod(filepath.Join(root, "proj/pkg/sub/node_modules/.bin/fmt"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "proj/pkg/sub/deep"), 0o700); err != nil {
		t.Fatal(err)
	}
	dirs := defaultLocalBinDirs

	for _, c := range []struct {
		name, command, dir string
		dirs               []string
		want               string
	}{
		{"近い .venv/bin", "fmt", filepath.Join(root, "proj/pkg/sub/deep"), dirs, venv},
		{"上の node_modules/.bin", "fmt", filepath.Join(root, "proj"), dirs, top},
		{"依存を探さない設定", "fmt", filepath.Join(root, "proj/pkg"), []string{}, inPath},
		{"プロジェクトの外", "fmt", root, dirs, inPath},
		{"ファイルの無いバッファ", "fmt", "", dirs, inPath},
		{"絶対パス", top, filepath.Join(root, "proj/pkg"), dirs, top},
		{"~/ で始まるパス", "~/bin/fmt", filepath.Join(root, "proj/pkg"), dirs, inPath},
	} {
		got, err := findCommand(c.command, c.dir, c.dirs)
		if err != nil || got != c.want {
			t.Errorf("%s: findCommand = %q, %v; want %q", c.name, got, err, c.want)
		}
	}
	for _, command := range []string{"nosuch", filepath.Join(root, "nosuch"), "~/nosuch"} {
		if _, err := findCommand(command, filepath.Join(root, "proj"), dirs); !errors.Is(err, errNotFound) {
			t.Errorf("findCommand(%q) = %v, want errNotFound", command, err)
		}
	}
}

// プロジェクトの依存は、Git の根（.git のディレクトリか、worktree の .git のファイルのあるディレクトリ）より上へは探さない。
// 有効にした Python の仮想環境（VIRTUAL_ENV）の bin は、プロジェクトの依存の後、PATH の前に探す（PR #341 の再レビューの推奨 2）。
// まだ無いディレクトリのファイルでも、上の在るディレクトリの依存を探す。
//
// req: FR-175
func TestFindCommandGitRootAndVirtualEnv(t *testing.T) {
	root := t.TempDir()
	t.Setenv("PATH", filepath.Join(root, "bin"))
	t.Setenv("VIRTUAL_ENV", "")
	writeScript(t, root, "outer/node_modules/.bin/above", "cat")
	inRepo := writeScript(t, root, "outer/repo/node_modules/.bin/inrepo", "cat")
	// worktree の形の .git のファイル。
	writeScript(t, root, "outer/repo/.git", "")
	writeScript(t, root, "outer/dirrepo/.git/HEAD", "")
	writeScript(t, root, "outer/node_modules/.bin/above2", "cat")
	src := filepath.Join(root, "outer/repo/src/not/yet")

	if got, err := findCommand("inrepo", src, defaultLocalBinDirs); err != nil || got != inRepo {
		t.Errorf("Git の根の依存: %q, %v; want %q", got, err, inRepo)
	}
	for _, dir := range []string{src, filepath.Join(root, "outer/dirrepo/a")} {
		if got, err := findCommand("above", dir, defaultLocalBinDirs); !errors.Is(err, errNotFound) {
			t.Errorf("%s から Git の根の上の依存: %q, %v; want errNotFound", dir, got, err)
		}
	}
	// Git の作業ツリーの外では、ファイルシステムの根までたどる。
	if got, err := findCommand("above2", filepath.Join(root, "outer/plain/a"), defaultLocalBinDirs); err != nil || got != filepath.Join(root, "outer/node_modules/.bin/above2") {
		t.Errorf("Git の作業ツリーの外: %q, %v", got, err)
	}

	// プロジェクトの中の依存は、仮想環境にも同じ名前があっても先に使う。
	writeScript(t, root, "env/bin/inrepo", "cat")
	venv := writeScript(t, root, "env/bin/onlyvenv", "cat")
	writeScript(t, root, "bin/onlyvenv", "cat")
	t.Setenv("VIRTUAL_ENV", filepath.Join(root, "env"))
	if got, err := findCommand("inrepo", src, defaultLocalBinDirs); err != nil || got != inRepo {
		t.Errorf("プロジェクトの依存と VIRTUAL_ENV: %q, %v; want %q", got, err, inRepo)
	}
	// プロジェクトに無ければ、PATH より先に仮想環境のものを使う。
	if got, err := findCommand("onlyvenv", src, defaultLocalBinDirs); err != nil || got != venv {
		t.Errorf("VIRTUAL_ENV: %q, %v; want %q", got, err, venv)
	}
	t.Setenv("VIRTUAL_ENV", "env")
	if got, err := findCommand("onlyvenv", src, defaultLocalBinDirs); err != nil || got != filepath.Join(root, "bin/onlyvenv") {
		t.Errorf("相対パスの VIRTUAL_ENV は使わない: %q, %v", got, err)
	}
}

// 他の利用者が書けるディレクトリ（/tmp のような 1777）と、それより上の依存は、整形に使わず、VIRTUAL_ENV と PATH へ進む（#986）。
// その下の、そうでないディレクトリ（/tmp/proj）の依存は使う。
//
// req: FR-175
func TestFindCommandWorldWritable(t *testing.T) {
	root := t.TempDir()
	t.Setenv("PATH", filepath.Join(root, "bin")+":/usr/bin:/bin")
	t.Setenv("VIRTUAL_ENV", "")
	chmod := func(rel string, mode os.FileMode) {
		t.Helper()
		if err := os.Chmod(filepath.Join(root, rel), mode); err != nil {
			t.Fatal(err)
		}
	}
	writeScript(t, root, "outer/node_modules/.bin/above", "echo planted")
	writeScript(t, root, "outer/shared/node_modules/.bin/planted", "echo planted")
	writeScript(t, root, "outer/shared/.venv/bin/planted", "echo planted")
	writeScript(t, root, "outer/shared/.venv/bin/both", "echo planted")
	writeScript(t, root, "outer/shared/mine/a.py", "")
	projVenv := writeScript(t, root, "outer/shared/proj/.venv/bin/both", "cat")
	projNode := writeScript(t, root, "outer/shared/proj/node_modules/.bin/node", "cat")
	writeScript(t, root, "outer/shared/proj/src/a.py", "")
	// Git の作業ツリーの中にある、他の利用者が書けるディレクトリ。
	writeScript(t, root, "repo/.git/HEAD", "")
	writeScript(t, root, "repo/node_modules/.bin/planted", "echo planted")
	writeScript(t, root, "repo/open/sub/a.py", "")
	if err := os.Symlink(filepath.Join(root, "outer/shared"), filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	chmod("outer/shared", 0o777|os.ModeSticky)
	chmod("repo/open", 0o777)
	// グループだけが書けるディレクトリでは止めない。
	chmod("outer/shared/proj", 0o775)

	// not/yet は、まだ無いディレクトリである。
	for _, dir := range []string{"outer/shared", "outer/shared/mine", "outer/shared/not/yet", "link", "repo/open", "repo/open/sub"} {
		for _, command := range []string{"planted", "above"} {
			if got, err := findCommand(command, filepath.Join(root, dir), defaultLocalBinDirs); !errors.Is(err, errNotFound) {
				t.Errorf("%s からの %s = %q, %v; want errNotFound", dir, command, got, err)
			}
		}
	}
	for _, dir := range []string{"outer/shared/proj", "outer/shared/proj/src", "outer/shared/proj/not/yet"} {
		if got, err := findCommand("both", filepath.Join(root, dir), defaultLocalBinDirs); err != nil || got != projVenv {
			t.Errorf("%s からの both = %q, %v; want %q", dir, got, err, projVenv)
		}
		if got, err := findCommand("node", filepath.Join(root, dir), defaultLocalBinDirs); err != nil || got != projNode {
			t.Errorf("%s からの node = %q, %v; want %q", dir, got, err, projNode)
		}
	}

	// 止めた後は、PATH、有効にした仮想環境のものを使う。
	cfg, err := parseSettings(nil)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "outer/shared/a.py")
	writeScript(t, root, "bin/planted", "echo path")
	run := func(want string) {
		t.Helper()
		out, err := runFormatter(context.Background(), cfg, formatterConfig{Name: "planted", Command: "planted"}, path, "x\n")
		if err != nil || out != want {
			t.Errorf("runFormatter = %q, %v; want %q", out, err, want)
		}
	}
	run("path\n")
	writeScript(t, root, "env/bin/planted", "echo venv")
	t.Setenv("VIRTUAL_ENV", filepath.Join(root, "env"))
	run("venv\n")
}

// 整形ツールが見つからないときの知らせは、他の利用者が書けるディレクトリで探索を止めたときだけ、そのディレクトリを入れる（#986）。
// ファイルのディレクトリで止めたときは、依存をどこも探していないので、探した場所に localBinDirs を並べない。
// 途中で止めずに見つからなかったときは、止めたことを書かない。
// command がパスなら、調べたのはそのパスだけなので、探した場所も、止めたことも書かない。
//
// req: FR-175
func TestNotFoundMessage(t *testing.T) {
	root := t.TempDir()
	t.Setenv("PATH", filepath.Join(root, "bin"))
	t.Setenv("VIRTUAL_ENV", "")
	shared := filepath.Join(root, "shared")
	writeScript(t, root, "shared/node_modules/.bin/x", "cat")
	writeScript(t, root, "shared/mine/a.py", "")
	writeScript(t, root, "shared/repo/.git/HEAD", "")
	if err := os.Chmod(shared, 0o777|os.ModeSticky); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", root)
	noExec := writeScript(t, root, "opt/noexec", "cat")
	if err := os.Chmod(noExec, 0o600); err != nil {
		t.Fatal(err)
	}
	nosuch := filepath.Join(root, "opt/nosuch")
	const (
		head = "整形ツール x が見つからない（"
		all  = "node_modules/.bin、.venv/bin、PATH を探した）"
		path = "PATH を探した）"
	)
	stopped := "探索を止めた場所: " + shared
	note := stopped + "。他の利用者が書けるので、そこと、それより上の依存は探していない。"
	for _, tc := range []struct {
		name, command, path string
		dirs                []string
		want                string
	}{
		{"ファイルのディレクトリで止めた", "x", "shared/a.py", defaultLocalBinDirs, head + note + path},
		{"上のディレクトリで止めた", "x", "shared/mine/a.py", defaultLocalBinDirs, head + note + all},
		{"まだ無いディレクトリから上で止めた", "x", "shared/not/yet/a.py", defaultLocalBinDirs, head + note + all},
		{"止める前に Git の根に着いた", "x", "shared/repo/a.py", defaultLocalBinDirs, head + all},
		{"依存を探さない設定", "x", "shared/a.py", []string{}, head + path},
		{"ファイルの無いバッファ", "x", "", defaultLocalBinDirs, head + path},
		{"無い絶対パス", nosuch, "shared/repo/a.py", defaultLocalBinDirs, head + nosuch + " が無いか、実行できない）"},
		{"実行できない絶対パス", noExec, "shared/repo/a.py", defaultLocalBinDirs, head + noExec + " が無いか、実行できない）"},
		{"無い ~/ のパス", "~/opt/nosuch", "shared/repo/a.py", defaultLocalBinDirs, head + "~/opt/nosuch が無いか、実行できない）"},
		{"他の利用者が書けるディレクトリのファイルと絶対パス", nosuch, "shared/a.py", defaultLocalBinDirs, head + nosuch + " が無いか、実行できない）"},
	} {
		cfg, err := parseSettings(nil)
		if err != nil {
			t.Fatal(err)
		}
		cfg.localBinDirs = tc.dirs
		file := tc.path
		if file != "" {
			file = filepath.Join(root, file)
		}
		_, err = runFormatter(context.Background(), cfg, formatterConfig{Name: "x", Command: tc.command}, file, "a\n")
		var fe *formatError
		if !errors.As(err, &fe) || fe.Error() != tc.want {
			t.Errorf("%s: %v, want %q", tc.name, err, tc.want)
		}
	}

	// メッセージの行は画面の幅で切れる。幅 80 で、長めの名前（clang-format）でも、止めた場所のパスの始めの 20 桁が残る。
	msg := notFoundMessage(formatterConfig{Name: "clang-format", Command: "clang-format"}, "", nil, &stoppedError{dir: shared}).Error()
	before, _, ok := strings.Cut(msg, shared)
	width := 0
	for _, r := range before {
		width++
		if r > 0x7f { // この文の ASCII でない文字は、どれも 2 桁である
			width++
		}
	}
	if !ok || width > 60 {
		t.Errorf("止めた場所が %d 桁目から始まる（%q）, want 60 桁以内", width, msg)
	}
}

// existingDir は、無いディレクトリなら在る一番近い上のディレクトリを返す。
func TestExistingDir(t *testing.T) {
	root := t.TempDir()
	if got := existingDir(filepath.Join(root, "a", "b")); got != root {
		t.Errorf("existingDir = %q, want %q", got, root)
	}
	if got := existingDir(root); got != root {
		t.Errorf("existingDir(在る) = %q, want %q", got, root)
	}
}

// findUp は、根に着くまで上へたどり、各ディレクトリで rels を列の順に試す。stop が true を返したディレクトリより上へはたどらない。
func TestFindUp(t *testing.T) {
	root := t.TempDir()
	for _, rel := range []string{"a/b.json", "a/x/c.json", "a/x/b.json"} {
		writeScript(t, root, rel, "")
	}
	exists := func(p string) bool { _, err := os.Stat(p); return err == nil }
	for _, c := range []struct {
		dir  string
		rels []string
		want string
	}{
		{"a/x/y", []string{"b.json", "c.json"}, "a/x/b.json"},
		{"a/x/y", []string{"c.json", "b.json"}, "a/x/c.json"},
		{"a", []string{"c.json", "b.json"}, "a/b.json"},
	} {
		got, ok := findUp(filepath.Join(root, c.dir), c.rels, exists, nil, nil)
		if !ok || got != filepath.Join(root, c.want) {
			t.Errorf("findUp(%s, %v) = %q, %v; want %s", c.dir, c.rels, got, ok, c.want)
		}
	}
	if got, ok := findUp(filepath.Join(root, "a"), []string{"nosuch.json"}, exists, nil, nil); ok {
		t.Errorf("findUp = %q, want 見つからない", got)
	}
	// a/x で止めると、a の b.json には届かない。止めたディレクトリそのものは調べる。
	stopX := func(d string) bool { return d == filepath.Join(root, "a", "x") }
	if got, ok := findUp(filepath.Join(root, "a/x/y"), []string{"c.json"}, exists, nil, stopX); !ok || got != filepath.Join(root, "a/x/c.json") {
		t.Errorf("止めたディレクトリの c.json = %q, %v", got, ok)
	}
	if got, ok := findUp(filepath.Join(root, "a/x/y"), []string{"b.json"}, exists, nil, stopX); !ok || got != filepath.Join(root, "a/x/b.json") {
		t.Errorf("止めたディレクトリの b.json = %q, %v", got, ok)
	}
	writeScript(t, root, "a/top.json", "")
	if got, ok := findUp(filepath.Join(root, "a/x/y"), []string{"top.json"}, exists, nil, stopX); ok {
		t.Errorf("止めたディレクトリの上の top.json = %q, want 見つからない", got)
	}
	if _, ok := findUp(filepath.Join(root, "a/x/y"), []string{"top.json"}, exists, nil, nil); !ok {
		t.Error("止めなければ上の top.json に届く")
	}
}

// 整形ツールには中身を標準入力で渡し、標準出力を結果にする。引数の {path} はファイルの絶対パスに置き換え、
// 作業ディレクトリはファイルのディレクトリにする。
// 失敗（見つからない、終了コードが 0 でない、時間の上限を超えた、空の出力、正しくない UTF-8）は、利用者へ知らせる 1 行の誤りにし、
// 終了コードと標準エラー出力の要旨（色の制御シーケンスを除く）を含める。
//
// req: FR-175
func TestRunFormatter(t *testing.T) {
	root := t.TempDir()
	// スクリプトが使う tr、cat、sleep は、システムの PATH から探す。
	t.Setenv("PATH", filepath.Join(root, "bin")+":/usr/bin:/bin")
	// 一時ディレクトリの上の /tmp まで依存の探索がたどって止まり、見つからないときの知らせが変わることの無いよう、Git の根にする。
	writeScript(t, root, ".git/HEAD", "")
	writeScript(t, root, "bin/upper", `tr a-z A-Z; echo "$1|$(pwd)" >&2`)
	writeScript(t, root, "bin/args", `printf '%s\n' "$@"; pwd`)
	writeScript(t, root, "bin/fail", `printf '\n\033[31merror\033[0m: line 3: unexpected token\nmore\n' >&2; exit 3`)
	// 自分では終わらない整形ツール。走り始めたら、作業ディレクトリに started を作る。
	writeScript(t, root, "bin/endless", `: >started; while :; do sleep 60; done`)
	writeScript(t, root, "bin/empty", `cat >/dev/null`)
	writeScript(t, root, "bin/binary", `printf '\377\n'`)
	t.Setenv("VIRTUAL_ENV", "")
	cfg, err := parseSettings(nil)
	if err != nil {
		t.Fatal(err)
	}
	// 時間の上限を確かめる整形ツール（endless）のほかは、上限に頼らない。上限は、整形ツールが止まったときにテストを終わらせるためだけに使う。
	cfg.timeout = time.Minute
	short := *cfg
	short.timeout = 300 * time.Millisecond
	path := filepath.Join(root, "src", "a b.txt")
	if err = os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	out, err := runFormatter(ctx, cfg, formatterConfig{Name: "upper", Command: "upper"}, path, "abc\n")
	if err != nil || out != "ABC\n" {
		t.Errorf("upper = %q, %v", out, err)
	}
	out, err = runFormatter(ctx, cfg, formatterConfig{Name: "args", Command: "args", Args: []string{"--stdin-file-path={path}", "x"}}, path, "")
	if want := "--stdin-file-path=" + path + "\nx\n" + filepath.Dir(path) + "\n"; err != nil || out != want {
		t.Errorf("args = %q, %v; want %q", out, err, want)
	}
	// まだ無いディレクトリの新しいファイル（保存の流れは、親のディレクトリを作る前に整形を問い合わせる）では、
	// 在る一番近い上のディレクトリで走らせる（PR #341 のレビューの必須 2）。
	newPath := filepath.Join(root, "src", "new", "deeper", "n.txt")
	out, err = runFormatter(ctx, cfg, formatterConfig{Name: "args", Command: "args", Args: []string{"{path}"}}, newPath, "")
	if want := newPath + "\n" + filepath.Dir(path) + "\n"; err != nil || out != want {
		t.Errorf("無いディレクトリの args = %q, %v; want %q", out, err, want)
	}

	for _, c := range []struct {
		name string
		cfg  *config
		f    formatterConfig
		path string
		want string
	}{
		{"見つからない", cfg, formatterConfig{Name: "nosuch", Command: "nosuch"}, path, "整形ツール nosuch が見つからない（node_modules/.bin、.venv/bin、PATH を探した）"},
		{"失敗", cfg, formatterConfig{Name: "fail", Command: "fail"}, path, "整形ツール fail が失敗した（終了コード 3）: error: line 3: unexpected token"},
		{"時間の上限", &short, formatterConfig{Name: "endless", Command: "endless"}, path, "整形ツール endless が 300ms で終わらなかった"},
		{"空の出力", cfg, formatterConfig{Name: "empty", Command: "empty"}, path, "整形ツール empty が空の出力を返したので、適用しなかった"},
		{"正しくない UTF-8", cfg, formatterConfig{Name: "binary", Command: "binary"}, path, "整形ツール binary が正しくない UTF-8 を出力したので、適用しなかった"},
		{"パスの要る整形ツール", cfg, formatterConfig{Name: "args", Command: "args", Args: []string{"{path}"}}, "", "整形ツール args は引数にファイルのパスが要るので、ファイルの無いバッファを整形できない"},
	} {
		_, err := runFormatter(ctx, c.cfg, c.f, c.path, "abc\n")
		var fe *formatError
		if !errors.As(err, &fe) || fe.Error() != c.want {
			t.Errorf("%s: %v, want %q", c.name, err, c.want)
		}
	}

	// 空の入力に空の出力を返すのは、失敗にしない。
	if out, err := runFormatter(ctx, cfg, formatterConfig{Name: "empty", Command: "empty"}, path, ""); err != nil || out != "" {
		t.Errorf("空の入力の empty = %q, %v", out, err)
	}

	// 本体が取り消したら（$/cancel）、整形ツールを止めて ctx の誤りを返す。取り消すのは、整形ツールが走り始めてからである。
	canceledPath := filepath.Join(root, "canceled", "a.txt")
	if err := os.MkdirAll(filepath.Dir(canceledPath), 0o700); err != nil {
		t.Fatal(err)
	}
	cctx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := runFormatter(cctx, cfg, formatterConfig{Name: "endless", Command: "endless"}, canceledPath, "")
		done <- err
	}()
	for started := filepath.Join(filepath.Dir(canceledPath), "started"); ; {
		if _, err := os.Stat(started); err == nil {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("取り消す前に endless が終わった: %v", err)
		case <-time.After(5 * time.Millisecond):
		}
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Errorf("取り消した endless: %v, want context.Canceled", err)
	}
}

// 整形ツールを起動する前に、本体が取り消したか（$/cancel）、時間の上限を超えたときも、起動した後と同じ誤りを返し、整形ツールを起動しない。
// 起動できないという知らせにすると、マクロとドットリピートの再生の gq を <C-c> で取り消した利用者に、整形ツールの不具合のように見える（#1184）。
// 起動できない整形ツールは、起動できないと知らせる。
//
// req: FR-175
func TestRunFormatterStoppedBeforeStart(t *testing.T) {
	root := t.TempDir()
	t.Setenv("PATH", "/usr/bin:/bin")
	ran := filepath.Join(root, "ran")
	touch := formatterConfig{Name: "touch", Command: writeScript(t, root, "bin/touch", `: >"`+ran+`"`)}
	cfg, err := parseSettings(nil)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "a.txt")

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := runFormatter(ctx, cfg, touch, path, "x\n"); !errors.Is(err, context.Canceled) {
		t.Errorf("起動の前の取り消し: %v, want context.Canceled", err)
	}

	expired := *cfg
	expired.timeout = 0
	var fe *formatError
	if _, err := runFormatter(context.Background(), &expired, touch, path, "x\n"); !errors.As(err, &fe) || fe.Error() != "整形ツール touch が 0s で終わらなかった" {
		t.Errorf("起動の前の時間の上限: %v, want 時間の上限の誤り", err)
	}
	if _, err := os.Stat(ran); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("整形ツールを起動した（%v）", err)
	}

	// 1 行目に書いた解釈のプログラムが無いスクリプト。
	bad := filepath.Join(root, "bin", "bad")
	if err := os.WriteFile(bad, []byte("#!"+filepath.Join(root, "nosuch")+"\n"), 0o700); err != nil { //nolint:gosec // テストの整形ツールは実行できるファイルにする
		t.Fatal(err)
	}
	if _, err := runFormatter(context.Background(), cfg, formatterConfig{Name: "bad", Command: bad}, path, "x\n"); !errors.As(err, &fe) || !strings.HasPrefix(fe.Error(), "整形ツール bad を起動できない: ") {
		t.Errorf("起動できない整形ツール: %v, want 起動できない誤り", err)
	}
}

// 知らせに含める標準エラー出力の要旨は、error を含む最初の行か、無ければ最初の空でない行で、長ければ切る。
func TestGist(t *testing.T) {
	if got := gist("\n  \n\x1b[1;31m✖\x1b[0m bad\nnext"); got != "✖ bad" {
		t.Errorf("gist = %q", got)
	}
	// biome 2.4.15 の構文の誤り（見出しの行の後に理由の行）。
	biome := "format ━━━━━━━━━━━━━━━━━━━━\n\n  × Code formatting aborted due to parsing errors. To format code with errors, enable the 'formatter.formatWithErrors' option.\n  \n"
	if got := gist(biome); !strings.HasPrefix(got, "× Code formatting aborted due to parsing errors.") {
		t.Errorf("biome の gist = %q", got)
	}
	if got := gist(strings.Repeat("あ", maxGist+5)); got != strings.Repeat("あ", maxGist)+"…" {
		t.Errorf("長い行の gist = %q", got)
	}
	if got := gist(""); got != "" {
		t.Errorf("空の gist = %q", got)
	}
}
