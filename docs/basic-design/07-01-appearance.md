[基本設計](../basic-design.md) / 7. 設定

### 7.1 見た目の設定

見た目を変えるインターフェイスは、配色、ステータス行とタブ行の並び、記号の 3 つにする（FR-91〜FR-93、要件定義 6「決定事項」）。
拡張機能が画面に自由に描ける API は作らない。
拡張機能は、色の名前、ステータス行の部品、ポップアップとペインの部品などを、本体に渡して描かせる。

配色は、色を付ける対象の名前と色の対応である（FR-91）。
名前は、`diagnostic.error`、`statusline`、`tabline`、`tabline.selected`、`popup.border`、`diff.add` のように点で区切って付ける。
`sign.breakpoint` などの印の色の名前（基本設計 6.7「表示のデータ」）と、`keyword` などの構文の色の名前（基本設計 6.1「tree-sitter」）も、この名前に含む。
名前の一覧は、`docs/usage.md` の「見た目の設定」と、`internal/ui` の `StyleNames` にある。

既定の対応は本体が持つ。
設定の `colorscheme` で選んだ配色（FR-125）と、設定の `colors` は、この順に、既定の対応を名前ごとに上書きする。
上書きは名前ごとの置き換えで、既定の属性と混ぜない（`internal/ui` の `Theme.WithColors`）。
本体の表に無い名前は、設定の誤りとして知らせて使わない。

色は、文字の色、背景の色、属性の組で書く（#204）。
色の値は、24 ビットの `#rrggbb` か、0〜255 の 256 色の番号で書く。
番号でも書けるようにしたのは、本体の既定の色が端末の 16 色の番号だからである。
属性は、`bold`、`italic`、`underline`、`undercurl`、`reverse` と、下線の色 `sp` である。

ステータス行の部品の色（`statusline.<部品の ID>`、モードごとの `statusline.mode.<モード>`）は、`statusline` の色の上に重ねる。
部品の色が文字か背景の色を持てば、`statusline` の反転を外す。
外さないと、既定の `statusline` の反転で、部品の色の文字と背景が入れ替わる。

ポップアップの部品（基本設計 1.4「ポップアップとペインの表示の部品」）が要る色の名前は、本体の名前に足す。
ファインダーの一致した文字、ファイラのディレクトリ、フォーカスを入れた窓の枠線などの色が、これに当たる。
拡張機能は、本体の表に無い独自の名前を使えないためである。

次の表は、対象と由来の説明が要る色の名前である。
「対応するグループ」の「—」は、対応を決めていないことを表す。

| 色の名前 | 色を付ける対象 | 対応するグループ | 出典 |
|---|---|---|---|
| `tabline` | タブの行の、ほかのタブ | Vim の `TabLine` | #215 |
| `tabline.selected` | タブの行の、いまのタブ | Vim の `TabLineSel` | #215 |
| `tabline.fill` | タブの右の空いた列 | Vim の `TabLineFill` | #215 |
| `diff.add` | 見比べの、片側にだけある行 | Vim の `DiffAdd` | #228 |
| `diff.change` | 見比べの、内容が違う行 | Vim の `DiffChange` | #228 |
| `diff.delete` | 見比べの、詰め物の行 | Vim の `DiffDelete` | #228 |
| `diff.text` | 見比べの、違う行の中の違う文字 | Vim の `DiffText` | #228 |
| `linenr` | 行番号の列（基本設計 6.7「行番号の列」） | Vim の `LineNr` | #268 |
| `search` | 検索の一致（基本設計 6.7「検索の一致の色付け」） | Vim の `Search` | #275 |
| `incsearch` | 打つたびの検索の、今の一致（基本設計 6.7「打つたびの検索」） | Vim と Neovim の `IncSearch` | #296 |
| `yank` | ヤンクした範囲の一時的な色（基本設計 6.7「一時的な色付け」） | Vim には無し。Neovim 0.12.5 の `vim.hl.on_yank` の既定は `IncSearch` | #283 |
| `whitespace` | 行末を除く空白の記号（基本設計 6.7「空白の記号」） | Neovim 0.12.5 の `Whitespace` | #328 |
| `preview.line` | 項目のプレビューの、項目の指す行（基本設計 1.4「項目のプレビュー」） | fzf-lua の `FzfLuaCursorLine` | #288 |
| `progress` | 進み具合の本文と百分率（基本設計 6.7「進み具合の表示」） | 無し | #340 |
| `progress.title` | 続いている進み具合の表題と印 | fidget.nvim の既定は `WarningMsg` | #340 |
| `progress.done` | 終わった進み具合の表題と印 | fidget.nvim の既定は `Constant` | #340 |
| `progress.failed` | 失敗して終わった進み具合の表題と印 | 無し | #340 |
| `scrollbar` | スクロールバーのつまみ（基本設計 6.7「スクロールバー」） | nvim-scrollview の `ScrollView` | #348 |
| `scrollbar.diagnostic.error`、`scrollbar.diagnostic.warning`、`scrollbar.diagnostic.info`、`scrollbar.diagnostic.hint` | スクロールバーの診断の印 | nvim-scrollview の `ScrollViewDiagnosticsError` など | #348 |
| `scrollbar.search` | スクロールバーの検索の一致の印 | nvim-scrollview の `ScrollViewSearch` | #348 |
| `popup.match` | コマンドラインの補完の候補の、打った語に当たる文字 | Neovim 0.12.5 の `PmenuMatch` | #350 |
| `popup.scrollbar`、`popup.thumb` | 補完の一覧のスクロールバーの溝とつまみ | Vim の `PmenuSbar` と `PmenuThumb` | #350 |
| `commandLine.popup` | 画面の上のポップアップの、枠の中と一覧の項目 | noice.nvim の `NoiceCmdlinePopup` | #359 |
| `commandLine.popup.border` | コマンドラインの枠と一覧の枠の、枠線と題 | noice.nvim の `NoiceCmdlinePopupBorder` | #359 |
| `commandLine.popup.border.search` | 検索の枠の、枠線と題 | noice.nvim の `NoiceCmdlinePopupBorderSearch` | #359 |
| `inlayHint` | LSP のインレイヒントの文字列（FR-258、基本設計 6.3「インレイヒント」） | Neovim の `LspInlayHint` | #387 |
| `fold` | 折りたたんだ行に出す、隠した行の数（FR-465、基本設計 6.7「折りたたみ」） | Vim の `Folded`。行の残りの部分には付けない点が違う | #763 |
| `fold.mark` | 閉じた行の、行番号の列に出す印（FR-466） | — | #765 |
| `tag`、`attribute` | マークアップのタグの名前と、タグの属性の名前（FR-331） | Vim 9.1 の `htmlTagName` と `htmlArg` | #457 |
| `label` | ラベルの名前（FR-404） | Vim 9.1 の `Label` | #626 |
| `markdown.` で始まる 22 個 | Markdown の要素（FR-384、基本設計 6.13「markdown の描画」） | 後の段落 | #548 |
| `surround.add`、`surround.delete` | 囲みの操作が足した囲みと消した囲み（FR-489、基本設計 4.8「足した囲みと消した囲みの色付け」） | vim-sandwich の `OperatorSandwichAdd` と `OperatorSandwichDelete` | #818 |
| `help.` で始まる 7 個 | 本体が整形した Markdown の文書（FR-458、基本設計 7.2「Markdown の整形」） | — | #756 |
| `intro.version` | 起動の案内のバージョン（FR-205、基本設計 7.2「起動の案内」） | — | #1300 |
| `intro.quit`、`intro.help` | 起動の案内の `:q` と `:help` | — | #1300 |
| `intro.enter` | 起動の案内の `<Enter>` | — | #1300 |
| `intro.label`、`intro.path` | 起動の案内の、設定ファイルの見出しとパス | — | #1300 |

