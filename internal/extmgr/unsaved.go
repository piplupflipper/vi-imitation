package extmgr

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha1" //nolint:gosec // G505: git のオブジェクトの名前（SHA-1）を計算する。改竄の検出には使わない
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	// maxUnsavedShown は、checkUnsaved の誤りに並べるファイルの数の上限である。
	// 直し方の違うファイルは分けて並べるので、その 1 組ごとの数である。
	maxUnsavedShown = 3
	// defaultFilterTimeout は、syncer.filterTimeout の既定である（仮）。
	//
	// フィルター（git の filter の属性の付いたファイルを変換するコマンド）は、入力を待つなどで終わらないことがある。
	// :ext sync は、終わるまで次の :ext sync を受け付けないので、上限を付ける。
	// 1 ファイルごとの上限なのは、確かめの全体に付けると、終わるフィルターでもファイルが多いだけで超えるためである。
	// 1 件は、手元の sh のフィルターで約 3 ミリ秒だった（2026-12-29）。ネットワークから取得するフィルターもあるので、余裕を大きく取る。
	defaultFilterTimeout = 10 * time.Second
	// maxUndoSize は、unsavedCheck.undo が丸ごと読むファイルの大きさの上限である（仮）。
	// 大きいファイルは、流しながら比べる（matchFile）。
	maxUndoSize = 16 << 20
)

// ツリーとインデックスの項目の種類（treeEntry.mode）である。
const (
	modeFile      = "100644"
	modeExec      = "100755"
	modeSymlink   = "120000"
	modeSubmodule = "160000"
)

// treeEntry は、コミットのツリーかインデックスの 1 つの項目である。
type treeEntry struct {
	// mode は、modeFile、modeExec、modeSymlink、modeSubmodule のどれかである。
	mode string
	// oid は、オブジェクトの名前（ファイルでは中身のハッシュ）である。
	oid string
	// size は、中身の大きさである。分からなければ負である（インデックスの項目など）。
	size int64
}

// sameObject は、e と o の種類と中身が同じことを返す。
func (e treeEntry) sameObject(o treeEntry) bool { return e.mode == o.mode && e.oid == o.oid }

// isRegular は、e が通常のファイルであることを返す。
func (e treeEntry) isRegular() bool { return e.mode == modeFile || e.mode == modeExec }

