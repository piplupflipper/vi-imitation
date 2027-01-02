package editor

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/command/ex"
)

// タブを新しいペインへ切り出す（:tab.split [right|down|left]。FR-410。基本設計 4.4 の「client ごとのタブとバッファ」）。
//
// いまの client のペインを端末多重化ソフトの層（Config.SplitPane）で分割し、そこでファイルを渡さずに新しい編集の client を起動する。
// 新しい client は、拡張機能の diff/start の版のペインと同じく、環境変数 EnvSplit の印を Hello で知らせる（diffstart.go）。
// 印が待ちと同じ client が繋いだら、名前の無い空のタブを作る代わりに、待っているタブを :tab.send と同じ付け替え（transferTabs）で
// その client のタブにする（tabSplitAdopt）。バッファの中身、アンドゥの履歴、未保存の変更、カーソルの位置は変わらない。
//
// タブは、新しい client が繋いで引き取るまで、元の client のタブのまま残す。分割に失敗したとき、期限（tabSplitTimeout）までに
// 新しい client が繋がなかったときは、タブを動かさずに、元の client のメッセージの行に誤りを出す。
// 待っている間に、そのタブが閉じられたか別の client へ送られた、元の client が終わった、元の client からタブを送れなくなった
// （sendBlocked）ときは、待ちを捨て、後から繋いだ client は空のタブで始めずに断る（ErrSplitCanceled。diff/start の #446 と同じ扱い）。
//
// 見比べの待ち（diffState.pending）とは別に待つ。印は "tab" を前に付けた番号で、見比べの印（番号だけ）と重ならない。
// :tab.split の待ちは 1 つだけで、待っている間の次の :tab.split は断る。

// tabSplitTimeout は、:tab.split で開いたペインの client が繋ぐのを待つ上限である（仮。:diffsplit の diffPendingTimeout と同じ値）。
// テストは短くする。
var tabSplitTimeout = diffPendingTimeout

// tabSplitTokenPrefix は、:tab.split で分割したペインの client に渡す印の前に付ける文字列である。
const tabSplitTokenPrefix = "tab"

var (
	// errTabSplitOutsideMux は、端末多重化ソフトの外（FR-60。ペインを知らない、Config.SplitPane が無い）で :tab.split を打ったことを表す。
	errTabSplitOutsideMux = errors.New("端末多重化ソフト（tmux、herdr）の外では、タブを新しいペインへ切り出せません")
	// errTabSplitPending は、前の :tab.split のペインの client を待っている間に、次の :tab.split を打ったことを表す。
	errTabSplitPending = errors.New("前に切り出したタブのペインの client が繋ぐのを待っています（30 秒まで）")
	// errTabSplitInPopup と errTabSplitInPane は、フォーカスのあるポップアップの中と、ペインの部品（pane/open）の中で
	// :tab.split を打ったことを表す（tabSplitRefused。:tab.send と同じ扱い）。
	errTabSplitInPopup = errors.New("ポップアップの中ではタブを切り出せません（:tabopen でタブへ広げるか、ポップアップを閉じてから切り出します）")
	errTabSplitInPane  = errors.New("ペインの部品の中ではタブを切り出せません（切り出すタブのある client のペインへ移ってから切り出します）")
)

// tabSplitState は、:tab.split の、分割したペインの client を待つ状態である。
type tabSplitState struct {
	// pending は、分割したペインの client が繋ぐのを待っている切り出しである。無ければ nil。
	pending *tabSplitPending
	// seq は、最後に分割したペインの client に渡した印の番号である。
	seq uint64
	// canceled は、新しい client が繋ぐ前に待ちを捨てた印である。その印の client が後から繋いだら、空のタブで始めずに断る（attach）。
	canceled map[string]bool
}

