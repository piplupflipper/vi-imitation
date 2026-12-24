[基本設計](../basic-design.md) / 6. 標準の拡張機能 / 6.3 LSP（2/2）

#### インサートモードの補完

#671 で、インサートモードで言語サーバーの補完の候補を出し、選んだ候補の説明と、関数の引数の表示（シグネチャ）を出す形を決めた（FR-420〜FR-436）。
2026-12-16 のオーナーの決め（要件定義 4.17 の 1〜7）を前提にし、それ以外の点をこの節で決めた。
実装は、この節を書いた後に issue に分けて行う。
名前と数値は、断りが無くてもどれも仮である。

読んだものは次のとおりである。

- オーナーの nvim の blink.cmp の設定（`~/.config/nvim/lua/plugins/blink.lua`）と、その版の blink.cmp（コミット 78336bc89ee5365633bcf754d93df01678b5c08f）の `lua/blink/cmp/config/`、`completion/accept/init.lua`、`signature/trigger.lua`、`sources/lib/init.lua`（`get_lsp_capabilities`）、`sources/lsp/completion.lua`、`sources/lsp/cache.lua`、`keymap/presets.lua`
- Neovim 0.12.5 の `runtime/lua/vim/lsp/completion.lua`（`autotrigger` の既定）
- 本体の REPL の補完（`internal/editor` の `consolecomplete.go`。1.4 の「入力の行の補完」）、補完の一覧の描き方（`internal/ui` の `completion.go`。7.4）、ホバー（`internal/editor` の `showPopup`、`cmd/vi-imitation-ext-lsp` の `hover` と `hoverText`）、整形の編集の当て方（`cmd/vi-imitation-ext-lsp` の `formattingTransaction`）、言語サーバーへ名乗る能力（`cmd/vi-imitation-ext-lsp` の `clientCapabilities`）、DAP の拡張機能の REPL の補完（`cmd/vi-imitation-ext-dap` の `panecomplete.go`）

オーナーの blink.cmp の設定の値は次のとおりである。
この節で blink.cmp の振る舞いとして書いたことは、上のソースで読んだものに限る。
読んでいないことには「確かめていない」と書いた。
オーナーの nvim は起動していない。

| 設定 | オーナーの値 | blink.cmp の既定（上のコミットの `lua/blink/cmp/config/`） |
|---|---|---|
| `keymap.preset` | `enter` | `default` |
| `keymap["<Tab>"]`、`keymap["<S-Tab>"]` | `select_next`（`select_prev`）、`snippet_forward`（`snippet_backward`）、`fallback` | preset の `enter` では `snippet_forward`（`snippet_backward`）、`fallback` |
| `completion.list.selection` | `preselect = false`、`auto_insert = false` | どちらも `true` |
| `completion.documentation` | `auto_show = true`、`auto_show_delay_ms = 200` | `auto_show = false`、`auto_show_delay_ms = 500`、`update_delay_ms = 50`、窓は `max_width = 80`、`max_height = 20`、一覧が下にあるときの向きは右、左、下、上の順 |
| `completion.ghost_text` | `enabled = false` | `enabled = false` |
| `signature` | `enabled = true` | `enabled = false`。出す契機は `show_on_trigger_character = true`、`show_on_keyword = false`。窓は `max_width = 100`、`max_height = 10`、向きは上、下の順、`show_documentation = false` |
| `sources.default` | `lazydev`、`lsp`、`path`、`snippets`、`buffer` | `lsp`、`path`、`snippets`、`buffer` |
| 一覧の窓（`completion.menu`） | 書いていない | `max_height = 10`、向きは下、上の順。一覧に出す候補は 200 個まで（`completion.list.max_items`） |
| 確定（`completion.accept`） | 書いていない | `create_undo_point = true`、`resolve_timeout_ms = 100` |
| 打つたびの契機（`completion.trigger`） | 書いていない | `show_on_keyword = true`（文字、数字、`-`、`_`）、`show_on_trigger_character = true`、空白とタブ文字と改行の後は出さない（`show_on_blocked_trigger_characters`） |

##### 補完の処理の分担

補完の仕組みを、入力の先（バッファのカーソルの行か、`console` の部品の入力の行か）と問い合わせの先（提供者の `completion` か、`console/complete` か）に依らない部分と、それぞれに当てる部分に分ける（オーナーの決め 7）。
本体が知るのは、言語に依らない候補の形（下の「候補の形と拡張機能 API」）だけで、LSP の型は `cmd/vi-imitation-ext-lsp` の中に閉じる。

| 部品 | 置き場所 | 内容 |
|---|---|---|
| 補完の状態と規則 | 新しいパッケージ `internal/complete`（機能の層。2 章） | 1 行の中身とカーソル（バイトの位置）の上で働く、補完の状態（問い合わせの番号、答えを待っている問い合わせ、答えの候補、答えを求めた中身、絞り込んだ候補、選んでいる候補、一覧の番号、最後に見た中身）と、それを動かす規則（キーの後に問い合わせるか閉じるか、答えを当てるか捨てるか、絞り込み、選んだ候補を保つこと、キーの振り分け、候補を入れるキーの列と記録する列の組 `replaceKeys`）。今の `internal/editor` の `consolecomplete.go` の `consoleCompletion`、`refreshCompletion`、`typedAfter`、`replaceKeys` と、`completion.go` の `completionChoice` の選び方を移す。`ext` と `internal/editcmd` だけを import する |
| 照合の関数 | `ext`（`ext.MatchCompletion`） | FR-422 の照合（大文字と小文字を区別しない、最初の文字が同じで残りが順に現れる。先頭の、語の文字でない文字の同じ並びは除いて比べる。#686）と、前方一致かどうか。本体の絞り込みと、LSP の拡張機能の答える前の絞り込み（FR-431）が同じ関数を使い、拡張機能が除いた候補と本体が出す候補が食い違わないようにする |
| 入力の先と問い合わせの先 | `internal/editor` | `console` の部品の入力の行（今の `consolecomplete.go` を、`internal/complete` を使う形に書き直す）と、バッファのカーソルの行（新しく `insertcomplete.go`）。入力の先は、1 行の中身とカーソルを渡し、候補を入れるキーの列を `command.State.SubstituteKey` で解釈させる。問い合わせの先は、問い合わせを送り（`exthost.Host.Send`）、答えを `internal/complete` の候補にする |
| 描き方 | `internal/ui` | 一覧（`ui.CompletionMenu`。カーソルの行の下に置く向きを `placeCompletion` に足す。7.4）、説明の窓、シグネチャの窓 |
| 答えの読み込み | `internal/exthost` | 答えの JSON を、イベントループの外で型に読み込んでからイベントにする（下の「絞り込みとキーの応答」） |

`internal/complete` を `internal/editor` の中に置かないのは、REPL とバッファの 2 つの入力の先が同じ規則を使うことを、パッケージの境目で保つためである。
`internal/command` と `internal/ui` と同じ層に置くので、それらを import しない。
`command.State` の操作（`SubstituteKey`、マクロの記録の置き換え）は、`internal/editor` が `internal/complete` の返したキーの列で呼ぶ。

REPL の補完の利用者から見た振る舞いは変えない。
REPL とバッファで違う点は、次の表のとおり、`internal/complete` の引数か、入力の先ごとの部品（`internal/editor`）で分ける。
表は、`internal/editor` の `consolecomplete.go`、`console.go`（`consoleInputText`）、`internal/ui` の `console.go`（`drawConsoleMenu`）、`internal/command` の `pos.go`（`prevChar`）と `state.go`（`KeyHook`、`SubstituteKey`）を読んで作った（PR #674 のレビューの必須 3）。

| 点 | REPL（`console` の入力の行。今のまま） | バッファ（インサートモード） | 分け方 |
|---|---|---|---|
| キーを読む所 | 組の入力の行の `KeyHook`（`consoleKey` の先頭の `completeKey`） | バッファの `KeyHook`（`popupStateKey`。どのバッファにも付いている）の先頭 | 入力の先の部品 |
| 答えを待つ間（一覧を出していない）の `<C-e>` | 問い合わせを取り消し、キーを消費する | 扱わない。元のキー（利用者の割り当て）として働く。カーソルが動けば、下の「問い合わせの契機」の規則で取り消す | 引数 |
| 一覧を出している間の `<C-@>` | 扱わない（今のまま） | 説明を出すか閉じる | 引数 |
| 答えを当てたときの絞り込み | しない（答えの全部を出す） | 打った語で絞り込む。LSP の言語サーバーは、打った語で絞り込まずに候補を返すことがある（下の「言語サーバーの補完の応答の実測」の vtsls は、1 文字の語に、その文字で始まらない候補を含む 1001 個を返した） | 引数 |
| 照合に使う文字列と規則 | 入れる文字列（`Insert()`）の前方一致（大文字と小文字を区別しない） | 絞り込みの文字列（`filter`）を `ext.MatchCompletion` で照合し、前方一致を先にする | 引数 |
| 問い直し | 中身が変わるたび（`console/complete` の答えには「候補は途中まで」の印が無いので、いつも途中までとして扱う） | 答えの `incomplete` で決める | 引数 |
| 同じ候補の判定（選んだ候補を保つ） | 表示の文字列と入れる文字列 | 名前、補足（`labelDetail` と `description`）、入れる文字列 | 引数（判定の関数） |
| 入れる文字列の改行と制御文字 | 改行を空白に替え、タブ文字の他の制御文字を捨てる（`consoleInputText`） | 改行はそのまま入れ（`editcmd.Rune('\n')`。下の「確定と追加の編集」）、タブ文字の他の制御文字を捨てる | 入力の先の部品 |
| 記録の `<BS>` と `<Del>` の数え方 | 結合文字を前の文字と一緒にした 1 文字ずつ（`consoleKey` の `<BS>` の単位） | 1 符号位置ずつ（インサートモードの `<BS>` は `prevChar` で 1 符号位置を消す） | `replaceKeys` の引数 |
| 候補の位置と確定のときの確かめ | 入力の行の中身とカーソルが答えを求めたときと同じか（ほかの client は打てない） | バッファの版と、その後の編集でずらす（下の「確定と追加の編集」） | 入力の先の部品 |
| 追加の編集、解決、説明、シグネチャ | 無い | ある | バッファの側だけ |
| 一覧の置き場所 | 入力の行の真上、窓の中（`placeCompletionIn`） | カーソルの行の下か上（下の「窓の置き場所」） | 描き方 |
| 選んでいない候補の色、選んだ印 | 本文と同じ既定の色、項目の左の `>` | `popup`（コマンドラインの補完と同じ）、項目の左の `>`（色を出せない端末のため。REPL と同じ） | 描き方 |
| 一覧の列 | 表示の文字列、種類 | 名前、補足、種類 | 描き方 |
| 問い合わせの番号 | 部品（切り替えの部品では子）ごと | 同じ拡張機能へ送る `completion/request` の間で重ならない番号（エディタ全体で 1 つの数を増やすなど。#679）。最後に送った番号の答えだけを使う判定は client ごと | 入力の先の部品 |
| 閉じる契機の追加 | 区画の切り替え、部品を閉じた、履歴をたどった（`noteConsoleInput`） | インサートモードを抜けた、別のバッファへ移った | 入力の先の部品 |

##### 問い合わせの契機

REPL の補完の契機（1.4 の「入力の行の補完」の「問い合わせる契機」）を、カーソルの行に当てる。

| 場合 | 動き |
|---|---|
| 利用者のキー（貼り付けを含む）でバッファの中身が変わり、カーソルの前が語の文字（文字、数字、`_`） | 問い合わせる。種類は `invoked` |
| 同じく、カーソルの前が語の文字でも空白でもない文字（`.`、`(` など） | 問い合わせる。種類は `character` で、その文字を添える。問い合わせを言語サーバーへ送るかは、拡張機能が言語サーバーの `triggerCharacters` で決める（FR-430）。本体は言語ごとの文字の表を持たない |
| 前の答えが「候補は途中まで」で、カーソルの位置へ語の文字を打ち足した | 問い合わせ直す。種類は `incomplete`（語の文字でない文字を打ったときは、上の行の `character` にする） |
| 前の答えが「候補はすべて」で、カーソルの位置へ語の文字を打ち足しただけ（`typedAfter`） | 問い合わせない。本体が絞り込む（FR-422） |
| 同じく、ただし答えを待っている問い合わせ（`<C-@>` などで送ったもの）がある | 問い合わせ直す。種類は `invoked`。待っている答えは中身が変わったので捨てられ、問い合わせ直さないと利用者が求めた問い合わせの答えがどこにも出ないため（PR #681 のレビューの推奨 1） |
| カーソルの前が空白か行の先頭 | 問い合わせず、一覧を閉じ、待っている問い合わせを取り消す |
| 中身が変わらずにカーソルだけが動いた | 一覧を閉じ、待っている問い合わせを取り消す |
| 一覧を出していないときの `<C-@>`（`<C-Space>`） | カーソルの前に依らずに問い合わせる。種類は `invoked` |
| 候補を入れた直後の中身 | 問い合わせない（入れたことで一覧が出直さない。REPL と同じ） |

出さない場面（FR-421）は、REPL の「再生中は問い合わせない」に、バッファに固有のものを足した。

| 場面 | 理由 |
|---|---|
| マクロとドットリピートの再生中 | 再生は記録した文字列を入れる（下の「アンドゥの単位と記録」）ので、答えを使わない |
| 行ごとの同時の入力（FR-141）の間 | 候補を入れるキーの列は、カーソルの位置の語の長さで `<BS>` の数を決めるが、ほかの入力の位置の語は長さが違いうる |
| 編集を禁止したバッファ（4.6） | 候補を入れられない |
| 拡張機能へ送っていないバッファ（5.3） | 拡張機能は中身を持たない |
| ポップアップとペインの部品のバッファ | 提供者がファイルの種類で選ばれるのは、編集の client のタブのバッファだけにする。部品の入力の行は、`console` の補完（FR-297）が受け持つ |
| `completion.enabled` が偽のバッファ、`completion.auto` が偽のときの打つたびの契機 | 設定（下の「インサートモードの補完の設定」） |
| カーソルのあるバッファのファイルの種類で `completion` の提供者が無い | 問い合わせ先が無い。提供者の選び方は 5.5 と同じ（`exthost.Host.Provider`）。設定に書いたスニペットがあれば、問い合わせずに一覧を出す（下の「スニペット」） |

問い合わせは、REPL と同じく、キーの処理を止めず、FR-17 の期限で待たない。
次の問い合わせを送るときと一覧を閉じるときは、答えを待っている前の問い合わせを取り消す（`$/cancel`）。
問い合わせを間引く時間は置かない。
下の「言語サーバーの補完の応答の実測」で、言語サーバーの答えは 2 回目からおよそ 1〜26 ms で、打鍵の間より短いことが多く、取り消しは言語サーバーへの `$/cancelRequest` で伝わるためである。
補完の状態は client ごとに持つ（コマンドラインの補完の `viewFields.wild` と同じ）。
同じバッファを 2 つの client が開いていても、打った client の一覧だけを出す。

##### 候補の形と拡張機能 API

拡張機能 API の版を 0.43.0 にして、次を足す。
#670（PR #672）は拡張機能 API を変えずにマージされ、0.43.0 を使わなかったので、補完は 0.43.0 から使う。

| 向き | メソッド（仮） | 種類 | 内容 |
|---|---|---|---|
| 宣言ファイル | `provides` の `signatureHelp` | 項目 | シグネチャの操作の名前（`ext.OpSignatureHelp`）。`completion` は前から名前だけある |
| 本体 → 拡張機能 | `completion/request` | リクエスト | カーソルの位置の候補を問い合わせる（`ext.CompletionRequestParams`） |
| 本体 → 拡張機能 | `completion/resolve` | リクエスト | 1 つの候補の説明と追加の編集を問い合わせる（`ext.CompletionResolveParams`） |
| 本体 → 拡張機能 | `signatureHelp/request` | リクエスト | カーソルの位置のシグネチャを問い合わせる（`ext.SignatureHelpParams`） |

`provider/invoke` を使わないのは、`provider/invoke` の答えは受け付けたかだけ（`ok`）で、結果を `popup/show` などの別の知らせで後から届ける形だからである。
補完は、問い合わせごとの答えを番号で突き合わせて古い答えを捨てるので、`console/complete` と同じくリクエストと応答の組にした。
提供者の選び方は 5.5 の `provider/invoke` と同じで、`provides` に `completion`（`signatureHelp`）を名乗り、バッファのファイルの種類の契機を持つ拡張機能を選ぶ。

