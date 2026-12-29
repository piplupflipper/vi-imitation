package editor

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
)

// 拡張機能が開く窓を待つ処理（#791。FR-518、FR-519。基本設計 5.4 の「窓を開くコマンド」）。
// 使うのは、宣言ファイルの opens に window を書いたコマンド（windowAction）と、ヘルプの語の一覧を開く :help（helpwait.go。FR-461）である。
//
// 窓を開くコマンドの直後には、窓に向けたキーを続けて打つ。窓は別のプロセスの拡張機能が開くので、出るまでに届いたキーを元のバッファに
// 渡すと、dd が元のファイルの行を消す。このため、頼んでから窓が出るまで、その client のキーを列に残す（keyAllowed）。
// 窓が出たら、残したキーは窓が受ける。
//
//   - 拡張機能には再生中（sync）として頼み、窓を開いてから応答させる。窓が出ないまま応答が届いたら、窓は開かないと分かる
//   - 窓が出ない（応答だけが届いた、拡張機能の誤り、異常終了）と決まれば、残したキーと、続けて打つキーを捨てる（dropForWindow）。
//     期限（windowWaitTimeout）を過ぎたときは、残したキーだけを捨てる
//   - 端末多重化ソフトのポップアップの中で打ったコマンドでは、打った client と、出た窓の client が違う。残したキーの宛先を、
//     出た窓へ引き継ぐ（passKeys）。部品の client の経路だけを使うので、どの端末多重化ソフトでも同じである
//   - <C-c> と <Esc> は、列の中から見つけて、待ちをやめる。やめた後に届いた窓は、開いてすぐ閉じたことにして、画面に出さない
//     （refuseWindow）
//   - 待つ間に、その client に拡張機能の問いが出たら、それまでに打ったキーは窓に向けたものなので、問いの答えにせずに捨てる
//     （dropKeysForQuestion）。問いが出ている間のキーは問いが受け、答えた後のキーはまた残す
//   - 待つ間に別の client が同じ拡張機能を呼んでも、窓は待っている client に出す（windowClient）
//
// # 届いた窓と待ちの対応
//
// popup/open と pane/open は、どのコマンドの結果かを持たない。応答の届いていない待ち（Editor.windowWaits）のうち、先に頼んだものの窓と
// みなす（windowFor）。拡張機能が並行に処理して順が替わることもあるので、違う窓を頼んだ待ちが同じ拡張機能に重なっていたら、窓は出すが、
// 残したキーは渡さずに捨てる（windowWait.unsure）。違う窓に渡すより、打ち直してもらうほうが害が小さいためである。
// 頼んだ窓が出ていないとみなしている待ちに、成功の応答が届いたら、実際には窓は開いている。同じ client に開いている窓があればそれを
// 待ちの窓とし（adoptWindow）、別の待ちに渡していたら、残りの窓を渡し直す（swapWindowWait）。
// :help の一覧は、順でなく部品の中身で見分け（windowWait.matches）、見つからなければ adoptWindow で決める。
//
// # イベントループ
//
// イベントループの中で結果を待たない。窓を開くには、拡張機能が editor/list や popup/open を頼むので、待ちの間もそれを処理するためである。
// マクロの再生の中のコマンドは、この待ちでなく再生の待ち（replaywait.go）を通る。

const (
	// windowWaitTimeout は、窓が出るのを待つ上限である（仮）。拡張機能の起動を含む。設定の起動の期限のほうが長ければ、そちらにする。
	windowWaitTimeout = 2 * time.Second
	// windowWaitForget は、待つのをやめた窓の応答を待つ上限である。応答が届くまで、遅れて届いた窓を見分けるために覚えておく。
	windowWaitForget = time.Minute
	// windowWaitNotice は、窓が出ないときに、待っていることを知らせるまでの間である。打ったキーが効かないように見えるためである。
	windowWaitNotice = 300 * time.Millisecond
)

