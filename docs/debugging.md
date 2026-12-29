# デバッグの案内

vi-imitation が思うように動かないとき、画面が崩れるときに、利用者が自分の環境で確かめる手順と、不具合を報告するときに添えるものを書く。
本体に埋め込んであり、`vi-imitation --docs debugging` でも読める。

この文書の手順は、2026-11-21 に `make dist` で作った配布物の本体を tmux 3.6 の中で起動して確かめた。
コマンドの例の `~/vi.log` と `a.go` は、手元のパスに読み替える。

## 記録（ログ）

本体は、`--log` に書いたファイルにだけ記録を追記する。
`--log` を書かなければ、記録をどこにも書かない。
標準エラー出力にも書かないのは、画面を崩さないためである。

```sh
vi-imitation --log ~/vi.log a.go
```

記録は 1 行 1 件で、`time=… level=INFO msg="…"` の形である。
記録に残る内容は、次のとおりである。

| 内容 | 行の例 |
|---|---|
| server のソケットのパスと起動 | `msg="server のソケット" unit=/tmp/tmux-1000/default:@0 path=/run/user/1000/vi-imitation/u-7728c370cf16ff14/server.sock` |
| 拡張機能の状態の変化 | `msg="extension state changed" extension=lsp state=running` |
| 拡張機能の標準エラー出力（1 行ずつ） | `msg="extension stderr" extension=lsp line="vi-imitation-ext-lsp: … gopls: exec: \"gopls\": executable file not found in $PATH"` |
| 編集の client の接続 | `msg="編集の client を足した" client=2 pane=%1` |

server は、編集の状態と拡張機能を持つプロセスである。
編集の client は、server に繋いで、キーの入力を送り、画面を描く。
記録の詳しさを変える手段は無い。

### tmux と herdr の中での記録

server は、tmux の中では window ごとに、herdr の中ではタブごとに 1 つ動く。
同じ window で起動した 2 つ目からの `vi-imitation` は、その server に繋ぐ client になる。
server の記録は、server を起動した最初の `vi-imitation` の `--log` のファイルに書く。
2 つ目からの `vi-imitation` の `--log` のファイルには、その client の記録（ソケットのパスなど）だけが残り、拡張機能の標準エラー出力は残らない。

拡張機能の記録を取るには、次のどちらかにする。

- その window の `vi-imitation` をすべて `:qa` で終え、`--log` を付けて起動し直す。最後の編集の client が終わると、server も終わる
- `--new` を付けて起動する。同じ window の server に繋がず、server と client を 1 つのプロセスで動かすので、記録はすべてそのファイルに書く

```sh
vi-imitation --new --log ~/vi.log a.go
```

`:!` で動かしたシェルの中で起動した `vi-imitation` も、環境変数 `VI_IMITATION_SOCKET` の server に繋ぐ。
`--new` を付けると繋がない。

## エディタの中で見られるもの

| コマンド | 出す内容 |
|---|---|
| `:messages`（`:mes`） | 設定の誤り、拡張機能の誤りと知らせ、拡張機能の異常終了。古い順に 1 件 1 行 |
| `:option.get 名前` | 設定の項目の今の値（例: `:option.get tab.width`） |
| `:help 読み込んだ拡張機能の操作` | 読み込んだ拡張機能のコマンド、オペレーター、モーション、テキストオブジェクトの一覧 |
| `:keys` | 本体、設定、拡張機能のキーの一覧と、設定の `keymap` が上書きしたキー |

`:messages` では、起動の後にメッセージの行に出た誤りの全部を読める。

ACP の返答は `:acp.show`、DAP の出力は `<leader>du` のペインで見る。

`:option.get` が出す値は、範囲がバッファごとの項目では、カーソルのあるバッファの値である。

`:help 読み込んだ拡張機能の操作` に拡張機能の操作があれば、その拡張機能を読み込めている。

## 設定が反映されないとき

設定ファイルの誤りは、起動の後にメッセージの行へ `config.jsonc:2:19: fixendofline は true か false にする` の形で出る。
本体は、誤りのある項目を使わず、ほかの項目を使う。
設定に無い名前の項目も誤りになるので、綴りの誤りはここで分かる。
設定ファイルは `$XDG_CONFIG_HOME/vi-imitation/config.jsonc` である。
`XDG_CONFIG_HOME` が空なら、`~/.config/vi-imitation/config.jsonc` を使う。
設定ファイルを変えたら、起動し直す。
書き方は `vi-imitation --docs config` にある。

`.editorconfig` の正しくない値（`indent_size = x` など）は、メッセージに出さずに記録に残し、その項目を使わない。
字下げの幅が思った値にならないときは、`:option.get indent.width` で今の値を見て、`vi-imitation --docs usage 値の決まり方` の順に当てはめる。

## 拡張機能が動かないとき

次の順に確かめる。

1. 起動した本体の隣に `extensions/` があるか
2. 宣言ファイルの誤りが出ていないか
3. 起動の契機（本体が拡張機能を起動する条件）が成り立っているか
4. 記録（`--log`）に、その拡張機能の `extension state changed` と `extension stderr` の行があるか

