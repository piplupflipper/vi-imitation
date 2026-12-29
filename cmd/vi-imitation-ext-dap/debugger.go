package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/ext/server"
)

// providedOps は、この拡張機能が引き受ける本体の操作である（基本設計 5.5。FR-94）。
// 宣言ファイル manifest.json の provides と揃える（TestManifest）。
// debug.toggleUI は、DAP のペイン（FR-108）を開け閉めする（pane.go）。
var providedOps = []ext.Operation{
	ext.OpBreakpointToggle, ext.OpBreakpointConditional, ext.OpBreakpointClear,
	ext.OpDebugContinue, ext.OpDebugPause, ext.OpDebugTerminate, ext.OpDebugRestart, ext.OpDebugRunLast,
	ext.OpDebugStepOver, ext.OpDebugStepIn, ext.OpDebugStepOut, ext.OpDebugToggleUI,
	ext.OpDebugEvaluate, ext.OpDebugWatch,
}

// timeouts は、待つ時間の上限である。値は仮で、テストが短くする。
type timeouts struct {
	// initialize は、ソケットへの接続と initialize の応答を待つ時間である。
	initialize time.Duration
	// launch は、launch の応答を待つ時間である。delve は launch でデバッグ対象をビルドするので長く取る。
	launch time.Duration
	// stop は、disconnect の応答と子プロセスの終了を待つ時間である。disconnect の応答を受けた後（応答の前に接続が終わった後も）の
	// 子プロセスの終了は、stop でなく hurry まで待つ（session.hurryEnd。#677）。
	stop time.Duration
	// hurry は、後始末を早めるとき（session.hurryEnd）に、アダプターへの接続を閉じてから、アダプターが自分で終わるのを待つ時間である。
	// 過ぎたら、拡張機能が起動したアダプターを強制終了する（#677。値は仮）。
	hurry time.Duration
	// request は、その他の request（本体への editor/open、DAP の stackTrace など）の応答を待つ時間である。
	request time.Duration
	// name は、停止の知らせに添えるスレッドの名前（session.threadName の threads）を待つ時間である。その停止の実行位置の印と
	// カーソルの移動は、待つ前に済ませる。待つ間は、その停止の知らせ（例外の知らせを含む）と、同じセッションに届いた event の処理が遅れる。
	// 待つ間に続行かステップ実行を打つと、次の停止の印、カーソルの移動、知らせも遅れる。
	name time.Duration
}

func defaultTimeouts() timeouts {
	return timeouts{
		initialize: 10 * time.Second, launch: 120 * time.Second, stop: 5 * time.Second, hurry: time.Second, request: 10 * time.Second,
		name: time.Second,
	}
}

// bufState は、開いているバッファの番号と、複製のバージョン番号である。
type bufState struct {
	id      ext.BufferID
	version ext.Version
}

