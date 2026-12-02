package ext

import "fmt"

// MethodGutterSet は、拡張機能から本体への通知である（API 0.29.0 で足した。#397）。params は GutterSetParams。
// バッファの行の範囲ごとに、行番号の列に色を付ける（基本設計 6.7 の「行番号の列の色」。Neovim 0.12.5 の extmark の
// number_hl_group に当たる）。tree-sitter の拡張機能が、カーソルを含む構文のまとまりの行の行番号に色を付けるのに使う（FR-268）。
//
// 一覧は、送った拡張機能とバッファの組ごとに持ち、同じ組の前の一覧だけを置き換える。空の一覧を送ると、その組の色を消す。
// 行の番号は、印（sign/set）と同じく、本体がバッファへ編集を適用するたびにその編集に合わせてずらす（基本設計 6.7 の表示のデータ）。
// Version の扱いも診断と同じである（現在より新しい番号の一覧は捨て、本体が覚えている編集より古い番号の空でない一覧も捨てる）。
// 拡張機能が異常で終わるか止まったら、本体はその拡張機能の色をすべて消す。
//
// 行の範囲で送るので、まとまりの行の数によらず、1 つの範囲は数十バイトである。カーソルが動くたびに送ってよい。
//
// 印の列の色（Neovim の sign_hl_group）は、まだ持たない。印の列を出す条件と一緒に、使う拡張機能を作るときに
// GutterHighlight の省ける項目として足す（PR #507 のレビューの必須 2）。
//
// 古い本体（0.28.0 まで）は、知らない通知として捨てる（ログに残すだけ）ので、色は付かない。
const MethodGutterSet = "gutter/set"

// GutterStyle は、行番号の列に付ける色である。
// 名前の色（Style）の上に直の色（Attr）を重ね、その結果を行番号の列の色（linenr）の上に重ねる
// （空の色と付けない飾りは下の色のまま。Neovim の number_hl_group が LineNr の背景を残すのと同じ）。
type GutterStyle struct {
	// Style は、色の種類の名前（Decoration.Style と同じ名前の表）である。空なら名前の色を付けない。
	Style string `json:"style,omitempty"`
	// Attr は、名前の色の上に重ねて直に付ける色と飾りである（TextAttr）。nil なら付けない。
	Attr *TextAttr `json:"attr,omitempty"`
}

// GutterHighlight は、バッファの行の範囲に付ける、行番号の列の色である。
//
// 同じ行に複数の範囲が掛かれば、拡張機能の ID の順、同じ拡張機能の中では一覧の順に重ね、後のものほど上にする
// （decoration/set と同じ並べ方）。重ねる順を拡張機能が決める項目（Neovim の priority）は、後の版で省ける項目として足す余地を残してある（#398）。
type GutterHighlight struct {
	// StartLine は色を付ける最初の行、EndLine は色を付ける最後の行の次の行である（0 から数える。[StartLine, EndLine) の半開の範囲）。
	// Range（終わりの位置を含まない）と、window/change の top と bottom（bottom は最後まで描いた行の次の行）と同じ数え方である。
	// StartLine と EndLine が同じなら空の範囲で、何も付けない。EndLine が StartLine より小さい範囲と、負の行は、Validate が誤りにする。
	// バッファの外の行には付けない。
	StartLine int `json:"startLine"`
	EndLine   int `json:"endLine"`
	// Number は、行番号の列の色である。nil なら付けない。
	// 列の全体（右寄せの前の空白と右の空けた 1 列を含む）に付け、行を折り返した続きの見た目の行と、その行の上の見比べの詰め物の行の
	// 行番号の列にも付ける（Neovim 0.12.5 と同じ）。行番号の列を出していなければ描かない。
	Number *GutterStyle `json:"number,omitempty"`
}

// GutterSetParams は、gutter/set の params である。
type GutterSetParams struct {
	Buffer BufferID `json:"buffer"`
	// Version は、一覧を計算するもとにしたバージョン番号である。
	Version Version `json:"version"`
	// Highlights は、バッファ全体について、この拡張機能が付ける色の一覧である。空（nil を含む）なら、その組の色を消す。
	Highlights []GutterHighlight `json:"highlights"`
}

// Validate は、範囲の行が負でなく、終わりが始まりより前でなく、色が "#rrggbb" か空であることを確かめる。
// 本体は、誤りのある通知をログに書いて一覧の全体を捨てる（前の一覧を残す。virtualText/set と同じ扱い）。
func (p *GutterSetParams) Validate() error {
	for i, h := range p.Highlights {
		if h.StartLine < 0 || h.EndLine < h.StartLine {
			return fmt.Errorf("highlights[%d]: invalid line range [%d, %d)", i, h.StartLine, h.EndLine)
		}
		if h.Number != nil && h.Number.Attr != nil {
			if err := h.Number.Attr.Validate(); err != nil {
				return fmt.Errorf("highlights[%d].number: %w", i, err)
			}
		}
	}
	return nil
}