// windowDiscards は、窓が出なかった理由の後に添える、続けて打つキーを捨てていることの知らせである。
const windowDiscards = "（続けて打ったキーは、<Esc> か <CR> まで捨てます）"

// windowWait は、拡張機能が開く窓の待ちである。待っている間は clientView.windowWait に置く。
// ext から fallback までは、頼む側が startWindowWait の前に入れる。
type windowWait struct {
	heldInput
	c *clientView
	// ext は、窓を頼んだ拡張機能、request は、頼んだコマンド、引数、バッファを見分ける文字列である（sameWindow）。
	ext, request string
	// notice は、待っていることの知らせである。
	notice string
	// matches は、開く部品 c が、この待ちの頼んだ窓かを返す。nil なら見分けられない。
	matches func(c *ext.ViewComponent) bool
	// opened は、ext が開いた窓 f に、この待ちが持つものを引き継ぐ。nil なら無い。
	opened func(f *floatState)
	// fallback は、窓を出せない理由 err を受けて、代わりの窓を出すか、利用者に知らせる誤りを返す。理由を拡張機能が知らせているなら
	// command.ErrFailed を返す。
	fallback func(err error) error
	// substitute は、窓を出せないときに代わりの窓を出す待ち（:help）であることを表す。代わりの窓を後から押しのけないように、
	// 応答が届いても期限まで窓を待ち、窓が出ても応答を待ってから終え、期限の後に届いた窓は断る。
	substitute bool
	// from は、コマンドを打ったポップアップかペインの部品である。タブの中で打ったなら nil である（passKeys）。
	from *floatState
	// float は、待つ間に ext が最後に開いた窓である。answered は、応答が届いたことを表す。
	float    *floatState
	answered bool
	// other は、待つ間に ext がこの client に最後に開いた窓のうち、この待ちのものとみなさなかったものである（adoptWindow）。無ければ nil。
	// otherOf は、それを頼んだとみなした、期限を過ぎた待ちである。無ければ nil。
	other   *floatState
	otherOf *windowWait
	// served は、この待ちの窓とみなしたものが届いたこと、refuse は、届いても断ること（やめた待ち）を表す。
	served, refuse bool
	// unsure は、届いた窓が、重なった別の待ちのものかもしれないことを表す。
	unsure bool
	// swapped は、この待ちへの応答を受ける別の待ちである。窓の届く順が替わったので取り替えた（swapWindowWait）。ふつうは nil である。
	swapped *windowWait
	// closed は、待つ間に ext が、この client の自分の窓を閉じたことを表す（ファイラの、もう一度打つと閉じるコマンド）。
	closed bool
	// stop は、掛けたタイマーを止める。
	stop func()
}

// sameWindow は、待ち w と o が、同じ中身の窓を頼んだものかを返す。同じなら、届いた窓がどちらのものでも、残したキーを渡してよい。
// client が違えば、作業ディレクトリもタブも違い、<Space>ff や <Space>fb の一覧が変わるので、同じコマンドでも違う窓とする。
// バッファは 1 つの client のタブにしか置けないので、request がバッファの番号を含めば、client の違いも見分けられる。
func (w *windowWait) sameWindow(o *windowWait) bool { return w.request == o.request }

// windowWaitTag は、窓を頼んだ問い合わせの exthost.SendOptions.Tag である。
type windowWaitTag struct{ w *windowWait }

// windowCommands は、宣言ファイルの opens で、窓を開くと宣言したコマンドの集合を作る。
func windowCommands(specs []exthost.Spec) map[editcmd.Ref]bool {
	out := map[editcmd.Ref]bool{}
	for _, s := range specs {
		for _, c := range s.Manifest.Contributes.Commands {
			if c.Opens == ext.OpensWindow {
				out[editcmd.Ref{Extension: s.Manifest.ID, ID: c.ID}] = true
			}
		}
	}
	return out
}

