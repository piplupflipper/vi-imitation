package editor

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/command/ex"
)

// タブを別の編集の client へ送る（:tab.send、:tab.sendall。FR-408、FR-409。基本設計 4.4 の「client ごとのタブとバッファ」）。
//
// 送るのは、バッファの持ち主（bufferState.owner）とタブの並びだけである。バッファの中身、アンドゥの履歴、未保存の変更、カーソルの位置は
// bufferState が持つので変わらない。バッファは開いたままなので、拡張機能へは buffer/close も buffer/open も送らない。
// 送る元の client の裏のタブとジャンプリストからは、送ったバッファを除く（閉じたバッファと同じ扱い。closeBufferState）。
// 送り先の client では、送ったタブをカーソルのあるタブの右に、送る前の並びの順に置く。
//
// 送り先を決める Ex コマンドの引数の解釈（tabSend、sendTarget）と、送れるかの確かめ（sendBlocked）と、
// タブを付け替える処理（transferTabs）と、送った後の見せ方（showSent）は分けてある。
// 新しいペインで起動した client にタブを引き取らせる操作（:tab.split。FR-410）は、送る元と送り先の client を引数に取る sendBlocked、transferTabs、showSent を使う。

// errTabSendInPopup と errTabSendInPane は、フォーカスのあるポップアップの中と、ペインの部品（pane/open。ファイラなど）の中で
// :tab.send か :tab.sendall を打ったことを表す（doAction）。誤りは、ほかの誤りと同じく元の client のメッセージの行に出る
// （ペインの部品の画面にはメッセージの行が無い。component.go の paneComponentFrame）。
var (
	errTabSendInPopup = errors.New("ポップアップの中ではタブを送れません（:tabopen でタブへ広げるか、ポップアップを閉じてから送ります）")
	errTabSendInPane  = errors.New("ペインの部品の中ではタブを送れません（送るタブのある client のペインへ移ってから送ります）")
)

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
	if err := e.sendBlocked(from, tabs); err != nil {
		return err
	}
	names := e.tabNames(tabs)
	e.transferTabs(from, tabs, to)
	// :tab.sendall では、送る元のカーソルのあるタブを見せる。
	text := fmt.Sprintf("%s を client %d へ送りました", names, to.info.ID)
	if !e.showSent(from, tabs, bs, to) {
		text += "（そのペインへは移れません）"
	}
	// 最後のタブを送ったら、この client は終わる（quit）ので、知らせは出す先が無い。
	e.message = infoMessage(text)
	return nil
}