// tabSplitPending は、:tab.split で分割したペインの client を待っている切り出しである。
type tabSplitPending struct {
	// from は、:tab.split を打った client（タブを切り出す元）である。
	from *clientView
	// bs は、切り出すタブのバッファである。
	bs *bufView
	// token は、新しい client を見分ける印である（EnvSplit）。
	token string
	// adopted は、新しい client が繋いでタブを引き取ったことを表す（tabSplitAdopt）。
	adopted bool
}

// takeCanceled は、印 token が、待ちを捨てた :tab.split の印なら、その印を忘れて true を返す。
func (s *tabSplitState) takeCanceled(token string) bool {
	if token == "" || !s.canceled[token] {
		return false
	}
	delete(s.canceled, token)
	return true
}

// splitDirection は、:tab.split の向き d を、Config.SplitPane の向きにする。
func splitDirection(d ex.SplitDir) SplitDirection {
	switch d {
	case ex.SplitDown:
		return SplitDown
	case ex.SplitLeft:
		return SplitLeft
	case ex.SplitRight:
	}
	return SplitRight
}

// tabSplitRefused は、読み込んでいる client が、バッファ bs のタブで :tab.split を実行すると断られるなら、その誤りを返す。
// 断られなければ nil を返す。状態は変えない。
//
// 次の場合に断る。フォーカスのあるポップアップかペインの部品の中、この client のタブでないバッファ、ポップアップの中の client と拡張機能の
// diff/start が分割したペインの client（sendUnfit）、端末多重化ソフトの外、:tab.send で送れないタブと client の状態（sendBlocked）、
// 前の :tab.split の待ちがある。
//
// :tab.split（tabSplit）と、本体に無い分割のコマンド（:split など）の誤りに :tab.split の案内を付けるかの判定（ex.State.CanTabSplit）で使う。
// 断る条件を足すときは、ここに足す。
//
// req: FR-410, FR-521
func (e *Editor) tabSplitRefused(bs *bufView) error {
	if f := e.focusedFloatOf(bs.bufferState); f != nil {
		if f == e.activePane.part {
			return errTabSplitInPane
		}
		return errTabSplitInPopup
	}
	from := e.view
	if !slices.Contains(from.tabs, bs) {
		return fmt.Errorf("%s はこの client のタブではないので切り出せません", e.bufferName(bs.bufferState))
	}
	if why := sendUnfit(from); why != "" {
		return fmt.Errorf("この client は%s なので、タブを切り出せません", why)
	}
	if !e.canSplit(from) {
		return errTabSplitOutsideMux
	}
	if err := e.sendBlocked(from, []*bufView{bs}); err != nil {
		return err
	}
	if p := e.splitTab.pending; p != nil && e.tabSplitStale(p) == "" {
		return errTabSplitPending
	}
	return nil
}

