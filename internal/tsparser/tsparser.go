// Package tsparser は、tree-sitter の文法（パーサ）を、利用者の手元で git で取得し、C コンパイラで共有ライブラリにビルドし、
// dlopen で読み込む（要件定義 FR-142。基本設計 6.1 の「利用者の設定に並べたパーサ」）。
//
// tree-sitter の拡張機能（cmd/vi-imitation-ext-treesitter）が、設定に並べた言語のパーサに使っていた仕組みを、
// markdown の描画の拡張機能（cmd/vi-imitation-ext-markdown。FR-357）でも使うために移した（#522。2026-12-04 のオーナーの裁定、#521）。
// 振る舞いは移す前と同じである。拡張機能ごとの決め（置き場所、ロックファイルの名前、進み具合の表題、読み込んだ文法の使い方）は、
// 拡張機能が Env と Preparer に入れる。
//
// 置き場所は次のとおりである（Env.DataDir を D とする）。
//
//   - D/src/<名前>/: git で取得したソース（extmgr.Checkout）。使う 1 コミットだけを取得し、履歴は取得しない（#611）。
//     中身の欠けたソースを取得し直す間だけ、隣に .refetch-<名前>/ ができる
//   - D/parsers/<名前>/<鍵>/: ビルドしたもの。parser.so（共有ライブラリ）、highlights.scm（ハイライトのクエリ）、build.json（BuildInfo）を置く。
//     Spec.Folds があれば folds.scm（折りたたみのクエリ）も置く。鍵は、コミットと path と queries と folds から作る（BuildKey）
//   - D/lock: 取得とビルドを、別の本体（端末多重化ソフトの window ごとの server）の拡張機能と 1 つずつにする flock のファイル
//   - Env.LockPath: 取得したコミットのロックファイル（Lock）
//
// 同じパーサを 2 回目からは、ロックファイルの記録が spec の repo と version に合い、その記録のコミットの鍵のディレクトリがあれば、
// git も C コンパイラも起動せずに読み込む。
//
// このパッケージは cgo（dlopen）を使うので、cgo を使う拡張機能だけが import する。本体（server）は import しない。
package tsparser

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/extmgr"
)

// lockVersion は、パーサのロックファイルの形式の版である。
const lockVersion = 1

// FetchTimeout と BuildTimeout は、1 つのパーサの取得（git）とビルド（C コンパイラ）の待ちの上限の既定である。
const (
	FetchTimeout = 10 * time.Minute
	BuildTimeout = 10 * time.Minute
)

// Env は、パーサを用意するときの置き場所と、子プロセスの設定である。
type Env struct {
	// DataDir は、取得したソースとビルドしたものを置くディレクトリである。
	DataDir string
	// LockPath は、パーサのロックファイルのパスである。
	LockPath string
	// Err は、置き場所を決められなかった理由である。nil でなければ、パーサを用意しようとしたときにこの誤りで失敗する。
	Err error
	// Git は、git の実行ファイルの名前かパスである。空なら "git" である。
	Git string
	// Env は、git と C コンパイラの子プロセスに、拡張機能の環境変数に足して渡す環境変数である。
	Env []string
	// FetchTimeout と BuildTimeout は、取得とビルドの待ちの上限である。
	FetchTimeout, BuildTimeout time.Duration
}

// QuerySource は、ハイライトか折りたたみのクエリの 1 つのファイルである（FR-328）。
type QuerySource struct {
	// Parser は、ファイルを持つパーサの名前である。空なら、このパーサ自身のリポジトリである。
	Parser string
	// File は、そのパーサのリポジトリの中の相対パスである。
	File string
}

// String は、誤りの文言とビルドの鍵に使う表記（"file" か "parser:file"）を返す。
func (q QuerySource) String() string {
	if q.Parser == "" {
		return q.File
	}
	return q.Parser + ":" + q.File
}

