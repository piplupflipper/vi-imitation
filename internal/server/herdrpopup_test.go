package server

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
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

// fakeWindows は、herdr app の mod の窓（popup。#452）を真似た偽の係である。
// popup の依頼を受けると、窓が開いていれば Busy を返し、開いていなければ窓を開いた印を付け、窓の端末の中身を別の goroutine で動かす。
// 中身が終わったら（コマンドが終わった、部品の client が終わりの知らせを受けた）窓を閉じる。
// 中身は、argv が部品の client（-popup <部品の ID> -connect <ソケット>）ならソケットに繋ぐポップアップの部品の client として、
// そうでなければ argv をそのまま Cwd で動かす（hc run の代わり。env の環境変数で HC_TERMINAL_ID を入れ直すのも、そのまま効く）。
// 窓の端末は窓ごとに t20、t21、… とし、中身が終わったら偽の hc でその端末を終わったことにする（hc run --rm の端末が消えるのに当たる）。
type fakeWindows struct {
	t  *testing.T
	hc *muxtest.HC

	// wg は、窓の中身を動かす goroutine である。テストの終わりに待つ（newFakeWindows）。
	wg sync.WaitGroup

	mu     sync.Mutex
	open   bool
	popups []muxtest.Request
	closed int
	// warm は、hello で popup_show を答えることを表す（#459。前もって起動した部品の client を窓に出す mod）。
	warm bool
	// shown は、popup_show で窓に出している端末の番地である。その端末の client が終わったら窓を閉じる（standbyClients.gone）。
	shown string
	// showErr は、空でなければ、popup_show にこの誤りを返す。
	showErr string
	// showDiag は、popup_show の結果に書く窓の大きさの材料である（#473）。
	showDiag json.RawMessage
	// screens は、部品の client が受けた画面を送る。
	screens chan string
	// comp は、開いている部品の client の接続である。
	comp protocol.ClientConn
	// closeReqs は、popup_close の依頼を受けた数である。
	closeReqs int
	// relayCodes は、中継（runRelay）の中で動かしたコマンドの終了コードを、終わった順に並べたものである（#517）。
	relayCodes []int
	// relayNoConnect は、中継が server に繋がないことを表す（runRelay）。
	relayNoConnect bool
}

// newFakeWindows は、偽の係を作る。hc（muxtest.Install）の後、server を起動する前に呼ぶ。
// テストの終わりに、窓の中身を動かす goroutine が終わるのを待つ。後片付けは登録の逆の順で動くので、server を閉じた（部品の client が終わった）後、
// 偽の hc の一時ディレクトリを消す前に待つことになる。待たないと、終わった窓の端末を偽の hc に書く（Finish）のと、一時ディレクトリを
// 消すのが重なり、「directory not empty」で落ちる（PR #453 の CI の TestHerdrTrace）。
func newFakeWindows(t *testing.T, hc *muxtest.HC) *fakeWindows {
	w := &fakeWindows{t: t, hc: hc, screens: make(chan string, 64)}
	t.Cleanup(w.wg.Wait)
	return w
}

// handle は、偽の係（muxtest.HC.ServeMod）の handle である。
func (w *fakeWindows) handle(_ string, req muxtest.Request) muxtest.Reply {
	switch req.Op {
	case "hello":
		w.mu.Lock()
		defer w.mu.Unlock()
		if w.warm {
			return muxtest.Reply{Ops: []string{"split", "focus", "focused", "popup", mux.HerdrAppShowOp, "popup_close"}}
		}
		return muxtest.Reply{Ops: []string{"split", "focus", "focused", "popup", "popup_close"}}
	case mux.HerdrAppShowOp:
		w.mu.Lock()
		defer w.mu.Unlock()
		w.popups = append(w.popups, req)
		switch {
		case w.showErr != "":
			return muxtest.Reply{Error: w.showErr}
		case w.open:
			return muxtest.Reply{Busy: true, Error: "a vi-imitation popup is already open"}
		}
		w.open = true
		w.shown = req.Terminal
		return muxtest.Reply{Diag: w.showDiag}
	case "popup":
		w.mu.Lock()
		if w.open {
			w.mu.Unlock()
			return muxtest.Reply{Busy: true, Error: "a vi-imitation popup is already open"}
		}
		w.open = true
		w.popups = append(w.popups, req)
		term := "t" + strconv.Itoa(19+len(w.popups))
		w.mu.Unlock()
		w.wg.Add(1)
		go func() {
			defer w.wg.Done()
			w.run(req)
			_ = w.hc.Finish(term) // テストが終わった後なら、一時ディレクトリが無く書けないが、待つ本体ももういない
			w.mu.Lock()
			w.open = false
			w.closed++
			w.mu.Unlock()
		}()
		return muxtest.Reply{Terminal: term}
	case "popup_close":
		// 閉じた数だけを数える（窓の中身は、動かしているコマンドが終われば閉じる）。
		w.mu.Lock()
		w.closeReqs++
		w.mu.Unlock()
		return muxtest.Reply{}
	}
	return muxtest.Reply{Error: "unknown op " + req.Op}
}