`completion/request` の形は次のとおりである。

| 項目 | 内容 |
|---|---|
| params | `buffer`、`version`（問い合わせた時点のバージョン番号）、`position`（カーソル。`ext.Position`）、`seq`（1 から増やす番号。同じ拡張機能へ送る `completion/request` の間で重ならない。client ごとの番号では、2 つの client が同じバッファで同じ `seq` を使い、拡張機能が解決で別の client の候補を引きうるため。#679）、`trigger`（`kind` は `invoked`、`character`、`incomplete` のどれか。`character` なら `character` にその文字） |
| result | `ok`（候補を求められたか。偽なら一覧を出さない）、`incomplete`（真なら「候補は途中まで」。FR-422）、`items`（候補の列。並べた順に出す） |
| 候補（`ext.CompletionItem`） | `id`（拡張機能が決める文字列。解決で使う）、`label`（一覧に出す名前。改行を含めない）、`labelDetail`（名前のすぐ後ろに空白なしで出す補足。引数の形など。省ける）、`description`（補足の欄に出す短い補足。import 先など。省ける）、`filter`（絞り込みの文字列。空なら `label`）、`text`（入れる文字列。空なら `label`）、`snippet`（入れる文字列がスニペットの書式の本文なら真。省ける。拡張機能 API 0.51.0 で足した。下の「言語サーバーのスニペット」）、`start` と `end`（置き換える範囲。カーソルの行の中のバイトの位置で、`start` ≦ カーソル ≦ `end`）、`kind`（種類の名前。省ける。一覧の右の欄に出す）、`resolve`（解決で説明か追加の編集を得られうるなら真）、`edits`（追加の編集。`ext.Edit` の列で、どの編集の位置も `version` の中身を指す。`ext.Transaction` の逐次の数え方とは違う。開始の位置の降順、同じ始まりなら終わりの位置の降順（空でない範囲を先、挿入を後。`ext.SortCompletionEdits` で並べられる）に並べ、編集どうしと置き換える範囲を重ねない。同じ位置への 2 つの挿入は重なりとして弾く。`ext.ValidateCompletionEdits` で確かめる。#679 の PR #680 のレビューの必須 1 と再レビューの必須 1。本体が追加の編集を 1 つずつ `version` の位置からずらして当てる（下の「確定と追加の編集」）ので、どの位置も同じ版を指す必要がある）、`editsDropped`（拡張機能が言語サーバーの追加の編集を捨てたなら真。省ける。下の「LSP の拡張機能の補完とシグネチャの応答」） |
| 検査 | 本体は `ext.CompletionItem.Validate` で、`label` が空でないこと、`label`、`labelDetail`、`description`、`kind` が改行を含まないこと、範囲がカーソルの行の文字の境目にありカーソルを含むこと、範囲が空白とタブ文字を含まないこと（`snippet` が真の候補を除く）、`resolve` が真なら `id` が空でないこと、`edits` が `ext.ValidateCompletionEdits` を通ること（#679）を確かめ、通らない候補をログに残して捨てる（`ext.ConsoleCompletionItem.Validate` と同じ扱い）。置き換える範囲が空なら、その位置への追加の編集の挿入も重なりとして弾く（空の行の先頭で `<C-@>` を打ち、言語サーバーがファイルの先頭への import を返したときなど。本体は空の範囲の位置にある点を挿入の後ろへずらすので、弾かないと import が候補の後ろに入る。LSP の拡張機能は、この場面で候補の `edits` を空にし `editsDropped` を真にする）。空白を含む範囲を除くのは、範囲を消す `<BS>` が字下げの幅で消す（`internal/command` の `softBackspace`。位置の前が空白だけのとき）と、消す文字の数がずれるためである。範囲が空白を含まなければ、範囲を消す `<BS>` の前の文字はいつも空白でない文字なので、`softBackspace` は働かない |
| 版 | 本体は、params の `version` を、候補の範囲と追加の編集の位置を数えた版として、答えと一緒に覚える |

置き換える範囲をカーソルの行の中のバイトの位置で持つのは、`console/complete` の候補と同じ 1 行の数え方にして、`internal/complete` が両方を同じに扱えるようにするためである。
LSP 3.17 は、補完の候補の `textEdit` の範囲を 1 行で、問い合わせた位置を含むものと定めているので、この形で表せる。

`completion/resolve` は、params が `buffer`、`version`（今のバージョン番号）、`seq`（候補を受け取った問い合わせの番号）、`id` で、result が `ok`、`documentation`（説明の本文。空なら説明は無い）、`format`（`plaintext` か `markdown`。`popup/show` の `ext.PopupFormat` と同じ）、`edits`（追加の編集。どの編集の位置も params の `version` の中身を指し、数え方と並べ方は候補の `edits` と同じ。欄を省けば（JSON に無いか `null`）一覧の候補の `edits` のまま、空の配列なら追加の編集を当てない。#679 のオーケストレータの決め）である。
候補の `text` の空は「`label` を入れる」なので、空の文字列を入れる候補は表せない（同じ決め）。
本体は、途中までの答えの後は、次の答えが届くまで前の答えを絞り込んで出し続けるので、利用者は最後の答えより古い答えの候補を選んで解決を求めうる。
拡張機能は、答えた一覧を、バッファごとに、問い合わせたカーソルの前の語の始まり（起点）ごとに直近の 4 個（仮）まで `seq` と一緒に持ち（起点もバッファごとに直近の 8 個（仮）。下の「LSP の拡張機能の補完とシグネチャの応答」の「覚えるもの」。#682）、それより古い `seq` の解決には、言語サーバーへ送らずに、再起動の後と同じ規則で答える（`ok` を偽か、`editsDropped` を真。下の「LSP の拡張機能の補完とシグネチャの応答」）（PR #674 のレビューの推奨 2。vtsls 0.3.0 も、解決のための一覧を直近の 12 個まで持つ。`@vtsls/language-service` の `CompletionCache` の `RestrictedCache(12)`）。
本体は、解決の答えを、候補を受け取った問い合わせの `seq` と `id` の組で覚える（`id` は同じ答えの中でだけ重ならない）。
写しの版が解決の params の `version` と違えば、`ok` を偽で答える（追加の編集をその版の位置で数えられないため）。
この確かめは `ext/server` の口が行い、ハンドラーを呼ばずに答える（3 つのリクエストのどれも同じ。#679）。

`signatureHelp/request` は、params が `buffer`、`version`、`position`、`seq`、`trigger`（`kind` は `character`、`retrigger`、`invoked` のどれか。`character` と `retrigger` なら打った文字）で、result が `ok`、`label`（有効なシグネチャ。改行を含めない）、`active`（いま入力している引数の、`label` の中のバイトの範囲 `start` と `end`。無ければ省く）、`count` と `index`（シグネチャの数と、有効なものの番号。1 つなら省く）である。
`ok` が偽か `label` が空なら、本体はシグネチャを閉じる。
答えが `ext.SignatureHelpResult.Validate` を通らなければ、本体はシグネチャを出さず（出していれば閉じ）、ログに書く（#679）。
解決の答えが `ext.CompletionResolveResult.Validate` を通らなければ、本体は `ok` が偽の答えと同じに扱い（説明を出さず、一覧のときの候補のまま確定する）、その候補を確定したときは「追加の編集を当てられなかった」の知らせ（下の「1 回の確定で出す知らせ」の順 2）を出し、ログに書く（#679）。
解決の答えの `edits` は、JSON の欄なしと `null` を「一覧のまま」、`[]` を「追加の編集なし」に読む。Go の拡張機能は空の配列を `ext.NoCompletionEdits()` で作る（nil のスライスへのポインタは `null` になる）。

`ext/server` の口は、`Server.Completion`、`Server.CompletionAsync`、`Server.CompletionResolve`、`Server.CompletionResolveAsync`、`Server.SignatureHelp`、`Server.SignatureHelpAsync` の 6 つで（#679。言語サーバーの答えを待つ間にメッセージを処理する goroutine を塞がないよう、3 つのリクエストのどれも非同期で受けられる）、`console/complete` と同じく、登録していなければ `ok` を偽にした結果を答える。
ハンドラーは params の `version` の写しを受け取り、写しが無いか版が違えば、`ext/server` がハンドラーを呼ばずに `ok` を偽で答える。
取り消した問い合わせへの応答は、処理する前に取り消したものと同じ RequestCancelled（-32800）の誤りになり、本体は記録せずに捨てる。
照合の上限の数（`ext.MaxCompletionItems`）、語の文字の判定（`ext.IsCompletionWordRune`、`ext.CompletionWordStart`）、種類の名前（`ext.CompletionKinds`）は `ext` に置き、本体と拡張機能が共有する。
0.42.0 までの本体は `completion/request` を送らず、`signatureHelp` を知らない操作として警告にして無視する（`ext.Manifest.Validate`）。
LSP の拡張機能は、`initialize` の `apiVersion` を `VersionLess` で比べず、そのまま名乗ってよい（古い本体は問い合わせないだけである）。

##### 絞り込みとキーの応答

打つたびに本体が行うことは、カーソルの行の中身を読む、問い合わせを送る（送るだけで待たない）、持っている候補を絞り込む、一覧を描く、の 4 つである。
要件定義 8.1 の応答の基準（分けた構成の最大 20 ms 以下）に収めるため、候補の数に比例する処理のうち重いものをイベントループの外へ出す。

| 処理 | 場所 | 候補の数との関係と、測った時間 |
|---|---|---|
| 答えの JSON を型に読む | イベントループの外。`exthost.SendOptions` に読み込む型を渡し、応答を受け取った goroutine で読み込んでから `exthost.QueryResult` にする（仮。今の `QueryResult.Decode` はイベントループで呼ぶ） | 候補に比例する。下の測りで、1000 個で約 2.0 ms、3000 個で約 6.0 ms、5000 個で約 9.9 ms で、イベントループで読むと 5000 個で基準の半分を使う |
| 打った語で絞り込む | イベントループ | 候補に比例する。下の測りで、5000 個を `ext.MatchCompletion` の形（最初の文字が同じで残りが順に現れる）で照合して約 0.10 ms、前方一致で約 0.03 ms |
| 一覧を描く | イベントループ（描画） | 見えている行（`completionMenu.height`）だけを描く。幅を決めるために、出す候補の表示の幅を測る（今の `placeCompletionIn` と同じ）。候補に比例するが、文字の幅を測るだけである |
| 説明とシグネチャの本文を折り返す | イベントループ（描画） | 1 つの本文（80 列 × 20 行まで出す）だけを折り返す |

候補が数千個になるのは、言語サーバーが打った語で絞り込まずに返すときである（下の測りの vtsls は 1 文字の語に 1001 個、約 400 KB を返した）。
そのときは、LSP の拡張機能が、答える前に打った語で同じ照合をして絞り込み、残りが 1000 個を超えたら先頭の 1000 個を「候補は途中まで」として答える（FR-431）。
本体へ届く答えは 1000 個（本体の候補の形で約 220 KB）までになり、途中までなので、続けて打つと問い合わせ直して残りの候補も届く。
blink.cmp も一覧に出す候補を 200 個（`completion.list.max_items`）に絞るが、絞る前の候補を全部持って照合する。
本体は持つ候補を 1000 個に絞るので、1000 個を超える答えでは、打つたびに言語サーバーへ問い合わせ直す分だけ候補の届くのが遅れる。

測りは、2026-12-16 に、本体の候補の形に近い構造体（表示の文字列、絞り込みの文字列、入れる文字列、範囲、種類、短い説明）の列を Go 1.26.3 の `encoding/json` で読み、照合したもの（AMD Ryzen 9 8945HX。`go test -bench` で 200 回の平均）である。
測りのコードはリポジトリに置いていない。

並びは、拡張機能の並べた順を保ち、打った語に前方一致する候補を先にする。
照合の点数で並べ替えない（blink.cmp は点数と `sortText` で並べ、最近と頻繁に選んだ候補と近くにある語を上げる）。
並べ替えを足すと打つたびの処理が候補の数 × log の時間になり、言語サーバーの並びの意図（gopls と pyright の `sortText`）からも離れるためである。

キーと選び方は、REPL の補完（FR-297）と同じにする（オーナーの決め 6。1.4 の「入力の行の補完」の「キー」）。
補完のキーは、REPL と同じく `command.State` の `KeyHook` の中で読む（PR #674 のレビューの必須 2）。
バッファにはどれも `KeyHook`（`internal/editor` の `popupStateKey`）が付いていて、インサートモードではキーを解釈する前（キーマップを引く前）に呼ばれるので、その先頭で、カーソルのあるバッファの補完の一覧を出していればキーを読む。
コマンドラインの補完のように `internal/editor` の `feedKey`（`State.Feed` へ渡す前）で読む形は採らない。
`SubstituteKey` は `KeyHook` の中から呼ぶ前提で、`Feed` が記録したキー（`hookRecorded`）だけを置き換えるので、`feedKey` で読んで `State` へ渡さなかった `<CR>` は記録に無く、置き換える列も記録に入らない（`qaifo<Tab><CR><Esc>q` の `@a` が `fo` だけを入れる）。
`KeyHook` はマクロの再生でも呼ばれるが、再生中（`Replaying`）は補完のキーとして読まずに `false` を返す（REPL の `completeKey` と同じ）。
このため、一覧を出しているときの `<C-n>`、`<C-p>`、`<C-e>` は補完の操作になり、出していないときは（答えを待っているだけのときも）、同梱の設定の例のインサートモードの割り当て（`<C-n>` は下の行へ、`<C-e>` は行末へ）を含め、今までどおりのキーとして働く。
blink.cmp の preset の `enter` の `<C-n>` と `<C-p>` が `fallback_to_mappings`、`<C-e>` が `cancel` と `fallback` で、一覧が無ければ元のキーに戻るのと同じである。
一覧を出しているときの `<CR>` で何も選んでいなければ、一覧を閉じて改行を入れる（blink.cmp の `accept` と `fallback`）。

一覧は、カーソルの行の下に、出す候補の置き換える範囲の始まり（`start` の最小）の文字の列から並べ、下に入らなければ上に出す（7.4 の表の「置く向き」。blink.cmp の一覧の向きの既定は下、上の順）。
縦と横の決め方は、Neovim 0.12.5 の `pum_compute_vertical_placement` と `pum_compute_horizontal_placement` の、カーソルの行に置くときのものに合わせる（コマンドラインの一覧で写した決め方の、置く行だけが違う）。
一覧の 1 行は、名前（`label`）、そのすぐ後ろの `labelDetail`、1 列空けた補足の欄（`description`）、1 列空けた種類の欄（`kind`。`ui.CompletionMenu.Kinds`）の順に並べる（PR #674 のレビューの必須 4）。
補足の欄は、`ui.CompletionMenu` に足す（仮に `Details`）。`labelDetail` と補足の欄は、名前より目立たない色（仮に `popup.detail`。既定は `popup` の文字を暗くしたもの）で描く。
名前の欄（名前と `labelDetail`）の幅は 40 列（仮。`internal/editor` の `insertMenuMaxItemWidth`）、補足の欄は 30 列（blink.cmp の既定の `label_description` の `max` と同じ）までにし、長いものは末尾を `…` で切る。
画面の幅が足りなければ、名前の欄を 16 列まで、補足の欄を 8 列まで `…` で切って縮め、それでも入らなければ種類の欄、補足の欄の順に省き、名前を残す（#683 のレビューの裁定要 1 へのオーケストレータの決め。最も広い候補 1 つのために、一覧の全体から補足と種類の欄が消えないようにする。gopls の `rand.Int(rand io.Reader, max *big.Int) (n *big.Int, err error)` は 60 列を超える）。
blink.cmp の既定は、名前の欄（`label` と `label_detail`）が 60 列までである（上のコミットの `menu.lua`）。本体は 100 列の画面に種類の欄まで収めるため、狭くした。
オーナーの blink.cmp も、既定の一覧の列（`completion.menu.draw.columns` の `{ 'label', 'label_description', gap = 1 }`。上のコミットの `lua/blink/cmp/config/completion/menu.lua`）で `labelDetails.description` を名前の右に出している。
長い説明（LSP の `detail` が型の全体のとき）は一覧に出さず、説明の窓に出す。

