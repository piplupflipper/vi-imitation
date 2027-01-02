package editor

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// 複数の編集の client とタブ（基本設計 1.2、2.1、4.4 の「client ごとのタブとバッファ」。FR-58、FR-62〜FR-65、FR-113、FR-114、FR-124）。
//
// # client ごとの状態
//
// イベントループは server に 1 つで、どの client のキーも、届いた順に 1 件ずつこの Editor が処理する（基本設計 2.1）。
// 画面に関わる状態（viewFields: 端末、描画の部品、カーソルのあるタブ、裏のタブ、ジャンプリスト、メッセージ、ホバー、
// レジスターの一覧の窓、キーマップの途中の状態）は client ごとに持つ。置き場所は、client ごとの clientView.v だけである。
// Editor は、扱う client の clientView.v を指すポインターを埋め込む。ポインターを client のものに替えることを「読み込む」と呼ぶ
// （switchView）。e.cur のような Editor の欄の参照は、読み込んでいる client の状態を読み書きする。
// 1 つの client を対象にする処理は、対象を後から替えない受け手（session.go の session）へ移していて、今は両方がある。
//
// キーを処理するときは、そのキーの client を読み込み（useClient）、操作中の client（op）にする。
// 拡張機能のイベント（editor/open など）は、操作中の client の状態で処理する。
// 描画は client ごとに読み込み直して行い（render）、終わったら操作中の client に戻す。
//
// # client の間で共有する状態
//
// レジスターとその履歴、コマンドラインと検索の入力の履歴、直前の検索、直前の :s、直前の f、ドットリピートの値、@@、直前に入力した囲みは、
// server に 1 つで共有する（FR-58）。Editor.shared（command.Shared）が持ち、全ての表示の command.State が同じものを指す（bufView.bind）。
// 拡張機能の応答か外部のコマンドを待つために止めた操作と再生は、止めたときの値を自分で持つ。待つ間に別の client が打ったキーの値は、
// 止めた操作に混ざらない。止めた操作が後から書く値も、待つ間に始めた操作の値を上書きしない（command パッケージの repeat.go）。
// 記録している途中のマクロは共有せず、client ごとに持つ（clientView.recorder）。記録は、記録を始めた client のキーだけを記録する。
// 記録したレジスターは共有するので、client A で qa で記録したマクロを、client B で @a で再生できる。
//
// # 問いと外部のコマンド
//
// 確認の問い（:s///c、外で変わったファイルへの :w の問いなど）と、拡張機能の選択肢の問い（choice/ask）は server に 1 つで、
// 問いを出した時点の操作中の client（拡張機能の問いは、その拡張機能へ問い合わせを始めた client。asker）の画面にだけ出す。
// 答えるまで、他の client のキーは処理せずに列に残し、その client には待っていることを出す（仮）。
// Vim の問いと同じく、答えるまで他の処理をせず、問いを出したバッファと範囲を変えないためである。
// 問いを出した client が終わったら、問いは取り下げる（cancelQuestions）。
//
// # 拡張機能が後から届けるもの
//
// editor/open、message/show、choice/ask、期限 0 の問い合わせの結果は、その拡張機能へ最後に問い合わせを始めた client に出す（extView。仮）。
// ホバー（popup/show）は、そのバッファをカーソルのあるタブに持つ client に出す。
// buffer/save、:ext sync、外での変更の知らせのうち、誤りと警告は、操作中の client と、頼んだ client の両方に出し、
// ふつうの知らせは、頼んだ client に出す（messages.go の otherAsker の前の規則）。頼んだ client は、message/show と同じ client、
// コマンドを実行した client、バッファをタブに持つ client である。
// 外部のコマンド（:{range}! と :r !）の実行中は、コマンドを打った client のキーだけを列に残し、他の client のキーは処理する（仮。基本設計 4.9）。
// 外部のコマンドと、再生中の拡張機能の応答の待ち（replayWait）は、待っている client の <C-c> だけで中断する（interruptShell、interruptReplay）。
// マクロの再生のキーを解釈している間と、再生中でない応答の待ち（Editor.wait）は、イベントループを止めるが、操作中の client の <C-c> だけで中断する。
// マクロの再生は、操作中の client の端末の入力が閉じていれば、ほかの client の <C-c> でも中断する（replayInterrupted）。
// Editor.wait の間のほかの client の <C-c> は、その client の外部のコマンドをその場で、ほかの待ちを Editor.wait の後で中断する。
//
// # client の終わり
//
// client の最後のタブを閉じた（:q、:bd、:qa）client は終わる（FR-114）。最後の client が終われば Run が戻る（FR-61）。
// 端末の入力が閉じた（ペインを閉じた、client が異常終了した）client も終わる。そのとき、未保存の変更の無いタブのバッファは閉じ、
// 未保存の変更のあるバッファは、どのタブにもならないバッファとして残す（仮。:ls に出し、:b で開ける。変更を失わないため）。

// ClientInfo は、編集の client が server に知らせる、client ごとの情報である（基本設計 1.2。PR #207 の未確認事項）。
type ClientInfo struct {
	// ID は、server が接続ごとに割り当てた識別子である。:ls と、別の client のタブを知らせるメッセージに出す。
	ID ClientID
	// Pane は、client のペインの識別子（tmux の TMUX_PANE、herdr の HERDR_PANE_ID）である。FR-63 のフォーカスの移動に使う。
	// 端末多重化ソフトの外では空である。ポップアップの中の client（InPopup）では、ポップアップの下のペインである。
	// ペインを分ける・フォーカスを移す・端末多重化ソフトのポップアップを開く箇所は、これを直に読まずに layoutPane を通す。
	Pane string
	// WorkDir は、client の作業ディレクトリである。:e などの相対パスと、:ls のバッファの名前と、外部のコマンドの作業ディレクトリに使う。
	// 空なら Config.WorkDir を使う。
	WorkDir string
	// Env は、外部のコマンドの環境変数に、Config.ChildEnv の前に足す "名前=値" の列である（client のペインの TMUX_PANE など）。
	// server のプロセスの環境は、最初の client のものなので、client ごとに上書きする。
	Env []string
	// Files は、client の起動の引数のファイル（絶対パス）である。Attach が、その client のタブとして開く。
	Files []string
	// ReadOnly は、Files と Stdin を編集を禁止した状態で開くことを表す（-R。FR-119）。
	ReadOnly bool
	// Stdin は、client が起動の引数の - で標準入力から読んだ中身である（FR-158）。nil なら - を書いていない。
	// Attach が、Files より前に、名前の無いバッファのタブとして開く（newStdinBuffer）。開いた後は覚えておかない。
	Stdin *string
	// Line は、起動の引数の +{行番号}（FR-344）の行番号で、0 なら書いていない。Attach が、最初のタブのカーソルをその行に置く（startLine）。
	Line int
	// Remote は、client が -remote（FR-342）で起動したことを表す。Files がすべて別の client のタブなら、Attach はこの client を繋がずに
	// ErrHandedOver を返す（handOver）。
	Remote bool
	// RemoteTab は、client が -remote-tab（FR-355）で起動したことを表す。Remote と一緒に立てる。
	// ポップアップの中（InPopup）で、そのポップアップの下のペインの編集の client がいれば、Attach は Files のうち誰のタブでもないものを
	// その client のタブに開いてから、Remote と同じく見せて ErrHandedOver を返す（handOver）。
	RemoteTab bool
	// InPopup は、client が端末多重化ソフトのポップアップ（:terminal.popup）の中で起動したことを表す（protocol.Hello.InPopup。FR-354）。
	// Pane はポップアップの下のペインなので、ペインを分ける・フォーカスを移す・端末多重化ソフトのポップアップを開く先にはしない（layoutPane）。
	InPopup bool
}

