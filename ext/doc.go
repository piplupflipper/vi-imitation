// Package ext は、本体と拡張機能の間でやり取りするデータの型を定める、拡張機能 API の公開パッケージである。
//
// 拡張機能の作者は、このパッケージの型で JSON-RPC 2.0 のメッセージの params と result を読み書きする。
// 本体の内部の型（internal の下）は含めず、このパッケージは他のパッケージを import しない（基本設計 2 章）。
//
// 型は次の 3 つに分かれる。
//
//   - 位置、範囲、編集、トランザクションの、通信の上の表現（protocol.go。基本設計 4.1、4.2）
//   - メソッドの名前と、メソッドごとの params と result（message.go。基本設計 5.3）
//   - 宣言ファイルの型と、読み込んだ後の値の検査（manifest.go。基本設計 5.1）
//
// 拡張機能の側で使う補助の関数（メッセージループ、バッファの複製、ハンドラーの登録）は、サブパッケージ ext/server にある。
// 本体とのやり取りに関わらない補助は、用途ごとのサブパッケージにある（子プロセスの起動の ext/childproc、一覧の文字列の ext/listtext、
// 設定の変数の展開の ext/expand、プロジェクトの根と実行ファイルの探索の ext/project）。
//
// # 位置の数え方
//
// Transaction と buffer/change の Edits は、どちらも逐次の数え方で位置を書く。
// 各編集の位置は、同じ列の中で直前の編集までを適用した後のテキストで数える（LSP の textDocument/didChange と同じ）。
// 詳しくは Transaction の doc にある。
//
// # キー入力ごとの問い合わせ
//
// motion/resolve、textObject/resolve、operator/apply の params と result は、次の項目を共通に持つ。
//
// Count は回数である。
// 0 は、利用者が回数を省略したことを表す。
// Vim の G と 1G のように、省略と 1 を区別する操作のために、本体は省略を 1 に読み替えずに送る。
// 区別しない操作は、0 を 1 として扱えばよい。
//
// Args は、操作が受け取る引数である（FR-12。例: surround の囲む文字）。
// 本体はドットリピートとマクロのために、拡張機能の ID、操作の ID と一緒に Args を記録し、再実行のときに同じ値を渡す。
// 引数が無ければ省く。
// いまの本体が送る形は次の 2 つである（どちらも仮。基本設計 6.7）。
//
//   - {"char":"x"}: キーで呼んだ操作の後に取った 1 文字
//   - {"text":"..."}: コマンドラインから呼んだコマンド（command/execute）の、ID の後の引数の文字列（:acp.prompt 説明して の「説明して」）。
//     ID の後の空白を除いた行末までで、"|" も含む。引数を書かなければ args を省く
//
// 引数を取らないコマンドは、text が空でなければ ok を false にして、引数を取らないことを message/show で知らせる
// （標準の拡張機能の dap.* と acp.cancel はそうする）。
//
// result の OK は、操作が成り立ったかどうかである。
// OK が false（項目が無い場合を含む）なら、本体は操作を失敗として扱い、他の項目を読まない。
// f の対象の文字が見つからない場合のように該当が無いときは、OK を false にした result を返す。
// 未知の ID や拡張機能の内部の誤りは JSON-RPC のエラーで返してもよく、本体はそれも操作の失敗として扱う。
package ext