選んでいた候補を保つ「同じ候補」の判定は、名前、`labelDetail`、`description`、入れる文字列の 4 つが同じことにする。
gopls v0.25.0 は、`import "fmt"` だけのファイルの `ran` に、名前も入れる文字列も `rand` の候補を 2 つ返し、違いは `labelDetails.description`（`math/rand` と `crypto/rand`）と追加の編集だけだった。
pyright 1.1.410 の `defaultd` への `DefaultDict` の 2 つの候補も、`labelDetails.description`（`typing` と `typing_extensions`）だけが違った（どちらも 2026-12-16 に PR #674 のレビューが確かめた）。
名前と入れる文字列だけで判定すると、`ran<Tab><Tab>`（`crypto/rand` を選ぶ）の後の `d` で絞り込み直すときに、今の `refreshCompletion` の `slices.IndexFunc` が最初に当たる `math/rand` の候補を選び直し、`<CR>` で `math/rand` の import が入る。
4 つが同じで追加の編集だけが違う候補は、一覧の見た目で見分けられないので、最初に当たるものを選ぶ（拡張機能が見分けの値を足す形は、gopls と pyright のこの 2 つの例では要らなかったので採らない）。
REPL の判定は、今のまま表示の文字列と入れる文字列にする（REPL の候補は補足を持たない）。

##### 確定と追加の編集

候補の挿入は、REPL と同じく、置き換える範囲のカーソルの前を消す `<BS>`、後ろを消す `<Del>`、入れる文字のキーの列にして、`command.State.SubstituteKey` でインサートモードのキーとして解釈させる（`replaceKeys`）。
入れる文字列が改行を含むときは、改行をそのまま入れ、字下げを足さない（言語サーバーへ `insertTextMode` の `asIs` だけを名乗る。下の「LSP の拡張機能の補完とシグネチャの応答」）。
改行のキーは `editcmd.Rune('\n')` にする。インサートモードの文字の入力（`internal/command` の `insert.go` の `inputEdit`）は、文字の `\n` を、`<CR>`（自動インデント。設定の `indent.auto`）と違って字下げを足さずに入れ、再生でも同じ中身になる（PR #674 のレビューで確かめた）。

`<BS>` と `<Del>` を `SubstituteKey` で通常のキーとして解釈させるので、利用者が設定の `keymap` でインサートモードの `<BS>` か `<Del>` の割り当てを変えていると、入れるときの消し方もそれに従う（REPL と同じ。1.4 の「入力の行の補完」）。
再生でも同じ割り当てで解釈するので、その場と再生の中身は同じになる。
字下げの幅で消す `<BS>`（`softBackspace`）は、置き換える範囲に空白を含む候補を `Validate` で除く（上の「候補の形と拡張機能 API」）ので働かない。

**位置のずらし方**（PR #674 のレビューの必須 1）

置き換える範囲と追加の編集（`edits`）は、候補を求めた時点の版（答えなら問い合わせの params の `version`、解決の答えの追加の編集なら解決の params の `version`）の中身を指す。
その版から確定の時点までに、そのバッファには、確定する client の打ち足しのほかに、ほかの client の編集、拡張機能の `buffer/edit`（整形を含む）、保存の前の整形が入りうる。
`internal/complete` は 1 行の中身とカーソルしか見ないので、これらの編集はバッファの側の部品（`internal/editor` の `insertcomplete.go`）がずらす。
ずらし方は、本体が範囲の色、診断、印をずらすのと同じ仕組みを使う（6.7 の「表示のデータ」、6.1 の「範囲の色のずらし方」）。

- `bufferState.editsSince(v)` で、版 `v` から今までの編集の列を、適用した順に得る。本体はバッファごとに直近の 100 個の変更（`maxHistory`）を覚えていて、それより古い版なら `ok` が偽になる
- 位置は `shiftKept` で編集の列に沿って順にずらし、位置がどれかの編集の範囲の内側（範囲の始まりより後ろで終わりより前）にあったかを一緒に得る。範囲の終わりと同じ位置は後ろへずれるので、カーソルの位置に打ち足した文字は、置き換える範囲の終わりを延ばす（今の REPL の `acceptCompletion` の `end += at - c.baseAt` と同じ結果）
- 拡張機能の `buffer/edit` は元の版が今の版と一致するときだけ当てる（FR-15。`editRequest` の `buffer.ErrVersionMismatch`）が、補完の確定は、打ち足しで版が進むのが常なので、版の一致ではなく、上のずらし方で当てる

確定のときの手順は次のとおりである。

1. 候補の版から今までの編集を `editsSince` で得て、置き換える範囲の始まりと終わりを `shiftKept` でずらす
2. 次の場面では、確定をやめる（何も入れず、一覧を閉じ、メッセージの行に「候補を求めた後に行が変わったので入れなかった」の旨を出す）。確定のキー（`<CR>`、`<C-y>`）は改行を入れずに消費し、記録からも外す（`SubstituteKey(nil, nil)`）

   | 場面 | 例 |
   |---|---|
   | `editsSince` の `ok` が偽（100 個を超える変更があった） | 解決を待つ間にほかの client が大きな貼り付けを続けた |
   | 範囲の始まりか終わりが、編集の範囲の内側にあった（範囲が消されたか書き換えられた） | ほかの client がカーソルの行で `dd` を打った、整形が行を書き換えた |
   | ずらした範囲の行が、確定する client のカーソルの行でない | ほかの client の `dd` でカーソルが別の行へ移った |
   | ずらした範囲がカーソルを含まない | 拡張機能の編集でカーソルが範囲の外へ動いた |
   | ずらした範囲の行の今の中身が、答えを求めた時点の行の中身に、この client がカーソルの位置へ打ち足した文字だけを足したもの（`typedAfter`）でない | client A が `os.pa` まで打って一覧を出している間に、ほかの client が `p` と `a` の間に `QQ` を入れた（範囲は `pQQa` に延び、`<BS>` がほかの client の `QQ` を消す）。拡張機能の編集が同じ行の別の所を書き換えた |

   確定をやめるのは、ずらせない範囲に候補を入れると、関係の無い文字を `<BS>` で消すためである（レビューの困る例 2。`os.pa<Tab><CR>` の解決を待つ間にほかの client が `dd` を打つと、`<BS><BS>path` が別の行の 2 文字を消す）。
   最後の行は、範囲の内側への挿入（空の範囲の編集）が `shiftKept` の「内側」に当たらず、始まりと終わりだけを見ても気づけないために足した（PR #674 の再レビューの推奨 2）。自分の打ち足しは範囲の終わり（カーソル）への挿入なので、この判定に当たらない
3. 追加の編集を、候補の版（解決の答えなら解決の版）から今まで（候補を入れる前）の編集で、`editsSince` と `shiftKept` でずらす。次のどれかなら、追加の編集を 1 つも当てない（候補は入れ、そのことを下の「1 回の確定で出す知らせ」で知らせる）
   - `editsSince` の `ok` が偽
   - 追加の編集の範囲の始まりか終わりが、編集の範囲の内側にあった
   - ずらした追加の編集が、ずらした置き換える範囲か、ほかの追加の編集と重なる
   - バッファの外を指す
   LSP 3.17 は、`additionalTextEdits` が `textEdit` とも互いにも重ならないことを求めているので、重なりは、言語サーバーの誤りか、間の編集が同じ所を変えたときにだけ起きる。一部だけ当てると、`import (` と `"math/rand"` の 2 つの編集の片方だけが入って宣言が壊れうるので、全部か無しかにする
4. 候補を入れる。消す数は、カーソルから、ずらした範囲の始まりまでと終わりまでの符号位置の数である
5. 手順 3 でずらした追加の編集を、候補の挿入の分だけ直にずらす（ずらした置き換える範囲を候補の入れる文字列で置き換える 1 つの編集として `shiftPos` に渡す）。候補の挿入は `<BS>`、`<Del>`、文字のキーを 1 つずつ解釈するので、変更の履歴には 1 文字ごとに 1 つ積まれる。手順 3 を候補を入れる前に済ませ、挿入の分を履歴から引かずに直にずらすことで、入れる文字の数が履歴の上限（`maxHistory` の 100）を食わない（PR #674 の再レビューの推奨 1）
6. 当てるのは、インサートモードを抜けずに、今の入力のアンドゥのグループに編集を足す `command.State` の口（仮に `ApplyInInsert`）である。カーソルと、インサートモードの入力の状態が持つ位置（`command.State` の `insert`）は、今の `applyExternal` の後と同じく `ShiftPositions` でずらす。インサートモードの入力の記録（ドットリピートの対象）には入れない（下の「アンドゥの単位と記録」）

ほかの client の編集が答えを待つ間に入っても、一覧そのものは閉じない。
一覧の中身（打った語と絞り込み）はカーソルの行の中身で決まり、確定のときに上の手順で確かめ直すためである。

**1 回の確定で出す知らせ**（PR #674 の再レビューの推奨 3）

1 回の確定で、メッセージの行に出す知らせは 1 行にまとめる。
重なったときは、利用者が次に手を打つ要るものを先に置き、次の順に「。」でつなぐ。
メッセージの行の幅に入らない後ろの部分は切れるので、先頭に要るものを置く。

| 順 | 知らせ | 利用者がすること |
|---|---|---|
| 1 | 確定をやめた（手順 2） | 候補を入れ直す。このときは候補も追加の編集も入らないので、ほかの知らせは出さない |
| 2 | 追加の編集を当てられなかった（手順 3。拡張機能が候補か解決の答えで `editsDropped` を真にしたとき、解決の答えが検査を通らなかったときも同じ。#679） | import などを手で足す |
| 3 | 解決の期限を過ぎて、解決の答えを待たずに入れた（下の「解決の待ち」） | import などが足りないかを確かめる。2 と重なったときは 2 だけを出す（どちらも import が足りないことを知らせる） |
| 4 | 画面の外に追加の編集を当てた（FR-436） | 何もしなくてよい（気づくための知らせ） |

1〜3 のどれかを含むときは注意の重要度（`warnMessage`）で、4 だけなら情報の重要度（`infoMessage`）で出す。

**画面の外への追加の編集**（FR-436。PR #674 のレビューの裁定要 2 へのオーケストレータの決め）

当てた追加の編集のうち、確定した client の表示領域（その client の窓の、見えている最初の行から最後の行まで）の外に当たったものがあれば、メッセージの行に 1 行で知らせる。
形は「候補の追加の編集: 3 行目に 1 行足した」のようにし、複数なら最初の行と、足し引きした行の数の合計を出す。
表示領域の中だけに当たったときは出さない。
表示領域より上に行が増えたときの表示の位置は、ほかの client と拡張機能の編集で上に行が増えたときの今の扱いのまま（新しく決めない）にする。

**解決の待ち**

解決のできる候補（`resolve` が真）を、解決の答えが届く前に確定したときは、解決を送り（選んでいた間に送っていればその答えを待ち）、答えを 100 ms まで待ってから、上の手順で入れる（FR-425）。
blink.cmp の確定（`completion/accept/init.lua` の `accept`）が、確定のたびに `resolve` を送り、`resolve_timeout_ms`（既定は 100）を過ぎたら候補をそのまま入れるのに合わせた。
本体は、待つ間、その client のキーと貼り付けを列に残す（`keyAllowed`。ファイルの候補を集める間の `completionJob` と、再生中の拡張機能の応答を待つ間と同じ）。
ほかの client のキー、拡張機能のイベント、描画は進むので、その間の編集は上の手順の 1〜3 でずらして確かめる。
答えが届くか期限が過ぎたら、候補を入れてから、列に残したキーを順に処理する。
期限が過ぎたときは、一覧の候補のまま（一覧の候補の `edits` があればそれを当てて）入れ、メッセージの行に「候補の追加の編集を待たずに入れた（import などが足りないことがある）」の旨を出す（PR #674 のレビューの推奨 1）。

待ってから入れる候補の記録と同期は、次のとおりにする（PR #674 の再レビューの必須）。
待った後に候補を入れる時点は、確定のキー（`<CR>`、`<C-y>`）の `Feed` の外である。
`SubstituteKey` は `Feed` が記録したキー（`hookRecorded`）しか置き換えないので、その時点で呼ぶと記録に `<CR>` が残り（`qaimy_fun<Tab><CR><Esc>q` の記録が `imy_fun<CR><Esc>` になり、`@a` が `my_fun` と改行を入れる）、`Feed` の外で解釈したキーの変更（`State` の `res.Changes`）は次の `Feed` の始めに捨てられて、拡張機能へ `buffer/change` が送られない。
そこで次の形にする。

1. 入れる文字列は解決で変わらない。解決で得るのは説明と追加の編集だけで、`resolveSupport.properties` にも `textEdit` と `insertText` を入れていない（上の「LSP の拡張機能の補完とシグネチャの応答」）。言語サーバーが解決の答えで入れる文字列や範囲を変えてきても使わず、一覧のときの文字列と範囲を入れる（記録と食い違わせない）。LSP の拡張機能も、解決の答えの `textEdit` と `insertText` を本体へ送らない
2. 確定のキーの `KeyHook` の中で、待つかどうかに依らず、記録だけを、一覧のときの文字列と範囲から作った列に置き換える（`SubstituteKey(record, nil)`。解釈させるキーは無い）。このとき記録に入るのは、その時点の打ち足しで決まる `<BS>` と `<Del>` の数と、入れる文字列である
3. 待った後に入れるキーは、記録せずに解釈させる `command.State` の口（仮に `InsertKeysUnrecorded`。中身は `SubstituteKey` の解釈の部分と同じで、インサートモードの入力として入るので、ドットリピートの記録には入る）で入れる。入れた後に、今ある `Feed` の外の口と同じく `syncChanges(bs, bs.state.PendingChanges())`（`internal/editor` の `query.go` と `buffers.go` が使う形）で、まだ送っていない変更を拡張機能へ送る。追加の編集（`ApplyInInsert`）の変更も同じ呼び出しで送る
4. 待つ間に届いたこの client のキーは、列に残してあり（`keyAllowed`）、候補を入れた後にふつうの `Feed` で処理するので、記録では置き換えた列の後ろに並ぶ
5. 待った後に手順 2 で確定をやめたときは、手順 2 の記録の置き換えを取り消し、置き換えた列を記録の末尾から取り除く（仮に `command.State.DropRecordedTail`）。待つ間のキーはまだ記録していないので、記録の末尾はちょうど置き換えた列である。その場では何も入れず確定のキーは消費したので、取り除いた後の記録（確定のキーが無い）と、その場の結果が一致する。記録の側を正にして再生だけが候補を入れる形は、記録したときと再生の中身が違うので採らない

待たない候補（解決ができないか、解決の答えが選んでいる間に届いていた候補。gopls と pyright の、追加の編集が一覧で届く候補を含む）は、今までどおり確定のキーの `KeyHook` の中で `SubstituteKey(record, keys)` を呼び、記録と解釈を一度に行う。
`Feed` の中なので、変更は `Feed` の結果として送られる。

場面ごとの記録は次のとおりである（候補 `my_function` を pyright から選ぶ例。`resolve` が真で、選んでいる間に解決の答えが届いていないので待つ）。

| 打つキー | 待ちの間に打ったキー | 記録 | その場の結果と、`@a`、`.` |
|---|---|---|---|
| `qaimy_fun<Tab><CR><Esc>q` | 無い（`<Esc>` は待ちの後に打った） | `imy_fun<BS><BS><BS><BS><BS><BS>my_function<Esc>` | その場、`@a`、`.` のどれも `my_function` を入れる。解決を待つか、待たない候補かに依らず同じ記録になる |
| 同じ | `<Esc>`（`<CR>` のすぐ後に打ち、待ちの間に届いた） | 同じ（`<Esc>` は列に残り、候補を入れた後に処理されて記録の末尾に並ぶ） | 同じ |
| 同じで、`<CR>` の後に `x` を打ってから `<Esc>` | `x` | `imy_fun<BS>…<BS>my_functionx<Esc>` | `my_functionx` を入れる |
| 待つ間にほかの client が同じ行で `dd` を打った | 無い | `imy_fun<Esc>`（置き換えた列を取り除いた） | その場は何も入れず確定をやめた旨を出し、`my_fun` が残る。`@a` も `my_fun` を入れる |

