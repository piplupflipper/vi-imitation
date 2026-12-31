package main

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
)

// この節は、セッションの終わりの後始末、デバッグ対象が置いていった子孫の後始末、拡張機能が終わるときの後始末である。

// shutdownTimeout は、拡張機能が終わるときに、デバッグアダプターとデバッグ対象を正しい手順（terminate と disconnect）で
// 終わらせるのを待つ時間の上限である。超えたら、猶予 shutdownKillGrace でデバッグアダプターを強制終了する（session.killWithin）。
//
// 本体は shutdown を送ってから期限（仮に 3 秒。基本設計 5.2）を過ぎると、この拡張機能のプロセスグループへ SIGTERM を送る。
// 2 つの和がその期限より短くなるようにする。値は仮。
const (
	shutdownTimeout   = 1500 * time.Millisecond
	shutdownKillGrace = time.Second
)

// shutdown は、拡張機能が終わるときに、デバッグ中ならデバッグ対象とデバッグアダプターを終わらせ、終わるまで待つ。
// 正しい手順を待つのは shutdownTimeout までで、それを過ぎたら猶予 shutdownKillGrace で強制終了する。
// 2 回目からは何もしない（1 回目が戻るまで待つ）。
//
// 本体から shutdown を受け取ったとき（OnShutdown のフック。基本設計 5.2 の正常な終了）と、
// 本体が標準入力を閉じたとき、シグナル（SIGINT、SIGTERM）を受け取ったときに走る。
// フックの中では Server のループが止まるが、本体は shutdown の後に問い合わせと ping を送らないので、待ってよい。
// 本体の異常のときの強制終了（拡張機能のプロセスグループへの SIGKILL）では走らない。
// その場合は、デバッグアダプターが Pdeathsig の SIGTERM で自分で後始末する（startAdapter の doc）。
//
// req: FR-31
func (d *debugger) shutdown() {
	d.shutdownOnce.Do(func() {
		defer d.pane.stop()
		d.eval.stop()
		d.mu.Lock()
		s := d.rootLocked()
		if d.preparing != nil {
			// 始める準備（resolveCommand など）を取り消す（FR-282）。
			d.preparing.cancel()
			d.preparing = nil
		}
		after := d.afterEnd
		d.afterEnd = nil
		// 拡張機能が終わるので、対象が置いていった子孫も残さない（main でも、本体の終了で拡張機能が終わり、子孫も止まった。#677）。
		d.stopLingeringLocked(nil)
		d.mu.Unlock()
		d.endAfterEnd(after, "")
		if s == nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		s.stop(ctx, shutdownKillGrace)
	})
}

// lingerAdapter は、s のアダプター（p）が終わった後も見張りが残っていれば（デバッグ対象が置いていった子孫がいる）、その子孫を
// #677 の前にアダプターが終わっていた時点まで残し、その時点で見張りへ SIGTERM を送って止めさせる（PR #701 の再レビューの必須 1）。
// 時点は、disconnect の応答を受けた時刻（無ければ今）から timeouts.stop の後である。
// それまでに子孫が自分で終われば、見張りも終わる。利用者が次のデバッグを始めたか始め直した（noLinger）なら、すぐ止めさせる。
// 残している間は lingering に置き、次のデバッグを始めるとき（stopLingeringLocked）にも止めさせる。mu を持たずに呼ぶ。
//
// req: FR-284
func (d *debugger) lingerAdapter(s *session, p *adapterProc) {
	if p.guardExited() {
		return
	}
	d.mu.Lock()
	if s.noLinger.Load() {
		d.mu.Unlock()
		p.stopDescendants()
		return
	}
	d.lingering[p] = struct{}{}
	d.mu.Unlock()
	base := time.Now()
	if at := s.disconnectedAt.Load(); at != 0 {
		base = time.Unix(0, at)
	}
	wait := time.Until(base.Add(d.timeouts.stop))
	go func() {
		t := time.NewTimer(wait)
		defer t.Stop()
		select {
		case <-t.C:
			p.stopDescendants()
		case <-p.guardDone:
		}
		d.mu.Lock()
		delete(d.lingering, p)
		d.mu.Unlock()
	}()
}

// stopLingeringLocked は、利用者が次のデバッグを始めるか、始め直すか、拡張機能が終わるときに、前のデバッグの見張りが残している
// 子孫をすぐ止めさせる（#677）。今のセッションには noLinger を立て、アダプターが終わったらすぐ止めさせる。
// 次のデバッグと、ポートやファイルを取り合わないためである。mu を持って呼ぶ。
//
// restarted は、restart の request で始め直し、次の実行でも同じアダプターを使い続けるセッションである（無ければ nil）。noLinger を立てない。
// 立てると、アダプターが終わるときに、次の実行の対象が置いていった子孫まで、すぐ止めることになる（#1154）。
// 前の実行の対象が置いていった子孫も、このアダプターが動いている間は止めない（#1216）。
func (d *debugger) stopLingeringLocked(restarted *session) {
	for _, s := range d.sessions {
		if s != restarted {
			s.noLinger.Store(true)
		}
	}
	for p := range d.lingering {
		p.stopDescendants()
	}
	clear(d.lingering)
}

