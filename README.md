# vi-imitation

<p align="center">
  <img src="docs/logo.png" width="320" alt="vi-imitation (vii) ロゴ">
</p>

Vim のキーバインドで動く、ターミナル用のモーダルエディタである。
本体は端末の中で動くので、普段使っているターミナルでそのまま使える。

## 起動する

```sh
make dist
dist/vi-imitation-<コミット>-<OS>-<アーキテクチャ>/vi-imitation [ファイル ...]
```

起動するとノーマルモードになり、Vim と同じキーで編集する。
`:w` で保存し、`:q` で終了する。
保存していない変更があると、`:q` は `E37` のエラーを出す。
変更を捨てて終了するときは `:q!` を使う。

`make build` で作る `bin/vi-imitation` も起動できるが、標準の拡張機能（LSP、DAP など）を読み込まない。
普段の編集に使うときは、`make dist` で作る配布物の本体を起動する。

初めから構文ハイライトが付く言語は、Go、JSON、JSONC である。
Python など、ほかの言語に色を付けるときは、設定に tree-sitter のパーサを足す。
`config.example.jsonc` の `treesitter` に、コメントアウトした例がある。
パーサは手元で取得してビルドするので、PATH に `git` と C コンパイラ（`cc`）が要る。
Markdown の装飾も、初めて使うときに同じ方法で文法をビルドする。
詳細は [docs/usage.md](docs/usage.md) の「パーサを足す」にある。

日常的に使うときは、`make install` でインストールする。

```sh
make install
vi-imitation [ファイル ...]
```

`make install` は、配布物のディレクトリを `~/.local/share/vi-imitation/` の下にコピーし、`current` の symlink をコピーしたディレクトリに付け替える。
環境変数 `XDG_DATA_HOME` を設定しているときのコピー先は、`$XDG_DATA_HOME/vi-imitation/` の下になる。
`~/.local/bin/vi-imitation` にも本体への symlink を置くので、`~/.local/bin` が PATH に入っていれば、名前だけで起動できる。

配布物の置き場所は、`make install INSTALL_DIR=<ディレクトリ>` で変更できる。
symlink の置き場所は、`make install LINK_DIR=<ディレクトリ>` で変更できる。
symlink を置かないときは、`make install LINK_DIR=` と空の値を渡す。
古いバージョンの配布物は削除しないので、`current` を前のバージョンのディレクトリに付け替えれば元に戻せる。

`vi` という名前で起動するときは、シェルの設定に `alias vi=vi-imitation` と書く。
`git commit` などから起動するエディタにするときは、環境変数 `EDITOR` と `VISUAL` に `vi-imitation` を設定する。

## ドキュメント

| 知りたいこと | 文書 |
|---|---|
| 設定の書き方と拡張機能の使い方 | [docs/usage.md](docs/usage.md) |
| Vim との違い | [docs/vim-differences.md](docs/vim-differences.md) |
| 動かないときと画面が崩れるときの調べ方 | [docs/debugging.md](docs/debugging.md) |
| 何を作るか（要件定義） | [docs/requirements.md](docs/requirements.md) |
| どう作るか（基本設計） | [docs/basic-design.md](docs/basic-design.md) |
| 要件ごとの進捗 | [docs/progress.md](docs/progress.md) |
| ビルドと開発の方法 | [docs/development.md](docs/development.md) |

`docs/` にあるすべての文書の区分と読む順序は、[docs/README.md](docs/README.md) にある。

要件定義と基本設計は長いので、章と節ごとにファイルを分けてある。
上の表のリンク先は目次なので、必要な章を選んで開く。

詳細設計の文書は作らず、コードと doc コメントで代える。

## AI エージェント向けの文書

AI エージェントに設定を書かせるときは、本体に埋め込んだ文書を読ませる。
ソースを取得しなくても、次のコマンドで読める。

```sh
vi-imitation --docs                              # 話題の一覧
vi-imitation --docs config                       # 話題の文書の全体
vi-imitation --docs --headings usage             # 話題の文書の見出しの一覧
vi-imitation --docs usage 'Ex コマンドの一覧'    # 見出しを指定した 1 節
```

必要な話題だけを読ませると、トークンの消費を抑えられる。

## 開発

```sh
make hooks   # コミット前に make check を実行する Git フックを有効にする（clone 後に 1 回）
make check   # 整形の検査、型チェック、リント、テストをまとめて実行する（CI と同じ内容）
make help    # ターゲットの一覧
```

開発には、Go、make、C コンパイラ、git が要る。
リンターなどの開発ツールは、`make` がバージョンを固定して実行するので、インストールは不要である。

必要なものの詳細、`make` のターゲットの一覧、ディレクトリ構成は、[docs/development.md](docs/development.md) にある。
