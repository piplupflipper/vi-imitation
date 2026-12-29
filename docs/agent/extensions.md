<!-- AI エージェント向けの文書（vi-imitation --docs extensions）。印の間は make docs が生成する。印の間を手で編集しない。 -->
# 拡張機能

拡張機能は、本体が子プロセスとして起動する別の実行ファイルである。
本体と拡張機能は、子プロセスの標準入力と標準出力で JSON-RPC 2.0 のメッセージをやり取りする。
メッセージの区切りは LSP と同じ `Content-Length: <バイト数>\r\n\r\n` のヘッダーである。
拡張機能の標準エラー出力は、本体の記録（`--log` のファイル）に 1 行ずつ残る（`vi-imitation --docs debugging`）。

<!-- generated:api-version:begin -->
この本体の拡張機能 API の版は `0.59.0` である（`initialize` の `apiVersion`）。
<!-- generated:api-version:end -->

Go で書くときは、Go のモジュール `github.com/piplupflipper/vi-imitation` の公開パッケージ `ext`（メッセージの型）と `ext/server`（メッセージのループ、バッファの複製、ハンドラーの登録。`vi-imitation --docs script` に一覧がある）を使える。
本体とのやり取りに関わらない処理には、次の公開パッケージを使える。
使い方は、`go doc github.com/piplupflipper/vi-imitation/ext/childproc` のように、`go doc` で読む。

- `ext/childproc`: 拡張機能が終わったら終わる子プロセス（Linux の `Pdeathsig` を指定したもの）の起動
- `ext/expand`: 設定の値の中の変数（`${file}` など）の展開
- `ext/listtext`: 一覧の項目の表示の文字列にある改行と不正な UTF-8 の置き換えと、絞り込みの入力の語への分割
- `ext/project`: プロジェクトの根、プロジェクトの中の実行ファイル、Python の仮想環境の探索

Go のソースを 1 つ置いて、コンパイルせずに動かすスクリプトの拡張機能もある（`vi-imitation --docs script`）。
スクリプトの拡張機能は、上の 4 つのパッケージを import できない。

## 置き場所

```jsonc
// $XDG_DATA_HOME/vi-imitation/extensions/hello/manifest.json（XDG_DATA_HOME が空なら ~/.local/share/vi-imitation/extensions/hello/）。
// 本体の実行ファイルの隣の extensions/<名前>/manifest.json も読む。同じ ID なら前者を使う
{
  "id": "hello",
  // 相対パスは宣言ファイルのディレクトリから解決する。PATH からは探さない
  "command": "./hello",
  "activation": [
    { "on": "command", "id": "hello.say" },
    { "on": "filetype", "pattern": "markdown" },
  ],
  "contributes": {
    "commands": [{ "id": "hello.say", "description": "挨拶をメッセージの行に出す" }],
  },
}
```

本体は起動のときに宣言ファイルを読むだけで、起動の契機（`activation`）が成り立つまで拡張機能を起動しない。
宣言ファイルを変えたら、本体を起動し直す。
利用者の設定ファイルの `extensions.settings.<ID>` は、`initialize` の `settings` で拡張機能に渡る。
`extensions.activation.<ID>` に書いた `filetype` の契機は、宣言ファイルの `activation` に足される。

## 動き

<!-- generated:lifecycle:begin -->
1. 本体は、起動の契機が成り立ったら `command` を `args` と一緒に起動する。作業ディレクトリは本体のものを引き継ぐ
2. 本体は `initialize` を送る。5 秒 以内に応答が無ければ異常とみなす
3. 本体は、開いているバッファの全文を `buffer/open` で送り、その後の変更を `buffer/change` で送る
4. 本体は 5 秒 ごとに `ping` を送る。2 秒 以内に応答が無ければ異常とみなす。時間のかかる処理は、メッセージを読む処理と別に動かす
5. 本体は、エディタを終えるときに `shutdown` を送る。3 秒 で終わらなければ SIGTERM を、さらに 1 秒 で SIGKILL を送る

異常（プロセスの終了、期限切れ、解釈できないメッセージ）のときは、プロセスグループに SIGKILL を送り、500 ms から 30 秒 まで倍に延ばしながら起動し直す。
5 回続けて失敗すると無効にする（1 分 続けて動けば、失敗を数え直す）。
起動し直したときは、開いているバッファの全文を送り直す。

キー入力ごとに結果が要る問い合わせ（`motion/resolve`、`textObject/resolve`、`operator/apply`）は、期限（設定の `extensions.syncTimeoutMs`。既定は 100 ms）までに応答が無ければ、その操作を失敗にする。
期限を過ぎて届いた応答は適用しない。
<!-- generated:lifecycle:end -->

異常と無効は、エディタのメッセージの行と `:messages` に出る。

## 共通の取り決め

<!-- generated:ext-package:begin -->
### 位置の数え方

Transaction と buffer/change の Edits は、どちらも逐次の数え方で位置を書く。
各編集の位置は、同じ列の中で直前の編集までを適用した後のテキストで数える（LSP の textDocument/didChange と同じ）。
詳しくは `vi-imitation --docs extension-types Transaction` にある。

### キー入力ごとの問い合わせ

motion/resolve、textObject/resolve、operator/apply の params と result は、次の項目を共通に持つ。

Count は回数である。
0 は、利用者が回数を省略したことを表す。
Vim の G と 1G のように、省略と 1 を区別する操作のために、本体は省略を 1 に読み替えずに送る。
区別しない操作は、0 を 1 として扱えばよい。

Args は、操作が受け取る引数である（例: surround の囲む文字）。
本体はドットリピートとマクロのために、拡張機能の ID、操作の ID と一緒に Args を記録し、再実行のときに同じ値を渡す。
引数が無ければ省く。
いまの本体が送る形は次の 2 つである（どちらも仮）。

  - {"char":"x"}: キーで呼んだ操作の後に取った 1 文字
  - {"text":"..."}: コマンドラインから呼んだコマンド（command/execute）の、ID の後の引数の文字列（:acp.prompt 説明して の「説明して」）。
    ID の後の空白を除いた行末までで、"|" も含む。引数を書かなければ args を省く

引数を取らないコマンドは、text が空でなければ ok を false にして、引数を取らないことを message/show で知らせる
（標準の拡張機能の dap.* と acp.cancel はそうする）。

result の OK は、操作が成り立ったかどうかである。
OK が false（項目が無い場合を含む）なら、本体は操作を失敗として扱い、他の項目を読まない。
f の対象の文字が見つからない場合のように該当が無いときは、OK を false にした result を返す。
未知の ID や拡張機能の内部の誤りは JSON-RPC のエラーで返してもよく、本体はそれも操作の失敗として扱う。
<!-- generated:ext-package:end -->

### 窓を開くコマンド

ファインダーや中央のファイラのように、フォーカスを取る窓を開くコマンドには、宣言ファイルの `contributes.commands` の項目に `"opens": "window"` を書く（拡張機能 API 0.56.0 から）。

```json
"commands": [{ "id": "hello.pick", "opens": "window", "description": "挨拶を選ぶ" }]
```

書かないと、窓が出る前に利用者が続けて打ったキーは、元のバッファに渡る。
`:hello.pick` の直後に打った `dd` は、利用者のファイルの行を消す。
書くと、本体は窓が出るまでのキーを残し、出た窓に渡す。

書いたコマンドは、マクロの再生中でなくても、`command/execute` の `sync` が true で呼ばれる。
`windowToken` には、本体が頼むたびに作る番号札が入る。
本体は、同じ番号札の付いた窓だけを、そのコマンドの窓とみなす。
拡張機能は、次の順に処理する。

1. ハンドラーの中で、`command/execute` の `windowToken` の値をコピーする
2. 別の goroutine で、`popup/open`（か、`placement` が `center` の `pane/open`）を、`windowToken` にその値を入れて送り、応答を受ける
3. `command/execute` に、`ok` を true にして応答する

次は、`hello.pick` を登録するコードの例である。

```go
s.CommandAsync("hello.pick", func(_ context.Context, _ *server.Buffer, p *ext.CommandExecuteParams, reply func(ext.CommandExecuteResult, error)) {
	token := p.WindowToken // p は、ハンドラーが戻るまでの間だけ読める
	go func() {
		_, err := s.OpenPopup(context.Background(), ext.PopupOpenParams{
			Placement:   ext.PopupCenter,
			WindowToken: token,
			Component: ext.ViewComponent{Kind: ext.ViewList, Title: "挨拶", Items: []ext.ViewItem{
				{ID: "hello", Label: "こんにちは"}, {ID: "bye", Label: "さようなら"},
			}},
		})
		if err != nil {
			_ = s.ShowMessage(ext.MessageError, "hello.pick: "+err.Error())
		}
		reply(ext.CommandExecuteResult{OK: err == nil}, nil)
	}()
})
```

番号札は、マクロの再生中と、`opens` を扱わない古い本体では空である。
空のときも、同じコードで空のまま入れてよい。
値の形は決まっていないので、中身を読まない。
別のコマンドの窓に使い回さない。

窓を開かずに終わるときは、理由を `message/show` で知らせてから応答する。
失敗なら、`ok` を false にする。
失敗でなければ（一覧の中身が無いなど）、`ok` を true で返してよい。
本体は、どちらでも、窓が開かなかったものとして扱う。
`ok` が true なら、マクロの再生は止まらずに続く。

フォーカスを移して分割するペイン（`pane/open` の `focus` が true）を開くコマンドにも、同じ `"opens": "window"` を書く（拡張機能 API 0.59.0 から）。
番号札は、`pane/open` の `windowToken` に入れる。
端末多重化ソフトの外では、本体が同じ部品を中央のポップアップに出すので、書き分けなくてよい。
応答は、`pane/open` の応答を受けてから行う。
分割が終わるまで待つ必要は無い。

