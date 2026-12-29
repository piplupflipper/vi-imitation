[基本設計](../basic-design.md) / 5. 拡張機能

### 5.5 LSP と DAP の提供者の宣言

段階 3 では、LSP と DAP の機能を、プロトコルに依存しない本体の操作と、その操作を引き受ける拡張機能（以下、提供者）に分ける（FR-94）。
本体は、操作、キー、表示を受け持つ。
拡張機能は、引き受ける操作を宣言ファイルの `provides` に書く（基本設計 5.1「宣言ファイル」）。
本体は、言語サーバーやデバッグアダプターと直接通信しない。
言語サーバーやデバッグアダプターのプロセスとの通信は、拡張機能が行う。

この分け方は、nvim の構成を参考にした。
nvim v0.12.5 の runtime と nvim-dap `cfa2d58` を調べた結果は、次のとおりである（#177 の「参考」）。

- LSP のクライアントは、nvim 本体の Lua の runtime（`runtime/lua/vim/lsp/`）にあり、Vim の汎用のオプションとキーの割り当てを通してエディタの機能とつながる。LSP が有効になると、バッファごとに `'tagfunc'`（`<C-]>`）、`'formatexpr'`（`gq`）、`'omnifunc'`、`K`（ホバー）を設定する（`doc/lsp.txt` の `lsp-defaults`）
- 診断は、LSP に依存しない枠組み `vim.diagnostic` が名前空間ごとに持つ（`doc/diagnostic.txt`）
- DAP は nvim 本体に無く、プラグイン nvim-dap が持つ。アダプターは `dap.adapters.<名前>` に登録し、ほかのプラグインは `dap.listeners.before` と `dap.listeners.after` に処理を登録する（`doc/dap.txt`）

本体の操作の名前は、`ext.Operation` の定数で、次のとおりである（#203）。

| 種類 | 操作の名前 | 本体の分担 |
|---|---|---|
| 移動 | `definition`、`implementation`、`typeDefinition` | カーソルの移動か、移動先の周りの抜粋のポップアップ |
| 表示 | `hover`、`signatureHelp` | ホバーはテキストのバッファの部品のポップアップ、シグネチャは専用の窓 |
| 一覧 | `references`、`documentSymbols`、`workspaceSymbols` | 一覧の部品の表示と、選んだ項目への移動 |
| 編集 | `format`、`rename`、`codeAction`、`completion` | 返ったトランザクションの適用（基本設計 4.2「編集とバージョン番号」） |
| デバッグ | `breakpoint.toggle`、`breakpoint.conditional`、`breakpoint.clear`、`debug.continue`、`debug.pause`、`debug.terminate`、`debug.restart`、`debug.runLast`、`debug.stepOver`、`debug.stepIn`、`debug.stepOut`、`debug.toggleUI`、`debug.evaluate`、`debug.watch` | 印（`sign/set`）、停止位置への移動、DAP のペイン（基本設計 6.4「DAP」）、式の値のポップアップ（基本設計 6.4「エディタからの式の評価」） |

移動の操作は、`editor/open` で移動先へ移る。
候補が複数なら、提供者が `choice/ask` で利用者に選ばせる。

「ポップアップで見る」操作（`<leader>ld` など）は、`args` の `peek` を true にした移動の操作である（FR-110）。
提供者は、`editor/open` の params の `peek` を true にして移動先を送り、定義の全体の範囲が分かれば `peekRange` に入れる（FR-513、#1049）。
本体は、`peekRange` の行の抜粋を、編集を禁止したバッファとしてカーソルの近くのポップアップに出す（`internal/editor` の `peekOpen`、基本設計 1.4「ポップアップとペインの表示の部品」）。
`peekRange` が無ければ、移動先の行の 3 行前から 20 行を抜粋にする。

標準の LSP の拡張機能は、言語サーバーが `LocationLink` を返したときに、その `targetRange` を本体の位置に変換して `peekRange` に入れる（`cmd/vi-imitation-ext-lsp` の `client.resolve`）。
`Location` の範囲は、名前の部分だけのことがあり、定義の全体と見分けられないので入れない。
pyright 1.1.410 は、名前の部分だけの範囲を `Location` で返す（2026-12-28 に確認）。
`targetRange` が `targetSelectionRange` と等しく、1 行に収まるときも、名前の部分だけの範囲とみなして入れない（`location.definition`）。
lua-language-server 3.18.2 の `textDocument/definition` は、2 つの範囲のどちらにも名前の部分だけを入れる（2026-12-29 に確認）。
2 つの範囲が等しくても、複数の行にわたれば `peekRange` に入れる。
ty 0.0.39 が `textDocument/typeDefinition` でモジュールに返す範囲のように、定義の全体を指すためである。
問い合わせた文書と別の文書に定義があり、応答を待つ間にその文書が編集されたときも、範囲がどのバージョン番号のものかが決まらないので入れない。

