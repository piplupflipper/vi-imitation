[基本設計](../basic-design.md) / 6. 標準の拡張機能 / 6.4 DAP（2/2）

#### 作らないデバッグの機能

次の機能は、作る範囲に入れていない。

- 行末の変数の値（FR-296）。作る範囲から外した（#426）
- `runInTerminal`（FR-288）。nvim-dap-view の `console` の区画の端末と、VS Code の `integratedTerminal` には当たるものを持たない。デバッグ対象の出力は、出力の区画に出す
- `preLaunchTask` と `postDebugTask`（VS Code のタスク）と `compounds`（FR-281）
- データのブレークポイント、関数のブレークポイント、ログの出力点（`logMessage`）、ヒットの回数の条件（`hitCondition`）、メモリの表示、逆向きのステップ実行（#399）

REPL の補完は、本体と DAP の拡張機能で分担して作ってある。

- 本体は、`console` の部品の入力の行で、拡張機能に候補を問い合わせる（FR-297、#427、基本設計 1.4「入力の行の補完」）
- DAP の拡張機能は、アダプターの `completions` の候補で答える（FR-310、#430、基本設計 6.4「REPL の補完」）

#### デバッグの構成とアダプターの起動

構成を選んで値を決め、アダプターを起動して接続する処理は、`cmd/vi-imitation-ext-dap` の次のファイルにある（#408）。

| ファイル | 処理 |
|---|---|
| `config.go` | 設定の読み取り |
| `launchjson.go` | `.vscode/launch.json` の読み取り |
| `resolve.go` | 構成の選択と値の決定 |
| `resolvecmd.go` | 外部のコマンドの起動 |
| `transport.go` | アダプターの起動と接続 |
| `picker.go` | 構成とプロセスの一覧 |

構成と値の決め方の細部は、次のとおりである。

- 構成の候補の一覧と `${pickProcess}` の一覧は、`pane/open` の `center` と `closeOnSelect` の一覧で出す。`choice/ask` は番号のキーで選ぶ 9 つまでの問いなので、無視できる項目を続けるかの問いにだけ使う
- 設定の構成と 1 組の設定の構成の `${workspaceFolder}` は、バッファのファイル（無ければ操作中の client の作業ディレクトリ）の Git の根（`ext/project` の `GitRoot`）にする。Git の作業ツリーの外なら、作業ディレクトリにする
- `.vscode/launch.json` は、バッファのファイル（無ければ作業ディレクトリ）から親へたどって探す（`ext/project` の `Root` に `.vscode/launch.json` を目印に渡す）。Git の作業ツリーの中なら、ホームディレクトリの `.vscode` などを拾わないよう、Git の根より上へはたどらない
- 構成に書いていない値（venv の python、`cwd`）は、`ext/project` で補わない。値は、構成と `resolveCommand` で決める（基本設計 6.7「プロジェクトの根と実行ファイルの探索」）
- `transport` を省いたアダプターは `stdio` にする
- 設定の形の誤り（対応していない `transport`、文字列でない `command` など）があると、`initialize` を失敗させる
- 1 組の設定の構成は、`type` を `adapterID`（既定は `go`）にし、`type`、`request`、`name` もアダプターへ送る。dlv 1.27.2 で、送っても始まることを確かめた
- 1 組の設定の構成にだけ、省いた `program` と、省いたアダプターの `cwd` に、ファイルのディレクトリを使う
- 無視できる項目の問いと `console` の置き換えは、どの出どころの構成にも当てる
- `linux` の上書きは `.vscode/launch.json` の構成だけに当て、`linux`、`windows`、`osx` のキーはどの構成からも除く
- `envFile` の相対パスは、`${workspaceFolder}` から解く
- `serverPort` の `host` は、アダプターに変数を含まない `host` を書けばそれ、無ければ `127.0.0.1` にする
- `serverPort` のアダプターは接続を閉じても次の接続を待ち続けるので、`disconnect` の後に終わるのを待たずに止める
- `${workspaceFolder:名前}` のように引数を付けた変数は、扱えない変数にする
- `${columnNumber}` は文字の数で数える
- `${pickProcess}` の一覧からは拡張機能のプロセスを除き、コマンドラインの引数の区切り（NUL）を空白にして、200 文字で切る
- 構成の候補、`${pickProcess}`、10 以上の選択肢を持つ `pickString` の一覧では、項目の `label` の改行を空白にし、不正な UTF-8 を U+FFFD に置き換える（`ext/listtext` の関数 `CleanLabel`、#836）。ESC などのほかの制御文字は残し、本体が `^[` の形で描く

開始の準備は、候補の一覧、問い、`${pickProcess}`、`resolveCommand` の処理である。
準備の間は、もう一度の `debug.continue` と `debug.runLast` を断る。
`debug.terminate` で準備を取り消すと、一覧を `view/close` で閉じ、外部のコマンドのプロセスグループへ SIGKILL を送る。

外部のコマンドが終わったか、拡張機能が止めた後は、500 ミリ秒で標準出力を読むのを打ち切る（`exec.Cmd` の `WaitDelay`）。
外部のコマンドが、標準出力の書き込み口を持ったままの子プロセスを、プロセスグループの外（`setsid`）に残すことがあるためである。
終了コードが 0 なら、それまでに読んだ出力を使い、その旨をログに書く。

外部のコマンドの失敗の知らせでは、コマンドの名前を実行ファイルの最後の名前にし、標準エラー出力の要旨を文の前に置く。
メッセージの行が、画面の幅で切れるためである。
コマンドの全体と失敗の全文は、ログに書く。

`serverPort` で決めたポートを別のプロセスに先に取られて、アダプターが待ち受ける前に終わったら、ポートを選び直して 1 回だけ起動し直す。
別のプロセスが先に待ち受けていて、そこへ繋がってしまう場合は防げない。
ソケットのパスを渡す形は、vscode-js-debug が子のセッションの接続もそのパスで受けるかを確かめていないので、使っていない。

受け取り先の無い部品の知らせは、応答を待っている `pane/open` があるときだけためておく（`picker.go`）。
待つものが無くなったら捨てる。

##### アダプターの見張り

Linux では、拡張機能とアダプターの間に、見張りのプロセスを置く（`guard_linux.go`）。
拡張機能は、自分の実行ファイルを引数 `--vi-imitation-ext-dap-guard` で見張りとして起動し、見張りにアダプターを起動させる。

見張りは、子の回収役（`PR_SET_CHILD_SUBREAPER`）になり、`SIGTERM` を受けるとアダプターとその子孫を止める。
`SIGTERM` には、拡張機能が SIGKILL で終わったときの `Pdeathsig` を含む。
見張りは、アダプターへ `SIGTERM` を送って 500 ミリ秒待ち、残った子孫（`/proc` の親のプロセス ID でたどる）へ `SIGKILL` を送る。
アダプターが自分で終わったときの子孫の扱いは、基本設計 6.4「デバッグのペインとセッションの後始末」の「デバッグ対象が残した子孫」にある。

見張りを置くのは、vscode-js-debug の `dapDebugServer.js` が、`SIGTERM` で終わるときにデバッグ対象の node を残すためである。
見張りが無いと、拡張機能が SIGKILL で終わったときに、デバッグ対象が孤児で残る。

アダプターの子孫から抜け出したプロセスは止めない。
`attach` の相手と、二重の fork の後に別の回収役の下に入ったものが、これに当たる。

Linux 以外では見張りを使わず、アダプターを直に起動するので、子孫は残りうる。

##### `${pickProcess}` の型

構成の値の全体が `${pickProcess}` だけの文字列なら、展開した値（プロセス ID）を JSON の数にして送る。
`ext/expand` は、文字列の全体が 1 つの変数でも、展開した結果を文字列にする（基本設計 6.7「設定の文字列の変数の展開」）。
このため、DAP の拡張機能が、展開の後に数へ直す。
ほかの文字と混ざった値（`"pid ${pickProcess}"`）は、文字列のままにする。

数にするのは、dlv 1.27.2 の `attach` が `processId` を数でしか受けないためである（`service/dap/types.go` の `ProcessID int`）。
オーナーの nvim の `dap.utils.pick_process` も数を返す。
VS Code の `${command:pickProcess}` の値がアダプターへどの型で届くかは、確かめていない。
`${input:…}` は数に直さない（#417、基本設計 6.4「inputs による値の入力」の「値の型」）。

##### 外部のコマンドの値の中の `${…}`

外部のコマンドの値の中の `${…}` は、展開し直さずに文字のまま送る（基本設計 6.4「アダプターのつなぎ方」）。
構成に残ったときに誤りにするのは、`${port}` と `${clientAddr}` である。

外部のコマンドの出力の `configuration.type` は、アダプターを差し替えることになるので、扱えない項目として始めない。
`configuration.request` は置き換えられる。
置き換えた値で、`launch` か `attach` か（送るリクエストと終え方）を決める。

##### 既に動いている dlv への `attach` の終え方

`attach` のセッションを終えるときは、`disconnect` の前に、置いたブレークポイントを空の `setBreakpoints` で外し、止まっていれば `continue` を送る。
`disconnect` の `suspendDebuggee` は、false で明示する。

DAP の仕様の `DisconnectArguments.suspendDebuggee` は「If unspecified, the debuggee should resume execution」である。
一方、dlv 1.27.2 の `--accept-multiclient` のサーバーは、切断の後もデバッグ対象を止まったまま残す（`service/dap/server.go` の `onDisconnectRequest`）。
ブレークポイントも残すので、続けても次のブレークポイントでまた止まった（2026-11-25 に、`dlv exec --headless --accept-multiclient --continue` で確認）。

##### 制御端末の無いセッション

Linux では、見張りと外部のコマンドを `Setsid` で起動し、本体と別の、制御端末を持たないセッションにする。
`Pdeathsig` も付ける。

端末多重化ソフトの外では、拡張機能は本体と同じセッションにいて、本体の端末を制御端末に持つ。
同じセッションのままアダプターを起動すると、debugpy 1.8.22 のランチャー（`launcher/debuggee.py`）が `/dev/tty` を開き、`os.tcsetpgrp` でデバッグ対象を端末の前面にする。
本体は端末の前面から外れ、次のキーで止められる。

`Setsid` で起動する形は、pty の上の対話シェルから本体を直に起動して（端末多重化ソフトの外）確かめた。
debugpy、dlv、vscode-js-debug の `launch` で本体は止められず、`debug.terminate`、拡張機能への SIGKILL、`:qa!` の後に何も残らなかった。
デバッグの機能は端末多重化ソフトの中で使う前提とし、外での動作は、この制御端末の扱いの範囲で対応する。

##### 実物のアダプターでの確かめ

2026-11-25 に、拡張機能を本体の役のテストから動かして、実物のアダプターで次のとおり確かめた。
dlv の `launch` は、`make dist` の本体を tmux で起動した画面でも確かめた。

| アダプターとバージョン | つなぎ方 | `request` | 結果 |
|---|---|---|---|
| dlv 1.27.2 | `clientSocket`（設定の構成と、1 組の設定） | `launch` | 停止。ステップ実行と出力も成功 |
| debugpy 1.8.22 の `debugpy-adapter` | `stdio` | `launch`（`console` が `internalConsole`、`integratedTerminal`、省いた） | 3 つとも停止 |
| debugpy 1.8.22 の `python -m debugpy --listen` | `connectFrom`（`connect` の `port` は文字列） | `attach` | 停止。`disconnect` の後もデバッグ対象は継続 |
| vscode-js-debug（`dapDebugServer.js`） | `serverPort` | `launch` | 停止には子のセッションが必要 |
| dlv 1.27.2（`dlv exec --headless --accept-multiclient --continue`） | `server` | `attach`（`mode` が `remote`） | 停止。終えた後もデバッグ対象は継続（出力が増え続けた） |

vscode-js-debug の `launch` では、node がデバッグ対象を起動し、アダプターが `startDebugging` を送る。
その `request` は `launch` で、`configuration` に `type`、`name`、`__pendingTargetId` が入る。
アダプターは、`supportsStartDebuggingRequest` を申し出なくても `startDebugging` を送ってきた。
デバッグ対象は、子のセッションで止まる（基本設計 6.4「複数のセッション」）。
デバッグ対象の node が動いている間に拡張機能へ SIGKILL を送り、アダプターと node が残らないことを `ps` で確かめた。

debugpy 1.8.22 は、`console` を省いても始まり、出力も `output` イベントで届いた。
debugpy 1.8.20 のソースを読んだ見込み（省いたときも `runInTerminal` を求めて始めない）は、1.8.22 では当たらなかった。
同梱の設定の例は、バージョンに依らないよう `console` を `internalConsole` と書く。

#### 複数のセッション

複数のセッションの処理は、`cmd/vi-imitation-ext-dap` の次のファイルにある（#412）。

| ファイル | 処理 |
|---|---|
| `session.go` | 子のセッションの開始と、親を終えるときの子の終了 |
| `transport.go` | 子のセッションのつなぎ方の決定（`spawnChild`） |
| `selection.go` | 動いているセッションの一覧と、今のセッションの選択 |
| `stopped.go` | 止まったセッションの記録と、止まった位置の表示 |
| `resume.go` | 続行、ステップ実行、一時停止の送信 |
| `breakpoints.go` | 全セッションへのブレークポイントの送信と、応答の統合 |
| `waiter.go` | 再生中の操作が停止を待つセッションの判定 |
| `startstop.go` | 最上位のセッションの開始、始め直し、終了 |
| `cleanup.go` | 終わったセッションの後始末 |

この処理は、基本設計 6.4「セッションと状態の分離」と「capabilities に応じた操作」の取り決めを実装している。

スレッドの ID が未知かどうかは、ID とは別の項目に持つ。
vscode-js-debug はスレッドの ID に 0 を使うので、0 を未知の印にできないためである。

実行位置の印は、止まっているセッションごとに付け、同じ行の印は 1 つにする。
セッションが続けたか終わったときは、そのセッションの印だけを消す。
続行とステップ実行では、リクエストを送る直前に、遅れた応答を捨てるための世代（下の「遅れた応答」）を進めるのと同時に印を消す（`session.resume`、#1127）。
世代を進める前に消すと、止まった位置を出す途中の処理が、消した後に印を付け直すためである。
リクエストが失敗したら、消した印を戻す。
ただし、次のときは戻さない。

- アダプターが終わったことによる失敗のとき
- 応答を待つ間に、別の停止の印が付いたとき。新しい停止の印を残す

セッションが 2 つ以上あれば、止まったときのメッセージにセッションの名前を添える。

2 回目の `initialized` を受けると、ブレークポイント、有効な例外のフィルター、`configurationDone` を送り直す。
dlv 1.27.2 は `restart` の後に `initialized` を送り（`service/dap/server.go` の `onRestartRequest`）、送り直さないと止まらなかった。
vscode-js-debug 1.117.0 の子のセッションも、`attach` と `launch` の応答の後に 2 回目の `initialized` を送る。

`startDebugging` には、子のセッションの接続ができたら、受け付けたことを応答する。
つなげなかったとき、引数が誤っているとき、親が終わるところのときは、失敗を応答する。
nvim-dap の `start_debugging` も、接続か起動ができた後に応答する。

`serverPort` では、親と子で 1 つのアダプターのプロセスを使う。
使っているセッションの数を `adapterProc` で数え、最後のセッションが抜けたときに止める。

親のセッションが終わるときは、子を先に終える。
`debug.terminate` のほか、親のアダプターが `terminated` を送ったときと、親の接続が切れたときも同じである。

子のセッションの後始末が終わったことは、ログに書き、メッセージの行には出さない。
debugpy は子のプロセスごとに子のセッションを作るので、終わるたびにメッセージの行へ出すと多いためである。
アダプターが異常終了したときと、後から届いた失敗の応答（下の「後から届いた失敗の応答」）があるときは、メッセージの行に出す。
子のデバッグ対象が `exited` を送ったときは、後始末とは別に、終了コードをメッセージの行に出す（`session.handleEvent`）。

一度も止まる前の一時停止で、今のセッションがスレッドを選んでいなければ、今のセッション、後に始めたセッションの順に `threads` を問い合わせ、スレッドを持つ最初のセッションへ送る。
どのセッションにもスレッドが無ければ、そのことをメッセージの行に出す。

