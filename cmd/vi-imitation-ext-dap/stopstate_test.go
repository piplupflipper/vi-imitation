package main

import (
	"reflect"
	"testing"
	"time"
)

// この節は、停止と選択の状態（stopState）の変わり方を、debugger と session を作らずに確かめるテストである。

// stopStep は、stopState の変化 1 つと、その後の全部のフィールドの値である。
type stopStep struct {
	name string
	do   func(ss *stopState)
	want stopState
}

// runStopSteps は、零値の stopState に steps を順に行い、1 つごとに全部のフィールドを比べる。picked は、指す先の値を比べる。
func runStopSteps(t *testing.T, steps []stopStep) {
	t.Helper()
	var ss stopState
	for i, st := range steps {
		st.do(&ss)
		if !reflect.DeepEqual(ss, st.want) {
			t.Fatalf("step %d (%s):\n got %+v (picked %+v)\nwant %+v (picked %+v)", i+1, st.name, ss, ss.picked, st.want, st.want.picked)
		}
	}
}

// stopTime は、テストの最初の変化の時刻である。
var stopTime = time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)

// TestStopStateStopShowResume は、止まる、止まった位置を出す、動き出す、もう一度止まる順に変わるとき、動き出しても選択を残し、
// 次の停止で、止まったスレッドを選んでフレームの選択を外すことを確かめる。
func TestStopStateStopShowResume(t *testing.T) {
	first, second := 1, 2
	resumed := stopTime.Add(time.Second)
	runStopSteps(t, []stopStep{
		{
			"halt", func(ss *stopState) { ss.halt(&first) },
			stopState{halted: true, thread: 1, hasThread: true, stoppedThread: 1, hasStoppedThread: true},
		},
		{
			"awaitShow", func(ss *stopState) { ss.awaitShow(7) },
			stopState{halted: true, thread: 1, hasThread: true, stoppedThread: 1, hasStoppedThread: true, stopGen: 7},
		},
		{
			"defaultFrame", func(ss *stopState) { ss.defaultFrame(1, 10) },
			stopState{halted: true, thread: 1, hasThread: true, stoppedThread: 1, hasStoppedThread: true, stopGen: 7, frame: 10, hasFrame: true},
		},
		{
			"markShown", func(ss *stopState) { ss.markShown(stopTime) },
			stopState{halted: true, thread: 1, hasThread: true, stoppedThread: 1, hasStoppedThread: true, frame: 10, hasFrame: true, shownAt: stopTime},
		},
		{
			"resume", func(ss *stopState) { ss.resume(resumed) },
			stopState{thread: 1, hasThread: true, stoppedThread: 1, hasStoppedThread: true, frame: 10, hasFrame: true, shownAt: stopTime, resumedAt: resumed},
		},
		{
			"halt again", func(ss *stopState) { ss.halt(&second) },
			stopState{halted: true, thread: 2, hasThread: true, stoppedThread: 2, hasStoppedThread: true, shownAt: stopTime, resumedAt: resumed},
		},
	})
}

// TestStopStateUnknownThread は、スレッドの分からない停止で、前の停止のスレッドを残さず、後から分かったスレッドを選ぶことを確かめる。
// vscode-js-debug が使うスレッドの ID の 0 を、未知と区別することも確かめる。
func TestStopStateUnknownThread(t *testing.T) {
	first := 1
	runStopSteps(t, []stopStep{
		{
			"halt", func(ss *stopState) { ss.halt(&first) },
			stopState{halted: true, thread: 1, hasThread: true, stoppedThread: 1, hasStoppedThread: true},
		},
		{
			"halt without a thread", func(ss *stopState) { ss.halt(nil) },
			stopState{halted: true},
		},
		{
			"resolveThread", func(ss *stopState) { ss.resolveThread(0) },
			stopState{halted: true, hasThread: true, hasStoppedThread: true},
		},
	})
}

// TestStopStateKeepsReselection は、止まった後に利用者が選び直したスレッドとフレームを、後から分かった止まったスレッド（resolveThread）と
// 先頭のフレーム（defaultFrame）で置き換えないことと、次の停止で、選び直した記録（reselected）を消すことを確かめる。
func TestStopStateKeepsReselection(t *testing.T) {
	picked := &threadPick{id: 3, name: "worker"}
	stopped := 1
	runStopSteps(t, []stopStep{
		{
			"halt without a thread", func(ss *stopState) { ss.halt(nil) },
			stopState{halted: true},
		},
		{
			"selectThread", func(ss *stopState) { ss.selectThread(3, "worker") },
			stopState{halted: true, thread: 3, hasThread: true, picked: picked},
		},
		{
			"reselect", func(ss *stopState) { ss.reselect() },
			stopState{halted: true, thread: 3, hasThread: true, picked: picked, reselected: true},
		},
		{
			"resolveThread", func(ss *stopState) { ss.resolveThread(1) },
			stopState{halted: true, thread: 3, hasThread: true, picked: picked, reselected: true, stoppedThread: 1, hasStoppedThread: true},
		},
		{
			"defaultFrame of another thread", func(ss *stopState) { ss.defaultFrame(1, 10) },
			stopState{halted: true, thread: 3, hasThread: true, picked: picked, reselected: true, stoppedThread: 1, hasStoppedThread: true},
		},
		{
			"selectFrame", func(ss *stopState) { ss.selectFrame(31) },
			stopState{halted: true, thread: 3, hasThread: true, picked: picked, reselected: true, stoppedThread: 1, hasStoppedThread: true, frame: 31, hasFrame: true},
		},
		{
			"defaultFrame after selectFrame", func(ss *stopState) { ss.defaultFrame(3, 30) },
			stopState{halted: true, thread: 3, hasThread: true, picked: picked, reselected: true, stoppedThread: 1, hasStoppedThread: true, frame: 31, hasFrame: true},
		},
		{
			"selectThread drops the frame", func(ss *stopState) { ss.selectThread(3, "worker") },
			stopState{halted: true, thread: 3, hasThread: true, picked: picked, reselected: true, stoppedThread: 1, hasStoppedThread: true},
		},
		{
			"halt again", func(ss *stopState) { ss.halt(&stopped) },
			stopState{halted: true, thread: 1, hasThread: true, picked: picked, stoppedThread: 1, hasStoppedThread: true},
		},
	})
}

