[基本設計](../basic-design.md) / 7. 設定

### 7.1 見た目の設定

見た目を変えるインターフェイスは、配色、ステータス行とタブ行の並び、記号の 3 つにする（FR-91〜FR-93。要件定義 6 章）。
拡張機能が画面に自由に描ける API は作らない。

配色は、色を付ける対象の名前と色の対応である（FR-91）。
名前は、段階 2 までの印の色の名前（`sign.breakpoint` など。6.7）と構文の色の名前（`keyword` など。6.1）を含め、`diagnostic.error`、`statusline`、`tabline`、`tabline.selected`、`popup.border`、`diff.add` のように点で区切って付ける（仮）。
既定の対応は本体が持ち、設定の `colorscheme` で選んだ配色（後述。FR-125）と設定の `colors` で、この順に名前ごとに上書きする。
色は 24 ビットの `#rrggbb` と、前景と背景と属性（太字、下線）の組で書く（仮）。
#204 で、色は `#rrggbb` に加えて 0〜255 の 256 色の番号でも書けるようにし（本体の既定の色が端末の 16 色の番号のため）、属性は `bold`、`italic`、`underline`、`undercurl`、`reverse` と下線の色 `sp` にした。
上書きは名前ごとの置き換えで、既定の属性と混ぜない（`internal/ui` の `Theme.WithColors`）。
ステータス行の部品の色（`statusline.<部品の ID>`、モードごとの `statusline.mode.<モード>`）だけは、`statusline` の色の上に重ねる。
部品の色が文字か背景の色を持てば、`statusline` の反転を外す（既定の `statusline` の反転で、部品の色の文字と背景が入れ替わらないように。PR #206 のレビュー）。
本体の知らない名前は、設定の誤りとして知らせて使わない。
ポップアップの部品（1.4。ファインダーの一致した文字、ファイラのディレクトリ、フォーカスを入れた窓の枠線など）が要る色の名前は、拡張機能が独自の名前を使えないので、その部品の issue で本体の名前に足す。
名前の一覧は `docs/usage.md` の「見た目の設定」と `internal/ui` の `StyleNames` にある。
#215 で、タブの行の色の名前 `tabline`（ほかのタブ）、`tabline.selected`（いまのタブ）、`tabline.fill`（タブの右の空いた列）を足した（Vim の `TabLine`、`TabLineSel`、`TabLineFill` に当たる）。
#228 で、見比べの色の名前 `diff.add`（片側にだけある行）、`diff.change`（内容が違う行）、`diff.delete`（詰め物の行）、`diff.text`（違う行の中の違う文字）を足した（Vim の `DiffAdd`、`DiffChange`、`DiffDelete`、`DiffText` に当たる。既定は Vim 9.1 の暗い背景の既定と同じ番号）。
#268 で、行番号の列（6.7）の色の名前 `linenr` を足した（Vim の `LineNr` に当たる）。
既定は端末の 16 色の 11 で、2026-11-20 に Vim 9.1 を `TERM=xterm-256color`、`background=dark` で起動して `:highlight LineNr` が `ctermfg=11` を出すことを確かめた。
同梱の iceberg には、iceberg.vim の `LineNr` の色（文字 `#444b71`、背景 `#1e2132`）を写した。
#275 で、検索の一致（6.7 の「検索の一致の色付け」）の色の名前 `search` を足した（Vim の `Search` に当たる）。
既定は文字が端末の 16 色の 0、背景が 11 で、2026-11-20 に同じ起動の `:highlight Search` が `ctermfg=0 ctermbg=11` を出すことを確かめた。
同梱の iceberg には、iceberg.vim（コミット 23835d5ed696436f716cbfdb56a93a7850fe3b18）の dark の側の `Search` の色（文字 `#392313`、背景 `#e4aa80`）を写した。
#296 で、打つたびの検索（6.7 の「打つたびの検索」）の今の一致の色の名前 `incsearch` を足した（Vim と Neovim の `IncSearch` に当たる）。名前は、`linenr` と `search` と同じく Vim のグループの名前を小文字にした。
既定は反転で、2026-11-20 に Vim 9.1 を `TERM=xterm-256color`、`background=dark` で起動して `:highlight IncSearch` が `cterm=reverse` を出すことを確かめた。
重ね方（`ui.Attr.Over`）は下の色を残して反転を足すので、`search.highlight` が真のときの既定の見た目は、`search` の文字と背景を入れ替えた色になる（Vim 9.1 は今の一致に `Search` を重ねず、端末の既定の色を入れ替える）。
同梱の iceberg には、iceberg.vim（同じコミット）の dark の側の `IncSearch`（`gui=reverse` だけ）を、`Normal` の色（文字 `#c6c8d1`、背景 `#161821`）を入れ替えた色（文字 `#161821`、背景 `#c6c8d1`）にして書いた。反転だけを写すと、上の重ね方で `search` の色を入れ替えた色になり、nvim 0.12.5 で iceberg を読んだときの見た目（2026-11-20 に tmux で、今の一致が `Normal` を入れ替えた色になることを確かめた）と違うためである。
#283 で、ヤンクした範囲の一時的な色（6.7 の「一時的な色付け」）の色の名前 `yank` を足した。Vim には対応するグループが無く、nvim 0.12.5 の `vim.hl.on_yank` が既定で使う `IncSearch` に当たる。
ただし `IncSearch` の色は写さない。Vim 9.1 の暗い背景の既定（2026-11-20 に同じ起動の `:highlight IncSearch` で `cterm=reverse`）も iceberg.vim の dark の側も反転だけで、選択と重なったところで反転が残り、選択の色が上に見えないためである（6.7 の「一時的な色付け」の重ねる順。PR #287 のレビューの推奨 1）。
既定は背景が端末の 16 色の 6 で、Vim 9.1 の暗い背景の `MatchParen` の既定（2026-11-20 に同じ起動の `:highlight MatchParen` で `ctermbg=6`）の番号を借りた。既定の選択（反転）と重なったところは、この色が文字の色になるので、選択だけのところとも、ヤンクの色だけのところとも違って見える。
同梱の iceberg には、iceberg.vim（同じコミット）の dark の側の `PmenuSel` の色（文字 `#eff0f4`、背景 `#5b6389`）を写した。`visual`（背景 `#272c42`）と `search`（背景 `#e4aa80`）と見分けられ、選択と重なったところでは選択の背景の上に明るい文字が出る。
#328 で、空白の記号（6.7 の「空白の記号」）のうち、行末を除く記号の色の名前 `whitespace` を足した（Neovim 0.12.5 の `Whitespace` に当たる。行末の記号は Neovim と同じく `nontext`）。
Vim 9.1 は空白の記号に `SpecialKey` を使うが、`^A` などの表記と分けて色を付けられるよう、Neovim に合わせて名前を分けた。
既定は Neovim の既定（`Whitespace` は `NonText` へのリンク）と同じく `nontext` と同じ端末の 16 色の 12 である。
同梱の iceberg には、iceberg.vim（コミット 23835d5ed696436f716cbfdb56a93a7850fe3b18）の dark の側の `Whitespace` の色（文字 `#242940`。`NonText` と同じ）を写した。
#288 で、項目のプレビュー（1.4 の「項目のプレビュー」）の、項目の指す行（grep の一致した行など）の色の名前 `preview.line` を足した（fzf-lua のプレビューの `FzfLuaCursorLine` に当たる）。
行の全体に付け、構文の色をその上に重ねる。既定は背景が端末の 16 色の 0 で、窓の色（`popup` の背景の 8）の上で見分けられ、構文の色（文字の色）を消さない色として選んだ。
同梱の iceberg には、iceberg.vim（コミット 23835d5ed696436f716cbfdb56a93a7850fe3b18）の dark の側の `CursorLine` の背景 `#1e2132` を写した（PR #298 のレビューの推奨 1）。iceberg.vim に専用のグループは無く、オーナーの nvim の fzf-lua の `FzfLuaCursorLine` が既定で `CursorLine` にリンクする（fzf-lua の `lua/fzf-lua/init.lua`）ためである。文字の色は持たず、構文の色を残す。
#340 で、画面の右下の進み具合（6.7 の「進み具合の表示」）の色の名前 `progress`（本文と百分率）、`progress.title`（続いているものの表題と印）、`progress.done`（終わったものの表題と印）を足した。
fidget.nvim の既定は、表題を続いている間は `WarningMsg`、終わったら `Constant` で描き、本文にはグループを付けない（2026-11-21 に、オーナーの手元のコミット 9e0201673e08e997e7cf52afca5565c70bd117f3 の `lua/fidget/progress/display.lua` で読んだ）。
既定はそれに合わせ、`progress` は色なし、`progress.title` と `progress.done` は本体の既定の `message.warning` と `constant` と同じ端末の 16 色の 11 と 13 にした。
同梱の iceberg には、iceberg.vim（コミット 23835d5ed696436f716cbfdb56a93a7850fe3b18）の dark の側の `WarningMsg` と `Constant` の文字の色を写した。進み具合は本文の上に重ねるので、`WarningMsg` の背景の色は写していない。
PR #345 のレビューの推奨 2 で、失敗して終わったものの色の名前 `progress.failed` を足した。fidget.nvim に対応するものは無く、既定は印の列の誤りの診断の印（`sign.diagnostic.error`）と同じ端末の 16 色の 9、同梱の iceberg では `ErrorMsg` の文字の色（`WarningMsg` と同じ `#e27878` なので、印で見分ける）にした。
#348 で、右端のスクロールバー（6.7 の「スクロールバー」）のつまみの色の名前 `scrollbar` と、印の色の名前 `scrollbar.diagnostic.error`、`scrollbar.diagnostic.warning`、`scrollbar.diagnostic.info`、`scrollbar.diagnostic.hint`、`scrollbar.search` を足した（nvim-scrollview の `ScrollView`、`ScrollViewDiagnosticsError` など、`ScrollViewSearch`）。
nvim-scrollview の既定のリンク先は、`ScrollView` が `Visual`、診断の印が印の列の `DiagnosticSign*`、検索の一致の印が `NonText` である（2026-11-21 にオーナーの手元のコミット ce007c654e6af5f9dc5a8c92ea300e623fface1a の `doc/scrollview.txt` で読んだ）。
本体の既定の `scrollbar` は、本体の既定の `visual`（`ScrollView` のリンク先の `Visual` に当たる）と同じ反転だけにした。
反転は下の文字を残したまま、端末の文字の色と背景の色を入れ替えるので、端末の背景が暗くても明るくても読め、背景の明暗を前提にしない（PR #351 の再レビューの推奨 2）。
つまみの上の印は、反転で印の色の地に端末の背景の色の記号として出るので、印と端末の背景の色の比は、つまみの外の印と同じで、印の列の印とも同じである（PR #351 の再レビューの推奨 1）。
このため、診断の印は `sign.diagnostic.*` と同じ番号にした。検索の一致の印は、`nontext` と同じ 12 だと情報の診断の印と同じ色になるので、診断の印と重ならない 14 にした。
#351 の途中では背景の色を固定していた。16 色の 8 番（xterm の既定の色で `#7f7f7f`）は 9 番（`#ff0000`）との比が 1.00 で、つまみの上の誤りの印が見えなかった。
256 色の 236 番（`#303030`）に替えると、明るい背景の端末（文字が黒）で、つまみの上に残る黒の文字との比が 1.59 になった（どちらも WCAG の相対輝度で計算した。16 色の実際の色は端末の設定で変わるので、xterm の既定の色での値である）。
反転は、透かしのように主張を抑えた見た目ではない。主張を抑えたいときは、配色か設定の `colors` の `scrollbar` に、端末の背景に合わせた背景の色を書く（同梱の iceberg は暗い背景を前提にした `Visual` の背景）。
既定の選択の色（`visual`）も反転なので、選択の上のセルに反転を重ねても見た目は変わらず、選択の上のつまみは見分けられない。
同梱の iceberg には、iceberg.vim（コミット 23835d5ed696436f716cbfdb56a93a7850fe3b18）の dark の側の、それぞれのリンク先のグループの色を写した（印はつまみの上に重ねるので、文字の色だけ）。
ただし検索の一致の印は、リンク先の `NonText`（`#242940`）ではつまみ（`#272c42`）との比が 1.04、`Normal` の背景（`#161821`）との比が 1.24 で見えないので、`Normal` の文字の色（`#c6c8d1`。比は順に 8.25 と 10.60）にした（PR #351 のレビューの推奨 5）。
後に拡張機能が足す印の種類の色と記号は、`scrollbar.` の後に `scrollbar.marks` に書ける形の名前（空でなく、コンマと空白を含まない）が続く名前で書け、本体の表に無くても設定の誤りにしない（`ui.IsScrollbarMarkName`。`ui.IsStyleName` と `ui.CheckSymbol` が通す。PR #351 のレビューの推奨 4）。拡張機能の種類の名前を拡張機能が起動する前の設定に書けるようにするためで、`scrollbar.marks` が知らない名前を読み飛ばすのと同じ考え方である。記号を書かなかった拡張機能の種類は、既定の記号が無い（空）ので描かない。
ただし、`scrollbar.` の後の最初の点までの部分が、本体の種類（本体の色の名前の表にある `diagnostic` と `search`）と同じか、編集距離が 2 以下で、本体の表に無い名前（`scrollbar.diagnostics.error`、`scrollbar.diagnostic.err`、`scrollbar.serch`）は、書き間違いとして受け付けず、今までどおり「未知の色の名前」「未知の記号の名前」の設定の誤りにする（PR #351 の再レビューの推奨 3）。
拡張機能の種類の名前は、本体の種類の名前と似ないもの（`git`、`todo`、`mark`。`search` との距離は 4 以上）にする。拡張機能が起動した後に、どの種類にも使われていない名前を知らせる形は、拡張機能が種類を足す口（#317 の第 3 弾）と一緒に考える。
#350 で、コマンドラインの補完の候補の一覧（7.4）の色の名前 `popup.match`（打った語に当たる文字。`popup` か `popup.selected` の上に重ねる。Neovim 0.12.5 の `PmenuMatch`）、`popup.scrollbar`、`popup.thumb`（スクロールバーの溝とつまみ。Vim の `PmenuSbar` と `PmenuThumb`）を足した。項目と選んでいる項目は、`:registers` の一覧と同じ `popup` と `popup.selected` で描く（Vim の `Pmenu` と `PmenuSel` に当たる）。既定の色は 7.4 の「一覧の描き方」にある。同梱の iceberg には、iceberg.vim（コミット 23835d5ed696436f716cbfdb56a93a7850fe3b18）の dark の側の `PmenuSbar` と `PmenuThumb` の背景の色を写した。iceberg.vim に `PmenuMatch` は無いので、`popup.match` は本体の既定（太字）のままにした。
#359 で、画面の上のポップアップのコマンドライン（7.4 の「画面の上のポップアップ」）の色の名前 `commandLine.popup`（枠の中と、その下の一覧の項目。noice.nvim の `NoiceCmdlinePopup`）、`commandLine.popup.border`（コマンドラインの枠と一覧の枠の、枠線と題。`NoiceCmdlinePopupBorder`）、`commandLine.popup.border.search`（検索の枠の、枠線と題。`NoiceCmdlinePopupBorderSearch`）を足した。既定は noice.nvim（コミット 7bfd942445fb63089b59f97ca487d605e715f155）の `lua/noice/config/highlights.lua` の既定のリンク先（`Normal`、`DiagnosticSignInfo`、`DiagnosticSignWarn`）に当て、`commandLine.popup` は既定の対応に置かず（`progress` と同じく端末の既定の色）、枠線と題は `sign.diagnostic.info` と `sign.diagnostic.warning` と同じ番号にした。同梱の iceberg には、iceberg.vim の dark の側の `DiagnosticSignInfo` と `DiagnosticSignWarn` の文字の色を写した。名前を `popup.` の下に置かないのは、浮かべる窓の色（`popup`）と別に選べるようにするためである。
#387 で、LSP のインレイヒント（6.3 の「インレイヒント」）の文字列の色の名前 `inlayHint` を足した（Neovim の `LspInlayHint`。FR-258）。既定の対応には置かず、`band` と同じく、書いていなければ `nontext` の今の色を引き継ぐ（`internal/ui` の `styleLinks`。Neovim 0.12.5 の `LspInlayHint` は `NonText` へのリンクで、2026-11-22 に `nvim --clean` の `:hi LspInlayHint` で確かめた）。同梱の iceberg には、iceberg.vim の `NonText`（`#242940`）が `Normal` の背景（`#161821`）とのコントラスト比 1.24 で読めないので、オーナーの nvim の設定の `LspInlayHint` の `#8b80a8`（比は 4.85。WCAG の相対輝度で計算した）を書いた。`kind`（型と引数）ごとの名前は置いていない（6.3 の「インレイヒント」の描き方）。

