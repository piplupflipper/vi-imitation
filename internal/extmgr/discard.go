package extmgr

import (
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
	"syscall"
	"time"
)

// discardSource は、設定から外した拡張機能 name のソースを、利用者のものが無いと確かめられたときだけ消す（#1061）。
// repo は、ロックファイルに記録した取得元である。
// 消さずに残したか、消しきれなかったら、ソースの場所と理由を書いた誤りを返す。消したか、初めから無ければ nil を返す。
//
// ソースを残すのは、次のどれかがあるときである。
//
//   - 利用者が作った参照（ブランチ、タグ、stash など）か git worktree（discardCheck.refs）。指すコミットが取得元にあるかは問わない。
//     取得元がブランチを消すか書き換えた後では、最後に取得した情報から、取り戻せるかを決められないためである
//   - Sync が取り出したと記録したコミットのほかを指す HEAD（discardCheck.head）。取得元にあるかは問わない
//   - 作業ツリーかインデックスにあり、HEAD のコミットに無い中身（discardCheck.worktree）。
//     入れ子の git リポジトリを含む
//   - 利用者が .git に足した設定、フック、途中の操作の記録（discardCheck.gitDir、discardCheck.config）
//   - 読めないか、git が失敗したか、フィルターが終わらないために、上のどれかを確かめられないもの
//
// Sync と git clone が置いたものは、sourceRecord の記録で見分ける。見分けられないものは、利用者のものとみなす。
// .git の中の知らないファイル（git とフィルターのキャッシュ、ロックのファイルなど）は、残す理由にしない。
//
// git のリポジトリでないものは、次のとおりにする。
//
//   - symlink は、リンクだけを消す。先のものは残るので、確かめない
//   - 空のディレクトリと、受信の前か途中で止まった git clone の跡（isCloneLeftover）は消す
//   - .git が無くて中身があるディレクトリと、ディレクトリでないものは残す
//   - .git がディレクトリでないもの（git worktree など）は残す。Sync は作らないので、利用者が置いたものである
//
// 次の制限がある。
//
//   - reflog、ORIG_HEAD、FETCH_HEAD だけが指すコミットは、確かめない。git は、取得元の変更に Sync が追従したときと、
//     利用者がコミットを作り直したときにも、前のコミットを reflog に残すので、残すつもりのものかを区別できないためである
//   - 利用者がここで作って取得元へ送ったコミットでも、Sync が version のブランチとして取り出したものは、取得元から来たものとして扱う（fromOrigin）
//   - 確かめてから移す（removeSource）までの間に、ほかのプロセスがソースの中に書いたものは守れない。間を短くするために、作業ツリーを最後に確かめる。
//     移した後も、ソースを作業ディレクトリにしているプロセスが相対パスで書いたものは、移した先に入り、一緒に消えることがある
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
	switch git, err := os.Lstat(filepath.Join(src, ".git")); {
	case errors.Is(err, fs.ErrNotExist):
		return keptSource(src, "git のリポジトリでない")
	case err != nil:
		return keptSource(src, unverifiedText(err))
	case !git.IsDir():
		return keptSource(src, ".git が別の場所のリポジトリを指している（git worktree など）")
	}
	d := discardCheck{s: s, src: src, gitPath: filepath.Join(src, ".git"), repo: repo, record: readRecord(src)}
	if err := d.run(ctx); err != nil {
		d.unverified = append(d.unverified, gitReason(err))
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if reasons := d.reasons(); len(reasons) > 0 {
		return keptSource(src, reasons...)
	}
	return s.removeSource(ctx, src, fi)
}

const (
	// removeRetries と removeInterval は、removeSource がやり直す回数の上限と間隔である。
	removeRetries  = 20
	removeInterval = 50 * time.Millisecond
)

