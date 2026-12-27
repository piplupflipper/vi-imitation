package client

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	xterm "golang.org/x/term"

	"github.com/piplupflipper/vi-imitation/internal/protocol"
	"github.com/piplupflipper/vi-imitation/internal/term"
)

// herdr app の :terminal.popup の中継（#517。FR-356。基本設計 1.3 の「任意のコマンドのポップアップ」）。
//
// herdr app には窓の端末へキーボードを移す命令が無く、キーボードは :terminal.popup を打ったペインに残る。
// そこで server は、窓の端末で利用者のコマンドを直接動かさず、中継（vi-imitation -popup-relay）を起動する。
// 中継は自分で pty を作ってその中でコマンドを動かし、pty の出力を自分の端末（窓）へそのまま流す。
// 中継は server のソケットに繋ぎ（protocol.KindRelay）、server から届いた生の入力（protocol.RelayInput。打ったペインの client の端末から
// 読んだバイト列）を pty に書く。窓を押してキーボードが窓に移った後に、自分の端末から読んだ入力も pty に書く（両方の経路が使える）。

// RelayOptions は、RunRelay の設定である。
type RelayOptions struct {
	// In と Out は、中継の端末（herdr app の窓の端末）の入力と出力である。In が端末なら raw モードにし、終わりに戻す。
	In, Out *os.File
	// Conn は、server への接続である。nil なら server に繋がずに動かす（中のコマンドは、窓を押せば窓の入力で操作できる）。
	Conn protocol.ClientConn
	// View は、server が起動の引数で渡した中継の ID である（Hello の View に載せる）。
	View uint64
	// Argv は、pty の中で動かすコマンドと引数である。環境変数と作業ディレクトリは、中継のものをそのまま引き継ぐ。
	Argv []string
	// Logger は、ログの書き先である。nil なら書かない。
	Logger *slog.Logger
}

// relayDrainTimeout は、中のコマンドが終わった後に、pty に残った出力を窓へ流し終えるのを待つ上限である（仮）。
// コマンドが端末を握ったままの子孫を残すと、pty の出力の終わり（EIO）が来ないので、待ち続けない。
const relayDrainTimeout = 2 * time.Second

// relayInputQuiet は、中のコマンドが 0 でない終了コードで終わった後、閉じ方を出す前に、入力が途切れたとみなす長さである（仮）。
// コマンドが読まなかった貼り付けの残りは、コマンドが終わった後も続けて届く。途切れるのを待たずに閉じ方を出すと、残りを閉じるキーとして受けて、
// 利用者が終了コードを読む前に窓が閉じる（#1018）。テストが長い値に替えるので、変数にする。
var relayInputQuiet = 100 * time.Millisecond

// relayFailPrompt は、中のコマンドが 0 でない終了コードで終わったときに、窓に出す文言である。
// tmux と herdr のポップアップを包む sh のスクリプト（internal/mux の keepScript）と同じ文言にする。中継の端末は raw モードなので、改行は \r\n で書く。
// 文言の前の改行は、入力の扱いを変える時点を決めるために、awaitKey が分けて書く。
const relayFailPrompt = "シェルが %d を返しました\r\n閉じるには何かキーを押してください"

// 中継の入力の扱いの段階（relay.phase）。
const (
	// relayRunning は、中のコマンドが動いている間で、入力を pty に書く。
	relayRunning int32 = iota
	// relayDraining は、中のコマンドが終わり、閉じ方の前の改行を書き終えるまでの間で、入力を捨てる（keepScript がコマンドの間に溜まった入力を読み捨てるのと同じ）。
	relayDraining
	// relayAwaiting は、閉じ方の前の改行を書き終えた後で、次の入力でキーを押したとして終わる。
	relayAwaiting
)

