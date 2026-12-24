[基本設計](../basic-design.md) / 7. 設定

### 7.3 設定の表と実行中の変更

設定の項目を 1 つの表で定義し、設定ファイルの読み込みと、実行中に設定を変えるコマンドと読むコマンドが、どれもその表を通る（FR-131）。
Ex コマンドには、正規の名前のコマンドと、それを呼ぶ別名を分けて持つ（FR-132、FR-133）。
2026-11-19 から 2026-11-20 のオーナーとの相談（#264）で次のとおり決め、#264 で実装した。
特定の設定のためだけの分岐は入れず、項目の範囲と型で決まる規則だけで動かす（オーナーの方針）。

#### 設定の表

表の各行は、正規の名前、型（真偽、整数、文字列）、効く範囲（エディタ全体か、バッファごとか）、既定値を持つ（`internal/option` の `Def`。表は `option.Defs`）。
正規の名前は、点で区切った camelCase で、何の設定かが名前で分かるものにする。
Vim の短い名前（`number`）は、何の設定かが名前で分からないので正規の名前にせず、`:set` の別名の層でだけ受け付ける。

| 正規の名前 | 型 | 範囲 | 既定値 | `:set` で受け付ける Vim の名前 | 内容 |
|---|---|---|---|---|---|
| `filetype` | 文字列 | バッファごと | 空 | `filetype` | バッファのファイルの種類（6.7 のファイルの種類の判定）。ステータス行の部品の名前（7.1）と同じで、何の設定かが名前で分かるので、Vim と同じ名前のまま正規の名前にした |
| `lineNumber.show` | 真偽 | エディタ全体 | `false` | `number` | バッファの表示領域の左に行番号の列を出すか（6.7 の「行番号の列」。FR-135）。既定は Vim と同じく出さない |
| `lineNumber.minWidth` | 整数（1 から 20） | エディタ全体 | `4` | `numberwidth` | 行番号の列の最小の列数（FR-136）。範囲は Vim の `'numberwidth'` と同じ |
| `lineWrap.enabled` | 真偽 | エディタ全体 | `false` | `wrap` | 長い行を本文の幅で折り返して描くか（6.7 の「行の折り返し」。FR-156）。既定は折り返さない（Vim と Neovim の既定は折り返す。#300 のオーナーの決め）。同梱の `config.example.jsonc` では折り返す |
| `lineWrap.wordBreak` | 真偽 | エディタ全体 | `false` | `linebreak` | 行を折り返すときに、見た目の行を欧文の単語の切れ目と禁則で決めた位置で切るか（6.7 の「行の折り返し」の「単語の切れ目と禁則」。FR-385）。既定は Vim と Neovim と同じく切らない（文字の切れ目で切る）。`lineWrap.enabled` が偽なら効かない。プレビューの中身も同じ値で切る。同梱の `config.example.jsonc` では切る |
| `whitespace.show` | 真偽 | エディタ全体 | `false` | `list` | タブ文字、空白、ノーブレークスペース、行末を記号で描くか（6.7 の「空白の記号」。FR-170）。既定は Vim と Neovim と同じく描かない。同梱の `config.example.jsonc` では描く。Vim の `'list'` は窓ごとの設定だが、本体には窓が無いので、同じく窓ごとの `'number'` と `'wrap'` に当たる `lineNumber.show` と `lineWrap.enabled` と同じくエディタ全体にした |
| `scroll.margin` | 整数（0 から 9999） | エディタ全体 | `0` | `scrolloff`、`so` | カーソルの行の上と下に残す余白の行数（6.7 の「スクロールと余白」。FR-174）。既定は Vim 9.1 と Neovim 0.12.5 と同じく 0。行を折り返すときは見た目の行で数える。描画と、スクロールの操作と、プレビューのスクロールが、使うたびに読む。Vim の `'scrolloff'` は窓ごとにも持てるが、`lineWrap.enabled` と同じくエディタ全体にした。Vim に上限は無いが、`indent.width` と同じ 9999 にした。同梱の `config.example.jsonc` では、オーナーの nvim と同じ `5` |
| `scroll.sideMargin` | 整数（0 から 9999） | エディタ全体 | `0` | `sidescrolloff`、`siso` | 行を折り返さないときに、カーソルの左と右に残す余白の列数（6.7 の「スクロールと余白」。FR-174）。既定は Vim 9.1 と Neovim 0.12.5 と同じく 0。描画が描くたびに読む。同梱の `config.example.jsonc` では、オーナーの nvim と同じ `8` |
| `search.highlight` | 真偽 | エディタ全体 | `false` | `hlsearch` | 直前の検索のパターンの一致に色を付けるか（6.7 の「検索の一致の色付け」。FR-137）。既定は Vim と同じく付けない |
| `search.ignoreCase` | 真偽 | エディタ全体 | `false` | `ignorecase`、`ic` | 検索のパターンの一致で、大文字と小文字を区別しないか（6.7 の「大文字と小文字の区別」。FR-474）。既定は Vim と同じく区別する。パターンを使うたびに読む。同梱の `config.example.jsonc` では、オーナーの nvim と同じ `true` |
| `search.smartCase` | 真偽 | エディタ全体 | `false` | `smartcase`、`scs` | `search.ignoreCase` が真のとき、パターンに大文字があれば区別するか（同上）。`*` と `#` が決めたパターンでは見ない（FR-476）。パターンを使うたびに読む。同梱の `config.example.jsonc` では、オーナーの nvim と同じ `true` |
| `search.incrementalTimeoutMs` | 整数（1 から 10000） | エディタ全体 | `500` | 無し（Vim の `'incsearch'` の時間の上限は設定にない） | `/` と `?` でパターンを打っている間の、打つたびの検索の時間の上限のミリ秒（6.7 の「打つたびの検索」。FR-153）。超えたらその回は一致を出さない。既定は Vim 9.1 の `'incsearch'` が検索を約 0.5 秒で打ち切る（`:help 'incsearch'`）のに合わせた。Vim の `'redrawtime'`（既定 2000）は `'hlsearch'` の色付けなどの上限で、打つたびの検索には使わない（2026-11-20 に Vim 9.1 の `:set redrawtime?` と `:help 'redrawtime'` で確かめた）。打つたびの検索をしない設定は持たない（#296 のオーナーの決め）ので、下限は 0 でなく 1 にした |
| `search.showCount` | 真偽 | エディタ全体 | `false` | 無し（Vim の `'shortmess'` の `S` に当たるが、`'shortmess'` は多くのフラグをまとめた設定なので別名を作らない） | 検索で動いたときに、メッセージの行の右に一致の件数を出すか（6.7 の「検索の一致の件数」。FR-167）。既定は Vim 9.1 の既定（`'shortmess'` に `S` があり、出さない）に合わせて出さない。同梱の `config.example.jsonc` では出す（オーナーの nvim は Neovim の既定のまま出している）。検索するたびに読む |
| `yank.highlightMs` | 整数（0 から 10000） | エディタ全体 | `0` | 無し（Vim にこの設定が無い） | 本体の `y` でヤンクした範囲に色を付けておくミリ秒（6.7 の「一時的な色付け」。FR-140）。0 なら付けない。名前は、今ある設定（`checkIntervalMs`、`syncTimeoutMs`）にそろえて単位を最後に付けた。既定は、行番号と検索の一致の色付けと同じく、Vim に無い表示を出さない `0` にした。同梱の `config.example.jsonc` では、オーナーの nvim と同じ `300` にした |
| `surround.highlightMs` | 整数（0 から 10000） | エディタ全体 | `200` | 無し（Vim にこの設定が無い） | 囲みの操作（`sa`、`sd`、`sr`）が足した囲みと消した囲みを、色で示しておくミリ秒（4.8 の「足した囲みと消した囲みの色付け」。FR-489）。0 なら示さない。既定は、vim-sandwich の `hi_duration` の既定と同じにした（#818 の決め）。Vim に無い表示を既定で出すのは、囲みの操作の全体が vim-sandwich の既定の動作を写すものだからである |
| `preview.minWindowWidth` | 整数（0 から 10000） | エディタ全体 | `100` | 無し | 項目のプレビュー（1.4 の「項目のプレビュー」。FR-149）を出す窓の幅の境目。窓の幅がこの列数を超えるときだけ出す。既定は fzf-lua の `flip_columns` の既定と同じ |
| `preview.widthPercent` | 整数（1 から 99） | エディタ全体 | `60` | 無し | 窓の幅のうちプレビューに使う百分率。既定は fzf-lua の `winopts.preview.horizontal` の既定（`right:60%`）と同じ |
| `preview.windowWidthPercent` | 整数（10 から 100） | エディタ全体 | `90` | 無し | プレビューを出すときの、中央のポップアップの窓の幅の、開いた client の画面の幅に対する百分率。既定はオーナーの nvim の fzf-lua の `winopts.width`（0.9）と同じ。端末多重化ソフトのポップアップに出すときも、この百分率の幅でポップアップを開く（1.4 の「項目のプレビュー」）。分割したペインでは読まない |
| `icons.show` | 真偽 | エディタ全体 | `true` | 無し | 一覧と木の、ファイルかディレクトリを指す項目の前に、ファイルの種類のアイコンを付けるか（1.4 の「項目のアイコン」。FR-152）。既定はオーナーの決めで付ける。一覧を作り直すときに読む。アイコンの表は設定の `icons` のほかの項目で書き換える（7.1） |
| `indent.useSpaces` | 真偽 | バッファごと | `false` | `expandtab`、`et` | 字下げをスペースで作るか（3.2。FR-160）。既定は Vim と同じくタブ文字で作る。同梱の `config.example.jsonc` では `true` |
| `indent.width` | 整数（0 から 9999） | バッファごと | `8` | `shiftwidth`、`sw` | 字下げの 1 段の幅（3.2。FR-160）。0 なら `tab.width` の値を使う（Vim の `shiftwidth=0`）。Vim の `'shiftwidth'` に上限は無いが、`tab.width` と同じ 9999 にした。同梱の `config.example.jsonc` では `4` |
| `tab.width` | 整数（1 から 9999） | バッファごと | `8` | `tabstop`、`ts` | タブ文字の表示幅（6.7 の「タブ文字の表示幅」。FR-161）。範囲は Vim の `'tabstop'` と同じ（2026-11-21 に Vim 9.1 と Neovim 0.12.5 の `:set ts=0` が `E487`、`:set ts=10000` が `E474` になることを確かめた）。同梱の `config.example.jsonc` では `4` |
| `indent.auto` | 真偽 | バッファごと | `false` | `autoindent`、`ai` | 自動インデントを行うか（3.2。FR-162）。既定は Vim と同じく行わない（Neovim の既定は行う）。同梱の `config.example.jsonc` では `true` |
| `editorConfig.enabled` | 真偽 | エディタ全体 | `true` | 無し | 開いたファイルに当たる `.editorconfig` を読むか（「バッファごとの項目の初めの値」。FR-164）。既定は Neovim 0.12.5 の `g:editorconfig` と同じく読む（Vim 9.1 は同梱の editorconfig のプラグインを `:packadd` するまで読まない）。バッファを開くときに読むので、変えた後に開いたバッファから効く |
| `undo.persist` | 真偽 | エディタ全体 | `false` | `undofile`、`udf` | ファイルのアンドゥの履歴を、保存するときに状態の置き場へ残し、開くときに読み戻すか（4.10。FR-165）。既定は Vim と同じく残さない。同梱の `config.example.jsonc` では `true`。保存するときと開くときに読む |
| `cursor.restore` | 真偽 | エディタ全体 | `false` | 無し | ファイルを閉じたときのカーソルの位置を状態の置き場へ残し、開くときに戻すか（4.10。FR-166）。既定は Vim と同じく戻さない（Vim は `defaults.vim` を読んだときだけ戻す）。同梱の `config.example.jsonc` では `true`。閉じるときと開くときに読む |
| `comment.string` | 文字列（空か、`%s` を含む） | バッファごと | 空 | `commentstring`、`cms` | 行のコメントの形（3.3。FR-169）。`%s` の前と後ろが記号になる。既定は Neovim 0.12.5 と同じく空（Vim 9.1 の既定は `/* %s */` だが、Vim に既定の `gc` は無い）。本体のファイルの種類ごとの既定（下の「バッファごとの項目の初めの値」の 3）に、判定できる種類の値を持つ。空でなく `%s` を含まない値は、表の欄 `option.Def.Contains` で断る（`:set` と `:option.set` は `E537`。Vim 9.1 と Neovim 0.12.5 の `:set cms=//` と同じ番号） |
| `cursorHold.delayMs` | 整数（0 から 60000） | エディタ全体 | `4000` | 無し（`'updatetime'` の別名は、`:set` の別名の表が `internal/command/ex` にあり、#329 では足していない） | 利用者がキーを打たずにこのミリ秒が経ったら、カーソルが止まったとする時間（6.7 の「カーソルが止まった契機」。FR-171）。既定と下限は Vim と Neovim の `'updatetime'` と同じ（2026-11-21 に Neovim 0.12.5 の `:set ut=0` が通り、`:set ut=-1` が `E487` になることを確かめた）。上限は 1 分にした。キーを打つたびに読む。同梱の `config.example.jsonc` では、オーナーの nvim と同じ `100` |
| `diagnostic.popup` | 真偽 | エディタ全体 | `false` | 無し | カーソルが止まったときに、カーソルの行の診断をカーソルの近くの浮かべた窓に出すか（6.7 の「診断のポップアップ」。FR-171）。既定は Vim と Neovim と同じく出さない。真なら、メッセージの行に診断の本文を出さない。同梱の `config.example.jsonc` では `true` |
| `progress.show` | 真偽 | エディタ全体 | `true` | 無し（Vim と Neovim に対応する設定が無い） | 拡張機能の進み具合を、編集の client の画面の右下に重ねて出すか（6.7 の「進み具合の表示」。FR-178）。既定を出すにした理由は同じ節にある。同梱の `config.example.jsonc` でも `true` |
| `progress.doneMs` | 整数（0 から 60000） | エディタ全体 | `3000` | 無し | 終わった進み具合を出しておくミリ秒（FR-178）。既定は fidget.nvim の `done_ttl` の既定（3 秒）と同じ。0 なら終わったらすぐに消す。上限は `cursorHold.delayMs` と同じ 1 分にした |
| `mouse.enabled` | 真偽 | エディタ全体 | `false` | 無し（Vim の `'mouse'` はモードのフラグの文字列で、`:set mouse=a` を真偽に写せないので別名を作らない） | マウスを使うか（3.4。FR-180）。既定は Vim 9.1 と同じく使わない（Neovim 0.12.5 の既定は `nvi`）。描くたびに読み、真なら client の端末にマウスの報告を求める。同梱の `config.example.jsonc` では、オーナーの nvim の `mouse=a` に当たる `true` |
| `mouse.scrollLines` | 整数（0 から 9999） | エディタ全体 | `3` | 無し | ホイールを 1 回回したときに表示領域を送る行数（3.4。FR-182）。既定は Neovim 0.12.5 の `'mousescroll'` の `ver:3` と同じ。0 なら縦に送らない。ホイールの出来事のたびに読む |
| `mouse.scrollColumns` | 整数（0 から 9999） | エディタ全体 | `6` | 無し | 行を折り返さないときに、ホイールを 1 回傾けたときに表示領域を送る列数（3.4。FR-182）。既定は `'mousescroll'` の `hor:6` と同じ。0 なら横に送らない |
| `scrollbar.show` | 真偽 | エディタ全体 | `false` | 無し（Vim と Neovim にスクロールバーの設定は無い） | 表示領域の右端の列に、スクロールバーと印を出すか（6.7 の「スクロールバー」。FR-186）。既定は Vim と Neovim と同じく出さない（#317 の方針）。同梱の `config.example.jsonc` では `true`。描くたびに読む |
| `scrollbar.currentOnly` | 真偽 | エディタ全体 | `false` | 無し | 操作中の client の画面にだけ出すか（FR-186。nvim-scrollview の `current_only`）。既定は nvim-scrollview の既定と同じ。同梱の `config.example.jsonc` では `true` |
| `scrollbar.marks` | 文字列 | エディタ全体 | `diagnostic,search` | 無し | 出す印の種類の名前をコンマで区切ったもの（FR-187。nvim-scrollview の `signs_on_startup`）。知らない名前は読み飛ばす。既定はオーナーの nvim と同じ（nvim-scrollview の既定は、これに `marks` を足したもの） |
| `scrollbar.excludedFileTypes` | 文字列 | エディタ全体 | 空 | 無し | 出さないバッファのファイルの種類をコンマで区切ったもの（FR-186。nvim-scrollview の `excluded_filetypes`）。既定は nvim-scrollview と同じく空 |
| `commandLine.completeMode` | 文字列（`full`、`longest`、`noselect` の語の列） | エディタ全体 | `full` | `wildmode` | コマンドラインの `<Tab>` の補い方（7.4。FR-196）。書き方は Vim の `'wildmode'` と同じで、語の列として読めない値は表の欄 `option.Def.Words` で断る（`:set` と `:option.set` は `E474`。Neovim 0.12.5 の `:set wildmode=foo` と同じ番号）。既定は Vim と Neovim と同じ。`<Tab>` を打つたびに読む。同梱の `config.example.jsonc` では、オーナーの nvim と同じ `longest:full,full` |
| `commandLine.completeIgnoreCase` | 真偽 | エディタ全体 | `false` | `wildignorecase` | コマンドラインの補完で、ファイルとディレクトリの名前の大文字と小文字を区別しないか（7.4。FR-196）。既定は Vim と同じく区別する。候補を集めるたびに読む。同梱の `config.example.jsonc` では `true` |
| `commandLine.popup` | 真偽 | エディタ全体 | `false` | 無し | コマンドラインと検索の入力を、最後の行の代わりに画面の上の中央のポップアップに描くか（7.4 の「画面の上のポップアップ」。FR-215）。既定は Vim と Neovim と同じく最後の行に描く。描くたびに読む。同梱の `config.example.jsonc` では、オーナーの nvim（noice.nvim の `cmdline_popup` と `command_palette`）と同じく `true` |
| `commandLine.historySize` | 整数（0 から 10000） | エディタ全体 | `200` | `history`、`hi` | コマンドラインと検索の入力の履歴に残す件数の上限（7.4 の「入力の履歴」。FR-448）。コマンドラインと検索の履歴のそれぞれに効く。0 なら残さない。範囲は Vim の `'history'` と同じ。既定はオーナーの決め（#733）で、Vim に同梱の `defaults.vim` と同じ（Vim 9.1 の `-u NONE` は 50、Neovim 0.12.5 は 10000）。積むたびと `<Up>` と `<Down>` でたどるたびに読み、上限を下げたときに溢れた分は古いほうから捨てる |
| `commandLine.historyPersist` | 真偽 | エディタ全体 | `true` | 無し | コマンドラインと検索の入力の履歴を、エディタを終えた後も状態の置き場（4.10 の `state.json`）へ残すか（7.4 の「入力の履歴」。FR-449）。既定は Vim 9.1 の `'viminfo'` と Neovim 0.12.5 の `'shada'` の既定と同じく残す（#734）。server を起動して最初のバッファを作るときと、server を終えるときに読み、偽なら読みも書きもしない |
| `completionMenu.height` | 整数（0 から 9999） | エディタ全体 | `0` | `pumheight` | 補完の候補の一覧の行の数の上限（7.4。FR-197）。0 なら画面に収まるだけ出す（Vim と同じ）。描くたびに読む。同梱の `config.example.jsonc` では、オーナーの nvim と同じ `12` |
| `intro.show` | 真偽 | エディタ全体 | `true` | 無し（Vim の `'shortmess'` の `I` に当たるが、`search.showCount` と同じく `'shortmess'` の別名は作らない） | 引数なしで起動したときに起動の案内を出すか（7.2 の「起動の案内」。FR-206）。既定は Vim と Neovim と同じく出す。描くたびに読み、偽を読んだら、その後に真へ戻しても出さない。`:intro` はこの値によらず出す。同梱の `config.example.jsonc` では、出さない書き方をコメントで示す |
| `quitAll.allClients` | 真偽 | エディタ全体 | `false` | 無し（Vim と Neovim に対応する設定が無い） | `:qa`、`:wqa`、`:xa` の範囲を、server に繋いだすべての編集の client に広げるか（1.2 の「`:qa` の範囲」。FR-399）。既定は打った client のタブだけ（FR-124）。コマンドを打つたびに読む。同梱の `config.example.jsonc` では、真にする書き方をコメントで示す |

