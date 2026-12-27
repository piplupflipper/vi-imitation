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
| `formatters[].fileTypes` | この整形ツールを使うファイルの種類の名前（`:set filetype?` で出る名前）の列 |
| `formatters[].name` | 知らせに使う名前。省くと `command` のファイル名 |
| `formatOnSave` | `false` にすると、`:w` の前に整形しない（`gq` と `:format` は使える）。既定は `true` |
| `localBinDirs` | 実行ファイルを PATH より先に探す、プロジェクトの依存の置き場所の相対パスの列。既定は `["node_modules/.bin", ".venv/bin"]` |
| `timeoutMs` | 1 つの整形ツールを待つ時間の上限のミリ秒。既定は `10000` |

`formatters[].fileTypes` に書いた種類のファイルを開くと、本体は整形ツールの拡張機能を起動する。
`venv` の仮想環境も使うなら、`localBinDirs` に `"venv/bin"` を足す。
`localBinDirs` を `[]` にすると、プロジェクトの依存を探さない。
`:w` の前の整形は、`timeoutMs` のほかに、`extensions.willSaveTimeoutMs` でも打ち切る。

整形ツールには、ファイルに書き出すときと同じ中身を標準入力で渡し、標準出力を整形の結果にする。
作業ディレクトリは、ファイルのディレクトリである。
まだ無いディレクトリの新しいファイルでは、存在する一番近い上のディレクトリを作業ディレクトリにする。
biome と ruff は、この形でプロジェクトの `biome.json` と `pyproject.toml` を読む（2026-11-21 に確認）。

実行ファイルの名前は、次の順に探す。

1. ファイルのディレクトリから上へたどった、各ディレクトリの `node_modules/.bin` と `.venv/bin`（`localBinDirs`）
2. 有効にした Python の仮想環境の `$VIRTUAL_ENV/bin`
3. PATH

1 では、Git の根より上へはたどらない。
Git の根は、`.git` のあるディレクトリである。
worktree にある `.git` のファイルも、Git の根の目印として扱う。
この順なので、プロジェクトの中の依存を、有効にした仮想環境より先に使う。

1 で上へたどる途中で、所有者とグループのほかの利用者に書き込みを許しているディレクトリ（パーミッションが 0777 や 1777 の、共有の一時ディレクトリなど）に当たると、そこで止めて 2 へ進む。
そのディレクトリと、それより上のディレクトリの依存は使わない。
ほかの利用者がそこに置いた実行ファイルを、自分の権限で起動しないためである。
それより下のディレクトリの依存は使う。
たとえば、0777 のディレクトリの下に 0755 のプロジェクトがあれば、プロジェクトの依存を使う。
止めたディレクトリの依存を使うには、そのディレクトリのパーミッションから、所有者とグループのほかの利用者の書き込みを外す。

止めるかどうかは、たどるディレクトリのこのパーミッションだけで決め、グループの書き込みと、ディレクトリの持ち主は調べない。
グループだけに書き込みを許しているディレクトリ（0775 など）の依存は使う。
ほかの利用者が持ち主で、その人だけが書けるディレクトリの依存も使う。

同じファイルの種類に整形ツールを 2 つ以上書くと、書いた順に実行し、前の出力を次の入力にする。

| 操作か事象 | 結果 |
|---|---|
| `:w` | 整形してから書き出す |
| `gqq`、`gqip` など | 全体を整形した結果のうち、範囲の行と重なる差分の塊だけを書き換える |
| コマンドラインの `:format` | 全体を書き換える |
| 整形ツールが失敗した | 書き換えずに書き出し、`整形ツール biome が失敗した（終了コード 1）: × Code formatting aborted due to parsing errors. …` のように出す |
| 整形ツールが見つからない | 書き換えずに書き出し、`整形ツール clang-format が見つからない（node_modules/.bin、.venv/bin、PATH を探した）` と出す |
| `willSaveTimeoutMs` を超えた | 整形を待つのをやめ、書き換えずに書き出し、`拡張機能 formatter の整形が期限（1000 ms）を超えたので、整形を待たずに保存しました（期限は extensions.willSaveTimeoutMs）` と出す |
| 整形ツールの拡張機能が止まっている | 待たずに、書き換えずに書き出し、`拡張機能 formatter が稼働していないので整形を省き、"/path/a.py" を書き込みました` と出す |

`:w` の前の整形は、変わった行だけを書き換えるので、変わっていない行のカーソルはその行に残る。
整形ツールだけが整形するときは、`u` 1 回で整形の前に戻る。
言語サーバーも整形するときの戻し方は、下の「LSP の整形との関係」にある。

