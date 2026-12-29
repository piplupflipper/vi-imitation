package extmgr

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// clonePrefix は、clone の途中のディレクトリの名前の、拡張機能の名前の前に付ける部分である。
// 拡張機能の名前は英数字で始まる（validName）ので、ソースのディレクトリと重ならない。
const clonePrefix = ".clone-"

// defaultFetchSpec は、git clone が remote.origin.fetch に書く値である。
const defaultFetchSpec = "+refs/heads/*:refs/remotes/origin/*"

// fetch は、取得元を WorkDir の src/<名前> に git clone するか、既にあれば git fetch する。取得したディレクトリを返す。
// ロックファイルの記録を使うときは、記録したコミットが既にあれば取得しない。
//
// 既にあるソースには、利用者が作ったブランチ、コミット、変更がありうるので、入れ替えない（#718、#1061）。
// 消して clone し直すのは、利用者のものが無いと確かめられたとき（isCloneLeftover）だけである。ほかは、次のとおりにする。
//
//   - 取得元（リモートの origin）の設定が無いか欠けていれば、足して続ける。足す操作では何も消えない。
//     origin の URL は、いつも設定の repo にそろえる。利用者がほかの名前に付け替えたリモートには触らない
//   - ソースを読めなければ、触らずに誤りを返す。ソースを消す案内を書くのは、ソース自体が読めないと確かめられたときだけである（sourceUnreadable）
//   - git fetch など、ほかの git が失敗したときは、git の誤りを 1 行目に書いた誤りを返す（gitError）。原因は推測しない
//   - git を起動できない、シグナルで終わった、取り消された、のときは、その誤りを返す。リポジトリが壊れているとはみなさない
//
// 誤りを返すときも、origin の設定は変わっていることがある。
func (s *syncer) fetch(ctx context.Context, t *target) (string, error) {
	src := s.srcDir(t.spec.Name)
	exists, err := s.openExisting(ctx, src)
	if err != nil {
		return "", err
	}
	if exists {
		exists, err = s.setOrigin(ctx, src, t.spec.Repo)
		if err != nil {
			return "", gitError(src, err)
		}
	}
	if !exists {
		return src, s.clone(ctx, src, t.spec.Repo)
	}
	if t.pinned && s.hasCommit(ctx, src, t.commit) {
		return src, nil
	}
	return src, gitError(src, s.receive(ctx, src, []string{"fetch"}, "--tags", "--force", "--prune", "origin"))
}

// openExisting は、src が git のリポジトリとして読めることを返す。
// src が無いか、利用者のものが無い clone の跡なら（消して）、false を返す。どれとも言えなければ、src に触らずに誤りを返す。
func (s *syncer) openExisting(ctx context.Context, src string) (bool, error) {
	entries, err := os.ReadDir(src)
	if err != nil {
		fi, lerr := os.Lstat(src)
		switch {
		case errors.Is(lerr, fs.ErrNotExist):
			return false, nil
		case lerr == nil && fi.Mode()&fs.ModeSymlink != 0 && errors.Is(err, fs.ErrNotExist):
			return false, unusableSourceError(src, "は symlink で、その先が無い", err)
		case lerr == nil && fi.Mode()&fs.ModeSymlink == 0 && !fi.IsDir():
			return false, unusableSourceError(src, "がディレクトリでない", err)
		}
		return false, unusableSourceError(src, "を読めない", err)
	}
	if len(entries) == 0 {
		// os.Remove は symlink も消すので、ディレクトリのときだけに使う。空でなくなっていれば失敗する。
		if fi, lerr := os.Lstat(src); lerr != nil || !fi.IsDir() {
			return false, unusableSourceError(src, "は symlink で、その先が空である", errors.Join(errSymlinkedSource, lerr))
		}
		return false, os.Remove(src)
	}
	if _, err = os.Stat(filepath.Join(src, ".git")); err != nil {
		return false, unusableSourceError(src, "に .git が無いか、読めない", err)
	}
	_, err = s.git(ctx, src, "rev-parse", "--git-dir")
	switch {
	case err == nil:
		return true, nil
	case !exitedWithError(err):
		return false, err
	case isCloneLeftover(src):
		return false, os.RemoveAll(src)
	case s.sourceUnreadable(ctx, src):
		return false, unusableSourceError(src, "を git のリポジトリとして読めない（"+gitReason(err)+"）", err)
	}
	return false, gitError(src, err)
}

