package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/ext/expand"
	"github.com/piplupflipper/vi-imitation/ext/server"
)

// clientAddrPlaceholder は、デバッグアダプターの起動の方法の中で、拡張機能が待ち受けるソケットのアドレスに置き換える変数である
// （つなぎ方 clientSocket。transport.go）。
//
// delve の dlv dap は TCP かソケットでしか DAP を話さず、--client-addr で指定したアドレスへ自分から接続する
// （https://github.com/go-delve/delve/blob/master/Documentation/usage/dlv_dap.md）。
// アドレスは "unix:" に続けてソケットのパスを書く形で、dlv の --client-addr の書き方に合わせる。
const clientAddrPlaceholder = "${clientAddr}"

// session は、1 つのデバッグのセッションである。デバッグアダプターとの DAP の接続と、拡張機能が起動したならその子プロセスを持つ。
//
// 拡張機能はセッションを同時に複数持てる（FR-285）。最上位のセッションは debug.continue などで始め、
// 子のセッションは、アダプターからの逆向きの request の startDebugging で始める（startChild）。
// 子のセッションは親の下に置き（parent と children）、親を終えるときは、子を先に終える（stop と run の stopChildren）。
//
// 開始の手順（run）は DAP の仕様の Overview の Launch Sequencing に従う。
// initialize の response を受け取った後に launch か attach を送り、initialized の event を待って、
// ブレークポイントを setBreakpoints で送り、configurationDone を送ってから launch か attach の response を待つ。
// デバッグアダプターは configurationDone の response の後に launch に応答してよい（同 Overview）ので、
// launch の response を待ってから設定を送ると詰まる。
//
// 終え方（stop）は、endAs と、アダプターを拡張機能が起動したか（cmd が nil でないか）で分ける（FR-284。基本設計 6.4 の「終了と切断」）。
//
// 止まっているか、選んでいるスレッドとフレーム、実行位置、setBreakpoints を送り始めたかは、セッションごとに持ち、debugger.mu で守る。
type session struct {
	d *debugger
	// id は、拡張機能のプロセスの中でセッションを区別する番号である（1 から）。addSessionLocked が振り、以後は変えない。
	id int
	// parent は、子のセッションの親である。最上位のセッションでは nil。作った後は変えない。
	parent *session
	// spec は、このセッションの構成とアダプターの起動の方法である。書き換えない。
	spec *runSpec
	// procMu は、proc と released を守る。serverPort でポートを選び直すとき（transport.go の respawn）に、proc を替えるためである。
	// 持っている間に取ってよい mutex は、adapterProc.mu だけである（releaseProc）。取る順序は procMu が先で、adapterProc.mu を
	// 持っている間に procMu を取らない。プロセスや接続の終わりなどは、持っている間に待たない。
	procMu sync.Mutex
	// proc は、アダプターの子プロセス（拡張機能が起動したもの）か、既に動いているアダプターへの接続の終わりである。nil にしない。
	// serverPort の子のセッションは、親と同じ proc を使う（adapterProc の users）。
	proc *adapterProc
	// released は、このセッションが使い手から抜けた（killWithin と stopServerPortAdapter）プロセスである。抜けていなければ nil。
	// 抜けた後に起動し直すと proc と違う値になり、起動し直したプロセスからは、まだ抜けていないことを表す（#1091）。
	released *adapterProc
	// respawn は、serverPort で、アダプターが待ち受ける前に終わったときに、ポートを選び直して 1 回だけ起動し直す関数である。
	// ほかのつなぎ方と、起動し直した後と、子のセッションでは nil。
	respawn func() error
	// link は、起動するアダプターの標準入出力の用意と、アダプターへの接続の作り方を決める。つなぎ方の種類ごとの型を持つ
	// （transport.go の adapterLink）。nil にしない。
	link adapterLink

	conn   *dapConn
	connMu sync.Mutex

	events *eventQueue
	// initialized は、initialized の event を受け取ると閉じる。
	initialized     chan struct{}
	initializedOnce sync.Once
	// caps は、initialize の応答の capabilities である。stop が別の goroutine から読むので atomic にする。
	caps atomic.Pointer[capabilities]
	// terminatedCh は、terminated の event を受け取ると閉じる。
	terminatedCh   chan struct{}
	terminatedOnce sync.Once
	// stopping は、利用者が debug.terminate か debug.restart で終わらせたか、親のセッションか拡張機能が終わるところであることを表す。
	stopping atomic.Bool
	// terminated は、terminated の event を受け取ったことを表す。
	terminated atomic.Bool
	// ending は、セッションが終わると分かった（exited か terminated の event を受けた、stop で終わらせ始めた）が、
	// 後始末（disconnect とアダプターの終わりの待ち。最長で timeouts.stop）がまだ終わっていないことを表す。
	// ペインは、この間のセッションを終わったものとして区画を作る（snapshot。#668）。markEnding と clearEnding だけが変える。
	ending atomic.Bool
	// startedOnce は、始めたことの知らせを 1 回だけ出す（noticeStarted）。最上位のセッションのものだけを使う。
	startedOnce sync.Once
	// startFailed は、開始に失敗したことを表す。これより後は、始めたことを知らせない（noticeStarted）。
	// 失敗の応答を読んだ時点（connect の onEvent）か、開始の手順が失敗で終わった時点（failStart）で立てる。
	startFailed atomic.Bool
	// ended は、後始末が終わると閉じる。
	ended chan struct{}
	// hurryCh は、後始末を早めることを頼まれる（hurry）と閉じる（#677）。hurryOnce で 1 回だけ閉じる。
	hurryCh   chan struct{}
	hurryOnce sync.Once
	// disconnectedAt は、disconnect の応答を受けた（応答の前に接続が終わった）時刻（UnixNano）である。0 なら受けていない。
	// デバッグ対象が置いていった子孫を止める時点（debugger.lingerAdapter）の起点にする（#677）。
	disconnectedAt atomic.Int64
	// noLinger は、アダプターが終わった後に、デバッグ対象が置いていった子孫を残さずにすぐ止めることを表す（#677）。
	// 利用者が次のデバッグを始めた（startAfterCleanup）か、始め直した（restart）か、拡張機能が終わる（shutdown）ときに、
	// debugger.mu を持って立てる。立てたら下ろさない。restart の request で始め直し、次の実行にも使うセッションには立てない
	// （stopLingeringLocked の restarted）。
	noLinger atomic.Bool
	// exitCode は、exited の event の終了コードである。hasExitCode が false なら受けていない（終わりの知らせに添える。exitCodeText）。
	exitCode    atomic.Int64
	hasExitCode atomic.Bool
	// eventCtx は、event の処理（stopped）と接続の試し直しが本体とデバッグアダプターへ送る request の ctx の親である。
	// stop の始めと後始末の終わりに cancelEvents で取り消す。止める間に event の処理が本体の応答を待ち続けると、
	// その後ろに並んだ terminated の event を処理できず、stop が期限まで待つからである。
	// 本体から shutdown を受け取った後は、Server のループが止まるので、WaitBuffer などは応答しない。
	eventCtx     context.Context
	cancelEvents context.CancelFunc
	// gen は、遅れて届いた応答を捨てるための世代の番号である（FR-287。基本設計 6.4 の「セッションと状態の分離」）。
	// 止まった、続けた、続行とステップ実行と一時停止を送った、スレッドかフレームかセッションを選び直した、のたびに 1 つ進める。
	gen atomic.Uint64
	// output は、このセッションのデバッグ対象の出力の写しである（基本設計 6.4。ペインの出力の区画に結びつける。FR-291）。
	output *server.TextLog
	// crMu は crPending を守る。crPending は、出力の種類ごとの、前の塊が \r で終わったこと（次の塊の先頭の \n を捨てる）である（normalizeCR）。
	// escPending は、出力の種類ごとの、前の塊の末尾で途切れた端末の制御の並び（stripEscapes）である。どちらも crMu で守る。
	crMu       sync.Mutex
	crPending  map[string]bool
	escPending map[string]string
	// reply は、子のセッションで、親が受けた startDebugging へ応答する関数である。最上位のセッションでは nil。
	// replyOnce で 1 回だけ呼ぶ（replyStart）。
	reply     func(error)
	replyOnce sync.Once
	// condWarned は、条件付きのブレークポイントに対応していないことを知らせたことを表す（FR-286）。
	condWarned atomic.Bool
	// excPending は、動いている間に例外のフィルターを送れず、次に止まったときに送り直すことを表す（exceptions.go の toggleException）。
	excPending atomic.Bool

	// 以下は debugger.mu で守る。

	// children は、動いている子のセッションである。
	children []*session
	// closing は、子のセッションを終え始めたこと（stopChildren）を表す。これより後の startDebugging は断る。
	closing bool
	// configured は、初期化で setBreakpoints を送る対象を決め終えたことを表す。これより後に変わったブレークポイントは、その都度送る。
	configured bool
	// stopState は、停止と、スレッドとフレームの選択と、それを区画に出す時点の状態である（stopped.go）。
	stopState stopState
	// exec は、止まった位置である。止まっていないか、位置が分からなければ nil。
	exec *execPoint
	// redirected は、今のセッションが動いていたので、続行かステップ実行をこのセッションへ替えて送ったことを表す（targetLocked）。
	// 次の停止の知らせに添えて消す。続けて出る停止の知らせで、替えたことの知らせが上書きされて読めないため（PR #414 の再レビューの推奨 B）。
	redirected bool
	// lateFailure は、待ち終えた request へ後から届いた失敗の文である（dlv の restart のビルドの失敗）。
	// アダプターはその後に terminated を送るので、終わりの知らせに添える（同じ推奨 B）。
	lateFailure string
}