待つ間はこの client のキーを止めるので、待った後に消す `<BS>` と `<Del>` の数は、手順 2 で記録に入れた数と同じになる。ほかの client と拡張機能が範囲を変えたときは、上の確定の手順 2 で確定をやめる（手順 5）。
再生では補完を読まないので、再生は待たず、記録した列をそのまま入れる。
期限の後に届いた解決の答えは捨てる（入れた後に当てると、別のアンドゥの単位になり、利用者が気づかない所を書き換えるため）。
本体は、選んでいる間に解決を済ませる（下の「説明の表示」）ので、多くの確定は待たない。
下の測りで、pyright と vtsls の `completionItem/resolve` は 0〜8 ms で答えた。
PR #674 のレビューでは、vtsls 0.3.0 の自動の import（別のファイルの関数）の追加の編集は一覧の候補に無く、解決の答えにだけ入っていて、小さいプロジェクトで温まった後の解決は 19 ms だった。依存の多いプロジェクトで解決が 100 ms を超えると、import の無いまま入る。

候補の `command`（LSP の `CompletionItem.command`）は実行しない。
本体の拡張機能 API に、確定の後に拡張機能へ知らせる口を足すことになり、コードアクション（`codeAction`。6.3 の 1/2）と同じく `workspace/executeCommand` の取り決めが要るためである。
blink.cmp は、確定で候補を入れた後に `command` を実行する（`sources/lsp/init.lua` の `execute` が `client:exec_cmd` を呼ぶ）。

##### アンドゥの単位と記録

確定した候補の挿入と追加の編集は、そのインサートモードの入力と同じアンドゥのグループに入る（FR-426）。
本体のインサートモードの入力は、入ってから抜けるまで（カーソルキーで区切るまで）が 1 つのグループなので（`command.State.resumeInsert`）、インサートモードを抜けた後の `u` 1 回で、打った文字、入れた候補、追加の編集が一緒に戻る。
blink.cmp は、確定の前にアンドゥの区切りを作る（`completion.accept.create_undo_point` の既定は真。`vim.o.undolevels = vim.o.undolevels`）ので、Neovim では打った文字と入れた候補が別の単位になる。
本体は、補完で入れた文字も打った文字と同じ 1 つの入力として扱う（Vim の `<C-n>` の補完と同じ）ことにした。
2026-12-16 に Vim 9.1 で、`foobar` の行の下で `ofo<C-n><Esc>` と打ち（`foobar` が入る）、`u` 1 回で入れた行がすべて戻ることを確かめた。
アンドゥの区切りを作る設定は作らない。

確定の前にアンドゥの区切りを作るかは、オーナーに聞いている（PR #674 のレビューの裁定要 1）。
答えが出るまでは、上のとおり入力と同じ 1 つの単位にしておく。

マクロとドットリピートの記録は、REPL と同じ形にする（1.4 の「入力の行の補完」の「マクロとドットリピート」）。
補完のキーは記録せず、候補を入れたキー（`<CR>`、`<C-y>`）を入れた文字列のキーの列に置き換えて記録する（`SubstituteKey(record, keys)`）。
キーを `KeyHook` の中で読む（上の「絞り込みとキーの応答」）ので、`Feed` が記録した `<CR>` を、`SubstituteKey` が置き換えられる。
解決を待ってから入れる候補も、記録の置き換えは確定のキーの `KeyHook` の中で行い、待った後の挿入は記録せずに入れる（上の「確定と追加の編集」の「解決の待ち」）。
`SubstituteKey` が解釈させるキーはインサートモードの入力として入るので、ドットリピートの記録（`insert.text`）にも、入れた文字列の `<BS>`、`<Del>`、文字として入る。

記録の `<BS>` と `<Del>` の数え方は、REPL と分ける（`replaceKeys` の引数）。
REPL の入力の行の `KeyHook`（`consoleKey`）は、`<BS>` 1 つで結合文字を前の文字と一緒にした 1 文字を消すので、REPL の記録はその単位で数える。
バッファのインサートモードの `<BS>` は 1 符号位置を消し（`internal/command` の `pos.go` の `prevChar`）、`<Del>` も同じなので、バッファの記録は符号位置で数え、その場で解釈させる列（`keys`）と記録する列（`record`）は同じになる。
REPL の数え方のままにすると、`x é`（`é` は `e` と U+0301）の `é` を `éclair` に置き換えた記録が `<BS>éclair` になり、再生は U+0301 だけを消して `e` を残し、`x eéclair` になる。
バッファの数え方では記録は `<BS><BS>éclair` で、再生しても `x éclair` になり、前の空白は消えない。

次の例は、要件定義 FR-426 に書いた。

| 打つキー | 記録 | 結果 |
|---|---|---|
| 空の行で `qaifo<Tab><CR><Esc>q`（候補 `foobar` を選んで入れる） | マクロ `a` は `ifo<BS><BS>foobar<Esc>`（`<Tab>` は記録から外し、`<CR>` を置き換える） | 別の空の行での `@a` は `foobar` を入れる。問い合わせず、一覧も出さない |
| 上の記録の後に別の行へ移って `.` | ドットリピートの対象は `fo<BS><BS>foobar` の入力 | `foobar` を入れる |

追加の編集は記録しない。
再生では問い合わせず、一覧を出さず、記録した文字列を入れるので、`.` で繰り返しても import 文は足さない。
追加の編集の位置は記録したときの中身を指していて、別の位置の再生で同じ位置に当てると、関係の無い行を書き換えるためである。
blink.cmp も、ドットリピートには主の編集だけを書き、追加の編集を書かない（上のコミットの `lua/blink/cmp/lib/text_edits.lua` の `apply` が `write_to_dot_repeat(text_edit)` を呼ぶ。ソースを読んで確かめた）。

##### 説明の表示

一覧で候補を選んでから `completion.documentationDelayMs`（既定は 200 ms。オーナーの `auto_show_delay_ms`）が経ったら、その候補の説明を、一覧の右に出す（FR-427）。
置き場所は下の「窓の置き場所」で決める。
blink.cmp の説明の窓は、一覧が下にあるときは右、左、下、上の順に置く。
本体は一覧の上下に置かず、シグネチャの窓（一覧と反対の側に置く）と重ならないようにした。
選ぶ候補を変えたら、新しい候補の説明が届くまで前の説明を出したままにし、届いたら替える（blink.cmp の `update_delay_ms` の既定 50 ms に当たる遅れは置かず、届いた時点で替える）。
説明は、選んだ時点で `completion/resolve` を送って求める（候補の `resolve` が偽で、説明も追加の編集も無い候補では送らない）。
同じ候補の答えは一覧を閉じるか答え（`completion/request` の答え）が替わるまで覚え、選び直しても送り直さない。
選ぶ候補を替えたら、答えを待っている前の候補の解決を取り消し（`$/cancel`）、覚えから除く（#687）。
`<Tab>` を押し続けても答えを待つ解決は 1 つまでで、取り消した解決の答えが後から届いても、窓にも確定にも使わない。
取り消した候補を選び直したときは、送り直す。

窓の幅は、ホバーと同じく枠線と余白を含めて 80 列までにし、行は 20 行（blink.cmp の `max_height` の既定）までにする。
本文の整え方は、ホバー（`showPopup`）と同じ関数を使う。
Markdown はコードの囲みの行を除いてコードの外のエスケープと文字参照を解き（`ui.MarkdownText`。規則は [6.7](06-07a-files-display-data.md) の `popup/show` の本文と同じ。#748）、窓の幅で空白の位置で折り返す（`ui.WrapText`）。
LSP の拡張機能は、`documentation`（`MarkupContent` か文字列）をホバーの `contents` と同じ関数（`hoverText`）で本文にする。

ホバーの部品（テキストのバッファの部品のポップアップ。`openTextFloat`）は使わない。
ホバーのポップアップは次のキーで閉じ（`trackKeys`）、1 つの client に 1 つだけ出し、フォーカスのあるポップアップがあれば出さない（1.4）が、説明の窓は、インサートモードで打ち続ける間、一覧と一緒に出たままにするためである。
説明の窓は、一覧と同じく、描画のたびに `internal/editor` が作る描画の入力（`ui.Frame` の新しい項目。仮に `CompletionDoc`）にし、バッファを作らない。
色は、窓の中が `popup`、枠線が `popup.border`（ホバーと同じ）である。

説明を出している間の `<C-f>` と `<C-b>` は、説明を 4 行ずつ送る（blink.cmp の preset の `enter` の `scroll_documentation_down` と `scroll_documentation_up`。上のコミットの `lua/blink/cmp/init.lua` で、どちらも `count` を省くと 4 行である。#687 で、この節の初めの版の「窓の高さの半分ずつ」から改めた）。
説明を出していないときは、今までどおりのキーとして働く（同梱の設定の例の `<C-f>` は右へ、`<C-b>` は左へ）。
一覧を出している間の `<C-@>` は、選んでいる候補の説明を出すか閉じる（preset の `enter` の `<C-space>` の `show_documentation` と `hide_documentation`）。
出すときは遅れを待たない（blink.cmp の `show_documentation` は `show_item` を遅れなしに呼ぶ。上のコミットの `lua/blink/cmp/init.lua`）。
閉じた後も、次に選ぶ候補を替えたら、遅れの後に出す（blink.cmp も、候補を選ぶたびに `auto_show_item` で遅れのタイマーを掛け直す。`lua/blink/cmp/completion/windows/documentation.lua`）。
`completion.documentation` が偽でも、`<C-@>` で出せる。

##### シグネチャの表示

カーソルのある関数の呼び出しのシグネチャを、1 つ出す（FR-428）。
置き場所は下の「窓の置き場所」で決める。
blink.cmp のシグネチャの窓の向きの既定は上、下の順で、一覧は下、上の順なので、ふつうは上下に分かれる。

| 場合 | 動き |
|---|---|
| 出していないときに、利用者のキーで中身が変わり、カーソルの前が語の文字でも空白でもない | `signatureHelp/request` を `character` で送る。言語サーバーへ送るかは拡張機能が `signatureHelpProvider` の `triggerCharacters` で決める（FR-433。gopls と pyright と vtsls の `(` と `,`） |
| インサートモードに入ったときに、カーソルの前が語の文字でも空白でもない（`f(` の後の `<Esc>a`、`ci(`、`foo(a,` の行の `A`） | 上の行と同じく `character` で送る（blink.cmp の既定の `show_on_insert_on_trigger_character`。オーナーの設定も変えていない。#689 のレビューの裁定要 2 へのオーケストレータの決め） |
| 出している間に、中身かカーソルが変わった（別の行へ移ったときを含む） | `retrigger` で送り直す。答えが空なら閉じる（関数の呼び出しの外へ出た）。引数を 1 行に 1 つずつ書く呼び出しで `<CR>` を打っても閉じない（#689 のレビューの裁定要 1 へのオーケストレータの決め） |
| インサートモードを抜けた | 閉じ、待っている問い合わせを取り消す |
| 再生中、`completion.signature` が偽、`completion.enabled` が偽、提供者が無い | 送らない |

blink.cmp も、出していないときは引数の始まりの文字（`show_on_trigger_character`）で出し、出している間はカーソルが動くたびに問い合わせ直す（`signature/trigger.lua` の `on_cursor_moved`）。
blink.cmp は語の文字では出さない（`show_on_keyword` の既定は偽）ので、本体も語の文字では送らない。
問い合わせはキーの処理を止めず、次を送るときに前を取り消す。
下の測りで、pyright の `textDocument/signatureHelp` は 137〜177 ms かかったので、出している間に打ち続けると、答えは打鍵より遅れて届く。
届いた答えは、送った後に中身が変わっていても出す（シグネチャは位置の小さい違いで変わらず、捨てると打ち続ける間に一度も出ないため）。
カーソルの行が替わった後に届いた答えは捨てる（行を移ったときは問い直すので、その答えを待つ）。

窓は 1 行のシグネチャ（長ければ窓の幅で折り返す）で、幅は 100 列、行は 10 行（どちらも blink.cmp の既定）までにする。
いま入力している引数の部分（result の `active`）に `popup.match` を付ける。
シグネチャの説明は出さない（blink.cmp の `show_documentation` の既定は偽で、オーナーも変えていない）。
シグネチャが複数あるときは、有効なものだけを出し、`(2/3)` のように番号と数を右に添える。
説明の窓と同じく、描画の入力（仮に `ui.Frame.Signature`）にし、バッファを作らない。

blink.cmp の preset の `enter` の `<C-k>`（シグネチャを出すか閉じる）は既定にしない。
同梱の設定の例（`config.example.jsonc`）が、インサートモードの `<C-k>` を `insert.delete-to-line-end` に割り当てているためである。
シグネチャは、`<Esc>` でインサートモードを抜けるか、`completion.signature` で切る。

##### 窓の置き場所

一覧、説明の窓、シグネチャの窓の 3 つを、次の規則で置く（PR #674 のレビューの必須 5）。
置く範囲は、確定する client の画面のバッファの表示領域（その client の窓。ステータス行とコマンドラインの行を除く）である。
端末多重化ソフトの分割したペインの client では、そのペインの大きさが画面の大きさなので、ペインの中に収める。
幅を「列が取れる」と言うときも、端末の全体でなく、その client の画面の幅で数える。
どの窓もカーソルの行には重ねない。
カーソルの行を折り返しているときは、カーソルのある見た目の行でなく、その行の見た目の行の全部を「カーソルの行」として避ける（上に置くなら最初の見た目の行の上、下に置くなら最後の見た目の行の下。PR #690 でシグネチャの窓に入れた規則を、#691 で一覧にもそろえた）。
一覧の左の端は、置き換える範囲の始まり（出す候補の範囲の始まりの最小）の文字を描いた画面の列に合わせる。
列は、カーソルの列と同じ数え方で、行の文字と一緒に並べたインレイヒント（inline の仮想テキスト）、隠した範囲、全角文字、タブ文字、横のスクロールの位置を数える。
始まりの文字の前にインレイヒントがあれば、ヒントの後の文字の列にする。折り返した行で、始まりの文字がカーソルと別の見た目の行にあっても、その文字の見た目の行の中の列にする。
始まりがカーソルの位置（まだ何も打っていない）なら、カーソルの列にする。
初めの実装（PR #685）は、カーソルの列から始まりとカーソルの間の文字列の表示幅を引いていたので、間のインレイヒント、隠した範囲、行の中の位置で幅の変わるタブ文字の分だけずれ、折り返した行では始まりが前の見た目の行にあると画面の左の端へ寄った（#691）。
シグネチャの窓の左の端は、下の「シグネチャの表示」のとおりカーソルの列で、カーソルの列はインレイヒントと隠した範囲を数えている（#691 で確かめた）。

| 順 | 窓 | 置き方 |
|---|---|---|
| 1 | 一覧 | カーソルの行の下に、一覧の行の数（候補の数と `completionMenu.height` の小さい方）が入れば下に置く。入らなければ、カーソルの行の上と下の取れる行の多い方に、取れる行の数で置く（Neovim の `pum_compute_vertical_placement` と同じ）。1 行しか取れないのに候補が 2 つ以上なら出さない（今の `placeCompletionIn` と同じ） |
| 2 | シグネチャの窓 | 一覧を出していなければ、カーソルの行の上に置き、上に 1 行も取れなければ下に置く。一覧を出していれば、一覧と反対の側（一覧が下なら上、上なら下）に置く。反対の側に 1 行も取れなければ、一覧を出している間は出さない（一覧を閉じたら、上の規則で出す）。行の数は 10 行と取れる行の数の小さい方で、折り返した行が入らなければ、入る行で切る |
| 3 | 説明の窓 | 一覧と同じ側（カーソルの行を越えない）に、一覧の右に置く。右に 20 列（仮）が取れなければ左に置き、どちらにも取れなければ出さない。縦は、一覧が下なら一覧の上端から下へ、一覧が上なら一覧の下端から上へ伸ばし、行の数は 20 行と、その側の取れる行の数の小さい方にする |

場面ごとの置き場所は次のとおりになる。

| 場面 | 一覧 | シグネチャの窓 | 説明の窓 |
|---|---|---|---|
| カーソルが画面の中ほど | 下 | 上 | 一覧の右（入らなければ左）、下の側 |
| カーソルが画面の最初の行 | 下 | 一覧を出している間は出さない（上に行が無い）。一覧が無ければ下 | 一覧の右か左、下の側 |
| カーソルが画面の最後の行か、下に一覧が入らない（24 行の端末で下から 2 行目の `print(os.` など） | 上 | 下に行があれば下。最後の行なら、一覧を出している間は出さない | 一覧の右か左、上の側 |
| 狭いペイン（例: 40 列） | 今の `placeCompletionIn` の幅の決め方で置く（画面の幅に詰める） | 幅は 100 列と画面の幅の小さい方で、折り返す | 一覧の右にも左にも 20 列が取れなければ出さない |
| 低いペイン（例: 8 行） | 取れる行で置く | 一覧と反対の側に 1 行でも取れれば出す | 一覧の側の取れる行で出す |