// windowAction は、窓を開くと宣言したコマンド ref を頼み、窓が出るのを待ち始める。宣言していなければ、done を偽にして返す。
// 再生中は、ほかのコマンドと同じ再生の待ち（replaywait.go）を使うので、呼び出し側が呼ばない。
//
// req: FR-518
func (x *extQuery) windowAction(ref editcmd.Ref, b *buffer.Buffer, q command.ActionQuery) (done bool, err error) {
	e := x.e
	if !e.windowCommands[ref] {
		return false, nil
	}
	e.syncChanges(x.bs, x.bs.state.PendingChanges())
	args := commandArgs(q)
	n := count(q.Count, q.CountGiven)
	bs := x.bs
	fail := func(err error) error {
		switch {
		case errors.Is(err, exthost.ErrTimeout):
			return fmt.Errorf("拡張機能 %s の %s の窓が、%s 待っても出ませんでした", ref.Extension, ref.ID, e.windowTimeout())
		case e.host.Withheld(bs.id):
			// 拡張機能の返す理由より、バッファを送っていないことを知らせる（invokeResult と同じ）。
			return e.errWithheld(bs.id, ref)
		case errors.Is(err, command.ErrFailed):
			return err
		}
		return errExtension(ref, err)
	}
	err = e.startWindowWait(&windowWait{
		ext: ref.Extension, request: fmt.Sprintf("%s %d %d %s", ref.ID, bs.id, n, args),
		notice:   fmt.Sprintf("%s の窓を待っています（<Esc> でやめる）", ref.ID),
		fallback: fail,
	}, ext.MethodCommandExecute, ext.CommandExecuteParams{
		Buffer: bs.id, Version: ext.Version(b.Version()), ID: ref.ID, Cursor: toExtPos(q.Cursor), Count: n, Args: args,
		Sync: true, Withheld: e.host.Withheld(bs.id),
	})
	if err != nil {
		// 拡張機能が動いていない。理由はここで知らせるので、呼び出し側には、知らせない失敗として返す。
		e.dropForWindow(e.view, ref.Extension, heldInput{}, fail(err), true)
		return true, command.ErrFailed
	}
	return true, nil
}

// windowTimeout は、窓が出るのを待つ上限である。
func (e *Editor) windowTimeout() time.Duration { return max(windowWaitTimeout, e.startSyncTimeout()) }

// startWindowWait は、拡張機能 w.ext に method と params で窓を頼み、読み込んでいる client で窓が出るのを待ち始める。
// 頼めなければ誤りを返す。バッファの変更は、呼び出し側が params を作る前に送っておく（syncChanges）。
func (e *Editor) startWindowWait(w *windowWait, method string, params any) error {
	c := e.view
	// この拡張機能が後から頼む一覧と窓は、この client のものとして扱う（extView。query と同じ）。
	e.extClient[w.ext] = c
	delete(e.extFromPane, w.ext)
	e.notePane(w.ext, e.paneActive)
	w.c, w.from = c, e.float
	if _, err := e.host.Send(w.ext, method, params, exthost.SendOptions{Tag: windowWaitTag{w}, Timeout: windowWaitForget}); err != nil {
		return err
	}
	c.windowWait = w
	e.windowWaits = append(e.windowWaits, w)
	stop := e.stop
	after := func(d time.Duration, f func()) func() bool {
		return e.afterFunc(d, func() {
			select {
			case e.inspect <- f:
			case <-stop:
			}
		})
	}
	stopNotice := after(windowWaitNotice, func() { e.noteWindowWait(w, true) })
	stopLimit := after(e.windowTimeout(), func() { e.failWindowWait(w, exthost.ErrTimeout) })
	w.stop = func() { stopNotice(); stopLimit() }
	return nil
}

// noteWindowWait は、待ち w の間、待っていることをメッセージの行に出す（on が true）か、出していれば消す。
func (e *Editor) noteWindowWait(w *windowWait, on bool) {
	if !w.c.attached() || on && w.c.windowWait != w {
		return
	}
	e.withView(w.c, func() {
		switch {
		case on:
			e.message = infoMessage(w.notice)
		case e.message.Text == w.notice:
			e.message = noMessage
		}
	})
}

