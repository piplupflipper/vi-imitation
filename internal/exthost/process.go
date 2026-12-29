package exthost

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/rpc"
)

// 異常の理由（基本設計 5.2）。StateChange.Err と記録に使う。
var (
	errInitTimeout = errors.New("exthost: initialize timed out")
	errPingTimeout = errors.New("exthost: ping timed out")
	errExited      = errors.New("exthost: extension process exited")
	errConnClosed  = errors.New("exthost: connection closed")
	// errStopped は、[Host.Disable]、[Host.Reload]、[Host.Restart] で止めたことを表す。異常ではないので、連続の失敗に数えない。
	errStopped = errors.New("exthost: extension stopped")
	// errManifestCheck は、期限までに宣言ファイルを確かめられなかったことを表す（[Config.CheckManifest]）。
	errManifestCheck = errors.New("exthost: cannot check the manifest")
)

// stderrDrainTimeout は、子プロセスを終わらせた後に、標準エラー出力の残りを読み切るのを待つ上限である。
// プロセスグループの外へ抜けた孫プロセスがパイプを持ち続けても、記録の goroutine が残らないようにする。
const stderrDrainTimeout = time.Second

// maxStderrLine は、標準エラー出力の 1 行として記録する上限のバイト数である。超えた分は次の行として記録する。
const maxStderrLine = 64 << 10

// run は、拡張機能のプロセスを 1 回起動した単位である。再起動すると新しい run を作る。
// conn と runningSince は Host.mu が守る。
type run struct {
	conn *rpc.Conn
	// runningSince は、稼働中になった時刻である。稼働中になる前はゼロ値。
	runningSince time.Time
	// queued は、このプロセスから届き、まだイベントループへ渡していないイベントの数である。
	queued int
	// shuttingDown は、shutdown を送ったかどうかである。true の後に届いたリクエストは、イベントループへ渡さずに失敗を応答する。
	shuttingDown bool

	failOnce sync.Once
	failErr  error
	// failed は、通信の goroutine が異常を見つけたときに閉じる（イベントの列の上限の超過など）。
	failed chan struct{}
}

func newRun() *run {
	return &run{failed: make(chan struct{})}
}

// fail は、プロセスを異常と判断したことを、監視の goroutine へ知らせる。最初の理由だけを残す。
func (r *run) fail(err error) {
	r.failOnce.Do(func() {
		r.failErr = err
		close(r.failed)
	})
}

