// Package server は、編集の状態を持つ側（server）である（基本設計 1.2、2 章。FR-58）。
//
// server は internal/editor のイベントループを持ち、client との接続（protocol.ServerConn）から届いたキーをイベントループへ渡し、
// イベントループが組み立てた画面とクリップボードへの書き込みを client へ送る。
// 端末は持たない。端末の raw モード、キーの解読、画面の出力は client（internal/client）が持つ。
//
// # 編集の client
//
// 複数の編集の client を同時に繋ぐ（FR-58、FR-62）。最初の client は、1 つのプロセスの中の接続（protocol.Pipe。FR-60 の構成）でも、
// server のソケット（protocol.NewServerSocket。Listen で待ち受ける）でもよい（Serve）。
// 2 つ目からの client は server のソケットで受け付け、editor.Editor.Attach でイベントループへ渡す。
// 1 つのプロセスの構成でも server のソケットを待ち受け（基本設計 1.2）、ソケットで繋いだ編集の client を受け付ける。
// 待つだけの client（FR-83）は、server のソケットで受け付け、editor.Editor.Wait でファイルを開かせて、タブが閉じられるまで繋いでおく（serveWait）。
// 部品の client（FR-67、FR-115）は、server のソケットで受け付け、editor.Editor.AttachComponent で、その部品を開いた元の編集の client に繋ぐ
// （component.go）。server は、端末多重化ソフトの層で部品の client を起動する関数を editor.Config.OpenPopup と OpenPane に入れる。
// :terminal.popup（FR-168）のコマンドを端末多重化ソフトのポップアップで動かす関数は、editor.Config.RunPopup に入れる（component.go の runPopup）。
//
// # 端末の受け渡し
//
// :! と権限を上げた保存（FR-79、FR-80、FR-117）では、イベントループが clientTerm の editor.TerminalHandover を呼び、
// client へ protocol.TerminalRun などを送る。client の返事（protocol.TerminalDone、TerminalReleased）は、キーと同じ列で
// editor.TermEvent の Terminal としてイベントループへ渡す。
// シェルの背面へ移すこと（<C-z>、:suspend。FR-453）も同じ形で、editor.TerminalSuspender が protocol.TerminalSuspend を送り、
// client は続いた後に TerminalSuspended を返す。
//
// client ごとに識別子（editor.ClientID）を割り当て、接続 1 つを editor.Terminal の口（clientTerm）にする。
// イベントループは client ごとの画面の大きさで描き、client ごとの clientTerm へ渡す（internal/editor の clients.go）。
// client が :q で最後のタブを閉じたら、イベントループが clientTerm.Exit を呼び、その接続へ終わりの知らせを送って閉じる。
// 最後の client が終わったら、イベントループ（editor.Editor.Run）が戻り、Serve が戻る（FR-61）。
//
// # 並行処理
//
// 編集の状態は、Run と Serve を呼んだ goroutine（イベントループ）だけが触る（基本設計 2.1）。
// client の接続の読み取りは別の goroutine で行い、イベントをチャネルでイベントループへ送る。
// client への送信も別の goroutine で行う。イベントループは画面とクリップボードへの書き込みを client ごとの置き場に入れるだけで、送り終えるのを待たない。
// 画面は最新の 1 つだけを置き、送る前に次の画面が来たら古い方を捨てる。クリップボードへの書き込みは捨てずに順に送る。
// こうすると、読み取りの遅い client があっても、イベントループは止まらない（PR #187 のレビューの推奨 2）。
//
// # 層
//
// internal/editor と internal/protocol を import するので、その上の層に置く。
// internal/client と同じ層で、互いに import しない。両者をつなぐのは cmd/vi-imitation である。
package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/editor"
	"github.com/piplupflipper/vi-imitation/internal/mux"
	"github.com/piplupflipper/vi-imitation/internal/protocol"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// flushTimeout は、Run が終わるときに、client へまだ送っていないクリップボードへの書き込みを送り終えるのを待つ上限である。
// 超えたら接続を閉じる（読まない client で server が終われなくならないため）。
const flushTimeout = time.Second

// helloTimeout は、server のソケットで受け付けた接続が Hello を送るのを待つ上限である（仮）。
// Hello に続く標準入力の中身（FR-158）を受けている間は、何も読めない時間がこれを超えるまで待つ（helloContext）。
// 超えたら接続を閉じ、次の接続を待つ（Hello を送らない接続で、編集の client を受け付けられなくならないため）。
const helloTimeout = 5 * time.Second

// ErrUnexpectedHello は、client の最初のメッセージが、編集の client の Hello でなかったことを表す。
var ErrUnexpectedHello = errors.New("server: first message is not a hello from an edit client")

// ErrNoClient は、Serve が FirstClientTimeout の間に編集の client を 1 つも繋げなかったことを表す。
var ErrNoClient = errors.New("server: no edit client connected in time")

// Server は、編集の状態を持つ側である。New で作り、Open で起動の引数のファイルを開き、Run か Serve で client を繋いで動かし、Close で拡張機能を止める。
type Server struct {
	// FirstClientTimeout は、ソケットだけで待つ Serve（first が nil）が、最初の編集の client の Hello を待つ上限である。
	// 超えたら ErrNoClient で戻る。0 なら待ち続ける。
	// 時間は、受け付けた接続のどれからも何も読めない時間で数える（Hello に続く標準入力の中身を受けている間は延ばす。FR-158）。
	// client が自動で起動した server（-server）が、起動の途中で client が終わったとき（kill -9、ペインを閉じた）に、
	// 誰も繋がないまま残らないようにする（FR-61。PR #207 のレビューの必須 2）。Serve の前に設定する。
	FirstClientTimeout time.Duration

	ed *editor.Editor
	// client は、最初に繋ぐ編集の client である（editor.New に渡した端末）。Run か Serve で繋ぐ。
	client  *clientTerm
	onPanic func()
	nextID  atomic.Uint64
	log     *slog.Logger

	// mu は terms を守る。
	mu sync.Mutex
	// terms は、繋いだ編集の client のすべてである。Serve の終わりに、まだ終わっていない client へ終わりの知らせを送る。
	terms []*clientTerm
	// sock は、Serve が待ち受けるソケットのパス（string）である。:diffsplit で開くペインの client に渡す（diffsplit.go）。
	sock atomic.Value
	// muxCtx は、端末多重化ソフトの層の操作（ペインの分割）に渡す ctx の元で、Close で取り消す（muxStop）。
	// herdr app の mod の結果の待ち（最大 mux.HerdrAppWait）を、server の終わりで打ち切るためである（PR #441 のレビューの必須 1）。
	muxCtx  context.Context
	muxStop context.CancelFunc
	// appPopup は、herdr app の中の中央のポップアップの状態である（herdrpopup.go の herdrAppPopup）。
	appPopup herdrAppPopup
	// runPopups は、:terminal.popup のポップアップを開いた元のペイン（string）ごとの、開いた端末多重化ソフトの層（mux.Mux）である（runPopup）。
	// -remote（FR-342）の編集の client がポップアップの下の client にファイルを見せたときに、同じ層の ClosePopup で閉じる（closeRunPopup）。
	// tmux の層は、自分が開いたポップアップだけを覚えて閉じるので、開いた層そのものを残す。開くたびに置き換え、herdr app では窓のコマンドが終わったら消す。
	runPopups sync.Map
	// popupMu は shownPopups を守り、tmux のポップアップを開く処理と閉じる処理（closeComponentPopup）を 1 つずつにする。
	// display-popup -C は、誰が開いたポップアップかを問わず閉じるので、閉じる間に次のポップアップを開かせないためである。
	popupMu sync.Mutex
	// shownPopups は、tmux の元のペインごとの、最後に開いたポップアップである（openPopupRetry）。
	shownPopups map[string]shownPopup
	// relays は、herdr app の :terminal.popup の中継の ID（uint64）ごとの、中継が繋ぐのを待つ editor.PopupOptions.Relay（func(func([]byte))）である
	// （#517。relay.go）。runPopup が窓を開く前に入れ、中継が繋いだか、窓のコマンドが終わったら消す。
	relays sync.Map
	// relaySeq は、最後に付けた中継の ID である。
	relaySeq atomic.Uint64
	// tracer は、herdr app の調べるための記録の書き手である（herdrpopup.go）。Close の後は書かない。
	tracer herdrTracer
	// leftWidths は、herdr app の中で、見比べの版のペインを開き直すときに戻す幅を覚える（#735。leftwidth.go）。
	// herdr app の中で withMux が作る。ほかは nil で、どの操作も何もしない。
	leftWidths *leftWidths
	// layoutMu は、ペインの分割（splitPane と openPane。読む側）と、拡張機能の pane/resize（resizePanes。書く側）を分ける（#736。
	// PR #743 のレビューの推奨 2）。分割どうしは今までどおり並んで動き、pane/resize は処理中の分割の終わりを待ってから 1 つずつ動き、
	// pane/resize の間に頼まれた分割はその終わりを待つ。pane/resize が無いときの分割は待たない。
	layoutMu sync.RWMutex
	// muxMu は muxClosed を守る。muxOps は、端末多重化ソフトの層の操作（muxEnter から muxLeave まで）の途中のものである。
	// PrepareClose は muxClosed を立ててから muxOps を待ち、戻った後に hc などを呼ばない（PR #462 のレビューの必須 1）。
	muxMu     sync.Mutex
	muxClosed bool
	muxOps    sync.WaitGroup
	// prepareOnce は、PrepareClose の後始末を 1 回だけにする。
	prepareOnce sync.Once
	// attachGate は、attachLoop が後から繋いだ編集の client を一覧に足した後、イベントループへ足す（editor.Editor.Attach）前に呼ぶ関数である。
	// nil なら呼ばない。テストが、イベントループへ足す前に server が終わる順を作るために入れる（#625）。Serve の前に決める。
	attachGate func()
	// admitGate は、admit が受け付けた接続の Hello を待ち始める前（stage が admitAccepted）と、Hello を受けて種類を確かめた後
	// （stage が admitHello）に呼ぶ関数である。endGate は、Serve の終わりが一覧の client へ終わりの知らせを送った後、戻る（ソケットを閉じる）前に呼ぶ。
	// どちらも nil なら呼ばない。attachGate と同じく、テストが終わる途中の server に繋ぐ順を作るために入れる（#625）。Serve の前に決める。
	admitGate func(stage admitStage)
	endGate   func()
}

