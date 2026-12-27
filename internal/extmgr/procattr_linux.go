//go:build linux

package extmgr

import (
	"os/exec"
	"syscall"

	"github.com/piplupflipper/vi-imitation/ext/childproc"
)

// start は、git と go の子プロセスを起動する（基本設計 5.6）。
//
// 本体の他の子プロセスと同じく、子プロセスは別のプロセスグループにし（Setpgid）、
// 本体が終わったら SIGKILL を受け取るようにする（Pdeathsig）。
// go build は compile や link を孫のプロセスとして起動するので、取り消し（ctx の終わり）では
// プロセスグループ全体へ SIGKILL を送る（cmd.Cancel）。
//
// Pdeathsig は、子プロセスを起動したスレッドが終わったときにも送られる（golang/go#27505）。
// このため、起動は、ロックしたまま終わらない 1 つのスレッド（ext/childproc の OnSpawnThread）の上で行う。
func start(cmd *exec.Cmd) error {
	return startWith(cmd, syscall.SIGKILL)
}

// startTerm は、start の SIGKILL を SIGTERM にしたものである（StartTerm の doc）。
// 取り消しではプロセスグループ全体へ SIGTERM を送り、cmd.WaitDelay を過ぎても終わらなければ、os/exec が子プロセスを SIGKILL で止める。
func startTerm(cmd *exec.Cmd) error {
	return startWith(cmd, syscall.SIGTERM)
}

// startWith は、子プロセスを別のプロセスグループで起動し、呼び出したプロセスが終わったら sig を受け取るようにし、
// 取り消しではプロセスグループ全体へ sig を送る。
func startWith(cmd *exec.Cmd, sig syscall.Signal) error {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: sig}
	cmd.Cancel = func() error {
		return syscall.Kill(-cmd.Process.Pid, sig)
	}
	return childproc.OnSpawnThread(cmd.Start)
}