// layoutPane は、ペインを分ける・フォーカスを移す・端末多重化ソフトのポップアップを開く先にできる、client のペインの識別子を返す。
// ポップアップの中の client（InPopup）では、Pane が裏にある下のペインなので空を返し、端末多重化ソフトの外の client と同じに扱わせる（FR-354）。
// -remote が閉じるポップアップを決める（handOver）など、ポップアップの下のペインそのものが要る箇所は Pane を読む。
//
// req: FR-354
func (i ClientInfo) layoutPane() string {
	if i.InPopup {
		return ""
	}
	return i.Pane
}

// viewFields は、編集の client ごとの画面の状態である。clientView.v に置き、Editor は、読み込んでいる client のものを指す。
type viewFields struct {
	term     Terminal
	renderer *ui.Renderer
	// remap は、利用者のキーマップの展開と、その途中の状態である。
	remap *remapper
	// cur は、カーソルのあるタブの表示である。
	cur *bufView
	// alt は、裏のタブ（直前にカーソルのあったタブ。<C-^> の移り先、:ls の #）の表示である。無ければ nil。
	alt *bufView
	// jumps と jumpIdx は、ジャンプリストと、<C-o> と <C-i> が次に読む位置である（buffers.go）。client ごとに持つ（基本設計 4.4 の「client ごとのジャンプリスト」。仮）。
	// jumpIdx が len(jumps) なら、末尾の次（最後のジャンプの後に <C-o> をまだ打っていない）を指す。
	jumps   []jumpEntry
	jumpIdx int
	message ui.Message
	// extMessage は、最後に拡張機能の message/show で出したメッセージである。
	// message と違えば、メッセージの行のものは本体が出したものである（showExtMessage が本体の誤りを上書きしないために使う）。
	extMessage ui.Message
	// popupNotice は、最後に出した、端末多重化ソフトのポップアップを開けない知らせである（messages.go の showPopupNotice）。
	popupNotice popupNotice
	// skipNotice は、最後に出した、保存の前の整形を省いた知らせである（save.go の showSkipped）。
	skipNotice skipNotice
	// notice は、拡張機能の保存、:ext sync、外での変更の知らせのうち、最後に出したものである（messages.go の shownNotice）。
	notice shownNotice
	// offscreenNote は、メッセージの行に出した、画面に出さないバッファを閉じた知らせである（offscreen.go）。
	offscreenNote offscreenNote
	// float は、出しているポップアップである（popup.go）。nil なら出していない。
	float *floatState
	// panes は、この client を元の client にして、拡張機能が pane/open で端末多重化ソフトのペインに開いた部品を、開いた順に並べたものである
	// （component.go。FR-115）。
	panes []*floatState
	// popupMark は、最後に拡張機能の操作（command/execute と provider/invoke）を問い合わせた State と、
	// その時点の command.State.KeysFed の値である（invokeResult）。showPopup が、問い合わせの後に次のキーを解釈したかを調べる。
	popupMark popupMark
	// regList は、:registers で出したレジスターの一覧の窓である（reglist.go）。nil なら出していない。
	regList *regListState
	// inc は、/ か ? でパターンを打っている間の、打つたびの検索の状態である（incsearch.go。FR-153）。打っていなければ nil。
	inc *incSearch
	// wild は、コマンドラインの補完の状態である（cmdcomplete.go。FR-195）。補っていなければ nil。
	wild *wildMenu
	// icomp は、インサートモードの補完の状態である（insertcomplete.go。FR-420）。補完を受けたことが無ければ nil。
	icomp *insertCompletion
	// isig は、インサートモードのシグネチャの窓の状態である（insertsig.go。FR-428）。インサートモードで問い合わせを受ける場面でなければ nil。
	isig *insertSignature
	// quit は、client の最後のタブを閉じたので、この client を終えることを表す（reapClients が外す）。
	quit bool
}

// clientView は、繋いでいる編集の client 1 つである。
type clientView struct {
	info ClientInfo
	// v は、この client の画面の状態である。この client を読み込んでいる間は、Editor の欄（e.cur など）も、この v を指す。
	v viewFields
	// tabs は、この client のタブの並びである（FR-62）。各タブの client はこの client で、place は atTab である。
	tabs []*bufView
	// recorder は、この client が記録している途中のマクロである。この client のタブと、この client が出すポップアップとペインの
	// 部品の State が、受けたキーをここに記録する（bufView.bind）。client が終わると、記録の途中の列は捨て、レジスターは変えない。
	recorder *command.Recorder
	// size は、端末から届いた最新の大きさ（[2]int）である。入力を読む goroutine が置き、イベントループが読む。
	size atomic.Value
	// focus は、この client の端末のフォーカスの状態である（focus.go。FR-415、FR-416）。入力を読む goroutine が置き、イベントループが読む。
	focus termFocus
	// intr は、この client の <C-c> を受けて、まだ処理していないことを表す。外部のコマンドの中断と、先打ちのキーを捨てるのに使う。
	intr atomic.Bool
	// popupHold は、この client で打った :terminal.popup の窓（herdr app。Config.RunPopupWaits）が開いている間の印である（0 なら無い）。
	// その間、この client の端末のキーは編集に使わずに捨てる（popupHeldKey）。イベントループだけが触る。
	popupHold uint64
	// popupHoldEnded は、窓のコマンドが終わった :terminal.popup の印のうち、最も新しいものである（startPopupHold が終わった後に始めない）。
	popupHoldEnded uint64
	// popupRemoted は、この client のペインの上の窓からの -remote で、この client のタブへ移ったとき（handOver）に、最後に付けていた
	// :terminal.popup の印である。印がこれ以下の窓は、後から開いた知らせと中継の知らせが届いても案内を出さない（showPopupGuide。#1066）。
	// 印は窓が開く前に付けるので（startPopupShell）、前の窓が閉じるのを待っている次の窓も含む。待っている間に前の窓から -remote が届くと、
	// 次の窓が開いたときの案内を出さない。中継が繋いでいなければ、<C-c> でない最初のキーで案内を出し、キーは捨てる（popupHeldKey）。
	// 中継が繋いでいれば、キーは窓のコマンドへ届くが、中継の案内は、その窓が閉じるまで出さない。その次に開く窓では、どちらの案内も出す。
	popupRemoted uint64
	// popupRelay は、この client で打った :terminal.popup の窓（herdr app）の中継が繋いでいる間の、中継へ生の入力を送る先である（#517）。
	// nil なら繋いでいない。イベントループが置き、入力を読む goroutine（forwardInput）が読む。
	popupRelay atomic.Pointer[popupRelay]
	// inputClosed は、端末の入力が閉じたことを表す。残ったキーを処理し終えたら、reapClients が外す。
	inputClosed bool
	// inputLost は、inputClosed と同じことを、イベントループが goneCh を受ける前に表す。入力を読む goroutine が立てる（replayInterrupted）。
	inputLost atomic.Bool
	// detached は、Editor から外したことを表す。
	detached bool
	// keyTimer と keyGen は、曖昧なキーの列を確定させるタイマーと、その世代である（armKeyTimer）。
	keyTimer *time.Timer
	keyGen   uint64
	// keyLate は、時間切れになったタイマーの世代である。keyGen と同じ間は、曖昧なキーの列をまだ確定させていない（flushLate）。
	keyLate uint64
	// keyAt は、最後に処理したキーを受け取った時刻（keyInput.at）である。次のキーが続けて打ったものかを決めるのに使う（settleBefore）。
	// 本体が作ったキーを処理した後は零値である。
	keyAt time.Time
	// keyOn は、曖昧なキーの列を受けた、フォーカスのある部品（ペインかポップアップ）で、nil ならタブである。keyState は、そのキーを受けた
	// バッファの State である。どちらもタイマーを掛けるときに覚え、列を確定する先を決めるのに使う（armKeyTimer、flushKeys）。
	// 列が無ければ、どちらも nil である。
	keyOn    *floatState
	keyState *command.State
	// holdStop と holdGen は、カーソルが止まった契機のタイマーを止める関数と、その世代である（cursorhold.go の armHold）。
	// 掛けていなければ holdStop は nil である。
	holdStop func() bool
	holdGen  uint64
	// focusAway は、端末多重化ソフトのフォーカスがこの client のペインから離れた（フォーカスを入れたペインの部品を開いた、
	// 別の client のペインへ移した）ことを表す（cursorhold.go の leaveFocus）。この client の端末で次のキーを受けたら下ろす（handleKeys）。
	// 立っている間は、カーソルが止まった契機を知らせない（holdReady）。
	focusAway bool
	// replay は、この client のマクロかドットリピートの再生が待っている拡張機能の問い合わせである。無ければ nil（replaywait.go）。
	replay *replayWait
	// completionJob は、この client の補完の候補をイベントループの外で集めている仕事である。無ければ nil（completion.go）。
	// ある間は、この client のキーを処理しない（keyAllowed）。
	completionJob *completionJob
	// resolveWait は、この client で確定したインサートモードの補完の候補の、解決の答えの待ちである。無ければ nil（insertcomplete.go。FR-425）。
	// ある間は、この client のキーを処理しない（keyAllowed）。
	resolveWait *resolveWait
	// windowWait は、この client が拡張機能に頼んだ窓（ヘルプの語の一覧）の待ちである。無ければ nil（windowwait.go。FR-461）。
	// ある間は、この client のキーを、問いへの答えのほかは処理しない（keyAllowed）。
	windowWait *windowWait
	// withdrawn は、この client で、問いか窓に向けて打ち続けたキーを捨てている間の状態である。拡張機能が表示中の問いを取り下げた後と、
	// 待っていた窓も代わりのものも出なかった後に置く。nil なら捨てていない（inputask.go の discardAfterWithdrawn。PR #411 のレビューの
	// 必須 1、#791）。ほかの client のキーと問いで変わらないように、client ごとに持つ。
	withdrawn *withdrawnQuestion
	// mouseDown は、この client の端末でマウスのボタンを最後に押した位置の部品の種類である。ドラッグの位置をその部品へ寄せる（mouse.go）。
	mouseDown ui.HitArea
	// mouse は、この client（とその部品の client）が最後に受けたマウスの出来事の位置である（mouse.go）。
	mouse mouseEvent
	// origin は、拡張機能の diff/start が分割したペインで起動したこの client を、どの編集の client のために開いたか（元の client。
	// 見比べの相手のタブを持つ client）である（adoptOrigin。FR-400）。origin が終わったら、この client も閉じる（closeDerived）。
	// 利用者の :diffsplit で起動した client と、ふつうに起動した client では nil である。
	origin *clientView
	// originLeft は、この client のペインを、origin のペインの左に開いたか（偽なら右）である。origin が nil なら意味を持たない。
	// 次の diff/start でペインを使い回すかを決めるのに使う（isDiffPane。FR-509）。
	originLeft bool
	// diffSplit は、この client を、拡張機能の diff/start が分割したペインで起動したことを表す（adoptOrigin）。
	// 元の client が終わって origin を nil にした後（closeDerived）も真のままである。差分を送る操作を断るかを決めるのに使う（diffPutBlocked。FR-510）。
	diffSplit bool
	// focusHold は、この client が最後のタブを別の client へ送って終わる途中（quit）に、まだ戻っていない、そのペインからの
	// フォーカスの移動の頼みの数である（tabsend.go の showSent。FR-408、FR-409）。0 でない間は reapClients が外さず、
	// この client のキーも処理しない（keyAllowed。外すときに捨てる）。イベントループだけが触る。
	focusHold int
	// suspendID は、この client にシェルの背面へ移るよう頼んでから、返事が届くまでの間の、頼みの ID である（suspend.go）。
	// 0 なら頼んでいない。0 でない間は、止まっているとみなす（FR-455）。イベントループだけが触る。
	suspendID uint64
}