// setOrigin は、src のリモート origin の設定のうち、足りないものを足し、URL を repo にする。
// clone の跡で、足りないものがあれば、src を消して false を返す。
//
// 足りないかどうかは、src の設定だけで決める（localConfig）。
// 利用者の全体の設定に remote.origin.fetch があると、git clone が書く行が src に無いことに気づけないためである。
// 間で止まっても次の Sync が続けられるように、URL を後に書く。
func (s *syncer) setOrigin(ctx context.Context, src, repo string) (bool, error) {
	urls, err := s.localConfig(ctx, src, "remote.origin.url")
	if err != nil {
		return false, err
	}
	specs, err := s.localConfig(ctx, src, "remote.origin.fetch")
	if err != nil {
		return false, err
	}
	// git clone は、remote.origin.url、remote.origin.fetch の順に書いてから受信するので、途中で止まると、どちらかが無いことがある。
	if (len(urls) == 0 || len(specs) == 0) && isCloneLeftover(src) {
		return false, os.RemoveAll(src)
	}
	if len(specs) == 0 {
		if _, err = s.git(ctx, src, "config", "--local", "remote.origin.fetch", defaultFetchSpec); err != nil {
			return false, err
		}
	}
	// git が取得に使うのは、src の外の設定も含めて、初めの URL である。
	used, err := s.configValues(ctx, src, "remote.origin.url")
	if err != nil || (len(used) > 0 && used[0] == repo) {
		return err == nil, err
	}
	if len(urls) <= 1 {
		if _, err = s.git(ctx, src, "config", "--local", "remote.origin.url", repo); err != nil {
			return false, err
		}
		if used, err = s.configValues(ctx, src, "remote.origin.url"); err != nil {
			return false, err
		}
	}
	// 利用者が並べた複数の URL と、src の外か include の URL は、書き換えずに残す。
	if len(used) == 0 || used[0] != repo {
		return false, fmt.Errorf("ソース %s で git が使う origin の URL が、設定の repo にならない。このディレクトリで "+
			"git config --show-origin --get-all remote.origin.url を実行し、出た URL のうち設定の repo でないものを消してから、:ext sync をやり直す", src)
	}
	return true, nil
}

// localConfig は、src のリポジトリの設定（worktree ごとの設定と、そこから読み込む設定を含む）にある key の値を返す。
func (s *syncer) localConfig(ctx context.Context, src, key string) ([]string, error) {
	// ファイルを選ぶと、git は既定では include を読まない。
	values, err := s.configValues(ctx, src, key, "--local", "--includes")
	if err != nil || len(values) > 0 {
		return values, err
	}
	worktree, err := s.configBool(ctx, src, "extensions.worktreeConfig", false)
	if err != nil || !worktree {
		return nil, err
	}
	return s.configValues(ctx, src, key, "--worktree", "--includes")
}

// configValues は、src で git config に flags を付けて読んだ key の値を、git が読む順に返す。無ければ空である。
func (s *syncer) configValues(ctx context.Context, src, key string, flags ...string) ([]string, error) {
	out, err := s.git(ctx, src, slices.Concat([]string{"config"}, flags, []string{"-z", "--get-all", key})...)
	if exit, ok := errors.AsType[*exec.ExitError](err); ok && exit.ExitCode() == 1 {
		return nil, nil // 設定が無い
	}
	if err != nil || out == "" {
		return nil, err
	}
	return strings.Split(strings.TrimSuffix(out, "\x00"), "\x00"), nil
}

