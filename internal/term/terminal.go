package term

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
	xterm "golang.org/x/term"

	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// DefaultEscTimeout は、ESC で始まる列の続きを待つ時間の既定値である。
// この時間内に続きが届かなければ、ESC は Esc キーの単独の押下とする。
// Vim の defaults.vim の 'ttimeoutlen'（100 ms）より短い、Neovim の既定と同じ 50 ms にした（仮）。
// 端末が列を分けて送る遅い回線（ssh）では足りないことがあるので、設定で変えられるようにする前提である。
const DefaultEscTimeout = 50 * time.Millisecond

// 端末を開くときと戻すときに出す制御シーケンス。
const (
	// seqEnter は、代替画面に切り替え（DECSET 1049）、bracketed paste を有効にし（DECSET 2004）、
	// フォーカスの通知を求め（DECSET 1004。FR-415）、行末での折り返しを止める（DECRST 7。右下のセルに書いても画面が上へずれないようにする）。
	seqEnter = "\x1b[?1049h\x1b[?2004h" + seqFocusOn + "\x1b[?7l"
	// seqLeave は、seqEnter と、描画が変えた状態（文字の属性、カーソルの形と表示、マウスの報告）を戻す。
	// カーソルの形は、端末の既定の形（DECSCUSR 0）に戻す。マウスの報告（ui.Screen.Mouse。FR-180）は、求めていなくても止める列を出す。
	// フォーカスの通知も止める。端末を子プロセスへ渡すとき（Release。:!）と一時停止のときもこの列を出すので、
	// 子プロセスとシェルに CSI I と CSI O が届かない（Vim 9.1 も :! の前に止め、戻ってから求め直す）。
	//
	// req: FR-415
	seqLeave = "\x1b[0m\x1b[0 q\x1b[?25h" + seqMouseOff + "\x1b[?7h" + seqFocusOff + "\x1b[?2004l\x1b[?1049l"
	// seqFocusOn と seqFocusOff は、フォーカスの通知（DECSET 1004）を求める列と止める列である。
	seqFocusOn  = "\x1b[?1004h"
	seqFocusOff = "\x1b[?1004l"
)

// Event は、端末からのイベント 1 件である。internal/protocol の Event と同じ形で、型の変換で渡せる。
type Event struct {
	// Key は、押されたキーである。Resize が true か Paste が空でなければ読まない。
	Key editcmd.Key
	// Paste は、bracketed paste で貼り付けたテキスト（Decoded.Paste）である。空でなければ、このイベントは貼り付けである。
	Paste string
	// Resize は、端末の大きさが Width と Height に変わったことを表す。
	Resize        bool
	Width, Height int
	// MouseRow と MouseCol は、Key がマウスの出来事のときの、画面の行と列（0 から数える。Decoded.MouseRow と同じ）である。
	MouseRow, MouseCol int
	// Raw は、SetRawInput(true) の間に端末から読んだバイト列を、解読せずにそのまま持つ。空でなければ、このイベントは生の入力で、
	// Key、Paste、Resize は読まない（herdr app の :terminal.popup の中継へ届ける。#517）。
	// UTF-8 とは限らないバイト列を string に入れる（Event を比べられる型に保つため）。
	Raw string
	// Focus は、このイベントがキーではなく、端末のフォーカスの通知（CSI I と CSI O。Decoded.Focus）であることを表す（FR-415）。
	// true なら Key、Paste、Resize、Raw は読まない。Focused は、フォーカスを得たなら true、失ったなら false である。
	// 生の入力の間（SetRawInput）に届いた通知も、生のバイトに残さずにこのイベントで送る。
	Focus, Focused bool
}

// Options は、Terminal の設定である。ゼロ値の項目は既定値を使う。
type Options struct {
	// EscTimeout は、ESC で始まる列の続きを待つ時間である。0 以下なら DefaultEscTimeout を使う。
	EscTimeout time.Duration
	// CookedEnter は、raw モードにした時点で既に届いていた入力の LF を、<CR> と読むことを表す。
	//
	// raw モードの前の端末は、利用者の打った <CR> を LF に変える（termios の ICRNL）。端末多重化ソフトが開いたペインとポップアップでは、
	// 中の client が動き出す前から利用者がキーを打てるので、そのままでは <CR> が <C-j> になる。その間に打った <C-j> とは区別できない。
	// 端末で直接起動した client では使わない。起動の前に打った入力は、シェルに向けたものかもしれないためである。
	CookedEnter bool
}

