package editor

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"sync/atomic"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// 端末多重化ソフトのポップアップとペインの部品の client（基本設計 1.2、1.3、1.4。FR-66、FR-67、FR-115、FR-123）。
//
// # 部品の client
//
// 部品の client は、端末多重化ソフト（tmux、herdr）のポップアップかペインの中で動く、端末を持つ client である。
// 描くのは部品（floatState。popupstate.go）1 つだけで、タブの行を持たない。部品はどれも、それを開いた編集の client（元の client）の
// viewFields に置いたまま（中央のポップアップは float、ペインは panes）で、部品の client は描く場所だけを替える（floatState.remote）。
//
//   - 中央のポップアップ: 元の client の float の中央のポップアップを開いたら、Config.OpenPopup で端末多重化ソフトのポップアップを開き、
//     その中で vi-imitation -popup <部品の ID> を起動させる（requestPopup）。部品の client が繋ぐまでと、開けなかったときは、
//     これまでどおり元の client の画面の中央に描く（FR-67 の「どちらも使えないときは、client が自分のペインの中央に描く」）
//   - ペイン: 拡張機能の pane/open で、Config.OpenPane で元の client のペインを分割し、その中で vi-imitation -pane <部品の ID> を起動させる
//     （paneOpenRequest）。端末多重化ソフトの外と、ペインを開けなかったときは、ペインに代えて中央のポップアップに出す（FR-123）
//
// 部品の client が server に繋ぐと、server が AttachComponent を呼び、部品に部品の client の端末をつなぐ。
// 部品の client を開いた元の client は、部品が元の client の viewFields にあることで決まり、部品の client には知らせない
// （herdr のポップアップの中のプロセスには、自分のペインを知る環境変数が入らない。#177 の「参考」）。
//
// # キーと選んだ結果
//
// 部品の client で受けたキーは、元の client が受けたキーとして列に積み（keyInput.comp）、元の client の操作として処理する（基本設計 1.2）。
// 中央のポップアップは元の client のフォーカスのあるポップアップなので、キーはそのまま元の client のキーとして処理する。
// ペインは元の client のフォーカスの外にあるので、キーを処理する間だけ、ペインの部品を元の client のフォーカスのあるポップアップにする
// （paneInput）。処理し終えたら、元のタブ（とフォーカスのあったポップアップ）へ戻す。
// 一覧と木で選んだ結果の view/select も、元の client の操作の後に拡張機能へ届くので、拡張機能が続けて送る editor/open は元の client のタブに開く。
//
// # 閉じる
//
// 部品を閉じたら（<Esc>、:q、view/close、元の client が終わった）、部品の client に理由の無い終わりの知らせを送る（ClientExiter）。
// 部品の client が終わると、端末多重化ソフトのポップアップとペインも閉じる（tmux の display-popup -E、herdr の plugin.pane.open）。
// 部品の client の接続が先に切れたら（利用者が端末多重化ソフトでペインを閉じた）、部品を閉じ、拡張機能の部品なら view/closed を送る（componentGone）。
// tmux のポップアップでは、server が、部品の client を終わらせる前に、端末多重化ソフトの層で閉じる（internal/server の closeComponentPopup。#1143）。
// ほかでは、部品の client を server の外から閉じる手段（mux.Mux.ClosePopup と ClosePane）を使わない（herdr の popup.close は他のプラグインの
// ポップアップも閉じうる。基本設計 1.3）。
// 閉じかけの部品の client が受けたキーの扱いは、closinginput.go にある。
//
// # id 付き通知の組の取り決め
//
// 部品の ID は floatState.id（ext.ViewID と同じ番号）で、server の中で一意で、使い回さない（基本設計 1.2 の取り決めの id の範囲）。
// 部品の client と server の間には問いと応答の組が無い（Hello の View で部品を指し、閉じるのは終わりの知らせ）。
// 部品の client の接続が閉じたら、その部品を閉じたものとして片付ける（取り決めの「応答しない相手」）。
//
// # 端末多重化ソフトの外
//
// 端末多重化ソフトの外（FR-60）では、Config.OpenPopup と OpenPane を呼ばず（server は端末多重化ソフトの層を持たない）、
// 中央のポップアップは元の client の画面の中央に描き、ペインは中央のポップアップに出す（FR-123。基本設計 1.2）。
// 1 つの拡張機能の複数の pane/open を 1 枚のポップアップにまとめる形（基本設計 1.2）は、まだ作っていない。
// 1 つの client のポップアップは 1 つなので、後の pane/open は前のものを閉じて置き換える（前のものの持ち主へ view/closed を送る）。

// PaneOptions は、Config.OpenPane に渡す、ペインの開き方である（ext.PaneOpenParams の Direction、Size、Cells、Focus）。
type PaneOptions struct {
	// Direction は、分割の向きである（ext.PaneOpenParams.Direction のまま）。ext.PaneDown なら元のペインの下、ext.PaneLeft なら左
	// （#569）、空か ext.PaneRight なら右に開く。
	Direction ext.PaneDirection
	// Size は、新しいペインの大きさの百分率である。0 なら端末多重化ソフトの既定である。Cells があるときは、Cells の上限である。
	Size int
	// Cells は、新しいペインの大きさを、分割の向きの桁数（右と左）か行数（下）で表す（ext.PaneOpenParams.Cells。#642。FR-411）。
	// ext.PaneOpenParams.Cells は部品の窓の大きさなので、下に割るときは、ペインの部品の client のステータス行とコマンドラインの
	// paneChromeRows 行を足したペインの行数にする（paneSize）。0 なら Size で割る。
	Cells int
	// Whole は、割るペインの、分割の向きの桁数（行数）である（そのペインの client の端末の大きさ。#642）。Cells が 0 なら 0 である。
	// 端末多重化ソフトの層が、Size の上限を桁数に直すのと、herdr app で百分率に直すのに使う（mux.SplitOptions.Whole）。
	Whole int
	// Focus は、新しいペインへフォーカスを移すことを表す。
	Focus bool
	// Keep は、Focus が false のときにフォーカスを残すペインの識別子である（#584。FR-393）。
	// ext.PaneOpenParams.Anchor で元の client と別の client のペインを割るときに、元の client のペインを入れる。
	// 空なら、割るペイン（Config.OpenPane の from）に残す（今までどおり）。
	Keep string
}

// DefaultPopupAwaitTimeout は、Config.PopupAwaitTimeout の既定である（仮。#452）。
const DefaultPopupAwaitTimeout = 5 * time.Second

