package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	sitter "github.com/tree-sitter/go-tree-sitter"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/ext/server"
	"github.com/piplupflipper/vi-imitation/internal/tsparser"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// grammarState は、文法の用意の状態である。
type grammarState int

const (
	// grammarIdle は、まだ用意を始めていないことを表す。最初に Markdown のバッファを開いたときに用意を始める。
	grammarIdle grammarState = iota
	// grammarPreparing は、用意の goroutine が用意している（取得、ビルド、読み込み）ことを表す。
	grammarPreparing
	// grammarReady は、読み込んで使えることを表す。
	grammarReady
	// grammarFailed は、用意に失敗したことを表す。コマンド markdown.render.toggle か、拡張機能の次の起動で用意し直す。
	grammarFailed
)

// toggleCommand は、描画を切り替えるコマンドの ID である（render-markdown.nvim の :RenderMarkdown toggle）。
const toggleCommand = "markdown.render.toggle"

// minAPIVersion は、範囲に直に色を付けられ（ext.Decoration.Attr）、仮想テキスト（virtualText/set）を出せる本体の拡張機能 API の版である。
// これより古い本体には送らない。
const minAPIVersion = "0.19.0"

// concealAPIVersion は、範囲を隠せる（conceal/set）本体の拡張機能 API の版である（#523）。これより古い本体では、記号と URL を隠さず、
// リンクのアイコンも出さない。ほかの装飾は、見出しのアイコンやテーブルの罫線などの仮想テキストを含めて描く（FR-381）。
const concealAPIVersion = "0.31.0"

// hideAPIVersion は、一覧ごとにインサートモードの窓では描かないと指定できる（hideModes）本体の拡張機能 API の版である（#528）。
// これ以降の本体には、インサートモードの間も一覧を送り、本体にインサートモードの窓で描かせない（FR-361）。
// これより古い本体では、どれかの窓がインサートモードの間は空の一覧を送って消す。
const hideAPIVersion = "0.32.0"

// styleAPIVersion は、本体の色の名前に Markdown の要素の色の名前（markdown.heading1 など）がある本体の拡張機能 API の版である（#548）。
// これ以降の本体には、色を本体の色の名前で付け、本体の配色と設定の colors に従わせる。これより古い本体は名前を知らず色を付けないので、
// 同梱の配色 iceberg と同じ直の色（legacyColors）で付ける（FR-384）。
const styleAPIVersion = "0.33.0"

// noWrapAPIVersion は、行を折り返す窓の中で指定した行の塊を折り返さずに描かせられる（noWrap/set）本体の拡張機能 API の版である（#564）。
// これ以降の本体では、窓の幅に収まらないテーブルも描き、テーブルの行を折り返さない塊として送る（FR-390）。
// これより古い本体には noWrap/set を送らず、収まらないテーブルは素のまま見せる（FR-363 の段階 1 からの形）。
const noWrapAPIVersion = "0.34.0"

// insertOnly は、インサートモードの窓では描かない一覧の hideModes である。
var insertOnly = []ext.Mode{ext.ModeInsert}

// fileType は、描く対象のファイルの種類である（本体が .md のファイルに付ける種類。宣言ファイルの起動の契機と同じ）。
const fileType = "markdown"

// defaultRows は、窓の知らせがまだ無いバッファについて描く行の数である。
const defaultRows = 200

// rangeMargin は、描く行の範囲を、窓に見えている行の上と下に広げる行の数の下限である（rangeOf）。
const rangeMargin = 100

// windowState は、1 つの窓の最後の知らせである。
type windowState struct {
	buffer           ext.BufferID
	mode             ext.Mode
	diff             bool
	top, bottom      int
	rows, cols, left int
}

// job は、まだ処理していない、1 つのバッファへの指示である。
// ループ（Server がメッセージを処理する goroutine）が積み、解析の goroutine が取り出す。
// 取り出す前に同じバッファの指示が続けて届いたら、1 つの job にまとめる。
type job struct {
	// reset は、全文から解析し直すための複製である。nil なら、解析の goroutine が持つ文書に edits を適用する。
	reset *server.Buffer
	// edits は、reset（nil なら前回の処理）の後に届いた buffer/change の編集を、届いた順に並べたものである。
	edits []ext.Edit
	// latest は、最後に届いた全文か差分の後の複製である。edits を適用できなかったときに全文から解析し直すのに使う。
	latest *server.Buffer
	// version は、edits をすべて適用した後のバージョン番号である。
	version ext.Version
	// view は、描くときの窓の条件である。
	view view
	// enabled は、描画が有効か（コマンドで切り替える）である。
	enabled bool
	// drop は、文書を捨てることを表す。
	drop bool
	// kick は、文法の用意ができたので、文法を待っていたバッファを描かせることだけを表す（view と enabled は前の job のものを使う）。
	kick bool
	// typing は、job を積んだときに、バッファを出している窓がすべてインサートモードだったことを表す（FR-386 で計算をまとめる条件）。
	typing bool
	// onlyDeferred は、まとめて遅らせた計算があるときだけ描かせることを表す（打鍵が止まったときとインサートモードを抜けたとき）。
	// 遅らせた計算が無ければ何もしない。kick と一緒に使う。後から編集か窓の条件が足されたら外す（それらは描かせる）。
	onlyDeferred bool
	// noDefer は、インサートモードを抜けたので、この job ではまとめずに描かせることを表す。後から編集が足されても外さない
	// （抜けた直後にまた入って打っても、抜けたときの計算を必ず 1 回行う）。
	noDefer bool
}