// debugger は、DAP の拡張機能の状態である。
//
// ブレークポイントは、ファイルの絶対パスごとに持つ（基本設計 6.4、6.7 のバッファのパス）。
// バッファを閉じても、デバッグを終えても消さない。開いていないファイルのもの（ほかの拡張機能が breakpoint/edit で置いたもの。#721）も
// 同じく持ち、デバッグ中なら setBreakpoints で送る。印（sign/set）は開いているバッファにだけ送り、開いたときに送る（onBufferOpen。FR-444）。
//
// 状態は mu で守る。Server のループ（コマンドのハンドラーとフック）と、デバッグの goroutine（session）の両方から触る。
// mu を持ったまま待つ処理（DAP や本体への request）を行わない。
// sign/set は応答を待たない通知なので mu を持ったまま送り、同じバッファの一覧が送った順に届くようにする。
type debugger struct {
	srv      *server.Server
	settings settings
	timeouts timeouts
	logger   *log.Logger

	mu sync.Mutex
	// bps は、ファイルのパスから、行の昇順のブレークポイントの列への対応である。
	bps map[string][]bp
	// gens は、ファイルのパスごとの、ブレークポイントの列を変えた回数である。
	// setBreakpoints の応答を受け取ったとき、送った後に列が変わっていれば応答を捨てるのに使う。
	gens map[string]uint64
	// buffers は、開いているバッファのパスから、番号とバージョン番号への対応である。
	buffers map[string]bufState
	// paths は、開いているバッファの番号からパスへの対応である。
	paths map[ext.BufferID]string
	// sessions は、動いているセッション（最上位のセッションと子のセッション）を、始めた順に並べたものである（FR-285）。
	// 最上位のセッションは一度に 1 つで、デバッグ中かどうかは sessions が空でないかで決める。
	sessions []*session
	// cur は、今のセッション（止まったときに今のセッションが無いか動いていたセッション。markStopped と targetLocked。
	// selectSession で選び直せる）である。sessions が空なら nil。
	cur *session
	// nextID は、次に振るセッションの番号である。
	nextID int
	// bpRes は、ファイルのパスごとの、セッションごとの最後の setBreakpoints の応答である（applyBreakpoints）。
	bpRes map[string]map[*session]bpResult
	// onSelect は、今のセッションか、その選んでいるスレッドかフレームが変わったときに呼ぶ関数である（後の issue のデバッグのペインが使う）。
	// mu を持たずに呼ぶ。nil なら呼ばない。
	onSelect func(selection)
	// shutdownOnce は、shutdown の後始末を 1 回だけ行うためのものである。
	shutdownOnce sync.Once
	// last は、最後に始めたデバッグの、値を決め終えた構成とアダプターの起動の方法である。まだ始めていなければ nil。
	last *runSpec
	// preparing は、デバッグを始める準備の途中の仕事である。無ければ nil。
	// すべてのセッションが終わりかけ（ending）の間に debug.continue を受けたときは、セッションが残ったまま準備を始める（#677）。
	preparing *prepJob
	// afterEnd は、すべてのセッションが終わりかけの間に debug.continue で頼まれ、前のデバッグの後始末（sessionEnded）の後に
	// 始める次のデバッグである（#677）。無ければ nil。
	afterEnd *afterEndJob
	// lingering は、アダプターが終わった後も、デバッグ対象が置いていった子孫を止めずに残している見張り（lingerAdapter）である（#677）。
	lingering map[*adapterProc]struct{}
	// pickers は、開いている一覧（picker.go）の知らせの受け口である。
	pickers pickers
	// apiVersion は、本体の拡張機能 API の版（initialize の apiVersion）である。apiWarned は、古いことを知らせたことを表す。
	apiVersion string
	apiWarned  bool
	// compoundsShown は、compounds を扱えないことを知らせた launch.json のパスである（拡張機能のプロセスが動いている間に 2 回出さない）。
	compoundsShown map[string]bool
	// restartPending は、debug.restart で止めたセッションが終わったら、last で始め直すことを表す。
	restartPending bool
	// stopWaiter は、再生中（sync）に呼ばれた、デバッグ対象を動かす操作の応答の受け口である（waitStopLocked）。
	// 次の停止（showStopped、stoppedWithoutSource）かデバッグの終わり（sessionEnded）で結果を届ける。無ければ nil。
	stopWaiter *waiter
	// waitScope は、stopWaiter が待つセッションである。そのセッションか、その子孫のセッションの停止と、そのセッションの終わりで結果を届ける。
	// nil なら、どのセッションの停止でも届ける（debug.restart で、始め直すセッションをまだ作っていない間）。
	waitScope *session
	// waitTree は、waitScope の子孫のセッションの停止でも結果を届けるかである（開始と restart）。
	waitTree bool
	// pane は、デバッグの情報を出すペインである（pane.go。FR-108）。作った後は変えない。
	pane *pane
	// eval は、エディタの側からの式の評価と、その値のポップアップである（evaluate.go。FR-481）。作った後は変えない。
	eval *evaluator
	// outLogs は、今のデバッグ（最後に始めた最上位のセッションとその子孫）のセッションを、始めた順に並べたものである。
	// 終わったセッションも、次に最上位のセッションを始めるまで残し、出力の区画でその出力の写しを読めるようにする（FR-291）。
	outLogs []*session
	// outputTap は、テストが、セッションの出力の写しに足したテキストを受け取る関数である。nil なら呼ばない。作った後は変えない。
	outputTap func(text string)
	// processes は、${pickProcess} の一覧に出すプロセスを返す関数である（既定は listProcesses）。テストが偽の一覧に替える。
	processes func() ([]process, error)
	// excEnabled は、アダプターの名前ごとの、利用者が例外の区画で切り替えた例外のフィルターの有効と無効である（FR-294。exceptions.go）。
	// 拡張機能のプロセスが動いている間、次のセッションの開始でも送る。
	excEnabled map[string]map[string]bool
	// excFilters は、アダプターの名前ごとの、最後に initialize の応答で受けた例外のフィルターである。excLast は、最後に受けたアダプターの名前で、
	// セッションが無いときに例外の区画に出す。
	excFilters map[string][]exceptionFilter
	excLast    string
}

