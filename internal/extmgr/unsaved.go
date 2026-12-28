package extmgr

import (
	"bytes"
	"context"
	"crypto/sha1" //nolint:gosec // G505: git のオブジェクトの名前（SHA-1）を計算する。改竄の検出には使わない
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// maxUnsavedShown は、checkUnsaved の誤りに並べるファイルの数の上限である。
const maxUnsavedShown = 5

// treeEntry は、コミットのツリーかインデックスの 1 つの項目の、種類とオブジェクトの名前である。
type treeEntry struct {
	// mode は、"100644"、"100755"、"120000"（symlink）、"160000"（submodule）のどれかである。
	mode string
	oid  string
}

// isRegular は、e が通常のファイルであることを返す。
func (e treeEntry) isRegular() bool { return strings.HasPrefix(e.mode, "100") }

// checkUnsaved は、src の作業ツリーをコミット commit にすると、今のコミット（HEAD）にも commit にも無い中身が消えるときに、
// 消えるものの例と直し方を書いた誤りを返す。src は変えない（#1055）。
//
// 作業ツリーの各ファイルは、同じパスのファイルが HEAD か commit にあり、次のどれかに当たれば、消えてもよい。
// どれにも当たらないものと、読めないか比べられないものがあれば、誤りにする。
//
//   - 中身が、コミットの中身か、それを git が作業ツリーに書き出す形（改行の変換と smudge のフィルターを通したもの）と同じ
//   - 中身が、commit の中身を書き出す形の先頭だけ（空を含む）。取り出しの途中で git が止まると、この形のファイルが残る
//
// 作業ツリーに無いファイルは、消える中身が無いので問わない。取り出しの途中で止まったソースのファイルは、無いか、上のどれかに当たるので、
// 中断の記録を持たなくても、次の :ext sync が取り出し直せる。利用者がファイルを消したか途中で切り詰めた変更も、区別せずに元に戻す。
// 止まった取り出しと違うコミットを次に取り出すときは、止まった取り出しのファイルがどちらのコミットにも無く、誤りになることがある。
//
// インデックスの各項目は、同じパスで同じ中身のものが HEAD か commit に無ければ、誤りにする（git add した後に作業ツリーを変えたもの）。
//
// 次の点は、消えうるものを見落とさないために、git status を使わずに決めている。
//
//   - ファイルは、ディレクトリをたどって探す。git status の結果は、利用者の設定（status.showUntrackedFiles、core.excludesFile など）と、
//     インデックスの assume-unchanged と skip-worktree の印で変わる
//   - 中身は、clean のフィルターを通さずに比べる。フィルターが捨てる部分だけを利用者が変えると、通した後の中身は同じになる
//   - 入れ子の git リポジトリ（取り出した submodule を含む）は、中身を比べずに誤りにする
//   - 実行の許可属性だけの違いも、誤りにする（core.fileMode が false のときを除く）。取り出しは許可属性も元に戻す
//   - core.worktree などで git の作業ツリーが src と違えば、誤りにする。git はそちらを書き換える
//
// コミットに .gitattributes の変更だけがあり、取り出した後のファイルの改行が古いままのときなど、利用者が変えていなくても誤りになることがある。
// 並べたファイルを消せば、次の :ext sync は続きから進む。
//
// この関数が確かめてから checkout がファイルを書き換えるまでの間に、ほかのプロセスが書いた変更は守れない。
// 間を短くするために、呼び出し側は checkout の直前に呼ぶ。
func (s *syncer) checkUnsaved(ctx context.Context, src, commit string) error {
	top, err := s.git(ctx, src, "rev-parse", "--show-toplevel")
	if err != nil {
		return err
	}
	if !sameDir(strings.TrimSuffix(top, "\n"), src) {
		return fmt.Errorf("ソース %s の git の設定（core.worktree など）が別の作業ツリー %s を指すので、取り出さない", src, strings.TrimSpace(top))
	}
	c := unsavedCheck{s: s, src: src, seen: map[string]bool{}}
	if c.target, err = s.entries(ctx, src, "ls-tree", "-r", "-z", "--full-tree", commit); err != nil {
		return err
	}
	// 取得したばかりのソースの HEAD は、コミットを指さないことがある。このときは commit とだけ比べる。
	if s.commitOf(ctx, src, "HEAD") != "" {
		if c.head, err = s.entries(ctx, src, "ls-tree", "-r", "-z", "--full-tree", "HEAD"); err != nil {
			return err
		}
	}
	// 設定が無ければ git は失敗を返す。このときの既定は true である。
	mode, err := s.git(ctx, src, "config", "--bool", "core.fileMode")
	c.ignoreExec = err == nil && strings.TrimSpace(mode) == "false"

	if err := c.walk(ctx); err != nil {
		return err
	}
	if err := c.index(ctx); err != nil {
		return err
	}
	if len(c.found) == 0 {
		return nil
	}
	shown := strings.Join(c.found[:min(len(c.found), maxUnsavedShown)], "、")
	if rest := len(c.found) - maxUnsavedShown; rest > 0 {
		shown += fmt.Sprintf(" ほか %d 件", rest)
	}
	return fmt.Errorf("ソース %s に、更新すると消える変更がある: %s。"+
		"残すものはブランチを作ってコミットするか別の場所へ移し、要らないものは消してから、:ext sync をやり直す", src, shown)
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

// entries は、git ls-tree -z か git ls-files --stage -z を実行し、項目をパスごとに返す。
// どちらの出力も、タブの前の 1 つ目の語が種類で、オブジェクトの名前は 40 桁か 64 桁の 16 進数である。
// 同じパスの項目が複数あるとき（マージの衝突の途中のインデックス）は使えないので、インデックスは eachEntry で読む。
func (s *syncer) entries(ctx context.Context, src string, args ...string) (map[string]treeEntry, error) {
	m := map[string]treeEntry{}
	err := s.eachEntry(ctx, src, func(path string, e treeEntry) { m[path] = e }, args...)
	return m, err
}

// eachEntry は、entries と同じ出力の項目を、出力の順に f へ渡す。読めない行があれば誤りを返す。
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
		f(path, treeEntry{mode: canonicalMode(fields[0]), oid: fields[i]})
	}
	return nil
}

