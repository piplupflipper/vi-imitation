package editor

import (
	"cmp"
	"slices"
	"time"
)

// 閉じかけの部品の client が受けた入力の扱い（#1143）。
//
// 部品を閉じても、部品の client のいるポップアップかペインは、端末多重化ソフトが閉じるまで残り、その間のキーは部品の client に届く。
// 端末多重化ソフトの外では、部品を閉じた後のキーは元のタブが受ける。中でも同じになるように、次のとおりに扱う。
//
//	閉じた理由                              キーと貼り付け                        マウス
//	利用者のキー（closedByUser）            元の client の端末で受けたものにする  捨てる
//	ほか（拡張機能の異常終了など）          捨てて知らせる（dropClosedInput）     捨てる
//
// 元の client のものにするのは、列の中である（keyQueue.passFrom）。後の処理（windowWait.dest など）は、受けた端末だけを見ればよい。
//
// 元の client の端末で受けるキーは、ポップアップかペインが閉じた後に打ったものである。別の接続で届くので、閉じかけの部品の client のキーより
// 先に着くことがある。このため、部品の client の接続が終わるまで、元の client のキーを列の外に取っておき、終わったら列に足す。
// 部品の client が終わらないときのために、closingLimit を上限にする。

// closingLimit は、閉じかけの部品の client の接続が終わるまで、元の client のキーを取っておく上限である（仮）。
const closingLimit = 500 * time.Millisecond

// closedViewKeep は、部品の client が繋ぐ前に閉じた部品を覚えておく長さである（仮。closedView）。
const closedViewKeep = 10 * time.Second

// closingInput は、利用者のキーで閉じた部品の client comp の入力を、元の client c のものにしている間の状態である。
type closingInput struct {
	c    *clientView
	comp *component
	// kept は、c の端末で受けて、comp の接続が終わるまで取っておく入力である。
	kept []keyInput
}

// closedView は、部品の client が繋ぐ前に、利用者のキーで閉じた部品である。端末多重化ソフトは、頼んだポップアップかペインを開いて
// フォーカスを移すので、その中で打ったキーを、後から繋ぐ部品の client から受け取るために覚える（attachClosed）。
type closedView struct {
	c  *clientView
	f  *floatState
	at time.Time
	// over は、次に開くペインの待ちが、部品の client の繋ぐのを待つ上限（closingLimit）を過ぎたことを表す（closingPane）。
	over bool
}

// passFrom は、client c の部品の client comp で受けた入力を、列の中のものと、この後に届くものの両方で、c の端末で受けたものにする。
// マウスは、comp の画面の中の位置なので捨てる。c の端末でこの後に受ける入力は、releaseFrom まで取っておく。
func (q *keyQueue) passFrom(c *clientView, comp *component) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.closing = append(q.closing, &closingInput{c: c, comp: comp})
	q.discard(func(_ int, k keyInput) bool { return k.comp == comp && k.isMouse() })
	for i := range q.items {
		if q.items[i].comp == comp {
			q.items[i].comp = nil
		}
	}
}

// add は、端末から届いた入力 in を、受けた端末に応じて列に積む（passFrom）。q.mu を持って呼ぶ。
// <C-c> は必ず列に積む。中断の印（clientView.intr）は client ごとなので、受けた端末を書き換えても、列とそろったままである。
func (q *keyQueue) add(in keyInput) {
	i := slices.IndexFunc(q.closing, func(cl *closingInput) bool {
		return cl.comp == in.comp || cl.c == in.c && in.comp == nil
	})
	switch {
	case i < 0:
	case in.comp != nil:
		if in.isMouse() {
			return
		}
		in.comp = nil
	case in.interrupts():
		// 中断は待たせない。取っておいた入力は、<C-c> より前に打ったものである。
		for q.release(in.c, nil) {
		}
	default:
		q.closing[i].kept = append(q.closing[i].kept, in)
		return
	}
	q.items = append(q.items, in)
	q.intr = q.intr || in.interrupts()
}

