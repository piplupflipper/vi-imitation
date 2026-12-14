package editor

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/command/ex"
)

// タブを別の編集の client へ送る（:tab.send、:tab.sendall。FR-408、FR-409。基本設計 4.4 の段階 3 のタブとバッファ）。
//
// 送るのは、バッファの持ち主（bufferState.owner）とタブの並びだけである。バッファの中身、アンドゥの履歴、未保存の変更、カーソルの位置は
// bufferState が持つので変わらない。バッファは開いたままなので、拡張機能へは buffer/close も buffer/open も送らない。
// 送る元の client の裏のタブとジャンプリストからは、送ったバッファを除く（閉じたバッファと同じ扱い。closeBufferState）。
// 送り先の client では、送ったタブをカーソルのあるタブの右に、送る前の並びの順に置く。
//
// 送り先を決める Ex コマンドの引数の解釈（tabSend、sendTarget）と、送れるかの確かめ（sendBlocked）と、
// タブを付け替える処理（transferTabs）と、送った後の見せ方（showSent）は分けてある。
// 新しいペインで起動した client にタブを引き取らせる操作（:tab.split。FR-410）は、送り先を引数に取る transferTabs と showSent を使う。

// tabSend は、:tab.send [N] と :tab.sendall [N] を行う（ex.ActionTabSend）。bs はカーソルのあるタブのバッファである。
// 送り先は a.Count の番号の client で、0（省いた）なら、送れるほかの編集の client が 1 つだけのときにそれにする（sendTarget）。
// 送れなければ、どのタブも送らずに誤りを返す（sendBlocked）。
//
// req: FR-408, FR-409
func (e *Editor) tabSend(bs *bufferState, a ex.Action) error {
	from := e.view
	if !slices.Contains(from.tabs, bs) {
		return fmt.Errorf("%s はこの client のタブではないので送れません", e.bufferName(bs))
	}
	to, err := e.sendTarget(a.Count)
	if err != nil {
		return err
	}
	tabs := []*bufferState{bs}
	if a.All {
		tabs = slices.Clone(from.tabs)
	}
	if err := e.sendBlocked(tabs, to); err != nil {
		return err
	}
	names := make([]string, len(tabs))
	for i, t := range tabs {
		names[i] = e.bufferName(t)
	}
	e.transferTabs(tabs, to)
	// :tab.sendall では、送る元のカーソルのあるタブを見せる。
	text := fmt.Sprintf("%s を client %d へ送りました", strings.Join(names, "、"), to.info.ID)
	if !e.showSent(bs, to) {
		text += "（そのペインへは移れません）"
	}
	// 最後のタブを送ったら、この client は終わる（quit）ので、知らせは出す先が無い。
	e.message = infoMessage(text)
	return nil
}

// sendTarget は、:tab.send と :tab.sendall の送り先の編集の client を返す。n は client の番号（:ls の [client N] の N）で、
// 0 なら省いたことを表す。省いたときは、送れるほかの編集の client（sendable）が 1 つならそれを返し、無いか 2 つ以上なら誤りを返す。
// n の client がいない（終わる途中を含む）、自分自身、送れない種類の client なら誤りを返す。
//
// req: FR-408
func (e *Editor) sendTarget(n int) (*clientView, error) {
	from := e.view
	if why := sendUnfit(from); why != "" {
		return nil, fmt.Errorf("この client は%s なので、タブを送れません", why)
	}
	if n < 0 {
		// ex が 1 以上に限っている。
		return nil, fmt.Errorf("E475: 無効な引数です: %d", n)
	}
	if n == 0 {
		var cands []*clientView
		for _, c := range e.clients {
			if c != from && e.sendable(c) && sendUnfit(c) == "" {
				cands = append(cands, c)
			}
		}
		switch len(cands) {
		case 0:
			return nil, fmt.Errorf("タブを送れるほかの編集の client がありません")
		case 1:
			return cands[0], nil
		}
		ids := make([]string, len(cands))
		for i, c := range cands {
			ids[i] = strconv.FormatUint(uint64(c.info.ID), 10)
		}
		return nil, fmt.Errorf("送り先の client が %d つあるので、番号を書きます（%s）", len(cands), strings.Join(ids, "、"))
	}
	to := e.findClient(ClientID(n))
	switch {
	case to == nil || !e.sendable(to):
		return nil, fmt.Errorf("編集の client %d はありません（:ls の [client N] の番号を書きます）", n)
	case to == from:
		return nil, fmt.Errorf("client %d はこの client なので、送れません", n)
	}
	if why := sendUnfit(to); why != "" {
		return nil, fmt.Errorf("client %d は%s なので、タブを送れません", n, why)
	}
	return to, nil
}

