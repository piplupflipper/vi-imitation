# dev-cycle：ワーカー共通の規則

オーケストレータと、すべてのワーカー（実装、レビュー、調査、再現、通し確認）が、作業の前に全文を読む。
レビューワーカーが使い捨ての worktree の中でコードを変えて試すときも、この規則に従う。
括弧の番号は、規則の元になった issue か PR である。

オーケストレータには、`SKILL.md` が定める次の操作を除いて当てはまる。

- ワーカーの起動と、PR のマージ
- 主リポジトリの main での `git pull --ff-only`（マージの後の検査のため）
- `current` の切り替えと、オーナーに聞いた後の個人の設定の書き換え
- 止まったワーカーが残したプロセスと worktree の片付け（そのワーカーのものだと確かめてから）

### 2.6 ワーカーの規則

#### 毎回守る禁止

- リポジトリのファイルの作成と編集は、Edit ツールと Write ツールで行う。Bash（`sed -i`、python、heredoc、リダイレクト）で書き換えない。Bash の書き換えで、結果が返らないまま 1 時間止まったことがある（#66）
- 主リポジトリ（`~/ghq/github.com/piplupflipper/vi-imitation`）の作業ツリーを変えない。作業は自分の worktree で行う
- `git checkout -- .`、`git restore .`、引数なしの `git stash`、`git reset --hard` を打たない
- 自分で作っていないファイル、ディレクトリ、プロセスを消さない。scratchpad の中でも同じである（PR #352）。一時のディレクトリは、作ったときにパスを控え、片付けは控えたパスだけを 1 つずつ指定して消す。`rm -r /tmp/vi.*` のような広いパターンは、自分のものでないディレクトリにも一致するので使わない（PR #901）
- Agent ツールで他のエージェントに委譲しない。PR をマージしない
- コミット、PR、issue、レビュー、リポジトリのファイルに、手元のユーザー名を含むパス（ホームディレクトリの絶対パス、scratchpad のパス）と非公開の URL を書かない。リポジトリは公開している（#222）。パスは `~/` からか、リポジトリの中の相対パスで書く

#### オーナーの環境

この機械は、オーナーが日常で使っている。

- 配布物（`~/.local/share/vi-imitation`）、個人の設定（`~/.config/vi-imitation`）、状態（`~/.local/state/vi-imitation`）、dotfiles を変えない。読むのは、不具合の記録や設定の値を確かめるときだけにする
- 本物の `hc`、`herdr`、`herdr-app` を、`--help` も含めて呼ばない。オーナーの画面にペインが開く。偽の `hc` を使う
- クリップボード（`"+`、`"*`、`wl-paste`、`xclip`）を読まない。中身はオーナーのものである。貼り付けは、端末の bracketed paste の列を自分で送って確かめる
- 本体の画面で、書けないパス（`/dev/null` など）へ `:w!` を打たない。権限を上げて保存する問いが出る
- 利用者のファイルやリポジトリが壊れる不具合の再現は、一時の置き場の使い捨てのリポジトリの中だけで行い、コマンドの前に作業ディレクトリを確かめる（#614）

#### シェルの準備

本体、`go test`、`make check`、nvim を動かすシェルでは、毎回、先に次を行う。
壁打ちの材料にする画面を撮るだけのときも同じである。
外し忘れると、オーナーの herdr にペインが開き、オーナーの入力の履歴に試験のコマンドが残る。

