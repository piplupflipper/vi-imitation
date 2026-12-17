package mux

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// testTmux は、テスト用に tmux -L で立てた別の tmux のサーバーと、その最初のペインを指す Tmux である。
type testTmux struct {
	*Tmux
	session string
}

// newTestTmux は、テスト用の tmux のサーバーを立て、テストの終わりに kill-server で消す。
// tmux が無ければ skip する。利用者の tmux のサーバーには触らない。
func newTestTmux(t *testing.T) *testTmux {
	t.Helper()
	bin, err := exec.LookPath("tmux")
	if err != nil {
		t.Skip("tmux が無い")
	}
	name := fmt.Sprintf("vi-imitation-mux-test-%d-%d", os.Getpid(), time.Now().UnixNano())
	run := func(args ...string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, bin, append([]string{"-L", name, "-f", "/dev/null"}, args...)...) //nolint:gosec // テスト用の tmux
		cmd.Env = tmuxFreeEnv()
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("tmux %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	run("new-session", "-d", "-s", "mux", "-x", "200", "-y", "50", "sleep 600")
	info := run("display-message", "-p", "-t", "mux", "#{socket_path}\t#{pane_id}")
	socket, pane, _ := strings.Cut(info, "\t")
	t.Cleanup(func() {
		cmd := exec.Command(bin, "-L", name, "kill-server") //nolint:gosec // テスト用の tmux
		cmd.Env = tmuxFreeEnv()
		_ = cmd.Run()
		// kill-server はソケットのファイルを残すことがあるので消す。
		_ = os.Remove(socket)
	})
	return &testTmux{Tmux: &Tmux{Bin: bin, Socket: socket, Pane: pane}, session: "mux"}
}

// tmuxFreeEnv は、利用者の tmux の環境変数を除いた環境を返す。
func tmuxFreeEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "TMUX=") || strings.HasPrefix(kv, "TMUX_PANE=") {
			continue
		}
		env = append(env, kv)
	}
	return env
}

// query は、テスト用の tmux のサーバーで display-message -p を打った結果を返す。
func (tt *testTmux) query(t *testing.T, target, format string) string {
	t.Helper()
	out, err := tt.run(testCtx(t), "display-message", "-p", "-t", target, format)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(out)
}

// waitFile は、path のファイルが空でなくなるまで待ち、中身を返す。
func waitFile(t *testing.T, path string) string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if b, err := os.ReadFile(path); err == nil && len(b) > 0 && strings.HasSuffix(string(b), "\n") {
			return string(b)
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("%s ができない", path)
	return ""
}

// writeCommand は、環境変数 V と作業ディレクトリと自分のプロセス ID を out に書いてから眠るコマンドである。
func writeCommand(out string) []string {
	return []string{"sh", "-c", `printf '%s\n%s\n%s\n' "$V" "$(pwd)" "$$" > "$1.tmp" && mv "$1.tmp" "$1"; exec sleep 600`, "sh", out}
}

func TestTmuxDetectFromEnv(t *testing.T) {
	tt := newTestTmux(t)
	m := Detect(envOf(map[string]string{"TMUX": tt.Socket + ",1,0", "TMUX_PANE": tt.Pane}))
	if m.Kind() != KindTmux {
		t.Fatalf("Kind = %v, want tmux", m.Kind())
	}
	ctx := testCtx(t)
	pane, err := m.CurrentPane(ctx)
	if err != nil || pane != tt.Pane {
		t.Errorf("CurrentPane = %q, %v; want %q", pane, err, tt.Pane)
	}
	unit, err := m.Unit(ctx)
	want := tt.Socket + ":" + tt.query(t, tt.Pane, "#{window_id}")
	if err != nil || unit != want {
		t.Errorf("Unit = %q, %v; want %q", unit, err, want)
	}
}

// TestTmuxUnitStableInGroupedSessions は、グループにしたセッションを足したり消したりして
// 同じペインの session_id が変わっても、Unit が変わらないことを確かめる（PR #188 のレビュー）。
func TestTmuxUnitStableInGroupedSessions(t *testing.T) {
	tt := newTestTmux(t)
	ctx := testCtx(t)
	before, err := tt.Unit(ctx)
	if err != nil {
		t.Fatal(err)
	}
	sessionBefore := tt.query(t, tt.Pane, "#{session_id}")
	if _, err = tt.run(ctx, "new-session", "-d", "-t", tt.session, "-s", "grouped"); err != nil {
		t.Fatal(err)
	}
	if _, err = tt.run(ctx, "kill-session", "-t", tt.session); err != nil {
		t.Fatal(err)
	}
	if s := tt.query(t, tt.Pane, "#{session_id}"); s == sessionBefore {
		t.Fatalf("session_id が変わらなかった（%s）。前提が崩れている", s)
	}
	after, err := tt.Unit(ctx)
	if err != nil || after != before {
		t.Errorf("Unit = %q, %v; want 変わらずに %q", after, err, before)
	}
}

// TestTmuxUnitFollowsPaneNotActiveWindow は、アクティブな window が別でも、TMUX_PANE のペインの window を返すことを確かめる（基本設計 1.2）。
func TestTmuxUnitFollowsPaneNotActiveWindow(t *testing.T) {
	tt := newTestTmux(t)
	ctx := testCtx(t)
	if _, err := tt.run(ctx, "new-window", "-t", tt.session, "sleep 600"); err != nil {
		t.Fatal(err)
	}
	unit, err := tt.Unit(ctx)
	want := tt.Socket + ":" + tt.query(t, tt.Pane, "#{window_id}")
	if err != nil || unit != want {
		t.Errorf("Unit = %q, %v; want %q", unit, err, want)
	}
	if active := tt.query(t, tt.session, "#{window_id}"); strings.HasSuffix(unit, ":"+active) {
		t.Errorf("Unit がアクティブな window %s を返した", active)
	}
}

func TestTmuxSplitPane(t *testing.T) {
	tt := newTestTmux(t)
	ctx := testCtx(t)
	out := filepath.Join(t.TempDir(), "out")
	dir := t.TempDir()
	pane, err := tt.SplitPane(ctx, SplitOptions{
		Target:    tt.Pane,
		Direction: Right,
		Size:      30,
		Command:   Command{Args: writeCommand(out), Env: map[string]string{"V": "it's $V"}, Dir: dir},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(pane, "%") || pane == tt.Pane {
		t.Fatalf("SplitPane = %q, want a new pane id", pane)
	}
	lines := strings.Split(waitFile(t, out), "\n")
	if lines[0] != "it's $V" {
		t.Errorf("環境変数 V = %q, want %q", lines[0], "it's $V")
	}
	if got, _ := filepath.EvalSymlinks(lines[1]); got != mustEval(t, dir) {
		t.Errorf("作業ディレクトリ = %q, want %q", lines[1], dir)
	}
	if got := tt.query(t, pane, "#{window_id}"); got != tt.query(t, tt.Pane, "#{window_id}") {
		t.Errorf("新しいペインの window = %s, want 元のペインと同じ", got)
	}
	// Focus が false なので、元のペインがアクティブのまま。
	if got := tt.query(t, tt.Pane, "#{pane_active}"); got != "1" {
		t.Errorf("元のペインの pane_active = %s, want 1", got)
	}
	// 右に開き、幅は window の幅のおよそ 30%。
	left, _ := strconv.Atoi(tt.query(t, pane, "#{pane_left}"))
	width, _ := strconv.Atoi(tt.query(t, pane, "#{pane_width}"))
	if left == 0 || width < 50 || width > 70 {
		t.Errorf("新しいペインの左端 = %d、幅 = %d, want 右に幅 60 前後", left, width)
	}

	if err = tt.ClosePane(ctx, pane); err != nil {
		t.Fatal(err)
	}
	panes, err := tt.run(ctx, "list-panes", "-a", "-F", "#{pane_id}")
	if err != nil {
		t.Fatal(err)
	}
	for p := range strings.FieldsSeq(panes) {
		if p == pane {
			t.Errorf("ClosePane の後もペイン %s がある", pane)
		}
	}
}

func TestTmuxSplitPaneDownWithFocus(t *testing.T) {
	tt := newTestTmux(t)
	ctx := testCtx(t)
	pane, err := tt.SplitPane(ctx, SplitOptions{Target: tt.Pane, Direction: Down, Focus: true, Command: Command{Args: []string{"sleep", "600"}}})
	if err != nil {
		t.Fatal(err)
	}
	if got := tt.query(t, pane, "#{pane_active}"); got != "1" {
		t.Errorf("新しいペインの pane_active = %s, want 1", got)
	}
	if top, _ := strconv.Atoi(tt.query(t, pane, "#{pane_top}")); top == 0 {
		t.Error("新しいペインが下に開かなかった")
	}
}

// TestTmuxSplitPaneCells は、Cells（#642）を付けると、新しいペインの幅（Down なら高さ）が Cells のとおりになり、
// Size の上限（0 なら半分）を超えるときと、元のペインより大きいときは上限に収まって元のペインが残ることを、200 × 50 の tmux で確かめる。
// 幅と高さは tmux の pane_width と pane_height で、境目の線を含まない。元のペインの幅は、window の幅から新しいペインと境目の 1 列を引いたものになる。
//
// req: FR-411
func TestTmuxSplitPaneCells(t *testing.T) {
	for _, tc := range []struct {
		name        string
		dir         Direction
		cells, size int
		want        int
	}{
		{"right", Right, 40, 60, 40},
		{"left", Left, 33, 60, 33},
		{"down", Down, 13, 60, 13},
		{"Size の上限", Right, 80, 30, 60},
		{"Size が 0 なら半分", Down, 40, 0, 25},
		{"元のペインより大きい", Right, 500, 99, 198},
		{"元のペインより大きい down", Down, 80, 99, 48},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tt := newTestTmux(t)
			ctx := testCtx(t)
			axis, whole := "#{pane_width}", 200
			if tc.dir == Down {
				axis, whole = "#{pane_height}", 50
			}
			if got, _ := strconv.Atoi(tt.query(t, tt.Pane, axis)); got != whole {
				t.Fatalf("元のペインの大きさ = %d, want %d", got, whole)
			}
			pane, err := tt.SplitPane(ctx, SplitOptions{
				Target: tt.Pane, Direction: tc.dir, Size: tc.size, Cells: tc.cells, Whole: whole, Command: Command{Args: []string{"sleep", "600"}},
			})
			if err != nil {
				t.Fatal(err)
			}
			got, _ := strconv.Atoi(tt.query(t, pane, axis))
			rest, _ := strconv.Atoi(tt.query(t, tt.Pane, axis))
			if got != tc.want || rest != whole-1-tc.want {
				t.Errorf("新しいペイン = %d、元のペイン = %d, want %d と %d", got, rest, tc.want, whole-1-tc.want)
			}
			if tc.dir == Left {
				if left, _ := strconv.Atoi(tt.query(t, pane, "#{pane_left}")); left != 0 {
					t.Errorf("新しいペインの左端 = %d, want 0（左に開く）", left)
				}
			}
		})
	}
}

