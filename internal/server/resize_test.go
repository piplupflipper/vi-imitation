package server

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/editor"
	"github.com/piplupflipper/vi-imitation/internal/mux"
	"github.com/piplupflipper/vi-imitation/internal/mux/muxtest"
)

// pane/resize が幅を変え終えたら（leftWidths.resized）、見比べの版を開き直すときに戻す幅は、動かした後の幅になる（#736）。
//   - 版を開いて 0.2 秒後に動かし、0.3 秒後に利用者が版を直接閉じる: 分割の後 1 秒の内に閉じても、動かした後の幅を覚える
//     （resized が無ければ、初めての分割の後 1 秒の内に閉じたので覚えない）
//   - 版が閉じている間にファイルのペインを動かす: 閉じる直前の幅（動かす前の並び）を捨て、次は半分に割る
//
// req: FR-451
func TestLeftWidthsResized(t *testing.T) {
	ctx := context.Background()
	w := newLeftWidths()
	now := fakeClock(w)
	w.join(1, "t7", 172)
	w.join(4, "t8", 39)
	w.opened("t7", "t9", nil)
	w.join(2, "t9", 172)
	*now = now.Add(200 * time.Millisecond)
	// 動かしている途中の知らせ（木が広がる）。
	w.resize(4, 70)
	w.resize(2, 141)
	w.resized(map[string]int{"t8": 70, "t9": 150, "t7": 162})
	*now = now.Add(300 * time.Millisecond)
	w.leave(2)
	want := mux.SplitRestore{New: 150, Target: 162, Gone: "t9", Others: map[string]int{"t8": 70}}
	if r, why := w.take(ctx, "t7", time.Second); why != "restore" || !reflect.DeepEqual(r, want) {
		t.Errorf("take = %+v, %q, want %+v（動かした後の幅）, restore", r, why, want)
	}
	// 版が閉じている間にファイルのペインを動かしたら、覚えた値を捨てる。
	w.resized(map[string]int{"t8": 50, "t7": 274})
	if r, why := w.take(ctx, "t7", time.Second); why != "none" {
		t.Errorf("閉じている間に動かした後の take = %+v, %q, want none", r, why)
	}
	// nil と空でも呼べる。
	var none *leftWidths
	none.resized(map[string]int{"t7": 1})
	w.resized(nil)
}

// resizePanes は、server を起動した環境の端末多重化ソフトの層で幅を変える（#736）。
// 端末多重化ソフトの外は editor.ErrResizeUnsupported を返す。herdr app では、mod の結果の桁を返し、mod が resize を知らなければ
// editor.ErrResizeUnsupported を、並んでいなければ editor.ErrResizeLayout を包んだ誤りを返す（偽の hc の 1 回は 80〜100 ms）。
//
// req: FR-451
func TestResizePanesHerdrApp(t *testing.T) {
	for _, name := range []string{"TMUX", "TMUX_PANE", "HERDR_ENV", "HERDR_PANE_ID", "HERDR_SOCKET_PATH", "HC_TERMINAL_ID", "HC_TERMINAL_SOCKET"} {
		t.Setenv(name, "")
	}
	s := &Server{log: slog.New(slog.DiscardHandler)}
	if _, err := s.resizePanes([]editor.PaneResize{{Pane: "a"}, {Pane: "b"}}); !errors.Is(err, editor.ErrResizeUnsupported) {
		t.Errorf("端末多重化ソフトの外の resizePanes = %v, want ErrResizeUnsupported", err)
	}

	hc := inHerdrApp(t)
	hc.Delay(t, 80*time.Millisecond, 100*time.Millisecond)
	for term, c := range map[string]int{"t8": 50, "t9": 30, "t7": 116} {
		if err := hc.SetCols(term, c); err != nil {
			t.Fatal(err)
		}
	}
	var mode atomic.Int32
	hc.ServeMod(t, func(_ string, req muxtest.Request) muxtest.Reply {
		switch mode.Load() {
		case 1:
			return muxtest.Reply{Error: "unknown op resize"}
		case 2:
			return muxtest.Reply{Error: "not side by side", Layout: true}
		}
		var cells []int
		for _, p := range req.Panes {
			cells = append(cells, p.Cells)
		}
		return muxtest.Reply{Cells: cells}
	})
	s = &Server{log: slog.New(slog.DiscardHandler), leftWidths: newLeftWidths()}
	s.leftWidths.join(1, "t7", 116)
	s.leftWidths.join(4, "t8", 50)
	s.leftWidths.opened("t7", "t9", nil)
	s.leftWidths.join(2, "t9", 30)
	panes := []editor.PaneResize{{Pane: "t8", Percent: 25}, {Pane: "t9"}, {Pane: "t7"}}
	cells, err := s.resizePanes(panes)
	if err != nil || !slices.Equal(cells, []int{49, 73, 74}) {
		t.Fatalf("resizePanes = %v, %v; want [49 73 74]", cells, err)
	}
	// 動かした後の幅を、見比べの版を開き直すときに戻す幅に入れる（版を閉じた後の take が動かした後の幅を返す）。
	s.leftWidths.leave(2)
	want := mux.SplitRestore{New: 73, Target: 74, Gone: "t9", Others: map[string]int{"t8": 49}}
	if r, why := s.leftWidths.take(context.Background(), "t7", time.Second); why != "restore" || !reflect.DeepEqual(r, want) {
		t.Errorf("take = %+v, %q, want %+v", r, why, want)
	}
	mode.Store(1)
	if _, err := s.resizePanes(panes); !errors.Is(err, editor.ErrResizeUnsupported) || !strings.Contains(err.Error(), "herdr-app-mod") {
		t.Errorf("古い mod の resizePanes = %v, want ErrResizeUnsupported と入れ直しの案内", err)
	}
	mode.Store(2)
	if _, err := s.resizePanes(panes); !errors.Is(err, editor.ErrResizeLayout) {
		t.Errorf("並んでいない resizePanes = %v, want ErrResizeLayout", err)
	}
}

