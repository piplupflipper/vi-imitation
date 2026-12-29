//go:build linux

package main

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
)

// この節は、スレッドの区画の s でスレッドを選んだことと、停止が重なったときのテストである
// （基本設計 6.4 の「スレッドの選択と停止の重なり」。FR-512。#1038）。
//
// 偽のアダプターの pause は、止まっている間も、別の stopped を送る。ステップ実行の途中は、stopDelayMs を長くして作り、
// pause で止める。停止の処理の途中は、stackTrace か threads の応答を保留して作る。どれも、停止と操作の順が、時間によらずに決まる。

// workerToMain は、選んだ worker から main に替わったことの、停止の知らせに添える文である。
const workerToMain = "。送り先: worker→main"

// switchMark は、送り先が替わったことを添えた知らせにだけある文字列である。
const switchMark = "送り先: "

// reselectHost は、スレッド main と worker を持つデバッグ対象が 3 行目で main で止まり、スレッドの区画を出し終えた本体の役を返す。
func reselectHost(t *testing.T, args []string, fake map[string]any) (*host, openedPane) {
	t.Helper()
	opts := map[string]any{"twoThreads": true}
	for k, v := range fake {
		opts[k] = v
	}
	h := paneHost(t, args, opts, map[string]any{"defaultSection": "threads"})
	h.toggleUI()
	p := h.waitPane()
	h.mustExec(cmdStart, 0)
	h.waitMessage("停止した（breakpoint）")
	h.waitLabel(secThreads, "main.caller")
	return h, p
}

// stoppedHost は、reselectHost と同じところで止まった、ペインを開いていない本体の役と、そのセッションを返す。ペインが threads と
// stackTrace を送らないので、停止の処理が送るものだけを保留できる。ステップ実行は、worker へも送れる。
func stoppedHost(t *testing.T, fake map[string]any) (*host, *session) {
	t.Helper()
	opts := map[string]any{"twoThreads": true, "anyThread": true}
	for k, v := range fake {
		opts[k] = v
	}
	h := sessionHost(t, fakeDef(transportStdio), map[string]any{"fake": opts})
	h.mustExec(cmdStart, 0)
	h.waitMessage("停止した（breakpoint）")
	h.waitExec(exec2)
	h.waitCursor(2)
	// 拡張機能は、カーソルを移す直前に同じ印を送り直す。後で waitExec が読まないよう、読み捨てる。
	for {
		select {
		case <-h.signs:
			continue
		default:
		}
		return h, h.waitSessions(1)[0]
	}
}

// bothStopped は、親と子の 2 つのセッションが、どちらも止まった本体の役を返す。
func bothStopped(t *testing.T) (h *host, root, child *session) {
	t.Helper()
	h = connectFromChild(t, nil, nil)
	h.mustExec(cmdStart, 0)
	ss := h.waitSessions(2)
	h.waitMessage("停止した（")
	h.waitMessage("停止した（")
	return h, ss[0], ss[1]
}

// pick は、スレッドの区画の s でスレッド tid を選び、選んだことの知らせを待つ。
func (h *host) pick(p openedPane, tid, name string) {
	h.t.Helper()
	h.key(p.id, secThreads, keyThreadsSelect, "t1/"+tid)
	h.waitMessage("送り先を parent のスレッド " + name + " にした")
}

// pickWorker は、スレッドの区画を開かずに、s と同じく worker を選ぶ。
func (h *host) pickWorker(s *session) {
	h.t.Helper()
	if !h.d.selectThread(s, 2, "worker") {
		h.t.Fatal("selectThread = false")
	}
}

// stopText は、次の停止の知らせを返す。
func (h *host) stopText() string {
	h.t.Helper()
	return h.waitMessage("停止した（").Text
}

// wantStop は、次の停止の知らせが want であることを確かめる。
func (h *host) wantStop(want string) {
	h.t.Helper()
	if got := h.stopText(); got != want {
		h.t.Errorf("stop notice = %q, want %q", got, want)
	}
}

// pauseText は、一時停止を送り、次の停止の知らせを返す。
func (h *host) pauseText() string {
	h.t.Helper()
	h.mustExec(ext.OpDebugPause, 0)
	return h.stopText()
}

