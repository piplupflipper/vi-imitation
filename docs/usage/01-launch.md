## 配布物の本体を起動する

標準の拡張機能は、`make dist` が作る配布物の本体からだけ使える。
`make build` は、拡張機能の宣言ファイル（`manifest.json`）を `bin/` に置かない。
このため、`bin/vi-imitation` では標準の拡張機能が動かない（[開発の手引き](development.md)の「起動の細部」）。

```sh
make dist
dist/vi-imitation-<コミット>-<OS>-<アーキテクチャ>/vi-imitation main.go
```

配布物のディレクトリには、次のものが入っている。

- 本体（`vi-imitation`）
- 本体を指す symlink の `vi-imitation-remote` と `vi-imitation-remote-tab`。`:terminal.popup` で動かしたコマンドが、エディタとして起動する（[コマンドをポップアップで動かす](#コマンドをポップアップで動かす)）
- MCP の中継コマンド（`vi-imitation-mcp-bridge`）
- スクリプトの拡張機能を動かす実行ファイル（`vi-imitation-ext-script`）
- 標準の拡張機能ごとのディレクトリ（`extensions/<ID>/`）
- herdr の同梱のプラグイン（`herdr-plugin/`、[herdr のプラグインを登録する](#herdr-のプラグインを登録する)）
- herdr app の mod（`herdr-app-mod/`、[herdr app に mod を入れる](#herdr-app-に-mod-を入れる)）
- 設定の例（`config.example.jsonc`）
- 使っているライブラリなどのライセンス（`licenses/`）

本体は、自分の実行ファイルの隣の `extensions/` から宣言ファイルを探す（`internal/config` の関数 `ExtensionDirs`）。

本体と、tree-sitter と markdown 以外の標準の拡張機能は、静的にリンクした実行ファイルである。
これらは、C の標準ライブラリの種類とバージョンに依らずに動く。
tree-sitter の拡張機能（`extensions/treesitter/`）と markdown の拡張機能（`extensions/markdown/`）は、glibc に動的にリンクしている（要件定義の NFR-01）。
2026-11-20 に Ubuntu の glibc 2.43 の上で作った配布物では、tree-sitter の拡張機能が要求する glibc のシンボルのバージョンは `GLIBC_2.34` までだった（`objdump -T`）。
古い glibc（AlmaLinux 8 の 2.28 など）と musl（Alpine など）の環境では、この 2 つの拡張機能が起動しない。
その環境では、構文の色付け、tree-sitter のテキストオブジェクト、Markdown の装飾を使えないが、本体とほかの拡張機能は動く。

配布物は、C コンパイラと `git` が無い環境でも動く。
次のときだけは、利用者の手元で文法を取得してビルドするので、PATH の `git` と C コンパイラ（`cc`）と、取得のためのネットワークが要る。

- 同梱していない言語（Python など）の tree-sitter のパーサを足したとき（[パーサを足す](#パーサを足す)）
- Markdown の装飾を初めて使うとき（[Markdown を装飾して見せる](#markdown-を装飾して見せる)）

### 配布物を置く

`make install` は、`make dist` の配布物を `$XDG_DATA_HOME/vi-imitation/<配布物の名前>/` にコピーする。
`XDG_DATA_HOME` が空なら、`~/.local/share/vi-imitation/` の下にコピーする。
続けて、同じ場所の `current` を、コピーしたディレクトリへの symlink に張り替える。
置き場所は、`make install INSTALL_DIR=<ディレクトリ>` で変えられる。

コピーでは、symlink を symlink のまま残し、所有者とタイムスタンプを引き継がない。
コピーしたファイルの所有者は、`make install` を実行した利用者になる。
モードは、元のファイルのモードから umask の分を除いたものになり、実行の権限は残る。
所有者を変える呼び出しをしないので、所有権を変えられないファイルシステムへコピーするときも、所有権の保持では失敗しない。

`make install` は、最後に `~/.local/bin/vi-imitation` に、`current` の本体を指す symlink を置く。
`~/.local/bin` が PATH に入っていれば、`vi-imitation` という名前で起動できる。
symlink の置き場所は、`make install LINK_DIR=<ディレクトリ>` で変えられる。
`LINK_DIR=` と空にすると、symlink を置かない。
`LINK_DIR` に symlink でない `vi-imitation` があれば、上書きせずに、配布物をコピーする前に失敗する。

```sh
make install
vi-imitation main.go
```

本体を環境の標準のエディタにするなら、シェルの設定で `EDITOR` と `VISUAL` に `vi-imitation` を入れる。
`git commit` や `crontab -e` などのツールが、本体を起動して、本体が終わるまで待つ。

本体は、symlink をたどった先の実行ファイルの隣の `extensions/` を読む。
このため、`current` や `~/.local/bin` の symlink から起動しても、標準の拡張機能が動く。

同じ名前の配布物がすでにあれば、`make install` はコピーし直す。
ほかの名前の古い配布物のディレクトリは消さないので、`current` を前の配布物へ張り直せば戻せる。
同じ場所には、利用者の拡張機能（`extensions/`）と、手元でビルドした tree-sitter と markdown の文法も置かれる。
このため、ディレクトリごと消す `uninstall` は用意していない。

### 標準入力から読んだ中身を編集する

Vim と同じく、起動の引数に `-` を書くと、標準入力から読んだ中身を名前の無いバッファで開く（要件定義 FR-158）。

```sh
git log --oneline | vi-imitation -
printf 'hoge\nあいう\n' | vi-imitation -R -
```

- 標準入力を終わりまで読んでから画面を開く。読む間は「vi-imitation: 標準入力から読んでいます...」を 1 行出す。読み終えた後のキーは、端末（`/dev/tty`）から読む
- 読んだバッファは未保存の変更がある扱いで、`:q` は `E37` のエラーになる。`:w ファイル` で名前を付けて保存するか、`:q!` で捨てて閉じる。`:set filetype=` でファイルの種類を決められる
- `-R` と一緒に書くと、編集を禁止して開き、変更の無い扱いにするので、`:q` で閉じられる。空の入力も変更の無い扱いにする
- 末尾の改行の有り無しと正しくない UTF-8 のバイトは、ファイルを開くときと同じく扱う
- 読む間に `<C-c>` を打つと、読んだ中身を捨て、空のバッファで開く（Vim と同じ）
- tmux と herdr の中では、ファイルを開くときと同じく、同じ window の server のタブとして開く。`:!` の中で起動したときは、`:!` を実行した client のタブに開き、そのタブを閉じるまで待つ
- `-` は、ほかのファイルと一緒に書けない。名前が `-` のファイルは `./-` と書く
- 標準出力が端末でないとき（`vi-imitation - > out`）は、標準入力を読まずに誤りで終わる。`-` を書かずに標準入力をパイプにしたときも、誤りで終わる