// extension は、markdown の描画の拡張機能である。
//
// 仕事は 2 つの goroutine に分ける（dev-cycle の skill の 2.2 と、tree-sitter の拡張機能の highlighter と同じ形）。
//
//   - フック（buffer/open、buffer/change、buffer/close、window/change、コマンド）は、ext/server のメッセージを処理する goroutine
//     （ループ）から呼ばれる。ループは、バッファの複製と編集と窓の条件を job に積んで、解析の goroutine を起こすだけにする
//   - 解析の goroutine（work）は、job を取り出し、編集を構文木に適用し、解析し直して描き、decoration/set と virtualText/set を送る。
//     解析の間に同じバッファの job が溜まれば、次の 1 回でまとめて処理し、途中の結果は送らない
//   - 用意の goroutine（prepareLoop）は、文法を取得してビルドし、読み込む（grammar.go）。数秒から数分かかるので、ほかの 2 つと分ける。
//     用意ができるまでは、解析の goroutine はバッファの最新の複製を覚えておくだけにし、何も描かない（素の Markdown のまま見える）
type extension struct {
	srv *server.Server
	log *log.Logger
	// setDecorations、setVirtualTexts、setConceals、setNoWraps、notify は、本体へ送る関数である。srv のメソッドを入れる。
	setDecorations  func(ext.DecorationSetParams) error
	setVirtualTexts func(ext.VirtualTextSetParams) error
	setConceals     func(ext.ConcealSetParams) error
	setNoWraps      func(ext.NoWrapSetParams) error
	notify          func(ext.MessageLevel, string) error
	report          func(ext.ProgressReportParams) error
	// getOptions は、本体の設定の値を問い合わせる（option/get）。見出しの # の後ろのタブ文字の幅を数えるのに使う。
	getOptions func(context.Context, ext.OptionGetParams) (ext.OptionGetResult, error)

	// cfg は、initialize で入れ、その後は変えない。
	cfg *config
	// hideInsert は、本体が hideAPIVersion 以降で、インサートモードの窓で描かないことを本体に任せられるかである。
	// initialize で入れ、その後は変えない（ループと解析の goroutine の両方が読む。initialize の応答より前に buffer/open は届かない）。
	hideInsert bool
	// grammarEnv は、文法の置き場所と子プロセスの設定である。newExtension が defaultGrammarEnv で入れ、テストは Serve の前に向け直す。
	grammarEnv tsparser.Env
	// grammarSourceOverride は、テストが設定の代わりに使わせる文法の取得元である。nil なら設定の値を使う。
	grammarSourceOverride *grammarSource
	// prepareHook は、テストが用意の goroutine の始まりを止めるのに使う。nil なら何もしない。
	prepareHook func()
	// processHook は、テストが解析の goroutine の 1 件の処理の始まりを止めるのに使う。nil なら何もしない。
	processHook func()
	// slowCost と typingQuiet は、インサートモードの間の計算をまとめる文書のしきい値と、打鍵が止まったとみなす間である（FR-386）。
	// afterFunc は、typingQuiet の後に関数を呼ぶタイマーを作る（time.AfterFunc）。
	// newExtension が同じ名前の定数と time.AfterFunc で入れ、テストは Serve の前に向け直す。解析の goroutine だけが読む。
	slowCost, typingQuiet time.Duration
	afterFunc             func(time.Duration, func()) stopper

	// 以下はループだけが触る。
	// problems は、設定の誤りである。最初の buffer/open で知らせる。
	problems []string
	// supported は、本体が minAPIVersion 以降かである。warnedOld は、古い本体を知らせたかである。
	supported, warnedOld bool
	// enabled は、描画が有効か（設定の enabled で始まり、コマンドで切り替える）である。
	enabled bool
	// buffers は、描く対象のバッファと、そのバッファについて最後に積んだ窓の条件である。
	buffers map[ext.BufferID]view
	// windows は、窓ごとの最後の知らせである。
	windows map[ext.WindowID]windowState

	mu sync.Mutex
	// pending は、まだ取り出されていない job である。mu で守る。
	pending map[ext.BufferID]*job
	// busy は、解析の goroutine が job を処理している間 true である。mu で守る。
	busy bool
	wake chan struct{}
	stop chan struct{}
	done chan struct{}
	// halted は、halt を呼んだことを表す。halt を呼んだ goroutine（main.run かテスト）だけが触る。
	halted bool
	// cancelFlag は、解析の goroutine が使う文書ごとのブロック用のパーサーの取り消しの印である
	// （Parser.SetCancellationFlag。blockParser で付ける）。halt が 1 にすると、解析中のパーサーは途中でやめる（document.parseSrc）。
	// C の側が解析の間に読むので、pin で動かないようにしておく。
	cancelFlag *uintptr
	pin        runtime.Pinner
	// gstate と langs は、文法の用意の状態と、読み込んだ文法である。mu で守る。langs は gstate が grammarReady のときだけ使える。
	gstate grammarState
	langs  grammars
	// waitingIDs は、文法の用意を待っているバッファである。用意ができたら、kick の job を積む。mu で守る。
	waitingIDs map[ext.BufferID]bool
	// prepCtx は、用意の goroutine の取得とビルドを、拡張機能の終わりに取り消す。prepDone は、動いている用意の goroutine の終わりである。
	prepCtx    context.Context
	prepCancel context.CancelFunc
	prepDone   chan struct{}

	// 以下は解析の goroutine だけが触る。
	docs map[ext.BufferID]*docState
	rend *renderer
	// waiting は、文法の用意を待っているバッファの最新の複製である。
	waiting map[ext.BufferID]*server.Buffer
	// views は、バッファごとの、最後に受け取った窓の条件と描画の有効である（kick の job に使う）。
	views map[ext.BufferID]jobView
}