// supervise は、拡張機能のプロセスを起動して監視し、異常で終わったら待ち時間の後に再起動する。
// 連続の失敗が上限に達するか、宣言ファイルが変わったので起動しないか（[ErrManifestChanged]）、
// stop が閉じるか（[Host.Disable]、[Host.Reload]、[Host.Restart]）、Host が閉じると戻る（基本設計 5.2、図 4）。
// stop で止めたときは、プロセスが終わってから、指示の移り先へ移す（stoppedLocked）。起動し直すなら、次のプロセスの supervise を起動して戻る。
//
// req: NFR-03
func (h *Host) supervise(e *extension, r *run, stop <-chan struct{}) {
	defer h.wg.Done()
	defer h.recoverPanic()
	id := e.spec.Manifest.ID
	for {
		err := h.runOnce(e, r, stop)
		if h.ctx.Err() != nil {
			return
		}

		h.mu.Lock()
		// 利用者の指示の後なら、プロセスがどの理由で終わっても、異常に数えずに指示の移り先へ移す。
		if errors.Is(err, errStopped) || e.stopping {
			e.run = nil
			// 止めている間に届き、まだ渡していないイベントは捨てる（Close と同じ扱い）。
			h.purgeLocked(r)
			h.stoppedLocked(e)
			h.mu.Unlock()
			return
		}
		if errors.Is(err, ErrManifestChanged) {
			// 待っても戻らないので、失敗に数えず、再起動待ちを経ずに無効へ移る。無効の間は、起動の契機で起動せず、同じ知らせを繰り返さない。
			e.run = nil
			h.purgeLocked(r)
			h.dropPendingLocked(e)
			h.setStateLocked(e, StateDisabled, err)
			h.mu.Unlock()
			return
		}
		if !r.runningSince.IsZero() && time.Since(r.runningSince) >= h.cfg.ResetAfter {
			e.failures = 0
		}
		e.failures++
		e.run = nil
		h.purgeLocked(r)
		// 図 4 のとおり、異常ではいったん再起動待ちへ移り、連続の失敗が上限に達していれば待たずに無効へ移る。
		h.setStateLocked(e, StateRestartWait, err)
		if e.failures >= h.cfg.MaxFailures {
			// 動いている間に宣言ファイルが変わっていれば、Restart でも戻らないので、そのことを無効の理由にする。
			h.mu.Unlock()
			changed := h.checkManifest(e, stop)
			h.mu.Lock()
			defer h.mu.Unlock()
			switch {
			case h.closing:
			case e.stopping:
				h.stoppedLocked(e)
			case errors.Is(changed, ErrManifestChanged):
				h.dropPendingLocked(e)
				h.setStateLocked(e, StateDisabled, changed)
			default:
				h.dropPendingLocked(e)
				h.setStateLocked(e, StateDisabled, fmt.Errorf("%w (%d consecutive failures)", err, e.failures))
			}
			return
		}
		failures := e.failures
		delay := h.restartDelay(failures)
		h.mu.Unlock()

		h.log.Info("extension restart scheduled", "extension", id, "delay", delay, "failures", failures)
		t := time.NewTimer(delay)
		select {
		case <-t.C:
		case <-h.ctx.Done():
			t.Stop()
			return
		case <-stop:
			t.Stop()
			h.mu.Lock()
			if !h.closing {
				h.stoppedLocked(e)
			}
			h.mu.Unlock()
			return
		}

		h.mu.Lock()
		// 起動の契機 socket の拡張機能は、再起動待ちのまま次の接続を待ってから起動する（基本設計 6.2）。
		// 待ち時間か接続の待ちが終わってからロックを取るまでの間に、利用者の指示で止められていることもある（e.stopping）。
		if !h.waitConnectionLocked(e, stop) || e.stopping {
			if !h.closing {
				h.stoppedLocked(e)
			}
			h.mu.Unlock()
			return
		}
		if h.closing {
			h.mu.Unlock()
			return
		}
		r = newRun()
		e.run = r
		h.setStateLocked(e, StateStarting, nil)
		h.mu.Unlock()
	}
}

// restartDelay は、連続の失敗が failures 回のときの再起動の待ち時間を返す。
func (h *Host) restartDelay(failures int) time.Duration {
	d := h.cfg.RestartDelay
	for i := 1; i < failures && d < h.cfg.MaxRestartDelay; i++ {
		d *= 2
	}
	return min(d, h.cfg.MaxRestartDelay)
}