フォーカスを移さずに分割するペインを開くコマンドと、`popup/show` やフォーカスを取らないポップアップを出すコマンドには書かない。

もう一度実行すると自分の窓を閉じるコマンドは、次のことも守る。

- コマンドを、届いた順に 1 つずつ処理する。
  コマンドごとに goroutine を始めただけでは、始めた順に動くとは限らない。
  利用者が 1 回目を `<Esc>` でやめて 2 回目を実行したとき、2 回目が先に動くと、2 回目の開いた窓を 1 回目が閉じ、続けて打ったキーが利用者のファイルを編集する
- 窓を開いた後は、次のコマンドを処理する前に `Settle` で待つ。
  利用者がやめたコマンドの窓には、応答の後に `view/closed` が届く。
  それを処理する前に次のコマンドへ進むと、出ていない窓を閉じるだけで終わる
- 窓を閉じた後は、`ok` を true にして応答する前に `Settle` で待つ。
  本体は、応答と通知を、送った順に処理するとは限らない。
  応答が先に処理されると、本体は窓が開かなかったものとして、残したキーを捨てる

`Settle` は、`editor/state` の応答を受け、それまでに届いた知らせを `OnView` などが処理し終えるまで待つ関数である。

次は、`hello.toggle` を登録するコードの例である。
ハンドラーは届いた順に呼ばれるので、ハンドラーの中で、前のコマンドの終わりを待つ順を決める。

```go
var view atomic.Uint64 // 出ている窓の番号。無ければ 0
s.OnView(func(_ context.Context, e *server.ViewEvent) {
	if e.Kind == server.ViewClosed {
		view.CompareAndSwap(uint64(e.View), 0)
	}
})
prev := make(chan struct{}) // 前のコマンドの処理が終わると閉じる
close(prev)
s.CommandAsync("hello.toggle", func(_ context.Context, _ *server.Buffer, p *ext.CommandExecuteParams, reply func(ext.CommandExecuteResult, error)) {
	token, wait, done := p.WindowToken, prev, make(chan struct{})
	prev = done
	go func() {
		defer close(done)
		<-wait
		ctx := context.Background()
		if id := view.Swap(0); id != 0 {
			_ = s.CloseView(ext.ViewID(id))
			_ = s.Settle(ctx)
			reply(ext.CommandExecuteResult{OK: true}, nil)
			return
		}
		_, err := s.OpenPopupThen(ctx, ext.PopupOpenParams{
			Placement:   ext.PopupCenter,
			WindowToken: token,
			Component:   ext.ViewComponent{Kind: ext.ViewText, Text: "こんにちは"},
		}, func(id ext.ViewID) { view.Store(uint64(id)) })
		if err != nil {
			_ = s.ShowMessage(ext.MessageError, "hello.toggle: "+err.Error())
		}
		reply(ext.CommandExecuteResult{OK: err == nil}, nil)
		_ = s.Settle(ctx)
	}()
})
```

この順を守らないときの本体の動作は、次のとおりである。
どの場合も、残したキーを元のバッファには渡さない。

| 拡張機能の動作 | 本体の動作 |
|---|---|
| 窓に番号札を付けない | 窓は、その拡張機能を最後に呼んだ画面に出す。残したキーは、応答が届いたときに捨てて知らせる。その後のキーは窓に渡す |
| 窓を開く前に応答する | 窓は出ないとみなし、残したキーを捨てる。続けて打つキーも、1 秒の間、`<Esc>` か `<CR>` まで捨てる。後から開いた窓は出し、その後のキーは窓に渡す |
| 窓を開かず、応答もしない | 2 秒で待つのをやめ、残したキーを捨てて知らせる。その後のキーは元のバッファで働く。後から開いた窓は出す |
| 窓を開かずに、`transaction` か `open` を応答する | 使わずに、失敗として知らせる |

待つ間に利用者が `<Esc>` か `<C-c>` を打つと、本体は待つのをやめる。
その後に届いた、そのコマンドの番号札の付いた窓は画面に出さず、部品の番号を応答してから、すぐ `view/closed` を送る。
番号札の無い窓は、やめたコマンドのものでも出る。

本体の操作 `references`、`documentSymbols`、`workspaceSymbols` を引き受ける拡張機能（`provides`）も、同じ順に処理する。
`opens` は書かない。
拡張機能 API 0.58.0 から、本体はこの 3 つの操作を、再生中でなくても `provider/invoke` の `sync` を true にして頼み、番号札を `windowToken` に入れる。
候補が 1 つなら、窓を開かずに、移動先を応答の `open` で返してよい。
本体は移り、残したキーを捨てて知らせる。

### 入力の行を開くコマンド

1 行の入力の問い（`input/ask`）を出すコマンドには、`"opens": "input"` を書く（拡張機能 API 0.58.0 から）。

```json
"commands": [{ "id": "hello.greet", "opens": "input", "description": "名前を聞いて挨拶する" }]
```

書くと、本体は問いが届くまでのキーを残し、問いの答えにする。
書かないと、`:hello.greet` の直後に打った名前は、元のバッファを編集する。

番号札の扱い、2 秒の上限、`<Esc>` と `<C-c>`、残したキーを捨てるときの扱いは、窓を開くコマンドと同じである。
違いは、次のとおりである。

- `sync` は、マクロの再生中だけ true になる。
  問いの答えはマクロに記録されないので、`sync` が true なら、理由を知らせてから `ok` を false にして応答する
- 応答は、本体が問いを受け取ってから、利用者の答えを待たずに行う。
  `StartInput` は、本体が問いを受け取ると戻る。
  答えを待ってから応答すると、答えが 1 分を過ぎたときに、本体が `command/execute` を打ち切る
- `windowToken` が空なら、受け付けた時点で応答する。
  `input` を扱わない古い本体は、応答を待つ間に、拡張機能からのリクエストを処理しない

待つ間に、番号札の合わない問い（ほかの拡張機能の問い、同じ拡張機能の `choice/ask` など）が届くと、それまでのキーは捨てられる。
利用者がやめた後に届いた問いには、本体が `cancelled` を true にして応答する。

前の問いを待つ間に次のコマンドを断る拡張機能は、次のことも守る。
守らないと、利用者が問いの出る前に `<Esc>` でやめてすぐ実行し直したときに、2 回目を断り、続けて打った答えを捨てる。
下の `hello.greet` の例のように、コマンドごとに問いを出すだけなら要らない。
番号札で見分けるので、どちらの問いが先に届いてもよい。

- コマンドを、届いた順に 1 つずつ、`StartInput` が戻るまで処理する。
  順を決めるコードは、「窓を開くコマンド」の `hello.toggle` の例と同じである
- 前の問いの答えがもう届いているかを、`StartInput` の返した問いの `Answered` で見る。
  届いていれば（取り消しを含む）、前の問いの処理を終えてから、次のコマンドを受け付ける。
  断るのは、届いていないときだけにする

次は、`hello.greet` を登録するコードの例である。

```go
s.CommandAsync("hello.greet", func(_ context.Context, _ *server.Buffer, p *ext.CommandExecuteParams, reply func(ext.CommandExecuteResult, error)) {
	if p.Sync {
		_ = s.ShowMessage(ext.MessageWarning, "hello.greet: マクロの再生の中では使えない")
		reply(ext.CommandExecuteResult{OK: false}, nil)
		return
	}
	token := p.WindowToken
	if token == "" {
		reply(ext.CommandExecuteResult{OK: true}, nil)
	}
	go func() {
		ctx := context.Background()
		question, err := s.StartInput(ctx, ext.InputAskParams{Title: "名前: ", WindowToken: token})
		if err != nil {
			_ = s.ShowMessage(ext.MessageError, "hello.greet: "+err.Error())
		}
		if token != "" {
			reply(ext.CommandExecuteResult{OK: err == nil}, nil)
		}
		if err != nil {
			return
		}
		res, err := question.Answer(ctx)
		if err != nil || res.Cancelled {
			return
		}
		_ = s.ShowMessage(ext.MessageInfo, "こんにちは、"+res.Value)
	}()
})
```

## 環境変数

本体は、拡張機能の子プロセスに次の環境変数を渡す。

<!-- generated:env:begin -->
- `VI_IMITATION_EXTENSION_DIR`: 本体が拡張機能の子プロセスに渡す環境変数の名前である（名前は仮）。
  値は、宣言ファイルのあるディレクトリの絶対パスである。
  子プロセスの作業ディレクトリは本体のものを引き継ぐので、宣言ファイルの隣のファイルを探すときはこの値を使う。
  スクリプトの拡張機能の実行ファイルは、args の相対パスのスクリプトをここから解決する。
- `VI_IMITATION_MCP_SOCKET`: 本体がすべての拡張機能の子プロセスに渡す環境変数の名前である（名前は仮）。
  値は、MCP の中継コマンドが接続する Unix ドメインソケットの絶対パスで、本体が起動ごとに一意に決める。
  本体は、起動の契機 ActivationSocket（socket） を宣言した拡張機能のために、このパスで起動時から待ち受ける。
  ACP の拡張機能はこのパスを中継コマンドの引数にしてエージェントへ渡す。