`lineNumber.show` と `lineNumber.minWidth` は #268 で、`search.highlight` は #275 で、`yank.highlightMs` は #283 で、`preview.*` の 3 つは #288 で、`icons.show` は #295 で、`lineWrap.enabled` は #300 で、`search.showCount` は #320 で、`indent.*` の 3 つと `tab.width` と `editorConfig.enabled` は #318 で、`undo.persist` と `cursor.restore` は #319 で、`comment.string` は #327 で、`whitespace.show` は #328 で、`cursorHold.delayMs` と `diagnostic.popup` は #329 で、`progress.show` と `progress.doneMs` は #340 で、`scrollbar.*` の 4 つは #348 で、`intro.show` は #355 で、`search.ignoreCase` と `search.smartCase` は #812 で、`surround.highlightMs` は #818 で足した。
#355 の issue は名前を実装者に任せていた。出すかの真偽なので、`progress.show` と `scrollbar.show` にそろえて `intro.` の下の `show` にした。
#348 の名前は、nvim-scrollview の設定の名前を camelCase にして `scrollbar.` の下に置いた（`signs_on_startup` は、起動の後に変えても効くので `marks` にした）。
設定の表の型は真偽、整数、文字列だけなので、名前の並びはコンマで区切った文字列にした（Vim の `'listchars'` などと同じ書き方）。
#319 の 2 つの名前は、issue の案のとおりにした。`cursor.restore` には Vim の名前が無い（Vim は設定でなく `defaults.vim` の自動コマンドで戻す）ので、`:set` では受け付けない。
`comment.string` の名前は、#327 の本文の案のとおりにした。
#329 の issue の案は、時間を `diagnostic.popupDelayMs` としていた。時間を待つ仕組みを汎用の契機にしたので、時間は「止まってから時間が経った」契機（Vim の `CursorHold` と `CursorHoldI`。どちらも `'updatetime'` で動く）の設定として、`cursorHold.` の下に 1 つだけ置いた。
表示の変化を拡張機能に知らせる口（#317 の第 3 弾）は、この契機に載せず、この時間も使わない（PR #333 のレビューの裁定要へのオーケストレータの決定。6.7 の「カーソルが止まった契機」）。
#328 の名前は issue の案のとおりにした。記号の名前（7.1）も `whitespace.` の下に置き、設定と記号が同じ機能のものと名前で分かるようにした。
`scroll.margin` と `scroll.sideMargin` は #337 で足した。名前は issue の案のとおりにした。
`mouse.enabled`、`mouse.scrollLines`、`mouse.scrollColumns` は #343 で足した。issue は名前を実装者に任せていた。Neovim の `'mousescroll'` の 2 つの値を、行と列の 2 つの項目に分けた。
`commandLine.completeMode`、`commandLine.completeIgnoreCase`、`completionMenu.height` は #350 で足した。issue は名前を実装者に任せていた。補い方と大文字と小文字の区別はコマンドラインの補完のものなので `commandLine.`（設定の `keymap` のモードの名前と同じ）の下に置き、一覧の高さは後に作るインサートモードの補完の一覧も同じ上限を使う（Vim の `'pumheight'` と同じ）ので、補完の一覧の名前の `completionMenu.` の下に置いた。`:set` の別名は、オーナーの nvim の設定が長い名前で書いているので、長い名前（`wildmode`、`wildignorecase`、`pumheight`）だけを受け付ける。
`quitAll.allClients` は #603 で足した。issue は名前を `quitAll.scope`（語は `client` と `server`）と案にし、既にある名前の付け方に合わせて変えてよいとしていた。設定の表には 1 つの語だけを取る型が無く、`option.Def.Words`（語の列）では `client:server` や空の値も通ってしまうので、真偽にし、`scrollbar.currentOnly` と同じく範囲を名前に入れた。
`commandLine.popup` は #359 で足した。issue は名前を実装者に任せていた。描く場所を選ぶ真偽で、`diagnostic.popup` と同じく「ポップアップに出すか」を `popup` にし、コマンドラインの設定なので `commandLine.` の下に置いた。検索の入力も同じ場所に描くが、検索はコマンドラインの行の編集を使う（`internal/command` の `cmdlineKey`）ので、名前を分けていない。Vim と Neovim に対応する設定は無いので、`:set` の別名は作らない。
`commandLine.historySize` は #733 で足した。issue は名前を実装者に任せ、案を `commandLine.historySize` としていたので、案のとおりにした。検索の入力も同じ上限を使う（Vim の `'history'` と同じ）が、`commandLine.popup` と同じく検索はコマンドラインの行の編集を使うので、名前を分けていない。`:set` の別名は、Vim の名前の `history` と省略形の `hi` を受け付ける。
`commandLine.historyPersist` は #734 で足した。issue は名前を実装者に任せていた。残す履歴の件数の `commandLine.historySize` と並べて `commandLine.` の下に置き、`undo.persist` にそろえて `persist` を使った。Vim の `'viminfo'` と Neovim の `'shada'` は、履歴のほかに印やレジスターなども決める別の形の設定なので、`:set` の別名は作らない。
#318 の 4 つの名前は、issue の案のとおりにした。インデントの文字と幅は `indent.` の下に、タブ文字の表示幅は字下げに限らない（行の途中のタブ文字も描く）ので `tab.` の下に置いた。
`preview.*` の名前は、何の窓の何の値かが分かるように、窓の幅の境目（`minWindowWidth`）、プレビューの割合（`widthPercent`）、窓の割合（`windowWidthPercent`）にした（fzf-lua の `flip_columns` は、何を反転するのかが名前から分からないため写さなかった）。

