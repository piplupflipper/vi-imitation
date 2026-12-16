[基本設計](../basic-design.md) / 6. 標準の拡張機能 / 6.4 DAP（2/2）

#### #399 の DAP の拡張機能の範囲の外

- 行末の変数の値（FR-296）と REPL の補完（FR-297、FR-310）は第 2 弾（#399 の段 6）。REPL の補完のうち、本体の側（`console` の部品の補完の口。FR-297）は #427 で作った（1.4 の「#427 の入力の行の補完」）。DAP の拡張機能の側（FR-310）は #430 で作った（下の「#430 の REPL の補完」）
- `runInTerminal` は作らない（FR-288）。nvim-dap-view の `console` の区画の端末と、VS Code の `integratedTerminal` には当たるものを持たない
- `preLaunchTask` と `postDebugTask`（VS Code のタスク）と `compounds` は作らない（FR-281）
- データのブレークポイント、関数のブレークポイント、ログの出力点（`logMessage`）、ヒットの回数の条件（`hitCondition`）、メモリの表示、逆向きのステップ実行は、#399 の範囲に入れていない

#### #408 の設定の作り替え

#408 で、上の「設定の形」「アダプターのつなぎ方」「構成の出どころと値の当て方」「`.vscode/launch.json` の読み方」「外部のコマンドの取り決め」「変数」「開始の流れ」の 1〜7 と 10、「終了と切断」を実装した（`cmd/vi-imitation-ext-dap` の `config.go`、`launchjson.go`、`resolve.go`、`resolvecmd.go`、`transport.go`、`picker.go`）。
`inputs`（FR-298）と `ui`（FR-108、FR-277、FR-278）は、設定に書いても読み捨て、`${input:…}` は扱えない変数として始めずに知らせる（次の issue）。
`inputs` は #417 で実装した（下の「#417 の inputs」）。
`startDebugging`（FR-285）は、`initialize` で申し出ず、届いたら失敗で応答してログに書く（#412 で子のセッションを作り、この扱いをやめた）。
上の表に無い点は、次のとおりに決めた（どれも仮）。

- 構成の候補の一覧と `${pickProcess}` の一覧は、上の表のとおり `pane/open` の `center` と `closeOnSelect` の一覧で出す。`choice/ask` は番号のキーで選ぶ 9 つまでの問いなので、無視できる項目を続けるかの問いにだけ使う
- 設定の構成と今までの 1 組の設定の構成の `${workspaceFolder}` は、バッファのファイル（無ければ操作中の client の作業ディレクトリ）の Git の根（`ext/project` の `GitRoot`）にし、Git の作業ツリーの外なら作業ディレクトリにする（2026-11-25 にオーナーが認めた）
- `.vscode/launch.json` は、バッファのファイル（無ければ作業ディレクトリ）から親へたどって探し（`ext/project` の `Root` に `.vscode/launch.json` を目印に渡す）、Git の作業ツリーの中なら Git の根より上へはたどらない。ホームディレクトリの `.vscode` などを拾わないためである
- 構成に書いていない値（venv の python、`cwd`）は、`ext/project` で補わない（6.7 の「各拡張機能が `ext/project` に移るまでの通し方」のとおり、構成と `resolveCommand` で決める）
- `transport` を省いたアダプターは `stdio` にする。設定の形の誤り（知らない `transport`、文字列でない `command` など）は、今までどおり `initialize` を失敗させる
- 今までの 1 組の設定の構成は、`type` を `adapterID`（既定は `go`）にし、`type`、`request`、`name` もアダプターへ送る（dlv 1.27.2 で、送っても始まることを確かめた）。`program` と、アダプターの `cwd` を省いたときの補い（ファイルのディレクトリ）は、1 組の設定の構成にだけ当てる
- 無視できる項目の問いと `console` の置き換えは、`.vscode/launch.json` の構成に限らず、どの出どころの構成にも当てる。`linux` の上書きは `.vscode/launch.json` の構成だけに当て、`linux`、`windows`、`osx` のキーはどの構成からも除く
- `envFile` の相対パスは、`${workspaceFolder}` から解く
- `serverPort` の `host` は、アダプターに変数を含まない `host` を書けばそれ、無ければ `127.0.0.1` にする。`serverPort` のアダプターは接続を閉じても次の接続を待ち続けるので、`disconnect` の後に終わるのを待たずに止める
- 開始の準備（候補の一覧、問い、`${pickProcess}`、`resolveCommand`）の間は、もう一度の `debug.continue` と `debug.runLast` を断り、`debug.terminate` で取り消す（一覧を `view/close` で閉じ、外部のコマンドのプロセスグループへ SIGKILL を送る）
- `${workspaceFolder:名前}` のように引数を付けた変数は、扱えない変数にする。`${columnNumber}` は文字の数で数える。`${pickProcess}` の一覧からは拡張機能のプロセスを除き、コマンドラインを 200 文字で切る

PR #410 のレビュー（2026-11-25）を受けて、次のとおりに改めた。

- **アダプターの見張り**（必須 1）: Linux では、アダプターを直に起動せず、拡張機能の実行ファイルを見張りとして起動し（引数 `--vi-imitation-ext-dap-guard`）、見張りにアダプターを起動させる（`guard_linux.go`）。見張りは子の回収役（`PR_SET_CHILD_SUBREAPER`）になり、`SIGTERM`（拡張機能が SIGKILL で終わったときの `Pdeathsig` を含む）を受けたときと、アダプターが終わったときに、アダプターへ `SIGTERM` を送って 500 ミリ秒待ち、残った子孫（`/proc` の親のプロセス ID でたどる）へ `SIGKILL` を送る。vscode-js-debug の `dapDebugServer.js` は `SIGTERM` で終わるときにデバッグ対象の node を残すので、拡張機能が SIGKILL で終わるとデバッグ対象が孤児で残っていた。アダプターの子孫から抜け出したプロセス（`attach` の相手、二重の fork の後に別の回収役の下に入ったもの）は止めない。Linux 以外では見張りを使わず、今までどおり直に起動する（子孫は残りうる）
- **子のセッションを求められたとき**（必須 2）: アダプターから `startDebugging` が届いたら、失敗で応答し、「アダプター <名前> が子のセッション（startDebugging）を求めたが、まだ対応していないので、デバッグを終える」をメッセージの行に出して、終え方の表のとおりに終える（FR-285 の issue まで。#412 で子のセッションを作り、この扱いをやめた）
- **`${pickProcess}` の型**（必須 3）: 構成の値の全体が `${pickProcess}` だけの文字列なら、展開した値（プロセス ID）を数（JSON の数）にして送る。6.7 の展開の口の「文字列の全体が 1 つの変数でも、展開した結果は文字列で、数にしない」の例外で、展開の口は変えずに DAP の拡張機能が展開の後に直す。dlv 1.27.2 の `attach` は `processId` を数でしか受けない（`service/dap/types.go` の `ProcessID int`。レビューで確かめた）。オーナーの nvim の `dap.utils.pick_process` も数を返す。ほかの文字と混ざった値（`"pid ${pickProcess}"`）は文字列のままにする。VS Code の `${command:pickProcess}` の値がアダプターへどの型で届くかは確かめていない。`${input:…}` を数に直すかは 10 章の未決に残す（#417 で、数に直さないことにして未決を閉じた。下の「#417 の inputs」の値の型）
- **外部のコマンドの待ち**（必須 4）: 外部のコマンドが、標準出力の書き込み口を持ったままの子プロセスを、プロセスグループの外（`setsid`）に残しても、コマンドが終わった（か止めた）後 500 ミリ秒で読むのを打ち切る（`exec.Cmd` の `WaitDelay`）。0 で終わっていれば、それまでに読んだ出力を使い、その旨をログに書く
- **外部のコマンドの値の中の `${…}`**（推奨 1）: 展開し直さずに文字のまま送る（上の「つなぐ段階」と 6.7 の取り決めどおり）。構成に残ったときに誤りにするのは `${port}` と `${clientAddr}` だけにした
- **外部のコマンドの失敗の知らせ**（推奨 2）: コマンドの名前を実行ファイルの最後の名前にし、標準エラー出力の要旨を文の前に置く（メッセージの行は画面の幅で切れるため）。コマンドの全体と失敗の全文はログに書く
- **`serverPort` のポートの取り合い**（推奨 4）: 決めたポートを別のプロセスに先に取られてアダプターが待ち受ける前に終わったら、ポートを選び直して 1 回だけ起動し直す。別のプロセスが先に待ち受けていて、そこへ繋がってしまう場合は防げない（ソケットのパスを渡す形は、vscode-js-debug が子のセッションの接続もそのパスで受けるかを確かめてから、子のセッションの issue で決める）
- **既に動いている dlv への `attach` の終え方**（推奨 3）: `attach` のセッションを終えるときは、`disconnect` の前に、置いたブレークポイントを空の `setBreakpoints` で外し、止まっていれば `continue` を送る。`disconnect` の `suspendDebuggee` は false で明示する。DAP の仕様の `DisconnectArguments.suspendDebuggee` は「If unspecified, the debuggee should resume execution」だが、dlv 1.27.2 の `--accept-multiclient` のサーバーは、切断の後もデバッグ対象を止まったまま残し（`service/dap/server.go` の `onDisconnectRequest`。レビューで確かめた）、ブレークポイントも残すので、続けても次のブレークポイントでまた止まった（2026-11-25 に、`dlv exec --headless --accept-multiclient --continue` で確かめた）
- **一覧の知らせの溜め置き**（推奨 6）: 応答を待っている `pane/open` があるときだけ、受け口の無い部品の知らせを溜め、待つものが無くなったら捨てる

PR #410 の再レビュー（2026-11-25）を受けて、次のとおりに改めた。

