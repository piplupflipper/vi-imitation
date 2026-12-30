package editor

import (
	"cmp"
	"slices"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
)

// 閉じかけの部品の client が受けた入力の扱い（#1143）。
//
// 部品を閉じても、部品の client のいるポップアップかペインは、端末多重化ソフトが閉じるまで残り、その間のキーは部品の client に届く。
// このキーを元の client のものにするのは、利用者が、窓をやめて元の画面に戻るために閉じたときだけである（closedByUser）。
//
//	閉じ方                                                    キーと貼り付け                        マウス
//	<Esc>、q、:q など、利用者のキーを本体が処理して閉じた     元の client の端末で受けたものにする  捨てる
//	もう一度打つと閉じるコマンドで閉じた                      元の client の端末で受けたものにする  捨てる
//	窓を待つのをやめた（<Space>E<Esc> など）                  元の client の端末で受けたものにする  捨てる
//	項目を選んで閉じた（本体が閉じても、拡張機能が閉じても）  捨てて知らせる（dropClosedInput）     捨てる
//	拡張機能が自分から閉じた、異常終了、別の client の操作    捨てて知らせる（dropClosedInput）     捨てる
//
// 項目を選んだ後のキーは、これから開くファイルに向けたものである。開く時点を本体は知れないので、元の client に渡すと、元のファイルを編集する。
// 開いたファイルに渡す形は #1068 で扱う。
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

// editorClosedInput は、閉じかけの部品の client が受けた入力の扱いを決める状態である（Editor.closedInput）。本体の全体で 1 つだけ持つ。
// 入力を元の client のものにしている間の状態（closingInput）は、キーの列（keyQueue）が持つ。
// 読み書きするのはイベントループの goroutine だけである。extResults は、最初に書き込むときに作る（settleClosed）。
type editorClosedInput struct {
	// typing は、キーを処理している client である。処理の間だけ入り、部品を利用者のキーで閉じたかを決めるのに使う（typedBy、closedByUser）。
	typing *clientView
	// extResults は、拡張機能ごとの、選んだ項目への結果を伝えた回数である（settleClosed）。
	extResults map[string]int
	// views は、部品の client が繋ぐ前に、利用者のキーで閉じた部品である（closedView）。
	views []*closedView
}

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

// typedBy は、client c のキーを処理している間（Editor.closedInput の typing）にし、元へ戻す関数を返す。
func (e *Editor) typedBy(c *clientView) (done func()) {
	prev := e.closedInput.typing
	e.closedInput.typing = c
	return func() { e.closedInput.typing = prev }
}

// closedByUser は、読み込んでいる client の部品 f を、利用者が、窓をやめて元の画面に戻るために閉じるところかを返す。
// closeFloat が閉じる前に呼ぶ。次のどれかである。
//
//   - 本体が、その client のキーを処理して閉じる（<Esc>、q、:q）。マクロの再生のキーも同じである。項目を選ぶ処理（selectFloat）と、
//     拡張機能のイベントの処理（handleEvent）の間は、当たらない
//   - もう一度打つと閉じるコマンドを利用者が打ち、それを待つ間に、拡張機能が閉じる（windowWait.closed）
//   - 利用者が、窓を待つのをやめた（cancelWindowWait）
//
// 利用者が前に f で操作したこと（floatState.acted）は、根拠にしない。拡張機能は、操作とは別の理由で、後から閉じることがある。
func (e *Editor) closedByUser(f *floatState) bool {
	c := e.view
	w := c.windowWait
	return e.closedInput.typing == c || f.canceled || w != nil && w.token != "" && w.closed && w.ext == f.ext && f.id <= w.since
}

// selectionResult は、イベント ev が、拡張機能が選んだ項目への結果を本体に伝えるものなら、その拡張機能を、ほかなら空を返す。
// 結果は、ファイルか窓を開く、操作かコマンドを実行する、本文を編集する（レジスターを貼る項目も同じ）のどれかである。
//
// 知らせ（message/show）は含めない。選んだ項目と関係の無い知らせ（LSP の拡張機能が流す言語サーバーの知らせなど）が、選んだファイルを
// 開く前に届くと、続きのキーが元のファイルを編集するためである。
func selectionResult(ev exthost.Event) string {
	switch ev := ev.(type) {
	case *exthost.EditorOpenRequest:
		return ev.Extension
	case *exthost.PopupOpenRequest:
		return ev.Extension
	case *exthost.PaneOpenRequest:
		return ev.Extension
	case *exthost.EditorExecuteRequest:
		return ev.Extension
	case *exthost.EditRequest:
		return ev.Extension
	}
	return ""
}

