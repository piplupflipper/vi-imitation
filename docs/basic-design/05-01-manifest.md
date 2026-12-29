[基本設計](../basic-design.md)

## 5. 拡張機能

### 5.1 宣言ファイル

拡張機能は、実行ファイルと同じディレクトリに宣言ファイルを置く（FR-13）。
本体は、起動時に宣言ファイルだけを読み、拡張機能のプロセスは起動しない（FR-14、NFR-04）。

宣言ファイルの例を示す。

```jsonc
{
  // 拡張機能の ID。ドットリピートの記録と設定で使う
  "id": "surround",
  "command": "./vi-imitation-ext-surround",
  // 起動の契機（本体が拡張機能のプロセスを起動する条件）。どれか 1 つが成り立った時点で起動する
  "activation": [
    { "on": "operator", "id": "surround.add" },
    { "on": "filetype", "pattern": "markdown" }
  ],
  // 追加する操作。キーとの対応は利用者の設定で上書きできる
  "contributes": {
    "operators": [{ "id": "surround.add", "keys": "ys" }],
    // 本体の既定のキーと同じキーは登録できない。is は本体の既定のキーなので（#818）、実際には別のキーにする
    "textObjects": [{ "id": "surround.inner", "keys": "is" }]
  }
}
```

`command` の相対パスは、宣言ファイルのあるディレクトリから解決する。
本体は `command` を `PATH` から探さない。

`command` に渡す引数の列 `args`（基本設計 6.7「宣言ファイルと設定に足す項目」）は、本体が解決せずにそのまま渡す。
`--socket` のように、パスでない引数もあるためである。

拡張機能の子プロセスは、本体の作業ディレクトリを引き継ぐ。
拡張機能は、自分の作業ディレクトリを、本体の作業ディレクトリとして使える。
たとえば ACP の拡張機能は、`session/new` の `cwd` に本体の作業ディレクトリを渡す（基本設計 6.5「ACP」）。

本体は、宣言ファイルのディレクトリの絶対パスを、環境変数 `VI_IMITATION_EXTENSION_DIR`（`ext.EnvExtensionDir`）で拡張機能に渡す。
拡張機能は、宣言ファイルの隣に置いたファイル（スクリプトなど）を、この環境変数のディレクトリから探す。

段階 3 では、宣言ファイルで次の項目も使える。

| 項目 | 内容 | 関係する要件 |
|---|---|---|
| `contributes` の各項目の `description` | 操作の説明文。キーの一覧（基本設計 7.2「キーの既定値とヘルプ」）とヘルプに表示 | FR-90 |
| `contributes.commands` の `modes` | 既定のキー（`keys`）を割り当てるモードの列 | FR-497 |
| `contributes.commands` の `opens` | コマンドが開くものの種類。書ける値は、フォーカスを取る窓を表す `window` と、1 行の入力の問いを表す `input` | FR-518、FR-529 |
| `provides` | 引き受ける本体の操作の名前の列（`["definition", "hover"]` など、基本設計 5.5「LSP と DAP の提供者の宣言」） | FR-94 |
| `contributes.popupKeys` | ポップアップの中だけで受け付けるキーと ID の組の列 | FR-69、FR-105、FR-269、FR-271 |
| `contributes.statusline` | ステータス行とタブ行に足す部品の ID と説明文（基本設計 7.1「見た目の設定」） | FR-92 |
| `noBufferSync` | true なら、バッファの同期を受け取らない指定 | FR-229 |
| `windowEvents` | true なら、窓の変化の知らせ `window/change` を受け取る指定 | FR-235 |
| `formatOnSaveSetting` | 宣言したファイルの種類を保存の前に必ず整形することの宣言。値は、その整形をやめる設定の場所（JSON Pointer） | FR-506 |

`contributes.commands` の `modes` には、`normal` と `visual` を書ける（#822）。
`visual` を書くと、行単位の選択のときもキーを受け付ける。
`modes` を省いたコマンドのキーは、ノーマルモードだけで受け付ける。
選んだ範囲を使うコマンド（ACP の `acp.ask`）は、`modes` に `visual` を書く。
`modes` は拡張機能 API 0.50.0 で使える。
それより古い本体は `modes` を読まずに捨て、キーをノーマルモードに割り当てる。