本体が読む宣言ファイルは、自分の実行ファイルの隣の `extensions/<名前>/manifest.json` と、`$XDG_DATA_HOME/vi-imitation/extensions/<名前>/manifest.json` だけである。
`XDG_DATA_HOME` が空なら、`~/.local/share/vi-imitation/extensions/` を読む。
`make build` で作った `bin/vi-imitation` の隣には `extensions/` が無いので、標準の拡張機能を読まない。

誤りのある宣言ファイルは使わず、起動の後に `bad/manifest.json: 宣言ファイルの誤り: command が空である` の形で誤りを出す。
この誤りは、`:messages` でも読める。

拡張機能は、宣言ファイルの `activation`（ファイルの種類、コマンド、操作）が成り立つまで起動しない。
ファイルの種類は、ステータス行か `:option.get filetype` で見る。
名前の無いバッファの種類は、`:set filetype=go` で決められる。

拡張機能が異常で終わると、本体はメッセージの行に `拡張機能 <ID> が異常終了しました: <理由>` と出して、起動し直す。
5 回続けて失敗すると、`拡張機能 <ID> は失敗が続いたので無効にしました（:ext restart <ID> で起動し直せます）: <理由>` と出して、それからは自動では起動し直さない。
理由は、`:messages` でも読める。

無効になった拡張機能は、失敗の原因を直してから、`:ext restart <ID>` で起動し直す。
動いているのに正しく応答しない拡張機能も、同じコマンドで起動し直せる（`vi-imitation --docs usage 拡張機能の起動し直し`）。
失敗の原因が設定ファイルの誤りなら、`:ext restart <ID>` は設定ファイルを読み直さないので、設定ファイルを直してから、本体を起動し直す。
括弧の中に `本体の起動し直しが要ります` と出たときは、`:ext sync` が削除したか、ID を変えた拡張機能なので、本体を起動し直す。

`拡張機能 <ID> は、宣言ファイルが変わったので起動しませんでした。使うには、本体の起動し直しが要ります` と出たときも、本体を起動し直す。
本体が起動した後に、`:ext sync`（別の tmux の window で実行したものを含む）か手での編集が、宣言ファイルを変えている。

`宣言ファイルに誤りがあるので起動しませんでした: <誤り>` と出たときは、誤りを直してから、本体を起動し直す。
宣言ファイルを元の内容に戻したときは、本体を起動し直さずに、`:ext restart <ID>` で起動できる。

### 言語サーバーが見つからないとき

LSP の拡張機能は、言語サーバー（既定は Go の gopls）を PATH から探す。
見つからなければ、メッセージの行に `言語サーバー gopls を起動できない: exec: "gopls": executable file not found in $PATH` と出る。
`vi-imitation` を起動したシェルで `command -v gopls` を実行し、PATH にあるかを確かめる。

言語サーバーを mise で入れるときは、設定に mise のツールの ID を書くと、見つからないときに入れ方を案内する（`vi-imitation --docs usage 言語を足し、言語サーバーを mise で入れる`）。
mise の shim が PATH にあっても、バージョンが決まっていない（`mise which <コマンド>` が失敗する）ときは、見つからなかったものとして扱う。

### 言語サーバーが起動してすぐ終わるとき

言語サーバーが起動の直後に終わり続けると、メッセージの行に「言語サーバー gopls が終了した。再起動の回数の上限（3 回）に達したので、もう起動しない」と出る。
その後に「標準エラー出力の末尾: 」と続けば、最後に終了した回の言語サーバーの標準エラー出力から選んだ 3 行までが、` / ` で繋いで出ている。
たとえば、設定の `args` に gopls が受け付けない引数を書くと、`gopls: unknown flag: …` が出る。
何も続かなければ、言語サーバーは標準エラー出力に何も書かずに終わっている。

出す行は、標準エラー出力の末尾の 40 行から選ぶ。
`error`、`panic`、`fatal`、`exception` のどれかの直後に `:` が続く行（`Error:`、`panic:`、`fatal error:` など）を、終了の理由の行とみなす。
理由の行があれば、最初のものを 1 行目に出し、残りの 2 行に末尾の 2 行を出す。
node の例外の `Error: …` や Go の `panic: …` の後に続くスタックを飛ばすためである。
理由の行が無いか、末尾の 2 行に含まれるときは、末尾の 3 行を出す。
3 行より少なければ、その行だけを出す。
理由でない行でも、語と `:` の並びを含んで最初に当たれば、1 行目に出る。

メッセージの行は端末の幅で切れ、1 行は先頭の 200 バイトまでしか出ない。
末尾の 40 行より前の行は、選ばれない。
続きと全体は、`--log` の記録の `extension stderr` の行で読む。
言語サーバーの標準エラー出力は、1 行ずつ `extension=lsp` の `extension stderr` の行になる。
その後に、LSP の拡張機能自身の `… gopls exited (exit status 2); giving up after 3 restarts` の行が続く。

## 画面が崩れるとき

まず、どこで崩れているかを分ける。
tmux の中なら、崩れたペインで次のコマンドを実行する。

