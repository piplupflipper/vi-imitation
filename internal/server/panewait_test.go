package server

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/editor"
	"github.com/piplupflipper/vi-imitation/internal/mux/muxtest"
)

// pane/open の Wait（#575）は、editor が Config.OpenPane（openPane）の戻りを待ってから応答する。
// Wait そのもの（応答を遅らせること）は internal/editor の TestComponentPaneWait が確かめる。
// この節のテストは、Wait が頼る前提（openPane の既存の振る舞い）の確かめで、#575 の変更の前の main でも通る。
// #574 などで openPane や、herdr app の mod が結果を書く時点が変わったときに、並びが崩れないかを見張るために置く。
// 確かめるのは、openPane が端末多重化ソフトの分割（herdr の入れ替えとフォーカスの移し直し、herdr app の mod の結果）を
// 終えてから戻ることと、その後に diff/start の分割（splitPane）をしたときに、左から「木、版、ファイル」の順に並ぶことである
// （mrreview-vi の並べ方。ファイルのペインから、木を左に開き、続けて版を左に開く）。

// waitTestServer は、端末多重化ソフトの層だけを使う、ソケットのパスだけを持つ server である。
func waitTestServer(t *testing.T) *Server {
	t.Helper()
	s := &Server{log: slog.New(slog.DiscardHandler)}
	s.sock.Store(filepath.Join(t.TempDir(), "server.sock"))
	return s
}

// tmux の中で、ファイルのペインから pane/open（左、Focus なし）の openPane が戻った後に、diff/start の splitPane で版を左に開くと、
// 左から木、版、ファイルの順に並ぶ。tmux の分割は split-window が戻った時点で終わっている。
//
// req: FR-392
func TestPaneWaitOrderTmux(t *testing.T) {
	bin, err := exec.LookPath("tmux")
	if err != nil {
		t.Skip("tmux が無い")
	}
	// ソケットのパスが長くならないように、短い一時ディレクトリに置く（ソケットのパスの上限は 103 バイト）。
	sockDir, err := os.MkdirTemp("", "vit")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	tsock := filepath.Join(sockDir, "t")
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "TMUX") && !strings.HasPrefix(kv, "HERDR_") && !strings.HasPrefix(kv, "HC_") {
			env = append(env, kv)
		}
	}
	tmux := func(args ...string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, bin, append([]string{"-S", tsock, "-f", "/dev/null"}, args...)...) //nolint:gosec // テスト用の tmux
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("tmux %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	tmux("new-session", "-d", "-s", "w", "-x", "200", "-y", "50", "sleep 600")
	t.Cleanup(func() {
		cmd := exec.Command(bin, "-S", tsock, "kill-server") //nolint:gosec // テスト用の tmux
		cmd.Env = env
		_ = cmd.Run()
	})
	// 分割したペインで起動するのはテストの実行ファイルで、すぐ終わる。並びを確かめるまでペインを残す。
	tmux("set-option", "-g", "remain-on-exit", "on")
	file := tmux("display-message", "-p", "-t", "w", "#{pane_id}")
	t.Setenv("TMUX", tsock+",1,0")
	t.Setenv("TMUX_PANE", file)
	for _, name := range []string{"HERDR_ENV", "HERDR_PANE_ID", "HERDR_SOCKET_PATH", "HC_TERMINAL_ID", "HC_TERMINAL_SOCKET"} {
		t.Setenv(name, "")
	}
	s := waitTestServer(t)
	if err := s.openPane(file, 100, t.TempDir(), editor.PaneOptions{Direction: ext.PaneLeft, Size: 20}); err != nil {
		t.Fatalf("openPane = %v", err)
	}
	if err := s.splitPane(file, "", t.TempDir(), "1", diffSplitOpts(true)); err != nil {
		t.Fatalf("splitPane = %v", err)
	}
	type pane struct {
		left int
		id   string
	}
	var panes []pane
	for _, line := range strings.Split(tmux("list-panes", "-t", "w", "-F", "#{pane_left}\t#{pane_id}"), "\n") {
		l, id, _ := strings.Cut(line, "\t")
		n, _ := strconv.Atoi(l)
		panes = append(panes, pane{n, id})
	}
	sort.Slice(panes, func(i, j int) bool { return panes[i].left < panes[j].left })
	if len(panes) != 3 || panes[2].id != file {
		t.Fatalf("ペインの並び = %+v, want 3 つで、右端がファイルのペイン %s", panes, file)
	}
	// 木は最初に開いたペインで、ID は版より小さい。
	tree, ver := panes[0].id, panes[1].id
	tn, _ := strconv.Atoi(strings.TrimPrefix(tree, "%"))
	vn, _ := strconv.Atoi(strings.TrimPrefix(ver, "%"))
	if tn >= vn {
		t.Errorf("ペインの並び = %+v, want 木（先に開いた）、版、ファイルの順", panes)
	}
	if got := tmux("display-message", "-p", "-t", "w", "#{pane_id}"); got != file {
		t.Errorf("フォーカス = %s, want ファイルのペイン %s", got, file)
	}
}