// ErrNotTerminal は、Open に渡したファイルが端末でないことを表す。
var ErrNotTerminal = errors.New("term: not a terminal")

// IsTerminal は、f が端末かを返す。Open の前に、端末を使えるかだけを確かめるのに使う
// （起動の引数の - で標準入力を読む前に、標準出力が端末かを確かめる。FR-158）。
func IsTerminal(f *os.File) bool {
	fd, err := fdOf(f)
	return err == nil && xterm.IsTerminal(fd)
}

// Terminal は、raw モードにした実物の端末である。Open で開き、Restore で端末を元に戻し、Close で入力の読み取りを止める。
//
// 入力は、Open が起こす goroutine が in から読んで解読し、Input のチャネルへ送る。
// 端末の大きさの変化（SIGWINCH）も、同じチャネルへ Resize のイベントとして送る。
// 一時停止（SIGTSTP）を受けたら、端末を戻してから SIGSTOP で止まり、再開（SIGCONT）で raw モードと代替画面に入り直して、
// Resize のイベント（大きさは今の端末のもの）を送ってエディタに全体を描き直させる。
// 一時停止を受けるのは、kill -TSTP など外から送られたときである。raw モードでは <C-z> はキーとして届き、シグナルにならない。
// 利用者の <C-z> と :suspend では、server に頼まれた client が Suspend を呼ぶ（suspend.go。FR-453）。
// Draw、SetClipboard、Size は、1 つの goroutine（エディタのイベントループ）から呼ぶ。
// Restore は、どの goroutine からも何度でも呼べ、2 回目以降は何もしない。
//
// # 端末の受け渡し
//
// Release で端末を子プロセスへ渡し（:!。FR-80）、Reacquire で取り戻す（handover.go）。
// 渡している間は in を読まない。読み取りの goroutine は、in を read で待たずに poll(2) で待つので、
// 渡す前に止められる（止めないと、子プロセスへ打ったキーをこちらが先に読んでしまう）。
type Terminal struct {
	in, out     *os.File
	inFd, outFd int
	state       *xterm.State
	opts        Options

	// mu は、out への書き込みを守る。Draw と Restore が別の goroutine から呼ばれても、制御シーケンスが混ざらないようにする。
	mu       sync.Mutex
	restored bool
	// suspended は、一時停止（SIGTSTP）のために端末を戻してあり、再開（SIGCONT）を待っていることを表す。
	suspended bool
	// away は、Release で端末を子プロセスへ渡してあり、raw モードでも代替画面でもないことを表す（handover.go）。
	away bool
	// noScreen は、Reacquire(false) で raw モードに戻したが、代替画面にはまだ入っていないことを表す（「続けるには ENTER」の問い）。
	noScreen bool
	// prevFg は、Reacquire が端末の前面のプロセスグループを自分へ移す前の前面のプロセスグループである。0 なら移していない。
	// Release で、そのプロセスグループへ返す（基本設計 4.9 の端末の取り合い）。
	prevFg int
	// restoreIntr は、RestoreInterrupts が呼ぶ関数である（SetInterruptRestore）。
	restoreIntr func()
	painter     Painter
	buf         bytes.Buffer

	events chan Event
	stop   chan struct{}
	// readerDone は、in を読む goroutine が終わると閉じる。
	readerDone chan struct{}
	closeOnce  sync.Once
	// winch は、SIGWINCH、SIGTSTP、SIGCONT を受ける。
	winch chan os.Signal
	// resumed は、loop が再開（SIGCONT）を処理し終えたことを Suspend へ知らせる（溜めは 1）。loopDone は、loop が終わると閉じる。
	resumed  chan struct{}
	loopDone chan struct{}
	// rawMode は、SetRawInput の切り替えを loop へ渡す。
	rawMode chan bool

	// gate は、読み取りの goroutine を止めて再開させる仕組みである（handover.go の readGate）。
	gate readGate
	// clicks は、複数回のクリックを数える（mouse.go）。解読したキーを送る goroutine（loop）だけが使う。
	clicks clickCounter
}