// jobView は、job の窓の条件と描画の有効の組である。
type jobView struct {
	view    view
	enabled bool
}

// docState は、解析の goroutine が持つ、1 つのバッファの文書と、送った結果の状態である。
type docState struct {
	doc *document
	// version は、doc のもとのバッファのバージョン番号である。
	version ext.Version
	// shown は、最後に送った一覧が空でないかである。描かない間に空の一覧を続けて送らないために使う。
	shown bool
	// warned は、大きすぎるので描かないことを知らせたかである。
	warned bool
	// tab は、バッファのタブ文字の幅（本体の tab.width）である。文書を作るときに 1 回だけ問い合わせる（tabWidth）。
	tab int
	// costs は、直前の 2 回の、編集の後の増分の解析と描画にかかった時間である（古い順）。全文からの解析は数えない。
	costs [2]time.Duration
	// deferred は、インサートモードの間の編集を構文木と全文に適用したまま、解析と描画を遅らせていることを表す（FR-386）。
	deferred bool
	// quiet は、遅らせた計算を、打鍵が止まってから行わせるタイマーである。解析の goroutine だけが触る。
	quiet stopper
	// owed は、まとめずに描かせる job（noDefer）の結果を、次の job が積まれていたので捨てたことを表す。次の job もまとめずに描く。
	owed bool
}

// stopper は、止められるタイマーである（*time.Timer）。
type stopper interface{ Stop() bool }

// slowCost は、インサートモードの間の計算をまとめる文書の、編集 1 回の増分の解析と描画の時間のしきい値である（FR-386）。
// 直前の 2 回がどちらもこれ以上の文書でだけまとめる。2026-12-04 に拡張機能の中で測った、1 文字の編集の後の解析と描画（窓の周りの 300 行）は、
// 日常の文書（docs/ の 3 つと README.md）で中央値 0.3〜3.1 ms、見出しの記号を崩す編集の 1 回だけ最大 46 ms、
// 空行を挟まない 1 万行の段落で 164〜191 ms だった（基本設計の「インサートモードの間の計算」）。
// 値は、日常の文書の最大の 2 倍より大きく、1 万行の段落の最小より小さくした。### の節が 2500 個の 1 万行（42〜265 ms）は、
// 末尾に近い編集でまとめから外れることがある。
// 2 回続けて見るのは、見出しの記号を崩す 1 回だけの遅い編集で、日常の文書をまとめないためである。
const slowCost = 100 * time.Millisecond

// typingQuiet は、遅らせた計算を行う、最後の編集からの間である（打鍵が止まったとみなす間）。
const typingQuiet = 500 * time.Millisecond

// slow は、2 回以上の増分の解析と描画を測り、直前の 2 回がどちらも limit 以上だったかを返す。
func (s *docState) slow(limit time.Duration) bool {
	return s.costs[0] > 0 && min(s.costs[0], s.costs[1]) >= limit
}

// record は、増分の解析と描画にかかった時間 d を、直前の 2 回の記録に足す。
func (s *docState) record(d time.Duration) {
	s.costs[0], s.costs[1] = s.costs[1], max(d, 1)
}

// stopQuiet は、遅らせた計算のタイマーを止める。
func (s *docState) stopQuiet() {
	if s.quiet != nil {
		s.quiet.Stop()
		s.quiet = nil
	}
}

// newExtension は、フックを登録した拡張機能を作り、解析の goroutine を動かし始める。終わったら close を呼ぶ。
func newExtension() *extension {
	x := &extension{
		srv:     server.New(),
		log:     log.New(os.Stderr, "vi-imitation-ext-markdown: ", log.LstdFlags),
		cfg:     defaultConfig(true),
		enabled: true,
		buffers: map[ext.BufferID]view{},
		windows: map[ext.WindowID]windowState{},
		pending: map[ext.BufferID]*job{},
		wake:    make(chan struct{}, 1),
		stop:    make(chan struct{}),
		done:    make(chan struct{}),
		docs:    map[ext.BufferID]*docState{},
		waiting: map[ext.BufferID]*server.Buffer{},
		views:   map[ext.BufferID]jobView{},

		waitingIDs: map[ext.BufferID]bool{},
		grammarEnv: defaultGrammarEnv(),

		slowCost:    slowCost,
		typingQuiet: typingQuiet,
		afterFunc:   func(d time.Duration, f func()) stopper { return time.AfterFunc(d, f) },
	}
	x.prepCtx, x.prepCancel = context.WithCancel(context.Background())
	x.cancelFlag = new(uintptr)
	x.pin.Pin(x.cancelFlag)
	x.srv.ErrorLog = x.log
	x.setDecorations = x.srv.SetDecorations
	x.setVirtualTexts = x.srv.SetVirtualTexts
	x.setConceals = x.srv.SetConceals
	x.setNoWraps = x.srv.SetNoWraps
	x.notify = x.srv.ShowMessage
	x.report = x.srv.ReportProgress
	x.getOptions = x.srv.GetOptions
	x.rend = &renderer{cfg: x.cfg}
	x.srv.OnInitialize(func(_ context.Context, e *server.InitializeEvent) error {
		x.cfg, x.problems = parseSettings(e.Settings, !ext.VersionLess(e.APIVersion, styleAPIVersion))
		x.rend.cfg = x.cfg
		x.enabled = x.cfg.enabled
		x.supported = !ext.VersionLess(e.APIVersion, minAPIVersion)
		// initialize の応答より前に buffer/open は届かないので、解析の goroutine が rend を使い始めるのはこの後である。
		x.rend.concealing = !ext.VersionLess(e.APIVersion, concealAPIVersion)
		x.rend.noWrapping = !ext.VersionLess(e.APIVersion, noWrapAPIVersion)
		x.hideInsert = !ext.VersionLess(e.APIVersion, hideAPIVersion)
		return nil
	})
	x.srv.OnBufferOpen(func(_ context.Context, e *server.BufferOpenEvent) { x.open(e.Buffer) })
	x.srv.OnBufferChange(func(_ context.Context, e *server.BufferChangeEvent) { x.change(e) })
	x.srv.OnBufferClose(func(_ context.Context, e *server.BufferCloseEvent) { x.closeBuffer(e.Buffer) })
	x.srv.OnWindowChange(func(_ context.Context, e *server.WindowChangeEvent) { x.windowChanged(e.Params) })
	x.srv.Command(toggleCommand, func(context.Context, *server.Buffer, *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
		x.toggle()
		return ext.CommandExecuteResult{OK: true}, nil
	})
	go x.work()
	return x
}