// settleClosed は、拡張機能 extID が選んだ項目への結果を伝え（selectionResult）、本体が処理し終えた後に呼ぶ。extID の閉じた窓に向けて
// 打ったキーの続きを捨てるのを終える（dropClosedInput）。この後のキーは、利用者が、結果の出た画面を見て打ったものである。
// 処理の前に呼ぶと、ファイルが開く前に、元のファイルを編集する。
func (e *Editor) settleClosed(extID string) {
	if e.closedInput.extResults == nil {
		e.closedInput.extResults = map[string]int{}
	}
	e.closedInput.extResults[extID]++
	for _, c := range e.clients {
		if w := c.withdrawn; w != nil && w.from != nil && w.from.ext == extID {
			c.withdrawn = nil
		}
	}
}

// floatSettled は、閉じた部品 f の後の画面が決まっているかを返す。別のタブへ移って閉じたか、閉じた後に f の拡張機能が、選んだ項目への
// 結果を伝えたとき（settleClosed）である。
func (e *Editor) floatSettled(f *floatState) bool {
	return f.landed || f.ext != "" && e.closedInput.extResults[f.ext] != f.resultsAt
}

// passClosedInput は、読み込んでいる client の部品 f を閉じるときに、その部品の client comp（繋いでいなければ nil）の入力の扱いを決める。
//
// req: FR-67, FR-115
func (e *Editor) passClosedInput(f *floatState, comp *component) {
	f.resultsAt, f.closedMsg = e.closedInput.extResults[f.ext], e.message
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
		e.closedInput.views = slices.DeleteFunc(e.closedInput.views, func(v *closedView) bool { return now.Sub(v.at) > closedViewKeep })
		v := &closedView{c: c, f: f, at: now}
		e.closedInput.views = append(e.closedInput.views, v)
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
	return e.keys.closingFor(c) || slices.ContainsFunc(e.closedInput.views, func(v *closedView) bool { return v.c == c && v.f.pane && !v.over })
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
	i := slices.IndexFunc(e.closedInput.views, func(v *closedView) bool { return v.f.id == info.View && v.f.pane == info.Pane })
	if i < 0 {
		return false
	}
	v := e.closedInput.views[i]
	e.closedInput.views = slices.Delete(e.closedInput.views, i, i+1)
	if !v.c.attached() {
		return false
	}
	comp := &component{f: v.f, term: term, muxPane: info.MuxPane}
	e.passFrom(v.c, comp)
	go e.forwardInput(v.c, term, comp)
	comp.exit()
	return true
}

// dropClosedInput は、閉じた部品の client で受けた入力 in を捨て、捨てたことを 1 回だけ知らせる。窓か、選んだ項目に向けて打ったものである。
//
// 元の client の端末で続けて打つキーも、短い間だけ捨てる（discardKeys）。続きのキー（dd の 2 つ目の d など）だけが元のタブに届くと、
// 本文を書き換えるためである。次のときは、続きを捨てない。
//
//   - 閉じた後の画面が決まっている（floatSettled）。続きは、選んだファイルを見て打ったものでありうる
//   - <Esc>、<C-c>、<CR> を捨てた。打っていた列は、そこで終わっている
func (e *Editor) dropClosedInput(in keyInput) {
	comp, f := in.comp, in.comp.f
	if in.isMouse() || f == e.float || slices.Contains(e.panes, f) {
		return
	}
	if comp.stopClosing != nil {
		return // 元の client の <C-c> が待つのを終えた（keyQueue.add）。<C-c> より前に打ったものなので、続けて打つキーは捨てない
	}
	quits := in.paste == "" && (in.key == editcmd.Esc || in.key == interruptKey)
	ends := quits || in.paste == "" && in.key == editcmd.Special(editcmd.CodeEnter)
	if w := in.c.withdrawn; ends && w != nil && w.from == f {
		in.c.withdrawn = nil
	}
	if quits || comp.told {
		return
	}
	comp.told = true
	if ends || e.floatSettled(f) {
		e.message = warnMessage("閉じた窓で打ったキーを捨てました")
		return
	}
	reason := "窓が閉じました"
	if e.message != f.closedMsg {
		reason = cmp.Or(e.message.Text, reason) // 閉じた後に出た知らせ（拡張機能の異常終了など）は、残して添える
	}
	notice := reason + windowDiscards
	e.discardKeys(in.c, &withdrawnQuestion{from: f, window: f.ext, input: true, notice: notice, done: "窓が閉じたので、続けて打ったキーを捨てました"})
	e.message = warnMessage(notice)
}