// RunRelay は、o.Argv を新しい pty の中で動かし、その出力を o.Out へ流し、o.In と o.Conn の先の server から届いた入力を pty に書く。
// 中のコマンドが終わったら、その終了コード（シグナルで終わったら 128 + シグナルの番号）を返す。
// 0 でない終了コードなら、tmux と herdr のポップアップ（mux.PopupOptions.KeepOnFailure）と同じく、終了コードと閉じ方を出して、
// どちらかの経路の入力を 1 つ受けてから返す（両方の入力が閉じたら待たずに返す）。コマンドが読まなかった入力は、閉じ方を出す前に捨てる。
// o.Out の大きさが変わったら（SIGWINCH）、pty の大きさを合わせる。
// コマンドを起動できなければ、誤りと 0 でない終了コードを返す。
//
// req: FR-356
func RunRelay(o RelayOptions) (int, error) {
	logger := o.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	if len(o.Argv) == 0 {
		return 1, errors.New("中継で動かすコマンドが無い")
	}
	master, tty, err := term.OpenPTY()
	if err != nil {
		return 1, err
	}
	defer func() { _ = master.Close() }() // 読み書きの goroutine を止める。閉じる誤りは扱えない
	// 大きさの変化を受け始めてから、最初の大きさを読む（読んだ後、受け始める前の変化を取りこぼさない）。
	winch := make(chan os.Signal, 1)
	signal.Notify(winch, syscall.SIGWINCH)
	defer signal.Stop(winch)
	cols, rows := relaySize(o.Out)
	if err := term.SetSize(master, cols, rows); err != nil {
		logger.Warn("中継の pty の大きさを決められない", "err", err)
	}
	if inFd, ok := fileFd(o.In); ok && xterm.IsTerminal(inFd) {
		if state, err := xterm.MakeRaw(inFd); err == nil {
			defer func() { _ = xterm.Restore(inFd, state) }() // 戻せなくても終わる
		}
	}
	cmd := exec.Command(o.Argv[0], o.Argv[1:]...) //nolint:gosec // 利用者が :terminal.popup に書いたコマンドを動かすのが目的である
	cmd.Stdin, cmd.Stdout, cmd.Stderr = tty, tty, tty
	// 新しいセッションを作り、pty を制御端末にする（中のコマンドの <C-c> と <C-z> が、中のコマンドのプロセスグループに届く）。
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	if err := cmd.Start(); err != nil {
		_ = tty.Close() // 元の誤りを返す
		return 1, fmt.Errorf("中継でコマンドを起動できない: %w", err)
	}
	_ = tty.Close() // 子が持つ。こちらが閉じないと、子が終わっても pty の出力の終わりが来ない

	r := &relay{master: master, input: make(chan []byte, 64), key: make(chan struct{}, 1), done: make(chan struct{}), logger: logger}
	defer close(r.done)
	outDone := make(chan struct{})
	go func() {
		defer close(outDone)
		r.copyOutput(o.Out) // pty の出力の終わり（EIO）か、窓へ書けなくなるまで流す
	}()
	go r.resize(winch, o.Out)
	sources := 0
	ended := make(chan struct{}, 2)
	if o.In != nil {
		sources++
		go r.readInput(o.In, ended)
	}
	if o.Conn != nil {
		defer func() { _ = o.Conn.Close() }() // server の側は接続の終わりで、生の入力を元のエディタに戻す
		if err := o.Conn.Send(protocol.Hello{Kind: protocol.KindRelay, View: o.View, Width: cols, Height: rows}); err != nil {
			logger.Warn("server に中継を知らせられない", "err", err)
		} else {
			sources++
			go r.readServer(o.Conn, ended)
		}
	}
	go r.dispatch()

	werr := cmd.Wait()
	code := exitStatus(cmd.ProcessState, werr)
	r.phase.Store(relayDraining)
	r.stopWrite()
	select {
	case <-outDone:
	case <-time.After(relayDrainTimeout):
	}
	if code == 0 {
		return 0, nil
	}
	r.awaitQuiet(relayDrainTimeout)
	r.awaitKey(o.Out, code, sources, ended)
	return code, nil
}

// relay は、RunRelay の入力の経路の状態である。
type relay struct {
	master *os.File
	// input は、両方の経路から読んだ入力である。dispatch が pty に書く。
	input chan []byte
	// key は、段階が relayAwaiting の間に入力を受けたことを知らせる。溜めは 1。
	key chan struct{}
	// phase は、入力の扱いの段階（relayRunning など）である。
	phase atomic.Int32
	// done は、RunRelay が戻るときに閉じる。
	done   chan struct{}
	logger *slog.Logger
	// pasteMode は、中のコマンドが貼り付けの括弧を求めていることを表す（copyOutput が pty の出力から追う。relaypaste.go）。
	pasteMode atomic.Bool

	mu sync.Mutex
	// handling は、dispatch が入力を扱っている途中（pty への書き込みを待っている間を含む）であることを表す（mu で守る）。
	handling bool
	// handledAt は、dispatch が最後に入力を扱い終えた時刻である（mu で守る）。
	handledAt time.Time
	// pasting は、dispatch が最後に扱った入力の後が、括弧付き貼り付けの途中であることを表す（mu で守る）。
	pasting bool
	// pasteInput は、入力の貼り付けの印を追う。dispatch の goroutine だけが触る。
	pasteInput pasteInputTracker
}

