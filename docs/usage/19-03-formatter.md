### 整形ツール

<!-- help-words: formatter format :buffer.saveWithoutFormat -->

外部の整形ツール（biome、ruff、stylua、shfmt など）で、`:w` の前と、`gq{モーション}`、`:format` で整形する（nvim の conform.nvim に当たる）。
整形ツールは、`extensions.settings.formatter.formatters` に、コマンド、引数、使うファイルの種類を書いて足す。
既定では何も書いていないので、設定を書くまでは何もしない。
同梱の `config.example.jsonc` に、biome、taplo、ruff、stylua、shfmt、fish_indent、clang-format、rustfmt の例がある。
例の項目はすべてコメントにしてあるので、入れた整形ツールの項目だけコメントを外して使う。
入れていない整形ツールの項目を残すと、そのファイルの種類を保存するたびに、下の表の「整形ツールが見つからない」の知らせが出る。

```jsonc
{
  "extensions": {
    // 保存の前の整形を待つ時間の上限のミリ秒（既定は 1000）。超えたら整形せずに書き出す
    "willSaveTimeoutMs": 2000,
    "settings": {
      "formatter": {
        "formatters": [
          { "command": "ruff", "args": ["format", "--force-exclude", "--stdin-filename", "{path}", "-"], "fileTypes": ["python"] },
          { "command": "shfmt", "args": ["-filename", "{path}"], "fileTypes": ["sh", "bash"] },
        ],
      },
    },
  },
}
```

| 項目 | 内容 |
|---|---|
| `formatters[].command` | 整形ツールの実行ファイルの名前か絶対パス（`~/` で始めてよい） |
| `formatters[].args` | 引数の列。引数の中の `{path}` は、ファイルの絶対パスになる |
| `formatters[].fileTypes` | この整形ツールを使うファイルの種類の名前（`:set filetype?` で出る名前）の列。ここに書いたファイルの種類のファイルを開くと、拡張機能を起動する |
| `formatters[].name` | 知らせに使う名前。省くと `command` のファイル名 |
| `formatOnSave` | `false` にすると、`:w` の前に整形しない（`gq` と `:format` は使える）。既定は `true` |
| `localBinDirs` | 実行ファイルを PATH より先に探す、プロジェクトの依存の置き場所の相対パスの列。既定は `["node_modules/.bin", ".venv/bin"]`。`venv` の仮想環境も使うなら `"venv/bin"` を足す。`[]` にするとプロジェクトの依存を探さない |
| `timeoutMs` | 1 つの整形ツールを待つ時間の上限のミリ秒。既定は `10000`。`:w` の前の整形は、`extensions.willSaveTimeoutMs` でも打ち切る |

整形ツールには、ファイルに書き出すときと同じ中身を標準入力で渡し、標準出力を整形の結果にする。
作業ディレクトリはファイルのディレクトリである（まだ無いディレクトリの新しいファイルでは、在る一番近い上のディレクトリ）。
2026-11-21 のレビューで、biome と ruff がこの形でプロジェクトの `biome.json` と `pyproject.toml` を読むことを確かめた。
実行ファイルの名前は、次の順に探す。

1. ファイルのディレクトリから上へたどった、各ディレクトリの `node_modules/.bin` と `.venv/bin`（`localBinDirs`）。Git の根（`.git` のあるディレクトリ。worktree の `.git` のファイルも含む）より上へはたどらない
2. 有効にした Python の仮想環境の `$VIRTUAL_ENV/bin`
3. PATH

プロジェクトの中の依存を、有効にした仮想環境より先に使う。

同じファイルの種類に整形ツールを 2 つ以上書くと、書いた順に走らせ、前の出力を次の入力にする。

