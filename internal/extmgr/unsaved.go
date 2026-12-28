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
	maxUnsavedShown = 5
	// defaultFilterTimeout は、syncer.filterTimeout の既定である（仮）。
	//
	// フィルター（git の filter の属性の付いたファイルを変換するコマンド）は、入力を待つなどで終わらないことがある。
	// :ext sync は、終わるまで次の :ext sync を受け付けないので、上限を付ける。
	// 変換のある 3,000 ファイルで git を 1 回ずつ起動したときが約 5 秒だった（2026-12-29、PR #1060 のレビュー）ので、その 10 倍余りにした。
	defaultFilterTimeout = time.Minute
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
//   - 確かめてから checkout がファイルを書き換えるまでの間に、ほかのプロセスが書いた変更は守れない。
//     間を短くするために、呼び出し側は checkout の直前に呼ぶ
//
// フィルターが filterTimeout の間に終わらなければ、比べられないものとして誤りにする。
func (s *syncer) checkUnsaved(ctx context.Context, src, commit string) error {
	top, err := s.git(ctx, src, "rev-parse", "--show-toplevel")
	if err != nil {
		return err
	}
	if !sameDir(strings.TrimSuffix(top, "\n"), src) {
		return fmt.Errorf("ソース %s の git の設定（core.worktree など）が別の作業ツリー %s を指すので、取り出さない", src, strings.TrimSpace(top))
	}
	filterCtx, cancel := context.WithTimeout(ctx, s.filterTimeout)
	defer cancel()
	c := unsavedCheck{s: s, src: src, filterCtx: filterCtx, seen: map[string]bool{}}
	// filepath.WalkDir は、根が symlink だと中をたどらない。
	if c.root, err = filepath.EvalSymlinks(src); err != nil {
		return err
	}
	if c.target, err = s.tree(ctx, src, commit); err != nil {
		return err
	}
	// 取得したばかりのソースの HEAD は、コミットを指さないことがある。このときは commit とだけ比べる。
	if s.commitOf(ctx, src, "HEAD") != "" {
		if c.head, err = s.tree(ctx, src, "HEAD"); err != nil {
			return err
		}
	}
	fileMode, err := s.configBool(ctx, src, "core.fileMode", true)
	if err != nil {
		return err
	}
	c.ignoreExec = !fileMode

	if err := c.walk(ctx); err != nil {
		return err
	}
	if err := c.index(ctx); err != nil {
		return err
	}
	if len(c.found) == 0 {
		return nil
	}
	return c.report()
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
	// filterCtx は、git のフィルターを待つ上限の付いた context である。
	filterCtx context.Context //nolint:containedctx // 1 回の checkUnsaved の間だけ使う
	// head と target は、HEAD と、これから取り出すコミットの項目である。
	head, target map[string]treeEntry
	// ignoreExec は、実行の許可属性を比べないことを表す（core.fileMode が false）。
	ignoreExec bool
	// found は、消えるものを誤りの文に並べる形にしたもの、seen は、そのうち作業ツリーで見つけたパスである。
	found []string
	seen  map[string]bool
	// files、nested、staged は、消えるものに、作業ツリーのファイル、移すか消すしかない入れ子の git リポジトリ、git add した内容があることを表す。
	files, nested, staged bool
	// recurse は、消えるものに、submodule.recurse が有効な submodule があることを表す。
	recurse bool
}

// add は、消えるもの path を足す。path には空白や改行があるので、引用符で囲む。
func (c *unsavedCheck) add(path, reason string) {
	text := fmt.Sprintf("%q", path)
	if reason != "" {
		text += "（" + reason + "）"
	}
	c.found = append(c.found, text)
	c.seen[path] = true
}

// addFile は、作業ツリーのファイル path を足す。
func (c *unsavedCheck) addFile(path, reason string) {
	c.files = true
	c.add(path, reason)
}

