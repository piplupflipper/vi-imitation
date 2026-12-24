## スクリプトの拡張機能

Go のソースファイル 1 つを、コンパイルせずに拡張機能として動かせる。
配布物の `vi-imitation-ext-script` が、Go のインタープリター yaegi でスクリプトを実行する。

宣言ファイルとスクリプトは、`$XDG_DATA_HOME/vi-imitation/extensions/<ID>/` に置く。
`XDG_DATA_HOME` が空なら、`~/.local/share/vi-imitation/extensions/<ID>/` に置く。

次の例は、カーソルの行の前に `// hello` の行を入れるコマンド `hello.insert` である。

`extensions/hello/manifest.json`:

```json
{
  "id": "hello",
  "command": "/path/to/vi-imitation-<コミット>-<OS>-<アーキテクチャ>/vi-imitation-ext-script",
  "args": ["hello.go"],
  "activation": [{ "on": "command", "id": "hello.insert" }],
  "contributes": { "commands": [{ "id": "hello.insert", "description": "カーソルの行の前に // hello の行を入れる" }] }
}
```

`contributes` の各項目の `description` は、キーの一覧と `:help` に出る説明文である。
`description` は省いてもよい。

`extensions/hello/hello.go`:

```go
package main

import (
	"context"
	"log"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/ext/server"
)

func main() {
	s := server.New()
	s.Command("hello.insert", insert)
	if err := s.Run(context.Background()); err != nil {
		log.Fatal(err)
	}
}

// insert は、カーソルの行の前に "// hello" の行を入れる。
func insert(_ context.Context, _ *server.Buffer, p *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
	pos := ext.Position{Line: p.Cursor.Line, Byte: 0}
	edit := ext.Edit{Range: ext.Range{Start: pos, End: pos}, Text: "// hello\n"}
	return ext.CommandExecuteResult{OK: true, Transaction: &ext.Transaction{Edits: []ext.Edit{edit}}}, nil
}
```

本体を起動し直して `:hello.insert` を実行すると、カーソルの行の前に `// hello` が入る。

宣言ファイルの `command` には、配布物の `vi-imitation-ext-script` の絶対パスを書く。
配布物の場所を書かずに指す方法は、決まっていない（基本設計 10「未決の項目」）。
`args` の相対パスは、宣言ファイルのディレクトリを起点に解決される。

### スクリプトから使えるパッケージとメソッド

スクリプトが import できるのは、標準ライブラリのうち yaegi が記号の表を持つパッケージと、`github.com/piplupflipper/vi-imitation/ext` と `github.com/piplupflipper/vi-imitation/ext/server` だけである。
外部のモジュールは import できない。
`os.Getenv`、`os/exec`、`os.Exit`、`log.Fatal` は、コンパイルした Go と同じく動く。

ハンドラーは、`server.New` で作った `Server` に、操作の ID ごとに登録する。
登録には、`Command`、`Motion`、`TextObject`、`Operator` のメソッドか、それぞれの名前の末尾に `Async` を付けたメソッド（`CommandAsync` など）を使う。
登録した後に `Run` を呼ぶ。

拡張機能から本体へは、`Server` のメソッドでメッセージ、編集、ポップアップ、診断などを送る。
メソッドは、`ShowMessage`、`Edit`、`OpenPopup`、`SetDiagnostics` などである。

`ext/server` の関数とメソッドの一覧は、`vi-imitation --docs script` で読める。
使える標準ライブラリのパッケージと記号は、`vi-imitation --docs script-symbols <import のパス>` で読める。
たとえば `strings` パッケージの記号は、`vi-imitation --docs script-symbols strings` で読める。
