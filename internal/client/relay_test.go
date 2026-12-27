package client

import (
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/protocol"
	"github.com/piplupflipper/vi-imitation/internal/term"
	"github.com/piplupflipper/vi-imitation/internal/term/ptytest"
)

// rawFakeTerm は、生の入力（RawInputter）を扱える偽の端末である。
type rawFakeTerm struct {
	*fakeTerm
	modes chan bool
}

func (r *rawFakeTerm) SetRawInput(on bool) { r.modes <- on }

// 生の入力を扱える端末の client は、Hello で protocol.FeatureRawInput を宣言し、server の InputMode を端末の SetRawInput に渡す。
// 端末が送った生の入力（term.Event.Raw）は、protocol.Event.Raw でそのまま server へ送る（#517）。
//
// req: FR-356
func TestRunRawInput(t *testing.T) {
	tm := &rawFakeTerm{fakeTerm: newFakeTerm(), modes: make(chan bool, 4)}
	c, s := protocol.Pipe()
	done := make(chan error, 1)
	go func() { done <- Run(tm, c, nil) }()
	first, err := s.Recv()
	if err != nil {
		t.Fatal(err)
	}
	if h, ok := first.(protocol.Hello); !ok || !h.HasFeature(protocol.FeatureRawInput) {
		t.Fatalf("Hello = %+v, want 生の入力の宣言", first)
	}
	for _, on := range []bool{true, false} {
		if err := s.Send(protocol.InputMode{Raw: on}); err != nil {
			t.Fatal(err)
		}
		select {
		case got := <-tm.modes:
			if got != on {
				t.Errorf("SetRawInput(%v), want %v", got, on)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("SetRawInput が呼ばれない")
		}
	}
	tm.in <- term.Event{Raw: "\x1b[A\x03"}
	if ev, err := s.Recv(); err != nil || ev != (protocol.Event{Raw: "\x1b[A\x03"}) {
		t.Fatalf("event = %+v, %v; want 生の入力", ev, err)
	}
	_ = s.Send(protocol.Exit{})
	_ = s.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run が戻らない")
	}
}

// relayRun は、RunRelay を別の goroutine で動かした結果である。
type relayRun struct {
	code int
	err  error
}

// startRelay は、偽の窓の端末（pty）の上で、argv を中継として動かし始める。server の側の接続と、窓の端末の master、出力を返す。
func startRelay(t *testing.T, argv []string) (protocol.ServerConn, *os.File, *ptytest.Capture, <-chan relayRun) {
	t.Helper()
	master, tty := ptytest.Open(t, 80, 24)
	cc, sc := protocol.Pipe()
	t.Cleanup(func() { _ = sc.Close() })
	out := ptytest.StartCapture(master)
	done := make(chan relayRun, 1)
	go func() {
		code, err := RunRelay(RelayOptions{In: tty, Out: tty, Conn: cc, View: 42, Argv: argv})
		done <- relayRun{code: code, err: err}
	}()
	return sc, master, out, done
}

// waitRelay は、中継が終わるのを待って結果を返す。
func waitRelay(t *testing.T, done <-chan relayRun) relayRun {
	t.Helper()
	select {
	case r := <-done:
		return r
	case <-time.After(10 * time.Second):
		t.Fatal("中継が終わらない")
		return relayRun{}
	}
}

