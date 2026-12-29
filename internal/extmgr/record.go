package extmgr

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
)

// sourceRecordFileName は、sourceRecord のファイルの名前である。ソースの .git の直下に置く。git は読まない。
const sourceRecordFileName = "vi-imitation-source.json"

// sourceRecord は、Sync がソースに置いたものの記録である。
// discardSource が、Sync と git clone が置いたものと、利用者が作ったものを見分けるのに使う（#1061）。
//
// 記録は「これは Sync が置いた」ことだけを表し、「取得元に今もある」ことは表さない。
// 参照は名前と指すものの組で持つので、取得元か利用者が後から変えた参照には当たらない。
// 記録が無いか、読めないか、書けなかったものは、利用者のものとみなされる。古い記録が残っても、利用者のものを Sync のものとは取り違えない。
type sourceRecord struct {
	// URL は、Sync が origin に書いた URL である。
	URL string `json:"url,omitempty"`
	// Checkouts は、Sync が最後に取り出したか、取り出そうとしたコミットと、そのときに HEAD が指していた、前に取り出したコミットである。
	// 取得元から来たと確かめたものだけを書く。
	Checkouts []string `json:"checkouts,omitempty"`
	// Refs は、git clone が作ったブランチと、Sync の取得で届いたタグの、参照の名前から、指すオブジェクトの名前への対応である。
	Refs map[string]string `json:"refs,omitempty"`
	// Files は、git clone の直後の userFiles のファイルの、.git からの相対パスから、中身のハッシュ（blobHash）への対応である。
	Files map[string]string `json:"files,omitempty"`
	// Config は、git clone の直後の .git/config の項目（configItems の形）である。
	Config []string `json:"config,omitempty"`
}

// recordable は、src に sourceRecord を書いてよいことを返す。
// 利用者のリポジトリへの symlink と、git worktree のソースには書かない。
func recordable(src string) bool {
	for _, dir := range []string{src, filepath.Join(src, ".git")} {
		if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() {
			return false
		}
	}
	return true
}

// readRecord は、src の記録を読む。無いか、読めなければ、空の記録を返す。
func readRecord(src string) sourceRecord {
	var r sourceRecord
	data, err := os.ReadFile(filepath.Join(src, ".git", sourceRecordFileName))
	if err != nil || json.Unmarshal(data, &r) != nil {
		return sourceRecord{}
	}
	return r
}

// updateRecord は、src の記録を f で変える。変わらなければ書かない。
// 途中で止まっても前の記録が残るように、一時ファイルに書いてから名前を変える。
// 書けなくても、ソースを消すときに残す側になるだけなので、誤りにしない。
func updateRecord(src string, f func(r *sourceRecord)) {
	if !recordable(src) {
		return
	}
	r := readRecord(src)
	old := r
	old.Refs = maps.Clone(r.Refs)
	if r.Refs == nil {
		r.Refs = map[string]string{}
	}
	f(&r)
	if len(r.Refs) == 0 {
		r.Refs = nil
	}
	if reflect.DeepEqual(old, r) {
		return
	}
	data, err := json.Marshal(r)
	if err != nil {
		return
	}
	path := filepath.Join(src, ".git", sourceRecordFileName)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
	}
}

// recordClone は、取得元 repo からの git clone が終わったばかりのソース src に、そのときのブランチ、タグ、設定、フックを記録する。
// src には、まだ利用者のものが無いことを、呼び出し側が保証する。
func (s *syncer) recordClone(ctx context.Context, src, repo string) {
	refs, err := s.listRefs(ctx, src)
	if err != nil {
		return
	}
	config, err := s.configItems(ctx, src)
	if err != nil {
		return
	}
	files := map[string]string{}
	err = userFiles(filepath.Join(src, ".git"), func(rel, hash string) { files[rel] = hash })
	if err != nil {
		return
	}
	updateRecord(src, func(r *sourceRecord) {
		*r = sourceRecord{URL: repo, Refs: map[string]string{}, Files: files, Config: config}
		for _, ref := range refs {
			if !strings.HasPrefix(ref.name, "refs/remotes/") {
				r.Refs[ref.name] = ref.oid
			}
		}
	})
}