`debug.restart` は、最上位のセッションのアダプターが `supportsRestartRequest` を持てば、そのセッションへ、前回の構成を `arguments` にした `restart` を送る（FR-286）。
ただし、`exited` か `terminated` のイベントを受けたか、`debug.terminate` などで終え始めたか、アダプターのプロセスかアダプターへの接続が終わっていれば、`restart` を送らずに、終えてから始め直す（基本設計 6.4「終了と切断」）。
2026-11-25 の手元のバージョンでは、dlv 1.27.2 と vscode-js-debug 1.117.0 が持ち、debugpy 1.8.22 は持たなかった。
vscode-js-debug は、`restart` の後に古い子のセッションを終え、新しい子のセッションを求めた。

デバッグ対象の出力は、セッションごとに `server.TextLog` に足し、出力の区画に結びつける（基本設計 6.4「デバッグのペインとセッションの後始末」）。

##### 状態の置き場

動いているセッションは `debugger.sessions`（始めた順）に、今のセッションは `debugger.cur` に持つ。
セッションごとの状態は `session` に持ち、`debugger.mu` で守る。
この状態は、止まっているか、選んでいるスレッドとフレーム、実行位置、`setBreakpoints` を送り始めたか、子のセッションの一覧である。
最上位のセッションは一度に 1 つで、デバッグ中かは `sessions` が空でないかで決める。

##### 今のセッションの決め方

今のセッションは、nvim-dap（コミット cfa2d58f4537aca6ca83e2de1a0d9f1491121264）の `lua/dap.lua` に合わせて決める。

- `listeners.after.event_stopped['dap.sessions']` と同じく、今のセッションが止まっていなければ、止まったセッションを今のセッションにする
- `first_stopped_session` と同じく、続行とステップ実行は、今のセッションが止まっていなければ、止まっているセッションへ送る

最後に止まったセッションを今のセッションにすると、今のセッションが動き出した後に、ほかに止まっているセッションへ続行が届かず、`debug.terminate` でしか抜けられなくなる。
debugpy の `subprocess.Popen` の子と親、`multiprocessing.Pool(2)` の 2 つのワーカーが、この場合に当たる。

止まっているセッションへ替えて送るときは、そのことをメッセージの行に出す。
再生中（`sync`）の操作が待っていないセッションが止まったときも、今のセッションを替えない。

##### 今のセッションの選び直し

今のセッションが終わったら、止まっているセッション（始めた順）、終わったセッションの親、最初のセッションの順に選ぶ。

デバッグのペインは、選択を取得する関数 `currentSelection` と、選び直す関数 `selectSession`、`selectThread`、`selectFrame` を使う。
選択が変わると、`onSelect` に登録した関数を呼ぶ。
選び直す関数は、どれも世代を進める。

##### ブレークポイントの検証の印

`setBreakpoints` の応答は、セッションごとに記録する。
どれかのセッションが検証できたものを `breakpoint`、どのセッションも検証できなかったものを `breakpointUnverified` にする。
行は、始めた順に、検証できた応答の行を採る。

vscode-js-debug は、親のセッションでも子のセッションでも、応答では `verified` を false にする。
子のセッションの `launch` は、後から `breakpoint` イベント（`reason` が `changed`）で検証を知らせる。
`attach` は知らせずに、止まったときの `stopped` の `hitBreakpointIds` で、止まったブレークポイントを示す。
このため、イベントと `hitBreakpointIds` のどちらでも、検証できたものにする。

送った数と合わない応答は、印に使わない。
vscode-js-debug の子が、2 回目の `initialized` の後に送り直した `setBreakpoints` へ返す空の列が、これに当たる。
すべてのセッションが終わったら、ブレークポイントを検証を待つ状態（`bpPending`、印は `breakpoint`）に戻す。

##### 子の構成

`configuration` はそのまま送り、`request` のキーを足さない。
nvim-dap（コミット cfa2d58f4537aca6ca83e2de1a0d9f1491121264）の `start_debugging` は `config.request = body.request` と足す。
vscode-js-debug 1.117.0 と debugpy 1.8.22 は、足さずに始まった。

子のセッションの名前は、`configuration` の `name`（無ければ親の名前）である。
アダプターの表の名前と `adapterID` は、親と同じにする。

##### 再生中の操作

マクロとドットリピートの再生中（`provider/invoke` の `sync` が true）の続行、ステップ実行、一時停止は、送ったセッションだけの次の停止か、そのセッションの終わりで応答する。
開始と `restart` は、最上位のセッションとその子孫の次の停止で応答する。
このため、vscode-js-debug の開始は、子のセッションの最初の停止で応答する。
待っていないセッションが止まっても、カーソルを移さない。

##### 条件付きのブレークポイント

アダプターが `supportsConditionalBreakpoints` を持たなければ、条件付きのものを送らず（置かず）、セッションごとに 1 回メッセージの行に出す（FR-286）。
送らなかったものは、そのセッションでは検証できなかったものとして印を付ける。

nvim-dap は、`notify_if_missing_capability`（`lua/dap/session.lua`）で知らせるだけで、条件ごと送る。
条件を外して置くと、ループの中の条件付きのブレークポイントが毎回止まるので、この拡張機能は置かない。

##### 後から届いた失敗の応答

待ち終えたリクエストへ失敗の応答が届いたら、捨てずに、メッセージの行に出す。
dlv 1.27.2 の `onRestartRequest` は、`restart` に成功の応答を送った後にビルドや起動に失敗すると、同じ `request_seq` へ失敗の応答（「Failed to restart」）を送る。

dlv は、その後に `terminated` を送る。
失敗の知らせだけでは、すぐ後の「デバッグを終了した」で上書きされて読めないので、終わりの知らせに理由を添える。
同じく、続行とステップ実行を止まっているほかのセッションへ替えて送ったことは、そのセッションの次の停止の知らせに添える。

##### 遅れた応答

遅れた応答を捨てるための世代（FR-287）を進めるのは、次のときである。

- 止まったとき
- `continued` を受けたとき
- 続行とステップ実行と一時停止を送る直前
- セッションかスレッドかフレームを選び直したとき
- `restart` を送る直前

止まっている間に送る次のリクエストは、世代つきの呼び出し（`session.callGen`）で送り、応答が届いたときに世代が進んでいれば、応答を使わない。

- 止まった位置を出す `stackTrace` と、スレッドの区画のフレームを読む `stackTrace`（FR-287）
- `scopes`、`variables`、`evaluate`（FR-305）
- `setExpression`、`setVariable`、`completions`、`exceptionInfo`

次のリクエストは、`session.callGen` を使わず、応答が届いたときに世代を確かめない。

- 止まっていないときの REPL の `evaluate`。`frameId` を付けずに送り、結果を REPL に出す（FR-293）
- スレッドの区画の `s` でスレッドを選ぶときの `stackTrace`（`levels` 1）。先頭のフレームを選ぶために送る
- 操作の送り先のスレッドを決める `threads`（`session.threadID` と `debugger.pauseTarget`）
- 停止の知らせに添えるスレッドの名前を読む `threads`（`session.threadName`）。応答の後に、セッションがまだ止まっているかと、送り先が替わったままかを確かめる（`session.noticeSwitchedStop`）

止まった位置を出す `stackTrace` の応答を捨てたときに、セッションがまだ止まっていれば、新しい世代で `stackTrace` を送り直す（`session.stopped`、FR-512）。
捨てた応答は使わない。
続行、ステップ実行、`restart` の後と、デバッグを終え始めた後なら、送り直さずに終える。

スレッドの区画の `threads` は `session.callGen` を使わないが、応答の後に世代を確かめ、進んでいれば捨てる（`pane.threadsOf`）。

変数の参照は、セッションごとに持つ（FR-302）。

##### vscode-js-debug の `processId` の `attach`

vscode-js-debug には、`processId` で `attach` できない。
手元の vscode-js-debug 1.117.0 の `dapDebugServer.js` は、`attach` の `processId` を読まない。
ソースには、`processId` を読む処理も、SIGUSR1 を送る処理も無い。
2026-11-25 に、`--inspect` を付けずに起動した node へ `processId` で `attach` すると、アダプターは既定の `localhost:9229` へ繋ごうとした。
結果は、「Could not connect to debug target at http://localhost:9229: Could not find any debuggable target」で断られた。

VS Code では、`processId` から inspector を開かせる処理を VS Code の拡張機能の側が持つと見ている（未確認）。
拡張機能は、アダプターごとの処理を足さない。
同梱の設定の例にはこの構成を入れず、`kill -USR1` で inspector を開かせてから `port` で `attach` する手順を使い方に書いた。

##### 複数のセッションの確かめ

vscode-js-debug のバージョンは、`dapDebugServer.js` の置き場には無い。
`launch` の後にアダプターが送る `output`（`category` が `telemetry`）の `adapterVersion` は、1.117.0 だった。

2026-11-25 に、`make dist` の本体を tmux の独自のサーバーで起動し、次のとおり確かめた。
vscode-js-debug、debugpy、dlv は、拡張機能を本体の役のテストから動かしても確かめた。

| アダプターとバージョン | つなぎ方 | 場面 | 結果 |
|---|---|---|---|
| vscode-js-debug 1.117.0（node 26.1.0） | `serverPort` | JavaScript の `launch` | 子のセッションで停止 |
| vscode-js-debug 1.117.0（tsx 4.23.0） | `serverPort` | TypeScript の `launch`（`runtimeExecutable` が tsx） | 孫のセッションで停止 |
| vscode-js-debug 1.117.0 | `serverPort` | `node --inspect` で動いているプロセスの `port` への `attach` | 子のセッションで停止 |
| vscode-js-debug 1.117.0 | `serverPort` | `processId` の `attach` | 開始できない（上の「vscode-js-debug の `processId` の `attach`」） |
| debugpy 1.8.22 | `stdio`、子は `connectFrom` | `subprocess` で Python の子のプロセスを起動する `launch` | 親と子の両方のブレークポイントで停止 |
| dlv 1.27.2 | `clientSocket` | Go の `launch` | 停止 |

JavaScript の `launch` では、ステップ実行、続行、`debug.restart`（`restart` を送った）、`debug.terminate` ができた。
終えた後に、アダプターとデバッグ対象は残らなかった。

TypeScript の `launch` では、子のセッションが 2 段（tsx と、その子の node）で作られた。
ステップ実行、続行、`debug.terminate` ができ、何も残らなかった。

`port` への `attach` では、ステップ実行ができ、`debug.terminate` の後もプロセスは動き続けた。

debugpy の `launch` では、親のブレークポイントで止まり、続けると、子のプロセスのブレークポイントで、子のセッション（`Subprocess <PID>`）が止まった。
子を続けると子のセッションだけが終わり、親は最後まで動いた。
子が止まっている間の `debug.terminate` で、親と子のプロセスとアダプターは残らなかった。
`debug.restart` は、終えてから始め直した。

dlv の `launch` では、ステップ実行ができた。
`debug.restart` は `restart` を送り、ビルドし直して同じブレークポイントで止まった。
`debug.terminate` の後に何も残らなかった。

拡張機能のプロセスグループへの SIGKILL は、vscode-js-debug の `launch` で止まっている間と、debugpy の子のセッションが止まっている間に送った。
どちらも、アダプターとデバッグ対象（debugpy は親と子のプロセス）が残らなかった。
vscode-js-debug の `launch` で止まっている間に本体の `:qa!` を実行しても、何も残らなかった。

#### inputs による値の入力

`inputs`（FR-298）と、答えを分ける `split`（FR-307）の処理は、`cmd/vi-imitation-ext-dap` の `inputs.go` にある（#417）。
扱いは、VS Code の文書「Variables reference」（https://code.visualstudio.com/docs/reference/variables-reference）の「Input variables」と「Details of variable substitution」に合わせた（2026-11-25 に確認）。

問いの文は、`description`（無ければ `id`）の末尾に `:` と空白を足したものである。
`description` の改行は空白にする。
`choice/ask` の題には、末尾の空白を付けない。

空の答えは、空の文字列のまま使う。
文書は `default` を「default value that will be used if the user doesn't enter something else」と説明する。
`input/ask` では `default` を初めの中身にしているので、利用者が消して確定した空は、空として扱う。

`debug.runLast`、`debug.restart`、再生中（`sync`）の開始は、前回の答えを当て終えた構成（`runSpec`）を使うので聞かない（基本設計 6.4「構成の出どころと値の当て方」）。

外部のコマンド（`resolveCommand`）が返した値の中の `${input:…}` は、展開し直さず、聞かずに文字のまま送る（基本設計 6.7「設定の文字列の変数の展開」）。

##### `inputs` の置き場

`inputs` は、`.vscode/launch.json` と、設定（基本設計 6.4「設定の形」）と、構成のファイルに書ける。
`.vscode/launch.json` の構成は、その `launch.json` の `inputs` を先に検索し、無ければ設定の `inputs` を検索する。
構成のファイルの構成も、そのファイルの `inputs`、設定の `inputs` の順に検索する。
設定の構成と 1 組の設定の構成は、設定の `inputs` だけを検索する。
ほかのワークスペースの `launch.json` を参照しないためである。

同じ表の中に同じ `id` が 2 つあれば、後のものを使う。
これは、VS Code の `baseConfigurationResolverService.ts` の `showUserInput` が、`inputInfos.filter(item => item.id === variable).pop()` で後のものを使うのに合わせた。

##### アダプターの起動の方法の `${input:ID}`

アダプターの起動の方法の `${input:ID}` は、設定の `inputs` だけを検索する。
アダプターの起動の方法は、利用者の設定だけが決めるためである（#399）。

構成とアダプターの起動の方法は 1 回の展開で、同じ変数は 1 回だけ評価する。
このため、`.vscode/launch.json` か構成のファイルの構成を選んだときに、アダプターの起動の方法の `${input:ID}` の `ID` が、その `launch.json` か構成のファイルの `inputs` にもあると、どちらの項目で聞くかを決められない。
この場合は、何も聞かずに知らせて始めない（`inputAsker.checkAdapter`）。

##### 形の誤り

表を作れない誤りは、設定なら `initialize` を失敗させ、`.vscode/launch.json` なら読めない `launch.json` として扱う（基本設計 6.4「`.vscode/launch.json` の読み方」）。
`inputs` が配列でない、要素がオブジェクトでない、`id` が空でない文字列でない、のどれかが、これに当たる。

ほかの形の誤りは、その `ID` の `${input:…}` を使ったときに、扱えない変数として何も聞かずに知らせる。
これに当たるのは、次の誤りである。

- `type` が文字列でない、`options` が配列でない、`default` が文字列でない、など
- `pickString` で `options` が無い
- `pickString` の `default` が `options` の値に無い（文書の「It must be one of the option values.」）
- `promptString` の `default` が改行を含む

##### 聞く順

利用者に聞く変数（`${input:ID}` と `${pickProcess}`）は、展開の前に、構成に書いた順に聞いて答えを記録し、展開ではその答えを使う。
構成に無いもの（アダプターの起動の方法にだけ書いたもの）は、その後に聞く。
取り消したら、残りを聞かない。

この順は、VS Code の実装に合わせた。
文書の「Details of variable substitution」は、すべての変数を評価してから置き換えると書くが、評価の順を書いていない（「makes substitution robust against evaluation order」）。
VS Code の実装は、構成を書いた順（`Object.entries` の順）にたどって変数を集め、出てきた順に 1 つずつ聞く。
これは、コミット 0c93ff4ee96b5f522506fb4aa707cef06b3a2c3c の `configurationResolverExpression.ts` と、`baseConfigurationResolverService.ts` の `resolveWithInteraction` を読んで確かめた。

`ext/expand` の評価の順は値のキーの辞書順で、JSON を `map` に読むと書いた順が失われる。
このため、構成を読む前の文字列から、変数の書かれた順を取り出しておく（`writtenVars`）。

##### `pickString`

`default` の選択肢を先頭に置き、選択肢が 9 つまでは `choice/ask` で、10 から上は中央のポップアップの一覧（構成の候補と同じ `pick`）で選ばせる。
`choice/ask` は番号のキーで選ぶ問いで、10 個目から上は数だけを出すためである（基本設計 6.7「診断のポップアップ」）。