// linesStartAt1 は、initialize で送る linesStartAt1 と columnsStartAt1 である。
// DAP の既定に合わせて 1 から数え、受け取った値は fromDAPLine と utf16ColumnToByte で本体の位置へ変換する。
const linesStartAt1 = true

// newSession は、spec のセッションを作る。アダプターの起動と接続は spawn と run が行う。
func newSession(d *debugger, spec *runSpec) *session {
	s := &session{
		d:            d,
		spec:         spec,
		events:       newEventQueue(),
		initialized:  make(chan struct{}),
		terminatedCh: make(chan struct{}),
		ended:        make(chan struct{}),
		hurryCh:      make(chan struct{}),
		proc:         newAdapterProc(nil),
		link:         &stdioLink{},
		output:       server.NewTextLog(d.srv),
	}
	s.eventCtx, s.cancelEvents = context.WithCancel(context.Background())
	return s
}

// label は、利用者へ知らせる文の中でのセッションの名前である。
func (s *session) label() string { return s.spec.name }

// adapterProc は、アダプターの子プロセス 1 つか、既に動いているアダプターへの接続である。
type adapterProc struct {
	// cmd は、拡張機能が起動したプロセス（見張り。guard_linux.go）である。既に動いているアダプターへ繋ぐときは nil。
	cmd *exec.Cmd
	// done は、プロセス（見張りの下なら、アダプター。見張りの知らせの口が閉じた時点）が終わると閉じる。cmd が nil なら、接続が終わると閉じる。
	done chan struct{}
	once sync.Once
	// guardDone は、cmd のプロセス（見張り）が終わると閉じる（markGuardDone）。見張りは、アダプターが終わった後も、デバッグ対象が
	// 置いていった子孫を止めるまで残りうる（#677。guard_linux.go の guardNotifyArg）。
	guardDone     chan struct{}
	guardDoneOnce sync.Once
	// users は、このプロセスを使うセッションの数である。serverPort の子のセッションは、親のプロセスに繋ぐので増える。
	// 最後の使い手が抜けたときに止める（基本設計 6.4 の「serverPort のアダプターは、そのアダプターに繋いだすべてのセッションを終えた後に止める」）。
	mu    sync.Mutex
	users int
}

func newAdapterProc(cmd *exec.Cmd) *adapterProc {
	return &adapterProc{cmd: cmd, done: make(chan struct{}), guardDone: make(chan struct{}), users: 1}
}

// markDone は、done を閉じる。2 回目からは何もしない。
func (p *adapterProc) markDone() { p.once.Do(func() { close(p.done) }) }

// markGuardDone は、guardDone を閉じる。2 回目からは何もしない。
func (p *adapterProc) markGuardDone() { p.guardDoneOnce.Do(func() { close(p.guardDone) }) }

// guardExited は、cmd のプロセス（見張り）が終わったかを返す。cmd が nil なら true。
func (p *adapterProc) guardExited() bool {
	if p.cmd == nil {
		return true
	}
	select {
	case <-p.guardDone:
		return true
	default:
		return false
	}
}

// stopDescendants は、アダプターが終わった後も残っている見張りへ SIGTERM を送り、デバッグ対象が置いていった子孫を止めさせる（#677）。
// 見張りが終わっていれば何もしない。
func (p *adapterProc) stopDescendants() {
	if p.guardExited() || p.cmd.Process == nil {
		return
	}
	_ = p.cmd.Process.Signal(syscall.SIGTERM)
}

// acquire は、使い手を 1 つ足す。
func (p *adapterProc) acquire() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.users++
}

// release は、使い手を 1 つ減らし、使い手が残っていないかを返す。
func (p *adapterProc) release() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.users > 0 {
		p.users--
	}
	return p.users == 0
}

// idle は、使い手が残っていないかを返す。
func (p *adapterProc) idle() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.users == 0
}

// getProc は、今のアダプターのプロセスを返す。
func (s *session) getProc() *adapterProc {
	s.procMu.Lock()
	defer s.procMu.Unlock()
	return s.proc
}

// releaseProc は、今のアダプターのプロセスの使い手から s を外し、そのプロセスを返す。使い手の数を減らすのは、プロセスごとに 1 回だけである。
// idle は、使い手が残っていないことを、last は、この呼び出しで最後の使い手が抜けたことを表す。
//
// プロセスを読むこと、外した記録（released）、使い手の数の減少を、1 つの区間で行う。
//   - 読むことと記録の間に起動し直しが入って、起動し直したプロセスを外したものと扱うことは無い
//   - 記録と減少の間に、s を終える別の goroutine（disconnect と run）が呼んで、s の分がまだ減っていない数を見ることは無い。
//     見ると、ほかに使い手がいると誤り、アダプターの終わりを待たずに後始末を終える（#1267）
func (s *session) releaseProc() (p *adapterProc, last, idle bool) {
	s.procMu.Lock()
	defer s.procMu.Unlock()
	p = s.proc
	if s.released == p {
		return p, false, p.idle()
	}
	s.released = p
	idle = p.release()
	return p, idle, idle
}

// procDone は、今のアダプターのプロセスが終わると閉じる通り道を返す。
func (s *session) procDone() <-chan struct{} { return s.getProc().done }

// owned は、拡張機能がアダプターを起動したか（終えた後に終わらなければ止めるか）を返す（FR-284）。
func (s *session) owned() bool { return s.getProc().cmd != nil }

// launched は、デバッグ対象を launch で始めたものとして終えるか（終えるときに終わらせるか）を返す（FR-284）。
// 子のセッションは親の request で決める（runSpec の endAs）。
func (s *session) launched() bool { return s.spec.endAs == "launch" }

// markProcDone は、今のプロセスの done を閉じる。2 回目からは何もしない。
func (s *session) markProcDone() { s.getProc().markDone() }

// forward は、r から読んだテキストを、塊ごとに f へ渡す。r が終わるまで続ける。
func (s *session) forward(r io.ReadCloser, f func(string)) {
	defer r.Close() //nolint:errcheck // 読み取りの口を閉じるだけで、失敗しても失うデータが無い
	buf := make([]byte, 32<<10)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			f(string(buf[:n]))
		}
		if err != nil {
			return
		}
	}
}

func (s *session) getConn() *dapConn {
	s.connMu.Lock()
	defer s.connMu.Unlock()
	return s.conn
}

// connect は、DAP の接続を作る。clientSocket ではアダプターからの接続を、serverPort ではアダプターが待ち受けるまでを、timeout まで待つ。
// 拡張機能が起動していないアダプターでは、接続が終わったら procDone を閉じる（接続に失敗したらすぐ閉じる）。
func (s *session) connect(timeout time.Duration) (err error) {
	if !s.owned() {
		defer func() {
			if err != nil {
				s.markProcDone()
			}
		}()
	}
	onEvent := func(event string, body json.RawMessage) {
		if command, ok := strings.CutPrefix(event, failureEvent); ok {
			// 開始の request が失敗した。この後に届く event の処理が開始を知らせないよう、列に積まずにここで記録する。
			if command == "initialize" || command == s.spec.request || command == "configurationDone" {
				s.startFailed.Store(true)
			}
			return
		}
		s.events.push(dapEvent{name: event, body: body})
	}
	onRequest := func(seq int, command string, args json.RawMessage) bool {
		// 読み取りの goroutine から呼ばれるので、event の列へ積むだけにする。応答は、startDebugging なら startChild が、
		// ほかは dapConn がすぐに失敗で返す。
		s.events.push(dapEvent{name: reverseRequestEvent + command, body: args, seq: seq})
		return command == "startDebugging"
	}
	st, err := s.openLink(timeout)
	if err != nil {
		return err
	}
	c := newDAPConn(st.r, st.w, st.closer, onEvent, onRequest)
	s.connMu.Lock()
	s.conn = c
	s.connMu.Unlock()
	if !s.owned() {
		go func() {
			<-c.doneCh()
			s.markProcDone()
		}()
	}
	select {
	case <-s.procDone():
		// 子プロセスが接続の前に終わっていたら、後始末の goroutine は接続を閉じられないので、ここで閉じる。
		c.close()
	default:
	}
	return nil
}