- `VI_IMITATION_SOCKET_FDS`: 本体が ActivationSocket（socket） の拡張機能へ引き継いだファイル記述子の数を渡す環境変数の名前である（名前は仮）。
  値が n（1 以上）なら、ファイル記述子 SocketFDStart（3） が待ち受けているソケットで、
  SocketFDStart（3）+1 から SocketFDStart（3）+n-1 までが、本体が受け付けて拡張機能へ渡す接続である。
  値が空か変数が無ければ、何も引き継いでいない。
  本体は、すべての拡張機能の子プロセスでこの変数を上書きするので、本体の環境の古い値は引き継がない。
  拡張機能は ext/server の InheritedSocket で受け取る。
<!-- generated:env:end -->

## 宣言ファイル

宣言ファイルの型と、そこから辿れる型である。
型は Go の書き方で書く（`[]T` は配列、`*T` は省ける値、`json.RawMessage` は任意の JSON）。
「省ける」は、書かなくてよい（空の値と同じ）ことを表す。

<!-- generated:manifest:begin -->
#### `Manifest`

拡張機能の宣言ファイルの内容である。
本体は、拡張機能を起動せずに宣言ファイルだけを読み、追加する操作と起動の契機を知る。
項目の名前は仮である。

宣言ファイルは JSONC で書く。

- `id`（Go では `ID`、`string`）: 拡張機能の ID である。ドットリピートの記録と設定で使う。
- `command`（`string`）: 拡張機能の実行ファイルのパスである。
  相対パスは、宣言ファイルのあるディレクトリから解決する。
- `args`（`[]string`、省ける）: Command に渡す引数の列である。
  スクリプトの拡張機能が、共通の実行ファイルにスクリプトのパスを渡すのに使う。無ければ省く。
  本体は解決せずにそのまま渡す。相対パスの引数は、拡張機能が EnvExtensionDir（VI_IMITATION_EXTENSION_DIR） のディレクトリから解決する。
- `saveHook`（`bool`、省ける）: true なら、稼働中のときに保存の直前の buffer/willSave を受け取る。
  保存の前に整形する LSP の拡張機能が使う。
- `formatOnSaveSetting`（`string`、省ける）: この拡張機能が、宣言したファイルの種類のバッファを、保存の前に必ず整形することを表す
  （API 0.53.0 で足した）。値は、利用者がその整形をやめる設定の場所である。書くときは、SaveHook を true にし、
  Provides に format を並べる（Validate）。
  場所は、利用者の設定のうちこの拡張機能に向けた部分（extensions.settings.<ID>）の中を指す JSON Pointer（RFC 6901）で、
  真偽値の項目を指す。"*" は書けない。指した値が false なら、整形をやめているものとする。項目が無ければ、整形するものとする。
  整形をやめる設定を持たない拡張機能は、設定に無い項目（"/formatOnSave" など）を指して、必ず整形することだけを宣言する。
  例: {"formatOnSaveSetting": "/formatOnSave"}。
  宣言したファイルの種類は、この宣言ファイルの Activation の、ファイルの種類の契機（ActivationFileType（filetype））と、
  設定のファイルの種類の契機（ActivationSettingsFileType（settingsFileType））から作ったものである。利用者が設定の extensions.activation で足したものは含まない。
  本体は、この拡張機能が止まっている間の :w の後に、整形を省いたことを知らせるかどうかを決めるのに使う。
  省いた拡張機能では、本体は、buffer/willSave で実際に整形した（BufferWillSaveResult の Formatted）ことのあるファイルの種類でだけ知らせる。
  整形するかどうかが、設定のほかの条件（言語サーバーが対応するかなど）で決まる拡張機能は、省く。
  buffer/willSave を送るかどうかは、この項目では変わらない。整形をやめるのは、設定を読む拡張機能である。
  古い本体は未知の項目として警告にし、保存の動きは変わらない。
- `noBufferSync`（`bool`、省ける）: true なら、本体がこの拡張機能へバッファの同期（buffer/open、buffer/change、buffer/close、buffer/didSave）を
  送らないことを表す（API 0.16.0 で足した）。
  バッファのテキストを使わずに常に動く拡張機能（メモリの使用量など）が、開いたすべてのバッファの複製を持たないためのものである。
  本体は、この拡張機能への command/execute と provider/invoke の params の Withheld を立てるので、ext/server はハンドラーへ
  バッファの代わりに nil を渡す。バッファの複製を要る操作（operators、motions、textObjects）と SaveHook とは併せて書けない（Validate）。
  古い本体（0.15.0 まで）は未知の項目として無視し、バッファを送る。
- `windowEvents`（`bool`、省ける）: true なら、稼働中のときに窓の変化の知らせ window/change を受け取る。
  関数の見出しを窓の上端に固定する拡張機能（nvim-treesitter-context に当たる）が使う。起動の契機にはならない。
  足したのは API 0.17.0 である。古い本体は未知の項目として警告にし、知らせを送らない。
- `activation`（`[]Activation`）: 起動の契機の一覧である。どれか 1 つが成り立った時点で起動する。
- `contributes`（`Contributes`）: 拡張機能が追加する操作である。
- `provides`（`[]Operation`、省ける）: 拡張機能が引き受ける本体の操作（提供者として名乗る操作）の列である。
  本体は、操作が呼ばれたら、カーソルのあるバッファのファイルの種類で提供者を選び、provider/invoke で問い合わせる。
  選び方は次のとおりである（仮）。
    - その操作を名乗った拡張機能のうち、ファイルの種類の契機（ActivationFileType（filetype）。設定で足したものを含む）と
      設定のファイルの種類の契機（ActivationSettingsFileType（settingsFileType））のどちらも持たないか、
      ファイルの種類の契機の Pattern のどれかがバッファのファイルの種類と一致するものを候補にする
    - 候補のうち、未起動か起動中か稼働中のものを、本体が宣言ファイルを読んだ順に探し、最初のものを使う。
      同じ操作を複数の拡張機能が名乗ったときの選び方は未決で、それまでは先に読んだものを使う
    - 未起動なら、問い合わせで起動する。provides だけを持つ拡張機能は、Activation を空にしてよい
  この版の API の知らない操作の名前は、Validate が警告にし、本体は問い合わせない。

#### `Activation`

1 つの起動の契機である。

- `on`（`ActivationKind`）: 契機の種類である。
- `id`（Go では `ID`、`string`、省ける）: 操作が呼ばれたときの契機で、その操作の ID である。それ以外の契機では空。
- `pattern`（`string`、省ける）: ActivationFileType（filetype） の契機で、ファイルの種類の名前である。
  ActivationSettingsFileType（settingsFileType） の契機では、設定の中の値を指す JSON Pointer である。それ以外の契機では空。

#### `ActivationKind`

JSON の文字列である。

起動の契機の種類である。

ActivationOperator（operator）、ActivationMotion（motion）、ActivationTextObject（textObject）、ActivationCommand（command） は、
同じ拡張機能が追加した、その種類の操作が呼ばれたときに成り立つ。
ActivationFileType（filetype） は、Pattern と一致する種類のファイルを開いたときに成り立つ。
ActivationSocket（socket） は、本体が EnvMCPSocket（VI_IMITATION_MCP_SOCKET） のパスで待ち受けるソケットへ、最初の接続が来たときに成り立つ。
ID と Pattern は使わない。本体は、待ち受けているソケットと受け付けた接続を、子プロセスへ引き継ぐ（EnvSocketFDs（VI_IMITATION_SOCKET_FDS））。
1 つの本体で待ち受けるソケットは 1 つなので、この契機を宣言した拡張機能が複数あれば、本体は最初の 1 つだけに使う。

ActivationSettingsFileType（settingsFileType） は、利用者の設定のうちこの拡張機能に向けた部分（extensions.settings.<ID>）から、
ファイルの種類の契機（ActivationFileType（filetype））を作ることを表す。
Pattern は、設定の中の値を指す JSON Pointer（RFC 6901）で、参照トークン "*" はオブジェクトのすべての項目か配列のすべての要素に当たる。
指した値が文字列ならその 1 つを、配列ならその中の文字列のすべてを、ファイルの種類の名前とする。それ以外の値は無視する。
利用者が設定に書いたファイルの種類を、設定の extensions.activation にもう一度書かずに済ませるためのものである。
"*" が当たった項目の下にその先の値が無いか、文字列か文字列を含む配列でなければ、本体はその項目を設定の誤りとして知らせる（項目の名前の綴りの誤りのため）。
例: tree-sitter の拡張機能の {"on": "settingsFileType", "pattern": "/parsers/*/fileTypes"}。

ActivationStartup（startup） は、本体が起動して最初の画面を描き終えた後に成り立つ（API 0.16.0 で足した）。
ID と Pattern は使わない。利用者の操作もファイルを開くことも待たずに、起動している間は常に動かしておく拡張機能
（開いたバッファすべてに色を付けるものなど）が使う。最初の画面を描く前には起動しないので、本体の起動の速さを損なわない。
利用者は、設定の extensions.disabled にその拡張機能の ID を書けば、起動させない（宣言ファイルを読まない）。
古い本体（0.15.0 まで）は知らない契機として警告にして無視するので、この契機だけを持つ拡張機能は起動しない。

- `"operator"`（ActivationOperator）
- `"motion"`（ActivationMotion）
- `"textObject"`（ActivationTextObject）
- `"command"`（ActivationCommand）
- `"filetype"`（ActivationFileType）
- `"socket"`（ActivationSocket）
- `"settingsFileType"`（ActivationSettingsFileType）
- `"startup"`（ActivationStartup）

#### `Contributes`

拡張機能が追加する操作の一覧である。

- `operators`（`[]Contribution`、省ける）
- `motions`（`[]Contribution`、省ける）
- `textObjects`（`[]Contribution`、省ける）
- `commands`（`[]Contribution`、省ける）
- `statusline`（Go では `StatusLine`、`[]StatusLinePart`、省ける）: ステータス行とタブ行に足す部品の一覧である。
  部品の中身は statusline/set で送る（statusline/set）。足したのは API 0.5.0 である。
