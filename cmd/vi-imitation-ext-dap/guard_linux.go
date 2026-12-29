//go:build linux

package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// この節は、デバッグアダプターを見張るプロセス（見張り）である（#408 のレビューの必須 1）。
//
// 拡張機能は、アダプターを直に起動せず、自分の実行ファイルを guardArg を付けて起動し、その見張りにアダプターを起動させる。
// 見張りは、Linux の子の回収役（PR_SET_CHILD_SUBREAPER）になるので、アダプターが起動したデバッグ対象は、アダプターが先に終わっても
// 見張りの子として残る。見張りは次のときに、アダプターとその下のプロセス（子孫）をすべて止める。
//
//   - SIGTERM などを受けたとき。拡張機能が SIGKILL で終わったときも、見張りは Pdeathsig の SIGTERM を受ける（startAdapter）
//   - アダプターが終わったとき。残った子孫（アダプターが別のプロセスグループで起動し、置いていったデバッグ対象）を止める。
//     ただし知らせの口（guardNotifyArg）を渡されたときは、口を閉じてアダプターの終わりを知らせ、子孫は、拡張機能から SIGTERM を
//     受けるか、子孫が自分で終わるまで残す（#677。拡張機能は、#677 の前にアダプターが終わっていた時点に SIGTERM を送る）
//
// vscode-js-debug の dapDebugServer.js（node）は、SIGTERM の既定の動作で終わり、起動したデバッグ対象の node を残す
// （2026-11-25 のレビューで、拡張機能へ SIGKILL を送って確かめた）。dlv と debugpy は SIGTERM で自分のデバッグ対象を止めるが、
// どのアダプターでも残らないように、見張りで揃える。
// 止めるときは、先にアダプターへ SIGTERM を送り、guardGrace の間に自分で後始末をさせる（dlv はビルドした実行ファイルを消す）。
// その後に、残った子孫へ SIGKILL を送る。
// attach の相手（アダプターの子孫でないプロセス）は止めない。

// guardArg は、見張りとして起動するときの最初の引数である。続けて（guardNotifyArg と guardPortArg と）-- とアダプターのコマンドと引数を渡す。
const guardArg = "--vi-imitation-ext-dap-guard"

// guardNotifyArg は、見張りに、ファイル記述子 3 を知らせの口として渡したことを表す引数である（#677）。
// 見張りは、アダプターが（SIGTERM などで止められずに）終わったら口を閉じて拡張機能へ知らせ、残った子孫（デバッグ対象が置いていった
// プロセス）は、すぐに止めずに、拡張機能が SIGTERM を送るか、子孫が無くなるまで残す。拡張機能は、口が閉じたらアダプターが終わったと
// 見て後始末を進め、#677 の前にアダプターが終わっていた時点（後始末の timeouts.stop の後）か、次のデバッグを始めるときに
// 見張りへ SIGTERM を送る（debugger.lingerAdapter）。アダプターを早く終わらせても、子孫を止める時点を前と同じにするためである。
const guardNotifyArg = "--notify"

// guardNotifyFD は、知らせの口のファイル記述子である（exec.Cmd の ExtraFiles の最初）。
const guardNotifyFD = 3

// guardPortArg は、見張りに、続く引数が、アダプターに待ち受けさせるポート（serverPort。adapterProcess の port）であることを表す引数である。
//
// 見張りは、起動したコマンドをアダプターとして扱う。コマンドが、アダプターを子として起動して待つもの（exec しないシェルのスクリプト、npx など）
// だと、それだけを止めても、アダプターは次の接続を待ち続け、デバッグ対象が置いていった子孫と見分けられない。
// ポートを渡されていれば、アダプターだけを止めるときに、そのポートのソケットを持つ子孫も、アダプターとして止める（portHolders）。
// 接続を閉じれば終わるつなぎ方（stdio と clientSocket）では渡さない。
const guardPortArg = "--port"

// guardStopAdapterSignal は、見張りに、子孫を残してアダプターだけを止めさせるシグナルである（#677。session.hurryEnd と
// session.stopServerPortAdapter）。
const guardStopAdapterSignal = syscall.SIGUSR1

