[基本設計](../basic-design.md) / 7. 設定

### 7.4 コマンドラインの補完

Ex コマンドのコマンドライン（`:`）の `<Tab>` と `<S-Tab>` の補完は、本体が行う（FR-195〜FR-200、#350）。
補い方は、Neovim 0.12.5 の `command_line_wildchar_complete` と `nextwild`（`src/nvim/ex_getln.c`、`src/nvim/cmdexpand.c`）に倣った。
一覧の描き方は、同じバージョンの `pum_display`（`src/nvim/popupmenu.c`）に倣った。
倣った動作は、2026-11-22 に v0.12.5 のタグのソースを読み、tmux の中で同じキーを送って比べた。

#### コマンドラインの補完の処理の分担

| 部品 | 置き場所 | 内容 |
|---|---|---|
| 補う語の位置と種類の判定 | `internal/command/ex` の `Complete` | コマンドラインの読み取りと、行末の語の位置と種類（`ex.CompletionKind`）の決定 |
| ファイルの引数の読み方と書き方 | `internal/command/ex` の `filearg.go` | 引数をパスにする関数と、候補を引数の形にする関数 |
| 候補の選び方 | `internal/complete` の `Choice` | 候補の列と、選んでいる候補の移動 |
| 候補を集める仕事 | `internal/editor` の `completion.go` | イベントループの外で候補を集める `completionJob` |
| 候補の収集と補う状態 | `internal/editor` の `cmdcomplete.go` | ファイルでない候補の収集と、`<Tab>` の回数と `commandLine.completeMode` に従う補い方 |
| ファイルの候補 | `internal/editor` の `filecomplete.go` | ファイルとディレクトリの候補の収集（`collectFiles`） |
| 一覧の描画 | `internal/ui` の `completion.go`（`ui.Frame.Completion`） | 一覧の位置、大きさ、スクロールの位置の決定と描画 |
| 入力の履歴 | `internal/command` の `cmdhistory.go` | コマンドライン（`:`）と検索（`/`、`?`）の入力の履歴と、`<Up>` と `<Down>` でたどる状態 |
| 履歴の保存 | `internal/editor` の `persist.go`、`internal/persist` の `history.go` | エディタを終えた後も残す履歴の読み書き（FR-449） |
| 設定 | `internal/option` の表（基本設計 7.3「設定の表と実行中の変更」） | `commandLine.completeMode`、`commandLine.completeIgnoreCase`、`completionMenu.height`、`commandLine.historySize`、`commandLine.historyPersist` |

`Complete` は、先頭の `:` を除いたコマンドラインを、`Execute` と同じ表（Ex コマンドの表、別名の表、`State.ExtCommand`）で読む。
範囲は評価せずに読み飛ばす（`skipRange`）。
`|` で引数を終えるコマンドの後は、最後のコマンドを読む。
引数の位置に何を補うかは、Ex コマンドの表と別名の表の欄 `complete` に持つ。
設定の名前と値は、`internal/command/ex` が表を参照できるので、`Complete` が候補まで返す。