// tabNames は、タブ tabs の名前（bufferName）を「、」でつないで返す。
func (e *Editor) tabNames(tabs []*bufferState) string {
	names := make([]string, len(tabs))
	for i, t := range tabs {
		names[i] = e.bufferName(t)
	}
	return strings.Join(names, "、")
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

// sendBlocked は、client from のタブ tabs を送れなければ、その理由の誤りを返す。送れれば nil を返す。
// from が問いに答えている途中か、外部のコマンドの実行中か、マクロの再生の待ちの途中なら送らない。
// 待つだけの client（FR-83）が開かせたタブは、その client が閉じるのを待っているので送らない。
// 送り先は確かめない（送り先の種類は sendTarget が確かめる。送り先が入力の途中なら、タブは足し、表示するタブを替えない。showSent）。
// このため、送り先の client がまだ無い時点（新しいペインを分割する前）でも呼べる。
//
// req: FR-408, FR-409
func (e *Editor) sendBlocked(from *clientView, tabs []*bufferState) error {
	var err error
	e.withView(from, func(e session) {
		if blocked := e.handOverBlocked(); blocked != "" {
			err = fmt.Errorf("この client が%sなので、タブを送れません", blocked)
			return
		}
		if e.shell != nil && e.shell.client == from {
			err = fmt.Errorf("この client が外部のコマンドの実行中なので、タブを送れません")
		}
	})
	if err != nil {
		return err
	}
	for _, bs := range tabs {
		if bs.owner != from {
			return fmt.Errorf("%s はこの client のタブではないので送れません", e.bufferName(bs))
		}
		for _, w := range e.waiters.list {
			if !w.ended && slices.Contains(w.bufs, bs) {
				return fmt.Errorf("%s は外のコマンド（git commit など）が閉じるのを待っているタブなので、送れません", e.bufferName(bs))
			}
		}
	}
	return nil
}

// transferTabs は、client from のタブ tabs を、client to のタブにする（FR-408、FR-409）。
// to は from と別の、繋いでいる編集の client である（タブがまだ無い、繋いだ直後の client でもよい）。送れるかは呼び出し側が確かめる（sendBlocked）。
// to では、カーソルのあるタブの右に（タブが無ければ先頭から）、tabs の順に置く。to のカーソルのあるタブは替えない（見せるのは showSent）。
// どの client を読み込んでいても呼べ、読み込んでいる client は元に戻す。
//
// from からは、カーソルのあるタブを最後に外す。外すとき、残るタブがあれば裏のタブ（無ければ右か左のタブ）へ移り、
// 残るタブが無ければ、その client を終える印（quit）を立てる（removeTab。FR-114）。
// 送ったバッファは、from の裏のタブとジャンプリストから除く。
// 見比べの組（diffSession）の相手のタブが to のタブなら、同じ client の 2 つのタブは同時に画面に出ないので、送る前に見比べを終える。
// 相手が to 以外の client のタブなら、見比べを続ける。
// from のポップアップが送ったタブの上に開いたもの（ホバーなど）なら閉じる。
//
// req: FR-408, FR-409
func (e *Editor) transferTabs(from *clientView, tabs []*bufferState, to *clientView) {
	e.withView(from, func(e session) { e.detachTabs(tabs, to) })
	e.withView(to, func(e session) {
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

// detachTabs は、transferTabs の、送る元の client（読み込んでいる client）からタブ tabs を外す側である。to は送り先の client である。
func (e *Editor) detachTabs(tabs []*bufferState, to *clientView) {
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
}

// focusHoldMax は、送る元の client が終わるのを、フォーカスの移動の頼みが戻るまで待たせる上限である（仮）。
// 端末多重化ソフトが応えないときでも、送る元の client（ペイン）がいつまでも残らないようにする。
const focusHoldMax = 3 * time.Second

// showSent は、client from から client to へ送ったタブ tabs のうち、bs を見せる（FR-408、FR-409）。
// to が入力の途中でなければ（viewIdle で、問いと外部のコマンドの待ちでもない）、to のカーソルのあるタブを bs にする。
// 入力の途中なら、タブは替えずに、送られたことを to のメッセージの行に出す（FR-63 の focusOwner と同じ扱い）。
// 送られたことの知らせには、送ったタブの名前をすべて出す。
// どちらでも、フォーカスを from のペインから to のペインへ移す（Config.FocusPane）。移せないとき（端末多重化ソフトの外、ペインを知らない）は移さない。
// フォーカスを移すよう頼んだかを返す。どの client を読み込んでいても呼べ、読み込んでいる client は元に戻す
// （Ex コマンドの続きと、マクロの再生の残りは、送る元の client で続く）。
//
// from が最後のタブを送って終わる途中（quit）なら、フォーカスの移動の頼みが戻るまで（focusHoldMax まで）、from を外すのを待たせる
// （clientView.focusHold。reapClients）。tmux は from のペインから tmux の client を引き、herdr app は依頼を from の端末に書くので、
// 先に from が終わってペインが閉じると、フォーカスを移せない（PR #644 のレビューの必須 1）。
//
// req: FR-408, FR-409
func (e *Editor) showSent(from *clientView, tabs []*bufferState, bs *bufferState, to *clientView) bool {
	fromPane := from.info.layoutPane()
	asker := from.info.ID
	names := e.tabNames(tabs)
	if len(tabs) > 1 {
		names = fmt.Sprintf("%d 個のタブ %s", len(tabs), names)
	}
	shared := e.shared
	e.withView(to, func(e session) {
		if !e.viewIdle() || e.handOverBlocked() != "" {
			e.showLaterMessage(infoMessage(fmt.Sprintf("client %d から %s が届きました（入力の途中なのでタブは替えません）", asker, names)))
			return
		}
		// 送る元の client の最後のタブを送ったときは、共有する状態（レジスターなど）の最新は bs の State にある（e.shared）。
		// enter は to のカーソルのあるタブの State から引き継ぐので、先に最新を to のタブへ写す（useClient と同じ）。
		if cur := e.cur; cur != nil && shared != nil && cur.state != shared {
			cur.state.TakeOverShared(shared)
		}
		e.enter(bs)
		e.showLaterMessage(infoMessage(fmt.Sprintf("client %d から %s が届きました", asker, names)))
	})
	pane := to.info.layoutPane()
	if e.cfg.FocusPane == nil || fromPane == "" || pane == "" {
		return false
	}
	// フォーカスは送る元のペインから離れるので、診断のポップアップを閉じ、カーソルが止まった契機を知らせない（focusOwner と同じ）。
	e.withView(from, func(e session) { e.leaveFocus() })
	e.focused = to
	release := func() {}
	if e.viewOf(from).quit {
		from.focusHold++
		released := false
		release = func() {
			if !released {
				released = true
				from.focusHold--
			}
		}
	}
	// 頼みが戻ったとき（か上限を過ぎたとき）に、イベントループで release を呼ぶ。外した後の reapClients が from を外す。
	done := make(chan struct{})
	stop := e.stop
	toLoop := func() {
		select {
		case e.inspect <- release:
		case <-stop:
		}
	}
	timer := time.AfterFunc(focusHoldMax, func() {
		defer e.recoverPanic()
		select {
		case <-done:
		default:
			toLoop()
		}
	})
	focus, log := e.cfg.FocusPane, e.log
	go func() {
		defer e.recoverPanic()
		defer close(done)
		if err := focus(fromPane, pane); err != nil {
			log.Warn("ペインへフォーカスを移せない", "from", fromPane, "pane", pane, "err", err)
		}
		timer.Stop()
		toLoop()
	}()
	return true
}
