[基本設計](../basic-design.md) / 1. 全体の構成

### 1.2 server と client

段階 3 では、本体を server と client の 2 種類のプロセスに分ける（FR-58）。

| プロセス | 責務 | 責務の外 |
|---|---|---|
| server | バッファ、アンドゥの履歴、レジスターとその履歴、直前の検索、直前の `:s`、直前の `f`、マクロ、ドットリピート、拡張機能のプロセス、端末多重化ソフトを操作する `internal/mux`、client ごとのタブの並び、表示のデータ | 端末 |
| client | 端末（raw モード、代替画面、キーの解読、画面の出力） | 編集の状態 |

`internal/mux` は基本設計 1.3「端末多重化ソフトの操作」に、表示のデータは基本設計 6.7「拡張機能をまたぐ取り決め」にある。

client は次の 4 種類に分ける（要件定義 4.6「段階 3 の要件の出どころ」）。

| 種類 | 起動の方法 | 端末 | タブの行 | 関係する要件 |
|---|---|---|---|---|
| 編集の client | 利用者がペインで起動した `vi-imitation` | 持つ | 持つ | FR-58、FR-61、FR-62 |
| ポップアップの部品の client | server が中央のポップアップの中で起動する `vi-imitation -popup <部品の ID>`（#244） | 持つ | 持たない | FR-67 |
| ペインの部品の client | server が、拡張機能のリクエスト `pane/open` で開いたペインの中で起動する `vi-imitation -pane <部品の ID>`（#244） | 持つ | 持たない | FR-115 |
| 待つだけの client | `VI_IMITATION_SOCKET` のもとで起動した `vi-imitation` | 使わない | 持たない | FR-83 |

`pane/open` は基本設計 5.3「メッセージ」に、待つだけの client は基本設計 4.9「外部のコマンドとエディタの中で起動したエディタ」にある。

`:terminal.popup` のポップアップの中で起動した `vi-imitation` は、種類を分けずに編集の client とし、ポップアップの中にいるという属性だけを持たせる（FR-354、基本設計 1.2「ポップアップの中の client」）。
herdr app の `:terminal.popup` の中継（`vi-imitation -popup-relay`）は、この 4 種類に数えない。
中継は、server に繋いで、コマンドを実行したペインの入力を受けるだけで、画面もタブも持たないためである。
`client/hello` に載せる中継の種類は `relay` である（FR-356、#517、基本設計 1.3「任意のコマンドのポップアップ」）。

server は、部品の client ごとに、その部品を開いた編集の client（以下、元の client）を記録する。
部品の client で受けたキーと、一覧や木で選んだ結果は、元の client の操作として扱う。
操作中の client は、編集の client のうち最後にキーを受けたものである。
部品の client で受けたキーは、その元の client が受けたものとして数える。
このため、ファイラのペインやファジーファインダーのポップアップで項目を選んだ後に拡張機能が送る `editor/open` も、元の client のタブに開く。

拡張機能が後から届けるもの（`editor/open`、`message/show`、`choice/ask`、期限 0 の問い合わせの結果）は、操作中の client でなく、その拡張機能へ最後に問い合わせを始めた client に出す（PR #223）。
問い合わせは、`command/execute`、`provider/invoke` などである。
定義へ移動の応答を待つ間に別のペインで 1 キー打っても、結果は問い合わせたペインに出る。
始めた client が終わっているか、その拡張機能へまだ問い合わせていなければ（DAP の停止の知らせなど）、操作中の client に出す（`internal/editor` の `extView`）。
ただし、ヘルプの語の一覧の窓は、待つ間に別の client が同じ拡張機能を呼んでも、`:help` を実行した client に出す（`windowClient`、#791、基本設計 7.2「ヘルプの語の一覧」）。

拡張機能の問い（`choice/ask`、`input/ask`）は、元の client の画面と一緒に、ペインの部品の client の画面にも出すことがある（#409、`internal/editor` の `questionPane`）。
対象は、問い合わせがペインの部品の client のキーから始まった問いである。
そのペインが閉じたか、ペインの部品の client が終わっていれば、元の client の画面にだけ出す。

ホバー（`popup/show`）は、そのバッファをカーソルのあるタブに持つ client に出す。

server は、最後の編集の client が終わったら、残った部品の client（ファイラ、DAP のペインなど）を閉じてから終わる（FR-61）。
待つだけの client は、server の終わりを止めない。

キーの列の解釈と編集コマンドの実行（基本設計 3「キー入力の処理」）は、server のイベントループで行う。
マクロがキーの列を記録し（FR-05）、ドットリピートが解釈済みの値を記録する（FR-06）ので、どちらも解釈と実行を行う側に置く。
client は端末のバイト列をキーに解読し（`internal/term`）、キーを server へ送る。
ESC の単独と ESC で始まる列の区別は読み取りの時間に依存するので（基本設計 2「本体のパッケージ構成」）、解読は端末を持つ client に残す。

server は client ごとの画面の内容を組み立て、client へ送る。
送る単位は、`internal/ui` の格子の差分である（#190）。
server のイベントループは `internal/ui` の格子の全体を組み立て、ソケットの接続は、前回送った格子から変わった行だけを載せる。
client は届いた行を手元の格子に当て、`internal/term` が前回の格子とのセルの差分を端末へ出す。
もう一方の案（表示のデータを送り、client で格子に描く）は採らない。

この単位で、他の作業を止めた静かな状態で、要件定義 8.1「段階 3 で確かめることの判定の基準」の応答の基準を満たした（[段階 3 の計測](../measurements/stage3-client-server-latency.md) の 3 組目）。
1 組目と 2 組目は、数 ms の外れ値で p99 の遅れの基準を満たさなかった。
外れ値を調べたのは 3 組目の後の診断の回だけである（同じ文書の「外れ値の原因」）。
静かな状態の回の 1.5 ms 以上の外れ値 4 回は、server と client の GC と時刻が重ならなかった。
`go build` を繰り返す負荷を掛けた回では、外れ値が 247 回に増えた。
1 組目と 2 組目の外れ値も、同じマシンの他の作業が CPU を使ったためと推測する。
その時刻の回ごとの記録と GC の記録が無いので、この推測は確かめていない。

server は、画面とクリップボードへの書き込みを、client ごとの置き場（`internal/server` の `outbox`）に入れて別の goroutine で送る（#190）。
イベントループは送り終えるのを待たない。
読み取りの遅い client（固まったペイン）があっても、イベントループと他の client は止まらない。

画面とクリップボードへの書き込みは、どちらも最新の 1 つだけを置き、送る前に次が来たら古い方を捨てる。
OSC 52 でホストのクリップボードに残るのは最後の 1 つなので、クリップボードへの書き込みをまとめても、利用者から見た結果は変わらない。
`:!` の端末の受け渡しの依頼（FR-80、FR-117）は、捨てずに入れた順に置く（#226）。

送る順は、クリップボード、依頼、画面である。
依頼を入れた後に組み立てた画面は、必ず依頼の後に届く。
client は、端末を渡している間の画面を捨て、取り戻した後の最初の画面で全体を描き直すので、この順にする。

server と client は、server のソケット（Unix ドメインソケット）の上で JSON-RPC のメッセージをやり取りする。
メッセージの区切りは、基本設計 5.3「メッセージ」と同じ `Content-Length` のヘッダーである。
メッセージはどれも応答を求めない通知で、メソッドは次のとおりである（#190、`internal/protocol` の `socket.go`）。

| 向き | メソッド | 内容 |
|---|---|---|
| client → server | `client/hello` | 接続の最初のメッセージ。client の種類、端末の大きさ、起動の引数など |
| client → server | `client/stdin` | `client/hello` の直後に続ける、標準入力から読んだ中身の塊（FR-158、#301） |
| client → server | `client/event` | キー、貼り付け、端末の大きさの変化 |
| client → server | `client/focus` | 端末のフォーカスの変化（FR-415、#669） |
| server → client | `input/mode` | 端末から読んだ入力を、解読せずに送るか、解読したキーで送るかの依頼（#517） |
| server → 中継 | `relay/input` | herdr app の `:terminal.popup` の中継へ、中のコマンドの端末に書くバイト列 `data`（base64）（#517） |
| server → client | `screen/draw` | 画面の格子の差分（変わった行）、カーソル、端末にマウスの報告を求めるか `mouse`（#343） |
| server → client | `clipboard/set` | ホストのクリップボードへの書き込みの依頼（FR-56） |
| server → client | `server/exit` | 接続を閉じる前の終わりの知らせ |
| server → client | `terminal/run` | 端末を子プロセスへ渡してコマンドを実行する依頼（#226） |
| server → client | `terminal/reclaim`、`terminal/release` | `:!` の実行中に端末を取り戻す依頼と、子プロセスへ渡し直す依頼（FR-117、#226） |
| client → server | `terminal/done`、`terminal/released` | コマンドが終わったことと、渡し直したことの知らせ（#226） |
| server → client | `terminal/suspend` | 端末を戻してから、client のプロセスグループの全体を止める依頼（FR-453、#751） |
| client → server | `terminal/suspended` | `fg` で続いたことの知らせ（FR-454、#751） |