// openLink は、link でアダプターへの接続を作る。serverPort で、アダプターが待ち受ける前に終わったら（adapterExitedError）、
// respawn で 1 回だけ起動し直し、選び直したポートへ繋ぐ。timeout は、起動し直しの前と後を合わせた期限である。
// run の goroutine だけが呼ぶ。起動し直したプロセスは、同じ goroutine が後で必ず呼ぶ kill が止める（killWithin。#1091）。
func (s *session) openLink(timeout time.Duration) (adapterStream, error) {
	deadline := time.Now().Add(timeout)
	st, err := s.link.open(timeout)
	exited, ok := errors.AsType[adapterExitedError](err)
	if !ok || s.respawn == nil {
		return st, err
	}
	respawn := s.respawn
	s.respawn = nil
	s.d.logf("adapter exited before listening on %s; retrying with another port", exited.dial)
	if err := respawn(); err != nil {
		return adapterStream{}, err
	}
	return s.link.open(time.Until(deadline))
}

type multiCloser []io.Closer

func (m multiCloser) Close() error {
	var errs []error
	for _, c := range m {
		errs = append(errs, c.Close())
	}
	return errors.Join(errs...)
}

// run は、DAP の初期化から終わりまでを行う。spawn（子のセッションは spawnChild）の後に別の goroutine で呼ぶ。
func (s *session) run() {
	handled := make(chan struct{})
	go func() {
		defer close(handled)
		s.handleEvents()
	}()
	err := s.start()
	s.replyStart(err)
	if err == nil {
		// 開始が成り立った（launch か attach の応答を受けた）。止まらずに動き続けるセッション（ブレークポイントを置かずに始めた、
		// 動いているサーバーへ attach した）でも、繋がったことと、そのスレッドを区画に出す（PR #423 の再レビューの必須 1）。
		// スレッドの一覧は、ここで 1 回読み、その後は thread の event で足し引きする（動いている間に request を送らない）。
		s.d.pane.markDirty(secThreads, secScopes, secWatches)
	} else {
		s.failStart()
	}
	switch {
	case err != nil && s.stopping.Load():
		// 始める途中で終えた（debug.terminate、親のセッションの終わり）。ログにだけ書く。
		s.d.logf("session %d: start interrupted by stop: %v", s.id, err)
		s.kill()
	case err != nil && s.parent != nil:
		s.d.showError(fmt.Sprintf("子のセッション %s を開始できない: %v", s.label(), err))
		s.kill()
	case err != nil:
		s.d.showError("デバッグを開始できない: " + err.Error())
		s.kill()
	case s.stopping.Load():
	case s.parent != nil:
		s.d.logf("session %d: child session %q started (%s)", s.id, s.label(), s.spec.request)
	default:
		s.noticeStarted()
	}
	if c := s.getConn(); c != nil {
		<-c.doneCh()
	}
	// 親のセッションが終わったら、子のセッションも終える（FR-285）。stop から来たときは、子は既に終えてある。
	s.stopChildren(context.Background(), killGrace)
	if s.spec.adapter.transport == transportServerPort && s.owned() {
		// serverPort のアダプターは、接続が終わっても次の接続を待ち続けるので、待たずに止める（ほかに使い手が無ければ）。
		// 応答の前に接続が終わったアダプターも応答したものとして扱い（FR-284）、デバッグ対象が置いていった子孫は残す。
		// disconnect を処理する goroutine より先にここへ来ることもあるので、応答を受けたかでは分けない。
		s.stopServerPortAdapter(killGrace)
	} else {
		<-s.procDoneOrTimeout()
		s.kill()
	}
	s.events.close()
	<-handled
	abnormal := err == nil && !s.stopping.Load() && !s.terminated.Load()
	s.d.sessionEnded(s, abnormal, err != nil)
	s.cancelEvents()
	close(s.ended)
}

// noticeStarted は、s の最上位のセッションを始めたことを、1 回だけ知らせる。stop で終わらせているなら知らせない。
//
// 開始の応答を待つ goroutine（run）と、event を処理する goroutine（handleEvent の stopped と exited）の、先に来た方が知らせる。
// run だけが知らせると、停止の知らせとの順序が決まらず、「停止した」を「デバッグを開始した」で上書きして、止まったことを
// メッセージの行で読めなくなる（#961）。dlv 1.27.2 は、stopOnEntry のとき、stopped を configurationDone の応答より先に送る
// （service/dap/server.go の onConfigurationDoneRequest）。
// startedOnce は、一方が知らせている間、もう一方を待たせるので、戻った時点で開始の知らせは送り終えている。
//
// s か、その親のセッションが開始に失敗していれば（startFailed）、知らせない。stopped か exited が失敗の応答より先に届いたときは、
// その時点では失敗が分からないので、開始の知らせの後に失敗の知らせが出ることがある。
func (s *session) noticeStarted() {
	root := s
	for {
		if root.startFailed.Load() {
			return
		}
		if root.parent == nil {
			break
		}
		root = root.parent
	}
	root.startedOnce.Do(func() {
		if root.stopping.Load() {
			return
		}
		root.d.showInfo(fmt.Sprintf("デバッグを開始した（%s、%s）", root.spec.name, root.spec.request))
	})
}

// failStart は、開始に失敗したことを記録する。失敗を知らせる前に呼ぶ。
// startedOnce を使い切るので、event の goroutine が開始を知らせている途中ならそれを待ち、戻った後に開始の知らせは出ない。
func (s *session) failStart() {
	s.startFailed.Store(true)
	s.startedOnce.Do(func() {})
}

// replyStart は、子のセッションで、親が受けた startDebugging へ応答する。err が nil なら受け付けたことを、そうでなければ失敗を返す。
// 最上位のセッションでは何もしない。2 回目からは何もしない。
func (s *session) replyStart(err error) {
	if s.reply == nil {
		return
	}
	s.replyOnce.Do(func() { s.reply(err) })
}

// procDoneOrTimeout は、子プロセスが終わるか、stop の期限が過ぎると閉じる通り道を返す。
func (s *session) procDoneOrTimeout() <-chan struct{} {
	ch := make(chan struct{})
	go func() {
		select {
		case <-s.procDone():
		case <-time.After(s.d.timeouts.stop):
		case <-s.hurryCh:
			s.hurryEnd(killGrace)
		}
		close(ch)
	}()
	return ch
}

// exitCodeText は、exited の event を受けていれば「（終了コード N）」を、受けていなければ空を返す（終わりの知らせに添える。#677）。
// 利用者が止めた（debug.terminate、debug.restart の終え直し、拡張機能の終わりなど、stop で終わらせた）セッションは、空を返す。
// debugpy は、止めた対象の終了コードを 247（SIGKILL）のような数で送り、異常に見えるためである（PR #701 の 3 回目のレビューの推奨 1）。
func (s *session) exitCodeText() string {
	if !s.hasExitCode.Load() || s.stopping.Load() {
		return ""
	}
	return fmt.Sprintf("（終了コード %d）", s.exitCode.Load())
}

// hurry は、後始末（アダプターの終わりの待ち）を timeouts.stop まで待たずに早めることを頼む（#677）。
// disconnect の応答を受けた（応答の前に接続が終わった）とき（session.disconnect）と、すべてのセッションが終わりかけの間に
// 利用者が次のデバッグを始める操作を打ったとき（startAfterCleanup）に呼ぶ。
// 早めるのは disconnect の応答を待った後（または接続が終わった後）の待ちだけで、終わらせる手順（terminate と disconnect）は省かない。
// 2 回目からは何もしない。どこから呼んでもよい。
func (s *session) hurry() {
	s.hurryOnce.Do(func() { close(s.hurryCh) })
}

// hurryEnd は、後始末を早める（hurry の後に、アダプターの終わりを待つ所から呼ぶ）。
// アダプターへの接続を閉じ（標準入出力なら標準入力の終わりを届ける）、アダプターが timeouts.hurry までに自分で終わらなければ、
// 拡張機能が起動したアダプターを猶予 grace で強制終了する。既に動いていたアダプター（attach の繋ぎ先など）は止めず、接続を閉じるだけである。
// 拡張機能からデバッグ対象のプロセスへ直に送るものは無い（拡張機能が起動したアダプターの子孫は、見張りがアダプターと一緒に止める。
// 基本設計 6.4）。
//
// 応答の後に閉じてよいのは、debugpy 1.8.22、dlv 1.27.2 が、disconnect への応答の前にデバッグ対象の終了か切り離しを済ませているから
// である（PR #701 のレビューでソースを読んで確かめた。nvim-dap も terminated と disconnect の応答の後に接続を閉じる）。
//
// debugpy 1.8.22 のアダプターは、disconnect に応答した後、読み取りの輪が標準入力の読み取り（readline）で止まったまま、
// 次のメッセージか標準入力の終わりが届くまで終わらない（2026-12-17 にアダプターのログで確かめた。PR #701）。
// 接続を閉じると readline が終わり、アダプターは「All debug sessions have ended; exiting.」で終わる。
// 早めるのは disconnect の応答を待った後か、接続が終わった後の待ち（disconnect と procDoneOrTimeout）だけである。
func (s *session) hurryEnd(grace time.Duration) {
	if c := s.getConn(); c != nil {
		c.close()
	}
	if !s.owned() {
		s.killWithin(grace)
		return
	}
	t := time.NewTimer(s.d.timeouts.hurry)
	defer t.Stop()
	select {
	case <-s.procDone():
	case <-t.C:
		// アダプターだけを止め、デバッグ対象が置いていった子孫は、見張りに前と同じ時点まで残させる（lingerAdapter）。
		// 止まらなければ、見張りごと止める（killWithin）。
		if p := s.getProc(); p.cmd != nil && p.cmd.Process != nil {
			_ = stopAdapterOnly(p.cmd.Process)
			g := time.NewTimer(grace)
			select {
			case <-s.procDone():
			case <-g.C:
			}
			g.Stop()
		}
		s.killWithin(grace)
	}
}

