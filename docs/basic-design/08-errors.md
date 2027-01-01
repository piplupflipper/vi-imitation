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
本体の情報の知らせ（「書き込みました」など）は、メッセージの行に出せなかったときのほかは、履歴に残さない。
Vim はこれも残す（[Vim との違い](../vim-differences.md)）。

履歴は、Ex コマンド `:messages` で、古い順に 1 件 1 行で表示する（Vim の `:messages`）。
名前は `:mes` まで省略できる。
2 件以上あれば、hit-enter の問いになる。
メッセージの行は、画面の半分までしか広がらない。
収まらなければ新しい側を残し、古い側を「（前の N 件は略）」の 1 行にする。
新しい側を残すのは、誤りが新しい側に溜まるためである。

本体の複数行のメッセージ（`:ls`、`:messages` の一覧）が hit-enter の問いで待っている間は、後から届いた知らせも、利用者が次のキーを打つまで上書きしない。
Vim の hit-enter の問いも、キーを打つまで一覧を残す。
対象の知らせは次の 2 種類で、どちらも履歴に残す。

- 拡張機能の `message/show`（`showExtMessage`）
- 利用者のキーによらずに起きた本体の知らせ（`showLaterMessage`）。`diff/start` で分割したペインの client が接続したときの「見比べます」と、見比べが終わったことの知らせなどがある

この制限が無いと、`diff/start` の直後に打った `:ls` の一覧が、続けて届いた「見比べます」に上書きされ、利用者が読む前に消える（#381）。
拡張機能の複数行のメッセージどうしでは、後のものが前のものを上書きする。

利用者のキーから始まらない知らせのうち次のものは、その知らせのもとになる操作をした client（以下、頼んだ client）にも出す（`internal/editor` の `Editor.showBoth` と `Editor.tellAsker`、#979）。

| 知らせのもと | 頼んだ client | 誤りと警告 | ふつうの知らせ |
|---|---|---|---|
| 拡張機能の `buffer/save` | その拡張機能へ最後に問い合わせを始めた client | 外で変わったファイルへの保存を断った誤り、E212、保存の前の処理の失敗など | 書き込んだ知らせ、整形を省いた知らせ |
| `:ext sync` と `:ext update` | コマンドを実行した client | 失敗 | 進み具合、件数、内訳のポップアップ |
| 外での変更 | バッファをタブに持つ client | E211、読めない誤り、W11〜W13 | 読み直した知らせ |

誤りと警告は、操作中の client に出し、頼んだ client にも出す。
頼んだ client だけに出すと、利用者が別の client を操作している間に、拡張機能の問いや次の知らせに替わり、利用者が読む前に消えるためである。
ふつうの知らせは、頼んだ client だけに出す。
頼んだ client が、操作中の client と同じか、終わっているか、記録に無ければ、どちらの知らせも操作中の client だけに出す。
どの client のタブでもないバッファの知らせも、操作中の client だけに出す。

頼んだ client のメッセージの行に知らせを出しても見えない間は、その client には出さず、後からも出さない（`Editor.hidesNotice`）。
次のどれかの間が、これに当たる。

- `:ls` などの複数行のメッセージを、hit-enter の問いで出している
- コマンドラインか検索を打っている
- どれかの client が問いを出している
- 外部のコマンド、マクロの再生、補完の候補、拡張機能の窓などを待っている
- キーマップの途中のキーが、時間切れで確定するのを待っている
- シェルの背面で止まっているか、`:terminal.popup` の窓を開いている

頼んだ client のメッセージの行に次のどれかが出ているときも、上書きしない（`Editor.yieldsTo`）。
利用者がその client に戻る前に消えるためである。

- 本体の誤りと警告
- 拡張機能の `message/show` の誤りと警告
- この規則で出した誤りと警告。ふつうの知らせでは上書きせず、後から届いた誤りと警告では上書きする。上書きする前の警告が履歴に無ければ、先に履歴へ残す（`Editor.noteShown`）。履歴に入る位置は上書きした時点なので、警告を出してから上書きするまでに別の誤りが履歴に残っていれば、その後ろになる

見えない間と、上書きしないときは、ふつうの知らせを履歴に残す。
`:ext sync` の進み具合だけは、履歴にも残さずに捨てる。
拡張機能の数が多いと、ほかの誤りが履歴の上限から押し出されるためである。

バッファを書き終えたか、外での変更を読み直したときに、そのバッファの誤りか警告が行に出ていれば、書き込んだ知らせか読み直した知らせに替える（`Editor.settleFailure`）。
操作中の client を含め、それが出ているすべての client で替える。
替えないと、書き終えた後も「書けません」が、ファイルが作り直された後も「もう存在しません」が残る。

- 替えるのは、ファイルに書いた（ファイルから読んだ）中身が、バッファの今の中身と同じときだけである。権限を上げた保存（基本設計 4.7「保存の先のディレクトリと権限の不足」）では、書き出しの間に拡張機能がバッファを編集し、その保存に失敗することがある。古い中身を書き終えても、新しい中身の失敗は替えない
- 替えるのは、上の表の誤りと警告のうち、同じバッファのものだけである。別のバッファのもの、`:ext sync` の失敗、利用者が実行したコマンドの誤りは替えない
- 画面に出さないバッファ（基本設計 4.4「画面に出さないバッファ」）を書き終えたときは、操作中の client の誤りを替えない。変えたファイルの一覧は、本体の誤りを上書きしないためである

頼んだ client には、改行のある知らせも 1 行にして出す。
複数行にすると hit-enter の問いになり、その client で次に打った `<CR>` か `<Space>` を、編集に使わずに捨てるためである。

W11〜W13 の問い（基本設計 6.7「外での変更の確認」）に利用者が答えたら、ほかの client に出ている、同じバッファの同じ変更の警告を消す（`Editor.clearAnswered`）。
ファイルを読み直せなかったときと、問いを出した client が終わって問いを取り下げたときは、食い違いが残っているので、消さない。

操作中の client と別の client が頼んだ誤りと警告は、履歴に 1 回だけ残す。
両方の client に出しても、1 回である。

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
