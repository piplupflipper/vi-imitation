// Command vi-imitation-ext-git は、git 連携の標準の拡張機能である（要件定義 4.14。FR-104、FR-250〜FR-252、FR-441、FR-442。基本設計 6.9）。
//
// 本体（internal/exthost）が子プロセスとして起動し、標準入出力で JSON-RPC のメッセージをやり取りする。
// 標準出力はメッセージに使うので、ログは標準エラー出力へ書く。宣言ファイルは同じディレクトリの manifest.json である。
//
// 提供するコマンドは次の 5 つである（名前と既定のキーは仮）。
//
//   - git.diffHead（既定のキーは <Leader>gd）: カーソルのあるバッファのファイルの、git の HEAD の版を、
//     編集を禁止したファイルでないバッファとして開き（buffer/create。FR-88）、そのバッファと見比べる（diff/start。FR-99）。
//     HEAD の版のバッファは、端末多重化ソフトのペインを分割した新しい編集の client のタブになる（基本設計 6.8）
//   - git.changes（既定のキーは <Leader>gV）: 比べる元のコミットと作業ツリーの間で違うファイルの一覧を、中央のポップアップの
//     ファインダーに出し、選んだファイルを開いて比べる元の版と見比べる（FR-250、FR-251）。比べる元は引数（:git.changes main、
//     :git.changes HEAD、:git.changes origin/develop...）で、省けば既定のブランチ（origin/HEAD、origin/main、origin/master、main、master の
//     最初に在るもの）と HEAD の merge-base である（resolveBase）
//   - git.changesHead（既定のキーは <Leader>gv）: 比べる元を HEAD にした git.changes（作業ツリーの変更の一覧）
//   - git.blameLine（既定のキーは <Leader>gb）: カーソル行を最後に変えたコミットの短いハッシュ、作者、日時、メッセージの全文を、
//     カーソルの近くのポップアップ（popup/show）に出す（FR-441）。保存していない変更を含むバッファの中身を git blame --contents - に渡す
//   - git.fileHistory（既定のキーは <Leader>gh）: カーソルのあるバッファのファイルを変えたコミットの一覧を、名前を変える前まで辿って
//     （git log --follow）新しい順に中央のポップアップのファインダーに出し、選んだコミットの時点の版を git.changes と同じ並びで
//     今のファイルと見比べる（FR-442）。名前を変える前のコミットは、その時点のパスの版を読む
//
// 行の印、行末の blame、ファイル全体の blame、コミットが入れた変更の見比べなど、この他の範囲は要件定義 7 章の未決事項で、持たない。
package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"
)

func main() {
	if err := run(); err != nil {
		log.Fatalf("vi-imitation-ext-git: %v", err)
	}
}

// run は、本体が標準入力を閉じるか、シグナルを受け取るまで、メッセージを処理する。
func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return newExtension().server.Run(ctx)
}