// start は、DAP の初期化の手順を行う。
// initialize で申し出る client の能力は、linesStartAt1 と columnsStartAt1 が true、pathFormat が path、supportsVariableType が true、
// supportsStartDebuggingRequest が true（FR-285）である。supportsRunInTerminalRequest は申し出ない（FR-288）。
// launch か attach の引数は、決めた構成を JSON の値にしたもの（type、request、name を含む）である。
// 子のセッションは、startDebugging の configuration をそのまま送る（変数の展開も resolveCommand もしない。基本設計 6.4）。
// 子のセッションは、接続ができた時点で、親が受けた startDebugging へ受け付けたことを応答する。
//
// req: FR-280, FR-285, FR-288
func (s *session) start() error {
	t := s.d.timeouts
	if err := s.connect(t.initialize); err != nil {
		return err
	}
	s.replyStart(nil)
	c := s.getConn()
	ctx, cancel := context.WithTimeout(context.Background(), t.initialize)
	defer cancel()
	var caps capabilities
	err := c.call(ctx, "initialize", initializeArguments{
		ClientID:                      "vi-imitation",
		ClientName:                    "vi-imitation",
		AdapterID:                     s.spec.adapter.adapterID,
		LinesStartAt1:                 linesStartAt1,
		ColumnsStartAt1:               linesStartAt1,
		PathFormat:                    "path",
		SupportsVariableType:          true,
		SupportsStartDebuggingRequest: true,
	}, &caps)
	if err != nil {
		return err
	}
	s.caps.Store(&caps)
	s.d.noteExceptionFilters(s.spec.adapter.name, caps.ExceptionBreakpointFilters)

	launchCtx, cancelLaunch := context.WithTimeout(context.Background(), t.launch)
	defer cancelLaunch()
	launched := make(chan error, 1)
	args := expand.Plain(s.spec.config)
	go func() { launched <- c.call(launchCtx, s.spec.request, args, nil) }()

	select {
	case <-s.initialized:
	case err := <-launched:
		// launch に失敗の response が返ったか、接続が終わった。
		if err != nil {
			return err
		}
		// launch の response が initialized より先に届いた。initialized を待ち続ける。
		launched <- nil
		select {
		case <-s.initialized:
		case <-launchCtx.Done():
			return errors.New("initialized event did not arrive")
		}
	case <-launchCtx.Done():
		return errors.New("initialized event did not arrive")
	}

	for _, path := range s.d.configure(s) {
		if err := s.sendBreakpoints(launchCtx, path); err != nil {
			s.d.logf("setBreakpoints %s: %v", path, err)
		}
	}
	// 有効な例外のフィルター（FR-294）は、ブレークポイントの後、configurationDone の前に送る（DAP の仕様の Launch Sequencing）。
	if err := s.sendExceptionBreakpoints(launchCtx); err != nil {
		s.d.logf("setExceptionBreakpoints: %v", err)
	}
	if caps.SupportsConfigurationDoneRequest {
		if err := c.call(launchCtx, "configurationDone", nil, nil); err != nil {
			return err
		}
	}
	return <-launched
}

// reconfigure は、restart の後に届いた initialized に応えて、すべてのブレークポイントの setBreakpoints と、
// configurationDone（対応していれば）を送り直す（DAP の仕様の Launch Sequencing と同じ順）。
func (s *session) reconfigure() {
	ctx, cancel := context.WithTimeout(s.eventCtx, s.d.timeouts.launch)
	defer cancel()
	s.d.mu.Lock()
	paths := slices.Sorted(maps.Keys(s.d.bps))
	s.d.mu.Unlock()
	for _, path := range paths {
		if err := s.sendBreakpoints(ctx, path); err != nil {
			s.d.logf("setBreakpoints %s: %v", path, err)
		}
	}
	if err := s.sendExceptionBreakpoints(ctx); err != nil {
		s.d.logf("setExceptionBreakpoints after restart: %v", err)
	}
	if c := s.getConn(); c != nil && s.supports(func(c *capabilities) bool { return c.SupportsConfigurationDoneRequest }) {
		if err := c.call(ctx, "configurationDone", nil, nil); err != nil {
			s.d.logf("configurationDone after restart: %v", err)
		}
	}
}

// sendBreakpoints は、path のブレークポイントのすべてを setBreakpoints で送り、応答で印を付け直す。
// アダプターが条件付きのブレークポイントに対応していなければ（supportsConditionalBreakpoints が無ければ）、条件付きのものを送らずに
// （置かずに）、対応していないことをセッションごとに 1 回メッセージの行に出す。送らなかったものは、そのセッションでは
// 検証できなかったものとして印を付ける。条件の無いものは送る（FR-286。PR #414 のレビューの裁定要 2 へのオーケストレータの決め）。
// nvim-dap は、知らせるだけで条件ごと送る（基本設計 6.4 の「複数のセッション」）。
//
// req: FR-286
func (s *session) sendBreakpoints(ctx context.Context, path string) error {
	c := s.getConn()
	if c == nil {
		return errDAPClosed
	}
	bps, gen := s.d.snapshotBreakpoints(path)
	conditional := s.supports(func(c *capabilities) bool { return c.SupportsConditionalBreakpoints })
	args := setBreakpointsArguments{Source: source{Name: filepath.Base(path), Path: path}, Breakpoints: []sourceBreakpoint{}}
	// sent は、送ったブレークポイントの、bps の中の添え字である。
	var sent []int
	for i, b := range bps {
		if b.cond != "" && !conditional {
			continue
		}
		args.Breakpoints = append(args.Breakpoints, sourceBreakpoint{Line: toDAPLine(b.line, linesStartAt1), Condition: b.cond})
		sent = append(sent, i)
	}
	if len(sent) < len(bps) && s.condWarned.CompareAndSwap(false, true) {
		s.d.showError(fmt.Sprintf("アダプター %s は条件付きのブレークポイントに対応していないので、条件付きのブレークポイントを置かない", s.spec.adapter.name))
	}
	var res setBreakpointsResponse
	if err := c.call(ctx, "setBreakpoints", args, &res); err != nil {
		return err
	}
	if len(res.Breakpoints) != len(args.Breakpoints) {
		// 応答の breakpoints は、送った breakpoints と同じ順に並ぶ（仕様の SetBreakpoints Request）ので、数が合わない応答は印に使わない。
		// vscode-js-debug の子のセッションは、2 回目の initialized の後に送り直した setBreakpoints へ空の列を返す（2026-11-25 に確かめた）。
		s.d.logf("session %d: setBreakpoints %s: %d results for %d breakpoints; ignored", s.id, path, len(res.Breakpoints), len(args.Breakpoints))
		return nil
	}
	// 拡張機能が持つ列の並びに戻す。送らなかったものは、検証できなかったものにする。
	full := make([]breakpoint, len(bps))
	for j, i := range sent {
		full[i] = res.Breakpoints[j]
	}
	s.d.applyBreakpoints(s, path, gen, full)
	return nil
}

// supports は、initialize の応答の capabilities が f を満たすかを返す。まだ応答を受けていなければ false。
func (s *session) supports(f func(*capabilities) bool) bool {
	c := s.caps.Load()
	return c != nil && f(c)
}

// acceptsRestart は、restart の request で始め直せるかを返す。アダプターが対応していて、セッションが終わりかけておらず（ending。
// exited か terminated を受けた）、終わらせてもおらず（stopping）、アダプターのプロセスも接続も終わっていないときだけ真である。
//
// exited だけを受けたときも偽にするのは、多くのアダプターが、すぐ後に terminated を送って終わるためである。その間に restart を送ると、
// 失敗するか、成功の応答の後にセッションが終わり、次の実行が始まらない。
// アダプターのプロセスを見るのは、terminated を送らずに終わっても、接続の終わりを待つ間（最長で eofGrace）、セッションが残るためである。
func (s *session) acceptsRestart() bool {
	if !s.supports(func(c *capabilities) bool { return c.SupportsRestartRequest }) || s.ending.Load() || s.stopping.Load() || s.exited() {
		return false
	}
	c := s.getConn()
	if c == nil {
		return false
	}
	select {
	case <-c.doneCh():
		return false
	default:
		return true
	}
}