// adapterCall は、偽のアダプターに、テスト用の request を送る。
func (h *host) adapterCall(s *session, command string, args any) {
	h.t.Helper()
	if err := s.getConn().call(h.ctx(), command, args, nil); err != nil {
		h.t.Fatalf("%s: %v", command, err)
	}
}

// releaseStackTrace は、偽のアダプターが保留した stackTrace（holdStackTrace）に応答させ、それを待っていた停止の処理が終わるまで待つ。
func (h *host) releaseStackTrace(s *session) {
	h.t.Helper()
	h.adapterCall(s, "releaseStackTrace", nil)
	h.waitOutput("stackTrace released")
}

// waitState は、debugger.mu を持って呼ぶ ok が true になるまで待つ。
func (h *host) waitState(what string, ok func() bool) {
	h.t.Helper()
	for deadline := time.Now().Add(testTimeout); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		h.d.mu.Lock()
		done := ok()
		h.d.mu.Unlock()
		if done {
			return
		}
	}
	h.t.Fatalf("%s: timed out", what)
}

// waitExec は、実行位置の印 want が付くまで待つ。先に別の行に実行位置の印が付いたら失敗にする。
func (h *host) waitExec(want ext.Sign) {
	h.t.Helper()
	deadline := time.After(testTimeout)
	for {
		select {
		case p := <-h.signs:
			for _, s := range p.Signs {
				if s.Kind == ext.SignExecutionPoint && s != want {
					h.t.Fatalf("sign/set %v: want the execution point only at %+v", p.Signs, want)
				}
			}
			if slices.Contains(p.Signs, want) {
				return
			}
		case <-deadline:
			h.t.Fatalf("the execution point %+v was not shown", want)
		}
	}
}

// waitCursor は、カーソルを line 行へ移す editor/open が届くまで待つ。
func (h *host) waitCursor(line int) {
	h.t.Helper()
	for {
		if p := h.waitOpen(); p.Position != nil {
			if p.Position.Line != line {
				h.t.Fatalf("editor/open moved the cursor to line %d, want %d", p.Position.Line, line)
			}
			return
		}
	}
}

// TestStopReplacesPickedThread は、s で選んだスレッドが停止で別のスレッドに替わったら、停止の知らせに 1 度だけ添えることを確かめる。
//
// req: FR-512
func TestStopReplacesPickedThread(t *testing.T) {
	at := ": " + srcPath + ":3"
	check := func(t *testing.T, h *host, want string) {
		t.Helper()
		if got := h.pauseText(); got != want {
			t.Errorf("stop notice = %q, want %q", got, want)
		}
		if sel := h.d.currentSelection(); sel.thread != 1 {
			t.Errorf("selection after the stop = %+v, want thread 1", sel)
		}
		// 替わった後は、利用者が選んだスレッドではないので、次の停止では添えない。
		if got := h.pauseText(); strings.Contains(got, switchMark) {
			t.Errorf("second stop notice = %q, want no reselection", got)
		}
		h.stopAndWait()
	}
	// ステップ実行の途中で選び、その後で止まる。
	t.Run("running", func(t *testing.T) {
		h, p := reselectHost(t, nil, map[string]any{"stopDelayMs": 600_000})
		h.mustExec(cmdNext, 0)
		h.waitOutput("next thread=1")
		h.pick(p, "2", "worker")
		check(t, h, "停止した（pause）"+at+workerToMain)
	})
	// 止まっている間に選び、別の stopped が届く。
	t.Run("halted", func(t *testing.T) {
		h, p := reselectHost(t, nil, nil)
		h.pick(p, "2", "worker")
		check(t, h, "停止した（pause）"+at+workerToMain)
	})
	t.Run("noThreadID", func(t *testing.T) {
		h, p := reselectHost(t, nil, map[string]any{"noThreadId": true})
		h.pick(p, "2", "worker")
		check(t, h, "停止した（pause）"+at+workerToMain)
	})
	t.Run("noSource", func(t *testing.T) {
		h, p := reselectHost(t, nil, map[string]any{"noSource": true})
		h.pick(p, "2", "worker")
		check(t, h, "停止した（pause）"+workerToMain)
	})
	// 例外の知らせは、停止の知らせをすぐに上書きするので、両方に添える。
	t.Run("exception", func(t *testing.T) {
		h, p := reselectHost(t, nil, map[string]any{"pauseReason": "exception"})
		h.pick(p, "2", "worker")
		h.mustExec(ext.OpDebugPause, 0)
		h.wantStop("停止した（exception）" + at + workerToMain)
		if got, want := h.waitMessage("例外で止まった").Text, "例外で止まった（panic、unhandled: boom）"+workerToMain; got != want {
			t.Errorf("exception notice = %q, want %q", got, want)
		}
		h.mustExec(ext.OpDebugPause, 0)
		if got := h.waitMessage("例外で止まった").Text; strings.Contains(got, switchMark) {
			t.Errorf("second exception notice = %q, want no reselection", got)
		}
		h.stopAndWait()
	})
	// 選んだスレッドで止まっても、選んだことは残り、その後に別のスレッドで止まったら添える。
	t.Run("afterSameThread", func(t *testing.T) {
		h, p := reselectHost(t, nil, map[string]any{"pauseThreads": []int{2, 1}})
		h.pick(p, "2", "worker")
		if got := h.pauseText(); strings.Contains(got, switchMark) {
			t.Errorf("notice of the stop on the picked thread = %q", got)
		}
		check(t, h, "停止した（pause）"+at+workerToMain)
	})
}