// admitStage は、admitGate を呼ぶ admit の段階である。
type admitStage int

const (
	// admitAccepted は、接続を受け付け、Hello を待ち始める前である。
	admitAccepted admitStage = iota
	// admitHello は、編集の client の Hello を受け、attachLoop へ渡す前である。
	admitHello
)

// errServerClosed は、server が終わった後に端末多重化ソフトの層の操作を頼まれたことを表す。
var errServerClosed = errors.New("server が終わった")

// muxEnter は、端末多重化ソフトの層の操作を始めてよければ数えて true を返す。Close の後は false を返す。true なら終わりに muxLeave を呼ぶ。
// 層の操作は editor の goroutine（requestPopup など）から呼ばれ、server の終わりと並んで動くので、Close がその終わりを待てるように数える。
func (s *Server) muxEnter() bool {
	s.muxMu.Lock()
	defer s.muxMu.Unlock()
	if s.muxClosed {
		return false
	}
	s.muxOps.Add(1)
	return true
}

// muxLeave は、muxEnter で数えた操作の終わりである。
func (s *Server) muxLeave() { s.muxOps.Done() }

// trace は、herdr app の調べるための記録を書く（目印のファイルがあるときだけ。Close の後は書かない）。
func (s *Server) trace(event string, kv ...any) { s.tracer.trace(event, kv...) }

// muxContext は、端末多重化ソフトの層の操作に渡す ctx の元を返す。New で作っていなければ（テスト）、取り消さない ctx を返す。
func (s *Server) muxContext() context.Context {
	if s.muxCtx == nil {
		return context.Background()
	}
	return s.muxCtx
}

// New は、cfg でイベントループ（editor.Editor）を作り、Server を返す。
// cfg.OnPanic は、server と、server が使う端末多重化ソフトの層（detectMux）が起こす goroutine の panic でも呼ぶ。
func New(cfg editor.Config) (*Server, error) {
	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}
	s := &Server{onPanic: cfg.OnPanic, log: logger}
	s.muxCtx, s.muxStop = context.WithCancel(context.Background())
	s.client = s.newTerm()
	ed, err := editor.New(s.client, s.withMux(cfg))
	if err != nil {
		s.muxStop()
		return nil, fmt.Errorf("server: %w", err)
	}
	s.ed = ed
	return s, nil
}

// withMux は、cfg の端末多重化ソフトの層を使う関数のうち、空のものに server の関数を入れて返す。
//
// herdr app（#440）の中の中央のポップアップは、mod に頼んで herdr app の窓に出す（#452）。mod が無いか古いときに開くたびに誤りを出さず、
// 部品のポップアップを client の画面の中に描き（FR-67）、:terminal.popup を :! と同じく動かすように、ポップアップを今開けるかを
// editor.Config.PopupReady で知らせる（herdrPopups）。OpenPopup と RunPopup と PopupReady は組で入れ、どれかを呼び出し側が入れていれば
// どれも入れない（テストの偽物の OpenPopup に、mod への問いを混ぜない）。PopupScreenWidth は入れない（herdr app の窓の大きさは画面の
// 論理ピクセルで決まり、端末の列数を前もって知る口が無い）。代わりに PopupLayoutInWindow を入れ、プレビューを出すかを窓の中の部品の client の
// 列数で決めさせる（#473）。
//
// req: FR-316, FR-326
func (s *Server) withMux(cfg editor.Config) editor.Config {
	if cfg.SplitPane == nil {
		cfg.SplitPane = s.splitPane
	}
	if cfg.OpenPane == nil {
		cfg.OpenPane = s.openPane
	}
	if cfg.ResizePanes == nil {
		// 拡張機能の pane/resize（#736）。端末多重化ソフトの外と herdr（CLI）では、対応していない誤りを返す。
		cfg.ResizePanes = s.resizePanes
	}
	if m, ok := s.detectMux().(mux.PopupStandby); ok {
		// 見比べの版のペインを開き直すときに戻す幅を覚える（#735）。
		s.leftWidths = newLeftWidths()
		if cfg.OpenPopup == nil && cfg.RunPopup == nil && cfg.PopupReady == nil {
			s.appPopup.popups = newHerdrPopups(s.log, s.muxContext, s.herdrPopupProbe)
			s.appPopup.popups.trace = s.trace
			s.appPopup.popups.onPanic = s.onPanic
			// mod が popup_show を知っていれば、中央のポップアップの部品の client を前もって起動して待たせる（#459。FR-332）。
			// tmux と CLI の herdr の中では作らない。
			s.appPopup.standby = s.newHerdrStandby(m)
			s.appPopup.popups.answered = func(ops []string) {
				s.appPopup.standby.setEnabled(slices.Contains(ops, mux.HerdrAppShowOp))
			}
			cfg.OpenPopup = s.openPopup
			cfg.RunPopup = s.runPopup
			cfg.PopupReady = s.appPopup.popups.Ready
			// 窓の中の部品の client が繋ぐまで、client の画面の中に描かない（画面の中に描いてから窓へ移るちらつきを出さない。#452）。
			cfg.PopupAwaitRemote = true
			// 中央のポップアップのプレビューを出すかを、元のペインの幅でなく窓の中の部品の client の列数で決める（#473）。
			cfg.PopupLayoutInWindow = true
			// :terminal.popup の窓のコマンドが終わるまで RunPopup が戻らず、その間は元の client のキーを編集に使わない（PR #453 の再レビューの必須 2）。
			cfg.RunPopupWaits = true
		}
		if cfg.CloseRunPopup == nil {
			cfg.CloseRunPopup = s.closeRunPopup
		}
		return cfg
	}
	if cfg.OpenPopup == nil {
		cfg.OpenPopup = s.openPopup
	}
	if cfg.PopupScreenWidth == nil {
		cfg.PopupScreenWidth = s.popupScreenWidth
	}
	if cfg.PaneFocusEvents == nil {
		// herdr app では入れない（上で戻る。中の端末へ通知を渡すかを確かめていない）。CLI の herdr は読めないので false を返す。
		cfg.PaneFocusEvents = s.paneFocusEvents
	}
	if cfg.RunPopup == nil {
		cfg.RunPopup = s.runPopup
	}
	if cfg.CloseRunPopup == nil {
		cfg.CloseRunPopup = s.closeRunPopup
	}
	return cfg
}