`client/hello` には、次の項目を載せる。

- client の種類。`edit`、`popup`、`pane`、`wait` のどれかで、herdr app の `:terminal.popup` の中継は `relay` である（#517）
- 端末の大きさ
- 編集の client の起動の引数のファイルと `-R`（#201）
- ペインの ID、作業ディレクトリ、環境変数（#215）
- 待つだけの client が開くファイルと、タブを開く先の client の識別子 `parent`（#226）
- client が扱える機能の列 `features`（#226）
- 部品の client が描く部品の ID `view`（#244）。元の client は載せず、server が部品から求める
- 起動の引数の `-` で標準入力を読んだことを表す `stdin`（#301）。true なら、続けて `client/stdin` を送る（基本設計 1.2「標準入力から読んだ中身」）
- 起動の引数の `+{行番号}` の行番号 `line`（#325）
- `-remote` で起動したことを表す `remote` と、`-remote-tab` で起動したことを表す `remoteTab`（#325、基本設計 4.9「下のペインのエディタでファイルを開く `-remote`」）。`remoteTab` は `remote` と一緒に立てる。古い server は `-remote` として扱う
- `:terminal.popup` のポップアップの中で起動したことを表す `inPopup`（#325、基本設計 1.2「ポップアップの中の client」）

ほかのメソッドの引数と条件は、次のとおりである。

- `client/event` は、マウスの出来事のキーに、その client の画面の位置 `mouseRow` と `mouseCol` を載せる（#343、基本設計 3.4「マウス」）。`input/mode` で依頼された間は、端末から読んだバイト列を解読せずに `raw`（base64）で送る（#517）
- `input/mode` は、`raw` が true なら解読せずに送る依頼である。既定では、解読したキーで送る。`client/hello` の `features` に `rawInput` を宣言した編集の client にだけ送る（#517、基本設計 1.3「任意のコマンドのポップアップ」）
- `relay/input` の `data` は、コマンドを実行した client の `client/event` の `raw` をそのまま載せる（#517）
- `server/exit` の理由が空なら、正常な終わり（`:q` など）である
- `terminal/run` は、`:!` と権限を上げた保存で使う（基本設計 4.7「保存の先のディレクトリと権限の不足」、基本設計 4.9「外部のコマンドとエディタの中で起動したエディタ」）
- `terminal/suspend` は、`<C-z>` と `:suspend` で送る（基本設計 4.9「シェルの背面への移動」）。`client/hello` の `features` に `suspend` を宣言した編集の client にだけ送る
- `terminal/suspended` は、client が止まれなかったときは、理由を `err` に載せてすぐに返す

server は、最初のメッセージが `client/hello` でない接続と、受け付けない種類の client の接続を閉じる。

画面の格子の大きさには、メモリを使い切る値を防ぐ上限を置く。
上限は 1 辺 10000、セルの数 200 万である（`protocol.MaxWidth`、`protocol.MaxHeight`、`protocol.MaxCells`）。
根拠は、この 3 つの定数の doc コメントにある。
server は端末の大きさを断らず、`client/hello` と `client/event` の大きさが上限を超えれば上限へ切り詰めて格子を作る（`protocol.ClampSize`）。
実際の端末で起こりうる大きさ（2100 列 20 行など）は切り詰めない。
0 以下の大きさの変化は捨てる。
client は、上限を超える画面を受けたら接続を誤りとして閉じる。
正しい server からは、上限を超える画面は届かない。

対応していないメソッドの通知は、接続を切らずに読み飛ばす。
バージョンの違う server と client が繋いでも、編集を失わないためである。

client は、`server/exit` を受けずに接続が閉じたら、server が異常終了したとみなす。
このとき、端末を戻した後に標準エラー出力へ 1 行出して、0 でない終了コードで終わる。
理由付きの `server/exit` でも、理由を出して 0 でない終了コードで終わる。

待つだけの client（FR-83）と `:!` の端末の受け渡し（FR-80）の問いと応答は、JSON-RPC のリクエストと応答でなく、引数に `id` を持つ通知の組にする（#226）。
`:!` の端末の受け渡しの組は、`terminal/run` と `terminal/done`、`terminal/release` と `terminal/released` である。
シェルの背面への移動の `terminal/suspend` と `terminal/suspended` も、同じ形の組である（#751）。
待つだけの client の受け付けの結果は、`client/hello` の応答でなく、開けなかったときの理由付きの `server/exit` で知らせる。
すべてが通知なので、対応していないメソッドを読み飛ばす取り決めがそのまま使える。

tmux の window ごとの server は、本体をビルドし直した後も残る。
このため、新しい client が古い server に、古い client が新しい server に繋ぐことが起こりうる。
バージョンの違う server と client は、次のとおりに扱う（#226）。

- `client/hello` にはバージョンを載せず、バージョンが違っても繋ぐ。編集の client を断ると、利用者は残った server を終わらせるまで、その window で編集できないためである
- 応答の要るメッセージ（読み飛ばされると相手を待ち続けるもの）は、機能の名前で宣言させる。client は `client/hello` の `features` に扱える機能を並べ、server は宣言した機能のメッセージだけを送る
- 機能 `terminal` は、`terminal/run`、`terminal/reclaim`、`terminal/release` に応えることを表す。宣言の無い client での `:!` と権限を上げた保存は E319 にする
- 応答の要らない通知（画面、クリップボード）は、宣言なしで送り、対応していない側は読み飛ばす
- 新しい client が古い server に待つだけの client として繋ぐと、古い server は理由付きの `server/exit` で断る。待つだけの client は 0 でない終了コードで終わり、git はコミットをやめる

`id` を引数に持つ通知の組（問いと応答）は、次の共通の取り決めに従う（#236）。
部品の client（FR-66、FR-67）の問い合わせと、拡張機能のポップアップの知らせ（基本設計 5.3「メッセージ」の `view/*`）も、この取り決めに合わせる。

| 項目 | 取り決め |
|---|---|
| 宣言 | 応答の要る問いは、扱える機能の名前を宣言した相手にだけ送信 |
| `id` の範囲 | 問いを送る側が 1 から 1 ずつ増やす、0 でない整数 |
| 誤り | 応答の通知に持たせる誤りの文。空なら成功 |
| 取り消し | 問いを送った側が同じ `id` で送る、対の取り消しの通知 |
| 応答しない相手 | 接続が閉じたら、応答が無いものとして処理。期限は無し |

応答の要る問いは、受ける側が扱える機能の名前を宣言した相手にだけ送る。
client は `client/hello` の `features` で宣言する（`terminal` など）。
拡張機能のポップアップは、開いた拡張機能が `popup/open` を送ったことを宣言の代わりにする。

`id` は、JSON の数で、Go の `uint64` である。
向きごとに別に数え、使い回さない。
0 は「`id` が無い」の意味にとっておく。
拡張機能のポップアップの ID（`ext.ViewID`）は server の中で一意にし、client をまたいで同じ番号を付けない。

誤りの文は、`terminal/done` では `err` に載せる。
通知には応答できないので、JSON-RPC の誤りの応答は使わない。
対応する問いの無い `id` の応答は捨てる。

取り消しの通知は、ポップアップでは `view/close` である。
端末の受け渡しには、取り消しの通知が無い。
受けた側は、取り消した問いの応答を送らなくてよい。
取り消しと応答は行き違うので、送った側は取り消した後に届いた応答を捨てる。

接続が閉じたら、その接続へ送った問いはすべて応答が無いものとして扱う。
`internal/editor` の `removeClient` が、ポップアップを閉じ、端末の受け渡しの記録を破棄する。
利用者の操作を待つ問いがあるので、期限は置かない。

server のソケットのパスは、次の順に決める（FR-59）。

1. 環境変数 `VI_IMITATION_SOCKET`（FR-82）があれば、そのパス
2. tmux の中（環境変数 `TMUX` がある）なら、`tmux display -p -t "$TMUX_PANE" '#{socket_path}:#{window_id}'` の結果から作った名前
3. herdr の中なら、herdr のタブの ID から作った名前
4. どれでもなければ、プロセス ID と乱数から作った名前で、server と編集の client を 1 つのプロセスで動かす（FR-60）

herdr app の中では、規則 3 の次に、端末のラベルにあるタブの ID から名前を作る（#440、基本設計 1.3「herdr app」）。

規則 2 の `-t "$TMUX_PANE"` は省けない。
`-t` を省くと、起動したペインの window でなく、アクティブな window の ID が返る（2026-11-18 に tmux 3.4 で確認）。
`new-window -d` や、server が `split-window -d` で開いたペイン（基本設計 1.3「端末多重化ソフトの操作」）で起動したときに、別の window の server に繋いでしまう。
`TMUX_PANE` には、ペインの子プロセスにペインの ID が入る（tmux 3.4 の `tmux(1)` の「The pane ID is passed to the child process of the pane in the TMUX_PANE environment variable」）。