// TestStopWithoutPickedThread は、利用者がスレッドを選んでいないとき、選んだスレッドで止まったとき、始め直したときは、
// 停止の知らせにスレッドが替わったことを添えないことを確かめる。
//
// req: FR-512
func TestStopWithoutPickedThread(t *testing.T) {
	none := func(t *testing.T, h *host) {
		t.Helper()
		if got := h.pauseText(); strings.Contains(got, switchMark) {
			t.Errorf("stop notice = %q, want no reselection", got)
		}
	}
	t.Run("notPicked", func(t *testing.T) {
		h, _ := reselectHost(t, nil, map[string]any{"pauseThreads": []int{2, 1}})
		none(t, h)
		none(t, h)
		h.stopAndWait()
	})
	// フレームを <CR> で選んでも、送り先のスレッドは替わらない。
	t.Run("frame", func(t *testing.T) {
		h, p := reselectHost(t, nil, nil)
		h.notifyView(ext.MethodViewExpand, ext.ViewExpandParams{View: p.id, Item: "t1/2", Expanded: true, Child: secThreads})
		h.waitLabel(secThreads, "worker.run  <node_internals>/loader:1")
		h.notifyView(ext.MethodViewSelect, ext.ViewSelectParams{View: p.id, Item: "t1/2/#0", Child: secThreads})
		h.waitMessage("ソースのファイルが無い")
		none(t, h)
		h.stopAndWait()
	})
	t.Run("sameThread", func(t *testing.T) {
		h, p := reselectHost(t, nil, nil)
		h.pick(p, "1", "main")
		none(t, h)
		h.stopAndWait()
	})
	// 始め直すと、選んだスレッドは無くなっている。
	t.Run("restart", func(t *testing.T) {
		h, p := reselectHost(t, []string{"-restart"}, nil)
		h.pick(p, "2", "worker")
		h.mustExec(ext.OpDebugRestart, 0)
		if got := h.stopText(); strings.Contains(got, switchMark) {
			t.Errorf("notice of the stop after the restart = %q", got)
		}
		h.stopAndWait()
	})
}