// Spec は、用意する 1 つのパーサである。
type Spec struct {
	// Name は、パーサの名前である。置き場所のディレクトリの名前と、ロックファイルの記録の名前になる。
	Name string
	// Repo と Version は、取得元の git のリポジトリと版（タグ、ブランチ、コミットのハッシュ）である（extmgr.Checkout に渡す）。
	Repo, Version string
	// Path は、src/parser.c のある src/ の親のディレクトリの、リポジトリの中の相対パスである。空ならリポジトリの最上位である。
	Path string
	// Queries は、ハイライトのクエリのファイルの列である。空なら、Path の下の queries/highlights.scm、無ければリポジトリの最上位のものを使う。
	Queries []QuerySource
	// Folds は、折りたたみのクエリのファイルの列である（FR-511）。空なら、パーサのリポジトリからは読まない。
	// 読めなくても用意の失敗にはせず、理由を Built.FoldsErr で返す。
	Folds []QuerySource
}

// Inherits は、spec のクエリ（Queries、Folds の順）が継ぐほかのパーサの名前を、初めて出てきた順に重ねずに返す。
func (spec Spec) Inherits() []string {
	var names []string
	for _, q := range slices.Concat(spec.Queries, spec.Folds) {
		if q.Parser != "" && !slices.Contains(names, q.Parser) {
			names = append(names, q.Parser)
		}
	}
	return names
}

// foldsOnly は、パーサ name のファイルを、折りたたみのクエリだけが継ぐかを返す。
func (spec Spec) foldsOnly(name string) bool {
	return !slices.ContainsFunc(spec.Queries, func(q QuerySource) bool { return q.Parser == name })
}

// Lock は、パーサのロックファイルの内容である（仮）。
// 形は extmgr のロックファイル（extensions.lock.json）と同じ考え方で、名前の順に 2 文字の字下げで書く。
//
//	{
//	  "version": 1,
//	  "parsers": {
//	    "python": {
//	      "repo": "https://github.com/tree-sitter/tree-sitter-python",
//	      "version": "v0.25.0",
//	      "commit": "0123456789abcdef0123456789abcdef01234567"
//	    }
//	  }
//	}
type Lock struct {
	Version int                         `json:"version"`
	Parsers map[string]extmgr.LockEntry `json:"parsers"`
}

// fullCommit は、ロックファイルに書くコミットのハッシュ（40 桁か 64 桁）である。
var fullCommit = regexp.MustCompile(`^(?:[0-9a-f]{40}|[0-9a-f]{64})$`)

// ReadLock は、path のロックファイルを読む。無ければ空の記録を返す。
// 読めないとき、形と版が違うとき、コミットの形が違うときは誤りを返す。そのときはロックファイルを書き換えない。
func ReadLock(path string) (Lock, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Lock{Version: lockVersion, Parsers: map[string]extmgr.LockEntry{}}, nil
	}
	if err != nil {
		return Lock{}, fmt.Errorf("ロックファイルを読めない: %w", err)
	}
	var l Lock
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&l); err != nil {
		return Lock{}, fmt.Errorf("ロックファイル %s を読めない: %w", path, err)
	}
	if l.Version != lockVersion {
		return Lock{}, fmt.Errorf("ロックファイル %s の形式の版 %d を読めない（読めるのは %d）", path, l.Version, lockVersion)
	}
	if l.Parsers == nil {
		l.Parsers = map[string]extmgr.LockEntry{}
	}
	for name, e := range l.Parsers {
		if !fullCommit.MatchString(e.Commit) {
			return Lock{}, fmt.Errorf("ロックファイル %s の %s の commit %q は 40 桁か 64 桁の小文字の 16 進数にする", path, name, e.Commit)
		}
	}
	return l, nil
}

// writeLock は、l を path に書く（extmgr.WriteLockFile。symlink ならリンク先を書き換える）。
func writeLock(path string, l Lock) error {
	data, err := json.MarshalIndent(l, "", "  ")
	if err != nil {
		return err
	}
	return extmgr.WriteLockFile(path, append(data, '\n'), len(l.Parsers) > 0)
}

