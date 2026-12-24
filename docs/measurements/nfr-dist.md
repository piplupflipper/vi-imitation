# 配布の形とリンク方式の検証

`make build` と `make dist` が作る実行ファイルのリンク方式と、配布物の形を検証した方法と結果の記録である（#66）。
結果には、2026-11-16 のものと、tree-sitter の拡張機能のリンク方式を変更した 2026-11-20 のものがある（#277）。
「tree-sitter 以外」のように書いた、実行ファイルごとのリンク方式は、記録した時点の構成についての記述である。

今の構成では、cgo を使う拡張機能は、tree-sitter の拡張機能と、記録の後に加わった markdown の描画の拡張機能の 2 つである（`Makefile` の `CGO_EXTENSIONS`、#521）。
どちらも、パーサを `dlopen` で読むために、glibc に動的にリンクする。

検証した要件は、次のとおりである。

| 要件 | 内容 |
|---|---|
| NFR-01 | 最近の Linux にファイルを置くだけでの動作。本体と拡張機能は別のファイル |
| NFR-02 | cgo を使わず、C の標準ライブラリに依存しない本体 |
| NFR-06 | 利用者のマシンにビルドツールを要求しない配布 |

検証の方法の要約は、基本設計 9.1「ビルドと配布で満たす要件の検証」にある。

## 結論

`make build` が作る実行ファイルのうち、tree-sitter の拡張機能を除くものは、全て静的にリンクされていて、動的リンカーと共有ライブラリを要求しない。
本体、MCP の中継コマンド、tree-sitter 以外の標準の拡張機能は、`CGO_ENABLED=0` でビルドされている。

cgo を使う tree-sitter の拡張機能は、2026-11-20 から glibc に動的にリンクする（#277）。
利用者の手元でビルドしたパーサの共有ライブラリを、`dlopen` で読むためである（FR-142）。
このため、古い glibc と musl の環境では、tree-sitter の拡張機能は起動せず、構文の色付けを使えない。
このエディタは、最近の Linux で動くことを目的とし、あらゆる環境で動くことは目的としない（2026-11-20 に決定、#277）。

