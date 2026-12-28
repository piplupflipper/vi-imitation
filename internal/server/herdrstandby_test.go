package server

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/editor"
	"github.com/piplupflipper/vi-imitation/internal/mux"
	"github.com/piplupflipper/vi-imitation/internal/mux/muxtest"
	"github.com/piplupflipper/vi-imitation/internal/protocol"
)

// standbyClients は、偽の hc の run（server が前もって起動する部品の client の端末。#459）の中身を真似る。
// run を見つけたら、argv の -popup の待ちの番号と -connect のソケットで、ポップアップの部品の client として server に繋ぐ。
// 受けた画面は偽の窓（fakeWindows）の screens に送る。client が終わったら（終わりの知らせ、接続が切れた）、その端末を終わったことにし
// （hc run --rm の端末が消えるのに当たる）、窓に出していた端末なら窓を閉じる。
type standbyClients struct {
	t  *testing.T
	hc *muxtest.HC
	w  *fakeWindows

	stop chan struct{}
	wg   sync.WaitGroup

	mu sync.Mutex
	// seen は、中身を動かし始めた run の数である。
	seen int
	// conns は、端末の番地ごとの、繋いだ client の接続である。
	conns map[string]protocol.ClientConn
	// exited は、client が終わった端末の番地である。
	exited []string
	// silent なら、run の中身を動かさない（繋がない client）。
	silent bool
}

// startStandbyClients は、偽の hc の run の中身を真似る goroutine を始める。server を起動する前に呼ぶ。
// テストの終わり（server を閉じた後）に、繋いだ接続を閉じ、goroutine が終わるのを待つ。
func startStandbyClients(t *testing.T, hc *muxtest.HC, w *fakeWindows) *standbyClients {
	t.Helper()
	s := &standbyClients{t: t, hc: hc, w: w, stop: make(chan struct{}), conns: map[string]protocol.ClientConn{}}
	t.Cleanup(func() {
		close(s.stop)
		s.mu.Lock()
		for _, c := range s.conns {
			_ = c.Close()
		}
		s.mu.Unlock()
		s.wg.Wait()
	})
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		tick := time.NewTicker(10 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-s.stop:
				return
			case <-tick.C:
			}
			runs, err := hc.Runs()
			if err != nil {
				continue
			}
			s.mu.Lock()
			fresh := runs[s.seen:]
			s.seen = len(runs)
			silent := s.silent
			s.mu.Unlock()
			if silent {
				continue
			}
			for _, r := range fresh {
				s.wg.Add(1)
				go func() {
					defer s.wg.Done()
					s.run(r)
				}()
			}
		}
	}()
	return s
}

// run は、run の 1 つの中身を動かし、client が終わるまで待つ。
func (s *standbyClients) run(r muxtest.Run) {
	i, j := slices.Index(r.Argv, ComponentFlagPopup), slices.Index(r.Argv, "-connect")
	if i < 0 || j < 0 || i+1 >= len(r.Argv) || j+1 >= len(r.Argv) {
		s.t.Errorf("待たせる部品の client の argv = %q", r.Argv)
		return
	}
	token, err := strconv.ParseUint(r.Argv[i+1], 10, 64)
	if err != nil {
		s.t.Errorf("待ちの番号 %q: %v", r.Argv[i+1], err)
		return
	}
	c, err := protocol.Dial(r.Argv[j+1])
	if err != nil {
		s.gone(r.Address)
		return
	}
	s.mu.Lock()
	s.conns[r.Address] = c
	s.mu.Unlock()
	defer s.gone(r.Address)
	defer func() { _ = c.Close() }()
	if err := c.Send(protocol.Hello{Kind: protocol.KindPopup, Width: 80, Height: 24, View: token}); err != nil {
		return
	}
	for {
		m, err := c.Recv()
		if err != nil {
			return
		}
		switch m := m.(type) {
		case protocol.Draw:
			select {
			case s.w.screens <- m.Screen.Grid.String():
			default:
			}
		case protocol.Exit:
			return
		}
	}
}

