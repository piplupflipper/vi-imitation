// Command vi-imitation-ext-markdown は、Markdown のバッファを、編集中のバッファの上で装飾して見せる標準の拡張機能である
// （要件定義 4.14。FR-357〜FR-366。基本設計 6.13）。オーナーの nvim の render-markdown.nvim に当たる。
//
// 本体（internal/exthost）が、ファイルの種類が markdown のバッファを開いたときに子プロセスとして起動する（宣言ファイル manifest.json の filetype の契機）。
// 標準入出力で JSON-RPC のメッセージをやり取りするので、ログは標準エラー出力へ書く。
//
// # 何をするか
//
// tree-sitter-markdown（tree-sitter-grammars）のブロック用とインライン用の 2 つの文法を、最初に Markdown のバッファを開いたときに
// 利用者の手元で取得してビルドし、dlopen で読み込み（grammar.go。internal/tsparser）、
// buffer/open と buffer/change のたびに構文木を増分で解析し直して（document.go）、本体の API を変えずに描ける範囲を
// decoration/set（範囲の色と飾り）と virtualText/set（本文に重ねる記号と、セルの幅をそろえる空白）で描く（render.go、table.go）。
//
//   - ATX の見出し: 行の色と背景、# の位置のレベルのアイコン
//   - 箇条書きの記号とチェックボックス: 深さで選んだ記号と、チェックの有無のアイコン
//   - コードブロック: 範囲の背景と言語の名前。インラインのコードの色
//   - 引用: > の位置の縦線
//   - 水平線: 窓の幅の罫線
//   - テーブル: 罫線とセルの幅の調整（窓の幅に収まるものだけ）
//   - 強調、打ち消し、リンク: 文字の色と飾り。記号と URL は隠さない（隠すのは段階 2。#523）
//
// 描き方と記号と色の既定は、render-markdown.nvim の既定と、オーナーの nvim（iceberg.vim）で見える色に合わせた（settings.go）。
//
// # 描かないとき
//
// バッファを出している窓がインサートモードの間は、描いたものを見せない（render-markdown.nvim の render_modes の既定と同じ）。
// 本体の拡張機能 API が 0.32.0 以降なら、一覧を空にせず、インサートモードの窓では描かない指定（hideModes）を付けて、インサートモードの
// 間も編集のたびに送り直す（本体がインサートモードの窓で描かない）。0.32.0 より前の本体では、窓の変化の知らせ（window/change。宣言ファイルの
// windowEvents）のモードを見て、インサートモードの間はそのバッファに描いたものをすべて消し、抜けたら描き直す。
// コマンド markdown.render.toggle で、すべてのバッファの描画を切り替える（:RenderMarkdown toggle）。
//
// # 描く範囲
//
// 描くのは、バッファを出している窓に見えている行と、その上と下の数画面分だけである（render-markdown.nvim と同じ）。
// スクロールして描いた範囲の端に近づいたら、窓の知らせで描き直す（extension.go の viewOf）。
// 構文の解析は全文に対して行う（範囲の外の構造が範囲の中の描き方を決めるため）が、増分の解析なので、編集のたびの時間は変わった所の大きさで決まる。
//
// # 設定
//
// 拡張機能の ID は markdown で、設定は extensions.settings.markdown に書く（形は settings.go の settings の doc）。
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
		log.Fatalf("vi-imitation-ext-markdown: %v", err)
	}
}

// run は、本体が標準入力を閉じるか、シグナルを受け取るまで、メッセージを処理する。
func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	x := newExtension()
	// 終わるときは用意と解析の goroutine を止めるだけにし、C のメモリの解放は待たない（extension.halt の doc）。
	defer x.halt()
	return x.srv.Run(ctx)
}