// detectMux は、server を起動した環境の端末多重化ソフトの層を返す（mux.Detect）。
// 1 つのプロセスの構成（FR-60）では server のプロセスが端末を持つので、層が起こす goroutine の panic でも onPanic を呼ばせる（基本設計 8 章）。
// 層の操作を呼ぶ箇所は、mux.Detect でなくこれを使う。種類（Kind）だけを見る箇所は、mux.Detect のままでよい。
func (s *Server) detectMux() mux.Mux {
	return mux.Detect(os.Getenv, mux.WithPanicHook(s.onPanic))
}

// herdrPopupProbe は、herdrPopups の問いである。server を起動した環境の herdr app の層で、mod の知っている操作を問う。
func (s *Server) herdrPopupProbe(ctx context.Context, target string) ([]string, error) {
	m, ok := s.detectMux().(mux.PopupStandby)
	if !ok {
		return nil, mux.ErrUnsupported
	}
	return m.ModOps(ctx, target)
}

// newTerm は、1 つの client との接続を editor.Terminal の口にするものを作る。
func (s *Server) newTerm() *clientTerm {
	t := &clientTerm{onPanic: s.onPanic, log: s.log, events: make(chan editor.TermEvent)}
	t.onEnd = func() { s.untrack(t) }
	return t
}

// clientInfo は、Hello から、イベントループへ渡す client ごとの情報を作る。
func clientInfo(id editor.ClientID, h protocol.Hello) editor.ClientInfo {
	return editor.ClientInfo{
		ID: id, Pane: h.Pane, WorkDir: h.WorkDir, Env: h.Env, Files: h.Files, ReadOnly: h.ReadOnly, Stdin: h.Stdin,
		Line: h.Line, Remote: h.Remote, RemoteTab: h.RemoteTab, InPopup: h.InPopup,
	}
}

// StartLine は、起動の引数の +{行番号}（FR-344）で、カーソルのあるバッファのカーソルを line 行目に置く（editor.Editor.StartLine）。
// 起動の引数のファイルを開いた後、Run の前に呼ぶ。
func (s *Server) StartLine(line int) {
	s.ed.StartLine(line)
}

// OpenStdin は、起動の引数の - で標準入力から読んだ text を、名前の無いバッファとして開き、カーソルのあるバッファにする
// （editor.Editor.OpenStdin。FR-158）。readOnly なら編集を禁止した状態で開く（FR-119）。Run の前に呼ぶ。
func (s *Server) OpenStdin(text string, readOnly bool) {
	s.ed.OpenStdin(text, readOnly)
}

// Open は、path のファイルを開き、カーソルのあるバッファにする（editor.Editor.Open）。Run の前に呼ぶ。
func (s *Server) Open(path string) error {
	return s.ed.Open(path)
}

// OpenArgs は、起動の引数のファイル files を開き、最初のファイルをカーソルのあるバッファにする。readOnly なら編集を禁止した状態で開く（FR-119）。
// Vim と同じく、引数の順にバッファの番号（:ls、:b N）を付ける。Open は開いたバッファへ移るので、最後に最初のファイルをもう一度開いて移る
// （開いているファイルは開き直さない）。Run の前に呼ぶ。
func (s *Server) OpenArgs(files []string, readOnly bool) error {
	return s.openArgs(files, readOnly)
}

func (s *Server) openArgs(files []string, readOnly bool) error {
	order := files
	if len(files) > 1 {
		order = append(slices.Clone(files), files[0])
	}
	for _, f := range order {
		if err := s.ed.OpenWith(f, readOnly); err != nil {
			return fmt.Errorf("%s を開けない: %w", f, err)
		}
	}
	return nil
}

// Run は、conn を編集の client として繋ぎ、イベントループを動かす。Serve(ctx, nil, conn) と同じである。
func (s *Server) Run(ctx context.Context, conn protocol.ServerConn) error {
	return s.Serve(ctx, nil, conn)
}

// Serve は、編集の client を繋ぎ、イベントループを動かす。Run と Serve は、1 つの Server で合わせて 1 回だけ呼べる。
//
// first が nil でなければ、それを最初の編集の client にする（1 つのプロセスの構成）。
// first が nil なら、ln で受け付けた接続のうち、最初に編集の client の Hello を送ったものを最初の編集の client にする（server だけのプロセス）。
// FirstClientTimeout の間に来なければ ErrNoClient で戻る。
// 最初の編集の client を繋いだら、その Hello の Stdin（FR-158）と Files を Hello.ReadOnly に従って開き（OpenStdin、OpenArgs と同じ順）、
// Hello.Line（FR-344）があればカーソルのあるバッファのカーソルをその行に置いてから（StartLine）、イベントループを動かす。
// 開けなければ、その理由の終わりの知らせを送り、誤りで戻る。
// ln が nil でなければ、Serve の間 ln で待ち受け、後から編集の client の Hello を送った接続を、イベントループへ足す（editor.Editor.Attach。FR-62）。
// その client の Files を開けなければ、その理由の終わりの知らせを送って閉じる。編集の client でない接続は、理由付きの終わりの知らせを送って閉じる。
// Serve は戻る前に ln を閉じる。
//
// 戻り値は editor.Editor.Run と同じで、最後の client が :q などで終われば nil、最後の client が接続を閉じたら editor.ErrTerminalLost、
// ctx の終わりで ctx.Err() である。
// client が最初のメッセージを送る前に ctx が終わっても、ctx.Err() で戻る。
// first の最初のメッセージが編集の client の Hello でなければ、ErrUnexpectedHello で戻る。
//
// 戻る前に、まだ繋いでいる編集の client へ終わりの知らせを送り、接続を閉じる。client はそれを見て端末を戻す。
// 拡張機能はまだ止めないので、呼び出し側は client が端末を戻すのを待ってから Close を呼ぶ（editor.Editor.Close の doc の順序）。
func (s *Server) Serve(ctx context.Context, ln net.Listener, first protocol.ServerConn) error {
	var a *acceptor
	if ln != nil {
		s.sock.Store(ln.Addr().String())
		a = s.startAccept(ln)
		defer a.stop()
	}
	conn, hello, err := s.firstClient(ctx, a, first)
	if err != nil {
		return err
	}
	if s.appPopup.popups != nil {
		s.trace("client", "pane", hello.Pane, "files", hello.Files, "first", true)
		if hello.Pane != "" {
			// 1 つのプロセスの構成の最初の client は admit を通らないので、ここでも問い始める（問いの途中なら重ねない）。
			s.appPopup.popups.prime(hello.Pane)
		}
	}
	id := editor.ClientID(s.nextID.Add(1))
	s.traceEnd(s.client, id, hello.Pane)
	s.watchWidth(s.client, id, hello)
	s.client.attach(id, conn, hello)
	s.track(s.client)
	s.ed.SetClientInfo(clientInfo(id, hello))
	if hello.Stdin != nil {
		// req: FR-158
		s.ed.OpenStdin(*hello.Stdin, hello.ReadOnly)
		hello.Stdin = nil // 中身はバッファが持つ。イベントループを動かす間は覚えておかない
	}
	if err = s.openArgs(hello.Files, hello.ReadOnly); err != nil {
		s.client.end(err.Error())
		return err
	}
	// tmux と herdr の中で client が起動した server では、起動の引数の +{行番号} は Hello で届く（#639）。
	s.ed.StartLine(hello.Line) // req: FR-344
	if a != nil {
		go s.attachLoop(a)
	}
	err = s.ed.Run(ctx)
	if s.appPopup.standby != nil {
		// 待たせた部品の client と端末を片付け、以後は起動しない（下で client を終わらせたのを見て、起動し直さないため。#459）。
		s.appPopup.standby.close()
	}
	reason := exitReason(ctx, err)
	s.mu.Lock()
	terms := slices.Clone(s.terms)
	s.mu.Unlock()
	for _, t := range terms {
		if t.pending.Load() {
			// イベントループへ足す前の client（attachLoop が Attach を待つ間に、最後の client が終わった）。
			// 終わりの理由を空にすると、client は :q で終わったものとみなして、画面を出さずに終了コード 0 で終わる（#625）。
			t.end(EndingReason)
			continue
		}
		t.end(reason)
	}
	if s.endGate != nil {
		s.endGate()
	}
	return err
}

