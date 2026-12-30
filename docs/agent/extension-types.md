<!-- AI エージェント向けの文書（vi-imitation --docs extension-types）。印の間は make docs が生成する。印の間を手で編集しない。 -->
# 拡張機能 API の型

拡張機能 API のメソッド（`vi-imitation --docs extensions`）の params と result の型と、そこから辿れる型である。
宣言ファイルの型は `vi-imitation --docs extensions` にある。
型は Go の書き方で書く（`[]T` は配列、`*T` は省ける値、`json.RawMessage` は任意の JSON）。
「省ける」は、書かなくてよい（空の値と同じ）ことを表す。
1 つの型だけを読むときは、`vi-imitation --docs extension-types <型の名前>` を打つ。

<!-- generated:types:begin -->
#### `CancelParams`

$/cancel の params である。
本体は、期限を超えたリクエストについて送る。
拡張機能が取り消しに応じなくても、本体は後から届いた結果を破棄する。

- `id`（Go では `ID`、`json.RawMessage`）: 取り消すリクエストの JSON-RPC の id である。
  id は数値と文字列のどちらでもよいので、受け取った形のまま持つ。

#### `BreakpointEditParams`

breakpoint/edit と breakpoint/apply の params である。

- `add`（`[]BreakpointLocation`、省ける）: 足すブレークポイントである。
- `remove`（`[]BreakpointLocation`、省ける）: 消すブレークポイントである。Condition は読まない。

#### `BreakpointLocation`

ファイルの 1 つの行のブレークポイントである（breakpoint/edit と breakpoint/apply の要素）。

- `path`（`string`）: ファイルの絶対パスである。本体はバッファのパスと同じく filepath.Clean で整え、シンボリックリンクは解決しない
  。
- `line`（`int`）: 1 から数えた行である（Vim と同じ数え方。Position.Line の 0 から数える行とは違う）。
- `condition`（`string`、省ける）: 条件付きのブレークポイントの条件の式である。前後の空白は除く。BreakpointEditParams.Add でだけ読み、
  空なら、新しく置くものは条件の無いものになり、既にあるものの条件は変えない。Remove では読まない。

#### `BreakpointEditResult`

breakpoint/edit と breakpoint/apply の result である。

- `ok`（Go では `OK`、`bool`）: すべての要素を当てたかである。
- `reason`（`string`、省ける）: OK が false のときの理由である。利用者に見せてよい文である。
- `notFound`（`[]BreakpointLocation`、省ける）: Remove の要素のうち、今の行か、足したときに指定した行が一致する、口で足したブレークポイントが無かったものである
  （利用者が手で置いたものだけがある行も含む。Path は本体が整えた形、Condition は空）。消すものがすべて当たったか、Remove が空なら省く。
  当たらなかったことは失敗にしない（OK は true のまま）。呼んだ拡張機能は、消したつもりのものが残ったかをこれで知る。

#### `BufferChangeParams`

buffer/change の params である。
本体は、バッファの変更（トランザクションの適用、アンドゥ、リドゥ）のたびに送る。

Edits の位置は、Transaction と同じ逐次の数え方で書く。
先頭の編集は FromVersion の時点のテキストの位置で、以後の編集は直前の編集までを適用した後のテキストの位置で数える。
拡張機能は、Edits を先頭から順に適用すると、ToVersion の時点のテキストを得る。

FromVersion が拡張機能の持つバージョン番号と一致しない場合、拡張機能は差分が欠けたと判断し、
Edits を適用せずに buffer/resync を送る。
一致した場合は、Edits を適用した後に ToVersion を自分の番号にする。
ToVersion は FromVersion より大きい。拡張機能は差が 1 であることを前提にしない。

- `buffer`（`BufferID`）
- `fromVersion`（`Version`）: Edits を適用する前のバージョン番号である。
- `toVersion`（`Version`）: Edits を適用した後のバージョン番号である。
- `edits`（`[]Edit`）: 適用した編集の列である。位置は逐次の数え方で書く。

#### `BufferID`

JSON の整数である。

本体が開いているバッファを識別する番号である。
本体がバッファを開くときに割り当て、閉じるまで変えない。
閉じたバッファの番号を、別のバッファに使い回すかどうかは保証しない。


#### `Version`

JSON の整数である。

バッファのバージョン番号である。
バッファが変更されるたびに 1 増える。


#### `Edit`

1 つの範囲の置き換えである。
挿入は空の Range に Text を置く場合、削除は Text を空にする場合として表す。

- `range`（`Range`）: 置き換える範囲である。
- `text`（`string`）: 置き換えた後のテキストである。

#### `Range`

バッファの中の範囲である。
Start を含み、End を含まない。
Start と End が同じ位置なら、空の範囲（挿入の位置）を表す。

- `start`（`Position`）
- `end`（`Position`）

#### `Position`

バッファの中の位置である。
行の番号と、行の先頭からのバイト数の組で表し、どちらも 0 から数える。
テキストは UTF-8 で数え、LSP の UTF-16 の単位には変換しない。

- `line`（`int`）: 0 から数えた行の番号である。
- `byte`（`int`）: 行の先頭から数えたバイト数である。

#### `BufferCloseParams`

buffer/close の params である。
本体は、バッファを閉じたときのほか、送ったバッファに不正な UTF-8 が入ったときと、大きすぎるようになったとき（[BufferOpenParams]）にも送る。
拡張機能が editor/open で不正な UTF-8 を含むバッファか大きすぎるバッファを開いた場合は、その拡張機能へ応答より先に送る。
このため、拡張機能は持っていないバッファの buffer/close を受け取ることがあり、そのときは何もしなくてよい。

- `buffer`（`BufferID`）

#### `BufferDidSaveParams`

buffer/didSave の params である。
本体は、バッファをファイルへ書き出した後に、そのバッファを持っている稼働中の拡張機能すべてへ送る。

- `buffer`（`BufferID`）
- `version`（`Version`）: 書き出した時点のバージョン番号である。
- `path`（`string`）: 書き出したファイルの絶対パスである。

#### `BufferOpenParams`

buffer/open の params である。
本体は、拡張機能が稼働中になった時点で開いているバッファと、その後に開いたバッファについて送る。
再起動した拡張機能にも、開いているバッファの全文を送り直す。
buffer/resync を受け取ったときも、そのバッファについて送り直す。
拡張機能は、既に持っているバッファについて受け取った場合、持っている内容を Text で置き換える。

本体は、不正な UTF-8 を含むバッファを拡張機能へ送らない。
JSON の文字列は不正なバイトを表せず、送ると本体と拡張機能で行頭からのバイト数がずれるためである。
そうしたバッファには buffer/open も buffer/change も届かず、送った後に不正なバイトが入ったら buffer/close が届く。
不正なバイトが無くなったら、新しい全文の buffer/open が届く。
このため Text と、buffer/change の Edit の Text は、常に正しい UTF-8 である。

64 MiB）を
超える大きなバッファも、同じく送らない。送った後に編集で上限を超えたら buffer/close が届き、上限に収まったら全文の buffer/open が届く。
buffer/change の 1 件が上限を超える変更（多くの行の置換など）では、代わりに全文の buffer/open が届く。

- `buffer`（`BufferID`）
- `path`（`string`、省ける）: バッファに対応するファイルの絶対パスである。ファイルに対応しないバッファでは空。
  本体は、利用者が相対パスで開いたファイルを、本体の作業ディレクトリをもとに絶対パスにして渡す。
  シンボリックリンクは解決しない。
  拡張機能は、パスの文字列の一致で自分の複製を探せる。
- `fileType`（`string`、省ける）: ファイルの種類（"markdown" など）である。決まらなければ空。
- `version`（`Version`）: Text の時点のバージョン番号である。
- `text`（`string`）: バッファの全文である。
  位置を数えるもとのテキスト（行を "\n" でつないだもの）で、末尾の改行の有無は含めない。
- `finalNewline`（`*bool`、省ける）: 本体がこのバッファをファイルへ書き出したときに、最後の行の後に改行が付くかどうかである。
  ファイルの末尾の改行の有無と、末尾の改行を補う設定（Vim の 'fixendofline'）から本体が決める。
  行の無いバッファ（Vim の --No lines in buffer--。Text は空）は空のファイルとして書き出すので false にする。
  値が変わると（全ての行を消した、行の無いバッファに入力した、など）、本体は buffer/open を送り直す。
  LSP の拡張機能は、true のときだけ、言語サーバーへ送る全文の末尾に改行を足す。
  省いた場合（nil）は、改行が付くものとして扱う。本体は常に送る。値は HasFinalNewline で読む。

#### `BufferWillSaveParams`

buffer/willSave の params である。
本体は、バッファを保存する直前に、そのバッファを持っている稼働中の拡張機能のうち、
宣言ファイルの saveHook が true のものへ、1 つずつ順に送る。
未起動の拡張機能は起動しない。

- `buffer`（`BufferID`）
- `version`（`Version`）: 問い合わせた時点のバージョン番号である。
  前の拡張機能の編集を適用した後なら、適用した後の番号である。

#### `BufferWillSaveResult`

buffer/willSave の result である。

- `transaction`（`*Transaction`、省ける）: 保存する前に適用する編集（整形など）である。編集しないなら省く。
  本体は、BaseVersion が現在のバージョン番号と一致した場合だけ適用する。
  期限（仮に 1000 ms）を超えた応答は待たずに次へ進み、後から届いた応答は捨てる。
- `formatted`（`bool`、省ける）: 拡張機能がバッファを整形したことを表す（API 0.53.0 で足した）。整形の結果が元と同じで、Transaction を省くときも true にする。
  設定で整形をやめているとき、ファイルの種類が対象でないとき、言語サーバーが整形に対応しないとき、整形に失敗したときは、省く。
  整形のほかの編集（行末の空白の削除など）だけをしたときも省く。Transaction があっても、省けば、本体は整形したものと数えない。
  ただし、initialize の応答の apiVersion が 0.53.0 より古い拡張機能は、この項目を返せないので、本体は、Transaction のある応答を
  整形したものと数え、Transaction の無い応答を整形したものと数えない。
  本体は、宣言ファイルの provides に format のある拡張機能の応答だけで、この項目を次の 2 つに使う。
    - 同じ保存で、止まっているほかの拡張機能の整形を省いたことを知らせない
    - この拡張機能がそのファイルの種類を整形したことを記録し、後で止まっている間の保存で、整形を省いたことを知らせる
      （Manifest の FormatOnSaveSetting を省いた拡張機能では、この記録のあるファイルの種類でだけ知らせる）

#### `Transaction`

1 回の操作でまとめて適用する編集の列と、元にしたバージョン番号である。

拡張機能 API の契約として、次のとおりに扱う。

  - 本体は、BaseVersion が現在のバージョン番号と一致した場合だけ Edits を適用し、一致しなければ全体を破棄する。
    本体が Edits を新しい内容に合わせて書き換えることはしない
  - Edits は先頭から順に適用する。各編集の範囲は、同じ列の中で直前の編集までを適用した後のテキストの位置で数える
    （逐次の数え方。LSP の textDocument/didChange の contentChanges と同じ）。
    先頭の編集は BaseVersion の時点のテキストの位置で数える。
    このため、範囲の重なりという状態は生じない
  - いずれかの編集の範囲がその時点のテキストの外を指すか、UTF-8 の文字の途中を指すか、終わりが始まりより前にある場合、
    本体はトランザクション全体を破棄する。一部の編集だけを適用することは無い
  - Edits が 1 つ以上なら、適用に成功するとその数に関わらずバージョン番号は 1 増える。
    Edits が空なら、テキストを何も変えず、バージョン番号も増えない（buffer/edit では result の Applied が false になる）

buffer/change の Edits も同じ数え方で書く（BufferChangeParams）。
このため、本体は適用したトランザクションの Edits を、そのまま他の拡張機能へ送れる。

- `baseVersion`（`Version`）: 編集を計算するもとにしたバッファのバージョン番号である。
- `edits`（`[]Edit`）: 適用する編集の列である。位置は逐次の数え方で書く。

#### `CommandExecuteParams`

command/execute の params である。
本体は、利用者がコマンドを呼んだときに送る。
応答を待つかどうかと期限は、キー入力ごとの問い合わせと同じに扱ってよい。

- `buffer`（`BufferID`）
- `version`（`Version`）: 問い合わせた時点のバージョン番号である。
- `id`（Go では `ID`、`string`）: 宣言ファイルの contributes.commands に書いたコマンドの ID である。
- `cursor`（`Position`）: 問い合わせた時点のカーソル位置である。
- `count`（`int`）: 回数である。0 は省略を表す。
- `args`（`json.RawMessage`、省ける）: コマンドの引数である。無ければ省く。
  コマンドラインから引数を付けて呼んだとき（:acp.prompt 説明して）は {"text":"説明して"}、
  キーで呼んで後に 1 文字を取ったときは {"char":"x"} である（`vi-imitation --docs extensions キー入力ごとの問い合わせ`）。
- `sync`（`bool`、省ける）: 本体がマクロかドットリピートを再生していることを表す。
  true なら、拡張機能は結果がそろうまで応答を返さず、編集を応答の Transaction で、カーソルの移動を応答の Open で返す。
  後から buffer/edit で届けた編集は、再生の次の操作でバージョン番号が進んだ後に届いて破棄されるためである。
  再生の結果を変えない表示（popup/show、message/show）は、true でも後から届けてよい。
  ポップアップを開くコマンドは、開いてから応答する。宣言ファイルの opens に window を書いたコマンド（OpensWindow（window）。API 0.56.0 から）と、
  本体の :help が呼ぶ finder.help では、再生中でなくても true にする（窓が出るまでに打ったキーを、窓へ渡すため）。
- `windowToken`（`string`、省ける）: このコマンドの窓か入力の問いの番号札である（API 0.56.0 で足した）。宣言ファイルに opens を書いた
  コマンド（OpensWindow（window）、OpensInput（input））を、再生中でないときに頼むと入る。ほかでは空である。
  拡張機能は、このコマンドの窓を開く popup/open か pane/open か、問いを出す input/ask の WindowToken に、受け取った値をそのまま入れる。
  空なら空のまま入れてよい。
  値の形は決まっていない。本体は、頼むたびに違う値にし、同じ値を使い回さない。
- `withheld`（`bool`、省ける）: 本体が Buffer を不正な UTF-8 か大きすぎるために拡張機能へ送っていない（[BufferOpenParams]）ことを表す。
  拡張機能は Buffer の複製を持っていないが、バッファを使わないコマンド（デバッグの再開など）は実行できる。
  バッファを使うコマンドは、OK を false で返す。本体は、送っていないために使えないことを利用者へ知らせる。
  ext/server は、true のとき、ハンドラーへ複製の代わりに nil を渡す。

#### `CommandExecuteResult`

command/execute の result である。

- `ok`（Go では `OK`、`bool`）: コマンドが成り立ったかどうかである。false なら操作は失敗し、本体はバッファを変えない。
- `transaction`（`*Transaction`、省ける）: コマンドの編集である。編集しないコマンドでは省く。
  本体は、BaseVersion が現在のバージョン番号と一致した場合だけ適用する。
  編集を buffer/edit でなく応答で返すのは、本体が応答を待っている間に buffer/edit を処理できないからである。
- `open`（`*EditorOpenParams`、省ける）: カーソルの移動である。形は editor/open の params と同じで、本体は Transaction を適用した後に移動する。
  主に params の Sync が true のときに、後から editor/open で送る代わりに使う。移動しなければ省く。
  Open.Version を指定するなら、Transaction を適用した後のバージョン番号で書く。
  本体は、Open が EditorOpenParams.Validate を通らなければ、操作を失敗として扱う。

#### `EditorOpenParams`

editor/open の params である。
ファイルかバッファを開き、カーソルを指定の位置へ動かす。
command/execute の result の Open も同じ形である。

本体は、既に開いているファイルなら新しく開かずにそのバッファを使う。
要求した拡張機能がそのバッファの複製を持っていなければ、応答より先にその拡張機能へ buffer/open を送る。
拡張機能の側では、応答を受け取った時点で複製がまだできていないことがあるので、
ext/server の WaitBuffer で、応答のバージョン番号以降の複製ができるまで待ってから読む。

- `path`（`string`、省ける）: 開くファイルの絶対パスである。Buffer とどちらか一方を指定する。
- `buffer`（`*BufferID`、省ける）: 開いているバッファの番号である。Path とどちらか一方を指定する。
- `position`（`*Position`、省ける）: カーソルの移動先である。省くとカーソルを動かさない。
- `version`（`*Version`、省ける）: Position を計算するもとにしたバージョン番号である。
  指定すると、現在のバージョン番号と一致したときだけカーソルを動かす（バッファは一致しなくても開く）。
  まだ開いていないファイルでは使わない。
- `focus`（`bool`、省ける）: true ならそのバッファをカーソルのあるバッファにする。false なら開くだけでカーソルを移さない。
- `peek`（`bool`、省ける）: 開かずに「ポップアップで見る」ことを表す。
  本体は、Path か Buffer の行の抜粋を、編集を禁止したファイルでないバッファとして、
  問い合わせを始めた client のカーソルの近くのポップアップに出す。Position は省けない。Focus は読まない。
  抜粋にする行は、PeekRange があればその範囲の行、無ければ Position の行の 3 行前から 20 行である。
  抜粋のポップアップを :tabopen でタブへ広げると、本物のファイルを開いて Position へ移る。
  応答の Buffer は抜粋のバッファの番号、Moved は false である。
- `peekRange`（`*Range`、省ける）: Peek のときに抜粋にする、定義の範囲である（API 0.55.0 から）。Peek が false なら読まない。
  Position は定義の名前の位置、PeekRange は定義の全体（関数なら、宣言から本体の終わりまで）を指す。
  名前の部分だけの範囲しか分からないときは省く。
  本体は、範囲の最初の行から最後の行までを、行の全体で抜粋にする。End が行の先頭（Byte が 0）なら、その行は含めない。
  ファイルの末尾を越える End は、末尾までにする。
  次のどれかなら、PeekRange を省いたときと同じ抜粋にする。
    - 範囲が Position を含まない（End が Start より前のときと、空の範囲を含む）
    - 開いているバッファで、Version が現在のバージョン番号と一致しない
    - 開いているバッファに保存していない変更があり、Version が無い
  API 0.54.0 までの本体は PeekRange を読まずに捨てる。拡張機能は、本体のバージョンを比べずに付けてよい。
- `tab`（`bool`、省ける）: Focus が false のときも、開いたバッファをタブにすることを表す（API 0.38.0 から）。
  本体は、Focus が true のときと同じ client の、カーソルのあるタブの右にタブを足し、カーソルとフォーカスは動かさない。
  既にどれかの client のタブになっているバッファは、タブを動かさずにそのバッファを返す。
  画面に出さないバッファ（Tab を付けずに Focus を false にして開いたもの）は、タブにする。
  Focus が true のときと Peek のときは読まない。
  続けて開いたタブは、どれもカーソルのあるタブのすぐ右に入るので、後に開いたものほど左に並ぶ。
  複数のファイルを、カーソルのあるタブの右に順に並べたいときは、逆の順に開く。
  API 0.37.0 までの本体は Tab を読まずに捨て、まだ開いていないファイルを画面に出さないバッファにする。
  拡張機能は initialize の apiVersion を VersionLess で 0.38.0 と比べ、古い本体では送らないなどに代える。