値の入れ物（`option.Values`）は、項目ごとに値を入れた回数も数える（`option.Values.Revision`。#275）。
同じ値を入れ直しても増え、項目の名前によらず数える。
値が同じままでも設定し直したことを、使う側が見分けるためで、一致の色を消した状態（`:search.clearHighlight`）が、`search.highlight` を設定し直したときに効かなくなるのに使う（6.7）。
`ex.Options` の口にも、回数を読む `Revision` を足した。

表は、基本設計 2 章の土台の層の新しいパッケージ `internal/option` に置いた。
表を引くのは、設定ファイルを読む `internal/config` と、Ex コマンドを解析する `internal/command/ex` で、どちらも機能の層にあり、互いに import できないためである。
`internal/option` は他のパッケージを import しない。
値は `internal/editor` が持つ。範囲がエディタ全体の項目は `Editor` に 1 つ、バッファごとの項目はバッファごとに 1 つの `option.Values` に持つ。

| 範囲 | 初めの値 | 実行中に変えたとき |
|---|---|---|
| エディタ全体 | 設定ファイルの値。書かなければ表の既定値 | 値を変えるだけにする。描画などの使う側が、使うたびに今の値を読む。その項目のためだけの処理は呼ばない |
| バッファごと | バッファを開くときに決まる。`filetype`（表の欄 `option.Def.Detected`）は、今どおり設定の `fileTypes` の対応表と自動の判定で決まる。ほかの項目は、次の「バッファごとの項目の初めの値」の段を当てて決まる（#318） | 項目の名前によらず、拡張機能へバッファの属性を知らせ直す（`exthost.Host.UpdateBuffer`。別名で保存したときと同じ経路で、`buffer/open` を新しいパスとファイルの種類で送り直し、ファイルの種類の契機で拡張機能を起動する。FR-14、FR-134）。ファイルの種類が変わったら、段を当て直す（#318） |

