# 開発の手引き

`vi-imitation` をソースからビルドして開発するための、必要なもの、起動の細部、`make` のターゲット、ディレクトリ構成をまとめる。
利用者向けの設定と使い方は [usage.md](usage.md) にある。

## 必要なもの

- Go（バージョンは [go.mod](../go.mod) を参照）
- make
- C コンパイラ（gcc など）。tree-sitter の拡張機能（`cmd/vi-imitation-ext-treesitter/`）が cgo で文法をコンパイルするので、`make check`、`make test`、`make build` に要る。本体は cgo を使わない。`make build` は tree-sitter の拡張機能をビルドしたマシンの glibc に動的にリンクする（NFR-01）
- git。tree-sitter と markdown の描画の拡張機能のテストが、手元に作った git のリポジトリからパーサを取得してビルドする（FR-142）
- markdown の描画の拡張機能の描画のテストを手元で流すときは、`make markdown-grammar` を 1 回打つ（下の表）

配布物の利用者には、C コンパイラも Go も要らない。
設定に並べた tree-sitter のパーサを使うときと、初めて Markdown を装飾するとき（文法を取得してビルドする）だけ、git と C コンパイラが要る（[使い方](usage.md)）。

リンターなどの開発ツールは、`make` が `go run` でバージョンを固定して実行するので、インストールは不要である。
初回の実行時だけ、ツールのビルドに数分かかる。

## 起動の細部

標準入力と標準出力が端末のときだけ起動する。
端末でなければ、`vi-imitation: 標準入力と標準出力が端末のときだけ起動できる` と出して終了コード 1 で終わる。

起動するとノーマルモードになり、Vim と同じキーで編集する。
`:w` で保存し、`:q` で終わる。
変更を保存していなければ `:q` は `E37` のエラーを出すので、変更を捨てて終わるには `:q!` を打つ。
Vim との違いは [docs/vim-differences.md](vim-differences.md) にある。

起動時に、設定ファイル（`$XDG_CONFIG_HOME/vi-imitation/config.jsonc`）と、拡張機能の宣言ファイル（`$XDG_DATA_HOME/vi-imitation/extensions/<名前>/manifest.json` と、本体の隣の `extensions/<名前>/manifest.json`）を読む。
置き場所と項目は仮で、`go doc ./internal/config` にある。
設定の誤りは、起動後にコマンドラインの行へ位置と内容を 1 行で出す（例: `config.jsonc:2:19: fixendofline は true か false にする`）。

`make build` は `bin/` に実行ファイルだけを作り、宣言ファイルを置かないので、`bin/vi-imitation` は標準の拡張機能を読まない（行のテキストオブジェクトの `dil` を打っても何も起きない）。
標準の拡張機能も使うときは、`make dist` で作る配布物の本体（`dist/vi-imitation-<コミット>-<OS>-<アーキテクチャ>/vi-imitation`）を起動する。
配布物では、宣言ファイルと実行ファイルが本体の隣の `extensions/<名前>/` に並ぶ。
設定ファイルの書き方、拡張機能のコマンドのキーへの割り当て、標準の拡張機能（LSP、DAP、ACP、MCP など）ごとのコマンドと使い方は [docs/usage.md](usage.md) にある。
端末は xterm の制御シーケンスで制御する（代替画面、bracketed paste、24 ビット色、カーソルの形）。terminfo は読まない。
実際の端末で動きを確かめたのは、2026-11-16 時点で tmux 3.4 の中だけである。

## 開発

```sh
make help    # ターゲットの一覧
make hooks   # コミット前に make check を実行する Git フックを有効にする（clone 後に 1 回）
make check   # 整形の検査、型チェック、リント、テストをまとめて実行（CI と同じ内容）
```

| コマンド | 内容 |
|---|---|
| `make fmt` | コードを整形する（gofumpt と goimports） |
| `make fmt-check` | 整形されていないファイルがあれば失敗する |
| `make typecheck` | 全パッケージをコンパイルし、`go vet` を実行する |
| `make lint` | golangci-lint を実行する。設定は [.golangci.yml](../.golangci.yml) |
| `make progress` | 要件ごとの進捗（`docs/progress.md`）を生成する。注釈の書き方は[基本設計の 9 章](basic-design/09-requirements-trace.md)を参照 |
| `make docs` | 本体に埋め込む文書（`docs/agent/*.md`）の一覧の部分を、コードの表（設定、操作、Ex コマンド、拡張機能 API）から生成する。表を変えたら打つ |
| `make docs-check` | `docs/agent/*.md` の一覧がコードの表とずれていれば失敗する |
| `make docs-lint` | 文章の規約が禁止する語か行番号の参照などが、対象の文書にあれば失敗する。検査の中身と直し方は、[文章の規約](conventions/writing-conventions.md)の「文章の検査」を参照 |
| `make test` | テストを実行する（データ競合の検出つき） |
| `make markdown-grammar` | markdown の描画の拡張機能のテストが使う tree-sitter-markdown を `~/.cache/vi-imitation-dev/tree-sitter-markdown` に取得する（ネットワークを使う。1 回だけ打つ）。取得してあれば、`make check` と `make test` がその文法の要るテストも流す。取得していなければ、それらのテストは飛ぶ（`make check` 自体はネットワークを使わない） |
| `make vuln` | 依存ライブラリの既知の脆弱性を調べる |
| `make build` | 実行ファイルを `bin/` に作る |
| `make build-check` | `make build` の後に、本体の `CGO_ENABLED=0` と全ての実行ファイルの静的リンクを検査する。本体の大きさはログに出すだけで、判定しない |
| `make dist` | 配布物（実行ファイルと宣言ファイル）を `dist/` にディレクトリと `tar.gz` で作る |
| `make dist-check` | `make dist` の後に、配布物の形を検査する |
| `make dist-smoke` | `make dist` の後に、ビルド用の道具の無いコンテナで配布物を起動する。Docker が要る |

