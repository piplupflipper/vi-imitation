// Package childproc は、子プロセスを、プログラムが終わるまで終わらない 1 つのスレッドの上で起動する。
//
// Linux の syscall.SysProcAttr の Pdeathsig は、親が終わったときに子プロセスへ送るシグナルである。
// 拡張機能が SIGKILL で終わっても子プロセスを残さないために使う。
// ただし、このシグナルは、子プロセスを起動したスレッドが終わったときにも送られる（golang/go#27505）。
// goroutine を動かすスレッドは Go のランタイムが選び、プログラムより先に終わることがある
// （runtime.LockOSThread したままの goroutine が終わったときなど）。
// exec.Cmd の Start をそのまま呼ぶと、拡張機能が動いているのに、子プロセスがシグナルを受け取りうる。
// Pdeathsig を指定する子プロセスは、OnSpawnThread で起動する。
//
// 拡張機能の側の共有の部品で、標準の拡張機能（ACP、DAP、ファイラー、整形ツール、LSP）と、本体の拡張機能の管理（internal/extmgr）が使う。
// 基本設計 2 章の土台の層（ext と同じ層）に置き、標準ライブラリだけを import する（ext も import しない）。
//
// SysProcAttr の値（Setsid、Setpgid、Pdeathsig のシグナル）は決めない。
// 子プロセスが孫プロセスを自分で後始末するかどうかで変わるので、呼び出す側が決める。
package childproc

import (
	"runtime"
	"sync"
)

var (
	spawnOnce sync.Once
	spawnReqs chan func()
)

// OnSpawnThread は、f を、起動のためのスレッドの上で呼び、戻り値を返す。
//
// f には、cmd.SysProcAttr を設定した exec.Cmd の Start を渡す。
// SysProcAttr の Pdeathsig は、Linux と FreeBSD にしか無いフィールドである。
// ほかの OS でもビルドするプログラムでは、Pdeathsig を設定するコードを、ビルドの制約を付けたファイルに置く。
//
//	//go:build linux
//
//	package main
//
//	func startChild(cmd *exec.Cmd) error {
//		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGTERM}
//		return childproc.OnSpawnThread(cmd.Start)
//	}
//
// 起動のためのスレッドは、最初の呼び出しで 1 つ作り、プログラムが終わるまで終わらせない。
// f は 1 つずつ呼ぶので、複数の goroutine から同時に呼んでよい。
// f が戻るまで次の f を呼ばないので、子プロセスの終わりを待つ関数（exec.Cmd の Run と Wait）を渡さない。
// f の中から OnSpawnThread を呼ぶと、互いに待ち合って戻らない。
//
// f は、呼び出し側と別の goroutine で動く。
// f が panic すると、呼び出し側の recover では捕まえられず、プログラムが終わる。
// f の中で runtime.Goexit を呼ばない（testing.T の FailNow と Fatal も、これを呼ぶ）。
// 呼ぶと、この呼び出しも、後の OnSpawnThread の呼び出しも戻らない。
// 起動のためのスレッドがメインスレッドでなければ、そのスレッドも終わり、それまでに起動した子プロセスへ Pdeathsig のシグナルが届く。
//
// OnSpawnThread は、どの OS でもビルドできる。Pdeathsig を使わないなら、Start をそのまま呼ぶのと変わらない。
func OnSpawnThread(f func() error) error {
	spawnOnce.Do(func() {
		spawnReqs = make(chan func())
		go func() {
			// このスレッドは、プログラムが終わるまで終わらせない（UnlockOSThread しない）。
			runtime.LockOSThread()
			for req := range spawnReqs {
				req()
			}
		}()
	})
	done := make(chan error, 1)
	spawnReqs <- func() { done <- f() }
	return <-done
}