本体には、配色の iceberg を同梱している。
同梱の iceberg の色は、特に断らない限り、iceberg.vim（コミット 23835d5ed696436f716cbfdb56a93a7850fe3b18）の dark の側の、対応するグループの色と同じである。
Vim 9.1 の既定の色は、特に断らない限り、2026-11-20 に `TERM=xterm-256color`、`background=dark` で起動して `:highlight` で確かめた。

`diff.add`、`diff.change`、`diff.delete`、`diff.text` の既定は、Vim 9.1 の暗い背景の既定と同じ番号である（2026-11-19 に確認）。

`linenr` の既定は、端末の 16 色の 11 である。
Vim 9.1 の `:highlight LineNr` は、`ctermfg=11` を出す。
同梱の iceberg では、文字が `#444b71`、背景が `#1e2132` である。

`search` の既定は、文字が端末の 16 色の 0、背景が 11 である。
Vim 9.1 の `:highlight Search` は、`ctermfg=0 ctermbg=11` を出す。
同梱の iceberg では、文字が `#392313`、背景が `#e4aa80` である。

`incsearch` の名前は、`linenr` と `search` と同じく、Vim のグループの名前を小文字にしたものである。
既定は反転である。
Vim 9.1 の `:highlight IncSearch` は、`cterm=reverse` を出す。
本体は、下の色を残して反転を足す（`ui.Attr.Over`）。
このため、`search.highlight` が真のときの既定の見た目は、`search` の文字と背景を入れ替えた色になる。
Vim 9.1 は、今の一致に `Search` を重ねず、端末の既定の色を入れ替える。

同梱の iceberg の `incsearch` は、文字が `#161821`、背景が `#c6c8d1` である。
iceberg.vim の `IncSearch` は `gui=reverse` だけなので、`Normal` の色（文字 `#c6c8d1`、背景 `#161821`）を入れ替えた色を書いた。
反転だけを書くと、本体の重ね方では `search` の色を入れ替えた色になる。
nvim 0.12.5 で iceberg を読むと、今の一致は `Normal` を入れ替えた色になる（2026-11-20 に tmux で確認）。

`yank` には、反転だけの `IncSearch` と違い、背景の色を持つ色を使う。
`IncSearch` は、Vim 9.1 の暗い背景の既定（`cterm=reverse`）でも iceberg.vim の dark の側でも、反転だけである。
反転だけの色では、選択と重なったところに反転が残り、選択の色が上に出ない（基本設計 6.7「一時的な色付け」の重ねる順）。
既定は、背景が端末の 16 色の 6 である。
番号は、暗い背景の Vim 9.1 で `:highlight MatchParen` が出す既定（`ctermbg=6`）と同じにした。
既定の選択（反転）と重なったところでは、この色が文字の色になるので、選択だけのところとも、ヤンクの色だけのところとも違う見た目になる。
同梱の iceberg では、iceberg.vim の `PmenuSel` の色（文字 `#eff0f4`、背景 `#5b6389`）を使う。
この色は、`visual`（背景 `#272c42`）と `search`（背景 `#e4aa80`）と見分けられる。
選択と重なったところでは、選択の背景の上に明るい文字が出る。

`whitespace` は、空白の記号のうち、行末を除く記号の色である。
行末の記号には、Neovim と同じく `nontext` を使う。
Vim 9.1 は空白の記号に `SpecialKey` を使うが、`^A` などの表記と分けて色を付けられるように、Neovim に合わせて名前を分けた。
既定は、`nontext` と同じ、端末の 16 色の 12 である。
Neovim の既定でも、`Whitespace` は `NonText` へのリンクである。
同梱の iceberg では、文字が `#242940` で、`NonText` と同じである。

`preview.line` は、項目の指す行（grep の一致した行など）の全体に付け、構文の色をその上に重ねる。
既定は、背景が端末の 16 色の 0 である。
窓の色（`popup` の背景の 8）の上で見分けられ、構文の色（文字の色）を消さない色として選んだ。
同梱の iceberg では、iceberg.vim の `CursorLine` の背景 `#1e2132` を使い、文字の色を持たずに構文の色を残す。
iceberg.vim に専用のグループは無く、fzf-lua の `FzfLuaCursorLine` が既定で `CursorLine` にリンクする（fzf-lua の `lua/fzf-lua/init.lua`）ためである。

