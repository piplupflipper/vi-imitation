[基本設計](../basic-design.md)

## 2. 本体のパッケージ構成

![パッケージは 4 つの層に分け、上の層だけが下の層を import する](../img/packages.svg)

**図 2　パッケージは 4 つの層に分け、上の層だけが下の層を import する。**
同じ層のパッケージどうしは import しない。
緑の箱は、拡張機能の作者が import する公開のパッケージである。

図 2 に描いたパッケージの責務は、次のとおりである。

| パッケージ | 責務 | 責務の外 |
|---|---|---|
| `internal/buffer` | テキストの保持、編集の適用、バージョン番号、アンドゥの履歴 | 現在のカーソル、モード、画面 |
| `internal/rpc` | JSON-RPC のメッセージの読み書き、リクエストとレスポンスの対応付け | メッセージの中身の意味 |
| `ext` | 拡張機能 API の型と、拡張機能の側で使う補助の関数 | 本体の内部の型 |
| `internal/editcmd` | キー入力の型と、キーの列から解釈した編集コマンドの値の型 | キーの解釈、値の実行 |
| `internal/input` | キーの列から編集コマンドの値への解釈 | バッファの変更、端末のバイト列の解読（`internal/term`） |
| `internal/command` | 編集コマンドの値の実行、レジスター、ドットリピートとマクロの記録 | キーの解釈、画面 |
| `internal/ui` | 端末への描画、Markdown の文書を表示用の行にする整形 | バッファの変更、表示のデータの保持と位置のずらし（`internal/editor`） |
| `internal/term` | 端末の制御（raw モード、代替画面、端末のバイト列からキーへの解読、`internal/ui` の格子の差分の出力） | 画面の内容の組み立て、編集の状態 |
| `internal/exthost` | 拡張機能のプロセスの起動、監視、期限、再起動、差分の送信 | 個々の拡張機能の機能 |
| `internal/config` | 設定ファイル、拡張機能の宣言ファイル、配色のファイルの読み込み | 設定の適用 |
| `internal/editor` | イベントループ。ほかのパッケージの部品をつなぎ、キー入力と拡張機能からのメッセージを 1 件ずつ処理 | 個々の部品の中身 |

`internal/buffer` は、アンドゥの履歴の単位ごとに、呼び出し側が渡した変更の前のカーソルの位置を記録する。

`internal/editcmd` の型は、`internal/input` と `internal/command` が共有する。
編集コマンドの値の種類は、基本設計 3「キー入力の処理」の表にある。

`internal/ui` が描くのは、バッファの表示領域、印の列、行番号の列、ステータス行、コマンドラインの行、浮かべた窓などである。
拡張機能が渡す表示のデータの描き方は基本設計 6.7「表示のデータ」、Markdown の整形は基本設計 7.2「Markdown の整形」にある。

`internal/term` は、`internal/ui` を import するので、`internal/editor` と同じ層に置き、`internal/editor` を import しない。
`internal/term` を使うのは、編集の client（`internal/client`）である。

`internal/config` が読み込む配色のファイルには、同梱の配色も含む（基本設計 7.1「見た目の設定」）。

次の表のパッケージは、図 2 に描いていない。