`gq` は、整形ツールが範囲を受け取らないので、全体を整形する。
範囲から離れた行の整形は、書き換えに使わない。

整形ツールが失敗したときの知らせは、メッセージの行に出る。
知らせには、標準エラー出力の `error` を含む最初の行を入れ、無ければ最初の行を入れる。
整形ツールが見つからないときの知らせは、そのファイルの種類を保存するたびに出る。
`command` を絶対パスか `~/` で始まるパスで書いていれば、探した場所の代わりに、`整形ツール ruff が見つからない（~/bin/ruff が無いか、実行できない）` のように、書いたパスを出す。
`command` が名前で、依存の探索をパーミッションのために途中で止めていれば、`整形ツール ruff が見つからない（探索を止めた場所: /srv/shared。他の利用者が書けるので、そこと、それより上の依存は探していない。node_modules/.bin、.venv/bin、PATH を探した）` のように、止めたディレクトリも出す。
止めた後に仮想環境か PATH で見つけたときは、止めたことを知らせない。
期限を超えたときの知らせの括弧の中の値は、設定した期限である。

拡張機能が止まっているのは、異常終了の後に起動し直すまでの間、失敗が続いて無効になった後、[起動し直し](#拡張機能の起動し直し)の途中である。
整形した内容を書き出すには、拡張機能が動いてから `:w` をもう一度実行する。
無効になった拡張機能は、`:ext restart formatter` で動かす。
整形ツールと言語サーバーのどちらかが整形したときと、`formatOnSave` を `false` にしたときは、この知らせは出ない。
`:wa` では、整形を省いたバッファの数を 1 つの知らせにまとめる。
知らせは、`:messages` でも見られる。

LSP の拡張機能が止まっていて、言語サーバーの整形を省いたときも、`拡張機能 lsp が…` の形で同じ知らせが出る。
この知らせが出るのは、エディタを起動してから、言語サーバーが同じファイルの種類を `:w` の前に整形したことがあるときだけである。
整形に対応しない言語サーバー（pyright など）では、整形を省いたことにならないので出ない。
次の場合は、知らせと実際が合わない。

- 設定に書いた整形ツールの実行ファイルが見つからないときは、整形ツールの拡張機能が動いていても整形しないが、止まっている間は、整形を省いた知らせが出る
- LSP の拡張機能が、最初の `:w` より前に止まると、言語サーバーの整形を省いても、知らせは出ない
- 同じファイルの種類で、プロジェクトごとに違う言語サーバーを使い（[`when`](#言語サーバーをプロジェクトの宣言で選ぶ)）、片方だけが整形するときは、同じエディタで両方のプロジェクトのファイルを開くと、整形しないほうのファイルでも、知らせが出ることがある。たとえば、Go に、`when` を書いて `formatOnSave` を `false` にした言語サーバーを足し、ほかのプロジェクトでは既定の gopls を使う場合である

同梱の `config.example.jsonc` の項目を有効にした設定で、biome 2.4.15、taplo 0.10.0、ruff 0.15.16、stylua 2.5.2、shfmt v3.12.0、fish_indent 4.9.3、rustfmt 1.9.0 が `:w` で整形することを、tmux の中で確かめた（2026-11-21）。

#### 整形せずに保存する

1 回だけ整形せずに保存するには、`:buffer.saveWithoutFormat` を実行する（FR-452）。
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

- 整形ツールのほかに、保存の前にバッファを書き換える拡張機能の編集も、すべて飛ばす。対象は、宣言ファイルの `saveHook` が `true` の拡張機能（整形ツール、LSP、自作の拡張機能）である
- `!`、名前の無いバッファ（E32）、ファイルが外で変わっていたときの問いは、引数の無い `:w` と同じである。問いに `y` と答えた後の書き出しでも、権限を上げた書き出しでも、整形しない
- 引数を書くと E488、範囲を書くと E481 になる。名前のあるバッファから別のファイルへ書く `:w ファイル` は、このコマンドを使わなくても整形しない
- 名前の無いバッファの最初の保存だけを、整形せずに行う方法は無い。名前を付ける `:w ファイル` は整形する
- `|` で次のコマンドへ続けられる（`:SaveWithoutFormat|q`）

#### 整形ツールの設定からのインデント

ファイルの種類に biome、prettier、ruff を書いたファイルでは、その整形ツールの設定ファイルからインデントの文字（タブかスペースか）と幅を読み、そのバッファの `indent.useSpaces`、`indent.width`、`tab.width` にする。
読んだ値は `.editorconfig` の値より優先し、`:set` で変えた値を読んだ値より優先する（上の「字下げとタブの幅」の「値の決まり方」の 6）。
ただし、`:set filetype=` などでファイルの種類が変わったときに新しい種類で読んだ値は、本体のファイルの種類ごとの既定と同じく、`:set` で変えた値よりも優先する。
種類が変わった後に `:set` で変えた項目では、`:set` の値を使う。

読むのは、そのファイルの種類に書いた整形ツールの設定だけである。
たとえば、biome で整形する JavaScript のファイルでは、`.prettierrc` を読まない。

どの整形ツールかは、次の順に調べて決める。

1. `name`（省けば `command` のファイル名）
2. `command` のファイル名
3. `command` が `npx`、`pnpx`、`bunx`、`uvx`、`pnpm`、`yarn`、`bun`、`uv`、`pipx` のときは、`args` の最初の整形ツールの名前（`npx prettier@3.6.2`、`pnpm dlx @biomejs/biome`、`uvx ruff`、`uv tool run ruff`）

これでも決まらない起動の仕方（ラッパーのスクリプトなど）では、`"name": "prettier"` のように `name` に整形ツールの名前（`biome`、`prettier`、`ruff`）を書く。

| 整形ツール | 探す設定ファイル（1 つのディレクトリの中の順） | 読む項目 |
|---|---|---|
| biome | `biome.json`、`biome.jsonc`、`.biome.json`、`.biome.jsonc` | `formatter.indentStyle`（`"tab"` か `"space"`）、`formatter.indentWidth`、言語ごとの `javascript.formatter`、`json.formatter`、`css.formatter`、`graphql.formatter`、`html.formatter` |
| prettier | `package.json` の `"prettier"`、`.prettierrc`（JSON か YAML）、`.prettierrc.json`、`.prettierrc.yaml`、`.prettierrc.yml`、`.prettierrc.toml` | `useTabs`、`tabWidth` |
| ruff | `.ruff.toml`、`ruff.toml`、`pyproject.toml` の `[tool.ruff]` | `indent-width`、`[format]`（`pyproject.toml` では `[tool.ruff.format]`）の `indent-style`（`"space"` か `"tab"`） |

biome では、ファイルの種類の言語の項目に書いた値を、`formatter` の値より優先する。

設定ファイルは、ファイルのディレクトリから上へ、Git の根を越えてファイルシステムの根まで探し、最初に見つけたものを使う。
見つけた設定ファイル（以下、近い設定）は、さらに上のディレクトリの設定ファイルを引き継がない。
次の引き継ぎは、それぞれの整形ツールと同じく読む。

- biome の `"extends": "//"` では、上の根の設定（`"root": false` でない設定）に近い設定を重ねる
- biome の `"extends": ["./base.json"]` では、相対パスか絶対パスの設定ファイルを書いた順に適用し、その上に自分の設定を重ねる
- ruff の `extend = "../pyproject.toml"` では、その設定ファイルを先に適用し、自分の設定を重ねる。`extend` の先の `extend` もたどる
- biome と prettier の `overrides` では、パターンが `*.js` か `**/*.js` の形なら、そのファイルに一致するものを順に重ねる。一致しないものは読み飛ばす

`overrides` のパターンの一致の決まりは、整形ツールで違う。
biome の `*.js` は、設定ファイルのディレクトリの直下のファイルにだけ一致する。
prettier の `*.js` は、どの深さのファイルにも一致する。
prettier の `*.{js,jsx}` のような中かっこは、展開してから照合する。

biome の `extends` では、最上位の `formatter` と、言語ごとの `javascript.formatter` などを分けて重ね、それぞれ後の設定の値を使う。
重ねた後は、言語ごとの値を最上位の値より優先する。
このため、根の設定の `javascript.formatter` は、近い設定の最上位の `formatter` より優先される。
`overrides` は、その上に順に重ねる。

YAML の形の `.prettierrc` は、`{ useTabs: true, tabWidth: 4 }` のような流れの形でもよい。
値の前のアンカー（`tabWidth: &w 4`）も読む。

設定ファイルに幅があれば、`indent.width` と `tab.width` の両方にする。
インデントの文字がタブで、幅が書かれていなければ、`indent.width` を 0（`tab.width` と同じ幅）にする。
設定ファイルに書いていない項目は、値を変更しない。
整形ツールの既定値は使わない。

次の書き方は読めない。
整形ツールと違う字下げにならないように、そのファイルではインデントを変えず、メッセージの行に 1 回だけ知らせる。

| 整形ツール | 読めない書き方 |
|---|---|
| biome | `overrides` のパターンが `*.js` と `**/*.js` のほかの形（`src/**`、`!**/gen/*.js` など）で、字下げを変えているもの |
| biome | 共有の設定（パッケージの名前）の `extends`、`extends` の先の設定の `extends`、`extends` の先と根の設定の `overrides` で字下げを変えているもの |
| biome | 近い設定と根の設定の間に、ほかの `"root": false` の設定がある 3 段の入れ子 |
| prettier | JSON の形の `overrides` のパターン（`files` と `excludeFiles`）が、中かっこを展開した後で `*.md` と `**/*.md` のほかの形のもので、字下げを変えているもの |
| prettier | YAML と TOML の形の `overrides` で、字下げ（`useTabs`、`tabWidth`）を変えているもの |
| prettier | JavaScript と TypeScript の設定ファイル（`prettier.config.js` など）、`.prettierrc.json5`、`package.yaml`、共有の設定の名前（`"prettier": "@company/prettier-config"`） |
| ruff | 文字列でない `extend`、8 段より深い（循環した）`extend` |

設定ファイルを読むのは、ファイルを開いたとき、別名で保存したとき、`:set filetype=` でファイルの種類を変えたとき、`:w` で保存したときである。
`biome.json` などの設定ファイルをこのエディタで保存すると、開いているすべてのバッファで読み直す。
エディタの外で設定ファイルを変えたときは、字下げを変えたいファイルを `:w` で保存すると、そのバッファで読み直す。

設定ファイルを読めないときは、メッセージの行に `整形ツールの設定 /path/biome.json を読めないので、インデントに使わない: …` と 1 回だけ出す。
たとえば、壊れた JSON、TOML、YAML、`"indentStyle": "tabs"` のような値、上の読めない書き方があると、この知らせが出る。
その設定ファイルから前に読んだ値があれば、その値を使い続ける。
ファイルの種類が変わって別の整形ツールの設定を読むようになったときは、前の整形ツールの値を外す。

#### LSP の整形との関係

LSP の拡張機能も、`gq`、`:format`、`:w` の前に整形する。
同じファイルの種類で両方を使うと、整形の分担は次のとおりになる。

- `gq` と `:format` は、`formatters` に書いたファイルの種類では整形ツールで、書いていないファイルの種類（Go など）では言語サーバーで整形する
- `:w` の前は、整形ツールで整形した後に、言語サーバーも整形する

`:w` の前の 2 つの整形は、別の変更になる。
`u` 1 回では言語サーバーの整形だけが戻るので、整形の前に戻すには `u` を 2 回打つ。

整形ツールだけで整形するには、その言語サーバーの設定に `"formatOnSave": false` を書く。
同梱の `config.example.jsonc` の Python の pyright と TypeScript の vtsls は、この形である。
この 2 つは ruff と biome の項目のコメントを外す前提なので、外さなければ、この 2 つのファイルの種類は保存の前に整形されない。

```jsonc
{
  "extensions": {
    "settings": {
      "lsp": { "servers": { "python": { "command": "pyright-langserver", "args": ["--stdio"], "formatOnSave": false } } },
    },
  },
}
```

nvim の conform.nvim と違う点は、次のとおりである。

- 範囲を受け取る整形ツール（ruff の `--range`、clang-format の `--offset` など）にも範囲を渡さず、全体を整形して範囲と重なるところだけを書き換える。conform.nvim は、`range_args` のある整形ツールに範囲を渡す
- 作業ディレクトリは、いつもファイルのディレクトリである。conform.nvim は、整形ツールごとに `biome.json` などのある上のディレクトリを探し、無ければ nvim の作業ディレクトリにする
- rustfmt の `--edition` には設定に書いた値を使い、`Cargo.toml` から読まない

nvim の conform.nvim と同じ点は、次のとおりである。

- 末尾に改行の無いファイル（`fixendofline` が `false`）は、整形ツールが末尾に改行を付けても、出力の最後の空の行を除き、末尾に改行の無いまま書き出す
- シンボリックリンクのファイルは、リンクを解かないパスで整形ツールに渡す（nvim のバッファの名前もリンクを解かない）。リンクの先のリポジトリの設定ファイル（`.stylua.toml` など）は、整形ツールが `{path}` から探す形では読まれないことがある