// TestTmuxSplitPaneCellsActualSize は、Cells の上限を、渡された Whole（client の端末の大きさ）でなく、分割の直前の tmux の実際の
// ペインの大きさから決めることを確かめる（PR #646 のレビューの必須 1）。
//   - left: 左にシェル（60 桁）のある元のペイン（139 桁）の左に、Cells 40・Size 30 で木を開き、閉じて開き直す。閉じた後の元のペインは
//     98 桁（tmux が木の幅をシェルへ渡す）で、client はその幅を Whole に渡すが、開き直す前に restoreLeftNeighbor がシェルを戻して
//     元のペインは 139 桁になるので、上限は 139 の 30% の 41 桁で、2 回とも 40 桁になる（直す前は 2 回目が 98 の 30% の 29 桁だった）
//   - stale: 200 桁の元のペインを Size 50 で割った直後に、client がまだ 200 桁を Whole に渡して Cells 80・Size 50 で割る。
//     上限は実際の 99 桁の 50% の 49 桁で、元のペインは 49 桁残る（直す前は -l 80 で割り、元のペインが 18 桁になった）
//
// req: FR-411
func TestTmuxSplitPaneCellsActualSize(t *testing.T) {
	sleep := Command{Args: []string{"sleep", "600"}}
	t.Run("left", func(t *testing.T) {
		tt := newTestTmux(t)
		ctx := testCtx(t)
		if _, err := tt.SplitPane(ctx, SplitOptions{Target: tt.Pane, Direction: Left, Size: 30, Command: sleep}); err != nil {
			t.Fatal(err)
		}
		for i := range 2 {
			whole := tt.paneWidths(t)[tt.Pane]
			tree, err := tt.SplitPane(ctx, SplitOptions{Target: tt.Pane, Direction: Left, Size: 30, Cells: 40, Whole: whole, Command: sleep})
			if err != nil {
				t.Fatal(err)
			}
			if w := tt.paneWidths(t)[tree]; w != 40 {
				t.Errorf("%d 回目の木の幅 = %d, want 40（client の幅は %d）", i+1, w, whole)
			}
			if err := tt.ClosePane(ctx, tree); err != nil {
				t.Fatal(err)
			}
			deadline := time.Now().Add(5 * time.Second)
			for len(tt.paneWidths(t)) != 2 && time.Now().Before(deadline) {
				time.Sleep(20 * time.Millisecond)
			}
		}
	})
	t.Run("stale", func(t *testing.T) {
		tt := newTestTmux(t)
		ctx := testCtx(t)
		if _, err := tt.SplitPane(ctx, SplitOptions{Target: tt.Pane, Direction: Right, Size: 50, Command: sleep}); err != nil {
			t.Fatal(err)
		}
		pane, err := tt.SplitPane(ctx, SplitOptions{Target: tt.Pane, Direction: Right, Size: 50, Cells: 80, Whole: 200, Command: sleep})
		if err != nil {
			t.Fatal(err)
		}
		w := tt.paneWidths(t)
		if w[pane] != 49 || w[tt.Pane] != 49 {
			t.Errorf("新しいペイン = %d、元のペイン = %d, want 49 と 49（実際の 99 桁の 50%%）", w[pane], w[tt.Pane])
		}
	})
}

// TestTmuxSplitPaneLeft は、Left で元のペインの左に開き、Focus のとおり新しいペインがアクティブになることを確かめる（#437）。
func TestTmuxSplitPaneLeft(t *testing.T) {
	tt := newTestTmux(t)
	ctx := testCtx(t)
	pane, err := tt.SplitPane(ctx, SplitOptions{Target: tt.Pane, Direction: Left, Focus: true, Command: Command{Args: []string{"sleep", "600"}}})
	if err != nil {
		t.Fatal(err)
	}
	if got := tt.query(t, pane, "#{pane_active}"); got != "1" {
		t.Errorf("新しいペインの pane_active = %s, want 1", got)
	}
	newLeft, _ := strconv.Atoi(tt.query(t, pane, "#{pane_left}"))
	oldLeft, _ := strconv.Atoi(tt.query(t, tt.Pane, "#{pane_left}"))
	newTop, _ := strconv.Atoi(tt.query(t, pane, "#{pane_top}"))
	oldTop, _ := strconv.Atoi(tt.query(t, tt.Pane, "#{pane_top}"))
	if newLeft != 0 || oldLeft == 0 || newTop != oldTop {
		t.Errorf("新しいペインの左端 = %d、元のペインの左端 = %d、上端 = %d と %d, want 新しいペインが左に並ぶ", newLeft, oldLeft, newTop, oldTop)
	}
}

// paneWidths は、テスト用の tmux のサーバーで、ペインの幅を ID ごとに返す。
func (tt *testTmux) paneWidths(t *testing.T) map[string]int {
	t.Helper()
	out, err := tt.run(testCtx(t), "list-panes", "-t", tt.Pane, "-F", "#{pane_id} #{pane_width}")
	if err != nil {
		t.Fatal(err)
	}
	widths := map[string]int{}
	for line := range strings.Lines(out) {
		id, w, _ := strings.Cut(strings.TrimSpace(line), " ")
		widths[id], _ = strconv.Atoi(w)
	}
	return widths
}

// TestTmuxSplitPaneLeftKeepsWidths は、左隣に別のペインがある元のペインの左に開いたペインを、閉じて開き直しても、
// 元のペインと左隣のペインの幅が変わらないことを確かめる（#439）。
// 直す前は、閉じたペインの幅を tmux が左隣のペインへ渡し、元のペインは 69、34、16 列と狭くなった。
func TestTmuxSplitPaneLeftKeepsWidths(t *testing.T) {
	tt := newTestTmux(t)
	ctx := testCtx(t)
	sleep := Command{Args: []string{"sleep", "600"}}
	// 左端に、拡張機能が pane/open で開いた木に当たるペインを置く。
	tree, err := tt.SplitPane(ctx, SplitOptions{Target: tt.Pane, Direction: Left, Size: 30, Command: sleep})
	if err != nil {
		t.Fatal(err)
	}
	var first map[string]int
	firstPane := 0
	for i := range 4 {
		pane, err := tt.SplitPane(ctx, SplitOptions{Target: tt.Pane, Direction: Left, Transient: true, Command: sleep})
		if err != nil {
			t.Fatal(err)
		}
		opened := tt.paneWidths(t)
		if i == 0 {
			first, firstPane = opened, opened[pane]
		} else if opened[tree] != first[tree] || opened[tt.Pane] != first[tt.Pane] || opened[pane] != firstPane {
			t.Errorf("%d 回目に開いた幅: 木 %d、版 %d、元 %d, want 1 回目と同じ %d、%d、%d",
				i+1, opened[tree], opened[pane], opened[tt.Pane], first[tree], firstPane, first[tt.Pane])
		}
		if err := tt.ClosePane(ctx, pane); err != nil {
			t.Fatal(err)
		}
	}
	// 閉じた直後は、tmux が幅を左隣へ渡したままである（次に左に開くときに戻す）。
	if w := tt.paneWidths(t); w[tt.Pane] != first[tt.Pane] {
		t.Errorf("閉じた後の元のペインの幅 = %d, want %d", w[tt.Pane], first[tt.Pane])
	}
}

// TestTmuxSplitPaneLeftWaitsClosing は、前に左に開いたペインがまだ閉じていないうちに次を左に開いても、
// そのペインが leftCloseWait の間に閉じれば、閉じるのを待ってから幅を戻すことを確かめる（#439。git 連携は前の版を閉じた直後に次の版を開く）。
func TestTmuxSplitPaneLeftWaitsClosing(t *testing.T) {
	tt := newTestTmux(t)
	ctx := testCtx(t)
	sleep := Command{Args: []string{"sleep", "600"}}
	tree, err := tt.SplitPane(ctx, SplitOptions{Target: tt.Pane, Direction: Left, Size: 30, Command: sleep})
	if err != nil {
		t.Fatal(err)
	}
	pane, err := tt.SplitPane(ctx, SplitOptions{Target: tt.Pane, Direction: Left, Transient: true, Command: sleep})
	if err != nil {
		t.Fatal(err)
	}
	first := tt.paneWidths(t)
	closed := make(chan error, 1)
	go func() {
		time.Sleep(leftCloseWait / 5)
		closed <- tt.ClosePane(ctx, pane)
	}()
	next, err := tt.SplitPane(ctx, SplitOptions{Target: tt.Pane, Direction: Left, Transient: true, Command: sleep})
	if err != nil {
		t.Fatal(err)
	}
	if err := <-closed; err != nil {
		t.Fatal(err)
	}
	if w := tt.paneWidths(t); w[tree] != first[tree] || w[next] != first[pane] || w[tt.Pane] != first[tt.Pane] {
		t.Errorf("閉じかけのペインの後に開いた幅: 木 %d、版 %d、元 %d, want %d、%d、%d",
			w[tree], w[next], w[tt.Pane], first[tree], first[pane], first[tt.Pane])
	}
}

