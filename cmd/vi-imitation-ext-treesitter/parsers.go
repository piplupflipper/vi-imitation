package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"time"
	"unsafe"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/config"
	"github.com/piplupflipper/vi-imitation/internal/tsparser"
)

// 利用者の設定に並べたパーサ（FR-142）を、取得し、手元でビルドし、読み込む。
//
// 取得、ビルド、読み込み、ロックファイル、置き場所の flock は internal/tsparser にある（#522 で、markdown の描画の拡張機能と共有するために移した）。
// このファイルは、tree-sitter の拡張機能の置き場所と表題を決め、設定のパーサ（parserSpec）を tsparser の形に写し、
// 読み込んだ文法から言語（language）を作る。
//
// 置き場所は次のとおりである。
//
//   - $XDG_DATA_HOME/vi-imitation/treesitter/src/<名前>/: git で取得したソース（extmgr.Checkout）
//   - $XDG_DATA_HOME/vi-imitation/treesitter/parsers/<名前>/<鍵>/: ビルドしたもの。parser.so（共有ライブラリ）、
//     highlights.scm（ハイライトのクエリ）、build.json と、設定に folds があれば folds.scm（折りたたみのクエリ）を置く。
//     鍵は、コミットと path と queries と folds から作る（buildKey）
//   - $XDG_DATA_HOME/vi-imitation/treesitter/lock: 取得とビルドを、別の本体（端末多重化ソフトの window ごとの server）の
//     拡張機能と 1 つずつにする flock のファイル
//   - 設定ファイルと同じディレクトリの treesitter.lock.json: 取得したコミットのロックファイル（parserLock）
//
// 同じパーサを 2 回目からは、ロックファイルの記録が設定の repo と version に合い、その記録のコミットの鍵のディレクトリがあれば、
// git も C コンパイラも起動せずに読み込む。

// ParserLockFileName は、パーサのロックファイルの名前である。設定ファイルと同じディレクトリに置く。
const ParserLockFileName = "treesitter.lock.json"

// fetchTimeout と buildTimeout は、1 つのパーサの取得（git）とビルド（C コンパイラ）の待ちの上限である。
const (
	fetchTimeout = tsparser.FetchTimeout
	buildTimeout = tsparser.BuildTimeout
)

// libraryFileName は、ビルドした共有ライブラリの名前である。
const libraryFileName = tsparser.LibraryFileName

// parserEnv は、パーサを用意するときの置き場所と、子プロセスの設定である。
// newHighlighter が defaultParserEnv で入れる。テストは、Server を動かす前に一時ディレクトリへ向け直す。
type parserEnv struct {
	// dataDir は、取得したソースとビルドしたものを置くディレクトリ（$XDG_DATA_HOME/vi-imitation/treesitter）である。
	dataDir string
	// lockPath は、パーサのロックファイルのパスである。
	lockPath string
	// err は、置き場所を決められなかった理由である。nil でなければ、パーサを用意しようとしたときにこの誤りで失敗する。
	err error
	// git は、git の実行ファイルの名前かパスである。空なら "git" である。
	git string
	// env は、git と C コンパイラの子プロセスに、拡張機能の環境変数に足して渡す環境変数である。
	env []string
	// fetchTimeout と buildTimeout は、取得とビルドの待ちの上限である。
	fetchTimeout, buildTimeout time.Duration
}

// shared は、tsparser の形に写した置き場所と子プロセスの設定を返す。
func (e parserEnv) shared() tsparser.Env {
	return tsparser.Env{
		DataDir: e.dataDir, LockPath: e.lockPath, Err: e.err, Git: e.git, Env: e.env,
		FetchTimeout: e.fetchTimeout, BuildTimeout: e.buildTimeout,
	}
}

// defaultParserEnv は、本体と同じ規則（internal/config の DefaultPath と ExtensionDirs）で置き場所を決める。
func defaultParserEnv() parserEnv {
	env := parserEnv{fetchTimeout: fetchTimeout, buildTimeout: buildTimeout}
	cfgPath, err := config.DefaultPath()
	if err != nil {
		env.err = err
		return env
	}
	dirs := config.ExtensionDirs("")
	if len(dirs) == 0 {
		env.err = errors.New("XDG_DATA_HOME と HOME が無いので、パーサを置く場所を決められない")
		return env
	}
	env.lockPath = filepath.Join(filepath.Dir(cfgPath), ParserLockFileName)
	env.dataDir = filepath.Join(filepath.Dir(dirs[0]), "treesitter")
	return env
}

// parserLock は、パーサのロックファイルの内容である（tsparser.Lock）。
type parserLock = tsparser.Lock

// readParserLock は、path のロックファイルを読む（tsparser.ReadLock）。
func readParserLock(path string) (parserLock, error) { return tsparser.ReadLock(path) }

