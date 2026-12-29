// Package command は、編集コマンドの値（internal/input の Command）を実行し、レジスター、ドットリピート、マクロの記録を受け持つ
// （基本設計 2 章、3 章）。
//
// 編集の状態（バッファ、カーソル、望みの列、モード、レジスター、ドットリピートとマクロの記録、直前の f の検索、Ex の状態）は
// State 1 つにまとめる。State はイベントループの goroutine 1 つだけが触る前提で、排他制御をしない（基本設計 2.1）。
// 端末にも拡張機能のプロセスにも依存しない。拡張機能への問い合わせは Extensions を通して呼び出し側が差し込む。
//
// # 使い方
//
// イベントループは、キーを 1 個ずつ State.Feed に渡す。Feed はモードに応じてキーを解釈し、
// 編集コマンドの値が完成すれば実行して、バッファに適用した変更、Ex コマンドが求める動作、失敗を Result で返す。
// カーソルとモードは、Feed の後に Cursor と Mode で読む。
//
// # Vim との対応
//
// 振る舞いは Vim 9.1 を `vim -Nu NONE` で起動したときの既定の設定に合わせる。
// 'shiftwidth' と 'tabstop' は 8、'expandtab' と 'autoindent' はオフ、'joinspaces' はオン、'selection' は inclusive である。
// ただし 'backspace' は、Vim の既定の空ではなく、多くの利用者が設定する "indent,eol,start" に当たる動きにする
// （インサートモードの <BS> で、挿入を始めた位置より前の文字や行の区切りも消せる）。
// Vim と違う点は、各関数の doc コメントに書く。1 つの関数に収まらない違いと未実装の機能（:normal など）は、
// docs/vim-differences.md の一覧に書く。
package command

import (
	"errors"
	"fmt"
	"slices"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command/ex"
	"github.com/piplupflipper/vi-imitation/internal/command/target"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/fold"
)

// Mode は、エディタのモードである（FR-01）。
type Mode int

// モード。
const (
	// ModeNormal は、ノーマルモードである。
	ModeNormal Mode = iota
	// ModeInsert は、インサートモードである。
	ModeInsert
	// ModeVisual は、文字単位のビジュアルモード（v）である。
	ModeVisual
	// ModeVisualLine は、行単位のビジュアルモード（V）である。
	ModeVisualLine
	// ModeCommandLine は、コマンドラインモード（:）である。
	ModeCommandLine
)

// String は、モードの名前を返す。
func (m Mode) String() string {
	switch m {
	case ModeNormal:
		return "normal"
	case ModeInsert:
		return "insert"
	case ModeVisual:
		return "visual"
	case ModeVisualLine:
		return "visual line"
	case ModeCommandLine:
		return "command line"
	}
	return fmt.Sprintf("Mode(%d)", int(m))
}

// visual は、ビジュアルモードのどちらかであるかを返す。
func (m Mode) visual() bool { return m == ModeVisual || m == ModeVisualLine }

// ErrFailed は、操作が成り立たなかったことを表す（Vim がビープを鳴らす場面）。
// モーションの移動先が無い、レジスターが空、回数が行の数を超える、などである。
// 失敗した操作はバッファを変えない。
var ErrFailed = errors.New("command: operation failed")

// ErrInterrupted は、State.Interrupted が true を返したので、マクロの再生を途中で止めたことを表す。
var ErrInterrupted = errors.New("command: interrupted")

// interrupted は、利用者が中断を求めたかを返す。
func (s *State) interrupted() bool { return s.Interrupted != nil && s.Interrupted() }

// failf は、ErrFailed を包んだエラーを返す。
func failf(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrFailed, fmt.Sprintf(format, args...))
}

// Result は、Feed、Execute、ExecuteCommandLine の結果である。
type Result struct {
	// Changes は、バッファに適用した変更を、適用した順に並べたものである。拡張機能へ差分を送る（FR-16）ときに使う。
	Changes []buffer.Change
	// Actions は、Ex コマンドが求めるエディタの動作（保存、終了、ファイルを開く）である。呼び出し側が先頭から順に行う。
	Actions []ex.Action
	// Deferred は、拡張機能が結果を保留した（ErrDeferred）操作である。無ければ nil。
	// 呼び出し側は、結果が届いた時点で State.ApplyDeferred に渡す（FR-18）。
	// Err が ErrQueryPending のときは、再生中に結果を待つために止めた操作で、State.ResumeReplay に渡す（FR-19）。
	Deferred *Deferred
	// Err は、操作の失敗である。マクロの再生は、失敗した時点で止める。
	// 失敗までに適用した変更は Changes に残る。
	Err error
	// Confirm は、Ex コマンドが続きを実行する前に利用者の確認を求めたときに nil でない（逆順の範囲の :4,2d など）。
	// このとき Err は E493 の *ex.Error である。呼び出し側は Confirm.Prompt を示して y か n を受け、State.Confirm に渡す。
	Confirm *ex.Confirm
	// Remaining は、Err が ErrBufferSwitched か ErrShellPending か ErrQueryPending のときの、マクロの再生の残りである。
	// 呼び出し側は、カーソルのあるバッファの State の ContinueReplay（ErrQueryPending なら ResumeReplay）に渡して再生を続ける。
	Remaining []ReplaySegment
	// Message は、操作が利用者に知らせる通知である（検索したパターンと、検索の折り返しの警告）。無ければ Text が空である。
	// 呼び出し側は、Err が nil でなければ Err を優先して知らせる。
	Message Message
	// Shell は、Ex コマンド（:{range}! と :r !）が外部のコマンドの実行を求めたときに nil でない（FR-81）。
	// 呼び出し側はコマンドを実行し、終わったら State.FinishShell に結果を渡す。
	Shell *ex.ShellRequest
	// Yanked は、呼び出しの中で本体の y（yy、Y、yiw、ビジュアルモードの y と Y を含む）がレジスターに写した範囲である。
	// 呼び出しの中で何度ヤンクしても、最後の 1 つだけを持つ。無ければ nil。
	// 呼び出し側は、ヤンクした範囲に一時的に色を付ける（FR-140。internal/editor）。
	Yanked *Yanked
	// Surrounded は、呼び出しの中で囲みの操作（sa、sd、sr）が足した囲みと消した囲みである。最後の 1 つだけを持つ。無ければ nil。
	// 呼び出し側は、その位置を一時的に色で示す（FR-489。internal/editor）。
	Surrounded *Surrounded
}

