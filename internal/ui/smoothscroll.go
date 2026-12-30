package ui

// 見た目の行の単位の縦の位置（Content.SmoothScroll。FR-503）。
//
// 書き足すテキストと入力の行の組の出力を折り返して描くときに使う。数え方は internal/scroll の smooth.go にあり、スクロールの操作
// （internal/command の smoothscroll.go）と同じである。行の分け方（wrapper）、描き方（drawWrapped）、"<<<" と "@@@" の印（drawMarks）、
// マウスの位置（hitText）は、本文と同じものを使う。

// smoothKey は、縦の位置を決めたときの入力である（Renderer.smoothAt）。
type smoothKey struct {
	ok          bool
	line, byte  int // カーソルの位置
	rows, width int // 表示領域の行数と本文の幅
	rule        lineRule
}

// scrollSmooth は、カーソルが表示領域に入るように、縦の位置を見た目の行の単位で更新する。
//
//   - カーソルが動いていなければ、余白を数え直さない。カーソルより下に書き足されて余白が足りなくなっても、読んでいる所を動かさないためである
//   - 表示領域の大きさか行の並べ方が変わったら、最後の見た目の行の下を空けないように、上の行を見せる。幅が変わったら、
//     最初の行の途中の位置を、前の幅で数えた列に当たる見た目の行に直す
//   - 末尾に追従していれば（Content.ShowTail）、カーソルの列と見た目の行を変えずに、最後の見た目の行まで見せる
//
// req: FR-503
func (r *Renderer) scrollSmooth(text Text, cur cursorPlace) {
	k := smoothKey{ok: true, line: cur.line, byte: cur.byte, rows: r.textRows(), width: r.textWidth(), rule: r.rule}
	prev := r.smoothAt
	r.smoothAt = k
	r.valid = topKey{} // 折り返さない描画に戻ったら、縦の位置を決め直す
	r.left, r.topFill = 0, 0
	same := prev.ok && prev.rows == k.rows && prev.width == k.width && prev.rule == k.rule
	if prev.ok && prev.width != k.width && k.width > 0 {
		r.skip = r.skip * prev.width / k.width
	}
	v := r.scrollView(text, k.rows)
	margin := v.Margin
	if same && prev.line == k.line && prev.byte == k.byte {
		margin = 0
	}
	v.KeepVisible(cur.line, cur.row, cur.x, margin)
	if !same {
		v.Fill()
	}
	if r.showTail {
		v.ShowTail(cur.line, cur.row)
	}
	r.setView(v)
}