// track は、繋いだ client の t を覚える（Serve の終わりに終わりの知らせを送るため）。
// 終わった（end の後の）client は、untrack で一覧から外す（PR #223 のレビューの推奨 4）。
func (s *Server) track(t *clientTerm) {
	s.mu.Lock()
	s.terms = append(s.terms, t)
	s.mu.Unlock()
}

// traceEnd は、herdr app の中なら（調べるための記録を書く構成。trace("client") と同じ条件）、編集の client t（番号 id、ペイン pane）の
// 接続が閉じたときに、閉じた側を記録に書かせる（client_end の行。by は server が終わらせたなら "server"、client の側から閉じたなら "client"）。
// :q などで client が終わったのか、client のプロセスが外から終わらされた（端末を閉じられた）のかを、記録から見分けるためである（#651）。
// t の attach の前に呼ぶ。
func (s *Server) traceEnd(t *clientTerm, id editor.ClientID, pane string) {
	if s.appPopup.popups == nil {
		return
	}
	t.onClosed = func(by string) { s.trace("client_end", "client", id, "pane", pane, "by", by) }
}

// watchWidth は、herdr app の中なら（leftWidths がある）、編集の client か分割したペインの部品の client t（番号 id）のペインと端末の幅を
// leftWidths に覚えさせ、幅の変化と接続の終わりを知らせさせる（#735）。ポップアップの中の client（Hello.InPopup）は、Pane が下のペインを
// 指すので数えない。
// t の attach の前に呼ぶ。
func (s *Server) watchWidth(t *clientTerm, id editor.ClientID, hello protocol.Hello) {
	w := s.leftWidths
	if w == nil || hello.Pane == "" || hello.InPopup {
		return
	}
	w.join(id, hello.Pane, hello.Width)
	t.onWidth = func(cols int) { w.resize(id, cols) }
	t.onGone = func() { w.leave(id) }
	t.onEnding = func() { w.ending(id) }
}

// untrack は、終わった client の t を一覧から外す。
func (s *Server) untrack(t *clientTerm) {
	s.mu.Lock()
	s.terms = slices.DeleteFunc(s.terms, func(o *clientTerm) bool { return o == t })
	s.mu.Unlock()
}

// attachLoop は、最初の client の後に Hello を送った編集の client を、イベントループへ足す。a が止まるまで続ける。
func (s *Server) attachLoop(a *acceptor) {
	defer recoverPanic(s.onPanic)
	for {
		var j joined
		select {
		case j = <-a.joined:
		case <-a.done:
			return
		}
		id := editor.ClientID(s.nextID.Add(1))
		t := s.newTerm()
		s.traceEnd(t, id, j.hello.Pane)
		s.watchWidth(t, id, j.hello)
		t.attach(id, j.conn, j.hello)
		// Attach の直後に client が終わっても（Exit）、一覧から外せるように、先に足す。
		t.pending.Store(true)
		s.track(t)
		if s.attachGate != nil {
			s.attachGate()
		}
		if err := s.ed.Attach(t, clientInfo(id, j.hello)); err != nil {
			reason := err.Error()
			switch {
			case errors.Is(err, editor.ErrStopped):
				reason = EndingReason
			case errors.Is(err, editor.ErrSplitCanceled):
				// 見比べの待ちを捨てた後に繋いだ、分割したペインの client。理由を出さずに終わらせ、ペインを閉じさせる（#446）。
				reason = ""
			case errors.Is(err, editor.ErrHandedOver):
				// -remote の client のファイルを、それをタブに持つ client に見せた（FR-342）。client は終了コード 0 で終わる。
				reason = ""
			}
			s.log.Info("編集の client を足せない", "client", id, "err", err)
			t.end(reason)
			continue
		}
		t.pending.Store(false)
		s.log.Info("編集の client を足した", "client", id, "pane", j.hello.Pane)
	}
}

// exitReason は、イベントループが err で終わったときに、client へ知らせる終わりの理由を返す。:q などの正常な終わりは空である。
func exitReason(ctx context.Context, err error) string {
	switch {
	case err == nil, errors.Is(err, editor.ErrTerminalLost):
		// client の側が終わった。知らせる相手はもう読んでいない
		return ""
	case ctx.Err() != nil:
		return "server が止められた: " + context.Cause(ctx).Error()
	}
	return "server が誤りで終わった: " + err.Error()
}

// firstClient は、編集の client の接続と、その Hello を返す。
// first が nil でなければ first の Hello を待つ。nil なら a が受け付けた接続から、編集の client の Hello を送ったものを選ぶ。
func (s *Server) firstClient(ctx context.Context, a *acceptor, first protocol.ServerConn) (protocol.ServerConn, protocol.Hello, error) {
	if first != nil {
		h, err := handshake(ctx, first, s.onPanic)
		if errors.Is(err, errPeerClosed) {
			// 大きさを知らせる前に client が閉じた。イベントループに ErrTerminalLost で戻らせる
			_ = first.Close()
			return nil, protocol.Hello{}, editor.ErrTerminalLost
		}
		if err != nil {
			_ = first.Close()
			return nil, protocol.Hello{}, err
		}
		return first, h, nil
	}
	if a == nil {
		return nil, protocol.Hello{}, errors.New("server: no client and no listener")
	}
	var expired <-chan struct{}
	if s.FirstClientTimeout > 0 {
		// 何も読めない時間で数える。最初の client が Hello に続けて標準入力の中身（FR-158）を送っている間は延ばす
		// （中身を受け終えるまで a.joined に来ないので、Serve の始めからの時間で数えると、大きな中身の間に終わってしまう）。
		stop := make(chan struct{})
		defer close(stop)
		start := time.Now()
		expired = idleExpired(s.FirstClientTimeout, func() time.Duration { return a.read.idleSince(start) }, stop, s.onPanic)
	}
	select {
	case <-ctx.Done():
		return nil, protocol.Hello{}, ctx.Err()
	case <-expired:
		return nil, protocol.Hello{}, ErrNoClient
	case j := <-a.joined:
		return j.conn, j.hello, nil
	}
}

// errPeerClosed は、handshake の間に client が接続を閉じたことを表す。
var errPeerClosed = errors.New("server: client closed before hello")

// handshake は、conn の最初のメッセージを待ち、編集の client の Hello なら返す。
// 待つ間に ctx が終わったら ctx.Err() を返す。そのとき最初のメッセージを待つ goroutine は、呼び出し側が conn を閉じると戻る。
// onPanic は、その goroutine の panic で呼ぶ関数である（recoverPanic）。
func handshake(ctx context.Context, conn protocol.ServerConn, onPanic func()) (protocol.Hello, error) {
	return handshakeKinds(ctx, conn, onPanic, protocol.KindEdit)
}