// checkUnsaved は、src の作業ツリーをコミット commit にすると、今のコミット（HEAD）にも commit にも無い中身が消えるときに、
// 消えるものの例と直し方を書いた誤りを返す。src は変えない（#1055）。
//
// 作業ツリーの各ファイルは、同じパスのファイルが HEAD か commit にあり、次のどれかに当たれば、消えてもよい。
// どれにも当たらないものと、読めないか比べられないものがあれば、誤りにする。
//
//   - 中身が、コミットの中身を git が作業ツリーに書き出しうる形のどれかと同じ（writtenForms の 4 つの形と、今の属性と設定で書き出す形）
//   - 中身が、commit の中身を書き出しうる形の先頭だけ（空を含む）。取り出しの途中で git が止まると、この形のファイルが残る
//
// 今の属性に関係なく 4 つの形と比べるのは、git checkout が、中身の変わらないファイルを書き直さないためである。
// .gitattributes だけが変わると、前の属性で書き出したファイルが残る。
//
// 作業ツリーに無いファイルは、消える中身が無いので問わない。取り出しの途中で止まったソースのファイルは、無いか、上のどれかに当たるので、
// 中断の記録を持たなくても、同じコミットをもう一度取り出せる。次のときは誤りになることがある。
//
//   - 止まった取り出しと違うコミットを次に取り出すとき。止まった取り出しのファイルが、どちらのコミットにも無い
//   - 止まった取り出しが、ファイルの filter か working-tree-encoding の属性を変えるとき。今の属性で書き出す形が、ファイルの形と違う
//
// インデックスの各項目は、同じパスで同じ中身のものが HEAD か commit に無ければ、誤りにする（git add した後に作業ツリーを変えたもの）。
//
// 入れ子の git リポジトリは、中身を比べずに誤りにする。
// ただし、HEAD と commit の両方で同じパスが submodule であり、submodule.recurse が有効でなければ、取り出しが中を変えないので問わない。
// HEAD にも求めるのは、HEAD で追跡しているファイルのあるディレクトリが commit で submodule に替わるとき、取り出しがそのファイルを消すためである。
//
// 次の点は、消えうるものを見落とさないために、git status とインデックスの時刻を使わずに決めている。
//
//   - ファイルは、ディレクトリをたどって探す。git status の結果は、利用者の設定（status.showUntrackedFiles、core.excludesFile など）と、
//     インデックスの assume-unchanged と skip-worktree の印で変わる
//   - 中身は、clean の変換（filter、ident、改行）を通さずに比べる。変換が捨てる部分だけを利用者が変えると、通した後の中身は同じになる。
//     git add と git status は、このときインデックスの時刻も控え直すので、時刻でも見分けられない
//   - 実行の許可属性だけの違いも、誤りにする（core.fileMode が false のときを除く）。取り出しは許可属性も元に戻す
//   - core.worktree などで git の作業ツリーが src と違えば、誤りにする。git はそちらを書き換える
//
// 次の制限がある。
//
//   - 利用者がファイルを消した変更、commit の中身の先頭だけに切り詰めた変更、ファイル全体の改行を LF から CRLF に変えただけの変更は、
//     知らせずに元に戻る。コミットに無い文は消えない
//   - filter か working-tree-encoding の属性が、中身の変わらない版の間で変わったソースは、利用者が変えていなくても誤りになる。
//     並べたファイルを消せば、次の :ext sync は続きから進む
//   - コミットの中身に "$Id: x $" の形の文字列があるファイルは、ident の属性が変わると、利用者が変えていなくても誤りになることがある。
//     git はこの形も展開し直すが、writtenForms は "$Id$" だけを展開する
//   - 確かめてから checkout がファイルを書き換えるまでの間に、ほかのプロセスが書いた変更は守れない。
//     間を短くするために、呼び出し側は checkout の直前に呼ぶ
//
// フィルターが 1 つのファイルで filterTimeout の間に終わらなければ、比べられないものとして誤りにし、残りのファイルではフィルターを実行しない。
//
// 誤りの 1 行目には、直し方の同じファイルごとに、ファイルの例と直し方を並べる（guideChanged など）。
// 直し方は、そのとおりに操作して :ext sync をやり直せば、更新が進むか、次の直し方が出るものにする。
func (s *syncer) checkUnsaved(ctx context.Context, src, commit string) error {
	c, err := s.newUnsavedCheck(ctx, src, commit)
	if err != nil {
		return err
	}
	if err := c.collect(ctx); err != nil {
		return err
	}
	return c.report()
}

// newUnsavedCheck は、src を HEAD とコミット commit に比べる確かめを用意する。commit が空なら、HEAD とだけ比べる。
func (s *syncer) newUnsavedCheck(ctx context.Context, src, commit string) (*unsavedCheck, error) {
	top, err := s.git(ctx, src, "rev-parse", "--show-toplevel")
	if err != nil {
		return nil, err
	}
	if !sameDir(strings.TrimSuffix(top, "\n"), src) {
		return nil, fmt.Errorf("ソース %s の git の設定（core.worktree など）が別の作業ツリー %s を指すので、取り出さない", src, strings.TrimSpace(top))
	}
	c := &unsavedCheck{s: s, src: src, probe: sourceProbe{s: s, src: src}}
	// filepath.WalkDir は、根が symlink だと中をたどらない。
	if c.root, err = filepath.EvalSymlinks(src); err != nil {
		return nil, err
	}
	if commit != "" {
		if c.target, err = s.tree(ctx, src, commit); err != nil {
			return nil, err
		}
	}
	// 取得したばかりのソースの HEAD は、コミットを指さないことがある。このときは commit とだけ比べる。
	if s.commitOf(ctx, src, "HEAD") != "" {
		if c.head, err = s.tree(ctx, src, "HEAD"); err != nil {
			return nil, err
		}
	}
	fileMode, err := s.configBool(ctx, src, "core.fileMode", true)
	if err != nil {
		return nil, err
	}
	c.ignoreExec = !fileMode
	return c, nil
}

