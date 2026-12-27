//go:build linux

package main

import (
	"os/exec"
	"syscall"

	"github.com/piplupflipper/vi-imitation/ext/childproc"
)

// startChild は、git の子プロセスを起動する。
//
// 子プロセスは拡張機能と同じプロセスグループのままにし、拡張機能が終わったら SIGKILL を受け取るようにする（Pdeathsig）。
// 本体が拡張機能を強制終了するとき（プロセスグループへの SIGKILL。internal/exthost の process.kill）は、同じプロセスグループなので一緒に終わる。
// 拡張機能のプロセスだけが SIGKILL で終わったとき（OOM の強制終了など）は、Pdeathsig で終わる。
// git check-ignore は読むだけなので、後始末を待たずに SIGKILL で終わらせてよい（DAP のデバッグアダプターと違い、SIGTERM にしない）。
//
// Pdeathsig は、子プロセスを起動したスレッドが終わったときにも送られる（golang/go#27505）。
// このため、起動は、ロックしたまま終わらない 1 つのスレッド（ext/childproc の OnSpawnThread）の上で行う。
func startChild(cmd *exec.Cmd) error {
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	return childproc.OnSpawnThread(cmd.Start)
}
