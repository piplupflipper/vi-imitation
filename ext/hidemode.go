package ext

import "fmt"

// 一覧を描かないモード（decoration/set、virtualText/set、conceal/set の hideModes。#528 で API 0.32.0 に足した。FR-382。
// 基本設計 6.1 の「インサートモードの窓で描かない一覧」）。0.34.0 で足した noWrap/set の hideModes（NoWrapSetParams.HideModes。
// nowrap.go）も同じ名前を受け、そのモードの窓では塊を無いものとして扱う（塊の行も折り返す）。
//
// 拡張機能は、範囲の色、仮想テキスト、隠した範囲の一覧ごとに、その一覧を描かないモードの名前を並べられる（DecorationSetParams.HideModes、
// VirtualTextSetParams.HideModes、ConcealSetParams.HideModes）。本体は、そのモードの窓（編集の client の画面のバッファの表示領域）では、
// その一覧を無いものとして扱う。描かず、行の折り返しと列の数え方に数えず、カーソルを隠した文字に置かない規則（FR-370〜FR-374）と
// 編集のコマンドの対象（w、x など）にも使わない。一覧そのものは消さずに持ち、編集のたびに位置をずらす（範囲の色は #529 からずらす。6.1）ので、
// そのモードを抜けた窓は、拡張機能との往復を待たずに、持っている一覧で描く。
// markdown の描画の拡張機能が、インサートモードの間だけ素の Markdown を見せるのに使う（render-markdown.nvim の render_modes）。
//
// 窓のモードは、窓に出しているバッファ（client のタブのバッファ）の、そのバッファのキーを受けるモードである。
// フォーカスのあるポップアップのモード（window/change の Mode）ではない。ポップアップの入力の行で打っている間は、下のタブを素にしない。
//
// 0.32.0 の本体が知るモードの名前は ModeInsert（"insert"）だけである。ほかの名前（後の版で足すもの）は、知らない置き方（VirtualText.Placement）と
// 同じく Validate が誤りにし、本体は通知の全体を捨てる（前の一覧を残す）。後の版で名前を足したら、使う拡張機能は initialize の apiVersion を
// VersionLess で比べてから送る。
// 古い本体（0.31.0 まで）は hideModes を読まずに捨て、どのモードでも描く。使う拡張機能は、要る版を VersionLess で apiVersion と比べ、
// 古い本体では、そのモードの間は空の一覧を送って消す形に代える。

// checkHideModes は、hideModes の名前が、本体の知るモードの名前（ModeInsert だけ）かを確かめる。
// 値の検査は FR-382 の振る舞い（インサートモードの窓で描かない）そのものではないので、req の注釈は付けない。
func checkHideModes(ms []Mode) error {
	for i, m := range ms {
		if m != ModeInsert {
			return fmt.Errorf("hideModes[%d]: unknown mode %q", i, m)
		}
	}
	return nil
}
