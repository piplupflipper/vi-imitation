package editor

import (
	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/input"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// bufView は、1 つの client が 1 つのバッファを見せている表示である。カーソル、選択、モードと、表示を持つ client は、ここに置く。
// 本文、パス、設定の値、診断、折りたたみなど、バッファに付くものは、埋め込んだ bufferState が持つ。
//
// # 表示の無いバッファ
//
// 1 つのバッファの表示は、多くても 1 つである（bufferState.view。FR-62）。次のバッファには、表示が無い。どれも、利用者か拡張機能が
// タブにすると（addTab）、表示を作る。拡張機能へは、バッファを開いたときに知らせてあるので（announce）、表示を作っても知らせ直さない。
//
//   - 拡張機能が editor/open の focus を偽にして開いた、画面に出さないバッファ（FR-109。offscreen.go）と、入力の途中の client へ
//     focus を真にして開いたバッファ
//   - 端末の接続が切れた client の、未保存の変更のあるバッファ（loseClient）
//   - 拡張機能が buffer/create で作り、まだタブにしていないバッファ（diffstart.go）
//
// 表示が無い間は、最後のカーソルだけを bufferState.lastCursor に持ち、外からの編集でずらす。表示の有無によらずカーソルを読み書きするときは、
// bufferState の cursor、setCursor、jumpTo などを使う。
//
// # 型の使い分け
//
// 関数の引数とフィールドの型は、次のとおりに決める。
//
//   - 選択、モード、State、表示を持つ client のどれかを読み書きするものは、*bufView にする。必ず表示のあるものだけを受ける
//   - 本文、パス、設定の値など、バッファに付くものだけを読み書きするものと、どのタブでもないバッファも受けるもの（Editor.bufs、findBuffer、
//     enter、applyExternal、closeBufferState など）は、*bufferState にする
//   - イベントをまたいで持ち、表示を終えた後も使うもの（見比べの組、待つだけの client のバッファなど）は、*bufferState にする。
//     表示を終えると、前の *bufView は atNowhere になり、タブにし直しても別の *bufView になる
//
// 番号、パス、名前でバッファを探す関数は *bufferState を返し、nil は、見つからないことだけを表す。表示が無いことは inTab で調べる。
type bufView struct {
	*bufferState
	// state は、表示の編集の状態である。名前の無い空のバッファを使い回すときは、作り直す（replaceBuffer）。
	state *command.State
	// client は、表示を持つ client である。部品の表示では、部品を出す client である。bind が入れ、nil にならない。
	client *clientView
	// place は、表示の置き場所である。タブであるか、部品のどこに出ているかは、これで決める。
	place viewPlace
	// part は、部品の表示（atShrunk から atPreview まで）が出ている欄である。ほかの置き場所では使わない。
	part viewPart
	// snips は、スニペットの入力位置の移動の状態の積み重ねである（snippetsession.go。FR-495）。最後の要素が一番上（内側）で、無ければ nil である。
	snips []*snippetSession
}

// viewPlace は、表示の置き場所である。
type viewPlace int

const (
	// atTab は、client のタブの並び（clientView.tabs）の中である。
	atTab viewPlace = iota
	// atShrunk は、:popup で縮めて、タブの並びから外し、ポップアップに出している間である（FR-70）。client のタブとして数える。
	atShrunk
	// atFloat と atPane は、ポップアップの部品と、端末多重化ソフトのペインの部品である。
	atFloat
	atPane
	// atPreview は、部品のプレビューの欄である。プレビューのために作った写しの表示だけが、この値になる（previewState.copied）。
	// 開いているバッファをそのまま出すときは、表示を作らない（previewState.open）。
	atPreview
	// atNowhere は、どこにも置いていないことを表す。終えた表示（endView）と、別の client へ送る途中で、タブの並びから外した表示の値である。
	atNowhere
)

// viewPart は、部品の中の、表示を出している欄である。
type viewPart struct {
	// content は、表示を出している部品の中身である。
	content *floatContent
	// output は、書き足すテキストと入力の行の組の、出力の欄であることを表す。
	output bool
}

// float は、欄のある部品を返す。まだ開いていなければ nil である。
func (p viewPart) float() *floatState {
	if p.content == nil {
		return nil
	}
	return p.content.shownIn
}

// bufferRole は、バッファの役割である。作ったときに決まり、:tabopen で部品をタブへ広げたときだけ替わる（expandFloat）。
type bufferRole int

const (
	// roleFile は、利用者が開くバッファである。ファイル、名前の無いバッファ、拡張機能が buffer/create で作ったバッファを含む。
	roleFile bufferRole = iota
	// roleComponent は、ポップアップとペインの部品のために作ったバッファ（一覧、入力の行、出力、プレビューの写しなど）である。
	roleComponent
	// roleExcerpt は、「ポップアップで見る」の移動先の抜粋（FR-110。peekOpen）である。
	roleExcerpt
)

// forPart は、部品に出すために作ったバッファかを返す。どのタブにもならず、:ls に出さず、状態のファイルに残さない。
func (r bufferRole) forPart() bool { return r != roleFile }

// newView は、表示の無いバッファ bs の表示を、client c の置き場所 at に作る。カーソルは、最後のカーソルに置く。
// 表示の無い間に隠した範囲の一覧が届いていれば、カーソルを隠した文字から動かす（FR-374）。
func (e *Editor) newView(bs *bufferState, c *clientView, at viewPlace) *bufView {
	v := &bufView{bufferState: bs, place: at}
	bs.view = v
	e.newState(v, c)
	v.state.SetCursor(bs.lastCursor)
	if bs.concealLater {
		bs.concealLater = false
		bs.concealArrived()
	}
	return v
}

// endView は、表示 v を終える。バッファには、最後のカーソルだけを残す。v がタブなら、呼び出し側が先にタブの並びから外す。
//
// 表示を終えるのは、バッファを閉じるとき（closeBufferState）と、バッファを残すとき（leaveView）で、どちらもここを通る。
// v で期限 0 の結果（FR-18）を待っていれば、受ける表示が無くなるので、届いても捨てる。
func (e *Editor) endView(v *bufView) {
	v.lastCursor = v.state.Cursor()
	v.place, v.part = atNowhere, viewPart{}
	v.view = nil
	if e.deferred != nil && e.deferred.bs == v {
		e.deferred = nil
	}
}

// leaveView は、バッファを開いたまま、表示 v を終える。先に、入力とビジュアルモードを終え、アンドゥの単位を閉じる
// （command.State.SuspendMode）。閉じないと、この後に入る編集が、終える前の入力と同じ単位になり、1 回のアンドゥで両方が戻る。
// v の問いと、再生と外部のコマンドの待ちは、呼び出し側が先に終える（removeClient）。
func (e *Editor) leaveView(v *bufView) {
	v.state.SuspendMode()
	e.endView(v)
}

// newState は、表示 v の State を作り直し、client c に結び付ける（bind）。表示を作ったときと、バッファの中身を別のファイルのものに
// 置き換えたとき（replaceBuffer）に呼ぶ。
func (e *Editor) newState(v *bufView, c *clientView) {
	v.state = command.New(v.buf, input.NewParser(e.keymap), commandOperations())
	v.bind(e, c)
}

// bind は、表示 v を client c に結び付ける。State が使う値と、差し込む関数を、c のものにする。
// 表示を作るときと、表示が別の client のものになるとき（transferTabs、addTab）に、v でキーを受ける前に呼ぶ。
//
//   - server に 1 つの値（レジスター、直前の検索など。FR-58）は、Editor.shared を指させる
//   - 受けたキーは、c が記録している途中のマクロ（recorder）に入れる。別の client から移った表示のキーは、元の client の記録に入らない
//   - 描画先（command.State.Viewport）は、c の画面の、v の置き場所の表示領域にする。置き場所が替わっても、ここを呼び直す要は無い（viewport）
func (v *bufView) bind(e *Editor, c *clientView) {
	v.client = c
	st := v.state
	st.Attach(e.shared)
	st.AttachRecorder(c.recorder)
	st.Viewport = viewport{v}
	lines := screenLines{e: e, bs: v}
	st.ScreenLines = lines
	st.Columns = wrapColumns{sl: lines}
	st.TextWidth = ui.StringWidth
	st.IncWords = e.incWords
	st.Extensions = &extQuery{e: e, bs: v}
	st.Navigator = navigator{e: e, bs: v, st: st}
	st.Mouse = mouseLocator{e: e, bs: v}
	st.Conceal = concealQuery{bs: v, st: st}
	st.Folds = v.stateFolds(st)
	st.Ex.ExtCommand = e.extCommand
	st.Ex.Options = optionAccess{e: e, bs: v.bufferState}
	st.Ex.Aliases = e.aliases
	st.Ex.FileEnv = editorFileEnv{e: e}
	st.Ex.CanTabSplit = func() bool { return e.tabSplitRefused(v) == nil }
	st.Interrupted = e.replayInterrupted
	st.KeyHook = func(k editcmd.Key, insert bool) (bool, []editcmd.Key, error) { return e.popupStateKey(v, k, insert) }
	st.CommandLineCheck = func(text string) error { return e.commandLineProvider(v.bufferState, text) }
	st.Component = func() bool { return v.role.forPart() }
}

// tabOwner は、表示 v をタブに持つ client を返す（FR-62）。:popup で縮めている間も、その client のタブと数える。
// タブでないか、v が nil なら nil を返す。
func (v *bufView) tabOwner() *clientView {
	if v == nil {
		return nil
	}
	switch v.place {
	case atTab, atShrunk:
		return v.client
	case atFloat, atPane, atPreview, atNowhere:
	}
	return nil
}

// inTab は、表示 v がどれかの client のタブかを返す。
func (v *bufView) inTab() bool { return v.tabOwner() != nil }

// onScreen は、表示 v を、client の画面のバッファの表示領域に出すかを返す（lineLayout の onScreen）。
// ポップアップとペインの部品と、プレビューの中の表示では false である。
func (v *bufView) onScreen() bool {
	switch v.place {
	case atTab, atNowhere:
		return true
	case atShrunk, atFloat, atPane, atPreview:
	}
	return false
}

// renderer は、表示 v を描く描画の部品を返す。部品の表示では、窓の中を描く子の Renderer で、まだ描いていなければ nil である。
// 部品の client が描く部品（floatState.remote）では、その client の画面のものである。
func (v *bufView) renderer() *ui.Renderer {
	r := v.client.v.renderer
	if v.onScreen() {
		return r
	}
	f := v.part.float()
	if f == nil {
		return nil // 部品をまだ開いていない
	}
	if v.place == atPreview {
		return f.previewRenderer(r)
	}
	text, out := f.childRenderers(r, v.part.content)
	if v.part.output {
		return out
	}
	return text
}

// wraps は、表示 v の行を折り返して描くかを返す。client の画面のバッファと、プレビューの中身と、書き足すテキストと入力の行の組の出力
// （FR-503）は、設定（lineWrap.enabled）に従う。部品のほかの欄は、折り返して描くもの（floatState.wrap）だけを、設定に依らずに折り返す。
func (v *bufView) wraps(e *Editor) bool {
	switch v.place {
	case atShrunk, atFloat, atPane:
		if !v.part.output {
			f := v.part.float()
			return f != nil && f.wrap
		}
	case atTab, atPreview, atNowhere:
	}
	return e.lineWrap()
}

// placeViews は、部品 f のどの中身の表示も、f の窓に置く。切り替えの部品（FR-269）では、見えていない子の表示も含む。
// 開いたとき（openFloat、paneOpenRequest）と、子の中身を作ったとき（switcherUpdate）に呼ぶ。
// 部品のバッファを :b などで指してタブにしていれば、その表示はタブのままにする。
func (f *floatState) placeViews() {
	at := atFloat
	switch {
	case f.pane:
		at = atPane
	case f.shrunk:
		at = atShrunk
	}
	for _, ct := range f.contents() {
		ct.shownIn = f
		for _, v := range ct.buffers() {
			if v.place == atTab {
				continue
			}
			v.place, v.part = at, viewPart{content: ct, output: ct.con != nil && v == ct.con.out}
		}
	}
}

// tabOwner は、バッファ bs をタブに持つ client を返す。どのタブでもなければ nil を返す。
func (bs *bufferState) tabOwner() *clientView { return bs.view.tabOwner() }

// inTab は、バッファ bs がどれかの client のタブかを返す。
func (bs *bufferState) inTab() bool { return bs.view.inTab() }

// cursor は、バッファ bs のカーソルを返す。表示が無ければ、最後のカーソルである。
func (bs *bufferState) cursor() buffer.Position {
	if bs.view == nil {
		return bs.lastCursor
	}
	return bs.view.state.Cursor()
}

// setCursor は、バッファ bs のカーソルを p へ移す。丸め方と、閉じた範囲の扱いは、表示の有無によらず command.State の SetCursor と同じである。
func (bs *bufferState) setCursor(p buffer.Position) {
	bs.updateCursor(func(st *command.State) { st.SetCursor(p) })
}

// jumpTo は、バッファ bs のカーソルを、利用者に見せる位置 p へ移す（command.State の JumpTo）。その行を隠している閉じた範囲を開く。
func (bs *bufferState) jumpTo(p buffer.Position) {
	bs.updateCursor(func(st *command.State) { st.JumpTo(p) })
}

// leaveHidden は、バッファ bs のカーソルが閉じた範囲の隠した行にあれば、残る行へ移す（command.State の LeaveHidden）。
func (bs *bufferState) leaveHidden() { bs.updateCursor((*command.State).LeaveHidden) }

// showCursorLine は、バッファ bs のカーソルの行が見えるまで、閉じた範囲を開く（command.State の ShowCursorLine）。
func (bs *bufferState) showCursorLine() { bs.updateCursor((*command.State).ShowCursorLine) }

// shiftCursor は、利用者の操作でない編集 eds を適用した後に、バッファ bs のカーソルをずらす（shiftKept）。
// 表示があれば、選択の両端と、同時の入力の位置もずらす（command.State の ShiftPositions）。
func (bs *bufferState) shiftCursor(eds []buffer.Edit) {
	shift := func(p buffer.Position) (buffer.Position, bool) { return shiftKept(p, eds) }
	if bs.view != nil {
		bs.view.state.ShiftPositions(shift)
		return
	}
	bs.lastCursor, _ = shift(bs.lastCursor)
	bs.showCursorLine()
}

// updateCursor は、表示の State を受ける move で、バッファ bs のカーソルを動かす。
// 表示が無ければ、最後のカーソルを入れた使い捨ての State を move に渡し、動かした後のカーソルを覚える。位置を丸める規則と、閉じた範囲の行を
// 避ける規則を、表示があるときと同じにするためである。使い捨ての State にはキーを渡さないので、解釈の口と操作の表は持たせない。
func (bs *bufferState) updateCursor(move func(st *command.State)) {
	if bs.view != nil {
		move(bs.view.state)
		return
	}
	st := command.New(bs.buf, nil, nil)
	st.Columns = ui.Columns{LineLayout: ui.LineLayout{TabStop: bs.tabWidth()}}
	st.SetCursor(bs.lastCursor)
	st.Folds = bs.shownFolds
	move(st)
	bs.lastCursor = st.Cursor()
}

// bufferOrNil は、表示 v のバッファを返す。v が nil なら nil を返す。
// nil になりうる表示（裏のタブなど）を、バッファと比べるときに使う。
func (v *bufView) bufferOrNil() *bufferState {
	if v == nil {
		return nil
	}
	return v.bufferState
}

// buffersOf は、表示の並び vs のバッファを、同じ順に並べた新しいスライスを返す。
func buffersOf(vs []*bufView) []*bufferState {
	out := make([]*bufferState, len(vs))
	for i, v := range vs {
		out[i] = v.bufferState
	}
	return out
}
