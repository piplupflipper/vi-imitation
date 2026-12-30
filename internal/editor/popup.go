package editor

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/command/ex"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
	"github.com/piplupflipper/vi-imitation/internal/input"
	"github.com/piplupflipper/vi-imitation/internal/option"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// ポップアップと表示の部品（基本設計 1.4。FR-68〜FR-72、FR-110）。
//
// # 部品はバッファ
//
// ポップアップに出す表示の部品（テキスト、一覧、木、入力の行）は、どれも本体のバッファ（bufferState）にして出す。
// テキストは本文を、一覧と木は 1 項目を 1 行にした文字列を、入力の行は中身の 1 行を持つバッファである。
// このため、ポップアップの中でも通常のノーマルモードのキー（移動、検索、ヤンク、q のマクロの記録）が効き（FR-71）、
// 描き方もバッファの表示領域と同じものを使える（ui.Float）。色を付ける範囲は、そのバッファの構文の色（decoration/set と同じ持ち方）にする。
// テキスト、一覧、木のバッファは編集を禁止したファイルでないバッファ（FR-88）で、入力の行のバッファだけが編集できる。
// ポップアップのために作ったバッファ（floatState.scratch）は、どのタブにもならず（bufferState.popup）、:ls に出さず、
// ポップアップを閉じたら閉じる。
//
// # 1 つの client に 1 つ
//
// ポップアップは client ごとに 1 つ（viewFields.float）で、新しいポップアップは前のものを閉じて置き換える。
// 置き場所は、カーソルの近く（ホバー、「ポップアップで見る」）と、画面の中央（ヘルプ、キーの一覧、:popup で縮めたタブ、
// 拡張機能の center のポップアップ）の 2 つである。中央のポップアップは、tmux と herdr の中では端末多重化ソフトのポップアップの中の
// 部品の client が描き（FR-66、FR-67。component.go）、外と、開けなかったときは編集の client の画面の中央に描く（基本設計 1.4）。
// 拡張機能の pane/open で開いたペインの部品（viewFields.panes）も floatState で表し、ペインの部品の client が描く（component.go）。
//
// # フォーカス
//
// フォーカスを入れたポップアップ（floatState.focused）では、キーをポップアップのバッファの State へ渡す。
// Editor.cur をポップアップのバッファにし、タブの行とバッファの表示領域には、開いたときのタブ（floatState.base）を出す（Editor.tab）。
// レジスター、直前の検索、マクロの記録は、:b でバッファを移るときと同じく State.TakeOver で引き継ぐ。
// 中央のポップアップは、開いたときからフォーカスを入れ、閉じるまで外さない（FR-68）。カーソルの近くのポップアップには、<C-w>w で入れる。
// フォーカスのあるポップアップは、ノーマルモードの <Esc>（キーの列の途中でないとき）で閉じる。q は閉じるキーにしない（#177 の裁定）。
// 一覧と木の <CR> は項目を選び、入力の行の <CR> は中身を選んだものとして知らせる。
//
// フォーカスの無いカーソルの近くのポップアップ（floatState.transient）は、ホバーと同じく、次のキーかカーソルの移動で閉じる。
// <C-w> は <C-w>w の始まりなので、<C-w> では閉じない。
//
// # タブとの行き来（FR-70）
//
// :popup は、カーソルのあるタブをポップアップへ縮める。縮めたバッファは、その client のタブとして数えたまま（owner を保ち、FR-62 の 1 対 1 を崩さない）
// タブの並びから外し、ポップアップを閉じたらタブの並びへ戻す。:tabopen は、ポップアップのバッファをタブへ広げる。
// 「ポップアップで見る」の写し（FR-110）を広げたときは、写しを閉じて本物のファイルを開く。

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
	// rows は、一覧と木の行ごとの項目である。tree と expanded は、木の元の項目と開閉の状態である。
	rows     []floatRow
	tree     []ext.ViewItem
	expanded map[string]bool
	// input は、入力の行の、最後に input/change で知らせた（または開いたときの）中身である。
	input string
	// inputSeq は、最後に送った input/change の番号（ext.InputChangeParams.Seq）である。開いたときは 0 である。
	inputSeq uint64
	// list は、ファインダー（floatFinder）の一覧のバッファである（編集を禁止したファイルでないバッファ。1 項目を 1 行）。
	// rows は、この一覧の行ごとの項目である。listSeq は、いま出している一覧が答えた入力の番号（ext.ViewUpdateParams.Seq）である。
	list    *bufferState
	listSeq uint64
	// pendingSelect は、今の入力に答えた一覧が届く前に <CR> を打ったので、届いたら選ぶことを表す（finderKey）。
	pendingSelect bool
	// listLoading は、いま出している一覧が、拡張機能がまだ候補を足している途中のもの（ext.ViewUpdateParams.Loading）であることを表す。
	// 再生中の <CR>（finderreplay.go）は、これが偽の一覧で確定し、空なら空の項目で選ぶ（#676）。
	listLoading bool
	// hasPreview は、部品がプレビューの欄を持つこと（ext.ViewComponent.HasPreview。FR-149）を表す。
	// 開いたときと view/update のたびに決め直す。preview は、カーソルの項目のプレビューの状態である（preview.go）。
	hasPreview bool
	preview    previewState
	// iconColumn は、一覧と木の行にアイコンの列を置くこと（FR-152）を表す。開いてから一度でもファイルを指す項目が来たら true にし、
	// その後は戻さない（iconColumnFor）。
	iconColumn bool
	// tailState は、末尾へ書き足す部品（テキストと、書き足すテキストと入力の行の組の出力）の書き足しと追従の状態である（viewappend.go）。
	tailState
	// textLines は、テキストの部品のバッファの行ごとの、元の Text の行の番号である（textLineMap。Markdown の部品だけ。-1 は元の行が無い）。
	// nil なら、バッファの行と Text の行は同じである。view/key の Cursor を Highlights と同じ数え方にするのに使う（FR-412）。
	textLines []int
	// seq は、いま出している中身を最後に置き換えた view/update の Seq（ext.ViewUpdateParams.Seq）である。開いたときの中身は 0 である。
	// テキストの部品の view/key に Cursor と対で入れ、拡張機能が、位置をどの中身で数えたかを見分けられるようにする（FR-412）。
	// view/append では変えない。ファインダーの一覧の番号は listSeq で、これとは別である。
	seq uint64
	// con は、書き足すテキストと入力の行の組（floatConsole）の、入力の行（bs）のほかの状態である（console.go）。ほかの部品では nil である。
	con *consoleState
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
	// onSelect は、本体が出した一覧（キーの一覧）で、行 row を選んだときに呼ぶ関数である。nil なら拡張機能へ view/select を送る。
	onSelect func(row int)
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

// tailState は、末尾へ書き足す部品の書き足しと追従の状態である（FR-272）。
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
	return f.kind == floatText || f.kind == floatConsole
}

// popupDecorationOwner は、ポップアップの部品の色を付ける範囲を、バッファの構文の色に入れるときの持ち主の名前である。
// 拡張機能の ID は空白を含まないので（ext.Manifest.Validate）、拡張機能の decoration/set と重ならない。
const popupDecorationOwner = " popup"

// tab は、読み込んでいる client のカーソルのあるタブを返す。フォーカスのあるポップアップがあれば、それを開いたときのタブである。
func (e *Editor) tab() *bufferState { return e.viewFields.tab() }