// TestSwitchNoticeOtherSession は、送り先が別のセッションのままの停止では、スレッドが替わったことを添えず、そのセッションが今の
// セッションになった後の停止で、1 度だけ添えることを確かめる。
//
// req: FR-512
func TestSwitchNoticeOtherSession(t *testing.T) {
	// 別のセッションが止まっても、選んだスレッドは替わらない。
	t.Run("unaffected", func(t *testing.T) {
		h, root, child := bothStopped(t)
		if !h.d.selectThread(root, 9, "nine") || !h.d.selectSession(child) {
			t.Fatal("select = false")
		}
		if got := h.pauseText(); !strings.HasPrefix(got, "停止した（pause、Subprocess 1）") || strings.Contains(got, switchMark) {
			t.Errorf("stop notice of the child = %q", got)
		}
		h.d.mu.Lock()
		thread := root.stopState.thread
		h.d.mu.Unlock()
		if thread != 9 {
			t.Errorf("the parent's thread = %d, want 9", thread)
		}
		h.stopAndWait()
	})
	// 今のセッションでない親が止まり、親の選んでいるスレッドは替わるが、送り先は子のままである。
	t.Run("notCurrent", func(t *testing.T) {
		h, root, child := bothStopped(t)
		if !h.d.selectThread(root, 9, "nine") || !h.d.selectThread(child, 1, "main") {
			t.Fatal("select = false")
		}
		if err := root.pause(h.ctx(), 1); err != nil {
			t.Fatal(err)
		}
		if got := h.stopText(); !strings.HasPrefix(got, "停止した（pause、parent）: ") || strings.Contains(got, switchMark) {
			t.Errorf("stop notice of the parent = %q, want no reselection", got)
		}
		h.mustExec(cmdNext, 0)
		if got := h.stopText(); !strings.HasPrefix(got, "停止した（step、Subprocess 1）: ") || strings.Contains(got, switchMark) {
			t.Errorf("stop notice after the step = %q, want the child's stop", got)
		}
		if !h.d.selectSession(root) {
			t.Fatal("selectSession = false")
		}
		if got := h.pauseText(); !strings.HasPrefix(got, "停止した（pause、parent）: ") || !strings.HasSuffix(got, "。送り先: nine→main") {
			t.Errorf("stop notice of the current parent = %q", got)
		}
		if got := h.pauseText(); strings.Contains(got, switchMark) {
			t.Errorf("second stop notice of the parent = %q", got)
		}
		h.stopAndWait()
	})
}

// TestSwitchNoticeAfterResume は、停止の知らせを出す前に続けてステップ実行しても、送り先が替わったことを、次に出す停止の知らせに
// 1 度だけ添えることを確かめる。
//
// req: FR-512
func TestSwitchNoticeAfterResume(t *testing.T) {
	finish := func(t *testing.T, h *host) {
		t.Helper()
		// 4 行目の停止の知らせは出ない。
		h.wantStop("停止した（step）: " + srcPath + ":5" + workerToMain)
		h.mustExec(cmdNext, 0)
		h.wantStop("停止した（step）: " + srcPath + ":6")
		h.stopAndWait()
	}
	// 止まった位置の stackTrace を待つ間に、もう一度打つ。
	t.Run("stackTrace", func(t *testing.T) {
		h, s := stoppedHost(t, nil)
		h.pickWorker(s)
		h.adapterCall(s, "holdStackTrace", nil)
		h.mustExec(cmdNext, 0)
		h.waitOutput("next thread=2")
		h.waitState("the stop", func() bool { return s.stopState.halted && s.stopState.stopGen != 0 })
		h.mustExec(cmdNext, 0)
		h.waitState("the second step", func() bool { return !s.stopState.halted })
		h.releaseStackTrace(s)
		finish(t, h)
	})
	// スレッドの名前を待つ間に、もう一度打つ。
	t.Run("name", func(t *testing.T) {
		h, s := stoppedHost(t, nil)
		h.pickWorker(s)
		h.adapterCall(s, "setThreads", map[string]any{"mode": "hold"})
		h.mustExec(cmdNext, 0)
		h.waitExec(exec3)
		h.mustExec(cmdNext, 0)
		h.waitState("the second step", func() bool { return !s.stopState.halted })
		h.adapterCall(s, "setThreads", map[string]any{})
		finish(t, h)
	})
}