- **制御端末の無いセッション**（必須 A）: Linux では、見張りと外部のコマンドを `Setsid` で起動し、本体と別の、制御端末を持たないセッションにする（`Pdeathsig` は今までどおり付ける）。端末多重化ソフトの外では、拡張機能は本体と同じセッションにいて本体の端末を制御端末に持つので、debugpy 1.8.22 のランチャー（`launcher/debuggee.py`）が `/dev/tty` を開いて `os.tcsetpgrp` でデバッグ対象を端末の前面にし、本体が次のキーで止められていた。直した後、pty の上の対話シェルから本体を直に起動して（端末多重化ソフトの外）、debugpy、dlv、vscode-js-debug の `launch` で本体が止められないことと、`debug.terminate`、拡張機能への SIGKILL、`:qa!` の後に何も残らないことを確かめた。2026-11-25 のオーナーの裁定で、デバッグの機能は端末多重化ソフトの中で使う前提とし、外での振る舞いはこの直しの範囲で扱う
- **外部のコマンドの `type` と `request`**（推奨 C へのオーケストレータの決め）: 出力の `configuration.type` は、アダプターを差し替えることになるので扱えない項目として始めない。`configuration.request` は置き換えられ、置き換えた値で `launch` か `attach` か（送る request と終え方）を決める

2026-11-25 に、実物のアダプターで次のとおり確かめた（拡張機能を本体の役のテストから動かした。dlv の `launch` は `make dist` の本体を tmux で起動した画面でも確かめた）。

| アダプターと版 | つなぎ方 | `request` | 止まったか |
|---|---|---|---|
| dlv 1.27.2 | `clientSocket`（設定の構成と、今までの 1 組の設定） | `launch` | 止まった。ステップ実行と出力も出た |
| debugpy 1.8.22 の `debugpy-adapter` | `stdio` | `launch`（`console` が `internalConsole`、`integratedTerminal`、省いた） | 3 つとも止まった |
| debugpy 1.8.22 の `python -m debugpy --listen` | `connectFrom`（`connect` の `port` は文字列） | `attach` | 止まった。`disconnect` の後もデバッグ対象は動き続けた |
| vscode-js-debug（`dapDebugServer.js`。版は置き場に無く未確認） | `serverPort` | `launch` | 止まらなかった。`launch` は成り立ち、node がデバッグ対象を起動したが、アダプターが `startDebugging`（`request` が `launch`、`configuration` に `type`、`name`、`__pendingTargetId`）を送り、子のセッションが無いので止まらない。`supportsStartDebuggingRequest` を申し出なくても送ってきた。レビューの後は、そのことを知らせて終える。デバッグ対象の node が動いている間に拡張機能へ SIGKILL を送り、アダプターと node が残らないことを `ps` で確かめた |
| dlv 1.27.2（`dlv exec --headless --accept-multiclient --continue`） | `server` | `attach`（`mode` が `remote`） | 止まった。終えた後もデバッグ対象は動き続けた（出力が増え続けた） |

上の `console` の行の「省いたときも `runInTerminal` を求めて始めない」という見込み（debugpy 1.8.20 のソースを読んだもの）は、debugpy 1.8.22 では当たらなかった（`console` を省いても始まり、出力も `output` の event で届いた）。
同梱の設定の例は、版に依らないよう `console` を `internalConsole` と書いたままにした。

#### #412 の複数のセッション

#412 で、上の「セッションと状態の分離」と「capabilities に応じた操作」と、遅れた応答を捨てる取り決め（世代の番号）を実装した（`cmd/vi-imitation-ext-dap` の `session.go`、`debugger.go`、`transport.go` の `spawnChild`）。
上の表に無い点は、次のとおりに決めた（どれも仮）。

- **状態の置き場**: 動いているセッションを `debugger.sessions`（始めた順）に、今のセッションを `debugger.cur` に持つ。止まっているか、選んでいるスレッドとフレーム、実行位置、setBreakpoints を送り始めたか、子のセッションの一覧は `session` に持ち、`debugger.mu` で守る。最上位のセッションは一度に 1 つで、デバッグ中かは `sessions` が空でないかで決める
- **今のセッションの決め方**（PR #414 のレビューの必須 1）: 最初は「最後に止まったセッション」にしていたが、今のセッションが動き出すと、ほかに止まっているセッション（debugpy の `subprocess.Popen` の子と親、`multiprocessing.Pool(2)` の 2 つのワーカー）へ続行が届かず、`debug.terminate` でしか抜けられなかった。nvim-dap（コミット cfa2d58f4537aca6ca83e2de1a0d9f1491121264）の `lua/dap.lua` の `listeners.after.event_stopped['dap.sessions']`（今のセッションが止まっていなければ、止まったセッションを今のセッションにする）と `first_stopped_session`（続行とステップ実行は、今のセッションが止まっていなければ止まっているセッションへ）に合わせた。止まっているセッションへ替えて送るときは、そのことをメッセージの行に出す。再生中（`sync`）の操作が待っていないセッションが止まったときも、今のセッションを替えない
- **今のセッションの選び直し**: 今のセッションが終わったら、止まっているセッション（始めた順）、終わったセッションの親、最初のセッションの順に選ぶ。後の issue のデバッグのペインのために、選択を引く口（`currentSelection`）と、選び直す口（`selectSession`、`selectThread`、`selectFrame`）と、変わり目を知らせる口（`onSelect`）を置いた。どれも世代を進める
- **スレッドの ID**: vscode-js-debug はスレッドの ID に 0 を使うので、0 を未知の印にせず、未知かどうかを別に持つ
- **実行位置の印**: 止まっているセッションごとに付け、同じ行の印は 1 つにする。セッションが続けたか終わったときは、そのセッションの印だけを消す。止まったときのメッセージには、セッションが 2 つ以上あればセッションの名前を添える
- **ブレークポイントの検証の印**: セッションごとに setBreakpoints の応答を覚え、どれかのセッションが検証できたものを `breakpoint`、どのセッションも検証できなかったものを `breakpointUnverified` にする。行は、始めた順に、検証できた応答の行を採る。vscode-js-debug は、親のセッションでも子のセッションでも、応答では `verified` を false にする。子のセッションの `launch` は、後から `breakpoint` の event（`reason` が `changed`）で検証を知らせ、`attach` は知らせずに、止まったときの `stopped` の `hitBreakpointIds` で止まったブレークポイントを示す。このため、どちらでも検証できたものにする。送った数と合わない応答（vscode-js-debug の子が、2 回目の `initialized` の後に送り直した setBreakpoints へ返す空の列）は、印に使わない。すべてのセッションが終わったら、今までどおり未検証に戻す
- **2 回目の `initialized`**: ブレークポイントと `configurationDone` を送り直す。dlv 1.27.2 は `restart` の後に `initialized` を送り（`service/dap/server.go` の `onRestartRequest`）、送り直さないと止まらなかった。vscode-js-debug 1.117.0 の子のセッションも、`attach` と `launch` の応答の後に 2 回目の `initialized` を送る
- **`startDebugging` への応答**: 子のセッションの接続ができたら受け付けたことを、つなげなかったとき、引数が誤っているとき、親が終わるところのときは失敗を応答する（nvim-dap の `start_debugging` も、接続か起動ができた後に応答する）
- **子の構成**: `configuration` をそのまま送り、`request` のキーを足さない。nvim-dap（コミット cfa2d58f4537aca6ca83e2de1a0d9f1491121264）の `start_debugging` は `config.request = body.request` と足すが、vscode-js-debug 1.117.0 と debugpy 1.8.22 は足さずに始まった。名前は `configuration` の `name`（無ければ親の名前）、アダプターの表の名前と `adapterID` は親と同じにする
- **`serverPort` のアダプター**: 親と子で 1 つのプロセスを使い、最後の使い手が抜けたときに止める（`adapterProc` の使い手の数）
- **親の終わり**: `debug.terminate` に加えて、親のアダプターが `terminated` を送ったときと、親の接続が切れたときも、子を先に終える
- **子の終わりの知らせ**: 子のセッションが終わったことはログにだけ書き、アダプターが異常終了したときだけメッセージの行に出す（debugpy は子のプロセスごとに子のセッションを作るので、終わるたびに出すと多い）
- **再生中（`sync`）の操作**: 続行、ステップ実行、一時停止は、送ったセッションだけの次の停止か、そのセッションの終わりで応答する。開始と `restart` は、最上位のセッションとその子孫の次の停止で応答する（vscode-js-debug の開始は、子のセッションの最初の停止で応答する）。待っていないセッションが止まっても、カーソルを移さない
- **一度も止まる前の一時停止**（PR #414 のレビューの推奨 1）: 今のセッションがスレッドを選んでいなければ、今のセッション、後に始めたセッションの順に `threads` を問い合わせ、スレッドを持つ最初のセッションへ送る。どのセッションにもスレッドが無ければ、そのことをメッセージの行に出す
- **条件付きのブレークポイント（FR-286）**: アダプターが `supportsConditionalBreakpoints` を持たなければ、条件付きのものを送らず（置かず）、セッションごとに 1 回メッセージの行に出す。送らなかったものは、そのセッションでは検証できなかったものとして印を付ける（PR #414 のレビューの裁定要 2 へのオーケストレータの決め）。nvim-dap は、`notify_if_missing_capability`（`lua/dap/session.lua`）で知らせるだけで、条件ごと送る。条件を外して置くと、ループの中の条件付きのブレークポイントが毎回止まるので、置かない方を採った
- **後から届いた失敗の応答**（PR #414 のレビューの推奨 3）: 待ち終えた request への失敗の応答を捨てずに、メッセージの行に出す。dlv 1.27.2 の `onRestartRequest` は、`restart` に成功の応答を送った後にビルドや起動に失敗すると、同じ `request_seq` へ失敗の応答（「Failed to restart」）を送る。dlv はその後に `terminated` を送り、失敗の知らせがすぐ「デバッグを終了した」で上書きされて読めなかったので、終わりの知らせに理由を添える（PR #414 の再レビューの推奨 B）。同じく、続行とステップ実行を止まっているほかのセッションへ替えて送ったことは、そのセッションの次の停止の知らせに添える
- **`debug.restart`（FR-286）**: 最上位のセッションのアダプターが `supportsRestartRequest` を持てば、そのセッションへ、前回の構成を `arguments` にした `restart` を送る。2026-11-25 の手元の版では、dlv 1.27.2 と vscode-js-debug 1.117.0 が持ち、debugpy 1.8.22 は持たなかった。vscode-js-debug は、`restart` の後に古い子のセッションを終え、新しい子のセッションを求めた
- **遅れた応答（FR-287）**: 世代を進めるのは、止まった、`continued`、続行とステップ実行と一時停止を送る直前、セッションかスレッドかフレームの選び直し、`restart` を送る直前である。今の拡張機能が送るのは `stackTrace` だけなので、これを世代つきの呼び出し（`session.callGen`）で送る。`scopes`、`variables`、`evaluate` と変数の参照（FR-302、FR-305）は、区画の issue が同じ呼び出しで送る。PR #414 のレビューの必須 2 を受けて、この PR で作っていない振る舞いを FR-302〜FR-305 に分けた
- **出力の写し**: セッションごとに `server.TextLog` に足す。今は部品に結びつけず、`output/append` の `dap` の欄にも今までどおり書き足す（出力の区画の issue で、区画に結びつける）
- **vscode-js-debug の `processId` の `attach`**: PR #410 の再レビューの推奨 A の「プロセスへ attach（選ぶ）」が `connection closed` で失敗する件は、子のセッションに依らない。手元の vscode-js-debug 1.117.0 の `dapDebugServer.js` は `attach` の `processId` を読まず（ソースに `processId` を読む処理が無く、SIGUSR1 を送る処理も無い）、既定の `localhost:9229` へ繋ごうとして「Could not connect to debug target at http://localhost:9229: Could not find any debuggable target」で `attach` を断った（2026-11-25 に、`--inspect` を付けずに起動した node へ `processId` で `attach` して確かめた）。VS Code では、`processId` から inspector を開かせる処理を VS Code の拡張機能の側が持つと見ている（確かめていない）。拡張機能は、アダプターごとの処理を足さず、同梱の設定の例からこの構成を除き、`kill -USR1` で inspector を開かせてから `port` で `attach` する手順を使い方に書いた

