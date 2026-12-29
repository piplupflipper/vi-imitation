package main

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
)

// この節は、デバッグ対象の停止の記録と、止まった位置の表示である。

// execPoint は、デバッグ対象が止まった位置である。
type execPoint struct {
	path string
	line int
}

// stopState は、セッション 1 つの、停止と、スレッドとフレームの選択と、それを区画に出す時点の状態である。
// session が値で持ち、debugger.mu で守る。debugger と session への参照は持たない。零値は、まだ一度も止まっておらず、何も選んでいない状態である。
//
// 1 回の停止を表示する間だけの値は stopInfo に、実行位置の印にする位置は session の exec にある。
type stopState struct {
	// halted は、デバッグ対象が止まっている（stopped の後、続行かステップ実行か continued の前）ことを表す。
	halted bool
	// thread は、選んでいるスレッド（続行、ステップ実行、一時停止の送り先）の ID である。止まったときは止まったスレッドにし、
	// スレッドの区画の s で選び直す（FR-303）。hasThread が false なら未知。
	// vscode-js-debug はスレッドの ID に 0 を使うので、0 を未知の印にしない（2026-11-25 に確かめた）。
	thread    int
	hasThread bool
	// picked は、利用者がスレッドの区画の s で選んだスレッドである（FR-512）。停止で別のスレッドに替わったことを知らせたら nil に戻す
	// （noticeSwitchedStop）。知らせるまで残すので、停止を表示する前に続行しても、次の停止で知らせる。
	picked *threadPick
	// reselected は、最後に止まった後に、利用者がこのセッションのスレッドかフレームか、このセッションを選び直したことを表す（debugger.choose）。
	reselected bool
	// stoppedThread は、止まった理由のあるスレッド（stopped の event の threadId。省かれたら threads の最初のスレッド）である。
	// 選び直しでは変えない（スレッドの区画の「止まっている」の印。nvim-dap の stopped_thread_id）。hasStoppedThread が false なら未知。
	stoppedThread    int
	hasStoppedThread bool
	// frame は、選んでいるフレーム（スコープの区画が出すフレーム）の ID である。止まったときは止まったスレッドの先頭のフレームにし、
	// スレッドの区画のフレームの <CR> で選び直す。フレームを選び直しても、thread（操作の送り先）は変えない（nvim-dap の _frame_set と同じ）。
	// hasFrame が false なら未知。
	frame    int
	hasFrame bool
	// resumedAt は、最後に動き出した（続行、ステップ実行、restart を送った、continued の event を受けた）時刻である。
	// ペインは、動き出してから runningShowDelay の間は、区画を「動いている」に作り直さない（pane.refresh）。
	resumedAt time.Time
	// shownAt は、最後に止まった位置を出し始めた（showStopped、stoppedWithoutSource）時刻である。続けて打っている（burst）ときは、
	// ペインは、そこから settleDelay の間は区画を読み始めない（pane.refresh）。その間に次のステップ実行か続行が来れば、その停止の区画は読まない。
	shownAt time.Time
	// burst は、最後の続行かステップ実行を、その前の続行かステップ実行から burstWindow の内に送った（続けて打っている）ことを表す。
	burst bool
	// stopGen は、止まった位置を出し終える前（markStopped の後、showStopped か stoppedWithoutSource の前）の世代である。
	// 0 なら出し終えた。世代が進めば（続けた、選び直した）意味を失う。ペインは、この間は区画を読まない（stopping）。
	stopGen uint64
}

// stopInfo は、1 回の停止（stopped の event）を表示するための値である。event を処理する goroutine だけが触る。
type stopInfo struct {
	// gen は、止まったときの s の世代である。表示する前に選び直されたら、renewStop が今の世代にする。
	gen uint64
	// focus は、止まった位置へカーソルを移すかである。
	focus bool
	// thread は、止まったスレッドである。hasThread が false なら未知。
	thread    int
	hasThread bool
	// reason は、stopped の reason である。
	reason string
	// pos は、停止の知らせに出す位置（": " で始まる）である。ソースの位置が分からなければ空。
	pos string
	// unnoticed は、停止を表示したが、知らせをまだ出していないことを表す（送り先のスレッドが替わったので、noticeSwitchedStop が、
	// スレッドの名前を読んでから出す）。
	unnoticed bool
	// switched は、送り先のスレッドが替わったことの文（"。" で始まる）である。知らせに添えなければ空。
	switched string
}