- `leavePane`（`bool`、省ける）: 分割したペインの部品の中で打った contributes.popupKeys のキー（view/key と view/keySync）への応答として
  開いたときに、端末多重化ソフトのフォーカスを部品のペインから元の client（開いたタブの client）のペインへ移すことを表す
  （API 0.42.0 から）。一覧と木の項目を選んだ後（view/select）の editor/open と同じ扱いにする。
  本体が移すのは、次のすべてを満たすときだけである。満たさなければ、タブは開くがフォーカスは部品のペインに残す。
    - その拡張機能への最後の操作が、分割したペインの部品の client で打った popupKeys のキーである
      （中央のポップアップと、編集の client の画面の中の浮かべた窓のキーでは移さない）
    - キーの後の、その拡張機能からの最初の editor/open である（2 つ目からは移さない）
    - キーの後に、利用者がどの client でもキーを打っていない（マクロの再生の中の続きのキーは数えない）
    - キーから 1 秒（仮）の内に届いた
    - 端末多重化ソフトのアクティブなペインが、まだ部品のペインである
    - Focus が true で、そのキーを打った client のタブに開いた（別の client のタブのバッファなら、LeavePane に依らず
      今までどおり、その client のタブを替えて、その client のペインへフォーカスを移す）
  本体は、その editor/open がキーへの応答かを見分けない。上の条件を満たせば、キーと関係の無い理由（コマンドの応答、
  時間のかかる処理の後など）で送った editor/open でも移す。拡張機能は、popupKeys のキーへの応答の editor/open にだけ付ける。
  開く処理の共通の関数でいつも付けると、利用者がペインで別のキーを打った直後に裏で開いたファイルへ、フォーカスを奪う。
  Focus が false のときと Peek のときは読まない。一覧と木の項目を選んだ後の editor/open は、LeavePane が無くても今までどおり移す。
  端末多重化ソフトの外と、ポップアップの中の client では何もしない。command/execute の結果の Open では読まない。
  API 0.41.0 までの本体は LeavePane を読まずに捨て、フォーカスは部品のペインに残る。

#### `CompletionRequestParams`

completion/request の params である。

- `buffer`（`BufferID`）
- `version`（`Version`）: 問い合わせた時点のバッファのバージョン番号である。
  本体は、答えの候補の範囲（CompletionItem の Start と End）と追加の編集（CompletionItem.Edits）を、この版の中身の位置として覚え、
  確定の時点までの編集でずらしてから当てる。
- `position`（`Position`）: カーソルの位置である。
- `seq`（`uint64`）: 本体が補完の問い合わせごとに 1 から増やす番号である。本体は、最後に送った Seq の答えだけを使う。
  同じ拡張機能へ送る completion/request の間で重ならない（client が違っても、同じバッファへの問い合わせで同じ値を使わない）。
  拡張機能は、答えた候補を Seq と一緒に覚え、completion/resolve の Seq と CompletionItem.ID で引く。
- `trigger`（`CompletionTrigger`）: 問い合わせた契機である。

#### `CompletionTrigger`

completion/request を送った契機である。

- `kind`（`CompletionTriggerKind`）
- `character`（`string`、省ける）: Kind が CompletionTriggerCharacter（character） のときの、カーソルの直前の文字（1 文字）である。ほかの種類では省く。

#### `CompletionTriggerKind`

JSON の文字列である。

completion/request を送った契機の種類である。
拡張機能は、知らない種類を CompletionInvoked（invoked） と同じに扱う（後の版で種類が増えても、問い合わせに答えられるようにするため）。

- `"invoked"`（CompletionInvoked）: カーソルの前が語の文字（文字、数字、_）のときに打った（貼り付けを含む）か、
  一覧を出していないときの <C-@> で、カーソルの前に依らずに求めたことを表す（LSP の Invoked）。