// PopupOptions は、Config.OpenPopup に渡す、端末多重化ソフトのポップアップの開き方である。
type PopupOptions struct {
	// Width は、ポップアップの幅の、端末の幅に対する百分率である。0 なら server の既定（80%）である。
	// プレビュー（FR-149）を出す部品では、設定 preview.windowWidthPercent の値にする（requestPopup）。
	Width int
	// Opened は、Config.RunPopupWaits のときに、RunPopup が窓を開けたら閉じるチャネルである（開けなければ閉じずに戻る）。
	// editor は、閉じられてから、打った client のキーを捨て始める（窓が開く前に、ほかの窓を待つ間からキーを捨てない。
	// PR #453 の再レビューの推奨 2）。nil なら使わない。
	Opened chan struct{}
	// Env は、RunPopup で起動するコマンドの環境変数に足す "名前=値" の列である（Config.PopupEnv。FR-343）。部品の client では使わない。
	Env []string
	// Relay は、Config.RunPopupWaits のときに、打った client が生の入力を扱える（RawInputter）なら editor が渡す関数である（#517。FR-356）。
	// RunPopup は、窓の端末でコマンドを直接動かさず、中継を挟んでよい。中継が繋いだら、中継へ生の入力を送る関数 send（待たない）で呼び、
	// 中継との接続が切れたら nil で呼ぶ。どの goroutine から呼んでもよい。nil なら中継を挟まない。部品の client では使わない。
	Relay func(send func([]byte))
}

// component は、部品を描く部品の client の端末と、その画面を描く描画の部品である。
type component struct {
	// f は、この client が描く部品である。イベントループだけが読む。
	f    *floatState
	term Terminal
	// muxPane は、部品の client のいる端末多重化ソフトのペインの識別子（Hello の Pane）である。知らなければ空である。
	muxPane string
	r       *ui.Renderer
	// size は、部品の client の端末から届いた最新の大きさ（[2]int）である。入力を読む goroutine が置き、イベントループが読む。
	size atomic.Value
	// focus は、部品の client の端末のフォーカスの状態である（focus.go。FR-417）。入力を読む goroutine が置き、イベントループが読む。
	focus termFocus
	// mouseDown は、この部品の client の端末でマウスのボタンを最後に押した位置の部品の種類である（mouse.go）。イベントループだけが使う。
	mouseDown ui.HitArea
	// stopClosing は、この client の入力を元の client のものにしている間（passFrom）の、上限のタイマーを止める関数である。ほかでは nil である。
	stopClosing func() bool
	// told は、部品が閉じた後に受けたキーを捨てたことを、もう知らせたことを表す（dropClosedInput）。
	told bool
}

// exit は、部品の client に理由の無い終わりの知らせを送らせる（ClientExiter）。送り終えるのを待たない。
func (c *component) exit() {
	if x, ok := c.term.(ClientExiter); ok {
		x.Exit("")
	}
}

// ErrUnknownView は、AttachComponent の部品が無い（もう閉じた）か、既に別の部品の client が描いていることを表す。
var ErrUnknownView = errors.New("editor: unknown view for a component client")

// ComponentInfo は、部品の client が server に知らせる情報である（protocol.Hello の View、Kind、Pane）。
type ComponentInfo struct {
	// View は、描く部品の ID である。
	View uint64
	// Pane は、ペインの部品の client（protocol.KindPane）であることを表す。false ならポップアップの部品の client である。
	// ペインの部品にはペインの部品の client だけを、中央のポップアップにはポップアップの部品の client だけを繋ぐ（PR #248 のレビューの推奨 3。
	// ペインを開けずに中央のポップアップへ移した後に、遅れて開いたペインの部品の client が繋がないため）。
	Pane bool
	// MuxPane は、部品の client のいる端末多重化ソフトのペインの識別子（TMUX_PANE、HERDR_PANE_ID）である。知らなければ空である。
	// ペインで選んだ後にフォーカスを戻す前に、利用者がまだそのペインにいるかを確かめるのに使う（focusAfterPane）。
	MuxPane string
	// Shown は、端末多重化ソフトが、部品の client のいるポップアップかペインをもう出していることを表す。利用者はその中で打てるので、
	// 部品を先に閉じていても、受けたキーを元の client のものにするために繋ぐ（attachClosed）。
	Shown bool
}

// AttachComponent は、部品 info.View を描く部品の client の端末 term を繋ぐ（基本設計 1.2。FR-67、FR-115）。
// Run を動かしている間に、他の goroutine から呼ぶ。イベントループが、部品を開いた元の client を探し、以後 term のキーを
// 元の client の操作として処理し、部品を term の画面に描く。
// 部品が無いか、種類が合わないか、既に繋いでいれば ErrUnknownView を、Run が終わっていれば ErrStopped を返す。
// term は、部品が閉じるか（ClientExiter で終わりを知らせる）、term の入力が閉じるか、Run が戻るまで使う。
//
// req: FR-67, FR-115
func (e *Editor) AttachComponent(term Terminal, info ComponentInfo) error {
	done := make(chan error, 1)
	f := func() { done <- e.attachComponent(term, info) }
	select {
	case e.inspect <- f:
	case <-e.finished:
		return ErrStopped
	}
	select {
	case err := <-done:
		return err
	case <-e.finished:
		return ErrStopped
	}
}

// attachComponent は、イベントループで、AttachComponent の部品の client を繋ぐ。
func (e *Editor) attachComponent(term Terminal, info ComponentInfo) error {
	view, pane := info.View, info.Pane
	for _, c := range e.clients {
		if c.detached {
			continue
		}
		v := e.viewOf(c)
		var f *floatState
		if g := v.float; !pane && g != nil && g.center && g.id == view {
			f = g
		} else if i := slices.IndexFunc(v.panes, func(p *floatState) bool { return p.id == view }); pane && i >= 0 {
			f = v.panes[i]
		}
		if f == nil {
			continue
		}
		if f.remote != nil {
			return ErrUnknownView
		}
		comp := &component{f: f, term: term, r: e.newRenderer(), muxPane: info.MuxPane}
		w, h := term.Size()
		comp.r.Width, comp.r.Height = max(w, 0), max(h, 0)
		if f.startUnfocused.Load() {
			comp.focus.set(false) // フォーカスを移さずに開いたペイン（focus.go。FR-417）
		}
		f.remote = comp
		e.log.Info("部品の client を繋いだ", "view", view, "client", c.info.ID, "pane", f.pane)
		go e.forwardInput(c, term, comp)
		e.paneAttached(c, f)
		return nil
	}
	if info.Shown && e.attachClosed(term, info) {
		return nil
	}
	return ErrUnknownView
}

