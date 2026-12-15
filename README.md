# vi-imitation ✨

<p align="center">
  <img src="docs/logo.png" width="320" alt="vi-imitation (vii) ロゴ">
</p>

Vim のキーバインドで動く、ターミナル用のモーダルエディタだよ〜💅
本体は端末の中で動くから、いつものターミナルでそのまま使えちゃう🖥️

## とりあえず動かす 🚀

```sh
make dist
dist/vi-imitation-<コミット>-<OS>-<アーキテクチャ>/vi-imitation [ファイル ...]
```

起動したらノーマルモードになるから、あとは Vim と同じキーで編集するだけ〜🎹
`:w` で保存、`:q` で終了ね👋
保存してない変更があると `:q` は `E37` って怒るから、捨てて終わりたいときは `:q!` で🗑️

`make build` で作る `bin/vi-imitation` でも起動はできるんだけど、標準の拡張機能（LSP とか DAP とか）が入らないの🥺
ちゃんと使うなら `make dist` のほうにしてね〜！

構文ハイライトが最初から付くのは Go と JSON と JSONC だけなの🎨
Python とかに色を付けたいときは、設定に tree-sitter のパーサを足してね〜（`config.example.jsonc` の `treesitter` のとこにコメントアウトした例があるよ🐍）
パーサは手元で取ってきてビルドするから、PATH に `git` と C コンパイラ（`cc`）が要るの🧰
Markdown の装飾も、初めて使うときに同じように文法をビルドするよ〜
くわしくは [docs/usage.md](docs/usage.md) の「パーサを足す」を見てね👀

毎日使うなら `make install` が楽ちん🏠
配布物を `~/.local/share/vi-imitation/` に写して、`current` をその版に張り替えてくれるよ〜
`~/.local/bin/vi-imitation` に symlink も置くから、`~/.local/bin` が PATH に入ってれば名前だけで起動できる🪄

```sh
make install
vi-imitation [ファイル ...]
```

置き場所を変えたいときは `make install INSTALL_DIR=<ディレクトリ>` ね📁
symlink の置き場所は `LINK_DIR=<ディレクトリ>`、置きたくないときは `LINK_DIR=` で🙅
古い版は消さないから、`current` を前の版に張り直せばすぐ戻せる🔙

`vi` で起動したい子は、シェルの設定に `alias vi=vi-imitation` って書いとけば OK 👌
`git commit` とかでも使いたいなら、`EDITOR` と `VISUAL` も `vi-imitation` にしてね✍️

## ドキュメント 📚

| 知りたいこと | 読むところ |
|---|---|
| 設定の書き方と拡張機能の使い方 🎀 | [docs/usage.md](docs/usage.md) |
| Vim とどこが違うの？ 🤔 | [docs/vim-differences.md](docs/vim-differences.md) |
| 動かない、画面が崩れる 😭 | [docs/debugging.md](docs/debugging.md) |
| なにを作るか（要件定義） 📝 | [docs/requirements.md](docs/requirements.md) |
| どう作るか（基本設計） 🏗️ | [docs/basic-design.md](docs/basic-design.md) |
| どこまでできたか（要件ごとの進捗） 📊 | [docs/progress.md](docs/progress.md) |
| ビルドと開発のやり方 🔧 | [docs/development.md](docs/development.md) |

要件定義と基本設計はめっちゃ長いから、章と節ごとにファイルを分けてあるよ〜📂
上のリンク先は目次になってるから、読みたい章だけ開いてね💕

詳細設計の文書は作ってなくて、コードと doc コメントが詳細設計の代わりだよ📖

## AI エージェントに設定を書かせたいとき 🤖

ソースを取ってこなくても、本体に埋め込んだ文書を読めるよ〜✨

```sh
vi-imitation --docs                              # 話題の一覧
vi-imitation --docs config                       # 話題をまるごと読む
vi-imitation --docs --headings usage             # 話題の見出しの一覧
vi-imitation --docs usage 'Ex コマンドの一覧'    # 見出しを指定して 1 節だけ読む
```

要る話題だけ読ませれば、トークンの節約にもなっていい感じ💰

## 開発する 🛠️

```sh
make hooks   # コミット前に make check を流す Git フックを入れる（clone したら 1 回だけ）
make check   # 整形、型チェック、リント、テストをまとめて流す（CI と同じ中身）
make help    # ターゲットの一覧
```

Go と make と C コンパイラと git が要るよ〜🧰
リンターとかの開発ツールは `make` が勝手にバージョン固定で動かしてくれるから、インストールはいらないの🙌

必要なものの細かい話、`make` のターゲットの一覧、ディレクトリ構成は [docs/development.md](docs/development.md) を見てね👀