// attached は、c が Editor に繋がっているかを返す。
func (c *clientView) attached() bool { return !c.detached }

// keyFire は、client c のタイマーの時間切れである。gen が c.keyGen と違えば、止めたタイマーのものなので捨てる。
type keyFire struct {
	c   *clientView
	gen uint64
}

// attachRequest は、Attach がイベントループへ渡す新しい client である。
type attachRequest struct {
	term Terminal
	info ClientInfo
	done chan error
}

// ErrStopped は、Run が終わった後に Attach を呼んだことを表す。
var ErrStopped = errors.New("editor: event loop stopped")

// ErrSplitCanceled は、diff/start で分割したペインの client が繋いだときに、その見比べの待ちを既に捨てていた
// （まだタブでない版を buffer/dispose で閉じた、期限を過ぎた、分割に失敗した）ことを表す（#446）。
// :tab.split（FR-410）で分割したペインの client が繋いだときに、切り出しの待ちを既に捨てていた（切り出すタブが閉じた、
// 別の client へ送られた、元の client が終わった、期限を過ぎた）ときも返す。
// Attach はこの誤りを返して client を繋がない。server は理由を付けずに client を終わらせ、ペインを閉じさせる。
var ErrSplitCanceled = errors.New("editor: the diff this split pane was for has been canceled")

// ErrHandedOver は、-remote（FR-342）の編集の client が開こうとしたファイルが、すべて別の編集の client のタブだったので、
// この client を繋がずに、最初のファイルをそのタブの client に見せたことを表す（handOver）。
// Attach はこの誤りを返して client を繋がない。server は理由を付けずに client を終わらせ、client は終了コード 0 で終わる。
var ErrHandedOver = errors.New("editor: the files are shown in the clients that have them as tabs")

// newClientView は、端末 term の client を作る。キーマップの展開の部品 remap が nil なら作る。
func (e *Editor) newClientView(term Terminal, remap *remapper) *clientView {
	if remap == nil {
		// 設定の誤りは最初の client を作るときに知らせたので、ここでは捨てる。
		remap, _ = newRemapper(e.cfg.Keymap, e.leader, e.keymap)
	}
	c := &clientView{recorder: &command.Recorder{}}
	c.v.term, c.v.renderer, c.v.remap = term, e.newRenderer(), remap
	return c
}

// SetClientInfo は、最初の編集の client（New に渡した端末）の情報を設定する。Run の前に、Run と同じ goroutine から呼ぶ。
// info.Files と info.Stdin は読まない（開くのは呼び出し側が OpenWith と OpenStdin で行う）。
func (e *Editor) SetClientInfo(info ClientInfo) {
	info.Stdin = nil
	e.clients[0].info = info
}

// Attach は、2 つ目からの編集の client を繋ぐ（FR-58、FR-62）。Run を動かしている間に、他の goroutine から呼ぶ。
// イベントループが、info.Files をその client のタブとして開き（無ければ名前の無い空のタブを作り）、term の入力を読み始め、
// 描き終えてから戻る。ファイルを開けなければ client を繋がずに、その誤りを返す。
// Run が終わっていれば ErrStopped を返す。term は、Run が戻るか、その client が終わるまで使う。
func (e *Editor) Attach(term Terminal, info ClientInfo) error {
	req := attachRequest{term: term, info: info, done: make(chan error, 1)}
	select {
	case e.attachCh <- req:
	case <-e.finished:
		return ErrStopped
	}
	select {
	case err := <-req.done:
		return err
	case <-e.finished:
		return ErrStopped
	}
}