// DetachComponent は、AttachComponent で繋いだ部品の client の端末 term を、部品から外す（#459）。部品は閉じない。
// Run を動かしている間に、他の goroutine から呼ぶ。
// herdr app の中で、前もって起動して待たせた部品の client（画面に出ていない端末の中で動く）を部品に繋いでから窓に出すよう頼み、
// 窓を出せなかったときに、その client を終わらせても部品を閉じない（componentGone で閉じない）ために使う。
// 外した後は、部品は部品の client が繋ぐ前と同じ扱いになる（Config.PopupAwaitRemote の間は画面の中に描かない）。
// term の入力はこの後も読み、閉じるまで捨てる。term を繋いだ部品が無ければ何もしない。Run が終わっていれば ErrStopped を返す。
//
// req: FR-332
func (e *Editor) DetachComponent(term Terminal) error {
	done := make(chan struct{})
	f := func() {
		defer close(done)
		for _, c := range e.clients {
			v := e.viewOf(c)
			fs := slices.Clone(v.panes)
			if v.float != nil {
				fs = append(fs, v.float)
			}
			for _, f := range fs {
				if f.remote != nil && f.remote.term == term {
					f.remote = nil
					e.log.Info("部品の client を部品から外した", "view", f.id)
				}
			}
		}
	}
	select {
	case e.inspect <- f:
	case <-e.finished:
		return ErrStopped
	}
	select {
	case <-done:
		return nil
	case <-e.finished:
		return ErrStopped
	}
}

// componentGone は、部品の client comp の入力が閉じたときに、イベントループで呼ぶ。
// 部品がまだその client で描いていれば（利用者が端末多重化ソフトでペインかポップアップを閉じた）、部品を閉じ、
// 拡張機能の部品なら view/closed を送る（基本設計 1.2）。部品を先に閉じていれば（閉じたので部品の client が終わった）何もしない。
func (e *Editor) componentGone(c *clientView, comp *component) {
	e.releaseFrom(c, comp)
	f := comp.f
	if !c.attached() || f.remote != comp {
		return
	}
	e.withView(c, func(e session) {
		f.remote = nil
		e.closeAnyFloat(f, true)
	})
	e.paneClosed(f, c)
}

// closeAnyFloat は、読み込んでいる client の部品 f を閉じる。f がポップアップなら closeFloat、ペインなら closePane である。
// どちらでもなければ（もう閉じた）何もしない。
func (e *Editor) closeAnyFloat(f *floatState, notify bool) {
	switch {
	case e.float == f:
		e.closeFloat(notify)
	case slices.Contains(e.panes, f):
		e.closePane(f, notify)
	}
}

// closePane は、読み込んでいる client のペインの部品 p を閉じる（closeFloat と同じ後始末をする）。
// フォーカスのある元の client のポップアップは、そのまま残す。
func (e *Editor) closePane(p *floatState, notify bool) {
	saved := e.float
	if p != e.activePane.part {
		e.float = p
	}
	e.closeFloat(notify)
	if saved != p {
		e.float = saved
	}
}

// current は、部品 f が、中で頼んだ窓に替わって閉じたなら、替わりに出た窓（next）を、そうでなければ f を返す。
func (f *floatState) current() *floatState {
	for f.next != nil {
		f = f.next
	}
	return f
}

// focusedFloat は、画面の状態 v の、フォーカスのある部品を返す。キーをタブで受けるなら nil である。
// ペインの部品のキーを処理している間（enterPane から leavePane まで）は、そのペインである。
func (v *viewFields) focusedFloat() *floatState {
	if v.float != nil && v.float.focused {
		return v.float
	}
	return nil
}

// inputFloat は、入力 in を受ける部品を返す。タブで受けるなら nil である。
func (e *Editor) inputFloat(in keyInput) *floatState {
	if in.comp != nil {
		return in.comp.f.current()
	}
	return e.viewOf(in.c).focusedFloat()
}

// componentInput は、部品の client comp で受けたキーか貼り付け in を、元の client（読み込んで操作中にした client）の操作として処理する。
// 利用者のキーで閉じた部品の client の入力は、元の client のものになっているので、ここには来ない（keyQueue.passFrom）。
// ほかの理由で部品がもう閉じたか、別の部品の client に替わっていれば捨てる（dropClosedInput）。ただし、部品の中で頼んだヘルプの一覧の窓に
// 替わって閉じたのなら、打った利用者の操作は続いているので、その窓（floatState.next）に渡す。マウスは、閉じた画面の中の位置なので渡さない。
func (e *Editor) componentInput(in keyInput) {
	f := in.comp.f.current()
	replaced := f != in.comp.f
	switch {
	case replaced && e.float == f && !in.key.IsMouse():
		e.feedInput(in)
		e.afterKey()
	case f.remote != in.comp:
		e.dropClosedInput(in)
		e.afterKey() // 中断の印を下ろす
	case f.pane && slices.Contains(e.panes, f):
		e.paneInput(f, in)
	case e.float == f:
		e.feedInput(in)
		e.afterKey()
	default:
		e.afterKey()
	}
}

// feedInput は、キーか貼り付け in を、カーソルのあるバッファ（フォーカスのあるポップアップのバッファ）へ渡す。
func (e *Editor) feedInput(in keyInput) {
	if in.paste != "" {
		e.handlePaste(in.paste)
		return
	}
	e.handleKey(in.key)
}

// paneInput は、ペインの部品 p の client で受けたキーか貼り付け in を処理する（基本設計 1.2）。
// 処理する間だけ、p を元の client のフォーカスのあるポップアップにし（元の client のポップアップは退避する）、キーをペインのバッファへ渡す。
// このため、ポップアップと同じく、一覧と木の <CR> で選び、popupKeys のキーが効き、:q でペインを閉じる。<Esc> では閉じない（floatKey）。
// 記録している途中のマクロは、元の client のものを使う（clientView.recorder）ので、ペインで打ったキーも、元の client のタブで打ったキーと同じ記録に入る。
// 処理し終えたら、元のタブ（とフォーカスのあったポップアップ）へ戻す（leavePane）。
//
// req: FR-115
func (e *Editor) paneInput(p *floatState, in keyInput) {
	e.enterPane(p)
	e.feedInput(in)
	e.afterKey()
	e.leavePane()
}

// editorActivePane は、ペインの部品の client のキーを処理している間（paneInput）の、ペインの状態である（Editor.activePane）。
// 本体の全体で 1 つだけ持つ。2 つとも enterPane が入れ、leavePane と closeFloat が nil に戻す。
// 読み書きするのはイベントループの goroutine だけである。
type editorActivePane struct {
	// part と saved は、ペインの部品の client のキーを処理している間（paneInput）の、そのペインの部品と、
	// 退避した元の client のポップアップである（component.go）。処理していなければ nil である。
	part, saved *floatState
}