// tab は、画面の状態 v の、カーソルのあるタブを返す（Editor.tab）。
func (v *viewFields) tab() *bufferState {
	if f := v.float; f != nil && f.focused {
		return f.base
	}
	return v.cur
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

// newPopupBuffer は、ポップアップのためのファイルでないバッファを作る。text を中身にし、readOnly なら編集を禁止する（FR-88）。
// どのタブにもしない（bufferState.popup）。
func (e *Editor) newPopupBuffer(title, text, fileType string, readOnly bool) *bufferState {
	b := buffer.New(text)
	b.SetFixEndOfLine(e.fixEOL)
	b.SetReadOnly(readOnly)
	bs := e.newBuffer(b, "", fileType)
	bs.title = title
	bs.popup = true
	return bs
}

// openFloat は、読み込んでいる client に f を出す。前のポップアップは閉じる（持ち主の拡張機能へ view/closed を送る）。
// f.focused なら、開いた時点でフォーカスを入れる。f.base と f.anchor は、ここで読み込んでいる client のカーソルのあるタブから決める。
// f.id が 0 なら新しい番号を付ける（ペインを開けずに中央のポップアップへ移すときは、ペインの番号を保つ。component.go）。
// 中央のポップアップなら、端末多重化ソフトのポップアップを開くよう頼む（requestPopup。FR-67）。
func (e *Editor) openFloat(f *floatState) {
	if e.activePane.part != nil && e.float == e.activePane.part {
		// ペインの部品のキーの途中で開いた（ペインの中で <Leader>? を打ったなど）。ペインは閉じずに元のタブへ戻し、
		// 退避していた元の client のポップアップを置き換える（component.go）。
		e.leavePane()
	}
	e.closeFloat(true)
	if f.id == 0 {
		e.floatSeq++
		f.id = e.floatSeq
	}
	f.base = e.cur
	f.anchor = e.cur.state.Cursor()
	e.bindViewports(f)
	focus := f.focused
	f.focused = false
	e.float = f
	if focus {
		// フォーカスのあるポップアップを開くと、この client のキーを受けるバッファが、開いたときのタブからポップアップへ実際に移る。
		// 開いたときのタブの入力と選択は、ここで終える（command.State.SuspendMode。持ち込む値は捨てる）。
		// インサートモードの keymap の Ex コマンドで開いたファインダー（FR-154）では、選んだファイルを拡張機能の editor/open で開くときに、
		// 開いたときのタブがインサートモードのままだと「入力の途中のバッファからは移さない」に当たり、ファイルへ移らないためである
		// （入力はポップアップの中で続けたので、選んだファイルへは持ち込まない）。
		// ペインの部品のキー（paneInput）は、キーのたびに focusFloat でペインへ移って戻るだけで、ここを通らないので、
		// 別の client（ペイン）のキーで元の client の入力を終えない（PR #303 の再レビューの必須 1）。
		f.base.state.SuspendMode()
		e.focusFloat()
	}
	if f.center {
		e.requestPopup(f)
	}
}

// errFocusedPopup は、フォーカスのあるポップアップの中から、カーソルの近くのポップアップを出そうとしたことを表す。
var errFocusedPopup = errors.New("ポップアップの中では、カーソルの近くのポップアップ（ホバー、ポップアップで見る、診断の一覧）を出せません")

// inFocusedPopup は、読み込んでいる client がフォーカスのあるポップアップを出しているかを返す。
// そのときは、カーソルの近くのポップアップを出さない。出すと前のポップアップ（:popup で縮めたタブなど）を閉じて置き換え、
// 置き換えた窓の基準のタブも替わるためである（PR #242 のレビューの推奨 1）。
func (e *Editor) inFocusedPopup() bool {
	return e.float != nil && e.float.focused
}

// popupOpenedBy は、読み込んでいる client が、拡張機能 extID が開いたフォーカスのあるポップアップを、バッファ bs の上に出しているかを返す。
// 再生中の command/execute の応答を待つ間に、拡張機能がポップアップを開いたかを見分ける（invokeResult）。
func (e *Editor) popupOpenedBy(extID string, bs *bufferState) bool {
	f := e.float
	return f != nil && f.focused && f.ext == extID && f.base == bs && e.cur == f.bs
}

// switchFocus は、キーを受けるバッファを to にする。マクロの記録、レジスター、直前の検索などを、:b でバッファを移るときと同じく引き継ぐ。
// タブの行とスクロールの位置は変えない。
func (e *Editor) switchFocus(to *bufferState) {
	if e.cur == to {
		return
	}
	to.state.TakeOver(e.cur.state)
	if e.shared == e.cur.state {
		e.shared = to.state
	}
	e.cur = to
}

// focusFloat は、読み込んでいる client のポップアップへフォーカスを入れる（FR-68）。
// 以後のキーはポップアップのバッファの State へ入るので、通常のノーマルモードとインサートモードのキーが効く（FR-71）。
//
// req: FR-68, FR-71
func (e *Editor) focusFloat() {
	f := e.float
	if f == nil || f.focused {
		return
	}
	f.focused = true
	f.transient = false
	e.switchFocus(f.bs)
	e.switchFocus(e.partBuffer(f))
}

// partBuffer は、部品 f にフォーカスを入れたときに、キーを受けるバッファを返す。
// プレビューにフォーカスを入れていたペインの部品（paneInput はキーのたびにフォーカスを入れ直す。FR-149）ではプレビュー、
// 出力へフォーカスを移していた書き足すテキストと入力の行の組（FR-274）では出力である。
func (e *Editor) partBuffer(f *floatState) *bufferState {
	if pv := f.preview.bs; f.con == nil && f.preview.focus && pv != nil && f.preview.owned && slices.Contains(e.bufs, pv) {
		return pv
	}
	return e.focusBuffer(f.floatContent)
}

// unfocusFloat は、ポップアップのフォーカスを外し、開いたときのタブへ戻す。ポップアップは閉じずに残す。
func (e *Editor) unfocusFloat() {
	f := e.float
	if f == nil || !f.focused {
		return
	}
	f.focused = false
	f.pending, f.count = nil, nil
	e.switchFocus(f.base)
}

// closeFloat は、読み込んでいる client のポップアップを閉じる。フォーカスがあれば、開いたときのタブへ戻す。
// :popup で縮めたタブはタブの並びへ戻し、ポップアップのために作ったバッファは閉じる。
// notify なら、拡張機能のポップアップの持ち主へ view/closed を送る（拡張機能が view/close で閉じたときは送らない）。
// 部品の client が描いていれば、その client を終わらせる（端末多重化ソフトのポップアップかペインが閉じる。component.go）。
// ペインの部品のキーの途中（paneInput）でそのペインを閉じたら、退避していた元の client のポップアップを戻す。
// ペインの部品を閉じるときは closePane を使う。
func (e *Editor) closeFloat(notify bool) {
	f := e.float
	if f == nil {
		return
	}
	e.passClosedInput(f, f.remote)
	e.float = nil
	if notify {
		// 利用者か本体が閉じた（拡張機能の view/close でない）ら、この client の選択への editor/execute を無効にする（revokeExecute）。
		e.revokeExecute(e.view)
	}
	if f == e.activePane.part {
		e.float = e.activePane.saved
		e.activePane.part, e.activePane.saved = nil, nil
	}
	e.panes = slices.DeleteFunc(e.panes, func(o *floatState) bool { return o == f })
	if c := f.remote; c != nil {
		f.remote = nil
		c.exit()
	}
	if f.focused {
		f.focused = false
		base := f.base
		switch g := e.float; {
		case g != nil && g.focused:
			// ペインを閉じて、フォーカスのあった元の client のポップアップへ戻る。
			base = g.bs
		case !slices.Contains(e.view.tabs, base):
			base = e.firstTab()
		}
		if base != nil {
			e.switchFocus(base)
		}
	}
	switch {
	case f.shrunk:
		e.restoreTab(f.bs, f.tabIndex)
	case f.scratch && slices.Contains(e.bufs, f.bs):
		e.closeBufferState(f.bs)
	}
	if f.list != nil && slices.Contains(e.bufs, f.list) {
		e.closeBufferState(f.list)
	}
	if out := f.consoleOut(); out != nil && slices.Contains(e.bufs, out) {
		e.closeBufferState(out)
	}
	e.closePreview(f)
	for _, ct := range f.contents() {
		if ct.con != nil {
			// 答えを待っている補完の問い合わせを取り消す（consolecomplete.go。FR-297）。
			e.cancelCompletion(ct.con)
		}
		// 切り替えの部品の見えていない子のバッファも閉じる（switcher.go）。
		e.closeContent(f, ct)
	}
	if notify && f.ext != "" {
		e.noteViewClient(f, viewActOther)
		e.sendViewNotify(f, ext.MethodViewClosed, ext.ViewClosedParams{View: ext.ViewID(f.id)})
	}
	// 再生中の <CR> が答えた一覧を待っていたなら、選べないので再生を止める（finderreplay.go。#676）。
	e.selectClosed(f)
}

// firstTab は、読み込んでいる client の最初のタブを返す。タブが無ければ nil である。
func (e *Editor) firstTab() *bufferState {
	if len(e.view.tabs) == 0 {
		return nil
	}
	return e.view.tabs[0]
}

// restoreTab は、:popup で縮めたバッファ bs を、読み込んでいる client のタブの並びの at 番目（縮める前の位置。並びに収まる範囲）へ戻す。
// カーソルのあるタブは変えない。
// ポップアップの中では閉じた範囲もすべて見せている（stateFolds）ので、戻してカーソルの行が隠れるときは、見えるまで開く。
//
// req: FR-468
func (e *Editor) restoreTab(bs *bufferState, at int) {
	c := e.view
	if slices.Contains(c.tabs, bs) || !slices.Contains(e.bufs, bs) {
		return
	}
	c.tabs = slices.Insert(c.tabs, min(max(at, 0), len(c.tabs)), bs)
	bs.owner = c
	bs.state.Viewport = viewport{r: e.renderer}
	bs.state.ShowCursorLine()
}

// closeFloatsOf は、すべての client のポップアップのうち、バッファ bs を出しているか、bs のタブの上に開いたものを閉じる。
// バッファを閉じる前に呼ぶ（closeBufferState）。
func (e *Editor) closeFloatsOf(bs *bufferState) {
	for _, c := range slices.Clone(e.clients) {
		if c.detached {
			continue
		}
		if f := e.viewOf(c).float; f != nil && (f.base == bs || f.hasBuffer(bs)) {
			e.withView(c, func() { e.closeFloat(true) })
		}
		for _, p := range slices.Clone(e.viewOf(c).panes) {
			if p.hasBuffer(bs) {
				e.withView(c, func() { e.closePane(p, true) })
			}
		}
		// プレビューに出している開いたバッファを閉じたら、プレビューを空にする（次の描画で開き直す。FR-149）。
		if f := e.viewOf(c).float; f != nil {
			f.preview.forget(bs)
		}
		for _, p := range e.viewOf(c).panes {
			p.preview.forget(bs)
		}
	}
}

// closeExtensionFloats は、拡張機能 extID が開いたポップアップをすべて閉じる。拡張機能が止まったときに呼ぶ。view/closed は送らない。
func (e *Editor) closeExtensionFloats(extID string) {
	for _, c := range slices.Clone(e.clients) {
		if c.detached {
			continue
		}
		if f := e.viewOf(c).float; f != nil && f.ext == extID {
			e.withView(c, func() { e.closeFloat(false) })
		}
		for _, p := range slices.Clone(e.viewOf(c).panes) {
			if p.ext == extID {
				e.withView(c, func() { e.closePane(p, false) })
			}
		}
	}
}

// expireFloat は、読み込んでいる client のフォーカスの無い transient のポップアップを、開いたときのタブから移ったか、
// そのカーソルが動いたか、popup/show と popup/open のポップアップで State が次のキーを解釈していたら閉じる（基本設計 6.7）。
// 描く前に呼ぶ。<C-w> を打った後（State がキーの列の途中）は、<C-w>w でフォーカスを入れるために閉じない。
func (e *Editor) expireFloat() {
	f := e.float
	if f == nil || f.focused || !f.transient {
		return
	}
	st := f.base.state
	if e.cur != f.base || st.Cursor() != f.anchor || (f.trackKeys && f.keys != st.KeysFed() && !st.Pending()) {
		e.closeFloat(true)
	}
}

// dismissFloat は、利用者のキー k の前に、フォーカスの無い transient のポップアップを閉じる（次のキーで閉じる。基本設計 6.7）。
// <C-w> と、<C-w> の後のキー（State がキーの列の途中）では閉じない。<C-w>w がフォーカスを入れるためである。
//
// ノーマルモードのキーマップに <C-w> で始まる登録があると、<C-w> は展開の層（remapper）に溜まり、State はまだ列の途中にならない。
// このため、<C-w> で始まる列では、k を加えて展開した結果で決める（dismissFloatBefore）。展開は複製で試し、溜めた列を変えない。
func (e *Editor) dismissFloat(k editcmd.Key) {
	f := e.float
	if f == nil || f.focused || !f.transient || e.cur.state.Pending() {
		return
	}
	if e.mapMode() == mapNormal && (e.remap.ctrlWPending() || k == ctrlW && !e.remap.pendingKeys()) {
		probe := *e.remap
		keys := probe.feedTagged(mapNormal, k)
		e.dismissFloatBefore(keys, probe.ctrlWPending())
		return
	}
	if k != ctrlW {
		e.closeFloat(true)
	}
}

// dismissFloatBefore は、ノーマルモードで打った <C-w> で始まる列を展開した結果 keys を State へ渡す前に、
// フォーカスの無い transient のポップアップを閉じる。次のときは閉じない。
//
//   - keys の最初の操作が、ポップアップへフォーカスを入れる操作（popup-focus）である
//   - 操作がまだ決まらず、続くキーで popup-focus になりうる。keys が <C-w> で始まる列の途中か、keys が空で、
//     展開の層が <C-w> で始まる列を溜めている（waiting）ときである
//
// 渡した後でなく前に閉じるのは、割り当てた働きが開いた新しいポップアップを閉じないためである。
func (e *Editor) dismissFloatBefore(keys []remapKey, waiting bool) {
	f := e.float
	if f == nil || f.focused || !f.transient || e.cur.state.Pending() {
		return
	}
	if len(keys) == 0 && waiting || len(keys) > 0 && e.mayFocusPopup(keys) {
		return
	}
	e.closeFloat(true)
}

// mayFocusPopup は、ノーマルモードの初期状態で keys を解釈すると、最初の操作が popup-focus になるか、
// 操作が決まらずに <C-w> で始まる列の途中で終わるかを返す。
func (e *Editor) mayFocusPopup(keys []remapKey) bool {
	p := input.NewParser(e.keymap)
	for _, k := range keys {
		if rs := p.Feed(k.key); len(rs) > 0 {
			c := rs[0].Command
			return rs[0].Status == editcmd.StatusDone && c.Kind == editcmd.KindAction && c.Action == editcmd.Ref{ID: "popup-focus"}
		}
	}
	return keys[0].key == ctrlW
}

// ctrlW は、<C-w> のキーである。
var ctrlW = editcmd.MustParseKeys("<C-w>")[0]

// popupStateKey は、バッファ bs の State の KeyHook である（command.State.KeyHook）。
// bs が読み込んでいる client のフォーカスのあるポップアップのバッファなら、キー k をポップアップの操作として扱えれば扱い（floatKey）、
// true を返す。State がキーを解釈する前に呼ぶので、扱ったキーもマクロに記録され、再生でも同じく扱う（PR #242 のレビューの必須 1）。
// ポップアップを閉じてキーを受けるバッファが替わったら command.ErrBufferSwitched を返し、再生の残りを移った先で続けさせる。
func (e *Editor) popupStateKey(bs *bufferState, k editcmd.Key, insert bool) (bool, []editcmd.Key, error) {
	bs.settleSnippets()
	if insert && e.insertCompleteKey(bs, k) {
		// インサートモードの補完のキー（insertcomplete.go。FR-423）。一覧を出していないときに扱うキーは、insertCompleteKey の doc にある。
		return true, nil, nil
	}
	if insert && e.snippetKey(bs, k) {
		// スニペットの入力位置を移る <Tab> と <S-Tab> など（snippetsession.go。FR-495）。入力位置が残っていなければ扱わない。
		return true, nil, nil
	}
	f := e.float
	_, regPending := bs.state.PendingRegister()
	if f != nil && f.focused && f.preview.bs == bs && f.preview.focus {
		// プレビューのバッファでは、ノーマルモードの <Esc> でフォーカスを一覧へ戻す。ほかのキーは通常のキーである（FR-149、FR-71）。
		// "a の後の <Esc> は、通常のキーとして " と名前を捨てる。
		if insert || k != editcmd.Esc || regPending {
			return false, nil, nil
		}
		e.leavePreview(f)
		return true, nil, command.ErrBufferSwitched
	}
	if f != nil && f.focused && f.con != nil && f.con.out == bs {
		// 書き足すテキストと入力の行の組の出力（フォーカスを移したとき。FR-274）。
		done, held := e.consoleOutputKey(f, k, insert)
		switch {
		case !done:
			return false, held, nil
		case e.cur != bs:
			return true, nil, command.ErrBufferSwitched
		}
		return true, nil, f.takeKeyErr()
	}
	if f == nil || !f.focused || f.bs != bs {
		return false, nil, nil
	}
	done, held := e.floatKey(f, k, insert)
	if !done {
		return false, held, nil
	}
	// 再生中のファインダーの <CR>（finderreplay.go）は、閉じてバッファが替わっても、待ち（ErrQueryPending）か送れなかった誤りを返す。
	// 続きは、待ちが終わった後に keyReplayAnswered が替わった先のバッファで再生する。
	if err := f.takeKeyErr(); err != nil {
		return true, nil, err
	}
	if e.cur != bs {
		return true, nil, command.ErrBufferSwitched
	}
	return true, nil, nil
}

// takeKeyErr は、popupKey が残した操作の失敗（keyErr）を返して消す。
func (f *floatState) takeKeyErr() error {
	err := f.keyErr
	f.keyErr = nil
	return err
}

// floatKey は、フォーカスのあるポップアップ f で、キー k をポップアップの操作として扱えれば扱い、true を返す。
// popupKeys の列の途中で当たらなかったら、預かっていたキーを 2 つ目の戻り値で返す（popupKey）。
// State がノーマルモードでキーの列の途中でないときか、インサートモードのときに呼ばれる（popupStateKey）。
//
//   - contributes.popupKeys のキー（拡張機能のポップアップの、ノーマルモード）: 持ち主へ view/key を送る（FR-69）
//   - ノーマルモードの <Esc>: ポップアップを閉じる（FR-68）
//   - ヘルプとキーの一覧（closeOnQ）のノーマルモードの q: <Esc> と同じく閉じる（FR-457）。マクロを記録している間は扱わず、
//     今までどおり記録を終える。このため、記録したマクロの中に閉じる q は入らない。q を含む列をレジスターへ書いて再生したときは、
//     打ったときと同じく閉じ、残りを閉じた先で続ける。fq や "q や 3q の q は、State がキーの列の途中なのでここへ来ない
//     （ヘルプでは 3 を helpKey が預かり、続く q と一緒に State へ返す）
//   - ヘルプのノーマルモードの <CR>、<C-]>、<C-o>、<C-i>、<Tab>、<S-Tab> と、その前の回数: ヘルプの中の移動（helpKey。FR-460）
//   - 一覧と木のノーマルモードの <CR>: カーソルの行の項目を選ぶ。木で子を持つ項目なら開閉する
//   - 入力の行のノーマルモードかインサートモードの <CR>: 中身を選んだものとして知らせる
//   - 書き足すテキストと入力の行の組の入力の行の、ノーマルモードの <Up>、<Down>、k、j: 入力の履歴をたどる（consoleNormalKey。FR-471）
//
// req: FR-68, FR-457
func (e *Editor) floatKey(f *floatState, k editcmd.Key, insert bool) (bool, []editcmd.Key) {
	if _, ok := f.bs.state.PendingRegister(); ok {
		// "a の後は、popupKeys のキーだけを引く（FR-315）。<Esc>、<CR> などは通常のキーとして " と名前に続けて解釈する。
		if f.ext == "" {
			return false, nil
		}
		return e.popupKey(f, k, f.bs.state)
	}
	if f.kind == floatFinder && len(f.pending) == 0 && len(f.count) == 0 {
		if done := e.finderKey(f, k, insert); done {
			return true, nil
		}
	}
	if f.kind == floatConsole && len(f.pending) == 0 && len(f.count) == 0 {
		if done, held := e.consoleKey(f, k, insert); done || len(held) > 0 {
			return done, held
		}
	}
	if insert {
		if f.kind == floatInput && k == editcmd.Special(editcmd.CodeEnter) {
			e.selectFloat(f)
			return true, nil
		}
		if (f.kind == floatInput || f.kind == floatFinder) && e.inputLineKey(f, k) {
			return true, nil
		}
		// プレビューのスクロール（<S-Down> など。FR-159）。インサートモードの State は提供者へ振り分ける操作を実行しないので、ここで引く。
		return e.previewInsertKey(f, k), nil
	}
	if f.ext != "" {
		done, held := e.popupKey(f, k, f.bs.state)
		if done || len(held) > 0 {
			return done, held
		}
	}
	if f.help != nil {
		if done, held := e.helpKey(f, k); done || len(held) > 0 {
			return done, held
		}
	}
	switch {
	case k == editcmd.Esc && !f.pane:
		// ペインの部品は <Esc> で閉じない（端末多重化ソフトでペインを閉じるか、:q で閉じる。component.go）。
		e.closeFloat(true)
		return true, nil
	case k == editcmd.Rune('q') && f.closeOnQ && f.bs.state.Recording() == 0:
		e.closeFloat(true)
		return true, nil
	case k == editcmd.Special(editcmd.CodeEnter) && f.kind != floatText:
		e.selectFloat(f)
		return true, nil
	case f.kind == floatConsole:
		return e.consoleNormalKey(f, k), nil
	}
	return false, nil
}

// ファインダーの一覧のカーソルを動かすキー（fzf の既定の割り当てに合わせた。仮）。
var (
	finderNextKeys = editcmd.MustParseKeys("<C-n><C-j><Down>")
	finderPrevKeys = editcmd.MustParseKeys("<C-p><C-k><Up>")
)

// finderKey は、ファインダー f のキー k を、ノーマルモードとインサートモードのどちらでも次のとおりに扱い、扱ったら true を返す（FR-106）。
// キーを受けるのは入力の行のバッファで、一覧のカーソルはこのキーだけで動かす（入力の行の編集を妨げないため）。
//
//   - <C-n>、<C-j>、<Down>: 一覧の次の項目へ。<C-p>、<C-k>、<Up>: 前の項目へ（端で止まる）
//   - <CR>: 一覧のカーソルの項目を選ぶ（view/select）
//   - インサートモードの <Esc>: 閉じる（fzf と同じく 1 回で閉じる。ノーマルモードの <Esc> は floatKey が閉じる）
//
// req: FR-106
func (e *Editor) finderKey(f *floatState, k editcmd.Key, insert bool) bool {
	switch {
	case slices.Contains(finderNextKeys, k):
		e.moveFinderCursor(f, 1)
	case slices.Contains(finderPrevKeys, k):
		e.moveFinderCursor(f, -1)
	case k == editcmd.Special(editcmd.CodeEnter):
		// 一覧がまだ今の入力に答えていなければ（打ってすぐの <CR>、マクロの再生）、答えた一覧が届いてから選ぶ（finderUpdate）。
		// 届く前の一覧の項目を選ぶと、記録したときと違う項目を選ぶためである（PR #249 のレビューの必須 2）。
		e.notifyInputChange(f)
		replaying := f.ext != "" && f.bs.state.Replaying()
		if replaying {
			// 再生中は、選んで拡張機能が処理し終えるまで再生を止める（finderreplay.go。#676）。止めないと、続くキーが
			// 答えた一覧の届く前の入力の行に入るか、拡張機能が開く前の位置で働く。再生でなければ待たない。
			f.keyErr = e.startSelectReplay(f)
		}
		// 再生中は、今の入力に答えていても、拡張機能がまだ候補を足している途中の一覧なら（空でなくても）、足し終えるのを待つ。
		// 途中の一覧の項目を選ぶと、足し終えた後の並びと違う項目を選びうるためである（PR #694 の再レビューの推奨 2）。
		if f.listSeq < f.inputSeq || (replaying && f.listLoading) {
			f.pendingSelect = true
			break
		}
		e.selectFloat(f)
	case k == editcmd.Esc && insert:
		e.closeFloat(true)
	default:
		return false
	}
	return true
}

// inputLineKey は、ファインダーと 1 行の入力の部品 f の入力の行で、インサートモードの <C-w> と <C-u> に、前の単語と行の先頭までを
// 消す操作（insert.delete-prev-word、insert.delete-to-line-start）を実行し、true を返す。
// 本体のインサートモードには 2 つの操作の既定のキーが無いので、: のコマンドラインと同じキーを、入力の行には既定で持たせる。
// 設定の keymap のインサートモードにそのキーの割り当てがあれば扱わず、割り当てた操作を使わせる。
//
// req: FR-527
func (e *Editor) inputLineKey(f *floatState, k editcmd.Key) bool {
	var id string
	switch k {
	case consoleCtrlW:
		id = "insert.delete-prev-word"
	case consoleCtrlU:
		id = "insert.delete-to-line-start"
	default:
		return false
	}
	if _, bound := e.keymap.Lookup(input.MapInsert, []editcmd.Key{k}); bound {
		return false
	}
	f.bs.state.RunInsertAction(id)
	return true
}

// moveFinderCursor は、ファインダー f の一覧のカーソルを d 行動かす。一覧の範囲で止める。
func (e *Editor) moveFinderCursor(f *floatState, d int) {
	n := len(f.rows)
	if n == 0 {
		return
	}
	line := min(max(f.list.state.Cursor().Line+d, 0), n-1)
	f.list.state.SetCursor(buffer.Position{Line: line})
}

// floatItem は、一覧、木、ファインダーのポップアップ f のカーソルの行の項目の ID を返す。項目が無ければ空である。
func floatItem(f *floatState) string {
	src := f.bs
	if f.kind == floatFinder {
		src = f.list
	}
	if row := src.state.Cursor().Line; row < len(f.rows) {
		return f.rows[row].id
	}
	return ""
}

// popupKey は、拡張機能のポップアップ f で、k までのキーの列が持ち主の contributes.popupKeys のキーに当たれば view/key を送る（FR-69）。
// action が select のキーなら、view/key を送らずに <CR> と同じく選ぶ（selectFloat。FR-105）。
// キーの列の途中なら覚えて true を返す。当たらなければ、覚えていたキーを held で返す。State は held を通常のキーとして解釈してから
// k を解釈する（command.State.KeyHook。Vim のマッピングの途中で当たらなかったキーと同じ扱い。PR #242 の再レビューの必須）。
// このため、g で始まる popupKeys（gx）を宣言しても、gg は先頭へ移る。
//
// 切り替えの部品（FR-269）では、キーの列の途中でなければ、先に子の直に切り替えるキー（ext.ViewChild.Key）を引く（childKey）。
// children を並べた項目は、その子を出しているときだけ引き、切り替えの部品でない部品では引かない（FR-271）。
// action が子を切り替える操作（ext.PopupKeyChildNext など）のキーは、拡張機能を呼ばずに子を切り替える（切り替えの部品でなければ何もしない）。
// view/key の Child には、キーを打ったときに出していた子の ID を入れる。
// テキストの部品（切り替えの部品のテキストの子を含む）では、view/key の Cursor に、打った時点のカーソルの位置を元の Text の行で入れ、
// Seq に、その中身を置いた view/update の Seq を入れる（FR-412）。
// 子を切り替える action の項目がある部品では、回数の数字を預かり（floatState.count）、子を切り替える action のキーなら回数の数だけ進む。
// ほかのキーなら預かった数字を held で State へ返し、回数とキーを今までどおり本体の既定のキーとして解釈させる（子のキーも回数を読まない）。
//
// st は、キーを解釈している State である。st がレジスターの名前だけを待ち終えた後（"a。command.State.PendingRegister）なら、
// view/key を送る項目だけを引き、当たったら名前を st から受け取って view/key の Register に入れる（FR-315）。
// 子を直に切り替えるキー、回数、子を切り替える action、select の action は、名前を付けても引かずに held で State へ返す
// （"a の後の通常のキーとして解釈する）。名前が FR-50 で使えないものなら、view/key を送らずに E354 を出す（本体の y と同じ）。
//
// req: FR-69, FR-269, FR-271, FR-315, FR-412
func (e *Editor) popupKey(f *floatState, k editcmd.Key, st *command.State) (bool, []editcmd.Key) {
	_, regPending := st.PendingRegister()
	if !regPending && len(f.count) == 0 && e.childKey(f, k) {
		return true, nil
	}
	keys := e.popupKeys[f.ext]
	if len(keys) == 0 {
		return false, nil
	}
	if !regPending && len(f.pending) == 0 && isCountKey(k, len(f.count) > 0) && hasChildAction(keys, f.child) {
		// 回数（3<Tab> の 3）。State に渡すと、続くキーが KeyHook を通らずに本体の既定のキー（<Tab> のタブの移動）に落ちるので、
		// ここで預かる。続くキーが子を切り替える action なら回数の数だけ進み、そうでなければ回数を State へ返す（popupKeyCount）。
		f.count = append(f.count, k)
		return true, nil
	}
	seq := append(slices.Clone(f.pending), k)
	prefix := false
	for _, pk := range keys {
		if len(pk.children) > 0 && !slices.Contains(pk.children, f.child) {
			continue
		}
		if regPending && (pk.child != "" || pk.selects) {
			continue
		}
		switch {
		case slices.Equal(pk.keys, seq) && pk.child != "":
			// 子を切り替える action（DAP の <Tab> と <S-Tab>）。拡張機能を呼ばない。回数があれば、その数だけ進む（nvim-dap-view の count1）。
			n := popupKeyCount(f.count)
			f.pending, f.count = nil, nil
			e.moveChild(f, pk.child, n)
			return true, nil
		case slices.Equal(pk.keys, seq) && len(f.count) > 0:
			// 回数を付けたほかの popupKeys は、今までどおり、回数とキーを本体の既定のキーとして解釈させる（預かった回数を返す）。
			held := slices.Concat(f.count, f.pending)
			f.pending, f.count = nil, nil
			return false, held
		case slices.Equal(pk.keys, seq) && pk.selects:
			// action が select のキー（ファイラの l）は、<CR> と同じく選ぶか開閉する（ext.PopupKeySelect。FR-105）。
			f.pending = nil
			if f.kind == floatFinder {
				e.finderKey(f, editcmd.Special(editcmd.CodeEnter), false)
			} else {
				e.selectFloat(f)
			}
			return true, nil
		case slices.Equal(pk.keys, seq):
			f.pending = nil
			p := ext.ViewKeyParams{View: ext.ViewID(f.id), ID: pk.id, Child: f.child}
			if regPending {
				name := st.TakeRegister()
				if err := command.CheckRegister(name); err != nil {
					f.keyErr = err // popupStateKey が操作の失敗として State へ返す（マクロの再生も止まる）
					return true, nil
				}
				p.Register = string(name)
			}
			switch f.kind {
			case floatInput, floatConsole:
				p.Item = f.bs.buf.Line(0)
			case floatFinder:
				p.Item, p.Input = floatItem(f), f.bs.buf.Line(0)
			case floatText:
				// テキストの部品では、打った時点のカーソルの行と行の中のバイトを、元の Text の行で知らせ、その中身を置いた
				// view/update の Seq を添える（FR-412）。切り替えの部品の子なら、f.bs と f.seq は出している子のものである。
				// 分割したペインのキーも enterPane で f を出してから来るので、同じ位置を読む。
				// 元の Text に当たる行が無い（Markdown の部品で本体が置いた空の行など）なら、どちらも省く。
				p.Item = floatItem(f)
				c := f.bs.state.Cursor()
				if line, ok := f.textSourceLine(c.Line); ok {
					p.Cursor, p.Seq = &ext.Position{Line: line, Byte: c.Byte}, f.seq
				}
			case floatList, floatTree:
				p.Item = floatItem(f)
			}
			p.Origin = e.noteKeyOrigin()
			if pk.sync && st.Replaying() {
				// 再生中の Sync のキーは、応答を待ってから次のキーへ進む（keysync.go。FR-19、FR-315）。
				f.keyErr = e.sendKeyReplay(f, pk.id, p)
				return true, nil
			}
			e.notifyView(f, ext.MethodViewKey, p)
			return true, nil
		case hasKeyPrefix(pk.keys, seq):
			prefix = true
		}
	}
	if prefix {
		f.pending = seq
		return true, nil
	}
	held := slices.Concat(f.count, f.pending)
	f.pending, f.count = nil, nil
	return false, held
}

// isCountKey は、k がノーマルモードの回数の数字かを返す。started（既に回数の数字を預かっている）でなければ、0 は回数でない（行頭への移動）。
func isCountKey(k editcmd.Key, started bool) bool {
	if k.Code != editcmd.CodeRune || k.Mod != 0 || k.Rune < '0' || k.Rune > '9' {
		return false
	}
	return started || k.Rune != '0'
}

// popupKeyCount は、預かった回数の数字 count の値を返す。無ければ 1 である。
func popupKeyCount(count []editcmd.Key) int {
	n := 0
	for _, k := range count {
		n = min(n*10+int(k.Rune-'0'), 1_000_000)
	}
	return max(n, 1)
}

// hasChildAction は、popupKeys の項目 keys に、子 child で効く、子を切り替える action の項目があるかを返す。
// 回数を預かる（popupKey）のは、この項目がある部品の中だけにし、ほかの部品では回数を今までどおり State に渡す。
func hasChildAction(keys []popupKeyBinding, child string) bool {
	return slices.ContainsFunc(keys, func(pk popupKeyBinding) bool {
		return pk.child != "" && (len(pk.children) == 0 || slices.Contains(pk.children, child))
	})
}

// popupKeyBinding は、contributes.popupKeys の 1 項目を、キーの列にしたものである。
type popupKeyBinding struct {
	keys []editcmd.Key
	id   string
	// selects は、action が select（ext.PopupKeySelect）で、view/key の代わりに <CR> と同じく選ぶことを表す。
	selects bool
	// child は、action が子を切り替える操作（ext.PopupKeyChildNext など）のときの向き（next、prev、first、last）である。
	// 空なら子を切り替える操作でない（moveChild）。
	child string
	// children は、キーを効かせる切り替えの部品の子の ID の列（ext.Contribution.Children）である。空なら、どの部品でも効く（FR-271）。
	children []string
	// sync は、マクロとドットリピートの再生中に view/key の代わりに view/keySync を送り、応答を待つことを表す
	// （ext.Contribution.Sync。FR-19、FR-315。keysync.go）。
	sync bool
}

// loadPopupKeys は、拡張機能の宣言ファイルの contributes.popupKeys を、拡張機能ごとのキーの列の表にする（FR-69）。
// キーの表記の誤りは、その項目を捨てて誤りを返す。
func loadPopupKeys(specs []exthost.Spec, leader []editcmd.Key) (map[string][]popupKeyBinding, []error) {
	out := map[string][]popupKeyBinding{}
	var errs []error
	for _, s := range specs {
		m := s.Manifest
		for _, c := range m.Contributes.PopupKeys {
			ks, err := editcmd.ParseKeysLeader(c.Keys, leader)
			if err == nil && len(ks) == 0 {
				err = errors.New("empty key sequence")
			}
			if err != nil {
				errs = append(errs, fmt.Errorf("拡張機能 %s の popupKeys の %s のキー %q を読めない: %w", m.ID, c.ID, c.Keys, err))
				continue
			}
			b := popupKeyBinding{keys: ks, id: c.ID, selects: c.Action == ext.PopupKeySelect, children: c.Children, sync: c.Sync && c.Action == ""}
			if how, ok := strings.CutPrefix(string(c.Action), input.ViewChildPrefix); ok && c.Action.Known() {
				b.child = how
			}
			out[m.ID] = append(out[m.ID], b)
		}
	}
	return out, errs
}

// selectFloat は、ポップアップ f のカーソルの行の項目を選ぶ。木で子を持つ項目なら開閉する。
// 本体の一覧なら onSelect を呼び、拡張機能のポップアップなら view/select を送る。入力の行は中身を送る。
func (e *Editor) selectFloat(f *floatState) {
	defer e.typedBy(nil)() // 選んだ後のキーは、選んだものに向けたものなので、窓をやめて閉じたとはみなさない（closedByUser）
	if f.kind == floatConsole {
		e.submitConsole(f)
		return
	}
	if f.kind == floatInput {
		e.notifyView(f, ext.MethodViewSelect, ext.ViewSelectParams{View: ext.ViewID(f.id), Item: f.bs.buf.Line(0), Child: f.child})
		return
	}
	if f.kind == floatFinder {
		// 一覧が空でも送る（Item は空）。入力の中身で何かをする拡張機能（入力をそのまま検索に使うなど）のためである。
		p := ext.ViewSelectParams{View: ext.ViewID(f.id), Item: floatItem(f), Input: f.bs.buf.Line(0), Selection: e.selectionFor(f)}
		if w := e.selectWaitOf(f); w != nil {
			// 再生中の <CR>（finderKey）。view/selectSync を送り、応答を待ってから再生を続ける（finderreplay.go。#676）。
			e.sendSelectReplay(w, f, p)
			return
		}
		e.notifyView(f, ext.MethodViewSelect, p)
		e.closeSelected(f)
		return
	}
	row := f.bs.state.Cursor().Line
	if row >= len(f.rows) {
		return
	}
	r := f.rows[row]
	if f.kind == floatTree && r.parent {
		// 開閉は本体が持ち、拡張機能へ view/expand で知らせる。子を後から読む項目（HasChildren）は、拡張機能が子を view/update で送る。
		open := !f.expanded[r.id]
		f.expanded[r.id] = open
		e.drawFloatContent(f, ext.ViewComponent{Kind: ext.ViewTree, Items: f.tree})
		e.notifyView(f, ext.MethodViewExpand, ext.ViewExpandParams{View: ext.ViewID(f.id), Item: r.id, Expanded: open, Child: f.child})
		return
	}
	if f.onSelect != nil {
		f.landed = true
		f.onSelect(row)
		return
	}
	p := ext.ViewSelectParams{View: ext.ViewID(f.id), Item: r.id, Selection: e.selectionFor(f), Child: f.child}
	if f.ext != "" && !f.replyPending && f.bs.state.Replaying() {
		// 再生中は、ファインダーと同じく view/selectSync を送り、応答を待ってから再生を続ける（finderreplay.go。#697）。
		f.keyErr = e.startSelectReplay(f)
		e.sendSelectReplay(e.view.replay, f, p)
	} else {
		e.notifyView(f, ext.MethodViewSelect, p)
		e.closeSelected(f)
	}
	if f.ext != "" {
		// 選んだ後に拡張機能が問いを続ける（DAP の構成の一覧の後の inputs）ときに、先打ちのキーを次の問いへ回す（inputask.go。#420）。
		e.startAskGap(f.ext)
	}
}

// closeSelected は、項目を選んだ（view/select を送った）後に、pane/open の CloseOnSelect で中央のポップアップに出した f を閉じる（FR-147）。
// 分割したペインと、CloseOnSelect の無いものは閉じない。閉じるのは選んだキーの処理の中なので、再生でも選んだ後のキーは元の client のタブで続く
// （popupStateKey の command.ErrBufferSwitched）。
// 閉じたことは view/closed で知らせるが、選んだ選択への editor/execute の許し（grantExecute）は残す。
// 拡張機能が選んだ項目への応答として、閉じた後に editor/execute を送れるようにするためである（利用者か本体が閉じたときの revokeExecute の例外）。
//
// req: FR-147
func (e *Editor) closeSelected(f *floatState) {
	if !f.closeOnSelect || f.pane || e.float != f {
		return
	}
	g, granted := e.execGrants.byExt[f.ext]
	e.closeFloat(true)
	if granted {
		e.execGrants.byExt[f.ext] = g
	}
}

// selectionFor は、拡張機能のポップアップ f で利用者が一覧か木かファインダーの項目を選んだときに、view/select に付ける選択の番号を返す。
// 拡張機能は、この番号を付けた editor/execute を 1 回だけ送れる（grantExecute）。本体のポップアップでは 0 である。
func (e *Editor) selectionFor(f *floatState) uint64 {
	if f.ext == "" {
		return 0
	}
	n := e.grantExecute(f.ext)
	g := e.execGrants.byExt[f.ext]
	g.helpBack = f.helpBack
	e.execGrants.byExt[f.ext] = g
	return n
}

// notifyView は、拡張機能のポップアップ f の持ち主へ通知を送る。持ち主がいなければ送らない。
// 書き足すテキストと入力の行の組の入力の送信（view/select）は、項目を選んだことに数えない（noteViewClient の viewActSelect にしない）。
// 送った後もペインで打ち続けるので、続く editor/open（DAP の止まった位置など）で端末多重化ソフトのフォーカスをペインから出さないためである。
// popupKeys のキー（view/key）は viewActKey にし、続く editor/open が LeavePane を付けたときだけフォーカスを出す（FR-413）。
func (e *Editor) notifyView(f *floatState, method string, params any) {
	if f.ext == "" {
		return
	}
	act := viewActOther
	switch {
	case method == ext.MethodViewSelect && f.kind != floatConsole:
		act = viewActSelect
	case method == ext.MethodViewKey:
		act = viewActKey
	}
	if method == ext.MethodViewExpand || method == ext.MethodViewSelect {
		// フォーカスを戻す印（act）には数えない開閉と入力の送信も、利用者の操作である。
		e.noteActed(f)
	}
	e.noteViewClient(f, act)
	e.sendViewNotify(f, method, params)
}

// heldNotify は、Wait の pane/open の応答の前に溜めた、部品についての知らせ 1 つである（floatState.held）。
type heldNotify struct {
	method string
	params any
}

// sendViewNotify は、部品 f の持ち主の拡張機能へ知らせを送る。Wait の pane/open の応答をまだ返していなければ（floatState.replyPending）、
// 送らずに溜める（#575）。溜めたものは flushViewNotify が応答の直後に送る。
//
// req: FR-392
func (e *Editor) sendViewNotify(f *floatState, method string, params any) {
	if f.replyPending {
		f.held = append(f.held, heldNotify{method: method, params: params})
		return
	}
	if err := e.host.Notify(f.ext, method, params); err != nil {
		e.log.Warn("部品の知らせを送れない", "extension", f.ext, "method", method, "err", err)
	}
}

// flushViewNotify は、Wait の pane/open の応答を返した後に呼び、溜めた知らせを溜めた順に送る（#575）。
// 応答と知らせは同じ接続で送るので、接続の上では応答が先に届く（拡張機能の中で ID を覚える順は、ext/server の OpenPaneThen が保つ）。
//
// req: FR-392
func (e *Editor) flushViewNotify(f *floatState) {
	f.replyPending = false
	held := f.held
	f.held = nil
	for _, n := range held {
		e.sendViewNotify(f, n.method, n.params)
	}
}

// afterFloatKey は、キーを処理した後に、入力の行（ファインダーの入力の行を含む）の中身が変わっていれば、
// 番号（floatState.inputSeq）を 1 つ進めて input/change で知らせる（FR-72、FR-106）。
// ファインダーの一覧は後から view/update で届くので、ここでは待たない（FR-17 の期限の対象にしない）。
// 見出しで分けたキーの一覧では、移った先の見出しを窓に入れる（revealHeading）。
//
// req: FR-106
func (e *Editor) afterFloatKey() {
	f := e.float
	if f != nil && f.grouped && f.focused {
		e.revealHeading(f)
		return
	}
	if f == nil || (f.kind != floatInput && f.kind != floatFinder && f.kind != floatConsole) || !slices.Contains(e.bufs, f.bs) {
		return
	}
	if f.con != nil && f.bs.buf.LineCount() > 1 {
		// 書き足すテキストと入力の行の組は、2 行目から後ろを捨てずに、行の間を空白にした 1 行へ戻す（console.go。PR #415 のレビューの必須 1）。
		e.joinConsoleInput(f)
	}
	if f.bs.buf.LineCount() > 1 {
		// 入力の行は 1 行だけにする（o や行単位の p で増えた行を捨てる。PR #242 のレビューの推奨 3）。
		// カーソルは 1 行目の末尾に置く（o の後に打った文字は、1 行目の末尾に入る）。
		e.reload(f.bs, buffer.New(f.bs.buf.Line(0)))
		f.bs.state.SetCursor(buffer.Position{Byte: len(f.bs.buf.Line(0))})
		e.message = infoMessage("入力の行は 1 行だけです")
	}
	e.notifyInputChange(f)
	if f.kind == floatConsole {
		// 補完を引き受けた組は、中身が変わっていれば候補を問い合わせる（consolecomplete.go。FR-297）。
		e.completeAfterKey(f)
		// 書き足すテキストと入力の行の組の入力の行は、保存するものではないので、未保存の変更として数えない。
		// 数えると、ペインを閉じる :q が E37 で断られ、ステータス行に [+] が出続ける（#413 の画面の確認で見つけた）。
		f.bs.buf.MarkSaved()
	}
}

// notifyInputChange は、入力の行の中身が最後に知らせたものから変わっていれば、番号を進めて input/change で知らせる。
func (e *Editor) notifyInputChange(f *floatState) {
	if text := f.bs.buf.Line(0); text != f.input {
		f.input = text
		f.inputSeq++
		e.notifyView(f, ext.MethodInputChange, ext.InputChangeParams{View: ext.ViewID(f.id), Text: text, Seq: f.inputSeq, Child: f.child})
	}
}

// itemIcons は、一覧と木の項目のアイコンの決め方である（FR-152）。
type itemIcons struct {
	// lookup は、項目が指すファイル f（open は、木で子を開いたディレクトリであること）のアイコンの文字列と、その色の名前を返す。
	// アイコンが決まらなければ ok が false である。
	lookup func(f *ext.ViewFile, open bool) (text, style string, ok bool)
	// width は、アイコンの列の幅（表のアイコンの表示幅の最大。ui.Icons.Width）である。
	// どのアイコンも、この幅に足りない分を空白で埋めてから区切りの空白 1 つを置くので、表示の文字列はどの行でも同じ列から始まる。
	width int
	// column は、アイコンの列を置くことである。部品の項目のどれかがファイルを指すとき（floatState.iconColumn）に true にする。
	column bool
}

// itemIcons は、一覧と木の項目のアイコンの決め方を返す（FR-152）。設定の icons.show が false なら nil を返す。
// column は、アイコンの列を置くか（floatState.iconColumn）である。
// ファイルの種類は、バッファを開くときと同じ対応表（既定の対応に設定の fileTypes を重ねたもの）で、項目のパスから決める。
// 項目の指すファイルを開いたバッファの filetype（:set filetype= で変えたもの）は見ない（項目はパスだけを持つため）。
// 1 行目の shebang からの判定（FR-406）もしない。判定のために、一覧の項目の数だけファイルを読むことになるためである。
//
// req: FR-152
func (e *Editor) itemIcons(column bool) *itemIcons {
	if !e.options.Get(option.IconsShow).Bool() {
		return nil
	}
	return &itemIcons{
		lookup: func(f *ext.ViewFile, open bool) (string, string, bool) {
			ft := ""
			if !f.Dir {
				ft = e.fileTypeByName(f.Path)
			}
			name, icon, ok := e.icons.Lookup(ft, f.Dir, open)
			if !ok {
				return "", "", false
			}
			return icon.Text, ui.IconStyle(name), true
		},
		width:  e.icons.Width(),
		column: column,
	}
}

// iconColumnFor は、部品 f のアイコンの列を置くかを、新しい項目 items で決め直して返す。
// 一度でもファイルを指す項目が来た部品は、その後の項目にファイルを指すものが無くても列を置き続ける
// （ファインダーで絞り込んだ結果がファイルでないバッファのタブだけになっても、表示の文字列の列が動かないため。PR #305 のレビューの推奨 1）。
func (f *floatState) iconColumnFor(items []ext.ViewItem) bool {
	f.iconColumn = f.iconColumn || hasItemFile(items)
	return f.iconColumn
}

// hasItemFile は、items（木の子を含む）のどれかがファイルを指す（ext.ViewItem.File を持つ）かを返す。
func hasItemFile(items []ext.ViewItem) bool {
	for _, it := range items {
		if it.File != nil || hasItemFile(it.Children) {
			return true
		}
	}
	return false
}

// floatLines は、部品 c をバッファの中身にした行と、一覧と木の行ごとの項目と、色を付ける範囲を返す。
// 木は、開いた項目の子を 2 列ずつ字下げし、子を持つ項目の前に開閉の印（▸ と ▾）を置く。
//
// icons が nil でなく、その column が true なら、表示の文字列の前（木では開閉の印の後）にアイコンの列を置く（FR-152）。
// ファイルを指す項目（ext.ViewItem.File）にはアイコンを置き、アイコンの文字に icons が返す色の名前の色を付ける。
// アイコンの列は icons.width の幅と区切りの空白 1 つで、アイコンの表示幅が足りない分は空白で埋める。
// ファイルを指さない項目（ファイルでないバッファのタブなど）には、列の全部を空白で置く。
// どの行も表示の文字列が同じ列から始まる。項目の Highlights は、置いた列の分だけ後ろへずらす。
// column が false の部品（キー、コマンド、レジスターの一覧）には、何も置かない。
//
// req: FR-152
func floatLines(c ext.ViewComponent, expanded map[string]bool, icons *itemIcons) (lines []string, rows []floatRow, decs []ext.Decoration) {
	switch c.Kind {
	case ext.ViewText:
		if c.Format == ext.PopupMarkdown {
			lines, decs, _ = markdownLines(c.Text, c.Highlights)
			return lines, nil, decs
		}
		// 行は Vim と同じく数え、末尾の改行は 1 つだけを除く（"a\n\n" は "a" と空の行の 2 行）。view/append で書き足した中身を
		// 拡張機能の写し（TextLog）から開き直したときに、末尾の空の行まで同じ行にするためである（ext.SplitViewText）。
		text, _ := ext.SplitViewText(c.Text)
		return text, nil, c.Highlights
	case ext.ViewConsole:
		// 書き足すテキストと入力の行の組の出力の行（FR-274）。テキストと同じく数える。
		text, _ := ext.SplitViewText(c.Text)
		return text, nil, c.Highlights
	case ext.ViewInput:
		return []string{c.Text}, nil, nil
	case ext.ViewSwitcher:
		// 切り替えの部品は子ごとの中身を作る（switcher.go）ので、ここへは来ない。
		return []string{""}, nil, nil
	case ext.ViewList, ext.ViewTree, ext.ViewFinder:
	}
	if icons != nil && !icons.column {
		icons = nil
	}
	var walk func(items []ext.ViewItem, depth int)
	walk = func(items []ext.ViewItem, depth int) {
		for _, it := range items {
			prefix := ""
			if c.Kind == ext.ViewTree {
				mark := "  "
				if len(it.Children) > 0 || it.HasChildren {
					mark = "▸ "
					if expanded[it.ID] {
						mark = "▾ "
					}
				}
				prefix = strings.Repeat("  ", depth) + mark
			}
			line := len(lines)
			if icons != nil {
				text, style, ok := "", "", false
				if it.File != nil {
					// 開いたディレクトリのアイコンは、木で子を開いた項目にだけ使う。
					text, style, ok = icons.lookup(it.File, c.Kind == ext.ViewTree && expanded[it.ID])
				}
				if ok {
					decs = append(decs, ext.Decoration{
						Range: ext.Range{
							Start: ext.Position{Line: line, Byte: len(prefix)},
							End:   ext.Position{Line: line, Byte: len(prefix) + len(text)},
						},
						Style: style,
					})
				} else {
					text = ""
				}
				// アイコンの表示幅を測り、列の幅に足りない分と区切りの 1 列を空白で埋める。
				fill := max(icons.width-ui.StringWidth(text, ui.DefaultTabStop), 0) + 1
				prefix += text + strings.Repeat(" ", fill)
			}
			lines = append(lines, prefix+it.Label)
			rows = append(rows, floatRow{id: it.ID, parent: len(it.Children) > 0 || it.HasChildren, preview: it.Preview})
			for _, s := range it.Highlights {
				decs = append(decs, ext.Decoration{
					Range: ext.Range{
						Start: ext.Position{Line: line, Byte: len(prefix) + s.Start},
						End:   ext.Position{Line: line, Byte: len(prefix) + s.End},
					},
					Style: s.Style,
				})
			}
			if c.Kind == ext.ViewTree && expanded[it.ID] {
				walk(it.Children, depth+1)
			}
		}
	}
	walk(c.Items, 0)
	if len(lines) == 0 {
		lines = []string{""}
	}
	return lines, rows, decs
}

// markdownLines は、Markdown の本文 text からコードの囲みの行を除いた行（除く行の規則は ui.MarkdownText と同じ）と、
// 色を付ける範囲 decs を除いた後の行の位置へずらしたものを返す（ext.ViewComponent.Highlights の契約。PR #242 のレビューの必須 3）。
// ui.MarkdownText と違い、エスケープと文字参照は解かない。decs が元の本文のバイトの位置を指すので、文字を除くと色がずれる（#748）。
// 始まりか終わりが除いた行にある範囲は捨てる。
// from は、除いた後の行ごとの元の行の番号である（view/key の Cursor を元の行へ戻す。FR-412）。囲みの行しか無く、本体が空の行を
// 1 つ置いたときは、その行の値を -1（元の行が無い）にする。
func markdownLines(text string, decs []ext.Decoration) (lines []string, out []ext.Decoration, from []int) {
	src := strings.Split(strings.TrimRight(text, "\n"), "\n")
	to := make([]int, len(src)) // 元の行から、除いた後の行への対応。除いた行は -1
	for i, l := range src {
		t := strings.TrimLeft(l, " ")
		if len(l)-len(t) <= 3 && (strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~")) {
			to[i] = -1
			continue
		}
		to[i] = len(lines)
		lines = append(lines, l)
		from = append(from, i)
	}
	if len(lines) == 0 {
		lines, from = []string{""}, []int{-1}
	}
	for _, d := range decs {
		s, e := d.Range.Start.Line, d.Range.End.Line
		if s < 0 || e < 0 || s >= len(src) || e >= len(src) || to[s] < 0 || to[e] < 0 {
			continue
		}
		d.Range.Start.Line, d.Range.End.Line = to[s], to[e]
		out = append(out, d)
	}
	return lines, out, from
}

// textLineMap は、テキストの部品 c のバッファの行ごとの、元の Text の行の番号を返す（view/key の Cursor。FR-412）。
// バッファの行と Text の行が同じ（Markdown でない）なら nil を返す。Markdown の部品は、コードの囲みの行を除くので対応が要る。
func textLineMap(c ext.ViewComponent) []int {
	if c.Kind != ext.ViewText || c.Format != ext.PopupMarkdown {
		return nil
	}
	_, _, from := markdownLines(c.Text, nil)
	return from
}

// textSourceLine は、テキストの部品の中身 f のバッファの行 line に当たる、元の Text の行の番号を返す（FR-412）。
// 当たる行が無い（Markdown の部品で本体が置いた空の行、Markdown の部品へ書き足した行）なら false を返す。
func (f *floatContent) textSourceLine(line int) (int, bool) {
	if f.textLines == nil {
		return line, true
	}
	if line < 0 || line >= len(f.textLines) || f.textLines[line] < 0 {
		return 0, false
	}
	return f.textLines[line], true
}

// initExpanded は、木の項目の開閉の状態を m に入れる。ext.ViewItem.Expanded を書いた項目はそれに従い、
// 省いた項目は、前の状態 prev に同じ ID があればその状態を保ち、無ければ閉じる
// （view/update で送り直しても利用者が開閉した項目を保ち、拡張機能からも開ける。PR #242 のレビューの必須 2 と再レビューの推奨 1）。
func initExpanded(items []ext.ViewItem, prev, m map[string]bool) {
	for _, it := range items {
		switch {
		case it.Expanded != nil:
			m[it.ID] = *it.Expanded
		default:
			m[it.ID] = prev[it.ID]
		}
		initExpanded(it.Children, prev, m)
	}
}

// floatBufferText は、部品の行 lines をバッファの中身にするテキスト（buffer.New に渡すもの）を返す。
// buffer.New は末尾の改行を 1 つ行に数えないので、最後の行が空の行（2 行以上のとき）なら改行を 1 つ足し、空の行を残す
// （テキストの部品の "a\n\n" を "a" と空の行の 2 行で出す。view/append。FR-272）。
func floatBufferText(lines []string) string {
	s := strings.Join(lines, "\n")
	if n := len(lines); n > 1 && lines[n-1] == "" {
		s += "\n"
	}
	return s
}

// setFloatContent は、ポップアップ f のバッファの中身を部品 c にする。
// 一覧と木では、カーソルのあった項目の ID が c にもあればその行へカーソルを置き、無ければ行の番号を行数に収まる範囲で保つ。
// 木の開閉の状態は、前の木にあった ID の項目はそのまま保ち、新しい ID の項目は c の Expanded にする（PR #242 のレビューの必須 2）。
// テキストでは、カーソルが最後の行にあれば新しい中身の最後の行へ置く（末尾を追う）。
// 中身を替えるのは、編集の禁止の判定を通らない読み直しの入り口で行う（基本設計 4.6 の「ファイルでないバッファの中身の更新」）。
func (e *Editor) setFloatContent(f *floatState, c ext.ViewComponent) {
	if f.kind == floatConsole {
		e.setConsoleContent(f, c)
		return
	}
	f.hasPreview = c.HasPreview()
	if c.Kind == ext.ViewTree {
		f.tree = c.Items
		m := map[string]bool{}
		initExpanded(c.Items, f.expanded, m)
		f.expanded = m
	}
	e.drawFloatContent(f, c)
}

// drawFloatContent は、setFloatContent の、木の開閉の状態（f.expanded）を c から決め直さない形である。
// 利用者が木の項目を開閉した後に、今の開閉の状態で行を作り直すのに使う（selectFloat）。
// c の Expanded を読み直すと、前の view/update で拡張機能が書いた Expanded で、利用者の開閉を戻してしまうためである（#286 で見つかった）。
func (e *Editor) drawFloatContent(f *floatState, c ext.ViewComponent) {
	cursor := f.bs.state.Cursor()
	curID := ""
	if cursor.Line < len(f.rows) {
		curID = f.rows[cursor.Line].id
	}
	// テキストで、カーソルが最後の行にあれば（末尾を見ていれば）、書き足した後も最後の行へ置き、表示が末尾を追うようにする
	// （デバッグ対象の出力と ACP の返答のペイン。FR-108、FR-111。PR #248 のレビューの推奨 2）。
	// ext.ViewComponent.Tail なら、カーソルの位置に依らず最後の行へ置く（写しの付け替え。FR-272）。
	follow := f.kind == floatText && (cursor.Line >= f.bs.buf.LineCount()-1 || c.Tail)
	lines, rows, decs := floatLines(c, f.expanded, e.itemIcons(f.iconColumnFor(c.Items)))
	f.rows = rows
	e.reload(f.bs, buffer.New(floatBufferText(lines)))
	line := min(cursor.Line, f.bs.buf.LineCount()-1)
	if follow {
		line = f.bs.buf.LineCount() - 1
	}
	if i := slices.IndexFunc(rows, func(r floatRow) bool { return r.id == curID }); curID != "" && i >= 0 {
		// 一覧と木では、カーソルのあった項目の行へカーソルを置く（行が増減しても同じ項目を指す）。
		line = i
	}
	if i := cursorRow(c, rows); i >= 0 {
		// 拡張機能がカーソルを置く項目を指定した（ext.ViewComponent.Cursor。ファイラの今のファイル、h の親）。
		line = i
	}
	f.bs.state.SetCursor(buffer.Position{Line: line, Byte: min(cursor.Byte, len(f.bs.buf.Line(line)))})
	if c.Kind == ext.ViewInput {
		f.input = c.Text
	}
	if c.Kind == ext.ViewText {
		f.textEOL = strings.HasSuffix(c.Text, "\n")
		f.textLines = textLineMap(c)
	}
	f.decsOwned, f.followHeld = false, false
	e.setPopupDecorations(f.bs, decs)
}

// setPopupDecorations は、ポップアップのバッファ bs の色を付ける範囲を decs にする。
func (e *Editor) setPopupDecorations(bs *bufferState, decs []ext.Decoration) {
	e.setDecorations(popupDecorationOwner, ext.DecorationSetParams{Buffer: bs.id, Version: ext.Version(bs.buf.Version()), Decorations: decs})
}

// newComponentFloat は、部品 c を中身にしたポップアップを作る。ext は持ち主の拡張機能の ID（本体の部品なら空）である。
// 開くのは呼び出し側が openFloat で行う。
func (e *Editor) newComponentFloat(c ext.ViewComponent, extID string) *floatState {
	f := &floatState{floatContent: &floatContent{hasPreview: c.HasPreview()}, ext: extID, title: c.Title, scratch: true}
	switch c.Kind {
	case ext.ViewList:
		f.kind = floatList
	case ext.ViewTree:
		f.kind = floatTree
		f.expanded = map[string]bool{}
		initExpanded(c.Items, nil, f.expanded)
		f.tree = c.Items
	case ext.ViewInput:
		f.kind = floatInput
		f.input = c.Text
	case ext.ViewFinder:
		return e.newFinderFloat(c, extID)
	case ext.ViewConsole:
		return e.newConsoleFloat(c, extID)
	case ext.ViewSwitcher:
		return e.newSwitcherFloat(c, extID)
	case ext.ViewText:
		f.textEOL = strings.HasSuffix(c.Text, "\n")
		f.textLines = textLineMap(c)
	}
	lines, rows, decs := floatLines(c, f.expanded, e.itemIcons(f.iconColumnFor(c.Items)))
	f.rows = rows
	title := c.Title
	if title == "" {
		title = "[ポップアップ]"
	}
	f.bs = e.newPopupBuffer(title, floatBufferText(lines), "", f.kind != floatInput)
	if len(decs) > 0 {
		e.setPopupDecorations(f.bs, decs)
	}
	if f.kind == floatInput {
		f.bs.state.SetCursor(buffer.Position{Byte: len(c.Text)})
	}
	if i := cursorRow(c, rows); i >= 0 {
		f.bs.state.SetCursor(buffer.Position{Line: i})
	}
	if c.Kind == ext.ViewText && c.Tail {
		// 末尾から見せて追従させて始める（写しから開き直した出力。FR-272、FR-273）。
		// req: FR-273
		f.bs.state.SetCursor(buffer.Position{Line: f.bs.buf.LineCount() - 1})
	}
	return f
}

// cursorRow は、一覧と木の部品 c の Cursor（ext.ViewComponent.Cursor）の項目の行の番号を rows から返す。
// 一覧と木でないか、Cursor が空か、その項目が rows に無い（閉じた木の項目の子にある）なら -1 を返す。
func cursorRow(c ext.ViewComponent, rows []floatRow) int {
	if c.Cursor == "" || (c.Kind != ext.ViewList && c.Kind != ext.ViewTree) {
		return -1
	}
	return slices.IndexFunc(rows, func(r floatRow) bool { return r.id == c.Cursor })
}

// finderBufferName は、ファインダーの入力の行と一覧のバッファの名前である（仮）。
const finderBufferName = "[ファインダー]"

// newFinderFloat は、ファインダーの部品 c（ext.ViewFinder）を中身にしたポップアップを作る（FR-106）。
// 入力の行のバッファ（bs。編集できる）と一覧のバッファ（list。編集を禁止したファイルでないバッファ）の 2 つを作る。
// キーを受けるのは入力の行で、一覧のカーソルは finderKey が動かす。置き場所は常に中央で、開いた時点でフォーカスを入れる（popupOpenRequest）。
func (e *Editor) newFinderFloat(c ext.ViewComponent, extID string) *floatState {
	f := &floatState{floatContent: &floatContent{kind: floatFinder, input: c.Text, hasPreview: c.HasPreview()}, ext: extID, title: c.Title, scratch: true}
	// バッファの名前（ステータス行に出る）は、件数を含みうる見出しにせず、決まった名前にする（見出しは view/update で変わるため。
	// PR #249 のレビューの推奨 7）。
	f.bs = e.newPopupBuffer(finderBufferName, c.Text, "", false)
	f.bs.state.SetCursor(buffer.Position{Byte: len(c.Text)})
	f.list = e.newPopupBuffer(finderBufferName, "", "", true)
	e.setFinderList(f, c.Items, true)
	return f
}

// setFinderList は、ファインダー f の一覧を items にする。top なら一覧のカーソルを先頭の項目へ置き、
// そうでなければカーソルのあった項目の ID が items にもあればその行へ、無ければ行の番号を行数に収まる範囲で保つ。
func (e *Editor) setFinderList(f *floatState, items []ext.ViewItem, top bool) {
	curID := floatItem(f)
	line := f.list.state.Cursor().Line
	lines, rows, decs := floatLines(ext.ViewComponent{Kind: ext.ViewFinder, Items: items}, nil, e.itemIcons(f.iconColumnFor(items)))
	f.rows = rows
	e.reload(f.list, buffer.New(strings.Join(lines, "\n")))
	switch {
	case top:
		line = 0
	case curID != "":
		if i := slices.IndexFunc(rows, func(r floatRow) bool { return r.id == curID }); i >= 0 {
			line = i
		}
	}
	f.list.state.SetCursor(buffer.Position{Line: min(line, max(len(rows)-1, 0))})
	e.setPopupDecorations(f.list, decs)
}

// finderUpdate は、ファインダー f への view/update を処理する（FR-106）。
// p.Seq が最後に送った input/change の番号より小さければ、古い入力への一覧なので捨てる（基本設計 6.9）。
// 前の一覧より新しい入力への一覧なら一覧のカーソルを先頭へ置き、同じ入力への一覧（候補を読みながらの送り直し）なら項目の ID で保つ。
// 入力の行の中身は替えない（利用者が打ち続けているため）。
//
// req: FR-106
func (e *Editor) finderUpdate(f *floatState, p ext.ViewUpdateParams) {
	if p.Seq < f.inputSeq {
		return
	}
	top := p.Seq > f.listSeq
	f.listSeq = p.Seq
	if p.Component.Title != "" {
		f.title = p.Component.Title
	}
	f.hasPreview = p.Component.HasPreview()
	e.setFinderList(f, p.Component.Items, top)
	f.listLoading = p.Loading
	// 空の一覧では選ばずに待ち続ける。拡張機能が候補を読みながら同じ番号の一覧を送り直す（ファイルの読み込み中）ので、
	// 読み終える前の空の一覧で選ぶと、記録したときと違って何も選ばないためである。
	// ただし再生中の <CR>（finderreplay.go）は、拡張機能が足し終えた（Loading が偽の）一覧で選び、空なら空の項目で選ぶ。
	// 記録のときの空の一覧の <CR> と同じく、閉じるかどうかは拡張機能が決める（#676）。足している途中の一覧では、空でなくても選ばない。
	ready := len(f.rows) > 0
	if e.selectWaitOf(f) != nil {
		ready = !f.listLoading
	}
	if f.pendingSelect && f.listSeq >= f.inputSeq && ready {
		f.pendingSelect = false
		e.selectFloat(f)
	}
}

// popupOpenRequest は、拡張機能の popup/open を処理する（FR-68、FR-72、FR-115）。
// その拡張機能へ最後に問い合わせを始めた client（呼び出し側が読み込む。windowClient）の画面に出し、ポップアップの番号を応答する。
// w は、このポップアップを窓として頼んだ待ち（askedWindow）である。無ければ nil。
//
// req: FR-72, FR-501
func (e *Editor) popupOpenRequest(ev *exthost.PopupOpenRequest, w *windowWait) {
	p := ev.Params
	if e.cur == nil {
		_ = ev.ReplyError(errors.New("no client to show the popup"))
		return
	}
	// ファインダーと書き足すテキストと入力の行の組は、置き場所の指定に依らず中央に出し、フォーカスを入れる（基本設計 6.9、1.4）。
	// 組を中央にするのは、カーソルの近くの窓は低く（FR-514）、出力と入力の行を読みにくいためである。
	center := p.Placement == ext.PopupCenter || p.Component.Kind == ext.ViewFinder || p.Component.Kind == ext.ViewConsole
	if !center && e.inFocusedPopup() {
		_ = ev.ReplyError(errFocusedPopup)
		return
	}
	if err := checkComponentKeys(p.Component); err != nil {
		_ = ev.ReplyError(invalidParams("%v", err))
		return
	}
	if e.refuseWindow(w, func(id ext.ViewID) error { return ev.Reply(ext.PopupOpenResult{View: id}) }) {
		return
	}
	f := e.newComponentFloat(p.Component, ev.Extension)
	f.center = center
	f.focused = f.center || p.Focus
	// 拡張機能は画面の幅を知らないので、読ませるための長いテキスト（DAP の値の全文。FR-501）は、本体が窓の幅で折り返して描く。
	// 中身の行は変えない（ヤンクした文字列に改行を足さない）。切り替えの部品は、子の種類が替わるので折り返さない。
	f.wrap = center && f.kind == floatText && f.sw == nil
	f.transient = !f.focused
	if f.transient {
		// ホバー（showPopup）と同じく、マクロの再生の続きのキーでも閉じる（#814。カーソルを動かさないキーが続くと、再生の後に残っていた）。
		f.keys, f.trackKeys = e.cur.state.KeysFed(), true
	}
	e.openFloat(f)
	switch f.kind {
	case floatFinder:
		e.startFinderInsert(f)
	case floatConsole:
		e.startConsoleInsert(f)
	case floatText, floatList, floatTree, floatInput:
	}
	_ = ev.Reply(ext.PopupOpenResult{View: ext.ViewID(f.id)})
	e.windowOpened(w, f)
}

// startFinderInsert は、開いたファインダー f の入力の行を、行末から打てるインサートモードにする（fzf と同じく開いてすぐ打てるように）。
// 利用者のキーではないので、マクロに記録しない（command.State.FeedUnrecorded）。
func (e *Editor) startFinderInsert(f *floatState) {
	if e.cur != f.bs {
		return
	}
	_ = e.handleResult(f.bs, f.bs.state.FeedUnrecorded(editcmd.Rune('A'))) // 失敗は handleResult が知らせる
}

// findViewFloat は、拡張機能 extID が開いたポップアップ id を出している client と、そのポップアップを返す。無ければ nil である。
func (e *Editor) findViewFloat(extID string, id ext.ViewID) (*clientView, *floatState) {
	for _, c := range e.clients {
		if c.detached {
			continue
		}
		if f := e.viewOf(c).float; f != nil && f.ext == extID && ext.ViewID(f.id) == id {
			return c, f
		}
		for _, p := range e.viewOf(c).panes {
			if p.ext == extID && ext.ViewID(p.id) == id {
				return c, p
			}
		}
	}
	return nil, nil
}

// viewUpdate は、拡張機能の view/update を処理する。部品の種類が開いたときと違うか、知らないポップアップなら捨てる。
// 切り替えの部品では、Child があればその子だけを（childUpdate）、無ければ部品の全体を（switcherUpdate）置き換える（FR-270）。
// 切り替えの部品でない部品への Child のある更新と、切り替えの部品への Child の無い switcher でない更新は捨てる。
func (e *Editor) viewUpdate(ev *exthost.ViewUpdate) {
	c, f := e.findViewFloat(ev.Extension, ev.Params.View)
	if f == nil {
		return
	}
	if f.sw != nil || ev.Params.Child != "" {
		switch {
		case f.sw == nil:
		case ev.Params.Child != "":
			e.withView(c, func() { e.childUpdate(f, ev.Params.Child, ev.Params.Component, ev.Params.Seq) })
		case ev.Params.Component.Kind == ext.ViewSwitcher:
			e.withView(c, func() { e.switcherUpdate(f, ev.Params.Component, ev.Params.Seq) })
		}
		return
	}
	if ev.Params.Component.Kind == ext.ViewSwitcher || componentKind(ev.Params.Component.Kind) != f.kind {
		return
	}
	if f.kind == floatFinder {
		e.withView(c, func() { e.finderUpdate(f, ev.Params) })
		return
	}
	e.withView(c, func() {
		if ev.Params.Component.Title != "" {
			f.title = ev.Params.Component.Title
		}
		e.setFloatContent(f, ev.Params.Component)
		f.seq = ev.Params.Seq // テキストの部品の view/key に入れる（FR-412）。当てる順の扱いは変えない
	})
}

// viewClose は、拡張機能の view/close を処理する。知らないポップアップなら捨てる。
func (e *Editor) viewClose(ev *exthost.ViewClose) {
	c, f := e.findViewFloat(ev.Extension, ev.Params.View)
	if f == nil {
		return
	}
	e.windowClosing(f, c)
	e.withView(c, func() { e.closeAnyFloat(f, false) })
	e.paneClosed(f, c)
}

// componentKind は、部品の種類を floatKind にする。
func componentKind(k ext.ViewKind) floatKind {
	switch k {
	case ext.ViewList:
		return floatList
	case ext.ViewTree:
		return floatTree
	case ext.ViewInput:
		return floatInput
	case ext.ViewFinder:
		return floatFinder
	case ext.ViewConsole:
		return floatConsole
	case ext.ViewText, ext.ViewSwitcher:
		// 切り替えの部品の種類は、選んでいる子の種類で持つ（switcher.go）。呼び出し側が切り替えの部品を先に分ける。
	}
	return floatText
}

// openTextFloat は、本体が出すテキスト text を、編集を禁止したテキストのバッファの部品のポップアップに出す。
// center でなければカーソルの近くに、フォーカスを入れずに出し、次のキーかカーソルの移動で閉じる。
// center なら画面の中央に、フォーカスを入れて出す。長い行は、窓の幅で空白の位置で折り返す。
func (e *Editor) openTextFloat(title, text string, center bool) *floatState {
	return e.openLinesFloat(title, ui.WrapText(text, ui.PopupTextWidth(e.renderer.Width), e.scratchTabWidth()), center)
}

// openLinesFloat は、openTextFloat の、行を折り返さない形である。長い行は窓の中で横にスクロールする（診断の一覧）。
func (e *Editor) openLinesFloat(title string, lines []string, center bool) *floatState {
	if !center && e.inFocusedPopup() {
		e.showError(errFocusedPopup)
		return nil
	}
	f := &floatState{floatContent: &floatContent{kind: floatText}, title: title, scratch: true, center: center, focused: center, transient: !center}
	f.bs = e.newPopupBuffer(cmp.Or(title, "[ポップアップ]"), strings.Join(lines, "\n"), "", true)
	e.openFloat(f)
	return f
}

// showPopup は、popup/show（ホバーの説明）を、カーソルのあるバッファで、バージョン番号が現在と一致し、
// カーソルが表示の基準の位置（Position）にあり、最後の拡張機能の操作の問い合わせの後に次のキーを解釈していない場合だけ、
// テキストのバッファの部品のポップアップとしてカーソルの近くに出す（基本設計 6.7 の段階 3 の表。FR-68）。
//
// フォーカスを入れていない間は、次のキー入力かカーソルの移動で閉じる（基本設計 6.7）ので、届いた時点でそのどちらかが起きていれば、
// 既に消えたものとして出さない。出した後も、State が次のキーを解釈したら閉じる（floatState.trackKeys。expireFloat）。
// マクロの再生の途中のホバー（FR-19。#210）は、再生を止めて結果を待つ間に届いて出る（replayWait）。
// 再生の残りのキーも command.State.KeysFed が数えるので、記録したときと同じく次のキーで消え、再生の後に残らない（#217、#224）。
// <C-w>w でフォーカスを入れると、スクロールして読め、<Esc> で閉じる。
// Markdown は、コードの囲みの行を除き、コードの外のエスケープと文字参照を解き、他の記法は整形しない（ui.MarkdownText。#151、#748）。
// 長い行は窓の幅で空白の位置で折り返す（#155）。
// 段階 3 では、バッファをカーソルのあるタブに持つ client の画面に出す（応答が届くまでに、別の client がキーを打っていてもよい。#215）。
//
// req: FR-30, FR-19, FR-68
func (e *Editor) showPopup(p ext.PopupShowParams) {
	bs := e.findBuffer(p.Buffer)
	if bs == nil || bs.owner == nil || uint64(p.Version) != bs.buf.Version() || bs.state.Cursor() != fromExtPos(p.Position) {
		return
	}
	e.withView(bs.owner, func() {
		if e.cur != bs {
			return
		}
		if m := e.popupMark; m.state == bs.state && m.keys != bs.state.KeysFed() {
			return
		}
		if e.inFocusedPopup() {
			e.showError(errFocusedPopup)
			return
		}
		text := p.Text
		if p.Format == ext.PopupMarkdown {
			text = ui.MarkdownText(text)
		}
		if f := e.openTextFloat("", text, false); f != nil {
			f.keys, f.trackKeys = bs.state.KeysFed(), true
		}
	})
}

// peekLinesBefore と peekLinesTotal は、定義の範囲が分からないときに「ポップアップで見る」の抜粋に入れる、
// 移動先の行より前の行数と、全体の行数である。
const (
	peekLinesBefore = 3
	peekLinesTotal  = 20
)

// peekLines は、「ポップアップで見る」の抜粋にする行の範囲 [start, end) を返す。n は移動先の行数、at は移動先の行である。
//
// 提供者が定義の範囲（ext.EditorOpenParams.PeekRange）を渡していれば、その最初の行から最後の行までにする。
// 範囲の終わりが行の先頭なら、その行には定義の文字が無いので含めない。ファイルの末尾を越える終わりは、末尾までにする。
//
// 次のときは範囲を使わず、移動先の行の peekLinesBefore 行前から peekLinesTotal 行にする。関係の無い行を定義の全体として見せないためである。
//
//   - 範囲が移動先の位置を含まない（終わりが始まりより前のときと、空の範囲を含む）
//   - 移動先の位置がファイルの末尾より後にある
//   - 範囲が src（移動先の開いているバッファ。無ければ nil）の今の中身のものと言えない（peekRangeStale）
//
// req: FR-513
func peekLines(p *ext.EditorOpenParams, src *bufferState, n, at int) (start, end int) {
	if r := p.PeekRange; r != nil && !peekRangeStale(p, src) {
		s, e, pos := fromExtPos(r.Start), fromExtPos(r.End), fromExtPos(*p.Position)
		if s.Line >= 0 && !pos.Less(s) && pos.Less(e) && pos.Line < n {
			end = e.Line + 1
			if e.Byte <= 0 {
				end = e.Line
			}
			return s.Line, min(end, n)
		}
	}
	start = max(at-peekLinesBefore, 0)
	return start, min(start+peekLinesTotal, n)
}

// peekRangeStale は、p.PeekRange が、移動先の開いているバッファ src の今の中身を指すと言えないかを返す。
// 提供者がバージョン番号を付けていれば、今の番号と違うときである。付けていなければ、提供者はディスクのファイルで範囲を求めたとみなし、
// 保存していない変更があるときである。開いていないファイル（src が nil）は、ディスクの今の中身を抜粋にするので、古いとは扱わない。
func peekRangeStale(p *ext.EditorOpenParams, src *bufferState) bool {
	switch {
	case src == nil:
		return false
	case p.Version != nil:
		return uint64(*p.Version) != src.buf.Version()
	}
	return src.buf.Modified()
}

// peekOpen は、editor/open の peek（FR-110）を処理する。移動先の行の抜粋（peekLines）を、編集を禁止したファイルでないバッファとして、
// 読み込んでいる client のカーソルの近くのポップアップに出し、その抜粋のバッファを返す。カーソルは移動先の位置に置く。
// 移動先が開いているバッファなら、その今の行を使う。開いていなければファイルを読む。
// :tabopen で広げると、抜粋を閉じて本物のファイルを開き、移動先の位置へ移る（expandFloat）。
//
// req: FR-110
func (e *Editor) peekOpen(p ext.EditorOpenParams) (*bufferState, error) {
	if e.inFocusedPopup() {
		e.showError(errFocusedPopup)
		return nil, errFocusedPopup
	}
	var src *bufferState
	path := p.Path
	if p.Buffer != nil {
		src = e.findBuffer(*p.Buffer)
		if src == nil {
			return nil, invalidParams("unknown buffer %d", *p.Buffer)
		}
		path = src.path
	} else {
		src = e.findPath(e.absPath(p.Path))
	}
	var lines []string
	if src != nil {
		for i := range src.buf.LineCount() {
			lines = append(lines, src.buf.Line(i))
		}
	} else {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("%s を読めない: %w", path, err)
		}
		lines = strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	}
	pos := *p.Position
	at := min(max(pos.Line, 0), max(len(lines)-1, 0))
	start, end := peekLines(&p, src, len(lines), at)
	name := path
	if name == "" && src != nil {
		name = e.bufferName(src)
	} else if rel, err := filepath.Rel(e.workDir(), path); err == nil && filepath.IsLocal(rel) {
		name = rel
	}
	title := fmt.Sprintf("%s:%d", name, at+1)
	bs := e.newPopupBuffer(title, strings.Join(lines[start:end], "\n"), e.detectFileType(path, lines[0]), true)
	// 抜粋の最後の空行は、バッファが末尾の改行として扱うので、行に残らない。そこが移動先なら、残った最後の行に置く。
	line := min(at-start, bs.buf.LineCount()-1)
	bs.state.SetCursor(buffer.Position{Line: line, Byte: min(max(pos.Byte, 0), len(bs.buf.Line(line)))})
	target := ext.EditorOpenParams{Position: p.Position, Focus: true}
	if path != "" {
		target.Path = path
	} else {
		id := src.id
		target.Buffer = &id
	}
	f := &floatState{floatContent: &floatContent{kind: floatText, bs: bs}, title: title, scratch: true, transient: true, peek: &target}
	e.openFloat(f)
	return bs, nil
}