// 中継は、server に Hello（protocol.KindRelay、中継の ID、窓の端末の大きさ）で繋ぎ、自分の pty で動かすコマンドに、
// server から届いた生の入力（protocol.RelayInput）と、窓の端末から読んだ入力の両方を書く。<Esc>、<C-c>、矢印はそのまま届く。
// 貼り付けの括弧の印は、中のコマンドが ESC [ ? 2004 h で求めている間だけ届き、求めていない間は外して中身だけを書く（PR #518 のレビューの推奨 1）。
// 窓の端末の大きさが変わったら（SIGWINCH）、pty の大きさを合わせる。
// コマンドが 0 でない終了コードで終わったら、終了コードと閉じ方を出し、どちらかの経路のキーを 1 つ受けてから、同じ終了コードで終わる。
//
// req: FR-356
func TestRunRelay(t *testing.T) {
	dir := t.TempDir()
	outFile, out2File := filepath.Join(dir, "out"), filepath.Join(dir, "out2")
	input := "a\x1b\x03\x1b[A\x1b[200~p\nq\x1b[201~"
	stripped := "a\x1b\x03\x1b[Ap\nq"
	window := "w\x1b[B"
	bracketed := "\x1b[200~xy\x1b[201~"
	script := "stty raw -echo; echo ready; head -c " + strconv.Itoa(len(stripped)+len(window)) + " > " + outFile +
		"; printf '\\033[?2004h'; echo ready2; head -c " + strconv.Itoa(len(bracketed)) + " > " + out2File +
		"; echo; echo size=$(stty size); exit 3"
	sc, master, out, done := startRelay(t, []string{"/bin/sh", "-c", script})

	m, rerr := sc.Recv()
	if rerr != nil {
		t.Fatalf("Hello を受けられない: %v", rerr)
	}
	if h, ok := m.(protocol.Hello); !ok || h.Kind != protocol.KindRelay || h.View != 42 || h.Width != 80 || h.Height != 24 {
		t.Fatalf("Hello = %+v, want 中継の ID 42 と 80 列 24 行", m)
	}
	out.WaitForString(t, "ready")

	// 窓の端末の大きさを変える。この端末を制御端末にしたプロセスはいないので、SIGWINCH は自分で送る。
	ptytest.SetSize(t, master, 100, 30)
	if err := syscall.Kill(os.Getpid(), syscall.SIGWINCH); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)

	if err := sc.Send(protocol.RelayInput{Data: []byte(input)}); err != nil {
		t.Fatal(err)
	}
	// server の経路の入力を書き終えてから、窓の端末の入力を書く（届く順をそろえる）。
	time.Sleep(200 * time.Millisecond)
	if _, err := master.WriteString(window); err != nil {
		t.Fatal(err)
	}
	out.WaitForString(t, "ready2")
	b, err := os.ReadFile(outFile)
	if err != nil || string(b) != stripped+window {
		t.Errorf("コマンドが読んだ入力 = %q, %v; want %q", b, err, stripped+window)
	}
	// 中のコマンドが貼り付けの括弧を求めた後は、括弧の印もそのまま届く。
	if err = sc.Send(protocol.RelayInput{Data: []byte(bracketed)}); err != nil {
		t.Fatal(err)
	}
	out.WaitForString(t, "size=30 100")
	if b, err = os.ReadFile(out2File); err != nil || string(b) != bracketed {
		t.Errorf("括弧を求めた後にコマンドが読んだ入力 = %q, %v; want %q", b, err, bracketed)
	}
	out.WaitForString(t, "シェルが 3 を返しました")
	select {
	case r := <-done:
		t.Fatalf("キーを待たずに終わった: %+v", r)
	case <-time.After(200 * time.Millisecond):
	}
	// 閉じ方を出した後の server の経路のキーで終わる。
	if err := sc.Send(protocol.RelayInput{Data: []byte("x")}); err != nil {
		t.Fatal(err)
	}
	if r := waitRelay(t, done); r.err != nil || r.code != 3 {
		t.Errorf("RunRelay = %d, %v; want 3", r.code, r.err)
	}
}

// writerFunc は、関数を io.Writer にする。
type writerFunc func(b []byte) (int, error)

func (f writerFunc) Write(b []byte) (int, error) { return f(b) }