// stopWrite は、dispatch の pty への書き込みを打ち切り、以後の書き込みも待たせない。中のコマンドが終わり、段階を relayDraining へ進めた後に呼ぶ。
//
// 中のコマンドが読まなかった入力で pty が一杯だと、書き込みは戻らず、dispatch が次の入力（閉じるキー）を扱えない。
// そのうえ、pty を開いているプロセスが無くなると、書き込みは一杯（EAGAIN）で失敗し続けるのに、epoll は切断（EPOLLHUP）で待ちをすぐ終えるので、
// os.File の Write が CPU を使い続けて繰り返す（#1018）。期限を過ぎた書き込みは、待たずに os.ErrDeadlineExceeded で戻る。
func (r *relay) stopWrite() {
	if err := r.master.SetWriteDeadline(time.Now()); err != nil {
		r.logger.Warn("中継の pty への書き込みを打ち切れない", "err", err)
	}
}

// awaitQuiet は、dispatch が最後に入力を扱い終えてから relayInputQuiet が過ぎるまで待つ。
// 段階が relayDraining の間に呼び、コマンドが読まなかった貼り付けの残りを dispatch に捨てさせる。
//
// 括弧付き貼り付けの途中は、終わりの印までの残りがこれから届くとみなし、relayInputQuiet を超えて途切れても待つ。始まりの印がコマンドの終わる前に届いていても、途中とみなす。
// 印の無い入力は、貼り付けの途中かを区別できないので、途切れた長さだけで決める。
//
// limit を過ぎたら、入力が続いていても、貼り付けの途中でも戻る。終わりの印が届かないとき（貼り付けが切れた、印が壊れた）と、
// キーを押し続けているときに、閉じ方を出さないままにしないためである。RunRelay は relayDrainTimeout を渡す。貼り付けの途中だけ長くすることはしない。
// 待つ間は、キーを打っても閉じ方が出ず窓も閉じないので、固まったように見える時間が延びるためである。
func (r *relay) awaitQuiet(limit time.Duration) {
	for end := time.Now().Add(limit); ; {
		r.mu.Lock()
		rest := relayInputQuiet
		if !r.handling && !r.pasting {
			rest -= time.Since(r.handledAt)
		}
		r.mu.Unlock()
		rest = min(rest, time.Until(end))
		if rest <= 0 {
			return
		}
		time.Sleep(rest)
	}
}

// awaitKey は、終了コード code と閉じ方を out に出し、入力を 1 つ受けるまで待つ。
// sources は読んでいる入力の経路の数で、ended からその数だけ終わりの知らせを受けたら、待たずに戻る。out へ書けないとき（窓が閉じた）も待たない。
//
// 段階は、文言の前の改行を書き終えてから、文言を書く前に relayAwaiting へ進める。
//   - 改行を書き終えて段階を進めるまでに届いた入力は捨てる。窓の端末が出力を読まずに一杯の間は、改行の書き込みが終わらないので、
//     その間に打ったキーで、文言が出ると同時に窓が閉じることは無い。改行を書いてから段階を進めるまでに届いたキーも捨てるが、
//     文言はまだ窓に出ていない。
//   - 段階を進めた後に届いた入力は、閉じるキーとして受ける。文言は段階を進めた後に書くので、文言を見て押したキーは捨てない（#1016）。
//     改行だけが入って文言を書けないときと、書いた文言を窓の端末がまだ読んでいないときに届いたキーも、閉じるキーになる。
func (r *relay) awaitKey(out io.Writer, code, sources int, ended <-chan struct{}) {
	if _, err := io.WriteString(out, "\r\n"); err != nil {
		return
	}
	r.phase.Store(relayAwaiting)
	if _, err := fmt.Fprintf(out, relayFailPrompt, code); err != nil {
		return
	}
	for sources > 0 {
		select {
		case <-r.key:
			return
		case <-ended:
			sources--
		}
	}
}