// TestSwitchNoticeName は、止まったスレッドの名前の応答を待つ間に、実行位置の印を付けてカーソルを移し終えることと、
// 名前が読めないか空なら ID を出し、制御文字を空白にすることを確かめる。
//
// req: FR-512
func TestSwitchNoticeName(t *testing.T) {
	at := "停止した（step）: " + srcPath + ":4"
	t.Run("slow", func(t *testing.T) {
		h, s := stoppedHost(t, nil)
		h.pickWorker(s)
		h.adapterCall(s, "setThreads", map[string]any{"mode": "hold"})
		h.mustExec(cmdNext, 0)
		h.waitExec(exec3)
		h.waitCursor(3)
		// 知らせは、名前の応答（か timeouts.name）の後に出る。
		select {
		case m := <-h.msgs:
			t.Errorf("message/show %q before the name arrived", m.Text)
		default:
		}
		h.adapterCall(s, "setThreads", map[string]any{})
		h.wantStop(at + workerToMain)
		h.stopAndWait()
	})
	for _, tt := range []struct {
		name string
		args map[string]any
		want string
	}{
		{"noReply", map[string]any{"mode": "hold"}, "1"},
		{"fail", map[string]any{"mode": "fail"}, "1"},
		{"empty", map[string]any{"names": map[string]string{"1": ""}}, "1"},
		{"control", map[string]any{"names": map[string]string{"1": "a\x1b[31mb\tc\x00d\ne"}}, "a [31mb c d e"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h, s := stoppedHost(t, nil)
			if tt.name == "noReply" {
				h.d.mu.Lock()
				h.d.timeouts.name = 50 * time.Millisecond
				h.d.mu.Unlock()
			}
			h.pickWorker(s)
			h.adapterCall(s, "setThreads", tt.args)
			h.mustExec(cmdNext, 0)
			h.wantStop(at + "。送り先: worker→" + tt.want)
			h.stopAndWait()
		})
	}
	// 選んだスレッドの名前が空なら、選んだときの知らせにも、替わったことの知らせにも ID を出す。
	t.Run("emptyPicked", func(t *testing.T) {
		h, p := reselectHost(t, nil, map[string]any{"threadNames": map[string]string{"2": ""}})
		h.pick(p, "2", "2")
		if got := h.pauseText(); !strings.HasSuffix(got, "。送り先: 2→main") {
			t.Errorf("stop notice = %q", got)
		}
		h.stopAndWait()
	})
}

// TestSwitchNoticeWhileNaming は、止まったスレッドの名前を待つ間に worker をもう一度選んだら、停止の知らせは出すが、
// 替わったことは添えず、次に main で止まったときに添えることを確かめる。
//
// req: FR-512
func TestSwitchNoticeWhileNaming(t *testing.T) {
	h, s := stoppedHost(t, nil)
	h.pickWorker(s)
	h.adapterCall(s, "setThreads", map[string]any{"mode": "hold"})
	h.mustExec(cmdNext, 0)
	h.waitExec(exec3)
	h.waitCursor(3)
	h.pickWorker(s)
	h.adapterCall(s, "setThreads", map[string]any{})
	h.wantStop("停止した（step）: " + srcPath + ":4")
	if sel := h.d.currentSelection(); sel.thread != 2 {
		t.Errorf("selection = %+v, want thread 2", sel)
	}
	h.mustExec(cmdNext, 0)
	h.wantStop("停止した（step）: " + srcPath + ":5" + workerToMain)
	h.stopAndWait()
}

// TestSwitchNoticeReplayFailure は、再生を止める停止（例外）では、再生の失敗の知らせを上書きしないよう、替わったことを添えず、
// 次の停止で添えることを確かめる。
//
// req: FR-512
func TestSwitchNoticeReplayFailure(t *testing.T) {
	h, s := stoppedHost(t, map[string]any{"exceptionOnContinue": true})
	h.pickWorker(s)
	if res := h.replay(cmdContinue, 0); res.OK {
		t.Error("replay ok = true, want false")
	}
	h.nextMessages("停止した（exception）: "+srcPath+":3", "再生の途中でデバッグ対象が止まった", "例外で止まった")
	h.mustExec(cmdNext, 0)
	h.wantStop("停止した（step）: " + srcPath + ":4" + workerToMain)
	h.stopAndWait()
}

// TestPauseBeforeStopShown は、止まった位置の stackTrace を待つ間に一時停止を送っても（世代が進む）、先の停止の知らせを出し、
// カーソルを移すことを確かめる。
//
// req: FR-512
func TestPauseBeforeStopShown(t *testing.T) {
	h := sessionHost(t, fakeDef(transportStdio), map[string]any{"fake": map[string]any{"holdStackTrace": true}})
	h.mustExec(cmdStart, 0)
	s := h.waitSessions(1)[0]
	h.waitHalted(s)
	gen := s.gen.Load()
	h.mustExec(ext.OpDebugPause, 0)
	h.waitState("pause", func() bool { return s.gen.Load() != gen })
	h.releaseStackTrace(s)
	h.nextMessages("デバッグを開始した", "停止した（breakpoint）", "停止した（pause）")
	h.waitCursor(2)
	h.waitCursor(2)
	h.stopAndWait()
}

