package main

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// TestFileHistoryInTmux は、tmux（tmux -L の別のサーバー）の中で、配布物と同じ並びの本体と git の拡張機能を起動し、
// 名前を変えたファイルで <Leader>gh（git.fileHistory）を打つと、そのファイルを変えたコミットが新しい順に一覧に出て、
// 名前を変える前のコミットを選ぶと、当時のパスの版が左に、今のファイルが右に並び、フォーカスが右のファイルのペインにあることを確かめる。
// 右のファイルのペインからも、左の版のペインからも、続けて別のコミットを選ぶと、版のペインが入れ替わるだけでペインが増えない。
//
// req: FR-442
func TestFileHistoryInTmux(t *testing.T) {
	if testing.Short() {
		t.Skip("-short では実物の tmux を使うテストを飛ばす")
	}
	isolateGit(t)
	tmuxBin, err := exec.LookPath("tmux")
	if err != nil {
		t.Skip("tmux が無い")
	}
	editor := buildDist(t)
	repo := newRepo(t, map[string]string{"old.txt": "one\ntwo\nthree\nfour\nfive\n", "other.txt": "o\n"})
	writeTestFiles(t, repo, map[string]string{"old.txt": "one\nTWO\nthree\nfour\nfive\n"})
	c2 := commitAs(t, repo, "Alice", "2026-12-01T10:00:00+0900", "second change\n")
	runGit(t, repo, "mv", "old.txt", "new.txt")
	commitAs(t, repo, "Bob", "2026-12-02T10:00:00+0900", "rename to new\n")
	writeTestFiles(t, repo, map[string]string{"other.txt": "O\n"})
	commitAs(t, repo, "Bob", "2026-12-03T10:00:00+0900", "other only\n")
	writeTestFiles(t, repo, map[string]string{"new.txt": "one\nTWO\nthree\nFOUR\nfive\n"})
	c4 := commitAs(t, repo, "山田", "2026-12-04T10:00:00+0900", "fourth change\n")
	writeTestFiles(t, repo, map[string]string{"new.txt": "one\nTWO\nthree\nFOUR\nFIVE\n"})
	short := func(c string) string { return gitOut(t, repo, "log", "-1", "--format=%h", c) }

	ts := &testTmux{t: t, bin: tmuxBin, name: fmt.Sprintf("vi-imitation-git-test-%d-%d", os.Getpid(), time.Now().UnixNano()), env: testEnv(t)}
	t.Cleanup(func() {
		k := exec.Command(tmuxBin, "-L", ts.name, "kill-server") //nolint:gosec // テスト用の tmux
		k.Env = ts.env
		_ = k.Run()
	})
	p0 := ts.run("new-session", "-d", "-s", "t", "-x", "200", "-y", "30", "-c", repo, "-P", "-F", "#{pane_id}", "sleep 600")
	p1 := ts.run("split-window", "-h", "-t", p0, "-c", repo, "-P", "-F", "#{pane_id}", fmt.Sprintf("'%s' new.txt", editor))
	ts.waitPane(p1, "new.txt を開いた画面", func(s string) bool { return strings.Contains(s, "FIVE") })

	// pick は、いまフォーカスのあるペインで一覧を開き、query で 1 件に絞って選ぶ。
	pick := func(query string) {
		t.Helper()
		active := ts.run("display-message", "-p", "-t", "t", "#{pane_id}")
		ts.run("send-keys", "-t", active, "-l", " gh")
		list := ts.waitPane(active, "更新履歴の一覧", func(s string) bool {
			return strings.Contains(s, "git の履歴 new.txt  4/4") && strings.Contains(s, "init（old.txt）")
		})
		// 新しい順に並び、他のファイルだけを変えたコミットは入らない。
		// 名前を変える前のコミットは、末尾に当時のパスを出す（左の狭いペインでは件名の後が切れるので、最後の行で確かめる）。
		order := []string{"fourth change", "rename to new", "second change", "init（old.txt）"}
		for i := 1; i < len(order); i++ {
			if strings.Index(list, order[i-1]) > strings.Index(list, order[i]) {
				t.Errorf("一覧が新しい順でない（%s が %s より後）:\n%s", order[i-1], order[i], list)
			}
		}
		if strings.Contains(list, "other only") || !strings.Contains(list, "2026-12-04 "+short(c4)+" 山田") {
			t.Errorf("一覧の行が違う:\n%s", list)
		}
		ts.run("send-keys", "-t", active, "-l", query)
		ts.waitPane(active, "絞り込んだ一覧", func(s string) bool { return strings.Contains(s, "1/4") })
		ts.run("send-keys", "-t", active, "Enter")
	}
	// basePane は、待つだけのペインとファイルのペインのほかのペインが 1 つだけになり、その画面が cond を満たすまで待って、その ID を返す。
	basePane := func(what string, cond func(string) bool) string {
		t.Helper()
		deadline := time.Now().Add(15 * time.Second)
		for {
			var others []string
			for _, p := range ts.panes() {
				if p != p0 && p != p1 {
					others = append(others, p)
				}
			}
			if len(others) == 1 {
				if s, ok := ts.tryCapture(others[0]); ok && cond(s) {
					return others[0]
				}
			}
			if time.Now().After(deadline) {
				var screens strings.Builder
				for _, p := range others {
					s, _ := ts.tryCapture(p)
					fmt.Fprintf(&screens, "== %s\n%s\n", p, s)
				}
				t.Fatalf("版のペインが %s にならない: %v\n%s", what, ts.panes(), screens.String())
			}
			time.Sleep(50 * time.Millisecond)
		}
	}

	// 名前を変える前のコミットを選ぶと、当時のパス（old.txt）の版が左に開き、フォーカスは右のファイルのペインに残る。
	pick("second")
	p2 := basePane("second change の版", func(s string) bool {
		return strings.Contains(s, short(c2)+":old.txt") && strings.Contains(s, "[RO]") && strings.Contains(s, "four") && strings.Contains(s, "（client 1）を")
	})
	if s := ts.run("capture-pane", "-p", "-t", p2); strings.Contains(s, "FIVE") {
		t.Errorf("版のペインに今のファイルの行が出た:\n%s", s)
	}
	ts.checkBaseLeft(p2, p1)

	// 右のファイルのペインから、続けて別のコミットを選ぶ。版のペインが入れ替わるだけで、ペインは増えない。
	pick("fourth")
	p3 := basePane("fourth change の版", func(s string) bool {
		return strings.Contains(s, short(c4)+":new.txt") && strings.Contains(s, "FOUR") && strings.Contains(s, "five") && strings.Contains(s, "（client 1）を")
	})
	if p3 == p2 {
		t.Errorf("版のペインが入れ替わらない: %s", p3)
	}
	ts.checkBaseLeft(p3, p1)
	ts.waitPanes(3)

	// 左の版のペインから選んでも、ペインは増えない。
	ts.run("select-pane", "-t", p3)
	pick("init")
	p4 := basePane("init の版", func(s string) bool {
		return strings.Contains(s, ":old.txt") && strings.Contains(s, "two") && strings.Contains(s, "（client 1）を")
	})
	ts.checkBaseLeft(p4, p1)
	ts.waitPanes(3)
	ts.run("send-keys", "-t", p1, ":ls", "Enter")
	ls := ts.waitPane(p1, ":ls の一覧", func(s string) bool { return strings.Contains(s, `"new.txt"`) })
	if n := strings.Count(ls, ":old.txt") + strings.Count(ls, ":new.txt"); n != 1 {
		t.Errorf(":ls の版のバッファ = %d 個, want 1:\n%s", n, ls)
	}
	ts.run("send-keys", "-t", p1, "Enter", ":qa!", "Enter")
	ts.waitPanes(1)
}

