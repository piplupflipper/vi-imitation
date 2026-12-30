package ui

import (
	"regexp"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/fold"
)

// Content は、ポップアップの窓の中に描くバッファの描画の入力である（Float.View、Float.List、Console.Output、Preview.View）。
// 窓の中を描くとき（renderContent）に読むものだけを持つ。画面の全体の入力（Frame）と同じ名前のフィールドは、同じ型と同じ意味にする。
// 行番号の列、検索の一致の色、ヤンクした範囲の色、見比べの色、折りたたみ、スクロールバー、起動の案内、帯は、窓の中に描かないので持たない。
type Content struct {
	// Text は、窓の中に描くバッファの内容である。
	Text Text
	// Cursor は、窓の中のカーソルの位置である。範囲の外なら、最も近いバッファの中の位置として描く。
	Cursor buffer.Position
	// Mode は、窓の中のバッファのモードである。ModeCommandLine は、窓の中では ModeNormal として描く（renderContent）。
	Mode Mode
	// Selection は、窓の中のバッファの選択である。
	Selection Selection
	// OperatorPending は、オペレーターの後でモーションを待っているかどうかである。カーソルを下線の形にする。
	OperatorPending bool
	// Decorations は、構文の色の範囲を行ごとに分けたものである。nil なら色を付けない。
	Decorations *Decorations
	// Diagnostics は、診断の範囲の一覧である。範囲の始まりの行には、印の列に診断の印も出す。
	Diagnostics []Diagnostic
	// Signs は、行の印の一覧である。
	Signs []Sign
	// Wrap は、長い行を窓の中の幅で折り返して描くかである（FR-156）。
	Wrap bool
	// SmoothScroll は、行を折り返すときに、どの行も途中の見た目の行から見せ、見た目の行の単位で送るかである（FR-503。smoothscroll.go）。
	// Wrap が false なら読まない。internal/editor が、書き足すテキストと入力の行の組の出力（Console.Output）にだけ立てる。
	// 画面の全体（Frame）には無く、偽として描く。
	SmoothScroll bool
	// ShowTail は、SmoothScroll のときに、カーソルが窓から出ない限り、最後の見た目の行を見せるかである（FR-503）。
	// カーソルの上下の余白より優先する。internal/editor が、出力の末尾に追従している間だけ立てる。画面の全体（Frame）には無い。
	ShowTail bool
	// LineLayout は、Text の行の文字を画面の列に並べるときの入力である（FR-161、FR-170。whitespace.go）。
	LineLayout
	// Margins は、カーソルの上下と左右に残す余白である（FR-174）。
	Margins Margins
}

// body は、バッファの表示領域に本文、印の列、行番号の列を描く部分（drawBody）の入力である。
// 画面の全体（Frame。newBody）と窓の中（Content。renderContent）の両方から作る。
// Content のほかのフィールドは、画面の全体を描くときだけ値を持つ。意味は Frame の同じ名前のフィールドの doc にある。
type body struct {
	Content
	Gutter      []GutterHighlight
	LineNumbers LineNumbers
	Folds       *fold.Table
	Search      *regexp.Regexp
	Highlights  []Highlight
	Diff        *Diff
}

// content は、f のうち、Content と同じ名前のフィールドを写したものを返す。
// 両方の型に同じ名前のフィールドを足したら、ここにも足す（TestFrameContentCopiesAll が確かめる）。
func (f *Frame) content() *Content {
	return &Content{
		Text:            f.Text,
		Cursor:          f.Cursor,
		Mode:            f.Mode,
		Selection:       f.Selection,
		OperatorPending: f.OperatorPending,
		Decorations:     f.Decorations,
		Diagnostics:     f.Diagnostics,
		Signs:           f.Signs,
		Wrap:            f.Wrap,
		LineLayout:      f.LineLayout,
		Margins:         f.Margins,
	}
}

// newBody は、画面の全体の入力 f から、バッファの表示領域を描く入力を作る。
func newBody(f *Frame) *body {
	return &body{
		Content:     *f.content(),
		Gutter:      f.Gutter,
		LineNumbers: f.LineNumbers,
		Folds:       f.Folds,
		Search:      f.Search,
		Highlights:  f.Highlights,
		Diff:        f.Diff,
	}
}

// renderContent は、窓の中のバッファ c を描いた画面を返す。窓の大きさの子の Renderer（Renderer.float など）で呼ぶ。
// 格子の最後の 2 行（画面の全体ではステータス行とコマンドラインの行）には描かない。呼び出し側は、表示領域の行だけを窓へ写す。
func (r *Renderer) renderContent(c *Content) Screen {
	b := &body{Content: *c}
	if b.Mode == ModeCommandLine {
		// コマンドラインは画面の最後の行に描く（render）。窓の中は、コマンドラインに入る前のノーマルモードとして描く。
		b.Mode = ModeNormal
	}
	g, text, cur := r.drawBody(b)
	row, col := r.cursorScreen(text, b, cur)
	return Screen{Grid: g, Cursor: r.bodyCursor(b, row, col)}
}