// close は、用意の goroutine の取得とビルドを取り消し、解析の goroutine を止めて終わりを待ち（halt）、構文木とパーサーの C のメモリを解放する。
// Serve が戻った後に呼ぶ。テストが使う。拡張機能のプロセスが終わるとき（main.run）は halt だけを呼ぶ。
func (x *extension) close() {
	x.halt()
	for _, s := range x.docs {
		s.stopQuiet()
		s.doc.close()
	}
	clear(x.docs)
	if x.rend.inl != nil {
		x.rend.inl.close()
	}
	// 取り消しの印を読むパーサー（文書ごとのブロック用）をすべて解放したので、印を動かしてよい。
	x.pin.Unpin()
}

// blockParser は、ブロック用の文法 language を設定し、取り消しの印（cancelFlag）を付けたパーサーを作る。解析の goroutine で使う。
// 行の中の文法のパーサー（renderer.inl）には付けない。描く途中で nil の構文木を受け取らないようにするためで、行の中の解析は短い。
func (x *extension) blockParser(language unsafe.Pointer) *sitter.Parser {
	p := newParser(language)
	p.SetCancellationFlag(x.cancelFlag) //nolint:staticcheck // v0.25.0 の ParseWithOptions は ParseOptions を外さず残す（document.parseSrc の doc）
	return p
}

// halt は、用意の goroutine の取得とビルドを取り消して終わりを待ち、解析の goroutine に止まるよう知らせて終わりを待つ。2 回目からは何もしない。
//
// 拡張機能のプロセスが終わるとき（main.run）は、close ではなくこれだけを呼ぶ。
// 構文木とパーサーの C のメモリはプロセスが終われば返るので、解放を待たない（tree-sitter の拡張機能の highlighter.halt と同じ。#556 のレビュー）。
// 用意の goroutine は待つ。取得とビルドの途中で切ると、ロックファイルと置き場所の後始末が走らないためである。
//
// req: FR-387
func (x *extension) halt() {
	if x.halted {
		return
	}
	x.halted = true
	x.prepCancel()
	x.mu.Lock()
	prepDone := x.prepDone
	x.mu.Unlock()
	if prepDone != nil {
		<-prepDone
	}
	close(x.stop)
	// 解析中のパーサーを途中でやめさせる（document.parseSrc）。stop を閉じた後に立てるので、
	// 構文木の無い document を受け取った解析の goroutine は、必ず stopping が真になってから見る（描かずに戻る）。
	atomic.StoreUintptr(x.cancelFlag, 1)
	<-x.done
}

// startPrepare は、文法の用意をまだ始めていなければ（retry が true なら、前に失敗したときも）、用意の goroutine を動かし始め、true を返す。
// ループの上で呼ぶ。開くたびには失敗した用意をし直さない（取得できない環境で、開くたびに待たせて知らせないため）。
//
// req: FR-357
func (x *extension) startPrepare(retry bool) bool {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.gstate != grammarIdle && (!retry || x.gstate != grammarFailed) {
		return false
	}
	x.gstate = grammarPreparing
	done := make(chan struct{})
	x.prepDone = done
	src := x.cfg.grammar
	if x.grammarSourceOverride != nil {
		src = *x.grammarSourceOverride
	}
	go x.prepareLoop(done, src)
	return true
}

// prepareLoop は、用意の goroutine の本体である。文法を用意し、結果を記録して、文法を待っていたバッファを描かせる。
// 失敗したら、理由を 1 回だけ知らせる。バッファは素の Markdown のまま見える。
//
// req: FR-357
func (x *extension) prepareLoop(done chan struct{}, src grammarSource) {
	defer close(done)
	if x.prepareHook != nil {
		x.prepareHook()
	}
	g, err := prepareGrammars(x.prepCtx, x.grammarEnv, src, func(p ext.ProgressReportParams) {
		if err := x.report(p); err != nil {
			x.log.Printf("progress/report: %v", err)
		}
	}, x.log.Printf)
	if x.prepCtx.Err() != nil {
		return
	}
	if err != nil {
		// 知らせてから失敗を記録する（テストは、用意の終わりを待てば知らせも届いているとみなす。idle）。
		x.log.Printf("grammar: %v", err)
		msg := fmt.Sprintf("markdown: 文法を用意できないので装飾しない（:%s で用意し直す）: %s", toggleCommand, firstLine(err.Error()))
		if nerr := x.notify(ext.MessageError, msg); nerr != nil {
			x.log.Printf("message/show: %v", nerr)
		}
		x.mu.Lock()
		x.gstate = grammarFailed
		x.mu.Unlock()
		return
	}
	x.mu.Lock()
	x.gstate, x.langs = grammarReady, g
	for id := range x.waitingIDs {
		if _, ok := x.pending[id]; !ok {
			x.pending[id] = &job{kick: true}
		}
	}
	clear(x.waitingIDs)
	x.mu.Unlock()
	x.signal()
}