選択肢の文は、`label` と `value` が違えば `label: value` にする（文書の「The dropdown will display label: value.」）。
同じか、`label` が無ければ、`value` にする。

##### 取り消し

次のどれかのときは、「デバッグの開始を取り消した」にして始めない。

- `input/ask`（FR-275）と `choice/ask` の取り消し
- 一覧を閉じたこと
- 聞いている間の `debug.terminate`（準備の `ctx` を取り消す）

##### 値の型

答えは文字列のまま送り、数に直さない。
オーナーの使い方で数の要る項目は、次のとおり、文字列のままで受け付けられた（PR #418）。

- debugpy 1.8.22 は、`port` を `int` として読むときに、文字列を `int()` で数に直す（`debugpy/common/json.py` の `_converter` と `of_type`）
- `connectFrom` で直に繋ぐ debugpy の `connect.port` は、拡張機能が数として読める文字列を受ける（実物で、`"5689"` で繋がった）
- vscode-js-debug 1.117.0 の `attach` の `"port": "${input:nodePort}"`（文字列の `"9229"`）は、`node --inspect` のプロセスに繋がって止まった

##### 答えを空白で分けて複数の引数にする書き方

利用者の設定の `inputs` の項目には、VS Code に無い真偽の項目 `split` を書ける（FR-307）。
`split` が真の項目の答えは、空白で分けて、配列の複数の要素にする。

オーナーの nvim は、引数を `vim.split(vim.fn.input("Args: "), " ", { trimempty = true })` で聞き、答えを空白で分けた列を `args` にしている。
VS Code の `launch.json` に、1 つの答えを複数の要素に分ける書き方は無い。
文書は「Variable substitution replaces a variable with its string value. It doesn't add quotes or split the result on spaces.」と書いている。

`args` を 1 つの文字列にして、アダプターに分けさせる形は使えない。
debugpy 1.8.22 は、`args` が 1 つの文字列ならシェルで分けるが、`console` が `internalConsole` のときは「Shell expansion in "args" is not available for "console":"internalConsole"」で断る（`adapter/clients.py` の `launch_request`、2026-11-25 に手元のソースで確認）。
拡張機能は、`console` を `internalConsole` にして送る（FR-288）。

`split` の扱いは、次のとおりである。

- `split` が真の項目を指す `${input:ID}` が、配列の要素の全体なら、展開の後に、その要素を複数の要素に置き換える
- 分けるのは、ASCII の空白（U+0020）とその連続である。全角の空白（U+3000）とタブでは分けない。オーナーの nvim の `vim.split(…, " ")` も、ASCII の空白でしか分けない
- 空の答えと空白だけの答えは、要素を作らない（nvim の `trimempty` と同じ）
- 引用符とエスケープは解かない（`"a b"` は `"a` と `b"` になる）
- 配列の要素でない所と、ほかの文字と混ざった所（`"--x=${input:args}"`）は、答えを 1 つの文字列のまま入れる
- `pytest -k` の式のように空白を含みうる答えは、`split` を付けずに `"-k", "${input:pytestK}"` と 2 つの要素に書く。空の答えは `-k ""` になる

`.vscode/launch.json` の `inputs` の `split` は、扱えない項目にする。
その項目の `${input:…}` を使う構成を選んだら、何も聞かずに知らせて始めない（`errSplitInLaunchJSON`）。
他人と共有する `launch.json` に、VS Code のスキーマに合わない項目を持ち込まないためである（PR #418）。

VS Code の `inputs` の JSON スキーマは、`promptString`、`pickString`、`command` のどれにも `additionalProperties: false` を付けている。
これは、コミット 0c93ff4ee96b5f522506fb4aa707cef06b3a2c3c の `src/vs/workbench/services/configurationResolver/common/configurationResolverSchema.ts` で確かめた（2026-11-25）。
このため、`split` を書いた `launch.json` を VS Code で開くと、スキーマの警告が出る見込みである（画面では未確認）。
実行では、答えを 1 つの引数にする見込みである。
`showUserInput` が、`type`、`description`、`default`、`password`、`options` だけを読むためである（ソースを読んだ推測で、実行は未確認）。

##### inputs の確かめ

2026-11-25 に、`make dist` の本体を tmux の独自のサーバーで起動し、debugpy 1.8.22 と pytest 9.2.0 で、同梱の設定の例と同じ構成を次のとおり確かめた。

| 構成 | 答え | 結果 |
|---|---|---|
| 今のファイルを実行（引数を聞く） | `foo  bar baz` | `sys.argv[1:]` が `['foo', 'bar', 'baz']` になり、ブレークポイントで停止 |
| pytest の `-k` を聞く | `beta and not alpha` | 1 つのテストだけを選び、そのテストのブレークポイントで停止 |
| pytest の `-k` を聞く | 空 | 2 つのテストを選び、最初のテストのブレークポイントで停止 |
| モジュールを実行 | `pkg.worker` と `a b` | 相対の import を持つモジュールが `-m` で動き、引数が `['a', 'b']` |
| debugpy へ attach（ポートを聞く） | `5689`（既定の `5678` を消して入力）と `remoteRoot` | `python -m debugpy --listen 127.0.0.1:5689` で動くプロセスへ、文字列のポートで直に繋いで停止 |

今のファイルを実行する構成の後の `debug.runLast` は、聞かずに同じ引数で始めた。
pytest の `-k ""` は、どのテストも選ぶ。
debugpy への attach では、`debug.terminate` の後もプロセスは動き続けた。

問いを `<Esc>` と `<C-c>` で取り消すと、「デバッグの開始を取り消した」が出て、アダプターは起動しなかった。
問いを出している間に打った `<leader>dt` は、問いの入力の文字になり、デバッグの操作にはならなかった。
問いの入力では、キーマップを使わないためである（基本設計 1.4「1 行の入力を聞くリクエスト」）。
聞いている間の `debug.terminate` で始めないことは、本体の役のテストで確かめた。
画面では、問いの間に操作を呼ぶ手段が無い。

##### 続く問いの間のキー

2 つの問いが続く構成では、1 つ目の答えと 2 つ目の問いの間に、拡張機能と本体の間の往復がある。
答えた時点で本体に届いていたキーは、本体が 0.3 秒の間取っておき、その間に次の問いが届けば、その問いの入力にする（FR-308、#420、基本設計 1.4「1 行の入力を聞くリクエスト」の「続く問いの間のキー」）。
取っておかないと、2 行を 1 回で貼り付けたときの 2 行目が、ノーマルモードのキーとして処理され、バッファを書き換える。

問いをまとめて先に送って、本体の問いの列に並べる形は採らない。
`ext/server` のメソッドでは送る順を保てず、一覧（`pane/open`）の問いとも混ぜられないためである。

#### デバッグのペインとセッションの後始末

スコープ、スレッド、ブレークポイント、出力の区画と、`debug.toggleUI`、設定の `ui`（FR-108、FR-277、FR-278）の処理は、`cmd/vi-imitation-ext-dap` の `pane.go` と `paneviews.go` にある（#421）。
デバッグ対象の出力は、セッションごとの複製（`server.TextLog`）にだけ足す。

拡張機能の `minAPIVersion` は 0.25.0 である（FR-306）。
使うメッセージのうち、`input/ask` は 0.21.0、切り替えの部品は 0.23.0、`console/complete` は 0.24.0、`register/set` は 0.25.0 で拡張機能 API に入った。

テストから出力を読むときは、拡張機能を本体の役のテストで動かし、出力の複製に足したテキストを受け取る関数（`debugger.outputTap`）で読む。
拡張機能を別のプロセスで動かすテストは、アダプターの pid を `/proc` から探す。

##### 処理の置き場

デバッグのペインの処理は、1 つの goroutine（`pane.run`）が、積んだ操作を順に行う。
本体の部品の知らせと、デバッグの goroutine の状態の変化は、操作を積むか、区画に作り直しの印を付けるだけで待たない。
状態の変化は、止まった、`continued`、続行とステップ実行と一時停止の送信、`restart` の送信、セッションの増減、選び直し、ブレークポイントの変化である。

作り直しの印の付いた区画は、積んだ操作をすべて行った後にまとめて作り直す。
続けてステップ実行したときは、最後の状態だけを作る。

`scopes`、`variables`、`stackTrace`、`threads` の応答は、この goroutine で待つ。
ステップ実行のリクエストの送信と、`ext/server` のメッセージの処理は待たせない。

##### 止まったときの順

止まったときの作り直しの印は、止まった位置を出し終えた後（`showStopped` と `stoppedWithoutSource`）に付ける。
止まった位置を出す処理は、`stackTrace`（`levels` 1）の送信、実行位置の印、カーソルの移動（`editor/open` か再生の応答）である。

アダプターはリクエストを順に処理する。
`stopped` イベントを受けたとき（`markStopped`）に印を付けると、ペインの読み込み（`threads`、区画の `stackTrace`、`scopes`、`variables`）が、止まった位置の `stackTrace` より先にアダプターへ届く。
その結果、カーソルの移動が遅れる（2026-11-25 に、アダプターへ送ったリクエストの順と時刻を記録して確認）。

動いている間は、区画の作り直しでリクエストを送らない。
読む前と読んだ後に世代を確かめ、進んでいたら残りを読まずに打ち切る。
止まってから止まった位置を出し終えるまで（セッションの `stopState.stopGen`）は、ほかの変化の印が付いても、スレッド、スコープ、ウォッチ式の区画を読まない。

##### 開始と動いている間のスレッド

開始が成り立った（`launch` か `attach` の応答を受けた）ときに、スレッド、スコープ、ウォッチ式の区画に作り直しの印を付ける。
止まらずに動き続けるセッションでも、繋がったことと、スレッドが分かる。
ブレークポイントを置かずに始めたときと、動いているサーバーへ `attach` したときが、これに当たる。
子のセッションも同じである。

スレッドの一覧は、まだ読んでいなければその 1 回だけ `threads` で読む。
その後は止まるまで、`thread` イベント（`started` と `exited`）で足し引きする。
名前はイベントに無いので、次に止まって読み直すまで `スレッド <ID>` と出す。
nvim-dap（コミット cfa2d58f4537aca6ca83e2de1a0d9f1491121264）の `lua/dap/session.lua` の `event_thread` も、`exited` で表から外し、表に無いスレッドは名前を `Unknown` にして足す。

##### 作り直す区画

スレッド、スコープ、ウォッチ式、ブレークポイント、例外の区画は、ペインを開いていて、選んでいるときだけ作り直す（#424、基本設計 6.4「ウォッチ式、REPL、例外」の「評価と読み込みの対象にする区画」）。
見えていない区画は印だけを残し、`view/childSelect` で選ばれたときに作る。
出力の区画は、選んでいないときも、出すセッションが替われば出力の複製を付け替える（`pane.syncConsole`）。
ペインを閉じている間は、どの区画も作らない。
ペインを開くときに作る区画は、基本設計 6.4「表示の更新と、表示を閉じた後の中身」にある。
作っている間に世代が進んだら、作ったものを送らずに作り直す。

##### 動いている間の区画

スコープ、スレッド、ウォッチ式の区画は、動いている間は前の中身を残し、先頭に `動いている（止まったら読み直す）` の項目を足す。
セッションが 2 つ以上あるとき、スレッドの区画はこの項目を足さず、セッションの項目に「（動いている）」を添える。
前の停止の中身が無ければ、スコープの区画は「実行中」とだけ出し、ウォッチ式の区画は式に「（止まったら評価する）」を添える。
止まったら同じ項目の ID で作り直すので、本体はカーソルの項目と木の開閉を保つ。
カーソルは、`view/update` の、前にカーソルのあった項目を追う規則で保たれる。

フレームの項目の ID は、スタックの中の位置で作る。
フレームの ID は、アダプターが止まるたびに振り直すので使わない。
nvim-dap-view も、続けたときにスコープの区画を描き直さない（`lua/dap-view/listeners.lua`）。

##### 終わりかけのセッション

デバッグ対象が終わると分かったセッションには、後始末（`sessionEnded`）が済むまで、終わりかけの印（`ending`）を付ける（#668）。
印が無いと、後始末を待つ間も、区画に「動いている」と前の停止の中身が残る。
待つのは、`terminate` と `disconnect` の応答と、早めても終わらないアダプターの終わり（`timeouts.hurry`）である。

印を付けるのは、次のときである。

- `exited` か `terminated` のイベントを受けたとき
- `stop` を始めたとき（`debug.terminate`、`debug.restart` の終え直し、親のセッションの終わり、拡張機能の終わり）

印を外すのは、`exited` の後に、`restart` で動き直したとき（2 回目の `initialized` か `stopped` を受けたとき）である。
`terminated` を受けた後と `stop` の途中では外さず、後始末でセッションごと取り除く。

印を付けたときに、スレッド、スコープ、ウォッチ式の区画に作り直しの印を付ける。
区画を作るときに取る状態の複製（`snapshot`）は、終わりかけのセッションを含めない。
すべてが終わりかけなら「デバッグは終わった」、子だけが終わりかけなら残ったセッションの中身になる。
動き出した直後の待ち（`runningHold`）も、終わりかけのセッションを数えない。

終わりかけのセッションが今のセッションなら、終わりかけでないセッションから、上の「今のセッションの選び直し」と同じ規則で選び直し、`onSelect` で知らせる。
出力と例外の区画も作り直す。
区画に出すセッションと、操作の送り先のセッションを分けないためである（下の「フレームの選択」）。
終わりかけでないセッションが無ければ替えない。
続行とステップ実行の送り先を、止まっているセッションへ替えるとき（`targetLocked`）も、終わりかけのセッションは選ばない。

REPL と補完は、同じ状態の複製を使うので、終わりかけのセッションへ `evaluate` と `completions` を送らない。
終わりかけのセッションしか無ければ、REPL は「デバッグしていない」と出す。

すべてが終わりかけの間の `debug.continue` は、下の「後始末の間のデバッグの開始」に従う。
ステップ実行と一時停止などは、終わりかけのセッションへ送る。

##### 後始末の待ちの短縮

`disconnect` の応答を受けた後は、利用者が何も操作しなくても、アダプターの終わりを `timeouts.stop`（5 秒）まで待たずに早める（FR-284、#677）。
応答を受けた `session.disconnect` が、`session.hurry` を呼ぶ。
応答の前に接続が終わった場合も同じである。
`launch` のセッションの終わり（`terminated` の後）、`debug.terminate`、`debug.restart` の終え直し（`restartPending` の `stop`）のどれでも早める。
応答が来ないときの期限は、`timeouts.stop` のままである。
応答を待つ間は、接続を閉じない。
アダプターがデバッグ対象の終了か切り離しを済ませる前に閉じないためである。

早めるのは、`disconnect` の応答を待った後（または接続が終わった後）の、アダプターの終わりの待ちである（`session.hurryEnd`）。
`terminate` と `disconnect` の手順は省かない。
`debug.terminate` の直後に次の操作を打っても、デバッグ対象を終わらせる手順を行う。

早めるときは、アダプターへの接続を閉じる。
標準入出力のアダプターには、標準入力の終わりが届く。
アダプターが `timeouts.hurry`（1 秒）までに自分で終わらなければ、拡張機能が起動したアダプターを強制終了する（`killWithin`）。
このとき、見張りへ SIGUSR1 を送り、アダプターだけを止めさせる（`stopAdapterOnly`）。

拡張機能が起動していないアダプターは止めず、接続を閉じるだけである。
`server` で繋いだアダプターと、`connectFrom` で直に繋いだ debugpy が、これに当たる。
拡張機能からデバッグ対象のプロセスへ直に送るものは無い。
`attach` で切り離した対象は、アダプターの子孫でないので動き続ける。

応答の後に接続を閉じてよいのは、次のアダプターが、`disconnect` への応答の前にデバッグ対象の終了か切り離しを済ませているためである（PR #701 でソースを読んで確認）。

- debugpy 1.8.22 は、`adapter/clients.py` の `disconnect_request` が `session.finalize` の後に応答する
- dlv 1.27.2 は、`service/dap/server.go` の `onDisconnectRequest` が `stopDebugSession` の後に応答する