全部を置けないときは、一覧、シグネチャの窓、説明の窓の順に残す。
一覧は打つたびの選ぶ操作に要り、シグネチャは打っている引数の手がかりで、説明は `<C-@>` で出し直せるためである。

##### インサートモードの補完の設定

設定の表（7.3）に次の項目を足す（名前は仮。FR-429、FR-434、FR-435）。

| 名前 | 型 | 効く範囲 | 既定 | 内容 |
|---|---|---|---|---|
| `completion.enabled` | 真偽 | バッファごと | `true` | 偽なら、そのバッファでインサートモードの補完、説明、シグネチャを問い合わせず、補完のキーは元のキーとして働く。REPL の補完（FR-297）には効かない（部品の `complete` で拡張機能が決める） |
| `completion.auto` | 真偽 | エディタ全体 | `true` | 偽なら、打つたびには問い合わせず、`<C-@>` でだけ一覧を出す。Neovim の `vim.lsp.completion.enable` の `autotrigger` に当たる |
| `completion.documentation` | 真偽 | エディタ全体 | `true` | 偽なら、説明を自動で出さない（`<C-@>` では出せる） |
| `completion.documentationDelayMs` | 整数（0 から 10000） | エディタ全体 | `200` | 候補を選んでから説明を出すまでのミリ秒 |
| `completion.signature` | 真偽 | エディタ全体 | `true` | 偽なら、シグネチャを出さない |

一覧の行の数の上限は、コマンドラインの補完と同じ `completionMenu.height`（既定は 0 で画面に収まるだけ。同梱の設定の例は 12）を使う。
`completion.enabled` をバッファごとにしたのは、ファイルの種類ごとに切れるようにするためである（本体のファイルの種類ごとの既定 `option.FileTypeDefaults`、設定ファイルの `fileTypeOptions`、`:option.set` で。`:set` の Vim の名前の表には無いので `:set` では切れない。#683 のレビューの必須 1）。

既定は、どれも出す側（オーナーの nvim の値）にした。
本体の設定は、Vim の既定に合わせ、オーナーの値を同梱の設定の例に書くことが多い（FR-197 の `completionMenu.height`、FR-215 の `commandLine.popup`、インレイヒント）。
補完は次の理由で、その形を取らなかった。

- Vim には言語サーバーの補完が無く、打つたびに一覧を出す既定も無いので、合わせる Vim の既定が無い。Neovim 0.12.5 の `vim.lsp.completion` は、`autotrigger` の既定が偽で、有効にしても打つたびには出さない
- 仕組みを共有する REPL の補完（FR-297）は、設定なしで打つたびに出している。2 つの補完の出方をそろえる
- 一覧は候補を選ぶまでバッファを変えず（`preselect` と `auto_insert` を切った形）、一覧を出していないときの補完のキーは元のキーとして働くので、提供者の無いバッファと、一覧を見ずに打つ打ち方の結果は変わらない
- blink.cmp の既定（説明は自動で出さない、シグネチャは出さない）でなくオーナーの値にしたのは、#671 がオーナーの使用感レポートから始まり、REPL の補完もオーナーの blink.cmp の設定に合わせたためである

##### LSP の拡張機能の補完とシグネチャの応答

`cmd/vi-imitation-ext-lsp` に、`completion/request`、`completion/resolve`、`signatureHelp/request` のハンドラーを足す（仮に `completion.go` と `signature.go`）。
宣言ファイルの `provides` に `completion` と `signatureHelp` を足す。
どのハンドラーも、言語サーバーへの問い合わせを、ext/server のメッセージを処理する goroutine の上で待たない（非同期のハンドラー。6 章の冒頭の取り決め）。
補完は、部品のイベント（`ext/server` の `OnView` に届く `view/select` などの知らせ）を使わない。`OnView` は登録を 1 つしか持てず、LSP の拡張機能は #670（PR #672）で参照とシンボルの一覧のために `finder.go` の `onView` を登録した（`extension.go` の `x.srv.OnView(x.onView)`）が、補完の口はそれと別のハンドラー（`Server.Completion` など）なので、振り分けは要らない。

`initialize` の能力（`clientCapabilities`）に次を足す。

| 能力 | 値 | 理由 |
|---|---|---|
| `textDocument.completion.completionItem.snippetSupport` | `false`。設定の `servers` の `snippetSupport` が真の言語サーバーには `true` | オーナーの決め 3。既定で名乗らないのは、gopls、pyright、vtsls の候補を変えないため（FR-496。下の「言語サーバーのスニペット」） |
| `textDocument.completion.completionItem.documentationFormat` | `["markdown", "plaintext"]` | ホバーと同じ |
| `textDocument.completion.completionItem.resolveSupport.properties` | `["documentation", "detail", "additionalTextEdits"]` | 解決で後から得るもの。blink.cmp は加えて `command` と `data` を名乗るが、`command` は実行せず、`data` は一覧の既定（`itemDefaults`）で受ける |
| `textDocument.completion.completionItem.labelDetailsSupport` | `true` | `labelDetails` を候補の補足（`labelDetail`、`description`）にする |
| `textDocument.completion.completionItem.insertReplaceSupport` | `true` | `InsertReplaceEdit` を受け、`insert` の範囲（カーソルの前だけ）を使う。カーソルの後ろの語を消さないため（#683 のレビューの裁定要 2 へのオーケストレータの決め。下の「範囲」の行）。#682 の時点では `false` だった |
| `textDocument.completion.completionItem.insertTextModeSupport.valueSet` | `[1]`（`asIs`） | 改行を含む候補の字下げを変えない |
| `textDocument.completion.completionItem.commitCharactersSupport`、`preselectSupport`、`deprecatedSupport` | `false` | 使わない |
| `textDocument.completion.completionList.itemDefaults` | `["editRange", "insertTextFormat", "data"]` | 一覧の既定を読む |
| `textDocument.completion.contextSupport` | `true` | `triggerKind` と `triggerCharacter` を送る |
| `textDocument.signatureHelp.signatureInformation` | `documentationFormat` は `["markdown", "plaintext"]`、`parameterInformation.labelOffsetSupport` は `true`、`activeParameterSupport` は `true` | 引数の範囲をオフセットで受ける |
| `textDocument.signatureHelp.contextSupport` | `true` | `isRetrigger` を送る |
| 動的な登録（`dynamicRegistration`） | `false` | ほかの能力と同じ |

`completion/request` の答え方は次のとおりである（FR-430、FR-431）。

| 点 | 決めたこと |
|---|---|
| 送るかどうか | 言語サーバーが `completionProvider` を持たなければ `ok` を偽で答える。`trigger.kind` が `character` で、その文字が `completionProvider.triggerCharacters` に無ければ、言語サーバーへ送らずに候補 0 件で答える（`ok` は真）。`incomplete` は `TriggerForIncompleteCompletions`、ほかは `Invoked` か `TriggerCharacter` で送る |
| 版 | 写しの版が params の `version` と違えば、`ext/server` の口がハンドラーを呼ばずに `ok` を偽で答える（#679）。本体は `buffer/change` を問い合わせより先に送るので、ふつうは一致する |
| 取り消し | 本体の `$/cancel` で、言語サーバーへ `$/cancelRequest` を送る。同じバッファの前の問い合わせを待たずに次を送る（DAP の REPL の補完のように 1 つに限らない。言語サーバーは取り消しと並行の問い合わせを扱えるためである） |
| 範囲 | `textEdit`（`TextEdit`）の範囲、無ければ一覧の `itemDefaults.editRange`（`Range` か、`insert` と `replace` の組なら `insert`）、それも無ければカーソルの前の語（文字、数字、`_`。`ext.CompletionWordStart`）の始まりからカーソルまでにする（DAP の REPL の補完の「置き換える範囲」の最後の段と同じ語。blink.cmp の語は `-` も含むが、多くの言語で演算子なので含めない）。`textEdit` が `InsertReplaceEdit` なら、`itemDefaults.editRange` と同じく `insert` を使う。`insert` でない範囲は、カーソルより後ろの部分が語の文字（`ext.IsCompletionWordRune`）だけなら終わりをカーソルに切り詰め、カーソルの後ろの語を置き換えない（#683。gopls は `TextEdit` で語の終わりまでの範囲を返し、`fmt.|Println` の前で `Sp` と打って `Sprint` を入れると `Println` が消えていた。blink.cmp の既定の `completion.keyword.range` の `prefix` に近い形にした。既定の値は、上のコミットの `lua/blink/cmp/config/completion/keyword.lua` の `default = { range = 'prefix' }` を読んで確かめた）。カーソルより後ろの部分が語の文字でない文字（引用符、括弧など）を含むなら、範囲のまま使い、本体がカーソルの後ろを `<Del>` で消す（#683 の再レビューの必須。pyright は辞書のキーの `d["ke|"]` に閉じの引用符まで置き換える `"keyname"` を返し、切り詰めると `d["keyname""]` になっていた）。位置は `fromChar` で UTF-16 などの文字の位置をカーソルの行のバイトに直す（サロゲートペアの間を指す位置は文字の先頭へ、行末より後ろは行末へ寄せる）。始まりか終わりがカーソルの行に無い（行をまたぐか別の行の）範囲と、カーソルを含まない範囲の候補は、捨てて記録に件数を書く |
| 入れる文字列 | `textEdit.newText`、無ければ `insertText`、それも無ければ `label`。空なら候補を捨てる（本体の形で空の文字列を入れる候補は表せないため。#682） |
| スニペット | `insertTextFormat`（無ければ一覧の既定）が 2（`Snippet`）の候補は、`snippetSupport` を真と名乗った言語サーバーなら `snippet` を真にして渡し、名乗っていなければ捨ててログに書く。捨てるのは、偽と名乗っても返す言語サーバーへの備えである（下の測りの 3 つは返さなかった） |
| 名前、補足、種類 | 名前は `label`。`labelDetail` は `labelDetails.detail`（LSP 3.17 の `CompletionItemLabelDetails` の doc は、名前のすぐ後ろに空白なしで目立たなく出すとする）、`description` は `labelDetails.description`（同じ doc は、その後ろに目立たなく出し、完全な名前やファイルのパスに使うとする）。`labelDetails` が無ければ、`detail` の最初の行を 40 文字（仮。符号位置で数え、超えたら 39 文字と `…` にする。表示の幅は本体が一覧を描くときに測る。#682）までに切って `description` にする。どれも改行を空白に替える。種類は `CompletionItemKind` の名前の先頭を小文字にしたもの（`function`、`enumMember` など。`ext.CompletionKinds` の表。#679） |
| 並び | `sortText`（無ければ `label`）の昇順で、同じものは答えの順（LSP 3.17 の `sortText` は、候補をほかの候補と比べるときに使う文字列で、省けば `label` を使う） |
| 答える前の絞り込み | `textEdit` の範囲の始まりからカーソルまでの文字で `ext.MatchCompletion` の照合をし、合わない候補を除く。残りが 1000 個（`ext.MaxCompletionItems`）を超えたら、並べた後の先頭の 1000 個を答え、`incomplete` を真にする |
| 追加の編集 | `additionalTextEdits` を `ext.SortCompletionEdits` で並べ直して（開始の位置の降順、同じ始まりなら終わりの位置の降順。gopls は昇順で返す）`edits` にする。どの位置も問い合わせの版の中身を指したまま（逐次の数え方に直さない）にし、`ext.ValidateCompletionEdits` を通らない（重なる。置き換える範囲が空で同じ位置への挿入を含む場面を含む）ときは、その候補の `edits` を空にし、`editsDropped` を真にして、拡張機能の記録に書く。本体は確定のときに「追加の編集を当てられなかった」を出す |
| 説明 | 一覧には入れない（答えを小さく保つ）。候補が `documentation` か `detail` を持つか、言語サーバーが `resolveProvider` を持てば `resolve` を真にする |
| 範囲の空白 | 置き換える範囲が空白かタブ文字を含む候補は、スニペットの書式のものを除いて捨てる（本体の `Validate` と同じ規則。上の「候補の形と拡張機能 API」） |
| 覚えるもの | 答えごとに、問い合わせの `seq`、答えた言語サーバーのプロセスと、`id`（答えの中の添字）から候補への表を持つ。候補は、一覧の `detail` と `documentation`、追加の編集を持っていたか、言語サーバーが解決を持つときだけ `completionItem/resolve` へ送り返す候補を覚える。送り返す候補は、一覧の候補から `command` と `commitCharacters` だけを除き（`additionalTextEdits`、`documentation`、知らない項目を含め、ほかは残す）、一覧の既定の `data` を補う。除くのは、実物で除いても解決の答えが変わらないことを確かめた項目だけである（2026-12-16 に、pyright 1.1.410 の候補 17 個と vtsls 0.3.0 の候補 62 個で、元の候補と除いた候補を送った答えを比べた。`commitCharacters` は答えが同じ、`command` は送った候補を返すだけの `command` の欄が無くなるだけだった）。`additionalTextEdits` を除くと、pyright 1.1.410 は `label` から自動の import を作り直し、`typing_extensions` の `DefaultDict` に `from typing import DefaultDict` を返した（PR #684 の再レビュー）。`documentation` を除くと、pyright は答えの `documentation` を空にした。vtsls の 1000 個の答え（空の行で手で出した補完）を 8 起点で問い合わせた後の拡張機能の RSS は、起点ごとに 8 回問い合わせて 31〜32 MB、4 回で 25〜26 MB だった（同じ起点に 4 個を超えて問い合わせると、押し出した答えの分を Go のヒープがしばらく持つので、覚えている数が同じ 4 個でも大きく出る。#682）。バッファを閉じたときと同期する client から外したときは、そのバッファの答えを捨て、答えを待つ間に閉じたなら、後から届いた答えを覚えない。答えは、バッファごとに、問い合わせたカーソルの前の語の始まりの位置（起点）で分けて持ち、起点ごとに `seq` の大きい直近の 4 個（仮）を、起点はバッファごとに最後に答えを足した順で直近の 8 個（仮）を持つ（上の「候補の形と拡張機能 API」。PR #674 のレビューの推奨 2）。起点ごとの数を 4 個にしたのは、解決に要るのは利用者がいま見ている一覧の答えで、問い合わせ直しを数回挟んでも 4 個で足りるためである（PR #684 のオーケストレータの決め）。4 個を超えて押し出した答えは、候補ごとに追加の編集を持っていたかだけを控えとして起点ごとに 16 個（仮）まで残し、その候補の解決には、言語サーバーへ送らずに再起動の後と同じ規則で答える（下の段落。控えを残さずに `ok` を偽で答えると、vtsls の候補が import の無いまま知らせなしに入る）。言語サーバーが解決を持たず、押し出した答えなら `ok` を偽で答える（本体は一覧の候補の `edits` のまま入れる）。控えより古い答えの解決は `ok` を偽で答える。バッファごとの直近の 8 個だけにすると、2 つの client が同じバッファで打つときに互いの答えを押し出す（PR #680 のレビュー）。本体が前の答えの候補を出し続けるのは同じ語を打ち続ける間（同じ起点）なので、起点で分ければ、別の所で打つ client の答えに押し出されない（#682） |
| 使わないもの | `command`（上の「確定と追加の編集」）、`commitCharacters`、`preselect`、`deprecated` と `tags` |

