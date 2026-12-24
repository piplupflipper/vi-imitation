# 設定と標準の拡張機能の使い方

設定ファイルの書き方と、配布物に入っている標準の拡張機能の使い方を書く。
本体の起動と基本の操作は [README](../README.md) の「とりあえず動かす」と、[開発の手引き](development.md)の「起動の細部」にある。

この文書の手順は、2026-11-16 に `make dist` で作った配布物の本体を tmux 3.4 の中で起動し、上から順にたどって確かめた。
外部のプログラムは、gopls v0.24.0、Delve 1.27.2、opencode 1.19.4（`opencode acp`）、Claude Code 2.1.325 を使った。
設定の項目の名前とコマンドの名前は、どれも仮である（基本設計 7 章、6.7）。

## 配布物の本体を起動する

標準の拡張機能は、`make dist` が作る配布物の本体からだけ使える。
`make build` の `bin/vi-imitation` は宣言ファイルを読まないので、標準の拡張機能が動かない（[開発の手引き](development.md)の「起動の細部」）。

```sh
make dist
dist/vi-imitation-<コミット>-<OS>-<アーキテクチャ>/vi-imitation main.go
```

配布物のディレクトリは、本体、MCP の中継コマンド（`vi-imitation-mcp-bridge`）、スクリプトの拡張機能を動かす実行ファイル（`vi-imitation-ext-script`）と、標準の拡張機能ごとのディレクトリ（`extensions/<ID>/`）と、herdr の同梱のプラグイン（`herdr-plugin/`。[herdr のプラグインを登録する](#herdr-のプラグインを登録する)）と、herdr app の mod（`herdr-app-mod/`。[herdr app に mod を入れる](#herdr-app-に-mod-を入れる)）からなる。
本体は、自分の実行ファイルの隣の `extensions/` から宣言ファイルを探す（`internal/config` の `ExtensionDirs`）。

本体と、tree-sitter 以外の標準の拡張機能は静的にリンクした実行ファイルで、C の標準ライブラリの種類と版に依らずに動く。
tree-sitter の拡張機能（`extensions/treesitter/`）だけは glibc に動的にリンクしている（要件定義の NFR-01）。
2026-11-20 に Ubuntu の glibc 2.43 の上で作った配布物では、この拡張機能が要求する glibc のシンボルの版は `GLIBC_2.34` までだった（`objdump -T`）。
古い glibc（AlmaLinux 8 の 2.28 など）と musl（Alpine など）の環境では、この拡張機能が起動せず、構文の色付けと tree-sitter のテキストオブジェクトを使えない。本体とほかの拡張機能は動く。

配布物を動かすだけなら、C コンパイラと `git` は要らない。
同梱していない言語（Python など）の tree-sitter のパーサを足したとき（[パーサを足す](#パーサを足す)）と、Markdown の装飾を初めて使うとき（[Markdown を装飾して見せる](#markdown-を装飾して見せる)）だけ、利用者の手元で文法を取得してビルドするので、PATH の `git` と C コンパイラ（`cc`）と、取得のためのネットワークが要る。

### 配布物を置く

`make install` は、`make dist` の配布物を `$XDG_DATA_HOME/vi-imitation/<配布物の名前>/`（`XDG_DATA_HOME` が空なら `~/.local/share/vi-imitation/`）に写し、同じ場所の `current` をそのディレクトリへの symlink に張り替える。
置き場所は `make install INSTALL_DIR=<ディレクトリ>` で変えられる。
写すときは symlink を symlink のまま写し、所有者とタイムスタンプは写さない。
写したファイルの所有者は `make install` を打った利用者になり、モードは写す元のモードから umask の分を落としたものになる（実行の権限は残る）。
所有者を変える呼び出しをしないので、所有権を変えられないファイルシステムへ写すときも、所有権の保持では失敗しない。
続けて、`~/.local/bin/vi-imitation` に、`current` の本体を指す symlink を置く。
`~/.local/bin` が PATH に入っていれば、`vi-imitation` という名前で起動できる。
symlink の置き場所は `make install LINK_DIR=<ディレクトリ>` で変えられ、`LINK_DIR=` と空にすると置かない。
`LINK_DIR` に symlink でない `vi-imitation` があれば、上書きせずに、配布物を写す前に失敗する。

```sh
make install
vi-imitation main.go
```

本体を環境の標準のエディタにするなら、シェルの設定で `EDITOR` と `VISUAL` に `vi-imitation` を入れる。
`git commit` や `crontab -e` などの道具が、本体を起動して、本体が終わるまで待つ。

本体は、symlink をたどった先の実行ファイルの隣の `extensions/` を読むので、`current` や `~/.local/bin` の symlink を通して起動しても標準の拡張機能が動く。
同じ名前の版がすでにあれば、写し直す。
古い版のディレクトリは消さないので、`current` を前の版へ張り直せば戻せる。
同じ場所には、利用者の拡張機能（`extensions/`）と、手元でビルドした tree-sitter と markdown の文法も置かれる。
このため、ディレクトリごと消す `uninstall` は用意していない。

### 標準入力から読んだ中身を編集する

Vim と同じく、起動の引数に `-` を書くと、標準入力から読んだ中身を名前の無いバッファで開く（要件定義 FR-158）。

```sh
git log --oneline | vi-imitation -
printf 'hoge\nあいう\n' | vi-imitation -R -
```

- 標準入力を終わりまで読んでから画面を開く。読む間は「vi-imitation: 標準入力から読んでいます...」を 1 行出す。読み終えた後のキーは、端末（`/dev/tty`）から読む
- 読んだバッファは未保存の変更がある扱いで、`:q` は `E37` で断られる。`:w ファイル` で名前を付けて保存するか、`:q!` で捨てて閉じる。`:set filetype=` でファイルの種類を決められる
- `-R` と一緒に書くと、編集を禁止して開き、変更の無い扱いにする（`:q` で閉じられる）。空の入力も変更の無い扱いにする
- 末尾の改行の有り無しと正しくない UTF-8 のバイトは、ファイルを開くときと同じく扱う
- 読む間に `<C-c>` を打つと、読んだ中身を捨て、空のバッファで開く（Vim と同じ）
- tmux と herdr の中では、ファイルを開くときと同じく、同じ window の server のタブとして開く。`:!` の中で起動したときは、`:!` を打った client のタブに開き、そのタブを閉じるまで待つ
- `-` は、ほかのファイルと一緒に書けない。名前が `-` のファイルは `./-` と書く
- 標準出力が端末でないとき（`vi-imitation - > out`）は、標準入力を読まずに誤りで終わる。`-` を書かずに標準入力をパイプにしたときも、今までどおり誤りで終わる

## 設定ファイル

設定ファイルは `$XDG_CONFIG_HOME/vi-imitation/config.jsonc` に置く。
`XDG_CONFIG_HOME` が空なら `~/.config/vi-imitation/config.jsonc` である。
ファイルは JSONC（コメントと末尾のカンマを許す JSON）で書く。
ファイルが無ければ、すべての項目が既定値になる。
設定を変えたら、本体を起動し直す。

### keymap の書き方

次の例は、`<Space>` で始まるキーを LSP と DAP の操作に割り当て、ACP のエージェントに opencode を使う設定である。
LSP と DAP の操作には既定のキー（[LSP と DAP の既定のキー](#lsp-と-dap-の既定のキー)）があり、この例のキーは足したものである。

```jsonc
{
  // 拡張機能のコマンドと LSP と DAP の操作は、Ex コマンドと同じく : で呼べる
  "keymap": {
    "normal": {
      "<Space>h": ":hover<CR>",
      "<Space>c": ":debug.continue<CR>",
      // 右辺をオブジェクトにすると、キーの列ではなく本体の操作を ID で割り当てる
      "<Space>H": { "action": "hover" },
      // command には正規の Ex コマンドの名前を、args にはその引数を書く。コマンドラインを出さずに実行する
      "<C-l>": { "command": "search.clearHighlight" },
      "<Space>n": { "command": "option.toggle", "args": "lineNumber.show" },
    },
    "insert": {
      "<C-a>": { "action": "insert.line-start" },
      "<C-e>": { "action": "insert.line-end" },
    },
  },
  "extensions": {
    "settings": {
      "acp": {
        "agent": { "command": "opencode", "args": ["acp"] },
      },
    },
  },
}
```

`keymap` は、モードの名前から、キーの列とその割り当ての対応である。
モードの名前は `normal`、`visual`、`insert`、`commandLine` で、この文書が確かめたのは `normal` と `insert` である（`insert` は 2026-11-19 に同梱の `config.example.jsonc` の Emacs 風のキーで確かめた）。
右辺には、キーの列か、本体の操作（[操作の ID](#操作の-id)）か、Ex コマンド（[keymap から Ex コマンドを呼ぶ](#keymap-から-ex-コマンドを呼ぶ)）を書く。
キーの列は、Vim の `:map` の右辺と同じく展開先のキーの列である。
展開した列は、もう一度 `keymap` の文字列の項目で展開しない（Vim の `noremap` と同じ）。
ただし、展開した列は、`keymap` で操作を割り当てた後のキーとして解釈する。`"x": { "action": "line-end" }` と `"<C-x>": "x"` を書くと、`<C-x>` は行末へ移る（Vim の `nnoremap <C-x> x` は本体の `x` を使うので、この点が違う）。
`":hover<CR>"` は、`:` でコマンドラインに入り、`hover` を打って `<CR>` で実行するキーの列である。
`{ "action": "hover" }` は、ホバーの操作そのものを割り当てる（FR-126）。
`{ "command": "search.clearHighlight" }` は、コマンドラインを出さずに `:search.clearHighlight` を実行する（FR-154）。

Ex コマンドの別名（`commandAliases`）の書き方は、[Ex コマンドの別名を足す](#ex-コマンドの別名を足す)にある。

### 設定ファイルの項目

設定ファイルの最上位に書ける項目は次のとおりである。
このほかに、[設定の名前の一覧](#設定の名前の一覧)の項目（`filetype` を除く）を、点で区切った名前を入れ子のキーにして書ける（`"lineNumber": { "show": true }`）。
範囲がバッファごとの項目を書くと、バッファを開くときの初めの値になる（[字下げとタブの幅](#字下げとタブの幅)）。
知らない項目は、誤りとして知らせて無視する。

| 項目 | 内容 |
|---|---|
| `keymap` | モードごとのキーの割り当て（[keymap の書き方](#keymap-の書き方)、[操作の ID](#操作の-id)、[keymap から Ex コマンドを呼ぶ](#keymap-から-ex-コマンドを呼ぶ)） |
| `leader` | キーの表記の `<Leader>` に当たるキー。既定は `<Space>`（[`<Leader>` と `leader`](#leader-と-leader)） |
| `fixendofline` | 書き出すときに、最後の行の後に改行が無ければ補うか。既定は `true`（Vim の `'fixendofline'` と同じ） |
| `autoread` | 未変更のバッファのファイルが外で変わったときに、問わずに読み直すか。既定は `true`（Vim の `'autoread'` と同じ） |
| `checkIntervalMs` | 開いているバッファのファイルが外で変わっていないかを確かめる間隔のミリ秒。既定は `1000`。`0` は定期的に確かめない |
| `fileTypes` | 拡張子（`.tmpl`）かファイル名（`Justfile`）から、ファイルの種類の名前への対応（[ファイルの種類の判定](#ファイルの種類の判定)） |
| `extensions` | 拡張機能の設定（`settings`）、起動の契機の追加（`activation`）、取得する拡張機能（`install`。[拡張機能の取得](#拡張機能の取得ext-sync)）、問い合わせの期限（`syncTimeoutMs`、`startSyncTimeoutMs`）、保存の前の処理（整形）の期限（`willSaveTimeoutMs`。既定は `1000`。[整形ツール](#整形ツール)）、メモリの上限（`memoryLimitMb`）、使わない拡張機能（`disabled`。[拡張機能を使わない](#拡張機能を使わない)） |
| `registers` | レジスターの履歴の件数（`historySize`）、1 件の最大のバイト数（`maxEntryBytes`）、削除を履歴に積むか（`deleteToHistory`）、ホストのクリップボードへ送る手段（`clipboard`）（[レジスターと履歴](#レジスターと履歴)） |
| `readonlyPaths` | 開いた時点で編集を禁止にするファイルの置き場所（[編集の禁止](#編集の禁止)） |
| `colorscheme` | 使う配色の名前（[配色の選択](#配色の選択)） |
| `colors` | 色の名前ごとの色（[配色](#配色)） |
| `symbols` | 印と枠線の記号（[記号](#記号)） |
| `icons` | ファイルの種類のアイコンの表と、出すか（`show`）（[アイコン](#アイコン)） |
| `statusline` | ステータス行に並べる部品（[ステータス行の並び](#ステータス行の並び)） |
| `tabline` | タブの行を出す場合と、並べる部品（[タブの行](#タブの行)） |
| `elevateCommand` | 権限の足りないファイルを書くときに使うコマンド。既定は `["sudo"]`（[権限の足りないファイルの保存](#権限の足りないファイルの保存)） |
| `commandAliases` | Ex コマンドの別名（[Ex コマンドの別名を足す](#ex-コマンドの別名を足す)） |
| `fileTypeOptions` | ファイルの種類ごとの、範囲がバッファごとの設定の項目の値（[字下げとタブの幅](#字下げとタブの幅)） |
| `increment` | `<C-a>` と `<C-x>` で切り替える語の組（`words`）。既定は `[["true", "false"]]`（[数値、日付、語の増減](#数値日付語の増減)） |
| `snippets` | 補完の候補に出すスニペットの JSON ファイルと、それを使うファイルの種類（[スニペット](#スニペット)） |

### ファイルの種類の判定

ファイルの種類（`:set filetype?` で出る名前）は、ファイルを開いたときに次の順で決まる。

1. ファイル名と拡張子の対応表（本体の既定の表に、設定の `fileTypes` を重ねたもの）
2. 対応表に無ければ、1 行目の `#!`（shebang）に書いたインタプリタ（FR-406）

| インタプリタ | ファイルの種類 |
|---|---|
| `sh`、`bash`、`dash`、`ksh` | `sh` |
| `zsh` | `zsh` |
| `fish` | `fish` |
| `python`、`uv run` | `python` |
| `node` | `javascript` |
| `deno`、`bun` | `typescript` |
| `lua`、`luajit` | `lua` |
| `ruby` | `ruby` |
| `perl` | `perl` |

`#!/usr/bin/env -S uv run --script` のように `env` を使う書き方も、`python3.12` のように版を付けた名前も読む。
表に無いインタプリタのファイルは、種類なしになる。
対応表で決まるファイルは 1 行目を見ない（`.py` のファイルは、1 行目が `#!/bin/bash` でも `python` になる）。

1 行目を編集しても、`:w` で保存しても、種類は変わらない。新しく書いたスクリプトの種類を決めるには、保存した後に `:e` で開き直すか、`:set filetype=sh` のように打つ。
名前の無いバッファは、`:w ファイル` で名前を付けたときに、種類が空なら同じ順で決まる。

shebang で種類が決まったファイルでも、拡張子で決まったファイルと同じく、その種類の構文の色、言語サーバー、コメントの形が使われ、その種類に設定した[整形ツール](#整形ツール)が保存の前に働く。
ファイラとファインダーの一覧のアイコンは対応表だけで決まるので、拡張子の無いスクリプトは種類の分からないファイルのアイコンになる。

### 操作の ID

<!-- help-words: yank-to-line-end redo yank-line <C-h> -->

`keymap` の右辺に `{ "action": "<ID>" }` と書くと、キーの列に展開せずに、本体の操作をそのキーに割り当てる（FR-126）。
同じモードの同じキーに本体の既定の割り当てがあれば、設定の割り当てが勝つ（`"insert": { "<BS>": { "action": "insert.delete-char" } }` と書くと、`<BS>` はカーソルの文字を消す）。
書ける ID は、下の[操作の ID の一覧](#操作の-id-の一覧)にあるものだけである。
拡張機能が宣言したコマンドの ID は書けない。拡張機能のコマンドは、`command`（[keymap から Ex コマンドを呼ぶ](#keymap-から-ex-コマンドを呼ぶ)）で割り当てる。
オブジェクトに書ける項目は `action` と、Ex コマンドを書く `command` と `args` だけで、他の項目を書くと誤りになる。

ノーマルモードの既定の `Y` は行末までのヤンク（`yank-to-line-end`。`y$`）、`U` はリドゥ（`redo`。`<C-r>` と同じ）で、Vim と違う（要件定義 FR-145、FR-146）。
Vim と同じく `Y` で行をヤンクするには、`"normal": { "Y": { "action": "yank-line" } }` と書く。
ビジュアルモードの `U`（選択を大文字にする）と `Y`（選んだ行をヤンクする）は Vim と同じである。

ID は、名前を変えずに保つ（利用者の設定が壊れるため）。
回数、レジスター、マクロ、ドットリピート（`3`、`"a`、`q`、`@`、`.`）には ID が無く、割り当てられない。

割り当てられるモードは、一覧の「モード」の列にあるものである。
`commandLine` には操作を書けない。
`normal` に割り当てたモーションは、オペレーターの後（`d` の後など）には効かない（Vim の `nmap` と同じ）。

インサートモードの割り当ての左辺は、1 つのキーにする。
修飾キーの付かない文字、`<Esc>`、`<CR>`、`<Tab>` は左辺に書けない。
これらのキーは、1 文字の入力を速く保つために操作の表を通さず、今までどおり文字の入力とモードの切り替えに使う。
`jk` で抜けるようなキーの列は、右辺をキーの列で書く（`"insert": { "jk": "<Esc>" }`）。
同梱の `config.example.jsonc` には、インサートモードの Emacs 風のキー（`<C-a>`、`<C-e>`、`<C-f>`、`<C-b>`、`<C-n>`、`<C-p>`、`<C-d>`、`<C-k>`、`<C-w>`、`<C-u>`）の例がある。
`<C-w>` はノーマルモードではウィンドウの操作の前置キーだが、`keymap.insert` の割り当てはインサートモードでだけ効くので、ノーマルモードの `<C-w>` は変わらない。
Ctrl-H は、端末からも tmux の中でも `^H`（0x08）で届き、本体は `<BS>` と読む（本体は、Ctrl-H を区別して送る端末の機能を有効にしない）。
このため `<C-h>` に操作を割り当てても効かず、Ctrl-H は `<BS>` の割り当てのとおりに働く。既定では `insert.delete-prev-char` で前の文字を消す。
`<BS>` を別の操作に割り当てると（`"<BS>": { "action": "insert.delete-char" }`）、Ctrl-H も同じ操作に変わる。
tmux の prefix が既定の `C-b` のままなら、Ctrl-B は tmux が受け取るので、例の `<C-b>`（`insert.left`）は本体に届かない。

左辺の表記が違っても同じキーになる項目（`<Leader>w` と `<Space>w`）を、キーの列と操作の両方に書くと、キーの列の項目を使い、誤りとして知らせる。
知らない ID、そのモードで使えない操作、書けない左辺も、誤りとして位置と内容を知らせ、その項目だけを使わない。

### 操作の ID の一覧

次の表は、本体の操作の表から作る（`internal/input` のテストが照合する）。
ID は一意で、1 つの ID は 1 つの操作を指す（`0` と `<Home>` のように、同じ操作を複数のキーに載せているものはある）。
「モード」は、`keymap` のどのモードに割り当てられるかである。

#### ID の書き方

ID の書き方は、今は次のとおりである。

- 本体の操作は、小文字の英単語を `-` でつなぐ（`line-start`、`page-down`）
- LSP と DAP の操作は、Ex コマンドの名前と同じ（`typeDefinition`、`debug.stepOver`）。語のつなぎは `-` ではなく大文字（camelCase）である
- `.` は、前の部分で分類を表す。`peek.`（ポップアップで見る）、`diagnostic.`（診断）、`debug.` と `breakpoint.`（DAP）、`insert.`（インサートモードの操作）、`preview.`（[項目のプレビュー](#項目のプレビュー)のスクロール）がある
- `preview.` で始まる ID は、ノーマルモードとインサートモードの両方に割り当てられる（ファインダーの入力の行はインサートモード、ファイラの木はノーマルモードのため）
- `insert.` で始まる ID はインサートモードの操作である。ID `insert`（`.` が無いもの）は、ノーマルモードの `i`（カーソルの前から入力を始める）で、インサートモードの操作ではない
- ノーマルモードの `~`（カーソルの文字を入れ替える）は `toggle-case-char`、オペレーターの `g~` は `toggle-case` である

#### インサートモードの操作

<!-- help-words: insert.* -->

インサートモードの操作（`insert.` で始まるもの）の既定のキーは、一覧の順に `<Left>`、`<Right>`、`<Up>`、`<Down>`、`<Home>`、`<End>`、`<PageUp>`、`<PageDown>`、`<BS>`、`<Del>` である。
`insert.delete-to-line-end` は既定のキーが無く、行末の位置で使うと次の行をつなげる（Emacs の `C-k`）。
`insert.delete-prev-word` と `insert.delete-to-line-start` も既定のキーが無い（同梱の `config.example.jsonc` では `<C-w>` と `<C-u>` に割り当てている）。
`insert.delete-prev-word` は、ノーマルモードの `db` と同じ単語の区切りで、カーソルの前の空白とその前の単語を消す。
行の先頭で使うと `<BS>` と同じく前の行とつなげ、それ以外では行をまたいで消さない。
`insert.delete-to-line-start` は、カーソルから行の先頭までを、字下げも含めて消す。行の先頭では何もしない。
どちらも、このインサートで入力した文字より前の文字も消す（Vim の `<C-w>` と `<C-u>` との違いは [vim-differences.md](vim-differences.md) にある）。
インサートモードで消した文字は、`<BS>` と同じくレジスターにも履歴にも入らない。

#### select-all

<!-- help-words: select-all -->

`select-all` は、文字単位のビジュアルモードでバッファの全体（最初の行の最初の文字から、最後の行の最後の文字まで）を選ぶ。
既定のキーは、ノーマルモードとビジュアルモードの `<Leader>a`（`leader` が既定なら `<Space>a`）である。
別のキーにも割り当てるには、次のように書く。

```jsonc
{
  "keymap": {
    "normal": {
      "<F4>": { "action": "select-all" },
    },
  },
}
```

Vim の `ggVG` と違い、カーソルは動かず、画面もスクロールせず、ジャンプリストにも記録しない（Windows の Ctrl+A に近い）。
続けて `y` を打つと全体をヤンクし、カーソルは `<Leader>a` を打った位置のままである（ビジュアルモードの `y` はカーソルを動かさない。[vim-differences.md](vim-differences.md)）。
ヤンクは履歴の先頭に積むので、`clipboard` の設定（既定は `osc52`）のとおりにホストのクリップボードへも送る（[ホストのクリップボードへの送り出し](#ホストのクリップボードへの送り出し)）。
最後の行の改行は選ばないので、`y` で取ったテキストの最後に改行は付かない（Vim の `ggvG$y` と同じ）。
その後のキーは、普段のビジュアルモードと同じ規則で働く。

- `d`、`x`、`c` は全体を消す（`c` はその後インサートモードに入る）
- `>`、`<` は全体をずらし、選択とカーソルの位置を保つ。選択の両端は、ずらす前の行とバイトの位置に戻る（Vim の `>gv` と同じ）。このため `>` を重ねると、2 回目から字下げ 1 段ごとに最後の行の最後の文字が 1 文字ずつ選択から外れる（字下げはすべての行に入る）
- `j`、`w` などのモーションは、カーソルから動く。選択は 1 行目の最初の文字から動いた先までになる
- `o` は、カーソルを 1 行目の最初の文字へ移す
- `<Esc>` はノーマルモードへ戻る。カーソルは元の位置のままである
- `:` は、`'<,'>` がバッファの全体を指す
- `<Esc>` で抜けた後の `gv` は、全体をもう一度選ぶ。このときカーソルは選択の終わり（最後の行の行末）へ移る（Vim の `ggvG$<Esc>gv` と同じ）

既定の `<Leader>a` は、ビジュアルモードの中でも `select-all` である。
行単位のビジュアルモードの中で使ったときは、文字単位のビジュアルモードに切り替えて全体を選ぶ。
上の例の `<F4>` は `keymap.normal` にだけ割り当てているので、ビジュアルモードの中の `<F4>` は `select-all` にならない。
ビジュアルモードの中でも使うには、`keymap.visual` にも同じ行を書く。

`select-all` の後に拡張機能がバッファを書き換えたとき（MCP の `edit_buffer`、ACP の書き込みなど）は、選択の両端がそれぞれ編集に合わせてずれる。
バッファの先頭に足した行は選択の外になり、途中に足した行は選択の中になる。

#### 操作の ID の表

<!-- action-ids:begin -->
| ID | 種類 | モード | 説明 |
|---|---|---|---|
| `left` | モーション | `normal`、`visual` | 左へ |
| `down` | モーション | `normal`、`visual` | 下の行へ |
| `up` | モーション | `normal`、`visual` | 上の行へ |
| `right` | モーション | `normal`、`visual` | 右へ |
| `display-down` | モーション | `normal`、`visual` | 見た目の行で 1 行下へ（行を折り返さないときは j と同じ） |
| `display-up` | モーション | `normal`、`visual` | 見た目の行で 1 行上へ（行を折り返さないときは k と同じ） |
| `word-next` | モーション | `normal`、`visual` | 次の単語の先頭へ |
| `word-prev` | モーション | `normal`、`visual` | 前の単語の先頭へ |
| `word-end` | モーション | `normal`、`visual` | 単語の末尾へ |
| `bigword-next` | モーション | `normal`、`visual` | 次の空白区切りの単語の先頭へ |
| `bigword-prev` | モーション | `normal`、`visual` | 前の空白区切りの単語の先頭へ |
| `bigword-end` | モーション | `normal`、`visual` | 空白区切りの単語の末尾へ |
| `line-start` | モーション | `normal`、`visual` | 行の先頭へ |
| `line-first-nonblank` | モーション | `normal`、`visual` | 行の最初の空白でない文字へ |
| `line-end` | モーション | `normal`、`visual` | 行の末尾へ |
| `file-start` | モーション | `normal`、`visual` | 最初の行へ（回数があればその行へ） |
| `file-end` | モーション | `normal`、`visual` | 最後の行へ（回数があればその行へ） |
| `find-forward` | モーション | `normal`、`visual` | 行の中で右の {文字} へ |
| `find-backward` | モーション | `normal`、`visual` | 行の中で左の {文字} へ |
| `till-forward` | モーション | `normal`、`visual` | 行の中で右の {文字} の手前へ |
| `till-backward` | モーション | `normal`、`visual` | 行の中で左の {文字} の手前へ |
| `find-repeat` | モーション | `normal`、`visual` | 直前の f、F、t、T を繰り返す |
| `find-repeat-reverse` | モーション | `normal`、`visual` | 直前の f、F、t、T を逆向きに繰り返す |
| `match-pair` | モーション | `normal`、`visual` | 対応する括弧へ |
| `paragraph-prev` | モーション | `normal`、`visual` | 前の段落へ |
| `paragraph-next` | モーション | `normal`、`visual` | 次の段落へ |
| `search-forward` | モーション | `normal`、`visual` | 前方へ検索する |
| `search-backward` | モーション | `normal`、`visual` | 後方へ検索する |
| `search-next` | モーション | `normal`、`visual` | 直前の検索を同じ向きに繰り返す |
| `search-prev` | モーション | `normal`、`visual` | 直前の検索を逆向きに繰り返す |
| `delete` | オペレーター | `normal`、`visual` | 消す |
| `change` | オペレーター | `normal`、`visual` | 消して入力する |
| `yank` | オペレーター | `normal`、`visual` | ヤンクする |
| `toggle-case` | オペレーター | `normal`、`visual` | 大文字と小文字を入れ替える |
| `lowercase` | オペレーター | `normal`、`visual` | 小文字にする |
| `uppercase` | オペレーター | `normal`、`visual` | 大文字にする |
| `comment` | オペレーター | `normal`、`visual` | 行のコメントを切り替える |
| `surround-add` | オペレーター | `normal`、`visual` | 対象を {文字} で囲む（sa{対象}{文字}） |
| `surround-delete-edges` | オペレーター | `visual` | 選択の両端の囲みを消す |
| `surround-replace-edges` | オペレーター | `visual` | 選択の両端の囲みを {文字} の囲みに替える（sr{文字}） |
| `indent` | オペレーター | `visual` | 選んだ行を右へずらす（選択は残す） |
| `dedent` | オペレーター | `visual` | 選んだ行を左へずらす（選択は残す） |
| `delete-lines` | オペレーター | `visual` | 選んだ行を消す |
| `change-lines` | オペレーター | `visual` | 選んだ行を消して入力する |
| `yank-lines` | オペレーター | `visual` | 選んだ行をヤンクする |
| `join` | オペレーター | `visual` | 選んだ行をつなげる（1 行なら次の行と） |
| `join-keep-spaces` | オペレーター | `visual` | 選んだ行を、空白を足さず消さずにつなげる（1 行なら次の行と） |
| `increment-lines` | オペレーター | `visual` | 選んだ各行の最初の数値か日付を増やす（true と false などの語は次の語にする） |
| `decrement-lines` | オペレーター | `visual` | 選んだ各行の最初の数値か日付を減らす（true と false などの語は前の語にする） |
| `increment-sequence` | オペレーター | `visual` | 選んだ各行の最初の数値か日付を、行ごとに量を増やしながら増やす（連番を作る） |
| `decrement-sequence` | オペレーター | `visual` | 選んだ各行の最初の数値か日付を、行ごとに量を増やしながら減らす（逆順の連番を作る） |
| `inner-word` | テキストオブジェクト | `visual` | 単語 |
| `a-word` | テキストオブジェクト | `visual` | 単語と後ろの空白 |
| `inner-bigword` | テキストオブジェクト | `visual` | 空白区切りの単語 |
| `a-bigword` | テキストオブジェクト | `visual` | 空白区切りの単語と後ろの空白 |
| `inner-double-quote` | テキストオブジェクト | `visual` | "…" の中 |
| `a-double-quote` | テキストオブジェクト | `visual` | "…" の全体 |
| `inner-single-quote` | テキストオブジェクト | `visual` | '…' の中 |
| `a-single-quote` | テキストオブジェクト | `visual` | '…' の全体 |
| `inner-paren` | テキストオブジェクト | `visual` | (…) の中 |
| `a-paren` | テキストオブジェクト | `visual` | (…) の全体 |
| `inner-bracket` | テキストオブジェクト | `visual` | […] の中 |
| `a-bracket` | テキストオブジェクト | `visual` | […] の全体 |
| `inner-brace` | テキストオブジェクト | `visual` | {…} の中 |
| `a-brace` | テキストオブジェクト | `visual` | {…} の全体 |
| `inner-surround-auto` | テキストオブジェクト | `visual` | 最も近い囲み（括弧、引用符、タグ）の中 |
| `a-surround-auto` | テキストオブジェクト | `visual` | 最も近い囲み（括弧、引用符、タグ）の全体 |
| `inner-surround` | テキストオブジェクト | `visual` | {文字} の囲みの中 |
| `a-surround` | テキストオブジェクト | `visual` | {文字} の囲みの全体 |
| `inner-paragraph` | テキストオブジェクト | `visual` | 段落 |
| `a-paragraph` | テキストオブジェクト | `visual` | 段落と後ろの空行 |
| `commented-lines` | テキストオブジェクト | `visual` | 続くコメントの行 |
| `toggle-case-char` | 操作 | `normal` | カーソルの文字の大文字と小文字を入れ替える |
| `put-after` | 操作 | `normal` | カーソルの後に貼る |
| `put-before` | 操作 | `normal` | カーソルの前に貼る |
| `delete-char` | 操作 | `normal` | カーソルの文字を消す |
| `delete-char-before` | 操作 | `normal` | カーソルの前の文字を消す |
| `replace-char` | 操作 | `normal` | カーソルの文字を {文字} に置き換える |
| `delete-to-line-end` | 操作 | `normal` | 行の末尾まで消す（d$） |
| `change-to-line-end` | 操作 | `normal` | 行の末尾まで消して入力する（c$） |
| `substitute-line` | 操作 | `normal` | 行を消して入力する（cc） |
| `yank-to-line-end` | 操作 | `normal` | 行の末尾までヤンクする（y$） |
| `yank-line` | 操作 | `normal` | 行をヤンクする（yy） |
| `indent-line` | 操作 | `normal` | 行を右へずらす（>>。回数は行数） |
| `dedent-line` | 操作 | `normal` | 行を左へずらす（<<。回数は行数） |
| `surround-delete` | 操作 | `normal` | {文字} の囲みを消す（sd{文字}） |
| `surround-replace` | 操作 | `normal` | 囲みを替える（sr{前の文字}{後の文字}） |
| `surround-delete-auto` | 操作 | `normal` | 最も近い囲みを消す |
| `surround-replace-auto` | 操作 | `normal` | 最も近い囲みを {文字} の囲みに替える（srb{文字}） |
| `comment-line` | 操作 | `normal` | 行のコメントを切り替える（gcc。回数は行数） |
| `join-lines` | 操作 | `normal` | 行をつなげる |
| `join-lines-keep-spaces` | 操作 | `normal` | 空白を足さず消さずに行をつなげる（gJ） |
| `increment-at-cursor` | 操作 | `normal` | カーソルか右側の数値か日付を増やす（true と false などの語は次の語にする） |
| `decrement-at-cursor` | 操作 | `normal` | カーソルか右側の数値か日付を減らす（true と false などの語は前の語にする） |
| `open-below` | 操作 | `normal` | 下に行を足して入力する |
| `open-above` | 操作 | `normal` | 上に行を足して入力する |
| `insert` | 操作 | `normal` | カーソルの前から入力する |
| `append` | 操作 | `normal` | カーソルの後から入力する |
| `insert-line-start` | 操作 | `normal`、`visual` | 行の最初の空白でない文字の前から入力する（ビジュアルモードでは選んだ行ごと） |
| `append-line-end` | 操作 | `normal`、`visual` | 行の末尾から入力する（ビジュアルモードでは選んだ行ごと） |
| `undo` | 操作 | `normal` | アンドゥ |
| `redo` | 操作 | `normal` | リドゥ |
| `command-line` | 操作 | `normal`、`visual` | コマンドラインに入る |
| `visual` | 操作 | `normal`、`visual` | 文字単位のビジュアルモード |
| `visual-line` | 操作 | `normal`、`visual` | 行単位のビジュアルモード |
| `visual-swap` | 操作 | `visual` | 選択の反対の端へ移る |
| `visual-reselect` | 操作 | `normal`、`visual` | 直前のビジュアルモードの選択を選び直す（ビジュアルモードでは今の選択と入れ替える） |
| `select-all` | 操作 | `normal`、`visual` | カーソルを動かさずにバッファの全体を選ぶ |
| `page-down` | 操作 | `normal`、`visual` | 1 画面下へスクロールする |
| `page-up` | 操作 | `normal`、`visual` | 1 画面上へスクロールする |
| `half-page-down` | 操作 | `normal`、`visual` | 半画面（回数があれば回数の行）下へスクロールし、カーソルも同じ行数動かす |
| `half-page-up` | 操作 | `normal`、`visual` | 半画面（回数があれば回数の行）上へスクロールし、カーソルも同じ行数動かす |
| `scroll-line-down` | 操作 | `normal`、`visual` | 表示領域を 1 行（回数の行）下へスクロールする |
| `scroll-line-up` | 操作 | `normal`、`visual` | 表示領域を 1 行（回数の行）上へスクロールする |
| `scroll-cursor-top` | 操作 | `normal`、`visual` | カーソルの行（回数があればその行）を画面の上の端に置く |
| `scroll-cursor-top-first-nonblank` | 操作 | `normal`、`visual` | zt の後に、行の最初の空白でない文字へ移る |
| `scroll-cursor-center` | 操作 | `normal`、`visual` | カーソルの行（回数があればその行）を画面の中ほどに置く |
| `scroll-cursor-center-first-nonblank` | 操作 | `normal`、`visual` | zz の後に、行の最初の空白でない文字へ移る |
| `scroll-cursor-bottom` | 操作 | `normal`、`visual` | カーソルの行（回数があればその行）を画面の下の端に置く |
| `scroll-cursor-bottom-first-nonblank` | 操作 | `normal`、`visual` | zb の後に、行の最初の空白でない文字へ移る |
| `fold-toggle` | 操作 | `normal`、`visual` | 折りたたみを開閉する（閉じていれば zo、開いていれば zc） |
| `fold-close` | 操作 | `normal`、`visual` | 折りたたみを 1 段（回数の段）閉じる |
| `fold-open` | 操作 | `normal`、`visual` | 折りたたみを 1 段（回数の段）開く |
| `fold-close-recursive` | 操作 | `normal`、`visual` | カーソルの行を含む折りたたみをすべて閉じる |
| `fold-open-recursive` | 操作 | `normal`、`visual` | カーソルの行の折りたたみを、中のものも含めてすべて開く |
| `fold-close-all` | 操作 | `normal`、`visual` | バッファの折りたたみをすべて閉じる |
| `fold-open-all` | 操作 | `normal`、`visual` | バッファの折りたたみをすべて開く |
| `output-next` | 操作 | `normal` | 出力の欄を開く、次の欄へ切り替える |
| `output-close` | 操作 | `normal` | 出力の欄を閉じる |
| `output-scroll-up` | 操作 | `normal` | 出力の欄を上へスクロールする |
| `output-scroll-down` | 操作 | `normal` | 出力の欄を下へスクロールする |
| `popup-focus` | 操作 | `normal` | ポップアップへフォーカスを入れる、元のタブへ戻る |
| `jump-older` | 操作 | `normal` | ジャンプリストを戻る |
| `jump-newer` | 操作 | `normal` | ジャンプリストを進む |
| `alternate-buffer` | 操作 | `normal` | 裏のタブへ移る |
| `tab-next` | 操作 | `normal` | 次のタブへ移る |
| `tab-prev` | 操作 | `normal` | 前のタブへ移る |
| `suspend` | 操作 | `normal`、`visual` | シェルの背面へ移す（シェルの fg で戻る） |
| `put-older` | 操作 | `normal` | 貼った直後に、履歴の古い項目に貼り直す |
| `put-newer` | 操作 | `normal` | 貼った直後に、履歴の新しい項目に貼り直す |
| `diff-next` | 操作 | `normal` | 見比べで、次の差分へ |
| `diff-prev` | 操作 | `normal` | 見比べで、前の差分へ |
| `search-word-forward` | 操作 | `normal`、`visual` | カーソルの単語を前方への検索のパターンにする（移らない） |
| `search-word-backward` | 操作 | `normal`、`visual` | カーソルの単語を後方への検索のパターンにする（移らない） |
| `mouse.click` | 操作 | `normal`、`visual`、`insert` | マウスの位置へ移る（タブの行ならそのタブへ、スクロールバーの印ならその行へ移り、つまみならドラッグを始める） |
| `mouse.drag` | 操作 | `normal`、`visual`、`insert` | ボタンを押した位置からマウスの位置までを選ぶ（スクロールバーのつまみなら表示領域を動かす） |
| `mouse.release` | 操作 | `normal`、`visual`、`insert` | ドラッグを終える（つまみの上の印を動かさずに離したら、その行へ移る） |
| `mouse.select-word` | 操作 | `normal`、`visual`、`insert` | マウスの位置の単語を選ぶ |
| `mouse.select-line` | 操作 | `normal`、`visual`、`insert` | マウスの位置の行を選ぶ |
| `mouse.scroll-down` | 操作 | `normal`、`visual`、`insert` | 表示領域を mouse.scrollLines の行だけ下へ送る |
| `mouse.scroll-up` | 操作 | `normal`、`visual`、`insert` | 表示領域を mouse.scrollLines の行だけ上へ送る |
| `mouse.scroll-right` | 操作 | `normal`、`visual`、`insert` | 行を折り返さないとき、表示領域を mouse.scrollColumns の列だけ右へ送る（折り返すときは、拡張機能が指定した折り返さない塊の行の上でその塊を送る） |
| `mouse.scroll-left` | 操作 | `normal`、`visual`、`insert` | 行を折り返さないとき、表示領域を mouse.scrollColumns の列だけ左へ送る（折り返すときは、拡張機能が指定した折り返さない塊の行の上でその塊を送る） |
| `insert.left` | 操作 | `insert` | 左へ |
| `insert.right` | 操作 | `insert` | 右へ |
| `insert.up` | 操作 | `insert` | 上の行へ |
| `insert.down` | 操作 | `insert` | 下の行へ |
| `insert.line-start` | 操作 | `insert` | 行の先頭へ |
| `insert.line-end` | 操作 | `insert` | 行末の位置へ |
| `insert.page-up` | 操作 | `insert` | 1 画面上へスクロールする |
| `insert.page-down` | 操作 | `insert` | 1 画面下へスクロールする |
| `insert.delete-prev-char` | 操作 | `insert` | 前の文字を消す |
| `insert.delete-char` | 操作 | `insert` | カーソルの文字を消す |
| `insert.delete-to-line-end` | 操作 | `insert` | カーソルから行末まで消す（行末では次の行をつなげる） |
| `insert.delete-prev-word` | 操作 | `insert` | 前の単語を消す（行の先頭では前の行とつなげる） |
| `insert.delete-to-line-start` | 操作 | `insert` | カーソルから行の先頭まで消す |
| `hover` | 操作 | `normal` | ホバー（LSP） |
| `peek.definition` | 操作 | `normal` | 定義をポップアップで見る（LSP） |
| `definition` | 操作 | `normal` | 定義へ移る（LSP） |
| `peek.implementation` | 操作 | `normal` | 実装をポップアップで見る（LSP） |
| `implementation` | 操作 | `normal` | 実装へ移る（LSP） |
| `peek.typeDefinition` | 操作 | `normal` | 型の定義をポップアップで見る（LSP） |
| `typeDefinition` | 操作 | `normal` | 型の定義へ移る（LSP） |
| `references` | 操作 | `normal` | 参照の一覧（LSP） |
| `rename` | 操作 | `normal` | 名前を変える（LSP） |
| `codeAction` | 操作 | `normal` | コードアクション（LSP） |
| `documentSymbols` | 操作 | `normal` | ファイルのシンボルの一覧（LSP） |
| `workspaceSymbols` | 操作 | `normal` | ワークスペースのシンボルの一覧（LSP） |
| `diagnostic.list` | 操作 | `normal` | ファイルの診断の一覧 |
| `diagnostic.listAll` | 操作 | `normal` | ワークスペースの診断の一覧 |
| `diagnostic.next` | 操作 | `normal` | 次の診断へ移る |
| `diagnostic.prev` | 操作 | `normal` | 前の診断へ移る |
| `format` | オペレーター | `normal`、`visual` | 整形する（LSP） |
| `debug.continue` | 操作 | `normal` | デバッグを始める、続行する（DAP） |
| `debug.pause` | 操作 | `normal` | 一時停止する（DAP） |
| `debug.terminate` | 操作 | `normal` | デバッグを終える（DAP） |
| `debug.restart` | 操作 | `normal` | デバッグをやり直す（DAP） |
| `breakpoint.toggle` | 操作 | `normal` | ブレークポイントを切り替える（DAP） |
| `breakpoint.conditional` | 操作 | `normal` | 条件付きのブレークポイントを置く（DAP） |
| `breakpoint.clear` | 操作 | `normal` | ブレークポイントをすべて消す（DAP） |
| `debug.stepOver` | 操作 | `normal` | ステップオーバー（DAP） |
| `debug.stepIn` | 操作 | `normal` | ステップイン（DAP） |
| `debug.stepOut` | 操作 | `normal` | ステップアウト（DAP） |
| `debug.runLast` | 操作 | `normal` | 前回の設定で実行する（DAP） |
| `debug.toggleUI` | 操作 | `normal` | DAP のペインを切り替える（DAP） |
| `debug.evaluate` | 操作 | `normal` | カーソルの位置の式の値を見る（DAP） |
| `debug.evaluate` | オペレーター | `visual` | 選んだ式の値を見る（DAP） |
| `debug.watch` | 操作 | `normal` | カーソルの位置の式をウォッチ式に足す（DAP） |
| `debug.watch` | オペレーター | `visual` | 選んだ式をウォッチ式に足す（DAP） |
| `preview.page-down` | 操作 | `normal`、`insert` | プレビューを 1 画面下へスクロールする |
| `preview.page-up` | 操作 | `normal`、`insert` | プレビューを 1 画面上へスクロールする |
| `preview.down` | 操作 | `normal`、`insert` | プレビューを 1 行下へスクロールする |
| `preview.up` | 操作 | `normal`、`insert` | プレビューを 1 行上へスクロールする |
| `view.child-next` | 操作 | `normal` | 切り替えの部品の次の子へ切り替える |
| `view.child-prev` | 操作 | `normal` | 切り替えの部品の前の子へ切り替える |
| `view.child-first` | 操作 | `normal` | 切り替えの部品の最初の子へ切り替える |
| `view.child-last` | 操作 | `normal` | 切り替えの部品の最後の子へ切り替える |
<!-- action-ids:end -->

### 拡張機能の設定と設定の誤り

`extensions.settings` は、拡張機能の ID から、その拡張機能に渡す設定への対応である。
中身は拡張機能ごとに違い、それぞれの設定の型の doc にある（[標準の拡張機能](#標準の拡張機能)の各節）。

設定ファイルの他の項目（`fixendofline`、`fileTypes`、`extensions.syncTimeoutMs` など）の一覧は[設定ファイルの項目](#設定ファイルの項目)に、詳しい値の形は `go doc ./internal/config Config` にある。
設定に誤りがあると、起動後にコマンドラインの行へ位置と内容を出し、誤りのある項目だけを既定値にする。
誤りが複数あれば、行には最初の 1 件と件数を出す。
`:messages`（`:mes`）で、すべての誤りと、拡張機能がメッセージの行に出した知らせ（言語サーバーの `window/showMessage`、DAP の止まった理由など）を古い順に読める。
拡張機能の進み具合（[拡張機能の進み具合](#拡張機能の進み具合)）は、画面の右下に出し、`:messages` には残さない。
行に出た誤りは、次のキーを打つまで、拡張機能の知らせで上書きされない。

### 拡張機能を使わない

`extensions.disabled` に拡張機能の ID を並べると、本体はその拡張機能の宣言ファイルを使わない。
どの契機でも起動せず、その拡張機能のキー、コマンド、ステータス行の部品も無くなる。
本体の起動で起動する拡張機能（起動の契機 `startup`。[スクリプトの拡張機能](#スクリプトの拡張機能)の宣言ファイルにも書ける）を止めるときに使う。

```jsonc
{
  "extensions": {
    "disabled": ["memusage", "git"],
  },
}
```

利用者の拡張機能のディレクトリと配布物の `extensions/` の両方に同じ ID があれば、どちらも使わない。
どの拡張機能にも無い ID を書くと、起動時に設定の誤りとして知らせる。
止めた拡張機能の部品を `statusline` や `tabline` に並べたままでも、そのコマンドを `keymap` の `command` や `commandAliases` に書いたままでも、設定の誤りにはならず、黙って使わない（`config.example.jsonc` の並びのまま `memusage` を止めてよい）。

### keymap から Ex コマンドを呼ぶ

`keymap` の右辺に `{ "command": "<正規の名前>", "args": "<引数>" }` と書くと、そのキーは、コマンドラインを出さずにその Ex コマンドを実行する（FR-154）。
`args` は省ける。

```jsonc
{
  "keymap": {
    "normal": {
      // 検索の一致の色を消す（:search.clearHighlight。Vim の :nohlsearch）
      "<C-l>": { "command": "search.clearHighlight" },
      // 行番号の列を出す、消すを切り替える（:option.toggle lineNumber.show。Vim の :set number!）
      "<Leader>n": { "command": "option.toggle", "args": "lineNumber.show" },
      // 拡張機能のコマンドも呼べる
      "<Leader>f": { "command": "finder.files" },
      // 外部の TUI を端末多重化ソフトのポップアップで開く（:terminal.popup keifu-wt）
      "<Leader>gk": { "command": "terminal.popup", "args": "keifu-wt" },
    },
  },
}
```

実行は、`:` で `search.clearHighlight` と打って `<CR>` を押したときと同じである。
違うのは、コマンドラインを出さないことと、打った行として残さないことだけである。
誤りは、`:` で打ったときと同じ文言でメッセージの行に出る。

`command` に書けるのは次の名前で、省略形は書けない。

- 本体の Ex コマンドの正規の名前（点を含む名前。`option.set`、`option.get`、`option.toggle`、`search.clearHighlight`、`buffer.saveWithoutFormat`、`tab.new`、`tab.send`、`tab.sendall`、`tab.split`、`terminal.popup`）
- 拡張機能のコマンドの ID（`finder.files`、`acp.prompt`）と、LSP と DAP の操作の名前（`hover` など。[LSP と DAP の既定のキー](#lsp-と-dap-の既定のキー)の表の ID）

別名（`set`、`nohlsearch`、`commandAliases` で足した別名）は書けない。別名は、コマンドラインで打つための入口である。
正規の名前がまだ無い Ex コマンド（`:w`、`:q`、`:help` など）も書けない。これらはキーの列（`":w<CR>"`）で割り当てる。
`args` は、コマンドラインで名前の後に打つ引数と同じである。
実行するのは 1 つのコマンドだけなので、`|` で次のコマンドへ続けるコマンド（`option.toggle` など）の `args` に `|` を書くと、設定の誤りになる（`|` そのものは `\|` と書く）。
`|` を値の一部として読む `option.set` と `terminal.popup`、拡張機能のコマンドの `args` には、`|` をそのまま書ける。

割り当てられるモードは `normal`、`visual`、`insert` で、`commandLine` には書けない。
左辺の規則と、同じキーになる項目の扱いは、[操作の ID](#操作の-id) と同じである。
モードは変えずに実行する（Vim の `<Cmd>` の割り当てと同じ）。

- `visual` では、選択を残したまま実行する。`:` で打つと入る `'<,'>` は付けない（書ける名前のコマンドは、どれも範囲を取らないため）
- `insert` では、インサートモードのまま実行する。入力は区切らないので、`ifoo<C-l>bar<Esc>` の後の `u` は `foobar` を一度に戻し、`.` は `foobar` を入れる
- コマンドが別のタブへ移ったとき（`tab.new`）は、`insert` なら移った先でインサートモードが続き、元のタブはノーマルモードに戻る。`visual` なら元のタブの選択を抜ける（Vim の `<Cmd>tabnew<CR>` と同じ）
- `insert` でファインダーなどのポップアップを開くと、元のタブの入力はそこで終わる。ポップアップで選んだファイルへは、ノーマルモードで移る
- `insert` の割り当ては、`action` と同じく、ファインダーの入力欄の中でも効く
- 外から開かれたファイル（`git commit` などが開く、待つだけの client のファイル）へ移ったときは、入力の途中でも、元のタブと開いたファイルのどちらもノーマルモードになる（Vim の `--remote-wait-silent` と同じ）。打ちかけのオペレーター、回数、コマンドラインなども、本体の既定の `<Esc>` で捨てる（`keymap` の `<Esc>` の割り当ては動かない）
- `.` では繰り返さない（コマンドラインで打った Ex コマンドと同じ）。マクロには打ったキーが入り、再生すると同じコマンドを実行する

`action` と `command` を 1 つのオブジェクトに両方書く、`command` を書かずに `args` を書く、書けない名前を書くと、設定の誤りとして知らせ、その割り当てを使わない。

### `<Leader>` と `leader`

`keymap` の左辺と右辺には、`<Leader>` と書ける（FR-97）。
`<Leader>` は、設定の `leader` に書いたキーの列に置き換わる。
`leader` の既定は `<Space>` なので、`"<Leader>d"` は `"<Space>d"` と同じである。
`<Leader>` の大文字と小文字は区別しない（`<leader>` でもよい）。

```jsonc
{
  // <Leader> を , にする。既定は "<Space>"
  "leader": ",",
  "keymap": {
    "normal": {
      "<Leader>w": ":w<CR>",
    },
  },
}
```

`leader` は `keymap` と同じ表記のキーの列で、`","`、`"<Space>"`、`"<C-k>"` のように書く。
次の値は誤りで、起動後に誤りの位置と内容を出し、既定の `<Space>` を使う。

- 空の値と、`<Leader>` を含む値
- 回数、レジスター、マクロ、ドットリピートとして先に読まれるキー（`1`〜`9`、`"`、`q`、`@`、`.`）で始まる値。`<Leader>` で始まるキーを割り当てられなくなるため
- `<Esc>` か `<CR>` で始まる値。モードを抜ける、コマンドラインを実行するキーが、leader の続きを待つようになるため

`<Leader>w`、`<leader>w`、`<Space>w`（leader が既定のとき）のように、表記は違っても同じキーの列になる左辺を同じモードに書くと、誤りとして知らせる。
効くのは、左辺の表記を文字コードの順に並べて最初の項目（この例では `<Leader>w`）で、残りは使わない。
拡張機能の宣言ファイル（`manifest.json`）の `contributes` の `keys` に書いた `<Leader>` も、同じく置き換わる。

`leader` を変えると、`<Leader>` を書いたキーの割り当てがすべて新しい `leader` で始まる。
設定のどこに `leader` を書いても結果は同じである。
Vim の `mapleader` は、マッピングを定義した時点の値で置き換えるので、この点が違う（[vim-differences.md](vim-differences.md)）。

## 見た目の設定

設定ファイルの `colorscheme`、`colors`、`symbols`、`icons`、`statusline` で、配色、記号、ファイルの種類のアイコン、ステータス行の並びを変えられる（要件定義 FR-91〜FR-93、FR-125、FR-152、基本設計 7.1）。
同梱の配色 iceberg を選び、その上に `colors` を重ねる例を、リポジトリの直下と配布物に `config.example.jsonc` として同梱している。
例をそのまま使うときは、`config.example.jsonc` を設定ファイルの場所へ写す。

```jsonc
{
  "colorscheme": "iceberg",
  "colors": {
    "nontext": { "fg": "#444b71" },
    "diagnostic.error": { "sp": "#e27878", "undercurl": true },
    "statusline.mode": { "bold": true },
  },
  "symbols": { "readonly": "[読]", "sign.breakpoint": "●", "popup.border": "╭─╮│╯─╰│" },
  "statusline": {
    "left": ["mode", "name", "modified", "readonly"],
    "right": ["filetype", "ruler", "position"],
  },
}
```

設定に誤り（知らない名前、読めない色、使えない記号）があると、起動後にコマンドラインの行へ位置と内容を出し、その項目だけを使わない。

### 配色の選択

`colorscheme` は、配色の名前の文字列である。
選んだ配色は本体の既定の色を名前ごとに置き換え、`colors` に書いた名前はその上でさらに置き換わる。
`colorscheme` を書かなければ、本体の既定の色（端末の 16 色の番号）に `colors` を重ねるだけである。

配色は、次の順に探す。

1. 設定ファイルと同じディレクトリの `colors/<名前>.jsonc`（`$XDG_CONFIG_HOME/vi-imitation/colors/<名前>.jsonc`。未設定なら `~/.config/vi-imitation/colors/<名前>.jsonc`）。設定ファイルが symlink でも、symlink の先ではなく symlink を置いた側のディレクトリを探す
2. 本体に同梱した配色

同じ名前なら 1 のファイルを使うので、同梱の配色を同じ名前のファイルで置き換えられる。
同梱しているのは `iceberg`（[iceberg.vim](https://github.com/cocopon/iceberg.vim) の暗い背景の色）だけで、値と写した元は `internal/config/colors/iceberg.jsonc` にある。
同梱の iceberg は、iceberg.vim の配色そのもの（`colors/iceberg.vim`）の色だけを持つ。
`colors/iceberg.vim` に対応するハイライトグループが無い名前（`message.info`、`popup.border`、`statusline.` で始まる部品の色、`sign.executionPoint`、`sign.breakpoint`、`sign.breakpointUnverified`）は、同梱の iceberg に無いので本体の既定の色になる。
ステータス行は Vim の iceberg と同じく `StatusLine` の反転（明るい灰色の帯）になる。
`config.example.jsonc` は、iceberg.vim のリポジトリの lightline のテーマの色を `colors` に書き、ステータス行を lightline に近い見た目にしている。
色は 24 ビットの `#rrggbb` で書いてあるので、24 ビットの色を出せる端末で使う。

配色のファイルは、`colors` の値と同じ形（色を付ける対象の名前から属性のオブジェクトへの対応）を最上位に書いた JSONC である。
配色に書かなかった名前は、本体の既定の色（端末の 16 色の番号など）になる。
後から足した名前（`markdown.` で始まる Markdown の要素の色など）は、前に書いた配色には無いので、その配色の中でそこだけ既定の色になる。
配色の色にそろえたいときは、[配色](#配色)の表の名前を配色のファイルに足す。

```jsonc
// ~/.config/vi-imitation/colors/mine.jsonc
{
  "keyword": { "fg": "#84a0c6" },
  "statusline": { "fg": "#c6c8d1", "bg": "#0f1117" },
}
```

名前に使えるのは英数字と `_` と `-` だけである。
見つからない名前と使えない名前は、起動後に `colorscheme` の位置の誤りとして知らせ、配色を使わずに起動する。
配色のファイルの中の誤り（知らない名前、読めない色）は、配色のファイルの位置で知らせ、その名前だけを使わない。
`:colorscheme` に当たるコマンドは無く、配色を変えたら起動し直す。

### 配色

`colors` は、色を付ける対象の名前から、属性のオブジェクトへの対応である。
属性のオブジェクトには次の項目を書ける。

| 項目 | 値 |
|---|---|
| `fg`、`bg`、`sp` | 文字の色、背景の色、下線と波線の色。`"#rrggbb"` の 24 ビットの色か、0〜255 の 256 色の番号。書かなければ端末の既定の色。本体は端末が 24 ビットの色を出せるかを確かめずに送るので、24 ビットの色を出せない端末では 256 色の番号で書く |
| `bold`、`italic`、`underline`、`undercurl`、`reverse` | 太字、斜体、下線、波線、文字と背景の色の入れ替え。真偽値 |

名前ごとに既定の属性を置き換え、既定の属性とは混ぜない。
例えば既定の `statusline` は反転と太字なので、`{ "bg": "#0f1117" }` だけを書くと反転と太字は消える。
ステータス行の部品の色（`statusline.` で始まる名前）だけは、`statusline` の属性の上に重ねる。
部品の色に `fg` か `bg` を書くと、`statusline` の反転は外す（既定の `statusline` は反転なので、外さないと部品の文字の色と背景の色が入れ替わって出る）。
このため、`statusline` に `bg` を書いていれば、部品の色に `fg` だけを書いても背景は `statusline` の色のままになる。
既定の `statusline`（反転だけで `bg` が無い）のまま部品の色に `fg` だけを書くと、その部品の背景は端末の既定の背景になる。
`statusline` の太字は外せないので、部品を太字にしたくないときは `statusline` 自体を書き換える。

色を付ける対象の名前は次のとおりである。
構文の色の 13 個の名前は、拡張機能（tree-sitter など）が `decoration/set` の `style` で使う名前と同じで、前に `syntax.` を付けない。
表に無い名前の範囲には色を付けない。
拡張機能は、名前の色の上に、拡張機能が決めた色（インレイヒントの薄い色、色コードの文字の範囲のその色など）を直に重ねることもある。直に重ねた色は `colors` では変えられない（拡張機能の設定で変える）。

| 名前 | 対象 | 既定 |
|---|---|---|
| `comment`、`keyword`、`string`、`number`、`constant`、`function`、`type`、`variable`、`operator`、`punctuation` | 構文の色（基本設計 6.1） | 端末の 16 色の一部。`variable` と `punctuation` は色なし |
| `tag`、`attribute` | JSX などのタグの名前と属性の名前（構文の色。基本設計 6.1） | 書いていなければ、`tag` は `keyword` の、`attribute` は `type` の今の色を引き継ぐ（Vim の HTML の構文の色と同じ対応）。`tag` と `attribute` を書いていない配色では、その配色の `keyword` と `type` の色になる。同梱の iceberg は `#b4be82` と `#a093c7` を書いている |
| `label` | ラベル（C の `goto` の飛び先、Rust のライフタイム、YAML のアンカーなど）の名前（構文の色。基本設計 6.1） | 書いていなければ、`keyword` の今の色を引き継ぐ（Vim の `Label` と同じ対応）。同梱の iceberg は `#b4be82` を書いている |
| `visual` | ビジュアルモードの選択の範囲 | 反転 |
| `statusline` | ステータス行 | 反転と太字 |
| `statuslinenc` | 出力の欄の下の行。端末のフォーカスの無いペインのステータス行（[フォーカスの無いペインのステータス行](#フォーカスの無いペインのステータス行)） | 文字の色が端末の 16 色の 8 で、反転（帯が 8 番の灰色になる） |
| `statusline.<部品の ID>` | ステータス行の部品（`statusline.mode`、`statusline.name`、`statusline.modified`、`statusline.readonly`、`statusline.filetype`、`statusline.recording`、`statusline.ruler`、`statusline.position`）。`statusline` の上に重ねる。フォーカスの無いペインのステータス行では重ねない | なし |
| `statusline.mode.normal`、`statusline.mode.insert`、`statusline.mode.visual`、`statusline.mode.commandline` | モードごとのモードの部品。`statusline.mode` の上に重ねる。`visual` は文字単位と行単位の両方 | なし |
| `statusline.ext` | 拡張機能が足した部品。`statusline`（タブの行では `tabline.fill`）の上に重ね、その上に拡張機能が部品ごとに選んだ色を重ねる | なし |
| `nontext` | バッファの最終行より後の `~`。長い行を折り返したときの `>`、`@@@`、`<<<` と続きの行の記号（[長い行の折り返し](#長い行の折り返し)）。行末の記号 `whitespace.eol`（[空白の記号](#空白の記号)） | 端末の 16 色の 12 |
| `specialkey` | `^A` や `<80>` の形で出した文字。空白の記号を描くときに、タブ文字の記号が空なら描く `^I` | 端末の 16 色の 12 |
| `whitespace` | 空白の記号（[空白の記号](#空白の記号)）のうち、タブ文字、空白、ノーブレークスペースの記号（Neovim の `Whitespace`） | 端末の 16 色の 12 |
| `fold` | 折りたたんだ行（[折りたたみ](#折りたたみ)）に出す、隠した行の数（`⋯ 23 行`）。行の残りの部分は構文の色のままにする | 書かなければ `comment` の色を引き継ぐ |
| `fold.mark` | 折りたたんだ行の番号の右に出す印（[折りたたみ](#折りたたみ)）。`linenr` と、拡張機能が行番号の列に付けた色の上に重ねる | 書かなければ `fold` の今の色を引き継ぐ |
| `linenr` | 行番号の列（[行番号](#行番号)）。番号の右の空けた 1 列を含む列の全体 | 端末の 16 色の 11（Vim の暗い背景の既定と同じ番号） |
| `search` | 直前の検索のパターンに一致する範囲（[検索の一致の色付け](#検索の一致の色付け)）。構文の色と診断の上、`visual` の下に重ねる | 文字は端末の 16 色の 0、背景は 11（Vim の暗い背景の既定と同じ番号） |
| `incsearch` | `/` と `?` でパターンを打っている間の、今の一致（[打つたびの検索](#打つたびの検索)）。`search` と `yank` の上、`visual` の下に重ねる | 反転（Vim の暗い背景の既定と同じ）。`search.highlight` が `true` のときは、下の `search` の文字と背景を入れ替えた色に見える。同梱の iceberg では iceberg.vim の `Normal` の文字と背景を入れ替えた色 |
| `yank` | `y` でヤンクした範囲に一時的に付ける色（[ヤンクした範囲の色付け](#ヤンクした範囲の色付け)）。`search` の上、`visual` の下に重ねる。`visual` と重なったところで選択の色を上に見せたいときは、反転でなく背景の色で書く | 背景が端末の 16 色の 6（Vim の暗い背景の `MatchParen` の既定と同じ番号）。同梱の iceberg では iceberg.vim の `PmenuSel` の色 |
| `surround.add` | 囲みの操作（`sa`、`sr`）が足した囲みに一時的に付ける色（[囲みを色で示す](#囲みを色で示す)） | 書かなければ `diff.add` の色を引き継ぐ |
| `surround.delete` | 囲みの操作（`sd`）が消した囲みを、一時的に残して見せる文字列の色 | 書かなければ `diff.delete` の色を引き継ぐ |
| `message.info`、`message.warning`、`message.error` | コマンドラインの行のメッセージ | 順に色なし、黄色、赤の背景 |
| `diagnostic.error`、`diagnostic.warning`、`diagnostic.info`、`diagnostic.hint` | 診断の範囲 | 波線か下線 |
| `popup` | 浮かべる窓（ホバーの説明、`:registers` の一覧、インサートモードの補完の候補の説明の窓とシグネチャの窓）と、コマンドラインの補完の候補の一覧（[コマンドラインの補完](#コマンドラインの補完)） | 灰色の背景 |
| `popup.selected` | `:registers` の一覧と補完の候補の一覧の選んでいる項目 | 水色の背景 |
| `popup.border` | 浮かべる窓の枠線。書かなければ `popup` の色 | なし |
| `popup.match` | 補完の候補の一覧の項目の、打った語に当たる先頭の文字（Neovim の `PmenuMatch`）と、シグネチャの窓のいま打っている引数。`popup` か `popup.selected` の上に重ねる | 太字 |
| `popup.scrollbar`、`popup.thumb` | 補完の候補の一覧と、候補の説明の窓のスクロールバーの溝とつまみ（Vim の `PmenuSbar` と `PmenuThumb`） | 順に灰色（`popup` と同じ）、明るい灰色の背景 |
| `popup.detail` | インサートモードの補完の候補の一覧の、名前の後ろの補足と補足の欄（blink.cmp の `BlinkCmpLabelDetail` と `BlinkCmpLabelDescription`）。選んでいない項目の `popup` の上に重ねる | 明るい灰色の文字 |
| `commandLine.popup` | コマンドラインを画面の上に出すとき（[コマンドラインを画面の上に出す](#コマンドラインを画面の上に出す)）の、入力の枠の中と、その下の候補の一覧の項目（noice.nvim の `NoiceCmdlinePopup`）。一覧の選んでいる項目と打った語に当たる文字は `popup.selected` と `popup.match` で描く | なし（端末の既定の文字と背景の色。noice.nvim の既定のリンク先の `Normal` と同じ） |
| `commandLine.popup.border`、`commandLine.popup.border.search` | コマンドラインを画面の上に出すときの枠線と題の、コマンドライン（`:`。候補の一覧の枠線も）と検索（`/`、`?`）（noice.nvim の `NoiceCmdlinePopupBorder` と `NoiceCmdlinePopupBorderSearch`） | 順に端末の 16 色の 12、11（noice.nvim の既定のリンク先の `DiagnosticSignInfo` と `DiagnosticSignWarn` に当たる `sign.diagnostic.info` と `sign.diagnostic.warning` と同じ番号）。同梱の iceberg では iceberg.vim の `DiagnosticSignInfo` と `DiagnosticSignWarn` の文字の色 |
| `finder.match` | ファジーファインダーの一覧の、入力に一致した文字 | 太字と下線 |
| `preview.line` | 項目のプレビュー（[項目のプレビュー](#項目のプレビュー)）の、項目の指す行（検索の一致した行など）。行の全体に付け、構文の色をその上に重ねる | 背景が端末の 16 色の 0。同梱の iceberg では iceberg.vim の `CursorLine` の背景 |
| `progress` | 画面の右下に重ねる拡張機能の進み具合（[拡張機能の進み具合](#拡張機能の進み具合)）の本文と百分率 | なし（端末の既定の文字の色） |
| `progress.title`、`progress.done` | 進み具合の表題と印の、続いている間と終わった後 | 順に端末の 16 色の 11、13（fidget.nvim の既定の `WarningMsg` と `Constant` に当てた本体の `message.warning` と `constant` と同じ番号） |
| `progress.failed` | 失敗して終わった進み具合の表題と印 | 端末の 16 色の 9（`sign.diagnostic.error` と同じ） |
| `scrollbar` | 右端のスクロールバー（[スクロールバー](#スクロールバー)）のつまみ。つまみのセルの文字と色の上に重ねるので、背景の色だけを書くと下の文字が残る | 反転（下の文字と背景の色を入れ替える。本体の既定の `visual` と同じで、端末の背景が暗くても明るくても読める）。同梱の iceberg では iceberg.vim の `Visual` の背景（nvim-scrollview の既定の `ScrollView` のリンク先。暗い背景の配色） |
| `scrollbar.diagnostic.error`、`scrollbar.diagnostic.warning`、`scrollbar.diagnostic.info`、`scrollbar.diagnostic.hint` | スクロールバーの診断の印。つまみの上では `scrollbar` の上に重ねる（既定では反転で、印の色の地に記号が出る） | 印の列の `sign.diagnostic.*` と同じ、端末の 16 色の 9、11、12、8 |
| `scrollbar.search` | スクロールバーの検索の一致の印 | 端末の 16 色の 14（情報の印の 12 と色で見分けられるようにした）。同梱の iceberg では iceberg.vim の `Normal` の文字の色 |
| `scrollbar.<種類>` | 拡張機能が後から足すスクロールバーの印の種類の色。`scrollbar.` の後に、`scrollbar.marks` に書ける形の名前（空でなく、コンマと空白を含まない）を書く。本体の表に無い名前でも誤りにしない。ただし、本体の種類（`diagnostic`、`search`）と同じか似た名前（`scrollbar.diagnostics.error`、`scrollbar.serch` など。点までの部分の編集距離が 2 以下）で本体の表に無いものは、書き間違いとして設定の誤りにする | なし |
| `band` | 拡張機能が窓の上端に重ねる帯（[窓の上端の帯](#窓の上端の帯)）の本文の列。帯の行の範囲の色はこの上に重ねる | 書かなければ `popup` の今の色を引き継ぐ（nvim-treesitter-context の既定の `TreesitterContext` は浮かべた窓の `NormalFloat` へのリンク）。同梱の iceberg も書かないので、`popup`（iceberg.vim の `Pmenu`）の色になる |
| `band.linenr` | 帯の行の、印の列と行番号の列 | 書かなければ `linenr` の今の色を引き継ぐ（nvim-treesitter-context の既定の `TreesitterContextLineNumber` は `LineNr` へのリンク）。同梱の iceberg も書かないので、`linenr`（iceberg.vim の `LineNr`）の色になる |
| `band.bottom` | 帯の最後の行の全体に重ねる色（帯と本文の境目に下線を引くときに書く。nvim-treesitter-context の `TreesitterContextBottom`） | なし |
| `inlayHint` | LSP のインレイヒント（[インレイヒント](#インレイヒント)）の文字列（Neovim の `LspInlayHint`）。前後の空白には付けない | 書かなければ `nontext` の今の色を引き継ぐ（Neovim の `LspInlayHint` は `NonText` へのリンク）。同梱の iceberg では `#8b80a8`（iceberg.vim の `NonText` の色は背景との比が 1.24 で読めないため） |
| `chunk`、`chunk.error` | カーソルを含むブロックの範囲の罫線（[ブロックの範囲を罫線で示す](#ブロックの範囲を罫線で示す)）と、構文の誤りを含むブロックの罫線（hlchunk.nvim の `HLChunk1` と `HLChunk2`） | 順に `#806d9c`、`#c21f30`（hlchunk.nvim の既定と同じ 24 ビットの色）。同梱の iceberg も書かない |
| `chunk.linenr` | 罫線を出しているブロックの行の行番号の列（hlchunk.nvim の `line_num` の `HLLineNum1`）。`linenr` の上に重ねる | 文字の色 `#806d9c`（hlchunk.nvim の既定と同じ）。背景は `linenr` のまま。同梱の iceberg も書かない |
| `sign.executionPoint`、`sign.breakpoint`、`sign.breakpointUnverified` | 印の列のデバッガーの印 | 順に黄色、赤、灰色 |
| `sign.diagnostic.error`、`sign.diagnostic.warning`、`sign.diagnostic.info`、`sign.diagnostic.hint` | 印の列の診断の印 | 順に赤、黄色、青、灰色 |
| `tabline`、`tabline.selected`、`tabline.fill` | タブの行の、ほかのタブ、いまのタブ、タブの右の空いた列 | 順に灰色の背景と下線、太字、反転 |
| `view.child`、`view.child.selected` | 切り替えの部品（[複数の子を見出しの行で切り替える](#複数の子を見出しの行で切り替える)）の見出しの行の、ほかの子の名前と、選んでいる子の名前 | 書かなければ、順に `tabline`、`tabline.selected` の今の色を引き継ぐ |
| `diff.add`、`diff.change`、`diff.delete`、`diff.text` | 見比べの、片側にだけある行、内容が違う行、もう片側にだけある行の位置の詰め物、違う行の中の違う文字 | 順に紺、紫、水色の背景（文字は青）、赤の背景と太字（Vim の暗い背景の既定と同じ番号） |
| `markdown.heading1`〜`markdown.heading6` | [Markdown を装飾して見せる](#markdown-を装飾して見せる)ときの、見出しの行の文字と背景（render-markdown.nvim の `RenderMarkdownH1`〜`H6` と `H1Bg`〜`H6Bg`）。見出しのアイコンと、行末から窓の右の端までを塗る空白にも付ける | 端末の 16 色の 13 と太字（Vim の Markdown の見出しの `Title` に近い番号）。同梱の iceberg では、オーナーの nvim の render-markdown.nvim と同じ `#e2a478` の文字と、レベルごとの背景 |
| `markdown.bullet` | 箇条書きの記号に重ねる `●` など | なし |
| `markdown.checkbox.unchecked`、`markdown.checkbox.checked` | チェックボックスのアイコン | 書かなければ `keyword` の今の色を引き継ぐ（Vim の Markdown の箇条書きの記号の色と同じ対応）。同梱の iceberg は `#b4be82` |
| `markdown.code` | コードブロックの背景（`RenderMarkdownCode`）。コードブロックの各行の本文の範囲と、行末から窓の右の端までと、閉じの行（```` ``` ```` を覆う空白）に付ける。いちばん下の色で、上に `markdown.code.text` を重ねる。見比べの窓では付けない（見比べの色を隠さないため） | なし（端末の 16 色の番号の背景は、端末によって文字と同じ色になりうるため）。同梱の iceberg は背景 `#1e2132` |
| `markdown.code.text` | コードブロックの本文の文字（`@markup.raw.block`）。本文の範囲に、`markdown.code` の上に重ねて付ける。見比べの窓でも付ける（見比べの色の上に重ねる） | 端末の 16 色の 9（Vim の Markdown のコードの区切りの `Special` と同じ番号。この拡張機能は区切りを隠すので、中身に付ける）。同梱の iceberg は `#b4be82` |
| `markdown.code.language` | コードブロックの開きの行（```` ```go ````）に重ねる言語の名前と、その後ろの空白。`markdown.code` には重ねず、この色だけで描く（背景も持つ） | 端末の 16 色の 9。同梱の iceberg は `#c6c8d1` の文字と背景 `#1e2132` |
| `markdown.code.inline` | インラインのコード（`RenderMarkdownCodeInline`）。`markdown.code` には重ねず、この色だけで描く（コードブロックとは別の要素） | 端末の 16 色の 9。同梱の iceberg は `#b4be82` の文字と背景 `#1e2132` |
| `markdown.quote` | 引用の縦線と引用の文字（`RenderMarkdownQuote`） | 書かなければ `comment` の今の色を引き継ぐ（Vim の Markdown の引用と同じ対応）。同梱の iceberg は `#b4be82` |
| `markdown.dash` | 水平線の罫線（`RenderMarkdownDash`） | 端末の 16 色の 12。同梱の iceberg は `#444b71` |
| `markdown.table.head`、`markdown.table.row` | テーブルの見出しの行（区切りの行と上の罫線を含む）と、それ以外の行の罫線 | 順に端末の 16 色の 13 と太字、なし。同梱の iceberg は `markdown.table.head` が `#e2a478` |
| `markdown.bold`、`markdown.italic` | 強調 | 順に太字、斜体 |
| `markdown.strikethrough` | 打ち消し。本体に打ち消し線の飾りが無いので色で見せる | 書かなければ `comment` の今の色を引き継ぐ。同梱の iceberg は `#6b7089` |
| `markdown.link`、`markdown.url` | リンクの文字列とリンクのアイコン、URL | `markdown.link` は端末の 16 色の 12 と下線、`markdown.url` は書かなければ `number` の今の色を引き継ぐ。同梱の iceberg はどちらも `#84a0c6` と下線 |
| `help.heading`、`help.table.head` | 本体がポップアップに合わせて整形した文書の、見出しと、表の見出し。`popup` の上に重ねる。`help.heading` は、接頭辞を省いた `:keys` の見出し（[用途ごとの一覧](#用途ごとの一覧)）にも付ける。ほかの `help.` で始まる名前は設定に書けるが、いまの `:help` は文書を整形せずに出すので、まだ見え方は変わらない | `help.heading` は端末の 16 色の 11 と太字、`help.table.head` は書かなければ `help.heading` の今の色を引き継ぐ。同梱の iceberg は `#e2a478` と太字 |
| `help.code`、`help.code.block` | 整形した文書の、`` ` `` で囲んだ語と、コードブロックの中身 | `help.code` は端末の 16 色の 14、`help.code.block` は書かなければ `help.code` の今の色を引き継ぐ。同梱の iceberg は `#b4be82` |
| `help.link` | 整形した文書のリンクの文字列 | 下線。同梱の iceberg は `#89b8c2` と下線 |
| `help.strong`、`help.emphasis` | 整形した文書の強調 | 順に太字、斜体 |

既定の属性の値は `internal/ui/theme.go` の `DefaultTheme` にある。

### 記号

`symbols` は、本体が描く記号の名前から、文字列への対応である。
書かなかった名前は既定の文字を使う。

| 名前 | 対象 | 既定 | 書ける文字列 |
|---|---|---|---|
| `sign.executionPoint` | 止まった位置の印 | `=>` | 表示幅が 1 か 2 の文字列 |
| `sign.breakpoint`、`sign.breakpointUnverified` | ブレークポイントの印 | `B`、`b` | 同上 |
| `sign.diagnostic.error`、`sign.diagnostic.warning`、`sign.diagnostic.info`、`sign.diagnostic.hint` | 診断の印 | `E`、`W`、`I`、`H` | 同上 |
| `readonly` | ステータス行の編集の禁止の印 | `[RO]` | 任意の文字列 |
| `modified` | ステータス行の未保存の印 | `[+]` | 任意の文字列 |
| `popup.border` | 浮かべる窓（編集の画面の中に描く窓。端末多重化ソフトのポップアップの枠線は端末多重化ソフトが描くので効かない）と、画面の上に出すコマンドライン（[コマンドラインを画面の上に出す](#コマンドラインを画面の上に出す)）の枠線 | 空（浮かべる窓は枠線なし。画面の上に出すコマンドラインは ASCII の枠線 `+-+|+-+|`） | 空か、表示幅が 1 の文字を 8 つ。並びは左上、上、右上、右、右下、下、左下、左 |
| `commandLine.title.command`、`commandLine.title.searchForward`、`commandLine.title.searchBackward` | 画面の上に出すコマンドラインの枠の題の、コマンドライン（`:`）、前方の検索（`/`）、後方の検索（`?`）。色は `commandLine.popup.border` と `commandLine.popup.border.search` | `Cmdline`、`Search forward`、`Search backward` | 任意の文字列。空なら題を出さない |
| `commandLine.title.input` | 拡張機能が 1 行の入力を聞く問い（[1 行の入力を聞く](#1-行の入力を聞く)）を画面の上の枠に出すときの題。色は `commandLine.popup.border` | `Input` | 同上 |
| `lineWrap.showBreak` | 長い行を折り返したとき（[長い行の折り返し](#長い行の折り返し)）に、続きの見た目の行の頭に付ける記号（Vim の `'showbreak'`）。色は `nontext` | 空（付けない） | 任意の文字列。本文の幅から 2 を引いた列数より広ければ付けない |
| `whitespace.tab` | 空白の記号を描くとき（[空白の記号](#空白の記号)）の、タブ文字の記号（Vim の `'listchars'` の `tab`）。色は `whitespace` | `> ` | 空か、表示幅が 1 の文字を 2 つか 3 つ。空ならタブ文字を `^I` で描く |
| `whitespace.space` | 行頭と行末でない空白の記号（`space`）。色は `whitespace` | 空（描かない） | 空か、表示幅が 1 の文字を 1 つ |
| `whitespace.lead` | 行頭の空白の記号（`lead`）。空なら `whitespace.space` を使う。色は `whitespace` | 空 | 同上 |
| `whitespace.trail` | 行末の空白の記号（`trail`）。空なら `whitespace.space` を使う。色は `whitespace` | `-` | 同上 |
| `whitespace.nbsp` | ノーブレークスペース（U+00A0 と U+202F）の記号（`nbsp`）。色は `whitespace` | `+` | 同上 |
| `whitespace.eol` | 行末の記号（`eol`）。色は `nontext` | 空（描かない） | 同上 |
| `progress.running`、`progress.done`、`progress.failed` | 画面の右下の進み具合（[拡張機能の進み具合](#拡張機能の進み具合)）の行の右の端に付ける、続いている印、成り立って終わった印、失敗して終わった印。色は `progress.title`、`progress.done`、`progress.failed` | `...`、`done`、`failed` | 任意の文字列。空なら付けない |
| `scrollbar.diagnostic.error`、`scrollbar.diagnostic.warning`、`scrollbar.diagnostic.info`、`scrollbar.diagnostic.hint` | 右端のスクロールバー（[スクロールバー](#スクロールバー)）の診断の印。色は同じ名前の色 | `E`、`W`、`I`、`H` | 空か、表示幅が 1 の文字を 1 つ。空ならその印を描かない |
| `scrollbar.search` | スクロールバーの検索の一致の印。色は `scrollbar.search` | `=` | 同上 |
| `scrollbar.<種類>` | 拡張機能が後から足すスクロールバーの印の種類の記号。名前の規則（本体の種類の書き間違いを誤りにすることを含む）は色の `scrollbar.<種類>` と同じで、本体の表に無い名前でも誤りにしない | 空（描かない） | 同上 |
| `fold.mark` | 折りたたんだ行の番号の右に出す印（[折りたたみ](#折りたたみ)）。色は `fold.mark` | `▸` | 同上 |

どの記号にも、タブと制御文字は書けない。
印の列は 2 列なので、表示幅が 1 の印は右に空白を置いて描く。
既定の記号は、折りたたみの印 `▸` を除いて ASCII にしてある。`▸` は、次に書く幅が曖昧な文字ではない。
罫線（`─`）や `●` のような、Unicode で幅が曖昧と定められた文字は、本体は 1 列と数える（Vim の `'ambiwidth'` の既定の `single` と同じ）。
端末がそれらの文字を 2 列で描く設定だと、列がずれる。

ブロックの範囲の罫線（[ブロックの範囲を罫線で示す](#ブロックの範囲を罫線で示す)）の記号は、この `symbols` ではなく、tree-sitter の拡張機能の設定 `extensions.settings.treesitter.chunk.symbols` に書く。
ここに `chunk.verticalLine` などと書くと、本体の知らない記号の名前として設定の誤りになる。
罫線の既定の記号（`─`、`│`、`╭`、`╰`）と設定の例の記号（`═`、`║`、`╔`、`╚`、`▶`）も幅が曖昧な文字なので、2 列で描く端末では罫線の列がずれる。

### アイコン

[ファジーファインダー](#ファジーファインダー)と[ファイラ](#ファイラ)の、ファイルとディレクトリの項目の前に、ファイルの種類のアイコンを付ける（nvim の neo-tree と fzf-lua が使う nvim-web-devicons と同じ見た目）。
アイコンは [Nerd Font](https://www.nerdfonts.com/) のグリフなので、端末のフォントに Nerd Font を使っていない環境では、アイコンの位置に四角や `?` が出る。
そのときは、設定ファイルに次のように書いて切る（同梱の `config.example.jsonc` にも書いてある）。

```jsonc
"icons": { "show": false }
```

実行中に `:option.set icons.show false` でも切れる。
本体が一覧を作り直したとき（開いたとき、ファイラで木を開閉したとき、拡張機能が中身を送り直したとき）から効く。

アイコンは、ファイルの拡張子でなく、本体が対応表で決めたファイルの種類（設定の `fileTypes` で足した種類を含む）ごとに決まる。
1 行目の `#!` は見ない（[ファイルの種類の判定](#ファイルの種類の判定)）。
ほかに、閉じたディレクトリ、開いたディレクトリ、種類の分からないファイルのアイコンがある。
既定の表は、本体が判定できる種類の全部と、`fileTypes` で足すことの多い種類（`html`、`dockerfile` など）を持つ。
文字と色は nvim-web-devicons（ディレクトリは neo-tree.nvim）から写したもので、値と写した元は `internal/ui/icons_default.go` にある。
キー、コマンド、レジスター、行の一覧には付けない。

`icons` の `show` のほかの項目で、表のアイコンを名前ごとに書き換えられる。

```jsonc
"icons": {
  "directory": { "text": "D", "fg": "#73cef4" },
  "fileTypes": {
    "go": { "text": "G", "fg": "#00add8", "bold": true },
    "lua": { "text": "L", "fg": 74 },
  },
}
```

| 名前 | 対象 |
|---|---|
| `directory` | 閉じたディレクトリ（ファイラで開いていないもの） |
| `directoryOpen` | 開いたディレクトリ |
| `file` | 種類の分からないファイル（種類が決まらないか、表に無い種類） |
| `fileTypes` の下の種類の名前 | その種類のファイル。表に無い種類も書ける |

1 つのアイコンは、文字列の `text` と、[配色](#配色)の `colors` と同じ属性の項目（`fg`、`bg`、`sp`、`bold` など）を持つ。
`text` は文字そのものでも、JSON の `\u` の書き方でも書ける（上の例は、どの端末でも読めるように ASCII にした）。
ただし `\u` の後の 16 進は 4 桁なので、U+FFFF より大きいグリフ（Nerd Font の `md-` の多く）は、サロゲートの組か文字そのものを書く。
例えば U+F0868 は、`\u` の後に `db82` を書いたものと、`\u` の後に `dc68` を書いたものを並べる。
`\u` の後に 5 桁の `f0868` を書くと、U+F086 と `8` の 2 文字になり、誤りとして使わない。
書いた名前は既定のアイコンを置き換え、既定の文字と色を混ぜないので、色だけを変えるときも `text` を書く（`text` の無いアイコンは誤りとして使わない）。
`text` は 1 つの文字（後に続く結合文字を含む）で、表示幅が 1 か 2 のものにする。
幅 2 のアイコンを書くと、どの行のアイコンも 2 列の幅にそろえて置く。
Nerd Font のグリフは 1 列と数える（記号と同じく Vim の `'ambiwidth'` の既定の `single` と同じ）。
端末を「曖昧な幅の文字を 2 列にする」設定にしていると、記号と同じくアイコンの右の列がずれる。
アイコンの色は窓の背景の上に重なり、配色（`colorscheme`）では変わらない。

### ステータス行の並び

`statusline` は、`left` と `right` の 2 つの項目を持つオブジェクトで、どちらも部品の ID の配列である。
`left` の部品は左の端から、`right` の部品は右の端に寄せて、配列の順に並べる。
並べなかった部品は出さない。
同じ部品を 2 回並べると 2 回出す。
`statusline` を書かなければ、次の既定の並びを使う。
`statusline` を書いて `left` か `right` を省くと、省いた側には何も出さない。

```jsonc
{
  "statusline": {
    "left": ["mode", "name", "modified", "readonly"],
    "right": ["recording", "ruler", "position"],
  },
}
```

| 部品の ID | 中身 |
|---|---|
| `mode` | モードの名前（`NORMAL`、`INSERT`、`VISUAL`、`VISUAL LINE`、`COMMAND`） |
| `name` | バッファの名前（ファイルのパス）。無ければ `[No Name]` |
| `modified` | 未保存の変更があるときの印（`symbols` の `modified`） |
| `readonly` | 編集を禁止しているときの印（`symbols` の `readonly`） |
| `filetype` | ファイルの種類（`go` など）。判定できなければ出さない |
| `recording` | マクロの記録中の表示（`recording @q`） |
| `ruler` | カーソルの位置。Vim のルーラーと同じ「行,バイトの列-表示の列」 |
| `position` | 表示している範囲の位置（`All`、`Top`、`Bot`、`NN%`） |

部品は、中身の左右に空白を 1 つずつ置き、部品の色で描く。
`modified` と `readonly` は、前に部品があれば左の空白を置かずに続ける（`a.go [+]`）。
幅が足りなければ、右の部品を優先する。
左の部品が収まらなければ、Vim と同じく名前の先頭を `<` で切り、名前の後の `[+]` と `[RO]` を残す（`<4030-b80ff77dac4f/find.go [RO]`）。
名前を `<` だけにしても収まらなければ、名前を出さずに印を残し、それでも収まらなければ左の部品を右の端で切る。

### 拡張機能の部品

拡張機能は、宣言ファイルの `contributes.statusline` で部品を足せる（基本設計 7.1）。
部品の ID は拡張機能の ID と `.` で始まり、その後に `.` を含まない（`mrreview.status`）。
本体の部品と同じく、`statusline` と `tabline` の `left` と `right` に ID を書いて並べる。

```jsonc
{
  "statusline": {
    "left": ["mode", "mrreview.status", "name", "modified", "readonly"],
    "right": ["memusage.rss", "ruler", "position"],
  },
}
```

並べた部品の拡張機能は、起動の契機を待たずに本体の起動時（最初の画面を描いた後）に起動する。
標準の拡張機能の部品は、メモリの使用量の `memusage.rss`（[メモリの使用量](#メモリの使用量)）である。
部品の中身は拡張機能が送る。
中身が届くまでと、拡張機能が中身を空にした間は、その部品を出さない。
拡張機能が異常で終わるか止まると、その拡張機能の部品は消え、再起動した拡張機能が送り直すまで出ない。
中身はバッファに依らず、どのバッファのステータス行にも同じものを出す。
`:ext sync` で部品の拡張機能を入れ替えたときも、起動し直して部品を送り直させる。
幅が足りなければ、本体の部品（モード、名前の末尾の 20 列、位置など）より先に、拡張機能の部品を幅の広いものから切り詰め（末尾を `>` にする）、それでも足りなければ落とす。
1 つの部品の中身は 256 文字までで、超えた分は捨てる。
`.` を含む ID を、どの拡張機能も足していなければ、起動時に設定の誤りとして知らせて出さない。

### フォーカスの無いペインのステータス行

本体は、端末にフォーカスの通知を求める。
端末がフォーカスを失ったと知らせたペインでは、ステータス行を `statuslinenc` の色（[配色](#配色)）で描き、モードの名前（`NORMAL`、`INSERT` など）を出さない。
名前、未保存の印、カーソルの位置などのほかの部品は出すが、部品ごとの色（`statusline.` で始まる名前と、拡張機能の部品の色）は付けず、行全体を `statuslinenc` の色にする。
フォーカスが戻ると、`statusline` の色とモードの名前に戻る。
デバッグの情報のペインやファイラのペインのように、拡張機能が分割したペインに開いた部品も、同じく描き分ける。
tmux の `focus-events` が `on` なら、デバッグの情報のペインのようにフォーカスを移さずに開いたペインは、開いたときからフォーカスの無い描き方になる（tmux は、そのペインに入るまで通知を送らないため）。

```text
フォーカスのあるペイン:  NORMAL  /work/main.go [+]                    12,5  Top
フォーカスの無いペイン:  /work/main.go [+]                            12,5  Top
```

通知を 1 回も受けていないペイン（通知を送らない端末の中、tmux の `focus-events` が `off`）は、今までどおり、いつもフォーカスのあるペインとして描く。
本体は tmux の設定を変えないので、tmux の中で使うときは `~/.tmux.conf` で `focus-events` を `on` にする（tmux 3.4 の既定は `off`）。
`on` にすると、通知を求めるほかのプログラム（Vim など）にも通知が届くようになる。
外側の端末が通知を送らなくても、tmux の中のペインを移ったときの通知は届く。

```sh
# ~/.tmux.conf
set -g focus-events on
```

既定の色では、`statusline` は反転と太字、`statuslinenc` は文字の色を端末の 16 色の 8 番にした反転である。
フォーカスのあるペインの帯は端末の文字の色、無いペインの帯は端末の 8 番の色（多くの配色で灰色）になり、帯の色で見分けられる。
8 番の色は端末の配色で決まるので、明るい背景の配色では、8 番が端末の文字の色に近く、2 つの帯の差が小さいことがある。
16 色を出せない端末（`TERM` の色数が 8）の中の tmux は、8 番を 0 番の色と太字に置き換えて送る。
見分けにくければ、`colors` で `statuslinenc` の色を変える（[配色](#配色)）。
次の例は、反転を外して帯を無くし、太字と下線の文字にする。

```jsonc
{
  "colors": {
    "statuslinenc": { "bold": true, "underline": true },
  },
}
```

フォーカスの通知はキーとして扱わない。
インサートモードで文字にならず、マクロの記録とドットリピートに残らず、`g` の後や `d` の後のキーの待ちも取り消さない（Vim 9.1 と Neovim 0.12.5 と同じ）。
`:!` で端末を外部のコマンドへ渡している間は通知を止め、コマンドへ届けない。
`:!` の間にペインを移ったときは、本体の画面は戻った後も、次にペインを移るまで前の状態のまま描く（tmux 3.4 は、通知を求め直したときに今のフォーカスを知らせないため）。
最後にキーを打った client で決める表示（[スクロールバー](#スクロールバー)の `scrollbar.currentOnly`）は、フォーカスの通知では変わらない。
herdr と herdr app の中で通知が届くかは確かめていない。
本体の client が `kill -9` で止まると、通知を止める列を出せないので、そのペインのシェルで `printf '\e[?1004l'` か `reset` を打って戻す。

### タブの行

タブの行は、既定ではタブが 1 つでも出る。タブが 2 つ以上のときだけ出すには、`tabline` の `show` を `"multiple"` にする（既定は `"always"`。[タブとジャンプ](#タブとジャンプ)）。

```jsonc
{ "tabline": { "show": "multiple" } }
```

タブの行も、`statusline` と同じく `left` と `right` で部品を並べられる。
タブの見出しの並びは部品 `tabs` で、他の部品を描いた残りの幅を使う。
`left` も `right` も書かなければ、`tabs` だけを左に置く（`{ "left": ["tabs"], "right": [] }`）。
どちらかを書くと、省いた側には何も出さない。`tabs` を並べなければタブの見出しは出ない。
`tabs` の他に、ステータス行の本体の部品（`mode`、`name` など。いまのバッファのもの）と拡張機能の部品を並べられる。
部品の色は `tabline.fill` の上に重ねる。

```jsonc
{ "tabline": { "show": "always", "left": ["tabs"], "right": ["memusage.rss"] } }
```

`tabs` は 2 回並べても、左、右の順で最初の 1 つだけを出す。
`tabs` をステータス行に並べると、未知の部品として設定の誤りにする。

## Ex コマンドの一覧

本体の Ex コマンドは次のとおりである（`internal/command/ex` の表と、`:ext`、`:help`、`:keys`、`:messages`、`:intro`）。
括弧の中は、打てる最も短い省略形である。
範囲（`:3,5d` の `3,5`、`%`、`'<,'>`）の書き方は Vim と同じで、パターンは Go の `regexp` の文法で書く（[vim-differences.md](vim-differences.md)）。
`|` で続けて書ける。

| コマンド | 動作 |
|---|---|
| `:w`、`:write`（`:w`） | バッファを書き出す。`:w ファイル` は別のファイルへ書く。`:w!` は既にあるファイルへも書く。範囲はバッファの全体（`:%w`）だけを書ける |
| `:buffer.saveWithoutFormat`（省略できない） | 保存の前の整形をせずに、バッファを書き出す。`!` と、書き出す前の問いは `:w` と同じで、引数と範囲は取らない（[整形せずに保存する](#整形せずに保存する)） |
| `:wq`（`:wq`） | 書き出してタブを閉じる |
| `:x`、`:xit`（`:x`） | 変更があるか、ファイルを書いたときだけ書き出し、タブを閉じる |
| `:q`、`:quit`（`:q`） | タブを閉じる。未保存の変更があれば E37 で断り、`:q!` は変更を捨てる。client の最後のタブを閉じると、その client が終わる |
| `:wa`、`:wall`（`:wa`） | 未保存の変更のあるバッファをすべて書き出す |
| `:qa`、`:qall`（`:qa`） | この client のタブをすべて閉じる。`:qa!` は変更を捨てる。設定 `quitAll.allClients` が `true` なら、同じ server のすべての client を終える |
| `:wqa`、`:wqall`、`:xa`、`:xall`（`:wqa`、`:xa`） | この client のタブの未保存の変更を書き出して、タブをすべて閉じる。設定 `quitAll.allClients` が `true` なら、すべてのバッファを書き出して、すべての client を終える |
| `:e`、`:edit`（`:e`） | `:e ファイル` は、ファイルを新しいタブで開く。引数を省くと、ファイルを読み直す（`:e!` は変更を捨てる） |
| `:b`、`:buffer`（`:b`） | `:b 番号` か `:b 名前の一部` で、そのバッファのタブへ移る |
| `:bn`、`:bnext`（`:bn`） | 番号の順に次のバッファのタブへ移る。`:bn 3` は 3 個先。最後の次は最初へ回る |
| `:bp`、`:bprevious`、`:bN`、`:bNext`（`:bp`、`:bN`） | 番号の順に前のバッファのタブへ移る。`:bp 3` は 3 個前。最初の前は最後へ回る |
| `:bd`、`:bdelete`（`:bd`） | バッファを閉じる。引数はバッファの番号か名前の一部 |
| `:ls`、`:buffers`（`:ls`） | 開いているバッファの一覧を出す |
| `:tabmove`（`:tabm`） | タブを動かす。`:tabm 0` は先頭、`:tabm` は末尾、`:tabm +1` と `:tabm -1` は 1 つ右と左 |
| `:tab.new`（省略できない） | 名前の無い空のバッファを、いまのタブの右の新しいタブで開く。`:tab.new ファイル` は `:e ファイル` と同じ。Vim の `:tabnew` の名前は、設定ファイルの別名で付ける（[Ex コマンドの別名を足す](#ex-コマンドの別名を足す)） |
| `:tab.send`（省略できない） | `:tab.send N` で、いまのタブを同じ window の別の client N のタブにする。未保存の変更とアンドゥの履歴はそのまま（[同じ window の複数の client](#同じ-window-の複数の-client)） |
| `:tab.sendall`（省略できない） | `:tab.sendall N` で、この client のすべてのタブを client N へ送り、この client を終える（[同じ window の複数の client](#同じ-window-の複数の-client)） |
| `:tab.split`（省略できない） | `:tab.split`、`:tab.split down`、`:tab.split left` で、いまのペインを右（省いたとき）、下、左に分割し、新しいペインの client へいまのタブを移す。未保存の変更とアンドゥの履歴はそのまま（[同じ window の複数の client](#同じ-window-の複数の-client)） |
| `:suspend`（`:sus`）、`:stop`（`:st`） | `<C-z>` と同じく、シェルの背面へ移す。`!` の有無で動作は変わらない（[シェルの背面へ移す](#シェルの背面へ移す)） |
| `:popup`（`:popu`） | カーソルのあるタブをポップアップへ縮める（[ポップアップ](#ポップアップ)） |
| `:tabopen`（`:tabop`） | ポップアップをタブへ広げる（[ポップアップ](#ポップアップ)） |
| `:jumps`（`:ju`） | ジャンプリストを出す |
| `:registers`（`:reg`） | レジスターと履歴の一覧を出す（[レジスターと履歴](#レジスターと履歴)） |
| `:readonly`（`:reado`） | バッファの編集の禁止を切り替える（[編集の禁止](#編集の禁止)） |
| `:s`、`:substitute`（`:s`） | `:[範囲]s/パターン/置換/[フラグ]` で置き換える。範囲を省くとカーソルの行。ファイルの全体は `:%s/パターン/置換/g` |
| `:g`、`:global`（`:g`） | `:[範囲]g/パターン/コマンド` で、パターンに一致する行ごとにコマンドを実行する |
| `:v`、`:vglobal`（`:v`） | `:[範囲]v/パターン/コマンド` で、パターンに一致しない行ごとにコマンドを実行する |
| `:d`、`:delete`（`:d`） | `:[範囲]d [レジスター] [回数]` で行を消す |
| `:!`（`:!コマンド`） | 端末をコマンドに渡して実行する（[外部のコマンドとエディタの中のエディタ](#外部のコマンドとエディタの中のエディタ)） |
| `:terminal.popup`（省略できない） | `:terminal.popup コマンド` で、コマンドを端末多重化ソフトのポップアップで動かす。外では `:!` と同じに動く（[コマンドをポップアップで動かす](#コマンドをポップアップで動かす)） |
| `:{範囲}!コマンド` | 範囲の行を外部のコマンドの標準入力に渡し、出力で置き換える |
| `:r !コマンド`、`:read !コマンド`（`:r`） | 外部のコマンドの出力を、カーソルの行（`:0r` は先頭）の後に入れる |
| `:{行番号}` | その行へ移る（`:$` は最後の行） |
| `:output`（`:out`） | 出力の欄を開く。`:output 名前` は、その名前の欄を出す（[出力の欄](#出力の欄)） |
| `:outclose`（`:outc`） | 出力の欄を閉じる（[出力の欄](#出力の欄)） |
| `:checktime`（`:checkt`） | 開いているバッファのファイルが外で変わっていないかを確かめる |
| `:diffsplit`（`:diffs`） | `:diffsplit ファイル` で、いまのペインの右に新しいペインを開き、ファイルといまのタブを見比べる（[2 つのファイルを見比べる](#2-つのファイルを見比べる)） |
| `:diffthis`（`:difft`） | 2 つの client のタブで打つと、その 2 つを見比べる（[2 つのファイルを見比べる](#2-つのファイルを見比べる)） |
| `:diffoff`（`:diffo`） | いまのタブの見比べを終える（[2 つのファイルを見比べる](#2-つのファイルを見比べる)） |
| `:diffupdate`（`:diffu`） | 見比べの差分を計算し直す（[2 つのファイルを見比べる](#2-つのファイルを見比べる)） |
| `:option.set`（省略できない） | `:option.set 名前 値` で設定の項目の値を変える（[実行中に設定を変える](#実行中に設定を変える)） |
| `:option.get`（省略できない） | `:option.get 名前` で設定の項目の今の値を出す（[実行中に設定を変える](#実行中に設定を変える)） |
| `:option.toggle`（省略できない） | `:option.toggle 名前` で真偽の設定の項目を反転する（[実行中に設定を変える](#実行中に設定を変える)） |
| `:set`（`:se`） | Vim の `:set` の書き方の一部を、`:option.set`、`:option.get`、`:option.toggle` に変換して実行する別名（[実行中に設定を変える](#実行中に設定を変える)） |
| `:search.clearHighlight`（省略できない） | 次の検索まで、検索の一致の色を消す（[検索の一致の色付け](#検索の一致の色付け)） |
| `:nohlsearch`（`:noh`） | `:search.clearHighlight` の別名 |
| `:ext`（`:ext`） | `:ext sync`、`:ext update` で拡張機能を取得する（[拡張機能の取得](#拡張機能の取得ext-sync)） |
| `:help`、`:h`（`:h`） | `:help 語` で、キー、コマンド、設定などの説明を出す。語を省くと、目的を打って絞り込める語の一覧を開く（[ヘルプとキーの一覧](#ヘルプとキーの一覧)） |
| `:keys`（`:keys`） | キーの一覧を出す（[ヘルプとキーの一覧](#ヘルプとキーの一覧)） |
| `:messages`（`:mes`） | メッセージの行に出た誤りと知らせを、古い順に出す（[拡張機能の設定と設定の誤り](#拡張機能の設定と設定の誤り)） |
| `:intro`（`:int`） | 起動の案内を出し、次のキーを 1 つ受けて消す（[起動の案内](#起動の案内)） |

拡張機能のコマンドと、LSP と DAP の操作の名前（`:hover` など）も、`:` の後に打って呼べる（[拡張機能のコマンドを呼ぶ](#拡張機能のコマンドを呼ぶ)）。

### Ex コマンドの別名を足す

設定ファイルの `commandAliases` に、Ex コマンドの名前を付け替えるだけの別名を書ける。
同梱の `config.example.jsonc` は、Vim の名前の `:tabedit`（`:tabe` まで省略できる）と `:tabnew` を、どちらも `:tab.new` の別名にしている。
`:tab.new ファイル` は `:e ファイル` と同じく新しいタブでファイルを開き、引数なしの `:tab.new` は空のタブを開くので、どちらの名前も Vim と同じに使える。

```jsonc
{
  "commandAliases": {
    // :tabe ファイル は :e ファイル と同じく、ファイルを新しいタブで開く。引数なしの :tabe は空のタブを開く
    "tabedit": { "command": "tab.new", "min": 4 },
    // :tabnew は空のタブを開く
    "tabnew": { "command": "tab.new" },
    // 拡張機能のコマンドにも別名を付けられる（:ff か :f でファイルを探す）
    "ff": { "command": "finder.files", "min": 1 },
  },
}
```

キーは別名の名前で、英字だけで書く。
`command` は付け替える先で、本体の Ex コマンドの省略しない名前（`edit`、`tab.new`）か、拡張機能のコマンドの ID（`finder.files`、`help`）を書く。
`min` は省略できる最短の長さで、省くと省略できない（名前をすべて打つ）。
範囲、`!`、引数の扱いは、付け替える先のコマンドと同じである。
足した別名は、コマンドの一覧（`:finder.commands`）と `:help` の「設定ファイルの Ex コマンドの別名」の節に出る。

次の別名は設定の誤りとして知らせ、その別名だけを使わない。

- 付け替える先が、本体の Ex コマンドの名前でも拡張機能のコマンドの ID でもない（省略形の `e` と、別名の `set` も書けない）
- 名前か省略形が、本体の Ex コマンド、別名（`:set`、`:nohlsearch` と、先に書いた別名）、拡張機能のコマンドと重なる。例えば `"editor": { "command": "write", "min": 1 }` は、`:e` が `:edit` と重なる
- `min` が名前の長さより大きい、名前に英字でない文字がある

### コマンドラインの補完

<!-- help-words: command-line commandLine.complete* completionMenu.height -->

`:` のコマンドラインで `<Tab>` を打つと、行末の語を補い、候補をコマンドラインの真上の一覧に出す（Neovim の `wildmenu` と `wildoptions=pum` と同じ見た目）。
補うのは次のものである。

| 語の位置 | 補うもの | 例 |
|---|---|---|
| コマンドの名前 | 本体の Ex コマンド、別名、拡張機能のコマンド、LSP と DAP の操作の名前 | `:he<Tab>` は `:help`、`:finder.<Tab>` はファインダーのコマンドの一覧 |
| `:e`、`:w`、`:wq`、`:x`、`:tab.new`、`:diffsplit`（と、それらの別名）の引数 | ファイルとディレクトリ | `:e ~/<Tab>`、`:e src/ma<Tab>` |
| `:set` の引数 | 設定の Vim の名前と、`=` の後の値 | `:set nu<Tab>` は `:set number`、`:set no<Tab>` は真偽の設定の一覧、`:set ts=<Tab>` は今の値 |
| `:option.set`、`:option.get`、`:option.toggle` の引数 | 設定の名前と、`:option.set` の値 | `:option.set lineWrap.enabled <Tab>` は `true` と `false` |
| `:b`、`:bd` の引数 | 開いているバッファの名前 | `:b mai<Tab>` |
| `:tab.send`、`:tab.sendall` の引数 | タブを送れるほかの client の番号 | `:tab.send <Tab>` |
| `:tab.split` の引数 | 分割の向き（`right`、`down`、`left`） | `:tab.split d<Tab>` |
| `:help` の引数 | `:help` で引ける語 | `:help :option<Tab>` |
| `:ext` の引数 | `sync`、`update` | `:ext <Tab>` |

`|` で続けて書いたコマンドは、最後のコマンドを補う（`:w | e ma<Tab>`）。
補うものの無い所（`:q` の引数、`:s` のパターン、拡張機能のコマンドの引数）では、`<Tab>` はタブ文字として入る（Vim と同じ）。
検索（`/`、`?`）の入力では補わない。

一覧を出している間のキーは次のとおりである。

| キー | 動作 |
|---|---|
| `<Tab>`、`<C-n>`、`<Down>`、`<Right>` | 次の候補を入れる。最後の候補の次は、打った語に戻る |
| `<S-Tab>`、`<C-p>`、`<Up>`、`<Left>` | 前の候補を入れる。最初の候補の前は、打った語に戻る。一覧を出していないときの `<S-Tab>` は、補い始めて最後の候補を入れる |
| `<PageDown>`、`<PageUp>` | 一覧の高さだけ先と前の候補を入れる |
| `<C-e>` | 打った語に戻して一覧を閉じる |
| `<C-y>` | 入れている候補のまま一覧を閉じる |
| `<CR>` | 候補を選んでいれば、`<C-y>` と同じく入れている候補のまま一覧を閉じ、コマンドは実行しない。もう一度 `<CR>` を押すと実行する。何も選んでいない（打った語に戻した、`longest` で共通の先頭まで入れた）ときは実行する |
| ほかのキー | 入れている候補のまま一覧を閉じ、そのキーとして働く |

一覧を出していないとき（候補が 1 つで、入れて一覧を出さなかったときなど）の `<CR>` は、これまでどおり実行する。
ただし、ファイルを補うコマンド（`:e`、`:w`、`:wq`、`:x`、`:tab.new`、`:diffsplit` と、それらの別名）の引数が `/` で終わるとき（`:e src/`）の `<CR>` は、何もしない（Vim と違う）。
ディレクトリの候補を決めた後に `<CR>` を押しても、コマンドラインに残るので、続けて `<Tab>` で中を補える。
補完で入れたパスでも、打ったパスでも同じである。

補い方は設定の `commandLine.completeMode`（Vim の `'wildmode'`）で選ぶ。
本体の既定は Vim と同じ `full`（1 回目の `<Tab>` で最初の候補を入れて一覧を出し、続けて押すと次の候補を入れる）である。
同梱の `config.example.jsonc` は、オーナーの nvim と同じく、1 回目の `<Tab>` で候補の共通の先頭まで入れて何も選ばずに一覧を出し、2 回目から候補を順に入れる設定にしている。

```jsonc
{
  "commandLine": {
    // 1 回目の <Tab> で共通の先頭まで補って一覧を出し、2 回目から順に入れる（nvim の wildmode=longest:full,full）
    "completeMode": "longest:full,full",
    // ファイルの名前の大文字と小文字を区別しない（nvim の wildignorecase）
    "completeIgnoreCase": true,
  },
  // 一覧は 12 行まで（nvim の pumheight=12）
  "completionMenu": { "height": 12 },
}
```

`completeMode` は、コンマで区切った部分（4 つまで）を、`<Tab>` を打った回数で順に使う（最後の部分はその後も続けて使う）。
部分は、次の語をコロンで区切って並べる。

| 語 | 動作 |
|---|---|
| `full` | 次の候補を入れる。一覧を出す |
| `longest` | 候補の共通の先頭まで入れる。`full` が無ければ一覧を出さない（共通の先頭で語が伸びなかったときは、次の部分を使う） |
| `noselect` | 何も入れずに、何も選んでいない一覧を出す |

候補が 1 つだけなら、その候補を入れて一覧を出さない。
ディレクトリを補った後（`:e src/`）にもう一度 `<Tab>` を打つと、そのディレクトリの中を補う。

ファイルの候補は、名前の順に並べ、`.bak`、`~`、`.o`、`.h`、`.info`、`.swp`、`.obj` で終わるファイルを後ろへ回す（Vim の `'suffixes'` の既定）。
`.` で始まる名前は、語が `.` で始まるときだけ出す。
名前の空白、タブ文字、`|`、`$`、`\` と、先頭の `~` の前には `\` を付けて入れる（`:e my\ file.txt`、`:e note\$1.txt`）。
`:e`、`:w`、`:wq`、`:x`、`:tab.new`、`:diffsplit` は、`\` とこれらの文字の組を、その文字そのものとして読むので、補った候補はその名前のファイルを開く。
`:e ~/a` と `:e $HOME/a` の、先頭の `~` と `\` の付かない環境変数は、開くときに展開する（`:e \~` は作業ディレクトリの `~` という名前のファイルを開く）。値の無い環境変数と `~ユーザー名` は展開しない。
補った候補は `~` を残し、環境変数は展開したパスにする（Neovim と同じ）。
大きなディレクトリの候補を集めている間も、ほかのペインのエディタと画面は動く。そのペインで打ったキーは、集め終えて補った後に順に効くので、`<Tab>` のすぐ後に打った `<CR>` は、補った後の一覧で上の表のとおりに働く（候補を選んでいれば決めるだけで、候補が 1 つなら実行する）。`<C-c>` を打つと、補うのをやめる（それまでに打ったキーは捨てる）。
UTF-8 として正しくない名前のファイルは、候補に出さない。

マクロを記録している間に補うと、補った後の文字が記録に入る。
再生すると、`<Tab>` を打たずに同じコマンドラインになる（Vim は `<Tab>` を記録し、再生ではタブ文字が入る）。

### コマンドラインと検索の入力の履歴

<!-- help-words: command-line search-forward search-backward commandLine.history* -->

`:` のコマンドラインと `/`、`?` の検索の入力で、補完の一覧を出していないときに `<Up>` と `<Down>` を打つと、前に入力した行をたどる（Vim と同じ）。
履歴は、コマンドラインと検索で分かれている（`/` と `?` は同じ検索の履歴を使う）。

| キー | 動作 |
|---|---|
| `<Up>` | 打った行で始まる、1 つ古い履歴を入れる。無ければ何もしない（いちばん古い履歴に留まる） |
| `<Down>` | 打った行で始まる、1 つ新しい履歴を入れる。いちばん新しい履歴の次は、打った行に戻る |

`:ec<Up>` は、`ec` で始まる履歴だけをたどる（何も打たずに `<Up>` を打てば、すべての履歴をたどる）。
呼び出した行を直してから `<Up>` を打つと、直した後の行で始まる履歴を、今いる位置から古いほうへ探す（Vim と同じ）。
補完の一覧を出している間の `<Up>` と `<Down>` は、これまでどおり候補を選ぶ。
Vim の `<C-p>`、`<C-n>`（絞り込まずにたどる）、`q:`、`:history` は無い。

履歴に積むのは、`<CR>` と `<Esc>`（と `<C-c>`）で入力を終えた行である。実行しなかった行も積む（Vim と同じ）。
空の行は積まず、空白だけの行は積む。
同じ行をもう一度入力すると、古いほうを消して、いちばん新しい位置へ移す。
`/` で入力した行を `?` で呼び出すと、区切りの文字を書き換えて入れる（`/a?b` を `?` で呼び出すと `a\?b` になる。Vim と同じ。`\\` の後の区切りの文字の扱いだけは Vim と違う。[vim-differences.md](vim-differences.md)）。
`*` と `#` でパターンにした単語（`\bfoo\b`）も、検索の履歴に積む（Vim と同じ。Vim のパターンは `\<foo\>`）。
`:` の行は、利用者が打ったキーが 1 つでも入ったときだけ積み、キーマップの展開とマクロの再生のキーだけでできた行は積まない（Vim と同じ）。
検索の行は、マクロの再生とキーマップの展開から入った行も積む（Vim と Neovim と同じ）。

マクロに記録した `<Up>` は、再生した時点の履歴を引く。
履歴は、同じ server に繋いだすべての client で共有する（レジスターと同じ）。
残す件数の上限は、設定の `commandLine.historySize`（Vim の `'history'`。既定は `200`）で変える。

履歴は、エディタを終えた後も残る（Vim の viminfo と Neovim の shada と同じ）。
server を終えるときに状態の置き場の `state.json`（[アンドゥの履歴とカーソルの位置を残す](#アンドゥの履歴とカーソルの位置を残す)と同じ置き場）へ書き、次に起動したときに読む。
動いている間は書かず、ほかの server が残した履歴も読み直さない。
tmux の window ごとの server が別々に終えても、互いの履歴は消えず、次の起動では積んだ時刻の順に並ぶ。
ただし、残す件数は終える server の `commandLine.historySize` で切るので、`:set history=0` の server が終えると、ほかの server が残した履歴も消え、上限を下げた server が終えると、全体がその件数に切られる（Vim と Neovim と同じ）。
残さないときは、設定の `commandLine.historyPersist` を `false` にする（読みも書きもしない）。

### コマンドラインを画面の上に出す

設定の `commandLine.popup` を `true` にすると、`:` と `/` と `?` の入力を、画面の最後の行の代わりに、画面の上の中央の枠に出す（nvim の noice.nvim の `cmdline_popup` と `presets.command_palette` と同じ置き方）。
補完の候補の一覧は、入力の枠のすぐ下に、入力の枠と同じ幅で出す。
本体の既定は `false`（Vim と同じく最後の行に出す）で、同梱の `config.example.jsonc` は `true` にしている。

```jsonc
{
  "commandLine": { "popup": true },
  "symbols": {
    // 枠線（浮かべる窓と同じ記号）。書かなければ ASCII の枠線（+、-、|）で描く
    "popup.border": "╭─╮│╯─╰│",
  },
}
```

| 項目 | 出し方 |
|---|---|
| 入力の枠 | 枠の上の端を画面の上から 3 行目（タブの行を出していても同じ行）に置き、横は画面の中央に置く。入力の欄は 60 列で、入力が長くなれば画面の幅まで広げ、それでも収まらなければ先頭を隠す。入力の行の頭には、最後の行に出すときと同じく `:`、`/`、`?` を出す |
| 題 | 枠の上の枠線の中央に、入力の種類の記号（`commandLine.title.command`、`commandLine.title.searchForward`、`commandLine.title.searchBackward`。既定は `Cmdline`、`Search forward`、`Search backward`）を出す。色は、コマンドラインが `commandLine.popup.border`、検索が `commandLine.popup.border.search` で、枠線も同じ色で描く |
| 候補の一覧 | 入力の枠のすぐ下の枠に、15 行まで出す。`completionMenu.height` を書いていれば、その行の数までにする。画面が低ければ、ステータス行と最後の行の上にも重ねて、入る行の数だけ出す（noice.nvim と同じ）。選び方のキーは[コマンドラインの補完](#コマンドラインの補完)と同じ |
| 最後の行 | 入力の間は空ける。入力を終えた後のメッセージ（誤り、`:w` の結果、検索の一致の件数）は、今までどおり最後の行に出す |
| 狭い画面 | 最後の行の上に枠を置けないほど低い画面（タブの行を除いて 4 行より低い画面。入力の枠の 3 行と最後の行が要る）と、入力の欄が 2 列も取れないほど狭い画面では、最後の行に出す |

枠は、浮かべる窓、進み具合、スクロールバー、ステータス行の上に重ねて出す。
枠の上でマウスのボタンを押しても何もしない。
打つたびの検索の一致が、画面を送らずに見える行（画面の上から 3 行目から 5 行目。一覧を出していればその下も）にあると、一致は枠の下に隠れる（枠の行を避けて画面を送ることはしない。noice.nvim の nvim も送らない）。
画面の外の遠くの一致（200 行のファイルの 150 行目など）へ画面を送るときは、一致が画面の中ほどに出るので隠れない。

## 実行中に設定を変える

[設定の名前の一覧](#設定の名前の一覧)にある設定の項目は、実行中に Ex コマンドで変えたり読んだりできる。

| コマンド | 動作 |
|---|---|
| `:option.set 名前 値` | 項目の値を変える。真偽は `true` か `false`、整数は 10 進、文字列は名前の後の空白の後の行末まで（`\|` も値に含む。空も書ける）。値の末尾の空白は、型によらず除く |
| `:option.get 名前` | 今の値を `名前=値` の形でコマンドラインの行に出す（`filetype=go`） |
| `:option.toggle 名前` | 真偽の項目の値を反転する（`true` なら `false`、`false` なら `true`）。真偽でない項目は `E488` のエラーになる |

名前は一覧の正規の名前で書き、省略できない。
範囲がバッファごとの項目は、カーソルのあるバッファの値を変える、または読む。
知らない名前は `E518`、真偽の項目に `true` と `false` でない値を書くと `E474`、整数の項目に整数でない値を書くと `E521` のエラーになる。
範囲のある整数の項目（`lineNumber.minWidth`）に範囲の外の値を書くと、下限より小さければ `E487`、上限より大きければ `E474` のエラーになる。

`:set`（`:se`）は、Vim の `:set` の書き方の一部を受け付ける別名で、`:option.set`、`:option.get`、`:option.toggle` の呼び出しに変換して実行する。
名前は、一覧の「`:set` の名前」の列の Vim の名前で書く。

| 書き方 | 変換先 |
|---|---|
| `:set 名前` | 真偽の項目なら `:option.set 正規の名前 true`。それ以外の項目は今の値を出す（`:option.get 正規の名前`。Vim と同じ） |
| `:set no名前` | `:option.set 正規の名前 false`。真偽の項目だけに書ける |
| `:set 名前!` | `:option.toggle 正規の名前`。真偽の項目だけに書ける |
| `:set 名前=値` | `:option.set 正規の名前 値` |
| `:set 名前?` | `:option.get 正規の名前` |
| `:set 名前 名前 …` | 空白で区切った引数ごとに上のどれかへ変換し、左から順に実行する。途中の引数が誤りなら、そこで止まる（前の引数の設定は残る） |

`:set` は Vim の書き方をすべて受け付けるわけではない。
Vim の短い名前（`ft`）、`inv` の接頭辞、`+=`、`-=`、`^=`、`&`（既定値に戻す）は `E518`（知らない設定）、引数の無い `:set` は `E471`、`:setlocal` は `E492`（コマンドではない）になる（[vim-differences.md](vim-differences.md)）。
ただし字下げの 4 項目は、短い名前（`et`、`sw`、`ts`、`ai`）も受け付ける（`:set et sw=4 ts=4`）。
コメントの形も、短い名前（`cms`）を受け付ける。
カーソルの上下と左右の余白も、短い名前（`so`、`siso`）を受け付ける（`:set so=5 siso=8`）。
`:set` の値の中の `\` は、次の 1 文字をそのまま値に入れる（Vim と同じ）。
空白を含む値は `:set cms=//\ %s` と書き、`\` そのものは `\\` と書く。値の末尾の `\` は、そのまま値に残る（`:set cms=\` は `%s` を含まないので `E537`。Vim と同じ）。
ただし値の末尾の空白は `:option.set` と同じく除くので、`:set cms=%s\ ` は `%s` になる（Vim は `%s ` にする）。

例えば、空のバッファから Go のコードを書き始めるときに `:set filetype=go` を打つと、ステータス行の `filetype` の部品（[ステータス行の並び](#ステータス行の並び)）が `go` を出し、ファイルの種類を契機にする拡張機能（LSP、tree-sitter）が起動する。
`:option.set filetype go` も同じである。
ただし、LSP の拡張機能は名前の無いバッファを言語サーバーへ送らないので、診断、ホバーなどの言語サーバーの機能は、`:w ファイル` で名前を付けた後に使える（名前の無いバッファで `:hover` を打つと「このバッファには言語サーバーが無い」と出る）。
構文の色（tree-sitter）は、名前の無いバッファでも付く。

### 設定の名前の一覧

| 名前 | 型 | 範囲 | `:set` の名前 | 内容 |
|---|---|---|---|---|
| `filetype` | 文字列 | バッファごと | `filetype` | バッファのファイルの種類。初めの値は、開いたときに設定の `fileTypes` の対応表と 1 行目の `#!` から決まる（[ファイルの種類の判定](#ファイルの種類の判定)）。名前の無いバッファで決めた種類は、`:w ファイル` で名前を付けても残る。`:e` と `:e!` でファイルを開き直すと、開いたときの判定に戻る（外での変更の読み直しでは戻らない。Vim と同じ） |
| `lineNumber.show` | 真偽 | エディタ全体 | `number` | バッファの表示領域の左に行番号の列を出すか。既定は `false`（出さない。Vim と同じ）。列は印の列の右、本文の左に置き、色の名前は `linenr` である（[配色](#配色)） |
| `lineNumber.minWidth` | 整数 | エディタ全体 | `numberwidth` | 行番号の列の最小の列数（番号の右の空けた 1 列を含む）。既定は `4`、範囲は 1 から 20。列の幅は、この値と、バッファの最後の行の番号の桁数に 1 を足した数の大きい方になる（Vim の `'numberwidth'` と同じ） |
| `lineWrap.enabled` | 真偽 | エディタ全体 | `wrap` | 長い行を本文の幅で折り返して描くか（[長い行の折り返し](#長い行の折り返し)）。既定は `false`（折り返さずに横にスクロールする。Vim と Neovim の既定は折り返す）。同梱の `config.example.jsonc` は `true` にしている |
| `whitespace.show` | 真偽 | エディタ全体 | `list` | タブ文字、空白、ノーブレークスペース、行末を記号で描くか（[空白の記号](#空白の記号)）。既定は `false`（描かない。Vim と同じ）。記号は `symbols` の `whitespace.` で始まる名前で変える（[記号](#記号)）。同梱の `config.example.jsonc` は `true` にしている |
| `lineWrap.wordBreak` | 真偽 | エディタ全体 | `linebreak` | 折り返すときに、欧文の単語の切れ目と禁則で決めた位置で見た目の行を切るか（[単語の切れ目での折り返し](#単語の切れ目での折り返し)）。既定は `false`（文字の切れ目で切る。Vim と Neovim と同じ）。同梱の `config.example.jsonc` は `true` にしている |
| `scroll.margin` | 整数 | エディタ全体 | `scrolloff`、`so` | カーソルの行の上と下に残す余白の行数（[スクロール](#スクロール)）。行を折り返すときは見た目の行で数える。既定は `0`（Vim と Neovim と同じ）、範囲は 0 から 9999。表示領域の半分以上にすると、カーソルの行を常に中ほどに置く。同梱の `config.example.jsonc` は `5` にしている |
| `scroll.sideMargin` | 整数 | エディタ全体 | `sidescrolloff`、`siso` | 行を折り返さないときに、カーソルの左と右に残す余白の列数（[スクロール](#スクロール)）。行を折り返すときも、拡張機能が指定した折り返さない塊の行では使う。既定は `0`（Vim と Neovim と同じ）、範囲は 0 から 9999。同梱の `config.example.jsonc` は `8` にしている |
| `search.highlight` | 真偽 | エディタ全体 | `hlsearch` | 直前の検索のパターンに一致する範囲に色を付けるか（[検索の一致の色付け](#検索の一致の色付け)）。既定は `false`（付けない。Vim と同じ）。色の名前は `search` である（[配色](#配色)） |
| `search.ignoreCase` | 真偽 | エディタ全体 | `ignorecase`、`ic` | 検索のパターンの一致で、大文字と小文字を区別しないか（[検索の大文字と小文字の区別](#検索の大文字と小文字の区別)）。既定は `false`（区別する。Vim と同じ）。同梱の `config.example.jsonc` は `true` にしている |
| `search.smartCase` | 真偽 | エディタ全体 | `smartcase`、`scs` | `search.ignoreCase` が `true` のとき、パターンに大文字があれば区別するか（[検索の大文字と小文字の区別](#検索の大文字と小文字の区別)）。`search.ignoreCase` が `false` なら、この値は使わない。既定は `false`（Vim と同じ）。同梱の `config.example.jsonc` は `true` にしている |
| `search.incrementalTimeoutMs` | 整数 | エディタ全体 | 無し | `/` と `?` でパターンを打っている間の、打つたびの検索（[打つたびの検索](#打つたびの検索)）の時間の上限のミリ秒。超えたらその回は一致を出さない。既定は `500`（Vim の `'incsearch'` が約 0.5 秒で打ち切るのと同じ）、範囲は 1 から 10000。Vim にこの設定は無いので、`:set` では変えられず、`:option.set search.incrementalTimeoutMs 1000` で変える |
| `search.showCount` | 真偽 | エディタ全体 | 無し | 検索で動いたときに、メッセージの行の右に、一致が何件目かと件数（`[2/5]`）を出すか（[検索の一致の件数](#検索の一致の件数)）。既定は `false`（出さない。Vim と同じ）。同梱の `config.example.jsonc` は `true` にしている。Vim の `'shortmess'` の `S` に当たるが、`:set shortmess` の別名は無いので、`:option.set search.showCount true` か `:option.toggle search.showCount` で変える |
| `yank.highlightMs` | 整数 | エディタ全体 | 無し | `y` でヤンクした範囲に色を付けておくミリ秒（[ヤンクした範囲の色付け](#ヤンクした範囲の色付け)）。既定は `0`（付けない）、範囲は 0 から 10000。色の名前は `yank` である（[配色](#配色)）。Vim にこの設定は無いので、`:set` では変えられず、`:option.set yank.highlightMs 300` で変える |
| `surround.highlightMs` | 整数 | エディタ全体 | 無し | 囲みの操作（`sa`、`sd`、`sr`）が足した囲みと消した囲みを、色で示しておくミリ秒（[囲みを色で示す](#囲みを色で示す)）。既定は `200`（vim-sandwich と同じ）、`0` なら示さない。範囲は 0 から 10000。色の名前は `surround.add` と `surround.delete` である（[配色](#配色)）。Vim にこの設定は無いので、`:set` では変えられず、`:option.set surround.highlightMs 0` で変える |
| `preview.minWindowWidth` | 整数 | エディタ全体 | 無し | ファジーファインダーとファイラの項目のプレビュー（[項目のプレビュー](#項目のプレビュー)）を出す窓の幅の境目の列数。窓の幅がこの列数を超えるときだけ、右にプレビューを出す。既定は `100`（fzf-lua の `flip_columns` の既定と同じ）、範囲は 0 から 10000 |
| `preview.widthPercent` | 整数 | エディタ全体 | 無し | プレビューを出すときに、窓の幅のうちプレビューに使う百分率。既定は `60`（fzf-lua の `right:60%` と同じ）、範囲は 1 から 99 |
| `preview.windowWidthPercent` | 整数 | エディタ全体 | 無し | プレビューを出すときの、中央のポップアップの窓の幅の、画面の幅に対する百分率。既定は `90`、範囲は 10 から 100。tmux と herdr のポップアップに出すときも、この幅でポップアップを開く。分割したペインでは読まない（ペインの全体が窓である） |
| `icons.show` | 真偽 | エディタ全体 | 無し | ファジーファインダーとファイラの、ファイルとディレクトリの項目の前に、ファイルの種類のアイコンを付けるか（[アイコン](#アイコン)）。既定は `true`（付ける）。Nerd Font の入っていない環境では `false` にする。アイコンの表は `icons` のほかの項目で書き換える |
| `indent.useSpaces` | 真偽 | バッファごと | `expandtab`、`et` | 字下げをスペースで作るか（[字下げとタブの幅](#字下げとタブの幅)）。既定は `false`（タブ文字で作る。Vim と同じ）。インサートモードの `<Tab>` と `<BS>`、`>` と `<`、自動インデントの字下げの作り方が従う |
| `indent.width` | 整数 | バッファごと | `shiftwidth`、`sw` | 字下げの 1 段の幅。既定は `8`（Vim と同じ）、範囲は 0 から 9999。`0` なら `tab.width` の値を使う（Vim の `shiftwidth=0` と同じ） |
| `tab.width` | 整数 | バッファごと | `tabstop`、`ts` | タブ文字の表示幅。既定は `8`（Vim と同じ）、範囲は 1 から 9999（Vim と同じ）。描画、カーソルの列、`gj` と `gk`、字下げの幅の数え方が使う |
| `indent.auto` | 真偽 | バッファごと | `autoindent`、`ai` | 自動インデントを行うか。インサートモードの `<CR>`、`o`、`O`、行単位の `c`（`cc`、`S`）で、前の行の字下げを写す。既定は `false`（Vim と同じ） |
| `editorConfig.enabled` | 真偽 | エディタ全体 | 無し | 開いたファイルに当たる `.editorconfig` を読むか。既定は `true`（読む。Neovim と同じ）。変えた後に開いたバッファから効く |
| `undo.persist` | 真偽 | エディタ全体 | `undofile`、`udf` | ファイルのアンドゥの履歴を、保存するときに残し、次に開いたときに読み戻すか（[アンドゥの履歴とカーソルの位置を残す](#アンドゥの履歴とカーソルの位置を残す)）。既定は `false`（残さない。Vim と同じ）。同梱の `config.example.jsonc` は `true` にしている |
| `cursor.restore` | 真偽 | エディタ全体 | 無し | ファイルを閉じたときのカーソルの位置を残し、次に開いたときにその位置へ置くか（[アンドゥの履歴とカーソルの位置を残す](#アンドゥの履歴とカーソルの位置を残す)）。既定は `false`（戻さない）。同梱の `config.example.jsonc` は `true` にしている |
| `comment.string` | 文字列 | バッファごと | `commentstring`、`cms` | 行のコメントの形（[コメントの切り替え](#コメントの切り替え)）。`%s` の前がコメントの前に、後ろがコメントの後ろに付く（`// %s`、`/* %s */`）。既定は空（Neovim と同じ）で、ファイルの種類ごとの既定がある。空でなく `%s` を含まない値は `E537` のエラーになる |
| `cursorHold.delayMs` | 整数 | エディタ全体 | 無し | キーを打たずにこのミリ秒が経ったら、カーソルが止まったとする時間（Vim の `'updatetime'` の `CursorHold` の時間。[診断のポップアップ](#診断のポップアップ)）。既定は `4000`（Vim と同じ）、範囲は 0 から 60000。同梱の `config.example.jsonc` は `100` にしている。`:set updatetime` の別名は無いので、`:option.set cursorHold.delayMs 100` で変える |
| `diagnostic.popup` | 真偽 | エディタ全体 | 無し | カーソルが止まったときに、カーソルの行の診断をカーソルの近くのポップアップに出すか（[診断のポップアップ](#診断のポップアップ)）。既定は `false`（出さない。Vim と Neovim と同じ）。`true` なら、メッセージの行には診断の本文を出さない。同梱の `config.example.jsonc` は `true` にしている |
| `progress.show` | 真偽 | エディタ全体 | 無し | 拡張機能の進み具合を、画面の右下に重ねて出すか（[拡張機能の進み具合](#拡張機能の進み具合)）。既定は `true`（出す）。Vim と Neovim に対応する設定は無い |
| `progress.doneMs` | 整数 | エディタ全体 | 無し | 終わった進み具合を、終わった印を付けて出しておくミリ秒。既定は `3000`（fidget.nvim の `done_ttl` の既定と同じ）、範囲は 0 から 60000。`0` なら終わったらすぐに消す |
| `mouse.enabled` | 真偽 | エディタ全体 | 無し | マウスを使うか（[マウス](#マウス)）。既定は `false`（使わない。Vim と同じ）。同梱の `config.example.jsonc` は `true`（Neovim の `mouse=a` に当たる）にしている。Vim の `'mouse'` はモードの文字の並びなので、`:set mouse` の別名は無い。`:option.toggle mouse.enabled` で切り替える |
| `mouse.scrollLines` | 整数 | エディタ全体 | 無し | ホイールを 1 回回したときに送る行数（[マウス](#マウス)）。既定は `3`（Neovim の `'mousescroll'` の `ver:3`）、範囲は 0 から 9999。`0` なら送らない |
| `mouse.scrollColumns` | 整数 | エディタ全体 | 無し | 行を折り返さないときに、ホイールを 1 回傾けたときに横に送る列数（[マウス](#マウス)）。行を折り返すときは、拡張機能が指定した折り返さない塊を送る列数になる。既定は `6`（`'mousescroll'` の `hor:6`）、範囲は 0 から 9999。`0` なら送らない |
| `scrollbar.show` | 真偽 | エディタ全体 | 無し | 画面の右端の列に、スクロールバーと、診断と検索の一致の位置の印を出すか（[スクロールバー](#スクロールバー)）。既定は `false`（出さない。Vim と Neovim と同じ）。同梱の `config.example.jsonc` は `true` にしている |
| `scrollbar.currentOnly` | 真偽 | エディタ全体 | 無し | スクロールバーを、最後にキーを打った client の画面にだけ出すか。既定は `false`（どの client の画面にも出す。nvim-scrollview の `current_only` の既定と同じ）。同梱の `config.example.jsonc` は `true` にしている |
| `scrollbar.marks` | 文字列 | エディタ全体 | 無し | スクロールバーに出す印の種類を、コンマで区切って並べたもの。`diagnostic`（診断）と `search`（検索の一致）を書ける。知らない名前は読み飛ばし、空なら印を出さない。既定は `diagnostic,search` |
| `scrollbar.excludedFileTypes` | 文字列 | エディタ全体 | 無し | スクロールバーを出さないバッファのファイルの種類（`filetype` の値）を、コンマで区切って並べたもの。既定は空（どのファイルの種類にも出す） |
| `commandLine.completeMode` | 文字列 | エディタ全体 | `wildmode` | コマンドラインの `<Tab>` の補い方（[コマンドラインの補完](#コマンドラインの補完)）。Vim の `'wildmode'` と同じ書き方で、語は `full`、`longest`、`noselect`。既定は `full`（Vim と同じ）。同梱の `config.example.jsonc` は `longest:full,full` にしている |
| `commandLine.completeIgnoreCase` | 真偽 | エディタ全体 | `wildignorecase` | コマンドラインの補完で、ファイルとディレクトリの名前の大文字と小文字を区別しないか。既定は `false`（区別する。Vim と同じ）。同梱の `config.example.jsonc` は `true` にしている |
| `commandLine.popup` | 真偽 | エディタ全体 | 無し | `:` と `/` と `?` の入力を、画面の最後の行の代わりに、画面の上の中央の枠に出すか（[コマンドラインを画面の上に出す](#コマンドラインを画面の上に出す)）。既定は `false`（最後の行に出す。Vim と Neovim と同じ）。同梱の `config.example.jsonc` は `true` にしている |
| `commandLine.historySize` | 整数 | エディタ全体 | `history`、`hi` | `:` と `/` と `?` の入力の履歴に残す件数の上限（[コマンドラインと検索の入力の履歴](#コマンドラインと検索の入力の履歴)）。コマンドラインと検索の履歴のそれぞれに効く。既定は `200`（Vim に同梱の `defaults.vim` と同じ）、範囲は 0 から 10000。`0` なら残さない。上限を下げたら、溢れた分を古いほうから捨てる |
| `commandLine.historyPersist` | 真偽 | エディタ全体 | 無し | `:` と `/` と `?` の入力の履歴を、エディタを終えた後も残すか（[コマンドラインと検索の入力の履歴](#コマンドラインと検索の入力の履歴)）。既定は `true`（Vim と Neovim と同じく残す）。server を起動したときと終えるときに読む |
| `completionMenu.height` | 整数 | エディタ全体 | `pumheight` | 補完の候補の一覧に出す行の数の上限。既定は `0`（画面に収まるだけ出す。Vim と同じ）、範囲は 0 から 9999。同梱の `config.example.jsonc` は `12` にしている |
| `completion.enabled` | 真偽 | バッファごと | 無し | そのバッファでインサートモードの補完（[インサートモードの補完](#インサートモードの補完)）をするか。既定は `true`。`false` なら問い合わせず、`<C-@>` もいつものキーとして働く。ファイルの種類ごとに切るなら `fileTypeOptions` に書く。REPL の入力の行の補完には効かない |
| `completion.auto` | 真偽 | エディタ全体 | 無し | インサートモードで打つたびに補完の候補を問い合わせるか。既定は `true`。`false` なら、`<C-@>` で一覧を出した後だけ、打つたびに絞り込む（Neovim の `vim.lsp.completion.enable` の `autotrigger` に当たる） |
| `completion.documentation` | 真偽 | エディタ全体 | 無し | インサートモードの補完の一覧で候補を選んだら、その候補の説明を一覧の横の窓に自動で出すか（[インサートモードの補完](#インサートモードの補完)）。既定は `true`（blink.cmp の `completion.documentation.auto_show` に当たる）。`false` でも、一覧を出している間の `<C-@>` で出せる |
| `completion.documentationDelayMs` | 整数 | エディタ全体 | 無し | 候補を選んでから説明の窓を出すまでのミリ秒。既定は `200`、範囲は 0 から 10000（blink.cmp の `completion.documentation.auto_show_delay_ms` に当たる）。窓を出している間に選ぶ候補を替えたときは待たない |
| `completion.signature` | 真偽 | エディタ全体 | 無し | インサートモードで関数の引数を打っている間に、シグネチャの窓を出すか（[インサートモードの補完](#インサートモードの補完)）。既定は `true`（blink.cmp の `signature.enabled` をオーナーの設定と同じく真にしたもの）。`false` なら問い合わせず出さない |
| `intro.show` | 真偽 | エディタ全体 | 無し | 引数なしで起動したときに、画面の中央に起動の案内を出すか（[起動の案内](#起動の案内)）。既定は `true`（出す。Vim と Neovim と同じ）。Vim の `'shortmess'` の `I` に当たるが、`:set shortmess` の別名は無いので、設定ファイルに `"intro": { "show": false }` と書く。実行中に `false` にすると案内が消え、`true` に戻しても出ない |
| `quitAll.allClients` | 真偽 | エディタ全体 | 無し | `:qa`、`:wqa`、`:xa` の範囲を、同じ server に繋いだすべての client に広げるか（[タブとジャンプ](#タブとジャンプ)）。既定は `false`（打った client のタブだけ）。打つたびに読む |

設定ファイルには、`filetype` のほかの項目を、点で区切った名前を入れ子のキーにして書ける（名前が `a.b` の項目なら `"a": { "b": 値 }`）。
範囲がエディタ全体の項目はエディタの初めの値に、範囲がバッファごとの項目はバッファを開くときの初めの値になる。
`filetype` は、初めの値をバッファを開くときにファイルから判定して決めるので、設定ファイルには書けない（書くと誤りとして知らせる）。
範囲がバッファごとの項目は、[字下げとタブの幅](#字下げとタブの幅)の `fileTypeOptions` でファイルの種類ごとにも書ける。

### 行番号

<!-- help-words: lineNumber.* -->

行番号の列は、設定ファイルに次のように書くと、起動したときから出る。
同梱の `config.example.jsonc` もこの値にしている。

```jsonc
{
  "lineNumber": { "show": true, "minWidth": 5 },
}
```

実行中は `:set number`（出す）、`:set nonumber`（消す）、`:set number!`（切り替える）で変え、`:set numberwidth=5` で最小の列数を変える。
`:option.set lineNumber.show true` と `:option.set lineNumber.minWidth 5` も同じである。
変えた値は、次に画面を描くときから効く。

列の幅は、画面に見えている行ではなく、バッファの最後の行の番号で決まる。
このため、スクロールしても幅は変わらず、行数の桁が上がったとき（`minWidth` が `4` なら 999 行から 1000 行になったとき）に 1 列広がって本文の位置がずれる。
ずれを避けたいときは `minWidth` を大きくする（`5` なら 9999 行まで幅が変わらない）。

`minWidth` の範囲の外の値は誤りにして、値を変えない。
`:set numberwidth=0` のように 1 より小さい値は `E487`、21 以上の値は `E474` のエラーになる（Vim と同じ番号）。
整数に収まらない大きな値（`:set numberwidth=99999999999999999999`）も、正なら `E474`、負なら `E487` になる。
設定ファイルに範囲の外の値を書くと、起動後に位置と内容を知らせ、既定値の `4` を使う。

行番号を出すのはバッファの表示領域だけで、浮かべた窓（ホバーの説明、ファインダーなど）、出力の欄、拡張機能のペインには出さない。
見比べている間（[2 つのファイルを見比べる](#2-つのファイルを見比べる)）の詰め物の行と、最終行より後の `~` の行にも番号を出さない（詰め物の行の行番号の列は、Vim と同じく `linenr` の色の空白で埋める）。
長い行を折り返したとき（[長い行の折り返し](#長い行の折り返し)）の続きの見た目の行にも番号を出さない（同じく `linenr` の色の空白で埋める）。

### 長い行の折り返し

<!-- help-words: display-down display-up lineWrap.enabled -->

長い行を、本文の幅（印の列と行番号の列を除いた幅）で折り返して描ける（Vim の `'wrap'`）。
本体の既定は折り返さず、長い行は横にスクロールする（Vim と Neovim の既定は折り返す）。
設定ファイルに次のように書くと、起動したときから折り返す。
同梱の `config.example.jsonc` もこの値にしている。

```jsonc
{
  "lineWrap": { "enabled": true },
}
```

実行中は `:set wrap`（折り返す）、`:set nowrap`（折り返さない）、`:set wrap!`（切り替える）で変える。
`:option.set lineWrap.enabled true` と `:option.toggle lineWrap.enabled` も同じである。
変えた値は、次に画面を描くときから効く。

折り返す位置は、既定では文字の切れ目である（Vim の `'linebreak'` がオフのときと同じ）。
単語の切れ目で折り返すには、下の「単語の切れ目での折り返し」の `lineWrap.wordBreak` を使う。
見せ方は Neovim の既定に合わせてある。

- 全角の文字が見た目の行の最後の 1 列に入らなければ、その列に `>` を出し、文字を次の見た目の行へ送る
- タブは、見た目の行の右の端で分けて、残りを次の見た目の行に描く
- 続きの見た目の行の頭には、記号 `lineWrap.showBreak`（[記号](#記号)。既定は空）を付ける
- 行番号と印は、行の最初の見た目の行にだけ出す
- 画面の最後に収まりきらない行は、入るところまで描き、最後の行の右の端に `@@@` を出す
- 画面より高い行にカーソルがあるときは、カーソルの見た目の行が見えるように、行の途中から描き、画面の最初の行の左の端に `<<<` を出す
- 折り返している間は、横にスクロールしない

構文の色、検索の一致の色、ヤンクした範囲の色、選択の色、診断の下線は、見た目の行をまたいでも続けて付く。
ファジーファインダーとファイラの項目のプレビュー（[項目のプレビュー](#項目のプレビュー)）の中身も、同じ設定で折り返す。
[ACP の返答のペイン](#acp-のエージェント)とデバッグの [`REPL`](#デバッグの情報のペイン) の出力も、同じ設定で折り返す。
この 2 つの出力では、ホイールと `<C-e>`、`<C-y>`、`<C-d>` などのキーが見た目の行の単位で送るので、画面より長い返答も途中を飛ばさずに読める。
上へ動かして読んでいる間は、続きが届いても見ている所は動かない。
一番新しい所へ戻るには、入力の行にいるまま一番下までホイールで送るか、`<C-w>w` で移った出力で `G` を打つ。`G` は、最後の行の先頭でなく行末へ移る。
出力の最後の行が窓に収まるときは、`j` や検索で最後の行へ来ても、行の全体が見える所まで送られ、また続きを追う。
ホバーとヘルプのポップアップと、拡張機能が画面の中央に出したテキスト（デバッグの[値の全文](#値の全文)など）は、設定に依らず窓の幅で折り返す。

見た目の行で上下に動くキーは次のとおりである（Vim の `gj` と `gk`）。

| キー | 操作の ID | 動き |
|---|---|---|
| `gj` | `display-down` | 見た目の行で 1 行下へ。回数があれば、その数の見た目の行だけ下へ |
| `gk` | `display-up` | 見た目の行で 1 行上へ。回数があれば、その数の見た目の行だけ上へ |

`gj` と `gk` は、見た目の行の左の端から同じ列の文字へ動き、その列に文字が無ければ見た目の行の最後の文字へ動く。
`$` の後は、見た目の行の右の端の文字へ動く。
オペレーターの後（`dgj`）では、文字単位の範囲になる（`$` の後は最後の文字を含む）。
折り返さないときは、`j` と `k` と同じに動く（オペレーターの後は行単位）。
`j` と `k` は、折り返していても実際の 1 行ずつ動き、`$`、`0`、`^` は実際の行の端へ動く（Vim と同じ）。
`j` と `k` を見た目の行で動かすには、`keymap` に `"normal": { "j": { "action": "display-down" }, "k": { "action": "display-up" } }` と書く（ビジュアルモードでも使うなら `visual` にも書く）。
スクロールのキー（[スクロール](#スクロール)）は、折り返した行の高さ（見た目の行の数）を数えて動く。

#### 単語の切れ目での折り返し

`lineWrap.wordBreak` を `true` にすると、折り返すときに、欧文の単語の切れ目と禁則で決めた位置で見た目の行を切る（Vim の `'linebreak'`）。
本体の既定は `false`（文字の切れ目で切る。Vim と同じ）で、同梱の `config.example.jsonc` は `true` にしている。
実行中は `:set linebreak`、`:set nolinebreak`、`:set linebreak!` で変える。
`lineWrap.enabled` が `false`（折り返さない）なら効かない。

```jsonc
{
  "lineWrap": { "enabled": true, "wordBreak": true },
}
```

- 空白とタブ文字の後、Vim の `'breakat'` の既定の記号（`!@*-+;:,./?`）の後で切れる。`foo-bar` は `-` の後、URL は `/` や `.` の後で切れる
- 欧文の単語の途中と、空白の前では切らない。語の後ろの空白が見た目の行に収まらなければ、語と一緒に次の見た目の行へ送る
- 和文は文字ごとに切れ、和文と欧文の境目でも切れる（Vim と Neovim は和文を空白まで 1 語にする）
- 禁則: 行頭に置かない文字（`、。，．,.!?！？）)」』】］〕〉》:;：；・ー` 小書きの仮名、`々…‥` など）を見た目の行の頭に、行末に置かない文字（`（(「『【［〔〈《` など）を見た目の行の末に置かない。収まらなければ前の文字ごと次の見た目の行へ送る
- 次の見た目の行にも収まらない長い語（URL など）は、送らずに今の位置から文字の切れ目で切る
- 送った後に見た目の行の後ろに空いた列は、その見た目の行の最後の文字の一部として数える。`gj` と `gk` で望みの列が空いた列に掛かるときと、マウスで空いた列を押したときは、その見た目の行の最後の文字へ移る（`gj` と `gk` は Neovim と同じ）
- markdown の描画で隠した文字は数えず、アイコンなどの仮想テキストは文字として数える

### 空白の記号

タブ文字、空白、ノーブレークスペース（U+00A0 と U+202F）、行末を、記号で描ける（Vim の `'list'` と `'listchars'`）。
本体の既定は描かない（Vim と同じ）。
設定ファイルに次のように書くと、起動したときから描く。
同梱の `config.example.jsonc` もこの値にしている。

```jsonc
{
  "whitespace": { "show": true },
  "symbols": {
    "whitespace.tab": "→ ",
    "whitespace.lead": "·",
    "whitespace.trail": "·",
    "whitespace.eol": "↲",
    "whitespace.nbsp": "",
  },
}
```

実行中は `:set list`（描く）、`:set nolist`（描かない）、`:set list!`（切り替える）で変える。
`:option.set whitespace.show true` と `:option.toggle whitespace.show` も同じである。
変えた値は、次に画面を描くときから効く。

記号は `symbols` の 6 つの名前で変える（[記号](#記号)）。
書かなかった名前は既定の記号（Neovim の `'listchars'` の既定の `tab:> ,trail:-,nbsp:+` と同じ）のままである。
Vim の `:set listchars=...` と違い、書かなかった項目は無くならないので、描きたくない項目には空の文字列を書く（上の例の `whitespace.nbsp`）。

| 名前 | Vim の `'listchars'` | 描くもの |
|---|---|---|
| `whitespace.tab` | `tab` | タブ文字。2 文字（`→ `）なら、最初の列に 1 文字目、残りの列に 2 文字目を描く。3 文字（`<->`）なら、最後の列に 3 文字目、最初の列に 1 文字目、間に 2 文字目を描く。空ならタブ文字を `^I` で描き、タブ文字の幅を 2 列として数える（Vim と同じ） |
| `whitespace.lead` | `lead` | 行頭の空白（行の先頭から続く空白とタブ文字の中の空白）。空なら `whitespace.space` を使う |
| `whitespace.trail` | `trail` | 行末の空白（空白でもタブ文字でもない最後の文字より後ろの空白）。空なら `whitespace.space` を使う。空白とタブ文字だけの行の空白は、行末の空白として描く |
| `whitespace.space` | `space` | ほかの空白 |
| `whitespace.nbsp` | `nbsp` | ノーブレークスペース |
| `whitespace.eol` | `eol` | 行末（行の最後の文字の右の 1 列）。空の行にも描く |

どの記号も、表示幅が 1 の文字で書く（Vim と同じ）。
`·`、`→`、`↲` のような、Unicode で幅が曖昧と定められた文字は、本体は 1 列と数える（[記号](#記号)の注意と同じ）。
端末がそれらの文字を 2 列で描く設定だと、列がずれる。

記号を描いている間は、次のように動く（Vim と同じ）。

- ノーマルモードでも、タブ文字の上のカーソルはタブの最初の列に出る（描かないときは最後の列に出る）。`j` と `k` で動くときの列と、ルーラーの列もその列になる
- 長い行を折り返すとき（[長い行の折り返し](#長い行の折り返し)）は、行末の記号も 1 列として数える。ちょうど本文の幅で終わる行は、行末の記号を次の見た目の行に描き、その行を使う
- 折り返さずに横にスクロールしたときは、画面の左の端より短い行（空の行を含む）の行末の記号を、画面の左の端に描く

色の名前は、行末の記号が `nontext`、ほかの記号が `whitespace`、`^I` が `specialkey` である（[配色](#配色)）。
コメントや文字列の中の記号も、構文の色でなく記号の色で描く（Vim と Neovim と同じ）。
診断の下線、検索の一致、選択の色は、記号の上に重ねて付く。
検索の一致の文字の色は記号の色より上に出る（Vim と同じ。Neovim は記号の色を出す。[vim-differences.md](vim-differences.md)）。
記号を描くのはバッファの表示領域だけで、浮かべた窓（ホバーの説明、ファインダー、プレビュー）と出力の欄には描かない。

### 折りたたみ

<!-- help-words: fold-* -->

関数やクラスのような複数行のまとまりを、1 行に折りたためる。
折りたためるのは、tree-sitter のパーサがある言語（同梱の Go、JSON、JSONC と、[足した言語](#パーサを足す)）で、単位は `an` で選ぶ構文のまとまりと同じである（[構文のまとまりを折りたたむ](#構文のまとまりを折りたたむ)）。
範囲は拡張機能が本体に渡す（拡張機能 API の `fold/set`）ので、範囲を渡す拡張機能が無いバッファでは、次のキーは誤り（`E490`）になる。
ファイルを開いた直後は、すべて開いている。

閉じた範囲は、最初の行、隠した行の数、最後の行の閉じの部分をつないだ 1 行になる。

```text
func Load(path string) error { ⋯ 23 行 }
```

最後の行をつなぐのは、閉じの記号（`}`、`)`、`]`、`</`）か予約語（`end`、`fi`、`done` など）で始まり、字下げが最初の行より深くないときだけである。
Python の関数のように閉じの行が無ければ、`def load(path): ⋯ 23 行` になる。
長い行を折り返す設定でも、閉じた行は折り返さず、画面の右の端で切る。

[行番号](#行番号)を出していれば、閉じた行の番号の右に印 `▸` が付く。
最初の行が長くて `⋯ 23 行` が画面に収まらないときも、この印で閉じていると分かる。
開いている範囲の行には、印を付けない。

```text
 14 // Load は設定を読む。
 15▸func Load(path string) (*Conf, error) { ⋯ 10 行 }
 26
```

[マウス](#マウス)を使っていれば、印を左のクリックで押すと、範囲が 1 段開く（中の範囲は閉じたまま）。
カーソルは動かず、ビジュアルモードの選択とインサートモードの入力も続く。
押したまま動かしても何も選ばず、続けて押しても（ダブルクリックなど）2 回目からは何もしない。
印でない所（番号の数字や、ほかの行の同じ列）を押すと、今までどおりその行へ移る。

印の文字は `symbols` の `fold.mark` で変えられる（[記号](#記号)）。書けるのは、空か、表示幅が 1 の文字を 1 つで、空なら印を出さない。
印の色は `colors` の `fold.mark` で（[配色](#配色)）、書かなければ `fold` の今の色を引き継ぐ。

```jsonc
{
  "symbols": { "fold.mark": "+" },
  "colors": { "fold.mark": { "fg": "#84a0c6" } },
}
```

| キー | 操作の ID | 動き |
|---|---|---|
| `za` | `fold-toggle` | 閉じた行の上なら `zo`、そうでなければ `zc` と同じ |
| `zc` | `fold-close` | カーソルの行を含む範囲のうち、開いている最も内側のものを閉じる。閉じた行の上では、その 1 つ外を閉じる。回数を付けると、その段の数だけ閉じる |
| `zo` | `fold-open` | 閉じた行の範囲を開く。中の範囲は閉じたままにする。回数を付けると、その段の数だけ開く |
| `zC` | `fold-close-recursive` | カーソルの行を含む範囲をすべて閉じる |
| `zO` | `fold-open-recursive` | 閉じた行の範囲を、中の範囲も含めてすべて開く |
| `zM` | `fold-close-all` | バッファの範囲をすべて閉じる。続けて `zo` でクラスを開くと、中のメソッドは閉じたままである |
| `zR` | `fold-open-all` | バッファの範囲をすべて開く |

どのキーもノーマルモードとビジュアルモードで使える。
ビジュアルモードの `zc`、`zo`、`zC`、`zO` は、選んだ行のすべてに働き、ノーマルモードへ戻る。

閉じた行の上では、`j`、`k`、`gj`、`gk` とスクロールのキーは、閉じた範囲を 1 行として動く。回数も、見えている行で数える。
`5G` と `:5` は、隠した行も数えたファイルの行の番号のままで、隠した行なら閉じた行へ移る。

次の移動は、着いた行が見えるまで範囲を開く。

- 検索（`/`、`n` など）、`%`、`<C-o>` と `<C-i>`、アンドゥとリドゥ
- 横の移動（`h`、`l`、`0`、`$`、`f`、`w`、`b` など）と、段落の移動（`{` と `}`）
- 定義への移動、診断への移動、スクロールバーの印のクリック
- インサートモード（`i`、`a` など）

閉じた行の上の編集は、行単位の操作と文字単位の操作で対象が違う。

| 操作 | 対象 |
|---|---|
| `dd`、`yy`、`cc`、`>`、`gcc`、`dj`、`V` で選んだ後の操作 | 隠した行を含む、閉じた範囲の全体。`2dd` は、閉じた範囲とその下の見えている 1 行 |
| `:d`、`:s/a/b/` など、行の範囲を取る Ex コマンド | 閉じた範囲の全体 |
| `o`、行単位の `p` | 閉じた範囲の下に足す（`O` と `P` は上） |
| `x`、`D`、`dw`、`r`、`~`、`<C-a>`、`<C-x>`、`v` で選んだ後の操作 | 範囲を開き、カーソルの文字から働く |
| `V` で選んだ後の `<C-a>`、`<C-x>`、`g<C-a>`、`g<C-x>` | 閉じた範囲の全体。隠した行を変えるときは、範囲を開く |

閉じた関数を `yy` でヤンクして `p` で貼ると、隠した行も一緒に貼られる。
Vim は `x` と `dw` でも関数の全体を消すので、ここは Vim と違う（[Vim との違い](vim-differences.md)）。

編集すると、範囲と開閉の状態は編集に合わせて動く。
見比べ（[2 つのファイルを見比べる](#2-つのファイルを見比べる)）の間と、ポップアップとプレビューの中では、すべて開いているものとして見せる。
開閉の状態は、ファイルを閉じると残らない。
隠した行の数の色は `fold`（[配色](#配色)）で、キーは設定の `keymap` に操作の ID を書いて変えられる（[操作の ID](#操作の-id)）。

### スクロール

<!-- help-words: page-down page-up half-page-down half-page-up scroll-* scroll.* -->

Vim のスクロールのキーは、次のとおりである。
どれもノーマルモードとビジュアルモードで使え、オペレーターの後では誤りになる（`d<C-d>` は何も消さない）。
動きは Neovim の既定に合わせてあり、カーソルの列は、`j` と `k` と同じく望みの列で決まる（Neovim の既定の `'nostartofline'`）。

| キー | 操作の ID | 動き |
|---|---|---|
| `<C-e>` / `<C-y>` | `scroll-line-down` / `scroll-line-up` | 表示領域を 1 行（回数があればその行数）下 / 上へ送る。カーソルは、画面から出るときだけ画面の端の行へ動く。バッファの端では何もしない（誤りにしない） |
| `<C-d>` / `<C-u>` | `half-page-down` / `half-page-up` | 表示領域とカーソルを、半画面（Vim の `'scroll'`）だけ下 / 上へ送る。回数を付けると、送る行数をその回数にし、端末の大きさが変わるまで、回数の無い `<C-d>` と `<C-u>` もその行数で送る（Vim と同じ）。下へは、最後の行の後に `~` の行が出るほどは送らない。バッファの端で何も動かなければ誤りになる |
| `<C-f>` か `<PageDown>` / `<C-b>` か `<PageUp>` | `page-down` / `page-up` | 1 画面（回数があればその画面数）下 / 上へ送る。前の画面の 2 行を重ねて残す。カーソルは、下へなら画面の最初の行、上へなら最後の行へ移る |
| `zt` / `zz` / `zb` | `scroll-cursor-top` / `scroll-cursor-center` / `scroll-cursor-bottom` | カーソルの行を、画面の上の端 / 中ほど / 下の端に置く。回数を付けると、カーソルをその行へ移してから置く（移る前の位置はジャンプリストに残る） |
| `z<CR>` / `z.` / `z-` | `scroll-cursor-top-first-nonblank` / `scroll-cursor-center-first-nonblank` / `scroll-cursor-bottom-first-nonblank` | `zt` / `zz` / `zb` と同じに置き、カーソルを行の最初の空白でない文字へ移す |

行を折り返すとき（[長い行の折り返し](#長い行の折り返し)）は、`<C-d>`、`<C-u>`、`<C-f>`、`<C-b>` が送る量を見た目の行で数え、`<C-d>` と `<C-u>` はカーソルも見た目の行で動かす（`gj` と `gk` と同じ）。
`<C-e>` と `<C-y>` は、折り返していても実際の行で送る（Neovim の既定の `'nosmoothscroll'` と同じ）。
フォーカスを入れたポップアップ（[ポップアップ](#ポップアップ)）と、フォーカスを移したプレビュー（[項目のプレビュー](#項目のプレビュー)）の中でも、同じキーで同じに動く。
キーは、設定の `keymap` に操作の ID を書いて変えられる（[操作の ID](#操作の-id)）。

カーソルの上下に余白を残してスクロールさせるには、`scroll.margin`（Vim の `'scrolloff'`）に行数を書く。
行を折り返さないときに、カーソルの左右に余白を残して横にスクロールさせるには、`scroll.sideMargin`（Vim の `'sidescrolloff'`）に列数を書く。
本体の既定はどちらも `0` で、余白を残さない（Vim と Neovim と同じ）。
同梱の `config.example.jsonc` は次の値にしている。

```jsonc
{
  "scroll": { "margin": 5, "sideMargin": 8 },
}
```

実行中は `:set scrolloff=5`（`:set so=5`）と `:set sidescrolloff=8`（`:set siso=8`）で変える。
`:option.set scroll.margin 5` も同じである。
変えた値は、次に画面を描くときから効く。

余白は、カーソルをどのキーで動かしたとき（`j`、`k`、`/` と `n`、`G`、`<C-o>`、`gj`、スクロールのキー）も同じに効く。
バッファの先頭と末尾の近くでは、残せる分だけ残す。
行を折り返すときは、見た目の行で数える。
表示領域の半分以上の値（`999` など）を書くと、カーソルの行を常に画面の中ほどに置く（Vim と同じ）。
横の余白は、カーソルが余白から出たら、カーソルを画面の幅の半分の位置まで送る（Vim の既定の `'sidescroll'` が `0` のときと同じ。Neovim の既定の `1` と違い、1 列ずつは送らない）。

### マウス

<!-- help-words: mouse.* -->

マウスを使うには、設定に `mouse.enabled` を書く（本体の既定は Vim と同じく使わない）。
同梱の `config.example.jsonc` は使う設定にしている（オーナーの nvim の `mouse=a` に当たる）。

```jsonc
{
  "mouse": { "enabled": true },
}
```

実行中は `:option.toggle mouse.enabled` か `:option.set mouse.enabled true` で切り替え、次に画面を描くときから効く。
使っている間は、端末がマウスの出来事をエディタへ送るので、端末の側でテキストを選んでコピーするには、端末ごとの決まりの操作を使う（xterm の既定では、Shift を押しながら操作すると、出来事をエディタへ送らずに端末が扱う）。
`:!` でコマンドを動かしている間と、エディタを終えた後は、端末にマウスの出来事を送らせない。

動きは Neovim の `mouse=a` に合わせてある。どれもノーマルモード、ビジュアルモード、インサートモードで使える。

| 操作 | キー | 操作の ID | 動き |
|---|---|---|---|
| 左のクリック | `<LeftMouse>` | `mouse.click` | その位置へカーソルを移す。行末より右は最後の文字（インサートモードでは行末）、行番号の列は行の先頭、最後の行より下の `~` の行は最後の行にする。ビジュアルモードでは選択を終えてから移る。インサートモードではインサートモードのまま移る。タブの行のタブの見出しなら、そのタブへ移る |
| 左のドラッグ | `<LeftDrag>`、`<LeftRelease>` | `mouse.drag`、`mouse.release` | 押した位置から離した位置までを、文字単位のビジュアルモードで選ぶ。行末より右へ動かすと改行まで選ぶ。ステータス行やタブの行まで動かすと、その分だけ画面を送る。インサートモードでは、インサートモードを抜けてから選ぶ |
| ダブルクリック | `<2-LeftMouse>` | `mouse.select-word` | その位置の単語を選ぶ（`viw` と同じ範囲） |
| トリプルクリック | `<3-LeftMouse>` | `mouse.select-line` | その位置の行を行単位で選ぶ（`V` と同じ） |
| ホイール | `<ScrollWheelDown>`、`<ScrollWheelUp>` | `mouse.scroll-down`、`mouse.scroll-up` | 画面を `mouse.scrollLines`（既定は 3）行だけ送る。カーソルは、`<C-e>` と `<C-y>` と同じく、画面から出るときだけ動く |
| 横のホイール | `<ScrollWheelRight>`、`<ScrollWheelLeft>` | `mouse.scroll-right`、`mouse.scroll-left` | 行を折り返さないとき、画面を `mouse.scrollColumns`（既定は 6）列だけ横に送る。行を折り返すときは、拡張機能が指定した折り返さない塊（[行の塊を折り返さずに描く](#行の塊を折り返さずに描く)）の行の上でだけ、その塊を送る |

続けて押したとみなすのは、同じ位置を 0.5 秒より短い間に押したときである（Neovim の既定の `'mousetime'` と同じ）。
4 回目のクリックは 1 回目と同じに働く（Neovim の矩形の選択は本体に無い）。
ホイールは、ステータス行とコマンドラインの行の上で回しても画面を送る（Neovim と同じ）。
フォーカスを入れたポップアップ（ヘルプ、キーの一覧など）の中も、同じクリックとホイールで動かせる。
ファイラのペインとポップアップ（[ファイラ](#ファイラ)）でも、クリックした項目へカーソルが移る。項目を開くのは、今までどおり `<CR>` や `l` で行う。
出力と入力の行を組にした画面（デバッグの [`REPL`](#デバッグの情報のペイン) など）では、入力の行で打っている途中でも、ホイールで上の出力を送れる。打ちかけの中身、カーソル、モードは変わらない。最後の行が見えなくなるまで上へ送ると、新しい出力が届いても見ている行は動かず、最後の行が見えるまで下へ戻すと、また末尾に追従する。下へは、最後の行が出力の一番下に見える位置で止まる。
出力を押すと出力へ、入力の行を押すと入力の行へ移る（`<C-w>w` と同じ）。インサートモードの入力の行から出力へ移ると、インサートモードは終わる。
右端のスクロールバー（[スクロールバー](#スクロールバー)）を出しているときは、同じ左のクリックとドラッグで、つまみを動かし、印を押してその行へ移れる。

マウスの出来事は、ほかのキーと同じく設定の `keymap` で割り当てを変えられる（[操作の ID](#操作の-id)）。
既定で割り当てていない右と中のボタン（`<RightMouse>`、`<MiddleMouse>` など）と、修飾キーを付けた出来事（`<S-LeftMouse>`、`<C-ScrollWheelUp>` など）も割り当てられる。

```jsonc
{
  "keymap": {
    "normal": {
      // 右のクリックでもカーソルを移す
      "<RightMouse>": { "action": "mouse.click" },
      // ホイールを 1 回回すと 1 行だけ動く
      "<ScrollWheelDown>": "<C-e>",
      "<ScrollWheelUp>": "<C-y>",
    },
  },
}
```

### スクロールバー

<!-- help-words: scrollbar.* -->

画面の右端の 1 列に、今見ている範囲の位置と大きさを表すつまみと、診断と検索の一致の位置の印を出せる（Neovim の nvim-scrollview に当たる）。
本体の既定は Vim と Neovim と同じく出さない。
同梱の `config.example.jsonc` は次の値にしている。

```jsonc
{
  "scrollbar": { "show": true, "currentOnly": true },
}
```

- 出すのは、ファイルが画面に収まらない（スクロールできる）ときだけである。出す場所は、編集の画面のバッファの表示領域だけで、ポップアップ（ヘルプ、キーの一覧、ホバーなど）、プレビュー、出力の欄、ファイラとファインダーのポップアップとペインには出さない。nvim-scrollview の `excluded_filetypes` に書くことの多い窓（ファイラ、ヘルプ）は、本体ではどれもこの「出さない場所」に当たる
- つまみと印は、本文の最後の列の上に重ねて描く。本文の幅は変わらない。つまみのセルは下の文字を残して `scrollbar` の色を重ねる。nvim-scrollview の `winblend` の透かしは端末のセルでは出せないので、代わりに下の文字を残す。本体の既定は反転なので、端末の背景の明暗を問わずに読める。主張を抑えたいときは、`colors` の `scrollbar` に背景の色だけを書く（同梱の iceberg は暗い背景向けの背景の色にしてある）。印のセルは下の文字を印の記号に替える
- 位置は、見た目の行でなく本文の行で数える。長い行を折り返していても、1 行は 1 行として数える
- 印は、診断の範囲の始まりの行と、検索の一致のある行に出す。同じセルに重なったら、誤り、警告、検索の一致、情報、ヒントの順に優先して 1 つだけ出す。記号は `symbols` の `scrollbar.` で始まる名前で、色は `colors` の同じ名前で変える（[配色](#配色)、[記号](#記号)）
- 検索の一致の印は、一致に色を付けている間（`search.highlight` が `true` で、`:nohlsearch` で消していない間。[検索の一致の色付け](#検索の一致の色付け)）だけ出す。一致のある行は、画面を描くのと別に集め、集め終えたら印を出す。バッファの全体から集めるのに 2 秒を超えたら、そのパターンでは印を出さない（パターンを替えるか、バッファを編集すると集め直す）
- `scrollbar.currentOnly` を `true` にすると、同じ window に複数の client を開いたとき（[同じ window の複数の client](#同じ-window-の複数の-client)）に、最後にキーを打った client の画面にだけ出す。本体がフォーカスを別のペインへ移したとき（別のペインのタブのファイルを `:e` で開いたとき）は、移した先の client の画面へバーも移る。端末多重化ソフトの操作でペインを移っただけ（キーを打っていない）では移らない
- `scrollbar.excludedFileTypes` に書いたファイルの種類のバッファには出さない
- マウスを使うとき（[マウス](#マウス)）は、nvim-scrollview と同じくつまみと印を操作できる。同じ列でも、つまみも印も描いていないセルは本文で、押すとその行の最後の文字へカーソルが移る（nvim-scrollview と同じ）。ホイールは、本文の上と同じく画面を送る
  - つまみを左のボタンで押して上下にドラッグすると、画面を送る。つまみの中の押した位置を保って動き、つまみを一番上まで動かすとファイルの先頭、一番下まで動かすとファイルの最後の行が画面の一番上に来る。カーソルは、押したときと同じ画面の中の位置に置く（`scroll.margin` の余白の中になるときは、余白の外の行に置く）。ジャンプリストには入らない。押して離しただけと、押したまま横へ動かしただけ（つまみの行が変わらない）では何も動かない。ドラッグの途中でキーを打つと、ドラッグはそこで終わる（キーはそのまま働く）
  - 印を左のボタンで押すと、その印の行へ移る。1 つのセルに同じ種類の印の行が複数あるときは、カーソルより後の行へ順に移り、最後の行の次は最初の行に戻る。移る前の位置はジャンプリストに入るので、`<C-o>` で戻れる。移った先の列は、`G` と同じく行の最初の空白でない文字である
  - つまみの上に重なった印は、押してつまみを動かさずに離すと、その印の行へ移る。押したまま動かすと、つまみを動かす
  - ビジュアルモードでは選択を終えてから動き、インサートモードではインサートモードのまま動く。印の上をすばやく続けて押しても、1 回ずつのクリックとして順に移る
  - 操作は左のクリックとドラッグの操作の ID（`mouse.click`、`mouse.drag`、`mouse.release`）の中にある。ほかのボタンでつまみと印を操作したいときは、`keymap` でそのボタンにこれらの ID を割り当てる（nvim-scrollview の `scrollview_mouse_primary` に当たる）

実行中は `:option.toggle scrollbar.show` で出し入れできる。
出す印は `:option.set scrollbar.marks search` のように変える。

### 検索の大文字と小文字の区別

<!-- help-words: search.ignoreCase search.smartCase -->

検索のパターンの一致で、大文字と小文字を区別しないようにできる（Vim の `'ignorecase'` と `'smartcase'`）。
設定ファイルに次のように書くと、小文字だけのパターンは区別せず、大文字を含むパターンは区別する。
同梱の `config.example.jsonc` もこの値にしている。本体の既定は Vim と同じく、常に区別する。

```jsonc
{
  "search": { "ignoreCase": true, "smartCase": true },
}
```

| `search.ignoreCase` | `search.smartCase` | 一致の決め方 |
|---|---|---|
| `false` | どちらでも | 区別する |
| `true` | `false` | 区別しない |
| `true` | `true` | パターンに大文字があれば区別し、無ければ区別しない（`/foo` は `Foo` にも一致し、`/Foo` は `Foo` だけに一致する） |

実行中は `:set ignorecase smartcase`（短い名前では `:set ic scs`）で付け、`:set noignorecase` で外す。
変えた値は、直前のパターンの `n` にも使い、色とスクロールバーの印は次に画面を描くときから変わる。

この設定は、パターンを使うすべての操作と表示に当てる。
`/`、`?`、`n`、`N`、`:s`、`:g`、`:v`、`:/foo/` のようなパターンの範囲、[打つたびの検索](#打つたびの検索)、[一致の色](#検索の一致の色付け)、[一致の件数](#検索の一致の件数)、スクロールバーの検索の印が、同じ一致を指す。
打っている間は、大文字を打ち足した時点（`/fo` から `/foO`）で一致が狭まる。

1 つのパターンだけ設定と変えるには、パターンの先頭に次のように書く（Vim の `\c` と `\C` は使えない）。

- `/(?-i)foo` は、設定によらず区別する
- `/(?i)Foo` は、設定によらず区別しない

`:s` では、フラグの `i`（区別しない）と `I`（区別する）でも変えられる（`:%s/foo/bar/gI`）。
フラグはその `:s` だけで使い、続く `n` と `:s//x/` には残らない。

`search.smartCase` は、パターンの大文字を次のように数える。

- 文字として書いた大文字を数える。`[A-Z]` の中と、`\Q` と `\E` の間と、`É` のような ASCII でない大文字も数える
- 正規表現の記法の中の大文字は数えない（`\S`、`\B`、`\x4A`、`\pL`、`\p{Greek}`、`(?P<Name>…)` の名前など）
- 大文字だけに一致する書き方（`[[:upper:]]`、`\p{Lu}` と、その否定の `\P{Lu}` など）があれば、大文字があるものとして区別する

`*` と `#` が決めたパターンは、Vim と同じく `search.smartCase` を見ない。
`search.ignoreCase` が `true` なら、`Foo` の上で `*` を打つと `foo` にも一致する。
続く `n`、`N`、`/<CR>`、`:%s//x/` も同じである。
`/<Up>` で履歴から呼び出して `<CR>` で決めると、打ったパターンと同じ扱いになり、`search.smartCase` を見る。

区別しない検索は、区別する検索より遅い。
大きなファイルでは、一致の件数が `[?/??]` になりやすい（2026-12-24 に約 19 万行の Go のソースで一致の無いパターンを全行に当てると、区別する検索は 5.8 ミリ秒、区別しない検索は 78 ミリ秒だった。件数を数える時間の上限は 40 ミリ秒である）。
件数を出したいときは、`(?-i)` を付けて区別する。

### 検索の一致の色付け

<!-- help-words: search-next search-prev search-word-forward search-word-backward :nohlsearch -->

直前の検索のパターンに一致する範囲に色を付けられる（Vim の `'hlsearch'`）。
設定ファイルに次のように書くと、起動したときから付ける。
同梱の `config.example.jsonc` もこの値にしている。本体の既定は Vim と同じく付けない。

```jsonc
{
  "search": { "highlight": true },
}
```

実行中は `:set hlsearch`（付ける）、`:set nohlsearch`（付けない）、`:set hlsearch!`（切り替える）で変える。
`:option.set search.highlight true` も同じである。
変えた値は、次に画面を描くときから効く。

色を付けるパターンは、直前の検索のパターン（`/`、`?`、`*`、`#`、`:s`、`:g` で使ったもの）で、文法は検索と同じ Go の `regexp` である。
色の名前は `search` である（[配色](#配色)）。

- 画面に見えている行のうち、パターンに一致する範囲のすべてに付ける。1 行に複数の一致があれば、どれにも付ける
- パターンは行ごとに当てるので、行をまたいで一致することは無い
- 空の一致（`/^`、`/$` など）は、その位置の 1 文字に付ける。行末の位置なら、行末の 1 列に付ける
- ビジュアルモードの選択と重なったところは、選択の色（`visual`）を上にする
- 付けるのはバッファの表示領域だけで、行番号の列、浮かべた窓（ホバーの説明、ファインダーなど）、出力の欄、拡張機能のペインには付けない

`:search.clearHighlight`（別名 `:nohlsearch`、`:noh`）は、次の検索まで一致の色を消す。
消しても設定の値は変わらない（`:set hlsearch?` は `search.highlight=true` を出す）。
消した色は、次のどれかで戻る（Vim の `:nohlsearch` と同じ）。

- 検索のパターンを使う操作（`/`、`?`、`n`、`N`、`*`、`#`、`:s`、`:g`、`:/foo/` のようなパターンの範囲）。パターンが見つからなかったときも戻る
- `:set hlsearch` などで `search.highlight` を設定し直したとき（同じ `true` を設定し直しても戻る）

カーソルを動かしただけと、`search.highlight` でない設定（`:set number` など）を変えただけでは戻らない。
正しくないパターン（`/(`）を打ったときは、パターンを記録しないので、色も戻らない。
`<C-l>` で色を消すには、設定ファイルの `keymap` に `"normal": { "<C-l>": { "command": "search.clearHighlight" } }` と書く（[keymap から Ex コマンドを呼ぶ](#keymap-から-ex-コマンドを呼ぶ)）。

`*` と `#` は、カーソルの単語を、その単語の全体に一致するパターン（`foo` なら `\bfoo\b`）にして、直前の検索にする。
向きは、`*` が前向き、`#` が後ろ向きである。
カーソルは動かさず、ジャンプリストにも記録しない（Vim の `*` と `#` は次の一致へ移る。[vim-differences.md](vim-differences.md)）。
`search.highlight` が `true` なら、その単語の一致にすぐ色が付き、`:nohlsearch` で消していた色も戻る。
次の一致へは `n`、前の一致へは `N` で移る（`#` の後の `n` は後ろへ移る）。
カーソルが単語の途中にあると、後ろ向きの最初の一致はカーソルのある単語そのものなので、`#` の後の `n` と `*` の後の `N` は、その単語の先頭へ移る。
例えば `foo bar foo baz` の 3 文字目（`fo` の後の `o`）で `#` を打ってから `n` を打つと、1 文字目へ移る。
Vim で同じ位置から `*N` を打ったときと同じ位置である（Vim の `#` は単語の先頭から探すので、`#` だけで 9 文字目の `foo` へ移る。2026-11-20 に Vim 9.1 で確かめた）。
回数は使わない（`2*` も `*` と同じ）。
`*` と `#` はモーションではないので、オペレーターの後には使えない（`d*` は何もしない）。
ビジュアルモードでは、選択を変えずにパターンだけを決める。

### 打つたびの検索

<!-- help-words: search-forward search-backward <C-g> <C-t> -->

`/` と `?` でパターンを打っている間は、打つたびに、カーソルから次の一致を探して、画面をその一致へ動かし、一致に色を付ける（Vim の `'incsearch'`）。
設定で切り替えることはできず、常に行う（Vim 9.1 の本体の既定はオフ。[vim-differences.md](vim-differences.md)）。
見せ方は Neovim に合わせている。

- 今の一致には `incsearch` の色を付ける（[配色](#配色)）。ステータス行のルーラーも一致の位置を出す
- `search.highlight` が `true` なら、ほかの一致にも `search` の色を付ける。`:nohlsearch` で消した後でも、打っている間は付ける。一致が無い間は、直前の検索の一致の色も消える
- 回数を付けたとき（`3/foo`）は、その数だけ先の一致を出す
- 一致が無いときと、打っている途中のパターンが正規表現として正しくないとき（`foo(` まで打ったとき）は、誤りを出さず、一致を出さずに、画面を打つ前のままにする。`<CR>` で決めたときに、今までと同じ誤り（`E486`、`E383`）を出す
- 打っている間の `<C-g>` は次の一致へ、`<C-t>` は前の一致へ、出す一致を動かす（回数を付けたときは、その数だけ動かす）。`/` と `?` のどちらでも、`<C-g>` がファイルの末尾の方である。パターンをまだ打っていない間は何もしない
- `<CR>` で一致へ移って決める（`<C-g>` と `<C-t>` で動かした一致へ移る）。ジャンプリスト、`n` が繰り返す直前の検索、`:nohlsearch` で消した色を戻すことは、`<CR>` で決めたときだけ行う
- `<Esc>` と `<C-c>` で取り消すと、カーソルと画面は打つ前に戻り、ジャンプリストと直前の検索も変わらない
- オペレーターの後の `/`（`d/foo`）でも同じく出す。ビジュアルモードの `/` では、選択を一致の先頭まで広げて出し、一致には `incsearch` の色を付けない（Neovim と同じ）
- マクロと `.` の再生の中では打つたびの検索をせず、`<CR>` を押したときと同じ結果になる

打つたびの検索は、打つ手を止めずに後ろで行う。
大きなファイルで検索に時間が掛かっても、打った文字はすぐコマンドラインの行に出て、前に打った分の結果が後から届いたら捨てる。
1 回の検索の時間の上限は `search.incrementalTimeoutMs`（既定は 500 ミリ秒）で、超えたらその回は一致を出さない。
`<CR>` で決めたときの検索には上限を付けない。
ポップアップの中のバッファで打った `/` は、打つたびの検索をしない。

### 検索の一致の件数

検索で動いたときに、メッセージの行の右に、カーソルの一致が全体の何件目かと一致の件数を出せる（Neovim の既定の表示。Vim の `'shortmess'` に `S` が無いとき）。
設定ファイルに次のように書くと出す。
同梱の `config.example.jsonc` もこの値にしている。本体の既定は Vim と同じく出さない。

```jsonc
{
  "search": { "showCount": true },
}
```

実行中は `:option.set search.showCount true`（出す）、`:option.set search.showCount false`（出さない）、`:option.toggle search.showCount`（切り替える）で変える。
`:set` の名前は無い。
変えた値は、次の検索から効く。

```text
/foo                                                    [2/5]
```

- 出すのは、`/` と `?` の `<CR>`、`n`、`N`、`*`、`#` の後である。オペレーターの後の `/`（`d/foo`）とビジュアルモードの `/` でも出す
- `*` と `#` はカーソルを動かさないので、パターンにした単語の先頭の一致の番号を出す（単語の手前の空白で打ったときも、その単語の番号）
- バッファの端で折り返したときは、「末尾まで検索したので先頭から続けました」の代わりに、件数の前に `W` を付ける（`W [1/5]`）
- 一致が 999 件を超えたら `[2/>999]` と出し、カーソルの一致も 999 件目より先なら `[>999/>999]` と出す
- 数えるのに 40 ミリ秒を超えたら（とても大きなファイルなど）、件数の代わりに `[?/??]` と出す。[大文字と小文字を区別しない検索](#検索の大文字と小文字の区別)では、区別する検索より小さいファイルでもこうなる
- 一致が無いとき（`E486`）と、パターンを打っている間は出さない

一致の数え方は、検索の一致の色付けと `n` と同じである。
1 行の中の一致は行の先頭から重ならないように数え、行をまたぐ一致は無い。
件数は `n` で止まる位置の数と同じで、行末の空の一致（`/\b`、`/$` など）が前の一致と同じ位置に止まるときは 1 件と数える。

### ヤンクした範囲の色付け

<!-- help-words: yank yank-lines yank-to-line-end -->

`y` でヤンクした範囲に、決まった時間だけ色を付けられる（nvim の `vim.hl.on_yank` に当たる。Vim には無い）。
設定ファイルに次のように書くと、ヤンクした範囲に 300 ミリ秒だけ色が付いて消える。
同梱の `config.example.jsonc` もこの値にしている。本体の既定は `0` で付けない。

```jsonc
{
  "yank": { "highlightMs": 300 },
}
```

実行中は `:option.set yank.highlightMs 300` で変え、`0` にすると付けない。
変えた値は、次のヤンクから効く。
範囲（0 から 10000）の外の値は誤りにして、値を変えない（負の値は `E487`、10001 以上は `E474`）。
色の名前は `yank` である（[配色](#配色)）。

- 色を付けるのは `y` のオペレーターでヤンクしたときだけで、`yy`、`Y`、`yiw`、ビジュアルモードの `y` と `Y` を含む。`d`、`c`、`x` で消したテキストには付けない
- マクロの再生と `.` の繰り返しの中のヤンクには付けない（nvim の `vim.hl.on_yank` の既定と同じ）
- ブラックホールのレジスターへのヤンク（`"_yy`）には付けない（nvim と同じ）
- 色は、ヤンクした範囲の文字に付ける。行単位のヤンク（`yy`）は行の文字の全体に付き、空の行と行末より右には付かない（nvim と同じ）
- 時間が過ぎる前でも、そのバッファが変わったら（編集、拡張機能による編集、アンドゥ）消える。続けてヤンクすると、別のタブのバッファでのヤンクでも、前のヤンクの色は消えて新しい範囲に付く（色はエディタの全体で 1 つだけ。nvim と同じ）
- 検索の一致の色（`search`）と重なったところは、ヤンクした範囲の色を上にし、ビジュアルモードの選択の色（`visual`）は、ヤンクした範囲の色の上にする
- 付けるのはバッファの表示領域だけで、浮かべた窓（ホバーの説明、ファインダーなど）の中には付けない

### 字下げとタブの幅

<!-- help-words: indent.* tab.width indent dedent indent-line dedent-line -->

字下げの文字と幅、タブ文字の表示幅、自動インデントは、バッファごとの設定で決める（Vim の `'expandtab'`、`'shiftwidth'`、`'tabstop'`、`'autoindent'`）。
本体の既定は Vim と同じく、タブ文字で字下げし、字下げの幅とタブ文字の幅は 8、自動インデントは行わない。
同梱の `config.example.jsonc` は、次のように 4 列のスペースで字下げし、自動インデントを行う設定にしている。

```jsonc
{
  "indent": { "useSpaces": true, "width": 4, "auto": true },
  "tab": { "width": 4 },
  // ファイルの種類ごとの値。キーは filetype の値で、中は最上位と同じ形で書く
  "fileTypeOptions": {
    "python": { "indent": { "width": 4 } },
  },
}
```

| 名前 | `:set` の名前 | 内容 |
|---|---|---|
| `indent.useSpaces` | `expandtab`、`et` | `true` なら字下げをスペースで、`false` ならタブ文字で作る |
| `indent.width` | `shiftwidth`、`sw` | 字下げの 1 段の幅。`0` なら `tab.width` と同じ幅 |
| `tab.width` | `tabstop`、`ts` | タブ文字の表示幅 |
| `indent.auto` | `autoindent`、`ai` | 自動インデントを行うか |

実行中は `:set et sw=4 ts=4 ai` のように変える（短い名前も書ける）。`:option.set indent.width 2` も同じである。
範囲がバッファごとなので、カーソルのあるバッファにだけ効く。変えた値は、次の入力と次の描画から効く。

#### 値の決まり方

バッファを開くと、次の順に値を当て、後に当てた値が勝つ。

1. 本体の既定（上の Vim と同じ値）
2. 設定ファイルの最上位に書いた値（`"indent": { "width": 4 }`）
3. 本体のファイルの種類ごとの既定。`go` と `make` は、タブ文字で、`tab.width` と同じ幅で字下げする（Vim と Neovim の ftplugin と同じ）
4. 設定ファイルの `fileTypeOptions` に、ファイルの種類ごとに書いた値
5. 開いたファイルに当たる `.editorconfig` の値
6. 拡張機能が入れた値。標準の拡張機能では、整形ツールの拡張機能が `biome.json`、`.prettierrc`、`pyproject.toml` などから読んだ値（下の「整形ツール」の「整形ツールの設定からのインデント」）

3 は 2 より後なので、最上位で `indent.useSpaces` を `true` にしても、Go のファイルと Makefile はタブ文字で字下げする（Neovim で `init.lua` に `expandtab` を書いたときと同じ）。
Go のファイルもスペースにしたいときは、`"fileTypeOptions": { "go": { "indent": { "useSpaces": true, "width": 4 } } }` と書く。
`fileTypeOptions` に書けるのは、範囲がバッファごとの項目（`filetype` を除く）だけで、範囲がエディタ全体の項目を書くと誤りとして知らせる。

`:set sw=2` のように実行中に変えた値は、1 から 6 のどの値よりも勝つ。名前の無いバッファに `:w ファイル` で名前を付けて `.editorconfig` を読み直しても残る。
`:set filetype=go` のようにファイルの種類を変えると（`:w n.go` のように種類の決まる名前を付けたときも）、新しい種類で 1 から 6 を当て直す。
このとき、新しい種類の 3 と 4 が値を持つ項目（go なら `indent.useSpaces` と `indent.width`）だけは `:set` で変えた値よりその値を使い、ほかの項目の `:set` の値は残す（Neovim の ftplugin と同じ）。
`:e` でファイルを開き直したときも、1 から 6 を当て直す（`.editorconfig` も読み直す）。
6 の値は、同じ項目に複数の拡張機能が入れたら、宣言ファイルを先に読んだ拡張機能の値を使う。値を入れた拡張機能が異常で終わるか止まると、その値は消える。
ファイルの種類が変わった後に拡張機能が新しい種類で送った 6 の値は、3 と 4 と同じく、`:set` で変えた値よりその値を使う（変わった後に `:set` で変えた項目を除く）。

#### `.editorconfig`

<!-- help-words: editorConfig.enabled -->

開いたファイルのディレクトリから親のディレクトリへ `.editorconfig` を探して読む（[EditorConfig](https://editorconfig.org/) の仕様と同じ探し方。`root = true` のファイルで止まる）。
読む項目は次の 3 つで、Neovim と同じく写す。

| `.editorconfig` の項目 | 写し方 |
|---|---|
| `indent_style` | `space` なら `indent.useSpaces` を `true`、`tab` なら `false` にする。`tab` で `indent_size` が無ければ、`indent.width` を `0`（`tab.width` と同じ幅）にする |
| `indent_size` | `indent.width` にする。`tab_width` が無ければ `tab.width` も同じ値にする。`tab` なら `indent.width` を `0` にする |
| `tab_width` | `tab.width` にする |

`end_of_line`、`charset`、`trim_trailing_whitespace`、`insert_final_newline`、`max_line_length` などのほかの項目は読まない。
値が `unset` の項目は、書かなかったものとして扱う。正しくない値（`indent_size = x`、`tab_width = 0`）の項目は使わない（ログに残す）。
`.editorconfig` を読むのは、バッファを開いたとき、`:e` で開き直したとき、名前の無いバッファに `:w ファイル` で名前を付けたときである。
開いた後に `.editorconfig` を書き換えたら、`:e` で開き直すと効く。
読まないようにするには、設定ファイルに `"editorConfig": { "enabled": false }` と書く（Neovim の `vim.g.editorconfig = false`）。

#### 入力と字下げ

`<Tab>` と `<BS>` は、Neovim の既定（`smarttab` がオン）で、`indent.useSpaces` に応じて次の組にしたときと同じに動く。
Vim の `softtabstop` と `smarttab` は別の設定にしていない（`:set sts=4` は `E518` になる。[vim-differences.md](vim-differences.md)）。

| `indent.useSpaces` | Neovim の組 | `<Tab>` | `<BS>` |
|---|---|---|---|
| `true` | `expandtab shiftwidth=N softtabstop=N` | 次の N の倍数の列までスペースを入れる | 前が空白なら、N の倍数の列まで空白を消す。ただし行頭の字下げの外では、そのインサートでスペースを打った後のスペースを 1 つずつ消す |
| `false` | `noexpandtab shiftwidth=N softtabstop=0` | タブ文字を入れる。ただし行頭の字下げの中で、N と `tab.width` が違うときは、N の倍数の列まで字下げし、タブ文字を使えるだけ使う | 行頭の字下げの中なら、N の倍数の列まで空白を消す。それ以外は 1 文字消す |

N は `indent.width`（`0` なら `tab.width`）である。

ノーマルモードの `>` と `<`、ビジュアルモードの `>` と `<` は、字下げを N の幅だけ増やすか減らし、`indent.useSpaces` に従って字下げを作り直す。

`indent.auto` が `true` なら、次のように前の行の字下げを写す。

- インサートモードの `<CR>` は、カーソルより前の字下げを新しい行に写し、カーソルより後ろの先頭の空白を消す
- `o` と `O` は、カーソルの行の字下げを開いた行に入れる
- `cc` と `S`（行単位の `c`）は、行の字下げを残す
- 写した字下げのまま、`<BS>` で減らすほかに何も打たずに `<Esc>` で抜けるか、`<CR>` を打つか、カーソルキーで別の行へ移ると、残った字下げは消える（空の行が残る）。ただし `<BS>` の後にタブ文字 1 つだけが残ったときは消えない（Vim と Neovim と同じ）

端末から貼り付けたテキストのタブ文字と改行には、字下げの設定と自動インデントを当てない。

#### タブ文字の表示

タブ文字は、そのバッファの `tab.width` の幅で描く。
カーソルの列、`j` と `k` の列、長い行を折り返したときの見た目の行の分け方、`gj` と `gk` も、同じ幅で数える。
ポップアップとプレビューの中身は、そのバッファの値で描く。

### アンドゥの履歴とカーソルの位置を残す

<!-- help-words: undo redo -->

設定ファイルで `undo.persist`（Vim の `'undofile'`）と `cursor.restore`（Vim の `defaults.vim` の「最後の位置へ戻る」）を `true` にすると、エディタを終えた後も、ファイルのアンドゥの履歴とカーソルの位置が残る。
点で区切った名前は、入れ子のキーにして書く（[設定の名前の一覧](#設定の名前の一覧)）。
同梱の `config.example.jsonc` も両方を `true` にしている。
本体の既定は、Vim と同じくどちらも残さない。

置き場は `$XDG_STATE_HOME/vi-imitation/` で、`XDG_STATE_HOME` が空なら `~/.local/state/vi-imitation/` である（Neovim が undo と shada を置く場所と同じ規則）。
ディレクトリは 0700、ファイルは 0600 で作る。
設定が `false` の間は、置き場に何も作らない。

| 置き場の中 | 中身 |
|---|---|
| `undo/%home%u%a.txt` | `/home/u/a.txt` のアンドゥの履歴。名前は、ファイルの絶対パスの `/` を `%` に替えたもの（Vim の `undodir` と同じ）。シンボリックリンクで開いたファイルは、指す先のパスで決める |
| `state.json` | ファイルごとの、最後に閉じたときのカーソルの位置（最大 100 件。古いものから捨てる）と、コマンドラインと検索の入力の履歴（[コマンドラインと検索の入力の履歴](#コマンドラインと検索の入力の履歴)。`commandLine.historyPersist` で決める）。版の違う本体（build し直す前から動いている tmux の window の server など）が交互に書いても、互いの分を消さない |

アンドゥの履歴は、ファイルへ保存（`:w`、`:wq`、`:wa`）したときに書き、ファイルを開いたときに読み戻す。
`u` の後に保存したときは、開き直した後に `<C-r>`（`U`）でやり直せる。
保存した後にファイルが外で変わっていたら、履歴を読まずに捨てる（書いたときの中身のハッシュと比べる）。
本体の版が変わって履歴の形式が変わったときも、読まずに捨てる。
変更を取り消しきった後など、履歴の無いバッファを保存すると、古い履歴のファイルを消す（Vim と同じ）。
`:w 別の名前` と、名前の無いバッファと、`:help` のようなファイルでないバッファの履歴は残さない。
実行中は `:set undofile`、`:set noundofile`（`udf` も可）か `:option.set undo.persist true` で切り替える。

カーソルの位置は、ファイルのタブを閉じたとき（`:q`、`:bd`、`:qa`）に残し、次にそのファイルを開いたときにその位置へ置く。
タブを閉じずに終わったとき（端末を閉じた、tmux の window を閉じた、tmux の server を終えた）も、開いていたファイルの位置を残すので、`:q` で閉じずに window を閉じて終えてよい。
動きは Vim の `defaults.vim` と同じで、次のときは位置へ置かない。

- 残した行が、今のファイルの行数を超えるとき（1 行目のまま）。列が行の長さを超えるときは、行の最後の文字へ寄せる
- `git commit` のメッセージ（`COMMIT_EDITMSG` など、ファイルの種類が `gitcommit` のもの）
- 定義へ移動のように、位置を指定して開いたとき（指定した位置へ置く）

tmux の window ごとの server が同時に閉じても、互いに残した位置は消えない。

置き場に書けないとき（ディスクがいっぱい、権限が無い）も、保存と閉じることは止めない。
保存のときは、メッセージの行に `"a.txt" を書き込みました（アンドゥの履歴を残せません: ...）` と出す。

## 拡張機能のコマンドを呼ぶ

拡張機能のコマンドは、コマンドラインで `:` の後にコマンドの ID を打って呼ぶ（`:acp.prompt`、`:mcp.status`）。
ID の後に空白を挟んで書いた文字列は、引数としてコマンドに渡る（`:acp.prompt この関数を説明して`）。
キーに割り当てるときは、[設定ファイル](#設定ファイル)の例のとおり `keymap` に書く。

LSP と DAP の操作（定義へ移動、ホバー、ブレークポイントなど）は、拡張機能のコマンドではなく本体の操作である（#203）。
拡張機能は宣言ファイルの `provides` で操作を引き受け、本体は、カーソルのあるバッファのファイルの種類で引き受ける拡張機能を選んで問い合わせる。
操作は既定のキー（次の節）で呼ぶほか、コマンドラインから操作の名前で呼べる（`:hover`、`:rename 新しい名前`、`:breakpoint.conditional i == 3`）。
コマンドラインから呼べるのは、どれかの拡張機能が `provides` で引き受けた操作だけである。
引き受ける拡張機能が無いバッファで呼ぶと、「hover の提供者がありません（ファイルの種類 text）」のように出る。

### LSP と DAP の既定のキー

<!-- help-words: hover definition implementation typeDefinition references rename codeAction documentSymbols workspaceSymbols format peek.* diagnostic.list diagnostic.listAll diagnostic.next diagnostic.prev debug.* breakpoint.* -->

`<leader>` は設定の `leader`（既定は `<Space>`）である。
どのキーも、設定の `keymap` で別のキーの列に変えられる。

| キー | 操作の名前 | 操作 |
|---|---|---|
| `<leader>lh`、`K` | `hover` | カーソルの位置の識別子の説明をポップアップで出す |
| `<leader>ld` / `<leader>lD`、`<C-]>` | `definition` | 定義をポップアップで見る / 定義へ移る |
| `<leader>li` / `<leader>lI` | `implementation` | 実装をポップアップで見る / 実装へ移る |
| `<leader>lt` / `<leader>lT` | `typeDefinition` | 型の定義をポップアップで見る / 型の定義へ移る |
| `<leader>lr` | `references` | 参照の一覧から選んで移る |
| `<leader>ln` | `rename` | 名前の変更。コマンドラインに `:rename ` を入れて止まるので、新しい名前を打って `<CR>` で実行する。`<Esc>` で何も変えずに戻る |
| `<leader>la` | `codeAction` | コードアクション（標準の LSP の拡張機能はまだ引き受けない） |
| `<leader>ls`、`<leader>lS` | `documentSymbols`、`workspaceSymbols` | シンボルの一覧（ファイル、ワークスペース）から選んで移る。ワークスペースはカーソルの位置の単語か `:workspaceSymbols 名前` の名前で探す |
| `<leader>le`、`<leader>lE` | （本体） | 診断の一覧（ファイル、開いているすべてのファイル）をポップアップで出す |
| `<leader>lj`、`<leader>lk` | （本体） | 次の診断、前の診断へ移る。端で折り返す |
| `gq{モーション}` | `format` | 範囲を整形する。言語サーバーが範囲の整形に対応しなければ、全体を整形する。整形ツールを設定したファイルの種類では、整形ツールで全体を整形し、範囲と重なるところだけを書き換える（[整形ツール](#整形ツール)） |
| `<leader>dc` | `debug.continue` | 続行。デバッグが始まっていなければ始める |
| `<leader>dp`、`<leader>dt`、`<leader>dr` | `debug.pause`、`debug.terminate`、`debug.restart` | 一時停止、終了、始め直す（アダプターが `restart` に対応していなければ、終了してから前回の設定で始め直す） |
| `<leader>db` / `<leader>dB` | `breakpoint.toggle` / `breakpoint.conditional` | ブレークポイントの切り替え / 条件付きのブレークポイント。条件は `:breakpoint.conditional 式` で渡す |
| `<leader>dX` | `breakpoint.clear` | ブレークポイントをすべて消す |
| `<leader>dn`、`<leader>di`、`<leader>do` | `debug.stepOver`、`debug.stepIn`、`debug.stepOut` | ステップオーバー、ステップイン、ステップアウト |
| `<leader>dl` | `debug.runLast` | 前回の設定で始める |
| `<leader>du` | `debug.toggleUI` | DAP のペインの開け閉め（[デバッグの情報のペイン](#デバッグの情報のペイン)） |
| `<leader>dh` | `debug.evaluate` | 止まっている間に、カーソルの位置の式の値をポップアップに出す。ビジュアルモードでは選んだ範囲の式（[式の値を見る](#式の値を見る)） |
| `<leader>dw` | `debug.watch` | カーソルの位置の式を `Watches` の区画に足す。ビジュアルモードでは選んだ範囲の式 |
| `<leader>l?`、`<leader>d?` | （本体） | LSP、DAP のキーの一覧を出す（[ヘルプとキーの一覧](#ヘルプとキーの一覧)） |

同梱の設定の例（`config.example.jsonc`）は、これらの操作を VS Code の既定のキーと同じ F キー（`<F5>` で続行、`<F10>` でステップオーバー、`<F12>` で定義へ移るなど）にも割り当てる。
`<F2>` は、`<leader>ln` と同じく、コマンドラインに `:rename ` を入れて止まるので、新しい名前を打って `<CR>` で実行する。

`<leader>ln` は、操作 `rename` を呼ばずにコマンドラインへ入る。
ただし、名前の変更を引き受ける拡張機能が無いバッファ（言語サーバーの無いテキストのファイルなど）では、コマンドラインに入らず、打った時点で「rename の提供者がありません」と出る（ファイルの種類が決まっているバッファでは、後ろに「（ファイルの種類 markdown）」のように付く）。
`<F2>` と `:rename` を手で打ったときは、`<CR>` の後に同じ文言が出る。
ドットリピート（`.`）には記録しない（`:` で打った Ex コマンドと同じ）。
マクロには打ったキー（`<leader>ln`、新しい名前、`<CR>`）を記録し、再生では同じ名前に変える。
設定の `keymap` で `{ "action": "rename" }` をキーに割り当てると、そのキーは新しい名前を持たずに操作を呼ぶので、「新しい名前を :rename 新しい名前 で渡す」と知らせるだけで何も変えない。

### 段階 2 のコマンドからの移行

段階 2 の LSP と DAP の拡張機能のコマンドは、#203 で本体の操作に置き換えたので、もう無い。
古いコマンドをコマンドラインで打つと、`E492: エディタのコマンドではありません: lsp.definition` のように出る。
設定の `keymap` の右辺に古いコマンドを書いていれば、起動したときに設定の誤りとして知らせる。
そのまま使うと、左辺のキーが既定のキーを隠す。
たとえば `"<Space>d": ":lsp.definition<CR>"` があると、`<Space>db` の `<Space>d` が先に展開されて E492 になり、残りの `b` は単語の後退として動く。
その項目は消すか、右辺を新しい名前に書き換える。

| 段階 2 のコマンド | 操作の名前（`:` で呼ぶ） | 既定のキー |
|---|---|---|
| `lsp.definition` | `definition` | `<C-]>`、`<leader>lD` |
| `lsp.hover` | `hover` | `K`、`<leader>lh` |
| `lsp.format` | `format` | `gq{モーション}` |
| `dap.start` | `debug.continue`（始まっていなければ始める） | `<leader>dc` |
| `dap.stop` | `debug.terminate` | `<leader>dt` |
| `dap.toggleBreakpoint` | `breakpoint.toggle` | `<leader>db` |
| `dap.continue` | `debug.continue` | `<leader>dc` |
| `dap.next` | `debug.stepOver` | `<leader>dn` |
| `dap.stepIn` | `debug.stepIn` | `<leader>di` |
| `dap.stepOut` | `debug.stepOut` | `<leader>do` |

### 操作の補足

「ポップアップで見る」は、移らずに、移動先の行の 3 行前から 20 行の写しをカーソルの近くに出す（[ポップアップ](#ポップアップ)）。
写しは編集できない。`<C-w>w` でフォーカスを入れて `:tabopen` を打つと、本物のファイルを開いて移動先へ移る。
ドットリピート（`.`）は、`gq` を除く LSP と DAP の操作を記録しない。`x` の後に `K` を打ってから `.` を打つと、`x` を繰り返す。
一覧（参照、ファイルのシンボル、ワークスペースのシンボル）は、ファジーファインダーと同じ画面の中央のポップアップに出す（[ファジーファインダー](#ファジーファインダー)と同じキーで動く）。
件数に上限は無く、入力の行に打つと絞り込める。
空白で区切った語のすべてが、項目の中に順に（間を空けてよい）現れる項目が残る。大文字を含まない語は、大文字と小文字を区別しない。
並びは言語サーバーが返した順のままで、一度に並べるのは先頭の 300 件までである（見出しの「12/40」は、絞り込んだ後の数と全部の数）。
参照の項目は「パス:行:列: その行の中身」、ワークスペースのシンボルは「パス:行:列: 名前 (種類)」、ファイルのシンボルは「名前 (種類) 行」の形である。
パスは、ワークスペースの根の下のファイルなら根からの相対パス（`internal/foo/bar.go`）である。
根の外のファイル（Go の標準ライブラリ、`go.work` の別のモジュールなど）は、頭を省いて親のディレクトリとファイルの名前だけを `…/fmt/print.go` の形で出す（絶対パスでは、ポップアップの幅で後ろの行と列が切れるため）。
省いた部分では絞り込めない。どのファイルかは、プレビューの見出し（絶対パス:行）で確かめられる。
`<CR>` で選ぶと、ポップアップを閉じてその場所へ移る。移る前の位置はジャンプリストに残るので、`<C-o>` で戻れる。
候補が 1 つだけなら、一覧を出さずにその場所へ移る。候補が無ければ「参照が見つからない」などと出す。
ワークスペースのシンボルは、カーソルの位置の単語（`:workspaceSymbols 名前` なら、その名前）で言語サーバーに問い合わせた結果を一覧にする。入力の行に打った語では問い合わせ直さず、その結果を絞り込む。
マクロには一覧に打ったキー（絞り込みの語と `<CR>`）も記録され、再生では同じキーで選ぶ。
定義、実装、型の定義の候補が複数あるときは、一覧ではなく選択肢の問いで番号を打って選ぶ（番号を振れるのは 9 件まで）。
補完は、インサートモードで打つたびに言語サーバーへ問い合わせ、候補の一覧をカーソルの行の下（入らなければ上）に出す（下の「インサートモードの補完」）。関数の引数を打っている間は、シグネチャも窓に出す（同じ節）。

#### インサートモードの補完

<!-- help-words: completion.* <C-@> -->

インサートモードで文字を打つと、カーソルの位置の補完の候補を言語サーバーへ問い合わせ、候補の一覧をカーソルの行の下に、打っている語の先頭の列から出す。
1 行の中への貼り付けも、打ったのと同じく問い合わせる。改行を含む貼り付けでカーソルが別の行へ移ったときは、その行では次に打つまで問い合わせない（一覧も出さない）。
下に入らなければ、上と下の広い方に出す。
一覧の左の端は、打っている語の先頭の文字が画面に出ている列に合わせる。語の中にインレイヒントや隠した記号があっても、その分はずれない。
長い行を折り返しているときは、カーソルのある見た目の行でなく、その行の見た目の行の全部を避けて、最後の見た目の行の下（入らなければ最初の見た目の行の上）に出す。
一覧の 1 行には、名前、名前のすぐ後ろの補足（引数の形など）、1 列空けた補足（import 先など）、種類を並べる。
補足は名前より暗い色（色の名前 `popup.detail`）で出す。
候補は、打った語と、大文字と小文字を区別せずに、最初の文字が同じで残りの文字が順に現れるものだけを、言語サーバーの並びのまま、前方一致のものを先にして出す。
打った語と候補の先頭の `.` や `"` などの記号が同じなら、その後ろの最初の文字から比べる（TypeScript の `document.bo` に `ATTRIBUTE_NODE` を出さない）。
カーソルの前が空白か行の先頭なら出さない。
`.` や `(` の後は、その文字を添えて問い合わせ、言語サーバーがその文字で補完を始めるなら出す（Go と Python の `.` など）。
問い合わせはキーの処理を止めないので、答えが届く前に打ち足した文字は、前の答えを絞り込んで出す。

候補を前もって選ばず、選ぶまではバッファを変えない。キーは次のとおりである（[入力の行の補完](#入力の行の補完)と同じ。オーナーの nvim の blink.cmp の設定に合わせた）。

| キー | 一覧を出している間 | 一覧を出していないとき |
|---|---|---|
| `<C-n>`、`<Tab>`、`<Down>` | 次の候補を選ぶ（最初は何も選んでいない。最後の次は選んでいない状態へ戻る） | 補完では扱わない（いつものキー。キーマップの割り当てもそのまま働く） |
| `<C-p>`、`<S-Tab>`、`<Up>` | 前の候補を選ぶ | 同上 |
| `<CR>` | 選んだ候補を入れる（改行は入れない）。何も選んでいなければ一覧を閉じて改行を入れる | 同上 |
| `<C-y>` | 選んだ候補を入れる。何も選んでいなければ一覧を閉じる | 同上 |
| `<C-e>` | 一覧を閉じ、答えを待っている問い合わせを取り消す | 同上（答えを待っている間も、いつものキー） |
| `<Esc>` | 一覧を閉じてノーマルモードへ戻る | いつものキー |
| `<C-@>`（端末の Ctrl-Space） | 選んでいる候補の説明の窓を出していれば閉じ、出していなければすぐに出す | カーソルの前の文字によらず問い合わせる |
| `<C-f>`、`<C-b>` | 説明の窓を出していれば、説明を 4 行ずつ下へ、上へ送る。出していなければいつものキー | いつものキー |

候補を入れると、打った語（言語サーバーが返した置き換える範囲）を候補で置き換え、言語サーバーが一緒に返した追加の編集（import 文の追加など）も当てる。
カーソルの後ろの語は消さない（blink.cmp の既定に近い形）。`fmt.Sp|Println` の `|` の位置で `Sprint` を入れると `fmt.SprintPrintln` になる。
ただし、置き換える範囲がカーソルの後ろの引用符や括弧まであるときは、そこまで置き換える。Python の `d["ke|"]` で `"keyname"` を入れると `d["keyname"]` になる。
一覧の名前の欄は 40 列まで、補足の欄は 30 列までで、長いものは末尾を `…` で切る。画面が狭ければ欄を縮め、それでも入らなければ種類、補足の順に省く。
打った文字、入れた候補、追加の編集は、インサートモードの入力と同じ 1 つの単位なので、インサートモードを抜けた後の `u` 1 回で一緒に戻る。
マクロとドットリピートには、補完のキー（選ぶ、閉じる、`<C-@>`）を記録せず、候補を入れたことを「打った語を消す `<BS>`（カーソルの後ろまで置き換えるときは、後ろを消す `<Del>` も）と、入れた文字列」として記録する。
追加の編集は記録しないので、`@a` と `.` は候補の文字列だけを入れ、import は足さない。
例えば、空の行で `qaifo<Tab><CR><Esc>q` と打って `foobar` を入れると、`@a` と `.` はどちらも `foobar` を入れる。

候補の説明と追加の編集を後から求める言語サーバー（pyright、vtsls）では、候補を選んだ時点で求めておき、それが届く前に候補を入れたら、100 ms まで待ってから入れる。
待つ間に打ったキーは、入れた後に順に働く。
次のときは、メッセージの行に 1 行で知らせる（`:messages` でも見られる）。

| 知らせ | いつ |
|---|---|
| 候補を求めた後に行が変わったので、候補を入れなかった | 待つ間に、拡張機能の編集（整形など）がカーソルの行を書き換えた。何も入れない |
| 候補の追加の編集（import など）を当てられなかった | 追加の編集が、その間の編集でずらせないか、置き換える範囲と重なるか、言語サーバーが追加の編集を返せなかった。候補だけを入れる。import などを手で足す |
| 候補の追加の編集を待たずに入れた（import などが足りないことがある） | 100 ms を過ぎても追加の編集が届かなかった。一覧のときの候補のまま入れる |
| 候補の追加の編集: 3 行目に 1 行足した | 追加の編集が、画面に見えていない行に当たった |

補完は次の設定で切り替えられる（[設定の名前の一覧](#設定の名前の一覧)）。
`completion.enabled` を `false` にしたバッファでは問い合わせず、`<C-@>` もいつものキーとして働く。
`completion.auto` を `false` にすると、打つたびには問い合わせず、`<C-@>` で一覧を出した後だけ、打つたびに絞り込む。
一覧の行の数の上限は、コマンドラインの補完と同じ `completionMenu.height` である。
マクロとドットリピートの再生中、ビジュアルモードの `I` と `A` で複数の行に打っている間、編集を禁止したバッファ、拡張機能が働かないバッファ（下の節）では補完しない。

一覧で候補を選んで 200 ms（`completion.documentationDelayMs`）が経つと、その候補の説明（関数の宣言と doc コメントなど）を、一覧の右の窓に出す。
右に 20 列が空いていなければ左に出し、どちらにも空いていなければ出さない。窓は一覧と同じ側（一覧が下なら下）に伸び、カーソルの行には重ならない。
窓は枠線と余白を含めて 80 列、本文は 20 行までで、長い行は窓の幅で空白の位置で折り返す。Markdown の説明は、コードの囲みの行（```` ``` ````）を除き、コードの外のエスケープ（`\_` など）と文字参照（`&nbsp;` など）を文字に戻して出す（ホバーと同じ）。
窓に収まらない説明は、右の端にスクロールバーを出し、`<C-f>` と `<C-b>` で 4 行ずつ送って読む。
窓を出している間に選ぶ候補を替えると、待たずに新しい候補の説明に替える（届くまでは前の説明を出しておく）。
説明の無い候補（gopls のキーワードの `for` など）を選んだときと、一覧を閉じたときは、窓を閉じる。
説明の無い候補で閉じた後に説明のある候補を選ぶと、窓を出していないときと同じく、`completion.documentationDelayMs` だけ待ってから出す（`<C-@>` で出していた窓も同じ。blink.cmp と同じ）。
説明は、候補を選んだ時点で言語サーバーへ求める。候補を速く選び替えたときは、前の候補の求めを取り消すので、言語サーバーが遅くても求めが溜まらない。
一度届いた説明は、一覧を閉じるか、言語サーバーの答え（候補の一覧）が替わるまで覚え、候補を入れるときの追加の編集にも同じ答えを使う。
`completion.documentation` を `false` にすると自動では出さず、一覧を出している間の `<C-@>` でだけ出す。`<C-@>` で出した窓は、説明のある候補を選び替えている間は出し続け、説明の無い候補を選ぶと閉じる。
`<C-@>` で閉じてから出し直すと、説明の先頭から出す。

関数の引数を打っている間は、その関数のシグネチャ（引数の並び）を、カーソルの行の上の窓に 1 つ出し、いま打っている引数を `popup.match` の色で強調する（nvim の blink.cmp の `signature.enabled = true` に当たる）。
`(` や `,` を打った後に言語サーバーへ問い合わせ（問い合わせる文字は言語サーバーが決める。gopls と pyright と vtsls は `(` と `,`）、窓を出している間は打つたびとカーソルを動かすたびに問い合わせ直すので、`,` で次の引数へ進むと強調が移る。
インサートモードに入ったときも、カーソルの前がそのような文字なら問い合わせる（`f(` の後の `<Esc>a`、`ci(`、`foo(a,` の行の `A`。blink.cmp の既定と同じ）。
窓を出している間に別の行へ移っても（`<CR>`、矢印）閉じずに問い直すので、引数を 1 行に 1 つずつ書く呼び出しでも出し続ける。
入れ子の呼び出し（`foo(x, bar(`）では内側の関数を出し、`)` で閉じると外側に戻る。
言語サーバーが複数のシグネチャを返したとき（pyright と vtsls のオーバーロード）は、言語サーバーが選んだ 1 つを出し、`(2/3)` のように番号と数を右に添える。
窓は枠線と余白を含めて 100 列、10 行までで、長いシグネチャは窓の幅で空白の位置で折り返す。窓に入らない行は切るが、いま打っている引数の行は見えるように出す。
補完の一覧を出している間は、一覧と反対の側（一覧が下なら上）に出す。その側に窓の入る行が空いていなければ、一覧を出している間は出さない。窓は枠線が無ければ 1 行、枠線があれば（`popup.border`。同梱の設定の例は枠線あり）枠の 2 行と合わせて 3 行が要る。このため、枠線が無ければカーソルが画面の最初の行か最後の行のときに出ず、枠線があればカーソルの行と画面の端の間が 2 行以下のときに出ない。
一覧を出していなければ、カーソルの行の上に、上に空きが無ければ下に出す。説明の窓は一覧と同じ側に出すので、一覧、説明の窓、シグネチャの窓は重ならない。

窓は、関数の呼び出しの外へ出たとき（`)` を打ち終えた、`(` を `<BS>` で消した、呼び出しの外の行へ移ったなど。言語サーバーが無いと答えたとき）と、インサートモードを抜けたときに閉じる。
問い合わせはキーの処理を止めない。言語サーバーが遅いとき（pyright は 1 回に 140〜180 ms ほどかかる）は、打ち続けている間は前の問い合わせを取り消して最後の 1 つだけを待ち、窓は前の答えのまま出しておき、打つ手を止めた後に追いつく。閉じた後に届いた答えと、取り消した問い合わせの答えは出さない。
窓を出すキーは無い（blink.cmp の `<C-k>` は、同梱の設定の例のインサートモードの `<C-k>` と重なるので割り当てない）。窓はキーを読まないので、インサートモードのキーの働き、マクロとドットリピートの記録は変わらない。再生中は（再生の中でインサートモードに入っても）問い合わせない。
`completion.signature` を `false` にすると出さない。`completion.enabled` を `false` にしたバッファでも出さない。

#### スニペット

<!-- help-words: snippets -->

設定の `snippets` に、VS Code の形式のスニペットの JSON ファイルを書くと、インサートモードの補完の候補に出る。
言語サーバーの無いファイルの種類でも出て、言語サーバーがあれば、その候補と 1 つの一覧に並ぶ（種類の欄は `snippet`）。
スニペットは本体に同梱していない。
次は、nvim のプラグインの friendly-snippets が手元にあるときの例である。

```jsonc
{
  // .html は既定の対応表に無いので、ファイルの種類を足す
  "fileTypes": { ".html": "html" },
  "snippets": [
    { "path": "~/.local/share/nvim/lazy/friendly-snippets/snippets/html.json", "fileTypes": ["html"] },
    // Markdown では、HTML のタグを < から打ったときだけ出す
    { "path": "~/.local/share/nvim/lazy/friendly-snippets/snippets/html.json", "fileTypes": ["markdown"], "requireAngleBracket": true },
    { "path": "~/.local/share/nvim/lazy/friendly-snippets/snippets/markdown.json", "fileTypes": ["markdown"] }
  ]
}
```

| 項目 | 内容 |
|---|---|
| `path` | スニペットの JSON ファイル。絶対パスか `~/` で始まるパスで書く。同じファイルを複数の項目に書ける |
| `fileTypes` | 候補に出すファイルの種類（`:set filetype?` で出る名前）の配列 |
| `requireAngleBracket` | `true` なら、本文が `<` で始まるスニペットを、`<` から打ったときだけ出す。本文が `<` で始まらないスニペットは出さない。既定は `false` |

この設定で出る候補の例は、次のとおりである。

| ファイルの種類 | 打った文字 | 出るもの |
|---|---|---|
| HTML | `details`、`<details` | `<details>` のタグ |
| Markdown | `<details`、`これは<details` | `<details>` のタグ |
| Markdown | `table` | Markdown の表 |
| Markdown | `details` | 出ない（`<` から打つ） |

`<` から打ったときは、入れるときに `<` ごと置き換える。
`<` のすぐ後ろには、本文が `<` で始まるスニペットだけを出し、`</` のすぐ後ろ（終了タグ）には出さない。
Markdown のコードブロックの中で `a <b` と打ったときにも、タグの候補が出る。
選ばずに打ち続けるか `<CR>` を打てば、何も入らない。
一覧のキー、説明の窓（スニペットの説明と本文が出る）、`completion.` で始まる設定は、[インサートモードの補完](#インサートモードの補完)と同じである。

候補を入れると、本文が入り、最初の入力位置（`$1`）にカーソルが移る。
既定の文字列（`${1:text}`）のある入力位置では、その文字列がビジュアルモードの選択と同じ色になり、続けて打つか貼り付けると置き換わる。
`<BS>` や `<Del>` は、選んだ文字列だけを消す。
カーソルを動かすと、文字列は残り、色が消える。

| キー | 入力位置が残っている間 | 残っていないとき |
|---|---|---|
| `<Tab>` | 次の入力位置へ移る。補完の一覧が出ていれば、次の候補を選ぶ | いつものキー |
| `<S-Tab>` | 前の入力位置へ移り、打った文字列を選んだ状態にする。補完の一覧が出ていれば、前の候補を選ぶ | いつものキー |

最後の入力位置（`$0`。無ければ本文の終わり）へ移るか、インサートモードを抜けるか、カーソルを入れた本文の外へ動かすか、本文の外を編集すると、移動は終わる。
終わった後の `<Tab>` は、いつものキー（字下げなど）として働く。
本文の中でカーソルを動かしただけでは終わらない。
スニペットの中で別のスニペットを入れると、内側の入力位置を移り終えた後の `<Tab>` で、外側の次の入力位置へ移る。
2 行目以降は、入れた行の字下げに合わせ、本文のタブ文字は `indent.useSpaces` と `indent.width` に合わせる。

打った文字、入れた本文、その後の入力は、インサートモードを抜けた後の `u` 1 回で一緒に戻る。
マクロとドットリピートは、入力位置の移動と置き換えを挟んでも、記録したときと同じ本文を入れる。
記録したマクロを貼るか `:registers` で見ると、`<80><fc>^A` で始まる列が並ぶ。これは、この移動と挿入の記録である。

本文に書けるのは、`$1`、`${1}`、`${1:既定の文字列}`、`${1|a,b|}`（選択肢。先頭の値が入る）、`$0` と、`\$`、`\}`、`\\` のエスケープである。
変数（`$TM_FILENAME` など）と変換（`${1/…/…/}`）を使うスニペットは候補に出さず、ログ（`--log`）に書く。
言語サーバーの返すスニペットの書式の候補も、設定で言語サーバーごとに選んで（[HTML、CSS、JSON の言語サーバー](#htmlcssjson-の言語サーバー)）、同じように入れられる。
読めないファイルと、形の合わないスニペットは、設定の誤りとして起動の後に知らせ（全件は `:messages`）、残りのスニペットは使う。
ファイルは 1 MiB までで、名前付きパイプなどの普通のファイルでないものは読まない。
設定か JSON ファイルを変えたら、起動し直すと効く。

### 拡張機能が働かないバッファ

次のバッファは拡張機能へ送らないので、構文の色付け、LSP、整形、git の見比べなどの拡張機能の機能が働かない（本体の編集の機能は使える）。

- 不正な UTF-8 を含むバッファ（バイナリや、UTF-8 でない文字コードのファイル）
- 大きすぎるバッファ。全文を JSON にしたときにおよそ 64 MiB を超えるもの（`seq 2 9000001` の出力の 71 MB のファイルなど）

大きすぎるバッファでは、開いたとき（開いた後の編集で超えたときはそのとき）に、メッセージの行に次の警告を 1 回だけ出す。`:messages` でも見られる。

```text
警告: big.txt は大きすぎる（拡張機能へ送る 1 件の上限 64 MiB を超える）ので、拡張機能へ送りません。このバッファでは拡張機能の機能（構文の色付け、LSP、整形、git など）が働きません
```

その後に拡張機能の操作を呼ぶと、「拡張機能 git の git.diffHead は使えません: このバッファは大きすぎるので、拡張機能へ送っていません」のように知らせる。
編集で上限より小さくなると、拡張機能へ全文を送り直し、拡張機能の機能が働くようになる。

## 出力の欄

<!-- help-words: output-* -->

拡張機能が `output/append` で後から書き足すテキストは、画面の下に開く出力の欄に出る。
欄は拡張機能ごとに名前を持つ。
標準の拡張機能は、この欄を使わない。DAP のデバッグ対象の出力は DAP のペインの出力の区画に（[デバッグの情報のペイン](#デバッグの情報のペイン)）、エージェントの返答は ACP のペインに出る（[ACP のエージェント](#acp-のエージェント)）。
欄を開いていなければ、書き足されても画面には出ない。

| コマンド、キー | 動作 |
|---|---|
| `:output [名前]`（`:out`） | 欄を開く。名前を省くと、最後に書き足された欄を出す |
| `:outclose`（`:outc`） | 欄を閉じる |
| `<C-w>P` | 閉じていれば欄を開き、開いていれば次の欄に切り替える |
| `<C-w>z` | 欄を閉じる |
| `<C-w><PageUp>` | 欄を上へスクロールする |
| `<C-w><PageDown>` | 欄を下へスクロールする |

欄の下の行に、`[出力] dap` のように欄の名前が出る。
`:output` の後には、`|` で拡張機能のコマンドを続けられる（`:output|hello.say ...`）。
欄の動作の詳細は基本設計 6.7 の「表示のデータ」にある。

## 拡張機能の進み具合

<!-- help-words: progress.* -->

言語サーバーの読み込み、tree-sitter のパーサの用意、mise での言語サーバーの入れ込みのような、時間のかかる処理の進み具合は、編集の画面の右下に重ねて出る（オーナーの nvim の fidget.nvim の形）。
次の例は、このリポジトリの Go のファイルを開いたときの、画面の最後の行の右の端である（2026-11-21 に gopls v0.21.0 で、tmux の中で取った）。
読み込んでいる間は 1 行目の形で、読み込み終えると 2 行目の形になり、約 3 秒の後に消えた。

```text
        Loading packages... gopls: Setting up workspace ...
 Finished loading packages. gopls: Setting up workspace done
```

- 1 つの処理を 1 行にし、「本文 (百分率%) 表題 印」の形で右に寄せる。いくつも続いていれば、新しいものを下にして積む
- 続いている間は表題と印を `progress.title` の色で描き、印は `progress.running`（既定は `...`）である。終わったら `progress.done` の色と印（既定は `done`）に替わり、`progress.doneMs`（既定は 3000）ミリ秒の後に消える。失敗して終わったもの（パーサを用意できなかった、mise で入れられなかった、言語サーバーが終了した）は、`progress.failed` の色と印（既定は `failed`）になる
- 端末多重化ソフトの同じ window に複数の編集の client があるときは、その拡張機能を最後に使った client（使っていなければ、最後にキーを打った client）の画面にだけ出る
- 保存の前の整形の間のように、本体が拡張機能の応答を待っている間も出る
- 出すのは、バッファの表示領域の半分の行までである。それより多ければ古いものを出さない。幅に収まらなければ本文から削り、次に表題を削る。印は残す
- ポップアップ（ホバー、ファインダーなど）と、複数の行に広がったメッセージは、進み具合の上に出る。端末多重化ソフトのペインとポップアップの中の画面（ファイラ、ファインダー）には出ない
- 処理を知らせた拡張機能が異常で終わるか止まったら、その拡張機能の進み具合は消える。終わりを知らせない処理の進み具合は、拡張機能が止まるまで残る。消す操作は無いので、`:option.toggle progress.show` で表示ごと切る
- 進み具合は `:messages` には残らない。失敗の理由は、今までどおりメッセージの行に出る

出さないときは、設定ファイルに `"progress": { "show": false }` と書くか、実行中に `:option.set progress.show false` と打つ。
色の名前は[配色](#配色)、印の名前は[記号](#記号)にある。
拡張機能から知らせる口は、`vi-imitation --docs extensions` の `progress/report` にある。

## 窓の上端の帯

拡張機能は、編集の画面のバッファの表示領域の上の端に、何行かを重ねて描ける（オーナーの nvim の nvim-treesitter-context の窓の形）。
標準の拡張機能では、tree-sitter の拡張機能が関数とクラスの見出しを出すのに使う（[関数とクラスの見出しを窓の上端に出す](#関数とクラスの見出しを窓の上端に出す)）。本体は帯の中身を決めず、拡張機能が送った行を描く。

- 帯の行の左の、印の列と行番号の列には、行番号の列を出していれば、その帯の行に当たるファイルの行の番号が出る
- 帯はカーソルの行を隠さない。カーソルが表示領域の上の方にあると、帯の上の行から削って縮む。カーソルが最初の行にあれば出ない
- 帯の下に隠れた本文の行は、スクロールの余白（`scroll.margin`）を足さずに隠れたままにする
- ノーマルモードで帯の行を左のボタンで押すと、その帯の行に当たるファイルの行の先頭へ移る。移る前の位置はジャンプリストに残るので、`<C-o>` で戻れる。帯を作った後にファイルを書き換えた（拡張機能が帯を作り直す前の）帯の行と、行に当たらない帯の行を押したときと、インサートモードとビジュアルモードで押したときは、帯の下に隠れた本文を押したことになる
- 右端のスクロールバー、拡張機能の進み具合、ポップアップは、帯の上に出る。ポップアップやペインの中の画面には帯は出ない
- 帯を出した拡張機能が異常で終わるか止まったら、帯は消える

色の名前は[配色](#配色)の `band`、`band.linenr`、`band.bottom` にある。
拡張機能から使う口は、`vi-imitation --docs extensions` の `window/change`（見えている行の範囲とカーソルの変化の知らせ。宣言ファイルの `windowEvents` で受け取る）と `band/set` にある。
スクリプトの拡張機能からは、`server.Server` の `OnWindowChange` と `SetBand` で使える（[スクリプトの拡張機能](#スクリプトの拡張機能)）。

## タブとジャンプ

<!-- help-words: jump-older jump-newer alternate-buffer tab-next tab-prev :jumps :edit :quit :qall :buffer :bnext :bprevious :bdelete :buffers :tabmove :tab.new -->

開いたファイルは、それぞれ 1 つのタブになる。
`:e <パス>` や定義へ移動で開いたファイルは、新しいタブとしていまのタブの右に開き、元のタブも残る。
画面の一番上の行にタブの行が出る（設定の `tabline.show` で、タブが 2 つ以上のときだけにもできる。未保存のタブには `[+]`、編集を禁止したタブには `[RO]` が付く）。
タブを閉じると、そのファイルのバッファも閉じる（隠れたバッファは無い）。

| コマンド、キー | 動作 |
|---|---|
| `<Tab>` | 次のタブへ移る。最後の次は最初へ回る。`2<Tab>` は 2 つ先 |
| `<S-Tab>` | 前のタブへ移る。最初の前は最後へ回る。`2<S-Tab>` は 2 つ前 |
| `:bn`、`:bp`（`:bN`） | `<Tab>` と `<S-Tab>` と同じ。`:bn 2` のように回数を書ける |
| `:b <番号>`、`:b <名前>` | そのバッファのタブへ移る。名前は一部でよく、1 つに決まらなければ E93 になる。名前の空白は `\ ` とも書け、末尾の空白は `\ ` で書く（`:b sp\ ` は `sp ` を含む名前。Vim と同じ）。`<Tab>` で補った名前はこの形で入る |
| `<C-^>` | 直前のタブへ移る。`2<C-^>` は 2 番のバッファのタブへ移る |
| `:tabmove`（`:tabm`） | いまのタブを動かす。引数なしか `$` で末尾へ、`0` で先頭へ、`N` で N 番目のタブの後ろへ、`+N` と `-N` で右と左へ動かす（Vim と同じ） |
| `:tab.new` | 名前の無い空のバッファを、いまのタブの右の新しいタブで開く。`:w ファイル` で名前を付けて書ける。同梱の設定の例では `:tabnew` と `:tabe` でも打てる |
| `:tab.send N`、`:tab.sendall N` | いまのタブ（`:tab.sendall` はすべてのタブ）を、同じ window の別の client N のタブにする（[同じ window の複数の client](#同じ-window-の複数の-client)） |
| `:tab.split [right\|down\|left]` | いまのペインを分割し、新しいペインの client へいまのタブを移す（[同じ window の複数の client](#同じ-window-の複数の-client)） |
| `:ls`（`:buffers`） | 開いているバッファの一覧を出す。`%` はいまのタブ、`#` は直前のタブ（`<C-^>` の移り先）、`a` はどれかの client で表示しているタブ、`h` はどの client でも表示していないタブ（タブの行には残っている。隠れたバッファではない）かどのタブでもないバッファ、`+` は未保存の変更があるバッファである。別の client のタブには `[client N]` が、どのタブでもないバッファには `[タブなし]` が付く |
| `<C-o>` | ジャンプの前の位置へ戻る。別のタブへもまたがる |
| `<C-i>` | `<C-o>` で戻った位置から進む。別のタブへもまたがる。`<Tab>` はタブの移動に使うので、ジャンプを進めるには `<C-i>` を区別して送る端末を使うか、`keymap` で別のキーを `<C-i>` に割り当てる |
| `:jumps`（`:ju`） | ジャンプリストを出す |
| `:q`、`:bd` | いまのタブを閉じる。`:bd <番号>`、`:bd <名前>` は指定したバッファのタブを閉じる。未保存の変更があれば E37（`:q`）か E89（`:bd`）を出し、`!` を付けると変更を捨てて閉じる |
| `:wa` | 未保存の変更のあるバッファを、別の client のタブも含めてすべて書き出す |
| `:qa`、`:qa!` | この client のタブをすべて閉じて終わる。`:qa!` は未保存の変更を捨てる（設定 `quitAll.allClients` で、すべての client に広げられる。下を見よ） |
| `:wqa`（`:xa`） | この client のタブのうち未保存の変更のあるものを書き出してから終わる |

最後のタブを閉じると、その client（ペインの `vi-imitation`）が終わる。
client が終わると（ペインを閉じたときも）、拡張機能がその client のために開いたペイン（git 連携やレビューの拡張機能が開いた比べる元の版のペイン、ファイラなどのペイン）も閉じる。
比べる元の版のペインで、利用者が開いたタブに未保存の変更があれば、そのペインは閉じずに残し、メッセージの行に知らせる。
`:diffsplit` で開いたペインは閉じない。
タブを移るときは、未保存の変更があっても E37 を出さない（離れたタブもタブの行に残るため）。
最後のタブを閉じると server も終わるとき（同じ window にほかの client が無いとき）は、未保存の変更のある別のバッファがあれば、`:q` と `:qa` は E162 でそのバッファの名前を出し、そのタブへ移る。

見比べや拡張機能のペイン（ファイラなど）で client が複数あるときに、`:qa!` で一度に終えたいときは、設定ファイルに `"quitAll": { "allClients": true }` と書く。
`:qa`、`:wqa`、`:xa` の範囲が、同じ server に繋いだすべての client になる。

- `:qa` は、すべての client を終え、server も終える。どの client のペイン、ペインの部品、ポップアップで打っても同じである
- `!` が無ければ、すべてのバッファ（どのタブでもないバッファを含む）の未保存の変更を確かめ、あれば E37 か E162 でバッファの名前を出して閉じない。ほかの client のタブなら、その client のペインへフォーカスを移す
- `:wqa` と `:xa` は、ほかの client のタブも含めて、すべてのバッファを書き出してから終える
- `:qa!` は、ほかの client がインサートモードの途中でも終える。ほかの client が問いを出している間に打った `:qa` は、その問いに答えた後に行う（問いに答えるまで、ほかの client のキーは処理しない）
レジスターとその履歴、ドットリピート（`.`）、`;`、`@@`、マクロの記録は、タブを切り替えても引き継ぐ（`qa:bn<CR>...q` で、複数のファイルにまたがる編集を記録できる）。

### 同じ window の複数の client

tmux の同じ window（herdr の同じタブ）の別のペインで `vi-imitation` を起動すると、同じ server の 2 つ目の client になる。
client ごとに自分のタブの行を持ち、1 つのファイルはどれか 1 つの client のタブになる。

- 別の client のタブになっているファイルを `:e` や `:b` で開こうとすると、開かずに、その client のペインへフォーカスを移し、そのタブを表示する。その client が入力の途中（インサートモードなど）なら、タブは替えずにフォーカスだけを移す
- 拡張機能の結果（定義へ移動で開くファイル、メッセージ、選択肢の問い）は、その操作を打った client に出る
- レジスターとその履歴、直前の検索、マクロ、ドットリピートは client の間で共有する。あるペインでヤンクしたテキストを、別のペインで `p` で貼れる
- マクロの記録は、記録を始めた client のキーだけを記録する。記録中の表示（`recording @q`）も、その client のステータス行にだけ出る
- ジャンプリストは client ごとに持つ
- 確認の問い（`:3,1d` の範囲の入れ替えの問い、外で変わったファイルへの `:w` の問いなど）と、拡張機能の選択肢の問いは、問いを出した client にだけ出る。答えるまで、ほかの client のキーは処理しない（ほかの client には、待っていることが出る）。問いを出した client が終わったら、問いは取り下げる。
- 外部のコマンドは同時に 1 つだけ動かせる。ほかの client の実行中に `:!`、`:{範囲}!`、`:r !` を打つか、権限を上げた保存をすると E319 になる
- `:!`、`:{範囲}!`、`:r !` の外部のコマンドの実行中は、そのコマンドを打った client のキーだけを待たせる。`:{範囲}!` と `:r !` を `<C-c>` で中断できるのも、その client だけである（`:!` の `<C-c>` は端末からコマンドへ届く）
- ペインを閉じるなどで client が異常に終わったときは、その client のタブのうち未保存の変更のあるバッファを、どのタブでもないバッファとして残す。ほかの client で `:ls` で確かめ、`:b` でタブにできる

あるペインで開いたタブを別のペインへ移すには、`:tab.send N` と `:tab.sendall N` を使う。
N は送り先の client の番号で、`:ls` の `[client N]` の N である（`:tab.send <Tab>` で補える）。
ほかの client が 1 つだけなら、N を省ける。

- `:tab.send N` は、いまのタブを client N のタブにする。未保存の変更、アンドゥの履歴（送り先で `u` で戻せる）、カーソルの位置はそのまま移る
- `:tab.sendall N` は、この client のすべてのタブを、並びの順のまま client N へ送る。タブが無くなるので、この client（ペイン）は終わる
- 送ったタブは、送り先のいまのタブの右に入る。送り先のペインへフォーカスが移り、送ったタブが表示される。送り先が入力の途中（インサートモードなど）なら、タブは足すが、表示するタブは替えない
- 最後のタブを `:tab.send` で送ったときも、この client は終わる
- 見比べ（[2 つのファイルを見比べる](#2-つのファイルを見比べる)）の途中のタブを、見比べの相手の client へ送ると、見比べは終わる。ほかの client へ送ったときは続く
- 次のときは送らずに誤りを出す。`:tab.sendall` は、送れないタブが 1 つでもあれば、どのタブも送らない
  - 送り先の番号の client がいない、自分自身である。N を省いたが、送れるほかの client が無いか、2 つ以上ある
  - 送る元か送り先が、`:terminal.popup` のポップアップの中の client か、拡張機能が見比べのために開いたペイン（git 連携やレビューの拡張機能の比べる元の版のペイン）の client である
  - 送るタブが、`git commit` などが開かせて、閉じるのを待っているタブである
  - この client が、問いに答えている途中か、外部のコマンドの実行中である
  - ポップアップ（`:popup` で縮めたタブなど）の中で打った。`:tabopen` でタブへ広げてから送る

いまのタブを、新しく開くペインへ移すには、`:tab.split` を使う（tmux か herdr の中だけで使える）。

- `:tab.split` はいまのペインの右を、`:tab.split down` は下を、`:tab.split left` は左を分割し、新しいペインで client を起動して、いまのタブをその client のタブにする（`:tab.split <Tab>` で向きを補える）。未保存の変更、アンドゥの履歴、カーソルの位置はそのまま移る。名前の無いバッファ（`[No Name]`）も移せる
- フォーカスは新しいペインへ移る。左に開いたときも移る
- 新しいペインの client が繋ぐまで、タブは元のペインに残る。ペインを分割できなかったとき（ペインが狭すぎるなど）と、30 秒のうちに新しい client が繋がなかったときは、タブを動かさずに元のペインに誤りを出す
- 最後のタブを切り出したときも、元の client（ペイン）は終わらず、`:tab.new` と同じ名前の無い空のタブ（`[No Name]`）を持って残る。`<C-^>` と `<C-o>` で、切り出したタブへは戻らない。`:e ファイル` で続けて使える（`:tab.send` で最後のタブを送ったときと `:tab.sendall` は、今までどおり送った client が終わる）
- 名前の無い空のタブ 1 つだけの client でも分割する（Vim の `<C-w>v` と同じ）。空のタブが新しいペインへ移り、元の client には新しい空のタブが残る
- 新しい client が繋ぐまでの間に、そのタブを閉じたか別の client へ送ったときは、切り出しをやめ、新しいペインは閉じる
- `:tab.send` で送らない場合のうち、この client とタブに関するもの（ポップアップの中の client、拡張機能が見比べのために開いたペインの client、閉じるのを待っているタブ、問いの途中、外部のコマンドの実行中、ポップアップの中で打った）は、同じく切り出さずに誤りを出す。前に打った `:tab.split` の新しい client が繋ぐのを待っている間も、次の `:tab.split` は誤りになる

ジャンプとして記録するのは、`G`、`gg`、検索（`/`、`?`、`n`、`N`）、`%`、`{`、`}`、`:s`、`:g`、`:d`、バッファの切り替え、定義へ移動などの拡張機能による移動である。
`*` と `#` はカーソルを動かさないので記録しない（[検索の一致の色付け](#検索の一致の色付け)）。
`j` や `w` のような短い移動は記録しない。

### 2 つのファイルを見比べる

<!-- help-words: diff-next diff-prev do dp :diffsplit :diffthis :diffoff :diffupdate -->

2 つの client のタブを並べて見比べる（Vim の `vim -d` に当たる）。
見比べのための専用のタブは作らず、2 つのペインの client のタブに、それぞれ差分の色と詰め物（もう片側にだけある行の位置の `-` の行）を出す。

| コマンド、キー | 動作 |
|---|---|
| `:diffsplit <パス>`（`:diffs`） | いまのペインの右に新しいペインを開き、そこで起動した client にファイルのタブを開いて、いまのタブと見比べる。ファイルが既に別の client のタブなら、ペインを開かずにそのタブと見比べる |
| `:diffthis`（`:difft`） | 2 つの client のタブで打つと、その 2 つを見比べる |
| `:diffoff`（`:diffo`） | いまのタブの見比べを終える（相手のタブも終わる） |
| `:diffupdate`（`:diffu`） | 差分を計算し直す（ふだんは編集のたびに計算し直す） |
| `]c` | 次の差分の始まりへ移る。`3]c` は 3 つ先 |
| `[c` | 前の差分の始まりへ移る。`3[c` は 3 つ前 |
| `do` | カーソルの差分を、相手の内容で置き換える（`u` で戻せる） |
| `dp` | 相手の差分を、カーソルの差分の内容で置き換える。相手のタブが編集を禁止していれば E21 になる |

- 片方をスクロールすると、もう片方も同じ位置へそろい、カーソルも対応する行へ移る（Vim の `scrollbind` と `cursorbind`）。もう片方の client が入力の途中（インサートモードなど）なら、そろえるのは入力を終えてからになる
- 端末多重化ソフト（tmux、herdr）の外では、client が 1 つなので見比べられない（`:diffsplit` と `:diffthis` は誤りになる）
- `do` と `dp` は、Vim と同じく `d` の後の `o` と `p` として読むので、`d` の後に時間を置いてもよい。見比べていないタブでは E99 になる
- 1 つのタブは 1 つの組でだけ見比べる。見比べているタブを別のタブと見比べ始めると、前の組は終わり、前の相手の client にそのことが出る
- 差分の位置が Vim と違うことがある（基本設計 6.8）

## 囲みと行のずらし

<!-- help-words: s surround-add surround-delete surround-replace surround-delete-auto surround-replace-auto surround-delete-edges surround-replace-edges -->

囲みの操作は、vim-sandwich と同じキーで本体が持つ（要件定義 FR-73〜FR-75、FR-484〜FR-491、基本設計 4.8）。
どれもドットリピート（`.`）とマクロで繰り返せ、1 回の `u` で取り消せる。

ノーマルモードのキーは次のとおりである。

| キー | 動作 | 例（`\|` はカーソル） |
|---|---|---|
| `sa{モーションかテキストオブジェクト}{文字}` | 範囲の前と後ろに囲みを足す | `foo b\|ar` で `saiw)` → `foo (bar)` |
| `sd{文字}` | カーソルを含む最も内側のその文字の囲みを消す。`2sd(` は内側から 2 番目 | `(fo\|o)` で `sd)` → `foo` |
| `sr{前の文字}{後の文字}` | カーソルを含む最も内側の前の文字の囲みを、後の文字の囲みに替える | `"fo\|o"` で `sr"'` → `'foo'` |
| `sdb` | 文字を指定せずに、最も近い囲み（括弧、引用符、タグ）を消す。`2sdb` は 2 番目に近い囲み | `[a(b\|c)]` で `sdb` → `[abc]` |
| `srb{文字}` | 最も近い囲みを、文字の囲みに替える | `[a(b\|c)]` で `srb"` → `[a"bc"]` |

ビジュアルモードでは、選択した範囲に働く（文字単位と行単位）。

| キー | 動作 | 例 |
|---|---|---|
| ビジュアルモードの `sa{文字}` | 選択を囲む | `foo` を選んで `sa(` → `(foo)` |
| ビジュアルモードの `sd` | 選択の両端の囲みを消す。`2sd` は外側から 2 つ | `(foo)` を選んで `sd` → `foo` |
| ビジュアルモードの `sr{文字}` | 選択の両端の囲みを、文字の囲みに替える | `(foo)` を選んで `sr[` → `[foo]` |

囲みの文字は、次のように読む。

| 文字 | 囲み |
|---|---|
| `(` と `)`、`[` と `]`、`{` と `}`、`<` と `>` | 開きと閉じのどちらの文字でも同じ組を指し、空白は足さない |
| `f` | 関数の呼び出し。`sa` と、`sr` の後の文字では、関数名を聞いて `関数名(…)` にする（`a\|rg` で `saiwffunc<CR>` → `func(arg)`）。`sdf` は、カーソルのある関数の呼び出しの、名前と括弧を消す（`f(g\|(a))` → `f(a)`） |
| `F` | 引数の中にカーソルがある、関数の呼び出し（`f(\|g(a))` で `sdF` → `g(a)`）。`sa` ではただの文字 |
| `i` | 前と後ろの文字列を聞いて、囲みにする（`w\|ord` で `saiwi<b><CR></b><CR>` → `<b>word</b>`）。`sdi` は、入力した 2 つの文字列に挟まれた囲みを消す。文字列は、正規表現でなくそのまま探す |
| `I` | 直前に `i` で入力した文字列を、聞かずに使う。足した文字列と、探した文字列は別に覚える |
| `t` と `T` | HTML のタグ。`sa` ではタグを聞いて、開始タグと終了タグで囲む（`w\|ord` で `saiwtp<CR>` → `<p>word</p>`）。`sd` では、カーソルを含む最も内側のタグを消す。タグをタグに替える `sr` では、後の文字の `t` が名前だけを、`T` が全体を替える（下の「[タグで囲む](#タグで囲む)」） |
| 空白 | `sd<Space>` と `sr<Space>…` は、空白とタブの続きを 1 つの囲みとして扱う |
| それ以外 | 同じ文字で前と後ろを囲む。引用符（`"`、`'`、`` ` ``）の囲みは 1 行の中だけで探し、`\"` のように逃がした引用符を数えない |

- `sd` と `sr` の 1 つ目の `b` は、文字の `b` でなく、最も近い囲みを表す（`sdb`、`srb`）
- `sa` の前の回数は、囲む回数である。囲みの文字を回数だけ聞き、先に打ったものを内側にする（`2saiw([` は `[(foo)]`）。2 単語分の範囲を囲むときは `sa2iw(` と打つ
- 対象に検索を使うときは、パターンを `<CR>` で決めた後に囲みの文字を打つ（`aa bb cc` の先頭で `sa/cc<CR>(` → `(aa bb )cc`）。パターンが見つからなければ、囲みの文字は聞かない
- `saj(` や `saip(`、行単位の選択の `sa(` では、開きと閉じをそれぞれ独立した行として足す。引用符（`saj"`）は行にせず、最初の行の字下げの後と最後の行の末尾に足す
- 行単位の選択の `sd` は、囲みを消して空白だけになった行を、行ごと消す（`{` だけの行と `}` だけの行など）
- 関数名、文字列、タグの入力欄で `<Esc>` を押すと、何も変えない。`.` は、入力した文字列を聞き直さずに使う
- 関数名、文字列、タグの入力欄に貼り付けたテキストの改行は、末尾のものは捨て、途中のものは空白にする。貼り付けの改行では確定しない

`s` だけのキーは、ノーマルモードでもビジュアルモードでも、既定では何にも割り当てない（要件定義 1.1）。
Vim のビジュアルモードの `s`（選択を消して入力する）と同じ操作は `c` で、ノーマルモードの `s`（1 文字を消して入力する）と同じ操作は `cl` でできる。
使いたいときは、設定のキーマップで `s` を `cl`（`visual` では `c`）に割り当てる。
キーマップの展開は次のキーを待たないので、`s` を割り当てると `s` を打った時点で展開され、そのモードの `sa`、`sd`、`sr` は打てなくなる。

### タグで囲む

囲みの文字の `t` と `T` は、HTML のタグを表す（要件定義 FR-490、FR-491）。
Markdown や HTML で書き終えた文章を、後から `<details>` などで囲むときに使う。
ファイルの種類は問わない。

| すること | キー | 例（`\|` はカーソル） |
|---|---|---|
| 単語を囲む | `saiwt{タグ}<CR>` | `w\|ord` で `saiwtp<CR>` → `<p>word</p>` |
| 段落を囲む | `saipt{タグ}<CR>` | `saiptdetails<CR>` は、段落の前の行に `<details>`、後ろの行に `</details>` を足す |
| 選択を囲む | ビジュアルモードの `sat{タグ}<CR>` | `Vjsatdetails<CR>` は、2 行を囲む |
| タグを消す | `sdt` | `<p>w\|ord</p>` → `word` |
| 属性を残して、タグの名前だけを替える | `srtt{名前}<CR>` | `<p class="a">w\|ord</p>` で `srttdiv<CR>` → `<div class="a">word</div>` |
| 属性を含めて、タグの全体を替える | `srTT{タグ}<CR>` | `<p class="a">w\|ord</p>` で `srTTdiv<CR>` → `<div>word</div>` |
| タグを、ほかの囲みに替える | `srt{文字}` | `<p class="a">w\|ord</p>` で `srt(` → `(word)` |
| ほかの囲みを、タグに替える | `sr{文字}t{タグ}<CR>` | `(w\|ord)` で `sr(tp<CR>` → `<p>word</p>` |
| タグの中、タグを含む全体を選ぶ | `ist`、`ast` | `<p>w\|ord</p>` で `dist` → `<p></p>` |

タグの入力欄には、`<` と `>` を付けずに書く。
名前は、ASCII の英字で始まり、英数字と `-`、`_`、`.`、`:` が続くものだけを使える。
全角の空白で始まる入力や `<p>` のように、これに合わない入力では、何も変えない。
`details open` のように属性を続けて書くか、次の省略の書き方を使う。

| 書き方 | 開始タグ |
|---|---|
| `div.note.big` | `<div class="note big">`（ファイルの種類が `javascriptreact` か `typescriptreact` なら `className`） |
| `div#top` | `<div id="top">` |
| `a[href=x title="y z"]` | `<a href="x" title="y z">` |
| `.note` | `<div class="note">`（名前を省くと `div`） |

- 行をまたぐタグの `sdt` は、消して空白だけになった開始タグの行と終了タグの行を、行ごと消す。`saiptdetails<CR>` で足した行は、`sdt` で元に戻る。開始タグと終了タグが同じ行にあれば、行は残す
- 開始タグと終了タグは、同じ名前のものどうしで入れ子を数えて探す。大文字と小文字は区別しない。属性の途中で改行した開始タグと、属性の並びの中の `<?php … ?>` と `<%= … %>` も扱う
- 開始タグから終了タグまでの間に、同じ名前で、`>` までを読み取れない開始タグ（引用符の閉じ忘れや、文中の `<div && x` など）があると、対応が決められないので、何も変えない。カーソルが、読み取れない開始タグの要素の中にあるときも、その要素の外側のタグには働かない
- JSX の `fallback={<b>…</b>}` のように、属性の `{…}` の中に書いた要素の上では、その要素に働く。`2sdt` と打つと、外側のタグに働く
- ビジュアルモードの `sd` と `sr` は、選択の始まりと終わりが別々のタグなら、何も変えない
- `<br>` や `<img …>` のように終了タグの無いタグと、コメント（`<!-- … -->`）の中のタグは飛ばす。カーソルがコメントの中にあれば、そのコメントの中のタグを先に探す
- 文中のコードに書いた `` `<details>` `` も、タグとして数える。対応が付かずにタグが見つからないときは、何も変えない
- `sdb`、`srb`、`ib`、`ab` は、最も近い囲みがタグならタグに働く。`srb(` は `srt(` と、`srbtdiv<CR>` は `srttdiv<CR>` と同じになる
- 属性を残すのは、タグを、後の文字の `t` で替えるときだけである。ビジュアルモードの `srt{名前}<CR>` も、選択がちょうどタグの組なら同じ

### 囲みのテキストオブジェクト

<!-- help-words: inner-surround-auto a-surround-auto inner-surround a-surround inner-paren a-paren -->

オペレーターの後とビジュアルモードで、囲みの中（`i`）か、囲みを含む全体（`a`）を選ぶ（要件定義 FR-486）。

| キー | 選ぶもの | 例（`\|` はカーソル） |
|---|---|---|
| `ib`、`ab` | 最も近い囲み（括弧、引用符、タグ）。`2ib` は 2 番目に近い囲み | `[a("b\|c")]` で `dib` → `[a("")]` |
| `is{文字}`、`as{文字}` | 文字の囲み。文字の読み方は `sd` と同じ（`b` だけは、ただの文字） | `[a(b\|c)]` で `dis[` → `[]` |
| `i(`、`a(` | `(…)`（Vim と同じ） | `f("b\|c")` で `di(` → `f()` |

- Vim の `ib` と `ab` は `(…)` だけを選ぶが、ここでは種類を問わない。`(…)` だけを選ぶときは `i(` と `a(` を使う
- ビジュアルモードで重ねると、外側の囲みへ広がる（`vibib`）
- `{…}` の中は、開きのすぐ後の改行と字下げ、閉じのすぐ前の字下げと改行を除く
- 最も近い囲みに中身が無ければ、`cib` はその中への入力になる

### 囲みを色で示す

<!-- help-words: surround.highlightMs -->

足した囲みと消した囲みを、200 ミリ秒だけ色で示す（要件定義 FR-489）。
本文は先に変わっているので、示している間も続けて打てる。
時間は設定 `surround.highlightMs` で変え、`0` にすると示さない。

```jsonc
{
  "surround": { "highlightMs": 0 },
}
```

色の名前は `surround.add` と `surround.delete` である（[配色](#配色)）。
マクロの再生の中では示さない。

### 行のずらし

<!-- help-words: indent dedent indent-line dedent-line >> << -->

ノーマルモードの `>` と `<` は、次のキーを待たずに、Vim の `>>` と `<<` と同じく行をずらす（FR-76）。
`3>` は 3 行をずらし、`>>` と打つと 2 回ずれる。
`>j` のようにモーションを続けるオペレーターは無いので、範囲をずらすときはビジュアルモードで選んでから `>` を打つ。
ビジュアルモードの `>` と `<` は、ずらした後もビジュアルモードと選択の範囲を保つ（FR-77。Vim で `>gv` と打ったときと同じ）。
続けて `>` を打てばさらにずれ、`<Esc>` で抜ける。

## コメントの切り替え

<!-- help-words: comment comment-line commented-lines comment.string -->

行のコメントは、Neovim の組み込みの `gc` と同じキーで切り替える（要件定義 FR-169、基本設計 3.3）。

| キー | 操作の ID | 動作 |
|---|---|---|
| `gc{モーションかテキストオブジェクト}` | `comment` | 範囲の行のコメントを切り替える（`gcip` は段落、`gcj` は 2 行） |
| `gcc`、ノーマルモードの `<C-_>`、`<C-/>` | `comment-line` | カーソルの行のコメントを切り替える。`3gcc` は 3 行 |
| ビジュアルモードの `gc`、`<C-_>`、`<C-/>` | `comment` | 選んだ行のコメントを切り替える |
| オペレーターの後の `gc` | `commented-lines` | カーソルの行を含む、続くコメントの行（`dgc` で消す、`ygc` でヤンクする、`gcgc` でまとめて外す） |

- 範囲の行が、空白だけの行を除いてすべてコメントなら外し、そうでなければすべての行をコメントにする
- コメントの記号は、範囲の行の最も浅い字下げの後に置く。空白だけの行は、字下げと記号だけの行（`//`）にする
- 字下げの深さは、表示の幅でなく先頭の空白のバイト数で比べ、最も浅い行の字下げ（タブ文字かスペース）をほかの行にも写す。このため、タブ文字の行とスペースの行が混ざった範囲では、ほかの行の字下げの文字が変わることがある（`  a` と `\tb` の 2 行は `\t//  a` と `\t// b` になる。Neovim と同じ）
- 外すときは、`// %s` の `// ` が無くても `//` で外す（`//foo` は `foo` になる）
- アンドゥは 1 回で戻り、ドットリピート（`.`）とマクロで繰り返せる。`gcc` の後の `2.` は 2 行に働く

端末は Ctrl-/ を多くの場合 0x1f で送り、本体はこれを `<C-_>` と読む。
Ctrl-/ を区別して送る端末（CSI u）では `<C-/>` として届くので、どちらにも割り当ててある。

コメントの形は、バッファごとの設定 `comment.string`（[設定の名前の一覧](#設定の名前の一覧)）で決める。
本体のファイルの種類ごとの既定は次のとおりで、Neovim 0.12.5 の ftplugin の値と同じである。

| ファイルの種類 | `comment.string` |
|---|---|
| `go`、`gomod`、`jsonc`、`c`、`javascript`、`typescript`、`rust` | `// %s` |
| `python`、`sh`、`yaml`、`toml`、`make`、`zsh`、`fish`、`ruby`、`perl` | `# %s` |
| `markdown` | `<!-- %s -->` |
| `lua` | `-- %s` |
| `json` | 空 |

ほかの種類では、既定は空である。
`comment.string` が空のバッファで `gc` を打つと、`comment.string が空です` と知らせ、空白だけの行を空の行にするほかは何も変えない（Neovim と同じ）。
空のときのオペレーターの後の `gc` は、どの行にも当たらない（Neovim はバッファの全体を選ぶ。[vim-differences.md](vim-differences.md)）。
値は、ほかのバッファごとの設定と同じ順（[値の決まり方](#値の決まり方)）で決まる。
ファイルの種類ごとに変えるときは `fileTypeOptions` に書く。

```jsonc
{
  "fileTypes": { ".lua": "lua", ".html": "html" },
  "fileTypeOptions": {
    "html": { "comment": { "string": "<!-- %s -->" } },
    "c": { "comment": { "string": "/* %s */" } },
  },
}
```

実行中は `:set cms=#\ %s` か `:option.set comment.string # %s` で変える。
Markdown のコードの囲みの中のように、1 つのファイルに複数の言語があっても、バッファの `comment.string` を使う（Neovim はカーソルの位置の言語の記号を tree-sitter で決めるが、本体にはまだ無い）。

## 数値、日付、語の増減

<!-- help-words: increment increment-at-cursor decrement-at-cursor increment-lines decrement-lines increment-sequence decrement-sequence -->

カーソルの下か、行の右側で最も近い数値、日付、語を、`<C-a>` で増やし、`<C-x>` で減らす（要件定義 FR-477〜FR-480、基本設計 3.5）。

| キー | 操作の ID | 動作 |
|---|---|---|
| `<C-a>` | `increment-at-cursor`。ビジュアルモードでは `increment-lines` | 対象を 1（`5<C-a>` なら 5）だけ増やす。続けて打つか `.` で、同じ対象をさらに増やす。ビジュアルモードでは、選んだ各行の最初の対象を同じ量だけ増やす |
| `<C-x>` | `decrement-at-cursor`。ビジュアルモードでは `decrement-lines` | `<C-a>` と同じ対象を減らす |
| `g<C-a>` | `increment-sequence` | ビジュアルモードで、選んだ各行の最初の対象を、1 行目は 1、2 行目は 2 と、量を増やしながら増やす。`- 0` が並ぶ行は `- 1`、`- 2`、`- 3` になる。対象の無い行は数えない |
| `g<C-x>` | `decrement-sequence` | `g<C-a>` と同じ対象を、量を増やしながら減らす |

| 行（`\|` はカーソル） | キー | 結果 |
|---|---|---|
| `\|retry 3` | `<C-a>` | `retry 4` |
| `\|debug: true # 3` | `<C-a>` | `debug: false # 3` |
| `debug: true # \|3` | `<C-a>` | `debug: true # 4` |
| `\|item-9` | `<C-a>` | `item-10` |
| `\|due: 2026-12-31` | `<C-a>` | `due: 2027-01-01` |

- カーソルより左にある対象は選ばない。対象が無ければ何も変えず、マクロの再生を止める。空の行と、ビジュアルモードでは、対象が無くてもマクロの再生を続ける
- 数値は、10 進、`0x`、`0b`、`0o` を扱う。`-` は、直前が文字、数字、`_` でないときだけ負の符号と読む
- `port0` や `item-0` のように、数字の直前が文字、数字、`_` か、符号でない `-` のときは、0 より小さくしない。`x = 0` は `x = -1` になる
- 先頭が 0 の数値は、10 進のまま桁数を保つ（`007` は `008`）。`0x`、`0b`、`0o` も桁数を保ち、0 より小さくはしない
- 日付は、`2026-12-31` と `2026/12/31` の形の、実在するものだけを扱う。カーソルのある部分（年、月、日）を増減し、カーソルが日付の手前にあるときと、ビジュアルモードでは、日を増減する。区切りの上では、その右の部分を増減する
- 月と年の増減で、その月に無い日になるときは、月の最後の日にする（`2026-01-31` の月を増やすと `2026-02-28`）
- ビジュアルモードでは、選んだ範囲の中だけを対象にする。`v` で日付の一部だけを選ぶと、日付ではなく数値として増減する（`2026-12-31` の `12` だけを選ぶと `2026-13-31` になる）

語は、設定の `increment.words` に書いた組の中で、次の語（`<C-x>` は前の語）に替える。
既定の組は `true` と `false` である。
組を書くと既定の組を置き換えるので、`true` と `false` も使うなら一緒に書く。

```jsonc
{
  "increment": {
    "words": [["true", "false"], ["yes", "no"], ["on", "off"], ["debug", "info", "warn", "error"]],
  },
}
```

- 組の最後の語の次は、最初の語に戻る。回数は、組の中を進む数である
- 語の全体が一致したときだけ替える。`is_true` の `true` は替えない。`&&` と `||` のような記号の語も書ける
- 大文字と小文字の形を保つ（`True` は `False`、`TRUE` は `FALSE`）。形が、すべて大文字、すべて小文字、最初だけ大文字のどれでもない語（`tRuE`）は、設定にそのまま書いたものだけを替える
- 同じ語を複数の組に書いたら、先に書いた組を使う
- 空の配列（`"words": []`）なら、語を替えない
- 語が 2 つ未満の組、空の語、改行を含む語、組の中で重なる語は、設定の誤りとして知らせ、その組だけを使わない

Vim と違う動きは、[Vim との違い](vim-differences.md)にある。

## 選んだ行にまとめて入力する

<!-- help-words: insert-line-start append-line-end -->

ビジュアルモード（`v` と `V` のどちらでも）の `I` と `A` は、選んだ行のすべてに同時に入力する（要件定義 FR-141、基本設計 3.1）。
`I` は各行の最初の空白でない文字の前（空の行と空白だけの行では行末）から、`A` は各行の行末から入力する。
どちらも、その行でノーマルモードの `I` と `A` を打ったときと同じ位置である。

| キー（`\|` はカーソル） | 結果 |
|---|---|
| `\|foo` と `  bar` と `baz` の 3 行で `VjjI// <Esc>` | `// foo`、`  // bar`、`// baz` |
| `\|a` と `b` と `c` の 3 行で `VjjA,<Esc>` | `a,`、`b,`、`c,` |

- 打っている間から、すべての行にテキストが出る。カーソルは選んだ範囲の最初の行にだけ出る
- `<BS>`、`insert.delete-prev-word`、`insert.delete-to-line-start` のように、入力の位置から見た相対の位置を消す操作は、すべての行で同じように消す
- `insert.delete-to-line-start`（同梱の例では `<C-u>`）は、各行の先頭まで消す。入力したテキストだけでなく、もとの行の中身と字下げも消す（`  ab`、`  cd` で `VjA<C-u>X<Esc>` は `X`、`X`）。入力したテキストだけを打ち直すときは `<BS>` か `insert.delete-prev-word` を使う
- カーソルキー（`<Left>`、`<Home>` など）でカーソルを動かすと、まとめての入力を終える。それまでに入れたテキストはすべての行に残り、その後はカーソルの位置だけに入る
- カーソルが動かないとき（`A` の直後の `<End>` や、同梱の例の `<C-e>`）は、まとめての入力を続ける
- 改行（`<CR>`）、行の先頭の `<BS>`（前の行とつなぐ）、行末の `<Del>`（次の行をつなぐ）も、行をまたぐのでまとめての入力を終え、カーソルの位置だけで行う
- 端末から貼ったテキストは、打った文字と同じく 1 文字ずつ入る。改行の前まではすべての行に入り、改行の後はカーソルの位置だけに入る
- `2I` のように回数を付けると、各行で入力を繰り返す
- `<Esc>` の後の `u` は、すべての行の入力を 1 回で戻す
- `.` は、カーソルの行から同じ数の行に、同じ規則で入力し直す。行が足りなければバッファの最後の行で止めるが、次の `.` はまた同じ数の行に入れる。`V` で選んだ後なら、閉じた範囲（[折りたたみ](#折りたたみ)）を 1 行と数え、その範囲の全体に入れる
- 入力の途中に拡張機能がバッファを書き換えたとき（MCP の `edit_buffer`、ACP の書き込みなど）は、各行の入力の位置がそれぞれ編集に合わせてずれる。消された範囲や書き換えられた範囲の中（範囲の始まりより後ろ）にあった位置は無くなり、その行にはそれ以降の入力が入らない（カーソルの行を除く）

Vim では、矩形選択でないビジュアルモードの `I` と `A` は 1 か所にしか入力しない（[vim-differences.md](vim-differences.md)）。

## 編集の禁止

<!-- help-words: :readonly -->

バッファごとに編集を禁止できる（要件定義 FR-85、FR-86、FR-119、FR-120、基本設計 4.6）。
禁止中も、移動、検索、ヤンク、ビジュアルモードの選択、`:w` での保存はできる。
テキストを変える操作（`x`、`d`、`p`、`u`、`:s`、`:d` など）とインサートモードへ移る操作（`i`、`o` など）は、何も変えずに `E21: 編集を禁止したバッファは変更できません` を出す。
マクロの再生は、テキストを変える操作が断られた時点で止まる。
マクロの再生の後の `.` も断らずにマクロを再生し直すので、ポップアップやペインのキーだけを記録したマクロは、禁止中も `.` で繰り返せる。

| 禁止にする方法 | 対象 |
|---|---|
| `:readonly`（`:reado` まで省略できる） | カーソルのあるバッファ。打つたびに禁止と解除が切り替わる |
| 起動のオプション `-R`（`vi-imitation -R a.go`） | 起動の引数のファイル。`:e` で後から開くファイルは禁止しない |
| 設定の `readonlyPaths` | 並べたディレクトリの下のファイル。開いた時点で禁止にする。`/` か `~/` で始まるパスはそのディレクトリの下、`/` を含まない名前（`node_modules`）はどの階層のディレクトリの名前と一致しても当たる |

```jsonc
{
  // 開いた時点で編集を禁止にするディレクトリ。絶対パス、~/ で始まるパス、/ を含まないディレクトリの名前で書く
  "readonlyPaths": ["~/go/pkg/mod", "/usr/include", "node_modules"]
}
```

禁止中のバッファでは、ステータス行の名前の後に `[RO]` が出る（FR-87）。
印の文字と出す位置は、[見た目の設定](#見た目の設定)の `symbols` の `readonly` と `statusline` で変えられる。
`-R` と `readonlyPaths` で禁止したバッファも、`:readonly` で解けば編集できる。
禁止の前のアンドゥの履歴は残るので、解いた後に `u` で戻れる。
拡張機能の編集（`buffer/edit`）も断り、拡張機能へは誤りの応答を返す。
Vim との違い（Vim の `-R` は編集を許して保存を断る、など）は [vim-differences.md](vim-differences.md) にある。

## 外部のコマンドとエディタの中のエディタ

<!-- help-words: :! :read -->

`:!{コマンド}` は、Vim と同じく端末をコマンドに渡して動かす（要件定義 FR-80、基本設計 4.9）。
画面は代替画面に入る前の端末に戻り、コマンドの出力が出る。
コマンドが終わると `続けるには ENTER を押してください` が出る。
`<CR>`、`<Space>`、`<Esc>` で画面に戻り、それ以外のキーは画面に戻った後にコマンドとして使う（`:` ならコマンドラインに入る）。
終了コードが 0 でなければ、その前に `シェルが N を返しました` が出る。シグナルで終わったときは `コマンドが中断されました` が出る（Vim の `Command terminated`）。
`:!sh` のような対話のコマンドも使え、`<C-c>` はコマンドに届き、エディタは終わらない。

`:!` などでエディタが起動したコマンドには、環境変数 `VI_IMITATION_SOCKET`（server のソケット）、`EDITOR` と `GIT_EDITOR`（`vi-imitation` の実行ファイル）が入る（FR-82）。
このもとで `vi-imitation` を起動すると、新しい画面を作らずに、渡したファイルを `:!` を打った client のタブで開き、タブが閉じられるまで待つ（FR-83、FR-117）。
たとえば `:!git commit` では、コミットのメッセージがタブで開く。
書いて `:wq` でタブを閉じると、git がコミットを続け、終わると `続けるには ENTER を押してください` が出る。
`:!sh` の中で `git commit` を打っても同じに動く。

入れ子のエディタとして別に使いたいときは、`vi-imitation --new <ファイル>` と打つ（FR-84）。
親の server に繋がずに、渡された端末で新しいエディタが動く。

### シェルの背面へ移す

<!-- help-words: suspend -->

ノーマルモードかビジュアルモードの `<C-z>`、`:suspend`、`:stop` で、エディタを止めてシェルに戻る（FR-453）。
シェルで `fg` を打つと、画面の全体を描き直して続く。未保存の変更、レジスター、アンドゥの履歴はそのまま残る。

- `git commit` やスクリプトから起動したエディタでは、起動した側もまとめて止まり、`fg` でまとめて続く
- シェルを通さずに起動した（`tmux new-session 'vi-imitation a.txt'` など）ときは、`fg` で続けさせるシェルが無いので、止まらずに `背面へ移せません: fg で続けさせるシェルがありません` を出す（FR-454）
- 同じ window のほかの client は、止まっている間も編集と終了ができる。止まっている client のタブのファイルを開こうとすると、そのことをメッセージの行に知らせる（FR-455）。そのファイルを編集するには、止まっている client のシェルで `fg` を打つ
- ファイラなどのペインの部品とポップアップの中では使えない
- インサートモードの `<C-z>` では止まらない
- 別の操作に使うときは、設定ファイルの `keymap` で `<C-z>` に割り当てる

### コマンドをポップアップで動かす

`:terminal.popup {コマンド}` は、コマンドを端末多重化ソフト（tmux、herdr）の画面の中央のポップアップで動かす（FR-168）。
`lazygit` や `keifu-wt` のような TUI を、エディタの画面の上に開くのに使う。

```text
:terminal.popup git log --oneline
```

- コマンドは `:!` と同じに読む。`|` を含めて行末までがコマンドで、`%` などは展開しない。シェルは `:{範囲}!` と同じく環境変数 `SHELL`（無ければ `/bin/sh`）である
- 作業ディレクトリは `:!` と同じく、打った client の作業ディレクトリである
- ポップアップの幅はファインダーの窓と同じく `preview.windowWidthPercent`（既定 90）% で、高さは 80% である
- コマンドが 0 で終わるとポップアップが閉じる。0 でない終了コードで終わったときは、出力を読めるように開いたまま残し、`シェルが N を返しました` と `閉じるには何かキーを押してください` を出す。tmux でも herdr でも、どのキー（`q`、Enter、Escape など）でも閉じる。コマンドの実行中に打ったキーは捨てるので、出力を読む前には閉じない
- ポップアップが開いている間も、エディタは止まらない。コマンドが変えたファイルは、外での変更の確認（`autoread` と `checkIntervalMs`）が読み直し、ポップアップの外に見えている画面にも出る（2026-11-21 に tmux 3.6 で、ポップアップを開いたまま下のペインが描き直されることを確かめた）
- ポップアップの中のコマンドには、`:!` と違い `VI_IMITATION_SOCKET` を入れない。ポップアップの中で `vi-imitation` を起動すると、下のペインで起動したときと同じ server に繋ぎ、ポップアップの中に画面が出る（バッファとレジスターを下のエディタと共有する）
- ポップアップの中のエディタは、ペインを分けず、フォーカスも移さない（FR-354）。ファイラのペインなどペインに出すものと、ファインダーなどの中央のポップアップは、ポップアップの中のエディタの画面の中央に出る。ポップアップの中でさらに `:terminal.popup` を打つと、`:!` と同じく、その画面でコマンドを動かす。`:diffsplit` は、ポップアップの中ではペインを分けられないので断る。`:diffthis` は、下のエディタが先に `:diffthis` を打っていればその場で見比べ始め、そうでなければ相手を待たずに断る（ポップアップが開いている間は、下のエディタで `:diffthis` を打てないため）。下のエディタが開いているファイルを開くと「… は client N のタブです」とだけ出る
- ポップアップの中のコマンドの `EDITOR` と `VISUAL` は本体の隣の `vi-imitation-remote-tab`（`vi-imitation -remote-tab` と同じに動く）に、`GIT_EDITOR` は `vi-imitation-remote`（`vi-imitation -remote` と同じに動く）になる（FR-343、FR-355）。使い方は次の[ポップアップの中の道具からファイルを開く](#ポップアップの中の道具からファイルを開く)にある
- 端末多重化ソフトの外では、`:!` と同じく端末をコマンドに渡して動かし、終わると `続けるには ENTER を押してください` が出る。外で動かしたことは知らせない
- 利用者の別のポップアップが開いていて開けないときと、herdr のプラグインを登録していないとき（[herdr のプラグインを登録する](#herdr-のプラグインを登録する)）は、メッセージの行に理由を出す
- コマンドを書かないと `E471` になる

キーには、`keymap` の Ex コマンド（[keymap から Ex コマンドを呼ぶ](#keymap-から-ex-コマンドを呼ぶ)）で割り当てる。

```jsonc
{
  "keymap": {
    "normal": {
      "<Leader>gk": { "command": "terminal.popup", "args": "keifu-wt" },
      "<Leader>gl": { "command": "terminal.popup", "args": "lazygit" },
    },
  },
}
```

### ポップアップの中の道具からファイルを開く

`:terminal.popup` のポップアップの中で、道具がエディタを呼ぶと、環境変数に入れた次のどちらかが起動する（FR-342、FR-343、FR-355）。
どちらも、配布物の本体の隣に置いた symlink である。

| 環境変数 | 値 | 同じに動く起動 | 呼ぶ道具の例 |
|---|---|---|---|
| `EDITOR`、`VISUAL` | `vi-imitation-remote-tab` | `vi-imitation -remote-tab` | lazygit の `e`（`os.edit` の設定が要る。下の設定例）、`$EDITOR` を呼ぶスクリプト |
| `GIT_EDITOR` | `vi-imitation-remote` | `vi-imitation -remote` | `git commit`、`git rebase -i`、lazygit の `C` |

git は `GIT_EDITOR` を `EDITOR` と `VISUAL` より先に使う（`git-var(1)`）ので、git が呼ぶエディタは `vi-imitation-remote` になる。
開くファイルによって、次のようになる。

| 開くファイル | `vi-imitation-remote-tab`（`EDITOR`、`VISUAL`） | `vi-imitation-remote`（`GIT_EDITOR`） |
|---|---|---|
| 下のエディタがタブに持つファイル（symlink をたどった先のパスが同じファイルを含む。ハードリンクは含まない） | 下のエディタのそのタブへ移り、ポップアップが閉じる。中の道具（lazygit）も終わる。`+{行番号}` があればその行へ移る | 同じ |
| 下のエディタが開いていないファイル（無いファイルを含む） | 下のエディタの新しいタブに開いて移り、ポップアップが閉じる。中の道具も終わる | ポップアップの中にエディタの画面が出る。`:wq` でタブを閉じるとエディタが終わり、道具に戻る（git はコミットのメッセージを読んで続ける） |

`GIT_EDITOR` を分けているのは、`git commit` や `git rebase -i` がエディタの終わりを待つためである。
下のエディタで開くと、ポップアップと一緒に git も終わり、コミットが止まる。

- 下のエディタが入力の途中（インサートモード、`2d` などの打ちかけのオペレーター、回数、コマンドラインなど）でも移る。外から開かれたファイルと同じく、元のタブと開いたファイルの入力の途中の状態を、本体の既定の `<Esc>` で捨ててノーマルモードになる（`keymap` の `<Esc>` の割り当ては動かない。マクロの記録中なら `<Esc>` も記録に入る）。`keymap` の並びの途中のキー（`jk` を割り当てているときの、打った直後の `j`）は、入らずに消える
- 下のエディタが問いに答えている途中か、`:!` などの外部のコマンドやマクロの再生の待ちの途中なら、移らず、ポップアップも閉じない。`vi-imitation: a.txt は client 1 のタブですが、その client が問いに答えている途中なので移れません` のような理由を出して、0 でない終了コードで終わる。`vi-imitation-remote-tab` で下のエディタが開いていないファイルを渡したときも、同じ途中なら何も開かず、`… を client 1 のタブに開こうとしましたが、その client が問いに答えている途中なので開けません` を出して終わる
- `vi-imitation-remote-tab` に、開けないファイル（ディレクトリ、読む権限の無いファイル）を渡したときは、何も開かず、ポップアップも閉じずに、理由を出して 0 でない終了コードで終わる
- 同じ window の別のペインのエディタが開いているファイルでも、ポップアップを閉じてから、そのペインへフォーカスを移す
- 複数のファイルを渡したときは、`vi-imitation-remote-tab` は、下のエディタが開いていないものを渡した順に下のエディタのタブに開き、最初のファイルへ移る。`vi-imitation-remote` は、すべてを下のエディタが開いていれば最初のファイルへ移り、1 つでも開いていなければ、ポップアップの中で開く（下のエディタが開いているものは空のタブになる。今までどおり）
- 閉じるのは、`:terminal.popup` が開いたポップアップだけである。tmux の `display-popup` を自分で書いたキーなどで開いたポップアップの中で `vi-imitation -remote` を呼んだときは、下のエディタのタブを移るだけで、ポップアップは残る。そのポップアップの中では下のエディタが分からないので、`vi-imitation -remote-tab` も `-remote` と同じに動く（下のエディタが開いていないファイルはポップアップの中で開く）
- **エディタの終わりを待つ道具に、下のエディタで開くファイルを渡すと、編集を待てない**。`vi-imitation-remote-tab` と `vi-imitation-remote` は下のエディタに移ってすぐ終わり、ポップアップと一緒に道具も終わるためである
  - `EDITOR` を読んでエディタの終わりを待つ git 以外の道具（`crontab -e`、`kubectl edit` など）をポップアップの中から呼ぶと、下のエディタで開いた時点で道具が先へ進んで終わり、下のエディタで編集した結果は道具に戻らない。こうした道具は、ポップアップの外か `:!` の中で呼ぶ（`:!` の中のエディタは待つだけの client になり、タブを閉じるまで道具を待たせる。[外部のコマンドとエディタの中のエディタ](#外部のコマンドとエディタの中のエディタ)）
  - 下のエディタが `.git/COMMIT_EDITMSG` のタブを開いたまま、ポップアップの中で `git commit` を打つと、git は空のメッセージでコミットをやめる。下のエディタのそのタブを閉じてから打つ
- `EDITOR` などの値は `vi-imitation-remote-tab`（`vi-imitation-remote`）の絶対パスの 1 語で、シェルで読む道具（git）でも、値を 1 つの実行ファイルとして呼ぶ道具（Python の `subprocess.call([os.environ["EDITOR"], path])` など）でも起動できる。配布物のパスに空白があるときは、git が読めるように引用で囲むので、後者では起動できない
- `make build` の `bin/` にも `vi-imitation-remote` と `vi-imitation-remote-tab` を置く。`go run` と `go install` の本体には無いので、値は `<本体の絶対パス> -remote-tab`（`-remote`）になり、シェルで読む道具だけが起動できる
- ポップアップの外でも `vi-imitation -remote <ファイル>` は使える。別のペインの client が開いているファイルなら、そのペインへフォーカスを移して終わる。ポップアップの外の `vi-imitation -remote-tab` は `-remote` と同じに動く

lazygit は、既定では `EDITOR` を使わない。
PR #505 のレビュー（2026-12-02、lazygit v0.44.1）で、`os.edit` を書かずに `e` を押すと、`EDITOR` などが `vi-imitation-remote` でも `vim -- <ファイル>` が起動した（lazygit は、エディタの名前から既知のプリセットを選び、知らない名前なら `vim` のプリセットにする）。
このため lazygit では、設定（`~/.config/lazygit/config.yml`）の `os.edit` などにエディタを書く**必要がある**。

```yaml
os:
  edit: 'vi-imitation-remote-tab -- {{filename}}'
  editAtLine: 'vi-imitation-remote-tab +{{line}} -- {{filename}}'
  editAtLineAndWait: 'vi-imitation-remote +{{line}} -- {{filename}}'
  editInTerminal: true
```

- `edit` と `editAtLine`（`e` などでファイルを開く）は `vi-imitation-remote-tab` にする。下のエディタが開いていないファイルも、下のエディタのタブに開いてポップアップが閉じる
- `editAtLineAndWait` は `vi-imitation-remote` に残す。lazygit v0.44.1 のソース（`pkg/gui/controllers/staging_controller.go`）では、ステージングの画面で hunk を一時ファイルに書いてエディタで開き、エディタが終わった後にその中身を読み戻して当てる呼び出しにだけ使う。下のエディタで開くと、終わりを待てずに lazygit も終わる
- `editInTerminal` は `true` のままにする。lazygit v0.44.1 は、`false` だとエディタのコマンドを端末を渡さずに動かす（`pkg/gui/controllers/helpers/files_helper.go` の `callEditor`）。`vi-imitation-remote-tab` も `vi-imitation-remote` も端末の無いところでは起動しない（下のエディタへ渡すだけのときも、ポップアップの外で開くときも）ので、端末を渡させる
- `C`（コミット）は `git commit` を呼ぶので、`GIT_EDITOR` の `vi-imitation-remote` が起動し、メッセージはポップアップの中で書く

PR #505 のレビュー（2026-12-02、lazygit v0.44.1）では、3 つとも `<本体> -remote` の値の設定で、`e` と `C` が動くことを確かめた。
`vi-imitation-remote-tab` の値では、lazygit 本体で確かめていない。

`PATH` に本体だけを置いていて隣の symlink が無ければ、`vi-imitation-remote-tab` を `vi-imitation -remote-tab` に、`vi-imitation-remote` を `vi-imitation -remote` に読み替えて書く（lazygit は値をシェルで読む）。

起動の引数の先頭の `+{行番号}` は、`-remote` に限らず、最初のファイルのカーソルをその行の最初の空白でない文字に置く（FR-344。Vim の `+N` と同じ）。
`+` だけなら最後の行に置く。
`+{行番号}` の直後の `--` は読み捨てる。
`+` で始まる名前のファイルは、Vim と同じく `--` の後に書く（`vi-imitation -- +plus.txt`）。`--` の前に書くと誤りになる。

### 権限の足りないファイルの保存

<!-- help-words: :write -->

権限の足りないファイル（`/etc/hosts` など）への `:w` は、`権限を上げて書き込みますか (y/n)?` と問う（FR-79）。
シンボリックリンクなら、問いにはたどった先のパスが出て、先のファイルへ書く。
ファイルには書けて、ディレクトリにだけ書き込みの権限が無いときは、問わずにそのまま書く（Vim と同じ）。
`y` で答えると、画面を一時的に通常の端末へ戻し、`sudo tee <パス>` にバッファの中身を渡して書き込む。
パスワードは `sudo` が端末から直接聞き、エディタはパスワードを読まない。
書き込めたら、バッファは保存済みになる（`:wq` なら続けてタブを閉じる）。
書き込む先のディレクトリが無く、権限が足りずに作れないときも同じく問い、`sudo mkdir -p <ディレクトリ>` で作ってから書き込む（FR-116）。

`sudo` の代わりに使うコマンドは、設定の `elevateCommand` で変えられる。
値はコマンドと引数の配列で、この後に `tee <パス>` か `mkdir -p <ディレクトリ>` を付けて、シェルを通さずに起動する。

```jsonc
{
  "elevateCommand": ["doas"]
}
```

`doas` も、標準入力がパイプのときにパスワードを端末から読むことを、OpenDoas のソースで確かめた（[基本設計 4.7](basic-design/04-07-save-directory-permission.md#47-保存の先のディレクトリと権限の不足)）。
実物の `doas` では動かしていない。

## レジスターと履歴

<!-- help-words: " delete delete-char delete-char-before delete-to-line-end delete-lines change change-to-line-end change-lines substitute-line yank yank-line yank-lines yank-to-line-end put-after put-before :delete -->

レジスターの名前は、`a`〜`z`、`_`、名前の省略の 3 種類だけである（要件定義 FR-50）。
Vim の数字のレジスター（`"0`〜`"9`）、`"-`、`""`、`".`、`":`、`"+`、`"*`、`"/` などは無い。
無い名前を指定した操作（`"0p`、`"+yy`、`q1`、`@-`）は、何もせずに `E354` をメッセージの行に出す。

ヤンクと削除で書いたテキストは、レジスターの履歴に新しい順に積む（FR-51）。
名前を省略した `p` と `P` は、履歴の先頭（最後に積んだもの）を貼る。
貼っても履歴の順は変わらない。

| 操作 | 名前付きのレジスター | 履歴 |
|---|---|---|
| `yw`、`yy` など、名前を省略したヤンク | 変えない | 先頭に積む |
| `dw`、`x`、`cw`、`:d` など、名前を省略した削除と変更 | 変えない | `deleteToHistory` が真（既定）なら先頭に積む。偽なら何もしない |
| `"ayw`、`"add` など、名前を指定した書き込み | `a` に書く | 書いた内容を先頭に積む |
| `"Ayw` など、大文字での追記 | `a` に追記する | 追記した後の `a` の内容全体を先頭に積む |
| `"_dd` など、`_` を指定した操作 | 変えない | 変えない |
| `qa`〜`q` のマクロの記録 | `a` に書く（`qA` は追記） | 変えない |
| ビジュアルモードでの端末からの貼り付けで置き換えたテキスト | 変えない | 変えない |

履歴の件数と、1 件あたりの最大の大きさは、設定ファイルの `registers` で変えられる（FR-52、FR-53）。

```jsonc
{
  "registers": {
    // 履歴の件数。超えたら最も古いものから捨てる。1 以上 10000 以下（既定 100）
    "historySize": 100,
    // 履歴に積む 1 件の最大のバイト数。1 以上（既定 1048576 = 1 MiB）
    "maxEntryBytes": 1048576,
    // 名前を省略した削除と変更を履歴に積むか（既定 true）
    "deleteToHistory": true,
    // 履歴の先頭をホストのクリップボードへ送る手段。"osc52" か "off"（既定 "osc52"）
    "clipboard": "osc52",
  },
}
```

`maxEntryBytes` を超えたテキストは履歴に積まず、積まなかったことをメッセージの行に出す。
そのテキストは、次に履歴に積むまでの間だけ、名前を省略した `p` で貼れる。
名前を指定した書き込み（`"ayG`）は、大きさによらずそのレジスターに書く。

### ホストのクリップボードへの送り出し

`clipboard` が `"osc52"`（既定）なら、履歴の先頭が変わるたびに、その内容を OSC 52 の制御シーケンスで端末へ送る（FR-56）。
端末が OSC 52 に対応していれば、ホストのクリップボードに入る。
SSH の先で動かしても、手元の端末のクリップボードに入る。
行単位のテキスト（`yy`、`dd`）は、最後に改行を付けて送る。
`maxEntryBytes` を超えて履歴に積まなかったテキストは送らない。
base64 にして 1,000,000 バイト（元のテキストでおよそ 750,000 バイト）を超えるテキストも送らず、送らなかったことをメッセージの行に出す（仮の上限。tmux 3.4 は base64 で 1 MiB を超える OSC 52 を黙って捨てる）。
貼り付けと `"_` への書き込みは履歴の先頭を変えないので、送らない。

ホストのクリップボードは読まない。
ホストでコピーしたテキストは、端末の貼り付け（bracketed paste）で入れる。

tmux の中で動かすときは、tmux の `set-clipboard` を `on` にする。
tmux は、`on` のときに OSC 52 を受け取って tmux のバッファに入れ、外側の端末のクリップボードにも入れようとする（外側の端末の terminfo に `Ms` があるとき）。
既定の `external` では、tmux の中のアプリケーションが送った OSC 52 を受け付けない（tmux 3.4 の man の `set-clipboard`）。

```sh
# ~/.tmux.conf
set -g set-clipboard on
```

送ったテキストが tmux に届いたかは、`tmux show-buffer` で確かめられる。

### 履歴の一覧から貼る

<!-- help-words: :registers -->

`:registers`（`:reg`）で、履歴と名前付きのレジスターの一覧を、画面の上の端に浮かべる窓に出す（FR-54）。
窓の行は、上から履歴の項目を新しい順に、続けて中身のある名前付きのレジスターを `a` から順に並べる。
各行は、番号（履歴）か `"a` の形の名前、種類、テキストの 1 行目の順に並ぶ。
種類は、行単位なら `l`、文字単位なら `c` で、2 行以上にわたるテキストなら `l+2` のように 2 行目以降の行数を続ける。
画面が小さく窓を描けないとき（バッファの表示領域が 2 行に満たないとき）は、窓を開かずにメッセージの行に知らせる。

| キー | 動作 |
|---|---|
| `j`、`<Down>` | 次の項目を選ぶ |
| `k`、`<Up>` | 前の項目を選ぶ |
| `<CR>` | 選んだ項目を、`p` と同じくカーソルの後に貼って窓を閉じる |
| `<Esc>` | 貼らずに窓を閉じる |

他のキーは、窓を出している間は捨てる。
選んで貼った履歴の項目は、履歴の先頭へ移る。
その後の `p` と `.` は、同じテキストを貼る。
名前付きのレジスターを選んだときは、`"ap` と同じく貼り、履歴の順は変えない。

マクロの中に `:reg<CR>` を記録しても、窓での選択（`j`、`<CR>` など）は記録されない。
再生すると、`:reg<CR>` の後に記録したキーを先に実行し、窓は再生が終わってから開く。

キーで開きたいときは、設定ファイルの `keymap` で割り当てる。

```jsonc
{
  "keymap": {
    "normal": {
      "<Space>r": ":registers<CR>",
    },
  },
}
```

### 貼った直後に履歴の別の項目へ貼り直す

<!-- help-words: put-older put-newer put-after put-before -->

`p`、`P`、一覧からの貼り付けの直後に `<C-p>` を打つと、貼ったテキストを、履歴の 1 つ古い項目に置き換える（FR-55）。
続けて打つと、さらに古い項目に置き換える。
`<C-n>` は新しいほうへ戻る。
`3<C-p>` のように回数を付けると、その数だけ進む。

- 置き換えは、元の貼り付けと同じ位置に、同じ向き（`p` か `P`）と同じ回数で入れる
- 置き換えは、元の貼り付けとアンドゥの 1 単位にまとまる。`u` の 1 回で、貼り付けの前に戻る
- 置き換えても、履歴の順は変わらない
- いま貼っているテキストと同じ内容の項目は飛ばす。`"ayiw` は `a` と履歴の先頭に同じテキストを書くので、その後の `"ap` の直後の `<C-p>` は、履歴の 2 番目に置き換える
- `"ap` の直後の `<C-p>` は、履歴の先頭（`a` と同じ内容なら、その次）に置き換える。そこから `<C-n>` を打つと、`a` の内容に戻る
- 置き換える項目が貼り付けの上限（64 MiB）を超えるときは、元の貼り付けを残したまま、メッセージの行に知らせる
- 貼り付けの後に別の操作（カーソルの移動、`u`、ヤンクなど）を挟むと、`<C-p>` と `<C-n>` は何もしない
- 履歴の端で打っても何もしない。反対の向きのキーは続けて使える
- `.` は、置き換えた後も元の貼り付け（`p` なら履歴の先頭を貼る）を繰り返す

### マクロの中の特殊キー

<!-- help-words: q @ -->

`qa`〜`q` で記録したマクロは、Vim と同じく、テキストとして `"ap` で貼って書き直し、`"ay$` などで取り込み直せる（FR-05）。
文字として書けないキー（`<Del>`、矢印キー、`<Home>`、F キー、マウスの出来事、修飾キーの付いたキー）は、レジスターの中に、本文の文字として現れない内部の列で入る（FR-350）。
貼ると、その列はバッファに 0x80 で始まるバイトとして入り、画面では `<80>kD` のように見える。

| 記録したキー | 貼ったときの見え方 |
|---|---|
| `<Del>` | `<80>kD` |
| `<Up>`、`<Down>`、`<Left>`、`<Right>` | `<80>ku`、`<80>kd`、`<80>kl`、`<80>kr` |
| `<Home>`、`<End>` | `<80>kh`、`<80>@7` |
| `<F1>`、`<F10>`、`<F13>` | `<80>k1`、`<80>k;`、`<80>F3` |
| `<C-Left>`（修飾キーの付いたキー） | `<80><fc>^D<80>kl` |
| `<M-x>` | `<80><fc>^Hx` |
| `<Esc>`、`<CR>`、`<Tab>`、`<BS>`、`<C-r>` | `^[`、`^M`、タブ、`^H`、`^R`（今までと同じ制御文字） |

`<80>` の 4 列は 1 バイトの 1 文字で、Vim と同じくカーソルが乗れ、`x` の 1 回で消える（`l`、`w`、`e`、`f` なども 1 文字として数える）。
`<80>kD` は `<80>`、`k`、`D` の 3 文字なので、1 つのキーを丸ごと消すには `<80>` の上で `3x` を打つ。
その列の一部を消したり書き換えたりすると、取り込み直したマクロでは別のキーか文字になる。
キーを足したいときは、`<80>kD` を打つのでなく、記録し直すか、記録したマクロの別の場所から `<80>` の上で `3yl` などで写す。
本文に `<Del>` と書いた行を取り込んだマクロは、`<Del>` の 5 文字を文字として打つ（Vim と同じ）。

列を含む行を貼ったバッファは、ほかの不正な UTF-8 を含むバッファと同じく、拡張機能へ送らなくなる。
このため、そのバッファの tree-sitter の色と言語サーバーの働きが、知らせなしに止まる（色はファイル全体で消える）。
貼った行を消すか `u` で戻すと送り直し、色も戻る。
知らせが出ないのは、不正な UTF-8 を含むバッファの今までの扱いである。

特殊キーを含むレジスターは、`"ap` か `:registers` の一覧の窓から貼る。どちらもバイトを保つ。
拡張機能の一覧（ファインダーの `:finder.registers`）では、0x80 などのバイトが `�`（U+FFFD）に置き換わり、選んで貼ると置き換わった中身が知らせなしに本文に入る。そこから取り込み直しても元のキーには戻らない。
ホストのクリップボードへ送るとき（貼った行をヤンクしたとき）も、同じく `�` に置き換わる。

## ポップアップ

<!-- help-words: popup-focus -->

ホバーの説明、「ポップアップで見る」の写し、ヘルプ、キーの一覧、拡張機能が出す一覧は、画面の上に浮かべたポップアップに出る（FR-68）。
ポップアップの中身はバッファなので、フォーカスを入れると `j`、`k`、`<C-d>`、`/`、`y` などのノーマルモードのキーが効く。
`q` は、ヘルプとキーの一覧では閉じるキーで（[ヘルプとキーの一覧](#ヘルプとキーの一覧)）、ほかのポップアップの中ではマクロの記録である。
ホバー、写し、ヘルプ、キーの一覧のバッファは編集できない（[編集の禁止](#編集の禁止)）。

置き場所は 2 つある。

| 置き場所 | 出るもの | フォーカス |
|---|---|---|
| カーソルの近く | ホバー、「ポップアップで見る」の写し、診断の一覧、[診断のポップアップ](#診断のポップアップ) | 入っていない。次のキーかカーソルの移動で閉じる。`<C-w>w` で入れる |
| 画面の中央 | ヘルプ、キーの一覧、`:popup` で縮めたタブ、`:ext sync` の内訳 | 開いたときから入っている。閉じるまで外れない |

フォーカスの入ったポップアップでは、次のキーとコマンドが使える。

| キー、コマンド | 動作 |
|---|---|
| `<Esc>`（ノーマルモード） | ポップアップを閉じる |
| `q`（ヘルプとキーの一覧のノーマルモード） | ポップアップを閉じる。マクロを記録している間は、閉じずに記録を終える |
| `<C-w>w` | カーソルの近くのポップアップから元のタブへ戻る。ポップアップは残り、もう一度 `<C-w>w` で入る |
| `<CR>`（一覧） | カーソルの行の項目を選ぶ |
| `:tabopen`（`:tabop`） | ポップアップのバッファをタブへ広げる。写しなら、本物のファイルを開いて移動先へ移る |
| `:q` | ポップアップを閉じる |

`:popup`（`:popu`）は、カーソルのあるタブを中央のポップアップへ縮める（FR-70）。
縮めたタブは、ポップアップの中で通常どおり編集でき、未保存の変更もそのまま残る。
`:tabopen` でタブへ戻し、`<Esc>` で閉じるとタブの並びへ戻る。
タブが 1 つだけのときは縮められない。

tmux と herdr の中では、中央のポップアップを端末多重化ソフトのポップアップ（tmux の `display-popup`、herdr のプラグインのポップアップ）に出す（FR-67）。
ポップアップの中では本体が部品だけを描き、打ったキーは、ポップアップを開いたペインの client の操作になる。
端末多重化ソフトの外と、端末多重化ソフトのポップアップを開けなかったとき（herdr のプラグインを登録していないなど）は、エディタの画面の中央に描き、開けなかった理由をメッセージの行に出す。

拡張機能は、一覧や木を端末多重化ソフトのペインに開ける（`pane/open`。FR-115）。
ペインは、拡張機能へ最後に問い合わせたペインを分割して開き、中のキーと選んだ項目は、そのペインの client の操作になる。
拡張機能は、ペインを元のペインの右、下、左のどれに開くかを選べる（左は拡張機能 API の 0.35.0 から。FR-391）。
拡張機能は、ペインの分割が終わるまで応答を待たせ、続けて開くペイン（見比べの版など）と分割が混ざらないようにできる（拡張機能 API の 0.36.0 から。FR-392）。
拡張機能は、割るペインを、そのペインで開いているバッファで指定できる（拡張機能 API の 0.37.0 から。FR-393）。見比べの最中に、比べる元の版のペインの左に木を開くときなどに使う。フォーカスを移さない指定なら、フォーカスはカーソルのあるペインに残る。
拡張機能は、ペインの大きさを、割るペインに対する百分率のほかに、部品を描く範囲の桁数か行数でも指定できる（拡張機能 API の 0.40.0 から。FR-411）。百分率と併せたときは百分率を、百分率が無いときは半分を上限にする。tmux と herdr app で効き、herdr では効かない。herdr app では、指定より小さく開かないよう、1〜2 桁（行）大きく開くことがある。ただし herdr app では、指定が上限ちょうどか上限を超えるときは上限より 1 桁（1 行）小さく、また上限を 1 桁（1 行）超えて開くことがある（百分率だけで指定したときも、上限の前後に同じだけずれる）。
ペインの中の `<Esc>` はペインを閉じない。閉じるには、ペインの中で `:q` を打つか、端末多重化ソフトでペインを閉じる。
端末多重化ソフトの外では、ペインに代えて画面の中央のポップアップに出し、`<Esc>` で閉じる（FR-123）。
拡張機能は、端末多重化ソフトの中でもペインに代えて中央のポップアップに出すことと、中央のポップアップで項目を選んだら閉じることを指定できる（FR-147。[ファイラ](#ファイラ)の `<Space>e`）。

拡張機能は、複数の画面を 1 つのペインかポップアップに重ね、最初の行の見出しの行で切り替える部品（切り替えの部品。FR-269）も出せる。
見出しの行には、子の名前と、その子へ直に切り替えるキー（`[S]` の形）が並び、選んでいる子の名前を目立たせる。
部品の中のノーマルモードで `]v`、`[v` を打つと次、前の子へ（回数の数だけ進み、端で折り返す）、`]V`、`[V` を打つと最後、最初の子へ切り替わる（操作の ID は `view.child-next`、`view.child-prev`、`view.child-last`、`view.child-first`。[操作の ID](#操作の-id)）。
子のキーを打つか、見出しの行の子の名前をマウスで押しても切り替わる。
拡張機能が宣言していれば、部品の中の `<Tab>` と `<S-Tab>` でも切り替わる（エディタの側の `<Tab>` と `<S-Tab>` はタブの移動のまま）。
子を切り替えても、それぞれの子のカーソル、スクロール、木の開閉、入力の行の中身は残る。子へ来たときは、どの子もノーマルモードである。
`3<Tab>` のように回数を付けると、回数の数だけ子が進む。
ペインが狭いと、選んでいない子の見出しはキーの添え字を省き、名前を切り詰めて `…` を付けて、すべての子を並べる。
それでも収まらないときと、切り詰めた名前が同じになって見分けられないときは、選んでいる子の周りだけを出し、隠れた子のある側に `<` と `>` を出す。

### herdr のプラグインを登録する

herdr の中で中央のポップアップとペインを開くには、配布物の `herdr-plugin/` にある同梱のプラグインを、herdr に 1 回登録する。

```sh
herdr plugin link dist/vi-imitation-<コミット>-<OS>-<アーキテクチャ>/herdr-plugin
```

登録していないと、herdr の中でもエディタの画面の中央に描き、メッセージの行に「herdr のプラグインを登録してください」と出す。
プラグインは、本体が起動を頼んだコマンドを動かすだけで、本体の実行ファイルの場所を持たないので、配布物を入れ替えても登録し直さなくてよい。
外すときは `herdr plugin unlink vi-imitation` を打つ。

### herdr app に mod を入れる

herdr app（GUI の herdr）の中では、本体がペインを直に割れない。
見比べ（`:diffsplit`、拡張機能の見比べ）と拡張機能のペインは、配布物の `herdr-app-mod/` にある mod に割らせる。
mod は、herdr app の設定のディレクトリの `mods/vi-imitation/` に、`main.js` と `mod.json` を写して入れる。
herdr app が別のマシンで動き、SSH でこのマシンにつなぐときは、herdr app の動くマシンの側に写す。

```sh
# herdr app の動くマシンで打つ。<host> は vi-imitation の配布物のあるマシン
mkdir -p ~/.config/herdr-app/mods/vi-imitation
scp '<host>:<配布物>/herdr-app-mod/*' ~/.config/herdr-app/mods/vi-imitation/
herdr-app check ~/.config/herdr-app/mods/vi-imitation
```

mod は、herdr app のレイアウトに置いた mod のブロック（`content.mod` が `vi-imitation` のブロック。以下、mod の帯）の中で動き、ペインを割る依頼を探す（依頼のあった後の 30 秒は 0.5 秒ごと、ほかは 2 秒ごと）。
mod の帯は、文字も背景も描かない（#619）。
mod は処理した件数と誤りを帯に出さない。
ペインを割れなかったときの理由は、エディタのメッセージの行と記録（`--log`）に出る（中央のポップアップを窓に出せなかったときの扱いは後に書く）。
mod の側の誤りは、後に書く mod の記録（`herdr-app-mod.log`）で調べる。

表示しているレイアウトに mod の帯が無いと、mod は動かず、ペインを割れない。
このときエディタのメッセージの行には、「表示中のレイアウトに mod のブロックが無いか」を含む誤りが出る。
herdr app は、mod のフォルダーを初めて見たときに、そのとき表示しているレイアウトに 1 回だけ mod の帯を置く（`mod.json` の `place` が `bottom`、`size` が 22。何も描かない空きになる）。
その後、mod の帯を置くかはレイアウトが決める。
ただし herdr の版のレイアウト（`main`、`terminals`、`win98`）は、herdr app の起動のたびに丸ごと置き換わる。
このため、herdr の版のレイアウトに自動で置かれた mod の帯は、消えることがある（2026-12-13 に、オーナーの herdr app の `main` から mod の帯が消えていた。herdr app の更新で `main` ごと置き換わったと見ている）。
herdr の版のレイアウトを手で書き換えても、次の起動で `<名前>-edited` に移され、herdr の版に戻る。
そこで、`layout.clone` で複製したレイアウトに mod の帯を置いて使う。
複製したレイアウトは利用者のもので、herdr app の更新で置き換わらない。

```sh
# herdr app の動くマシンで打つ。herdr の版の main を my-main という名前で複製する
herdr-app do layout.clone '{"name":"main","as":"my-main"}'
```

Windows の PowerShell で打つときは、`"` をエスケープする。

```powershell
herdr-app do layout.clone '{\"name\":\"main\",\"as\":\"my-main\"}'
```

herdr app の文書（herdr app が設定のディレクトリに書く `AGENTS.md`）によると、レイアウトは設定のディレクトリの `layouts/<名前>.json` に 1 つずつ置かれ、`layout.clone` は複製した後にその複製へ切り替える。
このため、複製の直後に切り替えの操作は要らない（ほかのレイアウトから戻るときは `layout.switch`。この 2 点は実物では確かめていない）。
上の例なら、複製は `~/.config/herdr-app/layouts/my-main.json` になる。

複製したレイアウトのファイルで、mod の帯（`content.mod` が `vi-imitation` のブロック）を 1 つだけにし、その高さを 0 にする。

- 複製の中に mod の帯が既にあれば（herdr app が自動で置いた帯が複製元に残っていたとき）、足さずに、その `size` を `{ "px": 0 }` にする
- 無ければ、column の子に次のブロックを 1 つ足す（オーナーは、`main` の複製の `work` の column に足した）

```json
{ "id": "vi-imitation", "type": "block", "size": { "px": 0 }, "content": { "mod": "vi-imitation" } }
```

mod の帯が 2 つ以上あると、mod は中央のポップアップの窓の置き場所を mod の帯の幅から決めない（記録の `diag.pos.bands` が 2 以上になる。後に書く窓の置き場所）。

高さ 0 の mod の帯は画面に見えないが、mod は動く（2026-12-13 にオーナーの herdr app で、高さ 0 の帯でペインの分割と中央のポップアップが動くことを確かめた）。
mod の帯は、隠す（`hidden`）のではなく、高さを 0 にする。
herdr app の文書には、mod は最初に表示されたときに動き始め、その後はブロックがレイアウトにある限り、隠れていても動き続けるとある。
このため、起動のときから隠れている mod の帯では、mod が動き始めないと見込んでいる（実物では確かめていない）。
別のレイアウトに替えて使うときは、そのレイアウトにも mod の帯を置く。

2 台の PC の herdr app から同じマシンにつなぐときは、両方に mod を入れてよい。
ペインの分割と、ペインの幅の変更（拡張機能の `pane/resize`）の依頼は、どちらか 1 つの mod だけが処理する（#793）。
両方の PC に、この動きに対応した mod を入れる。片方の mod が古いままだと、同じ依頼を両方が処理して、ペインが 2 つ割れることがある。
中央のポップアップの依頼は、両方の mod がほぼ同時に受けると両方が処理し、両方の画面に窓が出る。
フォーカスを新しいペインへ移す分割（見比べなど）を、使っていない PC の mod が処理すると、使っている PC のフォーカスは新しいペインへ移らない。
この動きは偽の `herdr` で確かめたもので、実物の 2 台では確かめていない。
mod は、herdr app につないだマシンで `hc` を動かす。
そのマシンで `hc` を動かせないと、そのマシンを 30 秒探さない。
誤りは帯に出さない（#619 より前は、帯にマシンの名前と `hc ls:` の誤りを出していた）。そのマシンで mod の記録を取っていれば、`kind` が `hc` の行に残る。
herdr app の中でも、中央のポップアップ（`:terminal.popup`、拡張機能の一覧やヘルプなど）は、tmux と herdr と同じく画面の中央の窓に出る（#452）。
窓は中のコマンドが終わると閉じる（`:terminal.popup` で 0 でない終了コードのときは、何かキーを押すと閉じる）。
窓が出るまでは、ポップアップはエディタの画面にも出ない。
窓を出せなかったときだけ、エディタの画面の中に描いて理由を出す。
窓の大きさは、tmux と herdr と同じく画面の大きさに対する百分率（ファインダーなどは幅 90%、高さ 80%）である（#473）。
ただし herdr app は画面の大きさを mod に教えないので、mod が、これまでに見たペインの桁と行と、前に出した窓の中の桁と行から画面の大きさを見積もる。
mod が桁と行を知っているのは、vi-imitation が動いていて mod に頼みごとをしたペインだけである。
mod は、どのタブも同じ大きさで描かれると見て、タブをまたいで見た最も大きいペインを画面の大きさとして覚える。
全画面のタブで vi-imitation を 1 回使った後は、左右か上下に割ったタブから開いても、全画面から開いたときと同じ大きさの窓になる。
全画面のタブをまだ見ていないときは、mod には割ったペインの並びが分からないので、割ったペインの幅と高さのそれぞれ最も大きいものを画面の大きさと見て、窓は小さめになる（左右に半分ずつ割ったなら、画面の幅を半分と見る）。
herdr app の窓の最大化か全画面を切り替えたとき、画面が小さくなったと分かったとき、窓が画面に収まらずに切り詰められたときは、覚えた大きさを捨てて見積もり直す。
2 つに割ったタブでは、mod は窓を出した後にもう 1 つのペインの桁と行を取り直し、並び（左右か上下か）から画面の大きさを決め直す。
このため、割ったタブのまま herdr app の窓を横だけか縦だけ小さくすると、次の 1 回は前の大きさで開き（画面からはみ出すことがある）、その次から小さくした画面に合う。
ただし、もう 1 つのペインの桁と行を取り直せないとき（そのペインが別のマシンの端末のとき、`hc get` が桁と行を返さないとき）はこの限りでなく、herdr app が窓を切り詰めれば次の 1 回で、切り詰めなければペインが 1 つのタブから開くか最大化を切り替えるまで、前の大きさで開き続ける。
文字の大きさを変えたときも、次の 1 回は前の大きさで開き、その次の 1 回を 960 × 600 ピクセルで開いて測り直し、その次から合う。
3 つ以上に割ったタブだけを使っている間に、最大化を切り替えずに herdr app の窓を小さくすると、窓が画面に収まらずに切り詰められるまで、前の大きさで開き続ける（herdr app が切り詰めずに画面の外へはみ出させるなら、ペインが 1 つのタブか 2 つに割ったタブから開くまで続く）。
窓は見積もった画面の 95% を超えない。
ただし 960 × 600 ピクセルより小さくはならず、見積もった画面がそれより小さいときは 960 × 600 ピクセルで開く。
herdr app を起動して（mod を読み込んで）から最初の窓は、見積もる材料が無いので 960 × 600 ピクセルで開き、次の窓から百分率になる。
mod は 2 つ目の窓の大きさで窓の中の余白を求め直すので、3 つ目の窓で大きさが少し変わることがある（窓の中の余白が大きい herdr app では、2 つ目の窓は大きめで、画面からはみ出すことがある）。
窓の大きさの測りが揺れて測り直しが続くと、mod は herdr app を起動し直すまで 960 × 600 ピクセルで開く（記録の `diag.size.why` が `unstable`）。
同じ画面の状態で、覚えた大きさが同じなら、何回開いても同じ大きさで開く。
窓は、herdr app の窓全体ではなく、サイドバーやタブの帯を除いた端末の領域（アクティブなタブを描くところ）の中央に出る（#477）。
mod は、herdr app のレイアウトから端末の領域の周りの固定の幅と高さ（サイドバー、タブの帯、mod の帯など）を読み、herdr app の窓全体の幅を mod の帯の幅から、高さを見積もった画面の大きさから求めて置き場所を決める。
サイドバーを右に置いても、隠しても、畳んでも働く。
mod の帯の幅が分かるときは、割ったタブから開いても、覚えた画面の大きさから高さを見積もって端末の領域の中央に出す（縦は数ピクセルずれることがある。覚えた高さが古くても、窓の上の帯は herdr app の窓の中に残す）。
mod の帯の幅が分からず、幅も見積もるときは、開いたペインのタブから今の画面が分かるとき（ペインが 1 つのタブか、2 つに割ったタブで並びが分かるとき）だけ見積もりを使い、覚えた大きさで見積もったときは、今までどおり herdr app の窓全体の中央に出る（覚えた大きさが今の画面より大きいと、窓が herdr app の窓の外へ出るため）。
herdr app を起動して（mod を読み込んで）から最初の窓も、高さを見積もる材料が無いので、今までどおり herdr app の窓全体の中央に出る。
レイアウトの形が読めないとき（端末の領域の横に大きさの決まっていない欄があるときなど）と、窓が herdr app の窓より大きいときも、herdr app の窓全体の中央に出る。
mod の帯がレイアウトに見つからないときは、幅も見積もった画面の大きさから求め、見積もりが大きすぎても窓が外へ出ない置き場所のときだけ（サイドバーが右にあるか隠れているときなど）端末の領域の中央に出し、ほかは herdr app の窓全体の中央に出す。
mod は、herdr app に渡す位置を窓の左上の角と読んでいる（herdr app の文書からは左上か中心か決まらない）。
中心と読む herdr app だった場合は、窓が左上へ寄り、窓の上の帯（閉じるボタン）が herdr app の窓の外に隠れる（中のコマンドを終えれば窓は閉じる）。
窓に早く中身を出すために、エディタは、中央のポップアップの部品（一覧やヘルプなど）を描くエディタのプロセスを、画面に出ない端末で前もって 1 つ起動して待たせておく（#459）。
開くときはそれを窓に出し、使ったら次の 1 つを裏で起動する。
このため herdr app のタブごとに、`vi-imitation -popup` のプロセスと、`hc ls` にラベル `vi-imitation.standby` の付いた端末が 1 つずつある。
エディタが終わると、どちらも片付く。
この mod に入れ替える前の mod（`popup_show` を知らない mod）では待たせず、開くたびに起動する（窓が出るまで 0.5 秒ほどかかる）。
`:terminal.popup` は、動かすコマンドが開くたびに違うので、開くたびに起動する。
窓が開いても、キーボードは打ったペインに残る（herdr app に、窓の端末へキーボードを移す命令が無い）。
窓の中を押すと、キーボードが窓に移る。
拡張機能の一覧やヘルプなどの部品は、そのペインで打ったキーのまま操作できる。
`:terminal.popup` の窓が開いている間は、そのペインで打ったキーは編集に使わず、窓を押さなくても窓のコマンドに届く（#517）。
`<Esc>`、`<C-c>`、矢印、貼り付けもそのまま届く。窓を押した後は、窓で打ったキーも届く。
その間、そのペインのマウスの報告は窓のコマンドに届けない（窓の中をクリックするときは、窓を押す）。
`<C-c>` も窓のコマンドに届くので、編集に戻るには、窓のコマンドを終えるか、窓の上の帯の `×` で窓を閉じる。
エディタは、窓の端末でコマンドを動かす代わりに、`vi-imitation -popup-relay` を動かし、それがコマンドを動かして、そのペインのキーを受け渡す。
窓のコマンドが終わると、そのペインのキーをまた編集に使う。
コマンドが 0 でない終了コードで終わったときは、終了コードを出して窓を残し、そのペインか窓のどちらかで何かキーを打つと閉じる。
受け渡しが繋がらなかったとき（server が先に終わった、ペインのエディタの版が古いなど）は、今までどおり、そのペインで打ったキーは捨て、メッセージの行に窓を押すよう出す。
このときは、窓を開いたまま編集に戻りたければ、そのペインで `<C-c>` を打つ。
窓の上の帯を押してドラッグすると窓を動かせ、帯の右の `×` を押すと、中のコマンドを終わらせて窓を閉じる。
レイアウトを替えて窓が閉じたときも、中のコマンドは終わる。
窓を開いたまま herdr app の別のタブ（別のスペースのタブを含む）へ移ると、窓は隠れ、中のコマンドは動いたまま残る（#498）。
元のタブへ戻ると、同じ窓が同じ大きさと位置にまた出る。
窓が属するのは、ポップアップを開くキーを打ったペインのあるタブである。キーを打ってすぐ別のタブへ移ったときは、窓はいったん出てすぐ隠れ、元のタブへ戻ると出る。
mod がそのペインのタブを知れないとき（herdr app の `focused()` と `panes()` から引けないとき）は、窓を隠さず、今までどおりどのタブでも出したままにする（記録に `no_tab` の行が入る）。
窓を隠している間は、mod が `hc` を打つ間隔を窓が無いときと同じ 2 秒に戻す。このため、隠している間に中のコマンドが終わってから mod が気づくまで、2 秒ほどかかる。
隠す前にキーボードがそのペインか窓にあったなら、戻った後はキーボードをそのペインへ戻す（窓の中を押せば、また窓に移る）。
mod はタブの移り変わりを 50 ミリ秒ごとに見るので、移ってから窓が隠れるまで、戻ってから窓が出るまでに、その程度の遅れがある。
隠している間に中のコマンドが終わったときと、元のタブを閉じたときは、戻っても窓は出ない。
窓をまた出せなかったとき（herdr app が窓を開くのを断ったなど）は、中のコマンドを終わらせ、理由を mod の記録に書く。
見えている窓は herdr app の全体で一度に 1 つだけ開く（tmux とは違い、別のタブやスペースの vi-imitation とも取り合う）。
隠している窓は数えないので、別のタブへ移った後は、そのタブで窓を開ける。
開いている間に開こうとすると、6 秒まで待って開き直し、それでも開けなければメッセージの行に開けないと出る。
窓の中のコマンドは、ペインの対話のシェルを通らずに起動するので、環境変数（`PATH` など）がペインのシェルと違うことがある。
mod が入っていないか、この機能より前の古い mod のときは、中央のポップアップはエディタの画面の中央に描き、`:terminal.popup` は `:!` と同じく動く。
エディタは mod がポップアップを知っているかを覚えていて、知らないと分かってから 1 分の間は問い直さない。
mod を入れ直した後は、1 分ほど経ってからポップアップを開くと、エディタが mod に問い直し、その次に開くポップアップから窓に出る。

拡張機能がペインの大きさ（元のペインに対する百分率）を指定して開くと、mod はペインを割った後に境目を動かして、新しいペインをその大きさに近づける（#570）。
herdr app の割る命令は大きさを受け付けないので、割った直後は半分で、フォーカスを戻した後に境目が動く。
mod は、1 桁の幅を初めは見込みで決め、1 回動かした後の桁から測り直して、もう 1 回だけ合わせ直す。測った幅は herdr app を起動し直すまで覚え、次からは 1 回で合わせる。
新しいペインの桁が 1.5 秒の間に半分の見込みにならない（端末がペインに合わせ終わらない）ときは、境目を動かさずに半分のまま使う。
境目を動かした後に herdr app が誤りを返したときと、境目が狙いと逆に動いたときは、それ以上動かさず、その時の大きさのまま使う（半分とは限らない）。
この機能より前の古い mod は、大きさを読まずに半分で開く。

拡張機能が、カーソルのあるペインと別のペイン（見比べの版のペインなど）を割らせるときは、mod はそのペインを割った後に、フォーカスをカーソルのあるペインへ戻す（#584）。
この機能より前の古い mod は、割ったペインへフォーカスを戻す（ペインの並びと大きさは同じ）。カーソルのあるペインへ戻したいときは、配布物の mod を入れ直す。

mod が入っていないと、ペインを割る操作は 10 秒待ってから、メッセージの行に「herdr app に vi-imitation の mod が入っていないか、herdr app が動いていません」と出す。
外すときは `mods/vi-imitation/` を消す。

mod の動きを調べるときは、vi-imitation の動くマシン（mod が `hc` を動かすマシン）に、目印の空のファイル `~/.local/state/vi-imitation/herdr-app-mod.debug` を置く。

```sh
mkdir -p ~/.local/state/vi-imitation
touch ~/.local/state/vi-imitation/herdr-app-mod.debug
```

mod は 30 秒以内に目印に気づき、それから後、herdr app の命令と `hc` を呼ぶたびに、1 行の JSON を同じディレクトリの `herdr-app-mod.log` に追記する。
1 行には、時刻、依頼の番号と種類、呼んだ命令とその引数、結果か誤り、命令の前と後のフォーカス、関係するペインが入る。
記録は 1 MB を超えると古いほうを捨てる。
同じ目印があるときは、vi-imitation の server も、繋いだ client のペイン、mod への問いの答え、ポップアップを開くかの判断と結果を、同じディレクトリの `herdr-app-server.log` に追記する（1 MB を超えると `herdr-app-server.log.1` に移す）。
mod に頼んだ操作の各段の長さ（ミリ秒）は、server の記録の `opened`（ポップアップ）と `split`（ペインの分割）の行の `written_ms`（依頼を書き終えるまで）、`claimed_ms`（mod が引き受けるまで）、`replied_ms`（結果を読むまで）に入る。
同じ行の `load_start` と `load_end` は、vi-imitation の動くマシンの負荷で、`load_start` が mod に頼み始めたとき、`load_end` が結果を読んだ後（または待ちを打ち切った後）に `/proc/loadavg` を読んだ値である（#585）。
`avg1`、`avg5`、`avg15` が 1、5、15 分の load average、`running` が読んだときに走っていた（実行を待つものを含む）プロセスとスレッドの数、`total` がその総数である。
`/proc/loadavg` を読めないマシン（Linux でないなど）では、その項目を省く。
操作が遅かったときに、`load_end` の `avg1` と `running` が `load_start` より大きく上がっているか、`avg1` がそのマシンの CPU の数を超えていれば、vi-imitation の動くマシンの負荷が遅れに関わったと見る手がかりになる。
どちらも低いままなら、遅れは herdr app か、herdr app からこのマシンへつなぐ経路の側にあると見る手がかりになる。
load average は数十秒をかけて動く平均なので、数秒の遅れには `running` のほうが早く表れる。
mod の記録では、`kind` が `wake` の行が依頼の印の変化を待った結果（`name` が `1` なら変化に気づいた）、`kind` が `req` の行の `result.ms` が依頼を引き受けてから結果を書き終えるまでの長さである。
`kind` が `wake` で `name` が `served` の行は、変化の知らせで依頼を処理したことを表し、`result.waited_ms` が知らせを受けてから処理を始めるまで、`result.ms` が処理の長さである。
`kind` が `scan` の行は定期の探索 1 回で、`result.ms` がその長さ、`result.ls_ms` がマシンごとの依頼を探す `hc ls` の長さ（このコンピューターは `""`）である。
`kind` が `popup` の行は、窓を別のタブへ移って隠したか出し直したかの記録である（#498）。
`name` が `hide` なら隠した（`result.tab` が窓を開いたタブ、`result.now` が移った先のタブ、`result.focus` が隠す前にキーボードがポップアップにあったか（`popup`）、`result.n` が隠した回数）、`reshow` なら出し直した（`result.hidden_ms` が隠していた長さ、`result.focus` が出し直した後のキーボード（`kept` は動かさなかった、`from` は打ったペインへ戻した）、`result.at` と `result.px` が窓の位置と大きさ）である。
`hidden_end` は隠したまま中のコマンドを終わらせた（`result.why` が理由で、`tab-gone` は元のタブが閉じられた、`reshow failed: …` は窓を出し直せなかった）、`hidden_gone` は隠している間に中のコマンドが終わった、`hidden_close` は隠している間にエディタがポップアップを閉じたことを表す。
`no_tab` は、窓を開くときにポップアップを頼んだペインのタブを引けず、その窓を隠さないことを表す（`result.panes` が `panes()` の項目の数、`result.focused` がそのときのフォーカスの端末）。
タブの番号は 40 文字で切る。
server の記録には、隠したことと出し直したことは入らない（server は窓が隠れたことを知らない）。`:terminal.popup` の窓を、出し直せずに終わらせたときは、窓のコマンドが終わったときと同じ `popup_done` の行が入る。
`hc` と `run` の行の `time` は呼び出しが終わった時刻で、`start` が始めた時刻、`ms` が長さである。
`hc` の 1 回が 1 秒（1,000 ms）以上かかった行には、`"slow":true` が入る（#585）。遅い呼び出しは `"slow":true` で探せる。
その行の `hc_running` は、その呼び出しを始めたときに mod が返りを待っていたほかの `hc` の数、`machine` は herdr app の `machines()` が返したそのマシンの項目（そのまま写したもの）である。
`machine` は、`hc` を別のマシンで動かしたとき（`on` が空でない）だけ入る。
引き受けの印を書く行は、`kind` が `hc`、`name` が `label` で、引数に `vi-imitation.claim.<番号>=` と空でない値を持つ行である。その `op` が `wake` なら知らせで、`scan` なら探索で引き受けた。
待たせたプロセスで開いたときの、開き始めてからの長さ（ミリ秒）は、server の記録の `warm_attached`（部品に繋いだ）と `warm_opened`（mod が窓に出したと答えた）の行の `ms` に入る。
窓の大きさを調べるときは、server の記録 `herdr-app-server.log` の `opened` の行の `diag` を見る（#473）。
mod が窓を出すたびに集めた材料を結果に書き、server がそれを写す（mod の記録は 1 MB を超えると前半が消えるので、こちらに残す）。
同じものは mod の記録にも、`kind` が `diag` の行で書く。
`diag.px` が窓の大きさ（ピクセル）、`diag.pct` が頼まれた百分率である。
`diag.size` は窓の大きさの決め方で、`why` が `estimate` なら見積もりで決め、ほかは 960 × 600 に落ちた理由（`no-cell` は 1 桁と 1 行の画素をまだ覚えていない、`no-src` は開いたペインの桁と行を知らない、`no-pct` は百分率が無い、`error` は見積もりの途中で誤りが出た）である。
`diag.size.cell` が見積もりに使った 1 桁と 1 行の画素（`w` と `h`。`a` は窓の中の余白の横と縦、`fit` は 2 つの窓の測りから求めたか、`n0` は 960 × 600 の窓の桁と行、`run` は続いている測り直しの数）、`diag.size.scr` が見積もった画面の桁と行（`c` と `r`。`n` は数えたペインの数）と画素（`w` と `h`）で、`from` は覚えた大きさを使ったか（`memory`）、開いたペインが 1 つだけのタブだったか（`alone`）、見えているペインから決めたか（`seen`）、`drop` は覚えた大きさを捨てた理由（`mode` は最大化か全画面が変わった、`shrunk` は画面が小さくなった）である。
`diag.size.clamp` が上限（`max`）か下限（`min`）に当たった向きである。
`diag.learn` は、その窓の中の端末の桁と行から 1 桁と 1 行の画素をどうしたか（`learned` は初めて覚えた、`kept` は変えなかった、`fitted` は 2 つの窓の測りから窓の中の余白と 1 桁と 1 行を求め直した、`unstable` は測り直しが続いたので以後 960 × 600 で開く、`relearned` は 960 × 600 の窓で測り直して置き換えた、`shrunk` は小さい側へ置き換えて次の窓で測り直す、`truncated` は窓が切り詰められたか文字を大きくしたと見て、覚えた大きさを捨てて次の窓で測り直す、`implausible` はありえない値なので使わなかった）である。
`diag.size.why` が `probe` なら、測り直すために 960 × 600 で開いた。
`diag.size.scr.from` が `split` なら、2 つに割ったタブの 2 つのペインの並びから画面の大きさを決めた。
`diag.win` が herdr app の `window()` の返した値の形（キーと数の値。投げたら `error`）、`diag.focused` と `diag.panes` が `focused()` と `panes()` の値の形である。
`diag.src` が元のペインの端末の桁と行（`c` と `r`）、`diag.tab` が桁と行の分かっているペインの端末、`diag.win0` が窓を出した直後の窓の中の端末の桁と行である。
`diag.pos` は窓の置き場所の決め方（#477）で、`at` が herdr app に渡した窓の左上の位置（ピクセル。渡さなかったら `null`）、`why` が渡さなかった理由（`no-size` は herdr app の窓全体の幅か高さを決められない、`est-stale` は見積もった画面が覚えた大きさで今の画面と分からない、`est-margin` は見積もりが大きすぎたときに窓が外へ出うる、`layout-throws` や `layout-shape` はレイアウトを読めない、`flex-sibling` は端末の領域の横に大きさの決まっていない欄がある、`too-big` は窓が herdr app の窓より大きい、など）である。
`diag.pos.ins` が端末の領域の左右上下の固定の幅と高さ、`diag.pos.how` が herdr app の窓全体の幅（`w`）と高さ（`h`）の求め方（`band` は mod の帯の幅から、`estimate` は見積もった画面の大きさから、`estimate-stale` は幅が帯から決まったときに覚えた画面の大きさから高さを見積もった、`stale` は覚えた画面の大きさなので使わなかった）、`diag.pos.win` と `diag.pos.area` が求めた herdr app の窓全体と端末の領域の大きさ、`diag.pos.band` が mod の帯の大きさ、`diag.pos.zoom` が herdr app の `settings().zoom` である。
herdr app の文書は、mod の帯の大きさの単位を、ある節では logical pixels、別の節では zoom を掛けた window px と書いているので、zoom が 1 でないときは `diag.pos.band` と `diag.pos.zoom` を見比べて、どちらだったかを確かめる。
`diag.tree` が herdr app のレイアウトの木の要約（節ごとの `id:type`、大きさ、隠しているか、中身の種類）である。
材料が長すぎるときは、`diag.panes`、`diag.focused`、`diag.tree` の順に外し、外したものを `diag.cut` に書く。
窓の中の端末の落ち着いた後の桁と行は、server の記録の `component_size` の行（部品のプロセスが大きさの変化を知らせるたびに書く）の `cols` と `rows` に入る。
`opened` の行と `component_size` の行は、`terminal`（窓に出した端末の番地）が同じものが同じ窓である。
窓に出た後に大きさの変化が届かなければ `component_size` の行は出ず、そのときは `warm_attached` の行の `cols` と `rows` がそのままの大きさである。
`diag.win0` と比べると、窓を出した直後の値が窓に合わせた後のものかが分かる。
材料を集めるところで誤りが起きたときと、材料が長すぎて結果を書けなかったときは、`diag` に `error` だけが入る（窓と結果は止めない）。
大きさを指定して割ったペインの大きさを調べるときは、server の記録の `split` の行の `diag` を見る（#570。同じものは mod の記録の、`kind` が `diag` で `name` が `split` の行にも入る）。
`diag.pct` が頼まれた百分率、`diag.axis` が合わせた向き（`c` は桁、`r` は行）、`diag.src` が割る前の元のペインの桁（行）、`diag.target` が狙いの桁（行）、`diag.n1` が割った直後の新しいペインの桁（行）である。
`diag.unit` が最初に使った 1 桁（1 行）の画素と出どころ（`split` は前に割ったときに測った値、`popup` は中央のポップアップの窓で測った値、`settings` は herdr app の文字の大きさからの見込み、`default` は仮の値）、`diag.learned` が境目を動かして測った 1 桁（1 行）の画素である。
`diag.steps` が境目を動かした各回で、`direction` と `pane`（`from` は元のペイン、`new` は新しいペイン）と `px` が herdr app の `pane.resize` に渡した値、`n` が動かした後の新しいペインの桁（行）、`ms` がかかった長さ、`error` が herdr app の誤りである。
`diag.f1` と `diag.f2` が元のペインの、動かす前と後の桁（行）である（新しいペインの桁が変わらずに `f2` だけ変わっていれば、別の境目が動いた）。
`diag.why` が終わり方で、`done` は動かした、`close` は動かすまでもなかった、`no-src` は元のペインの桁と行を知らない、`no-new` は新しいペインの桁と行が半分の見込みにならなかった（読めないか、ペインに合わせる前の値のまま。最後に読んだ値が `diag.n1_seen`）、`error` は herdr app が誤りを返した、`unmeasured` は動かした後に桁（行）が変わらなかった、`wrong-way` は境目が狙いと逆に動いた（mod の `pane.resize` の向きの読みが違う）ことを表す。
見比べの版のペインを開き直すときの幅（#735）を調べるときも、server の記録の `split` の行を見る。
`restore` がエディタの決め方で、`restore` は前の版が閉じる直前の幅に戻させた（`restore_new` が版、`restore_from` がファイルのペインの桁、`restore_gone` が閉じた版の端末の番地、`restore_others` がほかのエディタのペイン（木など）の端末の番地ごとの桁）、`none` は前の版を知らない（最初の版、エディタを起動し直した後）、`unknown` は前の版の閉じる直前の幅を知らない、`open` は前の版が 0.5 秒待っても閉じなかったことを表す。
mod が合わせた結果は同じ行の `diag` に入り、`diag.restore` が狙い、`diag.n1` と `diag.f1` が割った直後の版とファイルのペインの桁、`diag.g` が版とファイルの和の足りない桁、`diag.got` がペインごとの閉じた版から受け取った桁（`file` はファイルのペイン）、`diag.sum` がその和、`diag.left_term` と `diag.left_target` が取り戻した左隣の端末とその狙いの桁、`diag.mode` が `exact`（閉じる直前の桁に戻した）か `ratio`（受け取った桁の和が閉じた版の幅と合わない。画面の幅が変わったなどで、左隣は動かさず、版とファイルを閉じる直前の比で分けた）、`diag.f_end` と `diag.l_end` が合わせた後のファイルのペインと左隣の桁、`diag.steps` の `border` が動かした境目（`left` は左隣と版の間で、`n` は動かした後の左隣の桁。`mid` は版とファイルの間で、`n` は動かした後のファイルのペインの桁）、`diag.ms` と `diag.gone.ms`、`diag.gone.src_ms` が段ごとの長さ（ミリ秒）である。
合わせた後の版の桁は、mod の記録の `name` が `split_end` の行の `n_end` に入る。
`diag.why` が `still-open` なら、前の版のペインが 0.5 秒待っても閉じなかったので、合わせずに半分で割った。
`restore` があるのに `diag` が無ければ、mod が古い（配布物の mod を入れ直す）。
server の記録の `open` の行の `width` と `height` が mod に頼んだ百分率、`component`、`standby_ready`、`warm_attached` の行の `cols` と `rows` が部品のプロセスが繋いだときの端末の桁と行である。
調べ終えたら目印のファイルを消す（30 秒以内に書かなくなる）。
記録は本人だけが読める権限で作るが、ファイルのパスやコマンドの引数が入るので、そのまま外へ貼らない。

## ヘルプとキーの一覧

<!-- help-words: :help :keys -->

操作を忘れたときは、`:help` と打ち、したいことを日本語で少し打つ（FR-461）。
画面の中央に、引ける語の一覧が開き、打つたびに絞り込まれる。

```text
 ヘルプ  6/627
 > コピー
 yy            コピー  行をヤンクする（n）  キー
 y             コピー  ヤンクする（nv）  キー
 <C-p>         コピーの履歴  貼った直後に、履歴の古い項目に貼り直す（n）  キー
 :registers    コピーの履歴  レジスターと履歴の一覧を出す  コマンド
```

窓が十分に広ければ、カーソルのある行の語の説明が右に出る（[項目のプレビュー](#項目のプレビュー)。FR-462）。
`<C-n>` と `<C-p>` で行を移り、`<CR>` でその語の説明を開き、`<Esc>` で閉じる。
行には、語、説明、種類（キー、コマンド、設定、操作、拡張機能の操作、この文書の節）が並ぶ。
説明に無い言い方（「コピー」「元に戻す」「保存」など）でも絞り込め、当たった言い方が説明の前に出る。
「保存する」「行を消したい」「置換の方法」のように語尾を付けても、`copy` や `exit` のような英語でもよい。大文字と小文字は区別しない。
「変更を取り消す」のような文は、全体で当たる語が無ければ、「取り消す」か「変更」だけに当たる語を出し、そのことを見出しに書く。
対応する操作が無い文でも、文の一部に当たる語が並ぶことがある。見出しにこの知らせがあるときは、説明を読んでから使う。
打つ前の一覧は、使い始めに要る語（保存、終了、入力、取り消しなど）が先で、残りのキー、コマンド、設定、操作、この文書の節の順に並ぶ。
一覧が出る前に続けて打った文字も、一覧の入力に入る。待つのをやめるには `<Esc>` か `<C-c>` を打つ。
一覧は、標準の拡張機能の[ファジーファインダー](#ファジーファインダー)の `:finder.help`（`<Space>fh`）と同じものである。
この拡張機能が無いか、起動できないか、答えが返らないときは、代わりにこの文書の目次を出す。目次は `:help 目次` でも開ける。

`:help {語}`（`:h {語}`）は、その語の説明を、画面の中央のポップアップに出す（FR-459）。
説明は本体に埋め込んであるので、配布物の外でも読める。

```text
╭─ヘルプ: dd───────────────────────────────────────────────╮
│ dd                                      キー（ノーマル） │
│ 行を消す                                                 │
│                                                          │
│ 使い方     3dd のように回数を付けると、その行数が対象    │
│ 関連       d  c  y  p  P  D  X  :delete                  │
│ 詳しく     レジスターと履歴                              │
╰────── <CR> 開く  <Tab> 次のリンク  <C-o> 戻る  q 閉じる ─╯
```

「関連」は対になる操作や続けて知りたい操作、「詳しく」はその語を扱うこの文書の節である。

語には次のものを書く。

| 語 | 例 |
|---|---|
| キー | `:help dd`、`:help <C-o>`、`:help <leader>ff`。続きを待つキー（`:help g`）は、続くキーの一覧を出す |
| オペレーターと対象の組み合わせ | `:help ciw`、`:help d$` |
| Ex コマンド | `:help :w`、`:help :%s`、`:help :acp.prompt` |
| 設定 | `:help lineWrap.enabled`、`:set` の名前の `:help wrap`、名前の初めの部分の `:help lineWrap` |
| 操作の ID | `:help page-down` |
| この文書の節の名前 | `:help 長い行の折り返し` |

`:` の無い語は、キー、設定、コマンド、操作の順に、当たるものをすべて並べて出す（`:help w` は `w` のキーと `:w` のコマンド）。
モードで働きの違うキー（`u`、`x`）は、モードごとに並べる。
設定の `keymap` で割り当てたキーは、設定の側の説明を先に出し、元の説明には、キーの一覧の印と同じく「設定の keymap が優先」と書く。一部のモードだけなら「n では設定の keymap が優先」のように書く。
この知らせは、打っても元と同じ 1 つの操作にならないキーに付ける（レジスターと回数が付くだけの違いは、同じ操作とみなす）。`n` に `nzz` を割り当てたときのように、元の操作に別の操作を足した項目にも付く。
`d` に `"_d` を割り当てたときのように、右辺がオペレーターで終わる項目では、`dd`、`diw`、`do` も今までどおり効くので、「設定」の欄に、設定の `d` を通ることを書く。
ほかの語は、この文書の中で `` `語` `` と書いた箇所を探して、その節を開く。語で始まる名前（`:help reg` は `:registers`）でも引ける。
操作の表に無いが、決まった場面で働くキーのうち、`<C-@>`（補完）、`<C-g>` と `<C-t>`（打つたびの検索）、`<C-h>` は、この文書の中の説明を開く。
説明が見つからない語（`:help 置換`、`:help 保存`）は、その語で絞り込んだ一覧を開く。節の名前の一部に含まれるだけの語（`:help 言語サーバー`）も、節でなく、その節を含む一覧を開く。
絞り込んでも候補が無ければ、`E149: {語} のヘルプがありません` と出る。割り当ての無いキー（`:help L`、`:help <leader>zz`）も同じである。

ヘルプの中では次のキーが使える（FR-460）。

| キー | 動作 |
|---|---|
| `<CR>`、`<C-]>` | カーソルの下のリンクか語を開く。文書の中の `` ` `` で囲んだ語も、ヘルプの語なら開く |
| `<Tab>`、`<S-Tab>` | 次、前のリンクか語へ移る |
| `<C-o>` | 前に見ていたところへ、カーソルの位置ごと戻る。ヘルプの中で `:help {別の語}` を打った後も戻れる |
| `<C-i>` | `<C-o>` で戻る前に見ていたところへ進む。CTRL-I を Tab と区別して送る端末でだけ使える（ほかの端末では `<Tab>` として働く） |
| `q`、`<Esc>` | 閉じる |

`3<Tab>` や `2<C-o>` のように回数を付けると、その回数だけ動く。
設定の `keymap` で `<Tab>`、`<S-Tab>`、`<C-o>`、`<C-i>` に別の操作を割り当てていても、ヘルプの中ではこの表のとおりに動く。
設定で「次のタブへ」や「ジャンプリストを戻る」を割り当てた別のキーは、ヘルプの中でも割り当てたとおりに動く。
ただし、右辺に `<Tab>` などのキーを書いた項目をヘルプの中で打ってマクロに記録すると、マクロには展開した後のキーが入るので、再生ではヘルプの中の移動になる（右辺に操作の ID を書いた項目は、再生でも割り当てたとおりに動く）。
ヘルプの中で移っても、閉じた後のジャンプリストは変わらない。
本体に埋め込んでいない文書と URL へのリンクは、開かずに場所をメッセージの行に出す。
`:tabopen` でタブへ広げると、ふつうの編集を禁止したバッファになり、この表のキーは働かない（`<Tab>` は次のタブへ移り、`<C-o>` はジャンプリストを戻る）。

キーの一覧は、接頭辞の後に `?` を打って出す（FR-90）。
`<leader>l?` は `<leader>l` で始まるキーと LSP の操作のキー（`K`、`gq`、`<C-]>` を含む）、`<leader>d?` は `<leader>d` で始まるキーと DAP の操作のキーの一覧である。
`<leader>?`、`g?`、`<C-w>?`、`s?` のように、それ自体は操作でない接頭辞の後の `?` でも、その接頭辞で始まるキーの一覧が出る。
`d` のように、それ自体が操作のキーの後の `?` は、これまでどおり `?` の検索になる（`d?foo<CR>`）。
`:keys {接頭辞}` は、接頭辞で始まるキーの一覧を出す（`:keys <Leader>d`）。
`<leader>l?` と違い、`:keys <Leader>l` は LSP の操作のキー（`K`、`gq`、`<C-]>`）を出さない。
接頭辞を省いた `:keys` は、すべてのキーと、回数、レジスター、マクロ、ドットリピート、`<Esc>` のキーを、用途ごとの見出しで分けて出す（[用途ごとの一覧](#用途ごとの一覧)）。
一覧には、オペレーターを重ねて行を対象にするキー（`dd`、`yy`、`cc`、`guu`、`gugu` など）も、「行を消す」のような説明で出る（FR-456）。
拡張機能のオペレーターと、設定の `keymap` でオペレーターの操作の ID を割り当てたキーも、重ねたキーを出す。
ノーマルモードの `>` と `<` はオペレーターではないので（[行のずらし](#行のずらし)）、`>>` と `<<` の行は無い。

接頭辞で絞った一覧の各行は、キー、モード（`n` はノーマル、`v` はビジュアル、`o` はオペレーターの後、`i` はインサート、`c` はコマンドライン）、出どころ、説明である。
出どころは、本体の既定のキーが `本体`、設定の `keymap` が `設定`、拡張機能が `拡張機能 <ID>` である（`:finder.keys` も同じ）。
設定の `keymap` の項目の説明は、`→ ` の後の展開先のキーの列である。右辺が空の項目は「何もしない」と出す。
右辺に操作の ID を書いた項目の説明は、その操作の説明（[操作の ID の一覧](#操作の-id-の一覧)の説明の列）である。
設定の `keymap` が本体か拡張機能のキーと同じキーを割り当てていると、両方の行を出し、本体か拡張機能の行の説明の後に `（設定の keymap が優先）` と付ける。
`keymap` で `s` を割り当てたときの `sa` のように、手前の部分を割り当てて打てなくなったキーにも同じ印を付ける。
一部のモードだけを割り当てたときは、`（v では設定の keymap が優先）` のように、設定が優先するモードを書く。
`d` に `"_d` を割り当てたときの `d` と `dd` のように、設定の項目を通っても元と同じ操作になるキーには、`（設定の d を通る）` と付ける。
並びは、キーを大文字と小文字を区別せずに比べた順（`<Space>ld`、`<Space>lD`、`<Space>le` の順）で、`?` の行は末尾に置く。
拡張機能の操作の説明は、宣言ファイルの `contributes` の各項目に書いた `description` で、書いていなければ操作の ID を出す（[スクリプトの拡張機能](#スクリプトの拡張機能)の例）。

ヘルプとキーの一覧は、画面の中央のポップアップに出す（[ポップアップ](#ポップアップ)）。
どちらも編集を禁止したバッファ（[編集の禁止](#編集の禁止)）で、移動、検索、ヤンクはできる。
キーの一覧で `<CR>` を打つと、ポップアップを閉じてから、カーソルの行のキーを打ったのと同じく実行する。
設定の `keymap` を通すので、上書きされた本体の行を選ぶと、上書きした方が動く。
回数、レジスター、マクロ、ドットリピート、`<Esc>` の行と、ノーマルモードでないキーの行は、選んでも実行しない。
閉じるときは `q` か `<Esc>` を打つ（FR-457）。
`fq` や `"q` のようなキーの列の途中と、`/` の検索の入力の中の `q` では閉じない。
マクロを記録している間の `q` は記録を終えるだけで、もう一度 `q` を打つと閉じる。
閉じるところまでマクロに記録するときは `<Esc>` を使い、記録はヘルプとキーの一覧を開く前に始める（中で `qa` と打つと、`q` で閉じた後に `a` が元のタブで働く）。
`:tabopen` でタブへ広げたヘルプの `q` は、ほかのタブと同じくマクロの記録である。

### 用途ごとの一覧

接頭辞を省いた `:keys` は、キーを次の順の見出しで分ける（FR-463）。

- 本体の操作: 移動、検索、画面のスクロール、折りたたみ、入力を始める、編集、ヤンクと貼り付け、選択とテキストオブジェクト、アンドゥと繰り返しとマクロ、タブとジャンプ、差分の見比べ、コマンドラインとシェル、ポップアップとペインと出力の欄、LSP、デバッグ、インサートモードの移動と削除、マウス
- 設定の `keymap` のうち、右辺をキーの列か Ex コマンドで書いたもの
- 拡張機能ごとのキー
- 接頭辞で絞った一覧を出すキー（`g?` など）
- 設定の `keymap` が、どのモードでも優先するキー。`"Y": "y$"` のように、割り当てても同じ働きになるキーも並ぶ

`}` と `{` で、次と前の見出しの手前へ移る。
`/` で説明の言葉を検索してもよい（`:keys` の後に `/アンドゥ`）。

各行は、キー、モード、説明である。
同じ操作のキーは 1 行にまとめ、空白で区切って並べる（`h <Left>`）。
`<CR>` は、まとめた行では最初のキーを実行する。
設定の `keymap` が上書きしたキーと、設定の項目を通って効くキーは、ほかのキーとまとめずに 1 行ずつ出す。
見出しの行と空の行の `<CR>` では何も起きず、一覧は開いたままである。
窓の幅に収まらない説明は折り返す。
設定の `keymap` の右辺に操作の ID を書いたキーは、その操作の見出しの下に、説明の後に `（設定）` を付けて出す。
一部のモードだけで設定が優先するキーは元の見出しの下に残し、`（n では設定の keymap が優先）` のように書く。

### 起動の案内

起動の引数にファイルを書かずに起動すると、Vim と Neovim と同じく、画面の中央に起動の案内を出す（FR-205）。
案内には、名前と版（`vi-imitation --version` と同じ文字列）、`:q` で終わること、`:help` で操作を探せること、設定ファイルの場所を書く。
設定ファイルは、起動のときに読む `$XDG_CONFIG_HOME/vi-imitation/config.jsonc`（未設定なら `~/.config/vi-imitation/config.jsonc`）の場所を出す。
まだ無ければ `設定ファイル（まだ無い）` の下に、置く場所として出す。
ホームディレクトリの下のパスは、`~/` からの形で出す。
文面は仮で、後で変わる。

案内は、Neovim 0.12.5 と同じく、次のどれかが起きた後は出さない。
一度消えたら、元の状態へ戻しても（打った文字を消す、`u` で戻す、開いたタブを閉じる）出ない。

- バッファに文字を打つか、行を足す
- ファイルを開くか、別のタブへ移るか、`:w ファイル` でバッファに名前を付ける
- ヘルプ、ファジーファインダーなど、フォーカスを入れるポップアップを開く
- 出力の欄を開くか、拡張機能が端末多重化ソフトのペインに部品を開く
- 2 つ目の client が繋ぐ（同じ server に、別のペインの `vi-imitation` が繋いだときなど）
- 設定 `intro.show` を `false` にする

インサートモードに入る、Ex コマンドを打つ、メッセージが出る、端末の大きさを変える、ホバーのようなフォーカスを入れないポップアップが出るだけでは消えない。
案内は `~` の行の上に描き、ステータス行とコマンドラインの行は覆わない。
案内の全体が、上と下に 1 行、左と右に 1 列の余りを残して画面に収まらないときは、出さない。
設定ファイルのパスの行だけは収まるかの判定に数えず、幅に収まらなければ左を `…` にして詰める。
ホバー、拡張機能の進み具合、メッセージの行は、案内の上に重なる。

`:intro`（`:int`）は、いつでも、画面のバッファの表示領域を消してから案内を出す（FR-207）。
次のキーを 1 つ打つと消える。そのキーは案内を消すだけで、コマンドにはならない（Vim と Neovim と同じ）。
`:intro` のたびに、設定ファイルがあるかを確かめ直す（案内を見て置いた設定ファイルを確かめられる）。
キーマップの右辺に `:intro<CR>` と続くキーを書くと、続くキーの最初の 1 つで消える。
マクロの再生の中の `:intro` は、案内を出さない（[Vim との違い](vim-differences.md)）。

起動したときに出さないときは、設定ファイルに `"intro": { "show": false }` と書く（FR-206。Vim と Neovim の `:set shortmess+=I` に当たる）。
`:intro` は、この設定によらず出す。

### 本体に埋め込んだ文書（`--docs`）

`vi-imitation --docs` は、エディタを開かずに、本体に埋め込んだ文書を標準出力に出して終わる（要件定義 FR-172）。
配布物だけで、ソースを取らずに読める。
AI エージェントに設定、キーの割り当て、拡張機能を書かせるときは、要る話題だけを読ませる。

```sh
vi-imitation --docs                                  # 話題の一覧（名前、バイト数、内容）
vi-imitation --docs config                           # 話題の文書の全体
vi-imitation --docs usage 'Ex コマンドの一覧'          # 見出しが「Ex コマンドの一覧」の節だけ
vi-imitation --docs extension-types BufferOpenParams # 拡張機能 API の型を 1 つだけ
vi-imitation --docs --headings usage                 # 話題の文書の見出しの一覧（コードの囲みの中の # の行は含まない）
```

話題は、設定（`config`）、キーの割り当て（`keymap`）、Ex コマンド（`commands`）、拡張機能（`extensions`、`extension-types`）、スクリプトの拡張機能（`script`、`script-symbols`）、デバッグの案内（`debugging`。[docs/debugging.md](debugging.md)）、この文書（`usage`）に分けてある。
話題ごとの内容と大きさは `vi-imitation --docs` の一覧にある。
`<節>` は、見出しの `#` の後の文字列で、`` ` `` は省いてよい。
知らない話題と節は、誤りを出して終了コード 1 で終わる。
一覧の部分（設定の項目、操作の ID、Ex コマンド、拡張機能 API）は、本体の表から生成したもので、その本体の表と食い違わない。

## 標準の拡張機能

配布物に入っている標準の拡張機能は次のとおりである。
「起動の契機」は、本体が拡張機能のプロセスを起動するきっかけで、宣言ファイル（`extensions/<ID>/manifest.json`）の `activation` に書いてある。

| ID | 機能 | 起動の契機 | コマンド、キー | 別に要るもの |
|---|---|---|---|---|
| `treesitter` | 構文ハイライト（同梱は Go、JSON、JSONC。設定でほかの言語のパーサを足せる）、構文に沿ったテキストオブジェクト（構文のまとまりはすべての言語、引数は Go）、構文のまとまりの折りたたみ、関数とクラスの見出しを窓の上端に出す帯 | Go か JSON か JSONC（`.jsonc`）のファイルか、設定でパーサを足したファイルの種類のファイルを開いたとき | `an`、`in`、`aa`、`ia`、`:treesitter.context.toggle` | 同梱の言語はなし。パーサを足すなら PATH の `git` と C コンパイラ（`cc`） |
| `line` | 行のテキストオブジェクト | `il`、`al` を打ったとき | `il`、`al` | なし |
| `lsp` | 診断と、LSP の操作（定義へ移動、ホバー、参照、シンボル、整形、名前の変更）と、インレイヒント | Go のファイルを開いたとき | [LSP と DAP の既定のキー](#lsp-と-dap-の既定のキー)、`:lsp.inlayHints.toggle`（[インレイヒント](#インレイヒント)） | PATH の `gopls`。ほかの言語の言語サーバーは、設定で足して入れる（[LSP](#lsp)） |
| `dap` | デバッグ（DAP の操作） | 操作を呼んだとき | [LSP と DAP の既定のキー](#lsp-と-dap-の既定のキー) | PATH の `dlv` |
| `acp` | コーディングエージェントとの対話（ACP のクライアント） | コマンドを呼んだとき | ビジュアルモードの `<Leader>k`、`:acp.prompt`、`:acp.cancel`、`:acp.show`（[ACP のエージェント](#acp-のエージェント)） | ACP で話すエージェントと、その設定 |
| `mcp` | エディタの状態と編集を MCP のツールとして提供する | MCP のクライアントが最初に接続したとき | `:mcp.start` | MCP のクライアント |
| `git` | バッファのファイルを git の HEAD の版と見比べる。ブランチとの差分があるファイルの一覧から開いて見比べる。カーソル行の blame をポップアップに出す。ファイルの更新履歴の一覧から、選んだコミットの版と見比べる | コマンドを呼んだとき | `<Leader>gd`、`:git.diffHead`、`<Leader>gV`、`:git.changes`、`<Leader>gv`、`:git.changesHead`、`<Leader>gb`、`:git.blameLine`、`<Leader>gh`、`:git.fileHistory` | PATH の `git`、端末多重化ソフト（tmux、herdr） |
| `finder` | ファジーファインダー（ファイル、検索、タブ、行、キー、コマンド、レジスター、ジャンプリスト） | コマンドを呼んだとき | [ファジーファインダー](#ファジーファインダー) | 検索には PATH の `rg`。ファイルの一覧には `fd`（`fdfind`）か `rg` があれば使う |
| `filer` | ツリー型のファイラ | コマンドを呼んだとき | `<Leader>e`、`<Leader>E`、[ファイラ](#ファイラ) | gitignore されたものを隠すには PATH の `git`。分割したペインに出すには端末多重化ソフト（tmux、herdr） |
| `formatter` | 外部の整形ツールで、保存の前と `gq`、`:format` で整形する | 設定に整形ツールを書いたファイルの種類のファイルを開いたとき | `:w`、`gq`、`:format`（[整形ツール](#整形ツール)） | 設定に書いた整形ツール（biome、ruff など） |
| `memusage` | 本体と、拡張機能と言語サーバーなどのメモリの使用量（RSS）をステータス行に出す | 部品 `memusage.rss` を `statusline` か `tabline` に並べたとき（本体の起動時）か、コマンドを呼んだとき | `:memusage.show`（[メモリの使用量](#メモリの使用量)） | Linux 以外では PATH の `ps` |
| `colorizer` | 色コード（`#ff0000`、`red` など）の範囲を、その色で塗る | 設定に書いたファイルの種類のファイルを開いたとき | なし（[色コードの着色](#色コードの着色)） | なし |
| `markdown` | Markdown の見出し、箇条書き、チェックボックス、コードブロック、引用、水平線、テーブル、強調とリンクを、編集中のバッファの上で装飾する | Markdown（`.md`）のファイルを開いたとき | `:markdown.render.toggle`（[Markdown を装飾して見せる](#markdown-を装飾して見せる)） | 初めて使うときだけ、PATH の `git` と C コンパイラ（`cc`）とネットワーク（文法を取得してビルドする） |

### tree-sitter による構文ハイライト

<!-- help-words: treesitter -->

Go と JSON と JSONC（ファイルの種類 `jsonc`。拡張子 `.jsonc` のファイルで、設定ファイル `config.jsonc` を含む）のファイルを開くと、予約語、型、文字列、数値などに色が付く。
JSONC のファイルは JSON と同じ規則で色を付け、コメントにも色が付く。
コメントと末尾のカンマを含んでいても、その後ろの文字列や数値に色が付く。
編集すると、その場で色が付け直される。
同梱のこれらの言語には、設定は要らない。

`an`/`in` は、構文のまとまり（関数、`if` と `else`、`for`、型の宣言、オブジェクトや配列など、中に文や要素を持つもの）の全体と中身（`{}` や `[]` の内側、関数の本体）を選ぶ。
同梱の言語と、パーサを足した言語のどれでも使える。
`v`、`d`、`c` などと組み合わせて使え、回数を付ける（`2an`）と 1 段ずつ外側のまとまりを選ぶ。
ビジュアルモードで繰り返す（`vanan`、`vinin`）と、今の選択より 1 段外側のまとまりへ選択を広げる。
`in` は、カーソルを含む中身だけを選ぶ。関数の見出しや `if` の条件の上で `in` を打つと、その本体ではなく、外側のまとまりの中身を選ぶ。カーソルを含む中身が無ければ何もしない。
`an` は、まとまりの後ろに区切りの `,` があればそれまで含める（JSON の要素や Go のテーブル駆動のテストの要素を `dan` で消しても `,` が残らない）。
`else`、`elif` の節の中の `an` は `if` の全体を、`in` はその節の本体だけを選ぶ。
Go のファイルでは、ほかに `aa`/`ia`（引数と区切りの `,`、引数 1 つ）も使える。
ドットリピートとマクロでも繰り返せる。

まとまりは、言語ごとの表を使わず、構文木の形（括弧、`body` などのフィールド、`fi` や `end` のような閉じる予約語）で決める（[基本設計](basic-design.md) 6.1）。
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
- 同じ行から始まるまとまりが複数あれば、いちばん外のものだけを折りたためる（`run(func() {` は呼び出しの全体）
- `}, {` のように 1 つの行で前のまとまりが終わり次が始まるときは、前の範囲はその手前の行で終わる
- Python のデコレータは範囲に入らない。関数を閉じると、デコレータの行と `def` の行が残る

まとまりにならない書き方（上の表）は、折りたためない。
JSON、または全体が 1 つの括弧に入ったファイルで `zM` を打つと、ファイルの全体が 1 行になる。`zo` で 1 段ずつ開く。
YAML の字下げの入れ子、TOML の表、HTML の要素は、括弧で書いた配列などを除いて折りたためない。

入力の途中で括弧や引用符が閉じていない間も、離れた行の閉じている範囲は、そのまま残る。
書きかけの構文が正しくなると、範囲が付け直される。
ファイルに構文の誤りが残っていても（パーサが読めないマクロを含む C の関数など）、折りたためる。

次の書きかけのコードは、それだけで正しい構文として読めて、次の行の関数や文を取り込む。このため、閉じている範囲が開くことがある。

| 言語 | 書きかけ | 開く範囲 |
|---|---|---|
| bash | `cat <<EOF` を打つ途中の `cat <` | すぐ下の `for` や `if` など。打ち終えても開いたままなので、`zc` で閉じ直す |
| TypeScript、TSX、JavaScript | `const A = () => {` を打つ途中の `const A = () =>` | すぐ下の関数。`{` を打つと、閉じた状態に戻る |
| Python | 閉じた関数の下の `def` の字下げ | 上の関数。字下げした関数が中に入るため、開いたままになる |

#### 関数とクラスの見出しを窓の上端に出す

<!-- help-words: treesitter.context.toggle -->

長い関数の中をスクロールすると、カーソルを含む関数、クラス、`if`、`for` などの見出しの行が、窓の上端の帯（[窓の上端の帯](#窓の上端の帯)）に外側から順に出る（オーナーの nvim の nvim-treesitter-context に当たる）。
見出しの行が窓の中に見えている間は出ない。

```text
    3 func outer(                        ← 帯（見出しの行。設定の例の multilineThreshold 1 で、複数行の見出しを 1 行に切り詰めた）
    7         for i := 0; i < a; i++ {   ← 帯
    8                 if i > 0 {           ← 帯（else の中でも if の行を出す。} else { の行は出さない）
   14                         _ = y        ← ここから本文
```

- 見出しにするのは、`an` と同じ構文のまとまりのうち中に文の並びを持つもの（関数、クラス、`if`、`for`、型を持つ複合リテラルなど）と、その中の予約語で始まる節（`} else if x {`、`elif x:`、`else:`、`except E:`、`finally:`、`case 1:`）である。同梱の言語と、パーサを足した言語のどれでも出る
- 要素の並び（複数行の呼び出しの引数の `fmt.Println(`、テストの表の要素の `{`）は見出しにしない
- 見出しは、まとまりの最初の行から本体の前の行までである。関数の引数を複数の行に書いていれば、`) error {` の行までが見出しになる
- Go の `} else {` は、予約語で始まらない続きの行なので出さず、`if` の行だけを出す。`} else if a {` の後の `else` の中では、`} else if a {` の行を出す
- 帯はカーソルの行を隠さない。カーソルの上の行数より多い見出しは、外側から削る
- 帯の行には本文と同じ構文の色が付き、行番号の列にはその見出しの行の番号が出る。ノーマルモードで帯の行を押すと、その行へ移る
- 1 つの窓ごとに出る。端末多重化ソフトで分割したペインの client と、見比べの 2 つの client は、それぞれのカーソルで出る

`:treesitter.context.toggle` で、出すかどうかを切り替える（nvim-treesitter-context の `:TSContext toggle`）。
切り替えは、すべての窓に効き、tree-sitter の拡張機能が起動し直すまで続く。
キーに割り当てるには、`keymap` に `{ "command": "treesitter.context.toggle" }` を書く（[keymap から Ex コマンドを呼ぶ](#keymap-から-ex-コマンドを呼ぶ)）。

設定は `extensions.settings.treesitter.context` に書く。
例は、オーナーの nvim の設定（`max_lines = 4`、`multiline_threshold = 1`）と同じにするもので、同梱の `config.example.jsonc` にも書いてある。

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

| 項目（仮） | 内容 | 省いたとき |
|---|---|---|
| `context.enable` | 見出しの帯を出すか。`false` なら、`:treesitter.context.toggle` を打つまで出さない | `true`（nvim-treesitter-context の既定） |
| `context.maxLines` | 帯の行数の上限。0 は上限なし（カーソルの上の行数まで） | 0（nvim-treesitter-context の既定） |
| `context.multilineThreshold` | 1 つの見出しに使う行数の上限。1 以上 | 20（nvim-treesitter-context の既定） |

nvim-treesitter-context との違いは次のとおりである（[基本設計](basic-design.md) 6.1 の「見出しの帯」）。

見出しにするものを、言語ごとのクエリ（`queries/<言語>/context.scm`）でなく構文木の形で決めるので、次のものは違う。
2026-11-22 に、Go、Python、TypeScript のファイルのすべての行で、窓の最初の行をカーソルの 1〜10 行上にした組を突き合わせて見つけたものである。

| 書き方 | vi-imitation | nvim-treesitter-context |
|---|---|---|
| Go の型の `switch`（`switch t := v.(type) {`）と、その `case int:` | 出す | 出さない（Go のクエリに `type_switch_statement` が無い） |
| Go の構造体の型の中の構造体の型（`opts struct {`） | 出す | 出さない |
| 見出しが複数の行にまたがるまとまりで、カーソルがその見出しの途中の行にあるとき（`tests := []struct {` のフィールドの行） | 外側のまとまりの見出しを出す | そのまとまりの見出しの、カーソルより上の行を出す |
| Python のリストの中のカーソル（`rows = [`） | `rows = [` の行を出す | 出さない（Python のクエリに代入とリストが無い） |
| TypeScript の `try {`、`} catch (e) {`、`} finally {` と、`switch` の `default:` | 出す | 出さない（TypeScript のクエリに無い） |
| TypeScript の複数行の呼び出し（`console.log(`） | 出さない | 出す（TypeScript のクエリの `call_expression`） |
| JSON の配列の中の要素の `{` と、ファイルの全体の `[` | 要素の `{` を出さず、全体の `[` を出す | 要素の `{` を出し、`[` を出さない（JSON のクエリに `array` が無い） |

- `mode`（窓の最初の行で決める `topline`）、`separator`、`min_window_height`、`trim_scope` の設定は無い。`trim_scope` は既定の `outer`（外側から削る）と同じに動く

#### ブロックの範囲を罫線で示す

設定で有効にすると、カーソルを含むブロック（`an` で選ぶ構文のまとまりのうち、複数の行にわたる最も内側のもの。関数、`if`、`for`、オブジェクトなど）の範囲を、行頭の字下げの上に重ねる罫線で示す（オーナーの nvim の hlchunk.nvim の `chunk` に当たる）。
既定では出さない。

```text
    3 ╔══─if a > 0 {       ← 設定の例の記号。始まりの行の字下げに角と横線
    4 ║       a++
    5 ║                    ← 空の行にも縦線
    6 ║       a += 2
    7 ╚══▶}                ← 終わりの行の字下げに角と横線と矢印
```

- 罫線の列は、ブロックの始まりの行と終わりの行の字下げの小さい方から、字下げの 1 段の幅（`indent.width`。0 なら `tab.width`）を引いた列である。トップレベルの関数のように始まりと終わりの行に字下げが無ければ、角と横線を描かず、本体の行の左の端に縦線だけを描く
- 縦線は、罫線の列が行頭の空白の中にある行と、空白だけの行に描く。罫線の列より左から本文が始まる行（行の最初から書いた生の文字列の続きなど）には描かない
- カーソルが止まってから `delay` のミリ秒の後に描き直す。同じブロックの中で動いただけなら描き直さない。違うブロックへ移ったら、`duration` のミリ秒をかけて、始まりの行から終わりの行の矢印まで 1 本の線を引くように描く。編集した後は、待たずに一度に描き直す
- 構文の誤りを含むブロックは、色の名前 `chunk.error` の色（既定は赤）で描く
- 罫線は本文の字下げに重ねて描くので、横にスクロールすると本文と一緒に動き、行を折り返すと最初の見た目の行に描く
- 罫線は、窓に見えている行とその前後の 1 画面分の行にだけ置く。そこから外へスクロールすると、待たずに置き直す（ブロックが画面より大きくても、送る量が窓の大きさで決まる）
- 同じファイルを複数の窓に出しているときは、最後にカーソルを動かした窓のカーソルで決めた罫線が、どの窓にも出る（hlchunk.nvim と同じ）。見比べの 2 つの client は別のバッファなので、それぞれのカーソルで出る
- 罫線を出している間、ブロックの行の行番号の列に、色の名前 `chunk.linenr` の色（既定は `#806d9c` の文字の色。背景は `linenr` のまま）を付ける（hlchunk.nvim の `line_num`）。罫線と違い、カーソルが動くたびに `delay` を待たずに付け直す。構文の誤りを含むブロック（入力の途中で構文が一時的に壊れている間など）では、罫線は描くが行番号には色を付けない（hlchunk.nvim と同じ）。行を折り返した続きの行と、見比べの詰め物の行の行番号の列にも付く。行番号の列を出していなければ（`lineNumber.show` が `false`）付かない
- 空の行の縦線は、行末の記号（`whitespace.eol`）を覆わずにその右に描き、タブ文字の途中の列の縦線は、タブ文字の記号の前の部分を覆わない。罫線のセルにも、選択の色と検索の一致の色が残る（hlchunk.nvim と同じ）

設定は `extensions.settings.treesitter.chunk` に書く。
例は、オーナーの nvim の設定（記号、`duration = 100`、`delay = 100`）と同じにするもので、同梱の `config.example.jsonc` にも書いてある。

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

| 項目（仮） | 内容 | 省いたとき |
|---|---|---|
| `chunk.enable` | 罫線を出すか | `false`（hlchunk.nvim は `setup` で `enable` を書かないと出さない） |
| `chunk.delay` | カーソルが止まってから描き直すまでのミリ秒。0 から 10000 | 300（hlchunk.nvim の既定） |
| `chunk.duration` | 罫線を描く動きのミリ秒。0 から 10000。0 か、`delay` が 0 なら一度に描く | 200（hlchunk.nvim の既定） |
| `chunk.errorSign` | 構文の誤りを含むブロックを `chunk.error` の色で描くか | `true`（hlchunk.nvim の `error_sign` の既定） |
| `chunk.maxFileSize` | この大きさ（バイト）以上のファイルには描かない。0 なら上限なし。ファイルの大きさでなく、開いているバッファの中身の大きさ（改行が LF のとき）で比べる | 1048576（1 MiB。hlchunk.nvim の `max_file_size` の既定） |
| `chunk.symbols` | 記号（本体の `symbols` ではなくここに書く）。`horizontalLine`（横線）、`verticalLine`（縦線）、`leftTop`（左上の角）、`leftBottom`（左下の角）、`leftArrow`（始まりの行の本文の側の端）、`rightArrow`（終わりの行の矢印）。どれも表示幅が 1 の文字 1 つ。書いた項目だけを変える | `─`、`│`、`╭`、`╰`、`─`、`>`（hlchunk.nvim の `chars` の既定） |

色は[配色](#配色)の `chunk`、`chunk.error`、`chunk.linenr` で変える。

hlchunk.nvim との違いは次のとおりである（[基本設計](basic-design.md) 6.1 の「ブロックの範囲の罫線」）。

- 行番号の列の色（hlchunk.nvim の `line_num`）を出すかの設定（`line_num.enable`）は無く、罫線を出していれば付ける
- ブロックを、ノードの種類の名前の表でなく、`an` と同じ構文の形で決める
- 本文の途中の空白と、罫線の列より短い行の行末より右には、縦線を描かない（hlchunk.nvim は罫線の列の 1 文字が空白なら描く）
- 字下げと罫線の列の差が 1 列なら、角だけを描く（hlchunk.nvim は、始まりの行では角の後の記号を本文の最初の文字に重ねる）
- 1 文字ずつでなく、16 ミリ秒ごとのこまで描き進める
- 改行が CRLF のファイルでは、本体が行末の復帰を `^M` で描くので、空の行の縦線は `^M` の最初の列に重なる
- `straight`、`exclude_filetypes`、`textobject`（`an` を使う）の設定と、`indent` と `blank` の部品は無い

#### パーサを足す

同梱していない言語は、その言語の tree-sitter のパーサ（文法）の git のリポジトリと版を、設定ファイルの `extensions.settings.treesitter.parsers` に書いて足す（FR-142）。
例は tree-sitter-python の v0.25.0 を足すものである。
設定の例（`config.example.jsonc`）の `treesitter` の節にも、同じ例をコメントアウトして書いてある。

パーサは配布物に入っておらず、利用者の手元で取得してビルドする。
このため、パーサを足すと、PATH に `git` と C コンパイラ（既定は `cc`。下の表の `compiler` で替えられる）が要る。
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

| 項目（仮） | 内容 | 省いたとき |
|---|---|---|
| `parsers.<名前>.repo` | パーサの git のリポジトリ。URL か絶対パス | 省けない |
| `parsers.<名前>.version` | 取り出す版。タグ、ブランチ、コミットのハッシュの順に探す | 省けない |
| `parsers.<名前>.fileTypes` | このパーサを使うファイルの種類の列 | 省けない |
| `parsers.<名前>.path` | `src/parser.c` のある `src/` の親のディレクトリ（リポジトリの中の相対パス）。1 つのリポジトリに複数の文法があるとき（tree-sitter-typescript の `typescript` と `tsx` など）に書く | リポジトリの最上位 |
| `parsers.<名前>.queries` | ハイライトのクエリのファイルの列。複数あれば順につなぐ。項目は、そのパーサのリポジトリの中の相対パスの文字列か、ほかのパーサのリポジトリのファイルを指す `{ "parser": "<名前>", "file": "<相対パス>" }`（[ほかのパーサのクエリを継ぐ](#ほかのパーサのクエリを継ぐ)） | `path` の下の `queries/highlights.scm`、無ければ最上位の `queries/highlights.scm` |
| `parsers.<名前>.precedence` | ハイライトのクエリの複数のパターンが同じ範囲に当たったときに、どちらの色を付けるか。`"first"` は先に書いたパターン、`"last"` は後に書いたパターン（[後に書いたパターンの色を付ける](#後に書いたパターンの色を付ける)） | `"first"` |
| `compiler` | パーサをビルドする C コンパイラ | PATH の `cc` |

パーサを足したファイルの種類のファイルを初めて開くと、次の順に用意する。
用意の間も編集を続けられる。
進み具合は画面の右下（[拡張機能の進み具合](#拡張機能の進み具合)）に表題 `tree-sitter` で出て、失敗の理由はメッセージの行に出る。

1. `git` でリポジトリを `$XDG_DATA_HOME/vi-imitation/treesitter/src/<名前>/` に取得し、`version` のコミットを取り出す（進み具合「パーサ python を取得している」）。取得するのはそのコミットだけで、履歴は取得しない。同じリポジトリのほかのパーサがそのコミットを取得済みなら、そこから写す。`version` が短縮したハッシュのときと、リポジトリのサーバーがコミットを指定した取得に応じないときは、全履歴を取得するので時間がかかる。受信の間は、受信した量、速度、百分率を 1 秒に 1 回まで更新して出す（「パーサ python を取得している 6.45 MiB | 888.00 KiB/s (25%)」）
2. C コンパイラで `src/parser.c` と、あれば `src/scanner.c` を共有ライブラリにして、ハイライトのクエリと一緒に `$XDG_DATA_HOME/vi-imitation/treesitter/parsers/<名前>/` の下に置く（「パーサ python をビルドしている」）。tree-sitter の CLI は要らない
3. 取り出したコミットを、設定ファイルと同じディレクトリのロックファイル `treesitter.lock.json` に記録し、読み込んで色を付ける（「パーサ python を用意した」）

2026-11-20 に、`make dist` の配布物の本体を tmux の中で起動し、上の例の設定で Python のファイルを開いて、取得とビルドの後に色が付くことと、起動し直して開いたときはビルドせずに色が付くことを確かめた（tmux 3.6、git 2.53.0、gcc 15.2.0）。

2 回目からは、ロックファイルの記録が設定の `repo` と `version` に合い、そのコミットのビルドしたものがあれば、取得もビルドもせずに読み込む。
ロックファイルを設定ファイルと一緒に dotfiles のリポジトリに置けば、別のマシンでも同じコミットを取得する。
`version` を変えると、次に開いたときに取得し直してビルドし、ロックファイルの記録を替える。
設定に並べなくなったパーサの記録は、次にどれかのパーサを取得したときにロックファイルから消す。
設定を変えたら、本体の server を起動し直す（tree-sitter の拡張機能は起動したときに設定を読む）。

色の付け方のクエリには、パーサのリポジトリの公式の `queries/highlights.scm` を使う。
nvim-treesitter のクエリは、Neovim だけが解釈する述語（`#lua-match?`）を使うので、そのままでは色を誤る。

クエリのキャプチャ名は、[色の種類](#見た目の設定)に写して色を付ける。
同じ名前の種類があればその種類に写し、無ければ次の表のとおりに写す。
`@method.call` のようにドットで細分された名前は、後ろを除いた名前と同じに写す。

| キャプチャ名 | 写す種類 |
|---|---|
| `@boolean` | `constant` |
| `@conditional`、`@repeat`、`@preproc`、`@include`、`@exception`、`@storageclass` | `keyword` |
| `@float` | `number` |
| `@method` | `function` |
| `@parameter`、`@field`、`@property` | `variable` |
| `@delimiter` | `punctuation` |
| `@escape` | `string` |
| `@embedded`、`@none` | 本文の色。文字列の中に埋め込んだ式（bash の `"${x}"` と `"$(cmd)"`、Python の f 文字列の `{…}` など）を、外側の文字列の色にしない。式の中の変数や関数の色は付く |
| ほかの名前（`@constructor`、`@spell` など） | 色を付けない。外側の範囲に色があれば、その色のままになる（Rust の `#[derive(Debug)]` の `Debug` は `attribute` の色になる） |

クエリの 1 つのパターンが同じ範囲に複数の名前を付けていれば（`(comment) @comment @spell` など）、先に書いた名前の色を付ける。
先に書いた名前が表の「ほかの名前」なら、それを飛ばして次の名前の色を付ける。
tree-sitter-make の `(word) @clean @constant.builtin` では、`@constant.builtin` の `constant` の色が付く。

次のときは、そのパーサだけを使わない。
ほかのパーサと同梱の言語は、そのまま使える。

- 設定の誤り（`repo` が相対パス、`precedence` が `"first"` でも `"last"` でもない、知らない項目など）。最初にファイルを開いたときにメッセージの行で知らせる
- 取得できない、ビルドできない、パーサの ABI の版が合わない（tree-sitter 0.25 が読めるのは 13 から 15）、共有ライブラリを読めない。理由をメッセージの行に出し、詳しい出力（C コンパイラの誤りなど）は拡張機能のログに書く
- 2 つ以上のパーサに同じファイルの種類を書いたとき。その種類にはどれも使わない

取得元の URL と版、`git` の出力、全履歴の取得に切り替えた理由は、拡張機能のログ（本体の `--log` に渡したファイルの `extension stderr` の行）に書く。
`repo` の URL に埋めたユーザー名、パスワード、トークン（`https://<トークン>@...`）は、ログとメッセージには除いて出す。
ただし、値の中の `/`、`@`、`?`、`#` などの記号は、`%2F`、`%40`、`%3F`、`%23` のように書く。
`/`、`?`、`#` をそのまま書くと、`git` が URL を読めずに取得に失敗し、除ききれなかった値の一部がログとメッセージに残ることがある。
ロックファイル `treesitter.lock.json` には、`repo` に書いた URL をそのまま記録する。
取得の途中でエディタを閉じると、次に起動してそのファイルの種類のファイルを開いたときに、最初から取得し直す。
用意に失敗したパーサは、server を起動し直すまで試し直さない。
ネットワークに出られなくて取得できなかったときも、出られるようになってから同じ server でファイルを開き直すだけでは使えないので、server を起動し直す。

同梱の言語（`go`、`json`、`jsonc`）と同じファイルの種類をパーサに書くと、パーサのほうを使う。
そのパーサを用意できなければ、同梱の言語を使う。
パーサを足したファイルの種類でも、構文のまとまりの `an` と `in` は、そのパーサの構文木で動く。
同梱の言語に無いファイルの種類には、引数のテキストオブジェクト（`aa` と `ia`）は無い。
`go` をパーサに書いたときは、色と `an`、`in` はパーサで、`aa`、`ia` は同梱の Go の文法とクエリで動く。
足したファイルの種類のために、設定の `extensions.activation` を書く必要はない（本体が `fileTypes` から起動の契機を足す）。
パーサの項目に `fileTypes` が無い（`filetypes` と綴りを誤ったなど）と、そのパーサでは拡張機能が起動しないので、本体が起動したときに設定の誤りとして知らせる。
拡張子からファイルの種類への既定の対応に無い言語（`.lua` など）は、設定の `fileTypes` の対応表（`{ ".lua": "lua" }`）にも書く。パーサの `fileTypes` には、その対応表の右辺の名前を書く。
C++ で書いた外部スキャナー（`src/scanner.cc`）を持つパーサはビルドしない。

##### ほかのパーサのクエリを継ぐ

TypeScript と TSX のパーサ（tree-sitter-typescript）のハイライトのクエリは、TypeScript に固有の部分（型など）だけを持ち、予約語（`import`、`from`、`const` など）の定義は JavaScript のパーサ（tree-sitter-javascript）のクエリにある（FR-328）。
このようなパーサは、`queries` に、自身のファイルに続けて、ほかのパーサのリポジトリのファイルを `{ "parser": "<名前>", "file": "<相対パス>" }` で並べる。
`parser` には、同じ `parsers` に書いたパーサの名前を書く。
例は、tree-sitter-typescript の v0.23.2 を、tree-sitter-javascript の v0.25.0 のクエリを継いで足すものである。
並べるファイルと順は、tree-sitter-typescript の `tree-sitter.json` の `highlights` と同じにした。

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

- 並べた順につなぎ、同じ範囲に複数の定義が当たれば、既定では先に書いた定義の色を付ける。自身のファイルを先に書けば、自身の定義が優先される。`"precedence": "last"` を書いたパーサでは逆に後に書いた定義の色を付けるので、自身のファイルを後に書く（[後に書いたパターンの色を付ける](#後に書いたパターンの色を付ける)）
- 継ぐパーサのリポジトリは、継ぐ側のファイルを初めて開いたときに取得し（進み具合「パーサ javascript を取得している」。どのパーサが継ぐかはログに書く）、そのコミットをロックファイルに記録する。継ぐパーサのファイル（`.js`）を開いていなくても取得し、ビルドはしない
- 継ぐパーサの `version` を変えると、継ぐ側のファイルを次に開いたときに、つないだクエリを読み直してビルドし直す（FR-329）
- 継ぐパーサが `parsers` に無いか、設定の誤りで使えないときは、継ぐ側のパーサも使わない（最初にファイルを開いたときにメッセージの行で知らせる）
- 継ぐパーサのリポジトリを取得できない（`version` がリポジトリに無いなど）ときも、継ぐ側のパーサを使わない。理由はメッセージの行に出る（「パーサ typescript を使えない: 継ぐパーサ javascript を取得できない: ...」）。継ぐパーサはビルドしないので、継ぐパーサ自身のビルドの失敗は継ぐ側に関係しない
- 継ぎは 1 段だけである。継ぐパーサの `queries` に書いた継ぎも、継ぐパーサのファイルの中の継ぎ（nvim-treesitter のクエリの `; inherits:`）もたどらない
- tree-sitter-javascript の `queries/highlights-jsx.scm` は、JSX のタグの名前を `@tag`、属性の名前を `@attribute` で捕まえ、それぞれ色の種類 `tag` と `attribute`（[色の設定](#見た目の設定)の表）の色が付く（FR-330）。同梱の iceberg では、オーナーの nvim（iceberg.vim と nvim-treesitter）で `.tsx` に出る色と同じ `#b4be82` と `#a093c7` になる
- `highlights-jsx.scm` が `@tag` で捕まえるのは小文字で始まるタグ（`div`、`span`）だけである。大文字で始まるコンポーネントのタグ（`<Baz />`）は、tree-sitter-typescript のクエリの大文字で始まる名前の規則で `type` の色になり、nvim（nvim-treesitter のクエリはコンポーネントも `@tag.builtin` か `@tag` にする）の `tag` の色とは違う

2026-11-27 に、`make dist` の配布物の本体を tmux の中で起動し、上の例の設定で `.ts` と `.tsx` のファイルを開いて、`import`、`from`、`export`、`const`、`return` に予約語の色が付くことと、起動し直して開いたときも同じ色が付くことを確かめた（tmux 3.4、git 2.43.0、gcc 13.3.0）。

##### 後に書いたパターンの色を付ける

パーサによっては、ハイライトのクエリが、後に書いたパターンを優先する前提で並んでいる。
例えば tree-sitter-c の v0.24.2 は、すべての識別子に当たる `(identifier) @variable` を先頭に書き、定数（`@constant`）と関数名（`@function`）のパターンを後に書く。
既定では先に書いたパターンの色を付けるので、関数名と定数が変数の色になる。
このようなパーサには `"precedence": "last"` を書く（FR-402）。
例は、C、C++、Lua、YAML のパーサを足すものである。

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
- YAML の鍵（`@property`）は `variable` の色になり、値の文字列と見分けられる。Lua では、引数の宣言（`@parameter`）、テーブルの項目の名前（`@field`）も `variable` の色に、メソッド名（`function M:meth()` の定義の `@method` と、`t:call()` の呼び出しの `@method.call`）は `function` の色になる
- 採ったパターンのキャプチャがどれも、写す種類の無い名前（[パーサを足す](#パーサを足す)の表の「ほかの名前」）なら、その範囲には色を付けない。Lua のテーブルの波括弧（`@constructor`）は本文の色になる
- `precedence` だけを変えたときは、server を起動し直せばよい。取得とビルドはやり直さない

2026-12-14 に、`make dist` の配布物の本体を tmux の中で起動し、上の例のパーサの設定で C、C++、Lua、YAML のファイルを開いて、関数名と定数にそれぞれの色が付くことと、YAML の鍵と値の色が分かれることを確かめた（tmux 3.4、git 2.43.0、gcc 13.3.0）。

### 行のテキストオブジェクト

<!-- help-words: line -->

`il` はカーソルの行から行頭と行末の空白を除いた範囲、`al` は行全体（行末の改行を含めない）を指すテキストオブジェクトである。
`dil` で行の中身を消し、行そのものは残す。

### LSP

<!-- help-words: lsp hover definition implementation typeDefinition references rename codeAction documentSymbols workspaceSymbols peek.* -->

Go のファイルを開くと、gopls を子プロセスとして起動する。
gopls は PATH から探す。
設定は要らない。

| 操作 | 結果 |
|---|---|
| 編集して誤りを作る | 行の左に `E`、誤りの箇所に下線が出る。カーソルをその行に置くと、最下行に `E compiler: declared and not used: y` のように内容が出る |
| `K` か `<leader>lh` | カーソルの位置の識別子の説明をポップアップで出す。次のキーで閉じる。`<C-w>w` でフォーカスを入れるとスクロールでき、`<Esc>` で閉じる |
| `<C-]>` か `<leader>lD` | 定義へ移動する。別のファイル（標準ライブラリの `fmt/print.go` など）の定義なら、そのファイルを開く。定義のファイルは新しいタブで開く。`<C-o>` で元の位置へ戻り、`<C-i>` で定義へ進み直す（[タブとジャンプ](#タブとジャンプ)） |
| `<leader>ld` | 定義の周りの 20 行の写しを、移らずにポップアップで出す。`<C-w>w` の後の `:tabopen` で定義へ移る |
| `gqq`、`gqip` など | 整形する。gopls（v0.24.0）は範囲の整形に対応しないので、全体を整形する。`u` で整形の前に戻せる |
| `:rename 新しい名前` | カーソルの位置の識別子の名前を変える。タブで開いていないファイルは、タブを増やさずに変えて書き出し、変えたファイルの一覧を最下行に出す。編集を禁止したファイルなど、変えられないファイルが 1 つでもあれば、どのファイルも変えずにそのファイルを知らせる。`u` で戻るのはカーソルのあるタブのファイルだけで、書き出したファイルは戻らない（戻すには、もう一度 `:rename 元の名前` を打つ） |
| `:w` | 書き出す前に整形する |
| （開いた直後） | gopls がワークスペースを読み込む間の進み具合（`$/progress`）を、画面の右下に `gopls: ` を付けた表題で出す（[拡張機能の進み具合](#拡張機能の進み具合)） |

ほかの操作は [LSP と DAP の既定のキー](#lsp-と-dap-の既定のキー) にある。
カーソルの行の診断を、最下行ではなくカーソルの近くのポップアップに出すこともできる（[診断のポップアップ](#診断のポップアップ)）。

言語サーバーを変える、保存の前の整形をやめるといった設定は、`extensions.settings.lsp` に書く。
項目は `go doc -u ./cmd/vi-imitation-ext-lsp settings` と `serverConfig` にある。

言語サーバーが異常終了すると、メッセージの行に「言語サーバー gopls が終了した。再起動する（1/3 回目）」と出して起動し直す。
起動し直す回数の上限は `extensions.settings.lsp.maxRestarts`（既定は 3）である。
上限に達すると、それからは起動しない。
そのときのメッセージには、最後に終了した回の言語サーバーの標準エラー出力から 3 行まで選び、` / ` で繋いで添える。
LSP の拡張機能は、標準エラー出力の末尾の 40 行を持っている。
そのうち、`error`、`panic`、`fatal`、`exception` のどれか（大文字と小文字は区別しない）の直後に `:` が続く部分を持つ最初の行（以下、理由の行。`Error:`、`TypeError:`、`panic:`、`fatal error:`、`ValueError:` など）を 1 行目に置き、続けて末尾の 2 行を置く。
node の例外の `Error: …` の後に `at …` の行が続く出力や、Go の `panic: …` の後にスタックが続く出力でも、理由の行が出る。
スタックの `…/runtime/panic.go:860` の行や、`/work/panic/main.go:5` のように語をパスに含む行は、語の直後が `:` でないので選ばない。
理由の行が末尾の 2 行に含まれるとき（Python の Traceback の最後の `ValueError: …` など）と、理由の行が無いときは、末尾の 3 行（3 行より少なければその行だけ）を置く。
理由でない行が語と `:` の並びを含むと（node の例外のオブジェクトの表示の中の `error: [Circular *1],` など）、それが最初に当たればその行が出る。
node のその表示は理由の行 `Error: …` より後にあるので、ふつうは理由の行が先に当たる。
理由の行が末尾の 40 行より前にあると、出ない。

たとえば、gopls（v0.25.0）に知らない引数を渡して起動すると、次のように出る（2026-12-15 に確かめた）。

```text
言語サーバー gopls が終了した。再起動の回数の上限（1 回）に達したので、もう起動しない。標準エラー出力の末尾: gopls: unknown flag: -no-such-flag / Usage: / gopls help [<subject>]
```

pyright-langserver（1.1.410）を `--stdio` なしで起動すると、理由の行 `Error: Connection input stream is not set. …` の後に `at …` の行が 4 行続き、メッセージは `標準エラー出力の末尾: Error: Connection input stream is not set. …` で始まる（2026-12-15 に確かめた）。

1 行は先頭の 200 バイトまでで、超えた分は `…` に替える。
色の指定などの端末の制御の列と制御文字は除き、不正な UTF-8 は `�` に替える。
標準エラー出力が無ければ、添えない。
メッセージの行は端末の幅で切れる（`:messages` の履歴の行も同じく切れる）。
標準エラー出力のすべては、`--log` を付けて起動したときの記録に `extension stderr` の行として残る（[デバッグの案内](debugging.md)）。

#### 診断のポップアップ

<!-- help-words: diagnostic.* cursorHold.delayMs -->

カーソルを止めると、カーソルの行の診断をすべて、カーソルの近くのポップアップに出せる（nvim の `CursorHold` の自動コマンドで `vim.diagnostic.open_float` を開く設定に当たる）。
設定ファイルに次のように書くと、キーを打たずに 100 ミリ秒が経ったら出す。
同梱の `config.example.jsonc` もこの値にしている。
本体の既定は Vim と同じく出さず、止まったとする時間は 4000 ミリ秒（Vim の `'updatetime'` の既定）である。

```jsonc
{
  "diagnostic": { "popup": true },
  "cursorHold": { "delayMs": 100 },
}
```

実行中は `:option.set diagnostic.popup true`（出す）、`:option.toggle diagnostic.popup`（切り替える）、`:option.set cursorHold.delayMs 100` で変える。
変えた値は、次のキーから効く。

同梱の `config.example.jsonc` の設定で、gopls（v0.21.0）が型の誤りを出した Go のファイルの 6 行目にカーソルを止めると、次のように出る（2026-11-21 に tmux の中で確かめた）。

```text
✘    6     x := f()
✘    7     ╭─診断──────────────────────────────────────────────╮
     8 }   │ 1. compiler: declared and not used: x (UnusedVar) │
~          │ 2. compiler: not enough arguments in call to f    │
~          │     have ()                                       │
~          │     want (int) (WrongArgCount)                    │
~          ╰───────────────────────────────────────────────────╯
```

- 1 つの診断は「番号. 出どころ: 本文 (コード)」で、出どころとコードが無ければ省く。重要度の重い順（誤り、警告、情報、ヒント）に並べ、診断が 1 つでも番号を付ける
- 本文は、印の列の印と同じ色の名前（`sign.diagnostic.error` など。[配色](#配色)）で色を付ける
- 出すのはノーマルモードで、キーの列の途中でなく、マクロを記録していないときだけである。インサートモードの間、`d` などの後、ビジュアルモードとコマンドラインモードの間は出さない
- 止まったと知らせるのはキーを打ってから 1 回だけで、出した後は、次のキーを打ってまた止まるまで出し直さない。起動した直後も、キーを打つまでは出さない
- ホバーなど、ほかのポップアップが出ている間は出さない
- 出したポップアップは、ホバーと同じく、次のキー、カーソルの移動、タブの移動で閉じる。ファイラのペインを開いてフォーカスがそちらへ移ったときと、ペインでキーを打ったときも閉じ、元の画面でキーを打つまでは出さない。診断が変わっただけでは閉じない。`<C-w>w` でフォーカスを入れるとスクロールできる
- 出す設定にすると、最下行には診断の本文を出さない

nvim と違う点は次のとおりである。

- nvim の `open_float` は、コードを持つ診断の行末に ` [コード]` も付ける（コードを本文に付ける `format` と合わせると 2 回出る）。ここでは「本文 (コード)」の 1 回にしている
- 窓の幅はホバーと同じく 80 列までで、nvim のように画面の幅までは広げない
- nvim の窓は `i` や `v` を打っても、文字を打つかカーソルを動かすまで残る。ここでは次のキーで閉じる

印の列の診断の印を nvim と同じ記号にするには、`symbols` に `"sign.diagnostic.error": "✘"` などと書く（[記号](#記号)。同梱の `config.example.jsonc` に例がある）。

#### インレイヒント

<!-- help-words: lsp.inlayHints.toggle -->

言語サーバーが対応していれば、変数の型や引数の名前（インレイヒント）を本文の間に出せる（nvim の `vim.lsp.inlay_hint.enable` に当たる）。
本体の既定は nvim と同じく出さない。
`extensions.settings.lsp.inlayHints` を `true` にすると出す。
言語サーバーごとに変えるときは、`servers` の言語サーバーの設定に `inlayHints` を書く（最上位の値より優先する）。
同梱の `config.example.jsonc` は出す設定にしている。

gopls は、ヒントの種類ごとに有効にする設定が要る（既定はどれも出さない）。
gopls の設定は、言語サーバーの設定の `settings.gopls` に書く。
`servers.go` を書くと既定の go の設定を置き換えるので、`command` と `rootMarkers` も書く。

```jsonc
{
  "extensions": {
    "settings": {
      "lsp": {
        "inlayHints": true,
        "servers": {
          "go": {
            "command": "gopls",
            "rootMarkers": ["go.work", "go.mod", ".git"],
            "settings": {
              "gopls": { "hints": { "assignVariableTypes": true, "parameterNames": true, "rangeVariableTypes": true } },
            },
          },
        },
      },
    },
  },
}
```

この設定で gopls（v0.21.0）を使うと、次のように出る（2026-11-22 に tmux の中で確かめた）。

```text
  13 →   n int := add(a: 1, b: 2)↲
  14 →   s int, err error := strconv.Atoi(s: "42")↲
  16 →   for i int, v string := range []string{"日本", "b"} {↲
```

TypeScript の vtsls も、ヒントの種類ごとに有効にする設定が要る。
vtsls の設定は、言語サーバーの設定の `settings.typescript.inlayHints` に書く（`javascript` のファイルは `settings.javascript.inlayHints`）。
vtsls は設定を空の section で問い合わせ、LSP の拡張機能は `settings` の全体で答える（nvim 0.12.5 と同じ）。

```jsonc
"vtsls": {
  "fileTypes": ["typescript"],
  "command": "vtsls",
  "args": ["--stdio"],
  "rootMarkers": ["tsconfig.json", "package.json", ".git"],
  "settings": {
    "typescript": {
      "inlayHints": {
        "parameterNames": { "enabled": "literals" },
        "variableTypes": { "enabled": true },
        "functionLikeReturnTypes": { "enabled": true },
      },
    },
  },
},
```

この設定で vtsls（0.3.0）を使うと、次のように出る（2026-12-02 に tmux の中で確かめた）。

```text
function add(left: number, right: number) : number {
const total : number = add(left: 1, right: 2);
const words : number[] = ["a", "b"].map((w) : number => w.length);
```

- ヒントは文書を開いたとき、変えたとき（150 ミリ秒ごとにまとめる）、言語サーバーが問い合わせ直しを求めたときに問い合わせる。問い合わせている間に打った編集では、ヒントは前の結果のまま、本文と一緒に動く
- カーソルはヒントの上に置かない。`j` と `k` の列はヒントの幅も数える（nvim 0.12.5 と同じ）
- 色は `colors` の `inlayHint` で変える（[配色](#配色)）。書かなければ `nontext` の色になる
- 実行中は `:lsp.inlayHints.toggle` で、出す、出さないを切り替える。今のバッファで出していれば、どの言語サーバーでも出さないことにする。切り替えた値は、後から開くファイルにも効く。キーに割り当てるには、`keymap` に `{ "command": "lsp.inlayHints.toggle" }` を書く（[keymap から Ex コマンドを呼ぶ](#keymap-から-ex-コマンドを呼ぶ)）

#### 言語を足し、言語サーバーを mise で入れる

既定の言語サーバーは Go の gopls だけである。
ほかの言語は、`extensions.settings.lsp.servers` に言語サーバーを名前（`pyright`、`vtsls` など）で書き、受け持つファイルの種類を `fileTypes` に書く。
`extensions.activation.lsp` には、そのファイルの種類の起動の契機を足す。
`fileTypes` を省くと、名前をファイルの種類として、その種類だけを受け持つ（`"python": { … }` のように、鍵にファイルの種類を書く書き方も読める）。
言語サーバーの実行ファイルは、vi-imitation が取ってこない。
[mise](https://mise.jdx.dev/) で入れる前提で、言語サーバーごとに mise の道具の ID（`mise`）を書いておくと、見つからないときに入れ方を案内する。

```jsonc
{
  "extensions": {
    "settings": {
      "lsp": {
        "servers": {
          "pyright": {
            "fileTypes": ["python"],
            "command": "pyright-langserver",
            "args": ["--stdio"],
            "rootMarkers": ["pyproject.toml", "setup.py", ".git"],
            // 版は、自分の mise の設定（~/.config/mise/config.toml）に書いた版に合わせる
            "mise": "npm:pyright@1.1.410",
          },
        },
        // true にすると、見つからないときに mise に入れさせてから起動する（既定は false で、案内だけ）
        // "autoInstall": true,
      },
    },
    "activation": { "lsp": [{ "on": "filetype", "pattern": "python" }] },
  },
}
```

`mise` には固定した版を書く。`npm:pyright` のように版を省くか、`npm:pyright@latest` と書くと、設定の誤りになる（どちらも、自動で入れたときにその時点の最新版が入るため）。

`command` が PATH で見つかれば、`mise` と `autoInstall` に関わらず、そのまま起動する。
ただし、見つかったのが mise の shim で、`mise which <command>` が失敗する（版が決まっていない）ときは、見つからなかったものとして扱う。
見つからないときの動きは、`autoInstall` で選ぶ。

| `autoInstall` | 見つからないときの動き |
|---|---|
| `false`（既定） | メッセージの行に `言語サーバー pyright-langserver が見つからない。mise use -g npm:pyright@1.1.410 で入れられる` と出し、何も入れない。同じ言語サーバーの案内は、LSP の拡張機能が動いている間に 2 回出さない（拡張機能が異常終了から起動し直すと、もう一度出しうる）。案内のとおりに入れた後、そのファイルの種類の別のファイルを開くと、言語サーバーを起動する（本体を起動し直してもよい） |
| `true` | mise で道具を入れてから、`mise exec npm:pyright@1.1.410 -- pyright-langserver --stdio` で起動する。入れている間は、画面の右下（[拡張機能の進み具合](#拡張機能の進み具合)）に、表題 `mise` で `npm:pyright@1.1.410 を入れている` と mise の出力の行を出す。mise が PATH に無ければ、案内に戻る |

`autoInstall` は、`servers` の言語サーバーごとにも書け、そちらが優先する。
`autoInstall` で入れた道具は mise の設定ファイルに書かれない。
mise の shim のディレクトリを PATH に置いていると、その道具の shim は PATH で見つかるが、版が決まっていないので起動できない（shim は `No version is set for shim` で終わる）。
vi-imitation は上のとおり、そのような shim を使わずに `mise exec` で起動する。
入れるのに失敗したとき（ネットワークに出られない、プロジェクトの `mise.toml` を信頼していない、など）は、mise と、mise が起動した npm などの誤りの行をメッセージの行に出す。
信頼していない `mise.toml` で止まったときは、内容を確かめてから `mise trust` を打つ。vi-imitation は、利用者の代わりに信頼しない。

#### HTML、CSS、JSON の言語サーバー

npm の `vscode-langservers-extracted` に入っている HTML、CSS、JSON の言語サーバーを使うと、HTML のタグ、属性、属性の値、`<style>` の中の CSS、CSS のプロパティ、JSON のキーなどが[インサートモードの補完](#インサートモードの補完)に出る。
この 3 つは、`servers` の項目に `"snippetSupport": true` を書かないと、補完を返さない。

```jsonc
{
  // .html と .css は既定の対応表に無いので、ファイルの種類を足す
  "fileTypes": { ".html": "html", ".css": "css" },
  "extensions": {
    "settings": {
      "lsp": {
        "servers": {
          "html": {
            "fileTypes": ["html"],
            "command": "vscode-html-language-server",
            "args": ["--stdio"],
            "rootMarkers": ["package.json", ".git"],
            "mise": "npm:vscode-langservers-extracted@4.10.0",
            "snippetSupport": true,
            // css を書かないと、<style> の中の CSS の検査が言語サーバーの中で失敗する
            "settings": { "css": { "validate": true } },
          },
          "css": {
            "fileTypes": ["css"],
            "command": "vscode-css-language-server",
            "args": ["--stdio"],
            "rootMarkers": ["package.json", ".git"],
            "mise": "npm:vscode-langservers-extracted@4.10.0",
            "snippetSupport": true,
            "settings": { "css": { "validate": true } },
          },
          "json": {
            "fileTypes": ["json"],
            "command": "vscode-json-language-server",
            "args": ["--stdio"],
            "rootMarkers": ["package.json", ".git"],
            "mise": "npm:vscode-langservers-extracted@4.10.0",
            "snippetSupport": true,
          },
        },
      },
    },
    "activation": {
      "lsp": [
        { "on": "filetype", "pattern": "html" },
        { "on": "filetype", "pattern": "css" },
        { "on": "filetype", "pattern": "json" },
      ],
    },
  },
}
```

`snippetSupport` は、言語サーバーへ「スニペットの書式の候補を扱える」と名乗り、その候補を一覧に出すかどうかである。
既定は `false` で、gopls、pyright、vtsls の候補は、書かなければ変わらない。
`true` にした言語サーバーの、スニペットの書式の候補を入れると、設定の `snippets` に書いたスニペットと同じく、最初の入力位置にカーソルが移り、`<Tab>` と `<S-Tab>` で入力位置を移れる（[スニペット](#スニペット)）。
例えば、HTML で `<a hr` と打って `href` を入れると、`href=""` が入り、カーソルが引用符の間に移る。
SCSS の引数のある mixin（`@mixin foo($a, $b)`）を `@include` で入れると、`foo(a, b)` が入り、`<Tab>` で引数を移れる。

値の決まった変数（`$TM_FILENAME`、`$CLIPBOARD` など）か変換を使う本文、書式の正しくない本文、展開すると 1 MiB を超える本文の候補を入れようとすると、何も入れずに `候補のスニペットを読めないので、候補を入れなかった: ` に続けて理由を出す。
候補を入れた後に、続けて次の候補の一覧を出すこと（VS Code が `type=""` を入れた直後に値の一覧を出す動き）はしない。1 文字打つか、`<C-@>` を打つと出る。
`>` を打ったときの終了タグの自動の挿入はしない。

#### 言語サーバーと根

言語サーバーは、言語サーバーの名前とワークスペースの根の組ごとに 1 つ起動する（nvim の `vim.lsp` が設定の名前と `root_dir` ごとに 1 つの client を起動するのと同じ）。

- 根は、ファイルを開くたびに、そのファイルのディレクトリから親へ `rootMarkers` をたどり、目印のあるディレクトリにする。無ければファイルのディレクトリにする
- 同じ根のファイルは、ファイルの種類が違っても 1 つのプロセスを共有する。根の違うファイル（別のリポジトリ、モノレポの別のプロジェクト）には別のプロセスを起動する
- `didOpen` の `languageId` は、`languageId` を書けばその値、書かなければファイルの種類の名前である。`fileTypes` に複数の種類を書いた言語サーバーでは書かない
- ある根のファイルをすべて閉じると、10 分後にその根の言語サーバーを止める（nvim は閉じても残す）。その前に同じ根のファイルを開けば、動いている言語サーバーをそのまま使う。時間は `extensions.settings.lsp.idleStopMs`（ミリ秒）で変え、`0` にすると止めない

TypeScript の言語サーバー（vtsls）で `.ts`、`.tsx`、`.js`、`.jsx` を 1 つのプロセスで受け持つには、次のように書く。

`.tsx` と `.jsx` は本体の既定のファイルの種類の表に無いので、設定ファイルの最上位の `fileTypes`（[設定ファイルの項目](#設定ファイルの項目)）にも足す。

```jsonc
{
  "fileTypes": { ".tsx": "typescriptreact", ".jsx": "javascriptreact" },
  "extensions": {
    "settings": {
      "lsp": {
        "servers": {
          "vtsls": {
            "fileTypes": ["typescript", "typescriptreact", "javascript", "javascriptreact"],
            "command": "vtsls",
            "args": ["--stdio"],
            "rootMarkers": ["tsconfig.json", "jsconfig.json", "package.json", ".git"],
            "mise": "npm:@vtsls/language-server@0.3.0",
          },
        },
      },
    },
    "activation": {
      "lsp": [
        { "on": "filetype", "pattern": "typescript" },
        { "on": "filetype", "pattern": "typescriptreact" },
        { "on": "filetype", "pattern": "javascript" },
        { "on": "filetype", "pattern": "javascriptreact" },
      ],
    },
  },
}
```

`fileTypes` を書かずに `"typescript"` と `"typescriptreact"` を別の鍵で書くと、別の言語サーバーとして 2 つのプロセスの組を起動し、片方の編集がもう片方に保存まで届かない。
同じファイルの種類を、起動する条件（`when`。[言語サーバーをプロジェクトの宣言で選ぶ](#言語サーバーをプロジェクトの宣言で選ぶ)）の無い 2 つの言語サーバーに書くと、設定の誤りになる。
ただし、既定の gopls（鍵は `go`）と同じ種類を受け持つ、条件の無い言語サーバーを書いたときは、既定の gopls を使わない。

##### Python の仮想環境

pyright は、仮想環境を `python.pythonPath` の設定でしか受け取らない。
`pythonVenvSetting` に、仮想環境の python を入れる設定の場所（section と項目を `.` でつないだもの）を書くと、根から仮想環境を探し、見つかればその `bin/python` の絶対パスを入れて渡す。

```jsonc
{
  "extensions": {
    "settings": {
      "lsp": {
        "servers": {
          "pyright": {
            "fileTypes": ["python"],
            "command": "pyright-langserver",
            "args": ["--stdio"],
            "rootMarkers": ["pyproject.toml", "setup.py", ".git"],
            "pythonVenvSetting": "python.pythonPath",
            "settings": { "python": { "analysis": { "typeCheckingMode": "basic" } } },
          },
        },
      },
    },
  },
}
```

- 仮想環境は、根から親へ、各ディレクトリの `.venv`、`venv` の順に探し、無ければ有効にした仮想環境（絶対パスの `VIRTUAL_ENV`）を使う（デバッグの拡張機能と同じ探し方）。uv のワークスペースのメンバーは自分の `.venv` を持たないが、親へたどってワークスペースの根の `.venv` に届く
- 見つからなければ入れない。言語サーバーは PATH の python を使う
- `settings` に同じ場所の値を書いていても、見つかった仮想環境の値で置き換える
- 仮想環境は、言語サーバーと根の組を作るとき（その根の最初のファイルを開いたとき）に探す。後から `uv sync` で `.venv` を作ったときは、`:lsp.root --markers` で言語サーバーを起動し直すと、探し直す（目印で探した根なら根は変わらない。`:lsp.root .` は、根より深いディレクトリのファイルで打つと、そのファイルのディレクトリが根になるので使わない）
- `settings` の section は、`python.analysis` のような `.` で区切った問い合わせにも、`settings.python.analysis` の値で答える
- 空の section（`""`）と section の無い問い合わせには、`settings` の全体で答える（nvim 0.12.5 と同じ）。vtsls はこの形で問い合わせるので、`settings.typescript.inlayHints` に書いたインレイヒントの設定が届く

##### 根を見る、指定する

| コマンド | 結果 |
|---|---|
| `:lsp.root` | カーソルのあるバッファの言語サーバーの名前、実行ファイル、根、根の決め方（`指定した` か `目印で探した`）、仮想環境の python（`pythonVenvSetting` を書いた言語サーバーだけ。根の中に無く `VIRTUAL_ENV` のものを使っているときは、そう添える）、`VIRTUAL_ENV` で渡した仮想環境（`pythonVenvEnv` を書いた言語サーバーだけ）、言語サーバーを選んだ理由（同じファイルの種類に `when` を書いた言語サーバーがあるときだけ）を最下行に出す |
| `:lsp.root <ディレクトリ>` | そのディレクトリを、カーソルのあるバッファの言語サーバーの根にする。相対パスはバッファのファイルのディレクトリから解く（`:lsp.root ..` はファイルの親のディレクトリ）。`~/` も使える。バッファのファイルがその下に無いディレクトリは誤りになる |
| `:lsp.root --markers` | 指定した根をやめ、目印で探す根へ戻す。`when` を書いた言語サーバーの条件も調べ直す（[言語サーバーをプロジェクトの宣言で選ぶ](#言語サーバーをプロジェクトの宣言で選ぶ)） |

- 根を指定すると、同じ言語サーバーで開いているバッファのうち、そのディレクトリの下のものを、新しい根の言語サーバーへ移す。移したバッファの診断は、新しい言語サーバーが付け直す
- 受け持つバッファが残らなくなった言語サーバーは止める
- 根が変わらなかったとき（目印で探した根のままの `:lsp.root --markers`、今と同じディレクトリの指定）と、既に動いている根の言語サーバーへ移ったときは、その言語サーバーを起動し直し、仮想環境を探し直す
- 指定した根は、本体を終えるまで、その言語サーバーの、後から開くそのディレクトリの下のファイルにも効く

上の 2 つの設定で、uv 0.13.4 のワークスペース（根の `pyproject.toml` と `.venv`、メンバーの `packages/member`）のメンバーのファイルを開いて `:lsp.root` を打つと、次のように出る（2026-11-27 に pyright 1.1.410 と vtsls 0.3.0 で確かめた。`<ws>` はワークスペースの根）。
メンバーの依存（`import six`）は解け、`.ts` と `.tsx` を開いても vtsls のプロセスの組は 1 つで、`.ts` の保存前の編集が `.tsx` の診断に効いた。

```text
言語サーバー pyright（pyright-langserver）、根 <ws>/packages/member（目印で探した）、仮想環境 <ws>/.venv/bin/python（python.pythonPath に入れた）
```

##### 言語サーバーをプロジェクトの宣言で選ぶ

同じファイルの種類に言語サーバーを複数書き、`when` に起動する条件を書くと、ファイルを開いたときにプロジェクトの宣言で 1 つを選ぶ（nvim の設定で、プロジェクトごとに pyright と ty、vtsls と TypeScript 7 を切り替えるのに当たる）。
選ばなかった言語サーバーは起動しない。

- `when` を書いた言語サーバーを名前の順に調べ、条件に合った最初のものを使う。どれも合わなければ `when` の無い言語サーバーを使い、それも無ければ言語サーバーを使わない
- `when` の無い言語サーバーは、1 つのファイルの種類に 1 つまで書ける
- 条件は、その言語サーバーの根（`rootMarkers` か `:lsp.root` で指定した根）から調べる
- 調べた結果は、言語サーバーと根の組ごとに覚える（見つからなかった結果も覚える）。`:e!` で開き直すか、ほかのファイルを開くだけでは選び直さない
- 依存を入れた後（worktree を作ってから `pnpm install` した、など）や `pyproject.toml` を書き換えた後は、そのファイルで `:lsp.root --markers` を打つ。条件を調べ直し、選ぶ言語サーバーが変わったら、そのバッファと、同じ言語サーバーの同じ根で開いているバッファ（`.ts` で打てば `.tsx` も）を新しい言語サーバーへ移し、受け持つバッファの無くなった前の言語サーバーを止める。同じ根で 2 つの言語サーバー（vtsls と TypeScript 7 など）が動いているのに気づいたときも、`:lsp.root --markers` で 1 つにまとまる
- `:lsp.root` に、選んだ理由（どのファイルのどの宣言か、どのパッケージのどの版か）が出る

| 条件 | 書き方 | 合うとき |
|---|---|---|
| TOML の表 | `"toml": { "file": "pyproject.toml", "tables": { "tool.ty": true, "tool.pyright": false } }` | 根から親へ `file` をたどり、`tables` の表のどれかを持つ最初のファイルで、表ごとに、持つ（`true`）か持たない（`false`）かが一致するとき。どのファイルも持たなければ、どの表も持たないものとして判定する。`[tool.ty]`、`[tool.ty.rules]`、`[[tool.ty.overrides]]`、`[tool]` の下の `ty.x = …` のどれも `tool.ty` を持つと数える（インラインの表の中は数えない） |
| npm の版 | `"npm": { "package": "typescript", "version": ">=7.0.0-0" }` | 根から Git の根まで親へ `node_modules/<package>/package.json` を探し、最初に見つかったものの `version` が範囲に入るとき。範囲は `>=`、`>`、`<=`、`<`、`=` の比較で書き（`>= 7` のように演算子と版の間に空白を置いてもよい）、空白で並べると「かつ」（`>=5 <7`）、`\|\|` で区切ると「または」になる。`^` と `~` は書けない。`>=7` は `7.0.0-beta` のような prerelease の版を含まないので、TypeScript 7 の beta や RC にも合わせるには `>=7.0.0-0` と書く |

両方を書くと、両方に合うときに合う。

プロジェクトの依存として入れた言語サーバー（`.venv/bin/ty`、pnpm のワークスペースのメンバーの `node_modules/.bin/tsc`）を使うには、`commandSearch` を書く。

| `commandSearch` | 探す場所 |
|---|---|
| `node` | 根から Git の根までの `node_modules/.bin`、無ければ PATH |
| `python` | 根から探した Python の仮想環境の `bin`、無ければ PATH |
| `path` | PATH だけ |
| 書かない | PATH だけ（今までどおり） |

プロジェクトの中で見つかった実行ファイルは、`mise` の案内と自動で入れる扱いを通らずにそのまま起動する。

`pythonVenvEnv` を `true` にすると、根から探した仮想環境（`pythonVenvSetting` と同じ探し方）のディレクトリを、環境変数 `VIRTUAL_ENV` で言語サーバーに渡す。
`ty server` は、自分の実行ファイルの位置から仮想環境を探さないので、これで渡す。
根の中に仮想環境が無ければ渡さない（本体を起動したシェルの `VIRTUAL_ENV` があれば、それが残る）。

pyproject.toml の宣言で pyright と ty を切り替え（両方の宣言があれば pyright、`[tool.ty]` だけなら ty、宣言が無ければ pyright）、`typescript` が 7 以上のプロジェクトでは vtsls の代わりに TypeScript 7 の言語サーバーを使うには、次のように書く。

```jsonc
{
  "extensions": {
    "settings": {
      "lsp": {
        "servers": {
          "pyright": {
            "fileTypes": ["python"],
            "command": "pyright-langserver",
            "args": ["--stdio"],
            "rootMarkers": ["pyproject.toml", "setup.py", ".git"],
            "pythonVenvSetting": "python.pythonPath",
          },
          "ty": {
            "fileTypes": ["python"],
            "command": "ty",
            "args": ["server"],
            "commandSearch": "python",
            "pythonVenvEnv": true,
            "rootMarkers": ["pyproject.toml", "setup.py", ".git"],
            "when": { "toml": { "file": "pyproject.toml", "tables": { "tool.ty": true, "tool.pyright": false } } },
          },
          "vtsls": {
            "fileTypes": ["typescript", "typescriptreact", "javascript", "javascriptreact"],
            "command": "vtsls",
            "args": ["--stdio"],
            "rootMarkers": ["tsconfig.json", "jsconfig.json", "package.json", ".git"],
          },
          "tsgo": {
            "fileTypes": ["typescript", "typescriptreact", "javascript", "javascriptreact"],
            "command": "tsc",
            "args": ["--lsp", "--stdio"],
            "commandSearch": "node",
            "rootMarkers": ["tsconfig.json", "jsconfig.json", "package.json", ".git"],
            // TypeScript 7 の beta や RC（7.0.0-beta など）にも合わせる
            "when": { "npm": { "package": "typescript", "version": ">=7.0.0-0" } },
          },
        },
      },
    },
  },
}
```

pnpm のワークスペースの根の `package.json` が `typescript` に依存しないと、根の直下のファイル（`vitest.config.ts` など）では `<根>/node_modules/typescript` が見つからず、メンバーで TypeScript 7 を使っていても vtsls を選ぶ（そのファイルを開くと vtsls がもう 1 つ起動する）。

2026-12-09 に、uv 0.13.4 のワークスペース（根の `pyproject.toml` に `[tool.ty.rules]`、メンバーの `pyproject.toml` に宣言なし、依存に ty 1.3.0）のメンバーのファイルと、pnpm 12.26.0 のワークスペースのメンバー（`typescript` 7.0.2 と 5.9.3）のファイルで、上の設定を確かめた（そのときの `version` は `>=7`）。
ty はワークスペースの根の `.venv/bin/ty` で起動し、メンバーの依存（`import six`）を解いて型の誤りの診断を出し、pyright は起動しなかった。
TypeScript 7.0.2 のメンバーでは、メンバーの `node_modules/.bin/tsc` で起動してホバーが出て、vtsls は起動しなかった。5.9.3 のメンバーでは vtsls を選んだ。
`:lsp.root` は次のように出た（`<ws>` と `<ts>` はワークスペースの根）。

```text
言語サーバー ty（ty）、根 <ws>/packages/member（目印で探した）、VIRTUAL_ENV に <ws>/.venv を渡した。条件に合った: <ws>/pyproject.toml に [tool.ty] がある
言語サーバー tsgo（tsc）、根 <ts>/packages/new（目印で探した）。条件に合った: <ts>/packages/new/node_modules/typescript/package.json の版 7.0.2 が >=7 に入る
言語サーバー vtsls（vtsls）、根 <ts>/packages/old（目印で探した）。条件付きの候補に合わなかった: tsgo は <ts>/packages/old/node_modules/typescript/package.json の版 5.9.3 が >=7 に入らない
```

TypeScript 7 の言語サーバーは、ファイルの診断を pull 型（`textDocument/diagnostic`）でしか返さないので、それに対応するまでは診断が出ない。
pnpm の `node_modules/.bin/tsc` は、PATH の `node` を呼ぶシェルのスクリプトなので、PATH に動く `node` が要る。
2026-12-09 の確かめでは、mise の設定の場所（`XDG_CONFIG_HOME`）を変えた環境で本体を起動すると、mise の shim の `node` が「node is not a valid shim」で終わり、`tsc` も終了した。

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

### DAP によるデバッグ

<!-- help-words: dap debug.* breakpoint.* -->

デバッグアダプターは、既定で Delve（`dlv dap`）を使う。
`dlv` は PATH から探す。
設定は要らない。

1. 止めたい行で `<leader>db` を打つ。行の左に `B` が出る。もう一度打つと消える。条件を付けるときは `:breakpoint.conditional i == 3` を打つ
2. `<leader>dc` を打つ。デバッグを始めたバッファのファイルのあるディレクトリのパッケージをビルドして実行し、ブレークポイントで止まる。止まった行の左に `=>` が出て、最下行に「停止した（breakpoint）」が出る
3. `<leader>dn`、`<leader>di`、`<leader>do` で 1 行ずつ進む。`=>` とカーソルが止まった位置へ移る
4. `<leader>dc` で続ける。デバッグ対象が終わると「デバッグを終了した」が出る
5. 途中でやめるときは `<leader>dt` を打つ。`<leader>dr` は始め直し（Delve は `restart` に対応するので、終えずにビルドし直して始め直す）、`<leader>dl` は前回と同じ設定で始める

デバッグ対象の標準出力（`fmt.Println` の出力など）と Delve の出力は、`<leader>du` で開くペインの出力の区画（`Console`）に出る（[デバッグの情報のペイン](#デバッグの情報のペイン)）。
デバッグが失敗したときの理由も、この区画で読む。

ほかの拡張機能も、ファイルと行を指定してブレークポイントを置き、消せる（[ブレークポイントを足し、消す](#ブレークポイントを足し消す)）。
開いていないファイルに置かれたものは、そのファイルを開いたときに `B` が出て、ペインのブレークポイントの区画には開く前から並ぶ。

#### 式の値を見る

<!-- help-words: debug.evaluate debug.watch -->

止まっている間に、変数の上で `<leader>dh`（`debug.evaluate`）を打つと、選んでいるフレームで評価した値が、カーソルの近くのポップアップに `名前: 型 = 値` で出る。
`K` は、止まっている間も、言語サーバーの型とドキュメントを出す。

| したいこと | 打つもの |
|---|---|
| 変数の値を見る | 変数の上で `<leader>dh`。`user.profile.name` の `profile` の上なら `user.profile` を評価する |
| 添字や関数の呼び出しを含む式の値を見る | ビジュアルモードで `items[0]` などを選んで `<leader>dh` |
| 打った式の値を見る | `:debug.evaluate a + b` |
| 値の子を開く、長い値を読む | `<C-w>w` でポップアップへ入り、`▸` の行で `<CR>`。`<Esc>` で閉じる |
| 値の全文を、画面の幅で折り返して読む、ヤンクする | `<C-w>w` でポップアップへ入り、値の行で `K`（[値の全文](#値の全文)） |
| 式を `Watches` の区画に足す | `<leader>dw`（`debug.watch`）。式の決まり方は `<leader>dh` と同じで、`:debug.watch 式` でもよい |

- ポップアップは、`K` と同じく、中へ入らなければ次のキーで閉じる
- 構造を持つ値は、1 段開いて出る。要素の多い列は、`Scopes` の区画と同じく 100 ずつ出る
- 1 行に収まらない値と、改行を含む値は、下に折り返して全文が出る。構造を持つ値では、「値の全文」の行を開くと出る。アダプターが自分で切った値（vscode-js-debug の長い文字列など）は、切れたまま出る
- 折り返しの幅は 80 列の窓に合わせてあるので、80 列より狭い端末では、全文の各行の右の端が窓の外に出る。中へ入って `K` を打つと、画面の幅で折り返した全文が出る
- 型の名前が長くて値が入らないときは、型の途中を `…` に切る。`*`、`[]`、`map[string]`、`func(…)` のような、型の種類が分かる頭は残る。値の無い項目の型か名前を切ったときは、後ろに「（値が無い）」と出る
- `foo().bar` の `bar` や `a[0].b` の `b` の上では、手前が変数の名前でないので評価せず、選んで評価するよう知らせる。前の行が `.` で終わり、次の行に続く式も同じである。途中で改行した式は、選んで評価するのが確実である
- 選んだ式は、デバッグ対象の中で評価する。`items.push(1)` のような式は、デバッグ対象の値を変える
- Delve は、`double(1)` のような関数の呼び出しを評価しない（`call` を付けるよう求める誤りが出る）
- 動いている間は評価しない。値を待つ間に続行かステップ実行をしたら、前の停止の値は出さない
- `<leader>dw` は、デバッグしていない間も足せる。ペインは開かず、足したことをメッセージの行に出す。同じ式が既にあれば足さない
- どちらも、ドットリピート（`.`）には記録しない

#### 値の全文

次の所で `K` を打つと、カーソルの項目の値の全文（アダプターが返した値の全部）が、画面の中央のポップアップに出る。

- `<leader>dh` の値のポップアップの中（`<C-w>w` で入ってから。値のポップアップは閉じて全文に替わる）
- デバッグの情報のペインの `Watches` と `Scopes` の区画

長い行は、端末の幅と設定 `lineWrap.enabled` に依らず、窓の幅で折り返して出る。
`gj` と `gk` で折り返した行を動き、`<C-d>` と `<C-u>` で送り、`<Esc>` で閉じる。

| したいこと | 打つもの |
|---|---|
| 改行の無い値を、文字単位でヤンクする | `0y$` |
| 改行を含む値を、全体でヤンクする | `ggyG`（行単位になる） |

- 折り返しは表示だけで、ヤンクした文字列に改行は増えない。途中に改行があり、改行で終わらない値を元の値のまま入れるには、ペインの `c` を使う
- 区画の `K` で出るのは、同じ区画の `c` が入れるものと同じ文字列である。アダプターが対応していれば `clipboard` の評価の結果なので、区画に出ている値と形が違うことがある
- 値のポップアップの `K` は、式が `long`、`user.profile.name`、`user?.name` のように名前を `.` と `?.` でつないだだけの形なら、同じく `clipboard` で評価し直す。`items[0]`、`f()`、`a + b`、`items.push(1)` のようなほかの式では、子の行も含めて評価し直さず、ポップアップが持っている値を出す（もう一度実行しないため）
- アダプターが自分の上限で切った値は、`K` でも `c` でも切れたままになる。`clipboard` で評価し直しても同じである。2026-12-24 に確かめた上限は、Delve 1.27.2 の文字列が 4096 バイト、スライスとマップが 64 要素、debugpy 1.8.22 の `list` が 60 要素ほどである。値のポップアップで評価し直さない式の値は、これより短く切れることがある。要素の多い列は、`Scopes` の区画で開くと残りを読める
- 端末多重化ソフト（tmux、herdr）の外では、デバッグの情報のペインも中央のポップアップなので、区画で `K` を打つとペインが閉じて全文に替わる。全文を `<Esc>` で閉じてもペインは戻らないので、`<leader>du` で開き直す
- 値の無い項目、スコープの見出し、`more` の行と、動いている間は、知らせるだけで何も出さない。`Watches` の評価の誤りの行では、誤りの全文が出る
- マクロの再生の中の `K` は、全文を開くところまでである。続きのキーは全文のポップアップに届かないので、マクロで値を取るにはペインの `c` を使う

#### デバッグの情報のペイン

<!-- help-words: debug.toggleUI -->

`<leader>du`（`debug.toggleUI`）で、デバッグの情報を出すペインを開け閉めする（オーナーの nvim の nvim-dap-view に当たる）。
端末多重化ソフト（tmux、herdr）の中では元のペインの下に分割したペイン、外では画面の中央のポップアップに出す。
閉じてもデバッグは止まらず、開き直すと、閉じている間の出力と停止を含めた最新の中身が出る。

ペインの上の端の見出しの行に区画が並び、選んだ区画だけが下に出る。
`<Tab>` と `<S-Tab>`（`]v` と `[v`、最初と最後は `[V` と `]V`）で区画を回し、名前の後の `[S]` などのキーでその区画へ直に移る。
見出しの区画の名前を押しても移る。

| 区画（キー） | 中身 | 区画の中のキー |
|---|---|---|
| `Watches`（`W`） | 足した式ごとの `式 = 値`。止まるたびと、スレッドの区画でフレームを選び直したときに、選んでいるフレームで評価し直す（この区画を出しているときだけ。ほかの区画を出している間は評価せず、この区画に切り替えたときに、最新の停止で評価する）。値が構造を持てば開いて子を出す（子の読み方はスコープの区画と同じ）。評価の誤りは、その式の行に誤りの色で出る。動いている間は評価せず、前の中身を残す。足した式は、デバッグを終えても本体を終えるまで残る（ファイルには書かない）。デバッグの前にも足せる | `<CR>` 開閉、`[[` 親の項目へ、`a` 式を末尾に足す、`i` 式をカーソルの式の前に差し込む、`e` 式を書き換える（今の式を初めの中身にして聞く）、`d` 式を消す、`s` 値を書き換える（式は `setExpression` で。アダプターが対応していなければ知らせる）、`c` 値をレジスターへ入れる（アダプターが対応していれば `clipboard` の評価の結果。`"ac` のように名前を付ければそのレジスターへ、付けなければ無名のレジスターへ入れ、`y` と同じくホストのクリップボードにも入る。値が改行で終わるときは行単位、ほかは文字単位。評価の誤りの行では誤りの全文をポップアップに出す）、`K` 値の全文を出す（[値の全文](#値の全文)） |
| `Scopes`（`S`） | 選んでいるフレームのスコープと変数の木（`名前: 型 = 値`）。重くないスコープを開いて出し、子を持つ変数は `<CR>` で開いたときに読む。要素の多い列は 100 ずつ出し、`more: 残り N 個` を開くと、その行が続きに置き換わる。動いている間は変数を読めず（開くと知らせ、止まったら開く）、前の中身を残し、先頭に「動いている」の行を出す（止まったら、カーソルの行と開閉を保って読み直す） | `<CR>` 開閉、`[[` 親の項目へ、`s` 値を書き換える（今の値を初めの中身にして聞く。アダプターが対応していなければ知らせる）、`c` 値をレジスターへ入れる（`Watches` の `c` と同じ規則）、`K` 値の全文を出す（[値の全文](#値の全文)） |
| `Exceptions`（`E`） | アダプターの例外のフィルター（有効なら `[x]`、無効なら `[ ]`）。初めはアダプターが既定としたものが有効で、切り替えた状態はアダプターごとに本体を終えるまで覚え、次のデバッグの開始でも送る。デバッグしていない間は、最後に使ったアダプターのフィルターを出し、切り替えると次の開始で送る。フィルターを持たないアダプターでは、そのことを出す | `<CR>` 有効と無効を切り替える（そのアダプターの動いているセッションへすぐ送る。Delve のように、デバッグ対象が動いている間は受け付けないアダプターには、次に止まったときに送る） |
| `Breakpoints`（`B`） | すべてのブレークポイント（`ファイルの名前:行`、条件、確かめられていなければその印、ディレクトリ）。右にプレビューが出る（ペインが広いとき） | `<CR>` その位置を開く、`d` 消す |
| `Threads`（`T`） | セッション（2 つ以上のとき）、スレッド、フレーム（`関数の名前  ファイルの名前:行  ディレクトリ`）の木。止まったスレッドに「止まっている」、続行とステップ実行の送り先がそれと違えば「送り先」が付き、それらを開いて出す。選んでいるフレームに色が付く。止まらずに動いている間も、始めたらスレッドが出る（その後に始まったスレッドは、止まるまで名前の代わりに `スレッド <ID>` で出る） | `<CR>` フレームを選んでその位置を開く（スコープの区画がそのフレームを出す。同じセッションの中なら送り先のスレッドは替えない。別のセッションのフレームなら、そのセッションが続行とステップ実行の送り先になり、メッセージの行に出る。ソースのファイルが無いフレームは移らずに知らせる。セッションとスレッドでは開閉で、覗くだけ）、`s` カーソルのセッションかスレッドを今のセッションと送り先にする、`t` 隠した（subtle の）フレームを出す、`f` フレームを絞り込む文字列を聞く、`o` 絞り込みを反転する |
| `REPL`（`R`） | 下の入力の行（`> `）に式を打って `<CR>` で送ると、`> 式` の行と、選んでいるフレームで評価した結果を出力に書き足す。止まっていないときはフレームを付けずに評価する。値が構造を持てば、子を 1 段だけ（100 個まで）字下げして出す。空のまま `<CR>` を打つと、前の式を評価し直す。例外で止まったときは、例外の中身（型、メッセージ、スタックトレース）もここに出る。出力は本体を終えるまで残る。止まっている間は、打つたびに、アダプターが選んでいるフレームで求めた式の続き（`obj.` の後の属性の名前など）の候補が入力の行の上に出る（下の注） | 入力の行はノーマルモードで始まり、`i` などで打ち始める。`<Up>` と `<Down>`（ノーマルモードでは `k` と `j` も）で、打った文字列で始まる入力の履歴をたどる（区画に移ってすぐの `k` で、前に送った式が出る）。`<C-w>w` で出力と入力の行の間を移る。候補の一覧を出している間は、`<Tab>`、`<C-n>`、`<Down>` と `<S-Tab>`、`<C-p>`、`<Up>` で選び、`<CR>` か `<C-y>` で入れる（[入力の行の補完](#入力の行の補完)のキー）。`<C-Space>` で一覧を出し直す。ノーマルモードでは `C`、`S`、`R` などが区画の切り替えになる |
| `Console`（`C`） | 今のセッションのデバッグ対象の出力。標準エラー出力は誤りの色で出る。`important` の出力はメッセージの行にも出る。デバッグが終わった後も、次に始めるまで読める | `]s`、`[s` 出すセッションを替える |

- 出力の `\r\n` は 1 つの改行にし、行を書き直すための `\r`（進み具合の表示）は改行にする
- 出力の端末の色の並び（`\x1b[31m` など）は、取り除いて色を付けずに出す
- ペインの中の `W`、`B`、`E` は区画の切り替えなので、そのモーションは使えない（nvim-dap-view と同じ）
- 例外で止まったときは、メッセージの行に「例外で止まった（例外の ID、止まった条件: 説明）」が出る（アダプターが `exceptionInfo` に対応しなければ、アダプターが止まったときに添えた文）
- デバッグ対象の出力は `Console` にだけ出し、`REPL` には出さない（nvim-dap の REPL は出力も書き足す）
- `REPL` の長い結果は、入力の行にいるままホイールで読み返せる（[マウス](#マウス)）。キーで読み返すときは、`<C-w>w` で出力へ移る
- `Watches` と `Scopes` の `c` は、入れたことを知らせない（`y` と同じ）。履歴に積むには大きすぎる値と、クリップボードへ送るには大きすぎる値だけ、`y` と同じくメッセージの行に出る。nvim-dap-view の `c` は `+` のレジスターへ入れて知らせる。この本体に `+` のレジスターは無く、無名のレジスターに入れた値がクリップボードへ送られる。使えない名前（`".c` など）は E354 になる。続けて打った `c` は打った順に入り、マクロ（`qq"Acjq` の後の `5@q` など）の中の `c` は、入れ終えてから次のキーへ進む。64 MiB に近い値は入れずに、大きすぎることを知らせる。nvim-dap-view のスコープの区画に `c` は無く、この本体で足したものである
- 区画を切り替えた直後、読み直すまでの間は、先頭に「読み直しています」の行が出る（前の停止の値と見分けるため）。ステップ実行を続けて打っている（前のステップ実行から 0.35 秒の内に打った）ときは、止まってから区画を読み始めるまでに約 0.12 秒の待ちがあり、その間に次のステップ実行を打つと、その停止の区画は読まない（続けて打ったときに遅れないため）。1 回だけ止めたときは、すぐ読む
- デバッグ対象が終わった（アダプターが `exited` か `terminated` を知らせた）とき、または `<leader>dt` で終え始めたときは、アダプターの終わりを待つ間を待たずに、`Threads`、`Scopes`、`Watches` の区画を「デバッグは終わった」に替える。子のセッションだけが終わったときは、残ったセッションの中身に替える。この間に REPL に打った式は評価せず、「デバッグしていない」と出す。「デバッグを終了した」が出るのは、アダプターが終わった後である
- アダプターが `disconnect` に応えた後は、アダプターへの接続を閉じ、1 秒のうちに終わらなければアダプターを止める（デバッグ対象が置いていったプロセスの扱いは次の項。attach で繋いだ相手は止めない）。debugpy 1.8.22 のアダプターは `disconnect` に応えた後も自分では終わらないので、#677 の前は毎回 5 秒待っていたが、2026-12-17 に試したときは、続けた操作から「デバッグを終了した」まで 0.6〜0.7 秒だった（「デバッグ対象が終了した」から 0.1 秒以内）。`disconnect` に応えないアダプターは、今までどおり最長 5 秒待つ。終わりの知らせは、デバッグ対象が自分で終わったときは終了コードを添えて「デバッグを終了した（終了コード 0）」と出る（「デバッグ対象が終了した」はすぐ上書きされるため。`:messages` には両方残る）。`<leader>dt` や始め直しで止めたときは添えない（debugpy は止めた対象の終了コードを 247 のような数で送るため）
- デバッグ対象が終わる前に起こして置いていったプロセス（`subprocess.Popen` で起こして待たない子など）は、アダプターを早く終わらせても、#677 の前と同じく、`disconnect` に応えてから 5 秒の後に止まる。それより先に自分で終われば、そのまま終わる。次のデバッグを始めたとき（`<leader>dc`）と始め直したとき（`<leader>dr`）は、その時点で止まる（次のデバッグとポートやファイルを取り合わないため）。アダプターを見張るプロセスだけが外から強制終了されたときは、残していたプロセスは止まらず、自分で終わるまで残る（#677 の前も同じ）
- すべてのセッションのデバッグ対象が終わり、アダプターの終わりを待っている間に `<leader>dc` を打つと、アダプターの終わりを早め、アダプターが終わってから次のデバッグを始める（もう一度打たなくてよい）。構成が 2 つ以上あれば、待つ間に一覧が出て、選んでいる間はペインを閉じない（`ui.autoClose` でも。一覧をやめたら閉じる）。待ちが 0.5 秒を超えたときは、画面の右下の進み具合に「前のデバッグの後始末を待っています」が出る。待つ間にもう一度 `<leader>dc` を打っても重ねて始めず、`<leader>dt` を打つと次のデバッグを始めない（`<C-c>` ではやめられない。マクロの再生の中では `<C-c>` でやめられる）
- vscode-js-debug で、2 万の要素の列のような評価に時間のかかる式や、10 個ほどのウォッチ式を置いて、ウォッチ式の区画を出しているときは、止まってから読み終えるまで約 0.4〜0.6 秒かかり、その間にステップ実行を打つと約 40 ms（アダプターの request 1 つ分）遅れることがある。vscode-js-debug は送った request を取り消せない（`supportsCancelRequest` を示さない）ので、読み込みの途中で打った `next` が、その後ろに並ぶためである。ほかの区画を出していれば遅れない
- REPL に打った式は、打ったときの停止とフレームで評価する。前の評価を待つ間にステップ実行して、その停止が無くなっていれば評価しない
- REPL の補完の候補は、アダプターの `completions` に、カーソルまでの入力の行を渡して求める（nvim-dap の REPL の補完と同じ）。候補が出るのは、止まっていて、アダプターが補完に対応しているとき（debugpy と vscode-js-debug。Delve は対応していない）だけで、ほかのときは何も出ず、誤りも出ない。アダプターへの問い合わせは一度に 1 つで、答えを待つ間に打った分は、答えが返ってから最後の入力の行だけを問い合わせる（ステップ実行を遅らせないため）。カーソルの前が空白のときは、`<C-Space>` で一覧を出す
- REPL でキーを打った直後（0〜30 ms 後）にステップ実行を打つと、アダプターの `completions` 1 つ分遅れる（3000 個の候補で約 40〜50 ms。debugpy と vscode-js-debug は、送ってある request に応えてから次に応えるため）。REPL に打っていなければ、一覧を出したままでも遅れない。止まった直後と、ステップ実行を続けて打っている間（止まってから約 0.12 秒）は、`completions` を送らずに待つ
- vscode-js-debug が配列の後ろに出す `[index]` は、そのまま入る（VS Code は `index` を選んだ状態で入れるが、本体には入れた文字列の一部を選ぶ口が無い。nvim-dap の REPL の補完も、そのまま入れる）。入れた後に `index` を添字に打ち直す
- nvim-dap の REPL の `[[` と `]]`（前と次のプロンプトの行へ）、構造を持つ結果の `<CR>` での開閉、`.n` などのコマンドは無い。前のプロンプトの行へは、出力で `?^> ` と検索して移れる
- nvim-dap-view のキーのうち、`g?`（区画のキーの一覧。代わりに `<leader>d?`）、`<C-w><CR>`（`switchbuf` を無視して移る）、`<2-LeftMouse>`（2 回のクリック）は無い

`extensions.settings.dap.ui` で、ペインの形を変えられる。

| 項目 | 内容 | 既定 |
|---|---|---|
| `autoOpen` | デバッグを始めたときにペインを開く | `false` |
| `autoClose` | すべてのセッションが終わったときにペインを閉じる | `false` |
| `direction` | 分割の向き（`down` か `right`） | `down` |
| `size` | 元のペインに対する大きさ（1〜99 の百分率） | `25` |
| `sections` | 出す区画と並び（`watches`、`scopes`、`exceptions`、`breakpoints`、`threads`、`repl`、`console`） | 7 つをこの並び |
| `defaultSection` | 初めて開いたときに選ぶ区画（2 回目からは閉じたときの区画） | `watches` |

既定は nvim-dap-view の既定に合わせた。同梱の設定の例は、始めたら開き、終わったら閉じ、最初は `scopes` にしている。

#### デバッグアダプターと構成

Go 以外の言語と、`attach` を使うときは、`extensions.settings.dap` に、デバッグアダプターの表 `adapters` と、ファイルの種類ごとのデバッグの構成 `configurations` を書く。
同梱の設定の例（`config.example.jsonc`）に、Python（debugpy）、JavaScript と TypeScript（vscode-js-debug）、Go（Delve）の例がある。

```jsonc
"dap": {
  "adapters": {
    "go": { "transport": "clientSocket", "command": "dlv", "args": ["dap", "--client-addr=${clientAddr}"], "cwd": "${fileDirname}" },
    "python": { "transport": "stdio", "command": "debugpy-adapter", "aliases": ["debugpy"], "connectFrom": "connect" },
  },
  "configurations": {
    "python": [
      { "name": "今のファイルを実行", "type": "python", "request": "launch", "program": "${file}", "console": "internalConsole" },
      { "name": "debugpy へ attach", "type": "python", "request": "attach", "connect": { "host": "127.0.0.1", "port": 5678 } },
    ],
  },
}
```

`adapters` の項目は次のとおりである。

| 項目 | 内容 |
|---|---|
| `transport` | つなぎ方。`stdio`（起動して標準入出力で話す。既定）、`clientSocket`（拡張機能が待ち受けるソケットへ、起動したアダプターに繋がせる。`dlv dap --client-addr`）、`serverPort`（拡張機能が決めた空いたポートでアダプターを待ち受けさせて繋ぐ。vscode-js-debug の `dapDebugServer.js`）、`server`（既に動いているアダプターの `host` と `port` へ繋ぐ） |
| `command`、`args`、`env`、`cwd` | 起動するアダプターのコマンド、引数、足す環境変数、作業ディレクトリ。`${clientAddr}`（`clientSocket`）と `${port}`（`serverPort`）は、つなぐときに決まる値で、ここにだけ書ける |
| `host`、`port` | `server` のつなぐ先 |
| `adapterID` | DAP の `initialize` で送る名前。省くと表のキー |
| `aliases` | 同じアダプターを引く別の名前（`.vscode/launch.json` の `type` の `debugpy` など） |
| `connectFrom` | 構成のキーの名前。構成がそのキーのオブジェクト（`host` と `port`）を持てば、アダプターを起動せずにそこへ直に繋ぐ（`python -m debugpy --listen` で待つプロセスへの attach） |

構成は `.vscode/launch.json` の構成と同じ形で、`name`、`type`（`adapters` のキー）、`request`（`launch` か `attach`）と、アダプターへ渡す引数を同じ階層に書く。
`type`、`request`、`name` もアダプターへ送る。

`<leader>dc` でデバッグを始めると、次の順に構成の候補を集め、1 つならそれで始め、2 つ以上なら中央のポップアップの一覧で選ばせる。
一覧の項目には、出どころ（`launch.json`、`設定`、`既定`、構成のファイルのパス）が付く。

1. ワークスペースの根の `.vscode/launch.json` の構成。カーソルのあるファイルのディレクトリから上へたどって見つけ、Git の根より上へはたどらない。始めるたびに読み直す
2. 設定の `configurations` の、カーソルのあるバッファのファイルの種類の構成
3. 設定の `configurationFiles` に書いた構成のファイルの、カーソルのあるバッファのファイルの種類の構成（下の「構成を別のファイルに書く」）。ファイルを書いた順に並べ、始めるたびに読み直す
4. 今までの 1 組の設定（`adapter`、`adapterID`、`launch`）。どれも書かず、`adapters` と `configurations` も書かなければ、`dlv dap` の構成 1 つになる

構成の値は、書いた値、`linux` の上書き（`.vscode/launch.json` だけ）、変数の展開、`envFile`、`resolveCommand` の順に当てる。

- 変数は VS Code と同じ書き方で、`${file}`、`${fileDirname}`、`${fileBasenameNoExtension}`、`${relativeFile}`、`${workspaceFolder}`、`${lineNumber}`、`${userHome}`、`${env:名前}`、`${pickProcess}`（自分のプロセスの一覧から選ぶ）などを使える。`${workspaceFolder}` は、`.vscode/launch.json` の構成ではその `.vscode` のあるディレクトリ、設定の構成ではファイルの Git の根（Git の外なら作業ディレクトリ）である
- 知らない変数と、`${command:…}`、`${config:…}` は、始めずに知らせる
- `${input:ID}` は、始めるときに利用者に聞く（下の「始めるときに聞く値」）
- `envFile` は、1 行に 1 つの `名前=値` を読み、`env` に無い名前だけを足す
- `console` が `integratedTerminal` か `externalTerminal` の構成は、`internalConsole` に替えて送り、そのことを知らせる。デバッグ対象の標準入力へは書けないので、入力の要るプログラムは端末で起動してから attach する
- `preLaunchTask`、`postDebugTask`、`serverReadyAction` を含む構成は、無視して続けるかを聞く。`compounds` は候補に出さない
- `${pickProcess}` は、値の全体がその変数だけなら、プロセス ID を数にして送る（dlv の `attach` は数でしか受けない）
- `resolveCommand` に書いた外部のコマンド（`{ "command": ["コマンド", "引数"], "timeoutMs": 10000 }`）は、標準入力に構成と文脈の JSON を受け、標準出力に `{"configuration": {...}}` を返す。返した値で、構成の同じ名前の項目を置き換える（`null` は消す。値の中の `${…}` は展開し直さずに文字のまま送る）。`type` は返せない（アダプターを差し替えることになるため）。`request` を返すと、その値で `launch` か `attach` か（終え方を含む）を決める。venv の python や作業ディレクトリを、始めるたびに決めるのに使う。失敗したとき、期限を超えたとき、JSON が不正なときは始めない。動いている間の `<leader>dt` で止める
- `resolveCommand` は、利用者の設定の構成（設定に書いた構成のファイルの構成を含む）にだけ書ける。`.vscode/launch.json` の構成に書かれていれば、動かさずに知らせて始めない（リポジトリのファイルが、構成を選んだだけでコマンドを動かさないため）。アダプターの起動の方法（`adapters` の `command`、`args`、`env`、`cwd`、`transport`）は、利用者の設定だけが決め、外部のコマンドの出力と `.vscode/launch.json` からは変えられない
- 外部のコマンドが背景に子プロセスを残して終わっても、0 で終わっていれば、それまでに出した JSON を使う
- `.vscode/launch.json` を読めないときと、選んだ構成で始められないときの知らせには、構成と `inputs` に書いた値を入れない（`env` などに認証の情報を書きうるため）。出すのは、`launch.json` のパス、JSONC の誤りの行と桁（「JSONC として不正（3 行目の 41 桁目）」。桁は行の頭からのバイトで数える）、構成の名前、項目の名前（`type`、`request`、`port`、`envFile` など）、変数の書き方（`${input:ID}` など）である。`envFile` を読めないときも、そのパスは出さない（相対パスはワークスペースの根から解く）

`<leader>dl`（`debug.runLast`）と `<leader>dr`（`debug.restart`）は、前回に選んで値を決め終えた構成を、聞き直さず、`resolveCommand` も動かし直さずに使う。
マクロの再生の中の `<leader>dc` も、一覧を出さずに前回の構成で始める（前回が無ければ失敗する）。

#### 構成を別のファイルに書く

設定ファイルを公開の dotfiles で管理していて、仕事用の構成だけを別の場所に置きたいときは、構成を別のファイル（構成のファイル）に書き、そのパスを `configurationFiles` に書く。

```jsonc
// 設定ファイルの extensions.settings.dap
"dap": {
  "adapters": {
    "python": { "transport": "stdio", "command": "debugpy-adapter", "aliases": ["debugpy"], "connectFrom": "connect" },
  },
  "configurationFiles": ["~/work-dotfiles/dap-configurations.jsonc"],
}
```

```jsonc
// ~/work-dotfiles/dap-configurations.jsonc
{
  "configurations": {
    "python": [
      {
        "name": "サービスを起動",
        "type": "python",
        "request": "launch",
        "module": "my_service",
        "args": ["--port", "${input:port}"],
        "console": "internalConsole",
        "resolveCommand": { "command": ["my-debug-tool", "resolve", "${file}"] },
      },
    ],
  },
  "inputs": [
    { "id": "port", "type": "promptString", "description": "ポート", "default": "8000" },
  ],
}
```

- パスは、絶対パスか、`~/` か `${userHome}/` で始まるパスで書く。相対パスと、ほかの変数（`${env:…}`、`${workspaceFolder}` など）は、設定の誤りになる（相対パスを受けないのは、ワークスペースや作業ディレクトリを基準にすると、開いたリポジトリの中のファイルが読まれ、その `resolveCommand` が動きうるため）
- 構成のファイルは JSONC で、`configurations`（設定の `configurations` と同じ形）と `inputs`（設定の `inputs` と同じ形。`split` も書ける）だけを書ける
- 構成のファイルの構成は、設定の構成と同じに扱う。`resolveCommand` を書ける。`${input:ID}` は、そのファイルの `inputs` を先に引き、無ければ設定の `inputs` を引く
- アダプターは、構成の `type` で設定の `adapters` から引く。構成のファイルに `adapters` は書けない（アダプターの起動の方法は、設定だけが決める）
- 一覧の項目の出どころには、設定に書いたままのパスが付く（`サービスを起動  (~/work-dotfiles/dap-configurations.jsonc)`）
- デバッグを始めるたびに読み直す。書き換えた後に、エディタや拡張機能を起動し直さなくてよい
- 無いファイルは、何も知らせずに読み飛ばす。同じ設定ファイルを、そのファイルが無い機械でも使える
- 読めないファイル、JSONC として不正なファイル、形が違うファイル（`adapters` や知らない項目がある、`configurations` が配列の対応でないなど）は、そのファイルの構成を一覧に出さず、始める前にメッセージの行に「構成のファイルを読めない（そのファイルの構成を候補に出さない）: <パス>: <理由>」と出す。理由には、ファイルの中の値を入れない（JSONC の誤りでは「JSONC として不正（3 行目の 41 桁目）」のように行と桁だけを出す。桁は行の頭からのバイトで数える）。ディレクトリ、FIFO、デバイスは読まずに「通常のファイルでない」と出す。ほかに候補が無ければ、始めない。ほかの候補が 1 つだけでも、すぐには始めずに一覧で選ばせる（知らせが開始の知らせで消えないように）
- symlink のファイルも読める（dotfiles のリポジトリから symlink で置ける）
- `.vscode/launch.json` には `configurationFiles` を書けない。構成のファイルの中にも書けない（構成のファイルから別のファイルは足せない）

#### 始めるときに聞く値

構成の値に `${input:ID}` を書くと、始めるときに利用者に聞いた値に置き換える（VS Code の `launch.json` の `inputs` と同じ書き方）。
問いの表 `inputs` は、`.vscode/launch.json` と設定の `dap` と、構成のファイル（上の「構成を別のファイルに書く」）に書ける。
構成のファイルの構成は、そのファイルの `inputs` を先に引き、無ければ設定の `inputs` を引く（`.vscode/launch.json` と同じ引き方）。
`.vscode/launch.json` の構成は、その `launch.json` の `inputs` を先に引き、無ければ設定の `inputs` を引く。
設定の構成と、アダプターの起動の方法（`adapters` の `command`、`args` など）は、設定の `inputs` だけを引く。
1 つの `inputs` の中に同じ `id` が 2 つあれば、後のものを使う（VS Code と同じ）。

```jsonc
"dap": {
  "configurations": {
    "python": [
      { "name": "引数を聞いて実行", "type": "python", "request": "launch", "program": "${file}", "args": ["${input:args}"], "console": "internalConsole" },
      { "name": "debugpy へ attach", "type": "python", "request": "attach", "connect": { "host": "127.0.0.1", "port": "${input:debugpyPort}" } },
    ],
  },
  "inputs": [
    { "id": "args", "type": "promptString", "description": "引数", "split": true },
    { "id": "debugpyPort", "type": "promptString", "description": "debugpy のポート", "default": "5678" },
    { "id": "mode", "type": "pickString", "description": "モード", "options": ["debug", { "label": "テスト", "value": "test" }], "default": "debug" },
  ],
}
```

| 項目 | 内容 |
|---|---|
| `id` | `${input:ID}` の `ID` |
| `type` | `promptString`（1 行の入力）か `pickString`（選択肢から選ぶ）。`command` は扱えない |
| `description` | 問いの文。省くと `id` |
| `default` | `promptString` では入力の初めの中身、`pickString` では先頭に置く選択肢の値 |
| `options` | `pickString` の選択肢。文字列か、`label` と `value` の組。9 つまでは番号のキーで選ぶ問いで、10 から上は中央のポップアップの一覧で選ぶ |
| `password` | 真なら扱えない（入力を隠して聞けないため） |
| `split` | VS Code に無い項目で、設定と構成のファイルの `inputs` にだけ書ける（下の「答えを分けて複数の引数にする」） |

- 1 回の開始で、同じ `ID` は 1 回だけ聞く。聞く順は、構成に書いた順である（`${pickProcess}` も同じ順に並べて聞く。VS Code と同じ）。アダプターの起動の方法にだけ書いた `${input:…}` は、その後に聞く
- 問いを `<Esc>` か `<C-c>` で取り消すと、残りを聞かずに始めない。聞いている間の `<leader>dt` でも始めない
- 扱えない `${input:…}`（`inputs` に無い `ID`、`command`、`password`、`.vscode/launch.json` の `split`）は、何も聞かずに知らせて始めない
- 答えは文字列のまま送る。debugpy の `connect` の `port` と、vscode-js-debug の `attach` の `port` は、文字列の `"5678"` でも繋がる
- `<leader>dl` と `<leader>dr` とマクロの再生の中の `<leader>dc` は、前回の答えを使い、聞き直さない
- `resolveCommand` の外部のコマンドが返した値の中の `${input:…}` は、聞かずに文字のまま送る
- 2 つの問いが続く構成で、2 行を貼り付けるなど、1 つ目の答えの直後に打ったキーが 2 つ目の問いより先に届くと、そのキーはふつうのキーとして処理される。続く問いには、問いが出てから打つ

##### 答えを分けて複数の引数にする

VS Code の `launch.json` には、1 つの答えを複数の引数に分ける書き方が無い（変数の置き換えは、答えを空白で分けない）。
debugpy は `args` を 1 つの文字列で受けるとシェルで分けるが、`console` が `internalConsole` のときは断る（debugpy 1.8.22 の `adapter/clients.py`）。
このため、設定の `inputs` の項目に `split` を書けるようにした。

- `split` が真の項目の `${input:ID}` が、配列の要素の全体なら、答えを ASCII の空白（とその連続）で分けた複数の要素にする。`"args": ["${input:args}"]` に `foo  bar` と答えると、`["foo", "bar"]` になる
- 空の答えと、空白だけの答えは、要素を作らない
- 全角の空白とタブでは分けない。引用符とバックスラッシュは解かない（`"a b"` は `"a` と `b"` の 2 つになる）。オーナーの nvim の `vim.split(vim.fn.input("Args: "), " ", { trimempty = true })` と同じ分け方である
- 配列の要素の一部（`"--x=${input:args}"`）と、配列の外（`env` の値など）では、答えを 1 つの文字列のまま入れる
- `.vscode/launch.json` の `inputs` には書けない。書かれていれば、その項目を使う構成を始める前に知らせ、始めない（VS Code の `inputs` のスキーマは知らない項目を許さないので、他人と共有するファイルに持ち込まないため）

空白を含む引数を渡したいときは、`split` を付けない別の変数にして、配列の要素に分けて書く。
`pytest -k` の式は空白を含みうるので、`split` を付けずに `"args": ["-s", "${file}", "-k", "${input:pytestK}"]` と書く（空の答えの `-k ""` はどのテストも選ぶ）。
分ける引数と分けない引数を両方渡すときは、`"args": ["${input:args}", "--name", "${input:name}"]` のように 2 つの変数を並べる。

`<leader>dt` の終え方は、構成の `request` で変わる。
`launch` で始めたデバッグ対象は終わらせる。
`attach` で繋いだデバッグ対象は、置いたブレークポイントを外し、止まっていれば続けさせてから切り離し、動かし続ける。
拡張機能が起動したアダプターは止め、`server` と `connectFrom` で繋いだアダプターは止めない。

Linux では、拡張機能が強制終了されても、拡張機能が起動したアダプターと、アダプターが起動したデバッグ対象は残らない（拡張機能はアダプターを見張りのプロセスの下で起動する）。
Linux 以外では、アダプターが後始末をしないデバッグ対象（vscode-js-debug の node など）が残りうる。

#### 複数のセッション

アダプターが子のセッション（DAP の `startDebugging`）を求めると、拡張機能は親のセッションの下に子のセッションを始める。
vscode-js-debug は `launch` と `attach` の後に、デバッグ対象の node ごとに子のセッションを求め、ブレークポイントでは子のセッションが止まる。
debugpy は、デバッグ対象が `subprocess` で Python の子のプロセスを起こすと、子のプロセスごとに子のセッションを求める。
子のセッションの構成が `connectFrom` のキー（debugpy の `connect`）を持てばそこへ直に繋ぎ、持たなければ親と同じアダプターとつなぎ方にする。

- 止まった位置の印は、止まっているセッションごとに付く。止まったときのメッセージには、セッションが 2 つ以上あればセッションの名前（`Subprocess 12345` など）が付く
- セッションが止まったとき、今のセッションが無いか動いていれば、止まったセッションが今のセッションになり、カーソルがその位置へ移る。今のセッションが止まっている間に別のセッションが止まっても、カーソルは動かない（印とメッセージだけが出る）
- `<leader>dc`、`<leader>dn` などの続行とステップ実行は、今のセッションが止まっていればそれに、動いていれば止まっているほかのセッションへ送る（そのことがメッセージの行に出る）。親と子が同時に止まったときは、`<leader>dc` を続けて打つと、止まっているセッションを順に続けられる
- `<leader>dp` の一時停止は、今のセッションの止まったスレッドへ送る。一度も止まる前は、スレッドを持つセッション（vscode-js-debug では子のセッション）へ送る
- ブレークポイントは、すべてのセッションへ送る。どれかのセッションが確かめられたものは、確かめられた印で出す
- `<leader>dt` は、子のセッションを先に終えてから親を終える。子のセッションの終え方は、親の `launch` か `attach` で決まる（`launch` した親の子は、子のプロセスも終わらせる）
- 子のセッションだけが終わっても（子のプロセスが終わった）、親のセッションは続く
- `<leader>dr` は、アダプターが `restart` に対応していれば（dlv と vscode-js-debug）、終えずに `restart` を送る。対応していなければ（debugpy）、終えてから前回の構成で始め直す
- アダプターが条件付きのブレークポイントに対応していなければ、条件付きのブレークポイントは置かず（確かめられなかった印で出る）、そのことを知らせる
- `<leader>dr` で Delve がビルドに失敗したときは、「デバッグを終了した（restart に失敗した: …）」で理由が出る。コンパイルの誤りの中身は、ペインの出力の区画に出る

vscode-js-debug の `dapDebugServer.js` への `attach` は、`port`（`--inspect` で待つ node）で繋ぐ。
`processId` を書いた `attach` は、プロセスを選んでも、既定のポート（9229）へ繋ごうとして失敗する。
`processId` からデバッグ対象の node に inspector を開かせる処理は、`dapDebugServer.js` に無い（2026-11-25 に、手元の vscode-js-debug 1.117.0 の `dapDebugServer.js` で、`processId` で attach して確かめ、ソースに `processId` を読む処理が無いことを読んだ）。
プロセスに後から繋ぐときは、`kill -USR1 <プロセス ID>` で node に inspector を開かせて（既定は 9229）から、`port` の構成で `attach` する。

### ACP のエージェント

<!-- help-words: acp -->

ACP（Agent Client Protocol）で話すコーディングエージェントを子プロセスとして起動し、プロンプトを送る。
エージェントには既定が無いので、`extensions.settings.acp.agent` に起動のコマンドを書く（[設定ファイル](#設定ファイル)の例）。
`agent` には `command`、`args`、`env` を書ける（`go doc -u ./cmd/vi-imitation-ext-acp settings`）。
書かずに `:acp.prompt` か `<Leader>k` を打つと、「エージェントが設定されていない（設定の agent.command に書く）」と出る。
この `agent.command` は、設定ファイルの `extensions.settings.acp.agent.command` のことである。

| 操作 | 結果 |
|---|---|
| ビジュアルモードの `<Leader>k`（`acp.ask`） | 選んだ範囲について質問する（[選んだ範囲について質問する](#選んだ範囲について質問する)） |
| `:acp.prompt <プロンプト>` | プロンプトを送る。最初の 1 回でエージェントを起動する |
| `:acp.cancel` | 処理中のプロンプトと質問を取り消す。返答のペインに `[cancelled]` が出る |
| `:acp.show` | 閉じた返答のペインを、中身を保って開き直す |

返答は、いまのペインの右に開くペインに出る。フォーカスはコードの側に残る。
ペインには、送ったプロンプト（`> ` で始まる行）、エージェントが使ったツールの要約（`[tool` で始まる行）、返答、終わりの印（`[end_turn]`）が順に出る。
続きは、ペインに移って一番下の入力の行に打ち、`<CR>` で送る。
前に送った文は `<Up>` で呼び戻せる。
処理中に送った文は断られるが、これも `<Up>` で呼び戻せる。

- `:acp.prompt` と `<Leader>k` は、別々の会話とペインを使う。入力の行の前置きは、`:acp.prompt` のペインが `> `、質問のペインが `質問> ` である
- ペインは `:q` で閉じる。閉じている間に届いた返答も、`:acp.show` か次の送信で開いたときに出る。2 つのペインを両方閉じたときは、最後に送った会話のペインが先に開く
- 端末多重化ソフト（tmux、herdr）の外では、ペインの代わりに画面の中央のポップアップに出る。閉じるまでコードを操作できない。ノーマルモードの `<Esc>` で閉じる
- 長い行は、`lineWrap.enabled` が `true` なら折り返して出る（[長い行の折り返し](#長い行の折り返し)）。`false`（既定）なら右の端で切れるので、`:set wrap` を打つか、`<C-w>w` で出力へ移って `$` などで右へ動いて読む

エージェントがツールの実行の許可を求めると、画面の下に問いと `[1] Allow once` のような選択肢が出る。
番号のキーで選び、`<Esc>` で取り消す。
選んだ答えは、最下行に「問いに「Allow once」と答えました」のように出る。
エージェントがツールを続けて呼ぶと、問いも続けて届く。
2 件目からは最下行の先頭に `問い 2:` のように何件目かが出て、前の問いへの答えが問いの上に出る。
問いを出している間は、番号と `<Esc>` 以外のキー（`:output` など）は捨てられ、捨てた数が問いの上に出る。
答え終わってから打ち直す。

#### 選んだ範囲について質問する

<!-- help-words: acp.ask -->

コードの範囲をビジュアルモードで選び、`<Leader>k` を打つと、画面の下に「質問: これは何をしている？」の入力の行が出る。
`<CR>` でそのまま送り、書き換えてから `<CR>` を打つと別の質問になる。
`<Esc>` で取り消すと、何も送らない。

エージェントには、質問、ファイルのパス、行の範囲、選んだテキストが届く。
テキストはバッファから取るので、保存していない変更も含む。
2 回目からの質問は、同じ会話の続きとして届く。

初めに入っている文は、設定の `ask.prompt` で変えられる。
空の文字列にすると、空の入力の行で始まる。

```jsonc
{
  "extensions": {
    "settings": {
      "acp": {
        "agent": { "command": "claude-agent-acp" },
        "ask": { "prompt": "この範囲の役割を 3 行で説明して" },
      },
    },
  },
}
```

質問の会話は読み取りだけで、エージェントはファイルの編集とコマンドの実行をできない。
編集を頼むときは `:acp.prompt` を使う。

- **claude-agent-acp では**、使えるツールをファイルの読み取りと検索（`Read`、`Grep`、`Glob`）に絞る。2026-12-24 に claude-agent-acp 0.119.2 と Claude Code 2.1.357 で、書き換えを頼んでもファイルが変わらないことを確かめた
- claude-agent-acp では、Claude Code のフックも動かさない。開いているリポジトリの `.claude/settings.json` と `.claude/settings.local.json` は読まず、利用者の設定に書いたフックも止める
- このため、**リポジトリの `CLAUDE.md` は自動では読まれない**。規約を踏まえて答えてほしいときは、質問に「CLAUDE.md を読んで」と書く。利用者の `CLAUDE.md`（`~/.claude/CLAUDE.md`）は読まれる
- 選んだ範囲のほかは、エージェントがディスクのファイルを読む。ほかの所の保存していない変更は届かないので、踏まえて答えてほしいときは先に保存する
- **ほかのエージェント（opencode など）では**、ツールもフックに当たるものも絞れない。エディタを通した書き込みと、権限の確認は断るが、エージェントが自分のツールで書き込むことは止められない

`<Leader>k` は、コードの側で範囲を選んで打つ。
返答のペインの出力で選んで打つと、送らずにそのことを知らせる。返答について続けて訊くときは、ペインの入力の行に打つ。
端末多重化ソフトの外のポップアップでは、出力で選んだ返答の文がそのまま質問の対象になる。
打った直後に次のキーを打ってカーソルが動いたときも、選択範囲がずれているおそれがあるので送らない。選び直して打つ。

ノーマルモードの `<Leader>k` には割り当てが無い。
範囲を選ばずに `:acp.ask` を打つと、「ビジュアルモードで範囲を選んでから呼ぶ」と出る。
前の質問に答えている間は、次の質問の入力の行を出さない（`:acp.cancel` で取り消せる）。
マクロの再生の中では使えない。

### git の HEAD の版と見比べる

<!-- help-words: git.diffHead -->

`<Leader>gd`（`:git.diffHead`）を打つと、カーソルのあるバッファのファイルの、git の HEAD の版を、いまのペインの左に開いた新しいペインの client のタブに出し、ファイルのタブと見比べる（[2 つのファイルを見比べる](#2-つのファイルを見比べる)）。
左が HEAD の版、右がファイルで、カーソルは右のファイルのペインに残る（diffview.nvim と同じ並び）。
HEAD の版のタブの名前は `HEAD:<リポジトリの根からのパス>` で、編集を禁止したファイルでないバッファである。
`do` で HEAD の内容をファイルへ取り込める。HEAD の版への `dp` は E21 になる。
見比べるのは保存していない変更を含むバッファの中身で、ファイルを書き出さなくてよい。
HEAD の版は、作業ツリーへ取り出すときと同じ改行の変換（`.gitattributes` の `eol`、`core.autocrlf`）を通して読む。シンボリックリンクは、リンクの先のファイルの HEAD の版と見比べる。

- 見比べる相手は HEAD（最後のコミット）で、index（`git add` した内容）ではない。gitsigns の `:Gitsigns diffthis`（nvim でよく `<leader>gd` に割り当てる）は、既定では index と見比べるので、`git add` した後の結果が違う
- 左のペインの client が繋ぐのを待っている間（最長 30 秒）にもう一度打つと、待っていることを知らせて断る

- 端末多重化ソフトの外では見比べられない（メッセージの行にそのことが出る）
- git のリポジトリの外のファイル、HEAD に無いファイル（まだコミットしていないファイル）、ファイルでないバッファでは使えない
- 本体を `git commit` の `GIT_EDITOR` にして起動したときも、環境変数の `GIT_DIR` などは使わず、ファイルを含むリポジトリの HEAD を読む
- 行の印は持たない（要件定義 7 章の未決事項）。カーソル行の blame は [カーソル行の blame を見る](#カーソル行の-blame-を見る)、ファイルの更新履歴は [ファイルの更新履歴から見比べる](#ファイルの更新履歴から見比べる) にある

### ブランチとの差分があるファイルを見比べる

<!-- help-words: git.changes git.changesHead -->

`<Leader>gV`（`:git.changes`）を打つと、既定のブランチとの merge-base と作業ツリーの間で違うファイルの一覧を、画面の中央のファインダーに出す（nvim の diffview.nvim の `:DiffviewOpen origin/main...HEAD` に当たる。MR の差分と同じ範囲に、まだコミットしていない変更を足したもの）。
`<Leader>gv`（`:git.changesHead`）は、HEAD との差分（作業ツリーの変更。`:DiffviewOpen HEAD` に当たる）の一覧を出す。

一覧の行は `<種類>  <パス>` で、種類は次のとおりである。
打った文字でパスを絞り込み（ファジーファインダーと同じく、語の文字が順に現れる行を残す）、`<C-n>`、`<C-p>` で動いて `<CR>` で選ぶ。
一覧はパスの順のままで、点数で並べ替えない。

| 種類 | 意味 | 選んだとき |
|---|---|---|
| `M` | 変えた（モードだけを変えたものを含む） | ファイルを右のペインのタブに開き、比べる元の版を左に開いたペインで見比べる |
| `A` | 足した（比べる元に無い） | ファイルを開き、空の版と見比べる |
| `?` | 追跡していない（`.gitignore` などで無視したものは出ない） | `A` と同じ |
| `R` | 名前を変えた（`<元> -> <先>`） | 先のファイルを開き、比べる元の元の名前の版と見比べる |
| `T` | ファイルの種類を変えた | `M` と同じ |
| `D` | 消した（作業ツリーに無い） | 比べる元の版だけを、ファイルのペイン（右のペイン）のタブに開く。左の見比べのペインは閉じる |

比べる元の版のタブの名前は `<比べる元>:<パス>`（`origin/main...HEAD:cmd/foo.go` など）で、編集を禁止したファイルでないバッファである。
[HEAD の版と見比べる](#git-の-head-の版と見比べる)ときと同じく、`do` で比べる元の内容を取り込め、`dp` は E21 になる。
選んだ後のカーソルは、右のペイン（ファイル）にある。
そのまま続けて一覧を開き、次のファイルを選んでよい。左右のどちらのペインから一覧を開いても、前に開いた比べる元の版のタブとその見比べのペインは閉じ、次のファイルは右のペインに開いて、新しい比べる元の版が左に開く。ペインは左右の 2 つのままである。
左が比べる元の版、右がファイルの並びは、diffview.nvim（左が比べる元、右が作業ツリーで、カーソルは右）と同じである。

- tmux は、閉じたペインの幅を左隣のペインへ渡す。このため、ファイルのペインの左に別のペイン（シェルや拡張機能の木など）があると、比べる元の版のペインを閉じた幅は左隣へ行く。本体は、ファイルのペインの左に版や木を開くたびに、その左に並ぶペイン（左隣、その左隣、… と左端まで）の幅を覚えておき、次に左に開く前に、覚えた幅より広がったペインを覚えた幅へ戻す（#439、#579）。このため、ファイルを選び直してもファイルのペインは狭くならない
- この戻し方は、閉じたペインの幅を受け取って広がったのか、利用者が手で境目を動かして広げたのかを区別しない。「A | B | ファイル」のように左に 2 つ以上のペインを並べて、手で A を広げても、次にファイルを選んで版を開き直すと、A と B は前に版を開いたときの幅へ戻る。手で狭めたペインは、狭めたままにする
- 拡張機能が見比べの版のペインの左に木を開いた（「木 | 版 | ファイル」。mrreview-vi の変更ファイルの木）まま、ファイルを移ると、最初の 1 回だけファイルのペインが木の幅の半分ほど狭まる（200 列の tmux で、左に何も無いときは 99 → 88 列、左に 30% のシェルがあるときは 69 → 61 列。#584）。木は版のペインを割って開くので版だけが狭まり、版を開き直すときに木の右の残りをファイルと版で半分ずつに割り直すためである。その後は、木を開いたまま何度移っても、木を閉じて開き直しても狭まり続けない
- herdr では狭くならない
- herdr app は、閉じたペインの幅を左隣のペインへ渡すことも、左隣とファイルのペインに分けることもある。本体は、比べる元の版のペインが閉じる直前の、版とファイルのペインと左隣のペインの幅を覚えておき、次にファイルのペインの左に版を開くときに、mod に割った後のペインをその幅へ合わせさせる（左隣へ渡った幅は取り戻す。#735）。このため、ファイルを選び直してもファイルのペインと左隣のペインは狭くも広くもならない。版を開いている間に手で動かした境目の幅は、そのまま残る。版のペインは、ペインの幅の端数のため、1 桁広く（狭く）なることがある。版が閉じている間に左のペインを広げた分は、版を開き直すと版とファイルへ戻る。取り戻すのは、左隣がエディタのペイン（拡張機能の木など）のときだけで、シェルなどのペインが受け取った幅は取り戻さない。版が閉じている間に herdr app の窓の大きさを変えたときは、左隣は動かさず、版とファイルを閉じる前の比で分ける。版を開いた後に幅を合わせるので、herdr app では版が開くまでが少し長くなる。mod を入れ直す前（古い mod）は、今までどおり半分に割る

比べる元は `:git.changes` の引数で替えられる。

| 引数 | 比べる元 |
|---|---|
| 省く | `origin/HEAD`（clone したときの既定のブランチ）、`origin/main`、`origin/master`、`main`、`master` の最初に在るものと HEAD の merge-base |
| `<ブランチ>...` か `<ブランチ>...HEAD` | そのブランチと HEAD の merge-base（`:git.changes origin/develop...`） |
| `HEAD`、ブランチ、タグ、コミット | そのコミット（`:git.changes main` は main の先と比べるので、merge-base の後の main の変更も出る） |

右の側はいつも作業ツリーのファイルなので、`main..HEAD` のような 2 点の範囲と、`main...feature` のような右の側が HEAD でない範囲は使えない。
よく使う比べる元は、キーマップの `args` で割り当てる（[keymap から Ex コマンドを呼ぶ](#keymap-から-ex-コマンドを呼ぶ)）。

```jsonc
{
  "keymap": {
    "normal": {
      "<Leader>gm": { "command": "git.changes", "args": "origin/develop..." },
    },
  },
}
```

- 一覧を作るリポジトリは、カーソルのあるバッファのファイルを含む作業ツリーである。ファイルでないバッファと、ファイルが作業ツリーの外（`git commit` のメッセージの `COMMIT_EDITMSG`、`/tmp` のメモ）のときは、いまの client の作業ディレクトリを含む作業ツリーである。worktree の中ではその worktree のブランチの差分になる
- 本体を `git commit` の `GIT_EDITOR` にして起動したときも、環境変数の `GIT_DIR` などは使わない。コミットのメッセージを書きながら、コミットする変更の一覧を見られる
- 名前の変更は、git が索引で見つけたもの（`git mv` したもの）だけを `R` にする。`git mv` せずに名前を変えたファイルは `D` と `?` の 2 行になる
- モードだけを変えたファイル（`chmod +x`）は、行の末尾に `（モード 100644 -> 100755）` が出る。中身が同じなら、見比べても違いは出ない
- サブモジュール、追跡していない入れ子のリポジトリ（`?  nested/` のように末尾に `/` の付いた行）、シンボリックリンクは一覧に出るが、選んでも開かずに知らせる
- 端末多重化ソフトの外、git の作業ツリーの外、まだコミットの無いリポジトリ、比べる元が見つからないときは、一覧を開かずにメッセージの行に理由が出る。差分が無ければ「<比べる元> との差分はありません」と出る
- 浅いクローン（`git clone --depth`）で比べる元との共通の祖先が履歴に無いときは、そのことと `git fetch --unshallow` が出る
- 比べる元と索引（`git add` した内容）の比較（diffview.nvim の `--cached`）と、索引と作業ツリーの比較（引数なしの `:DiffviewOpen`）は持たない
- 消したファイルの版には、構文の色が付かない

### カーソル行の blame を見る

<!-- help-words: git.blameLine -->

`<Leader>gb`（`:git.blameLine`）を打つと、カーソル行を最後に変えたコミットを、カーソルの近くのポップアップに出す（nvim の gitsigns.nvim の `blame_line({ full = true })` に当たる）。
ポップアップにはフォーカスが移らず、次のキーかカーソルの移動で消える。

```text
1a2b3c4  Bob  2026-12-17 10:20 +0900

change two

body paragraph
```

1 行目は、短いハッシュ、作者、作者の日時（作者の時間帯）で、空の行の後はコミットメッセージの全文である。

- blame するのは、保存していない変更を含むバッファの中身である。保存していない行を足したり消したりしていても、カーソル行の中身に対応するコミットが出る。ファイルを書き出さなくてよい
- 末尾に改行の無いファイルの最後の行は、`fixendofline`（既定で真）で書き出すときに改行が付く分を、変わったとはみなさない。最後の行の文字を変えたか、最後に行を足したときは、まだコミットしていない行と出る
- まだコミットしていない行（保存していない変更で足した行、変えた行、`git add` しただけの行）では、「まだコミットしていない行です」と出る
- worktree の中ではその worktree で blame する。本体を `git commit` の `GIT_EDITOR` にして起動したときも、環境変数の `GIT_DIR` などは使わない
- ファイルでないバッファ、git の作業ツリーの外のファイル（`.git` の中と bare のリポジトリを含む）、git が追跡していないファイル、まだコミットの無いリポジトリ、空のファイルでは、ポップアップを出さずにメッセージの行に理由が出る。git が 10 秒以内に終わらないときも、そのことが出る
- その行を含む hunk の差分（gitsigns.nvim の `full` が足すもの）と、行末に blame を出し続ける機能は持たない

### ファイルの更新履歴から見比べる

<!-- help-words: git.fileHistory -->

`<Leader>gh`（`:git.fileHistory`）を打つと、カーソルのあるバッファのファイルを変えたコミットの一覧を、新しい順に、画面の中央のファインダーに出す（nvim の fzf-lua の `git_bcommits` に当たる）。
一覧でコミットを選ぶと、そのコミットの時点の版を左に開いたペインに出し、右のファイルと見比べる。

```text
2026-12-16 a2b0cb5 piplupflipper  fix: 利用者が止めたときは…
2026-12-02 282d6e6 Bob            rename to new
2026-12-01 e49c453 Alice          second change（old.txt）
```

一覧の行は、作者の日付、短いハッシュ、作者、件名である。
打った文字で行の全体（日付、ハッシュ、作者、件名）を絞り込み（ファジーファインダーと同じく、語の文字が順に現れる行を残す）、`<C-n>`、`<C-p>` で動いて `<CR>` で選ぶ。
一覧は新しい順のままで、点数で並べ替えない。
一覧に出すのは一致した行の先頭から 300 件までだが、絞り込みは履歴の全体から行う。

コミットの版のタブの名前は `<短いハッシュ>:<そのコミットの時点のパス>`（`e49c453:old.txt` など）で、編集を禁止したファイルでないバッファである。
[ブランチとの差分があるファイルを見比べる](#ブランチとの差分があるファイルを見比べる)ときと同じく、左がコミットの版、右がファイルで、カーソルは右のペインにある。
`do` でコミットの版の内容を取り込め、`dp` は E21 になる。
そのまま続けて一覧を開き、別のコミットを選んでよい。左右のどちらのペインから一覧を開いても、前に開いた版のタブとその見比べのペインは閉じ、ペインは左右の 2 つのままである。

- 名前を変える前の履歴まで辿る（`git log --follow`）。名前を変える前のコミットは、行の末尾に当時のパス（`（old.txt）`）が出て、選ぶと当時のパスの版と見比べる
- ファイルを消したコミットは、行の末尾に `（消したコミット）` が出る。その時点の版は無いので、選ぶとそのことがメッセージの行に出る。消して足し直したファイルは、足し直したコミット、消したコミット、その前の履歴の順に続けて出る
- 一覧に出るコミットは `git log --follow` の出方に従い、git のバージョンで変わりうる。git 2.43.0 では、マージコミット（衝突を手で解いたマージを含む）は出ず、名前の変更が片方の枝にあるマージで、もう片方の枝で元の名前のまま変えたコミットも出ない（git 2.56.1 では後者が出た）。このため、[カーソル行の blame](#カーソル行の-blame-を見る)（`<Leader>gb`）が出すコミットが、この一覧に無いことがある
- 見比べるのは今のバッファの中身で、保存していない変更も見比べに出る
- 作者と件名の制御文字（端末のエスケープなど）と不正な UTF-8 は `�` に替え、作者は 20 列、件名は 200 列を超えた分を `…` にして切る
- worktree の中ではその worktree の履歴を読む。本体を `git commit` の `GIT_EDITOR` にして起動したときも、環境変数の `GIT_DIR` などは使わない
- ファイルでないバッファ、git の作業ツリーの外のファイル、まだコミットの無いリポジトリ、履歴の無いファイル（git が追跡していないか、まだコミットしていないファイル）、端末多重化ソフトの外では、一覧を開かずにメッセージの行に理由が出る。git が 10 秒以内に終わらないときも、そのことが出る。一覧から開いた版のタブ（左のペイン）で打つと、見比べている右のファイルの履歴を出す
- プレビューと、そのコミットが入れた変更（親のコミットの版との見比べ）は持たない

### MCP のサーバー

<!-- help-words: mcp -->

MCP（Model Context Protocol）のクライアント（Claude Code などのコーディングエージェント）から、起動中のエディタのバッファを読み書きできる。
ツールの一覧は `go doc ./cmd/vi-imitation-ext-mcp` と基本設計 6.2 にある。

本体は、起動時から Unix ドメインソケットで MCP のクライアントの接続を待つ。
ソケットのパスは起動ごとに変わる。
`:mcp.start` を打つと、最下行にパスが出る。

```text
MCP のサーバーは /tmp/vi-imitation-2518129-2071416057/mcp.sock で接続を待っています
```

パスは `$XDG_RUNTIME_DIR/vi-imitation/` の下に作り、そこに作れないときは一時ディレクトリ（`TMPDIR` か `/tmp`）の下に作る（`internal/exthost` の `NewMCPSocket`）。
上の例は、`XDG_RUNTIME_DIR` が長くてソケットのパスの上限を超えたので、`/tmp` の下に作ったものである。

MCP のクライアントには、配布物の中継コマンド `vi-imitation-mcp-bridge` を、標準入出力で話す MCP のサーバーとして登録する。
中継コマンドの `--socket` に、`:mcp.start` が出したパスを渡す。
Claude Code では、次の JSON を `--mcp-config` に渡して確かめた。

```json
{
  "mcpServers": {
    "vi-imitation": {
      "type": "stdio",
      "command": "/path/to/vi-imitation-<コミット>-<OS>-<アーキテクチャ>/vi-imitation-mcp-bridge",
      "args": ["--socket", "/tmp/vi-imitation-2518129-2071416057/mcp.sock"]
    }
  }
}
```

```sh
echo 'vi-imitation の MCP ツールで notes.txt の 1 行目の先頭に "MCP: " を挿入して' |
  claude -p --mcp-config mcp.json \
    --allowedTools mcp__vi-imitation__list_buffers mcp__vi-imitation__edit_buffer
```

`--allowedTools` で、使わせる MCP のツールを許可しておく。
`--allowedTools` は後に続く引数をすべて値として取るので、プロンプトは引数でなく標準入力で渡す（引数で渡すと「Input must be provided either through stdin or as a prompt argument」で失敗した）。
Claude Code が `edit_buffer` のツールを呼ぶと、エディタの画面のバッファが変わる。
ディスクのファイルは変わらないので、エディタで `:w` を打って保存する。
ソケットのパスはエディタを起動し直すと変わるので、そのたびに `--socket` を書き換える。

### ファジーファインダー

<!-- help-words: finder -->

画面の中央に、入力の行と一覧の窓を開き、打つたびに一覧を絞り込む（fzf と同じ使い方）。
キーは `<Leader>` が既定の `<Space>` のときのものである。

| キー | コマンド | 一覧 | 選んだとき |
|---|---|---|---|
| `<Space>ff` | `:finder.files` | 作業ディレクトリの下のファイル | 開く |
| `<Space>fg` | `:finder.grep` | 作業ディレクトリの下の `rg` の検索の結果。入力は `rg` の正規表現で、打つたびに検索し直す | その行と列へ移る |
| `<Space>f.` | `:finder.grepDir` | いまのファイルのディレクトリの下の検索の結果 | 同上 |
| `<Space>fw` | `:finder.grepWord` | カーソルの下の語を入れた検索の結果 | 同上 |
| `<Space>fb` | `:finder.buffers` | すべての client のタブ | そのタブへ移る（別の client のタブならそのペインへ） |
| `<Space>fl` | `:finder.lines` | いまのバッファの行 | その行へ移る |
| `<Space>fj` | `:finder.jumps` | ジャンプリスト（新しい順） | その位置へ移る |
| `<Space>fr` | `:finder.registers` | レジスターと履歴（`:registers` と同じ） | カーソルの後に貼る（`p` と同じ位置） |
| `<Space>fk` | `:finder.keys` | キーの一覧 | そのキーを打ったのと同じく実行する（[キーの一覧](#ヘルプとキーの一覧)の `<CR>` と同じ） |
| `<Space>fc` | `:finder.commands` | コマンド | `:名前<CR>` を打ったのと同じく実行する（引数の要るコマンドは誤りになる） |
| `<Space>fh` | `:finder.help` | `:help` で引ける語（キー、Ex コマンド、設定の名前、操作の ID、拡張機能の操作の ID）と、その説明の 1 行。`:help` が開くものと同じ。`:finder.help 保存` のように、入力に入れる語を付けられる | その語の `:help` を開く（[ヘルプとキーの一覧](#ヘルプとキーの一覧)） |
| `<Space>fp` | `:finder.resume` | 最後に開いた一覧を、最後の入力で開き直す | |

窓の中のキーは次のとおりである。
開いた時点でインサートモードになっている。

| キー | 動作 |
|---|---|
| 文字のキー、`<BS>` など | 入力の行を編集する |
| `<C-n>`、`<C-j>`、`<Down>` / `<C-p>`、`<C-k>`、`<Up>` | 一覧の次の項目 / 前の項目へ |
| `<CR>` | 一覧のカーソルの項目を選ぶ。打った入力への一覧がまだ届いていなければ、届いてから選ぶ |
| `<S-Down>` / `<S-Up>` | プレビューを 1 画面下 / 上へスクロールする（[項目のプレビュー](#項目のプレビュー)） |
| `<A-S-Down>` / `<A-S-Up>` | プレビューを 1 行下 / 上へスクロールする |
| `<Esc>` | 閉じる（インサートモードでも 1 回で閉じる） |

ファインダーで打ったキーはマクロに記録され、再生するとファインダーを開いて同じく打つ（`qa<Space>ffbeta<CR>q` を `@a` で再生すると、また `beta` で絞って開く）。
再生の `<CR>` は、打った入力への一覧が届いて選び、拡張機能が開き終えるまで待ってから、続くキーを働かせる（`qa<Space>flbeta<CR>jq` の `@a` は、`beta` を含む行へ移ってから `j` で下の行へ移る）。
キーとコマンドのファインダー（`<Space>fk`、`<Space>fc`）で選んだものは、マクロの中でそのキーかコマンドを打ったのと同じく、再生の続きとして働かせる。
選んだコマンドが別のファインダーを開けば、続くキーはそのファインダーに入る。
選んだキーが誤りになれば再生を止め、選んだキーがマクロを呼べば、ほかのマクロの入れ子と同じ上限で止まる。
入力に一致する項目が無い `<CR>` は、記録のときと同じく何も選ばない。
ファインダーが開いたまま残るか閉じるかも記録のときと同じで（標準のファインダーは開いたまま残り、LSP の参照とシンボルの一覧と git の差分の一覧は閉じる）、続くキーはそのファインダーか元のバッファに入る。
ファイルの一覧の読み込みや `rg` の検索の途中は、一覧に項目があっても、読み込みか検索を終えるまで待ってから選ぶ。
待つのは再生の期限（拡張機能の応答を待つ上限。既定で 10 秒）までで、超えたら再生を止めて知らせ、待つ間に打ったキーは捨てる。
再生のときの一覧で選ぶので、記録した後にファイルが変わっていれば、記録のときと違う項目を選ぶことがある。
ファインダーの待ちを挟んだ再生は、待つ前と後の変更が別のアンドゥの単位になり、1 回の `u` では全体が戻らない。

入力は空白で区切った語の並びで、すべての語を含む項目が残る。
語の文字は、項目の中に順に現れればよい（間に他の文字があってよい）。
語に大文字が無ければ、大文字と小文字を区別しない。
`:finder.help` だけは、大文字を打っても区別せず、間に挟んでよい文字を少しに限り（「行消す」で「行を消す」に当たる）、語そのもの、説明か別の言い方の全体、先頭、途中の順に、よく一致したものを先に並べる。
一致した文字には `finder.match` の色（既定は太字と下線）が付く。
見出しの「12/345」は、一致した数と候補の数である。
一覧に出すのは上位 300 件までである。
ファイル、検索の結果、ファイルのタブ、ファイルのジャンプの項目の前には、ファイルの種類のアイコンが付く（[アイコン](#アイコン)。`icons.show` で切れる）。
絞り込みはアイコンを除いた項目の文字で行う。

ファイルの一覧と検索は、隠しファイル（`.` で始まるもの）を含め、`.git` の下を除く。
`fd` と `rg` は `.gitignore` に書いたファイルを除くが、どちらも無いときは除かない。
設定は `extensions.settings` の `finder` に書く（どれも省いてよい）。

```jsonc
"finder": { "hidden": false, "limit": 1000 }
```

### ファイラ

<!-- help-words: filer -->

作業ディレクトリの下のディレクトリとファイルを木で出し、選んだファイルを開く（nvim の neo-tree と同じ使い方）。
キーは `<Leader>` が既定の `<Space>` のときのものである。

| キー | コマンド | 出す場所 | ファイルを選んだとき |
|---|---|---|---|
| `<Space>e` | `:filer.popup` | 画面の中央のポップアップ | ポップアップを閉じて、元のタブでそのファイルを開く |
| `<Space>E` | `:filer.pane` | 端末多重化ソフトで右に分割したペイン（元のペインの幅の 30%） | ペインを残して、ペインを開いた client のタブでそのファイルを開き、フォーカスをその client のペインへ戻す |

どちらも、開いたときに、カーソルのあるファイルまで木を開いて、その行にカーソルを置く。
開いているときにもう一度打つと閉じる。
`<Space>E` のペインは、`:q` か端末多重化ソフトで閉じるまで残り、元の client で別のファイルへ移るたびに、そのファイルまで木を開いてカーソルを置く。
端末多重化ソフトの外では、`<Space>E` も画面の中央のポップアップに出し、ファイルを選んだら閉じる。

木の中のキーは次のとおりである。
ほかのノーマルモードのキー（`j`、`k`、`gg`、`/`、`n` など）もそのまま効くので、絞り込むときは `/` で探す。

| キー | 動作 |
|---|---|
| `l`、`<CR>` | ディレクトリなら開く（開いていれば閉じる）。ファイルなら選ぶ |
| `h` | 開いたディレクトリなら閉じる。それ以外なら、親のディレクトリを閉じてそこへ移る |
| `H` | gitignore されたものを見せるかを切り替える（見せている間は見出しの先頭に `[H]` の印が出る。見出しが窓の幅で切れても、この印は残る） |
| `<S-Down>`、`<S-Up>`、`<A-S-Down>`、`<A-S-Up>` | プレビューを 1 画面か 1 行スクロールする（[項目のプレビュー](#項目のプレビュー)） |
| `<Esc>` | 中央のポップアップを閉じる（ペインは閉じない） |

隠しファイル（`.` で始まるもの。`.git` を含む）は見せ、gitignore されたものは隠す。
gitignore の判定には PATH の `git` を使い、git のリポジトリの外と、`git` が無いときは、何も隠さない。
並びは、ディレクトリが先で、その中は名前の順（大文字が小文字より先）である。
ディレクトリには開閉の印（`▸`、`▾`）の後に開いたものと閉じたもののアイコンが、ファイルにはファイルの種類のアイコンが付く（[アイコン](#アイコン)。`icons.show` で切れる）。
アイコンも木の行の一部なので、`/` の検索の対象に入る。
ディレクトリの中身は開いたときに読むので、大きなディレクトリ（`node_modules` など）も開ける。
木を開いた後にファイラの外で作ったり消したりしたファイルは、そのディレクトリを閉じて開き直しても木に入らない（ファイラを開き直すと入る）。
ただし、`<Space>E` のペインで、元の client が木に無いファイルへ移ったときは、そのファイルのディレクトリを読み直す。
ファイルの作成、名前の変更、削除は、まだできない。

`<Space>e` の窓が十分に広ければ、右にカーソルの項目のプレビューを出す（[項目のプレビュー](#項目のプレビュー)）。
ファイルなら先頭からの中身を、ディレクトリなら中身の一覧を出す。
`<Space>E` のペインは横に狭いので、ふつうは出ない（出すかは窓の幅だけで決まる）。

### 項目のプレビュー

<!-- help-words: preview.* -->

ファジーファインダーと `<Space>e` のファイラの窓が十分に広ければ、窓を広げて右に、カーソルのある項目のプレビューを出す（nvim の fzf-lua の `flex` の右の並びと同じ使い方）。

| 一覧 | プレビューに出すもの |
|---|---|
| `:finder.files`、ファイラのファイル | ファイルの先頭から |
| `:finder.grep`、`:finder.grepDir`、`:finder.grepWord`、`:finder.lines`、`:finder.jumps` | そのファイル（バッファ）の、その行を真ん中にした範囲。その行に `preview.line` の色が付く |
| ファイラのディレクトリ | 中身の一覧（ディレクトリが先で、名前の後に `/`）。gitignore されたものも出る |
| `:finder.help`（語を付けない `:help`） | その語の説明（`<CR>` で開くヘルプと同じ中身） |
| `:finder.keys`、`:finder.commands`、`:finder.registers`、`:finder.buffers` | 出さない。窓は今までどおり一覧だけ |

出すかは窓の幅だけで決まる。
窓の幅が `preview.minWindowWidth`（既定 100）列を超えるときだけ出し、窓の幅の `preview.widthPercent`（既定 60）% をプレビューに使う。
窓の幅は、ファインダーと `<Space>e` の中央のポップアップでは、画面の幅の `preview.windowWidthPercent`（既定 90）% である。
端末多重化ソフトの外で画面の中央に描くときも、tmux と herdr のポップアップに出すときも同じで、ポップアップに出すときは、その幅でポップアップを開く（200 列の画面なら 180 列の窓の 108 列がプレビュー）。
分割したペインでは、ペインの全体の幅である。
超えないときは出さず、窓の幅も今までと同じである（ポップアップは端末の 80% の大きさで開く。狭いときに縦に並べることはしない）。
tmux のポップアップでは、画面の幅は端末の幅で数えるので、window を分割した狭いペインから開いても、端末が広ければ出る。
herdr のポップアップでは、端末の幅を得られないので、開いたペインの幅で数える（狭いペインから開くと出ないことがある）。
herdr app の窓では、ファインダーと `<Space>e` は開いたペインの幅によらずいつも幅 `preview.windowWidthPercent`（既定 90）% で窓を頼み、出すかは窓の中の列数で決める（#473）。
割った狭いペインから開いても、全画面のペインから開いても、同じ大きさの窓なら同じに見える。
ただし窓の大きさは mod が見積もった画面の大きさに対する百分率なので、herdr app を起動してから全画面のタブをまだ見ていないうちに割ったペインから開くと、全画面のペインから開くより窓が小さくなることがある（窓の幅は 960 ピクセルを下回らない）。
窓の中の列数が `preview.minWindowWidth` 以下なら出さないが、頼む幅は 80% に戻さない（窓を開く前に窓の中の列数を知る手段が無いため）。
3 つの値は設定の表の項目で、設定ファイルに書くか、`:option.set preview.minWindowWidth 80` のように変える（[設定の名前の一覧](#設定の名前の一覧)）。

```jsonc
"preview": { "minWindowWidth": 100, "widthPercent": 60, "windowWidthPercent": 90 }
```

プレビューの中身は、編集を禁止したバッファとして開き、ファイルの種類で構文の色（tree-sitter）が付く。
開いているファイルなら、ファイルでなくそのバッファの今の中身（保存していない変更を含む）を出す。
1 MiB を超えるファイル、読めないファイル、バイナリのファイル（先頭の 8000 バイトに NUL を含む）、FIFO などの通常のファイルでないものは、中身を出さずに理由を出す。
カーソルを続けて動かしている間は開かず、止まってから開く（開くたびに tree-sitter が解析するため）。
1 回ずつ押して動かすとき（中身を見ながら 300〜450 ミリ秒ごとに押すときを含む）は、100 ミリ秒の後に開く。
`j` などを押し続けて動かしているときは、最後に動かしてから 300 ミリ秒の後に開く。
押し続けに入るのは、100 ミリ秒より短い間（キーの繰り返しの速さ）で 2 回続けて動いたときである。
入った後は、100 ミリ秒以上の間が 1 回入っても押し続けのままにし、500 ミリ秒以上空いたときか、100 ミリ秒以上の間が 2 回続いたときに抜ける。
押し続けの後に 1 回ずつ押して進むと、2 回目に押したときから 100 ミリ秒の後に開く。
端末や SSH を通るとキーの届く間隔が揺れ、押し続けの途中で 100 ミリ秒を超えて空くことがあるので、その間に開かないためである（#491）。
押し始め（キーの繰り返しが始まるまでの待ち）の間は、押し続けに入る前なので 100 ミリ秒の後に 1 回開く。
待つ間は、前の項目のプレビューが残る。
同じファイルの別の行へ移ったときは、読み直さずにその行へ移る。
プレビューに開いたバッファは、別の項目に移ったときと、窓を閉じたときに閉じる。

フォーカスを一覧（ファインダーの入力の行、ファイラの木）に置いたまま、次のキーでプレビューをスクロールできる（fzf-lua の既定のキーと同じ）。

| キー | 操作の ID | 動作 |
|---|---|---|
| `<S-Down>` | `preview.page-down` | 1 画面（プレビューの中身の行数から 2 を引いた行数）下へ |
| `<S-Up>` | `preview.page-up` | 1 画面上へ |
| `<A-S-Down>` | `preview.down` | 1 行下へ |
| `<A-S-Up>` | `preview.up` | 1 行上へ |

ファインダーではインサートモードのまま、ファイラではノーマルモードで打つ。入力の行、一覧のカーソル、フォーカスは変わらない。
ファイラの木では、`3<S-Down>` のように回数を付けるとその回数だけ動く。
下へは、最後の行がプレビューの最後の行に来たところで止まり、上へは最初の行で止まる。
別の項目へ移ると、その項目のプレビューを最初の位置（行を付けたものはその行が真ん中）から出し直す。
プレビューを出していない窓と、タブのバッファでは何もしない。
キーは、設定の `keymap` の `normal` と `insert` に操作の ID を書いて変えられる（`"insert": { "<C-f>": { "action": "preview.page-down" } }`。[操作の ID](#操作の-id)）。
`<A-S-Down>` は、Alt と Shift の付いた矢印のキーを区別して送る端末でだけ効く（tmux の中で、tmux が `M-S-Down` として送ったキーが届くことは 2026-11-20 に確かめた）。

プレビューを出している窓で `<C-w>w` を打つと、フォーカスがプレビューへ移り、ノーマルモードのキー（`j`、`k`、`<C-d>`、`/`、`n` など）で読める。
`<C-w>w` か `<Esc>` で一覧へ戻り、`:q` で窓を閉じる。
ファジーファインダーは開いた時点でインサートモードで、`<Esc>` で閉じるので、`<C-w>w` を打てない（インサートモードの `<C-w>` は前の語を消す）。
ファインダーでは、上のスクロールのキーで読む。ファイラの窓では `<C-w>w` を打てる。

プレビューの欄を持つ一覧（ファインダー、ファイラ、拡張機能の一覧）を閉じると、開いていた間のキーの集計を、状態の置き場（`~/.local/state/vi-imitation/`。`XDG_STATE_HOME` があればその下。[アンドゥの履歴とカーソルの位置を残す](#アンドゥの履歴とカーソルの位置を残す)と同じ規則）の `list-keys.log` に 1 行の JSON で追記する（#491。押し続けたときの滑らかさを、実物の経路で調べるための記録）。
1 MB を超えると `list-keys.log.1` に移す。
キーごとには書かず、移動のキーが 5000 個に達したら、閉じるのを待たずに `partial` が `true` の行を書いて数え直す。
ファイルのパスと項目の文字は書かない。

```json
{"time":"2026-12-02T01:23:45.678Z","event":"list-keys","version":"1ff5528","pid":4242,"ext":"filer","kind":"tree","route":"popup","cols":214,"preview":true,"partial":false,"openMs":8120,"keys":96,"gaps":[3,70,12,4,1],"breaks":2,"previewOpens":5,"previewOpensMidHold":2,"frames":131,"bytes":402113,"bytesMax":9120,"bytesKnown":true,"renderMaxUs":4210,"keyToSentMaxUs":7630}
```

| 項目 | 意味 |
|---|---|
| `ext`、`kind`、`route`、`cols`、`preview` | 一覧の持ち主の拡張機能の ID と種類（`list`、`tree`、`finder`）、描いた経路（`popup` は端末多重化ソフトのポップアップ、`pane` は分割したペイン、`inline` は編集の client の画面の中）と、その画面の桁数、プレビューを窓に出したか |
| `keys`、`gaps`、`breaks` | 一覧のカーソルを動かしたキーの数と、前の移動のキーからの間（本体がキーを受け取った時刻で数える）を 25、50、100、200、500 ms 未満で数えたもの。500 ms 以上空いたキーは `breaks` に数える |
| `previewOpens`、`previewOpensMidHold` | プレビューを開いた（中身を出したか、同じファイルの別の行へ移った）数と、そのうち開いてから 300 ms より前に次の移動のキーが届いた数（押し続けの途中で開いた回） |
| `frames`、`bytes`、`bytesMax`、`bytesKnown` | 一覧を描く client へ送った画面の数と、server のソケットで送った画面のメッセージ（変わった行だけを載せた JSON）のバイト数の合計と最大。client が端末へ書くバイト数ではない。1 つのプロセスで動かしたときは大きさが分からず `bytesKnown` が `false` |
| `renderMaxUs`、`keyToSentMaxUs` | その client の画面を組み立てて渡すまでの 1 回の長さの最大と、移動のキーを受け取ってから、それを映した画面を送り終えるまでの最大（µs） |

### メモリの使用量

<!-- help-words: memusage -->

本体のプロセスの RSS と、本体が起動したプロセス（拡張機能と、拡張機能が起動した言語サーバー、デバッグアダプター、エージェントなど）の RSS の合計を、ステータス行に出す（nvim の lualine に自分で足す `nvim 56M · LSP 390M` の部品と同じ使い方）。
本体の既定のステータス行には出ないので、部品 `memusage.rss` を `statusline` か `tabline` に並べる。

```jsonc
{
  "statusline": { "right": ["memusage.rss", "filetype", "ruler", "position"] },
  "extensions": {
    // 更新の間隔のミリ秒（500 以上 3600000 以下。既定は 5000）
    "settings": { "memusage": { "intervalMs": 5000 } },
  },
}
```

部品は `vi 18M · ext 410M` の形で、前が本体、後ろが本体の起動したプロセスの合計である。
並べると、本体が最初の画面を描いた後に拡張機能を起動し、すぐに 1 回と、その後は間隔ごとに数え直す。

`:memusage.show` で、内訳を画面の中央のポップアップに出す（nvim の設定の `:MemUsage` に当たる）。
拡張機能ごとに、拡張機能のプロセスと、それが起動したプロセス（LSP の拡張機能なら言語サーバーごと）を字下げして並べ、PID、RSS、コマンドラインを出す。
`:!` で動かしているコマンドなど、拡張機能でないプロセスは、名前を括弧で囲んで出す。
キーに割り当てるには、`keymap` に `{ "command": "memusage.show" }` を書く（[keymap から Ex コマンドを呼ぶ](#keymap-から-ex-コマンドを呼ぶ)）。

RSS は共有ライブラリを重ねて数えるので、PSS より少し大きい。
この拡張機能は、開いているバッファの中身を受け取らない（宣言ファイルの `noBufferSync`）ので、大きなファイルを開いても、この拡張機能の RSS は増えない。
Linux では `/proc` から本体の子孫だけを読む。
Linux 以外（`/proc` から子のプロセスを辿れない環境）では、間隔ごとに `ps` を起動して数える。

### 色コードの着色

<!-- help-words: colorizer -->

バッファの本文の色コードの範囲を、その色で塗る（nvim の nvim-colorizer.lua に当たる）。
塗るファイルの種類を `fileTypes` に書くと、その種類のファイルを開いたときに起動する。
何も書かなければ起動しない。

```jsonc
{
  // 本体の既定の表に無い種類は、fileTypes で拡張子かファイル名から決める（ファイルの種類の判定）
  "fileTypes": { ".css": "css", ".lua": "lua" },
  "extensions": {
    "settings": {
      "colorizer": {
        "fileTypes": ["css", "lua", "toml", "yaml"],
        // 塗り方。background（既定）、foreground、underline
        "mode": "background",
      },
    },
  },
}
```

認識する形の既定は、nvim-colorizer.lua の既定と同じで、次のとおりである。

| 形 | 例 | 既定 | 設定の項目 |
|---|---|---|---|
| `#RGB` | `#f80` | 塗る | `hex.rgb` |
| `#RGBA` | `#f808` | 塗る | `hex.rgba` |
| `#RRGGBB` | `#ff8800` | 塗る | `hex.rrggbb` |
| `#RRGGBBAA` | `#ff880080` | 塗らない | `hex.rrggbbaa` |
| `0xRGB`、`0xRRGGBB`、`0xAARRGGBB` | `0x80ff8800` | 塗らない | `hex.aarrggbb` |
| `rgb()`、`rgba()` | `rgb(255, 136, 0)`、`rgb(255 136 0 / 50%)` | 塗らない | `rgb` |
| `hsl()`、`hsla()` | `hsl(32, 100%, 50%)`、`hsl(32deg 100% 50%)` | 塗らない | `hsl` |
| 色の名前（小文字） | `red`、`lightblue` | 塗る | `names.lowercase` |
| 色の名前（表のままの綴り） | `Red`、`LightBlue` | 塗る | `names.camelcase` |
| 色の名前（大文字） | `RED`、`LIGHTBLUE` | 塗らない | `names.uppercase` |

`rgb()` と `hsl()` も塗るなら、`"rgb": true` と `"hsl": true` を書く。
`#RRGGBBAA` を塗るなら `"hex": { "rrggbbaa": true }` を書く。
色の名前をまったく塗らないなら `"names": { "enable": false }` を書く。
色の名前は Neovim の `nvim_get_color_map()` の 707 個（X11 の色の名前と、`NvimDarkGrey1` などの Neovim の色）である。
`#RGBA`、`#RRGGBBAA`、`0xAARRGGBB` は、不透明度を掛けて黒に寄せた色で塗る（`#ff000080` は `#800000`）。
`rgb()` と `hsl()` に書いた不透明度は、色に掛けない。

次のものは塗らない（nvim-colorizer.lua と同じ）。

- 前か後ろに英字、数字、`-` が続く色コード（`a#fff`、`#fffg`、`-#fff`）
- 語の一部の色の名前（`redish`、`text-red-500` の `red`）。`_` や `.` の前後の名前は塗る（`red_x` の `red`）
- 既定で `#ff000080` の全体（`#RRGGBBAA` を塗らない設定では、`#ff0000` の後に `8` が続くので、どの形にも当たらない）

#### `rgb()` と `hsl()` の読み方

`rgb()`、`rgba()`、`hsl()`、`hsla()` は、CSS Color Module Level 4（W3C、2026-11-18 の版）の文法で読む。

- 古い書き方（コンマで区切る）: `rgb(255, 136, 0)`、`rgba(100%, 50%, 0%, 0.5)`、`hsl(32, 100%, 50%, 0.5)`。`rgb()` の 3 つの成分は、数だけか百分率だけにする（混ぜない）。`hsl()` の彩度と明度は百分率にする。`none` は書けない
- 新しい書き方（空白で区切り、不透明度は `/` の後）: `rgb(255 50% none / 0.5)`、`hsl(32deg 100 50 / 50%)`。成分ごとに数、百分率、`none`（0 として扱う）を選べる
- `rgba()` と `rgb()`、`hsla()` と `hsl()` は同じ書き方で、どちらにも不透明度を書いても書かなくてもよい
- 数は CSS の数の書き方（`+.5`、`1e2` など。`1.` は数でない）で、範囲の外の値は 0 から 255（0% から 100%）に切り詰める
- 色相は数（度）か、`deg`、`grad`、`rad`、`turn` の付いた角度で、[0, 360) に戻す
- 8 ビットの値には、最も近い整数に丸める（同じ近さなら大きい側。`rgb(50%, 50%, 50%)` は `#808080`）
- 関数の名前は小文字だけで、前が英字、数字、`_`、`-` なら関数と認めない（`xrgb(1, 2, 3)` を塗らない）。引数にコメント（`/* */`）があるもの、全体が 256 バイトを超えるものは塗らない

nvim-colorizer.lua で `rgb_fn` と `hsl_fn` を true にしたときとは、塗る範囲と色が違うことがある。
2026-11-22 に、関数の形を含む 20,000 行ほどを両方に与えて比べたところ、1,594 行が違った。
そのうち抜き出して見た 60 行と、手で書いた行で見つけた違いは次のとおりである（違う行のすべてを分けてはいない）。

| 入力の例 | nvim-colorizer.lua | この拡張機能 |
|---|---|---|
| `rgb(100%, 50%, 50%)`（8 ビットへの丸め） | `#ff7f7f`（切り捨てる） | `#ff8080`（丸める） |
| `hsl(255, 0, 50%)`、`hsl(12deg, 12, 255, 255)`（古い書き方の彩度と明度に `%` が無い） | 塗る | 塗らない |
| `rgb(100% 300 0)`、`rgb(.5 .5 100%)`（新しい書き方で数と百分率を混ぜる） | 塗らない | 塗る |
| `rgba(255 100%12)`、`hsla(1.51.5 50%)`（空白の無い成分の並び） | 塗らない | CSS の字句として分けて読み、塗る（`100%` と `12`、`1.51` と `.5`） |
| `rgb(1., 1., 1.5, 1.5)`（`.` で終わる数） | 塗る | 数でないので塗らない |
| `rgba(ffffff80)`、`rgb(ff0000)`（Hyprland の設定の書き方） | 塗る | 塗らない |
| `xrgb(1, 2, 3)`（前に英字がある関数） | `rgb(` から塗る | 塗らない |

塗り方の `background` は、背景をその色にし、文字を、明るい色の上では `background.brightFg`（既定 `#000000`）、暗い色の上では `background.darkFg`（既定 `#ffffff`）にする。
`foreground` は文字をその色に、`underline` はその色の下線を引く。
nvim-colorizer.lua の `virtualtext`（色コードの後ろに `■` を出す）は無い。

色は、本体の配色の名前で変えられない直の色で付ける。
24 ビットの色を出せる端末で使う。
tree-sitter の構文の色のあるファイルの種類（同梱の Go、JSON、JSONC と、パーサを足した種類）でも、色コードの範囲は構文の色より上に塗る（重ねる順 150。nvim-colorizer.lua の既定と同じ）ので、`background` の塗り方の文字の色と、`foreground` と `underline` の塗り方の色が、構文の色に隠れない。
検索の一致と選択の色は、色コードの範囲より上に出る（nvim と同じ）。診断の下線も上に重なる。
検索の一致の色は、`search.highlight` を `true` にしたときだけ出る（既定は `false`。[検索の一致の色付け](#検索の一致の色付け)）。
拡張機能 API が 0.30.0 より古い本体では、構文の色が上になり、色コードの範囲は背景だけがその色になる。
大きなファイルでも、編集のたびに数え直すのは変わった行だけである。
1 行が 64 KiB を超える行（minified の JS や CSS）は、編集の周りだけを数え直す。
数えるのは、本体とのメッセージを処理する流れとは別の流れなので、大きなファイルを開いた直後や長い行に打っている間も、本体の生存確認への応答は遅れない（基本設計 6.12 の計測）。
色が付くのは数え終わった後で、60 MB の CSS では、開いてから色の一覧を送り終えるまでに 2 秒ほどかかった（手元の 1 台で、拡張機能だけを動かして測った値）。
`fileTypes` に書いていない種類のファイルは、開いても数えない。

### Markdown を装飾して見せる

<!-- help-words: markdown -->

Markdown のファイルを開くと、編集中のバッファの上で、見出しや箇条書きなどを装飾して見せる（nvim の render-markdown.nvim に当たる。要件定義 FR-357〜FR-366、FR-377〜FR-381）。
別の窓のプレビューは開かない。
本文は変えず、記号に別の文字を重ね、色を付け、強調の記号とリンクの URL を画面から隠すだけである。
隠した文字の上にはカーソルを置かない（`w`、`e`、`b`、`h`、`l` は隠した文字を飛ばす）。
`dw` のようなオペレーターの後の移動は、隠した文字も数える。
行末の強調を閉じて `<Esc>` を押すと、カーソルは隠した最後の `*` の上に残り、`a` で強調の後ろに続きを打てる（隠した文字の扱いは[範囲を隠す](#範囲を隠す)）。

| 要素 | 見え方 |
|---|---|
| 見出し（`#`〜`######`） | 行の文字と背景にレベルごとの色を付け、背景を窓の右の端まで伸ばす。`#` の位置にレベルのアイコン（`󰲡` など）を重ねる |
| 箇条書きの記号（`-`、`*`、`+`） | 入れ子の深さで `●`、`○`、`◆`、`◇` を順に重ねる。番号の付いた箇条書きはそのまま見せる |
| チェックボックス（`- [ ]`、`- [x]`） | `- [ ]` の位置に、チェックの有無のアイコン（`󰄱`、`󰱒`）を重ねる |
| コードブロック | 範囲の背景に色を付け、窓の右の端まで伸ばす。開きの行（```` ```go ````）は言語の名前だけを見せ、閉じの行は背景の色の空行に見せる |
| インラインのコード | 文字と背景に色を付け、`` ` `` を隠す |
| 引用 | `>` に縦線 `▋` を重ね、引用の文字に色を付ける |
| 水平線（`---`） | 窓の幅の罫線 `─` を重ねる。文書の先頭の YAML の front matter の始まりと終わりの `---` も同じ罫線にする |
| テーブル | `\|` と区切りの行を罫線にし、セルの幅を列ごとにそろえる（足りない幅に空白を差し込む）。セルの幅は、記号と URL を隠した後の見た目で数える。前と後ろの行が空行なら、上と下の罫線も重ねる。空行 1 つを挟んで 2 つのテーブルが並ぶと、間の空行に 2 本の罫線を 1 本にまとめた二重線の罫線（`╞═══╪═══╡` の形）を重ねる（下の表の後ろ）。窓の幅に収まらないテーブルも描き、テーブルの行だけを横にスクロールして見せる（下の表の後ろ） |
| 強調、打ち消し | 太字、斜体、薄い色を付け、記号（`*`、`_`、`~`）と、エスケープの `\` を隠す |
| リンクと画像 | 下線と色を付け、記号（`!`、`[`、`]`、`(`、`)`）と URL を隠し、前に URL の種類のアイコン（`󰖟` など。render-markdown.nvim の既定と同じ表）を出す。`<https://…>` の `<` と `>` も隠す。題（`"題"`）は見せる |

アイコンは [Nerd Font](https://www.nerdfonts.com/) のグリフなので、端末のフォントに Nerd Font を使っていない環境では、設定の `heading.icons` と `checkbox` で別の文字に替える。

本体は本文に無い行を差し込めないので、テーブルの上と下の罫線は、本文の空行の上にだけ描く。
空行 1 つを挟んで 2 つのテーブルが並ぶと、その空行は前のテーブルの下の罫線と後のテーブルの上の罫線の両方の置き場所になるので、2 本を 1 本にまとめた二重線の罫線を描く。
前のテーブルの列の境目には `╧`、後のテーブルの列の境目には `╤`、両方が重なる位置には `╪` を置く。

```text
┌───┬───┐
│ a │ b │
├───┼───┤
│ 1 │ 2 │
╞═══╪═══╡
│ c │ d │
├───┼───┤
│ 3 │ 4 │
└───┴───┘
```

2 つのテーブルの字下げが違うときと、どちらかが窓の幅に収まらないとき（次の段落）は、まとめずに前のテーブルの下の罫線だけを描き、後のテーブルの上の罫線は描かない。
2 本の罫線を両方描きたいときは、テーブルの間の空行を 2 つにする。

描いた幅が窓の本文の幅に収まらないテーブルも、罫線を付けて描く。
行を折り返す窓（`lineWrap.enabled` が真）では、テーブルの行（上と下の罫線の行を含む）だけを折り返さずに描き、右の端で切る（[行の塊を折り返さずに描く](#行の塊を折り返さずに描く)）。
カーソルをテーブルの行の上で右へ動かすと、テーブルの行がそろって横にずれ、罫線の列はそろったままになる。
カーソルがテーブルを出ても、テーブルの横の位置は保つ。マウスの横のホイールをテーブルの行の上で回しても、テーブルだけが横にずれる。
テーブルの外の行は、今までどおり折り返す。
窓を広げて収まるようになれば、ほかのテーブルと同じく、行の先頭から描く。
行を折り返さない窓では、窓の全体が横にスクロールする。
インサートモードの窓では、ほかの装飾と同じく罫線を描かず、素のテーブルの行を折り返して見せる。
同じファイルを複数の窓に出しているときは、最も狭い窓の幅で収まるかを決める。
本体の拡張機能 API が 0.34.0 より古い本体（行の塊を折り返さずに描けない本体）では、窓の幅に収まらないテーブルは素のまま見せる。

構文の解析に使う tree-sitter-markdown の文法は、配布物に入っていない。
初めて Markdown のファイルを開いたときに、[tree-sitter のパーサを足す](#tree-sitter-による構文ハイライト)のと同じ仕組みで、`git` で取得し、C コンパイラ（`cc`）で共有ライブラリにビルドして使う。
このため、初めて使うときだけ、ネットワークと PATH の `git` と C コンパイラが要る。
取得とビルドの間は素の Markdown のまま見え、進み具合を画面の右下に出す（[拡張機能の進み具合](#拡張機能の進み具合)）。取得の間は、受信した量、速度、百分率も出る。終わると装飾が付く。
取得するのは使う版のコミットだけで、履歴は取得しない。取得の途中でエディタを閉じると、次に開いたときに最初から取得し直す。
取得したソースとビルドしたものは `$XDG_DATA_HOME/vi-imitation/markdown/`（未設定なら `~/.local/share/vi-imitation/markdown/`）に置き、2 回目からは取得もビルドもせずに使う。
取得する版は tree-sitter-markdown の v0.5.4（コミット `41ff24a6c775492c543b09228aeb98d1cd2b3a0f`）に固定してある。
用意できないとき（ネットワーク、`git`、C コンパイラが無い）は、素の Markdown のまま見せ、理由をコマンドラインの行に 1 回だけ出す。
ほかの Markdown のファイルを開いても、用意し直さない。
道具をそろえた後は、`:markdown.render.toggle` を打つか、エディタを起動し直すと、用意し直す。
この拡張機能は glibc に動的にリンクしているので、古い glibc の環境（AlmaLinux 8 など）と musl の環境（Alpine など）では起動しない（tree-sitter の拡張機能と同じ）。

インサートモードに入ると、その client の画面の装飾をすべて消して素の Markdown に戻し、抜けると装飾し直す（render-markdown.nvim の既定と同じ）。
消すのも戻すのも本体が行うので、インサートモードに入った最初の画面から素の Markdown になり、抜けた最初の画面で装飾が戻る（`<Esc>` の後に続くキーを待つ約 50 ms の後）。
インサートモードの間も、拡張機能は打つたびに装飾を作り直して本体へ送っておく。
打ち終えてすぐに抜けると、作り直しが届くまでの間、打った記号はまだ隠れないことがある（隠す記号、アイコン、文字の色の位置は、本体が打った分だけずらす）。
2026-12-04 に測った約 1 万行の文書と `docs/basic-design.md` では、作り直しは `<Esc>` の後に続くキーを待つ間に届いた。遅れて届いたのは、1 回の解析に約 0.2 秒かかる文書（小さい節が数千個並ぶもの）の先頭で打ったときだった（基本設計 6.13）。
#529 より前の本体は文字の色をずらさなかったので、そうした文書では、打った位置より後ろの文字の色が、打った文字の数だけ前にずれて見えた。
空行を挟まない数千行の段落（1 万行の段落では、段落の中の 1 文字の編集の解析に約 0.15 秒かかる）の中で打ったときも、作り直しは遅れて届く。
こうした文書では、インサートモードで打つ間も拡張機能が打つたびに解析し直すので、拡張機能の CPU の使用が増える（1 万行の段落で 1 キーあたり約 0.2 秒。キーで画面が変わるまでの時間は変わらない）。
ほかの client の画面（別のファイル）は、その client がインサートモードでなければ装飾したままにする。
ビジュアルモードでは装飾したままにする。
`:markdown.render.toggle` で、装飾するかを切り替える（`:RenderMarkdown toggle`）。
切り替えは開いているすべての Markdown のファイルに効き、拡張機能が起動し直すと設定の `enabled` に戻る。
キーに割り当てるには、`keymap` に `{ "command": "markdown.render.toggle" }` を書く（[keymap から Ex コマンドを呼ぶ](#keymap-から-ex-コマンドを呼ぶ)）。

本体の拡張機能 API が 0.32.0 より古い本体（インサートモードの窓で描かないと指定できない本体）では、拡張機能が窓の変化の知らせでインサートモードを知ってから装飾を消すので、移動の直後にインサートモードに入ると、入ってから約 120 ms は記号を隠したまま、打った文字が描かれる（基本設計 6.13）。

次のものは描かない。

- setext の見出し（下線の `===` の見出し）、callout（`> [!NOTE]`）、脚注（`[^1]`）、wiki のリンク（`[[ページ]]`）、数式、mermaid の図。callout、脚注、wiki のリンクの `[` と `]` は隠さずに見せる

本体の拡張機能 API が 0.31.0 より古い本体（範囲を隠せない本体）では、記号と URL を隠さず、リンクのアイコンも出さずに、色と飾りだけを付ける。

装飾するのは、窓に見えている行と、その上と下の数画面分だけである。
大きく飛んだ直後は、装飾し直すまでの一瞬、素の Markdown が見えることがある。
1 万行の Markdown でも、キーを打ってから画面が変わるまで（本文の文字が動くまで）の時間は、この拡張機能を止めたときと 1 ms も違わない。
ただし、装飾は編集の後から付き直るので、編集の直後の数十 ms は、装飾が前の位置に残ったり外れたりして見える（1 万行の文書で、先頭の行の編集の後 15〜57 ms。5000 行のテーブルではさらに遅れる。基本設計 6.13 の計測）。
空行を挟まない長い段落（4 KiB を超え、200 行を超えるもの）は、段落の頭から 200 行ごとに区切り、見えている行の周りの区切りだけを解析して装飾する。
このとき、見えている行の強調とコードの記号が、段落の全体を解析したとき（nvim と同じ）と違う所で隠れたり見えたりすることがある。
確かめた形は、組にならない記号が何行も繰り返す段落（`ファイル *.go と 1` のような行を 1000 行並べたもの）と、コードの開きの `` ` `` に合う同じ長さの `` ` `` が段落のずっと後ろにしか無い段落である。
装飾する範囲は、見えている行の上と下に数画面分の余白を足した範囲で、スクロールや移動でこの範囲が 200 行の区切りの境目をまたぐと、解析する区切りが変わり、見えている行の隠れる記号が入れ替わることがある。
見えている行の中に区切りの境目が無くても起きる（余白の分だけ、境目から離れた所を見ていても起きる）。
強調とコードが 1 行の中で閉じている段落では、全体を解析したときと同じに見えた（基本設計 6.13 の「長い段落」）。

設定は `extensions.settings.markdown` に書く。
書かなくても既定で描く。

```jsonc
{
  "extensions": {
    "settings": {
      "markdown": {
        // 起動したときに装飾するか
        "enabled": true,
        // 要素ごとに装飾するか（書かなければ装飾する）と、アイコンと記号
        "heading": { "enabled": true, "icons": ["󰲡 ", "󰲣 ", "󰲥 ", "󰲧 ", "󰲩 ", "󰲫 "] },
        "bullet": { "enabled": true, "icons": ["●", "○", "◆", "◇"] },
        "checkbox": { "enabled": true, "unchecked": "󰄱 ", "checked": "󰱒 " },
        "code": { "enabled": true, "conceal": true },
        "quote": { "enabled": true, "icon": "▋" },
        "dash": { "enabled": true, "icon": "─" },
        "table": { "enabled": true },
        "emphasis": { "enabled": true, "conceal": true },
        "link": { "enabled": true, "conceal": true, "icons": true },
        // 文法の取得元と版（タグ、ブランチ、コミットのハッシュ）と、ビルドする C コンパイラ
        "parser": { "repo": "https://github.com/tree-sitter-grammars/tree-sitter-markdown", "version": "v0.5.4" },
        "compiler": "cc",
        // 装飾するバッファの大きさと 1 行の長さの上限（バイト）
        "maxBytes": 10485760,
        "maxLineBytes": 65536,
      },
    },
  },
}
```

| 項目 | 内容 | 既定 |
|---|---|---|
| `enabled` | 起動したときに装飾するか | `true` |
| `heading.icons` | 見出しのレベル 1〜6 のアイコン。足りなければ巡回する。`#` と後ろの空白の幅より広いアイコンは出さない | render-markdown.nvim の既定 |
| `bullet.icons` | 箇条書きの深さごとの記号。表示幅 1 の文字だけを書ける。足りなければ巡回する | `●`、`○`、`◆`、`◇` |
| `checkbox.unchecked`、`checkbox.checked` | チェックボックスのアイコン。`- [ ]` の幅（5 列）より広ければ出さない | `󰄱 `、`󰱒 ` |
| `quote.icon`、`dash.icon` | 引用の縦線と水平線の文字。表示幅 1 の文字だけを書ける | `▋`、`─` |
| `code`、`table`、`emphasis`、`link` の `enabled` | コードブロックとインラインのコード、テーブル、強調と打ち消し、リンクを装飾するか | `true` |
| `code`、`emphasis`、`link` の `conceal` | インラインのコードの `` ` ``、強調と打ち消しの記号とエスケープの `\`、リンクの記号と URL を隠すか。`enabled` が `false` の要素は隠さない | `true` |
| `link.icons` | リンクの前に URL の種類のアイコンを出すか | `true` |
| `parser.repo`、`parser.version` | 文法を取得する git のリポジトリと版（タグ、ブランチ、コミットのハッシュ）。tree-sitter の拡張機能の `parsers` の項目の `repo` と `version` と同じ意味で、リポジトリの中の `tree-sitter-markdown/` と `tree-sitter-markdown-inline/` の 2 つの文法をビルドする。替えると、次に用意するときに取得し直してビルドする | tree-sitter-markdown の v0.5.4 のコミット |
| `compiler` | 文法をビルドする C コンパイラの名前かパス | `cc` |
| `maxBytes`、`maxLineBytes` | 装飾するバッファの大きさと 1 行の長さの上限（バイト）。どちらかを超えるバッファは装飾せずに素のまま見せ、開いたときにコマンドラインの行に 1 回だけ理由を出す。編集で収まれば装飾する。1 行がとても長い段落（数 MB）では、装飾し直すたびに数秒かかるため | 10 MiB と 64 KiB |

色は、本体の色の名前（[配色](#配色)の表の `markdown.` で始まる 22 個の名前）で付ける。
本体の `colorscheme` で選んだ配色に従い、本体の設定の `colors` に `"markdown.heading1": { "fg": "#e2a478", "bg": "#3a4850", "bold": true }` のように書くと、その名前の色を変えられる。
同梱の iceberg を選ぶと、オーナーの nvim（iceberg.vim と render-markdown.nvim）で見える色と同じになる。
配色を選ばなければ、本体の既定の色（端末の 16 色の番号と、引き継ぐ先の名前の色）になる。コードは背景を塗らず、文字の色（端末の 16 色の 9）で見分ける。
打ち消しは、本体に打ち消し線の飾りが無いので、色（同梱の iceberg では薄い `#6b7089`）で見せる。
本体の拡張機能 API が 0.33.0 より古い本体（`markdown.` の名前を知らない本体）では、同梱の iceberg と同じ色を直に付ける。このときは配色と `colors` では変えられない。
#548 より前の拡張機能の設定の `colors`（`extensions.settings.markdown.colors`）は使わない。書いてあれば、最初に Markdown のファイルを開いたときに、本体の `colors` に書くようメッセージの行で知らせる（古い本体では、本体を 0.33.0 以降にすれば本体の `colors` で変えられることを知らせる）。
設定の誤り（知らない項目、幅の合わない記号）は、最初に Markdown のファイルを開いたときにメッセージの行で知らせ、その項目だけを既定のままにする。

## 拡張機能の取得（`:ext sync`）

git のリポジトリにある拡張機能を、設定ファイルに並べて取得できる（基本設計 5.6）。
取得したソースを `go build` でビルドするので、PATH に `go` と `git` が要る。

```jsonc
{
  "extensions": {
    "install": [
      // name は $XDG_DATA_HOME/vi-imitation/extensions/<name>/ のディレクトリの名前になる
      { "name": "surround", "repo": "https://github.com/example/vi-imitation-surround", "version": "v0.1.0" }
    ]
  }
}
```

`version` には、タグ、ブランチ、コミットのハッシュを書ける。
`repo` は URL か絶対パスにする。
取得元のリポジトリは、最上位に宣言ファイル `manifest.json` と `main` パッケージを置き、宣言ファイルの `command` を `./<実行ファイルの名前>` にする。

| コマンド | 働き |
|---|---|
| `:ext sync` | 設定ファイルを読み直し、並べた拡張機能を取得してビルドし、入れる。版を変えたものは入れ替え、並べなくなったものは削除する |
| `:ext update` | `:ext sync` と同じだが、ロックファイルの記録を使わずに版を解決し直す。ブランチの版を最新にするときに使う |

取得したコミットは、設定ファイルの隣の `extensions.lock.json` に記録する。
設定ファイルと一緒に dotfiles のリポジトリで管理すると、別のマシンで `:ext sync` を打ったときに同じコミットを取り出す。

取得の間も編集を続けられる。
進み具合はメッセージの行に出て、終わると件数が出る。
失敗の理由と警告は、画面の中央のポップアップに出る（`<Esc>` で閉じる）。

入れたものがいつから使えるかは、次のとおりである。

- 新しく入れた拡張機能は、本体を起動し直すと使える
- 版を変えて入れ替えた拡張機能は、動いていれば止まり、新しい版が起動し直す。開いているファイルの種類で起動する拡張機能（LSP、構文の色）はすぐに、それ以外は次にその拡張機能の操作を呼んだときに起動する
- 宣言ファイル（キー、コマンド、起動の契機）が変わった版に入れ替えたときは、本体を起動し直すまで前の版が動き続ける
- 削除した拡張機能は、動いていれば止まる
- 止めて入れ替えるのは、`:ext sync` を打った server の拡張機能だけである。他の tmux の window の server は、起動し直すまで前の版を使う

設定ファイルの `extensions.install` に誤りがあるとき（JSONC の構文の誤りを含む）は、その回の `:ext sync` は何も削除しない。
`extensions/<name>/` に手で置いたディレクトリは、上書きも削除もしない。

## スクリプトの拡張機能

Go のソースファイル 1 つを、コンパイルせずに拡張機能として動かせる。
配布物の `vi-imitation-ext-script` が、Go のインタープリター yaegi でスクリプトを実行する。

`$XDG_DATA_HOME/vi-imitation/extensions/<ID>/`（`XDG_DATA_HOME` が空なら `~/.local/share/vi-imitation/extensions/<ID>/`）に、宣言ファイルとスクリプトを置く。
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

`contributes` の各項目の `description` は、キーの一覧と `:help` に出る説明文である。省いてもよい。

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

本体を起動し直して `:hello.insert` を打つと、カーソルの行の前に `// hello` が入る。

`command` には、配布物の `vi-imitation-ext-script` の絶対パスを書く。
配布物の場所を書かずに指す方法は未決である（基本設計 10 章）。
`args` の相対パスは、宣言ファイルのディレクトリから解決される。

### スクリプトから使えるもの

スクリプトが import できるのは、標準ライブラリのうち yaegi が記号の表を持つパッケージと、`github.com/piplupflipper/vi-imitation/ext` と `github.com/piplupflipper/vi-imitation/ext/server` だけである。
外部のモジュールは import できない。
`os.Getenv`、`os/exec`、`os.Exit`、`log.Fatal` は、コンパイルした Go と同じく動く。

ハンドラーは、`server.New` で作った `Server` に、`Command`、`Motion`、`TextObject`、`Operator`（とその `Async` の版）で操作の ID ごとに登録し、`Run` を呼ぶ。
拡張機能から本体へ送るもの（メッセージ、編集、ポップアップ、診断など）は `Server` のメソッド（`ShowMessage`、`Edit`、`OpenPopup`、`SetDiagnostics` など）で送る。
`ext/server` の関数とメソッドの一覧は `vi-imitation --docs script` に、使える標準ライブラリのパッケージと記号は `vi-imitation --docs script-symbols <import のパス>`（`vi-imitation --docs script-symbols strings`）にある。

### 色と仮想テキストを出す

範囲に色を付けるのは `SetDecorations`、本文に無い文字列（仮想テキスト）を出すのは `SetVirtualTexts` である（拡張機能 API の 0.19.0 から）。
どちらもバッファ全体の一覧を毎回送り、同じ拡張機能とバッファの前の一覧を置き換える。空の一覧で消える。
色は、色を付ける対象の名前（`Style`。「見た目の設定」の表の名前）と、直に付ける色（`Attr`。`ext.TextAttr` の `Fg`、`Bg`、`Sp` の `"#rrggbb"` と、`Bold` などの飾り）のどちらか、または両方で付ける。両方なら名前の色の上に直の色を重ねる。

仮想テキストの置き方（`Placement`）は次の 3 つで、Neovim の `nvim_buf_set_extmark` の `virt_text_pos` と同じ働きをする。

| 置き方 | 働き |
|---|---|
| `ext.VirtualTextInline` | 位置の文字の前に差し込み、後ろの本文を右へずらす（インレイヒント）。カーソルは仮想テキストの上に止まらず、`j` と `k` の列は仮想テキストの列も数える |
| `ext.VirtualTextEOL` | 行末の後ろに 1 列空けて出す（行末の注記）。画面の右の端で切る |
| `ext.VirtualTextOverlay` | 位置の文字の上に、本文をずらさずに重ねる（行頭の空白の上の罫線）。画面の右の端で切る |

仮想テキストの位置は、送った後の編集に合わせて本体がずらす（診断と同じ）。
次の例は、`:=` の前にインレイヒント `: int` を、`//` で始まる行の行末に注記を、4 つの空白で始まる行の先頭に罫線を出し、`#rrggbb` の文字の範囲をその色で塗るコマンド `vtdemo.show` である（宣言ファイルは「スクリプトの拡張機能」の例と同じ形で、`id` と `args` とコマンドの ID を替える）。

```go
s.Command("vtdemo.show", func(_ context.Context, b *server.Buffer, p *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
	var vts []ext.VirtualText
	var decs []ext.Decoration
	hint := &ext.TextAttr{Fg: "#8b80a8", Italic: true}
	for i := 0; i < b.LineCount(); i++ {
		line := b.Line(i)
		if j := strings.Index(line, " :="); j >= 0 {
			vts = append(vts, ext.VirtualText{Position: ext.Position{Line: i, Byte: j}, Placement: ext.VirtualTextInline,
				Chunks: []ext.VirtualTextChunk{{Text: ": int", Attr: hint}}})
		}
		if strings.HasPrefix(line, "//") {
			vts = append(vts, ext.VirtualText{Position: ext.Position{Line: i, Byte: len(line)}, Placement: ext.VirtualTextEOL,
				Chunks: []ext.VirtualTextChunk{{Text: "eol note", Style: "comment"}}})
		}
		if strings.HasPrefix(line, "    ") {
			vts = append(vts, ext.VirtualText{Position: ext.Position{Line: i, Byte: 0}, Placement: ext.VirtualTextOverlay,
				Chunks: []ext.VirtualTextChunk{{Text: "│", Attr: &ext.TextAttr{Fg: "#ff8800"}}}})
		}
		for k := 0; k+7 <= len(line); k++ {
			if line[k] == '#' && ext.IsHexColor(line[k:k+7]) {
				decs = append(decs, ext.Decoration{Range: ext.Range{Start: ext.Position{Line: i, Byte: k}, End: ext.Position{Line: i, Byte: k + 7}},
					Attr: &ext.TextAttr{Bg: line[k : k+7]}})
			}
		}
	}
	if err := s.SetVirtualTexts(ext.VirtualTextSetParams{Buffer: b.ID(), Version: b.Version(), VirtualTexts: vts}); err != nil {
		return ext.CommandExecuteResult{}, err
	}
	if err := s.SetDecorations(ext.DecorationSetParams{Buffer: b.ID(), Version: b.Version(), Decorations: decs}); err != nil {
		return ext.CommandExecuteResult{}, err
	}
	return ext.CommandExecuteResult{OK: true}, nil
})
```

### 範囲を隠す

バッファの範囲を画面に出さないようにするのは `SetConceals` である（拡張機能 API の 0.31.0 から）。
Neovim の extmark の `conceal` に `""` を付け、`conceallevel` を 3 にしたときと同じく、隠した文字を描かずに後ろの本文を左へ詰める。
1 つの範囲は 1 行の中だけで、バッファ全体の一覧を毎回送る。空の一覧で、隠すのをやめる。
範囲の代わりに記号を出したいときは、範囲の始まりの位置に `inline` の仮想テキストを置く。

隠した文字の扱いは次のとおりである。

- 行の折り返し、`gj` と `gk`、タブ文字の幅、ルーラーの列、マウスで押した位置は、隠した後の見た目で数える（Neovim は隠した文字も折り返しの幅に数える）
- ノーマルモードとビジュアルモードの移動は、隠した文字の上に着地しない。`h`、`l`、`w`、`W`、`e`、`E`、`b`、`B` は、着地点が隠れていれば同じ動作を繰り返し、ほかの移動と、`x`、`dw`、`.`、`p`、`u` などの編集の後は、動いた向きの見える文字へ移す
- 拡張機能が範囲を後から送ったとき（ファイルを開いた直後、`:N`、`G`、検索で移った先、`u` で戻した行）、カーソルが隠した文字の上にあれば、後ろの見える文字（無ければ前）へ移す。ビジュアルモードでは選択の両端を移す。コマンドラインモードの間に届いたら、ノーマルモードへ戻ってから移す。ビジュアルモードを抜けた後に届いたら、`gv` で選び直すときに、抜けたときには見えていた端を選択の内側へだけ移す。始まりは選択の中の最初の見える文字へ、終わりは最後の見える文字へ移し、行をまたぐ選択では次の行と前の行の文字と選択の中の改行も選択の中として探し、選択の外へは広げない。行単位の選択（`V`）は選ぶ行を変えず、端の列だけをその行の中の見える文字へ移す（`va[` で選んだ隠した `[` のように、抜けたときにもう隠していた端は移さない）。markdown の描画を切った間（`:markdown.render.toggle`）に選んだ範囲も、入れた後の `gv` で同じく移す。選択の中に見える文字が 1 つも無いときだけ、選択を見える 1 文字にし、その文字は、カーソルが隠した文字の上にあるときに範囲が届いて移る先（後ろの見える文字、無ければ前）にする
- マクロの再生（回数付きの再生を含む）、keymap に割り当てたキーの列、画面を描く前に打ち込んだキー（`:9998<CR>x`、`Gx`、`9997jx`、`:9998<CR>.` を続けて打つ、離れた行の `dd` を `gg` の後に `ux` で戻して続けて消すなど）は、画面を描かずにキーを続けて解釈する。その間にまだ範囲の届いていない行（markdown の描画では、窓とその上下の描く範囲の外の行）へ移ると、その行の文字は隠していないものとして働き、後で画面に描くと隠れる記号を書き換えることがある。マクロでは、記録のときに範囲が届いてから打ったキーと違う文字に働くことがある（[Vim との違い](vim-differences.md)）
- ただし、インサートモードを抜けた位置のカーソルは、抜けてからカーソルが動くかバッファが変わるまでの間に範囲が届いても動かさない（`zz` や `:w` を挟んでも動かさない）。画面のカーソルは後ろの見える文字（無ければ行末）に描くが、`a`、`i`、`x` は実際の位置に働く（Neovim と同じ。行末の `**bold**` の閉じの `*` の上の `a` は、強調の後ろに入る）
- `dw` や `cw` のようなオペレーターの後の移動は、隠した文字も本文の文字として数える
- インサートモードの間も隠したままにする。インサートモードの窓では素の本文を見せたい拡張機能は、一覧の `HideModes` に `ext.ModeInsert` を書く（拡張機能 API の 0.32.0 から。下の「インサートモードの窓で描かない」）
- 隠すのは編集の画面だけで、ポップアップとプレビューの中には素の本文を出す

次の例は、markdown のリンク `[text](url)` の `[` と `](url)` を隠すコマンド `conceal.links` である。

```go
link := regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
s.Command("conceal.links", func(_ context.Context, b *server.Buffer, _ *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
	var cs []ext.Conceal
	for i := 0; i < b.LineCount(); i++ {
		for _, m := range link.FindAllStringSubmatchIndex(b.Line(i), -1) {
			// m[0] は [ の位置、m[3] は ] の位置、m[1] は ) の後ろの位置である。
			cs = append(cs,
				ext.Conceal{Range: ext.Range{Start: ext.Position{Line: i, Byte: m[0]}, End: ext.Position{Line: i, Byte: m[0] + 1}}},
				ext.Conceal{Range: ext.Range{Start: ext.Position{Line: i, Byte: m[3]}, End: ext.Position{Line: i, Byte: m[1]}}})
		}
	}
	if err := s.SetConceals(ext.ConcealSetParams{Buffer: b.ID(), Version: b.Version(), Conceals: cs}); err != nil {
		return ext.CommandExecuteResult{}, err
	}
	return ext.CommandExecuteResult{OK: true}, nil
})
```

### インサートモードの窓で描かない

範囲の色（`SetDecorations`）、仮想テキスト（`SetVirtualTexts`）、隠した範囲（`SetConceals`）の一覧ごとに、`HideModes` に `ext.ModeInsert` を書くと、本体はインサートモードの窓ではその一覧を無いものとして扱う（拡張機能 API の 0.32.0 から）。
render-markdown.nvim がインサートモードの間だけ素の Markdown を見せるのと同じ見え方を、拡張機能との往復を待たずに作るためのものである。

- インサートモードの窓では、その一覧を描かず、行の折り返しと列の数え方にも数えず、カーソルを隠した文字に置かない規則にも使わない。書いていない一覧（ほかの拡張機能の構文の色など）は、インサートモードでもこれまでどおり描く
- 一覧は消さずに持ち、インサートモードの間の編集でも位置をずらす（範囲の色も、仮想テキストと同じくずらす）。インサートモードを抜けた窓は、一覧を送り直すのを待たずに、持っている一覧で描く。インサートモードの間も、編集のたびに一覧を送り直すと、抜けた瞬間の見え方が本文と合う
- 窓のモードは、窓に出しているバッファのモードである。ポップアップの入力の行で打っている間は、下のバッファを素にしない
- `HideModes` に書けるのは `ext.ModeInsert` だけである。ほかの名前を書いた一覧は、本体が通知の全体を捨てる（`SetDecorations` と `SetConceals` は、送る前に誤りを返す）
- 拡張機能 API が 0.32.0 より古い本体は `HideModes` を読まずに捨て、インサートモードでも描く。`InitializeEvent` の `APIVersion` を `ext.VersionLess` で比べ、古い本体では、インサートモードの窓（`OnWindowChange` の `Mode`）がある間は空の一覧を送る形に代える

```go
hide := []ext.Mode{}
if !ext.VersionLess(apiVersion, "0.32.0") {
	hide = []ext.Mode{ext.ModeInsert}
}
err := s.SetConceals(ext.ConcealSetParams{Buffer: b.ID(), Version: b.Version(), Conceals: cs, HideModes: hide})
```

### 行の塊を折り返さずに描く

行を折り返す窓（`lineWrap.enabled` が真）の中で、指定した行の塊だけを折り返さずに描かせるのは `SetNoWraps` である（拡張機能 API の 0.34.0 から）。
幅に収まらない表を、罫線の列をそろえたまま横にずらして見せるためのものである。
1 つの塊は、最初の行（`StartLine`）と最後の行の次の行（`EndLine`）で書く。バッファ全体の一覧を毎回送り、空の一覧で、折り返さないのをやめる。

塊の行の扱いは次のとおりである。

- 塊の行は、折り返さない窓の行と同じく 1 つの見た目の行に描き、右の端で切る。仮想テキスト、隠した範囲、色も同じく描く
- 塊の行は、同じ窓ではどれも同じ横の位置から描き、そろって横にずれる。塊の外の行は、今までどおり折り返す
- 横の位置は、カーソルが塊の行にあれば、折り返さない窓の横のスクロールと同じ規則（`scroll.sideMargin` の余白を残してカーソルを見せる）で動く。カーソルが塊を出ても、位置は保つ。塊の中の空の行（罫線を仮想テキストで描いた行など）にカーソルがあるときも位置は動かさず、カーソルを本文の 0 列目に描く
- 塊の行の上でマウスの横のホイールを回すと、その塊だけを `mouse.scrollColumns` の列だけ送る
- 塊の行の上の `j`、`k`、`gj`、`gk`、スクロール、マウスで押した位置は、塊の行の高さを 1 とし、塊の左の端から数えた見た目の列で数える。ルーラーの列は、行の先頭からの列である
- 重なる塊は、つないで 1 つの塊として扱う。隣り合うだけの塊は別の塊である
- 一覧を送り直したときは、前の一覧の重なる塊の横の位置を引き継ぐ。編集のたびに送り直しても、横の位置は左の端へ戻らない
- `HideModes` に `ext.ModeInsert` を書くと、インサートモードの窓では塊の行も折り返す（上の「インサートモードの窓で描かない」）
- 行を折り返さない窓では、一覧は何もしない（窓の全体が横にスクロールする）
- 左右に切れていることを示す記号（Vim の `listchars` の `extends` と `precedes`）は描かない。本体がどこまで横にずらしたかは、拡張機能へ知らせない
- 拡張機能 API が 0.34.0 より古い本体は、知らない通知として捨て、塊の行も折り返す。`InitializeEvent` の `APIVersion` を `ext.VersionLess` で比べ、古い本体では折り返されても崩れない形で描く

次の例は、`|` で始まる行の続きを 1 つの塊にするコマンド `table.nowrap` である。

```go
s.Command("table.nowrap", func(_ context.Context, b *server.Buffer, _ *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
	var rs []ext.NoWrapRegion
	for i := 0; i < b.LineCount(); i++ {
		if !strings.HasPrefix(b.Line(i), "|") {
			continue
		}
		start := i
		for i < b.LineCount() && strings.HasPrefix(b.Line(i), "|") {
			i++
		}
		rs = append(rs, ext.NoWrapRegion{StartLine: start, EndLine: i})
	}
	if err := s.SetNoWraps(ext.NoWrapSetParams{Buffer: b.ID(), Version: b.Version(), Regions: rs}); err != nil {
		return ext.CommandExecuteResult{}, err
	}
	return ext.CommandExecuteResult{OK: true}, nil
})
```

### ペインへ書き足す

ペイン（`OpenPane`）や中央のポップアップに開いたテキストの部品の末尾へは、`AppendView` で書き足せる（拡張機能 API の 0.20.0 から）。
部品の全体を送り直さずに、書き足すテキストだけを送る。
ペインのカーソルが最後の行にあれば、書き足すたびに最後の行へ追従し、`k` や `gg` で上の行へ動かしている間は、見ている行を動かさない。`G` で最後の行へ戻すと、また追従する。
1 つの部品が持つ行は 10000 行までで、超えたら古い行から捨てる。

利用者が閉じたペインを開き直したときに中身を戻すには、`server.NewTextLog` で作る写しを使う。
写しの `Append` で書き足すと、ペインが開いている間はペインへ送り、閉じている間は写しにだけ足す。
`Open` に、受け取った部品をペインに開いてその ID を返す関数を渡すと、閉じる前の中身と閉じている間に書き足した中身でペインを開き直す。
閉じた知らせ（`view/closed`）で写しをペインから外すのは `Server` が行うので、スクリプトの側で書かなくてよい。
`Open` は本体の応答を待つので、コマンドのハンドラーの中からは `go` で別の goroutine を起こして呼ぶ。

```go
tl := server.NewTextLog(s)
s.Command("log.show", func(_ context.Context, _ *server.Buffer, _ *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
	go func() {
		_ = tl.Open(func(c ext.ViewComponent) (ext.ViewID, error) {
			c.Title = "log"
			res, err := s.OpenPane(context.Background(), ext.PaneOpenParams{Component: c, Direction: ext.PaneDown})
			return res.View, err
		}, "")
	}()
	return ext.CommandExecuteResult{OK: true}, nil
})
// どの goroutine からでも書き足せる。色の名前を渡すと、書き足したテキストの全体にその色を付ける。
_ = tl.Append("built\n", "")
_ = tl.Append("error: x\n", "diagnostic.error")
```

### 出力と入力の行の組を出す

書き足す出力と 1 行の入力の行を組にした部品（`ext.ViewConsole`）は、REPL やチャットの欄のように、打った入力を送り、返事を出力に書き足す画面に使う（拡張機能 API の 0.22.0 から）。
ペイン（`OpenPane`）にも中央のポップアップにも開ける。`OpenPopup` で開くと、`Placement` に依らず中央に出る。

本体は、上に出力を、最後の行に前置き（`Prompt`）と入力の行を出し、入力の行をインサートモードにして開く。
利用者が入力の行で `<CR>` を打つと、中身を `view/select`（`OnView` の `ViewSelected`。`Item` が中身）で知らせ、入力の行を空にする。空の中身でも知らせる。
送ったときは、出力を上へ動かして読み返していても、出力を末尾へ戻して返事が見えるようにする。
入力の行は 1 行で、貼り付けた改行は空白になる。
`<Up>` と `<Down>`（ノーマルモードでは `k` と `j` も）で、送った中身の履歴をたどれる。
たどり方はコマンドラインの履歴と同じで、入力の行に打った文字列で始まる履歴だけが出て、最も新しい履歴の次は打った行に戻る。呼び出した行を直すと、次は直した後の行で始まる履歴を探す。
`keymap` で `j` と `k` に操作の ID（`display-down` など）を割り当てていてもたどれる。`"k": "gk"` のようにキーの列へ展開する割り当てでは、`k` と `j` ではたどれないので、`<Up>` と `<Down>` を使う。
インサートモードの `<BS>`、`<Del>`、`<Left>`、`<Right>`、`<Home>`、`<End>`、`<C-w>`、`<C-u>` で入力の行を直せる（`AskInput` の問いの入力と同じく、結合文字は前の文字と一緒に 1 文字として扱う）。
`<Esc>` でノーマルモードへ戻っても閉じない。
ノーマルモードの `<C-w>w` で出力へ移ると、`k`、`/`、`y` などで出力を読み返せ、もう一度 `<C-w>w` で入力の行へ戻る。
[マウス](#マウス)を使っていれば、ホイールで出力を送り、クリックで出力と入力の行の間を移れる。
中央のポップアップはノーマルモードの `<Esc>` で、ペインは `:q` か端末多重化ソフトの操作で閉じる。
出力へは `AppendView` で書き足し、書き足しても、打ちかけの入力の行の中身、カーソル、モードは変わらない。
`UpdateView` は出力と前置きだけを置き換え、入力の行と履歴は変えない。

閉じた後に開き直して出力と履歴を戻すには、`server.NewConsoleLog` で作る写しを使う（使い方は `server.NewTextLog` と同じ）。
履歴は本体が閉じたら捨てるので、受けた中身を `ext.AppendConsoleHistory` で積んでおき、`Open` に渡す関数の中で部品の `History` に入れる。
次の例は、打った文字列をそのまま出力へ返すコマンド `echo.open` である。

```go
log := server.NewConsoleLog(s, "> ")
var mu sync.Mutex
var history []string
s.OnView(func(_ context.Context, e *server.ViewEvent) {
	view, _, ok := log.Attached()
	if e.Kind != server.ViewSelected || !ok || e.View != view {
		return
	}
	mu.Lock()
	history = ext.AppendConsoleHistory(history, e.Item)
	mu.Unlock()
	_ = log.Append("> "+e.Item+"\n", "comment")
	_ = log.Append(e.Item+"\n", "")
})
s.Command("echo.open", func(_ context.Context, _ *server.Buffer, _ *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
	go func() {
		_ = log.Open(func(c ext.ViewComponent) (ext.ViewID, error) {
			c.Title = "echo"
			mu.Lock()
			c.History = append([]string(nil), history...)
			mu.Unlock()
			res, err := s.OpenPane(context.Background(), ext.PaneOpenParams{Component: c, Direction: ext.PaneDown, Size: 30, Focus: true})
			return res.View, err
		}, "")
	}()
	return ext.CommandExecuteResult{OK: true}, nil
})
```

#### 入力の行の補完

部品の `Complete` を `true` にして開いた組は、入力の行を拡張機能が返す候補で補う（拡張機能 API の 0.24.0 から）。
デバッガーの REPL で、式の続き（`obj.` の後の属性の名前など）を補うのに使う。
`Complete` は開くとき（`OpenPane`、`OpenPopup`、切り替えの部品の新しい子）だけ読み、`UpdateView` では変わらない。
`Complete` の無い組は今までどおりで、`<Tab>` はタブ文字として入る。

本体は、インサートモードで入力の行を打つたびに、入力の行の中身とカーソルの位置を `console/complete` で問い合わせ、返った候補を入力の行の上の一覧に出す。
カーソルの前が空白か入力の行の先頭なら問い合わせず、一覧を閉じる。
一覧の行の数の上限（`completionMenu.height`）と、選んだ候補と打った語の色は、コマンドラインの補完と同じである。
選んでいない候補は、組の窓と見分けられるように、本文と同じ色で描く。
選んでいる候補は、色に加えて、左の列の `>` でも示す。
キーは次のとおりである（オーナーの nvim の blink.cmp の設定に合わせた。`<C-y>` は blink.cmp の preset の `enter` に無いが、Vim の補完の一覧と同じく受ける）。

| キー（インサートモード） | 一覧を出しているとき | 一覧を出していないとき |
|---|---|---|
| `<C-n>`、`<Tab>`、`<Down>` | 次の候補を選ぶ（最初は何も選んでいない） | 補完では扱わない（`<Tab>` はタブ文字、`<Down>` は履歴） |
| `<C-p>`、`<S-Tab>`、`<Up>` | 前の候補を選ぶ | 補完では扱わない（`<Up>` は履歴） |
| `<C-Space>`（端末からは `<C-@>` として届く） | 補完では扱わない | 問い合わせて一覧を出す |
| `<CR>` | 選んだ候補を入れる。選んでいなければ一覧を閉じて送る | 送る |
| `<C-y>` | 選んだ候補を入れる。選んでいなければ一覧を閉じる | 補完では扱わない |
| `<C-e>` | 一覧を閉じる | 答えを待っていれば取り消す（後から一覧を出さない） |
| `<Esc>` | 一覧を閉じてノーマルモードへ戻る | ノーマルモードへ戻る |

問い合わせは、答えを待たずにキーの処理を続ける。
答えを待つ間に打ち足した文字は、前の答えの候補を絞り込んで出し続け、次の答えで置き換える。
選んだ候補は、打ち足した後も次の答えの後も、同じ候補が残っていれば選んだままにする（答えの届く時機で `<CR>` の結果が変わらない）。
本体は、入力の行が変わるたびに前の問い合わせを取り消し（`$/cancel`）、最後に送った問い合わせの答えだけを使う。

マクロとドットリピートには、一覧で選ぶキーと閉じるキーを記録せず、候補を入れたことを入れた文字列として記録する（置き換えた範囲を消す `<BS>` と `<Del>` と、入れた文字のキーの列）。
再生では問い合わせず、一覧も出さず、記録した文字列を入れる。
このため、利用者が設定の `keymap` でインサートモードの `<BS>` か `<Del>` の割り当てを変えていると、候補を入れたときの消し方もその割り当てに従う。
記録の `<BS>` と `<Del>` は、入力の行の `<BS>` と `<Del>` と同じく、結合文字を前の文字と一緒にした 1 文字を 1 つで消す数にする。
カーソルの後ろまでを置き換えた候補は、マクロに `<Del>` を記録する。
そのマクロをレジスターから貼ると、`<Del>` は `<80>kD` と見える（[マクロの中の特殊キー](#マクロの中の特殊キー)）。書き直して取り込み直しても、`<Del>` として再生する。
端末多重化ソフトで別のペインへ移っても、一覧は出たまま残る（本体は端末のフォーカスの出入りを読まない）。戻って打てば今までどおり絞り込む。

拡張機能は、`Server.ConsoleComplete`（時間のかかる問い合わせ先へ問うなら `ConsoleCompleteAsync`）で答えを返す。
候補（`ext.ConsoleCompletionItem`）は、一覧に出す `Label`、入れる文字列 `Text`（空なら `Label`）、選んだときに置き換える入力の行の中のバイトの範囲 `Start` と `End`、省ける種類 `Kind`（一覧の項目の右に出る）を持つ。
`Start` はカーソル（`p.Cursor`）より後ろにできない。カーソルの前の語の一部だけを置き換えるなら、語の始まりを `Start` に、カーソルを `End` にする。
候補を求められないときは、誤りでなく `OK` を `false` にして返す。

```go
s.ConsoleComplete(func(_ context.Context, p *ext.ConsoleCompleteParams) (ext.ConsoleCompleteResult, error) {
	before := p.Text[:p.Cursor]
	start := strings.LastIndexAny(before, " .(") + 1
	res := ext.ConsoleCompleteResult{OK: true}
	for _, w := range []string{"append", "apply", "items"} {
		if strings.HasPrefix(w, before[start:]) {
			res.Items = append(res.Items, ext.ConsoleCompletionItem{Label: w, Start: start, End: p.Cursor, Kind: "method"})
		}
	}
	return res, nil
})
```

### 複数の子を見出しの行で切り替える

<!-- help-words: view.child-* -->

切り替えの部品（`ext.ViewSwitcher`）は、テキスト、一覧、木、出力と入力の行の組の部品を子として並べ、見出しの行で選んだ 1 つの子だけを出す（拡張機能 API の 0.23.0 から）。
デバッガーの区画（変数、スタック、REPL、出力）のように、1 つのペインに複数の画面を重ねて置くのに使う。
ペイン（`OpenPane`）にも中央のポップアップ（`OpenPopup` の `Placement` が `center`）にも開ける。

子（`ext.ViewChild`）は、部品の中で一意な `ID`、見出しの行に出す `Title`、子の部品の `Component` と、省ける `Key`（その子へ直に切り替えるノーマルモードの 1 つのキー。見出しの行に `[S]` の形で出る）を持つ。
部品の `Selected` で、開いたときに選ぶ子を指す（省けば最初の子）。
本体は子ごとに中身（カーソル、スクロール、木の開閉、入力の行と履歴）を持ち、子を切り替えても捨てない。

利用者は、部品の中のノーマルモードで、次のキーで子を切り替える。

| キー | 操作の ID | 働き |
|---|---|---|
| `]v` | `view.child-next` | 次の子へ。回数の数だけ進み、最後の次は最初へ回る |
| `[v` | `view.child-prev` | 前の子へ。回数の数だけ戻り、最初の前は最後へ回る |
| `]V` | `view.child-last` | 最後の子へ |
| `[V` | `view.child-first` | 最初の子へ |
| 子の `Key` | - | その子へ |

見出しの行の子の名前をマウスで押しても切り替わる。
出力と入力の行の組の子では、出力と入力の行のどちらのノーマルモードでも切り替えのキーが効く。
組の子は入力の行のノーマルモードで始まり（`i` などで打ち始める）、切り替え直したときは、最後にいた出力か入力の行へノーマルモードで戻る。子を離れるときに、インサートモードとビジュアルモードは終わる。
利用者が切り替えると、`view/childSelect`（`OnView` の `ViewChildSelected`。`Child` が選んだ子）で知らせる。
見えていない子の中身は、この知らせを受けてから作ってもよい。

子の中身は、`UpdateView` と `AppendView` の `Child` に子の ID を入れて、その子だけを置き換えるか書き足す。見えていない子にも当たり、切り替えたときに最新の中身が出る。
`Child` を書かない `UpdateView` は部品の全体を置き換え、同じ ID の子は状態を保ったまま中身を替え、無くなった子を捨てる。`Selected` を書けばその子を選ぶ（このときは `view/childSelect` を送らない）。
全体の置き換えは、書き足した出力も送った中身で置き換えるので、選ぶ子だけを替えるときは `SelectViewChild(view, child)` を使う。子の中身（書き足した出力、打ちかけの入力）は変わらず、`view/childSelect` も送らない。
子の中で起きた知らせ（`ViewSelected`、`ViewKey`、`ViewExpanded`、`ViewInputChanged`）は、`Child` に子の ID が入る。
写し（`server.NewTextLog`、`server.NewConsoleLog`）を子に結びつけるときは、`Open` の 2 つ目の引数か `Rebind(view, child)` に子の ID を渡す。

宣言ファイルの `contributes.popupKeys` の項目に `children`（子の ID の列）を書くと、その子を出しているときだけキーが効く（書かない項目は、その拡張機能のどの部品でも効く）。
同じキーを子ごとに別の働きにできる。
`action` に `view.child-next`、`view.child-prev`、`view.child-first`、`view.child-last` を書くと、拡張機能を呼ばずに子を切り替える。
`popupKeys` は部品の中で本体の既定のキーより先に効くので、次のように書くと、部品の中の `<Tab>` と `<S-Tab>` が子の切り替えになり、エディタの側の `<Tab>` と `<S-Tab>` はタブの移動のままである。
子を切り替える `action` の項目は回数（`3<Tab>`）の数だけ進む。ほかの項目に回数を付けると、今までどおり回数とキーは本体の既定のキーとして働く。

```jsonc
"popupKeys": [
  { "id": "dap.next", "keys": "<Tab>", "action": "view.child-next", "children": ["scopes", "threads", "repl"] },
  { "id": "dap.prev", "keys": "<S-Tab>", "action": "view.child-prev", "children": ["scopes", "threads", "repl"] },
  { "id": "dap.remove", "keys": "d", "children": ["watches"] }
]
```

`children` を書かない `<Tab>` の項目は、その拡張機能のどの部品でも効き、切り替えの部品でない部品では何もしない（タブの移動にもならない）。
古い本体は `switcher` の部品を開けないので、`initialize` の `apiVersion` を `ext.VersionLess` で比べてから使う。

### 1 行の入力を聞く

利用者に 1 行の文字列を聞くには、`AskInput` を使う（拡張機能 API の 0.21.0 から）。
本体は、コマンドラインの行（設定 `commandLine.popup` が真なら画面の上の枠）に、`Title` を前置きにして `Default` を入力の初めの中身として出す。
利用者は、`:` のコマンドラインと同じ文字、`<Tab>`、`<BS>`、貼り付けに加えて、`<Left>`、`<Right>`、`<Home>`、`<End>`、`<Del>` と、インサートモードと同じ `<C-w>`、`<C-u>` で編集し、`<CR>` で確定し、`<Esc>` か `<C-c>` で取り消す。
`:` のコマンドラインには無い移動のキーがあるので、既定値の途中だけを直せる。
中身を消し切った後の `<BS>` では取り消さないので、空の文字列でも答えられる。
ペインの中のキー（`contributes.popupKeys`）から聞いたときは、端末多重化ソフトのペインにも問いが出る。
答えを待つ間に `ctx` を取り消すと、本体はすぐに問いを画面から消し、取り下げたことを利用者に知らせる。
利用者が問いに打ちかけていたなら、取り下げから 1 秒の間に打ち続けたキーを、`<Esc>` か `<CR>` まで捨てる（バッファの編集にしないため）。
結果の `Cancelled` で、空の文字列の確定と取り消しを見分ける。
`Title` と `Default` に改行は入れられない。

`AskChoice` の問いと同じ列に並び、一度に 1 つずつ出る。
答えを受け取ってから次の問い（`AskInput` か `AskChoice`）を続けて送ってよい。
利用者が答えと一緒に次の答えを送ったとき（2 行の貼り付けや先打ち）、本体は、答えの後に届いていたキーを短い間（0.3 秒）処理せずに取っておき、その間に届いた次の問いの入力にする（2 つ目の答えがバッファの編集にならない）。
一覧（`OpenPane` と `OpenPopup` の一覧と木）で項目を選んだ後に聞く問いも同じである。
間に次の問いが届かないか、拡張機能がファイルかペインを開いたら（`OpenEditor`、`OpenPane`）、取っておいたキーをふつうのキーとして処理する。
答えた後に手で打つキーは取っておかないので、遅れない。
答えのキーはマクロに記録されないので、マクロの再生中の操作（`Sync` が真のコマンド）からは聞かない。
`AskInput` は利用者の答えを待つので、コマンドのハンドラーの中からは `go` で別の goroutine を起こして呼ぶ。
古い本体は誤りを返すので、`initialize` の `apiVersion` を `ext.VersionLess` で比べてから使う。

```go
s.Command("greet.ask", func(_ context.Context, _ *server.Buffer, _ *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
	go func() {
		res, err := s.AskInput(context.Background(), ext.InputAskParams{Title: "名前: ", Default: "world"})
		if err != nil || res.Cancelled {
			return
		}
		_ = s.ShowMessage(ext.MessageInfo, "hello, "+res.Value)
	}()
	return ext.CommandExecuteResult{OK: true}, nil
})
```

### レジスターへ入れる

本体のレジスターへテキストを入れるには、`SetRegisterAsync` を使う（拡張機能 API の 0.25.0 から）。
`Register` に名前（`a`〜`z`、`A`〜`Z`、`_`）を書けばそのレジスターへ、省けば無名のレジスターへ入れる。
`Linewise` を `true` にすると行単位、省くと文字単位で入る。行単位の `Text` の最後の改行は、書いても書かなくてもよい。
入れ方は、名前を付けた `y` と同じである（`"ay` のように名前付きのレジスターに書いて履歴にも積み、大文字の名前は追記し、`_` には何も書かない）。
履歴の先頭が変わったら、`y` と同じくホストのクリップボードへも送る（設定 `registers.clipboard` に従う）。
入れたことは本体が知らせない（`y` と同じ）。履歴の 1 件の上限を超えた値と、クリップボードへ送るには大きすぎる値だけ、本体がメッセージの行に出す。
使えない名前は、本体が E354 をメッセージの行に出し、誤りを返す。
利用者が `"a` のように名前を付けてペインやポップアップの中のキー（`contributes.popupKeys`）を打つと、`OnView` の `ViewEvent` の `Register` にその名前が入る（付けなければ空）。
それを `Register` に渡せば、利用者が指定したレジスターへ入れられる。
`ViewEvent` の `Origin`（キーの番号）も `Origin` に渡すと、本体はメッセージとクリップボードを、そのキーを打った client へ送る。
拡張機能がレジスターを読む口は無い。

`SetRegisterAsync` は、応答を待たずに戻り、呼んだ順に 1 つずつ本体へ送る（前の応答を待ってから次を送る）。
本体は届いた順に書くので、続けて入れるもの（`"ac` の後の `"Ac`）は、フックの中か、拡張機能が持つ 1 本の goroutine から順に呼ぶ。
入れるたびに `go` で goroutine を起こして呼ぶと、呼ぶ順が決まらず、続けて入れたものの順が入れ替わる。
応答を待ちたいときは `SetRegister` を使う（同じ列に積み、その応答を待つ。フックの中からは呼べない）。
JSON にして 64 MiB（本体が読む 1 件のメッセージの上限）に近い値は、送らずに `server.ErrRegisterTooLarge` を返す。

マクロとドットリピートの再生の中でも打たれるキーは、宣言ファイルの `popupKeys` の項目に `"sync": true` を書く。
再生中にそのキーを打つと、本体は `ViewEvent` の `Sync` を真にして知らせ、応答を待ってから次のキーへ進む（`"azy<Esc>"ap` の `"ap` が、入れた後の `a` を貼る）。
フックは `e.Defer()` で応答の関数を受け取り、入れる中身を `ext.ViewKeyResult` の `Register` に入れて返す（このときは `SetRegisterAsync` で送らない）。
応答しないと、本体は再生の期限でその位置の再生を止める。

```go
// manifest.json: "popupKeys": [{ "id": "hello.copy", "keys": "c", "sync": true }]
s.OnView(func(_ context.Context, e *server.ViewEvent) {
	if e.Kind != server.ViewKey || e.Key != "hello.copy" {
		return
	}
	p := ext.RegisterSetParams{Register: e.Register, Text: e.Item, Origin: e.Origin}
	if reply := e.Defer(); reply != nil {
		_ = reply(ext.ViewKeyResult{Register: &p}) // 再生中。後から（別の goroutine で）呼んでもよい
		return
	}
	_ = s.SetRegisterAsync(p, nil)
})
```

### ファイルをタブとして開く

ファイルかバッファを開くには、`OpenEditor` を使う（`editor/open`）。
`Focus` を `true` にするとタブにして移り、`false` にするとカーソルを移さずに開く。
`Focus` が `false` で、まだどのタブでもないファイルは、タブを増やさずに画面に出さないバッファとして開く（FR-109。`buffer/save` で書き出したらすぐ閉じる）。

カーソルを移さずにタブとして足したいときは、`Tab` を `true` にする（拡張機能 API の 0.38.0 から。FR-394）。
タブは、`Focus` が `true` のときと同じ client の、カーソルのあるタブの右に入る。カーソルのあるタブとフォーカスは替わらない。
既にどれかの client のタブのファイルは、タブを動かさずにそのバッファを返す。画面に出さないバッファは、そのままタブにする（保存の後に閉じなくなる）。
`Focus` が `true` のときと `Peek` のときは、`Tab` を読まない。
コマンドの結果の `Open`（`ext.CommandExecuteResult.Open`）でも同じく効く。

続けて開いたタブは、どれもカーソルのあるタブのすぐ右に入るので、後に開いたものほど左に並ぶ。
複数のファイルを、カーソルのあるタブの右に順に並べるときは、逆の順に開く。

```go
// paths[0] へ移り、その右に paths[1:] を順に並べる。
if _, err := s.OpenEditor(ctx, ext.EditorOpenParams{Path: paths[0], Focus: true}); err != nil {
	return err
}
for i := len(paths) - 1; i >= 1; i-- {
	if _, err := s.OpenEditor(ctx, ext.EditorOpenParams{Path: paths[i], Tab: true}); err != nil {
		return err
	}
}
```

拡張機能 API が 0.38.0 より古い本体は、`Tab` を読まずに捨て、まだ開いていないファイルを画面に出さないバッファにする。
`InitializeEvent` の `APIVersion` を `ext.VersionLess` で比べ、古い本体では送らない形に代える。

### テキストの部品の中のキーの位置

テキストの部品（`ext.ViewText`）の中で `contributes.popupKeys` のキーを打つと、`OnView` の `ViewKey` の `Cursor` に、打った時点のカーソルの位置が入る（拡張機能 API の 0.41.0 から。FR-412）。
色の範囲（`Highlights`。`ext.Decoration` の `Range`）と同じく、`Line` は渡した `Text` の行（0 から。改行で分けた行）、`Byte` は行の先頭からのバイト数で数える。
全角の文字も UTF-8 のバイトで数える。
`Format` が `markdown` の部品は、本体がコードの囲みの行を除いて出すが、`Line` は除く前の `Text` の行である。
`Text` に当たる行が無い所（囲みの行しか無いときに本体が置いた空の行、`markdown` の部品へ書き足した行）では `Cursor` は `nil` である。
カーソルは文字の先頭にあるので、行末では最後の文字の先頭、空の行では 0 になる。
分割したペイン（`OpenPane`）、中央のポップアップ、切り替えの部品のテキストの子のどれでも入る。
カーソルの近くのポップアップは、`Focus` を `true` にして開いたときだけ部品の中でキーを打てる。
一覧、木、入力の行、ファインダー、出力と入力の行の組の部品では `nil` である。
図や表をテキストで描き、カーソルを置いた所の項目を `<CR>` で開くときに使う。

位置は、キーを打った時点に本体が出していた中身で数える。
`UpdateView` は本体の応答を待たないので、描き直しを送った直後に打たれたキー（先行入力、マクロの再生）は、描き直す前の中身の位置で届く。
どの中身の位置かは `ViewEvent.Seq` で見分ける。
本体は、`UpdateView` の `Seq` を中身の印として覚え、その中身の中で打ったキーの `Seq` に入れる（開いたときの中身は 0）。
描き直すたびに 1 から増やす `Seq` を付けて送り、View と `Seq` の組ごとに中身と位置の対応を残しておき、届いた `View` と `Seq` の組の対応で引く。
`Seq` は View ごとに数える。開いたときの中身はどの View でも `Seq` が 0 なので、`Seq` だけで引くと、別の View の対応と重なる。
描き直しが無いまま続けて打ったキーは、同じ `Seq` で届く。
`Seq` を付けずに描き直すと、どの知らせも `Seq` が 0 になり、どの中身の位置かは見分けられない。
`Seq` を付けたり付けなかったりする描き直しはしない。
`Seq` を付けない描き直しを当てると本体の覚える `Seq` は 0 に戻るので、0 の対応を上書きし、その前後で打ったキーを見分けられなくなる。
一度 `Seq` を付けた View の描き直しには、必ず付ける。

```go
// manifest.json: "popupKeys": [{ "id": "hello.open", "keys": "<CR>" }]
var (
	mu    sync.Mutex
	seq   = map[ext.ViewID]uint64{}                            // View ごとの、最後に付けた Seq
	drawn = map[ext.ViewID]map[uint64]map[ext.Position]string{} // View と Seq の組ごとの、位置から開くファイルへの対応
)

// opened は、開いた View の、開いたときの中身の対応 m を Seq 0 で覚える。
func opened(view ext.ViewID, m map[ext.Position]string) {
	mu.Lock()
	defer mu.Unlock()
	drawn[view] = map[uint64]map[ext.Position]string{0: m}
}

// redraw は、View の図を描き直す。対応 m を、その View の新しい Seq で覚えてから送る。
func redraw(s *server.Server, view ext.ViewID, text string, m map[ext.Position]string) {
	mu.Lock()
	seq[view]++
	n := seq[view]
	drawn[view][n] = m
	mu.Unlock()
	_ = s.UpdateView(ext.ViewUpdateParams{View: view, Seq: n, Component: ext.ViewComponent{Kind: ext.ViewText, Text: text}})
}

s.OnView(func(_ context.Context, e *server.ViewEvent) {
	if e.Kind == server.ViewClosed {
		mu.Lock()
		delete(seq, e.View)
		delete(drawn, e.View)
		mu.Unlock()
		return
	}
	if e.Kind != server.ViewKey || e.Key != "hello.open" || e.Cursor == nil {
		return // 古い本体（0.40.0 まで）は Cursor を送らない
	}
	mu.Lock()
	path, ok := drawn[e.View][e.Seq][*e.Cursor] // 位置を数えた中身の対応で引く（実際は、行とバイトの範囲で引く）
	mu.Unlock()
	if ok {
		// LeavePane は、分割したペインで打ったときに、開いたファイルのペインへフォーカスを移す（次の節）。
		go func() {
			_, _ = s.OpenEditor(context.Background(), ext.EditorOpenParams{Path: path, Focus: true, LeavePane: true})
		}()
	}
})
```

同じ View の古い `Seq` の対応は、その View の新しい `Seq` のキーが届いた後に捨ててよい（別の View の対応は捨てない）。
描き直した後のカーソルは、前と同じ行の同じバイトに置き、全角の文字の途中なら文字の先頭へ、短くなった行なら最後の文字の先頭へ寄せる。
`AppendView` で書き足しても `Seq` は変わらない。
書き足した 1 行が上限（`ext.ViewTextMaxLineBytes`）を超えて次の行へ送られたときと、古い行を捨てたときは、本体の行（`server.TextLog` の写しと同じ行）で数える。

### ペインの中のキーで開いたファイルへフォーカスを移す

分割したペイン（`OpenPane`）の一覧と木の項目を `<CR>` で選んだ後に `OpenEditor`（`Focus` が `true`）で開くと、本体は端末多重化ソフト（tmux、herdr、herdr app）のフォーカスを、部品のペインから、ファイルを開いた client のペインへ移す。
`contributes.popupKeys` のキー（`OnView` の `ViewKey`）の後に開いたときは、フォーカスは部品のペインに残る。
本体は、キーの後に届いた `OpenEditor` が、そのキーへの応答か、別の理由（デバッガーが止まった位置など）で開いたものかを見分けられないので、ペインで打ち続けている利用者からフォーカスを奪わないようにしている。

`popupKeys` のキーへの応答で開いたファイルへフォーカスを移したいときは、`EditorOpenParams` の `LeavePane` を `true` にする（拡張機能 API の 0.42.0 から。FR-413）。
テキストの部品に描いた図の中の名前を `<CR>` で開き、そのまま編集するときに使う（前の節の例）。
`sync` を付けたキーをマクロの再生で打ったとき（`ViewKey` の `Sync` が `true`。`e.Defer()` で応答するもの）も、同じく移る。

本体が移すのは、選んだ後の `OpenEditor` と同じく、次のすべてを満たすときだけである。
満たさなければ、ファイルは開くが、フォーカスは部品のペインに残る。

- その拡張機能への最後の操作が、分割したペインの中で打った `popupKeys` のキーである。中央のポップアップ（`OpenPopup`、端末多重化ソフトの外で `OpenPane` が代わりに出すもの）のキーでは移さない
- キーの後の、その拡張機能からの最初の `OpenEditor` である。1 つのキーで 2 つのファイルを開くと、移るのは最初の 1 つだけである
- キーの後に、利用者がどの client でもキーを打っていない。マクロの再生の中の続きのキーは数えない
- キーから 1 秒（仮）の内に届いた。待ちの長い処理（言語サーバーへの問い合わせなど）の後に開くと移らない
- 端末多重化ソフトのアクティブなペインが、まだ部品のペインである（キーを打たずに別の window へ移った利用者を引き戻さない）
- `Focus` が `true` で、そのキーを打った client のタブに開いた（別の client のタブのファイルなら、`LeavePane` に依らず、今までどおりその client のペインへフォーカスが移る）

本体は、その `OpenEditor` がキーへの応答かを見分けない。
上の条件を満たせば、キーと関係の無い理由（コマンドの応答、言語サーバーからの知らせ、時間のかかる処理の後）で送った `OpenEditor` でも、`LeavePane` が付いていれば移す。
たとえば、コマンドの応答で開く処理の途中に、利用者がペインで別の `popupKeys` のキーを打ち、その 1 秒の内に `LeavePane` 付きの `OpenEditor` が届くと、フォーカスはペインから出る。
このため、`LeavePane` は `popupKeys` のキーへの応答の `OpenEditor` にだけ付ける。
開く処理の共通の関数でいつも付ける形にはしない。
ペインのキーと関係の無い `OpenEditor`（印の無いもの）に付けても、フォーカスは動かない。

`Peek` と、コマンドの結果の `Open`（`ext.CommandExecuteResult.Open`）では読まない。
拡張機能 API が 0.42.0 より古い本体は、`LeavePane` を読まずに捨て、フォーカスは部品のペインに残る。
版を比べずに付けて送ってよい。

### ブレークポイントを足し、消す

ファイルと行を指定してブレークポイントを足し、消すには、`EditBreakpoints` を使う（拡張機能 API の 0.45.0 から。FR-443）。
`Add` と `Remove` に、ファイルの絶対パス（`Path`）と 1 から数えた行（`Line`。Vim の行番号と同じ）を並べる。
`Add` には、条件の式（`Condition`）も書ける。
本体は、DAP の拡張機能（ブレークポイントの操作の提供者）へ渡す。
利用者が `<leader>db` で置いたときと同じく、行の左に `B` が出て、デバッグ中ならすぐデバッグアダプターへ送られる。

- 足すものは、その行に無ければ置き、あれば変えない（切り替えない）。`EditBreakpoints` で足したものがあれば、`Condition` を書くとその条件を置き換える
- 消すものは、`EditBreakpoints` で足したもののうち、その行のものだけを消す
- 利用者が `<leader>db` などで手で置いたものは、`EditBreakpoints` では消えない。行が一致しても消さず、`NotFound` に入る。手で置いたものがある行に足しても、`Condition` を含めて何も変えず、手で置いたもののまま残る。足したものを利用者が `<leader>db` で消して置き直したものも、手で置いたものになる
- 足したものを、利用者が `<leader>db`、`:breakpoint.clear`、ペインのブレークポイントの区画の `d` で消すのは、今までどおりできる
- `EditBreakpoints` で足したものは、足したときの行で消せる。デバッグアダプターが行を移しても（debugpy は関数の docstring の行に置いたものを `def` の行へ移す）、利用者の編集で行がずれても同じである。足したものが手で置いたものの行へ移ったときは、1 つにまとめて手で置いたものを残す
- 消すもので、一致するものが無かったものは、結果の `NotFound` に入る（`OK` は `true` のまま）。消したつもりのものが残ったかは、これで見る
- 足したものが利用者の編集で別の行へずれた後に、同じ行へ足し直しても、その行には置かれない（足したときの行で「既にある」と扱う。#724）
- 1 回の呼び出しの中では、消すものを先に、足すものを後に当てる
- 開いていないファイルにも置ける。そのファイルを開いたときに `B` が出る。デバッグを始めると、開いていなくてもそこで止まる
- 行は、そのファイルを開いていれば、開いているバッファの行（保存していない編集を含む）で数える

次のときは何も変わらず、結果の `OK` が `false` になり、`Reason` に理由が入る（Go の `error` は `nil` である）。

- ブレークポイントの提供者が無い（DAP の拡張機能を使わない設定など）
- パスが絶対パスでない、行が 1 未満
- 足すファイルが無い、通常のファイルでない、足す行がファイルの行数を超える（消すものは、ファイルが無くても受け付ける）

デバッグアダプターが行を確かめたか（`B` か `b` か）は、結果に入らない。印の種類で見る。
拡張機能がブレークポイントの一覧を読む口と、デバッグを始める口は無い。
自分が置いた行だけを後で消すときは、置いた一覧を拡張機能の側で覚えておく。

```go
// 置いた行を覚えておき、終わるときに消す。ループの上（ハンドラーの中）からは呼べないので、goroutine から呼ぶ。
locs := []ext.BreakpointLocation{
	{Path: "/srv/app/handler.py", Line: 12},
	{Path: "/srv/app/usecase.py", Line: 30, Condition: "user_id == 3"},
}
res, err := s.EditBreakpoints(ctx, ext.BreakpointEditParams{Add: locs})
switch {
case err != nil:
	// 本体が古い（0.44.0 まで）か、通信の誤り。
case !res.OK:
	_ = s.ShowMessage(ext.MessageError, "ブレークポイントを置けない: "+res.Reason)
}
// 後で: 足したときの一覧をそのまま渡す。res.NotFound が空でなければ、その行は消えずに残っているか、既に無い。
// res, err = s.EditBreakpoints(ctx, ext.BreakpointEditParams{Remove: locs})
```

拡張機能 API が 0.45.0 より古い本体は、`EditBreakpoints` に誤り（method not found）を返す。

### ペインの幅を変える

開いているペインの幅を変えるには、`ResizePanes` を使う（拡張機能 API の 0.46.0 から。FR-451）。
左から右へ隣り合って並ぶ 2 つ以上のペインを `Panes` に左から並べ、それぞれの幅を 1 回で渡す。
ペインは、`OpenPane` で開いた部品の ID（`View`）か、そのバッファをタブに持つ client のペイン（`Buffer`。`OpenPane` の `Anchor` と同じ）で指す。
幅は、境目の線を含まない桁数（`Cells`）か、指したペインの桁数の和に対する百分率（`Percent`）で書き、どちらも書かないペインは残りを等分する。
並びの外のペイン（左のシェルなど）の幅は変わらない。
境目を動かす順は本体が決めるので、呼ぶ順を考えなくてよい。

```go
// 木を、木と版とファイルの合計の 25% にし、版とファイルを残りの半分ずつにする。ループの上からは呼べないので、goroutine から呼ぶ。
res, err := s.ResizePanes(ctx, ext.PaneResizeParams{Panes: []ext.PaneSize{
	{View: tree, Percent: 25},
	{Buffer: version},
	{Buffer: file},
}})
switch {
case server.IsPaneUnsupported(err):
	// 端末多重化ソフトの外、herdr（CLI）、古い herdr app の mod。
case err != nil:
	// 本体が古い（0.45.0 まで）か、ペインを指せない、隣り合っていない、など。
default:
	_ = res.Cells // 動かした後の桁数
}
```

- 本体は境目を動かし終えてから答える。herdr app では mod に頼むので、1 秒ほどかかることがある
- herdr app では、ペインの幅の端数のため、狙いと 1 桁違うペインがあることがある
- 動かした後の幅は、見比べの版を開き直しても残る
- herdr app で mod が古い（この本体より前の配布物の mod）と、対応していない誤りになる。配布物の mod を入れ直す（「herdr app に mod を入れる」）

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