// Yanked は、本体の y がレジスターに写した範囲である（Result.Yanked）。
// d、c、x のようにテキストを消すオペレーターは、消した範囲を知らせない。ブラックホールのレジスター（"_y）へのヤンクは、
// どこにも写さないので知らせない（nvim 0.12.5 も、"_yy では TextYankPost を起こさない。2026-11-20 に確かめた）。
type Yanked struct {
	// Range は、ヤンクした範囲（半開区間）である。行単位の範囲は、始まりの行の先頭から終わりの行の行末までである。
	// 位置は、ヤンクした時点のテキスト（バージョン番号 Version のテキスト）を指す。
	Range buffer.Range
	// Linewise は、行単位でヤンクしたかである。
	Linewise bool
	// Version は、ヤンクした時点のバッファのバージョン番号である。呼び出しの中でヤンクの後にバッファを変えていれば、今の番号と違う。
	Version uint64
	// Replayed は、マクロの再生かドットリピートの中のヤンクであるかである（Replaying）。
	// nvim の vim.hl.on_yank が、マクロの実行中（reg_executing()）のヤンクに色を付けないのに当たる判断は、呼び出し側が行う。
	Replayed bool
}

// State は、1 つのバッファを編集する状態である。
// ゼロ値は使わず、New で作る。
type State struct {
	// Columns は、望みの列の数え方である。nil なら target.CharColumns を使う。
	// 表示幅で数える実装（internal/ui）は、呼び出し側が差し込む。
	Columns target.Columns
	// ScreenLines は、行を折り返して描くときの見た目の行の数え方である（gj と gk。FR-157）。nil なら折り返さないとして扱い、
	// gj と gk は j と k と同じに動く。スクロールの操作（<C-e>、<C-d>、<C-f>、zt など）も、行の高さをこれで数える。
	// 画面の幅と設定（lineWrap.enabled）で決まるので、呼び出し側（internal/editor）が差し込む。
	ScreenLines target.ScreenLines
	// TextWidth は、文字列 s を列 0 から並べたときの表示幅を、タブ文字の幅 tabStop で数える関数である（字下げの幅の数え方。FR-160）。
	// nil なら、タブ文字は次のタブ位置まで、ほかの文字は 1 列として数える。全角文字の幅を数える実装（ui.StringWidth）は、呼び出し側が差し込む。
	TextWidth func(s string, tabStop int) int
	// IncWords は、<C-a> と <C-x> で切り替える語の組（設定の increment.words。FR-478）である。nil なら true と false の組だけを使う。
	IncWords *target.IncWords
	// Extensions は、拡張機能が提供する操作の問い合わせ先である。nil なら、拡張機能の操作は失敗する。
	Extensions Extensions
	// Ex は、Ex コマンドの呼び出しをまたいで保つ状態である。Mark は New が '< と '> を返す関数にする。
	Ex ex.State
	// Interrupted は、利用者が中断を求めたか（端末の <C-c> など）を返す関数である。nil なら中断しない。
	// マクロの再生（999999999@a など）は、キーやコマンドラインを 1 つ実行するたびにこれを呼び、true なら ErrInterrupted で止める。
	// 再生は Feed の中で同期に進むので、呼び出し側は別の goroutine で立てた印（atomic.Bool など）を読む関数を渡す。
	Interrupted func() bool
	// Viewport は、画面のバッファの表示領域である。スクロールの操作（<C-e>、<C-d>、<C-f>、<PageDown>、zt など。FR-173）が読み書きする。
	// nil なら、スクロールの操作は失敗する。
	Viewport Viewport
	// Navigator は、ジャンプリストとバッファの切り替えの口である。nil なら、ジャンプを記録せず、<C-o>、<C-i>、<C-^> は失敗する。
	Navigator Navigator
	// Mouse は、マウスの出来事の位置を解く口である（FR-181〜FR-185。mouse.go）。nil なら、マウスの出来事の操作は何もしない。
	Mouse Mouse
	// Conceal は、拡張機能が隠した文字の問い合わせ先である（FR-370〜FR-373。conceal.go）。nil なら隠した文字は無い。
	// ノーマルモードとビジュアルモードのカーソルを、隠した文字の上に置かないのに使う。
	Conceal Conceal
	// Folds は、折りたたみの表（範囲と開閉の状態。FR-465、FR-467。fold.go）を返す関数である。関数が nil か、nil を返せば、
	// 折りたためる範囲は無い。返した表は、処理中のキーが変えたテキストに合わせてずらしてあるものにする。za などは、この表を書き換える。
	Folds func() *fold.Table
	// KeyHook は、ノーマルモードでキーの列の途中でないとき（回数の無い " と名前の後を含む。PendingRegister）と、
	// インサートモードのときに、キーを解釈する前に呼ぶ関数である。
	// done が true のキーは、この State では解釈しない。返した誤りは操作の失敗として結果に入れる（ErrBufferSwitched なら、
	// マクロの再生の残りは移った先のバッファで続く）。nil なら呼ばない。
	// 呼び出し側は、キーの列の途中のキーを done で預かってよい。列が当たらなかったら、done を false にして預かったキーを held で返す。
	// State は held を k より先に、通常のキーとして（KeyHook を通さずに）解釈する。
	// Feed の記録とマクロの再生の両方を通るので、呼び出し側が引き受けたキーもマクロに記録され、再生で同じく引き受けられる
	// （ポップアップを閉じる <Esc> と、項目を選ぶ <CR>。internal/editor。PR #242 のレビューの必須 1）。
	KeyHook func(k editcmd.Key, insert bool) (done bool, held []editcmd.Key, err error)
	// CommandLineCheck は、コマンドラインに文字列を入れて止まる操作（editcmd.CommandLineExtension。<leader>ln）で、
	// コマンドラインへ入る前に呼ぶ関数である。text はその操作の Ref.ID（"rename <identifier>" など）である。誤りを返せば、コマンドラインへ入らずに操作の失敗にする。
	// 呼び出し側（internal/editor）は、その文字列の操作を引き受ける提供者が無いバッファで、打った時点で知らせるのに使う。nil なら確かめない。
	CommandLineCheck func(text string) error
	// Component は、バッファが部品（ポップアップとペイン）のもので、どのタブでもないかを返す関数である。nil ならタブとして扱う。
	// マクロの再生が部品を経由して戻ったときに、戻った後の変更を前の変更と 1 つのアンドゥの単位にするのに使う（replayundo.go）。
	Component func() bool

	buf    *buffer.Buffer
	cursor buffer.Position
	want   int
	mode   Mode

	// concealAhead は、処理中のキーで検索のモーションが成り立ったかである。隠した文字の上に着いたカーソルを、動いた向きによらず後ろの
	// 見える文字へ移す（feed と conceal.go の avoidConceal）。一致の始まりが隠れていても、一致の中の見える文字に置くためである。
	concealAhead bool
	// concealMoved は、処理中のキーでモーションがカーソルを動かした（moveMotion か visualRight が成り立った）かである。
	// 隠した文字の上から見える文字へ移すのは、モーションの着地点だけにする（feed）。
	concealMoved bool
	// concealFrom は、検索のモーションで隠した文字に着いたカーソルを見える文字へ移したときの、移す前の位置と移した先と、そのときのバージョン番号である。
	// カーソルが移した先にある間の検索のモーション（n、N など）は、移す前の位置（一致の始まり）から検索する（conceal.go の searchCursor）。
	// 移した先から検索すると、N が同じ一致の始まりに戻り、また同じ見える文字へ移されて進まないためである。
	concealFrom *concealShift
	// concealHold は、インサートモードを抜けた位置のカーソルを、拡張機能の一覧が後から届いても動かさない間かである（conceal.go の ConcealChanged）。
	// インサートモードを抜けたとき（concealNote と SuspendMode）に、そのときのカーソルとバージョン番号（holdAt と holdVersion）と一緒に立てる。
	// カーソルがそこから動くか、バッファが変わったら終わる（concealHeld。スクロール、:w、モードの出入りだけでは終わらない）。
	concealHold bool
	holdAt      buffer.Position
	holdVersion uint64
	// concealPending は、一覧が届いたときに、コマンドラインモードかキーの列の途中で移せなかったかである。
	// ノーマルモードかビジュアルモードで次のキーを解釈する前か、キーの列の途中でないノーマルモードかビジュアルモードへ戻ったキーの後に移す（feed）。
	concealPending bool
	// searchLanded は、直前に解釈したキーの検索のモーションが成り立ったときの、カーソルの位置とバージョン番号である（from と version だけを使う）。
	// 一覧が後から届いて、検索で着いた隠した文字から見える文字へ移すときに、concealFrom を記録するのに使う（ConcealChanged）。
	searchLanded *concealShift

	// scrollAmount は、回数を付けた <C-d> と <C-u> が決めた、送る行数（Vim の 'scroll'）である。0 なら決めていない。
	// scrollAmountRows は、決めたときの表示領域の行数で、表示領域の行数が変わったら決めていないとして扱う（halfAmount）。
	scrollAmount, scrollAmountRows int
	// mouseAnchor は、マウスのボタンを押した位置（ドラッグで選ぶ範囲の始まり）である。ボタンを押していなければ nil である（mouse.go）。
	mouseAnchor *buffer.Position
	// mouseDragging は、ボタンを押した後にドラッグで選び始め、まだ離していないことを表す（MouseDragging）。
	mouseDragging bool
	// mouseBar は、スクロールバーのつまみを押してから離すまでの、つまみのドラッグの状態である。押していなければ nil である（mouse.go）。
	mouseBar *mouseBarDrag

	parser    KeyParser
	registers Registers
	lastFind  target.Find

	// res は、処理中の Feed などの結果を溜める。
	res Result
	// exChanges は、実行中の Ex コマンドラインが適用し、まだ res に入れていない変更である（closedFoldInEx が引く間だけ入れる）。
	exChanges []buffer.Change

	// undoAt は、次の apply が新しいアンドゥの単位を作るときに、変更の前のカーソルとして記録する位置である。
	// undoAtSet が false なら、apply の時点のカーソルを記録する。apply が使うと undoAtSet を戻す（markUndoCursor）。
	undoAt    buffer.Position
	undoAtSet bool

	// ドットリピート（FR-06）。
	dot *editcmd.Command
	// lastChange は、再生（@a）ではない直前の変更である。マクロの再生の置き場の初期値にする（FR-57）。
	// State.dot が再生ではない値の間は、dot より古いことがある（再生の始まりと終わりの noteChange で追いつく）。
	lastChange *editcmd.Command
	dotVisual  visualExtent
	// dotLines は、インサートモードの入力の記録をドットリピートの対象にしたときの、入力の位置を置いた行の範囲の大きさである（FR-141）。
	dotLines dotLines
	// repeatLines は、. が行ごとに入力の位置を置く操作（I と A）を繰り返している間の、位置を置く行の範囲の大きさである（repeat）。
	// lines が 0 なら繰り返しの中ではない。actInsert が読む。
	repeatLines visualExtent
	replaying   bool // ドットリピートの再実行中
	insert      insertState
	visual      visualState
	cmdline     []rune
	// hist は、コマンドラインと検索の入力の履歴である（cmdhistory.go。FR-446）。TakeOverShared で引き継ぐ。
	hist histories
	// walk は、入力している行の、履歴をたどる状態である（cmdhistory.go。FR-447）。引き継がない。
	walk histWalk
	// keyMapped は、処理しているキーが、利用者のキーマップの展開から入ったキーかである（SetKeyMapped）。
	keyMapped bool
	search    *pendingSearch // / か ? でパターンを入力している間の値。Ex コマンドの入力中は nil
	// surround は、囲みの関数名か文字列を入力している間の値である（surroundinput.go。FR-488）。入力していなければ nil である。
	surround *surroundInput
	// lastSurrounds は、直前に入力欄で入力した囲みである（囲みの文字の I。FR-488）。TakeOverShared で引き継ぐ。
	lastSurrounds lastSurrounds
	// searchGen は、/ か ? の入力を始めた回数である（pendingSearch.gen）。
	searchGen uint64
	// searchBackward は、直前の検索（/、?、*、#）が後ろ向きだったかである。n と N の向きを決める。
	searchBackward bool
	// matchCache は、検索の一致の件数（FR-167）のために最後に集めた一致の一覧である（searchCount）。無ければ nil。
	matchCache *matchCache
	recording  rune // マクロの記録先。0 なら記録していない
	recorded   []editcmd.Key
	// feedRecorded は、Feed が次に feed へ渡すキーをマクロに記録したことを表す。hookRecorded は、KeyHook を呼んでいるキーを
	// 記録したことを表す（SubstituteKey が記録を置き換えるかを決める）。
	feedRecorded, hookRecorded bool
	lastPlayed                 rune // @@ が再生するレジスター
	playDepth                  int
	// playUndoStart は、いちばん外側の再生（play、ContinueReplay、ResumeReplay）を始めたときの、アンドゥの単位に最後に付けた識別子である
	// （buffer.Buffer.UndoSeq）。止めたときの末尾（UndoTip）がこれより大きければ、末尾は再生が作った単位である（replayUnit）。
	playUndoStart uint64
	// playUndo は、部品を経由して戻った続きを、部品へ移る前の単位へつなぐための控えである（replayundo.go）。再生の間は nil でない。
	playUndo *replayUndo
	// shellWait は、再生の途中の :{range}! と :r ! で外部のコマンドを待つために止めた（ErrShellPending）ときの控えである。
	// FinishShell が使って下ろす。再生の外で外部のコマンドを求めたら nil にする（applyExResult）。
	shellWait *shellSuspend
	// shellJoin は、FinishShell が再生の途中の外部のコマンドの出力を入れた後の、アンドゥの単位である。
	// 続く ContinueReplay が、再生の残りの変更をこの単位へつなぐ。Feed は下ろす。
	shellJoin *undoJoin
	// lastPut は、直前に実行した値が貼り付けなら、その記録である（FR-55）。execute が値を実行するたびに prevPut へ移して消すので、
	// 別の操作を挟むと無くなる。prevPut は、実行中の値の直前の貼り付けの記録で、<C-p> と <C-n>（actPutCycle）が読む。
	lastPut, prevPut *putRecord
	// keysFed は、解釈したキーの数である（KeysFed）。マクロの再生で解釈したキーも数える。
	keysFed uint64
	// viewMoved は、最後のキーが、表示領域を利用者の指した所に置く操作だったことを表す（TakeViewMoved。smoothscroll.go）。
	viewMoved bool
}