// releaseFrom は、部品の client comp の接続が終わったので、取っておいた元の client の入力を列に足す。passFrom の後でなければ何もしない。
// この後に comp から届く入力は無い。上限を過ぎて呼んだときは、届いても捨てる（componentInput）。
func (q *keyQueue) releaseFrom(comp *component) {
	q.mu.Lock()
	released := q.release(nil, comp)
	q.mu.Unlock()
	if released {
		signal(q.ready)
	}
}

// release は、client c の、c が nil なら部品の client comp の、取っておくのを 1 つ終える。同じ client の別の部品の client も
// 閉じかけなら、入力はその接続が終わるまで取っておく。終えるものが無ければ false を返す。q.mu を持って呼ぶ。
func (q *keyQueue) release(c *clientView, comp *component) bool {
	i := slices.IndexFunc(q.closing, func(cl *closingInput) bool { return cl.comp == comp || c != nil && cl.c == c })
	if i < 0 {
		return false
	}
	cl := q.closing[i]
	q.closing = slices.Delete(q.closing, i, i+1)
	if j := slices.IndexFunc(q.closing, func(o *closingInput) bool { return o.c == cl.c }); j >= 0 {
		q.closing[j].kept = slices.Concat(cl.kept, q.closing[j].kept)
		return true
	}
	q.items = append(q.items, cl.kept...)
	return true
}

// closingFor は、client c の閉じかけの部品の client の接続が残っているかを返す。
func (q *keyQueue) closingFor(c *clientView) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return slices.ContainsFunc(q.closing, func(cl *closingInput) bool { return cl.c == c })
}

// isMouse は、入力がマウスの出来事かを返す。
func (in keyInput) isMouse() bool { return in.paste == "" && in.key.IsMouse() }

// typedBy は、client c のキーを処理している間（Editor.typing）にし、元へ戻す関数を返す。
func (e *Editor) typedBy(c *clientView) (done func()) {
	prev := e.typing
	e.typing = c
	return func() { e.typing = prev }
}

// actedBy は、拡張機能 extID のイベントで画面を替える処理 f の間を、extID が動かしているもの（Editor.acting）とする。
func (e *Editor) actedBy(extID string, f func()) {
	prev := e.acting
	e.acting = extID
	defer func() { e.acting = prev }()
	f()
}

// closedByUser は、読み込んでいる client の部品 f を、利用者のキーで閉じるところかを返す。closeFloat が閉じる前に呼ぶ。次のどれかである。
//
//   - その client のキーを処理している（<Esc>、:q、項目の選択）か、窓を待つのをやめた（cancelWindowWait）
//   - 利用者が f で項目を選んだか popupKeys のキーを打った後に、f の拡張機能が f を閉じたか、別の窓かファイルに替えた
//   - f の中で頼んだコマンドの拡張機能が、f を閉じたか、別の窓かファイルに替えた
//   - f の拡張機能のコマンドを、別の端末で頼んだ（もう一度打つと閉じるコマンド）
//   - マクロの再生が閉じた
func (e *Editor) closedByUser(f *floatState) bool {
	c := e.view
	if e.typing == c || f.canceled || f.bs.state.Replaying() {
		return true
	}
	by := e.acting
	if by == "" {
		return false
	}
	w, r := c.windowWait, c.replay
	return f.asked == by || f.acted && f.ext == by ||
		w != nil && w.ext == by && (w.from == f || f.ext == by) || r != nil && r.ref.Extension == by
}