| パッケージ | 層 | 責務 | 責務の外 |
|---|---|---|---|
| `internal/option` | 土台 | 設定の表、値の型、値を文字列から読む規則、1 つの範囲の値の入れ物（`option.Values`） | 値の保持と適用（`internal/editor`）、Vim の名前から正規の名前への対応（`internal/command/ex` の `:set` の別名） |
| `internal/editorconfig` | 土台 | 開いたファイルに当たる `.editorconfig` の探索と読み取り、EditorConfig の仕様の glob の解釈 | 項目と本体の設定との対応付け（`internal/editor`） |
| `internal/scroll` | 土台 | 表示領域の縦の位置の数え方 | 行の高さの数え方、カーソルの列と望みの列、横の位置 |
| `internal/fold` | 土台 | 1 つのバッファの折りたためる範囲と開閉の状態の表（`fold.Table`）と、見比べている 2 つのバッファの表の組（`fold.Pair`） | バージョン番号の扱い（`internal/editor`）、閉じた行の描き方（`internal/ui`）、カーソル（`internal/command`） |
| `internal/pattern` | 土台 | 検索のパターンの型（`pattern.Pattern`）、大文字と小文字を区別するかの判定、コンパイル | 設定の値の読み取り（`internal/command/ex` の `State.IgnoresCase`）、直前のパターンの保持（`ex.State.LastPattern`）、一致の探し方（`internal/command/target`） |
| `internal/snippet` | 土台 | スニペットの本文の書式の読み取りと、入れるテキストと入力位置の並びへの展開 | JSON ファイルの読み込み（`internal/config`）、バッファへの挿入と入力位置の移動（`internal/editor`）、字下げの設定（`internal/command` の `State.SnippetLayout`） |
| `ext/expand` | 土台（`ext` と同じ層） | 拡張機能の設定の値の中の変数の収集、検査、展開 | 変数の意味（呼び出す側が `expand.Resolver` で指定）、値を利用者に聞く処理 |
| `ext/project` | 土台（`ext` と同じ層） | ファイルのパスからの、プロジェクトの根、プロジェクトの中の実行ファイル、Python の仮想環境の探索 | 入れ方の案内（mise）、作業ディレクトリの決定、外部のコマンドの起動 |
| `ext/childproc` | 土台（`ext` と同じ層） | プログラムが終わるまで終わらない 1 つのスレッドの上での、子プロセスの起動 | プロセスグループと `Pdeathsig` のシグナルの決定、子プロセスの停止と回収 |
| `ext/listtext` | 土台（`ext` と同じ層） | 一覧の項目の表示の文字列にある改行と不正な UTF-8 の置き換え、絞り込みの入力の語への分割 | 語と項目の一致の判定、点数、並べ替え（一覧を出す拡張機能） |
| `internal/diff` | 機能 | 2 つのバッファの差分の計算、行の対応の表、`do` と `dp` の編集（基本設計 6.8「diff」） | 表示 |
| `internal/extmgr` | 機能 | 拡張機能の取得、ビルド、更新、削除と、ロックファイル（基本設計 5.6「拡張機能の管理」） | 拡張機能のプロセスの管理（`internal/exthost`） |
| `internal/persist` | 機能 | 状態のファイルの形式、読み書き、許可属性、書き換えのロック | 状態のファイルの置き場所の決め方（`internal/config` の `StateDir`）、履歴のバイト列の中身（`internal/buffer` の `MarshalHistory` と `RestoreHistory`）、読み書きの時点（`internal/editor`） |
| `internal/complete` | 機能 | 1 行の中身とカーソルの上で働く、補完の状態と規則 | 問い合わせの送り方（`internal/exthost`）、キーの解釈とマクロの記録（`internal/command`）、描画（`internal/ui`）、照合の関数（`ext.MatchCompletion`） |
| `internal/mux` | `internal/server` より下 | 端末多重化ソフトの操作。tmux 用、herdr 用、herdr app 用の実装（基本設計 1.3「端末多重化ソフトの操作」） | どのペインに何を出すか |
| `internal/tsparser` | `internal/extmgr` より上 | tree-sitter のパーサの取得、ビルド、読み込み | 置き場所とロックファイルのパスの決め方、設定の読み方、読み込んだ文法の使い方 |
| `internal/protocol` | 組み立て | server と client の間のメッセージと、接続のインターフェース | メッセージの意味の処理 |
| `internal/server` | 組み立てと入口の間 | server のソケットの待ち受け、client の接続の管理、client ごとのタブの並び、client からのキーのイベントループへの受け渡し | 端末 |
| `internal/client` | 組み立てと入口の間 | server への接続、キーの送信、画面の内容の受信と端末への出力 | 編集の状態 |

`internal/protocol`、`internal/server`、`internal/client` の層は、import の関係で決めている（#182）。

- `internal/protocol` は、`internal/editcmd` と `internal/ui` を import するので、`internal/editor` と `internal/term` と同じ「組み立て」の層に置く。ソケットの上の接続では、メッセージの区切りのために、土台の `internal/rpc` も import する（#190）
- `internal/server` は `internal/editor` を import する。`internal/client` は `internal/term` を import する。このため、2 つは「組み立て」と「入口」の間の層に置く
- `internal/server` と `internal/client` は同じ層なので、互いに import しない。どちらも `internal/protocol` を import し、`cmd/vi-imitation` が両者をつなぐ

`internal/protocol` のメッセージは、接続の始めの Hello、キー、画面の内容、クリップボードへの書き込みなどである。
全部の種類は、`internal/protocol` の `ClientMessage` と `ServerMessage` の doc コメントにある。
接続の実装は、1 つのプロセスの中の接続（チャネル）と、server のソケットの上の接続（JSON-RPC）である。
画面を格子の差分にして送る処理も、このパッケージにある（基本設計 1.2「server と client」）。