#763 で、折りたたんだ行に出す、隠した行の数（6.7 の「折りたたみ」の `⋯ 23 行`）の色の名前 `fold` を足した（FR-465）。既定の対応にも同梱の iceberg にも置かず、書いていなければ `comment` の今の色を引き継ぐ（`internal/ui` の `styleLinks`）。
#765 で、閉じた行の行番号の列に出す印の色の名前 `fold.mark` を足した（FR-466）。書いていなければ `fold` の今の色を、それも無ければ `comment` の今の色を引き継ぐ。このために、`styleLinks` を、表にある名前まで続けてたどるようにした。

#457 で、構文の色の名前に `tag` と `attribute`（6.1 の `style` の表。FR-331）を足した。既定の対応には置かず、書いていなければ `tag` は `keyword` の、`attribute` は `type` の今の色を引き継ぐ（`internal/ui` の `styleLinks`。Vim 9.1 の `syntax/html.vim` の `htmlTagName` は `htmlStatement` を経て `Statement`、`htmlArg` は `Type` へのリンク）。#457 より前に書いた利用者の配色は 2 つを持たないので、既定の対応に固定の番号を置くと、その配色の中で 2 つだけが端末の 16 色になる（PR #458 のレビューの推奨 1）。同梱の iceberg には、オーナーの nvim で `.tsx` の JSX のタグの名前と属性の名前に出る `#b4be82` と `#a093c7` を書いた。