// sendTargets は、:tab.send と :tab.sendall の引数の補完の候補（FR-195）として、読み込んでいる client からタブを送れる
// ほかの編集の client の番号を、繋いだ順に返す（sendTarget が送り先にできるもの）。
//
// req: FR-408
func (e *Editor) sendTargets() []string {
	var ids []string
	for _, c := range e.clients {
		if c != e.view && e.sendable(c) && sendUnfit(c) == "" {
			ids = append(ids, strconv.FormatUint(uint64(c.info.ID), 10))
		}
	}
	return ids
}

// sendable は、c が繋いでいて終わる途中でない（最後のタブを閉じた、端末の入力が閉じた、のどちらでもない）編集の client かを返す。
func (e *Editor) sendable(c *clientView) bool {
	return c.attached() && !c.inputClosed && !e.viewOf(c).quit
}

// sendUnfit は、c がタブを送る元にも送り先にもできない種類の client なら、その理由を返す。できれば空を返す。
// ポップアップの中の client（ClientInfo.InPopup。FR-354）と、拡張機能の diff/start が分割したペインの client（clientView.origin。FR-400）である。
// ポップアップの中の client は、ポップアップを閉じると終わり、diff/start のペインの client は、元の client が終わると閉じるので、
// そこへ送ったタブや、そこから送り出した後に残るものが、利用者の知らないうちに閉じうるためである。
func sendUnfit(c *clientView) string {
	switch {
	case c.info.InPopup:
		return "ポップアップの中の client"
	case c.origin != nil:
		return "拡張機能が見比べのために開いたペインの client"
	}
	return ""
}

// sendBlocked は、読み込んでいる client のタブ tabs を client to へ送れなければ、その理由の誤りを返す。送れれば nil を返す。
// 読み込んでいる client が問いに答えている途中か、外部のコマンドの実行中か、マクロの再生の待ちの途中なら送らない。
// 待つだけの client（FR-83）が開かせたタブは、その client が閉じるのを待っているので送らない。
// to が入力の途中かは確かめない（タブは足し、表示するタブを替えない。showSent）。
//
// req: FR-408, FR-409
func (e *Editor) sendBlocked(tabs []*bufferState, to *clientView) error {
	if blocked := e.handOverBlocked(); blocked != "" {
		return fmt.Errorf("この client が%sなので、タブを送れません", blocked)
	}
	if e.shell != nil && e.shell.client == e.view {
		return fmt.Errorf("この client が外部のコマンドの実行中なので、タブを送れません")
	}
	for _, bs := range tabs {
		if bs.owner != e.view {
			return fmt.Errorf("%s はこの client のタブではないので送れません", e.bufferName(bs))
		}
		for _, w := range e.waiters {
			if !w.ended && slices.Contains(w.bufs, bs) {
				return fmt.Errorf("%s は外のコマンド（git commit など）が閉じるのを待っているタブなので、client %d へ送れません", e.bufferName(bs), to.info.ID)
			}
		}
	}
	return nil
}