// markStopped は、s が reason で止まった（stopped の event）ことを記録する。止まったスレッド tid（nil は未知）を選び、
// フレームの選択を外し、世代を進めて、その停止を返す（FR-285、FR-287、FR-512）。下の条件のときだけ s を今のセッションにする。
//
// s を今のセッションにするのは、今のセッションが無いか、s か、止まっていないときだけである（nvim-dap（コミット
// cfa2d58f4537aca6ca83e2de1a0d9f1491121264）の lua/dap.lua の listeners.after.event_stopped['dap.sessions'] と同じ）。
// 今のセッションが止まっていれば、利用者がそのセッションを調べている途中なので、今のセッションを替えず、カーソルも移さない。
// 再生中（sync）の操作が別のセッションの停止を待っているとき（s が待っているセッションの子孫でないとき）も、替えない
// （カーソルが動くと本体が再生を止め、再生の次の操作が別のセッションへ届くため）。
// 返す stopInfo の focus は、s を今のセッションにしたか（止まった位置へカーソルを移すか）である。
//
// req: FR-285, FR-512
func (d *debugger) markStopped(s *session, tid *int, reason string) *stopInfo {
	d.mu.Lock()
	st := &stopInfo{reason: reason, hasThread: tid != nil}
	s.stopState.halted, s.stopState.reselected = true, false
	s.stopState.thread, s.stopState.hasThread, s.stopState.frame, s.stopState.hasFrame = 0, tid != nil, 0, false
	if tid != nil {
		s.stopState.thread, st.thread = *tid, *tid
	}
	s.stopState.stoppedThread, s.stopState.hasStoppedThread = s.stopState.thread, s.stopState.hasThread
	// ペインの区画の作り直しの印は、ここでは付けない。付けると、ペインの読み込み（threads、stackTrace、scopes、variables）が、
	// 止まった位置を出すための stackTrace より先にアダプターへ届き、カーソルの移動が遅れる（PR #423 のレビューの必須 1）。
	// 印は、止まった位置を出し終えた後（showStopped と stoppedWithoutSource）で付ける。
	st.gen = s.gen.Add(1)
	s.stopState.stopGen = st.gen
	cur := d.cur
	focus := cur == nil || cur == s || !slices.Contains(d.sessions, cur) || !cur.stopState.halted
	if focus && d.stopWaiter != nil && !d.inScopeLocked(s) {
		focus = false
	}
	focus = focus && slices.Contains(d.sessions, s)
	if focus {
		d.cur = s
	}
	sel := d.selectionLocked()
	d.mu.Unlock()
	if focus {
		d.notifySelect(sel)
	}
	st.focus = focus
	return st
}

// resolveStopThread は、stopped の event に threadId が無かった停止 st の、止まったスレッドを tid に決める。
// known が false（threads も失敗した）なら、未知のままにする。止まった後に利用者がスレッドを選んでいれば、その選択を保つ。
//
// req: FR-512
func (d *debugger) resolveStopThread(s *session, st *stopInfo, tid int, known bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !known {
		return
	}
	st.thread, st.hasThread = tid, true
	if !s.stopState.halted {
		return
	}
	s.stopState.stoppedThread, s.stopState.hasStoppedThread = tid, true
	if !s.stopState.hasThread {
		s.stopState.thread, s.stopState.hasThread = tid, true
	}
}

// switchedLocked は、停止 st で、続行とステップ実行の送り先が、利用者が選んだスレッド（s.stopState.picked）から止まったスレッドに
// 替わったままかを返す。s が今のセッションでなければ、送り先は今のセッションのスレッドなので、false を返す。mu を持って呼ぶ。
//
// req: FR-512
func (d *debugger) switchedLocked(s *session, st *stopInfo) bool {
	return d.cur == s && s.stopState.picked != nil && s.stopState.picked.id != st.thread &&
		st.hasThread && s.stopState.hasThread && s.stopState.thread == st.thread
}