// BuildInfo は、ビルドしたディレクトリの build.json の内容である。読み込むときに、ソースを見ずに文法の関数の名前を知るのに使う。
type BuildInfo struct {
	Repo   string `json:"repo"`
	Commit string `json:"commit"`
	// Symbol は、文法の TSLanguage を返す関数の名前（tree_sitter_<文法の名前>）である。
	Symbol string `json:"symbol"`
}

// 置き場所の中のファイルの名前である。
const (
	LibraryFileName    = "parser.so"
	HighlightsFileName = "highlights.scm"
	FoldsFileName      = "folds.scm"
	buildInfoFileName  = "build.json"
)

// symbolPrefix は、文法の TSLanguage を返す関数の名前の、文法の名前の前の部分である。
const symbolPrefix = "tree_sitter_"

// Built は、ビルドしたものを読み込んだ結果である。
type Built struct {
	// Name は、文法の名前（src/grammar.json の name）である。利用者が付けたパーサの名前（Spec.Name）とは違うことがある。
	Name string
	// Grammar は、文法の TSLanguage へのポインターである（go-tree-sitter の NewLanguage に渡す）。
	Grammar unsafe.Pointer
	// Highlights は、ハイライトのクエリである。
	Highlights []byte
	// Folds は、Spec.Folds をつないだ折りたたみのクエリである。Spec.Folds が空か、読めなければ nil である。
	Folds []byte
	// FoldsErr は、Spec.Folds を読めなかったことを表す誤りである。読めなくても、ほかのものは使える。
	FoldsErr error
}

// Preparer は、パーサを用意する（取得、ビルド、読み込み）。T は、拡張機能が読み込んだ文法から作るもの（tree-sitter の拡張機能の言語など）である。
type Preparer[T any] struct {
	Env      Env
	Compiler string
	// Listed は、ロックファイルに残すパーサの名前の集合である。ほかの名前の記録は、用意したときに消す。
	Listed map[string]bool
	// Specs は、パーサの名前からその項目への表である。クエリを継ぐパーサ（FR-328）の取得元と版を引くのと、
	// 取得元が同じパーサのソースを探すのに使う。
	Specs map[string]Spec
	// Progress は、利用者へ進み具合を知らせる（progress/report。FR-178）。Title はその表題である。
	// 取得の間は、Prepare を呼んだ goroutine とは別の goroutine から呼ぶ。同時には呼ばず、Prepare が返った後にも呼ばない。
	Progress func(ext.ProgressReportParams)
	Title    string
	// Logf は、取得の経過（取得元の URL と版、git の出力、全履歴の取得への切り替えと取得し直しの理由）の 1 行をログに書く。
	// 呼び方は Progress と同じである。
	Logf func(format string, args ...any)
	// Load は、ビルドしたものを読み込んだ結果 b から T を作る。誤りなら、用意の失敗として扱う。
	Load func(name string, b Built) (T, error)
	// resolved は、この Preparer が version を解決した取得元と版から、そのコミットへの表である（checkout）。
	resolved map[origin]string
}

// origin は、取得元と版の組である。
type origin struct {
	repo, version string
}