`internal/server` は、client から届いたキーに、接続ごとに割り当てた識別子（`editor.ClientID`）を付けてイベントループへ渡す（基本設計 2.1「並行処理の方針」）。

`internal/diff` は、`github.com/aymanbagabas/go-udiff` を使い、土台の `internal/buffer` だけを import する（#185）。

`internal/option` の設定の表は、項目ごとに、名前、型、範囲（エディタ全体かバッファごとか）、既定値を持つ（#264、基本設計 7.3「設定の表」）。
この表は、`internal/config` と `internal/command/ex` の両方が参照する。
本体のファイルの種類ごとの既定（`option.FileTypeDefaults`）も、このパッケージにある（#318）。

`internal/persist` が扱う状態のファイルは、アンドゥの履歴のファイルと、カーソルの位置と入力の履歴を持つ `state.json` である（#319、基本設計 4.10「アンドゥの履歴、カーソルの位置、入力の履歴の保存」）。
このパッケージは、このリポジトリの他のパッケージを import せず、`internal/editor` だけが使う。

`internal/editorconfig` は、`.editorconfig` を親のディレクトリへ順に探し、ファイルに当たる項目を、名前と値の文字列で返す（#318、基本設計 7.3「バッファごとの項目の初めの値」）。
glob の解釈は、外部ライブラリを足さずに、このパッケージの中に書いている。
他のパッケージは import しない。

`internal/scroll` は、描画（`internal/ui`）とスクロールの操作（`internal/command`）が同じ数え方を使うために、土台の層に置く（#337、基本設計 6.7「スクロールと余白」）。
この 2 つは同じ層にあり、互いを import しない。
`internal/scroll` は、他のパッケージを import しない。
表示領域の縦の位置は、最初の行と、最初の行の途中から見せる見た目の行の数で表す。
数えるのは次の位置で、Neovim 0.12.5 の `move.c` の実装を移植している。

- カーソルを、余白を残して表示領域に入れる位置
- `zt`、`zz`、`zb` の位置
- `<C-e>` と `<C-y>` の位置と、見た目の行で送るページ単位のスクロールの位置
- 余白の外へ動かすカーソルの行

行の高さは、呼び出し側が、行ごとの見た目の行の数で渡す。

`internal/fold` も、描画（`internal/ui`）と、上下の移動とスクロール（`internal/command`）が同じ数え方を使うために、土台の層に置く（#763、基本設計 6.7「折りたたみ」）。
他のパッケージは import しない。
`fold.Table` は、拡張機能ごとの一覧の置き換えと開閉の引き継ぎ、開閉の操作（`za` など）、隠した行を除いた行の数え方、編集で位置をずらす規則を持つ（#778）。

`internal/pattern` は、検索（`internal/command/target`）、Ex コマンド（`internal/command/ex`）、一致の色付け（`internal/editor`）が同じ判定でパターンをコンパイルするために、土台の層に置く（#812、基本設計 6.7「大文字と小文字の区別」）。
import するのは、標準ライブラリだけである。
`pattern.Pattern` は、パターンと、それを `*` か `#` が決めたかの組である。
大文字と小文字を区別するかは `pattern.Case` が判定し、パターンの中に大文字があるかは `pattern.HasUpper` が判定し、コンパイルは `pattern.Compile` が行う。

`internal/snippet` は、`internal/config`（JSON ファイルの検査）、`internal/command`（字下げ）、`internal/editor`（挿入）が本文の書式を使うために、土台の層に置く（#820、基本設計 6.3「スニペット」）。
他のパッケージは import しない。
読む書式は、VS Code と LSP 3.17 の構文から、変数と変換を除いたものである。
言語サーバーの本文（`snippet.ParseServer`）では、VS Code が値を決めている変数の表 `knownVariables` に無い名前の変数を、名前を入れて読む。
`${a:既定}` の形なら、名前でなく既定の文字列を入れる。
表にある名前の変数（`TM_FILENAME` など）と変換は、言語サーバーの本文でも誤り（`snippet.ErrUnsupported`）にする。
入れるテキストは、字下げに合わせて作る。

`ext/expand`、`ext/project`、`ext/childproc`、`ext/listtext` は、拡張機能の作者に見せる補助なので、`internal` の下でなく `ext` の下に置く。
どれも標準ライブラリだけを import し、`ext` も import しない。
本体（server）が使うのは、`ext/childproc` だけである。