// attach は、イベントループで、Attach の client を繋ぐ。
func (e *Editor) attach(req attachRequest) {
	info := req.info
	token := takeSplitToken(&info)
	e.diffDropStale(token)
	e.tabSplitDropStale(token)
	if e.diff.takeCanceled(token) || e.splitTab.takeCanceled(token) {
		// diff/start か :tab.split で分割したペインの client だが、繋ぐ前に待ちを捨てた（版を閉じた、切り出すタブが閉じた、期限を過ぎた）。
		// 空のタブで始めずに断り、ペインを閉じさせる（#446、FR-410）。
		req.done <- ErrSplitCanceled
		return
	}
	if info.Remote {
		if handled, err := e.handOver(info); handled {
			if err == nil {
				err = ErrHandedOver
			}
			req.done <- err
			return
		}
	}
	c := e.newClientView(req.term, nil)
	c.info = info
	c.info.Stdin = nil // 中身はバッファが持つ。client の情報には残さない
	e.clients = append(e.clients, c)
	prev := e.op
	e.useClient(c)
	if err := e.openClientFiles(req.info.Stdin, req.info.Files, req.info.ReadOnly, req.info.Line); err != nil {
		// 開けたタブも閉じて、client を繋がずに戻す。
		for _, bs := range slices.Clone(c.tabs) {
			e.closeBufferState(bs.bufferState)
		}
		e.removeClient(c)
		if prev != nil && prev.attached() {
			e.useClient(prev)
		}
		req.done <- err
		return
	}
	e.diffAdopt(token)
	adopted := e.tabSplitAdopt(c, token)
	e.startClient(c)
	if adopted {
		e.tabSplitStarted(c)
	}
	e.diffAttached(c, token)
	req.done <- nil
}

// openClientFiles は、client の起動の引数のファイルを、引数の順にタブとして開き、最初のファイルのタブへ移る（Server.OpenArgs と同じ順）。
// 他の client のタブになっているファイルは、開かずに飛ばす（FR-62 のタブとバッファの 1 対 1 を保つため。フォーカスは移さない）。
// stdin が nil でなければ、その中身の名前の無いバッファ（FR-158）を、files より前のタブとして開く。
// line が 0 でなければ、最初のタブのカーソルをその行に置く（FR-344。startLine）。
func (e *Editor) openClientFiles(stdin *string, files []string, readOnly bool, line int) error {
	var firstTab *bufferState
	if stdin != nil {
		// req: FR-158
		firstTab = e.newStdinBuffer(*stdin, readOnly)
		e.enter(firstTab)
	}
	for _, f := range files {
		abs := e.absPath(f)
		if o := e.findPath(abs); o != nil && o.inTab() && o.tabOwner() != e.view {
			e.message = infoMessage(fmt.Sprintf("%s は client %d のタブなので、このタブには開きません", e.bufferName(o), o.tabOwner().info.ID) + suspendedNote(o.tabOwner()))
			continue
		}
		bs, err := e.openFile(f, true)
		if err != nil {
			return fmt.Errorf("%s を開けない: %w", f, err)
		}
		if readOnly {
			bs.buf.SetReadOnly(true)
		}
		if firstTab == nil {
			firstTab = bs
		}
	}
	if firstTab != nil && e.cur.bufferOrNil() != firstTab {
		e.switchTo(firstTab.view)
	}
	if firstTab != nil {
		startLine(firstTab, line)
	}
	e.jumps, e.jumpIdx, e.alt = nil, 0, nil
	return nil
}

// startLine は、起動の引数の +{行番号}（FR-344）で、bs のカーソルを line 行目（1 から数える）の最初の空白でない文字に置く。
// 行数より大きければ最後の行に置く（Vim 9.1 の +N と同じ。2026-12-02 に Vim 9.1 で、3 行のファイルの +2 が 2 行目の最初の空白でない文字、
// +9 が 3 行目になることを確かめた）。line が 0 以下なら何もしない。
// 別の client が開いているタブを見せるとき（handOver）は、その行を隠している閉じた範囲を開く。
//
// req: FR-344
func startLine(bs *bufferState, line int) {
	if line <= 0 {
		return
	}
	l := min(line, bs.buf.LineCount()) - 1
	text := bs.buf.Line(l)
	b := strings.IndexFunc(text, func(r rune) bool { return r != ' ' && r != '\t' })
	if b < 0 {
		b = len(text)
	}
	bs.jumpTo(buffer.Position{Line: l, Byte: b})
}

// handOver は、-remote（FR-342）の編集の client info が開こうとしたファイルが、すべて別の編集の client のタブなら、
// info を繋がずに、最初のファイルをそのタブの client に見せて true を返す（Vim の --remote の :drop と同じく、開いているものへ移る）。
// どれかが誰のタブでもない（開いていないファイルを含む）か、ファイルを渡していない（標準入力を含む）なら、何もせずに false を返し、
// 呼び出し側は Remote でない client と同じく繋ぐ（Vim の --remote が、server が無いときに手元で編集するのと同じ。
// ポップアップの中の git commit のメッセージのように、下の client が開いていないファイルは、ポップアップの中で編集し、終わるまで呼び出し側を待たせる）。
//
// ファイルは、パスの文字列か、symlink をたどった先の絶対パスの文字列で比べる（findResolved。symlink のディレクトリから起動した client と、
// symlink をたどったパスを渡す lazygit の組でも移る）。
//
// 見せ方は、待つだけの client（FR-83）が開いたファイルと同じく、その client が入力の途中でも、カーソルのあるタブをそのファイルにし
// （+{行番号} があればその行へ）、元のタブと開いたファイルの入力の途中の状態を本体の既定の <Esc> で捨てる（escapeInput）。
// ただし、問いを出している（server に 1 つの確認の問いと、その client の選択肢の問い）か、その client がキーの処理を止めて待っている
// （handOverBlocked）なら、移れないので、その理由の誤りを返す（true と誤り）。このときはポップアップを閉じず、
// 呼び出し側は理由を付けて -remote の client を終わらせる（ポップアップの中に理由が出る）。
//
// 移ったら、info のペインの上の :terminal.popup のポップアップを閉じ（Config.CloseRunPopup。開いていなければ何もしない）、
// 見せた client を操作できるようにする。見せた client が info と別のペインなら、閉じた後にそのペインへフォーカスを移す（FR-63）。
// tmux のポップアップは tmux の client の画面全体を覆うので、別のペインへ移るときも閉じる。ポップアップの中のコマンド（lazygit など）も終わる。
//
// -remote-tab（info.RemoteTab。FR-355）で、ポップアップの下の client（belowClient）がいれば、誰のタブでもないファイルも、
// その場で開かずに、渡した順に下の client のタブに開いてから（-R なら編集を禁止して）、最初のファイルを同じく見せる。
// 開く前に、下の client と、最初のファイルを見せる client のどちらかが移れない（handOverBlocked）か、
// 開けないファイル（ディレクトリ、読めないファイル）があれば、どの client も変えずに、ポップアップも閉じずに理由の誤りを返す（true と誤り）。
// 下の client がいない（ポップアップの外で呼んだ、下の client が先に終わった）ときは、-remote と同じに振る舞う。
//
// req: FR-342, FR-355
func (e *Editor) handOver(info ClientInfo) (bool, error) {
	if len(info.Files) == 0 || info.Stdin != nil {
		return false, nil
	}
	below := e.belowClient(info)
	// first は最初のファイルのバッファ（誰のタブでもなければ下の client に開いた後に決める）、open は下の client に開くファイルである。
	var first *bufferState
	var open []remoteTabFile
	for i, f := range info.Files {
		if !filepath.IsAbs(f) {
			f = filepath.Join(info.WorkDir, f) // client は絶対パスで送る。念のため client の作業ディレクトリで解く
		}
		f = filepath.Clean(f)
		bs := e.findResolved(f)
		if bs == nil || !bs.inTab() {
			if below == nil {
				return false, nil
			}
			open = append(open, remoteTabFile{path: f, bs: bs})
		}
		if i == 0 {
			first = bs
		}
	}
	o := below
	if first != nil && first.inTab() {
		o = first.tabOwner()
	}
	var name string
	if first != nil {
		name = e.bufferName(first)
	} else {
		name = e.bufferName(&bufferState{path: open[0].path})
	}
	flag := "-remote"
	if below != nil {
		flag = "-remote-tab"
	}
	// その client のキーとして <Esc> を打つので、操作中の client にする（e.op。キーの時間切れのタイマーなどが op を使う）。
	prev := e.op
	restore := func() {
		if prev != nil && prev.attached() {
			e.useClient(prev)
		}
	}
	e.useClient(o)
	if blocked := e.handOverBlocked(); blocked != "" {
		restore()
		if first == nil || !first.inTab() {
			return true, fmt.Errorf("%s を client %d のタブに開こうとしましたが、その client が%sなので開けません", name, o.info.ID, blocked)
		}
		return true, fmt.Errorf("%s は client %d のタブですが、その client が%sなので移れません", name, o.info.ID, blocked)
	}
	if len(open) > 0 {
		if err := e.openBelow(below, open, info.ReadOnly); err != nil {
			restore()
			return true, err
		}
		if first == nil {
			first = open[0].bs
		}
		e.useClient(o)
	}
	e.escapeInput()
	if e.cur.bufferOrNil() != first {
		e.enter(first)
		e.escapeInput()
	}
	startLine(first, info.Line)
	e.message = infoMessage(fmt.Sprintf("%s で %s を開きました", flag, name))
	e.stopKeyTimer()
	// -remote の client はふつうポップアップの中にいる（InPopup）が、閉じるポップアップはその下のペインで決めるので、Pane を直に読む（#325 の 2026-12-02 の裁定）。
	from, to := info.Pane, o.info.Pane
	if from != "" && from == o.info.layoutPane() {
		o.popupRemoted = e.popupHoldSeq
	}
	closeFn, focus, log := e.cfg.CloseRunPopup, e.cfg.FocusPane, e.log
	if from == to || to == "" {
		focus = nil
	}
	if from == "" {
		closeFn, focus = nil, nil
	}
	if closeFn != nil || focus != nil {
		go func() {
			defer e.recoverPanic()
			if closeFn != nil {
				if err := closeFn(from); err != nil {
					log.Warn("ポップアップを閉じられない", "pane", from, "err", err)
				}
			}
			if focus != nil {
				if err := focus(from, to); err != nil {
					log.Warn("ペインへフォーカスを移せない", "from", from, "pane", to, "err", err)
				}
			}
		}()
	}
	return true, nil
}

