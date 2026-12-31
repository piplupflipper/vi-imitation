package editor

import (
	"fmt"
	"strings"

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

// showLaterError は、showLaterMessage の、誤り err を出す形である。showError と同じく、いつも履歴に残す。
func (e *Editor) showLaterError(err error) {
	m := ui.Message{Text: err.Error(), Level: ui.MessageError}
	e.noteMessage(m)
	if !e.keepsHitEnter() {
		e.message = m
	}
}

// askedClient は、利用者のキーから始まらない知らせを、それを頼んだ client c に出すときに、出す client を返す（#979）。
// c が無いか終わっていれば、操作中の client にする。知らせがどの client にも出ないことを避けるためである。
func (e *Editor) askedClient(c *clientView) *clientView {
	if c == nil || c.detached {
		return e.op
	}
	return c
}

// keepsHitEnter は、読み込んでいる client が、hit-enter の問いで本体の複数行のメッセージ（拡張機能のメッセージでないもの）を出して
// 待っているかを返す。そのメッセージは、利用者が次のキーを打つまで、後から届いた知らせで上書きしない。
// 利用者が打った :ls の一覧が、続けて届いた知らせ（diff/start の「見比べます」）で、読む前に消えたため
// （#381 の続き。main の CI の TestChangesLastClientInTmux が揺れた。Vim の hit-enter の問いも、キーを打つまで一覧を残す）。
func (e *Editor) keepsHitEnter() bool {
	return e.hitEnter() && e.message != e.extMessage
}

// showMessages は、:messages で、メッセージの履歴を古い順に 1 件 1 行で出す（Vim の :messages）。
// 2 件以上なら複数の行なので hit-enter の問いになる（render の hitEnter）。履歴が空なら何も出さない。
// 1 件の中の改行は空白にし、1 件を 1 行に収める。
// メッセージの行は画面の半分までしか広がらない（ui の drawMessageLines）ので、収まらなければ新しい側を残し、
// 古い側を「（前の N 件は略）」の 1 行にする。誤りは新しい側に溜まるので、見せたいものほど新しい（#229 のレビューの推奨 3）。
func (e *Editor) showMessages() {
	lines := make([]string, len(e.msgHistory))
	for i, m := range e.msgHistory {
		lines[i] = strings.ReplaceAll(m.Text, "\n", " ")
	}
	if limit := max(e.renderer.Height/2, 2); len(lines) > limit {
		skip := len(lines) - (limit - 1)
		lines = append([]string{fmt.Sprintf("（前の %d 件は略）", skip)}, lines[skip:]...)
	}
	e.message = infoMessage(strings.Join(lines, "\n"))
}