tmux の window の ID は、1 つの tmux のサーバーの中で一意である（同じく `tmux(1)` の「Sessions, window and panes are each numbered with a unique ID」）。
`tmux -L` で別の tmux のサーバーを動かすと ID が重なりうるので、名前には tmux のサーバーのソケットのパス（書式の `socket_path`）も含める。

名前にセッションの ID は含めない。
グループにしたセッション（`new-session -t`）では、同じペインの `#{session_id}` が、セッションを足したり消したりするたびに変わった（2026-11-18 に tmux 3.4 で確認）。
セッションの ID を含めると、同じ window で後から起動した `vi-imitation` が別の名前を作り、2 つ目の server を起動してしまう。
window の ID だけなら、セッションに依らずに「tmux の window ごとに 1 つ」の server を指せる。
リンクした window（複数のセッションに出ている同じ window）は、1 つの server になる（PR #188）。

名前は、これらの文字列のハッシュで作る。
ソケットのパスの長さの上限（103 バイト、基本設計 6.2「MCP」）に収めるためである。
`mux.Mux.Unit` の文字列（`<ソケットのパス>:<window か タブの ID>`）の SHA-256 の 16 進の先頭 16 桁に、`u-` を付けた名前にする（#201、`server.UnitDirName`）。

herdr のプロセスは、自分のペインの ID（`HERDR_PANE_ID`）を herdr の socket API の `pane.get` に渡し、返るペインの `tab_id` から自分のタブの ID を得る（#184、基本設計 1.3「端末多重化ソフトの操作」）。
名前には、tmux と同じく herdr のソケットのパス（`HERDR_SOCKET_PATH`）も含める。
herdr 0.9.0 のポップアップの中のプロセスには、`HERDR_PANE_ID` などの環境変数が入らなかった（2026-11-18 に確認、#177 の「参考」）。

server ごとにディレクトリ `<名前>/` を作り、その下に server のソケット `server.sock` とロックのファイル `server.lock` を置く（#201）。
MCP のソケット `mcp.sock` は、プロセス ID と乱数の名前の、別のディレクトリに置く（基本設計 6.2「MCP」）。
`mcp.sock` を `<名前>/` へ移すのは、中継コマンドが server を見つける規則（基本設計 6.2「MCP」）と合わせて行う。

`<名前>/` は、`$XDG_RUNTIME_DIR/vi-imitation/` の下に置き、使えなければ一時ディレクトリの `vi-imitation-<利用者 ID>/` の下に置く。
`$XDG_RUNTIME_DIR` を使うのは、既にある絶対パスのディレクトリのときだけである。
ソケットのパスが 103 バイトを超える置き場所も使わない（#201、`server.SocketPathForUnit`）。

親のディレクトリ（`$XDG_RUNTIME_DIR/vi-imitation/` と `vi-imitation-<利用者 ID>/`）と `<名前>/` は、無ければ権限 0700 で作る。
既にあれば、次の条件をすべて確かめてから使い、満たさなければ使わない。
基本設計 6.2「MCP」の `$XDG_RUNTIME_DIR/vi-imitation` の検査と、条件は同じである。

- シンボリックリンクでないディレクトリである
- 持ち主が本体の実効ユーザー ID である
- 他の利用者の権限が無い

MCP のソケットのディレクトリは、既にあるものを使わず、プロセス ID と乱数の名前で新しく作ることで安全を保つ。
server のディレクトリは、同じ window の他の client が見つけられるように名前を決めておく必要がある。
このため、新しく作る代わりに持ち主と権限を検査する。
一時ディレクトリで他の利用者が先に同じ名前を作った場合は、持ち主の検査で使わずに失敗し、そのことをメッセージに出して 1 つのプロセスで動かす。

tmux、herdr、herdr app の中なのに server を使えないときは、理由を起動後のメッセージで知らせて 1 つのプロセスで動かす。
window かタブの ID を得られないとき、どちらのディレクトリも使えないとき、server を起動できないとき、待つ上限までに server に繋げないときが、これに当たる（`connectAuto`）。

`vi-imitation` を起動すると、まず上の規則でソケットのパスを決め、そのパスの server に繋いでみる。
繋がれば編集の client として動き、繋がらなければ自分の子として server を起動してから繋ぐ。
`VI_IMITATION_SOCKET` の指す server がもう無い（シェルが server より長く残った）ときは、規則 1 を飛ばして規則 2 以降で決める。
この手順は `cmd/vi-imitation` の `autostart.go` にある（#201）。

client は、server を内部用のオプション `-server <パス>` で、新しいセッション（`setsid`）の子として起動する。
新しいセッションは、新しいプロセスグループにもなる。
他の client が繋いでいるので、client が終わったときに server を終わらせない（FR-61）ためである。
標準入出力は `/dev/null` にし、端末の SIGHUP と SIGINT が server に届かないようにする。

`<名前>/` の下のロックのファイル `server.lock` に `flock` を掛けた側だけが server になる。
同じ window の 2 つのペインで同時に起動したときに、server が 2 つ起動しないようにするためである。
ロックを取った server は、繋げない古い `server.sock`（server が SIGKILL で終わった後に残ったもの）を消してから `bind` する。

ロックは server の側が取る。
client はロックを取らずに server を起動する。
起動した server は、ロックを取れたか（`ready`）、取れなかったか（`locked`）、起動の誤りかを、3 番のファイル記述子のパイプで 1 行知らせる。
ロックを取れなかった server はすぐ終わり、その client は、ロックを取った server のソケットに繋げるまで待つ。

ロックを持つのは、起動の途中か、終わりの途中の server である。
終わりの途中の server は、ソケットを閉じた直後、拡張機能を止める（数秒かかりうる）前にロックを外す。
client は、ロックを取れなかった後 200 ms 繋げなければ、もう一度 server を起動する。

ロックを取れなかった側を含めて、client が待つ上限は、全体で 5 秒である（`startTimeout`）。
実装の前の設計では、ロックを取れなかった側は 1 秒まで待つとしていた。
これより長くしたのは、server が起動で設定と宣言ファイルを読み、`-race` のテストでは 1 秒を超えうるためである。

server は起動の引数のファイルを持たない。
編集の client は、引数のファイルの絶対パスと `-R` を `client/hello` に載せる。
server は、その client を繋いだ後、イベントループを動かす前に、その client の操作としてファイルを開く。
同じ window でほぼ同時に起動した 2 つの client で、server を起動した側の引数のファイルが、先に繋いだ他方のペインに開くことを避けるためである。
開けなければ、理由付きの `server/exit` を送って終わる。

server は、最初の編集の client を 10 秒（`firstClientTimeout`）まで待ち、来なければ終わってソケットを消す。
server を起動した client が、繋ぐ前に終わった（`kill -9`、ペインを閉じた、待つ上限を過ぎた）ときに、誰も繋がない server が残らないようにするためである。
この 10 秒は、受け付けた接続のどれからも何も読めない時間で数える（#301、基本設計 1.2「標準入力から読んだ中身」）。

終わる途中の server に繋いだ client は、断られたら接続をやり直す（#625）。
server は、最後の編集の client の接続が切れてから、イベントループがそれを検出して戻り、ソケットを閉じるまでの間も接続を受け付ける。
tmux の最後の window をエディタごと閉じてすぐに開き直すと、tmux のサーバーも終わって window の ID が `@0` に戻り、ソケットのパスが前の window と同じになる。
このとき、新しい client がこの間の server に繋ぎうる。

後から繋いだ編集の client をイベントループへ足す前に server が終わり始めたら、server はその client を理由 `server.EndingReason`（「server が終わる途中だった」）の `server/exit` で断る。
client は、最初のメッセージがこの理由の `server/exit` なら、接続を閉じて 10 ms 後に、上の手順（繋いでみる、繋がらなければ server を起動する）からやり直す。
最初の手順を始めてから 5 秒（server の起動を待つ上限と同じ）を過ぎて断られたら、やり直さずに理由を出して終わる。

この 5 秒は、断られた時点でだけ確かめる（`connectStarted` の期限は `connectOrStart` へ渡していない）。
5 秒の直前に始めたやり直しの中でも、window の ID を得る待ち（2 秒まで）と server の起動の待ち（5 秒まで）は、それぞれの上限まで続く。
このため、画面が出るまでは最大でおよそ 12 秒（5 + 2 + 5 秒）かかりうる。
12 秒は、server が `client/hello` に最初のメッセージを返すまでの時間を除いた値である。

理由の無い `server/exit` で断ると、client は `:q` で終わったものとみなし、画面を出さずに終了コード 0 で終わってしまう。
また、server はイベントループが戻った後にソケットを閉じるので、新しい接続を受け付けない形にしても、閉じる前に繋いだ client は残る。
このため、client の側で理由を見分けてやり直す。

#### 標準入力から読んだ中身