// KeysFed は、この State が解釈したキーの数を返す。利用者が打ったキーに加えて、マクロの再生で解釈したキーも数える。
// 呼び出し側（internal/editor）は、拡張機能に問い合わせた後に次のキーを解釈したかを、この値の変化で調べる
// （popup/show を「次のキー入力で消す」規則。基本設計 6.7）。
func (s *State) KeysFed() uint64 { return s.keysFed }

// KeyParser は、キーを 1 個ずつ受け取り、編集コマンドの値に解釈する口である（基本設計 3 章の「入力の解釈」）。
// internal/input の *Parser が満たす。internal/input は同じ層のパッケージなので、このパッケージは import せず、
// 呼び出し側（internal/editor）が New に渡す。各メソッドの意味は input.Parser の同じ名前のメソッドと同じである。
type KeyParser interface {
	Feed(k editcmd.Key) []editcmd.Result
	// Resolve は、溜めた曖昧なキーの列を、最長の完成した登録に決め、結果と、まだ解釈していない残りのキーを返す（State.settle）。
	Resolve() (results []editcmd.Result, rest []editcmd.Key)
	Pending() bool
	// AwaitsCommand は、次のキーがコマンドの最初のキーになるかと、回数の数字の途中かを返す（State.AwaitsCommand）。
	AwaitsCommand() (ok, counting bool)
	// Settles は、溜めた曖昧なキーの列が、続けて next を打っても、より長い登録に進めないかを返す（State.Settles）。
	Settles(next []editcmd.Key, timeout bool) bool
	// Drop は、解釈の途中の入力を、実行せずに捨てる（State.DropPending）。
	Drop()
	SetRecording(on bool)
	SetVisual(on bool)
	// InsertAction は、インサートモードのキー k に割り当てた操作を返す（FR-127）。insertKey が、文字、<CR>、<Tab>、<Esc> の他のキーで呼ぶ。
	InsertAction(k editcmd.Key) (editcmd.Ref, bool)
	// PendingRegister は、解釈の途中の入力が回数の無い " と名前だけ（"a）なら、その名前と true を返す（FR-315。State.PendingRegister）。
	PendingRegister() (rune, bool)
	// TakeRegister は、PendingRegister が true のとき、その名前を返して解釈の途中の状態を捨てる。そうでなければ 0 を返す。
	TakeRegister() rune
	// Resume は、囲みの文字を受け取る途中か前（sa/）で返した値 cmd（SurroundsLeft が 0 でないもの）を渡し、残りの文字を待たせる（FR-487、FR-488）。
	Resume(cmd editcmd.Command)
}