vscode-js-debug の `serverPort` のアダプターは、応答の後に待たずに止める。
止めるのはアダプターだけで、見張りへ同じ SIGUSR1 を送る（`session.stopServerPortAdapter`）。
起動したコマンドがアダプターを子として起動するもの（`exec` しないシェルのスクリプトなど）でも、見張りはアダプターを止める。
見張りは、`${port}` に入れたポートを引数で受け取り、そのポートのソケットを持つ子孫をアダプターとして扱う（`guard_linux.go` の `portHolders`）。
コマンドだけを止めると、アダプターは次の接続を待ち続け、デバッグ対象が残した子孫と見分けられないためである。
nvim-dap（コミット cfa2d58f）も、`terminated` で `disconnect` を送らずに接続を閉じ、`disconnect` の応答（か 3 秒の期限）の後にも閉じる。

ポートのソケットでアダプターを見分ける処理は、次の場合に次のとおり動く。

- デバッグ対象が残したプロセスが、アダプターの待ち受けのソケットを引き継いでいると、見張りはそのプロセスもアダプターと一緒に止める
- 子として起動されたアダプターが SIGTERM で終わらないと、見張りは 0.5 秒の猶予（`guardGrace`）の後に SIGKILL で止める（`waitHolders`）。終わりの知らせは、その分だけ遅れる
- 子として起動されたアダプターのソケットを `/proc` で読めないと、見張りは起動したコマンドだけを止める。アダプターは、デバッグ対象が残したプロセスと同じく、`disconnect` の応答から `timeouts.stop` の後に止まる。終わりの知らせは、接続の終わりを待つ上限（`eofGrace`、1 秒）まで遅れる

終わりの知らせ（「デバッグを終了した」）には、対象が自分で終わったときだけ終了コードを添える。
`debug.terminate` や `debug.restart` の終え直しのように `stop` で終わらせたときは、添えない（`session.exitCodeText`）。
debugpy が、止めた対象の終了コードを 247 のような数で送るためである。

##### デバッグ対象が残した子孫

デバッグ対象が終わる前に起動して残したプロセス（アダプターの子孫）は、アダプターを早めて終わらせても、すぐには止めない（PR #701）。
止めるのは、`disconnect` の応答から `timeouts.stop` の後である。
応答の後に待たずに止める `serverPort` のアダプターでも、子孫を止める時点は同じである。
`disconnect` を送る前に接続だけが切れた `serverPort` のアダプターでは、アダプターの終わりから `timeouts.stop` の後に止める。

`disconnect` に応答が来なかったときは、子孫をアダプターと一緒に止める（`session.killWithin`）。
デバッグ対象が終わったかが分からないためである。

見張りは、アダプターが自分で終わるか、SIGUSR1 を受けてアダプターだけを止めたら、拡張機能が渡したファイル記述子 3（`guardNotifyArg`）を閉じて、アダプターの終わりを知らせる。
残った子孫は、見張りが SIGTERM を受けるか、子孫が自分で終わるまで残す。
拡張機能は、このファイル記述子が閉じたらアダプターが終わったと見て後始末（`sessionEnded`）を進め、次のデバッグを始められるようにする。
`disconnect` の応答から `timeouts.stop` の後に、見張りへ SIGTERM を送り、残った子孫を止めさせる（`debugger.lingerAdapter`）。

次のときは、その時点で子孫を止めさせる（`stopLingeringLocked`）。
次のデバッグと、ポートやファイルを取り合わないためである。

- 利用者が次のデバッグを始めたとき（開始と続行）。構成を選ぶ前に止める
- 始め直したとき（`debug.restart`）
- 拡張機能が終わるとき

アダプターに `restart` を送って始め直すときは、アダプターが終わらず、最上位のセッションを次の実行にも使う。
このときに止めさせるのは、前の実行の、子のセッションのために別に起動したアダプターの子孫だけである。
終わっているアダプターの子孫は始め直した時点で、動いているアダプターの子孫はそのアダプターが終わった時点で止めさせる。
最上位のセッションのアダプターの子孫は、前の実行のものも、始め直した時点では止まらない。
これは、要件（FR-284 の「始め直したときは、その時点で止める」）と違う動作で、直す予定である（#1216「`restart` で始め直しても、前の実行が残したプロセスが止まらない」）。
デバッグを終えたら、次の実行が残したものと一緒に、ほかの場合と同じ時点で止める。

拡張機能が SIGKILL で終わったときは、見張りが `Pdeathsig` の SIGTERM を受けて止める。
見張りだけが SIGKILL などで強制終了されたときは、残していた子孫は止まらず、自分で終わるまで残る。
子孫の pid は、見張りにしか分からないためである。
`debug.terminate` では、debugpy の launcher がデバッグ対象のプロセスグループへ SIGKILL を送るので、同じプロセスグループの子はすぐ止まる。

##### アダプターが終わった後の接続

アダプターが終わったと分かっても、接続はすぐに閉じず、届いているメッセージを読み終えて（EOF に着いて）から閉じる（`dapConn.closeAfterEOF`、#781）。
すぐに閉じると、アダプターが終わる直前に書いた出力、`exited`、`terminated`、`disconnect` の応答を、読む前に失う。
`terminated` を失うと、正常な終わりを異常終了と知らせる。

見張りはアダプターと同じ標準入出力を持ち、子孫が残る間は終わらない。
このため、アダプターの終わりを知らせる前に、自分の標準入出力を `/dev/null` へ付け替えて手放す（`releaseStdio`）。
アダプターの子孫が書き込み口を引き継いで開いたままにしていると、それでも EOF に着かないので、`eofGrace`（1 秒）で打ち切る。

##### 後始末の間のデバッグの開始

すべてのセッションが終わりかけの間に `debug.continue`（`<leader>dc`）を受けたら、後始末を早め、最後のセッションの `sessionEnded` の後に、次のデバッグを 1 回の操作で始める（FR-440、#677）。
早めるのは、子のセッションを含むすべてのセッションである。
`disconnect` の応答の前でも、応答の後の待ちを早める印を付ける。
動いているか止まっているセッションが 1 つでも残っていれば、その続行にする（`targetLocked`）。
デバッグしていなければ、すぐ始める。

後始末を早めないと、debugpy のアダプターは期限まで終わらない。
2026-12-17 に、debugpy 1.8.22 のアダプターのログ（`DEBUGPY_LOG_DIR`）で次のとおり確かめた。

- アダプターは、`disconnect` に応答した後、client との message stream を閉じる（ログの「Closing Client[1] message stream」）
- 読み取りのループは、標準入力の読み取り（`readline`）で止まったまま残り、次のメッセージか標準入力の終わりが届くまで終わらない
- 終わりかけのセッションへ `continue` を送ると、`readline` が戻り、閉じたストリームを見て読み取りのループを抜け（「Exiting message loop for channel Client[1]: readline of closed file」）、「All debug sessions have ended; exiting.」で終わる。`continue` には応答しない
- 標準入力を閉じると、「No more messages」で同じく終わる

拡張機能は、標準入力を閉じる形を使う。
応答の無いリクエストを送るより、意図が明らかなためである。

次のデバッグを始める順は、次のとおりである。

1. 待つ前に、デバッグしていないときと同じく構成を選んで値を決める（`prepare`）。一覧、`input/ask`、`resolveCommand` は待つ間に出る。後始末は、`debug.continue` を受けた時点から早めるので、一覧を選ぶ間も進む
2. 決め終えた時点で後始末が終わっていれば、すぐ始める
3. まだなら、決めた構成を `afterEnd` に置き、最後のセッションの `sessionEnded` で `startLocked` で始める

構成を選ぶ前に待つと、待ちの後に一覧が出て、利用者が選ぶ間は、もう待つものが無いのに待たされる。

待つ間の進み具合（FR-178、識別子 `dap.afterEnd`、表題 `前のデバッグの後始末を待っています`）は、待ちが長いときだけ出す。
`afterEnd` に置いてから `afterEndProgressDelay`（0.5 秒）が過ぎてもまだ待っているときに出し、出したときだけ、始めるときに終わりを送る。
早めた debugpy の待ちは 1 秒に満たず、すぐに出すと一瞬で消えるためである。
標準入力の終わりで終わらないアダプターは、`timeouts.hurry` まで待つので、進み具合が出る。

次のデバッグが続くときは、`ui.autoClose` が真でもペインを閉じない（`debug.restart` で始め直すときと同じ）。
構成の一覧や問いに答えている間に後始末が終わったときも、この準備（`prepJob.afterCleanup`）が残っている間は閉じない。
一覧をやめたか、始められなかったときは、後始末が終わっていれば、`ui.autoClose` の規則（FR-277）で閉じる（`prepareAndStart`）。

`debug.continue` の応答は、準備を別の goroutine に渡してすぐ返す（デバッグしていないときの `start` と同じ）。
アダプターの終わりを待つのはセッションの goroutine（`disconnect` と `run` の待ち）で、始めるのも同じ goroutine が呼ぶ `sessionEnded` である。
このため、`ext/server` のメッセージを処理する goroutine では待たない。

もう一度 `debug.continue` を受けたときの扱いは、時点で分かれる。

- 構成を選んでいる間は、「デバッグを始める準備の途中」と断る
- 後始末を待っている間は、重ねて始めずに「前のデバッグの後始末を待っている」と知らせ、成功で応答する

待つのをやめる操作は、`debug.terminate` である。

- 後始末を待つ間の `debug.terminate` は、次のデバッグを始めずに、（出していれば）進み具合を失敗で終えて「次のデバッグの開始をやめた」と知らせる。早め始めた後始末は、そのまま早めて終える
- 前のデバッグが既に終わらせている途中（`stopping`）なら、重ねて終わらせない。`terminated` を受けずに `exited` だけで終わりかけのセッションなら、終わらせる
- 構成を選んでいる間の `debug.terminate` は、準備を取り消す（FR-282）。前のセッションが終わらせている途中でなければ、前のセッションも終わらせる。`exited` だけを受けて `terminated` の来ないアダプターが、これに当たる
- `<C-c>` は、再生中でなければ拡張機能へ届かない。応答を返した後の操作を、本体が拡張機能へ知らせるメッセージが無いためである

後始末が `timeouts.hurry` か期限（`timeouts.stop`）で強制終了になったときも、`sessionEnded` は呼ばれるので、その後に始める。
異常の終わりでも始める。

`debug.restart` で始め直している途中（`restartPending`）の `debug.continue` は断る。
待つ間に `debug.restart` を受けたら、始め直しを採り、待っていた次のデバッグは始めない。
終わりかけのセッションが動き直した（`clearEnding`）ら、次のデバッグを始めずに知らせる。

再生中（FR-19）は、一覧も問いも出さず、前回の構成で始める（再生中の `start` と同じ）。
応答は、始めたデバッグ対象が最初に止まるか終わるまで遅らせる。
`afterEnd` の waiter を、始めるときに `stopWaiter` に置く形で、`debug.restart` の再生中と同じである。
本体が待つのをやめた（再生中の `<C-c>` か期限切れの `$/cancel`）ら、次のデバッグを始めない。

nvim-dap（コミット cfa2d58f4537aca6ca83e2de1a0d9f1491121264）は、`terminated` イベントでセッションを閉じて（`Session:close`）一覧から外す。
その後の `continue` は、アダプターの終わりを待たずに次のセッションを始める（`lua/dap.lua` の `M.continue`）。
`exited` だけを受けて `terminated` の前なら、セッションが残っていて止まっていないので、「Session active, but not stopped at breakpoint>」の選択肢（終わらせる、一時停止、始め直す、別のセッションを足すなど）を出す。
これはソースを読んだもので、動かしてはいない。
この拡張機能は、後始末を早めたうえで、アダプターの終わりを見届けてから始める。
後始末の間に、2 つ目のアダプターを起動しないためである。

##### 開閉

`debug.toggleUI` は、受け付けたことだけを応答し、`pane/open` はペインの goroutine で送る。
`focus` は付けず、nvim-dap-view の `open` と同じく、カーソルを元の窓に残す。
拡張機能が閉じたとき（`view/close`）は、本体が `view/closed` を送らないので、出力の複製の結びつきを自分で外す。
開き直したときに選ぶ区画は、閉じたときに選んでいた区画である。

`ui.autoOpen` は、`startLocked`（`launch` か `attach` を送る前）で開く。
`ui.autoClose` は、すべてのセッションが終わったときに閉じる。
`debug.restart` で始め直すときは閉じない。

##### 設定の `ui` の誤り

設定の `ui` に次の誤りがあると、`initialize` を失敗させる。

- 定義していない項目
- 定義していない区画
- 重なった区画
- 並びに無い `defaultSection`

`defaultSection` を省いて、並びから `watches` を外したときは、並びの最初の区画にする。

##### スレッドの区画

セッションの項目（2 つ以上のとき）は、名前に「止まっている」か「動いている」を添え、今のセッションに色を付ける。

スレッドは `threads` で読む。
止まった理由のあるスレッド（`stopped` イベントの `threadId`、セッションの `stopState.stoppedThread`）には「止まっている」を添える。
選んでいるスレッド（続行とステップ実行の送り先）がそれと違えば、「送り先」を添える。
「止まっている」を添えるスレッドは、nvim-dap-view の `stopped_thread_id` に当たる。
この 2 つと、選んでいるフレームのスレッドを開いて出す。
ほかのスレッドは、開いたときに読む。

フレームは、`stackTrace`（`levels` は 200）で読み、`関数の名前  ファイルの名前:行  ディレクトリ` で出す。
狭いペインでも行番号が見えるよう、ディレクトリを最後に置く。
ディレクトリは拡張機能の作業ディレクトリからの相対で、ホームの下は `~/` にする。

選んでいるフレームは `search` の色にし、`subtle` でも隠さない。
一時停止で `runtime.gopark` に止まった dlv などでは、選んでいるフレームが `subtle` になるためである。

絞り込みは、表示の文字列が含むかで決める。
nvim-dap-view の `label:match` のような Lua のパターンは使わない。
絞り込みがあれば、木の先頭に絞り込みの文字列の項目を置く。

終わったセッションのスレッドとフレームは捨てる。

##### セッションとスレッドの選択

スレッドの区画の `s`（`dap.threads.select`）は、カーソルの項目のセッションを今のセッションにする（FR-303）。
スレッドの項目ならそのスレッドを、フレームの項目ならそのスレッドとフレームを選ぶ。
スレッドを選んだときは、その先頭のフレームも選ぶ。

開閉（`<CR>`）は中を見るだけで、選ばない。
開いたことを選んだことにすると、ほかの goroutine のスタックを見ただけで、ステップ実行の送り先が替わるためである。

nvim-dap-view のスレッドの区画には、送り先を選ぶキーが無い（`lua/dap-view/config.lua` の `keymaps.threads`）。
セッションの区画の `switch_session` は `<CR>` なので、この拡張機能では `s`（select）にした。

##### スレッドの選択と停止の重なり

セッションが止まると、止まったスレッドを、そのセッションの選んでいるスレッドにする（`markStopped`、FR-512、#1038）。
セッションがすでに止まっていて、別の `stopped` イベントが届いたときも同じである。
nvim-dap（コミット 9e848e09a697ee95302a3ef2dd43fd6eb709e570）の `lua/dap/session.lua` の `Session:event_stopped` は、別のスレッドが止まっていれば、先に止まったスレッドを保つ。
既定の設定（`auto_continue_if_many_stopped` が true）では、後から止まったスレッドへ `continue` も送る。
`reason` が `pause` で `allThreadsStopped` が無い停止では、`continue` を送らずに、先に止まったスレッドを保つ。
この拡張機能は、どの停止でも同じ規則で選び、選択が替わったことを知らせる。

`s` で選んだスレッドは、セッションごとに、ID と、選んだときの名前で記録する（`session.stopState.picked`）。
今のセッションが止まり、止まったスレッドがこの記録と違えば、停止の知らせの後ろに「。送り先: <前の名前>→<後の名前>」と添え、記録を消す（`session.noticeSwitchedStop`）。
別の知らせにすると、メッセージの行に後の 1 つしか残らないためである。
位置の後ろに置くのは、メッセージの行が画面の幅で切れても、止まった位置を読めるようにするためである。
例外で止まったときは、すぐ後の例外の知らせが停止の知らせを上書きするので、例外の知らせの後ろにも添える。

記録は、知らせるまで残す。
次の停止では添えないので、今のセッションとして次に出す停止の知らせで判定する。