// renewStop は、表示する前に s の世代が進んだ停止 st を、今の世代で表示し直せるようにする。s が動き出したか終わりかけていれば、
// 何もせずに false を返す。stopped の event は順に処理するので、表示する前に s が別の停止に替わることは無い。
//
// 利用者が選び直していたら、カーソルを移さないことにする。移すと、利用者が選んだフレームのソースの表示を置き換えるからである。
// 一時停止を送っただけなら（世代は進む）、カーソルを移す。
//
// req: FR-512
func (d *debugger) renewStop(s *session, st *stopInfo) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !s.stopState.halted || s.ending.Load() || !slices.Contains(d.sessions, s) {
		return false
	}
	st.gen = s.gen.Load()
	s.stopState.stopGen = st.gen
	st.focus = st.focus && !s.stopState.reselected
	return true
}

// continued は、s の continued の event を処理する。s の実行位置の印を消し、世代を進める（FR-287）。
func (d *debugger) continued(s *session) {
	d.mu.Lock()
	if s.stopState.halted {
		s.stopState.resumedAt = time.Now()
	}
	s.stopState.halted = false
	s.gen.Add(1)
	d.pane.markDirty(secThreads, secScopes, secWatches)
	d.mu.Unlock()
	d.clearExecution(s)
}

// showStopped は、デバッグ対象が path の line 行（DAP の列は column）で止まったことを表示する（基本設計 6.4）。
// editor/open でカーソルを移し、sign/set で実行位置の印を付け、message/show で止まった理由を知らせる。
// session の event の goroutine から呼ぶ。
//
// 再生中（sync）の操作がこの停止を待っていれば（stopWaiter）、editor/open を送らずに、止まった位置をその操作の応答の open で返す。
// 本体は応答を待つ間も editor/open を処理するが、送ると待つ間にカーソルが移り、本体が再生の続きで操作を実行し直すときに
// カーソルが変わったとみなして再生を止める（基本設計 5.4、6 章の冒頭、6.4）。
//
// 実行位置の印はセッションごとに持ち（FR-285）、選んでいるフレームを先頭のフレーム frame にする。止まった後に利用者が別のスレッドか
// フレームを選んでいれば、その選択を保つ（FR-512）。
// ここまでに世代が st.gen から進んでいれば（続けた、選び直した）、何も表示せずに false を返す（FR-287）。
// 再生中の操作は、待っているセッション（とその子孫）の停止でだけ応答する（waitStopLocked）。
// st.focus が false（今のセッションにしなかった、選び直した。markStopped と renewStop）で、再生中の操作も待っていなければ、
// 印とメッセージだけにし、カーソルを移さない。止まった後に利用者がほかのセッションを選んだとき（d.cur が s でない）も、移さない。
//
// 送り先のスレッドが替わったことを添える停止では、メッセージを出さずに st.unnoticed を立てる。呼び出し元が、この後に
// noticeSwitchedStop で出す。
//
// req: FR-31, FR-19, FR-285, FR-287, FR-512
func (d *debugger) showStopped(ctx context.Context, s *session, st *stopInfo, frame int, path string, line, column int) bool {
	reason := st.reason
	d.mu.Lock()
	if s.gen.Load() != st.gen || !slices.Contains(d.sessions, s) {
		d.mu.Unlock()
		d.logf("session %d: stop at %s:%d is no longer current; dropped", s.id, path, line+1)
		return false
	}
	s.exec = &execPoint{path: path, line: line}
	if !s.stopState.hasFrame && s.stopState.thread == st.thread {
		s.stopState.frame, s.stopState.hasFrame = frame, true
	}
	s.stopState.stopGen = 0
	s.stopState.shownAt = time.Now()
	// ペインの区画は、止まった位置への移動（editor/open か再生の応答）を済ませた後に作り直す（markStopped の doc）。
	defer d.pane.markDirty(secThreads, secScopes, secWatches)
	d.publishLocked(path)
	w := d.takeStopWaiterForLocked(s)
	buf, opened := d.buffers[path]
	st.pos = fmt.Sprintf(": %s:%d", path, line+1)
	text := d.stopNoticeLocked(s, st, w)
	isCur := d.cur == s
	sel := d.selectionLocked()
	d.mu.Unlock()
	if isCur {
		d.notifySelect(sel)
	}
	if text != "" {
		d.showInfo(text)
	}
	if (!st.focus || !isCur) && w == nil {
		// 今のセッションでないセッションが止まった（markStopped）か、利用者が選び直した（renewStop と、ほかのセッションの選択）。
		// 印とメッセージだけにし、カーソルは移さない。
		return true
	}
	if w != nil {
		if !replayStopReason(reason) {
			// 記録したときと違う止まり方なので、再生を止める（仮。基本設計 6 章の冒頭）。止まった位置へは下で editor/open で移る。
			w.resolve(ext.ProviderInvokeResult{OK: false})
			d.showError(fmt.Sprintf("再生の途中でデバッグ対象が止まった（%s）ので、再生を止めた", reason))
		} else if w.resolve(ext.ProviderInvokeResult{OK: true, Open: d.stopOpen(ctx, path, line, column, buf, opened)}) {
			return true
		}
		// 本体が待つのをやめた後に止まったなら、再生中でないときと同じく editor/open で移る。
	}

	res, err := d.srv.OpenEditor(ctx, ext.EditorOpenParams{Path: path, Focus: true})
	if err != nil {
		d.logf("editor/open %s: %v", path, err)
		return true
	}
	// 本体は応答より先に buffer/open を送るが、複製ができるのはループがそれを処理した後である（ext.EditorOpenParams）。
	b, err := d.srv.WaitBuffer(ctx, res.Buffer, res.Version)
	if err != nil {
		d.logf("wait buffer %d: %v", res.Buffer, err)
		return true
	}
	// 複製ができたので、印を送り直す（onBufferOpen で送っているが、開いていなかったファイルでは exec を置く前のことがある）。
	d.mu.Lock()
	if s.exec != nil && s.exec.path == path {
		line = s.exec.line
		d.publishLocked(path)
	}
	d.mu.Unlock()
	line = min(line, b.LineCount()-1)
	pos := ext.Position{Line: line, Byte: utf16ColumnToByte(b.Line(line), column, linesStartAt1)}
	id, version := b.ID(), b.Version()
	if _, err := d.srv.OpenEditor(ctx, ext.EditorOpenParams{Buffer: &id, Position: &pos, Version: &version, Focus: true}); err != nil {
		d.logf("editor/open buffer %d: %v", id, err)
	}
	return true
}