設定ファイルでは、点で区切った名前を入れ子のキーとして書く（`"lineNumber": { "show": true }`）。
値は項目の型の JSON の値（`true`、整数、文字列）で書く。
範囲がエディタ全体の項目はエディタの初めの値に、範囲がバッファごとの項目はバッファを開くときの初めの値になる（#318。FR-163。#264 では範囲がバッファごとの項目を書けなかった）。
ファイルから判定して決める項目（`option.Def.Detected`。`filetype`）を書けば、位置付きの誤りとして知らせて使わない（`config.jsonc:1:3: filetype はバッファを開くときに決まる設定なので、設定ファイルには書けない`）。
この規則は範囲と表の欄で決め、項目の名前では分けない（`internal/config` の `source.option`）。
表の項目の名前の最上位の段は、既存の項目（`keymap`、`tabline` など）と重ねない。既存の項目を先に読むためである。
例外は `icons` で、`icons.show` を、アイコンの表の項目（7.1）を読む `source.icons` が表の項目として読む（#295）。
重ねていないことは、表のすべての項目を `config.Parse` に読ませるテスト（`TestOptionDefsReadByParse`）が確かめる。
今の設定ファイルの項目（`fixendofline`、`autoread` など）を表へ移すかは、#264 では扱わない（10 章）。

値を項目に入れる経路は、型の変換と値の検査を分ける。
型の変換は経路ごとに持ち（コマンドラインの文字列からは `option.Def.Parse`、設定ファイルの JSON の値からは `internal/config` の `source.convertOption`）、
値の検査は、どの経路も同じ `option.Def.Check` を通す（`option.Values.Set` も通す）。
#264 の時点の検査は型だけである。項目ごとの制約（文字列の列挙、整数の範囲）を表に足すときは `Check` で確かめ、どの経路にも効くようにする（FR-131）。
#268 で、整数の範囲を表の欄（`option.Def.Range`。`nil` なら範囲を限らない）にし、`Check` が範囲の外の値を、下限より小さい（`option.ErrBelowMin`）と上限より大きい（`option.ErrAboveMax`）に分けて断るようにした。
どちらも `option.ErrOutOfRange` を包む。
検査は項目の名前で分けない（`lineNumber.minWidth` のための分岐は無い）。
誤りの出し方は経路ごとに持つ。

| 経路 | 下限より小さい値 | 上限より大きい値 |
|---|---|---|
| `:option.set` と `:set` | `E487`（Vim 9.1 の `:set numberwidth=0` と同じ番号） | `E474`（Vim 9.1 の `:set numberwidth=21` と同じ番号） |
| 設定ファイル | 位置付きの誤り（`{ "lineNumber": { "minWidth": 0 } }` なら `config.jsonc:1:31: lineNumber.minWidth は 1 から 20 の整数にする: 0`）として知らせ、値を入れずに表の既定値を使う | 同左 |

Vim 9.1 は、下限が 0 の項目の負の値（`:set textwidth=-1`）も `E487` にする（2026-11-20 に確かめた）ので、下限の側を `E487` にする規則は下限によらない。

#327 で、文字列の項目の空でない値が含まなければならない文字列を表の欄（`option.Def.Contains`。空なら制約を置かない）にし、`Check` が含まない値を `option.ErrMissingContains` で断るようにした（`comment.string` の `%s`）。
`:option.set` と `:set` では `E537`（Vim 9.1 と Neovim 0.12.5 の `:set commentstring=//` と同じ番号。2026-11-21 に確かめた）にし、設定ファイルでは「の値が正しくない」の位置付きの誤りにする。
検査は項目の名前で分けない。

#350 で、文字列の項目の値を語の列として読む規則を表の欄（`option.Def.Words`。`option.WordList` で、語の候補と部分の数の上限を持つ。nil なら制約を置かない）にし、`Check` が読めない値を `option.ErrInvalidWords` で断るようにした（`commandLine.completeMode`）。
読み方は Vim 9.1 と Neovim 0.12.5 の `'wildmode'`（`check_opt_wim`）と同じで、コンマで区切った部分（4 つまで）をコロンで区切った語の列として読み、末尾の区切りは受け付け、空の語と 5 つ目の部分は断る（2026-11-22 に Neovim 0.12.5 の `:set wildmode=full:` が通り、`:set wildmode=:full`、`full,,full`、`full,full,full,full,` が `E474` になることを確かめた）。
`:option.set` と `:set` では `E474` にし、設定ファイルでは語の一覧を添えた位置付きの誤りにする。
読んだ部分の列は、コマンドラインの補完（7.4）が `option.WordList.Parse` で読み直す。補完で値の候補を出すとき（`:set wildmode=<Tab>`）も、この欄の語を候補にする。

整数の値の文字列は、コマンドラインからも設定ファイルの JSON の数からも、同じ `option.ParseInt` で読む。
数字だけの文字列が Go の `int` に収まらなければ、正なら `option.ErrAboveMax`、負なら `option.ErrBelowMin` を返し、範囲の外の値と同じ誤りにする（PR #272 のレビューの推奨 2）。
Vim 9.1 も、`:set numberwidth=99999999999999999999` と `=2147483648` を `E474`、`=-99999999999999999999` を `E487` にする（2026-11-20 に確かめた）。
範囲の無い整数の項目で収まらない値は、`:option.set` では `E474`（値を読めない）になる。

名前の無いバッファに `:w ファイル` で名前を付けたとき、ファイルの種類は、空のときだけ新しい名前と 1 行目の shebang から判定し（6.7）、`:set filetype=` で決めた種類は残す（Vim 9.1 も、`'filetype'` が空のときだけ判定し直す。2026-11-20 に確かめた）。
空のファイルから書き始めて種類を決め、拡張子の無い名前で保存しても、種類が消えないようにするためである。

ファイルから開き直したときは、バッファごとの項目を初めの値に戻す（`internal/editor` の `resetBufferOptions`）。
項目の名前によらずそれまでの値をすべて捨て、ファイルを開くときに決まる値（ファイルの種類の判定）だけを入れ直して、拡張機能へ知らせ直す。
この規則を当てるのは次の 2 つである。

| 場合 | 理由 |
|---|---|
| `:e` と `:e!` の読み直し | Vim 9.1 も、`:set ft=text` の後の `:e` と `:e!` で `'filetype'` を判定し直す（2026-11-20 に `filetype on` で確かめた） |
| 起動したときの名前の無いバッファを、`:e ファイル` で開いたファイルのバッファとして使い回すとき | 名前の無いバッファで決めた値を、開いたファイルへ引き継がない（Vim は別のバッファを作る） |

外での変更の読み直し（`autoread` と、W11〜W13 の問いの (L)oad File）では戻さない。
Vim 9.1 も、`autoread` で読み直したときは `'filetype'` を残す（2026-11-20 に `:checktime` で確かめた）。

#### バッファごとの項目の初めの値

2026-11-21 のオーナーとの相談（#318）で、範囲がバッファごとの項目（`filetype` を除く）の初めの値を、次の段を順に当てて決めることにした（FR-163、FR-164）。
後に当てた段の値が勝つ。段を当てるのは `internal/editor` の `refreshOptionLayers` で、段の並びは `optionLayers` の 1 か所にある。
利用者が `:option.set` と `:set` で変えた値は段に入れず、どの段の値よりも勝つ（下の「バッファごとの項目の値の優先順」）。

| 順 | 段 | 置き場所 |
|---|---|---|
| 1 | 表の既定値 | `option.Def.Default`。Vim の既定に合わせる |
| 2 | 設定ファイルの最上位に書いた値 | `config.Config.Options`（`"indent": { "width": 4 }`） |
| 3 | 本体のファイルの種類ごとの既定 | `option.FileTypeDefaults`。`go` と `make` は `indent.useSpaces` を `false`、`indent.width` を 0 にする。#327 で、判定できる種類と `lua` の `comment.string` を足し、#629 で、shebang で決まる `zsh`、`fish`、`ruby`、`perl` を足した（Vim 9.1 と Neovim 0.12.5 の ftplugin から写した。値が違う `c` は Neovim の `// %s`。`json` は ftplugin と同じく空） |
| 4 | 設定ファイルのファイルの種類ごとの値 | `config.Config.FileTypeOptions`（`"fileTypeOptions": { "go": { "tab": { "width": 4 } } }`） |
| 5 | 開いたファイルに当たる `.editorconfig` の値 | `internal/editorconfig` で読み、`internal/editor` の `editorConfigOptions` で写す |
| 6 | 拡張機能が `option/set` で入れた値（#349。FR-190） | `bufferState.extOptions`。下の「拡張機能から変えた値」 |