| 操作 | 結果 |
|---|---|
| `:w` | 整形してから書き出す。変わった行だけを書き換えるので、変わっていない行のカーソルはその行に残る。整形ツールだけが整形するときは、`u` 1 回で整形の前に戻る（言語サーバーも整形するときは下の「LSP の整形との関係」） |
| `gqq`、`gqip` など | 整形ツールは範囲を受け取らないので、全体を整形し、範囲の行と重なる差分の塊だけを書き換える。離れた行の整形は書き換えない。コマンドラインの `:format` は全体を書き換える |
| 整形ツールが失敗した | 書き換えずに書き出し、メッセージの行に `整形ツール biome が失敗した（終了コード 1）: × Code formatting aborted due to parsing errors. …` のように、標準エラー出力の `error` を含む最初の行（無ければ最初の行）を出す |
| 整形ツールが見つからない | 書き換えずに書き出し、`整形ツール clang-format が見つからない（node_modules/.bin、.venv/bin、PATH を探した）` と出す。そのファイルの種類を保存するたびに出る |
| `willSaveTimeoutMs` を超えた | 待たずに書き換えずに書き出し、`拡張機能 formatter の整形が期限（1000 ms）を超えたので、整形を待たずに保存しました（期限は extensions.willSaveTimeoutMs）` と出す。括弧の中の値は設定した期限 |

2026-11-21 に、同梱の `config.example.jsonc` の設定（当時は項目をコメントにしていなかった）で、biome 2.4.15、taplo 0.10.0、ruff 0.15.16、stylua 2.5.2、shfmt v3.12.0、fish_indent 4.9.3、rustfmt 1.9.0 を tmux の中で使い、`:w` で整形されることを確かめた。

#### 整形せずに保存する

1 回だけ整形せずに保存するには、`:buffer.saveWithoutFormat` を打つ（FR-452）。
次の `:w` は、いつもどおり整形する。
以後の保存をどれも整形しないなら、上の表の `formatOnSave` を `false` にする。