- `popupKeys`（`[]Contribution`、省ける）: この拡張機能が popup/open で開いたポップアップの中だけで効くキーである。
  各項目の Keys は空にできない。フォーカスを入れたポップアップのノーマルモードで打つと、本体は view/key で ID を知らせる
  （ViewKeyParams）。本体の既定のキーより先に引く。ID は popupKeys の中で一意にし、他の操作の ID とは別に数える。
  操作ではないので、起動の契機（Activation）の対象にはならない。

#### `Contribution`

拡張機能が追加する 1 つの操作である。

- `id`（Go では `ID`、`string`）: 操作の ID である。拡張機能の中で一意にする。
  本体はドットリピートで、拡張機能の ID とこの ID を記録する。
- `keys`（`string`、省ける）: 既定のキーの列（"ys" など）である。利用者の設定で上書きできる。
  既定のキーを持たない操作では空。
- `modes`（`[]Mode`、省ける）: Contributes.Commands の項目で、Keys を効かせるモードの名前の列である（API 0.50.0 で足した）。
  書けるのは ModeNormal（normal） と ModeVisual（visual） で、ModeVisual（visual） は行単位の選択でも効く。省くと、今までどおりノーマルモードだけで効く。
  ほかの名前は警告にして無視し、書ける名前が 1 つも無ければキーを割り当てない。
  選んだ範囲を使うコマンド（ACP の acp.ask）に書く。範囲は editor/state の Selections で取る。
  古い本体は読まずに捨て、ノーマルモードだけで効かせる。ほかの種類の操作では読まない。
- `opens`（`OpensKind`、省ける）: Contributes.Commands の項目で、コマンドが何を開くかである（API 0.56.0 で足した）。
  書けるのは OpensWindow（window） と OpensInput（input）（API 0.58.0 から）で、ほかの値は警告にして無視する。省くと、何も開かないコマンドとして扱う。
  書いたときに拡張機能が守ることは、それぞれの値の説明にある。
  古い本体は読まずに捨て、窓が出る前に打ったキーを元のバッファに渡す。
  ほかの種類の操作と Contributes.PopupKeys の項目では読まず、書くと警告する。
- `description`（`string`、省ける）: 操作の説明文である。本体はキーの一覧とヘルプ（:help）に出す。無ければ省く。
  足したのは API 0.4.0 の後だが、版は上げていない。
- `action`（`PopupKeyAction`、省ける）: Contributes.PopupKeys の項目で、キーを打ったときに view/key を送る代わりに本体がする操作である（API 0.10.0 で足した）。
  省くと view/key を送る。ほかの種類の操作では読まない。
- `children`（`[]string`、省ける）: Contributes.PopupKeys の項目で、キーを効かせる切り替えの部品（ViewSwitcher（switcher））の子の ID の列である
  （API 0.23.0 で足した）。並べた項目は、切り替えの部品でその子を出しているときだけ効き、ほかの部品では効かない。
  省いた項目は、今までどおりその拡張機能のどの部品でも効く。同じキーを子ごとに別の項目にできる（DAP の区画ごとの d と s）。
  古い本体は読まずに捨て、どの部品でも効かせる。ほかの種類の操作では読まない。
- `sync`（`bool`、省ける）: Contributes.PopupKeys の項目で、マクロとドットリピートの再生中にこのキーを打ったとき、本体が view/key の代わりに
  view/keySync を送り、応答を待ってから次のキーへ進むことを表す（API 0.25.0 で足した）。
  レジスターへ入れるキー（DAP のウォッチ式の c）に書く。再生中でなければ、今までどおり view/key を送る。
  Action を書いた項目では読まない。古い本体は読まずに捨て、再生中も view/key を送る。ほかの種類の操作では読まない。

#### `Mode`

JSON の文字列である。

本体のモードの名前である。

- `"normal"`（ModeNormal）
- `"insert"`（ModeInsert）
- `"visual"`（ModeVisual）
- `"visualLine"`（ModeVisualLine）
- `"visualBlock"`（ModeVisualBlock）
- `"commandLine"`（ModeCommandLine）

#### `OpensKind`

JSON の文字列である。

contributes.commands のコマンドが開くものの種類である（Contribution の Opens）。

- `"window"`（OpensWindow）: フォーカスを取る窓を、popup/open か pane/open で開くコマンドを表す。
  pane/open の窓は、中央のポップアップ（PaneCenter（center））と、API 0.59.0 からは、Focus を true にして分割したペインである。
  分割したペインを端末多重化ソフトの外で頼むと、本体が中央のポップアップに出すので、同じ宣言がどちらでも働く。
  0.56.0 から 0.58.0 までの本体は、分割したペインを窓とみなさない。残したキーと、1 秒の間に続けて打つキーを捨て、窓が出なかったと知らせる。
  本体は、コマンドを頼んでから窓が出るまで、利用者がその画面で打ったキーを残し、出た窓に渡す。元のバッファには渡さない。
  本体は、再生中でなくても command/execute の sync を true にして頼む。拡張機能は、次のことを守る。
    - 窓を開くリクエスト（PopupOpenParams、PaneOpenParams）の WindowToken に、CommandExecuteParams.WindowToken で受け取った番号札を入れる
    - sync が true のとき、窓を開くリクエストの応答を受けてから、command/execute に応答する
    - もう一度実行すると自分の窓を閉じるコマンドは、届いた順に 1 つずつ処理する。順が替わると、利用者がやめたコマンドが、
      後のコマンドの開いた窓を閉じる。窓を開いた後は次のコマンドを処理する前に、窓を閉じた後は command/execute に応答する前に、
      ext/server の Settle で待つ
    - 窓を開かずに終わるときは、理由を message/show で知らせてから応答する。失敗なら OK を false にする。失敗でなければ（一覧の中身が
      無いなど）true でもよく、マクロの再生はそこで止まらない。どちらでも、本体は、窓が開かなかったものとして扱う
    - 応答の Transaction と Open を使わない
    - 本体の応答を待つ処理を、メッセージを処理するループの上で行わない（ext/server の CommandAsync と goroutine を使う）
  守らなかったときの本体の動作は、次のとおりである。どの場合も、残したキーは元のバッファに渡さない。
    - 番号札を付けないと、本体は、窓を出すが、頼んだ窓かを決められないので、残したキーを捨てて知らせる
    - 窓を開く前に応答すると、本体は窓が出ないものとして、残したキーを捨てる。続けて打つキーも、1 秒の間、<Esc> か <CR> まで捨てる。
      後から開いた窓は出し、その後のキーは窓に渡す
    - 窓も開かず応答もしないと、本体は 2 秒で待つのをやめ、残したキーを捨てて知らせる。後から開いた窓は出す
      （起動の期限の設定 extensions.startSyncTimeoutMs が 2 秒より長ければ、その時間まで待つ）
    - 応答に Transaction か Open を付けて、窓を開かないと、本体はそれを使わずに、失敗として知らせる
  待つ間に利用者が <Esc> か <C-c> を打つと、本体は待つのをやめる。その後に届いた、そのコマンドの番号札の窓は出さずに、ID を応答して
  すぐ view/closed を送る。
- `"input"`（OpensInput）: 1 行の入力の問い（input/ask）を出すコマンドを表す（API 0.58.0 で足した）。0.56.0 と 0.57.0 の本体は警告にして無視する。
  本体は、コマンドを頼んでから問いが届くまで、利用者がその画面で打ったキーを残し、問いの答えにする。番号札の扱い、2 秒の上限、
  残したキーを捨てるときの扱いは、OpensWindow（window） と同じである。待つ間に、番号札の合わない問いが届いたら、それまでのキーは捨てる。
  答えはマクロに記録されないので（InputAskParams）、本体は command/execute の sync を、再生中だけ true にする。
  拡張機能は、次のことを守る。
    - input/ask の WindowToken に、CommandExecuteParams.WindowToken で受け取った番号札を入れる
    - 本体が問いを受け取ってから、command/execute に応答する（ext/server の StartInput が戻った後）。利用者の答えは待たない
    - 問いを出さずに終わるときは、理由を message/show で知らせてから、OK を false にして応答する
    - 応答の Transaction と Open を使わない
    - 番号札が空なら、受け付けた時点で応答する。この宣言を扱わない古い本体は、応答を待つ間に、拡張機能からのリクエストを処理しない
    - 前の問いを待つ間に次のコマンドを断るなら、コマンドを届いた順に 1 つずつ処理し、前の問いの答えが届いているか
      （ext/server の InputQuestion.Answered）を見てから決める。利用者がやめてすぐ頼み直すと、前の問いを本体が断るより先に、
      次のコマンドが届く
  待つ間に利用者が <Esc> か <C-c> を打つと、本体は待つのをやめる。その後に届いた、そのコマンドの番号札の問いは出さずに、
  Cancelled を true にして応答する。

#### `PopupKeyAction`

JSON の文字列である。

contributes.popupKeys のキーで、view/key の代わりに本体がする操作の名前である。

- `"select"`（PopupKeySelect）: 一覧と木の <CR> と同じく、カーソルの行の項目を選ぶ（view/select）。木の子を持つ項目なら開閉する（view/expand）。
  ファイラの l（ディレクトリを開閉し、ファイルを開く。nvim の neo-tree の open）に使う。
  <CR> と同じ経路なので、選んだら閉じる中央のポップアップ（PaneOpenParams.CloseOnSelect）を閉じ、
  分割したペインで選んだ後の editor/open は端末多重化ソフトのフォーカスを元の client へ戻す。