func newDebugger() *debugger {
	d := &debugger{
		settings: defaultSettings(),
		timeouts: defaultTimeouts(),
		logger:   log.New(os.Stderr, "vi-imitation-ext-dap: ", log.LstdFlags),
		bps:      make(map[string][]bp),
		gens:     make(map[string]uint64),
		buffers:  make(map[string]bufState),
		paths:    make(map[ext.BufferID]string),
		bpRes:    make(map[string]map[*session]bpResult),
		pickers: pickers{
			waiting: make(map[ext.ViewID]chan server.ViewEvent),
			early:   make(map[ext.ViewID][]server.ViewEvent),
		},
		compoundsShown: make(map[string]bool),
		lingering:      make(map[*adapterProc]struct{}),
		processes:      listProcesses,
	}
	d.srv = d.newServer()
	d.eval = newEvaluator(d)
	d.pane = newPane(d)
	// 今のセッションが替わったら、出力の区画に出すセッションを合わせる。スレッドとスコープの区画の印は、選び直し（choose）と、
	// 止まった位置を出した後（showStopped）で付ける（止まったときにここで付けると、止まった位置の stackTrace より先に読む）。
	// 例外の区画は今のセッションのアダプターのフィルターを出すので、今のセッションが替わったら作り直す（PR #425 のレビューの推奨 5）。
	d.onSelect = func(selection) { d.pane.markDirty(secConsole, secExceptions) }
	go d.pane.run()
	return d
}

// newServer は、コマンドとフックを登録した Server を作る。
func (d *debugger) newServer() *server.Server {
	s := server.New()
	s.ErrorLog = d.logger
	s.OnInitialize(d.onInitialize)
	s.OnBufferOpen(d.onBufferOpen)
	s.OnBufferChange(d.onBufferChange)
	s.OnBufferClose(d.onBufferClose)
	s.OnBufferDidSave(d.onBufferDidSave)
	s.OnView(d.onView)
	s.ProviderAsync(ext.OpBreakpointToggle, d.asyncProvider(d.noArgs(d.toggleBreakpoint)))
	s.ProviderAsync(ext.OpBreakpointConditional, d.asyncProvider(d.conditionalBreakpoint))
	s.ProviderAsync(ext.OpBreakpointClear, d.asyncProvider(d.noArgs(d.clearBreakpoints)))
	s.ProviderAsync(ext.OpDebugContinue, d.asyncProvider(d.noArgs(d.continueOrStart)))
	s.ProviderAsync(ext.OpDebugPause, d.asyncProvider(d.noArgs(d.pause)))
	s.ProviderAsync(ext.OpDebugTerminate, d.asyncProvider(d.noArgs(d.stop)))
	s.ProviderAsync(ext.OpDebugRestart, d.asyncProvider(d.noArgs(d.restart)))
	s.ProviderAsync(ext.OpDebugRunLast, d.asyncProvider(d.noArgs(d.runLast)))
	for _, op := range []ext.Operation{ext.OpDebugStepOver, ext.OpDebugStepIn, ext.OpDebugStepOut} {
		s.ProviderAsync(op, d.asyncProvider(d.noArgs(d.resume)))
	}
	s.ProviderAsync(ext.OpDebugToggleUI, d.asyncProvider(d.noArgs(d.toggleUI)))
	s.ProviderAsync(ext.OpDebugEvaluate, d.asyncProvider(d.evaluate))
	s.ProviderAsync(ext.OpDebugWatch, d.asyncProvider(d.watch))
	s.ConsoleCompleteAsync(d.onConsoleComplete)
	s.OnBreakpointApply(d.applyBreakpointEdit)
	s.OnDebugRun(d.runConfiguration)
	s.OnShutdown(func(context.Context, *server.ShutdownEvent) { d.shutdown() })
	return s
}

