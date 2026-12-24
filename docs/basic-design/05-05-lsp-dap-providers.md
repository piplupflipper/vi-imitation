[基本設計](../basic-design.md) / 5. 拡張機能

### 5.5 LSP と DAP の提供者の宣言

段階 3 では、LSP と DAP の機能を、本体のプロトコルに依存しない操作と、その操作を引き受ける拡張機能（提供者）に分ける（FR-94）。
本体は操作とキーと表示を持ち、拡張機能は宣言ファイルの `provides`（5.1）で引き受ける操作を名乗る。
本体は言語サーバーとデバッグアダプターのプロトコルを知らず、拡張機能は外部のプロセス（言語サーバー、デバッグアダプター）とのやり取りを閉じ込める。

nvim の作りを調べた結果（#177 の「参考」。nvim v0.12.5 の runtime と nvim-dap `cfa2d58`）は次のとおりで、この分け方の参考にした。

- LSP のクライアントは nvim 本体の Lua の runtime（`runtime/lua/vim/lsp/`）にあり、エディタの機能とは Vim の汎用の差し込み口でつなぐ。LSP が有効になると、バッファごとに `'tagfunc'`（`<C-]>`）、`'formatexpr'`（`gq`）、`'omnifunc'`、`K`（ホバー）を設定する（`doc/lsp.txt` の `lsp-defaults`）
- 診断は、LSP に依存しない枠組み `vim.diagnostic` が名前空間ごとに持つ（`doc/diagnostic.txt`）
- DAP は nvim 本体に無く、プラグイン nvim-dap が持つ。アダプターは `dap.adapters.<名前>` に登録し、他のプラグインは `dap.listeners.before` と `dap.listeners.after` で差し込む（`doc/dap.txt`）

本体の操作の名前は次のとおりである（仮）。

| 種類 | 操作の名前（仮） | 本体が持つもの |
|---|---|---|
| 移動 | `definition`、`implementation`、`typeDefinition` | 移る（`editor/open` と同じ移動）か、移動先の周りの写しをポップアップで見る（1.4。FR-110）。候補が複数なら一覧の部品で選ばせる |
| 表示 | `hover` | テキストのバッファの部品のポップアップ |
| 一覧 | `references`、`documentSymbols`、`workspaceSymbols` | 一覧の部品。選んだ項目へ移る |
| 編集 | `format`、`rename`、`codeAction`、`completion` | 返ったトランザクションの適用（4.2）。`rename` は新しい名前をコマンドラインの引数（`:rename 新しい名前`）で受け取り、`codeAction` は一覧で選ばせる |
| デバッグ | `breakpoint.toggle`、`breakpoint.conditional`、`breakpoint.clear`、`debug.continue`、`debug.pause`、`debug.terminate`、`debug.restart`、`debug.runLast`、`debug.stepOver`、`debug.stepIn`、`debug.stepOut`、`debug.toggleUI`、`debug.evaluate`、`debug.watch` | 印（`sign/set`）と停止位置への移動と、DAP のペイン（6.4）と、式の値のポップアップ（6.4 の「エディタからの式の評価」） |

診断は、段階 2 までと同じく `diagnostic/set` で受け取り、どの拡張機能が送ったかを問わずに本体が持つ（nvim の `vim.diagnostic` と同じ分け方）。
診断の一覧（`<leader>le`、`<leader>lE`）と次と前の診断への移動（`<leader>lj`、`<leader>lk`）は、本体が持つ診断から作るので、提供者に問い合わせない。

本体は、キーで操作が呼ばれたら、カーソルのあるバッファのファイルの種類で、その操作を名乗った稼働中か未起動の拡張機能を探し、`provider/invoke`（5.3）で問い合わせる（仮）。
提供者が無ければ、メッセージの行に「hover の提供者がありません（ファイルの種類 text）」のように出す（仮）。
同じ操作を複数の拡張機能が名乗ったときの選び方は 10 章の未決の項目で、それまでは先に読んだ拡張機能を使う（仮。6.7 の同じ ID のコマンドの扱いと同じ）。
提供者への問い合わせは、段階 2 の LSP のコマンドと同じく受け付けたことだけを応答し、結果を後から届けてよい（6 章の冒頭）。
`gq` は Vim のオペレーターなので、範囲を `format` の引数として渡し、提供者が範囲の整形を返す（仮）。提供者が無ければ、Vim の `gq` の既定の動作（行の折り返し）にするかは 10 章の未決の項目である。
`<C-]>` は `definition` で移る。

`completion`（補完）は、段階 2 から 10 章の未決の項目で、操作の名前だけを決めておいた。
#671 で、補完とシグネチャの取り決めを決めた（6.3 の 2/2 の「インサートモードの補完」。FR-420〜FR-436）。

