# vi-imitation の AGENTS.md

このファイルは、Go で書いた Vim 風のターミナルエディタ `vi-imitation` のリポジトリを変更するコーディングエージェントが、最初に読む指示である。
同じディレクトリの `CLAUDE.md` は `@AGENTS.md` の 1 行だけで、Claude Code はこの import でこのファイルを読み込む。

規則の本文は、次の表の文書にある。
このファイルの要約と表の文書が食い違うときは、表の文書に従う。

## 正の文書の索引

| トピック | 正の文書 |
|---|---|
| エディタの概要、起動とインストールの方法 | [`README.md`](README.md) |
| `docs/` の区分と読む順序 | [`docs/README.md`](docs/README.md) |
| 要件と要件 ID | [`docs/requirements.md`](docs/requirements.md)（目次）と [`docs/requirements/`](docs/requirements/) |
| 用語 | [`docs/requirements/02-terms.md`](docs/requirements/02-terms.md) |
| 要件を満たすための構成 | [`docs/basic-design.md`](docs/basic-design.md)（目次）と [`docs/basic-design/`](docs/basic-design/) |
| パッケージの責務と層、並行処理の方針 | [`docs/basic-design/02-packages.md`](docs/basic-design/02-packages.md) |
| 詳細設計 | コードと doc コメント（`go doc ./internal/buffer` など） |
| 要件 ID をコードに書く注釈（`req:`） | [`docs/basic-design/09-requirements-trace.md`](docs/basic-design/09-requirements-trace.md) |
| 要件ごとの実装とテストの有無 | [`docs/progress.md`](docs/progress.md) |
| 設定、キー、Ex コマンド、標準の拡張機能の使い方 | [`docs/usage.md`](docs/usage.md)（目次）と [`docs/usage/`](docs/usage/) |
| 拡張機能の作り方 | [`docs/agent/extensions.md`](docs/agent/extensions.md) |
| Vim と違う動作のうち、直さないと決めたもの | [`docs/vim-differences.md`](docs/vim-differences.md) |
| 動かないときと画面が崩れるときの調べ方 | [`docs/debugging.md`](docs/debugging.md) |
| 開発に必要なもの、`make` のターゲット、ディレクトリ構成 | [`docs/development.md`](docs/development.md) |
| 文章の書き方 | [`docs/conventions/writing-conventions.md`](docs/conventions/writing-conventions.md) |
| 開発の流れ（issue、worktree、PR、レビュー、マージ） | [`.claude/skills/dev-cycle/SKILL.md`](.claude/skills/dev-cycle/SKILL.md) |
| 実装の規約、Vim の動作との突き合わせ、コミットと PR の書き方 | [`.claude/skills/dev-cycle/worker.md`](.claude/skills/dev-cycle/worker.md) |
| レビューの手順と観点 | [`.claude/skills/dev-cycle/reviewer.md`](.claude/skills/dev-cycle/reviewer.md) |
| 作業中の禁止、シェルの環境変数、一時ファイルの置き場所 | [`.claude/skills/dev-cycle/common.md`](.claude/skills/dev-cycle/common.md) |

## 検査の入口

本体、`go test`、`make check` を実行する前に、[`common.md`](.claude/skills/dev-cycle/common.md) の「オーナーの環境」と「シェルの準備」を読み、シェルの環境変数を設定する。
開発に使うマシンは、リポジトリのオーナーが日常の作業にも使っている。
環境変数を設定しないで実行すると、オーナーが使っている端末多重化ソフトにペインが開き、オーナーの入力の履歴に試験のコマンドが残る。

変更の種類ごとに実行するコマンドは、次のとおりである。

| 変更 | コマンド |
|---|---|
| すべての変更（PR を作る前） | `make check` |
| `req:` の注釈、注釈のあるファイルの行数、要件の表の文 | `make progress` |
| `internal/editor` の、受け手が `session` のメソッドと、そこから呼ぶ処理 | `make session-check` |
| 設定、操作、Ex コマンド、拡張機能 API | `make docs` |
| 操作（`internal/command` の `operationRows` と、`internal/command/target` の `Motions` と `TextObjects`） | `go test ./internal/editor -run TestActionIDDoc` |
| 使い方の文書（`docs/usage/` と、目次の `docs/usage.md`）の見出しと説明の文 | `go test ./docs ./internal/editor ./internal/ui` |
| 文書（`docs/`、`.claude/skills/`、ルートの Markdown）の文章 | `make docs-lint` |