// enterPane は、ペインの部品 p を、元の client のフォーカスのあるポップアップにし、キーを受けるバッファを p のバッファにする
// （元の client のポップアップは退避する）。leavePane で元へ戻す。paneInput と、ペインで止めた再生の続き（keysync.go）が使う。
func (e *Editor) enterPane(p *floatState) {
	// 利用者はペインを見ているので、元の client の画面の診断のポップアップを閉じ、カーソルが止まった契機を知らせない（cursorhold.go）。
	e.leaveFocus()
	e.activePane.saved, e.activePane.part = e.float, p
	p.base = e.cur
	p.focused = false
	e.float = p
	e.focusFloat()
}

// leavePane は、paneInput の途中なら、キーを受けるバッファをペインのバッファから元のタブ（フォーカスのあったポップアップ）へ戻し、
// 退避していた元の client のポップアップを戻す。ペインは閉じない。
func (e *Editor) leavePane() {
	p, saved := e.activePane.part, e.activePane.saved
	if p == nil {
		return
	}
	e.activePane.part, e.activePane.saved = nil, nil
	if e.float != p {
		return
	}
	e.float = saved
	p.focused = false
	base := p.base
	switch {
	case saved != nil && saved.focused:
		base = saved.bs
	case base == nil || !slices.Contains(e.view.tabs, base):
		base = e.firstTab()
	}
	if base != nil {
		e.switchFocus(base)
	}
}

// leavePaneToClose は、ペインの部品のキーの途中（paneInput）なら、leavePane で元の client の画面に戻し、離れたペインを返す。途中でなければ nil を返す。
// 利用者がペインの中から元の client のバッファを閉じる操作（:bdelete。deleteBuffer）が、閉じる前に呼び、閉じた後に returnToPane でペインへ戻る。
// 戻してから閉じるので、編集の client で打った :bdelete と同じ結果になる（#1237）。
//
// 戻さないと、closeFloatsOf は、退避した元の client のポップアップを見つけられず、ペインの部品を、タブの上に開いたポップアップとして閉じる。
// removeTab も、ペインの下のタブを、カーソルのあるタブと見なせない。
func (e *Editor) leavePaneToClose() *floatState {
	p := e.activePane.part
	if p == nil || e.float != p {
		return nil
	}
	e.leavePane()
	return p
}

// returnToPane は、leavePaneToClose で離れたペイン p の、キーの処理に戻る。1 つのキーの処理の残り（マクロの再生の続きなど）を、
// 閉じた後に移ったタブでなく、ペインで受けるためである。
// 最後のタブを閉じて client が終わるときと、p を閉じたときは戻らない。
func (e *Editor) returnToPane(p *floatState) {
	if e.quit || !slices.Contains(e.panes, p) {
		return
	}
	e.enterPane(p)
}

// noteViewClient は、部品 f の持ち主の拡張機能へ利用者の操作の知らせ（view/select、view/key、view/expand、input/change、view/closed）を
// 送る前に、その拡張機能が後から届けるもの（editor/open、message/show など）の届け先を、部品を開いた client（読み込んでいる client）にする
// （extView。基本設計 1.2 の「部品の client で受けたキーと、一覧や木で選んだ結果は、元の client の操作として扱う」。PR #248 のレビューの必須）。
// ペインを開いた後に別の client がその拡張機能を使っても、ペインで選んだファイルはペインを開いた client のタブに開く。
// act は、知らせの種類のうち、続く editor/open でペインから端末多重化ソフトのフォーカスを戻す印（focusAfterPane）に関わる別である。
// ペインの部品の client のキーで項目を選んだとき（viewActSelect）は、続く editor/open で戻す印を立てる。
// ペインの中だけのキー（viewActKey。DAP のペインのステップ実行など）では、editor/open が LeavePane を付けたときだけ戻す印を立てる
// （FR-413。#653）。付けない editor/open では戻さないので、キーを打つたびにフォーカスがペインから出ない（オーケストレータの決定）。
// 開閉（view/expand）、入力の行の中身（input/change）、閉じた知らせ（view/closed）では印を下ろす。
//
// req: FR-413
func (e *Editor) noteViewClient(f *floatState, act viewAct) {
	if f.ext == "" || e.view == nil {
		return
	}
	if act != viewActOther {
		e.noteActed(f)
	}
	e.extClient[f.ext] = e.view
	if f.pane {
		e.notePane(f.ext, f)
	} else {
		e.notePane(f.ext, e.activePane.part)
	}
	if act != viewActOther && f.pane && f == e.activePane.part {
		mp := ""
		if f.remote != nil {
			mp = f.remote.muxPane
		}
		e.extFromPane[f.ext] = paneMark{at: time.Now(), pane: mp, key: act == viewActKey}
	} else {
		delete(e.extFromPane, f.ext)
	}
}

// viewAct は、部品の持ち主の拡張機能へ送る利用者の操作の知らせの、フォーカスを戻す印（noteViewClient）に関わる別である。
type viewAct int

const (
	// viewActOther は、開閉（view/expand）、入力の行の中身（input/change）、閉じた知らせ（view/closed）と、
	// 書き足すテキストと入力の行の組の送信（view/select）である。印を下ろす。
	viewActOther viewAct = iota
	// viewActSelect は、一覧か木の項目を選んだこと（view/select）である。
	viewActSelect
	// viewActKey は、contributes.popupKeys のキー（view/key、view/keySync）である（FR-413）。
	viewActKey
)

// paneMark は、ペインの部品の client のキーで項目を選んだか、popupKeys のキーを打った印である（noteViewClient、focusAfterPane）。
type paneMark struct {
	// at は、選んだキーを処理した時刻である。
	at time.Time
	// pane は、その部品の client のペインの識別子（component.muxPane）である。空なら知らない（フォーカスを移さない）。
	pane string
	// key は、印が popupKeys のキー（view/key、view/keySync）のものであることを表す。続く editor/open が LeavePane を付けたときだけ
	// フォーカスを戻す（FR-413）。false なら項目を選んだ印（view/select）で、LeavePane に依らず戻す。
	key bool
}

// paneFocusWindow は、ペインで選んでから、その応答の editor/open でフォーカスを戻すまでの上限である（仮。focusAfterPane）。
// ファイラが選んだファイルを開くのは、ふつうこれより早い。遅れたときはフォーカスを動かさずにタブだけを替える。
const paneFocusWindow = time.Second