// floatAction は、ポップアップの Ex コマンドとキーの動作（ex.ActionPopup）を行う。bs は、コマンドを打ったバッファである。
//
// req: FR-68, FR-70
func (e *Editor) floatAction(bs *bufferState, a ex.Action) error {
	switch a.Popup {
	case ex.PopupFocus:
		f := e.float
		switch {
		case f == nil:
			return errors.New("ポップアップがありません")
		case f.focused && f.kind == floatConsole:
			// 書き足すテキストと入力の行の組では、出力と入力の行の間でフォーカスを移す（FR-274）。
			e.toggleConsoleFocus(f)
			return nil
		case f.focused && e.previewShown(f):
			// プレビューを出している窓では、一覧（入力の行）とプレビューの間でフォーカスを移す（FR-149）。
			return e.togglePreviewFocus(f)
		case f.focused && f.center:
			// 中央のポップアップは、開いている間はそれだけを操作する（FR-68）。
			return errors.New("中央のポップアップからは移れません（<Esc> で閉じます）")
		case f.focused:
			e.unfocusFloat()
		default:
			e.focusFloat()
		}
		return nil
	case ex.PopupShrink:
		return e.shrinkTab(bs)
	case ex.PopupExpand:
		return e.expandFloat()
	}
	return fmt.Errorf("未知のポップアップの操作 %d", a.Popup)
}

