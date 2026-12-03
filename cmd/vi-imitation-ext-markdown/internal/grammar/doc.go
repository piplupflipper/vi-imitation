// Package grammar は、markdown の描画の拡張機能が組み込む tree-sitter-markdown の 2 つの文法の置き場所である。
// このパッケージ自体はコードを持たず、出どころと取り直す手順を記録する。
//
// # 出どころ
//
//   - リポジトリ: https://github.com/tree-sitter-grammars/tree-sitter-markdown
//   - 版: v0.5.4（タグ v0.5.4 のコミット 41ff24a6c775492c543b09228aeb98d1cd2b3a0f）
//   - ライセンス: MIT（Copyright (c) 2021 Matthias Deiml）。文面は cmd/vi-imitation-ext-markdown/licenses/ の下に写し、
//     make dist が配布物の licenses/ に入れる
//   - 文法の ABI の版: 15（parser.c の LANGUAGE_VERSION）。go-tree-sitter v0.25.0 が受け付ける 13 から 15 の範囲にある
//
// 上流には Go のバインディングと go.mod が無いので、Go のモジュールとしては依存にできない。
// C のソースを写し、block と inline の 2 つのパッケージが cgo でコンパイルする。
// 2 つの parser.c は同じ名前の static な関数と表を持つので、1 つのパッケージ（1 つの C の翻訳単位）にはまとめられない。
//
//   - block/src/: 上流の tree-sitter-markdown/src/ の parser.c、scanner.c、tree_sitter/ のヘッダー
//   - inline/src/: 上流の tree-sitter-markdown-inline/src/ の parser.c、scanner.c、tree_sitter/ のヘッダー
//
// 写したファイルは手で変えない。grammar.json と node-types.json は写さない（ノードの種類の名前は上流の node-types.json で確かめる）。
//
// # 取り直す手順
//
// 版を上げるときは、次のとおりに写し直し、このファイルの版とコミットを書き換え、拡張機能のテスト（go test ./cmd/vi-imitation-ext-markdown/...）を通す。
//
//	git clone --depth 1 --branch v<版> https://github.com/tree-sitter-grammars/tree-sitter-markdown.git /tmp/tsmd
//	cd cmd/vi-imitation-ext-markdown/internal/grammar
//	cp /tmp/tsmd/tree-sitter-markdown/src/parser.c /tmp/tsmd/tree-sitter-markdown/src/scanner.c block/src/
//	cp /tmp/tsmd/tree-sitter-markdown/src/tree_sitter/*.h block/src/tree_sitter/
//	cp /tmp/tsmd/tree-sitter-markdown-inline/src/parser.c /tmp/tsmd/tree-sitter-markdown-inline/src/scanner.c inline/src/
//	cp /tmp/tsmd/tree-sitter-markdown-inline/src/tree_sitter/*.h inline/src/tree_sitter/
//	cp /tmp/tsmd/LICENSE ../../licenses/github.com/tree-sitter-grammars/tree-sitter-markdown/LICENSE
//
// 文法の ABI の版（parser.c の LANGUAGE_VERSION）が go-tree-sitter の受け付ける範囲を外れたら、go-tree-sitter も上げる。
package grammar