- 停止の知らせを出す前に、続行かステップ実行を送った停止。知らせも出さない
- 今のセッションでないセッションの停止。送り先は、今のセッションのスレッドのままである
- `threadId` の無い `stopped` イベントで、`threads` も失敗した停止。替わった先が分からない
- 再生中（`sync`）の操作を失敗させる停止。すぐ後に出す再生の失敗の知らせを、上書きしないためである

次の表は、スレッド main と worker を持つセッションが、main で止まった後の例である。

| 操作と出来事 | 知らせに添えるか |
|---|---|
| `<leader>dn`、止まる前に worker で `s`、main で停止 | 添える |
| worker で `s`、別の `stopped` が main で届く | 添える |
| worker で `s`、`<leader>dc`、main がブレークポイントで停止 | 添える |
| worker で `s`、`<leader>dn`、worker で停止、`<leader>dn`、main で停止 | 2 回目の停止で添える |
| `s` を打たずに `<leader>dc`、worker がブレークポイントで停止 | 添えない |
| worker のフレームで `<CR>`、`<leader>dn`、main で停止 | 添えない。`<CR>` は送り先を替えない |
| worker で `s`、`<leader>dn`、worker で停止 | 添えない |
| worker で `s`、`<leader>dn`、main で停止した直後に、知らせの前にもう一度 `<leader>dn`、main で停止 | 2 回目の停止で添える。1 回目の知らせは出ない |
| worker で `s`、別のセッションが停止 | 添えない。worker を選んだセッションの選択は替わらない |
| worker で `s`、別の止まっているセッションを `s` で選び、元のセッションが main で停止 | 添えない。元のセッションを `s` で選んだ後の、main での停止で添える |
| worker で `s`、main で停止して知らせを添えた後、`<leader>dn`、main で停止 | 2 回目の停止では添えない |

後の名前は、実行位置の印を付け、カーソルを移した後に、`threads` を送って読む。
dlv 1.27.2 の `onThreadsRequest` が返すスレッドの名前は、そのとき実行していた関数の名前を含むので、前の停止で読んだ名前は使わない。
この `threads` は、今のセッションが、記録したスレッドと違うスレッドで止まったときだけ送る。

名前の応答を待つ間は、次のものが遅れる。

- その停止の知らせと、例外で止まったときの例外の知らせと REPL の例外の中身
- 待つ間に同じセッションに届いたイベントの処理。続行かステップ実行を打つと、次の停止の実行位置の印、カーソルの移動、知らせも遅れる

イベントが遅れるのは、セッションのイベントを届いた順に処理する goroutine（`session.handleEvents`）の中で、応答を待つためである。
待つ時間は、`threads` の応答が届くまでで、上限は `timeouts.name`（1 秒）である。

上限までに応答が無いか、応答にそのスレッドが無いか、名前が空なら、名前の代わりに ID を出す。
名前の改行と制御文字は、空白にする（`noticeThreadName`）。

`stopped` イベントに `threadId` が無いときは、`threads` の最初のスレッドを止まったスレッドとして、同じ判定をする。
`restart` を送ると、記録を消す。

止まった位置を出し終える前に、利用者が同じセッションのスレッドかフレームを選び直すと、位置を読む `stackTrace` の応答は捨てる（基本設計 6.4「遅れた応答」）。
拡張機能は `stackTrace` を送り直し、停止の知らせと実行位置の印を出す。
別のセッションを選んだときは、止まったセッションの世代が進まないので、応答をそのまま使って、知らせと印を出す。
どちらでも、選び直したスレッドとフレームは保ち、カーソルは移さない。
カーソルを移すと、利用者が選んだフレームのソースの表示を、止まった位置で置き換えるためである。
一時停止を送って世代が進んだときも `stackTrace` を送り直し、このときはカーソルを移す。

##### フレームの選択

`<CR>` は、`selectFrame` でフレームだけを選び、`editor/open` でそのソースの位置を開く。
フレームを選ぶと、世代が進み、スレッド、スコープ、ウォッチ式の区画に作り直しの印を付ける。
選んでいるスレッド（続行とステップ実行の送り先）は替えない。
nvim-dap（コミット cfa2d58f4537aca6ca83e2de1a0d9f1491121264）の `lua/dap/session.lua` の `_frame_set` も `current_frame` だけを替え、ステップ実行は `stopped_thread_id` に送る。

別のセッションのフレームを選ぶと、そのセッションを今のセッション（続行とステップ実行の送り先）にし、「続行とステップ実行の送り先を、セッション <名前> にした」と知らせる。
送り先のスレッドは、そのセッションの選んでいるスレッドのままにする。
スコープ、ウォッチ式、REPL の区画は今のセッションのフレームで評価するので、区画に出すセッションと送り先のセッションを分けて持たない。
同じセッションの別のスレッドのフレームを選んだときは、送り先のスレッドを替えない。

ソースのファイルが無いフレームは、選ぶだけにし、移れないことを知らせる。
絶対パスでないパスと、無いファイルが、これに当たる（vscode-js-debug の `<node_internals>/…` など）。
プレビューも付けない。

実行位置の印は、止まった位置のままにする。

##### スコープの区画

項目の ID は、スコープの名前と変数の名前を、区切りの文字（U+001F）でつないだものである。
止まり直しても、同じ変数は同じ ID になる。
同じ親の中の同じ名前（Go の内側のブロックの変数）は、2 つ目から `#2` を付ける。

開閉の状態は拡張機能が ID ごとに持ち、すべての項目に `expanded` を付けて送る。
本体が、新しい ID を閉じて出すためである。
開いた変数の子は、止まり直すたびに読み直す。

読んだ `scopes` と `variables` はセッションと世代ごとに持ち、替わったら捨てる（FR-302、FR-305）。
値と型の文字列は、改行を空白にし、500 文字で切る。

##### 大きな列

変数の `indexedVariables` が 100（VS Code の範囲の大きさと同じ）を超えれば、次の子を出す。

- 名前の子（`namedVariables` があれば、`filter` を `named` にして読む）
- `filter` を `indexed` にして `start` と `count` で読んだ、最初の 100 の添字の子
- 残りを読む `more: 残り N 個` の項目

`more` を開くと、その項目を、次の 100 と次の `more` に置き換えて同じ深さに並べる。
開き続けても、字下げが深くならない。
`indexedVariables` が無ければ、`start` と `count` を付けずにすべての子を読む。
`[[` は、`more` の項目を飛ばしてその変数へ移す。

動いている間に変数を開くと、読めないことを知らせ、開いた状態を記録して止まったときに読む。

##### 値の書き換え

`s` は、アダプターが `setExpression` に対応し変数に `evaluateName` があれば `setExpression` を、なければ `setVariable` を送る（FR-289）。
どちらにも対応しなければ、問いを出さずに知らせる（FR-304）。

値は `input/ask` で聞く。
問いの文は `名前 = ` で、初めの中身は今の値である。
今の値は、改行を空白にし、表示のようには切らない。

動いている間（前の木を出している間）は書き換えない。
問いの間は、ペインの処理を止めない。
答えたときに世代が進んでいれば、書き換えない。

書き換えた後は、ほかの変数の値と参照も変わりうる（DAP の仕様の `SetVariableResponse`）ので、読んだ変数を捨てて読み直す。
vscode-js-debug 1.117.0 は、`setExpression` の直後の `variables` で、書き換える前の値を返した。
ステップ実行の後の値は、書き換えた値で計算されていた（2026-11-25 に実物で確認）。
このため、同じ止まった状態の間は、応答の `value` をその変数の値として出す。
nvim-dap-view の `lua/dap-view/scopes/view.lua` も、vscode-js-debug の issue 2320 への回り道として同じことをしている。

##### ブレークポイントの区画

項目は、`ファイルの名前:行` に、次のものをこの順で添える。

- 条件があれば `  if 条件`
- 確かめられていなければ `  （確かめられていない）`
- ディレクトリ（スレッドの区画と同じ形）

`d` でブレークポイントを消すと、そのファイルのブレークポイントを送り直す（`breakpoint.toggle` と同じく、印と `setBreakpoints`）。

##### 出力の区画

出力の区画に出すセッションは、`]s` と `[s` で選んだセッション、今のセッション、最後に始めたセッションの順で決める（FR-291）。
今のセッションが替わったら、`]s` と `[s` の選びを捨てる。

出すセッションが替わったら、そのセッションの出力の複製の `Rebind(view, "console")` を呼ぶ。
最上位のセッションを始めたときに、前のデバッグの複製を外して捨てる。
何も始めていないときは、空の複製を結びつける。

`important` は、メッセージの行にも出す（前後の空白を除く）。

##### 改行の `\r`

`\r\n` を `\n` にし、`\n` の前でない `\r` も `\n` にする。
本体は `\r` を `^M` で出し、行の書き直しはできないので、書き直した行を次の行に並べる。
塊が `\r` で終わったときは、同じ `category` の次の塊の先頭の `\n` を捨てる。

`clientSocket` のアダプターの標準出力と標準エラー出力（dlv がデバッグ対象の出力を書く所）は、色を付けずに同じく扱う。

##### 端末の制御の並び

出力の ESC で始まる並びは、ECMA-48 の形に沿って取り除く。
対象は、CSI、OSC などの制御文字列、文字集合を指す `ESC ( B` のような中間のバイトを持つ並び、2 バイトの並びである。

CSI の途中に形の外のバイト（多バイト文字など）が来たら、そこで打ち切って本文に戻す。
制御文字列は、改行をまたいで待たない。
ESC の後が多バイト文字なら ESC だけを捨て、不正な UTF-8 を作らない。
並びが塊の境目で途切れたら、同じ `category` の次の塊と合わせて取り除く。

色に直さないのは、`view/append` の `highlights` が基本設計 7.1「見た目の設定」の色の名前しか持てず、本体の色の表に端末の 16 色に当たる名前が無いためである。
色に直すには、本体の色の表に名前を足すか、範囲に直に色を付けられる項目が要る。

#### ウォッチ式、REPL、例外

ウォッチ式、例外、REPL の区画と、値のヤンク、例外のフィルター、例外で止まったときの中身の処理は、`cmd/vi-imitation-ext-dap` の `panewatches.go`、`panerepl.go`、`exceptions.go` にある（#424）。

区画の中のキーと見た目は、次のソースを読んで決めた。

- nvim-dap-view（コミット b4486a6e83c45db4712849c09a76ef95b41a2133）の `lua/dap-view/watches/`、`lua/dap-view/exceptions/`、`lua/dap-view/listeners.lua`
- nvim-dap（コミット cfa2d58f4537aca6ca83e2de1a0d9f1491121264）の `lua/dap/repl.lua` と `lua/dap/session.lua`

REPL の式は、打った時点の今のセッションと、その停止（世代）とフレームに対して評価する。
止まっている間に打った式は、前の評価を待つ間に世代が進んでいれば評価しない。
そのとき、止まっていなければ「止まっていない」、止まり直していれば「止まり直したかフレームを選び直した」と書き足す。

例外の区画は、今のセッションが替わったら作り直す。
替わるのは、選び直したとき、止まったセッションへ切り替えたとき、セッションが終わったときである。

スレッド、スコープ、ウォッチ式の区画を作り始めた後に止まり、作り始めるときに取った状態の複製に、止まった位置を出し終える前のセッションがあれば、作るのをやめて、出し終えたときの作り直しの印を待つ。
`refresh` で確かめた後、状態の複製を取る前に止まると、選んでいるフレームの決まる前の中身を送ることになるためである（`TestPaneSubtleSelected` で確認）。

##### ウォッチ式の評価

止まるたびと、フレームを選び直したときに、選んでいるフレームで式を `evaluate`（`context` は `watch`）する。
結果は、変数の参照と同じくセッションと世代ごとに持ち、同じ止まった状態の間は評価し直さない。
式を足したときは、その式だけを評価する。

構造を持つ結果の子は、スコープの区画と同じ部品（`varTree`）で読む。
この部品は、100 個ずつの読み込みと `more` の項目を含む。
結果は、nvim-dap-view の `add_watch_expr` と同じく既定で開く。

動いている間は評価せず、前の木を残して先頭に「動いている」の行を足す。
評価の誤りは、式の行に `式 = 誤りの文` を誤りの色で出す（nvim-dap-view の `WatchError`）。

##### 評価と読み込みの対象にする区画

ウォッチ式の `evaluate` は、ペインが開いていて、ウォッチ式の区画が選ばれているときだけ送る。
見えていない間は作り直しの印だけを付け、区画に切り替えた時点（`view/childSelect`）とペインを開き直した時点で、最新の停止に対して評価する。
スレッドの区画の `threads` と `stackTrace`、スコープの区画の読み込みも、同じく見えているときだけにする。

見えていない間に止まり直したら、最後に止まっている間に作った木を、動いている間の中身に使わない。
動いている間に切り替えても、前の停止の値を出さず、式だけを出す。

nvim-dap-view は、描き直すのは見えている区画だけだが、ウォッチ式の評価（`refresher.lua` の `refresh_all_expressions`）は区画に依らず止まるたびに行う。
この拡張機能が評価も見えているときだけにするのは、ウォッチ式を 10 個置いて別の区画を見ているときに、ステップ実行を遅らせないためである。

##### 止まってから読み始めるまでの待ち

続けて打っているときだけ、止まった位置を出し始めてから 120 ms（`settleDelay`）は、スレッド、スコープ、ウォッチ式の区画を読み始めない。
続けて打っているとは、前の続行かステップ実行を送ってから 350 ms（`burstWindow`）の内に次を送ったことを指す。
その間に次のステップ実行か続行を送れば、その停止の区画は読まない。
止まった位置を出す処理（先頭のフレームの `stackTrace`、実行位置の印、カーソルの移動）は待たせない。
1 回だけ止めたときと間を置いて打つときは待たず、止まった位置を出し終えたらすぐ読み始める。

待ちを置くのは、ステップ実行を 0.1 秒と 0.4 秒の間で打ち続けても、前の停止の区画の読み込みの後ろに次の `next` が並ばないようにするためである。
待ちの長さは、次の計測から決めた（PR #425）。

- 0.1 秒の間で打つと、止まった位置を出してから次の `next` まで約 100 ms なので、それより長い 120 ms にした
- 続行とステップ実行の送信の間は、0.1 秒の間で打つと約 160 ms、0.4 秒の間で打つと約 460 ms である
- 待ちを常に置くと、vscode-js-debug で 0.4 秒の間で打ったときに、待ちの後に始めた読み込みが次の `next` と重なって遅れた
- `burstWindow` を 250 ms にすると、debugpy で 0.1 秒の間の送信の間がときどき 250 ms を超えて遅れたので、350 ms にした

ブレークポイントと例外の区画も、見えているときだけ作り直して送る。
見えていないときにも送ると、止まるたびの実行位置の印でブレークポイントの区画を送ることになり、dlv で元のペインの移動が約 5 ms 遅れた。

vscode-js-debug 1.117.0 では、ウォッチ式の区画を出しているときに、ステップ実行がリクエスト 1 つ分（約 40 ms）遅れることがある。
この遅れは、この拡張機能の制約とする。
起きるのは、2 万の要素の列のような評価に時間のかかる式や、10 個ほどの式をウォッチ式に置いて、読み終えるまで（約 0.4〜0.6 秒）の間に打ったときである。

- vscode-js-debug は、1 つのリクエストに約 40 ms かかり（止まった位置の `stackTrace` も約 42 ms）、送ってあるリクエストの応答を返してから `next` に応える
- ウォッチ式の区画を出して 10 個を読むのに約 0.5 秒かかり、読み込みの途中で打つと、その後ろに並ぶ
- `supportsCancelRequest` を示さないので、送ったリクエストを取り消せない

これらは、送ったリクエストと応答の時刻を記録して確かめた。

##### 切り替えた直後の中身

作り直しの印の付いた区画に切り替えたら、読み直すまでの間、最後に作った木の先頭に「読み直しています」の行を足して送る。
同じ項目の ID なので、本体はカーソルと開閉を保つ。
見えていない間に止まり直していれば、前の停止の値は出さない。
ウォッチ式は式だけ、スコープは「読み直しています」の 1 行を出す。

##### `c` の誤りの行と案内