```sh
tmux capture-pane -e -p -t <ペイン> > ~/pane.txt
```

`tmux capture-pane` は、tmux が持っている画面の中身（色の制御シーケンスを含む）を出す。
`cat ~/pane.txt` で正しく表示されるのに端末の画面が崩れているなら、崩れているのは tmux から外側の端末までの間である。

本体が端末へ送ったバイト列は、`script` で記録できる。

```sh
script -q -c 'vi-imitation a.go' ~/typescript.txt
```

### 全角の文字を消した跡が縞に残る

PR #302（2026-11-20 にマージ）より前に作った配布物では、tmux 3.6 の中でだけ、全角の文字を消した行に縞が残ることがある（#297）。
tmux は、行末での折り返しを止めたペインで、全角の文字の右の半分の列への空白を、外側の端末へ送らずに飛ばす。
外側の端末が全角の文字の右の半分を消さないと、それが残って縞に見える。

PR #302 の後の本体は、既定の色の空白を `ESC [ K` と `ESC [ n X` で消す。
前に作った配布物なら、新しい配布物に替える。
新しい配布物でも残るなら、`tmux capture-pane` の結果と、端末の名前とバージョンを添えて報告する。

### 曖昧な幅の文字で列がずれる

本体は、Unicode で幅が曖昧と定められた文字（罫線、`●`、Nerd Font のアイコン）を 1 列と数える（[使い方](usage.md) の「記号」と「アイコン」）。
端末を「曖昧な幅の文字を 2 列で描く」設定にしていると、それより右の列がずれる。
端末の設定を 1 列にするか、設定の `symbols` で記号を ASCII にし、`icons.show` を `false` にする。

### 絵文字の後ろに空白が 1 つ多く出る

tmux 3.4 の `tmux capture-pane` は、❤️ や 🛡️ のように U+FE0F の付いた絵文字の後ろに、空白を 1 つ多く出す。
`cat` で同じ行を出しても多くなるので、本体の描画の誤りではない（2026-12-29 に確認、#849）。
tmux 3.5a のソースでは、原因の処理が直っている。

肌の色の付いた絵文字（👍🏽）と国旗（🇯🇵）の後ろには、空白が 2 つ多く出ることがある。
本体は、Vim と同じく 2 文字の 4 列と数え、端末は 1 文字の 2 列にまとめて描くためである（基本設計 6.7「絵文字の表示幅」）。

tmux 3.4 の中では、attach や window の切り替えの後に、❤️ などの後ろの文字が端末の画面でずれることがある。
tmux が画面を描き直すときの誤りで、`tmux refresh-client` だけでも起きる（2026-12-29 に確認）。
スクロールなどで本体がその行を書き直すと、書き直した列は直る。
`tmux capture-pane` の結果は、空白の数を除いて正しいままである。

これらに当てはまらずに、絵文字の後ろの文字がずれるか、消えるか、前の画面の文字が残るときは、本体の誤りである。
端末の名前とバージョン、`tmux capture-pane` の結果、絵文字を含む行を添えて報告する。

### Ctrl-H が `<BS>` として届く

Ctrl-H は端末から `<BS>` として届くので、`keymap` の `<C-h>` の割り当ては使われない。
扱いは [使い方](usage.md) の「操作の ID」（`vi-imitation --docs usage 操作の ID`）にある。

### 色が違う

本体は、端末が 24 ビットの色を出せるかを確かめずに、設定の `#rrggbb` の色を 24 ビットの色で送る。
24 ビットの色を出せない端末では、設定の色を 0〜255 の 256 色の番号で書く（`vi-imitation --docs usage 配色`）。
tmux の中では、tmux が外側の端末へ 24 ビットの色を送るかを、次のコマンドで確かめる。

```sh
tmux display -p '#{client_termname} #{client_termfeatures}'
```

出力の `client_termfeatures` に `RGB` が無ければ、tmux は 24 ビットの色を外側へ送らない。
そのときは、`~/.tmux.conf` に `set -as terminal-features ',<client_termname の値>:RGB'` を書いて足す。
`terminal-features` は tmux の設定で、2026-11-21 に tmux 3.6 にあることを確かめた。

## 不具合を報告するときに添えるもの

- `vi-imitation --version` の出力
- OS、端末の名前とバージョン、`echo $TERM` の出力
- 端末多重化ソフトの中なら、`tmux -V` の出力か herdr のバージョン。tmux なら `tmux display -p '#{client_termname} #{client_termfeatures}'` の出力
- 起動のしかた（引数、tmux や herdr の中か外か、`:!` の中か）と、不具合を起こしたキーの順
- 画面の崩れなら、崩れたときの `tmux capture-pane -e -p -t <ペイン>` の出力と、端末の画面の写真
- `--log` の記録。tmux と herdr の中では、server を起動した `vi-imitation` の記録（「tmux と herdr の中での記録」）
- 設定ファイル（`config.jsonc`）と、足した拡張機能の宣言ファイル
- `:messages` の出力

記録と画面の中身には、開いたファイルのパスと中身が入る。
公開の場に貼る前に、見せたくない部分を消す。