#626 で、構文の色の名前に `label`（6.1 の `style` の表。FR-404。拡張機能 API 0.39.0）を足した。既定の対応には置かず、`tag` と同じ理由で、書いていなければ `keyword` の今の色を引き継ぐ（`internal/ui` の `styleLinks`。Vim 9.1 の `Label` は `Statement` へのリンクで、2026-12-14 に `vim -Nu NONE` の `:hi Label` で確かめた）。同梱の iceberg には、オーナーの nvim の `@label` の色（`Special` の `#b4be82`）を書いた。

#548 で、markdown の描画の拡張機能（6.13）が Markdown の要素に付ける色の名前を 22 個足した（FR-384。拡張機能 API 0.33.0）。名前は `markdown.` と要素の名前をつないだもの（`markdown.heading1`〜`markdown.heading6`、`markdown.bullet`、`markdown.checkbox.unchecked`、`markdown.checkbox.checked`、`markdown.code`、`markdown.code.text`、`markdown.code.language`、`markdown.code.inline`、`markdown.quote`、`markdown.dash`、`markdown.table.head`、`markdown.table.row`、`markdown.bold`、`markdown.italic`、`markdown.strikethrough`、`markdown.link`、`markdown.url`）で、#548 より前に拡張機能の設定の `colors` に書けた名前（`heading1` など）に `markdown.` を付け、見比べの窓のために `markdown.code` を背景と文字（`markdown.code.text`）に分けた（6.13 の「名前の色で付けられない形」）。名前は公開の契約になるので、拡張機能がいま付けている色の分だけにした（render-markdown.nvim の callout や脚注のグループは、拡張機能が描かないので置かない）。既定は、Vim 9.1 の `syntax/markdown.vim` のリンク先の、暗い背景の 16 色の既定の番号にした（2026-12-04 に `TERM=xterm-256color`、`background=dark`、`t_Co=16` の `:hi` で確かめた。見出しは `Title` の 13 と太字、水平線は `PreProc` の 12、リンクは `Underlined` の 12 と下線）。リンク先が本体の色の名前に当たるもの（引用は `comment`、URL は `number`、チェックボックスは `keyword`、打ち消しは `comment`）は既定の対応に置かず、`tag` と同じく `styleLinks` で引き継ぐ。Vim はコードの中身に色を付けず、区切りの `` ` `` と ```` ``` ```` を `markdownCodeDelimiter`（`Delimiter` を経て `Special`。16 色の 9）で見せる。この拡張機能は区切りを隠すので、色が無いと本文と見分けられない（PR #549 のレビューの推奨 1）。インラインのコード、コードブロックの文字、言語の名前に、区切りの色の 9 の文字の色を置いた。文字の色だけなので、端末の既定の背景の上で、暗い背景と明るい背景のどちらの端末でも端末の 9 番の文字として読める。コードブロックの背景（`markdown.code`）は置かない。16 色の番号の背景の色は端末の配色で決まり、どの番号でも端末によっては文字の色と同じか近い色になるためである。render-markdown.nvim が `Normal` で描く `markdown.bullet` と `markdown.table.row` も既定に無い（色なし）。利用者が #548 より前に書いた配色はこの名前を持たないので、引き継ぐ先の無い名前（見出し、リンク、水平線、テーブルの見出しの行、コード）は既定の 16 色の番号になる（PR #549 のレビューの推奨 2。本体に `Title` と `Underlined` に当たる名前が無い。配色の節に、名前を足す案内を書いた）。同梱の iceberg には、#548 より前に拡張機能が直の色で付けていた、オーナーの nvim の render-markdown.nvim の色を書いた。本体が持つ配色は iceberg（暗い背景）だけなので、明るい背景の配色のコントラスト比は測っていない。本体の既定は端末の 16 色の番号なので、明るい背景の端末ではその端末の色で出る。

