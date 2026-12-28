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
// pause で止める。どちらも、停止が s の前か後かが、時間によらずに決まる。

// workerToMain は、選んだ worker から main に替わったことの、停止の知らせに添える文である。
const workerToMain = "送り先のスレッドを、選んだ worker から、止まった main に替えた"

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

// pick は、スレッドの区画の s でスレッド tid を選び、選んだことの知らせを待つ。
func (h *host) pick(p openedPane, tid, name string) {
	h.t.Helper()
	h.key(p.id, secThreads, keyThreadsSelect, "t1/"+tid)
	h.waitMessage("送り先を parent のスレッド " + name + " にした")
}

// pauseText は、一時停止を送り、次の停止の知らせを返す。
func (h *host) pauseText() string {
	h.t.Helper()
	h.mustExec(ext.OpDebugPause, 0)
	return h.waitMessage("停止した（").Text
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
		if got := h.pauseText(); strings.Contains(got, "替えた") {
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
		check(t, h, "停止した（pause。"+workerToMain+"）"+at)
	})
	// 止まっている間に選び、別の stopped が届く。
	t.Run("halted", func(t *testing.T) {
		h, p := reselectHost(t, nil, nil)
		h.pick(p, "2", "worker")
		check(t, h, "停止した（pause。"+workerToMain+"）"+at)
	})
	t.Run("noThreadID", func(t *testing.T) {
		h, p := reselectHost(t, nil, map[string]any{"noThreadId": true})
		h.pick(p, "2", "worker")
		check(t, h, "停止した（pause。"+workerToMain+"）"+at)
	})
	t.Run("noSource", func(t *testing.T) {
		h, p := reselectHost(t, nil, map[string]any{"noSource": true})
		h.pick(p, "2", "worker")
		check(t, h, "停止した（pause。"+workerToMain+"）")
	})
	// 例外の知らせは、停止の知らせをすぐに上書きするので、両方に添える。
	t.Run("exception", func(t *testing.T) {
		h, p := reselectHost(t, nil, map[string]any{"pauseReason": "exception"})
		h.pick(p, "2", "worker")
		h.mustExec(ext.OpDebugPause, 0)
		h.waitMessage("停止した（exception。" + workerToMain + "）" + at)
		h.waitMessage("例外で止まった（" + workerToMain + "。panic、unhandled: boom）")
		h.stopAndWait()
	})
	// 選んだスレッドで止まっても、選んだことは残り、その後に別のスレッドで止まったら添える。
	t.Run("afterSameThread", func(t *testing.T) {
		h, p := reselectHost(t, nil, map[string]any{"pauseThreads": []int{2, 1}})
		h.pick(p, "2", "worker")
		if got := h.pauseText(); strings.Contains(got, "替えた") {
			t.Errorf("notice of the stop on the picked thread = %q", got)
		}
		check(t, h, "停止した（pause。"+workerToMain+"）"+at)
	})
}

// TestStopWithoutPickedThread は、利用者がスレッドを選んでいないとき、選んだスレッドで止まったとき、別のセッションが止まったときは、
// 停止の知らせにスレッドが替わったことを添えないことを確かめる。
//
// req: FR-512
func TestStopWithoutPickedThread(t *testing.T) {
	none := func(t *testing.T, h *host) {
		t.Helper()
		if got := h.pauseText(); strings.Contains(got, "替えた") {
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
		if got := h.waitMessage("停止した（").Text; strings.Contains(got, "替えた") {
			t.Errorf("notice of the stop after the restart = %q", got)
		}
		h.stopAndWait()
	})
	// 選んだことは、セッションごとに持つ。
	t.Run("otherSession", func(t *testing.T) {
		h := connectFromChild(t, nil, nil)
		h.mustExec(cmdStart, 0)
		ss := h.waitSessions(2)
		h.waitMessage("停止した（")
		h.waitMessage("停止した（")
		root, child := ss[0], ss[1]
		if !h.d.selectThread(root, 9, "nine") || !h.d.selectSession(child) {
			t.Fatal("select = false")
		}
		none(t, h)
		h.d.mu.Lock()
		thread := root.thread
		h.d.mu.Unlock()
		if thread != 9 {
			t.Errorf("the parent's thread = %d, want 9", thread)
		}
		h.d.selectSession(root)
		want := "停止した（pause、parent。送り先のスレッドを、選んだ nine から、止まった main に替えた）"
		if got := h.pauseText(); !strings.HasPrefix(got, want) {
			t.Errorf("stop notice of the parent = %q, want %q", got, want)
		}
		h.stopAndWait()
	})
}

// releaseStackTrace は、偽のアダプターが保留した stackTrace（holdStackTrace）に応答させ、それを待っていた停止の処理が終わるまで待つ。
func (h *host) releaseStackTrace(s *session) {
	h.t.Helper()
	if err := s.getConn().call(h.ctx(), "releaseStackTrace", nil, nil); err != nil {
		h.t.Fatalf("releaseStackTrace: %v", err)
	}
	h.waitOutput("stackTrace released")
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

// TestPauseBeforeStopShown は、止まった位置の stackTrace を待つ間に一時停止を送っても（世代が進む）、先の停止の知らせを出すことを確かめる。
//
// req: FR-512
func TestPauseBeforeStopShown(t *testing.T) {
	h := sessionHost(t, fakeDef(transportStdio), map[string]any{"fake": map[string]any{"holdStackTrace": true}})
	h.mustExec(cmdStart, 0)
	s := h.waitSessions(1)[0]
	h.waitHalted(s)
	gen := s.gen.Load()
	h.mustExec(ext.OpDebugPause, 0)
	for deadline := time.Now().Add(testTimeout); s.gen.Load() == gen; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("pause was not sent")
		}
	}
	h.releaseStackTrace(s)
	h.nextMessages("デバッグを開始した", "停止した（breakpoint）", "停止した（pause）")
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
	if got, want := h.waitMessage("停止した（").Text, "停止した（breakpoint）: "+srcPath+":3"; got != want {
		t.Errorf("stop notice = %q, want %q", got, want)
	}
	h.waitExec(exec2)
	h.noOpen("the stop after selecting a thread")
	if sel := h.d.currentSelection(); sel.thread != 2 || sel.frame != 2000 {
		t.Errorf("selection = %+v, want thread 2 and frame 2000", sel)
	}
	h.waitLabel(secThreads, "worker（送り先）")
	h.stopAndWait()
}