func (d *debugger) logf(format string, args ...any) { d.logger.Printf(format, args...) }

func (d *debugger) showInfo(text string) {
	if err := d.srv.ShowMessage(ext.MessageInfo, text); err != nil {
		d.logf("message/show: %v", err)
	}
}

func (d *debugger) showError(text string) {
	if err := d.srv.ShowMessage(ext.MessageError, text); err != nil {
		d.logf("message/show: %v", err)
	}
}

// fail は、操作を失敗させ、理由を利用者へ表示する。
func (d *debugger) fail(text string) (ext.ProviderInvokeResult, *waiter) {
	d.showError(text)
	return ext.ProviderInvokeResult{OK: false}, nil
}

// ok は、すぐに成功で応答する結果である。
func ok() (ext.ProviderInvokeResult, *waiter) { return ext.ProviderInvokeResult{OK: true}, nil }

// argsText は、provider/invoke の args のうち、コマンドラインから呼んだときの引数の文字列（ext.ProviderArgs の Text）を返す。
func argsText(p *ext.ProviderInvokeParams) (string, error) {
	var a ext.ProviderArgs
	if len(p.Args) > 0 {
		if err := json.Unmarshal(p.Args, &a); err != nil {
			return "", err
		}
	}
	return a.Text, nil
}

// noArgs は、引数を取らない操作のハンドラー h を包む。
// コマンドラインから引数を付けて呼んだ（:debug.continue foo）ら、h を呼ばずに、引数を取らないことを知らせて失敗させる。
// 引数の形は ACP の拡張機能（acp.prompt の {"text":"..."}）と揃える。
func (d *debugger) noArgs(h opHandler) opHandler {
	return func(ctx context.Context, b *server.Buffer, p *ext.ProviderInvokeParams) (ext.ProviderInvokeResult, *waiter) {
		text, err := argsText(p)
		if err != nil {
			return d.fail(fmt.Sprintf("%s: 引数を読めない: %v", p.Operation, err))
		}
		if strings.TrimSpace(text) != "" {
			return d.fail(fmt.Sprintf("%s: 引数を取らない", p.Operation))
		}
		return h(ctx, b, p)
	}
}

// toggleUI は、デバッグの情報のペインを開け閉めする（本体の操作 debug.toggleUI。FR-277）。閉じてもデバッグは止めない。
// pane/open は応答を待つので、ペインの goroutine で行い、受け付けたことだけを応答する（再生中も同じ）。
//
// req: FR-277
func (d *debugger) toggleUI(context.Context, *server.Buffer, *ext.ProviderInvokeParams) (ext.ProviderInvokeResult, *waiter) {
	d.pane.toggle()
	return ok()
}

// watch は、カーソルの位置か選んだ範囲の式を、ウォッチ式の区画の末尾に足す（本体の操作 debug.watch）。式の取り出し方は expression にあり、
// debug.evaluate と同じである。デバッグしていない間も足せる。ペインは開かない。
//
// req: FR-483
func (d *debugger) watch(_ context.Context, b *server.Buffer, p *ext.ProviderInvokeParams) (ext.ProviderInvokeResult, *waiter) {
	expr, err := expression(b, p)
	if errors.Is(err, errNoText) {
		return ext.ProviderInvokeResult{OK: false}, nil
	}
	if err != nil {
		return d.fail(err.Error())
	}
	d.pane.addWatch(expr)
	return ok()
}

// minAPIVersion は、この拡張機能が要る本体の拡張機能 API の版である（基本設計 1.4 の「古い本体での標準の拡張機能」。FR-306）。
// 値は、使うメッセージのうち最後に足したものの版で、今はウォッチ式の区画の c でレジスターへ値を入れる register/set と、
// view/key の register（API 0.25.0。FR-311、FR-315）である。REPL の区画の入力の行の補完（部品の complete と console/complete。FR-310）は
// 0.24.0、切り替えの部品（pane/open の switcher、子を指す view/update、view/childSelect、popupKeys の children と
// 子を切り替える action）は 0.23.0、view/append と server.TextLog は 0.20.0、input/ask は 0.21.0、progress/report（resolveCommand の進み具合）は 0.14.0、
// pane/open の center と closeOnSelect（構成の候補と ${pickProcess} の一覧）は 0.10.0、editor/state の workDir は 0.9.0 で足した。
const minAPIVersion = "0.25.0"