一覧の操作は、標準の LSP の拡張機能が、ファジーファインダーの部品（`ext.ViewFinder`）を中央のポップアップに開いて選ばせる（基本設計 6.3「参照とシンボルの一覧」、FR-418、FR-419、#670）。
利用者が項目を選ぶと、ポップアップを閉じて、選んだ項目の場所へ移る。

`codeAction` は、候補を一覧で選ばせる設計である。
この操作を引き受ける標準の拡張機能はまだ無いので、実装は無い（2026-12-24）。

`rename` は、新しい名前をコマンドラインの引数（`:rename 新しい名前`）で受け取る。
条件付きのブレークポイントの条件も、コマンドラインの引数（`args` の `text`）で受け取る。
どちらも、引数が無ければ、提供者が渡し方を知らせて失敗する。

診断は `diagnostic/set` で受け取り、どの拡張機能が送ったかを問わずに本体が持つ。
nvim の `vim.diagnostic` と同じ分け方である。
診断の一覧（`<leader>le`、`<leader>lE`）と、次と前の診断への移動（`<leader>lj`、`<leader>lk`）は、本体が持つ診断から作るので、提供者に問い合わせない。
診断の一覧は、カーソルの近くのポップアップにテキストで出す。
次と前の診断への移動は、診断の範囲の開始の位置の順で移り、端で折り返す（nvim の `vim.diagnostic.jump` と同じ）。

利用者がキーで操作を呼ぶと、本体は提供者を選び、`provider/invoke`（基本設計 5.3「メッセージ」）で問い合わせる。
提供者の候補は、`provides` にその操作を書き、カーソルのあるバッファのファイルの種類を受け持つ拡張機能である。
ファイルの種類の契機を持たない拡張機能は、どのファイルの種類でも候補になる。
契機を持つ拡張機能は、その `pattern` のどれかがバッファのファイルの種類と一致すれば候補になる。
DAP の拡張機能はファイルの種類の契機を持たないので、どのバッファでも提供者になる。

本体は、候補のうち未起動、起動中、稼働中のものを、宣言ファイルを読んだ順に探し、最初のものを使う（`exthost.Host.Provider`）。
停止中、再起動待ち、無効のものは飛ばす。
未起動の提供者は、操作が呼ばれた時点で起動する（`exthost.Host.Send`）。
このため、`provides` だけを持つ拡張機能は `activation` を空にしてよい。
同じ操作を複数の拡張機能が `provides` に書いたときの選び方は、基本設計 10「未決の項目」にある。

提供者が無ければ、本体はメッセージの行に「hover の提供者がありません（ファイルの種類 text）」のように出す。

設定のファイルの種類の契機（`settingsFileType`、基本設計 6.7「宣言ファイルと設定に足す項目」）を持つ拡張機能は、ファイルの種類の契機を持つものとして扱う（`ext.Manifest.HandlesFileType`、#339）。
設定から足したファイルの種類でだけ候補になり、設定に何も書いていなければ、どのバッファでも候補にならない。
この扱いが無いと、設定の無い整形ツールの拡張機能（基本設計 6.10「整形ツール」）は、ファイルの種類の契機を持たないことになる。
宣言ファイルはディレクトリの名前の順に読み、`formatter` は `lsp` より先になるので、Go のバッファの `gq` まで整形ツールの拡張機能が引き受けることになる。

提供者への問い合わせでも、提供者は受け付けたことだけを応答し、結果を後から届けてよい（基本設計 6「標準の拡張機能」）。

`provides` に、本体の拡張機能 API が定めていない操作の名前があると、本体は警告を出し、その項目を使わない（`ext.Manifest.Validate`）。

既定のキーは、本体のキーマップに登録する（`input.DefaultKeymapLeader`）。
登録する操作は、操作の ID と、拡張機能の ID の代わりの `input.ProviderExtension` で表す。
`internal/command` は、この操作を拡張機能の操作と同じ型で扱い、`command.Extensions` のインターフェースで問い合わせる。
`internal/editor` は、その問い合わせの中で提供者に置き換える（`internal/editor/provider.go`）。
`gq` と、ビジュアルモードの `debug.evaluate` と `debug.watch`（#814）はオペレーターで、ほかは対象を取らない操作である。