// firstLine は、s の最初の行を返す。メッセージの行は 1 行なので、C コンパイラの出力などの続きはログにだけ書く。
func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return strings.TrimRight(s[:i], ":") + "（続きはログ）"
	}
	return s
}

// grammarsReady は、文法を使えるなら、それを返す。
func (x *extension) grammarsReady() (grammars, bool) {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.langs, x.gstate == grammarReady
}

// open は、buffer/open で受け取った全文を、解析の goroutine で全文から解析させる。ループの上で呼ぶ。
// 描く対象でない種類のファイルは解析しない。送り直された全文（buffer/resync の応答）で種類が対象でなくなったら、文書を捨てて描いたものを消させる。
//
// req: FR-357
func (x *extension) open(b *server.Buffer) {
	x.reportProblems()
	id := b.ID()
	_, was := x.buffers[id]
	if b.FileType() != fileType || !x.supported {
		if was {
			delete(x.buffers, id)
			x.put(id, &job{drop: true, version: b.Version()})
		}
		return
	}
	x.startPrepare(false)
	v := x.viewOf(id, was)
	x.buffers[id] = v
	x.put(id, &job{reset: b.Clone(), latest: nil, version: b.Version(), view: v, enabled: x.enabled})
}

// change は、buffer/change の編集を、まだ取り出されていない同じバッファの job に足す。ループの上で呼ぶ。
//
// req: FR-358
func (x *extension) change(e *server.BufferChangeEvent) {
	id := e.Buffer.ID()
	v, ok := x.buffers[id]
	if !ok {
		return
	}
	latest := e.Buffer.Clone()
	x.mu.Lock()
	j, ok := x.pending[id]
	if !ok {
		j = &job{}
		x.pending[id] = j
	}
	j.edits = append(j.edits, e.Edits...)
	j.latest = latest
	j.version = e.ToVersion
	j.view = v
	j.enabled, j.kick, j.onlyDeferred = x.enabled, false, false
	j.typing = x.typing(id)
	x.mu.Unlock()
	x.signal()
}

// typing は、バッファ id を出している窓があり、それがすべてインサートモードかを返す。ループの上で呼ぶ。
// ノーマルモードの窓も出していれば、その窓には一覧が見えるので、計算をまとめない（FR-386）。
func (x *extension) typing(id ext.BufferID) bool {
	shown := false
	for _, w := range x.windows {
		if w.buffer != id {
			continue
		}
		if w.mode != ext.ModeInsert {
			return false
		}
		shown = true
	}
	return shown
}

// flushDeferred は、計算をまとめる条件から外れた（インサートモードを抜けた、ノーマルモードの窓が出した）バッファ id に、
// 遅らせた計算があればすぐ行わせる（FR-386）。ループの上で呼ぶ。
// 積まれた job があれば、その job ではまとめないようにする。無ければ、遅らせた計算があるときだけ描かせる job を積む。
func (x *extension) flushDeferred(id ext.BufferID) {
	if _, ok := x.buffers[id]; !ok {
		return
	}
	x.mu.Lock()
	if j, ok := x.pending[id]; ok {
		j.noDefer = true
	} else {
		x.pending[id] = &job{kick: true, onlyDeferred: true, noDefer: true}
	}
	x.mu.Unlock()
	x.signal()
}

// closeBuffer は、buffer/close を受け取ったバッファの文書を捨てさせる。ループの上で呼ぶ。
func (x *extension) closeBuffer(id ext.BufferID) {
	if _, ok := x.buffers[id]; !ok {
		return
	}
	delete(x.buffers, id)
	x.put(id, &job{drop: true})
}

// windowChanged は、窓の知らせを覚え、描く対象のバッファの窓の条件が変わったら、描き直させる。ループの上で呼ぶ。
// カーソルが動いただけの知らせ（ほとんどの知らせ）では、条件は変わらないので何もしない。
//
// req: FR-361, FR-366
func (x *extension) windowChanged(p ext.WindowChangeParams) {
	old, had := x.windows[p.Window]
	// typed は、知らせの前に計算をまとめる条件（typing）にあったバッファである。知らせの後に条件から外れれば、遅らせた計算を行わせる。
	ids := []ext.BufferID{p.Buffer}
	if had && old.buffer != p.Buffer {
		ids = append(ids, old.buffer)
	}
	var typed []ext.BufferID
	for _, id := range ids {
		if x.typing(id) {
			typed = append(typed, id)
		}
	}
	defer func() {
		for _, id := range typed {
			if !x.typing(id) {
				x.flushDeferred(id)
			}
		}
	}()
	if p.Closed {
		delete(x.windows, p.Window)
	} else {
		x.windows[p.Window] = windowState{
			buffer: p.Buffer, mode: p.Mode, diff: p.Diff, top: p.Top, bottom: p.Bottom,
			rows: p.Rows, cols: p.Columns, left: p.Left,
		}
	}
	if had && (p.Closed || old.buffer != p.Buffer) {
		x.refresh(old.buffer)
	}
	if !p.Closed {
		x.refresh(p.Buffer)
	}
}

