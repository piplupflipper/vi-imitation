### yaegi の制限

スクリプトのソースは `go build` でもビルドできるが、yaegi v0.16.3 では次の点が Go と違う（2026-11-16 に確認）。

- 組み込み関数の `max`、`min`、`clear` が無く、使うと `undefined` の誤りになる。代わりに `if a > b` で書く
- 標準ライブラリの、型の引数を取る関数（`slices.Sort`、`slices.Sorted`、`slices.Contains` など）は記号の表に無く、使うと `undefined selector` の誤りになる。代わりに `sort.Strings`、`sort.Slice`、`for` の繰り返しで書く。使える記号は `vi-imitation --docs script-symbols <import のパス>` で確かめる
- ハンドラーに渡す関数リテラルの引数に名前を付けず、関数の本体で変数を宣言すると、呼ばれたときに「reflect.Set: value of type context.Context is not assignable to type int」のような panic になる。使わない引数にも、`func(_ context.Context, _ *server.Buffer, p *ext.CommandExecuteParams)` のように `_` と名前を付ける

### スクリプトの出力と誤り

スクリプトが `os.Stdout` と `fmt.Print` などで書いた出力は、標準エラー出力へ書き出される。
この出力は、本体の記録（`--log`）に `extension stderr` の行として残る（[デバッグの案内](debugging.md)）。

`os.Stdin` は空で、読むとすぐ EOF になる。
本体との通信は `Run` が行うので、`Serve` に `os.Stdin` と `os.Stdout` を渡さない。

スクリプトを読み込めないとき、拡張機能のプロセスは理由を記録に書いて終わる。
読み込めないのは、次のどれかに当たるときである。

- ファイルが無い
- 構文の誤りがある
- `package main` でない
- `func main` が無い
- import できないパッケージを import している
- `max` のような使えない記号を使っている

構文の誤りは、`パス:行:列: 内容` の形で記録に書く。
本体は、読み込みの失敗を拡張機能の異常として扱い、メッセージの行に「拡張機能 <ID> が異常終了しました」と出して起動し直す。
失敗が続けば、その拡張機能を無効にする。

ハンドラーの中で panic が起きると、そのリクエストに誤りで応答し、スクリプトは動き続ける。
