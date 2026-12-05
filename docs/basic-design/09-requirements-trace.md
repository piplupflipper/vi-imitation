[基本設計](../basic-design.md)

## 9. 要件との対応

要件定義の ID を、ソースとテストのコメントに注釈として書く。
注釈と要件定義を突き合わせた一覧を、[progress.md](../progress.md) として生成する。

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
| `make progress` | `docs/progress.md` を生成する |
| `make progress-check` | `docs/progress.md` が最新でなければ失敗する。要件定義に無い ID の注釈があっても失敗する。`make check` に含まれる |

一覧の「状態」は、注釈の有無だけから決まる。
「実装とテスト」は、実装とテストの両方に注釈があることを表し、要件を満たし終えたことは表さない。
要件を満たしたかどうかは、テストの内容で判断する。

Go のテストで検証しにくい要件は、検証の方法が決まるまで「未着手」または「実装のみ」のままになる。

### 9.1 ビルドと配布で満たす要件の検証

NFR-01、NFR-02、NFR-06 は、Go のソースではなく Makefile のビルドの指定（`CGO_ENABLED=0`、静的リンク、配布物の形）で満たす。
reqtrace は Makefile のコメントの注釈も実装として数える。
行頭が `#` の行に、Go と同じ形で `req:` を書く。
タブで始まるレシピの行は拾わない。

```makefile
# req: NFR-02
CGO_EXTENSIONS := vi-imitation-ext-treesitter
```

検証は、ビルドの生成物を読む Go のテスト（`internal/distcheck`）に書く。
テストは生成物のディレクトリを環境変数で受け取り、指定が無ければ飛ばすので、`make check` では実行されない。
CI は `make check` の後に、次のターゲットを実行する。

| ターゲット | 検証すること | 要件 |
|---|---|---|
| `make build-check` | 本体が `CGO_ENABLED=0` でビルドされ（`debug/buildinfo`）、tree-sitter の拡張機能を除く全ての実行ファイルの ELF に動的リンカーと共有ライブラリの指定が無い（`debug/elf`）。tree-sitter の拡張機能は glibc の動的リンカーと、glibc の共有ライブラリだけを要求する | NFR-01、NFR-02 |
| `make dist-check` | `make dist` の配布物で、宣言ファイルの `command` が同じディレクトリの実行ファイルを指し、その実行ファイルが静的（tree-sitter の拡張機能は glibc の共有ライブラリだけを要求する） | NFR-01、NFR-06 |
| `make dist-smoke` | C コンパイラと Go の無いコンテナ（glibc の版の違うもの、musl、busybox）に配布物を置き、本体と tree-sitter 以外の実行ファイルが起動する。tree-sitter の拡張機能は、新しい glibc のイメージ（Makefile の `DIST_SMOKE_TREESITTER_IMAGES`）で起動して Go のソースを解析し、古い glibc と musl のイメージでは起動しなくても失敗にしない | NFR-01、NFR-06 |

cgo を使う tree-sitter の拡張機能は、glibc に動的にリンクする（2026-11-20 のオーナーの裁定、#277）。
利用者の手元でビルドしたパーサの `.so` を `dlopen` で読む（6.1 の「利用者の設定に並べたパーサ」。FR-142）ためで、musl を静的にリンクした実行ファイルは `dlopen` を使えない。
このため、ビルドしたマシンの glibc が持つシンボルの版より古い glibc（AlmaLinux 8 の 2.28 など）と、musl の環境（Alpine）では、tree-sitter の拡張機能が起動せず、構文の色付けを使えない（要件定義の NFR-01）。
本体と、ほかの拡張機能は、引き続き静的にリンクする。
markdown の描画の拡張機能（6.13）も、文法を利用者の手元でビルドして `dlopen` で読む（2026-12-04 のオーナーの裁定。#521）ので、tree-sitter の拡張機能と同じく `CGO_EXTENSIONS` に入れ、glibc に動的にリンクする。
`make build-check`、`make dist-check`、`make dist-smoke` は、この拡張機能を tree-sitter の拡張機能と同じに扱う（`make dist-smoke` は、古い glibc と musl のイメージで起動しなくても失敗にしない）。
配布物には、静的にリンクするサードパーティのライセンスの文面を `licenses/` に同梱する。
本体にデータを写したもの（既定のアイコンの表の出どころの nvim-web-devicons と neo-tree.nvim。1.4 の「#295 のアイコン」）の文面も、`internal/ui/licenses/` から同じ `licenses/` に写す（Makefile の `DIST_DATA_LICENSES`）。
配布物は glibc を含まないので、glibc の文面は同梱しない。
理由と結果は [measurements/nfr-dist.md](../measurements/nfr-dist.md) に書く。

NFR-05 の上限（起動の時間と RSS）は、`make build` の生成物を測る検査で確かめる。
本体の実行ファイルの大きさは、2026-11-26 から要件ではなく努力目標で（要件定義の NFR-05 の注。#442）、検査はログに出すだけにする。
CI は `make build-check` の後に `make footprint-check` を実行する。

| ターゲット | 検証すること | 要件 |
|---|---|---|
| `make build-check` | 本体の実行ファイルの大きさをログに出す。大きさでは失敗しない（`internal/distcheck` の `TestBuildMainSize`。大きさは努力目標である。要件定義の NFR-05 の注） | なし |
| `make footprint-check` | 拡張機能なしで 10,000 行のファイルを偽の端末で開き、起動から文字を含む最初の画面までと、その後の本体の `VmRSS` を 20 回測った中央値が、20 ms 以下と 16 MiB 以下（`cmd/vi-imitation`） | NFR-05 |

測り方と、目標値を決めた根拠の実測は [measurements/nfr05-footprint.md](../measurements/nfr05-footprint.md) に書く。

段階 3 では、`make footprint-check` は端末多重化ソフトの外の構成（server と編集の client が 1 つのプロセス。FR-60）を測り、RSS はそのプロセスの値とする（仮）。
tmux の中の構成（server と編集の client が別のプロセス）の起動時間と RSS を NFR-05 の対象に含めるかは、10 章の未決の項目である。