// sourceUnreadable は、git が src をリポジトリとして読めない原因が、src 自体にあると確かめられたことを返す。
// 利用者の全体の設定の誤りなど、src の外に原因があれば、ソースを消しても直らないので、次の両方が成り立つときだけ true を返す。
//
//   - src の外で、git が新しいリポジトリを作れる
//   - src の外の設定を読ませなくても、src を読めない
func (s *syncer) sourceUnreadable(ctx context.Context, src string) bool {
	root := filepath.Join(s.opts.WorkDir, "tmp")
	if err := os.MkdirAll(root, 0o750); err != nil {
		return false
	}
	probe, err := os.MkdirTemp(root, "probe-")
	if err != nil {
		return false
	}
	defer os.RemoveAll(probe) //nolint:errcheck // 残っても次の Sync の始めに消す
	if _, err = s.git(ctx, probe, "init", "--quiet"); err != nil {
		return false
	}
	// GIT_CONFIG_GLOBAL と GIT_CONFIG_SYSTEM を読まない git（2.32 より前）のために、設定を探すディレクトリも替える。
	env := []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_SYSTEM=" + os.DevNull, "GIT_CONFIG_GLOBAL=" + os.DevNull, "HOME=" + probe, "XDG_CONFIG_HOME=" + probe}
	return exitedWithError(s.runTo(ctx, src, env, io.Discard, &bytes.Buffer{}, s.opts.Git, "rev-parse", "--git-dir"))
}

// exitedWithError は、err が、起動した git が自分で失敗を返して終わったことを表すかを返す。
// 起動できなかったとき、シグナルで終わったとき、取り消したときは false である。
func exitedWithError(err error) bool {
	exit, ok := errors.AsType[*exec.ExitError](err)
	return ok && exit.ExitCode() > 0
}

// unusableSourceError は、ソース src 自体が使えず、利用者のものがあるかもしれないので残したことを表す誤りを返す。why は src に続ける文である。
// 設定の書き損じのように、直せばブランチやコミットを残せるものがあるので、直すことを先に書く。
func unusableSourceError(src, why string, err error) error {
	return fmt.Errorf("ソース %s %s。直すか、残すものを別の場所へ移してからソースを消して、:ext sync をやり直す（消すと取得し直す）\n%w", src, why, err)
}

// gitError は、ソース src で git が失敗したときの誤り err に、git の誤りと次にすることを 1 行目に足して返す。
// 原因は推測せず、git の文をそのまま出す。git が自分で失敗を返したのでなければ、err をそのまま返す。
func gitError(src string, err error) error {
	if !exitedWithError(err) {
		return err
	}
	return fmt.Errorf("ソース %s で git が失敗した（%s）。git の誤りを直してから、:ext sync をやり直す\n%w", src, gitReason(err), err)
}

// gitReason は、git の失敗 err（runTo）から、git の出力のうち、誤りを表す初めの行を返す。
// 誤りを表す行が無いか、訳されていて見分けられなければ、出力の初めの行を返す。出力が無ければ、終わり方を返す。
func gitReason(err error) string {
	head, output, ok := strings.Cut(err.Error(), ":\n")
	if !ok {
		return head
	}
	first, _, _ := strings.Cut(output, "\n")
	for line := range strings.Lines(output) {
		if strings.HasPrefix(line, "fatal: ") || strings.HasPrefix(line, "error: ") {
			return strings.TrimSpace(line)
		}
	}
	return first
}

// clone は、取得元 repo を src に git clone する。src は無いことを確かめてから呼ぶ。
// 隣の一時のディレクトリに clone し、終わってから名前を変えるので、途中で止まっても src に作りかけのソースは残らない。
// 残った一時のディレクトリは、次の Sync の始めに消す（removeStaleClones）。
func (s *syncer) clone(ctx context.Context, src, repo string) error {
	if err := os.MkdirAll(filepath.Dir(src), 0o750); err != nil {
		return err
	}
	tmp := filepath.Join(filepath.Dir(src), clonePrefix+filepath.Base(src))
	defer os.RemoveAll(tmp) //nolint:errcheck // 失敗したときの後始末。残っても次の Sync の始めに消す
	if err := s.receive(ctx, "", []string{"clone"}, "--no-checkout", "--", repo, tmp); err != nil {
		return err
	}
	// 確かめた後で src ができていれば、名前の変更は失敗し、src は残る。
	if err := os.Rename(tmp, src); err != nil {
		return fmt.Errorf("取得したソースを %s に置けない: %w", src, err)
	}
	return nil
}