// tabSplit は、:tab.split [right|down|left] を行う（ex.ActionTabSplit）。bs はカーソルのあるタブのバッファである。
// 読み込んでいる client のペインを a.Split の向きに分割し、新しいペインへフォーカスを移して、そこで新しい編集の client を起動するよう頼む。
// タブを引き取らせるのは、新しい client が繋いだとき（tabSplitAdopt）である。
// tabSplitRefused が断る場合は、分割せずにその誤りを返す。
// 名前の無い空のタブ 1 つだけの client でも分割する（Vim の <C-w>v が空のバッファの窓も割るのと同じ。#650）。
// 空のタブが新しいペインへ移り、元の client には新しい空のタブが残る（tabSplitAdopt）。
// 頼めたら、分割の結果を待たずに、別の所へ頼んだことを表す結果を返す。
//
// req: FR-410
func (e *Editor) tabSplit(bs *bufView, a ex.Action) (outcome, error) {
	if err := e.tabSplitRefused(bs); err != nil {
		return outcome{}, err
	}
	from := e.view
	if p := e.splitTab.pending; p != nil {
		// 前の待ちのタブが閉じたか、元の client が終わっている。後から繋ぐその client は断る。
		e.dropTabSplit(p)
	}
	e.splitTab.seq++
	p := &tabSplitPending{from: from, bs: bs, token: tabSplitTokenPrefix + strconv.FormatUint(e.splitTab.seq, 10)}
	e.splitTab.pending = p
	split, pane, token := e.cfg.SplitPane, from.info.layoutPane(), p.token
	// 新しいペインは開いたまま使うので、閉じては開き直すペイン（Transient）にしない。フォーカスは、どの向きでも新しいペインへ移す。
	opts := SplitOptions{Direction: splitDirection(a.Split), Focus: true}
	dir := e.workDir()
	name := e.bufferName(bs.bufferState)
	later := func(f func()) {
		select {
		case e.inspect <- f:
		case <-e.stop:
		}
	}
	time.AfterFunc(tabSplitTimeout, func() {
		defer e.recoverPanic()
		later(func() {
			if e.splitTab.pending == p {
				e.dropTabSplit(p)
				e.tabSplitError(p, fmt.Errorf("新しいペインの client が繋がなかったので、%s の切り出しをやめました", name))
			}
		})
	})
	go func() {
		defer e.recoverPanic()
		err := split(pane, "", dir, token, opts)
		if err == nil {
			return
		}
		e.log.Warn("タブを切り出すペインを開けない", "buffer", name, "err", err)
		later(func() {
			if p.adopted {
				// 分割の関数が戻る前に新しい client が繋いでタブを引き取った（herdr app で mod の返事が期限を過ぎた場合など）。
				// タブは移っているので、「切り出せません」は事実と違う。画面には出さず、上のログだけに残す（PR #648 のレビュー）。
				return
			}
			if e.splitTab.pending == p {
				e.dropTabSplit(p)
			}
			e.tabSplitError(p, fmt.Errorf("タブを新しいペインへ切り出せません: %w", err))
		})
	}()
	e.message = infoMessage(fmt.Sprintf("%s を新しいペインへ切り出します", name))
	return handedOff(name, " を新しいペインへ切り出すので"), nil
}

// tabSplitError は、切り出しの待ち p をやめた理由 err を、元の client が繋いでいればそのメッセージの行に出す。
func (e *Editor) tabSplitError(p *tabSplitPending, err error) {
	if p.from.attached() {
		e.withView(p.from, func(e session) { e.showError(err) })
	}
}

// dropTabSplit は、切り出しの待ち p を捨て、その印を覚える。後から繋いだ client は、空のタブで始めずに断る（attach）。
// タブは動かしていないので、元の client のタブのまま残る。
//
// req: FR-410
func (e *Editor) dropTabSplit(p *tabSplitPending) {
	if e.splitTab.pending != p {
		return
	}
	e.splitTab.pending = nil
	if e.splitTab.canceled == nil || len(e.splitTab.canceled) > 100 {
		e.splitTab.canceled = map[string]bool{}
	}
	e.splitTab.canceled[p.token] = true
}

// tabSplitStale は、切り出しの待ち p のタブを、いま引き取らせられなければ、その理由を返す。引き取らせられれば空を返す。
// タブが閉じた、元の client のタブでなくなった（別の client へ送られた）、元の client が終わった（終わる途中を含む）、
// 元の client からタブを送れない（sendBlocked）、元の client がそのタブで入力の途中である、の場合である。
func (e *Editor) tabSplitStale(p *tabSplitPending) string {
	switch {
	case !slices.Contains(e.bufs, p.bs.bufferState):
		return "タブが閉じられました"
	case !e.sendable(p.from):
		return "元の client が終わりました"
	case p.bs.tabOwner() != p.from:
		return "タブが別の client へ移りました"
	}
	if err := e.sendBlocked(p.from, []*bufView{p.bs}); err != nil {
		return err.Error()
	}
	busy := false
	e.withView(p.from, func(e session) { busy = e.cur == p.bs && !e.viewIdle() })
	if busy {
		// インサートモードやコマンドラインの途中のタブを動かすと、元の client に残る入力の状態（打ちかけのキー、インクリメンタルな検索）が
		// 別のタブに掛かるので、引き取らせない。
		return "この client がそのタブで入力の途中です"
	}
	return ""
}

