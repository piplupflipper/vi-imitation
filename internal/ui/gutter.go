package ui

// 行番号の列と印の列の、拡張機能が行の範囲ごとに付ける色（gutter/set。基本設計 6.7 の「行番号の列の色」。#397、FR-347）。
//
// Neovim 0.12.5 の extmark の number_hl_group に合わせた。2026-12-02 に nvim --clean を tmux で動かし、capture-pane -e で次を確かめた。
//
//   - 色は LineNr の上に重ねる（number_hl_group の色に背景が無ければ、LineNr の背景が残る）
//   - 行を折り返した続きの見た目の行の行番号の列（番号を書かない空白）にも付く
//   - 見比べの詰め物の行の行番号の列には、詰め物の下の行の色が付く
//   - relativenumber の数字にも付く（本体は相対行番号を持たないので、扱いは無い）
//
// 印の列の色（Sign）は、Neovim の sign_hl_group と違い、印の記号の無い行のセルにも付ける（sign_hl_group は sign_text の無い extmark では
// 何も描かない）。印の列は、色のためだけには出さない（layout）。

// GutterStyle は、行番号の列か印の列に付ける色である（ext.GutterStyle）。名前の色（Style）の上に直の色（Attr）を重ねる。
type GutterStyle struct {
	// Style は、色の種類の名前である。Theme に無い名前なら名前の色を付けない。
	Style string
	// Attr は、名前の色の上に直に重ねる色と飾りである。
	Attr Attr
}

// attr は、theme の名前の色の上に直の色を重ねた属性を返す。
func (s *GutterStyle) attr(theme Theme) Attr {
	return theme.attr(s.Style).Over(s.Attr)
}

// GutterHighlight は、バッファの行の範囲に付ける、行番号の列と印の列の色である（ext.GutterHighlight）。
type GutterHighlight struct {
	// StartLine と EndLine は、色を付ける最初と最後の行（両端を含む）である。
	StartLine, EndLine int
	// Number と Sign は、行番号の列と印の列の色である。nil なら付けない。
	Number, Sign *GutterStyle
}

// gutterAttr は、1 行の行番号の列と印の列に重ねる属性である。has が false の列には重ねない。
type gutterAttr struct {
	number, sign       Attr
	hasNumber, hasSign bool
}

// gutterByLine は、行 top から top+rows まで（rows+1 行。見比べの詰め物の行は表示領域の下の行に付くことがある）の、
// 行番号の列と印の列に重ねる属性を返す。Frame.Gutter の範囲を一覧の順に重ね、後のものほど上にする。色が無ければ nil を返す。
// 時間は、範囲の数と、表示領域に掛かる行の数の積に比例する。
//
// req: FR-347
func (d *drawer) gutterByLine(rows int) []gutterAttr {
	if len(d.f.Gutter) == 0 || d.r.numWidth == 0 && d.r.gutter == 0 {
		return nil
	}
	top := d.r.top
	out := make([]gutterAttr, rows+1)
	for i := range d.f.Gutter {
		h := &d.f.Gutter[i]
		lo, hi := max(h.StartLine, top), min(h.EndLine, top+rows)
		if lo > hi || h.Number == nil && h.Sign == nil {
			continue
		}
		var num, sign Attr
		if h.Number != nil {
			num = h.Number.attr(d.theme)
		}
		if h.Sign != nil {
			sign = h.Sign.attr(d.theme)
		}
		for n := lo; n <= hi; n++ {
			g := &out[n-top]
			if h.Number != nil {
				g.number, g.hasNumber = g.number.Over(num), true
			}
			if h.Sign != nil {
				g.sign, g.hasSign = g.sign.Over(sign), true
			}
		}
	}
	return out
}

// gutterAt は、gutterByLine の結果 gs から、バッファの line 行目の属性を返す。範囲の外か gs が nil ならゼロ値である。
func (d *drawer) gutterAt(gs []gutterAttr, line int) gutterAttr {
	if i := line - d.r.top; i >= 0 && i < len(gs) {
		return gs[i]
	}
	return gutterAttr{}
}
