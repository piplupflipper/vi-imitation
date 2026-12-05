package ext

import "fmt"

// MethodNoWrapSet は、拡張機能から本体への通知である（#564 で API 0.34.0 に足した）。params は NoWrapSetParams。
// 行を折り返す窓（本体の設定の lineWrap.enabled が真）の中で、指定した行の塊だけを折り返さずに描き、塊ごとに横へスクロールさせる
// （基本設計 6.7 の「行の折り返し」の「折り返さない塊」。FR-388、FR-389）。
// markdown の描画の拡張機能が、窓の幅に収まらないテーブルの行を、罫線をそろえたまま横にずらして見せるのに使う。
//
// 塊の行は、折り返さない窓の行と同じく 1 つの見た目の行に描き、右の端で切る（仮想テキスト、隠した範囲、色を含む）。
// 塊の行は、同じ窓ではどれも同じ横の位置（塊の左の端の列）から描くので、同じ列の文字は縦にそろう。
// 横の位置は、カーソルが塊の行にあれば、折り返さない窓の横のスクロールと同じ規則（scroll.sideMargin の余白を残してカーソルを見せる）で動き、
// カーソルが塊を出ても保つ。塊の中の空の行（行末のセルしか無い行。罫線を inline の仮想テキストで描いた行など）にカーソルがあるときも
// 動かさず、カーソルを本文の 0 列目に描く（0.34.0 の本体から）。塊の行の上でマウスの横のホイールを回すと、その塊の位置だけを mouse.scrollColumns の列だけ送る。
// 塊の行の上の j、k、gj、gk、スクロール、マウスで押した位置は、塊の行の高さを 1 とし、塊の左の端から数えた見た目の列で数える。
// 塊の外の行は、今までどおり折り返す。行を折り返さない窓（lineWrap.enabled が偽）では、この一覧は何もしない。
//
// 一覧は、送った拡張機能とバッファの組ごとに持ち、同じ組の前の一覧だけを置き換える。空の一覧を送ると、その組の塊を消す（折り返して描く）。
// 行の番号は、行番号の列の色（gutter/set）と同じく、本体がバッファへ編集を適用するたびにその編集に合わせてずらす。
// Version の扱いも診断と同じである（現在より新しい番号の一覧は捨て、本体が覚えている編集より古い番号の空でない一覧も捨てる）。
// HideModes の扱いは隠した範囲（conceal/set）と同じで、ModeInsert を書けば、インサートモードの窓ではその塊を無いものとして扱い、折り返して描く。
// 拡張機能が異常で終わるか止まったら、本体はその拡張機能の塊をすべて消す。
//
// 古い本体（0.33.0 まで）は、知らない通知として捨てる（ログに残すだけ）ので、塊の行も折り返して描く。
// 使う拡張機能は、要る版を VersionLess で initialize の apiVersion と比べ、古い本体では折り返されても崩れない形で描く。
const MethodNoWrapSet = "noWrap/set"

// NoWrapRegion は、折り返さずに描く行の塊の 1 つである。
//
// 塊どうしが重なるか（行を共有するか）、同じ拡張機能や別の拡張機能の塊と重なるときは、重なる塊をつないだ全体を 1 つの塊として扱う
// （どの行も同じ横の位置から描く）。隣り合うだけの塊（前の塊の EndLine が次の塊の StartLine）は、別の塊である。
type NoWrapRegion struct {
	// StartLine は塊の最初の行、EndLine は塊の最後の行の次の行である（0 から数える。[StartLine, EndLine) の半開の範囲。
	// GutterHighlight と同じ数え方）。StartLine と EndLine が同じなら空の塊で、何もしない。
	// EndLine が StartLine より小さい塊と、負の行は、Validate が誤りにする。バッファの外の行は無視する。
	StartLine int `json:"startLine"`
	EndLine   int `json:"endLine"`
}

// NoWrapSetParams は、noWrap/set の params である。
type NoWrapSetParams struct {
	Buffer BufferID `json:"buffer"`
	// Version は、一覧を計算するもとにしたバージョン番号である。
	Version Version `json:"version"`
	// Regions は、バッファ全体について、この拡張機能が折り返さずに描く塊の一覧である。空（nil を含む）なら、その組の塊を消す。
	Regions []NoWrapRegion `json:"regions"`
	// HideModes は、この一覧を無いものとして扱うモードの名前である（hidemode.go）。ModeInsert を書くと、インサートモードの窓では
	// 塊の行も折り返して描く。空なら、どのモードでも折り返さない。
	HideModes []Mode `json:"hideModes,omitempty"`
}

// Validate は、どの塊も行が負でなく、終わりが始まりより前でないことと、HideModes の名前を本体が知ることを確かめる。
// 本体は、誤りのある通知をログに書いて捨てる（前の一覧を残す）。
func (p *NoWrapSetParams) Validate() error {
	if err := checkHideModes(p.HideModes); err != nil {
		return err
	}
	for i, r := range p.Regions {
		if r.StartLine < 0 || r.EndLine < r.StartLine {
			return fmt.Errorf("regions[%d]: invalid line range [%d, %d)", i, r.StartLine, r.EndLine)
		}
	}
	return nil
}
