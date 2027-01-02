## 設定ファイル

設定ファイルは `$XDG_CONFIG_HOME/vi-imitation/config.jsonc` に置く。
`XDG_CONFIG_HOME` が空なら `~/.config/vi-imitation/config.jsonc` である。
ファイルは JSONC（コメントと末尾のカンマを許す JSON）で書く。
ファイルが無ければ、すべての項目が既定値になる。
設定を変えたら、本体を起動し直す。

### keymap の書き方

次の例は、`<Space>` で始まるキーを LSP と DAP の操作に割り当て、ACP のエージェントに opencode を使う設定である。
LSP と DAP の操作には既定のキー（[LSP と DAP の既定のキー](#lsp-と-dap-の既定のキー)）があり、この例のキーは既定のキーに足したものである。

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
モードの名前は、`normal`、`visual`、`insert`、`commandLine` である。
この文書の手順で動作を確かめたモードは、`normal` と `insert` である。
`insert` は、2026-11-19 に同梱の `config.example.jsonc` の Emacs 風のキーで確かめた。

右辺には、次のどれかを書く。

- キーの列。`":hover<CR>"` は、`:` でコマンドラインに入り、`hover` を打って `<CR>` で実行する
- 本体の操作（[操作の ID](#操作の-id)）。`{ "action": "hover" }` は、ホバーの操作そのものを割り当てる（FR-126）
- Ex コマンド（[keymap から Ex コマンドを呼ぶ](#keymap-から-ex-コマンドを呼ぶ)）。`{ "command": "search.clearHighlight" }` は、コマンドラインを出さずに `:search.clearHighlight` を実行する（FR-154）

右辺のキーの列は、Vim の `:map` の右辺と同じく、展開先のキーの列である。
展開した列は、もう一度 `keymap` の文字列の項目で展開しない（Vim の `noremap` と同じ）。
ただし、展開した列は、`keymap` で操作を割り当てた後のキーとして解釈する。
例えば、`"x": { "action": "line-end" }` と `"<C-x>": "x"` を書くと、`<C-x>` は行末へ移る。
Vim の `nnoremap <C-x> x` は Vim の既定の `x` を使うので、この点が違う。

`normal` と `visual` の割り当ては、コマンドの最初のキーでだけ使う（Vim の `nnoremap` と `xnoremap` と同じ）。
`d` などのオペレーターの後と、`f` や `g` の後に続くキーには使わない。
回数（`3`）とレジスターの指定（`"a`）の後では使う。
例えば、`"<F2>": "x"` を書いて `3<F2>` と打つと、3 文字を消す。
`normal` の、右辺が `:` で始まる割り当てに回数を付けると、コマンドラインは範囲の付いた形になる。
例えば、`"<F2>": ":rename "` を書いて `3<F2>` と打つと、`:.,.+2rename ` になる。
`:rename` は範囲を取らないので、このまま実行すると `E481` の誤りになる。
`visual` では回数を使わず、コマンドラインはいつも `'<,'>` で始まる。

Ex コマンドの別名（`commandAliases`）の書き方は、[Ex コマンドの別名を足す](#ex-コマンドの別名を足す)にある。

### 設定ファイルの項目

設定ファイルの最上位に書ける項目は、次の表のとおりである。
このほかに、[設定の名前の一覧](#設定の名前の一覧)の項目（`filetype` を除く）を、点で区切った名前を入れ子のキーにして書ける（`"lineNumber": { "show": true }`）。
範囲がバッファごとの項目を書くと、バッファを開くときの初めの値になる（[字下げとタブの幅](#字下げとタブの幅)）。
`filetype` と、次の表にも設定の名前の一覧にも無い項目は、書くと誤りとして知らせて無視する。

| 項目 | 内容 |
|---|---|
| `keymap` | モードごとのキーの割り当て（[keymap の書き方](#keymap-の書き方)、[操作の ID](#操作の-id)、[keymap から Ex コマンドを呼ぶ](#keymap-から-ex-コマンドを呼ぶ)） |
| `leader` | キーの表記の `<Leader>` に当たるキー。既定は `<Space>`（[`<Leader>` と `leader`](#leader-と-leader)） |
| `fixendofline` | 書き出すときに、最後の行の後に改行が無ければ補うか。既定は `true`（Vim の `'fixendofline'` と同じ） |
| `autoread` | 未変更のバッファのファイルが外で変わったときに、問わずに読み直すか。既定は `true`（Vim の `'autoread'` と同じ） |
| `checkIntervalMs` | 開いているバッファのファイルが外で変わっていないかを確かめる間隔のミリ秒。既定は `1000`。`0` は定期的に確かめない |
| `fileTypes` | 拡張子（`.tmpl`）かファイル名（`Justfile`）から、ファイルの種類の名前への対応（[ファイルの種類の判定](#ファイルの種類の判定)） |
| `extensions` | 拡張機能の設定（`settings`）、起動の契機の追加（`activation`）、取得する拡張機能（`install`、[拡張機能の取得](#拡張機能の取得)）、問い合わせの期限（`syncTimeoutMs`、`startSyncTimeoutMs`）、保存の前の処理（整形）の期限（`willSaveTimeoutMs`、既定は `1000`、[整形ツール](#整形ツール)）、メモリの上限（`memoryLimitMb`）、使わない拡張機能（`disabled`、[拡張機能を使わない](#拡張機能を使わない)） |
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

`#!/usr/bin/env -S uv run --script` のように `env` を使う書き方と、`python3.12` のようにバージョンを付けた名前も、この表で判定する。
表に無いインタプリタのファイルは、種類なしになる。
対応表で決まるファイルでは、1 行目を判定に使わない。
例えば、`.py` のファイルは、1 行目が `#!/bin/bash` でも `python` になる。

種類は、1 行目を編集しても、`:w` で保存しても変わらない。
新しく書いたスクリプトの種類を決めるには、保存した後に `:e` で開き直すか、`:set filetype=sh` のように実行する。
名前の無いバッファは、`:w ファイル` で名前を付けたときに、種類が空なら同じ順で決まる。

shebang で種類が決まったファイルでも、拡張子で決まったファイルと同じく、その種類の構文の色、言語サーバー、コメントの形を使う。
その種類に設定した[整形ツール](#整形ツール)も、保存の前に実行する。
ファイラとファインダーの一覧のアイコンは対応表だけで決まるので、拡張子の無いスクリプトは種類の分からないファイルのアイコンになる。

### 操作の ID

<!-- help-words: yank-to-line-end redo yank-line <C-h> -->

`keymap` の右辺に `{ "action": "<ID>" }` と書くと、キーの列に展開せずに、本体の操作をそのキーに割り当てる（FR-126）。
同じモードの同じキーに本体の既定の割り当てがあれば、設定の割り当てを使う。
例えば、`"insert": { "<BS>": { "action": "insert.delete-char" } }` と書くと、`<BS>` はカーソルの文字を消す。

書ける ID は、下の[操作の ID の一覧](#操作の-id-の一覧)にあるものだけである。
拡張機能が宣言したコマンドの ID は書けない。
拡張機能のコマンドは、`command`（[keymap から Ex コマンドを呼ぶ](#keymap-から-ex-コマンドを呼ぶ)）で割り当てる。
オブジェクトに書ける項目は、`action` と、Ex コマンドを書く `command` と `args` だけである。
他の項目を書くと誤りになる。

ノーマルモードの既定の `Y` は、行末までのヤンク（`yank-to-line-end`、`y$` と同じ）である。
既定の `U` は、リドゥ（`redo`、`<C-r>` と同じ）である。
どちらも Vim と違う（要件定義 FR-145、FR-146）。
Vim と同じく `Y` で行をヤンクするには、`"normal": { "Y": { "action": "yank-line" } }` と書く。
ビジュアルモードの `U`（選択を大文字にする）と `Y`（選んだ行をヤンクする）は、Vim と同じである。

ID の名前は変更しない。
名前を変更すると、ID を書いた利用者の設定が使えなくなるためである。
回数、レジスター、マクロ、ドットリピート（`3`、`"a`、`q`、`@`、`.`）には ID が無く、割り当てられない。

割り当てられるモードは、一覧の「モード」の列にあるものである。
`commandLine` には操作を書けない。
`normal` に割り当てたモーションは、オペレーターの後（`d` の後など）に打つキーには使わない（Vim の `nmap` と同じ）。

インサートモードの割り当ての左辺は、1 つのキーにする。
修飾キーの付かない文字、`<Esc>`、`<CR>`、`<Tab>` は左辺に書けない。
これらのキーは、1 文字の入力を速く保つために操作の表を参照せず、文字の入力とモードの切り替えに使う。
`jk` でインサートモードを抜けるようなキーの列は、右辺をキーの列で書く（`"insert": { "jk": "<Esc>" }`）。

同梱の `config.example.jsonc` には、インサートモードの Emacs 風のキー（`<C-a>`、`<C-e>`、`<C-f>`、`<C-b>`、`<C-n>`、`<C-p>`、`<C-d>`、`<C-k>`、`<C-w>`、`<C-u>`）の例がある。
`<C-w>` は、ノーマルモードではウィンドウの操作の前置キーである。
`keymap.insert` の割り当てはインサートモードだけで使うので、ノーマルモードの `<C-w>` の動作は変わらない。
tmux の prefix が既定の `C-b` のままなら、Ctrl-B は tmux が受け取るので、例の `<C-b>`（`insert.left`）は本体に届かない。

Ctrl-H は、端末からも tmux の中でも `^H`（0x08）で届き、本体は `<BS>` として読む。
本体は、Ctrl-H を区別して送る端末の機能を有効にしない。
このため、`<C-h>` に割り当てた操作は実行されず、Ctrl-H は `<BS>` の割り当てのとおりに動作する。
既定では、`insert.delete-prev-char` で前の文字を消す。
`<BS>` を別の操作に割り当てると（`"<BS>": { "action": "insert.delete-char" }`）、Ctrl-H も同じ操作に変わる。

左辺の表記が違っても同じキーになる項目（`<Leader>w` と `<Space>w`）を、キーの列と操作の両方に書くと、キーの列の項目を使い、誤りとして知らせる。
一覧に無い ID、そのモードで使えない操作、書けない左辺も、誤りとして位置と内容を知らせ、その項目だけを使わない。

### 操作の ID の一覧

「操作の ID の表」は、本体の操作の表から作る（`internal/editor` のテスト `TestActionIDDoc` が照合する）。
ID は一意で、1 つの ID は 1 つの操作を指す。
ただし、`0` と `<Home>` のように、複数のキーに同じ操作を割り当てることもある。
`debug.evaluate` と `debug.watch` は、ノーマルモードではカーソルの位置の式を、ビジュアルモードでは選んだ式を対象にするので、表に 2 行ある。
表の「モード」は、`keymap` のどのモードに割り当てられるかである。

#### ID の書き方

操作の ID は、次の規則で書く。

- 本体の操作は、小文字の英単語を `-` でつなぐ（`line-start`、`page-down`）
- LSP と DAP の操作は、Ex コマンドの名前と同じ（`typeDefinition`、`debug.stepOver`）。語のつなぎは `-` ではなく大文字（camelCase）である
- `.` は、前の部分で分類を表す。`peek.`（ポップアップで見る）、`diagnostic.`（診断）、`debug.` と `breakpoint.`（DAP）、`insert.`（インサートモードの操作）、`mouse.`（マウス）、`preview.`（[項目のプレビュー](#項目のプレビュー)のスクロール）、`view.`（[複数の子を見出しの行で切り替える](#複数の子を見出しの行で切り替える)部品）がある
- `preview.` で始まる ID は、ノーマルモードとインサートモードの両方に割り当てられる。ファインダーの入力の行はインサートモード、ファイラの木はノーマルモードのためである
- `insert.` で始まる ID は、インサートモードの操作である。ID `insert`（`.` が無いもの）は、ノーマルモードの `i`（カーソルの前から入力を始める）で、インサートモードの操作ではない
- ノーマルモードの `~`（カーソルの文字を入れ替える）は `toggle-case-char`、オペレーターの `g~` は `toggle-case` である

#### インサートモードの操作

<!-- help-words: insert.* -->

インサートモードの操作（`insert.` で始まるもの）の既定のキーは、一覧の順に `<Left>`、`<Right>`、`<Up>`、`<Down>`、`<Home>`、`<End>`、`<PageUp>`、`<PageDown>`、`<BS>`、`<Del>` である。
`insert.delete-to-line-end`、`insert.delete-prev-word`、`insert.delete-to-line-start` には、既定のキーが無い。
同梱の `config.example.jsonc` は、これらを順に `<C-k>`、`<C-w>`、`<C-u>` に割り当てている。

`insert.delete-to-line-end` を行末の位置で使うと、次の行をつなげる（Emacs の `C-k` に当たる）。

`insert.delete-prev-word` は、ノーマルモードの `db` と同じ単語の区切りで、カーソルの前の空白とその前の単語を消す。
行の先頭で使うと、`<BS>` と同じく前の行とつなげる。
それ以外では、行をまたいで消さない。

`insert.delete-to-line-start` は、カーソルから行の先頭までを、字下げも含めて消す。
行の先頭では何もしない。

`insert.delete-prev-word` と `insert.delete-to-line-start` は、このインサートで入力した文字より前の文字も消す。
Vim の `<C-w>` と `<C-u>` との違いは、[vim-differences.md](vim-differences.md) にある。
インサートモードで消した文字は、`<BS>` と同じく、レジスターにも履歴にも入らない。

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
続けて `y` を打つと、全体をヤンクする。
ビジュアルモードの `y` はカーソルを動かさないので、カーソルは `<Leader>a` を打った位置のままである（[vim-differences.md](vim-differences.md)）。
ヤンクは履歴の先頭に積むので、`clipboard` の設定（既定は `osc52`）のとおりにホストのクリップボードへも送る（[ホストのクリップボードへの送り出し](#ホストのクリップボードへの送り出し)）。
最後の行の改行は選ばないので、`y` で取ったテキストの最後に改行は付かない（Vim の `ggvG$y` と同じ）。

`select-all` の後に打つキーは、普段のビジュアルモードと同じ規則で動作する。

- `d`、`x`、`c` は全体を消す。`c` はその後インサートモードに入る
- `>`、`<` は全体をずらし、選択とカーソルの位置を保つ。選択の両端は、ずらす前の行とバイトの位置に戻る（Vim の `>gv` と同じ）。このため `>` を重ねると、2 回目から字下げ 1 段ごとに最後の行の最後の文字が 1 文字ずつ選択から外れる。字下げはすべての行に入る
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
| `diff-fold-unchanged` | 操作 | `normal` | 見比べで、変更の無い行をまとめて閉じる、開く |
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
中身は拡張機能ごとに違い、それぞれの設定の型の doc コメントにある（[標準の拡張機能](#標準の拡張機能)の各節）。
設定ファイルの他の項目（`fixendofline`、`fileTypes`、`extensions.syncTimeoutMs` など）の一覧は、[設定ファイルの項目](#設定ファイルの項目)にある。
詳しい値の形は、`go doc ./internal/config Config` で読める。

設定に誤りがあると、起動後にコマンドラインの行へ位置と内容を出し、誤りのある項目だけを既定値にする。
誤りが複数あれば、行には最初の 1 件と件数を出す。
行に出た誤りは、次のキーを打つまで、拡張機能の知らせで上書きされない。

`:messages`（`:mes`）を実行すると、すべての誤りと、拡張機能がメッセージの行に出した知らせ（言語サーバーの `window/showMessage`、DAP の止まった理由など）を古い順に読める。
拡張機能の進み具合（[拡張機能の進み具合](#拡張機能の進み具合)）は、画面の右下に出し、`:messages` には残さない。

### 拡張機能を使わない

`extensions.disabled` に拡張機能の ID を並べると、本体はその拡張機能の宣言ファイルを使わない。
その拡張機能は、起動の契機（本体が拡張機能のプロセスを起動する条件）のどれでも起動せず、キー、コマンド、ステータス行の部品も無くなる。
この設定は、本体の起動で起動する拡張機能（起動の契機が `startup` のもの）を止めるときに使う。
契機 `startup` は、[スクリプトの拡張機能](#スクリプトの拡張機能)の宣言ファイルにも書ける。

```jsonc
{
  "extensions": {
    "disabled": ["memusage", "git"],
  },
}
```

利用者の拡張機能のディレクトリと配布物の `extensions/` の両方に同じ ID があれば、どちらも使わない。
どの拡張機能にも無い ID を書くと、起動時に設定の誤りとして知らせる。
止めた拡張機能の部品は、`statusline` や `tabline` に並べたままでよい。
止めた拡張機能のコマンドも、`keymap` の `command` や `commandAliases` に書いたままでよい。
本体は、これらを設定の誤りとして知らせずに無視する。
例えば、`config.example.jsonc` の並びのまま `memusage` を止めてよい。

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

例の `<C-l>` の動作は、`:` で `search.clearHighlight` と打って `<CR>` を押したときと同じである。
違うのは、コマンドラインを出さないことと、打った行として残さないことだけである。
誤りは、`:` で打ったときと同じ文言でメッセージの行に出る。

`command` には、次の名前を書ける。
省略形は書けない。

- 本体の Ex コマンドの正規の名前。点を含む名前で、`option.set`、`option.get`、`option.toggle`、`search.clearHighlight`、`buffer.saveWithoutFormat`、`tab.new`、`tab.send`、`tab.sendall`、`tab.split`、`terminal.popup` がある
- 拡張機能のコマンドの ID（`finder.files`、`acp.prompt`）
- LSP と DAP の操作の名前。[LSP と DAP の既定のキー](#lsp-と-dap-の既定のキー)の表の ID（`hover` など）である

別名（`set`、`nohlsearch`、`commandAliases` で足した別名）は書けない。
別名は、コマンドラインで打つための名前である。
正規の名前の無い Ex コマンド（`:w`、`:q`、`:help` など）も書けない。
これらは、キーの列（`":w<CR>"`）で割り当てる。

`args` は、コマンドラインで名前の後に打つ引数と同じである。
1 つの割り当てが実行するコマンドは、1 つだけである。
このため、`|` で次のコマンドへ続けるコマンド（`option.toggle` など）の `args` に `|` を書くと、設定の誤りになる。
`|` そのものは `\|` と書く。
`|` を値の一部として読む `option.set` と `terminal.popup`、拡張機能のコマンドの `args` には、`|` をそのまま書ける。

割り当てられるモードは `normal`、`visual`、`insert` で、`commandLine` には書けない。
左辺の規則と、同じキーになる項目の扱いは、[操作の ID](#操作の-id) と同じである。
コマンドは、モードを変えずに実行する（Vim の `<Cmd>` の割り当てと同じ）。

- `visual` では、選択を残したまま実行する。書ける名前のコマンドはどれも範囲を取らないので、`:` で打つと入る `'<,'>` は付けない
- `insert` では、インサートモードのまま実行する。入力は区切らないので、`ifoo<C-l>bar<Esc>` の後の `u` は `foobar` を一度に戻し、`.` は `foobar` を入れる
- コマンドが別のタブへ移ったとき（`tab.new`）は、`insert` なら移った先でインサートモードが続き、元のタブはノーマルモードに戻る。`visual` なら元のタブの選択を抜ける（Vim の `<Cmd>tabnew<CR>` と同じ）
- `insert` でファインダーなどのポップアップを開くと、元のタブの入力はそこで終わる。ポップアップで選んだファイルへは、ノーマルモードで移る
- `insert` の割り当ては、`action` と同じく、ファインダーの入力欄の中でも使える
- 外から開かれたファイル（`git commit` などが開く、待つだけの client のファイル）へ移ったときは、入力の途中でも、元のタブと開いたファイルのどちらもノーマルモードになる（Vim の `--remote-wait-silent` と同じ）。打ちかけのオペレーター、回数、コマンドラインなども、本体の既定の `<Esc>` で捨てる。このとき、`keymap` の `<Esc>` の割り当ては使わない
- `.` では繰り返さない（コマンドラインで打った Ex コマンドと同じ）。マクロには打ったキーが入り、再生すると同じコマンドを実行する

次のどれかを書くと、設定の誤りとして知らせ、その割り当てを使わない。

- `action` と `command` の両方を書いたオブジェクト
- `command` の無い `args`
- `command` に書けない名前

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
このときは、左辺の表記を文字コードの順に並べた最初の項目（この例では `<Leader>w`）を使い、残りは使わない。

拡張機能の宣言ファイル（`manifest.json`）の `contributes` の `keys` に書いた `<Leader>` も、同じく置き換わる。

`leader` を変えると、`<Leader>` を書いたキーの割り当てがすべて新しい `leader` で始まる。
設定のどこに `leader` を書いても結果は同じである。
Vim の `mapleader` は、マッピングを定義した時点の値で置き換えるので、この点が違う（[vim-differences.md](vim-differences.md)）。