vscode-js-debug の版は、`dapDebugServer.js` の置き場には無いが、`launch` の後にアダプターが送る `output`（`category` が `telemetry`）の `adapterVersion` が 1.117.0 だった。

2026-11-25 に、`make dist` の本体を tmux の独自のサーバーで起動し、次のとおり確かめた（vscode-js-debug、debugpy、dlv は、拡張機能を本体の役のテストから動かしても確かめた）。

| アダプターと版 | つなぎ方 | 場面 | 結果 |
|---|---|---|---|
| vscode-js-debug 1.117.0（node 26.1.0） | `serverPort` | JavaScript の `launch` | 子のセッションで止まり、ステップ実行、続行、`debug.restart`（`restart` を送った）、`debug.terminate` ができた。終えた後に、アダプターとデバッグ対象は残らなかった |
| 同上（tsx 4.23.0） | `serverPort` | TypeScript の `launch`（`runtimeExecutable` が tsx） | 子のセッションが 2 段（tsx と、その子の node）で作られ、孫のセッションで止まった。ステップ実行、続行、`debug.terminate` ができ、何も残らなかった |
| 同上 | `serverPort` | `node --inspect` で動いているプロセスの `port` への `attach` | 子のセッションで止まり、ステップ実行ができた。`debug.terminate` の後も、プロセスは動き続けた |
| 同上 | `serverPort` | `processId` の `attach` | 始まらない（上の「`processId` の `attach`」） |
| debugpy 1.8.22 | `stdio`、子は `connectFrom` | `subprocess` で Python の子のプロセスを起こす `launch` | 親のブレークポイントで止まり、続けると、子のプロセスのブレークポイントで、子のセッション（`Subprocess <PID>`）が止まった。子を続けると子のセッションだけが終わり、親は最後まで動いた。子が止まっている間の `debug.terminate` で、親と子のプロセスとアダプターは残らなかった。`debug.restart` は、終えてから始め直した |
| dlv 1.27.2 | `clientSocket` | Go の `launch` | 止まり、ステップ実行ができた。`debug.restart` は `restart` を送り、ビルドし直して同じブレークポイントで止まった。`debug.terminate` の後に何も残らなかった |

拡張機能への SIGKILL（拡張機能のプロセスグループへ）は、vscode-js-debug の `launch` で止まっている間と、debugpy の子のセッションが止まっている間に送り、どちらもアダプターとデバッグ対象（debugpy は親と子のプロセス）が残らなかった。
本体の `:qa!` は、vscode-js-debug の `launch` で止まっている間に打ち、何も残らなかった。

#### #417 の inputs

#417 で、上の「`.vscode/launch.json` の読み方」の `inputs` の行（FR-298）と、答えを分ける `split`（FR-307）を実装した（`cmd/vi-imitation-ext-dap` の `inputs.go`）。
VS Code の文書「Variables reference」（https://code.visualstudio.com/docs/reference/variables-reference）の「Input variables」と「Details of variable substitution」を、2026-11-25 に読み直して合わせた。
拡張機能の `minAPIVersion` は、`input/ask` の版の 0.21.0 に上げた。
上の表に無い点は、次のとおりに決めた（どれも仮）。

- **置き場**: `.vscode/launch.json` の `inputs` と、設定の `inputs`（上の「設定の形」）。`.vscode/launch.json` の構成は、その `launch.json` の `inputs` を先に引き、無ければ設定の `inputs` を引く。設定の構成と今までの 1 組の設定の構成は、設定の `inputs` だけを引く（ほかのワークスペースの `launch.json` を引かないため）。同じ表の中に同じ `id` が 2 つあれば、後のものを使う（VS Code の `baseConfigurationResolverService.ts` の `showUserInput` が `inputInfos.filter(item => item.id === variable).pop()` で後のものを使うのに合わせた。PR #418 のレビューの推奨 3）
- **アダプターの起動の方法の `${input:ID}`**: 設定の `inputs` だけを引く（アダプターの起動の方法は利用者の設定だけが決める、という #399 の決めに合わせた。PR #418 のレビューの推奨 7）。構成とアダプターの起動の方法は 1 回の展開で、同じ変数は 1 回だけ評価するので、`.vscode/launch.json` の構成を選んだときに、アダプターの起動の方法の `${input:ID}` の `ID` が `launch.json` の `inputs` にもあれば、どちらの項目で聞くかを決められないので、何も聞かずに知らせて始めない（`inputAsker.checkAdapter`）
- **形の誤り**: 表を作れない誤り（`inputs` が配列でない、要素がオブジェクトでない、`id` が空でない文字列でない）は、設定なら `initialize` を失敗させ、`.vscode/launch.json` なら読めない `launch.json` として扱う（上の表の「形式」）。ほかの形の誤り（`type` が文字列でない、`options` が配列でない、`default` が文字列でない など）は、その `ID` の `${input:…}` を使ったときに、扱えない変数として何も聞かずに知らせる。`pickString` で `options` が無いもの、`default` が `options` の値に無いもの（文書の「It must be one of the option values.」）、改行を含む `promptString` の `default` も同じにする
- **聞く順**: 文書の「Details of variable substitution」は、すべての変数を評価してから置き換えると書くが、評価の順を書いていない（「makes substitution robust against evaluation order」）。VS Code の実装は、構成を書いた順（`Object.entries` の順）にたどって変数を集め、出てきた順に 1 つずつ聞く（PR #418 のレビューの推奨 2 が、コミット 0c93ff4ee96b5f522506fb4aa707cef06b3a2c3c の `configurationResolverExpression.ts` と `baseConfigurationResolverService.ts` の `resolveWithInteraction` を読んだもの）。これに合わせ、展開の前に、利用者に聞く変数（`${input:ID}` と `${pickProcess}`）を、構成に書いた順に聞いて覚え、展開ではその答えを使う。展開の口（6.7）の評価の順は値のキーの辞書順で、JSON を `map` に読むと書いた順が失われるので、設定と `.vscode/launch.json` の構成を読む前の文字列から、変数の書かれた順を取っておく（`writtenVars`）。構成に無いもの（アダプターの起動の方法にだけ書いたもの）は、その後に聞く。取り消したら残りを聞かない。最初の実装は `inputs` の表の順に聞いていたが、VS Code と違うので改めた
- **問いの文**: `description`（無ければ `id`）の末尾に `:` と空白を足したもの。`description` の改行は空白にする。`choice/ask` の題には末尾の空白を付けない
- **`pickString`**: `default` の選択肢を先頭に置き、9 つまでは `choice/ask` で、10 から上は中央のポップアップの一覧（構成の候補と同じ `pick`）で選ばせる。`choice/ask` は番号のキーで選ぶ問いで、10 個目から上は数だけを出すため（6.7）。選択肢の文は、`label` と `value` が違えば `label: value`（文書の「The dropdown will display label: value.」）、同じか `label` が無ければ `value`
- **空の答え**: 空の文字列のまま使う。文書の `default` の説明（「default value that will be used if the user doesn't enter something else」）は、`input/ask` では初めの中身にしているので、利用者が消して確定した空は空にする
- **取り消し**: `input/ask` と `choice/ask` の取り消し、一覧を閉じたこと、聞いている間の `debug.terminate`（準備の `ctx` を取り消す）は、どれも「デバッグの開始を取り消した」にして始めない
- **前回の答え**: `debug.runLast`、`debug.restart`、再生中（`sync`）の開始は、答えを当て終えた構成（`runSpec`）を使うので聞かない（上の「構成の出どころと値の当て方」の末尾の取り決めのまま）
- **外部のコマンドの値**: `resolveCommand` が返した値の中の `${input:…}` は、展開し直さない取り決め（6.7）のまま、聞かずに文字のまま送る
- **値の型**: 答えは文字列のまま送り、数に直さない。オーナーの使い方で数の要る項目は、文字列のままで通った（6.7 の「設定の文字列の変数の展開」の数に直すかの節と、10 章の未決を閉じた。PR #418 のレビューの推奨 6）
  - debugpy 1.8.22 は、`port` を `int` として読むときに、文字列を `int()` で数に直す（`debugpy/common/json.py` の `_converter` と `of_type`。PR #418 のレビューで読んだ）
  - `connectFrom` で直に繋ぐ debugpy の `connect.port` は、拡張機能が数として読める文字列を受ける（#417 の実物の確かめで、`"5689"` で繋がった）
  - vscode-js-debug の `attach` の `"port": "${input:nodePort}"`（文字列の `"9229"`）は、`node --inspect` のプロセスに繋がって止まった（PR #418 のレビューの実物の確かめ。版は 6.4 の「#412 の複数のセッション」の 1.117.0）