// stopAdapterOnly は、見張り guard に、デバッグ対象が置いていった子孫を残してアダプターだけを止めさせる（#677）。
func stopAdapterOnly(guard *os.Process) error { return guard.Signal(guardStopAdapterSignal) }

// guardGrace は、見張りがアダプターへ SIGTERM を送ってから、子孫へ SIGKILL を送るまでの猶予である（仮）。
// 拡張機能が見張りを強制終了する猶予（killGrace、shutdownKillGrace）より短くする。
const guardGrace = 500 * time.Millisecond

// prSetChildSubreaper は、prctl(2) の PR_SET_CHILD_SUBREAPER である。
const prSetChildSubreaper = 36

// guardAvailable は、アダプターを見張りの下で起動するかである。
const guardAvailable = true

// guardCommand は、アダプター p を見張りの下で起動するコマンドを作る。
// p.command は、ここで PATH から探すか、パスなら実行できるかを確かめる（見つからない誤りを、見張りを起動する前に返すため）。
// 相対パスは、アダプターの作業ディレクトリから解く（exec.Cmd の Dir と同じ）。
func guardCommand(p adapterProcess) (*exec.Cmd, error) {
	command := p.command
	if strings.ContainsRune(command, filepath.Separator) && !filepath.IsAbs(command) && p.cwd != "" {
		command = filepath.Join(p.cwd, command)
	}
	path, err := exec.LookPath(command)
	if err != nil {
		return nil, err
	}
	if command, err = filepath.Abs(path); err != nil {
		return nil, err
	}
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	args := []string{guardArg, guardNotifyArg}
	if p.port != 0 {
		args = append(args, guardPortArg, strconv.Itoa(p.port))
	}
	args = append(append(args, "--", command), p.args...)
	return exec.Command(self, args...), nil //nolint:gosec // 拡張機能の実行ファイルを見張りとして起動する
}

// maybeRunGuard は、引数が見張りの起動（guardArg）なら、見張りとして動いて終了する。そうでなければ何もしない。
// main と、テストの TestMain の最初に呼ぶ。
func maybeRunGuard() {
	if len(os.Args) < 4 || os.Args[1] != guardArg {
		return
	}
	rest := os.Args[2:]
	notify := rest[0] == guardNotifyArg
	if notify {
		rest = rest[1:]
	}
	port := 0
	if len(rest) >= 2 && rest[0] == guardPortArg {
		port, _ = strconv.Atoi(rest[1])
		rest = rest[2:]
	}
	if len(rest) >= 2 && rest[0] == "--" {
		os.Exit(runGuard(rest[1:], notify, port))
	}
}