// reopenLeft は、版のペイン pane を閉じ、元のペインの左に版を開き直して、新しい版のペインを返す。
func (tt *testTmux) reopenLeft(t *testing.T, pane string) string {
	t.Helper()
	ctx := testCtx(t)
	if err := tt.ClosePane(ctx, pane); err != nil {
		t.Fatal(err)
	}
	next, err := tt.SplitPane(ctx, SplitOptions{Target: tt.Pane, Direction: Left, Transient: true, Command: Command{Args: []string{"sleep", "600"}}})
	if err != nil {
		t.Fatal(err)
	}
	return next
}

// resizeWindow は、テスト用の tmux のサーバーで、元のペインの window の幅を width にする。
func (tt *testTmux) resizeWindow(t *testing.T, width int) {
	t.Helper()
	if _, err := tt.run(testCtx(t), "resize-window", "-t", tt.Pane, "-x", strconv.Itoa(width)); err != nil {
		t.Fatal(err)
	}
}

// near は、got が want から 2 列以内かを返す（window の幅を変えると、覚えた幅の比の直しの丸めで 1 列ほどずれる）。
func near(got, want int) bool { return got >= want-2 && got <= want+2 }

// TestTmuxSplitPaneLeftAfterWindowResize は、window の幅を変えても、版を閉じて開き直すたびにファイルのペインが狭まらないことを確かめる
// （PR #577 のレビューの必須 1。直す前は、200 列で 77 列のファイルのペインが、160 列にして開き直すと 31 列に、200 列に戻すと 21 列になった）。
func TestTmuxSplitPaneLeftAfterWindowResize(t *testing.T) {
	tt := newTestTmux(t)
	ctx := testCtx(t)
	sleep := Command{Args: []string{"sleep", "600"}}
	tree, err := tt.SplitPane(ctx, SplitOptions{Target: tt.Pane, Direction: Left, Size: 22, Command: sleep})
	if err != nil {
		t.Fatal(err)
	}
	pane, err := tt.SplitPane(ctx, SplitOptions{Target: tt.Pane, Direction: Left, Transient: true, Command: sleep})
	if err != nil {
		t.Fatal(err)
	}
	at200 := tt.paneWidths(t)

	// 版を開いたまま 160 列にし、閉じて開き直すのをくり返す。
	tt.resizeWindow(t, 160)
	at160 := tt.paneWidths(t)
	var reopened map[string]int
	for i := range 4 {
		pane = tt.reopenLeft(t, pane)
		w := tt.paneWidths(t)
		if i == 0 {
			// tmux は window を縮めるとき、各ペインから同じ列数ずつ減らす（44、77、77 が 30、64、64 になる）。
			// 覚えた幅は比で直す（44 × 160 / 200 = 35）ので、開き直した幅は縮めた直後と数列ずれるが、狭まり続けはしない。
			reopened = w
			if w[tt.Pane] < at160[tt.Pane]*9/10 {
				t.Errorf("160 列で開き直したファイルのペインの幅 = %d, want 縮めた直後の %d の 9 割以上", w[tt.Pane], at160[tt.Pane])
			}
		} else if w[tree] != reopened[tree] || w[tt.Pane] != reopened[tt.Pane] {
			t.Errorf("160 列で %d 回目に開き直した幅: 木 %d、元 %d, want 1 回目と同じ %d、%d", i+1, w[tree], w[tt.Pane], reopened[tree], reopened[tt.Pane])
		}
	}

	// 版を開いたまま 200 列に戻し、閉じて開き直すのをくり返す。
	tt.resizeWindow(t, 200)
	for i := range 3 {
		pane = tt.reopenLeft(t, pane)
		if w := tt.paneWidths(t); !near(w[tree], at200[tree]) || !near(w[tt.Pane], at200[tt.Pane]) {
			t.Errorf("200 列に戻して %d 回目に開き直した幅: 木 %d、元 %d, want 最初と同じくらい %d、%d", i+1, w[tree], w[tt.Pane], at200[tree], at200[tt.Pane])
		}
	}

	// 版を閉じた後、次に開く前に 160 列にする。
	if err := tt.ClosePane(ctx, pane); err != nil {
		t.Fatal(err)
	}
	tt.resizeWindow(t, 160)
	if _, err := tt.SplitPane(ctx, SplitOptions{Target: tt.Pane, Direction: Left, Transient: true, Command: sleep}); err != nil {
		t.Fatal(err)
	}
	if w := tt.paneWidths(t); !near(w[tree], reopened[tree]) || !near(w[tt.Pane], reopened[tt.Pane]) {
		t.Errorf("閉じた後に 160 列にして開いた幅: 木 %d、元 %d, want 版を開いたまま 160 列にしたときと同じくらい %d、%d", w[tree], w[tt.Pane], reopened[tree], reopened[tt.Pane])
	}
}

// TestTmuxSplitPaneLeftCloseTimeout は、前の版のペインが leftCloseWait を過ぎても閉じ切らないうちに次を左に開いても、
// 閉じかけのペインを左隣として覚えず、閉じ切った後に開き直せば幅が戻ることを確かめる（PR #577 のレビューの推奨 1。
// 直す前は、閉じかけのペインを左隣として覚え、ファイルのペインは 77、38、18、8 列と狭まり、その後も戻らなかった）。
func TestTmuxSplitPaneLeftCloseTimeout(t *testing.T) {
	tt := newTestTmux(t)
	ctx := testCtx(t)
	sleep := Command{Args: []string{"sleep", "600"}}
	tree, err := tt.SplitPane(ctx, SplitOptions{Target: tt.Pane, Direction: Left, Size: 22, Command: sleep})
	if err != nil {
		t.Fatal(err)
	}
	pane, err := tt.SplitPane(ctx, SplitOptions{Target: tt.Pane, Direction: Left, Transient: true, Command: sleep})
	if err != nil {
		t.Fatal(err)
	}
	first := tt.paneWidths(t)
	firstPane := first[pane]
	for range 2 {
		closed := make(chan error, 1)
		go func(p string) {
			time.Sleep(leftCloseWait + 200*time.Millisecond)
			closed <- tt.ClosePane(ctx, p)
		}(pane)
		if pane, err = tt.SplitPane(ctx, SplitOptions{Target: tt.Pane, Direction: Left, Transient: true, Command: sleep}); err != nil {
			t.Fatal(err)
		}
		if err := <-closed; err != nil {
			t.Fatal(err)
		}
	}
	// 閉じ切った後に普通に開き直せば、木とファイルと版の幅が最初と同じになる。
	pane = tt.reopenLeft(t, pane)
	if w := tt.paneWidths(t); w[tree] != first[tree] || w[tt.Pane] != first[tt.Pane] || w[pane] != firstPane {
		t.Errorf("閉じ切った後に開き直した幅: 木 %d、版 %d、元 %d, want %d、%d、%d", w[tree], w[pane], w[tt.Pane], first[tree], firstPane, first[tt.Pane])
	}
}

// TestTmuxSplitPaneLeftNoWaitForTree は、左に開いて残すペイン（Transient でない。pane/open の木）が左隣にあっても、
// 次に左に開くときに閉じかけとみて待たないことを確かめる（PR #577 のレビューの推奨 3。直す前は約 500 ms 待った）。
func TestTmuxSplitPaneLeftNoWaitForTree(t *testing.T) {
	tt := newTestTmux(t)
	ctx := testCtx(t)
	sleep := Command{Args: []string{"sleep", "600"}}
	// 「シェル | ファイル」の並びにしてから、ファイルのペインの左に木を開く。
	if _, err := tt.SplitPane(ctx, SplitOptions{Target: tt.Pane, Direction: Left, Size: 20, Command: sleep}); err != nil {
		t.Fatal(err)
	}
	if _, err := tt.SplitPane(ctx, SplitOptions{Target: tt.Pane, Direction: Left, Size: 30, Command: sleep}); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if _, err := tt.SplitPane(ctx, SplitOptions{Target: tt.Pane, Direction: Left, Transient: true, Command: sleep}); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d >= leftCloseWait {
		t.Errorf("木の右の最初の版を開くのに %v かかった, want 閉じかけを待たない（%v 未満）", d, leftCloseWait)
	}
}

// treeLayout は、元のペイン（ファイル）の左に木を開いた後の、左隣（無ければ空）・木・元のペインの幅である。
type treeLayout struct{ shell, tree, file int }

// openTree は、元のペインの左に、pane/open の木に当たるペイン（Size 22、Transient でない）を開き、木の ID と幅を返す。
func (tt *testTmux) openTree(t *testing.T, shell string) (string, treeLayout) {
	t.Helper()
	tree, err := tt.SplitPane(testCtx(t), SplitOptions{Target: tt.Pane, Direction: Left, Size: 22, Command: Command{Args: []string{"sleep", "600"}}})
	if err != nil {
		t.Fatal(err)
	}
	w := tt.paneWidths(t)
	return tree, treeLayout{shell: w[shell], tree: w[tree], file: w[tt.Pane]}
}