// gone は、端末 term の client が終わったことにする。窓に出していた端末なら窓を閉じる。
func (s *standbyClients) gone(term string) {
	_ = s.hc.Finish(term)
	s.mu.Lock()
	s.exited = append(s.exited, term)
	s.mu.Unlock()
	s.w.mu.Lock()
	if s.w.shown == term {
		s.w.shown = ""
		s.w.open = false
		s.w.closed++
	}
	s.w.mu.Unlock()
}

// conn は、端末 term の client の接続を返す。
func (s *standbyClients) conn(term string) protocol.ClientConn {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.conns[term]
}

// waitExited は、端末 term の client が終わるまで待つ。
func (s *standbyClients) waitExited(t *testing.T, term string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		s.mu.Lock()
		done := slices.Contains(s.exited, term)
		s.mu.Unlock()
		if done {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("端末 %s の client が終わらない", term)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// waitStandby は、server が端末 term の client を待たせる（繋いだ）まで待つ。
func waitStandby(t *testing.T, srv *Server, term string) {
	t.Helper()
	if srv.appPopup.standby == nil {
		t.Fatal("herdr app の中で、待たせる client を持たない")
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		h := srv.appPopup.standby
		h.mu.Lock()
		ok := h.cur != nil && h.cur.conn != nil && h.cur.term == term
		var cur string
		if h.cur != nil {
			cur = h.cur.term
		}
		h.mu.Unlock()
		if ok {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("端末 %s の client を待たせない（今は %q）", term, cur)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// standbyNone は、server が待たせる client を持たない（起動中も無い）かを返す。
func standbyNone(srv *Server) bool {
	h := srv.appPopup.standby
	if h == nil {
		return true
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.cur == nil
}

// waitFirstKilled は、最初に待たせた client の端末（偽の hc の最初の run の端末 t100）が hc kill されるまで待つ。
func waitFirstKilled(t *testing.T, hc *muxtest.HC) {
	t.Helper()
	const term = "t100"
	deadline := time.Now().Add(10 * time.Second)
	for !slices.Contains(hc.Killed(t), term) {
		if time.Now().After(deadline) {
			t.Fatalf("端末 %s を hc kill しない（%q）", term, hc.Killed(t))
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// drain は、ch に溜まった画面を捨てる。
func drain(ch <-chan string) {
	for {
		select {
		case <-ch:
		default:
			return
		}
	}
}

// runCount は、偽の hc が受けた run の呼び出しの数を返す（失敗した呼び出しを含む）。
func runCount(t *testing.T, hc *muxtest.HC) int {
	t.Helper()
	n := 0
	for _, c := range hc.Calls(t) {
		if len(c) > 0 && c[0] == "run" {
			n++
		}
	}
	return n
}

// waitRequested は、偽の hc に、mod への操作 op の依頼のラベルが書かれるまで待つ（その操作が始まった印。#483）。
func waitRequested(t *testing.T, hc *muxtest.HC, op string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		for _, c := range hc.Calls(t) {
			if len(c) < 3 || c[0] != "label" {
				continue
			}
			for _, a := range c[2:] {
				k, v, _ := strings.Cut(a, "=")
				var req muxtest.Request
				if strings.HasPrefix(k, mux.HerdrAppRequestPrefix) && json.Unmarshal([]byte(v), &req) == nil && req.Op == op {
					return
				}
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("mod に %s を頼まない（%q）", op, hc.Calls(t))
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// traceEvents は、ディレクトリ dir の調べるための記録（herdr-app-server.log）から、event の行を書かれた順に返す。記録が無ければ空を返す。
func traceEvents(t *testing.T, dir, event string) []map[string]any {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "herdr-app-server.log"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var ev []map[string]any
	for line := range strings.SplitSeq(strings.TrimSpace(string(b)), "\n") {
		var m map[string]any
		if json.Unmarshal([]byte(line), &m) == nil && m["event"] == event {
			ev = append(ev, m)
		}
	}
	return ev
}

// herdr app の中で、mod が popup_show を知っていれば、server は中央のポップアップの部品の client を、herdr.* のラベルの無い端末で
// 前もって起動して待たせる。中央のポップアップ（:h のヘルプ）を開くと、待たせた client に部品を描き、mod に popup_show でその端末を
// 窓に出させる（popup の依頼は書かない）。使ったら次の 1 つを起動し、次に開くときはそれを使う。
//
// req: FR-332
func TestWarmPopupHerdrApp(t *testing.T) {
	hc := inHerdrApp(t)
	w := newFakeWindows(t, hc)
	w.warm = true
	hc.ServeMod(t, w.handle)
	startStandbyClients(t, hc, w)
	c, _, srv, _ := startHerdrAppServerAt(t)
	waitPopupReady(t, srv)
	waitStandby(t, srv, "t100")

	runs, err := hc.Runs()
	if err != nil || len(runs) != 1 {
		t.Fatalf("hc run = %+v, %v; want 1 回", runs, err)
	}
	if !slices.Contains(runs[0].Options, "--rm") || !slices.Contains(runs[0].Options, mux.HerdrAppStandbyLabel+"="+strconv.Itoa(os.Getpid())) {
		t.Errorf("hc run のオプション = %q, want --rm とラベル %s", runs[0].Options, mux.HerdrAppStandbyLabel)
	}
	for _, o := range runs[0].Options {
		if strings.HasPrefix(o, "herdr.") {
			t.Errorf("hc run に %s を付けた（タブに取り込まれる）", o)
		}
	}
	if want := strconv.FormatUint(standbyViewBase+1, 10); !slices.Contains(runs[0].Argv, want) {
		t.Errorf("hc run の argv = %q, want 待ちの番号 %s", runs[0].Argv, want)
	}

	// 部品の client が繋がなかった古い開き始めの時刻は、次に開くときに消す（PR #462 のレビューの推奨 1）。
	srv.appPopup.started.Store(uint64(999), time.Now().Add(-time.Hour))
	for n, term := range []string{"t100", "t101"} {
		drain(w.screens)
		sendKeys(t, c, ":h K<CR>")
		req := w.waitPopups(t, n+1)[n]
		if req.Op != mux.HerdrAppShowOp || req.Terminal != term || req.Width != popupWidth || req.Height != popupHeight {
			t.Errorf("%d 回目の依頼 = %+v, want 端末 %s の popup_show", n+1, req, term)
		}
		waitScreenText(t, w.screens, "K")
		// 使ったら、次の 1 つを起動して待たせる。
		waitStandby(t, srv, "t10"+strconv.Itoa(n+1))
		sendKeys(t, c, "<Esc>")
		w.waitClosed(t, n+1)
		waitNoLabels(t, hc, "t7")
	}
	if got := servedOps(hc, "popup"); len(got) != 0 {
		t.Errorf("popup の依頼を書いた: %+v", got)
	}
	if _, ok := srv.appPopup.started.Load(uint64(999)); ok {
		t.Error("古い開き始めの時刻が残った")
	}
}

// 待たせた部品の client は、窓に出る前の大きさ（偽の client では 80 × 24）で繋いでいる。窓に出た後に端末の大きさが変わったら（herdr app が
// 窓の大きさに端末を合わせる）、部品をその大きさで描き直す。調べるための記録には、繋いだときの桁と行（warm_attached）と、
// 変わった後の桁と行（component_size）を書き、mod が結果に書いた窓の大きさの材料（diag）を opened の行に写す（#473）。
//
// req: FR-332
func TestWarmPopupHerdrAppResize(t *testing.T) {
	old := herdrTraceDir.Load()
	dir := t.TempDir()
	herdrTraceDir.Store(&dir)
	t.Cleanup(func() { herdrTraceDir.Store(old) })
	if err := os.WriteFile(filepath.Join(dir, "herdr-app-mod.debug"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	hc := inHerdrApp(t)
	w := newFakeWindows(t, hc)
	w.warm = true
	w.showDiag = json.RawMessage(`{"px":{"w":960,"h":600},"size":{"why":"no-cell"},"win":null,"src":{"c":238,"r":68},"win0":{"c":116,"r":30},"learn":"learned"}`)
	hc.ServeMod(t, w.handle)
	sc := startStandbyClients(t, hc, w)
	c, _, srv, _ := startHerdrAppServerAt(t)
	waitPopupReady(t, srv)
	waitStandby(t, srv, "t100")

	drain(w.screens)
	sendKeys(t, c, ":h K<CR>")
	w.waitPopups(t, 1)
	waitScreenText(t, w.screens, "K")
	conn := sc.conn("t100")
	if conn == nil {
		t.Fatal("待たせた client の接続が無い")
	}
	// 960 × 600 の窓（116 × 30）に出た後と、見積もりで開いた全画面の窓（1772 × 1040 の窓の 214 × 53 ほど。#473）の大きさへ追従する。
	// 窓は開いた後に大きさを変えないが、部品の client が大きい窓の大きさへも追従することを、続けて変えて確かめる。
	rows := func(s string) int { return len(strings.Split(strings.TrimRight(s, "\n"), "\n")) }
	for _, size := range []struct{ cols, rows int }{{116, 30}, {214, 53}} {
		if err := conn.Send(protocol.Event{Resize: true, Width: size.cols, Height: size.rows}); err != nil {
			t.Fatal(err)
		}
		deadline := time.After(10 * time.Second)
		for last, done := "", false; !done; {
			select {
			case s := <-w.screens:
				last = s
				done = rows(s) == size.rows && strings.Contains(s, "K")
			case <-deadline:
				t.Fatalf("窓の大きさの変化の後に %d 行で描き直さない。最後の画面（%d 行）:\n%s", size.rows, rows(last), last)
			}
		}
	}
	log := filepath.Join(dir, "herdr-app-server.log")
	var attached, opened map[string]any
	var sized []map[string]any
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end) && (attached == nil || len(sized) < 2 || opened == nil); time.Sleep(20 * time.Millisecond) {
		b, err := os.ReadFile(log)
		if err != nil {
			continue
		}
		sized = nil
		for line := range strings.SplitSeq(strings.TrimSpace(string(b)), "\n") {
			var m map[string]any
			if json.Unmarshal([]byte(line), &m) != nil {
				continue
			}
			switch m["event"] {
			case "warm_attached":
				attached = m
			case "component_size":
				sized = append(sized, m)
			case "opened":
				opened = m
			}
		}
	}
	if attached == nil || attached["cols"] != float64(80) || attached["rows"] != float64(24) {
		t.Errorf("warm_attached の記録 = %v, want cols 80、rows 24", attached)
	}
	if len(sized) != 2 || sized[0]["cols"] != float64(116) || sized[0]["rows"] != float64(30) || sized[0]["terminal"] != "t100" ||
		sized[1]["cols"] != float64(214) || sized[1]["rows"] != float64(53) {
		t.Errorf("component_size の記録 = %v, want 端末 t100 の 116 × 30 と 214 × 53", sized)
	}
	// opened の行の terminal（窓に出した端末）で component_size の行と突き合わせられる（PR #474 の再レビューの推奨 2）。
	if opened["terminal"] != "t100" {
		t.Errorf("opened の記録 = %v, want terminal t100", opened)
	}
	// mod が結果に書いた窓の大きさの材料は、opened の行にそのまま入る（mod の記録はすぐ前半が消えるため。#473）。
	diag, _ := opened["diag"].(map[string]any)
	if win0, _ := diag["win0"].(map[string]any); win0["c"] != float64(116) || diag["src"] == nil {
		t.Errorf("opened の記録 = %v, want mod の結果の diag", opened)
	}
}

// server の Close は、mod への問いと、端末多重化ソフトの層の操作（ポップアップを開く、ペインを割る）の途中のものが終わるのを待ち、
// Close が戻った後は hc を呼ばない（PR #462 のレビューの必須 1。テストの偽の hc のディレクトリの片付けと重なって揺れていた）。
// mod の無い herdr app で、問いと :diffsplit のペインの分割が mod の結果を待っている間に閉じる。
//
// 順は時間ではなく出来事で決める（#483。200 ms 待って閉じる形は、負荷の下で分割が始まる前に閉じて揺れた）。
// 閉じるのは、偽の hc に分割の依頼が書かれた（層の操作が始まった）後にする。
// 分割が終わったことは、splitPane が層の操作の終わり（muxLeave）の前に書く調べるための記録の split の行で見る。
// Close は層の操作を待ってから記録を閉じるので、待たずに戻れば split の行は書かれない。
// splitPane の戻り値は、goroutine が muxLeave の後に送るので、Close が戻った時点ではまだ届いていないことがある。期限を付けて受ける。
//
// req: FR-333
func TestHerdrAppCloseWaitsMux(t *testing.T) {
	old := herdrTraceDir.Load()
	dir := t.TempDir()
	herdrTraceDir.Store(&dir)
	t.Cleanup(func() { herdrTraceDir.Store(old) })
	if err := os.WriteFile(filepath.Join(dir, "herdr-app-mod.debug"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	hc := inHerdrApp(t)
	srv := newServer(t)
	sock := privateDir(t) + "/s/" + SocketName
	ln, err := Listen(sock)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = srv.Serve(ctx, ln, nil)
	}()
	c, err := protocol.Dial(sock)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	if err := c.Send(protocol.Hello{Kind: protocol.KindEdit, Width: 80, Height: 10, Pane: "t7"}); err != nil {
		t.Fatal(err)
	}
	// 問い（hello）の依頼が書かれるまで待つ。
	waitRequested(t, hc, "hello")
	// 層の操作の途中で閉じる（:diffsplit が mod の結果を待つ）。分割の依頼が書かれるまで待ってから閉じる。
	split := make(chan error, 1)
	go func() { split <- srv.splitPane("t7", "", "", "x", diffSplitOpts(false)) }()
	waitRequested(t, hc, "split")
	if ev := traceEvents(t, dir, "split"); len(ev) != 0 {
		t.Fatalf("閉じる前に分割が終わった: %v", ev)
	}
	cancel()
	<-done
	cctx, ccancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer ccancel()
	if err := srv.Close(cctx); err != nil {
		t.Fatalf("Close: %v", err)
	}
	// Close が戻った時点で、分割は終わっている（記録の split の行がある）。
	if ev := traceEvents(t, dir, "split"); len(ev) != 1 || ev[0]["err"] == nil {
		t.Errorf("Close が層の操作の終わりを待たずに戻った（記録の split の行 = %v）", ev)
	} else if readLoad() != nil && (ev[0]["load_start"] == nil || ev[0]["load_end"] == nil) {
		// 分割の結果の行にも、頼み始めたときと戻った後の負荷を添える（#585）。
		t.Errorf("記録の split の行 = %v, want load_start と load_end", ev[0])
	}
	select {
	case err := <-split:
		// mod が無いので、ペインは割れない（打ち切りか mod が無い誤り）。
		if err == nil {
			t.Error("mod が無いのに splitPane = nil")
		}
	case <-time.After(10 * time.Second):
		t.Error("splitPane が戻らない")
	}
	before := len(hc.Calls(t))
	time.Sleep(300 * time.Millisecond)
	if after := len(hc.Calls(t)); after != before {
		t.Errorf("Close の後に hc を %d 回呼んだ: %q", after-before, hc.Calls(t)[before:])
	}
	if err := srv.splitPane("t7", "", "", "x", diffSplitOpts(false)); err == nil {
		t.Error("Close の後の splitPane = nil, want 誤り")
	}
}

// 待たせた client が無い、使えないときは、#452 の手順（mod に popup を頼み、mod が hc run する）で開く。
//   - runfails: hc run が失敗する。standbyRetry の間は起動し直さない
//   - gone: 待たせた client が繋いですぐ終わった。その端末を hc kill し、standbyRetry の間は起動し直さない
//   - showfails: mod が popup_show に誤りを返した。client を部品から外して終わらせ、端末を hc kill し、次の 1 つを起動する
//   - silent: 起動した client が繋がない
//
// req: FR-332
func TestWarmPopupHerdrAppFallback(t *testing.T) {
	for _, name := range []string{"runfails", "gone", "showfails", "silent"} {
		t.Run(name, func(t *testing.T) {
			hc := inHerdrApp(t)
			w := newFakeWindows(t, hc)
			w.warm = true
			hc.ServeMod(t, w.handle)
			sc := startStandbyClients(t, hc, w)
			switch name {
			case "runfails":
				hc.FailRun(t, true)
			case "showfails":
				w.showErr = "hc label: no terminal"
			case "silent":
				sc.mu.Lock()
				sc.silent = true
				sc.mu.Unlock()
			}
			c, _, srv, _ := startHerdrAppServerAt(t)
			waitPopupReady(t, srv)
			switch name {
			case "runfails":
				deadline := time.Now().Add(10 * time.Second)
				for runCount(t, hc) == 0 || !standbyNone(srv) {
					if time.Now().After(deadline) {
						t.Fatal("hc run を呼ばない")
					}
					time.Sleep(10 * time.Millisecond)
				}
			case "gone":
				waitStandby(t, srv, "t100")
				_ = sc.conn("t100").Close()
				waitFirstKilled(t, hc)
			case "showfails":
				waitStandby(t, srv, "t100")
			case "silent":
				deadline := time.Now().Add(10 * time.Second)
				for runCount(t, hc) == 0 {
					if time.Now().After(deadline) {
						t.Fatal("hc run を呼ばない")
					}
					time.Sleep(10 * time.Millisecond)
				}
			}
			sendKeys(t, c, ":h K<CR>")
			if name == "showfails" {
				if req := w.waitPopups(t, 1)[0]; req.Op != mux.HerdrAppShowOp {
					t.Errorf("1 つ目の依頼 = %+v, want popup_show", req)
				}
				w.mu.Lock()
				w.showErr = ""
				w.mu.Unlock()
			}
			want := 1
			if name == "showfails" {
				want = 2
			}
			reqs := w.waitPopups(t, want)
			if last := reqs[want-1]; last.Op != "popup" || !slices.Contains(last.Argv, ComponentFlagPopup) {
				t.Errorf("依頼 = %+v, want #452 の手順の popup", reqs)
			}
			waitScreenText(t, w.screens, "K")
			sendKeys(t, c, "<Esc>")
			w.waitClosed(t, 1)
			switch name {
			case "runfails", "gone":
				// standbyRetry の間は起動し直さない。
				time.Sleep(200 * time.Millisecond)
				if n := runCount(t, hc); n != 1 {
					t.Errorf("hc run = %d 回, want 1 回（standbyRetry の間は起動し直さない）", n)
				}
			case "showfails":
				waitFirstKilled(t, hc)
				waitStandby(t, srv, "t101")
			}
		})
	}
}

// mod が popup_show に popup closed while opening（窓を出してから印を付け終えるまでに、利用者が帯の × で閉じた）を返したら、
// #452 の手順で開き直さない（#468）。部品は client の終わりで閉じ、次の中央のポップアップは次に待たせた client で開く。
//
// req: FR-332
func TestWarmPopupHerdrAppClosedWhileOpening(t *testing.T) {
	hc := inHerdrApp(t)
	w := newFakeWindows(t, hc)
	w.warm = true
	w.showErr = "popup closed while opening"
	hc.ServeMod(t, w.handle)
	startStandbyClients(t, hc, w)
	c, screens, srv, _ := startHerdrAppServerAt(t)
	waitPopupReady(t, srv)
	waitStandby(t, srv, "t100")
	sendKeys(t, c, ":h K<CR>")
	if req := w.waitPopups(t, 1)[0]; req.Op != mux.HerdrAppShowOp {
		t.Fatalf("1 つ目の依頼 = %+v, want popup_show", req)
	}
	waitFirstKilled(t, hc)
	waitStandby(t, srv, "t101")
	// 部品は閉じ、編集の client の画面の中にも描かない（PR #485 のレビューの推奨 1。client を部品から外すと、部品が残って
	// PopupAwaitTimeout の後に画面の中に描かれる）。
	var last string
	deadline := time.After(time.Second)
	for done := false; !done; {
		select {
		case s := <-screens:
			last = s
		case <-deadline:
			done = true
		}
	}
	if strings.Contains(last, "[ヘルプ]") {
		t.Errorf("閉じた窓の部品が、編集の client の画面の中に残った:\n%s", last)
	}
	w.mu.Lock()
	w.showErr = ""
	w.mu.Unlock()
	sendKeys(t, c, ":h K<CR>")
	reqs := w.waitPopups(t, 2)
	if reqs[1].Op != mux.HerdrAppShowOp || reqs[1].Terminal != "t101" {
		t.Errorf("依頼 = %+v, want 2 つ目は次に待たせた client（t101）の popup_show（閉じた窓を #452 の手順で開き直さない）", reqs)
	}
	sendKeys(t, c, "<Esc>")
	if n := len(w.waitPopups(t, 2)); n != 2 {
		t.Errorf("popup の依頼 = %d 個, want 2 個", n)
	}
}

// 待たせた client と端末は、server が終わるとき（最後の編集の client が終わった）に、client に終わりの知らせを送り、端末を hc kill で片付ける。
// 片付けた後は起動し直さない。待ちの番号でない番号や、手放した番号で繋いだ部品の client は断る。
//
// req: FR-333
func TestWarmPopupHerdrAppCleanup(t *testing.T) {
	hc := inHerdrApp(t)
	w := newFakeWindows(t, hc)
	w.warm = true
	hc.ServeMod(t, w.handle)
	sc := startStandbyClients(t, hc, w)
	c, _, srv, _ := startHerdrAppServerAt(t)
	waitPopupReady(t, srv)
	waitStandby(t, srv, "t100")

	// 起動していない待ちの番号で繋いだ client は、待たせずに断る。
	sock, _ := srv.sock.Load().(string)
	other, err := protocol.Dial(sock)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Close() }()
	if err := other.Send(protocol.Hello{Kind: protocol.KindPopup, Width: 80, Height: 24, View: standbyViewBase + 99}); err != nil {
		t.Fatal(err)
	}
	if m, err := other.Recv(); err == nil {
		if _, ok := m.(protocol.Exit); !ok {
			t.Errorf("知らない待ちの番号の client に %#v を送った, want 終わりの知らせ", m)
		}
	}
	waitStandby(t, srv, "t100")

	_ = c.Close()
	sc.waitExited(t, "t100")
	waitFirstKilled(t, hc)
	time.Sleep(200 * time.Millisecond)
	if n := runCount(t, hc); n != 1 {
		t.Errorf("hc run = %d 回, want 1 回（server の終わりの後に起動し直さない）", n)
	}
	if !standbyNone(srv) {
		t.Error("server の終わりの後も待たせている")
	}
}

// server の環境が herdr app の外になったら、ポップアップを開こうとしたときに、待たせた client と端末を片付ける。
//
// req: FR-333
func TestWarmPopupHerdrAppLeft(t *testing.T) {
	hc := inHerdrApp(t)
	w := newFakeWindows(t, hc)
	w.warm = true
	hc.ServeMod(t, w.handle)
	sc := startStandbyClients(t, hc, w)
	_, _, srv, _ := startHerdrAppServerAt(t)
	waitPopupReady(t, srv)
	waitStandby(t, srv, "t100")

	t.Setenv("HC_TERMINAL_ID", "")
	if err := srv.openPopup("t7", 1, "", editor.PopupOptions{}); err == nil {
		t.Error("herdr app の外で openPopup = nil, want 誤り")
	}
	sc.waitExited(t, "t100")
	waitFirstKilled(t, hc)
	if !standbyNone(srv) {
		t.Error("herdr app の外になった後も待たせている")
	}
}

// tmux と CLI の herdr の中では、herdr app の環境変数が残っていても、待たせる client を作らず、hc run を呼ばない。
// herdr app の中でも、mod が popup_show を知らなければ（#452 の mod）、待たせる client を起動しない。
//
// req: FR-332
func TestWarmPopupOnlyHerdrApp(t *testing.T) {
	for _, name := range []string{"tmux", "herdr"} {
		t.Run(name, func(t *testing.T) {
			hc := inHerdrApp(t)
			if name == "tmux" {
				t.Setenv("TMUX", "/tmp/tmux-test/default,1,0")
				t.Setenv("TMUX_PANE", "%1")
			} else {
				t.Setenv("HERDR_ENV", "1")
				t.Setenv("HERDR_PANE_ID", "p1")
				t.Setenv("HERDR_SOCKET_PATH", "/tmp/herdr-test.sock")
			}
			srv := newServer(t)
			if srv.appPopup.standby != nil || srv.appPopup.popups != nil {
				t.Errorf("%s の中で herdr app の待たせる client を作った", name)
			}
			if n := runCount(t, hc); n != 0 {
				t.Errorf("hc run = %d 回, want 0", n)
			}
		})
	}
	t.Run("oldmod", func(t *testing.T) {
		hc := inHerdrApp(t)
		w := newFakeWindows(t, hc)
		hc.ServeMod(t, w.handle)
		_, _, srv, _ := startHerdrAppServerAt(t)
		waitPopupReady(t, srv)
		time.Sleep(200 * time.Millisecond)
		if n := runCount(t, hc); n != 0 || !standbyNone(srv) {
			t.Errorf("popup_show を知らない mod で hc run = %d 回", n)
		}
	})
}

// herdrStandby の take は、繋いでいない client と、待つ間に終わった client を返さない。put は、手放した client をまた待たせる。
// close の後は起動しない。
//
// req: FR-332, FR-333
func TestHerdrStandbyTake(t *testing.T) {
	var mu sync.Mutex
	var launched, killed []string
	h := &herdrStandby{
		launch: func(_ context.Context, token uint64) (string, error) {
			mu.Lock()
			defer mu.Unlock()
			term := "t" + strconv.FormatUint(token-standbyViewBase, 10)
			launched = append(launched, term)
			return term, nil
		},
		kill: func(_ context.Context, term string) error {
			mu.Lock()
			defer mu.Unlock()
			killed = append(killed, term)
			return nil
		},
		ctx:  context.Background,
		log:  slog.New(slog.DiscardHandler),
		quit: make(chan struct{}),
	}
	h.setEnabled(true)
	if sb := h.take(); sb != nil {
		t.Error("繋ぐ前に take が返した")
	}
	// 繋いだことにする（偽の接続）。
	cliConn, srvConn := protocol.Pipe()
	defer func() { _ = cliConn.Close() }()
	term := &clientTerm{events: make(chan editor.TermEvent), log: slog.New(slog.DiscardHandler)}
	term.attach(1, srvConn, protocol.Hello{Kind: protocol.KindPopup, Width: 80, Height: 24, View: standbyViewBase + 1})
	if !h.offer(standbyViewBase+1, term) {
		t.Fatal("待ちの番号の client を待たせない")
	}
	if h.offer(5, term) {
		t.Error("部品の ID の client を待たせた")
	}
	// 待つ間の大きさの変化を覚える。
	if err := cliConn.Send(protocol.Event{Resize: true, Width: 100, Height: 30}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		// 端末の番地は launch が戻ってから入る。
		h.mu.Lock()
		ready := h.cur != nil && h.cur.term != ""
		h.mu.Unlock()
		if ready {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("端末の番地が入らない")
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	sb := h.take()
	if sb == nil || sb.term != "t1" {
		t.Fatalf("take = %+v, want 端末 t1", sb)
	}
	if w, hh := sb.conn.Size(); w != 100 || hh != 30 {
		t.Errorf("大きさ = %dx%d, want 100x30", w, hh)
	}
	h.put(sb)
	if got := h.take(); got != sb {
		t.Errorf("put の後の take = %+v, want 同じ client", got)
	}
	h.close()
	h.discard(sb)
	h.used()
	h.wait()
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(launched, []string{"t1"}) || !slices.Contains(killed, "t1") {
		t.Errorf("起動 = %q, 終わらせた = %q; want t1 だけを起動して終わらせる", launched, killed)
	}
}