**答えを空白で分けて複数の引数にする書き方（FR-307）**

オーナーの nvim は、引数を `vim.split(vim.fn.input("Args: "), " ", { trimempty = true })` で聞き、答えを空白で分けた列を `args` にしている。
VS Code の文書は「Variable substitution replaces a variable with its string value. It doesn't add quotes or split the result on spaces.」と書き、`launch.json` に 1 つの答えを複数の要素に分ける書き方は無い。
debugpy 1.8.22 は、`args` が 1 つの文字列ならシェルで分けるが、`console` が `internalConsole` のときは「Shell expansion in "args" is not available for "console":"internalConsole"」で断る（`adapter/clients.py` の `launch_request`。2026-11-25 に手元のソースで読んだ）。拡張機能は `console` を `internalConsole` にして送る（FR-288）ので、この形は使えない。
このため、利用者の設定の `inputs` の項目に、VS Code に無い真偽の項目 `split` を足した。
PR #418 のレビューの裁定要 1 は、`split` を `launch.json` にも書ける形（A）、利用者の設定にだけ書ける形（B）、文字列の `args` をシェルの規則で分ける形（C）を挙げた。オーケストレータが B に決めた（オーナーには知らせ、違う形を望めば別の issue で替える）。

- `split` が真の項目を指す `${input:ID}` が、配列の要素の全体なら、展開の後に、その要素を、答えを ASCII の空白（U+0020）とその連続で分けた複数の要素に置き換える。空の答えと空白だけの答えは要素を作らない（nvim の `trimempty` と同じ）。全角の空白（U+3000）とタブでは分けない。引用符とエスケープは解かない（`"a b"` は `"a` と `b"` になる）。オーナーの nvim の `vim.split(…, " ")` も ASCII の空白でしか分けないのに合わせた（PR #418 のレビューの推奨 5。最初の実装は Go の `strings.Fields` で、全角の空白でも分けていた）
- 配列の要素でない所と、ほかの文字と混ざった所（`"--x=${input:args}"`）は、答えを 1 つの文字列のまま入れる
- `.vscode/launch.json` の `inputs` の `split` は、扱えない項目にし、その項目の `${input:…}` を使う構成を選んだら、何も聞かずに知らせて始めない（`errSplitInLaunchJSON`）。VS Code の `inputs` の JSON スキーマは、`promptString`、`pickString`、`command` のどれにも `additionalProperties: false` を付けている（コミット 0c93ff4ee96b5f522506fb4aa707cef06b3a2c3c の `src/vs/workbench/services/configurationResolver/common/configurationResolverSchema.ts`。2026-11-25 に読んだ）。このため、`split` を書いた `launch.json` を VS Code で開くと、スキーマの警告が出る見込みである（画面では確かめていない）。実行では、`showUserInput` が `type`、`description`、`default`、`password`、`options` だけを読むので、読み捨てて答えを 1 つの引数にする見込みである（ソースを読んでの推測で、実行はしていない）。他人と共有する `launch.json` に、VS Code のスキーマに合わない項目を持ち込まないため、利用者の設定にだけ書けるようにした
- `pytest -k` の式のように空白を含みうる答えは、`split` を付けずに `"-k", "${input:pytestK}"` と 2 つの要素に書く。空の答えは `-k ""` になる

2026-11-25 に、`make dist` の本体を tmux の独自のサーバーで起動し、debugpy 1.8.22 と pytest 9.2.0 で、同梱の設定の例と同じ構成を次のとおり確かめた。

| 構成 | 答え | 結果 |
|---|---|---|
| 今のファイルを実行（引数を聞く） | `foo  bar baz` | `sys.argv[1:]` が `['foo', 'bar', 'baz']` になり、ブレークポイントで止まった。`debug.runLast` は聞かずに同じ引数で始めた |
| pytest の `-k` を聞く | `beta and not alpha` | 1 つのテストだけを選んで、そのテストのブレークポイントで止まった |
| 同上 | 空 | 2 つのテストを選び、最初のテストのブレークポイントで止まった（`-k ""` はどのテストも選ぶ） |
| モジュールを実行 | `pkg.worker` と `a b` | 相対の import を持つモジュールが `-m` で動き、引数が `['a', 'b']` になった |
| debugpy へ attach（ポートを聞く） | `5689`（既定の `5678` を消して打った）と `remoteRoot` | `python -m debugpy --listen 127.0.0.1:5689` で動くプロセスへ、文字列のポートで直に繋いで止まった。`debug.terminate` の後もプロセスは動き続けた |

問いを `<Esc>` と `<C-c>` で取り消すと、「デバッグの開始を取り消した」が出て、アダプターは起動しなかった。
問いを出している間に打った `<leader>dt` は、問いの入力の文字になり、デバッグの操作にはならなかった（問いの入力はキーマップを通さない。1.4）。
聞いている間の `debug.terminate` で始めないことは、本体の役のテストで確かめた（画面では、問いの間に操作を呼ぶ手段が無い）。

PR #418 のレビュー（推奨 1）で、2 つの問いが続く構成で、1 つ目の答えと 2 つ目の問いの間に本体へ届いたキーが、ふつうのキーとして処理されることが分かった。
2 行を 1 回で貼り付けると、2 つ目の行の `a` がノーマルモードの追記として効いてバッファを書き換え、2 つ目の問いはその後に出た。
別のペインで問いを待たせていた `<leader>dt` も、1 つ目に答えた直後に処理された。
拡張機能は、1 つ目の答えを受けてすぐに 2 つ目の問いを送るが、その往復の間に本体がキーを処理する。
問いをまとめて先に送って本体の問いの列に並べる形は、送る順を `ext/server` の口で保てず、一覧（`pane/open`）の問いとも混ぜられないので採らなかった。
本体の側の扱い（拡張機能の問いが続く間のキーを、FR-275 の「問いに向けて打ち続けたキーでバッファを編集しない」の考え方で扱うか）を、別の issue で決める。

#### #421 のペイン

#421 で、上の「区画」と「表示の更新と、表示を閉じた後の中身」のうち、スコープ、スレッド、ブレークポイント、出力の区画と、`debug.toggleUI`、設定の `ui` を実装した（`cmd/vi-imitation-ext-dap` の `pane.go`、`paneviews.go`）。
ウォッチ式、例外、REPL の区画は、並びには入れ、中身を「まだ作っていない」と書いたテキストの子にした（#424 で中身に置き換えた。下の「#424 のウォッチ式、REPL、例外」）。
拡張機能の `minAPIVersion` は、切り替えの部品の版の 0.23.0 に上げた（FR-306）。
デバッグ対象の出力は、`output/append` の `dap` の欄へ書くのをやめ、セッションごとの写し（`server.TextLog`）にだけ足す。
上の表に無い点は、次のとおりに決めた（どれも仮）。