// runOnce は、子プロセスを 1 回起動し、初期化し、異常が起きるまで監視する。
// 戻る前にプロセスを終わらせ、接続を閉じる。返す値は終わらせた理由である。
//
// Host が閉じたとき（[ErrClosed]）と stop が閉じたとき（errStopped）は、正常な終了として [Host.terminate] の手順で止める。
// 異常（5.2 の条件）のときは、プロセスグループごとすぐに SIGKILL を送る。
// 異常な拡張機能は shutdown を処理できないことが多く、待つと再起動が遅れるためである。
//
// 宣言ファイルが変わっていれば（checkManifest）、起動せずに [ErrManifestChanged] を返す。期限までに確かめられないときも、起動せずに異常とする。
// すべての起動（起動の契機、問い合わせ、異常の後の再起動、[Host.Reload]、[Host.Restart]）がここへ来るので、起動の前に確かめるのはここだけである。
// 確かめてから実行ファイルを起動するまでの間に入れ替わることがあるので、起動した直後にもう一度確かめ、変わっていれば
// initialize を送らずに SIGKILL で終わらせる。:ext sync（internal/extmgr）は、宣言ファイルと実行ファイルをディレクトリごと入れ替えるので、
// 入れ替えた後の実行ファイルを起動したことは、2 回目の確かめで見つかる。
//
// 次の隙間が残る。どちらも、本体が入れ替えの全体を止めない限り無くせない。
//
//   - 2 回目の確かめで見つけたときは、新しい実行ファイルが、終わらせるまでの短い間だけ動く
//   - 手でファイルを 1 つずつ替えたときは、宣言ファイルより先に替えた実行ファイルを起動しうる
//     （2 回目の確かめの前後に、もう一度入れ替わったときも同じである）
//
// req: FR-524
func (h *Host) runOnce(e *extension, r *run, stop <-chan struct{}) (err error) {
	id := e.spec.Manifest.ID
	if err = h.checkManifest(e, stop); err != nil {
		return err
	}
	listener, conns, ok := h.takeSocketFiles(e)
	if !ok {
		return errStopped
	}
	var extra []*os.File
	if listener != nil {
		extra = append([]*os.File{listener}, conns...)
	}
	p, err := startProcess(e.spec.command(), e.spec.Manifest.Args, e.spec.Dir, h.cfg.Env, extra, memoryLimitBytes(h.cfg.MemoryLimitMB))
	// 受け付けた接続は子プロセスへ複製したので、本体の側は閉じる。起動に失敗したときは接続が失われ、中継コマンドは終わる。
	for _, f := range conns {
		_ = f.Close()
	}
	if err != nil {
		return err
	}
	stderrDone := make(chan struct{})
	go func() {
		defer close(stderrDone)
		defer h.recoverPanic()
		h.logStderr(id, p.stderr)
	}()

	conn := rpc.NewConn(p.stdout, p.stdin, h.handler(e, r), h.rpcOptions()...)
	h.mu.Lock()
	r.conn = conn
	h.mu.Unlock()

	defer func() {
		if errors.Is(err, ErrClosed) || errors.Is(err, errStopped) {
			h.terminate(id, r, p)
		}
		p.kill()
		_ = conn.Close()
		<-p.exited
		t := time.NewTimer(stderrDrainTimeout)
		select {
		case <-stderrDone:
		case <-t.C:
		}
		t.Stop()
		_ = p.stderr.Close()
		<-stderrDone
	}()

	if err := h.checkManifest(e, stop); err != nil {
		return err
	}
	if err := h.initialize(e, r, p, stop); err != nil {
		return err
	}
	return h.monitor(r, p, stop)
}

// checkManifest は、拡張機能 e の宣言ファイルが、本体が読んだときから変わっていないことを確かめる（[Config.CheckManifest]）。
// 変わっていれば [ErrManifestChanged]、[Config.InitTimeout] までに確かめられなければ errManifestCheck を包んだ誤りを返す。
// 待つ間に Host が閉じたら [ErrClosed]、stop が閉じたら errStopped を返す。
// ファイルの読み取りを待つので、Host.mu を持たずに、イベントループの外で呼ぶ。
//
// req: FR-524
func (h *Host) checkManifest(e *extension, stop <-chan struct{}) error {
	if h.cfg.CheckManifest == nil {
		return nil
	}
	ctx, cancel := context.WithTimeoutCause(h.ctx, h.cfg.InitTimeout, fmt.Errorf("timed out after %s", h.cfg.InitTimeout))
	defer cancel()
	go func() {
		defer h.recoverPanic()
		select {
		case <-stop:
			cancel()
		case <-ctx.Done():
		}
	}()
	err := h.cfg.CheckManifest(ctx, &e.spec)
	if err == nil || errors.Is(err, ErrManifestChanged) {
		return err
	}
	if h.ctx.Err() != nil {
		return ErrClosed
	}
	select {
	case <-stop:
		return errStopped
	default:
	}
	if ctx.Err() != nil {
		err = context.Cause(ctx)
	}
	return fmt.Errorf("%w: %w", errManifestCheck, err)
}