同梱の `config.example.jsonc` は、`:SaveWithoutFormat` の別名を付けている（[Ex コマンドの別名を足す](#ex-コマンドの別名を足す)）。
キーには、正規の名前で割り当てる。

```jsonc
{
  "commandAliases": {
    "SaveWithoutFormat": { "command": "buffer.saveWithoutFormat" },
  },
  "keymap": {
    "normal": {
      "<Leader>W": { "command": "buffer.saveWithoutFormat" },
    },
  },
}
```

- 飛ばすのは整形だけではない。保存の前にバッファを書き換える拡張機能（宣言ファイルの `saveHook` が `true` のもの。整形ツール、LSP、自作の拡張機能）の編集を、すべて飛ばす
- `!`、名前の無いバッファ（E32）、ファイルが外で変わっていたときの問いは、引数の無い `:w` と同じである。問いに `y` と答えた後の書き出しでも、権限を上げた書き出しでも、整形しない
- 引数を書くと E488、範囲を書くと E481 になる。名前のあるバッファから別のファイルへ書く `:w ファイル` は、もともと整形しない
- 名前の無いバッファの最初の保存だけを、整形せずに行う方法は無い（名前を付ける `:w ファイル` は整形する）
- `|` で次のコマンドへ続けられる（`:SaveWithoutFormat|q`）

#### 整形ツールの設定からのインデント

ファイルの種類に biome、prettier、ruff を書いたファイルでは、その整形ツールの設定ファイルからインデントの文字（タブかスペースか）と幅を読み、そのバッファの `indent.useSpaces`、`indent.width`、`tab.width` にする。
`.editorconfig` より勝ち、`:set` には負ける（上の「字下げとタブの幅」の「値の決まり方」の 6）。
ただし、`:set filetype=` などでファイルの種類が変わったときに新しい種類で読んだ値は、本体のファイルの種類ごとの既定と同じく、`:set` で変えた値にも勝つ（変わった後に `:set` で変えた項目を除く）。
読むのは、そのファイルの種類に書いた整形ツールの設定だけである（biome で整形する JavaScript のファイルでは、`.prettierrc` を読まない）。

どの整形ツールかは、`name`（省けば `command` のファイル名）、`command` のファイル名、`command` が `npx`、`pnpx`、`bunx`、`uvx`、`pnpm`、`yarn`、`bun`、`uv`、`pipx` のときは `args` の最初の整形ツールの名前（`npx prettier@3.6.2`、`pnpm dlx @biomejs/biome`、`uvx ruff`、`uv tool run ruff`）の順に見て決める。
これでも分からない起動の仕方（ラッパーのスクリプトなど）では、`"name": "prettier"` のように `name` に整形ツールの名前（`biome`、`prettier`、`ruff`）を書く。

| 整形ツール | 探す設定ファイル（1 つのディレクトリの中の順） | 読む項目 |
|---|---|---|
| biome | `biome.json`、`biome.jsonc`、`.biome.json`、`.biome.jsonc` | `formatter.indentStyle`（`"tab"` か `"space"`）、`formatter.indentWidth`。ファイルの種類の言語の `javascript.formatter`、`json.formatter`、`css.formatter`、`graphql.formatter`、`html.formatter` に書いた値がそれに勝つ |
| prettier | `package.json` の `"prettier"`、`.prettierrc`（JSON か YAML）、`.prettierrc.json`、`.prettierrc.yaml`、`.prettierrc.yml`、`.prettierrc.toml` | `useTabs`、`tabWidth` |
| ruff | `.ruff.toml`、`ruff.toml`、`pyproject.toml` の `[tool.ruff]` | `indent-width`、`[format]`（`pyproject.toml` では `[tool.ruff.format]`）の `indent-style`（`"space"` か `"tab"`） |

ファイルのディレクトリから上へ（Git の根を越えてファイルシステムの根まで）探し、最初に見つけた設定ファイルを使う（近い設定ファイルは上の設定ファイルを引き継がない）。
次の引き継ぎは、それぞれの整形ツールと同じく読む。

- biome の `"extends": "//"`: 上の根の設定（`"root": false` でない設定）に近い設定を重ねる
- biome の `"extends": ["./base.json"]`: 相対パスか絶対パスの設定ファイルを書いた順に当て、その上に自分の設定を重ねる
- ruff の `extend = "../pyproject.toml"`: その設定ファイルを先に当て、自分の設定を重ねる（`extend` の先の `extend` もたどる）
- biome と prettier の `overrides`: パターンが `*.js` か `**/*.js` の形なら、そのファイルに当たるものを順に重ねる（biome の `*.js` は設定ファイルのディレクトリの直下のファイルにだけ、prettier の `*.js` はどの深さのファイルにも当たる）。prettier の `*.{js,jsx}` のような中かっこは展開して当てる。当たらないものは読み飛ばす
- biome の重ね方: `extends` で重ねた設定は、トップの `formatter` と言語ごとの `javascript.formatter` などを分けて後のものが勝ち、重ねた後で言語ごとの値がトップの値より強い（根の `javascript.formatter` は、近い設定のトップの `formatter` に勝つ）。`overrides` は、その上に順に重ねる

YAML の形の `.prettierrc` は、`{ useTabs: true, tabWidth: 4 }` のような流れの形でもよい。値の前のアンカー（`tabWidth: &w 4`）も読む。
タブにして幅を書かなければ、`indent.width` を 0（`tab.width` と同じ幅）にする。幅は `indent.width` と `tab.width` の両方にする。
設定ファイルに書いていない項目は変えない（整形ツールの既定値は使わない）。

次の書き方は読めないので、整形ツールと違う字下げにならないように、そのファイルではインデントを変えず、メッセージの行に 1 回だけ知らせる。

| 整形ツール | 読めない書き方 |
|---|---|
| biome | `overrides` のパターンが `*.js` と `**/*.js` のほかの形（`src/**`、`!**/gen/*.js` など）で、字下げを変えているもの |
| biome | 共有の設定（パッケージの名前）の `extends`、`extends` の先の設定の `extends`、`extends` の先と根の設定の `overrides` で字下げを変えているもの |
| biome | 近い設定と根の設定の間に、ほかの `"root": false` の設定がある 3 段の入れ子 |
| prettier | JSON の形の `overrides` のパターン（`files` と `excludeFiles`）が、中かっこを展開した後で `*.md` と `**/*.md` のほかの形のもので、字下げを変えているもの |
| prettier | YAML と TOML の形の `overrides` で、字下げ（`useTabs`、`tabWidth`）を変えているもの |
| prettier | JavaScript と TypeScript の設定ファイル（`prettier.config.js` など）、`.prettierrc.json5`、`package.yaml`、共有の設定の名前（`"prettier": "@company/prettier-config"`） |
| ruff | 文字列でない `extend`、8 段より深い（輪になった）`extend` |

読むのは、ファイルを開いたとき、別名で保存したとき、`:set filetype=` でファイルの種類を変えたとき、`:w` で保存したときである。
`biome.json` などの設定ファイルをこのエディタで保存すると、開いているすべてのバッファで読み直す。
エディタの外で設定ファイルを変えたときは、そのファイルを `:w` で保存すると効く。
読めない設定ファイル（壊れた JSON、`"indentStyle": "tabs"` のような値、上の読めない書き方）は、メッセージの行に `整形ツールの設定 /path/biome.json を読めないので、インデントに使わない: …` と 1 回だけ出す。
その設定ファイルから前に読んだ値があれば、その値のまま変えない。ファイルの種類が変わって別の整形ツールの設定を読むようになったときは、前の整形ツールの値を外す。

#### LSP の整形との関係

LSP の拡張機能も、`gq`、`:format`、`:w` の前に整形する。
同じファイルの種類で両方を使うと、次のとおりになる。

- `gq` と `:format` は、`formatters` に書いたファイルの種類では整形ツールで、書いていないファイルの種類（Go など）では言語サーバーで整形する
- `:w` の前は、整形ツールで整形した後に、言語サーバーも整形する。2 つの整形は別の変更になるので、`u` 1 回では言語サーバーの整形だけが戻り、整形の前に戻すには `u` を 2 回打つ。整形ツールだけで整形するには、その言語サーバーの設定に `"formatOnSave": false` を書く（同梱の `config.example.jsonc` の Python の pyright と TypeScript の vtsls がこの形である。ruff と biome の項目のコメントを外す前提なので、外さなければ、この 2 つのファイルの種類は保存の前に整形されない）

```jsonc
{
  "extensions": {
    "settings": {
      "lsp": { "servers": { "python": { "command": "pyright-langserver", "args": ["--stdio"], "formatOnSave": false } } },
    },
  },
}
```

nvim の conform.nvim と違う点は次のとおりである。

- 範囲を受け取る整形ツール（ruff の `--range`、clang-format の `--offset` など）にも範囲を渡さず、全体を整形して範囲と重なるところだけを書き換える（conform.nvim は `range_args` のある整形ツールに範囲を渡す）
- 作業ディレクトリは、いつもファイルのディレクトリである（conform.nvim は整形ツールごとに `biome.json` などのある上のディレクトリを探し、無ければ nvim の作業ディレクトリにする）
- rustfmt の `--edition` は設定に書いた値で、`Cargo.toml` から読まない

次の点は、nvim の conform.nvim と同じである。

- 末尾に改行の無いファイル（`fixendofline` が `false`）は、整形ツールが末尾に改行を付けても、末尾に改行の無いまま書き出す（出力の最後の空の行を除く）
- シンボリックリンクのファイルは、リンクを解かないパスで整形ツールに渡す（nvim のバッファの名前もリンクを解かない）。リンクの先のリポジトリの設定ファイル（`.stylua.toml` など）は、整形ツールが `{path}` から探す形では読まれないことがある