// collect は、作業ツリーとインデックスを確かめ、どのコミットにも無いものと確かめられないものを c.found に集める。
func (c *unsavedCheck) collect(ctx context.Context) error {
	if err := c.walk(ctx); err != nil {
		return err
	}
	return c.index(ctx)
}

// sameDir は、a と b が同じディレクトリを指すことを返す。
func sameDir(a, b string) bool {
	fa, err := os.Stat(a)
	if err != nil {
		return false
	}
	fb, err := os.Stat(b)
	return err == nil && os.SameFile(fa, fb)
}

// configBool は、src で git が読む真偽の設定 key の値を返す。設定が無ければ def を返す。
func (s *syncer) configBool(ctx context.Context, src, key string, def bool) (bool, error) {
	out, err := s.git(ctx, src, "config", "--bool", key)
	if exit, ok := errors.AsType[*exec.ExitError](err); ok && exit.ExitCode() == 1 {
		return def, nil // 設定が無い
	}
	return strings.TrimSpace(out) == "true", err
}

// tree は、コミット commit のツリーの、ディレクトリを除くすべての項目を、パスごとに返す。
func (s *syncer) tree(ctx context.Context, src, commit string) (map[string]treeEntry, error) {
	m := map[string]treeEntry{}
	err := s.eachEntry(ctx, src, func(path string, e treeEntry) { m[path] = e }, "ls-tree", "-r", "-l", "-z", "--full-tree", commit)
	return m, err
}

// eachEntry は、git ls-tree -l -z か git ls-files --stage -z を実行し、項目を出力の順に f へ渡す。読めない行があれば誤りを返す。
// どちらの出力も、タブの前の 1 つ目の語が種類で、オブジェクトの名前は 40 桁か 64 桁の 16 進数である。
// ls-tree の最後の語は大きさである（submodule では "-"、オブジェクトが無ければ "BAD"）。
func (s *syncer) eachEntry(ctx context.Context, src string, f func(path string, e treeEntry), args ...string) error {
	out, err := s.git(ctx, src, args...)
	if err != nil {
		return err
	}
	for line := range strings.SplitSeq(out, "\x00") {
		if line == "" {
			continue
		}
		meta, path, ok := strings.Cut(line, "\t")
		fields := strings.Fields(meta)
		i := slices.IndexFunc(fields, fullHash.MatchString)
		if !ok || i < 1 {
			return fmt.Errorf("git %s の出力を読めない: %q", args[0], line)
		}
		e := treeEntry{mode: canonicalMode(fields[0]), oid: fields[i], size: -1}
		if args[0] == "ls-tree" {
			if n, err := strconv.ParseInt(fields[len(fields)-1], 10, 64); err == nil {
				e.size = n
			}
		}
		f(path, e)
	}
	return nil
}

// canonicalMode は、通常のファイルの種類を、git がインデックスに入れるときと同じく modeFile か modeExec にそろえる。
// 古いコミットのツリーには "100664" などがある。
func canonicalMode(mode string) string {
	if len(mode) != 6 || !strings.HasPrefix(mode, "100") {
		return mode
	}
	if (mode[3]-'0')&1 != 0 {
		return modeExec
	}
	return modeFile
}

// unsavedCheck は、1 回の checkUnsaved の状態である。
type unsavedCheck struct {
	s *syncer
	// src はソースのディレクトリ、root は、src が symlink ならその先である。
	src, root string
	// head と target は、HEAD と、これから取り出すコミットの項目である。
	head, target map[string]treeEntry
	// ignoreExec は、実行の許可属性を比べないことを表す（core.fileMode が false）。
	ignoreExec bool
	// discard は、ソースを丸ごと消すための確かめ（discardSource）であることを表す。入れ子の git リポジトリを、どれも残す理由にする。
	discard bool
	// stuck は、上限の時間で終わらないフィルターがあったことを表す。残りのファイルではフィルターを実行しない。
	stuck bool
	// probe は、オブジェクトを読めない原因が src 自体にあるかを確かめる。
	probe sourceProbe
	// found は、更新を止める理由になったものを、直し方ごとに、見つけた順に並べたものである。
	found []unsavedGroup
}

// unsavedGroup は、直し方の同じファイルの組である。
type unsavedGroup struct {
	// guide は、直し方である。誤りの文で、ファイルの名前の後に続ける。
	guide string
	// paths は、ファイルのソースからの相対パスである。ディレクトリは "/" で終わる。
	paths []string
	// detail は、初めのファイルで起きた誤りである。無ければ空。
	detail string
}