// TestFileHistoryFromBasePaneInTmux は、右のペインで別のファイルに移って見比べていたファイルのバッファを閉じた（どの client のタブでもない）後に、
// 左の版のペインから一覧を開いて選んでも、ペインが増えないことを確かめる（PR #709 のレビューの推奨 5）。
// 左の版のペインから選ぶと、版を閉じてからファイルを開く（disposeFocusedBase）。開いた後に閉じると、ファイルが左のペインの client のタブになり、
// そのペインがもう一度分割されてペインが増える（git.changes の PR #382 のレビューの必須 1 と同じ場面）。
//
// req: FR-442
func TestFileHistoryFromBasePaneInTmux(t *testing.T) {
	if testing.Short() {
		t.Skip("-short では実物の tmux を使うテストを飛ばす")
	}
	isolateGit(t)
	tmuxBin, err := exec.LookPath("tmux")
	if err != nil {
		t.Skip("tmux が無い")
	}
	editor := buildDist(t)
	repo := newRepo(t, map[string]string{"memo.txt": "one\ntwo\n", "other.txt": "other line\n"})
	writeTestFiles(t, repo, map[string]string{"memo.txt": "one\nTWO\n"})
	commitAs(t, repo, "Alice", "2026-12-01T10:00:00+0900", "second\n")
	writeTestFiles(t, repo, map[string]string{"memo.txt": "one\nTWO\nthree\n"})

	ts := &testTmux{t: t, bin: tmuxBin, name: fmt.Sprintf("vi-imitation-git-test-%d-%d", os.Getpid(), time.Now().UnixNano()), env: testEnv(t)}
	t.Cleanup(func() {
		k := exec.Command(tmuxBin, "-L", ts.name, "kill-server") //nolint:gosec // テスト用の tmux
		k.Env = ts.env
		_ = k.Run()
	})
	p0 := ts.run("new-session", "-d", "-s", "t", "-x", "200", "-y", "30", "-c", repo, "-P", "-F", "#{pane_id}", "sleep 600")
	p1 := ts.run("split-window", "-h", "-t", p0, "-c", repo, "-P", "-F", "#{pane_id}", fmt.Sprintf("'%s' memo.txt", editor))
	ts.waitPane(p1, "memo.txt を開いた画面", func(s string) bool { return strings.Contains(s, "three") })
	pick := func(pane, query string) {
		t.Helper()
		ts.run("send-keys", "-t", pane, "-l", " gh")
		ts.waitPane(pane, "更新履歴の一覧", func(s string) bool { return strings.Contains(s, "git の履歴 memo.txt  2/2") })
		ts.run("send-keys", "-t", pane, "-l", query)
		ts.waitPane(pane, "絞り込んだ一覧", func(s string) bool { return strings.Contains(s, "1/2") })
		ts.run("send-keys", "-t", pane, "Enter")
	}
	pick(p1, "second")
	ts.waitPanes(3)
	var p2 string
	for _, p := range ts.panes() {
		if p != p0 && p != p1 {
			p2 = p
		}
	}
	ts.waitPane(p2, "second の版", func(s string) bool {
		return strings.Contains(s, ":memo.txt") && strings.Contains(s, "（client 1）を")
	})

	// 右のペインで別のファイルに移り、memo.txt のバッファを閉じる。memo.txt はどの client のタブでもなくなる。
	ts.run("send-keys", "-t", p1, ":e other.txt", "Enter")
	ts.waitPane(p1, "other.txt を開いた画面", func(s string) bool { return strings.Contains(s, "other line") })
	ts.run("send-keys", "-t", p1, ":bd! memo.txt", "Enter")
	ts.run("send-keys", "-t", p1, ":ls", "Enter")
	ts.waitPane(p1, "memo.txt を閉じた :ls", func(s string) bool { return strings.Contains(s, `"other.txt"`) && !strings.Contains(s, `"memo.txt"`) })
	ts.run("send-keys", "-t", p1, "Enter")

	// 左の版のペインから、見比べていた memo.txt の履歴を開いて選ぶ。memo.txt は右のペインに開き、新しい版が左に開いて、ペインは 3 つのまま。
	ts.run("select-pane", "-t", p2)
	pick(p2, "init")
	deadline := time.Now().Add(15 * time.Second)
	for {
		panes := ts.panes()
		var base string
		for _, p := range panes {
			if p != p0 && p != p1 {
				base = p
			}
		}
		if len(panes) == 3 && base != p2 {
			if s, ok := ts.tryCapture(base); ok && strings.Contains(s, "two") && strings.Contains(s, "（client 1）を") {
				ts.waitPane(p1, "右のペインの memo.txt", func(s string) bool { return strings.Contains(s, "three") })
				ts.checkBaseLeft(base, p1)
				break
			}
		}
		if time.Now().After(deadline) {
			var screens strings.Builder
			for _, p := range panes {
				s, _ := ts.tryCapture(p)
				fmt.Fprintf(&screens, "== %s\n%s\n", p, s)
			}
			t.Fatalf("ペインが 3 つの左右の並びにならない: %v\n%s", panes, screens.String())
		}
		time.Sleep(50 * time.Millisecond)
	}
	ts.run("send-keys", "-t", p1, ":qa!", "Enter")
	ts.waitPanes(1)
}