// resizePanes は、tmux の中では tmux の層（実物の tmux -L の独自のサーバー）で幅を変える（#736）。
// 並んでいないペインは editor.ErrResizeLayout を包んだ誤りにする。
//
// req: FR-451
func TestResizePanesTmux(t *testing.T) {
	bin, err := exec.LookPath("tmux")
	if err != nil {
		t.Skip("tmux が無い")
	}
	name := "vi-imitation-server-resize-" + strconv.Itoa(os.Getpid())
	run := func(args ...string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, bin, append([]string{"-L", name, "-f", "/dev/null"}, args...)...) //nolint:gosec // テスト用の tmux
		cmd.Env = slices.DeleteFunc(os.Environ(), func(kv string) bool { return strings.HasPrefix(kv, "TMUX=") || strings.HasPrefix(kv, "TMUX_PANE=") })
		out, rerr := cmd.CombinedOutput()
		if rerr != nil {
			t.Fatalf("tmux %v: %v: %s", args, rerr, out)
		}
		return strings.TrimSpace(string(out))
	}
	run("new-session", "-d", "-s", "s", "-x", "200", "-y", "50", "sleep 600")
	socket := run("display-message", "-p", "-t", "s", "#{socket_path}")
	t.Cleanup(func() {
		// tmux のサーバーを止めてから、残ったソケットのファイルを消す（先に消すと kill-server が繋げない）。
		cmd := exec.Command(bin, "-L", name, "kill-server") //nolint:gosec // テスト用の tmux
		_ = cmd.Run()
		_ = os.Remove(socket)
	})
	file := run("display-message", "-p", "-t", "s", "#{pane_id}")
	tree := run("split-window", "-h", "-b", "-d", "-P", "-F", "#{pane_id}", "-t", file, "-l", "60", "sleep 600")
	for _, n := range []string{"HERDR_ENV", "HC_TERMINAL_ID", "HC_TERMINAL_SOCKET"} {
		t.Setenv(n, "")
	}
	t.Setenv("TMUX", socket+",1,0")
	t.Setenv("TMUX_PANE", file)
	s := &Server{log: slog.New(slog.DiscardHandler)}
	cells, err := s.resizePanes([]editor.PaneResize{{Pane: tree, Cells: 40}, {Pane: file}})
	if err != nil || !slices.Equal(cells, []int{40, 159}) {
		t.Fatalf("resizePanes = %v, %v; want [40 159]", cells, err)
	}
	if got := run("display-message", "-p", "-t", tree, "#{pane_width}"); got != "40" {
		t.Errorf("木の幅 = %s, want 40", got)
	}
	if _, err := s.resizePanes([]editor.PaneResize{{Pane: file}, {Pane: tree}}); !errors.Is(err, editor.ErrResizeLayout) {
		t.Errorf("逆の順の resizePanes = %v, want ErrResizeLayout", err)
	}
}