// terminate は、拡張機能のプロセスを正常に止める（基本設計 5.2）。
// shutdown を送り、[Config.ShutdownTimeout] までに終わらなければプロセスグループへ SIGTERM を送り、
// さらに [Config.TerminateTimeout] まで待つ。それでも終わらなければ、呼び出し側が SIGKILL を送る。
// [Host.CloseContext] の ctx が終わったら（h.force）、期限を待たずに戻り、呼び出し側が SIGKILL を送る。
// プロセスが既に終わっていれば何もしない。
func (h *Host) terminate(id string, r *run, p *process) {
	// wait は、プロセスが d の間に終わったら 0、期限を過ぎたら 1、h.force が閉じたら 2 を返す。
	const (
		exited = iota
		timedOut
		forced
	)
	wait := func(d time.Duration) int {
		t := time.NewTimer(d)
		defer t.Stop()
		select {
		case <-p.exited:
			return exited
		case <-t.C:
			return timedOut
		case <-h.force:
			return forced
		}
	}
	select {
	case <-p.exited:
		return
	default:
	}
	h.mu.Lock()
	r.shuttingDown = true
	conn := r.conn
	h.mu.Unlock()
	if err := conn.Notify(ext.MethodShutdown, ext.ShutdownParams{}); err != nil {
		h.log.Warn("extension shutdown not sent", "extension", id, "error", err)
	} else {
		switch wait(h.cfg.ShutdownTimeout) {
		case exited:
			return
		case forced:
			h.log.Warn("host close cancelled; sending SIGKILL", "extension", id)
			return
		}
		h.log.Warn("extension did not exit after shutdown; sending SIGTERM", "extension", id, "timeout", h.cfg.ShutdownTimeout)
	}
	p.signal(syscall.SIGTERM)
	switch wait(h.cfg.TerminateTimeout) {
	case exited:
	case forced:
		h.log.Warn("host close cancelled; sending SIGKILL", "extension", id)
	default:
		h.log.Warn("extension did not exit after SIGTERM; sending SIGKILL", "extension", id, "timeout", h.cfg.TerminateTimeout)
	}
}