// transferTabs は、読み込んでいる client のタブ tabs を、client to のタブにする（FR-408、FR-409）。
// tabs は読み込んでいる client のタブで、to はそれと別の、繋いでいる編集の client である。送れるかは呼び出し側が確かめる（sendBlocked）。
// to では、カーソルのあるタブの右に、tabs の順に置く。to のカーソルのあるタブは替えない（見せるのは showSent）。
//
// 読み込んでいる client からは、カーソルのあるタブを最後に外す。外すとき、残るタブがあれば裏のタブ（無ければ右か左のタブ）へ移り、
// 残るタブが無ければ、その client を終える印（quit）を立てる（removeTab。FR-114）。
// 送ったバッファは、読み込んでいる client の裏のタブとジャンプリストから除く。
// 見比べの組（diffSession）の相手のタブが to のタブなら、同じ client の 2 つのタブは同時に画面に出ないので、送る前に見比べを終える。
// 相手が to 以外の client のタブなら、見比べを続ける。
// 読み込んでいる client のポップアップが送ったタブの上に開いたもの（ホバーなど）なら閉じる。
//
// req: FR-408, FR-409
func (e *Editor) transferTabs(tabs []*bufferState, to *clientView) {
	for _, bs := range tabs {
		if s, side := e.diffOf(bs); s != nil && s.bs[side.Other()].owner == to {
			e.endDiff(bs, fmt.Sprintf("%s がこの client へ送られました", e.bufferName(bs)))
		}
		if f := e.float; f != nil && f.base == bs {
			e.closeFloat(true)
		}
	}
	// カーソルのあるタブを最後に外す。先に外すと、残りの送るタブへ移ってから、また外すことになる。
	order := slices.Clone(tabs)
	if i := slices.Index(order, e.cur); i >= 0 {
		order = append(slices.Delete(order, i, i+1), e.cur)
	}
	for _, bs := range order {
		e.removeTab(bs)
	}
	sent := func(id ext.BufferID) bool {
		return slices.ContainsFunc(tabs, func(bs *bufferState) bool { return bs.id == id })
	}
	if e.alt != nil && slices.Contains(tabs, e.alt) {
		e.alt = nil
	}
	kept := e.jumps[:0]
	for i, j := range e.jumps {
		if sent(j.buf) {
			if i < e.jumpIdx {
				e.jumpIdx--
			}
			continue
		}
		kept = append(kept, j)
	}
	e.jumps = kept
	e.jumpIdx = min(e.jumpIdx, len(e.jumps))
	e.withView(to, func() {
		at := slices.Index(to.tabs, e.tab())
		for _, bs := range tabs {
			at++
			to.tabs = slices.Insert(to.tabs, at, bs)
			bs.owner = to
			// ページ単位のスクロール（command.State.Viewport）を、to の描画の部品につなぎ直す（addTab と同じ）。
			bs.state.Viewport = viewport{r: e.renderer}
		}
	})
}

// showSent は、client to へ送ったタブ bs を見せる（FR-408、FR-409）。
// to が入力の途中でなければ（viewIdle で、問いと外部のコマンドの待ちでもない）、to のカーソルのあるタブを bs にする。
// 入力の途中なら、タブは替えずに、送られたことを to のメッセージの行に出す（FR-63 の focusOwner と同じ扱い）。
// どちらでも、フォーカスを to のペインへ移す（Config.FocusPane）。移せないとき（端末多重化ソフトの外、ペインを知らない）は移さない。
// フォーカスを移すよう頼んだかを返す。
// 読み込んでいる client は替えない（Ex コマンドの続きと、マクロの再生の残りは、送る元の client で続く）。
//
// req: FR-408, FR-409
func (e *Editor) showSent(bs *bufferState, to *clientView) bool {
	from := e.view.info.layoutPane()
	asker := e.view.info.ID
	name := e.bufferName(bs)
	shared := e.shared
	e.withView(to, func() {
		if !e.viewIdle() || e.handOverBlocked() != "" {
			e.showLaterMessage(infoMessage(fmt.Sprintf("client %d から %s が届きました（入力の途中なのでタブは替えません）", asker, name)))
			return
		}
		// 送る元の client の最後のタブを送ったときは、共有する状態（レジスターなど）の最新は bs の State にある（e.shared）。
		// enter は to のカーソルのあるタブの State から引き継ぐので、先に最新を to のタブへ写す（useClient と同じ）。
		if cur := e.cur; cur != nil && shared != nil && cur.state != shared {
			cur.state.TakeOverShared(shared)
		}
		e.enter(bs)
		e.showLaterMessage(infoMessage(fmt.Sprintf("client %d から %s が届きました", asker, name)))
	})
	pane := to.info.layoutPane()
	if e.cfg.FocusPane == nil || from == "" || pane == "" {
		return false
	}
	// フォーカスはこの client のペインから離れるので、診断のポップアップを閉じ、カーソルが止まった契機を知らせない（focusOwner と同じ）。
	e.leaveFocus()
	e.focused = to
	focus, log := e.cfg.FocusPane, e.log
	go func() {
		defer e.recoverPanic()
		if err := focus(from, pane); err != nil {
			log.Warn("ペインへフォーカスを移せない", "from", from, "pane", pane, "err", err)
		}
	}()
	return true
}