#818 で、囲みの操作が足した囲みと消した囲みを一時的に示す色の名前 `surround.add` と `surround.delete` を足した（4.8 の「足した囲みと消した囲みの色付け」。FR-489）。vim-sandwich の `OperatorSandwichAdd` と `OperatorSandwichDelete` に当たる。
既定の対応と同梱の iceberg には置かず、vim-sandwich の既定のリンク先（`DiffAdd` と `DiffDelete`）と同じく、書いていなければ `diff.add` と `diff.delete` の色を引き継ぐ。

#756 で、本体が整形した Markdown の文書（7.2 の「Markdown の整形」。FR-458）に付ける色の名前を 7 個足した（`help.heading`、`help.code`、`help.code.block`、`help.link`、`help.table.head`、`help.strong`、`help.emphasis`）。`popup` の背景の上に出すので、バッファの上に描く `markdown.` の名前とは分けた。既定の `popup` の背景は端末の 16 色の 8 で、`markdown.code.inline` の 9 とのコントラスト比は 1.00、`markdown.heading1` の 13 とは 1.28 しかない（xterm の既定の色を WCAG の相対輝度で計算した）。既定は、見出しを 11 と太字（比は 3.73）、語を 14（3.19）、リンクを下線だけ（文字は `popup` の 15 のままで 4.00）、強調を太字と斜体にした。Windows Terminal の既定の配色（Campbell）では、14 と 8 の比は 2.62 で 3 に届かない。そこで 3 以上になるのは 0（4.31）、11（3.93）、15（4.06）だけで、0 は One Half Light で 1.46、11 は Solarized Light で 2.92 と、明るい背景の配色で 14（順に 3.25、4.86）より読みにくく、15 は `popup` の本文と同じ色で語を見分けられないので、14 のままにした（PR #767 のレビューの推奨 4。配色の値は microsoft/terminal のコミット 852689efb13d7b5097470fdcd13c6c0f24512fe3 の `defaults.json`）。`help.code.block` は `help.code` を、`help.table.head` は `help.heading` を `styleLinks` で引き継ぐ。同梱の iceberg には、`popup` の背景（`#3d425b`）で比が 4.5 以上になる iceberg.vim の色を書いた（見出しは `Title` の `#e2a478`、語は `Special` の `#b4be82`、リンクは `String` の `#89b8c2` と下線）。

