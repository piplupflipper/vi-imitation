package editor

import (
	"sync/atomic"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// この節は、ポップアップの部品の種類、中身、状態の型である。

// floatKind は、ポップアップの部品の種類である。
type floatKind int

const (
	floatText floatKind = iota
	floatList
	floatTree
	floatInput
	// floatFinder は、入力の行と一覧の組（ext.ViewFinder。FR-106）である。bs は入力の行、list は一覧のバッファである。
	floatFinder
	// floatConsole は、書き足すテキストと入力の行の組（ext.ViewConsole。FR-274）である。bs は入力の行、out は出力のバッファである
	// （console.go）。
	floatConsole
)

// floatRow は、一覧と木のポップアップの 1 行の項目である。
type floatRow struct {
	id string
	// parent は、木で子を持つ項目（開閉できる項目）であることを表す。
	parent bool
	// preview は、その項目のプレビューに出すもの（ext.ViewItem.Preview。FR-149）である。無ければ nil である。
	preview *ext.ViewPreview
}

// floatContent は、ポップアップに出す部品 1 つの中身（バッファ、カーソルのある項目、木の開閉、入力の行、プレビュー、書き足しの状態）である。
// 切り替えの部品（floatSwitcher。switcher.go）は子ごとに 1 つ持ち、選んでいる子の中身を floatState.floatContent に置く。
// ほかの部品では、floatState が 1 つだけ持つ。
type floatContent struct {
	kind floatKind
	// child は、切り替えの部品の子の ID（ext.ViewChild.ID）である。ほかの部品では空である。
	// 部品の中の知らせ（view/select、view/key、view/expand、input/change）の Child に入れる（FR-271）。
	child string
	// bs は、ポップアップに出すバッファである（書き足すテキストと入力の行の組では入力の行、ファインダーでは入力の行）。
	bs *bufferState
	// 次の埋め込みは、使う種類で分けた状態のまとまりである。どの種類が使うかは、それぞれの型の doc にある（コンパイラーは検査しない）。
	itemState
	treeState
	lineState
	finderState
	textState
	tailState
	// con は、書き足すテキストと入力の行の組（floatConsole）の、入力の行（bs）のほかの状態である（console.go）。ほかの部品では nil である。
	con *consoleState
}

// itemState は、項目を並べる部品（一覧、木、ファインダー）の、項目とプレビューの状態である。
type itemState struct {
	// rows は、項目を並べたバッファ（itemBuf）の行ごとの項目である。
	rows []floatRow
	// hasPreview は、部品がプレビューの欄を持つこと（ext.ViewComponent.HasPreview。FR-149）を表す。
	// 開いたときと view/update のたびに決め直す。preview は、カーソルの項目のプレビューの状態である（preview.go）。
	hasPreview bool
	preview    previewState
	// iconColumn は、一覧と木の行にアイコンの列を置くこと（FR-152）を表す。開いてから一度でもファイルを指す項目が来たら true にし、
	// その後は戻さない（iconColumnFor）。
	iconColumn bool
}

// treeState は、木の部品の、元の項目 tree と、項目の ID ごとの開閉の状態 expanded である。
type treeState struct {
	tree     []ext.ViewItem
	expanded map[string]bool
}

// lineState は、入力の行を持つ部品（入力の行、ファインダー、書き足すテキストと入力の行の組）の、中身の変更の知らせの状態である。
type lineState struct {
	// input は、入力の行の、最後に input/change で知らせた（または開いたときの）中身である。
	input string
	// inputSeq は、最後に送った input/change の番号（ext.InputChangeParams.Seq）である。開いたときは 0 である。
	inputSeq uint64
}

// finderState は、ファインダー（floatFinder）の一覧の状態である。
type finderState struct {
	// list は、一覧のバッファである（編集を禁止したファイルでないバッファ。1 項目を 1 行）。
	// listSeq は、いま出している一覧が答えた入力の番号（ext.ViewUpdateParams.Seq）である。
	list    *bufferState
	listSeq uint64
	// pendingSelect は、今の入力に答えた一覧が届く前に <CR> を打ったので、届いたら選ぶことを表す（finderKey）。
	// pendingSeq は、その <CR> を打ったときの入力の番号（lineState.inputSeq）である。届くまでに入力が変わっていれば、選ばない（#1243）。
	pendingSelect bool
	pendingSeq    uint64
	// listLoading は、いま出している一覧が、拡張機能がまだ候補を足している途中のもの（ext.ViewUpdateParams.Loading）であることを表す。
	// 再生中の <CR>（finderreplay.go）は、これが偽の一覧で確定し、空なら空の項目で選ぶ（#676）。
	listLoading bool
}

// textState は、テキストの部品の、view/key に入れるカーソルの位置を数えるための状態である（FR-412）。
type textState struct {
	// textLines は、バッファの行ごとの、元の Text の行の番号である（textLineMap。Markdown の部品だけ。-1 は元の行が無い）。
	// nil なら、バッファの行と Text の行は同じである。view/key の Cursor を Highlights と同じ数え方にするのに使う。
	textLines []int
	// seq は、いま出している中身を最後に置き換えた view/update の Seq（ext.ViewUpdateParams.Seq）である。開いたときの中身は 0 である。
	// テキストでない部品でも入れるが、読むのはテキストの部品だけである。view/key に Cursor と対で入れ、拡張機能が、
	// 位置をどの中身で数えたかを見分けられるようにする。
	// view/append では変えない。ファインダーの一覧の番号は listSeq で、これとは別である。
	seq uint64
}

// floatTraits は、部品の種類ごとに値だけが違う性質である（floatKind.traits）。
type floatTraits struct {
	// name は、一覧のキーの集計の記録に書く種類の名前である（listStatsLine.Kind）。
	name string
	// preview は、項目のプレビューの欄を持てることを表す（previewCapable）。
	preview bool
	// appendable は、view/append で書き足せることを表す（floatContent.appendable）。
	appendable bool
	// expandable は、:tabopen でタブへ広げられることを表す（expandFloat）。
	expandable bool
	// wide は、窓を上限の幅にすることを表す（ui.Float.Wide）。ファインダーの値は、描画では読まない。
	// ui.Float.Wide を読むのは layoutFloat だけで、ファインダーの窓はそこを通らずに drawFinder が描くためである（internal/ui）。
	wide bool
	// cursorLine は、カーソルの行を帯にすることを表す（ui.Float.CursorLine）。
	cursorLine bool
	// staysOnSelect は、view/select を送った後も部品で打ち続けるので、項目を選んだことに数えないことを表す（notifyView）。
	// 部品を閉じるかどうかとは関係が無い。閉じるかは floatState.closeOnSelect で決まる（closeSelected）。
	staysOnSelect bool
}

// traits は、種類 k の性質を返す。
func (k floatKind) traits() floatTraits {
	switch k {
	case floatText:
		return floatTraits{name: "other", appendable: true, expandable: true}
	case floatList:
		return floatTraits{name: "list", preview: true, cursorLine: true}
	case floatTree:
		return floatTraits{name: "tree", preview: true, cursorLine: true}
	case floatInput:
		return floatTraits{name: "other", wide: true}
	case floatFinder:
		return floatTraits{name: "finder", preview: true, wide: true}
	case floatConsole:
		return floatTraits{name: "other", appendable: true, staysOnSelect: true}
	}
	return floatTraits{name: "other"}
}

// itemBuf は、部品 f の項目を並べたバッファを返す。ファインダーでは一覧のバッファ、ほかの部品では bs である。
func (f *floatContent) itemBuf() *bufferState {
	if f.kind == floatFinder {
		return f.list
	}
	return f.bs
}

// floatState は、client が出しているポップアップである。
type floatState struct {
	// id は、ポップアップの番号である（ext.ViewID と ui.Float.ID）。server の中で一意で、使い回さない。
	id uint64
	// floatContent は、出している部品の中身である。切り替えの部品では、選んでいる子の中身である（sw）。
	*floatContent
	// sw は、切り替えの部品（ext.ViewSwitcher。FR-269）の子の並びである。ほかの部品では nil である（switcher.go）。
	sw *floatSwitcher
	// base は開いたときのカーソルのあるタブである。
	base *bufferState
	// startUnfocused は、pane/open でフォーカスを移さずに開いたペインで、端末多重化ソフトが中のペインへフォーカスの通知を送る設定
	// （Config.PaneFocusEvents）だったことを表す（#669。FR-417）。OpenPane を呼ぶ goroutine が、OpenPane の前に置く。
	// 部品の client が繋いだら、その端末の初めの状態を「フォーカスを失った」にする（attachComponent）。
	// tmux は、フォーカスの無いペインのプログラムが通知を求めても、失った通知を送らないためである。
	startUnfocused atomic.Bool
	// paneFocus は、pane/open でフォーカスを移して開いたペインであることを表す（takesKeys）。
	paneFocus bool
	// focusEvents は、コマンドを打った端末がまだフォーカスの通知を受けていないが、端末多重化ソフトが通知を送る設定なので、
	// このペインへフォーカスが移ると失った通知が届くことを表す（windowReady）。OpenPane を呼ぶ goroutine が、OpenPane の前に置く。
	focusEvents atomic.Bool
	// anchor は、開いたときの base のカーソルである。transient のポップアップは、base のカーソルがここから動いたら閉じる。
	anchor buffer.Position
	// keys と trackKeys は、popup/show（ホバー）と popup/open のフォーカスの無いポップアップで、base の State が解釈したキーの数
	// （command.State.KeysFed）が keys から進んだら閉じることを表す（マクロの再生の続きのキーで閉じるため。expireFloat）。
	keys      uint64
	trackKeys bool
	center    bool
	focused   bool
	transient bool
	// scratch は、bs をこのポップアップのために作ったことを表す。閉じたら bs も閉じる。
	scratch bool
	// wrap は、窓の中の長い行を、設定 lineWrap.enabled に依らずに折り返して描き、gj と gk とスクロールも折り返した行で数えることを表す
	// （拡張機能が popup/open で中央に出したテキスト。popupOpenRequest）。
	wrap bool
	// closeOnQ は、ノーマルモードの q でも閉じること（ヘルプとキーの一覧。FR-457）を表す（floatKey）。
	closeOnQ bool
	// grouped は、見出しで分けたキーの一覧（FR-463）であることを表し、groupedLine は、前のキーを処理した後のカーソルの行である
	// （revealHeading。keylist.go）。
	grouped     bool
	groupedLine int
	// help は、ヘルプの窓（helpnav.go）が出しているものである。ほかのポップアップでは nil である。
	help *helpState
	// helpBack は、ヘルプの中で打った :help が開いたヘルプの語の一覧（helpwait.go）で、打ったときに見ていたところの並びである。
	// 一覧で選んだ語の説明から、<C-o> で戻れるようにする（FR-460）。
	helpBack []helpVisit
	// diagnostic は、カーソルが止まったときに出した診断のポップアップ（diagpopup.go。FR-171）であることを表す。
	// ペインの部品の client のキーで閉じる（paneInput）。
	diagnostic bool
	// shrunk は、bs が :popup で縮めたタブであることを表す。閉じたらタブの並びの tabIndex 番目（縮める前の位置）へ戻す。
	shrunk   bool
	tabIndex int
	title    string
	// peek は、「ポップアップで見る」（FR-110）の本物の位置である。:tabopen でこの位置を開く。
	peek *ext.EditorOpenParams
	// ext と view は、拡張機能の popup/open で開いたポップアップの、持ち主の拡張機能の ID とポップアップの ID である。
	ext string
	// onSelect は、本体が出した一覧（キーの一覧）で、行 row を選んだときに呼ぶ関数である。e は、選んだ client を対象にする。
	// nil なら拡張機能へ view/select を送る。
	onSelect func(e session, row int)
	// pending は、contributes.popupKeys のキーの列の途中まで打ったキーである。
	pending []editcmd.Key
	// count は、子を切り替える action の popupKeys のために預かった回数の数字（3<Tab> の 3）である（popupKey）。
	count []editcmd.Key
	// keyErr は、popupKey が引き受けたキーの操作の失敗（".c の E354。FR-315）である。popupStateKey が State へ返して消す。
	keyErr error
	// pane は、拡張機能の pane/open で、端末多重化ソフトのペインに開いた部品であることを表す（component.go）。
	// viewFields.float ではなく viewFields.panes に置く。<Esc> では閉じない。
	pane bool
	// replyPending は、Wait の pane/open（#575）の応答をまだ返していないことを表す。立っている間、この部品についての拡張機能への
	// 知らせ（view/closed、view/tabChange、view/select など）は送らずに held に溜め、応答の直後に溜めた順に送る（sendViewNotify）。
	// 拡張機能が応答で ID を知る前に、その ID の知らせを受け取らないためである。
	replyPending bool
	// held は、replyPending の間に溜めた知らせである。
	held []heldNotify
	// remote は、この部品を描いている部品の client（端末多重化ソフトのポップアップかペインの中）である。
	// nil なら、まだ繋いでいないか、編集の client の画面の中に描く（component.go）。
	remote *component
	// next は、この部品の中で頼んだ窓（ヘルプの一覧）に替わって閉じたときの、替わりに出た窓である（windowwait.go の passKeys。#759）。
	// この部品の client が閉じる前に受けたキーは、next が受ける（componentInput）。
	next *floatState
	// awaitRemote は、端末多重化ソフトのポップアップを頼んで、部品の client が繋ぐのを待っている間、編集の client の画面に描かないことを表す
	// （Config.PopupAwaitRemote。herdr app。requestPopup）。開けなかったとき、待つ上限を過ぎたときに下ろし、画面の中に描く。
	awaitRemote bool
	// closeOnSelect は、pane/open の CloseOnSelect で、中央のポップアップに出したときに、項目を選んだら閉じることを表す
	// （FR-147。selectFloat）。分割したペイン（pane）では読まない。
	closeOnSelect bool
	// acted は、利用者がこの部品で操作した（項目を選んだ、木を開閉した、popupKeys のキーを打った）ことを、拡張機能へ知らせたことを表す
	// （messages.go の noteActed）。拡張機能がその答えを message/show で出しうるので、開けない知らせの扱いを決めるのに使う（showPopupNotice）。
	// 拡張機能へ知らせないが、一覧を待つ <CR> で選ぶのをやめたとき（finderUpdate）も、やめた知らせを隠さないために立てる（#1243）。
	// beforeAct は、最初の操作のときにメッセージの行に出ていた知らせである。操作への答えと見分けるのに使う。
	acted     bool
	beforeAct ui.Message
	// canceled は、利用者が、待っていたこの窓をやめたことを表す。部品を利用者のキーで閉じたかを決めるのに使う（closedByUser）。
	canceled bool
	// landed は、閉じるのと同じ処理の中で、別のタブへ移ったか、本体の一覧の項目を選んだことを表す。resultsAt は、閉じたときの
	// Editor.closedInput の extResults である。どちらも、閉じた後のキーの扱いを決めるのに使う（floatSettled）。
	// closedMsg は、閉じたときにメッセージの行に出ていた知らせである。閉じた理由の知らせ（異常終了など）と見分ける（dropClosedInput）。
	landed    bool
	resultsAt int
	closedMsg ui.Message
	// shownTab と shownPath は、分割したペインの部品で、元の client のカーソルのあるタブとして最後に知らせた（開いたときはその時点の）
	// タブとそのパスである（view/tabChange。notifyPaneTabs）。
	shownTab  *bufferState
	shownPath string
	// screen は、中央のポップアップを端末多重化ソフトのポップアップに出すときに、その幅の百分率を数えた端末の列数である
	// （Config.PopupScreenWidth。requestPopup）。0 なら、編集の client の画面に描く窓として、その画面の幅で数える。
	// screenPending は、端末の列数を問い合わせている間であることを表す。その間はプレビューを出さない（previewShown）。
	screen        int
	screenPending bool
	// stats は、プレビューの欄を持つ一覧の、キーの集計である（listkeystats.go。#491）。それ以外の部品では nil である。
	stats *listKeyStats
}

// tailState は、末尾へ書き足す部品（テキストと、書き足すテキストと入力の行の組の出力）の書き足しと追従の状態である（viewappend.go。FR-272）。
// 切り替えの部品（FR-269）では子ごとに持つので、floatState に直に並べずに 1 つにまとめた。
type tailState struct {
	// textEOL は、テキストの部品（floatText）の中身の末尾が改行で終わっていることを表す（ext.SplitViewText の eol）。
	// バッファの行は末尾の改行の後の空の行を持たないので、次の view/append を最後の行に続けるか、新しい行から始めるかをここで覚える
	// （viewappend.go。FR-272）。開いたときと view/update のたびに決め直す。
	textEOL bool
	// decsOwned は、部品のバッファの色の範囲の一覧（popupDecorationOwner）が、view/append で写し取った自分の列であることを表す。
	// 自分の列なら、書き足した範囲をその後ろへ足す（viewappend.go）。開いたときと view/update のたびに false に戻す。
	decsOwned bool
	// followHeld は、カーソルが最後の行にあったのに、ビジュアルモードかキーの列の途中だったので、view/append で追従しなかったことを表す。
	// heldLine は、そのときのカーソルの行（そのときの最後の行）である。ビジュアルモードとキーの列を抜けた時点でカーソルがまだ
	// heldLine にあれば、最後の行へ戻して追従を続ける（resumeFollow。FR-272）。
	followHeld bool
	heldLine   int
}

// consoleOut は、書き足すテキストと入力の行の組 f の出力のバッファを返す。組でなければ nil である。
func (f *floatContent) consoleOut() *bufferState {
	if f.con == nil {
		return nil
	}
	return f.con.out
}

// textBuf は、末尾へ書き足す部品 f の、書き足す先のバッファを返す。テキストの部品なら bs、書き足すテキストと入力の行の組なら出力である。
func (f *floatContent) textBuf() *bufferState {
	if f.con != nil {
		return f.con.out
	}
	return f.bs
}

// appendable は、部品 f が view/append で書き足せる部品（テキストか、書き足すテキストと入力の行の組）かを返す。
func (f *floatContent) appendable() bool {
	return f.kind.traits().appendable
}

// floatViewport は、ポップアップのバッファのページ単位のスクロール（command.State.Viewport）を、窓の表示領域につなぐ口である。
// 窓をまだ描いていなければ、1 行の表示領域として扱う。
// 部品の client が描く部品（floatState.remote）では、その client の画面の窓を使う。
// ct は、そのバッファの中身である。切り替えの部品の子なら、見えていない子でも、その子を描いた子の Renderer を使う（childRenderers）。
type floatViewport struct {
	f  *floatState
	r  *ui.Renderer
	ct *floatContent
}

// sub は、窓の中を描く子の Renderer を返す。まだ描いていなければ nil である。
func (v floatViewport) sub() *ui.Renderer {
	s, _ := v.f.childRenderers(v.r, v.ct)
	return s
}

func (v floatViewport) Top() int {
	if s := v.sub(); s != nil {
		return s.Top()
	}
	return 0
}

func (v floatViewport) Rows() int {
	if s := v.sub(); s != nil {
		return max(s.TextRows(), 1)
	}
	return 1
}

func (v floatViewport) Skip() int {
	if s := v.sub(); s != nil {
		return s.Skip()
	}
	return 0
}

func (v floatViewport) SetView(top, skip, hold int) {
	if s := v.sub(); s != nil {
		s.SetScrollHeld(top, skip, hold)
	}
}