評価の誤りの行では、`c` は誤りの全文をポップアップに出す。
値が空なら、「コピーする値が無い」と知らせる。

ポップアップの題は、1 行の値なら `0y$`（文字単位）、2 行以上なら `ggyG` を案内する。
`yy` は行単位で、元のペインの次の行に貼るためである。

デバッグしていないときの `c` と `s` は、「デバッグしていない」と知らせる。

##### REPL の `[[` と `]]`

REPL の区画に、前後のプロンプトの行へ移る `[[` と `]]` は無い。
出力で `?^> ` と検索すれば、前のプロンプトの行へ移れる。

作らないのは、拡張機能 API に要る項目が無いためである。
`view/key` は、`console` の部品では入力の行の中身しか知らせず（`ext.ViewKeyParams.Item`）、出力のカーソルの行を拡張機能が知る項目が無い。
`view/update` の `cursor` は一覧と木の項目の ID で、出力のカーソルを動かせない。

##### 評価の送り方

まだ評価していない式の `evaluate` と、開いて出す結果の最初の子の `variables` は、一度に 2 つまで並行に送る（`maxInFlight`）。
送る前に世代が進んでいれば、残りを送らない。

2 つにしたのは、10 個の式を評価し終えるまでの時間を測った結果である（PR #425）。

| 並行に送る数 | debugpy 1.8.22 | vscode-js-debug |
|---|---|---|
| 1 つずつ | 約 0.7 秒 | 約 0.7 秒 |
| 2 つずつ | 約 0.3 秒 | 約 0.5 秒 |
| 3 つずつ | 約 0.46 秒 | 記録なし |
| 上限なし | 1.2〜1.8 秒 | 短縮 |

1 つずつ送ると、1 つの応答に数十ミリ秒かかり、その間に打ったステップ実行が、送ってあるリクエストの後ろに並んで約 40 ms 遅れた。
nvim-dap-view の `refresh_all_expressions` は 1 つずつ評価する。

##### 動き出した直後の作り直し

動き出してから 150 ms（`runningShowDelay`）は、スレッド、スコープ、ウォッチ式の区画を「動いている」の中身に作り直さない。
その間に止まれば、止まった後の中身だけを送る。
ステップ実行のたびに「動いている」の中身を送ると、本体がその描き直しをしている間に、止まった位置への移動が届く。
dlv でウォッチ式を 10 個出したときに、元のペインの移動が約 9 ms 遅れた。

##### 式の持ち方

式は、拡張機能のプロセスが動いている間（本体を終えるまで）持ち、ファイルには書かない（基本設計 6.4「セッションと状態の分離」の「拡張機能に 1 つ」）。
デバッグの前にも足せ、そのときは式だけを出す。
nvim-dap-view は、止まっていないと足せない（`guard.expect_stopped`）。

同じ式は足さず、カーソルをその式に置く。
nvim-dap-view は、式を鍵にして持つ。

##### 式を挿入する `i` と、式を書き換える `e`

`i` は、カーソルの項目の式（子の変数なら、その式）の前に挿入する。
nvim-dap-view の `insert_expression` は、先頭に足す。

`e` は、式の位置を保って書き換える。
nvim-dap-view の `edit_expr` は、消して末尾に足し直す。

`e` と `d` は、式の行でだけ受け付け、子の変数の行では知らせる（nvim-dap-view の `remove_watch_expr` と同じ）。

##### ウォッチ式の値を書き換える `s`

式の行では、式を `setExpression` で書き換える（FR-309）。
`evaluate` の結果に `evaluateName` が無いためである。
アダプターが `supportsSetExpression` を持たなければ、聞かずに知らせる。
nvim-dap-view の `set_expr` と同じく、式の行には `setVariable` を使わない。

子の変数は、スコープの区画と同じ規則にする。

書き換えたら、スコープとウォッチ式の両方の区画を読み直す。
nvim-dap-view の `listeners.lua` も、`setExpression` と `setVariable` の後にウォッチ式を評価し直す。

##### 値をヤンクする `c`

`c` は、値をレジスターへ直に入れる（`panewatches.go` の `putRegister`、FR-311、#432）。
入れるのには、リクエスト `register/set`（基本設計 5.3「レジスターへの書き込みと部品のキーの知らせ」）を使う。

入れる値は、`supportsClipboardContext` があり、項目に式か `evaluateName` があれば、`context` を `clipboard` にした `evaluate` の結果である。
無ければ、表示している値の、切る前のものである。

入れ先は、利用者がキーの前に付けたレジスター（`"ac` の `a`、`view/key` の `register`）で、付けなければ無名のレジスターである。

ペインの知らせは 1 本の goroutine（`pane.run`）が順に処理し、`SetRegisterAsync` で積むので、続けて打った `c` は打った順に入る。

宣言ファイルの `c` には `sync` を書く。
マクロとドットリピートの再生中の `c` は、入れる中身を `view/keySync` の応答で返す（基本設計 5.3「レジスターへの書き込みと部品のキーの知らせ」）。

JSON にして本体のメッセージの上限を超える値は、送らずに「値が大きすぎて、レジスターへ入れられない」と知らせる。

改行は `\n` にそろえ、値が改行で終わるときだけ行単位で、ほかは文字単位で入れる。
nvim-dap-view（コミット b4486a6e83c45db4712849c09a76ef95b41a2133）の `lua/dap-view/watches/eval.lua` の `copy_expr` は、`vim.fn.setreg("+", result.result)` と型を指定せずに入れる。
Vim の `setreg()` は、型を指定しなければ、改行で終わる文字列を行単位にするので、それに合わせた。

入れたことは、拡張機能からは知らせない。
履歴、ホストのクリップボード、知らせは、本体が `y` と同じに扱うためである。
nvim-dap-view は、`Variable ... copied to clipboard` と知らせる。

nvim-dap-view は `+` のレジスターへ入れるが、この本体には `+` が無い。
本体は履歴の先頭をホストのクリップボードへ送る（FR-56）ので、無名のレジスターへ入れれば、クリップボードにも入る。

評価の誤りの行は、誤りの全文をポップアップに出し、値が空の行は「コピーする値が無い」と知らせる。

nvim-dap-view の既定のキーは、スコープの区画に `c` を持たない。
`lua/dap-view/config.lua` の `keymaps.scopes` は `toggle`、`jump_to_parent`、`set_value` だけで、値のコピーは `keymaps.watches.copy_value` にしか無い。
この拡張機能は、スコープの区画でも `c` を受け付ける（#815、基本設計 6.4「値の全文の表示とコピー」）。

##### REPL の入力と出力

REPL の出力は、`server.NewConsoleLog` で作った複製を拡張機能に 1 つ持ち、セッションをまたいで残す（nvim-dap の REPL のバッファと同じ）。

入力の行の `<CR>`（`view/select`）で、`> 式` の行を書き足してから評価する。
評価は打った順に 1 つずつ、ペインの処理とは別の goroutine で行う。
空の入力は、前の式を評価し直す（nvim-dap の `execute`）。

デバッグしていなければ、`デバッグしていない` を書く（nvim-dap の `No active debug session`）。
止まっていなければ、`frameId` を付けずに評価する（FR-293）。
止まっている間に送った評価の応答が、世代が進んだ後に届いたら、結果を出さずにそのことを書く（FR-305）。

入力の履歴は、本体と同じ規則（`ext.AppendConsoleHistory`）で拡張機能も積み、ペインを開き直すときに `history` で渡す。

##### REPL の構造を持つ結果

構造を持つ結果は、子を 1 段だけ（100 個まで）読んで `  名前: 型 = 値` の行で書き足し、残りの数を添える。
nvim-dap の REPL の `evaluate_handler` が、子を先に読んで木で出すのに合わせた。
REPL はテキストなので、開閉はできない。
深く見るときは、ウォッチ式に足す。

##### REPL とデバッグ対象の出力

REPL には、評価と、例外で止まったときの中身（下の「例外で止まったとき」）を書く。
デバッグ対象の出力は、出力の区画に出す（FR-291）。
nvim-dap は、`output` イベントを REPL に書き足す。
nvim-dap-view は、デバッグ対象の端末（`runInTerminal`）を `console` の区画に出す。
この拡張機能は `runInTerminal` を作らない（FR-288）ので、出力の区画が `output` イベントを受け持つ。

##### 例外のフィルター

利用者が切り替えた有効と無効は、アダプターの種類（設定の `adapters` の名前、子のセッションも親と同じ）ごとに持つ。
利用者が切り替えていないフィルターは、`default` に従う（nvim-dap-view の `listeners.lua` の `initialize` の listener と同じ）。

`setExceptionBreakpoints` は、ブレークポイントの後、`configurationDone` の前に送る（基本設計 6.4「開始の流れ」の 9）。
2 回目の `initialized` の後にも送り直す。
区画で選ぶと、そのアダプターの動いているすべてのセッションへすぐ送る（nvim-dap-view の `update_exception_breakpoints_filters`）。

動いている間に断られたら、そのことを知らせ、次に止まって止まった位置を出した後に送り直す。
dlv 1.27.2 は、デバッグ対象が動いている間の `setExceptionBreakpoints` を「debuggee is running」で断る（2026-11-25 に実物で確認）。
nvim-dap-view も、delve の止まっていないセッションには送らない。

動いている間に断られたかは、送る前から応答までの間に、一度でも動いていたかで決める（#430）。
送る前に動いていた、応答の後に動いている、世代が進んだ、のどれかなら、動いていたとする。
応答の後の状態だけで決めると、動いている間に断られて、応答が届く前に止まったときを見落とす。
dlv のステップ実行は約 12 ms で止まるので、この順になりうる。
見落とすと、送り直さずに誤りを出し、切り替えたフィルターが送られないままになる。

デバッグしていない間は、最後に `initialize` の応答を受けたアダプターのフィルターを「次のデバッグの開始で送る」と添えて出し、切り替えられるようにする。
nvim-dap-view は、`No active session` と出す。
フィルターの `description` があれば、`label` の後に添える。

##### 例外で止まったとき

`stopped` の `reason` が `exception` なら、止まった位置を出し終えた後に、例外の中身を出す。

- アダプターが `supportsExceptionInfoRequest` を持てば、止まったスレッドの `exceptionInfo` を読む。`例外で止まった（例外の ID、breakMode: 説明）` をメッセージの行に出し、型の名前とメッセージとスタックトレースと内側の例外（5 段まで）を REPL に書き足す
- 持たなければリクエストを送らず、`stopped` の `text` か `description` を出す

nvim-dap の `_show_exception_info` は、同じ中身を止まった行の診断にする。
この拡張機能の診断は LSP の診断と同じ一覧に並ぶ（基本設計 6.7「表示のデータ」の `diagnostic/set`）ので、REPL に出す。

#### REPL の補完

REPL の区画の入力の行の補完（FR-310）の処理は、`cmd/vi-imitation-ext-dap` の `panecomplete.go` にある（#430）。
拡張機能は、REPL の区画の `console` の部品を、補完を引き受けると宣言して（部品の `complete`、基本設計 1.4「入力の行の補完」）開く。
本体の `console/complete` には、今のセッションの選んでいるフレームに対するアダプターの `completions` の候補で答える。

動作は、次のソースを読んで決めた。

- nvim-dap（コミット cfa2d58f4537aca6ca83e2de1a0d9f1491121264）の `lua/dap/repl.lua` の `omnifunc`
- オーナーの nvim の `~/.config/nvim/lua/core/blink_dap.lua`
- blink.cmp（コミット 78336bc89ee5365633bcf754d93df01678b5c08f）の `lua/blink/cmp/fuzzy/rust/keyword.rs`
- VS Code（コミット b58f330fbc7c7411bc55b4da947166804605ae68）の `src/vs/workbench/contrib/debug/browser/repl.ts` と `src/vs/workbench/contrib/debug/common/replCompletions.ts`
- debugpy 1.8.22 の `on_completions_request` と `make_get_completions_message`

候補の項目の対応と、位置の単位の換算は、基本設計 6.4「capabilities に応じた操作」にある。

候補の並びは、`sortText`（無ければ `label`）の昇順にし、同じものは届いた順にする（nvim-dap の `completions_to_items`）。
本体は、答えの並びのまま出す。

一覧に出す候補の `label` は、ほかの区画の項目と同じく、改行を空白にし、長すぎるものを切る（`oneLine`）。
入れる文字列は切らない。

##### `completions` の引数

| 項目 | 値 |
|---|---|
| `text` | カーソルまでの入力の行 |
| `column` | `text` の末尾。UTF-16 の符号単位で数え、`columnsStartAt1` なので 1 を加算 |
| `line` | 1（入力の行は 1 行なので最初の行） |
| `frameId` | 選んでいるフレーム |

カーソルまでを送るのは、nvim-dap の `omnifunc` と `blink_dap.lua` に合わせた。
VS Code は、入力の全体を送る。

`line` を送るのは、VS Code が `position.lineNumber` を送り、vscode-js-debug が `line` が 1 のときだけ `cd ` の後の実行コンテキストの候補を返すためである。

`column` が `text` の末尾なので、debugpy が `column - 1` を Python の文字列の添字として使っても、BMP の外の文字の後ろでずれない。
添字が文字列の長さを超えても、末尾までを読むためである。
実物で、`"😀" + counter_n` の補完を入れて評価できた。

##### `start` の数え方

`start` は、`text` の中の 0 から数えた UTF-16 の符号単位の位置として読む。
DAP の仕様は、`columnsStartAt1` で 0 か 1 かが決まるとする。
仕様どおりに 1 からとして読むと、debugpy の候補が 1 文字ずれる。

- VS Code の `getReplCompletionRange` は、`model.getPositionAt(item.start)`（0 から数えた位置）で読む
- debugpy は、`column - 1 - len(qualifier)`（0 から）を返す
- nvim-dap も、0 からとして `vim.fn.complete` に渡す

##### 置き換える範囲

範囲の終わりは、カーソル（送った `text` の末尾）である。
VS Code は、`start + length` とカーソルの後ろのほうにする。

範囲の始まりは、次の順に決める。

1. `start` があれば `start` にする。カーソルより後ろなら、VS Code と同じく候補を捨てる
2. `length` だけがあれば、カーソルから `length` だけ前にする（VS Code と同じ）
3. どちらも無ければ、カーソルの前の語（文字、0〜9、`_`）の始まりにする。そこから空白の手前まで前へ戻り、その位置からカーソルまでが入れる文字列の先頭と同じなら、最も前のその位置にする

3 は、nvim-dap の `get_start` と blink.cmp の `guess_keyword_range` を合わせた形である。
`get_start` は、候補がカーソルまでの入力の行で始まれば、先頭から置き換える。
`guess_keyword_range` は、語の前の文字まで候補に含まれれば、範囲を延ばす。
blink.cmp の語は `-` を含むが、式では演算子なので含めない。

##### 同じ候補

入れる文字列と範囲の始まりが、前の候補と同じ候補は捨てる。
nvim-dap は、`vim.fn.complete` の `dup` を 0 にして、入れる文字列の同じ候補を足さない。
debugpy 1.8.22 は、`obj.` に `__class__` と `__dict__` を 2 つずつ返した。

##### 候補を返さないとき

次のどれかなら、`ok` を false にして答える。

- ペインの REPL の区画でない問い合わせ
- セッションが無い
- 今のセッションが止まっていない
- アダプターが `supportsCompletionsRequest` を示さない
- `completions` が失敗した

誤りの応答にはせず、失敗はログにだけ書く。
nvim-dap の `omnifunc` は失敗を `notify` で知らせる。
この拡張機能は打つたびに問い合わせるので、知らせると、打つたびに出ることになる。

##### 止まった直後とステップ実行

止まった位置を出し終えるまでと、続けて打っている間の待ち（上の「止まってから読み始めるまでの待ち」の `runningHold`）の間は、`completions` を送らずに 10 ms ごとに見直して待つ。
区画の読み込みと同じく、止まった位置の `stackTrace` と次のステップ実行より先に、アダプターへ積まないためである。

待つ間に次のどれかが起きたら送らない。

- 動き出した
- 続行かステップ実行を送った（セッションの `stopState.resumedAt` が替わった）
- 今のセッションが替わった

止まっているかだけを見ると、見直しの間に動いて止まり直したことに気付けず、続けて打つステップ実行の間に送ってしまう。

