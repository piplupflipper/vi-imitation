package extmgr

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// originRefsFileName は、取得元にあった参照の記録のファイルの名前である。ソースの .git の直下に置く（recordOriginRefs）。
const originRefsFileName = "vi-imitation-origin-refs"

// discardSource は、設定から外した拡張機能 name のソースを、利用者のものが無いと確かめられたときだけ消す（#1061）。
// repo は、ロックファイルに記録した取得元である。
// 消さずに残したか、消しきれなかったら、ソースの場所と理由を書いた誤りを返す。消したか、初めから無ければ nil を返す。
//
// ソースを残すのは、次のどれかがあるときである。
//
//   - 取得元にあると確かめられないコミットかタグを指す、参照か HEAD（discardCheck.refs）
//   - 作業ツリーかインデックスにあり、HEAD のコミットに無い中身（unsavedCheck）。入れ子の git リポジトリを含む
//   - 利用者が .git に足した設定、フック、git worktree など（discardCheck.gitDir、discardCheck.config）
//   - 読めないか、git が失敗したか、フィルターが終わらないために、上のどれかを確かめられないもの
//
// git のリポジトリでないものは、次のとおりにする。
//
//   - symlink は、リンクだけを消す。先のものは残るので、確かめない
//   - 空のディレクトリと、受信の前か途中で止まった git clone の跡（isCloneLeftover）は消す
//   - .git が無くて中身があるディレクトリと、ディレクトリでないものは残す
//   - .git がディレクトリでないもの（git worktree など）は残す。Sync は作らないので、利用者が置いたものである
//
// 取得元に問い合わせないので、「取得元にある」は、最後に取得したときのことである。
//
// 次の制限がある。
//
//   - reflog、ORIG_HEAD、FETCH_HEAD だけが指すコミットは、確かめない。git は、取得元の変更に Sync が追従したときと、
//     利用者がコミットを作り直したときにも、前のコミットを reflog に残すので、残すつもりのものかを区別できないためである
//   - 確かめてから消すまでの間に、ほかのプロセスが書いたものは守れない。間を短くするために、作業ツリーを最後に確かめる
func (s *syncer) discardSource(ctx context.Context, name, repo string) error {
	src := s.srcDir(name)
	fi, err := os.Lstat(src)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return keptSource(src, unverifiedText(err))
	case fi.Mode()&fs.ModeSymlink != 0:
		return notRemoved(src, os.Remove(src))
	case !fi.IsDir():
		return keptSource(src, "git のリポジトリでない")
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return keptSource(src, unverifiedText(err))
	}
	if len(entries) == 0 {
		// 確かめた後で空でなくなっていれば、os.Remove は失敗して残す。
		return notRemoved(src, os.Remove(src))
	}
	if isCloneLeftover(src) {
		return notRemoved(src, os.RemoveAll(src))
	}
	switch fi, err := os.Lstat(filepath.Join(src, ".git")); {
	case errors.Is(err, fs.ErrNotExist):
		return keptSource(src, "git のリポジトリでない")
	case err != nil:
		return keptSource(src, unverifiedText(err))
	case !fi.IsDir():
		return keptSource(src, ".git が別の場所のリポジトリを指している（git worktree など）")
	}
	d := discardCheck{s: s, src: src, repo: repo}
	if err := d.run(ctx); err != nil {
		d.unverified = append(d.unverified, gitReason(err))
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if reasons := d.reasons(); len(reasons) > 0 {
		return keptSource(src, reasons...)
	}
	return notRemoved(src, os.RemoveAll(src))
}

// keptSource は、ソース src を reasons の理由で残したことを表す誤りを返す。
func keptSource(src string, reasons ...string) error {
	return fmt.Errorf("ソースを %s に残した。%s。要らなければ、このディレクトリを手で消す", src, strings.Join(reasons, "。"))
}

// notRemoved は、ソース src を消す操作の誤り err を、消しきれなかったことを表す誤りにする。err が nil なら nil を返す。
func notRemoved(src string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("ソース %s を消しきれなかった: %w", src, err)
}