// paneFocusLimit は、フォーカスを戻すまでの上限を返す。テストが替えていなければ paneFocusWindow である。
func (e *Editor) paneFocusLimit() time.Duration {
	if e.paneFocus > 0 {
		return e.paneFocus
	}
	return paneFocusWindow
}

// focusAfterPane は、拡張機能 extID の editor/open を開いた後に呼ぶ。move は、focus が true で、読み込んでいる client のタブに開いたことを表す。
// leave は、editor/open が LeavePane を付けたこと（Peek でないとき）を表す。
// その拡張機能への最後の操作がペインの部品の client のキー（ファイラで選んだなど）で、その後に利用者がどの client でもキーを打っていなければ、
// 端末多重化ソフトのフォーカスをそのペインから、開いたタブの client のペインへ移す（FR-105。PR #248 のレビューの推奨 1）。
// 拡張機能は端末多重化ソフトを触れないためである（FR-115）。
// 最後の操作が popupKeys のキー（view/key、view/keySync）なら、leave のときだけ移す（FR-413。#653）。
// 一覧と木の項目を選んだ後（view/select）は、leave に依らず移す（今までどおり）。
//
// 印（extFromPane）は、ペインで選んだ（キーを打った）後の最初の editor/open 1 回だけに使い、move と leave に依らず下ろす。
// 利用者がキーを打っても下ろす（handleKeys）。
// 遅れて届いた editor/open（DAP の止まった位置など）が、別のペインや別の window へ移った利用者を引き戻さないためである（PR #248 の再レビューの必須）。
// 印の無い editor/open は、leave を付けても端末多重化ソフトのフォーカスを動かさない（その client のタブを替えるだけ）。
// キーを打たずに別の window へ移った利用者を引き戻さないよう、選んでから paneFocusWindow を過ぎて届いた editor/open でも移さない（仮）。
//
// req: FR-115, FR-413
func (e *Editor) focusAfterPane(extID string, move, leave bool) {
	m, ok := e.extFromPane[extID]
	if !ok {
		return
	}
	delete(e.extFromPane, extID)
	if !move || (m.key && !leave) || time.Since(m.at) > e.paneFocusLimit() {
		return
	}
	to := e.view.info.layoutPane() // ポップアップの中の client へはフォーカスを戻さない（FR-354）
	if e.cfg.FocusPane == nil || e.cfg.PaneFocused == nil || to == "" || m.pane == "" {
		return
	}
	if w := e.view.replay; w != nil && w.key && w.ref.Extension == extID {
		// ペインで再生したキーへの応答である。再生の続きも、フォーカスと同じく元のタブへ移す（keyReplayAnswered。#697）。
		w.leftPane = true
	}
	focus, focused, log := e.cfg.FocusPane, e.cfg.PaneFocused, e.log
	go func() {
		defer e.recoverPanic()
		// 利用者がまだ部品のペインにいるときだけ移す。キーを打たずに別のペインや window へ移った利用者を引き戻さない
		// （PR #248 の 3 回目の確認の推奨 1）。確かめられなければ移さない。
		if ok, err := focused(m.pane); err != nil || !ok {
			if err != nil {
				log.Warn("部品のペインがアクティブかを確かめられない", "pane", m.pane, "err", err)
			}
			return
		}
		if err := focus(to, to); err != nil {
			log.Warn("ペインの部品から元の client のペインへフォーカスを移せない", "pane", to, "err", err)
		}
	}()
}

// requestPopup は、読み込んでいる client に開いた中央のポップアップ f を、端末多重化ソフトのポップアップに出すよう頼む（FR-67）。
// 別の goroutine で Config.OpenPopup を呼ぶ。開けなければ、誤りをその client のメッセージの行に出す（ポップアップは画面の中央に描いたまま）。
// プレビューの欄を持つ部品（previewCapable）なら、先にポップアップを出す端末の列数を問い合わせ（Config.PopupScreenWidth）、
// その列数の preview.windowWidthPercent % が境目を超えるなら、その百分率の幅でポップアップを開かせる（FR-149）。
// 出すかの判定（previewShown）も、同じ列数（floatState.screen）から同じ規則で行う。
// ポップアップの百分率は端末の幅に対するものなので、開いた client のペインの幅で判定すると、分割した狭いペインから開いたときに、
// 判定と実際の窓の幅が食い違う（PR #298 のレビューの必須 1）。問い合わせられなければ、元の client の画面の幅で代える。
// ポップアップを今開けない（Config.PopupReady が false。herdr app に mod が無いか古い）なら頼まず、誤りも出さずに画面の中央に描いたままにする（FR-326）。
//
// Config.PopupAwaitRemote（herdr app）なら、部品の client が繋ぐまで画面の中に描かず、開けなかったときと、開けたのに繋がないまま
// Config.PopupAwaitTimeout が過ぎたときだけ画面の中に描く（FR-325）。
//
// Config.PopupLayoutInWindow（herdr app。#473）なら、端末の列数を問い合わせず、プレビューの欄を持つ部品は常に preview.windowWidthPercent の幅で
// 開かせる。出すかは、部品の client が繋いだ後に、その画面（窓）の列数で決める（previewShown）。
//
// req: FR-67, FR-149, FR-325, FR-326, FR-354
func (e *Editor) requestPopup(f *floatState) {
	// ポップアップの中の client（FR-354）は、端末多重化ソフトのポップアップを重ねず、自分の画面の中央に描く。
	pane := e.view.info.layoutPane()
	if e.cfg.OpenPopup == nil || pane == "" || (e.cfg.PopupReady != nil && !e.cfg.PopupReady(pane)) {
		return
	}
	capable := e.previewCapable(f)
	inWindow := capable && e.cfg.PopupLayoutInWindow
	if inWindow {
		capable = false
	}
	if capable {
		f.screenPending = true
	}
	rule, fallback, screenWidth := e.previewRule(), e.renderer.Width, e.cfg.PopupScreenWidth
	open, id, dir, c := e.cfg.OpenPopup, f.id, e.workDir(), e.view
	// herdr app では、部品の client が繋ぐまで画面の中に描かない（Config.PopupAwaitRemote）。
	f.awaitRemote = e.cfg.PopupAwaitRemote
	await, awaitTimeout := f.awaitRemote, cmp.Or(e.cfg.PopupAwaitTimeout, DefaultPopupAwaitTimeout)
	go func() {
		defer e.recoverPanic()
		var opts PopupOptions
		if inWindow {
			opts.Width = rule.WindowWidthPercent
		}
		if capable {
			width := fallback
			if screenWidth != nil {
				if w, werr := screenWidth(pane); werr == nil && w > 0 {
					width = w
				} else {
					e.log.Info("ポップアップを出す端末の幅を得られないので、ペインの幅で代える", "view", id, "err", werr)
				}
			}
			if _, _, ok := rule.Layout(width, false); ok {
				opts.Width = rule.WindowWidthPercent
			}
			e.later(func() { f.screen, f.screenPending = width, false })
		}
		err := open(pane, id, dir, opts)
		if err == nil {
			if await {
				// 開けたと答えたのに部品の client が繋がない（部品の client が起動できないなど）ときに、見えないポップアップを残さない。
				time.Sleep(awaitTimeout)
				e.later(func() {
					if !f.awaitRemote || f.remote != nil || !c.attached() || e.viewOf(c).float != f {
						return
					}
					f.awaitRemote = false
					e.log.Warn("端末多重化ソフトのポップアップの部品の client が繋がない", "view", id)
					e.withView(c, func(e session) {
						e.showPopupNotice(f, errors.New("端末多重化ソフトのポップアップに部品が出ないので、この画面の中に出します"))
					})
				})
			}
			return
		}
		e.log.Warn("端末多重化ソフトのポップアップを開けない", "view", id, "err", err)
		e.later(func() {
			// 編集の client の画面の中に描くので、その画面の幅で判定する。
			f.screen = 0
			f.awaitRemote = false
			if w := c.replay; c.attached() && w != nil && !w.interrupted {
				// マクロの再生の途中で開けなかった（端末多重化ソフトが消えたなど）。再生を続けると、開けないポップアップを開き直し続けるので、
				// <C-c> と同じく再生を止める（PR #249 の 4 回目の確認の必須）。中断の印（intr）は、列の <C-c> を表すので立てない。
				w.interrupted = true
				e.cancelReplay(c, w)
			}
			if c.attached() && e.viewOf(c).float == f && f.remote == nil {
				e.withView(c, func(e session) {
					e.showPopupNotice(f, fmt.Errorf("端末多重化ソフトのポップアップを開けないので、この画面の中に出します: %w", err))
				})
			}
		})
	}()
}