オーナーの決めの順（本体の既定、設定ファイルの値、設定ファイルのファイルの種類ごとの値、`.editorconfig`、プロジェクトの整形ツールの設定）に、本体のファイルの種類ごとの既定を足した。
本体のファイルの種類ごとの既定は、Vim 9.1 と Neovim 0.12.5 の runtime の `ftplugin/make.vim` と `ftplugin/go.vim` が、どちらも `setlocal noexpandtab softtabstop=0 shiftwidth=0` とすることから持つことにした（2026-11-21 に読んだ。Makefile のレシピはタブ文字で始め、Go は gofmt がタブ文字で字下げする）。
#318 の本文は、これを本体の既定の段（1）に置き、設定ファイル（2、3）で上書きできるようにするとしていたが、設定ファイルの最上位の値（2）の後、ファイルの種類ごとの値（4）の前に置いた。
Neovim は、利用者の設定（`init.lua` の `:set`）の後に ftplugin を当てるので、最上位に `expandtab` を書いても Go と Makefile はタブ文字で字下げする（オーナーの nvim も `expandtab` を全体に書き、Go はタブ文字になる）。
本体の段 1 に置くと、同梱の設定の例のように最上位で `indent.useSpaces` を `true` にしたとき、Makefile のレシピがスペースで字下げされて動かなくなる。
本体のファイルの種類ごとの既定を変えるときは、設定ファイルの `fileTypeOptions` に書く。

| いつ当てるか | 当て方 |
|---|---|
| バッファを開くとき（`newBuffer`） | ファイルの種類を判定し、`.editorconfig` を読み（`bufferState.editorConfig` に覚える）、段を 1 から当てる |
| ファイルから開き直したとき（`:e`、`:e!`）と、名前の無いバッファを開いたファイルのバッファとして使い回すとき（`resetBufferOptions`） | 上と同じ。`:set` で変えた値は捨てる |
| ファイルの種類が変わったとき（`:set filetype=`。`optionAccess.Set` から `changeFileTypeOptions`） | 段を 1 から、新しい種類で当て直す。`.editorconfig` は読み直さず、開いたときに読んだものを当てる。新しい種類の段（`optionLayer.perType`。本体と設定ファイルのファイルの種類ごとの値）が値を持つ項目だけ、`:set` で変えた値を隠して段の値を使い（`bufferState.masked`）、ほかの項目の `:set` の値は残す。前の種類が隠した項目は、新しい種類の段が値を持たなければ `:set` の値に戻る。隠した項目も、後で `:set` で変えればその値を使う。項目の名前では分けず、ファイルの種類の値が、段を当てたときの種類（`bufferState.layeredType`）から変わったかと、段が値を持つかで決める |
| 名前の無いバッファに名前を付けたとき（`:w ファイル`。`renameBufferOptions`） | `.editorconfig` を新しい名前で読み直す。名前からファイルの種類が決まって変わったなら、上の行と同じく当て直す（新しい種類の段が値を持つ項目だけ `:set` の値を隠す）。変わらなければ、段の値を作り直すだけにし（`refreshOptionLayers`）、`:set` の値を残す。どちらも段の並びは `optionLayers` のとおりで、`.editorconfig` がどの段かを前提にしない。Neovim 0.12.5 は、`:w ファイル` では `BufFilePost` が起きないので `.editorconfig` を読まず、`:file` と `:saveas` では `.editorconfig` の項目を今の値の上に当てる（`:set ts=5` の後なら `.editorconfig` の値になる）。本体は `:w ファイル` で読み、`:set` の値を残す（`docs/vim-differences.md`） |

Vim の `FileType` と比べた（2026-11-21 に Neovim 0.12.5 で、`.editorconfig` に `indent_size = 2` を書いた `.txt` のファイルを開き、`:set ft=go` を打った）。
Neovim は `FileType` で ftplugin を当て直すので、`'shiftwidth'` が `.editorconfig` の 2 から go の ftplugin の 0 になる。本体は、開いたときと同じく `.editorconfig` の段を最後に当てるので、2 のまま残る。
ファイルを開いたときの値の決まり方と、種類を変えたときの決まり方を同じにするために、この形にした。
`:set` の値は、Neovim に合わせた（PR #324 の再レビューの推奨。オーケストレータの判断）。Neovim は ftplugin が触る項目だけを `setlocal` で変え、前の種類の ftplugin が変えた項目は `b:undo_ftplugin` で全体の値（`:set` の値）に戻すので、ftplugin が触らない項目の `:set` の値は残る。
本体の「新しい種類の段が値を持つ項目」は、Neovim の「ftplugin が触る項目」に当たる。
2026-11-21 に Neovim 0.12.5 で、`:enew` と `:set sw=3 et ts=5 ai` の後に `:w n.c` を打つと 4 つとも残り、`:w n.go` と `:w Makefile` は `et` と `sw` だけが go と make の値（`noet`、`sw=0`）になり、`:w n.txt` は 4 つとも残った。`:set ft=go` の後の `:set ft=c` は、`et=1`、`sw=3` に戻った。本体も同じになる（`internal/editor` の `TestFileTypeChangeKeepsOtherSetValues`）。#318 の初めの実装は `:set` の値をすべて捨てていた。

`.editorconfig` の読み方は次のとおりである（`internal/editorconfig`）。