// refresh は、バッファ id の窓の条件を作り直し、前に積んだものと違えば、描き直させる。
func (x *extension) refresh(id ext.BufferID) {
	prev, ok := x.buffers[id]
	if !ok {
		return
	}
	v := x.viewOf(id, true)
	if v == prev {
		return
	}
	x.buffers[id] = v
	x.update(id, v)
}

// update は、バッファ id の job の窓の条件と描画の有効を新しくする。編集は無ければ足さない。
func (x *extension) update(id ext.BufferID, v view) {
	x.mu.Lock()
	j, ok := x.pending[id]
	if !ok {
		j = &job{}
		x.pending[id] = j
	}
	j.view = v
	j.enabled, j.kick, j.onlyDeferred = x.enabled, false, false
	j.typing = x.typing(id)
	x.mu.Unlock()
	x.signal()
}

// toggle は、描画の有効を切り替え、すべての対象のバッファを描き直させるか、描いたものを消させる。ループの上で呼ぶ。
//
// req: FR-362
func (x *extension) toggle() {
	// 文法の用意に失敗していれば、切り替えずに用意し直す（描けるようになれば描く）。
	if x.startPrepare(true) {
		x.enabled = true
		return
	}
	x.enabled = !x.enabled
	for id, v := range x.buffers {
		x.update(id, v)
	}
}

// viewOf は、バッファ id を出している窓の知らせから、描くときの条件を作る。
//
// 装飾の一覧は拡張機能とバッファの組ごとに 1 つなので、同じバッファを複数の窓（client）が出していれば、窓ごとには描き分けられない。
// 次のようにまとめる。
//
//   - 本体が hideAPIVersion より古ければ、どれかの窓がインサートモードなら、描かない（素の Markdown を打っている窓で、装飾が本文に
//     重ならないようにする）。新しい本体では、窓のモードで描き直さない。一覧に hideModes を付けて送り、インサートモードの窓では
//     本体が描かない（FR-361）ので、モードが変わっても一覧は同じである
//   - どれかの窓が見比べの片側なら、コードブロックの背景を塗らない
//   - テーブルが収まるかは、最も狭い窓の列数で決め（収まらなければ、素のまま見せるか、折り返さない塊にする。FR-390）、
//     行末から右を塗る幅は、最も広い窓（横のスクロールの位置を足したもの）に合わせる
//   - 描く行の範囲は、窓に見えている行の範囲をすべて含むものにする（rangeOf）
//
// 窓に出ていないバッファ（ほかのタブにあるもの）は、前に積んだ条件（keep が true のとき）の範囲を保ち、インサートモードでないとする。
//
// req: FR-361, FR-366
func (x *extension) viewOf(id ext.BufferID, keep bool) view {
	var v view
	shown := false
	// [seeLo, seeHi) は窓に見えている行の範囲、[lo, hi) はそれを上と下に広げた範囲である。
	var seeLo, seeHi, lo, hi, margin int
	for _, w := range x.windows {
		if w.buffer != id {
			continue
		}
		if w.mode == ext.ModeInsert && !x.hideInsert {
			v.insert = true
		}
		v.diff = v.diff || w.diff
		if w.cols > 0 && (v.minColumns == 0 || w.cols < v.minColumns) {
			v.minColumns = w.cols
		}
		v.fill = max(v.fill, w.cols+w.left)
		m := max(rangeMargin, 2*w.rows)
		a, b := w.top, max(w.bottom, w.top+w.rows)
		if !shown {
			seeLo, seeHi, lo, hi, margin = a, b, max(a-m, 0), b+m, m
		} else {
			seeLo, seeHi, lo, hi, margin = min(seeLo, a), max(seeHi, b), min(lo, max(a-m, 0)), max(hi, b+m), min(margin, m)
		}
		shown = true
	}
	if v.fill == 0 {
		v.fill = defaultFill
	}
	prev, had := x.buffers[id]
	switch {
	case shown && had && keep && prev.from <= max(seeLo-margin/2, 0) && prev.to >= seeHi+margin/2:
		// 見えている行の上と下に余裕を残して前に描いた範囲に収まっていれば、範囲を変えない（スクロールのたびに描き直さない）。
		v.from, v.to = prev.from, prev.to
	case shown:
		v.from, v.to = lo, hi
	case had && keep:
		v.from, v.to = prev.from, prev.to
	default:
		v.from, v.to = 0, defaultRows
	}
	return v
}

// reportProblems は、設定の誤りと古い本体を、最初の 1 回だけメッセージの行に出す。ループの上で呼ぶ。
func (x *extension) reportProblems() {
	if !x.supported && !x.warnedOld {
		x.warnedOld = true
		x.problems = append(x.problems, fmt.Sprintf("本体の拡張機能 API が %s より古いので描かない", minAPIVersion))
	}
	if len(x.problems) == 0 {
		return
	}
	for _, p := range x.problems {
		x.log.Printf("settings: %s", p)
	}
	text := "markdown: " + x.problems[0]
	if n := len(x.problems) - 1; n > 0 {
		text += fmt.Sprintf("（ほか %d 件）", n)
	}
	x.problems = nil
	if err := x.notify(ext.MessageWarning, text); err != nil {
		x.log.Printf("message/show: %v", err)
	}
}

// put は、バッファの job を j で置き換える。まだ取り出されていない前の job は、j が全文から解析し直すか捨てるので要らない。
func (x *extension) put(id ext.BufferID, j *job) {
	x.mu.Lock()
	x.pending[id] = j
	x.mu.Unlock()
	x.signal()
}

func (x *extension) signal() {
	select {
	case x.wake <- struct{}{}:
	default:
	}
}