`ext/expand` は、拡張機能の設定の値（JSON の値の全体）の中の変数（`${名前}`、`${名前:引数}`）を集め、評価せずに確かめ、1 回の展開として評価して置き換える（#403、基本設計 6.7「設定の文字列の変数の展開」）。
変数のうち `${env:名前}` の読み方は、このパッケージが持つ。

`ext/project` は、次のものを探す（#406、基本設計 6.7「プロジェクトの根と実行ファイルの探索」）。

- プロジェクトの根。目印の名前の列で、親のディレクトリへたどる
- プロジェクトの中の実行ファイル。Python の仮想環境の `bin`、`node_modules/.bin`、PATH を調べる
- Python の仮想環境

`ext/childproc` の関数 `childproc.OnSpawnThread` は、`Pdeathsig`（Linux の、親が終わったときに子へ送るシグナル）を指定した子プロセスの起動に使う（#977）。
`Pdeathsig` は、子プロセスを起動したスレッドが終わったときにも送られるためである（golang/go#27505）。
ACP、DAP、ファイラー、整形ツール、LSP の拡張機能と、`git` と `go` を起動する `internal/extmgr` が、このパッケージを使う。

`ext/listtext` は、ファジーファインダー、git、LSP、DAP の拡張機能が、一覧の部品に出す文字列を同じ規則で整えるために使う（#977）。
関数 `listtext.CleanLabel` は、改行を空白にし、不正な UTF-8 を置き換える。
部品の検査（`ext.ViewComponent` の `Validate`）が、改行を含む `label` を誤りにするためである。
関数 `listtext.ParseQuery` は、入力を空白で語に分け、大文字のある語だけを、大文字と小文字を区別する語にする。

`internal/tsparser` は、利用者の手元でパーサを取得し、ビルドして読み込む（FR-142、#522、基本設計 6.1「利用者の設定に並べたパーサ」）。
tree-sitter の拡張機能と、markdown の描画の拡張機能（基本設計 6.13「markdown の描画」）が共有する。
持っている処理は、次のとおりである。

- パーサの取得（`extmgr.Checkout`）
- C コンパイラでのビルドと、`dlopen` での読み込み
- 取得したコミットのロックファイル
- 置き場所の flock
- 進み具合の知らせ

置き場所とロックファイルのパス、設定、読み込んだ文法の使い方は、拡張機能が `Env` と `Preparer.Load` で渡す。

`internal/tsparser` は、`internal/extmgr`（取得とロックファイルの書き方）と `ext`（進み具合の型）を import するので、`internal/extmgr` より上の層に置く。
cgo（`dlopen`）を使うので、import するのは cgo を使う拡張機能（Makefile の `CGO_EXTENSIONS`）だけである。
本体（server）と、ほかの `internal` のパッケージは import しない。

`internal/complete` は、インサートモードの補完（FR-420）と、`console` の部品の入力の行の補完（FR-297）が共有する（#671、基本設計 6.3「補完の処理の分担」）。
次の規則などを持つ。

- 問い合わせるか閉じるかの判定
- 答えの当て方と捨て方、絞り込み、選んだ候補を保つこと
- キーの振り分け
- 候補を入れるキーの列と、マクロに記録するキーの列

`internal/complete` は `internal/editcmd` だけを import し、同じ層の `internal/command` と `internal/ui` は import しない。
使うのは `internal/editor` である。

Go は、パッケージが互いを import する循環を、コンパイルエラーにする。
層を決めておくのは、実装の途中で循環に行き当たるのを避けるためである。

`internal` という名前のディレクトリの下のパッケージは、このリポジトリの外から import できない。
これは Go の仕様である。
拡張機能の作者に見せる型だけを `ext` に置き、それ以外を `internal` の下に置くことで、公開した API だけに互換性を保つ対象を絞る。

端末の制御には既存の端末のライブラリを使わず、本体が自前で書く（#9）。
`golang.org/x/term` で端末を raw モードにし、画面への出力は ANSI のエスケープシーケンスで書く。

端末のバイト列からキーへの解読も、`internal/term` が持つ。
ESC の単独と ESC で始まる列の区別は、読み取りの時間に依存するので、端末の読み取りと同じパッケージに閉じ込める。

画面への出力は、前回の格子から変わったセルだけを書く（`internal/term` の `Painter`）。
既定の属性の空白は、空白の文字を並べずに、消す制御シーケンスで書くことがある（#297）。

- 変わったセルから行末までが既定の空白なら、EL（`ESC [ K`）で消す
- 行の途中で、変わった既定の空白が、前回の全角文字の右の半分の列を含むなら、ECH（`ESC [ n X`）で消す

