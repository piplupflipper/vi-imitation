package server

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/editor"
	"github.com/piplupflipper/vi-imitation/internal/mux/muxtest"
	"github.com/piplupflipper/vi-imitation/internal/protocol"
)

// splitPaneClient は、偽の係が split の依頼で開いた端末の中で起動した編集の client の代わりである。
type splitPaneClient struct {
	term    string
	conn    protocol.ClientConn
	screens <-chan string
	// gone は、接続が閉じたら（client が終わったら）閉じる。
	gone chan struct{}
}

// splitPanes は、herdr app の mod の split を真似た偽の係である（#651）。
// split の依頼を受けると、新しい端末（t20、t21、…）を振り、本体の包んだスクリプト（mux の herdrAppScript）と同じく、
// その端末に印のラベルを付けてから、端末の中の編集の client として依頼の -connect のソケットに繋ぐ。
// client の接続が閉じたら（client が終わったら）、包んだスクリプトと同じく、その端末を偽の hc の kill で終わらせる。
// mod の pane.split、pane.focus、大きさの合わせの長さは、splitWork だけ待って真似る。
type splitPanes struct {
	t  *testing.T
	hc *muxtest.HC
	// splitWork は、mod が依頼を引き受けてから結果を書くまでの、herdr app の命令の長さである。
	splitWork time.Duration

	mu      sync.Mutex
	clients []*splitPaneClient
	wg      sync.WaitGroup
}

// handle は、偽の係（muxtest.HC.ServeMod）の handle である。split のほかの依頼には、古い mod と同じく知らない op と答える。
func (p *splitPanes) handle(_ string, req muxtest.Request) muxtest.Reply {
	if req.Op != "split" {
		return muxtest.Reply{Error: "unknown op " + req.Op}
	}
	p.mu.Lock()
	term := fmt.Sprintf("t%d", 20+len(p.clients))
	p.mu.Unlock()
	env, args := splitArgv(p.t, req.Argv)
	// 包んだスクリプトの最初の hc label。
	p.runHC("label", term, "vi-imitation.split="+req.ID)
	i := slices.Index(args, "-connect")
	if i < 0 || i+1 >= len(args) {
		return muxtest.Reply{Error: fmt.Sprintf("argv %q has no -connect", args)}
	}
	conn, err := protocol.Dial(args[i+1])
	if err != nil {
		return muxtest.Reply{Error: err.Error()}
	}
	hello := protocol.Hello{Kind: protocol.KindEdit, Width: 120, Height: 10, Pane: term, Env: []string{editor.EnvSplit + "=" + env[editor.EnvSplit]}}
	if err := conn.Send(hello); err != nil {
		return muxtest.Reply{Error: err.Error()}
	}
	out := make(chan string, 64)
	c := &splitPaneClient{term: term, conn: conn, screens: out, gone: make(chan struct{})}
	p.mu.Lock()
	p.clients = append(p.clients, c)
	p.mu.Unlock()
	p.wg.Go(func() {
		defer close(c.gone)
		defer close(out)
		for {
			m, err := conn.Recv()
			if err != nil {
				break
			}
			if d, ok := m.(protocol.Draw); ok {
				select {
				case out <- d.Screen.Grid.String():
				default:
				}
			}
		}
		// 包んだスクリプトの最後の hc kill。
		p.runHC("kill", term)
	})
	time.Sleep(p.splitWork)
	return muxtest.Reply{Terminal: term}
}

// runHC は、偽の hc を args で 1 回動かす（包んだスクリプトの hc の呼び出しに当たる）。
func (p *splitPanes) runHC(args ...string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(ctx, filepath.Join(p.hc.BinDir, "hc"), args...).CombinedOutput(); err != nil { //nolint:gosec // テストの偽の hc
		p.t.Errorf("hc %q: %v\n%s", args, err, out)
	}
}