- `"view.child-next"`（PopupKeyChildNext）: PopupKeyChildNext（view.child-next）、PopupKeyChildPrev（view.child-prev）、PopupKeyChildFirst（view.child-first）、PopupKeyChildLast（view.child-last） は、切り替えの部品（ViewSwitcher（switcher））の
  次、前、最初、最後の子へ切り替える（本体の操作 view.child-next などと同じ。API 0.23.0 で足した）。拡張機能を呼ばない。
  利用者の切り替えなので、view/childSelect を送る。切り替えの部品でない部品では何もしない。
  DAP の拡張機能が、自分のペインの中だけで <Tab> と <S-Tab> を区画の切り替えにするのに使う（本体の既定の <Tab> は FR-98 のタブの移動）。
- `"view.child-prev"`（PopupKeyChildPrev）
- `"view.child-first"`（PopupKeyChildFirst）
- `"view.child-last"`（PopupKeyChildLast）

#### `StatusLinePart`

宣言ファイルの contributes.statusline の 1 つの部品である。

- `id`（Go では `ID`、`string`）: 部品の ID である。拡張機能の ID と "." を前に付け、その後には "." を含めない（拡張機能の ID が "mrreview" なら "mrreview.status"）。
  利用者は、設定の statusline と tabline の left と right にこの ID を書いて並べる。
  本体の部品の ID は "." を含まないので、本体の部品と重ならない。拡張機能の ID は一意で、最後の "." より前が拡張機能の ID に決まるので、
  拡張機能の ID が "." を含んでも、他の拡張機能の部品と重ならない。
- `description`（`string`、省ける）: 部品の説明文である。本体はヘルプとキーの一覧に出さないが、利用者が宣言ファイルを読んで並べる部品を選べるように書く。

#### `Operation`

JSON の文字列である。

本体の操作の名前である（名前は仮）。
本体は LSP と DAP のプロトコルを知らず、操作の名前と引数だけを提供者へ渡す。

移動の操作（OpDefinition（definition）、OpImplementation（implementation）、OpTypeDefinition（typeDefinition））は、Args の peek が true なら、
移らずに移動先の周りをポップアップに出す。
OpFormat（format） は、gq{モーション} から呼ばれたときは ProviderInvokeParams.Range に範囲が入る。範囲が無ければバッファの全体を整形する。
OpRename（rename） は、Args の text が新しい名前である（コマンドラインの :rename 新しい名前）。
本体は <leader>ln でコマンドラインに現在の名前を入れるので、利用者が直さずに <CR> を打つと、今の名前と同じ text が届く。
本体は同じ名前かを判定しない。同じ名前のときに何も変えないようにするには、拡張機能が判定する。
OpBreakpointConditional（breakpoint.conditional） は、Args の text が条件の式である（:breakpoint.conditional i > 3）。

診断の一覧と移動（<leader>le、<leader>lj など）は、本体が diagnostic/set で受け取った診断から作るので、操作の名前を持たない。

- `"definition"`（OpDefinition）
- `"implementation"`（OpImplementation）
- `"typeDefinition"`（OpTypeDefinition）
- `"hover"`（OpHover）
- `"references"`（OpReferences）
- `"documentSymbols"`（OpDocumentSymbols）
- `"workspaceSymbols"`（OpWorkspaceSymbols）
- `"format"`（OpFormat）
- `"rename"`（OpRename）
- `"codeAction"`（OpCodeAction）
- `"completion"`（OpCompletion）: インサートモードの補完である。キーとコマンドラインから provider/invoke で呼ぶ操作でなく、
  本体がインサートモードの入力ごとに completion/request と completion/resolve で問い合わせる（API 0.43.0 から）。
  0.42.0 までの本体は問い合わせない。
- `"signatureHelp"`（OpSignatureHelp）: 関数の呼び出しのシグネチャの表示である。OpCompletion（completion） と同じく、本体がインサートモードの入力ごとに
  signatureHelp/request で問い合わせる（API 0.43.0 から）。0.42.0 までの本体は知らない操作として警告にして無視する。
- `"breakpoint.toggle"`（OpBreakpointToggle）
- `"breakpoint.conditional"`（OpBreakpointConditional）
- `"breakpoint.clear"`（OpBreakpointClear）
- `"debug.continue"`（OpDebugContinue）
- `"debug.pause"`（OpDebugPause）
- `"debug.terminate"`（OpDebugTerminate）
- `"debug.restart"`（OpDebugRestart）
- `"debug.runLast"`（OpDebugRunLast）
- `"debug.stepOver"`（OpDebugStepOver）
- `"debug.stepIn"`（OpDebugStepIn）
- `"debug.stepOut"`（OpDebugStepOut）
- `"debug.toggleUI"`（OpDebugToggleUI）
- `"debug.evaluate"`（OpDebugEvaluate）: デバッグで止まっている間に式を評価し、値をカーソルの近くのポップアップに出す（API 0.49.0 で足した）。
  式は、Args の text（:debug.evaluate 式）、ProviderInvokeParams.Range の範囲の文字列（ビジュアルモードの選択）、
  Cursor の位置の識別子の順に、あるものから取り出す。0.48.0 までの本体は知らない操作として警告にして無視する。
- `"debug.watch"`（OpDebugWatch）: 式をウォッチ式に足す（API 0.49.0 で足した）。式の取り出し方は OpDebugEvaluate（debug.evaluate） と同じである。

<!-- generated:manifest:end -->

## メソッド

params と result の型の項目は、`vi-imitation --docs extension-types <型の名前>`（`vi-imitation --docs extension-types BufferOpenParams`）で 1 つずつ出す。
位置（`Position`）は、0 から数えた行の番号と、行の先頭から数えた UTF-8 のバイト数の組である。

<!-- generated:methods:begin -->
#### 本体から拡張機能へ

- `$/cancel`: 通知。params は `CancelParams`。
- `breakpoint/apply`: リクエスト。params は `BreakpointEditParams`、result は `BreakpointEditResult`。本体が、拡張機能から受けた breakpoint/edit を、breakpoint.toggle を provides で名乗った提供者へ中継する（API 0.45.0 で足した）。本体はパスを filepath.Clean で整え、行と足すファイルを確かめてから送る。提供者は、ブレークポイントの列を変えて印を送り（開いているバッファだけ）、デバッグ中なら setBreakpoints を送り、デバッグアダプターの応答を待たずに答える。
- `buffer/change`: 通知。params は `BufferChangeParams`。
- `buffer/close`: 通知。params は `BufferCloseParams`。
- `buffer/didSave`: 通知。params は `BufferDidSaveParams`。
- `buffer/open`: 通知。params は `BufferOpenParams`。
- `buffer/willSave`: リクエスト。params は `BufferWillSaveParams`、result は `BufferWillSaveResult`。宣言ファイルの saveHook が true の稼働中の拡張機能にだけ、保存の直前に送る。
- `command/execute`: リクエスト。params は `CommandExecuteParams`、result は `CommandExecuteResult`。宣言ファイルの contributes.commands に書いたコマンドを実行する（仮）。
- `completion/request`: リクエスト。params は `CompletionRequestParams`、result は `CompletionRequestResult`。カーソルの位置の補完の候補を問い合わせる。
- `completion/resolve`: リクエスト。params は `CompletionResolveParams`、result は `CompletionResolveResult`。completion/request で答えた候補 1 つの、説明と追加の編集を問い合わせる（LSP の completionItem/resolve に当たる）。
- `console/complete`: リクエスト。params は `ConsoleCompleteParams`、result は `ConsoleCompleteResult`。
- `debug/run`: リクエスト。params は `DebugStartParams`、result は `DebugStartResult`。本体が、拡張機能から受けた debug/start を、debug.continue を provides で名乗った提供者へ中継する（API 0.57.0 で足した）。提供者は、始められるかだけを確かめて答え、アダプターの起動と最初の停止を待たない。
- `initialize`: リクエスト。params は `InitializeParams`、result は `InitializeResult`。応答が届いた時点で、拡張機能は稼働中になる。
- `input/change`: 通知。params は `InputChangeParams`。
- `motion/resolve`: リクエスト。params は `MotionResolveParams`、result は `MotionResolveResult`。
- `operator/apply`: リクエスト。params は `OperatorApplyParams`、result は `OperatorApplyResult`。
- `ping`: リクエスト。params は `PingParams`、result は `PingResult`。
- `provider/invoke`: リクエスト。params は `ProviderInvokeParams`、result は `ProviderInvokeResult`。本体の操作（Operation）を、宣言ファイルの provides で名乗った拡張機能（提供者）へ問い合わせる。本体は、利用者が操作のキー（<leader>lh など）を打つか、コマンドラインから操作の名前で呼んだ（:rename 新しい名前）ときに、カーソルのあるバッファのファイルの種類で提供者を選んで送る（選び方は `vi-imitation --docs extensions Manifest`）。応答の扱いは command/execute と同じで、言語サーバーやデバッグアダプターの応答を待つ操作は、受け付けたことだけを ok で返し、結果を後から editor/open、popup/show、buffer/edit などで届けてよい。
- `shutdown`: 通知。params は `ShutdownParams`。本体が拡張機能を正常に止めるとき（エディタの終了、拡張機能の無効化）に送る。
- `signatureHelp/request`: リクエスト。params は `SignatureHelpParams`、result は `SignatureHelpResult`。カーソルのある関数の呼び出しのシグネチャを問い合わせる。
- `textObject/resolve`: リクエスト。params は `TextObjectResolveParams`、result は `TextObjectResolveResult`。
- `view/childSelect`: 通知。params は `ViewChildSelectParams`。
- `view/closed`: 通知。params は `ViewClosedParams`。
- `view/expand`: 通知。params は `ViewExpandParams`。
- `view/key`: 通知。params は `ViewKeyParams`。
- `view/keySync`: リクエスト。params は `ViewKeyParams`、result は `ViewKeyResult`。宣言ファイルの contributes.popupKeys の項目に Sync を書いたキーを、マクロとドットリピートの再生中に打ったとき、本体は view/key の代わりにこれを送り、応答を待ってから再生の次のキーへ進む（API 0.25.0 で足した）。再生中でなければ view/key を送る。本体は応答を待つ間、再生の次のキーを処理しないので、拡張機能はそのキーの結果（レジスターへ入れる中身）を、register/set でなく応答の ViewKeyResult に入れて返す。本体は応答を受けてから書き、再生を続ける。期限（本体の再生の期限）までに応答が無いか、誤りで応答したら、本体はその位置で再生を止める。
- `view/select`: 通知。params は `ViewSelectParams`。
- `view/selectSync`: リクエスト。params は `ViewSelectParams`。マクロとドットリピートの再生中に、ファインダー（ViewFinder（finder））、一覧（ViewList（list））、木（ViewTree（tree））の項目を選んだとき、本体はview/select の代わりにこれを送り、応答を待ってから再生の次のキーへ進む（API 0.44.0 で足した）。再生中でなければ view/select を送る。拡張機能は、選んだ項目への処理（editor/open、editor/execute、buffer/edit など）を終えてから応答する。本体は応答を待つ間も拡張機能からのリクエストを処理するので、処理の中で本体へのリクエストを待ってよい。期限（本体の再生の期限）までに応答が無いか、誤りで応答したら、本体はその位置で再生を止める。initialize の応答の apiVersion が 0.44.0 より古い拡張機能へは送らず、view/select を送って、待たずに再生を続ける。0.44.0 以降の拡張機能が MethodNotFound の誤りで応答したら、本体は view/select を送り、待たずに再生を続ける。ただし、選んだときに CloseOnSelect で部品を閉じていれば、送り直さずに再生を止める。
- `view/tabChange`: 通知。params は `ViewTabChangeParams`。
- `window/change`: 通知。params は `WindowChangeParams`。窓の見えている行の範囲、カーソルの位置、モード、表示領域の大きさが変わったことを知らせる（Neovim の WinScrolled と CursorMoved に当たる）。本体が送るのは、宣言ファイルの windowEvents が true で、稼働中の拡張機能だけである。起動の契機にはならない（未起動の拡張機能は起動しない）。稼働中になった拡張機能には、その時点のすべての窓の状態を送る。キーを打つたびには送らない。本体は、画面を描いた後に、窓ごとに前に送った中身と比べ、違う窓だけを送る。前に送ってから WindowNotifyIntervalMs（150） のミリ秒が経っていなければ、その間は送らずに、時間が来た時点の最後の中身を 1 回だけ送る（nvim-treesitter-context の throttle_by_id と同じく、続けて変わっても、その時間のうちに 2 回までにする）。このため、拡張機能が受け取る中身は、途中の中身を飛ばすことがある。ext/server は、さらに、フックが前の知らせを処理している間に同じ窓の知らせが続けて届いたら、最後の 1 件だけをフックへ渡す（拡張機能の処理が間隔より遅くても、知らせが溜まって ping の応答が遅れないようにする）。窓が無くなった（client が終わった）ときは、Closed を true にした知らせを 1 回送る。その WindowID は使い回さない。古い本体（0.16.0 まで）は送らない。

