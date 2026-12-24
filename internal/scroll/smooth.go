package scroll

// 見た目の行の単位の縦の位置（View.Smooth。FR-503）。
//
// 書き足すテキストと入力の行の組の出力を折り返して描くときに使う。本文（Neovim の 'smoothscroll' がオフ）は、最初の行が表示領域より
// 高く、カーソルがその行にあるときだけ、最初の行の途中から見せる。末尾を見続ける表示領域で同じにすると、表示領域より高い行の後に
// 短い行が続いたとき、短い行だけが見えて残りが空き、ホイールでは高い行の途中を見せられない。
// そこで、どの行も途中から見せられるものとし、位置を (Top, Skip) の見た目の行で、余白も見た目の行の数で数える。
//
// どの操作も、数える行を表示領域の行数の数倍で打ち切るので、手間はバッファの行の数によらない。

// normalize は、Top と Skip を、バッファの中の見た目の行に収める。行が減ったか、行の高さが変わった後に呼ぶ。
func (v *View) normalize() {
	v.Top = min(max(v.Top, 0), v.count()-1)
	v.Skip = min(max(v.Skip, 0), v.plines(v.Top, false)-1)
}

// atStart は、バッファの最初の見た目の行から見せているかを返す。
func (v *View) atStart() bool { return v.Top == 0 && v.Skip == 0 }

// smoothMargin は、見た目の行で数える余白の行数である。上下の余白を同時に残せる数に抑える。
func (v *View) smoothMargin(so int) int { return min(max(so, 0), max(v.Height-1, 0)/2) }

// back は、行 line の row 番目の見た目の行から、k 行だけ上の見た目の行を返す。バッファの最初の見た目の行で止まる。
func (v *View) back(line, row, k int) (l, r int) {
	for k > row {
		if line == 0 {
			return 0, 0
		}
		k -= row + 1
		line--
		row = v.plines(line, false) - 1
	}
	return line, row - k
}

// forward は、行 line の row 番目の見た目の行から、k 行だけ下の見た目の行を返す。バッファの最後の見た目の行で止まる。
func (v *View) forward(line, row, k int) (l, r int) {
	for {
		h := v.plines(line, false)
		if row+k < h {
			return line, row + k
		}
		if line == v.count()-1 {
			return line, h - 1
		}
		k -= h - row
		line, row = line+1, 0
	}
}

// below は、行 line の row 番目の見た目の行より下にある見た目の行の数を、limit で頭打ちにして返す。
func (v *View) below(line, row, limit int) int {
	n := v.plines(line, false) - 1 - row
	for l := line + 1; l < v.count() && n < limit; l++ {
		n += v.plines(l, false)
	}
	return min(max(n, 0), limit)
}

// rowsTo は、表示領域の最初の見た目の行から、行 line の row 番目の見た目の行までの行数を返す。上にあれば負である。
// 絶対値が limit を超えると分かったら、数えるのをやめて limit か -limit を返す。
func (v *View) rowsTo(line, row, limit int) int {
	if line < v.Top || line == v.Top && row < v.Skip {
		d := v.Skip - row
		for l := line; l < v.Top && d < limit; l++ {
			d += v.plines(l, false)
		}
		return -min(d, limit)
	}
	d := row - v.Skip
	for l := v.Top; l < line && d < limit; l++ {
		d += v.plines(l, false)
	}
	return min(d, limit)
}

// Place は、カーソル（行 cursor の row 番目の見た目の行）が、表示領域の k 行目（0 から数える）に来るように Top と Skip を決める。
// 上に行が足りなければ、バッファの先頭から見せる。
func (v *View) Place(cursor, row, k int) { v.Top, v.Skip = v.back(cursor, row, max(k, 0)) }

// PlaceTop は、カーソルを、上の余白（Margin）を残した表示領域の上の端に置く（zt）。
func (v *View) PlaceTop(cursor, row int) {
	k := v.smoothMargin(v.so())
	v.Place(cursor, row, k)
	if k == 0 && v.Skip > 0 && v.Marker > 0 && v.Height > 1 {
		v.Place(cursor, row, 1) // 印（Marker）の下にカーソルを置かない
	}
}

// PlaceBottom は、カーソルを、下の余白（Margin）を残した表示領域の下の端に置く（zb）。バッファの最後の側には、余白を求めない。
func (v *View) PlaceBottom(cursor, row int) {
	v.Place(cursor, row, v.Height-1-v.below(cursor, row, v.smoothMargin(v.so())))
}