// TestFileHistoryUnavailableInTmux は、使えないとき（引数を付けた、git が追跡していないファイル、ファイルでないバッファ、
// 端末多重化ソフトの外）に <Leader>gh を打つと、一覧を開かずに、理由がメッセージの行に出ることを確かめる。
//
// req: FR-442
func TestFileHistoryUnavailableInTmux(t *testing.T) {
	if testing.Short() {
		t.Skip("-short では実物の tmux を使うテストを飛ばす")
	}
	isolateGit(t)
	tmuxBin, err := exec.LookPath("tmux")
	if err != nil {
		t.Skip("tmux が無い")
	}
	editor := buildDist(t)
	repo := newRepo(t, map[string]string{"a.txt": "one\n"})
	writeTestFiles(t, repo, map[string]string{"u.txt": "untracked\n"})
	ts := &testTmux{t: t, bin: tmuxBin, name: fmt.Sprintf("vi-imitation-git-test-%d-%d", os.Getpid(), time.Now().UnixNano()), env: testEnv(t)}
	t.Cleanup(func() {
		k := exec.Command(tmuxBin, "-L", ts.name, "kill-server") //nolint:gosec // テスト用の tmux
		k.Env = ts.env
		_ = k.Run()
	})
	p := ts.run("new-session", "-d", "-s", "t", "-x", "160", "-y", "20", "-c", repo, "-P", "-F", "#{pane_id}", fmt.Sprintf("'%s' u.txt; sleep 600", editor))
	ts.waitPane(p, "u.txt を開いた画面", func(s string) bool { return strings.Contains(s, "untracked") })
	ts.run("send-keys", "-t", p, "-l", " gh")
	ts.waitPane(p, "履歴が無い知らせ", func(s string) bool { return strings.Contains(s, "u.txt を変えたコミットがありません") })
	ts.endDiscard(p)
	ts.run("send-keys", "-t", p, ":git.fileHistory x", "Enter")
	ts.waitPane(p, "引数を断った知らせ", func(s string) bool { return strings.Contains(s, "git.fileHistory: 引数を取らない") })
	ts.endDiscard(p)
	ts.run("send-keys", "-t", p, ":help", "Enter")
	// 端末の繋がっていないセッションでは tmux のポップアップを開けず、その誤りは、ヘルプを画面の中に描いた後から届く。
	// 本体の誤りは次のキーまで拡張機能の知らせで上書きされない（基本設計 8 章）ので、誤りが出るのを待ってから打つ。
	// 待たずに打つと、打った後に届いた誤りが画面に残り、拡張機能の知らせが出ない（#787）。
	ts.waitPane(p, "ポップアップを開けない誤りの出たヘルプ", func(s string) bool {
		return !strings.Contains(s, "/u.txt") && strings.Contains(s, "端末多重化ソフトのポップアップを開けないので、この画面の中に出します")
	})
	ts.run("send-keys", "-t", p, "-l", " gh")
	ts.waitPane(p, "ファイルでないバッファの知らせ", func(s string) bool {
		return strings.Contains(s, "ファイルでないバッファは、更新履歴を出せません")
	})
	if s := ts.run("capture-pane", "-p", "-t", p); strings.Contains(s, "git の履歴") {
		t.Errorf("一覧が開いた:\n%s", s)
	}
	if n := len(ts.panes()); n != 1 {
		t.Errorf("ペイン = %d, want 1", n)
	}
	ts.run("send-keys", "-t", p, ":qa!", "Enter")

	// 端末多重化ソフトの外（TMUX と TMUX_PANE を外して起動した本体）では、履歴があっても一覧を開かない。
	q := ts.run("split-window", "-d", "-t", p, "-c", repo, "-P", "-F", "#{pane_id}", fmt.Sprintf("env -u TMUX -u TMUX_PANE -u HC_TERMINAL_ID -u HC_TERMINAL_SOCKET '%s' a.txt; sleep 600", editor))
	ts.waitPane(q, "a.txt を開いた画面", func(s string) bool { return strings.Contains(s, "one") })
	ts.run("send-keys", "-t", q, "-l", " gh")
	ts.waitPane(q, "見比べられない知らせ", func(s string) bool {
		return strings.Contains(s, "外ではコミットの版と見比べられません")
	})
	if s := ts.run("capture-pane", "-p", "-t", q); strings.Contains(s, "git の履歴") {
		t.Errorf("端末多重化ソフトの外で一覧が開いた:\n%s", s)
	}
	ts.run("send-keys", "-t", q, ":q!", "Enter")
}
