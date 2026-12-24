[基本設計](../basic-design.md) / 7. 設定

### 7.4 コマンドラインの補完

#350 で、Ex コマンドのコマンドライン（`:`）の `<Tab>` と `<S-Tab>` の補完を本体に作った（FR-195〜FR-200）。
補い方は Neovim 0.12.5 の `command_line_wildchar_complete` と `nextwild`（`src/nvim/ex_getln.c`、`src/nvim/cmdexpand.c`）に、一覧の描き方は `pum_display`（`src/nvim/popupmenu.c`）に倣った（2026-11-22 に v0.12.5 のタグのソースを読み、tmux の中で同じキーを送って比べた）。
表に無い点はどれも仮である。

#### コマンドラインの補完の処理の分担

| 部品 | 置き場所 | 内容 |
|---|---|---|
| どこから何を補うか | `internal/command/ex` の `Complete` | コマンドライン（先頭の `:` を除く）を、`Execute` と同じ表（Ex コマンドの表、別名の表、`State.ExtCommand`）で読み、行末の語の位置と種類（`ex.CompletionKind`）を返す。範囲は評価せずに読み飛ばし（`skipRange`）、`|` で引数を終えるコマンドの後は、最後のコマンドを読む。引数の位置に何を補うかは、Ex コマンドの表と別名の表の欄（`complete`）に持つ。設定の名前と値は、このパッケージが表を持つので、候補まで返す |
| ファイルの引数の読み方と書き方 | `internal/command/ex` の `filearg.go` | `:e` と `:w` がファイルの引数を開くパスにする `ExpandFileArg`（`\` を付けた文字を戻し、先頭の `~` と環境変数を `State.FileEnv` で展開する。FR-200）と、補完が候補を入れる形にする `EscapeFileArg` と `EscapeFileName`。同じ文字の組（`fileEscapeChars`）で往復する |
| 候補の選び方と、裏で集める仕事 | `internal/editor` の `completion.go` | コマンドラインに依らない部分。候補の列と選んでいる候補（`completionChoice`。次、前、1 画面ぶん、打った語に戻る）と、イベントループの外で候補を集める仕事（`completionJob`。集めている間、その client の入力を止める） |
| 候補を集めることと補う状態 | `internal/editor` の `cmdcomplete.go` | コマンドの名前（`ex.Names` と `exCommands`）、バッファ、`:help` の語（`listHelpWords`）、`:ext` の引数を集め、`<Tab>` を打った回数と `commandLine.completeMode` で補う。状態は client ごとに持つ（`viewFields.wild`） |
| ファイルの候補 | `internal/editor` の `filecomplete.go` | ファイルとディレクトリの候補を集める（`collectFiles`）。`completionJob` の上で動く |
| 一覧の描画 | `internal/ui` の `completion.go`（`ui.Frame.Completion`） | 項目、選んでいる項目、項目を並べ始めるコマンドラインの中の位置を受け取り、位置と大きさとスクロールの位置を決めて描く。窓の重なりの表（`layers.go`）の「補完の候補の一覧」の行（`drawCompletion`）である |
| 入力の履歴 | `internal/command` の `cmdhistory.go` | コマンドライン（`:`）と検索（`/`、`?`）の入力の履歴と、`<Up>` と `<Down>` でたどる状態。`State` に持ち、`TakeOverShared` で引き継ぐ（下の「入力の履歴」。FR-446〜FR-448）。エディタを終えた後も残す読み書きは `internal/editor` の `persist.go` と `internal/persist` の `history.go`（FR-449） |
| 設定 | `internal/option` の表（7.3） | `commandLine.completeMode`、`commandLine.completeIgnoreCase`、`completionMenu.height`、`commandLine.historySize`、`commandLine.historyPersist` |

一覧の中身（`wildMenu`）を描く位置から分けて持つのは、コマンドラインと検索の入力を画面の上の中央のポップアップに出す表示（noice.nvim の `command_palette`。下の「画面の上のポップアップ」。#359）が、同じ中身を別の場所に描けるようにするためである。
インサートモードの補完（6.3 の未決）は、`completionChoice` で候補を選び、選んだ候補をバッファの編集で入れる（コマンドラインの `wildSetWord` の代わり）。
拡張機能に引数を補わせる口は、`completionJob` の集める関数（`func(ctx) (items, shown, err)`）で問い合わせの応答を待つ。
どちらも、`ui.CompletionMenu` と `completionMenu.height` と色の名前（`popup`、`popup.selected`、`popup.match`、`popup.scrollbar`、`popup.thumb`）を使う想定である。
ただし、今の `ui.CompletionMenu` と `placeCompletion` には、次の 2 つが無い（PR #353 のレビューの推奨 5）。どちらも、載せる issue で足す。

| 足すもの | 要る理由 |
|---|---|
| 項目の文字列のほかの欄（Neovim の pum の `kind` と `menu`） | LSP の `completion` の項目の種類（`kind`）と説明（`detail`）を出す |
| 置く向き（下の行の上に積むか、上の行の下に垂らすか。入らなければ反対へ） | インサートモードの補完はカーソルの下（入らなければ上）に出す。今の `placeCompletion` は、コマンドラインの行の上に積む向きだけを持つ |

#427 で、`console` の部品の入力の行の補完（1.4 の「#427 の入力の行の補完」）のために、上の表の 1 行目のうち種類の欄（`ui.CompletionMenu.Kinds`。項目の右に 1 列空けて並べ、入らなければ省く）を足した。Neovim の pum の `menu`（LSP の `detail`）に当たる欄は足していない。
置く向きは足さず、入力の行（窓の最後の行）の真上に積む今の向きのまま、窓の中に収めるための範囲を `placeCompletion` に渡せるようにした（`placeCompletionIn`）。
#359 の `command_palette`（下の「画面の上のポップアップ」）は、`placeCompletion` に向きを足さず、別の置き場所の関数（`drawPaletteMenu`）で入力の枠の下に描いた。
一覧を入力の枠と同じ幅の枠に、決まった列から並べ、補う語の列に合わせないので、`placeCompletion` の横の位置と幅の決め方（Neovim の `pum_display`）を使わないためである。
同じ理由で、`ui.CompletionMenu` の `Start` も数え直さずに使わない。
項目の行の描き方（色、送り方、スクロールバー、収まらない項目の切り方）は、両方の置き場所で `drawCompletionRows` を共にする。
インサートモードの補完で向きを足すときは、`placeCompletion` に足す。
#671 の書き起こしで、インサートモードの補完の一覧をカーソルの行の下（入らなければ上）に置き、`completionChoice` の選び方を `internal/complete` へ移すことにした（6.3 の 2/2 の「インサートモードの補完」）。

#### 画面の上のポップアップ

#359 で、設定 `commandLine.popup`（7.3）が真なら、コマンドライン（`:`）と検索（`/`、`?`）の入力を、画面の最後の行の代わりに、画面の上の中央のポップアップの枠の中に描くようにした（`internal/ui` の `cmdlinepopup.go`。FR-215〜FR-217）。
置き方と大きさは、オーナーの nvim の設定（`lua/plugins/noice.lua` の `cmdline = { view = "cmdline_popup" }` と `presets.command_palette = true`）と同じになるよう、noice.nvim（コミット 7bfd942445fb63089b59f97ca487d605e715f155。オーナーの nvim の `lazy-lock.json` の版）の既定と、それを置く nui.nvim（コミット 10fc361835c856ba4233ef5ea135b919bf3dce97）の計算を 2026-11-22 に読んで写した。
読んだのは、noice.nvim の `lua/noice/config/views.lua`（`cmdline_popup`）、`lua/noice/config/preset.lua`（`command_palette`）、`lua/noice/config/cmdline.lua`（題）、`lua/noice/config/init.lua`（`cmdline.format`）、`lua/noice/config/highlights.lua`（色）、`lua/noice/ui/popupmenu/nui.lua`（一覧の幅）と、nui.nvim の `lua/nui/layout/utils.lua`（`calculate_window_position`）と `lua/nui/popup/border.lua`（`calculate_position`、題の `top_align`）である。
同じ日に、80 列 24 行の tmux の中で、`nvim --clean`（Neovim 0.12.5）に同じ版の noice.nvim と nui.nvim を読み込んでオーナーの設定と同じ `opts` で `setup` し、`:e a<Tab>`、`/fo`、`?fo` の画面を本体と見比べた。入力の枠（0 から数えて 2〜4 行目、8〜71 列）、題の位置、一覧の枠（5 行目から同じ 64 列）、項目を並べ始める列（10 列目）は一致した。
表に無い点はどれも仮である。

| 項目 | 扱い | noice.nvim と nui.nvim の値 |
|---|---|---|
| 入力の枠の縦の位置 | 枠の上の端（枠線の行）を、タブの行を含めた画面の上から 0 から数えて 2 行目に置く。入力はその下の 3 行目 | `cmdline_popup` の `position.row = 3` は中身の窓の行で、枠線は `calculate_position` で 1 行上になる。`relative = "editor"` はタブの行も数える |
| 入力の枠の幅 | 入力の欄を、60 列と入力の幅（カーソルの 1 列を含む）の大きい方にし、左右に 1 列の余白と枠線を足す。画面の幅に収まらなければ画面の幅まで詰め、入力の先頭を隠す（最後の行に描くときと同じ `cmdlineTail`） | `size.min_width = 60`、`width = "auto"`、`border.padding = { 0, 1 }`。枠の全体は 64 列 |
| 横の位置 | 枠の全体を `(画面の幅 - 枠の幅) / 2` の列から置く | `position.col = "50%"` で、中身の窓を `(画面の幅 - 中身の幅) × 0.5` に置き、枠線と余白の 2 列だけ左から枠が始まる。入力の欄が 60 列なら同じ列になる |
| 題 | 上の枠線の中央に、前後に空白を付けて描く（`" Cmdline "`）。題の記号は 7.1 | `border.text.top` は `" " .. 種類の名前 .. " "`、nui.nvim の `top_align` の既定は `"center"` |
| 枠線 | 記号 `popup.border` で描き、空なら ASCII の枠線（`cmdlinePopupBorder`。7.1） | `border.style = "rounded"` |
| 色 | 枠の中は `commandLine.popup`、枠線と題は `commandLine.popup.border`（検索は `commandLine.popup.border.search`）。7.1 | `NoiceCmdlinePopup`（`Normal`）、`NoiceCmdlinePopupBorder` と `NoiceCmdlinePopupTitle`（`DiagnosticSignInfo`）、`NoiceCmdlinePopupBorderSearch`（`DiagnosticSignWarn`） |
| 入力の行 | 頭に `:`、`/`、`?` を残す。構文の色は付けない（[Vim との違い](../vim-differences.md)） | `conceal` の既定で頭の文字を隠し、`icon` の印（Nerd Font）を出す。`lang` で構文の色を付ける |
| 候補の一覧 | 入力の枠の下の枠線のすぐ下の行から、入力の枠と同じ幅の枠に描く。項目の文字は枠の中の左の 1 列の余白の後から並べ、右の 1 列の余白にスクロールバーを描く | `cmdline_popupmenu` の `position.row = 6`（枠線は 5 行目）、`size.width = 60` に余白の 2 列を足した 62 列（`M.opts`）、`border.style = "rounded"` |
| 一覧の行の数 | 15 と `completionMenu.height`（0 でなければ）と、画面の下の端までに枠ごと収まる行の数の最も小さいもの。画面が低ければステータス行と最後の行の上にも重ね、1 行でも取れれば出す（80 列 9 行の noice.nvim の nvim で、一覧がステータス行と最後の行に重なって出ることを PR #362 のレビューで確かめた）。1 行も取れなければ出さない | `size.max_height = 15`、`height = "auto"` |
| 一覧の色 | 項目は `commandLine.popup`、選んでいる項目は `popup.selected`、打った語に当たる文字は `popup.match`、枠線は `commandLine.popup.border` | `winhighlight = { Normal = "Normal", FloatBorder = "NoiceCmdlinePopupBorder" }` |
| 最後の行 | 入力の間は空ける。入力を終えた後のメッセージは最後の行に出す | オーナーの nvim は `messages = { enabled = false }` |
| 置けないとき | 最後の行の上に入力の枠が収まらない（枠を上へ詰めても）か、入力の欄が 2 列も取れなければ、最後の行に描く | — |
| 重なり | 浮かべる窓、進み具合、スクロールバー、ステータス行、出力の欄の上に描く（`internal/ui` の `layers.go` の表の 8.2 と 8.3） | `zindex = 200` |
| マウス | 枠の場所を、浮かべた窓と同じく何も無い所（`HitNone`）として残す（`hitState.cover`）。枠の上を押しても何もしない。`HitTest` に場所の種類は足していない | — |

設定は描くたびに読み（`internal/editor` の `cmdlinePopup`）、client の画面（`frame`）とペインの部品の client の画面（`paneComponentFrame`）の `ui.Frame.CommandLinePopup` に詰める。
ポップアップの部品の client の画面（`popupComponentFrame`）は `frame` を元に作るので、同じ値になる。
どの画面でも、その画面の `ui.Renderer` が、その画面の大きさで置き場所を決める。
選択肢の問い（`Frame.Choice`）を出している間は、今までどおり最後の行から上へ問いを描き、枠は出さない。
検索の一致の件数（6.7 の「検索の一致の件数」）は検索で動いた後のメッセージなので、最後の行に出す。
打つたびの検索（6.7）は、枠の行を避けて画面を送らない。一致が画面を送らずに見える行で枠の下にあると、一致は枠の下に隠れる（PR #362 のレビューで、200 行のファイルの 3 行目の一致で確かめた。noice.nvim の nvim も同じく送らなかった）。
画面の外の遠くの一致（150 行目）へ画面を送ったときは、一致が画面の中ほどに出て隠れなかった。
入力の欄のタブ文字の幅は、欄の左の端を 0 列目として数えて描く（`cmdlineTail` と `drawTextFrom`）。最後の行に描くときと同じ幅になる。
#359 の最初の版は、幅を 0 列目から数えて枠の中の列から描いたので、タブ文字の幅が食い違い、打った末尾が欄の外に出て描かれなかった（PR #362 のレビューの必須 1）。

#### 補う語と候補

| 語の位置 | 候補 | 並び |
|---|---|---|
| 範囲の後のコマンドの名前の途中（`:e`、`:%s`、`:finder.f`、`:w\|e`） | 本体の Ex コマンドと別名の省略しない名前、設定ファイルの別名、拡張機能のコマンド、`provides` の操作の名前、`:help`、`:keys`、`:ext`、`:messages`。本体が同じコマンドのために足した短い名前（`:h`、`:mes`〜`:message`）は出さない | 名前のバイトの順（Neovim の `:b<Tab>` が `bNext` を先に出すのと同じ）。ただし、点の前がほかのコマンドの名前と同じもの（`buffer.saveWithoutFormat`）は、その名前で始まる点の無い名前（`buffer`、`buffers`）の後ろに並べる。`:buf<Tab><Tab>` が、一覧の `:buffers` でなく書き出しのコマンドになるのを避けるためである（#746） |
| `:e`、`:w`、`:wq`、`:x`、`:tab.new`、`:diffsplit`（と、それらへの別名）の引数の、最後の空白の後 | ファイルとディレクトリ（下の「ファイルの候補」） | 同じ節 |
| `:b`、`:bd` の引数の全体 | `:ls` の名前（`bufferName`）。ファイルの無いバッファとポップアップのバッファは出さない | 名前かファイルの名前が語で始まるものを番号の順に、その後に名前が語を含むものを番号の順に（`:b` の名前の引き方 `bufferByName` と同じ段の順） |
| `:tab.send`、`:tab.sendall` の引数の全体（空白を含まないとき） | 送り先にできるほかの編集の client の番号（4.4 の「タブを別の client へ送る操作」。#640） | 繋いだ順 |
| `:tab.split` の引数の全体（空白を含まないとき） | 分割の向きの語 `right`、`down`、`left` のうち、語で始まるもの（4.4 の「タブを新しいペインへ切り出す操作」。#641） | `right`、`down`、`left` の順 |
| `:set` の引数の最後の語 | 長い Vim の名前。長い名前か短い名前（`ts` など）が語で始まる項目を出す。`no` の後は真偽の項目だけ。`=` の後は値（下の行）。`?`、`!`、`&` を含む語は、補う所だが候補が無い（`<Tab>` は何も入れない。Neovim 0.12.5 の `:set ts?<Tab>` と同じ。PR #353 のレビューの推奨 4） | 名前の順 |
| `:option.get`、`:option.set` の最初の引数、`:option.toggle` の引数 | 正規の名前（`:option.toggle` は真偽の項目だけ） | 名前の順 |
| `:set 名前=` と `:option.set 名前 ` の後の値 | 真偽は `true` と `false`（`:set` では補わない）。語の列の項目は、最後のコンマかコロンの後の語。値が空なら、今の値を最初の候補にする。ほかの項目は、値が空のときだけ今の値（Vim の `:set ts=<Tab>` と同じ）。`:set` の値は `\` を付けた形にする | 語の表の順 |
| `:help` と `:h` の引数 | `:help` で引ける語（`listHelpWords`。起動した後に変わらないので、最初に求めたものを使い回す） | 語で始まるものを名前の順に、その後に語を大文字と小文字を区別せずに含むものを名前の順に、300 個まで（Neovim の `:help` の補完の上限と同じ） |
| `:ext` の引数 | `sync`、`update` | この順 |

issue は「`:ext` の拡張機能の ID」としていたが、`:ext` の引数は `sync` と `update` なので、それを補う。
`:r`（ファイルの読み込みは無い）、`:!`、`:terminal.popup`、`:s`、`:g`、`:v` の引数と、拡張機能のコマンドと `provides` の操作の引数は補わない。
補わない所の `<Tab>` は、Neovim の `EXPAND_NOTHING` と同じく、タブ文字として入る（`:q <Tab>`、`:s/a/b<Tab>`）。
補う所で候補が無ければ、何も入れない（Neovim は音を鳴らす）。

#### 補い方

`commandLine.completeMode` を、コンマで区切った 4 つの部分にし（書いた部分より後ろは最後の部分と同じ。Vim の `check_opt_wim`）、`<Tab>` を打った回数で部分を選ぶ（`wildFlags`）。

| 時点 | 動き |
|---|---|
| 1 回目の `<Tab>` | 候補を集める。部分に `longest` があれば候補の共通の先頭を入れる（今の語より短くなるなら入れない。共通の先頭は大文字と小文字を区別して数える。Neovim は `'fileignorecase'` のときだけ区別しない）。`longest` が無く `noselect` があれば何も入れない。どちらも無ければ最初の候補を入れる。候補が 1 つなら、入れて補う状態を終える（次の `<Tab>` はその後から補い始めるので、`:e dir/` の後の `<Tab>` は `dir` の中を補う）。候補が 2 つ以上なら、`full` か `noselect` で一覧を出す。`longest` で語が伸びず、部分に `full` が無ければ、次の部分の `full` で最初の候補を入れる |
| 2 回目からの `<Tab>` | 今の部分に `longest` があれば共通の先頭を入れ、`full` があれば次の候補を入れる。どちらも無ければ何もしない |
| `<S-Tab>`（候補が無いとき） | 最初の候補を入れてから一覧を出し、2 回前へ戻して最後の候補にする（Neovim と同じ）。部分の番号は進めない |

候補を入れるたびに、最後の候補の次と最初の候補の前は、補い始めたときの語に戻る（Neovim の `get_next_or_prev_match`）。
一覧を出していないときに次と前の候補を入れたら、一覧を出す。
一覧を出している間のキーは FR-198 の表のとおりで、`<Up>` と `<Down>` は、オーナーの nvim の割り当て（`wildmenumode()` の間だけ `<C-p>` と `<C-n>`）に合わせた。

`<CR>` は、#363 で次のとおりにした（`wildKey` と `wildDirectoryArg`）。
Vim 9.1 と Neovim 0.12.5 は、どの場合も `<CR>` で実行する（2026-11-22 に、`:e al<Tab><CR>` で `alpha2.go` を、`:e beta/<CR>` でディレクトリのバッファ `beta/` を開くことを確かめた）。

| 時点 | `<CR>` の動き |
|---|---|
| 一覧を出していて、候補を選んでいる（`selected` が 0 以上） | `<C-y>` と同じく、入れている候補のまま一覧を閉じ、補う状態を終える。State へは渡さないので実行しない |
| 一覧を出していない、何も選んでいない（打った語に戻した、`noselect`、`longest` で共通の先頭まで入れた） | 補う状態を終え、State へ渡して実行する |
| 上のどちらでも、行末がファイルの引数を補う所（`ex.CompleteFile`）で、その語が `/` で終わる | State へ渡さず、何もしない。コマンドラインに残るので、続く `<Tab>` でディレクトリの中を補える |

ディレクトリの扱いは、オーナーの nvim の `<CR>` の割り当て（`lua/core/keymaps.lua`。ファイルを開くコマンドの名前の表にあるコマンドの引数が `/` で終わるなら実行しない）と同じ考え方である。
本体はコマンドの名前の表を持たず、`ex.Complete` が返す補う語の種類で決めるので、`:w`、`:wq`、`:x` の引数も含む。
補完で入れた語に限らず、打った語でも同じにした（オーナーの nvim と同じ）。
`<CR>` を読むのは `feedKey` が State へ渡す前なので、マクロとドットリピートの再生の `<CR>` は、これまでどおり State の中で実行する。
記録している間に読んで実行しなかった `<CR>` は、State へ渡さないので記録にも入らない。
今の形に戻す設定は作っていない（#363 の実装の決め）。
Neovim 0.12.5 の既定では、ファイルの補完の間の `<Up>` と `<Down>` は親と子のディレクトリへ移り、一覧を出していない間は履歴を辿る（2026-11-22 に確かめた）。
補完のキーでないときの `<Up>` と `<Down>` は、State へ渡り、入力の履歴をたどる（下の「入力の履歴」。FR-447）。`<C-n>`、`<C-p>`、`<Left>`、`<Right>` は、これまでどおり何もしない（本体のコマンドラインにはカーソルの移動が無い）。

補った文字は、語と候補の共通の先頭を残し、残りを `<BS>` で消して、候補の残りを文字のキーで `State` に渡す（`wildSetWord`）。
このため、マクロを記録している間に補うと、補った後の文字が記録に入り、再生すると同じコマンドラインになる（Vim は `<Tab>` を記録し、再生の `<Tab>` は補わずにタブ文字を入れる）。
マクロとドットリピートの再生のキーは `State` の中で解釈するので補完を通らず、`<Tab>` はタブ文字として入る（Vim の `'wildchar'` が再生の中で効かないのと同じ）。
補完のキーは `internal/editor` の `feedKey` が `State` へ渡す前に読むので、キーマップの展開で入った `<Tab>` も補う（Vim は `'wildcharm'` に書いたキーだけで補う）。
補う状態は、キーを処理するたびと描くたびに、作ったときのバッファとコマンドラインが今のものと同じかを確かめ、違えば捨てる（`currentWild`。実行した、`<Esc>` で抜けた、別のバッファへ移った）。

#### ファイルの候補

| 項目 | 扱い |
|---|---|
| 語の読み方 | 語の最後の `/` までを、`:e` と同じ `ex.ExpandFileArg` で開くパスにし（`\` を付けた文字を戻し、先頭の `~` と `\` の付かない環境変数を展開する）、その中の、`/` の後で始まる名前を集める。ディレクトリが無ければ client の作業ディレクトリ、相対パスなら作業ディレクトリの下である。`..` は字面で畳まずに OS に解かせる（`deep` が `beta/gamma` へのシンボリックリンクなら、`deep/../` は `beta/` を読む。無いディレクトリを通る `nothere/../` は読めない。どちらも Neovim 0.12.5 と同じ。PR #353 のレビューの推奨 3） |
| `~` と環境変数 | 候補は打った語の `~` を残し（`:e ~/.con<Tab>` は `~/.config/`）、環境変数は展開したパスにする（`:e $HOME/.con<Tab>` は絶対パス）。`~` だけの語は、ホームディレクトリの絶対パスにする。どれも Neovim 0.12.5 と同じ（2026-11-22 に確かめた）。環境変数は、client の外部のコマンドに足す環境変数（`childEnv`）を先に、server のプロセスの環境変数を後に引く |
| 隠しファイル | `/` の後が `.` で始まるときだけ集め、そのときは `.` と `..` も集める（Neovim の `:e .<Tab>` が `./`、`../` を出すのと同じ） |
| 大文字と小文字 | `commandLine.completeIgnoreCase` が真なら区別しない |
| 並び | 名前のバイトの順。ディレクトリを先にはしない。末尾が Vim の `'suffixes'` の既定（`.bak`、`~`、`.o`、`.h`、`.info`、`.swp`、`.obj`）に当たるファイルを後ろへ回す |
| 入れる形 | ディレクトリの名前の後に `/` を付け、名前の空白、タブ文字、`\|`、`$`、`\` と、引数の先頭に来る `~` の前に `\` を付ける（`ex.EscapeFileArg`、`ex.EscapeFileName`。Neovim 0.12.5 は `note$MYVAR.txt` を `note\$MYVAR.txt` の形で入れる）。`:e` と `:w` が読むと（`ex.ExpandFileArg`）、候補の名前そのものに戻る。一覧には、名前（パスの最後の部分）だけを出し、一覧の項目はコマンドラインのパスの最後の部分の列から並べる（Neovim の `showmatches_gettail`。選んでいない一覧を出すときは最後の `/` の後、選んで出すときは、後に文字が続く最後の `/` の後） |
| UTF-8 として正しくない名前 | 候補にしない。コマンドラインは文字の列（`[]rune`）なので、入れると U+FFFD に置き換わり、`:w` で別の名前のファイルができる（PR #353 のレビューの推奨 2。Neovim はバイトのまま入れる） |

PR #353 のレビューの必須 2 で、入れる形と読み方を `filearg.go` の 1 つの文字の組にそろえた。
それまでは、入れる形が空白と `|` にだけ `\` を付け、読み方（`editor` の `doAction` が `~` と環境変数を展開していた）は `\` を見なかったので、`note$MYVAR.txt` を補うと `notesub.txt` を開き、`\$MYVAR` と `\~` もその名前のファイルを開けなかった。
展開を `ex` の `fileArg` に移したので、`\` を外す前に展開の文字かを見分けられる。
`back\slash.txt` のように `fileEscapeChars` でない文字の前の `\` は、今までどおりそのまま名前に残る（補完は `back\\slash.txt` の形で入れる。Neovim と同じ）。
引数の前後の空白は `fileArg` と `:b` の `runBuffer` が除くが、`\` の直後の末尾の空白は名前の一部として残す（`trimEscapedArg`。Vim 9.1 の `del_trailing_spaces` と同じ）。
それまでは前後の空白を `\` を見ずに除いていたので、名前の末尾が空白のファイル（`tail `）を補った `tail\ ` を `<CR>` で開けず、`:w new\ ` は `new\` という名前のファイルを作っていた（#354）。

ファイルの候補は、大きなディレクトリでも編集の全体を止めないよう、イベントループの外の goroutine で、1024 項目ずつ読んで取り消されたかを確かめながら集める（`completionJob`、`collectFiles`。FR-199）。
集めている間は、外部のコマンドと再生中の拡張機能の結果を待つときと同じく、その client のキーと貼り付けを列に残し（`keyAllowed`）、キーマップの展開の残りを止めた入力（`suspension` の `heldInput`）に移す。
集め終えて補った後に、止めた入力を続けて、列に残したキーを処理する。
このため、`<Tab>` と同じ読み込みで届いた `<CR>`（貼り付け、tmux の `send-keys`）と、キーマップの展開の中の `<Tab><CR>` も、補った後のコマンドラインと一覧で働く。
候補が 1 つなら補った後のコマンドラインを実行し（Neovim 0.12.5 と同じ結果）、一覧を出して候補を選んでいれば、利用者が `<Tab>` の後に打った `<CR>` と同じく、候補を決めるだけにする（上の「補い方」の `<CR>`。Neovim 0.12.5 は実行する）。
集めている間も、イベントループは止まらず、ほかの client のキー、拡張機能のイベント、描画は進む。
`<C-c>` は、読む goroutine が中断の印を立てるので、集めている間でも受け取れる（`interruptCompletion`）。受け取ったら、集める関数が返るのを待たずに、イベントループの側で仕事を終え（`abortCompletion`）、`<C-c>` までのキーを捨てて、補う前の語のままコマンドラインに残る（Neovim 0.12.5 の補完の途中の `<C-c>` と同じく、コマンドラインは抜けない）。
待たないのは、止まったファイルシステム（応答の無い NFS の hard マウント、切れた sshfs、止まった autofs）の `open`、`readdir`、`stat` が、取り消しても返らないためである。作業ディレクトリにそこへのシンボリックリンクが 1 つあるだけでも `:e <Tab>` の `stat` で止まる（PR #353 の再レビューの必須 1）。
集める goroutine は、後で返ったら結果を捨てる（`completionJobDone` が、終えた仕事の結果を使わない）。
PR #353 のレビューの必須 1 による。それまでは、集めている間に届いた補完のキーでないキーが、集めるのを取り消してその場で働いたので、まとめて送った `:e alpi<Tab><CR>` が補う前の `alpi` を開いた。
レビューの計測では、5 万項目のディレクトリで一覧が出るまで本体が 0.10 秒（Neovim は 0.28 秒）で、止めておく時間は人の打鍵の間では気にならない長さである。
ほかの種類の候補は、本体が持つ一覧から作るので、その場で集める。

#### 一覧の描き方

| 項目 | 扱い（Neovim 0.12.5 の `pum_display` の、コマンドラインで枠線の無いときと同じ） |
|---|---|
| 縦の位置 | コマンドラインの行の真上に詰める。項目が収まらなければ画面の一番上の行から。`completionMenu.height` が 0 でなければ、下からその行の数だけにする。1 行しか取れないのに 2 項目以上なら出さない |
| 横の位置 | 項目の文字を、項目を並べ始める位置の文字の列から並べ、その 1 列左に空白を置く。コマンドラインの先頭を隠しているときは、隠した分だけ左へずらす |
| 幅 | 項目の幅の最大と 15（Vim の `'pumwidth'` の既定）の大きい方。項目が 15 列以上なら、後ろに 1 列を足す。右の端に収まらなければ、15 列より広く取れる限り右の端までにし、取れなければ 16 列にして右の端に寄せる。それも取れなければ画面の幅にする |
| 収まらない項目 | 収まる所まで描き、右の端の列に `>` を描く（Neovim の `'fillchars'` の `trunc` の既定） |
| 送り方 | 選んだ項目の上と下に、行の数の半分と 3 の小さい方の行を残す。跳んだときは 1 画面ぶん送る（`pum_set_selected` と同じ式。`scrollCompletion`）。一覧の番号（`ID`）が替わったら先頭から出す |
| スクロールバー | 項目が行の数より多ければ、右の端の 1 列に溝（`popup.scrollbar`）とつまみ（`popup.thumb`）を描く。つまみの高さと位置は `pum_redraw` と同じ式 |
| 色 | 項目は `popup`、選んでいる項目は `popup.selected`。項目の先頭が補い始めたときの語と大文字と小文字を区別せずに同じなら、その部分に `popup.match` を重ねる（Neovim の `PmenuMatch`。既定は太字） |

`popup.scrollbar` の既定は `popup` と同じ背景の色（Neovim の `PmenuSbar` は `Pmenu` へのリンク）、`popup.thumb` の既定は 7 番の背景の色（Vim 9.1 の暗い背景の `PmenuSbar` の `ctermbg=248` に近い明るい灰色）にした。

#### 入力の履歴

#733 で、コマンドライン（`:`）と検索（`/`、`?`）の入力に、`<Up>` と `<Down>` でたどる履歴を作った（FR-446〜FR-448）。
積む規則とたどる規則は Vim 9.1 に合わせた（#733 の表と、2026-12-21 に手元の Vim 9.1 で確かめた境界）。

| 項目 | 決め |
|---|---|
| 持つ場所 | `command.State` の `hist`（`histories`。コマンドラインと検索の 2 つの並びで、どちらも古い順）。レジスターと同じく `State.TakeOverShared` で複製して引き継ぎ、server に 1 つとして client の間で共有する（FR-58）。`internal/editor` に持たせないのは、マクロに記録した `:<Up><CR>` の再生が `State` の中だけで進むためである。並びは積むたびにその場で書き換えるので、`State` の間で配列を共有しない |
| 1 件の形 | `command.HistoryEntry`（打ったままの行と、入力を始めたキー `:`、`/`、`?` と、積んだ時刻）。検索の履歴は、オフセットを含めて打ったままの文字列を持つ。同じ中身かは、行と入力を始めたキーで決め、時刻は比べない（`sameEntry`）。時刻は、残した履歴を複数の server の間で合わせるのに使う（#734。FR-449） |
| 積む時 | `cmdlineKey` が `<CR>` と `<Esc>` で入力を終えるとき。`<CR>` は実行する前に積むので、`:e` で別のバッファへ移っても、移った先の `State` へ引き継がれる |
| 打ったキーかの見分け | `State` は、マクロの再生とドットリピートの中（`Replaying`）と、`State.SetKeyMapped` で知らされたキーを、打ったキーでないとする。`internal/editor` の `remapper` が、展開した右辺のキーに印（`remapKey.mapped`）を付け、`feedMapped` が 1 個ずつ知らせる。一覧から実行するコマンドライン（`:finder.commands` などで選んだもの）も、展開と同じく打ったキーでないとする |
| たどる状態 | `State` の `walk`（`histWalk`）。打った行にいるか、呼び出している行の位置と中身、絞り込む文字列、打ったキーが入ったか。入力を始めるたびに作り直し、引き継がない。入力している間にも、別の client が積んだ並びを `TakeOverShared` で引き継ぐので、打った行にいることを並びの長さで表さず、呼び出している行の位置は、たどる前に中身で引き直す（`histWalk.walkStart`。PR #738 のレビューの必須 1）。入力の途中に積まれた行も、最も新しい行としてたどれる |
| `*` と `#` | `actSearchWord` が、決めたパターンを区切りの文字を持たない行（`HistoryEntry.Delim` が 0）として検索の履歴に積む（`pushSearchWord`）。Vim 9.1 で、`*` の行は `/` と `?` で打った同じパターンの行と別の行になり、`#` の行とは 1 つになったのに合わせた |
| 補完との分け方 | 一覧を出している間の `<Up>` と `<Down>` は、`State` へ渡す前に `wildKey` が候補を選ぶのに使う（FR-198）。一覧を出していなければ `State` へ渡り、履歴をたどる。呼び出した行は補完の状態（`wildMenu.line`）と違うので、補う状態は捨てる |
| 上限 | 設定の `commandLine.historySize`（7.3）。積むたびとたどるたびに読み、溢れた分を古いほうから捨てる |