- **処理の置き場**: ペインの処理は 1 つの goroutine（`pane.run`）が、積んだ操作を順に行う。本体の部品の知らせと、デバッグの goroutine の変わり目（止まった、`continued`、続行とステップ実行と一時停止の送信、`restart` の送信、セッションの増減、選び直し、ブレークポイントの変化）は、操作を積むか、区画に作り直しの印を付けるだけで待たない（PR #414 の未確認事項に並べた表示のための知らせ）。印は、積んだ操作をすべて行った後にまとめて作り直すので、続けてステップ実行したときは最後の状態だけを作る。`scopes`、`variables`、`stackTrace`、`threads` の応答待ちはこの goroutine で行い、ステップ実行の request の送信と、`ext/server` のメッセージの処理を待たせない
- **止まったときの順（PR #423 のレビューの必須 1）**: 止まったときの作り直しの印は、`stopped` の event を受けたとき（`markStopped`）でなく、止まった位置を出すための `stackTrace`（`levels` 1）を送り、実行位置の印を付け、カーソルを移した（`editor/open` か再生の応答）後（`showStopped` と `stoppedWithoutSource`）に付ける。アダプターは request を順に処理するので、印を先に付けると、ペインの読み込み（`threads`、区画の `stackTrace`、`scopes`、`variables`）が止まった位置の `stackTrace` より先にアダプターへ届き、カーソルの移動が遅れていた（2026-11-25 に、アダプターへ送った request の順と時刻を記録して確かめた）。動いている間は、区画の作り直しで request を送らない。読む前と読んだ後に世代を確かめ、進んでいたら残りを読まずに打ち切る。止まってから止まった位置を出し終えるまで（セッションの `stopGen`）は、ほかの変わり目の印が付いても、スレッドとスコープの区画を読まない
- **開始と動いている間のスレッド（PR #423 の再レビューの必須 1）**: 開始が成り立った（`launch` か `attach` の応答を受けた）ときに、スレッドとスコープの区画に印を付ける。止まらずに動き続けるセッション（ブレークポイントを置かずに始めた、動いているサーバーへ `attach` した）でも、繋がったことと、スレッドが分かる。子のセッションも同じである。スレッドの一覧は、まだ読んでいなければその 1 回だけ `threads` で読み、その後は止まるまで、`thread` の event（`started` と `exited`）で足し引きする（名前は event に無いので、次に止まって読み直すまで `スレッド <ID>` と出す）。nvim-dap（コミット cfa2d58f4537aca6ca83e2de1a0d9f1491121264）の `lua/dap/session.lua` の `event_thread` も、`exited` で表から外し、知らないスレッドは名前を `Unknown` にして足す
- **作り直す区画**: 開いているときに、選んでいる区画と、スレッドとブレークポイントの区画を作り直す（#424 で、どの区画も選んでいるときだけ作り直すことにした。下の「#424 のウォッチ式、REPL、例外」）。見えていないスコープの区画は印だけを残し、`view/childSelect` で選ばれたときに作る。閉じている間は何も作らず、開いたときに作る。作っている間に世代が進んだら、作ったものを送らずに作り直す
- **動いている間の区画（PR #423 のレビューの必須 2）**: スコープとスレッドの区画は、動いている間は前の中身を残し、先頭に `動いている（止まったら読み直す）` の項目を足す。止まったら、同じ項目の ID で作り直すので、本体はカーソルの項目（`view/update` の、前にカーソルのあった項目を追う規則）と木の開閉を保つ。フレームの項目の ID は、フレームの ID（アダプターが止まるたびに振り直す）でなく、スタックの中の位置で作る。nvim-dap-view も、続けたときにスコープの区画を描き直さない（`lua/dap-view/listeners.lua`）
- **終わりかけのセッション（#668）**: debugpy 1.8.22 のアダプターは `disconnect` に応答した後も自分では終わらず、後始末（`sessionEnded`）は `timeouts.stop`（5 秒）まで待つ。その間も区画に「動いている」と前の停止の中身が残らないよう、セッションに終わりかけの印（`ending`）を置く
  - 立つとき: `exited` か `terminated` の event を受けたとき、`stop` を始めたとき（`debug.terminate`、`debug.restart` の終え直し、親のセッションの終わり、拡張機能の終わり）
  - 下りるとき: `exited` の後に、restart で動き直した（2 回目の `initialized` か `stopped` を受けた）とき。`terminated` を受けた後と `stop` の途中では下ろさない。立ったまま、後始末でセッションごと外れる
  - 区画: 立てたときにスレッド、スコープ、ウォッチ式の区画に作り直しの印を付ける。区画の写し（`snapshot`）は終わりかけのセッションを含めないので、すべてが終わりかけなら「デバッグは終わった」、子だけなら残ったセッションの中身になる。動き出した直後の待ち（`runningHold`）も、終わりかけのセッションを数えない
  - 今のセッション: 終わりかけのセッションが今のセッションなら、上の「今のセッションの選び直し」と同じ規則で、終わりかけでないセッションから選び直し、`onSelect` で知らせる（出力と例外の区画も作り直す）。出すセッションと送り先を分けない（下の「フレームを選ぶ」の案 A。PR #673 のレビューの推奨 1）。終わりかけでないセッションが無ければ替えない。続行とステップ実行の送り先を止まっているセッションへ替えるとき（`targetLocked`）も、終わりかけのセッションは選ばない
  - REPL と補完: 区画の写しを使うので、終わりかけのセッションへ `evaluate` と `completions` を送らない。終わりかけのセッションしか無ければ、REPL は「デバッグしていない」と出す
  - 操作: すべてが終わりかけの間の `debug.continue` などは、今までどおり終わりかけのセッションへ送る（終わりかけの間に次のデバッグを始めるかは、別の issue で決める）
- **開閉**: `debug.toggleUI` は、受け付けたことだけを応答し、`pane/open` はペインの goroutine で送る。`focus` は付けない（nvim-dap-view の `open` と同じく、カーソルを元の窓に残す）。拡張機能が閉じたとき（`view/close`）は、本体が `view/closed` を送らないので、出力の写しの結びつきを自分で外す。開き直したときに選ぶ区画は、閉じたときに選んでいた区画である。`ui.autoOpen` は `startLocked`（`launch` か `attach` を送る前）で開き、`ui.autoClose` はすべてのセッションが終わったときに閉じる（`debug.restart` で始め直すときは閉じない）
- **設定の `ui` の誤り**: 知らない項目、知らない区画、重なった区画、並びに無い `defaultSection` は `initialize` を失敗させる。`defaultSection` を省いて、並びから `watches` を外したときは、並びの最初の区画にする
- **スレッドの区画**: セッションの項目（2 つ以上のとき）は、名前に「止まっている」か「動いている」を添え、今のセッションに色を付ける。スレッドは `threads` で読み、止まった理由のあるスレッド（`stopped` の event の `threadId`。セッションの `stoppedThread`）に「止まっている」を、選んでいるスレッド（続行とステップ実行の送り先）がそれと違えば「送り先」を添える（PR #423 のレビューの必須 3。nvim-dap-view の `stopped_thread_id`）。この 2 つと、選んでいるフレームのスレッドを開き、`stackTrace`（`levels` は 200。仮）で読んだフレームを `関数の名前  ファイルの名前:行  ディレクトリ` で出す（狭いペインでも行番号が見えるよう、ディレクトリを最後に置く。ディレクトリは拡張機能の作業ディレクトリからの相対で、ホームの下は `~/`。PR #423 のレビューの推奨 4）。ほかのスレッドは、開いたときに読む。選んでいるフレームは `search` の色にし、`subtle` でも隠さない（一時停止で `runtime.gopark` に止まった dlv など。再レビューの推奨 2）。絞り込みは、表示の文字列が含むかで決め、Lua のパターン（nvim-dap-view の `label:match`）にはしない。絞り込みがあれば、木の先頭に絞り込みの文字列の項目を置く。終わったセッションの読んだものは捨てる（PR #423 のレビューの推奨 1）
- **セッションとスレッドを選ぶ（FR-303）**: 区画の中の `s`（`dap.threads.select`）で、カーソルの項目のセッションを今のセッションにし、スレッドの項目ならそのスレッドを（フレームの項目ならそのスレッドとフレームを）選ぶ。スレッドを選んだときは、その先頭のフレームも選ぶ。開閉（`<CR>`）は覗くだけで選ばない（PR #423 のレビューの裁定要 1 へのオーケストレータの決め。最初の実装は、開いたことを選んだことにしていたので、ほかの goroutine のスタックを覗いただけで、ステップ実行の送り先が替わった）。nvim-dap-view のスレッドの区画には送り先を選ぶキーが無く（`lua/dap-view/config.lua` の `keymaps.threads`）、セッションの区画の `switch_session` は `<CR>` なので、`s`（select）にした
- **フレームを選ぶ**: `<CR>` で、`selectFrame` でフレームだけを選び（世代が進み、スコープの区画を作り直す）、`editor/open` でそのソースの位置を開く。選んでいるスレッド（続行とステップ実行の送り先）は替えない。nvim-dap（コミット cfa2d58f4537aca6ca83e2de1a0d9f1491121264）の `lua/dap/session.lua` の `_frame_set` も `current_frame` だけを替え、ステップ実行は `stopped_thread_id` に送る。別のセッションのフレームなら、今のセッション（続行とステップ実行の送り先のセッション）もそのセッションにし、「続行とステップ実行の送り先を、セッション <名前> にした」と知らせる。送り先のスレッドは、そのセッションの選んでいるスレッドのままにする。スコープの区画（と次の issue のウォッチ式と REPL）は今のセッションのフレームで評価するので、出すセッションと送り先のセッションを分けて持たない（PR #423 の再レビューの裁定要 1 へのオーケストレータの決め。案 A）。同じセッションの別のスレッドのフレームを選んだときは、送り先のスレッドを替えない（前の裁定のまま）。ソースのファイルが無いフレーム（絶対パスでないパス、無いファイル。vscode-js-debug の `<node_internals>/…`）は、選ぶだけにし、移れないことを知らせる（PR #423 のレビューの推奨 3）。プレビューも付けない。実行位置の印は止まった位置のままにする
- **スコープの区画**: 項目の ID は、スコープの名前と変数の名前を区切りの文字（U+001F）でつないだ道筋にし、止まり直しても同じ変数は同じ ID になるようにした。開閉の状態は拡張機能が ID ごとに持ち、すべての項目に `expanded` を付けて送る（本体が新しい ID を閉じて出すため）。開いた変数の子は、止まり直すたびに読み直す。同じ親の中の同じ名前（Go の内側のブロックの変数）は、2 つ目から `#2` を付ける。読んだ `scopes` と `variables` はセッションと世代ごとに持ち、替わったら捨てる（FR-302、FR-305）。値と型の文字列は、改行を空白にし、500 文字（仮）で切る
- **大きな列（PR #423 のレビューの推奨 5）**: 変数の `indexedVariables` が 100（仮。VS Code の範囲の大きさと同じ）を超えれば、名前の子（`namedVariables` があれば `filter` を `named` にして読む）と、`filter` を `indexed` にして `start` と `count` で読んだ最初の 100 の添字の子と、残りを読む `more: 残り N 個` の項目を出す。`more` を開くと、その項目を、次の 100 と次の `more` に置き換えて同じ深さに並べる（開き続けても字下げが深くならない。PR #423 の再レビューの推奨 5）。動いている間に変数を開くと、読めないことを知らせ、開いた状態を覚えて止まったときに読む（再レビューの推奨 4）。`indexedVariables` が無ければ、`start` と `count` を付けずにすべての子を読む。`[[` は `more` の項目を飛ばしてその変数へ移す
- **値の書き換え（FR-289、FR-304）**: `s` は、アダプターが `setExpression` に対応し変数に `evaluateName` があれば `setExpression` を、なければ `setVariable` を送る。どちらにも対応しなければ、問いを出さずに知らせる。値は `input/ask` で、問いの文を `名前 = `、初めの中身を今の値（改行を空白にし、表示のように切らない。PR #423 のレビューの推奨 6）にして聞く。動いている間（前の木を出している間）は書き換えない。問いの間はペインの処理を止めない。答えたときに世代が進んでいれば書き換えない。書き換えた後は、ほかの変数の値と参照も変わりうる（DAP の仕様の `SetVariableResponse`）ので、読んだ変数を捨てて読み直す。vscode-js-debug 1.117.0 は、`setExpression` の直後の `variables` で書き換える前の値を返した（2026-11-25 に実物で確かめた。ステップ実行の後の値は書き換えた値で計算されていた）ので、同じ止まった状態の間は、応答の `value` をその変数の値として出す（nvim-dap-view の `lua/dap-view/scopes/view.lua` も、vscode-js-debug の issue 2320 への回り道として同じことをしている）
- **ブレークポイントの区画**: 項目は `ファイルの名前:行`、条件があれば `  if 条件`、確かめられていなければ `  （確かめられていない）`、最後にディレクトリを添える（スレッドの区画と同じ形）。`d` は、そのファイルのブレークポイントを送り直す（`breakpoint.toggle` と同じく印と `setBreakpoints`）
- **出力の区画（FR-291）**: 出すのは、`]s` と `[s` で選んだセッション、今のセッション、最後に始めたセッションの順で、今のセッションが替わったら `]s` と `[s` の選びを捨てる。出すセッションが替わったら、そのセッションの写しの `Rebind(view, "console")` を呼ぶ。最上位のセッションを始めたときに、前のデバッグの写しを外して捨てる。何も始めていないときは空の写しを結びつける。`important` は、メッセージの行にも出す（前後の空白を除く）
- **改行の `\r`**（PR #405 の未確認事項）: `\r\n` を `\n` にし、`\n` の前でない `\r` も `\n` にする（本体は `\r` を `^M` で出し、行の書き直しはできないので、書き直した行を次の行に並べる）。塊が `\r` で終わったときは、同じ `category` の次の塊の先頭の `\n` を捨てる。`clientSocket` のアダプターの標準出力と標準エラー出力（dlv がデバッグ対象の出力を書く所）は、色を付けずに同じく扱う
- **端末の制御の並び（PR #423 のレビューの推奨 2）**: 出力の ESC で始まる並びは、ECMA-48 の形（CSI、OSC などの制御文字列、文字集合を指す `ESC ( B` のような中間のバイトを持つ並び、2 バイトの並び）に沿って取り除く。CSI の途中に形の外のバイト（多バイト文字など）が来たら、そこで打ち切って本文に戻し、制御文字列は改行をまたいで待たない。ESC の後が多バイト文字なら ESC だけを捨て、不正な UTF-8 を作らない（再レビューの推奨 3）。色に直さないのは、`view/append` の `highlights` は 7.1 の色の名前しか持てず、本体の色の表に端末の 16 色に当たる名前が無いためである（色に直すには、本体の色の表か、範囲に直に色を付ける口が要る）。並びが塊の境目で途切れたら、同じ `category` の次の塊と合わせて取り除く
- **テストからの出力の読み方**: 出力を `output/append` へ書かなくなったので、拡張機能を本体の役のテストで動かすときは、写しに足したテキストを受け取る口（`debugger.outputTap`）で読む。拡張機能を別のプロセスで動かすテストは、アダプターの pid を `/proc` から探す