// errStale は、送った後に世代が進んだ（止まった、続けた、選び直した）ので、応答を表示に使わずに捨てたことを表す（FR-287）。
var errStale = errors.New("dap: stale response")

// callGen は、世代 gen のうちに送る request である。応答が届いたときに世代が進んでいれば、result を使わせずに errStale を返す。
// stackTrace（と、後の issue の scopes、variables、evaluate）は、これで送る。
//
// req: FR-287
func (s *session) callGen(ctx context.Context, gen uint64, command string, args, result any) error {
	c := s.getConn()
	if c == nil {
		return errDAPClosed
	}
	if err := c.call(ctx, command, args, result); err != nil {
		return err
	}
	if s.gen.Load() != gen {
		return errStale
	}
	return nil
}

// threadID は、続行やステップ実行の対象のスレッドを返す。選んでいるスレッドが無ければ threads で問い合わせ、最初のスレッドにする。
func (s *session) threadID(ctx context.Context) (int, error) {
	s.d.mu.Lock()
	id, ok := s.stopState.thread, s.stopState.hasThread
	s.d.mu.Unlock()
	if ok {
		return id, nil
	}
	return s.firstThread(ctx)
}

// firstThread は、threads で問い合わせた最初のスレッドを返す。
func (s *session) firstThread(ctx context.Context) (int, error) {
	c := s.getConn()
	if c == nil {
		return 0, errDAPClosed
	}
	var res threadsResponse
	if err := c.call(ctx, "threads", nil, &res); err != nil {
		return 0, err
	}
	if len(res.Threads) == 0 {
		return 0, errors.New("no threads")
	}
	return res.Threads[0].ID, nil
}

// threadName は、スレッド tid の今の名前を threads で読む。timeouts.name までに読めないか、tid が無ければ ID を返す。
// ペインが前の停止で読んだ名前を使わないのは、dlv の名前が、そのとき実行していた関数の名前を含むからである。
func (s *session) threadName(ctx context.Context, tid int) string {
	if c := s.getConn(); c != nil {
		wait, cancel := context.WithTimeout(ctx, s.d.timeouts.name)
		defer cancel()
		var res threadsResponse
		if err := c.call(wait, "threads", nil, &res); err != nil {
			s.d.logf("threads: %v", err)
		}
		for _, t := range res.Threads {
			if t.ID == tid {
				return noticeThreadName(t)
			}
		}
	}
	return strconv.Itoa(tid)
}

// noticeThreadName は、スレッド t の名前を、メッセージの行に出す 1 行の文字列にする。改行と制御文字は空白にする。
// 名前が空か空白だけなら、ID を返す。
func noticeThreadName(t thread) string {
	name := strings.TrimSpace(ext.StatusLineText(oneLine(t.Name)))
	if name == "" {
		return strconv.Itoa(t.ID)
	}
	return name
}

// threadPick は、利用者がスレッドの区画の s で選んだスレッドの ID と、選んだときの名前である。
type threadPick struct {
	id   int
	name string
}

// resume は、command（continue、next、stepIn、stepOut）を、選んでいるスレッドへ送る。送る前に、止まっていないことを記録し、
// 実行位置の印を消し、世代を進める（FR-287）。DAP の仕様では、続行を意味する request の後に continued の event は届かないためである。
// 失敗したら、印を戻す。アダプターが終わった（errDAPClosed）ときは戻さない。
func (s *session) resume(ctx context.Context, command string) error {
	c := s.getConn()
	if c == nil {
		return errDAPClosed
	}
	tid, err := s.threadID(ctx)
	if err != nil {
		return err
	}
	// 止まっていないことを、送る前に記録する。応答の後に記録すると、応答より先に届いた次の stopped の event（markStopped）の後で
	// 止まっていないことにしてしまい、続行の向き先（targetLocked）を誤る。失敗したら、その間に止まっていなければ戻す。
	// 印は、世代を進めるのと同じ区間で消す。スレッドの問い合わせを待つ間に showStopped が付けた印も、ここで消える（#1127）。
	s.d.mu.Lock()
	wasHalted := s.stopState.halted
	s.stopState.resume(time.Now())
	gen := s.gen.Add(1)
	prev := s.d.clearExecutionLocked(s)
	s.d.pane.markDirty(secThreads, secScopes, secWatches)
	s.d.mu.Unlock()
	if err := c.call(ctx, command, threadArguments{ThreadID: tid}, nil); err != nil {
		s.d.mu.Lock()
		if s.gen.Load() == gen {
			s.stopState.undoResume(wasHalted)
		}
		if !errors.Is(err, errDAPClosed) {
			s.d.restoreExecutionLocked(s, prev)
		}
		s.d.mu.Unlock()
		return err
	}
	return nil
}

// pause は、DAP の pause を、スレッド tid へ送る（送り先は debugger.pauseTarget が決める。基本設計 6.4）。
// delve は、pause の threadId に依らずにデバッグ対象の全体を止める。
func (s *session) pause(ctx context.Context, tid int) error {
	c := s.getConn()
	if c == nil {
		return errDAPClosed
	}
	s.gen.Add(1)
	s.d.pane.markDirty(secThreads, secScopes, secWatches)
	return c.call(ctx, "pause", threadArguments{ThreadID: tid}, nil)
}

// stop は、デバッグを終える（FR-284）。後始末が終わるまで待つ。子のセッションがあれば、先に子を終える（FR-285）。
//
//   - launch で始めたなら、デバッグアダプターが supportsTerminateRequest を持てば先に terminate を送り、
//     デバッグ対象を穏やかに終わらせる（DAP の仕様の Overview の Debug Session End）。続けて terminateDebuggee を true にした disconnect を送る
//   - attach で繋いだなら、terminate を送らず、terminateDebuggee を false にした disconnect を送る。デバッグ対象は動き続ける
//   - 拡張機能が起動したアダプターは、期限までに終わらなければ強制終了する（kill）。既に動いていたアダプターは、接続を閉じるだけで止めない
//
// 子のセッションの launch か attach かは、親の request で決める（runSpec の endAs）。
// 手順ごとの期限は timeouts.stop である。ctx が終わると、残りの手順を打ち切って強制終了する。
// grace は、強制終了で SIGTERM を送ってから SIGKILL を送るまでの猶予である。
// ctx が終わった後に stop が戻るまでは、最長で grace に少し足した時間である（子のセッションがあれば、その分も足す）。
// ctx が終わって強制終了したときは、run の後始末（sessionEnded）を待たずに戻る。
//
// req: FR-284, FR-285
func (s *session) stop(ctx context.Context, grace time.Duration) {
	s.stopping.Store(true)
	s.markEnding()
	s.cancelEvents()
	s.stopChildren(ctx, grace)
	s.terminate(ctx)
	s.disconnect(ctx, grace)
	wait := time.NewTimer(2 * s.d.timeouts.stop)
	defer wait.Stop()
	select {
	case <-s.ended:
	case <-wait.C:
		s.killWithin(grace)
	case <-ctx.Done():
		s.killWithin(grace)
	}
}

// stopChildren は、子のセッションをすべて並べて終え（stop）、終わるまで待つ。これより後の startDebugging は断る。
func (s *session) stopChildren(ctx context.Context, grace time.Duration) {
	s.d.mu.Lock()
	s.closing = true
	children := slices.Clone(s.children)
	s.d.mu.Unlock()
	var wg sync.WaitGroup
	for _, c := range children {
		wg.Go(func() { c.stop(ctx, grace) })
	}
	wg.Wait()
}

// terminate は、launch で始めたセッションで、デバッグアダプターが対応していれば terminate を送り、
// terminated の event か子プロセスの終了を、timeouts.stop と ctx の早い方まで待つ。
// supportsTerminateRequest が無ければ送らない（FR-286）。
//
// req: FR-286
func (s *session) terminate(ctx context.Context) {
	c := s.getConn()
	if c == nil || !s.launched() || !s.supports(func(c *capabilities) bool { return c.SupportsTerminateRequest }) {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, s.d.timeouts.stop)
	defer cancel()
	if err := c.call(ctx, "terminate", nil, nil); err != nil {
		s.d.logf("terminate: %v", err)
		return
	}
	select {
	case <-s.terminatedCh:
	case <-s.procDone():
	case <-ctx.Done():
	}
}