どちらも、消す前に属性を既定に戻す。
EL と ECH は、今の属性の背景の色で消すためである。

消す制御シーケンスを使うのは、空白の文字で書くと、tmux 3.6 の中で、前回の全角文字の右の半分が外側の端末に残ったためである。
tmux は、全角文字の左の半分に空白が書かれると、自分の画面の右の半分を既定の空白にする。
行末での折り返しを止めているとき（`ESC [ ? 7 l`）は、続けて右の半分の列に既定の空白が書かれても、自分の画面と同じなので外側へ送らず、カーソルを右へ進める（`ESC [ C`）。
本体は、行末での折り返しを止めている。
折り返しが有効なペインでは、tmux は同じ空白をそのまま外側へ送った（PR #302）。
EL と ECH は、tmux が外側の端末へも消す操作として送る。
tmux の動作は、2026-11-20 に、tmux の client を `script` の中で attach して、tmux が外側へ送ったバイト列で確かめた。

外側の端末が、左の半分を上書きされた全角文字の右の半分を消さないと、その半分が残って縞に見える。
右の半分の文字は消しても、その列の背景の色を残す端末なら、選択やポップアップの背景の色だけが 1 列おきに残って縞に見えると推測する。
この推測は、そうふるまう端末の模型に、tmux が送ったバイト列を当てて確かめた（PR #302）。
実際の端末では確かめていない。

絵文字の多くは、書いた後に端末がカーソルを進める列数が、本体の数えた幅と違うことがある（基本設計 6.7「絵文字の表示幅」、#849）。
続きの文字をカーソルの進むのに任せて書くと、後ろの文字が 1 列ずれ、書かれなかった列に前の描画の文字が残る。
`Painter` は、この文字（`internal/ui` の `Cell.WidthVaries` が真を返すセル）を、次の手順で書く。

- 2 列と数えた文字は、先に 2 列を空白にする。端末が 1 列で描いても、2 列目に前の文字が残らない
- 文字を書いた後に、次のセルの前で、カーソルの位置を CUP（`ESC [ 行 ; 列 H`）で指定する
- 文字の次のセルは、変わっていなくても書き直す。端末が文字を広く描くと、次のセルが上書きされるためである
- 文字の次のセルが変わったときは、文字も書き直す

1 列と数えた文字（1️⃣ など）の次が空白なら、空白を先に書く。
文字の後に空白を書くと、文字を 2 列で描く端末で、文字の右の半分が消えるためである。
次が空白でなければ、文字の右の半分は次の文字で上書きされる。

tmux 3.4 は、U+FE0F で 2 列に広げた文字の右の半分の印を、本来より 1 列右のセルに付ける（`screen-write.c` の `screen_write_combine`）。
印のあるセルに文字を書くと、tmux は左の文字も消すことがある。
次のセルを書き直すと、この印も消える。
tmux 3.5a のソースでは、印の列が直っている。

絵文字の無い行の出力は、この手順の影響を受けない。
罫線や Nerd Font のグリフのような、East Asian Width が曖昧な文字は、対象にしない。
枠線の 1 文字ごとに CUP を書くと、絵文字の無い画面の出力が増えるためである。

### 2.1 並行処理の方針

バッファ、モード、レジスターなどの編集の状態は、イベントループの goroutine 1 つだけが読み書きする。
この形にすると、編集の状態に排他制御（mutex）が要らない。

次の処理は別の goroutine で行い、結果をチャネルでイベントループへ送る。

- 端末からの入力の読み取り
- 拡張機能との通信
- 一覧の大きさに比例する重い計算。構文の色の描画用の表（基本設計 6.1「tree-sitter」）がこれに当たる
- バッファの大きさに比例する検索のうち、`/` と `?` を打っている間の、打つたびの検索（基本設計 6.7「打つたびの検索」）。イベントループでコピーした行の並びを渡す

重い計算と検索の goroutine には、受け取った後に誰も変えない値（拡張機能から受け取った一覧のスライス）を共有して渡すか、イベントループでコピーした値を渡す。
イベントループが書き換える状態は渡さない。

イベントループは、server に 1 つだけ置く（基本設計 1.2「server と client」）。
client の接続ごとの読み取りは別の goroutine で行い、キーを、どの client から届いたかと一緒にチャネルでイベントループへ送る。
このため、複数の client のキーは届いた順に 1 件ずつ処理され、レジスターやバッファを共有しても排他制御は要らない。