| 項目 | 決めたこと |
|---|---|
| 探し方 | EditorConfig の仕様（https://spec.editorconfig.org/）に合わせた。ファイルのディレクトリから親のディレクトリへ順に探し、近いファイルの値が勝つ。前文に `root = true` と書いたファイルで止まる。1 つのファイルの中では、当たるセクションのうち後に書いたものの値が勝つ。値が `unset` の項目は書かなかったものとして扱う（遠いファイルの値も打ち消す） |
| glob | 仕様の `*`、`**`、`?`、`[seq]`、`[!seq]`、`{s1,s2}`、`{num1..num2}`、`\` を、外部ライブラリを足さずに自前で書いた（`editorconfig.Match`）。仕様の例は `editorconfig_test.go` に、EditorConfig の公式のテスト（`editorconfig-core-test` の `glob/braces.in` と `glob/star_star.in`）の 98 件は `core_test.go` にある。`,` を含まない `{s}` は `{` と `}` で囲んだ文字どおりの並びに当て（`{word,{also},this}` は `{also}` に当たる）、`{num1..num2}` は 0 から始まる 2 桁以上の数字（`060`）に当てない（PR #324 のレビューの推奨 3）。`/` を含むセクションは `.editorconfig` のあるディレクトリからのパスに当て、含まないセクションはどの深さのファイルの名前にも当てる |
| 読む項目 | `indent_style`、`indent_size`、`tab_width` の 3 つだけである（#318 の決め）。`end_of_line`、`charset`、`trim_trailing_whitespace`、`insert_final_newline`、`max_line_length` は読まない（`docs/usage.md` に書いた） |
| 写し方 | Neovim 0.12.5 の `runtime/lua/editorconfig.lua` に合わせた。`indent_style = space` は `indent.useSpaces` を `true`、`tab` は `false` にし、`tab` で `indent_size` が無ければ `indent.width` を 0 にする。`indent_size` は `indent.width` にし、`tab_width` が無ければ `tab.width` も同じ値にする。`indent_size = tab` は `indent.width` を 0 にする。`tab_width` は `tab.width` にする |
| 正しくない値 | その項目だけを使わず、ログに残す（Neovim は項目ごとに警告を出す）。範囲の外の幅（`tab_width = 0`）も、設定の表の検査（`option.Def.Check`）で断る |
| 読む時点 | バッファを開くとき、`:e` で開き直すとき、名前の無いバッファに `:w ファイル` で名前を付けたときである。Neovim の `plugin/editorconfig.lua` は `BufNewFile`、`BufRead`、`BufFilePost` で読み、`:w ファイル` では `BufFilePost` が起きないので読まない（2026-11-21 に確かめた）。本体は、名前を付けた後のファイルに当たる値を使えるように、`:w ファイル` でも読む。開いた後に `.editorconfig` を書き換えても、そのバッファには効かず、`:e` で開き直すと効く（2026-11-21 に Neovim 0.12.5 で確かめた） |
| 止め方 | エディタ全体の設定 `editorConfig.enabled`（Neovim の `g:editorconfig`）を `false` にする。名前の無いバッファとポップアップのバッファ（プレビューを含む）は読まない |

Neovim は、`indent_size` を書くと `'softtabstop'` を `-1`（`'shiftwidth'` と同じ）にするので、`indent_style = tab` と `indent_size = 4` を書いたファイルでは、`<Tab>` と `<BS>` が `'softtabstop'` の動きをする。
本体は `'softtabstop'` を `indent.useSpaces` に合わせて決める（3.2）ので、タブ文字のときは `'softtabstop'` が 0 の動きになる（`docs/vim-differences.md`）。

##### バッファごとの項目の値の優先順

範囲がバッファごとの項目の値は、バッファごとに 2 つに分けて持つ（PR #324 のレビューの必須 2）。

| 持つもの | 中身 | 作り方 |
|---|---|---|
| `bufferState.layered` | 段を順に当てた値 | `refreshOptionLayers` が `Editor.layers`（`optionLayers` の写し）の段を順に当てて作り直す |
| `bufferState.options` | 利用者が `:option.set` と `:set` で変えた値と、ファイルから判定して決める項目（`filetype`）の値 | `optionAccess.Set` が入れる。`applyOptionLayers`（開いたとき、`:e`）が `filetype` のほかを捨てる。ファイルの種類が変わったときは捨てず、新しい種類の段が値を持つ項目だけを隠す（`bufferState.masked`。`changeFileTypeOptions`） |

読むときは、`options` に値があればそれを、無ければ `layered` の値を使う（`bufferState.option`。`option.Values.Lookup` で値を入れたかを見分ける）。
このため、段の値を後から作り直しても、利用者が変えた値はどの段の値よりも勝つ。

#318 の時点で、拡張機能から設定を変える口の形を、`optionLayers` の `.editorconfig` の後に段を 1 つ足し、値が届いたら `refreshOptionLayers` を呼ぶものと決めておいた。
利用者の `:set sw=2` の後に拡張機能の値（`indent.width` 4）が届いても、`:set` の値が勝つ。
範囲がバッファごとの項目を `:set` で変えるたびに `notifyBufferAttrs` が拡張機能へ `buffer/open` を送り直すが、
拡張機能が `buffer/open` を受けて値を送り直しても、値は段に入るので `:set` の値を上書きしない。
これを、`Editor.layers` の末尾に段を足しただけで確かめるテスト（`internal/editor` の `TestOptionLayerAddedLater`）で確かめた。開いたとき、`:set` の後、段の値が後から届いたとき、`:set filetype=` の後、名前を付けたときの値を比べる。
#349 で、この形のとおりに段 6 を足した（次の「拡張機能から変えた値」）。

##### 拡張機能から変えた値

#349 で、拡張機能が `option/set`（5.3）で設定の項目の値を変える口と、`option/get` で今の値を読む口を作った（`internal/editor` の `options.go`。FR-190〜FR-192）。
issue が実装者に任せた点は、次のとおりに決めた（どれも仮）。

| 点 | 決めたこと | 理由 |
|---|---|---|
| 拡張機能ごとに段を分けるか | 値は拡張機能の ID ごとに分けて持ち（`bufferState.extOptions`、`Editor.extOptions`）、段 6 は 1 つにまとめる。同じ項目に複数の拡張機能が値を入れたら、宣言ファイルを先に読んだ拡張機能（`exthost.Host.Rank` の小さいもの）の値を使う | 届いた順で勝ち負けを決めると、拡張機能の起動の速さで値が変わる。宣言ファイルを読んだ順は、本体の操作の提供者の選び方（5.5）と同じ順で、利用者の拡張機能のディレクトリに置いた拡張機能が同梱のものより勝つ。分けて持つので、止まった拡張機能の値だけを外せる |
| 値の渡し方 | `options` に書いた項目だけを変え、書かなかった項目は前の値のままにする。`null` で取り下げる | 1 つの項目だけを変えたいスクリプトと、持つ項目をまとめて送り直す整形ツールの拡張機能（取り下げる項目を `null` で送る）の両方に使える |
| 誤り | 名前と値をすべて確かめてから入れ、1 つでも誤りがあればどの値も入れない。表に無い名前、`filetype`（`option.Def.Detected`）、範囲の合わない項目（`buffer` を書いたときのエディタ全体の項目と、省いたときのバッファごとの項目）、型の違う値（`option.Def.ParseJSON`）、範囲の外の値（`option.Def.Check`）を断る | 一部だけを入れると、拡張機能が本体の値を知らないまま食い違う。値の検査は `:option.set` と同じ `Check` を通す（FR-131） |
| ファイルの種類が変わったとき | 拡張機能の値は捨てない。ファイルの種類が変わった後に、各拡張機能がそのバッファへ送る最初の `option/set` のうち、`fileType`（値を決めたファイルの種類）が今のファイルの種類と同じものは、本体のファイルの種類ごとの段と同じく、値を書いた項目の `:set` の値を隠す（`bufferState.masked` と同じ読み方の `extMaskState`）。ファイルの種類の変更と関係なく届いた値（2 つ目からの `option/set`。設定ファイルを保存した、など）、種類の合わない値、`fileType` の無い値、バッファを開いたとき（と `:e`）の値は隠さない。変わった後、値が届く前に利用者が `:set` で変えた項目も隠さない。隠した項目も、後で `:set` で変えればその値を使う。隠させた拡張機能が値を取り下げるか止まったら、隠すのをやめる。止まった拡張機能の最初の値を受け取った印も消すので、起動し直した拡張機能が送る最初の値（種類が今と同じもの）で隠し直し、止まる前と後で勝ち負けが変わらない（PR #352 の再レビューの推奨 1）。`fileType` が今の種類と違う値（種類が変わる前に決めた、遅れて届いた値）は、成功で応答して捨て、段に入れない（同じく推奨 4。送り直さない拡張機能で前の種類の値が残らないように）。隠させたい拡張機能は、前と種類の違う `buffer/open` を受けるたびに、値が同じでも送る（A→B→A と続けて変わったとき、本体は A に戻った後の最初の値を待つ。同じく必須 1） | PR #352 のレビューの推奨 9（裁定要）へのオーケストレータの決め（2026-11-22）。issue の「`masked` の規則」のとおりで、Neovim の ftplugin が `:set` の値を上書きするのと同じ考え方である。第 3 弾の拡張機能（言語ごとに `comment.string` を入れるなど）を ftplugin に当たるものとして使えるようにする。拡張機能は `buffer/open` を受けてから非同期に値を送るので、`changeFileTypeOptions` の時点では新しい種類の値がまだ無く、届いたときに隠す。`fileType` で、変わる前の種類の遅れた値を見分ける |
| `:e` で開き直したとき | 拡張機能の値は捨てない | `:e` の後に本体は、ファイルの種類が変わらなければ `buffer/open` を送り直さない（`notifyBufferAttrs` は属性が変わったときだけ送る）ので、捨てると拡張機能に送り直す契機が無い |
| エディタ全体の項目 | 拡張機能から変えられる。拡張機能の値は設定ファイルの値に勝ち、利用者が `:option.set` と `:set` で変えた項目（`Editor.userOptions`）には当てない（`applyEditorOption`） | オーナーの方針「設定できるものは、すべて API から呼べるようにする」。勝ち負けは、バッファごとの項目の段（設定ファイル < 拡張機能 < `:set`）と同じ順にした。エディタ全体の項目には段が無いので、拡張機能の値は `Editor.options` に写し、使う側（描画など）の読み方は変えない |
| 拡張機能が止まったとき | 異常で終わった（再起動の待ち）、無効になった、`:ext sync` で止めた（未起動へ戻った）ときに、その拡張機能の値をすべて取り下げる（`clearExtOptions`）。バッファごとの項目は段を作り直し、エディタ全体の項目はほかの拡張機能の値か設定ファイルの値に戻す | 表示のデータ（色、診断、印、部品の中身、進み具合）と同じ扱い（6.7）。起動し直した拡張機能は、全文の `buffer/open` を受けて値を送り直せる |
| 今の値を読む口 | `option/get` を足す。`editor/state` には足さない | `editor/state` は編集の状態の問い合わせで、MCP の拡張機能が全項目を毎回受け取ることになる。`option/get` は、名前を並べるか、範囲のすべての項目を読む。返すのは本体が使う値（`:set` の値、拡張機能の値、段の値を重ねたもの）である |
| バッファの属性の知らせ直し | `option/set` では `notifyBufferAttrs` を呼ばない | 拡張機能は `filetype` を変えられず、パスとファイルの種類が変わらないので、送り直すものが無い。送り直すと、`buffer/open` を受けて値を送る拡張機能と行き来になる |

`:verbose set` に当たる、どの段から値が来たかを見る手段は、本体にまだ無い（#349 の issue の「あれば」）。

#### `:option.set`、`:option.get`、`:option.toggle`

| コマンド | 動作 |
|---|---|
| `:option.set <名前> <値>` | 表で名前を引き、値を型に合わせて読んで設定する。真偽は `true` と `false`、整数は 10 進（先頭の `-` を許し、`+` と `0x` は許さない）、文字列は名前の後の空白の後の行末まで（`\|` も含み、空も許す）とする。値の末尾の空白は、型によらず除いて読む（#264 の本文の「空白の後の行末まで」との違い。PR #266 のレビューを受けたオーケストレータの判断で、今の項目に末尾の空白を入れたい値は無いため。末尾に空白を打つと、真偽と整数は誤りの理由が見えない `E474` と `E521` になり、`filetype` は `go ` になって拡張機能の契機に当たらなかった） |
| `:option.get <名前>` | `<名前>=<値>` の形でメッセージの行に出す。同じコマンドラインで続けて読んだ値は、空白で区切って同じ行に足す |
| `:option.toggle <名前>` | 真偽の項目の今の値を読み、反対の値を設定する（#299。FR-155）。読み書きは `:option.get` と `:option.set` と同じ口（`ex.Options`）を通す。真偽でない項目と、名前の後に続く文字は `E488`（Vim 9.1 の `:set filetype!` と同じ番号）にする |

- バッファごとの項目は、カーソルのあるバッファ（Ex コマンドを実行したバッファ）の値を変える、または読む。`internal/editor` が、バッファごとに読み書きの口（`ex.Options`）を作り、`ex.State.Options` に入れる
- 知らない名前は `E518`、真偽でない値は `E474`、整数でない値は `E521`、名前が無ければ `E471`、`:option.get` の名前の後に文字が続けば `E488` にする（Vim 9.1 の `:set` の番号に合わせた。2026-11-20 に確かめた）
- 名前は省略できない。範囲と `!` は取らず、付ければ `E481` と `E477` にする。`:g` の cmd の中では使えない（`E319`）
- 正規の名前の Ex コマンドは、拡張機能のコマンド（`:acp.prompt`）と同じく点を含む。点を含む名前は、拡張機能のコマンドの ID と同じく、空白、`|`、`!` の手前までを名前として読む。コマンドの実行（`runOne`）と、範囲がウィンドウの番号かの判定（`addrKindAt`）は、同じ読み方（`ex.readName`）を使う
- 本体の表に名前があれば本体のコマンドを先に使う規則（6.7 の「操作の引数とコマンドラインからの呼び出し」）に従い、`option.set` という ID の拡張機能のコマンドがあっても本体のコマンドを使う

#### 別名の表と `:set`

Ex コマンドの別名は、Ex コマンドの表（`internal/command/ex` の `commands`）とは別の表で定義する。
別名の表は、本体に書いた行（同じパッケージの `builtinAliases`）から始まる `ex.Aliases` で、設定ファイルの別名（#291）はこの表の後ろに足す（次の「設定ファイルの別名」）。
別名の表の各行は、受け取ったコマンドラインを正規のコマンドの呼び出しへ変換する。
名前は、Ex コマンドの表を先に引き、無ければ別名の表を引く（`ex.Aliases.resolve`）。
行は次の 2 種類を持てる。

| 種類 | 変換 | 使うもの |
|---|---|---|
| 名前を付け替えるだけの項目（`target`） | 付け替えた先の正規のコマンドを、範囲、`!`、引数をそのまま渡して実行する | 後で既存の Ex コマンドに正規の名前を付け、今の名前（`:w` など）を別名へ移すとき |
| 変換を持つ項目（`expand`） | 引数を読み、正規のコマンドの呼び出しの文字列（`option.set filetype go`）を作って、同じ Execute の中で 1 つずつ実行する。範囲と `!` は取らない | `:set` |

反転の書き方（`:set 名前!`）は、正規のコマンド `:option.toggle` の呼び出しに変換する（#299。FR-155）。
#264 では、変換の中で `:option.get` に当たる読み出しをしてから `:option.set` に当たる設定をしていたが、`keymap` から反転を呼べるように（7 章の「`keymap` の Ex コマンド」）、反転を正規のコマンドにした。
別名の表は、`internal/command/ex` の中に Ex コマンドの表と別に置いた。
別名は正規のコマンドを名前で引いて実行するので、Ex コマンドの表と同じパッケージにあれば、層の規則を越えずに済むためである。

`:set`（省略形は Vim と同じく `:se` まで）が受け付ける書き方は次の 6 つである。
Vim との完全な互換は目指さない（オーナーの方針。設計の筋の良さを優先する）。

| 書き方 | 変換先 |
|---|---|
| `:set <Vim の名前>` | 真偽の項目なら `option.set <正規の名前> true`。それ以外の項目は `option.get <正規の名前>`（Vim の `:set ft` が値を出すのと同じ。#264 の本文に無い点を実装で決めた） |
| `:set no<Vim の名前>` | `option.set <正規の名前> false`。真偽でない項目は `E474` |
| `:set <Vim の名前>!` | `option.toggle <正規の名前>`。真偽でない項目は、`:option.toggle` が `E488` にする |
| `:set <Vim の名前>=<値>` | `option.set <正規の名前> <値>` |
| `:set <Vim の名前>?` | `option.get <正規の名前>` |
| `:set <名前> <名前> …` | 空白で区切った引数ごとに上のどれかへ変換し、左から順に実行する。途中の引数が誤りなら止め、前の引数の設定は残す（Vim 9.1 の `:set ts=4 foo ts=8` と同じ） |

- Vim の名前から正規の名前への対応は、`:set` の別名（`internal/command/ex` の `vimOptionNames`）が持つ。#264 で持つ対応は `filetype` から `filetype` だけで、#268 で `number` から `lineNumber.show`、`numberwidth` から `lineNumber.minWidth` を、#275 で `hlsearch` から `search.highlight` を、#300 で `wrap` から `lineWrap.enabled` を、#318 で `expandtab`（`et`）、`shiftwidth`（`sw`）、`tabstop`（`ts`）、`autoindent`（`ai`）を足した。#327 で `commentstring`（`cms`）から `comment.string` を、#328 で `list` から `whitespace.show` を、#337 で `scrolloff`（`so`）から `scroll.margin` を、`sidescrolloff`（`siso`）から `scroll.sideMargin` を、#812 で `ignorecase`（`ic`）から `search.ignoreCase` を、`smartcase`（`scs`）から `search.smartCase` を足した
- `inv` の接頭辞、`+=`、`-=`、`^=`、`&`（既定値に戻す）、短い名前（`nu`、`ft`）は受け付けず、知らない設定のエラー（`E518`）にする。ただし字下げの 4 項目の短い名前（`et`、`sw`、`ts`、`ai`）は、`:set et sw=4 ts=4` の形で書くことが多いので、#318 の決めで受け付ける。余白の 2 項目の短い名前（`so`、`siso`）は #337 の、検索の大文字と小文字の区別の 2 項目の短い名前（`ic`、`scs`）は #812 の issue の決めで受け付ける。Vim の `'softtabstop'`（`sts`）と `'smarttab'`（`sta`）は、別の設定にしない（3.2）ので `E518` になる
- 引数の無い `:set` は `E471` にする
- `:setlocal` は、別名の表に行が無いので、知らないコマンドのエラー（`E492`）になる（#264 の本文は「知らない設定のエラーにする」としたが、`:setlocal` は設定でなくコマンドの名前なので、他の知らないコマンドと同じにした）
- `:set` の引数は、`:w` と同じく `\` の付かない `|` で終わり、`\|` は `|` になる
- `:set` の値の中の `\` は、次の 1 文字をそのまま値に入れ、`\` の後の空白は引数を区切らない（`:set cms=//\ %s` は `// %s`、`\\` は `\`、`a\b` は `ab`。末尾の `\` は値に残し、`:set cms=%s\` は `%s\`、`:set cms=\` は `E537`。#327 で足した。2026-11-21 に Vim 9.1 と Neovim 0.12.5 で同じ結果になることを確かめた）。それまでは、空白を含む値を `:set` で書けなかった。値の末尾の空白は、変換先の `:option.set` が除くので残らない
- 誤りの位置は、変換した後の文字列の中ではなく、元のコマンドラインの変換の元にした引数の位置にする
- 本体の Ex コマンドと同じく、別名の名前（省略形を含む）と同じ ID の拡張機能のコマンドより別名を優先する