// KeepVisible は、カーソル（行 cursor の row 番目の見た目の行の、左の端から x 列目）が、上下に so 行の余白を残して表示領域に
// 入るように Top と Skip を決める。既に入っていれば動かさない。バッファの端の側には、余白を求めない。
// 表示領域から 1 画面より遠く離れていれば、カーソルを中ほどに置く。ただし、最後の見た目の行の下は空けない。
// 最初の行の途中から見せるときは、印（Marker）の下にカーソルを置かない。
//
// req: FR-503
func (v *View) KeepVisible(cursor, row, x, so int) {
	v.normalize()
	h := v.Height
	cursor = min(max(cursor, 0), v.count()-1)
	if h <= 0 {
		v.Top, v.Skip = cursor, 0
		return
	}
	so = v.smoothMargin(so)
	d := v.rowsTo(cursor, row, 2*h+1)
	top := so
	if v.Skip > 0 && x < v.Marker {
		top = min(max(top, 1), h-1)
	}
	bottom := h - 1 - v.below(cursor, row, so)
	switch {
	case d < top && !v.atStart():
		if d <= -h {
			top = h / 2
		}
		v.Place(cursor, row, top)
		if top == 0 && v.Skip > 0 && x < v.Marker && h > 1 {
			v.Place(cursor, row, 1)
		}
	case d > bottom:
		if d > 2*h {
			bottom = max(h/2, h-1-v.below(cursor, row, h))
		}
		v.Place(cursor, row, bottom)
	}
}

// Fill は、最後の見た目の行の下に空いた行があり、上に隠した行があれば、空いた行を埋めるまで表示領域を上へ戻す。
// 表示領域の大きさか行の高さが変わった後に呼ぶ。
//
// req: FR-503
func (v *View) Fill() {
	v.normalize()
	if empty := v.Height - 1 - v.below(v.Top, v.Skip, max(v.Height, 1)); empty > 0 {
		v.Top, v.Skip = v.back(v.Top, v.Skip, empty)
	}
}

// LimitEnd は、カーソルを最後の見た目の行に置いても上の余白（Margin）を残せる位置まで、表示領域を上へ戻す。
// 送った後の位置を、次に描くときの KeepVisible が動かさないようにするためである。
func (v *View) LimitEnd() {
	v.normalize()
	want := v.smoothMargin(v.so())
	if want == 0 && v.Skip > 0 && v.Marker > 0 && v.Height > 1 {
		want = 1 // 印（Marker）の下でない行を 1 行は残す
	}
	if short := want - v.below(v.Top, v.Skip, want); short > 0 {
		v.Top, v.Skip = v.back(v.Top, v.Skip, short)
	}
}

// ShowTail は、最後の見た目の行が見えていなければ、窓の一番下に来るまで表示領域を下へ送る。
// カーソル（行 cursor の row 番目の見た目の行）が窓から出るか、最初の行の印（Marker）の下に入りうるなら、送らない。
//
// req: FR-503
func (v *View) ShowTail(cursor, row int) {
	v.normalize()
	if v.TailShown() {
		return
	}
	last := v.count() - 1
	l, k := v.back(last, v.plines(last, false)-1, max(v.Height, 1)-1)
	if cursor < l || cursor == l && (row < k || row == k && k > 0 && v.Marker > 0) {
		return
	}
	v.Top, v.Skip = l, k
}

// ScrollRows は、表示領域を見た目の行で n 行だけ下（down が true）か上へ送り、動いたかを返す。
// 下へは、最後の見た目の行が、上の余白を残して最初の行に来るまで送れる（LimitEnd）。カーソルは InView で入れ直す。
//
// req: FR-503
func (v *View) ScrollRows(down bool, n int) bool {
	v.normalize()
	top, skip := v.Top, v.Skip
	if down {
		v.Top, v.Skip = v.forward(top, skip, n)
		v.LimitEnd()
	} else {
		v.Top, v.Skip = v.back(top, skip, n)
	}
	return v.Top != top || v.Skip != skip
}

// Edge は、表示領域の端に見えている見た目の行（bottom なら一番下、そうでなければ一番上）の、行と、その中の見た目の行を返す。
func (v *View) Edge(bottom bool) (line, row int) {
	if !bottom {
		return v.Top, v.Skip
	}
	return v.forward(v.Top, v.Skip, max(v.Height, 1)-1)
}

// TailShown は、最後の見た目の行が表示領域に見えているかを返す。
//
// req: FR-503
func (v *View) TailShown() bool {
	h := max(v.Height, 1)
	return v.below(v.Top, v.Skip, h) < h
}

// InView は、カーソル（行 cursor の row 番目の見た目の行）を、今の表示領域の、余白（Margin）を除いた範囲に最も近い見た目の行へ動かした
// 行と、その中の見た目の行を返す。返した位置では、KeepVisible が表示領域を動かさない。
//
// req: FR-503
func (v *View) InView(cursor, row int) (line, r int) {
	h := max(v.Height, 1)
	so := v.smoothMargin(v.so())
	top, bottom := so, h-1-so
	if v.Skip > 0 && v.Marker > 0 {
		top = min(max(top, 1), h-1)
	}
	if v.atStart() {
		top = 0
	}
	if rows := v.below(v.Top, v.Skip, h); rows < h {
		bottom = rows // 最後の見た目の行まで見えているので、下の余白を求めない
	}
	top = min(top, bottom)
	switch d := v.rowsTo(cursor, row, h+1); {
	case d < top:
		return v.forward(v.Top, v.Skip, top)
	case d > bottom:
		return v.forward(v.Top, v.Skip, bottom)
	}
	return cursor, row
}