// client は、n 番目（0 から数える）に開いた端末の client を、開くまで待って返す。
func (p *splitPanes) client(t *testing.T, n int) *splitPaneClient {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		p.mu.Lock()
		if n < len(p.clients) {
			c := p.clients[n]
			p.mu.Unlock()
			return c
		}
		p.mu.Unlock()
		if time.Now().After(deadline) {
			t.Fatalf("%d 番目の split の依頼が mod に届かない（届いた依頼 %d 件）", n+1, len(servedOps(p.hc, "split")))
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// waitNoRequest は、端末 terminal の依頼、結果、印のラベルが無くなるまで待つ（waitNoLabels と違い、包んだスクリプトが付ける
// vi-imitation.split のラベルは見ない）。
func waitNoRequest(t *testing.T, hc *muxtest.HC, terminal string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		left := false
		for k := range hc.Labels(t, terminal) {
			if strings.HasPrefix(k, "vi-imitation.") && k != "vi-imitation.split" {
				left = true
			}
		}
		if !left {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("端末 %s のラベルが残った: %v", terminal, hc.Labels(t, terminal))
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// close は、開いた client の接続を閉じ、読む goroutine の終わりを待つ。
func (p *splitPanes) close() {
	p.mu.Lock()
	for _, c := range p.clients {
		_ = c.conn.Close()
	}
	p.mu.Unlock()
	p.wg.Wait()
}

// herdr app の中で、:tab.split で開いたペインの client から続けて :tab.split を打っても、毎回 mod に split の依頼が届き、
// 新しいペインの client がタブを引き取る（#651）。偽の hc の 1 回の呼び出しには、実物に近い 80〜100 ms を持たせる。
// オーナーの手順（1 ファイルだけ開いて :tab.split down、:tab.split、:tab.split down）と同じく、2 回目と 3 回目は、
// 前の分割で開いたペインの client（包んだスクリプトの中で動き、終わると自分の端末を hc kill する）から打つ。
// 元の client は、空のタブを持って残る（#650）ので、どの端末も hc kill されない。
// #650 の前は、元の client が新しい client の繋いだ時点で終わり、包んだスクリプトが元の端末を、mod がまだその端末の split の依頼を
// 処理している間（結果を書く前）に hc kill していた。
//
// req: FR-410
func TestTabSplitChainHerdrApp(t *testing.T) {
	hc := inHerdrApp(t)
	hc.Delay(t, 80*time.Millisecond, 100*time.Millisecond)
	panes := &splitPanes{t: t, hc: hc, splitWork: 300 * time.Millisecond}
	hc.ServeMod(t, panes.handle)
	c, ch, _, _ := startHerdrAppServerAt(t)
	t.Cleanup(panes.close)

	conn, screens, term := c, ch, "t7"
	for i, cmd := range []string{":tab.split down<CR>", ":tab.split<CR>", ":tab.split down<CR>"} {
		sendKeys(t, conn, cmd)
		next := panes.client(t, i)
		waitScreenText(t, next.screens, "a.txt を切り出しました")
		served := servedOps(hc, "split")
		if len(served) != i+1 || served[i].Terminal != term {
			t.Fatalf("%d 回目の split の依頼 = %+v, want 端末 %s からの依頼", i+1, served, term)
		}
		waitNoRequest(t, hc, term)
		// 元の client は、空のタブ（[No Name]）を持って残る。
		sendKeys(t, conn, "<C-l>")
		waitScreenText(t, screens, "[No Name]")
		conn, screens, term = next.conn, next.screens, next.term
	}
	if killed := hc.Killed(t); len(killed) != 0 {
		t.Errorf("hc kill した端末 = %v, want なし（元の client は終わらない）", killed)
	}
}

// herdr app の中で、編集の client の接続が閉じたら、調べるための記録に client_end の行を書く（#651）。
// :q で終わった（server が終わらせた）なら by が server、client の側から接続を閉じた（端末を閉じられた）なら by が client である。
// server を起こした最初の client（端末 t7。Serve の最初の client の経路）と、後から繋いだ client（attachLoop の経路）の両方で確かめる。
// 最初の client を終えるときは、server が続くように、先に別の client（t9）を繋いでおく。
//
// req: FR-335
func TestHerdrTraceClientEnd(t *testing.T) {
	for _, tt := range []struct {
		name string
		act  func(t *testing.T, first protocol.ClientConn, join func(pane, file string) protocol.ClientConn)
		want map[string]string
	}{
		{"後から繋いだ client", func(t *testing.T, _ protocol.ClientConn, join func(pane, file string) protocol.ClientConn) {
			sendKeys(t, join("t9", "b.txt"), ":q<CR>")
			_ = join("t10", "c.txt").Close()
		}, map[string]string{"t9": "server", "t10": "client"}},
		{"最初の client の :q", func(t *testing.T, first protocol.ClientConn, join func(pane, file string) protocol.ClientConn) {
			join("t9", "b.txt")
			sendKeys(t, first, ":q<CR>")
		}, map[string]string{"t7": "server"}},
		{"最初の client の切断", func(_ *testing.T, first protocol.ClientConn, join func(pane, file string) protocol.ClientConn) {
			join("t9", "b.txt")
			_ = first.Close()
		}, map[string]string{"t7": "client"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			testClientEndTrace(t, tt.act, tt.want)
		})
	}
}

// testClientEndTrace は、herdr app の中で server を起動し（最初の client は端末 t7）、act で client を繋いで終わらせた後に、
// 記録の client_end の行のペインと by の組が want になるのを待つ。
func testClientEndTrace(t *testing.T, act func(t *testing.T, first protocol.ClientConn, join func(pane, file string) protocol.ClientConn), want map[string]string) {
	t.Helper()
	old := herdrTraceDir.Load()
	dir := t.TempDir()
	herdrTraceDir.Store(&dir)
	t.Cleanup(func() { herdrTraceDir.Store(old) })
	if err := os.WriteFile(filepath.Join(dir, "herdr-app-mod.debug"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	hc := inHerdrApp(t)
	hc.ServeMod(t, func(_ string, req muxtest.Request) muxtest.Reply { return muxtest.Reply{Error: "unknown op " + req.Op} })
	first, _, srv, wd := startHerdrAppServerAt(t)
	sock, _ := srv.sock.Load().(string)
	join := func(pane, file string) protocol.ClientConn {
		c, err := protocol.Dial(sock)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
		if err := c.Send(protocol.Hello{Kind: protocol.KindEdit, Width: 80, Height: 10, Pane: pane, WorkDir: wd, Files: []string{filepath.Join(wd, file)}}); err != nil {
			t.Fatal(err)
		}
		waitScreenText(t, screens(c), file)
		return c
	}
	act(t, first, join)

	log := filepath.Join(dir, "herdr-app-server.log")
	deadline := time.Now().Add(10 * time.Second)
	for {
		got := map[string]string{}
		b, _ := os.ReadFile(log)
		for line := range strings.SplitSeq(strings.TrimSpace(string(b)), "\n") {
			var m map[string]any
			if json.Unmarshal([]byte(line), &m) == nil && m["event"] == "client_end" {
				pane, _ := m["pane"].(string)
				by, _ := m["by"].(string)
				got[pane] = by
			}
		}
		if maps.Equal(got, want) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("client_end の記録 = %v, want %v\n%s", got, want, b)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