// 直し方（unsavedGroup.guide）である。どれも、ソースのディレクトリで行う操作を書く。
const (
	// guideChanged は、作業ツリーのファイルの変更の直し方である。
	// 変換（改行、ident、filter）で落ちる変更、.gitignore に当たるファイル、assume-unchanged の印の付いたファイルなどは、
	// コミットしたつもりでも残らないので、コミットした後のことも書く。
	guideChanged = "残すものはブランチを作ってコミットする。コミットした後も出るものと、要らないものは、別の場所へ移すか消す"
	// guideStaged は、git add した内容の直し方である。インデックスの内容は、ファイルを移すか消しても残る。
	guideStaged = "git add した内容がある。残すものはブランチを作ってコミットする。残さないものは、git reset を実行してから別の場所へ移すか消す"
	// guideNested は、入れ子の git リポジトリの直し方である。
	guideNested = "入れ子の git リポジトリなので、別の場所へ移すか消す"
	// guideNestedRecurse は、更新で無くなる submodule の直し方である。
	// submodule.recurse が有効なまま submodule のディレクトリを移すか消すと、次の git fetch が失敗する。
	guideNestedRecurse = "更新で無くなる submodule なので、git config submodule.recurse false を実行してから、別の場所へ移すか消す"
	// guideRecurse は、更新の後もある submodule の直し方である。
	guideRecurse = "更新が submodule の中の変更を消さないように、git config submodule.recurse false を実行する"
	// guideUnreadable は、読めないファイルの直し方である。
	guideUnreadable = "読めないので、許可属性などを直して読めるようにする"
	// guideBroken は、比べる相手のオブジェクトを git が読めず、原因がソース自体にあると確かめられたとき（sourceProbe）の直し方である。
	guideBroken = "ソースの git のオブジェクトを読めず、比べられない。直すか、残すものを別の場所へ移してから、ソースのディレクトリを消すと取得し直す"
	// guideGitFailed は、git が失敗して比べられず、原因がソース自体にあると確かめられないときの直し方である。
	guideGitFailed = "git が失敗して、比べられない。2 行目からの誤りを直す"
)

// objectError は、git に args を渡してオブジェクトを読むのに失敗したことを表す。
type objectError struct {
	args []string
	err  error
}

func (e *objectError) Error() string { return e.err.Error() }

func (e *objectError) Unwrap() error { return e.err }

// filterError は、git のフィルターが終わらないか失敗して、ファイルを比べられなかったことを表す。
type filterError struct {
	// name は、filter の属性の値である。
	name string
	// timeout は、待った時間である。失敗したのなら 0。
	timeout time.Duration
	err     error
}

func (e *filterError) Error() string { return e.err.Error() }

func (e *filterError) Unwrap() error { return e.err }

// guide は、直し方を返す。ファイルを消すと、取り出しがフィルターを実行して、同じ理由で止まるか失敗するので、消さないように書く。
func (e *filterError) guide() string {
	what := "失敗した"
	if e.timeout > 0 {
		what = fmt.Sprintf(" %v 秒以内に終わらない", e.timeout.Seconds())
	}
	return fmt.Sprintf("git のフィルター %s が%sので、変更の有無を確かめられない。ファイルは消さずに、git の設定 filter.%s を直すか外す", e.name, what, e.name)
}

// add は、直し方が guide のもの path を足す。detail は、起きた誤りである。無ければ空にする。
func (c *unsavedCheck) add(path, guide, detail string) {
	i := slices.IndexFunc(c.found, func(g unsavedGroup) bool { return g.guide == guide })
	if i < 0 {
		i = len(c.found)
		c.found = append(c.found, unsavedGroup{guide: guide, detail: detail})
	}
	c.found[i].paths = append(c.found[i].paths, path)
}