// Prepare は、パーサ spec を用意し、Load で作ったものを返す（FR-142）。
//
// ロックファイルの記録が spec の repo と version に合えば、そのコミットを使う。
// そのコミットのビルドしたものがあれば、それを読み込む（git も C コンパイラも起動しない）。
// 無ければ、git で取得してコミットを取り出し（記録が合わなければ version を解決し）、C コンパイラでビルドし、
// ロックファイルに取り出したコミットを記録してから読み込む。
// 取得からロックファイルの記録までは、置き場所の flock を取って行う。
// 失敗したら、理由を返す。呼び出し側は、このパーサだけを使わない。
//
// spec のクエリがほかのパーサのファイルを継ぐ（FR-328）ときは、継ぐパーサのリポジトリも、同じロックファイルの記録の規則で取得し、
// そのコミットを記録する（継ぐパーサのビルドはしない）。ビルドしたものの鍵には継ぐパーサのコミットを含めるので、
// 継ぐパーサの版が変わってコミットが変われば、つないだクエリを読み直してビルドし直す（FR-329）。
// 折りたたみのクエリだけが継ぐパーサを取得できなければ、ログに書き、折りたたみのクエリの無いまま用意する。
// そのパーサのコミットは記録しないので、次の Prepare で取得し直す。
//
// 1 つの Preparer の Prepare は、同時に呼ばない。
//
// req: FR-142, FR-329
func (p *Preparer[T]) Prepare(ctx context.Context, spec Spec) (T, error) {
	var zero T
	if p.Env.Err != nil {
		return zero, p.Env.Err
	}
	unlock, err := lockDataDir(ctx, p.Env.DataDir)
	if err != nil {
		return zero, err
	}
	defer unlock()
	// flock を取ったので、ほかにビルドしている者はいない。前に途中で止まったビルドの一時ディレクトリを消す。
	removeStaleBuilds(p.Env.DataDir)
	lock, err := ReadLock(p.Env.LockPath)
	if err != nil {
		return zero, err
	}
	pinnedOf := func(s Spec) string {
		if e, ok := lock.Parsers[s.Name]; ok && e.Repo == s.Repo && e.Version == s.Version {
			return e.Commit
		}
		return ""
	}
	inherits := spec.Inherits()
	bases := make([]Spec, len(inherits))
	for i, name := range inherits {
		base, ok := p.Specs[name]
		if !ok {
			// 設定を読むときに除くので起きない。起きたら、継ぐクエリを欠いたまま使わずに誤りにする。
			return zero, fmt.Errorf("queries の継ぐパーサ %s が設定に無い", name)
		}
		bases[i] = base
	}
	// 継ぐパーサのコミットは、記録が合えばその記録である。どれかが合わなければ、取得して決める。
	baseCommits := map[string]string{}
	pinned := pinnedOf(spec)
	cached := pinned != ""
	for _, b := range bases {
		c := pinnedOf(b)
		baseCommits[b.Name] = c
		cached = cached && c != ""
	}
	if cached {
		if dir := p.buildDir(spec, pinned, baseCommits); exists(filepath.Join(dir, LibraryFileName)) {
			return p.loadBuilt(spec, dir)
		}
	}

	// 取得からは時間がかかるので、進み具合を知らせる。識別子はパーサの名前ごとにし、失敗しても終える（ext.MethodProgressReport）。
	// 本文には取得元の URL と版を入れない（幅の狭い画面で途中で切れる。#612）。checkout がログに書く。
	r := &reporter{send: p.Progress, token: "parser/" + spec.Name, title: p.Title}
	endMessage, failed := fmt.Sprintf("パーサ %s を用意できない", spec.Name), true
	defer func() { r.end(endMessage, failed) }()
	// 継ぐパーサのリポジトリを先に取得する。そのパーサの記録が合えばそのコミットを、合わなければ version を解決したコミットを取り出す。
	for _, b := range bases {
		// どのパーサが継ぐかは、幅の狭い画面で受信の量が削られて見えなくなるので、本文に入れずにログに書く。
		p.Logf("parser %s: クエリを継ぐパーサ %s を先に取得する", spec.Name, b.Name)
		r.phase(fmt.Sprintf("パーサ %s を取得している", b.Name))
		c, cerr := p.checkout(ctx, b, pinnedOf(b), r)
		if cerr != nil && (ctx.Err() != nil || !spec.foldsOnly(b.Name)) {
			return zero, fmt.Errorf("継ぐパーサ %s を取得できない: %w", b.Name, cerr)
		}
		if cerr != nil {
			p.Logf("parser %s: 折りたたみのクエリを継ぐパーサ %s を取得できない: %v", spec.Name, b.Name, cerr)
		}
		baseCommits[b.Name] = c // 取得できなければ空
	}
	r.phase(fmt.Sprintf("パーサ %s を取得している", spec.Name))
	commit, err := p.checkout(ctx, spec, pinned, r)
	if err != nil {
		return zero, fmt.Errorf("取得できない: %w", err)
	}
	src := p.srcDir(spec.Name)
	dir := p.buildDir(spec, commit, baseCommits)
	if !exists(filepath.Join(dir, LibraryFileName)) {
		r.phase(fmt.Sprintf("パーサ %s をビルドしている（%s）", spec.Name, p.Compiler))
		if err = p.build(ctx, spec, src, commit, dir); err != nil {
			return zero, err
		}
	}
	for _, b := range bases {
		if c := baseCommits[b.Name]; c != "" {
			lock.Parsers[b.Name] = extmgr.LockEntry{Repo: b.Repo, Version: b.Version, Commit: c}
		}
	}
	lock.Parsers[spec.Name] = extmgr.LockEntry{Repo: spec.Repo, Version: spec.Version, Commit: commit}
	for name := range lock.Parsers {
		if !p.Listed[name] {
			delete(lock.Parsers, name)
		}
	}
	if err = writeLock(p.Env.LockPath, lock); err != nil {
		return zero, err
	}
	v, err := p.loadBuilt(spec, dir)
	if err != nil {
		return zero, err
	}
	endMessage, failed = fmt.Sprintf("パーサ %s を用意した（%s）", spec.Name, commit[:12]), false
	return v, nil
}