// recordTags は、git fetch --tags が成功した直後のソース src に、その取得で届いたタグを記録する。before は、取得の前の参照である。
//
// git fetch は、取得元のすべてのタグを FETCH_HEAD に書く。そのうち、取得の前から同じものを指していて、記録に無いタグは、
// 利用者が作って取得元へ送ったものかもしれないので、記録しない。
func recordTags(src string, before []gitRef) {
	data, err := os.ReadFile(filepath.Join(src, ".git", "FETCH_HEAD"))
	if err != nil {
		return
	}
	had := map[string]string{}
	for _, ref := range before {
		had[ref.name] = ref.oid
	}
	updateRecord(src, func(r *sourceRecord) {
		for line := range strings.Lines(string(data)) {
			// 各行は「<オブジェクトの名前>\t<not-for-merge か空>\ttag '<名前>' of <URL>」の形である。
			fields := strings.SplitN(strings.TrimSuffix(line, "\n"), "\t", 3)
			if len(fields) != 3 || !fullHash.MatchString(fields[0]) {
				continue
			}
			rest, ok := strings.CutPrefix(fields[2], "tag '")
			i := strings.LastIndex(rest, "' of ")
			if !ok || i < 0 {
				continue
			}
			if name := "refs/tags/" + rest[:i]; had[name] != fields[0] {
				r.Refs[name] = fields[0]
			}
		}
	})
}

// recordCheckout は、これから取り出すコミット commit を、取得元から来たと確かめられれば記録する。確かめられなければ記録しない。
// fetched は、commit を名指しした取得で届いたことを表す。
//
// 利用者は、ソースで作ったコミットのハッシュを version に書ける。これを Sync の取り出しとして記録すると、
// ソースを消すときに利用者のコミットを失うので、確かめてから書く。
func (s *syncer) recordCheckout(ctx context.Context, src, commit string, fetched bool) {
	if !recordable(src) {
		return
	}
	if !fetched {
		refs, err := s.listRefs(ctx, src)
		if err == nil {
			fetched, err = s.reachesOrigin(ctx, src, refs, commit)
		}
		moves, lerr := s.headMoves(ctx, src, commit)
		if err != nil || lerr != nil || moves.created {
			fetched = false
		}
	}
	head := s.commitOf(ctx, src, "HEAD")
	updateRecord(src, func(r *sourceRecord) {
		// 取り出しの前に失敗すると、HEAD は前に取り出したコミットのままになる。
		kept := slices.DeleteFunc(slices.Clone(r.Checkouts), func(c string) bool { return c != head || c == commit })
		r.Checkouts = nil
		if fetched {
			r.Checkouts = []string{commit}
		}
		r.Checkouts = append(r.Checkouts, kept...)
	})
}

// gitRef は、1 つの参照である。
type gitRef struct {
	// name は "refs/" で始まる名前、oid は指すオブジェクトの名前である。
	name, oid string
}

// listRefs は、src のすべての参照を名前の順に返す。
// 壊れた参照があると、git は警告を出して読み飛ばし、終了コード 0 を返す。見落とさないように、警告があれば誤りにする。
func (s *syncer) listRefs(ctx context.Context, src string) ([]gitRef, error) {
	var stdout, stderr bytes.Buffer
	err := s.runTo(ctx, src, nil, &stdout, &stderr, s.opts.Git, "for-each-ref", "--format=%(objectname) %(refname)")
	if err != nil {
		return nil, err
	}
	if msg := strings.TrimSpace(stderr.String()); msg != "" {
		return nil, errors.New(msg)
	}
	var refs []gitRef
	for line := range strings.Lines(stdout.String()) {
		oid, name, ok := strings.Cut(strings.TrimSuffix(line, "\n"), " ")
		if !ok {
			return nil, fmt.Errorf("git for-each-ref の出力を読めない: %q", line)
		}
		refs = append(refs, gitRef{name: name, oid: oid})
	}
	return refs, nil
}

