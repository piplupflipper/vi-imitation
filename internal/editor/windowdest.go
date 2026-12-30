package editor

import (
	"slices"

	"github.com/piplupflipper/vi-imitation/internal/editcmd"
)

// 窓を待つ間（windowwait.go）に受けた入力の行き先。受けた端末で決める（windowWait.dest。#791）。
//
//	受けた端末                        キーと貼り付け      マウス
//	元の client の端末                出た窓に渡す        捨てる
//	コマンドを打った部品の client     出た窓に渡す        部品に渡す。中身が別の窓に差し替わっていれば捨てる
//	ほかの部品の client               受けた部品に渡す    受けた部品に渡す
//
// 窓を出せなければ、出た窓に渡すはずのキーを捨てる。
//
// 利用者のキーで部品が閉じた後に、その部品の client で受けたキーは、元の client の端末で受けたキーと同じに扱う（closinginput.go。#1143）。
// 列の中の受けた端末を書き換えるので、この表は変わらない。
//
// ほかの部品の client で受けた入力も、待つ間は列に残す（keyAllowed）。行き先は決まっているが、待つ間に処理すると、次のことが起きる。
//
//   - 木を閉じるコマンドに続けて打った dd は、閉じた後の元のタブで働く。その前に、別のペインで選んだファイルを元のタブで開くと、
//     dd が、後から開いたファイルの行を消す
//   - 別のペインで窓を開くコマンドを打つと、1 つの client に 2 つの待ちができる
//   - 別のペインで打ちかけたキーの列（<Space>）に、残したキーが続く。キーマップの状態は client ごとに 1 つである
//
// 問い（input/ask と choice/ask）が出ると、その client のキーは、受けた端末に依らず答えになる。このため、ほかの部品の client で受けた
// 入力は、問いを出す前に処理する（passOthers）。

// inputDest は、窓を待つ間に受けた入力の行き先である。
type inputDest int

const (
	// destStay は、受けた部品に渡すことを表す。ほかの client の入力も、待ちに関わりが無いので、これである。
	destStay inputDest = iota
	// destWindow は、出た窓に渡すことを表す。
	destWindow
	// destDrop は、捨てることを表す。
	destDrop
)

// dest は、待ち w の間に受けた入力 in の行き先を返す。中身が差し替わったかを見るので、マウスの行き先は、窓を出した後に決める。
//
// req: FR-518, FR-531
func (w *windowWait) dest(in keyInput) inputDest {
	mouse := in.paste == "" && in.key.IsMouse()
	typed := inputSource{w.c, w.comp}.has(in)
	switch {
	case typed && !mouse:
		return destWindow
	case typed && (in.comp == nil || w.replaced()):
		return destDrop // 位置が、窓が出る前の画面のものである
	case !typed && !mouse && in.c == w.c && w.float != nil && in.comp == w.float.remote:
		return destWindow // 待ちを終える前に、出た窓の中で打った
	}
	return destStay
}

// inputSource は、コマンドを打った画面である。client c の端末と、コマンドを打った部品の client comp（タブで打ったなら nil）からなる。
// 窓を待つ間（windowWait.dest）と、外部のコマンドの実行中（settleTyped）に受けた入力が、その画面に続けて打ったものかを見分ける。
type inputSource struct {
	c    *clientView
	comp *component
}

// has は、入力 in を、コマンドを打った画面で受けたかを返す。ほかの部品の client（別のペイン）で受けたものは含まない。
func (s inputSource) has(in keyInput) bool {
	return in.c == s.c && (in.comp == nil || in.comp == s.comp)
}

// typedComp は、読み込んでいる client で実行しているコマンドを打った、部品の client を返す。タブで打ったなら nil である。
func (e *Editor) typedComp() *component {
	if e.float == nil {
		return nil
	}
	return e.float.remote
}

// replaced は、コマンドを打った部品が閉じて別の窓に替わったか、同じ部品の中身が別のヘルプに差し替わったか（showHelp）を返す。
func (w *windowWait) replaced() bool {
	return w.from.current() != w.from || w.from.helpPage() != w.page
}

