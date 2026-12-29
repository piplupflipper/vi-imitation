package extmgr

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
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
//   - 取得元（リモートの origin）の設定が無ければ、足して続ける。足す操作では何も消えない。
//     :ext sync は、origin の URL をいつも設定の repo にそろえるので（update）、利用者がほかの名前に付け替えたリモートには触らない
//   - git のリポジトリとして読めないか、.git が無くてファイルがあれば、ソースに触らずに、直し方を書いた誤りを返す
//   - 取得元に届かないなど、git fetch が失敗したときは、その誤りを返す（#213）
//   - git を起動できない、シグナルで終わった、取り消された、のときは、その誤りを返す。リポジトリが壊れているとはみなさない
func (s *syncer) fetch(ctx context.Context, t *target) (string, error) {
	src := s.srcDir(t.spec.Name)
	exists, err := s.openExisting(ctx, src, t.spec.Repo)
	if err != nil {
		return "", err
	}
	if !exists {
		return src, s.clone(ctx, src, t.spec.Repo)
	}
	broken, err := s.update(ctx, src, t)
	if broken && exitedWithError(err) {
		return "", originError(src, err)
	}
	return src, err
}

// openExisting は、src に使えるソースがあることを返す。取得元の設定が無ければ足す。
// src が無いか、利用者のものが無い clone の跡なら（消して）、false を返す。どちらとも言えなければ、src に触らずに誤りを返す。
func (s *syncer) openExisting(ctx context.Context, src, repo string) (bool, error) {
	entries, err := os.ReadDir(src)
	if errors.Is(err, fs.ErrNotExist) {
		if _, lerr := os.Lstat(src); errors.Is(lerr, fs.ErrNotExist) {
			return false, nil
		}
	}
	if err != nil {
		return false, keepSourceError(src, "を読めない", err)
	}
	if len(entries) == 0 {
		// syscall.Rmdir と違い、os.Remove は symlink も消すので、ディレクトリのときだけに使う。空でなくなっていれば失敗する。
		if fi, lerr := os.Lstat(src); lerr != nil || !fi.IsDir() {
			return false, keepSourceError(src, "が、空のディレクトリへの symlink である", errors.Join(errSymlinkedSource, lerr))
		}
		return false, os.Remove(src)
	}
	if _, err = os.Stat(filepath.Join(src, ".git")); err != nil {
		return false, keepSourceError(src, "に .git が無いか、読めない", err)
	}

	_, urlErr := s.git(ctx, src, "remote", "get-url", "origin")
	if urlErr != nil && !exitedWithError(urlErr) {
		return false, urlErr
	}
	_, specErr := s.git(ctx, src, "config", "--get-all", "remote.origin.fetch")
	if specErr != nil && !exitedWithError(specErr) {
		return false, specErr
	}
	if urlErr == nil && specErr == nil {
		return true, nil
	}
	// git clone は、remote.origin.url、remote.origin.fetch の順に書いてから受信するので、途中で止まると、どちらかが無いことがある。
	if isCloneLeftover(src) {
		return false, os.RemoveAll(src)
	}
	if _, err = s.git(ctx, src, "rev-parse", "--git-dir"); err != nil {
		if !exitedWithError(err) {
			return false, err
		}
		return false, keepSourceError(src, "を git のリポジトリとして読めない", err)
	}
	// 間で止まっても次の Sync が続けられるように、URL を後に書く。URL の無い origin は、update が URL を書く。
	if specErr != nil {
		_, err = s.git(ctx, src, "config", "remote.origin.fetch", defaultFetchSpec)
	}
	if err == nil && urlErr != nil {
		_, err = s.git(ctx, src, "config", "remote.origin.url", repo)
	}
	if exitedWithError(err) {
		err = originError(src, err)
	}
	return err == nil, err
}

// exitedWithError は、err が、起動した git が自分で失敗を返して終わったことを表すかを返す。
// 起動できなかったとき、シグナルで終わったとき、取り消したときは false である。
func exitedWithError(err error) bool {
	exit, ok := errors.AsType[*exec.ExitError](err)
	return ok && exit.ExitCode() > 0
}

// keepSourceError は、ソース src を使えず、利用者のものがあるかもしれないので残したことを表す誤りを返す。why は src に続ける文である。
func keepSourceError(src, why string, err error) error {
	return fmt.Errorf("ソース %s %s。残すものがあれば別の場所へ移し、このディレクトリを消してから :ext sync をやり直すと取得し直す\n%w", src, why, err)
}

// originError は、ソース src の取得元（origin）を設定の repo にできなかったことを表す誤りを返す。
func originError(src string, err error) error {
	if hinted := lockFileHint(src, err, "config.lock"); hinted != err { //nolint:errorlint // 同じ値が返ったかを見る
		return hinted
	}
	return fmt.Errorf("ソース %s の取得元 origin を設定できない。このディレクトリで git remote remove origin を実行してから :ext sync をやり直すと、設定し直す\n%w", src, err)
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