`:e` と `:w` は、ファイルの引数を `ExpandFileArg` で開くパスにする（FR-200）。
`ExpandFileArg` は、`\` を付けた文字を戻し、先頭の `~` と環境変数を `State.FileEnv` で展開する。
補完は、候補を `EscapeFileArg` と `EscapeFileName` で引数の形にする。
読む関数と書く関数は、同じ文字の組（`fileEscapeChars`）を使うので、補った引数を読むと元の名前に戻る。

`Choice` は、次の候補、前の候補、1 画面ぶん先と前の候補、打った語へ戻る移動を扱う。
インサートモードの補完と、`console` の部品の入力の行の補完も、同じ `Choice` で次と前の候補を選ぶ（`internal/complete` の `State.choice`）。
インサートモードの補完は、コマンドラインの `wildSetWord` を使わず、候補を確定したときに `internal/editor` の `insertCandidate` でバッファに入れる。
`completionJob` は、候補を集めている間、その client の入力を止める。
`cmdcomplete.go` が集める候補は、コマンドの名前（`ex.Names` と `exCommands`）、バッファ、`:help` の語（`listHelpWords`）、`:ext` の引数である。
補う状態は、client ごとに持つ（`viewFields.wild`）。
ファイルの候補の収集は、`completionJob` の上で動く。

描画は、項目、選んでいる項目、項目を並べ始めるコマンドラインの中の位置を受け取る。
重なりの順は、窓の重なりの表（`internal/ui` の `layers.go`）の「補完の候補の一覧」の行（`drawCompletion`）にある。

入力の履歴は `State` に持ち、`TakeOverShared` で引き継ぐ（FR-446〜FR-448、[「入力の履歴」](#入力の履歴)）。

一覧の中身（`wildMenu`）は、描く位置から分けて持つ。
コマンドラインと検索の入力をポップアップの枠に描く表示（[「画面の上のポップアップ」](#画面の上のポップアップ)）が、同じ中身を別の場所に描くためである（#359）。
この表示は、noice.nvim の `command_palette` に当たる。

補完の一覧の中身の型 `ui.CompletionMenu` と、行の数の上限 `completionMenu.height` と、色の名前（`popup.selected`、`popup.match`、`popup.scrollbar`、`popup.thumb`）は、次の表の一覧が共に使う。
項目の行（送り方、スクロールバー、収まらない項目の切り方を含む）は、どの一覧も `drawCompletionRows` で描く。
選んでいない項目の色は、一覧ごとに次のとおり違う。

- コマンドラインの補完と、インサートモードの補完では `popup`
- 画面の上のポップアップのコマンドラインの補完では `commandLine.popup`
- `console` の部品の入力の行の補完では、バッファの本文と同じ、端末の既定の色

| 一覧 | 場所を決める関数 | 置く向き |
|---|---|---|
| コマンドラインの補完 | `placeCompletion` | コマンドラインの行の真上に積む |
| `console` の部品の入力の行の補完（#427） | `placeCompletionIn` | 入力の行（窓の最後の行）の真上に、窓の中に収めて積む |
| 画面の上のポップアップのコマンドラインの補完（#359） | `drawPaletteMenu` | 入力の枠の下に、枠と同じ幅の枠で並べる |
| インサートモードの補完（#671） | `placeInsertMenu` | カーソルの行の下に並べ、入らなければ、上と下のうち取れる行の多い側に置く |

`console` の部品の入力の行の補完は、基本設計 1.4「切り替えの部品、書き足し、入力の行」にある。
インサートモードの補完は、基本設計 6.3「インサートモードの補完」にある。

`drawPaletteMenu` は、一覧を決まった列から並べ、補う語の列に合わせない。
このため、`placeCompletion` の横の位置と幅の決め方（Neovim の `pum_display`）と、`ui.CompletionMenu` の `Start` を使わない。

`ui.CompletionMenu` の欄 `Kinds` には、項目の種類（Neovim の pum の `kind`）を入れる（#427）。
種類は、項目の右に 1 列を空けて並べ、入らなければ省く。
Neovim の pum の `menu` に当たる補足（LSP の `labelDetails`）は、欄 `LabelDetails` と `Details` に入れる。
2 つの欄に値を入れるのは、インサートモードの補完である。

拡張機能のコマンドの引数を拡張機能に補わせるリクエストは無い。
足すときは、`completionJob` の集める関数（`func(ctx) (items, shown, err)`）で、問い合わせの応答を待つ想定である。

#### 画面の上のポップアップ

設定 `commandLine.popup`（基本設計 7.3「設定の表」）が真なら、本体は、コマンドライン（`:`）と検索（`/`、`?`）の入力を、画面の上の中央に出すポップアップの枠に描く（FR-215〜FR-217、#359）。
描画は、`internal/ui` の `cmdlinepopup.go` にある。
画面の最後の行には、入力を描かない。

置き方と大きさは、オーナーの nvim の設定（`lua/plugins/noice.lua` の `cmdline = { view = "cmdline_popup" }` と `presets.command_palette = true`）と同じである。
値は、noice.nvim の既定と、それを置く nui.nvim の計算を 2026-11-22 に読んで決めた。
noice.nvim は、オーナーの nvim の `lazy-lock.json` にあるコミット 7bfd942445fb63089b59f97ca487d605e715f155 を読んだ。
nui.nvim は、コミット 10fc361835c856ba4233ef5ea135b919bf3dce97 を読んだ。

| 読んだファイル | 内容 |
|---|---|
| noice.nvim の `lua/noice/config/views.lua` | `cmdline_popup` |
| noice.nvim の `lua/noice/config/preset.lua` | `command_palette` |
| noice.nvim の `lua/noice/config/cmdline.lua` | 題 |
| noice.nvim の `lua/noice/config/init.lua` | `cmdline.format` |
| noice.nvim の `lua/noice/config/highlights.lua` | 色 |
| noice.nvim の `lua/noice/ui/popupmenu/nui.lua` | 一覧の幅 |
| nui.nvim の `lua/nui/layout/utils.lua` | `calculate_window_position` |
| nui.nvim の `lua/nui/popup/border.lua` | `calculate_position` と、題の `top_align` |

同じ日に、80 列 24 行の tmux の中で、本体の画面を noice.nvim の画面と見比べた。
比べた相手は、`nvim --clean`（Neovim 0.12.5）に上のコミットの noice.nvim と nui.nvim を読み込み、オーナーの設定と同じ `opts` で `setup` したものである。
`:e a<Tab>`、`/fo`、`?fo` の画面で、次の位置が一致した。

- 入力の枠（0 から数えて 2〜4 行目、8〜71 列）
- 題の位置
- 一覧の枠（5 行目から、同じ 64 列）
- 項目を並べ始める列（10 列目）

| 項目 | 扱い | noice.nvim と nui.nvim の値 |
|---|---|---|
| 入力の枠の縦の位置 | 枠の上の端（枠線の行）が、タブの行を含めた画面の上から 0 から数えて 2 行目。入力は 3 行目 | `cmdline_popup` の `position.row = 3` は中身の窓の行で、枠線は `calculate_position` で 1 行上。`relative = "editor"` はタブの行も数える |
| 入力の枠の幅 | 入力の欄は、60 列と入力の幅（カーソルの 1 列を含む）の大きい方。左右に 1 列の余白と枠線を足す | `size.min_width = 60`、`width = "auto"`、`border.padding = { 0, 1 }`。枠の全体は 64 列 |
| 横の位置 | 枠の全体を `(画面の幅 - 枠の幅) / 2` の列から置く | `position.col = "50%"` で、中身の窓を `(画面の幅 - 中身の幅) × 0.5` に置き、枠は枠線と余白の 2 列だけ左から始まる |
| 題 | 上の枠線の中央に、前後に空白を付けて描く（`" Cmdline "`） | `border.text.top` は `" " .. 種類の名前 .. " "`、nui.nvim の `top_align` の既定は `"center"` |
| 枠線 | 記号 `popup.border`。空なら ASCII の枠線（`cmdlinePopupBorder`） | `border.style = "rounded"` |
| 枠の中の色 | `commandLine.popup` | `NoiceCmdlinePopup`（`Normal`） |
| 枠線と題の色 | `commandLine.popup.border`。検索は `commandLine.popup.border.search` | `NoiceCmdlinePopupBorder` と `NoiceCmdlinePopupTitle`（`DiagnosticSignInfo`）、`NoiceCmdlinePopupBorderSearch`（`DiagnosticSignWarn`） |
| 入力の行 | 頭に `:`、`/`、`?` を残し、構文の色を付けない | `conceal` の既定で頭の文字を隠し、`icon` の印（Nerd Font）を出す。`lang` で構文の色を付ける |
| 候補の一覧 | 入力の枠の下の枠線のすぐ下の行から、入力の枠と同じ幅の枠に描く | `cmdline_popupmenu` の `position.row = 6`（枠線は 5 行目）、`size.width = 60` に余白の 2 列を足した 62 列（`M.opts`）、`border.style = "rounded"` |
| 一覧の行の数 | 15 と、`completionMenu.height`（0 でなければ）と、画面の下の端までに枠ごと収まる行の数のうち、最も小さいもの | `size.max_height = 15`、`height = "auto"` |
| 一覧の色 | 項目は `commandLine.popup`、選んでいる項目は `popup.selected`、打った語に当たる文字は `popup.match`、枠線は `commandLine.popup.border` | `winhighlight = { Normal = "Normal", FloatBorder = "NoiceCmdlinePopupBorder" }` |
| 最後の行 | 入力の間は空ける。入力を終えた後のメッセージは最後の行に出す | オーナーの nvim は `messages = { enabled = false }` |
| 重なり | 浮かべる窓、進み具合、スクロールバー、ステータス行の上（`internal/ui` の `layers.go` の表の 8.2 と 8.3） | `zindex = 200` |
| マウス | 枠の場所を、浮かべた窓と同じく何も無い所（`HitNone`）として残す（`hitState.cover`） | — |

入力の枠が画面の幅に収まらなければ、本体は枠を画面の幅まで詰め、入力の先頭を隠す。
隠し方は、最後の行に描くときと同じ `cmdlineTail` である。
入力の欄が 60 列なら、枠の横の位置は noice.nvim と同じ列になる。
題の記号と、枠と題の色の名前と、`cmdlinePopupBorder` は、基本設計 7.1「見た目の設定」にある。
入力の行に構文の色を付けないことは、[Vim との違い](../vim-differences.md)に載せてある。

一覧の項目の文字は、枠の左の余白（1 列）の後から並べ、右の 1 列の余白にスクロールバーを描く。
画面が低ければ、一覧をステータス行と最後の行の上にも重ね、1 行でも取れれば出す。
80 列 9 行の画面の noice.nvim でも、一覧はステータス行と最後の行に重なって出る（PR #362 で確認）。
1 行も取れなければ、一覧を出さない。

入力の枠を上へ詰めても最後の行の上に収まらないか、入力の欄が 2 列も取れなければ、本体は入力を最後の行に描く。
枠の上をマウスで押しても、本体は何もしない。
`HitTest` には、枠のための場所の種類は無い。

本体は、設定を描くたびに読む（`internal/editor` の `cmdlinePopup`）。
値は、client の画面（`frame`）と、ペインの部品の client の画面（`paneComponentFrame`）の `ui.Frame.CommandLinePopup` に入れる。
ポップアップの部品の client の画面（`popupComponentFrame`）は、`frame` を元に作るので、同じ値になる。
どの画面でも、その画面の `ui.Renderer` が、その画面の大きさで置き場所を決める。

選択肢の問い（`Frame.Choice`）を出している間は、最後の行から上へ問いを描き、入力の枠は出さない。
検索の一致の件数（基本設計 6.7「検索の一致の件数」）は、検索で動いた後のメッセージなので、最後の行に出す。

打つたびの検索（基本設計 6.7「打つたびの検索」）は、枠の行を避けて画面を送らない。
画面を送らずに表示できる行に一致があり、その行が枠の下にあると、一致は枠に隠れる。
200 行のファイルの 3 行目の一致で確かめると、noice.nvim も画面を送らなかった（PR #362 で確認）。
画面の外の遠くの一致（150 行目）へ画面を送ったときは、一致が画面の中ほどに出て、枠に隠れなかった。

入力の欄のタブ文字の幅は、欄の左の端を 0 列目として数える（`cmdlineTail` と `drawTextFrom`）。
このため、タブ文字の幅は最後の行に描くときと同じになり、打った末尾が欄の外に出ない。

#### 補う語と候補

補う候補と並びは、行末の語の位置で決まる。

| 語の位置 | 候補 | 並び |
|---|---|---|
| 範囲の後のコマンドの名前の途中（`:e`、`:%s`、`:finder.f`、`:w\|e`） | コマンドの名前 | 名前のバイトの順（点を含む名前の一部を除く） |
| `:e`、`:w`、`:wq`、`:x`、`:tab.new`、`:diffsplit`（と、それらへの別名）の引数の、最後の空白の後 | ファイルとディレクトリ（[「ファイルの候補」](#ファイルの候補)） | 同じ節 |
| `:b`、`:bd` の引数の全体 | `:ls` の名前（`bufferName`） | 名前かファイルの名前が語で始まるもの、名前が語を含むものの順。どちらも番号の順 |
| `:tab.send`、`:tab.sendall` の引数の全体（空白を含まないとき） | 送り先にできるほかの編集の client の番号（#640） | 繋いだ順 |
| `:tab.split` の引数の全体（空白を含まないとき） | 分割の向きの語 `right`、`down`、`left` のうち、語で始まるもの（#641） | `right`、`down`、`left` の順 |
| `:set` の引数の最後の語 | 長い Vim の名前 | 名前の順 |
| `:option.get`、`:option.set` の最初の引数、`:option.toggle` の引数 | 正規の名前（`:option.toggle` は真偽の項目だけ） | 名前の順 |
| `:set 名前=` と `:option.set 名前 ` の後の値 | 項目の型で決まる値 | 語の表の順 |
| `:help` と `:h` の引数 | `:help` で開ける語（`listHelpWords`）のうち、節の名前を除いたもの | 語で始まるもの、大文字と小文字を区別せずに語を含むものの順。どちらも名前の順で、合わせて 300 個まで |
| `:ext` の最初の引数 | `sync`、`update`、`restart` | この順 |
| `:ext restart` の後の引数 | 本体が使っている拡張機能の ID（FR-505） | 名前の順 |

コマンドの名前の候補は、次のものである。

- 本体の Ex コマンドと別名の、省略しない名前
- 設定ファイルの別名
- 拡張機能のコマンドと、`provides` の操作の名前
- `:help`、`:keys`、`:ext`、`:messages`、`:intro`

本体が同じコマンドのために足した短い名前（`:h`、`:mes`〜`:message`、`:int`、`:intr`）は、候補に出さない。
バイトの順は、Neovim の `:b<Tab>` が `bNext` を先に出すのと同じである。
ただし、点の前がほかのコマンドの名前と同じもの（`buffer.saveWithoutFormat`）は、その名前で始まる点の無い名前（`buffer`、`buffers`）の後ろに並べる（#746）。
バイトの順のままでは、`:buf<Tab><Tab>` が、一覧の `:buffers` でなく書き出しのコマンドになるためである。

バッファの候補には、ファイルの無いバッファとポップアップのバッファを出さない。
並びは、`:b` の名前の検索（`bufferByName`）と同じ段の順である。

タブを送る操作は、基本設計 4.4「タブを別の client へ送る操作」にある。
分割する操作は、基本設計 4.4「タブを新しいペインへ切り出す操作」にある。

`:set` の候補には、長い名前か短い名前（`ts` など）が語で始まる項目を出す。
`no` の後の候補は、真偽の項目に限る。
`=` の後は、値を補う。
`?`、`!`、`&` を含む語は、補う所として扱うが、候補が無い。
このときの `<Tab>` は、Neovim 0.12.5 の `:set ts?<Tab>` と同じく、何も入れない。

値の候補は、項目の型で次のとおり決まる。

- 真偽の項目は、`true` と `false` である。`:set` では補わない。
- 語の列の項目は、最後のコンマかコロンの後の語である。値が空なら、今の値を最初の候補にする。
- ほかの項目は、値が空のときに限り、今の値である。Vim の `:set ts=<Tab>` と同じである。

`:set` の値の候補は、`\` を付けた形にする。

`:help` の語は、起動した後に変わらないので、最初に求めたものを使い回す。
300 個の上限は、Neovim の `:help` の補完の上限と同じである。

次の引数は補わない。

- `:r`、`:!`、`:terminal.popup`、`:s`、`:g`、`:v` の引数。`:r` には、ファイルの読み込みが無い。
- 拡張機能のコマンドと、`provides` の操作の引数

補わない所の `<Tab>` は、Neovim の `EXPAND_NOTHING` と同じく、タブ文字として入る（`:q <Tab>`、`:s/a/b<Tab>`）。
補う所で候補が無ければ、何も入れない。
Neovim は、候補が無いと音を鳴らす。

#### 補い方

`commandLine.completeMode` は、コンマで区切った 4 つの部分として読む。
書いた部分より後ろは、最後の部分と同じにする（Vim の `check_opt_wim`）。
`<Tab>` を打った回数で、使う部分を選ぶ（`wildFlags`）。

1 回目の `<Tab>` では、候補を集め、部分の語に従って次のとおり補う。

- `longest` があれば、候補の共通の先頭を入れる。今の語より短くなるなら入れない。
- `longest` が無く `noselect` があれば、何も入れない。
- どちらも無ければ、最初の候補を入れる。

共通の先頭は、大文字と小文字を区別して数える。
Neovim は、`'fileignorecase'` のときに限り区別しない。

候補が 1 つなら、入れて補う状態を終える。
次の `<Tab>` はその後から補い始めるので、`:e dir/` の後の `<Tab>` は `dir` の中を補う。
候補が 2 つ以上なら、`full` か `noselect` で一覧を出す。
`longest` で語が伸びず、部分に `full` が無ければ、次の部分の `full` で最初の候補を入れる。

2 回目からの `<Tab>` では、今の部分に `longest` があれば共通の先頭を入れ、`full` があれば次の候補を入れる。
どちらも無ければ、何もしない。

候補が無いときの `<S-Tab>` は、最初の候補を入れてから一覧を出し、2 回前へ戻して最後の候補にする。
部分の番号は進めない。
この動作は Neovim と同じである。

最後の候補の次と、最初の候補の前では、補い始めたときの語に戻る（Neovim の `get_next_or_prev_match`）。
一覧を出していないときに次か前の候補を入れたら、一覧を出す。
一覧を出している間のキーは、候補を選ぶキーの要件（FR-198）の表のとおりである。
`<Up>` と `<Down>` は、オーナーの nvim の割り当て（`wildmenumode()` の間だけ `<C-p>` と `<C-n>`）に合わせた。

`<CR>` の動作は、一覧の状態と行末の語で決まる（`wildKey`、`wildDirectoryArg`、#363）。

| 時点 | `<CR>` の動作 |
|---|---|
| 一覧を出していて、候補を選んでいる（`selected` が 0 以上） | 入れている候補のまま一覧を閉じ、補う状態を終える。実行しない |
| 一覧を出していないか、何も選んでいない | 補う状態を終え、`State` へ渡して実行する |
| 2 行目の状態で、行末がファイルの引数を補う所（`ex.CompleteFile`）にあり、その語が `/` で終わる | 補う状態を終え、`State` へ渡さない。実行しない |

1 行目の動作は、`<C-y>` と同じである。
2 行目の何も選んでいない状態は、打った語に戻したとき、`noselect` のとき、`longest` で共通の先頭まで入れたときに当たる。
このため、`/` で終わるファイルの引数は、どの状態の `<CR>` でも実行されずにコマンドラインに残り、続く `<Tab>` でディレクトリの中を補える。

Vim 9.1 と Neovim 0.12.5 は、どの場合も `<CR>` で実行する。
2026-11-22 に、`:e al<Tab><CR>` で `alpha2.go` を、`:e beta/<CR>` でディレクトリのバッファ `beta/` を開くことを確かめた。

ディレクトリの扱いは、オーナーの nvim の `<CR>` の割り当て（`lua/core/keymaps.lua`）と同じ考え方である。
その割り当ては、ファイルを開くコマンドの名前の表にあるコマンドの引数が `/` で終わるなら、実行しない。
本体はコマンドの名前の表を持たず、`ex.Complete` が返す補う語の種類で決めるので、`:w`、`:wq`、`:x` の引数も含む。
補完で入れた語に限らず、打った語にも同じ規則を当てはめる。
この動作をやめて Vim と同じにする設定は無い（#363）。

`<CR>` は、`feedKey` が `State` へ渡す前に読む。
このため、マクロとドットリピートの再生の `<CR>` は、`State` の中で実行する。
記録している間に読んで実行しなかった `<CR>` は、`State` へ渡さないので記録にも入らない。

Neovim 0.12.5 の既定では、ファイルの補完の間の `<Up>` と `<Down>` は親と子のディレクトリへ移り、一覧を出していない間は履歴をたどる（2026-11-22 に確認）。
本体では、一覧を出していない間の `<Up>` と `<Down>` は `State` へ渡り、入力の履歴をたどる（FR-447、[「入力の履歴」](#入力の履歴)）。
補完のキーとして扱わないときの `<C-n>`、`<C-p>`、`<Left>`、`<Right>` は、何もしない。
本体のコマンドラインには、カーソルの移動が無い。

補った文字は、`wildSetWord` がキーとして `State` に渡す。
語と候補の共通の先頭を残し、残りを `<BS>` で消して、候補の残りを文字のキーで渡す。
このため、マクロを記録している間に補うと、補った後の文字が記録に入り、再生すると同じコマンドラインになる。
Vim は `<Tab>` を記録し、再生の `<Tab>` は補わずにタブ文字を入れる。

マクロとドットリピートの再生のキーは、`State` の中で解釈するので補完の処理に渡らず、`<Tab>` はタブ文字として入る。
Vim も、再生の中では `'wildchar'` のキーで補わない。
補完のキーは `internal/editor` の `feedKey` が `State` へ渡す前に読むので、キーマップの展開で入った `<Tab>` でも補う。
Vim は、展開の中では `'wildcharm'` に書いたキーに限り補う。

補う状態を作ったときのバッファとコマンドラインが今のものと違えば、本体は状態を捨てる（`currentWild`）。
違うかどうかは、キーを処理するたびと描くたびに確かめる。
実行したとき、`<Esc>` で抜けたとき、別のバッファへ移ったときがこれに当たる。

#### ファイルの候補

| 項目 | 扱い |
|---|---|
| 語の読み方 | 最後の `/` までを開くパスにし、そのディレクトリの、`/` の後で始まる名前を集める |
| `~` と環境変数 | 打った `~` は残し、環境変数は展開したパスにする |
| 隠しファイル | `/` の後が `.` で始まるときに限り集める。そのときは `.` と `..` も集める |
| 大文字と小文字 | `commandLine.completeIgnoreCase` が真なら区別しない |
| 並び | 名前のバイトの順。Vim の `'suffixes'` の既定に当たるファイルは後ろ |
| 入れる形 | ディレクトリの名前の後に `/` を付け、特別な意味を持つ文字の前に `\` を付ける |
| UTF-8 として正しくない名前 | 候補にしない |

語の最後の `/` までは、`:e` と同じ `ex.ExpandFileArg` で読む。
`\` を付けた文字を戻し、先頭の `~` と、`\` の付かない環境変数を展開する。
ディレクトリを書いていなければ client の作業ディレクトリを読み、相対パスなら作業ディレクトリの下を読む。

`..` は、パスの文字列の上で消さずに OS に解決させる。
`deep` が `beta/gamma` へのシンボリックリンクなら、`deep/../` は `beta/` を読む。
無いディレクトリを含む `nothere/../` は読めない。
どちらも Neovim 0.12.5 と同じである。

打った語の `~` は残すので、`:e ~/.con<Tab>` の候補は `~/.config/` になる。
環境変数は展開するので、`:e $HOME/.con<Tab>` の候補は絶対パスになる。
`~` だけの語は、ホームディレクトリの絶対パスにする。
どれも Neovim 0.12.5 と同じである（2026-11-22 に確認）。
環境変数は、client の外部のコマンドに足す環境変数（`childEnv`）、server のプロセスの環境変数の順に検索する。

隠しファイルの扱いは、Neovim の `:e .<Tab>` が `./` と `../` を出すのと同じである。

並びでは、ディレクトリを先にしない。
後ろへ回すのは、末尾が `.bak`、`~`、`.o`、`.h`、`.info`、`.swp`、`.obj` のどれかのファイルである。

`\` を付けるのは、名前の空白、タブ文字、`|`、`$`、`\` と、引数の先頭に来る `~` の前である（`ex.EscapeFileArg`、`ex.EscapeFileName`）。
Neovim 0.12.5 も、`note$MYVAR.txt` を `note\$MYVAR.txt` の形で入れる。
`:e` と `:w` が `ex.ExpandFileArg` で読むと、候補の名前そのものに戻る。

一覧には、名前（パスの最後の部分）だけを出す。
一覧の項目は、コマンドラインに打ったパスの、最後の部分が始まる列から並べる（Neovim の `showmatches_gettail`）。
最後の部分の始まりは、選んでいない一覧を出すときは最後の `/` の後である。
選んで出すときは、後に文字が続く最後の `/` の後である。

UTF-8 として正しくない名前を候補にしないのは、コマンドラインが文字の列（`[]rune`）だからである。
入れると U+FFFD に置き換わり、`:w` で別の名前のファイルができる。
Neovim は、バイトのまま入れる。

入れる形と読み方は、`filearg.go` の 1 つの文字の組（`fileEscapeChars`）にそろえてある。
環境変数の展開は `ex` の `fileArg` で行うので、`\` を外す前に、展開する文字かを見分けられる。
このため、`note$MYVAR.txt` を補った引数も、`\$MYVAR` と `\~` で始まる名前も、その名前のファイルを開く。
`fileEscapeChars` に無い文字の前の `\` は、名前の一部として残る（`back\slash.txt`）。
補完は、この名前を Neovim と同じく `back\\slash.txt` の形で入れる。

引数の前後の空白は、`fileArg` と、`:b` の `runBuffer` が除く。
`\` の直後の末尾の空白は、名前の一部として残す（`trimEscapedArg`、#354）。
Vim 9.1 の `del_trailing_spaces` と同じである。
このため、名前の末尾が空白のファイル（`tail `）を補った `tail\ ` を `<CR>` で開け、`:w new\ ` は末尾が空白の名前のファイルを作る。

ファイルの候補は、大きなディレクトリでも編集の全体を止めないよう、イベントループの外の goroutine で集める（`completionJob`、`collectFiles`、FR-199）。
goroutine は、1024 項目ずつ読み、そのたびに取り消されたかを確かめる。
集めている間も、イベントループは止まらず、ほかの client のキー、拡張機能のイベント、描画は進む。

集めている間、本体は、その client のキーと貼り付けを列に残す（`keyAllowed`）。
キーマップの展開の残りは、止めた入力（`suspension` の `heldInput`）に移す。
外部のコマンドと、再生中の拡張機能の結果を待つときも、同じ扱いである。
集め終えて補った後に、止めた入力を続けて、列に残したキーを処理する。

このため、`<Tab>` と同じ読み込みで届いた `<CR>`（貼り付け、tmux の `send-keys`）と、キーマップの展開の中の `<Tab><CR>` も、補った後のコマンドラインと一覧に対して働く。
候補が 1 つなら、補った後のコマンドラインを実行する。
Neovim 0.12.5 と同じ結果である。
一覧を出して候補を選んでいれば、`<Tab>` の後に打った `<CR>` と同じく、候補を決めるだけで実行しない（[「補い方」](#補い方)）。
Neovim 0.12.5 は実行する。

`<C-c>` は、集めている間でも受け付ける。
キーを読む goroutine が中断の印を立て、`interruptCompletion` が受け取る。
イベントループは、集める関数が返るのを待たずに仕事を終える（`abortCompletion`）。
`<C-c>` までのキーを捨て、補う前の語のままコマンドラインに残る。
コマンドラインを抜けないのは、Neovim 0.12.5 の補完の途中の `<C-c>` と同じである。

集める関数を待たないのは、止まったファイルシステムの `open`、`readdir`、`stat` が、取り消しても返らないためである。
応答の無い NFS の hard マウント、切れた sshfs、止まった autofs がこれに当たる。
作業ディレクトリにそこへのシンボリックリンクが 1 つあるだけでも、`:e <Tab>` の `stat` で止まる。
集める goroutine が後で返ると、`completionJobDone` は、終えた仕事の結果を捨てる。

5 万項目のディレクトリで一覧が出るまでの時間は、本体が 0.10 秒、Neovim が 0.28 秒だった（PR #353 で計測）。
この長さなら、キーを止めておいても、人がキーを打つ間隔では気にならないと判断した。

ファイルのほかの候補は、本体が持つ一覧から作るので、その場で集める。

#### 一覧の描き方

コマンドラインの行の真上に出す一覧は、Neovim 0.12.5 の `pum_display` の、コマンドラインで枠線の無いときと同じ形に描く。

| 項目 | 扱い |
|---|---|
| 縦の位置 | コマンドラインの行の真上。収まらなければ画面の一番上の行から |
| 横の位置 | 項目の文字を、項目を並べ始める位置の文字の列から並べる。その 1 列左は空白 |
| 幅 | 項目の幅の最大と 15（Vim の `'pumwidth'` の既定）の大きい方。項目が 15 列以上なら、後ろに 1 列を足す |
| 収まらない項目 | 収まる所まで描き、右の端の列に `>` を描く（Neovim の `'fillchars'` の `trunc` の既定） |
| 送り方 | 選んだ項目の上と下に、行の数の半分と 3 の小さい方の行を残す |
| スクロールバー | 項目が行の数より多ければ、右の端の 1 列に溝（`popup.scrollbar`）とつまみ（`popup.thumb`） |
| 色 | 項目は `popup`、選んでいる項目は `popup.selected`、打った語に当たる先頭は `popup.match` |

`completionMenu.height` が 0 でなければ、一覧は下からその行の数までにする。
項目が 2 つ以上あるのに 1 行しか取れなければ、一覧を出さない。

コマンドラインの先頭を隠しているときは、隠した分だけ一覧を左へずらす。

一覧が右の端に収まらないときの幅は、次のとおり決まる。

- 15 列より広く取れるなら、右の端までにする。
- 取れなければ、16 列にして右の端に寄せる。
- それも取れなければ、画面の幅にする。

選んだ項目が離れた位置へ移ったときは、1 画面ぶん送る。
式は `pum_set_selected` と同じである（`scrollCompletion`）。
一覧の番号（`ID`）が替わったら、先頭から出す。
つまみの高さと位置は、`pum_redraw` と同じ式で決める。

`popup.match` は、項目の先頭が、補い始めたときの語と大文字と小文字を区別せずに同じなら、その部分に重ねる。
Neovim の `PmenuMatch` に当たり、既定は太字である。
`popup.scrollbar` の既定は、`popup` と同じ背景の色である。
Neovim の `PmenuSbar` が `Pmenu` へのリンクであるのに合わせた。
`popup.thumb` の既定は、7 番の背景の色である。
Vim 9.1 の暗い背景の `PmenuSbar` の `ctermbg=248` に近い、明るい灰色を選んだ。

#### 入力の履歴

コマンドライン（`:`）と検索（`/`、`?`）の入力では、`<Up>` と `<Down>` で履歴をたどれる（FR-446〜FR-448、#733）。
積む規則とたどる規則は、Vim 9.1 に合わせた。
規則は #733 の表にあり、境界の動作は 2026-12-21 に手元の Vim 9.1 で確かめた。

| 項目 | 扱い |
|---|---|
| 持つ場所 | `command.State` の `hist`（`histories`） |
| 1 件の形 | `command.HistoryEntry`（打ったままの行、入力を始めたキー `:`、`/`、`?`、積んだ時刻） |
| 積む時 | `cmdlineKey` が `<CR>` と `<Esc>` で入力を終えるとき |
| 打ったキーかの見分け | `Replaying` と、`State.SetKeyMapped` で渡した印 |
| たどる状態 | `State` の `walk`（`histWalk`） |
| `*` と `#` | `actSearchWord` が、決めたパターンを検索の履歴に積む（`pushSearchWord`） |
| 補完との分け方 | 一覧を出している間の `<Up>` と `<Down>` は、候補を選ぶキー（FR-198） |
| 上限 | 設定の `commandLine.historySize`（基本設計 7.3「設定の表」） |