進み具合の色の既定は、fidget.nvim の既定に合わせた。
fidget.nvim は、表題を、続いている間は `WarningMsg`、終わったら `Constant` で描き、本文にはグループを付けない（2026-11-21 に、コミット 9e0201673e08e997e7cf52afca5565c70bd117f3 の `lua/fidget/progress/display.lua` で確認）。
`progress` の既定は、色なしである。
`progress.title` の既定は、本体の既定の `message.warning` と同じ、端末の 16 色の 11 である。
`progress.done` の既定は、本体の既定の `constant` と同じ、端末の 16 色の 13 である。
同梱の iceberg では、`WarningMsg` と `Constant` の文字の色を使う。
進み具合は本文の上に重ねるので、`WarningMsg` の背景の色は使わない。

`progress.failed` は、本体が独自に決めた名前で、当たるものは fidget.nvim に無い。
既定は、印の列に出す誤りの印（`sign.diagnostic.error`）と同じ、端末の 16 色の 9 である。
同梱の iceberg では、`ErrorMsg` の文字の色を使う。
`WarningMsg` と同じ `#e27878` なので、続いているものとは印で見分ける。

`scrollbar` の既定は、本体の既定の `visual` と同じ、反転だけである。
nvim-scrollview の既定のリンク先は、`ScrollView` が `Visual`、診断の印が印の列の `DiagnosticSign*`、検索の一致の印が `NonText` である（2026-11-21 に、コミット ce007c654e6af5f9dc5a8c92ea300e623fface1a の `doc/scrollview.txt` で確認）。
反転は、下の文字を残したまま、端末の文字の色と背景の色を入れ替える。
このため、端末の背景が暗くても明るくても読め、背景の明暗を前提にしない。

つまみの上の印は、反転によって、地が印の色、記号が端末の背景の色になる。
印と端末の背景の色の比は、つまみの外の印とも、印の列の印とも同じである。
このため、診断の印の既定は、`sign.diagnostic.*` と同じ番号にした。
検索の一致の印の既定は 14 である。
`nontext` と同じ 12 では、情報の診断の印と同じ色になるので、診断の印と重ならない番号を選んだ。

つまみの背景の色を固定すると、端末によって読めなくなる。
16 色の 8 番（xterm の既定の色で `#7f7f7f`）は、9 番（`#ff0000`）との比が 1.00 で、つまみの上の誤りの印が見えない。
256 色の 236 番（`#303030`）は、明るい背景の端末（文字が黒）で、つまみの上に残る黒の文字との比が 1.59 になる。
どちらも WCAG の相対輝度で計算した。
16 色の実際の色は端末の設定で変わるので、比は xterm の既定の色での値である。

つまみの主張を抑えたいときは、配色か設定の `colors` の `scrollbar` に、端末の背景に合わせた背景の色を書く。
反転のつまみは、透かしのように主張を抑えた見た目にはならない。
同梱の iceberg は、暗い背景を前提にした `Visual` の背景を使う。
既定の選択の色（`visual`）も反転なので、選択の上のセルに反転を重ねても見た目は変わらず、選択の上のつまみは見分けられない。

同梱の iceberg のスクロールバーの色は、nvim-scrollview のリンク先のグループの、iceberg.vim の色である。
印はつまみの上に重ねるので、文字の色だけを使う。
ただし、検索の一致の印は、`Normal` の文字の色（`#c6c8d1`）にした。
リンク先の `NonText`（`#242940`）は、つまみ（`#272c42`）との比が 1.04、`Normal` の背景（`#161821`）との比が 1.24 で見えない。
`#c6c8d1` の比は、順に 8.25 と 10.60 である。

スクロールバーの印の種類の色と記号には、本体の表に無い名前も書ける。
書ける名前は、`scrollbar.` の後に、設定の `scrollbar.marks` に書ける形の名前（空でなく、コンマと空白を含まない）が続くものである。
判定は `ui.IsScrollbarMarkName` にあり、`ui.IsStyleName` と `ui.CheckSymbol` が呼ぶ。
拡張機能が足す種類の名前を、拡張機能が起動する前の設定に書けるようにするためである。
`scrollbar.marks` が本体に無い種類の名前を読み飛ばすのも、同じ理由である。
記号を書かなかった拡張機能の種類は、既定の記号が無い（空）ので描かない。

本体の種類の書き間違いは、「未知の色の名前」「未知の記号の名前」の設定の誤りにする。
書き間違いとみなすのは、`scrollbar.` の後の最初の点までの部分が、本体の種類（`diagnostic` と `search`）と同じか、編集距離が 2 以下で、本体の表に無い名前である。
`scrollbar.diagnostics.error`、`scrollbar.diagnostic.err`、`scrollbar.serch` が、これに当たる。
拡張機能の種類の名前は、本体の種類の名前と似ないもの（`git`、`todo`、`mark`）にする。
これらと `search` の編集距離は、4 以上である。

スクロールバーに出る印の種類は、`internal/editor` の `scrollbarKinds` にある `diagnostic` と `search` である。
拡張機能が種類を足すリクエストと通知は、拡張機能 API に無い。
拡張機能が行に印を付けるときは、印の列に出す `sign/set` を使う。
拡張機能が起動した後に、どの種類にも使われていない名前を知らせるかどうかは、種類を足す API を作るときに決める。

コマンドラインの補完の候補の一覧（基本設計 7.4「一覧の描き方」）では、`popup.match` を `popup` か `popup.selected` の上に重ねる。
項目と選んでいる項目は、`:registers` の一覧と同じ `popup` と `popup.selected` で描く。
これらは、Vim の `Pmenu` と `PmenuSel` に当たる。
既定の色は、基本設計 7.4「一覧の描き方」にある。
同梱の iceberg では、`popup.scrollbar` と `popup.thumb` に、iceberg.vim の `PmenuSbar` と `PmenuThumb` の背景の色を使う。
iceberg.vim に `PmenuMatch` は無いので、`popup.match` は本体の既定（太字）のままにした。