// report は、更新を止める理由になったものがあれば、その例と直し方を 1 行目に並べ、起きた誤りを次の行から書いた誤りを返す。
// 直し方が複数あれば番号を付ける。名前には空白や改行があるので、引用符で囲む。
func (c *unsavedCheck) report() error {
	found := slices.DeleteFunc(c.found, func(g unsavedGroup) bool { return len(g.paths) == 0 })
	if len(found) == 0 {
		return nil
	}
	var items, details strings.Builder
	for i, g := range found {
		if len(found) > 1 {
			fmt.Fprintf(&items, "(%d) ", i+1)
		}
		fmt.Fprintf(&items, "%s: %s。", quoted(g.paths), g.guide)
		if g.detail != "" {
			fmt.Fprintf(&details, "\n%q: %s", g.paths[0], g.detail)
		}
	}
	return fmt.Errorf("ソース %s に、更新すると消える変更か、確かめられないファイルがある。このディレクトリで次のとおりにしてから、:ext sync をやり直す。%s%s",
		c.src, items.String(), details.String())
}

// quoted は、paths の先頭の maxUnsavedShown 件を引用符で囲んで並べ、残りの件数を書く。
func quoted(paths []string) string {
	items := make([]string, len(paths))
	for i, path := range paths {
		items[i] = fmt.Sprintf("%q", path)
	}
	return examples(items)
}

// examples は、items の先頭の maxUnsavedShown 件を並べ、残りの件数を書く。
func examples(items []string) string {
	shown := strings.Join(items[:min(len(items), maxUnsavedShown)], "、")
	if rest := len(items) - maxUnsavedShown; rest > 0 {
		shown += fmt.Sprintf(" ほか %d 件", rest)
	}
	return shown
}

// walk は、作業ツリーのファイルを確かめる。空のディレクトリには消える中身が無いので問わない。
func (c *unsavedCheck) walk(ctx context.Context) error {
	return filepath.WalkDir(c.root, func(path string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		rel, rerr := filepath.Rel(c.root, path)
		if rerr != nil {
			return rerr
		}
		rel = filepath.ToSlash(rel)
		switch {
		case err != nil:
			c.add(rel, guideUnreadable, reason(err))
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		case rel == ".git":
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		case d.IsDir():
			if rel == "." {
				return nil
			}
			if _, gerr := os.Lstat(filepath.Join(path, ".git")); gerr == nil {
				return c.nestedRepo(ctx, rel)
			}
			return nil
		}
		saved, err := c.saved(ctx, rel, path, d.Type())
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if saved {
			return nil
		}
		if ferr, ok := errors.AsType[*filterError](err); ok && ferr.timeout > 0 {
			c.add(rel, ferr.guide(), "")
		} else if ok {
			c.add(rel, ferr.guide(), reason(ferr))
		} else if _, ok := errors.AsType[*fs.PathError](err); ok {
			c.add(rel, guideUnreadable, reason(err))
		} else if oerr, ok := errors.AsType[*objectError](err); ok && c.probe.atFault(ctx, oerr.err, oerr.args...) {
			c.add(rel, guideBroken, reason(err))
		} else if err != nil {
			c.add(rel, guideGitFailed, reason(err))
		} else {
			c.add(rel, guideChanged, "")
		}
		return nil
	})
}

// nestedRepo は、入れ子の git リポジトリのディレクトリ rel を確かめる。中はたどらないので、誤りのほかは fs.SkipDir を返す。
func (c *unsavedCheck) nestedRepo(ctx context.Context, rel string) error {
	guide := guideNested
	if !c.discard && c.head[rel].mode == modeSubmodule {
		recurse, err := c.s.configBool(ctx, c.src, "submodule.recurse", false)
		if err != nil {
			return err
		}
		switch kept := c.target[rel].mode == modeSubmodule; {
		case kept && !recurse:
			return fs.SkipDir
		case kept:
			guide = guideRecurse
		case recurse:
			guide = guideNestedRecurse
		}
	}
	c.add(rel+"/", guide, "")
	return fs.SkipDir
}

