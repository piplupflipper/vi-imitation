## 見た目の設定

設定ファイルの `colorscheme`、`colors`、`symbols`、`icons`、`statusline` で、配色、記号、ファイルの種類のアイコン、ステータス行の並びを変えられる（要件定義 FR-91〜FR-93、FR-125、FR-152、基本設計 7.1「見た目の設定」）。

同梱の配色 iceberg を選び、その上に `colors` を重ねる例を、リポジトリの直下と配布物に `config.example.jsonc` として同梱している。
例をそのまま使うときは、`config.example.jsonc` を設定ファイルの場所へコピーする。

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

設定に誤り（表に無い名前、読めない色、使えない記号）があると、本体は起動後にコマンドラインの行へ位置と内容を出し、その項目だけを使わない。

### 配色の選択

`colorscheme` は、配色の名前の文字列である。
選んだ配色は、本体の既定の色を名前ごとに置き換える。
`colors` に書いた名前は、配色の色をさらに置き換える。
`colorscheme` を書かなければ、本体の既定の色（端末の 16 色の番号）に `colors` を重ねる。

配色は、次の順に探す。

1. 設定ファイルと同じディレクトリの `colors/<名前>.jsonc`（`$XDG_CONFIG_HOME/vi-imitation/colors/<名前>.jsonc`）
2. 本体に同梱した配色

`XDG_CONFIG_HOME` が未設定なら、1 のファイルは `~/.config/vi-imitation/colors/<名前>.jsonc` である。
設定ファイルが symlink なら、symlink の先のディレクトリでなく、symlink を置いた側のディレクトリを探す。
同じ名前なら 1 のファイルを使うので、同梱の配色を同じ名前のファイルで置き換えられる。