REPL でキーを打った直後（0〜30 ms 後）にステップ実行を打つと、送ってある `completions` 1 つ分（3000 個の候補で約 40〜50 ms）遅れる（PR #431 で計測）。
この遅れは、使い方の文書（`docs/usage/`）に制約として書いた。

##### `selectionStart` を持つ候補

`selectionStart` を持つ候補も、文字列のまま入れる。
vscode-js-debug は、配列の後ろに `[index]`（`selectionStart` が 1、`selectionLength` が 5）を返す。
利用者は、入った `index` を打ち直す（`docs/usage/` に記載）。

VS Code は、選ぶ部分をスニペットの置き場にして入れる。
本体の `console/complete` には、入れた文字列の一部を選ぶ項目が無い。
nvim-dap の `completions_to_items` とオーナーの `blink_dap.lua` も、`selectionStart` を読まずに文字列のまま入れる。

##### アダプターへ同時に送る `completions` の数

アダプターへ送ってある `completions` は、1 つまでにする。
送ってある間に届いた問い合わせは待ち、待つ間に新しい問い合わせが届けば、送らずに `ok` を false で答える。
送ってある問い合わせを本体が取り消しても（`$/cancel`）、応答まで次を送らない。

vscode-js-debug は、送ってあるリクエストの応答を返してから次に応える。
打つたびに `completions` をアダプターへ積むと、その後ろにステップ実行が並ぶ。

応答が届いたときに、送った後に止まった状態が変わっているか（世代が進んだ）、新しい問い合わせが届いていれば、候補を捨てる。

##### `completionTriggerCharacters`

`completionTriggerCharacters` は読まない。
本体は、カーソルの前が空白でも入力の行の先頭でもなければ問い合わせる（基本設計 1.4「入力の行の補完」）。
このため、VS Code が既定にする `.` と、語の文字の後ろでは問い合わせる。
アダプターが空白などを示しても、その後ろでは問い合わせないので、`<C-Space>` で問い合わせる。

#### エディタからの式の評価

エディタの側からは、操作 `debug.evaluate` で式を評価し、操作 `debug.watch` でウォッチ式に足す（FR-481〜FR-483、#814、基本設計 5.5「LSP と DAP の提供者の宣言」）。
式の取り出しは `cmd/vi-imitation-ext-dap` の `expression.go` に、評価とポップアップは `evaluate.go` にある。

| 項目 | 取り決め |
|---|---|
| カーソルの位置の式 | カーソルのある識別子までを、手前へ `.` と `?.` でつないだ範囲 |
| 断る形 | つなぎの手前が識別子でないもの |
| 前の行から続く式 | 前の行がつなぎで終わるなら断る |
| 選んだ式 | 前後の空白を除き、改行を空白に置き換え |
| `evaluate` の `context` | `supportsEvaluateForHovers` があれば `hover`、無ければ `repl` |
| 送る先 | 今のセッションの選んでいるフレーム |
| 処理する goroutine | 1 回の操作ごとに 1 つ（`valuePopup.run`） |
| 木の状態 | ポップアップごとに 1 つの `varTree` |
| 応答を待つ間の変化 | 止まった状態か、カーソルの位置が変わったら、値を出さない |
| 開いた後の変化 | 止まった状態が変わったら、ポップアップを閉じる |
| 値の全文 | 項目の下に、折り返して表示 |
| 長い型 | 型の途中を `…` に置き換え |
| 値の無い項目 | 「（値が無い）」を添えて表示 |
| 開閉の行き違い | 子の応答を待つ間に閉じ直した項目は、応答の後も閉じたまま |
| `debug.watch` | ウォッチ式の末尾に足し、メッセージの行で通知 |

`debug.watch` は、ペインの goroutine に積んで、ウォッチ式の末尾に足す。
ペインは開かず、開いていても区画のカーソルを動かさない。

##### 式の取り出し

識別子の文字は、Unicode の文字、数字、`_`、`$` と、前の文字に重なる結合文字である。

つなぎの手前が識別子でないもの（`foo().bar`、`a[0].b`、行の先頭の `.bar`）は、選んで評価するよう知らせる。
`bar` だけを評価すると、別の変数の値を黙って出しうるためである。
`p->x`、`ns::x`、`this.#x` の `x` も、手前を省いた式になるので同じに扱う。
`...args` と `0..n` は、つなぎではないので、`args` と `n` を評価する。
数値と、識別子でない文字の上では、式が無いと知らせる。

式の手前が行頭の空白だけのときは、前の行へさかのぼる。
コメントを除いてコードの残る最初の行が、つなぎ（`.`、`?.`、`->`、`::`）で終わるなら断る。
`b.next. // 次の箱` の次の行の `val` が、これに当たる。
空の行とコメントだけの行は飛ばすので、ピリオドで終わるコメントの次の行は評価する。
コメントは、`//`、行の頭か空白の後の `#`、`/* … */`、行の頭の `*` からの見積もりである。
見分けられない形は、`expression.go` の `continued` の doc コメントにある。

本体に矩形のビジュアルモードは無いので、矩形の選択の扱いは無い。

##### 評価とポップアップの状態

`evaluate` の `context` の決め方は、カーソルの位置の式でも選んだ式でも同じである。
これは、nvim-dap のコミット cfa2d58f4537aca6ca83e2de1a0d9f1491121264 の `lua/dap/ui/widgets.lua` に合わせた。

送る先のフレームは、ウォッチ式の区画と同じである。
動いている間は、送らずに知らせる。

操作ごとに別の goroutine を使うので、応答を待つ間も、本体のメッセージの処理、続行とステップ実行の送信、ペインの作り直しを待たせない。

子を 100 個ずつ読む処理は区画と同じ関数を使い、区画の状態（開いた変数、カーソル）は変えない。

応答を待つ間に止まった状態が変わった（世代が進んだ）ら、値を出さず、知らせもしない。
次の評価を頼んだら、前の評価をやめる。
カーソルを動かしていたら（`editor/state` で確かめる）、ホバーと同じく出さない。

開いた後にポップアップを閉じるのは、フォーカスを入れたポップアップの中からステップ実行したときのためである。
フォーカスの無いものは、次のキーで本体が閉じる。

##### 値と型の表示

項目は 1 行に収める。
収まらない値と改行を含む値は、項目の下に、ポップアップの幅の上限（80 列）で折り返して全文を出す。
子を持つ変数では、子の前の「値の全文」の項目を開いて読む。
1000 行を超える残りは、「more: 値の続き」を開いて読む。
折り返しの幅は、端末の幅に依らない。
80 列より狭い端末では、`K` の全文（基本設計 6.4「値の全文の表示とコピー」）で読む。

値を収める場所が足りなければ、型の途中を切って `…` にし、値に 20 列まで空ける。
Delve が、名前付きの型をパッケージのパスまで含めて返すためである。
残すのは、型の末尾の側（パッケージとその中の名前）と、型の種類が分かる頭である（#815、`evaluate.go` の `shortenType`）。
頭は、`*`、`[]`、`[4]`、`map[…]`、`chan`、`func(…)`、`struct {`、`interface {` である。
頭を省くと、関数の値が、戻り値の型の値に読めるためである。
`map` の鍵と `func` の引数の型は、10 列を超えれば `…` にする。
値のある項目の名前は切らず、名前が長くて値が窓の外に出るときは、値の全文を下に付ける。

値の無い項目が幅に収まらなければ、型を同じ形で切る。
それでも収まらなければ、名前の末尾の側も切って、「（値が無い）」を幅の中に添える（#815）。
値が無いことを、値が窓の外に隠れていることと見分けられるようにするためである。

値の全文は、アダプターが返した値の全文である。
アダプターが自分で切った値（vscode-js-debug の長い文字列など）の残りは、このポップアップでは読めない。

##### 式の評価の確かめ

2026-12-24 に、`make dist` の本体を tmux で起動し、次のアダプターで確かめた。
`context` は、どれも `hover` である。

| アダプター | 評価できた式 | 範囲の外の名前の表示 |
|---|---|---|
| Delve 1.27.2 | 変数、`u.profile`、選んだ `items[0]`、構造体の子とその子 | `could not find symbol value for nope` |
| debugpy 1.8.22 | 変数、`user.profile`、選んだ `items[0]` と `double(items[0])`、オブジェクトの子とその子 | `NameError: name 'nope' is not defined` |
| vscode-js-debug 1.117.0 | 変数、`user.profile`、選んだ `items[0]`、`double(items[0])`、`items.map(double)`、オブジェクトの子とその子 | `ReferenceError` |

Delve で関数の呼び出し（`double(items[0])`）を評価すると、誤りが出た。
Delve が、`call` を付けない呼び出しを受け付けないためである。

vscode-js-debug の `items.push(1)` は、列に要素を足した。
`hover` でも、値を変える式は、デバッグ対象の値を変える。

`hover` のままで、選んだ式の添字と関数の呼び出しを評価できたので、選んだ式だけ `repl` にすることはしない。

#### 値の全文の表示とコピー

値の全文を出す `K`（FR-501）と、スコープの区画の `c`（FR-502）の処理は、`cmd/vi-imitation-ext-dap` の `panewatches.go` の `showValue` と `copyValue` にある（#815）。

| 項目 | 取り決め |
|---|---|
| キー | `K`。エディタの `K`（詳しい説明を見る）と同じ意味 |
| 受け付ける場所 | 拡張機能のすべての部品 |
| 値の求め方 | `K` と `c` で同じ関数（`itemValue`） |
| アダプターが切った値 | 切れたまま表示とコピー |
| 値のポップアップで評価し直す式 | 識別子を `.` と `?.` でつないだだけの形 |
| 値の無い項目 | `evaluate` を送らずに通知 |
| 動いている間、応答を待つ間の変化 | 値を出さずに通知 |
| 全文の行 | 元の変数の全文を表示 |
| 折り返し | 本体が窓の幅で折り返して描画（基本設計 1.4「ポップアップとペインの表示の部品」） |
| 値の最後の改行 | 行の終わりとして扱う |
| 値のポップアップとの関係 | 値のポップアップを閉じて全文に切り替え |
| マクロの再生 | `K` にも `c` にも `sync` を指定 |
| 大きな値 | 送らずに「値が大きすぎて、ポップアップに出せない」と通知 |

動いている間の `K` と `c` は、何も送らずに知らせる。
応答を待つ間に止まった状態が変わったら、値を出さずに知らせる。

JSON にして本体のメッセージの上限を超える大きな値は、ポップアップに出さない。

##### キーと受け付ける場所

`K` は、区画のキーと重ならない。
nvim-dap-view の `K` は `sessions` の区画への切り替えだが、この拡張機能に `sessions` の区画は無い。

宣言ファイルの `K` には、`children` を書かない。
書くと、切り替えの部品でない値のポップアップで受け付けないためである。
このため `K` は、拡張機能のどの部品でも届く。
値を持たない区画（例外、スレッドなど）では、全文を出す値が無いことを知らせる。

##### 値の求め方

`supportsClipboardContext` があり、項目に式か `evaluateName` があれば、`context` を `clipboard` にした `evaluate` の結果を使う。
無ければ、表示している値の、切る前のものを使う。
値のポップアップの `K` は、下の「値のポップアップで評価し直す式」の規則で、評価し直すかを決める。

`clipboard` の評価の結果も、アダプターが自分の上限で切ることがある。
切れたまま出すのは、残りを読む共通の手段が DAP に無いためである。
計測では、Delve 1.27.2 は文字列を 4096 バイト、スライスとマップを 64 要素で、debugpy 1.8.22 は `list` を 60 要素ほどで切った（PR #837）。

##### 値のポップアップで評価し直す式

ポップアップの式が、識別子を `.` と `?.` でつないだだけの形（`long`、`user.profile.name`、`user?.name`）なら、評価し直す（`expression.go` の `isNamePath`）。
カーソルの位置、選択、コマンドラインのどれから来た式でも、形だけで決める。

それ以外の式（`items.push(1)`、`items[0]`、`f()`、`a + b`、`x = 1`、`x++`）では、式の項目も子の項目も `evaluate` を送らず、持っている値の切る前のものを出す（`varTree.heldOnly`）。
値を読むだけのキーで、値を変える式をもう一度実行しないためである。
子も同じにするのは、子の `evaluateName` に元の式が入りうるためである。
評価し直さないとき、アダプターが自分で切った値は、切れたまま出る。

`Watches` の区画の `K` と `c` は、式の形によらず評価する。
この区画の式は、止まるたびに評価されるためである。

##### 値の無い項目

スコープの見出し、`more` の項目、値が空の項目では、`evaluate` を送らずに知らせる。
debugpy 1.8.22 は、値の無いまとめの項目（`special variables`）にも `evaluateName` を付ける。
それを `clipboard` で評価すると、`SyntaxError(…)` の文字列を成功の結果として返す。

ウォッチ式の区画の `c` は、`more` の項目では何もせず、値が空の項目は評価する（#432）。

##### 全文の表示とヤンク

値のポップアップの、折り返して出した全文の行と「値の全文」の項目の上の `K` は、元の変数の全文を出す。

中央のテキストのポップアップは、本体が窓の幅で折り返して描く。
拡張機能 API に画面の幅を知るリクエストを足さず、値に改行も足さない。

値が改行で終わるときは、最後の改行を行の終わりとして扱い、`ggyG` で元の値に戻る。
値が改行で終わらず、途中に改行があるときは、`ggyG` が、最後に改行を 1 つ足した行単位の値になる。
`c` は、元の値のまま文字単位で入れる。

1 つの client のポップアップは 1 つなので、値のポップアップの中で `K` を打つと、値のポップアップは閉じて全文に替わる。
値を待つ間に値のポップアップが閉じたら、全文を出さない。

##### `K` と `c` のマクロの再生

再生中の `c` は、入れる中身を応答で返す。
再生中の `K` は、全文のポップアップを開き終えてから応答する。

値のポップアップの `K` では、値のポップアップが閉じて全文のポップアップに替わるので、本体は続きを全文のポップアップで再生する（基本設計 5.4「キー入力ごとに結果が要る問い合わせ」）。
分割したペインの `K` では、本体は続きをペインで再生するので、続きのキーは全文のポップアップへ届かない。

##### 全文の表示とコピーの確かめ

2026-12-24 に、`make dist` の本体を tmux で起動し、DAP のペインを下の分割に出したまま、次のアダプターで確かめた。

| アダプター | 結果 |
|---|---|
| Delve 1.27.2 | 1000 文字を超える文字列の全文を、60 列と 160 列の端末で末尾まで表示 |
| debugpy 1.8.22 | 同じ文字列を、60 列と 160 列で末尾まで表示。`0y$` と `c` で貼り付けに成功 |
| vscode-js-debug 1.117.0 | 60 列で、改行を含む文字列を改行のまま表示。`ggyG` と `c` で、空の行を含めて貼り付けに成功 |

Delve では、スコープの区画の `c` の後に、エディタの `p` で貼れた。
値のポップアップで、`*T`、`[]T`、`map[string]*T`、`func(…)` の頭が残った。

debugpy の文字列は、`repr` の 1 行（改行は `\n`）で返る。
`special variables` では、知らせが出る。

vscode-js-debug の文字列は、前後にバッククォートが付いた形で出る。

#### ほかの拡張機能から置くブレークポイント

ほかの拡張機能は、`breakpoint/edit` でブレークポイントを足し、消す（FR-443、FR-444、#721）。
本体は、渡された一覧を確かめてから、DAP の拡張機能へ `breakpoint/apply`（基本設計 5.3「ブレークポイントの追加と削除のリクエスト」）で中継する。
DAP の拡張機能の処理は、`cmd/vi-imitation-ext-dap` の `applyBreakpointEdit` にある。

依頼で足したブレークポイントも、利用者が手で置いたものと同じ表に持つ。
表と印の扱いは、次のとおりである。

