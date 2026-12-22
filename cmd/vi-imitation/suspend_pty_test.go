package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/piplupflipper/vi-imitation/internal/term/ptytest"
)

// shellPrompt は、テストの対話のシェルのプロンプトである。
const shellPrompt = "SHELL> "

// shellArgs は、利用者の設定を読まず、readline を使わない対話の bash を起動する引数である。
var shellArgs = []string{"--norc", "--noprofile", "--noediting", "-i"}

// shellEnv は、対話のシェルの環境である。home に利用者のものでないディレクトリを渡す（bash の履歴のファイルを利用者のホームに作らない）。
func shellEnv(home string, env ...string) []string {
	e := append(muxFreeEnv(), envRunMain+"=1", "HOME="+home, "HISTFILE="+os.DevNull, "PS1="+shellPrompt,
		"XDG_CONFIG_HOME="+filepath.Join(home, "config"), "XDG_DATA_HOME="+filepath.Join(home, "data"))
	return append(e, env...)
}

// startShell は、偽の端末の上で、ジョブ制御のある対話の bash を起動し、プロンプトが出るまで待つ。
func startShell(t *testing.T, home string, env ...string) *editorProc {
	t.Helper()
	bin, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash が無い")
	}
	master, tty := ptytest.Open(t, 80, 24)
	cmd := exec.Command(bin, shellArgs...) //nolint:gosec // テストの対話のシェルである
	cmd.Env = shellEnv(home, env...)
	cmd.Dir = home
	cmd.Stdin, cmd.Stdout, cmd.Stderr = tty, tty, tty
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 1}
	p := &editorProc{cmd: cmd, master: master, tty: tty, out: ptytest.StartCapture(master), done: make(chan error, 1)}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { p.done <- cmd.Wait() }()
	sid := cmd.Process.Pid
	t.Cleanup(func() {
		// 失敗したテストで止まったまま残ったプロセスも、このセッションのものだけを終わらせる。
		for _, pid := range sessionPIDs(t, sid) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
		select {
		case err := <-p.done:
			if err != nil {
				t.Logf("後始末で止めたシェル: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Error("後始末でシェルが終わらない")
		}
	})
	p.out.WaitForString(t, shellPrompt)
	return p
}

// sessionPIDs は、セッション sid にいるプロセスの ID を返す。
func sessionPIDs(t *testing.T, sid int) []int {
	t.Helper()
	ents, err := os.ReadDir("/proc")
	if err != nil {
		t.Fatal(err)
	}
	var pids []int
	for _, e := range ents {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		if s, err := unix.Getsid(pid); err == nil && s == sid {
			pids = append(pids, pid)
		}
	}
	return pids
}

// foregroundJob は、端末の前面のプロセスグループが、シェルのものでなくなるのを待ち、そのプロセスグループのプロセスの ID を返す。
func (p *editorProc) foregroundJob(t *testing.T) []int {
	t.Helper()
	shell := p.cmd.Process.Pid
	pgrp := 0
	p.out.WaitFor(t, "シェルのジョブが前面になる", func(string) bool {
		// テストのプロセスは制御端末が違うので TIOCGPGRP を使えない。シェルの stat の 8 つ目の欄（tpgid）を読む。
		b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", shell))
		if err != nil {
			return false
		}
		f := strings.Fields(string(b[strings.LastIndexByte(string(b), ')')+1:]))
		if len(f) < 6 {
			return false
		}
		pgrp, err = strconv.Atoi(f[5])
		return err == nil && pgrp != shell && pgrp > 0
	})
	var pids []int
	for _, pid := range sessionPIDs(t, shell) {
		if g, err := unix.Getpgid(pid); err == nil && g == pgrp {
			pids = append(pids, pid)
		}
	}
	return pids
}

// waitEditor は、mark より後に代替画面に入り、want が描かれるのを待つ。
// 続いた直後は、止まる前に作られた画面（コマンドラインの途中など）を描いてから今の画面との差分を描くことがある。
// 差分では語が分かれて出るので、want には、止まる前から変わらない語を渡す。
func (p *editorProc) waitEditor(t *testing.T, mark int, want string) {
	t.Helper()
	p.out.WaitFor(t, "エディタの画面の "+want, func(out string) bool {
		rest := out[mark:]
		i := strings.LastIndex(rest, "\x1b[?1049h")
		return i >= 0 && strings.Contains(rest[i:], want)
	})
}

// suspendAndResume は、keys で前面のジョブの全体が止まってシェルに戻り、シェルでコマンドを使え、fg で続いて want を描き直すことを確かめる。
// before は、エディタを起動する前の端末の設定である。
func (p *editorProc) suspendAndResume(t *testing.T, keys, want string, before unix.Termios) {
	t.Helper()
	job := p.foregroundJob(t)
	mark := len(p.out.String())
	p.write(t, keys)
	for _, pid := range job {
		waitState(t, pid, 'T')
	}
	p.out.WaitFor(t, fmt.Sprintf("%q の後のプロンプト", keys), func(out string) bool {
		rest := out[mark:]
		i := strings.LastIndex(rest, "\x1b[?1049l")
		return i >= 0 && strings.Contains(rest[i:], shellPrompt)
	})
	if got := ptytest.Termios(t, p.tty); got != before {
		t.Errorf("%q で止まっている間の端末の設定が戻っていない:\n before %+v\n got    %+v", keys, before, got)
	}
	mid := len(p.out.String())
	p.write(t, "echo mid-$((40+2))\n")
	p.out.WaitFor(t, "止まっている間のシェルのコマンド", func(out string) bool {
		_, after, ok := strings.Cut(out[mid:], "mid-42")
		return ok && strings.Contains(after, shellPrompt)
	})
	mark = len(p.out.String())
	p.write(t, "fg\n")
	p.waitEditor(t, mark, want)
	if rest := p.out.String()[mark:]; !strings.Contains(rest, "\x1b[2J") {
		t.Errorf("%q の後の fg で全体を描き直していない: %q", keys, rest)
	}
	if raw := ptytest.Termios(t, p.tty); raw.Lflag&(unix.ICANON|unix.ECHO|unix.ISIG) != 0 {
		t.Errorf("%q の後の fg で raw モードでない: lflag=%#x", keys, raw.Lflag)
	}
}

// exitShell は、シェルを終わらせ、セッションにプロセスが残っていないことを確かめる。
func (p *editorProc) exitShell(t *testing.T) {
	t.Helper()
	sid := p.cmd.Process.Pid
	// 前のジョブの間に送ると、端末の設定を戻すときに読まれずに捨てられうるので、プロンプトを待つ。
	p.out.WaitFor(t, "最後のプロンプト", func(out string) bool { return strings.HasSuffix(out, shellPrompt) })
	p.write(t, "exit 0\n")
	if err := p.wait(t); err != nil {
		t.Errorf("シェルの終了 = %v。出力: %q", err, p.out.String())
	}
	p.done <- nil // 後始末が待つ
	if left := sessionPIDs(t, sid); len(left) != 0 {
		t.Errorf("シェルの後に残ったプロセス: %v", left)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// 対話のシェルから起動したエディタは、<C-z>、:suspend、:stop で、端末を戻してから止まってシェルに戻り、fg で続いて全体を描き直す。
// ビジュアルモードからは、ノーマルモードに戻って止まる。未保存の変更、レジスター、アンドゥは、止める前後で残る。
//
// req: FR-453
func TestSuspendFromShellInPTY(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.txt")
	const text = "one\nunchanged\n"
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	p := startShell(t, t.TempDir())
	before := ptytest.Termios(t, p.tty)
	mark := len(p.out.String())
	p.write(t, shellQuoteArgs([]string{os.Args[0], path})+"\n")
	p.waitEditor(t, mark, "unchanged")
	p.write(t, "Ohello\x1byy")
	// 打った文字は、描く時機によって分かれて出るので、yy がクリップボードへ送る列（"hello\n" の base64）を待つ。
	p.out.WaitForString(t, "\x1b]52;c;aGVsbG8K")
	for _, keys := range []string{"\x1a", ":suspend\r", ":sus!\r", ":stop\r", ":st!\r", "v\x1a", "V\x1a"} {
		p.suspendAndResume(t, keys, "unchanged", before)
	}
	if got := readFile(t, path); got != text {
		t.Errorf("止めただけで保存した: %q", got)
	}
	// レジスターの行を貼って保存し、貼り付けと入力をアンドゥして保存する。
	// 最後の V<C-z> の後にビジュアルモードのままなら、p は選んだ行を置き換えるので、行が増えない。
	p.write(t, "p:w\r")
	p.out.WaitFor(t, "保存", func(string) bool { b, _ := os.ReadFile(path); return string(b) == "hello\nhello\n"+text })
	p.write(t, "uuggOx\x1b:wq\r")
	p.out.WaitFor(t, "アンドゥの後の保存", func(string) bool { b, _ := os.ReadFile(path); return string(b) == "x\n"+text })
	p.exitShell(t)
}

// エディタを子として起動したスクリプトの中でも、<C-z> でスクリプトごと止まってシェルに戻り、fg で続く。
//
// req: FR-453
func TestSuspendInScriptInPTY(t *testing.T) {
	dir := t.TempDir()
	path, script := filepath.Join(dir, "a.txt"), filepath.Join(dir, "edit.sh")
	if err := os.WriteFile(script, []byte("\"$1\" \"$2\"\necho \"script-$?-end\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := startShell(t, t.TempDir())
	before := ptytest.Termios(t, p.tty)
	mark := len(p.out.String())
	p.write(t, shellQuoteArgs([]string{"sh", script, os.Args[0], path})+"\n")
	p.waitEditor(t, mark, "a.txt")
	if job := p.foregroundJob(t); len(job) < 2 {
		t.Fatalf("前面のジョブ = %v, want スクリプトとエディタ（テストの前提）", job)
	}
	p.suspendAndResume(t, "\x1a", "a.txt", before)
	p.write(t, "iscript\x1b:wq\r")
	p.out.WaitForString(t, "script-0-end")
	if got := readFile(t, path); got != "script\n" {
		t.Errorf("保存した内容 = %q", got)
	}
	p.exitShell(t)
}

// git commit が起動したエディタでも、<C-z> で git ごと止まってシェルに戻り、fg で続けてコミットできる。
//
// req: FR-453
func TestSuspendInGitCommitInPTY(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git が無い")
	}
	repo := t.TempDir()
	ed := shellQuoteArgs([]string{os.Args[0]})
	p := startShell(t, t.TempDir(), append(gitEnv(), "EDITOR="+ed, "VISUAL="+ed, "GIT_EDITOR="+ed)...)
	before := ptytest.Termios(t, p.tty)
	p.write(t, "cd "+shellQuoteArgs([]string{repo})+" && git init -q && echo hi >a.txt && git add a.txt && echo ready-$((1+1))\n")
	p.out.WaitForString(t, "ready-2")
	mark := len(p.out.String())
	p.write(t, "git commit\n")
	p.waitEditor(t, mark, "COMMIT_EDITMSG")
	p.suspendAndResume(t, "\x1a", "COMMIT_EDITMSG", before)
	p.write(t, "ggOafter the suspend\x1b:wq\r")
	p.out.WaitFor(t, "コミットの後のプロンプト", func(out string) bool {
		return strings.Contains(out, "1 file changed") && strings.HasSuffix(out, shellPrompt)
	})
	mark = len(p.out.String())
	p.write(t, "git log --format='log=%s=' | cat\n")
	p.out.WaitFor(t, "コミットの件名", func(out string) bool { return strings.Contains(out[mark:], "log=after the suspend=") })
	p.exitShell(t)
}

// シェルを通さずに起動したエディタは、<C-z> と :suspend で止まらず、画面も切り替えずに理由を知らせ、続けて編集できる。
//
// req: FR-454
func TestSuspendWithoutShellInPTY(t *testing.T) {
	for _, keys := range []string{"\x1a", ":suspend\r"} {
		path := filepath.Join(t.TempDir(), "a.txt")
		p := startEditor(t, path)
		before := ptytest.Termios(t, p.tty)
		p.out.WaitForString(t, "NORMAL")
		p.write(t, keys)
		p.out.WaitForString(t, "続けさせるシェルがありません")
		p.write(t, "iab\x1b:w\r")
		p.out.WaitFor(t, "続けて編集した内容の保存", func(string) bool { b, _ := os.ReadFile(path); return string(b) == "ab\n" })
		if out := p.out.String(); strings.Contains(out, "\x1b[?1049l") {
			t.Errorf("%q: 止まらないのに画面を切り替えた: %q", keys, out)
		}
		p.write(t, ":q\r")
		if err := p.wait(t); err != nil {
			t.Fatalf("エディタの終了 = %v", err)
		}
		p.checkRestored(t, before)
	}
}

// 1 つのプロセスの構成（FR-60）で、拡張機能の生存確認の間隔と期限の和（5 秒と 2 秒）より長く止めても、
// 続いた後に、拡張機能は同じプロセスのまま使える。
//
// req: FR-453
func TestSuspendKeepsExtensionInPTY(t *testing.T) {
	home := t.TempDir()
	installExtension(t, home, "acp")
	agent := filepath.Join(t.TempDir(), "fakeagent")
	goBuild(t, agent, "./"+filepath.ToSlash(filepath.Join("..", "vi-imitation-ext-acp", "testdata", "fakeagent")))
	writeConfig(t, home, `{ "extensions": { "settings": { "acp": { "agent": { "command": `+strconv.Quote(agent)+` } } } } }`)
	p := startShell(t, home)
	mark := len(p.out.String())
	p.write(t, shellQuoteArgs([]string{os.Args[0], filepath.Join(t.TempDir(), "a.txt")})+"\n")
	p.waitEditor(t, mark, "a.txt")
	p.write(t, `:output|acp.prompt {"op":"hello"}`+"\r")
	p.out.WaitForString(t, "world.")
	ext := extensionPIDs(t, p.cmd.Process.Pid)
	if len(ext) == 0 {
		t.Fatal("拡張機能のプロセスが無い")
	}
	job := p.foregroundJob(t)
	p.write(t, "\x1a")
	for _, pid := range job {
		waitState(t, pid, 'T')
	}
	time.Sleep(7500 * time.Millisecond) // 期限より長く止める
	mark = len(p.out.String())
	p.write(t, "fg\n")
	p.waitEditor(t, mark, "a.txt")
	time.Sleep(500 * time.Millisecond) // 続いた直後の生存確認が終わるのを待つ
	if got := extensionPIDs(t, p.cmd.Process.Pid); fmt.Sprint(got) != fmt.Sprint(ext) {
		t.Errorf("続いた後の拡張機能のプロセス = %v, want %v のまま", got, ext)
	}
	p.write(t, `:acp.prompt {"op":"permission"}`+"\r")
	p.out.WaitForString(t, "エージェントが権限を求めている")
	p.write(t, "1")
	p.out.WaitForString(t, `"optionId":"allow-once"`)
	p.write(t, ":q\r")
	p.out.WaitFor(t, "エディタの終わり", func(out string) bool {
		return strings.LastIndex(out, "\x1b[?1049l") > strings.LastIndex(out, "\x1b[?1049h")
	})
	p.exitShell(t)
}

// extensionPIDs は、シェル shell のセッションにいる、テストが置いた拡張機能のプロセスの ID を返す。
func extensionPIDs(t *testing.T, shell int) []int {
	t.Helper()
	var pids []int
	for _, pid := range sessionPIDs(t, shell) {
		b, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
		if err == nil && strings.Contains(strings.SplitN(string(b), "\x00", 2)[0], "vi-imitation-ext-acp") {
			pids = append(pids, pid)
		}
	}
	return pids
}

// tmux の中の、同じ server の 2 つの client の片方が止まっていても、もう片方は編集も終了もできる。
// 止まっている client のタブのファイルを開こうとすると、止まっていることを知らせ、fg の後は知らせない。
//
// req: FR-453, FR-455
func TestSuspendOtherClientTmux(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash が無い")
	}
	runtime, home := shortRuntimeDir(t), t.TempDir()
	ts := newTestTmuxServer(t, shellEnv(home, "XDG_RUNTIME_DIR="+runtime))
	dir := t.TempDir()
	pathA, pathB, pathC := filepath.Join(dir, "a.txt"), filepath.Join(dir, "b.txt"), filepath.Join(dir, "c.txt")
	p1 := ts.run(t, "new-session", "-d", "-s", "t", "-x", "300", "-y", "50", "-P", "-F", "#{pane_id}",
		// tmux がペインのコマンドを起動するシェルは、対話でないので PS1 を消す
		shellQuoteArgs(append([]string{"env", "PS1=" + shellPrompt, bash}, shellArgs...)))
	sock := unitSocket(runtime, ts.run(t, "display-message", "-p", "-t", p1, "#{socket_path}:#{window_id}"))
	killServersAtCleanup(t, sock)
	ts.waitPane(t, p1, strings.TrimSpace(shellPrompt)) // capture-pane は行末の空白を落とす
	ts.run(t, "send-keys", "-t", p1, shellQuoteArgs([]string{os.Args[0], pathA}), "Enter")
	ts.waitPane(t, p1, "NORMAL")
	e2 := newTmuxEditor(t, dir, "e2")
	p2 := ts.run(t, "split-window", "-d", "-t", p1, "-P", "-F", "#{pane_id}", e2.command(pathB))
	ts.waitPane(t, p2, "NORMAL")
	servers := waitServers(t, sock, 1)

	const note = "背面で止まっています"
	screen := func(p string) string { return ts.run(t, "capture-pane", "-p", "-J", "-t", p) }
	waitNoNote := func(want string) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for s := screen(p2); !strings.Contains(s, want) || strings.Contains(s, note); s = screen(p2) {
			if time.Now().After(deadline) {
				t.Fatalf("%q が、止まっている知らせなしで出ない。画面:\n%s", want, s)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	ts.run(t, "send-keys", "-t", p2, ":e "+pathA, "Enter")
	waitNoNote("のタブです")

	ts.run(t, "send-keys", "-t", p1, "C-z")
	ts.waitPane(t, p1, "Stopped")
	ts.run(t, "send-keys", "-t", p2, ":e "+pathA, "Enter")
	ts.waitPane(t, p2, note)
	// 止まっている client のファイルを引数にして、3 つ目の client を起動する
	e3 := newTmuxEditor(t, dir, "e3")
	p3 := ts.run(t, "split-window", "-d", "-h", "-t", p2, "-P", "-F", "#{pane_id}", e3.command(pathC, pathA))
	ts.waitPane(t, p3, note)
	ts.run(t, "send-keys", "-t", p3, ":q", "Enter")
	if status := e3.wait(t); status != 0 {
		t.Errorf("止まっている間に終えた client の終了コード = %d: %s", status, e3.stderr())
	}
	ts.run(t, "send-keys", "-t", p2, "iother", "Escape")
	ts.waitPane(t, p2, "other")
	ts.run(t, "send-keys", "-t", p2, ":w", "Enter")
	deadline := time.Now().Add(10 * time.Second)
	for b, _ := os.ReadFile(pathB); string(b) != "other\n"; b, _ = os.ReadFile(pathB) {
		if time.Now().After(deadline) {
			t.Fatalf("止まっている間に保存できない: %q", b)
		}
		time.Sleep(20 * time.Millisecond)
	}

	// fg の後は、元の文に戻る
	ts.run(t, "send-keys", "-t", p1, "fg", "Enter")
	ts.waitPane(t, p1, "NORMAL")
	time.Sleep(200 * time.Millisecond) // 続いた知らせが server に届くのを待つ
	ts.run(t, "send-keys", "-t", p2, ":e "+pathA, "Enter")
	waitNoNote("のタブです")

	// もう一度止めて、もう片方を終える。止まっている client の server は残る
	ts.run(t, "send-keys", "-t", p1, "C-z")
	ts.waitPane(t, p1, "Stopped")
	ts.run(t, "send-keys", "-t", p2, ":q", "Enter")
	if status := e2.wait(t); status != 0 {
		t.Errorf("もう片方の client の終了コード = %d: %s", status, e2.stderr())
	}
	if got := serverPIDs(t, sock); len(got) != 1 || got[0] != servers[0] {
		t.Errorf("server = %v, want %v のまま", got, servers)
	}
	ts.run(t, "send-keys", "-t", p1, "fg", "Enter")
	ts.waitPane(t, p1, "NORMAL")
	ts.run(t, "send-keys", "-t", p1, ":q", "Enter")
	waitServerGone(t, sock)
}
