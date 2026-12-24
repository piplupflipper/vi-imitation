# 要件定義

エディタ `vi-imitation`（名称の決定は #197）の要件と、構成についての決定を定める。
実装の判断に迷ったときは、この文書を基準にする。
比較した案は書かず、決定した内容だけを書く。

要件を満たすための構成は、[基本設計](basic-design.md)にある。
要件ごとの実装とテストの有無は、[進捗](progress.md)にある。

要件の表の ID（`FR-01` など）は、ソースとテストのコメントが参照するので、変更しない。
要件を削除した場合、その ID は欠番にする。
1 つの ID にまとめていた振る舞いを分ける場合は、元の ID に 1 つの振る舞いを残し、残りに新しい ID を振る。
新しい ID は、元の ID と同じ表の、元の ID の後ろに置く。

1 つの PR が要件の振る舞いの一部だけを実装する場合も、この規則でその PR の中で ID を分け、実装した側の ID にだけ注釈を付ける（#238）。
[進捗](progress.md)は、注釈の有無だけで状態を決める。
ID を分けずに注釈を付けると、残りの振る舞いが無いのに「実装とテスト」と表示される。

## 目次

本文は、章と節ごとに [requirements/](requirements/) のファイルに分けてある。
章と節の番号は、ソースのコメントが参照するので、変更しない。

- [1. 目的](requirements/01-purpose.md)
  - [1.1 引き継がない Vim の仕様](requirements/01-purpose.md#11-引き継がない-vim-の仕様)
- [2. 用語](requirements/02-terms.md)
- [3. 対象とする範囲](requirements/03-scope.md)
  - [3.1 対象](requirements/03-scope.md#31-対象)
  - [3.2 対象外](requirements/03-scope.md#32-対象外)
- [4. 機能要件](requirements/04-01-editing.md)
  - [4.1 編集](requirements/04-01-editing.md#41-編集)
  - [4.2 拡張機能](requirements/04-02-extensions.md)
  - [4.3 標準の拡張機能](requirements/04-03-standard-extensions.md)
  - [4.4 設定](requirements/04-04-settings.md)
  - [4.5 レジスターとマクロ](requirements/04-05-registers-macros.md)
  - [4.6 段階 3 の要件の出どころ](requirements/04-06-stage3-sources.md)
  - [4.7 server と client](requirements/04-07-server-client.md)
  - [4.8 ポップアップと表示の部品](requirements/04-08-popups-display-parts.md)
  - [4.9 編集と保存と外部のコマンド](requirements/04-09-editing-saving-external.md)
  - [4.10 ヘルプと見た目の設定](requirements/04-10-help-appearance.md)
  - [4.11 LSP と DAP のインターフェイスとキーの既定値](requirements/04-11-lsp-dap-interface-keys.md)
  - [4.12 diff](requirements/04-12-diff.md)
  - [4.13 拡張機能の管理](requirements/04-13-extension-management.md)
  - [4.14 段階 3 の標準の拡張機能](requirements/04-14-stage3-extensions.md)
  - [4.15 マウス](requirements/04-15-mouse.md)
  - [4.16 コマンドラインの補完](requirements/04-16-cmdline-completion.md)
  - [4.17 インサートモードの補完](requirements/04-17-insert-completion.md)
- [5. 非機能要件](requirements/05-non-functional.md)
- [6. 決定事項](requirements/06-decisions.md)
- [7. 未決事項](requirements/07-open-items.md)
- [8. 開発の段階](requirements/08-stages.md)
  - [8.1 段階 3 で確かめることの判定の基準](requirements/08-stages.md#81-段階-3-で確かめることの判定の基準)