// fakeHerdrLayout は、herdr の socket API の偽物で、1 つの行に並ぶペインの左右の並びを持つ。
// plugin.pane.open は対象のペインの右に新しいペインを置き、pane.swap は 2 つのペインを入れ替え、pane.focus はフォーカスを移す。
// delay の間、応答を遅らせる（herdr の操作に掛かる時間の代わり）。
type fakeHerdrLayout struct {
	mu      sync.Mutex
	panes   []string
	focus   string
	seq     int
	methods []string
	delay   time.Duration
}

func (f *fakeHerdrLayout) serve(t *testing.T, ln net.Listener) {
	t.Helper()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go f.handle(conn)
		}
	}()
}

func (f *fakeHerdrLayout) handle(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	line, _ := bufio.NewReader(conn).ReadBytes('\n')
	var req struct {
		ID     string         `json:"id"`
		Method string         `json:"method"`
		Params map[string]any `json:"params"`
	}
	_ = json.Unmarshal(line, &req)
	time.Sleep(f.delay)
	str := func(k string) string { s, _ := req.Params[k].(string); return s }
	result := map[string]any{"type": "ok"}
	f.mu.Lock()
	f.methods = append(f.methods, req.Method)
	switch req.Method {
	case "plugin.pane.open":
		f.seq++
		pane := fmt.Sprintf("wW:n%d", f.seq)
		i := slices.Index(f.panes, str("target_pane_id"))
		f.panes = slices.Insert(f.panes, i+1, pane)
		if focus, _ := req.Params["focus"].(bool); focus {
			f.focus = pane
		}
		result = map[string]any{
			"type":        "plugin_pane_opened",
			"plugin_pane": map[string]any{"pane": map[string]any{"pane_id": pane, "tab_id": "wW:t1"}},
		}
	case "pane.swap":
		i, j := slices.Index(f.panes, str("source_pane_id")), slices.Index(f.panes, str("target_pane_id"))
		if i >= 0 && j >= 0 {
			f.panes[i], f.panes[j] = f.panes[j], f.panes[i]
		}
		// herdr 0.9.0 は、入れ替えた後のフォーカスを左の新しいペインに置く（mux の swapLeft の doc）。
		f.focus = f.panes[min(i, j)]
	case "pane.focus":
		f.focus = str("pane_id")
	}
	f.mu.Unlock()
	b, _ := json.Marshal(map[string]any{"id": req.ID, "result": result})
	_, _ = conn.Write(append(b, '\n'))
}