画面の上のポップアップのコマンドライン（基本設計 7.4「画面の上のポップアップ」）の色の既定は、noice.nvim の既定のリンク先に当たる色である。
noice.nvim（コミット 7bfd942445fb63089b59f97ca487d605e715f155）の `lua/noice/config/highlights.lua` の既定のリンク先は、順に `Normal`、`DiagnosticSignInfo`、`DiagnosticSignWarn` である。
`commandLine.popup` は、`progress` と同じく既定の対応に置かず、端末の既定の色で描く。
`commandLine.popup.border` は `sign.diagnostic.info` と、`commandLine.popup.border.search` は `sign.diagnostic.warning` と同じ番号にした。
同梱の iceberg では、iceberg.vim の `DiagnosticSignInfo` と `DiagnosticSignWarn` の文字の色を使う。
名前を `popup.` の下に置かないのは、浮かべる窓の色（`popup`）と別に選べるようにするためである。

`inlayHint`、`fold`、`fold.mark`、`tag`、`attribute`、`label`、`surround.add`、`surround.delete`、`markdown.` と `help.` の一部は、既定の対応に置かず、書いていなければ別の名前の今の色を引き継ぐ。
引き継ぐ先は `internal/ui` の `styleLinks` にあり、`Theme.attr` が、表にある名前まで続けてたどる。
次の表は、この節の名前の引き継ぐ先である。

| 色の名前 | 引き継ぐ先 | 由来 |
|---|---|---|
| `inlayHint` | `nontext` | Neovim 0.12.5 の `LspInlayHint` は `NonText` へのリンク |
| `fold` | `comment` | #763 |
| `fold.mark` | `fold`。`fold` も書いていなければ `comment` | #765 |
| `tag` | `keyword` | Vim 9.1 の `syntax/html.vim` の `htmlTagName` は `htmlStatement` を経て `Statement` へのリンク |
| `attribute` | `type` | Vim 9.1 の `syntax/html.vim` の `htmlArg` は `Type` へのリンク |
| `label` | `keyword` | Vim 9.1 の `Label` は `Statement` へのリンク |
| `surround.add` | `diff.add` | vim-sandwich の既定のリンク先は `DiffAdd` |
| `surround.delete` | `diff.delete` | vim-sandwich の既定のリンク先は `DiffDelete` |
| `markdown.quote`、`markdown.strikethrough` | `comment` | 後の段落 |
| `markdown.url` | `number` | 後の段落 |
| `markdown.checkbox.unchecked`、`markdown.checkbox.checked` | `keyword` | 後の段落 |
| `help.code.block` | `help.code` | #756 |
| `help.table.head` | `help.heading` | #756 |

`LspInlayHint` のリンクは、2026-11-22 に `nvim --clean` の `:hi LspInlayHint` で確かめた。
`Label` のリンクは、2026-12-14 に `vim -Nu NONE` の `:hi Label` で確かめた。
窓の上端の帯の `band` も、同じ仕組みで別の名前の色を引き継ぐ。

`tag`、`attribute`、`label` を既定の対応に置かないのは、これらの名前を持たない利用者の配色のためである。
既定の対応に固定の番号を置くと、その配色の中で、これらの名前だけが端末の 16 色になる。

`inlayHint` の色は、`kind`（型と引数）によらず 1 つである（基本設計 6.3「インレイヒント」）。
同梱の iceberg では、`inlayHint` を `#8b80a8` にした。
オーナーの nvim の設定が、`LspInlayHint` に使っている色である。
iceberg.vim の `NonText`（`#242940`）は、`Normal` の背景（`#161821`）とのコントラスト比が 1.24 で読めない。
`#8b80a8` の比は 4.85 である（WCAG の相対輝度で計算）。

`fold` は、折りたたんだ行に出す `⋯ 23 行` の形の文字列の色である。
`fold`、`surround.add`、`surround.delete` は、同梱の iceberg にも置かない。

構文の色の名前 `tag`、`attribute`、`label` の対象は、基本設計 6.1「tree-sitter」の `style` の表にある。
`label` は、拡張機能 API 0.39.0 から使える。
同梱の iceberg の `tag` と `attribute` は、オーナーの nvim で `.tsx` の JSX のタグの名前と属性の名前に出る `#b4be82` と `#a093c7` である。
同梱の iceberg の `label` は、オーナーの nvim の `@label` の色（`Special` の `#b4be82`）である。

`markdown.` で始まる名前は、markdown の描画の拡張機能（基本設計 6.13「markdown の描画」）が Markdown の要素に付ける色である（拡張機能 API 0.33.0）。
名前は、`markdown.` と要素の名前をつないだ次の 22 個である。

- 見出し: `markdown.heading1`〜`markdown.heading6`
- 箇条書きとチェックボックス: `markdown.bullet`、`markdown.checkbox.unchecked`、`markdown.checkbox.checked`
- コード: `markdown.code`、`markdown.code.text`、`markdown.code.language`、`markdown.code.inline`
- 引用と水平線: `markdown.quote`、`markdown.dash`
- テーブル: `markdown.table.head`、`markdown.table.row`
- 強調と打ち消し: `markdown.bold`、`markdown.italic`、`markdown.strikethrough`
- リンク: `markdown.link`、`markdown.url`

コードブロックの色は、背景（`markdown.code`）と文字（`markdown.code.text`）に分けてある。
見比べの窓で、文字の色だけを付けるためである（基本設計 6.13「名前の色で付けられない形」）。
名前は公開のインターフェイスになるので、拡張機能が付けている色の分だけを置いた。
render-markdown.nvim の callout や脚注のグループに当たる名前は、拡張機能が描かないので無い。
拡張機能は、callout と脚注の記号を見せたままにし、`[` と `]` の中の文字列に `markdown.link` の色を付ける。