// runGuard は、argv のアダプターを起動して見張り、終了コードを返す。
// notify なら、ファイル記述子 guardNotifyFD を知らせの口として使う（guardNotifyArg の doc）。
// port は、アダプターに待ち受けさせるポート（guardPortArg の doc）で、無ければ 0 である。
func runGuard(argv []string, notify bool, port int) int {
	runtime.LockOSThread()
	var notifyW *os.File
	if notify {
		// アダプターとその子孫へ口を引き継がない。引き継ぐと、見張りが閉じても口が閉じない。
		syscall.CloseOnExec(guardNotifyFD)
		notifyW = os.NewFile(guardNotifyFD, "notify")
	}
	if _, _, errno := syscall.RawSyscall(syscall.SYS_PRCTL, prSetChildSubreaper, 1, 0); errno != 0 {
		fmt.Fprintf(os.Stderr, "guard: PR_SET_CHILD_SUBREAPER: %v\n", errno)
	}
	// 溜める数を 1 にすると、guardStopAdapterSignal を読む前に届いた SIGTERM を失い、残した子孫を止める者がいなくなる（signal.Notify は、
	// 溢れたシグナルを捨てる）。
	sigs := make(chan os.Signal, 16)
	signal.Notify(sigs, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP, guardStopAdapterSignal)
	cmd := exec.Command(argv[0], argv[1:]...) //nolint:gosec // 利用者が設定したデバッグアダプターを起動する
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	// アダプターは見張りと別のプロセスグループにし、見張りが SIGKILL で終わったら SIGTERM を受ける（startAdapter と同じ組）。
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGTERM}
	if err := cmd.Start(); err != nil {
		fmt.Fprintf(os.Stderr, "guard: %v\n", err)
		return 127
	}
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	stopAll := false
	select {
	case <-done:
	case sig := <-sigs:
		var holders []int
		if sig == guardStopAdapterSignal && port != 0 {
			// 止めた後ではソケットが閉じて見分けられないので、シグナルを送る前に調べる。
			holders = portHolders(descendants(os.Getpid()), port)
			holders = slices.DeleteFunc(holders, func(pid int) bool { return pid == cmd.Process.Pid })
		}
		deadline := time.Now().Add(guardGrace)
		for _, pid := range append(holders, cmd.Process.Pid) {
			_ = syscall.Kill(pid, syscall.SIGTERM)
		}
		waitHolders(holders, deadline)
		select {
		case <-done:
		case <-time.After(time.Until(deadline)):
			if sig == guardStopAdapterSignal {
				// アダプターだけを止める。アダプターのプロセスグループの子孫は、下の残す規則に従う。
				_ = syscall.Kill(cmd.Process.Pid, syscall.SIGKILL)
			} else {
				_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			}
			<-done
		}
		stopAll = sig != guardStopAdapterSignal
	}
	if notifyW != nil && !stopAll {
		// アダプターが終わったことを拡張機能へ知らせ、残った子孫は、SIGTERM などを受けるか、自分で終わるまで残す（#677）。
		// 知らせを受けた拡張機能は、接続の EOF を待つので、知らせる前に標準入出力を手放す（#781）。
		releaseStdio()
		_ = notifyW.Close()
		lingerDescendants(sigs)
	}
	killDescendants(os.Getpid())
	code := 1
	if cmd.ProcessState != nil && cmd.ProcessState.Exited() {
		code = cmd.ProcessState.ExitCode()
	}
	return code
}

// waitHolders は、見張りの子孫 pids（portHolders）が終わるまで待つ。deadline を過ぎても終わらなければ、SIGKILL を送る。
// pids は見張りの直接の子とは限らないので、子の終わりを受け取らずに、/proc で見る。
func waitHolders(pids []int, deadline time.Time) {
	for len(pids) > 0 {
		alive := descendants(os.Getpid())
		pids = slices.DeleteFunc(pids, func(pid int) bool { return !slices.Contains(alive, pid) })
		if time.Now().After(deadline) {
			for _, pid := range pids {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
			return
		}
		if len(pids) > 0 {
			time.Sleep(2 * time.Millisecond)
		}
	}
}

// portHolders は、pids のうち、自分の側のポートが port の TCP のソケット（待ち受けるものと、受けた接続）を持つプロセスを返す。
// デバッグ対象からアダプターへの接続は、相手の側のポートが port なので、当てはまらない。
// ソケットを引き継いだ子孫も返す。引き継いだ接続が開いたままだと、アダプターを止めても、拡張機能の読み取りが EOF に着かないためである。
// /proc を読めないプロセスは返さない。
func portHolders(pids []int, port int) []int {
	inodes := map[string]bool{}
	for _, table := range []string{"/proc/self/net/tcp", "/proc/self/net/tcp6"} {
		data, err := os.ReadFile(table)
		if err != nil {
			continue
		}
		suffix := fmt.Sprintf(":%04X", port)
		for line := range strings.Lines(string(data)) {
			// 2 つ目の欄が自分の側のアドレス（16 進の IP とポート）、10 個目の欄が inode である（proc(5)）。
			if f := strings.Fields(line); len(f) > 9 && strings.HasSuffix(f[1], suffix) && f[9] != "0" {
				inodes["socket:["+f[9]+"]"] = true
			}
		}
	}
	return slices.DeleteFunc(slices.Clone(pids), func(pid int) bool {
		dir := fmt.Sprintf("/proc/%d/fd", pid)
		fds, err := os.ReadDir(dir)
		if err != nil {
			return true
		}
		return !slices.ContainsFunc(fds, func(fd os.DirEntry) bool {
			to, err := os.Readlink(filepath.Join(dir, fd.Name()))
			return err == nil && inodes[to]
		})
	})
}

// releaseStdio は、見張りがアダプターと共に持つ標準入出力（stdio のアダプターでは DAP の接続）を手放す（#781）。
// 見張りは、アダプターが終わった後も子孫がいる間は残るので、開いたままだと、拡張機能の読み取りが EOF に着かない。
// 閉じずに /dev/null へ付け替えるのは、空いた 0〜2 の番号を後から開いたファイルが使い、見張りの標準エラー出力への書き込みが
// そこへ入るのを防ぐためである。付け替えられなければ、開いたまま続ける（拡張機能は eofGrace で打ち切る）。
func releaseStdio() {
	null, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		fmt.Fprintf(os.Stderr, "guard: %v\n", err)
		return
	}
	defer null.Close() //nolint:errcheck // 付け替えた後の元の口を閉じるだけで、失うデータが無い
	for fd := range 3 {
		for {
			if err := syscall.Dup3(int(null.Fd()), fd, 0); !errors.Is(err, syscall.EINTR) {
				break
			}
		}
	}
}

