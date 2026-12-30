package editor

import (
	"github.com/piplupflipper/vi-imitation/internal/buffer"
)

// 書き足すテキストと入力の行の組の出力の折り返しと、折り返しているときの末尾の追従（FR-503。基本設計 1.4 の「出力の折り返し」）。
//
// 折り返すかは、本文と同じ設定（lineWrap.enabled）の今の値で決める。見た目の行の数え方は screenLines、描き方は ui.Content.Wrap で、
// どちらも本文と同じ ui の折り返しの部品を使う。縦の位置は、見た目の行の単位で持つ（ui.Content.SmoothScroll、command.SmoothViewport）。
//
// 折り返さないときの追従は、カーソルが最後の行にあるかだけで決まる（FR-272）。折り返すと、最後の行が窓より高いことも、
// 最後の行の途中に少しずつ書き足されることもあるので、次のように決める。
//
//   - 追従するときは、カーソルを最後の行の行末に置く。最後の見た目の行が見え、幅が変わっても最後の見た目の行にいるためである
//   - カーソルが最後の行にあっても、利用者がその行の中を読んでいる間（consoleWrap.reading）は追従しない

// consoleWrap は、折り返しているときの末尾の追従の状態である（consoleState.wrap）。
type consoleWrap struct {
	// on は、最後に見た設定で、出力を折り返しているかである（syncConsoleWrap）。偽の間は、ほかの欄を読まない。
	on bool
	// reading は、利用者が最後の行の中の、最後の見た目の行より上を読んでいることを表す（noteConsoleMove）。
	reading bool
	// at は、最後にキーを処理したか追従した後の、出力のカーソルの位置である。次のキーで動いた向きを見分けるのに使う。
	at buffer.Position
	// tail は、追従で最後に置いたカーソルの位置である。折り返しをやめたときに、利用者が置いた位置と見分ける。
	tail buffer.Position
	// heldByte は、ビジュアルモードかキーの列の途中なので追従しなかったとき（tailState.followHeld）の、カーソルの行の中の位置である。
	heldByte int
}

// readingTail は、書き足すテキストと入力の行の組 f の出力を折り返していて、利用者が最後の行の中を読んでいるかを返す。
// このときは、カーソルが最後の行にあっても末尾に追従しない。
func (f *floatContent) readingTail() bool { return f.con != nil && f.con.wrap.on && f.con.wrap.reading }

// followingTail は、組の中身 f の出力を折り返していて、末尾に追従しているかを返す。カーソルが最後の行にあり、読んでいるのでも、
// ビジュアルモードかキーの列の途中に書き足されて追従を止めているのでもないときである。
// 追従している間は、描いた窓に、いつも最後の行の最後の見た目の行が見えている（ui.Content.ShowTail、settleConsoleTails）。
func (f *floatContent) followingTail() bool {
	if f.con == nil || !f.con.wrap.on || f.con.wrap.reading || f.followHeld {
		return false
	}
	return f.con.out.state.Cursor().Line >= f.con.out.buf.LineCount()-1
}

// consoleRow は、組の出力 out の位置 p の、行の中の何番目の見た目の行かと、その行の見た目の行の数を返す。
// 折り返していないか、まだ描いていなければ、0 と 1 である。
func (e *Editor) consoleRow(out *bufferState, p buffer.Position) (row, rows int) {
	l, ok := screenLines{e: e, bs: out, st: out.state}.lines()
	if !ok || p.Line >= out.buf.LineCount() {
		return 0, 1
	}
	line := out.buf.Line(p.Line)
	rows = l.Rows(p.Line, line)
	return min(l.Column(p.Line, line, p.Byte)/l.Width(), rows-1), rows
}

// consoleToTail は、組 f の出力のカーソルを最後の行の行末へ移し、末尾への追従を続ける。折り返しているときだけ呼ぶ。
//
// req: FR-503
func (f *floatContent) consoleToTail() {
	w, st := &f.con.wrap, f.con.out.state
	st.CursorToTail()
	w.reading, w.at, w.tail = false, st.Cursor(), st.Cursor()
}