起動の引数の `-`（FR-158）は、標準入力の中身を、名前の無いバッファとして開く（`cmd/vi-imitation` の `stdin.go`、#301）。
Vim 9.1 の動作は、2026-11-20 に tmux の中で `vim -Nu NONE -n -` を起動し、`tmux capture-pane` で確かめた。

標準入力を読むのは、起動した client（編集の client か、`VI_IMITATION_SOCKET` のもとの待つだけの client）である。
client は、終わり（EOF）まで読んでから、ファイルを開くときと同じ手順（上の規則 1〜4、server の起動とロック）で server に繋ぎ、中身を送る。
server は、ファイルと同じく、その client を繋いだ後にその client のタブとして開く。
`-connect` でも同じ手順で読む。
`-listen` と `-server` では誤りにする。

読む前に、標準エラー出力へ「vi-imitation: 標準入力から読んでいます...」を 1 行出す。
Vim 9.1 は「Vim: Reading from stdin...」を、標準エラー出力が端末なら標準出力へ、そうでなければ標準エラー出力へ出す（`2>/dev/null` を付けると出なかった）。
本体は標準出力が端末のときだけ読むので、標準エラー出力へ出しても見え方は同じになる。

編集の client は、標準出力が端末でなければ、標準入力を読まずに、`-` を書かないときと同じ誤りで終わる。
Vim 9.1 は「Vim: Warning: Output is not to a terminal」を出して、画面の出力を端末でない標準出力へ書き続けた。
本体は、`-` を書かないときも、標準出力が端末でなければ起動しないので、その扱いに合わせた。
読む前に確かめるのは、読んでから断ると読んだ中身を失うためである。
同じ理由で、キーを読む `/dev/tty` も読む前に開く。

待つだけの client は端末を使わないので、端末を確かめない。
`VI_IMITATION_SOCKET` があっても、その server に繋げなければ（server より長く残ったシェルの古い環境変数）、エディタとして動く。
このため、読む前に繋げるかを試し（`serverAlive`）、繋げなければ端末を確かめる。
`serverAlive` は、繋いだら何も送らずに閉じる。

読み終えたら、キーを読む端末として `/dev/tty` を開く。
画面は標準出力へ描く。
`:!` の子プロセスの標準入力もこの端末にする。
Vim 9.1 は、読み終えた後に標準入力を標準エラー出力の複製に付け替える。

読む間に SIGINT（端末の `<C-c>`）を受けたら、読んだ中身を捨て、終わりまで読み続けてから空の名前の無いバッファで開く。
Vim 9.1 で、SIGINT を無視する書く側（`trap '' INT`）につないで `<C-c>` を打つと、書く側が閉じるまで読み続け、その後に空の、変更の無いバッファで開いた。
ふつうは書く側（`tail -f` など）も同じ前面のプロセスグループで `<C-c>` を受けて終わるので、そこで読み終わる。
読む間の SIGTERM と SIGHUP は、既定の動作で終わる。
端末をまだ変えていないので、戻すものが無い。

`-` はほかのファイルと一緒に書けず、2 つ書くこともできない。
Vim 9.1 の `vim - a.txt`、`vim a.txt -`、`vim - -` は、どれも「Too many edit arguments」で終了コード 1 になった。
本体は「編集の引数が多すぎる: "a.txt"」のように 2 つ目の引数を示し、標準入力を読まずに終了コード 1 で終わる。
名前が `-` のファイルは、`./-` と書けば開ける。

中身は `buffer.New` で行に分けるので、末尾の改行と不正な UTF-8 の扱いは、基本設計 4.1「位置の表し方」のとおりである。
標準入力のためだけのバッファの種類は作らず、`:tab.new`（基本設計 4.4「バッファの切り替えとジャンプリスト」）と同じ名前の無いバッファにする。
`:w ファイル` で名前が付き、`:set filetype=` で種類を決められる。

名前の無いバッファは、`internal/editor` の `newUnnamedBuffer` 1 か所で作る。
起動したときと client を繋いだときの空のバッファ、待つだけの client の空のタブ、`:tab.new`、標準入力の中身などが、これに当たる。
`newStdinBuffer` は、それに未保存の変更の扱いと `-R` を足すだけである。
こうすると、名前の無いバッファの扱いを後で変えても、標準入力の処理にも反映される。

中身が空でなく、`-R` も無ければ、未保存の変更がある扱いにする。
Vim 9.1 で、`printf 'hoge\nfuga\n' | vim -` の `&modified` は 1 だった。
`vim -R -` と、空の入力と、改行 1 つの入力では 0 だった。
本体も、`-R` のときと、中身が空（行が 1 つで、その行が空）のときは、変更の無い扱いにする。
`-R` では編集の禁止の状態で始まる（FR-119）。
変更の扱いはアンドゥの履歴に足さない（`buffer.Buffer.MarkUnsaved`）ので、`u` で読んだ中身は消えない。
Vim 9.1 も「Already at oldest change」と出した。

ソケットでは、`client/hello` に `stdin: true` を載せ、続けて `client/stdin` の通知で、中身を 1 MiB ごとの塊に分けて送る。
塊は、中身のバイト列 `data` と、その塊の後に続くバイト数 `rest` を持ち、`rest` が 0 の塊で終わる。
JSON の文字列は不正な UTF-8 を表せないので、`data` は base64 にする。
空の中身でも、空の塊を 1 つ送る。
塊に分けるのは、ソケットの 1 件の上限（64 MiB、基本設計 5.3「メッセージ」と同じ）を超えるためと、送る側と受ける側の一時的な複製を小さく保つためである。

server は、最初の塊の `data` と `rest` から分かる全体の大きさ（1 GiB まで）のメモリを先に確保し、塊をコピーし直さずにつなぐ。
塊の間に別の通知が来るか、`rest` が前の塊と合わなければ、その接続を断る。
塊をすべて受けてから、`client/hello` を受けたものとして扱う（`protocol.Hello.Stdin`）。

server が `client/hello` を待つ上限（5 秒）は、何も読めない時間で数える（`server` の `helloContext`）。
`client/hello` を送らない接続は、5 秒で断る。
2026-11-20 の手元の計測で、300 MiB の入力の画面が出るまでの時間は、`-listen` と `-connect` の構成で約 2.7 秒、1 つのプロセスの構成で約 1.1 秒で、送るのに約 1.6 秒かかった。
900 MiB 級では 5 秒を超えうるので、接続の始めからの時間では数えない。

自動で起動した server が最初の編集の client を待つ 10 秒（`server.Server.FirstClientTimeout`）も、受け付けた接続のどれからも何も読めない時間で数える（`server` の `idleExpired`）。
最初の client は、中身をすべて受けてから、繋いだ client として渡される。
`Serve` の始めから数えると、新しい tmux の window で最初に実行した `git log | vi-imitation -` が、遅い送りの間に 10 秒を超え、server が終わる。
100 MiB を `CPUQuota=5%` で送ったときに、この場面を確かめた。

1 つのプロセスの構成（FR-60）では、読んだ中身をコピーせずに server に渡す。

client は、読んだものを 1 MiB の塊に溜め、読み終えたら大きさちょうどの文字列へコピーしてから GC で塊を回収する。
1 つの領域を倍々に広げる形では、最後に余った領域がバッファの行ごと残る。
塊を回収しないと、server へ送る間の一時的な複製が溜まった。

client は、server へ送り終えたら、中身への参照を切り、`debug.FreeOSMemory` で領域を OS へ返す。
返さないと、100 MiB の入力で、client が入力の約 2 倍の RSS を約 4 分持ち続けた。
返す形では、2026-11-20 の手元の計測で、開いてから 8 秒後の client の RSS は約 12 MB だった。

古いバージョンの server は、`client/hello` の `stdin` と `client/stdin` に対応していないので読み飛ばし、名前の無い空のタブで開くと考えられる（未確認）。
対応していないメソッドを読み飛ばす取り決めからの推測である。
この場合、中身は失われるが、編集の client は断られない。

2026-11-20 に、1 行 80 バイトの入力で、本体の最大の RSS（`/usr/bin/time -v`）を測った（手元の 1 回ずつの計測）。
同じ 300 MiB をファイルとして開いたときは 1227 MiB だったので、server の側の大きさは、ファイルを開くときとおよそ同じである。

| 構成 | 入力 | client の最大の RSS | server の最大の RSS |
|---|---|---|---|
| 1 つのプロセス（FR-60） | 300 MiB | 1209 MiB（client と server の合計） | — |
| `-listen` と `-connect` | 300 MiB | 619 MiB | 1273 MiB |
| `-listen` と `-connect` | 900 MiB | 1820 MiB | 3617 MiB |

#### 編集の client の接続と終了、1 つのプロセスの構成

server は、編集の client を何個でも同時に繋ぐ（FR-62、#215）。
server のソケットに届いた接続は、接続ごとの goroutine で `client/hello` を 5 秒まで待つ。
編集の client なら、最初のものはイベントループを動かす前に足し、後のものはイベントループへ渡して足す（`editor.Editor.Attach`）。
後から足した client の引数のファイルは、イベントループの中で、その client の操作としてタブに開く。
開けなければ、その client だけに理由付きの `server/exit` を送って閉じる。