// New は、バッファ b を編集する State を、ノーマルモード、カーソルは先頭で作る。
// p は、キーを解釈する口である（ふつうは input.NewParser に、拡張機能の操作を足したキーマップを渡したもの）。
// マクロの再生も p を通すので、p は State 専用のものを渡す。
func New(b *buffer.Buffer, p KeyParser) *State {
	s := &State{buf: b, parser: p}
	s.Ex.Mark = s.mark
	s.Ex.ClosedFold = s.closedFoldInEx
	return s
}

// Buffer は、編集しているバッファを返す。
func (s *State) Buffer() *buffer.Buffer { return s.buf }

// Cursor は、カーソルの位置を返す。
// ノーマルモードでは、空の行を除いて行末の位置を指さない。インサートモードでは行末の位置を指しうる。
// ビジュアルモードでは、Vim と同じく、j、k、$ で移った短い行や l で進んだ行で行末の位置を指しうる（visualCursor）。
func (s *State) Cursor() buffer.Position { return s.cursor }

// SetCursor は、カーソルを pos へ移す。バッファの外の位置は最も近い位置に丸める。
// 望みの列は、移した位置の列にする。
// ビジュアルモードでは、行末の位置（行末の後）をそのまま残す（Vim の check_cursor_col は、'selection' が old でない
// ビジュアルモードで NUL の位置を残す。拡張機能の編集の後に呼び出し側が置き直しても、選択が改行を含んだままになる。#89）。
// ビジュアルモードでは、カーソルが動いたなら、カーソルを動かす他の操作と同じく、選択の動く側の端（head）をカーソルに合わせる
// （visualState の doc）。動かなければ head に触れないので、呼び出し側が同じ位置へ置き直しても select-all の選択は残る。
// インサートモードの同時の入力（FR-141）の間にカーソルが動いたなら、カーソルキーで動いたときと同じく同時の入力を終える（endSites）。
// 外からの編集に合わせてカーソルをずらすときは、SetCursor ではなく ShiftPositions を使う。
// 閉じた範囲は開かず、隠した行なら残る行へ移す（読み直しの後にカーソルを戻すときなど）。その位置を見せるときは JumpTo を使う。
func (s *State) SetCursor(pos buffer.Position) { s.setCursor(pos, false) }

