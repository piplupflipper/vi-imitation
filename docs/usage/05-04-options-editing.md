### ヤンクした範囲の色付け

<!-- help-words: yank yank-lines yank-to-line-end -->

`y` でヤンクした範囲に、決まった時間だけ色を付けられる。
Neovim の `vim.hl.on_yank` に当たり、Vim には無い。
本体の既定は `0` で、色を付けない。
設定ファイルに次のように書くと、ヤンクした範囲に 300 ミリ秒だけ色が付いて消える。
同梱の `config.example.jsonc` もこの値にしている。

```jsonc
{
  "yank": { "highlightMs": 300 },
}
```

実行中は `:option.set yank.highlightMs 300` で変え、`0` にすると付けない。
変えた値は、次のヤンクから使う。
範囲（0 から 10000）の外の値を設定すると、誤りになり、値は変わらない。
負の値は `E487`、10001 以上の値は `E474` のエラーになる。
色の名前は `yank` である（[配色](#配色)）。

- 色を付けるのは `y` のオペレーターでヤンクしたときだけで、`yy`、`Y`、`yiw`、ビジュアルモードの `y` と `Y` を含む。`d`、`c`、`x` で消したテキストには付けない
- マクロの再生と `.` の繰り返しの中のヤンクには付けない（Neovim の `vim.hl.on_yank` の既定と同じ）
- ブラックホールのレジスターへのヤンク（`"_yy`）には付けない（Neovim と同じ）
- 色は、ヤンクした範囲の文字に付ける。行単位のヤンク（`yy`）は行の文字の全体に付き、空の行と行末より右には付かない（Neovim と同じ）
- 時間が過ぎる前でも、そのバッファが変わったら（編集、拡張機能による編集、アンドゥ）消える
- 色は、エディタの全体で 1 つだけである。続けてヤンクすると、別のタブのバッファでのヤンクでも、前のヤンクの色は消えて新しい範囲に付く（Neovim と同じ）
- 検索の一致の色（`search`）と重なったところは、ヤンクした範囲の色を上にする。ビジュアルモードの選択の色（`visual`）は、ヤンクした範囲の色の上にする
- 付けるのはバッファの表示領域だけで、浮かべた窓（ホバーの説明、ファインダーなど）の中には付けない

### 字下げとタブの幅

<!-- help-words: indent.* tab.width indent dedent indent-line dedent-line -->

字下げの文字と幅、タブ文字の表示幅、自動インデントは、バッファごとの設定で決める（Vim の `'expandtab'`、`'shiftwidth'`、`'tabstop'`、`'autoindent'`）。
本体の既定は、Vim と同じである。
タブ文字で字下げし、字下げの幅とタブ文字の幅は 8 で、自動インデントは行わない。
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

実行中は `:set et sw=4 ts=4 ai` のように変える（短い名前も書ける）。
`:option.set indent.width 2` も使える。
設定の範囲がバッファごとなので、カーソルのあるバッファの値だけが変わる。
変えた値は、次の入力と次の描画から使う。

#### 値の決まり方

バッファを開くと、次の順に値を当て、同じ項目には後に当てた値を使う。

1. 本体の既定（上の Vim と同じ値）
2. 設定ファイルの最上位に書いた値（`"indent": { "width": 4 }`）
3. 本体のファイルの種類ごとの既定。`go` と `make` は、タブ文字で、`tab.width` と同じ幅で字下げする（Vim と Neovim の ftplugin と同じ）
4. 設定ファイルの `fileTypeOptions` に、ファイルの種類ごとに書いた値
5. 開いたファイルに当たる `.editorconfig` の値
6. 拡張機能が入れた値。標準の拡張機能では、整形ツールの拡張機能が `biome.json`、`.prettierrc`、`pyproject.toml` などから読んだ値（下の「整形ツール」の「整形ツールの設定からのインデント」）

本体のファイルの種類ごとの既定（3）は、設定ファイルの最上位に書いた値（2）より後に当てる。
このため、最上位で `indent.useSpaces` を `true` にしても、Go のファイルと Makefile はタブ文字で字下げする（Neovim で `init.lua` に `expandtab` を書いたときと同じ）。
Go のファイルもスペースにしたいときは、`"fileTypeOptions": { "go": { "indent": { "useSpaces": true, "width": 4 } } }` と書く。
`fileTypeOptions` に書けるのは、範囲がバッファごとの項目（`filetype` を除く）だけである。
範囲がエディタ全体の項目を書くと、誤りとして知らせる。

`:set sw=2` のように実行中に変えた値は、1 から 6 のどの値よりも優先する。
名前の無いバッファに `:w ファイル` で名前を付けて `.editorconfig` を読み直しても、変えた値は残る。
`:e` でファイルを開き直したときは、`.editorconfig` も読み直して、1 から 6 を当て直す。

`:set filetype=go` のようにファイルの種類を変えると、新しい種類で 1 から 6 を当て直す。
`:w n.go` のように、種類の決まる名前を付けたときも当て直す。
このとき、新しい種類の本体の既定（3）と `fileTypeOptions` の値（4）がある項目（go なら `indent.useSpaces` と `indent.width`）だけは、`:set` で変えた値よりその値を使う。
ほかの項目の `:set` の値は残す（Neovim の ftplugin と同じ）。

同じ項目に複数の拡張機能が値（6）を入れたら、宣言ファイルを先に読んだ拡張機能の値を使う。
値を入れた拡張機能が異常で終わるか止まると、その値は消える。
ファイルの種類が変わった後に拡張機能が新しい種類で送った値（6）は、ファイルの種類ごとの値（3 と 4）と同じく、`:set` で変えた値より優先する。
ただし、種類が変わった後に `:set` で変えた項目は、`:set` の値を使う。

#### `.editorconfig`

<!-- help-words: editorConfig.enabled -->

開いたファイルのディレクトリから親のディレクトリへ `.editorconfig` を探して読む。
探し方は [EditorConfig](https://editorconfig.org/) の仕様と同じで、`root = true` のファイルで止まる。
読む項目は次の 3 つで、Neovim と同じ規則で本体の設定の値にする。

| `.editorconfig` の項目 | 本体の設定の値 |
|---|---|
| `indent_style` | `space` なら `indent.useSpaces` を `true`、`tab` なら `false` にする |
| `indent_size` | `indent.width` にする。`tab` なら `indent.width` を `0` にする |
| `tab_width` | `tab.width` にする |

`indent_style` が `tab` で `indent_size` が無ければ、`indent.width` を `0`（`tab.width` と同じ幅）にする。
`indent_size` が数値で `tab_width` が無ければ、`tab.width` も `indent_size` と同じ値にする。

`end_of_line`、`charset`、`trim_trailing_whitespace`、`insert_final_newline`、`max_line_length` などのほかの項目は読まない。
値が `unset` の項目は、書かなかったものとして扱う。
正しくない値（`indent_size = x`、`tab_width = 0`）の項目は使わず、ログに残す。

`.editorconfig` を読むのは、バッファを開いたとき、`:e` で開き直したとき、名前の無いバッファに `:w ファイル` で名前を付けたときである。
開いた後に `.editorconfig` を書き換えたら、`:e` で開き直すと、新しい値を使う。
読まないようにするには、設定ファイルに `"editorConfig": { "enabled": false }` と書く（Neovim の `vim.g.editorconfig = false`）。

#### 入力と字下げ

`<Tab>` と `<BS>` は、Neovim の既定（`smarttab` がオン）で、`indent.useSpaces` に応じて次の組にしたときと同じに動く。
Vim の `softtabstop` と `smarttab` は別の設定にしていない（[vim-differences.md](vim-differences.md)）。
`:set sts=4` は `E518` になる。

| `indent.useSpaces` | Neovim の組 | `<Tab>` | `<BS>` |
|---|---|---|---|
| `true` | `expandtab shiftwidth=N softtabstop=N` | 次の N の倍数の列までスペースを入れる | 前が空白なら、N の倍数の列まで空白を消す。ただし行頭の字下げの外では、そのインサートでスペースを打った後のスペースを 1 つずつ消す |
| `false` | `noexpandtab shiftwidth=N softtabstop=0` | タブ文字を入れる。ただし行頭の字下げの中で、N と `tab.width` が違うときは、N の倍数の列まで字下げし、タブ文字を使えるだけ使う | 行頭の字下げの中なら、N の倍数の列まで空白を消す。それ以外は 1 文字消す |

N は `indent.width`（`0` なら `tab.width`）である。

ノーマルモードの `>` と `<`、ビジュアルモードの `>` と `<` は、字下げを N の幅だけ増やすか減らし、`indent.useSpaces` に従って字下げを作り直す。

`indent.auto` が `true` なら、次のように前の行の字下げを引き継ぐ。

- インサートモードの `<CR>` は、カーソルより前の字下げを新しい行にも入れ、カーソルより後ろの先頭の空白を消す
- `o` と `O` は、カーソルの行の字下げを開いた行に入れる
- `cc` と `S`（行単位の `c`）は、行の字下げを残す
- 引き継いだ字下げのまま、`<BS>` で減らすほかに何も打たずに `<Esc>` で抜けるか、`<CR>` を打つか、カーソルキーで別の行へ移ると、残った字下げは消える（空の行が残る）。ただし `<BS>` の後にタブ文字 1 つだけが残ったときは消えない（Vim と Neovim と同じ）

端末から貼り付けたテキストのタブ文字と改行には、字下げの設定と自動インデントを当てない。

#### タブ文字の表示

タブ文字は、そのバッファの `tab.width` の幅で描く。
カーソルの列、`j` と `k` の列、長い行を折り返したときの見た目の行の分け方、`gj` と `gk` も、同じ幅で数える。
ポップアップとプレビューの中身は、そのバッファの値で描く。

### アンドゥの履歴とカーソルの位置を残す

<!-- help-words: undo redo -->

設定ファイルで `undo.persist` と `cursor.restore` を `true` にすると、エディタを終えた後も、ファイルのアンドゥの履歴とカーソルの位置が残る。
`undo.persist` は Vim の `'undofile'` に、`cursor.restore` は Vim の `defaults.vim` の「最後の位置へ戻る」に当たる。
点で区切った名前は、入れ子のキーにして書く（[設定の名前の一覧](#設定の名前の一覧)）。
本体の既定は、Vim と同じくどちらも残さない。
同梱の `config.example.jsonc` は、両方を `true` にしている。

置き場は `$XDG_STATE_HOME/vi-imitation/` で、`XDG_STATE_HOME` が空なら `~/.local/state/vi-imitation/` である（Neovim が undo と shada を置く場所と同じ規則）。
ディレクトリは 0700、ファイルは 0600 で作る。

| 置き場の中 | 中身 |
|---|---|
| `undo/%home%u%a.txt` | `/home/u/a.txt` のアンドゥの履歴 |
| `state.json` | ファイルごとの、最後に閉じたときのカーソルの位置と、コマンドラインと検索の入力の履歴 |

アンドゥの履歴のファイルの名前は、ファイルの絶対パスの `/` を `%` に替えたものである（Vim の `undodir` と同じ）。
シンボリックリンクで開いたファイルの名前は、指す先のパスで決める。

`state.json` に残すカーソルの位置は、最大 100 件で、古いものから捨てる。
コマンドラインと検索の入力の履歴（[コマンドラインと検索の入力の履歴](#コマンドラインと検索の入力の履歴)）を残すかは、`commandLine.historyPersist` で決める。
バージョンの違う本体（build し直す前から動いている tmux の window の server など）が `state.json` を交互に書いても、互いの分を消さない。

`undo.persist` が `false` の間は、アンドゥの履歴を書かない。
`cursor.restore` が `false` の間は、カーソルの位置を書かない。
どちらも `false` でも、`commandLine.historyPersist` が `true`（既定）なら入力の履歴を書くので、置き場と `state.json` はできる。

アンドゥの履歴は、ファイルへ保存（`:w`、`:wq`、`:wa`）したときに書き、ファイルを開いたときに読み戻す。
`u` の後に保存したときは、開き直した後に `<C-r>`（`U`）でやり直せる。
実行中は `:set undofile`、`:set noundofile`（`udf` も可）か `:option.set undo.persist true` で切り替える。

保存した後にファイルが外で変わっていたら、履歴を読まずに捨てる。
変わったかは、履歴を書いたときの中身のハッシュと比べて決める。
本体のバージョンが変わって履歴の形式が変わったときも、読まずに捨てる。
変更を取り消しきった後など、履歴の無いバッファを保存すると、古い履歴のファイルを消す（Vim と同じ）。
`:w 別の名前` と、名前の無いバッファと、`:help` のようなファイルでないバッファの履歴は残さない。

カーソルの位置は、ファイルのタブを閉じたとき（`:q`、`:bd`、`:qa`）に残し、次にそのファイルを開いたときにその位置へ置く。
タブを閉じずに終わったとき（端末を閉じた、tmux の window を閉じた、tmux の server を終えた）も、開いていたファイルの位置を残す。
このため、`:q` で閉じずに window を閉じて終えてよい。
動きは Vim の `defaults.vim` と同じで、次のときは残した位置へ置かない。

- 残した行が、今のファイルの行数を超えるとき。カーソルは 1 行目のままになる
- ファイルの種類が `commit` を含むとき（`git commit` のメッセージの `COMMIT_EDITMSG` などは `gitcommit`）と、`xxd`、`gitrebase`、`tutor` のとき
- 定義へ移動のように、位置を指定して開いたとき。指定した位置へ置く

`git-rebase-todo` は、既定の設定ではファイルの種類が決まらないので、残した位置へ置く。
設定の `fileTypes` で `git-rebase-todo` を `gitrebase` にすると、残した位置へ置かない（[ファイルの種類の判定](#ファイルの種類の判定)）。

残した列が行の長さを超えるときは、行の最後の文字へ寄せる。
tmux の window ごとの server が同時に閉じても、互いに残した位置は消えない。

置き場に書けないとき（ディスクがいっぱい、権限が無い）も、保存と閉じることは止めない。
保存のときは、メッセージの行に `"a.txt" を書き込みました（アンドゥの履歴を残せません: ...）` と出す。