// initialize は、initialize を送って応答を待ち、届いたら稼働中にして、開いているバッファの全文を送る。
func (h *Host) initialize(e *extension, r *run, p *process, stop <-chan struct{}) error {
	f, err := r.conn.Go(ext.MethodInitialize, ext.InitializeParams{
		APIVersion: ext.APIVersion, Settings: e.spec.Settings, NoBufferSync: !e.syncsBuffers(),
	})
	if err != nil {
		return fmt.Errorf("%w: %w", errConnClosed, err)
	}
	t := newDeadline(h.cfg.InitTimeout)
	defer t.stop()
	for ready := false; !ready; {
		select {
		case <-f.Ready():
			ready = true
		case <-t.tick.C:
			if t.expired(time.Now()) {
				_ = f.Cancel()
				return fmt.Errorf("%w after %s", errInitTimeout, h.cfg.InitTimeout)
			}
		case <-p.exited:
			return p.exitError()
		case <-r.conn.Done():
			return connEnded(r, p)
		case <-r.failed:
			return r.failErr
		case <-h.ctx.Done():
			return ErrClosed
		case <-stop:
			return errStopped
		}
	}
	var res ext.InitializeResult
	if err := f.Result(&res); err != nil {
		var rpcErr *rpc.Error
		if errors.As(err, &rpcErr) {
			return fmt.Errorf("exthost: initialize failed: %w", err)
		}
		return fmt.Errorf("%w: %w", errConnClosed, err)
	}
	id := e.spec.Manifest.ID
	if res.APIVersion != ext.APIVersion {
		// 食い違っても、記録して稼働を続ける（食い違った場合の扱いの全体は未決。要件定義 7 章）。応答の値は Host.APIVersion で返し、
		// イベントループは、古い拡張機能が返せない項目（ext.BufferWillSaveResult の Formatted）の扱いだけを、この値で変える。
		h.log.Warn("extension api version differs", "extension", id, "host", ext.APIVersion, "extension_api", res.APIVersion)
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closing {
		return ErrClosed
	}
	if e.stopping {
		// 初期化の応答を待つ間に Disable された。停止中から稼働中へ戻さない。
		return errStopped
	}
	r.runningSince = time.Now()
	e.apiVersion = res.APIVersion
	h.setStateLocked(e, StateRunning, nil)
	// 稼働中になった拡張機能（再起動したものを含む）へ、開いているバッファの全文を送る。
	// 送らないバッファ（不正な UTF-8 を含むもの、大きすぎるもの。#385）は送らない。
	// 大きすぎる全文を送ると、拡張機能は読めずに終わり、起動し直すたびに同じ全文で終わって無効になる。
	for _, d := range h.sortedDocsLocked() {
		if !d.withheld() && e.syncsBuffers() {
			h.notifyLocked(id, r, ext.MethodBufferOpen, d.openParams())
		}
	}
	return nil
}

// monitor は、稼働中のプロセスへ定期的に ping を送り、異常を見つけたら理由を返す。
func (h *Host) monitor(r *run, p *process, stop <-chan struct{}) error {
	tick := time.NewTicker(h.cfg.PingInterval)
	defer tick.Stop()
	for {
		select {
		case <-tick.C:
			if err := h.ping(r, p, stop); err != nil {
				return err
			}
		case <-p.exited:
			return p.exitError()
		case <-r.conn.Done():
			return connEnded(r, p)
		case <-r.failed:
			return r.failErr
		case <-h.ctx.Done():
			return ErrClosed
		case <-stop:
			return errStopped
		}
	}
}

// ping は、生存確認を 1 回行う。応答が期限までに届かなければ誤りを返す。
// 拡張機能が ping に誤りで応答しても、応答したので生きているとみなす。
func (h *Host) ping(r *run, p *process, stop <-chan struct{}) error {
	f, err := r.conn.Go(ext.MethodPing, ext.PingParams{})
	if err != nil {
		return fmt.Errorf("%w: %w", errConnClosed, err)
	}
	t := newDeadline(h.cfg.PingTimeout)
	defer t.stop()
	for {
		select {
		case <-f.Ready():
			if err := f.Result(nil); err != nil && errors.Is(err, rpc.ErrClosed) {
				return fmt.Errorf("%w: %w", errConnClosed, err)
			}
			return nil
		case <-t.tick.C:
			if t.expired(time.Now()) {
				_ = f.Cancel()
				return fmt.Errorf("%w after %s", errPingTimeout, h.cfg.PingTimeout)
			}
		case <-p.exited:
			return p.exitError()
		case <-r.conn.Done():
			return connEnded(r, p)
		case <-r.failed:
			return r.failErr
		case <-h.ctx.Done():
			return ErrClosed
		case <-stop:
			return errStopped
		}
	}
}

// logStderr は、拡張機能の標準エラー出力を 1 行ずつ記録する。読み取りが終わるまで戻らない。
func (h *Host) logStderr(id string, r io.Reader) {
	br := bufio.NewReaderSize(r, maxStderrLine)
	for {
		line, err := br.ReadSlice('\n')
		if len(line) > 0 {
			if line[len(line)-1] == '\n' {
				line = line[:len(line)-1]
			}
			h.log.Info("extension stderr", "extension", id, "line", string(line))
		}
		if err != nil && !errors.Is(err, bufio.ErrBufferFull) {
			return
		}
	}
}

// process は、起動した子プロセスと、本体の側のパイプの端である。
type process struct {
	cmd    *exec.Cmd
	stdin  *os.File
	stdout *os.File
	stderr *os.File
	// exited は、子プロセスが終わり、cmd.Wait が戻ると閉じる。waitErr はその後に読む。
	exited  chan struct{}
	waitErr error
}

// startProcess は、path の実行ファイルを、引数 args で、新しいプロセスグループの子プロセスとして起動する。
// 標準入出力は os.Pipe でつなぎ、子の側の端は起動後に閉じる。
// dir（宣言ファイルのディレクトリ。空でもよい）は、絶対パスにして環境変数 ext.EnvExtensionDir で渡す。
// env（"名前=値" の列。[Config.Env]）は、本体の環境の後、ext.EnvExtensionDir の前に足す。
// extra は、子プロセスへファイル記述子 ext.SocketFDStart から引き継ぐファイルで、その数を ext.EnvSocketFDs で渡す（基本設計 6.2）。
// extra が無ければ ext.EnvSocketFDs を空の値にする。
// memLimit が 0 でなければ、起動した直後の子プロセスへ prlimit で RLIMIT_AS を memLimit バイトに掛ける（FR-20。[Config.MemoryLimitMB]）。
// 掛けられなければ、子プロセスのグループを強制終了して誤りを返す（上限の無いまま動かさない）。
func startProcess(path string, args []string, dir string, env []string, extra []*os.File, memLimit uint64) (p *process, err error) {
	var opened []*os.File
	defer func() {
		if err != nil {
			for _, f := range opened {
				_ = f.Close()
			}
		}
	}()
	pipe := func() (r, w *os.File, err error) {
		r, w, err = os.Pipe()
		if err == nil {
			opened = append(opened, r, w)
		}
		return r, w, err
	}
	inR, inW, err := pipe()
	if err != nil {
		return nil, err
	}
	outR, outW, err := pipe()
	if err != nil {
		return nil, err
	}
	errR, errW, err := pipe()
	if err != nil {
		return nil, err
	}

	cmd := exec.Command(path, args...) //nolint:gosec // 宣言ファイルに書かれた実行ファイルと引数を起動するのが、このパッケージの役目である。
	// 作業ディレクトリは本体のものを引き継ぎ、宣言ファイルのディレクトリは環境変数で渡す（基本設計 5.1）。
	// 本体の環境に同じ名前の変数があっても、後に足した値が使われる（os/exec は重複した名前の最後の値を使う）。
	if dir != "" {
		if abs, err := filepath.Abs(dir); err == nil {
			dir = abs
		}
	}
	cmd.Env = append(append(os.Environ(), env...), ext.EnvExtensionDir+"="+dir, socketEnv(len(extra)))
	cmd.ExtraFiles = extra
	cmd.Stdin = inR
	cmd.Stdout = outW
	cmd.Stderr = errW
	// 孫プロセスまでまとめて強制終了できるように、子プロセスを新しいプロセスグループの先頭にする。
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("exthost: start %s: %w", path, err)
	}
	_ = inR.Close()
	_ = outW.Close()
	_ = errW.Close()
	// 子プロセスの回収（cmd.Wait）より前に掛けるので、pid は他のプロセスに使い回されていない。
	// 子プロセスが既に終わっていても、回収するまではゾンビとして残り、prlimit は成功する。
	if memLimit > 0 {
		if err := limitAddressSpace(cmd.Process.Pid, memLimit); err != nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			_ = cmd.Wait()
			return nil, fmt.Errorf("exthost: set RLIMIT_AS of %s: %w", path, err)
		}
	}

	p = &process{cmd: cmd, stdin: inW, stdout: outR, stderr: errR, exited: make(chan struct{})}
	go func() {
		p.waitErr = cmd.Wait()
		close(p.exited)
	}()
	return p, nil
}