// srcDir は、パーサ name の取得したソースを置くディレクトリである。
func (p *Preparer[T]) srcDir(name string) string {
	return filepath.Join(p.Env.DataDir, "src", name)
}

// checkout は、spec のリポジトリを srcDir に取得し、pinned（空なら version を解決したもの）のコミットを取り出して、そのハッシュを返す。
//
// 同じ取得元のほかのパーサのソースに、使うコミットが既にあれば、取得元からは取得せずに写す（extmgr.CheckoutOptions.Local）。
// この Preparer で version を解決した後は、同じ取得元と版のほかのパーサにも、取得元に問い合わせ直さずに同じコミットを使う。
// このため、取得元と版が同じパーサ（markdown の 2 つの文法など）の取得は 1 回で済む。
// ソースのディレクトリはパーサごとに分けたままなので、同じ取得元の違う版を使うパーサがあっても、互いの作業ツリーを変えない。
//
// 受信の進み具合を r で知らせ、取得元の URL（埋めた利用者の情報を除く。extmgr.RedactURL）と版、git の出力をログに書く。
//
// req: FR-401
func (p *Preparer[T]) checkout(ctx context.Context, spec Spec, pinned string, r *reporter) (string, error) {
	p.Logf("parser %s: %s の %s を取得する", spec.Name, extmgr.RedactURL(spec.Repo), spec.Version)
	fctx, cancel := context.WithTimeout(ctx, p.Env.FetchTimeout)
	defer cancel()
	key := origin{repo: spec.Repo, version: spec.Version}
	resolve := pinned == ""
	if resolve {
		pinned = p.resolved[key]
	}
	opts := extmgr.CheckoutOptions{
		Git: p.Env.Git, Env: p.Env.Env,
		Progress: r.receiving,
		Log:      func(line string) { p.Logf("parser %s: %s", spec.Name, line) },
	}
	for _, name := range slices.Sorted(maps.Keys(p.Specs)) {
		if name != spec.Name && p.Specs[name].Repo == spec.Repo {
			opts.Local = append(opts.Local, p.srcDir(name))
		}
	}
	commit, err := extmgr.Checkout(fctx, p.srcDir(spec.Name), spec.Repo, spec.Version, pinned, opts)
	if err != nil {
		return "", err
	}
	if resolve {
		if p.resolved == nil {
			p.resolved = map[origin]string{}
		}
		p.resolved[key] = commit
	}
	return commit, nil
}