// remoteTabFile は、-remote-tab（FR-355）で下の client のタブに開くファイルである。
type remoteTabFile struct {
	// path は、渡されたファイルの絶対パスである。
	path string
	// bs は、そのファイルの、誰のタブでもないバッファ（未保存の変更を残したもの）である。無ければ nil で、openBelow が開いたものを入れる。
	bs *bufferState
}

// belowClient は、-remote-tab（FR-355）の編集の client info が :terminal.popup のポップアップの中（InPopup）にいるときに、
// そのポップアップの下のペインの編集の client（Pane が同じで、ポップアップの中でない client）を返す。
// -remote-tab でない、ポップアップの外にいる（下の client が分からない）、下の client が終わっているときは nil を返す。
// 同じペインに編集の client が 2 つ以上いれば、先に繋いだものを返す。
//
// req: FR-355
func (e *Editor) belowClient(info ClientInfo) *clientView {
	if !info.RemoteTab || !info.InPopup || info.Pane == "" {
		return nil
	}
	for _, c := range e.clients {
		if c.attached() && !c.inputClosed && !c.info.InPopup && c.info.Pane == info.Pane {
			return c
		}
	}
	return nil
}

// openBelow は、-remote-tab（FR-355）で、files を下の client below のタブとして、渡した順に開く（readOnly なら編集を禁止する）。
// 開いた後は、below の読み込みと、カーソルのあるタブ（最後に開いたファイル）をそのままにして戻る。files の bs に開いたバッファを入れる。
// below が移れない（handOverBlocked）か、開けないファイル（ディレクトリ、読めないファイル）があれば、何も開かずに理由の誤りを返す。
// 開く前に、below の入力の途中の状態を本体の既定の <Esc> で捨てる（escapeInput。-remote で移るときと同じ）。
//
// req: FR-355
func (e *Editor) openBelow(below *clientView, files []remoteTabFile, readOnly bool) error {
	e.useClient(below)
	if blocked := e.handOverBlocked(); blocked != "" {
		name := e.bufferName(&bufferState{path: files[0].path})
		return fmt.Errorf("%s を client %d のタブに開こうとしましたが、その client が%sなので開けません", name, below.info.ID, blocked)
	}
	for _, f := range files {
		if f.bs != nil {
			continue
		}
		if err := checkReadable(f.path); err != nil {
			return fmt.Errorf("%s を開けません: %w", e.bufferName(&bufferState{path: f.path}), err)
		}
	}
	e.escapeInput()
	for i := range files {
		f := &files[i]
		if f.bs != nil {
			e.enter(f.bs)
			continue
		}
		bs, err := e.openFile(f.path, true)
		if err != nil {
			// 確かめた後に読めなくなった。開けたタブは残す（:e で開いたのと同じ）。openFile の誤りはパスを含む。
			return err
		}
		if readOnly {
			bs.buf.SetReadOnly(true)
		}
		f.bs = bs
	}
	return nil
}

// checkReadable は、-remote-tab（FR-355）が下の client のタブに開く前に、path を開けるかを確かめる。
// 無いファイルは新しいファイルのタブにするので nil を返す。ディレクトリと、読めない（os.Open が失敗する）ファイルは誤りを返す。
// 存在だけを確かめると、読む権限の無いファイルを含むときに、前のファイルを開いた後で断る（PR #516 のレビューの必須）。
//
// req: FR-355
func checkReadable(path string) error {
	fd, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	fi, err := fd.Stat()
	_ = fd.Close() // 読むだけに開いたので、閉じる誤りは扱わない
	if err != nil {
		return err
	}
	if fi.IsDir() {
		return errors.New("ディレクトリです")
	}
	return nil
}

// handOverBlocked は、読み込んでいる client のカーソルのあるタブを、-remote（FR-342）のために替えられない理由を返す。替えられれば空を返す。
// 問いに答えている途中と、キーの処理を止めて待っている途中（外部のコマンドの実行中。:! なら端末を渡している。
// マクロの再生が拡張機能の結果を待っている。補完の候補を集めている。suspension）は替えない。
// 待っている途中の再生は、待ちが終わった後に今までどおり続く。
func (e *Editor) handOverBlocked() string {
	switch {
	case e.asking():
		return "問いに答えている途中"
	case e.activeChoice() != nil:
		return "選択肢の問いに答えている途中"
	case e.shell != nil && e.shell.client == e.view && e.shell.terminal && !e.shell.reclaimed:
		return "端末を外部のコマンドに渡している途中"
	case e.suspension() != nil:
		return "外部のコマンドかマクロの再生の待ちの途中"
	}
	return ""
}

// escapeInputMax は、escapeInput が打つ <Esc> の上限である。コマンドラインのモードから入ったインサートモード（<C-o>）、
// ビジュアルモードの中のキーの列などの入れ子を抜けるのに十分な数にした。
const escapeInputMax = 4

