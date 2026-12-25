## 標準の拡張機能

配布物に入っている標準の拡張機能は次のとおりである。
「起動の契機」は、本体が拡張機能のプロセスを起動する条件で、宣言ファイル（`extensions/<ID>/manifest.json`）の `activation` に書いてある。
「前提条件」は、配布物のほかに要るソフトウェア、設定、ネットワークである。

| ID | 機能 | 起動の契機 | コマンド、キー | 前提条件 |
|---|---|---|---|---|
| `treesitter` | 構文ハイライト、構文に沿ったテキストオブジェクト、構文のまとまりの折りたたみ、関数とクラスの見出しを窓の上端に出す帯 | Go、JSON、JSONC（`.jsonc`）のファイルか、設定でパーサを足したファイルの種類のファイルを開いたとき | `an`、`in`、`aa`、`ia`、`:treesitter.context.toggle` | 同梱の言語はなし。パーサを足すなら PATH の `git` と C コンパイラ（`cc`） |
| `line` | 行のテキストオブジェクト | `il`、`al` を打ったとき | `il`、`al` | なし |
| `lsp` | 診断、LSP の操作（定義へ移動、ホバー、参照、シンボル、整形、名前の変更）、インレイヒント | Go のファイルを開いたとき | [LSP と DAP の既定のキー](#lsp-と-dap-の既定のキー)、`:lsp.inlayHints.toggle`（[インレイヒント](#インレイヒント)） | PATH の `gopls`。ほかの言語は、設定で足して入れる言語サーバー（[LSP](#lsp)） |
| `dap` | デバッグ（DAP の操作） | 操作を呼んだとき | [LSP と DAP の既定のキー](#lsp-と-dap-の既定のキー) | PATH の `dlv` |
| `acp` | コーディングエージェントとの対話（ACP のクライアント） | コマンドを呼んだとき | ビジュアルモードの `<Leader>k`、`:acp.prompt`、`:acp.cancel`、`:acp.show`（[ACP のエージェント](#acp-のエージェント)） | ACP で通信するエージェントと、その設定 |
| `mcp` | エディタの状態と編集の、MCP のツールとしての提供 | MCP のクライアントが最初に接続したとき | `:mcp.start` | MCP のクライアント |
| `git` | git に記録した内容との見比べ、ブランチとの差分があるファイルの一覧、カーソル行の blame、ファイルの更新履歴の一覧 | コマンドを呼んだとき | `<Leader>gd`、`:git.diffHead`、`<Leader>gV`、`:git.changes`、`<Leader>gv`、`:git.changesHead`、`<Leader>gb`、`:git.blameLine`、`<Leader>gh`、`:git.fileHistory` | PATH の `git`、端末多重化ソフト（tmux、herdr） |
| `finder` | ファジーファインダー（ファイル、検索、タブ、行、キー、コマンド、レジスター、ジャンプリスト） | コマンドを呼んだとき | [ファジーファインダー](#ファジーファインダー) | 検索には PATH の `rg`。ファイルの一覧には `fd`（`fdfind`）か `rg` があれば使用 |
| `filer` | ツリー型のファイラ | コマンドを呼んだとき | `<Leader>e`、`<Leader>E`、[ファイラ](#ファイラ) | gitignore されたものを隠すには PATH の `git`。分割したペインに出すには端末多重化ソフト（tmux、herdr） |
| `formatter` | 保存の前と `gq`、`:format` での、外部の整形ツールによる整形 | 設定に整形ツールを書いたファイルの種類のファイルを開いたとき | `:w`、`gq`、`:format`（[整形ツール](#整形ツール)） | 設定に書いた整形ツール（biome、ruff など） |
| `memusage` | 本体と、拡張機能と言語サーバーなどのメモリの使用量（RSS）の、ステータス行への表示 | 部品 `memusage.rss` を `statusline` か `tabline` に並べたとき（本体の起動時）か、コマンドを呼んだとき | `:memusage.show`（[メモリの使用量](#メモリの使用量)） | Linux 以外では PATH の `ps` |
| `colorizer` | 色コード（`#ff0000`、`red` など）の範囲の、その色での着色 | 設定に書いたファイルの種類のファイルを開いたとき | なし（[色コードの着色](#色コードの着色)） | なし |
| `markdown` | 編集中のバッファの上での、Markdown の見出し、箇条書き、チェックボックス、コードブロック、引用、水平線、テーブル、強調、リンクの装飾 | Markdown（`.md`）のファイルを開いたとき | `:markdown.render.toggle`（[Markdown を装飾して見せる](#markdown-を装飾して見せる)） | 文法を取得してビルドする初回だけ、PATH の `git`、C コンパイラ（`cc`）、ネットワーク |

`treesitter` の構文ハイライトは、Go、JSON、JSONC の文法を同梱していて、設定でほかの言語のパーサを足せる。
構文に沿ったテキストオブジェクトのうち、構文のまとまりはすべての言語で使え、引数は Go で使える。

`git` では、次のことができる。

- バッファのファイルを、git の HEAD の内容と見比べる
- ブランチとの差分があるファイルの一覧から、ファイルを開いて見比べる
- カーソル行の blame をポップアップに出す
- ファイルの更新履歴の一覧から選んだコミット時点の内容と見比べる

### tree-sitter による構文ハイライト

<!-- help-words: treesitter -->

Go、JSON、JSONC のファイルを開くと、予約語、型、文字列、数値などに色が付く。
JSONC（ファイルの種類 `jsonc`）は、拡張子 `.jsonc` のファイルで、設定ファイル `config.jsonc` を含む。
JSONC のファイルは JSON と同じ規則で色を付け、コメントにも色が付く。
コメントと末尾のカンマを含んでいても、その後ろの文字列や数値に色が付く。
編集すると、その場で色が付け直される。
同梱のこれらの言語には、設定は要らない。

`an`/`in` は、構文のまとまりの全体と中身を選ぶ。
まとまりは、関数、`if` と `else`、`for`、型の宣言、オブジェクトや配列など、中に文や要素を持つものである。
中身は、`{}` や `[]` の内側や、関数の本体である。
同梱の言語と、パーサを足した言語のどれでも使える。

`an` と `in` は、`v`、`d`、`c` などと組み合わせて使う。
回数を付ける（`2an`）と、1 段ずつ外側のまとまりを選ぶ。
ビジュアルモードで繰り返す（`vanan`、`vinin`）と、今の選択より 1 段外側のまとまりへ選択を広げる。
ドットリピートとマクロでも繰り返せる。

`in` は、カーソルを含む中身だけを選ぶ。
関数の見出しや `if` の条件の上で `in` を打つと、その本体ではなく、外側のまとまりの中身を選ぶ。
カーソルを含む中身が無ければ何もしない。

`an` は、まとまりの後ろに区切りの `,` があればそれまで含める。
このため、JSON の要素や Go のテーブル駆動のテストの要素を `dan` で消しても `,` が残らない。

`else`、`elif` の節の中では、`an` は `if` の全体を選ぶ。
同じ位置の `in` は、その節の本体だけを選ぶ。

Go のファイルでは、ほかに `aa`/`ia` も使える。
`aa` は引数と区切りの `,` を、`ia` は引数 1 つを選ぶ。

まとまりは、言語ごとの表を使わず、構文木の形で決める（[基本設計](basic-design.md) 6.1）。
手掛かりにする形は、括弧、`body` などのフィールド、`fi` や `end` のような閉じる予約語である。
このため、次の書き方はまとまりにならず、中で `an` と `in` を打つと、外側のまとまりを選ぶか何もしない。

| 書き方 | まとまりにならない理由 |
|---|---|
| TOML の表（`[server]` から次の表まで） | 表の名前の後にキーと値の対が続くだけで、閉じる記号が無い |
| TSX の JSX の要素（`<ul>` から `</ul>` まで） | 開きの要素と閉じの要素で囲む形で、括弧でも予約語でもない。中の `{...}` と複数の行の `(...)` はまとまりになる |
| Python の `except` と `finally` の本体 | 文法が本体にフィールドの名前を付けていない。中の `an` は `try` の文の全体を、`in` は外側のまとまりの中身を選ぶ |
| Lua の中身の無い関数（`function empty() end`） | 本体のノードが無い |

#### 構文のまとまりを折りたたむ

`an` で選ぶまとまりのうち、2 行以上のものは、`za` や `zM` で折りたためる（キーは[折りたたみ](#折りたたみ)）。
設定は要らない。

- `if` と `else` は、まとめて 1 つの範囲になる
- 同じ行から始まるまとまりが複数あれば、最も外側のものだけを折りたためる（`run(func() {` は呼び出しの全体）
- `}, {` のように 1 つの行で前のまとまりが終わり次が始まるときは、前の範囲はその手前の行で終わる
- Python のデコレータは範囲に入らない。関数を閉じると、デコレータの行と `def` の行が残る

まとまりにならない書き方（上の表）は、折りたためない。
YAML の字下げの入れ子、TOML の表、HTML の要素は、括弧で書いた配列などを除いて折りたためない。

JSON、または全体が 1 つの括弧に入ったファイルで `zM` を打つと、ファイルの全体が 1 行になる。
`zo` を打つと、1 段ずつ開く。

入力の途中で括弧や引用符が閉じていない間も、離れた行の閉じている範囲は、そのまま残る。
書きかけの構文が正しくなると、範囲が付け直される。
ファイルに構文の誤りが残っていても（パーサが読めないマクロを含む C の関数など）、折りたためる。

次の書きかけのコードは、それだけで正しい構文として読めて、次の行の関数や文を取り込む。
このため、閉じている範囲が開くことがある。

| 言語 | 書きかけ | 開く範囲 |
|---|---|---|
| bash | `cat <<EOF` を打つ途中の `cat <` | すぐ下の `for` や `if` など。打ち終えても開いたままなので、`zc` で閉じ直す |
| TypeScript、TSX、JavaScript | `const A = () => {` を打つ途中の `const A = () =>` | すぐ下の関数。`{` を打つと、閉じた状態に戻る |
| Python | 閉じた関数の下の `def` の字下げ | 上の関数。字下げした関数が中に入るため、開いたままになる |

#### 関数とクラスの見出しを窓の上端に出す

<!-- help-words: treesitter.context.toggle -->

長い関数の中をスクロールすると、カーソルを含む関数、クラス、`if`、`for` などの見出しの行が、窓の上端の帯（[窓の上端の帯](#窓の上端の帯)）に外側から順に出る。
Neovim のプラグイン nvim-treesitter-context に当たる機能である。
見出しの行が窓の中に見えている間は出ない。

```text
    3 func outer(                        ← 帯（見出しの行。設定の例の multilineThreshold 1 で、複数行の見出しを 1 行に切り詰めた）
    7         for i := 0; i < a; i++ {   ← 帯
    8                 if i > 0 {           ← 帯（else の中でも if の行を出す。} else { の行は出さない）
   14                         _ = y        ← ここから本文
```

見出しにするのは、次のものである。
同梱の言語と、パーサを足した言語のどれでも出る。

- `an` と同じ構文のまとまりのうち、中に文の並びを持つもの（関数、クラス、`if`、`for`、型を持つ複合リテラルなど）
- そのまとまりの中の、予約語で始まる節（`} else if x {`、`elif x:`、`else:`、`except E:`、`finally:`、`case 1:`）

要素の並びは見出しにしない。
複数行の呼び出しの引数の `fmt.Println(` や、テストの表の要素の `{` がこれに当たる。

帯に出す行は、次のとおりに決まる。

- 見出しは、まとまりの最初の行から本体の前の行までである。関数の引数を複数の行に書いていれば、`) error {` の行までが見出しになる
- Go の `} else {` は、予約語で始まらない続きの行なので出さず、`if` の行だけを出す。`} else if a {` の後の `else` の中では、`} else if a {` の行を出す
- 帯はカーソルの行を隠さない。カーソルの上の行数より多い見出しは、外側から削る
- 帯の行には本文と同じ構文の色が付き、行番号の列にはその見出しの行の番号が出る。ノーマルモードで帯の行を押すと、その行へ移る
- 帯は 1 つの窓ごとに出る。端末多重化ソフトで分割したペインの client と、見比べの 2 つの client は、それぞれのカーソルで出る

`:treesitter.context.toggle` を実行すると、帯を出すかどうかが切り替わる（nvim-treesitter-context の `:TSContext toggle` に当たる）。
切り替えた結果はすべての窓に適用され、tree-sitter の拡張機能が起動し直すまで続く。
キーに割り当てるには、`keymap` に `{ "command": "treesitter.context.toggle" }` を書く（[keymap から Ex コマンドを呼ぶ](#keymap-から-ex-コマンドを呼ぶ)）。

設定は `extensions.settings.treesitter.context` に書く。
次の例は、nvim-treesitter-context の設定の `max_lines = 4` と `multiline_threshold = 1` に当たる値で、同梱の `config.example.jsonc` にも書いてある。

```jsonc
{
  "extensions": {
    "settings": {
      "treesitter": {
        "context": {
          // 深い入れ子で画面を占領しないよう、帯は 4 行まで
          "maxLines": 4,
          // 複数の行にまたがる見出しも、1 行に切り詰める
          "multilineThreshold": 1,
        },
      },
    },
  },
}
```

| 項目 | 内容 | 省いたとき |
|---|---|---|
| `context.enable` | 見出しの帯を出すか。`false` なら、`:treesitter.context.toggle` を実行するまで出さない | `true`（nvim-treesitter-context の既定） |
| `context.maxLines` | 帯の行数の上限。0 は上限なし（カーソルの上の行数まで） | 0（nvim-treesitter-context の既定） |
| `context.multilineThreshold` | 1 つの見出しに使う行数の上限。1 以上 | 20（nvim-treesitter-context の既定） |

nvim-treesitter-context とは、見出しにするものの決め方が違う（[基本設計](basic-design.md) 6.1 の「見出しの帯」）。
vi-imitation は、見出しにするものを構文木の形で決める。
nvim-treesitter-context は、言語ごとのクエリ（`queries/<言語>/context.scm`）で決める。
このため、次の表の書き方では、出る見出しが違う。
表の違いは、2026-11-22 に、Go、Python、TypeScript のファイルのすべての行で、窓の最初の行をカーソルの 1〜10 行上にした組を突き合わせて見つけたものである。

| 書き方 | vi-imitation | nvim-treesitter-context |
|---|---|---|
| Go の型の `switch`（`switch t := v.(type) {`）と、その `case int:` | 出す | 出さない（Go のクエリに `type_switch_statement` が無い） |
| Go の構造体の型の中の構造体の型（`opts struct {`） | 出す | 出さない |
| 見出しが複数の行にまたがるまとまりで、カーソルがその見出しの途中の行にあるとき（`tests := []struct {` のフィールドの行） | 外側のまとまりの見出しを出す | そのまとまりの見出しの、カーソルより上の行を出す |
| Python のリストの中のカーソル（`rows = [`） | `rows = [` の行を出す | 出さない（Python のクエリに代入とリストが無い） |
| TypeScript の `try {`、`} catch (e) {`、`} finally {` と、`switch` の `default:` | 出す | 出さない（TypeScript のクエリに無い） |
| TypeScript の複数行の呼び出し（`console.log(`） | 出さない | 出す（TypeScript のクエリの `call_expression`） |
| JSON の配列の中の要素の `{` と、ファイルの全体の `[` | 要素の `{` を出さず、全体の `[` を出す | 要素の `{` を出し、`[` を出さない（JSON のクエリに `array` が無い） |

nvim-treesitter-context の設定のうち、`mode`（窓の最初の行で決める `topline`）、`separator`、`min_window_height`、`trim_scope` に当たるものは無い。
見出しは、`trim_scope` の既定の `outer` と同じく、外側から削る。

#### ブロックの範囲を罫線で示す

設定で有効にすると、カーソルを含むブロックの範囲を、行頭の字下げの上に重ねる罫線で示す。
ブロックは、`an` で選ぶ構文のまとまりのうち、複数の行にわたる最も内側のもの（関数、`if`、`for`、オブジェクトなど）である。
Neovim のプラグイン hlchunk.nvim の `chunk` に当たる機能である。
既定では出さない。

```text
    3 ╔══─if a > 0 {       ← 設定の例の記号。始まりの行の字下げに角と横線
    4 ║       a++
    5 ║                    ← 空の行にも縦線
    6 ║       a += 2
    7 ╚══▶}                ← 終わりの行の字下げに角と横線と矢印
```

罫線を描く位置は、次のとおりに決まる。

- 罫線の列は、ブロックの始まりの行と終わりの行の字下げの小さい方から、字下げの 1 段の幅を引いた列である。1 段の幅は `indent.width` で、0 なら `tab.width` である
- トップレベルの関数のように始まりと終わりの行に字下げが無ければ、角と横線を描かず、本体の行の左の端に縦線だけを描く
- 縦線は、罫線の列が行頭の空白の中にある行と、空白だけの行に描く。罫線の列より左から本文が始まる行（行の最初から書いた生の文字列の続きなど）には描かない
- 罫線は本文の字下げに重ねて描くので、横にスクロールすると本文と一緒に動き、行を折り返すと最初の見た目の行に描く
- 罫線は、窓に見えている行とその前後の 1 画面分の行にだけ置く。そこから外へスクロールすると、待たずに置き直す。このため、ブロックが画面より大きくても、送る量は窓の大きさで決まる
- 空の行の縦線は、行末の記号（`whitespace.eol`）を覆わずにその右に描く
- タブ文字の途中の列の縦線は、タブ文字の記号の前の部分を覆わない
- 罫線のセルにも、選択の色と検索の一致の色が残る（hlchunk.nvim と同じ）

罫線は、カーソルが止まってから `delay` のミリ秒の後に描き直す。
同じブロックの中で動いただけなら描き直さない。
違うブロックへ移ったら、`duration` のミリ秒をかけて、始まりの行から終わりの行の矢印まで 1 本の線を引くように描く。
編集した後は、待たずに一度に描き直す。

構文の誤りを含むブロックの罫線は、色の名前 `chunk.error` の色（既定は赤）で描く。

同じファイルを複数の窓に出しているときは、最後にカーソルを動かした窓のカーソルで決めた罫線が、どの窓にも出る（hlchunk.nvim と同じ）。
見比べの 2 つの client は別のバッファなので、それぞれのカーソルで出る。

罫線を出している間は、ブロックの行の行番号の列にも、色の名前 `chunk.linenr` の色を付ける（hlchunk.nvim の `line_num` に当たる）。
既定は `#806d9c` の文字の色で、背景は `linenr` のままである。

- 行番号の色は、罫線と違い、カーソルが動くたびに `delay` を待たずに付け直す
- 構文の誤りを含むブロック（入力の途中で構文が一時的に壊れている間など）では、罫線は描くが行番号には色を付けない（hlchunk.nvim と同じ）
- 行を折り返した続きの行と、見比べの詰め物の行の行番号の列にも付く
- 行番号の列を出していなければ（`lineNumber.show` が `false`）付かない

設定は `extensions.settings.treesitter.chunk` に書く。
次の例は、hlchunk.nvim の設定の `duration = 100` と `delay = 100` に当たる値と、罫線の記号を書いたもので、同梱の `config.example.jsonc` にも書いてある。

```jsonc
{
  "extensions": {
    "settings": {
      "treesitter": {
        "chunk": {
          "enable": true,
          "delay": 100,
          "duration": 100,
          "symbols": { "horizontalLine": "═", "verticalLine": "║", "leftTop": "╔", "leftBottom": "╚", "rightArrow": "▶" },
        },
      },
    },
  },
}
```

| 項目 | 内容 | 省いたとき |
|---|---|---|
| `chunk.enable` | 罫線を出すか | `false`（hlchunk.nvim は `setup` で `enable` を書かないと出さない） |
| `chunk.delay` | カーソルが止まってから描き直すまでのミリ秒。0 から 10000 | 300（hlchunk.nvim の既定） |
| `chunk.duration` | 罫線を描く動きのミリ秒（0 から 10000）。0 か、`delay` が 0 なら一度に描く | 200（hlchunk.nvim の既定） |
| `chunk.errorSign` | 構文の誤りを含むブロックを `chunk.error` の色で描くか | `true`（hlchunk.nvim の `error_sign` の既定） |
| `chunk.maxFileSize` | この大きさ（バイト）以上のファイルには描かない。0 なら上限なし | 1048576（1 MiB。hlchunk.nvim の `max_file_size` の既定） |
| `chunk.symbols` | 罫線の記号。項目は次の表 | 次の表の既定（hlchunk.nvim の `chars` の既定） |

`chunk.maxFileSize` は、ファイルの大きさでなく、開いているバッファの中身の大きさ（改行が LF のとき）と比べる。

罫線の記号は、本体の `symbols` ではなく、`chunk.symbols` に書く。
どれも表示幅が 1 の文字 1 つで、書いた項目だけが変わる。

| `chunk.symbols` の項目 | 記号を描く箇所 | 既定 |
|---|---|---|
| `horizontalLine` | 横線 | `─` |
| `verticalLine` | 縦線 | `│` |
| `leftTop` | 左上の角 | `╭` |
| `leftBottom` | 左下の角 | `╰` |
| `leftArrow` | 始まりの行の本文の側の端 | `─` |
| `rightArrow` | 終わりの行の矢印 | `>` |

色は[配色](#配色)の `chunk`、`chunk.error`、`chunk.linenr` で変える。

hlchunk.nvim との違いは次のとおりである（[基本設計](basic-design.md) 6.1 の「ブロックの範囲の罫線」）。

- 行番号の列の色（hlchunk.nvim の `line_num`）を出すかの設定（`line_num.enable`）は無く、罫線を出していれば付ける
- ブロックを、ノードの種類の名前の表でなく、`an` と同じ構文の形で決める
- 本文の途中の空白と、罫線の列より短い行の行末より右には、縦線を描かない（hlchunk.nvim は罫線の列の 1 文字が空白なら描く）
- 字下げと罫線の列の差が 1 列なら、角だけを描く（hlchunk.nvim は、始まりの行では角の後の記号を本文の最初の文字に重ねる）
- 描く動きは、1 文字ずつでなく、16 ミリ秒以上の間隔で、間隔ごとに 1 つ以上の記号を描き足す
- 改行が CRLF のファイルでは、本体が行末の復帰を `^M` で描くので、空の行の縦線は `^M` の最初の列に重なる
- `straight`、`exclude_filetypes`、`textobject`（`an` を使う）の設定と、`indent` と `blank` の部品は無い

#### パーサを足す

同梱していない言語は、その言語の tree-sitter のパーサ（文法）の git のリポジトリとバージョンを、設定ファイルの `extensions.settings.treesitter.parsers` に書いて足す（FR-142）。
次の例は、tree-sitter-python の v0.25.0 を足すものである。
設定の例（`config.example.jsonc`）の `treesitter` の節にも、同じ例をコメントアウトして書いてある。

パーサは配布物に入っておらず、利用者の手元で取得してビルドする。
このため、パーサを足すと、PATH に `git` と C コンパイラが要る。
C コンパイラの既定は `cc` で、下の表の `compiler` で替えられる。
同梱の言語（Go、JSON、JSONC）の構文ハイライトだけを使うなら、どちらも要らない。

```jsonc
{
  "extensions": {
    "settings": {
      "treesitter": {
        "parsers": {
          // 名前は、取得したソースとビルドしたものを置くディレクトリと、ロックファイルの記録の名前になる
          "python": {
            "repo": "https://github.com/tree-sitter/tree-sitter-python",
            // タグ、ブランチ、コミットのハッシュ
            "version": "v0.25.0",
            // このパーサを使うファイルの種類（ステータス行の filetype の部品が出す名前）
            "fileTypes": ["python"],
          },
        },
      },
    },
  },
}
```

| 項目 | 内容 | 省いたとき |
|---|---|---|
| `parsers.<名前>.repo` | パーサの git のリポジトリ。URL か絶対パス | 省けない |
| `parsers.<名前>.version` | 取り出すバージョン。タグ、ブランチ、コミットのハッシュの順に探す | 省けない |
| `parsers.<名前>.fileTypes` | このパーサを使うファイルの種類の列 | 省けない |
| `parsers.<名前>.path` | `src/parser.c` のある `src/` の親のディレクトリ（リポジトリの中の相対パス） | リポジトリの最上位 |
| `parsers.<名前>.queries` | ハイライトのクエリのファイルの列。複数あれば順につなぐ | `path` の下の `queries/highlights.scm`、無ければ最上位の `queries/highlights.scm` |
| `parsers.<名前>.precedence` | ハイライトのクエリの複数のパターンが同じ範囲に一致したときに、どちらの色を付けるか（[後に書いたパターンの色を付ける](#後に書いたパターンの色を付ける)） | `"first"` |
| `compiler` | パーサをビルドする C コンパイラ | PATH の `cc` |

- `path` は、1 つのリポジトリに複数の文法があるとき（tree-sitter-typescript の `typescript` と `tsx` など）に書く
- `queries` の項目は、そのパーサのリポジトリの中の相対パスの文字列か、ほかのパーサのリポジトリのファイルを指す `{ "parser": "<名前>", "file": "<相対パス>" }` である（[ほかのパーサのクエリを継ぐ](#ほかのパーサのクエリを継ぐ)）
- `precedence` の `"first"` は先に書いたパターン、`"last"` は後に書いたパターンの色を付ける

パーサを足したファイルの種類のファイルを初めて開くと、次の順に用意する。

1. `git` でリポジトリを `$XDG_DATA_HOME/vi-imitation/treesitter/src/<名前>/` に取得し、`version` のコミットを取り出す（進み具合「パーサ python を取得している」）
2. C コンパイラで `src/parser.c` と、あれば `src/scanner.c` を共有ライブラリにして、ハイライトのクエリと一緒に `$XDG_DATA_HOME/vi-imitation/treesitter/parsers/<名前>/` の下に置く（「パーサ python をビルドしている」）。tree-sitter の CLI は要らない
3. 取り出したコミットを、設定ファイルと同じディレクトリのロックファイル `treesitter.lock.json` に記録し、読み込んで色を付ける（「パーサ python を用意した」）

用意の間も編集を続けられる。
進み具合は画面の右下（[拡張機能の進み具合](#拡張機能の進み具合)）に表題 `tree-sitter` で出て、失敗の理由はメッセージの行に出る。

取得するのは `version` のコミットだけで、履歴は取得しない。
同じリポジトリのほかのパーサがそのコミットを取得済みなら、そこからコピーする。
`version` が短縮したハッシュのときと、リポジトリのサーバーがコミットを指定した取得に応じないときは、全履歴を取得するので時間がかかる。
受信の間は、受信した量、速度、百分率を 1 秒に 1 回まで更新して出す（「パーサ python を取得している 6.45 MiB | 888.00 KiB/s (25%)」）。

2026-11-20 に、`make dist` の配布物の本体を tmux の中で起動し、上の例の設定で Python のファイルを開いて確かめた（tmux 3.6、git 2.53.0、gcc 15.2.0）。
取得とビルドの後に色が付き、起動し直して開いたときはビルドせずに色が付いた。

2 回目からは、ロックファイルの記録が設定の `repo` と `version` に合い、そのコミットのビルドしたものがあれば、取得もビルドもせずに読み込む。
ロックファイルを設定ファイルと一緒に dotfiles のリポジトリに置けば、別のマシンでも同じコミットを取得する。
`version` を変えると、次に開いたときに取得し直してビルドし、ロックファイルの記録を替える。
設定に並べなくなったパーサの記録は、次にどれかのパーサを取得したときにロックファイルから消す。

設定を変えたら、本体の server を起動し直す。
tree-sitter の拡張機能は、起動したときに設定を読む。

色の付け方のクエリには、パーサのリポジトリの公式の `queries/highlights.scm` を使う。
nvim-treesitter のクエリは、Neovim だけが解釈する述語（`#lua-match?`）を使うので、そのままでは色を誤る。

クエリのキャプチャ名は、[色の種類](#見た目の設定)に対応付けて色を付ける。
同じ名前の種類があればその種類に対応付け、無ければ次の表のとおりに対応付ける。
`@method.call` のようにドットで細分された名前は、後ろを除いた名前と同じ種類にする。

| キャプチャ名 | 対応する種類 |
|---|---|
| `@boolean` | `constant` |
| `@conditional`、`@repeat`、`@preproc`、`@include`、`@exception`、`@storageclass` | `keyword` |
| `@float` | `number` |
| `@method` | `function` |
| `@parameter`、`@field`、`@property` | `variable` |
| `@delimiter` | `punctuation` |
| `@escape` | `string` |
| `@embedded`、`@none` | 本文の色 |
| ほかの名前（`@constructor`、`@spell` など） | なし（色を付けない） |

`@embedded` と `@none` を本文の色にするので、文字列の中に埋め込んだ式は、外側の文字列の色にならない。
bash の `"${x}"` と `"$(cmd)"`、Python の f 文字列の `{…}` などがこれに当たる。
式の中の変数や関数の色は付く。

表の「ほかの名前」の範囲は、外側の範囲に色があれば、その色のままになる。
Rust の `#[derive(Debug)]` の `Debug` は `attribute` の色になる。

クエリの 1 つのパターンが同じ範囲に複数の名前を付けていれば（`(comment) @comment @spell` など）、先に書いた名前の色を付ける。
先に書いた名前が表の「ほかの名前」なら、それを飛ばして次の名前の色を付ける。
tree-sitter-make の `(word) @clean @constant.builtin` では、`@constant.builtin` の `constant` の色が付く。

次のときは、そのパーサだけを使わない。
ほかのパーサと同梱の言語は、そのまま使える。

- 設定の誤り（`repo` が相対パス、`precedence` が `"first"` でも `"last"` でもない、`parsers.<名前>` の中に、`parsers.<名前>.repo` から始まる設定の項目の表に無い項目があるなど）。最初にファイルを開いたときにメッセージの行で知らせる
- 取得できない、ビルドできない、パーサの ABI のバージョンが合わない（tree-sitter 0.25 が読めるのは 13 から 15）、共有ライブラリを読めない。理由をメッセージの行に出し、詳しい出力（C コンパイラの誤りなど）は拡張機能のログに書く
- 2 つ以上のパーサに同じファイルの種類を書いたとき。その種類にはどれも使わない

取得元の URL とバージョン、`git` の出力、全履歴の取得に切り替えた理由は、拡張機能のログ（本体の `--log` に渡したファイルの `extension stderr` の行）に書く。

`repo` の URL に埋めたユーザー名、パスワード、トークン（`https://<トークン>@...`）は、ログとメッセージには除いて出す。
ただし、値の中の `/`、`@`、`?`、`#` などの記号は、`%2F`、`%40`、`%3F`、`%23` のように書く。
`/`、`?`、`#` をそのまま書くと、`git` が URL を読めずに取得に失敗し、除ききれなかった値の一部がログとメッセージに残ることがある。
ロックファイル `treesitter.lock.json` には、`repo` に書いた URL をそのまま記録する。

取得の途中でエディタを閉じると、次に起動してそのファイルの種類のファイルを開いたときに、最初から取得し直す。

用意に失敗したパーサは、server を起動し直すまで試し直さない。
ネットワークに出られなくて取得できなかったときも、出られるようになってから同じ server でファイルを開き直すだけでは使えないので、server を起動し直す。

同梱の言語（`go`、`json`、`jsonc`）と同じファイルの種類をパーサに書くと、パーサのほうを使う。
そのパーサを用意できなければ、同梱の言語を使う。

パーサを足したファイルの種類でも、構文のまとまりの `an` と `in` は、そのパーサの構文木で範囲を決める。
同梱の言語に無いファイルの種類には、引数のテキストオブジェクト（`aa` と `ia`）は無い。
`go` をパーサに書いたときは、色と `an`、`in` にはパーサを使う。
このとき `aa`、`ia` には、同梱の Go の文法とクエリを使う。

足したファイルの種類のために、設定の `extensions.activation` を書く必要はない。
本体が `fileTypes` から起動の契機を足す。
パーサの項目に `fileTypes` が無い（`filetypes` と綴りを誤ったなど）と、そのパーサでは拡張機能が起動しないので、本体が起動したときに設定の誤りとして知らせる。

拡張子からファイルの種類への既定の対応に無い言語（`.lua` など）は、設定の `fileTypes` の対応表（`{ ".lua": "lua" }`）にも書く。
パーサの `fileTypes` には、その対応表の右辺の名前を書く。

C++ で書いた外部スキャナー（`src/scanner.cc`）を持つパーサはビルドしない。

##### ほかのパーサのクエリを継ぐ

ほかのパーサのリポジトリにあるハイライトのクエリを、自身のクエリにつないで使える（FR-328）。
以下、これを「継ぐ」と書く。

TypeScript と TSX のパーサ（tree-sitter-typescript）のハイライトのクエリは、TypeScript に固有の部分（型など）だけを持つ。
予約語（`import`、`from`、`const` など）の定義は、JavaScript のパーサ（tree-sitter-javascript）のクエリにある。
このようなパーサは、`queries` に、自身のファイルに続けて、ほかのパーサのリポジトリのファイルを `{ "parser": "<名前>", "file": "<相対パス>" }` で並べる。
`parser` には、同じ `parsers` に書いたパーサの名前を書く。

次の例は、tree-sitter-typescript の v0.23.2 を、tree-sitter-javascript の v0.25.0 のクエリを継いで足すものである。
並べるファイルと順は、tree-sitter-typescript の `tree-sitter.json` の `highlights` と同じである。

```jsonc
{
  // .tsx は既定のファイルの種類の表に無いので足す
  "fileTypes": { ".tsx": "typescriptreact" },
  "extensions": {
    "settings": {
      "treesitter": {
        "parsers": {
          "javascript": {
            "repo": "https://github.com/tree-sitter/tree-sitter-javascript",
            "version": "v0.25.0",
            "fileTypes": ["javascript"],
          },
          "typescript": {
            "repo": "https://github.com/tree-sitter/tree-sitter-typescript",
            "version": "v0.23.2",
            "path": "typescript",
            "fileTypes": ["typescript"],
            "queries": [
              "queries/highlights.scm",
              { "parser": "javascript", "file": "queries/highlights.scm" },
            ],
          },
          "tsx": {
            "repo": "https://github.com/tree-sitter/tree-sitter-typescript",
            "version": "v0.23.2",
            "path": "tsx",
            "fileTypes": ["typescriptreact"],
            "queries": [
              "queries/highlights.scm",
              { "parser": "javascript", "file": "queries/highlights-jsx.scm" },
              { "parser": "javascript", "file": "queries/highlights.scm" },
            ],
          },
        },
      },
    },
  },
}
```

クエリは並べた順につなぎ、同じ範囲に複数の定義が一致すれば、既定では先に書いた定義の色を付ける。
自身のファイルを先に書けば、自身の定義が優先される。
`"precedence": "last"` を書いたパーサでは、逆に後に書いた定義の色を付けるので、自身のファイルを後に書く（[後に書いたパターンの色を付ける](#後に書いたパターンの色を付ける)）。

継ぐパーサの取得と失敗の扱いは、次のとおりである。

- 継ぐパーサのリポジトリは、継ぐ側のファイルを初めて開いたときに取得し、そのコミットをロックファイルに記録する。進み具合は「パーサ javascript を取得している」と出て、どのパーサが継ぐかはログに書く
- 継ぐパーサのファイル（`.js`）を開いていなくても取得し、ビルドはしない
- 継ぐパーサの `version` を変えると、継ぐ側のファイルを次に開いたときに、つないだクエリを読み直してビルドし直す（FR-329）
- 継ぐパーサが `parsers` に無いか、設定の誤りで使えないときは、継ぐ側のパーサも使わない。最初にファイルを開いたときにメッセージの行で知らせる
- 継ぐパーサのリポジトリを取得できない（`version` がリポジトリに無いなど）ときも、継ぐ側のパーサを使わない。理由はメッセージの行に出る（「パーサ typescript を使えない: 継ぐパーサ javascript を取得できない: ...」）
- 継ぐパーサはビルドしないので、継ぐパーサ自身のビルドの失敗は継ぐ側に関係しない
- 継げるのは 1 段だけである。継ぐパーサの `queries` に書いたほかのパーサのファイルも、継ぐパーサのファイルの中の継ぎの指定（nvim-treesitter のクエリの `; inherits:`）もたどらない

tree-sitter-javascript の `queries/highlights-jsx.scm` は、JSX のタグの名前に `@tag`、属性の名前に `@attribute` のキャプチャ名を付ける。
それぞれ、色の種類 `tag` と `attribute`（[色の設定](#見た目の設定)の表）の色が付く（FR-330）。
同梱の iceberg では、iceberg.vim と nvim-treesitter を使う nvim で `.tsx` に出る色と同じ `#b4be82` と `#a093c7` になる。

`highlights-jsx.scm` が `@tag` を付けるのは、小文字で始まるタグ（`div`、`span`）だけである。
大文字で始まるコンポーネントのタグ（`<Baz />`）は、tree-sitter-typescript のクエリの大文字で始まる名前の規則で `type` の色になる。
nvim-treesitter のクエリはコンポーネントも `@tag.builtin` か `@tag` にするので、この色は nvim の `tag` の色とは違う。

2026-11-27 に、`make dist` の配布物の本体を tmux の中で起動し、上の例の設定で `.ts` と `.tsx` のファイルを開いて確かめた（tmux 3.4、git 2.43.0、gcc 13.3.0）。
`import`、`from`、`export`、`const`、`return` に予約語の色が付き、起動し直して開いたときも同じ色が付いた。

##### 後に書いたパターンの色を付ける

後に書いたパターンを優先する前提でハイライトのクエリを並べているパーサには、`"precedence": "last"` を書く（FR-402）。
例えば tree-sitter-c の v0.24.2 は、すべての識別子に一致する `(identifier) @variable` を先頭に書き、定数（`@constant`）と関数名（`@function`）のパターンを後に書く。
既定では先に書いたパターンの色を付けるので、`precedence` を書かないと、関数名と定数が変数の色になる。

次の例は、C、C++、Lua、YAML のパーサを足すものである。

```jsonc
{
  // .cpp と .lua は既定のファイルの種類の表に無いので足す
  "fileTypes": { ".cpp": "cpp", ".lua": "lua" },
  "extensions": {
    "settings": {
      "treesitter": {
        "parsers": {
          "c": {
            "repo": "https://github.com/tree-sitter/tree-sitter-c",
            "version": "v0.24.2",
            "fileTypes": ["c"],
            "precedence": "last",
          },
          // C++ のクエリは C++ に固有の部分だけを持つので、C のクエリを継ぐ。
          // 後に書いたパターンを優先するので、継ぐファイルを先に、自身のファイルを後に並べる
          "cpp": {
            "repo": "https://github.com/tree-sitter/tree-sitter-cpp",
            "version": "v0.23.4",
            "fileTypes": ["cpp"],
            "queries": [
              { "parser": "c", "file": "queries/highlights.scm" },
              "queries/highlights.scm",
            ],
            "precedence": "last",
          },
          "lua": {
            "repo": "https://github.com/tree-sitter-grammars/tree-sitter-lua",
            "version": "v0.5.0",
            "fileTypes": ["lua"],
            "precedence": "last",
          },
          "yaml": {
            "repo": "https://github.com/tree-sitter-grammars/tree-sitter-yaml",
            "version": "v0.7.2",
            "fileTypes": ["yaml"],
            "precedence": "last",
          },
        },
      },
    },
  },
}
```

- 優先の順は、`queries` を並べた順につないだ全体で決まる。継いだファイルと自身のファイルは区別しない
- 継ぐパーサの `precedence` は引き継がない。上の例の `cpp` にも `"precedence": "last"` が要る
- 優先したパターンのキャプチャ名がどれも、対応する種類の無い名前（[パーサを足す](#パーサを足す)の表の「ほかの名前」）なら、その範囲には色を付けない。Lua のテーブルの波括弧（`@constructor`）は本文の色になる
- `precedence` だけを変えたときは、server を起動し直せばよい。取得とビルドはやり直さない

上の例の YAML と Lua では、次の色が付く。

- YAML のキー（`@property`）は `variable` の色になり、値の文字列と見分けられる
- Lua の引数の宣言（`@parameter`）と、テーブルの項目の名前（`@field`）は、`variable` の色になる
- Lua のメソッド名は、`function M:meth()` の定義の `@method` も、`t:call()` の呼び出しの `@method.call` も、`function` の色になる

2026-12-14 に、`make dist` の配布物の本体を tmux の中で起動し、上の例のパーサの設定で C、C++、Lua、YAML のファイルを開いて確かめた（tmux 3.4、git 2.43.0、gcc 13.3.0）。
関数名と定数にそれぞれの色が付き、YAML のキーと値の色が分かれた。

### 行のテキストオブジェクト

<!-- help-words: line -->

`il` はカーソルの行から行頭と行末の空白を除いた範囲、`al` は行全体（行末の改行を含めない）を指すテキストオブジェクトである。
`dil` で行の中身を消し、行そのものは残す。