待つだけの client（`wait`）は、基本設計 4.9「外部のコマンドとエディタの中で起動したエディタ」のとおりに受け付ける（#226）。
部品の client（`popup`、`pane`）は、基本設計 1.2「部品の client」のとおりに受け付ける（#244）。
対応していない種類の client は、理由付きの `server/exit`（`server.UnsupportedReason`）を送って閉じる。
1 つのプロセスの構成（FR-60）でも、ソケットで繋いだ編集の client を同じく足す。

client は、`client/hello` にペイン、作業ディレクトリ、環境変数を載せる（#215）。
server のプロセスの環境は、server を起動した最初の client のペインと作業ディレクトリを持ち続けるので、client ごとの値はそこから得られないためである。

| 項目 | 中身 | server の使い方 |
|---|---|---|
| ペイン | tmux の中なら `TMUX_PANE`、herdr の中なら `HERDR_PANE_ID`、herdr app の中なら `HC_TERMINAL_ID` | その client のペインへフォーカスを移すときの移動先（FR-63） |
| 作業ディレクトリ | client の `os.Getwd` | その client で実行した `:e` などの相対パス、`:ls` の名前、外部のコマンド（`:{範囲}!`、`:r !`）の作業ディレクトリ |
| 環境変数 | `TMUX_PANE`、`HERDR_PANE_ID`、`HERDR_TAB_ID`、`HC_TERMINAL_ID` のうち client にあるもの | その client で実行した外部のコマンドの環境変数。server の環境の後に足して上書き |

見比べなどのために server が分割したペインの編集の client は、待ちの印の環境変数 `VI_IMITATION_SPLIT`（`editor.EnvSplit`）も載せる（#245）。
この印は server が読んで外し、外部のコマンドへは渡さない。

イベントループの中の client ごとの状態の持ち方、共有する状態、問いと外部のコマンドの扱いは、`internal/editor` の `clients.go` の doc コメントにある。

画面に関わる状態は client ごとに持つ（`viewFields`）。
描画の部品、カーソルのあるタブ、裏のタブ、ジャンプリスト、メッセージ、ホバー、レジスターの一覧の窓、キーマップの途中の状態などである。
曖昧なキーの列を確定させる時間切れも、client ごとに数える。

描画は、キーや拡張機能のイベントを 1 件処理するたびに、繋いでいるすべての client の画面を組み立てる。
どの client の画面が変わったかは調べない。
変わっていない行は、ソケットで送らない。

client が `:q` などで最後のタブを閉じたら、その client にだけ `server/exit` を送って閉じ、ほかの client は続ける（FR-114）。
最後の client が終われば server が終わる（FR-61）。

`:qa` の範囲は、設定 `quitAll.allClients`（基本設計 7.3「設定の表と実行中の変更」）で決まる。
既定では、`:qa`、`:wqa`、`:xa` は、コマンドを実行した client のタブだけを閉じる（FR-124、基本設計 4.4「バッファの切り替えとジャンプリスト」）。
設定が真なら、すべての編集の client のタブを閉じてすべての client を終える（FR-399、`internal/editor` の `save.go` の `quitServer`）。

`quitAll.allClients` が真のとき、client を外す順は client の一覧の順である。
最後の 1 つを除く client には `server/exit` を送り、最後の client が外れたら server が終わって残りの接続を閉じる。
各 client が開いたペインの部品とポップアップは、その client を外すときに閉じる。
ほかの client が問いを出している間は、答えるまでほかの client のキーを待たせるので、その間に実行した `:qa` は問いに答えた後に行う。
ペインの部品とポップアップの中で実行した `:qa` は、部品を閉じて元の client のタブで行うので、同じく全体を終える。

`quitAll.allClients` が真で `!` が無ければ、server のすべてのバッファ（どのタブでもないバッファを含む）の未保存の変更を確かめる。
未保存の変更があれば、カーソルのあるタブなら `E37`、ほかのバッファなら名前を入れた `E162` で閉じない。
ほかの client のタブなら、別の client のタブを開くときと同じく、そのペインへフォーカスを移す（FR-63）。
`:wqa` と `:xa` は、`:wa` と同じく server のすべてのバッファを書き出してから終える。

端末の入力が閉じた client（ペインを閉じた、client が異常終了した）は外す。
その client のタブのうち、未保存の変更の無いバッファは閉じる。
未保存の変更のあるバッファは、変更を失わないように、どのタブでもないバッファとして残して、ほかのすべての client に知らせる。
残したバッファは、`:b` でタブにできる。

client が終わったら、拡張機能がその client のために開いたペインも閉じる（FR-400、#604、`internal/editor` の `removeClient`）。
最後のタブを閉じて終わったときも、端末の入力が閉じて外したときも、同じ処理をする。
`pane/open` のペインの部品は、元の client の部品として持っているので一緒に閉じる（基本設計 1.4「ポップアップとペインの表示の部品」）。

拡張機能のリクエスト `diff/start` が分割したペインの編集の client は、繋いだときに元の client を記録する（`clientView.origin`、`adoptOrigin`）。
この場合の元の client は、見比べの相手のタブを持つ、ペインを割られた client である。
`diff/start` を受けたときの `extView` の client ではない。
元の client が終わったら、分割したペインの client のタブをすべて閉じて、理由の無い `server/exit` を送る（`closeDerived`）。
閉じた client を元の client にしたペインも、同じ処理で続けて閉じる。
`:diffsplit` の client は元の client を記録せず、閉じない（基本設計 6.8「diff」）。

分割したペインの client に、未保存の変更のあるタブがあれば、閉じずに残し、その client のメッセージの行に知らせる。
その client が最後の client で、接続が切れた client から残した、どのタブでもない未保存のバッファがあるときも残す（`unsavedOrphans`）。
閉じると server が終わって変更を失うためである。
`ext-git` の `TestChangesLastClientInTmux` が、この場面を確かめる。
この場面で、元の client の接続が切れて終わったのなら、残したことは `loseClient` の知らせが 1 回だけ出す。
それ以外で元の client が終わったのなら、残した client のメッセージの行に知らせる。

確認の問いと選択肢の問いは、問いを出した client にだけ出し、答えるまでほかの client のキーを待たせる。
待たせている client には「client N の問いの答えを待っています」を出す。
問いを出した client が終わったら、問いをほかの client へ移さずに取り下げ、ほかのすべての client に知らせる。
ほかの client の利用者は、問いがどのファイルのものかを判断できないためである。
取り下げた問いの答えは、確認の問いでは n、選択肢の問いでは取り消しである。
書き込みと読み直しの問いでは、`<Esc>` と同じく何もしない。

応答の計測（要件定義 8.1「段階 3 で確かめることの判定の基準」）のために、次のオプションを持つ（#190）。
これを使うと、tmux と herdr の外でも server と編集の client を別のプロセスで動かせる。
利用者向けの機能ではない。

- `-listen <パス>` は、server だけを指定したソケットで起動する。この server は端末を使わず、最後の編集の client が終わると終わる
- `-connect <パス>` は、指定したソケットの server に編集の client として繋ぐ。引数のファイルも取り、繋いだ client のタブに開かせる（#245）

`-connect` の client は、ペイン、作業ディレクトリ、環境変数も、他の編集の client と同じく `client/hello` で知らせる。
server が見比べのために分割したペインの client（基本設計 6.8「diff」）も、`-connect` で繋ぐ。

server は、最後の編集の client の接続が切れたら、部品の client を閉じてから終わる（FR-61）。
編集の client が異常終了して接続が切れた場合も、同じく数える。
ペインを別の window へ動かした編集の client は、起動したときに決めたソケットのパスに繋いだままにする（FR-112）。

server は、ペインとその client の組を保持する。
ペインは、client が `client/hello` で知らせたペインの ID で表す。
フォーカスを移す（FR-63）ときは、`internal/mux`（基本設計 1.3「端末多重化ソフトの操作」）でこのペインを選ぶ。

server は `mux.Mux.FocusPane` を、操作した client のペインから移る先の client のペインへ、イベントループと別の goroutine で呼ぶ（#215）。
待つ上限は、tmux と herdr では 2 秒（`focusTimeout`）、herdr app では 10 秒（`mux.HerdrAppWait`）である。
移す前に、移る先の client のカーソルのあるタブを、開こうとしたファイルのタブにする。

移る先の client が入力の途中なら、タブは替えない。
このとき、「client N が `<ファイル>` を開こうとしました（入力の途中なのでタブは替えません）」をその client に出す。
フォーカスの移った先で利用者が打ち続けたキーが、見ていないファイルのコマンドにならないためである。
次のどれかのときを、入力の途中とみなす（`internal/editor` の `viewIdle`）。

- インサートモード、コマンドラインモード、ビジュアルモードなど、ノーマルモードでない
- キーの列とキーマップの展開の途中
- hit-enter の問い、`:registers` の窓、フォーカスのあるポップアップを出している

