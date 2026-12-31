[基本設計](../basic-design.md)

## 8. エラーの扱い

| 起きたこと | 本体の動作 |
|---|---|
| 拡張機能の異常（基本設計 5.2「拡張機能の状態」の条件） | 強制終了と再起動待ち。1 行のメッセージによる通知 |
| 拡張機能の操作の失敗 | 操作の取りやめと、1 行のメッセージによる通知。バッファは変更なし |
| 設定ファイルの誤り | 誤りのある項目を既定値にした起動と、位置と内容の通知 |
| 本体の panic | 端末を元の状態に戻した後の終了 |

拡張機能の操作の失敗には、期限切れ、バージョン番号の不一致、不正な UTF-8 のためにバッファを送っていないこと（基本設計 5.3「メッセージ」）がある。
未保存のバッファを本体の panic から守る仕組みは無い。
この仕組みは、基本設計 10「未決の項目」に挙げてある。

メッセージの行は 1 行なので、後から届いたメッセージが前のメッセージを上書きする。
上書きを制限しないと、利用者が読む前に本体の誤りが消える。
たとえば、設定に誤りがある状態で Go のファイルを開くと、起動の直後から言語サーバーの拡張機能の知らせ（`message/show`）が届き、設定の誤りを上書きする（#211）。
マクロの再生を止めた誤りも、待つ間に届いた拡張機能の知らせで上書きされる（#224）。
そこで、本体はメッセージの上書きを次のとおり制限し、メッセージの履歴を残す（`internal/editor` の `messages.go`、#211）。

本体の誤りがメッセージの行に出ている間、拡張機能の `message/show` はそれを上書きしない。
本体の誤りとは、設定の誤り、操作の失敗、拡張機能の異常終了など、本体が誤りの水準で出したメッセージである。
本体の誤りは利用者が次のキーを打つと消えるので、上書きを止めるのはそのときまでである。
拡張機能の誤りどうしでは、後のものが前のものを上書きする。

端末多重化ソフトのポップアップを開けないことは後から分かるので、その知らせは、利用者がポップアップで操作した後に届くことがある。
操作は、項目を選ぶ、木を開閉する、`popupKeys` のキーを打つ、のどれかである。
操作への拡張機能の答え（「サブモジュールなので見比べられません」など）を隠さないように、本体は、操作の後に届いたこの知らせを次のとおり扱う（`showPopupNotice`、#1133）。

| メッセージの行にあるもの | 開けない知らせ | 後から届く、ポップアップを開いた拡張機能の `message/show` |
|---|---|---|
| 操作の後に出た知らせ | 履歴にだけ残す | 行の知らせを上書き |
| 本体の誤り | 履歴にだけ残す | 履歴にだけ残す |
| 何も無いか、操作の前からの知らせ | 行に出す | 行の開けない知らせを上書き |

操作の後に出た知らせには、ほかの拡張機能の知らせと、本体の知らせも含める。
操作への答えかどうかを見分けられないためである。
行に出した開けない知らせを、ほかの拡張機能の `message/show` には上書きさせない。
操作の前に届いた開けない知らせは、ほかの本体の誤りと同じく、行に出し、拡張機能の `message/show` に上書きさせない。

本体の誤りと拡張機能の `message/show` は、メッセージの履歴に残る。
履歴は新しい 200 件までで、client の間で共有する。
設定の誤りが 2 件以上あると、メッセージの行には「設定の誤り N 件（:messages）: 」と最初の 1 件だけを出し、履歴にはすべてを残す。
件数と案内を前に置くのは、最初の 1 件が長くても、端末の幅で切れないようにするためである。
`:ext sync` の失敗の要約と内訳も、履歴に残す。
止まっている拡張機能の整形を省いた知らせ（FR-506、基本設計 6.7「保存の流れ」）も、後の知らせで消えることがあるので、履歴に残す。
本体の情報の知らせ（「書き込みました」など）は、履歴に残さない。
Vim はこれも残す（[Vim との違い](../vim-differences.md)）。

履歴は、Ex コマンド `:messages` で、古い順に 1 件 1 行で表示する（Vim の `:messages`）。
名前は `:mes` まで省略できる。
2 件以上あれば、hit-enter の問いになる。
メッセージの行は、画面の半分までしか広がらない。
収まらなければ新しい側を残し、古い側を「（前の N 件は略）」の 1 行にする。
新しい側を残すのは、誤りが新しい側に溜まるためである。

本体の複数行のメッセージ（`:ls`、`:messages` の一覧）が hit-enter の問いで待っている間は、後から届いた知らせも、利用者が次のキーを打つまで上書きしない。
Vim の hit-enter の問いも、キーを打つまで一覧を残す。
対象の知らせは次の 3 種類で、どれも履歴に残す。

- 拡張機能の `message/show`（`showExtMessage`）
- 拡張機能の `buffer/save` の誤りと、書き込んだ知らせ（`bufferSaveRequest`）
- 利用者のキーによらずに起きた本体の知らせ（`showLaterMessage`）。`diff/start` で分割したペインの client が接続したときの「見比べます」と、見比べが終わったことの知らせなどがある

