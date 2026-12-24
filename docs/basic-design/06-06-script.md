[基本設計](../basic-design.md) / 6. 標準の拡張機能

### 6.6 スクリプト

スクリプトの拡張機能は、利用者が置く Go のソースファイルと宣言ファイルの組である（FR-10、FR-36）。
宣言ファイルの `command` に、スクリプトを実行する実行ファイル `vi-imitation-ext-script` を書く。
スクリプトのファイルは、宣言ファイルの `args`（基本設計 6.7「宣言ファイルと設定に足す項目」）に書き、引数として渡す。

本体は、スクリプトの拡張機能を、コンパイルする拡張機能と同じく 1 つのプロセスとして起動する。
`vi-imitation-ext-script` は、1 つのプロセスでスクリプトを 1 つだけ実行する。
1 つのスクリプトの無限ループや panic で、ほかのスクリプトを止めないためである（NFR-03）。

スクリプトは、コンパイルする拡張機能と同じ `ext` と `ext/server` を import して書き、既存のメソッド（基本設計 5.3「メッセージ」）で本体とやり取りする。
最初の範囲で追加するメソッドは無い。

yaegi を埋め込むプログラムは、スクリプトに使わせるパッケージの記号の表を `Use` で渡す。
README の例は、標準ライブラリの記号の表 `stdlib.Symbols` を渡している（[yaegi の README](https://github.com/traefik/yaegi)）。
`ext` と `ext/server` の記号の表は、yaegi の `extract` で生成し、`vi-imitation-ext-script` に埋め込む（`cmd/vi-imitation-ext-script/symbols.go` の `go:generate`）。
テスト `TestSymbolsUpToDate` は、生成したファイルが、今の `ext` と `ext/server` から生成し直したものと一致することを確かめる。

`vi-imitation-ext-script` は、yaegi を制限なしのモード（`Unrestricted`）で動かす。
悪意のある拡張機能から守ることは、要件の対象外である（要件定義 3.2「対象外」、NFR-03 の注）。
スクリプトは、コンパイルする拡張機能と同じく利用者の権限で動く別のプロセスなので、制限のモードは守りにならない。
制限のモードでは、環境変数が読めず、`os/exec` が使えず、`os.Exit` と `log.Fatal` が panic に置き換わる。
制限なしのモードでは、これらがコンパイルした Go と同じく動く。
`os.Exit` は、本体の監視がプロセスの終了として扱う。

スクリプトから外部のモジュールは import できない。
2026-11-16 に yaegi v0.16.3 で確かめた結果は次のとおりである。

- yaegi は、記号の表に無いパッケージを `GOPATH/src` の下のソースから探す。モジュールのキャッシュは探さないので、`go.mod` で取得したモジュールは import できない
- `GoPath` を指定すれば、`GOPATH/src` の形に置いたソースは import できる。`vi-imitation-ext-script` は `GoPath` を空にし、使わせるのを標準ライブラリと `ext` と `ext/server` に限る

スクリプトの書き方と宣言ファイルの例は、`cmd/vi-imitation-ext-script` のパッケージの doc コメントにある。
スクリプトは `package main` とし、`func main` で `server.Server` の `Run` を呼ぶ。
yaegi が Go の言語仕様と違う点の一覧は、`usage.md`「yaegi の制限」にある。

`args` に相対パスで書いたスクリプトは、`vi-imitation-ext-script` が宣言ファイルのディレクトリから解決する。
宣言ファイルのディレクトリは、本体が環境変数 `VI_IMITATION_EXTENSION_DIR` で渡す（基本設計 5.1「宣言ファイル」）。
子プロセスの作業ディレクトリは本体のものなので、作業ディレクトリからは解決しない。

`vi-imitation-ext-script` の実行ファイルは、複数のスクリプトで 1 つを共有できる。
共有するには、`command` に、共有の実行ファイルの絶対パスか、宣言ファイルのディレクトリからの相対パスを書く。
本体は `command` を `PATH` から探さないためである（基本設計 5.1「宣言ファイル」）。

`make dist` の配布物では、`vi-imitation-ext-script` は宣言ファイルを持たないので、本体と同じディレクトリに置かれる。
利用者のスクリプトの宣言ファイルは、拡張機能を探す規則（基本設計 7「設定」）のとおり、利用者のディレクトリ（`$XDG_DATA_HOME` の下）に置く。
このため、配布物の `vi-imitation-ext-script` を指すには、その宣言ファイルに、配布物を置いた場所のパスを書くことになる。
配布物を置いた場所を宣言ファイルに書かずに指す方法は、基本設計 10「未決の項目」にある。