// Open は、in を raw モードにし、out を代替画面に切り替えて、Terminal を返す。
// in と out のどちらかが端末でなければ ErrNotTerminal を返し、端末を変えない。
// 返った Terminal は、使い終えたら Restore と Close を呼ぶ。panic で終わるときも Restore を呼ぶ（基本設計 8 章）。
func Open(in, out *os.File, opts Options) (*Terminal, error) {
	inFd, err := fdOf(in)
	if err != nil {
		return nil, err
	}
	outFd, err := fdOf(out)
	if err != nil {
		return nil, err
	}
	if !xterm.IsTerminal(inFd) || !xterm.IsTerminal(outFd) {
		return nil, ErrNotTerminal
	}
	if opts.EscTimeout <= 0 {
		opts.EscTimeout = DefaultEscTimeout
	}
	state, err := xterm.MakeRaw(inFd)
	if err != nil {
		return nil, fmt.Errorf("term: make raw: %w", err)
	}
	cooked := 0
	if opts.CookedEnter {
		// 読めなければ、<CR> が <C-j> になるだけなので、端末は開く。
		cooked, _ = unix.IoctlGetInt(inFd, unix.TIOCINQ)
	}
	t := &Terminal{
		in:         in,
		out:        out,
		inFd:       inFd,
		outFd:      outFd,
		state:      state,
		opts:       opts,
		events:     make(chan Event, 64),
		stop:       make(chan struct{}),
		readerDone: make(chan struct{}),
		winch:      make(chan os.Signal, 4),
		resumed:    make(chan struct{}, 1),
		loopDone:   make(chan struct{}),
		rawMode:    make(chan bool, 4),
	}
	if err := t.gate.init(); err != nil {
		_ = xterm.Restore(inFd, state) // 元の誤りを返す
		return nil, err
	}
	if _, err := out.WriteString(seqEnter); err != nil {
		_ = xterm.Restore(inFd, state) // 元の誤りを返す
		t.gate.close()
		return nil, fmt.Errorf("term: write: %w", err)
	}
	signal.Notify(t.winch, syscall.SIGWINCH, syscall.SIGTSTP, syscall.SIGCONT)
	chunks := make(chan []byte, 16)
	go t.read(chunks, cooked)
	go t.loop(chunks)
	return t, nil
}

// Input は、キー、貼り付け、リサイズ、フォーカスの通知のイベントを届いた順に送るチャネルを返す。
// 入力が終わる（in の読み取りの誤り、Close）と閉じる。
func (t *Terminal) Input() <-chan Event { return t.events }

// Size は、端末の現在の列数と行数を返す。取れなければ 80 列 24 行を返す。
func (t *Terminal) Size() (width, height int) {
	w, h, err := xterm.GetSize(t.outFd)
	if err != nil || w <= 0 || h <= 0 {
		return 80, 24
	}
	return w, h
}

// Draw は、画面 s を端末へ出す。前回の Draw から変わったセルだけを書く（Painter）。
// Restore の後と、端末を子プロセスへ渡している間（Release）は、何も書かずに nil を返す。
func (t *Terminal) Draw(s ui.Screen) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.screenOn() {
		return nil
	}
	t.buf.Reset()
	t.painter.Paint(&t.buf, s)
	if t.buf.Len() == 0 {
		return nil
	}
	if _, err := t.out.Write(t.buf.Bytes()); err != nil {
		// 書けた所が分からないので、次は全体を書き直す。
		t.painter.Invalidate()
		return fmt.Errorf("term: write: %w", err)
	}
	return nil
}

// SetClipboard は、text を OSC 52 の制御シーケンス（ESC ] 52 ; c ; <base64> BEL）で端末へ送り、
// ホストのクリップボードに入れる（FR-56）。端末の応答は待たず、端末が受け取ったかは分からない。
// 画面の出力と混ざらないよう、Draw と同じロックの中で書く。Restore の後、一時停止の間、端末を渡している間は何も書かずに nil を返す。
//
// req: FR-56
func (t *Terminal) SetClipboard(text string) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.screenOn() {
		return nil
	}
	if _, err := t.out.Write(osc52(text)); err != nil {
		// 書いた途中で止まったら、画面の差分の前提が崩れているかもしれないので、次は全体を書き直す。
		t.painter.Invalidate()
		return fmt.Errorf("term: write: %w", err)
	}
	return nil
}