// later は、f をイベントループの goroutine で実行させる。待たない。Run が終わっていれば捨てる。
func (e *Editor) later(f func()) {
	select {
	case e.inspect <- f:
	case <-e.stop:
	}
}

// paneOpenRequest は、拡張機能の pane/open を処理する（FR-115、FR-123、FR-147）。その拡張機能へ最後に問い合わせを始めた client
// （元の client。呼び出し側が読み込む）のペインを分割して部品を開き、部品の ID を応答する。
// 出す場所（ext.PaneOpenParams.Placement）が中央のポップアップか、端末多重化ソフトの外か、元の client のペインを知らなければ、
// ペインに代えて中央のポップアップに出す（FR-123、FR-147）。中央のポップアップは popup/open の PopupCenter と同じものである
// （tmux と herdr の中では端末多重化ソフトのポップアップに出す。openFloat）。
// ペインは別の goroutine で開き（Config.OpenPane）、開けなければ、同じ ID のまま中央のポップアップへ移して、理由をメッセージの行に出す。
// CloseOnSelect は、中央のポップアップに出したときに、項目を選んだら閉じることを表す（closeSelected）。
// 分割したペインに出すときの応答は、ふつう分割を頼む前に返す。Wait（#575）なら、Config.OpenPane が戻ってから
// （開けなければ中央のポップアップへ移してから）イベントループで返す。OpenPane は、herdr の左の入れ替えとフォーカスの移し直しと、
// herdr app の mod の結果を待って戻るので、拡張機能がこの応答の後に送る分割（diff/start など）は、このペインの分割と混ざらない。
// 応答を返すまでに起きたこの部品についての知らせ（部品の client が切れた view/closed、元の client のタブが替わった view/tabChange など）は、
// 溜めて応答の直後に送る（sendViewNotify。PR #576 のレビューの必須 1）。
// Anchor（#584）があれば、元の client のペインに代えて、そのバッファをタブに持つ client のペインを割る（paneAnchor）。
// 元の client は変えない（部品のキーと view/tabChange は元の client のもの）。Focus が false なら、フォーカスを元の client のペインに残させる
// （PaneOptions.Keep）。
// Cells（#642）があれば、割るペインの client の端末の大きさと併せて、新しいペインの桁数（行数）を渡す（paneSize）。
// Focus が false で、端末多重化ソフトが中のペインへフォーカスの通知を送る設定（Config.PaneFocusEvents）なら、
// 部品の client の初めの状態を「フォーカスを失った」にさせる（floatState.startUnfocused。#669）。
// w は、この部品を窓として頼んだ待ち（askedWindow）である。無ければ nil。フォーカスを移して分割するペインでは、部品の client が繋いだ時か、
// 中央のポップアップへ移した時に、待ちを終える（windowpane.go）。
//
// req: FR-115, FR-123, FR-147, FR-354, FR-392, FR-393, FR-411, FR-417
func (e *Editor) paneOpenRequest(ev *exthost.PaneOpenRequest, w *windowWait) {
	p := ev.Params
	if e.cur == nil {
		_ = ev.ReplyError(errors.New("no client to show the pane"))
		return
	}
	if err := checkComponentKeys(p.Component); err != nil {
		_ = ev.ReplyError(invalidParams("%v", err))
		return
	}
	// ポップアップの中の client（FR-354）は、裏の下のペインを分けず、端末多重化ソフトの外と同じく自分の画面の中央に出す（FR-123）。
	pane, keep, split, err := e.paneAnchor(p.Anchor)
	if err != nil {
		_ = ev.ReplyError(err)
		return
	}
	if e.refuseWindow(w, func(id ext.ViewID) error { return ev.Reply(ext.PaneOpenResult{View: id, Placement: ext.PaneCenter}) }) {
		return
	}
	f := e.newComponentFloat(p.Component, ev.Extension)
	f.closeOnSelect = p.CloseOnSelect
	if p.Placement == ext.PaneCenter || e.cfg.OpenPane == nil || pane == "" {
		f.center, f.focused = true, true
		e.openFloat(f)
		e.startConsoleInsert(f)
		_ = ev.Reply(ext.PaneOpenResult{View: ext.ViewID(f.id), Placement: ext.PaneCenter})
		e.windowOpened(w, f)
		return
	}
	e.floatSeq++
	f.id = e.floatSeq
	f.pane, f.paneFocus = true, p.Focus
	f.base = e.cur
	f.shownTab = e.tab()
	f.shownPath = f.shownTab.path
	e.bindViewports(f)
	e.panes = append(e.panes, f)
	e.windowOpened(w, f)
	e.startConsoleInsert(f)
	// Wait（#575）なら、分割が戻って（失敗なら中央のポップアップへ移して）から、イベントループで応答する。
	// 応答の Placement は、応答の時点で出している場所である（中央のポップアップへ移したら PaneCenter）。
	// 応答までのこの部品についての知らせは溜め（floatState.replyPending）、応答の直後に送る。
	reply := func() {
		placement := ext.PaneSplit
		if !f.pane {
			placement = ext.PaneCenter
		}
		_ = ev.Reply(ext.PaneOpenResult{View: ext.ViewID(f.id), Placement: placement})
		e.flushViewNotify(f)
	}
	if p.Wait {
		f.replyPending = true
	} else {
		reply()
		reply = func() {}
	}

	open, dir, c, focusEvents := e.cfg.OpenPane, e.workDir(), e.view, e.cfg.PaneFocusEvents
	opts := PaneOptions{Direction: p.Direction, Size: p.Size, Focus: p.Focus, Keep: keep}
	opts.Cells, opts.Whole = e.paneSize(p, split)
	if p.Focus {
		// フォーカスは新しいペインへ移るので、元の client の画面の診断のポップアップを閉じ、カーソルが止まった契機を知らせない
		// （cursorhold.go の leaveFocus。PR #333 の再レビューの推奨 1）。開けなかったら、中央のポップアップが元の client のフォーカスを取る。
		e.leaveFocus()
	}
	// 待っている窓で、打った端末がまだフォーカスの通知を受けていなければ、通知が届くかを、分割の前に端末多重化ソフトの設定で確かめる
	// （windowpane.go）。1 回でも通知を受けていれば確かめない。
	unknown := w != nil && w.float == f && w.c.windowWait == w && w.focus().v.Load() == focusUnknown
	go func() {
		defer e.recoverPanic()
		// フォーカスを移さずに開くペインは、端末多重化ソフトが通知を送る設定なら、部品の client の初めの状態を「失った」にする
		// （focus.go。FR-417）。設定は、部品の client を起動する前に、ここで 1 回だけ読む。
		if !opts.Focus && focusEvents != nil && focusEvents() {
			f.startUnfocused.Store(true)
		}
		if unknown && focusEvents != nil && focusEvents() {
			f.focusEvents.Store(true)
		}
		err := open(pane, f.id, dir, opts)
		if err == nil {
			if p.Wait {
				e.later(reply)
			}
			return
		}
		e.log.Warn("pane/open のペインを開けない", "view", f.id, "err", err)
		e.later(func() {
			defer reply()
			if !c.attached() || !slices.Contains(e.viewOf(c).panes, f) || f.remote != nil {
				return
			}
			e.withView(c, func(e session) {
				e.panes = slices.DeleteFunc(e.panes, func(o *floatState) bool { return o == f })
				f.pane = false
				// 中央のポップアップは利用者が打つ所なので、フォーカスなしで始める印を下ろす（#669。PR #675 の再レビューの必須 1）。
				f.startUnfocused.Store(false)
				f.center, f.focused = true, true
				e.openFloat(f)
				e.showError(fmt.Errorf("ペインを開けないので、中央のポップアップに出します: %w", err))
			})
			e.settleWindow(w)
		})
	}()
}