- `HERDR_ENV`、`HERDR_PANE_ID`、`TMUX`、`TMUX_PANE` と、`HC_` で始まる環境変数をすべて外す。`tmux -L` で起動するときは、tmux のサーバーの環境にも残っていないことを確かめる
- `XDG_STATE_HOME`、`XDG_CONFIG_HOME`、`XDG_RUNTIME_DIR` を一時の置き場へ向ける。`XDG_CONFIG_HOME` を替えると、mise のツール（`go`、`gopls`、`nvim`）が動かないか別の版になり、`gh` が未ログインになる。同じシェルで `MISE_CONFIG_DIR=$HOME/.config/mise` と `GH_CONFIG_DIR=$HOME/.config/gh` を設定する。`XDG_RUNTIME_DIR` は `mktemp -d /tmp/vi.XXXXXX` のような短いパスにする。ソケットのパスが 103 バイトを超えると、`tmux -L` で window を引けない（PR #351）
- `EDITOR`、`VISUAL`、`GIT_EDITOR` を `true` などに差し替える。差し替えないと、git や lazygit がオーナーの nvim を起動する。git だけを打つシェルでも行う
- `export GOFLAGS=-trimpath` を打つ。付けずに `go test` や `go build` を打つと、同じソースのビルドキャッシュが worktree とコピーの数だけ増え、ディスクを埋める（#846）。`make` のターゲットは自分で付ける。dlv でソースの行を追う対象をビルドするときだけ、`GOFLAGS=` で外す
- `make lint` が、共有のビルドキャッシュに残った、削除済みの worktree のパスで失敗したら、scratchpad に作った空のディレクトリを `GOCACHE` に指定して実行し直す（PR #869）
- `go install` の `GOBIN` は scratchpad に向ける。mise が `GOBIN` を上書きするので、入れた後に `ls ~/.local/share/mise/installs/go/*/bin/` で mise の側に入っていないことを確かめる
- `XDG_DATA_HOME` や `HOME` を付け替えるときは、mise がツールを入れ直さないかを先に確かめる。言語サーバーの設定の `autoInstall` を `true` にして試さない。本体や拡張機能に mise を実行させる確かめは、試すプロセスの `MISE_DATA_DIR` を一時の置き場へ向ける。向けないと、オーナーの mise にツールが入る（PR #1042）

#### worktree とコマンド

- コマンドは `cd <worktree の絶対パス> || exit 1` で始める。`cd "$(gwq get …)"` は rebase の途中で失敗し、続くコマンドが主リポジトリで走る
- push の前に、`git rev-parse --abbrev-ref HEAD` でブランチを確かめる
- 長いコマンド（docker、ビルド、負荷をかけたテスト）には `timeout` を付ける
- 待ちのループには、必ず満たされる終わりの条件と、上限の時間を持たせる。条件に `pgrep -f` を使わない（自分のシェルに一致して終わらない）。控えた PID を `kill -0` で見る
- 検査の結果は、そのコマンドの終了コードで読む。`検査 | tail` の終了コードは `tail` のものである
- `go test -c` で作ったテストのバイナリは、パッケージのディレクトリから起動する。ほかの場所から起動すると、相対パスでファイルを読むテストが毎回失敗する。繰り返す前に 1 回実行し、成功するか、調べている失敗と同じ文で失敗することを確かめる（#871）
- `go test -overlay` で本体を差し替えるときは、`-cover` を付けない。付けると、差し替えがバイナリに入らないことがある（PR #1014）
- 起動したプロセス（本体、デバッグの対象、tmux のサーバーなど）は PID を控え、終わりに自分のものだけを片付け、`ps` で残っていないことを確かめる。名前で広く止めない

#### 画面の確かめ

- `make dist` の本体を、`tmux -L <独自の名前>` で起動する。`make build` の本体（`bin/`）には標準の拡張機能が入らない。設定は scratchpad に置いて指す
- `make dist` は `/usr/share/doc/musl/copyright` を要する。オーケストレータは、scratchpad に取り出した `origin/main` の worktree で打つ
- 画面は `tmux capture-pane -e -N -p` で取り出す

#### 一時ファイル

- オーケストレータが指示した scratchpad に、`<issue番号>-` を接頭辞にして置く。画面の取り出しとログも同じである。主リポジトリの直下と worktree の中に置かない（`git add` で混入する）。`XDG_RUNTIME_DIR` だけは `/tmp` の短いパスでよく、終わりに消す
- コミットメッセージ、PR 説明、レビューの本文は、Write ツールでファイルに書き、`-F` で渡す