別の client のタブを指すジャンプリストの項目への `<C-o>` も同じである。
移る先の client が入力の途中なら、カーソルも動かさない。

端末多重化ソフトの外（FR-60）と、ペインが分からないときは、フォーカスを移さず、「`<ファイル>` は client N のタブです」とメッセージの行に出す。

1 つのプロセスで動かすとき（FR-60）も、server のソケットは待ち受ける。
端末を持つ client は、同じプロセスの中の編集の client 1 つで、server との間はプロセスの中の呼び出しでつなぐ。
待つだけの client（#226、基本設計 4.9「外部のコマンドとエディタの中で起動したエディタ」）と MCP の中継コマンド（基本設計 6.2「MCP」）は、ソケットで繋げる。
ソケットで繋いだ編集の client（`-connect`、`VI_IMITATION_SOCKET` の規則 1）も、2 つ目の編集の client として足す（#215）。

1 つのプロセスの構成では、server のソケットは、MCP のソケット（基本設計 6.2「MCP」）と同じディレクトリ（プロセス ID と乱数の名前）に置く（#190、`cmd/vi-imitation` の `runEditor`）。
このディレクトリは `os.MkdirTemp` で排他的に作るので、親のディレクトリの検査は省く（`server.ListenInOwnDir`）。
親を検査する `server.Listen` は、名前の決まったディレクトリ（`-listen` と、FR-59 のソケットのパスの規則）で使う。

server と編集の client の間の取り決めは同じにし、端末多重化ソフトの中と外で編集の動作をそろえる。
端末多重化ソフトの外では `internal/mux` の操作を使えないので、ポップアップは編集の client が自分の画面の中央に描く（FR-67）。
ペインを開く依頼（`pane/open`、FR-115）には、ペインに代えて、同じ部品を中身にした中央のポップアップを編集の client の画面に描いて応える（FR-123）。
標準の拡張機能では、ACP の返答（基本設計 6.5「ACP」）、DAP のデバッグの情報（変数、スタック）とデバッグ対象の出力（基本設計 6.4「DAP」）、ファイラ（基本設計 6.9「git 連携、ファイラ、ファジーファインダー」）がこれに当たる（#179）。

ペインに代えたポップアップは、次のとおりに扱う。

- `pane/open` の応答の ID は、そのポップアップを指す。拡張機能は、ペインとポップアップを区別せずに `view/update` と `view/close` を送れる
- ポップアップは、他の中央のポップアップと同じく、開いている間はそれだけを操作し、`<Esc>` で閉じる（FR-68、基本設計 1.4「ポップアップとペインの表示の部品」）
- 1 つの client のポップアップは 1 つなので、後の `pane/open` は、前のポップアップを閉じて置き換える（#244）

DAP の拡張機能は、7 つの区画を子にした 1 つの切り替えの部品を、1 つの `pane/open` で開く（#399、#400、基本設計 6.4「DAP」）。
切り替えの部品（FR-269）は、基本設計 1.4「切り替えの部品、書き足し、入力の行」にある。
外では 1 枚の中央のポップアップになるので、編集に戻るのに `<Esc>` を 1 回打てば済む。

次の規則は決めてあるが、実装していない（基本設計 10「未決の項目」）。

- 1 つの拡張機能が複数の `pane/open` で開いたものは、1 枚のポップアップにまとめ、部品を開いた順に上から並べる。部品の間は `<C-w>w`（基本設計 1.4「ポップアップとペインの表示の部品」のフォーカスを入れるキーと同じ）で移り、`<Esc>` 1 回でその 1 枚を閉じる
- 別の拡張機能のポップアップが開いている間に `pane/open` が届いたら、前のポップアップの上に重ねて開き、`<Esc>` で上から順に閉じる

複数の `pane/open` をまとめる規則を実装するときは、上から並べる形でなく、切り替えの部品の子としてまとめる形を第 1 の案にする（#400）。
本体が、その拡張機能の 2 つ目からの `pane/open` の部品を、切り替えの部品の子として 1 枚のポップアップにまとめる。
この形は、窓の高さを部品の数で分けずに済み、子を指す知らせ（FR-270）をそのまま使える。
拡張機能が開いたそれぞれの部品の ID（`ext.ViewID`）は、まとめた切り替えの部品の子として本体の中で対応付け、拡張機能へは部品ごとの ID で知らせる。
拡張機能が自分で開いた切り替えの部品は、外でも中でも 1 つの部品として出し、この規則でまとめ直さない。
切り替えの部品は、切り替えの部品の子にできないためである（FR-269）。

利用者がペインかポップアップを閉じたとき、本体は開いた拡張機能へ `view/closed`（基本設計 5.3「メッセージ」）で知らせ、その ID を無効にする。
tmux と herdr でペインを閉じたとき、ペインの部品の client が終わったとき、外でポップアップを `<Esc>` で閉じたときなどである。
拡張機能は、閉じた後に届いた返答や出力を自分の複製に書き足すだけにし、開き直すまで `view/update` を送らない。
返答の断片が届くたびに開き直すと、外では編集のキーが中央のポップアップに取られるためである。

閉じたペインかポップアップを開き直す操作は、次のとおりである。
tmux と herdr の中ではペインを、外では中央のポップアップを、同じ操作で開き直す。
拡張機能は、複製を中身にして `pane/open` を送り直す。

| 機能 | 開き直す操作 |
|---|---|
| DAP のデバッグの情報とデバッグ対象の出力 | 既定のキー `<leader>du`（`debug.toggleUI`、FR-108）。開いていれば閉じ、閉じていれば開く |
| ACP の返答 | コマンド `acp.show`（`:acp.show` で実行）。閉じていれば開き、開いていれば何もしない |
| ファイラ | ファイラを開く操作（`filer.popup` と `filer.pane`）をもう一度行う |

1 つのプロセスの構成では編集の client が 1 つなので、見比べ（基本設計 6.8「diff」）は使えない。

#### 部品の client

部品の client は、端末多重化ソフトのポップアップかペインの中で動き、部品を 1 つ描く（#244）。
実装は、`internal/editor` の `component.go`、`internal/server` の `component.go`、`cmd/vi-imitation` の `component.go` にある。

部品（基本設計 1.4「ポップアップとペインの表示の部品」の `floatState`）は、開いた元の client の画面の状態に置いたままにする。
中央のポップアップは元の client のポップアップ、ペインは元の client のペインの部品の並び（`viewFields.panes`）である。
部品の client は、描く場所だけを替える。

元の client は「部品がどの client の画面の状態にあるか」で決まるので、`client/hello` に元の client を載せない。
部品の client は `client/hello` の `view` に部品の ID を載せ、server はその ID の部品を探す（`editor.Editor.AttachComponent`）。

起動のオプションは `-popup <部品の ID>` と `-pane <部品の ID>` で、server のソケットは `-connect <パス>` で渡す。
`:diffsplit` の client と同じ渡し方である（#245）。
`VI_IMITATION_SOCKET` で渡すと、その環境変数のもとで起動したものが待つだけの client になる。
部品の ID は、ポップアップの ID（`ext.ViewID`）と同じ番号である。

中央のポップアップを開いた元の client のペインが分かれば（tmux と herdr の中）、端末多重化ソフトのポップアップを開くよう依頼する（`editor.Config.OpenPopup`）。
部品の client が繋ぐまでは、元の client の画面の中央に描く。
繋いだら元の client の画面には描かず、部品の client の画面に、枠線を描かずに表示領域の全体へ広げて描く（`ui.Float.Fill`）。
枠線は、端末多重化ソフトが描くためである。
ステータス行、コマンドライン、メッセージ、問いは、元の client の画面と同じものを部品の client にも出す。
元の client のペインは、端末多重化ソフトのポップアップの下に隠れるためである。

端末多重化ソフトのポップアップを開けなければ、誤りを元の client のメッセージの行に出し、元の client の画面の中央に描いたままにする。
herdr のプラグインを登録していないとき、利用者の他のポップアップが開いているときなどである。
前のポップアップの部品の client を終わらせた直後は、端末多重化ソフトのポップアップがまだ閉じていないことがある。
このため、`mux.ErrPopupBusy` なら、tmux と herdr では 1.5 秒まで、herdr app では 6 秒まで、50 ms ごとに開き直す（`popupBusyWait`）。

`pane/open` は、元の client のペインを分割し（`editor.Config.OpenPane`）、その中で部品の client を起動する。
応答の ID は、ふつうはペインを開き終える前に返す。
リクエストに `wait` があれば、分割が終わってから返す（#575、基本設計 5.3「分割の終わりを待つ pane/open」）。
開けなければ、同じ ID のまま中央のポップアップへ移し、理由をメッセージの行に出す。

部品の client で受けたキーは、元の client が受けたキーとして列に積む。
中央のポップアップは元の client のフォーカスのあるポップアップなので、そのまま処理する。
閉じた部品の client のキーは捨てる。
部品の中で実行した `:help` の一覧に替わって閉じたときだけは、キーを一覧に渡す（#759、基本設計 7.2「ヘルプの語の一覧」）。