// forgetWindowWait は、待ち w を、届いた窓を見分けるための列から外す。
func (e *Editor) forgetWindowWait(w *windowWait) {
	e.windowWaits = slices.DeleteFunc(e.windowWaits, func(o *windowWait) bool { return o == w })
}

// windowAnswered は、窓を頼んだ問い合わせの結果 r を受ける。拡張機能は窓を開いてから応答するので、窓が出ていなければ、
// 開かずに終わったものとして待ちを終える。ただし、先に届いた w の窓を別の待ちに渡していたら、取り替えて待ち続ける（swapWindowWait）。
//
// req: FR-519
func (e *Editor) windowAnswered(w *windowWait, r *exthost.QueryResult) {
	for w.swapped != nil {
		w = w.swapped
	}
	w.answered = true
	if w.c.windowWait != w {
		e.forgetWindowWait(w)
		return
	}
	var res ext.CommandExecuteResult
	err := r.Decode(&res)
	if err == nil && res.OK {
		e.adoptWindow(w)
	}
	switch {
	case err != nil:
	case !res.OK:
		err = command.ErrFailed
	case !w.substitute && w.float == nil && (res.Transaction != nil || res.Open != nil):
		err = errors.New("窓を開くと宣言したコマンドの応答の transaction と open は使えません")
	case !w.substitute && w.float == nil && !w.closed:
		if e.swapWindowWait(w) {
			return
		}
		err = command.ErrFailed
	}
	if err != nil {
		e.failWindowWait(w, err)
		return
	}
	if w.float != nil || !w.substitute {
		e.endWindowWait(w)
	}
}

// swapWindowWait は、窓が出ないまま応答の届いた待ち w について、同じ拡張機能への別の待ち o が、窓を受けたのに応答がまだなら、
// o に渡した窓が w のものだったとみなす。拡張機能がコマンドを並行に処理し、後から頼んだ w の窓を先に開いた場合である。
// 残っている o の窓と応答を w のものにして、w を待たせ続け、true を返す。そのような待ちが無ければ false を返す。
func (e *Editor) swapWindowWait(w *windowWait) bool {
	i := slices.IndexFunc(e.windowWaits, func(o *windowWait) bool {
		return o != w && o.ext == w.ext && o.served && !o.answered && !o.substitute
	})
	if i < 0 {
		return false
	}
	o := e.windowWaits[i]
	w.answered, o.answered = false, true
	o.swapped = w
	if !w.sameWindow(o) {
		w.unsure = true // 出る窓は、w が頼んだものではない
	}
	e.forgetWindowWait(o)
	return true
}

// opensFocused は、popup/open の params p の窓が、開いたときにフォーカスを取るかを返す。
func opensFocused(p *ext.PopupOpenParams) bool { return opensCentered(p) || p.Focus }

// opensCentered は、popup/open の params p の窓を、画面の中央に出すかを返す。
// ファインダーと書き足すテキストと入力の行の組は、置き場所の指定に依らず中央に出し、フォーカスを入れる（基本設計 6.9、1.4）。
// 組を中央にするのは、カーソルの近くの窓は低く（FR-514）、出力と入力の行を読みにくいためである。
func opensCentered(p *ext.PopupOpenParams) bool {
	return p.Placement == ext.PopupCenter || p.Component.Kind == ext.ViewFinder || p.Component.Kind == ext.ViewConsole
}

// windowFor は、拡張機能 extID が開こうとしている、フォーカスを取る部品 c を頼んだ待ちを返す。無ければ nil である。
// 部品で見分けられる待ち（matches）を先に、残りは先に頼んだものから選ぶ。
func (e *Editor) windowFor(extID string, c *ext.ViewComponent) *windowWait {
	var first *windowWait
	for _, w := range e.windowWaits {
		switch {
		case w.ext != extID || w.served:
		case w.matches != nil:
			if w.matches(c) {
				return w
			}
		case first == nil:
			first = w
		}
	}
	return first
}

