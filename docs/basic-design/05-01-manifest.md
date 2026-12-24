[基本設計](../basic-design.md)

## 5. 拡張機能

### 5.1 宣言ファイル

拡張機能は、実行ファイルと同じディレクトリに宣言ファイルを置く（FR-13）。
本体は、起動時に宣言ファイルだけを読み、拡張機能のプロセスは起動しない（FR-14、NFR-04）。

宣言ファイルの例を示す。
項目の名前は仮である。

```jsonc
{
  // 拡張機能の ID。ドットリピートの記録と設定で使う
  "id": "surround",
  "command": "./vi-imitation-ext-surround",
  // 起動の契機。どれか 1 つが成り立った時点で起動する
  "activation": [
    { "on": "operator", "id": "surround.add" },
    { "on": "filetype", "pattern": "markdown" }
  ],
  // 追加する操作。キーとの対応は利用者の設定で上書きできる
  "contributes": {
    "operators": [{ "id": "surround.add", "keys": "ys" }],
    // 本体の既定のキーと同じキーは登録できない（is は、#818 で本体の既定のキーになったので、今は別のキーにする）
    "textObjects": [{ "id": "surround.inner", "keys": "is" }]
  }
}
```

`command` の相対パスは、宣言ファイルのあるディレクトリから解決する。
本体は `command` を `PATH` から探さない。
`args`（6.7）は解決せずにそのまま渡す。
`--socket` のように、パスでない引数もあるためである。

拡張機能の子プロセスの作業ディレクトリは、本体の作業ディレクトリを引き継ぐ。
ACP の拡張機能が `session/new` の `cwd` に本体の作業ディレクトリを渡すように（6.5）、拡張機能は作業ディレクトリから本体の作業ディレクトリを知る。
宣言ファイルのディレクトリは、本体が環境変数 `VI_IMITATION_EXTENSION_DIR`（名前は仮。`ext.EnvExtensionDir`）に絶対パスで入れて渡す。
宣言ファイルの隣に置いたファイル（スクリプトなど）は、拡張機能がこの環境変数から探す。

段階 3 では、宣言ファイルに次の項目を足す（名前は仮）。

| 項目（仮） | 内容 | 関係する要件 |
|---|---|---|
| `contributes` の各項目の `description` | 操作の説明文。キーの一覧（7.2）とヘルプに出す | FR-90 |
| `contributes.commands` の `modes` | 既定のキー（`keys`）を効かせるモードの列。`normal` と `visual` を書け、`visual` は行単位の選択でも効く。省くとノーマルモードだけで効く。選んだ範囲を使うコマンド（ACP の `acp.ask`）のために足した（#822。拡張機能 API 0.50.0）。古い本体は読まずに捨て、キーをノーマルモードで効かせる | FR-497 |
| `provides` | 引き受ける本体の操作の名前の列（`["definition", "hover"]` など。5.5） | FR-94 |
| `contributes.popupKeys` | ポップアップの中だけで効くキーと ID の組の列。#236 で、`contributes` の他の項目と同じ形（`id`、`keys`、`description`）にし、打たれたら `view/key` で ID を知らせる形にした（1.4）。#286 で、`view/key` の代わりに `<CR>` と同じく扱わせる `action`（`select`）を足した（1.4 の「#286 の出す場所の指定」）。#416 で、切り替えの部品のどの子を出しているときに効くかを並べる `children` と、拡張機能を呼ばずに子を切り替える `action`（`view.child-next`、`view.child-prev`、`view.child-first`、`view.child-last`）を足した（1.4 の「#416 の切り替えの部品の実装」。仮） | FR-69、FR-105、FR-269、FR-271 |
| `contributes.statusline` | ステータス行とタブ行に足す部品の ID と説明文（7.1）。ID は拡張機能の ID と `.` で始め、その後に `.` を含めない（#238。`ext.StatusLinePart`）。部品を足す拡張機能は `activation` を空にしてよい | FR-92 |
| `noBufferSync` | true なら、本体はその拡張機能へバッファの同期（`buffer/open`、`buffer/change`、`buffer/close`、`buffer/didSave`）を送らない（5.3 の「#367 で」の段落。`ext.Manifest.NoBufferSync`）。`saveHook`、`contributes` の `operators`、`motions`、`textObjects` とは併せて書けない | FR-229 |
| `windowEvents` | true なら、稼働中のときに窓の変化の知らせ `window/change` を受け取る（5.3、6.7 の「窓の変化の知らせ」。#369）。起動の契機にはならない | FR-235 |

段階 3 の拡張機能の宣言ファイルの例を示す。

```jsonc
{
  "id": "lsp",
  "command": "./vi-imitation-ext-lsp",
  // 本体の操作のうち、この拡張機能が引き受けるもの（5.5）
  "provides": ["definition", "hover", "format", "references", "rename"],
  "contributes": {
    "commands": [
      { "id": "lsp.restart", "description": "言語サーバーを起動し直す" }
    ]
  }
}
```
