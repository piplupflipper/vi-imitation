package main

import (
	"context"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/ext/server"
)

// この節は、前のデバッグの後始末を待ってから、次のデバッグを始める処理である（#677）。

// afterEndJob は、前のデバッグの後始末を待ってから始める次のデバッグである（#677。基本設計 6.4 の「終わりかけのセッション」）。
type afterEndJob struct {
	// spec は、値を決め終えた構成とアダプターの起動の方法である。
	spec *runSpec
	// w は、再生中（sync）に頼まれたときの応答の受け口である。始めた後は、始めたデバッグの最初の停止か終わりで結果を届ける
	// （startAfterEnd）。再生中でなければ nil。
	w *waiter
	// shown は、待つ間の進み具合の始め（ProgressBegin）を送ったことを表す（watchAfterEnd）。debugger.mu で守る。
	// afterEnd から外した後は変わらないので、外した側は mu を持たずに読んでよい。
	shown bool
}

// afterEndToken は、後始末を待つ間の進み具合（progress/report。FR-178）の識別子である。
const afterEndToken = "dap.afterEnd"

// afterEndProgressDelay は、後始末を待ち始めてから進み具合を出すまでの時間である（#677。値は仮）。
// 後始末を早める（session.hurry）と、debugpy の待ちは 1 秒に満たないので、進み具合が一瞬出て消えるだけにならないよう、
// これより短い待ちでは出さない。
const afterEndProgressDelay = 500 * time.Millisecond

// allEndingLocked は、セッションがあり、そのすべてが終わりかけ（ending）かを返す。mu を持って呼ぶ。
func (d *debugger) allEndingLocked() bool {
	if len(d.sessions) == 0 {
		return false
	}
	for _, s := range d.sessions {
		if !s.ending.Load() {
			return false
		}
	}
	return true
}

// startAfterCleanup は、すべてのセッションが終わりかけの間の debug.continue を処理する（#677。基本設計 6.4 の「後始末の間のデバッグの開始」）。
// デバッグ対象は終わっているので、前のデバッグの後始末を timeouts.stop まで待たずに早め（session.hurry）、
// 後始末の終わり（最後のセッションの sessionEnded）の後に、次のデバッグを 1 回で始める。
//
// 再生中でなければ、待つ前に、デバッグを始めていないときと同じく構成を選んで値を決める（start。一覧と問いは待つ間に出る）。
// 決め終えた時点でまだ後始末の途中なら、afterEnd に置く（prepareAndStart）。待ちが afterEndProgressDelay を超えたら、
// 進み具合（FR-178）を出す（watchAfterEndLocked）。
// 再生中（sync）なら、前回の構成で始め、始めたデバッグ対象が最初に止まるか終わるまで応答を遅らせる（start の再生中と同じ）。
//
// 既に待っているなら、重ねて始めずに知らせる。debug.restart で始め直している途中なら断る。
// やめるのは debug.terminate（stop）か、再生中の <C-c>（asyncProvider の dropAfterEnd）である。
// 待つのは Server のループの外である（応答を先に返すか、waiter で遅らせる）。
//
// req: FR-440
func (d *debugger) startAfterCleanup(b *server.Buffer, p *ext.ProviderInvokeParams) (ext.ProviderInvokeResult, *waiter) {
	d.mu.Lock()
	switch {
	case !d.allEndingLocked():
		// 確かめた後に後始末が終わったか、セッションが動き直した。呼び直して、そのときの状態で決める。
		d.mu.Unlock()
		return d.continueOrStart(context.Background(), b, p)
	case d.afterEnd != nil && !p.Sync:
		d.mu.Unlock()
		d.showInfo("前のデバッグの後始末を待っている。終わったら次のデバッグを始める（やめるときは debug.terminate）")
		return ok()
	case d.afterEnd != nil, d.preparing != nil:
		d.mu.Unlock()
		return d.fail("前のデバッグの後始末を待っている（やめるときは debug.terminate）")
	case d.restartPending:
		d.mu.Unlock()
		return d.fail("デバッグを始め直している途中")
	}
	if p.Sync && d.last == nil {
		d.mu.Unlock()
		return d.fail("再生の中では構成を選べない（前回のデバッグが無い）")
	}
	// デバッグ対象は終わっているので、アダプターの後始末を timeouts.stop まで待たずに早める（session.hurry）。
	for _, s := range d.sessions {
		s.hurry()
	}
	// 前のデバッグの対象が置いていった子孫は、次のデバッグと取り合わないよう、残さずに止める（#677）。
	d.stopLingeringLocked()
	if p.Sync {
		job := &afterEndJob{spec: d.last, w: newWaiter()}
		d.afterEnd = job
		d.watchAfterEndLocked(job)
		d.mu.Unlock()
		return ext.ProviderInvokeResult{}, job.w
	}
	inv := newInvocation(b, p)
	ctx, cancel := context.WithCancel(context.Background())
	job := &prepJob{cancel: cancel, afterCleanup: true}
	d.preparing = job
	d.mu.Unlock()
	go d.prepareAndStart(ctx, job, inv)
	return ok()
}