`completion/resolve` は、言語サーバーが `resolveProvider` を持てば `completionItem/resolve` を送り、その答えの `detail`、`documentation`、`additionalTextEdits` を使う（FR-432）。
持たなければ、覚えた一覧の候補のものを使う。
`completionItem/resolve` の答えに `detail` か `documentation` が無いときも、その項目は覚えた一覧の候補のものを使う（#682）。
解決のときに、答えた client がもうそのバッファを同期していなければ（ファイルの種類を変えて別の言語サーバーになったなど）、`ok` を偽で答える。
答えた言語サーバーのプロセスが終わったか、再起動して替わったときは、言語サーバーへ送らない（候補の `data` は前のプロセスの状態を指し、vtsls 0.3.0 の新しいプロセスは説明も追加の編集も無い答えを返した。PR #684 のレビュー）。
言語サーバーのプロセスが終わった時点で、そのプロセスの答えの送り返す候補を捨てる。
このときは、一覧の候補が追加の編集を持っていれば `ok` を偽で答え（本体は一覧の候補の `edits` のまま入れる）、持っていなければ一覧の説明と、`edits` を空の配列、`editsDropped` を真で答える（本体が「追加の編集を当てられなかった」を知らせる。vtsls の自動の import は解決の答えにだけあるので、`ok` を偽で答えると、import の無いまま知らせなしに入る）。
ただし、その言語サーバーが一覧の候補に追加の編集を入れたことがあり、解決で一覧に無い追加の編集を足したことが無ければ（pyright）、一覧が追加の編集を持たない候補にも `ok` を偽で答える（pyright は自動の import を一覧に入れ、解決でも同じものしか返さないので、`def` や `print` に知らせを出すと誤りになる。PR #684 の再レビュー）。
どちらを見たかは、client ごとに、これまでの答えから覚える（一度見たら戻さない）。
説明の本文は、`detail` があれば、ファイルの種類の名前（`languageId`）を言語に書いたコードの囲みにして先頭に置き、空行を挟んで `documentation` をつなぐ。
`documentation` が平文なら、全体を平文にする（`detail` を囲まずに先頭の行に置く）。
`documentation` が文字列なら平文として扱う（LSP 3.17 の `CompletionItem.documentation` の文字列は平文で、ホバーの `MarkedString` の文字列（Markdown）と違う。#682）。
`additionalTextEdits` は、解決の params の `version` の位置で、一覧の候補と同じ並べ方で `edits` にする。写しの版が params の `version` と違えば、言語サーバーへ送らずに `ok` を偽で答える（`ext/server` の口が行う。言語サーバーは今の中身で計算するので、版が違うと位置を数え直せないため。PR #674 のレビューの推奨 3）。
本体は、解決の答えの `edits` を、解決を送った版から、確定の時点までの編集でずらす（上の「確定と追加の編集」の「位置のずらし方」）。
言語サーバーが解決の答えで `additionalTextEdits` を返さなければ、`edits` を省き、本体は一覧の候補の `edits` を使う。
空の配列で返せば、`edits` を空の配列（`ext.NoCompletionEdits()`）にし、本体は追加の編集を当てない（#679）。
この 2 つを区別するため、言語サーバーの答えの `additionalTextEdits` は、欄が無いのと `[]` を区別して読む（LSP の側の型もポインタか `json.RawMessage` にする）。
解決の `additionalTextEdits` が `ext.ValidateCompletionEdits` を通らなければ、一覧の候補と同じく `edits` を空の配列にし、`editsDropped` を真にして、拡張機能の記録に書く。

`signatureHelp/request` は、言語サーバーが `signatureHelpProvider` を持たなければ `ok` を偽で答える（FR-433）。
`character` は、その文字が `triggerCharacters` にあるときだけ `TriggerCharacter` で送り、無ければ送らずに無いと答える。
`retrigger` は、`isRetrigger` を真にして、文字が `triggerCharacters` か `retriggerCharacters` にあれば `TriggerCharacter`、無ければ `ContentChange` で送る。
`activeSignatureHelp`（前の答え）は送らない。
答えの `activeSignature`（無いか範囲の外なら 0）のシグネチャの `label` を返し、引数は、シグネチャの `activeParameter`、無ければ答えの `activeParameter` の番号の引数の `label` で範囲を決める。
どちらも無いか、番号が引数の数の外なら、範囲を付けない（#682）。
LSP 3.17 はどちらも 0 番とみなすとするが、Neovim 0.12.5（`runtime/lua/vim/lsp/util.lua` の `convert_signature_help_to_markdown_lines`）は付けない側を採る。
pyright 1.1.410 は、引数を 1 つも打っていない `print(` に `activeParameter` を 5（引数は 5 つ）で答えた（2026-12-16 に確かめた）。
答えが `ext.SignatureHelpResult.Validate` を通らなければ、`ok` を偽で答えて記録に書く。
引数の `label` が文字列なら、シグネチャの `label` の中で最初に現れる位置、`[start, end]` なら言語サーバーと決めた位置の数え方（ふつうは UTF-16）のオフセットとしてバイトに直す。
シグネチャの `label` の改行は空白に替える。

##### 言語サーバーの補完の応答の実測

2026-12-16 に、上の能力（補完とシグネチャの分）を名乗る小さいクライアント（Python。リポジトリには置いていない）で、3 つの言語サーバーに問い合わせた。
1 回目と、同じ中身への 2〜4 回目の時間を分けて書く。
答えの大きさは、JSON-RPC の本文のバイト数である。

| 言語サーバー | 場面 | 候補の数 | `isIncomplete` | 答えの大きさ | 時間（1 回目 / 2〜4 回目） |
|---|---|---|---|---|---|
| gopls v0.25.0 | 文の頭の `s` | 10 | true | 4,348 バイト | 15 ms / 1 ms |
| gopls v0.25.0 | 文の頭の `f` | 11 | true | 3,886 バイト | 103 ms / 13〜101 ms |
| gopls v0.25.0 | `fmt.` の後 | 29 | true | 16,895 バイト | 2 ms / 1 ms |
| gopls v0.25.0 | 文の頭の `strin`（import していない `strings` を含む） | 8 | true | 4,355 バイト | 87 ms / 9〜13 ms |
| pyright 1.1.410 | 関数の中の `o` | 145 | true | 51,493 バイト | 16 ms / 2〜3 ms |
| pyright 1.1.410 | 関数の中の `s` | 250 | true | 139,190 バイト | 16 ms / 3〜5 ms |
| pyright 1.1.410 | `os.` の後 | 423 | true | 100,926 バイト | 7 ms / 1〜2 ms |
| pyright 1.1.410 | 関数の中の空の位置（手で出す） | 200 | true | 41,178 バイト | 2 ms / 1〜2 ms |
| vtsls 0.3.0（同梱の TypeScript 5.9.3） | 文の頭の `s` | 1001 | false | 409,483 バイト | 56 ms / 12〜26 ms |
| vtsls 0.3.0 | 文の頭の `a` | 1001 | false | 409,484 バイト | 19 ms / 13〜21 ms |
| vtsls 0.3.0 | `document.` の後 | 267 | false | 125,652 バイト | 11 ms / 3〜4 ms |

このほかに分かったことは次のとおりである。

- gopls はどの場面でも `isIncomplete` を true で答えたので、打つたびに問い合わせ直す（FR-422）。vtsls は false で、打った語で絞り込まずに返した（`s` への答えの先頭は `value`）ので、本体の絞り込みが要る
- 追加の編集は、gopls（import していないパッケージの候補。`strin` の 8 個のうち 4 個）と pyright（自動の import の候補。`s` の 250 個のうち 104 個）が、一覧の候補に直に入れて返した。vtsls の自動の import の候補は、この場面では出なかった。PR #674 のレビューが同じ日に確かめたところ、vtsls 0.3.0 の自動の import（別のファイルの `export function` を補う）の追加の編集は、一覧の候補には無く、`completionItem/resolve` の答えにだけ入っていた（小さいプロジェクトで、開いて最初の補完が 418 ms、温まった後の解決が 19 ms）。このため vtsls では、解決の待ち（FR-425）が import を入れるかを決める
- `snippetSupport` を偽と名乗ると、3 つともスニペットの書式の候補を返さなかった
- `resolveProvider` は、pyright と vtsls が true、gopls は持たない。`completionItem/resolve` は、pyright で 0〜6 ms、vtsls で 2〜8 ms だった。pyright の `os.` の候補と vtsls の `document.` の候補は、一覧では説明を持たず、解決で説明が届いた
- pyright の `os.` の候補と、手で出した空の位置の候補は、`textEdit` を持たなかった。置き換える範囲は、カーソルの前の語から決める（FR-431 の最後の段）
- vtsls の候補は、どれも `command` に `_vtsls.completionCacheCommand` を持つ。vtsls 0.3.0 のソース（`@vtsls/language-service` の `CompletionCache`）では、このコマンドは、候補が別のコマンドを持つときにそれを実行するための包みである。本体はこれを実行しない（上の「確定と追加の編集」）。実行しないことで失われる編集があるかは確かめていない
- `triggerCharacters` は、gopls が `.`、pyright が `.`、`[`、`"`、`'`、vtsls が `.`、`"`、`'`、`` ` ``、`/`、`@`、`<`、`#`、空白、`*` だった。本体は空白の後に問い合わせない（blink.cmp も空白を `show_on_blocked_trigger_characters` で除く）ので、vtsls の空白は使わない
- シグネチャの `triggerCharacters` は、gopls が `(`、`,`（`retriggerCharacters` は `)`）、pyright が `(`、`,`、`)`、vtsls が `(`、`,`、`<`（`retriggerCharacters` は `)`）だった。`textDocument/signatureHelp` は、gopls が 1 ms、pyright が 137〜177 ms、vtsls が 8 ms だった
- 3 つとも `positionEncoding` を答えなかった（`utf-8` を選ばず、UTF-16 で数える）。位置の変換は今の `fromLSP` で足りる

pyright は、`workspace/configuration` の `python.pythonPath` に Python 3.14 の仮想環境を答えて測った。
件数は、言語サーバーの版、プロジェクトの依存、`settings` で変わる。

##### 補完の知らせと場面ごとの扱い

本体の側（`internal/editor` の `insertcomplete.go`）は #683 で作った。
説明の窓（FR-427、FR-434）は #687 で作った（下の「説明の窓を出す時点、大きさ、スクロール」）。シグネチャの窓（FR-428、FR-435）は #689 で作った（下の「シグネチャの窓の大きさ、位置、問い合わせ直し」）。
上の節に無い点と、上の節から変えた点を次に書く。

| 点 | 決めたこと |
|---|---|
| 解決が `ok` を偽で答えた、または送れなかった | 一覧の候補の `edits` は当て、「追加の編集を当てられなかった」（知らせの順 2）を出す。vtsls の自動の import は解決の答えにだけあり、拡張機能が覚えていない `seq` や言語サーバーの停止で `ok` が偽になると import の無いまま入るためである（PR #684 のレビューの申し送り） |
| 知らせの履歴 | 1 回の確定の知らせは、メッセージの行に出すほか、`:messages` の履歴にも残す。解決を待つ間に打った `<Esc>` が、入れた直後にメッセージの行を消すためである |
| `completion.auto` が偽 | 打つたびには問い合わせないが、`<C-@>` で始めた補完の続き（一覧を出しているか、答えを待っている間）は、打つたびの絞り込みと「候補は途中まで」の問い直しを続ける |
| 「候補はすべて」で 0 個の答え | 打ち足しても問い合わせ直す（`internal/complete` の `AfterKey`）。0 個の答えは一覧を出さず絞り込むものが無いので、言語サーバーが読み込みの途中で返した空の答えで補完が止まったままにならないようにする（PR #681 のレビューの推奨 4） |
| カーソルの行を追う | 補完が見ている行は、覚えた版から今までの編集で行の番号をずらして追う。拡張機能の `buffer/edit` で上に行が増えても一覧を閉じない。カーソルが別の行へ移ったら一覧を閉じ、その行の中身を最後に見た中身として覚える（PR #681 のレビューの推奨 3） |
| 改行を含む貼り付け | カーソルが別の行へ移るので、上の「カーソルの行を追う」のとおり、その行を最後に見た中身として覚え、次に打つまで問い合わせない（1 行の中への貼り付けは打ったのと同じく問い合わせる）。#683 のレビューの推奨 2 で、この動きのままにすると決めた |
| 一覧を出している間の `<C-@>` | #683 の時点では、説明の窓が無いので、補完の操作として消費するだけにした。#687 で、説明の窓を出すか閉じるキーにした |
| ほかの client の編集 | 本体のバッファはどれか 1 つの client のタブなので（4.4）、答えを待つ間に同じバッファを書き換えるのは、拡張機能の `buffer/edit`（整形を含む）である。確定の手順 1〜3 は編集の出どころを区別しないので、テストは `buffer/edit` で上に 1 行足す場面と、範囲の内側へ挿入する場面を確かめた |
| 解決を待つ間の `<C-c>` | 特に扱わない。待つのは 100 ms までで、`<C-c>` は待ちの後に、ほかのキーと同じくインサートモードの `<Esc>` として働く |
| 回数付きの `3i` | 補完を受ける。`<Esc>` で繰り返すのは入力の記録（候補を入れたキーの列を含む）で、追加の編集は 1 回だけ当てる（ドットリピートと同じく、追加の編集は記録しない） |
| ビジュアルモードの `I` と `A` | 行ごとの同時の入力（FR-421）なので受けない。本体には矩形選択（`<C-v>`）が無い |
| 置換モード（`R`）、インサートモードの `<C-o>` | 本体に無い。`<C-o>` はノーマルモードのジャンプリストのキーで、インサートモードでは割り当てが無い |
| 一覧の名前の後ろの補足と補足の欄の色 | 色の名前 `popup.detail`（既定は 7 番の文字の色を `popup` に重ねる）。選んでいる項目の補足は `popup.selected` のまま描く |

##### 説明の窓を出す時点、大きさ、スクロール

説明の窓（FR-427、FR-434）は、`internal/editor` の `insertdoc.go`（状態とキー）と、`internal/ui` の `insertdoc.go`（置き場所と描き方）にある（#687）。
上の「説明の表示」と「窓の置き場所」に無い点と、変えた点を次に書く。

| 点 | 決めたこと |
|---|---|
| 解決を送る時点 | 上の「説明の表示」のとおり、選んだ時点で送る。#687 の issue は「選んでから設定の時間が過ぎたら解決する」と書いたが、遅れの後に送ると、遅れの間に確定したときに解決の待ち（FR-425）が毎回 100 ms までかかるので、#683 の送り方を保った。代わりに、選ぶ候補を替えたら答えを待っている前の解決を取り消す（上の「説明の表示」） |
| 窓の大きさの数え方 | 列は枠線と左右の余白を含めて 80 列まで（ホバーと同じ）、行は本文で 20 行まで（枠線を含めない）。右か左に置くのに要る 20 列も、枠線と余白を含めて数える。blink.cmp の `max_width` と `max_height` は、どちらも枠を除いた Neovim の窓の大きさに効く（上のコミットの `lua/blink/cmp/lib/window/init.lua` の `update_size`）。列だけをホバーに合わせて枠を含めて数えたので、blink.cmp より 2〜4 列狭い |
| 枠線 | ホバーと同じく、記号 `popup.border`（`SymbolPopupBorder`）があれば描く。同梱の既定は空なので、枠線なしで左右に 1 列の余白を置く（blink.cmp の説明の窓の既定の枠も `padded` で、線を描かない） |
| 窓の幅 | 窓に取れる幅で折り返した後の、最も長い行に合わせて縮める |
| 一覧の側の数え方 | 一覧がカーソルの上か下かと、その側で一覧の端から取れる行の数は、`internal/ui` の `menuSide` で数える。シグネチャの窓（一覧と反対の側に置く）も同じ関数を使える形にした |
| 収まらない説明 | 右の余白の列にスクロールバー（`popup.scrollbar` と `popup.thumb`。一覧と同じ色）を描く。ホバーの「（残り N 行）」の行は置かない（本文の行を 1 行減らさないため） |
| 送った位置 | 本文が替わったら最初の行に戻す。「候補は途中まで」で問い直した答えの同じ候補のように、本文が同じなら位置を保つ |
| 説明の無い候補を選んだ後 | 窓を閉じた扱いにする（#687 のレビューの裁定要へのオーケストレータの決め）。次に説明のある候補を選んだら、窓を出していないときと同じく `completion.documentationDelayMs` の後に出し、`completion.documentation` が偽なら自動では出さない。`<C-@>` で出していた窓も、説明の無い候補で閉じたら自動の設定に戻る。blink.cmp も、説明も `detail` も無い候補で窓を閉じ（`show_item` の `docs.close()`）、次に選んだ候補では窓が開いていないので `auto_show` の遅れのタイマーを掛ける（`auto_show_item`。上のコミットの `lua/blink/cmp/completion/windows/documentation.lua` を読んで確かめた）。説明のある候補を選び替えている間は、`<C-@>` で出した窓を出し続ける |
| `<C-@>` で出し直した窓 | 説明の先頭から出す（送った位置を覚えない） |
| 選び替えの判定 | 選んだ候補が替わったかは、選んだ候補を保つ「同じ候補」の判定（名前、補足、入れる文字列）で見る。gopls のように打つたびに問い直して答えが替わっても、同じ候補を選んだままなら選び替えとして扱わず、`<C-@>` で閉じた窓を遅れの後に出し直さない |
| 送るキーを扱う条件 | 窓を直前の描画で置けたとき（`ui.Renderer.CompletionDocView`）だけ扱う。狭いペインで置けなかったときは、`<C-f>` と `<C-b>` を元のキーとして働かせる |
| 説明の本文の形式 | 解決の答えの `format` が `markdown` なら `ui.MarkdownText` で整える（囲みの行を除き、コードの外のエスケープと文字参照を解く）。空と `plaintext` はそのまま出す |
| 窓を出すまでの遅れのタイマー | client ごとに持ち、タイマーの知らせは世代で突き合わせて古いものを捨てる（カーソルが止まった契機の `cursorhold.go` と同じ形）。ほかの client がキーを打っている間に過ぎても、選んだ client の窓に出す |
| マクロとドットリピート | `<C-@>` と、窓を送った `<C-f>` と `<C-b>` は記録しない（`SubstituteKey(nil, nil)`）。窓を出していないときの `<C-f>` と `<C-b>` は元のキーとして記録する |