// report は、消えるものの例と、続ければ次の :ext sync で更新できる直し方を書いた誤りを返す。
func (c *unsavedCheck) report() error {
	shown := strings.Join(c.found[:min(len(c.found), maxUnsavedShown)], "、")
	if rest := len(c.found) - maxUnsavedShown; rest > 0 {
		shown += fmt.Sprintf(" ほか %d 件", rest)
	}
	var guide string
	if c.recurse {
		// 有効なまま submodule のディレクトリを移すか消すと、次の git fetch が失敗する。
		guide = "ソースのディレクトリで git config submodule.recurse false を実行する。"
	}
	switch {
	case c.staged:
		// インデックスの内容は、ファイルを移すか消しても残る。
		guide += "残すものはブランチを作ってコミットする。コミットしないものは、git add した内容があるので、" +
			"ソースのディレクトリで git reset を実行してから、残った変更を別の場所へ移すか消す。その後で :ext sync をやり直す"
	case c.files:
		guide += "残すものはブランチを作ってコミットするか別の場所へ移し、要らないものは消してから、:ext sync をやり直す"
	case c.nested:
		guide += "入れ子の git リポジトリを別の場所へ移すか消してから、:ext sync をやり直す"
	default:
		guide += "その後で :ext sync をやり直す"
	}
	return fmt.Errorf("ソース %s に、更新すると消える変更がある: %s。%s", c.src, shown, guide)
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
			c.addFile(rel, "読めない: "+reason(err))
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
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case saved:
		case errors.Is(err, context.DeadlineExceeded):
			c.addFile(rel, fmt.Sprintf("比べられない: git のフィルターが %v 以内に終わらない", c.s.filterTimeout))
		case err != nil:
			c.addFile(rel, "比べられない: "+reason(err))
		default:
			c.addFile(rel, "")
		}
		return nil
	})
}

// nestedRepo は、入れ子の git リポジトリのディレクトリ rel を確かめる。中はたどらないので、誤りのほかは fs.SkipDir を返す。
func (c *unsavedCheck) nestedRepo(ctx context.Context, rel string) error {
	if c.head[rel].mode == modeSubmodule {
		recurse, err := c.s.configBool(ctx, c.src, "submodule.recurse", false)
		if err != nil {
			return err
		}
		kept := c.target[rel].mode == modeSubmodule
		if kept && !recurse {
			return fs.SkipDir
		}
		c.recurse = c.recurse || recurse
		if kept {
			c.add(rel+"/", "submodule.recurse が有効なので、取り出しが submodule の中の変更を消す")
			return fs.SkipDir
		}
	}
	c.nested = true
	c.add(rel+"/", "入れ子の git リポジトリなので、コミットでは残せない")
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
		return false, errors.New("通常のファイルでも symlink でもない")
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
// フィルターが失敗したか時間切れのときも、ほかの形と比べ、どれとも違えばその誤りを返す。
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
	same, ferr := matchFile(path, prefix, func(w io.Writer) error {
		return c.s.runTo(c.filterCtx, c.src, nil, w, &bytes.Buffer{}, c.s.opts.Git, "cat-file", "--filters", "--path="+rel, e.oid)
	})
	if same {
		return true, nil
	}
	blob, err := c.s.git(ctx, c.src, "cat-file", "blob", e.oid)
	if err != nil {
		return false, err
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

// index は、インデックスだけにある中身を確かめる。作業ツリーで見つけたパスは、重ねて足さない。
func (c *unsavedCheck) index(ctx context.Context) error {
	return c.s.eachEntry(ctx, c.src, func(path string, e treeEntry) {
		if e.sameObject(c.target[path]) || e.sameObject(c.head[path]) {
			return
		}
		c.staged = true
		if !c.seen[path] {
			c.add(path, "git add した内容")
		}
	}, "ls-files", "--stage", "-z")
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

// lockFileHint は、取り出しの失敗 err に、src に残った git のロックのファイルの消し方を 1 行目に足して返す。残っていなければ err を返す。
// 取り出しの途中で本体か git が強制終了すると、index.lock が残り、消すまで次の取り出しが失敗し続ける。
// 利用者が動かしている git のロックかもしれないので、自動では消さない（#1055）。
func lockFileHint(src string, err error) error {
	for _, name := range []string{"index.lock", "HEAD.lock"} {
		path := filepath.Join(src, ".git", name)
		if _, serr := os.Lstat(path); serr == nil {
			return fmt.Errorf("git のロックのファイル %s が残っている（前の取り出しが途中で止まったなど）。"+
				"このソースでほかの git が動いていなければ、このファイルを消してから :ext sync をやり直す\n%w", path, err)
		}
	}
	return err
}