エディタを終えた後も履歴を残す（#734。FR-449）。
`state.json`（4.10）の項目 `history` に 2 つの並びを書き、server の起動のときに読み戻す。形式と、複数の server の履歴の合わせ方は 4.10 の「入力の履歴」にある。

| 項目 | 決め |
|---|---|
| 設定 | `commandLine.historyPersist`（7.3）。既定は残す。読むときと書くときのそれぞれで、その時点の値を読む |
| 読む時 | server の起動のあと、最初のバッファの `State` を作り、`Editor.shared` を初めて決めるとき（`newBuffer` から `Editor.loadHistory`）。`State.SetHistories` で入れる。動いている間に、ほかの server が残した履歴は読み直さない（Vim 9.1 と Neovim 0.12.5 と同じ） |
| 書く時 | server を終えるとき（`Editor.Close`。カーソルの位置を残した後）。`Editor.shared`（client の間で共有する状態の最新を持つ `State`）から `State.Histories` で取り出し、`persist.SaveHistory` で書く。積むたびには書かない（Vim 9.1 と Neovim 0.12.5 と同じ） |
| 書けないとき | 終えることは止めず、ログに記録する。端末を戻した後なので、メッセージの行には出さない。新しい版の本体が書いた項目（`persist.ErrNewerItem`）のときは、利用者に直せないので Info で記録する |
