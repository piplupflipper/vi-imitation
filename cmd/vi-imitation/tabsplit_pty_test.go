package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/term/ptytest"
)

// TestTabSplitTmux は、tmux（tmux -L の別のサーバーに、tmux の client を 1 つ pty で attach したもの）の中で、
// vi-imitation をペインのコマンドにして開いた client（A）から :tab.split を打ち、次を確かめる（FR-410）。
//
//   - 右（向きを省く）、下、左のそれぞれに新しいペインが開き、新しいペインへフォーカスが移り、そこの client がタブを引き取る。
//     未保存の変更の印（[+]）が残り、新しいペインで u を打つと切り出す前の変更が戻る
//   - 分割に失敗したら（tmux の no space for new pane）、タブは A に残り、A に誤りが出る
//   - 最後のタブを切り出すと A のペインは閉じ、フォーカスは新しいペインに残る（tmux が直前に選んでいたペインへ戻さない）
//
// req: FR-410
func TestTabSplitTmux(t *testing.T) {
	runtime := shortRuntimeDir(t)
	xdg := t.TempDir()
	env := append(muxFreeEnv(), envRunMain+"=1", "XDG_RUNTIME_DIR="+runtime,
		"XDG_CONFIG_HOME="+filepath.Join(xdg, "config"), "XDG_DATA_HOME="+filepath.Join(xdg, "data"))
	ts := newTestTmuxServer(t, env)
	dir := t.TempDir()
	var files []string
	for _, n := range []string{"a", "b", "c", "d"} {
		p := filepath.Join(dir, n+".txt")
		if err := os.WriteFile(p, []byte("content-"+n+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		files = append(files, p)
	}
	// C は編集の client でないペイン。A は vi-imitation をペインのコマンドにして開く（終わるとペインが閉じる）。
	pC := ts.run(t, "new-session", "-d", "-s", "t", "-x", "200", "-y", "50", "-P", "-F", "#{pane_id}", "sleep 600")
	pA := ts.run(t, "split-window", "-d", "-h", "-t", pC, "-P", "-F", "#{pane_id}", "exec "+shellQuoteArgs(append([]string{os.Args[0]}, files...)))
	killServersAtCleanup(t, unitSocket(runtime, ts.run(t, "display-message", "-p", "-t", pC, "#{socket_path}:#{window_id}")))
	ts.waitPane(t, pA, "content-a")

	// tmux の client を attach する（フォーカスのあるペインと、ペインが閉じたときの tmux の選び直しを、実物と同じにするため）。
	master, tty := ptytest.Open(t, 200, 50)
	attach := exec.Command(ts.bin, "-L", ts.name, "attach-session", "-t", "t") //nolint:gosec // テスト用の tmux
	attach.Env = append(slices.Clone(env), "TERM=xterm-256color")
	attach.Stdin, attach.Stdout, attach.Stderr = tty, tty, tty
	attach.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 1}
	out := ptytest.StartCapture(master)
	if err := attach.Start(); err != nil {
		t.Fatal(err)
	}
	attachDone := make(chan error, 1)
	go func() { attachDone <- attach.Wait() }()
	t.Cleanup(func() {
		_ = attach.Process.Kill()
		if err := <-attachDone; err != nil {
			t.Logf("後始末で止めた tmux の client: %v", err)
		}
	})
	deadline := time.Now().Add(10 * time.Second)
	for ts.run(t, "list-clients", "-F", "#{client_name}") == "" {
		if time.Now().After(deadline) {
			t.Fatalf("tmux の client が attach しない。出力: %q", tail(out.String()))
		}
		time.Sleep(20 * time.Millisecond)
	}

	known := []string{pC, pA}
	// newPane は、known に無いペインが開くのを待って返し、known に足す。
	newPane := func(what string) string {
		t.Helper()
		until := time.Now().Add(10 * time.Second)
		for {
			for _, p := range strings.Fields(ts.run(t, "list-panes", "-t", pC, "-F", "#{pane_id}")) {
				if !slices.Contains(known, p) {
					known = append(known, p)
					return p
				}
			}
			if time.Now().After(until) {
				t.Fatalf("%s: 新しいペインが開かない。A の画面:\n%s", what, ts.run(t, "capture-pane", "-p", "-J", "-t", pA))
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	num := func(pane, format string) int {
		t.Helper()
		n, err := strconv.Atoi(ts.run(t, "display-message", "-p", "-t", pane, format))
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	active := func(what, pane string) {
		t.Helper()
		if ts.run(t, "display-message", "-p", "-t", pane, "#{pane_active}") != "1" {
			t.Errorf("%s: 新しいペイン %s にフォーカスが無い（%s）", what, pane, ts.run(t, "list-panes", "-t", pC, "-F", "#{pane_id} #{pane_active}"))
		}
	}

	// 右（向きを省く）。未保存の変更のあるタブを切り出す。
	ts.run(t, "select-pane", "-t", pA)
	ts.run(t, "send-keys", "-t", pA, "x:tab.split", "Enter")
	p1 := newPane("右")
	ts.waitPane(t, p1, "ontent-a")
	ts.waitPane(t, p1, "a.txt [+]")
	active("右", p1)
	if num(p1, "#{pane_left}") <= num(pA, "#{pane_left}") {
		t.Errorf("右: 新しいペインが A の右に無い")
	}
	ts.run(t, "send-keys", "-t", p1, "u")
	ts.waitPane(t, p1, "content-a")
	ts.waitPane(t, pA, "content-b")

	// 下。
	ts.run(t, "select-pane", "-t", pA)
	ts.run(t, "send-keys", "-t", pA, ":tab.split down", "Enter")
	p2 := newPane("下")
	ts.waitPane(t, p2, "content-b")
	active("下", p2)
	if num(p2, "#{pane_top}") <= num(pA, "#{pane_top}") || num(p2, "#{pane_left}") != num(pA, "#{pane_left}") {
		t.Errorf("下: 新しいペインが A の下に無い")
	}
	ts.waitPane(t, pA, "content-c")

	// 左。
	ts.run(t, "select-pane", "-t", pA)
	ts.run(t, "send-keys", "-t", pA, ":tab.split left", "Enter")
	p3 := newPane("左")
	ts.waitPane(t, p3, "content-c")
	active("左", p3)
	if num(p3, "#{pane_left}") >= num(pA, "#{pane_left}") {
		t.Errorf("左: 新しいペインが A の左に無い")
	}
	ts.waitPane(t, pA, "content-d")

	// 分割の失敗。A の高さを 1 行にすると、tmux は下へ分割できない（no space for new pane）。タブは A に残る。
	ts.run(t, "select-pane", "-t", pA)
	ts.run(t, "resize-pane", "-t", pA, "-y", "1")
	ts.run(t, "send-keys", "-t", pA, ":tab.split down", "Enter")
	time.Sleep(500 * time.Millisecond)
	ts.run(t, "resize-pane", "-t", pA, "-y", "20")
	// A は 3 回の分割で幅が狭いので、誤りの文言（タブを新しいペインへ切り出せません: ...）は途中で切れる。
	ts.waitPane(t, pA, "タブを新しいペインへ切り")
	ts.waitPane(t, pA, "content-d")
	if panes := strings.Fields(ts.run(t, "list-panes", "-t", pC, "-F", "#{pane_id}")); len(panes) != len(known) {
		t.Errorf("分割の失敗: ペイン = %v, want %v", panes, known)
	}

	// 最後のタブを切り出すと、A のペインは閉じ、フォーカスは新しいペインに残る。
	// C を選んでから A を選ぶ（A が閉じたときにフォーカスが新しいペインに無ければ、tmux は直前のペインの C へ戻す）。
	ts.run(t, "select-pane", "-t", pC)
	ts.run(t, "select-pane", "-t", pA)
	ts.run(t, "send-keys", "-t", pA, ":tab.split", "Enter")
	p4 := newPane("最後のタブ")
	ts.waitPane(t, p4, "content-d")
	deadline = time.Now().Add(10 * time.Second)
	for slices.Contains(strings.Fields(ts.run(t, "list-panes", "-t", pC, "-F", "#{pane_id}")), pA) {
		if time.Now().After(deadline) {
			t.Fatalf("A のペインが閉じない。画面:\n%s", ts.run(t, "capture-pane", "-p", "-J", "-t", pA))
		}
		time.Sleep(20 * time.Millisecond)
	}
	// ペインが閉じた後に tmux がフォーカスを選び直す時間を置いてから見る。
	time.Sleep(200 * time.Millisecond)
	active("最後のタブ", p4)
}