- ブレークポイントの表（`debugger.bps`）は、ファイルの絶対パスから行の列への対応で、バッファを閉じても消さない。`onBufferClose` は、パスとバッファの番号の対応だけを消す
- 印（`sign/set`）は、開いているバッファにだけ送る。`publishLocked` は、`debugger.buffers` に無いパスでは送らない
- バッファを開いたときに、そのパスにブレークポイントがあれば印を送る（`onBufferOpen`、FR-444）。閉じて開き直しても印が出る
- デバッグを始めたときと、ブレークポイントを変えたときの `setBreakpoints` は、バッファを開いているかを問わず、表のすべてのパスへ送る（`configure` と `session.sendBreakpoints`）
- 開いていないファイルで止まったときは、パスで開かせる（`TestReplayStopInUnopenedFile`）
- ブレークポイントの区画は、表のすべてのパスを出す

依頼を当てても、DAP の拡張機能はメッセージの行に何も出さず、呼んだ拡張機能が、自分の一覧と一緒に知らせる。
数十個を置くたびに出すと、`breakpoint.clear` の「ブレークポイントを消した」のような利用者の操作の知らせを隠すためである。

##### 依頼の当て方

消すものを先に、足すものを後に当てる。
足すものがその行に無ければ、検証を待つ印（`bpPending`）で置く。
依頼の行は 1 から数え、この拡張機能は 0 から数えるので、1 を引いて当てる。
その行に依頼で足したものがあれば、`condition` が空でなく、今の条件と違うときだけ、条件を置き換えて検証を待つ印に戻す。
利用者が手で置いたものは変えない。

##### 足したときの行

依頼で足したブレークポイントは、足したときに指定された行の列（`bp.asked`）を持つ。
デバッグアダプターが行を移しても（`mergeBreakpointsLocked`）、編集で行がずれても（`shiftBreakpoints`）、この列は変えない。
利用者が手で置いたもの（`breakpoint.toggle`、`breakpoint.conditional`）は、この列を持たない。

足すときは、今の行か、足したときの行がその行のものがあれば、それを使う。
足し直しても重ねないためである。

- それが依頼で足したものなら、その行を足したときの行に加え、`condition` があれば置き換える
- 利用者が手で置いたものなら、条件を含めて何も変えず、足したときの行も付けない。後の依頼で消えないようにするためである

消すときは、依頼で足したもの（`asked` が空でないもの）だけを照合する。

1. 足したときの行にその行を持つものがあれば、その行を外し、足したときの行が無くなったら消す
2. 無ければ、今の行がその行の、依頼で足したものを消す
3. どれにも一致しなければ、結果の `notFound` に入れる

2 つの行に足したものが、デバッグアダプターが移した行で 1 つにまとまることがある。
debugpy で、docstring の行とコメントの行に置いたものが、両方 `def` の行へ移ったときが、これに当たる。
このときは、両方の行を消して初めて消える。
片方だけを消しても、もう片方の依頼のために残す。

利用者が手で置いたものは、行が一致しても、依頼では消さない。
依頼で足したものを利用者が `<leader>db` で消して置き直したものも、手で置いたものである。

依頼で足したものも、`breakpoint.toggle`、`breakpoint.clear`、ブレークポイントの区画の `d` で消せる。
これらの操作は、`asked` を見ない。

`asked` は編集でずらさないので、次の制約がある（#724）。
依頼で足したものが編集で別の行へずれた後に、同じ行へ足し直しても、記録した行で「既にある」と扱い、その行には置かない。
デバッグアダプターが移したものに足し直したとき（重ねないのが正しい）と区別していない。

##### 同じ行に重なったとき

同じ行に重なったものは、`normalize` の `mergeBP` が 1 つにまとめる。

- 手で置いたものがあれば、それを残し、依頼で足したものの足したときの行は捨てる
- どちらも依頼で足したものなら、足したときの行を合わせる
- どちらも手で置いたものなら、並びの前のほうを残す

足したときの行を捨てるのは、後の依頼が、手で置いたものを消さないようにするためである。
手で 1 行目に置き、依頼で 2 行目に足したものが 1 行目へ移ったときに、後で 2 行目を消す依頼が来る場合が、これに当たる。
このとき 2 行目は、`notFound` で返る。

手で置いたものと依頼で足したものを、まとめずに同じ行に 2 つ持つ形は採らない。
`setBreakpoints` に同じ行を 2 つ送ることになり、印と区画も 2 つ出るためである。

##### 行の意味

そのファイルのバッファを開いていれば、依頼の行を、複製の現在の内容の行として扱う。
本体は、バッファの行数で確かめてから送る。
保存していない編集で行がずれていれば、利用者に見えている行に置く。
開いていなければ、ファイルの行である。
開いた後は、編集に合わせてずらす（基本設計 6.7「表示のデータ」）。

##### 依頼の後の印と `setBreakpoints` の送信

列が変わったファイルだけ、列を変えた回数（`gens`）を進め、開いていれば印を送り、ブレークポイントの区画を作り直す。
デバッグ中なら、変わったファイルの `setBreakpoints` を、初期化を済ませたすべてのセッションへ送る（`breakpoint.toggle` と同じ、FR-285）。
アダプターの応答は待たずに、`ok` を返す。

足したときの行だけが変わったときは、送る列が変わらないので、`gens` を進めず何も送らない。
まとまったものの片方の行を消したときと、依頼で足したものに別の行を足し直したときが、これに当たる。

何も変わらなければ（あるものを足した、無いものを消した）、何も送らない。

##### 依頼の確かめ

依頼は本体が確かめた後に届くが、パスが絶対パスで行が 1 以上かは、拡張機能の側でも `Check` で確かめる。
本体を介さずに届いたときのためである。
ファイルがあるかと行数は見ない。

閉じたバッファに保存していない編集があったときは、表の行が編集の後の行のまま残り、開き直したファイルの行とずれる。

#### ほかの拡張機能から始めるデバッグ

ほかの拡張機能は、`debug/start` で構成を渡してデバッグを始める（FR-532、#1137）。
本体は、構成の形を確かめてから、DAP の拡張機能へ `debug/run`（基本設計 5.3「構成を渡すデバッグの開始のリクエスト」）で中継する。
DAP の拡張機能の処理は、`cmd/vi-imitation-ext-dap` の `runConfiguration`（`debugrun.go`）にある。

`runConfiguration` は、始められるかだけを確かめて答える。
値の決定とアダプターの起動は、`debug.continue` と同じ `beginPrepareLocked` が、別の goroutine で行う。
構成を選ぶ手順（`prepare`）だけを省き、渡された構成を `resolveCandidate` に渡す。
このため、前回の構成の記録、デバッグのペインの自動の表示、`debug.terminate` での取り消し、開始の失敗の知らせは、`debug.continue` で始めたときと同じになる。

次のどれかなら、始めずに `ok` が false の結果と理由を返す。

- 構成の形が違う（`ext.DebugStartParams.Check`）。本体を介さずに届いたときのために、拡張機能の側でも確かめる
- `resolveCommand`、`envFile`、`preLaunchTask`、`postDebugTask`、`serverReadyAction` のどれかを構成に書いている
- `type` に合うアダプターが、設定の `adapters` に無い。1 組の設定（`adapter`、`launch`）のアダプターは選ばない
- アダプターの起動の方法に、カーソルのあるファイルから決める変数（`${file}`、`${fileDirname}`、`${lineNumber}` など）がある
- デバッグが既に始まっている、始める準備の途中、`debug.restart` で始め直している途中、次のデバッグが後始末を待っている

`preLaunchTask` などの 3 つは、設定の構成なら無視して続けるかを利用者に聞く項目である（FR-281）。
渡した拡張機能が構成から除けばよいので、依頼では聞かずに断る。

##### 渡された構成の値

構成の値は展開せず、文字列の中の `${…}` をそのままアダプターへ送る（`candidate` の `literal`）。
アダプターの起動の方法は利用者の設定の値なので、`debug.continue` と同じく変数を展開する。
`${workspaceFolder}` は、操作中の client の作業ディレクトリの Git の根（Git の作業ツリーの外なら、その作業ディレクトリ）になる。
`${input:ID}` は、設定の `inputs` を使って利用者に聞く。

次の扱いは、設定の構成と同じである。

- 拡張機能が読む項目（`presentation`、`linux` など）を除いて送る（基本設計 6.4「構成の出どころと値の当て方」）
- `console` が `integratedTerminal` か `externalTerminal` なら、`internalConsole` に替えて送り、そのことを知らせる
- `connectFrom` のキーを持てば、アダプターを起動せずに、その接続先へ直接接続する

##### 後始末の間の依頼

すべてのセッションが終わりかけの間に依頼を受けたら、`debug.continue` と同じく後始末を早め、最後のセッションの後始末の後に始める（基本設計 6.4「後始末の間のデバッグの開始」）。
次のデバッグが既に後始末を待っていれば、断る。
`debug.continue` は同じ操作の打ち直しとみなして成功で答えるが、依頼の構成は、待っているデバッグの構成と違いうるためである。

#### 構成のファイル

設定の `configurationFiles` には、構成と `inputs` を書いた別のファイル（構成のファイル）のパスを並べる（FR-445、#722）。
処理は、`cmd/vi-imitation-ext-dap` の `conffiles.go` にある。
設定ファイルを公開の dotfiles で管理し、仕事用の構成だけを、別のリポジトリから symlink したファイルに置くために使う。

```jsonc
// 設定（本体の設定ファイルの extensions.settings.dap）
"configurationFiles": ["~/work-dotfiles/dap-configurations.jsonc"]

// ~/work-dotfiles/dap-configurations.jsonc
{
  "configurations": {
    "python": [
      {
        "name": "サービスを起動",
        "type": "python",
        "request": "launch",
        "module": "my_service",
        "console": "internalConsole",
        "resolveCommand": { "command": ["my-debug-tool", "resolve", "${file}"] }
      }
    ]
  },
  "inputs": [{ "id": "port", "type": "promptString", "default": "8000" }]
}
```

| 項目 | 扱い |
|---|---|
| パス | 絶対パスか、`~/` か `${userHome}/` で始まるパス |
| 書ける場所 | 利用者の設定 |
| 形式 | `configurations` と `inputs` だけを持つオブジェクトの JSONC |
| 読む時機 | デバッグを始めるたび |
| 構成の扱い | 利用者の設定の構成と同じ |
| `adapters` | 書けない。書くと、形が違うファイルとして扱う |
| 候補の並びと出どころ | 設定の `configurations` の後、1 組の設定の前。出どころは設定に書いたままのパス |
| 無いファイル | 読み飛ばし、拡張機能のログにだけ記録 |
| 通常のファイルでないもの | 開かずに、形の違うファイルとして扱う |
| 知らせの中身 | パス、誤りの位置、固定の文、項目の名前。ファイルの中の値は出さない |
| 不正なファイル | そのファイルの構成を候補に出さず、理由を通知 |
| symlink | たどって読む |

`configurationFiles` を書いても、1 組の設定の既定（`dlv dap`）は消えない。
消えるのは、`adapters` か `configurations` を書いたときである。
構成のファイルの構成のアダプターは設定の `adapters` に要るので、`configurationFiles` だけを書く設定は、ふつうは作らない。

##### パスと書ける場所

先頭の `~/` と `${userHome}` は、ホームディレクトリにする。
相対パスと、ほかの変数（`${env:…}`、`${workspaceFolder}` など）は設定の誤りにし、`initialize` を失敗させる。

`.vscode/launch.json` の `configurationFiles` は読まない。
構成のファイルの最上位には `configurations` と `inputs` しか書けないので、構成のファイルからほかのファイルを足すこともできない。

相対パスを受けない理由は、次のとおりである。

- 本体の設定ファイルの置き場は、拡張機能が受け取らない。`initialize` の `settings` は設定の値だけなので、基準にするには拡張機能 API を変える必要がある
- ワークスペース（`${workspaceFolder}`）か作業ディレクトリを基準にすると、開いたリポジトリの中のファイルが読まれうる

構成のファイルの構成は、`resolveCommand` で外部のコマンドを実行できる。
リポジトリの中のファイルを読むと、構成を選んだだけでコマンドを実行できることになる。
`.vscode/launch.json` の `resolveCommand` を断る理由（FR-282）と同じである。
dotfiles から symlink で置く使い方には、絶対パスと `~/` で足りる。

##### 形式と読む時機

構成のファイルは、`.vscode/launch.json` と同じく `hujson` で読む。
`configurations` は設定の `configurations` と、`inputs` は設定の `inputs` と同じ形である。
`split` も書ける。

デバッグを始めるたびに読み直すのは、`.vscode/launch.json` と同じである。
`debug.runLast` と `debug.restart` は、前回に値を決め終えた構成を使い、読み直さない。

##### 構成のファイルの構成の扱い

構成のファイルの構成には、`resolveCommand` を書ける。
`linux` の上書きは当てない。
`${workspaceFolder}` は、設定の構成と同じく Git の根である。
`${input:ID}` は、そのファイルの `inputs` を先に検索し、無ければ設定の `inputs` を検索する（`.vscode/launch.json` と同じ順）。
アダプターは、構成の `type` で設定の `adapters` から検索する。

構成のファイルに `adapters` を書いたときに黙って読み捨てると、書いた人が、その値が使われていると思う。
このため、形が違うファイルとして知らせる。

候補は、ファイルを書いた順に、その中の書いた順に並べる。
一覧では、`サービスを起動  (~/work-dotfiles/dap-configurations.jsonc)` のように出どころを出す。
パスは `~/`、`${userHome}/`、`/` で始まるので、`launch.json`、`設定`、`既定` と重ならない。

##### 読めないファイルの扱い

無いファイルを誤りにしないのは、同じ設定ファイルを、そのファイルが無い機械でも使うためである。
壊れた symlink も、無いファイルとして扱う。

通常のファイルでないものは、ディレクトリ、FIFO、デバイスである。
symlink の先が通常のファイルなら読む。
FIFO を開いて読むと、書き手が来るまで始める準備が終わらず、`debug.terminate` でも取り消せない。

不正なファイルは、次のどれかである。

- 読めない（権限）
- 通常のファイルでない
- JSONC として不正
- 形が違う（最上位がオブジェクトでない、`adapters` か定義していない項目がある、`configurations` と `inputs` の形が違う）

不正なファイルがあれば、始める前に、ファイルごとの理由を 1 つのメッセージにまとめて出す。
ほかに候補が残らなければ、「構成が無い」の代わりにそのメッセージを理由にして始めない。

残った候補が 1 つでも、すぐに始めずに一覧で選ばせる。
すぐに始めると、知らせに気付かないまま、意図と違う構成で始まりうるためである。
2026-12-18 に `make dist` の本体で、候補が 1 つのときにすぐに始める形を確かめた。
打ってから 0.4 秒後の画面には知らせが出ていたが、2 秒後の画面では「停止した」の知らせに替わっていた（`:messages` には残る）。

##### 知らせの中身

知らせに出すのは、次のものである。

- 設定に書いたままのパス
- JSONC の誤りの行と桁。桁は、行の頭からのバイトで数える
- ファイルの中身に由来しない固定の文（「JSONC として不正」など）
- 項目の名前（キー）

ファイルの中の値を出さないのは、構成の `env` に認証の情報を書きうるためである。
`hujson` の誤りの文は、読めなかった字句（不正なエスケープを含む文字列、引用符の無い値）をそのまま含むので、使わない。

##### `resolveCommand` の実行ファイルの場所

`resolveCommand` の実行ファイルは、設定の構成と同じ方法で探す。
作業ディレクトリはワークスペースの根で、構成のファイルのディレクトリからは探さない。
構成のファイルの近くに置いたスクリプトは、`${userHome}/` で書く。
`resolveCommand` の `command` の要素は、変数を展開するが、`~/` は展開しない。

##### 構成のファイルの確かめ

2026-12-18 に、`make dist` の本体を tmux で起動し、debugpy 1.8.20 の `debugpy-adapter` で次のとおり確かめた。
`configurationFiles` には、symlink で置いた構成のファイルと、無いファイルの 2 つを書いた。

- 一覧に、設定の構成と、構成のファイルの構成（出どころはそのパス）が並び、無いファイルについては何も出なかった
- 構成のファイルの構成を選ぶと、そのファイルの `inputs` の問いが出て、`resolveCommand` の外部のコマンドが返した `args` でデバッグ対象が起動し、ブレークポイントで止まった
- 設定の構成を選ぶと、設定の構成で始まった
- 構成のファイルを閉じ括弧の欠けた JSONC に書き換えて始めると、メッセージの行に理由が出て、設定の構成だけの一覧が開いた