// sessionEnded は、s の後始末の最後に呼ぶ。s を動いているセッションから外し、s の実行位置の印を消す。
// ほかのセッションが残れば、ほかのセッションの実行位置の印とブレークポイントの印は消さず、ブレークポイントの検証の印を、
// 残ったセッションの応答で決め直す（FR-285）。今のセッションが s なら、止まっているセッション、親、最初のセッションの順に選び直す。
// すべてのセッションが終わったら、ブレークポイントを未検証に戻し、利用者に知らせる。
// abnormal は、利用者の debug.terminate でも terminated の event でもなく、デバッグアダプターが終わったことを表す。
// quiet は、開始に失敗して既に知らせたので、終わりを知らせないことを表す。
//
// req: FR-31, FR-285
func (d *debugger) sessionEnded(s *session, abnormal, quiet bool) {
	d.mu.Lock()
	i := slices.Index(d.sessions, s)
	if i < 0 {
		d.mu.Unlock()
		return
	}
	d.sessions = slices.Delete(d.sessions, i, i+1)
	if p := s.parent; p != nil {
		if j := slices.Index(p.children, s); j >= 0 {
			p.children = slices.Delete(p.children, j, j+1)
		}
	}
	s.configured = false
	lateFailure := s.lateFailure
	prevExec := s.exec
	s.exec = nil
	for _, res := range d.bpRes {
		delete(res, s)
	}
	last := len(d.sessions) == 0
	if last {
		clear(d.bpRes)
		for path, bps := range d.bps {
			for i := range bps {
				bps[i].state = bpPending
			}
			d.gens[path]++
		}
		for path := range d.buffers {
			d.publishLocked(path)
		}
	} else {
		for path := range d.bps {
			d.mergeBreakpointsLocked(path)
		}
		if prevExec != nil {
			d.publishLocked(prevExec.path)
		}
	}
	selChanged := false
	if d.cur == s {
		d.cur = d.pickCurrentLocked(s)
		selChanged = true
	}
	sel := d.selectionLocked()
	restart := last && s.parent == nil && d.restartPending && d.last != nil
	// 後始末を待っていた次のデバッグ（#677）は、最後のセッションが終わったら始める。debug.restart で始め直すなら、そちらを採る。
	var next *afterEndJob
	if last {
		d.restartPending = false
		next = d.afterEnd
		d.afterEnd = nil
	}
	d.pane.markDirty(secThreads, secScopes, secWatches, secExceptions, secConsole)
	// 後始末の間の debug.continue で始めた準備（構成の一覧など）がまだ途中なら、次のデバッグを始めるか、利用者が一覧をやめるまで
	// 閉じない（#677。やめたら prepareAndStart が閉じる）。
	preparingNext := d.preparing != nil && d.preparing.afterCleanup
	if last && !restart && next == nil && !preparingNext && d.settings.ui.autoClose {
		// すべてのセッションが終わったら閉じる（FR-277）。debug.restart で始め直すときと、後始末を待っていた次のデバッグを
		// 始めるとき（#677）は閉じない。
		d.pane.requestClose()
	}
	// 再生中の操作が停止を待っていれば、止まらずに終わったので、カーソルを動かさずに応答させる。
	// 開始に失敗したか、デバッグアダプターが異常終了したなら失敗にして、再生を止める（FR-19）。
	// 待っているのが s でなければ（親のセッションの操作で、子のセッションが終わった）、待たせ続ける。
	// debug.restart で始め直すときは、始め直した後の停止まで待たせる。
	var w *waiter
	switch {
	case restart:
	case d.waitScope == s || last:
		w = d.takeStopWaiterLocked()
	}
	d.mu.Unlock()
	if selChanged {
		d.notifySelect(sel)
	}
	w.resolve(ext.ProviderInvokeResult{OK: !quiet && !abnormal})
	// 後から届いた失敗（dlv の restart のビルドの失敗）は、終わりの知らせに添える。アダプターは失敗の応答の後に terminated を送るので、
	// 失敗の知らせだけを出すと、すぐ後の終わりの知らせで上書きされて読めない（PR #414 の再レビューの推奨 B）。
	suffix := ""
	if lateFailure != "" {
		suffix = "（" + lateFailure + "）"
	}
	switch {
	case s.parent != nil && abnormal:
		d.showError(fmt.Sprintf("子のセッション %s のデバッグアダプターが異常終了した%s", s.label(), suffix))
	case s.parent != nil && suffix != "":
		d.showError(fmt.Sprintf("子のセッション %s が終わった%s", s.label(), suffix))
	case s.parent != nil:
		d.logf("session %d: child session %q ended", s.id, s.label())
	case quiet:
	case abnormal:
		d.showError("デバッグアダプターが異常終了した" + suffix)
	case suffix != "":
		d.showError("デバッグを終了した" + s.exitCodeText() + suffix)
	default:
		// 後始末を早めたので、exited の知らせ（終了コード）はすぐこの知らせで上書きされる。終了コードを添えて 1 行で読めるようにする
		// （#677。PR #701 の再レビューの推奨 1）。
		d.showInfo("デバッグを終了した" + s.exitCodeText())
	}
	switch {
	case next != nil && restart:
		d.endAfterEnd(next, "")
	case next != nil:
		d.startAfterEnd(next)
	}
	if restart {
		// debug.restart で止めたので、前回の構成で始め直す。失敗は startLocked が知らせる。
		d.mu.Lock()
		if res, _ := d.startLocked(d.last, false); !res.OK {
			d.takeStopWaiterLocked().resolve(ext.ProviderInvokeResult{OK: false})
		}
		d.mu.Unlock()
	}
}