// shrinkTab は、:popup で、カーソルのあるタブ bs をポップアップへ縮める（FR-70）。
// バッファの番号、内容、未保存の変更、カーソルは変えない。縮めたバッファは、この client のタブとして数えたまま（owner を保つ）
// タブの並びから外し、残ったタブのうち裏のタブ（無ければ隣のタブ）へ移ってから、画面の中央にフォーカスを入れて出す。
// ポップアップを閉じたら、タブの並びへ戻す。タブが 1 つだけなら縮めない。
//
// req: FR-70
func (e *Editor) shrinkTab(bs *bufferState) error {
	if f := e.float; f != nil && f.focused {
		return errors.New("ポップアップの中では :popup を使えません")
	}
	c := e.view
	i := slices.Index(c.tabs, bs)
	if i < 0 || bs != e.cur {
		return fmt.Errorf("内部の誤り: カーソルのあるバッファ %d がタブにありません", bs.id)
	}
	if len(c.tabs) == 1 {
		return errors.New("タブが 1 つだけなので、ポップアップへ縮められません")
	}
	var next *bufferState
	switch {
	case e.alt != nil && e.alt != bs && e.alt.owner == c && slices.Contains(c.tabs, e.alt):
		next = e.alt
	case i+1 < len(c.tabs):
		next = c.tabs[i+1]
	default:
		next = c.tabs[i-1]
	}
	e.enter(next)
	c.tabs = slices.Delete(c.tabs, i, i+1)
	f := &floatState{floatContent: &floatContent{kind: floatText, bs: bs}, title: e.bufferName(bs), shrunk: true, tabIndex: i, center: true, focused: true}
	e.openFloat(f)
	return nil
}

