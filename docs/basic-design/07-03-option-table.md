[基本設計](../basic-design.md) / 7. 設定

### 7.3 設定の表と実行中の変更

設定の項目は、1 つの表で定義する（FR-131、#264）。
設定ファイルの読み込みと、実行中に設定を変えるコマンドと読むコマンドは、どれもその表を使う。
Ex コマンドには、正規の名前のコマンドと、それを呼ぶ別名を分けて持つ（FR-132、FR-133）。
特定の設定のためだけの分岐は入れず、項目の範囲と型で決まる規則だけで動かす。

#### 設定の表

表の各行は、正規の名前、型（真偽、整数、文字列）、値を適用する範囲（エディタ全体か、バッファごとか）、既定値を持つ。
行の型は `internal/option` の `Def` で、表は `option.Defs` が返す。
正規の名前は、点で区切った camelCase で、何の設定かが名前で分かるものにする。
Vim の短い名前（`number`）は、何の設定かが名前で分からないので、正規の名前にしない。
Vim の名前は、`:set` の別名（[「別名の表と `:set`」](#別名の表と-set)）でだけ受け付ける。

| 正規の名前 | 型 | 範囲 | 既定値 | `:set` で受け付ける Vim の名前 | 内容 |
|---|---|---|---|---|---|
| `filetype` | 文字列 | バッファごと | 空 | `filetype` | バッファのファイルの種類 |
| `lineNumber.show` | 真偽 | エディタ全体 | `false` | `number` | バッファの表示領域の左に行番号の列を出すか（FR-135、#268） |
| `lineNumber.minWidth` | 整数（1 から 20） | エディタ全体 | `4` | `numberwidth` | 行番号の列の最小の列数（FR-136、#268） |
| `lineWrap.enabled` | 真偽 | エディタ全体 | `false` | `wrap` | 長い行を本文の幅で折り返して描くか（FR-156、#300） |
| `lineWrap.wordBreak` | 真偽 | エディタ全体 | `false` | `linebreak` | 行を折り返すとき、欧文の単語の切れ目と禁則で決めた位置で切るか（FR-385） |
| `whitespace.show` | 真偽 | エディタ全体 | `false` | `list` | タブ文字、空白、ノーブレークスペース、行末を記号で描くか（FR-170、#328） |
| `scroll.margin` | 整数（0 から 9999） | エディタ全体 | `0` | `scrolloff`、`so` | カーソルの行の上と下に残す余白の行数（FR-174、#337） |
| `scroll.sideMargin` | 整数（0 から 9999） | エディタ全体 | `0` | `sidescrolloff`、`siso` | 行を折り返さないとき、カーソルの左と右に残す余白の列数（FR-174、#337） |
| `search.highlight` | 真偽 | エディタ全体 | `false` | `hlsearch` | 直前の検索のパターンの一致に色を付けるか（FR-137、#275） |
| `search.ignoreCase` | 真偽 | エディタ全体 | `false` | `ignorecase`、`ic` | 検索のパターンの一致で、大文字と小文字を区別しないか（FR-474、#812） |
| `search.smartCase` | 真偽 | エディタ全体 | `false` | `smartcase`、`scs` | `search.ignoreCase` が真のとき、パターンに大文字があれば区別するか（FR-474、#812） |
| `search.incrementalTimeoutMs` | 整数（1 から 10000） | エディタ全体 | `500` | 無し | `/` と `?` でパターンを打つたびに行う検索を、打ち切るまでのミリ秒（FR-153、#296） |
| `search.showCount` | 真偽 | エディタ全体 | `false` | 無し | 検索で動いたとき、メッセージの行の右に一致の件数を出すか（FR-167、#320） |
| `yank.highlightMs` | 整数（0 から 10000） | エディタ全体 | `0` | 無し | 本体の `y` でヤンクした範囲に色を付けておくミリ秒。0 なら付けない（FR-140、#283） |
| `surround.highlightMs` | 整数（0 から 10000） | エディタ全体 | `200` | 無し | 囲みの操作（`sa`、`sd`、`sr`）が足した囲みと消した囲みを、色で示しておくミリ秒。0 なら示さない（FR-489、#818） |
| `preview.minWindowWidth` | 整数（0 から 10000） | エディタ全体 | `100` | 無し | 項目のプレビューを出す窓の幅の境目（FR-149、#288） |
| `preview.widthPercent` | 整数（1 から 99） | エディタ全体 | `60` | 無し | 窓の幅のうち、プレビューに使う百分率（#288） |
| `preview.windowWidthPercent` | 整数（10 から 100） | エディタ全体 | `90` | 無し | プレビューを出すとき、開いた client の画面の幅のうち、中央のポップアップの窓に使う百分率（#288） |
| `icons.show` | 真偽 | エディタ全体 | `true` | 無し | 一覧と木の、ファイルかディレクトリを指す項目の前に、ファイルの種類のアイコンを付けるか（FR-152、#295） |
| `indent.useSpaces` | 真偽 | バッファごと | `false` | `expandtab`、`et` | 字下げをスペースで作るか（FR-160、#318） |
| `indent.width` | 整数（0 から 9999） | バッファごと | `8` | `shiftwidth`、`sw` | 字下げの 1 段の幅。0 なら `tab.width` の値（FR-160、#318） |
| `tab.width` | 整数（1 から 9999） | バッファごと | `8` | `tabstop`、`ts` | タブ文字の表示幅（FR-161、#318） |
| `indent.auto` | 真偽 | バッファごと | `false` | `autoindent`、`ai` | 自動インデントを行うか（FR-162、#318） |
| `editorConfig.enabled` | 真偽 | エディタ全体 | `true` | 無し | 開いたファイルに当たる `.editorconfig` を読むか（FR-164、#318） |
| `undo.persist` | 真偽 | エディタ全体 | `false` | `undofile`、`udf` | ファイルのアンドゥの履歴を、状態の置き場に残すか（FR-165、#319） |
| `cursor.restore` | 真偽 | エディタ全体 | `false` | 無し | ファイルを閉じたときのカーソルの位置を残し、開くときに戻すか（FR-166、#319） |
| `comment.string` | 文字列（空か、`%s` を含む） | バッファごと | 空 | `commentstring`、`cms` | 行のコメントの形。`%s` の前と後ろが記号になる（FR-169、#327） |
| `cursorHold.delayMs` | 整数（0 から 60000） | エディタ全体 | `4000` | 無し | 利用者がキーを打たない時間がこの長さに達したら、カーソルが止まったとするミリ秒（FR-171、#329） |
| `diagnostic.popup` | 真偽 | エディタ全体 | `false` | 無し | カーソルが止まったとき、カーソルの行の診断を、カーソルの近くの浮かべた窓に出すか（FR-171、#329） |
| `progress.show` | 真偽 | エディタ全体 | `true` | 無し | 拡張機能の進み具合を、編集の client の画面の右下に重ねて出すか（FR-178、#340） |
| `progress.doneMs` | 整数（0 から 60000） | エディタ全体 | `3000` | 無し | 終わった進み具合を出しておくミリ秒。0 なら終わったらすぐに消す（FR-178、#340） |
| `mouse.enabled` | 真偽 | エディタ全体 | `false` | 無し | マウスを使うか（FR-180、#343） |
| `mouse.scrollLines` | 整数（0 から 9999） | エディタ全体 | `3` | 無し | ホイールを 1 回回したときに表示領域を送る行数。0 なら縦に送らない（FR-182、#343） |
| `mouse.scrollColumns` | 整数（0 から 9999） | エディタ全体 | `6` | 無し | 行を折り返さないとき、ホイールを 1 回傾けると表示領域を送る列数。0 なら横に送らない（FR-182、#343） |
| `scrollbar.show` | 真偽 | エディタ全体 | `false` | 無し | 表示領域の右端の列に、スクロールバーと印を出すか（FR-186、#348） |
| `scrollbar.currentOnly` | 真偽 | エディタ全体 | `false` | 無し | スクロールバーを、操作中の client の画面にだけ出すか（FR-186、#348） |
| `scrollbar.marks` | 文字列 | エディタ全体 | `diagnostic,search` | 無し | スクロールバーに出す印の種類の名前をコンマで区切ったもの（FR-187、#348） |
| `scrollbar.excludedFileTypes` | 文字列 | エディタ全体 | 空 | 無し | スクロールバーを出さないバッファのファイルの種類をコンマで区切ったもの（FR-186、#348） |
| `commandLine.completeMode` | 文字列（`full`、`longest`、`noselect` の語の列） | エディタ全体 | `full` | `wildmode` | コマンドラインの `<Tab>` の補い方（FR-196、#350） |
| `commandLine.completeIgnoreCase` | 真偽 | エディタ全体 | `false` | `wildignorecase` | コマンドラインの補完で、ファイルとディレクトリの名前の大文字と小文字を区別しないか（FR-196、#350） |
| `commandLine.popup` | 真偽 | エディタ全体 | `false` | 無し | コマンドラインと検索の入力を、最後の行の代わりに画面の上の中央のポップアップに描くか（FR-215、#359） |
| `commandLine.historySize` | 整数（0 から 10000） | エディタ全体 | `200` | `history`、`hi` | コマンドラインと検索の入力の履歴に残す件数の上限。0 なら残さない（FR-448、#733） |
| `commandLine.historyPersist` | 真偽 | エディタ全体 | `true` | 無し | コマンドラインと検索の入力の履歴を、エディタを終えた後も状態の置き場に残すか（FR-449、#734） |
| `completionMenu.height` | 整数（0 から 9999） | エディタ全体 | `0` | `pumheight` | 補完の候補の一覧に出す行数の上限。0 なら画面に収まるだけ出す（FR-197、#350） |
| `intro.show` | 真偽 | エディタ全体 | `true` | 無し | 引数なしで起動したときに起動の案内を出すか（FR-206、#355） |
| `quitAll.allClients` | 真偽 | エディタ全体 | `false` | 無し | `:qa`、`:wqa`、`:xa` の範囲を、server に繋いだすべての編集の client に広げるか（FR-399、#603） |

`completion.` で始まるインサートモードの補完の設定も、同じ表の項目である。
名前と既定値は、基本設計 6.3「インサートモードの補完の設定」にある。

それぞれの項目が変える機能は、次の節で定める。

| 項目 | 節 |
|---|---|
| `filetype` | 基本設計 6.7「ファイルの種類の判定」 |
| `lineNumber.show`、`lineNumber.minWidth` | 基本設計 6.7「行番号の列」 |
| `lineWrap.enabled` | 基本設計 6.7「行の折り返し」 |
| `lineWrap.wordBreak` | 基本設計 6.7「単語の切れ目と禁則」 |
| `whitespace.show` | 基本設計 6.7「空白の記号」 |
| `scroll.margin`、`scroll.sideMargin` | 基本設計 6.7「スクロールと余白」 |
| `search.highlight` | 基本設計 6.7「検索の一致の色付け」 |
| `search.ignoreCase`、`search.smartCase` | 基本設計 6.7「大文字と小文字の区別」 |
| `search.incrementalTimeoutMs` | 基本設計 6.7「打つたびの検索」 |
| `search.showCount` | 基本設計 6.7「検索の一致の件数」 |
| `yank.highlightMs` | 基本設計 6.7「一時的な色付け」 |
| `surround.highlightMs` | 基本設計 4.8「足した囲みと消した囲みの色付け」 |
| `preview.*` の 3 つ | 基本設計 1.4「項目のプレビュー」 |
| `icons.show` | 基本設計 1.4「項目のアイコン」 |
| `indent.*` の 3 つ | 基本設計 3.2「字下げと自動インデント」 |
| `tab.width` | 基本設計 6.7「タブ文字の表示幅」 |
| `editorConfig.enabled` | [「バッファごとの項目の初めの値」](#バッファごとの項目の初めの値) |
| `undo.persist`、`cursor.restore` | 基本設計 4.10「アンドゥの履歴、カーソルの位置、入力の履歴の保存」 |
| `comment.string` | 基本設計 3.3「コメントの切り替え」 |
| `cursorHold.delayMs` | 基本設計 6.7「カーソルが止まった契機」 |
| `diagnostic.popup` | 基本設計 6.7「診断のポップアップ」 |
| `progress.show`、`progress.doneMs` | 基本設計 6.7「進み具合の表示」 |
| `mouse.enabled`、`mouse.scrollLines`、`mouse.scrollColumns` | 基本設計 3.4「マウス」 |
| `scrollbar.*` の 4 つ | 基本設計 6.7「スクロールバー」 |
| `commandLine.completeMode`、`commandLine.completeIgnoreCase`、`completionMenu.height` | 基本設計 7.4「コマンドラインの補完」 |
| `commandLine.popup` | 基本設計 7.4「画面の上のポップアップ」 |
| `commandLine.historySize`、`commandLine.historyPersist` | 基本設計 7.4「入力の履歴」 |
| `intro.show` | 基本設計 7.2「起動の案内」 |
| `quitAll.allClients` | 基本設計 1.2「server と client」 |

次の項目の値は、使う側が表の時点で読む。

| 時点 | 項目 |
|---|---|
| 描くたび | `scroll.margin`、`scroll.sideMargin`、`mouse.enabled`、`scrollbar.show`、`commandLine.popup`、`completionMenu.height`、`intro.show` |
| スクロールの操作とプレビューのスクロールのたび | `scroll.margin` |
| ホイールで横に送るたび | `scroll.sideMargin` |
| 検索のパターンを使うたび | `search.ignoreCase`、`search.smartCase` |
| 検索するたび | `search.showCount` |
| 一覧を作り直すとき | `icons.show` |
| キーを打つたび | `cursorHold.delayMs` |
| ホイールの出来事のたび | `mouse.scrollLines`、`mouse.scrollColumns` |
| 補完の `<Tab>` を打つたびと、`<S-Tab>` で補い始めるとき | `commandLine.completeMode` |
| 補完の候補を集めるたび | `commandLine.completeIgnoreCase` |
| 履歴に積むたびと、`<Up>` と `<Down>` でたどるたび | `commandLine.historySize` |
| server を起動して最初のバッファを作るときと、server を終えるとき | `commandLine.historyPersist`、`commandLine.historySize` |
| バッファを開くとき、`:e` で開き直すとき、名前の無いバッファに `:w ファイル` で名前を付けたとき | `editorConfig.enabled` |
| ファイルを保存するときと開くとき | `undo.persist` |
| ファイルを閉じるとき（server を終えるときを含む）と開くとき | `cursor.restore` |
| `:qa` などのコマンドを実行するたび | `quitAll.allClients` |

同梱の `config.example.jsonc` で、既定値と違う値を書く項目は次のとおりである。

| 項目 | 設定の例の値 |
|---|---|
| `lineNumber.show`、`lineWrap.enabled`、`lineWrap.wordBreak`、`whitespace.show` | `true` |
| `lineNumber.minWidth` | `5` |
| `scroll.margin`、`scroll.sideMargin` | `5`、`8`（オーナーの nvim と同じ） |
| `search.highlight`、`search.showCount` | `true` |
| `search.ignoreCase`、`search.smartCase` | `true`（オーナーの nvim と同じ） |
| `yank.highlightMs` | `300`（オーナーの nvim と同じ） |
| `indent.useSpaces`、`indent.auto` | `true` |
| `indent.width`、`tab.width` | `4` |
| `undo.persist`、`cursor.restore` | `true` |
| `cursorHold.delayMs` | `100`（オーナーの nvim と同じ） |
| `diagnostic.popup` | `true` |
| `mouse.enabled` | `true`（オーナーの nvim の `mouse=a` に当たる） |
| `scrollbar.show`、`scrollbar.currentOnly` | `true` |
| `commandLine.completeMode` | `longest:full,full`（オーナーの nvim と同じ） |
| `commandLine.completeIgnoreCase` | `true` |
| `commandLine.popup` | `true`（オーナーの nvim の noice.nvim の `cmdline_popup` と `command_palette` と同じ） |
| `completionMenu.height` | `12`（オーナーの nvim と同じ） |

`intro.show` を偽にする書き方と、`quitAll.allClients` を真にする書き方は、設定の例にコメントで示す。
`progress.show` は、設定の例にも既定と同じ `true` を書く。

既定値、範囲、名前を決めた理由は、機能ごとに次のとおりである。

`filetype` は、Vim と同じ名前のまま正規の名前にした。
何の設定かが名前で分かり、ステータス行の部品の名前（基本設計 7.1「見た目の設定」）とも同じだからである。

行番号の列は、Vim と同じく、既定では出さない。
`lineNumber.minWidth` の範囲は、Vim の `'numberwidth'` と同じである。

長い行は、既定では折り返さない（#300）。
Vim と Neovim の既定は、折り返す。
`lineWrap.wordBreak` の既定は、Vim と Neovim と同じく、文字の切れ目で切る値である。
`lineWrap.enabled` が偽なら、本体は `lineWrap.wordBreak` の値を使わない。
プレビューの中身も、`lineWrap.wordBreak` の値で切る。

空白の記号は、Vim と Neovim と同じく、既定では描かない。
Vim の `'list'` は窓ごとの設定だが、本体には窓が無いので、`whitespace.show` の範囲はエディタ全体にした。
同じく窓ごとの `'number'` と `'wrap'` に当たる `lineNumber.show` と `lineWrap.enabled` も、エディタ全体である。
記号の名前（基本設計 7.1「見た目の設定」）も `whitespace.` の下に置き、設定と記号が同じ機能のものだと名前で分かるようにした。

余白の既定は、Vim 9.1 と Neovim 0.12.5 と同じく 0 である。
`scroll.margin` は、行を折り返すときは見た目の行で数える。
Vim の `'scrolloff'` は窓ごとにも持てるが、`lineWrap.enabled` と同じく、範囲をエディタ全体にした。
Vim に上限は無いが、`indent.width` と同じ 9999 を上限にした。

検索の一致の色は、Vim と同じく、既定では付けない。
大文字と小文字も、Vim と同じく、既定では区別する。
`*` と `#` が決めたパターンでは、`search.smartCase` を見ない（FR-476）。

打つたびの検索は、`search.incrementalTimeoutMs` の時間を超えたら、その回は一致を出さない。
既定の 500 は、Vim 9.1 の `'incsearch'` が検索を約 0.5 秒で打ち切る（`:help 'incsearch'`）のに合わせた。
Vim の `'redrawtime'`（既定 2000）は、`'hlsearch'` の色付けなどの上限で、打つたびの検索には使わない。
このことは、2026-11-20 に Vim 9.1 の `:set redrawtime?` と `:help 'redrawtime'` で確かめた。
打つたびの検索をしない設定は持たない（#296）ので、下限は 0 でなく 1 にした。
Vim には、`'incsearch'` が検索を打ち切る時間を変える設定が無いので、`:set` の別名も無い。

一致の件数は、既定では出さない。
Vim 9.1 も、`'shortmess'` の既定に `S` があるので出さない。
オーナーの nvim は、Neovim の既定のまま出している。
`'shortmess'` は多くのフラグをまとめた設定なので、`search.showCount` と `intro.show` に `:set` の別名は作らない。

`yank.highlightMs` の名前は、`checkIntervalMs` と `syncTimeoutMs` にそろえて、単位を最後に付けた。
既定は、行番号と検索の一致の色付けと同じく、Vim に無い表示を出さない `0` にした。
Vim にこの設定は無い。

`surround.highlightMs` の既定は、vim-sandwich の `hi_duration` の既定と同じにした（#818）。
Vim に無い表示を既定で出すのは、囲みの操作の全体が vim-sandwich の既定の動作に合わせてあるからである。

`preview.*` の既定は、fzf-lua の値と同じである。

- `preview.minWindowWidth` は、`flip_columns` の既定と同じである。窓の幅がこの列数を超えるときに限り、プレビューを出す。
- `preview.widthPercent` は、`winopts.preview.horizontal` の既定（`right:60%`）と同じである。
- `preview.windowWidthPercent` は、オーナーの nvim の `winopts.width`（0.9）と同じである。

端末多重化ソフトのポップアップに出すときも、`preview.windowWidthPercent` の幅でポップアップを開く。
分割したペインでは、この値を読まない。
名前は、何の窓の何の値かが分かるように、窓の幅の境目（`minWindowWidth`）、プレビューの割合（`widthPercent`）、窓の割合（`windowWidthPercent`）とした。
fzf-lua の `flip_columns` は、何を反転するのかが名前から分からないので使わなかった。

`icons.show` の既定は、アイコンを付ける値にした（#295）。
アイコンの表は、設定の `icons` のほかの項目で書き換える（基本設計 7.1「見た目の設定」）。

字下げの既定は、Vim と同じく、タブ文字で作る値である。
`indent.width` が 0 のときの動作は、Vim の `shiftwidth=0` と同じである。
Vim の `'shiftwidth'` に上限は無いが、`tab.width` と同じ 9999 を上限にした。
`tab.width` の範囲は、Vim の `'tabstop'` と同じである。
2026-11-21 に、Vim 9.1 と Neovim 0.12.5 の `:set ts=0` が `E487`、`:set ts=10000` が `E474` になることを確かめた。
自動インデントは、Vim と同じく既定では行わない。
Neovim の既定は、行う。
インデントの文字と幅の名前は `indent.` の下に置いた。
タブ文字の表示幅は、行の途中のタブ文字にも使い、字下げに限らないので、`tab.` の下に置いた。

`.editorconfig` は、Neovim 0.12.5 の `g:editorconfig` と同じく、既定で読む。
Vim 9.1 は、同梱の editorconfig のプラグインを `:packadd` するまで読まない。
`editorConfig.enabled` を変えた後は、その後に開くか、`:e` で開き直すか、`:w ファイル` で名前を付けたバッファから、新しい値に従う。

アンドゥの履歴は、Vim と同じく、既定では残さない。
残すときは、保存するときに状態の置き場へ書き、開くときに読み戻す。
カーソルの位置も、Vim と同じく、既定では戻さない。
Vim は `defaults.vim` を読んだときに限り、設定でなく自動コマンドで戻す。
`cursor.restore` には Vim の名前が無いので、`:set` では受け付けない。

`comment.string` の既定は、Neovim 0.12.5 と同じく空である。
Vim 9.1 の既定は `/* %s */` だが、Vim に既定の `gc` は無い。
判定できるファイルの種類の値は、本体のファイルの種類ごとの既定（[「バッファごとの項目の初めの値」](#バッファごとの項目の初めの値)の段 3）に持つ。
空でなく `%s` を含まない値は、表の欄 `option.Def.Contains` で断る。
`:set` と `:option.set` の誤りは `E537` で、Vim 9.1 と Neovim 0.12.5 の `:set cms=//` と同じ番号である。

`cursorHold.delayMs` の既定と下限は、Vim と Neovim の `'updatetime'` と同じである。
2026-11-21 に、Neovim 0.12.5 の `:set ut=0` を受け付け、`:set ut=-1` が `E487` になることを確かめた。
上限は 1 分にした。
`'updatetime'` の別名は、`:set` に無い。
時間を待つ仕組みは診断に限らないので、名前を `cursorHold.` の下に置いた。
「止まってから時間が経った」という契機は、Vim の `CursorHold` と `CursorHoldI` に当たり、どちらも `'updatetime'` で動く。
表示の変化を拡張機能に知らせる通知は、この契機を使わず、この時間も使わない（基本設計 6.7「カーソルが止まった契機」）。

診断のポップアップは、Vim と Neovim と同じく、既定では出さない。
`diagnostic.popup` が真なら、メッセージの行に診断の本文を出さない。

進み具合を既定で出す理由は、基本設計 6.7「進み具合の表示」にある。
`progress.doneMs` の既定は、fidget.nvim の `done_ttl` の既定（3 秒）と同じである。
上限は、`cursorHold.delayMs` と同じ 1 分にした。
Vim と Neovim に、進み具合に当たる設定は無い。

マウスは、Vim 9.1 と同じく、既定では使わない。
Neovim 0.12.5 の `'mouse'` の既定は、`nvi` である。
`mouse.enabled` が真なら、本体は client の端末にマウスの報告を求める。
Vim の `'mouse'` はモードのフラグの文字列で、`:set mouse=a` を真偽に対応付けられないので、`:set` の別名は作らない。
`mouse.scrollLines` と `mouse.scrollColumns` の既定は、Neovim 0.12.5 の `'mousescroll'` の `ver:3` と `hor:6` と同じである。
Neovim は 1 つの設定に 2 つの値を持つが、本体は行と列の 2 つの項目に分けた。

スクロールバーは、Vim と Neovim と同じく、既定では出さない（#317）。
項目の名前は、nvim-scrollview の設定の名前を camelCase にして `scrollbar.` の下に置いた。

| 項目 | nvim-scrollview の設定 | nvim-scrollview の既定との違い |
|---|---|---|
| `scrollbar.currentOnly` | `current_only` | 同じ |
| `scrollbar.marks` | `signs_on_startup` | nvim-scrollview の既定は、本体の既定に `marks` を足したもの |
| `scrollbar.excludedFileTypes` | `excluded_filetypes` | 同じ（空） |

`signs_on_startup` に当たる項目は、起動の後に変えた値も使うので、名前を `marks` にした。
`scrollbar.marks` の既定は、オーナーの nvim と同じである。
本体に無い種類の印の名前は、読み飛ばす。
設定の表の型は真偽、整数、文字列だけなので、名前の並びは、Vim の `'listchars'` などと同じく、コンマで区切った文字列にした。

`commandLine.completeMode` の書き方と既定は、Vim の `'wildmode'` と同じである。
語の列として読めない値は、表の欄 `option.Def.Words` で断る。
`:set` と `:option.set` の誤りは `E474` で、Neovim 0.12.5 の `:set wildmode=foo` と同じ番号である。
`commandLine.completeIgnoreCase` の既定は、Vim と同じく、大文字と小文字を区別する値である。
`completionMenu.height` の既定は、Vim と同じく、画面に収まるだけ出す 0 である。
補い方と、大文字と小文字の区別は、コマンドラインの補完の設定なので `commandLine.` の下に置いた。
`commandLine` は、設定の `keymap` のモードの名前と同じである。
一覧の高さは、インサートモードの補完の一覧も同じ上限を使うので、`completionMenu.` の下に置いた。
Vim の `'pumheight'` も、両方の一覧に使う上限である。
この 3 つの項目の `:set` の別名は、長い名前（`wildmode`、`wildignorecase`、`pumheight`）だけを受け付ける。
オーナーの nvim の設定が、長い名前で書いてあるためである。

`commandLine.popup` の既定は、Vim と Neovim と同じく、最後の行に描く値である。
描く場所を選ぶ真偽なので、`diagnostic.popup` と同じ `popup` の名前にした。
検索の入力も同じ場所に描くが、検索はコマンドラインの行の編集を使う（`internal/command` の `cmdlineKey`）ので、名前を分けていない。
Vim と Neovim に対応する設定は無いので、`:set` の別名は作らない。

`commandLine.historySize` は、コマンドラインと検索の履歴のそれぞれの上限である。
範囲は、Vim の `'history'` と同じである。
既定は、Vim に同梱の `defaults.vim` と同じ値にした（#733）。
Vim 9.1 の `-u NONE` は 50、Neovim 0.12.5 は 10000 である。
上限を下げたときに溢れた分は、古いほうから捨てる。
`commandLine.popup` と同じ理由で、検索の名前を分けていない。

`commandLine.historyPersist` の既定は、Vim 9.1 の `'viminfo'` と Neovim 0.12.5 の `'shada'` の既定と同じく、残す値である（#734）。
偽なら、`state.json`（基本設計 4.10「入力の履歴」）を読みも書きもしない。
名前は、`commandLine.historySize` と並べ、`undo.persist` にそろえて `persist` を使った。
`'viminfo'` と `'shada'` は、履歴のほかに印やレジスターなども決める別の形の設定なので、`:set` の別名は作らない。

起動の案内は、Vim と Neovim と同じく、既定で出す。
`intro.show` の偽を一度読んだら、その後に真へ戻しても出さない。
`:intro` は、この値によらず案内を出す。
出すかの真偽なので、`progress.show` と `scrollbar.show` にそろえて `show` の名前にした。
この項目は、Vim の `'shortmess'` の `I` に当たる。

`quitAll.allClients` の既定では、`:qa` などは、コマンドを実行した client のタブだけを対象にする（FR-124）。
設定の表には、1 つの語だけを取る型が無い。
`option.Def.Words`（語の列）で `client` か `server` を選ぶ形にすると、`client:server` や空の値も受け付けてしまう。
このため、型を真偽にし、`scrollbar.currentOnly` と同じく範囲を名前に入れた。
Vim と Neovim に対応する設定は無い。

値の入れ物（`option.Values`）は、項目ごとに値を入れた回数も数える（`option.Values.Revision`、#275）。
同じ値を入れ直しても増え、項目の名前によらず数える。
値が同じままでも設定し直したことを、使う側が見分けるためである。
一致の色を消した状態（`:search.clearHighlight`）は、`search.highlight` のこの回数が、消したときと違えば終わる（基本設計 6.7「検索の一致の色付け」）。
`ex.Options` のインターフェイスにも、回数を読む `Revision` がある。

表は、パッケージ `internal/option` に置く。
`internal/option` は、基本設計 2「本体のパッケージ構成」の土台の層にあり、ほかのパッケージを import しない。
表を参照するのは、設定ファイルを読む `internal/config` と、Ex コマンドを解析する `internal/command/ex` である。
どちらも機能の層にあり、互いに import できないので、表を土台の層に置いた。

値は `internal/editor` が持つ。
範囲がエディタ全体の項目は `Editor` に 1 つ、バッファごとの項目はバッファごとに 1 つの `option.Values` に持つ。

| 範囲 | 初めの値 | 実行中に変えたとき |
|---|---|---|
| エディタ全体 | 設定ファイルの値。書かなければ表の既定値 | 値を変えるだけで、その項目のための処理は呼ばない |
| バッファごと | バッファを開くときに決める | 項目の名前によらず、拡張機能へバッファの属性を知らせ直す |

エディタ全体の項目は、描画などの使う側が、使うたびに今の値を読む。

バッファごとの項目のうち `filetype`（表の欄 `option.Def.Detected`）の初めの値は、設定の `fileTypes` の対応表と自動の判定で決まる。
ほかの項目の初めの値は、[「バッファごとの項目の初めの値」](#バッファごとの項目の初めの値)の段を当てて決まる（#318）。
バッファの属性は、`exthost.Host.UpdateBuffer` で知らせ直す（FR-14、FR-134）。
別名で保存したときと同じ処理で、`buffer/open` を新しいパスとファイルの種類で送り直し、ファイルの種類の契機で拡張機能を起動する。
ファイルの種類が変わったら、段を当て直す（#318）。

設定ファイルでは、点で区切った名前を入れ子のキーとして書く（`"lineNumber": { "show": true }`）。
値は、項目の型の JSON の値（`true`、整数、文字列）で書く。
範囲がエディタ全体の項目は、エディタの初めの値になる。
範囲がバッファごとの項目は、バッファを開くときの初めの値になる（FR-163、#318）。

ファイルから判定して決める項目（`option.Def.Detected`、`filetype`）を設定ファイルに書くと、本体は位置付きの誤りとして知らせ、その値を使わない（`config.jsonc:1:3: filetype はバッファを開くときに決まる設定なので、設定ファイルには書けない`）。
この規則は範囲と表の欄で決め、項目の名前では分けない（`internal/config` の `source.option`）。

表の項目は、名前の最上位の段を、表に無い設定の項目（`keymap`、`tabline` など）と重ねない。
本体は、表に無い項目を先に読むためである。
`icons` は重なってよく、`icons.show` を、アイコンの表の項目（基本設計 7.1「見た目の設定」）を読む `source.icons` が表の項目として読む（#295）。
重なりの無いことは、表のすべての項目を `config.Parse` に読ませるテスト（`TestOptionDefsReadByParse`）が確かめる。
表に無い設定ファイルの項目（`fixendofline`、`autoread` など）を表へ移すかは、未決である（基本設計 10「未決の項目」、#264）。

項目に値を入れる処理は、型の変換と値の検査を分ける。
型の変換は、値の書き方ごとに持つ。
コマンドラインの文字列は `option.Def.Parse` が、設定ファイルの JSON の値は `internal/config` の `source.convertOption` が変換する。
値の検査は、どの処理も同じ `option.Def.Check` を使う（FR-131）。
`option.Values.Set` も、`Check` で確かめる。
項目ごとの制約（文字列の列挙、整数の範囲）は表の欄に書き、`Check` で確かめる。

整数の範囲は、表の欄 `option.Def.Range` に書く（#268）。
`nil` なら、範囲を限らない。
`Check` は、範囲の外の値を、下限より小さい誤り（`option.ErrBelowMin`）と上限より大きい誤り（`option.ErrAboveMax`）に分けて断る。
どちらも `option.ErrOutOfRange` を包む。
検査は項目の名前で分けず、`lineNumber.minWidth` のための分岐は無い。

誤りの出し方は、値を書いた場所で決まる。

| 値を書いた場所 | 下限より小さい値 | 上限より大きい値 |
|---|---|---|
| `:option.set` と `:set` | `E487`（Vim 9.1 の `:set numberwidth=0` と同じ番号） | `E474`（Vim 9.1 の `:set numberwidth=21` と同じ番号） |
| 設定ファイル | 位置付きの誤り | 同左 |

設定ファイルの誤りでは、値を入れずに表の既定値を使う。
`{ "lineNumber": { "minWidth": 0 } }` の誤りは、`config.jsonc:1:31: lineNumber.minWidth は 1 から 20 の整数にする: 0` である。

下限の側は、下限の値によらず `E487` にする。
Vim 9.1 も、下限が 0 の項目の負の値（`:set textwidth=-1`）を `E487` にする（2026-11-20 に確認）。

文字列の項目の空でない値が含まなければならない文字列は、表の欄 `option.Def.Contains` に書く（#327）。
空なら、制約を置かない。
`Check` は、含まない値を `option.ErrMissingContains` で断る。
制約があるのは、`%s` を求める `comment.string` である。
`:option.set` と `:set` では `E537` にする。
Vim 9.1 と Neovim 0.12.5 の `:set commentstring=//` と同じ番号である（2026-11-21 に確認）。
設定ファイルでは、「の値が正しくない」の位置付きの誤りにする。
検査は項目の名前で分けない。

文字列の項目の値を語の列として読む規則は、表の欄 `option.Def.Words` に書く（#350）。
欄の型 `option.WordList` は、語の候補と、部分の数の上限を持つ。
`nil` なら、制約を置かない。
`Check` は、読めない値を `option.ErrInvalidWords` で断る。
この規則で読むのは、`commandLine.completeMode` である。

語の列の読み方は、Vim 9.1 と Neovim 0.12.5 の `'wildmode'`（`check_opt_wim`）と同じである。
値をコンマで部分（4 つまで）に区切り、部分をコロンで語に区切る。
末尾の区切りは受け付け、空の語と 5 つ目の部分は断る。
2026-11-22 に、Neovim 0.12.5 が `:set wildmode=full:` を受け付け、`:set wildmode=:full`、`full,,full`、`full,full,full,full,` を `E474` にすることを確かめた。

`:option.set` と `:set` では `E474` にし、設定ファイルでは語の一覧を添えた位置付きの誤りにする。
コマンドラインの補完（基本設計 7.4「補い方」）は、部分の列を `option.WordList.Parse` で読み直す。
補完で値の候補を出すとき（`:set wildmode=<Tab>`）も、この欄の語を候補にする。

整数の値は、コマンドラインの文字列も設定ファイルの JSON の数も、同じ `option.ParseInt` で読む。
数字だけの文字列が Go の `int` に収まらなければ、正なら `option.ErrAboveMax`、負なら `option.ErrBelowMin` を返し、範囲の外の値と同じ誤りにする。
Vim 9.1 も、`:set numberwidth=99999999999999999999` と `=2147483648` を `E474`、`=-99999999999999999999` を `E487` にする（2026-11-20 に確認）。
範囲の無い整数の項目で収まらない値は、`:option.set` では `E474`（値を読めない）になる。

名前の無いバッファに `:w ファイル` で名前を付けたとき、本体は、ファイルの種類が空のときに限り、新しい名前と 1 行目の shebang から判定する（基本設計 6.7「ファイルの種類の判定」）。
`:set filetype=` で決めた種類は残す。
空のファイルから書き始めて種類を決め、拡張子の無い名前で保存しても、種類が消えないようにするためである。
Vim 9.1 も、`'filetype'` が空のときに限り判定し直す（2026-11-20 に確認）。

ファイルから開き直したときは、バッファごとの項目を初めの値に戻す（`internal/editor` の `resetBufferOptions`）。
項目の名前によらずそれまでの値をすべて捨て、ファイルを開くときに決まる値（ファイルの種類の判定）だけを入れ直して、拡張機能へ知らせ直す。
この規則を当てる場合は、次のとおりである。

| 場合 | 理由 |
|---|---|
| `:e` と `:e!` の読み直し | Vim 9.1 も、`:set ft=text` の後の `:e` と `:e!` で `'filetype'` を判定し直す（2026-11-20 に `filetype on` で確認） |
| 起動したときの名前の無いバッファを、`:e ファイル` で開いたファイルのバッファとして使い回すとき | 名前の無いバッファで決めた値を、開いたファイルへ引き継がない（Vim は別のバッファを作る） |

外での変更の読み直し（`autoread` と、W11〜W13 の問いの (L)oad File）では、値を残す。
Vim 9.1 も、`autoread` で読み直したときは `'filetype'` を残す（2026-11-20 に `:checktime` で確認）。

#### バッファごとの項目の初めの値

範囲がバッファごとの項目（`filetype` を除く）の初めの値は、次の段を順に当てて決める（FR-163、FR-164、#318）。
後に当てた段の値を優先する。
段を当てるのは `internal/editor` の `refreshOptionLayers` で、段の並びは `optionLayers` の 1 か所にある。
利用者が `:option.set` と `:set` で変えた値は段に入れず、どの段の値よりも優先する（[「バッファごとの項目の値の優先順」](#バッファごとの項目の値の優先順)）。

| 順 | 段 | 置き場所 |
|---|---|---|
| 1 | 表の既定値 | `option.Def.Default` |
| 2 | 設定ファイルの最上位に書いた値 | `config.Config.Options`（`"indent": { "width": 4 }`） |
| 3 | 本体のファイルの種類ごとの既定 | `option.FileTypeDefaults` |
| 4 | 設定ファイルのファイルの種類ごとの値 | `config.Config.FileTypeOptions`（`"fileTypeOptions": { "go": { "tab": { "width": 4 } } }`） |
| 5 | 開いたファイルに当たる `.editorconfig` の値 | `internal/editorconfig` で読み、`internal/editor` の `editorConfigOptions` で対応付ける |
| 6 | 拡張機能が `option/set` で入れた値（FR-190、#349） | `bufferState.extOptions` |

段 1 の値は、Vim の既定に合わせる。
段 6 は、[「拡張機能から変えた値」](#拡張機能から変えた値)で定める。

段 3 が持つ値は、次のとおりである。

- `go` と `make` の `indent.useSpaces` は `false`、`indent.width` は 0
- 判定できる種類と `lua` の `comment.string`（#327）
- shebang で決まる `zsh`、`fish`、`ruby`、`perl` の `comment.string`（#629）

`comment.string` の値は、Vim 9.1 と Neovim 0.12.5 の ftplugin と同じである。
`c` は 2 つのエディタで値が違うので、Neovim の `// %s` にした。
`json` は、ftplugin と同じく空である。

字下げの値を本体が持つのは、Vim 9.1 と Neovim 0.12.5 の runtime の `ftplugin/make.vim` と `ftplugin/go.vim` が、どちらも `setlocal noexpandtab softtabstop=0 shiftwidth=0` とするためである（2026-11-21 に読んで確認）。
Makefile のレシピはタブ文字で始め、Go は gofmt がタブ文字で字下げする。

段 3 は、設定ファイルの最上位の値（段 2）の後、設定ファイルのファイルの種類ごとの値（段 4）の前に当てる。
Neovim は、利用者の設定（`init.lua` の `:set`）の後に ftplugin を当てるので、最上位に `expandtab` を書いても Go と Makefile はタブ文字で字下げする。
オーナーの nvim も、`expandtab` を全体に書き、Go はタブ文字になる。
この既定を段 1 に置くと、同梱の設定の例のように最上位で `indent.useSpaces` を `true` にしたとき、Makefile のレシピがスペースで字下げされて動かなくなる。
本体のファイルの種類ごとの既定を変えるときは、設定ファイルの `fileTypeOptions` に書く。

段を当てる時点は、次のとおりである。

| 時点 | 関数 | `:set` で変えた値 |
|---|---|---|
| バッファを開くとき | `newBuffer` | 無い |
| ファイルから開き直したとき（`:e`、`:e!`）と、名前の無いバッファを開いたファイルのバッファとして使い回すとき | `resetBufferOptions` | 捨てる |
| ファイルの種類が変わったとき（`:set filetype=`） | `optionAccess.Set` から `changeFileTypeOptions` | 新しい種類の段が値を持つ項目だけを隠す |
| 名前の無いバッファに名前を付けたとき（`:w ファイル`） | `renameBufferOptions` | ファイルの種類が変われば上の行と同じ。変わらなければ残す |

バッファを開くときと開き直したときは、ファイルの種類を判定し、`.editorconfig` を読み、段を 1 から当てる。
読んだ `.editorconfig` は、`bufferState.editorConfig` に保持する。

ファイルの種類が変わったときは、段を 1 から、新しい種類で当て直す。
`.editorconfig` は読み直さず、開いたときに読んだものを当てる。
新しい種類の段は、本体と設定ファイルのファイルの種類ごとの値（`optionLayer.perType`）を指す。
この段が値を持つ項目は、`:set` で変えた値を隠して段の値を使う（`bufferState.masked`）。
ほかの項目の `:set` の値は残す。
前の種類が隠した項目は、新しい種類の段が値を持たなければ、`:set` の値に戻る。
隠した項目も、後で `:set` で変えれば、その値を使う。
項目の名前では分けない。
ファイルの種類の値が、段を当てたときの種類（`bufferState.layeredType`）から変わったかと、段が値を持つかで決める。

名前の無いバッファに名前を付けたときは、`.editorconfig` を新しい名前で読み直す。
名前からファイルの種類が決まって変わったなら、ファイルの種類が変わったときと同じく当て直す。
変わらなければ、段の値を作り直すだけにし（`refreshOptionLayers`）、`:set` の値を残す。
どちらも段の並びは `optionLayers` のとおりで、`.editorconfig` がどの段かを前提にしない。

Neovim 0.12.5 は、`:w ファイル` では `BufFilePost` が起きないので、`.editorconfig` を読まない。
`:file` と `:saveas` では、`.editorconfig` の項目を今の値の上に当てる。
このため、`:set ts=5` の後でも `.editorconfig` の値になる。
本体は `:w ファイル` で読み、`:set` の値を残す（`docs/vim-differences.md`）。

ファイルの種類を変えたときの値の決まり方は、ファイルを開いたときと同じにした。
Neovim は、`FileType` で ftplugin を当て直す。
`.editorconfig` に `indent_size = 2` を書いた `.txt` のファイルを Neovim 0.12.5 で開き、`:set ft=go` を実行すると、`'shiftwidth'` は `.editorconfig` の 2 から go の ftplugin の 0 になった（2026-11-21 に確認）。
本体は、開いたときと同じく `.editorconfig` の段を後に当てるので、2 のまま残る。

`:set` の値の扱いは、Neovim に合わせた。
Neovim は、ftplugin が触る項目だけを `setlocal` で変える。
前の種類の ftplugin が変えた項目は、`b:undo_ftplugin` で全体の値（`:set` の値）に戻す。
このため、ftplugin が触らない項目の `:set` の値は残る。
本体の「新しい種類の段が値を持つ項目」は、Neovim の「ftplugin が触る項目」に当たる。

2026-11-21 に Neovim 0.12.5 で確かめた結果は、次のとおりである。
最初の 3 行は、`:enew` と `:set sw=3 et ts=5 ai` の後に実行した。

| コマンド | 結果 |
|---|---|
| `:w n.c` | 4 つとも残る |
| `:w n.go`、`:w Makefile` | `et` と `sw` だけが go と make の値（`noet`、`sw=0`）になる |
| `:w n.txt` | 4 つとも残る |
| `:set ft=go` の後の `:set ft=c` | `et=1`、`sw=3` に戻る |

本体も同じ結果になる（`internal/editor` の `TestFileTypeChangeKeepsOtherSetValues`）。

`.editorconfig` の読み方は次のとおりである（`internal/editorconfig`）。

| 項目 | 扱い |
|---|---|
| 探し方 | EditorConfig の仕様（https://spec.editorconfig.org/）に従う |
| glob | 仕様の `*`、`**`、`?`、`[seq]`、`[!seq]`、`{s1,s2}`、`{num1..num2}`、`\`（`editorconfig.Match`） |
| 読む項目 | `indent_style`、`indent_size`、`tab_width` |
| 本体の項目への対応付け | Neovim 0.12.5 の `runtime/lua/editorconfig.lua` と同じ |
| 正しくない値 | その項目だけを使わず、ログに残す |
| 読む時点 | バッファを開くとき、`:e` で開き直すとき、名前の無いバッファに `:w ファイル` で名前を付けたとき |
| 止め方 | エディタ全体の設定 `editorConfig.enabled`（Neovim の `g:editorconfig`）を `false` にする |

`.editorconfig` は、ファイルのディレクトリから親のディレクトリへ順に探し、近いファイルの値を優先する。
前文に `root = true` と書いたファイルで止まる。
1 つのファイルの中では、当たるセクションのうち、後に書いたものの値を優先する。
値が `unset` の項目は、書かなかったものとして扱い、遠いファイルの値も打ち消す。

glob の照合は、外部ライブラリを足さずに書いた。
仕様の例は、`editorconfig_test.go` にある。
EditorConfig の公式のテスト（`editorconfig-core-test` の `glob/braces.in` と `glob/star_star.in`）の 98 件は、`core_test.go` にある。
`,` を含まない `{s}` は、`{` と `}` で囲んだ文字どおりの並びに一致させる。
例えば、`{word,{also},this}` は `{also}` に一致する。
`{num1..num2}` は、0 から始まる 2 桁以上の数字（`060`）に一致させない。
`/` を含むセクションは、`.editorconfig` のあるディレクトリからのパスと照合する。
`/` を含まないセクションは、どの深さのファイルの名前とも照合する。

`end_of_line`、`charset`、`trim_trailing_whitespace`、`insert_final_newline`、`max_line_length` は読まない（#318）。
このことは、使い方の文書（`docs/usage/`）に書いてある。

値は、次のとおり対応付ける。

| `.editorconfig` の値 | 本体の項目 |
|---|---|
| `indent_style = space` | `indent.useSpaces` を `true` |
| `indent_style = tab` | `indent.useSpaces` を `false`。`indent_size` が無ければ `indent.width` を 0 |
| `indent_size` の数 | `indent.width`。`tab_width` が無ければ `tab.width` も同じ値 |
| `indent_size = tab` | `indent.width` を 0 |
| `tab_width` | `tab.width` |

範囲の外の幅（`tab_width = 0`）も、設定の表の検査（`option.Def.Check`）で断る。
Neovim は、正しくない値の項目ごとに警告を出す。

Neovim の `plugin/editorconfig.lua` は `BufNewFile`、`BufRead`、`BufFilePost` で読み、`:w ファイル` では `BufFilePost` が起きないので読まない（2026-11-21 に確認）。
本体は、名前を付けた後のファイルに当たる値を使えるように、`:w ファイル` でも読む。
開いた後に `.editorconfig` を書き換えても、そのバッファの値は変わらず、`:e` で開き直すと新しい値になる。
Neovim 0.12.5 も同じである（2026-11-21 に確認）。

名前の無いバッファと、プレビューを含むポップアップのバッファでは、`.editorconfig` を読まない。

Neovim は、`indent_size` を書くと `'softtabstop'` を `-1`（`'shiftwidth'` と同じ）にする。
このため、`indent_style = tab` と `indent_size = 4` を書いたファイルでは、`<Tab>` と `<BS>` が `'softtabstop'` に従って動く。
本体は、`'softtabstop'` に当たる動作を `indent.useSpaces` に合わせて決める（基本設計 3.2「字下げと自動インデント」）。
タブ文字のときは、`'softtabstop'` が 0 の動作になる（`docs/vim-differences.md`）。

##### バッファごとの項目の値の優先順

範囲がバッファごとの項目の値は、バッファごとに 2 つに分けて持つ。

| 置き場所 | 中身 | 作り方 |
|---|---|---|
| `bufferState.layered` | 段を順に当てた値 | `refreshOptionLayers` が、`Editor.layers`（`optionLayers` の複製）の段を順に当てて作り直す |
| `bufferState.options` | 利用者が `:option.set` と `:set` で変えた値と、ファイルから判定して決める項目（`filetype`）の値 | `optionAccess.Set` が入れる |

`applyOptionLayers`（開いたとき、`:e`）は、`bufferState.options` から `filetype` のほかの値を捨てる。
ファイルの種類が変わったときは、`changeFileTypeOptions` が、値を捨てずに、新しい種類の段が値を持つ項目だけを隠す（`bufferState.masked`）。

読むときは、`options` に値があればそれを、無ければ `layered` の値を使う（`bufferState.option`）。
`option.Values.Lookup` で、値を入れたかを見分ける。
このため、段の値を後から作り直しても、利用者が変えた値をどの段の値よりも優先する。
ただし、ファイルの種類が変わって隠した項目では、利用者がもう一度変えるまで、`layered` の値を使う。

拡張機能の値を後から入れても、`:set` の値を優先する。
利用者の `:set sw=2` の後に拡張機能の値（`indent.width` 4）が届いても、値は 2 のままである。
範囲がバッファごとの項目を `:set` で変えるたびに、`notifyBufferAttrs` は拡張機能へ `buffer/open` を送り直す。
拡張機能が `buffer/open` を受けて値を送り直しても、値は段に入るので、`:set` の値を上書きしない。

段を足したときも同じになることは、`Editor.layers` の末尾に段を足すテスト（`internal/editor` の `TestOptionLayerAddedLater`）が確かめる。
このテストは、開いたとき、`:set` の後、段の値が後から届いたとき、`:set filetype=` の後、名前を付けたときの値を比べる。

##### 拡張機能から変えた値

拡張機能は、リクエスト `option/set`（基本設計 5.3「メッセージ」）で設定の項目の値を変え、`option/get` で今の値を読む（FR-190〜FR-192、#349）。
処理は、`internal/editor` の `options.go` にある。

| 項目 | 扱い |
|---|---|
| 複数の拡張機能の値 | 拡張機能の ID ごとに分けて持ち、段 6 は 1 つにまとめる |
| 値の渡し方 | `options` に書いた項目だけを変え、`null` で取り下げる |
| 誤り | 1 つでも誤りがあれば、どの値も入れない |
| ファイルの種類が変わったとき | 拡張機能の値を捨てず、新しい種類で最初に届いた値で `:set` の値を隠す |
| `:e` で開き直したとき | 拡張機能の値を捨てない |
| エディタ全体の項目 | 拡張機能から変えられる。設定ファイルの値より優先し、`:set` で変えた値より優先しない |
| 拡張機能が止まったとき | その拡張機能の値をすべて取り下げる |
| 今の値を読むリクエスト | `option/get`。`editor/state` には足さない |
| バッファの属性の知らせ直し | `option/set` では `notifyBufferAttrs` を呼ばない |

拡張機能ごとの値は、`bufferState.extOptions` と `Editor.optionOwners.ext` に持つ。
同じ項目に複数の拡張機能が値を入れたら、宣言ファイルを先に読んだ拡張機能（`exthost.Host.Rank` の小さいもの）の値を使う。
届いた順で決めると、拡張機能の起動の速さで値が変わる。
宣言ファイルを読んだ順は、本体の操作の提供者の選び方（基本設計 5.5「LSP と DAP の提供者の宣言」）と同じ順で、利用者の拡張機能のディレクトリに置いた拡張機能を、同梱のものより優先する。
分けて持つので、止まった拡張機能の値だけを外せる。

`option/set` に書かなかった項目は、前の値のままにする。
この形は、1 つの項目だけを変えたいスクリプトにも、持つ項目をまとめて送り直す整形ツールの拡張機能にも使える。
整形ツールの拡張機能は、取り下げる項目を `null` で送る。

`option/set` は、名前と値をすべて確かめてから値を入れる。
断る値は、次のとおりである。

- 表に無い名前
- `filetype`（`option.Def.Detected`）
- 範囲の合わない項目。`buffer` を書いたときのエディタ全体の項目と、省いたときのバッファごとの項目が当たる
- 型の違う値（`option.Def.ParseJSON`）
- 範囲の外の値（`option.Def.Check`）

一部だけを入れると、拡張機能の持つ値と本体の値が食い違い、拡張機能はそのことを検出できない。
値の検査は、`:option.set` と同じ `Check` である（FR-131）。

ファイルの種類が変わった後に届いた拡張機能の値は、本体のファイルの種類ごとの段と同じく、値を書いた項目の `:set` の値を隠す（`extMaskState`）。
読むときの扱いは、`bufferState.masked` と同じである。
隠すのは、ファイルの種類が変わった後に、各拡張機能がそのバッファへ送る最初の `option/set` である。
その `option/set` の `fileType`（値を決めたファイルの種類）が今のファイルの種類と同じときに限り、隠す。

次の値では、`:set` の値を隠さない。

- ファイルの種類の変更と関係なく届いた値（2 つ目からの `option/set`）。例えば、設定ファイルを保存したときに届く値
- `fileType` が今の種類と合わない値と、`fileType` の無い値
- バッファを開いたときと `:e` のときの値
- 種類が変わった後、値が届く前に、利用者が `:set` で変えた項目の値

隠した項目も、後で `:set` で変えれば、その値を使う。
隠させた拡張機能が値を取り下げるか止まったら、隠すのをやめる。
止まった拡張機能については、最初の値を受け取った印も消す。
このため、起動し直した拡張機能が送る最初の値（種類が今と同じもの）で隠し直し、止まる前と後で優先する値が変わらない。

`fileType` が今の種類と違う値は、種類が変わる前に決めて遅れて届いた値である。
本体は、この値に成功で応答し、段に入れずに捨てる。
値を送り直さない拡張機能で、前の種類の値が残らないようにするためである。

`:set` の値を隠したい拡張機能は、前と種類の違う `buffer/open` を受けるたびに、値が同じでも送る。
A から B、B から A と続けて変わったとき、本体は A に戻った後の最初の値を待つためである。

この規則は、Neovim の ftplugin が `:set` の値を上書きするのと同じ考え方である（#349）。
言語ごとに `comment.string` を入れるような拡張機能を、ftplugin に当たるものとして使える。
拡張機能は `buffer/open` を受けてから非同期に値を送る。
`changeFileTypeOptions` の時点では新しい種類の値がまだ無いので、届いたときに隠す。

`:e` で開き直したとき、本体は、ファイルの種類が変わらなければ `buffer/open` を送り直さない。
`notifyBufferAttrs` は、属性が変わったときに限り送る。
このため、拡張機能の値を捨てると、拡張機能に値を送り直させるきっかけが無い。

エディタ全体の項目では、拡張機能の値を、設定ファイルの値より優先する。
利用者が `:option.set` と `:set` で変えた項目（`Editor.optionOwners.user`）には当てない（`applyEditorOption`）。
優先の順は、バッファごとの項目の段（設定ファイル、拡張機能、`:set` の順に後を優先）と同じにした。
エディタ全体の項目も変えられるようにしたのは、設定を拡張機能 API から変えられるようにする方針による（#349）。
エディタ全体の項目には段が無いので、拡張機能の値は `Editor.options` にコピーする。
使う側（描画など）の読み方は、拡張機能の値の有無で変わらない。

拡張機能が止まったときは、`clearExtOptions` が値を取り下げる。
異常で終わって再起動を待つとき、無効になったとき、`:ext sync` か `:ext restart` で止めて未起動へ戻ったときが当たる。
バッファごとの項目は段を作り直し、エディタ全体の項目はほかの拡張機能の値か設定ファイルの値に戻す。
この扱いは、表示のデータ（色、診断、印、部品の中身、進み具合）と同じである（基本設計 6.7「表示のデータ」）。
起動し直した拡張機能は、全文の `buffer/open` を受けて値を送り直せる。

`option/get` は、名前を並べて読むか、範囲のすべての項目を読む。
返すのは、本体が使う値（`:set` の値、拡張機能の値、段の値を重ねたもの）である。
`editor/state` は編集の状態の問い合わせで、値を足すと、MCP の拡張機能が全項目を毎回受け取ることになる。

`option/set` の後にバッファの属性を知らせ直さないのは、拡張機能が `filetype` を変えられず、パスとファイルの種類が変わらないためである。
送り直すと、`buffer/open` を受けて値を送る拡張機能との間で、送り合いが続く。

どの段から値が来たかを表示するコマンド（Vim の `:verbose set` に当たる）は、本体に無い（#349）。

#### `:option.set`、`:option.get`、`:option.toggle`

| コマンド | 動作 |
|---|---|
| `:option.set <名前> <値>` | 表で名前を検索し、値を型に合わせて読んで設定 |
| `:option.get <名前>` | `<名前>=<値>` の形でメッセージの行に表示 |
| `:option.toggle <名前>` | 真偽の項目の今の値を読み、反対の値を設定（FR-155、#299） |

`:option.set` の値は、型ごとに次のとおり読む。

- 真偽は、`true` と `false` である。
- 整数は、10 進である。先頭の `-` を許し、`+` と `0x` は許さない。
- 文字列は、名前の後の空白の後の、行末までである。`|` も含み、空も許す。

値の末尾の空白は、型によらず除いて読む（#264）。
末尾に空白を打つと、真偽と整数は、誤りの理由が画面から分からない `E474` と `E521` になる。
`filetype` は `go ` になり、ファイルの種類を起動の契機とする拡張機能が起動しなくなる。
末尾の空白を入れたい値を持つ項目は無い。

`:option.get` で、同じコマンドラインで続けて読んだ値は、空白で区切って同じ行に足す。

`:option.toggle` の読み書きは、`:option.get` と `:option.set` と同じインターフェイス（`ex.Options`）で行う。
真偽でない項目と、名前の後に続く文字は、`E488` にする。
真偽でない項目の番号は、Vim 9.1 の `:set filetype!` と同じである。

- バッファごとの項目は、カーソルのあるバッファ（Ex コマンドを実行したバッファ）の値を変える、または読む。`internal/editor` が、バッファごとに `ex.Options` を作り、`ex.State.Options` に入れる
- 表に無い名前は `E518`、真偽でない値は `E474`、整数でない値は `E521`、名前が無ければ `E471` にする。`:option.get` の名前の後に文字が続けば `E488` にする。番号は Vim 9.1 の `:set` に合わせた（2026-11-20 に確認）
- 名前は省略できない。範囲と `!` は取らず、付ければ `E481` と `E477` にする。`:g` の cmd の中では使えない（`E319`）
- 正規の名前の Ex コマンドは、拡張機能のコマンド（`:acp.prompt`）と同じく点を含む。点を含む名前は、拡張機能のコマンドの ID と同じく、空白、`|`、`!` の手前までを名前として読む。コマンドの実行（`runOne`）と、範囲がウィンドウの番号かの判定（`addrKindAt`）は、同じ読み方（`ex.readName`）を使う
- 本体の表に名前があれば、本体のコマンドを先に使う（基本設計 6.7「操作の引数とコマンドラインからの呼び出し」）。`option.set` という ID の拡張機能のコマンドがあっても、本体のコマンドを使う

#### 別名の表と `:set`

Ex コマンドの別名は、Ex コマンドの表（`internal/command/ex` の `commands`）とは別の表で定義する。
別名の表は、本体に書いた行（同じパッケージの `builtinAliases`）から始まる `ex.Aliases` である。
設定ファイルの別名（#291）は、この表の後ろに足す（[「設定ファイルの別名」](#設定ファイルの別名)）。
別名の表の各行は、受け取ったコマンドラインを正規のコマンドの呼び出しへ変換する。
名前は、Ex コマンドの表を先に検索し、無ければ別名の表を検索する（`ex.Aliases.resolve`）。
行には、次の種類がある。

| 種類 | 変換 | 使うコマンド |
|---|---|---|
| 名前を付け替えるだけの項目（`target`） | 付け替えた先の正規のコマンドを、範囲、`!`、引数をそのまま渡して実行する | `:nohlsearch`、設定ファイルの別名 |
| 変換を持つ項目（`expand`） | 引数を読み、正規のコマンドの呼び出しの文字列（`option.set filetype go`）を作って、同じ Execute の中で 1 つずつ実行する | `:set` |

変換を持つ項目は、範囲と `!` を取らない。
既存の Ex コマンドに正規の名前を付け、今の名前（`:w` など）を別名へ移すときは、名前を付け替えるだけの項目を使う。

反転の書き方（`:set 名前!`）は、正規のコマンド `:option.toggle` の呼び出しに変換する（FR-155、#299）。
反転を正規のコマンドにしたので、`keymap` からも呼べる（基本設計 7「`keymap` の Ex コマンド」）。

別名の表は、`internal/command/ex` の中に、Ex コマンドの表と別に置く。
別名は正規のコマンドを名前で検索して実行するので、Ex コマンドの表と同じパッケージにあれば、層の規則に反する import が要らない。

`:set`（省略形は Vim と同じく `:se` まで）が受け付ける書き方は、次のとおりである。
Vim との完全な互換は目指さない（#264）。

| 書き方 | 変換先 |
|---|---|
| `:set <Vim の名前>` | 真偽の項目なら `option.set <正規の名前> true`。それ以外の項目は `option.get <正規の名前>` |
| `:set no<Vim の名前>` | `option.set <正規の名前> false`。真偽でない項目は `E474` |
| `:set <Vim の名前>!` | `option.toggle <正規の名前>`。真偽でない項目は、`:option.toggle` が `E488` にする |
| `:set <Vim の名前>=<値>` | `option.set <正規の名前> <値>` |
| `:set <Vim の名前>?` | `option.get <正規の名前>` |
| `:set <名前> <名前> …` | 空白で区切った引数ごとに上のどれかへ変換し、左から順に実行 |

真偽でない項目の名前だけを書くと値を出すのは、Vim の `:set ft` と同じである。
複数の引数の途中に誤りがあれば、そこで止め、前の引数の設定は残す。
Vim 9.1 の `:set ts=4 foo ts=8` と同じである。

- Vim の名前から正規の名前への対応は、`:set` の別名（`internal/command/ex` の `vimOptionNames`）が持つ。対応は、[「設定の表」](#設定の表)の「`:set` で受け付ける Vim の名前」の列のとおりである
- `inv` の接頭辞、`+=`、`-=`、`^=`、`&`（既定値に戻す）、対応に無い短い名前（`nu`、`ft`）は受け付けず、表に無い設定のエラー（`E518`）にする
- 引数の無い `:set` は `E471` にする
- `:setlocal` は、別名の表に行が無いので、表に無いコマンドのエラー（`E492`）になる
- `:set` の引数は、`:w` と同じく `\` の付かない `|` で終わり、`\|` は `|` になる
- 誤りの位置は、変換した後の文字列の中ではなく、元のコマンドラインの、変換の元にした引数の位置にする
- 本体の Ex コマンドと同じく、別名の名前（省略形を含む）と同じ ID の拡張機能のコマンドより、別名を優先する

短い名前を受け付けるのは、次の項目である。

| 項目 | 短い名前 | 決めた issue |
|---|---|---|
| 字下げの 4 項目 | `et`、`sw`、`ts`、`ai` | #318 |
| `undo.persist` | `udf` | #319 |
| `comment.string` | `cms` | #327 |
| 余白の 2 項目 | `so`、`siso` | #337 |
| `commandLine.historySize` | `hi` | #733 |
| 検索の大文字と小文字の区別の 2 項目 | `ic`、`scs` | #812 |

字下げの短い名前は、`:set et sw=4 ts=4` の形で書くことが多いので受け付ける。
Vim の `'softtabstop'`（`sts`）と `'smarttab'`（`sta`）は、別の設定にしない（基本設計 3.2「字下げと自動インデント」）ので、`E518` になる。

`:set` の値の中の `\` は、次の 1 文字をそのまま値に入れる（#327）。
`\` の後の空白は、引数を区切らない。
末尾の `\` は値に残す。

| 書き方 | 値 |
|---|---|
| `:set cms=//\ %s` | `// %s` |
| `\\` | `\` |
| `a\b` | `ab` |
| `:set cms=%s\` | `%s\` |
| `:set cms=\` | `E537` の誤り |

2026-11-21 に、Vim 9.1 と Neovim 0.12.5 で同じ結果になることを確かめた。
値の末尾の空白は、変換先の `:option.set` が除くので残らない。

#### 設定ファイルの別名

設定ファイルで、Ex コマンドの別名を足せる（FR-150、#291）。
設定ファイルの別名のためだけの処理は作らず、本体の別名の表に行を足し、本体の別名と同じ規則で検索する。
Vim の名前の `:tabe`（`:tabedit`）と `:tabnew` は本体に無く、同梱の設定の例（`config.example.jsonc`）の別名で付ける。

```jsonc
"commandAliases": {
  "tabedit": { "command": "tab.new", "min": 4 },
  "tabnew": { "command": "tab.new" },
  "SaveWithoutFormat": { "command": "buffer.saveWithoutFormat" }
}
```

`SaveWithoutFormat` は Vim に無い名前で、整形せずに保存するコマンド（FR-452、#746、基本設計 6.7「保存の流れ」）に付ける。

- 足せるのは、名前を付け替えるだけの項目（[「別名の表と `:set`」](#別名の表と-set)の表の `target`）である。変換を持つ項目は本体にだけ書ける
- キーは別名の名前で、英字だけで書く。コマンドラインは、英字の列をコマンドの名前として読む（`ex.readName`）
- `command` は付け替える先で、本体の Ex コマンドの省略しない名前（`edit`、`tab.new`）か、拡張機能のコマンドの ID（`finder.files`）を書く。省略形（`e`）と別名（`set`、ほかの設定ファイルの別名）は書けない
- `min` は省略できる最短の長さで、1 以上、名前の長さ以下の整数にする。省けば名前の長さ（省略できない）にする
- 表の行は、本体の行（`:set`、`:nohlsearch`）の後に、設定ファイルに書いた順に並ぶ。名前は表の順に検索する
- 範囲、`!`、引数、`|` の扱いは、付け替えた先のコマンドのものになる
- 足した別名は、コマンドの一覧（`ex.Names`、`editor/list` の `commands`、`:finder.commands`）に、本体の別名の後に並ぶ。`:help` の文書の「設定ファイルの Ex コマンドの別名」の節には、1 件 1 行で出る

`command` には、本体が拡張機能のコマンドと同じ処理で呼ぶコマンド（`:help`、`:keys`、`:ext`、`:messages`、`:intro`、`provides` の操作の名前）も書ける。
拡張機能のコマンドへの別名は、拡張機能のコマンドと同じ規則（基本設計 6.7「操作の引数とコマンドラインからの呼び出し」）で実行する。
`:help tabedit` は、付け替える先とその説明を出す（基本設計 7.2「語の説明とヘルプの中の移動」）。

コマンドの動作は、打った名前でなく、検索で見つけた先の表の行で決める。
例えば `:g` と `:v` の動作は、表の行ごとに持たせた `runGlobal(false)` と `runGlobal(true)` で決まる。
このため、`:global` へ付け替えた `:verb` も、`:v` でなく `:global` の動作になる。

次の別名は、設定ファイルの誤りとして位置付きで知らせ、その別名だけを使わない。
ほかの別名は使う。

| 誤り | 例 | 理由 |
|---|---|---|
| 形の誤り（`command` が無い、空、文字列でない、`min` が 1 以上の整数でない、表に無い項目） | `"tabe": { "min": 2 }` | ほかの設定の項目と同じ |
| 名前が英字だけでない | `"tab1"`、`"tab.edit"` | コマンドラインから呼べない |
| `min` が名前の長さより大きい | `"tabe": { "command": "edit", "min": 5 }` | 一致する名前が無い |
| 名前か省略形が、本体の Ex コマンドか、表の別名（本体の行と、先に書いた設定ファイルの行）と重なる | `"editor": { "command": "write", "min": 1 }`（`:e` が `:edit` と重なる） | 重なった名前では別名を呼べない |
| 名前か省略形が、拡張機能のコマンドの ID と同じ | `"helper": { "command": "edit", "min": 4 }`（`:help`） | 別名が先に一致し、そのコマンドを呼べなくなる |
| 付け替える先が、本体の Ex コマンドの省略しない名前でも、拡張機能のコマンドの ID でもない | `"command": "nosuch"`、`"command": "e"`、`"command": "set"` | 呼ぶ先が無い |

本体のコマンドは別名より先に検索するので、重なった名前では本体のコマンドを呼ぶ。
別名どうしでは、後の別名をその名前で呼べない。
付け替える先に別名を書けないのは、検索の規則を増やさないためである。

2 つの行が重なるのは、どちらの行にも一致する名前があるときである。
2 つの名前に共通の接頭辞が、2 つの行の最短の長さのうち大きい方と同じか、それより長いときが、これに当たる。
`tabnew`（最短 6）と `:tabmove`（最短 4）は、共通の接頭辞が `tab` の 3 文字なので重ならない。

検査は、形の検査と、表に足せるかの検査に分ける。
形は、`internal/config` が設定ファイルを読むときに確かめる（`config.Config.CommandAliases`）。
表に足せるかは、`internal/command/ex` の `Aliases.Add` が確かめる。

2 つに分けるのは、付け替える先にできる拡張機能のコマンドが、宣言ファイルを読むまで決まらないためである。
`internal/config` は、同じ層の `internal/command` を import しない。
このため、呼び出し側（`cmd/vi-imitation`）が、宣言ファイルを読んだ後に、`internal/editor` の `CommandAliases` が作る足す関数を `config.Config.CheckCommandAliases` に渡し、誤りに位置を付ける。
`keymap` の操作の ID の検査（`CheckKeymapActions`）と同じ形である。

作った表は `editor.Config.CommandAliases` で渡し、`internal/editor` がバッファごとの `ex.State.Aliases` に入れる。
表は起動のときに 1 つ作り、その後は内容を変更しない。
設定ファイルを変えたら、起動し直す。
`:ext sync` で入れた拡張機能のコマンドへの別名も、起動し直してから足せる。

Vim の名前を付ける別名では、省略できる長さを手元の Vim 9.1（`vim -Nu NONE -n --not-a-term`）に合わせた（2026-11-20 に確認）。

| 別名 | 付け替える先 | 省略の長さ | Vim 9.1 |
|---|---|---|---|
| `tabedit` | `tab.new` | 4（`:tabe`） | `:tab` は修飾子の `:tab`、`:tabe` から `:tabedit`（`fullcommand('tabe')` は `tabedit`） |
| `tabnew` | `tab.new` | 6（省略できない） | `:tabn` と `:tabne` は `:tabnext` で、`:tabnew` は省略できない |

`tabedit` の付け替える先を `:edit` でなく `tab.new` にしたのは、引数の無い `:tabe` の動作を Vim と同じにするためである（#291）。
Vim 9.1 の `:tabe` を引数なしで実行すると、`:tabnew` と同じく空のタブを開く（2026-11-20 に確認）。
`:edit` の別名にすると、引数の無い `:tabe` が、今のファイルの読み直しになる。
`:tab.new {ファイル}` は `:e {ファイル}` と同じなので、ファイルを書いたときの動作は、どちらに付け替えても同じである。

#### 設定の表と別名の表を使う機能

次の機能は、設定の表の項目を、使うたびに読む。

| 機能 | 項目 | 値を使う主な処理 |
|---|---|---|
| 行番号（#268） | `lineNumber.show`、`lineNumber.minWidth` | 描画 |
| 検索の一致の色付け（#275） | `search.highlight` | 描画 |
| ヤンクした範囲の色付け（#283） | `yank.highlightMs` | ヤンク |
| 打つたびの検索（#296） | `search.incrementalTimeoutMs` | 検索の始まり |
| 行の折り返し（#300） | `lineWrap.enabled` | 描画と、gj と gk が見た目の行を数える処理 |
| 字下げとタブの表示幅（#318） | `indent.*` の 3 つと `tab.width` | 字下げの操作と、タブ文字の描画 |
| 検索の一致の件数（#320） | `search.showCount` | 検索 |
| 空白の記号（#328） | `whitespace.show` | 描画と、上下の移動で保つ列を数える処理 |
| カーソルの上下と左右の余白（#337） | `scroll.margin`、`scroll.sideMargin` | 描画（`ui.Frame.Margins`）と、スクロールの操作（`command.State.Ex.Options`） |
| 検索の大文字と小文字の区別（#812） | `search.ignoreCase`、`search.smartCase` | パターンの照合 |

Vim の名前のある項目は、`vimOptionNames` に行があるので、`:set number`、`:set numberwidth=5`、`:set wrap`、`:set list`、`:set scrolloff=5`、`:set so=5`、`:set ignorecase`、`:set ic` などで変えられる。
次の項目は `vimOptionNames` に行が無いので、`:option.set` で変える。

- `yank.highlightMs` と `search.incrementalTimeoutMs`。Vim に対応する設定が無い
- `search.showCount`。`'shortmess'` を別名にすると、ほかのフラグの意味まで受け付けることになる（#320）

`:set incsearch` に当たる真偽の項目は無い。
打つたびの検索を止める設定を持たないためである。
ポップアップの中のバッファで打った `/` と `?` では、設定によらず、打つたびの検索をしない（`internal/editor` の `incSearchQuery`）。

検索の一致の色を消す正規の Ex コマンド `search.clearHighlight` は、Ex コマンドの表にある（#275）。
別名 `:nohlsearch`（`:noh` まで省略できる）は、別名の表の、名前を付け替えるだけの項目である。

字下げの項目は範囲がバッファごとなので、初めの値を段（[「バッファごとの項目の初めの値」](#バッファごとの項目の初めの値)）で決める。
コメントの切り替え（`gc`）は、行の字下げの位置にコメント記号を置くので、`indent.useSpaces` と `tab.width` で字下げの幅を数える。
拡張機能の値は、`optionLayers` の最後の段として当てる（[「拡張機能から変えた値」](#拡張機能から変えた値)）。

コマンドの一覧（`ex.Names`、`editor/list` の `commands`、`:finder.commands`）は、Ex コマンドの表の行の後に、別名の表の行を表の順に並べる（基本設計 6.9「git 連携、ファイラ、ファジーファインダー」）。
別名の表の行は、`:set`（`:se`）、`:nohlsearch`（`:noh`）、設定ファイルの別名の順である。
一覧の行は、名前を付け替えるだけの別名の、付け替えた先の名前を持たない。
`:help` の「設定ファイルの Ex コマンドの別名」の節は、`ex.Aliases.Added` から付け替えた先を出す（#291）。

コマンドラインの補完は、コマンドの一覧、設定の表（`option.Defs`）、`:set` の Vim の名前の対応（`vimOptionNames`）から候補を作る（基本設計 7.4「補う語と候補」、#317、#350）。

`:w` などの既存の Ex コマンドには、点を含む正規の名前がまだ無い。
正規の名前を付けて今の名前を別名へ移すときに、次のことを決める。

- Vim に合わせた名前を、本体の別名の表に残すか、設定ファイルの別名（#291）に移すか
- コマンドの一覧の行に、付け替えた先の名前を持たせるか