#### #424 のウォッチ式、REPL、例外

#424 で、上の「区画」の表のうち、ウォッチ式、例外、REPL の区画と、capabilities の表の残り（値のヤンク、例外のフィルター）と、例外で止まったときの中身を実装した（`cmd/vi-imitation-ext-dap` の `panewatches.go`、`panerepl.go`、`exceptions.go`）。
区画の中のキーと見た目は、nvim-dap-view（コミット b4486a6e83c45db4712849c09a76ef95b41a2133）の `lua/dap-view/watches/`、`lua/dap-view/exceptions/`、`lua/dap-view/listeners.lua` と、nvim-dap（コミット cfa2d58f4537aca6ca83e2de1a0d9f1491121264）の `lua/dap/repl.lua` と `lua/dap/session.lua` を読んで決めた。
拡張機能 API の版は上げていない（使う部品と request は 0.23.0 までにある）。
上の表に無い点は、次のとおりに決めた（どれも仮）。

- **ウォッチ式の評価**: 止まるたびとフレームを選び直したとき（スコープの区画と同じ変わり目の印）に、選んでいるフレームで式を 1 つずつ `evaluate`（`context` は `watch`）する。結果は、変数の参照と同じくセッションと世代ごとに持ち、同じ止まった状態の間は評価し直さない（式を足したときは、その式だけを評価する）。構造を持つ結果の子は、スコープの区画と同じ部品（`varTree`。100 個ずつの読み込みと `more` の項目を含む）で読む。結果は nvim-dap-view の `add_watch_expr` と同じく既定で開く。ウォッチ式の区画は、スコープの区画と同じく、見えている間だけ評価し、止まった位置を出し終えるまで評価しない。動いている間は評価せず、前の木を残して先頭に「動いている」の行を足す。評価の誤りは、式の行に `式 = 誤りの文` を誤りの色で出す（nvim-dap-view の `WatchError`）
- **見えている区画だけを読む**（PR #425 の裁定要へのオーケストレータの決め。2026-11-25）: ウォッチ式の `evaluate` は、ペインが開いていて、ウォッチ式の区画が選ばれているときだけ送る。見えていない間は作り直しの印だけを付け、区画に切り替えた時点（`view/childSelect`）とペインを開き直した時点で、最新の停止に対して評価する。スレッドの区画の `threads` と `stackTrace` も同じく見えているときだけにした（#421 までは、止まった位置の印のため常に読んでいた。スコープの区画は #421 から見えているときだけ）。見えていない間に止まり直したら、最後に止まっている間に作った木を動いている間の中身に使わない（動いている間に切り替えても、前の停止の値を出さず、式だけを出す）。nvim-dap-view は、描き直すのは見えている区画だけだが、ウォッチ式の評価（`refresher.lua` の `refresh_all_expressions`）は区画に依らず止まるたびに行う。ウォッチ式を 10 個置いて別の区画を見ているときに、ステップ実行を遅らせないため、評価も見えているときだけにした
- **止まってから読み始めるまでの待ち**（PR #425 のレビューの必須 1 と裁定要 1、再レビューの必須 1 へのオーケストレータの決め）: 続けて打っているとき（前の続行かステップ実行を送ってから 350 ms（`burstWindow`。仮）の内に次を送ったとき）だけ、止まった位置を出し始めてから 120 ms（`settleDelay`。仮）は、スレッド、スコープ、ウォッチ式の区画を読み始めない。その間に次のステップ実行か続行を送れば、その停止の区画は読まない。止まった位置を出す処理（先頭のフレームの `stackTrace`、実行位置の印、カーソルの移動）は待たせない。ステップ実行を 0.1 秒と 0.4 秒の間で打ち続けても、前の停止の区画の読み込みの後ろに次の `next` が並ばないようにするためである。0.1 秒の間では、止まった位置を出してから次の `next` まで約 100 ms なので、それより長い 120 ms にした。1 回だけ止めたときと間を置いて打つときは待たず、止まった位置を出し終えたらすぐ読み始める。待ちを常に置いた版（9bcaebb）は、vscode-js-debug で 0.4 秒の間で打つと、待ちの後に始めた読み込みが次の `next` と重なって遅れたためである。0.1 秒の間で打つと送信の間は約 160 ms、0.4 秒の間では約 460 ms である。`burstWindow` を 250 ms にすると、debugpy で 0.1 秒の間の送信の間がときどき 250 ms を超えて遅れたので、350 ms にした。ブレークポイントと例外の区画も、見えているときだけ作り直して送る（止まるたびに実行位置の印でブレークポイントの区画を送っていて、dlv で元のペインの移動が約 5 ms 遅れていた）。vscode-js-debug 1.117.0 は、1 つの request に約 40 ms かかり（止まった位置の `stackTrace` も約 42 ms）、送ってある request の応答を返してから `next` に応えるので、ウォッチ式の区画を出して 10 個を読むのに約 0.5 秒かかり、読み込みの途中で打つとその後ろに並んで約 40 ms（request 1 つ分）遅れる（送った request と応答の時刻を記録して確かめた。値と測りは PR の「検査結果」）。vscode-js-debug は `supportsCancelRequest` を示さず、送った request を取り消せないので、2 万の要素の列のような評価に時間のかかる式や 10 個ほどの式をウォッチ式に置いて、ウォッチ式の区画を出しているときに（読み終えるまで約 0.4〜0.6 秒）、ステップ実行が request 1 つ分遅れることがあるのは、この拡張機能の制約とする（再レビューの必須 1 へのオーケストレータの決め）
- **切り替えた直後の中身**（同じレビューの推奨 1）: 作り直しの印の付いた区画に切り替えたら、読み直すまでの間、最後に作った木の先頭に「読み直しています」の行を足して送る（同じ項目の ID なので、本体はカーソルと開閉を保つ）。見えていない間に止まり直していれば、前の停止の値は出さず、ウォッチ式は式だけ、スコープは「読み直しています」の 1 行を出す
- **REPL の評価の時点**（同じレビューの推奨 2）: 式は、打った時点の今のセッションと、その停止（世代）とフレームに対して評価する。前の評価を待つ間に世代が進んでいれば評価せず、止まっていなければ「止まっていない」、止まり直していれば「止まり直したかフレームを選び直した」と書き足す
- **`c` の誤りの行と案内**（同じレビューの推奨 3、7）: 評価の誤りの行では、誤りの全文をポップアップに出す。値が空なら「コピーする値が無い」と知らせる。ポップアップの題は、1 行の値なら `0y$`（文字単位）、2 行以上なら `ggyG` を案内する（`yy` は行単位で、元のペインの次の行に貼るため）。#432 で値をレジスターへ直に入れる形にした後は、ポップアップは評価の誤りの行にだけ出す。デバッグしていないときの `c` と `s` は、「動いている間」でなく「デバッグしていない」と知らせる（推奨 4）
- **例外の区画の作り直し**（同じレビューの推奨 5）: 今のセッションが替わったら（選び直し、止まったセッションへの切り替え、終わり）、例外の区画も作り直す
- **REPL の `[[` と `]]`**（同じレビューの推奨 6）: 作らなかった。`view/key` は `console` の部品では入力の行の中身しか知らせず（`ext.ViewKeyParams.Item`）、出力のカーソルの行を拡張機能が知る口も、出力のカーソルを動かす口（`view/update` の `cursor` は一覧と木の項目の ID）も無いためである。出力で `?^> ` と検索すれば前のプロンプトの行へ移れる
- **評価の送り方**: まだ評価していない式の `evaluate` と、開いて出す結果の最初の子の `variables` は、一度に 2 つまで並行に送る（`maxInFlight`。仮）。送る前に世代が進んでいれば、残りを送らない。1 つずつ送ると、debugpy 1.8.22 と vscode-js-debug は 1 つの応答に数十ミリ秒かかり、10 個の式を評価し終えるまでに約 0.7 秒かかって、その間に打ったステップ実行が送ってある request の後ろに並んで約 40 ms 遅れた。上限を置かずに送ると、vscode-js-debug は速くなったが、debugpy は評価し終えるまでが 1.2〜1.8 秒に延びた。2 つずつなら debugpy は約 0.3 秒、vscode-js-debug は約 0.5 秒で評価し終え、3 つずつでは debugpy が約 0.46 秒に延びた（PR の「検査結果」の測り）。nvim-dap-view の `refresh_all_expressions` は 1 つずつ評価する
- **動き出した直後の作り直し**: 動き出してから 150 ms（`runningShowDelay`。仮）は、スレッド、スコープ、ウォッチ式の区画を「動いている」の中身に作り直さない。その間に止まれば、止まった後の中身だけを送る。ステップ実行のたびに「動いている」の中身を送ると、本体がその描き直しをしている間に止まった位置への移動が届き、dlv でウォッチ式を 10 個出したときに元のペインの移動が約 9 ms 遅れた
- **作り始めた後に止まったとき**: スレッド、スコープ、ウォッチ式の区画は、作り始めるときの写しに、止まった位置を出し終える前のセッションがあれば、作るのをやめて、出し終えたときの作り直しの印を待つ。`refresh` で確かめた後、写しを取る前に止まると、スレッドの区画が、選んでいるフレームの決まる前の中身を送っていた（#424 の `make check` で、`TestPaneSubtleSelected` が揺れて見つけた。#421 からある）
- **式の持ち方**: 式は拡張機能のプロセスが動いている間（本体を終えるまで）持ち、ファイルには書かない（上の「セッションと状態の分離」の「拡張機能に 1 つ」）。デバッグの前にも足せ、そのときは式だけを出す（nvim-dap-view は止まっていないと足せない。`guard.expect_stopped`）。同じ式は足さず、カーソルをその式に置く（nvim-dap-view は式を鍵にして持つ）
- **`i` と `e`**: `i` は、カーソルの項目の式（子の変数なら、その式）の前に差し込む（基本設計の表のとおり。nvim-dap-view の `insert_expression` は先頭に足す）。`e` は、式の位置を保って書き換える（nvim-dap-view の `edit_expr` は消して末尾に足し直す）。`e` と `d` は式の行でだけ効き、子の変数の行では知らせる（nvim-dap-view の `remove_watch_expr` と同じ）
- **`s`**: 式の行は、`evaluate` の結果に `evaluateName` が無いので、式を `setExpression` で書き換え、アダプターが `supportsSetExpression` を持たなければ聞かずに知らせる（FR-309。nvim-dap-view の `set_expr` と同じく、式の行には `setVariable` を使わない）。子の変数はスコープの区画と同じ規則にする。書き換えたら、スコープとウォッチ式の両方の区画を読み直す（nvim-dap-view の `listeners.lua` も、`setExpression` と `setVariable` の後にウォッチ式を評価し直す）
- **`c`（値のヤンク）**: #424 では、本体の拡張機能 API に拡張機能がレジスターへ値を入れる口が無かったので、値を中央のポップアップのテキストに出し、利用者がその中で `y` でヤンクする形にし、レジスターへ直に入れる振る舞いを FR-311 に分けた。#432 で、口（`register/set`。5.3 の「#432 のレジスターへ入れる口」）を作り、値（`supportsClipboardContext` があり、項目に式か `evaluateName` があれば `context` を `clipboard` にした `evaluate` の結果、無ければ表示している値の切る前のもの）を、利用者がキーの前に付けたレジスター（`"ac` の `a`。`view/key` の `register`）か、付けなければ無名のレジスターへ直に入れる形に改めた（`panewatches.go` の `putRegister`）。ペインの知らせは 1 本の goroutine（`pane.run`）が順に処理し、`SetRegisterAsync` で積むので、続けて打った `c` は打った順に入る。宣言ファイルの `c` に `sync` を書き、マクロとドットリピートの再生中の `c` は、入れる中身を `view/keySync` の応答で返す（5.3 の「#432 のレジスターへ入れる口」の「再生中のキー」）。JSON にして本体のメッセージの上限を超える値は、送らずに「値が大きすぎて、レジスターへ入れられない」と知らせる。改行は `\n` にそろえ、値が改行で終わるときだけ行単位で、ほかは文字単位で入れる。nvim-dap-view（コミット b4486a6e83c45db4712849c09a76ef95b41a2133）の `lua/dap-view/watches/eval.lua` の `copy_expr` は `vim.fn.setreg("+", result.result)` と型を指定せずに入れ、Vim の `setreg()` は型を指定しなければ改行で終わる文字列を行単位にするので、それに合わせた。履歴、ホストのクリップボード、知らせは本体が `y` と同じに扱うので、拡張機能は入れたことを知らせない（nvim-dap-view は `Variable ... copied to clipboard` と知らせる）。nvim-dap-view は `+` のレジスターへ入れるが、この本体には `+` が無く、履歴の先頭をホストのクリップボードへ送る（FR-56）ので、無名のレジスターへ入れればクリップボードにも入る。評価の誤りの行は、今までどおり誤りの全文をポップアップに出し、値が空の行は「コピーする値が無い」と知らせる。スコープの区画には `c` を足さない。nvim-dap-view の既定のキー（`lua/dap-view/config.lua` の `keymaps.scopes`）は `toggle`、`jump_to_parent`、`set_value` だけで、値のコピーはウォッチ式（`keymaps.watches.copy_value`）にしか無いためである。拡張機能の `minAPIVersion` は、`register/set` の版の 0.25.0 に上げた
- **REPL**: 出力は `server.NewConsoleLog` の写しを拡張機能に 1 つ持ち、セッションをまたいで残す（nvim-dap の REPL のバッファと同じ）。入力の行の `<CR>`（`view/select`）で、`> 式` の行を書き足してから評価する。評価は打った順に 1 つずつ、ペインの処理とは別の goroutine で行う。空の入力は前の式を評価し直す（nvim-dap の `execute`）。デバッグしていなければ `デバッグしていない` を書く（nvim-dap の `No active debug session`）。止まっていなければ `frameId` を付けずに評価する（FR-293）。止まっている間に送った評価の応答が、世代が進んだ後に届いたら、結果を出さずにそのことを書く（FR-305）。入力の履歴は、本体と同じ規則（`ext.AppendConsoleHistory`）で拡張機能も積み、ペインを開き直すときに `history` で渡す
- **REPL の構造を持つ結果**: 上の表は「子の展開はしない」としたが、nvim-dap の REPL の `evaluate_handler` が子を先に読んで木で出すのに合わせ、子を 1 段だけ（100 個まで）読んで `  名前: 型 = 値` の行で書き足し、残りの数を添える。REPL はテキストなので開閉はできず、深く見るときはウォッチ式に足す
- **REPL とデバッグ対象の出力**: nvim-dap は `output` の event を REPL に書き足し、nvim-dap-view はデバッグ対象の端末（`runInTerminal`）を `console` の区画に出す。この拡張機能は `runInTerminal` を作らず（FR-288）、出力の区画が `output` の event を受け持つ（FR-291）ので、REPL には評価だけを書く
- **例外のフィルター**: アダプターの種類（設定の `adapters` の名前。子のセッションも親と同じ）ごとに、利用者が切り替えた有効と無効を持ち、覚えていないフィルターは `default` に従う（nvim-dap-view の `listeners.lua` の `initialize` の listener と同じ）。開始の流れの 9 のとおり、ブレークポイントの後、`configurationDone` の前に `setExceptionBreakpoints` を送り、2 回目の `initialized` の後にも送り直す。区画で選ぶと、そのアダプターの動いているすべてのセッションへすぐ送る（nvim-dap-view の `update_exception_breakpoints_filters`）。dlv 1.27.2 は、デバッグ対象が動いている間の `setExceptionBreakpoints` を「debuggee is running」で断る（2026-11-25 に実物で確かめた。nvim-dap-view も、delve の止まっていないセッションには送らない）ので、動いている間に断られたら、そのことを知らせ、次に止まって止まった位置を出した後に送り直す。動いている間に断られたかは、送る前から応答までの間に一度でも動いていたか（送る前に動いていた、応答の後に動いている、世代が進んだ）で決める。応答の後の状態だけで決めると、動いている間に断られて応答が届く前に止まったとき（dlv のステップ実行は約 12 ms で止まる）に、送り直さずに誤りを出し、切り替えたフィルターが送られないままだった（PR #431 の CI の揺れを調べて見つけた。#430）。デバッグしていない間は、最後に `initialize` の応答を受けたアダプターのフィルターを「次のデバッグの開始で送る」と添えて出し、切り替えられるようにする（nvim-dap-view は `No active session` と出す）。フィルターの `description` があれば、`label` の後に添える
- **例外で止まったとき**: `stopped` の `reason` が `exception` なら、止まった位置を出し終えた後に、アダプターが `supportsExceptionInfoRequest` を持てば止まったスレッドの `exceptionInfo` を読み、`例外で止まった（例外の ID、breakMode: 説明）` をメッセージの行に、型の名前とメッセージとスタックトレースと内側の例外（5 段まで）を REPL に書き足す。持たなければ request を送らず、`stopped` の `text` か `description` を出す。nvim-dap の `_show_exception_info` は、同じ中身を止まった行の診断にするが、この拡張機能の診断は LSP の診断と同じ一覧に並ぶ（6.7 の `diagnostic/set`）ので、REPL にした