// shared は、設定のパーサを tsparser の形に写す。
func (spec parserSpec) shared() tsparser.Spec {
	return tsparser.Spec{
		Name: spec.name, Repo: spec.repo, Version: spec.version, Path: spec.path,
		Queries: sharedQueries(spec.queries), Folds: sharedQueries(spec.folds),
	}
}

// sharedQueries は、クエリのファイルの列を tsparser の形に写す。空なら nil を返す。
func sharedQueries(queries []querySource) []tsparser.QuerySource {
	var qs []tsparser.QuerySource
	for _, q := range queries {
		qs = append(qs, tsparser.QuerySource{Parser: q.parser, File: q.file})
	}
	return qs
}

// buildKey は、ビルドしたものを見分ける鍵である（tsparser.BuildKey）。
//
// req: FR-329
func buildKey(spec parserSpec, commit string, baseCommits map[string]string) string {
	return tsparser.BuildKey(spec.shared(), commit, baseCommits)
}

// preparer は、1 つのパーサを用意する（取得、ビルド、読み込み）。
type preparer struct {
	env      parserEnv
	compiler string
	// listed は、設定に並べたパーサの名前の集合である（treesitterSettings.listed）。
	listed map[string]bool
	// specs は、誤り無く読めたパーサの名前からその項目への表である。クエリを継ぐパーサ（FR-328）の取得元と版を引くのに使う。
	specs map[string]parserSpec
	// progress は、利用者へ進み具合を知らせる（progress/report。FR-178）。
	progress func(ext.ProgressReportParams)
	// logf は、取得の経過（取得元の URL と版、git の出力）をログに書く（tsparser.Preparer.Logf）。
	logf func(format string, args ...any)
	// warn は、パーサは使えるが、設定の一部を使えないことを利用者に知らせる（message/show）。
	warn func(text string)
}

// progressTitle は、パーサの用意の進み具合（progress/report）の表題である。
const progressTitle = "tree-sitter"

// prepare は、パーサ spec を用意し、読み込んだ言語を返す（FR-142。tsparser.Preparer.Prepare）。
// 読み込んだ文法とハイライトのクエリから言語を作れなければ、用意の失敗として扱う。
//
// 優先の順（spec.precedence）は、読み込んだ言語に付けるだけで、tsparser には渡さない。
// ビルドの鍵に入らないので、変えても取得とビルドをやり直さない。継ぐパーサの優先の順は使わない（FR-402）。
//
// req: FR-142, FR-329, FR-402
func (p *preparer) prepare(ctx context.Context, spec parserSpec) (*language, error) {
	specs := make(map[string]tsparser.Spec, len(p.specs))
	for name, s := range p.specs {
		specs[name] = s.shared()
	}
	tp := &tsparser.Preparer[*language]{
		Env: p.env.shared(), Compiler: p.compiler, Listed: p.listed, Specs: specs,
		Progress: p.progress, Title: progressTitle, Logf: p.logf,
		Load: func(name string, b tsparser.Built) (*language, error) {
			lang, err := newGrammarLanguage(name, b.Grammar, tsparser.HighlightsFileName, b.Highlights)
			if err != nil {
				return nil, err
			}
			lang.precedence = spec.precedence
			p.setFolds(lang, spec, b)
			return lang, nil
		},
	}
	return tp.Prepare(ctx, spec.shared())
}

// setFolds は、パーサ spec から作った言語 lang に、折りたたみのクエリを付ける。設定に folds があればそれを、省いてあれば、文法の名前に
// 対応する同梱のクエリを使う。読めなければ、理由をログに書き、クエリを付けない（構文木の形で決めた範囲だけになる）。
// 設定に書いたクエリなら、利用者にも知らせる。同梱のクエリは、設定に書いたパーサの版と合わないことがあるだけなので、知らせない。
//
// req: FR-511
func (p *preparer) setFolds(lang *language, spec parserSpec, b tsparser.Built) {
	src, err := b.Folds, b.FoldsErr
	if spec.folds == nil {
		src = bundledFolds(b.Name)
	}
	if src != nil && err == nil {
		lang.folds, err = newFoldQuery(lang.grammar, src)
	}
	if err == nil {
		return
	}
	p.logf("parser %s: 折りたたみのクエリを使わない: %v", spec.name, err)
	if spec.folds != nil {
		p.warn(fmt.Sprintf("tree-sitter: パーサ %s の折りたたみのクエリ（folds）を使わない: %s", spec.name, firstLine(err.Error())))
	}
}

// runChild は、dir で C コンパイラ name を子プロセスとして実行する（tsparser.RunChild）。
func runChild(ctx context.Context, dir string, env []string, name string, args ...string) error {
	return tsparser.RunChild(ctx, dir, env, name, args...)
}

// loadGrammar は、path の共有ライブラリを dlopen で読み、symbol の関数が返す TSLanguage へのポインターを返す（tsparser.LoadGrammar）。
//
// req: FR-142
func loadGrammar(path, symbol string) (unsafe.Pointer, error) {
	return tsparser.LoadGrammar(path, symbol)
}