`markdown.` の名前の既定は、Vim 9.1 の `syntax/markdown.vim` のリンク先の、暗い背景の 16 色の既定の番号である（2026-12-04 に `TERM=xterm-256color`、`background=dark`、`t_Co=16` の `:hi` で確認）。
見出しは `Title` の 13 と太字、水平線は `PreProc` の 12、リンクは `Underlined` の 12 と下線である。
リンク先が本体の色の名前に当たるもの（引用、URL、チェックボックス）と、打ち消しは、上の表の名前の色を引き継ぐ。
render-markdown.nvim が `Normal` で描く `markdown.bullet` と `markdown.table.row` も、既定の対応に無く、色なしになる。

インラインのコード、コードブロックの文字、言語の名前の既定は、文字の色の 9 である。
Vim は、コードの中身に色を付けず、区切りの `` ` `` と ```` ``` ```` を `markdownCodeDelimiter` で見せる。
`markdownCodeDelimiter` は、`Delimiter` を経て `Special` にリンクし、16 色の 9 になる。
markdown の描画の拡張機能は区切りを隠すので、中身に色が無いと、コードを本文と見分けられない。
文字の色だけなので、端末の既定の背景の上で、暗い背景と明るい背景のどちらの端末でも、端末の 9 番の文字として読める。

コードブロックの背景を付けるときは、配色か設定の `colors` に `markdown.code` を書く。
`markdown.code` は、既定の対応に置かない。
16 色の番号の背景の色は端末の配色で決まり、どの番号でも、端末によっては文字の色と同じか近い色になるためである。

利用者の配色が `markdown.` の名前を持たなければ、引き継ぐ先の無い名前（見出し、リンク、水平線、テーブルの見出しの行、コード）は、既定の 16 色の番号になる。
本体に、`Title` と `Underlined` に当たる名前が無いためである。
配色に名前を足す案内は、`docs/usage.md` の配色の節にある。

同梱の iceberg の `markdown.` の色は、オーナーの nvim の render-markdown.nvim の色である。
本体が持つ配色は iceberg（暗い背景）だけなので、明るい背景の配色のコントラスト比は測っていない。
本体の既定は端末の 16 色の番号なので、明るい背景の端末では、その端末の色で出る。

`help.` で始まる名前は、`help.heading`、`help.code`、`help.code.block`、`help.link`、`help.table.head`、`help.strong`、`help.emphasis` である。
整形した文書は `popup` の背景の上に出すので、バッファの上に描く `markdown.` の名前とは分けた。
既定の `popup` の背景は、端末の 16 色の 8 である。
8 と `markdown.code.inline` の 9 とのコントラスト比は 1.00、`markdown.heading1` の 13 との比は 1.28 しかない。
比は、xterm の既定の色を WCAG の相対輝度で計算した。

| 色の名前 | 既定 | `popup` の背景との比 |
|---|---|---|
| `help.heading` | 11 と太字 | 3.73 |
| `help.code` | 14 | 3.19 |
| `help.link` | 下線だけ。文字は `popup` の 15 のまま | 4.00 |
| `help.strong` | 太字 | 4.00 |
| `help.emphasis` | 斜体 | 4.00 |

14 と 8 の比は、Windows Terminal の既定の配色（Campbell）では 2.62 に下がり、3 に届かない。
Campbell で 3 以上になるのは、0（4.31）、11（3.93）、15（4.06）だけである。
0 は One Half Light で 1.46、11 は Solarized Light で 2.92 になり、明るい背景の配色では、14（順に 3.25、4.86）より読みにくい。
15 は `popup` の本文と同じ色なので、語を見分けられない。
このため、`help.code` を 14 にした。
配色の値は、microsoft/terminal のコミット 852689efb13d7b5097470fdcd13c6c0f24512fe3 の `defaults.json` による。

同梱の iceberg では、`popup` の背景（`#3d425b`）で比が 4.5 以上になる iceberg.vim の色を使う。
見出しは `Title` の `#e2a478`、語は `Special` の `#b4be82`、リンクは `String` の `#89b8c2` と下線である。

`intro.` で始まる名前の既定は、24 ビットの色である。
`intro.version`、`intro.enter`、`intro.label` は `#7a82a5`、`intro.quit` は `#ff508c`、`intro.help` は `#46e1f5`、`intro.path` は `#5f96ff` である。
24 ビットの固定の色で描くロゴ（FR-535）と並べて出すので、端末の 16 色の番号でなく、ロゴと同じ系統の色にした（#1300）。
同梱の iceberg には、`intro.` の名前を書かない。
ロゴと、名前の `vi-imitation` の色には、色の名前が無い。

次の例は、設定の `colors` で名前ごとの色を変える。

```jsonc
{
  "colors": {
    "diagnostic.error": { "fg": "#ff5555", "underline": true },
    "popup.border": { "fg": "#888888" }
  }
}
```

配色のまとまりは、名前を付けて、設定の `colorscheme` で選べる（FR-125、#253）。
色は、本体の既定の対応（`ui.DefaultTheme`）、選んだ配色、設定の `colors` の順に重ね、どの段も名前ごとの置き換えにする（`internal/editor` の `newRenderer`）。
`colorscheme` を書かなければ、既定の対応に `colors` を重ねるだけである。
`:colorscheme` に当たるコマンドと、設定の読み直しは作らない。
配色を変えるときは、設定ファイルを書き換えて、本体を起動し直す。

配色のファイルは、設定の `colors` の値と同じ形（色の名前から属性のオブジェクトへの対応）を最上位に書いた JSONC である。
`internal/config` の `LoadColorScheme` が、`colors` と同じ読み方で読み、誤りも同じに扱う。

配色は、次の順に探し、同じ名前なら利用者のファイルを使う。

1. 設定ファイルと同じディレクトリの `colors/<名前>.jsonc`
2. 本体に同梱した配色

設定ファイルのディレクトリは、`config.DefaultPath` のディレクトリ（`$XDG_CONFIG_HOME/vi-imitation/`）である。
設定ファイルが symlink でも、symlink を辿らず、symlink を置いた側を探す。

同梱の配色は、`internal/config/colors/<名前>.jsonc` に置き、`go:embed` で本体に埋め込む。
配色を足すときは、ファイルを 1 つ置く。
同梱するのは iceberg だけで、iceberg.vim の `colors/iceberg.vim` の暗い背景の色を使う。
元のコミットは、ファイルの先頭に書いてある。

