### yaegi の制限

同じソースは `go build` でも通るが、yaegi v0.16.3 では次の点が Go と違う（2026-11-16 に確かめた）。

- 組み込み関数の `max`、`min`、`clear` が無い（`undefined` の誤りになる）。`if a > b` で書く
- 標準ライブラリの、型の引数を取る関数（`slices.Sort`、`slices.Sorted`、`slices.Contains` など）は記号の表に無く、`undefined selector` の誤りになる。`sort.Strings`、`sort.Slice`、`for` の繰り返しで書く。使える記号は `vi-imitation --docs script-symbols <import のパス>` で確かめる
- ハンドラーに渡す関数リテラルの引数に名前を付けず、本体で変数を宣言すると、呼ばれたときに「reflect.Set: value of type context.Context is not assignable to type int」のような panic になる。使わない引数も `_` と名前を付ける（`func(_ context.Context, _ *server.Buffer, p *ext.CommandExecuteParams)`）

### スクリプトの出力と誤り

スクリプトの `os.Stdout` と `fmt.Print` などへの出力は、標準エラー出力へ書かれ、本体の記録（`--log`）に `extension stderr` の行として残る（[デバッグの案内](debugging.md)）。
`os.Stdin` は空で、読むとすぐ EOF になる。
本体との通信は `Run` が行うので、`Serve` に `os.Stdin` と `os.Stdout` を渡さない。

スクリプトを読み込めない（ファイルが無い、構文の誤り、`package main` でない、`func main` が無い、import できない、`max` のような使えない記号）ときは、理由を記録に書いて終わる。
構文の誤りは `パス:行:列: 内容` の形で書く。
本体はこれを拡張機能の異常として扱い、メッセージの行に「拡張機能 <ID> が異常終了しました」と出して起動し直し、失敗が続けば無効にする。
ハンドラーの中の panic は、そのリクエストの誤りの応答になり、スクリプトは動き続ける。
