[基本設計](../basic-design.md) / 6. 標準の拡張機能

### 6.6 スクリプト

スクリプトの拡張機能は、利用者が置く Go のソースファイルと宣言ファイルの組である（FR-10、FR-36）。
宣言ファイルの `command` に、スクリプトを実行する実行ファイル `vi-imitation-ext-script` を書き、スクリプトのファイルを引数として渡す。
このために、宣言ファイルに `args`（仮）を足す（6.7）。
本体は、スクリプトの拡張機能を、コンパイルする拡張機能と同じく 1 つのプロセスとして起動し、`vi-imitation-ext-script` はスクリプトを 1 つだけ実行する。
1 つのプロセスで複数のスクリプトを実行しないのは、1 つのスクリプトの無限ループや panic で他のスクリプトを止めないためである（NFR-03）。

スクリプトは、コンパイルする拡張機能と同じ `ext` と `ext/server` を import して書き、5.3 の既存のメソッドで本体とやり取りする。
最初の範囲で足すメソッドは無い。
yaegi を埋め込むプログラムは、スクリプトに使わせるパッケージの記号の表を `Use` で渡す。
README の例は、標準ライブラリの記号の表 `stdlib.Symbols` を渡している（[yaegi の README](https://github.com/traefik/yaegi)）。
`ext` と `ext/server` の記号の表は、yaegi の `extract` で生成し、`vi-imitation-ext-script` に埋め込む（`cmd/vi-imitation-ext-script/symbols.go` の `go:generate`）。
生成したファイルが、いまの `ext` と `ext/server` から生成し直したものと一致することを、テスト（`TestSymbolsUpToDate`）で確かめる。

`vi-imitation-ext-script` は、yaegi を制限なしのモード（`Unrestricted`）で動かす。
悪意のある拡張機能から守ることは対象外であり（要件定義 3.2、NFR-03 の注）、スクリプトはコンパイルする拡張機能と同じく利用者の権限で動く別のプロセスなので、制限のモードは守りにならない。
制限のモードでは、環境変数が読めず、`os/exec` が使えず、`os.Exit` と `log.Fatal` が panic に置き換わる。
制限なしのモードでは、これらがコンパイルした Go と同じく動き、`os.Exit` はプロセスの終了として本体の監視で扱われる。

スクリプトから外部のモジュールは import できない。
2026-11-16 に yaegi v0.16.3 で確かめた結果は次のとおりである。

- yaegi は、記号の表に無いパッケージを `GOPATH/src` の下のソースから探す。モジュールのキャッシュは探さないので、`go.mod` で取得したモジュールは import できない
- `GoPath` を指定すれば、`GOPATH/src` の形に置いたソースは import できる。`vi-imitation-ext-script` は `GoPath` を空にし、使わせるのを標準ライブラリと `ext` と `ext/server` に限る

スクリプトの書き方（`package main` と `func main` で `server.Server` の `Run` を呼ぶ）、宣言ファイルの例、yaegi が Go の言語仕様と違う点は、`cmd/vi-imitation-ext-script` のパッケージの doc に書く。

`args` に相対パスで書いたスクリプトは、`vi-imitation-ext-script` が、本体の渡す環境変数 `VI_IMITATION_EXTENSION_DIR`（5.1）の宣言ファイルのディレクトリから解決する。
子プロセスの作業ディレクトリは本体のものなので（5.1）、作業ディレクトリからは解決しない。

`vi-imitation-ext-script` の実行ファイルは、複数のスクリプトで 1 つを共有できる。
本体は `command` を `PATH` から探さないので（5.1）、共有するには、`command` に共有の実行ファイルの絶対パスか、宣言ファイルのディレクトリからの相対パスを書く。
`make dist` の配布物では、`vi-imitation-ext-script` は宣言ファイルを持たないので、本体と同じディレクトリに置かれる。
利用者のスクリプトの宣言ファイルは、7 章の拡張機能を探す規則では利用者のディレクトリ（`$XDG_DATA_HOME` の下）に置くので、配布物の `vi-imitation-ext-script` を指すには、その宣言ファイルに配布物を置いた場所のパスを書くことになる。
配布物を置いた場所を宣言ファイルに書かずに指す方法は未決である（10 章）。