// osc52 は、text をクリップボード（c）に入れる OSC 52 の制御シーケンスを返す。終端は BEL で、tmux と多くの端末が受け付ける。
func osc52(text string) []byte {
	const prefix, suffix = "\x1b]52;c;", "\a"
	out := make([]byte, 0, len(prefix)+base64.StdEncoding.EncodedLen(len(text))+len(suffix))
	out = append(out, prefix...)
	out = base64.StdEncoding.AppendEncode(out, []byte(text))
	return append(out, suffix...)
}

// Restore は、端末を Open の前の状態に戻す（代替画面から戻り、bracketed paste を止め、raw モードを解く）。
// 2 回目以降の呼び出しは何もせず nil を返す。戻した後の Draw は何も書かない。
func (t *Terminal) Restore() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.restored {
		return nil
	}
	t.restored = true
	if t.suspended || t.away {
		return nil // 一時停止のときか、子プロセスへ渡したときに戻してある
	}
	_, werr := t.out.WriteString(seqLeave)
	rerr := xterm.Restore(t.inFd, t.state)
	if rerr != nil {
		return fmt.Errorf("term: restore: %w", rerr)
	}
	if werr != nil {
		return fmt.Errorf("term: write: %w", werr)
	}
	return nil
}

// suspend は、一時停止（SIGTSTP）の前に、端末を Open の前の状態に戻す。Restore と違い、resume で入り直せる。
// 端末を子プロセスへ渡している間（Release の後）は、端末に触らない（子プロセスと一緒に止まるだけにする）。
// 端末を戻したかを返す。
func (t *Terminal) suspend() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.restored || t.suspended || t.away {
		return false
	}
	t.suspended = true
	_, _ = t.out.WriteString(seqLeave) // 書けなくても止まる
	_ = xterm.Restore(t.inFd, t.state) // 戻せなくても止まる
	return true
}

// resume は、一時停止からの再開（SIGCONT）で、raw モードと代替画面に入り直し、次の Draw で全体を書き直させる。
// suspend を通らない停止（外からの SIGSTOP）の後も、シェルが端末の設定を変えているかもしれないので入り直す。
// 端末を子プロセスへ渡している間は、何もしない。代替画面に入る前の問いの間（noScreen）は、raw モードにだけ戻す。
func (t *Terminal) resume() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.restored || t.away {
		return
	}
	t.suspended = false
	_, _ = xterm.MakeRaw(t.inFd) // 入り直せなくても、描き直しは試みる
	if t.noScreen {
		return
	}
	_, _ = t.out.WriteString(seqEnter) // 同上
	t.painter.Invalidate()
}

// RestoreOnPanic は、goroutine の始めに defer で呼ぶ（defer t.RestoreOnPanic()）。
// その goroutine が panic したら、端末を戻してから同じ値で panic を続ける（基本設計 8 章）。
// Go の panic は他の goroutine の recover で捕まえられないので、端末を使う間に動く goroutine はそれぞれこれを置く。
// panic していなければ何もしない。
func (t *Terminal) RestoreOnPanic() {
	if p := recover(); p != nil {
		_ = t.Restore() // panic を続けるので、戻す誤りは捨てる
		panic(p)
	}
}

// Close は、入力の読み取りとリサイズの監視を止め、Input のチャネルを閉じる。端末は戻さない（Restore を先に呼ぶ）。
// 読み取りの goroutine は in を poll(2) で待っているので、起こして終わらせる（readGate）。
func (t *Terminal) Close() error {
	t.closeOnce.Do(func() {
		signal.Stop(t.winch)
		close(t.stop)
		t.gate.stop()
		// 読み取りの途中の Read を戻す。期限を付けられないファイルでは誤りになるが、そのときは待たない。
		_ = t.in.SetReadDeadline(time.Now()) // 戻せなくても Close は続ける
	})
	return nil
}

// Finish は、端末に届いている入力を読み終え、解読したイベントをすべて Input へ送ってから、Input のチャネルを閉じさせる。待たずに戻る。
// Close と違い、読んだが送っていない入力を捨てない。端末を子プロセスへ渡している間（Release の後）は、取り戻すまで終わらない。
// 使い終えたら、この後も Close を呼ぶ。
func (t *Terminal) Finish() { t.gate.finish() }