// canonicalMode は、通常のファイルの種類を、git がインデックスに入れるときと同じく "100644" か "100755" にそろえる。
// 古いコミットのツリーには "100664" などがある。
func canonicalMode(mode string) string {
	if len(mode) != 6 || !strings.HasPrefix(mode, "100") {
		return mode
	}
	if (mode[3]-'0')&1 != 0 {
		return "100755"
	}
	return "100644"
}

// unsavedCheck は、1 回の checkUnsaved の状態である。
type unsavedCheck struct {
	s   *syncer
	src string
	// head と target は、HEAD と、これから取り出すコミットの項目である。
	head, target map[string]treeEntry
	// ignoreExec は、実行の許可属性を比べないことを表す（core.fileMode が false）。
	ignoreExec bool
	// found は、消えるものを誤りの文に並べる形にしたもの、seen は、そのうち作業ツリーで見つけたパスである。
	found []string
	seen  map[string]bool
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

// walk は、作業ツリーのファイルを確かめる。空のディレクトリには消える中身が無いので問わない。
func (c *unsavedCheck) walk(ctx context.Context) error {
	return filepath.WalkDir(c.src, func(path string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		rel, rerr := filepath.Rel(c.src, path)
		if rerr != nil {
			return rerr
		}
		rel = filepath.ToSlash(rel)
		switch {
		case err != nil:
			c.add(rel, "読めない: "+reason(err))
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
				c.add(rel+"/", "入れ子の git リポジトリ")
				return fs.SkipDir
			}
			return nil
		}
		saved, err := c.saved(ctx, rel, d.Type())
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case saved:
		case err != nil:
			c.add(rel, "比べられない: "+reason(err))
		default:
			c.add(rel, "")
		}
		return nil
	})
}

// saved は、作業ツリーのファイル rel の中身が、HEAD か取り出すコミットにあることを返す（checkUnsaved の doc）。
// どれとも同じと言えず、比べられなかったものがあれば、その誤りも返す。
func (c *unsavedCheck) saved(ctx context.Context, rel string, typ fs.FileMode) (bool, error) {
	target, inTarget := c.target[rel]
	head, inHead := c.head[rel]
	if !inTarget && !inHead {
		return false, nil
	}
	path := filepath.Join(c.src, filepath.FromSlash(rel))
	if typ&fs.ModeSymlink != 0 {
		link, err := os.Readlink(path)
		if err != nil {
			return false, err
		}
		same := func(e treeEntry) bool { return e.mode == "120000" && blobHash([]byte(link), len(e.oid)) == e.oid }
		return same(target) || same(head), nil
	}
	if !typ.IsRegular() {
		return false, errors.New("通常のファイルでも symlink でもない")
	}
	info, err := os.Lstat(path)
	if err != nil {
		return false, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	var failed error
	for _, e := range slices.Compact([]treeEntry{target, head}) {
		if !e.isRegular() {
			// core.symlinks が false なら、git は symlink を、リンク先を中身にした通常のファイルとして書き出す。
			if e.mode == "120000" && blobHash(data, len(e.oid)) == e.oid {
				return true, nil
			}
			continue
		}
		if !c.ignoreExec && (e.mode == "100755") != (info.Mode()&0o100 != 0) {
			continue
		}
		if blobHash(data, len(e.oid)) == e.oid {
			return true, nil
		}
		out, err := c.s.git(ctx, c.src, "cat-file", "--filters", "--path="+rel, e.oid)
		if err != nil {
			failed = err
			continue
		}
		if out == string(data) || (inTarget && e == target && bytes.HasPrefix([]byte(out), data)) {
			return true, nil
		}
	}
	return false, failed
}

// index は、インデックスだけにある中身を確かめる。作業ツリーで見つけたパスは、重ねて足さない。
func (c *unsavedCheck) index(ctx context.Context) error {
	return c.s.eachEntry(ctx, c.src, func(path string, e treeEntry) {
		if e != c.target[path] && e != c.head[path] && !c.seen[path] {
			c.add(path, "git add した内容")
		}
	}, "ls-files", "--stage", "-z")
}

// blobHash は、中身が data のファイルの git のオブジェクトの名前を返す。
// size は名前の桁数で、64 なら SHA-256、ほかは SHA-1 のリポジトリの名前にする。
func blobHash(data []byte, size int) string {
	h := sha1.New() //nolint:gosec // G401: import の注と同じ
	if size == sha256.Size*2 {
		h = sha256.New()
	}
	h.Write(fmt.Appendf(nil, "blob %d\x00", len(data)))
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