// helpPage は、f がヘルプの窓なら、出している画面を返す。ほかでは nil である。
func (f *floatState) helpPage() *helpPage {
	if f == nil || f.help == nil {
		return nil
	}
	return f.help.page
}

// dropMouse は、列から、待ち w の間に受けた、窓が出た後には位置の合わないマウスの出来事を捨てる。窓を出した後に呼ぶ。
func (q *keyQueue) dropMouse(w *windowWait) {
	q.dropDest(func(k keyInput) bool { return w.dest(k) == destDrop })
}

// dropDest は、列と、取っておいているもの（closingInput）から、drop が true を返す入力を捨て、捨てたものがあったかを返す。
func (q *keyQueue) dropDest(drop func(keyInput) bool) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	had := q.discard(func(_ int, k keyInput) bool { return drop(k) })
	for _, cl := range q.closing {
		n := len(cl.kept)
		cl.kept = slices.DeleteFunc(cl.kept, drop) // <C-c> は取っておかない（add）ので、中断の印には関わらない
		had = had || len(cl.kept) < n
	}
	return had
}

// detach は、列の中の、待ち w の窓に渡すキーと貼り付けを、元の client の端末で受けたものにする。
func (q *keyQueue) detach(w *windowWait) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for i, k := range q.items {
		if w.dest(k) == destWindow {
			q.items[i].comp = nil
		}
	}
}

// moveTo は、列の中の、待ち w の窓に渡すキーと貼り付けを、部品の client comp で受けたものにする。comp が受けた入力は、w の client の
// ほかの入力の後へ移す。フォーカスは、ほかの端末から comp の端末へ移ったので、comp が受けた入力は後から打ったものである。
func (q *keyQueue) moveTo(w *windowWait, comp *component) {
	q.mu.Lock()
	defer q.mu.Unlock()
	var before, after []keyInput
	for _, k := range q.items {
		switch {
		case k.c != w.c:
		case k.comp == comp:
			after = append(after, k)
		default:
			if w.dest(k) == destWindow {
				k.comp = comp
			}
			before = append(before, k)
		}
	}
	moved := slices.Concat(before, after)
	for i, k := range q.items {
		if k.c == w.c {
			q.items[i], moved = moved[0], moved[1:]
		}
	}
}

// dropEscape は、待ち w の窓に向けた <Esc> が列にあれば、そこまでの、w に向けた入力を捨てて true を返す。
// ほかの部品の client で打った <Esc> は、その部品に向けたものなので、待ちをやめるキーではない。
func (q *keyQueue) dropEscape(w *windowWait) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	end := slices.IndexFunc(q.items, func(k keyInput) bool { return k.paste == "" && k.key == editcmd.Esc && w.dest(k) == destWindow })
	return q.discard(func(i int, k keyInput) bool { return i <= end && w.dest(k) != destStay })
}

// passOthers は、client c が窓を待つ間に、ほかの部品の client で受けて列に残した入力を、受けた部品で処理する。c に問いを出す前に呼ぶ。
// 処理するキーが別の窓を頼んだら、先の待ちは続けない（先の窓は、期限を過ぎた窓と同じく、届けば出すだけにする）。
//
// req: FR-529
func (e *Editor) passOthers(c *clientView) {
	if c == nil || c.windowWait == nil {
		return
	}
	w := c.windowWait
	c.windowWait = nil // 処理する間は、窓に渡すキーマップの展開の残り（heldInput）に混ぜない
	for !c.detached && c.windowWait == nil && e.keyAllowed(c) {
		in, ok := e.keys.pop(func(k keyInput) bool { return k.c == c && w.dest(k) == destStay })
		if !ok {
			break
		}
		e.handleInput(in)
	}
	if c.windowWait == nil {
		c.windowWait = w
		if c.detached {
			e.cancelWindowWait(w)
		}
		return
	}
	w.stop()
	if w.answered {
		e.forgetWindowWait(w)
	}
}