// stopNoticeLocked は、停止 st の知らせの文を返す。送り先のスレッドが替わったことを添える停止なら、空を返して st.unnoticed を立てる
// （noticeSwitchedStop が、スレッドの名前を読んでから出す）。mu を持って呼ぶ。
//
// w は、この停止を待っていた再生中の操作である（無ければ nil）。再生を止める停止では、すぐ後に出す再生の失敗の知らせを上書きしないよう、
// 替わったことを添えずに文を返す。s.stopState.picked は残るので、次の停止で知らせる。
func (d *debugger) stopNoticeLocked(s *session, st *stopInfo, w *waiter) string {
	if d.switchedLocked(s, st) && (w == nil || replayStopReason(st.reason)) {
		st.unnoticed = true
		return ""
	}
	return d.stoppedTextLocked(s, st)
}

// stoppedTextLocked は、止まったことの知らせの文を作る。セッションが 2 つ以上あればセッションの名前を添え、
// 続行かステップ実行をこのセッションへ替えて送った後（redirected。ここで false に戻す）なら、そのことも添える
// （替えたことの知らせが、すぐ後のこの知らせで上書きされて読めないため。PR #414 の再レビューの推奨 B）。
// 送り先のスレッドが替わったこと（st.switched）は、位置の後ろに置く。メッセージの行は右の端で切れるので、位置を先に読めるようにする。
// mu を持って呼ぶ。
func (d *debugger) stoppedTextLocked(s *session, st *stopInfo) string {
	text := "停止した（" + st.reason
	if s.redirected || len(d.sessions) > 1 {
		text += "、" + s.label()
	}
	if s.redirected {
		text += "。今のセッションが動いていたので、このセッションへ送った"
		s.redirected = false
	}
	return text + "）" + st.pos + st.switched
}

