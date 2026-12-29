package main

import "slices"

// この節は、動いているセッションの一覧と、今のセッション、スレッド、フレームの選択である。

// selection は、今のセッションと、そのセッションの選んでいるスレッドとフレームである（基本設計 6.4 の「セッションと状態の分離」）。
// 後の issue のデバッグのペイン（スレッドとスタックの木、スコープ、ウォッチ式、REPL）は、これを引いて表示を作る。
type selection struct {
	// session は、今のセッションである。デバッグ中でなければ nil。
	session *session
	// thread は、選んでいるスレッドの ID である。hasThread が false なら未知。
	thread    int
	hasThread bool
	// frame は、選んでいるフレームの ID である。hasFrame が false なら未知。
	frame    int
	hasFrame bool
}

// rootLocked は、最上位のセッションを返す。デバッグ中でなければ nil。mu を持って呼ぶ。
func (d *debugger) rootLocked() *session {
	for _, s := range d.sessions {
		if s.parent == nil {
			return s
		}
	}
	return nil
}

// addSessionLocked は、s に番号を振り、動いているセッションに足す。子のセッションは親の children にも足す。
// 今のセッションが無ければ、s を今のセッションにする。mu を持って呼ぶ。
//
// 最上位のセッションなら、前のデバッグのセッションの出力の写しを捨てる（次にデバッグを始めるまで読める。FR-291）。
func (d *debugger) addSessionLocked(s *session) {
	d.nextID++
	s.id = d.nextID
	d.sessions = append(d.sessions, s)
	if s.parent == nil {
		for _, old := range d.outLogs {
			old.output.Detach()
		}
		d.outLogs = nil
	}
	d.outLogs = append(d.outLogs, s)
	d.pane.markDirty(secThreads, secScopes, secWatches, secExceptions, secConsole)
	if s.parent != nil {
		s.parent.children = append(s.parent.children, s)
	}
	if d.cur == nil {
		d.cur = s
	}
}

// selectionLocked は、今の選択を返す。mu を持って呼ぶ。
func (d *debugger) selectionLocked() selection {
	if d.cur == nil {
		return selection{}
	}
	s := d.cur
	return selection{session: s, thread: s.stopState.thread, hasThread: s.stopState.hasThread, frame: s.stopState.frame, hasFrame: s.stopState.hasFrame}
}

// currentSelection は、今のセッションと、その選んでいるスレッドとフレームを返す（後の issue のデバッグのペインが引く）。
func (d *debugger) currentSelection() selection {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.selectionLocked()
}

// notifySelect は、選択が変わったことを onSelect へ知らせる。mu を持たずに呼ぶ。
func (d *debugger) notifySelect(sel selection) {
	d.mu.Lock()
	f := d.onSelect
	d.mu.Unlock()
	if f != nil {
		f(sel)
	}
}

// selectSession は、s を今のセッションにする（後の issue のスレッドの区画でセッションを選んだとき）。s の世代を進める（FR-287）。
// s が動いていなければ false を返す。
//
// req: FR-287
func (d *debugger) selectSession(s *session) bool {
	return d.choose(s, func() {})
}

// selectThread は、s を今のセッションにし、そのスレッド thread を選び（続行、ステップ実行、一時停止の送り先にする）、
// フレームの選択を外す（スレッドの区画の s で選んだとき。FR-303）。s の世代を進めるので、それより前に送った stackTrace などの応答は捨てる（FR-287）。
// s が動いていなければ false を返す。name は、選んだときのスレッドの名前で、停止で別のスレッドに替わったときの知らせに使う（FR-512）。
//
// req: FR-287
func (d *debugger) selectThread(s *session, thread int, name string) bool {
	return d.choose(s, func() {
		s.stopState.thread, s.stopState.hasThread, s.stopState.frame, s.stopState.hasFrame = thread, true, 0, false
		s.stopState.picked = &threadPick{id: thread, name: name}
	})
}

// selectThreadFrame は、selectThread と同じく s のスレッド thread を選び、フレーム frame も選ぶ（スレッドの区画の s で、
// スレッドかフレームを選んだとき。スコープの区画がそのフレームを出す）。
//
// req: FR-287
func (d *debugger) selectThreadFrame(s *session, thread, frame int, name string) bool {
	return d.choose(s, func() {
		s.stopState.thread, s.stopState.hasThread, s.stopState.frame, s.stopState.hasFrame = thread, true, frame, true
		s.stopState.picked = &threadPick{id: thread, name: name}
	})
}

// selectFrame は、s を今のセッションにし、フレーム frame を選ぶ（スレッドの区画でフレームを <CR> で選んだとき）。
// 選んでいるスレッド（続行とステップ実行の送り先）は替えない。別のスレッドのフレームを見るために選んでも、ステップ実行が黙って
// そのスレッドへ送られないためである（nvim-dap（コミット cfa2d58f4537aca6ca83e2de1a0d9f1491121264）の lua/dap/session.lua の
// _frame_set は current_frame だけを替え、ステップ実行は stopped_thread_id へ送る。PR #423 のレビューの裁定要 1）。
// s の世代を進める（FR-287）。s が動いていなければ false を返す。
//
// req: FR-287
func (d *debugger) selectFrame(s *session, frame int) bool {
	return d.choose(s, func() { s.stopState.frame, s.stopState.hasFrame = frame, true })
}

// choose は、s を今のセッションにし、mu を持って set を呼び、s の世代を進めて、選択が変わったことを知らせる。
func (d *debugger) choose(s *session, set func()) bool {
	d.mu.Lock()
	if !slices.Contains(d.sessions, s) {
		d.mu.Unlock()
		return false
	}
	d.cur = s
	set()
	s.stopState.reselected = true
	s.gen.Add(1)
	d.pane.markDirty(secThreads, secScopes, secWatches)
	sel := d.selectionLocked()
	d.mu.Unlock()
	d.notifySelect(sel)
	return true
}

// targetLocked は、続行とステップ実行を送るセッションを返す。今のセッションが止まっていればそれ、止まっていなければ、
// 止まっているセッション（始めた順の最初のもの）を今のセッションにしてそれを返す（nvim-dap の lua/dap.lua の first_stopped_session と同じ）。
// どれも止まっていなければ今のセッションを返す。changed は、今のセッションを替えたかである。mu を持って呼ぶ。
//
// req: FR-285
func (d *debugger) targetLocked() (s *session, changed bool) {
	if d.cur != nil && d.cur.stopState.halted {
		return d.cur, false
	}
	for _, x := range d.sessions {
		// 終わりかけのセッション（ending）は、止まったまま終わりかけても送り先に選ばない（#668）。
		if x.stopState.halted && !x.ending.Load() {
			d.cur = x
			x.redirected = true
			return x, true
		}
	}
	return d.cur, false
}

// pickCurrentLocked は、今のセッション ended が終わったときに、次の今のセッションを選ぶ。
// 止まっているセッション（始めた順）、ended の親、最初のセッションの順で、無ければ nil。mu を持って呼ぶ。
func (d *debugger) pickCurrentLocked(ended *session) *session {
	return pickCurrent(d.sessions, ended)
}

// pickCurrent は、pickCurrentLocked の規則で、ended の代わりの今のセッションを sessions から選ぶ。mu を持って呼ぶ。
func pickCurrent(sessions []*session, ended *session) *session {
	for _, s := range sessions {
		if s.stopState.halted {
			return s
		}
	}
	if p := ended.parent; p != nil && slices.Contains(sessions, p) {
		return p
	}
	if len(sessions) > 0 {
		return sessions[0]
	}
	return nil
}