// handshakeKinds は、handshake と同じく conn の最初のメッセージを待ち、kinds のどれかの種類の client の Hello なら返す。
func handshakeKinds(ctx context.Context, conn protocol.ServerConn, onPanic func(), kinds ...protocol.ClientKind) (protocol.Hello, error) {
	type received struct {
		m   protocol.ClientMessage
		err error
	}
	ch := make(chan received, 1)
	go func() {
		defer recoverPanic(onPanic)
		m, err := conn.Recv()
		ch <- received{m, err}
	}()
	var r received
	select {
	case r = <-ch:
	case <-ctx.Done():
		return protocol.Hello{}, ctx.Err()
	}
	if r.err != nil {
		return protocol.Hello{}, errPeerClosed
	}
	h, ok := r.m.(protocol.Hello)
	if !ok {
		return protocol.Hello{}, fmt.Errorf("%w: %#v", ErrUnexpectedHello, r.m)
	}
	if !slices.Contains(kinds, h.Kind) {
		return protocol.Hello{}, fmt.Errorf("%w: kind %q: %w", ErrUnexpectedHello, h.Kind, errUnsupportedKind)
	}
	return h, nil
}

// errUnsupportedKind は、Hello の client の種類を、まだ受け付けないことを表す（ErrUnexpectedHello を包む）。
var errUnsupportedKind = errors.New("server: unsupported client kind")

// acceptor は、server のソケットで接続を受け付ける goroutine である。
type acceptor struct {
	ln net.Listener
	// joined は、編集の client の Hello を送った接続を、届いた順に渡す。最初のものは firstClient が、後のものは attachLoop が受け取る。
	joined chan joined
	done   chan struct{}
	// read は、受け付けたどれかの接続で最後に読めた時刻である（firstClient の期限）。
	read progress
}

// joined は、編集の client の Hello を送った接続である。
type joined struct {
	conn  protocol.ServerConn
	hello protocol.Hello
}

func (s *Server) startAccept(ln net.Listener) *acceptor {
	a := &acceptor{ln: ln, joined: make(chan joined), done: make(chan struct{})}
	go func() {
		defer recoverPanic(s.onPanic)
		for {
			c, err := ln.Accept()
			if err != nil {
				return // ln を閉じた
			}
			pc := newProgressConn(c, &a.read)
			go s.admit(a, protocol.NewServerSocket(pc), pc)
		}
	}()
	return a
}

// admit は、受け付けた接続 conn の Hello を待ち、編集の client なら a.joined へ渡す。
// 何も読めないまま helloTimeout が経ったら待つのをやめる（helloContext。Hello に続く標準入力の中身を受けている間は延ばす）。
// Hello を送らない接続は閉じ、編集の client でない種類の Hello を送った接続は、理由付きの終わりの知らせを送って閉じる。
// 1 つの接続の Hello を待つ間も、他の接続を受け付けられるように、接続ごとの goroutine で呼ぶ。
func (s *Server) admit(a *acceptor, conn protocol.ServerConn, pc *progressConn) {
	defer recoverPanic(s.onPanic)
	if s.admitGate != nil {
		s.admitGate(admitAccepted)
	}
	ctx, cancel := helloContext(pc, helloTimeout, a.done, s.onPanic)
	h, err := handshakeKinds(ctx, conn, s.onPanic, protocol.KindEdit, protocol.KindWait, protocol.KindPopup, protocol.KindPane, protocol.KindRelay)
	cancel()
	switch {
	case errors.Is(err, errUnsupportedKind):
		s.log.Info("知らない種類の client の接続を断った", "err", err)
		s.reject(conn, UnsupportedReason)
		return
	case err != nil && a.stopped():
		// Hello を待つ間に server が終わり始めた。client が server を起動し直せるように、理由を付けて断る（#625）。
		s.reject(conn, EndingReason)
		return
	case err != nil:
		s.log.Warn("client の接続を断った", "err", err)
		_ = conn.Close()
		return
	case h.Kind == protocol.KindWait:
		s.serveWait(a, conn, h)
		return
	case h.Kind == protocol.KindPopup, h.Kind == protocol.KindPane:
		s.serveComponent(a, conn, h)
		return
	case h.Kind == protocol.KindRelay:
		s.serveRelay(a, conn, h)
		return
	}
	if s.appPopup.popups != nil {
		// ペインを知らせない client は、中央のポップアップを mod に頼まない（editor の requestPopup）ので、調べる記録に残す。
		s.trace("client", "pane", h.Pane, "files", h.Files)
		if h.Pane != "" {
			// 最初のポップアップの前に、herdr app の mod がポップアップを知っているかを問うておく（#452）。
			s.appPopup.popups.prime(h.Pane)
		}
	}
	if s.admitGate != nil {
		s.admitGate(admitHello)
	}
	select {
	case a.joined <- joined{conn: conn, hello: h}:
	case <-a.done:
		s.reject(conn, EndingReason)
	}
}

// serveWait は、待つだけの client の接続 conn を扱う（FR-83）。admit の goroutine で、待ち終えるまで動く。
//
// Hello のファイルを、Hello の Parent の編集の client のタブに開かせ（editor.Editor.Wait）、それらのタブがすべて閉じられたら、
// 理由の無い終わりの知らせを送って閉じる。待つだけの client はそれを受けて正常に終わる（git はコミットを続ける）。
// ファイルを開けないとき、タブを開いた client が終わったとき、server が終わるときは、理由付きの終わりの知らせを送る
// （待つだけの client は 0 でない終了コードで終わる）。待つだけの client の接続が先に切れたら、待つのをやめる（タブは残す）。
//
// req: FR-83
func (s *Server) serveWait(a *acceptor, conn protocol.ServerConn, h protocol.Hello) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		defer recoverPanic(s.onPanic)
		select {
		case <-a.done:
			cancel()
		case <-ctx.Done():
		}
	}()
	ended := make(chan string, 1)
	stopWait, err := s.ed.Wait(ctx, editor.WaitInfo{
		Files: h.Files, ReadOnly: h.ReadOnly, Stdin: h.Stdin, Parent: editor.ClientID(h.Parent), Line: h.Line,
		Done: func(reason string) { ended <- reason },
	})
	h.Stdin = nil // 中身はバッファが持つ。待つ間は覚えておかない
	if err != nil {
		reason := err.Error()
		if errors.Is(err, editor.ErrStopped) || errors.Is(err, context.Canceled) {
			reason = "server が終わった"
		}
		s.log.Info("待つだけの client を断った", "err", err)
		s.reject(conn, reason)
		return
	}
	s.log.Info("待つだけの client を足した", "files", h.Files, "parent", h.Parent)
	gone := make(chan struct{})
	go func() {
		defer close(gone)
		defer recoverPanic(s.onPanic)
		for {
			if _, err := conn.Recv(); err != nil {
				return // 待つだけの client は何も送らない。接続が切れるか、こちらが閉じるまで読む
			}
		}
	}()
	select {
	case reason := <-ended:
		s.reject(conn, reason)
	case <-gone:
		stopWait()
		_ = conn.Close()
	case <-a.done:
		s.reject(conn, "server が終わった")
	}
}

// UnsupportedReason は、知らない種類の client を断るときに、終わりの知らせ（protocol.Exit）の理由に載せる文言である。
const UnsupportedReason = "この種類の client はまだ使えない"