// paneAnchor は、pane/open で割るペインを返す（ext.PaneOpenParams.Anchor。#584）。
// anchor が 0 なら、読み込んでいる client（元の client）のペインを返す。anchor があれば、そのバッファをタブに持つ編集の client のペインを返し、
// その client が元の client と別なら、フォーカスを残す元の client のペインを keep に返す（PaneOptions.Keep）。
// split は、返したペインの client である（paneSize が、割るペインの大きさを読む）。
// どちらも layoutPane で、ポップアップの中の client と端末多重化ソフトの外では空である（呼び出し側は中央のポップアップに出す）。
// anchor のバッファが無いか、どの client のタブでもなければ、CodeInvalidParams の誤りを返す（元の client のペインを割ると、
// 拡張機能の意図した並びにならないため）。
//
// req: FR-393
func (e *Editor) paneAnchor(anchor ext.BufferID) (pane, keep string, split *clientView, err error) {
	pane = e.view.info.layoutPane()
	if anchor == 0 {
		return pane, "", e.view, nil
	}
	bs := e.findBuffer(anchor)
	if bs == nil || bs.view.owner == nil || !bs.view.owner.attached() {
		return "", "", nil, invalidParams("anchor buffer %d is not a tab of any client", anchor)
	}
	if bs.view.owner == e.view {
		return pane, "", e.view, nil
	}
	return bs.view.owner.info.layoutPane(), pane, bs.view.owner, nil
}

// paneChromeRows は、ペインの部品の client の画面のうち、部品の窓の下に描く行（ステータス行とコマンドライン）の数である
// （paneComponentFrame はタブの行と出力の行を描かないので、ui.Renderer の表示領域はこの行数を除いた行である）。
const paneChromeRows = 2

// paneSize は、pane/open の Cells（#642）を、端末多重化ソフトの層に渡す新しいペインの大きさ（PaneOptions.Cells）と、
// 割るペイン（split の client の端末）の分割の向きの大きさ（PaneOptions.Whole）にする。
// Cells は部品の窓の大きさなので、下に割るときは paneChromeRows を足す。右と左は、窓がペインの幅の全体なのでそのままである。
// Cells が 0 か、割るペインの大きさを知らない（端末の大きさが 0）なら、どちらも 0 を返し、今までどおり Size で割る。
// 上限（Size の百分率と、元のペインを残す大きさ）は、端末多重化ソフトの層が Whole から決める（mux の splitCells）。
//
// req: FR-411
func (e *Editor) paneSize(p ext.PaneOpenParams, split *clientView) (cells, whole int) {
	if p.Cells <= 0 || split == nil {
		return 0, 0
	}
	r := e.viewOf(split).renderer
	if r == nil {
		return 0, 0
	}
	cells, whole = p.Cells, r.Width
	if p.Direction == ext.PaneDown {
		cells, whole = p.Cells+paneChromeRows, r.Height
	}
	if whole <= 0 {
		return 0, 0
	}
	return cells, whole
}