同梱の配色は `iceberg`（[iceberg.vim](https://github.com/cocopon/iceberg.vim) の暗い背景の色）だけである。
色の値と、値ごとの出典は、`internal/config/colors/iceberg.jsonc` にある。
同梱の iceberg の色は、iceberg.vim の配色そのもの（`colors/iceberg.vim`）から取っている。
ただし、`inlayHint` は iceberg.vim に無い色である。
`markdown.` で始まる名前の色は、`markdown.code.language` と `markdown.strikethrough` を除き、render-markdown.nvim が iceberg.vim の上で描く色から取っている。
`markdown.code.language` は、render-markdown.nvim が言語ごとの色で描くのと違い、文字を iceberg.vim の本文（Normal）の文字の色に、背景を `markdown.code` と同じ色にしている。
`markdown.strikethrough` は、nvim が打ち消し線を引くのと違い、iceberg.vim のコメント（Comment）の文字の色にしている。

`colors/iceberg.vim` に対応するハイライトグループが無い名前の一部は、同梱の iceberg に書いていないので、本体の既定の色になる。
`message.info`、`popup.border`、`statusline.` で始まる部品の色、`sign.executionPoint`、`sign.breakpoint`、`sign.breakpointUnverified` などがこれに当たる。

同梱の iceberg のステータス行は、Vim の iceberg と同じく `StatusLine` の反転（明るい灰色の帯）になる。
`config.example.jsonc` は、iceberg.vim のリポジトリの lightline のテーマの色を `colors` に書き、ステータス行を lightline に近い見た目にしている。
色は 24 ビットの `#rrggbb` で書いてあるので、24 ビットの色を出せる端末で使う。

配色のファイルは、`colors` の値と同じ形（色を付ける対象の名前から属性のオブジェクトへの対応）を最上位に書いた JSONC である。
配色に書かなかった名前は、本体の既定の色（端末の 16 色の番号など）になる。
本体のバージョンが上がって名前（`markdown.` で始まる Markdown の要素の色など）が増えると、その名前を書いていない配色では、そこだけが既定の色になる。
配色の色にそろえるには、[配色](#配色)の表の名前を配色のファイルに足す。

```jsonc
// ~/.config/vi-imitation/colors/mine.jsonc
{
  "keyword": { "fg": "#84a0c6" },
  "statusline": { "fg": "#c6c8d1", "bg": "#0f1117" },
}
```

配色の名前に使える文字は、英数字と `_` と `-` だけである。
見つからない名前と使えない名前は、起動後に `colorscheme` の位置の誤りとして知らせ、配色を使わずに起動する。
配色のファイルの中の誤り（表に無い名前、読めない色）は、配色のファイルの位置で知らせ、その名前だけを使わない。
Vim の `:colorscheme` に当たるコマンドは無いので、配色を変えたら起動し直す。

### 配色

`colors` は、色を付ける対象の名前から、属性のオブジェクトへの対応である。
属性のオブジェクトに書ける項目は、次のとおりである。

| 項目 | 値 |
|---|---|
| `fg`、`bg`、`sp` | 文字の色、背景の色、下線と波線の色。`"#rrggbb"` の 24 ビットの色か、0〜255 の 256 色の番号。書かなければ端末の既定の色 |
| `bold`、`italic`、`underline`、`undercurl`、`reverse` | 太字、斜体、下線、波線、文字と背景の色の入れ替え。真偽値 |

本体は、端末が 24 ビットの色を出せるかを確かめずに色を送る。
24 ビットの色を出せない端末では、256 色の番号で書く。

名前を書くと、その名前の既定の属性をすべて置き換え、既定の属性とは混ぜない。
例えば既定の `statusline` は反転と太字なので、`{ "bg": "#0f1117" }` だけを書くと反転と太字は消える。

ステータス行の部品の色（`statusline.` で始まる名前）だけは、`statusline` の属性の上に重ねる。
部品の色に `fg` か `bg` を書くと、その部品では `statusline` の反転を外す。
既定の `statusline` は反転なので、外さないと部品の文字の色と背景の色が入れ替わって出る。
このため、`statusline` に `bg` を書いていれば、部品の色に `fg` だけを書いても背景は `statusline` の色のままになる。
既定の `statusline`（反転だけで `bg` が無い）のまま部品の色に `fg` だけを書くと、その部品の背景は端末の既定の背景になる。
`statusline` の太字は部品の色で外せないので、部品を太字にしたくないときは `statusline` 自体を書き換える。

構文の色の 13 個の名前は、拡張機能（tree-sitter など）が `decoration/set` の `style` で使う名前と同じで、前に `syntax.` を付けない。
表に無い名前の範囲には色を付けない。
拡張機能は、名前の色の上に、拡張機能が値を決めた色（色コードの文字の範囲に付けるその色など）を重ねることもある。
拡張機能が値を決めた色は `colors` では変えられないので、拡張機能の設定で変える。

色を付ける対象の名前は、次のとおりである。
「今の色を引き継ぐ」と書いた名前は、配色にも `colors` にも書かなければ、引き継ぐ先の名前に設定した色で描く。

| 名前 | 対象 | 既定 |
|---|---|---|
| `comment`、`keyword`、`string`、`number`、`constant`、`function`、`type`、`variable`、`operator`、`punctuation` | 構文の色（基本設計 6.1「tree-sitter」） | 端末の 16 色の一部。`variable` と `punctuation` は色なし |
| `tag`、`attribute` | 構文の色のうち、JSX などのタグの名前と属性の名前（基本設計 6.1「tree-sitter」） | 書かなければ、`tag` は `keyword` の、`attribute` は `type` の今の色を引き継ぐ。同梱の iceberg は `#b4be82` と `#a093c7` |
| `label` | 構文の色のうち、ラベル（C の `goto` の飛び先、Rust のライフタイム、YAML のアンカーなど）の名前（基本設計 6.1「tree-sitter」） | 書かなければ `keyword` の今の色を引き継ぐ（Vim の `Label` と同じ対応）。同梱の iceberg は `#b4be82` |
| `visual` | ビジュアルモードの選択の範囲 | 反転 |
| `statusline` | ステータス行 | 反転と太字 |
| `statuslinenc` | 端末のフォーカスの無いペインのステータス行（[フォーカスの無いペインのステータス行](#フォーカスの無いペインのステータス行)） | 文字の色が端末の 16 色の 8 で、反転（帯が 8 番の灰色になる） |
| `statusline.<部品の ID>` | ステータス行の部品（`statusline.mode`、`statusline.name`、`statusline.modified`、`statusline.readonly`、`statusline.filetype`、`statusline.recording`、`statusline.ruler`、`statusline.position`）。`statusline` の上に重ねる | なし |
| `statusline.mode.normal`、`statusline.mode.insert`、`statusline.mode.visual`、`statusline.mode.commandline` | モードごとのモードの部品。`statusline.mode` の上に重ねる | なし |
| `statusline.ext` | 拡張機能が足した部品。`statusline`（タブの行では `tabline.fill`）の上に重ねる | なし |
| `nontext` | バッファの最終行より後の `~`、長い行を折り返したときの `>`、`@@@`、`<<<` と続きの行の記号（[長い行の折り返し](#長い行の折り返し)）、行末の記号 `whitespace.eol`（[空白の記号](#空白の記号)） | 端末の 16 色の 12 |
| `specialkey` | `^A` や `<80>` の形で出した文字と、空白の記号を描くときにタブ文字の記号が空なら描く `^I` | 端末の 16 色の 12 |
| `whitespace` | 空白の記号（[空白の記号](#空白の記号)）のうち、タブ文字、空白、ノーブレークスペースの記号（Neovim の `Whitespace`） | 端末の 16 色の 12 |
| `fold` | 折りたたんだ行（[折りたたみ](#折りたたみ)）に出す、隠した行の数（`⋯ 23 行`）と、見比べの間の変更の行の数。行の残りの部分は構文の色のまま | 書かなければ `comment` の今の色を引き継ぐ |
| `fold.mark` | 折りたたんだ行の番号の右に出す印（[折りたたみ](#折りたたみ)）。`linenr` と、拡張機能が行番号の列に付けた色の上に重ねる | 書かなければ `fold` の今の色を引き継ぐ |
| `linenr` | 行番号の列（[行番号](#行番号)）。番号の右の空けた 1 列を含む列の全体 | 端末の 16 色の 11（Vim の暗い背景の既定と同じ番号） |
| `search` | 直前の検索のパターンに一致する範囲（[検索の一致の色付け](#検索の一致の色付け)）。構文の色と診断の上、`visual` の下に重ねる | 文字は端末の 16 色の 0、背景は 11（Vim の暗い背景の既定と同じ番号） |
| `incsearch` | `/` と `?` でパターンを打っている間の、今の一致（[打つたびの検索](#打つたびの検索)）。`search` と `yank` の上、`visual` の下に重ねる | 反転（Vim の暗い背景の既定と同じ）。同梱の iceberg では iceberg.vim の `Normal` の文字と背景を入れ替えた色 |
| `yank` | `y` でヤンクした範囲に一時的に付ける色（[ヤンクした範囲の色付け](#ヤンクした範囲の色付け)）。`search` の上、`visual` の下に重ねる | 背景が端末の 16 色の 6（Vim の暗い背景の `MatchParen` の既定と同じ番号）。同梱の iceberg では iceberg.vim の `PmenuSel` の色 |
| `surround.add` | 囲みの操作（`sa`、`sr`）が足した囲みに一時的に付ける色（[囲みを色で示す](#囲みを色で示す)） | 書かなければ `diff.add` の今の色を引き継ぐ |
| `surround.delete` | 囲みの操作（`sd`）が消した囲みを、一時的に残して見せる文字列の色 | 書かなければ `diff.delete` の今の色を引き継ぐ |
| `message.info`、`message.warning`、`message.error` | コマンドラインの行のメッセージ | 順に色なし、黄色、赤の背景 |
| `diagnostic.error`、`diagnostic.warning`、`diagnostic.info`、`diagnostic.hint` | 診断の範囲 | 波線か下線 |
| `popup` | 浮かべる窓（ホバーの説明、`:registers` の一覧、インサートモードの補完の候補の説明の窓とシグネチャの窓）と、コマンドラインの補完の候補の一覧（[コマンドラインの補完](#コマンドラインの補完)） | 灰色の背景 |
| `popup.selected` | `:registers` の一覧と補完の候補の一覧の選んでいる項目 | 水色の背景 |
| `popup.border` | 浮かべる窓の枠線 | なし（書かなければ `popup` の色で描く） |
| `popup.match` | 補完の候補の一覧の項目の、打った語に当たる先頭の文字（Neovim の `PmenuMatch`）と、シグネチャの窓のいま打っている引数。`popup` か `popup.selected` の上に重ねる | 太字 |
| `popup.scrollbar`、`popup.thumb` | 補完の候補の一覧と、候補の説明の窓のスクロールバーの溝とつまみ（Vim の `PmenuSbar` と `PmenuThumb`） | 順に灰色（`popup` と同じ）、明るい灰色の背景 |
| `popup.detail` | インサートモードの補完の候補の一覧の、名前の後ろの補足と補足の欄（blink.cmp の `BlinkCmpLabelDetail` と `BlinkCmpLabelDescription`）。選んでいない項目の `popup` の上に重ねる | 明るい灰色の文字 |
| `commandLine.popup` | コマンドラインを画面の上に出すとき（[コマンドラインを画面の上に出す](#コマンドラインを画面の上に出す)）の、入力の枠の中と、その下の候補の一覧の項目（noice.nvim の `NoiceCmdlinePopup`） | なし（端末の既定の文字と背景の色） |
| `commandLine.popup.border`、`commandLine.popup.border.search` | コマンドラインを画面の上に出すときの枠線と題。順に、コマンドライン（`:`）と、検索（`/`、`?`）のときの色 | 順に端末の 16 色の 12、11。同梱の iceberg では iceberg.vim の `DiagnosticSignInfo` と `DiagnosticSignWarn` の文字の色 |
| `finder.match` | ファジーファインダーの一覧の、入力に一致した文字 | 太字と下線 |
| `preview.line` | 項目のプレビュー（[項目のプレビュー](#項目のプレビュー)）の、項目の指す行（検索の一致した行など）の全体。構文の色をこの上に重ねる | 背景が端末の 16 色の 0。同梱の iceberg では iceberg.vim の `CursorLine` の背景 |
| `progress` | 画面の右下に重ねる拡張機能の進み具合（[拡張機能の進み具合](#拡張機能の進み具合)）の本文と百分率 | なし（端末の既定の文字の色） |
| `progress.title`、`progress.done` | 進み具合の表題と印の、続いている間と終わった後 | 順に端末の 16 色の 11、13 |
| `progress.failed` | 失敗して終わった進み具合の表題と印 | 端末の 16 色の 9（`sign.diagnostic.error` と同じ） |
| `scrollbar` | 右端のスクロールバー（[スクロールバー](#スクロールバー)）のつまみ。つまみのセルの文字と色の上に重ねる | 反転（本体の既定の `visual` と同じ）。同梱の iceberg では iceberg.vim の `Visual` の背景 |
| `scrollbar.diagnostic.error`、`scrollbar.diagnostic.warning`、`scrollbar.diagnostic.info`、`scrollbar.diagnostic.hint` | スクロールバーの診断の印。つまみの上では `scrollbar` の上に重ねる | 印の列の `sign.diagnostic.*` と同じ、端末の 16 色の 9、11、12、8 |
| `scrollbar.search` | スクロールバーの検索の一致の印 | 端末の 16 色の 14。同梱の iceberg では iceberg.vim の `Normal` の文字の色 |
| `scrollbar.<種類>` | 本体の種類（`diagnostic`、`search`）のほかの、スクロールバーの印の種類 | なし |
| `band` | 拡張機能が窓の上端に重ねる帯（[窓の上端の帯](#窓の上端の帯)）の本文の列。帯の行の範囲の色はこの上に重ねる | 書かなければ `popup` の今の色を引き継ぐ |
| `band.linenr` | 帯の行の、印の列と行番号の列 | 書かなければ `linenr` の今の色を引き継ぐ |
| `band.bottom` | 帯の最後の行の全体に重ねる色（nvim-treesitter-context の `TreesitterContextBottom`）。帯と本文の境目に下線を引くときに書く | なし |
| `inlayHint` | LSP のインレイヒント（[インレイヒント](#インレイヒント)）の文字列（Neovim の `LspInlayHint`）。前後の空白には付けない | 書かなければ `nontext` の今の色を引き継ぐ。同梱の iceberg では `#8b80a8` |
| `chunk`、`chunk.error` | カーソルを含むブロックの範囲の罫線（[ブロックの範囲を罫線で示す](#ブロックの範囲を罫線で示す)）と、構文の誤りを含むブロックの罫線（hlchunk.nvim の `HLChunk1` と `HLChunk2`） | 順に `#806d9c`、`#c21f30`（hlchunk.nvim の既定と同じ 24 ビットの色）。同梱の iceberg も書かない |
| `chunk.linenr` | 罫線を出しているブロックの行の行番号の列（hlchunk.nvim の `line_num` の `HLLineNum1`）。`linenr` の上に重ねる | 文字の色 `#806d9c`（hlchunk.nvim の既定と同じ）で、背景は `linenr` のまま。同梱の iceberg も書かない |
| `sign.executionPoint`、`sign.breakpoint`、`sign.breakpointUnverified` | 印の列のデバッガーの印 | 順に黄色、赤、灰色 |
| `sign.diagnostic.error`、`sign.diagnostic.warning`、`sign.diagnostic.info`、`sign.diagnostic.hint` | 印の列の診断の印 | 順に赤、黄色、青、灰色 |
| `tabline`、`tabline.selected`、`tabline.fill` | タブの行の、ほかのタブ、いまのタブ、タブの右の空いた列 | 順に灰色の背景と下線、太字、反転 |
| `view.child`、`view.child.selected` | 切り替えの部品（[複数の子を見出しの行で切り替える](#複数の子を見出しの行で切り替える)）の見出しの行の、ほかの子の名前と、選んでいる子の名前 | 書かなければ、順に `tabline`、`tabline.selected` の今の色を引き継ぐ |
| `diff.add`、`diff.change`、`diff.delete`、`diff.text` | 見比べの、片側にだけある行、内容が違う行、もう片側にだけある行の位置の詰め物、違う行の中の違う文字 | 順に紺、紫、水色の背景（文字は青）、赤の背景と太字（Vim の暗い背景の既定と同じ番号） |
| `markdown.heading1`〜`markdown.heading6` | [Markdown を装飾して見せる](#markdown-を装飾して見せる)ときの、見出しの行の文字と背景（render-markdown.nvim の `RenderMarkdownH1`〜`H6` と `H1Bg`〜`H6Bg`）。見出しのアイコンと、行末から窓の右の端までを塗る空白にも付ける | 端末の 16 色の 13 と太字（Vim の Markdown の見出しの `Title` に近い番号）。同梱の iceberg では `#e2a478` の文字と、レベルごとの背景 |
| `markdown.bullet` | 箇条書きの記号に重ねる `●` など | なし |
| `markdown.checkbox.unchecked`、`markdown.checkbox.checked` | チェックボックスのアイコン | 書かなければ `keyword` の今の色を引き継ぐ（Vim の Markdown の箇条書きの記号の色と同じ対応）。同梱の iceberg は `#b4be82` |
| `markdown.code` | コードブロックの背景（`RenderMarkdownCode`） | なし。同梱の iceberg は背景 `#1e2132` |
| `markdown.code.text` | コードブロックの本文の文字（`@markup.raw.block`）。`markdown.code` の上に重ねる | 端末の 16 色の 9。同梱の iceberg は `#b4be82` |
| `markdown.code.language` | コードブロックの開きの行（```` ```go ````）に重ねる言語の名前と、その後ろの空白 | 端末の 16 色の 9。同梱の iceberg は `#c6c8d1` の文字と背景 `#1e2132` |
| `markdown.code.inline` | インラインのコード（`RenderMarkdownCodeInline`） | 端末の 16 色の 9。同梱の iceberg は `#b4be82` の文字と背景 `#1e2132` |
| `markdown.quote` | 引用の縦線と引用の文字（`RenderMarkdownQuote`） | 書かなければ `comment` の今の色を引き継ぐ（Vim の Markdown の引用と同じ対応）。同梱の iceberg は `#b4be82` |
| `markdown.dash` | 水平線の罫線（`RenderMarkdownDash`） | 端末の 16 色の 12。同梱の iceberg は `#444b71` |
| `markdown.table.head`、`markdown.table.row` | テーブルの見出しの行（区切りの行と上の罫線を含む）と、それ以外の行の罫線 | 順に端末の 16 色の 13 と太字、なし。同梱の iceberg は `markdown.table.head` が `#e2a478` |
| `markdown.bold`、`markdown.italic` | 強調 | 順に太字、斜体 |
| `markdown.strikethrough` | 打ち消し。本体に打ち消し線の飾りが無いので、色で示す | 書かなければ `comment` の今の色を引き継ぐ。同梱の iceberg は `#6b7089` |
| `markdown.link`、`markdown.url` | リンクの文字列とリンクのアイコン、URL | `markdown.link` は端末の 16 色の 12 と下線、`markdown.url` は書かなければ `number` の今の色を引き継ぐ。同梱の iceberg はどちらも `#84a0c6` と下線 |
| `help.heading`、`help.table.head` | 本体がポップアップに合わせて整形した文書の、見出しと、表の見出し。`popup` の上に重ねる | `help.heading` は端末の 16 色の 11 と太字、`help.table.head` は書かなければ `help.heading` の今の色を引き継ぐ。同梱の iceberg は `#e2a478` と太字 |
| `help.code`、`help.code.block` | 整形した文書の、`` ` `` で囲んだ語と、コードブロックの中身 | `help.code` は端末の 16 色の 14、`help.code.block` は書かなければ `help.code` の今の色を引き継ぐ。同梱の iceberg は `#b4be82` |
| `help.link` | 整形した文書のリンクの文字列 | 下線。同梱の iceberg は `#89b8c2` と下線 |
| `help.strong`、`help.emphasis` | 整形した文書の強調 | 順に太字、斜体 |
| `intro.version` | [起動の案内](#起動の案内)のバージョン | `#7a82a5`。同梱の iceberg も書かない |
| `intro.quit`、`intro.help` | 起動の案内の `:q` と `:help` | 順に `#ff508c`、`#46e1f5`。同梱の iceberg も書かない |
| `intro.enter` | 起動の案内の、コマンドの後の `<Enter>` | `#7a82a5`。同梱の iceberg も書かない |
| `intro.label`、`intro.path` | 起動の案内の、設定ファイルの見出しとパス | 順に `#7a82a5`、`#5f96ff`。同梱の iceberg も書かない |

構文の色、ステータス行、検索とヤンクの色の補足は、次のとおりである。

- `tag` と `attribute` が引き継ぐ先は、Vim の HTML の構文の色と同じ対応である。`tag` と `attribute` を書いていない配色では、その配色の `keyword` と `type` の色になる
- `statusline.<部品の ID>` の色は、フォーカスの無いペインのステータス行では重ねない
- `statusline.mode.visual` は、文字単位と行単位の両方のビジュアルモードで使う
- 拡張機能が部品ごとに選んだ色は、`statusline.ext` の上に重ねる
- `search.highlight` が `true` のとき、既定の `incsearch` は、下の `search` の文字と背景を入れ替えた色に見える
- `yank` が `visual` と重なった所で選択の色を上に見せたいときは、`yank` を反転でなく背景の色で書く

コマンドラインと進み具合の色の補足は、次のとおりである。

- `commandLine.popup` の既定は、noice.nvim の既定のリンク先の `Normal` と同じである。候補の一覧の選んでいる項目と、打った語に当たる文字は、`popup.selected` と `popup.match` で描く
- `commandLine.popup.border` は、候補の一覧の枠線にも使う
- `commandLine.popup.border` と `commandLine.popup.border.search` は、noice.nvim の `NoiceCmdlinePopupBorder` と `NoiceCmdlinePopupBorderSearch` に当たる。既定は、noice.nvim の既定のリンク先の `DiagnosticSignInfo` と `DiagnosticSignWarn` に当たる `sign.diagnostic.info` と `sign.diagnostic.warning` と同じ番号である
- `progress.title` と `progress.done` の既定は、fidget.nvim の既定の `WarningMsg` と `Constant` に当たる、本体の `message.warning` と `constant` と同じ番号である

スクロールバーの色の補足は、次のとおりである。

- `scrollbar` に背景の色だけを書くと、つまみの下の文字が残る
- `scrollbar` の既定の反転は、下の文字と背景の色を入れ替えるので、端末の背景が暗くても明るくても読める
- 同梱の iceberg の `scrollbar` は、nvim-scrollview の既定の `ScrollView` のリンク先の色である（暗い背景の配色）
- `scrollbar` が既定の反転なら、つまみの上の診断の印は、印の色の地に記号が出る
- `scrollbar.search` の既定の 14 は、情報の印の 12 と色で見分けられる番号である

`scrollbar.<種類>` には、本体の表に無い種類の名前も書ける。
`scrollbar.` の後に、`scrollbar.marks` に書ける形の名前（空でなく、コンマと空白を含まない）を書く。
拡張機能 API には、スクロールバーに印を足すリクエストが無いので、本体の表に無い種類の色を書いても表示は変わらない。
本体の種類（`diagnostic`、`search`）と同じか似た名前で本体の表に無いものは、書き間違いとして設定の誤りにする。
似た名前は、点までの部分の編集距離が 2 以下の名前である（`scrollbar.diagnostics.error`、`scrollbar.serch` など）。

帯、インレイヒント、Markdown の色の補足は、次のとおりである。

- `band` が引き継ぐ先は、nvim-treesitter-context の既定の `TreesitterContext` が、浮かべた窓の `NormalFloat` へのリンクであるのに合わせている。同梱の iceberg も `band` を書かないので、`popup`（iceberg.vim の `Pmenu`）の色になる
- `band.linenr` が引き継ぐ先は、nvim-treesitter-context の既定の `TreesitterContextLineNumber` が、`LineNr` へのリンクであるのに合わせている。同梱の iceberg も `band.linenr` を書かないので、`linenr`（iceberg.vim の `LineNr`）の色になる
- `inlayHint` が引き継ぐ先は、Neovim の `LspInlayHint` が `NonText` へのリンクであるのに合わせている。同梱の iceberg が別の色を書いているのは、iceberg.vim の `NonText` の色は背景との比が 1.24 で読めないためである
- 同梱の iceberg の `markdown.heading1`〜`markdown.heading6` は、このリポジトリのオーナーの nvim で render-markdown.nvim が描く色と同じである
- `markdown.code` は、コードブロックの各行の本文の範囲と、行末から窓の右の端までと、閉じの行（```` ``` ```` を覆う空白）に付ける。いちばん下に描く色で、上に `markdown.code.text` を重ねる
- `markdown.code` は、見比べの色を隠さないように、見比べの窓では付けない。`markdown.code.text` は、見比べの窓でも、見比べの色の上に重ねて付ける
- `markdown.code` の既定に背景が無いのは、端末の 16 色の番号の背景が、端末によって文字と同じ色になりうるためである
- `markdown.code.text` の既定の 9 は、Vim の Markdown のコードの区切りの `Special` と同じ番号である。Markdown の拡張機能は区切りを隠すので、区切りの色をコードブロックの中身に付ける
- `markdown.code.language` と `markdown.code.inline` は、`markdown.code` に重ねず、その名前の色だけで描く。`markdown.code.language` は背景も持つ。インラインのコードは、コードブロックとは別の要素である

`help.` で始まる名前の色は、`:help` が出す文書の節と語の説明に使う。
`help.heading` は、接頭辞を省いた `:keys` の見出し（[用途ごとの一覧](#用途ごとの一覧)）にも付ける。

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
| `popup.border` | 浮かべる窓と、画面の上に出すコマンドライン（[コマンドラインを画面の上に出す](#コマンドラインを画面の上に出す)）の枠線 | 空（浮かべる窓は枠線なし、画面の上に出すコマンドラインは ASCII の枠線 `+-+|+-+|`） | 空か、表示幅が 1 の文字を 8 つ。並びは左上、上、右上、右、右下、下、左下、左 |
| `commandLine.title.command`、`commandLine.title.searchForward`、`commandLine.title.searchBackward` | 画面の上に出すコマンドラインの枠の題の、コマンドライン（`:`）、前方の検索（`/`）、後方の検索（`?`）。色は `commandLine.popup.border` と `commandLine.popup.border.search` | `Cmdline`、`Search forward`、`Search backward` | 任意の文字列。空なら題を出さない |
| `commandLine.title.input` | 拡張機能が 1 行の入力を聞く問い（[1 行の入力を聞く](#1-行の入力を聞く)）を画面の上の枠に出すときの題。色は `commandLine.popup.border` | `Input` | 同上 |
| `lineWrap.showBreak` | 長い行を折り返したとき（[長い行の折り返し](#長い行の折り返し)）に、続きの見た目の行の頭に付ける記号（Vim の `'showbreak'`）。色は `nontext` | 空（付けない） | 任意の文字列。本文の幅から 2 を引いた列数より広ければ付けない |
| `whitespace.tab` | 空白の記号を描くとき（[空白の記号](#空白の記号)）の、タブ文字の記号（Vim の `'listchars'` の `tab`）。色は `whitespace` | `> ` | 空か、表示幅が 1 の文字を 2 つか 3 つ。空ならタブ文字を `^I` で描く |
| `whitespace.space` | 行頭と行末でない空白の記号（`space`）。色は `whitespace` | 空（描かない） | 空か、表示幅が 1 の文字を 1 つ |
| `whitespace.lead` | 行頭の空白の記号（`lead`）。色は `whitespace` | 空 | 空か、表示幅が 1 の文字を 1 つ。空なら `whitespace.space` を使う |
| `whitespace.trail` | 行末の空白の記号（`trail`）。色は `whitespace` | `-` | 同上 |
| `whitespace.nbsp` | ノーブレークスペース（U+00A0 と U+202F）の記号（`nbsp`）。色は `whitespace` | `+` | 空か、表示幅が 1 の文字を 1 つ |
| `whitespace.eol` | 行末の記号（`eol`）。色は `nontext` | 空（描かない） | 同上 |
| `progress.running`、`progress.done`、`progress.failed` | 画面の右下の進み具合（[拡張機能の進み具合](#拡張機能の進み具合)）の行の右の端に付ける、続いている印、成功して終わった印、失敗して終わった印。色は `progress.title`、`progress.done`、`progress.failed` | `...`、`done`、`failed` | 任意の文字列。空なら付けない |
| `scrollbar.diagnostic.error`、`scrollbar.diagnostic.warning`、`scrollbar.diagnostic.info`、`scrollbar.diagnostic.hint` | 右端のスクロールバー（[スクロールバー](#スクロールバー)）の診断の印。色は同じ名前の色 | `E`、`W`、`I`、`H` | 空か、表示幅が 1 の文字を 1 つ。空ならその印を描かない |
| `scrollbar.search` | スクロールバーの検索の一致の印。色は `scrollbar.search` | `=` | 同上 |
| `scrollbar.<種類>` | 本体の種類のほかの、スクロールバーの印の種類の記号。色は同じ名前の色 | 空（描かない） | 同上 |
| `fold.mark` | 折りたたんだ行の番号の右に出す印（[折りたたみ](#折りたたみ)）。色は `fold.mark` | `▸` | 同上 |

どの記号にも、タブと制御文字は書けない。
印の列は 2 列なので、表示幅が 1 の印は右に空白を置いて描く。

`popup.border` が枠線を変える浮かべる窓は、編集の画面の中に描く窓である。
端末多重化ソフトのポップアップの枠線は端末多重化ソフトが描くので、`popup.border` では変わらない。

`scrollbar.<種類>` の名前の規則は、[配色](#配色)の `scrollbar.<種類>` と同じである。
本体の表に無い種類の名前でも誤りにせず、本体の種類の書き間違いは誤りにする。

既定の記号は、折りたたみの印 `▸` を除いて ASCII にしてある。
罫線（`─`）や `●` のような、Unicode で幅が曖昧と定められた文字は、本体は 1 列と数える（Vim の `'ambiwidth'` の既定の `single` と同じ）。
端末がそれらの文字を 2 列で描く設定だと、列がずれる。
`▸` は、幅が曖昧な文字ではない。

ブロックの範囲の罫線（[ブロックの範囲を罫線で示す](#ブロックの範囲を罫線で示す)）の記号は、この `symbols` ではなく、tree-sitter の拡張機能の設定 `extensions.settings.treesitter.chunk.symbols` に書く。
`symbols` に `chunk.verticalLine` などと書くと、記号の表に無い名前として設定の誤りになる。
罫線の既定の記号（`─`、`│`、`╭`、`╰`）と設定の例の記号（`═`、`║`、`╔`、`╚`、`▶`）も幅が曖昧な文字なので、2 列で描く端末では罫線の列がずれる。

### アイコン

[ファジーファインダー](#ファジーファインダー)と[ファイラ](#ファイラ)の、ファイルとディレクトリの項目の前に、ファイルの種類のアイコンを付ける（nvim の neo-tree と fzf-lua が使う nvim-web-devicons と同じ見た目）。
アイコンは [Nerd Font](https://www.nerdfonts.com/) のグリフなので、端末のフォントに Nerd Font を使っていない環境では、アイコンの位置に四角や `?` が出る。
そのときは、設定ファイルに次のように書いて、アイコンを出さないようにする（同梱の `config.example.jsonc` にも `icons` の項目がある）。

```jsonc
"icons": { "show": false }
```

実行中は、`:option.set icons.show false` でアイコンを消せる。
変えた値は、本体が次に一覧を作り直したとき（開いたとき、ファイラで木を開閉したとき、拡張機能が中身を送り直したとき）から使う。

アイコンは、ファイルの拡張子でなく、本体が対応表で決めたファイルの種類（設定の `fileTypes` で足した種類を含む）ごとに決まる。
1 行目の `#!` は、アイコンの種類の判定に使わない（[ファイルの種類の判定](#ファイルの種類の判定)）。
ほかに、閉じたディレクトリ、開いたディレクトリ、種類の分からないファイルのアイコンがある。
キー、コマンド、レジスター、行の一覧には、アイコンを付けない。

既定の表には、本体が判定できる種類の全部と、`fileTypes` で足すことの多い種類（`html`、`dockerfile` など）がある。
文字と色は、nvim-web-devicons（ディレクトリは neo-tree.nvim）から取っている。
値と出典は `internal/ui/icons_default.go` にある。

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
書いた名前は既定のアイコンを置き換え、既定の文字と色を混ぜない。
このため、色だけを変えるときも `text` を書く。
`text` の無いアイコンは、誤りとして使わない。

`text` は 1 つの文字（後に続く結合文字を含む）で、表示幅が 1 か 2 のものにする。
幅 2 のアイコンを書くと、どの行のアイコンも 2 列の幅にそろえて置く。

`text` は文字そのものでも、JSON の `\u` の書き方でも書ける。
上の例の `text` は、どの端末でも読めるように ASCII にしてある。
`\u` の後の 16 進は 4 桁なので、U+FFFF より大きいグリフ（Nerd Font の `md-` の多く）は、サロゲートの組か文字そのものを書く。
例えば U+F0868 は、`\u` の後に `db82` を書いたものと、`\u` の後に `dc68` を書いたものを並べる。
`\u` の後に 5 桁の `f0868` を書くと、U+F086 と `8` の 2 文字になり、誤りとして使わない。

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
名前を `<` だけにしても収まらなければ、名前を出さずに印を残す。
それでも収まらなければ、左の部品を右の端で切る。

### 拡張機能の部品

拡張機能は、宣言ファイルの `contributes.statusline` で部品を足せる（基本設計 7.1「見た目の設定」）。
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

並べた部品の拡張機能は、宣言ファイルの起動の契機（拡張機能を起動する条件）を待たずに、本体の起動時（最初の画面を描いた後）に起動する。
標準の拡張機能の部品は、メモリの使用量の `memusage.rss`（[メモリの使用量](#メモリの使用量)）である。
`.` を含む ID を、どの拡張機能も足していなければ、起動時に設定の誤りとして知らせて出さない。

部品の中身は拡張機能が送る。
中身はバッファに依らず、どのバッファのステータス行にも同じものを出す。
中身が届くまでと、拡張機能が中身を空にした間は、その部品を出さない。
拡張機能が異常で終わるか止まると、その拡張機能の部品は消え、再起動した拡張機能が送り直すまで出ない。
`:ext sync` で部品の拡張機能を入れ替えたときも、起動し直して部品を送り直させる。

幅が足りなければ、本体の部品（モード、名前の末尾の 20 列、位置など）より先に、拡張機能の部品を幅の広いものから切り詰める。
切り詰めた部品は、末尾を `>` にする。
それでも足りなければ、その部品を出さない。
1 つの部品の中身は 256 文字までで、超えた分は捨てる。

### フォーカスの無いペインのステータス行

本体は、端末にフォーカスの通知を求める。
端末がフォーカスを失ったと知らせたペインでは、ステータス行を `statuslinenc` の色（[配色](#配色)）で描き、モードの名前（`NORMAL`、`INSERT` など）を出さない。
名前、未保存の印、カーソルの位置などのほかの部品は出すが、部品ごとの色（`statusline.` で始まる名前と、拡張機能の部品の色）は付けず、行全体を `statuslinenc` の色にする。
フォーカスが戻ると、`statusline` の色とモードの名前に戻る。

デバッグの情報のペインやファイラのペインのように、拡張機能が分割したペインに開いた部品も、同じく描き分ける。
tmux の `focus-events` が `on` なら、デバッグの情報のペインのようにフォーカスを移さずに開いたペインは、開いたときからフォーカスの無い描き方になる。
tmux は、そのペインに入るまで通知を送らないためである。

```text
フォーカスのあるペイン:  NORMAL  /work/main.go [+]                    12,5  Top
フォーカスの無いペイン:  /work/main.go [+]                            12,5  Top
```

通知を 1 回も受けていないペイン（通知を送らない端末の中、tmux の `focus-events` が `off`）は、いつもフォーカスのあるペインとして描く。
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
最後にキーを打った client で決める表示（[スクロールバー](#スクロールバー)の `scrollbar.currentOnly`）は、フォーカスの通知では変わらない。

`:!` で端末を外部のコマンドへ渡している間は通知を止め、コマンドへ届けない。
`:!` の間にペインを移ったときは、本体の画面は戻った後も、次にペインを移るまで前の状態のまま描く。
tmux 3.4 は、通知を求め直したときに今のフォーカスを知らせないためである。

herdr と herdr app の中で通知が届くかは確かめていない。
本体の client が `kill -9` で止まると、通知を止める列を出せないので、そのペインのシェルで `printf '\e[?1004l'` か `reset` を実行して戻す。

### タブの行

タブの行は、既定ではタブが 1 つでも出る（[タブとジャンプ](#タブとジャンプ)）。
タブが 2 つ以上のときだけ出すには、`tabline` の `show` を `"multiple"` にする（既定は `"always"`）。

```jsonc
{ "tabline": { "show": "multiple" } }
```

タブの行も、`statusline` と同じく `left` と `right` で部品を並べられる。
タブの見出しの並びは部品 `tabs` で、他の部品を描いた残りの幅を使う。
`left` も `right` も書かなければ、`tabs` だけを左に置く（`{ "left": ["tabs"], "right": [] }`）。
どちらかを書くと、省いた側には何も出さない。
`tabs` を並べなければ、タブの見出しは出ない。

`tabs` の他に、ステータス行の本体の部品（`mode`、`name` など）と拡張機能の部品を並べられる。
本体の部品には、いまのバッファのものを出す。
部品の色は `tabline.fill` の上に重ねる。

```jsonc
{ "tabline": { "show": "always", "left": ["tabs"], "right": ["memusage.rss"] } }
```

`tabs` は 2 回並べても、左、右の順で最初の 1 つだけを出す。
`tabs` をステータス行に並べると、未知の部品として設定の誤りにする。