// disconnect は、disconnect を送る。terminateDebuggee は launch で始めたときだけ true にする（FR-284）。
// 拡張機能が起動したアダプターなら、子プロセスが終わるのを timeouts.stop と ctx の早い方まで待ち、終わらなければ猶予 grace で強制終了する。
// ただし disconnect の応答を受けた（応答の前に接続が終わった）なら、接続を閉じて timeouts.hurry まで待つ（hurryEnd。#677）。
// serverPort のアダプターは次の接続を待ち続けるので、待たずに止める（ほかのセッションが同じアダプターに繋いでいれば止めない）。
// 応答を受けていれば、デバッグ対象が置いていった子孫は残す（stopServerPortAdapter）。
// 既に動いていたアダプターなら、接続を閉じるだけで止めない。
//
// attach で繋いだデバッグ対象が止まっていれば、disconnect の前に continue を送って動かす。
// DAP の仕様の DisconnectArguments の suspendDebuggee は「If unspecified, the debuggee should resume execution」だが、
// dlv 1.27.2 の複数の client を受けるサーバー（--accept-multiclient）は、disconnect でデバッグ対象を止まったまま残す
// （service/dap/server.go の onDisconnectRequest の「The target is left in whatever state it is already in」。
// #408 のレビューの推奨 3 で確かめた）。suspendDebuggee も false で明示する。
//
// req: FR-284
func (s *session) disconnect(ctx context.Context, grace time.Duration) {
	replied := false
	if c := s.getConn(); c != nil {
		if !s.launched() {
			s.releaseAttached(ctx, c)
		}
		cctx, cancel := context.WithTimeout(ctx, s.d.timeouts.stop)
		err := c.call(cctx, "disconnect", disconnectArguments{TerminateDebuggee: s.launched()}, nil)
		cancel()
		if err != nil && !errors.Is(err, errDAPClosed) && !s.exited() {
			s.d.logf("disconnect: %v", err)
		}
		if err == nil || errors.Is(err, errDAPClosed) {
			// 応答を受けた（か、応答の前に接続が終わった）。アダプターはデバッグ対象の終了か切り離しを済ませたので、
			// 終わりを timeouts.stop まで待たずに早める（hurryEnd。#677）。応答が来ずに期限を過ぎたときは、今までどおり待つ。
			s.disconnectedAt.CompareAndSwap(0, time.Now().UnixNano())
			s.hurry()
			replied = true
		}
		if !s.owned() {
			c.close()
			return
		}
	}
	if s.owned() && s.spec.adapter.transport == transportServerPort {
		if replied {
			s.stopServerPortAdapter(grace)
		} else {
			// 接続がまだ無いか、応答が来ないか、失敗の応答を受けた。デバッグ対象が終わったか分からないので、見張りごと止める。
			s.killWithin(grace)
		}
		return
	}
	wait := time.NewTimer(s.d.timeouts.stop)
	defer wait.Stop()
	select {
	case <-s.procDone():
	case <-wait.C:
		s.killWithin(grace)
	case <-ctx.Done():
		s.killWithin(grace)
	case <-s.hurryCh:
		// disconnect の応答を受けたか、利用者が次のデバッグを始める操作を打った（#677）。disconnect の応答は待ったので、
		// アダプターの終わりを早める。
		s.hurryEnd(grace)
	}
}

// releaseAttached は、attach で繋いだデバッグ対象を、切断の後も動き続けられるようにする（#408 のレビューの推奨 3）。
// 置いたブレークポイントを空の setBreakpoints で外し、止まっていれば continue を送る。
// dlv の複数の client を受けるサーバーは、切断の後もブレークポイントを残すので、外さずに続けると、次のブレークポイントでまた止まり、
// client の無いまま止まったままになる（2026-11-25 に dlv 1.27.2 の --headless --accept-multiclient で確かめた）。
// 拡張機能が持つブレークポイント（debugger.bps）は変えない。
func (s *session) releaseAttached(ctx context.Context, c *dapConn) {
	cctx, cancel := context.WithTimeout(ctx, s.d.timeouts.stop)
	defer cancel()
	s.d.mu.Lock()
	paths := slices.Sorted(maps.Keys(s.d.bps))
	halted := s.stopState.halted
	s.d.mu.Unlock()
	for _, path := range paths {
		args := setBreakpointsArguments{Source: source{Name: filepath.Base(path), Path: path}, Breakpoints: []sourceBreakpoint{}}
		if err := c.call(cctx, "setBreakpoints", args, nil); err != nil {
			s.d.logf("clear breakpoints before disconnect %s: %v", path, err)
		}
	}
	if halted {
		if err := s.resume(cctx, "continue"); err != nil {
			s.d.logf("continue before disconnect: %v", err)
		}
	}
}

// exited は、子プロセスが終わったかどうかを返す。
func (s *session) exited() bool {
	select {
	case <-s.procDone():
		return true
	default:
		return false
	}
}

// kill は、猶予を killGrace にして killWithin を呼ぶ。
func (s *session) kill() { s.killWithin(killGrace) }

// killWithin は、このセッションをアダプターの使い手から外し、ほかに使い手が無ければ、拡張機能が起動したアダプターの子プロセスに SIGTERM を送り、
// grace までに終わらなければ SIGKILL を送る。そのうえで接続を閉じる。
// 拡張機能が起動したアダプターが終わっていれば、届いているメッセージを読み終えてから閉じる（closeAfterEOF。閉じるのを待たずに戻る）。
// 始める途中で debug.terminate を受けると、開始の手順の request の書き込みが、disconnect に応えて終わったアダプターへの書き込みになって
// 失敗し、disconnect の応答を読む前に run の kill がここへ来ることがある（#781）。
// プロセスが終わっていれば、シグナルは送らない。既に動いていたアダプター（cmd が nil）は止めず、接続だけを閉じる。
// 使い手から外すのはプロセスごとに 1 回だけで、2 回目からは、使い手が残っていなければ同じく止める（1 回目の猶予の後もまだ終わっていないときのため）。
// serverPort のアダプターを起動し直している間に stop から呼ばれると、前のプロセスだけを外す。起動し直しは run の goroutine が行うので、
// 起動し直したプロセスは、その後に run が呼ぶ kill が外して止める（#1091）。
// 先に SIGTERM を送るのは、見張り（guard_linux.go）がアダプターに後始末をさせてから子孫を止めるからである
// （dlv は SIGTERM でデバッグ対象を終わらせ、ビルドした実行ファイルを消す）。
// 見張りが SIGKILL で終わっても、アダプターは Pdeathsig の SIGTERM を受ける。
func (s *session) killWithin(grace time.Duration) {
	p, _, idle := s.releaseProc()
	if idle {
		select {
		case <-p.done:
		default:
			if p.cmd != nil && p.cmd.Process != nil {
				_ = p.cmd.Process.Signal(syscall.SIGTERM)
				t := time.NewTimer(grace)
				select {
				case <-p.done:
				case <-t.C:
					_ = p.cmd.Process.Kill()
				}
				t.Stop()
			}
		}
	}
	s.closeConn(p)
	if p.cmd == nil {
		p.markDone()
	}
	s.link.closeSocket()
}

// closeConn は、アダプター p への接続を閉じる。拡張機能が起動したアダプターが終わっていれば、届いているメッセージを読み終えてから閉じる
// （closeAfterEOF。閉じるのを待たずに戻る）。
func (s *session) closeConn(p *adapterProc) {
	c := s.getConn()
	if c == nil {
		return
	}
	if p.cmd != nil && s.exited() {
		go c.closeAfterEOF(eofGrace)
	} else {
		c.close()
	}
}

// stopServerPortAdapter は、serverPort のセッションをアダプターの使い手から外し、ほかに使い手が無ければ、アダプターが自分で終わるのを
// 待たずに、アダプターだけを止める。そのうえで接続を閉じる。ほかに使い手があれば、接続だけを閉じる。
// デバッグ対象が置いていった子孫は、ほかのつなぎ方の hurryEnd と同じく、見張りに残させ、lingerAdapter が決める時点で止める。
// 見張りは guardGrace でアダプターへ SIGKILL を送るので、猶予 grace までに終わりの知らせが無いのは、見張りが動いていないときである。
// そのときは、killWithin の猶予の後と同じく、見張りへ SIGKILL を送る。
// もう一度 SIGTERM を送って待つと、拡張機能の終わり（shutdown）の上限が、本体の期限を超えるためである。
//
// 1 つのセッションについて、disconnect と run の 2 つの goroutine から呼ばれうる。アダプターを止めるシグナルを送るのは、最後の使い手として
// 抜けた 1 回だけで、同じセッションの後の呼び出しは、アダプターの終わりを待つ。最後でないセッションは、見張りへシグナルを送らない。
// 見張りの無い環境（Linux 以外）では、アダプターだけを止める手段が無いので、killWithin と同じである。
//
// req: FR-284
func (s *session) stopServerPortAdapter(grace time.Duration) {
	if !guardAvailable {
		s.killWithin(grace)
		return
	}
	p, last, idle := s.releaseProc()
	if !idle {
		s.closeConn(p)
		return
	}
	if last {
		_ = stopAdapterOnly(p.cmd.Process)
	}
	t := time.NewTimer(grace)
	defer t.Stop()
	select {
	case <-p.done:
	case <-t.C:
		_ = p.cmd.Process.Kill()
	}
	s.closeConn(p)
}

// killGrace は、kill で SIGTERM を送ってから SIGKILL を送るまでの猶予である。値は仮。
const killGrace = 2 * time.Second

// handleEvents は、デバッグアダプターからの event を届いた順に 1 件ずつ処理する。
// 読み取りの goroutine とは別の goroutine で動くので、stopped の処理で stackTrace の応答を待てる。
func (s *session) handleEvents() {
	for {
		e, ok := s.events.pop()
		if !ok {
			return
		}
		s.handleEvent(e)
	}
}