```jsonc
{
  "colors": {
    "diagnostic.error": { "fg": "#ff5555", "underline": true },
    "popup.border": { "fg": "#888888" }
  }
}
```

#253 で、配色のまとまりに名前を付けて、設定の `colorscheme` で選べるようにした（FR-125）。
色は、本体の既定の対応（`ui.DefaultTheme`）、選んだ配色、設定の `colors` の順に重ね、どの段も名前ごとの置き換えにする（`internal/editor` の `newRenderer`）。
`colorscheme` を書かなければ、今までどおり既定の対応に `colors` を重ねるだけである。
`:colorscheme` に当たるコマンドと、設定の読み直しは作らない。

- 配色のファイルは、設定の `colors` の値と同じ形（色の名前から属性のオブジェクトへの対応）を最上位に書いた JSONC である。読み方と誤りの扱いは `colors` と同じで、`internal/config` の `LoadColorScheme` が読む
- 配色は、設定ファイルと同じディレクトリの `colors/<名前>.jsonc`、本体に同梱した配色の順に探す。同じ名前なら利用者のファイルを使う。ディレクトリは `config.DefaultPath` のディレクトリ（`$XDG_CONFIG_HOME/vi-imitation/`）で、設定ファイルが symlink でも symlink を辿らず、symlink を置いた側を探す
- 同梱の配色は `internal/config/colors/<名前>.jsonc` に置き、`go:embed` で本体に埋め込む。配色を足すときは、ファイルを 1 つ置くだけでよい。同梱するのは iceberg（iceberg.vim の `colors/iceberg.vim` の暗い背景の色を写したもの。写した元のコミットはファイルの先頭にある）だけである。同梱の配色は配色そのもののファイル（Vim の `colors/<名前>.vim`）だけを出どころにし、同じリポジトリの lightline などのテーマの色は入れない（#255。#253 のオーナーの決定「iceberg.vim の元の色を入れる」による）。lightline に近いステータス行の色は `config.example.jsonc` の `colors` に置く
- 名前に使える文字は英数字と `_` と `-` だけにする（仮）。`/` と `.` を許さないので、名前から設定ディレクトリの外のファイルを指せない
- 誤り（使えない名前、見つからない名前、ファイルの中の読めない色と知らない色の名前）は、設定の誤りと同じく起動後に位置と内容を知らせ、その項目だけを使わない。見つからない名前は設定ファイルの `colorscheme` の位置の誤り（`E185`）にして、配色を使わない。色の名前の検査は `colors` と同じく、`cmd/vi-imitation` が `internal/ui` の `IsStyleName` を `config.AppearanceCheck` で渡す（`internal/config` は同じ層の `internal/ui` を import しない）
- 配色の誤りは、設定ファイルの誤りの後に並べる（最初に出す 1 件は設定ファイルの誤りにする）