// saved は、作業ツリーの path にあるファイル rel の中身が、HEAD か取り出すコミットにあることを返す（checkUnsaved の doc）。
// どれとも同じと言えず、比べられなかったものがあれば、その誤りも返す。
func (c *unsavedCheck) saved(ctx context.Context, rel, path string, typ fs.FileMode) (bool, error) {
	target, inTarget := c.target[rel]
	head, inHead := c.head[rel]
	if !inTarget && !inHead {
		return false, nil
	}
	if typ&fs.ModeSymlink != 0 {
		link, err := os.Readlink(path)
		if err != nil {
			return false, err
		}
		same := func(e treeEntry) bool { return e.mode == modeSymlink && blobHash([]byte(link), len(e.oid)) == e.oid }
		return same(target) || same(head), nil
	}
	if !typ.IsRegular() {
		return false, nil // コミットの項目は、通常のファイルか symlink である
	}
	info, err := os.Lstat(path)
	if err != nil {
		return false, err
	}
	var failed error
	for _, e := range slices.Compact([]treeEntry{target, head}) {
		// core.symlinks が false なら、git は symlink を、リンク先を中身にした通常のファイルとして書き出す。
		if !e.isRegular() && e.mode != modeSymlink {
			continue
		}
		if e.isRegular() && !c.ignoreExec && (e.mode == modeExec) != (info.Mode()&0o100 != 0) {
			continue
		}
		same, err := sameBlob(path, info.Size(), e)
		if err != nil {
			return false, err
		}
		if !same && e.isRegular() {
			same, err = c.sameForm(ctx, rel, path, info.Size(), e, inTarget && e == target)
		}
		if same {
			return true, nil
		}
		if err != nil {
			failed = err
		}
	}
	return false, failed
}

// sameBlob は、path の大きさ size のファイルの中身が、e の中身と同じことを返す。
func sameBlob(path string, size int64, e treeEntry) (bool, error) {
	if e.size >= 0 && e.size != size {
		// 開けないファイルは、大きさが違っても比べられないものとして扱う。
		f, err := os.Open(path)
		if err != nil {
			return false, err
		}
		return false, f.Close()
	}
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close() //nolint:errcheck // 読むだけのファイル
	h := newBlobHash(size, len(e.oid))
	if _, err := io.Copy(h, f); err != nil {
		return false, err
	}
	return hex.EncodeToString(h.Sum(nil)) == e.oid, nil
}

// sameForm は、path の大きさ size のファイルの中身が、e の中身を git が書き出しうる形のどれかと同じことを返す。
// prefix が true なら、形の先頭だけのときも true を返す。
// フィルターが失敗したか時間切れのときも、ほかの形と比べ、どれとも違えばその誤り（filterError）を返す。
func (c *unsavedCheck) sameForm(ctx context.Context, rel, path string, size int64, e treeEntry, prefix bool) (bool, error) {
	if size <= maxUndoSize {
		data, err := os.ReadFile(path)
		if err != nil {
			return false, err
		}
		if undo(data, e) {
			return true, nil
		}
	}
	same, ferr := c.sameFiltered(ctx, rel, path, e, prefix)
	if same {
		return true, nil
	}
	args := []string{"cat-file", "blob", e.oid}
	blob, err := c.s.git(ctx, c.src, args...)
	if err != nil {
		return false, &objectError{args: args, err: err}
	}
	for _, form := range writtenForms([]byte(blob), e.oid) {
		same, err := matchFile(path, prefix, func(w io.Writer) error {
			_, err := w.Write(form)
			return err
		})
		if same || err != nil {
			return same, err
		}
	}
	return false, ferr
}

// sameFiltered は、path のファイルの中身が、e の中身を今の属性と設定で書き出す形と同じことを返す。prefix は sameForm と同じである。
// フィルターが失敗したか終わらなければ、filterError を返す。終わらないフィルターがあった後は、フィルターの付いたファイルを比べない。
func (c *unsavedCheck) sameFiltered(ctx context.Context, rel, path string, e treeEntry, prefix bool) (bool, error) {
	if c.stuck {
		if name, err := c.filterName(ctx, rel); err != nil {
			return false, err
		} else if name != "" {
			return false, &filterError{name: name, timeout: c.s.filterTimeout, err: errors.New("終わらないフィルターがあったので、残りのファイルではフィルターを実行しない")}
		}
	}
	fctx, cancel := context.WithTimeout(ctx, c.s.filterTimeout)
	defer cancel()
	same, err := matchFile(path, prefix, func(w io.Writer) error {
		return c.s.runTo(fctx, c.src, nil, w, &bytes.Buffer{}, c.s.opts.Git, "cat-file", "--filters", "--path="+rel, e.oid)
	})
	if err == nil || ctx.Err() != nil {
		return same, err
	}
	name, nerr := c.filterName(ctx, rel)
	if name == "" || nerr != nil {
		// フィルターが原因でなければ、オブジェクトを読めないことなどは、呼び出し側が中身を読むときに分かる。
		return false, nerr
	}
	ferr := &filterError{name: name, err: err}
	if fctx.Err() != nil {
		c.stuck = true
		ferr.timeout = c.s.filterTimeout
	}
	return false, ferr
}