// copyOutput は、pty の出力を out へ流し、中のコマンドが貼り付けの括弧を求めているかを追う。
// pty の出力の終わり（EIO）か、out へ書けなくなったら戻る。
func (r *relay) copyOutput(out io.Writer) {
	var tracker pasteModeTracker
	buf := make([]byte, 32<<10)
	for {
		n, err := r.master.Read(buf)
		if n > 0 {
			r.pasteMode.Store(tracker.observe(buf[:n]))
			if _, werr := out.Write(buf[:n]); werr != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
}

// write は、入力 b を保留せずにすぐ pty に書く。中のコマンドが貼り付けの括弧を求めていなければ、括弧の印を外す（stripPasteMarks）。
func (r *relay) write(b []byte) {
	if !r.pasteMode.Load() {
		b = stripPasteMarks(b)
	}
	if len(b) == 0 {
		return
	}
	if _, err := r.master.Write(b); err != nil {
		r.logger.Debug("中継の pty に書けない", "err", err)
	}
}

// dispatch は、入力を handle へ順に渡す。
func (r *relay) dispatch() {
	for {
		select {
		case <-r.done:
			return
		case b := <-r.input:
			r.handle(b)
		}
	}
}

// handle は、入力 b を段階に応じて pty に書くか、捨てるか、キーとして知らせる。
// 扱っている間、扱い終えた時刻、貼り付けの途中かを、awaitQuiet のために記録する。貼り付けの印は、どの段階の入力でも追う。
func (r *relay) handle(b []byte) {
	r.mu.Lock()
	r.handling = true
	r.mu.Unlock()
	switch r.phase.Load() {
	case relayRunning:
		r.write(b)
	case relayAwaiting:
		select {
		case r.key <- struct{}{}:
		default:
		}
	}
	pasting := r.pasteInput.observe(b)
	r.mu.Lock()
	r.handling, r.handledAt, r.pasting = false, time.Now(), pasting
	r.mu.Unlock()
}

// push は、入力 b を dispatch へ渡す。RunRelay が戻った後は捨てる。
func (r *relay) push(b []byte) bool {
	select {
	case r.input <- b:
		return true
	case <-r.done:
		return false
	}
}

// readInput は、中継の端末の入力 in を読み、dispatch へ渡す。読めなくなったら ended へ知らせる。
func (r *relay) readInput(in *os.File, ended chan<- struct{}) {
	defer func() { ended <- struct{}{} }()
	buf := make([]byte, 4096)
	for {
		n, err := in.Read(buf)
		if n > 0 && !r.push(append([]byte(nil), buf[:n]...)) {
			return
		}
		if err != nil {
			return
		}
	}
}

// readServer は、server から届いた生の入力（protocol.RelayInput）を dispatch へ渡す。
// 接続が閉じるか、server の終わりの知らせ（server が中継を断った、server が終わった）を受けたら、ended へ知らせる。
// 中のコマンドは動かし続ける（窓を押せば、窓の入力で操作できる）。
func (r *relay) readServer(conn protocol.ClientConn, ended chan<- struct{}) {
	defer func() { ended <- struct{}{} }()
	for {
		m, err := conn.Recv()
		if err != nil {
			return
		}
		switch m := m.(type) {
		case protocol.RelayInput:
			if len(m.Data) > 0 && !r.push(m.Data) {
				return
			}
		case protocol.Exit:
			if m.Reason != "" {
				r.logger.Info("server が中継を断った", "reason", m.Reason)
			}
			return
		}
	}
}

// resize は、中継の端末の大きさの変化（SIGWINCH）を受けるたびに、pty の大きさを out の大きさに合わせる。
func (r *relay) resize(winch <-chan os.Signal, out *os.File) {
	for {
		select {
		case <-r.done:
			return
		case <-winch:
			cols, rows := relaySize(out)
			if err := term.SetSize(r.master, cols, rows); err != nil {
				r.logger.Debug("中継の pty の大きさを変えられない", "err", err)
			}
		}
	}
}

// relaySize は、中継の端末 out の列数と行数を返す。取れなければ 80 列 24 行を返す（term.Terminal.Size と同じ）。
func relaySize(out *os.File) (cols, rows int) {
	if out != nil {
		if c, r, err := term.GetSize(out); err == nil && c > 0 && r > 0 {
			return c, r
		}
	}
	return 80, 24
}

// fileFd は、f のファイル記述子を返す。f が nil か、記述子を得られなければ false を返す。
// os.File.Fd は f を blocking のモードにするので使わない（term の fdOf と同じ）。
func fileFd(f *os.File) (int, bool) {
	if f == nil {
		return 0, false
	}
	rc, err := f.SyscallConn()
	if err != nil {
		return 0, false
	}
	fd := -1
	if err := rc.Control(func(p uintptr) { fd = int(p) }); err != nil {
		return 0, false
	}
	return fd, fd >= 0
}

// exitStatus は、終わったコマンドの状態 ps の終了コードを返す。シグナルで終わったら、sh と同じく 128 + シグナルの番号にする。
// 状態が無ければ（待つのに失敗した）1 を返す。
func exitStatus(ps *os.ProcessState, err error) int {
	if ps == nil {
		if err != nil {
			return 1
		}
		return 0
	}
	if ws, ok := ps.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return 128 + int(ws.Signal())
	}
	return ps.ExitCode()
}
