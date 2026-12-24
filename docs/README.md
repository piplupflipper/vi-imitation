# docs の索引

`docs/` にある文書の区分、役割、更新の方針と、目的ごとの読む順序を示す。

## 区分

| 区分 | 場所 | 役割 | 更新の方針 |
|---|---|---|---|
| 索引 | `README.md` | `docs/` の区分と読む順序 | 手書き |
| 要件定義 | [`requirements.md`](requirements.md)（目次）、[`requirements/`](requirements/) | エディタが満たす機能要件と非機能要件、用語、対象の範囲、決定事項 | 手書き。要件の表の文を変えたら `make progress` を実行 |
| 基本設計 | [`basic-design.md`](basic-design.md)（目次）、[`basic-design/`](basic-design/) | 要件を満たすための構成。プロセス、パッケージ、プロセスの間でやり取りするデータ | 手書き |
| 進捗 | [`progress.md`](progress.md) | 要件ごとの、実装とテストの注釈の有無と位置 | 全体を `make progress` で生成 |
| 使い方 | [`usage.md`](usage.md)（目次）、[`usage/`](usage/) | 設定、キー、Ex コマンド、標準の拡張機能の使い方。`usage/` のファイルをつないだものが、本体に埋め込む `:help` の文書 | 手書き。見出しを変えるかファイルを足したら目次も変更。「操作の ID の一覧」の表は `TestActionIDDoc` が出力する表で置き換え |
| Vim との違い | [`vim-differences.md`](vim-differences.md) | Vim 9.1 との食い違いのうち、直さないと決めたものの一覧 | 手書き |
| デバッグ | [`debugging.md`](debugging.md) | 動かないときと画面が崩れるときに、利用者が調べる手順。本体に埋め込む文書 | 手書き |
| 開発の手引き | [`development.md`](development.md) | 開発に必要なもの、`make` のターゲット、ディレクトリ構成 | 手書き |
| 規約 | [`conventions/`](conventions/) | 文章の書き方（[`writing-conventions.md`](conventions/writing-conventions.md)） | 手書き |
| AI エージェント向けの文書 | [`agent/`](agent/) | 設定、キー、Ex コマンド、拡張機能、スクリプトの書き方と一覧。本体に埋め込む文書 | 一覧は `make docs` で生成、ほかは手書き |
| 計測 | [`measurements/`](measurements/) | 応答時間、起動時間、メモリの使用量、配布物のリンクの方式を測った手順と結果 | 手書き。測った日付、環境、対象のコミットを記載 |
| 図 | [`img/`](img/) | 基本設計の本文に表示する SVG の図 | 手書き |
| ロゴ | [`logo.png`](logo.png) | リポジトリの `README.md` の先頭に表示する画像 | 差し替え |
| 埋め込みのコード | [`docs.go`](docs.go)、[`docs_test.go`](docs_test.go) | 文書を本体の実行ファイルに埋め込む Go のパッケージと、話題と見出しの参照を照合するテスト | 手書き。`agent/` に文書を足したら `docs.go` の `Topics` に追加 |

`agent/` の文書で生成するのは、`<!-- generated:<名前>:begin -->` から `<!-- generated:<名前>:end -->` までの範囲である。
`make check` は、`make progress-check` と `make docs-check` で、生成した内容がコードと要件の表に一致するかを検査する。
`make check` に含まれる `make docs-lint` は、文章の規約が禁止する語と、行番号の参照を検出する（対象の文書は、[`writing-conventions.md`](conventions/writing-conventions.md) の「文章の検査」）。

`usage/`、`debugging.md`、`agent/` の文書は、`vi-imitation --docs <話題>` でも読める。
`usage/` のファイルは、つないだ 1 つの文書を、話題 `usage` で出す。
見出しを変えるときに合わせる箇所は、[`writing-conventions.md`](conventions/writing-conventions.md) の「見出しと印」にある。

詳細設計の文書は無く、コードと doc コメントが詳細設計を兼ねる。
パッケージの doc コメントは、`go doc ./internal/buffer` のように読む。

## 読む順序

エディタを使うときは、次の順に読む。

1. リポジトリの [`README.md`](../README.md) で、ビルドと起動の方法を確かめる
2. [`usage.md`](usage.md) の目次から、設定の書き方と、使う拡張機能の節を開く
3. Vim と違う動作に気付いたら [`vim-differences.md`](vim-differences.md)、動かないときは [`debugging.md`](debugging.md) を読む

エディタの構成を初めて調べるときは、次の順に読む。

1. [要件定義 1「目的」](requirements/01-purpose.md)、[要件定義 2「用語」](requirements/02-terms.md)、[要件定義 3「対象とする範囲」](requirements/03-scope.md)
2. [基本設計 1「全体の構成」](basic-design/01-01-executables.md)と[基本設計 2「本体のパッケージ構成」](basic-design/02-packages.md)
3. [`development.md`](development.md) の「ディレクトリ構成」

要件を実装するか、動作を変更するときは、次の順に読む。

1. [`requirements.md`](requirements.md) の目次から、対象の要件がある節を開く
2. [`progress.md`](progress.md) で、対象の要件 ID の注釈があるソースとテストの位置を調べる
3. [`basic-design.md`](basic-design.md) の目次から、対象の機能の節を開く
4. 注釈の書き方を[基本設計 9「要件との対応」](basic-design/09-requirements-trace.md)で確かめる

文書を書くか直すときは、先に [`writing-conventions.md`](conventions/writing-conventions.md) を読む。