// expandFloat は、:tabopen で、読み込んでいる client のポップアップのバッファをタブへ広げる（FR-70、FR-110）。
//
//   - :popup で縮めたタブ: タブの並びへ戻し、そのタブへ移る
//   - 「ポップアップで見る」の写し: 写しを閉じ、本物のファイルを開いて移動先の位置へ移る。本物が別の client のタブなら、
//     その client のペインへフォーカスを移す（FR-63。editorOpen と同じ）
//   - 本体と拡張機能のテキスト（ヘルプ、ホバー）: そのバッファを新しいタブにする。拡張機能のポップアップなら view/closed を送る
//
// 一覧、木、入力の行はタブにできないので断る。
//
// req: FR-70, FR-110
func (e *Editor) expandFloat() error {
	f := e.float
	if f == nil {
		return errors.New("ポップアップがありません")
	}
	if f.kind != floatText || f.sw != nil {
		return errors.New("一覧、木、入力の行、出力と入力の行の組、切り替えの部品のポップアップはタブへ広げられません")
	}
	switch {
	case f.peek != nil:
		target := *f.peek
		e.closeFloat(true)
		if _, _, err := e.editorOpen(target); err != nil {
			return err
		}
		return nil
	case f.shrunk:
		f.shrunk = false
		e.closeFloat(true)
		e.restoreTab(f.bs, f.tabIndex)
		e.enter(f.bs)
		return nil
	}
	f.scratch = false
	e.closeFloat(true)
	f.bs.popup = false
	e.enter(f.bs)
	return nil
}