`decoration/set` の `style`（6.1）も、この名前で指定する。
段階 2 の 10 個の名前（`comment` など）は、そのまま配色の名前として使う。
前に `syntax.` を付けないことにした（#204。既にある拡張機能の `decoration/set` の名前を変えずに済み、拡張機能 API の版を上げずに済むため）。
表に無い名前の範囲に色を付けない規則（6.1）は変えない。

ステータス行とタブ行は、部品の ID の列で並びを書く（FR-92）。
本体が持つ部品は、ファイルの名前、未保存の印、編集の禁止の印（4.6）、モード、カーソル位置、ファイルの種類などである（仮）。
拡張機能は、宣言ファイルの `contributes.statusline`（5.1）で部品を足し、部品の中身の文字列を通知（仮に `statusline/set`）で送る。
利用者は、本体の部品と拡張機能の部品を、設定の `statusline` と `tabline` で同じく並べる。
並べなかった部品は出さない。

#204 で、設定の `statusline` は `left` と `right` の 2 つの部品の ID の列を持つオブジェクトにした（`{"left": ["mode", "name"], "right": ["ruler"]}`）。
1 つの列に区切りの ID を挟む形（Vim の `%=`）より、左と右に寄せる部品の分け方が読み取りやすいためである。
本体の部品は `mode`、`name`、`modified`、`readonly`、`filetype`、`recording`、`ruler`、`position` で、既定の並びは段階 2 までのステータス行と同じ並びに、名前の後の `readonly` を足したものである（`internal/ui` の `DefaultStatusLine`）。
知らない ID は、設定の誤りとして知らせて使わない。
左の部品が収まらなければ、Vim 9.1 と同じく名前の部品の先頭を `<` で切り、後ろの未保存の印と編集の禁止の印を残す（PR #206 のレビュー。長いパスで FR-87 の印が消えないように）。
拡張機能の部品は #238（#208）で次のとおりにした。

- 部品の ID は、拡張機能の ID と `.` で始め、その後に `.` を含めない（`mrreview.status`）。本体の部品の ID は `.` を含まないので本体の部品と重ならず、最後の `.` より前が拡張機能の ID に決まるので、拡張機能の ID が `.` を含んでも他の拡張機能の部品と重ならない（PR #239 のレビュー）。宣言ファイルの検査（`ext.Manifest.Validate`）で守らせる
- 設定は `.` を含む ID を確かめずに残し、宣言ファイルを読んだ後に `internal/editor` が、どの拡張機能も足していない ID を設定の誤りとして知らせる（設定を読む時点では宣言ファイルを読んでいないため）
- 利用者が並べた部品の拡張機能は、起動の契機を待たずに本体の起動時に起動する（#367 から、最初の画面を描き終えた後。5.2）。`:ext sync` の入れ替え（`exthost.Host.Reload`）で未起動へ戻ったときも起動し直し、部品を送り直させる（5.2。PR #239 のレビュー）。部品の中身は拡張機能が送るまで無く、lualine の部品のように描くたびに問い合わせる形は、キー入力ごとに拡張機能を待つことになるので採らなかった
- 幅が足りなければ、本体の部品より先に拡張機能の部品を幅の広いものから切り詰め（末尾を `>` にする）、足りなければ落とす。名前は末尾の 20 列（仮）までを拡張機能の部品より優先し、それより先は今までどおり先頭を `<` で切る（`ui` の `trimExtSegs`）。1 つの部品の中身は 256 文字（仮）までを持つ。タブの行では、いまのタブの見出しの幅を残す
- 入れ子の待ちの間に溜めた `statusline/set` は、同じ部品の前のものを後のもので置き換えてまとめ、溜めたイベントが上限を超えても捨てない（5.3。最後の更新を捨てると古い中身が出続けるため）
- `statusline/set` の params は、部品の ID（`part`）、中身（`text`）、色の名前（`style`。省ける）である。本体は部品ごとに最後の中身を持ち、空の中身で部品を出さない。改行と制御文字は空白にする（`ext.StatusLineText`）
- 中身はバッファに依らず、どの client のどのバッファのステータス行にも同じものを出す（仮。オーナーの lualine の部品の mrreview の状態とメモリの使用量は、エディタ全体の状態である）
- 色は `statusline` の上に色の名前 `statusline.ext` を重ね、その上に `style` を重ねる。`style` を送るたびに変えられるので、状態に応じた警告の色（lualine の mrreview の drift）も出せる。利用者が部品ごとに色を書く口は無い（色の名前は閉じた一覧のため）
- 拡張機能が異常で終わるか止まったら、その拡張機能の部品の中身を消す（6.7 の表示のデータと同じ）
- 送った拡張機能が宣言していない部品の `statusline/set` は捨てる
- 拡張機能 API の版を 0.5.0 に上げた（`ext.APIVersion` の doc）

