package editor

import (
	"fmt"
	"slices"

	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/command/ex"
	"github.com/piplupflipper/vi-imitation/internal/option"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// :terminal.popup {cmd}（基本設計 1.3、4.9。FR-168）。
//
// ex は :terminal.popup を、:!{cmd} と同じ外部のコマンドの求め（ex.ShellRequest の Terminal）に Popup を付けて返し、
// startShell が受ける。端末多重化ソフトの中（コマンドを打った client のペインを知っていて、Config.RunPopup がある）なら、
// startPopupShell が端末多重化ソフトのポップアップでコマンドを動かす。外なら、Popup の無い :!{cmd} と同じ経路（startTerminalShell）で、
// 端末を子プロセスへ渡して動かす。外で動かしたことは知らせない（:! と同じ見た目なので）。
//
// ポップアップは、端末多重化ソフトが動かす別の端末なので、エディタは止めない。外部のコマンドの実行（shellJob）として持たず、
// 起動を頼んだらすぐ、:! が終わったときと同じく ex.ShellRequest.Finish を通して続きへ進む（マクロの再生の残りを続ける。
// キーマップの展開の残りは、外部のコマンドの実行として持たないので止めていない）。
// コマンドが変えたファイルは、外での変更の確認（autoread と checkIntervalMs。基本設計 6.7）で読み直す。この Ex コマンドのための契機は足さない。

// startPopupShell は、:terminal.popup の求め req を、コマンドを打った client のペインの上の端末多重化ソフトのポップアップで動かし始め、true を返す。
// 端末多重化ソフトの外（Config.RunPopup が無いか、client のペインを知らない）か、ポップアップを今開けない（Config.PopupReady が false。
// herdr app に mod が無いか古い。FR-326）なら、何もせずに false を返し、呼び出し側が :! と同じく動かす。
//
// コマンドは、:{range}! と同じシェル（shellPath。環境変数 SHELL、無ければ /bin/sh）に -c で渡す。作業ディレクトリは :! と同じく
// コマンドを打った client の作業ディレクトリ（workDir）である。環境変数は端末多重化ソフトがポップアップに与えるもので、
// FR-82 の VI_IMITATION_SOCKET は足さない（ポップアップの中で起動した vi-imitation が待つだけの client になると、
// タブがポップアップの下の画面に開き、ポップアップを閉じるまで編集できないため）。
// 代わりに Config.PopupEnv（EDITOR と VISUAL を -remote-tab の、GIT_EDITOR を -remote の vi-imitation にしたもの。FR-343、FR-355）を足す。
// ポップアップの幅は、ファインダーの窓と同じく設定 preview.windowWidthPercent の百分率で、高さは server の既定（部品のポップアップと同じ）である。
// ポップアップは Config.RunPopup が別の goroutine で開き、開けなければ（herdr のプラグインを登録していない、
// 利用者の別のポップアップが開いたまま。mux.ErrPopupBusy の扱いは部品の client と同じ）誤りをその client のメッセージの行に出す。
//
// 起動を頼んだら、:! が終わったときと同じく command.State.FinishShell で求めを終え、止めていた再生の残りを続ける。
//
// ポップアップの中の client（ClientInfo.InPopup）も、端末多重化ソフトの外と同じく false を返す。ポップアップを重ねず、
// 中の client の画面で :! と同じく動かす（FR-354）。
//
// herdr app で、打った client が生の入力を扱えれば（RawInputter）、PopupOptions.Relay を渡して窓のコマンドの前に中継を挟ませる（#517。popupRelayed）。
//
// req: FR-168, FR-326, FR-354, FR-356
func (e *Editor) startPopupShell(bs *bufferState, req *ex.ShellRequest, replay []command.ReplaySegment) bool {
	c := e.op
	if e.cfg.RunPopup == nil || c == nil {
		return false
	}
	pane := c.info.layoutPane()
	if pane == "" || (e.cfg.PopupReady != nil && !e.cfg.PopupReady(pane)) {
		return false
	}
	run, dir := e.cfg.RunPopup, e.workDir()
	argv := []string{shellPath(), "-c", req.Cmd}
	// req: FR-343
	opts := PopupOptions{Width: e.options.Get(option.PreviewWindowWidthPercent).Int(), Env: slices.Clone(e.cfg.PopupEnv)}
	var hold uint64
	if e.cfg.RunPopupWaits {
		// herdr app: 窓が開いてから（opts.Opened が閉じてから）窓のコマンドが終わる（RunPopup が戻る）まで、この client のキーを
		// 編集に使わない（popupHeldKey）。窓が開く前（ほかの窓が閉じるのを待つ間）は捨てない。
		e.popupHoldSeq++
		hold = e.popupHoldSeq
		opts.Opened = make(chan struct{})
		opened, finished := opts.Opened, make(chan struct{})
		go func() {
			defer e.recoverPanic()
			select {
			case <-opened:
				e.later(func() { e.startPopupHold(c, hold) })
			case <-finished:
			}
		}()
		if ri, ok := e.viewOf(c).term.(RawInputter); ok && ri.RawInputs() {
			// 打った client が生の入力を扱えれば、窓のコマンドの前に中継を挟ませ、この client の端末の入力を中のコマンドへ届ける（#517。FR-356）。
			opts.Relay = func(send func([]byte)) {
				e.later(func() { e.popupRelayed(c, hold, send) })
			}
		}
		// RunPopup が戻ったら finished を閉じ、上の待ちを終わらせる。
		runFn := run
		run = func(pane string, argv []string, dir string, opts PopupOptions) error {
			defer close(finished)
			return runFn(pane, argv, dir, opts)
		}
	}
	go func() {
		defer e.recoverPanic()
		err := run(pane, argv, dir, opts)
		if hold != 0 {
			e.later(func() { e.releasePopupHold(c, hold) })
		}
		if err == nil {
			return
		}
		e.log.Warn("端末多重化ソフトのポップアップでコマンドを動かせない", "cmd", req.Cmd, "err", err)
		e.later(func() {
			if c.attached() {
				e.withView(c, func() {
					e.showError(fmt.Errorf("端末多重化ソフトのポップアップを開けません: %w", err))
				})
			}
		})
	}()
	// :! が終わったとき（shellFinished）と同じ手順で、求めを終えてから再生の残りを続ける。
	// 外部のコマンドの実行（e.shell）として持たないので、他の client の :{range}! の実行中でも動かせ、キーマップの展開の残りも止めていない
	// （resumeInput で続けるものが無い）。
	e.finishShellRequest(bs, req, nil, 0, nil, nil, replay)
	return true
}

// popupHoldMessage は、:terminal.popup の窓（herdr app）が開いている間に、元の client のメッセージの行に出す案内である。
// 中継が繋いでいないとき（client が生の入力を扱えない、中継が繋げなかった）に出す。
const popupHoldMessage = "herdr app の窓でコマンドが動いています。窓を押すとキーボードが窓に移ります（このペインのキーは使いません。<C-c> で使うように戻します）"

// popupRelayMessage は、:terminal.popup の窓（herdr app）の中継が繋いでいる間に、元の client のメッセージの行に出す案内である（#517）。
const popupRelayMessage = "herdr app の窓でコマンドが動いています。このペインで打ったキーは窓のコマンドに届きます"

// popupRelay は、:terminal.popup の窓の中継へ生の入力を送る先である（#517）。
type popupRelay struct {
	// hold は、この中継の窓の印（clientView.popupHold）である。
	hold uint64
	// send は、中継へ生の入力を送る関数である（待たない）。
	send func([]byte)
}

// popupRelayed は、:terminal.popup の窓（印 hold）の中継が繋いだ（send が nil でない）か、切れた（nil）ときに、イベントループで呼ぶ（#517）。
// 繋いだら、client c の端末に生の入力を頼み（RawInputter.SetRawInput）、以後に c の端末から読んだバイト列を解読せずに中継へ届ける
// （forwardInput。貼り付けの括弧付きの入力も、中のコマンドへそのまま届く）。窓が開く前に中継が繋いだときも、ここから c のキーを編集に使わない。
// 中継へ回している間は、c の端末にマウスの報告を求めない（renderView。下のペインの座標の報告を中のコマンドへ届けない。PR #518 のレビューの必須）。
// その切り替えの前に届いた報告は、client の端末が生の入力から除く（term.Terminal.SetRawInput）。
// 窓のコマンドが既に終わっていれば（releasePopupHold が先に来た）何もしない。
// 切れたら（中継は、中のコマンドが終わり、0 でなければ閉じ方に答えるキーを受けてから終わる）、窓のコマンドが終わったものとして、
// RunPopup が戻るのを待たずに（herdr app では窓の端末の終わりを間を置いて確かめるので遅れる）、生の入力をやめてキーを編集に使う。
//
// req: FR-356
func (e *Editor) popupRelayed(c *clientView, hold uint64, send func([]byte)) {
	if send == nil {
		if r := c.popupRelay.Load(); r != nil && r.hold == hold {
			e.releasePopupHold(c, hold)
		}
		return
	}
	if hold <= c.popupHoldEnded || !c.attached() {
		return
	}
	c.popupHold = hold
	c.popupRelay.Store(&popupRelay{hold: hold, send: send})
	if ri, ok := e.viewOf(c).term.(RawInputter); ok {
		ri.SetRawInput(true)
	}
	e.showPopupGuide(c, hold, ui.Message{Text: popupRelayMessage})
}

// showPopupGuide は、:terminal.popup の窓（印 hold）の案内 m を、client c のメッセージの行に出す。
// 窓の中の -remote で c のタブへ既に移っていれば（clientView.popupRemoted）、出さない。窓が開いた知らせと中継の知らせは、
// 窓のコマンドの動作と並行に届くので、-remote の後に届くことがあり、出すと -remote の知らせを上書きする（#1066）。
//
// req: FR-325, FR-342
func (e *Editor) showPopupGuide(c *clientView, hold uint64, m ui.Message) {
	if hold <= c.popupRemoted {
		return
	}
	e.withView(c, func() { e.message = m })
}

// stopPopupRelay は、client c の中継への送り先を外し、c の端末の入力を解読したキーに戻す（#517）。
func (e *Editor) stopPopupRelay(c *clientView) {
	if c.popupRelay.Swap(nil) == nil {
		return
	}
	if ri, ok := e.viewOf(c).term.(RawInputter); ok && c.attached() {
		ri.SetRawInput(false)
	}
}

// popupHeldKey は、:terminal.popup の窓が開いている間（clientView.popupHold）に、その client の端末で打ったキー in を処理する。
// herdr app には窓の端末へキーボードを移す命令が無く、キーボードは元のペインに残る。そのペインで窓のコマンドのつもりで打った j、dd、q が
// バッファの編集に入らないように、キーを捨てる（PR #453 の再レビューの必須 2）。
//
// 中継が繋いでいれば（#517）、client はキーを解読せずに生の入力で送り、forwardInput が中継へ届けるので、ここへは来ない。
// 来るのは、生の入力に切り替わる前に解読したキーだけで、捨てる。<C-c> も中のコマンドへ届くので、<C-c> で捨てるのをやめる逃げ道は無い
// （中のコマンドを <C-c> で止められるようにする。中のコマンドを終わらせれば、窓が閉じてこのペインのキーを使うように戻る）。
//
// 中継が繋いでいなければ（client が生の入力を扱えない、中継が server に繋げなかった）、案内を出す。<C-c> は、捨てるのをやめて、
// このペインのキーを使うように戻す（窓を閉じられないとき、窓を開いたまま編集に戻りたいとき）。
//
// req: FR-325, FR-356
func (e *Editor) popupHeldKey(in keyInput) {
	c := in.c
	e.useClient(c)
	if c.popupRelay.Load() != nil {
		if in.paste == "" && in.key == interruptKey {
			e.interrupt.Store(false)
			c.intr.Store(false)
		}
		return
	}
	if in.paste == "" && in.key == interruptKey {
		e.interrupt.Store(false)
		c.intr.Store(false)
		c.popupHold = 0
		e.message = ui.Message{Text: "このペインのキーを使います（herdr app の窓は開いたままです）"}
		return
	}
	e.message = ui.Message{Text: popupHoldMessage, Level: ui.MessageWarning}
}

// startPopupHold は、:terminal.popup の窓が開いたときに、client c のキーを捨て始める（印 hold）。
// 窓のコマンドがもう終わっていれば（releasePopupHold が先に来た）始めない。
// 窓の中継が先に繋いでいれば（popupRelayed。#517）、印はもう付いているので、案内を替えない。
func (e *Editor) startPopupHold(c *clientView, hold uint64) {
	if hold <= c.popupHoldEnded || !c.attached() {
		return
	}
	if r := c.popupRelay.Load(); r != nil && r.hold == hold {
		return
	}
	c.popupHold = hold
	e.showPopupGuide(c, hold, ui.Message{Text: popupHoldMessage, Level: ui.MessageWarning})
}

// releasePopupHold は、:terminal.popup の窓のコマンドが終わった（RunPopup が戻った）ときに、client c の印が hold のままなら下ろす。
// その窓の中継が繋いだままなら、中継への送り先を外し、c の端末の入力を解読したキーに戻す（#517）。
func (e *Editor) releasePopupHold(c *clientView, hold uint64) {
	c.popupHoldEnded = max(c.popupHoldEnded, hold)
	if r := c.popupRelay.Load(); r != nil && r.hold == hold {
		e.stopPopupRelay(c)
	}
	if c.popupHold != hold {
		return
	}
	c.popupHold = 0
	if c.attached() {
		e.withView(c, func() {
			if e.message.Text == popupHoldMessage || e.message.Text == popupRelayMessage {
				e.message = ui.Message{}
			}
		})
	}
}