// kill は、子プロセスのプロセスグループ全体に SIGKILL を送る（基本設計 5.2 の強制終了）。
// 子プロセスが終わった後でも、同じグループに残った孫プロセスを終わらせる。
// 孫プロセスがパイプを持ち続けると、子を終わらせても接続が閉じないためである。
func (p *process) kill() {
	p.signal(syscall.SIGKILL)
}

// signal は、子プロセスのプロセスグループ全体に sig を送る。グループへ送れなければ子プロセスだけに送る。
func (p *process) signal(sig syscall.Signal) {
	pid := p.cmd.Process.Pid
	if err := syscall.Kill(-pid, sig); err != nil {
		_ = p.cmd.Process.Signal(sig)
	}
}

// exitWaitAfterEOF は、接続が閉じた後に、子プロセスの終了を待つ上限である。
// 子プロセスが終わると、終了コードより先に標準出力の EOF が届くことが多いので、異常の理由を終了コードにするために少し待つ。
const exitWaitAfterEOF = 200 * time.Millisecond

// connEnded は、接続が閉じたときの異常の理由を返す。子プロセスがすぐに終われば、その終了の理由にする。
func connEnded(r *run, p *process) error {
	t := time.NewTimer(exitWaitAfterEOF)
	defer t.Stop()
	select {
	case <-p.exited:
		return fmt.Errorf("%w (%w)", p.exitError(), r.conn.Err())
	case <-t.C:
		return fmt.Errorf("%w: %w", errConnClosed, r.conn.Err())
	}
}

// exitError は、子プロセスが終わったことを表す誤りを返す。exited が閉じた後に呼ぶ。
func (p *process) exitError() error {
	if p.waitErr != nil {
		return fmt.Errorf("%w: %w", errExited, p.waitErr)
	}
	return fmt.Errorf("%w: exit status 0", errExited)
}