`histories` は、コマンドラインと検索の 2 つの並びを持つ。
どちらも古い順に並べる。
履歴は、レジスターと同じく `State.TakeOverShared` で複製して引き継ぎ、server に 1 つとして client の間で共有する（FR-58）。
並びは、積むたびにその場で書き換えるので、`State` の間で配列を共有しない。
履歴を `internal/editor` でなく `State` に持たせるのは、マクロに記録した `:<Up><CR>` の再生が、`State` の中だけで進むためである。

検索の履歴は、オフセットを含めて打ったままの文字列を持つ。
同じ中身かは、行と入力を始めたキーで決め、時刻は比べない（`sameEntry`）。
時刻は、エディタを終えた後も残す履歴を、複数の server の間で合わせるのに使う（FR-449、#734）。

`<CR>` では、コマンドを実行する前に履歴へ積む。
このため、`:e` で別のバッファへ移っても、移った先の `State` へ引き継がれる。

`State` は、マクロの再生とドットリピートの中（`Replaying`）のキーと、`State.SetKeyMapped` で展開から入ったと渡されたキーを、打ったキーでないとする。
`internal/editor` の `remapper` は、展開した右辺のキーに印（`remapKey.mapped`）を付け、`feedMapped` が 1 個ずつ `State` に渡す。
一覧から実行するコマンドライン（`:finder.commands` などで選んだもの）も、展開と同じく打ったキーでないとする。