// idle は、まだ取り出されていない job が無く、解析の goroutine が処理していないかを返す。テストが待つのに使う。
func (x *extension) idle() bool {
	x.mu.Lock()
	defer x.mu.Unlock()
	return len(x.pending) == 0 && !x.busy && x.gstate != grammarPreparing
}

// stopping は、close が解析の goroutine に止まるよう知らせたかどうかを返す。どの goroutine から呼んでもよい。
// 解析の goroutine は、job の間と、編集の適用と解析の途中（document の cancel）でこれを見て、真なら残りを捨てて戻る。
// 本体が終わって接続が切れた後に、溜まった編集を処理し終えるまで拡張機能が残らないようにする（#556）。
//
// req: FR-387
func (x *extension) stopping() bool {
	select {
	case <-x.stop:
		return true
	default:
		return false
	}
}

// work は、解析の goroutine の本体である。stop が閉じるまで、積まれた job を取り出して処理する。
func (x *extension) work() {
	defer close(x.done)
	for {
		select {
		case <-x.stop:
			return
		case <-x.wake:
		}
		x.mu.Lock()
		jobs := x.pending
		x.pending = map[ext.BufferID]*job{}
		x.busy = true
		x.mu.Unlock()
		for id, j := range jobs {
			if x.stopping() {
				return
			}
			x.process(id, j)
		}
		x.mu.Lock()
		x.busy = false
		x.mu.Unlock()
	}
}

// process は、1 つのバッファの job を処理し、描いた結果を送る。
// 処理の間に同じバッファの次の job が積まれていれば、この結果は古いので送らない。
// 描かないとき（古い本体のインサートモード、描画を止めている、大きすぎる）は、装飾と仮想テキストと隠す範囲の一覧を空にする。
// 新しい本体（hideInsert）では、インサートモードの間も、編集のたびに解析し直して送る（インサートモードの窓では本体が描かない）。
// ただし、直前の 2 回の増分の解析と描画がどちらも slowCost 以上の文書では、インサートモードの間の編集は、構文木と全文に適用するだけにし、
// 最後の編集から typingQuiet が過ぎるか、インサートモードを抜けたときに、まとめて解析し直して送る（FR-386）。
// 遅らせている間、本体は前に送った一覧を編集に合わせてずらして持つ（FR-383）。
//
// req: FR-358, FR-361, FR-381, FR-386
func (x *extension) process(id ext.BufferID, j *job) {
	if x.processHook != nil {
		x.processHook()
	}
	s, ok := x.docs[id]
	if j.drop {
		delete(x.waiting, id)
		delete(x.views, id)
		x.mu.Lock()
		delete(x.waitingIDs, id)
		x.mu.Unlock()
		if ok {
			s.stopQuiet()
			s.doc.close()
			delete(x.docs, id)
			// 閉じたバッファ（version が 0）には送らない。種類が対象でなくなったバッファは、描いたものを消させる。
			if s.shown && j.version != 0 {
				x.publish(id, j.version, emptyOutput())
			}
		}
		return
	}
	if !j.kick {
		x.views[id] = jobView{view: j.view, enabled: j.enabled}
	}
	jv := x.views[id]
	langs, ready := x.grammarsReady()
	if !ready {
		// 文法を待つ間は描かない。最新の複製だけを覚え、用意ができたら（kick の job で）そこから解析する。
		// 全文の後に届いた編集をまとめた job では、latest が全文に編集を適用した後の複製である。
		switch {
		case j.latest != nil:
			x.waiting[id] = j.latest
		case j.reset != nil:
			x.waiting[id] = j.reset
		}
		x.mu.Lock()
		if x.gstate == grammarReady {
			// 確かめた後に用意ができた。kick の job を積み直す。
			if _, queued := x.pending[id]; !queued {
				x.pending[id] = &job{kick: true}
			}
			x.mu.Unlock()
			x.signal()
			return
		}
		x.waitingIDs[id] = true
		x.mu.Unlock()
		return
	}
	if x.rend.inl == nil {
		x.rend.inl = newInlineParser(newParser(langs.inline))
	}
	if w, wok := x.waiting[id]; wok && !ok && j.reset == nil {
		s = &docState{doc: newDocument(x.blockParser(langs.block), w.Text(), x.stopping), version: w.Version(), tab: x.tabWidth(id)}
		x.docs[id] = s
		ok = true
	}
	delete(x.waiting, id)
	switch {
	case j.reset != nil:
		if ok {
			s.doc.reset(j.reset.Text())
		} else {
			s = &docState{doc: newDocument(x.blockParser(langs.block), j.reset.Text(), x.stopping), tab: x.tabWidth(id)}
			x.docs[id] = s
		}
	case !ok:
		// 全文を受け取る前の差分は無い（open が先に job を積む）。念のため捨てる。
		return
	}
	if len(j.edits) > 0 {
		if err := s.doc.applyEdits(j.edits); err != nil && !errors.Is(err, errCancelled) {
			x.log.Printf("buffer %d: %v; reparsing the whole text", id, err)
			s.doc.reset(j.latest.Text())
		}
	}
	if x.stopping() {
		// 拡張機能が終わるので、途中でやめた（document の cancel）。描かずに戻る。document は close が捨てる。
		return
	}
	if j.reset != nil || len(j.edits) > 0 {
		s.version = j.version
	}
	if !jv.enabled || jv.view.insert {
		if s.shown {
			s.shown = false
			x.publish(id, s.version, emptyOutput())
		}
		return
	}
	if reason := s.doc.tooLarge(x.rend.cfg.maxBytes, x.rend.cfg.maxLineBytes); reason != "" {
		// 大きすぎるバッファは解析し直さず、描かない（素のまま見せる）。バッファごとに 1 回だけ知らせる。
		if s.shown {
			s.shown = false
			x.publish(id, s.version, emptyOutput())
		}
		if !s.warned {
			s.warned = true
			if err := x.notify(ext.MessageWarning, "markdown: "+reason+"ので、このバッファは装飾しない"); err != nil {
				x.log.Printf("message/show: %v", err)
			}
		}
		return
	}
	if j.onlyDeferred && !s.deferred {
		return
	}
	noDefer := j.noDefer || s.owed
	if j.typing && !noDefer && len(j.edits) > 0 && s.doc.stale && s.slow(x.slowCost) {
		// 遅い文書のインサートモードの間の編集は、構文木と全文に適用したまま、打鍵が止まるまで解析と描画を遅らせる（FR-386）。
		s.deferred = true
		s.stopQuiet()
		s.quiet = x.afterFunc(x.typingQuiet, func() {
			x.mu.Lock()
			if _, queued := x.pending[id]; !queued {
				x.pending[id] = &job{kick: true, onlyDeferred: true}
			}
			x.mu.Unlock()
			x.signal()
		})
		return
	}
	s.stopQuiet()
	s.deferred = false
	incremental := s.doc.stale
	start := time.Now()
	s.doc.parse()
	if x.stopping() {
		return
	}
	x.rend.tab = s.tab
	out := x.rend.render(s.doc, jv.view)
	if incremental {
		s.record(time.Since(start))
	}
	if x.superseded(id) {
		// 結果を送らないので、次の job が描くまで計算は済んでいない。次の job が、遅らせた計算があるときだけ描かせるもの
		// （打鍵が止まったときとインサートモードを抜けたとき）でも描くように、遅らせた計算が残っている印を戻す（PR #554 のレビュー）。
		// インサートモードを抜けたときの計算なら、次の job が抜けた直後にまた入って打った編集でも、まとめずに描く。
		s.deferred = true
		s.owed = noDefer
		return
	}
	s.owed = false
	s.shown = !out.empty()
	x.publish(id, s.version, out)
}