`make progress` か `make docs` を実行しないと、生成した内容が古いままになり、`make check` が失敗する。
`TestActionIDDoc` は、`docs/usage/` の「操作の ID の一覧」の表がコードと違うと失敗し、直すファイルの名前と、置き換える表を出力する。

`make check` が実行する検査は、[`Makefile`](Makefile) の `check` ターゲットが定める。
CI（[`.github/workflows/ci.yml`](.github/workflows/ci.yml)）は、`make check` の後に `make build-check`、`make footprint-check`、`make dist-check`、`make dist-smoke` も実行する。
ターゲットの一覧は `make help` で表示し、主なターゲットの説明は [`docs/development.md`](docs/development.md) の「開発」で読む。

## 禁止

ファイルと番号の扱いについての禁止は、次のとおりである。
このほかの作業中の禁止は、[`common.md`](.claude/skills/dev-cycle/common.md) の「毎回守る禁止」にある。

- 生成物を手で直さない。手で直した内容は、次の生成で消える。対象は、`docs/progress.md` の全体と、`docs/agent/*.md` の `<!-- generated:<名前>:begin -->` から `<!-- generated:<名前>:end -->` までである（[`writing-conventions.md`](docs/conventions/writing-conventions.md)「画面の文言と生成する範囲」）
- 要件 ID、要件定義と基本設計の章と節の番号、`docs/requirements/` と `docs/basic-design/` のファイル名を変更しない。Go のコメントが番号と ID で参照しているためである。要件を削除するときは、ID を欠番にする（[`writing-conventions.md`](docs/conventions/writing-conventions.md)「変更しない番号と ID」）
- `req:` の注釈を、要件の振る舞いを実装した箇所と検証したテストのほかに付けない。型や定数を置いただけの箇所に付けると、`docs/progress.md` の状態が、振る舞いの無い要件を実装済みと示す（基本設計 9「要件との対応」、[`worker.md`](.claude/skills/dev-cycle/worker.md)「注釈と文言」）
- コミット、PR、issue、リポジトリのファイルに、手元のユーザー名を含むパスと非公開の URL を書かない。このリポジトリは公開している。パスは、`~/` で始めるか、リポジトリの中の相対パスで書く（[`common.md`](.claude/skills/dev-cycle/common.md)「毎回守る禁止」）

文章についての主な禁止は、次のとおりである。
括弧の中は、[`writing-conventions.md`](docs/conventions/writing-conventions.md) の節の名前である。

- ソースの箇所を行番号で指さず、パスと識別子で指す（「ソースの指し方」）
- 要件 ID、issue の番号、節の番号だけで対象を指さず、指す先の中身を添える（「参照の開き方」）
- 出典の無い主張と相対日付を書かず、推測を断定で書かない（「出典と日付と推測」）
- 作成日、状態、バージョンを文書に書かない（「作成日と状態とバージョン」）
- 変更の経緯を本文に書かず、現在の動作を書く（「改訂の織り込み」）
- 操作を比喩の動詞と口語の動詞で書かず、本体や拡張機能を擬人化しない（「比喩の動詞と口語の動詞」「機械の動作の書き方」）

## 崩してはならない前提

- 本体は cgo を使わない（NFR-02）。`make build` は本体を `CGO_ENABLED=0` でビルドし、`make build-check` が結果を検査する。cgo を使うのは、`Makefile` の `CGO_EXTENSIONS` に並べた拡張機能である
- `internal/` と `ext/` のパッケージは層に分かれ、上の層だけが下の層を import する。同じ層のパッケージどうしは import しない。パッケージを足すときと import を足すときは、層を確かめる（基本設計 2「本体のパッケージ構成」、[`02-packages.md`](docs/basic-design/02-packages.md)）
- バッファ、モード、レジスターなどの編集の状態は、イベントループの goroutine 1 つだけが読み書きする。編集の状態には排他制御が無いので、別の goroutine で行った処理の結果は、チャネルでイベントループへ送る（基本設計 2.1「並行処理の方針」、[`02-packages.md`](docs/basic-design/02-packages.md)）