// TestStopStatePicked は、利用者が選んだスレッドの記録（picked）を、動き出しと次の停止では残し、替わったことを知らせたときと
// 始め直したときに外すことを確かめる。
func TestStopStatePicked(t *testing.T) {
	picked := &threadPick{id: 3, name: "worker"}
	stopped := 1
	resumed, restarted := stopTime.Add(time.Second), stopTime.Add(time.Minute)
	runStopSteps(t, []stopStep{
		{
			"halt", func(ss *stopState) { ss.halt(&stopped) },
			stopState{halted: true, thread: 1, hasThread: true, stoppedThread: 1, hasStoppedThread: true},
		},
		{
			"selectThreadFrame", func(ss *stopState) { ss.selectThreadFrame(3, 30, "worker") },
			stopState{halted: true, thread: 3, hasThread: true, frame: 30, hasFrame: true, picked: picked, stoppedThread: 1, hasStoppedThread: true},
		},
		{
			"resume", func(ss *stopState) { ss.resume(resumed) },
			stopState{thread: 3, hasThread: true, frame: 30, hasFrame: true, picked: picked, stoppedThread: 1, hasStoppedThread: true, resumedAt: resumed},
		},
		{
			"halt again", func(ss *stopState) { ss.halt(&stopped) },
			stopState{halted: true, thread: 1, hasThread: true, picked: picked, stoppedThread: 1, hasStoppedThread: true, resumedAt: resumed},
		},
		{
			"clearPicked", func(ss *stopState) { ss.clearPicked() },
			stopState{halted: true, thread: 1, hasThread: true, stoppedThread: 1, hasStoppedThread: true, resumedAt: resumed},
		},
		{
			"selectThread", func(ss *stopState) { ss.selectThread(3, "worker") },
			stopState{halted: true, thread: 3, hasThread: true, picked: picked, stoppedThread: 1, hasStoppedThread: true, resumedAt: resumed},
		},
		{
			"restart", func(ss *stopState) { ss.restart(restarted) },
			stopState{thread: 3, hasThread: true, stoppedThread: 1, hasStoppedThread: true, resumedAt: restarted},
		},
	})
}

// TestStopStateBurst は、続けて打っている印（burst）を、前に動き出してから burstWindow の内に続行かステップ実行を送ったときだけ立てることと、
// 送るのに失敗したとき（undoResume）は halted だけを戻すことを確かめる。
func TestStopStateBurst(t *testing.T) {
	inside := stopTime.Add(burstWindow - time.Nanosecond)
	outside := inside.Add(burstWindow)
	runStopSteps(t, []stopStep{
		{
			"first resume", func(ss *stopState) { ss.resume(stopTime) },
			stopState{resumedAt: stopTime},
		},
		{
			"halt", func(ss *stopState) { ss.halt(nil) },
			stopState{halted: true, resumedAt: stopTime},
		},
		{
			"resume inside the window", func(ss *stopState) { ss.resume(inside) },
			stopState{burst: true, resumedAt: inside},
		},
		{
			"undoResume", func(ss *stopState) { ss.undoResume(true) },
			stopState{halted: true, burst: true, resumedAt: inside},
		},
		{
			"resume at the end of the window", func(ss *stopState) { ss.resume(outside) },
			stopState{resumedAt: outside},
		},
		{
			"undoResume while running", func(ss *stopState) { ss.undoResume(false) },
			stopState{resumedAt: outside},
		},
	})
}

// TestStopStateContinued は、continued の event が、続行を送って既に動いているときは動き出した時刻を変えず、止まっているときは
// 受けた時刻にすることを確かめる。
func TestStopStateContinued(t *testing.T) {
	first, second := stopTime.Add(time.Second), stopTime.Add(2*time.Second)
	runStopSteps(t, []stopStep{
		{
			"resume", func(ss *stopState) { ss.resume(stopTime) },
			stopState{resumedAt: stopTime},
		},
		{
			"continued while running", func(ss *stopState) { ss.continued(first) },
			stopState{resumedAt: stopTime},
		},
		{
			"halt", func(ss *stopState) { ss.halt(nil) },
			stopState{halted: true, resumedAt: stopTime},
		},
		{
			"continued while halted", func(ss *stopState) { ss.continued(second) },
			stopState{resumedAt: second},
		},
	})
}