// JumpTo は、SetCursor と同じくカーソルを pos へ移し、その行を隠している閉じた範囲を開く。
// 定義への移動、診断への移動、別のバッファへのジャンプのように、その位置を見せるための移動に使う。
//
// req: FR-468
func (s *State) JumpTo(pos buffer.Position) { s.setCursor(pos, true) }

// setCursor は、SetCursor と JumpTo（open が true）である。
func (s *State) setCursor(pos buffer.Position, open bool) {
	old := s.cursor
	s.placeCursor(pos)
	if s.cursor != old {
		s.followCursor()
		s.endSites()
	}
	s.updateWant()
	s.settleFold(open)
}

// ShiftPositions は、利用者の操作でない編集（拡張機能の buffer/edit など）をバッファへ適用した後に、
// カーソルと、ビジュアルモードの選択の両端（anchor と head）と、インサートモードの同時の入力の位置（FR-141）を、
// それぞれ shift でずらしてバッファの中に丸める。
// shift は、編集の前の位置を編集の後の位置へ写す関数である（editor の shiftKept）。
// inside は、位置が編集で置き換えた範囲の内側（範囲の始まりより後ろで、終わりより前）にあったかである。
// 内側の位置は、写した先が範囲の始まりに寄せた位置で、もとの文字との対応が無い。
// 選択の両端は、カーソルのずれではなく自分の位置のずれで動く（SetCursor のように head をカーソルへ合わせない）。
// ビジュアルモードから検索のパターンか囲みの文字列を入力している間（baseMode）も、選択をずらす。入力を終えた後の操作が、ずらす前の
// 位置の文字に働かないようにするためである。
// 普段の状態（head がカーソルにある）では、両方が同じ位置へずれるので、head はカーソルにあるままである。
// カーソルと選択の両端は、内側にあっても寄せた位置に置く。
// 同時の入力の位置も自分の位置のずれで動き、内側にあった位置、バッファの外へ出た位置、ほかの位置と同じ行へ寄った位置は落とす（shiftSites）。
// 望みの列は、ずらした後のカーソルの列にする（SetCursor と同じ）。
// 編集で閉じた範囲が広がってカーソルの行を隠したら、範囲を開く（ShowCursorLine）。
//
// req: FR-141
func (s *State) ShiftPositions(shift func(buffer.Position) (p buffer.Position, inside bool)) {
	to := func(p buffer.Position) buffer.Position {
		q, _ := shift(p)
		return q
	}
	if s.baseMode().visual() {
		s.visual.anchor = s.clampPos(to(s.visual.anchor))
		s.visual.head = s.clampPos(to(s.visual.head))
	}
	s.placeCursor(to(s.cursor))
	s.shiftSites(shift)
	s.updateWant()
	s.ShowCursorLine()
}

// placeCursor は、カーソルを pos へ置き、モードに合わせて丸める（SetCursor の doc）。head と望みの列には触れない。
func (s *State) placeCursor(pos buffer.Position) {
	s.cursor = s.clampPos(pos)
	if m := s.baseMode(); m != ModeInsert && !m.visual() {
		s.cursor = s.clampNormal(s.cursor)
	}
}

// Want は、望みの列（Vim の curswant）を返す。target.WantEOL は「行末」を表す。
func (s *State) Want() int { return s.want }

// Mode は、現在のモードを返す。
func (s *State) Mode() Mode { return s.mode }

// Registers は、レジスターを返す。呼び出し側が読み書きしてよい。
func (s *State) Registers() *Registers { return &s.registers }

// LastFind は、; と , が繰り返す直前の f、F、t、T の検索を返す。
func (s *State) LastFind() target.Find { return s.lastFind }

// Recording は、マクロを記録しているレジスターを返す。記録していなければ 0 を返す。
func (s *State) Recording() rune { return s.recording }

// Pending は、ノーマルモードかビジュアルモードで、キーの列の解釈が途中であるかを返す。
func (s *State) Pending() bool { return s.parser.Pending() }

// AwaitsCommand は、ノーマルモードかビジュアルモードで、次のキーがコマンドの最初のキーになるか（ok）を返す。
// Pending が true でも、回数とレジスター（3、"a）だけを読んだ後なら ok は true である。
// counting は、回数の数字を読んでいる途中で、続く 0 が回数の続きになるかである。
func (s *State) AwaitsCommand() (ok, counting bool) { return s.parser.AwaitsCommand() }

// Settles は、ノーマルモードかビジュアルモードで、待っている曖昧なキーの列が、続けて next を打っても、より長い登録に進めないかを返す。
// timeout は、next の後のキーを待たないことを表す。true なら、呼び出し側は、next を渡す前に Flush で確定させる。
// 確定した操作はモードやカーソルのあるバッファを変えうるので、next の割り当ては、確定させた後に引く。
func (s *State) Settles(next []editcmd.Key, timeout bool) bool {
	return s.parser.Settles(next, timeout)
}

// DropPending は、解釈の途中の入力（回数、レジスター、待っているキーの列）を、実行せずに捨てる。モードと選択は変えない。
func (s *State) DropPending() { s.parser.Drop() }

// Flush は、時間切れで、待っている曖昧なキーの列を確定させて実行する（settle）。
// イベントループは、キーが一定の時間来なかったときに呼ぶ。
func (s *State) Flush() Result {
	s.res = Result{}
	s.settle()
	return s.take()
}

// settle は、ノーマルモードかビジュアルモードで待っている曖昧なキーの列を確定させて実行し、溜めていた残りのキーと next を、
// 1 個ずつ、その時点のモードで解釈する（dispatch）。確定するものが無ければ、next だけを解釈する。
//
// 残りのキーをまとめて Parser に解釈させると、確定した操作がモードを変えた後も、ノーマルモードのキーとして実行してしまう。
// iab を割り当てて ia<BS> と打つと、a は文字にならずに append になり、<BS> が本文の文字を消す。
//
// 再生中の問い合わせの結果を待つために止めた（ErrQueryPending）ら、残りのキーは Parser に渡すだけにし、結果は実行しない（runResults）。
func (s *State) settle(next ...editcmd.Key) {
	var rest []editcmd.Key
	if s.mode == ModeNormal || s.mode.visual() {
		var rs []editcmd.Result
		rs, rest = s.parser.Resolve()
		s.runResults(rs)
	}
	for _, k := range slices.Concat(rest, next) {
		if errors.Is(s.res.Err, ErrQueryPending) {
			s.parser.Feed(k)
			continue
		}
		s.dispatch(k)
	}
}