// herdr の中で、ファイルのペインから pane/open（左、Focus なし）の openPane は、右に開いて入れ替え、フォーカスを移し直してから戻る。
// その後に diff/start の splitPane で版を左に開くと、左から木、版、ファイルの順に並び、フォーカスはファイルのペインに残る。
// 偽の herdr は応答を遅らせるので、openPane が入れ替えの前に戻っていれば、並びの記録で分かる。
//
// req: FR-392
func TestPaneWaitOrderHerdr(t *testing.T) {
	sockDir, err := os.MkdirTemp("", "vih")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	sock := filepath.Join(sockDir, "s")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	const file = "wW:p8"
	f := &fakeHerdrLayout{panes: []string{file}, focus: file, delay: 50 * time.Millisecond}
	f.serve(t, ln)
	t.Setenv("TMUX", "")
	t.Setenv("TMUX_PANE", "")
	t.Setenv("HERDR_ENV", "1")
	t.Setenv("HERDR_PANE_ID", file)
	t.Setenv("HERDR_SOCKET_PATH", sock)
	s := waitTestServer(t)
	if err := s.openPane(file, 100, t.TempDir(), editor.PaneOptions{Direction: ext.PaneLeft}); err != nil {
		t.Fatalf("openPane = %v", err)
	}
	f.mu.Lock()
	afterPane := slices.Clone(f.methods)
	f.mu.Unlock()
	if want := []string{"plugin.pane.open", "pane.swap", "pane.focus"}; !slices.Equal(afterPane, want) {
		t.Fatalf("openPane が戻った時点の herdr へのリクエスト = %v, want %v", afterPane, want)
	}
	if err := s.splitPane(file, "", t.TempDir(), "1", diffSplitOpts(true)); err != nil {
		t.Fatalf("splitPane = %v", err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if want := []string{"wW:n1", "wW:n2", file}; !slices.Equal(f.panes, want) {
		t.Errorf("ペインの並び = %v, want %v（木、版、ファイル）", f.panes, want)
	}
	if f.focus != file {
		t.Errorf("フォーカス = %s, want ファイルのペイン %s", f.focus, file)
	}
}

// herdr app の中の pane/open の openPane は、mod の結果（入れ替えとフォーカスの移し直しの後に書く結果のラベル）が届いてから戻る。
// その後に diff/start の splitPane で版を左に開くと、mod への依頼は木の後に版の順で届き、左から木、版、ファイルの順に並ぶ。
//
// req: FR-392
func TestPaneWaitOrderHerdrApp(t *testing.T) {
	hc := inHerdrApp(t)
	var mu sync.Mutex
	layout := []string{"t7"}
	var replied time.Time
	seq := 0
	hc.ServeMod(t, func(terminal string, req muxtest.Request) muxtest.Reply {
		if req.Op != "split" {
			return muxtest.Reply{Error: "unknown op " + req.Op}
		}
		// mod の pane.split、pane.swap、pane.focus に掛かる時間の代わり。
		time.Sleep(300 * time.Millisecond)
		mu.Lock()
		defer mu.Unlock()
		seq++
		pane := fmt.Sprintf("n%d", seq)
		i := slices.Index(layout, terminal)
		if req.Direction == "left" {
			layout = slices.Insert(layout, i, pane)
		} else {
			layout = slices.Insert(layout, i+1, pane)
		}
		if replied.IsZero() {
			replied = time.Now()
		}
		return muxtest.Reply{Terminal: pane}
	})
	s := waitTestServer(t)
	if err := s.openPane("t7", 100, t.TempDir(), editor.PaneOptions{Direction: ext.PaneLeft}); err != nil {
		t.Fatalf("openPane = %v", err)
	}
	returned := time.Now()
	mu.Lock()
	if replied.IsZero() || returned.Before(replied) {
		t.Errorf("openPane が mod の結果（%v）より前（%v）に戻った", replied, returned)
	}
	mu.Unlock()
	if err := s.splitPane("t7", "", t.TempDir(), "1", diffSplitOpts(true)); err != nil {
		t.Fatalf("splitPane = %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if want := []string{"n1", "n2", "t7"}; !slices.Equal(layout, want) {
		t.Errorf("ペインの並び = %v, want %v（木、版、ファイル）", layout, want)
	}
}