// windowClient は、拡張機能 extID の窓を出す client を返す。w は、その窓を頼んだ待ち（windowFor）である。
//
// ふつうは、その拡張機能へ最後に問い合わせを始めた client である（extView）。w があれば、頼んだ client にする。待つ間に別の client が
// 同じ拡張機能を呼ぶと、extView は後から呼んだ client を返し、待っている client に窓が出なくなるためである。
//
// req: FR-461, FR-518
func (e *Editor) windowClient(extID string, w *windowWait) *clientView {
	if w != nil && w.c.attached() {
		return w.c
	}
	return e.extView(extID)
}

// windowOpened は、読み込んでいる client に開いた、フォーカスのある窓 f が、待ち w の窓であることを覚える。w が nil なら、
// どの待ちの窓でもない。待ちを終えるのは settleWindow である。
func (e *Editor) windowOpened(w *windowWait, f *floatState) {
	if d := e.view.withdrawn; d != nil && d.window == f.ext {
		e.view.withdrawn = nil // 応答より後に開いた窓でも、出た後のキーは窓が受ける
	}
	if w == nil || w.c.windowWait != w {
		if w != nil {
			w.served = true // 期限を過ぎた後に届いた窓は、出すだけにする
		}
		if o := e.view.windowWait; o != nil && o.ext == f.ext && (f.kind == floatFinder || !o.substitute) {
			o.other, o.otherOf = f, w
		}
		return
	}
	w.served = true
	w.unsure = w.unsure || w.matches == nil && slices.ContainsFunc(e.windowWaits, func(o *windowWait) bool {
		return o != w && o.ext == w.ext && !o.answered && !w.sameWindow(o) && o.matches == nil
	})
	w.float = f
	if w.opened != nil {
		w.opened(f)
	}
}

// adoptWindow は、待ち w の窓がまだ決まっていないとき、w を頼んだ後に、その拡張機能が同じ client に開いた窓がまだ開いていれば、
// w の窓とみなす。成功の応答が届いた時点で呼ぶ。拡張機能は窓を開いてから応答するので、応答が届いたなら、頼んだ窓は開いている。
// 標準のファインダーに代わる拡張機能が、違う見出しの一覧を :help に出したときと、応答しないまま期限を過ぎた前のコマンドの窓だと
// みなしていたときに、キーを渡すためである。:help では、期限を過ぎた時点でも呼ぶ。
//
// 複数開いていたら、最後のものを選ぶ。先に頼んだコマンド（<Space>ff）の窓は、先に開くので除ける。期限を過ぎた前のコマンドの応答が
// 届いていれば、その窓は前のコマンドのものなので選ばない。拡張機能がコマンドを並行に処理して順が替わると、除けない。このときも、
// 残したキーは <Space>ff の窓の入力に入り、元のバッファには入らない。
// 中身で見分けられる一覧（標準のファインダーの :help）では、この選び方を使わないので、取り違えない。
func (e *Editor) adoptWindow(w *windowWait) {
	if w.float != nil || w.other == nil || e.viewOf(w.c).float != w.other || w.otherOf != nil && w.otherOf.answered {
		return
	}
	w.served = true
	w.float = w.other
	if w.opened != nil {
		w.opened(w.float)
	}
}

// settleWindow は、窓を開くリクエストを処理した後に呼び、待ち w の窓が出ていれば待ちを終える。w が nil なら何もしない。
// 終えると操作中の client が替わるので、リクエストのための withView の外で呼ぶ。
func (e *Editor) settleWindow(w *windowWait) {
	if w == nil || w.c.windowWait != w {
		return
	}
	if w.answered {
		e.adoptWindow(w)
	}
	if w.float != nil && (w.answered || !w.substitute) {
		e.endWindowWait(w)
	}
}