// openCloseDiff は、元のペインの左に版（Transient）を開いて閉じる。
// 版を開くと、元のペインに覚えた値が、木を左隣とする並びに置き換わる（#579 の再現には、この置き換えが要る）。
func (tt *testTmux) openCloseDiff(t *testing.T) {
	t.Helper()
	ctx := testCtx(t)
	pane, err := tt.SplitPane(ctx, SplitOptions{Target: tt.Pane, Direction: Left, Transient: true, Command: Command{Args: []string{"sleep", "600"}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := tt.ClosePane(ctx, pane); err != nil {
		t.Fatal(err)
	}
}

// TestTmuxSplitPaneLeftTreeReopen は、pane/open で左に開いた木を閉じて開き直すのをくり返しても、左隣・木・元のペインの幅が
// 1 回目と同じであることを確かめる（#579。mrreview-vi の :MrReviewTree）。
// 直す前は、木を開いている間に版を開くと覚えた値が木を左隣とする並びに置き換わり、木を閉じたときに tmux がシェルへ渡した幅を戻せなかった。
// 開き直した木は狭まった元のペインを割るので、元のペインと木が狭まり続けた（200 列で元のペインが 108、41、15、5 列）。
// 版を挟まない開閉（最初の場合）は直す前も保たれていた。
func TestTmuxSplitPaneLeftTreeReopen(t *testing.T) {
	sleep := Command{Args: []string{"sleep", "600"}}
	for _, tc := range []struct {
		name string
		// shell は、元のペインの左にシェルを置くか（false なら木が左端になる）。
		shell bool
		// cycle は、木を開いた後から閉じるまでにすることである。
		cycle func(t *testing.T, tt *testTmux, tree string)
	}{
		{"左隣がシェルで木だけを開閉する", true, func(t *testing.T, tt *testTmux, tree string) {
			if err := tt.ClosePane(testCtx(t), tree); err != nil {
				t.Fatal(err)
			}
		}},
		{"左隣が無く木だけを開閉する", false, func(t *testing.T, tt *testTmux, tree string) {
			if err := tt.ClosePane(testCtx(t), tree); err != nil {
				t.Fatal(err)
			}
		}},
		{"版を開き直してから版、木の順に閉じる", true, func(t *testing.T, tt *testTmux, tree string) {
			ctx := testCtx(t)
			pane, err := tt.SplitPane(ctx, SplitOptions{Target: tt.Pane, Direction: Left, Transient: true, Command: sleep})
			if err != nil {
				t.Fatal(err)
			}
			pane = tt.reopenLeft(t, pane)
			if err := tt.ClosePane(ctx, pane); err != nil {
				t.Fatal(err)
			}
			if err := tt.ClosePane(ctx, tree); err != nil {
				t.Fatal(err)
			}
		}},
		{"版を開いたまま木を閉じ、版を閉じる", true, func(t *testing.T, tt *testTmux, tree string) {
			// mrreview-vi は、版を開いたまま木を閉じ、木を開き直すときは版を閉じてから開く。
			ctx := testCtx(t)
			pane, err := tt.SplitPane(ctx, SplitOptions{Target: tt.Pane, Direction: Left, Transient: true, Command: sleep})
			if err != nil {
				t.Fatal(err)
			}
			if err := tt.ClosePane(ctx, tree); err != nil {
				t.Fatal(err)
			}
			if err := tt.ClosePane(ctx, pane); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tt := newTestTmux(t)
			shell := ""
			if tc.shell {
				var err error
				if shell, err = tt.SplitPane(testCtx(t), SplitOptions{Target: tt.Pane, Direction: Left, Size: 30, Command: sleep}); err != nil {
					t.Fatal(err)
				}
			}
			var first treeLayout
			for i := range 4 {
				tree, got := tt.openTree(t, shell)
				if i == 0 {
					first = got
				} else if got != first {
					t.Errorf("%d 回目に開いた幅: シェル %d、木 %d、元 %d, want 1 回目と同じ %d、%d、%d",
						i+1, got.shell, got.tree, got.file, first.shell, first.tree, first.file)
				}
				tc.cycle(t, tt, tree)
			}
			// 閉じた直後は、閉じたペインの幅を tmux が左隣へ渡したままである（次に左に開くときに戻す）。
		})
	}
}

// TestTmuxSplitPaneLeftTreeAfterWindowResize は、版の開閉を挟みつつ、window の幅を変えてから木を閉じて開き直しても、元のペインが狭まり続けず、
// 幅を戻すと最初と同じくらいの幅になることを確かめる（#579）。
func TestTmuxSplitPaneLeftTreeAfterWindowResize(t *testing.T) {
	tt := newTestTmux(t)
	ctx := testCtx(t)
	shell, err := tt.SplitPane(ctx, SplitOptions{Target: tt.Pane, Direction: Left, Size: 30, Command: Command{Args: []string{"sleep", "600"}}})
	if err != nil {
		t.Fatal(err)
	}
	tree, first := tt.openTree(t, shell)
	tt.openCloseDiff(t)
	tt.resizeWindow(t, 160)
	var at160 treeLayout
	for i := range 3 {
		if err := tt.ClosePane(ctx, tree); err != nil {
			t.Fatal(err)
		}
		var got treeLayout
		tree, got = tt.openTree(t, shell)
		tt.openCloseDiff(t)
		if i == 0 {
			at160 = got
			if got.file < first.file*160/200*9/10 {
				t.Errorf("160 列で開き直した元のペインの幅 = %d, want %d の 9 割以上", got.file, first.file*160/200)
			}
		} else if got != at160 {
			t.Errorf("160 列で %d 回目に開き直した幅 = %+v, want 1 回目と同じ %+v", i+1, got, at160)
		}
	}
	tt.resizeWindow(t, 200)
	for i := range 2 {
		if err := tt.ClosePane(ctx, tree); err != nil {
			t.Fatal(err)
		}
		var got treeLayout
		tree, got = tt.openTree(t, shell)
		tt.openCloseDiff(t)
		if !near(got.shell, first.shell) || !near(got.tree, first.tree) || !near(got.file, first.file) {
			t.Errorf("200 列に戻して %d 回目に開き直した幅 = %+v, want 最初と同じくらい %+v", i+1, got, first)
		}
	}
}

// TestTmuxSplitPaneLeftTreeAfterManualResize は、木を開いて版を開閉した後に、利用者が手で境目を動かしてから木を閉じて開き直しても、
// 元のペインが狭まらず、木を開く前の並びの幅に戻ることを確かめる（#579）。
func TestTmuxSplitPaneLeftTreeAfterManualResize(t *testing.T) {
	for _, tc := range []struct {
		name string
		// resize は、動かす境目の左のペインを返す。
		resize func(shell, tree string) string
		width  int
	}{
		{"シェルを広げる", func(shell, _ string) string { return shell }, 80},
		{"シェルを狭める", func(shell, _ string) string { return shell }, 30},
		{"木を広げる", func(_, tree string) string { return tree }, 60},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tt := newTestTmux(t)
			ctx := testCtx(t)
			shell, err := tt.SplitPane(ctx, SplitOptions{Target: tt.Pane, Direction: Left, Size: 30, Command: Command{Args: []string{"sleep", "600"}}})
			if err != nil {
				t.Fatal(err)
			}
			tree, first := tt.openTree(t, shell)
			tt.openCloseDiff(t)
			if _, err := tt.run(ctx, "resize-pane", "-t", tc.resize(shell, tree), "-x", strconv.Itoa(tc.width)); err != nil {
				t.Fatal(err)
			}
			if err := tt.ClosePane(ctx, tree); err != nil {
				t.Fatal(err)
			}
			if _, got := tt.openTree(t, shell); got != first {
				t.Errorf("手で境目を動かした後に開き直した幅 = %+v, want 最初と同じ %+v", got, first)
			}
		})
	}
}

// TestTmuxSplitPaneLeftOfAnchor は、mrreview-vi が見比べの最中に版のペインを指して（pane/open の Anchor。#584）木を左に開くときに、
// 「シェル | 木 | 版 | ファイル」の並びになり、フォーカスはファイルのペイン（カーソルのあるペイン）に残り、木を閉じて開き直すのをくり返しても、
// ファイルのペインと版のペインの幅が変わらないことを確かめる（左の幅の記憶 @vi_imitation_left。#577、#582）。
// 木を開いている間にファイルを移る（版を閉じてファイルのペインの左に開き直す）場合も、木を開き直すたびの幅が変わらないことを見る。
// この場合の 1 回目は、木が版を割った後の幅（版が狭い）で、版を開き直すとファイルのペインと版のペインの間を半分に割り直すので、
// 2 回目からの幅と違う。比べるのは 2 回目からである。
// 直す前（refreshRightMemos が無いとき）は、ファイルのペインに覚えた値が木を知らず、版を閉じた幅を受け取った木を戻せないので、
// ファイルのペインが 69、34、16、7 列と狭まり続けた。新しいペインに覚えさせる値が無いときは、開き直した版のペインに覚えた値が無いので、
// 木を閉じてシェルへ渡った幅を戻せず、ファイルのペインが 61、54、48、42、37 列と狭まり続けた。
//
// req: FR-393
func TestTmuxSplitPaneLeftOfAnchor(t *testing.T) {
	sleep := Command{Args: []string{"sleep", "600"}}
	for _, tc := range []struct {
		name string
		// switchFile は、木を開いている間に版を開き直すか（mrreview-vi でファイルを移る）である。
		switchFile bool
		// base は、幅を比べる基準の回（0 始まり）である。
		base int
	}{{"木だけを開閉する", false, 0}, {"木を開いている間にファイルを移る", true, 1}} {
		t.Run(tc.name, func(t *testing.T) {
			tt := newTestTmux(t)
			ctx := testCtx(t)
			shell, err := tt.SplitPane(ctx, SplitOptions{Target: tt.Pane, Direction: Left, Size: 30, Command: sleep})
			if err != nil {
				t.Fatal(err)
			}
			version, err := tt.SplitPane(ctx, SplitOptions{Target: tt.Pane, Direction: Left, Transient: true, Command: sleep})
			if err != nil {
				t.Fatal(err)
			}
			var first map[string]int
			for i := range 6 {
				tree, err := tt.SplitPane(ctx, SplitOptions{Target: version, Direction: Left, Size: 22, Keep: tt.Pane, Command: sleep})
				if err != nil {
					t.Fatal(err)
				}
				if got := tt.query(t, tt.Pane, "#{pane_active}"); got != "1" {
					t.Errorf("%d 回目: ファイルのペインの pane_active = %s, want 1（フォーカスを残す）", i+1, got)
				}
				lefts := map[string]int{}
				for _, p := range []string{shell, tree, version, tt.Pane} {
					lefts[p], _ = strconv.Atoi(tt.query(t, p, "#{pane_left}"))
				}
				if lefts[shell] >= lefts[tree] || lefts[tree] >= lefts[version] || lefts[version] >= lefts[tt.Pane] {
					t.Errorf("%d 回目: 並びの左端 = シェル %d、木 %d、版 %d、ファイル %d, want この順", i+1, lefts[shell], lefts[tree], lefts[version], lefts[tt.Pane])
				}
				w := tt.paneWidths(t)
				got := map[string]int{"shell": w[shell], "tree": w[tree], "version": w[version], "file": w[tt.Pane]}
				switch {
				case i < tc.base:
				case i == tc.base:
					first = got
				case !tc.switchFile && !maps.Equal(got, first):
					t.Errorf("%d 回目に開いた幅 = %v, want %d 回目と同じ %v", i+1, got, tc.base+1, first)
				case tc.switchFile && !maps.EqualFunc(got, first, near):
					// 版を半分に割り直す幅と木の 22% の丸めで、1 列ほどずれうる（狭まり続けはしない）。
					t.Errorf("%d 回目に開いた幅 = %v, want %d 回目と 2 列以内 %v", i+1, got, tc.base+1, first)
				}
				if tc.switchFile {
					version = tt.reopenLeft(t, version)
				}
				if err := tt.ClosePane(ctx, tree); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

// TestTmuxSplitPaneLeftOfAnchorMoves は、版のペインの左に木を開いたまま（pane/open の Anchor。#584）、ファイルを何度も移っても
// （版を閉じてファイルのペインの左に開き直す）、ファイルのペインが半分に割られず、移るたびの幅が変わらないことを確かめる。
// ファイルのペインの左に何も無い配置（window にファイルのペイン 1 つだけから見比べを始める。ふつうの使い方）と、左にシェルのある配置を見る。
// 移ると、版を開き直すときに木の右の残りを半分に割り直すので、ファイルのペインは木を開いた直後より木の幅の半分ほど狭まりうる
// （シェル無しで 99 → 88 列、シェル有りで 69 → 61 列）。その後は、移っても、木を閉じて開き直してから移っても変わらない。
// 直す前は、左に何も無い配置で、版を開いたときにファイルのペインの覚えた値を消していたので、木を知らないまま版を開き直し、
// ファイルのペインが 99 → 49 列になった（PR #586 のレビューの必須 1）。
//
// req: FR-393
func TestTmuxSplitPaneLeftOfAnchorMoves(t *testing.T) {
	sleep := Command{Args: []string{"sleep", "600"}}
	for _, tc := range []struct {
		name  string
		shell bool
	}{{"左に何も無い", false}, {"左にシェルがある", true}} {
		t.Run(tc.name, func(t *testing.T) {
			tt := newTestTmux(t)
			ctx := testCtx(t)
			if tc.shell {
				if _, err := tt.SplitPane(ctx, SplitOptions{Target: tt.Pane, Direction: Left, Size: 30, Command: sleep}); err != nil {
					t.Fatal(err)
				}
			}
			version, err := tt.SplitPane(ctx, SplitOptions{Target: tt.Pane, Direction: Left, Transient: true, Command: sleep})
			if err != nil {
				t.Fatal(err)
			}
			tree, err := tt.SplitPane(ctx, SplitOptions{Target: version, Direction: Left, Size: 22, Keep: tt.Pane, Command: sleep})
			if err != nil {
				t.Fatal(err)
			}
			w := tt.paneWidths(t)
			opened := map[string]int{"tree": w[tree], "file": w[tt.Pane]}
			var first map[string]int
			for i := range 5 {
				version = tt.reopenLeft(t, version)
				w := tt.paneWidths(t)
				got := map[string]int{"tree": w[tree], "version": w[version], "file": w[tt.Pane]}
				if got["file"] < opened["file"]-opened["tree"]/2-2 {
					t.Errorf("%d 回目に移った後のファイルのペイン = %d 列（%v）, want 木を開いた直後の %d 列から木の半分ほどまで", i+1, got["file"], got, opened["file"])
				}
				if !near(got["tree"], opened["tree"]) {
					t.Errorf("%d 回目に移った後の木 = %d 列, want 開いた直後の %d 列", i+1, got["tree"], opened["tree"])
				}
				if i == 0 {
					first = got
				} else if !maps.EqualFunc(got, first, near) {
					t.Errorf("%d 回目に移った後の幅 = %v, want 1 回目と 2 列以内 %v", i+1, got, first)
				}
			}
			// 木を閉じて開き直し、木を開いたまま移るのをくり返しても、ファイルのペインと木は移った後の幅のままである。
			for i := range 3 {
				if err = tt.ClosePane(ctx, tree); err != nil {
					t.Fatal(err)
				}
				if tree, err = tt.SplitPane(ctx, SplitOptions{Target: version, Direction: Left, Size: 22, Keep: tt.Pane, Command: sleep}); err != nil {
					t.Fatal(err)
				}
				version = tt.reopenLeft(t, version)
				w := tt.paneWidths(t)
				if got := (map[string]int{"tree": w[tree], "version": w[version], "file": w[tt.Pane]}); !maps.EqualFunc(got, first, near) {
					t.Errorf("木を開き直して %d 回目に移った後の幅 = %v, want 最初に移った後と 2 列以内 %v", i+1, got, first)
				}
			}
		})
	}
}

// TestTmuxSplitPaneLeftRestoresChain は、左隣より左のペイン（シェル）が覚えた幅より広がっていても、左端から順に戻し、
// 左隣（木）と元のペインの幅が前に開いたときと同じになることを確かめる（#579）。
// シェルと木の間にあったペインを閉じたときや、利用者が手でシェルを広げたとき（同じく覚えた幅へ戻す。PR #577 のレビューの推奨 4）に当たる。
func TestTmuxSplitPaneLeftRestoresChain(t *testing.T) {
	tt := newTestTmux(t)
	ctx := testCtx(t)
	shell, err := tt.SplitPane(ctx, SplitOptions{Target: tt.Pane, Direction: Left, Size: 30, Command: Command{Args: []string{"sleep", "600"}}})
	if err != nil {
		t.Fatal(err)
	}
	tree, _ := tt.openTree(t, shell)
	pane, err := tt.SplitPane(ctx, SplitOptions{Target: tt.Pane, Direction: Left, Transient: true, Command: Command{Args: []string{"sleep", "600"}}})
	if err != nil {
		t.Fatal(err)
	}
	first := tt.paneWidths(t)
	if _, err := tt.run(ctx, "resize-pane", "-t", shell, "-x", "80"); err != nil {
		t.Fatal(err)
	}
	next := tt.reopenLeft(t, pane)
	if w := tt.paneWidths(t); w[shell] != first[shell] || w[tree] != first[tree] || w[next] != first[pane] || w[tt.Pane] != first[tt.Pane] {
		t.Errorf("シェルを広げた後に開き直した幅: シェル %d、木 %d、版 %d、元 %d, want %d、%d、%d、%d",
			w[shell], w[tree], w[next], w[tt.Pane], first[shell], first[tree], first[pane], first[tt.Pane])
	}
}

// nestedLeft は、元のペイン（ファイル）の左に、入れ子の分割の列を作る（#583）。
// 200 列で「シェル | ファイル（140 列）」にした後、シェルを上下に割り（下の段が 20 行）、上の段をさらに左右に割る（右が 30 列）。
// 並びは「[シェル | 右上] / 下の段 | ファイル」になる。シェル、右上、下の段のペインの ID を返す。
func (tt *testTmux) nestedLeft(t *testing.T) (shell, upper, lower string) {
	t.Helper()
	ctx := testCtx(t)
	split := func(args ...string) string {
		t.Helper()
		out, err := tt.run(ctx, append([]string{"split-window", "-d", "-P", "-F", "#{pane_id}"}, append(args, "sleep 600")...)...)
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(out)
	}
	shell = split("-h", "-b", "-t", tt.Pane, "-l", "59")
	lower = split("-v", "-t", shell, "-l", "20")
	upper = split("-h", "-t", shell, "-l", "30")
	if w := tt.paneWidths(t); w[tt.Pane] != 140 {
		t.Fatalf("ファイルのペインの幅 = %d, want 140（%v）", w[tt.Pane], w)
	}
	return shell, upper, lower
}

// TestTmuxSplitPaneLeftNested は、元のペインの左の列が入れ子の分割（「[A | B] / C」）でも、木と版を左に開いて閉じるのをくり返したときに、
// ファイルのペインと左の列のペインの幅が 1 回目と同じであることを確かめる（#583）。
// 直す前は、左端から resize-pane -x で戻すと、入れ子の最後の子（右上）が縮めた幅を入れ子の中の左隣へ渡すだけで、ファイルのペインまで届かず、
// 木だけの開閉でファイルのペインが 109、85、66、51 列、版を挟むと 109、42、15、5 列と狭まった。
//
// req: FR-393
func TestTmuxSplitPaneLeftNested(t *testing.T) {
	sleep := Command{Args: []string{"sleep", "600"}}
	for _, tc := range []struct {
		name string
		// dropLower は、下の段を閉じて、上の段だけの入れ子（同じ向きの分割の中の左右の分割）にするかである。
		dropLower bool
		// diff は、木を開いている間に版を開いて閉じるかである。
		diff bool
	}{
		{"木だけを開閉する", false, false},
		{"版の開閉を挟む", false, true},
		{"下の段を閉じた後に木だけを開閉する", true, false},
		{"下の段を閉じた後に版の開閉を挟む", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tt := newTestTmux(t)
			ctx := testCtx(t)
			shell, upper, lower := tt.nestedLeft(t)
			if tc.dropLower {
				if err := tt.ClosePane(ctx, lower); err != nil {
					t.Fatal(err)
				}
			}
			var first map[string]int
			for i := range 4 {
				tree, err := tt.SplitPane(ctx, SplitOptions{Target: tt.Pane, Direction: Left, Size: 22, Command: sleep})
				if err != nil {
					t.Fatal(err)
				}
				w := tt.paneWidths(t)
				got := map[string]int{"shell": w[shell], "upper": w[upper], "tree": w[tree], "file": w[tt.Pane]}
				if i == 0 {
					first = got
				} else if !maps.Equal(got, first) {
					t.Errorf("%d 回目に木を開いた幅 = %v, want 1 回目と同じ %v", i+1, got, first)
				}
				if tc.diff {
					tt.openCloseDiff(t)
				}
				if err := tt.ClosePane(ctx, tree); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

// TestTmuxLayoutRightBorderPane は、window_layout を木にして、ペインの右の境目を動かせるペインと境目の深さを選べることを確かめる（#583）。
// layout の文字列は、tmux 3.4 で nestedLeft と同じ並びを作り、木を開いたものと、下の段を閉じたものである。
func TestTmuxLayoutRightBorderPane(t *testing.T) {
	for _, tc := range []struct {
		name, layout string
		// want は、ペインの ID ごとの「動かせるペイン 深さ」である。動かせなければ空である。
		want map[string]string
	}{
		{
			"入れ子でない", "bb62,200x50,0,0{59x50,0,0,1,30x50,60,0,4,109x50,91,0,0}",
			map[string]string{"%1": "%1 0", "%4": "%4 0", "%0": ""},
		},
		{
			"左の列が上下に割れ、上の段が左右に割れる", "5215,200x50,0,0{59x50,0,0[59x29,0,0{28x29,0,0,1,30x29,29,0,3},59x20,0,30,2],30x50,60,0,4,109x50,91,0,0}",
			// 右上（%3）の右の境目は列の境目で、列の中の上下の分割だけをたどって行ける下の段（%2）で動かす。
			map[string]string{"%1": "%1 2", "%3": "%2 0", "%2": "%2 0", "%4": "%4 0"},
		},
		{
			"下の段を閉じた後で、木を開いていない", "5ac2,200x50,0,0{64x50,0,0{31x50,0,0,1,32x50,32,0,3},135x50,65,0,0}",
			// 列の中に上下の分割だけで行ける葉が無いので、列の次の子（最後の子）のファイルのペイン（%0）で動かす。
			map[string]string{"%1": "%1 1", "%3": "%0 0"},
		},
		{
			"下の段を閉じた後で、木を開いている", "0000,200x50,0,0{64x50,0,0{31x50,0,0,1,32x50,32,0,3},30x50,65,0,4,104x50,96,0,0}",
			// 列の次の子（木）が最後の子でないので、列の境目を動かせるペインが無い。
			map[string]string{"%3": "", "%4": "%4 0"},
		},
	} {
		root, err := parseTmuxLayout(tc.layout)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		for id, want := range tc.want {
			got := ""
			if pane, depth, ok := root.rightBorderPane(id); ok {
				got = fmt.Sprintf("%s %d", pane, depth)
			}
			if got != want {
				t.Errorf("%s: rightBorderPane(%s) = %q, want %q", tc.name, id, got, want)
			}
		}
	}
	for _, bad := range []string{"", "bb62", "bb62,200x50,0,0", "bb62,200x50,0,0{59x50,0,0,1", "bb62,200x50,0,0{59x50,0,0,1]", "bb62,200x50,0,0,1,"} {
		if _, err := parseTmuxLayout(bad); err == nil {
			t.Errorf("parseTmuxLayout(%q) が形の違う値を読んだ", bad)
		}
	}
}

func TestLeftMemo(t *testing.T) {
	m := leftMemo{window: 200, opened: "%5", widths: []leftWidth{{"%3", 44}, {"%1", 59}}}
	s := m.String()
	if s != "200 %5 %3 44 %1 59" {
		t.Fatalf("String = %q", s)
	}
	got, ok := parseLeftMemo(strings.Fields(s))
	if !ok || got.String() != s {
		t.Errorf("parseLeftMemo(%q) = %+v, %v", s, got, ok)
	}
	if w, ok := got.width("%1", 160); !ok || w != 47 {
		t.Errorf("width(%%1, 160) = %d, %v, want 47（59 × 160 / 200 の四捨五入）", w, ok)
	}
	if _, ok := got.width("%9", 200); ok {
		t.Error("覚えていないペインの幅を返した")
	}
	// 左隣の無いペインの左に版を開いたときの、並びの無い値（#584。PR #586 のレビューの必須 1）。
	if got, ok := parseLeftMemo(strings.Fields("200 %5")); !ok || got.window != 200 || got.opened != "%5" || len(got.widths) != 0 {
		t.Errorf("parseLeftMemo(\"200 %%5\") = %+v, %v, want 並びの無い値", got, ok)
	}
	for _, bad := range []string{
		"",
		"%3 44 200 %5", // #579 より前の形
		"%3 44 200 -",
		"200 %5 %3",
		"200 x %3 44",
		"200 - %3 0",
		"0 - %3 44",
	} {
		if _, ok := parseLeftMemo(strings.Fields(bad)); ok {
			t.Errorf("parseLeftMemo(%q) が形の違う値を読んだ", bad)
		}
	}
}

func TestLeftNeighbor(t *testing.T) {
	self := tmuxPaneBox{id: "%0", left: 61, right: 199, top: 25, bottom: 49}
	for _, tc := range []struct {
		name  string
		panes []tmuxPaneBox
		want  string
	}{
		{"無い", []tmuxPaneBox{self}, ""},
		{"縦が重ならない", []tmuxPaneBox{self, {id: "%1", left: 0, right: 59, top: 0, bottom: 23}}, ""},
		{"区切りを挟まない", []tmuxPaneBox{self, {id: "%1", left: 0, right: 50, top: 0, bottom: 49}}, ""},
		{"全高", []tmuxPaneBox{self, {id: "%1", left: 0, right: 59, top: 0, bottom: 49}}, "%1"},
		{"積んだうち上端を含むもの", []tmuxPaneBox{
			self,
			{id: "%1", left: 0, right: 59, top: 0, bottom: 29},
			{id: "%2", left: 0, right: 59, top: 31, bottom: 49},
		}, "%1"},
		{"上端を含むものが無い", []tmuxPaneBox{
			self,
			{id: "%2", left: 0, right: 59, top: 31, bottom: 49},
		}, "%2"},
	} {
		got := leftNeighbor(tc.panes, self)
		id := ""
		if got != nil {
			id = got.id
		}
		if id != tc.want {
			t.Errorf("%s: leftNeighbor = %q, want %q", tc.name, id, tc.want)
		}
	}
}

func TestTmuxFocusPaneInAnotherWindow(t *testing.T) {
	tt := newTestTmux(t)
	ctx := testCtx(t)
	// 別の window のペインを作り、元の window をアクティブのままにする。
	other, err := tt.run(ctx, "new-window", "-d", "-P", "-F", "#{pane_id}", "-t", tt.session, "sleep 600")
	if err != nil {
		t.Fatal(err)
	}
	other = strings.TrimSpace(other)
	if _, err := tt.run(ctx, "split-window", "-d", "-t", other, "sleep 600"); err != nil {
		t.Fatal(err)
	}
	if err := tt.FocusPane(ctx, tt.Pane, other); err != nil {
		t.Fatal(err)
	}
	if got := tt.query(t, other, "#{window_active}#{pane_active}"); got != "11" {
		t.Errorf("window_active と pane_active = %s, want 11", got)
	}
}

// TestTmuxFocusPaneInAnotherSession は、tmux の client が別のセッションを表示しているとき、
// FocusPane がその client をペインのセッションへ切り替えることを確かめる（FR-112 で動かした client。PR #188 のレビュー）。
func TestTmuxFocusPaneInAnotherSession(t *testing.T) {
	tt := newTestTmux(t)
	ctx := testCtx(t)
	other, err := tt.run(ctx, "new-session", "-d", "-s", "other", "-P", "-F", "#{pane_id}", "sleep 600")
	if err != nil {
		t.Fatal(err)
	}
	other = strings.TrimSpace(other)
	if _, err = tt.run(ctx, "split-window", "-d", "-t", other, "sleep 600"); err != nil {
		t.Fatal(err)
	}
	client := tt.attachClient(t, tt.session)
	if err = tt.FocusPane(ctx, tt.Pane, other); err != nil {
		t.Fatal(err)
	}
	out, err := tt.run(ctx, "list-clients", "-F", "#{client_name}\t#{session_name}\t#{pane_id}")
	if err != nil {
		t.Fatal(err)
	}
	if want := client + "\tother\t" + other; strings.TrimSpace(out) != want {
		t.Errorf("list-clients = %q, want %q", strings.TrimSpace(out), want)
	}
}

// TestTmuxFocusPaneSameWindow は、client が表示している window の中のペインへ移ることを確かめる。
func TestTmuxFocusPaneSameWindow(t *testing.T) {
	tt := newTestTmux(t)
	ctx := testCtx(t)
	other, err := tt.run(ctx, "split-window", "-d", "-P", "-F", "#{pane_id}", "-t", tt.Pane, "sleep 600")
	if err != nil {
		t.Fatal(err)
	}
	other = strings.TrimSpace(other)
	tt.attachClient(t, tt.session)
	if err = tt.FocusPane(ctx, tt.Pane, other); err != nil {
		t.Fatal(err)
	}
	if got := tt.query(t, other, "#{pane_active}"); got != "1" {
		t.Errorf("pane_active = %s, want 1", got)
	}
}

// TestTmuxFocusPaneSwitchesFromClient は、tmux の client が 2 つあるとき、最後に操作された方ではなく、
// from のペインを表示している方を切り替えることを確かめる（PR #188 の再レビュー。client_activity は秒の単位）。
func TestTmuxFocusPaneSwitchesFromClient(t *testing.T) {
	tt := newTestTmux(t)
	ctx := testCtx(t)
	target, err := tt.run(ctx, "new-window", "-d", "-P", "-F", "#{pane_id}", "-t", tt.session, "sleep 600")
	if err != nil {
		t.Fatal(err)
	}
	target = strings.TrimSpace(target)
	if _, err = tt.run(ctx, "new-session", "-d", "-s", "other", "sleep 600"); err != nil {
		t.Fatal(err)
	}
	mine := tt.attachClient(t, tt.session)
	// 後から繋いだ方が、最後に操作された client になる（同じ秒なら list-clients の順による）。
	others := tt.attachClient(t, "other")
	if err = tt.FocusPane(ctx, tt.Pane, target); err != nil {
		t.Fatal(err)
	}
	out, err := tt.run(ctx, "list-clients", "-F", "#{client_name}\t#{session_name}\t#{pane_id}")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for line := range strings.SplitSeq(strings.TrimSpace(out), "\n") {
		name, rest, _ := strings.Cut(line, "\t")
		got[name] = rest
	}
	if want := "mux\t" + target; got[mine] != want {
		t.Errorf("from の client %s = %q, want %q", mine, got[mine], want)
	}
	if !strings.HasPrefix(got[others], "other\t") {
		t.Errorf("別の client %s = %q, want other のまま", others, got[others])
	}
}

func TestTmuxFocusPaneUnknown(t *testing.T) {
	tt := newTestTmux(t)
	if err := tt.FocusPane(testCtx(t), tt.Pane, "%999"); err == nil {
		t.Error("無いペインへ移って誤りにならなかった")
	}
	if err := tt.FocusPane(testCtx(t), "", tt.Pane); !errors.Is(err, ErrNoTarget) {
		t.Errorf("from が空: err = %v, want ErrNoTarget", err)
	}
}

// TestTmuxPopupContextCanceled は、開いたか分かる前に ctx が終わっても、ポップアップを開いたまま残さないことを確かめる。
// display-popup を差し止める包みのスクリプトを Bin にして、display-popup が起動してから ctx を切り、
// OpenPopup が ctx の誤りを返した後にポップアップを開かせる（PR #188 の再レビュー）。
//
// 時間の上限で順序を作らない。ctx を時間で切ると、負荷で client の問い合わせが上限を超えることがある。
// また、層は印ができた時点で閉じるので、中のコマンドが何かを書く前に閉じることがあり、中のコマンドの出力は待てない（#313）。
// display-popup はポップアップが閉じるまで戻らないので、包みのスクリプトが display-popup の終わりを書けば、閉じたことになる。
func TestTmuxPopupContextCanceled(t *testing.T) {
	tt := newTestTmux(t)
	tt.attachClient(t, tt.session)
	dir := t.TempDir()
	// OpenPopup の印のディレクトリ（os.MkdirTemp）を、このテストのディレクトリの下に作らせる。
	popupTmp := filepath.Join(dir, "tmp")
	if err := os.Mkdir(popupTmp, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", popupTmp)
	started := filepath.Join(dir, "started")
	goAhead := filepath.Join(dir, "go")
	closed := filepath.Join(dir, "closed")
	slow := filepath.Join(dir, "slow-tmux")
	// display-popup だけを、started を作ってから go ができるまで止める。
	// display-popup が戻ったら、そのときに印があったか（ポップアップが開いたか）を closed に書く。
	// 印のディレクトリは、この包みが終わった後に層が消す。
	script := "#!/bin/sh\n" +
		"case \" $* \" in *' display-popup -E '*)\n" +
		"\t: > " + shellQuote(started) + "\n" +
		"\twhile [ ! -e " + shellQuote(goAhead) + " ]; do sleep 0.01; done\n" +
		"\t" + shellQuote(tt.Bin) + " \"$@\"\n" +
		"\tstatus=$?\n" +
		"\tset -- " + shellQuote(popupTmp) + "/vi-imitation-popup-*/ready\n" +
		"\tif [ -e \"$1\" ]; then echo opened; else echo not-opened; fi > " + shellQuote(closed+".tmp") + "\n" +
		"\tmv " + shellQuote(closed+".tmp") + " " + shellQuote(closed) + "\n" +
		"\texit $status;;\n" +
		"esac\n" +
		"exec " + shellQuote(tt.Bin) + " \"$@\"\n"
	if err := os.WriteFile(slow, []byte(script), 0o700); err != nil { //nolint:gosec // テスト用の実行ファイル
		t.Fatal(err)
	}
	slowTmux := &Tmux{Bin: slow, Socket: tt.Socket, Pane: tt.Pane}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		// display-popup が起動してから ctx を切る。
		for ctx.Err() == nil {
			if _, err := os.Stat(started); err == nil {
				cancel()
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()
	err := slowTmux.OpenPopup(ctx, PopupOptions{Target: tt.Pane, Command: Command{Args: []string{"sleep", "600"}}})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	// ctx の誤りが返った後に、ポップアップを開かせる。層はそれを見つけて閉じる。
	if err = os.WriteFile(goAhead, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := waitFile(t, closed); got != "opened\n" {
		t.Fatalf("display-popup が戻ったときの印 = %q, want ポップアップが開いていた", got)
	}
	// 印のディレクトリは、display-popup が終わった後に層が消す。
	deadline := time.Now().Add(5 * time.Second)
	for {
		left, _ := filepath.Glob(filepath.Join(popupTmp, "vi-imitation-popup-*"))
		if len(left) == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("印のディレクトリが残っている: %v", left)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestTmuxPopupClientInGroupedSession は、グループにしたセッションで、元のペインの window を表示している
// tmux の client を選ぶことを確かめる（PR #188 のレビュー）。
func TestTmuxPopupClientInGroupedSession(t *testing.T) {
	tt := newTestTmux(t)
	ctx := testCtx(t)
	if _, err := tt.run(ctx, "new-window", "-d", "-t", tt.session, "sleep 600"); err != nil {
		t.Fatal(err)
	}
	if _, err := tt.run(ctx, "new-session", "-d", "-t", tt.session, "-s", "grouped"); err != nil {
		t.Fatal(err)
	}
	// grouped の client は別の window を表示させる。
	if _, err := tt.run(ctx, "select-window", "-t", "grouped:1"); err != nil {
		t.Fatal(err)
	}
	showing := tt.attachClient(t, tt.session)
	tt.attachClient(t, "grouped")
	got, err := tt.client(ctx, tt.Pane)
	if err != nil {
		t.Fatal(err)
	}
	if got.name != showing {
		t.Errorf("client = %s, want 元のペインの window を表示している %s", got.name, showing)
	}
}

func TestTmuxEmptyTarget(t *testing.T) {
	tt := newTestTmux(t)
	ctx := testCtx(t)
	cmd := Command{Args: []string{"true"}}
	if _, err := tt.SplitPane(ctx, SplitOptions{Command: cmd}); !errors.Is(err, ErrNoTarget) {
		t.Errorf("SplitPane: err = %v, want ErrNoTarget", err)
	}
	if err := tt.OpenPopup(ctx, PopupOptions{Command: cmd}); !errors.Is(err, ErrNoTarget) {
		t.Errorf("OpenPopup: err = %v, want ErrNoTarget", err)
	}
}

func TestTmuxClosePaneUnknown(t *testing.T) {
	tt := newTestTmux(t)
	if err := tt.ClosePane(testCtx(t), "%999"); err == nil {
		t.Error("無いペインを閉じて誤りにならなかった")
	}
}

func TestTmuxPopupWithoutClient(t *testing.T) {
	tt := newTestTmux(t)
	err := tt.OpenPopup(testCtx(t), PopupOptions{Target: tt.Pane, Command: Command{Args: []string{"true"}}})
	if err == nil || !strings.Contains(err.Error(), "no client") {
		t.Errorf("tmux の client が無いのに err = %v", err)
	}
}

// clientNames は、テスト用の tmux のサーバーの client の名前の集合を返す。
func (tt *testTmux) clientNames(t *testing.T) map[string]bool {
	t.Helper()
	out, err := tt.run(testCtx(t), "list-clients", "-F", "#{client_name}")
	if err != nil {
		return nil
	}
	names := map[string]bool{}
	for n := range strings.FieldsSeq(out) {
		names[n] = true
	}
	return names
}

// attachClient は、script(1) で疑似端末を作り、その中でテスト用の tmux のサーバーの session へ client を繋ぎ、
// その client の名前を返す。script が無ければ skip する。
func (tt *testTmux) attachClient(t *testing.T, session string) string {
	t.Helper()
	script, err := exec.LookPath("script")
	if err != nil {
		t.Skip("script が無い")
	}
	before := tt.clientNames(t)
	attach := shellJoin([]string{tt.Bin, "-S", tt.Socket, "attach", "-t", session})
	cmd := exec.Command(script, "-qfec", attach, "/dev/null") //nolint:gosec // テスト用の tmux の client
	cmd.Env = append(tmuxFreeEnv(), "TERM=xterm-256color")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stdout = io.Discard
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = stdin.Close()
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		_ = cmd.Wait()
	})
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		for n := range tt.clientNames(t) {
			if !before[n] {
				return n
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Skip("script の中の tmux の client が繋がらない")
	return ""
}

// TestTmuxPaneFocused は、PaneFocused が、tmux の client の表示している window のアクティブなペインだけを true にすることを確かめる（#244）。
// tmux の client が無ければ、どのペインも false である。
func TestTmuxPaneFocused(t *testing.T) {
	tt := newTestTmux(t)
	ctx := testCtx(t)
	other, err := tt.run(ctx, "split-window", "-d", "-P", "-F", "#{pane_id}", "-t", tt.Pane, "sleep 600")
	if err != nil {
		t.Fatal(err)
	}
	other = strings.TrimSpace(other)
	if got, err := tt.PaneFocused(ctx, tt.Pane); err != nil || got {
		t.Errorf("PaneFocused without a client = %v, %v; want false", got, err)
	}
	tt.attachClient(t, tt.session)
	if got, err := tt.PaneFocused(ctx, tt.Pane); err != nil || !got {
		t.Errorf("PaneFocused(active pane) = %v, %v; want true", got, err)
	}
	if got, err := tt.PaneFocused(ctx, other); err != nil || got {
		t.Errorf("PaneFocused(inactive pane) = %v, %v; want false", got, err)
	}
	// 別の window へ移ったら、元の window のアクティブなペインも false になる。
	if _, err := tt.run(ctx, "new-window", "-t", tt.session, "sleep 600"); err != nil {
		t.Fatal(err)
	}
	if got, err := tt.PaneFocused(ctx, tt.Pane); err != nil || got {
		t.Errorf("PaneFocused after switching windows = %v, %v; want false", got, err)
	}
	if _, err := tt.PaneFocused(ctx, "%999"); !errors.Is(err, errNoPane) {
		t.Errorf("PaneFocused(unknown) = %v, want errNoPane", err)
	}
}

// TestTmuxPopupBusy は、ポップアップが開いている間の 2 つ目の OpenPopup が ErrPopupBusy を返し、
// 中のコマンドを起動しないことを確かめる（PR #188 のレビュー）。
func TestTmuxPopupBusy(t *testing.T) {
	tt := newTestTmux(t)
	tt.attachClient(t, tt.session)
	ctx := testCtx(t)
	first := filepath.Join(t.TempDir(), "first")
	if err := tt.OpenPopup(ctx, PopupOptions{Target: tt.Pane, Command: Command{Args: writeCommand(first)}}); err != nil {
		t.Fatal(err)
	}
	waitFile(t, first)
	second := filepath.Join(t.TempDir(), "second")
	err := tt.OpenPopup(ctx, PopupOptions{Target: tt.Pane, Command: Command{Args: writeCommand(second)}})
	if !errors.Is(err, ErrPopupBusy) {
		t.Errorf("2 つ目の OpenPopup: err = %v, want ErrPopupBusy", err)
	}
	time.Sleep(100 * time.Millisecond)
	if _, statErr := os.Stat(second); statErr == nil {
		t.Error("2 つ目のポップアップのコマンドが起動した")
	}
	if err = tt.ClosePopup(ctx, tt.Pane); err != nil {
		t.Fatal(err)
	}
}

// TestTmuxPopupQuickCommand は、中のコマンドがすぐ終わっても ErrPopupBusy と取り違えないことを確かめる。
func TestTmuxPopupQuickCommand(t *testing.T) {
	tt := newTestTmux(t)
	tt.attachClient(t, tt.session)
	ctx := testCtx(t)
	for range 5 {
		if err := tt.OpenPopup(ctx, PopupOptions{Target: tt.Pane, Command: Command{Args: []string{"true"}}}); err != nil {
			t.Fatalf("すぐ終わるコマンドで err = %v", err)
		}
	}
}

// TestTmuxClosePopupOnlyOwn は、この層が開いていないポップアップを ClosePopup が閉じないことを確かめる。
func TestTmuxClosePopupOnlyOwn(t *testing.T) {
	tt := newTestTmux(t)
	client := tt.attachClient(t, tt.session)
	ctx := testCtx(t)
	// 利用者が開いたポップアップの代わりに、tmux のコマンドで直接開く。
	out := filepath.Join(t.TempDir(), "other")
	other := shellJoin(writeCommand(out))
	cmd := exec.Command(tt.Bin, "-S", tt.Socket, "display-popup", "-E", "-c", client, other) //nolint:gosec // テスト用の tmux
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = tt.run(testCtx(t), "display-popup", "-C", "-c", client)
		_ = cmd.Wait()
	})
	pid, err := strconv.Atoi(strings.Split(waitFile(t, out), "\n")[2])
	if err != nil {
		t.Fatal(err)
	}
	if err = tt.ClosePopup(ctx, tt.Pane); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if syscall.Kill(pid, 0) != nil {
		t.Error("この層が開いていないポップアップを閉じた")
	}
}

// TestTmuxPopupKeepOnFailure は、KeepOnFailure のポップアップ（keepScript で包む）が、コマンドが 0 でない終了コードで終わったときだけ
// キーを待って開いたまま残り、0 で終わったときと、KeepOnFailure でないポップアップは閉じることを確かめる（FR-168）。
// 開いているかは、層が開いた display-popup のプロセスが動いているか（tmuxPopup.exited）で見る（display-popup はポップアップが閉じるまで戻らない）。
//
// req: FR-168
func TestTmuxPopupKeepOnFailure(t *testing.T) {
	tt := newTestTmux(t)
	tt.attachClient(t, tt.session)
	ctx := testCtx(t)
	for _, tc := range []struct {
		name     string
		keep     bool
		status   int
		wantOpen bool
	}{
		{"keep の 0 は閉じる", true, 0, false},
		{"keep の 3 は残す", true, 3, true},
		{"keep でない 3 は閉じる", false, 3, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := filepath.Join(t.TempDir(), "out")
			// 層が開いたと見て表に入れるまで（印のファイルを見張る間隔）、すぐには終わらない。
			script := fmt.Sprintf(`echo done > "$1"; sleep 0.3; exit %d`, tc.status)
			err := tt.OpenPopup(ctx, PopupOptions{
				Target: tt.Pane, KeepOnFailure: tc.keep,
				Command: Command{Args: []string{"sh", "-c", script, "sh", out}},
			})
			if err != nil {
				t.Fatal(err)
			}
			waitFile(t, out)
			tt.mu.Lock()
			p := tt.popups[tt.Pane]
			tt.mu.Unlock()
			if p == nil {
				t.Fatal("開いたポップアップが表に無い")
			}
			select {
			case <-p.exited:
				if tc.wantOpen {
					t.Error("終了コードが 0 でないのに、ポップアップが閉じた")
				}
			case <-time.After(2 * time.Second):
				if !tc.wantOpen {
					t.Error("コマンドが終わった後も、ポップアップが開いている")
				}
			}
			if err := tt.ClosePopup(ctx, tt.Pane); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestTmuxPopup(t *testing.T) {
	tt := newTestTmux(t)
	tt.attachClient(t, tt.session)
	ctx := testCtx(t)
	out := filepath.Join(t.TempDir(), "out")
	dir := t.TempDir()
	err := tt.OpenPopup(ctx, PopupOptions{
		Target: tt.Pane, Width: 50, Height: 40,
		Command: Command{Args: writeCommand(out), Env: map[string]string{"V": "popup value"}, Dir: dir},
	})
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(waitFile(t, out), "\n")
	if lines[0] != "popup value" {
		t.Errorf("環境変数 V = %q, want %q", lines[0], "popup value")
	}
	if got, _ := filepath.EvalSymlinks(lines[1]); got != mustEval(t, dir) {
		t.Errorf("作業ディレクトリ = %q, want %q", lines[1], dir)
	}
	pid, err := strconv.Atoi(lines[2])
	if err != nil {
		t.Fatal(err)
	}
	if err = tt.ClosePopup(ctx, tt.Pane); err != nil {
		t.Fatal(err)
	}
	// ポップアップを閉じると、中のコマンドも終わる。
	deadline := time.Now().Add(5 * time.Second)
	for syscall.Kill(pid, 0) == nil {
		if time.Now().After(deadline) {
			t.Fatalf("ClosePopup の後もポップアップの中のプロセス %d が残っている", pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// ScreenWidth は、ポップアップを出す tmux の client の端末の列数（client_width）を返す。ペインの幅ではない（FR-149）。
//
// req: FR-149
func TestTmuxScreenWidth(t *testing.T) {
	tt := newTestTmux(t)
	ctx := testCtx(t)
	if _, err := tt.ScreenWidth(ctx, ""); !errors.Is(err, ErrNoTarget) {
		t.Errorf("ScreenWidth(\"\") = %v, want ErrNoTarget", err)
	}
	if _, err := tt.ScreenWidth(ctx, tt.Pane); err == nil {
		t.Error("ScreenWidth without a client succeeded")
	}
	name := tt.attachClient(t, tt.session)
	out, err := tt.run(ctx, "display-message", "-p", "-c", name, "#{client_width}")
	if err != nil {
		t.Fatal(err)
	}
	want, _ := strconv.Atoi(strings.TrimSpace(out))
	got, err := tt.ScreenWidth(ctx, tt.Pane)
	if err != nil || got != want || got <= 0 {
		t.Errorf("ScreenWidth = %d, %v, want %d", got, err, want)
	}
	var _ ScreenWidther = tt.Tmux
}

// FocusEvents は、tmux のサーバーの設定 focus-events を読む。読むだけで変えない。
//
// req: FR-417
func TestTmuxFocusEvents(t *testing.T) {
	tt := newTestTmux(t)
	ctx := testCtx(t)
	for _, v := range []string{"off", "on"} {
		if _, err := tt.run(ctx, "set-option", "-g", "focus-events", v); err != nil {
			t.Fatal(err)
		}
		got, err := tt.FocusEvents(ctx)
		if err != nil || got != (v == "on") {
			t.Errorf("focus-events %s: FocusEvents = %v, %v", v, got, err)
		}
	}
	var _ FocusEventer = tt.Tmux
}

func mustEval(t *testing.T, p string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}