// PendingChanges は、処理中の Feed、Execute、ApplyDeferred などが、その呼び出しの中でここまでに適用した変更を、適用した順に返す。
// 呼び出しが戻ると Result.Changes として渡す変更と同じものである。
// Extensions の実装は、マクロの再生の途中で問い合わせる前に、ここまでの差分を拡張機能へ送る（FR-16）ためにこれを読む。
// Ex コマンドの途中では、そのコマンドラインがここまでに適用した変更（exChanges）も含める。返したスライスは書き換えない。
func (s *State) PendingChanges() []buffer.Change {
	if len(s.exChanges) == 0 {
		return s.res.Changes
	}
	return slices.Concat(s.res.Changes, s.exChanges)
}

// take は、溜めた結果を返し、溜める場所を空にする。
func (s *State) take() Result {
	r := s.res
	s.res = Result{}
	return r
}

// Feed は、キーを 1 個受け取り、現在のモードに応じて解釈し、完成した操作を実行する。
// マクロの記録中は、受け取ったキーを記録する（FR-05）。
//
// req: FR-01, FR-05
func (s *State) Feed(k editcmd.Key) Result {
	s.res = Result{}
	s.shellJoin = nil
	if s.recording != 0 {
		s.recorded = append(s.recorded, k)
		s.feedRecorded = true
	}
	s.feed(k)
	return s.take()
}

// SubstituteKey は、KeyHook の中から呼び、KeyHook が受けているキーの代わりに、キーの列 keys を KeyHook を通さずに通常のキーとして
// 解釈する。受けているキーをマクロに記録していれば、その記録をキーの列 record に置き換える。インサートモードなら、keys の入力は
// ドットリピートの記録にも入る。呼んだ KeyHook は done を true で返す。
// record は、マクロの再生で KeyHook を通して解釈したときに keys と同じ結果になる列にする。KeyHook が 1 つのキーを複数のキーに
// 広げる（書き足すテキストと入力の行の組の <BS> は、結合文字を前の文字と一緒に消す）なら、record はその広げる前の列である。
// 拡張機能の答えで決まる入力（書き足すテキストと入力の行の組の補完で入れた候補。internal/editor）を、答えでなく入れた文字列として
// 記録し、再生とドットリピートが答えの届く時機に依らずに同じ文字列を入れるために使う（#427）。
func (s *State) SubstituteKey(record, keys []editcmd.Key) {
	if s.hookRecorded && len(s.recorded) > 0 {
		s.recorded = append(s.recorded[:len(s.recorded)-1], record...)
		s.hookRecorded = false
	}
	for _, k := range keys {
		s.dispatch(k)
	}
}

// FeedUnrecorded は、Feed と同じくキーを 1 個解釈するが、記録中のマクロに記録しない。
// 呼び出し側が、記録済みのキーから作ったキーを渡すとき（キーの一覧で選んだキーの実行。internal/editor）に使う。
func (s *State) FeedUnrecorded(k editcmd.Key) Result {
	s.res = Result{}
	s.feed(k)
	return s.take()
}

// feed は、キーを 1 個解釈する。マクロの再生もここを通るので、記録はしない。
// 拡張機能が文字を隠しているバッファでは、ノーマルモードかビジュアルモードで解釈したキーのモーションか編集が、カーソルを隠した文字の上に
// 置いたら、見える文字へ移す（conceal.go の avoidConceal。FR-370）。カーソルが動いた向き（動かなければ後ろ）へ移し、
// 望みの列が変わらなかった（j と k など）なら望みの列を保つ。キーがモーションでなく、カーソルもバッファも変えなかったときは移さない。
// インサートモードで解釈したキー（<Esc> を含む）の後のカーソルは動かさず、次のコマンドはその実際の位置に働く
// （Neovim 0.12.5 と同じ。PR #526 のレビューの必須 1 へのオーケストレータの決め）。編集のコマンド（x、オペレーター、r、~、.、p、J、u）の後に
// 隠した文字の上に残すと、次の x や . が画面に見えない文字を書き換えるので、Neovim と違って移す（PR #526 の再レビューの必須 1）。
// 範囲が後から届いた位置のカーソルは、ConcealChanged で移す（FR-374）。そのための記録（concealNote）は、隠した文字の無い
// バッファでも付ける。一覧がまだ 1 つも届いていないバッファ（開いてすぐ）でも、インサートモードを抜けた位置を覚えておくためである。
// 一覧が届いたときにコマンドラインモードかキーの列の途中で移せなかった（concealPending）なら、ノーマルモードかビジュアルモードで
// 次のキーを解釈する前か、キーの列の途中でないノーマルモードかビジュアルモードへ戻ったキーの後に移す（concealArrive）。
//
// req: FR-370
func (s *State) feed(k editcmd.Key) {
	before, want, version, mode := s.cursor, s.want, s.buf.Version(), s.mode
	s.concealAhead, s.concealMoved = false, false
	if !s.concealActive() {
		s.feedKey(k)
		s.concealNote(mode)
		return
	}
	if s.concealPending && (mode == ModeNormal || mode.visual()) {
		s.concealArrive()
		before, want = s.cursor, s.want
	}
	s.feedKey(k)
	s.concealNote(mode)
	if mode == ModeInsert {
		return
	}
	if s.concealMoved || s.cursor != before || s.buf.Version() != version {
		s.avoidConceal(s.concealAhead || !s.cursor.Less(before), s.want == want)
	}
	if s.concealPending && (s.mode == ModeNormal || s.mode.visual()) && !s.parser.Pending() {
		s.concealArrive()
	}
}

// feedKey は、feed の、隠した文字の扱いを除いた部分である。
func (s *State) feedKey(k editcmd.Key) {
	s.keysFed++
	s.viewMoved = false
	recorded := s.feedRecorded
	s.feedRecorded = false
	if s.mouseBar != nil && !k.IsMouse() {
		// スクロールバーのつまみのドラッグの途中でマウスでないキーを受けたら、ドラッグを終える（FR-210。mouse.go の mouseBarMove）。
		s.mouseBar = nil
	}
	if h := s.KeyHook; h != nil && (s.mode == ModeInsert || (s.mode == ModeNormal && (!s.parser.Pending() || s.hasPendingRegister()))) {
		s.hookRecorded = recorded
		done, held, err := h(k, s.mode == ModeInsert)
		s.hookRecorded = false
		if done {
			if err != nil {
				s.fail(err)
			}
			return
		}
		// 呼び出し側が途中まで預かったキーの列が当たらなかった。預かったキーを通常のキーとして解釈してから k を解釈する
		// （Vim のマッピングの途中で当たらなかったキーの扱いと同じ。PR #242 の再レビューの必須）。
		for _, hk := range held {
			s.dispatch(hk)
		}
	}
	s.dispatch(k)
}