タブの行の部品の並びも、設定の `tabline` の `left` と `right` で書けるようにした（#238）。
タブの見出しの並びは部品 `tabs`（`ui.TabLinePartTabs`）で、他の部品を描いた残りの幅を使う。
`tabs` のほかに、ステータス行の本体の部品と拡張機能の部品を並べられる。
`left` も `right` も書かなければ `tabs` だけを左に置き、#215 の見た目と同じになる。
#215 では、タブの行の見出しを本体が決めた形（ファイル名と、未保存の印と編集の禁止の印）で描く。
タブの行をいつ出すかは、設定の `tabline` の `show` で選ぶ（2026-11-19 のオーナーの裁定。#215 のコメント。項目の名前は仮）。

| `tabline.show` の値 | 出す場合 |
|---|---|
| `"always"`（既定） | タブが 1 つでも出す（VS Code に寄せた。Vim の `showtabline=2`） |
| `"multiple"` | タブが 2 つ以上のときだけ出す（Vim の `showtabline` の既定の 1） |

```jsonc
{ "tabline": { "show": "multiple" } }
```

`tabline` は、タブの行の部品の並びを足せるように、`statusline` と同じくオブジェクトにした（並びは #238 で足した。上）。
知らない値と項目は、設定の誤りとして知らせて既定を使う。
画面が 4 行に満たないときは、どちらの値でもタブの行を出さない（バッファの表示領域、ステータス行、コマンドラインの行を 1 行ずつ残すため）。

記号は、印の列の印（6.7 の表の `=>`、`B` など）、枠線の文字、編集の禁止の印など、本体が描く記号の文字の対応である（FR-93）。
設定の `symbols` で名前ごとに上書きする。
既定は段階 2 までと同じく ASCII にする（6.7。端末の文字幅の設定で列がずれないようにするため）。
#204 で、記号の名前は、印の列の印は色の名前と同じ（`sign.breakpoint` など）、編集の禁止の印は `readonly`（既定は `[RO]`）、未保存の印は `modified`（既定は `[+]`）、浮かべる窓の枠線は `popup.border` にした。
枠線は 8 文字（左上、上、右上、右、右下、下、左下、左。Neovim の `border` の配列と同じ並び）の 1 つの文字列で書き、既定は空（枠線なし。段階 2 までと同じ見た目）である。
印は表示幅が 1 か 2、枠線の文字は表示幅が 1 で、守らない値は設定の誤りとして使わない（`internal/ui` の `CheckSymbol`）。
#300 で、長い行を折り返したときに続きの見た目の行の頭に付ける記号 `lineWrap.showBreak`（Vim の `'showbreak'`。6.7 の「行の折り返し」）を足した。既定は空（付けない。Vim と Neovim の既定と同じ）で、色は `nontext` である。
#328 で、空白の記号（6.7 の「空白の記号」。FR-170）の `whitespace.tab`、`whitespace.space`、`whitespace.lead`、`whitespace.trail`、`whitespace.nbsp`、`whitespace.eol` を足した（Vim の `'listchars'` の `tab`、`space`、`lead`、`trail`、`nbsp`、`eol`）。
既定は Neovim 0.12.5 の `'listchars'` の既定（`tab:> ,trail:-,nbsp:+`）と同じで、ほかの 3 つは空（描かない）である。
値は Vim と同じく幅 1 の文字だけにし、`whitespace.tab` は空か 2 文字か 3 文字、ほかは空か 1 文字にする（2026-11-21 に nvim 0.12.5 で、`tab:>` と `tab:<-->` と `trail:--` が `E1511`、`eol:全` が `E1512` になることを確かめた）。
`'listchars'` の項目のうち、`multispace`、`leadmultispace`、`extends`、`precedes`、`conceal` は持たない（要件定義の FR-170 の注）。
`'listchars'` と違い、`symbols` の値は名前ごとの上書きなので、書かない名前は既定の値のままである。Vim の `:set listchars=...` のように書かない項目を無くすには、空の値を書く。
#340 で、画面の右下の進み具合（6.7 の「進み具合の表示」）の行の右の端に付ける印 `progress.running`（既定は `...`）と `progress.done`（既定は `done`）を足した（fidget.nvim の `progress_icon` と `done_icon`）。
fidget.nvim の既定（回る点と `✔`）は ASCII でなく、回る印は時間ごとの描き直しが要るので、既定は ASCII の文字列にした。任意の文字列を書け、空なら付けない。同梱の `config.example.jsonc` では `progress.done` を `✔` にしている。
PR #345 のレビューの推奨 2 で、失敗して終わったものの印 `progress.failed`（既定は `failed`。同梱の `config.example.jsonc` では `✘`）を足した。
#348 で、右端のスクロールバー（6.7 の「スクロールバー」）の印 `scrollbar.diagnostic.error`、`scrollbar.diagnostic.warning`、`scrollbar.diagnostic.info`、`scrollbar.diagnostic.hint`（既定は `E`、`W`、`I`、`H`）と `scrollbar.search`（既定は `=`）を足した。
既定は nvim-scrollview の既定（診断は印の列の記号が無ければ `E`、`W`、`I`、`H`。検索の一致は、1 つの印に当たる行が 1 つのときの `=`）に合わせた。nvim-scrollview は印に当たる行の数で記号を替えられる（検索の一致の既定は `=`、`=`、`≡`）が、本体の記号は 1 つにした。
値は空か表示幅が 1 の文字 1 つで、空ならその種類の印を描かない（1 列のセルに描くため。`CheckSymbol`）。同梱の `config.example.jsonc` では、診断の印を印の列と同じ記号にしている。
#765 で、閉じた行の行番号の列に出す折りたたみの印（6.7 の「折りたたみ」。FR-466）`fold.mark` を足した。既定の `▸`（U+25B8）はオーナーの決め（#762）で、既定の記号のうち、これだけが ASCII でない。Unicode の East Asian Width が N（曖昧でない）なので、曖昧な文字を 2 列で描く端末でも列はずれない。値はスクロールバーの印と同じく、空か表示幅が 1 の文字 1 つで、空なら印を描かず、押す場所も無くなる。
#359 で、画面の上のポップアップのコマンドライン（7.4 の「画面の上のポップアップ」）の枠の題 `commandLine.title.command`、`commandLine.title.searchForward`、`commandLine.title.searchBackward`（既定は `Cmdline`、`Search forward`、`Search backward`）を足した。
noice.nvim の題（`Cmdline` と `Search`）と同じく入力の種類の名前を出し、noice.nvim が入力の行の頭の Nerd Font の印（下と上の矢印）で見分ける前方と後方は、題の文字で見分ける。任意の文字列を書け、空なら題を出さない。同梱の `config.example.jsonc` では、noice.nvim の印を題の前に付けている。
枠線は、浮かべる窓と同じ `popup.border` で描き（noice.nvim は常に `rounded` の枠線を描く）、空（本体の既定）なら ASCII の枠線（`+`、`-`、`|`）で描く。
枠の中の色 `commandLine.popup` は noice.nvim と同じく既定では本文と同じなので、浮かべる窓のように枠線を描かないと、枠と本文を見分けられないためである（PR #362 のレビューの推奨 1）。
背景の色でなく枠線で見分けるので、端末の背景の明暗を前提にしない（PR #351 のスクロールバーのつまみの既定を反転にしたのと同じ考え方）。