// escapeInput は、読み込んでいる client のカーソルのあるタブの入力の途中の状態を、本体の既定の <Esc> で捨てる
// （FR-342、FR-83。外から開かれたファイルへ移るとき）。
// 利用者の keymap は通さない（insert の <Esc> に <Esc>:w<CR> を割り当てていても、利用者が押していない :w を動かさない。PR #505 の 2 回目の再レビュー）。
// keymap の並びの途中のキー（jk の j）は、展開も時間切れの確定もせずに捨てる。
// フォーカスのあるポップアップ（ファインダーなど）とレジスターの一覧の窓を閉じ、hit-enter のメッセージを消す。
// その後、ノーマルモードでキーの列の途中でなくなる（打ちかけのオペレーター、回数、レジスターの指定、コマンドラインと検索の入力、
// インサートモードの補完が無くなる）まで、<Esc> を command.State へ直に渡す（feedKey）。インサートモードからは <Esc> と同じくカーソルを 1 文字左へ戻す。
// マクロの記録中なら <Esc> も記録に入る。マクロの再生は記録したキーを keymap を通さずに State へ渡す（remap.go）ので、
// 再生でも利用者の keymap は動かず、記録は実際の編集（既定の <Esc>）と同じになる。
func (e *Editor) escapeInput() {
	if e.handOverBlocked() != "" {
		// 問いへの答えと、止めているキーの処理に <Esc> を入れない。
		return
	}
	e.remap.reset()
	if e.float != nil && e.float.focused {
		e.closeFloat(true)
	}
	e.dismissFloat(editcmd.Esc)
	e.regList = nil
	e.message = noMessage
	for range escapeInputMax {
		st := e.cur.state
		if st.Mode() == command.ModeNormal && !st.Pending() {
			return
		}
		e.feedKey(editcmd.Esc)
	}
}

// startClient は、client c の最初のタブ（無ければ名前の無い空のタブ）を用意し、端末の大きさを読み、入力を読み始める。
func (e *Editor) startClient(c *clientView) {
	prev := e.view
	e.switchView(c)
	if e.cur == nil {
		e.enter(e.newUnnamedBuffer(""))
	}
	w, h := e.term.Size()
	e.setSize(w, h)
	term := e.term
	e.switchView(prev)
	go e.forwardInput(c, term, nil)
}

// forwardInput は、client c の端末 term の入力を読み、キーを列に積む。<C-c> を見たら中断の印を立てる。
// 入力が閉じたら、c を goneCh でイベントループへ送る。
// comp が nil でなければ、term は c を元の client にした部品の client の端末である（component.go）。
// キーは c が受けたものとして積み（基本設計 1.2）、大きさの変化は comp の画面の大きさにし、入力が閉じたら componentGone を呼ばせる。
func (e *Editor) forwardInput(c *clientView, term Terminal, comp *component) {
	defer func() {
		if comp != nil {
			select {
			case e.inspect <- func() { e.componentGone(c, comp) }:
			case <-e.stop:
			}
			return
		}
		c.inputLost.Store(true)
		select {
		case e.goneCh <- c:
		case <-e.stop:
		}
	}()
	defer e.recoverPanic()
	for ev := range term.Input() {
		if ev.Focus {
			// フォーカスの通知はキーの列に積まない（focus.go。FR-415）。生の入力の間（中継へ回している間）に届いたものも同じに扱う。
			e.noteFocus(c, comp, ev.Focused)
			continue
		}
		if comp != nil && ev.Resize {
			comp.size.Store([2]int{ev.Width, ev.Height})
			signal(e.resizeCh)
			continue
		}
		if comp != nil && ev.Terminal != nil {
			continue // 部品の client には端末の受け渡しを頼まない
		}
		if ev.Terminal != nil {
			select {
			case e.termJobs.resultCh <- termResult{c: c, r: *ev.Terminal}:
			case <-e.stop:
				return
			}
			continue
		}
		if ev.Raw != "" {
			// 生の入力は、:terminal.popup の中継（herdr app。#517）へ、イベントループを通さずにそのまま届ける。
			// 中継が繋いでいなければ（窓のコマンドが終わった直後に届いた分）捨てる。
			if comp == nil {
				if r := c.popupRelay.Load(); r != nil {
					r.send([]byte(ev.Raw))
				}
			}
			continue
		}
		if ev.Resize {
			c.size.Store([2]int{ev.Width, ev.Height})
			signal(e.resizeCh)
			continue
		}
		if ev.Paste != "" {
			e.keys.push(keyInput{c: c, paste: ev.Paste, comp: comp})
			e.forwarded.Add(1)
			continue
		}
		k := ev.Key.Normalize()
		if k == interruptKey {
			// 印と <C-c> のキーは、列の錠の中で一緒に置く。印を先に見た afterKey の dropThrough が、
			// まだ積んでいない <C-c> を捨て損ね、後でそれを <Esc> として処理して「中断しました」を消すのを防ぐ（#202）。
			e.keys.pushInterrupt(keyInput{c: c, key: k, comp: comp, at: e.cfg.Now()})
			signal(e.intrCh)
			e.forwarded.Add(1)
			continue
		}
		e.keys.push(keyInput{c: c, key: k, comp: comp, mouseRow: ev.MouseRow, mouseCol: ev.MouseCol, at: e.cfg.Now()})
		e.forwarded.Add(1)
	}
}

func (e *Editor) setSize(w, h int) {
	e.renderer.Width, e.renderer.Height = max(w, 0), max(h, 0)
}

// applySize は、各 client の端末と、各 client の部品の client の端末から届いた最新の大きさを反映する。
func (e *Editor) applySize() {
	e.eachView(func(c *clientView) {
		if v, ok := c.size.Load().([2]int); ok {
			e.setSize(v[0], v[1])
		}
		e.applyComponentSizes()
	})
}

// switchView は、client c を読み込む（Editor の欄が c の画面の状態を指すようにする）。c が nil か、既に読み込んでいれば何もしない。
// 操作中の client は変えない（キーを処理するときは useClient を使う）。
func (e *Editor) switchView(c *clientView) {
	if c == nil || c == e.view {
		return
	}
	e.viewFields, e.view = &c.v, c
}

// useClient は、client c のキーを処理する前に、c を読み込んで操作中の client にする。
func (e *Editor) useClient(c *clientView) {
	e.switchView(c)
	e.op, e.focused = c, c
}

// eachView は、繋いでいるすべての client を順に読み込んで f を呼び、最後に元の client へ戻す。
func (e *Editor) eachView(f func(c *clientView)) {
	prev := e.view
	for _, c := range slices.Clone(e.clients) {
		if c.detached {
			continue
		}
		e.switchView(c)
		f(c)
	}
	if prev != nil && prev.attached() {
		e.switchView(prev)
	} else if e.op != nil && e.op.attached() {
		e.switchView(e.op)
	}
}

// viewOf は、client c の画面の状態を指すポインターを返す。c を読み込んでいるかによらず、同じものを指す。
func (e *Editor) viewOf(c *clientView) *viewFields { return &c.v }

// reapClients は、終わる client を外す。:q などで最後のタブを閉じた client と、端末の入力が閉じて残りのキーを処理し終えた client である。
func (e *Editor) reapClients() {
	defer e.reapWaiters()
	for _, c := range slices.Clone(e.clients) {
		switch {
		case c.detached:
			// この繰り返しで先に外した client を元の client にしていたので、一緒に閉じた（closeDerived）。
		case e.viewOf(c).quit && c.focusHold > 0:
			// タブを送った先のペインへフォーカスを移し終えるまで、ペインを閉じない（tabsend.go の showSent）。
		case e.viewOf(c).quit && len(c.tabs) > 0:
			// 最後のタブを送ってフォーカスの移動を待つ間に、拡張機能の editor/open などがこの client にタブを開いた（tabsend.go の showSent）。
			// 外した client を持ち主にするバッファを残さないよう、端末の入力が閉じた client と同じ後始末をする
			// （未保存の変更が無ければ閉じ、あればどのタブでもないバッファとして残して知らせる。PR #644 の再レビュー）。
			e.endErr = nil
			e.loseClient(c)
		case e.viewOf(c).quit:
			e.endErr = nil
			e.detachClient(c, "")
		case c.inputClosed && (!e.keys.has(c) || (e.shell != nil && e.shell.client == c)):
			e.endErr = ErrTerminalLost
			e.loseClient(c)
		}
	}
}

