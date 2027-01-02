package editor

import (
	"fmt"
	"strings"

	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// メッセージの履歴と、拡張機能のメッセージで本体の誤りを消さない規則（#211。基本設計 8 章）。
//
// 本体の誤り（showError。設定の誤り、操作の失敗、拡張機能の異常終了）と拡張機能の message/show は、履歴に残し、:messages で見られる。
// 止まっている拡張機能の整形を省いた知らせ（FR-506。save.go の showSkipped）も、後の知らせで消えることがあるので、履歴に残す。
// 拡張機能の message/show は、メッセージの行に本体の誤りが出ている間は、それを上書きしない（showExtMessage）。
// 本体の誤りは、利用者が次のキーを打つと消える（handleKey）ので、上書きしないのはそれまでである。
// 起動したときの設定の誤りが、Go のファイルを開いた直後から届く言語サーバーの知らせで見えなくなる（#211）のと、
// 再生を止めた誤りが、待つ間に届いた拡張機能の知らせで見えなくなる（#224）のを避けるためである。
// 端末多重化ソフトのポップアップを開けない知らせだけは、利用者がそのポップアップで操作した後に届いたら、操作への答えを隠さないように、
// 履歴にだけ残すか、開いた拡張機能の message/show に譲る（showPopupNotice）。

// maxMessageHistory は、メッセージの履歴に残す件数の上限である（仮）。超えたら古いものから捨てる。
const maxMessageHistory = 200

// messagesExtension は、コマンドラインの表（exCommands）で :messages に入れる拡張機能の ID の代わりの値である（extManagerExtension と同じ形）。
const messagesExtension = " messages"

// messagesCommandNames は、:messages として受けるコマンドの名前である（Vim と同じく :mes まで縮められる）。
var messagesCommandNames = []string{"mes", "mess", "messa", "messag", "message", "messages"}

// addMessagesCommand は、コマンドラインの表に :messages を足す。拡張機能が同じ ID のコマンドを宣言していれば、本体の :messages を優先し、誤りを返す。
func addMessagesCommand(cmds map[string]string) []error {
	var errs []error
	for _, name := range messagesCommandNames {
		if prev, ok := cmds[name]; ok {
			errs = append(errs, fmt.Errorf("拡張機能 %s のコマンド %s は本体の :messages と重なるので、コマンドラインからは呼べない", prev, name))
		}
		cmds[name] = messagesExtension
	}
	return errs
}

// noteMessage は、m をメッセージの履歴に足す。本文が空なら足さない。
func (e *Editor) noteMessage(m ui.Message) {
	if m.Text == "" {
		return
	}
	e.msgHistory = append(e.msgHistory, m)
	if n := len(e.msgHistory) - maxMessageHistory; n > 0 {
		e.msgHistory = append(e.msgHistory[:0:0], e.msgHistory[n:]...)
	}
}

// showExtMessage は、拡張機能の message/show の m を履歴に残し、メッセージの行に出す。
// メッセージの行に本体の誤り（拡張機能のメッセージでない誤り）が出ていれば、上書きしない（このファイルの冒頭の規則）。
// hit-enter の問いで待っている本体の複数行のメッセージ（:ls、:messages など）も、上書きしない（keepsHitEnter）。
func (e *Editor) showExtMessage(m ui.Message) {
	e.noteMessage(m)
	if e.showsEditorError() {
		return
	}
	if e.keepsHitEnter() {
		return
	}
	e.message = m
	e.extMessage = m
}

// popupNotice は、端末多重化ソフトのポップアップを開けない知らせと、そのポップアップを開いた拡張機能の ID である。
type popupNotice struct {
	msg ui.Message
	ext string
}

// showPopupNotice は、ポップアップ f を端末多重化ソフトに出せず、画面の中に描く知らせ err を、本体の誤りとして出す。
//
// 開けないことは、別の goroutine が後から知らせるので、利用者が f で操作した後に届くことがある。そのまま出すと、操作への答え
// （「サブモジュールなので見比べられません」など）が、メッセージの行に出ないか、出てもすぐに消える（#1133）。
// このため、利用者が f で操作した後（floatState.acted。一覧が届いてから選ぶ pendingSelect を含む）に届いたら、次のとおりにする。
//
//   - 操作の後に出た知らせか、本体の誤りがメッセージの行にあれば、履歴にだけ残す。操作の後に出た知らせは、f を開いた拡張機能の
//     答えとは限らないが（ほかの拡張機能の知らせ、本体の知らせ）、見分けられないものも、答えを隠さない側に倒して残す
//   - 行に何も無いか、操作の前からの知らせ（floatState.beforeAct）なら、行に出し、f を開いた拡張機能の message/show に譲る
//     （yieldPopupNotice）。ほかの拡張機能の知らせには、本体の誤りと同じく譲らない
//
// 操作の前に届いたら、ほかの本体の誤りと同じく、行に出し、拡張機能の知らせには譲らない。
func (e *Editor) showPopupNotice(f *floatState, err error) {
	e.popupNotice = popupNotice{}
	acted := f.acted || f.pendingSelect
	if acted && e.message.Text != "" && (e.message != f.beforeAct || e.showsEditorError()) {
		e.noteMessage(ui.Message{Text: err.Error(), Level: ui.MessageError})
		return
	}
	e.showError(err)
	if acted {
		e.popupNotice = popupNotice{msg: e.message, ext: f.ext}
	}
}

// noteActed は、利用者がポップアップかペイン f で操作した（項目を選んだ、木を開閉した、popupKeys のキーを打った）ことを、
// 拡張機能へ知らせる前に記録する。最初の操作のときの知らせだけを覚えるので、その後に出た知らせは、どの操作への答えでも操作の後のものになる。
func (e *Editor) noteActed(f *floatState) {
	if !f.acted {
		f.acted, f.beforeAct = true, e.message
	}
}

// yieldPopupNotice は、拡張機能 extID の message/show を出す前に呼ぶ。メッセージの行に、extID が開いたポップアップについての
// showPopupNotice の知らせが出ていれば、showExtMessage が上書きできるようにする。知らせは履歴に残っている。
// 利用者が操作したポップアップの答えなら、操作の前と同じ文でも、操作の前からの知らせとみなさないようにする。
func (e *Editor) yieldPopupNotice(extID string) {
	if n := e.popupNotice; n.ext == extID && n.msg.Text != "" && e.message == n.msg {
		e.extMessage = e.message
	}
	if f := e.float; f != nil && f.ext == extID && f.acted {
		f.beforeAct = ui.Message{}
	}
}

// showsEditorError は、メッセージの行に、本体の誤り（拡張機能のメッセージでない誤り）が出ているかを返す。
func (e *Editor) showsEditorError() bool {
	return e.message.Level == ui.MessageError && e.message != e.extMessage
}

// showLaterMessage は、利用者のキーによらずに後から起きたこと（別の client の操作、拡張機能の diff/start で分割したペインの client が
// 繋いだこと）の本体の知らせ m を、読み込んでいる client のメッセージの行に出す。
// その client が hit-enter の問いで本体の複数行のメッセージを出して待っていれば、上書きせずに履歴に残すだけにする（keepsHitEnter）。
func (e *Editor) showLaterMessage(m ui.Message) {
	if e.keepsHitEnter() {
		e.noteMessage(m)
		return
	}
	e.message = m
}

// 利用者のキーから始まらない知らせ（拡張機能の buffer/save、:ext sync、外での変更）を、それを頼んだ client に出す規則（#979）。
//
// 頼んだ client が、読み込んでいる client（操作中の client）と違うときは、次のとおりにする。違わなければ、操作中の client だけに出す。
//
//   - 誤りと警告は、操作中の client に出し、頼んだ client にも足して出す（showBoth）。履歴には 1 回だけ残す
//   - ふつうの知らせは、頼んだ client だけに出す（showAsked）
//
// 頼んだ client が、メッセージの行に出しても見えない状態（hidesNotice）か、ほかの誤りか警告を出しているとき（yieldsTo）は、
// 上書きせずに履歴だけにする。知らせは取っておかない。誤りと警告は、操作中の client に出ている。
// 頼んだ client には、必ず 1 行で出す。複数行にすると hit-enter の問いになり、その client で次に打った <CR> か <Space> を捨てるためである。
//
// ふつうの知らせは操作中の client に出さないので、保存の失敗の後に同じバッファを書けても、そのままでは失敗が残る。
// そこで、バッファの今の中身を書き終えたか読み直したら、そのバッファの失敗を出している行を、その知らせに替える（settleFailure）。
// 外での変更の問い（W11〜W13）に答えたら、ほかの client に出ているその変更の警告を消す（clearAnswered）。

// shownNotice は、client のメッセージの行に、上の規則で最後に出した知らせである（viewFields.notice）。
// 行の文が msg と違えば、もう出していない。行を消すときには空にせず、描く前に空にする（dropWriteHint）。
type shownNotice struct {
	msg ui.Message
	// failed は、誤りか警告であることを、bs は、それがどのバッファの保存かファイルの失敗かを表す。:ext sync の失敗なら bs は nil である。
	failed bool
	bs     *bufferState
	// plain は、msg に :w! で上書きする案内を付けたときの、案内の無い文である。付けていなければ空である。
	plain ui.Message
	// changed は、W11〜W13 の警告のときに、知らせた変更のファイルの状態である。ほかの知らせでは nil である。
	changed *fileStamp
	// noted は、履歴に残してあることを表す。
	noted bool
}

// otherAsker は、知らせを頼んだ client c が、読み込んでいる client と別の、繋いでいる client なら c を返す。
// c が無い、外れたか終わる途中である、読み込んでいる client と同じである、のどれかなら nil を返す。
func (e *Editor) otherAsker(c *clientView) *clientView {
	if c == nil || c == e.view || c.detached || c.inputClosed || e.viewOf(c).quit {
		return nil
	}
	return c
}

// hidesNotice は、読み込んでいる client のメッセージの行に、今は知らせを出しても見えないかを返す。次のどれかのときである。
//
//   - 問いを出している（どの client の問いでも、すべての client のメッセージの行を問いか案内で替える）
//   - 複数行のメッセージを hit-enter の問いで出しているか、コマンドラインモードである
//   - キーの処理を止めて、外部のコマンド、マクロの再生、補完、窓などを待っている（keyAllowed）。終わりに、続きの処理が行を替える
//   - キーマップの途中のキーが、時間切れで確定するのを待っている
//   - :terminal.popup の窓のために、この client のキーを捨てている（行に案内を出す）か、シェルの背面で止まっている
func (e *Editor) hidesNotice() bool {
	c := e.view
	return e.asking() || e.activeChoice() != nil || c.popupHold != 0 || c.suspendID != 0 ||
		e.hitEnter() || e.cur.state.Mode() == command.ModeCommandLine || e.remap.pendingKeys() || !e.keyAllowed(c)
}

// yieldsTo は、頼んだ client（読み込んでいる client）のメッセージの行に今ある文を、この規則の知らせで上書きしてよいかを返す。
// failed は、上書きする知らせが誤りか警告であることである。
//
// 上書きしてよいのは、誤りでも警告でもない文と、この規則で最後に出した知らせである。本体の誤りと警告、拡張機能の message/show の
// 誤りと警告は、利用者が読む前に消えないように残す。この規則で出した誤りと警告も、ふつうの知らせでは上書きしない。
func (e *Editor) yieldsTo(failed bool) bool {
	return e.message.Level == ui.MessageInfo || e.message == e.notice.msg && (failed || !e.notice.failed)
}

// canShow は、頼んだ client（読み込んでいる client）のメッセージの行に、この規則の知らせを今出せるかを返す。failed は yieldsTo と同じである。
func (e *Editor) canShow(failed bool) bool { return !e.hidesNotice() && e.yieldsTo(failed) }

// showAsked は、別の client で起きたことの知らせ n を、頼んだ client（読み込んでいる client）のメッセージの行に 1 行で出す。
// 出しても見えないか、上書きしてよい文でなければ、何もしない。行に出したかを返す。
func (e *Editor) showAsked(n shownNotice) bool {
	if !e.canShow(n.failed) {
		return false
	}
	n.msg.Text = singleLine(n.msg.Text)
	e.message, e.notice = n.msg, n
	return true
}

// tellAsker は、ふつうの知らせを、頼んだ client c に出す。出せなければ履歴に残す。c が otherAsker でなければ、読み込んでいる client に出す。
// m は、出す client を対象にして呼ぶ。ファイルの名前を、その client の作業ディレクトリからの相対パスにするためである（shortName）。
func (e *Editor) tellAsker(c *clientView, m func(e session) ui.Message) {
	if c = e.otherAsker(c); c == nil {
		e.message = m(e.here())
		return
	}
	e.withView(c, func(e session) {
		if n := m(e); !e.showAsked(shownNotice{msg: n}) {
			e.noteMessage(n)
		}
	})
}

// showBoth は、誤りか警告を、読み込んでいる client のメッセージの行に出し、頼んだ client c が otherAsker なら、c にも足して出す。
// 誤りと、c があるときの警告を、履歴に 1 回だけ残す。c で上書きする前の警告が履歴に無ければ、先に残す（noteShown）。
// n は、どのバッファの失敗かなどの記録で、bs と changed だけを入れて渡す。m は tellAsker と同じである。
func (e *Editor) showBoth(c *clientView, n shownNotice, m func(e session) ui.Message) {
	c = e.otherAsker(c)
	if c != nil {
		e.withView(c, func(e session) {
			if e.canShow(true) {
				e.noteShown()
			}
		})
	}
	n.msg, n.failed = m(e.here()), true
	n.noted = n.msg.Level == ui.MessageError || c != nil
	e.message, e.notice = n.msg, n
	if n.noted {
		e.noteMessage(n.msg)
	}
	if c != nil {
		e.withView(c, func(e session) {
			n.msg = m(e)
			e.showAsked(n)
		})
	}
}

// noteShown は、読み込んでいる client に出ているこの規則の誤りか警告が、まだ履歴に無ければ残す。
// 警告は、操作中の client だけに出したときは履歴に残さないので、利用者がほかの client へ移った後に上書きすると、どこにも残らないためである。
func (e *Editor) noteShown() {
	if n := &e.notice; n.failed && !n.noted && e.message == n.msg {
		e.noteMessage(n.msg)
		n.noted = true
	}
}

// showsFailure は、画面の状態 v のメッセージの行に、この規則で出したバッファ bs の失敗が出ているかを返す。
func (v *viewFields) showsFailure(bs *bufferState) bool {
	return v.notice.failed && v.notice.bs == bs && v.message == v.notice.msg
}

// settleFailure は、バッファ bs を書き終えたか読み直したときに、bs の失敗をメッセージの行に出しているすべての client で、
// それをふつうの知らせに替える。ほかのバッファの失敗と、ほかの誤り（利用者が打ったコマンドの誤りなど）は替えない。
// 履歴には残さない。m は tellAsker と同じである。
//
// 呼び出し側は、ファイルに書いた（ファイルから読んだ）中身が、bs の今の中身と同じだと確かに言えるときだけ呼ぶ。
// 書き出しの間に bs が変わりうる経路（elevatedDone）で確かめずに呼ぶと、後から出た、新しい中身の保存の失敗を、
// 古い中身を書いた知らせで消す。bs に未保存の変更があれば、同じとは言えないので、ここでも何もしない。
func (e *Editor) settleFailure(bs *bufferState, m func() ui.Message) {
	if bs.buf.Modified() {
		return
	}
	current := e.view
	e.eachView(func(c *clientView) {
		if !e.showsFailure(bs) {
			return
		}
		n := m()
		if c != current {
			n.Text = singleLine(n.Text)
		}
		e.message, e.notice = n, shownNotice{msg: n}
	})
}

// clearAnswered は、バッファ bs の外での変更の問いに利用者が答えたときに、ほかの client に出ている、同じ変更の警告を消す。
// changed は、問うた変更のファイルの状態である。bs の W11〜W13 の警告でも、別の変更のものは消さない。
func (e *Editor) clearAnswered(bs *bufferState, changed fileStamp) {
	current := e.view
	e.eachView(func(c *clientView) {
		if at := e.notice.changed; c != current && at != nil && !at.differs(changed) && e.showsFailure(bs) {
			e.message, e.notice = noMessage, shownNotice{}
		}
	})
}

// dropWriteHint は、案内を付けた誤りを出したまま、別の client の :e や拡張機能の editor/open でカーソルのあるタブが替わっていれば、
// 案内だけを外す。残すと、案内のとおりに打った :w! が、断ったファイルでなく、替わった後のタブのファイルを上書きする。描く前に呼ぶ（render）。
// 知らせをもう出していなければ、その記録も空にする。
func (e *Editor) dropWriteHint() {
	switch n := &e.notice; {
	case n.msg.Text == "":
	case e.message != n.msg:
		*n = shownNotice{}
	case n.plain.Text != "" && !e.writesCurrent(n.bs):
		n.msg, n.plain = n.plain, ui.Message{}
		e.message = n.msg
	}
}

// singleLine は、text の改行を空白にして 1 行にする。
func singleLine(text string) string {
	return strings.ReplaceAll(strings.TrimRight(text, "\n"), "\n", " ")
}

// keepsHitEnter は、読み込んでいる client が、上書きしない hit-enter の問いを出しているかを返す（keepsHitEnterOn）。
func (e *Editor) keepsHitEnter() bool { return e.keepsHitEnterOn(e.viewFields) }

// keepsHitEnter は、対象の client が、上書きしない hit-enter の問いを出しているかを返す（keepsHitEnterOn）。
func (e session) keepsHitEnter() bool { return e.keepsHitEnterOn(e.viewFields) }

// keepsHitEnterOn は、画面の状態が v の client が、hit-enter の問いで本体の複数行のメッセージ（拡張機能のメッセージでないもの）を出して
// 待っているかを返す。そのメッセージは、利用者が次のキーを打つまで、後から届いた知らせで上書きしない。
// 利用者が打った :ls の一覧が、続けて届いた知らせ（diff/start の「見比べます」）で、読む前に消えたため
// （#381 の続き。main の CI の TestChangesLastClientInTmux が揺れた。Vim の hit-enter の問いも、キーを打つまで一覧を残す）。
func (e *Editor) keepsHitEnterOn(v *viewFields) bool {
	return e.hitEnterOn(v) && v.message != v.extMessage
}

// showMessages は、:messages で、メッセージの履歴を古い順に 1 件 1 行で出す（Vim の :messages）。
// 2 件以上なら複数の行なので hit-enter の問いになる（render の hitEnter）。履歴が空なら何も出さない。
// 1 件の中の改行は空白にし、1 件を 1 行に収める。
// メッセージの行は画面の半分までしか広がらない（ui の drawMessageLines）ので、収まらなければ新しい側を残し、
// 古い側を「（前の N 件は略）」の 1 行にする。誤りは新しい側に溜まるので、見せたいものほど新しい（#229 のレビューの推奨 3）。
// 引数は取らず、付ければ :intro と同じく E488 にする（showIntro）。引数は行末までなので、"|" の右も引数に入る。黙って捨てずに知らせる。
//
// req: FR-08
func (e *Editor) showMessages(args string) error {
	if args = strings.TrimSpace(args); args != "" {
		return fmt.Errorf("E488: 余分な文字があります: %s", args)
	}
	lines := make([]string, len(e.msgHistory))
	for i, m := range e.msgHistory {
		lines[i] = strings.ReplaceAll(m.Text, "\n", " ")
	}
	if limit := max(e.renderer.Height/2, 2); len(lines) > limit {
		skip := len(lines) - (limit - 1)
		lines = append([]string{fmt.Sprintf("（前の %d 件は略）", skip)}, lines[skip:]...)
	}
	e.message = infoMessage(strings.Join(lines, "\n"))
	return nil
}