ペインのキーは、処理する間だけペインの部品を元の client のフォーカスのあるポップアップにし、処理し終えたら元のタブへ戻す。
その間、元の client のポップアップは退避する。
マクロの記録とレジスターは、`:b` と同じく引き継ぐ。
ペインの中の `<Esc>` はペインを閉じない。
ペインは `:q` で閉じる。

部品を閉じたら、部品の client に理由の無い `server/exit` を送る。
部品の client が終わると、端末多重化ソフトのポップアップとペインも閉じる（tmux の `display-popup -E` と `split-window`、herdr の `plugin.pane.open`）。
部品の client の接続が先に切れたら（利用者が端末多重化ソフトで閉じた）、部品を閉じて `view/closed` を送る。
外から閉じる `mux.Mux.ClosePopup` と `ClosePane` は使わない。

元の client が終わったら（最後のタブを閉じた、接続が切れた）、その client の部品（中央のポップアップとペイン）も閉じる（FR-400）。
拡張機能の部品なら `view/closed` を送る。
ペインの部品の元の client は、`pane/open` を受けたときの元の client である。
`anchor` で別の client のペインを割ったときも、割られたペインの client にはしない（#604）。
mrreview-vi は、比べる元のペインを `anchor` にして変更ファイルの木を開き、ファイルを移るたびに比べる元のペインを閉じて開き直す。
木を比べる元のペインの client に付けると、ファイルを移るたびに木が閉じる。

部品の操作の知らせを送るときは、その拡張機能が後から届けるもの（`editor/open`、`message/show` など）の届け先を、部品を開いた元の client にする（`editor` の `noteViewClient`）。
部品の操作の知らせは、`view/select`、`view/key`、`view/expand`、`input/change`、`view/closed` である。
拡張機能が後から届けるものを、問い合わせを始めた client に出すのと同じ考え方である。
ペインを開いた後に別の client がその拡張機能を使っても、ペインで選んだファイルは、ペインを開いた client のタブに開く。

ペインの部品の client のキーで項目を選んだ後に、その拡張機能の `focus` が true の `editor/open` を元の client のタブに開いたら、端末多重化ソフトのフォーカスをペインから元の client のペインへ移す（`Config.FocusPane`、`internal/editor` の `focusAfterPane`）。
ファイラ（FR-105）で、選んだファイルをすぐ編集するためである。
それ以外の `editor/open` は、端末多重化ソフトのフォーカスを動かさず、その client のタブを替えるだけである。

フォーカスを移すのは、ペインで選んだ後の最初の `editor/open` 1 回だけである。
選んでから利用者がどれかの client でキーを打ったか、1 秒（`paneFocusWindow`）を過ぎて届いたときは移さない。
遅れて届いた `editor/open`（DAP の止まった位置など）が、別のペインや別の window へ移った利用者を引き戻さないためである。

本体は、フォーカスを移してよいことを表す印を、拡張機能ごとに持つ。
印を立てるのは、一覧や木で項目を選んだとき（`view/select`）と、ペインの中だけで受け付けるキー（`view/key`、`view/keySync`）を打ったときである。
開閉（`view/expand`）と、入力の行の中身（`input/change`）では、印を下ろす。
項目を選んだ印では、`leavePane` に依らずフォーカスを移す。

ペインの中だけで受け付けるキーの印では、続く `editor/open` が `leavePane` を付けたときだけフォーカスを移す（`ext.EditorOpenParams.LeavePane`、FR-413、#653）。
付けなければ、移さずに印を下ろす。
本体は、キーの後に届いた `editor/open` が、キーへの応答か、DAP の止まった位置のような別の理由のものかを見分けられない。
キーを打つたびにフォーカスがペインから出ないよう、拡張機能が依頼したときだけ移す。

印の無い `editor/open` の `leavePane` は読まない。
本体は、印のある `editor/open` がキーへの応答かを見分けないので、拡張機能は `leavePane` をキーへの応答にだけ付ける（基本設計 5.3「ペインの中のキーで開いた後のフォーカス」）。

フォーカスを移す前に、端末多重化ソフトのアクティブなペインがまだ部品のペインかを `mux.Mux.PaneFocused` で確かめ、違えば移さない。
部品のペインは、部品の client が `client/hello` の `pane` で知らせたものである。
キーを打たずに別の window へ移った利用者を、1 秒以内の応答でも引き戻さないためである。
tmux では、そのペインが window のアクティブなペインで、その window をどれかの tmux の client が表示していることを確かめる。
herdr では、`pane.get` の `focused` で確かめる。

テキストの部品の `view/update` は、カーソルが最後の行にあれば、新しい中身の最後の行へカーソルを置く。
出力のペイン（FR-108、FR-111）で、末尾を追うためである。
テキストの部品に `tail`（`ext.ViewComponent.Tail`）を付けると、元のカーソルの位置に依らず最後の行に置く。

ペインの部品にはペインの部品の client だけを、中央のポップアップにはポップアップの部品の client だけを繋ぐ。
server は、`client/hello` の種類と部品の種類を照合する。

部品の client が繋ぐ前に部品が閉じていれば、server は理由の無い `server/exit` で断り、部品の client はメッセージを出さずに終わる。

部品の client と server の間には、問いと応答の組が無い。
`id` を持つ通知の組の取り決めのうち、次の 2 つを使う。

- 「`id` の範囲」: 部品の ID は server の中で一意で、使い回さない
- 「応答しない相手」: 接続が閉じたら、その部品を閉じたものとして扱う

外で `pane/open` を中央のポップアップに出すとき、後の `pane/open` は前のポップアップを閉じて置き換える。
1 つの client のポップアップは 1 つ（基本設計 1.4「編集の client の画面の中のポップアップ」）で、まとめる形と重ねる形は実装していないためである（基本設計 10「未決の項目」）。

#### ポップアップの中の client

`:terminal.popup` のポップアップの中で起動した `vi-imitation`（以下、中の client）は、下のペインで起動したときと同じ server に、下のペインの識別子を持つ編集の client として繋ぐ（#325、基本設計 1.3「任意のコマンドのポップアップ」）。
その識別子のペインはポップアップの裏にある。
このペインを分けるとポップアップの裏に開き、フォーカスを移しても画面は変わらない。
このため、中の client は次のとおりに扱う（FR-354）。

| 項目 | 動作 |
|---|---|
| 知る手段 | ポップアップのコマンドの環境変数に足す印 `VI_IMITATION_IN_POPUP=1` |
| client の種類 | 編集の client。`editor.ClientInfo.InPopup` の属性を追加 |
| ペインの識別子 | 下のペインの識別子（`ClientInfo.Pane`） |
| ペインを使う箇所 | `ClientInfo.layoutPane` による判定 |
| `pane/open`（ファイラのペインなど） | FR-123 と同じく、中の client の画面の中央にポップアップで表示（`paneOpenRequest`） |
| 中央のポップアップ（ファインダーなど） | 中の client の画面の中央への描画（`requestPopup`） |
| `:terminal.popup` | `:!` と同じく、中の client の画面での実行（`startPopupShell` が false を返す） |
| 見比べのペインの分割 | `errDiffInPopup` による拒否（`canSplit`、`splitForDiff`） |
| `:diffthis` | 別の client のタブが待っているときだけ見比べを開始（`diffThis`） |
| 別の client のタブ（FR-63） | 「… は client N のタブです」の表示だけ（`focusOwner`） |
| ペインの部品で選んだ後のフォーカス | 中の client へは戻さない（`focusAfterPane`） |
| server のプロセスの環境 | 印の除去（`startServerProcess` の `serverEnv`） |

印は、`mux.InPane` が足す（`mux.EnvInPopup`）。
tmux、herdr、herdr app のどれでも足し、端末多重化ソフトの外の `None` では足さない。
編集の client は、印があれば `client/hello` の `inPopup` を true にして送る（`cmd/vi-imitation` の `clientHello`）。
server 側で「同じペインの編集の client が既にいる」ことから推定する形は、下の client が先に終わったときや、繋ぐ順が入れ替わったときに誤るので採らない。

`ClientInfo.Pane` に下のペインの識別子を残すのは、同じ server に繋ぐのと、`-remote` が閉じるポップアップを決めるのに使うためである（`CloseRunPopup(from)`、基本設計 4.9「下のペインのエディタでファイルを開く `-remote`」）。
ペインの分割、フォーカスの移動、端末多重化ソフトのポップアップの表示を行う箇所は、`Pane` を直に読まず `ClientInfo.layoutPane` を呼び出す。
`layoutPane` は、印があれば空を返す。
空のときは、端末多重化ソフトの外と同じ処理になる。

中の client の `:terminal.popup` は、ポップアップを重ねず、端末をコマンドに渡す。