// filterName は、ファイル rel に付いた filter の属性の値を返す。付いていなければ空。
func (c *unsavedCheck) filterName(ctx context.Context, rel string) (string, error) {
	out, err := c.s.git(ctx, c.src, "check-attr", "-z", "filter", "--", rel)
	if err != nil {
		return "", err
	}
	// 出力は、パス、属性の名前、値を NUL で区切ったものである。
	fields := strings.Split(out, "\x00")
	if len(fields) < 3 {
		return "", fmt.Errorf("git check-attr の出力を読めない: %q", out)
	}
	if v := fields[2]; v != "unspecified" && v != "unset" && v != "set" {
		return v, nil
	}
	return "", nil
}

// writtenForms は、中身が blob で名前が oid のファイルを、git が作業ツリーに書き出しうる形のうち、中身だけから決まるものを返す。
// 中身そのもの、改行を CRLF にした形、ident の "$Id$" を展開した形、両方を当てた形である。
//
// ident は、git が展開する値（oid）のときだけに限る。ほかの文字列は、利用者が書いたものでありうる。
// 改行は、すべての行を CRLF にした形に限る。一部の行だけが違うファイルは、利用者が変えたものとして扱う。
func writtenForms(blob []byte, oid string) [][]byte {
	crlf := toCRLF(blob)
	return [][]byte{blob, crlf, expandIdent(blob, oid), expandIdent(crlf, oid)}
}

// toCRLF は、b の LF を CRLF にする。既に CRLF の行は変えない。
func toCRLF(b []byte) []byte {
	return bytes.ReplaceAll(bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n")), []byte("\n"), []byte("\r\n"))
}

// identPlain は、ident の属性の付いたファイルで、git が展開する前の文字列である。
var identPlain = []byte("$Id$")

// identExpanded は、名前が oid のファイルで、git が identPlain を展開した文字列である。
func identExpanded(oid string) []byte { return []byte("$Id: " + oid + " $") }

func expandIdent(b []byte, oid string) []byte {
	return bytes.ReplaceAll(b, identPlain, identExpanded(oid))
}

// undo は、作業ツリーの中身 data が、writtenForms の形のどれかであることを、変換を戻して確かめる。
// git を起動せずに済むように、matchFile より先に使う。改行の混ざった中身など、戻し方の決まらないものでは false を返す。
func undo(data []byte, e treeEntry) bool {
	lf := bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
	expanded := identExpanded(e.oid)
	for _, blob := range [][]byte{lf, bytes.ReplaceAll(data, expanded, identPlain), bytes.ReplaceAll(lf, expanded, identPlain)} {
		if (e.size >= 0 && int64(len(blob)) != e.size) || blobHash(blob, len(e.oid)) != e.oid {
			continue
		}
		if slices.ContainsFunc(writtenForms(blob, e.oid), func(form []byte) bool { return bytes.Equal(form, data) }) {
			return true
		}
	}
	return false
}

// matchFile は、path のファイルの中身が、write の書き出すものと同じことを返す。
// prefix が true なら、write の書き出すものの先頭だけのときも true を返す。
// 大きいファイルを丸ごと読まないように、書き出されるたびに同じ長さだけを読んで比べる。
func matchFile(path string, prefix bool, write func(io.Writer) error) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close() //nolint:errcheck // 読むだけのファイル
	m := &fileMatcher{r: bufio.NewReader(f)}
	if err := write(m); err != nil {
		return false, err
	}
	if m.err != nil || m.differs || (m.ended && !prefix) {
		return false, m.err
	}
	if !m.ended {
		// 書き出されたものはすべて同じだった。ファイルに続きがあれば違う。
		if _, err := m.r.ReadByte(); err == nil {
			return false, nil
		} else if !errors.Is(err, io.EOF) {
			return false, err
		}
	}
	return true, nil
}