#### 設定ファイルの別名

2026-11-20 のオーナーとの相談（#291）で、設定ファイルで Ex コマンドの別名を足せるようにした（FR-150）。
設定ファイルの別名のためだけの経路は作らず、本体の別名の表に行を足し、本体の別名と同じ規則で引く（オーナーの方針）。
Vim の名前の `:tabe`（`:tabedit`）と `:tabnew` は本体に書かず、同梱の設定の例（`config.example.jsonc`）の別名で付ける。

```jsonc
"commandAliases": {
  "tabedit": { "command": "tab.new", "min": 4 },
  "tabnew": { "command": "tab.new" },
  "SaveWithoutFormat": { "command": "buffer.saveWithoutFormat" }
}
```

`SaveWithoutFormat` は Vim に無い名前で、整形せずに保存するコマンド（6.7 の「保存の流れ」。FR-452）に付ける（2026-12-22 のオーナーとの相談。#746）。

- 足せるのは、名前を付け替えるだけの項目（上の表の `target`）である。変換を持つ項目は本体にだけ書ける
- キーは別名の名前で、英字だけで書く（コマンドラインは英字の列をコマンドの名前として読む。`ex.readName`）
- `command` は付け替える先で、本体の Ex コマンドの省略しない名前（`edit`、`tab.new`）か、拡張機能のコマンドの ID（`finder.files`）を書く。本体が拡張機能のコマンドと同じ口から呼ぶコマンド（`:help`、`:keys`、`:ext`、`:messages`、`provides` の操作の名前）も書ける。省略形（`e`）と別名（`set`、ほかの設定ファイルの別名）は書けない
- `min` は省略できる最短の長さで、1 以上、名前の長さ以下の整数にする。省けば名前の長さ（省略できない）にする
- 表の行は、本体の行（`:set`、`:nohlsearch`）の後に、設定ファイルに書いた順に並ぶ。名前は表の順に引く
- 範囲、`!`、引数、`|` の扱いは、付け替えた先のコマンドのものになる。コマンドの動作は、打った名前ではなく、引いた先の表の行で決める（PR #293 のレビューで、`:g` と `:v` を打った名前が `v` で始まるかで分けていたため、`:global` へ付け替えた `:verb` が `:v` の動作になった。表の行ごとに `runGlobal(false)` と `runGlobal(true)` を持たせて直した。打った名前で動作を分ける箇所は、ほかに無かった）。拡張機能のコマンドへの別名は、拡張機能のコマンドと同じ規則（6.7 の「操作の引数とコマンドラインからの呼び出し」）で実行する
- 足した別名は、コマンドの一覧（`ex.Names`。`editor/list` の `commands` と `:finder.commands`）に本体の別名の後に並び、`:help` の文書の「設定ファイルの Ex コマンドの別名」の節に 1 件 1 行で出る。`:help tabedit` は、付け替える先とその説明を出す（7.2）

