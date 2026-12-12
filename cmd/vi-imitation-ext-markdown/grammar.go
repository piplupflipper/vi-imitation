package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"unsafe"

	sitter "github.com/tree-sitter/go-tree-sitter"

	"github.com/piplupflipper/vi-imitation/ext"
	userconfig "github.com/piplupflipper/vi-imitation/internal/config"
	"github.com/piplupflipper/vi-imitation/internal/tsparser"
)

// 文法の取得とビルド（FR-357）。
//
// 2026-12-04 のオーナーの裁定（#521 のコメント）で、tree-sitter-markdown の C のソースをリポジトリに同梱しないことにした。
// tree-sitter の拡張機能が設定に並べたパーサに使う仕組み（FR-142。internal/tsparser）で、
// 最初に Markdown のファイルを開いたときに、git で取得し、C コンパイラで共有ライブラリにビルドし、dlopen で読み込む。
// 2 回目からは、ロックファイルの記録のコミットのビルドしたものを読み込む（git も C コンパイラも起動しない）。
//
// 置き場所は次のとおりである（仮）。
//
//   - $XDG_DATA_HOME/vi-imitation/markdown/src/<名前>/: 取得したソース
//   - $XDG_DATA_HOME/vi-imitation/markdown/parsers/<名前>/<鍵>/: ビルドしたもの
//   - $XDG_DATA_HOME/vi-imitation/markdown/lock.json: 取得したコミットのロックファイル。既定の版はコミットのハッシュで固定してあるので、
//     利用者が手で触ることは無い。設定ファイルのディレクトリ（dotfiles の中のことがある）を汚さないよう、置き場所の中に置く
//
// 名前は、ブロック用が markdown、インライン用が markdown_inline で、どちらも同じリポジトリの中の path で選ぶ。

// 文法の取得元の既定である。タグ v0.5.4 が動いても同じものを取るように、版はタグのコミットのハッシュで固定する
// （2026-12-04 に git ls-remote で、refs/tags/v0.5.4 が 41ff24a6c775492c543b09228aeb98d1cd2b3a0f を指すことを確かめた）。
const (
	defaultGrammarRepo    = "https://github.com/tree-sitter-grammars/tree-sitter-markdown"
	defaultGrammarVersion = "41ff24a6c775492c543b09228aeb98d1cd2b3a0f"
	defaultCompiler       = "cc"
)

// 2 つの文法の名前（置き場所とロックファイルの記録の名前）と、リポジトリの中の path である。
const (
	blockGrammarName  = "markdown"
	inlineGrammarName = "markdown_inline"
	blockGrammarPath  = "tree-sitter-markdown"
	inlineGrammarPath = "tree-sitter-markdown-inline"
)

// grammarProgressTitle は、文法の用意の進み具合（progress/report）の表題である。
const grammarProgressTitle = "markdown"

// grammarSource は、文法の取得元である。設定の parser で替えられる（settings の doc）。
type grammarSource struct {
	repo, version, compiler string
}

// grammars は、読み込んだ 2 つの文法である。
type grammars struct {
	block, inline unsafe.Pointer
}

// defaultGrammarEnv は、本体と同じ規則（internal/config の ExtensionDirs）で、文法の置き場所を決める。
func defaultGrammarEnv() tsparser.Env {
	env := tsparser.Env{FetchTimeout: tsparser.FetchTimeout, BuildTimeout: tsparser.BuildTimeout}
	dirs := userconfig.ExtensionDirs("")
	if len(dirs) == 0 {
		env.Err = errors.New("XDG_DATA_HOME と HOME が無いので、文法を置く場所を決められない")
		return env
	}
	env.DataDir = filepath.Join(filepath.Dir(dirs[0]), "markdown")
	env.LockPath = filepath.Join(env.DataDir, "lock.json")
	return env
}

// prepareGrammars は、ブロック用とインライン用の文法を順に用意する（取得、ビルド、読み込み）。
// 進み具合を progress で知らせ、取得の経過（取得元の URL と版、git の出力）を logf でログに書く（tsparser.Preparer）。
// 時間がかかるので、ext/server のメッセージを処理する goroutine と解析の goroutine の外の、用意の goroutine から呼ぶ（extension.go の prepareLoop）。
//
// req: FR-357
func prepareGrammars(
	ctx context.Context, env tsparser.Env, src grammarSource, progress func(ext.ProgressReportParams), logf func(format string, args ...any),
) (grammars, error) {
	specs := map[string]tsparser.Spec{
		blockGrammarName:  {Name: blockGrammarName, Repo: src.repo, Version: src.version, Path: blockGrammarPath},
		inlineGrammarName: {Name: inlineGrammarName, Repo: src.repo, Version: src.version, Path: inlineGrammarPath},
	}
	p := &tsparser.Preparer[unsafe.Pointer]{
		Env: env, Compiler: src.compiler,
		Listed: map[string]bool{blockGrammarName: true, inlineGrammarName: true},
		Specs:  specs, Progress: progress, Title: grammarProgressTitle, Logf: logf,
		Load: func(name string, b tsparser.Built) (unsafe.Pointer, error) {
			// 文法の ABI の版が go-tree-sitter の受け付ける範囲に無ければ、ここで断る（パーサーに設定できない）。
			parser := sitter.NewParser()
			defer parser.Close()
			if err := parser.SetLanguage(sitter.NewLanguage(b.Grammar)); err != nil {
				return nil, fmt.Errorf("%s: %w", name, err)
			}
			return b.Grammar, nil
		},
	}
	var g grammars
	var err error
	if g.block, err = p.Prepare(ctx, specs[blockGrammarName]); err != nil {
		return grammars{}, fmt.Errorf("%s: %w", blockGrammarName, err)
	}
	if g.inline, err = p.Prepare(ctx, specs[inlineGrammarName]); err != nil {
		return grammars{}, fmt.Errorf("%s: %w", inlineGrammarName, err)
	}
	return g, nil
}

// newParser は、文法 language を設定したパーサーを作る。読み込むとき（prepareGrammars）に設定できることを確かめてあるので、
// 設定に失敗したら panic する。
func newParser(language unsafe.Pointer) *sitter.Parser {
	p := sitter.NewParser()
	if err := p.SetLanguage(sitter.NewLanguage(language)); err != nil {
		panic(fmt.Sprintf("tree-sitter-markdown: %v", err))
	}
	return p
}