#### #430 の REPL の補完

#430 で、REPL の区画の入力の行の補完（FR-310）を実装した（`cmd/vi-imitation-ext-dap` の `panecomplete.go`）。
REPL の区画の `console` の部品を、補完を引き受けると宣言して（部品の `complete`。1.4 の「#427 の入力の行の補完」）開き、本体の `console/complete` に、今のセッションの選んでいるフレームに対するアダプターの `completions` の候補で答える。
`console/complete` は 0.24.0 で足したものなので、拡張機能の `minAPIVersion` を 0.24.0 にした（拡張機能 API の版は上げていない）。
読んだものは、nvim-dap（コミット cfa2d58f4537aca6ca83e2de1a0d9f1491121264）の `lua/dap/repl.lua` の `omnifunc`、オーナーの nvim の `~/.config/nvim/lua/core/blink_dap.lua`、blink.cmp（コミット 78336bc89ee5365633bcf754d93df01678b5c08f）の `lua/blink/cmp/fuzzy/rust/keyword.rs`、VS Code（コミット b58f330fbc7c7411bc55b4da947166804605ae68）の `src/vs/workbench/contrib/debug/browser/repl.ts` と `src/vs/workbench/contrib/debug/common/replCompletions.ts`、debugpy 1.8.22 の `on_completions_request` と `make_get_completions_message` である。
上の capabilities の表の後の段落に無い点は、次のとおりに決めた（どれも仮）。