// buildDir は、spec をコミット commit でビルドしたものを置くディレクトリである。
// baseCommits は、spec のクエリが継ぐパーサ（FR-328）の名前から、取り出したコミットへの表である。
func (p *Preparer[T]) buildDir(spec Spec, commit string, baseCommits map[string]string) string {
	return filepath.Join(p.Env.DataDir, "parsers", spec.Name, BuildKey(spec, commit, baseCommits))
}

// BuildKey は、ビルドしたものを見分ける鍵である。コミット、path、queries、folds、継ぐパーサのコミットのどれかが変われば、別のディレクトリにビルドする。
// 同じパスの共有ライブラリを、中身を変えて dlopen し直すことはしない（読み込み済みのライブラリが使われうる）。
// 継ぐパーサも folds も無いパーサの鍵は、FR-328 と FR-511 より前と同じ値になる（前にビルドしたものをそのまま使う）。
//
// req: FR-329
func BuildKey(spec Spec, commit string, baseCommits map[string]string) string {
	h := sha256.New()
	parts := []string{commit, spec.Path}
	for _, q := range spec.Queries {
		parts = append(parts, q.String())
	}
	for _, q := range spec.Folds {
		parts = append(parts, "folds:"+q.String())
	}
	for _, name := range spec.Inherits() {
		parts = append(parts, "inherit:"+name+"@"+baseCommits[name])
	}
	for _, s := range parts {
		h.Write([]byte(s))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// grammarName は、文法の名前（src/grammar.json の name）に使える文字列である。関数の名前 tree_sitter_<名前> になる。
var grammarName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// build は、取得したソース src（コミット commit を取り出したもの）の path の下の src/parser.c と、あれば src/scanner.c を、
// C コンパイラで共有ライブラリにし、ハイライトのクエリと一緒に dir に置く。
// 置き場所の中の一時ディレクトリでビルドし、成功してから dir へ名前を変える。同じパーサの前のビルドは消す。
// tree-sitter の CLI は要らない（文法の生成済みの parser.c をコンパイルする）。C++ の外部スキャナー（scanner.cc）は扱わない。
//
// req: FR-142
func (p *Preparer[T]) build(ctx context.Context, spec Spec, src, commit, dir string) error {
	root := filepath.Join(src, spec.Path)
	srcDir := filepath.Join(root, "src")
	files := []string{filepath.Join(srcDir, "parser.c")}
	switch {
	case !exists(files[0]):
		return fmt.Errorf("%s に %s が無い", extmgr.RedactURL(spec.Repo), filepath.Join(spec.Path, "src", "parser.c"))
	case exists(filepath.Join(srcDir, "scanner.c")):
		files = append(files, filepath.Join(srcDir, "scanner.c"))
	case exists(filepath.Join(srcDir, "scanner.cc")):
		return errors.New("src/scanner.cc（C++ の外部スキャナー）は扱わない")
	}
	symbol, err := grammarSymbol(srcDir, spec.Name)
	if err != nil {
		return err
	}
	highlights, err := readHighlights(src, root, spec.Queries, p.srcDir)
	if err != nil {
		return err
	}

	parent := filepath.Dir(dir)
	if err = os.MkdirAll(parent, 0o750); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(parent, ".build-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp) //nolint:errcheck // 一時ディレクトリの後始末。残っても次のビルドで使わない

	args := append([]string{"-shared", "-fPIC", "-O2", "-I", srcDir, "-o", filepath.Join(tmp, LibraryFileName)}, files...)
	bctx, cancel := context.WithTimeout(ctx, p.Env.BuildTimeout)
	defer cancel()
	if err = RunChild(bctx, root, p.Env.Env, p.Compiler, args...); err != nil {
		if bctx.Err() != nil && ctx.Err() == nil {
			return fmt.Errorf("ビルドが %v で終わらない", p.Env.BuildTimeout)
		}
		return fmt.Errorf("ビルドできない: %w", err)
	}
	info, err := json.MarshalIndent(BuildInfo{Repo: spec.Repo, Commit: commit, Symbol: symbol}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(tmp, HighlightsFileName), highlights, 0o600); err != nil {
		return err
	}
	if len(spec.Folds) > 0 {
		// 読めなければ folds.scm を置かない。loadBuilt が Built.FoldsErr で知らせる。
		if folds, ferr := readQueries(src, spec.Folds, p.srcDir); ferr != nil {
			p.Logf("parser %s: 折りたたみの%v", spec.Name, ferr)
		} else if err := os.WriteFile(filepath.Join(tmp, FoldsFileName), folds, 0o600); err != nil {
			return err
		}
	}
	if err := os.WriteFile(filepath.Join(tmp, buildInfoFileName), append(info, '\n'), 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, dir); err != nil {
		return err
	}
	// 前のビルド（別のコミットなど）を消す。別の本体の拡張機能が読み込んだままでも、Linux では読み込んだものは使い続けられる。
	entries, _ := os.ReadDir(parent)
	for _, e := range entries {
		if old := filepath.Join(parent, e.Name()); old != dir && !strings.HasPrefix(e.Name(), ".build-") {
			_ = os.RemoveAll(old)
		}
	}
	return nil
}

// grammarSymbol は、src/grammar.json の name から、文法の TSLanguage を返す関数の名前を決める。
// grammar.json を読めなければ、パーサの名前の - と . を _ にしたものを文法の名前とする。
func grammarSymbol(srcDir, name string) (string, error) {
	g := strings.NewReplacer("-", "_", ".", "_").Replace(name)
	if data, err := os.ReadFile(filepath.Join(srcDir, "grammar.json")); err == nil {
		var j struct {
			Name string `json:"name"`
		}
		if err := json.Unmarshal(data, &j); err == nil && j.Name != "" {
			g = j.Name
		}
	}
	if !grammarName.MatchString(g) {
		return "", fmt.Errorf("文法の名前 %q から関数の名前を作れない", g)
	}
	return symbolPrefix + g, nil
}

// readHighlights は、ハイライトのクエリを読み、順につないで返す。
// queries が空なら、root（path の下）の queries/highlights.scm、無ければ src（リポジトリの最上位）の queries/highlights.scm を読む。
func readHighlights(src, root string, queries []QuerySource, srcOf func(name string) string) ([]byte, error) {
	if len(queries) == 0 {
		for _, dir := range []string{root, src} {
			data, err := os.ReadFile(filepath.Join(dir, "queries", "highlights.scm"))
			if err == nil {
				return data, nil
			}
		}
		return nil, errors.New("ハイライトのクエリ queries/highlights.scm が無い")
	}
	data, err := readQueries(src, queries, srcOf)
	if err != nil {
		return nil, fmt.Errorf("ハイライトの%w", err)
	}
	return data, nil
}

// readQueries は、queries のファイルを読み、順につないで返す。自身のファイルは、src（リポジトリの最上位）から読む。
// ほかのパーサのファイル（FR-328）は、srcOf が返すそのパーサの取得したソースの最上位から読む。
// 継ぐファイルの中の継ぎ（nvim-treesitter の "; inherits:" など）はたどらない。
//
// req: FR-328
func readQueries(src string, queries []QuerySource, srcOf func(name string) string) ([]byte, error) {
	var out []byte
	for _, q := range queries {
		base := src
		if q.Parser != "" {
			base = srcOf(q.Parser)
		}
		data, err := os.ReadFile(filepath.Join(base, q.File))
		if err != nil {
			return nil, fmt.Errorf("クエリ %s を読めない: %w", q, err)
		}
		out = append(out, data...)
		out = append(out, '\n')
	}
	return out, nil
}

// loadBuilt は、dir にビルドしたパーサ spec を読み込み、Load で T にする。
func (p *Preparer[T]) loadBuilt(spec Spec, dir string) (T, error) {
	var zero T
	data, err := os.ReadFile(filepath.Join(dir, buildInfoFileName))
	if err != nil {
		return zero, err
	}
	var info BuildInfo
	if err = json.Unmarshal(data, &info); err != nil {
		return zero, fmt.Errorf("%s を読めない: %w", buildInfoFileName, err)
	}
	highlights, err := os.ReadFile(filepath.Join(dir, HighlightsFileName))
	if err != nil {
		return zero, err
	}
	grammar, err := LoadGrammar(filepath.Join(dir, LibraryFileName), info.Symbol)
	if err != nil {
		return zero, fmt.Errorf("読み込めない: %w", err)
	}
	b := Built{Name: strings.TrimPrefix(info.Symbol, symbolPrefix), Grammar: grammar, Highlights: highlights}
	if len(spec.Folds) > 0 {
		if b.Folds, err = os.ReadFile(filepath.Join(dir, FoldsFileName)); err != nil {
			// 元のファイルを読めなかった理由は、ビルドしたときにログに書いた（build）。
			b.Folds, b.FoldsErr = nil, fmt.Errorf("ファイル %v のどれかを読めない", spec.Folds)
		}
	}
	return p.Load(spec.Name, b)
}

// removeStaleBuilds は、置き場所の parsers/<名前>/ の下に残ったビルドの一時ディレクトリ（.build-*）を消す。
// 拡張機能がビルドの途中で SIGKILL で終わると、build の後始末（defer）が走らずに残る。置き場所の flock を取ってから呼ぶ。
// 消せなくても、次のビルドは別の一時ディレクトリを使うので、誤りにしない。
func removeStaleBuilds(dataDir string) {
	stale, _ := filepath.Glob(filepath.Join(dataDir, "parsers", "*", ".build-*"))
	for _, d := range stale {
		_ = os.RemoveAll(d)
	}
}

// exists は、path にファイルかディレクトリがあるかを返す。
func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// RunChild は、dir で C コンパイラ name を子プロセスとして実行する。
// 失敗したときは、標準エラー出力を誤りの文言に含める。
//
// extmgr.StartTerm で、別のプロセスグループで起動し、拡張機能が終わったら（SIGKILL で終わったときも）SIGTERM を受け取るようにする。
// ctx の取り消し（拡張機能の正常な終了など）では、プロセスグループ全体へ SIGTERM を送り、WaitDelay を過ぎたら SIGKILL で止める。
// SIGKILL でなく SIGTERM にするのは、gcc の driver が SIGTERM を受けると一時ファイル（/tmp の cc*.s）を消すためである（PR #282 のレビュー）。
// 拡張機能が SIGKILL で終わったときは、SIGTERM が届くのは直接の子（driver）だけで、孫（cc1 など）はそのコンパイルを終えるまで動く。
func RunChild(ctx context.Context, dir string, env []string, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...) //nolint:gosec // G204: 起動するのは利用者が設定した C コンパイラで、引数はこの拡張機能が組み立てたもの
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	cmd.WaitDelay = 5 * time.Second
	var stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stderr, &stderr
	err := extmgr.StartTerm(cmd)
	if err == nil {
		err = cmd.Wait()
	}
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			msg = ":\n" + msg
		}
		return fmt.Errorf("%s が失敗した（%w）%s", filepath.Base(name), err, msg)
	}
	return nil
}

// lockPollInterval は、別の本体の拡張機能が取った置き場所の flock が外れるのを確かめる間隔である。
const lockPollInterval = 200 * time.Millisecond

// lockDataDir は、dir を作り、dir/lock のファイルに排他の flock を掛ける。
// 別のプロセスが掛けていれば、外れるか ctx が終わるまで待つ。返した関数でロックを外す。
// ロックはプロセスが終われば外れるので、強制終了で残らない。
func lockDataDir(ctx context.Context, dir string) (func(), error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, "lock"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("置き場所のロックを開けない: %w", err)
	}
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			break
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			_ = f.Close()
			return nil, fmt.Errorf("置き場所をロックできない: %w", err)
		}
		select {
		case <-ctx.Done():
			_ = f.Close()
			return nil, ctx.Err()
		case <-time.After(lockPollInterval):
		}
	}
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}, nil
}
