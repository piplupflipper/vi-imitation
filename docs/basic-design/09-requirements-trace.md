[基本設計](../basic-design.md)

## 9. 要件との対応

要件定義の ID を、ソースとテストのコメントに注釈として書く。
注釈と要件定義を突き合わせた一覧は、`cmd/reqtrace` が [progress.md](../progress.md) として生成する。

注釈は、コメントの行頭に `req:` と書き、その後に ID をカンマ区切りで並べる。

```go
// NextWord は、次の単語の先頭の位置を返す。
//
// req: FR-03
func NextWord(b *Buffer, from Position) Position {
```

```go
// req: FR-03
func TestNextWord(t *testing.T) {
```

| 注釈を書く場所 | 意味 |
|---|---|
| テスト以外のファイル | その要件を実装している |
| `_test.go` で終わるファイル | その要件を検証している |

| コマンド | 内容 |
|---|---|
| `make progress` | `docs/progress.md` の生成 |
| `make progress-check` | `docs/progress.md` が最新かどうかと、注釈の ID が要件定義にあるかどうかの検査 |

`make progress-check` は、`docs/progress.md` が最新でないか、要件定義に無い ID の注釈があると失敗する。
`make check` は、`make progress-check` を含む。

一覧の「状態」は、注釈の有無だけから決まる。
「実装とテスト」は、実装とテストの両方に注釈があることを表し、要件を満たし終えたことは表さない。
要件を満たしたかどうかは、テストの内容で判断する。

Go のテストで検証しにくい要件の状態は、検証の方法が決まるまで「未着手」か「実装のみ」のままになる。

### 9.1 ビルドと配布で満たす要件の検証

次の要件は、Makefile のビルドの指定（`CGO_ENABLED=0`、静的リンク、配布物の形）で満たす。

- ファイルを置くだけで、最近の Linux で動作する（NFR-01）
- 本体は cgo を使わない（NFR-02）
- 利用者のマシンにビルドツールを要求しない（NFR-06）

`cmd/reqtrace` は、Makefile のコメントの注釈も実装として数える。
注釈は、行頭が `#` の行に、Go と同じ形で `req:` と書く。
タブで始まるレシピの行の注釈は数えない。

```makefile
# req: NFR-01
CGO_EXTENSIONS := vi-imitation-ext-treesitter vi-imitation-ext-markdown
```

検証は、ビルドの生成物を読む Go のテスト（`internal/distcheck`）に書く。
テストは、生成物のディレクトリを環境変数で受け取る。
環境変数の指定が無ければテストをスキップするので、`make check` では検証しない。
CI は、`make check` の後に次のターゲットを実行する。

| ターゲット | 検証の対象 | 要件 |
|---|---|---|
| `make build-check` | `make build` が作る実行ファイルのビルドの指定とリンクの方式 | NFR-01、NFR-02 |
| `make dist-check` | `make dist` が作る配布物の宣言ファイルと、実行ファイルのリンクの方式 | NFR-01、NFR-06 |
| `make dist-smoke` | C コンパイラと Go の無いコンテナでの、配布物の起動 | NFR-01、NFR-06 |

`make build-check` は、本体が `CGO_ENABLED=0` でビルドされたことを `debug/buildinfo` で確かめる。
リンクの方式は、`debug/elf` で ELF を読んで確かめる。
cgo を使う拡張機能を除くすべての実行ファイルには、動的リンカーと共有ライブラリの指定が無い。
cgo を使う拡張機能は、glibc の動的リンカーと、glibc の共有ライブラリだけを要求する。

`make dist-check` は、宣言ファイルの `command` が、同じディレクトリの実行ファイルを指すことを確かめる。
その実行ファイルのリンクの方式も、`make build-check` と同じ基準で確かめる。

`make dist-smoke` は、glibc のバージョンが違うイメージ、musl のイメージ、busybox のイメージに配布物を置き、本体と、cgo を使わない実行ファイルが起動することを確かめる。
新しい glibc のイメージ（Makefile の `DIST_SMOKE_TREESITTER_IMAGES`）では、cgo を使う拡張機能が起動することと、tree-sitter の拡張機能が Go のソースを解析することも確かめる。
古い glibc と musl のイメージでは、cgo を使う拡張機能が起動しなくても失敗にしない。

cgo を使う拡張機能は、tree-sitter の拡張機能と、markdown の描画の拡張機能（基本設計 6.13「markdown の描画」）である（Makefile の `CGO_EXTENSIONS`）。
どちらも、glibc に動的にリンクする（#277、#521）。
利用者のマシンでビルドした共有ライブラリ（`.so`）を `dlopen` で読むためで、musl を静的にリンクした実行ファイルは `dlopen` を使えない。
tree-sitter の拡張機能は、利用者の設定に並べたパーサを読む（FR-142、基本設計 6.1「利用者の設定に並べたパーサ」）。
markdown の描画の拡張機能は、Markdown の文法を読む。

このため、ビルドしたマシンの glibc が持つシンボルのバージョンより古い glibc（AlmaLinux 8 の 2.28 など）と、musl の環境（Alpine）では、この 2 つの拡張機能が起動しない。
その環境では、構文の色付けと Markdown の装飾を使えない（NFR-01）。
本体と、ほかの拡張機能は、静的にリンクする。

配布物には、静的にリンクするサードパーティのライセンスの文面を `licenses/` に同梱する。
本体は、既定のアイコンの表（基本設計 1.4「項目のアイコン」）に、nvim-web-devicons と neo-tree.nvim のデータを取り込んでいる。
このデータのライセンスの文面も、`internal/ui/licenses/` から同じ `licenses/` にコピーする（Makefile の `DIST_DATA_LICENSES`）。
配布物は glibc を含まないので、glibc の文面は同梱しない。
リンクの方式を選んだ理由と、確かめた結果は、[measurements/nfr-dist.md](../measurements/nfr-dist.md) にある。

起動の時間と RSS の上限（NFR-05）は、`make build` の生成物を測る検査で確かめる。
本体の実行ファイルの大きさは、要件に含めない努力目標である（要件定義 5「非機能要件」の NFR-05 の注、#442）。
CI は、`make build-check` の後に `make footprint-check` を実行する。

| ターゲット | 検証の対象 | 要件 |
|---|---|---|
| `make build-check` | 本体の実行ファイルの大きさ。ログに出すだけで、判定なし（`internal/distcheck` の `TestBuildMainSize`） | なし |
| `make footprint-check` | 起動の時間が 20 ms 以下、本体の `VmRSS` が 16 MiB 以下（`cmd/vi-imitation` の `TestFootprintInPTY`） | NFR-05 |

`make footprint-check` は、拡張機能なしで 10,000 行のファイルを偽の端末で開く。
起動から文字を含む最初の画面までの時間と、その後の本体の `VmRSS` を 20 回測り、それぞれの中央値で判定する。
測り方と、目標値を決めた根拠の実測は、[measurements/nfr05-footprint.md](../measurements/nfr05-footprint.md) にある。

`make footprint-check` が測るのは、端末多重化ソフトの外の構成である。
この構成では、server と編集の client が 1 つのプロセスで動く（FR-60）ので、RSS はそのプロセスの値になる。
tmux の中の構成では、server と編集の client が別のプロセスになる。
この構成の起動時間と RSS を NFR-05 の対象に含めるかは、決まっていない（基本設計 10「未決の項目」）。