// PendingRegister は、ノーマルモードで、解釈の途中の入力が回数の無い " と名前だけ（"a）であれば、その名前と true を返す。
// この間も KeyHook を呼ぶ。KeyHook は、受けたキーを拡張機能のポップアップのキー（contributes.popupKeys）に当てるなら、
// TakeRegister で名前を受け取り、拡張機能へ知らせる（view/key の register。FR-315）。当てないキー（held で返すキーを含む）は、
// 名前を残したまま通常のキーとして解釈するので、"ayy などは今までどおり動く。名前は検査していない（FR-50 の検査は呼び出し側が行う）。
//
// req: FR-315
func (s *State) PendingRegister() (rune, bool) {
	if s.mode != ModeNormal {
		return 0, false
	}
	return s.parser.PendingRegister()
}

// hasPendingRegister は、PendingRegister が true かを返す。
func (s *State) hasPendingRegister() bool {
	_, ok := s.PendingRegister()
	return ok
}

// TakeRegister は、PendingRegister が true のとき、その名前を返して解釈の途中の " と名前を捨てる。そうでなければ 0 を返す。
// KeyHook の中から呼ぶ（PendingRegister の doc）。
func (s *State) TakeRegister() rune {
	if s.mode != ModeNormal {
		return 0
	}
	return s.parser.TakeRegister()
}

// dispatch は、キー k をモードに応じて解釈する（feed の KeyHook の後の部分）。
func (s *State) dispatch(k editcmd.Key) {
	switch s.mode {
	case ModeInsert:
		s.insertKey(k)
		s.settleFold(false) // カーソルキーや <BS> で閉じた範囲に入ったら開く（FR-468）
		return
	case ModeCommandLine:
		s.cmdlineKey(k)
		return
	case ModeVisual, ModeVisualLine:
		if k.Code == editcmd.CodeEsc && !s.parser.Pending() {
			s.exitVisual()
			return
		}
	case ModeNormal:
	}
	if s.parser.Settles([]editcmd.Key{k}, false) {
		// 待っている操作（i と、より長い登録 iab の i）が、k では長い方に進めない。操作を実行してから、残りのキーと k を解釈する。
		s.settle(k)
		return
	}
	s.runResults(s.parser.Feed(k))
}

// runResults は、Parser の結果を順に実行する。
// 再生中の問い合わせの結果を待つために止めた（ErrQueryPending）ら、残りの結果は実行しない。
// 待つ間に実行すると、結果が届いて操作を実行し直す（ResumeReplay）ときに、バッファかカーソルが変わっているためである。
func (s *State) runResults(rs []editcmd.Result) {
	for _, r := range rs {
		if errors.Is(s.res.Err, ErrQueryPending) {
			return
		}
		switch r.Status {
		case editcmd.StatusDone:
			s.run(r.Command)
		case editcmd.StatusInvalid:
			s.fail(failf("invalid key sequence"))
		case editcmd.StatusCanceled:
		}
	}
}

// fail は、失敗を結果に記録する。最初の失敗を残す。
func (s *State) fail(err error) {
	if s.res.Err == nil {
		s.res.Err = err
	}
}

// Execute は、編集コマンドの値 cmd を実行する。
// キーを通さずに値を実行したいとき（拡張機能の操作をコマンドから呼ぶなど）に使う。Feed も内部でこれと同じ処理を通る。
func (s *State) Execute(cmd editcmd.Command) Result {
	s.res = Result{}
	s.run(cmd)
	return s.take()
}

// run は、値を実行し、失敗を結果に記録する。
// 拡張機能が結果を保留した（ErrDeferred）場合は、再生中でなければ失敗にせず、Result.Deferred に記録する。
// ドットリピートとマクロの再生の中で保留が返った場合は、失敗として扱う（FR-19）。
func (s *State) run(cmd editcmd.Command) {
	d := Deferred{Command: cmd, Version: s.buf.Version(), Cursor: s.cursor, mode: s.mode, anchor: s.visual.anchor, head: s.visual.head, want: s.want}
	err := s.execute(cmd)
	switch {
	case err == nil:
	case errors.Is(err, ErrDeferred) && !s.Replaying() && s.res.Deferred == nil &&
		cmd.Kind != editcmd.KindRepeat && cmd.Kind != editcmd.KindPlay:
		// 保留した操作は、まだ行っていないものとして扱う。ビジュアルモードのオペレーターが動かしたカーソルを戻す。
		s.cursor, s.want = d.Cursor, d.want
		s.res.Deferred = &d
	case errors.Is(err, ErrQueryPending):
		s.suspendQuery(d, err)
	default:
		s.fail(err)
	}
}

// suspendQuery は、再生中の問い合わせの結果を待つために、操作 d を Result.Deferred に入れて再生を止める（ErrQueryPending）。
// 保留した操作は、まだ行っていないものとして扱い、カーソルを戻す（ErrDeferred と同じ）。
// 入れ子の操作（. が繰り返す操作）で内側が既に入れていれば、内側のものを残す。
func (s *State) suspendQuery(d Deferred, err error) {
	if s.res.Deferred == nil {
		s.cursor, s.want = d.Cursor, d.want
		// 続けるときに、止める前の再生の単位へつなぎ、ドットリピートの値などを止めたときのものに戻す（ResumeReplay）。
		d.replay = &replaySnapshot{repeat: s.repeatState()}
		if s.playDepth > 0 {
			d.replay.join = s.replayUnit()
		}
		s.res.Deferred = &d
	}
	s.fail(err)
}

// execute は、編集コマンドの値を 1 つ実行し、成り立ったら、カーソルのある閉じた範囲を開くか、カーソルを残る行へ移す（settleFold）。
//
// req: FR-02, FR-468
func (s *State) execute(cmd editcmd.Command) error {
	before := s.cursor
	err := s.executeCommand(cmd)
	if err == nil && s.mode != ModeCommandLine { // / と ? は、パターンを決めて実行し直したとき（finishSearch）に開く
		s.settleFold(s.opensFold(cmd, before))
	}
	return err
}

