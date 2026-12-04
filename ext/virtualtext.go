package ext

import "fmt"

// MethodVirtualTextSet は、拡張機能から本体への通知である。params は VirtualTextSetParams。
// バッファの位置に、本文に無い文字列（仮想テキスト）を色付きで出す（基本設計 6.1 の「仮想テキスト」。FR-231〜FR-234）。
// インレイヒント（LSP の textDocument/inlayHint）、行末の注記、行頭の空白の上に重ねるブロックの範囲の罫線などに使う。
//
// 一覧は、送った拡張機能とバッファの組ごとに持ち、同じ組の前の一覧だけを置き換える。空の一覧を送ると、その組の仮想テキストを消す。
// 位置は、診断（diagnostic/set）と同じく、本体がバッファへ編集を適用するたびにその編集に合わせてずらす（基本設計 6.7 の表示のデータ）。
// Version は一覧を計算するもとにしたバージョン番号で、扱いも診断と同じである（現在より新しい番号の一覧は捨て、本体が覚えている編集より
// 古い番号の空でない一覧も捨てる）。拡張機能が異常で終わるか止まったら、本体はその拡張機能の仮想テキストをすべて消す。
//
// 古い本体（0.18.0 まで）は、知らない通知として捨てる（ログに残すだけ）ので、仮想テキストは出ない。
const MethodVirtualTextSet = "virtualText/set"

// VirtualTextPlacement は、仮想テキストの置き方である（Neovim 0.12.5 の nvim_buf_set_extmark の virt_text_pos）。
type VirtualTextPlacement string

// 仮想テキストの置き方。
const (
	// VirtualTextInline は、位置の文字の前に差し込み、後ろの本文を右へずらす（virt_text_pos の "inline"）。
	// 位置が行の長さ以上なら、行の最後の文字の後ろに出す。本文と同じく、行を折り返すときは折り返し、横のスクロールでは一緒に送る。
	// カーソルは仮想テキストの上に置かない。
	VirtualTextInline VirtualTextPlacement = "inline"
	// VirtualTextEOL は、行末の後ろに 1 列空けて出す（virt_text_pos の "eol"）。位置の行だけを読み、バイトは並べる順にだけ使う。
	// 同じ行に複数あれば、位置のバイトの順（同じなら一覧の順）に 1 列ずつ空けて並べる。行を折り返すときも見た目の行を増やさず、
	// 右の端で切る。
	VirtualTextEOL VirtualTextPlacement = "eol"
	// VirtualTextOverlay は、位置の文字の列から、本文を右へずらさずに重ねて描く（virt_text_pos の "overlay"）。
	// 行末より右にもはみ出して描き、見た目の行の右の端で切る。
	VirtualTextOverlay VirtualTextPlacement = "overlay"
)

// VirtualTextChunk は、仮想テキストの、同じ色で描く 1 つの文字列である（Neovim の virt_text の [text, hl_group] の組）。
type VirtualTextChunk struct {
	// Text は、描く文字列である。改行、復帰、タブ文字は空白 1 つとして描く。ほかの制御文字は、本文と同じく ^A の形で描く。
	Text string `json:"text"`
	// Style は、色の種類の名前（Decoration.Style と同じ名前の表）である。空なら名前の色を付けない。
	Style string `json:"style,omitempty"`
	// Attr は、名前の色の上に重ねて直に付ける色と飾りである（TextAttr）。nil なら付けない。
	Attr *TextAttr `json:"attr,omitempty"`
}

// VirtualTextHLMode は、仮想テキストのセルの色と、その下のセルの色の合わせ方である（Neovim 0.12.5 の nvim_buf_set_extmark の hl_mode）。
type VirtualTextHLMode string

// 色の合わせ方。
const (
	// VirtualTextReplace は、下のセルの色を使わず、Chunks の色だけで描く（hl_mode の "replace"。既定）。
	VirtualTextReplace VirtualTextHLMode = "replace"
	// VirtualTextCombine は、下のセルの色（本文の構文の色、検索の一致、選択の色、見比べの色など）の上に Chunks の色を重ねる
	// （hl_mode の "combine"）。Chunks の色に無い背景と飾りは、下のセルのものが残る。overlay と eol で使い、inline では replace と同じである
	// （inline の文字の下に本文のセルは無い）。API 0.29.0 で足した（#397）。
	VirtualTextCombine VirtualTextHLMode = "combine"
)