`gq` は Vim のオペレーターなので、範囲を `format` の引数として渡し、提供者が範囲の整形を返す。
提供者が無いときに Vim の `gq` の既定の動作（行の折り返し）にするかは、基本設計 10「未決の項目」にある。
`<C-]>` は `definition` で移る。

操作は、どれかの拡張機能が `provides` に書いていれば、コマンドラインから操作の名前で呼べる（`:hover`、`:rename 新しい名前`）。
名前の後の文字列は、`command/execute` と同じく `args` の `text` で渡す。
拡張機能のコマンドと同じ名前なら、拡張機能のコマンドを優先する。

名前の変更の既定のキー `<leader>ln` は、提供者へ問い合わせずに、コマンドラインに `:rename ` と現在の名前を入れて止まる（`editcmd.CommandLineExtension` の操作、FR-520、#659、#726）。
利用者は、新しい名前に直して `<CR>` で実行する。
`<Esc>` を打つと、何も変えずに戻る。
設定の `keymap` で `{ "action": "rename" }` を割り当てたキーも、同じ操作になる（`input.UserBinding`）。

現在の名前は、カーソルの位置を含む、Unicode の文字、数字、`_` の続く範囲である（`internal/command/target` の `IdentifierAt`）。
`*` と `#` の単語は、漢字とひらがなのように文字の種類が変わる所で切れるので使わない。
名前の一部だけを入れると、利用者が直さずに `<CR>` を打ったときに、その一部の名前へ変わる。
標準の LSP の拡張機能は、新しい名前が今の名前と同じかを、同じ取り方の関数（`cmd/vi-imitation-ext-lsp` の `wordAt`）で判定する。
2 つの関数の結果が同じことは、`cmd/vi-imitation-ext-lsp` のテスト `TestRenameUnchangedName` が確かめる。
`$` や `-` を名前に使う言語では、名前の一部だけが入る。
記号を名前に含めるかは言語ごとに違い、本体は言語ごとの規則を持たないためである。

言語サーバーの `textDocument/prepareRename` で名前を問い合わせると、応答が届くまでコマンドラインを出せないので、バッファの行だけから決める。
カーソルが空白や記号の上にあるときは、先に識別子があっても名前を入れない。
言語サーバーが名前を変えるのは、カーソルの位置の識別子だからである。

本体は、コマンドラインへ入る前に、カーソルのあるバッファのファイルの種類で `rename` の提供者があるかを確かめる（`command.State.CommandLineCheck`）。
無ければコマンドラインに入らずに、「rename の提供者がありません」を出す。
`:rename` を手で打ったときと、設定の `keymap` のキーの列の展開（`"<F2>": ":rename "`）では、書いた文字だけがコマンドラインに入り、`<CR>` の後に提供者を選ぶ。

提供者の操作は本体の操作なので、ドットリピートには、拡張機能の操作を全て繰り返す規則（FR-12）でなく、本体の編集コマンドを記録する規則（FR-06）を使う。
対象を取らない操作は、ドットリピートの記録の対象にしない（`internal/command` の `repeatable`、`editcmd.Ref.Provider`）。
対象を取らない操作は、ホバー、移動、一覧、名前の変更、コードアクション、ブレークポイント、デバッグの操作である。
`x` の後に `K` か `<leader>db` を打ってから `.` を打つと、`x` を繰り返す。
名前の変更とコードアクションはテキストを変えうるが、編集は提供者が後から `buffer/edit` で届けるので、記録の対象にならない（基本設計 6「標準の拡張機能」）。
`:rename` は Ex コマンドなので、Vim と同じく記録しない。
`gq{モーション}` はオペレーターなので、Vim の `gq` と同じく繰り返す（#203）。

マクロとドットリピートの再生中（FR-19）は、本体が `provider/invoke` の params の `sync` を true にし、提供者は操作の完了まで応答を遅らせる（#217）。
標準の LSP と DAP の拡張機能の、操作ごとの完了の決め方は、基本設計 6「標準の拡張機能」にある。