// removeSource は、利用者のものが無いと確かめたソース src を消す。
//
// checked は、確かめる前の src の os.Lstat の結果である。残したか、消しきれなかったら、場所と理由を書いた誤りを返す。
//
// src を WorkDir の tmp の下の新しい名前へ 1 回の名前の変更で移し、移した先だけを消す。
// 消している間に利用者が src に置いたものは、パスが同じでも別のものなので、移した後は src に触らない（PR #1125 のレビュー）。
// 移せなければ（書き込めない、別のファイルシステムにあるなど）、別の方法では消さずに残す。
// 途中で止まって tmp に残ったものは、次の Sync が始めに消す。
//
// 利用者がソースで git を使うと、その git が終わった後も、自動の整理（git gc など）が裏で .git に書き込むことがある。
// 消す途中に .git へファイルが増えると、os.RemoveAll は「空でない」で失敗する（#1120）。
// 整理は、.git の中身が消えると間もなく終わるので、少し待って、移した先を消し直す。
//
// 移す前に src が無くなっていれば、消し終えたものとして nil を返す。
func (s *syncer) removeSource(ctx context.Context, src string, checked fs.FileInfo) error {
	// 確かめている間に置き換わったものは、確かめていない。symlink に替わったときも、これに当たる。
	now, err := os.Lstat(src)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return keptSource(src, unverifiedText(err))
	case !os.SameFile(now, checked):
		return keptSource(src, "確かめている間に、別のものに置き換わった")
	}
	root := filepath.Join(s.opts.WorkDir, "tmp")
	if err = os.MkdirAll(root, 0o750); err != nil {
		return keptSource(src, "消すために移す場所を作れない: "+err.Error())
	}
	parent, err := os.MkdirTemp(root, "removed-")
	if err != nil {
		return keptSource(src, "消すために移す場所を作れない: "+err.Error())
	}
	defer os.Remove(parent) //nolint:errcheck // 消しきれなかったソースがあれば、空でないので残る
	dir := filepath.Join(parent, filepath.Base(src))
	if err = s.rename(src, dir); err != nil {
		// 移す先の親が無いときも ErrNotExist になるので、src を見て決める。
		if _, serr := os.Lstat(src); errors.Is(err, fs.ErrNotExist) && errors.Is(serr, fs.ErrNotExist) {
			return nil
		}
		return keptSource(src, "消すために移せない: "+err.Error())
	}

	err = s.removeAll(dir)
	for range removeRetries {
		if !errors.Is(err, syscall.ENOTEMPTY) || ctx.Err() != nil {
			break
		}
		select {
		case <-ctx.Done():
		case <-time.After(removeInterval):
			// .git だけでなく全体を消し直す。「空でない」に隠れていた、ほかの誤り（許可など）が分かる。
			err = s.removeAll(dir)
		}
	}
	switch {
	case err == nil:
		return nil
	case errors.Is(err, syscall.ENOTEMPTY):
		return fmt.Errorf("ソース %s を消しきれなかった。残りは %s にあり、次の :ext sync で消す: %w", src, dir, err)
	}
	// 許可が無いなどの誤りでは、次の Sync も消せない。次からは知らせないので、ここで手順を書く。
	return fmt.Errorf("ソース %s を消しきれなかった。残りは %s にある。誤りの原因（許可など）を直してから、このディレクトリを手で消す: %w", src, dir, err)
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

// discardCheck は、1 回の discardSource の状態と、見つけた、ソースを残す理由である。
type discardCheck struct {
	s *syncer
	// gitPath は、ソース src の .git である。
	src, gitPath, repo string
	record             sourceRecord
	// remotes は、設定にあるリモートの名前である。
	remotes []string
	// refNames は、利用者が作ったか、取得したものと見分けられない参照と git worktree の名前である。
	refNames []string
	// ownHead は、HEAD が、Sync が取り出したとも取得元から来たとも確かめられないコミットを指すことを表す。
	ownHead bool
	// contents は、コミットに無い中身のファイルの名前である。
	contents []string
	// settings は、利用者が足した設定の名前と、ファイルの .git からの相対パスである。
	settings []string
	// ownURL は、origin の URL が、Sync の書いたものでないことを表す。
	ownURL bool
	// unverified は、確かめられなかったものと、その理由である。
	unverified []string
}

// reasons は、ソースを残す理由の文を返す。無ければ空である。
func (d *discardCheck) reasons() []string {
	var out []string
	list := func(label string, items []string) {
		if len(items) > 0 {
			out = append(out, label+": "+examples(items))
		}
	}
	list("利用者が作ったか、取得したものと見分けられない参照がある", d.refNames)
	if d.ownHead {
		// 設定に戻すと、Sync が別のコミットを取り出し、このコミットを指す名前が無くなる。
		out = append(out, "HEAD が、:ext sync が取り出したと確かめられないコミットを指している。このコミットを残すなら、設定に戻す前に、このディレクトリで git branch <名前> を実行する")
	}
	list("コミットに無い中身がある", d.contents)
	list("利用者が .git に足したものがある", d.settings)
	if d.ownURL {
		out = append(out, "origin の URL が、:ext sync の書いたものと違う")
	}
	list("変更の有無を確かめられない", d.unverified)
	return out
}