// run は、窓の端末の中身を動かし、終わるまで待つ。
func (w *fakeWindows) run(req muxtest.Request) {
	if i := slices.Index(req.Argv, RelayFlag); i >= 0 {
		w.runRelay(req, i)
		return
	}
	if i := slices.Index(req.Argv, ComponentFlagPopup); i >= 0 {
		j := slices.Index(req.Argv, "-connect")
		view, err := strconv.ParseUint(req.Argv[i+1], 10, 64)
		if err != nil || j < 0 {
			w.t.Errorf("部品の client の argv = %q", req.Argv)
			return
		}
		c, err := protocol.Dial(req.Argv[j+1])
		if err != nil {
			w.t.Errorf("Dial: %v", err)
			return
		}
		defer func() { _ = c.Close() }()
		w.mu.Lock()
		w.comp = c
		w.mu.Unlock()
		if err := c.Send(protocol.Hello{Kind: protocol.KindPopup, Width: 50, Height: 10, View: view}); err != nil {
			w.t.Errorf("Send: %v", err)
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
				case w.screens <- m.Screen.Grid.String():
				default:
				}
			case protocol.Exit:
				return
			}
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, req.Argv[0], req.Argv[1:]...) //nolint:gosec // テストの窓の端末で、本体が組み立てたコマンドを動かす
	cmd.Dir = req.Cwd
	cmd.Env = append(os.Environ(), "HC_TERMINAL_ID=t20")
	if out, err := cmd.CombinedOutput(); err != nil {
		w.t.Logf("窓のコマンド: %v\n%s", err, out)
	}
}

// runRelay は、窓の端末の中身が中継（argv[i] が RelayFlag。#517）のときに、中継の代わりに動く（本体の実行ファイルはテストの実行ファイルなので起動しない）。
// -connect のソケットに Hello（protocol.KindRelay）で繋ぎ、-- の後のコマンドを、env の環境変数を付けて作業ディレクトリで動かす。
// server から届いた生の入力（protocol.RelayInput）をコマンドの標準入力に書く。コマンドの終了コードを relayCodes に足す。
// w.relayNoConnect なら、server に繋がずにコマンドだけを動かす（中継が繋げなかったときを真似る）。
func (w *fakeWindows) runRelay(req muxtest.Request, i int) {
	j, k := slices.Index(req.Argv, "-connect"), slices.Index(req.Argv, "--")
	view, err := strconv.ParseUint(req.Argv[i+1], 10, 64)
	if err != nil || j < 0 || k < 0 || i < 1 || req.Argv[0] != "env" {
		w.t.Errorf("中継の argv = %q", req.Argv)
		return
	}
	// env と環境変数（本体の実行ファイルの前まで）を残し、本体の代わりに -- の後のコマンドを動かす。
	argv := append(slices.Clone(req.Argv[:i-1]), req.Argv[k+1:]...)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...) //nolint:gosec // テストの窓の端末で、本体が組み立てたコマンドを動かす
	cmd.Dir = req.Cwd
	stdin, err := cmd.StdinPipe()
	if err != nil {
		w.t.Errorf("StdinPipe: %v", err)
		return
	}
	w.mu.Lock()
	noConnect := w.relayNoConnect
	w.mu.Unlock()
	var c protocol.ClientConn
	if !noConnect {
		c, err = protocol.Dial(req.Argv[j+1])
		if err != nil {
			w.t.Errorf("Dial: %v", err)
			return
		}
		defer func() { _ = c.Close() }()
		if err = c.Send(protocol.Hello{Kind: protocol.KindRelay, Width: 50, Height: 10, View: view}); err != nil {
			w.t.Errorf("Send: %v", err)
			return
		}
	}
	if err = cmd.Start(); err != nil {
		w.t.Errorf("中継のコマンドを起動できない: %v", err)
		return
	}
	if c != nil {
		go func() {
			for {
				m, rerr := c.Recv()
				if rerr != nil {
					return
				}
				if in, ok := m.(protocol.RelayInput); ok {
					_, _ = stdin.Write(in.Data) // コマンドが終わった後は書けない
				}
			}
		}()
	}
	err = cmd.Wait()
	code := 0
	if ee, ok := errors.AsType[*exec.ExitError](err); ok {
		code = ee.ExitCode()
	} else if err != nil {
		w.t.Logf("中継のコマンド: %v", err)
	}
	w.mu.Lock()
	w.relayCodes = append(w.relayCodes, code)
	w.mu.Unlock()
}