`codeAction` のキー `<leader>la` は登録してあり、打つと、提供者が無いことを知らせる。
`debug.toggleUI` は DAP の拡張機能が（基本設計 6.4「デバッグのペインとセッションの後始末」、FR-277、#399、#421）、`completion` と `signatureHelp` は LSP の拡張機能が引き受ける。
LSP のキーの一覧の `<leader>l?` と、DAP のキーの一覧の `<leader>d?`（FR-90）は、提供者に問い合わせず、本体が一覧を出す（`input` の `keyListKeys`）。

DAP のペインの中の区画（スレッド、ウォッチ式、REPL など、ペインの中で切り替える画面）のキーは、本体の操作にしない。
DAP の拡張機能の `contributes.popupKeys` に、`children` で区画ごとに分けて書く（#399）。
区画の中だけで使うキーで、ほかの提供者が引き受ける本体の操作にする理由が無いためである。

`completion` と `signatureHelp`（`ext.OpSignatureHelp`）は、キーで呼ぶ操作ではなく、インサートモードの入力ごとに本体が問い合わせる操作である（基本設計 6.3「インサートモードの補完」、FR-420〜FR-436、#671）。
本体は `provider/invoke` を使わず、`completion/request`、`completion/resolve`、`signatureHelp/request`（基本設計 5.3「インサートモードの補完のメッセージ」）で問い合わせ、答えを応答で受け取る。
この 3 つのリクエストは、拡張機能 API 0.43.0 で使える。
提供者の選び方は、ほかの操作と同じ `exthost.Host.Provider` による。

`completion` と `signatureHelp` は、ノーマルモードのキーからもコマンドラインからも呼ばない。
`provides` に書いても、コマンドラインの操作の名前（`:completion`、`:signatureHelp`）には足さない（#679）。
足すと `provider/invoke` を送ることになり、拡張機能が答える形を持たないためである。
`providerExCommands` と、`docs/agent/commands.md` の一覧を作る `cmd/docgen` は、`ext.Operation.Invokable` が偽を返す操作として、この 2 つを除く。
インサートモードで利用者が手で補完を出すキーは、`<C-@>`（FR-420）だけである。

`completion` と `signatureHelp` の提供者が無いバッファでは、入力のたびの問い合わせを送らず、「提供者がありません」も出さない。
出すと、文字を打つたびに知らせが出るためである。

ほかの拡張機能は、リクエスト `breakpoint/edit` で、ファイルと行を指定してブレークポイントを足し、消せる（基本設計 5.3「ブレークポイントの追加と削除のリクエスト」、FR-443、#721）。
本体は、`provides` に `breakpoint.toggle` を書いた提供者を `exthost.Host.Provider` で選び、`provider/invoke` でなく `breakpoint/apply` で中継する。
選ぶときのファイルの種類は、カーソルのあるバッファでなく、ブレークポイントを置く先のファイルの種類である。
そのファイルを開いていればバッファの種類を使い、開いていなければ名前から決めた種類を使う。
新しい操作の名前は無いので、`provides` もコマンドラインの操作の名前も変わらない。

`debug.evaluate` は、デバッグで止まっている間に式を評価する操作である。
`debug.watch` は、式をウォッチ式に足す操作である（FR-481〜FR-483、#814）。
2 つとも、拡張機能 API 0.49.0 で使える。

- 同じ ID を、ノーマルモードでは対象を取らない操作、ビジュアルモードではオペレーターとして登録する（`internal/input` の `providerKeys` の 2 行）。オペレーターにすると、`gq` と同じ処理で、選んだ範囲を `provider/invoke` の `range` で渡し、ノーマルモードへ戻せる。ノーマルモードのオペレーター（モーションを待つ）にはしない
- 操作の ID の一覧（`input.Actions`）では、この 2 つだけが、種類の違う 2 件になる。モードが重ならないので、設定の `keymap` の `{ "action": "debug.evaluate" }` は、割り当てるモードで 1 つに決まる
- 式は、`args` の `text`（`:debug.evaluate 式`）、`range` の範囲の文字列、`cursor` の位置の識別子の順に、あるものから提供者が取り出す
- 範囲を取るがテキストを変えないので、ヤンクと同じくドットリピートに記録しない（`internal/command` の `repeatable`）。編集を禁止したバッファでも断らない
- 選んだ範囲は、ほかのオペレーターと同じ規則で決まる。行単位の選択は、折りたたみで閉じた範囲が両端にあれば、その範囲の全体に広げる。文字単位の選択は、一部だけが掛かる閉じた範囲を開く（FR-469）
- 拡張機能 API 0.48.0 までの本体は、`provides` のこの 2 つを、定めていない操作として警告し、使わない