- `"character"`（CompletionTriggerCharacter）: カーソルの前が語の文字でも空白でもない文字（.、( など）になったことを表す。
  その文字は CompletionTrigger.Character にある。言語サーバーへ送るかは、拡張機能が言語サーバーの triggerCharacters で決める。
  送らないときは、OK を true にして Items を空にして答える。
- `"incomplete"`（CompletionTriggerIncomplete）: 前の答えが「候補は途中まで」（CompletionRequestResult.Incomplete）で、
  カーソルの位置へ語の文字を打ち足したことを表す（LSP の TriggerForIncompleteCompletions）。

#### `CompletionRequestResult`

completion/request の result である。

- `ok`（Go では `OK`、`bool`）: 候補を求められたかである。求められなかった（提供者が補完を持たない、写しの版が params の Version と違う、
  言語サーバーが失敗した）なら false にする。本体は、false の答えでは一覧を出さない。
  候補が 0 件のときは、OK を true にして Items を空にする。
- `incomplete`（`bool`、省ける）: 真なら「候補は途中まで」である（LSP の isIncomplete）。本体は、中身が変わるたびに問い合わせ直し、
  次の答えが届くまでは、この答えを今の打った語で絞り込んで出す。偽（「候補はすべて」）なら、本体はカーソルの位置へ語の文字を
  打ち足すだけの間は問い合わせ直さず、この答えを絞り込んで出す。
- `items`（`[]CompletionItem`、省ける）: 候補である。並べた順に出す（本体は、打った語に前方一致する候補を先にするほかは、並びを変えない）。
  本体は、CompletionItem.Validate を通らない候補をログに残して捨て、残りを使う。
  本体が持つ候補は MaxCompletionItems（1000） 個までで、それより多い答えは先頭の MaxCompletionItems（1000） 個を使い、Incomplete が偽でも
  「候補は途中まで」として扱う（中身が変わるたびに問い合わせ直し、残りの候補が届くようにする）。
  数千個になりうる言語サーバーの答えは、拡張機能が、打った語で MatchCompletion の照合をして絞り込み、残りが MaxCompletionItems（1000） 個を
  超えたら先頭の MaxCompletionItems（1000） 個を Incomplete を真にして答える。

#### `CompletionItem`

インサートモードの補完の候補 1 つである。言語に依らない形で、LSP の型は拡張機能の中に閉じる。

範囲（Start と End）は、問い合わせの Position の行（カーソルの行）の中の、行の先頭から数えたバイトの位置である
（Position.Byte と同じ数え方。行をまたぐ範囲は表せない）。問い合わせた時点の版（CompletionRequestParams.Version）の中身を指す。
確定すると、本体は、[Start, End) を Insert() で置き換え、カーソルを入れた文字列の後ろに置く。
カーソルより前の部分は <BS> で、後ろの部分は <Del> で消してから入れた文字列のキーを打つ形で入れる（マクロとドットリピートの記録も
その列になる）。

一覧の 1 行は、Label、そのすぐ後ろに空白なしで LabelDetail、1 列空けて Description、1 列空けて Kind の順に並ぶ
（幅が足りなければ Kind、Description の順に省く）。本体は、一覧で選んでいた候補を、Label、LabelDetail、Description、Insert() の
4 つが同じ候補として、絞り込みの後と次の答えの後も選んだままにする。

- `id`（Go では `ID`、`string`、省ける）: 拡張機能が決める、この候補の名前である。completion/resolve の CompletionResolveParams.ID で使う。
  同じ答えの中で重ならないようにする。Resolve が真なら空にしない。
  別の答え（問い直しの後の答え）では、同じ ID が別の候補を指しうる。本体は、解決の答えを、候補を受け取った問い合わせの Seq と ID の
  組で覚え、ID だけで引かない。
- `label`（`string`）: 一覧に出す名前である。空にせず、改行を含めない。
- `labelDetail`（`string`、省ける）: 名前のすぐ後ろに空白なしで、名前より目立たない色で出す補足である（引数の形 "(s string)" など。
  LSP の labelDetails.detail）。省ける。改行を含めない。
- `description`（`string`、省ける）: 補足の欄に名前より目立たない色で出す短い補足である（import 先 "math/rand"、完全な名前など。
  LSP の labelDetails.description）。省ける。改行を含めない。長い説明（型の全体など）はここに入れず、解決の説明に入れる。
- `filter`（`string`、省ける）: 打った語と照合する絞り込みの文字列である（MatchCompletion の filter。LSP の filterText）。空なら Label を使う。
- `text`（`string`、省ける）: 確定したときに入れる文字列である。空なら Label を入れる。改行を含めてよく、本体は改行をそのまま入れて字下げを足さない。
  タブ文字の他の制御文字は捨てる。Snippet が偽なら、スニペットの書式（$1 など）を解釈せずにそのまま入れる。
  空の文字列を入れる（範囲を消すだけの）候補は表せない（空の Text は「Label を入れる」と同じになる）。
  解決（completion/resolve）で変わらない。
- `snippet`（`bool`、省ける）: Insert() が、スニペットの書式（VS Code と LSP 3.17 のスニペットの構文）の本文であることを表す（API 0.51.0 で足した）。省ける。真なら、本体は、確定したときに、設定のスニペットと同じく本文を展開して入れ、2 行目以降を確定した行の
  字下げに合わせ、最初の入力位置（$1 など）へカーソルを置き、<Tab> と <S-Tab> で入力位置を移れるようにする。
  知らない名前の変数（SCSS の mixin の引数の $a など）は、LSP 3.17 のとおり名前を入れて読む。
  本体が読めない本文（閉じていない ${、TM_FILENAME などの値の決まった変数、変換、展開すると大きすぎるもの）の候補も一覧には出し、
  確定したら、何も入れずに理由を知らせる。
  0.50.0 までの本体はこれを読まずに捨て、本文を $1 などのまま入れるので、拡張機能は、initialize の apiVersion を VersionLess で比べ、
  古い本体にはスニペットの候補を送らない。
- `start`（`int`）: Start と End は、確定したときに Text で置き換える範囲 [Start, End) である。
  Start <= カーソルの Byte <= End で、両端は UTF-8 の文字の境目にあり、Snippet が偽なら、範囲は空白とタブ文字を含まない
  （字下げの幅で消す <BS> が働かないようにするため。スニペットは文字の数で消すので、含んでよい）。
  Start からカーソルまでの文字が、打った語として MatchCompletion で照合される。
  一覧は、出す候補の Start の最小の文字の列から並べる。
  解決で変わらない。
- `end`（`int`）
- `kind`（`string`、省ける）: 候補の種類の名前（CompletionKindFunction（function） の "function"、CompletionKindEnumMember（enumMember） の "enumMember" など。
  綴りは CompletionKinds の表）である。省ける。一覧の右の欄に出す。改行を含めない。
- `resolve`（`bool`、省ける）: completion/resolve で説明か追加の編集を得られうるなら真である。
  本体は、偽の候補には completion/resolve を送らない（説明は無く、追加の編集は Edits のまま）。
  真の候補は、一覧で選んだ時点で送り、解決の答えが届く前に確定したら答えを 100 ms（仮）まで待つ。
- `edits`（`[]Edit`、省ける）: 確定したときに、候補の挿入と一緒に当てる追加の編集（import 文の自動追加など。LSP の additionalTextEdits）である。省ける。
  位置の数え方は、Transaction.Edits の逐次の数え方と違う。どの編集の位置も、問い合わせた時点の版
  （CompletionRequestParams.Version）の中身を指し、行をまたいでよい。編集どうしと置き換える範囲 [Start, End) を重ねず、
  開始の位置の降順、同じ始まりなら終わりの位置の降順（空でない範囲を先、挿入を後）に並べる（SortCompletionEdits で並べられる）。
  Validate がこれを確かめる。
  置き換える範囲が空（Start == End）のときは、その位置への挿入も置き換える範囲と重なるとして弾かれる（空の行の先頭で <C-@> を打ち、
  言語サーバーがファイルの先頭への import を返したときなど）。本体は空の範囲の位置にある点を挿入の後ろへずらすので、弾かないと
  import が候補の後ろに入るためである。拡張機能は、そうした候補の Edits を空にし、EditsDropped を真にする。
  本体は、確定の時点までの編集でずらしてから当て、ずらせないか、置き換える範囲と重なるか、バッファの外を指せば、
  1 つも当てずに候補だけを入れる。候補の挿入と同じアンドゥの単位に入り、マクロとドットリピートには記録しない。
  解決の答えが CompletionResolveResult.Edits を持てば、そちらに替わる。
- `editsDropped`（`bool`、省ける）: 拡張機能が、言語サーバーの返した追加の編集を、検査（ValidateCompletionEdits）を通らないなどの理由で捨てたことを
  表す（捨てた後の Edits は空にする）。省ける。本体は、この候補を確定したとき、確定の時点で追加の編集を当てられなかったときと同じ
  「追加の編集を当てられなかった」の知らせを出す。
  解決の答えが CompletionResolveResult.Edits を持てば、そちらの CompletionResolveResult.EditsDropped に替わる。

#### `CompletionResolveParams`

completion/resolve の params である。

- `buffer`（`BufferID`）
- `version`（`Version`）: 解決を送った時点のバッファのバージョン番号である（候補を受け取った問い合わせの版とは限らない）。
  答えの Edits は、この版の中身の位置で数える。拡張機能は、写しの版がこれと違えば OK を false で答える
  （ext/server の口は、ハンドラーを呼ばずにそう答える）。
- `seq`（`uint64`）: 候補を受け取った completion/request の Seq である。本体は、途中までの答えの後に前の答えの候補を出し続けるので、
  最後の問い合わせより古い Seq の候補の解決を求めることがある。同じバッファで複数の client が打つときは、別の client の問い合わせの
  後に、自分が受け取った Seq の解決を求める。拡張機能は、答えをいくつ覚えるかを自分で決め、覚えていない Seq には OK を false で
  答えてよい（本体は、解決できなかった候補として扱う）。LSP の拡張機能が覚える数は、基本設計 6.3 の 2/2 の「LSP の拡張機能の補完とシグネチャの応答」にある。
- `id`（Go では `ID`、`string`）: 解決する候補の CompletionItem.ID である。

#### `CompletionResolveResult`

completion/resolve の result である。

解決で変わるのは、説明（Documentation、Format）と追加の編集（Edits）だけである。候補の名前、補足、入れる文字列（Text）、
置き換える範囲（Start、End）は変わらない。言語サーバーが解決の答えで入れる文字列や範囲を変えてきても、拡張機能は本体へ送らない
（本体は、記録した文字列と入れる文字列を食い違わせないため、一覧のときのものを入れる）。

- `ok`（Go では `OK`、`bool`）: 解決できたかである。false なら、本体は説明を出さず、追加の編集は一覧の候補の Edits のままにする。
- `documentation`（`string`、省ける）: 説明の本文である。空なら説明は無い。本体は、一覧の横の窓に、ホバーと同じ整え方
  （Markdown ならコードの囲みの行を除き、コードの外のエスケープと文字参照を解く。長い行は窓の幅で空白の位置で折り返す）で出す。
- `format`（`PopupFormat`、省ける）: Documentation の形式（popup/show と同じ PopupPlainText（plaintext） か PopupMarkdown（markdown））である。空なら PopupPlainText（plaintext） として扱う。
- `edits`（`*[]Edit`、省ける）: 追加の編集である。どの編集の位置も params の Version の中身を指し、数え方と並べ方は CompletionItem.Edits と同じである
  （ValidateCompletionEdits）。
  本体の読み方は次の 3 通りである。
    - 欄が無い（Go では Edits が nil）: 一覧の候補の Edits のまま使う
    - null（"edits": null）: 欄が無いのと同じに読む
    - 空の配列（"edits": []）: 追加の編集を当てない（一覧の候補の Edits も当てない）
  Go で空の配列にするときは NoCompletionEdits() を使う。nil のスライスへのポインタ（var eds []Edit; r.Edits = &eds）は、
  encoding/json が null に書くので、空の配列でなく「一覧のまま」になる。
  LSP の拡張機能は、言語サーバーの解決の答えの additionalTextEdits の「欄が無い」と「[]」を区別して読み（LSP の側の型もポインタか
  json.RawMessage にする）、前者なら Edits を省き、後者なら NoCompletionEdits() にする。
  置き換える範囲との重なりは、本体が確定の時点の位置にずらしてから確かめる。
- `editsDropped`（`bool`、省ける）: 拡張機能が、解決の答えの追加の編集を捨てたことを表す（CompletionItem.EditsDropped と同じ。捨てたときは
  Edits を NoCompletionEdits() にする）。省ける。

#### `PopupFormat`

JSON の文字列である。

popup/show の本文の形式である。

- `"plaintext"`（PopupPlainText）
- `"markdown"`（PopupMarkdown）: Markdown である。popup/show の本文では、本体はコードの囲みの行を除き、コードの外のエスケープ（`\_` など）と
  文字参照（`&nbsp;` など）を解き、強調や見出しなど他の記法はそのまま出す。表示の部品（ViewComponent.Format）では、囲みの行だけを除く。

#### `ConsoleCompleteParams`

console/complete の params である。

- `view`（`ViewID`）
- `child`（`string`、省ける）: 切り替えの部品（ViewSwitcher（switcher））の子の ViewConsole（console） なら、その子の ID である。ほかの部品では省く。
- `text`（`string`）: 入力の行の中身である（前置き Prompt を含めない。改行を含まない）。
- `cursor`（`int`）: 入力の行のカーソルの位置（Text の中のバイトの位置。0 から len(Text)）である。
- `seq`（`uint64`）: その部品の補完の問い合わせごとに 1 から 1 ずつ増やす番号である（切り替えの部品の子では子ごとに数える）。
  本体は、最後に送った Seq の答えだけを使う。拡張機能は、古い Seq の計算を捨ててよい。

#### `ViewID`

JSON の整数である。

本体が開いたポップアップに付けた番号である。本体の中で一意で、使い回さない。0 は使わない。


#### `ConsoleCompleteResult`

console/complete の result である。

- `ok`（Go では `OK`、`bool`）: 候補を求められたかである。求められなかった（デバッグのセッションが無い、問い合わせ先が失敗した）なら false にする。
  本体は、false の答えでは一覧を出さない。候補が 0 件のときは、OK を true にして Items を空にする。
- `items`（`[]ConsoleCompletionItem`、省ける）: 候補である。並べた順に出す。本体は Validate を通らない候補を捨てて、残りを出す。

#### `ConsoleCompletionItem`

入力の行の補完の候補 1 つである。

- `label`（`string`）: 一覧に出す文字列である。改行を含めない。
- `text`（`string`、省ける）: 選んだときに入れる文字列である。空なら Label を入れる。本体は、改行を空白に替え、タブ文字の他の制御文字を捨てて入れる
  （入力の行の貼り付けと同じ）。
- `start`（`int`）: Start と End は、選んだときに Text で置き換える、問い合わせの Text の中のバイトの範囲 [Start, End) である。
  Start は Cursor 以下にする。カーソルの前の語の一部だけを置き換えるなら、その語の始まりを Start に、Cursor を End にする。
  一覧は Start の文字の列から並べ、Text の [Start, Cursor) に当たる候補の先頭を色で示す。
- `end`（`int`）
- `kind`（`string`、省ける）: 候補の種類（DAP の CompletionItemType の "function"、"variable" など）である。省ける。一覧の項目の右に出す。改行を含めない。

#### `DebugStartParams`

debug/start と debug/run の params である。

- `fileType`（`string`、省ける）: 提供者を選ぶためのファイルの種類（python など）である。省くと、ファイルの種類の決まらないバッファと同じ選び方をする。
- `configuration`（`json.RawMessage`）: 構成の JSON のオブジェクトである。設定の configurations の項目と同じ形で、name、type、request と、
  アダプターへ渡す引数を同じ階層に書く。name と type は空でない文字列、request は launch か attach にする。
  値は書いてあるとおりに使い、文字列の中の ${…} を展開しない。

#### `DebugStartResult`

debug/start と debug/run の result である。

- `ok`（Go では `OK`、`bool`）: 始める依頼を受け付けたかである。デバッグ対象が動き出したことは表さない。
- `reason`（`string`、省ける）: OK が false のときの理由である。利用者に見せてよい文である。

#### `InitializeParams`

initialize の params である。

- `apiVersion`（Go では `APIVersion`、`string`）: 本体が実装している拡張機能 API のバージョンである。
- `settings`（`json.RawMessage`、省ける）: 利用者の設定ファイルのうち、この拡張機能に向けた部分である。
  形は拡張機能ごとに決まるので、本体は解釈せずに JSON のまま渡す。設定が無ければ省く。
- `noBufferSync`（`bool`、省ける）: 宣言ファイルの noBufferSync（Manifest.NoBufferSync）のとおり、本体がこの拡張機能へバッファの同期を送らないことを表す
  （API 0.16.0 で足した）。ext/server は、true なら WaitBuffer をすぐ誤りで返す（待っても buffer/open が届かないため）。

#### `InitializeResult`

initialize の result である。

- `apiVersion`（Go では `APIVersion`、`string`）: 拡張機能が前提にした拡張機能 API のバージョンである。
  本体のバージョンと食い違った場合の扱いは未決である。本体は、古い拡張機能が返せない項目
  （BufferWillSaveResult の Formatted）の扱いだけを、この値で決める。

#### `InputChangeParams`

input/change の params である。

- `view`（`ViewID`）
- `text`（`string`）: 変わった後の入力の行の中身である。
- `seq`（`uint64`、省ける）: そのポップアップの入力の行が変わるたびに 1 から 1 ずつ増やす番号である（API 0.9.0 で足した）。
  ViewFinder（finder） の拡張機能は、この入力への一覧を view/update の Seq に同じ値を入れて返す。
  本体は、前の入力への一覧が届いていなくても次の input/change を送るので、拡張機能は古い入力への計算を捨ててよい。
  切り替えの部品の子では、子ごとに数える。
- `child`（`string`、省ける）: 切り替えの部品（ViewSwitcher（switcher））の中の知らせなら、その子の ID である。ほかの部品では省く（API 0.23.0 で足した）。

#### `MotionResolveParams`

motion/resolve の params である。
キー入力ごとに結果が要る問い合わせで、本体は期限付きで応答を待つ。

- `buffer`（`BufferID`）
- `version`（`Version`）: 問い合わせた時点のバージョン番号である。
- `id`（Go では `ID`、`string`）: 宣言ファイルの contributes.motions に書いたモーションの ID である。
- `cursor`（`Position`）: 問い合わせた時点のカーソル位置である。
- `count`（`int`）: 回数である。0 は省略を表す。
- `args`（`json.RawMessage`、省ける）: 操作の引数である。無ければ省く。

#### `MotionResolveResult`

motion/resolve の result である。

- `ok`（Go では `OK`、`bool`）: 移動先が見つかったかどうかである。false なら操作は失敗する。
- `version`（`Version`）: 計算のもとにしたバージョン番号である。
  本体は、現在のバージョン番号と一致しなければ結果を破棄する。
- `position`（`Position`）: 移動先の位置である。
- `linewise`（`bool`、省ける）: オペレーターと組み合わせたときに行単位で扱うかどうかである（Vim の j や G）。
  false（省略を含む）なら文字単位で扱う。
- `inclusive`（`bool`、省ける）: 文字単位で扱うときに、移動先の文字を範囲に含めるかどうかである（Vim の e や f）。
  false（省略を含む）なら含めない（exclusive）。Linewise が true なら読まない。

#### `OperatorApplyParams`

operator/apply の params である。
キー入力ごとに結果が要る問い合わせで、本体は期限付きで応答を待つ。

- `buffer`（`BufferID`）
- `version`（`Version`）: 問い合わせた時点のバージョン番号である。
- `id`（Go では `ID`、`string`）: 宣言ファイルの contributes.operators に書いたオペレーターの ID である。
- `range`（`Range`）: オペレーターを適用する範囲である。
- `count`（`int`）: 回数である。0 は省略を表す。
- `args`（`json.RawMessage`、省ける）: 操作の引数である。無ければ省く。

#### `OperatorApplyResult`

operator/apply の result である。

- `ok`（Go では `OK`、`bool`）: オペレーターが編集を返したかどうかである。false なら操作は失敗し、本体はバッファを変えない。
- `transaction`（`Transaction`）: オペレーターの編集である。
  本体は、BaseVersion が現在のバージョン番号と一致した場合だけ適用する。

#### `PingParams`

ping の params である。中身は無い。

項目は無い（`{}`）。

#### `PingResult`

ping の result である。中身は無い。

項目は無い（`{}`）。

#### `ProviderInvokeParams`

provider/invoke の params である。
項目の意味は、Operation と Range を除いて CommandExecuteParams と同じである。

- `operation`（`Operation`）: 問い合わせる本体の操作である。提供者が provides で名乗ったものに限る。
- `buffer`（`BufferID`）
- `version`（`Version`）: 問い合わせた時点のバージョン番号である。
- `cursor`（`Position`）: 問い合わせた時点のカーソル位置である。
- `range`（`*Range`、省ける）: 範囲を取る操作（gq{モーション} の OpFormat（format）、ビジュアルモードの OpDebugEvaluate（debug.evaluate） と OpDebugWatch（debug.watch））の範囲である。
  範囲の無い呼び出しでは省く。
- `count`（`int`）: 回数である。0 は省略を表す。
- `args`（`json.RawMessage`、省ける）: 操作の引数である。無ければ省く。形は `vi-imitation --docs extensions Operation` にある（{"peek":true}、{"text":"..."}）。
- `sync`（`bool`、省ける）: CommandExecuteParams.Sync と同じく、本体がマクロかドットリピートを再生していることを表す。
  一覧の操作（OpReferences（references）、OpDocumentSymbols（documentSymbols）、OpWorkspaceSymbols（workspaceSymbols））では、API 0.58.0 から、再生中でなくても true にする。
  窓が出るまでに打ったキーを、一覧の窓へ渡すためである。提供者は、窓を popup/open で開いてから応答する（OpensWindow（window） の取り決めと
  同じ）。候補が 1 つなら、窓を開かずに、移動先を応答の Open で返してよい。本体は、残したキーを捨てて移る。
- `windowToken`（`string`、省ける）: CommandExecuteParams.WindowToken と同じ、一覧の窓の番号札である（API 0.58.0 で足した）。
  一覧の操作を、再生中でないときに頼むと入る。ほかでは空である。提供者は、一覧を開く popup/open の WindowToken に入れる。
- `withheld`（`bool`、省ける）: CommandExecuteParams.Withheld と同じく、本体が Buffer を拡張機能へ送っていないことを表す。
  デバッグの続行のように、バッファを使わない操作はそのまま行える。

#### `ProviderInvokeResult`

Go の型は `CommandExecuteResult` である。

provider/invoke の result である。形と扱いは command/execute の result と同じである。


#### `ShutdownParams`

shutdown の params である。中身は無い。

拡張機能は、shutdown を受け取ったら、自分が起動した子プロセス（言語サーバー、デバッグアダプター、デバッグ対象など）を
正しい手順（LSP の shutdown と exit、DAP の disconnect など）で終わらせてから、自分も終了する。
本体は shutdown を送った後、その拡張機能へ問い合わせと生存確認を送らない。
期限（本体の設定。仮の値）までに終わらなければ、本体はプロセスグループへ SIGTERM を送り、
さらに期限を過ぎたら SIGKILL を送る。
拡張機能は、終わるまでの間に本体へ通知を送ってよいが、本体がそれを処理する保証は無い。

項目は無い（`{}`）。

#### `SignatureHelpParams`

signatureHelp/request の params である。

- `buffer`（`BufferID`）
- `version`（`Version`）: 問い合わせた時点のバッファのバージョン番号である。
- `position`（`Position`）: カーソルの位置である。
- `seq`（`uint64`）: 本体がシグネチャの問い合わせごとに 1 から増やす番号である。本体は、最後に送った Seq の答えだけを使う
  （送った後に中身が変わっていても出し、カーソルの行が替わった後に届いた答えは捨てる）。拡張機能は使わなくてよい。
- `trigger`（`SignatureHelpTrigger`）: 問い合わせた契機である。

#### `SignatureHelpTrigger`

signatureHelp/request を送った契機である。

- `kind`（`SignatureHelpTriggerKind`）
- `character`（`string`、省ける）: Kind が SignatureHelpTriggerCharacter（character） か SignatureHelpRetrigger（retrigger） のときの、カーソルの直前に打った文字（1 文字）である。
  無ければ省く。

#### `SignatureHelpTriggerKind`

JSON の文字列である。

signatureHelp/request を送った契機の種類である。
拡張機能は、知らない種類を SignatureHelpInvoked（invoked） と同じに扱う。

- `"character"`（SignatureHelpTriggerCharacter）: シグネチャを出していないときに、カーソルの前が語の文字でも空白でもない文字になったことを表す。
  その文字は SignatureHelpTrigger.Character にある。拡張機能は、言語サーバーの signatureHelpProvider の triggerCharacters に
  その文字があるときだけ言語サーバーへ送り、無ければ OK を true にして Label を空にして答える。
- `"retrigger"`（SignatureHelpRetrigger）: シグネチャを出している間に、中身かカーソルが変わったことを表す（LSP の isRetrigger）。
  打った文字があれば SignatureHelpTrigger.Character にある（カーソルだけが動いたときは空）。
- `"invoked"`（SignatureHelpInvoked）: 利用者が求めたことを表す（LSP の Invoked。0.43.0 の本体は送らない）。

#### `SignatureHelpResult`

signatureHelp/request の result である。
OK が false か Label が空なら、本体はシグネチャの窓を閉じる。

- `ok`（Go では `OK`、`bool`）: シグネチャを求められたかである。
- `label`（`string`、省ける）: 有効なシグネチャ（"func Println(a ...any) (n int, err error)" など）である。改行を含めない。
  本体は 1 行で出し、窓の幅で折り返す。
- `active`（`*SignatureParameter`、省ける）: いま入力している引数の、Label の中のバイトの範囲である。本体は popup.match の色を付ける。無ければ省く。
- `count`（`int`、省ける）: Count と Index は、シグネチャの数と、Label のシグネチャの 0 から数えた番号である。
  Count が 2 以上なら、本体は Index+1 と Count を "(2/3)" の形で右に添える。1 つなら省く。
- `index`（`int`、省ける）

#### `SignatureParameter`

シグネチャの Label の中の、1 つの引数のバイトの範囲 [Start, End) である。

- `start`（`int`）
- `end`（`int`）

#### `TextObjectResolveParams`

textObject/resolve の params である。
キー入力ごとに結果が要る問い合わせで、本体は期限付きで応答を待つ。

- `buffer`（`BufferID`）
- `version`（`Version`）: 問い合わせた時点のバージョン番号である。
- `id`（Go では `ID`、`string`）: 宣言ファイルの contributes.textObjects に書いたテキストオブジェクトの ID である。
- `cursor`（`Position`）: 問い合わせた時点のカーソル位置である。
- `count`（`int`）: 回数である。0 は省略を表す。
- `args`（`json.RawMessage`、省ける）: 操作の引数である。無ければ省く。
- `selection`（`*Range`、省ける）: 文字単位か行単位のビジュアルモードで問い合わせたときの、今の選択の範囲（半開区間）である。
  文字単位なら選択の始まりから最後の文字の直後まで（最後の文字が行末の後なら次の行の先頭まで）、
  行単位なら最初の行の先頭から最後の行の行末までである。
  文字単位で 1 文字だけを選んでいるとき（v を打った直後）と、ビジュアルモードでないとき（オペレーターの後）は省く。
  選択を広げるテキストオブジェクト（tree-sitter の an）は、これより真に大きい範囲を返し、ReplaceSelection を true にする。
  足したのは API 0.18.0 である。古い本体は送らないので、拡張機能は省かれた場合をカーソルからの問い合わせとして扱う。

#### `TextObjectResolveResult`

textObject/resolve の result である。

- `ok`（Go では `OK`、`bool`）: 範囲が見つかったかどうかである。false なら操作は失敗する。
- `version`（`Version`）: 計算のもとにしたバージョン番号である。
  本体は、現在のバージョン番号と一致しなければ結果を破棄する。
- `range`（`Range`）: テキストオブジェクトの範囲である。
- `linewise`（`bool`、省ける）: 範囲を行単位で扱うかどうかである（Vim の ip）。false（省略を含む）なら文字単位で扱う。
- `replaceSelection`（`bool`、省ける）: ビジュアルモードで、今の選択を Range で置き換えるかどうかである。
  true なら、本体は選択の両端を Range の両端にし（カーソルが選択の始まりの側にあれば始まりの側に置き）、
  Linewise なら行単位の、そうでなければ文字単位のビジュアルモードにする。
  false（省略を含む）なら、Vim の組み込みのテキストオブジェクトと同じく、選択の動く側の端から Range の終わりまで選択を広げる。
  オペレーターの後では読まない。足したのは API 0.18.0 である。古い本体は読まずに捨て、選択を広げる。

#### `ViewChildSelectParams`

view/childSelect の params である（API 0.23.0 で足した）。
利用者の操作（本体の操作 view.child-*、子の Key、見出しの行のクリック、popupKeys の子を切り替える action）で、
切り替えの部品の選ぶ子が替わったことを知らせる。拡張機能の view/update の Selected で替えたときは送らない。
拡張機能は、見えていない子の中身を作らずにおき、この知らせを受けてから作ってよい。

- `view`（`ViewID`）
- `child`（`string`）: 選んだ子の ID である。

#### `ViewClosedParams`

view/closed の params である。

- `view`（`ViewID`）

#### `ViewExpandParams`

view/expand の params である。
木の子を持つ項目（Children か HasChildren のある項目）を、利用者が <CR> で開いたか閉じたかを知らせる。

- `view`（`ViewID`）
- `item`（`string`）: 開閉した項目の ID である。
- `expanded`（`bool`）: 開いたなら true、閉じたなら false である。
- `child`（`string`、省ける）: 切り替えの部品（ViewSwitcher（switcher））の中の知らせなら、その子の ID である。ほかの部品では省く（API 0.23.0 で足した）。

#### `ViewKeyParams`

view/key の params である。

- `view`（`ViewID`）
- `id`（Go では `ID`、`string`）: 打ったキーの contributes.popupKeys の項目の ID である。
- `item`（`string`、省ける）: 一覧、木、ViewFinder（finder） ではカーソルの行の項目の ID、入力の行と ViewConsole（console） では入力の行の中身、テキストでは空である
  （テキストのカーソルの位置は Cursor で知らせる）。
- `input`（`string`、省ける）: ViewFinder（finder） の入力の行の中身である。他の部品では省く。
- `child`（`string`、省ける）: 切り替えの部品（ViewSwitcher（switcher））の中の知らせなら、キーを打ったときに出していた子の ID である。
  ほかの部品では省く（API 0.23.0 で足した）。
- `register`（`string`、省ける）: 利用者がキーの前に付けたレジスターの名前（"ac の "a"）である。付けなければ省く（API 0.25.0 で足した）。
  本体は、ノーマルモードで回数を付けずに " と名前だけを打った後のキーにだけ付ける。名前は FR-50 で使えるもの（a〜z、A〜Z、_）に限り、
  使えない名前を付けたキーは、本体が E354 をメッセージの行に出して view/key を送らない。
  拡張機能は、レジスターへ入れるキー（DAP のウォッチ式の c）では、これを register/set の Register に入れる。
- `origin`（`uint64`、省ける）: 本体がキーを打つたびに付ける番号である（API 0.25.0 で足した）。拡張機能は、このキーの結果として送る register/set の
  Origin に入れて返す。本体は、メッセージとホストのクリップボードを、このキーを打った client へ送る。
- `cursor`（`*Position`、省ける）: テキストの部品（ViewText（text））の中で打ったキーの、打った時点のカーソルの位置である（API 0.41.0 で足した）。
  部品の Highlights（Decoration の Range）と同じく、その中身の Text の行（0 から。Text を改行で分けた行）と、
  行の先頭からのバイト数で数える（全角の文字も UTF-8 のバイトで数える）。Format が markdown の部品は、本体がコードの囲みの行を
  除いて出すが、Cursor は除く前の Text の行で数える。ノーマルモードのカーソルは文字の先頭にあるので、行末では最後の文字の先頭、
  空の行では 0 である。
  元の Text に当たる行が無い所にカーソルがあるとき（markdown の部品で囲みの行しか無く、本体が置いた空の行。markdown の部品へ
  view/append で書き足した行）は省く（nil）。markdown でない部品では、view/append で書き足した行は、開いた中身に続けた行として数え、
  書き足した 1 行が ViewTextMaxLineBytes（4096） を超えて次の行へ送られたときと、古い行を捨てたときは、本体の行（server.TextLog の写しと同じ行）で数える。
  切り替えの部品（ViewSwitcher（switcher））の子がテキストのときも入れる。分割したペイン（pane/open）と、ポップアップ（popup/open）の区別は無い。
  一覧、木、入力の行、ViewFinder（finder）、ViewConsole（console） の部品では省く（nil）。0.40.0 までの本体は送らないので、拡張機能は nil なら
  位置が分からないものとして扱う。
- `seq`（`uint64`、省ける）: Cursor を数えた中身の印で、その中身を置いた view/update の Seq（ViewUpdateParams.Seq）である（API 0.41.0 で足した）。
  popup/open と pane/open で開いたときの中身は 0 で、切り替えの部品の子では、その子の中身を最後に置き換えた view/update の Seq である。
  0 なら省く。Cursor を省いた知らせでは常に省く。view/append で書き足しても変わらない。
  本体は view/update を届いた順に当て（テキストの部品では Seq で捨てない）、キーはその時点の中身で数えるので、拡張機能が view/update を
  送った直後に打たれたキーは、送る前の中身で数えた位置で届くことがある。拡張機能は、描き直すたびに 1 から増やす Seq を view/update に付け、
  View と Seq の組ごとに中身と位置の対応を残し、届いた View と Seq の組の対応で Cursor を引く（Seq は View ごとに数え、開いたときの
  中身はどの View でも 0 なので、Seq だけで引くと別の View の対応と重なる）。描き直しが無いまま続けて打ったキーは、同じ Seq で届く。
  Seq を付けずに view/update を送る拡張機能では、どの中身でも 0（省く）になり、位置をどの中身で数えたかは見分けられない。
  Seq を付けない view/update を当てると、本体が覚える Seq は 0 に戻るので、一度 Seq を付けた View の描き直しには、必ず Seq を付ける
  （付けたり付けなかったりすると、0 の対応を上書きし、その前後で打ったキーを見分けられない）。

#### `ViewKeyResult`

view/keySync の result である（API 0.25.0 で足した）。

- `register`（`*RegisterSetParams`、省ける）: そのキーの結果としてレジスターへ入れる中身である。省けば何も入れない。
  本体は register/set と同じく書く（Origin は読まず、キーを打った client へ送る）。
  使えない名前なら、本体は E354 を出してその位置で再生を止める。

#### `RegisterSetParams`

register/set の params である。

- `register`（`string`、省ける）: 入れる先のレジスターの名前（1 文字）である。省く（空）と無名のレジスターに入れる。
  view/key の Register（利用者が指定した名前）をそのまま入れてよい。使えない名前は、本体が E354 で断る。
- `text`（`string`）: 入れるテキストである。改行は "\n" で書く。空でもよい（空のテキストが入る。本体の空の行の yl と同じ）。
- `linewise`（`bool`、省ける）: 行単位のテキストとして入れるかである。省く（false）と文字単位である。
  行単位では、Text の "\n" で区切った各部分を 1 行とする。最後の行の後の改行は書いても書かなくてもよい（書けば 1 つだけ取り除く）。
- `origin`（`uint64`、省ける）: このテキストを入れるきっかけになった view/key の Origin（ViewKeyParams.Origin）である。省ける。
  本体は、メッセージとホストのクリップボードを、そのキーを打った client（ペインの部品の client なら、その元の編集の client）へ送る。
  省いたときと、本体が覚えていない番号（古いキー）のときは、操作中の client へ送る。

#### `ViewSelectParams`

view/select の params である。

- `view`（`ViewID`）
- `item`（`string`）: 選んだ項目の ID（ViewList（list）、ViewTree（tree）、ViewFinder（finder））か、入力の行の中身（ViewInput（input） と ViewConsole（console））である。
  ViewFinder（finder） で一覧が空なら空である。
- `input`（`string`、省ける）: ViewFinder（finder） の入力の行の中身である。他の部品では省く。
- `selection`（`uint64`、省ける）: ViewList（list）、ViewTree（tree）、ViewFinder（finder） の項目の選択に本体が付ける番号である（1 から。API 0.9.0 で足した）。
  拡張機能は、この選択への応答として、同じ番号を付けた editor/execute（EditorExecuteParams.Selection）を 1 回だけ送れる。
  ViewInput（input） では省く。
- `child`（`string`、省ける）: 切り替えの部品（ViewSwitcher（switcher））の中の知らせなら、その子の ID である。ほかの部品では省く（API 0.23.0 で足した）。

#### `ViewTabChangeParams`

view/tabChange の params である（API 0.10.0 で足した）。
本体は、pane/open で分割したペインに出した部品の持ち主へ、そのペインを開いた元の client のカーソルのあるタブ
（中央のポップアップにフォーカスがあれば、それを開いたときのタブ）が替わるたびに、替わった後のタブを知らせる。
ペインを開いた時点のタブは知らせない（拡張機能は editor/state で知る）。
ファイラが、出しっぱなしにしたペインの木を今のファイルへ追従させる（nvim の neo-tree の follow_current_file）のに使う。
中央のポップアップ（ペインに代えて出したものを含む）では送らない。開いている間はそれだけを操作するので、タブが替わらないためである。

- `view`（`ViewID`）
- `buffer`（`BufferID`）: 替わった後のタブのバッファの番号である。
- `path`（`string`、省ける）: そのバッファのファイルの絶対パスである。ファイルでないバッファでは空である。

#### `WindowChangeParams`

window/change の params である。

- `window`（`WindowID`）: 窓の識別子である。
- `closed`（`bool`、省ける）: 窓が無くなった（client が終わった）ことを表す。true なら、ほかの項目は読まない。
- `buffer`（`BufferID`、省ける）: 窓に出しているバッファ（その client のカーソルのあるタブ。フォーカスのあるポップアップを開いていれば、
  開いたときのタブ）の番号である。拡張機能へ送っていないバッファ（不正な UTF-8 を含むもの）のこともある。
- `version`（`Version`、省ける）: 送った時点のバッファのバージョン番号である。band/set の Version にそのまま書くと、
  本体は、帯を押したときに、帯を作ったときから本文が変わっていないかを確かめられる（BandSetParams.Version）。
- `top`（`int`）: 表示領域の最初の行（0 から数える。Vim の line('w0') - 1）である。
  行を折り返して描くとき、最初の行を途中から見せていることがある。
- `bottom`（`int`）: 直前の描画で表示領域に最後まで描いた行の次の行である（Vim の w_botline。0 から数える）。
  見えている行は Top から Bottom の前の行までで、最後に途中まで描いた行があればそれも見えている。
- `rows`（`int`）: Rows と Columns は、表示領域の行数と、本文の列数（印の列と行番号の列を除く）である。
- `columns`（`int`）
- `left`（`int`）: 行を折り返さない窓の、表示領域の左の端に当たる表示の列（横のスクロールの位置。0 から数える。Vim の leftcol）である。
  行を折り返す窓では 0 である。窓の列で位置を決める拡張機能（ブロックの罫線など）が、行の表示の列から引いて窓の列にする。
  横のスクロール（ホイールの横の送り、カーソルが左右の端から出たときの送り）だけで変わったときも知らせる。
- `cursor`（`Position`）: 窓のバッファのカーソル位置である。
- `mode`（`Mode`、省ける）: 窓の client のモードである（ポップアップにフォーカスがあれば、ポップアップのバッファのモード）。
- `diff`（`bool`、省ける）: 窓のバッファが見比べ（diff/start、:diffsplit）の片側であることを表す。
- `seq`（`uint64`）: 知らせの通し番号である。本体が window/change を送るたびに 1 から増やす（窓と拡張機能をまたいで 1 つの数え方）。
  拡張機能は、この知らせを元に作った帯の BandSetParams.Seq に書く。

#### `WindowID`

JSON の文字列である。

本体が窓ごとに決める識別子である。拡張機能は値の形に頼らず、window/change で受け取った値をそのまま band/set に書く。

今の本体の窓は、編集の client の画面のバッファの表示領域（client ごとに 1 つ）で、識別子は "client/<client の番号>" である。
端末多重化ソフトで分割したペインの client と、見比べ（diff/start）のために分割したペインの client は別の client なので、窓も別である。
ポップアップの中のバッファ（ホバー、ポップアップで見る、ファインダー）と部品の client の画面は、今は窓として知らせない。
後で知らせるときは、"client/" で始まらない識別子にする。


#### `BandSetParams`

band/set の params である。

- `window`（`WindowID`）: 帯を描く窓（window/change の Window）である。
- `buffer`（`BufferID`）: 帯を作ったときの窓のバッファである。窓のバッファが替わったら、本体は描かない。
- `version`（`Version`）: 帯を作ったときのバッファのバージョン番号である。本体は、今のバージョン番号がこれと違う間も帯を描くが、
  帯を押してもその行へ移らない（下の本文を押したことにする。nvim-treesitter-context の get_source_line と同じ）。
- `seq`（`uint64`、省ける）: 帯を作る元にした window/change の Seq である。本体は、同じ拡張機能と窓の組の今の帯の Seq より小さい帯を、
  古い知らせから作ったものとして捨てる（別の goroutine で作った帯が、作り終える順で入れ替わって届いても、新しい帯を上書きしない）。
  0（省く）なら比べずに置き換える。
- `lines`（`[]BandLine`）: 帯の行を上から並べたものである。空なら帯を消す。MaxBandLines（64） を超えられない。

#### `BandLine`

帯の 1 行である。

- `text`（`string`）: 行の中身の文字列である。改行を含められない。本体は折り返さず、窓の横のスクロールの位置に合わせて、
  本文と同じ列から描く（行を折り返して描く窓では、左の端から描く）。タブ文字は窓のバッファのタブ幅（tab.width）で広げる。
- `line`（`*int`、省ける）: 行に当たるバッファの行（0 から数える）である。本体は、行番号の列にこの行の番号を描き、
  帯のこの行を押したらこの行へ移る。省くと（nil）、行番号を描かず、押しても下の本文を押したことにする。
- `highlights`（`[]BandHighlight`、省ける）: 行の中の範囲ごとの色である。後の範囲ほど上に重ねる。

#### `BandHighlight`

帯の行の中の、色を付ける範囲である。

- `start`（`int`）: Start と End は、Text の中のバイトの範囲 [Start, End) である。
- `end`（`int`）
- `style`（`string`）: 色の名前（本体の色の名前のどれか。decoration/set の style と同じ）である。
  本体は、帯の色（band）の上に、この名前の色を重ねる。本体の知らない名前なら、色を重ねない。

#### `BufferCreateParams`

buffer/create の params である。

作るバッファは、ファイルを持たない（保存の先が無い）。
FR-88 のとおり、既定では編集を禁止した状態で始める。Writable を true にしたときだけ編集できる状態で始める。

- `title`（`string`）: バッファの名前である。タブの行、ステータス行、:ls にパスの代わりに出す。空にはできない。
- `text`（`string`）: バッファの中身である。位置を数えるもとのテキストで、末尾の改行を含めない。
- `fileType`（`string`、省ける）: ファイルの種類である（構文の色付けなどに使う）。省けば種類の無いバッファにする。
- `writable`（`bool`、省ける）: true なら編集できる状態で始めることを表す。省けば編集を禁止した状態で始める。

#### `BufferCreateResult`

buffer/create の result である。

- `buffer`（`BufferID`）: 作ったバッファの番号である。
- `version`（`Version`）: 作った時点のバージョン番号である。

#### `BufferDisposeParams`

buffer/dispose の params である。

- `buffer`（`BufferID`）: buffer/create で作ったバッファの番号である。

#### `BufferDisposeResult`

buffer/dispose の result である。項目は無い。

項目は無い（`{}`）。

#### `BufferEditParams`

buffer/edit の params である。
補完の確定や整形など、拡張機能の側から始める編集に使う。

NoLines と EndOfLine は、テキストの編集では表せない、書き出したときの末尾の改行を決める状態を変える。
外から書き換えたファイルを読み直したのと同じ状態にするために使う（ACP の fs/write_text_file）。
本体は、BaseVersion が現在のバージョン番号と一致した場合だけ、Edits を適用した後にこの 2 つを反映する。
Edits が空でも反映する。そのときバージョン番号は変わらず、result の Applied は false になる。
反映して FinalNewline（BufferOpenParams）が変わったら、本体は buffer/open を送り直す。

- `buffer`（`BufferID`）
- `transaction`（`Transaction`）
- `noLines`（`*bool`、省ける）: Edits を適用した後のバッファを、行の無いバッファ（Vim の --No lines in buffer--）にするかどうかである。
  true なら行の無いバッファにし、書き出すと空のファイルになる。適用した後のテキストが空でなければ、true は無視する。
  false なら、テキストが空でも行の無いバッファでなくする（空の行 1 つとして書き出す）。
  行の無いバッファの記録はアンドゥの履歴の位置に付き、アンドゥとリドゥでその位置へ戻ると、また行の無いバッファになる。
  省いた場合（nil）は変えない。
- `endOfLine`（`*bool`、省ける）: 読み込んだファイルの最後の行の後に改行があったものとして扱うかどうか（Vim の 'endofline'）である。
  本体は、これが true か、末尾の改行を補う設定（Vim の 'fixendofline'）が有効なら、書き出すときに最後の行の後に改行を付ける。
  アンドゥでは戻らない。省いた場合（nil）は変えない。

#### `BufferEditResult`

buffer/edit の result である。
編集を禁止したバッファへの要求では result を返さず、ErrorCodeReadOnly（-32001） の誤りの応答を返す。

- `applied`（`bool`）: 本体がトランザクションを適用したかどうかである。
  BaseVersion が現在のバージョン番号と一致しなければ false。
- `version`（`Version`）: 応答の時点のバージョン番号である。

#### `BufferResyncParams`

buffer/resync の params である。
buffer/change の FromVersion が自分の番号と一致しなかった拡張機能が送る。
本体は、そのバッファの現在の全文を buffer/open で送り直す。
本体が既に閉じたバッファについて受け取った場合は、何もしない。

- `buffer`（`BufferID`）
- `version`（`Version`）: 拡張機能が持っているバージョン番号である。本体はログに記録するだけで、送り直しの判断には使わない。

#### `BufferSaveParams`

buffer/save の params である。
buffer/save による保存も、利用者の保存と同じ保存の流れ（buffer/willSave から buffer/didSave まで）を通る。

- `buffer`（`BufferID`）
- `version`（`*Version`、省ける）: Version を指定すると、現在のバージョン番号と一致したときだけ書き出す。
- `skipHooks`（`bool`、省ける）: true なら保存の流れの buffer/willSave を飛ばし、どの拡張機能にも問い合わせずに書き出す。
  ACP の拡張機能が、エージェントの書いた内容をそのまま書き出すために使う。

#### `BufferSaveResult`

buffer/save の result である。

- `saved`（`bool`）: 書き出したかどうかである。
- `version`（`Version`）: 応答の時点のバージョン番号である。

#### `BufferUpdateParams`

buffer/update の params である。

- `buffer`（`BufferID`）: buffer/create で作ったバッファの番号である。
- `text`（`string`）: 新しい中身である。末尾の改行を含めない。
- `title`（`*string`、省ける）: バッファの新しい名前である（API 0.28.0 から）。省けば（nil）名前を変えない。空にはできない。
  タブの行、ステータス行、:ls の名前が替わる。名前を替えると、そのバッファのアンドゥの履歴を捨てる
  （編集できるバッファで u を打って、前のファイルの中身に戻らないため）。
- `fileType`（`*string`、省ける）: バッファの新しいファイルの種類である（API 0.28.0 から）。省けば（nil）変えない。空文字列なら種類の無いバッファにする。
  利用者が :set filetype で変えたのと同じく、ファイルの種類ごとの設定を当て直し、拡張機能へ buffer/open を送り直す
  （新しい種類の契機の拡張機能を起動し、tree-sitter などの構文の色が新しい種類で付き直る）。
  Title か FileType を付けると、別のファイルの版に替えたものとして、本体はそのバッファの見比べを終える（相手の側の do で、
  前のファイルに別のファイルの版が入らないため）。拡張機能は、続けて次のファイルを開いて diff/start を送り、見比べを付け替える。
  どちらも付けない（中身だけの差し替え）なら、今までどおり見比べを続け、差分を計算し直す。
  比べる元の版のペインを閉じずに次のファイルの版へ差し替える（中身、名前、ファイルの種類）のに使う。
  API 0.27.0 までの本体は Title と FileType を読まずに捨て、中身だけを差し替える（見比べも終えない）。

#### `BufferUpdateResult`

buffer/update の result である。

- `version`（`Version`）: 置き換えた後のバージョン番号である。中身が同じなら変わらない。

#### `ChoiceAskParams`

choice/ask の params である。
本体は一度に 1 つの問いだけを表示し、表示中に届いた問いは順に待たせる。
問いを出した拡張機能が再起動した場合、その拡張機能の問いを取り下げる。

- `title`（`string`）: 問いの文である。
- `choices`（`[]Choice`）

#### `Choice`

choice/ask の 1 つの選択肢である。

- `id`（Go では `ID`、`string`）: 選択肢の ID である。問いの中で一意にする。
- `label`（`string`）: 利用者に示す文である。

#### `ChoiceAskResult`

choice/ask の result である。

- `selected`（`string`、省ける）: 選んだ選択肢の ID である。取り消した場合は空。
- `cancelled`（`bool`、省ける）: 利用者が選ばずに取り消したかどうかである。

#### `ConcealSetParams`

conceal/set の params である。

- `buffer`（`BufferID`）
- `version`（`Version`）: 一覧を計算するもとにしたバージョン番号である。
- `conceals`（`[]Conceal`）: バッファ全体について、この拡張機能が隠す範囲の一覧である。空（nil を含む）なら、その組の範囲を消す。
- `hideModes`（`[]Mode`、省ける）: この一覧を無いものとして扱うモードの名前である（API 0.32.0 で足した）。
  ModeInsert（insert） を書くと、インサートモードの窓では隠さず、カーソルの規則にも使わない。空なら、どのモードでも隠す。
  古い本体（0.31.0 まで）は読まずに捨てる。

#### `Conceal`

隠すバッファの 1 つの範囲である。
項目ごとのオブジェクトにしてあるので、後の版で、範囲の代わりの文字や、行の全体を隠す指定を、省ける項目として足せる。

- `range`（`Range`）: 隠す範囲である（終わりの位置を含まない）。始まりと終わりは同じ行でなければならない（行の区切りは隠さない）。
  端が文字（後に続く結合文字を含む 1 文字）の途中を指すときは、仮想テキストの位置と同じく、その文字の位置として扱う
  （始まりが文字の途中ならその文字から隠し、終わりが文字の途中ならその文字は隠さない）。行の長さより後ろは、行の長さで切る。
  空の範囲は何も隠さない。同じ拡張機能や別の拡張機能の範囲と重なってもよい。

#### `DecorationSetParams`

decoration/set の params である。
本体は、受け取り済みの一覧で描画し、描画のたびに拡張機能へ問い合わせない。

一覧は、送った拡張機能とバッファの組ごとに持つ。
本体は、同じ拡張機能から同じバッファについて前に受け取った一覧だけを置き換え、
他の拡張機能が同じバッファに付けた一覧は変えない。
空の一覧を送ると、その拡張機能がそのバッファに付けた色を消す。

本体は、受け取った一覧の位置を、Version から今までの編集と、その後の編集のたびに、仮想テキスト（virtualText/set）と同じくずらし、
次の一覧が届くまで、ずらした位置で描く。
Version の扱いは diagnostic/set と同じで、本体が覚えている編集の範囲より古い空でない一覧と、現在より新しい一覧は捨てる。

JSON では、範囲の一覧を範囲ごとのオブジェクトではなく、整数の列と色の種類の名前の表で表す（MarshalJSON）。
大きなファイルでも本体の受信の上限に収めるためである。Go の値としては Decorations の一覧のまま扱える。

JSON の形は、下の項目の並びではなく、この説明のとおりである（MarshalJSON か UnmarshalJSON を持つ）。

JSON の形:

decoration/set の JSON の形。

範囲の一覧は、範囲ごとのオブジェクトの配列ではなく、整数の列 data と色の種類の名前の表 styles で表す。
LSP の semantic tokens と同じく、範囲の開始を直前の範囲の開始からの差で書き、1 つの範囲に 5 つの整数を使う。
オブジェクトの配列では 1 つの範囲が 90 バイトほどになり、約 6 MB の JSON の一覧が 74 MB になって本体の受信の上限（64 MiB）を超えた。

	{"buffer":1,"version":3,"styles":["keyword","string"],"data":[0,0,0,7,0, 1,4,0,5,1]}

data の i 番目の範囲（0 から数える）は data[5i:5i+5] の次の 5 つである。直前の範囲の開始は、i が 0 なら行 0 のバイト 0 とする。

	deltaLine  開始の行 - 直前の範囲の開始の行
	deltaStart deltaLine が 0 なら 開始のバイト - 直前の範囲の開始のバイト、そうでなければ 開始のバイト
	lineSpan   終わりの行 - 開始の行
	end        lineSpan が 0 なら 終わりのバイト - 開始のバイト（範囲の長さ）、そうでなければ 終わりのバイト
	style      styles の添字

整数は符号付きで、範囲の順序と値に制約は無い（並んでいなくても、行をまたいでも、終わりが開始より前でも表せる）。
送る側の一覧（DecorationSetParams.Decorations）は、順序を含めてそのまま読み戻せる。
本体は、重なった範囲を一覧の後ろのものほど上に描くので、順序には意味がある。

styles の 1 つの項目は、色の種類の名前だけなら文字列で、直に付ける色（Decoration.Attr）があれば
名前と色のオブジェクトである（名前は省いてよい）。0.18.0 までの本体は文字列でない項目を読めず、通知の全体を誤りとして捨てる。

	{"buffer":1,"version":3,"styles":["keyword",{"style":"comment","attr":{"fg":"#8b80a8"}},{"attr":{"bg":"#ff0000"}}],"data":[...]}

範囲を重ねる順（Decoration.Priority）も styles の項目に持ち、省いていなければ（0 を含めて）オブジェクトの priority に書く。
0.19.0 から 0.29.0 までの本体は、オブジェクトの知らない項目 priority を読まずに捨てる。

	{"buffer":1,"version":3,"styles":[{"attr":{"fg":"#000000","bg":"#ffffff"},"priority":150}],"data":[...]}

一覧を描かないモード（DecorationSetParams.HideModes）は、空でなければ data の後ろの hideModes に書く。
0.31.0 までの本体は、知らない項目として読まずに捨てる。

	{"buffer":1,"version":3,"styles":["keyword"],"data":[...],"hideModes":["insert"]}

- `buffer`（`BufferID`）
- `version`（`Version`）: 一覧を計算するもとにしたバージョン番号である。

#### `Decoration`

色を付ける 1 つの範囲である。

- `range`（`Range`）
- `style`（`string`）: 色の種類の名前（"keyword" など）である。
  名前から色への対応は本体が持ち、利用者は設定の colors で名前ごとに変えられる。
  構文の色の名前は comment、keyword、string、number、constant、function、type、variable、operator、punctuation、
  tag、attribute（マークアップのタグの名前と属性の名前。足す前の本体は知らないので色を付けない）、
  label（C の goto の飛び先や Rust のライフタイムなどのラベル。0.39.0 で足した。足す前の本体は知らないので色を付けない）の 13 個で、
  前に "syntax." を付けない。構文の色の他に、本体の色の名前（`vi-imitation --docs usage 見た目の設定`の表。診断の diagnostic.error、
  画面の部品の statusline など）のどれを使ってもよい。本体が知らない名前の範囲には色を付けない。
  Markdown の要素の色の名前（markdown.heading1〜markdown.heading6、markdown.code、markdown.link など。docs/usage.md の同じ表）は、
  0.33.0 で足した。足す前の本体は知らないので色を付けない。
- `attr`（`*TextAttr`、省ける）: 名前の色の上に重ねて直に付ける色と飾りである（TextAttr）。nil なら付けない。
  名前を空にして Attr だけを付けてもよい。0.18.0 までの本体は、Attr を付けた範囲のある通知の全体を誤りとして捨てる。
  受け取った一覧では、styles の表の同じ項目を指す範囲が同じ値を共有するので、読むだけにする。
- `priority`（`*int`、省ける）: 範囲を重ねる順である。
  拡張機能の範囲の色どうしでは、大きいものほど上に重ねる。同じ値なら、拡張機能の ID の順、同じ拡張機能の中では一覧の順に、後のものほど上に重ねる。
  省くと（nil）、既定の値（DefaultDecorationPriority（100）。Neovim 0.12.5 の vim.hl.priorities の treesitter と同じ 100）として重ねる。
  値は DecorationPriority で作る。0 は、省いたのとは別の、最も下の値である（Neovim の extmark の priority と同じ）。
  0 から MaxDecorationPriority（65535） まで（Neovim の extmark の priority と同じ範囲）で、範囲の外の値の通知の全体は誤りとして捨てる。
  ext/server の SetDecorations は、範囲の外の値の一覧を送らずに誤りを返す（DecorationSetParams.Validate）。
  値によらず、本体が描く色（空白の記号、診断、検索の一致、ヤンクした範囲の色、選択）より下、見比べの色より上に重ねる。
  仮想テキスト（virtualText/set）はこの値によらず範囲の色の上に描き、行番号の列の色（gutter/set）は本文のセルと重ならないので、
  どちらもこの値に関わらない。
  0.29.0 までの本体は読まずに捨て、どの範囲も既定の値として重ねる。
  受け取った一覧では、styles の表の同じ項目を指す範囲が同じ値を共有するので、読むだけにする。

#### `TextAttr`

範囲（Decoration）と仮想テキスト（VirtualTextChunk）に直に付ける色と飾りである。
色の種類の名前（Style）と一緒に付けたら、本体は名前の色の上にこの色を重ねる（空の色は名前の色のまま、飾りはどちらかにあれば付ける）。
名前の色は利用者が設定の colors で変えられるが、この色は変えられない。インレイヒントの薄い色や、色コード（#ff0000 など）の着色のように、
拡張機能が値を決める色に使う。

- `fg`（`string`、省ける）: Fg、Bg、Sp は、文字の色、背景の色、下線と波線の色である。"#rrggbb"（24 ビットの色。16 進の大文字と小文字のどちらでもよい）か、
  空（付けない）にする。
- `bg`（`string`、省ける）
- `sp`（`string`、省ける）
- `bold`（`bool`、省ける）: Bold は太字、Italic は斜体、Underline は下線、Undercurl は波線、Reverse は文字と背景の色の入れ替えである。
- `italic`（`bool`、省ける）
- `underline`（`bool`、省ける）
- `undercurl`（`bool`、省ける）
- `reverse`（`bool`、省ける）

#### `DiagnosticListParams`

diagnostic/list の params である。

- `buffer`（`*BufferID`、省ける）: 対象のバッファの番号である。省くと開いているバッファすべてを対象にする。

#### `DiagnosticListResult`

diagnostic/list の result である。

- `entries`（`[]DiagnosticEntry`）: バッファと、診断を送った拡張機能の組ごとの一覧である。

#### `DiagnosticEntry`

1 つのバッファについて、1 つの拡張機能から受け取った診断の一覧である。

- `buffer`（`BufferID`）
- `extension`（`string`）: 診断を送った拡張機能の ID である。
- `version`（`Version`）: そのバッファの現在のバージョン番号である。
  Diagnostics の位置は、本体が編集に合わせてずらした位置で、この番号の時点のテキストを指す。
- `diagnostics`（`[]Diagnostic`）: 診断の一覧である。

#### `Diagnostic`

1 つの診断である。

- `range`（`Range`）: 診断の範囲である。
- `severity`（`DiagnosticSeverity`）
- `message`（`string`）: 本文である。
- `source`（`string`、省ける）: 出どころ（"gopls" など）である。無ければ省く。
- `code`（`string`、省ける）: 診断の種類を表す文字列である。無ければ省く。

#### `DiagnosticSeverity`

JSON の文字列である。

診断の重要度である。

- `"error"`（SeverityError）
- `"warning"`（SeverityWarning）
- `"info"`（SeverityInfo）
- `"hint"`（SeverityHint）

#### `DiagnosticSetParams`

diagnostic/set の params である。

本体は、送った拡張機能とバッファの組ごとに診断の一覧を持ち、同じ組の次の一覧で置き換える。
空の一覧を送ると、その組の一覧を消す。
Version が現在より古くても、本体が覚えている編集の範囲にあれば、その後の編集に合わせて位置をずらしてから持つ（decoration/set も、#529 から同じ）。
それより古いか、現在より新しい一覧は捨てる。

- `buffer`（`BufferID`）
- `version`（`Version`）: 一覧を計算するもとにしたバージョン番号である。
- `diagnostics`（`[]Diagnostic`）: このバッファについて、この拡張機能が持つ診断のすべてである。

#### `DiffStartParams`

diff/start の params である。

本体は、A と B の 2 つのバッファを、A を左（diff の A の側）にして見比べる。
2 つのバッファは別々の編集の client のタブでなければならない。

  - どちらも別々の client のタブなら、その場で見比べを始める
  - どちらも同じ client のタブなら、誤りにする（同じ client の 2 つのタブは同時に画面に出ない）
  - 片方だけがタブなら、そのタブの client のペインを端末多重化ソフトの層で分割し、新しい編集の client を起動して、
    もう片方のバッファをそのタブにしてから見比べを始める（:diffsplit と同じ）。応答は分割を頼んだ時点で返す
    （Wait なら、見比べが始まるまで待つ。API 0.27.0 から）。
    新しいペインは、タブでないバッファが A なら元のペインの左に、B なら右に開き、ペインの左右を見比べの左右と揃える
    （API 0.26.0 から。0.25.0 までは、どちらでも右に開き、フォーカスを新しいペインへ移した）。
    フォーカスは右のペイン（B の側）に置く。右に開いたら新しいペインへ移し、左に開いたら元のペインに残す。
    比べる元の版を A（buffer/create で作ったタブでないバッファ）、作業ツリーのファイルを B（タブ）にすると、版が左、ファイルが右に出る
    （git 連携の拡張機能の並び）。herdr 0.9.0 は左への分割を持たないので、右に開いてから元のペインと入れ替える
  - 片方だけがタブでも、前の diff/start がそのタブの client のペインの同じ側に分割して起動した client が残っていれば
    （利用者がそこに別のタブを開いていて、前の版を閉じても終わらなかった）、分割せずに、もう片方のバッファをその client のタブに足して、
    その場で見比べを始める。その client のほかのタブは残る。フォーカスは動かさない。
    その client のタブのどれかがまだ見比べの最中なら、使い回さずに分割する。次のファイルへ移るときにペインを増やしたくない拡張機能は、
    前の版を buffer/dispose で閉じてから diff/start を送る
  - どちらもタブでなければ、誤りにする

前の diff/start が分割して起動した client のタブと見比べるときは、そのタブを表に出す（どちらもタブだったときも同じ）。
その client が入力の途中（インサートモードなど）なら、見比べを始めるだけで、カーソルのあるタブは替えない。

端末多重化ソフトの外では、分割できないので誤りにする。
拡張機能は、editor/state の CanSplit で、分割できるかを buffer/create の前に確かめられる。
分割したペインの client を待っている間に届いた、分割の要る diff/start も誤りにする。

- `a`（`BufferID`）: 見比べの左の側のバッファの番号である。
- `b`（`BufferID`）: 見比べの右の側のバッファの番号である。
- `wait`（`bool`、省ける）: 片方だけがタブでペインを分割するときに、応答を待たせる指定である（API 0.27.0 から）。
  true なら、本体は、端末多重化ソフトの層の分割（入れ替えとフォーカスの移し直しを含む。herdr app では mod の結果）が終わり、
  かつ新しい編集の client が繋いでもう片方のバッファがそのタブになり、見比べが始まってから応答する。
  分割に失敗したとき、新しい client が繋ぐ前に待ちを捨てたとき（期限、バッファを閉じた）は、誤りで応答する。
  続けて見比べるファイルを替える拡張機能は、この応答を待ってから前の版を buffer/dispose で閉じると、
  分割の途中のペインを閉じて端末多重化ソフトの操作を失敗させない。
  false（既定）なら、今までどおり分割を頼んだ時点で応答する。分割しないとき（どちらもタブ、
  前に分割したペインを使い回す）は、指定に依らずその場で応答する。
  Wait の応答は、新しい client が繋ぐのを待つ期限（30 秒）か、herdr app の mod が分割を終えるのを待つ期限（40 秒）まで遅れうる。
  送るときは、それより短い期限の ctx を渡さない（ext/server の Server.StartDiff）。ループの外の goroutine から送る。
  API 0.26.0 までの本体は Wait を読まずに捨て、分割を頼んだ時点で応答する。拡張機能は initialize の apiVersion を
  VersionLess で 0.27.0 と比べ、古い本体では、版が新しい client のタブになるのを editor/list などで待つ。

#### `DiffStartResult`

diff/start の result である。

- `split`（`bool`、省ける）: ペインを分割して新しい編集の client を起動したことを表す。
  true のとき、見比べは新しい client が繋いだ後に始まる（繋がなければ始まらない）。false なら応答の時点で始まっている。
  DiffStartParams.Wait を付けたときは、true でも応答の時点で始まっている。

#### `EditorExecuteParams`

editor/execute の params である。Keys、Command、Help のどれか 1 つを指定する。

呼べる条件（満たさなければ、本体は実行せずに JSON-RPC の誤りで応答し、利用者のメッセージの行にも理由を出す）:

  - その拡張機能が popup/open で開いた一覧、木、ファインダーで、利用者が項目を選んだ（view/select）ことへの応答であること。
    view/select の Selection と同じ値を Selection に入れる。1 回の選択に 1 回だけで、後の選択があったとき、選んだ client が
    次のキーを打ったとき、ポップアップを利用者か本体が閉じたとき（拡張機能の view/close を除く）は、その番号は使えない
  - 選んだ client が、ノーマルモードで入力の途中でないこと（操作の途中、キーマップの展開の途中、hit-enter の問い、フォーカスのある
    ポップアップ、外部のコマンドや再生中の拡張機能の結果の待ちが無いこと）。ポップアップは、送る前に view/close で閉じておく
  - Command は、コマンドの一覧（ListCommand）の Name か Short と完全に一致すること。範囲、引数、"|" は付けられない

本体は、選んだ client で、利用者が打ったのと同じく実行する。応答は実行の前に返す。
実行はマクロに記録しない（選んだ <CR> などが記録されている。キーの一覧で選んだキーと同じ扱い）。
打ったのと同じなので、ドットリピートの値（.）は実行した操作に替わる。

- `selection`（`uint64`）: この実行が応える view/select の Selection である。
- `keys`（`string`、省ける）: キーの一覧の項目の Keys（ListKey.Keys）である。本体はキーの一覧からその表記の行を引き直し、
  利用者のキーマップを通して打ったのと同じく実行する（設定の keymap が上書きした行なら、上書きした方が動く）。
  ノーマルモードの行でないもの（インサートモードだけのキー）と、回数やマクロのように操作の表に無いキーは、理由を出して実行しない。
- `command`（`string`、省ける）: コマンドの一覧の項目の Name（ListCommand.Name）である。本体は :Name<CR> を打ったのと同じく実行する。
  引数が要るコマンドは、打ったときと同じ誤りになる。
- `help`（`string`、省ける）: ヘルプの語の一覧の項目の Word（ListHelpWord.Word）である。本体は :help Word を打ったのと同じく、
  その語の説明の行を開いたヘルプを出す（API 0.13.0）。説明が見つからない語は、:help と同じ誤り（E149）を出す。

#### `EditorExecuteResult`

editor/execute の result である。受け付けたことだけを表す（実行の失敗はメッセージの行に出る）。

項目は無い（`{}`）。

#### `EditorListParams`

editor/list の params である。

- `list`（`EditorListKind`）

#### `EditorListKind`

JSON の文字列である。

editor/list で問い合わせる一覧の種類である。

- `"tabs"`（ListTabs）: すべての編集の client のタブである（EditorListResult.Tabs）。
- `"commands"`（ListCommands）: コマンドラインから呼べるコマンド（本体の Ex コマンドと拡張機能のコマンド）である（EditorListResult.Commands）。
- `"keys"`（ListKeys）: キーの一覧である（EditorListResult.Keys）。
- `"registers"`（ListRegisters）: レジスターと履歴（:registers の一覧）である（EditorListResult.Registers）。
- `"jumps"`（ListJumps）: 問い合わせを始めた client のジャンプリストである（EditorListResult.Jumps）。
- `"help"`（ListHelp）: :help で引ける語（キー、Ex コマンド、設定の名前、操作の ID）である（EditorListResult.Help。API 0.13.0）。

#### `EditorListResult`

editor/list の result である。問い合わせた List の欄だけを埋め、他の欄は省く。

- `tabs`（`[]ListTab`、省ける）
- `commands`（`[]ListCommand`、省ける）
- `keys`（`[]ListKey`、省ける）
- `registers`（`[]ListRegister`、省ける）
- `jumps`（`[]ListJump`、省ける）
- `help`（`[]ListHelpWord`、省ける）

#### `ListTab`

タブ 1 つである。並びは、client の古い順に、各 client のタブの並びの順である。

- `buffer`（`BufferID`）
- `path`（`string`、省ける）: ファイルの絶対パスである。ファイルでないバッファでは空。
- `name`（`string`）: タブの行に出す名前（作業ディレクトリからの相対パス、ファイルでないバッファの見出しなど）である。
- `client`（`uint64`）: そのタブを持つ編集の client の番号である。本体がメッセージに出す「client N」の N と同じで、
  server が接続ごとに割り当て、使い回さない（古い client が終わっても、残った client の番号は変わらない）。
- `own`（`bool`、省ける）: 問い合わせを始めた client のタブかどうかである。
- `current`（`bool`、省ける）: その client のカーソルのあるタブかどうかである。
- `modified`（`bool`、省ける）
- `readOnly`（`bool`、省ける）

#### `ListCommand`

コマンドラインから呼べるコマンド 1 つである。

- `name`（`string`）: 省略しない名前である（"write"、"lsp.rename" など）。
- `short`（`string`、省ける）: 本体の Ex コマンドの省略できる最短の形（"w"）である。拡張機能のコマンドでは空。
- `extension`（`string`、省ける）: 拡張機能のコマンドなら、その拡張機能の ID である。本体のコマンドでは空。
- `description`（`string`、省ける）: 宣言ファイルの説明文である。無ければ空。

#### `ListKey`

キーの一覧の 1 行である。

- `keys`（`string`）: キーの表記（"<Space>ff"）で、editor/execute の keys に渡すとその行を実行する。回数やレジスターのように Parser が先に読むキーでは、引数の名前を含む（"{回数}"）。
- `modes`（`string`）: キーが効くモードの文字（n、v、o、i、c）の列である。
- `source`（`string`）: 出どころ（"builtin"、"user"、"extension"）である。
- `extension`（`string`、省ける）: Source が "extension" のときの拡張機能の ID である。
- `description`（`string`、省ける）: 説明文である。利用者のキーマップでは展開先のキーの列（"→ ..."）である。
- `overridden`（`string`、省ける）: 利用者のキーマップがこの行の操作を上書きしているモードの文字の列である。上書きされていなければ空。

#### `ListRegister`

レジスターか履歴の 1 項目である。並びは :registers の一覧と同じである。

- `name`（`string`、省ける）: 名前付きのレジスターの名前（"a"、"+" など）である。履歴の項目では空。
- `index`（`int`、省ける）: 履歴の項目の、新しい順の番号（0 から）である。名前付きのレジスターでは 0。
- `text`（`string`）
- `linewise`（`bool`、省ける）

#### `ListJump`

ジャンプリストの 1 項目である。並びは古い順で、:jumps と同じく同じ行の古い項目を除いた後のものである。

- `buffer`（`BufferID`）
- `path`（`string`、省ける）: ファイルの絶対パスである。ファイルでないバッファでは空。
- `name`（`string`）
- `position`（`Position`）
- `text`（`string`、省ける）: その行のテキストの、先頭の空白を除いたものである。バッファが閉じていれば空。
- `current`（`bool`、省ける）: <C-o> と <C-i> が次に読む位置の項目かどうかである。

#### `ListHelpWord`

:help で引ける語 1 つである。本体は、:help でその語の説明を出せる語だけを返す。
並びは、使い始めに要る語が先で、残りは種類の順（キー、Ex コマンド、設定の名前、操作の ID、文書の節）である（API 0.48.0。前の版は種類の順だけ）。
同じ語は 1 つにまとめる。絞り込むときは MatchHelpWords を使うと、本体が一覧を開くかを決める規則と合う。

- `word`（`string`）: :help に渡す語（"w"、"<C-o>"、":write"、"lineNumber.show"、"page-down"）である。
  editor/execute の help に渡すと、その語の :help を開く。
- `kind`（`string`）: 語の種類である。HelpKindKey（key）（キー）、HelpKindCommand（command）（Ex コマンドと拡張機能のコマンド。Word は : で始まる）、
  HelpKindOption（option）（:option.set で変える設定の名前と、設定ファイルの最上位の項目の名前）、HelpKindAction（action）（設定の keymap に書く操作の ID）、
  HelpKindOperation（operation）（拡張機能のオペレーター、モーション、テキストオブジェクトの ID）、HelpKindSection（section）（使い方の文書の節の名前）の
  どれかである。
- `description`（`string`、省ける）: 語の 1 行の説明である。キー、操作の ID、拡張機能のコマンドと操作は、それを定めた所の説明文
  （キーの一覧、操作の表、宣言ファイルの description。description の無い拡張機能の操作は「拡張機能 <ID> の<種類>」）で、
  それが無い語（本体の Ex コマンド、設定の名前）は、:help でその語を引いたときの 1 行の説明から
  Markdown の記号を除いたものである。節では、節の最初の文である。無ければ空。
- `keywords`（`[]string`、省ける）: 説明に無い、目的の別の言い方（u の「元に戻す」、yy の「行をコピー」）である。絞り込みで探すために使う
  （API 0.48.0）。無ければ空。

#### `EditorOpenResult`

editor/open の result である。

- `buffer`（`BufferID`）: 開いたバッファの番号である。
- `version`（`Version`）: 応答の時点のバージョン番号である。
- `moved`（`bool`）: カーソルを動かしたかどうかである。
  Position を省いたときと、Version の照合で動かさなかったときは false。

#### `EditorStateParams`

editor/state の params である。中身は無い。

項目は無い（`{}`）。

#### `EditorStateResult`

editor/state の result である。

- `buffer`（`BufferID`）: カーソルのあるバッファの番号である。
- `cursor`（`Position`）: カーソル位置である。
- `mode`（`Mode`）: モードである。
- `selections`（`[]Range`、省ける）: ビジュアルモードの選択範囲である。ビジュアルモードでなければ省く。
  ModeVisual（visual） では範囲 1 つ。
  ModeVisualLine（visualLine） では範囲 1 つで、最初の行の先頭から最後の行の終わりまでを指す。
  ModeVisualBlock（visualBlock） では行ごとに 1 つの範囲を、上の行から順に並べる。
- `buffers`（`[]BufferInfo`）: 開いているバッファの一覧である。
- `canSplit`（`bool`、省ける）: カーソルのあるタブの client のペインを、端末多重化ソフトの層で分割できるかである（diff/start）。
  端末多重化ソフトの外では false で、省く。
- `workDir`（`string`、省ける）: 操作中の client の作業ディレクトリ（:e の相対パスを解く場所）の絶対パスである（API 0.9.0 で足した）。
  段階 3 では client ごとに作業ディレクトリが違いうるので、拡張機能のプロセスの作業ディレクトリと一致するとは限らない。
  ファジーファインダーがファイルと検索の場所に使う。

#### `BufferInfo`

editor/state で返す、開いているバッファ 1 つの情報である。

- `buffer`（`BufferID`）
- `path`（`string`、省ける）: バッファに対応するファイルの絶対パスである。ファイルに対応しないバッファでは空。
- `fileType`（`string`、省ける）: ファイルの種類である。決まらなければ空。
- `version`（`Version`）: 現在のバージョン番号である。
- `modified`（`bool`）: 保存していない変更があるかどうかである。
- `readOnly`（`bool`、省ける）: 編集を禁止したバッファ（buffer/edit を断る）かどうかである。
  複数のバッファへの編集を、全部か何もしないかで適用する拡張機能（LSP の名前の変更）が、前もって確かめるのに使う。
- `changedOnDisk`（`bool`、省ける）: 読み込んだ後にファイルが外で変わった（buffer/save が断られる）かどうかである。

#### `FoldSetParams`

fold/set の params である。

- `buffer`（`BufferID`）
- `version`（`Version`）: 一覧を計算するもとにしたバージョン番号である。
- `folds`（`[]FoldRange`）: バッファ全体の折りたためる範囲の一覧である。順は問わない。空（nil を含む）なら、その組の範囲を消す。

#### `FoldRange`

折りたためる行の範囲の 1 つである。

- `startLine`（`int`）: StartLine は範囲の最初の行（閉じたときに残る行）、EndLine は最後の行の次の行である（0 から数える。[StartLine, EndLine) の半開の範囲。
  NoWrapRegion と同じ数え方）。2 行以上なので、EndLine は StartLine+2 以上にする。1 行の範囲と空の範囲は捨てる。
  EndLine が StartLine より小さい範囲と、負の行は、Validate が誤りにする。バッファの外の行は切る。
- `endLine`（`int`）

#### `GutterSetParams`

gutter/set の params である。

- `buffer`（`BufferID`）
- `version`（`Version`）: 一覧を計算するもとにしたバージョン番号である。
- `highlights`（`[]GutterHighlight`）: バッファ全体について、この拡張機能が付ける色の一覧である。空（nil を含む）なら、その組の色を消す。

#### `GutterHighlight`

バッファの行の範囲に付ける、行番号の列の色である。

同じ行に複数の範囲が掛かれば、拡張機能の ID の順、同じ拡張機能の中では一覧の順に重ね、後のものほど上にする
（decoration/set と同じ並べ方）。重ねる順を拡張機能が決める項目（Neovim の priority）は、後の版で省ける項目として足す余地を残してある。

- `startLine`（`int`）: StartLine は色を付ける最初の行、EndLine は色を付ける最後の行の次の行である（0 から数える。[StartLine, EndLine) の半開の範囲）。
  Range（終わりの位置を含まない）と、window/change の top と bottom（bottom は最後まで描いた行の次の行）と同じ数え方である。
  StartLine と EndLine が同じなら空の範囲で、何も付けない。EndLine が StartLine より小さい範囲と、負の行は、Validate が誤りにする。
  バッファの外の行には付けない。
- `endLine`（`int`）
- `number`（`*GutterStyle`、省ける）: 行番号の列の色である。nil なら付けない。
  列の全体（右寄せの前の空白と右の空けた 1 列を含む）に付け、行を折り返した続きの見た目の行と、その行の上の見比べの詰め物の行の
  行番号の列にも付ける（Neovim 0.12.5 と同じ）。行番号の列を出していなければ描かない。

#### `GutterStyle`

行番号の列に付ける色である。
名前の色（Style）の上に直の色（Attr）を重ね、その結果を行番号の列の色（linenr）の上に重ねる
（空の色と付けない飾りは下の色のまま。Neovim の number_hl_group が LineNr の背景を残すのと同じ）。

- `style`（`string`、省ける）: 色の種類の名前（Decoration.Style と同じ名前の表）である。空なら名前の色を付けない。
- `attr`（`*TextAttr`、省ける）: 名前の色の上に重ねて直に付ける色と飾りである（TextAttr）。nil なら付けない。

#### `InputAskParams`

input/ask の params である（API 0.21.0 で足した）。
本体は、問いを出した client のコマンドラインの行（設定 commandLine.popup が真なら画面の上のポップアップ）に、Title を前置きにして
Default を入力の初めの中身として出し、利用者に 1 行を編集させる。
choice/ask と同じ 1 本の列に並べ、一度に 1 つの問いだけを出し、表示中に届いた問いは順に待たせる。
問いを出した拡張機能が再起動した場合、その拡張機能の問いを取り下げる。
答えのキーはマクロに記録しないので、再生中（sync が true）の操作の中では送らない（choice/ask と同じ取り決め）。

- `title`（`string`）: 問いの文である。入力の前置きとして出す（"式: " のように、区切りの空白も含めて渡す）。改行を含めない。
- `default`（`string`、省ける）: 入力の初めの中身（既定値）である。省ける。改行を含めない。
- `windowToken`（`string`、省ける）: この問いを頼んだコマンドの番号札（CommandExecuteParams.WindowToken）である（API 0.58.0 で足した）。
  本体は、番号札の合う問いだけを、そのコマンドの問いとみなし、頼んだ client に出して、問いが届くまでに打ったキーを答えにする。
  省くか、本体の知らない値なら、どのコマンドの問いでもないものとして出す。古い本体は読まずに捨てる。

#### `InputAskResult`

input/ask の result である。
確定（<CR>）と取り消し（<Esc> か <C-c>）を Cancelled で分ける。空の文字列を確定したときは、Value が空で Cancelled が false である。
choice/ask と同じく、取り消しを JSON-RPC の誤りにしない。

- `value`（`string`）: 確定した中身である。空の文字列もある。取り消したら空である。
- `cancelled`（`bool`、省ける）: 利用者が確定せずに取り消したかどうかである。

#### `MessageShowParams`

message/show の params である。

- `level`（`MessageLevel`）
- `text`（`string`）: 表示するメッセージである。

#### `MessageLevel`

JSON の文字列である。

利用者へのメッセージの重要度である。

- `"info"`（MessageInfo）
- `"warning"`（MessageWarning）
- `"error"`（MessageError）

#### `NoWrapSetParams`

noWrap/set の params である。

- `buffer`（`BufferID`）
- `version`（`Version`）: 一覧を計算するもとにしたバージョン番号である。
- `regions`（`[]NoWrapRegion`）: バッファ全体について、この拡張機能が折り返さずに描く塊の一覧である。空（nil を含む）なら、その組の塊を消す。
- `hideModes`（`[]Mode`、省ける）: この一覧を無いものとして扱うモードの名前である。ModeInsert（insert） を書くと、インサートモードの窓では
  塊の行も折り返して描く。空なら、どのモードでも折り返さない。

#### `NoWrapRegion`

折り返さずに描く行の塊の 1 つである。

塊どうしが重なるか（行を共有するか）、同じ拡張機能や別の拡張機能の塊と重なるときは、重なる塊をつないだ全体を 1 つの塊として扱う
（どの行も同じ横の位置から描く）。隣り合うだけの塊（前の塊の EndLine が次の塊の StartLine）は、別の塊である。

- `startLine`（`int`）: StartLine は塊の最初の行、EndLine は塊の最後の行の次の行である（0 から数える。[StartLine, EndLine) の半開の範囲。
  GutterHighlight と同じ数え方）。StartLine と EndLine が同じなら空の塊で、何もしない。
  EndLine が StartLine より小さい塊と、負の行は、Validate が誤りにする。バッファの外の行は無視する。
- `endLine`（`int`）

#### `OptionGetParams`

option/get の params である。

- `buffer`（`BufferID`、省ける）: 範囲がバッファごとの項目を読むバッファである。省く（0）と、エディタ全体の項目だけを読める。
- `names`（`[]string`、省ける）: 読む項目の正規の名前である。空なら、Buffer を書いたときはすべての項目を、省いたときはエディタ全体のすべての項目を読む。
  表に無い名前と、Buffer を省いたときのバッファごとの項目は、誤りで断る。

#### `OptionGetResult`

option/get の result である。

- `values`（`map[string]json.RawMessage`）: 項目の正規の名前から今の値（項目の型の JSON の値）への対応である。

#### `OptionSetParams`

option/set の params である。

- `buffer`（`BufferID`、省ける）: 範囲がバッファごとの項目を変えるバッファである。省く（0）と、範囲がエディタ全体の項目を変える。
  Buffer を書いたときにエディタ全体の項目を、省いたときにバッファごとの項目を書くと、誤りで断る。
- `options`（`map[string]json.RawMessage`）: 項目の正規の名前から値への対応である。値は項目の型の JSON の値か、取り下げる null である。空にできない。
- `fileType`（`string`、省ける）: バッファごとの項目の値を、どのファイルの種類のバッファ（buffer/open の fileType）として決めたかである。省ける。
  バッファのファイルの種類が変わった（:set filetype=、種類の決まる名前での保存）後に、この拡張機能がそのバッファへ送る最初の
  option/set で、FileType が今のファイルの種類と同じなら、本体は Options に値を書いた項目の :set の値を隠し、この値を使う
  （本体のファイルの種類ごとの段と同じ。Neovim の ftplugin が :set の値を上書きするのと同じ考え方）。
  ファイルの種類の変更と関係なく送った値（設定ファイルが変わったなど）と、FileType を省いた値は、:set の値を隠さない。
  FileType が今のファイルの種類と違う値（種類が変わる前に決めた、遅れて届いた値）は、本体は成功で応答して捨てる。
  :set の値を隠させたい拡張機能は、前と種類の違う buffer/open を受けるたびに、値が前に送ったものと同じでも送る
  （A→B→A と続けて変わったとき、本体は A に戻った後の最初の値を待つ）。
  拡張機能が異常で終わって起動し直したときは、起動し直した後の最初の値（種類が今と同じもの）で、同じ規則のとおりに隠し直す。

#### `OptionSetResult`

option/set の result である。中身は無いが、後から項目を足せるように構造体にしている。

項目は無い（`{}`）。

#### `PaneOpenParams`

pane/open の params である。

本体は、その拡張機能へ最後に問い合わせを始めた client（元の client）のペインを、端末多重化ソフト（tmux、herdr）で分割し、
新しいペインの中で部品を描く client（ペインの部品の client）を起動する。拡張機能は端末多重化ソフトを直接操作しない。
ペインの中で打ったキーと選んだ項目は、元の client の操作として扱い、view/select などで知らせる。
ペインの中の <Esc> はペインを閉じない（ポップアップと違う）。利用者が端末多重化ソフトでペインを閉じるか、ペインの中で :q を打つと閉じ、
view/closed を送る。

Placement が PaneCenter（center） のときと、端末多重化ソフトの外と、ペインを開けなかったとき（herdr のプラグインを登録していないなど）は、
ペインに代えて元の client の画面の中央のポップアップに出す。このときは PopupCenter（center） のポップアップと同じく <Esc> で閉じる。
どちらでも応答の View は同じ扱いで、拡張機能は違いを知らずに view/update と view/close を送れる。
分割したペインに出したときは、元の client のカーソルのあるタブが替わるたびに view/tabChange を送る（ViewTabChangeParams）。

- `component`（`ViewComponent`）
- `placement`（`PanePlacement`、省ける）: 出す場所である。省くと PaneSplit（split） である（API 0.10.0 で足した。古い本体は読まずに分割したペインに出す）。
- `closeOnSelect`（`bool`、省ける）: 中央のポップアップに出したとき（Placement が PaneCenter（center） か、ペインに代えて中央のポップアップに出したとき）に、
  一覧と木の項目を選んだら（view/select を送った後に）本体がポップアップを閉じることを表す（API 0.10.0 で足した）。
  閉じたら view/closed を送る。木の子を持つ項目の <CR> は開閉なので閉じない。
  分割したペインは選んでも閉じない（ファイラのように、出しっぱなしにしたペインから選び続けるため）。
  閉じるのは選んだキーの処理の中なので、マクロの再生でも、選んだ後のキーは元の client のタブで続く。
- `direction`（`PaneDirection`、省ける）: 分割の向きである。省くと PaneRight（right） である。
- `size`（`int`、省ける）: 新しいペインの大きさを、元のペインの分割の向きの大きさに対する百分率（1〜99）で表す。0 なら端末多重化ソフトの既定である。
  herdr 0.9.0 は分割の大きさを受け付けないので、herdr では使わない。
- `focus`（`bool`、省ける）: 開いた新しいペインへフォーカスを移すかである。
- `wait`（`bool`、省ける）: 分割したペインに出すときに、応答を待たせる指定である（API 0.36.0 から。DiffStartParams.Wait と同じ形）。
  true なら、本体は、端末多重化ソフトの層の分割（herdr の左の入れ替えとフォーカスの移し直し、herdr app では mod の結果）が
  終わってから応答する。herdr app で Size を付けたときは、mod が pane.resize で大きさを合わせ終えてから結果を書くので、
  大きさの合わせまで待つ。合わせは端末の桁の読み直しを重ねるので、herdr app の応答は分割だけより遅れ、秒の単位になりうる。続けて別のペインを開く拡張機能（pane/open の後に diff/start を送るなど）は、この応答を待ってから送ると、
  2 つの分割が端末多重化ソフトの上で混ざらず、送った順に並ぶ。ペインの部品の client が繋ぐのは待たない。
  分割に失敗したときは、Wait でないときと同じく中央のポップアップへ移してから、その ID で応答する（誤りにしない）。
  移したことは、応答の PaneOpenResult.Placement が PaneCenter（center） であることで分かる。
  応答を返すまでに起きたこのペインについての知らせ（view/closed、view/tabChange、view/select など）は、本体が溜めて応答の後に送る。
  本体が保証するのは、接続の上で応答を知らせより先に書くことだけである。拡張機能の中で応答と知らせを別々の goroutine に渡すと、
  応答の ID を覚える前に知らせを処理しうる（ext/server の OpenPane の戻り値を覚えてから OnView で照らす書き方では、
  応答の直後に溜めた知らせが届くので、3 回に 1 回ほど起きた）。
  ext/server では OpenPaneThen を使い、opened で ID を覚える。ext/server は、応答を待っている間に届いた、
  まだ応答で受け取っていない ID の知らせを溜め、opened の後に OnView へ渡す。
  false（既定）なら、今までどおり分割を頼む前に応答する。中央のポップアップに出すとき（PaneCenter（center）、端末多重化ソフトの外）は、
  指定に依らずその場で応答する。
  Wait の応答は、端末多重化ソフトの操作を待つ期限（tmux と herdr は 2 秒、herdr app の mod は 40 秒）まで遅れうる。
  送るときは、それより短い期限の ctx を渡さない（ext/server の Server.OpenPane）。ループの外の goroutine から送る。
  API 0.35.0 までの本体は Wait を読まずに捨て、分割を頼む前に応答する。拡張機能は initialize の apiVersion を
  VersionLess で 0.36.0 と比べ、古い本体では、続く分割の前に少し待つなどに代える。
- `anchor`（`BufferID`、省ける）: 割るペインを、そのペインの client がタブに持つバッファの ID で指す（API 0.37.0 から）。
  0（省く）なら、今までどおり元の client（その拡張機能へ最後に問い合わせを始めた client）のペインを割る。
  指定すると、本体はそのバッファをタブに持つ編集の client のペインを、Direction と Size のとおりに割る（Size はそのペインの大きさに対する
  百分率のまま）。見比べ（diff/start）の版のバッファを指せば、版のペインの左に木を開ける（mrreview-vi。版のペインの client は版だけをタブに持つ）。
  割るペインが変わるだけで、元の client は変わらない。ペインの中のキーと選んだ項目は元の client の操作で、view/tabChange も元の client の
  タブで送る。Focus が false なら、フォーカスは元の client のペイン（カーソルのあるペイン）に残し、Anchor のペインへは移さない。
  Wait の応答の時機と知らせを溜める振る舞いは、Anchor に依らない。
  本体の知らないバッファか、どの client のタブでもないバッファ（閉じた版など）なら、pane/open を CodeInvalidParams の誤りで断る
  （元の client のペインを割ると、並びが拡張機能の意図と違ってしまうため。拡張機能は Anchor を外して送り直すなどを選べる）。
  Placement が PaneCenter（center） のときと、端末多重化ソフトの外では、中央のポップアップに出す（Anchor の検査はする）。
  API 0.36.0 までの本体は Anchor を読まずに捨て、元の client のペインを割る。拡張機能は initialize の apiVersion を
  VersionLess で 0.37.0 と比べ、古い本体では、版のペインを閉じてから開き直すなどに代える。
- `cells`（`int`、省ける）: 新しいペインの大きさを、部品の窓の桁数（Direction が PaneRight（right） か PaneLeft（left） のとき）か行数（PaneDown（down） のとき）で
  頼む指定である（API 0.40.0 から）。0（省く）なら、今までどおり Size だけで決める。
  部品の窓は、ペインの部品の client の画面のうち、本体が部品を描く範囲である。幅はペインの幅の全体で、行数はペインの行数から
  下のステータス行とコマンドラインの 2 行を除いたものである。窓の中の見出しの行（Component.Title）と、左右の端の 1 桁ずつの余白は、
  窓に含む（一覧と木とテキストの中身を描く幅は Cells − 2 桁、行数は見出しがあれば Cells − 1 行である）。
  ペインとペインの境目の線は含まない。本体は、Cells を元のペインの桁数（行数）と比べて端末多重化ソフトのペインの大きさに直す
  （右と左ならペインの幅が Cells 桁、下ならペインの高さが Cells + 2 行になる）。
  Size は上限として扱う。Cells から決まるペインの大きさが、割るペインの大きさの Size %（Size が 0 なら 50%）を超えるときは、
  その大きさにする。割るペインの大きさは、Anchor があれば Anchor のペインのものである。Size が 99 でも、元のペインに 1 桁（1 行）は残る。
  tmux では桁数（行数）をそのまま頼む（上限は分割の直前の実際のペインの大きさから決める）。
  herdr app では、割るペインの client の桁数（行数）に対する百分率に直して mod へ渡す。mod は狙いとの差が 1 以内なら境目を動かさないので、
  本体は Cells に 1 足した大きさを狙わせ、出来上がりが Cells を下回らない側に寄せる。このため herdr app では 1〜2 桁（行）大きく開くことがある。
  ただし Cells が上限ちょうどか、上限に削られたときは 1 足さないので、herdr app では頼んだ値（上限）より 1 小さく開くことがある。
  また herdr app では、mod の合わせ方で上限を 1 桁（1 行）超えて開くことがある（Size だけで頼むときも同じ）。
  herdr 0.9.0 は分割の大きさを受け付けないので、Size と同じく使わない。
  中央のポップアップに出すとき（PaneCenter（center）、端末多重化ソフトの外、ペインを開けなかったとき）は読まない。
  API 0.39.0 までの本体は Cells を読まずに捨て、Size で割る。拡張機能は、上限のつもりの百分率を Size に入れておけば、
  古い本体でもその百分率で開く。
- `windowToken`（`string`、省ける）: この部品を頼んだコマンドの番号札（CommandExecuteParams.WindowToken）である（API 0.56.0 で足した）。
  扱いは PopupOpenParams.WindowToken と同じである。キーを渡すのは、中央のポップアップに出したときと、API 0.59.0 からは、
  Focus を true にして分割したペインに出したときである。ペインには、本体が中で部品を描き始めた時に渡す。

#### `ViewComponent`

ポップアップに出す表示の部品 1 つである。Kind によって使う項目が違う。

- `kind`（`ViewKind`）
- `title`（`string`、省ける）: ポップアップの枠の上に出す見出しである。空なら出さない。
- `text`（`string`、省ける）: ViewText（text） の本文と、ViewConsole（console） の出力の最初の中身と、ViewInput（input） と ViewFinder（finder） の入力の行の最初の中身である。
  ViewInput（input） と ViewFinder（finder） では改行を含めない。
- `format`（`PopupFormat`、省ける）: ViewText（text） の本文の形式である。PopupMarkdown（markdown） なら、本体はコードの囲みの行だけを除いて出す。
  popup/show と違い、エスケープ（`\_` など）と文字参照（`&nbsp;` など）は解かずにそのまま出す。Highlights が元の Text の位置を指すので、
  文字を除くと色がずれるためである。
- `highlights`（`[]Decoration`、省ける）: ViewText（text） の本文と ViewConsole（console） の出力に色を付ける範囲である。位置は Format の整形の前の Text を指す（4.1 の位置）。
  Markdown で本体が除くコードの囲みの行の中の範囲（始まりか終わりがその行にあるもの）は捨てる。
  Style は 7.1 の色の名前（"keyword"、"diagnostic.error" など）で、知らない名前には色を付けない。
- `items`（`[]ViewItem`、省ける）: ViewList（list）、ViewTree（tree）、ViewFinder（finder） の項目である。ViewTree（tree） では Children で木にする。
- `cursor`（`string`、省ける）: ViewList（list） と ViewTree（tree） で、カーソルを置く項目の ID である（API 0.10.0 で足した）。
  開いたとき（popup/open、pane/open）と view/update で、その項目の行へカーソルを置く。
  空のときと、その項目が画面に出ていない（ID が無いか、閉じた木の項目の子にある）ときは、カーソルを置く行を変えない
  （view/update では、前にカーソルのあった項目を追う）。
  ファイラの「今のファイルの場所まで開いてカーソルを置く」と、h で親の項目へ移るのに使う。他の種類では読まない。
- `preview`（`bool`、省ける）: ViewList（list）、ViewTree（tree）、ViewFinder（finder） で、項目のプレビュー（ViewItem.Preview）を出す欄を持つことを表す
  （API 0.11.0 で足した）。省いても、項目のどれかが Preview を持てば欄を持つ。
  項目が後から届く部品（ファインダー）は、開いたときから true にしておくと、最初の項目が届いたときに窓の幅が変わらない。
  欄を持つ部品の窓は、幅が設定の境目を超えるときだけ広げて右にプレビューを出す。
- `tail`（`bool`、省ける）: ViewText（text） で、開いたとき（popup/open、pane/open）と view/update で、カーソルを最後の行に置くことを表す
  （API 0.20.0 で足した）。末尾に追従する表示（view/append で書き足す出力）を、末尾から見せて追従させて始めるのに使う。
  ext/server の TextLog は、開き直す部品と付け替える部品に立てる。省くと、開いたときは先頭の行に置き、
  view/update では今までの規則（カーソルが最後の行にあれば最後の行）にする。他の種類では読まない。古い本体は読まずに捨てる。
- `input`（`string`、省ける）: ViewConsole（console） の入力の行の最初の中身である（API 0.22.0 で足した）。改行を含めない。view/update では読まない。
- `prompt`（`string`、省ける）: ViewConsole（console） の入力の行の前に置く前置き（"> " など）である（API 0.22.0 で足した）。改行を含めない。空なら置かない。
  view/update で置き換える。
- `history`（`[]string`、省ける）: ViewConsole（console） の入力の履歴の最初の中身（古い順）である（API 0.22.0 で足した）。どの項目も改行を含めない。
  本体は AppendConsoleHistory と同じ規則を当て、空の項目と、同じ中身の古いほうと、ConsoleHistoryMax（1000） を超える古いものを捨てる。
  view/update では読まない。
- `complete`（`bool`、省ける）: ViewConsole（console） で、入力の行の補完を拡張機能が引き受けることを表す（API 0.24.0 で足した）。
  真なら、本体はインサートモードで入力の行が変わるたびと補完のキーで console/complete（ConsoleCompleteParams）を問い合わせ、
  返った候補を補完の候補の一覧に出す。開いたとき（popup/open、pane/open、切り替えの部品の新しい子）だけ読み、
  view/update では読まない。偽か省いた部品は、今までどおり補完しない（<Tab> はタブ文字として入る）。他の種類では持てない。
  古い本体は読まずに捨て、問い合わせない。
- `children`（`[]ViewChild`、省ける）: ViewSwitcher（switcher） の子の列である（API 0.23.0 で足した）。1 つ以上を持つ。他の種類では持てない。
- `selected`（`string`、省ける）: ViewSwitcher（switcher） で選ぶ子の ID である（API 0.23.0 で足した）。開いたとき（popup/open、pane/open）に省くと最初の子、
  部品の全体を置き換える view/update で省くと、選んでいる子を保つ（選んでいた子が無くなったら最初の子）。他の種類では持てない。

#### `ViewKind`

JSON の文字列である。

表示の部品の種類である。

- `"text"`（ViewText）: テキストのバッファである。本体は、編集を禁止したファイルでないバッファとして出し、通常のノーマルモードのキー
  （移動、検索、ヤンク）が効く。
- `"list"`（ViewList）: 項目の一覧である。1 項目を 1 行に出し、<CR> で選ぶと view/select で項目の ID を知らせる。
- `"tree"`（ViewTree）: 項目の木である。子のある項目（HasChildren を含む）の <CR> は開閉で view/expand を送り、
  子の無い項目の <CR> は view/select で ID を知らせる。view/update では、項目の ID で開閉とカーソルの項目を保つ。
- `"input"`（ViewInput）: 1 行の入力である。中身が変わるたびに input/change で知らせ、<CR> で view/select（Item は中身）を送る。
- `"finder"`（ViewFinder）: 入力の行と一覧を組にした部品である（ファジーファインダー。API 0.9.0 で足した）。
  Text は入力の行の最初の中身、Items は一覧の項目（子を持たない）である。
  フォーカスは入力の行に置き、開いた時点でインサートモードにする。入力の行が変わるたびに input/change（Seq 付き）で知らせ、
  拡張機能は絞り込んだ一覧を view/update（同じ Seq 付き）で返す。本体は、最後に知らせた Seq より古い Seq の一覧を出さない。
  view/update は一覧（Items）と見出し（Title）だけを置き換え、入力の行の中身（Text）は読まない（利用者が打ち続けているため）。
  一覧の中のカーソルは <C-n>、<C-p>、<C-j>、<C-k>、<Down>、<Up> で動かし、<CR> で view/select（Item は一覧の項目の ID、
  Input は入力の行の中身）を送る。<Esc> はインサートモードでも閉じる。
- `"console"`（ViewConsole）: 書き足すテキストと 1 行の入力の行を組にした部品である（デバッガーの REPL、ACP のプロンプトと返答の欄。API 0.22.0 で足した）。上に出力（Text と Highlights。view/append で書き足すテキストのバッファ）を、下に入力の行
  （Prompt の後に Input）を置く。開いた時点で入力の行にフォーカスを置いてインサートモードにし、出力は最後の行から見せて末尾に追従する。
  入力の行の <CR>（ノーマルモードとインサートモード）で view/select（Item は入力の行の中身。空でも送る）を送り、
  空でない中身を入力の履歴に積んで入力の行を空にする（モードは変えない）。送ったときは出力を末尾へ戻して追従を続ける。
  入力の行は改行を持たず、貼り付けた改行は空白になる。
  入力の行の <Up> と <Down>（ノーマルモードでは k と j も）で、入力の行の中身で始まる履歴をたどる。ノーマルモードの
  これらのキーは、contributes.popupKeys と子の Key（ViewChild.Key）に同じキーがあれば、そちらを先に引く。
  履歴は部品ごとに本体が持ち、閉じたら捨てる。拡張機能は、開き直すときに受けた中身を History で渡す（AppendConsoleHistory）。
  インサートモードの <Esc> はノーマルモードへ戻り、閉じない。<C-w>w で出力と入力の行の間でフォーカスを移す。
  view/update は出力（Text、Highlights）と Prompt だけを置き換え、Input と History は読まない（利用者が打っているため）。
  Complete を真にして開くと、入力の行を拡張機能が console/complete で返す候補で補う（API 0.24.0 から）。
- `"switcher"`（ViewSwitcher）: ほかの種類の部品を子（Children）として並べ、見出しの行で選んだ 1 つの子だけを出す部品である
  （API 0.23.0 で足した。nvim-dap-view の見出しの行に当たる）。子にできるのは ViewText（text）、ViewList（list）、ViewTree（tree）、ViewConsole（console） で、
  ViewSwitcher（switcher）、ViewInput（input）、ViewFinder（finder） は子にできない。Selected は選ぶ子の ID で、省くと最初の子である。
  本体は子ごとに中身（カーソル、スクロール、木の開閉、入力の行と履歴）を持ち、切り替えても捨てない。
  子を切り替える本体の操作は view.child-next、view.child-prev、view.child-first、view.child-last（既定のキーは ]v、[v、[V、]V）で、
  子の Key、見出しの行の子の名前のクリック、contributes.popupKeys の子を切り替える action でも切り替える。
  利用者が切り替えたら view/childSelect で知らせる。拡張機能が view/update の Selected で替えたときは知らせない。
  置き場所は pane/open の split と center、popup/open の center で、popup/open の cursor は断る。

#### `ViewItem`

一覧か木の項目 1 つである。

- `id`（Go では `ID`、`string`）: 選んだときに view/select で返す値である。部品の中で一意にする。
- `label`（`string`）: 表示の文字列である。改行を含めない。
- `highlights`（`[]ViewSpan`、省ける）: Label の中の色を付ける範囲である。
- `children`（`[]ViewItem`、省ける）: ViewTree（tree） の子の項目である。ViewList（list） では使わない。
- `hasChildren`（`bool`、省ける）: ViewTree（tree） で、Children が空でも子を持つ項目（子を後から読む項目）であることを表す。
  本体は開閉の印を付け、<CR> で開くと view/expand で知らせる。拡張機能は子を読んで view/update で送る
  （ファイラのディレクトリ、DAP の変数の variablesReference）。ViewList（list） では使わない。
- `expanded`（`*bool`、省ける）: ViewTree（tree） で子を開いて出すかの指定である。開閉は本体が項目の ID ごとに持つ。
  省くと、前の木にあった ID の項目は利用者が開閉した状態を保ち、新しく現れた ID の項目は閉じて出す。
  書くと、前の木にあった項目もその状態にする（ファイラの「今のファイルの場所まで開く」、DAP の止まった位置のスコープを開く）。
- `preview`（`*ViewPreview`、省ける）: この項目にカーソルがあるときにプレビューに出すものである（API 0.11.0 で足した）。
  無ければ、プレビューの欄を空にする。古い本体は読まずに捨てる。
- `file`（`*ViewFile`、省ける）: この項目が指すファイルかディレクトリである（API 0.12.0 で足した）。
  あれば、本体は Label の前にファイルの種類のアイコンを付けて描く。キー、コマンド、レジスターのような、
  ファイルを指さない項目では省く。古い本体は読まずに捨て、アイコンを付けない。

#### `ViewSpan`

項目の表示の文字列の中の、色を付けるバイトの範囲 [Start, End) である。

- `start`（`int`）
- `end`（`int`）
- `style`（`string`）: 7.1 の色の名前である。

#### `ViewPreview`

一覧、木、ファインダーの項目 1 つの、プレビューに出すものである（API 0.11.0 で足した）。
拡張機能は出すものの場所だけを渡し、中身は本体が読む。拡張機能が、一覧の全部の項目の中身を先に読まなくてよいためである
（ファイラの 4 万個の項目のディレクトリ）。

  - Buffer があれば、その開いているバッファ（ファイルでないバッファを含む）の今の中身を出す。Path は読まない
  - Path がファイルなら、その中身を出す。開いているバッファのファイルなら、ファイルでなくバッファの今の中身を出す
  - Path がディレクトリなら、その中身の一覧を出す
  - Help があれば、その語の :help の説明を、プレビューの幅に合わせて出す（API 0.48.0 で足した）。Path、Buffer、Line は読まない。
    古い本体は、Path も Buffer も無い項目のある部品を断るので、0.48.0 より古い本体（VersionLess で apiVersion と比べる）には付けない

Line は、出す行（0 から数える）である。あればその行を窓の真ん中に置いて色を付け、無ければ先頭から出す。
本体は、中身を編集を禁止したバッファとして開き、ファイルの種類で構文の色を付ける。大きなファイル、読めないファイル、
バイナリのファイルは、中身を出さずに理由を出す。

- `path`（`string`、省ける）: ファイルかディレクトリのパスである。相対パスは、操作中の client の作業ディレクトリから数える。
- `buffer`（`*BufferID`、省ける）: 開いているバッファの番号である。
- `line`（`*int`、省ける）: 出す行の番号（0 から数える）である。
- `help`（`string`、省ける）: ヘルプの語（ListHelpWord.Word）である。本体に無い語なら、中身を出さずに理由を出す。

#### `ViewFile`

一覧、木、ファインダーの項目 1 つが指すファイルかディレクトリである（API 0.12.0 で足した）。
本体は、これを持つ項目の表示の文字列の前に、ファイルの種類ごとのアイコンを付けて描く。
アイコンの文字と色は本体が決めるので、拡張機能はファイルの種類もアイコンも知らなくてよい。
項目の Highlights は、これまでどおり Label の中のバイトの位置で書く（本体がアイコンの分をずらす）。

ViewItem.Preview（カーソルがあるときに何を見せるか）とは別に持つ。プレビューの無い項目（ファイラの木を狭い窓で出すとき）と、
ファイルを指さないプレビュー（ファイルでないバッファのジャンプ）があるためである。

- `path`（`string`）: ファイルかディレクトリのパスである。本体は、名前と拡張子からファイルの種類を決める（設定の fileTypes を含む）。
  本体はパスの先を調べないので、相対パスでも、無いファイルでもよい。
- `dir`（`bool`、省ける）: ディレクトリなら true である。木では、開いたディレクトリと閉じたディレクトリでアイコンを分ける。

#### `ViewChild`

切り替えの部品（ViewSwitcher（switcher））の子 1 つである（API 0.23.0 で足した）。

- `id`（Go では `ID`、`string`）: 部品の中で一意な空でない文字列で、改行を含めない。子を指す view/update と view/append、子を指す知らせ、
  宣言ファイルの popupKeys の children で使う。
- `title`（`string`）: 見出しの行に出す子の名前である。改行を含めない。
- `key`（`string`、省ける）: その子へ直に切り替えるノーマルモードの 1 つのキー（"S"、"<C-x>" など。キーの表記は popupKeys と同じ）である。省ける。
  部品の中のノーマルモードでだけ効き、contributes.popupKeys と本体の既定のキーより先に引く。見出しの行の名前の後に [S] の形で出す。
  本体は、キーとして読めない表記、2 つ以上のキー、本体の部品の操作と重なるキー（<CR>、<Esc>、:、<C-w>）を持つ部品を、
  popup/open と pane/open では誤りで断り、view/update では捨てる（キーの表記は本体が読むので、Validate では確かめない）。
- `component`（`ViewComponent`）: 子の部品である。Title は読まない（子の名前は ViewChild.Title で出す）。

#### `PanePlacement`

JSON の文字列である。

pane/open で部品を出す場所である（API 0.10.0 で足した）。

- `"split"`（PaneSplit）: 元の client のペインを端末多重化ソフトで分割したペインである（既定）。
  端末多重化ソフトの外と、ペインを開けなかったときは、中央のポップアップに出す。
- `"center"`（PaneCenter）: 中央のポップアップである。popup/open の PopupCenter（center） と同じく、tmux と herdr の中では端末多重化ソフトの
  ポップアップの中の部品の client が描き、外では元の client の画面の中央に描く。開いている間はそれだけを操作し、<Esc> で閉じる。

#### `PaneDirection`

JSON の文字列である。

pane/open でペインを分割する向きである。

- `"right"`（PaneRight）: 元の client のペインの右に開く（既定）。
- `"down"`（PaneDown）: 元の client のペインの下に開く。
- `"left"`（PaneLeft）: 元の client のペインの左に開く。
  見比べの版を左に開く :diffsplit と diff/start と同じ方法で開く（tmux は split-window -h -b、herdr は右に開いてから
  pane.swap で入れ替え、herdr app は mod の left）。Focus が false なら、フォーカスは元の client のペインに残す。
  古い本体（0.34.0 まで）は、知らない向きとして pane/open を CodeInvalidParams の誤りで断る。使う拡張機能は、
  要る版を VersionLess で initialize の apiVersion と比べ、古い本体では PaneRight（right） で開くなどに代える。

#### `PaneOpenResult`

pane/open の result である。

- `view`（`ViewID`）: 開いたペイン（端末多重化ソフトの外では、代わりのポップアップ）の ID である。
- `placement`（`PanePlacement`、省ける）: 応答の時点で部品を出している場所である（API 0.36.0 から）。
  PaneSplit（split） なら分割したペイン、PaneCenter（center） なら中央のポップアップ（PaneCenter（center） を指定した、端末多重化ソフトの外、ペインを開けなかった）である。
  PaneOpenParams.Wait を付けたときは、分割の成否が分かった後の場所である。付けないときは分割の前に応答するので、PaneSplit（split） でも
  後からペインを開けずに中央のポップアップへ移ることがある。続けて別のペインを開く拡張機能は、Wait を付けて、
  PaneCenter（center） なら続く分割を止めるなどを選べる。API 0.35.0 までの本体は送らない（空）。

#### `PaneResizeParams`

pane/resize の params である。

- `panes`（`[]PaneSize`）: 幅を変えるペインを、左から右への並びの順に並べたものである（2 つ以上）。隣り合うペインは、間に境目の線だけを挟んで
  接していなければならない（間に別のペインがあれば断る）。

#### `PaneSize`

pane/resize の 1 つのペインと、その幅の指定である。

- `view`（`ViewID`、省ける）: ペインを、その拡張機能が pane/open で開いた部品の ID で指す。Buffer と併せない。
- `buffer`（`BufferID`、省ける）: ペインを、そのバッファをタブに持つ編集の client のペインで指す（PaneOpenParams.Anchor と同じ）。View と併せない。
- `cells`（`int`、省ける）: 狙いの幅の桁数（境目の線を含まない）である。0（省く）なら Percent か残りで決める。Percent と併せない。
- `percent`（`int`、省ける）: 狙いの幅の、並びの合計（指したペインの桁数の和）に対する百分率（1〜100）である。0（省く）なら Cells か残りで決める。

#### `PaneResizeResult`

pane/resize の result である。

- `cells`（`[]int`）: 動かした後の各ペインの桁数である（PaneResizeParams.Panes と同じ順）。herdr app では、狙いと 1 桁違うことがある。

#### `PopupOpenParams`

popup/open の params である。
本体は、その拡張機能へ最後に問い合わせを始めた clientの画面に出す。
1 つの client に出すポップアップは 1 つで、新しいポップアップは前のものを置き換える（前のものの持ち主へ view/closed を送る）。

- `component`（`ViewComponent`）
- `placement`（`PopupPlacement`、省ける）: 置き場所である。省くと PopupAtCursor（cursor） である。
- `focus`（`bool`、省ける）: PopupAtCursor（cursor） のポップアップに、開いた時点でフォーカスを入れるかである。PopupCenter（center） では常に入れる。
- `windowToken`（`string`、省ける）: この窓を頼んだコマンドの番号札（CommandExecuteParams.WindowToken）である（API 0.56.0 で足した）。
  本体は、番号札の合う窓だけを、そのコマンドの窓とみなし、頼んだ client に出して、窓が出るまでに打ったキーを渡す。
  省くか、本体の知らない値なら、どのコマンドの窓でもないものとして出す。古い本体は読まずに捨てる。

#### `PopupPlacement`

JSON の文字列である。

ポップアップの置き場所である。

- `"cursor"`（PopupAtCursor）: 編集の client の画面の中の、カーソルの近くに浮かべる窓である（既定）。
  Focus が false なら、ホバーと同じく次のキーかカーソルの移動で閉じ、<C-w>w でフォーカスを入れられる。
- `"center"`（PopupCenter）: 中央のポップアップである。開いている間はそれだけを操作する。
  tmux と herdr の中では、端末多重化ソフトのポップアップの中の部品の client が描き、
  外と、端末多重化ソフトのポップアップを開けないときは、編集の client の画面の中央に描く。
  テキストの部品（ViewText（text））の長い行は、設定 lineWrap.enabled に依らず、本体が窓の幅で折り返して描く。中身の行は変わらないので、
  ヤンクした文字列に改行は増えない。一覧と木と切り替えの部品は折り返さない。

#### `PopupOpenResult`

popup/open の result である。

- `view`（`ViewID`）: 開いたポップアップの ID である。

#### `PopupShowParams`

popup/show の params である。
本体は、Buffer がカーソルのあるバッファで、Version が現在のバージョン番号と一致し、カーソルが Position にある場合だけ表示する。
表示は、次のキー入力かカーソルの移動で消す。届いた時点でカーソルが Position から動いているか、
最後の拡張機能の操作の問い合わせの後に次のキーを解釈していれば、既に消えたものとして出さない。
新しい popup/show は、前の表示を置き換える。

- `buffer`（`BufferID`）: 表示の基準にするバッファの番号である。
- `version`（`Version`）: 本文を計算するもとにしたバージョン番号である。
- `position`（`Position`）: 表示の基準にする位置である。
- `text`（`string`）: 本文である。
- `format`（`PopupFormat`）

#### `ProgressReportParams`

progress/report の params である。

- `token`（`string`）: 拡張機能が決めた、1 つの処理を表す識別子である。空にできない。
- `kind`（`ProgressKind`）: 知らせの種類である。
- `title`（`string`、省ける）: 処理の表題（"gopls" の "Loading packages" に当たる短い語）である。begin でだけ読み、report と end では捨てる。
- `message`（`string`、省ける）: 本文（"3/10 files" など）である。report と end で空なら、前の本文のままにする（LSP と同じ）。
- `percentage`（`*int`、省ける）: 0 から 100 の百分率である。省くと（nil）、begin では出さず、report では前の値のままにする。end では読まない。
  範囲の外の値は、本体が 0 か 100 に寄せる。
- `failed`（`bool`、省ける）: end で、処理が成り立たずに終わった（失敗した、取り消した、処理していたプロセスが終わった）ことを表す。
  本体は、終わった印の代わりに失敗の印（symbols の progress.failed）と色（progress.failed）で描く。begin と report では読まない。

#### `ProgressKind`

JSON の文字列である。

progress/report の種類である（LSP の WorkDoneProgressBegin、WorkDoneProgressReport、WorkDoneProgressEnd の kind）。

- `"begin"`（ProgressBegin）: 進み具合を始める。Title を読む。
- `"report"`（ProgressReport）: 続いている進み具合の本文か百分率を変える。
- `"end"`（ProgressEnd）: 進み具合を終える。本体は終わった印を付けて、設定 progress.doneMs のミリ秒の後に消す。

#### `RegisterSetResult`

register/set の result である。中身は無いが、後から項目を足せるように構造体にしている。

項目は無い（`{}`）。

#### `SignSetParams`

sign/set の params である。
本体の持ち方とバージョン番号の扱いは、diagnostic/set と同じである（DiagnosticSetParams）。
1 つの行に複数の印があれば、本体が表示の優先順位を決める。

- `buffer`（`BufferID`）
- `version`（`Version`）: 一覧を計算するもとにしたバージョン番号である。
- `signs`（`[]Sign`）: このバッファについて、この拡張機能が付ける印のすべてである。

#### `Sign`

行に付ける 1 つの印である。

- `line`（`int`）: 0 から数えた行の番号である。
- `kind`（`SignKind`）

#### `SignKind`

JSON の文字列である。

行に付ける印の種類である。名前は仮である。

- `"breakpoint"`（SignBreakpoint）: ブレークポイントである。
- `"breakpointUnverified"`（SignBreakpointUnverified）: デバッグアダプターが検証できなかったブレークポイントである。
- `"executionPoint"`（SignExecutionPoint）: デバッグ対象が停止した位置である。

#### `StatusLineSetParams`

statusline/set の params である。

- `part`（`string`）: 部品の ID である。宣言ファイルの contributes.statusline で足した ID を書く。
- `text`（`string`）: 部品の中身の文字列である。空なら部品を出さない（lualine の cond が偽の部品と同じ）。
  本体は 1 行で描くので、改行とタブなどの制御文字は空白 1 つに置き換える（StatusLineText）。
- `style`（`string`、省ける）: 部品を描く色の名前（本体の色の名前のどれか。`vi-imitation --docs usage 見た目の設定`）である。
  本体は、ステータス行の色の上に、この名前の色を重ねる（本体の部品の色と同じ規則）。
  空なら、利用者の設定の statusline.ext の色を使う。本体の知らない名前なら、色を重ねない。
  状態に応じて色を変える部品（lualine の mrreview の drift の警告）は、送るたびに名前を変える。

#### `ViewAppendParams`

view/append の params である（API 0.20.0 で足した）。

本体は、開いたテキストの部品（ViewText（text））の中身か、書き足すテキストと入力の行の組（ViewConsole（console）。API 0.22.0 から）の出力の末尾へ
Text を書き足す。部品の全体を送り直さない。ViewConsole（console） では、入力の行の中身、カーソル、モードを変えない。
中身の末尾が改行で終わっていなければ、その行に続ける。行の数え方と上限は AppendViewText と ViewTextOverflow のとおりで、
行数が ViewTextMaxLines（10000） を超えたら古い行から捨て、1 行が ViewTextMaxLineBytes（4096） を超えたら文字の境目で次の行へ送る。
書き足す前に部品のカーソルが最後の行にあれば、書き足した後の最後の行へカーソルを動かして末尾に追従し、
利用者が最後の行より上へカーソルを動かしている間は、見ている行とカーソルを動かさない。
閉じた後、知らない ID、テキストと ViewConsole（console） でない部品への書き足しは、view/update と同じく黙って捨てる。
Format が Markdown の部品へ書き足したテキストは、コードの囲みの行を除かずにそのまま出す。

閉じた部品を開き直したときに中身を戻すには、拡張機能の側で写しを持つ（ext/server の TextLog）。

- `view`（`ViewID`）
- `child`（`string`、省ける）: 切り替えの部品（ViewSwitcher（switcher））の子の ID である。見えていない子にも書き足す（API 0.23.0 から。
  古い本体は空でない Child の書き足しを捨てる）。知らない子と、テキストと ViewConsole（console） でない子への書き足しは捨てる。
- `text`（`string`）: 書き足すテキストである。改行を含んでよい。不正な UTF-8 を含む通知は、本体がログに残して捨てる。
- `highlights`（`[]ViewSpan`、省ける）: Text の中の色を付ける範囲である。位置は Text の中のバイトの位置で、Text の外を指せない。
  色の違う断片を 1 件の中に並べて持てる（DAP の stdout と stderr）。

#### `ViewCloseParams`

view/close の params である。

- `view`（`ViewID`）

#### `ViewUpdateParams`

view/update の params である。
本体は、部品の種類が開いたときと同じ場合だけ置き換える。
一覧と木では、カーソルのあった項目の ID が新しい中身にもあれば、その項目の行へカーソルを置く。無ければ、行の番号を行数に収まる範囲で保つ。
テキストと入力の行では、行の番号を保つ。ただしテキストでカーソルが最後の行にあれば、新しい中身の最後の行へ置く
（書き足した出力の末尾を追う）。木の開閉の状態は、項目の ID ごとに保つ（ViewItem.Expanded）。

ViewFinder（finder） では、一覧（Items）と見出し（Title）だけを置き換え、Component.Text は読まない。
Seq は、この一覧がどの入力に答えたものかを、input/change の Seq（開いたときの中身なら 0）で表す。
本体は、最後に送った input/change の Seq より小さい Seq の view/update を捨てる（古い入力への一覧を出さない）。
同じ Seq の view/update は何度送ってもよい（候補を読みながら一覧を送り直すとき）。
前の view/update より大きい Seq の一覧では、カーソルを先頭の項目へ置き、同じ Seq なら項目の ID で保つ。
ViewFinder（finder） 以外では、Seq で view/update を捨てない。テキストの部品では、当てた中身の印として覚え、その中身の中で打ったキーの
view/key の Seq（ViewKeyParams.Seq）に入れる（API 0.41.0 から）。

ViewConsole（console） では、出力（Text、Highlights）と前置き（Prompt）だけを置き換え、入力の行（Input）と履歴（History）は読まない
（利用者が打っているため）。出力のカーソルは、テキストと同じく最後の行にあれば（Tail なら常に）新しい中身の最後の行へ置く。

ViewSwitcher（switcher）（API 0.23.0）では、Child があれば Component をその子の部品として、その子だけを置き換える（見えていない子でもよい）。
子の部品の種類が開いたときと違うか、知らない子なら捨てる。Child が無ければ部品の全体を置き換え、同じ ID の子は状態を保ったまま
中身を置き換え、無くなった ID の子は捨て、新しい ID の子は作る。Selected を書けばその子を選び（view/childSelect は送らない）、
書かなければ選んでいる子を保つ。子を並べ直したときは、見出しの行の並びも替える。
Component を children の無い switcher にして Selected だけを書くと、子の中身を変えずに選ぶ子だけを替える（SelectsOnly）。
全体の置き換えは、テキストと console の子の中身（書き足した出力）も送った中身で置き換えるので、選ぶ子だけを替えるときはこの形を使う。

- `view`（`ViewID`）
- `component`（`ViewComponent`）
- `seq`（`uint64`、省ける）
- `child`（`string`、省ける）: ViewSwitcher（switcher） の子の ID である（API 0.23.0 で足した）。あれば Component はその子の部品である。
- `loading`（`bool`、省ける）: ViewFinder（finder） の一覧で、拡張機能が Seq の入力への候補をまだ足している途中（ファイルの一覧の読み込み、rg の検索）
  であることを表す（API 0.44.0 で足した）。足し終えた一覧では省く。
  本体は、マクロとドットリピートの再生中の <CR> を、Seq が今の入力に答え、Loading が偽の一覧が届いた時点で確定させ、
  その一覧が空でも、空の Item の view/selectSync を送る。真の間は、一覧が空でなくても選ばずに待つ。
  省く拡張機能（0.43.0 まで）の一覧は、今の入力に答えた時点で足し終えたものとして扱う。

#### `VirtualTextSetParams`

virtualText/set の params である。

- `buffer`（`BufferID`）
- `version`（`Version`）: 一覧を計算するもとにしたバージョン番号である。
- `virtualTexts`（`[]VirtualText`）: バッファ全体について、この拡張機能が出す仮想テキストの一覧である。同じ位置の inline と overlay は、一覧の順に描く
  （inline より先の overlay は inline の文字の上に重なり、後の overlay は inline の後ろの文字に重なる。Neovim の extmark を置いた順と同じ）。
  行末の位置の overlay の上には eol を描く。
  空（nil を含む）なら、その組の仮想テキストを消す。
- `hideModes`（`[]Mode`、省ける）: この一覧を無いものとして扱うモードの名前である（API 0.32.0 で足した）。
  ModeInsert（insert） を書くと、インサートモードの窓では描かず、列の数え方にも数えない。空なら、どのモードでも描く。
  古い本体（0.31.0 まで）は読まずに捨てる。

#### `VirtualText`

バッファの 1 つの位置に出す仮想テキストである。
本体は、仮想テキストのセルに、本文の構文の色、診断、検索の一致、範囲の色、選択の色を重ねず、Chunks の色だけで描く
（Neovim の hl_mode の既定の "replace"）。HLMode が combine なら、下のセルの色の上に重ねる。

- `position`（`Position`）: 仮想テキストを付ける位置である。Line がバッファの外なら描かない。
  Byte が文字の途中を指すときは、その文字の位置として扱う。行の長さを超えれば行末の位置にする。
- `placement`（`VirtualTextPlacement`）: 置き方である。
- `chunks`（`[]VirtualTextChunk`）: 描く文字列の並びである。
- `offset`（`int`、省ける）: overlay の仮想テキストを描き始める列を、位置の文字の最初のセルから右へずらす列数である（API 0.29.0 で足した）。
  位置の文字の最初のセルから描き始めの列の前までのセルは覆わず、本文（タブ文字の記号、行末の記号、選択の色）が残る。
  タブ文字の途中の列や、空白だけの行の行末より右の列に、1 文字だけを重ねるのに使う（Neovim の virt_text_win_col に近いが、
  窓の列ではなく本文の位置から数えるので、横のスクロールと行の折り返しでは本文と一緒に動く）。
  行を折り返すときは、位置の文字の見た目の行の右の端で切る。負の値と、overlay でない置き方での 0 でない値は、Validate が誤りにする。
  古い本体（0.28.0 まで）は読まずに捨て、位置の文字の最初のセルから描く。
- `hlMode`（Go では `HLMode`、`VirtualTextHLMode`、省ける）: 下のセルの色との合わせ方である。空なら replace である。
  知らない値は、知らない置き方（Placement）と同じく Validate が誤りにし、本体は通知の全体を捨てる（前の一覧を残す）。
  後の版で値を足したら、使う拡張機能は initialize の apiVersion を見てから送る。
  古い本体（0.28.0 まで）は読まずに捨て、replace で描く。

#### `VirtualTextPlacement`

JSON の文字列である。

仮想テキストの置き方である（Neovim 0.12.5 の nvim_buf_set_extmark の virt_text_pos）。

- `"inline"`（VirtualTextInline）: 位置の文字の前に差し込み、後ろの本文を右へずらす（virt_text_pos の "inline"）。
  位置が行の長さ以上なら、行の最後の文字の後ろに出す。本文と同じく、行を折り返すときは折り返し、横のスクロールでは一緒に送る。
  カーソルは仮想テキストの上に置かない。
- `"eol"`（VirtualTextEOL）: 行末の後ろに 1 列空けて出す（virt_text_pos の "eol"）。位置の行だけを読み、バイトは並べる順にだけ使う。
  同じ行に複数あれば、位置のバイトの順（同じなら一覧の順）に 1 列ずつ空けて並べる。行を折り返すときも見た目の行を増やさず、
  右の端で切る。
- `"overlay"`（VirtualTextOverlay）: 位置の文字の列から、本文を右へずらさずに重ねて描く（virt_text_pos の "overlay"）。
  行末より右にもはみ出して描き、見た目の行の右の端で切る。

#### `VirtualTextChunk`

仮想テキストの、同じ色で描く 1 つの文字列である（Neovim の virt_text の [text, hl_group] の組）。

- `text`（`string`）: 描く文字列である。改行、復帰、タブ文字は空白 1 つとして描く。ほかの制御文字は、本文と同じく ^A の形で描く。
- `style`（`string`、省ける）: 色の種類の名前（Decoration.Style と同じ名前の表）である。空なら名前の色を付けない。
- `attr`（`*TextAttr`、省ける）: 名前の色の上に重ねて直に付ける色と飾りである（TextAttr）。nil なら付けない。

#### `VirtualTextHLMode`

JSON の文字列である。

仮想テキストのセルの色と、その下のセルの色の合わせ方である（Neovim 0.12.5 の nvim_buf_set_extmark の hl_mode）。

- `"replace"`（VirtualTextReplace）: 下のセルの色を使わず、Chunks の色だけで描く（hl_mode の "replace"。既定）。
- `"combine"`（VirtualTextCombine）: 下のセルの色（本文の構文の色、検索の一致、選択の色、見比べの色など）の上に Chunks の色を重ねる
  （hl_mode の "combine"）。Chunks の色に無い背景と飾りは、下のセルのものが残る。overlay と eol で使い、inline では replace と同じである
  （inline の文字の下に本文のセルは無い）。API 0.29.0 で足した。

#### その他の定数

- `1000`（MaxCompletionItems）: 本体が 1 つの completion/request の答えから持つ候補の数の上限である（仮）。
  本体と拡張機能が同じ値を使い、拡張機能が切った数と本体が切る数を食い違わせない。
- `text`（CompletionKindText）
- `method`（CompletionKindMethod）
- `function`（CompletionKindFunction）
- `constructor`（CompletionKindConstructor）
- `field`（CompletionKindField）
- `variable`（CompletionKindVariable）
- `class`（CompletionKindClass）
- `interface`（CompletionKindInterface）
- `module`（CompletionKindModule）
- `property`（CompletionKindProperty）
- `unit`（CompletionKindUnit）
- `value`（CompletionKindValue）
- `enum`（CompletionKindEnum）
- `keyword`（CompletionKindKeyword）
- `snippet`（CompletionKindSnippet）
- `color`（CompletionKindColor）
- `file`（CompletionKindFile）
- `reference`（CompletionKindReference）
- `folder`（CompletionKindFolder）
- `enumMember`（CompletionKindEnumMember）
- `constant`（CompletionKindConstant）
- `struct`（CompletionKindStruct）
- `event`（CompletionKindEvent）
- `operator`（CompletionKindOperator）
- `typeParameter`（CompletionKindTypeParameter）
- `key`（HelpKindKey）
- `command`（HelpKindCommand）
- `option`（HelpKindOption）
- `action`（HelpKindAction）
- `operation`（HelpKindOperation）: 読み込んだ拡張機能のオペレーター、モーション、テキストオブジェクトの ID である（宣言ファイルの contributes）。
- `section`（HelpKindSection）: 使い方の文書（docs/usage.md）の節の名前である（API 0.48.0 で足した）。
- `3`（SocketFDStart）: EnvSocketFDs（VI_IMITATION_SOCKET_FDS） で引き継ぐ最初のファイル記述子の番号である。
  0〜2 は標準入出力で、本体との通信に使う。
- `-32001`（ErrorCodeReadOnly）: 編集を禁止したバッファへの buffer/edit を本体が断るときの、誤りの応答の code である。
  JSON-RPC 2.0 で実装が定める誤りの範囲（-32000〜-32099）の値である。message は画面に出すものと同じ E21 の文言である。
  編集の無い（NoLines と EndOfLine だけの）要求も断る。
  版の不一致（BufferEditResult の Applied が false）と違い、新しい版で作り直しても通らないので、拡張機能は繰り返さない。
  ext/server を使う拡張機能は、server.IsReadOnly で見分けられる。
- `100`（DefaultDecorationPriority）: Priority を省いた（nil の）範囲の重ねる順である。
  Neovim 0.12.5 の vim.hl.priorities の treesitter（100）と同じにし、構文の色を送る tree-sitter の拡張機能は省いて送る。
  0.29.0 までの拡張機能の範囲もこの値になるので、前と同じく拡張機能の ID の順に重なる。
- `65535`（MaxDecorationPriority）: Priority の最大の値である（Neovim の extmark の priority の最大と同じ）。
- `-32002`（ErrorCodePaneUnsupported）: 端末多重化ソフトがペインの大きさを変えられないときに、本体が pane/resize を断る誤りの応答の code である
  （API 0.46.0 で足した）。JSON-RPC 2.0 で実装が定める誤りの範囲（-32000〜-32099）の値である。
  端末多重化ソフトの外、herdr（CLI）、resize を知らない古い herdr app の mod のときに返す。同じ環境で繰り返しても通らない。
  ext/server を使う拡張機能は、server.IsPaneUnsupported で見分けられる。
- `1000`（ConsoleHistoryMax）: ViewConsole（console） の入力の履歴の件数の上限である（仮）。超えたら古いものから捨てる。
- `4194304`（ViewAppendJoinMaxBytes）: つないだ 1 件の大きさ（ViewAppendSize）の上限（仮に 4 MiB）である。
  改行の無い出力は行数の上限で捨てられないので、上限を置かないと 1 件が際限なく大きくなる。
  本体が受け取る 1 件のメッセージの上限（64 MiB。
  本文が最大 6 倍（制御文字の \u00XX）になっても収まる値にした。拡張機能の側（TextLog）がつないだ 1 件を送っても、上限に当たらない。
- `10000`（ViewTextMaxLines）: 書き足すテキストの部品 1 つが持つ行数の上限（仮に 10000）である。
  超えたら古い行から捨てる。
- `4096`（ViewTextMaxLineBytes）: 書き足した 1 行のバイト数の上限（仮に 4096）である。
  超えたら文字の境目で次の行へ送る。改行の無い出力で 1 行が際限なく伸び、描画のたびの折り返しが重くなるのを避ける。
- `150`（WindowNotifyIntervalMs）: 本体が window/change を同じ拡張機能へ続けて送るときの、送る間隔の下限のミリ秒である（仮）。
  nvim-treesitter-context（オーナーの nvim に入っているコミット 8decd73460d26ef0a0befb745d022dd1fc2c38b8）の
  lua/treesitter-context.lua の throttle_by_id の 150 ミリ秒に合わせた。
- `64`（MaxBandLines）: band/set の 1 つの帯に書ける行の数の上限である（仮）。超えた帯は、本体がログに残して捨てる。
<!-- generated:types:end -->