// notifyPaneTabs は、読み込んでいる client のカーソルのあるタブ（tab）が、分割したペインの部品ごとに最後に知らせたタブから替わっていれば、
// その部品の持ち主の拡張機能へ view/tabChange で知らせる（ext.ViewTabChangeParams。FR-105 のファイラの追従）。描く前に呼ぶ。
// 描くのは溜まったキーを処理し終えてから（renderIdle）なので、キーの列の途中のタブの行き来は知らせない。
// ペインを開いた時点のタブは知らせない（shownTab をそのタブにして開く）。
// noteViewClient は呼ばない。利用者の操作の知らせではなく、ペインで選んだ後のフォーカスを戻す印（extFromPane）を下ろさないためである。
//
// req: FR-105
func (e *Editor) notifyPaneTabs() {
	t := e.tab()
	if t == nil {
		return
	}
	for _, p := range e.panes {
		// 同じバッファでもパスが替われば知らせる（名前の無いバッファで :e を打つと、そのバッファにファイルを読む）。
		if p.ext == "" || (p.shownTab == t && p.shownPath == t.path) {
			continue
		}
		p.shownTab, p.shownPath = t, t.path
		params := ext.ViewTabChangeParams{View: ext.ViewID(p.id), Buffer: t.id, Path: t.path}
		e.sendViewNotify(p, ext.MethodViewTabChange, params)
	}
}

// applyComponentSizes は、読み込んでいる client の部品の client の端末から届いた最新の大きさを、その画面の描画の部品に反映する。
func (e *Editor) applyComponentSizes() {
	each := func(f *floatState) {
		if c := f.remote; c != nil {
			if v, ok := c.size.Load().([2]int); ok {
				c.r.Width, c.r.Height = max(v[0], 0), max(v[1], 0)
			}
		}
	}
	if f := e.float; f != nil {
		each(f)
	}
	for _, p := range e.panes {
		each(p)
	}
}

// renderComponents は、読み込んでいる client の部品のうち、部品の client が描くものを、その client の画面に描く。
func (e *Editor) renderComponents() {
	if f := e.float; f != nil && f.remote != nil && e.cur != nil {
		e.drawComponent(f.remote, e.popupComponentFrame(f))
	}
	for _, p := range e.panes {
		if p.remote != nil {
			e.drawComponent(p.remote, e.paneComponentFrame(p))
		}
	}
}

// drawComponent は、部品の client c の画面に fr を描く。
//
// req: FR-417
func (e *Editor) drawComponent(c *component, fr *ui.Frame) {
	if c.r.Width <= 0 || c.r.Height <= 0 {
		return
	}
	start := time.Time{}
	if c.f != nil && c.f.stats != nil {
		start = e.now()
	}
	// フォーカスの有無は、この部品の client の端末の状態で決める（元の編集の client の状態を引き継がない。focus.go。FR-417）。
	fr.Unfocused = c.focus.lost()
	scr := c.r.Render(fr)
	scr.Mouse = e.mouseEnabled() // 部品の client の端末にも、編集の client と同じくマウスの報告を求める（FR-180、FR-185）
	if err := e.drawListFrame(c.term, scr, c.f, start); err != nil {
		e.log.Error("部品の client の描画に失敗", "err", err)
	}
}

// popupComponentFrame は、中央のポップアップ f を描くポップアップの部品の client の画面を作る。
// 元の client の画面（frame）から、バッファの表示領域とタブの行を除き、部品を表示領域の全体に広げたもの（ui.Float.Fill）である。
// ステータス行、コマンドライン、メッセージ、問いは、元の client の画面と同じものを出す（元の client のペインは端末多重化ソフトの
// ポップアップの下に隠れるため）。
func (e *Editor) popupComponentFrame(f *floatState) *ui.Frame {
	fr := e.frame()
	fr.Text, fr.Decorations, fr.Diagnostics, fr.Signs, fr.Gutter = nil, nil, nil, nil, nil
	fr.Tabs, fr.Diff = nil, nil
	fr.Selection = ui.Selection{}
	fr.Cursor = buffer.Position{}
	if fr.List == nil && fr.Choice == nil {
		fl := e.floatFrame(f)
		fl.Fill = true
		fr.Float = fl
	}
	return fr
}

// paneComponentFrame は、ペインの部品 p を描くペインの部品の client の画面を作る。
// 部品を表示領域の全体に広げ、ステータス行とコマンドラインには、ペインのバッファの名前、モード、打ちかけのコマンドラインを出す。
// メッセージは元の client の画面に出す（ペインの横に見えている）。
// ただし、このペインのキーから頼んだ拡張機能の問い（choice/ask、input/ask）は、元の client の画面と一緒に、このペインの画面にも出す
// （questionPane。端末多重化ソフトでペインを拡大していても問いが見えるようにする。PR #411 のレビューの裁定要 1）。
//
// プレビューにフォーカスを移している（previewState.focus）なら、ステータス行とコマンドラインは、キーを受けるプレビューのバッファのもの
// にする（FR-149、FR-71。中央のポップアップで、ui がステータス行をプレビューのバッファのものにするのと同じ。PR #298 のレビューの必須 2）。
//
// req: FR-149
func (e *Editor) paneComponentFrame(p *floatState) *ui.Frame {
	bs := p.bs
	if pv := p.preview.bs; p.preview.focus && pv != nil && slices.Contains(e.bufs, pv.bufferState) {
		bs = pv
	}
	if p.con != nil && p.con.outFocus && slices.Contains(e.bufs, p.con.out.bufferState) {
		// 書き足すテキストと入力の行の組で、フォーカスを出力へ移している（FR-274）。
		bs = p.con.out
	}
	st := bs.state
	focused := p.focused
	p.focused = true // モードと選択範囲を窓に描く
	fl := e.floatFrame(p)
	p.focused = focused
	fl.Fill = true
	input := stateInput(st) // 囲みの関数名と文字列の入力欄（FR-488）
	var choice *ui.Choice
	if e.showsQuestion() && e.questionPane() == p {
		// このペインのキーから頼んだ拡張機能の問いは、このペインの画面にも出す（inputask.go の questionPane。PR #411 の裁定要 1）。
		if e.extAsk.choices[0].input != nil {
			input = e.uiInput()
		} else {
			choice = e.uiChoice()
		}
	}
	var recording rune
	if bs == e.cur {
		// 記録は client に 1 つなので、ペインのキーを処理している間だけ出す。ほかの間は、元の client の画面に出る。
		recording = st.Recording()
	}
	return &ui.Frame{
		Input:            input,
		Choice:           choice,
		Name:             bufferTitle(bs.bufferState),
		Modified:         bs.buf.Modified(),
		ReadOnly:         bs.buf.ReadOnly(),
		FileType:         bs.fileType(),
		Mode:             uiMode(st.Mode()),
		CommandLine:      st.CommandLine(),
		CommandLineType:  st.CommandLineType(),
		Completion:       e.here().wildMenuFrame(bs.bufferState),
		CommandLinePopup: e.cmdlinePopup(),
		Recording:        recording,
		OperatorPending:  st.Mode() == command.ModeNormal && st.Pending(),
		Float:            fl,
	}
}