// EndingReason は、終わる途中の server が、イベントループへ足す前の編集の client を断るときに、終わりの知らせ（protocol.Exit）の理由に載せる文言である（#625）。
//
// server は、最後の編集の client の接続が切れてから、イベントループがそれを見て戻り、ソケットを閉じるまでの間も、接続を受け付ける。
// この間に Hello を送った編集の client は、イベントループへ足す前に server が終わりうる（attachLoop が Attach を待つ間に、イベントループが
// 先に最後の client の終わりを処理して戻る）。tmux の最後の window をエディタごと閉じ、すぐに開き直すと、新しい window のソケットのパスは
// 前の window と同じになる（tmux のサーバーも終わり、window の ID が @0 に戻る）ので、新しい client はこの間の server に繋ぎうる。
// 編集の client は、最初のメッセージがこの理由の終わりの知らせなら、server がいないときと同じく、server を起動し直してから繋ぐ
// （cmd/vi-imitation の connectStarted）。最初のメッセージがこれになるのは、client をイベントループへ足す前（画面を 1 度も送っていない）だけである。
const EndingReason = "server が終わる途中だった"

// rejectTimeout は、断る client へ終わりの知らせを送るのを待つ上限である。超えたら送らずに閉じる。
const rejectTimeout = time.Second

// reject は、受け付けない接続 conn に、理由 reason の終わりの知らせを送ってから閉じる。
// client は、server が異常終了したとみなさずに、理由を出して終わる（基本設計 1.2）。
func (s *Server) reject(conn protocol.ServerConn, reason string) {
	timer := time.AfterFunc(rejectTimeout, func() {
		defer recoverPanic(s.onPanic)
		_ = conn.Close() // 送り終えなければ閉じて Send を戻す
	})
	defer timer.Stop()
	if err := conn.Send(protocol.Exit{Reason: reason}); err != nil && !errors.Is(err, protocol.ErrClosed) {
		s.log.Warn("断る client へ終わりの知らせを送れない", "err", err)
	}
	_ = conn.Close() // 閉じる誤りは、client の側の Recv で分かる
}

func (a *acceptor) stop() {
	close(a.done)
	_ = a.ln.Close() // 受け付けの goroutine を止める。閉じる誤りは扱えない
}

// stopped は、stop を呼んだ（server が終わり始めた）かを返す。
func (a *acceptor) stopped() bool {
	select {
	case <-a.done:
		return true
	default:
		return false
	}
}

// Close は、PrepareClose を済ませてから、拡張機能を止める（editor.Editor.Close）。Run が戻り、client が端末を戻した後に呼ぶ。
// 拡張機能を止める期限を ctx に付けるなら、先に PrepareClose を呼び、戻ってから期限を決める。
func (s *Server) Close(ctx context.Context) error {
	s.PrepareClose()
	return s.ed.Close(ctx)
}

// PrepareClose は、拡張機能を止める前の後始末をする。端末多重化ソフトの層の操作の待ちを打ち切って（muxStop）終わりを待ち、
// カーソルの位置と入力の履歴を残す（editor.Editor.SaveState）。2 回目からは何もしない。
//
// Close と分けるのは、状態のファイルのロックの待ちが、拡張機能を止める期限を使わないようにするためである。
// 期限が先に過ぎると、拡張機能は言語サーバーなどの後始末をする前に、SIGKILL で終わる（#593）。
func (s *Server) PrepareClose() {
	s.prepareOnce.Do(s.prepareClose)
}

func (s *Server) prepareClose() {
	if s.muxStop != nil {
		s.muxStop()
	}
	// 以後は層の操作を始めず、途中の操作（打ち切った待ちの取り下げを含む）と mod への問いの終わりを待つ。
	// 待たないと、Close が戻った後に hc を呼び、テストの偽の hc のディレクトリの片付けと重なる（PR #462 のレビューの必須 1）。
	s.muxMu.Lock()
	s.muxClosed = true
	s.muxMu.Unlock()
	if s.appPopup.popups != nil {
		s.appPopup.popups.close()
	}
	s.muxOps.Wait()
	if s.appPopup.standby != nil {
		// 待たせた部品の client と端末を片付け、起動の途中の hc run（muxStop で打ち切った）の後始末を待つ（#459。FR-333）。
		s.appPopup.standby.close()
		s.appPopup.standby.wait()
	}
	// 書いている途中の記録を待ってから、以後は書かない（Close が戻った後に記録のファイルを作らない）。
	s.tracer.close()
	s.ed.SaveState()
}

// clientTerm は、1 つの client との接続を editor.Terminal の口に合わせる。
// イベントループからは端末に見え、Draw と SetClipboard を client へのメッセージにする。
type clientTerm struct {
	onPanic func()
	log     *slog.Logger
	events  chan editor.TermEvent

	id   editor.ClientID
	conn protocol.ServerConn
	// width と height は、client が Hello で知らせた端末の大きさである。
	width, height int
	// terminal は、client が Hello で端末の受け渡し（protocol.FeatureTerminal）を宣言したことを表す。attach の後は変えない。
	terminal bool
	// rawInput は、client が Hello で生の入力（protocol.FeatureRawInput。#517）を宣言したことを表す。attach の後は変えない。
	rawInput bool
	// suspend は、client が Hello でシェルの背面へ移すこと（protocol.FeatureSuspend。#751）を宣言したことを表す。attach の後は変えない。
	suspend bool

	out outbox
	// ended は、end を 1 回だけ行うためのものである。
	ended sync.Once
	// onEnd は、end の後に呼ぶ関数である（Server の一覧から外す）。newTerm で決め、attach の後は変えない
	// （serveComponent が attach の前に、記録のための片付けを足すことがある）。
	onEnd func()
	// onResize は、client が端末の大きさの変化を知らせたときに、読み取りの goroutine から呼ぶ関数である（調べるための記録。#473）。
	// nil なら呼ばない。attach の前に決め、後から変えない。
	onResize func(width, height int)
	// closing は、server の側から接続を閉じ始めた（end）ことを表す。read が、接続を閉じたのがどちらの側かを見分けるのに使う。
	closing atomic.Bool
	// pending は、後から繋いだ編集の client を一覧に足し、イベントループへ足し終える（editor.Editor.Attach が戻る）のを待っていることを表す。
	// attachLoop が track の前に立て、Attach が誤り無く戻ったら下ろす。Serve の終わりに、足す前の client を EndingReason で断るのに使う（#625）。
	pending atomic.Bool
	// onClosed は、接続が閉じて read が終わるときに、閉じた側（server が終わらせたなら "server"、client の側から閉じたなら "client"）を
	// 渡して呼ぶ関数である（調べるための記録。#651）。nil なら呼ばない。attach の前に決め、後から変えない。
	onClosed func(by string)
	// onWidth は、編集の client が端末の大きさの変化を知らせたときに、読み取りの goroutine から幅（桁）を渡して呼ぶ関数である。
	// onGone は、接続が閉じて read が終わるときに、onClosed の後に呼ぶ関数である。どちらも、見比べの版のペインを開き直すときに戻す幅を
	// 覚えるため（#735。Server.watchWidth）で、nil なら呼ばない。attach の前に決め、後から変えない。
	onWidth func(width int)
	onGone  func()
	// onEnding は、server の側から接続を終わらせ始めるとき（Exit と end）に呼ぶ関数である（見比べの版の閉じる直前の幅をその時点で
	// 決めるため。#735。Server.watchWidth）。nil なら呼ばない。attach の前に決め、後から変えない。
	onEnding func()
	// gone は、部品の client の接続で、接続が閉じて read が終わると閉じる。end は、終わりの知らせを送った後、部品の client が、端末に
	// 届いていたキーを送り終えて接続を閉じるのを待つ（componentDrain まで）。先に閉じると、その間のキーを失う（#1143）。
	// ほかの client では nil で、待たない。attach の前に決め、後から変えない。
	gone chan struct{}
	// closeWindow は、部品の client のいるポップアップを、端末多重化ソフトに閉じさせる関数である（closeComponentPopup）。Exit が、終わりの
	// 知らせを送る前に呼ぶ。nil なら、部品の client が終わることで閉じる。attach の前に決め、後から変えない。
	closeWindow func()
}

// componentDrain は、部品の client に終わりの知らせを送った後、接続が閉じるのを待つ上限である（仮。clientTerm.gone）。
const componentDrain = 500 * time.Millisecond

