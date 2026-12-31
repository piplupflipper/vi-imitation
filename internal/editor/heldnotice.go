package editor

import (
	"slices"
	"strings"

	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// 見せられない間に届いた、利用者のキーから始まらない知らせを取っておく仕組みである（#979。基本設計 8 章）。
//
// client が一覧（:ls など）を hit-enter の問いで出している間は、知らせで一覧を上書きしない。コマンドラインか検索を打っている間は、
// メッセージの行を描かず、次のキーでメッセージを消す。:! に端末を渡している間は、何も描かない。どの間に届いた知らせも、そのままでは利用者に見えないので、
// client ごとに取っておき（showNotice）、一覧を閉じるかコマンドラインを抜けた後の描画の前に、メッセージの行に出す（flushNotices）。
// 履歴（:messages）には、届いた時点で 1 回だけ残す。
//
// 対象は、:ext sync の結果である。進み具合と、拡張機能の message/show は取っておかない。

// heldNotice は、取っておいた知らせである。
type heldNotice struct {
	msg ui.Message
	// redo は、出す時点の client の状態に合わせて文を作り直す関数である。nil なら msg をそのまま出す。
	redo func() ui.Message
}

// hidesNotice は、読み込んでいる client のメッセージの行に、今は知らせを出せないかを返す。
// 一覧を出している、コマンドラインモードである、端末を外部のコマンド（:!）に渡している、のどれかのときである。
func (e *Editor) hidesNotice() bool {
	if s := e.shell; s != nil && s.client == e.view && s.terminal && !s.reclaimed {
		return true // 終わったときに、shellFinished がメッセージの行を消す
	}
	return e.keepsHitEnter() || e.cur != nil && e.cur.state.Mode() == command.ModeCommandLine
}

// showNotice は、利用者のキーから始まらない知らせ n を、読み込んでいる client のメッセージの行に出す。
// 今は出せなければ（hidesNotice）、履歴に残して、出せるようになるまで取っておく。
// 呼び出し側が n を履歴の最後に残してあれば、二重には残さない。
func (e *Editor) showNotice(n heldNotice) {
	if !e.hidesNotice() {
		e.message = n.msg
		return
	}
	if h := e.msgHistory; len(h) == 0 || h[len(h)-1] != n.msg {
		e.noteMessage(n.msg)
	}
	e.holdNotice(n)
}

// holdNotice は、読み込んでいる client に n を取っておく。同じ文を既に取っておいてあれば、足さない。
func (e *Editor) holdNotice(n heldNotice) {
	if !slices.ContainsFunc(e.heldNotices, func(o heldNotice) bool { return o.msg == n.msg }) {
		e.heldNotices = append(e.heldNotices, n)
	}
}

// flushNotices は、取っておいた知らせを、出せるようになったすべての client のメッセージの行に出す。描画の前に呼ぶ（renderIdle）。
// 問いに答えている間と、外部のコマンドやマクロの再生などを待ってキーの処理を止めている間（suspension）は、
// 続く処理がメッセージの行を替えるので、終わるまで取っておく。
func (e *Editor) flushNotices() {
	if !slices.ContainsFunc(e.clients, func(c *clientView) bool { return len(e.viewOf(c).heldNotices) > 0 }) {
		return
	}
	if e.asking() || e.activeChoice() != nil {
		return
	}
	e.eachView(func(*clientView) {
		if len(e.heldNotices) > 0 && !e.quit && e.suspension() == nil && !e.hidesNotice() {
			e.showHeldNotices()
		}
	})
}

// showHeldNotices は、読み込んでいる client の、取っておいた知らせを、次の規則でメッセージの行に出す。
//
//   - 誤りと警告があれば、それだけを出す。2 件以上なら、:messages と同じく 1 件 1 行にし、hit-enter の問いで待つ
//   - 無ければ、ふつうの知らせの最後の 1 件を出す
//
// コマンドラインを抜けたキーのコマンドなどが、メッセージの行に先に出したもの（now）があれば、次のとおりにする。
//
//   - now がふつうの知らせなら、誤りと警告で上書きし、now（検索の件数を除く）を履歴に残す
//   - now も誤りか警告なら、now を 1 行目にし、取っておいたものを後に続ける
//   - 取っておいたのがふつうの知らせだけなら、now を残す（取っておいたものは、届いた時点で履歴に残してある）
func (e *Editor) showHeldNotices() {
	held, now := e.heldNotices, e.message
	e.heldNotices = nil
	var urgent []ui.Message
	var last ui.Message
	for _, n := range held {
		m := n.msg
		if n.redo != nil {
			m = n.redo()
		}
		last = m
		if m.Level != ui.MessageInfo {
			urgent = append(urgent, m)
		}
	}
	switch {
	case len(urgent) == 0 && now.Text != "":
		return
	case len(urgent) == 0:
		e.message = last
		return
	case now.Text == "":
	case now.Level != ui.MessageInfo:
		if !slices.Contains(urgent, now) {
			urgent = slices.Insert(urgent, 0, now)
		}
	case now.Right == "" && !slices.Contains(e.msgHistory, now): // 検索の件数（Right のあるもの）は残さない
		e.noteMessage(now)
	}
	if len(urgent) == 1 {
		e.message = urgent[0]
		return
	}
	lines, level := make([]string, len(urgent)), ui.MessageWarning
	for i, m := range urgent {
		lines[i] = strings.ReplaceAll(m.Text, "\n", " ")
		if m.Level == ui.MessageError {
			level = ui.MessageError
		}
	}
	e.message = ui.Message{Text: strings.Join(lines, "\n"), Level: level}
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