// windowClosedBy は、拡張機能 extID が client c の自分の窓を閉じたことを、c の待ちに伝える。
func (e *Editor) windowClosedBy(extID string, c *clientView) {
	if w := c.windowWait; w != nil && w.ext == extID {
		w.closed = true
	}
}

// passKeys は、待ち w を始めた部品の client で受けたキーを、出た窓に受けさせる。
//
// 端末多重化ソフトのポップアップとペインの中で打ったキーは、打った部品を宛先として覚えている（keyInput.comp）。頼んだ窓は新しい窓として
// 開くので、そのままでは、残したキーを閉じたポップアップか、元のペインに渡してしまう。
//
//   - ポップアップは、頼んだ窓に替わって閉じる。その client が終わるまでに受けるキーも、出た窓が受ける（floatState.next）
//   - ペインは開いたままなので、残したキーだけを移す。後から打つキーは、利用者がペインに戻って打ったものである
func (e *Editor) passKeys(w *windowWait) {
	from, to := w.from, e.viewOf(w.c).float
	switch {
	case from == nil || to == nil || from == to:
	case !from.pane:
		from.next = to
	case from.remote != nil:
		e.keys.detach(from.remote)
	}
}

// endWindowWait は、窓が出たので待ち w を終え、残したキーを窓に受けさせる。
// 窓が別の待ちのものかもしれなければ（unsure）、残したキーは捨てる。問いを出している間に列にあるのは、問いへの答えなので捨てない。
func (e *Editor) endWindowWait(w *windowWait) {
	e.clearWindowWait(w)
	if w.c.detached {
		return
	}
	if w.unsure && !e.asksClient(w.c) {
		held := w.heldInput
		if e.dropTyped(w.c) || held.any() {
			e.withView(w.c, func() {
				e.message = warnMessage("続けて頼んだ窓のどちらに向けたキーか決められないので、窓が出る前に打ったキーを捨てました")
			})
		}
		return
	}
	e.keys.dropMouse(w.c)
	e.passKeys(w)
	if !w.any() {
		return
	}
	e.useClient(w.c)
	e.resumeInput(w.heldInput)
	e.afterFloatKey()
}

// failWindowWait は、窓を出せない理由 err で待ち w を終え、代わりの窓を出す。出すものが無ければ、残したキーを捨て、窓に向けて
// 打ち続けたキーも短い間だけ捨てる（dropForWindow）。窓が出ていて応答だけが無いなら、窓が出たものとして終える。
//
// 期限を過ぎたときは、続けて打つキーは捨てない。待っていることは windowWaitNotice から知らせてあり、期限より長くキーを止めないためである。
//
// req: FR-519
func (e *Editor) failWindowWait(w *windowWait, err error) {
	c := w.c
	if c.windowWait != w {
		return
	}
	late := errors.Is(err, exthost.ErrTimeout)
	if late && w.substitute && !c.detached {
		e.adoptWindow(w)
	}
	if w.float != nil && !c.detached && e.viewOf(c).float == w.float {
		e.endWindowWait(w)
		return
	}
	w.refuse = late && w.substitute
	e.clearWindowWait(w)
	if c.detached {
		return
	}
	e.useClient(c)
	if err = w.fallback(err); err != nil {
		window := w.ext
		if w.substitute {
			window = "" // 後から届いた窓は断る
		}
		e.dropForWindow(c, window, w.heldInput, err, !late || w.substitute)
		return
	}
	e.keys.dropMouse(c)
	e.passKeys(w)
	e.resumeInput(w.heldInput)
}