// TestSelectBeforeStopShown は、止まった位置の stackTrace を待つ間に s でスレッドを選んでも、停止の知らせと実行位置の印を出し、
// 選んだスレッドとフレームを保ち、カーソルを移さないことを確かめる。
//
// req: FR-512
func TestSelectBeforeStopShown(t *testing.T) {
	h := paneHost(t, nil, map[string]any{"twoThreads": true, "holdStackTrace": true}, map[string]any{"defaultSection": "threads"})
	h.toggleUI()
	p := h.waitPane()
	h.mustExec(cmdStart, 0)
	s := h.waitSessions(1)[0]
	h.waitHalted(s)
	h.key(p.id, secThreads, keyThreadsSelect, "t1/2")
	h.waitMessage("送り先を parent のスレッド ")
	h.releaseStackTrace(s)
	h.wantStop("停止した（breakpoint）: " + srcPath + ":3")
	h.waitExec(exec2)
	h.noOpen("the stop after selecting a thread")
	if sel := h.d.currentSelection(); sel.thread != 2 || sel.frame != 2000 {
		t.Errorf("selection = %+v, want thread 2 and frame 2000", sel)
	}
	h.waitLabel(secThreads, "worker（送り先）")
	h.stopAndWait()
}

// TestSelectOtherSessionBeforeStopShown は、親の止まった位置の stackTrace を待つ間に、子のセッションか子のスレッドを選ぶと、
// 親の停止の知らせを出し、カーソルを移さず、子を今のセッションのままにすることを確かめる。
//
// req: FR-512
func TestSelectOtherSessionBeforeStopShown(t *testing.T) {
	for name, choose := range map[string]func(*debugger, *session) bool{
		"session": func(d *debugger, s *session) bool { return d.selectSession(s) },
		"thread":  func(d *debugger, s *session) bool { return d.selectThread(s, 1, "main") },
	} {
		t.Run(name, func(t *testing.T) {
			h, root, child := bothStopped(t)
			if !h.d.selectThread(root, 9, "nine") {
				t.Fatal("selectThread = false")
			}
			// 2 つの最初の停止の処理が終わるのを待ち（releaseStackTrace は、保留が無くても出力を出す）、カーソルの移動を読み捨てる。
			h.releaseStackTrace(root)
			h.releaseStackTrace(child)
			h.drainOpens()
			h.adapterCall(root, "holdStackTrace", nil)
			h.mustExec(ext.OpDebugPause, 0)
			h.waitState("the stop of the parent", func() bool { return root.stopState.stopGen != 0 })
			if !choose(h.d, child) {
				t.Fatal("select = false")
			}
			h.releaseStackTrace(root)
			if got := h.stopText(); !strings.HasPrefix(got, "停止した（pause、parent）: ") || strings.Contains(got, switchMark) {
				t.Errorf("stop notice of the parent = %q", got)
			}
			h.noOpen("the parent's stop after selecting the child")
			if h.current() != child {
				t.Errorf("current session = %d, want the child", h.current().id)
			}
			h.stopAndWait()
		})
	}
}

// TestTerminateBeforeStopShown は、止まった位置の stackTrace を待つ間に選び直してからデバッグを終えると、停止の知らせを出さないことを
// 確かめる。
//
// req: FR-512
func TestTerminateBeforeStopShown(t *testing.T) {
	h := sessionHost(t, fakeDef(transportStdio), map[string]any{"fake": map[string]any{"twoThreads": true, "holdStackTrace": true}})
	h.mustExec(cmdStart, 0)
	s := h.waitSessions(1)[0]
	h.waitHalted(s)
	h.pickWorker(s)
	h.mustExec(cmdStop, 0)
	for _, m := range h.messagesUntil("デバッグを終了した") {
		if strings.Contains(m, "停止した（") {
			t.Errorf("message/show %q while terminating", m)
		}
	}
	h.waitEnded()
}