次の別名は、設定ファイルの誤りとして位置付きで知らせ、その別名だけを使わない（他の別名は使う）。

| 誤り | 例 | 理由 |
|---|---|---|
| 形の誤り（`command` が無い、空、文字列でない、`min` が 1 以上の整数でない、知らない項目） | `"tabe": { "min": 2 }` | 他の設定の項目と同じ |
| 名前が英字だけでない | `"tab1"`、`"tab.edit"` | コマンドラインから呼べない |
| `min` が名前の長さより大きい | `"tabe": { "command": "edit", "min": 5 }` | 当たる名前が無い |
| 名前か省略形が、本体の Ex コマンドか、表の別名（本体の行と、先に書いた設定ファイルの行）と重なる | `"editor": { "command": "write", "min": 1 }`（`:e` が `:edit` と重なる） | 本体のコマンドを先に引くので、重なった名前では別名を呼べない。別名どうしでは、後の別名をその名前で呼べない |
| 名前か省略形が、拡張機能のコマンドの ID と同じ | `"helper": { "command": "edit", "min": 4 }`（`:help`） | 別名が先に当たり、そのコマンドを呼べなくなる |
| 付け替える先が、本体の Ex コマンドの省略しない名前でも、拡張機能のコマンドの ID でもない | `"command": "nosuch"`、`"command": "e"`、`"command": "set"` | 呼ぶ先が無い。別名の先の別名は、引く規則を増やさないために書けない |

2 つの行が重なるのは、どちらの行にも当たる名前があるとき、つまり 2 つの名前の共通の接頭辞の長さが、2 つの行の最短の長さの大きい方以上のときである。
`tabnew`（最短 6）と `:tabmove`（最短 4）は、共通の接頭辞が `tab` の 3 文字なので重ならない。

検査は 2 段に分けた。

- 形は `internal/config` が設定ファイルを読むときに確かめる（`config.Config.CommandAliases`）
- 表に足せるかは、`internal/command/ex` の `Aliases.Add` が確かめる。付け替える先にできる拡張機能のコマンドは宣言ファイルを読むまで分からず、`internal/config` は同じ層の `internal/command` を import しないので、呼び出し側（`cmd/vi-imitation`）が宣言ファイルを読んだ後に、`internal/editor` の `CommandAliases` が作る足す関数を `config.Config.CheckCommandAliases` に渡し、誤りに位置を付ける（`keymap` の操作の ID の `CheckKeymapActions` と同じ形）
- 作った表は `editor.Config.CommandAliases` で渡し、`internal/editor` がバッファごとの `ex.State.Aliases` に入れる。表は起動のときに 1 つ作り、その後は変えない（設定ファイルを変えたら起動し直す。`:ext sync` で入れた拡張機能のコマンドへの別名も、起動し直してから足せる）

Vim の名前の別名の省略の長さは、手元の Vim 9.1（`vim -Nu NONE -n --not-a-term`）で確かめて合わせた（2026-11-20）。

| 別名 | 付け替える先 | 省略の長さ | Vim 9.1 |
|---|---|---|---|
| `tabedit` | `tab.new` | 4（`:tabe`） | `:tab` は修飾子の `:tab`、`:tabe` から `:tabedit`（`fullcommand('tabe')` は `tabedit`） |
| `tabnew` | `tab.new` | 6（省略できない） | `:tabn` と `:tabne` は `:tabnext` で、`:tabnew` は省略できない |

Vim 9.1 の `:tabe` を引数なしで打つと、`:tabnew` と同じく空のタブを開く（2026-11-20 に確かめた）。
#291 の本文は `:tabe` を `:edit` の別名としたが、それでは引数なしの `:tabe` が今のファイルの読み直しになり、Vim と違う。
`:tab.new {ファイル}` は `:e {ファイル}` と同じなので、`tabedit` の付け替える先を `tab.new` にすれば、ファイルを書いたときの動作は変えずに、引数なしでも Vim と同じになる。
オーナーの決め（Vim の `:tabe` を使えるようにする）の意図に合うので、PR #293 でオーケストレータがこの形に決めた。

#### 設定の表と別名の表を使う機能

- 行番号（#268）は、`lineNumber.show` と `lineNumber.minWidth` を表に足し、描画が描くたびに今の値を読む形で入った（6.7 の「行番号の列」）。`:set number` と `:set numberwidth=5` は、`vimOptionNames` に 2 行を足して使えるようにした
- 検索の一致の色付け（#275）は、`search.highlight` を表に足し、正規の Ex コマンド `search.clearHighlight` を Ex コマンドの表に、その別名 `:nohlsearch`（`:noh` まで省略できる）を別名の表に足した（名前を付け替えるだけの項目。名前を付け替える項目は、これが最初の行である）。描画は描くたびに今の値を読む（6.7 の「検索の一致の色付け」）
- ヤンクした範囲の色付け（#283）は、`yank.highlightMs` を表に足し、ヤンクのたびに今の値を読む形で入った（6.7 の「一時的な色付け」）。Vim の名前が無いので、`vimOptionNames` には行を足していない（`:set` では変えられず、`:option.set` で変える）
- 行の折り返し（#300）は、`lineWrap.enabled` を表に足し、描画が描くたびに、gj と gk が見た目の行を数えるたびに今の値を読む形で入った（6.7 の「行の折り返し」）。`:set wrap` は、`vimOptionNames` に 1 行を足して使えるようにした
- 空白の記号（#328）は、`whitespace.show` を表に足し、描画が描くたびに、望みの列を数えるたびに今の値を読む形で入った（6.7 の「空白の記号」）。`:set list` は、`vimOptionNames` に 1 行を足して使えるようにした
- カーソルの上下と左右の余白（#337）は、`scroll.margin` と `scroll.sideMargin` を表に足し、描画が描くたびに（`ui.Frame.Margins`）、スクロールの操作が動かすたびに（`command.State.Ex.Options`）今の値を読む形で入った（6.7 の「スクロールと余白」）。`:set scrolloff=5` と `:set so=5` は、`vimOptionNames` に 4 行を足して使えるようにした
- 打つたびの検索（#296）は、`search.incrementalTimeoutMs` を表に足し、検索を始めるたびに今の値を読む形で入った（6.7 の「打つたびの検索」）。Vim に対応する設定が無いので、`vimOptionNames` には行を足していない。`:set incsearch` に当たる真偽の項目は、常に行うので作っていない
- 検索の一致の件数（#320）は、`search.showCount` を表に足し、検索するたびに今の値を読む形で入った（6.7 の「検索の一致の件数」）。`'shortmess'` は多くのフラグをまとめた設定で、別名にするとほかのフラグの意味まで受け付けることになるので、`vimOptionNames` には行を足していない（#320 のオーナーの決め）
- 検索の大文字と小文字の区別（#812）は、`search.ignoreCase` と `search.smartCase` を表に足し、パターンを使うたびに今の値を読む形で入った（6.7 の「大文字と小文字の区別」）。`:set ignorecase` と `:set ic` などは、`vimOptionNames` に 4 行を足して使えるようにした
- 字下げとタブの表示幅（#318）は、範囲がバッファごとの 4 項目と `editorConfig.enabled` を表に足し、バッファごとの項目を設定ファイルに書けるようにして、初めの値の段（「バッファごとの項目の初めの値」）を足した。使う側（3.2、6.7 の「タブ文字の表示幅」）は、使うたびにバッファの今の値を読む
- 拡張機能から設定を変える口（`option/set`）は、`optionLayers` の最後に段を足す。コメントの切り替え（`gc`）は、行の字下げの位置にコメント記号を置くので、`indent.useSpaces` と `tab.width` で字下げの幅を数える
- コマンドラインを画面の上部の窓に描く issue が、描く位置の項目を表に足す
- この一連の作業の後に、既存の Ex コマンドへ正規の名前を付け、今の名前を別名へ移す。そのとき、Vim に合わせた名前を本体の別名の表に残すか、設定ファイルの別名（#291）に移すかを決める
- コマンドの一覧（`ex.Names`。`editor/list` の `commands` と `:finder.commands`。6.9）は、Ex コマンドの表の行の後に、別名の表の行（`:set`（`:se`）、`:nohlsearch`（`:noh`）、設定ファイルの別名）を表の順に並べる。名前を付け替えるだけの別名に付け替えた先の名前を持たせる欄は、既存の Ex コマンドを別名へ移す issue で決める（#291 の `:help` の節は、`ex.Aliases.Added` から付け替えた先を出す）
- コマンドラインの補完は、2026-11-21 のオーナーとの相談（#317）で、拡張機能でなく本体で作ることにした（#264 の時点では拡張機能として作る予定だった）。#350 で、上のコマンドの一覧と、設定の表（`option.Defs`）と、`:set` の Vim の名前の対応（`vimOptionNames`）から候補を作るようにした（7.4）