// syncConsoleWrap は、組 f の出力を折り返すかを、設定の今の値に合わせる。描く前と、書き足す前と、中身を置き換える前に呼ぶ。
// 変わったとき（初めて描くときと :set wrap、:set nowrap の後）に末尾に追従していれば、新しい描き方で末尾を見せる。
// 折り返しをやめたら、行末に置いたカーソルを行の先頭へ戻す（横にスクロールさせないため）。追従していなければ、カーソルを動かさない。
//
// req: FR-503
func (e *Editor) syncConsoleWrap(f *floatState) {
	w := &f.con.wrap
	on := e.lineWrap()
	if on == w.on {
		return
	}
	out := f.con.out
	cur, last := out.state.Cursor(), out.buf.LineCount()-1
	follow := cur.Line >= last && !f.readingTail() && !holdingFollow(out)
	w.on, w.reading, w.at = on, false, cur
	switch {
	case !follow:
	case on:
		f.consoleToTail()
	default:
		if cur == w.tail {
			out.state.SetCursor(buffer.Position{Line: last})
		}
		// 折り返していたときの最初の行から見せると、行が低くなった分だけ末尾の下が空く。
		vp := out.state.Viewport
		vp.SetView(max(last+1-vp.Rows(), 0), 0, -1)
	}
}

// noteConsoleMove は、キーかマウスを処理した後の組 f の出力のカーソルから、利用者が最後の行の中を読んでいるか
// （consoleWrap.reading）を決め直す。折り返していなければ何もしない。
//
//   - 最後の行の最後の見た目の行にいれば、読んでいない（追従する）。移動としての G は、State が最後の行の行末へ移すので
//     （command の moveMotion）、行の高さと今までの状態によらずここに当たる
//   - 上の行から最後の行へ移ってきたら、その行の全体が窓に入るなら追従し（FR-272 の「最後の行へ戻すと、また追従する」）、
//     窓より高ければ、読み進めている途中として追従しない。追従するときは、カーソルの列を変えずに、描くときに行の全体が入るまで
//     窓を送る（ui.Content.ShowTail）
//   - 最後の行の中で、上の見た目の行へ動いたら、追従しない
//   - 窓を利用者の指した所に置く操作（ホイール、<C-e>、<C-y>、上へ送る <C-u> と <C-b>、クリックとドラッグ。
//     command.State.TakeViewMoved）では、末尾を見せるために窓を送り直さない。操作の後に最後の見た目の行が見えていなければ、
//     カーソルが最後の行にあっても、読んでいるとして追従しない
//
// req: FR-503
func (e *Editor) noteConsoleMove(f *floatState) {
	if f == nil || f.con == nil || !f.con.wrap.on {
		return
	}
	w, out := &f.con.wrap, f.con.out
	cur, prev, viewMoved := out.state.Cursor(), w.at, out.state.TakeViewMoved()
	w.at = cur
	if cur.Line < out.buf.LineCount()-1 {
		w.reading = false
		return
	}
	if cur == prev && !viewMoved {
		return // 幅が変わって行の中の位置が変わっても、利用者がカーソルを動かすまでは決め直さない
	}
	row, rows := e.consoleRow(out, cur)
	was, _ := e.consoleRow(out, prev)
	switch {
	case f.followHeld && cur.Line == f.heldLine:
		// 選んでいる間に行が伸びると、動かなくても最後の見た目の行でなくなるので、追従を止めたときの見た目の行と比べる。
		held, _ := e.consoleRow(out, buffer.Position{Line: cur.Line, Byte: w.heldByte})
		w.reading = row < held
	case row >= rows-1:
		w.reading = false
	case prev.Line != cur.Line:
		w.reading = rows > out.state.Viewport.Rows()
	case row < was:
		w.reading = true
	}
	if viewMoved && f.followingTail() && !out.state.TailShown() {
		w.reading = true
	}
}

// settleConsoleTails は、読み込んでいる client の画面を描いた後に、出している組の出力（中央のポップアップと分割したペイン）のうち、
// 末尾に追従しているのに最後の見た目の行が見えていないものを直し、描き直しが要るかを返す。
// 窓が低くなるか狭くなって、最後の行の途中にあるカーソルと末尾が同時に入らなくなったときに起きる。カーソルを行末へ移して末尾を見せる。
// ビジュアルモードとキーの列の途中では、選択とオペレーターの範囲を変えないために、カーソルを動かさず、読んでいるとする。
//
// req: FR-503
func (e *Editor) settleConsoleTails() bool {
	redraw := e.settleConsoleTail(e.float)
	for _, p := range e.panes {
		redraw = e.settleConsoleTail(p) || redraw
	}
	return redraw
}

// settleConsoleTail は、settleConsoleTails の、部品 f の分である。
func (e *Editor) settleConsoleTail(f *floatState) bool {
	if f == nil || !f.followingTail() || f.con.out.state.TailShown() {
		return false
	}
	out := f.con.out
	if row, rows := e.consoleRow(out, out.state.Cursor()); row >= rows-1 {
		return false // カーソルのある最後の見た目の行は、窓に出力の行があれば見えている
	}
	if holdingFollow(out) {
		f.con.wrap.reading = true
		return false
	}
	f.consoleToTail()
	return true
}