// passClosedInput は、読み込んでいる client の部品 f を閉じるときに、その部品の client comp（繋いでいなければ nil）の入力の扱いを決める。
//
// req: FR-67, FR-115
func (e *Editor) passClosedInput(f *floatState, comp *component) {
	if !e.closedByUser(f) {
		return
	}
	c := e.view
	if comp != nil {
		e.passFrom(c, comp)
		return
	}
	if f.pane && f.paneFocus || f.center && e.cfg.OpenPopup != nil {
		now := time.Now()
		e.closedViews = slices.DeleteFunc(e.closedViews, func(v *closedView) bool { return now.Sub(v.at) > closedViewKeep })
		v := &closedView{c: c, f: f, at: now}
		e.closedViews = append(e.closedViews, v)
		if f.pane {
			// 次のペインを待っていれば、このペインの部品の client が繋ぐのを、上限まで待つ（closingPane）。
			e.afterInLoop(closingLimit, func() {
				v.over = true
				e.settleWindow(c.windowWait)
			})
		}
	}
}

// closingPane は、client c の閉じかけのペインの部品の client が、まだ入力を送りうるかを返す。その入力は、次に開くペインの部品の client が
// 受ける入力より先に打ったものなので、ペインの待ちは、これが偽になるまで終えない（windowReady）。
func (e *Editor) closingPane(c *clientView) bool {
	return e.keys.closingFor(c) || slices.ContainsFunc(e.closedViews, func(v *closedView) bool { return v.c == c && v.f.pane && !v.over })
}

// passFrom は、部品の client comp の入力を client c のものにし始め、comp の接続が終わらないときのために上限のタイマーを掛ける。
func (e *Editor) passFrom(c *clientView, comp *component) {
	e.keys.passFrom(c, comp)
	comp.stopClosing = e.afterInLoop(closingLimit, func() { e.releaseFrom(c, comp) })
}

// releaseFrom は、閉じかけの部品の client comp の接続が終わったか、上限を過ぎたので、取っておいた client c のキーを処理できるようにする。
func (e *Editor) releaseFrom(c *clientView, comp *component) {
	if comp.stopClosing == nil {
		return
	}
	comp.stopClosing()
	comp.stopClosing = nil
	e.keys.releaseFrom(comp)
	e.settleWindow(c.windowWait) // ペインの待ちは、取っておいたキーが列に戻るまで終えない（windowReady）
}

// attachClosed は、部品 info.View が、繋ぐ前に利用者のキーで閉じたものなら、その部品の client の端末 term の入力を元の client のものにし、
// 部品の client を終わらせて true を返す。
//
// req: FR-67, FR-115
func (e *Editor) attachClosed(term Terminal, info ComponentInfo) bool {
	i := slices.IndexFunc(e.closedViews, func(v *closedView) bool { return v.f.id == info.View && v.f.pane == info.Pane })
	if i < 0 {
		return false
	}
	v := e.closedViews[i]
	e.closedViews = slices.Delete(e.closedViews, i, i+1)
	if !v.c.attached() {
		return false
	}
	comp := &component{f: v.f, term: term, muxPane: info.MuxPane}
	e.passFrom(v.c, comp)
	go e.forwardInput(v.c, term, comp)
	comp.exit()
	return true
}

// dropClosedInput は、閉じた部品の client で受けた入力 in を捨てる。利用者のキーで閉じたのでなければ、窓に向けて打っている途中なので、
// 捨てたことを知らせ、続けて打つキーも短い間だけ捨てる（discardKeys）。続きのキーだけが元のタブに届くと、本文を書き換えるためである。
func (e *Editor) dropClosedInput(in keyInput) {
	comp := in.comp
	if in.isMouse() || comp.told || comp.f == e.float || slices.Contains(e.panes, comp.f) {
		return
	}
	if comp.stopClosing != nil {
		return // 元の client の <C-c> が待つのを終えた（keyQueue.add）。<C-c> より前に打ったものなので、続けて打つキーは捨てない
	}
	comp.told = true
	notice := cmp.Or(e.message.Text, "窓が閉じました") + windowDiscards
	e.discardKeys(in.c, &withdrawnQuestion{input: true, notice: notice, done: "窓が閉じたので、続けて打ったキーを捨てました"})
	e.message = warnMessage(notice)
}