この制限が無いと、`diff/start` の直後に打った `:ls` の一覧が、続けて届いた「見比べます」に上書きされ、利用者が読む前に消える（#381）。
拡張機能の複数行のメッセージどうしでは、後のものが前のものを上書きする。

利用者のキーから始まらない知らせのうち、次のものは、メッセージの行に出せない間に届いたら、client ごとに取っておき、出せるようになった時点で出す（`internal/editor` の `Editor.showNotice` と `Editor.flushNotices`、#979）。
取っておかないと、保存できなかったことなどに利用者が気付けないためである。

- `:ext sync` の件数と失敗
- 拡張機能の `buffer/save` の誤りと、書き込んだ知らせ、画面に出さないバッファの変えたファイルの一覧。保存の誤りは、出すまでの間に、そのバッファをファイルへ書き終えたか閉じたら、出さない（`Editor.savedOrClosed`）
- 外での変更の知らせ（読み直し、E211、読めない誤り、W11〜W13 の警告）。W11〜W13 は、出すまでの間に、問いに答えたか食い違いが無くなったら、出さない

出せない間は、本体がメッセージの行を描かないか、利用者のキーを待たずに消すか替える間である（`Editor.hidesNotice`）。

| client の状態 | 出しても見えない理由 | 出す時点 |
|---|---|---|
| 複数行のメッセージを hit-enter の問いで出している | 出すと一覧を上書きする | 一覧を閉じた後 |
| コマンドライン、検索、囲みの文字列の入力 | メッセージの行を描かず、次のキーで消す | 入力を抜けた後 |
| どれかの client が問いを出している | 問いか、答えを待つ案内に替える | 問いが終わった後 |
| 外部のコマンドの終わりを待っている（端末を渡した `:!` を含む） | 終わりに消す | コマンドの終わりの後 |
| マクロの再生が、拡張機能の応答を待っている | 続きの再生が替える | 再生の終わりの後 |
| 補完の候補、候補の解決、拡張機能の窓を待っている。問いに答えた後のキーを取っておいている | 続きの処理が替える | 待ちの終わりの後 |
| キーマップの途中のキーが、時間切れで確定するのを待っている | 確定した割り当てのコマンドが替える | 確定した後 |
| `:terminal.popup` の窓のために、キーを捨てている | 捨てるたびに案内に替える | 窓が閉じた後 |
| シェルの背面で止まっている | 描かない。後から届いたふつうの知らせが、誤りを上書きする | 前面に戻った後 |
| client が終わる途中 | 描かずに終わる | ほかの client へ引き継いだ後 |

知らせを出した後に、本体がキーによらずにメッセージの行を消す場面では、消す前に取っておき直し、もう一度出す（`Editor.reholdNotice`）。
別の client の `-remote` がこの client のタブを開くとき（`Editor.escapeInput`）と、`:!` の子孫が起動した待つだけの client のタブを編集している間に、`:!` が終わったとき（`Editor.shellFinished`）が、これに当たる。

履歴には、届いた時点で 1 回だけ残す。

出すときは、取っておいた中の 1 件を、必ず 1 行で出す。
複数行にすると hit-enter の問いになり、利用者が続けて打った `<CR>` か `<Space>` を、編集に使わずに捨てるためである。

- 誤りと警告を、ふつうの知らせより優先する。同じ優先なら、最後に届いたものを出す
- ほかに取っておいたものがあれば、`E212: …（ほか 2 件。:messages）` の形で、件数を後ろに足す。画面の幅で切れても、誤りの文は残る

入力を抜けたキーのコマンドか検索が、自分のメッセージを出したときは、次のとおりにする。

| 取っておいたもの | コマンドが、ふつうの知らせを出した | コマンドが、誤りか警告を出した |
|---|---|---|
| 誤りか警告がある | 取っておいた誤りを出す | 取っておいた誤りを出し、コマンドの誤りを、ほかの件数に足す |
| ふつうの知らせだけ | コマンドの知らせを残す | コマンドの誤りを残す |

上書きしたコマンドのメッセージは、検索の件数を除いて、履歴に残す。
取っておいた client が終わったら、誤りと警告は操作中の client に引き継ぎ、ふつうの知らせは履歴だけにする（`Editor.passNotices`）。

本体が panic したときは、panic した goroutine が自分で recover し、端末を戻してから同じ値で panic を続ける（#114）。
Go の panic は、他の goroutine の recover では捕まえられないためである。
端末を戻す関数は、何度呼んでもよく、どの goroutine からも呼べる。
server と client を 1 つのプロセスで動かす構成（FR-60）では、goroutine ごとに次の手段で端末を戻す。