// fileMatcher は、書かれたものをファイルの続きと比べる io.Writer である。
type fileMatcher struct {
	r *bufio.Reader
	// differs は、違うところがあったこと、ended は、書かれたものの途中でファイルが終わったこと、err は、ファイルを読めなかったことを表す。
	differs, ended bool
	err            error
	// done は、上のどれかで結果が決まり、続きを比べなくてよいことを表す。
	done bool
	buf  []byte
}

// Write は、結果が決まった後も、書いた側（git）を失敗させないように、すべて受け取る。
func (m *fileMatcher) Write(p []byte) (int, error) {
	if m.done || len(p) == 0 {
		return len(p), nil
	}
	m.buf = slices.Grow(m.buf[:0], len(p))[:len(p)]
	var n int
	n, m.err = io.ReadFull(m.r, m.buf)
	if errors.Is(m.err, io.EOF) || errors.Is(m.err, io.ErrUnexpectedEOF) {
		m.ended, m.err = true, nil
	}
	m.differs = !bytes.Equal(m.buf[:n], p[:n])
	m.done = m.differs || m.ended || m.err != nil
	return len(p), nil
}

// index は、インデックスだけにある中身を確かめる。
// 作業ツリーの変更として見つけたパスは、git add した内容の組へ移す。guideStaged は、作業ツリーの変更の直し方も含む。
func (c *unsavedCheck) index(ctx context.Context) error {
	staged := map[string]bool{}
	err := c.s.eachEntry(ctx, c.src, func(path string, e treeEntry) {
		// マージの衝突の途中では、同じパスの項目が複数ある。
		if e.sameObject(c.target[path]) || e.sameObject(c.head[path]) || staged[path] {
			return
		}
		staged[path] = true
		c.add(path, guideStaged, "")
	}, "ls-files", "--stage", "-z")
	for i, g := range c.found {
		if g.guide == guideChanged {
			c.found[i].paths = slices.DeleteFunc(g.paths, func(path string) bool { return staged[path] })
		}
	}
	return err
}

// newBlobHash は、大きさ size のファイルの git のオブジェクトの名前を計算する hash.Hash を返す。中身は呼び出し側が書く。
// oidLen は名前の桁数で、64 なら SHA-256、ほかは SHA-1 のリポジトリの名前にする。
func newBlobHash(size int64, oidLen int) hash.Hash {
	h := sha1.New() //nolint:gosec // G401: import の注と同じ
	if oidLen == sha256.Size*2 {
		h = sha256.New()
	}
	h.Write(fmt.Appendf(nil, "blob %d\x00", size))
	return h
}

// blobHash は、中身が data のファイルの git のオブジェクトの名前を返す。oidLen は newBlobHash と同じである。
func blobHash(data []byte, oidLen int) string {
	h := newBlobHash(int64(len(data)), oidLen)
	h.Write(data)
	return hex.EncodeToString(h.Sum(nil))
}

// lockFileHint は、git の失敗 err に、src に残った git のロックのファイルの消し方を 1 行目に足して返す。残っていなければ err を返す。
// names は、失敗した git が使うロックのファイルの名前である。
// 取り出しの途中で本体か git が強制終了すると、index.lock が残り、消すまで次の取り出しが失敗し続ける。
// 利用者が動かしている git のロックかもしれないので、自動では消さない（#1055）。
func (s *syncer) lockFileHint(ctx context.Context, src string, err error, names ...string) error {
	if err == nil || ctx.Err() != nil {
		return err
	}
	for _, name := range names {
		// ソースが git worktree のとき、ロックのファイルは、もとのリポジトリの .git の下にあることがある。
		out, perr := s.git(ctx, src, "rev-parse", "--git-path", name)
		if perr != nil {
			continue
		}
		path := strings.TrimSuffix(out, "\n")
		if !filepath.IsAbs(path) {
			path = filepath.Join(src, path)
		}
		if _, serr := os.Lstat(path); serr == nil {
			return fmt.Errorf("git のロックのファイル %s が残っている（前の git が途中で止まったなど）。"+
				"このソースでほかの git が動いていなければ、このファイルを消してから :ext sync をやり直す\n%w", path, err)
		}
	}
	return err
}