// markEnding は、s が終わると分かったこと（ending）を立て、スレッド、スコープ、ウォッチ式の区画に作り直しの印を付ける。
// 後始末（sessionEnded）を待たずに、区画を「デバッグは終わった」か、残ったセッションの中身に替えるためである。
// debugpy 1.8.22 のアダプターは、disconnect に応答した後も自分では終わらず、後始末が timeouts.stop まで待つ間、
// 区画に「動いている」と前の停止の中身が残っていた（#668）。
// s が今のセッションなら、後始末の終わり（sessionEnded）と同じ規則で、終わりかけでないセッションから今のセッションを選び直す。
// ペインが出すセッションと、続行とステップ実行の送り先を分けないためである（基本設計 6.4 の「デバッグのペインとセッションの後始末」の「フレームの選択」。PR #673 のレビューの推奨 1）。
// 選び直したら知らせ（notifySelect）、出力と例外の区画も作り直させる。残ったセッションがすべて終わりかけなら替えない。
// 2 回目からは何もしない。debugger.mu を持たずに呼ぶ。
func (s *session) markEnding() {
	if s.ending.Swap(true) {
		return
	}
	d := s.d
	d.mu.Lock()
	changed := false
	if d.cur == s {
		live := slices.DeleteFunc(slices.Clone(d.sessions), func(x *session) bool { return x.ending.Load() })
		if next := pickCurrent(live, s); next != nil {
			d.cur, changed = next, true
		}
	}
	sel := d.selectionLocked()
	d.mu.Unlock()
	d.pane.markDirty(secThreads, secScopes, secWatches)
	if changed {
		d.notifySelect(sel)
	}
}

// clearEnding は、exited の後にデバッグ対象が動き直した（restart の後の initialized か stopped を受けた）ときに、ending を下ろす。
// terminated を受けたか、stop で終わらせているなら、セッションは終わるので下ろさない。
func (s *session) clearEnding() {
	if s.terminated.Load() || s.stopping.Load() || !s.ending.Swap(false) {
		return
	}
	s.d.pane.markDirty(secThreads, secScopes, secWatches)
	// 動き直したので、前の終了コードは終わりの知らせに添えない。
	s.hasExitCode.Store(false)
	// 後始末を待って次のデバッグを始めようとしていた（#677）なら、セッションが動き直したので始めない。
	d := s.d
	d.mu.Lock()
	job := d.afterEnd
	d.afterEnd = nil
	d.mu.Unlock()
	d.endAfterEnd(job, "デバッグ対象が動き直したので、次のデバッグを始めない")
}

func (s *session) handleEvent(e dapEvent) {
	switch e.name {
	case "initialized":
		select {
		case <-s.initialized:
			// 2 回目の initialized は、restart の後にアダプターが設定を求め直したもの（dlv 1.27.2 の onRestartRequest は、
			// 始め直した後に initialized を送る）。ブレークポイントと configurationDone を送り直す。
			s.clearEnding()
			go s.reconfigure()
		default:
			s.initializedOnce.Do(func() { close(s.initialized) })
		}
	case "stopped":
		var body stoppedEvent
		if err := json.Unmarshal(e.body, &body); err != nil {
			s.d.logf("stopped event: %v", err)
			return
		}
		s.clearEnding()
		s.noticeStarted()
		s.stopped(&body)
	case "continued":
		s.d.continued(s)
	case "breakpoint":
		var body breakpointEvent
		if err := json.Unmarshal(e.body, &body); err != nil {
			s.d.logf("breakpoint event: %v", err)
			return
		}
		if body.Reason == "changed" && body.Breakpoint.ID != 0 {
			s.d.breakpointChanged(s, body.Breakpoint)
		}
	case "thread":
		var body threadEvent
		if err := json.Unmarshal(e.body, &body); err != nil {
			s.d.logf("thread event: %v", err)
			return
		}
		s.d.pane.threadEvent(s, body)
	case "exited":
		s.markEnding()
		var body exitedEvent
		if err := json.Unmarshal(e.body, &body); err == nil {
			s.exitCode.Store(int64(body.ExitCode))
			s.hasExitCode.Store(true)
			s.noticeStarted()
			if s.parent != nil {
				s.d.showInfo(fmt.Sprintf("デバッグ対象が終了した（%s、終了コード %d）", s.label(), body.ExitCode))
			} else {
				s.d.showInfo(fmt.Sprintf("デバッグ対象が終了した（終了コード %d）", body.ExitCode))
			}
		}
	case "terminated":
		s.terminated.Store(true)
		s.terminatedOnce.Do(func() { close(s.terminatedCh) })
		s.markEnding()
		s.d.clearExecution(s)
		// デバッグアダプターがセッションを終えた。子のセッションを終えてから、disconnect を送ってデバッグアダプターを終わらせる。
		// debug.terminate で終わらせている最中なら、stop が disconnect を送るので、ここでは送らない（二重に送ると、閉じた接続への書き込みになる）。
		if !s.stopping.Load() {
			go func() {
				s.stopChildren(context.Background(), killGrace)
				s.disconnect(context.Background(), killGrace)
			}()
		}
	case "output":
		var body outputEvent
		if err := json.Unmarshal(e.body, &body); err != nil {
			s.d.logf("output event: %v", err)
			return
		}
		// telemetry は利用者に見せずにテレメトリへ送る種類である（仕様の OutputEvent の category）。
		if body.Category == "telemetry" {
			return
		}
		if body.Category == "important" {
			// 目立つように出すことの勧め（同仕様）なので、メッセージの行にも出す（FR-291）。
			if text := strings.TrimSpace(body.Output); text != "" {
				s.d.showInfo(text)
			}
		}
		s.appendOutput(body.Output, body.Category)
	default:
		if command, ok := strings.CutPrefix(e.name, lateFailureEvent); ok {
			// 応答を待ち終えた request へ、後から届いた失敗の応答（dlv の restart のビルドの失敗。PR #414 のレビューの推奨 3）。
			var text string
			_ = json.Unmarshal(e.body, &text)
			s.d.logf("session %d: late failure response to %s: %s", s.id, command, text)
			msg := fmt.Sprintf("%s に失敗した: %s", command, text)
			s.d.mu.Lock()
			s.lateFailure = msg
			s.d.mu.Unlock()
			s.d.showError(msg)
			return
		}
		if command, ok := strings.CutPrefix(e.name, reverseRequestEvent); ok {
			if command == "startDebugging" {
				// 子のセッションの接続は待ちを含むので、event の処理を止めないよう別の goroutine で行う。
				go s.startChild(e.seq, e.body)
				return
			}
			// 対応しない逆向きの request（dapConn が失敗で応答した）。
			s.d.logf("adapter request %s is not supported: %s", command, e.body)
			return
		}
		// breakpoint、thread、module などの event は、最初の範囲では使わない。
	}
}

// appendOutput は、デバッグ対象の出力を、セッションの写し（出力の区画）へ書き足す（基本設計 6.4。FR-291）。
// category は DAP の output の event の category で、stderr は diagnostic.error、console と important は comment の色で書き足す（仮）。
// 写しが出力の区画に結びついていれば view/append で送り、ペインを閉じている間は写しにだけ足す（FR-273）。
// 改行の \r\n は \n にし、\n の前でない \r も \n にする（normalizeCR）。
//
// req: FR-291
func (s *session) appendOutput(text, category string) {
	text = s.normalizeCR(category, s.stripEscapes(category, text))
	style := ""
	switch category {
	case "stderr":
		style = "diagnostic.error"
	case "console", "important":
		style = "comment"
	}
	if err := s.output.Append(text, style); err != nil {
		s.d.logf("output log: %v", err)
	}
	if tap := s.d.outputTap; tap != nil {
		tap(text)
	}
}

// appendStream は、アダプターの標準出力と標準エラー出力（clientSocket の dlv dap がデバッグ対象の出力を書く所）を書き足す。
func (s *session) appendStream(text string) { s.appendOutput(text, "") }

// stripEscapes は、出力から端末の制御の並び（ESC で始まるもの。pytest や開発用のサーバーが書く SGR の色 \x1b[31m など）を取り除く
// （PR #423 のレビューの推奨 2）。色に直さないのは、view/append の highlights は本体の色の表の名前（7.1）しか持てず、
// 表に端末の 16 色に当たる名前が無いためである。並びが塊の境目で途切れたら、残りを覚えて、同じ category の次の塊と一緒に取り除く。
// 取り除く並びの形は escapeEnd にある。
func (s *session) stripEscapes(category, text string) string {
	s.crMu.Lock()
	defer s.crMu.Unlock()
	if p := s.escPending[category]; p != "" {
		text = p + text
		delete(s.escPending, category)
	}
	if !strings.Contains(text, "\x1b") {
		return text
	}
	out, rest := stripEscapeSeqs(text)
	if rest != "" {
		if s.escPending == nil {
			s.escPending = map[string]string{}
		}
		s.escPending[category] = rest
	}
	return out
}