// end は、まだ送っていないクリップボードへの書き込みと、終わりの知らせ（理由 reason）を送り（finish）、接続を閉じる。
// 部品の client では、閉じる前に、届いていたキーを送り終えるのを待つ（gone）。
// 2 回目からは何もしない。attach の前に呼んだら、接続を閉じるだけにする。
func (t *clientTerm) end(reason string) {
	if t.onEnding != nil {
		t.onEnding()
	}
	t.closing.Store(true)
	t.ended.Do(func() {
		if t.conn == nil {
			return
		}
		if t.out.stop != nil {
			t.finish(reason)
			if t.gone != nil {
				select {
				case <-t.gone:
				case <-time.After(componentDrain):
				}
			}
		}
		_ = t.conn.Close() // 閉じる誤りは、client の側の Recv の誤りで分かる
	})
	if t.onEnd != nil {
		t.onEnd()
	}
}

// Exit は、editor.ClientExiter である。client が :q で最後のタブを閉じ、他の client が残るときに、イベントループが呼ぶ。
// 送り終えるのを待つとイベントループが止まるので、別の goroutine で end を行う。
func (t *clientTerm) Exit(reason string) {
	if t.onEnding != nil {
		// 終わらせると決めた時点の幅を、見比べの版の閉じる直前の幅にする（#735。送り終えるのを待つ end より前）。
		t.onEnding()
	}
	go func() {
		defer recoverPanic(t.onPanic)
		if t.closeWindow != nil {
			t.closeWindow()
		}
		t.end(reason)
	}()
}

// outbox は、client へ送るのを待つ画面とクリップボードへの書き込みの置き場である。
// イベントループが入れ、送る goroutine（clientTerm.send）が取り出す。
//
// 画面もクリップボードへの書き込みも、まだ送っていない最新の 1 つだけを置く。
// クリップボードは OSC 52 でホストのクリップボードに残るのが最後の 1 つなので、まとめても利用者から見て変わらない。
// 読まない client（端末の出力を <C-s> で止めた、固まったペイン）の間にヤンクを繰り返しても、置き場は大きくならない（PR #200 のレビューの推奨 7）。
//
// 端末の受け渡しの頼み（protocol.TerminalRun、TerminalReclaim、TerminalRelease。FR-80、FR-117）は、捨てずに入れた順に ctrl に置き、
// 「クリップボード、頼み、画面」の順に送る。頼みを入れた後に組み立てた画面は、必ず頼みの後に届く。
// client は、端末を渡している間の画面を捨て、取り戻したら次の画面で全体を描き直すので、TerminalReclaim の後に画面が届かないと何も描けない。
// イベントループは、頼みを入れた処理の後に必ず描く（Run の各周回の終わり）ので、この順なら取り戻した後の画面が届く。
type outbox struct {
	mu     sync.Mutex
	screen *ui.Screen               // まだ送っていない最新の画面。nil なら無い
	clip   *string                  // まだ送っていない最新のクリップボードへの書き込み。nil なら無い
	ctrl   []protocol.ServerMessage // まだ送っていない端末の受け渡しの頼み（入れた順）
	exit   string                   // finish で決めた、終わりの知らせ（protocol.Exit）の理由
	// meter と keyAt は、screen を DrawMetered で入れたときの、送り終えたら数える先と、映すキーの時刻である（#491）。
	meter *editor.DrawMeter
	keyAt time.Time

	wake chan struct{} // 置き場に入れたことを送る goroutine に知らせる。溜めは 1
	stop chan struct{} // Run の終わりで閉じる
	done chan struct{} // 送る goroutine が終わったら閉じる
}

// attach は、Hello を受けた conn を繋ぎ、イベントを読む goroutine と、client へ送る goroutine を起こす。
func (t *clientTerm) attach(id editor.ClientID, conn protocol.ServerConn, hello protocol.Hello) {
	t.id, t.conn = id, conn
	t.width, t.height = defaultSize(hello.Width, hello.Height)
	t.terminal = hello.HasFeature(protocol.FeatureTerminal)
	t.rawInput = hello.Kind == protocol.KindEdit && hello.HasFeature(protocol.FeatureRawInput)
	t.suspend = hello.Kind == protocol.KindEdit && hello.HasFeature(protocol.FeatureSuspend)
	t.out.wake = make(chan struct{}, 1)
	t.out.stop = make(chan struct{})
	t.out.done = make(chan struct{})
	go t.read()
	go t.send()
}

// defaultWidth と defaultHeight は、client が Hello で端末の大きさを知らせなかったときの大きさである（term.Terminal.Size と同じ）。
const defaultWidth, defaultHeight = 80, 24

// defaultSize は、Hello の大きさを格子の大きさにする。知らせない（0 以下）なら既定の大きさにし、
// 上限を超えれば断らずに上限へ切り詰める（protocol.ClampSize。大きな端末でも起動できるようにする）。
func defaultSize(w, h int) (int, int) {
	if w <= 0 || h <= 0 {
		return defaultWidth, defaultHeight
	}
	return protocol.ClampSize(w, h)
}

// finish は、イベントループが終わった後に呼ぶ。まだ送っていないクリップボードへの書き込みと、終わりの知らせ（理由 reason）を
// 送り終えるのを、flushTimeout まで待つ。画面は送らない（client はこの後に端末を戻す）。
func (t *clientTerm) finish(reason string) {
	t.out.mu.Lock()
	t.out.exit = reason
	t.out.mu.Unlock()
	close(t.out.stop)
	select {
	case <-t.out.done:
	case <-time.After(flushTimeout):
		t.log.Warn("client へのクリップボードの書き込みを送り終えないまま接続を閉じる")
	}
}

// read は、client から届いたイベントを、client の識別子を付けてイベントループへ送る。
// 接続が閉じたら events を閉じる。Hello がもう一度届いたら、無視する。
func (t *clientTerm) read() {
	defer close(t.events)
	defer recoverPanic(t.onPanic)
	for {
		m, err := t.conn.Recv()
		if err != nil {
			if !errors.Is(err, protocol.ErrClosed) && !isEOF(err) {
				t.log.Error("client からの受信に失敗", "err", err)
			}
			if t.onClosed != nil {
				by := "client"
				if t.closing.Load() {
					by = "server"
				}
				t.onClosed(by)
			}
			if t.onGone != nil {
				t.onGone()
			}
			if t.gone != nil {
				close(t.gone)
			}
			return
		}
		var ev protocol.Event
		switch m := m.(type) {
		case protocol.Event:
			ev = m
		case protocol.TerminalDone:
			t.events <- editor.TermEvent{Client: t.id, Terminal: &editor.TerminalResult{ID: m.ID, Status: m.Status, Err: m.Err}}
			continue
		case protocol.TerminalReleased:
			t.events <- editor.TermEvent{Client: t.id, Terminal: &editor.TerminalResult{ID: m.ID, Released: true}}
			continue
		case protocol.TerminalSuspended:
			t.events <- editor.TermEvent{Client: t.id, Terminal: &editor.TerminalResult{ID: m.ID, Suspended: true, Err: m.Err}}
			continue
		default:
			t.log.Warn("client から 2 回目の Hello が届いた。無視する")
			continue
		}
		if ev.Resize {
			if ev.Width <= 0 || ev.Height <= 0 {
				t.log.Warn("client が知らせた端末の大きさが 0 以下なので、無視する", "width", ev.Width, "height", ev.Height)
				continue
			}
			// 上限を超える大きさは、断らずに上限へ切り詰める（protocol.ClampSize）
			ev.Width, ev.Height = protocol.ClampSize(ev.Width, ev.Height)
			if t.onResize != nil {
				t.onResize(ev.Width, ev.Height)
			}
			if t.onWidth != nil {
				t.onWidth(ev.Width)
			}
		}
		t.events <- t.termEvent(ev)
	}
}