// reportAfterEnd は、後始末を待つ間の進み具合（FR-178）を知らせる。kind が ProgressEnd のときだけ failed を読む。
func (d *debugger) reportAfterEnd(kind ext.ProgressKind, failed bool) {
	p := ext.ProgressReportParams{Token: afterEndToken, Kind: kind}
	switch kind {
	case ext.ProgressBegin:
		p.Title = "前のデバッグの後始末を待っています"
	case ext.ProgressEnd:
		p.Failed = failed
	case ext.ProgressReport:
	}
	if err := d.srv.ReportProgress(p); err != nil {
		d.logf("progress/report: %v", err)
	}
}

// watchAfterEndLocked は、job を待ち始めてから afterEndProgressDelay が過ぎてもまだ待っていれば、進み具合の始めを送る。
// 始めは mu を持ったまま送るので、afterEnd から外した側が送る終わりより先に届く。mu を持って呼ぶ。
func (d *debugger) watchAfterEndLocked(job *afterEndJob) {
	time.AfterFunc(afterEndProgressDelay, func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		if d.afterEnd != job || job.shown {
			return
		}
		job.shown = true
		d.reportAfterEnd(ext.ProgressBegin, false)
	})
}

// endAfterEnd は、後始末を待っていた次のデバッグ job を始めずに終える。進み具合を出していれば失敗で終え、再生中の応答を失敗にし、
// msg が空でなければ知らせる。job が nil なら何もしない。job を afterEnd から外した後に、mu を持たずに呼ぶ。
func (d *debugger) endAfterEnd(job *afterEndJob, msg string) {
	if job == nil {
		return
	}
	if job.shown {
		d.reportAfterEnd(ext.ProgressEnd, true)
	}
	job.w.resolve(ext.ProviderInvokeResult{OK: false})
	if msg != "" {
		d.showInfo(msg)
	}
}

// dropAfterEnd は、後始末を待っている次のデバッグが、再生中に頼まれて w で応答を待たせているものなら、始めずに終える。
// 本体が待つのをやめた（再生中の <C-c> か期限切れの $/cancel）ときに呼ぶ。
func (d *debugger) dropAfterEnd(w *waiter) {
	d.mu.Lock()
	job := d.afterEnd
	if job == nil || job.w != w {
		d.mu.Unlock()
		return
	}
	d.afterEnd = nil
	d.mu.Unlock()
	d.endAfterEnd(job, "次のデバッグの開始をやめた")
}

// startAfterEnd は、前のデバッグの後始末が終わった（最後のセッションの sessionEnded）後に、待っていた次のデバッグ job を始める。
// 再生中に頼まれたものなら、job.w を、始めたデバッグの最初の停止か終わりで結果を届ける waiter として置く
// （debug.restart の再生中と同じく、startLocked が始めたセッションとその子孫の停止を待たせる）。
// 始められなければ（startLocked が知らせる）、再生中の応答を失敗にする。mu を持たずに呼ぶ。
func (d *debugger) startAfterEnd(job *afterEndJob) {
	if job.shown {
		d.reportAfterEnd(ext.ProgressEnd, false)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if job.w != nil {
		d.stopWaiter.resolve(ext.ProviderInvokeResult{OK: false})
		d.stopWaiter, d.waitScope, d.waitTree = job.w, nil, true
	}
	if res, _ := d.startLocked(job.spec, false); !res.OK && job.w != nil && d.stopWaiter == job.w {
		d.takeStopWaiterLocked().resolve(ext.ProviderInvokeResult{OK: false})
	}
}