// ClientExiter は、Run の途中で終わる client の端末が実装してよい口である。
// client が :q で最後のタブを閉じたときに、Editor は Exit を呼ぶ（server は、終わりの知らせを送って接続を閉じる）。
// 最後の client が終わったときは呼ばず、Run が戻る（呼び出し側が端末を戻す）。
type ClientExiter interface {
	Exit(reason string)
}

// detachClient は、client c を外す。最後の client でなければ、c の端末に終わりを知らせる（ClientExiter）。
// 既に外した client（元の client と一緒に閉じた。closeDerived）なら何もしない（client を順に外す呼び出し側が、二度外さないため）。
func (e *Editor) detachClient(c *clientView, reason string) {
	if c.detached {
		return
	}
	term := e.viewOf(c).term
	e.removeClient(c)
	if len(e.clients) > 0 {
		if x, ok := term.(ClientExiter); ok {
			x.Exit(reason)
		}
	}
}

// loseClient は、端末の入力が閉じた client c を外す。c のタブのうち、未保存の変更の無いバッファは閉じ、
// 未保存の変更のあるバッファは、どのタブにもならないバッファとして残して、他の client に知らせる（仮。パッケージの doc）。
// 残したバッファの表示は、removeClient が、c の問いと待ちを終えた後に終える。タブに戻したときに戻るのは、カーソルだけである。
func (e *Editor) loseClient(c *clientView) {
	if c.detached {
		return // 元の client と一緒に閉じた（closeDerived）
	}
	if f := e.viewOf(c).float; f != nil && f.shrunk {
		// :popup で縮めたタブは、先にタブの並びへ戻し、ほかのタブと同じに扱う。
		e.withView(c, func(e session) { e.closeFloat(true) })
	}
	var kept []string
	for _, bs := range slices.Clone(c.tabs) {
		if bs.buf.Modified() {
			kept = append(kept, e.bufferName(bs.bufferState))
			continue
		}
		e.closeBufferState(bs.bufferState)
	}
	e.removeClient(c)
	if len(kept) > 0 {
		e.notifyAll(fmt.Sprintf("client %d が終わりました。未保存のバッファを残しました（:ls で確かめ、:b で開けます）: %s", c.info.ID, strings.Join(kept, "、")))
	}
	if x, ok := e.lostTerm(c).(ClientExiter); ok && len(e.clients) > 0 {
		// server が接続の後始末（送り待ちの置き場と一覧から外すこと）をできるように知らせる。相手はもう読んでいない。
		x.Exit("")
	}
}

// unsavedOrphans は、どのタブでもない、未保存の変更のあるバッファ（接続が切れた client から残したもの。loseClient）の名前を返す。
func (e *Editor) unsavedOrphans() []string {
	var names []string
	for _, bs := range e.bufs {
		if bs.view == nil && bs.buf.Modified() {
			names = append(names, e.bufferName(bs))
		}
	}
	return names
}

// lostTerm は、外した client c の端末を返す。
func (e *Editor) lostTerm(c *clientView) Terminal { return c.v.term }

// notifyAll は、繋いでいるすべての client のメッセージの行に、警告 text を出す。
// 同じ処理の中で既に警告を出していれば、その後に続ける（client が終わったときの、問いの取り下げと残したバッファの知らせ）。
func (e *Editor) notifyAll(text string) {
	for _, c := range e.clients {
		v := e.viewOf(c)
		if v.message.Level == ui.MessageWarning && v.message.Text != "" && !strings.Contains(v.message.Text, text) {
			v.message = ui.Message{Text: v.message.Text + "。" + text, Level: ui.MessageWarning}
			continue
		}
		v.message = ui.Message{Text: text, Level: ui.MessageWarning}
	}
}

// cancelQuestions は、出している問いをすべて取り下げる。確認の問いは n、本体の問いは <Esc>（書き出さない、読み直さない）、
// 拡張機能の選択肢の問いは取り消し（Cancelled）で答えたものとする。
func (e *Editor) cancelQuestions() {
	if cf, bs := e.confirming.ex, e.confirming.at.bs; cf != nil {
		e.confirming.ex, e.confirming.at = nil, linePlace{}
		if bs != nil && slices.Contains(e.bufs, bs.bufferState) {
			_ = e.handleResult(bs, bs.state.Confirm(cf, false)) // 失敗は handleResult が知らせる
		}
	}
	if p := e.confirming.prompt; p != nil {
		e.confirming.prompt = nil
		p.answer(editcmd.Esc)
	}
	for _, ch := range e.extAsk.choices {
		if !closed(ch) {
			ch.cancel() // 拡張機能が先に取り下げていれば届かない
		}
	}
	e.extAsk.choices = nil
	e.endChoices()
}

// removeClient は、client c を一覧から外し、他の client を読み込む。c のタイマーを止める。
func (e *Editor) removeClient(c *clientView) {
	if v := e.viewOf(c); v.float != nil || len(v.panes) > 0 {
		// ポップアップを出す画面が無くなるので閉じ、拡張機能のポップアップなら持ち主へ知らせる。
		// この client を元の client にしたペインの部品も閉じる（部品の client を終わらせる。FR-61）。
		e.withView(c, func(e session) {
			e.closeFloat(true)
			for _, p := range slices.Clone(e.panes) {
				e.closePane(p, true)
			}
		})
	}
	if c.keyTimer != nil {
		c.keyTimer.Stop()
	}
	c.keyGen++
	e.stopHold(c)
	// 窓の帯を消す。閉じた窓の知らせは、次の描画の後に送る（window.go の flushWindows）。
	delete(e.bands, windowIDOf(c))
	// 問いを出した client が終わったら、問いを他の client へ移さずに取り下げる（PR #223 のレビューの必須 2）。
	// 他の client の利用者は、問いがどのファイルのものかを知らないので、その答えで見ていないファイルを書き出さないためである。
	asked := e.asker == c || (e.asker == nil && e.op == c)
	c.detached = true
	if w := c.windowWait; w != nil {
		e.cancelWindowWait(w) // 遅れて届いた窓を、残った client に出さない（windowwait.go）
	}
	e.clients = slices.DeleteFunc(e.clients, func(o *clientView) bool { return o == c })
	cancelled := asked && (e.asking() || e.activeChoice() != nil)
	if cancelled {
		e.cancelQuestions()
		// 問いの間に待たせていた他の client のキーの処理を再開する（PR #223 の再レビューの必須）。
		// 問いに答えて終わるときは、答えのキーを取り出した popFor が、列に残りがあれば知らせ直す。
		// 取り下げはキーを取り出さずに起きるので、ここで知らせ直さないと、その client が次のキーを打つまで止まる。
		if !e.keys.empty() {
			signal(e.keys.ready)
		}
	}
	defer func() {
		if cancelled {
			e.notifyAll(fmt.Sprintf("client %d が終わったので、その client の問いを取り下げました", c.info.ID))
		}
	}()
	if e.asker == c {
		e.asker = nil
	}
	for owner, o := range e.extClient {
		if o == c {
			delete(e.extClient, owner)
		}
	}
	e.abortLostReplay(c)
	if e.shell != nil && e.shell.client == c {
		// 外部のコマンドを打った client が終わった。出力を入れる先の画面が無いので止める（結果は shellFinished が捨てる）。
		// 端末を渡した実行（:! と権限を上げた保存）は、その client の端末で動くので、結果はもう届かない。忘れる。
		if e.shell.terminal {
			e.dropTerminalJob()
		} else {
			e.shell.cancel()
		}
	}
	if c.replay != nil {
		// 再生の続きを入れる先の画面が無いので、問い合わせを取り消す（結果は replayAnswered が捨てる）。
		e.cancelReplay(c, c.replay)
	}
	e.keys.drop(c)
	// 残っているタブは、未保存の変更のあるもの（loseClient）である。バッファを残して、表示を終える。
	// c の問い、再生、外部のコマンドの待ちを上で終えた後なので、表示の State は処理の途中でない。
	// 下の closeDerived が、残したバッファを、どのタブでもない未保存のバッファとして数える（unsavedOrphans）。
	for _, v := range c.tabs {
		e.leaveView(v)
	}
	c.tabs = nil
	if len(e.clients) == 0 {
		return
	}
	if e.op == c {
		e.op = nil
	}
	if e.focused == c {
		e.focused = nil
	}
	if e.view == c {
		next := e.op
		if next == nil {
			next = e.clients[len(e.clients)-1]
		}
		e.switchView(next)
	}
	if e.op == nil {
		e.useClient(e.view)
	}
	// c のために拡張機能が diff/start で分割したペインの client も閉じる（FR-400）。
	// c のために pane/open で開いたペインの部品は、上で c の panes として閉じた。
	e.closeDerived(c)
}