// send は、置き場の画面とクリップボードへの書き込みを client へ送る。
// Run が終わったら、残ったクリップボードへの書き込みと終わりの知らせを送って終わる。接続が閉じても終わる。
func (t *clientTerm) send() {
	defer close(t.out.done)
	defer recoverPanic(t.onPanic)
	for {
		stopping := false
		select {
		case <-t.out.wake:
		case <-t.out.stop:
			stopping = true
		}
		t.out.mu.Lock()
		scr, clip, ctrl, reason := t.out.screen, t.out.clip, t.out.ctrl, t.out.exit
		meter, keyAt := t.out.meter, t.out.keyAt
		t.out.screen, t.out.clip, t.out.ctrl = nil, nil, nil
		t.out.meter, t.out.keyAt = nil, time.Time{}
		t.out.mu.Unlock()
		if clip != nil && !t.sent(t.conn.Send(protocol.SetClipboard{Text: *clip})) {
			return
		}
		if stopping {
			t.sent(t.conn.Send(protocol.Exit{Reason: reason}))
			return
		}
		for _, m := range ctrl {
			if !t.sent(t.conn.Send(m)) {
				return
			}
		}
		if scr == nil {
			continue
		}
		err := t.conn.Send(protocol.Draw{Screen: *scr})
		if err == nil && meter != nil {
			size := -1
			if sz, ok := t.conn.(protocol.SentSizer); ok {
				size = sz.LastSentBytes()
			}
			meter.Sent(size, keyAt, time.Now())
		}
		if !t.sent(err) {
			return
		}
	}
}

// sent は、送った結果 err を見て、送り続けるかを返す。接続が閉じていれば false を返す。それ以外の誤りは記録して続ける。
func (t *clientTerm) sent(err error) bool {
	switch {
	case err == nil:
		return true
	case errors.Is(err, protocol.ErrClosed):
		return false
	}
	t.log.Error("client への送信に失敗", "err", err)
	return true
}

func isEOF(err error) bool { return errors.Is(err, io.EOF) }

func (t *clientTerm) wakeSender() {
	select {
	case t.out.wake <- struct{}{}:
	default:
	}
}

func (t *clientTerm) termEvent(ev protocol.Event) editor.TermEvent {
	return editor.TermEvent{
		Key:    ev.Key,
		Paste:  ev.Paste,
		Resize: ev.Resize,
		Width:  ev.Width,
		Height: ev.Height,
		// マウスの出来事の位置（FR-184）は、この client の画面の座標のまま渡す。
		MouseRow: ev.MouseRow,
		MouseCol: ev.MouseCol,
		Raw:      ev.Raw,
		Focus:    ev.Focus,
		Focused:  ev.Focused,
		Client:   t.id,
	}
}

// RawInputs は、editor.RawInputter である。client が Hello で生の入力（protocol.FeatureRawInput）を宣言したかを返す（#517）。
func (t *clientTerm) RawInputs() bool { return t.rawInput }

// SetRawInput は、editor.RawInputter である。端末から読んだ入力を解読せずに送るか（on）、解読して送るかを client に頼む（#517）。
// 送り終えるのを待たない（outbox の doc。端末の受け渡しの頼みと同じ列で、入れた順に送る）。宣言の無い client には頼まない。
func (t *clientTerm) SetRawInput(on bool) {
	if t.rawInput {
		t.control(protocol.InputMode{Raw: on})
	}
}

// recoverPanic は、server が起こす goroutine の始めに defer で呼ぶ（他の defer より後に書き、先に動かす）。
// panic していれば onPanic（editor.Config.OnPanic。nil なら何もしない）を呼んでから、同じ値で panic を続ける（基本設計 8 章）。
func recoverPanic(onPanic func()) {
	if onPanic == nil {
		return
	}
	if p := recover(); p != nil {
		onPanic()
		panic(p)
	}
}

// Input は、client から届いたイベントを送るチャネルを返す。client が接続を閉じると閉じる。
func (t *clientTerm) Input() <-chan editor.TermEvent { return t.events }

// Size は、client が Hello で知らせた端末の大きさを返す。
func (t *clientTerm) Size() (width, height int) { return t.width, t.height }

// Draw は、画面 s を client へ送る置き場に入れる。送り終えるのを待たない。
// まだ送っていない前の画面があれば、s で置き換える（client には最新の画面だけが届く）。
func (t *clientTerm) Draw(s ui.Screen) error {
	t.out.mu.Lock()
	t.out.screen = &s
	t.out.meter, t.out.keyAt = nil, time.Time{}
	t.out.mu.Unlock()
	t.wakeSender()
	return nil
}

// DrawMetered は、editor.MeteredTerminal である。Draw と同じく画面 s を置き場に入れ、送り終えたら m に数えさせる（#491）。
// まだ送っていない前の画面を置き換えるときは、映すキーの時刻 keyAt を早い方にそろえる（置き換えた画面が映すはずだったキーも、
// この画面で初めて client へ届くため）。送ったメッセージの大きさは、接続が protocol.SentSizer なら数え、そうでなければ分からないとする。
func (t *clientTerm) DrawMetered(s ui.Screen, m *editor.DrawMeter, keyAt time.Time) error {
	t.out.mu.Lock()
	if t.out.screen == nil || t.out.keyAt.IsZero() || (!keyAt.IsZero() && keyAt.Before(t.out.keyAt)) {
		t.out.keyAt = keyAt
	}
	t.out.screen, t.out.meter = &s, m
	t.out.mu.Unlock()
	t.wakeSender()
	return nil
}

// HandsOverTerminal は、editor.TerminalHandover である。client が Hello で端末の受け渡しを宣言したかを返す。
// 宣言の無い client（版の違う client）は terminal/run を読み飛ばすので、頼まない。
func (t *clientTerm) HandsOverTerminal() bool { return t.terminal }

// RunInTerminal は、editor.TerminalHandover である。端末を子プロセスへ渡して job を動かすよう client に頼む（FR-79、FR-80）。
func (t *clientTerm) RunInTerminal(job editor.TerminalJob) {
	cmds := make([]protocol.TerminalCommand, len(job.Commands))
	for i, c := range job.Commands {
		cmds[i] = protocol.TerminalCommand(c)
	}
	t.control(protocol.TerminalRun{ID: job.ID, Commands: cmds, Env: job.Env, Prompt: job.Prompt})
}

// ReclaimTerminal は、editor.TerminalHandover である。実行中の id の間に端末を取り戻すよう client に頼む（FR-117）。
func (t *clientTerm) ReclaimTerminal(id uint64) { t.control(protocol.TerminalReclaim{ID: id}) }

// ReleaseTerminal は、editor.TerminalHandover である。取り戻した端末を子プロセスへ渡し直すよう client に頼む（FR-117）。
func (t *clientTerm) ReleaseTerminal(id uint64) { t.control(protocol.TerminalRelease{ID: id}) }

// SuspendsTerminal は、editor.TerminalSuspender である。client が Hello でシェルの背面へ移すことを宣言したかを返す（FR-453）。
func (t *clientTerm) SuspendsTerminal() bool { return t.suspend }

// SuspendTerminal は、editor.TerminalSuspender である。端末を戻してから止まるよう client に頼む（FR-453）。
func (t *clientTerm) SuspendTerminal(id uint64) { t.control(protocol.TerminalSuspend{ID: id}) }

// control は、端末の受け渡しの頼み m を、送る置き場の列に入れる。送り終えるのを待たない（outbox の doc）。
func (t *clientTerm) control(m protocol.ServerMessage) {
	t.out.mu.Lock()
	t.out.ctrl = append(t.out.ctrl, m)
	t.out.mu.Unlock()
	t.wakeSender()
}

// SetClipboard は、text をホストのクリップボードへ送るよう client に頼む（FR-56）。送り終えるのを待たない。
// まだ送っていない前の書き込みがあれば、text で置き換える（outbox の doc）。
func (t *clientTerm) SetClipboard(text string) error {
	t.out.mu.Lock()
	t.out.clip = &text
	t.out.mu.Unlock()
	t.wakeSender()
	return nil
}