同梱の配色の出どころは、配色そのもののファイル（Vim の `colors/<名前>.vim`）だけにする。
同じリポジトリの lightline などのテーマの色は入れない（#253、#255）。
lightline に近いステータス行の色は、`config.example.jsonc` の `colors` にある。

配色の名前に使える文字は、英数字と `_` と `-` だけである。
`/` と `.` を許さないので、名前から設定ディレクトリの外のファイルを指せない。

配色の誤りは、設定の誤りと同じく、起動後に位置と内容を知らせ、その項目だけを使わない。
誤りにするのは、使えない名前、見つからない名前、ファイルの中の読めない色と、本体の表に無い色の名前である。
見つからない名前は、設定ファイルの `colorscheme` の位置の誤り（`E185`）にして、配色を使わない。
色の名前は、`colors` と同じく、`cmd/vi-imitation` が `config.AppearanceCheck` で渡す `internal/ui` の `IsStyleName` で検査する。
`internal/config` は、同じ層の `internal/ui` を import しないためである。
配色の誤りは、設定ファイルの誤りの後に並べる。
このため、最初に出す 1 件は設定ファイルの誤りになる。

`decoration/set` の `style`（基本設計 6.1「tree-sitter」）も、配色の名前で指定する。
構文の色の名前（`comment` など）には、前に `syntax.` を付けない（#204）。
拡張機能が `decoration/set` で使う名前を変えずに済み、拡張機能 API のバージョンを上げずに済むためである。
表に無い名前の範囲には、色を付けない。

ステータス行とタブ行は、部品の ID の列で並びを書く（FR-92）。
拡張機能は、宣言ファイルの `contributes.statusline`（基本設計 5.1「宣言ファイル」）で部品を足し、部品の中身の文字列を通知 `statusline/set` で送る。
利用者は、本体の部品と拡張機能の部品を、設定の `statusline` と `tabline` で同じく並べる。
並べなかった部品は出さない。

設定の `statusline` は、`left` と `right` の 2 つの部品の ID の列を持つオブジェクトである（#204）。
`{"left": ["mode", "name"], "right": ["ruler"]}` のように書く。
この形にしたのは、1 つの列に区切りの ID を挟む形（Vim の `%=`）より、左と右に寄せる部品の分け方が読み取りやすいためである。

本体の部品は、`mode`、`name`、`modified`、`readonly`、`filetype`、`recording`、`ruler`、`position` である。
順に、モード、ファイルの名前、未保存の印、編集の禁止の印（基本設計 4.6「編集の禁止」）、ファイルの種類、マクロの記録中の表示、カーソル位置、範囲の位置を出す。
既定の並びは、左が `mode`、`name`、`modified`、`readonly`、右が `recording`、`ruler`、`position` である（`internal/ui` の `DefaultStatusLine`）。
本体の部品でも拡張機能の部品でもない ID は、設定の誤りとして知らせて使わない。

左の部品が収まらなければ、Vim 9.1 と同じく名前の部品の先頭を `<` で切り、後ろの未保存の印と編集の禁止の印を残す。
長いパスで、編集を禁止したことを示す印（FR-87）が消えないようにするためである。

拡張機能の部品の ID は、拡張機能の ID と `.` で始め、その後に `.` を含めない（`mrreview.status` など、#208、#238）。
本体の部品の ID は `.` を含まないので、本体の部品と重ならない。
最後の `.` より前が拡張機能の ID に決まるので、拡張機能の ID が `.` を含んでも、他の拡張機能の部品と重ならない。
この形は、宣言ファイルの検査（`ext.Manifest.Validate`）で確かめる。

どの拡張機能も足していない ID は、宣言ファイルを読んだ後に、`internal/editor` が設定の誤りとして知らせる。
設定を読む時点では、宣言ファイルをまだ読んでいないので、`.` を含む ID を確かめずに残す。

利用者が並べた部品の拡張機能は、起動の契機（宣言ファイルの `activation` に書く起動の条件）を待たずに、本体の起動時に起動する。
起動するのは、最初の画面を描き終えた後である（#367、基本設計 5.2「拡張機能の状態」）。
`:ext sync` の入れ替え（`exthost.Host.Reload`）で未起動へ戻ったときも起動し直し、部品を送り直させる。
部品の中身は、拡張機能が送るまで無い。
lualine の部品のように描くたびに問い合わせる形は、キー入力ごとに拡張機能を待つことになるので採らなかった。

幅が足りなければ、本体の部品より先に、拡張機能の部品を幅の広いものから切り詰める（`internal/ui` の `trimExtSegs`）。
切り詰めた部品の末尾は `>` にし、それでも足りなければ部品を省く。
名前の部品は、末尾の 20 列までを、拡張機能の部品より優先して残す。
それより前の部分は、先頭を `<` で切る。
1 つの部品の中身は、256 文字までを持つ。
タブの行では、いまのタブの見出しの幅を残す。

`statusline/set` の params は、部品の ID（`part`）、中身（`text`）、色の名前（`style`）である。
`style` は省ける。
`statusline/set` は、拡張機能 API 0.5.0 から使える（`ext.APIVersion` の doc）。
本体は部品ごとに最後の中身を持ち、中身が空の部品を出さない。
改行と制御文字は、空白にする（`ext.StatusLineText`）。
中身はバッファに依らず、どの client のどのバッファのステータス行にも同じものを出す。
オーナーが lualine の部品で出している mrreview の状態とメモリの使用量は、エディタ全体の状態だからである。

入れ子の待ちの間に溜めた `statusline/set` は、同じ部品の前のものを後のもので置き換えてまとめ、溜めたイベントが上限を超えても捨てない（基本設計 5.3「メッセージ」）。
最後の更新を捨てると、古い中身が出続けるためである。

拡張機能の部品の色は、`statusline` の上に色の名前 `statusline.ext` を重ね、その上に `style` を重ねる。
`style` は送るたびに変えられるので、状態に応じた警告の色（lualine の mrreview の drift）も出せる。
色の名前は閉じた一覧なので、利用者が拡張機能の部品ごとに色を書く設定の項目は無い。
設定の `colors` の `statusline.ext` で、拡張機能の部品に共通の色を変えられる。