// tabSplitDropStale は、繋ぐ client の印 token が :tab.split の待ちのもので、そのタブをいま引き取らせられなければ（tabSplitStale）、
// 待ちを捨てて元の client に知らせる（dropTabSplit が印を覚えるので、attach がその client を断る）。attach が client を足す前に呼ぶ。
//
// req: FR-410
func (e *Editor) tabSplitDropStale(token string) {
	p := e.splitTab.pending
	if p == nil || token == "" || token != p.token {
		return
	}
	if why := e.tabSplitStale(p); why != "" {
		e.dropTabSplit(p)
		e.tabSplitError(p, fmt.Errorf("%s の切り出しをやめました（%s）", e.bufferName(p.bs.bufferState), why))
	}
}

// tabSplitAdopt は、繋ぐ client c（読み込んでいる client）が、:tab.split で分割したペインの client（印 token が待ちのものと同じ）なら、
// 待っているタブを元の client から c へ付け替え（transferTabs）、c のカーソルのあるタブにする。付け替えたかを返す。
// attach が tabSplitDropStale の後、startClient の前に呼ぶので、名前の無い空のタブは作られない。
// 元の client に残るタブがあれば、裏のタブ（無ければ右か左のタブ）へ移る。切り出すのが最後のタブなら、元の client は終えずに（FR-114 の例外）、
// :tab.new と同じ名前の無い空のタブ（[No Name]）を持たせて残す（#650。ペインを閉じない）。
// どちらでも、元の client の裏のタブとジャンプリストには、切り出したタブを残さない（transferTabs）。
// フォーカスは分割のときに新しいペインへ移してある。
//
// req: FR-410
func (e *Editor) tabSplitAdopt(c *clientView, token string) bool {
	p := e.splitTab.pending
	if p == nil || token == "" || token != p.token {
		return false
	}
	e.splitTab.pending = nil
	p.adopted = true
	from, bs := p.from, p.bs
	name := e.bufferName(bs.bufferState)
	tabs := []*bufView{bs}
	if len(from.tabs) == 1 {
		// 最後のタブを切り出すときは、元の client を終えずに、:tab.new と同じ名前の無い空のタブを先に足して移っておく（#650）。
		// 移る前のタブ（bs）は裏のタブとジャンプリストに入るが、transferTabs が送ったバッファとして除く。
		e.withView(from, func(e session) { e.newTab() })
	}
	e.transferTabs(from, tabs, c)
	e.withView(c, func(e session) {
		e.enter(bs)
		e.message = infoMessage(fmt.Sprintf("client %d から %s を切り出しました", from.info.ID, name))
	})
	if !e.viewOf(from).quit {
		e.withView(from, func(e session) {
			// フォーカスは新しいペインへ移った。診断のポップアップを閉じ、カーソルが止まった契機を知らせない（showSent と同じ）。
			e.leaveFocus()
			e.showLaterMessage(infoMessage(fmt.Sprintf("%s を新しいペインの client %d へ切り出しました", name, c.info.ID)))
		})
	}
	return true
}

// tabSplitStarted は、tabSplitAdopt でタブを引き取った client c の、端末の大きさを読んだ後（startClient の後）に、
// カーソルの行を画面の中ほどに置く（別のタブへ移ったときと同じ。switchTo の ui.Renderer.EnterBuffer）。
// 引き取る時点では c の画面の大きさが分からないので、ここで置き直す。
func (e *Editor) tabSplitStarted(c *clientView) {
	e.withView(c, func(e session) {
		if bs := e.cur; bs != nil {
			e.renderer.EnterBuffer(bs.buf.LineCount(), bs.state.Cursor().Line)
		}
	})
}