Go はコンパイル言語なので、型チェックはコンパイルの一部として行われる。
`make typecheck` は、実行ファイルを残さずにコンパイルだけを行う。

## ディレクトリ構成

| パス | 内容 |
|---|---|
| `cmd/vi-imitation/` | エディタ本体の実行ファイルの入口 |
| `cmd/vi-imitation-mcp-bridge/` | MCP の中継コマンド。標準入出力と起動中のエディタの Unix ドメインソケットの間でメッセージを転送する |
| `cmd/vi-imitation-ext-line/` | 標準の拡張機能（行のテキストオブジェクト）の実行ファイルと宣言ファイル |
| `cmd/vi-imitation-ext-script/` | スクリプトの拡張機能（利用者が置く Go のソースファイル）を yaegi で実行する実行ファイル。宣言ファイルの `args` でスクリプトのパスを受け取る。スクリプトの書き方と yaegi の制限は [docs/usage.md](usage.md) の「スクリプトの拡張機能」にあり、`vi-imitation --docs script` でも読める |
| `cmd/vi-imitation-ext-treesitter/` | 標準の拡張機能（tree-sitter による構文ハイライト）の実行ファイルと宣言ファイル。cgo を使い、ビルドに C コンパイラが要る |
| `cmd/vi-imitation-ext-dap/` | 標準の拡張機能（DAP によるデバッグ）の実行ファイルと宣言ファイル。デバッグアダプター（既定は delve の `dlv dap`）を子プロセスとして起動する |
| `cmd/vi-imitation-ext-lsp/` | 標準の拡張機能（LSP のクライアント。診断、定義へ移動、ホバー、整形）の実行ファイルと宣言ファイル。言語サーバー（既定は Go の gopls）を子プロセスとして起動する |
| `cmd/vi-imitation-ext-acp/` | 標準の拡張機能（ACP のクライアント。プロンプトの送信、返答の表示、権限の確認、エディタの内容を通したファイルの読み書き）の実行ファイルと宣言ファイル。設定に書いたコーディングエージェントを子プロセスとして起動する |
| `cmd/vi-imitation-ext-mcp/` | 標準の拡張機能（MCP のサーバー。バッファの一覧と内容、カーソル位置、選択範囲、診断の取得、編集、ファイルを開く、保存のツール）の実行ファイルと宣言ファイル。中継コマンドからの接続を Unix ドメインソケットで受ける。本体が環境変数 `VI_IMITATION_MCP_SOCKET` のパスで起動時から待ち受け、最初の接続で起動してソケットを引き継ぐ（起動の契機 `socket`）。使い方はパッケージの doc（`go doc ./cmd/vi-imitation-ext-mcp`）にある |
| `cmd/vi-imitation-ext-git/` | 標準の拡張機能（git 連携。バッファのファイルを git の HEAD の版と見比べる）の実行ファイルと宣言ファイル。PATH の `git` を子プロセスとして起動する |
| `cmd/reqtrace/` | 要件ごとの進捗を生成するツール |
| `cmd/docgen/` | 本体に埋め込む文書（`docs/agent/*.md`）の一覧の部分を生成するツール（`make docs`） |
| `cmd/docslint/` | 文書が文章の規約に従っているかを検査するツール（`make docs-lint`） |
| `internal/distcheck/` | `make build` と `make dist` の生成物を検査するテスト |
| `internal/` | このリポジトリの中だけで使うパッケージ |
| `docs/` | 要件定義などの文書。区分と読む順序は [docs/README.md](README.md) に記載 |
| `docs/requirements/`、`docs/basic-design/` | 要件定義と基本設計の本文。章と節ごとのファイルに分けてあり、目次は `docs/requirements.md` と `docs/basic-design.md` にある |
| `docs/conventions/` | リポジトリの文書が従う規約（文章の書き方） |
| `docs/agent/` | 本体に埋め込み、`vi-imitation --docs` で出す AI エージェント向けの文書 |
| `docs/measurements/` | 計測の手順と結果 |