// stopOpen は、再生中の操作の応答で返す、止まった位置へのカーソルの移動を作る。
// path のバッファを開いていれば（opened）、複製の行から DAP の列をバイトの位置にし、バッファの番号とバージョン番号で指す。
// 開いていなければ、パスと行の先頭で指す（本体が開いてから移る）。
func (d *debugger) stopOpen(ctx context.Context, path string, line, column int, buf bufState, opened bool) *ext.EditorOpenParams {
	if opened {
		// 本体は応答を待つ間、再生した client のキーを処理しないので、ふつうは複製は buf.version に既にある。
		b, err := d.srv.WaitBuffer(ctx, buf.id, buf.version)
		switch {
		case err != nil:
			d.logf("wait buffer %d: %v", buf.id, err)
		case b.LineCount() > 0:
			line = min(line, b.LineCount()-1)
			pos := ext.Position{Line: line, Byte: utf16ColumnToByte(b.Line(line), column, linesStartAt1)}
			id, version := b.ID(), b.Version()
			return &ext.EditorOpenParams{Buffer: &id, Position: &pos, Version: &version, Focus: true}
		}
	}
	// 開いていないファイルは、本体が開く前なので、ファイルの中身から列をバイトの位置にする。読めなければ行の先頭にする。
	pos := ext.Position{Line: line}
	if data, err := os.ReadFile(path); err == nil {
		ls := strings.Split(string(data), "\n")
		if line < len(ls) {
			pos.Byte = utf16ColumnToByte(strings.TrimSuffix(ls[line], "\r"), column, linesStartAt1)
		}
	}
	return &ext.EditorOpenParams{Path: path, Position: &pos, Focus: true}
}

// replayStopReasons は、再生中の続行、ステップ実行、開始、一時停止が待つ停止の理由（DAP の stopped の reason）である（仮）。
// 記録したときと同じく、ブレークポイントかステップ実行か一時停止で止まったものとして再生を続ける。
// それ以外（exception、goto など。delve の panic は exception）は、記録したときと違う止まり方として再生を止める（#217 のレビュー）。
var replayStopReasons = []string{"step", "breakpoint", "function breakpoint", "data breakpoint", "instruction breakpoint", "pause", "entry"}

// replayStopReason は、reason が再生を続けてよい停止の理由かを返す。
func replayStopReason(reason string) bool { return slices.Contains(replayStopReasons, reason) }

// stoppedWithoutSource は、止まった位置（ソースのパス）が分からない停止を知らせる。
// 再生中の操作がこの停止を待っていれば、カーソルを動かさずに成功を返す。
// ただし、記録したときと違う止まり方（replayStopReason が false。例外など）なら、showStopped と同じく失敗を返して再生を止める（#224）。
//
// ここまでに世代が st.gen から進んでいれば、何もせずに false を返す（FR-287）。
//
// req: FR-19, FR-512
func (d *debugger) stoppedWithoutSource(s *session, st *stopInfo) bool {
	d.mu.Lock()
	if s.gen.Load() != st.gen {
		d.mu.Unlock()
		return false
	}
	s.stopState.stopGen = 0
	s.stopState.shownAt = time.Now()
	defer d.pane.markDirty(secThreads, secScopes, secWatches)
	w := d.takeStopWaiterForLocked(s)
	text := d.stopNoticeLocked(s, st, w)
	d.mu.Unlock()
	if text != "" {
		d.showInfo(text)
	}
	if w == nil {
		return true
	}
	if !replayStopReason(st.reason) {
		w.resolve(ext.ProviderInvokeResult{OK: false})
		d.showError(fmt.Sprintf("再生の途中でデバッグ対象が止まった（%s）ので、再生を止めた", st.reason))
		return true
	}
	w.resolve(ext.ProviderInvokeResult{OK: true})
	return true
}

// clearExecution は、s の実行位置の印を消し、消す前の位置を返す（基本設計 6.4 の continued と terminated）。
// ほかのセッションの印は消さない（FR-285）。
func (d *debugger) clearExecution(s *session) *execPoint {
	d.mu.Lock()
	defer d.mu.Unlock()
	prev := s.exec
	if prev != nil {
		s.exec = nil
		d.publishLocked(prev.path)
	}
	return prev
}

// restoreExecution は、clearExecution で消した s の位置を戻す。その後に別の位置で止まっていれば何もしない。
func (d *debugger) restoreExecution(s *session, prev *execPoint) {
	if prev == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if s.exec == nil && slices.Contains(d.sessions, s) {
		s.exec = prev
		d.publishLocked(prev.path)
	}
}
