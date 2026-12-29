package editor

import (
	"slices"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/command"
)

// 番号札の待ち（windowopens.go）のうち、窓が、フォーカスの移る分割したペインのもの（filer.pane。#791。FR-531）。
//
// ペインでは、キーを受ける端末が替わる。利用者のキーは、次の順に、別の端末に届く。
//
//  1. 分割の前は、コマンドを打った端末（元の client の端末）。本体が列に残す
//  2. 分割の後、部品の client が動き出す前は、新しいペインの端末。部品の client が読むまで、端末に残る
//  3. 部品の client が繋いだ後は、部品の client
//
// このため、待ちは、番号札の合う pane/open が届いた時でなく、部品の client が繋いだ時に終え、残したキーの宛先をその部品の client に替える
// （passToPane）。2 と 3 のキーは、その後に列に入る。繋ぐ前に渡さないのは、<CR> で選んだ後にフォーカスを戻す先を、部品の client が
// 知らせるペインの識別子で決めるためである（focusAfterPane）。
//
// 1 のキーが、元の client の読み取りの遅れで、部品の client が繋いだ後に届くことがある。元の端末がフォーカスの通知を送るなら（focus.go）、
// 失った通知は 1 のキーの後に届くので、それまで paneFocusWait を上限に待つ。通知を送らない端末では、順を決める手掛かりが無いので、
// 繋いだ時に終える。遅れて届いたキーは、元のタブで働く。
//
// tmux は、client が通知を求めた時点のフォーカスを知らせないので、起動してからペインを移っていない client は、まだ通知を受けていない。
// このときは、端末多重化ソフトの設定（Config.PaneFocusEvents）で、失った通知が届くかを決める（floatState.focusEvents）。
// tmux 3.4 は、focus-events が off でも、attach した時に、中のペインへフォーカスを得た通知を送る。このときは、失った通知が届かないので、
// 上限まで待つ。設定で打ち切らないのは、待てば、上限までに遅れて届いたキーの順も保てるためである。
//
// 分割に失敗したら、本体は同じ部品を中央のポップアップへ移す（paneOpenRequest）。移した時に待ちを終え、ポップアップにキーを渡す。

// paneFocusWait は、部品の client が繋いだ後に、コマンドを打った端末がフォーカスを失うのを待つ上限である（仮）。
const paneFocusWait = 200 * time.Millisecond

// takesKeys は、f が、開くとフォーカスを取る窓（フォーカスのあるポップアップか、フォーカスを移して開いたペイン）かを返す。
func (f *floatState) takesKeys() bool { return f.focused || f.pane && f.paneFocus }

// windowReady は、待ち w の窓が、残したキーを受けられるかを返す。ポップアップは、開いた時から受けられる。
//
// req: FR-531
func (e *Editor) windowReady(w *windowWait) bool {
	f := w.float
	if f == nil || !f.pane {
		return f != nil
	}
	if f.remote == nil {
		return false
	}
	switch w.focus().v.Load() {
	case focusOut:
		return true
	case focusIn:
		return w.focusOver
	default:
		return w.focusOver || !f.focusEvents.Load()
	}
}

// attached は、待ち w の窓がペインで、部品の client がもう繋いだかを返す。フォーカスの通知を待つ短い間だけ真になる。
// 利用者は出たペインを見ているので、<Esc> と <C-c> は、待ちをやめるキーでなく、ペインに向けたキーである。
func (w *windowWait) attached() bool { return w.float != nil && w.float.pane && w.float.remote != nil }

// focus は、待ち w のコマンドを打った端末の、フォーカスの状態を返す。
func (w *windowWait) focus() *termFocus {
	if w.comp != nil {
		return &w.comp.focus
	}
	return &w.c.focus
}

// paneAttached は、client c のペインの部品 f に部品の client が繋いだ後に呼び、f を待っていれば、待ちを終える。
// 元の端末がフォーカスを失った通知を待つなら、上限のタイマーを掛ける。
//
// req: FR-531
func (e *Editor) paneAttached(c *clientView, f *floatState) {
	w := c.windowWait
	if w == nil || w.float != f {
		return
	}
	if !e.windowReady(w) {
		stop, limit := w.stop, e.afterInLoop(paneFocusWait, func() {
			w.focusOver = true
			e.settleWindow(w)
		})
		w.stop = func() { stop(); limit() }
	}
	e.settleWindow(w)
}

// paneClosed は、client c の部品 f が閉じた後に呼ぶ。f が、部品の client が繋ぐ前か、フォーカスの通知を待つ間の、待ちの窓なら、
// 応答が届いていれば、窓が出なかったものとして待ちを終える。届いていなければ、応答か上限で終える。
//
// req: FR-519, FR-531
func (e *Editor) paneClosed(f *floatState, c *clientView) {
	w := c.windowWait
	if w == nil || w.float != f {
		return
	}
	w.float = nil
	if w.answered {
		e.failWindowWait(w, command.ErrFailed)
	}
}

// passToPane は、部品の client が繋いだペイン f に、待ち w に残したキーを受けさせる。打った順に、割り当ての右辺の続き、
// 列に残したキー、部品の client が受けたキーになる。右辺の続きは、paneInput と同じくペインのバッファで処理する。
//
// req: FR-531
func (e *Editor) passToPane(w *windowWait, f *floatState) {
	e.keys.moveTo(w.c, f.remote)
	if !w.any() {
		return
	}
	e.useClient(w.c)
	e.enterPane(f)
	e.resumeInput(w.heldInput)
	e.afterKey()
	e.leavePane()
}

// moveTo は、列の中の client c の入力を、部品の client comp で受けたものにする。comp が受けた入力は、ほかで受けたものの後へ移す。
// フォーカスは、ほかの端末から comp の端末へ移ったので、comp が受けた入力は後から打ったものである。
// ほかの部品の client で受けたマウスの出来事は、その画面の中の位置なので、宛先を変えない。
func (q *keyQueue) moveTo(c *clientView, comp *component) {
	q.mu.Lock()
	defer q.mu.Unlock()
	var before, after []keyInput
	for _, k := range q.items {
		switch {
		case k.c != c:
		case k.comp == comp:
			after = append(after, k)
		default:
			if k.paste != "" || !k.key.IsMouse() {
				k.comp = comp
			}
			before = append(before, k)
		}
	}
	moved := slices.Concat(before, after)
	for i, k := range q.items {
		if k.c == c {
			q.items[i], moved = moved[0], moved[1:]
		}
	}
}