拡張機能が異常で終わるか止まったら、その拡張機能の部品の中身を消す。
表示のデータ（基本設計 6.7「表示のデータ」）と同じ扱いである。
送った拡張機能が宣言していない部品の `statusline/set` は捨てる。

タブの行の部品の並びも、設定の `tabline` の `left` と `right` で書く（#238）。
`tabline` は、`statusline` と同じくオブジェクトである。
タブの見出しの並びは部品 `tabs`（`ui.TabLinePartTabs`）で、他の部品を描いた残りの幅を使う。
`tabs` のほかに、ステータス行の本体の部品と拡張機能の部品を並べられる。
`left` も `right` も書かなければ、`tabs` だけを左に置く。
タブの見出しは、本体が決めた形（ファイル名と、未保存の印と編集の禁止の印）で描く（#215）。

タブの行をいつ出すかは、設定の `tabline` の `show` で選ぶ（#215）。

| `tabline.show` の値 | 出す場合 |
|---|---|
| `"always"`（既定） | タブが 1 つでも出す（VS Code と同じ、Vim の `showtabline=2`） |
| `"multiple"` | タブが 2 つ以上のときだけ出す（Vim の `showtabline` の既定の 1） |

```jsonc
{ "tabline": { "show": "multiple" } }
```

`tabline` に書けない値と項目は、設定の誤りとして知らせて既定を使う。
画面が 4 行に満たないときは、どちらの値でもタブの行を出さない。
バッファの表示領域、ステータス行、コマンドラインの行を 1 行ずつ残すためである。

記号は、印の列の印、枠線の文字、編集の禁止の印など、本体が描く記号の文字の対応である（FR-93）。
設定の `symbols` で名前ごとに上書きする。
既定は、端末の文字幅の設定で列がずれないように ASCII にする（基本設計 6.7「表示のデータ」）。
閉じた行の印 `fold.mark` の既定だけは、ASCII でない `▸` である。

| 記号の名前 | 描く場所 | 既定 | 出典 |
|---|---|---|---|
| `sign.breakpoint` など、`sign.` で始まる名前 | 印の列の印。名前は色の名前と同じ | `=>`、`B` など（基本設計 6.7「表示のデータ」の表） | #204 |
| `readonly` | 編集の禁止の印 | `[RO]` | #204 |
| `modified` | 未保存の印 | `[+]` | #204 |
| `popup.border` | 浮かべる窓の枠線 | 空（枠線なし） | #204 |
| `lineWrap.showBreak` | 折り返した行の、続きの見た目の行の頭（基本設計 6.7「行の折り返し」） | 空（付けない） | #300 |
| `whitespace.tab` | タブ文字（FR-170、基本設計 6.7「空白の記号」） | `> ` | #328 |
| `whitespace.trail` | 行末の空白 | `-` | #328 |
| `whitespace.nbsp` | ノーブレークスペース | `+` | #328 |
| `whitespace.space`、`whitespace.lead`、`whitespace.eol` | それ以外の空白、行頭の空白、行末 | 空（描かない） | #328 |
| `progress.running` | 続いている進み具合の行の右の端（基本設計 6.7「進み具合の表示」） | `...` | #340 |
| `progress.done` | 終わった進み具合の行の右の端 | `done` | #340 |
| `progress.failed` | 失敗して終わった進み具合の行の右の端 | `failed` | #340 |
| `scrollbar.diagnostic.error`、`scrollbar.diagnostic.warning`、`scrollbar.diagnostic.info`、`scrollbar.diagnostic.hint` | スクロールバーの診断の印（基本設計 6.7「スクロールバー」） | `E`、`W`、`I`、`H` | #348 |
| `scrollbar.search` | スクロールバーの検索の一致の印 | `=` | #348 |
| `fold.mark` | 閉じた行の、行番号の列（FR-466、基本設計 6.7「折りたたみ」） | `▸` | #765 |
| `commandLine.title.command` | 画面の上のポップアップの、コマンドラインの枠の題（基本設計 7.4「画面の上のポップアップ」） | `Cmdline` | #359 |
| `commandLine.title.searchForward` | 前方の検索の枠の題 | `Search forward` | #359 |
| `commandLine.title.searchBackward` | 後方の検索の枠の題 | `Search backward` | #359 |
| `commandLine.title.input` | 拡張機能が 1 行の入力を聞く問い（リクエスト `input/ask`）の枠の題 | `Input` | FR-275 |

記号の値は `internal/ui` の `CheckSymbol` が確かめ、守らない値は設定の誤りとして使わない。
`sign.` の印は、表示幅を 1 か 2 にする。
`popup.border` は、表示幅が 1 の 8 文字を並べた 1 つの文字列か、空にする。
並びは、左上、上、右上、右、右下、下、左下、左で、Neovim の `border` の配列と同じである。

`lineWrap.showBreak` は Vim の `'showbreak'` に当たり、既定が空なのは Vim と Neovim の既定と同じである。
色は `nontext` である。

`whitespace.` の記号は、Vim の `'listchars'` の `tab`、`space`、`lead`、`trail`、`nbsp`、`eol` に当たる。
既定は、Neovim 0.12.5 の `'listchars'` の既定（`tab:> ,trail:-,nbsp:+`）と同じである。
値は、Vim と同じく幅 1 の文字だけにする。
`whitespace.tab` は空か 2 文字か 3 文字、ほかは空か 1 文字にする。
2026-11-21 に nvim 0.12.5 で、`tab:>` と `tab:<-->` と `trail:--` が `E1511`、`eol:全` が `E1512` になることを確かめた。

`symbols` に無い `'listchars'` の項目は、`multispace`、`leadmultispace`、`extends`、`precedes`、`conceal` である（要件定義 4.4「空白の記号と余白」）。
空白の並びは、`whitespace.lead`、`whitespace.trail`、`whitespace.space` の記号を、空白 1 つごとに描く。
`'listchars'` と違い、`symbols` の値は名前ごとの上書きなので、書かない名前は既定の値のままである。
Vim の `:set listchars=...` のように書かない項目を無くすには、空の値を書く。

