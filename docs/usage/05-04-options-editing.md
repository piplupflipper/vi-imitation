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