#295 で、一覧と木の項目のファイルの種類のアイコン（1.4 の「項目のアイコン」。FR-152）の表を、設定の `icons` で書き換えられるようにした。
記号と違い、既定は ASCII にせず、Nerd Font のグリフで出す（#295 のオーナーの決め）。
Nerd Font の入っていない環境では、`icons.show`（7.3 の設定の表）を false にする。

```jsonc
{
  "icons": {
    "show": true,
    "directory": { "text": "D", "fg": "#73cef4" },
    "fileTypes": { "go": { "text": "G", "fg": "#00add8" } }
  }
}
```

`text` は、ふつう Nerd Font のグリフを、JSON の `\u` の書き方か文字そのもので書く（上の例は、どの端末でも読めるように ASCII にした）。
JSON の `\u` の後の 16 進は 4 桁なので、U+FFFF より大きいグリフ（既定の表の `cs`、`dockerfile`、`r`、`text`、`xml` と、Nerd Font の `md-` の多く）は、サロゲートの組（U+F0868 なら、`\u` の後に `db82` を書いたものと、`\u` の後に `dc68` を書いたものを並べる）か、文字そのもので書く。
`\u` の後に 5 桁の `f0868` を書くと、U+F086 と `8` の 2 文字になるので、1 つの文字でないものとして誤りにする（PR #305 のレビューの推奨 3）。

- アイコンの名前は、`directory`（閉じたディレクトリ）、`directoryOpen`（開いたディレクトリ）、`file`（種類の分からないファイル）と、`fileTypes` の下のファイルの種類の名前である。ファイルの種類の名前は、設定の `fileTypes` の値と同じ名前（`go`、`python` など）で、表に無い種類も書ける
- 1 つのアイコンは、文字列 `text` と、`colors` と同じ書き方の属性（`fg`、`bg`、`sp`、`bold` など）を持つ
- 既定の表の上に名前ごとに置き換え、既定の文字と色を混ぜない（`colors` と同じ規則。`ui.Icons.With`）。このため `text` は必ず書き、無いアイコンは設定の誤りにして使わない
- 色は、窓の色（`popup`、カーソルの行は `popup.selected`）の上に重ねる（項目のほかの色と同じ）。配色（`colorscheme`）はアイコンの色を変えない。アイコンの色の名前は `colors` と配色のファイルに書けないので、配色とアイコンの色が同じ名前で重なることは無い
- `text` は 1 つの文字（後に続く結合文字を含む）で、表示幅が 1 か 2 で、タブと制御文字でないものにする（`ui.CheckIcon`）。守らないアイコンは、設定の誤りとして位置と内容を知らせて使わない。幅 2 のアイコンを書くと、アイコンの列の幅が 2 になり、どの行も列の幅まで空白で埋める（1.4 の「項目のアイコン」）
- 知らない項目と空のファイルの種類の名前は、設定の誤りにする
- `show` は設定の表の項目 `icons.show` で、ほかの項目と同じ段に書く。設定の表の項目の最上位の段は既存の項目と重ねない決まり（7.3）だが、出すかどうかと表の項目を同じ所に書けるように、`icons` だけは `internal/config` の `source.icons` が `show` を設定の表の項目として読む