`progress.running` と `progress.done` は、fidget.nvim の `progress_icon` と `done_icon` に当たる。
fidget.nvim の既定（回る点と `✔`）は ASCII でなく、回る印は時間ごとの描き直しが要るので、既定は ASCII の文字列にした。
進み具合の印には任意の文字列を書け、空なら付けない。
同梱の `config.example.jsonc` では、`progress.done` を `✔`、`progress.failed` を `✘` にしている。

スクロールバーの印の既定は、nvim-scrollview の既定に合わせた。
nvim-scrollview の診断の印は、印の列の記号が無ければ `E`、`W`、`I`、`H` である。
nvim-scrollview は、印に当たる行の数で記号を替えられ、検索の一致の既定は `=`、`=`、`≡` である。
本体の記号は 1 つで、検索の一致には、1 つの印に当たる行が 1 つのときの `=` を使う。
値は、1 列のセルに描くので、空か表示幅が 1 の文字 1 つにする。
空なら、その種類の印を描かない。
同梱の `config.example.jsonc` では、診断の印を印の列と同じ記号にしている。

`fold.mark` の既定の `▸`（U+25B8）は、#762 で決めた。
Unicode の East Asian Width が N（曖昧でない）なので、曖昧な文字を 2 列で描く端末でも列はずれない。
値は、スクロールバーの印と同じく、空か表示幅が 1 の文字 1 つにする。
空なら印を描かず、範囲を開くために押す場所も無くなる。
その場合は、キーで範囲を開く。

コマンドラインの枠の題は、noice.nvim の題（`Cmdline` と `Search`）と同じく、入力の種類の名前を出す。
noice.nvim は、前方と後方の検索を、入力の行の頭の Nerd Font の印（下と上の矢印）で見分ける。
本体は、前方と後方の検索を、題の文字で見分ける。
題には任意の文字列を書け、空なら題を出さない。
同梱の `config.example.jsonc` では、noice.nvim の印を題の前に付けている。

コマンドラインの枠線は、浮かべる窓と同じ `popup.border` で描く。
`popup.border` が空（本体の既定）なら、ASCII の枠線（`+`、`-`、`|`）で描く。
noice.nvim は、常に `rounded` の枠線を描く。
枠の中の色 `commandLine.popup` は、noice.nvim と同じく既定では本文と同じなので、枠線を描かないと、枠と本文を見分けられない。
背景の色でなく枠線で見分けるので、端末の背景の明暗を前提にしない。

一覧と木の項目に付けるファイルの種類のアイコン（FR-152、基本設計 1.4「項目のアイコン」）は、設定の `icons` で書き換えられる（#295）。
記号と違い、既定は ASCII にせず、Nerd Font のグリフで出す。
Nerd Font の入っていない環境では、`icons.show`（基本設計 7.3「設定の表」）を false にする。

```jsonc
{
  "icons": {
    "show": true,
    "directory": { "text": "D", "fg": "#73cef4" },
    "fileTypes": { "go": { "text": "G", "fg": "#00add8" } }
  }
}
```

`text` は、ふつう Nerd Font のグリフを、JSON の `\u` の書き方か文字そのもので書く。
上の例は、どの端末でも読めるように ASCII にした。

U+FFFF より大きいグリフは、サロゲートの組か、文字そのもので書く。
JSON の `\u` の後の 16 進は 4 桁なので、1 つの `\u` では書けないためである。
既定の表の `cs`、`dockerfile`、`r`、`text`、`xml` と、Nerd Font の `md-` の多くが、これに当たる。
U+F0868 のサロゲートの組は、`\u` の後に `db82` を書いたものと、`\u` の後に `dc68` を書いたものを並べる。
`\u` の後に 5 桁の `f0868` を書くと、U+F086 と `8` の 2 文字になるので、1 つの文字でないものとして誤りにする。

アイコンの名前は、次のとおりである。

- `directory`: 閉じたディレクトリ
- `directoryOpen`: 開いたディレクトリ
- `file`: 種類の分からないファイル
- `fileTypes` の下のファイルの種類の名前。設定の `fileTypes` の値と同じ名前（`go`、`python` など）で、表に無い種類も書ける

1 つのアイコンは、文字列 `text` と、`colors` と同じ書き方の属性（`fg`、`bg`、`sp`、`bold` など）を持つ。
アイコンは、既定の表の上に名前ごとに置き換え、既定の文字と色を混ぜない（`ui.Icons.With`）。
`colors` と同じ規則である。
このため `text` は必ず書き、`text` の無いアイコンは設定の誤りにして使わない。

アイコンの色は、窓の色（`popup`、カーソルの行は `popup.selected`）の上に重ねる。
項目のほかの色も、同じく窓の色の上に重ねる。
配色（`colorscheme`）は、アイコンの色を変えない。
アイコンの色の名前は `colors` と配色のファイルに書けないので、配色とアイコンの色が同じ名前で重なることは無い。
アイコンの色は、`icons` の `fg` などで変える。

`text` は 1 つの文字（後に続く結合文字を含む）で、表示幅が 1 か 2 で、タブと制御文字でないものにする（`ui.CheckIcon`）。
守らないアイコンは、設定の誤りとして位置と内容を知らせて使わない。
幅 2 のアイコンを書くと、アイコンの列の幅が 2 になり、どの行も列の幅まで空白で埋める（基本設計 1.4「項目のアイコン」）。
`icons` に書けない項目と、空のファイルの種類の名前は、設定の誤りにする。

`show` は設定の表の項目 `icons.show` で、アイコンの名前と同じ段に書く。
設定の表の項目の最上位の段は、既存の項目と重ねない決まりである（基本設計 7.3「設定の表」）。
`icons` では、出すかどうかと表の項目を同じ所に書けるように、`internal/config` の `source.icons` が `show` を設定の表の項目として読む。