| goroutine | 端末を戻す手段 |
|---|---|
| `cmd/vi-imitation` のイベントループ | `guard` の recover |
| `internal/term` の goroutine と、client を動かす goroutine | `term.Terminal.RestoreOnPanic` |
| `internal/client` の、端末の入力を server へ送る goroutine（`forward`）と、端末を渡して子プロセスを動かす goroutine（`handover.go`） | goroutine の中の recover |
| `internal/editor`、`internal/server`、`internal/exthost` の goroutine と、タイマー（`time.AfterFunc`）の関数 | `recoverPanic` が呼ぶ `editor.Config.OnPanic`（`exthost.Config.OnPanic`） |
| 拡張機能との接続の goroutine | `rpc.WithPanicHook` に渡した `exthost.Config.OnPanic` |
| `internal/mux` の goroutine | `internal/server` の `Server.detectMux` が `mux.WithPanicHook` に渡した `editor.Config.OnPanic` |
| 外部のコマンドの出力を受け取る `os/exec` の goroutine | `internal/editor` の `limitedBuffer.Write` が defer する `Editor.recoverPanic` |

`internal/client` と `internal/term` を除く `internal` のパッケージでは、goroutine とタイマーの関数が `recoverPanic` を defer する。
defer していない箇所は、`internal/server` のテスト `TestGoroutinesRecoverPanic` がソースを読んで検出する（#914）。
標準ライブラリの関数だけを呼ぶ goroutine は、このテストの表 `noRecover` に、呼び出す関数と個数を付けて並べる。

このテストは、`cmd/vi-imitation` と `ext/childproc` の goroutine と、標準ライブラリの goroutine が呼び出す本体のメソッドを検査しない。
`exec.Cmd` の `Stdout` と `Stderr` に `*os.File` でない型の値を渡すと、`os/exec` は、別の goroutine からその値の `Write` を呼び出す。
端末を持つプロセスで本体の型を渡すときは、`Write` の中で `recoverPanic` を defer する。
git の出力を読む `internal/extmgr` の `gitOutput.Write` は、`recoverPanic` を defer しない。
`gitOutput` を使う `extmgr.Checkout` は、拡張機能のプロセスだけが呼び出し、拡張機能のプロセスは端末を持たないためである。

次の場合は、端末を戻せない。

- 標準ライブラリの関数だけを呼ぶ goroutine の panic
- シグナルを受けたときに server との接続を閉じる関数（`cmd/vi-imitation` の `clientUntil` が `context.AfterFunc` に渡すもの）の panic
- SIGKILL による本体の終了

標準ライブラリの関数だけを呼ぶ goroutine は、次のとおりである。

| 箇所 | 呼び出す関数 |
|---|---|
| `cmd/vi-imitation` の `signalContext` | シグナルの受信と、context の取り消し |
| `cmd/vi-imitation` の `newServerChild` | 起動した server の結果を渡すパイプの読み取り |
| `cmd/vi-imitation` の `startServerProcess`、`internal/exthost` の `startProcess`、`internal/mux` の `Tmux.OpenPopup` | 子プロセスを回収する `cmd.Wait` |
| `internal/extmgr` の `startWith` が使う `ext/childproc` の `OnSpawnThread` | 子プロセスを起動する `cmd.Start` |
| `internal/editor` の `runShell` と `internal/extmgr` の `startWith` が `cmd.Cancel` に入れた関数 | 子プロセスのグループへシグナルを送る `syscall.Kill` |
| 子プロセスの入出力を `bytes.Buffer` か `bytes.Reader` で受け渡す箇所 | 標準ライブラリの型の `Write` と `Read` |
| `internal/config` の `runManifestIO` | 宣言ファイルを読む `os.Stat` と `os.ReadFile` |
| `internal/exthost` の `Host.queryContext` | context の取り消し（`context.AfterFunc`） |
| `internal/mux` の `Herdr.call` | ソケットを閉じる `net.Conn` の `Close`（`context.AfterFunc`） |

これらの場合にも戻すには、親のプロセスが本体を子として起動し、終わった後に端末を戻す形が要る。
この形は、本体のプロセスを 1 個にする構成（基本設計 1「全体の構成」）を変えるので、採用しない。

herdr app の `:terminal.popup` の中継（`internal/client` の `RunRelay`、FR-356）は、本体とは別のプロセスで動き、goroutine の panic では端末を戻さない。
中継の端末はポップアップの窓のためだけに `hc run --rm` で起動したもので、中継が終わると消える。

server と client に分けた構成では、端末を持つのは client で、バッファを持つのは server である（基本設計 1.2「server と client」）。
server が異常終了すると、client は接続が切れたことで検出し、自分の端末を戻してから、server が終わったことを出して終わる（`internal/client` の `ErrServerLost`）。
client が異常終了しても、server とバッファは残り、他の client は動き続ける。
このため、server が panic すると、各 client の端末は戻るが、server の持つ未保存のバッファは失われる。

server と client を 1 つのプロセスで動かす構成（FR-60）でも、本体が panic すると、端末は戻り、未保存のバッファは失われる。