// 閉じ方の文言が窓に出たら、中継が書き終えて戻る前に届いたキーでも終わる（#1016）。
// 文言の前の改行を書き終える前に届いた入力では終わらない。窓の端末が出力を読まずに一杯の間は、改行の書き込みが終わらないので、
// その間に打ったキーで、文言が出ると同時に窓が閉じない（PR #1017 のレビュー）。
//
// req: FR-356
func TestRelayKeyDuringPrompt(t *testing.T) {
	// input は溜めない。2 つ目を渡せた時点で、dispatch は 1 つ目の扱いを終えている。
	r := &relay{input: make(chan []byte), key: make(chan struct{}, 1), done: make(chan struct{})}
	defer close(r.done)
	go r.dispatch()
	pressTwice := func() {
		r.push([]byte("x"))
		r.push([]byte("x"))
	}

	r.phase.Store(relayDraining)
	pressTwice()
	if len(r.key) != 0 {
		t.Fatal("閉じ方を出し始める前の入力を、閉じるキーとして受けた")
	}

	var prompt string
	dropped := false // 文言の文字を含まない書き込み（改行）の途中のキーを捨てた
	out := writerFunc(func(b []byte) (int, error) {
		prompt += string(b)
		// 2 つ目は書き終えた後に扱われることがあるので、受けたかは、書き終える前のここで見る。
		pressTwice()
		switch started := strings.TrimSpace(prompt) != ""; {
		case started && len(r.key) != 1:
			t.Error("閉じ方を書き終える前に届いたキーを捨てた")
		case !started && len(r.key) != 0:
			t.Error("文言の前の改行を書き終える前に届いた入力を、閉じるキーとして受けた")
		case !started:
			dropped = true
		}
		return len(b), nil
	})
	done := make(chan relayRun, 1) // waitRelay で待つための型である。終了コードは awaitKey が返さないので、空の値を送る
	go func() {
		r.awaitKey(out, 3, 1, make(chan struct{}))
		done <- relayRun{}
	}()
	waitRelay(t, done)
	if !dropped {
		t.Error("文言の前の改行を、文言と分けて書いていない")
	}
	if !strings.HasPrefix(prompt, "\r\nシェルが 3 を返しました") {
		t.Errorf("閉じ方 = %q, want 終了コード 3", prompt)
	}
}