`contributes.commands` の `opens` に `window` を書いたコマンドでは、本体は、窓が出るまでに打ったキーを出た窓に渡す（#791、基本設計 5.4「窓を開くコマンド」）。
拡張機能は、`command/execute` の `windowToken` で受け取った番号札を、窓を開くリクエストの `windowToken` に付けて返す。
窓は、フォーカスを取るポップアップと、フォーカスを移して分割するペイン（FR-531、拡張機能 API 0.59.0 から）である。
`input` を書いたコマンドでは、1 行の入力の問い（`input/ask`）が届くまでに打ったキーを、問いの答えにする（FR-529）。
番号札は、`input/ask` の `windowToken` に付けて返す。
ほかの値と、`contributes.commands` のほかの項目（`contributes.popupKeys` など）に書いた `opens` は、警告にして無視する。
`opens` は拡張機能 API 0.56.0 で、値 `input` は 0.58.0 で使える。
それより古い本体は `opens` を読まずに捨て、窓が出る前に打ったキーを元のバッファに渡す。

`contributes.popupKeys` の項目は、`contributes` のほかの項目と同じ形（`id`、`keys`、`description`）で書く（#236）。
利用者がポップアップの中でそのキーを打つと、本体は `view/key` で ID を拡張機能へ知らせる（基本設計 1.4「ポップアップとペインの表示の部品」）。
項目には、次の指定も書ける。

- `action` に `select` を書くと、本体は `view/key` を送る代わりに、そのキーを `<CR>` と同じく扱う（基本設計 1.4「部品を出す場所の指定」、#286）
- `action` に `view.child-next`、`view.child-prev`、`view.child-first`、`view.child-last` のどれかを書くと、本体は拡張機能を呼ばずに切り替えの部品の子を切り替える（基本設計 1.4「切り替えの部品の子の状態と操作」、#416）
- `children` に切り替えの部品の子の ID を並べると、本体は並べた子を出しているときだけキーを受け付ける（#416）

`contributes.statusline` の部品の ID は、拡張機能の ID と `.` で始め、その後に `.` を含めない（`ext.StatusLinePart`、#238）。
部品を足す拡張機能は、`activation` を空にしてよい。

`noBufferSync` が true の拡張機能へは、本体はバッファの同期の通知（`buffer/open`、`buffer/change`、`buffer/close`、`buffer/didSave`）を送らない（`ext.Manifest.NoBufferSync`、基本設計 5.3「メッセージ」、#367）。
`noBufferSync` は、`saveHook` と、`contributes` の `operators`、`motions`、`textObjects` とは併せて書けない。

`windowEvents` が true の拡張機能は、稼働中のときに `window/change` を受け取る（基本設計 5.3「メッセージ」、基本設計 6.7「窓の変化の知らせ」、#369）。
`windowEvents` は起動の契機にならない。

`formatOnSaveSetting` を書いた拡張機能は、宣言したファイルの種類のバッファを、保存の前に必ず整形する（`ext.Manifest.FormatOnSaveSetting`、#968）。
値は、拡張機能に向けた設定（`extensions.settings.<ID>`）の中で、保存の前の整形をするかどうかを真偽値で書く項目を指す JSON Pointer である。
指した値が false なら整形をやめているものとし、項目が無ければ整形するものとする。
本体は、止まっている拡張機能の整形を省いたことを `:w` の後に知らせるかどうかを、この宣言で決める（基本設計 6.7「保存の流れ」）。
設定の形を本体のコードに書かず、宣言ファイルに書くのは、`settingsFileType` の契機（基本設計 6.7「宣言ファイルと設定に足す項目」）と同じ理由による。

- 宣言したファイルの種類は、宣言ファイルの `filetype` の契機と、`settingsFileType` の契機から作った種類である。利用者が設定の `extensions.activation` で足した種類は、整形ツールの設定があるとは限らないので含まない
- 整形ツールの拡張機能は、`/formatOnSave` を書く
- 整形をやめる設定を持たない拡張機能は、設定に無い項目（`/formatOnSave` など）を書き、必ず整形することだけを宣言する
- LSP の拡張機能は書かない。整形するかどうかが、言語サーバーが対応するかどうかで決まるためである。書かない拡張機能では、本体は、実際に整形したことのあるファイルの種類でだけ知らせる
- `saveHook` が true で、`provides` に `format` のある拡張機能だけに書ける

`formatOnSaveSetting` は拡張機能 API 0.53.0 で使える。
それより古い本体は、未知の項目として警告を出し、保存の動作は変えない。

段階 3 の拡張機能の宣言ファイルの例を示す。

```jsonc
{
  "id": "lsp",
  "command": "./vi-imitation-ext-lsp",
  // 本体の操作のうち、この拡張機能が引き受けるもの（基本設計 5.5「LSP と DAP の提供者の宣言」）
  "provides": ["definition", "hover", "format", "references", "rename"],
  "contributes": {
    "commands": [
      { "id": "lsp.root", "description": "言語サーバーの根を見るか指定する" }
    ]
  }
}
```