// run は、.git のファイル、設定、参照、作業ツリーの順に確かめる。git が失敗したら、残りを確かめずに誤りを返す。
func (d *discardCheck) run(ctx context.Context) error {
	// init.templateDir のフックや設定は、git clone がどのソースにも置く。記録の無いソースでも、利用者がこのソースに足したものと
	// 区別するために、同じ設定で作った新しいリポジトリとも比べる。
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

// userOperations は、.git の直下にあり、利用者が始めた操作の途中だけにあるものと、submodule のリポジトリの置き場である。
// 途中の操作の記録は、どの参照も指さないコミット（自動の stash など）を指すことがある。
var userOperations = []string{
	"rebase-merge", "rebase-apply", "sequencer", "MERGE_HEAD", "MERGE_AUTOSTASH", "CHERRY_PICK_HEAD", "REVERT_HEAD", "BISECT_LOG", "modules",
}

// gitDir は、利用者が足したフック、info/exclude、info/attributes と、途中の操作の記録があるかを確かめる。
// freshDir は、新しいリポジトリの .git である。
func (d *discardCheck) gitDir(freshDir string) error {
	fresh := map[string]string{}
	if err := userFiles(freshDir, func(rel, hash string) { fresh[rel] = hash }); err != nil {
		return err
	}
	err := userFiles(d.gitPath, func(rel, hash string) {
		if d.record.Files[rel] != hash && fresh[rel] != hash {
			d.settings = append(d.settings, fmt.Sprintf("%q", rel))
		}
	})
	if err != nil {
		return err
	}
	for _, name := range userOperations {
		_, err := os.Lstat(filepath.Join(d.gitPath, name))
		if err == nil {
			d.settings = append(d.settings, fmt.Sprintf("%q", name))
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

var (
	// cloneConfigKey は、git clone と、利用者の全体の設定で動く git が、.git/config に書く設定の名前である。
	// ブランチごとの設定は、ブランチを refs が確かめるので、ここでは問わない。
	cloneConfigKey = regexp.MustCompile(`^(core\.(repositoryformatversion|filemode|bare|logallrefupdates|ignorecase|precomposeunicode|symlinks)|extensions\.(objectformat|refstorage)|branch\..*\.(remote|merge|rebase)|lfs\.repositoryformatversion)$`)
	// remoteConfigKey は、git clone がリモートごとに書く設定の名前である。
	remoteConfigKey = regexp.MustCompile(`^remote\.(.*)\.(url|fetch)$`)
	// blockingConfigKey は、git の動作を変えて、残りの確かめを誤らせるか、ネットワークに出させる設定の名前である。
	//
	//   - core.worktree: 作業ツリーが、ソースと別のディレクトリになる
	//   - partial clone の設定: 欠けたオブジェクトを、読むときに取得する
	blockingConfigKey = regexp.MustCompile(`^(core\.worktree|extensions\.partialclone|remote\..*\.(promisor|partialclonefilter))$`)
)

// config は、ソースの設定に、git clone と Sync が書くもののほかがあるかを確かめる。fresh は、新しいリポジトリである。
// 残りを確かめてはならない設定（blockingConfigKey）があれば、残す理由に足し、stop を true で返す。
//
// リモートの URL は、ロックファイルの取得元か、Sync が最後に書いたものなら、利用者のものとみなさない。
// 設定の repo を変えた後の Sync が失敗すると、2 つは違う。リモートの名前は、clone.defaultRemoteName で origin のほかになることがある。
func (d *discardCheck) config(ctx context.Context, fresh string) (stop bool, err error) {
	known, err := d.s.configItems(ctx, fresh)
	if err != nil {
		return false, err
	}
	known = slices.Concat(known, d.record.Config)
	items, err := d.s.configItems(ctx, d.src)
	if err != nil {
		return false, err
	}
	for _, item := range items {
		key, value, _ := strings.Cut(item, "\n")
		blocking := blockingConfigKey.MatchString(key)
		stop = stop || blocking
		remote := remoteConfigKey.FindStringSubmatch(key)
		if remote != nil {
			d.remotes = append(d.remotes, remote[1])
		}
		switch {
		case blocking:
		case remote != nil && remote[2] == "url" && (value == d.repo || value == d.record.URL):
			continue
		case key == "remote.origin.url":
			d.ownURL = true
			continue
		case remote != nil && value == "+refs/heads/*:refs/remotes/"+remote[1]+"/*",
			slices.Contains(known, item), cloneConfigKey.MatchString(key):
			continue
		}
		// 値は、認証の情報を含みうるので出さない。
		if name := fmt.Sprintf("%q", key); !slices.Contains(d.settings, name) {
			d.settings = append(d.settings, name)
		}
	}
	return stop, nil
}

// refs は、利用者が作った参照と git worktree があるかと、ブランチを選んでいない HEAD が利用者のコミットを指すかを確かめる。
//
// 次の参照は、利用者のものとみなさない。
//
//   - 設定にあるリモートの追跡のブランチ。利用者が足したリモートは、config が残す理由にする
//   - Sync の取得で届いたタグなどの参照。refs/tags/ には、取得したタグと利用者のタグが混ざり、git の情報だけでは区別できないので、
//     名前と指すものの組を記録と比べる
//   - git clone が作ったまま動いていないブランチ（untouchedClone）
func (d *discardCheck) refs(ctx context.Context) error {
	refs, err := d.s.listRefs(ctx, d.src)
	if err != nil {
		return err
	}
	for _, ref := range refs {
		switch {
		case d.isTracking(ref.name):
			continue
		case strings.HasPrefix(ref.name, "refs/heads/"):
			untouched, uerr := d.untouchedClone(ctx, ref)
			if uerr != nil {
				return uerr
			}
			if untouched {
				continue
			}
		case d.record.Refs[ref.name] == ref.oid:
			continue
		}
		d.refNames = append(d.refNames, refLabel(ref.name))
	}
	worktrees, err := os.ReadDir(filepath.Join(d.gitPath, "worktrees"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	for _, w := range worktrees {
		d.refNames = append(d.refNames, fmt.Sprintf("git worktree %q", w.Name()))
	}
	d.ownHead, err = d.head(ctx)
	return err
}

// isTracking は、参照 name が、設定にあるリモートの追跡のブランチであることを返す。
func (d *discardCheck) isTracking(name string) bool {
	rest, ok := strings.CutPrefix(name, "refs/remotes/")
	return ok && (strings.HasPrefix(rest, "origin/") ||
		slices.ContainsFunc(d.remotes, func(remote string) bool { return strings.HasPrefix(rest, remote+"/") }))
}

// untouchedClone は、ブランチ ref が、git clone の作ったまま動いていないことを返す。
//
// git clone は、取得元の既定のブランチと同じ名前のブランチを作り、Sync はこれを動かさない。
// 作ったときのコミットは、記録と、取得元からの git clone の reflog の行で確かめる。reflog の行は、古くなると git が消す。
// reflog にほかの操作があれば、同じコミットに戻っていても、利用者が動かしたものとみなす。
func (d *discardCheck) untouchedClone(ctx context.Context, ref gitRef) (bool, error) {
	entries, err := d.s.reflog(ctx, d.src, ref.name)
	if err != nil {
		return false, err
	}
	cloned := d.record.Refs[ref.name] == ref.oid
	for _, e := range entries {
		if e.commit != ref.oid || !strings.HasPrefix(e.message, "clone: from ") {
			return false, nil
		}
		// 利用者が自分のリポジトリから clone して置いたソースは、clone の元が取得元と違う。
		cloned = cloned || e.message == "clone: from "+d.repo
	}
	return cloned, nil
}

// head は、ブランチを選んでいない HEAD が、Sync が取り出したと記録したコミット（sourceRecord の Checkout）のほかを指すことを返す。
//
// 取得元の参照から辿れるコミットも、利用者のものとみなす。利用者がここで作って取得元へ送ったコミットは、
// 取得元がブランチを消すと失われるが、取得元から来たものと確かに見分ける情報が、ソースに無いためである。
//
// ロックファイルのコミットは、それだけでは Sync が取得元から取り出したものとみなさない。
// 利用者がソースで作ったコミットのハッシュを version に書くと、ロックファイルのコミットが利用者のものになるためである。
func (d *discardCheck) head(ctx context.Context) (bool, error) {
	// HEAD がブランチを指していれば、そのブランチを refs が確かめている。
	_, err := d.s.git(ctx, d.src, "symbolic-ref", "--quiet", "HEAD")
	if err == nil {
		return false, nil
	}
	if exit, ok := errors.AsType[*exec.ExitError](err); !ok || exit.ExitCode() != 1 {
		return false, err
	}
	out, err := d.s.git(ctx, d.src, "--no-replace-objects", "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(out) != d.record.Checkout, nil
}

// refLabel は、参照 name を、残した理由の文に並べる形にする。
func refLabel(name string) string {
	if name == "refs/stash" {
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
// HEAD のコミットが利用者のものかは、refs が確かめる。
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