// lingerDescendants は、見張りの子孫（アダプターが終わった後に残った、デバッグ対象が置いていったプロセス）が無くなるか、
// SIGTERM などを受けるまで待つ。見張りの子になって終わったものは回収する。guardStopAdapterSignal は読み捨てる（#677）。
func lingerDescendants(sigs <-chan os.Signal) {
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		for {
			var ws syscall.WaitStatus
			if p, err := syscall.Wait4(-1, &ws, syscall.WNOHANG, nil); err != nil || p == 0 {
				break
			}
		}
		if len(descendants(os.Getpid())) == 0 {
			return
		}
		select {
		case sig := <-sigs:
			if sig != guardStopAdapterSignal {
				return
			}
		case <-tick.C:
		}
	}
}

// killDescendants は、pid の子孫のプロセスへ SIGKILL を送り、見張りの子になったものを回収する。
// 子孫は /proc の親のプロセス ID からたどる。止めた後に子孫が新しいプロセスを起こしうるので、子孫が無くなるまで数回繰り返す。
func killDescendants(pid int) {
	for range 5 {
		ds := descendants(pid)
		if len(ds) == 0 {
			return
		}
		for _, d := range ds {
			_ = syscall.Kill(d, syscall.SIGKILL)
		}
		deadline := time.Now().Add(time.Second)
		for time.Now().Before(deadline) {
			var ws syscall.WaitStatus
			p, err := syscall.Wait4(-1, &ws, syscall.WNOHANG, nil)
			if err != nil || p == 0 {
				if len(descendants(pid)) == 0 {
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
		}
	}
}

// descendants は、/proc を読み、pid の子孫（ゾンビを除く）のプロセス ID を返す。
func descendants(pid int) []int {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	children := map[int][]int{}
	for _, e := range entries {
		p, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		data, err := os.ReadFile(filepath.Join("/proc", e.Name(), "stat"))
		if err != nil {
			continue
		}
		// 2 つ目の欄（実行ファイルの名前）は括弧で囲まれ、空白を含みうるので、最後の ')' の後から読む。
		s := string(data)
		fields := strings.Fields(s[strings.LastIndexByte(s, ')')+1:])
		if len(fields) < 2 || fields[0] == "Z" {
			continue
		}
		ppid, err := strconv.Atoi(fields[1])
		if err != nil {
			continue
		}
		children[ppid] = append(children[ppid], p)
	}
	var out []int
	queue := []int{pid}
	for len(queue) > 0 {
		p := queue[0]
		queue = queue[1:]
		for _, c := range children[p] {
			out = append(out, c)
			queue = append(queue, c)
		}
	}
	return out
}