見比べのペインの分割を断る文言は、端末多重化ソフトの外のもの（`errOutsideMux`）と分け、ポップアップの中ではペインを分けられないことを出す。
拡張機能に知らせる `canSplit` も false になる。

中の client の `:diffthis` は、別の client のタブが相手を待っていれば（下の client が先に `:diffthis` を実行していれば）、その場で見比べ始める。
待っているタブが無ければ、下の client がいても、待つ側にならずに `errDiffInPopup` で断る。
tmux のポップアップが開いている間は下の client にキーを打てず、ポップアップを閉じると中の client も終わるので、相手の `:diffthis` を実行する手段が無いためである。

別の client のタブの扱いは、中の client から開いたときも、中の client のタブを別の client から開いたときも同じである。
どちらも `Config.FocusPane` を呼ばない。

中の client は `pane/open` でペインを開かないので、ペインの部品で選んだ後のフォーカスの移動は、ふつうは起きない。

中の client が server を起動したときに印を server の環境から外すのは、server の環境が、拡張機能と他の client の外部のコマンドへ引き継がれるためである。

server 側で `Hello.Pane` を読む箇所のうち、herdr app の mod への問い（`herdrPopups.prime`）と調べるための記録は、中の client でも `Hello.Pane` をそのまま使う。
どちらも、ペインの値を端末の番地として使うだけで、ペインの分割やフォーカスの移動をしないためである。

#### 端末のフォーカス

本体は、端末のフォーカスの通知（DECSET 1004）を受け、フォーカスの無い client の画面のステータス行を描き分ける（FR-415〜FR-417、#669）。
実装は、`internal/term` の `terminal.go`、`decode.go`、`mousestrip.go`、`internal/protocol` の `socket.go`、`internal/editor` の `focus.go`、`internal/ui` の `statusline.go` にある。

Vim 9.1 と Neovim 0.12.5 の動作は、2026-12-16 に tmux 3.4 の中で確かめた。
条件は、`focus-events on` で、client を 1 つ `attach` し、ペインを `select-pane` で移る形である。
通知が届いたことは、`FocusLost` と `FocusGained` の自動コマンドで数えて確かめた。

| 項目 | Vim 9.1（`TERM=xterm-256color vim -Nu NONE`） | Neovim 0.12.5（`nvim --clean`） |
|---|---|---|
| 求める時機 | 起動で `CSI ? 1004 h` を出す。`TERM=tmux-256color` では、`t_fe` が空になるので出さない | 起動で出す（`TERM=tmux-256color` でも出す） |
| 止める時機 | `:!` の前に `CSI ? 1004 l` を出し、戻ってから求め直す。終わるときに止める | 終わるときに止める。`:!` は端末を渡さないので止めない |
| `g`、`2`（回数）、`d` の後に通知 | 待ちを取り消さない（`g` 通知 `g` で 1 行目へ、`2` 通知 `k` で 2 行上へ、`d` 通知 `j` で 2 行を消す） | 同じ |
| インサートモードで通知 | 文字にならない | 同じ |
| マクロの記録とドットリピート | 記録に残らない（`qaA` 通知 `y<Esc>q` の `@a` は `Ay^[`）。`.` は通知の無いキーを繰り返す | 同じ |

端末を開く列（`seqEnter`）は通知を求める `CSI ? 1004 h` を含み、戻す列（`seqLeave`）は通知を止める `CSI ? 1004 l` を含む。
`seqLeave` は、終わるとき（`Restore`）、一時停止（SIGTSTP）、端末を子プロセスへ渡すとき（`Release`、`:!`、基本設計 4.9「外部のコマンドとエディタの中で起動したエディタ」）に出す。
`seqEnter` は再開と取り戻すとき（`Reacquire(true)`）に出すので、どの場合でも対になる。
「続けるには ENTER」の問いの間（`Reacquire(false)`）は求めない。
Vim 9.1 と同じく、子プロセスとシェルに `CSI I` と `CSI O` が届かない。

client は、引数の無い `CSI I` と `CSI O` を、キーでない `Decoded.Focus` に解読する。
引数のある `CSI 2 I` などは捨てる。
列が読んだ塊の境目で切れても、ほかの CSI の列と同じく続きを待つ。

生の入力の間（herdr app の `:terminal.popup` の中継へ回している間、#517）は、通知を、マウスの報告と同じく生のバイトから除き（`mouseStripper`）、`Event.Focus` のイベントで送る。
中継の先のコマンドは、本体の端末に通知を求めていないためである。

client から server へは、キーのイベント（`client/event`）と別の通知 `client/focus`（引数は `focused` の真偽）で送る。
古いバージョンの server は対応していないメソッドを読み飛ばすので、キーの無いイベントとして受けて空のキーを処理することが無い。
古いバージョンの client は通知を求めないので送らない。
「続けるには ENTER」の問いの答え（`client` の `handover.answer`）にはしない。

入力を読む goroutine（`forwardInput`）は、通知をキーの列に積まずに、届いた端末のフォーカスの状態（`termFocus`）だけを変える。
状態が変わったら、`focusCh` でイベントループに描き直させる。
通知はキーの列に入らないので、次のものを変更しない。

- マクロの記録、ドットリピート、キーの待ち、キーマップの並びの時間切れの待ち（`armKeyTimer`）
- カーソルが止まった契機（基本設計 6.7「カーソルが止まった契機」）と `clientView.focusAway`
- 「最後にキーを打った client」（`scrollbar.currentOnly`、基本設計 6.7「スクロールバー」）

フォーカスの状態は、端末ごとに 1 つ持つ。
編集の client の端末は `clientView.focus`、部品の client の端末は `component.focus` に置く。
値は「通知を受けていない」「得た」「失った」のどれかで、「失った」のときだけ描き分ける（FR-416）。
後から「最後にキーを打った client」で決めている表示をフォーカスで決め直すときは、この状態を読む。

フォーカスの無い画面では、`Frame` に `Unfocused` を立て、`ui` の `drawStatus` が、行全体を `statuslinenc` の色にし、モードの部品（`mode`）を省く。
ほかの部品は出すが、部品ごとの色（`statusline.<部品の ID>`、拡張機能の部品の色）は重ねない。
Vim の `StatusLineNC` と同じく、行全体で見分けるためである。
部品に背景の色を付けた `config.example.jsonc` では、部品の色を残すと、モードの部品の有無でしか見分けられない。
カーソルの形と、コマンドラインとメッセージの行は変更しない。

tmux では、フォーカスを移さずに開いたペインの部品の client の、初めの状態を「失った」にする（FR-417）。
tmux は、フォーカスの無いペインのプログラムが `CSI ? 1004 h` を出しても、失った通知を送らないためである。
デバッグを始めた直後の DAP の区画で、この動作を確かめた。

`pane/open` をフォーカスを移さずに開くときは、ペインを分ける goroutine が、部品の client を起動する前に `editor.Config.PaneFocusEvents` を 1 回呼び出す。
server の `paneFocusEvents` は、`mux.FocusEventer` で、tmux の `show-options -sv focus-events` を読む。
値が `on` なら `floatState.startUnfocused` を立て、部品の client が繋いだとき（`attachComponent`）に、その端末の初めの状態を「失った」にする。
キーの処理と描画では、この設定を読まない。

次のものは、初めの状態を変更しない。

- `focus-events` が `off` の tmux
- herdr（`FocusEventer` でない）と herdr app（`PaneFocusEvents` を入れない）
- フォーカスを移して開いたペイン
- 中央のポップアップと、利用者が起動した client

部品の client の画面（`drawComponent`）は、その部品の client の端末の状態だけで `Unfocused` を決め、元の編集の client の状態を引き継がない（FR-417）。
中央のポップアップの部品の client の画面は、元の client の `Frame` をコピーして作る（`popupComponentFrame`）。
`Unfocused` は、コピーした後に部品の client の状態で置き直す。

どの種類の部品の client の画面も、高さが 2 行以上ならステータス行を持つので、同じ規則で見分けられる。
1 行の画面にはステータス行が無いので、編集の client と同じく見分けられない。

herdr app の待たせた部品の client（`herdrStandby`）が待つ間に受けた通知は捨てる。
部品に繋いだ後の通知から描き分ける。

端末のフォーカスの通知には、次の制限がある。

- tmux 3.4 は、`CSI ? 1004 h` を受けたときに、その時点のフォーカスを知らせない（2026-12-16 に、`:!sleep 1` の間に別のペインへ移り、戻った後の画面を見て確認）。外部のコマンドの間か一時停止の間にフォーカスが変わると、次に変わるまで前の状態のまま描く
- tmux は、client が 1 つも繋いでいないセッション（`new-session -d` だけ）のペインには通知を送らない（2026-12-16 に、`attach` した client を置くまで届かないことを確認）
- client のプロセスが SIGKILL で止まると、`seqLeave` を出せないので、ペインに通知の求めが残る。Vim も同じである。戻し方は `usage.md`「フォーカスの無いペインのステータス行」にある
- herdr と herdr app が中の端末へ通知を渡すかは、未確認である（#669）
