package command

import (
	"github.com/piplupflipper/vi-imitation/internal/command/target"
	"github.com/piplupflipper/vi-imitation/internal/scroll"
)

// 見た目の行の単位のスクロール（FR-503）。
//
// 行を折り返して描く表示領域のうち、書き足すテキストと入力の行の組の出力（SmoothViewport）では、どの行も途中の見た目の行から
// 見せられる（internal/scroll の smooth.go）。<C-e>、<C-y>、ホイール、選択のドラッグは見た目の行を送り、<C-d>、<C-f> などは
// 最初の行の途中で止まっても行の切れ目まで送り足さない。行を折り返さないときと、ほかの表示領域では、今までどおりに送る。

// SmoothViewport は、行を折り返すときに、どの行も途中の見た目の行から見せられる表示領域である。State.Viewport が満たせば使う。
type SmoothViewport interface {
	// SmoothScroll は、見た目の行の単位で送るかを返す。
	SmoothScroll() bool
}

// smoothScroll は、この State の表示領域を見た目の行の単位で送るかを返す。行を折り返さないときは false である。
func (s *State) smoothScroll() bool {
	vp, ok := s.Viewport.(SmoothViewport)
	return ok && vp.SmoothScroll() && s.screenWidth() > 0
}

// scrollRows は、表示領域を見た目の行で n 行だけ下（down が true）か上へ送り、カーソルを表示領域に入れる（<C-e>、<C-y>、ホイール）。
// 余白があってバッファの端で表示領域が動かなければ、actScrollLine と同じくカーソルを送る向きへ 1 行動かす。
//
// req: FR-503
func (s *State) scrollRows(v scroll.View, down bool, n int) {
	s.viewMoved = true
	if !v.ScrollRows(down, n) && v.Margin > 0 {
		s.cursor = s.halfPageCursor(down, 1)
		if s.mode.visual() {
			s.cursor = s.visualCursor()
		}
		s.followCursor()
	}
	s.cursorInView(&v)
	s.setView(v, true)
}

// cursorInView は、カーソルが表示領域 v の余白を除いた範囲に無ければ、最も近い見た目の行の、望みの列へ移す。
// 望みの列は、gj と gk と同じく、移した先の見た目の行の中の同じ列にする。
func (s *State) cursorInView(v *scroll.View) {
	v.LimitEnd()
	cur, row := s.viewCursor(), s.cursorRow()
	line, k := v.InView(cur, row)
	if line == cur && k == row {
		return
	}
	s.cursorToRow(s.viewLine(line), k)
}

// cursorToRow は、カーソルを行 l の k 番目の見た目の行の、望みの列へ移す。
func (s *State) cursorToRow(l, k int) {
	w := max(s.screenWidth(), 1)
	x := w - 1
	if s.want != target.WantEOL {
		x = s.want % w
	}
	s.want = k*w + x
	line, cols := s.line(l), s.columns()
	b := cols.ByteAt(l, line, s.want)
	// 見た目の行の右の端に入らずに送られた全角文字の手前の列は、その全角文字（次の見た目の行）を指すので、前の文字へ戻す。
	// 見た目の行をまたぐタブ文字の列も、最後のセルの見た目の行の文字になるので、同じく戻す。
	for x > 0 && cols.Column(l, line, b)/w > k {
		x--
		b = cols.ByteAt(l, line, k*w+x)
	}
	s.cursor = s.clampNormal(s.clampPos(pos(l, b)))
	if s.mode.visual() {
		s.cursor = s.visualCursor()
	}
	s.followCursor()
}

// CursorToTail は、カーソルを最後の行の行末へ移す。行を折り返して描くときに、最後の見た目の行を見せるのに使う（FR-503）。
func (s *State) CursorToTail() { s.SetCursor(s.lineEnd(s.lastLine())) }

// TakeViewMoved は、最後のキー（ほかの State が受けたホイールを含む）が、表示領域を利用者の指した所に置く操作だったかを返し、印を下ろす。
// <C-e>、<C-y>、ホイール、上へ送る <C-u> と <C-b>、マウスのクリックとドラッグである。呼び出し側は、末尾を見せるために
// 表示領域を送り直してよいかを、これで決める（FR-503）。
func (s *State) TakeViewMoved() bool {
	moved := s.viewMoved
	s.viewMoved = false
	return moved
}

// TailShown は、見た目の行の単位で送る表示領域に、最後の行の最後の見た目の行が見えているかを返す。
// ほかの表示領域と、まだ描いていない表示領域では true である。
func (s *State) TailShown() bool {
	if !s.smoothScroll() {
		return true
	}
	v, ok := s.scrollView()
	return !ok || v.TailShown()
}

// atTailRow は、カーソルが最後の行の最後の見た目の行にあるかを返す。
func (s *State) atTailRow() bool {
	l := s.lastLine()
	return s.cursor.Line >= l && s.cursorRow() >= s.ScreenLines.Rows(l, s.line(l))-1
}

// scrollWheelTailRows は、ScrollWheelTail の、見た目の行の単位で送るときの処理である。規則は同じで、「最後の行」を
// 「最後の見た目の行」に読み替える。追従を続けるときは、カーソルを最後の行の行末へ置く。
//
// req: FR-472, FR-503
func (s *State) scrollWheelTailRows(v scroll.View, down, focused bool, n int) {
	atTail := s.atTailRow()
	if down {
		c := 0
		for t := v; c < n && !t.TailShown(); c++ {
			t.ScrollRows(true, 1)
		}
		n = c
	}
	if n > 0 {
		s.scrollRows(v, down, n)
	}
	if focused || (!down && !atTail) {
		return
	}
	if v, ok := s.scrollView(); ok && v.TailShown() {
		s.CursorToTail()
		s.setView(v, true)
	}
}

// dragScrollRows は、mouseDragScroll の、見た目の行の単位で送るときの処理である。表示領域を over の絶対値の行だけ送り、
// 送った後の表示領域の端の見た目の行の、行の番号と左の端の列を返す。
//
// req: FR-503
func (s *State) dragScrollRows(v scroll.View, over int) (line, col int) {
	down := over > 0
	v.ScrollRows(down, max(over, -over))
	s.setView(v, false)
	l, k := v.Edge(down)
	return s.viewLine(l), k * max(s.screenWidth(), 1)
}
