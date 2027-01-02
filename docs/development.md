# 開発の手引き

`vi-imitation` をソースからビルドして開発するときに必要なもの、起動の細部、`make` のターゲット、ディレクトリ構成をまとめる。
利用者向けの設定と使い方は、[usage.md](usage.md) の目次から開く。

## 必要なもの

開発には、次のものが要る。

| 必要なもの | 用途 |
|---|---|
| Go（バージョンは [go.mod](../go.mod) を参照） | ビルドとテスト |
| make | ターゲットの実行 |
| C コンパイラ（gcc など） | `make check`、`make test`、`make build` での、cgo を使う拡張機能のコンパイル |
| git | tree-sitter の拡張機能と、markdown の描画の拡張機能のテスト |

cgo を使うのは、tree-sitter の拡張機能（`cmd/vi-imitation-ext-treesitter/`）と、markdown の描画の拡張機能（`cmd/vi-imitation-ext-markdown/`）である。
tree-sitter の拡張機能は、同梱する文法を cgo でコンパイルする。
`make build` は、この 2 つを、ビルドしたマシンの glibc に動的にリンクする（NFR-01）。
本体は cgo を使わない（NFR-02）。

この 2 つの拡張機能のテストは、手元に作った git のリポジトリからパーサを取得してビルドする（FR-142）。
同梱していない文法を使うテストも手元で実行するときは、`make markdown-grammar` と `make test-parsers` を 1 回ずつ実行する（[テストに使う文法の取得](#テストに使う文法の取得)）。

配布物の利用者には、C コンパイラも Go も要らない。
設定に並べた tree-sitter のパーサを使うときと、初めて Markdown を装飾するときだけ、文法を取得してビルドするので、git と C コンパイラが要る（[使い方](usage.md)）。

リンターなどの開発ツールは、`make` が `go run` でバージョンを固定して実行するので、インストールは不要である。
初回の実行時だけ、ツールのビルドに数分かかる。

## 起動の細部

### 端末の条件

本体は、標準入力と標準出力が端末のときだけ起動する。
端末でなければ、`vi-imitation: 標準入力と標準出力が端末のときだけ起動できる` と出して終了コード 1 で終わる。
引数に `-` を書いたときは、標準入力が端末でなくても起動する。
このときは、標準入力から読んだ中身を開き、キーの入力は `/dev/tty` から読む（FR-158）。

端末は、xterm の制御シーケンスで制御する（代替画面、bracketed paste、24 ビット色、カーソルの形）。
terminfo は読まない。
実際の端末で動きを確かめたのは、2026-11-16 時点で tmux 3.4 の中だけである。

### 基本の操作

起動するとノーマルモードになり、Vim と同じキーで編集する。
`:w` で保存し、`:q` で終わる。
変更を保存していなければ、`:q` は `E37` のエラーを出す。
変更を捨てて終わるには、`:q!` を実行する。
Vim との違いは [docs/vim-differences.md](vim-differences.md) にある。

### 起動時に読むファイル

本体は、起動時に次のファイルを読む。

- 設定ファイル（`$XDG_CONFIG_HOME/vi-imitation/config.jsonc`）
- 利用者が置いた拡張機能の宣言ファイル（`$XDG_DATA_HOME/vi-imitation/extensions/<名前>/manifest.json`）
- 本体の隣にある拡張機能の宣言ファイル（`extensions/<名前>/manifest.json`）

置き場所と項目の詳細は、`go doc ./internal/config` で読む。
設定の誤りは、起動後にコマンドラインの行へ、位置と内容を 1 行で出す（例: `config.jsonc:2:19: fixendofline は true か false にする`）。

`make build` は `bin/` に実行ファイルだけを作り、宣言ファイルを置かない。
このため、`bin/vi-imitation` は標準の拡張機能を読まない（行のテキストオブジェクトの `dil` を打っても何も起きない）。
標準の拡張機能も使うときは、`make dist` で作る配布物の本体（`dist/vi-imitation-<コミット>-<OS>-<アーキテクチャ>/vi-imitation`）を起動する。
配布物では、宣言ファイルと実行ファイルが本体の隣の `extensions/<名前>/` に並ぶ。

設定ファイルの書き方、拡張機能のコマンドのキーへの割り当て、標準の拡張機能（LSP、DAP、ACP、MCP など）ごとのコマンドと使い方は、[docs/usage.md](usage.md) の目次から開く。

## 開発

```sh
make help    # ターゲットの一覧
make hooks   # コミット前に make check を実行する Git フックを有効にする（clone 後に 1 回）
make check   # 整形の検査、型チェック、リント、テストをまとめて実行（CI と同じ内容）
```

### 検査とテスト

`make check` は、`make fmt-check`、`make typecheck`、`make lint`、`make test`、`make tidy-check`、`make session-check`、`make progress-check`、`make docs-check`、`make docs-lint` をまとめて実行する。

| コマンド | 内容 |
|---|---|
| `make fmt` | コードの整形（gofumpt と goimports） |
| `make fmt-check` | 整形の検査。整形されていないファイルがあれば失敗 |
| `make typecheck` | テストコードを含む全パッケージのコンパイルと `go vet` |
| `make lint` | golangci-lint の実行。設定は [.golangci.yml](../.golangci.yml) |
| `make test` | テストの実行（データ競合の検出つき） |
| `make tidy-check` | `go.mod` と `go.sum` の検査。整理済みでなければ失敗 |
| `make session-check` | `internal/editor` の、受け手が `session` のメソッドの検査。読み込んでいる client か操作中の client に依存する処理を新しく使えば失敗 |
| `make vuln` | 依存ライブラリの既知の脆弱性の検査 |

Go はコンパイル言語なので、型チェックはコンパイルの一部として行われる。
`make typecheck` は、実行ファイルを残さずにコンパイルだけを行い、続けて `go vet` を実行する。

`make session-check` が検出するもの、直し方、許すものの足し方は、`go doc ./cmd/sessioncheck` で読む。

### 文書の生成と検査

| コマンド | 内容 |
|---|---|
| `make progress` | 要件ごとの進捗（`docs/progress.md`）の生成 |
| `make progress-check` | `docs/progress.md` の検査。最新でなければ失敗 |
| `make docs` | 本体に埋め込む文書（`docs/agent/*.md`）の一覧の部分の生成 |
| `make docs-check` | `docs/agent/*.md` の一覧の検査。コードの表とずれていれば失敗 |
| `make docs-lint` | リポジトリの文書の検査。文章の規約が禁止する語か、行番号の参照などがあれば失敗 |

`make progress` が読む注釈の書き方は、[基本設計 9「要件との対応」](basic-design/09-requirements-trace.md)にある。
`make docs` は、コードの表（設定、操作、Ex コマンド、拡張機能 API）から一覧を生成するので、表を変えたら実行する。
`make docs-lint` は、`docs/` と `.claude/skills/` の下の Markdown と、`README.md`、`AGENTS.md`、`CLAUDE.md` を、一部の文書を除いて検査する。
検査の中身、除く文書の決め方、直し方は、[文章の規約](conventions/writing-conventions.md)の「文章の検査」にある。

### テストに使う文法の取得

次のターゲットは、リポジトリに同梱していない tree-sitter の文法を、ネットワークから取得する。
1 回だけ実行すればよい。

| コマンド | 取得する文法 | 置き場所 |
|---|---|---|
| `make markdown-grammar` | markdown の描画の拡張機能のテストが使う tree-sitter-markdown | `~/.cache/vi-imitation-dev/tree-sitter-markdown` |
| `make test-parsers` | tree-sitter の拡張機能のテストが使う、同梱していない言語の文法。取得した後に C コンパイラでビルド | `~/.cache/vi-imitation-dev/test-parsers` |

`make test-parsers` が取得する言語とコミットは、`Makefile` の `TEST_PARSERS` に並べてある。
取得してあれば、`make check` と `make test` は、その文法の要るテストも実行する。
取得していなければ、それらのテストは飛ばす。
`make check` 自体は、ネットワークから文法を取得しない。

### ビルドと配布物

| コマンド | 内容 |
|---|---|
| `make build` | 本体、MCP の中継コマンド、標準の拡張機能の実行ファイルを `bin/` に作成 |
| `make build-check` | `make build` の後に、本体の `CGO_ENABLED=0` と、実行ファイルのリンク方式を検査 |
| `make footprint-check` | `make build` の後に、本体の起動時間と RSS を検査（NFR-05） |
| `make dist` | 配布物を `dist/` に、ディレクトリと `tar.gz` で作成 |
| `make dist-check` | `make dist` の後に、配布物の形を検査 |
| `make dist-smoke-images` | `make dist-smoke` が使うコンテナのイメージを取得 |
| `make dist-smoke` | `make dist` の後に、ビルドツールの無いコンテナで配布物を起動。Docker が必要 |
| `make install` | `make dist` の後に、配布物を `~/.local/share/vi-imitation` にコピーし、`~/.local/bin` に本体の symlink を作成 |
| `make run` | 実行ファイルを `bin/` に残さずに本体を起動（`go run`） |
| `make clean` | ビルドの生成物（`bin/` と `dist/`）の削除 |

`make build`、`make dist`、`make dist-check`、`make dist-smoke`、`make install` は、実行するコマンドの代わりに、処理の段階を表示する。
`make dist` と、`make dist` を先に実行するターゲットは、作成した本体と `tar.gz` のパスも表示する。
失敗したコマンドのエラーは表示する。
実行するコマンドも表示するときは、`make dist V=1` のように `V=1` を渡す。
CI は、ログから失敗の原因を調べられるように、`V=1` を渡す。

`make build-check` は、cgo を使う 2 つの拡張機能が glibc の共有ライブラリだけを要求し、ほかの実行ファイルが静的にリンクされていることを確かめる。
本体の大きさはログに出すだけで、判定しない。

`make footprint-check` は、10,000 行のファイルを開く計測を繰り返し、最初の 3 回を捨て、続く 20 回の中央値で判定する（`cmd/vi-imitation` の `TestFootprintInPTY`）。

`make install` のコピー先は `INSTALL_DIR`、symlink の置き場所は `LINK_DIR` で変更できる。
使い方は、[README](../README.md) の「起動する」にある。

CI が `make check` の後に実行するターゲットは、[`.github/workflows/ci.yml`](../.github/workflows/ci.yml) にある。

## ディレクトリ構成

### 実行ファイル

`cmd/` の下に、実行ファイルごとのディレクトリがある。

| パス | 内容 |
|---|---|
| `cmd/vi-imitation/` | エディタ本体の実行ファイルの入口 |
| `cmd/vi-imitation-mcp-bridge/` | MCP の中継コマンド。標準入出力と、起動中のエディタの Unix ドメインソケットの間でメッセージを転送 |
| `cmd/reqtrace/` | 要件ごとの進捗を生成するツール（`make progress`） |
| `cmd/docgen/` | 本体に埋め込む文書（`docs/agent/*.md`）の一覧の部分を生成するツール（`make docs`） |
| `cmd/docslint/` | 文書が文章の規約に従っているかを検査するツール（`make docs-lint`） |
| `cmd/sessioncheck/` | `internal/editor` の `session` のメソッドが使う処理を検査するツール（`make session-check`） |

標準の拡張機能のディレクトリには、実行ファイルのソースと宣言ファイル（`manifest.json`）がある。
`cmd/vi-imitation-ext-script/` だけは、宣言ファイルを利用者がスクリプトごとに書くので、宣言ファイルが無い。

| パス | 機能 | 起動する外部のプログラム |
|---|---|---|
| `cmd/vi-imitation-ext-line/` | 行のテキストオブジェクト | なし |
| `cmd/vi-imitation-ext-treesitter/` | tree-sitter による構文ハイライトと、構文に沿ったテキストオブジェクト | パーサを取得してビルドするときの git と C コンパイラ |
| `cmd/vi-imitation-ext-markdown/` | Markdown のバッファの装飾 | 文法を取得してビルドするときの git と C コンパイラ |
| `cmd/vi-imitation-ext-lsp/` | LSP のクライアント。診断、定義へ移動、ホバー、整形など | 言語サーバー（既定は Go の gopls） |
| `cmd/vi-imitation-ext-dap/` | DAP によるデバッグ | デバッグアダプター（既定は delve の `dlv dap`） |
| `cmd/vi-imitation-ext-formatter/` | 外部の整形ツールによる整形 | 設定に書いた整形ツール |
| `cmd/vi-imitation-ext-git/` | git 連携。HEAD の内容との見比べ、変更したファイルの一覧など | PATH の `git` |
| `cmd/vi-imitation-ext-finder/` | ファジーファインダー | `fd`（`fdfind`）と `rg` |
| `cmd/vi-imitation-ext-filer/` | ツリー型のファイラ | `git` |
| `cmd/vi-imitation-ext-colorizer/` | 色コードの着色 | なし |
| `cmd/vi-imitation-ext-memusage/` | メモリの使用量の表示 | `ps`（`/proc` から子プロセスを調べられない環境だけ） |
| `cmd/vi-imitation-ext-acp/` | ACP のクライアント。プロンプトの送信、返答の表示、権限の確認、エディタの内容を通したファイルの読み書き | 設定に書いたコーディングエージェント |
| `cmd/vi-imitation-ext-mcp/` | MCP のサーバー。バッファの一覧と内容、カーソル位置、選択範囲、診断の取得、編集、ファイルを開く、保存のツール | なし |
| `cmd/vi-imitation-ext-script/` | スクリプトの拡張機能（利用者が置く Go のソースファイル）の yaegi での実行 | なし |

tree-sitter と markdown の描画の拡張機能は cgo を使うので、ビルドに C コンパイラが要る。

MCP の拡張機能は、中継コマンドからの接続を Unix ドメインソケットで受ける。
本体は、環境変数 `VI_IMITATION_MCP_SOCKET` のパスで起動時から待ち受け、最初の接続で拡張機能を起動してソケットを引き継ぐ。
本体が拡張機能を起動する条件（起動の契機）のうち、宣言ファイルの `socket` がこれに当たる。
使い方は、`go doc ./cmd/vi-imitation-ext-mcp` で読む。

スクリプトの拡張機能は、宣言ファイルの `args` でスクリプトのパスを受け取る。
スクリプトの書き方と yaegi の制限は、[docs/usage.md](usage.md) の目次の「スクリプトの拡張機能」から開く。
書き方は、`vi-imitation --docs script` でも読める。

### パッケージと文書

| パス | 内容 |
|---|---|
| `ext/` | 拡張機能 API の公開パッケージ |
| `ext/server/` | 拡張機能の作者が使う、本体とのメッセージのループ、バッファの複製、ハンドラーの登録 |
| `ext/childproc/` | 拡張機能の作者が使う、`Pdeathsig` を指定した子プロセスの起動 |
| `ext/expand/` | 拡張機能の作者が使う、設定の値の中の変数の展開 |
| `ext/listtext/` | 拡張機能の作者が使う、一覧の項目の文字列と絞り込みの入力の整形 |
| `ext/project/` | 拡張機能の作者が使う、プロジェクトの根、実行ファイル、Python の仮想環境の探索 |
| `internal/` | このリポジトリの中だけで使うパッケージ |
| `internal/distcheck/` | `make build` と `make dist` の生成物を検査するテスト |
| `scripts/` | 計測のツール（`nfr05-footprint.py`） |
| `config.example.jsonc` | 設定の例。`make dist` が配布物にコピー |
| `.githooks/` | `make hooks` が有効にする Git フック |
| `.github/workflows/` | CI の定義 |
| `.claude/skills/` | 開発の流れ（issue、worktree、PR、レビュー、マージ）の手順 |
| `docs/` | 要件定義などの文書。区分と読む順序は [docs/README.md](README.md) に記載 |
| `docs/requirements/`、`docs/basic-design/` | 章と節ごとに分けた、要件定義と基本設計の本文。目次は `docs/requirements.md` と `docs/basic-design.md` |
| `docs/usage/` | 章と節ごとに分けた、使い方の本文。つないだ文書を本体に埋め込み、`:help` で表示。目次は `docs/usage.md` |
| `docs/conventions/` | リポジトリの文書が従う規約（文章の書き方） |
| `docs/agent/` | 本体に埋め込み、`vi-imitation --docs` で出す AI エージェント向けの文書 |
| `docs/measurements/` | 計測の手順と結果 |
| `docs/img/` | 基本設計の本文に表示する図 |

`bin/` と `dist/` は、`make build` と `make dist` の生成物を置くディレクトリで、git の管理の対象にしない。
