package main

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// TestBlameLineInTmux は、tmux（tmux -L の別のサーバー）の中で、配布物と同じ並びの本体と git の拡張機能を起動し、
// 保存していない行を足したバッファで <Leader>gb（git.blameLine）を打つと、カーソル行を最後に変えたコミットの短いハッシュ、作者、日時、
// メッセージの全文（複数の段落）がポップアップに出て、次のキーで消えることと、足した行ではまだコミットしていない行であることが出ることを確かめる。
// 追跡していないファイルでは、理由がメッセージの行に出る。端末多重化ソフトの中でも外でも同じに動くので、外（TMUX を外して起動）で確かめる。
//
// req: FR-441
func TestBlameLineInTmux(t *testing.T) {
	if testing.Short() {
		t.Skip("-short では実物の tmux を使うテストを飛ばす")
	}
	isolateGit(t)
	tmuxBin, err := exec.LookPath("tmux")
	if err != nil {
		t.Skip("tmux が無い")
	}
	editor := buildDist(t)
	repo := newRepo(t, map[string]string{"a.txt": "one\ntwo\nthree\n"})
	writeTestFiles(t, repo, map[string]string{"a.txt": "one\nTWO\nthree\n"})
	commit := commitAs(t, repo, "Bob", "2026-12-17T10:20:30+0900", "change two\n\nbody paragraph\n")
	writeTestFiles(t, repo, map[string]string{"noeol.txt": "first\nlast"})
	commitAs(t, repo, "Carol", "2026-12-17T11:00:00+0900", "add noeol\n")
	writeTestFiles(t, repo, map[string]string{"u.txt": "u\n"})

	ts := &testTmux{t: t, bin: tmuxBin, name: fmt.Sprintf("vi-imitation-git-test-%d-%d", os.Getpid(), time.Now().UnixNano()), env: testEnv(t)}
	t.Cleanup(func() {
		k := exec.Command(tmuxBin, "-L", ts.name, "kill-server") //nolint:gosec // テスト用の tmux
		k.Env = ts.env
		_ = k.Run()
	})
	p := ts.run("new-session", "-d", "-s", "t", "-x", "120", "-y", "24", "-c", repo, "-P", "-F", "#{pane_id}",
		fmt.Sprintf("env -u TMUX -u TMUX_PANE -u HC_TERMINAL_ID -u HC_TERMINAL_SOCKET '%s' a.txt; sleep 600", editor))
	ts.waitPane(p, "a.txt を開いた画面", func(s string) bool { return strings.Contains(s, "TWO") })

	// 先頭に行を足し（保存しない）、TWO の行（3 行目）へ移って打つ。
	ts.run("send-keys", "-t", p, "-l", "Oadded")
	ts.run("send-keys", "-t", p, "Escape")
	ts.run("send-keys", "-t", p, "-l", "jj gb")
	popup := ts.waitPane(p, "blame のポップアップ", func(s string) bool { return strings.Contains(s, "body paragraph") })
	for _, want := range []string{commit[:7], "Bob", "2026-12-17 10:20 +0900", "change two"} {
		if !strings.Contains(popup, want) {
			t.Errorf("ポップアップに %q が無い:\n%s", want, popup)
		}
	}
	// 次のキーで消える。足した行（1 行目）では、まだコミットしていない行であることが出る。
	ts.run("send-keys", "-t", p, "-l", "gg")
	ts.waitPane(p, "ポップアップが消えた画面", func(s string) bool { return !strings.Contains(s, "body paragraph") })
	ts.run("send-keys", "-t", p, "-l", " gb")
	ts.waitPane(p, "まだコミットしていない行の表示", func(s string) bool { return strings.Contains(s, uncommittedText) })

	// 追跡していないファイルでは、理由がメッセージの行に出る。
	ts.run("send-keys", "-t", p, ":e u.txt", "Enter")
	ts.waitPane(p, "u.txt を開いた画面", func(s string) bool { return strings.Contains(s, "/u.txt") })
	ts.run("send-keys", "-t", p, "-l", " gb")
	ts.waitPane(p, "追跡していないことの知らせ", func(s string) bool { return strings.Contains(s, "追跡していないファイル") })

	// 末尾に改行の無いファイルを編集せずに開き（既定の fixendofline で、本体は書き出すときに改行を足す）、最後の行で打つと、
	// まだコミットしていない行でなく、そのファイルをコミットしたコミットが出る（PR #708 のレビューの必須 1）。
	ts.run("send-keys", "-t", p, ":e noeol.txt", "Enter")
	ts.waitPane(p, "noeol.txt を開いた画面", func(s string) bool { return strings.Contains(s, "/noeol.txt") })
	ts.run("send-keys", "-t", p, "-l", "G gb")
	ts.waitPane(p, "改行の無いファイルの最後の行の blame", func(s string) bool { return strings.Contains(s, "add noeol") })
	ts.run("send-keys", "-t", p, "-l", "gg")
	ts.waitPane(p, "ポップアップが消えた画面", func(s string) bool { return !strings.Contains(s, "add noeol") })

	// 引数を付けたときと、ファイルでないバッファでは、理由がメッセージの行に出る。
	ts.run("send-keys", "-t", p, ":git.blameLine foo", "Enter")
	ts.waitPane(p, "引数を断った知らせ", func(s string) bool { return strings.Contains(s, "git.blameLine: 引数を取らない") })
	ts.run("send-keys", "-t", p, ":help", "Enter")
	ts.waitPane(p, "ヘルプ", func(s string) bool { return !strings.Contains(s, "/noeol.txt") })
	ts.run("send-keys", "-t", p, "-l", " gb")
	ts.waitPane(p, "ファイルでないバッファの知らせ", func(s string) bool {
		return strings.Contains(s, "ファイルでないバッファは、blame できません")
	})
	ts.run("send-keys", "-t", p, ":qa!", "Enter")
}