// waitClosed は、窓が n 回閉じるまで待つ。
func (w *fakeWindows) waitClosed(t *testing.T, n int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		w.mu.Lock()
		closed := w.closed
		w.mu.Unlock()
		if closed >= n {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("窓が閉じない（%d 回閉じた, want %d）", closed, n)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// waitPopups は、popup の依頼を n 個受けるまで待ち、受けた依頼を返す。
func (w *fakeWindows) waitPopups(t *testing.T, n int) []muxtest.Request {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		w.mu.Lock()
		got := slices.Clone(w.popups)
		w.mu.Unlock()
		if len(got) >= n {
			return got
		}
		if time.Now().After(deadline) {
			t.Fatalf("popup の依頼が %d 個届かない（%d 個）", n, len(got))
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// waitPopupReady は、server が mod への問い（client が繋いだときの hello）を終えるまで待つ。
func waitPopupReady(t *testing.T, srv *Server) {
	t.Helper()
	if srv.appPopup.popups == nil {
		t.Fatal("herdr app の中で、ポップアップの答えを覚えていない")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := srv.appPopup.popups.waitAsked(ctx); err != nil {
		t.Fatalf("mod への問いが終わらない: %v", err)
	}
}

// herdr app の中で、mod がポップアップを知っていれば（hello の答え）、:terminal.popup は、元の client の端末 t7 に popup の依頼を書く。
// 依頼のコマンドは、0 でないときにキーを待つスクリプトで包み、中で起動した vi-imitation が t7 のタブの server に繋ぐように
// HC_TERMINAL_ID を t7 にし、作業ディレクトリは client のものにする。窓はコマンドが終わると閉じる（偽の係が真似る）。
// 窓が開いている間の次の :terminal.popup は、mod が Busy を返し、開き直しても開けなければ誤りを出す。
//
// req: FR-325, FR-327
func TestTerminalPopupHerdrApp(t *testing.T) {
	hc := inHerdrApp(t)
	t.Setenv("SHELL", "/bin/sh")
	w := newFakeWindows(t, hc)
	hc.ServeMod(t, w.handle)
	c, ch, srv, dir := startHerdrAppServerAt(t)
	waitPopupReady(t, srv)

	sendKeys(t, c, ":terminal.popup echo $HC_TERMINAL_ID > out.txt<CR>")
	req := w.waitPopups(t, 1)[0]
	w.waitClosed(t, 1)
	if req.Cwd != dir || req.Height != popupHeight || req.Width != 90 {
		t.Errorf("依頼 = %+v, want 作業ディレクトリ %s、幅 90、高さ %d", req, dir, popupHeight)
	}
	if !slices.Contains(req.Argv, "HC_TERMINAL_ID=t7") || !strings.Contains(strings.Join(req.Argv, " "), "dd bs=1 count=1") {
		t.Errorf("argv = %q, want HC_TERMINAL_ID=t7 と、0 でないときにキーを待つスクリプト", req.Argv)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "out.txt")); err != nil || strings.TrimSpace(string(b)) != "t7" {
		t.Errorf("窓のコマンドの出力 = %q, %v; want t7", b, err)
	}
	if got := servedOps(hc, "popup"); len(got) != 1 || got[0].Terminal != "t7" {
		t.Errorf("popup の依頼 = %+v, want 端末 t7 に 1 つ", got)
	}
	waitNoLabels(t, hc, "t7")
	// 本体は窓の端末の終わりを 300 ms ごとに確かめる（mux.HerdrApp.WaitTerminal）。終わりに気づいて元の client のキーを使うようになるまで待つ。
	time.Sleep(time.Second)

	// 窓が開いている間（窓のコマンドが終わるまで）は、元の client のキーを編集に使わず、窓を押すよう案内する（PR #453 の再レビューの必須 2）。
	// 窓のコマンドが終わったら、元の client のキーを使う。
	sendKeys(t, c, ":terminal.popup sleep 2<CR>")
	w.waitPopups(t, 2)
	// 本体が mod の結果を読んで窓が開いたと分かり（ラベルを片付けて PopupOptions.Opened を閉じ）、editor がキーを捨て始めるまで待つ。
	// 画面の列には 1 つ目の窓のときの案内が残っているので、案内の画面では待たない。
	waitNoLabels(t, hc, "t7")
	time.Sleep(300 * time.Millisecond)
	sendKeys(t, c, "dd")
	w.waitClosed(t, 2)
	time.Sleep(time.Second)
	// 窓が開いている間の dd は捨て、閉じた後の x だけが効く。
	sendKeys(t, c, "x:w<CR>")
	waitScreenText(t, ch, "書き込みました")
	if b, err := os.ReadFile(filepath.Join(dir, "a.txt")); err != nil || string(b) != "ne\ntwo\n" {
		t.Errorf("a.txt = %q, %v, want 窓が開いている間の dd を捨てた ne\\ntwo\\n", b, err)
	}

	// 窓が開いている間は、mod が Busy を返す（同じ client のキーは使わないので、server の runPopup を直に呼ぶ）。
	// 前の窓が popupBusyTimeout（1.5 秒）より後に閉じても、herdr app では herdrAppPopupBusyTimeout まで開き直すので、閉じた後に開く
	// （PR #453 のレビューの推奨 2）。runPopup は窓のコマンドが終わってから戻る。
	sendKeys(t, c, ":terminal.popup sleep 2<CR>")
	w.waitPopups(t, 3)
	if err := srv.runPopup("t7", []string{"/bin/sh", "-c", "true"}, dir, editor.PopupOptions{}); err != nil {
		t.Errorf("前の窓が閉じた後の runPopup = %v", err)
	}
	if got := w.waitPopups(t, 4); len(got) != 4 {
		t.Errorf("窓の数 = %d, want 4", len(got))
	}
	w.waitClosed(t, 4)
	time.Sleep(time.Second)

	// 開き直しても開けなければ、mux.ErrPopupBusy を返す。
	old := herdrAppPopupBusyTimeout.Load()
	herdrAppPopupBusyTimeout.Store(int64(500 * time.Millisecond))
	t.Cleanup(func() { herdrAppPopupBusyTimeout.Store(old) })
	sendKeys(t, c, ":terminal.popup sleep 3<CR>")
	w.waitPopups(t, 5)
	if err := srv.runPopup("t7", []string{"/bin/sh", "-c", "true"}, dir, editor.PopupOptions{}); !errors.Is(err, mux.ErrPopupBusy) {
		t.Errorf("窓が開いている間の runPopup = %v, want mux.ErrPopupBusy", err)
	}
	if got := w.waitPopups(t, 5); len(got) != 5 {
		t.Errorf("窓が開いている間に開いた: %+v", got)
	}
	w.waitClosed(t, 5)
}

// herdr app の中で、:terminal.popup の窓の中から、下の client（端末 t7）のタブの a.txt を -remote で開こうとした編集の client は、
// 繋がれずに理由の無い終わりの知らせで終わり、server は t7 の端末に popup_close の依頼を書いて窓を閉じさせる（FR-342）。
//
// req: FR-342
func TestRemoteClosesPopupHerdrApp(t *testing.T) {
	hc := inHerdrApp(t)
	t.Setenv("SHELL", "/bin/sh")
	w := newFakeWindows(t, hc)
	hc.ServeMod(t, w.handle)
	c, ch, srv, dir := startHerdrAppServerAt(t)
	waitPopupReady(t, srv)

	sendKeys(t, c, ":terminal.popup sleep 2<CR>")
	w.waitPopups(t, 1)
	waitNoLabels(t, hc, "t7")
	sock, _ := srv.sock.Load().(string)
	rc, err := protocol.Dial(sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rc.Close() })
	hello := protocol.Hello{Kind: protocol.KindEdit, Width: 80, Height: 10, Pane: "t7", WorkDir: dir, Files: []string{filepath.Join(dir, "a.txt")}, Remote: true}
	if err = rc.Send(hello); err != nil {
		t.Fatal(err)
	}
	m, err := rc.Recv()
	if x, ok := m.(protocol.Exit); err != nil || !ok || x.Reason != "" {
		t.Fatalf("-remote の client の最初のメッセージ = %#v, %v; want 理由の無い Exit", m, err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		got := servedOps(hc, "popup_close")
		if len(got) == 1 && got[0].Terminal == "t7" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("popup_close の依頼 = %+v, want 端末 t7 に 1 つ", got)
		}
		time.Sleep(20 * time.Millisecond)
	}
	waitScreenText(t, ch, "-remote で a.txt を開きました")
	w.waitClosed(t, 1)

	// 窓のコマンドが終わったら（runPopup が戻ったら）開いた層を忘れ、後の closeRunPopup は、開いていない窓に popup_close を送らない
	// （PR #505 のレビューの推奨 2）。
	deadline = time.Now().Add(10 * time.Second)
	for {
		if _, ok := srv.runPopups.Load("t7"); !ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("窓が閉じた後も、開いた層を覚えている")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err = srv.closeRunPopup("t7"); err != nil {
		t.Fatal(err)
	}
	if got := servedOps(hc, "popup_close"); len(got) != 1 {
		t.Errorf("窓が閉じた後の popup_close の依頼 = %+v, want 1 つのまま", got)
	}
}

// herdr app の中で、mod がポップアップを知っていれば、中央のポップアップの部品（:h のヘルプ）は、mod の窓の中の部品の client に描く。
// 部品の client で <Esc> を打つと部品を閉じ、部品の client は終わりの知らせを受けて終わり、窓が閉じる。
//
// req: FR-325
func TestComponentPopupHerdrApp(t *testing.T) {
	hc := inHerdrApp(t)
	w := newFakeWindows(t, hc)
	hc.ServeMod(t, w.handle)
	c, _, srv, _ := startHerdrAppServerAt(t)
	waitPopupReady(t, srv)

	sendKeys(t, c, ":h K<CR>")
	req := w.waitPopups(t, 1)[0]
	if req.Argv[0] != "env" || !slices.Contains(req.Argv, ComponentFlagPopup) || req.Width != popupWidth || req.Height != popupHeight {
		t.Errorf("依頼 = %+v, want 部品の client を起動する依頼", req)
	}
	waitScreenText(t, w.screens, "K")
	w.mu.Lock()
	comp := w.comp
	w.mu.Unlock()
	sendKeys(t, comp, "<Esc>")
	w.waitClosed(t, 1)
	// 本体が mod の結果を読んで、依頼のラベルを片付ける（OpenPopup が戻る）まで待つ。
	waitNoLabels(t, hc, "t7")
	if got := servedOps(hc, "popup"); len(got) != 1 || got[0].Terminal != "t7" {
		t.Errorf("popup の依頼 = %+v, want 端末 t7 に 1 つ", got)
	}

	// 窓が閉じた後の 2 回目と 3 回目も mod に頼む。herdr app ではキーボードが元のペインに残ることがあるので
	// （2026-11-27 のオーナーの記録）、閉じるキーは元の client から打つ。
	for n := 2; n <= 3; n++ {
		sendKeys(t, c, ":h K<CR>")
		w.waitPopups(t, n)
		waitScreenText(t, w.screens, "K")
		sendKeys(t, c, "<Esc>")
		w.waitClosed(t, n)
		waitNoLabels(t, hc, "t7")
	}
	if got := servedOps(hc, "popup"); len(got) != 3 {
		t.Errorf("popup の依頼 = %d 個, want 3 個（窓を閉じた後も mod に頼む）", len(got))
	}
}

// 調べるための記録は、目印のファイル herdr-app-mod.debug があるときだけ、herdr-app-server.log に 1 行の JSON で追記する。
// herdr app の中で client が繋ぐと、そのペインを記録し、ポップアップを開くと、問いの答えと開いた結果を記録する。
// 開いた結果には、mod への依頼の各段の長さを書く（#465）。
//
// req: FR-335
func TestHerdrTrace(t *testing.T) {
	old := herdrTraceDir.Load()
	dir := t.TempDir()
	herdrTraceDir.Store(&dir)
	t.Cleanup(func() { herdrTraceDir.Store(old) })
	log := filepath.Join(dir, "herdr-app-server.log")
	herdrTraceWrite("x", "a", 1)
	if _, err := os.Stat(log); err == nil {
		t.Fatal("目印が無いのに書いた")
	}
	if err := os.WriteFile(filepath.Join(dir, "herdr-app-mod.debug"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	hc := inHerdrApp(t)
	w := newFakeWindows(t, hc)
	hc.ServeMod(t, w.handle)
	c, _, srv, _ := startHerdrAppServerAt(t)
	waitPopupReady(t, srv)
	sendKeys(t, c, ":h K<CR>")
	w.waitPopups(t, 1)
	waitNoLabels(t, hc, "t7")
	var b []byte
	deadline := time.Now().Add(10 * time.Second)
	for {
		var err error
		if b, err = os.ReadFile(log); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), `"event":"opened"`) || time.Now().After(deadline) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	var events []string
	for line := range strings.SplitSeq(strings.TrimSpace(string(b)), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("1 行の JSON でない: %q", line)
		}
		events = append(events, m["event"].(string))
		if m["event"] == "client" && m["pane"] != "t7" {
			t.Errorf("client の記録 = %v, want pane t7", m)
		}
		// 開いた結果には、mod への依頼の各段の長さを書く（#465）。偽の hc は hc events を持つので、結果を知らせで読む。
		if m["event"] == "opened" {
			replied, _ := m["replied_ms"].(float64)
			written, _ := m["written_ms"].(float64)
			if m["op"] != "popup" || m["events"] != true || written <= 0 || replied < written {
				t.Errorf("opened の記録 = %v, want popup の依頼の、書くまでと結果を読むまでの長さ", m)
			}
			// /proc/loadavg を読める環境なら、頼み始めたときと戻った後の負荷を添える（#585）。読めなければ項目を省く。
			if readLoad() != nil {
				for _, k := range []string{"load_start", "load_end"} {
					l, _ := m[k].(map[string]any)
					if _, ok := l["avg1"].(float64); !ok || l["running"] == nil || l["total"] == nil {
						t.Errorf("opened の記録の %s = %v, want 負荷の値", k, m[k])
					}
				}
			} else if m["load_start"] != nil || m["load_end"] != nil {
				t.Errorf("opened の記録 = %v, want 負荷を読めない環境では負荷の項目を省く", m)
			}
		}
	}
	for _, want := range []string{"client", "probe", "ready", "open", "opened"} {
		if !slices.Contains(events, want) {
			t.Errorf("記録 = %v, want %s を含む", events, want)
		}
	}

	// server の Close が戻った後は書かない（Close の後に繋いだ部品の client や、取り消された問いの記録で、テストの一時ディレクトリを
	// 消せなくなっていた。PR #453 の CI）。
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Close(ctx); err != nil {
		t.Fatalf("Close: %v", err)
	}
	before, _ := os.ReadFile(log)
	srv.trace("after-close")
	if after, _ := os.ReadFile(log); len(after) != len(before) {
		t.Errorf("Close の後に記録を書いた: %s", after[len(before):])
	}
}

// 見比べでペインを割った後（元の client t7 と、割ったペインの client t9 の 2 つ）も、どちらの client の中央のポップアップも、
// 窓を閉じた後に開き直すたびに mod に頼む（2026-11-27 のオーナーの確かめで、MrReview の見比べ中の 2 回目から頼まれなかった）。
//
// req: FR-325
func TestComponentPopupHerdrAppAfterDiffSplit(t *testing.T) {
	hc := inHerdrApp(t)
	w := newFakeWindows(t, hc)
	clients := &modClients{}
	t.Cleanup(clients.close)
	var mu sync.Mutex
	var split protocol.ClientConn
	hc.ServeMod(t, func(term string, req muxtest.Request) muxtest.Reply {
		if req.Op == "split" {
			clients.connect(t, req.Argv, "t9")
			mu.Lock()
			split = clients.conns[len(clients.conns)-1]
			mu.Unlock()
			return muxtest.Reply{Terminal: "t9"}
		}
		return w.handle(term, req)
	})
	c, ch, srv, _ := startHerdrAppServerAt(t)
	waitPopupReady(t, srv)
	sendKeys(t, c, ":diffsplit b.txt<CR>")
	waitScreenText(t, ch, "b.txt を別のペインで開いて見比べます")
	waitDiffing(t, c, ch, "b.txt と既に見比べています")
	waitNoLabels(t, hc, "t7")
	mu.Lock()
	sc := split
	mu.Unlock()

	n := 0
	for _, who := range []struct {
		conn protocol.ClientConn
		term string
	}{{c, "t7"}, {c, "t7"}, {sc, "t9"}, {sc, "t9"}, {c, "t7"}} {
		n++
		sendKeys(t, who.conn, ":h K<CR>")
		got := w.waitPopups(t, n)
		waitScreenText(t, w.screens, "K")
		sendKeys(t, who.conn, "<Esc>")
		w.waitClosed(t, n)
		waitNoLabels(t, hc, who.term)
		if s := servedOps(hc, "popup"); len(s) != n || s[n-1].Terminal != who.term {
			t.Fatalf("%d 回目の popup の依頼 = %+v（窓 %+v）, want 端末 %s に頼む", n, s, got[n-1], who.term)
		}
	}
}

// herdr app に mod が入っていないか、ポップアップを知らない古い mod（hello に unknown op）なら、中央のポップアップの部品は
// mod に頼まずに client の画面の中に描き、誤りを出さない。
//
// req: FR-326
func TestComponentPopupHerdrAppFallback(t *testing.T) {
	for _, name := range []string{"oldmod", "nomod"} {
		t.Run(name, func(t *testing.T) {
			hc := inHerdrApp(t)
			if name == "oldmod" {
				hc.ServeMod(t, func(_ string, req muxtest.Request) muxtest.Reply {
					return muxtest.Reply{Error: "unknown op " + req.Op}
				})
			}
			c, ch, srv, _ := startHerdrAppServerAt(t)
			if name == "oldmod" {
				waitPopupReady(t, srv)
			}
			sendKeys(t, c, ":h K<CR>")
			waitScreenText(t, ch, "[ヘルプ]")
			time.Sleep(300 * time.Millisecond)
			if got := servedOps(hc, "popup"); len(got) != 0 {
				t.Errorf("popup の依頼を書いた: %+v", got)
			}
			for k := range hc.Labels(t, "t7") {
				if strings.HasPrefix(k, mux.HerdrAppRequestPrefix) && name == "oldmod" {
					t.Errorf("依頼のラベル %s が残った", k)
				}
			}
		})
	}
}

// 覚えた答えは、問いの途中と、「開けない」と分かってから herdrPopupRetry の間は false で、その間は問い直さない。
// 問いが true を返したら true になる。開いた後に mod が無いか古いと分かったら（fail）、false に戻る。
// mod が入っていない（結果が届かない）問いは false として覚える。
//
// req: FR-326
func TestHerdrPopupsReady(t *testing.T) {
	var mu sync.Mutex
	answer, asked := false, 0
	probe := func(context.Context, string) ([]string, error) {
		mu.Lock()
		defer mu.Unlock()
		asked++
		if answer {
			return []string{"popup"}, nil
		}
		return []string{"split"}, nil
	}
	p := newHerdrPopups(nil, context.Background, probe)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if p.Ready("t7") {
		t.Error("問う前に true")
	}
	if err := p.waitAsked(ctx); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if p.Ready("t7") {
			t.Error("「開けない」の後に true")
		}
	}
	_ = p.waitAsked(ctx)
	mu.Lock()
	if asked != 1 {
		t.Errorf("問い = %d 回, want 1（herdrPopupRetry の間は問い直さない）", asked)
	}
	answer = true
	mu.Unlock()

	// herdrPopupRetry が経ったことにする。
	p.mu.Lock()
	p.failed = time.Now().Add(-herdrPopupRetry)
	p.mu.Unlock()
	p.Ready("t7")
	_ = p.waitAsked(ctx)
	if !p.Ready("t7") {
		t.Error("問いが true を返した後に false")
	}
	p.fail(errors.New("other"))
	if !p.Ready("t7") {
		t.Error("mod と関係の無い誤りで false になった")
	}
	p.fail(mux.ErrHerdrAppModOutdated)
	if p.Ready("t7") {
		t.Error("古い mod と分かった後に true")
	}

	// mod が入っていない（結果が届かない）。
	inHerdrApp(t)
	short, scancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer scancel()
	q := newHerdrPopups(nil, func() context.Context { return short }, (&Server{}).herdrPopupProbe)
	q.prime("t7")
	if err := q.waitAsked(ctx); err != nil {
		t.Fatal(err)
	}
	if q.Ready("t7") {
		t.Error("mod が入っていないのに true")
	}
}