// unverifiedText は、確かめられなかった理由 err の文である。
func unverifiedText(err error) string {
	return "変更の有無を確かめられない: " + err.Error()
}

// discardCheck は、1 回の discardSource で見つけた、ソースを残す理由である。
type discardCheck struct {
	s         *syncer
	src, repo string
	// refNames は、取得元にあると確かめられないコミットかタグを指すものの名前である。
	refNames []string
	// contents は、コミットに無い中身のファイルの名前である。
	contents []string
	// settings は、利用者が .git に足した設定の名前と、ファイルの .git からの相対パスである。
	settings []string
	// unverified は、確かめられなかったものと、その理由である。
	unverified []string
}

// reasons は、ソースを残す理由の文を返す。無ければ空である。
func (d *discardCheck) reasons() []string {
	var out []string
	for _, r := range []struct {
		label string
		items []string
	}{
		{"取得元にあると確かめられないコミットかタグがある", d.refNames},
		{"コミットに無い中身がある", d.contents},
		{"取得と取り出しでは作らないものが .git にある", d.settings},
		{"変更の有無を確かめられない", d.unverified},
	} {
		if len(r.items) > 0 {
			out = append(out, r.label+": "+examples(r.items))
		}
	}
	return out
}

// run は、.git のファイル、設定、参照、作業ツリーの順に確かめる。git が失敗したら、残りを確かめずに誤りを返す。
func (d *discardCheck) run(ctx context.Context) error {
	// init.templateDir のフックや設定は、git clone がどのソースにも置く。利用者がこのソースに足したものと区別するために、
	// 同じ設定で作った新しいリポジトリと比べる。
	fresh, cleanup, err := d.s.freshRepo(ctx)
	if err != nil {
		return err
	}
	defer cleanup()
	if err = d.gitDir(filepath.Join(fresh, ".git")); err != nil {
		return err
	}
	stop, err := d.config(ctx, fresh)
	if err != nil || stop {
		return err
	}
	if err := d.refs(ctx); err != nil {
		return err
	}
	return d.worktree(ctx)
}

// gitManaged は、.git の直下にあり、git か本体が取得と取り出しとコミットで作るものである。
// 中身を別に確かめるもの（config、index、参照）と、利用者のものとして扱わないもの（reflog など。discardSource の doc）を含む。
var gitManaged = map[string]bool{
	"HEAD": true, "config": true, "index": true, "packed-refs": true, "refs": true, "reftable": true,
	"objects": true, "logs": true, "FETCH_HEAD": true, "ORIG_HEAD": true, "COMMIT_EDITMSG": true,
	"description": true, "gc.log": true, originRefsFileName: true,
}