// floatFrame は、ポップアップ f の描画の入力を作る。
func (e *Editor) floatFrame(f *floatState) *ui.Float {
	st := f.bs.state
	view := &ui.Frame{
		Text:        f.bs.buf,
		LineLayout:  e.lineLayout(f.bs, false),
		Margins:     e.marginsFor(st),
		Cursor:      st.Cursor(),
		Decorations: f.bs.decoView,
		Diagnostics: f.bs.uiDiagnostics(),
		Signs:       f.bs.uiSigns(),
		Wrap:        f.wrap,
	}
	if f.focused {
		view.Mode = uiMode(st.Mode())
		view.OperatorPending = st.Mode() == command.ModeNormal && st.Pending()
		if start, end, linewise, ok := st.Selection(); ok {
			view.Selection = ui.Selection{Active: true, Start: start, End: end, Linewise: linewise}
		}
	}
	fl := &ui.Float{
		ID: f.id, View: view, Title: f.title, Center: f.center, Focused: f.focused,
		CursorLine: f.kind == floatList || f.kind == floatTree,
		Wide:       f.kind == floatInput || f.kind == floatFinder,
		Switcher:   f.uiSwitcher(),
	}
	if f.help != nil {
		// 画面を差し替えるたびに窓の幅が変わらないように、上限の幅にする。
		fl.Wide, fl.Footer = true, helpFooter(f.help.width)
	}
	if f.kind == floatFinder {
		fl.List = &ui.Frame{Text: f.list.buf, LineLayout: e.lineLayout(f.list, false), Cursor: f.list.state.Cursor(), Decorations: f.list.decoView}
		fl.ListCount = len(f.rows)
	}
	if f.kind == floatConsole {
		fl.Console = e.uiConsole(f)
		return fl
	}
	if e.previewShown(f) {
		// 出すかは previewShown で決め、ui は決めた窓の中を幅の規則で分ける。端末多重化ソフトのポップアップ（Fill）は、
		// 出すときに preview.windowWidthPercent % の幅で開いたので、その全体の幅も境目を超える。
		fl.Preview, fl.PreviewRule = e.uiPreview(f), e.previewRule()
		if fl.Preview.View != nil {
			// プレビューの中身は本文と同じバッファの表示なので、本文と同じ設定で折り返す（FR-156。#300 の決め）。
			fl.Preview.View.Wrap = e.lineWrap()
		}
	}
	return fl
}