// dropForWindow は、窓も代わりのものも出ないと決まった client c（読み込んでいる client）で、理由 err を知らせ、窓に向けて打ったキー
// （列に残したものと、待ちに止めた held）を捨てる。follow なら、続けて打つキーも、取り下げた問いの後と同じく短い間だけ捨てる（discardKeys）。
// 打っている途中で待ちが終わると、残りのキーが元のバッファを編集するためである。window は、窓を頼んだ拡張機能で、その窓が後から
// 開いたら、捨てるのをやめる（windowOpened）。
//
// 理由を拡張機能が知らせている（command.ErrFailed）なら、その知らせを残し、キーを捨てたことを添える。
//
// c に問いを出している間は、何も捨てない。窓に向けたキーは、問いを出したときに捨ててあり（dropKeysForQuestion）、列にあるのは
// 問いへの答えである。
//
// req: FR-461, FR-519
func (e *Editor) dropForWindow(c *clientView, window string, held heldInput, err error, follow bool) {
	e.reportError(err)
	if e.asksClient(c) {
		return
	}
	typed := e.dropTyped(c) || held.any()
	e.remap.reset()
	reason := cmp.Or(e.message.Text, "窓が出ませんでした")
	notice := reason + "（窓が出る前に打ったキーは捨てました）"
	if follow {
		notice = reason + windowDiscards
		e.discardKeys(c, &withdrawnQuestion{window: window, input: true, notice: notice, done: "窓が出なかったので、続けて打ったキーを捨てました"})
	}
	if typed {
		e.message = warnMessage(notice)
	}
}

// cancelWindowWait は、利用者がやめたか、client が終わったので待ち w を終える。窓が出ていれば閉じる。
// マクロの記録中なら、再生でも窓を閉じるように <Esc> を記録する。
func (e *Editor) cancelWindowWait(w *windowWait) {
	c := w.c
	w.refuse = true
	e.clearWindowWait(w)
	if c.detached {
		return
	}
	e.useClient(c)
	e.adoptWindow(w)
	if w.float != nil && e.float == w.float {
		e.closeFloat(true)
	}
	e.remap.reset()
	if e.float == nil && e.cur.state.Recording() != 0 {
		e.feedKey(editcmd.Esc)
	}
}

// clearWindowWait は、待ち w を外し、残したキーを処理できるようにする。
func (e *Editor) clearWindowWait(w *windowWait) {
	w.c.windowWait = nil
	w.stop()
	if w.answered {
		e.forgetWindowWait(w)
	}
	e.noteWindowWait(w, false)
	if !e.keys.empty() {
		signal(e.keys.ready)
	}
}

// asksClient は、拡張機能の問いを client c に出しているかを返す。activeChoice と違い、取り下げられた問いを片付けない。
func (e *Editor) asksClient(c *clientView) bool { return len(e.choices) > 0 && e.asker == c }

// dropKeysForQuestion は、拡張機能の問いを client c に出す前に呼ぶ。c が窓を待っていれば、それまでに打ったキーを捨てる。
// 窓に向けて打ったもので、残しておくと、問いの答えになるためである。それまでに <Esc> か <C-c> を打っていれば、待ちもやめる。
//
// req: FR-461, FR-518
func (e *Editor) dropKeysForQuestion(c *clientView) {
	if c == nil || c.windowWait == nil {
		return
	}
	e.interruptWindowWait()
	e.escapeWindowWait()
	typed := e.dropTyped(c)
	if w := c.windowWait; w != nil {
		typed = typed || w.any()
		w.heldInput = heldInput{}
	}
	if typed {
		e.withView(c, func() {
			e.message = warnMessage("問いが出たので、窓が出る前に打ったキーを捨てました")
		})
	}
}

// dropTyped は、列に残した client c の入力をすべて捨て、捨てたものがあったかを返す。<C-c> も捨てるので、その印を下ろす。
// 下ろさないと、次の拡張機能の問い合わせが、利用者の打っていない <C-c> で中断する。
func (e *Editor) dropTyped(c *clientView) bool {
	had := e.keys.has(c)
	e.keys.drop(c)
	if e.keys.interrupted(c) {
		e.interrupt.Store(false)
		c.intr.Store(false)
	}
	return had
}