// gitDir は、ソースの .git に、git と本体が作るもののほかに、ファイルがあるかを確かめる。freshDir は、新しいリポジトリの .git である。
// 知らないものは、利用者のものとして扱う。途中のリベース（rebase-merge）、git worktree（worktrees）、submodule のリポジトリ（modules）、
// 前の git が残したロックのファイルなどが、これに当たる。
func (d *discardCheck) gitDir(freshDir string) error {
	gitDir := filepath.Join(d.src, ".git")
	entries, err := os.ReadDir(gitDir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		top := e.Name()
		if gitManaged[top] {
			continue
		}
		// 新しいリポジトリにもあるディレクトリ（hooks、info など）は、ファイルごとに名前を出す。
		_, ferr := os.Lstat(filepath.Join(freshDir, top))
		err := filepath.WalkDir(filepath.Join(gitDir, top), func(p string, e fs.DirEntry, err error) error {
			if err != nil || e.IsDir() {
				return err
			}
			rel, err := filepath.Rel(gitDir, p)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			if e.Type().IsRegular() && (rel == "info/refs" || isTemplateFile(p, rel) || sameFile(p, filepath.Join(freshDir, rel))) {
				return nil
			}
			if ferr != nil && rel != top {
				d.settings = append(d.settings, fmt.Sprintf("%q", top+"/"))
				return fs.SkipAll
			}
			d.settings = append(d.settings, fmt.Sprintf("%q", rel))
			return nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// sameFile は、a と b がどちらも読めて、中身が同じことを返す。
func sameFile(a, b string) bool {
	da, err := os.ReadFile(a)
	if err != nil {
		return false
	}
	db, err := os.ReadFile(b)
	return err == nil && bytes.Equal(da, db)
}

// cloneConfigKey は、git clone と、利用者の全体の設定で動く git が、.git/config に書く設定の名前である。
// origin の設定は、値も確かめるので、ここに入れない。
var cloneConfigKey = regexp.MustCompile(`^(core\.(repositoryformatversion|filemode|bare|logallrefupdates|ignorecase|precomposeunicode|symlinks)|extensions\.(objectformat|refstorage)|branch\..*\.(remote|merge|rebase)|lfs\.repositoryformatversion)$`)

// blockingConfigKey は、git の動作を変えて、残りの確かめを誤らせるか、ネットワークに出させる設定の名前である。
//
//   - core.worktree: 作業ツリーが、ソースと別のディレクトリになる
//   - partial clone の設定: 欠けたオブジェクトを、読むときに取得する
var blockingConfigKey = regexp.MustCompile(`^(core\.worktree|extensions\.partialclone|remote\..*\.(promisor|partialclonefilter))$`)

// config は、ソースの設定に、git clone と本体が書くもののほかがあるかを確かめる。fresh は、新しいリポジトリである。
// 残りを確かめてはならない設定（blockingConfigKey）があれば、stop を true で返す。
//
// origin の URL が repo と違えば、利用者が変えたものとして扱う。リモートの追跡のブランチが、取得元のものでないことがあるためである。
func (d *discardCheck) config(ctx context.Context, fresh string) (stop bool, err error) {
	list := func(dir string) ([]string, error) {
		out, lerr := d.s.git(ctx, dir, "config", "--local", "--no-includes", "-z", "--list")
		return strings.Split(strings.TrimSuffix(out, "\x00"), "\x00"), lerr
	}
	template, err := list(fresh)
	if err != nil {
		return false, err
	}
	items, err := list(d.src)
	if err != nil {
		return false, err
	}
	allowed := slices.Concat(template, []string{"", "remote.origin.url\n" + d.repo, "remote.origin.fetch\n" + defaultFetchSpec})
	for _, item := range items {
		key, _, _ := strings.Cut(item, "\n")
		if slices.Contains(allowed, item) || cloneConfigKey.MatchString(key) {
			continue
		}
		// 値は、認証の情報を含みうるので出さない。
		if name := fmt.Sprintf("%q", key); !slices.Contains(d.settings, name) {
			d.settings = append(d.settings, name)
		}
		stop = stop || blockingConfigKey.MatchString(key)
	}
	return stop, nil
}

// refs は、すべての参照（ブランチ、タグ、stash など）と、ブランチを選んでいない HEAD が、取得元にあるものだけを指すかを確かめる。
//
// 取得元にあるとみなすのは、次のものと、そこから辿れるコミットである。
//
//   - リモートの追跡のブランチ（refs/remotes/origin/）
//   - 最後に取得したときに、取得元のブランチかタグが指していたもの（recordOriginRefs の記録）
//
// refs/tags/ には、取得したタグと利用者が作ったタグが混ざり、git の情報だけでは区別できないので、記録と比べる。
// 記録の無いソース（記録を書かない版が取得して、その後に取得していないもの）では、注釈付きのタグと、
// 取得元のブランチから辿れないタグを、区別できないものとして残す理由にする。
//
// git clone が作ったまま動いていないブランチは、取得元から辿れなくなっていても、利用者のものとして扱わない（untouchedClone）。
//
// Sync がブランチを選ばずに取り出したコミットは、ふつう上のどれかから辿れる。
// 取得元が履歴を書き換えて辿れなくなったコミットは、利用者がハッシュで指定した自分のコミットと区別できないので、残す理由にする。
func (d *discardCheck) refs(ctx context.Context) error {
	// 壊れた参照があると、git は警告を出して読み飛ばし、終了コード 0 を返す。見落とさないように、出力があれば失敗とみなす。
	var stdout, stderr bytes.Buffer
	err := d.s.runTo(ctx, d.src, nil, &stdout, &stderr, d.s.opts.Git, "--no-replace-objects", "for-each-ref", "--format=%(objectname) %(objecttype) %(refname)")
	if err != nil {
		return err
	}
	if msg := strings.TrimSpace(stderr.String()); msg != "" {
		return errors.New(msg)
	}
	origin := originRefs(d.src)
	var input strings.Builder
	type tip struct{ oid, ref string }
	var tips []tip
	for line := range strings.Lines(stdout.String()) {
		fields := strings.SplitN(strings.TrimSuffix(line, "\n"), " ", 3)
		if len(fields) != 3 {
			return fmt.Errorf("git for-each-ref の出力を読めない: %q", line)
		}
		oid, typ, name := fields[0], fields[1], fields[2]
		switch {
		case origin[oid], strings.HasPrefix(name, "refs/remotes/origin/"):
			fmt.Fprintf(&input, "^%s\n", oid)
		case typ == "commit":
			tips = append(tips, tip{oid, name})
		default:
			d.refNames = append(d.refNames, refLabel(name))
		}
	}
	// HEAD がブランチを指していれば、そのブランチは上で確かめている。
	if _, err = d.s.git(ctx, d.src, "symbolic-ref", "--quiet", "HEAD"); err != nil {
		if exit, ok := errors.AsType[*exec.ExitError](err); !ok || exit.ExitCode() != 1 {
			return err
		}
		head, herr := d.s.git(ctx, d.src, "rev-parse", "--verify", "HEAD^{commit}")
		if herr != nil {
			return herr
		}
		tips = append(tips, tip{strings.TrimSpace(head), "HEAD"})
	}
	if len(tips) == 0 {
		return nil
	}
	for _, t := range tips {
		input.WriteString(t.oid + "\n")
	}
	// 取得元から辿れないコミットがすべて出る。参照の指すコミットがその中にあれば、取得元に無い。
	stdout.Reset()
	err = d.s.runInput(ctx, d.src, strings.NewReader(input.String()), nil, &stdout, &bytes.Buffer{}, d.s.opts.Git, "--no-replace-objects", "rev-list", "--stdin")
	if err != nil {
		return err
	}
	missing := map[string]bool{}
	for line := range strings.Lines(stdout.String()) {
		missing[strings.TrimSpace(line)] = true
	}
	for _, t := range tips {
		if !missing[t.oid] {
			continue
		}
		if strings.HasPrefix(t.ref, "refs/heads/") {
			cloned, err := d.untouchedClone(ctx, t.ref, t.oid)
			if err != nil {
				return err
			}
			if cloned {
				continue
			}
		}
		d.refNames = append(d.refNames, refLabel(t.ref))
	}
	return nil
}

// untouchedClone は、ブランチ ref が、取得元からの git clone が作ったコミット oid を指したままであることを、ref の reflog で確かめて返す。
//
// git clone は、取得元の既定のブランチと同じ名前のブランチを作る。Sync はこれを動かさないので、取得元が履歴を書き換えると、
// 取得元から辿れなくなる。このコミットは取得元が作ったもので、利用者のものではない。
// clone の元がロックファイルの取得元と違えば、false を返す。利用者が自分のリポジトリから clone して置いたソースがありうるためである。
func (d *discardCheck) untouchedClone(ctx context.Context, ref, oid string) (bool, error) {
	out, err := d.s.git(ctx, d.src, "--no-replace-objects", "log", "--walk-reflogs", "--no-show-signature", "--format=%H %gs", ref, "--")
	if err != nil {
		return false, err
	}
	for line := range strings.Lines(out) {
		if strings.TrimSuffix(line, "\n") == oid+" clone: from "+d.repo {
			return true, nil
		}
	}
	return false, nil
}

// refLabel は、参照 name を、残した理由の文に並べる形にする。
func refLabel(name string) string {
	switch name {
	case "HEAD":
		return "HEAD"
	case "refs/stash":
		return "stash"
	}
	if b, ok := strings.CutPrefix(name, "refs/heads/"); ok {
		return fmt.Sprintf("ブランチ %q", b)
	}
	if t, ok := strings.CutPrefix(name, "refs/tags/"); ok {
		return fmt.Sprintf("タグ %q", t)
	}
	return fmt.Sprintf("%q", name)
}

// worktree は、作業ツリーとインデックスに、HEAD のコミットに無い中身があるかを確かめる。
// HEAD のコミットが取得元にあるかは、refs が確かめる。
func (d *discardCheck) worktree(ctx context.Context) error {
	c, err := d.s.newUnsavedCheck(ctx, d.src, d.s.commitOf(ctx, d.src, "HEAD"))
	if err != nil {
		return err
	}
	c.discard = true
	if err := c.collect(ctx); err != nil {
		return err
	}
	for _, g := range c.found {
		if len(g.paths) == 0 {
			continue
		}
		switch g.guide {
		case guideChanged, guideStaged, guideNested:
			for _, path := range g.paths {
				d.contents = append(d.contents, fmt.Sprintf("%q", path))
			}
		default:
			// 誤りの詳細が無いもの（終わらないフィルター）は、直し方の初めの文が理由である。
			why, _, _ := strings.Cut(g.detail, " / ")
			if why == "" {
				why, _, _ = strings.Cut(g.guide, "。")
			}
			d.unverified = append(d.unverified, fmt.Sprintf("%s（%s）", quoted(g.paths), why))
		}
	}
	return nil
}

// recordOriginRefs は、取得元のブランチとタグが指すオブジェクトの名前を、ソース src の .git に記録する。
// discardSource が、取得したタグと、利用者が作ったタグを区別するのに使う。
// 取得が成功した直後に呼ぶ。cloned は、git clone の直後であることを表す。このときは、すべてのタグが取得元のものである。
// 記録できなくても、ソースを消すときに残す側になるだけなので、誤りにしない。
func (s *syncer) recordOriginRefs(ctx context.Context, src string, cloned bool) {
	for _, dir := range []string{src, filepath.Join(src, ".git")} {
		if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() {
			return // 利用者のリポジトリへの symlink と git worktree は、消すときに記録を使わない
		}
	}
	var list string
	if cloned {
		out, err := s.git(ctx, src, "for-each-ref", "--format=%(objectname)", "refs/tags")
		if err != nil {
			return
		}
		list = out
	} else {
		// git fetch --tags は、変わらなかったものを含めて、取得元のすべてのタグを FETCH_HEAD に書く。各行はオブジェクトの名前で始まる。
		data, err := os.ReadFile(filepath.Join(src, ".git", "FETCH_HEAD"))
		if err != nil {
			return
		}
		list = string(data)
	}
	var b strings.Builder
	for line := range strings.Lines(list) {
		if oid, _, _ := strings.Cut(strings.TrimSpace(line), "\t"); fullHash.MatchString(oid) {
			b.WriteString(oid + "\n")
		}
	}
	_ = os.WriteFile(filepath.Join(src, ".git", originRefsFileName), []byte(b.String()), 0o600)
}

// originRefs は、recordOriginRefs の記録を読む。記録が無ければ空である。
func originRefs(src string) map[string]bool {
	oids := map[string]bool{}
	data, err := os.ReadFile(filepath.Join(src, ".git", originRefsFileName))
	if err != nil {
		return oids
	}
	for line := range strings.Lines(string(data)) {
		oids[strings.TrimSuffix(line, "\n")] = true
	}
	return oids
}