// VirtualText は、バッファの 1 つの位置に出す仮想テキストである。
// 本体は、仮想テキストのセルに、本文の構文の色、診断、検索の一致、範囲の色、選択の色を重ねず、Chunks の色だけで描く
// （Neovim の hl_mode の既定の "replace"）。HLMode が combine なら、下のセルの色の上に重ねる。
type VirtualText struct {
	// Position は、仮想テキストを付ける位置である。Line がバッファの外なら描かない。
	// Byte が文字の途中を指すときは、その文字の位置として扱う。行の長さを超えれば行末の位置にする。
	Position Position `json:"position"`
	// Placement は、置き方である。
	Placement VirtualTextPlacement `json:"placement"`
	// Chunks は、描く文字列の並びである。
	Chunks []VirtualTextChunk `json:"chunks"`
	// Offset は、overlay の仮想テキストを描き始める列を、位置の文字の最初のセルから右へずらす列数である（API 0.29.0 で足した。#397）。
	// 位置の文字の最初のセルから描き始めの列の前までのセルは覆わず、本文（タブ文字の記号、行末の記号、選択の色）が残る。
	// タブ文字の途中の列や、空白だけの行の行末より右の列に、1 文字だけを重ねるのに使う（Neovim の virt_text_win_col に近いが、
	// 窓の列ではなく本文の位置から数えるので、横のスクロールと行の折り返しでは本文と一緒に動く）。
	// 行を折り返すときは、位置の文字の見た目の行の右の端で切る。負の値と、overlay でない置き方での 0 でない値は、Validate が誤りにする。
	// 古い本体（0.28.0 まで）は読まずに捨て、位置の文字の最初のセルから描く。
	Offset int `json:"offset,omitempty"`
	// HLMode は、下のセルの色との合わせ方である。空なら replace である。
	// 知らない値は、知らない置き方（Placement）と同じく Validate が誤りにし、本体は通知の全体を捨てる（前の一覧を残す）。
	// 後の版で値を足したら、使う拡張機能は initialize の apiVersion を見てから送る。
	// 古い本体（0.28.0 まで）は読まずに捨て、replace で描く。
	HLMode VirtualTextHLMode `json:"hlMode,omitempty"`
}

// VirtualTextSetParams は、virtualText/set の params である。
type VirtualTextSetParams struct {
	Buffer BufferID `json:"buffer"`
	// Version は、一覧を計算するもとにしたバージョン番号である。
	Version Version `json:"version"`
	// VirtualTexts は、バッファ全体について、この拡張機能が出す仮想テキストの一覧である。同じ位置の inline と overlay は、一覧の順に描く
	// （inline より先の overlay は inline の文字の上に重なり、後の overlay は inline の後ろの文字に重なる。Neovim の extmark を置いた順と同じ）。
	// 行末の位置の overlay の上には eol を描く。
	// 空（nil を含む）なら、その組の仮想テキストを消す。
	VirtualTexts []VirtualText `json:"virtualTexts"`
	// HideModes は、この一覧を無いものとして扱うモードの名前である（API 0.32.0 で足した。#528。hidemode.go）。
	// ModeInsert を書くと、インサートモードの窓では描かず、列の数え方にも数えない。空なら、どのモードでも描く。
	// 古い本体（0.31.0 まで）は読まずに捨てる。
	HideModes []Mode `json:"hideModes,omitempty"`
}

// Validate は、置き方が 3 つのどれかで、色の合わせ方が空か replace か combine で、Offset が負でなく overlay でだけ使われ、
// 色が "#rrggbb" か空であることと、HideModes の名前を本体が知ることを確かめる。
// 本体は、誤りのある通知をログに書いて捨てる（前の一覧を残す）。
func (p *VirtualTextSetParams) Validate() error {
	if err := checkHideModes(p.HideModes); err != nil {
		return err
	}
	for i, v := range p.VirtualTexts {
		switch v.Placement {
		case VirtualTextInline, VirtualTextEOL, VirtualTextOverlay:
		default:
			return fmt.Errorf("virtualTexts[%d]: unknown placement %q", i, v.Placement)
		}
		switch v.HLMode {
		case "", VirtualTextReplace, VirtualTextCombine:
		default:
			return fmt.Errorf("virtualTexts[%d]: unknown hlMode %q", i, v.HLMode)
		}
		if v.Offset < 0 || v.Offset != 0 && v.Placement != VirtualTextOverlay {
			return fmt.Errorf("virtualTexts[%d]: offset %d is not allowed for placement %q", i, v.Offset, v.Placement)
		}
		for j, c := range v.Chunks {
			if c.Attr == nil {
				continue
			}
			if err := c.Attr.Validate(); err != nil {
				return fmt.Errorf("virtualTexts[%d].chunks[%d]: %w", i, j, err)
			}
		}
	}
	return nil
}