2026-11-16 までは、tree-sitter の拡張機能も、musl を C の標準ライブラリとして静的にリンクしていた。
そのときの検証は、[tree-sitter の拡張機能を静的にリンクしていた理由](#tree-sitter-の拡張機能を静的にリンクしていた理由)と[2026-11-16 の結果](#2026-11-16-の結果)に記録として残す。

## tree-sitter の拡張機能を動的にリンクする理由

2026-11-20 に、利用者の手元でビルドしたパーサを `dlopen` で読めるかを、2 つのリンク方式について手元で確かめた（#277 の issue の表）。

| 項目 | 結果 |
|---|---|
| musl で静的にリンクした実行ファイルから `dlopen` | 使えない。`dlopen failed: Dynamic loading not supported` を返した |
| glibc に動的にリンクした実行ファイルから `dlopen` | 手元でビルドした tree-sitter-python v0.25.0 の `.so` を読めた |

この結果から、tree-sitter の拡張機能を glibc に動的にリンクし、利用者の手元で作ったパーサの `.so` を読み込む形に決めた（#277 の案 B1）。
古い glibc（AlmaLinux 8 の 2.28）と Alpine で構文の色付けを使えないことは、受け入れる。

`make build` は、tree-sitter の拡張機能を `CGO_ENABLED=1` で、ビルドしたマシンの C コンパイラと glibc でビルドする（`Makefile` の `CGO_EXTENSIONS`）。
2026-11-20 に Ubuntu（glibc 2.43、gcc 15.2.0）で作った実行ファイルは、次のとおりだった。

| 項目 | 結果 | 確かめ方 |
|---|---|---|
| 要求する共有ライブラリ | `libc.so.6` だけ | `readelf -d` の `NEEDED` |
| 要求する glibc のシンボルのバージョン | 最も新しいもので `GLIBC_2.34` | `objdump -T` |
| 大きさ | 6,677,096 バイト | `ls -l` |

要求するシンボルのバージョンは、ビルドしたマシンの glibc と C コンパイラで変わりうる。
CI（GitHub Actions の `ubuntu-latest`）で作った実行ファイルが要求するバージョンは、確かめていない。

## C の標準ライブラリの選び方

2026-11-16 に、tree-sitter の拡張機能を静的にリンクする方法として、次の 3 つを比べた。
手元で試したのは glibc 静的と musl（`musl-gcc`）で、zig cc は試していない。

| 案 | ライセンスの義務 | ビルドに使うもの | 確かめたこと |
|---|---|---|---|
| glibc 静的（`-extldflags "-static"` だけ） | LGPL-2.1-or-later の、再リンクの材料の提供 | `libc6-dev` の `libc.a` | 次の節の表の 3 環境で起動 |
| musl 静的（`CC=musl-gcc`） | MIT の、著作権の表示とライセンスの文面の添付 | Debian と Ubuntu の `musl-tools` | 次の節の表の 3 環境とビルドしたマシンで起動。静的にリンクした状態の `go test ./cmd/vi-imitation-ext-treesitter` が成功 |
| zig cc（`CC="zig cc -target x86_64-linux-musl"`） | musl 静的と同じ | バージョンを固定して取得する zig | 試していない |

musl 静的は、2026-11-16 に採用し、2026-11-20 にやめた。

glibc を静的にリンクして配る場合は、利用者がライブラリを差し替えて再リンクできるように、アプリケーション側のオブジェクトかソースを提供する義務が付く（LGPL 2.1 の 6 節）。
glibc を静的にリンクした実行ファイルも、2026-11-20 の調査では `dlopen` で `.so` を読めた。
ただし、リンカーは「静的にリンクしたアプリケーションの `dlopen` は、実行時にリンクしたときと同じ版の glibc の共有ライブラリを要する」と警告した。
古い glibc の環境では動かないので、glibc 静的にしても、動的にリンクしたときと同じ環境の制約が残る。
増えるのは、LGPL の再リンクの義務だけである。

## tree-sitter の拡張機能を静的にリンクしていた理由

2026-11-16 に静的なリンクを選んだのは、動的にリンクした実行ファイルが、当時の NFR-01 の対象に含まれる AlmaLinux 8 で起動しなかったためである。

tree-sitter の拡張機能（`cmd/vi-imitation-ext-treesitter`）は、文法を C でコンパイルするので cgo を使う。
`CGO_ENABLED=1` で普通にビルドすると、ビルドしたマシンの glibc に動的にリンクされる。
2026-11-16 に Ubuntu 24.04（glibc 2.39）で作った実行ファイルは、`objdump -T` の出力で `GLIBC_2.32` と `GLIBC_2.34` のシンボルを要求していた。
この実行ファイルと、静的にリンクした実行ファイルをコンテナで起動した結果は、次のとおりである。

| イメージ | C の標準ライブラリ | 動的にリンクした実行ファイル | glibc を静的にリンクした実行ファイル | musl を静的にリンクした実行ファイル |
|---|---|---|---|---|
| `almalinux:8-minimal`（8.10） | glibc 2.28 | `GLIBC_2.32' not found` で終了 | 起動する | 起動する |
| `alpine:3.24.1` | musl | `exec /x: no such file or directory`（動的リンカーが無い） | 起動する | 起動する |
| `busybox:1.36.1` | glibc | 起動する | 起動する | 起動する |

AlmaLinux 8 は、セキュリティの保守が 2029-05-31 まで続く（[AlmaLinux のリリースノートの一覧](https://wiki.almalinux.org/release-notes/)、2026-11-16 に参照）。
2026-11-16 の時点の NFR-01 は、メンテナンスされている一般的な Linux ディストリビューションで動くことを求めていた。
動的にリンクした実行ファイルは AlmaLinux 8 で起動しないので、NFR-01 を満たさないと判断した。
2026-11-20 に NFR-01 の対象を最近の Linux に絞ったので、tree-sitter の拡張機能については、この判断を改めた。

## 同梱するライセンスの文面

`make dist` は、実行ファイルに静的にリンクするサードパーティのライセンスの文面を `licenses/` に置く。

| パス | 内容 | 集め方 |
|---|---|---|
| `licenses/go/` | Go の標準ライブラリとランタイムの `LICENSE` と `PATENTS` | `$(go env GOROOT)` からコピー |
| `licenses/<モジュールのパス>/` | 依存するモジュールのライセンスの文面 | `go list -deps` で得たモジュールのディレクトリから `LICENSE*` をコピー |

依存するモジュールは、tree-sitter の Go の束縛と C の本体、Go と JSON の文法、yaegi、go-pointer、diff の go-udiff である。
go-udiff の文面は、`LICENSE-BSD` と `LICENSE-MIT` の 2 つである。
`go list -deps` には、配布する実行ファイルのパッケージと、本体につなぐことが決まっているパッケージを渡す。
渡すパッケージは `Makefile` の `DIST_LICENSE_PACKAGES` に並べてあり、本体につなぐことが決まっているパッケージは、2026-11-18 の時点で `internal/diff` である。

`internal/distcheck` の `TestDistLicenses` が、これらの文面が配布物にあることを確かめる。
2026-11-20 までは、musl の文面（`licenses/musl/copyright`）も置いていた。
tree-sitter の拡張機能は glibc に動的にリンクし、配布物は C の標準ライブラリを含まないので、2026-11-20 に外した。
利用者の手元でビルドしたパーサは配布物に含まないので、パーサの文面も置かない。

このリポジトリ自身のライセンスは、当面は付けないと決めた（2026-11-16、#43）。
このため、リポジトリに `LICENSE` は無い。

## 検査の一覧

リンク方式と配布物の形は、次の `make` のターゲットで検査する。
どれも CI で実行する。

| ターゲット | 検査の内容 | 対象の要件 |
|---|---|---|
| `make build-check` | `make build` が作る実行ファイルのリンク方式と `CGO_ENABLED` | NFR-01、NFR-02 |
| `make dist-check` | 配布物の宣言ファイル、リンク方式、ライセンスの文面 | NFR-01、NFR-06 |
| `make dist-smoke` | ビルドツールの無いコンテナに置いた配布物の起動 | NFR-01、NFR-06 |

`make build-check` が確かめる内容は、次のとおりである。

- 本体の build settings の `CGO_ENABLED` が `0` で、ELF に `PT_INTERP` と `DT_NEEDED` が無い
- tree-sitter 以外の全ての実行ファイルも静的で、`CGO_ENABLED=0` である
- tree-sitter の拡張機能は、`PT_INTERP` が glibc の `ld-linux` で、`DT_NEEDED` が glibc の共有ライブラリ（`libc.so.6` など）だけである（`TestBuildCgoGlibcDynamic`）

`make dist-check` が確かめる内容は、次のとおりである。

- 宣言ファイルの `command` が、同じディレクトリの実行ファイルを指す
- tree-sitter 以外の実行ファイルは静的で、tree-sitter の拡張機能は glibc の共有ライブラリだけを要求する
- ライセンスの文面がある

2 つの一覧は、記録した時点の内容である。
今の検査は、markdown の描画の拡張機能にも、tree-sitter の拡張機能と同じリンク方式の条件を当てはめる（`internal/distcheck` の `cgoBinaries`）。

`make build-check` と `make dist-check` は、`internal/distcheck` のテストを、生成物のディレクトリを環境変数（`VI_IMITATION_BUILD_DIR`、`VI_IMITATION_DIST_DIR`）で渡して実行する。
`make check` の `go test ./...` では環境変数が無いので、このテストは飛ばされる。

### コンテナでの起動の確認

`make dist-smoke` は Docker を使う。
コンテナはネットワークを切り（`--network none`）、配布物を読み取り専用で `/opt/vi-imitation` に置いて、`internal/distcheck/testdata/smoke.sh` で次を実行する。

- 本体と MCP の中継コマンドの `--version`
- 宣言ファイルのある拡張機能の、標準入力を閉じた起動。接続が閉じたので終了コード 0 で終わる
- スクリプトの実行環境 `vi-imitation-ext-script` の、引数なしの起動。使い方の表示を確かめる
- tree-sitter の拡張機能への、`initialize` と、Go のソースの `buffer/open` の送信。`decoration/set` が `keyword` と `function` の色を返すことを確かめる。文法の C のコードと、動的にリンクした glibc も、この確認で実行される

イメージは `debian:13.7-slim`、`almalinux:8.10-minimal`、`alpine:3.24.1`、`busybox:1.36.1` で、バージョンのタグで固定する。
どれも C コンパイラと Go を含まないので、起動できれば、ビルドツールを要求しないという NFR-06 の条件を満たす。

tree-sitter の拡張機能の起動と解析まで確かめるのは、`Makefile` の `DIST_SMOKE_TREESITTER_IMAGES`（`debian:13.7-slim` と `busybox:1.36.1`）だけである。
残りの `almalinux:8.10-minimal`（glibc 2.28）と `alpine:3.24.1`（musl）では、tree-sitter の拡張機能の起動を試し、結果を出力する。
起動しなくても、失敗にしない（`smoke.sh` の環境変数 `SMOKE_TREESITTER`）。

CI は、Docker Hub からの取得の失敗と配布物の起動の失敗を見分けるために、イメージの取得（`make dist-smoke-images`）を別のステップにする。
取得に失敗したら、10 秒後に 1 回だけ再試行する。

## 配布物の形

`make dist` は `dist/` を消してから `dist/vi-imitation-<版>-<OS>-<アーキテクチャ>/` を作り、同じ名前の `tar.gz` にまとめる。
次の配置は検証したときの記録で、後から `make dist` に加わった拡張機能とディレクトリ（`herdr-plugin/` など）は含まない。

```text
vi-imitation-<版>-linux-amd64/
├── vi-imitation                 本体
├── vi-imitation-mcp-bridge      MCP の中継コマンド
├── vi-imitation-ext-script      スクリプトの実行環境（宣言ファイルは利用者のスクリプトごとに置く）
├── extensions/
│   ├── dap/         manifest.json と vi-imitation-ext-dap
│   ├── line/        manifest.json と vi-imitation-ext-line
│   ├── lsp/         manifest.json と vi-imitation-ext-lsp
│   └── treesitter/  manifest.json と vi-imitation-ext-treesitter（glibc に動的にリンクする）
└── licenses/        サードパーティのライセンスの文面
```

本体は、利用者の `$XDG_DATA_HOME/vi-imitation/extensions/<名前>/`、本体の実行ファイルの隣の `extensions/<名前>/` の順に、拡張機能の宣言ファイルを検索する（要件定義 6「決定事項」）。
配布物の `extensions/<名前>/` は、2 つ目の場所に当たる。

## 2026-11-16 の結果

ブランチ `feat/66-nfr-verification` を Ubuntu 24.04、Go 1.27.4、musl 1.2.4（Ubuntu の `musl-tools` 1.2.4-2）でビルドし、`make build-check`、`make dist-check`、`make dist-smoke` が成功した。
`make dist-smoke` の 4 種類のイメージの全てで、次の結果になった。

- 本体と中継コマンドが、バージョンを表示した
- 4 個の拡張機能とスクリプトの実行環境が起動した
- tree-sitter の拡張機能が Go のソースを解析した

ビルドしたマシンで同じ確認のスクリプトを実行した結果も同じだった。

## 2026-11-20 の結果

ブランチ `feat/277-parser-fetch` を Ubuntu（glibc 2.43、gcc 15.2.0）でビルドし、`make build-check` と `make dist-check` が成功した。
`make dist-smoke` は、手元の Docker にイメージを足さないために手元では実行せず、GitHub Actions の CI（`ubuntu-latest`）で実行して成功した。

本体、中継コマンド、ほかの拡張機能、スクリプトの実行環境は、4 種類のイメージの全てで起動した。
tree-sitter の拡張機能の結果は、次のとおりだった。

| イメージ | tree-sitter の拡張機能 |
|---|---|
| `debian:13.7-slim` | 起動し、Go のソースを解析した |
| `almalinux:8.10-minimal` | 起動しない（想定どおり） |
| `alpine:3.24.1` | 起動しない（想定どおり） |
| `busybox:1.36.1` | 起動し、Go のソースを解析した |