#### 拡張機能から本体へ

- `band/set`: 通知。params は `BandSetParams`。窓の表示領域の上の端に、何行かを重ねて描く帯を置く（nvim-treesitter-context の窓に当たる）。本体は、拡張機能と窓の組ごとに最後に届いた帯を持ち、窓のバッファが Buffer のときだけ描く。行の無い帯（Lines が空）は、その組の帯を消す。拡張機能が異常で終わるか止まったら、その拡張機能の帯をすべて消す。1 つの窓に複数の拡張機能の帯があれば、拡張機能の ID の順に上から並べる。帯はカーソルの行を隠さない。本体は、帯の行数がカーソルの表示領域の中の行（上から数えた行数）を超えるとき、帯の上の行から削って、カーソルの行より上に収める（nvim-treesitter-context の calc_max_lines と trim_scope の既定の outer と同じ）。帯の下に隠れた本文の行のために、スクロールの余白は足さない（nvim-treesitter-context と同じ）。古い本体（0.16.0 まで）は、知らない通知として捨てる（ログに残すだけ）。
- `breakpoint/edit`: リクエスト。params は `BreakpointEditParams`、result は `BreakpointEditResult`。拡張機能が、ファイルのパスと行を指定してブレークポイントを足し、消す（API 0.45.0 で足した）。本体は、パスと行を確かめた後、ファイルの種類ごとに breakpoint.toggle の提供者を選び、breakpoint/apply で中継する。提供者が無い、パスが絶対パスでない、行が 1 未満、足すファイルが無い、足す行がファイルの行数を超える、のどれかなら、提供者へ送らずに OK を false にした結果と理由を返す。
- `buffer/create`: リクエスト。params は `BufferCreateParams`、result は `BufferCreateResult`。
- `buffer/dispose`: リクエスト。params は `BufferDisposeParams`、result は `BufferDisposeResult`。
- `buffer/edit`: リクエスト。params は `BufferEditParams`、result は `BufferEditResult`。編集を禁止したバッファへの要求は、result ではなく、code が ErrorCodeReadOnly（-32001） の誤りの応答で断る。
- `buffer/resync`: 通知。params は `BufferResyncParams`。差分が欠けたと判断した拡張機能が、全文の送り直しを求める。
- `buffer/save`: リクエスト。params は `BufferSaveParams`、result は `BufferSaveResult`。
- `buffer/update`: リクエスト。params は `BufferUpdateParams`、result は `BufferUpdateResult`。
- `choice/ask`: リクエスト。params は `ChoiceAskParams`、result は `ChoiceAskResult`。利用者の応答を待つので、本体はキー入力ごとの問い合わせの期限を適用しない。
- `conceal/set`: 通知。params は `ConcealSetParams`。バッファの範囲を画面に出さない（隠す）ようにする（Neovim 0.12.5 の extmark のconceal に "" を付け、conceallevel を 3、concealcursor を nvic にしたときの見え方）。markdown の描画の拡張機能が、強調の記号やリンクの URL を隠すのに使う。隠した範囲の文字は描かず、後ろの本文を左へ詰める。行の折り返し、gj と gk、横のスクロール、タブ文字の幅、ルーラーの列、望みの列、マウスで押した位置は、隠した後の見た目で数える。ノーマルモードとビジュアルモードの移動と編集のコマンドは、カーソルを隠した文字の上に置かない（着地点が隠した文字なら、見えている文字へ移す）。一覧が届いたときに、カーソル（ビジュアルモードでは選択の両端）が隠した文字の上にあれば、同じく見えている文字へ移す（ファイルを開いた直後や、:N、G、検索で一覧の届いていない行へ移った後。Neovim は動かさない）。コマンドラインモードの間に届いた一覧では、ノーマルモードへ戻ってから移す。ただし、インサートモードを抜けた位置のカーソルは、抜けてからカーソルが動くかバッファが変わるまでの間に一覧が届いても動かさず（スクロールや :w を挟んでも）、次のコマンドはその位置に働く（Neovim と同じ。行末の **bold** の閉じの * の上の a は、強調の後ろに入る）。オペレーターの後の移動（dw など）は、隠した文字も本文の文字として数える。インサートモードの間も隠したままにする（隠した範囲の中にもカーソルを置ける）。インサートモードの窓では素の本文を見せたい拡張機能は、HideModes に ModeInsert（insert） を書く（0.32.0 から）。古い本体では、空の一覧を送って戻す。隠すのは編集の client の画面のバッファの表示領域だけで、ポップアップとプレビューの中には素の本文を描く。範囲の代わりに文字列を出したいときは、範囲の始まりの位置に inline の仮想テキスト（virtualText/set）を置く。隠した範囲の中の位置の inline の仮想テキストは隠さず、範囲の後ろの最初の見える文字の前に出る。一覧は、送った拡張機能とバッファの組ごとに持ち、同じ組の前の一覧だけを置き換える。空の一覧を送ると、その組の範囲を消す（隠さなくなる）。位置は、診断（diagnostic/set）と同じく、本体がバッファへ編集を適用するたびにその編集に合わせてずらす。ずらし方は Neovim の extmark の既定と同じく、範囲の始まりへの挿入は範囲の前に、終わりへの挿入は範囲の後ろに入って隠さず、範囲の内側への挿入は範囲を広げて隠す。ずらして空になった範囲と、改行を入れて 2 行に分かれた範囲は捨てる。Version の扱いも診断と同じである（現在より新しい番号の一覧は捨て、本体が覚えている編集より古い番号の空でない一覧も捨てる）。拡張機能が異常で終わるか止まったら、本体はその拡張機能の範囲をすべて消す。古い本体（0.30.0 まで）は、知らない通知として捨てる（ログに残すだけ）ので、何も隠さない。使う拡張機能は、要る版を VersionLess で initialize の apiVersion と比べ、古い本体では隠さずに描く形に代える。
- `debug/start`: リクエスト。params は `DebugStartParams`、result は `DebugStartResult`。拡張機能が、構成を 1 つ渡してデバッグを始める（API 0.57.0 で足した）。本体は、構成の形を確かめた後、ファイルの種類で debug.continue の提供者を選び、debug/run で中継する。提供者が無いか、構成の形が違えば、提供者へ送らずに OK を false にした結果と理由を返す。OK は、始める依頼を受け付けたことを表し、最初の停止は待たない。受け付けた後の失敗は、メッセージの行で利用者に知らせる。
- `decoration/set`: 通知。params は `DecorationSetParams`。
- `diagnostic/list`: リクエスト。params は `DiagnosticListParams`、result は `DiagnosticListResult`。
- `diagnostic/set`: 通知。params は `DiagnosticSetParams`。
- `diff/start`: リクエスト。params は `DiffStartParams`、result は `DiffStartResult`。
- `editor/execute`: リクエスト。params は `EditorExecuteParams`、result は `EditorExecuteResult`。editor/list の keys と commands の項目を、利用者が打ったのと同じく実行させる（ファインダーで選んだキーとコマンド）。help の項目は、その語の :help を開かせる（API 0.13.0）。
- `editor/list`: リクエスト。params は `EditorListParams`、result は `EditorListResult`。
- `editor/open`: リクエスト。params は `EditorOpenParams`、result は `EditorOpenResult`。
- `editor/state`: リクエスト。params は `EditorStateParams`、result は `EditorStateResult`。
- `fold/set`: 通知。params は `FoldSetParams`。バッファの中の、折りたためる行の範囲（関数、クラス、if の全体など）の一覧を本体に渡す。拡張機能が渡すのは範囲だけである。開閉の状態は本体が持ち、拡張機能へは知らせない。利用者が閉じた範囲を、本体は「最初の行 ⋯ N 行 最後の行の閉じの部分」の 1 行で描く。閉じの部分は、範囲の最後の行が、閉じの記号か予約語（"}"、")"、"end" など）で始まり、字下げが最初の行より深くないときだけつなぐ。拡張機能は、閉じの行があれば、その行まで範囲に含める。# 範囲の決まり- 範囲は 2 行以上で、最初の行は、範囲を閉じたときに残る行である- 1 つの行から始まる範囲は、一覧に 1 つだけにする- 2 つの範囲は、入れ子になるか、重ならない。1 つの行を 2 つの範囲が分け合うとき（"}, {" の行など）は、送る側が前の範囲をその手前の行で終える。入れ子の範囲は、最後の行が同じでもよい（最初の行は違う行にする）決まりに合わない範囲は、本体が 1 つずつ捨て、残りの範囲を使う。始まりの行が同じ範囲は一覧の前のものを、入れ子にならずに重なる範囲は始まりの行が前のものを使う。別の拡張機能の範囲と合わないときも同じで、始まりの行が同じなら拡張機能の ID の順で前のものを使う。# 一覧の扱い一覧は、送った拡張機能とバッファの組ごとに持ち、同じ組の前の一覧だけを置き換える。空の一覧を送ると、その組の範囲を、閉じたものも含めて消す（隠れていた行が見える）。バッファの全体の範囲を送る（見えている行の範囲だけを送ると、ほかの範囲が消える）。行の番号は、折り返さない塊（noWrap/set）と同じく、本体がバッファへ編集を適用するたびにその編集に合わせてずらす。範囲の中に行を足すと範囲が広がり、範囲の最後の行の次に足した行は範囲に入れない（折り返さない塊と違い、最後の行の行末への改行の挿入で足した行も入れない）。範囲の最初の行が、その前から始まる編集で行ごと置き換わったら、その範囲は次の一覧が届くまで使わない。Version の扱いは折り返さない塊と同じである（現在より新しい番号の一覧は捨て、本体が覚えている編集より古い番号の空でない一覧も捨てる）。拡張機能が異常で終わるか止まったら、本体はその拡張機能の範囲をすべて消す。新しい一覧が届いたとき、本体は開閉の状態を次のように引き継ぐ。初めて届いた範囲は開いている。- 最初の行が前の一覧の範囲（編集に合わせてずらした後のもの）と同じ範囲は、その開閉の状態を引き継ぐ。最後の行は変わってよい。閉じた範囲の全体を消して、下の範囲が同じ行へ来たときは、来た範囲の状態を使う（消した範囲の状態は引き継がない）。1 つの編集で、開いた範囲と閉じた範囲をまとめて置き換えたときは、引き継がずに開く- 閉じている範囲が新しい一覧に無ければ、利用者が開くまで閉じたまま残す。入力の途中で構文木が崩れて一部の範囲が抜けても、離れた場所の閉じた範囲が開かないようにするためである。ただし、新しい一覧の範囲と入れ子にならずに重なれば開く構文木が崩れたときに、範囲が 1 つも取れなくても空の一覧を送らない（空の一覧は、閉じた範囲も消す）。求めた範囲が無いのが確かなときだけ空を送る。ポップアップとプレビューの中のバッファでは、本体は範囲を使わず、すべて開いているものとして描く。古い本体（0.46.0 まで）は、知らない通知として捨てる（ログに残すだけ）。拡張機能は版を比べずに送ってよい。
- `gutter/set`: 通知。params は `GutterSetParams`。#397）。バッファの行の範囲ごとに、行番号の列に色を付ける（Neovim 0.12.5 の extmark のnumber_hl_group に当たる）。tree-sitter の拡張機能が、カーソルを含む構文のまとまりの行の行番号に色を付けるのに使う。一覧は、送った拡張機能とバッファの組ごとに持ち、同じ組の前の一覧だけを置き換える。空の一覧を送ると、その組の色を消す。行の番号は、印（sign/set）と同じく、本体がバッファへ編集を適用するたびにその編集に合わせてずらす。Version の扱いも診断と同じである（現在より新しい番号の一覧は捨て、本体が覚えている編集より古い番号の空でない一覧も捨てる）。拡張機能が異常で終わるか止まったら、本体はその拡張機能の色をすべて消す。行の範囲で送るので、まとまりの行の数によらず、1 つの範囲は数十バイトである。カーソルが動くたびに送ってよい。印の列の色（Neovim の sign_hl_group）は、まだ持たない。印の列を出す条件と一緒に、使う拡張機能を作るときにGutterHighlight の省ける項目として足す。古い本体（0.28.0 まで）は、知らない通知として捨てる（ログに残すだけ）ので、色は付かない。
- `input/ask`: リクエスト。params は `InputAskParams`、result は `InputAskResult`。FR-275）。choice/ask と同じく利用者の応答を待つので、本体はキー入力ごとの問い合わせの期限を適用しない。古い本体は method not found で応答する。
- `message/show`: 通知。params は `MessageShowParams`。
- `noWrap/set`: 通知。params は `NoWrapSetParams`。行を折り返す窓（本体の設定の lineWrap.enabled が真）の中で、指定した行の塊だけを折り返さずに描き、塊ごとに横へスクロールさせる。markdown の描画の拡張機能が、窓の幅に収まらないテーブルの行を、罫線をそろえたまま横にずらして見せるのに使う。塊の行は、折り返さない窓の行と同じく 1 つの見た目の行に描き、右の端で切る（仮想テキスト、隠した範囲、色を含む）。塊の行は、同じ窓ではどれも同じ横の位置（塊の左の端の列）から描くので、同じ列の文字は縦にそろう。横の位置は、カーソルが塊の行にあれば、折り返さない窓の横のスクロールと同じ規則（scroll.sideMargin の余白を残してカーソルを見せる）で動き、カーソルが塊を出ても保つ。塊の中の空の行（行末のセルしか無い行。罫線を inline の仮想テキストで描いた行など）にカーソルがあるときも動かさず、カーソルを本文の 0 列目に描く（0.34.0 の本体から）。塊の行の上でマウスの横のホイールを回すと、その塊の位置だけを mouse.scrollColumns の列だけ送る。塊の行の上の j、k、gj、gk、スクロール、マウスで押した位置は、塊の行の高さを 1 とし、塊の左の端から数えた見た目の列で数える。塊の外の行は、今までどおり折り返す。行を折り返さない窓（lineWrap.enabled が偽）では、この一覧は何もしない。一覧は、送った拡張機能とバッファの組ごとに持ち、同じ組の前の一覧だけを置き換える。空の一覧を送ると、その組の塊を消す（折り返して描く）。行の番号は、行番号の列の色（gutter/set）と同じく、本体がバッファへ編集を適用するたびにその編集に合わせてずらす。Version の扱いも診断と同じである（現在より新しい番号の一覧は捨て、本体が覚えている編集より古い番号の空でない一覧も捨てる）。HideModes の扱いは隠した範囲（conceal/set）と同じで、ModeInsert（insert） を書けば、インサートモードの窓ではその塊を無いものとして扱い、折り返して描く。拡張機能が異常で終わるか止まったら、本体はその拡張機能の塊をすべて消す。古い本体（0.33.0 まで）は、知らない通知として捨てる（ログに残すだけ）ので、塊の行も折り返して描く。使う拡張機能は、要る版を VersionLess で initialize の apiVersion と比べ、古い本体では折り返されても崩れない形で描く。
- `option/get`: リクエスト。params は `OptionGetParams`、result は `OptionGetResult`。本体の設定の項目の今の値（利用者が :set で変えた値、拡張機能が入れた値、初めの値の段を重ねた、本体が使う値）を読む。古い本体（0.14.0 まで）は method not found で応答する。
- `option/set`: リクエスト。params は `OptionSetParams`、result は `OptionSetResult`。本体の設定の項目の値を、拡張機能から変える。項目の名前は、設定ファイルと :option.set と同じ正規の名前（"indent.width" など）で書く。値は項目の型の JSON の値（真偽は true か false、整数は 10 進の整数、文字列は JSON の文字列）で書き、null はその項目の値を取り下げる。本体は、表に無い名前、範囲の合わない項目（下の Buffer）、ファイルから判定して決める項目（filetype）、型の違う値、範囲の外の値を、:option.set と同じ検査で確かめ、1 つでも通らなければどの値も入れずに、code が CodeInvalidParams の誤りで応答する。# バッファごとの項目Buffer を書くと、そのバッファの範囲がバッファごとの項目を変える。値はバッファの初めの値の段の最後の段（.editorconfig の後）に入り、利用者が :set と :option.set で変えた値には勝たない。拡張機能ごとに値を分けて持ち、同じ項目に複数の拡張機能が値を入れたら、宣言ファイルを先に読んだ拡張機能の値が勝つ（本体の操作の提供者の選び方と同じ順）。後から届いた順にしないのは、拡張機能の起動の速さで値が変わらないようにするためである。値は Options に書いた項目だけを変え（書かなかった項目は前に入れた値のまま）、null で取り下げる。ファイルの種類が変わっても、本体は値を捨てない（buffer/open を新しいファイルの種類で送り直すので、拡張機能が送り直す）。送り直した値に、その種類を OptionSetParams.FileType で付けると、本体のファイルの種類ごとの段と同じく :set の値を隠す。# エディタ全体の項目Buffer を省く（0）と、範囲がエディタ全体の項目を変える。値は設定ファイルの値に勝ち、利用者が :set と :option.set で変えた値には勝たない。複数の拡張機能の勝ち負けは、バッファごとの項目と同じである。# 拡張機能が止まったとき拡張機能が異常で終わった、無効になった、:ext sync で止めたときは、本体はその拡張機能が入れた値をすべて取り下げる（他の表示のデータと同じ）。起動し直した拡張機能は、buffer/open を受けて値を送り直す。古い本体（0.14.0 まで）は method not found で応答する。
- `pane/open`: リクエスト。params は `PaneOpenParams`、result は `PaneOpenResult`。
- `pane/resize`: リクエスト。params は `PaneResizeParams`、result は `PaneResizeResult`。左から右へ隣り合って並ぶ 2 つ以上のペインの幅を、1 回で変える（API 0.46.0 で足した）。ペインは、その拡張機能が pane/open で開いた部品の ID（PaneSize.View）か、そのバッファをタブに持つ client のペイン（PaneSize.Buffer。PaneOpenParams.Anchor と同じ）で指す。幅は境目の線を含まない桁数で数え、指したペインの桁数の和（並びの合計）は変わらない（並びの外側の境目は動かさないので、並びの外のペインの幅は変わらない）。各ペインの狙いは、Cells があればその桁数、Percent があれば並びの合計の Percent %（四捨五入）、どちらも無ければ残りの等分（端数は右へ）で、どちらも無いペインが無ければ最も右のペインが残りになる。本体は境目を動かす順を決め、動かし終えてから、動かした後の各ペインの桁数（PaneResizeResult.Cells）で応答する。tmux では狙いのとおり、herdr app では狙いと 1 桁違うペインがあることがあり、応答は秒の単位になりうる（待つ上限 40 秒）。誤りは、params の誤り・指せないペイン・隣り合っていない並び・1 桁に満たない狙いが Invalid params（-32602）、端末多重化ソフトの外とherdr（CLI）と resize を知らない古い herdr app の mod が ErrorCodePaneUnsupported（-32002）（-32002）、端末多重化ソフトの操作の失敗がInternal error（-32603）である。古い本体（0.45.0 まで）は MethodNotFound（-32601）で答えるので、要る版を VersionLess でinitialize の apiVersion と "0.46.0" と比べる。詳しくは ext の paneresize.go の冒頭の doc にある。
- `popup/open`: リクエスト。params は `PopupOpenParams`、result は `PopupOpenResult`。
- `popup/show`: 通知。params は `PopupShowParams`。
- `progress/report`: 通知。params は `ProgressReportParams`。時間のかかる処理（言語サーバーの読み込み、パーサのビルド、道具の入れ込み）の進み具合を知らせる。中身は LSP 3.17 の WorkDoneProgress の begin、report、end に対応させた。1 つの処理を、拡張機能が決めた識別子（Token）で表し、begin で始め、report で中身を変え、end で終える。本体は、続いている進み具合と、終わってから設定 progress.doneMs のミリ秒が過ぎていないものを、編集の client の画面の右下に重ねて出す（設定 progress.show が false なら出さない）。本体が入れ子の待ち（保存の前の整形の buffer/willSave の応答など）をしている間も、取っておかずにその場で出す。識別子は拡張機能ごとに分けて扱うので、他の拡張機能の識別子と重なってもよい。続いている識別子の begin は、その進み具合を始め直す（表題と本文と百分率を置き換える）。begin の無い（終えた後を含む）識別子の report と end は捨てる。拡張機能が異常で終わるか止まったら、本体はその拡張機能の進み具合をすべて消す（他の表示のデータと同じ）。拡張機能は、終えずに止まる処理（取り消し、失敗）も、Failed を true にした end で終える。失敗の理由は message/show で知らせる。本体は、その拡張機能が後から届けるもの（editor/open、message/show、choice/ask）を出す client と同じ client の画面にだけ出す（その拡張機能へ最後に問い合わせを始めた client。問い合わせていなければ操作中の client）。分割したペインのどの client にも出すと、同じ進み具合が 2 回出るためである。古い本体（0.13.0 まで）は、知らない通知として捨てる（ログに残すだけ）。
- `register/set`: リクエスト。params は `RegisterSetParams`、result は `RegisterSetResult`。拡張機能が本体のレジスターへテキストを入れる（API 0.25.0 で足した）。拡張機能は、レジスターの名前、テキスト、文字単位か行単位かを渡す。本体は、名前を指定した y と同じくレジスターへ書く。名前を省けば無名のレジスター（履歴の先頭に積む）、a〜z はそのレジスターに書いて履歴にも積み、A〜Z は追記した後の内容を積み、_ には何も書かない。履歴の先頭が変わったら、本体の y と同じく、本体の設定（registers.clipboard）に従ってホストのクリップボードへ送る。知らせも本体の y と同じにする。書いたことは知らせず、履歴の 1 件の上限（registers.maxEntryBytes）を超えて積まなかったことと、クリップボードへ送るには大きすぎたことだけを、メッセージの行に出す。使えない名前（Vim の読み取り専用のレジスター . : % なども含む）は、本体の y と同じく E354 をメッセージの行に出し、何も書かずに、code が CodeInvalidParams の誤りで応答する。メッセージとホストのクリップボードは、Origin のキーを打った client へ送り、Origin が無ければ操作中の client へ送る。本体は届いた順に書くので、続けて入れる（"ac の後の "Ac）ときは、届く順が入れる順になるよう送る（ext/server の SetRegisterAsync は、呼んだ順に 1 つずつ送る）。利用者がレジスターの名前を前に付けて contributes.popupKeys のキーを打ったとき（"ac）は、本体はその名前を view/key のRegister（ViewKeyParams）に入れて知らせる。拡張機能は、それを RegisterSetParams.Register に入れて送れば、利用者の指定どおりに入れられる。マクロとドットリピートの再生中は、Sync を書いた popupKeys のキーに view/keySync を送り、入れる中身を応答（ViewKeyResult）で受ける。古い本体（0.24.0 まで）は register/set に method not found で応答し、view/key の Register を送らない（古い本体では、"a の後のキーは popupKeys に当たらず、本体のキーとして解釈する）。
- `sign/set`: 通知。params は `SignSetParams`。
- `statusline/set`: 通知。params は `StatusLineSetParams`。宣言ファイルの contributes.statusline で足した部品の中身を送る。本体は、部品の ID ごとに最後に届いた中身を持ち、利用者が設定の statusline か tabline に並べた部品だけを描く。並べていない部品の中身も持つので、拡張機能は設定を知らずに送ってよい。宣言ファイルで足していない部品の ID と、他の拡張機能が足した部品の ID の通知は捨てる。拡張機能が異常で終わるか止まったら、その拡張機能の部品の中身をすべて消す（他の表示のデータと同じ）。中身はバッファに依らず、どの client のどのバッファのステータス行にも同じものを出す（仮。lualine の mrreview の状態と、本体のメモリの使用量のような、エディタ全体の状態を出す部品を想定した）。
- `view/append`: 通知。params は `ViewAppendParams`。
- `view/close`: 通知。params は `ViewCloseParams`。
- `view/update`: 通知。params は `ViewUpdateParams`。
- `virtualText/set`: 通知。params は `VirtualTextSetParams`。バッファの位置に、本文に無い文字列（仮想テキスト）を色付きで出す。インレイヒント（LSP の textDocument/inlayHint）、行末の注記、行頭の空白の上に重ねるブロックの範囲の罫線などに使う。一覧は、送った拡張機能とバッファの組ごとに持ち、同じ組の前の一覧だけを置き換える。空の一覧を送ると、その組の仮想テキストを消す。位置は、診断（diagnostic/set）と同じく、本体がバッファへ編集を適用するたびにその編集に合わせてずらす。Version は一覧を計算するもとにしたバージョン番号で、扱いも診断と同じである（現在より新しい番号の一覧は捨て、本体が覚えている編集より古い番号の空でない一覧も捨てる）。拡張機能が異常で終わるか止まったら、本体はその拡張機能の仮想テキストをすべて消す。古い本体（0.18.0 まで）は、知らない通知として捨てる（ログに残すだけ）ので、仮想テキストは出ない。
<!-- generated:methods:end -->