// optionTimeout は、タブ文字の幅の問い合わせ（option/get）を待つ上限である（仮）。
const optionTimeout = time.Second

// tabWidth は、バッファ id のタブ文字の幅を本体に問い合わせる。解析の goroutine で、文書を作るときに呼ぶ。
// 問い合わせられなければ、本体の既定（ui.DefaultTabStop）を使う。
func (x *extension) tabWidth(id ext.BufferID) int {
	ctx, cancel := context.WithTimeout(context.Background(), optionTimeout)
	defer cancel()
	res, err := x.getOptions(ctx, ext.OptionGetParams{Buffer: id, Names: []string{"tab.width"}})
	if err != nil {
		x.log.Printf("buffer %d: option/get: %v; using tab.width %d", id, err, ui.DefaultTabStop)
		return ui.DefaultTabStop
	}
	var tab int
	if json.Unmarshal(res.Values["tab.width"], &tab) != nil || tab <= 0 {
		return ui.DefaultTabStop
	}
	return tab
}

// superseded は、バッファの次の job が積まれているかどうかを返す。
func (x *extension) superseded(id ext.BufferID) bool {
	x.mu.Lock()
	defer x.mu.Unlock()
	_, ok := x.pending[id]
	return ok
}

// publish は、decoration/set と conceal/set と virtualText/set と noWrap/set を送る。送れなければログに書く。
// 本体が範囲を隠せない（concealing が偽）ときは、conceal/set を送らない（古い本体は知らない通知としてログに書く）。
// 本体が行の塊を折り返さずに描けない（noWrapping が偽）ときは、noWrap/set を送らない。
// 隠す範囲とアイコン（仮想テキスト）は、隠す範囲を先に送る。折り返さない塊は、テーブルの罫線と詰め物（仮想テキスト）の後に送る。
// 本体が hideAPIVersion 以降なら、4 つの一覧に、インサートモードの窓では描かない印（hideModes）を付ける（FR-361）。
// 折り返さない塊も同じ印を付け、テーブルを描かないインサートモードの窓では、素のテーブルの行を折り返して見せる（FR-390）。
// 一覧が本体の受信の上限を超えるときは、送らずにログに書く（server.ErrMessageTooLarge）。
//
// req: FR-361, FR-378, FR-381, FR-390
func (x *extension) publish(id ext.BufferID, version ext.Version, out output) {
	var hide []ext.Mode
	if x.hideInsert {
		hide = insertOnly
	}
	if err := x.setDecorations(ext.DecorationSetParams{Buffer: id, Version: version, Decorations: out.decs, HideModes: hide}); err != nil {
		x.log.Printf("buffer %d: decoration/set: %v", id, err)
	}
	if x.rend.concealing {
		if err := x.setConceals(ext.ConcealSetParams{Buffer: id, Version: version, Conceals: out.conceals, HideModes: hide}); err != nil {
			x.log.Printf("buffer %d: conceal/set: %v", id, err)
		}
	}
	if err := x.setVirtualTexts(ext.VirtualTextSetParams{Buffer: id, Version: version, VirtualTexts: out.virts, HideModes: hide}); err != nil {
		x.log.Printf("buffer %d: virtualText/set: %v", id, err)
	}
	if x.rend.noWrapping {
		if err := x.setNoWraps(ext.NoWrapSetParams{Buffer: id, Version: version, Regions: out.noWraps, HideModes: hide}); err != nil {
			x.log.Printf("buffer %d: noWrap/set: %v", id, err)
		}
	}
}
