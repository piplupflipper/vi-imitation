package editor

import (
	"fmt"
	"slices"
	"strings"

	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// 見せられない間に届いた、利用者のキーから始まらない知らせを取っておく仕組みである（#979。基本設計 8 章）。
//
// 本体は、メッセージの行を描かない間（コマンドラインの入力、問いなど）と、利用者のキーを待たずにメッセージの行を消すか替える間
// （外部のコマンドの終わりを待つ間など）がある。その間に届いた知らせは、そのままでは利用者に見えない。
// そこで、client ごとに取っておき（showNotice）、出せるようになった後の描画の前に、メッセージの行に出す（flushNotices）。
// 一覧（hit-enter の問い）を出している間も、一覧を上書きせずに取っておく。どの間かは hidesNotice が決める。
// 履歴（:messages）には、届いた時点で 1 回だけ残す。
//
// 出すときは、必ず 1 行にする。複数行にすると hit-enter の問いになり、利用者が続けて打った <CR> か <Space> を飲み込んで、
// 編集の結果が変わるためである（PR #1214 の再レビュー）。
//
// 対象は、:ext sync の結果、拡張機能の buffer/save の誤りと知らせ、外での変更の知らせである。:ext sync の進み具合と、拡張機能の message/show は取っておかない。

// heldNotice は、取っておいた知らせである。
type heldNotice struct {
	msg ui.Message
	// redo は、出す時点の client の状態に合わせて文を作り直す関数である。nil なら msg をそのまま出す。
	// 空の文を返したら、もう当たらない知らせとして、出さずに捨てる。
	redo func() ui.Message
}

// shownNotice は、メッセージの行に出した知らせである。キーによらずに消すときに、取っておき直すのに使う（reholdNotice）。
type shownNotice struct {
	// msg は、メッセージの行に出した文で、n は元の知らせである。
	msg ui.Message
	n   heldNotice
}

// hidesNotice は、読み込んでいる client のメッセージの行に、今は知らせを出せないかを返す。次のどれかのときである。
//
//   - 問いを出している（どの client の問いでも、すべての client のメッセージの行を問いか案内で替える）
//   - 複数行のメッセージを hit-enter の問いで出しているか、コマンドラインモード（: と / と ?、囲みの文字列の入力）である
//   - キーの処理を止めて、外部のコマンド、マクロの再生、補完、窓などを待っている（keyAllowed）。終わりに、続きの処理が行を替える
//   - キーマップの途中のキーが、時間切れで確定するのを待っている
//   - :terminal.popup の窓のために、この client のキーを捨てている（行に案内を出す）か、シェルの背面で止まっている
//   - client が終わる途中である。外すときに、ほかの client へ引き継ぐ（passNotices）
func (e *Editor) hidesNotice() bool {
	c := e.view
	switch {
	case e.asking() || e.activeChoice() != nil,
		e.quit || c.inputClosed,
		c.popupHold != 0 || c.suspendID != 0:
		return true
	}
	return e.hitEnter() || e.cur.state.Mode() == command.ModeCommandLine || e.remap.pendingKeys() || !e.keyAllowed(c)
}

// showNotice は、利用者のキーから始まらない知らせ n を、読み込んでいる client のメッセージの行に出す。
// 今は出せなければ（hidesNotice）、履歴に残して、出せるようになるまで取っておく。
// 呼び出し側が n を履歴の最後に残してあれば、二重には残さない。
func (e *Editor) showNotice(n heldNotice) {
	if !e.hidesNotice() {
		e.message, e.shownNotice = n.msg, shownNotice{msg: n.msg, n: n}
		return
	}
	if h := e.msgHistory; len(h) == 0 || h[len(h)-1] != n.msg {
		e.noteMessage(n.msg)
	}
	e.holdNotice(n)
}

// holdNotice は、読み込んでいる client に n を、最後に届いたものとして取っておく。同じ文を既に取っておいてあれば、それと入れ替える。
func (e *Editor) holdNotice(n heldNotice) {
	e.heldNotices = append(slices.DeleteFunc(e.heldNotices, func(o heldNotice) bool { return o.msg == n.msg }), n)
}

// reholdNotice は、読み込んでいる client のメッセージの行を、その client のキーによらずに消す前に呼ぶ。
// 知らせを出したままなら、取っておき直し、次の描画の前にもう一度出す。
func (e *Editor) reholdNotice() {
	if s := e.shownNotice; s.msg.Text != "" && e.message == s.msg {
		e.holdNotice(s.n)
	}
}

// flushNotices は、取っておいた知らせを、出せるようになったすべての client のメッセージの行に出す。描画の前に呼ぶ（renderIdle）。
func (e *Editor) flushNotices() {
	if !slices.ContainsFunc(e.clients, func(c *clientView) bool { return len(e.viewOf(c).heldNotices) > 0 }) {
		return
	}
	e.eachView(func(*clientView) {
		if len(e.heldNotices) > 0 && !e.hidesNotice() {
			e.showHeldNotices()
		}
	})
}

// showHeldNotices は、読み込んでいる client の、取っておいた知らせから 1 件を選び、1 行でメッセージの行に出す。
//
//   - 誤りと警告を、ふつうの知らせより優先する。同じ優先なら、最後に届いたものを選ぶ
//   - ほかの件数を「（ほか N 件。:messages）」と後ろに足す。大事な文を先に置き、画面の幅で切れても読めるようにする
//
// コマンドラインを抜けたキーのコマンドなどが、メッセージの行に先に出したもの（now）があれば、次のとおりにする。
//
//   - 誤りか警告を取っておいたなら、それを出し、now（検索の件数を除く）を履歴に残す。now も誤りか警告なら、ほかの件数に数える
//   - ふつうの知らせだけなら、now を残す（取っておいたものは、届いた時点で履歴に残してある）
func (e *Editor) showHeldNotices() {
	held, now := e.heldNotices, e.message
	e.heldNotices = nil
	urgent := func(m ui.Message) bool { return m.Level != ui.MessageInfo }
	var pick heldNotice
	var m ui.Message
	count := 0
	for _, n := range held {
		text := n.msg
		if n.redo != nil {
			text = n.redo()
		}
		if text.Text == "" {
			continue
		}
		count++
		if count == 1 || urgent(text) || !urgent(m) {
			pick, m = n, text
		}
	}
	if count == 0 {
		return
	}
	if now.Text != "" {
		if !urgent(m) {
			return
		}
		if now.Right == "" && !slices.Contains(e.msgHistory, now) { // Right のあるものは、検索の件数である
			e.noteMessage(now)
		}
		if urgent(now) && now != m {
			count++
		}
	}
	m.Text = strings.ReplaceAll(strings.TrimRight(m.Text, "\n"), "\n", " ")
	if count > 1 {
		m.Text += fmt.Sprintf("（ほか %d 件。:messages）", count-1)
	}
	e.message, e.shownNotice = m, shownNotice{msg: m, n: pick}
}

// passNotices は、外した client c に取っておいた誤りと警告を、操作中の client に引き継ぐ。どの画面にも出ないことを避けるためである。
// ふつうの知らせは、届いた時点で残した履歴だけにする。
func (e *Editor) passNotices(c *clientView) {
	held := e.viewOf(c).heldNotices
	e.viewOf(c).heldNotices = nil
	e.withView(e.op, func() {
		for _, n := range held {
			if n.msg.Level != ui.MessageInfo {
				e.holdNotice(n)
			}
		}
	})
}