// removeStaleClones は、前の Sync が clone の途中で止まって残した一時のディレクトリを消す。WorkDir のロックを持って呼ぶ。
func (s *syncer) removeStaleClones() error {
	dir := filepath.Join(s.opts.WorkDir, "src")
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), clonePrefix) {
			if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

// isCloneLeftover は、src が、途中で止まった git clone か git init の跡で、利用者のものが無いことを返す。
// 直接 src に clone していた版の跡から復帰するためにある。
//
// git が壊れたリポジトリを読めないことがあるので、ファイルだけを見て決める。.git だけがあり、
// .git の中が、git が何も受信していないときに作るファイルだけのときに true を返す。
// 作業ツリーのファイル、参照、受信したオブジェクト、インデックス、利用者が足したフックや設定が 1 つでもあれば、false を返す。
// 読めないものがあるときも false を返す。
func isCloneLeftover(src string) bool {
	if fi, err := os.Lstat(src); err != nil || !fi.IsDir() {
		return false
	}
	entries, err := os.ReadDir(src)
	if err != nil || len(entries) != 1 || entries[0].Name() != ".git" || !entries[0].IsDir() {
		return false
	}
	gitDir := filepath.Join(src, ".git")
	err = filepath.WalkDir(gitDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(gitDir, p)
		if err != nil {
			return err
		}
		if !d.Type().IsRegular() || !isTemplateFile(p, filepath.ToSlash(rel)) {
			return errNotLeftover
		}
		return nil
	})
	return err == nil
}

var (
	// errNotLeftover は、isCloneLeftover がたどるのをやめるための誤りである。
	errNotLeftover = errors.New("not a clone leftover")
	// errSymlinkedSource は、空のディレクトリへの symlink のソースを、消さずに残したことを表す。
	errSymlinkedSource = errors.New("source is a symlink to an empty directory")
)

// isTemplateFile は、.git からの相対パスが rel のファイル p が、git clone が受信の前に作るものかを返す。
func isTemplateFile(p, rel string) bool {
	switch {
	case rel == "HEAD", rel == "HEAD.lock", rel == "description":
		return true
	case rel == "config", rel == "config.lock":
		return onlyLines(p, cloneConfigLine)
	case rel == "info/exclude":
		return onlyLines(p, commentLine)
	case strings.HasPrefix(rel, "hooks/"):
		return strings.HasSuffix(rel, ".sample")
	case strings.HasPrefix(rel, "objects/"):
		// 受信の途中のオブジェクトである。
		return strings.HasPrefix(path.Base(rel), "tmp_")
	}
	return false
}

var (
	// commentLine は、空の行か注釈の行である。
	commentLine = regexp.MustCompile(`^\s*(#.*)?$`)
	// cloneConfigLine は、git clone が受信の前に .git/config に書く行である。
	cloneConfigLine = regexp.MustCompile(`^\s*(\[(core|extensions|remote "origin")\]|(repositoryformatversion|filemode|bare|logallrefupdates|ignorecase|precomposeunicode|symlinks|objectformat|refstorage|url|fetch)\s*=.*)?$`)
)

// onlyLines は、ファイル p のすべての行が re に一致することを返す。読めなければ false を返す。
func onlyLines(p string, re *regexp.Regexp) bool {
	data, err := os.ReadFile(p)
	if err != nil {
		return false
	}
	for line := range strings.Lines(string(data)) {
		if !re.MatchString(strings.TrimSuffix(line, "\n")) {
			return false
		}
	}
	return true
}