- 操作の名前 `signatureHelp`（`ext.OpSignatureHelp`。仮）を足す。表の「表示」の種類に当たる
- `completion` と `signatureHelp` は、キーで呼ぶ操作でなく、インサートモードの入力ごとに本体が問い合わせる操作である。`provider/invoke` を使わず、`completion/request`、`completion/resolve`、`signatureHelp/request`（5.3。拡張機能 API の版 0.43.0）で問い合わせ、答えを応答で受け取る。提供者の選び方は、ほかの操作と同じ（`exthost.Host.Provider`）である
- どちらも、ノーマルモードのキーとコマンドラインからは呼ばない。`provides` で名乗っても、コマンドラインの操作の名前（`:completion`、`:signatureHelp`）には足さない（`providerExCommands` と、`docs/agent/commands.md` の一覧を作る `cmd/docgen` が、`ext.Operation.Invokable` の偽の操作として除く。#679）。足すと `provider/invoke` が送られ、拡張機能が答える形を持たないためである。この除き方は、LSP の拡張機能が `provides` に `completion` を足すより前にマージする（拡張機能 API を足す PR に入れる。PR #674 のレビューの推奨 7）。インサートモードで手で出すキーは、補完の `<C-@>`（FR-420）だけである
- `completion` と `signatureHelp` の提供者が無いバッファでは、打つたびの問い合わせを送らず、「提供者がありません」も出さない（打つたびに出るため）

#721 で、ほかの拡張機能がファイルと行を指定してブレークポイントを足し、消す口（`breakpoint/edit`。5.3 の「ブレークポイントの追加と削除のリクエスト」。FR-443）を足した。
本体は、`breakpoint.toggle` を名乗った提供者を、ほかの操作と同じ選び方（`exthost.Host.Provider`）で選び、`provider/invoke` でなく `breakpoint/apply` で中継する。
選ぶときのファイルの種類は、カーソルのあるバッファでなく、置く先のファイルの種類（開いていればバッファの種類、開いていなければ名前から決めた種類）である。
新しい操作の名前は足していないので、`provides` もコマンドラインの操作の名前も変わらない。

#814 で、止まっている間に式を評価する `debug.evaluate` と、式をウォッチ式に足す `debug.watch` を足した（拡張機能 API の版は 0.49.0。FR-481〜FR-483）。

- 同じ ID を、ノーマルモードでは対象を取らない操作、ビジュアルモードではオペレーターとして登録する（`internal/input` の `providerKeys` の 2 行）。オペレーターにすると、選んだ範囲を `provider/invoke` の `range` で渡し、ノーマルモードへ戻る今の経路（`gq` と同じ）をそのまま使える。ノーマルモードのオペレーター（モーションを待つ）にはしない
- 操作の ID の一覧（`input.Actions`）では、この 2 つだけが、種類の違う 2 件になる。モードが重ならないので、設定の `keymap` の `{ "action": "debug.evaluate" }` は、割り当てるモードで 1 つに決まる
- 式は、`args` の `text`（`:debug.evaluate 式`）、`range` の範囲の文字列、`cursor` の位置の識別子の順に、あるものから提供者が取り出す
- 範囲を取るがテキストを変えないので、ヤンクと同じくドットリピートに記録しない（`internal/command` の `repeatable`）。編集を禁止したバッファでも断らない
- 選んだ範囲は、ほかのオペレーターと同じ規則で決まる。行単位の選択は両端の閉じた範囲の全体に広げ、文字単位の選択は、一部だけが掛かる閉じた範囲を開く（FR-469）
- 古い本体（0.48.0 まで）は、`provides` のこの 2 つを知らない操作として警告にして無視する

#203 で、次のとおり実装した。