// normalizeCR は、出力の改行の \r を扱う（PR #405 の未確認事項の決め）。\r\n は \n にし、\n の前でない \r（進み具合の表示が行を
// 書き直すもの）も \n にする。写しと本体の行は \r を ^M で出すうえ、行の書き直しはできないので、書き直した行を次の行に並べる。
// 塊が \r で終わったときは \n にしておき、次の塊（同じ category）の先頭の \n を捨てる。\r\n が塊の境目で分かれても行が増えない。
func (s *session) normalizeCR(category, text string) string {
	s.crMu.Lock()
	defer s.crMu.Unlock()
	if s.crPending[category] {
		text = strings.TrimPrefix(text, "\n")
		delete(s.crPending, category)
	}
	if !strings.Contains(text, "\r") {
		return text
	}
	if strings.HasSuffix(text, "\r") {
		if s.crPending == nil {
			s.crPending = map[string]bool{}
		}
		s.crPending[category] = true
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	return strings.ReplaceAll(text, "\r", "\n")
}

// startChild は、アダプターからの startDebugging（seq の逆向きの request）を受けて、子のセッションを始める（FR-285。基本設計 6.4 の
// 「セッションと状態の分離」）。子のつなぎ方は spawnChild が決める。
// 子のセッションの接続ができたら受け付けたことを、つなげなければ失敗を応答する（session.start と replyStart）。
// 引数の誤りと、このセッションが終わるところでは、子を作らずに失敗を応答する。
//
// req: FR-285
func (s *session) startChild(seq int, body json.RawMessage) {
	c := s.getConn()
	if c == nil {
		return
	}
	reply := func(err error) {
		if rerr := c.respond(seq, "startDebugging", err); rerr != nil {
			s.d.logf("session %d: respond to startDebugging: %v", s.id, rerr)
		}
	}
	var args startDebuggingArguments
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	if err := dec.Decode(&args); err != nil || args.Configuration == nil {
		s.d.logf("session %d: invalid startDebugging arguments: %s", s.id, body)
		reply(errors.New("invalid arguments"))
		return
	}
	if args.Request != "launch" && args.Request != "attach" {
		s.d.logf("session %d: startDebugging request %q is not launch or attach", s.id, args.Request)
		reply(fmt.Errorf("request %q is not launch or attach", args.Request))
		return
	}
	d := s.d
	d.mu.Lock()
	if s.closing || s.stopping.Load() || !slices.Contains(d.sessions, s) {
		d.mu.Unlock()
		reply(errors.New("the parent session is ending"))
		return
	}
	child, err := spawnChild(d, s, args.Request, args.Configuration)
	if err != nil {
		d.mu.Unlock()
		reply(err)
		d.showError(fmt.Sprintf("アダプター %s が求めた子のセッションを始められない: %v", s.spec.adapter.name, err))
		return
	}
	child.reply = reply
	d.addSessionLocked(child)
	d.mu.Unlock()
	go child.run()
}

// stopped は、stopped の event を処理する。止まったスレッドを選び、実行位置の印を付ける。
// 今のセッションが止まっていなければ、このセッションを今のセッションにし、先頭のフレームの位置へカーソルを移す（markStopped）。
// stackTrace の応答が届くまでに世代が進んだら（続けた、選び直した。FR-287）、表示に使わずに捨てる。その後もこの停止のまま
// 止まっていれば（選び直した）、stackTrace を送り直して表示する（FR-512）。
//
// req: FR-512
func (s *session) stopped(body *stoppedEvent) {
	if len(body.HitBreakpointIDs) > 0 {
		s.d.breakpointsHit(s, body.HitBreakpointIDs)
	}
	st := s.d.markStopped(s, body.ThreadID, body.Reason)
	ctx, cancel := context.WithTimeout(s.eventCtx, s.d.timeouts.request)
	defer cancel()
	// 動いている間に送れなかった例外のフィルターは、止まった位置を出した後に送り直す（どの道で戻っても）。
	defer s.resendExceptionBreakpoints(ctx)
	if !st.hasThread {
		// stopped の event に threadId が無い。threads の最初のスレッドを、止まったスレッドとする。
		tid, err := s.firstThread(ctx)
		if err != nil {
			s.d.logf("threads: %v", err)
		}
		s.d.resolveStopThread(s, st, tid, err == nil)
	}
	for !s.showStop(ctx, st) {
		if !s.d.renewStop(s, st) {
			s.d.logf("session %d: the debuggee resumed or the session ended before the stop was shown; dropped", s.id)
			return
		}
	}
	if st.unnoticed {
		s.noticeSwitchedStop(ctx, st)
	}
	if body.Reason == "exception" && st.hasThread {
		// 例外の中身は、止まった位置を出し終えた後に読む（止まった位置の stackTrace を先に送る取り決め。PR #423）。
		s.showException(ctx, st, body)
	}
}

// noticeSwitchedStop は、止まったスレッドの名前を読み、停止 st の知らせに、送り先のスレッドが替わったことを添えて出す。
// この停止の実行位置の印とカーソルの移動を済ませた後に呼ぶ。event を処理する goroutine の中で名前の応答を待つので、
// 待つ間に届いた event（次の停止など）の処理は、応答か timeouts.name まで遅れる。
//
// 名前を待つ間に s が動き出したか終わったら、何も出さない。s.stopState.picked は残るので、次の停止で知らせる。
// 待つ間に利用者が選び直したら、停止の知らせは出し、替わったことは、今も替わっているときだけ添える。
//
// req: FR-512
func (s *session) noticeSwitchedStop(ctx context.Context, st *stopInfo) {
	name := s.threadName(ctx, st.thread)
	d := s.d
	d.mu.Lock()
	if !s.stopState.halted || s.ending.Load() || !slices.Contains(d.sessions, s) {
		d.mu.Unlock()
		d.logf("session %d: the debuggee resumed or the session ended before the stop was reported; dropped", s.id)
		return
	}
	st.gen = s.gen.Load()
	if d.switchedLocked(s, st) {
		st.switched = "。送り先: " + s.stopState.picked.name + "→" + name
		s.stopState.clearPicked()
	}
	text := d.stoppedTextLocked(s, st)
	d.mu.Unlock()
	d.showInfo(text)
}

// showStop は、停止 st の位置を stackTrace で読んで表示する。表示する前に s の世代が st.gen から進んだら、何も表示せずに
// false を返す（FR-287）。
//
// req: FR-287
func (s *session) showStop(ctx context.Context, st *stopInfo) bool {
	if !st.hasThread {
		return s.d.stoppedWithoutSource(s, st)
	}
	var res stackTraceResponse
	err := s.callGen(ctx, st.gen, "stackTrace", stackTraceArguments{ThreadID: st.thread, StartFrame: 0, Levels: 1}, &res)
	if errors.Is(err, errStale) {
		s.d.logf("session %d: stackTrace for thread %d: response arrived after the selection changed; dropped", s.id, st.thread)
		return false
	}
	if err != nil {
		s.d.logf("stackTrace: %v", err)
	}
	if err != nil || len(res.StackFrames) == 0 || res.StackFrames[0].Source == nil || res.StackFrames[0].Source.Path == "" {
		return s.d.stoppedWithoutSource(s, st)
	}
	f := res.StackFrames[0]
	return s.d.showStopped(ctx, s, st, f.ID, f.Source.Path, fromDAPLine(f.Line, linesStartAt1), f.Column)
}

// dapEvent は、受け取った 1 件の event か、逆向きの request である。
type dapEvent struct {
	name string
	body json.RawMessage
	// seq は、逆向きの request の seq である（応答に使う）。event では 0。
	seq int
}

// eventQueue は、読み取りの goroutine から event を処理する goroutine へ渡す、上限の無い列である。
// 読み取りの goroutine を止めない（応答を読み続ける）ために、積む側は待たない。
type eventQueue struct {
	mu     sync.Mutex
	items  []dapEvent
	closed bool
	wake   chan struct{}
}

func newEventQueue() *eventQueue { return &eventQueue{wake: make(chan struct{}, 1)} }

func (q *eventQueue) push(e dapEvent) {
	q.mu.Lock()
	q.items = append(q.items, e)
	q.mu.Unlock()
	q.signal()
}

func (q *eventQueue) signal() {
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

// close は、列を閉じる。残っている event は捨てずに pop で返し、空になったら pop は false を返す。
func (q *eventQueue) close() {
	q.mu.Lock()
	q.closed = true
	q.mu.Unlock()
	q.signal()
}

func (q *eventQueue) pop() (dapEvent, bool) {
	for {
		q.mu.Lock()
		if len(q.items) > 0 {
			e := q.items[0]
			q.items[0] = dapEvent{}
			q.items = q.items[1:]
			q.mu.Unlock()
			return e, true
		}
		closed := q.closed
		q.mu.Unlock()
		if closed {
			return dapEvent{}, false
		}
		<-q.wake
	}
}