// closeDerived は、外した client c を元の client にした（clientView.origin）、拡張機能の diff/start が分割したペインの client を閉じる（FR-400）。
// 未保存の変更のあるタブがあれば、閉じずに残し（元の client の印を外す）、その client のメッセージの行に知らせる。
// 無ければ、その client のタブ（利用者がその client で開いたほかのタブを含む）をすべて閉じ、理由を付けずに終わりを知らせて
// （detachClient。client が終わるとペインも閉じる）外す。外すと removeClient がこの関数を呼び直すので、その client のために
// 開いたペインの部品と分割したペインの client も続けて閉じる。
// 既に終わる途中の client（:q で最後のタブを閉じた、端末の入力が閉じた）は、reapClients が外すので、印だけを外す。
//
// req: FR-400
func (e *Editor) closeDerived(c *clientView) {
	for _, d := range slices.Clone(e.clients) {
		if d.origin != c || d.detached {
			continue
		}
		d.origin = nil
		v := e.viewOf(d)
		if v.quit || d.inputClosed {
			continue
		}
		var kept []string
		for _, bs := range d.tabs {
			if bs.buf.Modified() {
				kept = append(kept, e.bufferName(bs.bufferState))
			}
		}
		if len(kept) > 0 {
			v.message = ui.Message{
				Text:  fmt.Sprintf("このペインを開いた client %d が終わりましたが、未保存の変更があるので閉じません: %s", c.info.ID, strings.Join(kept, "、")),
				Level: ui.MessageWarning,
			}
			continue
		}
		if orphans := e.unsavedOrphans(); len(orphans) > 0 && len(e.clients) == 1 {
			// d が最後の client で、接続が切れた client の未保存のバッファを残している（loseClient）。閉じると server が終わり、
			// その変更を失うので、d を残して :b で開けるようにする（PR #382 の再レビューの必須と同じ扱い）。
			// c 自身の接続が切れたのなら、続けて loseClient が残したバッファを全 client に知らせるので、ここでは知らせない
			// （同じ中身を 2 度出さない。PR #606 のレビューの推奨 2）。
			if c.inputClosed {
				continue
			}
			v.message = ui.Message{
				Text:  fmt.Sprintf("このペインを開いた client %d が終わりましたが、未保存のバッファが残っているので閉じません（:ls で確かめ、:b で開けます）: %s", c.info.ID, strings.Join(orphans, "、")),
				Level: ui.MessageWarning,
			}
			continue
		}
		for _, bs := range slices.Clone(d.tabs) {
			e.closeBufferState(bs.bufferState)
		}
		e.log.Info("元の client が終わったので、見比べのペインの client を閉じる", "client", d.info.ID, "origin", c.info.ID)
		e.detachClient(d, "")
	}
}

// ownerName は、bs をタブに持つ client を、メッセージに出す形で返す。
func ownerName(bs *bufferState) string {
	return fmt.Sprintf("client %d", bs.tabOwner().info.ID)
}

// workDirOf は、client c の作業ディレクトリを返す。知らせていないか、c が nil なら Config.WorkDir である。
func (e *Editor) workDirOf(c *clientView) string {
	if c != nil && c.info.WorkDir != "" {
		return c.info.WorkDir
	}
	return e.cfg.WorkDir
}

// workDir は、読み込んでいる client（キーを処理する間は操作中の client）の作業ディレクトリを返す（workDirOf）。
func (e *Editor) workDir() string { return e.workDirOf(e.view) }

// workDir は、対象の client の作業ディレクトリを返す（workDirOf）。
func (e session) workDir() string { return e.workDirOf(e.view) }

// childEnvOf は、client c の外部のコマンドに足す環境変数を返す（ClientInfo.Env の後に Config.ChildEnv）。c が nil なら Config.ChildEnv だけである。
func (e *Editor) childEnvOf(c *clientView) []string {
	var env []string
	if c != nil {
		env = append(env, c.info.Env...)
	}
	return append(env, e.cfg.ChildEnv...)
}

// childEnv は、読み込んでいる client の外部のコマンドに足す環境変数を返す（childEnvOf）。
func (e *Editor) childEnv() []string { return e.childEnvOf(e.view) }

// childEnv は、対象の client の外部のコマンドに足す環境変数を返す（childEnvOf）。
func (e session) childEnv() []string { return e.childEnvOf(e.view) }

// syncAsker は、問い（確認の問いと選択肢の問い）を出している client を決め直す。
// 問いがあり、まだ決めていなければ操作中の client にし、問いが無ければ nil にする。
func (e *Editor) syncAsker() {
	if !e.asking() && e.activeChoice() == nil {
		e.asker = nil
		return
	}
	if e.asker == nil || e.asker.detached {
		e.asker = e.op
	}
}

// showsQuestion は、読み込んでいる client の画面に、問いを出すかを返す。
func (e *Editor) showsQuestion() bool {
	q := e.asker
	if q == nil {
		q = e.op
	}
	return e.view == q
}

// keyAllowed は、client c のキーを今処理してよいかを返す。
// 問いの間は問いを出した client のキーだけを、外部のコマンドの実行中はそれを打った client 以外のキーを処理する（パッケージの doc）。
// ただし、外部のコマンドの子孫が起動した待つだけの client のタブをその client に開いている間（reclaimed。FR-117）は、その client のキーも処理する。
// 再生中の拡張機能の結果を待っている client のキーも、続け終えるまで処理しない（replayWait）。
// 補完の候補を集めている client のキーも、集め終えて補うまで処理しない（completionJob。FR-199）。
// インサートモードの補完で確定した候補の解決の答えを待っている client のキーも、候補を入れるまで処理しない（resolveWait。FR-425）。
// 拡張機能の窓を待っている client のキーも、窓が出るまで処理しない（windowWait。FR-461）。ただし、その client に拡張機能の問いを
// 出している間は、答えられるように処理する（asksClient）。
func (e *Editor) keyAllowed(c *clientView) bool {
	if c.detached {
		return true // 外した client のキーは、取り出して捨てる
	}
	if c.focusHold > 0 {
		// 最後のタブを送って終わる途中で、フォーカスの移動を待っている。キーは外すときに捨てる（tabsend.go の showSent）。
		return false
	}
	if q := e.asker; q != nil && q != c {
		return false
	}
	if g := e.extAsk.gap; g != nil && g.c == c {
		// 拡張機能の問いに答えた直後に列に残っていたキーは、次の問いが届くまで取っておく（inputask.go の startAskGap。#420）。
		return false
	}
	return (e.shell == nil || e.shell.client != c || e.shell.reclaimed) && c.replay == nil && c.completionJob == nil && c.resolveWait == nil &&
		(c.windowWait == nil || e.asksClient(c))
}