`histWalk` は、次の値を持つ。

- 打った行にいるか
- 呼び出している行の位置と中身
- 絞り込む文字列
- 打ったキーが入ったか

たどる状態は、入力を始めるたびに作り直し、ほかの `State` へ引き継がない。
入力している間にも、別の client が積んだ並びを `TakeOverShared` で引き継ぐ。
このため、打った行にいることを並びの長さで表さず、呼び出している行の位置は、たどる前に行の中身で検索し直す（`histWalk.walkStart`）。
入力の途中に積まれた行も、最も新しい行としてたどれる。

`pushSearchWord` は、パターンを、区切りの文字を持たない行（`HistoryEntry.Delim` が 0）として積む。
Vim 9.1 で、`*` の行は `/` と `?` で打った同じパターンの行と別の行になり、`#` の行とは 1 つになったのに合わせた。

一覧を出している間の `<Up>` と `<Down>` は、`State` へ渡す前に `wildKey` が読む。
一覧を出していなければ `State` へ渡り、履歴をたどる。
呼び出した行は補完の状態（`wildMenu.line`）と違うので、補う状態は捨てる。

上限は、積むたびとたどるたびに読み、溢れた分を古いほうから捨てる。

履歴は、エディタを終えた後も残す（FR-449、#734）。
`state.json` の項目 `history` に 2 つの並びを書き、server の起動のときに読み戻す。
形式と、複数の server の履歴の合わせ方は、基本設計 4.10「入力の履歴」にある。

| 項目 | 扱い |
|---|---|
| 設定 | `commandLine.historyPersist`（基本設計 7.3「設定の表」）。既定は残す |
| 読む時 | server の起動の後、最初のバッファの `State` を作り、`Editor.shared` を初めて決めるとき（`newBuffer` から `Editor.loadHistory`） |
| 書く時 | server を終えるとき（`Editor.SaveState`）。カーソルの位置を残した後、拡張機能を止める前 |
| 書けないとき | 終えることは止めず、ログに記録する |

設定は、読むときと書くときのそれぞれで、その時点の値を読む。

読んだ履歴は、`State.SetHistories` で入れる。
動いている間に、ほかの server が残した履歴は読み直さない。
Vim 9.1 と Neovim 0.12.5 と同じである。

書く履歴は、`Editor.shared`（client の間で共有する状態の最新を持つ `State`）から `State.Histories` で取り出し、`persist.SaveHistory` で書く。
積むたびには書かない。
これも Vim 9.1 と Neovim 0.12.5 と同じである。

書けなかったことは、端末を戻した後なので、メッセージの行には出さない。
新しいバージョンの本体が書いた項目（`persist.ErrNewerItem`）のときは、利用者に直せないので、Info で記録する。