- **送るもの**: `text` はカーソルまでの入力の行、`column` はその末尾（UTF-16 の符号単位で数え、`columnsStartAt1` なので 1 を足す）、`line` は 1（入力の行は 1 行なので最初の行）、`frameId` は選んでいるフレームである。`line` は、VS Code が `position.lineNumber` を送り、vscode-js-debug が `line` が 1 のときだけ `cd ` の後の実行コンテキストの候補を返すので送る（PR #431 のレビューの推奨 2）。nvim-dap の `omnifunc` と `blink_dap.lua` がカーソルまでを送るのに合わせた（VS Code は入力の全体を送る）。`column` が `text` の末尾なので、debugpy が `column - 1` を Python の文字列の添字として使っても、BMP の外の文字の後ろでずれない（添字が文字列の長さを超えても、末尾までを読む）。#430 の実物の確かめで、`"😀" + counter_n` の補完を入れて評価できた
- **`start` の数え方**: `start` は、`text` の中の 0 から数えた UTF-16 の符号単位の位置として読む。DAP の仕様は `columnsStartAt1` で 0 か 1 かが決まるとするが、VS Code の `getReplCompletionRange` は `model.getPositionAt(item.start)`（0 から数えた位置）で読み、debugpy は `column - 1 - len(qualifier)`（0 から）を返し、nvim-dap も 0 からとして `vim.fn.complete` に渡す。仕様どおりに 1 からとして読むと、debugpy の候補が 1 文字ずれる
- **置き換える範囲**: 終わりはカーソルである（送った `text` の末尾。VS Code は `start + length` とカーソルの後ろのほうにする）。始まりは、`start` があれば `start`（カーソルより後ろなら、VS Code と同じく候補を捨てる）、無くて `length` があればカーソルから `length` だけ前（VS Code と同じ）にする。どちらも無ければ、カーソルの前の語（文字、0〜9、`_`）の始まりにし、そこから空白の手前まで前へ戻って、その位置からカーソルまでが入れる文字列の先頭と同じなら、最も前のその位置にする（nvim-dap の `get_start` の、候補がカーソルまでの入力の行で始まれば先頭から置き換える形と、blink.cmp の `guess_keyword_range` の、語の前の文字まで候補に含まれれば範囲を延ばす形を合わせた）。blink.cmp の語は `-` を含むが、式では演算子なので含めない
- **同じ候補**: 入れる文字列と範囲の始まりが前の候補と同じ候補は捨てる。nvim-dap は `vim.fn.complete` の `dup` を 0 にして、入れる文字列の同じ候補を足さない。debugpy 1.8.22 は `obj.` に `__class__` と `__dict__` を 2 つずつ返した（#430 の実物の確かめ）
- **候補を返さないとき**: ペインの REPL の区画でない問い合わせ、セッションが無い、今のセッションが止まっていない、アダプターが `supportsCompletionsRequest` を示さない、`completions` が失敗した、のどれかなら、`ok` を false にして答える（誤りの応答にしない。失敗はログにだけ書く）。nvim-dap の `omnifunc` は失敗を `notify` で知らせるが、打つたびに問い合わせるので、知らせると打つたびに出る
- **止まった直後とステップ実行**: 止まった位置を出し終えるまでと、続けて打っている間の待ち（上の「止まってから読み始めるまでの待ち」の `runningHold`）の間は、`completions` を送らずに 10 ms ごとに見直して待つ（区画の読み込みと同じく、止まった位置の `stackTrace` と次のステップ実行より先にアダプターへ積まない）。待つ間に動き出したか、続行かステップ実行を送ったか（`resumedAt` が替わった）、今のセッションが替わったら送らない。見直しの間に動いて止まり直すと止まっているかだけでは気づけず、続けて打つステップ実行の間に送っていた（PR #431 のレビューの必須 1 で足したテストで見つけた）。REPL でキーを打った直後（0〜30 ms 後）にステップ実行を打つと、送ってある `completions` 1 つ分（3000 個の候補で約 40〜50 ms）遅れる（PR #431 のレビューの測り）。この遅れは `docs/usage.md` に制約として書いた
- **`selectionStart` を持つ候補**: vscode-js-debug は配列の後ろに `[index]`（`selectionStart` が 1、`selectionLength` が 5）を返す。VS Code は選ぶ部分をスニペットの置き場にして入れるが、本体に入れた文字列の一部を選ぶ口が無い。nvim-dap の `completions_to_items` とオーナーの `blink_dap.lua` も `selectionStart` を読まずに文字列のまま入れるので、それに合わせて文字列のまま入れ、利用者が `index` を打ち直す（PR #431 のレビューの推奨 3。`docs/usage.md` に書いた）
- **一度に 1 つ**: アダプターへ送ってある `completions` は 1 つまでにする。送ってある間に届いた問い合わせは待ち、待つ間に新しい問い合わせが届けば、送らずに `ok` を false で答える。送ってある問い合わせを本体が取り消しても（`$/cancel`）、応答まで次を送らない。打つたびに `completions` をアダプターへ積むと、vscode-js-debug は送ってある request の応答を返してから次に応えるので、その後ろにステップ実行が並ぶためである。応答が届いたときに、送った後に止まった状態が変わっていれば（世代が進んだ）、新しい問い合わせが届いていれば、候補を捨てる
- **`completionTriggerCharacters`**: 読まない。本体は、カーソルの前が空白でも入力の行の先頭でもなければ問い合わせる（1.4 の「#427 の入力の行の補完」の「問い合わせる契機」）ので、VS Code が既定にする `.` と、語の文字の後ろでは問い合わせる。アダプターが空白などを示しても、その後ろでは問い合わせない（`<C-Space>` で問い合わせる）
- **並び**: `sortText`（無ければ `label`）の昇順にし、同じものは届いた順にする（nvim-dap の `completions_to_items`）。本体は答えの並びのまま出す
- **一覧の `label`**: ほかの区画の項目と同じく、改行を空白にし、長すぎるものを切る（`oneLine`）。入れる文字列は切らない