// fdOf は、f のファイル記述子を返す。
// os.File.Fd は、ファイルを blocking のモードにして SetReadDeadline を効かなくするので、使わない（Close が読み取りを戻せなくなる）。
func fdOf(f *os.File) (int, error) {
	rc, err := f.SyscallConn()
	if err != nil {
		return 0, fmt.Errorf("term: %w", err)
	}
	var fd int
	if err := rc.Control(func(p uintptr) { fd = int(p) }); err != nil {
		return 0, fmt.Errorf("term: %w", err)
	}
	return fd, nil
}

// read は、in を読み、読んだバイト列を chunks へ送る。読み取りが誤りで終わると chunks を閉じる。
// 読む前に、in が読めるようになるのを poll(2) で待つ（readGate.wait）。端末を子プロセスへ渡している間は、そこで止まる。
// 初めの cooked バイトは、raw モードにした時点で既に届いていた入力なので、LF を CR に戻す（Options.CookedEnter）。
func (t *Terminal) read(chunks chan<- []byte, cooked int) {
	defer close(t.readerDone)
	defer close(chunks)
	defer t.gate.exited()
	defer t.RestoreOnPanic()
	buf := make([]byte, 4096)
	for {
		if !t.gate.wait(t.inFd) {
			return
		}
		n, err := t.in.Read(buf)
		if isAgain(err) {
			continue // poll の後に別の読み手が読んだ（起きない想定）か、偽の目覚め
		}
		if n > 0 {
			chunk := append([]byte(nil), buf[:n]...)
			if head := min(cooked, n); head > 0 {
				copy(chunk, bytes.ReplaceAll(chunk[:head], []byte("\n"), []byte("\r")))
				cooked -= head
			}
			select {
			case chunks <- chunk:
			case <-t.stop:
				return
			}
		}
		if err != nil {
			return
		}
	}
}

// SetRawInput は、on なら、以後に端末から読んだバイト列を解読せずに、そのまま Event.Raw のイベントとして送る（#517）。
// off なら解読に戻す。切り替えた時点で解読を保留していたバイト（ESC で始まる列の途中）は、生の入力の先頭として送る。
// 貼り付けの途中で切り替えたら、それまでに読んだ貼り付けの中身は捨て、残りを生のバイトとして送る。
// 端末の大きさの変化（Resize）は、生の入力の間もイベントとして送る。どの goroutine から呼んでもよく、待たない。
// 生の入力の間に届いたマウスの報告（SGR の形）は送らずに捨てる（mouseStripper。下の端末の座標の報告を中継の先へ届けない）。
// フォーカスの通知（CSI I と CSI O）も生のバイトから除き、Event.Focus のイベントで送る（FR-415。中継の先のコマンドは通知を求めていない）。
// ESC [ < まで読めて途中で切れた報告だけ、続きを Options.EscTimeout だけ待ち、届かなければそのまま送る。
// ほかのバイト（<Esc> の単独を含む）は待たずに送る。
func (t *Terminal) SetRawInput(on bool) {
	select {
	case t.rawMode <- on:
	case <-t.stop:
	}
}