// 中のコマンドが終わった後、端末を握った子孫が残って閉じ方をまだ出していない間に打ったキーでは、閉じ方を出した後に終わらない。
// 先に打ったキーで、利用者が終了コードを読む前に窓が閉じないためである。
//
// req: FR-356
func TestRunRelayKeyBeforePrompt(t *testing.T) {
	// 子孫（sleep）が端末を握っている間は pty の出力が終わらないので、中継は relayDrainTimeout まで閉じ方を出さない。
	// 子孫は、中のコマンドが終わったときに端末から届く SIGHUP を無視し、自分で終わる。
	sc, _, out, done := startRelay(t, []string{"/bin/sh", "-c", "stty -echo; trap '' HUP; sleep 5 & echo pid=$$.; exit 3"})
	out.WaitForString(t, ".")
	_, s, _ := strings.Cut(out.String(), "pid=")
	s, _, _ = strings.Cut(s, ".")
	pid, err := strconv.Atoi(s)
	if err != nil {
		t.Fatalf("コマンドの出力 = %q: %v", out.String(), err)
	}
	// 中継がコマンドの終わりを受け取ると、プロセスが無くなる。
	for deadline := time.Now().Add(5 * time.Second); !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH); {
		if time.Now().After(deadline) {
			t.Fatal("中のコマンドが終わらない")
		}
		time.Sleep(time.Millisecond)
	}
	// 中継が段階を進める前に届いたキーはコマンドの pty に書かれるので、間を空けて何回か打つ。どの時点に届いても、閉じるキーにはならない。
	for range 5 {
		if err := sc.Send(protocol.RelayInput{Data: []byte("x")}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if s := out.String(); strings.Contains(s, "シェルが") {
		t.Fatalf("キーを打ち終える前に閉じ方が出た: %q", s)
	}
	out.WaitForString(t, "シェルが 3 を返しました")
	select {
	case r := <-done:
		t.Fatalf("閉じ方を出す前のキーで終わった: %+v", r)
	case <-time.After(200 * time.Millisecond):
	}
	if err := sc.Send(protocol.RelayInput{Data: []byte("x")}); err != nil {
		t.Fatal(err)
	}
	if r := waitRelay(t, done); r.err != nil || r.code != 3 {
		t.Errorf("RunRelay = %d, %v; want 3", r.code, r.err)
	}
}

// dispatchStacks は、動いているすべての relay.dispatch の goroutine のスタックを返す。
func dispatchStacks() []string {
	buf := make([]byte, 1<<20)
	var found []string
	for s := range strings.SplitSeq(string(buf[:runtime.Stack(buf, true)]), "\n\n") {
		if strings.Contains(s, "client.(*relay).dispatch(") {
			found = append(found, s)
		}
	}
	return found
}

// 中のコマンドが、読まない入力（大きな貼り付け）で pty を一杯にしたまま 0 でない終了コードで終わっても、閉じ方を出した後のキーで終わる。
// 貼り付けの残りがコマンドの終わった後に続けて届いても、残りは捨て、閉じるキーとして受けない。
// 閉じ方を出した後は、入力を扱う goroutine が次の入力を待ち、pty への書き込みを繰り返さない（#1018）。
//
// req: FR-356
func TestRunRelayKeyAfterUnreadPaste(t *testing.T) {
	quiet := relayInputQuiet
	relayInputQuiet = time.Second // 残りを送る間に機械が遅れても、途切れたとみなさない
	defer func() { relayInputQuiet = quiet }()

	// 1 バイト読めた時点で、中継は貼り付けを書き始めている。貼り付けは pty に溜められる量より大きいので、書き込みは終わらない。
	sc, master, out, done := startRelay(t, []string{"/bin/sh", "-c", "stty raw -echo; echo ready; head -c 1 >/dev/null; exit 3"})
	out.WaitForString(t, "ready")
	// 残りは、中継の中の溜め（relay.input）に入りきらない数に分けて送る。中継が受け取らないと送信は戻らないので、別の goroutine で送る。
	go func() {
		err := sc.Send(protocol.RelayInput{Data: []byte(strings.Repeat("p", 1<<20))})
		for range 1000 {
			if err != nil {
				return // 中継が先に終わった。下の確かめが失敗を知らせる
			}
			err = sc.Send(protocol.RelayInput{Data: []byte("p")})
		}
	}()
	out.WaitForString(t, "閉じるには何かキーを押してください")
	select {
	case r := <-done:
		t.Fatalf("貼り付けの残りで終わった: %+v", r)
	case <-time.After(200 * time.Millisecond):
	}
	stacks := dispatchStacks()
	if len(stacks) == 0 {
		t.Error("入力を扱う goroutine が見つからない")
	}
	for _, s := range stacks {
		if head, _, _ := strings.Cut(s, "\n"); !strings.Contains(head, "[select") {
			t.Errorf("入力を扱う goroutine が、次の入力を待っていない:\n%s", s)
		}
	}
	if _, err := master.WriteString("x"); err != nil {
		t.Fatal(err)
	}
	if r := waitRelay(t, done); r.err != nil || r.code != 3 {
		t.Errorf("RunRelay = %d, %v; want 3", r.code, r.err)
	}
}

// 括弧付き貼り付けの途中は、relayInputQuiet を超えて途切れても待ち、終わりの印が届いてから戻る（PR #1020 のレビュー）。
// 始まりの印がコマンドの終わる前に届いていても、印が塊の境目で切れていても、貼り付けが 2 つ以上あっても同じである。
//
// req: FR-356
func TestRelayAwaitQuietDuringPaste(t *testing.T) {
	quiet := relayInputQuiet
	relayInputQuiet = 10 * time.Millisecond
	defer func() { relayInputQuiet = quiet }()
	const gap = 200 * time.Millisecond // 途切れの長さ。relayInputQuiet より十分長くする

	for _, tt := range []struct {
		name string
		// running はコマンドが動いている間に、drained は終わった後の途切れる前に、rest は途切れた後に 1 つずつ届く入力である。
		running, drained, rest []string
	}{
		{"始まりの印もコマンドが終わった後に届く", nil, []string{"\x1b[200~abc"}, []string{"def\x1b[201~"}},
		{"始まりの印はコマンドが終わる前に届く", []string{"\x1b[200~abc"}, []string{"def"}, []string{"ghi\x1b[201~"}},
		{"始まりの印が切れて届く", []string{"\x1b[20"}, []string{"0~abc"}, []string{"\x1b[201~"}},
		{"終わりの印が切れて届く", nil, []string{"\x1b[200~abc\x1b[20"}, []string{"1~"}},
		{"終わりの印が 1 バイトずつ届く", nil, []string{"\x1b[200~abc"}, []string{"\x1b", "[", "2", "0", "1", "~"}},
		{"2 つ目の貼り付けの途中", []string{"\x1b[200~a"}, []string{"b\x1b[201~\x1b[200~c"}, []string{"d\x1b[201~"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			master, _ := ptytest.Open(t, 80, 24)
			r := &relay{master: master, input: make(chan []byte), key: make(chan struct{}, 1), done: make(chan struct{}), logger: slog.New(slog.DiscardHandler)}
			defer close(r.done)
			go r.dispatch()
			send := func(pieces []string) {
				for _, p := range pieces {
					r.push([]byte(p))
				}
				r.push(nil) // input は溜めないので、空の入力を渡せた時点で、dispatch は前の入力を扱い終えている
			}
			send(tt.running)
			r.phase.Store(relayDraining)
			send(tt.drained)
			done := make(chan relayRun, 1) // waitRelay で待つための型である
			go func() {
				r.awaitQuiet(time.Hour) // 上限では戻らない
				done <- relayRun{}
			}()
			select {
			case <-done:
				t.Fatal("貼り付けの途中で、待つのをやめた")
			case <-time.After(gap):
			}
			for i, p := range tt.rest {
				if len(done) != 0 {
					t.Fatalf("終わりの印の %d 番目の塊の前に、待つのをやめた", i)
				}
				send([]string{p})
			}
			waitRelay(t, done)
		})
	}
}

// awaitQuiet は、入力を扱っている途中なら待ち、扱い終わらなくても上限で戻る。入力が届いていなければ待たない。
func TestRelayAwaitQuiet(t *testing.T) {
	quiet := relayInputQuiet
	relayInputQuiet = time.Hour // 戻るのは、待たないときと上限だけにする
	defer func() { relayInputQuiet = quiet }()

	wait := func(r *relay, limit time.Duration) time.Duration {
		start := time.Now()
		done := make(chan relayRun, 1) // waitRelay で待つための型である
		go func() {
			r.awaitQuiet(limit)
			done <- relayRun{}
		}()
		waitRelay(t, done)
		return time.Since(start)
	}
	wait(&relay{}, time.Hour)
	const limit = 50 * time.Millisecond
	if d := wait(&relay{handling: true}, limit); d < limit {
		t.Errorf("入力を扱っている途中に %v で戻った, want 上限の %v まで待つ", d, limit)
	}
	// 終わりの印が届かない貼り付けでも、上限で戻る。
	if d := wait(&relay{pasting: true}, limit); d < limit {
		t.Errorf("貼り付けの途中に %v で戻った, want 上限の %v まで待つ", d, limit)
	}
	if d := wait(&relay{handledAt: time.Now()}, limit); d < limit {
		t.Errorf("入力を扱い終えた直後に %v で戻った, want 上限の %v まで待つ", d, limit)
	}
}

// 中継は、コマンドが 0 で終わったら、キーを待たずに 0 で終わる。窓の端末のキーで閉じ方に答えられ、server に繋いでいなくても動く。
// シグナルで終わったコマンドは、sh と同じく 128 + シグナルの番号を返す。
//
// req: FR-356
func TestRunRelayExit(t *testing.T) {
	_, _, out, done := startRelay(t, []string{"/bin/sh", "-c", "echo hello"})
	out.WaitForString(t, "hello")
	if r := waitRelay(t, done); r.err != nil || r.code != 0 {
		t.Errorf("RunRelay = %d, %v; want 0", r.code, r.err)
	}
	if strings.Contains(out.String(), "シェルが") {
		t.Errorf("0 で終わったのに閉じ方を出した: %q", out.String())
	}

	// server に繋がず、窓の端末のキーで閉じる。
	master, tty := ptytest.Open(t, 80, 24)
	cap2 := ptytest.StartCapture(master)
	done2 := make(chan relayRun, 1)
	go func() {
		code, err := RunRelay(RelayOptions{In: tty, Out: tty, Argv: []string{"/bin/sh", "-c", "kill -TERM $$"}})
		done2 <- relayRun{code: code, err: err}
	}()
	cap2.WaitForString(t, "シェルが 143 を返しました")
	if _, err := master.WriteString("q"); err != nil {
		t.Fatal(err)
	}
	if r := waitRelay(t, done2); r.err != nil || r.code != 128+int(syscall.SIGTERM) {
		t.Errorf("RunRelay = %d, %v; want %d", r.code, r.err, 128+int(syscall.SIGTERM))
	}
}