// APIVersion は、拡張機能 API のバージョンである。
// 本体は initialize で拡張機能へ渡し、拡張機能は応答で自分が前提にしたバージョンを返す。
//
// 値は仮である。
// バージョンの付け方は基本設計 10 章で、本体と拡張機能のバージョンが食い違った場合の扱いは要件定義 7 章で、未決である。
// 0.2.0 で、decoration/set の範囲の一覧の JSON を整数の列（DecorationSetParams の MarshalJSON）に変えた（#53）。
// 0.3.0 で、buffer/edit に noLines と endOfLine を足した（BufferEditParams。#98）。
// 古い本体はこの 2 つを黙って捨てるので、ACP の拡張機能の書き込みの結果が Vim と揃わない。
// #198 で編集を禁止したバッファへの buffer/edit を誤りの応答（ErrorCodeReadOnly）で断るようにしたが、メッセージの JSON の形は変えていないので、バージョンは上げていない。
// 0.4.0 で、宣言ファイルの provides と、本体の操作を提供者へ問い合わせる provider/invoke を足した（ProviderInvokeParams。#203）。
// 古い本体は activation の空の宣言ファイルを誤りとして拒むので、provides だけで操作を引き受ける拡張機能（activation の無いもの）を読まない。
// activation を持つ拡張機能は読むが、provides の項目は未知の項目として無視し、その操作を呼ばない。
// #227 で宣言ファイルの contributes の各項目に description（Contribution.Description）を足したが、バージョンは上げていない。
// 省いてよい項目で、メッセージの形は変えておらず、古い本体は contributes の中の未知の項目を黙って捨てる（encoding/json）ので、
// 説明文の無い一覧になるだけで動きは変わらないためである。
// 0.5.0 で、宣言ファイルの contributes.statusline と、部品の中身を送る statusline/set を足した（StatusLineSetParams。#238）。
// 古い本体は statusline/set を知らない通知として捨て（ログに残すだけ）、contributes.statusline を未知の項目として捨てるので、部品は出ない。
// また、activation と provides の無い、部品だけを足す宣言ファイルを誤りとして拒む。
// 0.6.0 で、ポップアップと表示の部品のメソッド（popup/open、view/update、view/close、view/closed、view/select、input/change、view/key。
// view.go）と、宣言ファイルの contributes.popupKeys と、editor/open の peek を足した（#236）。
// 古い本体は popup/open に method not found で応答し、peek を黙って捨てて本物のファイルを開く。
// 0.7.0 で、ファイルでないバッファを作る buffer/create と、2 つのバッファの見比べを始める diff/start を足した（diffstart.go。#245）。
// 古い本体はどちらにも method not found で応答する。
// 0.8.0 で、端末多重化ソフトのペインに部品を開く pane/open を足した（PaneOpenParams。#244）。
// 古い本体は pane/open に method not found で応答するので、拡張機能は popup/open の PopupCenter に代えられる。
// 0.9.0 で、入力の行と一覧を組にした部品 finder（ViewFinder）、input/change と view/update の seq、view/select と view/key の input、
// view/select の selection、本体が持つ一覧を問い合わせる editor/list と、選んだキーとコマンドを実行させる editor/execute（list.go）、
// editor/state の workDir を足した（#246。FR-106、FR-107）。
// 古い本体は finder の popup/open を知らない部品として誤りで断り、editor/list と editor/execute に method not found で応答する。
// #248 が先に 0.8.0 でマージされたので、0.9.0 にした。
// #277 で宣言ファイルの起動の契機の種類 settingsFileType（ActivationSettingsFileType）を足したが、バージョンは上げていない。
// メッセージの形は変えておらず、古い本体は知らない契機を警告にして無視し、宣言ファイルを拒まない（Manifest.Validate）ためである。
// ただし古い本体では、この契機から作るファイルの種類の契機が無いので、利用者が設定で足したファイルの種類では拡張機能を起動しない。
// 0.10.0 で、pane/open の placement（分割したペインか中央のポップアップか）と closeOnSelect（中央のポップアップで選んだら閉じる）、
// 部品の cursor（カーソルを置く項目）、本体からの view/tabChange、宣言ファイルの contributes.popupKeys の action を足した
// （#286。FR-105、FR-147）。
// 古い本体は placement と closeOnSelect と cursor を黙って捨て、分割したペインに出してカーソルを先頭に置く。
// popupKeys の action も捨てて view/key を送る。view/tabChange は送らない。
// 0.11.0 で、一覧と木とファインダーの項目のプレビューに出すもの（ViewItem.Preview、ViewPreview）と、
// 部品がプレビューの欄を持つ印（ViewComponent.Preview）を足した（#288。FR-149）。
// 古い本体はどちらも黙って捨て、プレビューを出さずに今までの窓の幅で一覧だけを出す。
// 0.12.0 で、一覧と木とファインダーの項目が指すファイルかディレクトリ（ViewItem.File、ViewFile）を足した（#295。FR-152）。
// 本体はこれを持つ項目の前にファイルの種類のアイコンを付ける。古い本体は黙って捨て、アイコンを付けずに出す。
// 0.13.0 で、editor/list の一覧の種類 help（:help で引ける語。ListHelp）と、その語の :help を開かせる editor/execute の help を
// 足した（#308。FR-148）。古い本体は help の editor/list を知らない一覧として誤りで断り、help だけの editor/execute も誤りで断る。
// 0.14.0 で、時間のかかる処理の進み具合を知らせる progress/report（ProgressReportParams。progress.go）を足した（#340。FR-178）。
// 古い本体は知らない通知として捨てる（ログに残すだけ）ので、進み具合は出ない。
// 0.15.0 で、本体の設定の項目の値を拡張機能から変える option/set と、今の値を読む option/get を足した（option.go。#349。FR-190〜FR-192）。
// 古い本体はどちらにも method not found で応答する。
// 0.16.0 で、宣言ファイルの起動の契機の種類 startup（本体の起動で起動する。ActivationStartup）と、
// バッファの同期を受け取らない印 noBufferSync（Manifest.NoBufferSync）を足した（#367。FR-225、FR-229）。
// 古い本体は noBufferSync を未知の項目として無視し、バッファを送る。
// メッセージの形は変えていないが、settingsFileType（#277）と違って版を上げた。古い本体は startup を知らない契機として無視し、
// この契機だけを持つ拡張機能を一度も起動しない。startup と他の契機を併せて書いた拡張機能は、古い本体では他の契機で起動するので、
// initialize の apiVersion で、本体の起動では起動されないことを知れる。
// 0.17.0 で、窓の見えている行の範囲とカーソルの変化を知らせる window/change と、それを受け取る宣言ファイルの windowEvents と、
// 窓の上端に行を重ねて描く band/set を足した（window.go。#369。FR-235〜FR-239）。
// 古い本体は windowEvents を未知の項目として警告にして window/change を送らず、band/set を知らない通知として捨てる。
// 0.18.0 で、textObject/resolve の params の selection（ビジュアルモードの今の選択）と、result の replaceSelection（選択をその範囲で置き換える）を
// 足した（#373。FR-240）。古い本体は selection を送らず replaceSelection を捨てるので、tree-sitter の an と in を繰り返しても選択が外へ広がらない。
// 0.19.0 で、decoration/set の範囲に直に付ける色（Decoration.Attr、TextAttr）と、仮想テキストを出す virtualText/set
// （VirtualTextSetParams。virtualtext.go）を足した（#368。FR-230〜FR-234）。
// 古い本体は、Attr を付けた範囲のある decoration/set の通知の全体を誤りとして捨て（styles の項目を文字列として読めないため）、
// virtualText/set を知らない通知として捨てる。直に付ける色を使う拡張機能は、initialize の apiVersion を見てから付ける。
// 0.20.0 で、テキストの部品の末尾へ書き足す view/append（ViewAppendParams。view.go）を足した（#402。FR-272、FR-273）。
// 古い本体は view/append を知らない通知として捨てる。使う拡張機能は、要る版を VersionLess で apiVersion と比べる。
// 0.21.0 で、利用者に 1 行の文字列を聞く input/ask（InputAskParams、InputAskResult。message.go）を足した（#409。FR-275）。
// 古い本体は input/ask に method not found で応答する。使う拡張機能は、要る版を VersionLess で apiVersion と比べる。
// 0.22.0 で、書き足すテキストと入力の行を組にした部品の種類 console（ViewConsole）と、部品の input、prompt、history を足し、
// view/append を console の部品の出力にも当てるようにした（#413。FR-274）。古い本体は console を知らない部品の種類として、
// その popup/open と pane/open を誤りで断る。使う拡張機能は、要る版を VersionLess で apiVersion と比べる。
// 0.23.0 で、複数の子の部品を見出しの行で切り替える部品の種類 switcher（ViewSwitcher）と、部品の children、selected と、
// 子を指す view/update と view/append の child、子を指す知らせ（view/select、view/key、view/expand、input/change）の child、
// 利用者が子を切り替えた知らせ view/childSelect（ViewChildSelectParams）、宣言ファイルの popupKeys の children と、
// 子を切り替える action（PopupKeyChildNext など）を足した（#416。FR-269〜FR-271、FR-301）。
// 古い本体は switcher を知らない部品の種類として、その popup/open と pane/open を誤りで断り、popupKeys の children を読まずに
// どの部品でも効かせ、知らない action は警告にして view/key を送る。使う拡張機能は、要る版を VersionLess で apiVersion と比べる。
// 0.24.0 で、console の部品の入力の行の補完を引き受ける印（ViewComponent.Complete）と、その候補を問い合わせる console/complete
// （ConsoleCompleteParams、ConsoleCompleteResult。consolecomplete.go）を足した（#427。FR-297）。
// 古い本体は Complete を読まずに捨て、console/complete を送らない（補完の一覧を出さない）。
// 0.25.0 で、拡張機能が本体のレジスターへテキストを入れる register/set（RegisterSetParams。register.go）と、
// 利用者がキーの前に付けたレジスターの名前を知らせる view/key の Register（ViewKeyParams）を足した（#432。FR-315）。
// 古い本体は register/set に method not found で応答し、"a の後のキーを popupKeys に当てずに本体のキーとして解釈する。
// 使う拡張機能は、要る版を VersionLess で apiVersion と比べる。
// 0.26.0 で、diff/start で片方だけがタブのときの分割の向きを、タブでないバッファが A（左の側）なら左、B なら右に決めた
// （DiffStartParams。#437）。0.25.0 までの本体は、どちらでも右に分割する（見比べの左右とペインの左右が逆になる）。
// 比べる元の版を A にして左のペインに出したい拡張機能は、要る版を VersionLess で apiVersion と比べる。
// 0.27.0 で、diff/start に、ペインの分割が終わり、もう片方のバッファが新しい client のタブになって見比べが始まるまで応答を待つ指定
// （DiffStartParams.Wait）を足した（#447）。古い本体は Wait を読まずに捨て、分割を頼んだ時点で応答する。
// 使う拡張機能は、要る版を VersionLess で apiVersion と比べる。
// 0.28.0 で、buffer/update に、buffer/create で作ったバッファの名前とファイルの種類を差し替える、省ける title と fileType
// （BufferUpdateParams）を足した（#449。FR-319）。古い本体は title と fileType を読まずに捨て、中身だけを差し替える。
// 使う拡張機能は、要る版を VersionLess で apiVersion と比べる。
// 0.29.0 で、行の範囲ごとに行番号の列に色を付ける gutter/set（GutterSetParams。gutter.go）と、
// 仮想テキストの overlay を位置の文字から右へずらして描く Offset と、下のセルの色に重ねる HLMode（VirtualText）を足した（#397。FR-268）。
// 古い本体は gutter/set を知らない通知として捨て、Offset と HLMode を読まずに捨てる（位置の文字の最初のセルから、下の色を使わずに描く）。
// 使う拡張機能は、要る版を VersionLess で apiVersion と比べる。
// 0.30.0 で、decoration/set の範囲に、拡張機能の範囲の色どうしを重ねる順 Priority（Decoration。styles の項目の priority）を足した（#398。FR-352）。
// 0.19.0 から 0.29.0 までの本体は priority を読まずに捨て、前と同じく拡張機能の ID の順に重ねる。送る形は変わらないので、
// 版を比べずに送ってよい。
// 0.31.0 で、バッファの範囲を隠す conceal/set（ConcealSetParams。conceal.go）を足した（#523。FR-367〜FR-373）。
// 古い本体は conceal/set を知らない通知として捨て、何も隠さない。使う拡張機能は、要る版を VersionLess で apiVersion と比べる。
// 0.32.0 で、decoration/set、virtualText/set、conceal/set の一覧を描かないモードの名前 hideModes（DecorationSetParams.HideModes、
// VirtualTextSetParams.HideModes、ConcealSetParams.HideModes。hidemode.go）を足した（#528。FR-382）。
// 古い本体は hideModes を読まずに捨て、どのモードでも描く（インサートモードの窓でも隠し、色を付ける）。
// 使う拡張機能は、要る版を VersionLess で apiVersion と比べ、古い本体では、そのモードの間は空の一覧を送って消す形に代える。
// 0.33.0 で、本体の色の名前に、Markdown の要素の色の名前（markdown.heading1 など、"markdown." で始まる 22 個。Decoration.Style）を足した
// （#548。FR-384）。メッセージの形は変えていないが、版を上げた。古い本体はこの名前を知らず、その範囲と仮想テキストに色を付けないので、
// 使う拡張機能は、要る版を VersionLess で apiVersion と比べ、古い本体では直の色（Attr）で付ける形に代える。
// 0.34.0 で、行を折り返す窓の中で指定した行の塊を折り返さずに描き、塊ごとに横へスクロールさせる noWrap/set（NoWrapSetParams。nowrap.go）を
// 足した（#564。FR-388、FR-389）。古い本体は noWrap/set を知らない通知として捨て、塊の行も折り返して描く。
// 使う拡張機能は、要る版を VersionLess で apiVersion と比べる。
// 0.35.0 で、pane/open の分割の向きに、元の client のペインの左に開く left（PaneLeft。PaneOpenParams.Direction）を足した（#569。FR-391）。
// 古い本体は left を知らない向きとして、pane/open を CodeInvalidParams の誤りで断る。
// 使う拡張機能は、要る版を VersionLess で apiVersion と比べ、古い本体では右に開くなどに代える。
// 0.36.0 で、pane/open に、端末多重化ソフトの分割が終わるまで応答を待つ指定（PaneOpenParams.Wait）と、
// 応答の時点で出している場所（PaneOpenResult.Placement）を足した（#575。FR-392）。
// 古い本体は Wait を読まずに捨て、分割を頼む前に応答し、Placement を送らない。使う拡張機能は、要る版を VersionLess で apiVersion と比べる。
// 0.37.0 で、pane/open に、割るペインを、そのペインの client がタブに持つバッファで指す PaneOpenParams.Anchor を足した（#584。FR-393）。
// 古い本体は Anchor を読まずに捨て、元の client のペインを割る。使う拡張機能は、要る版を VersionLess で apiVersion と比べる。
// 0.38.0 で、editor/open に、focus が false のときもファイルをタブとして開く EditorOpenParams.Tab を足した（#591。FR-394）。
// 古い本体は Tab を読まずに捨て、まだ開いていないファイルを画面に出さないバッファ（FR-109）にする。
// 使う拡張機能は、要る版を VersionLess で apiVersion と比べる。
// 0.39.0 で、構文の色の名前に、ラベルの色の名前 label（Decoration.Style）を足した（#626。FR-404）。
// メッセージの形は変えていないが、0.33.0 と同じ理由で版を上げた。古い本体はこの名前を知らず、その範囲に色を付けないので、
// 色を必ず付けたい拡張機能は、要る版を VersionLess で apiVersion と比べ、古い本体では keyword などの名前で付ける形に代える。
// 0.40.0 で、pane/open に、新しいペインの大きさを部品の窓の桁数か行数で頼む PaneOpenParams.Cells を足した（#642。FR-411）。
// Size と併せたときは、Size を上限にする。古い本体は Cells を読まずに捨て、Size で割る。
// 使う拡張機能は、Size に上限のつもりの百分率を入れておけば、古い本体でも版を比べずにその百分率で開ける。
// 0.41.0 で、テキストの部品の中で打ったキーの view/key と view/keySync に、打った時点のカーソルの位置 ViewKeyParams.Cursor と、
// その位置を数えた中身を置いた view/update の Seq（ViewKeyParams.Seq）を足した（#643。FR-412）。テキストの部品の view/update の Seq は、
// 更新を捨てる判定には使わず、中身の印として覚えるだけである。古い本体はどちらも送らない。使う拡張機能は、Cursor が無ければ
// 位置が分からないものとして扱うか、要る版を VersionLess で apiVersion と比べる。
// 0.42.0 で、editor/open に、分割したペインの部品の中のキー（view/key、view/keySync）への応答として開いたときに、端末多重化ソフトの
// フォーカスを元の client のペインへ移す EditorOpenParams.LeavePane を足した（#653。FR-413）。古い本体は LeavePane を読まずに捨て、
// フォーカスは部品のペインに残る。使う拡張機能は、版を比べずに付けて送ってよい。
// 0.43.0 で、インサートモードの補完とシグネチャのリクエスト completion/request、completion/resolve、signatureHelp/request
// （CompletionRequestParams、CompletionResolveParams、SignatureHelpParams。completion.go）と、provides の操作 OpSignatureHelp、
// 本体と拡張機能が共有する照合の関数 MatchCompletion、追加の編集の検査 ValidateCompletionEdits、候補の数の上限 MaxCompletionItems、
// 語の文字の判定 IsCompletionWordRune と CompletionWordStart、種類の名前 CompletionKinds を足した（#679。FR-420〜FR-433）。
// 補完の追加の編集（CompletionItem.Edits）は、ほかの編集の列と違い、どの位置も同じ版の中身を指す（逐次の数え方でない）。
// 本体は OpCompletion と OpSignatureHelp をコマンドラインの操作の名前に足さなくなった（Operation.Invokable）。
// 古い本体はこれらのリクエストを送らず、provides の signatureHelp を知らない操作として警告にして無視する。
// 古い ext/server で作った拡張機能は、これらのリクエストに MethodNotFound の誤りで答え、本体は候補が無いものとして扱う。
// 拡張機能は、版を比べずに completion と signatureHelp を名乗ってよい（古い本体と古い拡張機能の組の詳しい振る舞いは completion.go）。
// #686 で MatchCompletion が、打った語と絞り込みの文字列の先頭の、語の文字でない文字の同じ並び（vtsls の "." など）を除いて照合する
// ようにしたが、バージョンは上げていない。前に合った組の一部だけが合うように狭めた変更で、古い拡張機能が古い規則で残した候補は、
// 本体が新しい規則で絞り込み直す。古い本体と新しい拡張機能の組では、新しい規則で除いた候補が本体に届かないだけで、古い本体が出す一覧も
// 新しい規則のものに近づく。
// 0.44.0 で、マクロとドットリピートの再生中にファインダーの項目を選んだときに、view/select の代わりに送るリクエスト view/selectSync
// （MethodViewSelectSync）を足した（#676。FR-19、FR-106）。拡張機能は、選んだ項目への処理を終えてから応答する。
// 古い本体は送らない。本体は、initialize の応答の apiVersion が 0.44.0 より古い拡張機能へは送らず、view/select を送って待たずに再生を続ける
// （0.43.0 までの本体と同じ振る舞い。#697）。ext/server は、これを Sync を真にした ViewSelected の ViewEvent にしてフックへ渡す。
// 同じ版で、ファインダーの view/update に、候補をまだ足している途中であることを表す ViewUpdateParams.Loading を足した。
// 再生中の <CR> は、今の入力に答えて Loading が偽の一覧で確定し、空なら空の Item で選ぶ。古い本体は読まずに捨てる。
// #697 で本体が、一覧（ViewList）と木（ViewTree）の項目を選んだときも view/selectSync を送るようにしたが、バージョンは上げていない。
// メッセージの形は変えていない。拡張機能は、Sync の ViewSelected で Defer を呼んだら、部品の種類に依らず応答する。
// 0.45.0 で、拡張機能がファイルと行を指定してブレークポイントを足し、消すリクエスト breakpoint/edit（MethodBreakpointEdit）と、
// 本体がそれを breakpoint.toggle の提供者へ中継するリクエスト breakpoint/apply（MethodBreakpointApply）を足した
// （#721。FR-443、FR-444。breakpoint.go）。古い本体は breakpoint/edit に MethodNotFound の誤りで答える。
// 古い ext/server で作った提供者は breakpoint/apply に MethodNotFound の誤りで答え、本体は OK が false の結果にして返す。
// 0.46.0 で、左から右へ隣り合って並ぶペインの幅を 1 回で変えるリクエスト pane/resize（MethodPaneResize、PaneResizeParams、
// PaneResizeResult）と、端末多重化ソフトが大きさを変えられないことを表す誤りのコード ErrorCodePaneUnsupported を足した
// （#736。FR-451。paneresize.go）。古い本体は pane/resize に MethodNotFound の誤りで答える。使う拡張機能は、要る版を VersionLess で
// apiVersion と比べるか、誤りの応答を見る。
// #769 で AppendConsoleHistory が、直前と同じ中身を積まない規則から、同じ中身の古いほうを消して最も新しい位置へ移す規則に変わったが
// （FR-471）、バージョンは上げていない。関数の形もメッセージの形も変えていない。古い規則で積んだ履歴を渡されても、本体は開くときに
// 新しい規則を当てるので、拡張機能の新旧で本体の持つ履歴は変わらない。古い本体は、新しい規則で積んだ履歴をそのまま受け取る。
// 0.47.0 で、バッファの折りたためる行の範囲の一覧を渡す通知 fold/set（MethodFoldSet、FoldSetParams、FoldRange。fold.go）を足した
// （#763。FR-464）。古い本体は fold/set を知らない通知として捨て、折りたたみは使えない。
// 0.48.0 で、項目のプレビューに、ヘルプの語の説明を出す ViewPreview.Help と、ヘルプの語の別の言い方 ListHelpWord.Keywords と、
// 語の種類「節」（HelpKindSection）と、本体と拡張機能が共有する絞り込みの関数 MatchHelpWords（helpmatch.go）を足した（#759。FR-461、FR-462）。
// 古い本体は、Path も Buffer も無いプレビューを持つ項目のある部品を断る。使う拡張機能は、要る版を VersionLess で apiVersion と比べ、
// 古い本体では Help を付けない。古い本体は Keywords を送らないので、古い本体の一覧は語と説明だけで絞り込む。
// 0.49.0 で、本体の操作に、止まっている間に式を評価する OpDebugEvaluate と、式をウォッチ式に足す OpDebugWatch を足した
// （#814。FR-481〜FR-483。provider.go）。古い本体は、宣言ファイルの provides のこれらを知らない操作として警告にして無視する。
// 0.50.0 で、宣言ファイルの contributes.commands の項目に、既定のキーを効かせるモードの列 Contribution.Modes を足した（#822。FR-497）。
// 古い本体は読まずに捨て、キーをノーマルモードだけで効かせる。拡張機能は、版を比べずに書いてよい。
// 0.51.0 で、インサートモードの補完の候補に、入れる文字列がスニペットの書式であることを表す CompletionItem.Snippet を足した
// （#821。FR-496）。古い本体は読まずに捨てて $1 などをそのまま入れるので、拡張機能は、要る版を VersionLess で apiVersion と比べる。
// 古い拡張機能は Snippet を送らず、その候補は今までどおりに入る。
// 0.52.0 で、名前を付けた出力の欄へテキストを書き足す通知 output/append（MethodOutputAppend、OutputAppendParams、ext/server の
// AppendOutput）と、本体の出力の欄を削除した（#872）。互換の無い変更である。この版の本体は、古い拡張機能が送る output/append を
// 知らない通知として捨て、接続を続ける。捨てたことはデバッグの水準で記録するので、本体の --log の記録（INFO 以上）には出ない。
// AppendOutput を使う拡張機能は、この版の ext/server ではビルドできない。
// テキストを書き足して見せる拡張機能は、popup/open か pane/open で開いた部品へ view/append（0.20.0 から）で書き足す。
// 0.53.0 で、宣言したファイルの種類を保存の前に必ず整形することと、その整形をやめる設定の場所を表す宣言ファイルの項目
// Manifest.FormatOnSaveSetting と、buffer/willSave で整形したことを表す BufferWillSaveResult.Formatted を足した（#968。FR-506）。
// 本体は、止まっている拡張機能の整形を省いたことを :w の後に知らせるかどうかを、この 2 つで決める。
// 保存の前に整形する拡張機能は、整形ツールか言語サーバーが成功したら、結果が元と同じで Transaction を省くときも、Formatted を true にする。
// 整形のほかの編集だけをしたときは、Transaction があっても Formatted を省く。本体は、その応答を整形したものと数えない。
// initialize の応答の apiVersion が 0.53.0 より古い拡張機能は Formatted を返せないので、本体は、その拡張機能に限り、
// Transaction のある応答を整形したものと数える。ext/server を 0.53.0 に上げる拡張機能は、整形したときに Formatted を true にする。
// 古い本体は、前者を未知の項目として警告にし、後者を読まずに捨てる。拡張機能は、版を比べずに書いてよい。
// 0.54.0 で、拡張機能の側で使う補助のパッケージ ext/childproc（OnSpawnThread）と ext/listtext（CleanLabel、ParseQuery、Term）を足した（#977）。
// メッセージと宣言ファイルの形は変えておらず、本体の振る舞いも変わらない。どちらも拡張機能の中だけで動くので、版を比べずに使ってよい。
// 0.55.0 で、editor/open の peek のときに抜粋にする定義の範囲 EditorOpenParams.PeekRange を足した（#1049。FR-513）。
// 古い本体は読まずに捨て、移動先の行の 3 行前から 20 行を抜粋にする。拡張機能は、版を比べずに付けてよい。
// 0.56.0 で、宣言ファイルの contributes.commands の項目に、窓を開くコマンドであることを表す Contribution.Opens（OpensWindow）を足した
// （#791。FR-518、FR-519）。本体は、窓が出るまでに打ったキーを、元のバッファに渡さずに、出た窓に渡す。書いたコマンドは、再生中でなくても
// command/execute の sync が true で呼ばれるので、窓を開いてから応答する。併せて、どのコマンドの窓かを表す番号札
// CommandExecuteParams.WindowToken、PopupOpenParams.WindowToken、PaneOpenParams.WindowToken を足した。拡張機能は、受け取った番号札を、
// 窓を開くリクエストに付けて返す。古い本体はどれも読まずに捨てる。拡張機能は、版を比べずに書いてよい。
// 0.57.0 で、拡張機能が構成を渡してデバッグを始めるリクエスト debug/start（MethodDebugStart）と、本体がそれを debug.continue の提供者へ
// 中継するリクエスト debug/run（MethodDebugRun）を足した（#1137。FR-532。debugstart.go）。
// 古い本体は debug/start に MethodNotFound の誤りで答える。使う拡張機能は、要る版を VersionLess で apiVersion と比べるか、誤りの応答を見る。
// 古い ext/server で作った提供者は debug/run に MethodNotFound の誤りで答え、本体は OK が false の結果にして返す。
// 0.58.0 で、Contribution.Opens に、1 行の入力の問い（input/ask）を出すコマンドであることを表す OpensInput と、問いに付ける番号札
// InputAskParams.WindowToken を足した（#791。FR-529）。本体は、問いが届くまでに打ったキーを、問いの答えにする。
// 0.56.0 と 0.57.0 の本体は OpensInput を警告にして無視し、番号札を渡さない。より古い本体は読まずに捨てる。
// 併せて、本体は、一覧の操作（OpReferences、OpDocumentSymbols、OpWorkspaceSymbols）を、再生中でなくても provider/invoke の sync を true に
// して頼み、番号札 ProviderInvokeParams.WindowToken を渡す（FR-530）。提供者は、番号札を付けて一覧の窓を開いてから応答し、候補が 1 つなら
// 移動先を応答の Open で返す。古い本体は、番号札を渡さず、sync を再生中だけ true にする。拡張機能は、版を比べずに書いてよい。
// 0.59.0 で、フォーカスを移して分割するペイン（pane/open）を開くコマンドにも OpensWindow を書けるようにした（#791。FR-531）。本体は、ペインの中で
// 部品を描き始めるまでに打ったキーを、ペインに渡す。メッセージの形は変えていない。0.56.0 から 0.58.0 までの本体は、ペインを窓とみなさず、
// 残したキーと、続けて打つキーを捨てて知らせる。
const APIVersion = "0.59.0"