// dropMouse は、列から client c のマウスの出来事を捨てる。待つ間に受けた出来事の位置は、窓が出る前の画面のものだからである。
func (q *keyQueue) dropMouse(c *clientView) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.items = slices.DeleteFunc(q.items, func(k keyInput) bool { return k.c == c && k.paste == "" && k.key.IsMouse() })
}

// interruptWindowWait は、窓を待っている client の <C-c> の印が立っていれば、待ちをやめ、<C-c> までに打ったキーを捨てる。
// 問いを出している client の <C-c> は、問いへの答え（取り消し）なので、待ちをやめない。
func (e *Editor) interruptWindowWait() {
	for _, c := range e.clients {
		w := c.windowWait
		if w == nil || e.asksClient(c) || !e.keys.interrupted(c) {
			continue
		}
		e.interrupt.Store(false)
		c.intr.Store(false)
		e.keys.dropThrough(interruptKey, c)
		e.cancelWindowWait(w)
		if !c.detached {
			e.reportError(command.ErrInterrupted)
		}
	}
}

// escapeWindowWait は、窓を待っている client が <Esc> を打っていれば、待ちをやめ、<Esc> までに打ったキーを捨てる。
// 窓が出ていれば <Esc> は窓を閉じるので、待つ間の <Esc> も同じ結果にする。問いを出している client の <Esc> は、問いへの答えである。
func (e *Editor) escapeWindowWait() {
	for _, c := range e.clients {
		if w := c.windowWait; w != nil && !e.asksClient(c) && e.keys.contains(editcmd.Esc, c) {
			e.keys.dropThrough(editcmd.Esc, c)
			e.cancelWindowWait(w)
		}
	}
}

// windowExtensionStopped は、拡張機能 extID が止まったので、その窓を待っていれば代わりのものを出し、遅れて届く窓を忘れる。
// 止まったことは、呼び出し側（stateChange）が知らせてある。
func (e *Editor) windowExtensionStopped(extID string) {
	for _, c := range slices.Clone(e.clients) {
		if w := c.windowWait; w != nil && w.ext == extID {
			w.float = nil // 止まった拡張機能の窓は閉じてある（closeExtensionFloats）
			err := exthost.ErrUnavailable
			if !w.substitute {
				err = command.ErrFailed
			}
			e.failWindowWait(w, err)
		}
	}
	e.windowWaits = slices.DeleteFunc(e.windowWaits, func(w *windowWait) bool { return w.ext == extID })
	for _, c := range e.clients {
		d := c.withdrawn
		if d == nil || d.window != extID || time.Now().After(d.until) {
			continue
		}
		// 応答の誤りが先に届いて待ちを終えていた。止まった知らせが、キーを捨てている知らせを上書きしていれば、合わせて出し直す。
		e.withView(c, func() {
			if t := e.message.Text; t != "" && !strings.HasSuffix(t, windowDiscards) {
				d.notice = t + windowDiscards
				e.message = warnMessage(d.notice)
			}
		})
	}
}

// refuseWindow は、待ち w の窓を拡張機能が開こうとしたとき、w が利用者のやめた（か、代わりの窓を出した）ものなら、開かずに true を返す。
// 拡張機能には、開いてすぐ閉じたと知らせる。誤りで答えると、拡張機能が開けなかったことを画面に出すためである。
// reply は、部品の番号をリクエストに応答する。
//
// req: FR-461, FR-519
func (e *Editor) refuseWindow(w *windowWait, reply func(ext.ViewID) error) bool {
	if w == nil || !w.refuse {
		return false
	}
	w.served = true
	e.floatSeq++
	id := ext.ViewID(e.floatSeq)
	_ = reply(id)
	if err := e.host.Notify(w.ext, ext.MethodViewClosed, ext.ViewClosedParams{View: id}); err != nil && !errors.Is(err, context.Canceled) {
		e.log.Warn("部品の知らせを送れない", "extension", w.ext, "err", err)
	}
	return true
}