// apiSupported は、本体の拡張機能 API の版が minAPIVersion 以上かを返す。
// 足りなければ、最初の 1 回だけ要る版をメッセージの行に出す。操作は、段階 2 の取り決めだけを使うものも含めてすべて断る（基本設計 1.4）。
// 前の形（1 つの部品のペイン）には代えない。
//
// req: FR-306
func (d *debugger) apiSupported(op ext.Operation) bool {
	d.mu.Lock()
	old := ext.VersionLess(d.apiVersion, minAPIVersion)
	first := old && !d.apiWarned
	if first {
		d.apiWarned = true
	}
	version := d.apiVersion
	d.mu.Unlock()
	if first {
		d.showError(fmt.Sprintf("DAP の拡張機能には本体の拡張機能 API %s 以上が要ります（この本体は %s）", minAPIVersion, version))
	}
	if old {
		d.logf("%s: refused (host API %s < %s)", op, version, minAPIVersion)
	}
	return !old
}

func (d *debugger) onInitialize(_ context.Context, e *server.InitializeEvent) error {
	d.mu.Lock()
	d.apiVersion = e.APIVersion
	d.mu.Unlock()
	s, err := parseSettings(e.Settings)
	if err != nil {
		return fmt.Errorf("invalid settings: %w", err)
	}
	d.mu.Lock()
	d.settings = s
	d.mu.Unlock()
	return nil
}

// onBufferOpen は、開いたバッファのパスを覚え、そのファイルにブレークポイントか実行位置があれば印を送る。
// 開いていない間に置いたもの（breakpoint/apply。#721）と、閉じた後も持ち続けたものの印は、ここで出る。
//
// req: FR-444
func (d *debugger) onBufferOpen(_ context.Context, e *server.BufferOpenEvent) {
	path := e.Buffer.Path()
	if path == "" {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.buffers[path] = bufState{id: e.Buffer.ID(), version: e.Buffer.Version()}
	d.paths[e.Buffer.ID()] = path
	if len(d.bps[path]) > 0 || slices.ContainsFunc(d.sessions, func(s *session) bool { return s.exec != nil && s.exec.path == path }) {
		d.publishLocked(path)
	}
}

// onBufferChange は、編集に合わせて、ブレークポイントと実行位置の行をずらす（基本設計 6.4 のブレークポイントの位置の追従）。
// 本体も印の行を同じ規則でずらす（基本設計 6.7）ので、sign/set は送り直さない。
// デバッグアダプターへは、保存したときに送り直す（onBufferDidSave）。
func (d *debugger) onBufferChange(_ context.Context, e *server.BufferChangeEvent) {
	d.mu.Lock()
	defer d.mu.Unlock()
	path, ok := d.paths[e.Buffer.ID()]
	if !ok {
		return
	}
	d.buffers[path] = bufState{id: e.Buffer.ID(), version: e.ToVersion}
	if bps := d.bps[path]; len(bps) > 0 {
		d.bps[path] = shiftBreakpoints(bps, e.Edits)
		d.gens[path]++
	}
	for _, s := range d.sessions {
		if s.exec != nil && s.exec.path == path {
			for _, ed := range e.Edits {
				s.exec.line = shiftLine(s.exec.line, ed)
			}
		}
	}
}

func (d *debugger) onBufferClose(_ context.Context, e *server.BufferCloseEvent) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if path, ok := d.paths[e.Buffer]; ok {
		delete(d.paths, e.Buffer)
		delete(d.buffers, path)
	}
}

// onBufferDidSave は、デバッグ中なら、保存したファイルのブレークポイントを setBreakpoints で送り直す（基本設計 6.4）。
// 保存まで送り直さないのは、デバッグ対象が実行するのは保存されたファイルだからである。
func (d *debugger) onBufferDidSave(_ context.Context, e *server.BufferDidSaveEvent) {
	path := e.Params.Path
	if path == "" && e.Buffer != nil {
		path = e.Buffer.Path()
	}
	if path == "" {
		return
	}
	d.mu.Lock()
	targets := d.configuredLocked()
	d.mu.Unlock()
	for _, s := range targets {
		go d.sendBreakpoints(s, path) //nolint:gosec // G118: ハンドラーとフックの ctx は戻ると無効になるので引き継がない
	}
}