// loop は、読んだバイト列を解読してキーのイベントにし、SIGWINCH をリサイズのイベントにして、events へ送る。
// ESC で始まる列の続きを EscTimeout だけ待ち、届かなければ保留を確定させる。
// SetRawInput(true) の間は、読んだバイト列を解読せずに Event.Raw で送る。
func (t *Terminal) loop(chunks <-chan []byte) {
	defer close(t.events)
	defer close(t.loopDone)
	defer t.RestoreOnPanic()
	var dec Decoder
	var strip mouseStripper
	raw := false
	// emitRaw は、生の入力 b があれば送る。Close で止められたら false を返す。
	emitRaw := func(b []byte) bool {
		return len(b) == 0 || t.emit(Event{Raw: string(b)})
	}
	// emitStripped は、生の入力 b からマウスの報告とフォーカスの通知を除いて送り、除いたフォーカスの通知を Event.Focus で送る。
	// Close で止められたら false を返す。
	emitStripped := func(b []byte) bool {
		out, focus := strip.feed(b)
		if !emitRaw(out) {
			return false
		}
		for _, f := range focus {
			if !t.emit(Event{Focus: true, Focused: f}) {
				return false
			}
		}
		return true
	}
	timer := time.NewTimer(time.Hour)
	timer.Stop()
	var timeout <-chan time.Time
	for {
		var ds []Decoded
		select {
		case <-t.stop:
			return
		case on := <-t.rawMode:
			if on == raw {
				continue
			}
			raw = on
			timer.Stop()
			timeout = nil
			if !raw {
				// マウスの報告の途中かもしれないと保留したバイトは、解読へ回す。
				ds = dec.Feed(strip.flush())
				break
			}
			b := dec.TakePending()
			// 貼り付けの途中なら、読んだ所までの中身は捨てて、解読の状態を初めに戻す（生の入力から戻ったときに、貼り付けの続きと読まない）。
			dec = Decoder{}
			if !emitStripped(b) {
				return
			}
			if strip.hasPending() {
				timer.Reset(t.opts.EscTimeout)
				timeout = timer.C
			}
			continue
		case b, ok := <-chunks:
			if !ok {
				if raw {
					emitRaw(strip.flush())
					return
				}
				ds = dec.Flush()
				t.send(ds)
				return
			}
			if raw {
				// マウスの報告とフォーカスの通知は除く（mouseStripper）。報告の途中で切れていれば、続きを EscTimeout だけ待つ。
				if !emitStripped(b) {
					return
				}
				if strip.hasPending() {
					timer.Reset(t.opts.EscTimeout)
					timeout = timer.C
				} else {
					timer.Stop()
					timeout = nil
				}
				continue
			}
			ds = dec.Feed(b)
		case <-timeout:
			if raw {
				timeout = nil
				if !emitRaw(strip.flush()) {
					return
				}
				continue
			}
			ds = dec.Flush()
		case sig := <-t.winch:
			switch sig {
			case syscall.SIGTSTP:
				// 端末を子プロセスへ渡している間（:! の中の <C-z>）に、本体のプロセスグループが孤立している（親にジョブ制御が無い。
				// シェルを通さずに起動した）なら止まらない。カーネルは、孤立したプロセスグループへの端末の SIGTSTP を、既定の扱いの子プロセスには
				// 止めずに捨てる。本体は SIGTSTP を受け取って自分で止まるので、同じ判断をしないと、子プロセスは続くのに本体だけが、
				// 再開させるものがいないまま止まる（PR #234 の再レビュー 4）。渡していないとき（外からの kill -TSTP）の扱いは変えない。
				if t.HandedOver() && orphanedPgrp() {
					continue
				}
				// 端末を戻してから自分を止める。SIGSTOP は捕まえられないので、そのまま止まる。
				// 再開（SIGCONT）は、このチャネルへ届いてから resume する。
				t.suspend()
				_ = syscall.Kill(os.Getpid(), syscall.SIGSTOP) // 止まれなければ、そのまま続ける
				continue
			case syscall.SIGCONT:
				t.resume()
				select {
				case t.resumed <- struct{}{}:
				default:
				}
			}
			// 大きさの変化と再開の後は、リサイズのイベントでエディタに描き直させる。
			w, h := t.Size()
			if !t.emit(Event{Resize: true, Width: w, Height: h}) {
				return
			}
			continue // 保留の時間切れの待ちは、そのまま続ける
		}
		if !t.send(ds) {
			return
		}
		if dec.Pending() {
			timer.Reset(t.opts.EscTimeout)
			timeout = timer.C
		} else {
			timer.Stop()
			timeout = nil
		}
	}
}

// send は、解読したキーと貼り付けを events へ送る。Close で止められたら false を返す。
// マウスのボタンを押したことのキーには、何回目のクリックかを付ける（clickCounter）。
func (t *Terminal) send(ds []Decoded) bool {
	for _, d := range ds {
		d = t.clicks.count(d, time.Now())
		if !t.emit(Event{Key: d.Key, Paste: d.Paste, MouseRow: d.MouseRow, MouseCol: d.MouseCol, Focus: d.Focus, Focused: d.Focused}) {
			return false
		}
	}
	return true
}

func (t *Terminal) emit(ev Event) bool {
	select {
	case t.events <- ev:
		return true
	case <-t.stop:
		return false
	}
}
