package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/term/ptytest"
)

// TestTabSendAllFocusTmux は、tmux（tmux -L の別のサーバーに、tmux の client を 1 つ pty で attach したもの）の中で、
// vi-imitation をペインのコマンドにして開いた client から :tab.sendall を打つと、そのペインが閉じた後も、
// フォーカスが送り先のペインにあることを確かめる（FR-409。PR #644 のレビューの必須 1）。
//
// tmux の FocusPane は、送る元のペインから tmux の client を引く。送る元の client が先に終わってペインが閉じると引けず、
// tmux は直前に選んでいたペイン（ここでは C）へフォーカスを戻していた。
//
// req: FR-409
func TestTabSendAllFocusTmux(t *testing.T) {
	runtime := shortRuntimeDir(t)
	xdg := t.TempDir()
	env := append(muxFreeEnv(), envRunMain+"=1", "XDG_RUNTIME_DIR="+runtime,
		"XDG_CONFIG_HOME="+filepath.Join(xdg, "config"), "XDG_DATA_HOME="+filepath.Join(xdg, "data"))
	ts := newTestTmuxServer(t, env)
	dir := t.TempDir()
	pathA, pathB := filepath.Join(dir, "a.txt"), filepath.Join(dir, "b.txt")
	for _, p := range []string{pathA, pathB} {
		if err := os.WriteFile(p, []byte(filepath.Base(p)+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	eB := newTmuxEditor(t, dir, "eB")
	// C は編集の client でないペイン。A は vi-imitation をペインのコマンドにして開く（終わるとペインが閉じる）。
	pC := ts.run(t, "new-session", "-d", "-s", "t", "-x", "200", "-y", "50", "-P", "-F", "#{pane_id}", "sleep 600")
	pA := ts.run(t, "split-window", "-d", "-t", pC, "-P", "-F", "#{pane_id}", "exec "+shellQuoteArgs([]string{os.Args[0], pathA}))
	pB := ts.run(t, "split-window", "-d", "-h", "-t", pC, "-P", "-F", "#{pane_id}", eB.command(pathB))
	killServersAtCleanup(t, unitSocket(runtime, ts.run(t, "display-message", "-p", "-t", pC, "#{socket_path}:#{window_id}")))
	ts.waitPane(t, pA, "NORMAL")
	ts.waitPane(t, pB, "NORMAL")

	// tmux の client を attach する（FocusPane が送る元のペインから tmux の client を引く形にするため）。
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

	// C を選んでから A を選ぶ（A が閉じると、tmux は直前のペインの C へ戻す）。
	ts.run(t, "select-pane", "-t", pC)
	ts.run(t, "select-pane", "-t", pA)
	ts.run(t, "send-keys", "-t", pA, ":tab.sendall", "Enter")
	ts.waitPane(t, pB, "a.txt")
	deadline = time.Now().Add(10 * time.Second)
	for strings.Contains(ts.run(t, "list-panes", "-t", pC, "-F", "#{pane_id}"), pA) {
		if time.Now().After(deadline) {
			t.Fatalf("A のペインが閉じない。画面:\n%s", ts.run(t, "capture-pane", "-p", "-J", "-t", pA))
		}
		time.Sleep(20 * time.Millisecond)
	}
	if active := ts.run(t, "display-message", "-p", "-t", pB, "#{pane_active}"); active != "1" {
		t.Errorf("送り先 B のペインにフォーカスが無い（アクティブなペイン = %s）", ts.run(t, "list-panes", "-t", pC, "-F", "#{pane_id} #{pane_active}"))
	}

	ts.run(t, "send-keys", "-t", pB, ":qa!", "Enter")
	if status := eB.wait(t); status != 0 {
		t.Errorf("B の終了コード = %d。標準エラー出力: %q", status, eB.stderr())
	}
}
