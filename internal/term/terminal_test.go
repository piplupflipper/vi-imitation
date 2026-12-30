package term

import (
	"errors"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/term/ptytest"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// nextEvent は、Input から次のイベントを待って返す。
func nextEvent(t *testing.T, tm *Terminal) Event {
	t.Helper()
	select {
	case ev, ok := <-tm.Input():
		if !ok {
			t.Fatal("Input が閉じた")
		}
		return ev
	case <-time.After(5 * time.Second):
		t.Fatal("イベントが届かない")
	}
	return Event{}
}

func wantKeys(t *testing.T, tm *Terminal, want string) {
	t.Helper()
	var keys []editcmd.Key
	for range len(editcmd.MustParseKeys(want)) {
		ev := nextEvent(t, tm)
		if ev.Resize {
			t.Fatalf("キーの代わりにリサイズ %+v が届いた", ev)
		}
		keys = append(keys, ev.Key)
	}
	if got := editcmd.KeysString(keys); got != want {
		t.Errorf("キー = %q, want %q", got, want)
	}
}

// TestOpenCookedEnter は、CookedEnter を付けて開くと、raw モードにする前に届いていた <CR>（端末が LF に変えたもの）を <CR> と読み、
// raw モードにした後の <C-j> は変えないことを確かめる。付けなければ、LF は <C-j> のままである。
//
// req: FR-531
func TestOpenCookedEnter(t *testing.T) {
	for cooked, want := range map[bool]string{true: "j<CR><CR>k", false: "j<C-j><C-j>k"} {
		master, tty := ptytest.Open(t, 80, 24)
		ptytest.StartCapture(master)
		if _, err := master.WriteString("j\r\rk"); err != nil {
			t.Fatal(err)
		}
		// 端末の行の規律が、master に書いたものを tty の入力に入れ終えるまで待つ。
		deadline := time.Now().Add(5 * time.Second)
		for n := 0; n < len("j\r\r"); time.Sleep(time.Millisecond) {
			rc, err := tty.SyscallConn()
			if err != nil || time.Now().After(deadline) {
				t.Fatalf("届いた入力 = %d バイト, %v", n, err)
			}
			_ = rc.Control(func(fd uintptr) { n, _ = unix.IoctlGetInt(int(fd), unix.TIOCINQ) })
		}
		tm, err := Open(tty, tty, Options{CookedEnter: cooked})
		if err != nil {
			t.Fatal(err)
		}
		wantKeys(t, tm, want)
		if _, err := master.WriteString("\n\r"); err != nil {
			t.Fatal(err)
		}
		wantKeys(t, tm, "<C-j><CR>")
		if err := errors.Join(tm.Restore(), tm.Close()); err != nil {
			t.Error(err)
		}
	}
}

// TestTerminalPTY は、偽の端末の上で、raw モードへの切り替えと復元、キーの解読、ESC の時間切れ、
// 貼り付け、リサイズ、Close で Input が閉じることを確かめる。
func TestTerminalPTY(t *testing.T) {
	master, tty := ptytest.Open(t, 80, 24)
	before := ptytest.Termios(t, tty)
	out := ptytest.StartCapture(master)

	// 続きを待つ時間は、負荷の高い CI でも「ESC [ と B を別々に書く」が時間内に収まるように長めにする。
	tm, err := Open(tty, tty, Options{EscTimeout: 300 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	raw := ptytest.Termios(t, tty)
	if raw.Lflag&(unix.ICANON|unix.ECHO|unix.ISIG) != 0 {
		t.Errorf("raw モードになっていない: lflag=%#x", raw.Lflag)
	}
	out.WaitForString(t, seqEnter)
	if w, h := tm.Size(); w != 80 || h != 24 {
		t.Errorf("Size() = %d, %d, want 80, 24", w, h)
	}

	write := func(s string) {
		t.Helper()
		if _, err := master.WriteString(s); err != nil {
			t.Fatal(err)
		}
	}
	write("aあ\x1b[1;5A\x1b[15~\x1b[2~\x03")
	wantKeys(t, tm, "aあ<C-Up><F5><Insert><C-c>")

	// ESC の単独は、時間切れの後に <Esc> になる。
	write("\x1b")
	wantKeys(t, tm, "<Esc>")
	// ESC と続きが別々に届いても、時間内なら 1 つの列として読む。
	write("\x1b[")
	time.Sleep(2 * time.Millisecond)
	write("B")
	wantKeys(t, tm, "<Down>")

	write("\x1b[200~x\x1by\r\n\x1b[201~")
	if ev := nextEvent(t, tm); ev.Paste != "xy\n" {
		t.Errorf("貼り付けのイベント = %+v, want Paste %q", ev, "xy\n")
	}

	ptytest.SetSize(t, master, 100, 30)
	// テストのプロセスは pty の前面のプロセスグループではないので、SIGWINCH を自分へ送る。
	if err := syscall.Kill(os.Getpid(), syscall.SIGWINCH); err != nil {
		t.Fatal(err)
	}
	if ev := nextEvent(t, tm); !ev.Resize || ev.Width != 100 || ev.Height != 30 {
		t.Errorf("リサイズのイベント = %+v, want 100x30", ev)
	}

	r := &ui.Renderer{Width: 100, Height: 30}
	s := r.Render(&ui.Frame{Text: lines{"hello", "日本語"}, Mode: ui.ModeInsert})
	if err := tm.Draw(s); err != nil {
		t.Fatal(err)
	}
	out.WaitForString(t, "\x1b[?25h")
	v := newVT(100, 30)
	v.write(t, out.String())
	v.check(t, s)
	if !v.modes[1049] || !v.modes[2004] || v.modes[7] {
		t.Errorf("代替画面、bracketed paste、折り返しの止めのモードが違う: %v", v.modes)
	}

	if err := tm.Restore(); err != nil {
		t.Fatal(err)
	}
	if err := tm.Draw(s); err != nil {
		t.Errorf("Restore の後の Draw: %v", err)
	}
	if err := tm.Restore(); err != nil {
		t.Errorf("2 回目の Restore: %v", err)
	}
	after := ptytest.Termios(t, tty)
	if after != before {
		t.Errorf("端末の設定が戻っていない:\n before %+v\n after  %+v", before, after)
	}
	out.WaitForString(t, seqLeave)
	if o := out.String(); !strings.HasSuffix(o, seqLeave) {
		t.Errorf("出力の最後が seqLeave でない: %q", o[max(0, len(o)-64):])
	}
	o := out.String()
	v.write(t, o[strings.LastIndex(o, seqLeave):])
	if v.modes[1049] || v.modes[2004] || !v.modes[7] || !v.cursorVisible || v.shape != 0 {
		t.Errorf("Restore の後のモードが戻っていない: %v, カーソルの表示 %v, 形 %d", v.modes, v.cursorVisible, v.shape)
	}

	if err := tm.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case _, ok := <-tm.Input():
		for ok {
			_, ok = <-tm.Input()
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Close の後も Input が閉じない")
	}
	select {
	case <-tm.readerDone:
	case <-time.After(5 * time.Second):
		t.Error("Close の後も読み取りの goroutine が残る")
	}
}

// TestSetClipboard は、SetClipboard がテキストを base64 にした OSC 52 の制御シーケンス（BEL で終わる）を書き、
// Restore の後は何も書かないことを確かめる（FR-56）。
//
// req: FR-56
func TestSetClipboard(t *testing.T) {
	if got, want := string(osc52("")), "\x1b]52;c;\a"; got != want {
		t.Errorf("osc52(\"\") = %q, want %q", got, want)
	}
	master, tty := ptytest.Open(t, 80, 24)
	out := ptytest.StartCapture(master)
	tm, err := Open(tty, tty, Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tm.Close() })
	out.WaitForString(t, seqEnter)

	// "日本語\n" の base64 は 5pel5pys6KqeCg== である。
	if err := tm.SetClipboard("日本語\n"); err != nil {
		t.Fatal(err)
	}
	const want = "\x1b]52;c;5pel5pys6KqeCg==\a"
	out.WaitForString(t, want)

	if err := tm.Restore(); err != nil {
		t.Fatal(err)
	}
	out.WaitForString(t, seqLeave)
	if err := tm.SetClipboard("after"); err != nil {
		t.Errorf("Restore の後の SetClipboard: %v", err)
	}
	// Restore の後に書いていないことは、出力の最後が seqLeave のままであることで確かめる。
	time.Sleep(50 * time.Millisecond)
	if o := out.String(); !strings.HasSuffix(o, seqLeave) || strings.Count(o, "\x1b]52;") != 1 {
		t.Errorf("Restore の後に書いた: %q", o[max(0, len(o)-64):])
	}
}

// TestRestoreOnPanic は、RestoreOnPanic を defer した関数が panic すると、端末を戻してから同じ値で panic を続けることを確かめる。
// 実際の goroutine で panic するとテストのプロセスが終わるので、同じ goroutine の関数で確かめる。
func TestRestoreOnPanic(t *testing.T) {
	master, tty := ptytest.Open(t, 80, 24)
	ptytest.StartCapture(master)
	before := ptytest.Termios(t, tty)
	tm, err := Open(tty, tty, Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tm.Close() })
	func() {
		defer tm.RestoreOnPanic() // panic していなければ何もしない
	}()
	if ptytest.Termios(t, tty) == before {
		t.Fatal("panic していないのに端末が戻った")
	}
	var got any
	func() {
		defer func() { got = recover() }()
		func() {
			defer tm.RestoreOnPanic()
			panic("boom")
		}()
	}()
	if got != "boom" {
		t.Errorf("recover() = %v, want boom", got)
	}
	if ptytest.Termios(t, tty) != before {
		t.Error("panic の後に端末が戻っていない")
	}
}

// SetRawInput(true) の間は、読んだバイト列を解読せずに Event.Raw で送り（<Esc>、<C-c>、矢印、貼り付けの括弧付きの入力もそのまま）、
// マウスの報告は除く。切り替えた時点で解読を保留していた ESC は生の入力の先頭として送る。大きさの変化は Resize で送る。
// SetRawInput(false) で解読に戻る（#517）。
//
// req: FR-356
func TestTerminalRawInput(t *testing.T) {
	master, tty := ptytest.Open(t, 80, 24)
	_ = ptytest.StartCapture(master)
	tm, err := Open(tty, tty, Options{EscTimeout: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = tm.Restore()
		_ = tm.Close()
	})
	write := func(s string) {
		t.Helper()
		if _, err := master.WriteString(s); err != nil {
			t.Fatal(err)
		}
	}
	write("a")
	wantKeys(t, tm, "a")
	// 解読を保留した ESC（時間切れを長くしてある）は、生の入力に切り替えたら先頭に送る。
	write("\x1b")
	time.Sleep(100 * time.Millisecond)
	tm.SetRawInput(true)
	// マウスの報告（SGR の形）は除く。塊の境目で切れた報告も除く（PR #518 のレビューの必須）。
	want := "\x1b" + "j\x1b\x03\x1b[A\x1b[200~p\r\nq\x1b[201~k"
	time.Sleep(50 * time.Millisecond)
	write("j\x1b\x03\x1b[<0;3;4M\x1b[A\x1b[200~p\r\nq\x1b[201~\x1b[<0;1")
	time.Sleep(50 * time.Millisecond)
	write("2;5mk")
	var got strings.Builder
	for got.Len() < len(want) {
		ev := nextEvent(t, tm)
		if ev.Raw == "" {
			t.Fatalf("生の入力の代わりに %+v が届いた", ev)
		}
		got.WriteString(ev.Raw)
	}
	if got.String() != want {
		t.Errorf("生の入力 = %q, want %q", got.String(), want)
	}
	// <Esc> の単独と ESC [ で終わる塊は、続きを待たずにすぐ送る（EscTimeout は 1 時間にしてある。PR #518 の再レビューの推奨 1）。
	for _, s := range []string{"\x1b", "\x1b["} {
		write(s)
		if ev := nextEvent(t, tm); ev.Raw != s {
			t.Errorf("生の入力 = %+v, want 待たずに %q", ev, s)
		}
	}
	ptytest.SetSize(t, master, 100, 30)
	if err := syscall.Kill(os.Getpid(), syscall.SIGWINCH); err != nil {
		t.Fatal(err)
	}
	if ev := nextEvent(t, tm); !ev.Resize || ev.Width != 100 || ev.Height != 30 {
		t.Errorf("生の入力の間の大きさの変化 = %+v, want Resize 100 列 30 行", ev)
	}
	tm.SetRawInput(false)
	time.Sleep(50 * time.Millisecond)
	write("b\x03")
	wantKeys(t, tm, "b<C-c>")
}

// 端末を開く列はフォーカスの通知を求め（DECSET 1004）、戻す列（Restore、一時停止、:! の Release が出す）は止める。
// 端末が送る CSI I と CSI O は、キーではなく Event.Focus のイベントにする。列が読んだ塊の境目で切れても同じである。
// 生の入力の間（SetRawInput。herdr app の :terminal.popup の中継）は、通知を生のバイトから除き、Event.Focus で送る
// （中継の先のコマンドは通知を求めていない）。
//
// req: FR-415
func TestTerminalFocus(t *testing.T) {
	if !strings.Contains(seqEnter, seqFocusOn) || !strings.Contains(seqLeave, seqFocusOff) {
		t.Errorf("端末を開く列 %q と戻す列 %q に、フォーカスの通知を求める列と止める列が無い", seqEnter, seqLeave)
	}
	master, tty := ptytest.Open(t, 80, 24)
	out := ptytest.StartCapture(master)
	tm, err := Open(tty, tty, Options{EscTimeout: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = tm.Restore()
		_ = tm.Close()
	})
	out.WaitForString(t, seqFocusOn)
	write := func(s string) {
		t.Helper()
		if _, err := master.WriteString(s); err != nil {
			t.Fatal(err)
		}
	}
	wantFocus := func(focused bool) {
		t.Helper()
		ev := nextEvent(t, tm)
		if !ev.Focus || ev.Focused != focused || ev.Key != (editcmd.Key{}) || ev.Raw != "" {
			t.Errorf("イベント = %+v, want フォーカスの通知（focused=%v）", ev, focused)
		}
	}
	write("a\x1b[Ob")
	wantKeys(t, tm, "a")
	wantFocus(false)
	wantKeys(t, tm, "b")
	// 塊の境目で切れた通知も、続きを待って通知にする（EscTimeout は 1 時間にしてある）。
	write("\x1b[")
	time.Sleep(50 * time.Millisecond)
	write("I")
	wantFocus(true)

	tm.SetRawInput(true)
	time.Sleep(50 * time.Millisecond)
	write("x\x1b[Oy\x1b[I")
	var raw strings.Builder
	var focus []bool
	for raw.Len() < 2 || len(focus) < 2 {
		ev := nextEvent(t, tm)
		switch {
		case ev.Focus:
			focus = append(focus, ev.Focused)
		case ev.Raw != "":
			raw.WriteString(ev.Raw)
		default:
			t.Fatalf("生の入力の間に %+v が届いた", ev)
		}
	}
	if raw.String() != "xy" || len(focus) != 2 || focus[0] || !focus[1] {
		t.Errorf("生の入力 = %q, 通知 = %v, want %q と [false true]", raw.String(), focus, "xy")
	}
	tm.SetRawInput(false)

	if err := tm.Restore(); err != nil {
		t.Fatal(err)
	}
	out.WaitForString(t, seqLeave)
}

// TestOpenNotTerminal は、端末でないファイルでは ErrNotTerminal を返し、何も書かないことを確かめる。
func TestOpenNotTerminal(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = r.Close() // テストの後始末
		_ = w.Close() // テストの後始末
	})
	if _, err := Open(r, w, Options{}); !errors.Is(err, ErrNotTerminal) {
		t.Errorf("Open(pipe) = %v, want ErrNotTerminal", err)
	}
}

// Finish は、端末に届いていた入力をすべて Input へ送ってから、Input を閉じる。受け手が遅くても捨てない（#1143）。
//
// req: FR-67
func TestTerminalFinish(t *testing.T) {
	master, tty := ptytest.Open(t, 80, 24)
	ptytest.StartCapture(master)
	tm, err := Open(tty, tty, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tm.Close() }()
	want := strings.Repeat("jk", 300)
	if _, err := master.WriteString(want); err != nil {
		t.Fatal(err)
	}
	wantKeys(t, tm, "j") // 残りは、読む goroutine か、端末の入力に残っている
	tm.Finish()
	time.Sleep(20 * time.Millisecond)
	wantKeys(t, tm, want[1:])
	select {
	case ev, ok := <-tm.Input():
		if ok {
			t.Errorf("余分なイベント %+v", ev)
		}
	case <-time.After(5 * time.Second):
		t.Error("Finish の後に Input が閉じない")
	}
}