##### シグネチャの窓の大きさ、位置、問い合わせ直し

シグネチャの窓（FR-428、FR-435）は、`internal/editor` の `insertsig.go`（状態と問い合わせ）と、`internal/ui` の `insertsig.go`（置き場所と描き方）にある（#689）。
上の「シグネチャの表示」と「窓の置き場所」に無い点と、変えた点を次に書く。
blink.cmp の振る舞いは、上のコミットの `lua/blink/cmp/signature/init.lua`、`trigger.lua`、`window.lua` と `lua/blink/cmp/config/signature.lua` を読んで確かめた。

| 点 | 決めたこと |
|---|---|
| 状態の持ち方 | client ごとに持つ（`viewFields.isig`）。補完の状態（`icomp`）とは別にする。シグネチャの提供者は補完の提供者と別でありうる（`provides` に `signatureHelp` だけを名乗る拡張機能）ためである。問い合わせを受けない場面（インサートモードの外、再生中など。補完の `insertCompleteActive` から提供者の判定を除いた `insertQueryTarget` と、`completion.signature`、シグネチャの提供者）になったら、窓を閉じて状態を捨てる。インサートモードに入ったキーの後は、そのときの中身を最後に見た中身として覚え、カーソルの前が語の文字でも空白でもなければ `character` で問い合わせる。再生中は問い合わせを受けない場面なので、再生の中でインサートモードに入っても問い合わせない。別のバッファへ移ったキーの後は問い合わせない |
| 別の行へ移った | 窓を出しているか答えを待っていれば、閉じずに `retrigger` で問い直す（打ち足した文字は添えない）。#689 の受入条件は「別の行へ移ったら閉じる」だったが、PR #690 のレビューの裁定要 1 へのオーケストレータの決めで、blink.cmp に合わせた（blink.cmp は `CursorMovedI` で問い直し、答えが空なら閉じる。`signature/trigger.lua` の `on_cursor_moved` と `signature/init.lua`）。窓を出しておらず答えも待っていなければ、移った先の行を最後に見た中身として覚えるだけで問い合わせない。行は補完と同じく、覚えた版から今までの編集でずらして追う（`shiftLine`）ので、拡張機能の編集で上に行が増えても別の行へ移ったと数えない。フォーカスを失ったときの扱いは変えていない（シグネチャのために足したものは無い） |
| 答えを待つ間の打鍵 | 窓を出す前の問い合わせ（`(` や `.` の後の `character`）の答えを待っている間に中身かカーソルが変わったら、窓を出している間と同じく `retrigger` で問い合わせ直す（前を取り消す）。上の表のままだと、`print("` と速く打ったときに `"` の `character` が `(` の問い合わせを取り消し、`"` は言語サーバーの `triggerCharacters` に無いので拡張機能が無いと答え、窓が出ない。待っている問い合わせの契機の文字のまま問い直す形も試したが、gopls で `fmt.Printf(` と速く打つと `.` の契機のまま `(` の位置を問い合わせ、拡張機能が `.` を `triggerCharacters` に無いとして無いと答え、窓が出なかった（2026-12-16 に実物で確かめた）。blink.cmp も、契機の文字で作った `context` を答えの前から持ち、`CursorMoved` で問い合わせ直す（`trigger.lua` の `on_cursor_moved`）。このため、語の文字でない文字（`.`、`=` など）の後、その答えが届くまでに続けて打った分は、打つたびに `retrigger` を（前を取り消して）送り、拡張機能は言語サーバーへ送る |
| `ok` が偽の答え | 送った後にバッファの版が進んでいれば、窓を閉じずに同じ契機で問い合わせ直す。本体は問い合わせを別の goroutine から送る（`exthost.Host.Send`）ので、続けて打った文字の `buffer/change` が問い合わせより先に拡張機能へ届きうる。そのとき `ext/server` の口は写しの版の違いで `ok` を偽で答え、言語サーバーがシグネチャを持たないときの `ok` の偽と見分けられない。版が進んでいなければ、上の表のとおり閉じる |
| 窓の大きさの数え方 | 列は枠線と左右の余白を含めて 100 列まで（説明の窓と同じ数え方。blink.cmp の `max_width` は枠を除いた大きさに効く）、行は本文で 10 行まで |
| 折り返したカーソルの行 | カーソルの行を折り返しているときは、カーソルのある見た目の行でなく、その行の見た目の行の全部を避ける（上なら最初の見た目の行の上、下なら最後の見た目の行の下）。打っている呼び出しの前の部分を隠さないためである。blink.cmp の窓は `relative = 'cursor'` で、カーソルのある見た目の行のすぐ上に置く |
| 横の置き場所 | 窓の左の端（余白の列）をカーソルの列に合わせ、画面の右の端を越えるなら左へずらす（blink.cmp の窓は `relative = 'cursor'` の `col = 0`） |
| 入らない行 | 折り返した行が窓の行に入らなければ、入る行で切る。ただし、いまの引数の始まりの行が入らないときは、その行を窓の最初の行にして出す（低いペインで、長いシグネチャの後ろの引数の強調が見えなくならないため） |
| 複数のシグネチャの番号 | `label` の後ろに空白を 1 つ置いて `(2/3)` を足し、まとめて折り返す |
| 窓を描く場面 | 補完の一覧と同じく、フォーカスのあるポップアップか一覧を出していれば描かず、フォーカスの無いポップアップ（ホバーなど）の上には重ねる |
| 描く順 | 一覧、説明の窓、シグネチャの窓の順に描く。シグネチャの窓は、一覧と説明の窓の反対の側に置くので重ならない |
| マクロとドットリピート | 窓はキーを読まないので、記録に影響しない。再生中は問い合わせず、再生で中身が変わっても、再生の後のキーまで問い合わせない |
| blink.cmp と違う所 | blink.cmp の `show_on_accept_on_trigger_character`（候補を確定した後に、カーソルの前が契機の文字なら出す）は作らない。本体は、確定で入れた文字列の後の中身を、ほかのキーと同じく「中身が変わり、カーソルの前が語の文字でも空白でもない」で判定する。`show_on_insert_on_trigger_character` は、上の「状態の持ち方」のとおり作った（契機の文字かは拡張機能が `triggerCharacters` で決める）。本体は括弧を自動で足さない（上の「blink.cmp との違い」の `auto_brackets`）ので、確定の後に `(` が来るのは、候補の入れる文字列が `(` で終わるときだけである |

##### blink.cmp との違い

| 点 | blink.cmp（上のコミットの既定とオーナーの値） | 本体 | 理由 |
|---|---|---|---|
| 候補の出どころ | `lsp`、`path`、`snippets`、`buffer`、`lazydev` | 提供者（言語サーバー）と、設定に書いたスニペット | オーナーの決め 1。スニペットは、2026-12-24 のオーナーの決め（#820）で足した |
| 言語サーバーのスニペット | 名乗って展開する | 既定は名乗らない。設定で言語サーバーごとに名乗る | オーナーの決め 3 と FR-496（#821） |
| 照合と並び | 打ち間違いを許す照合と、点数、使った頻度、近くの語による並べ替え | 最初の文字が同じで残りが順に現れる照合と、前方一致を先にした拡張機能の並び | 上の「絞り込みとキーの応答」 |
| 一覧に持つ候補 | 答えの全部（一覧に出すのは 200 個） | 1000 個まで（超えたら途中までとして問い直す） | 同上 |
| 確定のアンドゥ | 確定の前に区切る | 入力と同じ 1 つの単位（オーナーの裁定待ち） | #671 の issue が、追加の編集を確定と一緒に 1 回で戻すことを求めている。区切るかはオーナーに聞いている。上の「アンドゥの単位と記録」 |
| 候補の `command` | 実行する | 実行しない | 上の「確定と追加の編集」 |
| 括弧の自動の追加（`completion.accept.auto_brackets`） | 既定で足す | 足さない | 言語サーバーの答えに無い文字を入れない。オーナーの決め 1（候補の出どころは言語サーバーと設定のスニペット）に合わせた |
| `<C-k>` | シグネチャを出すか閉じる | 割り当てない | 上の「シグネチャの表示」 |
| 確定の後のシグネチャ | カーソルの前が契機の文字なら出す（`show_on_accept_on_trigger_character`。既定は真） | ほかのキーと同じく判定する | 上の「シグネチャの窓の大きさ、位置、問い合わせ直し」 |
| 説明を替える遅れ | 50 ms | 置かない | 届いた時点で替える |
| 説明の窓の向き | 一覧が下なら右、左、下、上の順 | 右、左だけ | シグネチャの窓と重ねない（上の「説明の表示」） |
| 一覧の補足（`labelDetails.description`） | 名前の右に出す（`completion.menu.draw.columns` の `label_description`） | 名前の右の補足の欄に出す（同じ） | 上の「絞り込みとキーの応答」 |
| 解決の期限を過ぎたとき | 候補をそのまま入れる（知らせは確かめていない） | 候補をそのまま入れ、メッセージの行に出す | 上の「確定と追加の編集」の「解決の待ち」 |
| 画面の外への追加の編集 | 知らせない | 表示領域の外に当たったら 1 行で知らせる | FR-436 |

#### スニペット

#820 で、設定に書いた JSON ファイルのスニペットを、インサートモードの補完の候補に加え、確定した後に入力位置（`$1` など）を `<Tab>` で移れるようにした（FR-492〜FR-495）。
2026-12-24 のオーナーの決め（要件定義 4.17）で、#671 の「候補の出どころは言語サーバーだけ」と「スニペットは作らない」を変えたものである。

##### スニペットの処理の分担

本文の書式の解釈と入力位置の移動を、JSON ファイルの読み込みから分けた。
言語サーバーの返すスニペットの候補（#821）は、JSON ファイルを通らずに、同じ展開と移動を使う。

| 部品 | 置き場所 | 内容 |
|---|---|---|
| 本文の書式 | 新しいパッケージ `internal/snippet`（土台の層。2 章） | 本文の文字列を読み（`snippet.Parse`。言語サーバーの候補の本文は `snippet.ParseServer`）、字下げに合わせて、入れるテキストと、移る順に並べた入力位置にする（`Snippet.Expand`）。バッファもファイルも知らない |
| JSON ファイルの読み込み | `internal/config` の `snippet.go` | 設定の `snippets` を読み（起動のとき）、ファイルを読む（`LoadSnippets`。最初の画面の後）。設定ファイルと同じ JSONC の読み方で、誤りに行と列を付ける |
| 候補を 1 つの一覧にする | `internal/complete` | `Options.Local` に、問い合わせずに決まる候補を返す関数を渡すと、一覧を絞り込み直すたびに呼び、答えの候補の後ろに続ける。`Options.Local` を渡さない REPL の補完は変わらない |
| 候補の照合 | `internal/editor` の `snippet.go` | ファイルの種類ごとの表（`snippetTable`）から、カーソルの前の文字に合うものを選ぶ |
| 挿入、選んだ状態、移動 | `internal/editor` の `snippetsession.go` | 設定のスニペットは `insertSnippet(bs, 本文, 始まり, 終わり)` で入れる。言語サーバーの候補は、解決の待ちと追加の編集を挟むので、同じ部品（`planSnippet` と `startSnippet`）を `insertCandidate` から使う（下の「言語サーバーのスニペット」） |
| 入力の続きとしての挿入と移動 | `internal/command` の `snippet.go` | `State.SubstituteSnippet`。アンドゥの単位、ドットリピートの記録、マクロの記録を受け持つ |

##### スニペットのファイルの読み込み

ファイルは、最初の画面を描いた後に、別の goroutine で読む（`Editor.loadSnippets`）。
読み終わったら、表をイベントループに渡す。
読み終わるまでに打った文字には、スニペットの候補が出ない。
起動の時間（NFR-05）に数えるのは最初の画面までなので、ファイルの大きさは起動の時間に効かない。
設定ファイルに書いた順、ファイルに書いた順を、候補の並びの順にする。
設定を変えたとき、または JSON ファイルを書き換えたときは、ほかの設定と同じく、起動し直すと効く。

| 誤り | 扱い |
|---|---|
| ファイルを読めない、JSONC として読めない | 設定の誤りとして知らせる（メッセージの行に最初の 1 件と件数、`:messages` に全件）。ほかのファイルは使う |
| 普通のファイルでない（名前付きパイプ、デバイス、ディレクトリ） | 開かずに、同じく知らせる。symlink は、たどった先が普通のファイルなら読む。名前付きパイプは、書き手が来るまで読み終わらない |
| 1 MiB を超える、入れ子が 100 段を超える（どちらも仮） | 超えた位置を付けて、同じく知らせる。JSONC の読み方（hujson）は入れ子の分だけ再帰し、`[` を数百万個重ねたファイルで server が異常終了するので、渡す前に数える。friendly-snippets の最も大きいファイルは約 270 KB で、スニペットの形は 3 段である |
| 本文が無い、空、書式が正しくない（閉じていない `${` など）、`prefix` が文字列でないなど | 同じく知らせ、そのスニペットだけを除く |
| 本文を展開すると大きすぎる（1 MiB か、たどる文字列と入力位置が 65,536 個を超える。仮） | 同じく知らせ、そのスニペットだけを除く。同じ番号の入力位置は既定の文字列を写すので、短い本文（`${1:$2$2}${2:$3$3}…`）でも、仕事の量が 1 段ごとに 2 倍になる |
| 変数（`$TM_FILENAME` など）か変換（`${1/…/…/}`）を使う | ログにだけ書いて除く。VS Code では正しいスニペットで、利用者の書き損じではないため |
| `prefix` が無い | ログにだけ書いて除く。VS Code では、一覧からだけ選ぶスニペットとして正しい |

##### 候補の照合と置き換える範囲

名前（`prefix` の 1 つ）ごとに、合う文字の始まりを次の順で探し、最初に合ったものを使う（`snippetTable.match`）。
照合の規則は、ほかの候補と同じ `ext.MatchCompletion` である。

1. 本文が `<` で始まるスニペットは、カーソルの前の最後の `<` から合わせる。置き換える範囲は `<` を含む
2. 空白を挟まずに続く文字の中の、語の途中でない位置を、前から順に試す。`div.`、`!` のような名前に合わせるためである

言語サーバーの候補の範囲の始まり（カーソルの前の語）と違い、名前ごとに始まりが変わる。

| 打った文字 | 出すもの | 理由 |
|---|---|---|
| `<b`（Markdown） | 本文が `<` で始まるものだけ。`**…**` の `b` は出さない | 確定すると `<**…**` になり、`<` が残る |
| `</div` | 出さない | 終了タグを打っているところで、確定すると `</<div>` になる |
| `これはdetails` | 出さない | 補完の語（`ext.IsCompletionWordRune`）は日本語の文字を含むので、全体で 1 語になる |
| `これは<details` | `details` | `<` から合わせる |

`requireAngleBracket` を書いた項目では、本文が `<` で始まらないスニペットを表に入れない。
friendly-snippets の `html.json` には、タグでない属性のスニペット（`class` の本文は `class="$1"`）があり、`<` から打つことが無いので、Markdown の文章の `class` という語に出てしまうためである。

1 打鍵の照合は、カーソルの前の、名前の最大の長さまでの文字だけを見る。
行の長さに依らず、名前の数に比例する。
2026-12-24 に `BenchmarkSnippetMatch` で、1400 個の名前と、始まりの候補が十数か所ある行で、1 回約 0.32 ms だった（AMD Ryzen 9 8945HX）。
friendly-snippets の `html.json` と `markdown.json` を合わせた名前は、この 7 分の 1 ほどである。

一覧の並びは、前方一致を先にする規則（FR-422）を合わせた並びに当て、それぞれの中では提供者の候補を先にする。
提供者の答えを待つ間も、スニペットの候補は出す。
提供者が失敗を答えたら、提供者の候補だけを捨てる（`complete.State.DropAnswer`）。