// reachesOrigin は、commit が、origin の追跡のブランチか、Sync の取得で届いたタグから辿れることを返す。refs は、src のすべての参照である。
// 利用者が取得元へ送ったコミットも辿れるので、これだけでは、取得元から来たことにならない（headMoves）。
func (s *syncer) reachesOrigin(ctx context.Context, src string, refs []gitRef, commit string) (bool, error) {
	record := readRecord(src)
	var input strings.Builder
	input.WriteString(commit + "\n")
	for _, ref := range refs {
		if strings.HasPrefix(ref.name, "refs/remotes/origin/") || strings.HasPrefix(ref.name, "refs/tags/") && record.Refs[ref.name] == ref.oid {
			input.WriteString("^" + ref.oid + "\n")
		}
	}
	var stdout bytes.Buffer
	// 置き換えの参照（refs/replace/）は、辿り方を変えるので使わせない。
	err := s.runInput(ctx, src, strings.NewReader(input.String()), nil, &stdout, &bytes.Buffer{}, s.opts.Git, "--no-replace-objects", "rev-list", "--max-count=1", "--stdin")
	return err == nil && stdout.Len() == 0, err
}

// headMoves は、HEAD の reflog から分かる、HEAD が 1 つのコミットへ動いた操作の種類である。
type headMoves struct {
	// arrived は、既にあるコミットを取り出した操作があること、created は、このソースでコミットを作った操作（分からないものを含む）があることを表す。
	arrived, created bool
}

// headMoves は、src の HEAD が commit へ動いた操作を調べる。
func (s *syncer) headMoves(ctx context.Context, src, commit string) (headMoves, error) {
	entries, err := s.reflog(ctx, src, "HEAD")
	var m headMoves
	for _, e := range entries {
		switch {
		case e.commit != commit:
		case strings.HasPrefix(e.message, "checkout: moving "), strings.HasPrefix(e.message, "clone: from "),
			strings.HasPrefix(e.message, "reset: moving "), strings.HasSuffix(e.message, ": Fast-forward"):
			m.arrived = true
		default:
			m.created = true
		}
	}
	return m, err
}

// reflogEntry は、reflog の 1 行である。
type reflogEntry struct {
	// commit は動いた先のコミット、message は操作の説明（"commit: ..." など）である。
	commit, message string
}

// reflog は、参照 ref の reflog を新しい順に返す。reflog が無ければ空である。
func (s *syncer) reflog(ctx context.Context, src, ref string) ([]reflogEntry, error) {
	out, err := s.git(ctx, src, "--no-replace-objects", "log", "--walk-reflogs", "--no-show-signature", "--format=%H %gs", ref, "--")
	if err != nil {
		return nil, err
	}
	var entries []reflogEntry
	for line := range strings.Lines(out) {
		commit, message, _ := strings.Cut(strings.TrimSuffix(line, "\n"), " ")
		entries = append(entries, reflogEntry{commit, message})
	}
	return entries, nil
}

// configItems は、src の .git/config の項目を「<名前>\n<値>」の形で返す。include の先は読まない。
func (s *syncer) configItems(ctx context.Context, src string) ([]string, error) {
	out, err := s.git(ctx, src, "config", "--local", "--no-includes", "-z", "--list")
	if err != nil || out == "" {
		return nil, err
	}
	return strings.Split(strings.TrimSuffix(out, "\x00"), "\x00"), nil
}

// userFiles は、gitDir のファイルのうち、利用者が書くフックと、info/exclude、info/attributes を、
// gitDir からの相対パスと中身のハッシュで f へ渡す。git が置く見本のフックと、注釈だけのファイルは渡さない。
func userFiles(gitDir string, f func(rel, hash string)) error {
	for _, top := range []string{"hooks", "info/exclude", "info/attributes"} {
		err := filepath.WalkDir(filepath.Join(gitDir, filepath.FromSlash(top)), func(p string, e fs.DirEntry, err error) error {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			if err != nil || e.IsDir() {
				return err
			}
			rel, err := filepath.Rel(gitDir, p)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			if strings.HasSuffix(rel, ".sample") || top != "hooks" && onlyLines(p, commentLine) {
				return nil
			}
			if !e.Type().IsRegular() {
				link, _ := os.Readlink(p) // symlink でなければ空。ソケットなどは、開くと待つことがある
				f(rel, "-> "+link)
				return nil
			}
			data, err := os.ReadFile(p) //nolint:gosec // G122: 中身のハッシュを計算するだけで、書き換えない
			if err != nil {
				return err
			}
			f(rel, blobHash(data, 40))
			return nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}