- 操作の名前は `ext.Operation` の定数で、この版の API の知らない名前の `provides` は警告にして無視する（`ext.Manifest.Validate`）。`provides` だけを持つ拡張機能は `activation` を空にしてよく、操作が呼ばれた時点で起動する（`exthost.Host.Send`）
- 提供者の候補は、操作を名乗り、ファイルの種類の契機を持たないか、その `pattern` のどれかがバッファのファイルの種類と一致する拡張機能である。候補のうち未起動か起動中か稼働中のものを、宣言ファイルを読んだ順に探す。停止中、再起動待ち、無効のものは飛ばす（`exthost.Host.Provider`）。DAP の拡張機能はファイルの種類の契機を持たないので、どのバッファでも提供者になる
- #339 で、設定のファイルの種類の契機（`settingsFileType`。6.7）を持つ拡張機能は、ファイルの種類の契機を持つものとして扱うようにした（`ext.Manifest.HandlesFileType`）。設定から足したファイルの種類でだけ候補になり、設定に何も書いていなければどのバッファでも候補にならない。この扱いが無いと、設定の無い整形ツールの拡張機能（6.10）はファイルの種類の契機を持たないことになり、LSP の拡張機能より宣言ファイルを先に読む（ディレクトリの名前が `formatter` < `lsp`）ので、Go のバッファの `gq` まで引き受ける。拡張機能 API の版は上げていない（メッセージの形は変わらず、本体が宣言ファイルを読む規則だけが変わる）
- 既定のキーは、操作の ID と、拡張機能の ID の代わりに `input.ProviderExtension` を入れた操作として、本体のキーマップに登録する（`input.DefaultKeymapLeader`）。`internal/command` からは拡張機能の操作に見え、問い合わせの口（`command.Extensions`）で `internal/editor` が提供者に置き換える（`internal/editor/provider.go`）。`gq` と、ビジュアルモードの `debug.evaluate` と `debug.watch`（#814）はオペレーター、他は対象を取らない操作である
- 操作は、どれかの拡張機能が `provides` で名乗っていれば、コマンドラインから操作の名前で呼べる（`:hover`、`:rename 新しい名前`）。名前の後の文字列は、`command/execute` と同じく `args` の `text` で渡す。拡張機能のコマンドと同じ名前なら、拡張機能のコマンドを優先する
- 「ポップアップで見る」（`<leader>ld` など）は、`args` の `peek` を true にした移動の操作で、提供者が移動先の行から 10 行を `popup/show` で出す。ポップアップの部品（FR-110）ができるまでの仮の形である
- 名前の変更の新しい名前と、条件付きのブレークポイントの条件は、入力の行の部品（1.4）ができるまで、コマンドラインの引数（`args` の `text`）で渡す。キーで呼んで引数が無ければ、提供者が渡し方を知らせて失敗する
- 名前の変更の既定のキー `<leader>ln` は、操作 `rename` を呼ばずに、コマンドラインに `:rename `（末尾に空白）を入れて止まる（#659。`editcmd.CommandLineExtension` の操作）。利用者が新しい名前を打って `<CR>` で実行し、`<Esc>` で何も変えずに戻る。コマンドラインへ入る前に、カーソルのあるバッファのファイルの種類で `rename` の提供者があるかを確かめ、無ければコマンドラインに入らずに「rename の提供者がありません」を出す（`command.State.CommandLineCheck`）。`:rename` を手で打ったときと、設定の `keymap` のキーの列の展開（`"<F2>": ":rename "`）は、今までどおり `<CR>` の後に提供者を選ぶ。設定の `keymap` で `{ "action": "rename" }` を割り当てたキーは操作を直接呼ぶので、上の規則で渡し方を知らせて失敗する
- 一覧の操作（`references`、`documentSymbols`、`workspaceSymbols`）は、#670 までは提供者が `choice/ask` で選ばせていた。#670 で、標準の LSP の拡張機能が、ファジーファインダーの部品（`ext.ViewFinder`）を中央のポップアップに開いて選ばせる形にした（6.3 の「参照とシンボルの一覧」。FR-418、FR-419）。本体の側は変えていない
- 診断の一覧（`<leader>le`、`<leader>lE`）は、一覧の部品ができるまで、カーソルの近くのポップアップにテキストで出す。次と前の診断への移動は、診断の範囲の開始の位置の順で、端で折り返す（nvim の `vim.diagnostic.jump` と同じ）
- 提供者の操作は本体の操作なので、拡張機能の操作を全て繰り返す規則（FR-12）ではなく、FR-06 の規則に従う。対象を取らない操作（ホバー、移動、一覧、名前の変更、コードアクション、ブレークポイント、デバッグの操作）は、ドットリピートの記録の対象にしない（`internal/command` の `repeatable`。`editcmd.Ref.Provider`）。名前の変更とコードアクションはテキストを変えうるが、編集は提供者が後から `buffer/edit` で届けるので記録の対象にならず（6 章の冒頭）、`:rename` は Ex コマンドなので Vim と同じく記録しない。`x` の後に `K` か `<leader>db` を打ってから `.` を打つと、`x` を繰り返す。`gq{モーション}` はオペレーターなので、Vim の `gq` と同じく繰り返す（#203 のレビュー）
- マクロとドットリピートの再生中（FR-19）は、`provider/invoke` の params の `sync` を true にし、提供者は操作の完了まで応答を遅らせる。標準の LSP と DAP の拡張機能の操作ごとの完了の決め方は、6 章の冒頭にある（#217）
- `codeAction`、`debug.toggleUI`、`completion` は、標準の拡張機能がまだ引き受けない（`completion` は #671 の実装で LSP の拡張機能が引き受ける。上の #671 の項）。キーは登録してあり、押すと提供者が無いと出る。`<leader>l?` と `<leader>d?`（キーの一覧。FR-90）はまだ登録しない。`debug.toggleUI` は #421 で DAP の拡張機能が引き受けた（6.4 の「デバッグのペインとセッションの後始末」）
- #399 で、DAP の拡張機能が `debug.toggleUI` を引き受けることにした（6.4 の「デバッグの設定、セッション、区画」。FR-277）。ペインの中の区画のキーは本体の操作にせず、DAP の拡張機能の `contributes.popupKeys`（`children` で区画ごとに分ける）にする。区画の中だけの働きで、ほかの提供者が引き受ける本体の操作にする理由が無いためである