// executeCommand は、execute の、折りたたみの扱いを除いた部分である。
func (s *State) executeCommand(cmd editcmd.Command) error {
	// 貼り付けの置き換え（FR-55）の対象は、直前の値の貼り付けだけである。
	s.prevPut, s.lastPut = s.lastPut, nil
	if (cmd.Kind == editcmd.KindMotion || cmd.Kind == editcmd.KindOperator) && cmd.Target.Pattern == "" {
		if delim, ok := cmd.Target.SearchDelim(); ok {
			// / と ? は、パターンをコマンドラインで受け取ってから実行する。
			s.startSearch(cmd, delim)
			return nil
		}
	}
	if err := s.checkNames(cmd); err != nil {
		return err
	}
	if cmd.Kind == editcmd.KindAction && isKeymapCommand(cmd.Action) {
		// 設定の keymap に書いた Ex コマンド（FR-154）。編集を禁止したバッファの検査とドットリピートの記録は、
		// コマンドラインで打ったときと同じく Ex コマンドの側に任せる。誤りは keymapCommand が Result.Err に入れる。
		s.keymapCommand(cmd.Action.ID)
		return nil
	}
	if cmd.Kind == editcmd.KindAction && cmd.Action.CommandLine() {
		// コマンドラインに文字列を入れて止まる操作（<leader>ln の :rename ）。テキストを変えないので、
		// 編集を禁止したバッファでも断らず、ドットリピートにも記録しない（: と同じ）。
		return s.startCommandLine(cmd.Action)
	}
	if err := s.checkReadOnly(cmd); err != nil {
		return err
	}
	// 囲みの操作は、入力欄と残りの囲みの文字がそろってから実行する（surroundinput.go）。
	cmd, ok, err := s.surroundReady(cmd)
	if !ok || err != nil {
		return err
	}
	switch cmd.Kind {
	case editcmd.KindMotion:
		if s.mode.visual() {
			return s.visualMotion(cmd)
		}
		return s.moveMotion(cmd)
	case editcmd.KindOperator:
		if s.mode.visual() {
			return s.visualOperator(cmd)
		}
		return s.change(cmd, func() error { return s.operator(cmd) })
	case editcmd.KindAction:
		return s.change(cmd, func() error { return s.action(cmd) })
	case editcmd.KindRecordStart:
		return s.startRecording(cmd.Char)
	case editcmd.KindRecordStop:
		s.stopRecording()
		return nil
	case editcmd.KindPlay:
		return s.play(cmd)
	case editcmd.KindRepeat:
		return s.repeat(cmd)
	}
	return failf("unknown command kind %d", cmd.Kind)
}

// checkNames は、値が指定したレジスターの名前（"x の x、q と @ の引数）を確かめ、使えない名前なら *InvalidRegisterError を返す（FR-50）。
// 入力の解釈は名前を検査せずに値へ入れるので、拡張機能のオペレーターと操作に渡す名前も含めてここで確かめる。
// @ の引数の @（@@）は、レジスターの名前ではないので通す。Vim の @: は持たない（要件定義 1.1）ので、: も E354 にする。
//
// req: FR-50
func (s *State) checkNames(cmd editcmd.Command) error {
	if err := checkRegister(cmd.Register); err != nil {
		return err
	}
	switch cmd.Kind {
	case editcmd.KindRecordStart:
		if !recordable(cmd.Char) {
			return &InvalidRegisterError{Name: cmd.Char}
		}
	case editcmd.KindPlay:
		// 再生できるのは a〜z（A〜Z は a〜z と同じ）と @（@@）だけである。@_ は、空の再生をドットリピートの対象にしないよう失敗させる。
		if c := cmd.Char; c != '@' && !recordable(c) {
			return &InvalidRegisterError{Name: c}
		}
	case editcmd.KindMotion, editcmd.KindOperator, editcmd.KindAction, editcmd.KindRecordStop, editcmd.KindRepeat:
	}
	return nil
}

// change は、バッファを変えうる操作 f を、アンドゥの 1 単位として実行する（FR-07）。
// インサートモードへ移った場合は、グループを開いたままにし、インサートモードを抜けるときに閉じる。
//
// req: FR-07
func (s *State) change(cmd editcmd.Command, f func() error) error {
	s.buf.BeginUndoGroup()
	err := f()
	if s.mode == ModeInsert && err == nil {
		return nil
	}
	s.buf.EndUndoGroup()
	if err == nil {
		s.recordDot(cmd)
	}
	return err
}

// apply は、編集の列を 1 つのトランザクションとしてバッファに適用し、変更を結果に溜める。
func (s *State) apply(edits ...buffer.Edit) error {
	if len(edits) == 0 {
		return nil
	}
	return s.applyTx(buffer.Transaction{BaseVersion: s.buf.Version(), Edits: edits})
}

// applyTx は、拡張機能が返したトランザクションを適用する。元にしたバージョン番号が違えば失敗する（FR-15）。
// 適用が新しいアンドゥの単位を作ったなら、その単位に変更の前のカーソルを記録する（markUndoCursor）。
func (s *State) applyTx(tx buffer.Transaction) error {
	at := s.cursor
	if s.undoAtSet {
		at = s.undoAt
	}
	ch, err := s.buf.Apply(tx)
	if err != nil {
		return err
	}
	if len(tx.Edits) > 0 {
		s.undoAtSet = false
		s.buf.SetUndoCursor(at)
	}
	s.res.Changes = append(s.res.Changes, ch)
	return nil
}

// markUndoCursor は、次の apply が作るアンドゥの単位に記録する、変更の前のカーソルの位置を p にする。
// Vim は、変更を始める前にカーソルを動かしてから単位を作る操作がある（dd は最初の空白でない文字へ、オペレーターは範囲の始まりへ）。
// その位置を、アンドゥとリドゥの後にカーソルを戻す先として記録する（actUndo）。
func (s *State) markUndoCursor(p buffer.Position) {
	s.undoAt, s.undoAtSet = p, true
}

// clearUndoCursor は、markUndoCursor で決めた位置を、apply が使わなかった場合も含めて捨てる。
// 変更しなかった操作（y など）の位置が、後の操作のアンドゥの単位に残らないようにする。
func (s *State) clearUndoCursor() {
	s.undoAtSet = false
}