##### スニペットの挿入と記録

候補の挿入（上の「確定と追加の編集」）と同じく、`<BS>` で消して文字を打つ形にするが、キーではなく、入力の記録（`editcmd.InsertInput`）の列で直に行う。
次の 3 つが、キーでは満たせないためである。

- 改行とタブ文字を `<CR>` と `<Tab>` として記録すると、マクロの再生で自動インデント（`indent.auto`）が重なり、字下げの設定で幅が変わる
- 入力位置へカーソルキーで移ると、入力がそこで区切られ（`breakInsert`）、アンドゥの単位が分かれ、ドットリピートは最後の部分だけを繰り返す
- 1 文字ごとに 1 つの変更になり、本文が長いと、変更の履歴の上限（`maxHistory`）を超えて、診断と色の位置をずらせなくなる

入力の記録に、行をまたいで 1 文字動く 2 つの操作（`InsertBack`、`InsertForward`）を足した。
入力を区切らないので、打った文字、本文、移動、既定の文字列の削除が、1 つのアンドゥの単位と 1 つのドットリピートの記録に入る。
Vim の `<C-g>U` の後のカーソルキーが、入力を区切らずに動き、ドットリピートにも入るのに当たる。

マクロには、次のキーの列を記録する（4.5 の「マクロの特殊キー」）。
端末からは届かないキーで、利用者のキーマップと字下げの設定に依らず、いつも同じに働く（`editcmd.ModVerbatim`）。

| キー | 働き |
|---|---|
| `<V-BS>`、`<V-Del>` | カーソルの前と後ろの 1 符号位置を消す。字下げの中でも、字下げの幅では消さない（行の先頭の `<V-BS>` は改行を消す） |
| `<V-CR>`、`<V-Tab>` | 改行とタブ文字をそのまま入れる |
| `<V-Left>`、`<V-Right>` | 行をまたいで 1 文字動く（改行も 1 文字）。入力を区切らない |

本文は、記録したときの字下げのまま記録する。
字下げの違う行で再生しても、記録したときと同じ本文になる。
ただし、1 行目の入力位置で `<CR>` を打ち（自動インデントが字下げを足す）、`<S-Tab>` で前へ戻った記録を、字下げの違う行で再生すると、足される字下げの長さが変わるので、戻る先がずれる。
回数付きの `3i` で、カーソルが本文の途中にあるまま `<Esc>` を打つと、2 回目からの本文は、カーソルの位置に入る。
途中の入力位置で抜けたときだけでなく、`$0` が本文の途中にあるスニペット（`html.json` の `details` など）では、最後の入力位置で抜けたときも同じである。
本文 `<$0>` を `3i` で確定し、`x<Esc>` を打つと、`<x<x<x>>>` になる。

続けて動く間は、望みの列（`<Up>` と `<Down>` が目指す列）を数え直さず、動き終えてから 1 回だけ数える。
1 文字ごとに数えると、1 行の長い本文で、行の長さの 2 乗の時間がかかるためである。
マクロの再生は、ふつうの文字と同じく、キーごとに数える。

##### スニペットの字下げ

2 行目以降の行の先頭に、確定した行の字下げを足す。
本文の行の先頭のタブ文字は、1 つを字下げの 1 段（`indent.width`）にする。
字下げは、`<CR>` の自動インデントと同じ関数で、表示幅から作る（`State.SnippetLayout`）。
行の途中のタブ文字は、`indent.useSpaces` が真なら 1 段分のスペースに、偽ならタブ文字のままにする。
文字も入力位置も無い行には、行末の空白を作らないように、字下げを足さない。
CRLF のファイルでは、CR は行の中の 1 文字なので（4.1）、入れた行の末尾に CR は付かない（`o` や貼り付けと同じ）。

##### 入力位置の移動

移動の状態（`snippetSession`）は、バッファごとに、積み重ねて持つ（`bufferState.snips`）。

位置は、バッファに入った変更を 1 つずつ `commitChange` で受けてずらす。
候補の範囲（上の「位置のずらし方」）のように、版を覚えて後から履歴でずらす形は採らない。
履歴は直近の 100 個で、入力位置を移るまでに 100 文字を超えて打つことは多いためである。
位置を写す計算は、診断や候補の範囲と同じ `shiftPos` を使う。
位置のちょうど上に文字が入ったときだけ、`shiftPos` は後ろへずらすので、次の規則を足した。

| 位置 | ちょうど上に文字が入ったとき |
|---|---|
| いまの入力位置、それを含む外側の入力位置、本文の全体 | 入った文字を含む（始まりは残り、終わりがずれる） |
| 本文の中で、いまの入力位置より前にあるもの | 前に残る |
| 後ろにあるもの | 後ろへずれる |

隣り合う入力位置（`$1$2`）で打っても、2 つが入れ替わらない。

移動を終える条件は、次のとおりである（`settleSnippets`）。

| 条件 | 補足 |
|---|---|
| 最後の入力位置へ移った | `$0` が無ければ、本文の終わりを最後の入力位置にする（LSP 3.17 と同じ）。最後の入力位置に既定の文字列があれば、選んだ状態だけを残す |
| インサートモードを抜けた | |
| カーソルを本文の範囲の外へ動かした | 編集をしなくても終え、範囲の中へ戻っても続けない。範囲の始まりと終わりの位置ちょうどは、中とみなす。離れた行で字下げのつもりで打つ `<Tab>` が、カーソルを入力位置へ戻さないようにするため |
| 本文の範囲の外を編集した | 利用者のキーの変更が、範囲の外の文字を書き換えたことで見る（`snippetSession.shift`）。編集の後のカーソルでは見ない。本文の先頭で `<BS>` を打って前の文字を消しても、カーソルは本文の先頭にあるためである |
| ずらせなくなった | 入力位置か本文の端が、置き換えた範囲の内側にあった。整形が本文を丸ごと書き換えたときなど |
| ファイルを読み直した（`:e!`、外での変更の読み直し） | 読み直しはカーソルを中身に合わせてずらさないので、カーソルと本文の対応が残らないため |

利用者のキーでない変更（拡張機能の `buffer/edit`、保存の前の整形、ほかの client の `dp`、補完の候補の追加の編集）は、範囲の外に当たっても終えない。
見分けるために、その変更の後の版を覚えておく（`bufferState.foreignEdit`）。
これらの変更は、カーソルと本文の両端を同じ規則でずらすので、カーソルを範囲の外へ出すことも無い。

カーソルが範囲の外へ出たら終えるのは、Neovim 0.12.5 の `runtime/lua/vim/snippet.lua` の `CursorMoved` と `CursorMovedI` の処理と同じである（2026-12-24 のオーケストレータの決め。PR #831 のレビューの裁定要 8）。
Neovim は、本文の中で入力位置の外へ動いたときも終えるが、ここでは終えない。
積み重ねたスニペットでは、状態ごとに自分の範囲で見るので、内側の外で外側の中へ出たら、内側だけを終える。

入れ子の入力位置（`${1:a ${2:b} c}` の 2 番）だけがずらせなくなったときは、移動を続け、その入力位置を飛ばす。
それがいまの入力位置で、文字列を選んだ状態なら、選んだ状態を解く。
範囲をもうずらさないので、残すと、次に打った文字が別の文字を消すためである。

スニペットの中で別のスニペットを確定すると、内側の状態を上に積む。
内側が最後の入力位置へ移って終わると、次の `<Tab>` は外側の次の入力位置へ移る（VS Code と同じ）。
積み重ねは 20 個（仮）までで、超えたら外側から捨てる。

`<Tab>` と `<S-Tab>` は、`KeyHook` の中で、補完の一覧のキーの後に読む。
補完の一覧を出している間は候補を選び、入力位置が残っていなければ元のキーになる（blink.cmp のオーナーの設定の `select_next`、`snippet_forward`、`fallback` の順と同じ）。
最初の入力位置での `<S-Tab>` は、前が無いので元のキーとして働く。

##### 既定の文字列を選んだ状態

モードを増やさず、インサートモードのまま、カーソルを既定の文字列の始まりに置き、文字列をビジュアルモードの選択と同じ色（`visual`）で描く。
Vim の選択モード（Select mode）に当たるモードは本体に無く、足すと、モードを見るすべての所（キーマップ、ステータス行、拡張機能 API の `mode`）に及ぶためである。

| キー | 働き |
|---|---|
| 文字、`<CR>`、（移る先の無い）`<Tab>`、貼り付け | 文字列を消してから入れる |
| `<BS>`、`<Del>`、`insert.delete-` で始まる操作のキー | 文字列だけを消す |
| `<C-@>` | 文字列を消してから、補完を求める |
| `<Tab>`、`<S-Tab>` | 文字列を残して移る |
| カーソルを動かすキー、`<Esc>` | 文字列を残し、選んだ状態を解く |

カーソルは、文字列の終わりでなく始まりに置く。
続けて打つ文字の入る位置が始まりなので、文字列を `<V-Del>` で消してもカーソルが動かず、選んだ状態かどうかも、カーソルが入力位置の始まりにあるかだけで見分けられる。
終わりに置いて `<V-BS>`（いつも 1 符号位置を消す）で消す形でも、できる本文は同じである。

`<S-Tab>` で戻ると、打った文字列を選んだ状態にする（VS Code と同じ）。
外側の入力位置の文字列を置き換えると、その中に書いた入力位置（`${1:a ${2:b}}` の 2 番）は無くなる。

#### 言語サーバーのスニペット

#821 で、LSP の拡張機能の設定の `servers` に `snippetSupport` を足し、真の言語サーバーが返すスニペットの書式の候補を、設定のスニペット（上の節）と同じ展開と移動で入れるようにした（FR-496）。
vscode-langservers-extracted 4.10.0 の HTML、CSS、JSON の言語サーバーは、`snippetSupport` を真と名乗らないと、補完の能力（`completionProvider`）を返さない。

拡張機能 API の版を 0.51.0 にして、候補（`ext.CompletionItem`）に `snippet` を足した。
0.50.0 までの本体は知らない欄として捨て、本文を `$1` のまま入れる。
LSP の拡張機能は、`initialize` の `apiVersion` を `ext.VersionLess` で比べ、古い本体では、設定が真でも名乗らず、そのことを 1 回だけ知らせる。

| 点 | 決めたこと |
|---|---|
| 名乗る能力 | `snippetSupport` だけを替える。偽のときに送る能力の JSON は、今までと同じ文字列である（`capabilitiesFor`） |
| 確定の経路 | 今までの候補と同じ `acceptInsertCompletion` と `insertCandidate` を通す。違うのは、入れる変更が `complete.ReplaceKeys` のキーの列でなく `command.SnippetEdit`（上の「スニペットの挿入と記録」）であることと、最後に入力位置の移動を始めることだけである |
| 解決の待ち（FR-425） | 本文の展開と、マクロの記録の置き換え（`command.SnippetKeys`）は、確定のキーの `KeyHook` の中で済ませ、展開した変更を待った後にそのまま入れる（`State.InsertSnippetUnrecorded`）。待つ間に打ったキーは、入力位置の移動が始まった後に処理する。確定をやめたら、記録からも除く |
| 待つ間に行が変わったとき | 今までの条件に、行の中身が確定のキーを打ったときと違えばやめることを足した（`candidateRange`）。答えを求めた後に打ち足した文字が、同じバイト数の別の文字に置き換わると、消す文字の数だけがずれて、範囲の外の文字を消していた。スニペットでない候補にも当てはまる |
| 追加の編集 | 本文を入れた後に当て、その後の位置で移動を始める。追加の編集は本文の外だけを変えるので、本文の始まりだけをずらす。本文のすぐ前と後ろへの挿入（`&` を足すなど）は、入力位置にも、選んだ状態の文字列にも含めない。例外として、展開した本文が空（本文が `$1` だけなど）なら、始まりと終わりが同じ位置なので、カーソルはすぐ後ろへの挿入の後ろに行く。消える文字は無く、このような候補を返す言語サーバーは見つけていないので、そのままにする |
| 範囲の空白 | スニペットの候補だけは、範囲が空白とタブ文字を含んでよい。範囲を字下げの幅でなく文字の数で消すためである。vscode-json-language-server は、`"my k"` のキーの候補の範囲を、引用符から引用符までにする |
| `InsertReplaceEdit` | スニペットの候補でも `insert` の範囲を使う（上の「LSP の拡張機能の補完とシグネチャの応答」の「範囲」） |
| 知らない名前の変数 | 言語サーバーの本文でだけ、LSP 3.17 の「Snippet Syntax」のとおり、名前を入れて読む（`snippet.ParseServer`）。CSS の言語サーバーが、SCSS の引数のある mixin と関数に、引数の名前の `$` をエスケープせずに `foo(${1:$a}, ${2:$b})` を返すためである。入力位置の既定の文字列の中では、名前を文字として入れるだけにする（入れ子の入力位置にすると、`<Tab>` を 1 つの引数に 2 回打つことになる）。外では、名前を既定の文字列にした入力位置にし、番号のある入力位置の後、`$0` の前に、現れた順に移る。同じ名前の 2 か所目以降は文字だけを入れる。`${a:既定}` は既定の文字列を使う。知っている名前は、VS Code の表（`KnownSnippetVariableNames`）の 39 個で、LSP 3.17 の挙げる名前はすべて入っている。知っている名前は、名前を入れると誤った文字になるので、読めない本文として扱う。設定のスニペットの読み方は変えない |
| 読めない本文 | 知っている名前の変数、変換、正しくない書式、展開の上限（上の「スニペットのファイルの読み込み」の表と同じ値）を超えるものは、確定のときに分かる。何も入れず、理由をメッセージの行と `:messages` に出す。一覧から除かないのは、候補が無い理由が利用者に分からなくなるためと、答えを当てるたびに 1000 個までの本文を展開しないためである |
| 改行を含む本文の字下げ | FR-494 のとおり、確定した行の字下げに合わせる。`insertTextModeSupport` は `asIs` だけのまま変えない。HTML、CSS、JSON の言語サーバーは、候補に `insertTextMode` を付けない（2026-12-24 に、パッケージの中を探し、型の定義と注釈にだけあることを確かめた）。候補ごとの `insertTextMode` は読まない |
| 説明の中の画像 | Markdown の説明から、`data:` の URL の画像を除く（`resolveDocumentation`）。HTML と CSS の言語サーバーは、対応するブラウザーを表す画像（約 1 KB の base64）を多くの説明に入れ、除かないと 20 行の窓がそれで埋まる。画像でない `![` や閉じていない `(` から後ろの文を消さないように、名前は改行を、URL は空白と改行をまたがせない |
| `command` | 今までと同じく実行しない。HTML と CSS の言語サーバーは、`type=""` や `color: ;` を入れた後に補完を出し直すコマンド（`editor.action.triggerSuggest`）を付けるが、候補を入れた直後には一覧を出さない規則（FR-421）を保つ |

2026-12-24 に、`snippetSupport` を真と名乗って確かめた、vscode-langservers-extracted 4.10.0 の答えは次のとおりである。

| 言語サーバー | `triggerCharacters` | 解決 | 場面と候補 |
|---|---|---|---|
| HTML | `.`、`:`、`<`、`"`、`=`、`/` | あり | `<a hr` に 159 個（属性。`href` の本文は `href="$1"`）、`<` に 117 個（タグ名。書式なし）、`<input type="` に 23 個（書式なし）、`<style>` の規則の中の `col` に 888 個（`color: $0;` など） |
| CSS | `/`、`-`、`:` | なし | 規則の中の `col` に 888 個、値の `r` に 180 個（`rgb(${1:red}, ${2:green}, ${3:blue})` など） |
| JSON | `"`、`:` | なし | オブジェクトの中に `$schema`（本文は `"\$schema": $1`）と、同じ文書のほかのオブジェクトのキー |

どれも `isIncomplete` は偽で（JSON の文字列の中は真のことがある）、位置は UTF-16 で数える。
この表の場面の候補に、変数と変換を使う本文は無かった。
同じ CSS の言語サーバーは、SCSS の引数のある mixin と関数には、`foo(${1:$a}, ${2:$b})` のように、引数の名前を変数の形で返す（上の「知らない名前の変数」）。
HTML と CSS の言語サーバーは、`workspace/configuration` の `css` に `null` を答えると、CSS の検査の中で例外を出し、診断を返さない。
設定の例（`config.example.jsonc`）は、`settings` に `css` を書いて避ける。
