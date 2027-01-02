package editor

import (
	"cmp"
	"errors"
	"slices"
	"strings"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/input"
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

// tab は、読み込んでいる client のカーソルのあるタブを返す。フォーカスのあるポップアップがあれば、それを開いたときのタブである。
func (e *Editor) tab() *bufferState { return e.viewFields.tab() }

// tab は、画面の状態 v の、カーソルのあるタブを返す（Editor.tab）。
func (v *viewFields) tab() *bufferState {
	if f := v.float; f != nil && f.focused {
		return f.base
	}
	return v.cur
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
	e.leaveClosedFloat(f)
	e.closeFloatBuffers(f)
	if notify && f.ext != "" {
		e.noteViewClient(f, viewActOther)
		e.sendViewNotify(f, ext.MethodViewClosed, ext.ViewClosedParams{View: ext.ViewID(f.id)})
	}
	// 再生中の <CR> が答えた一覧を待っていたなら、選べないので再生を止める（finderreplay.go。#676）。
	e.here().selectClosed(f)
}

// leaveClosedFloat は、閉じる部品 f にフォーカスがあれば外し、開いたときのタブへ戻す。そのタブが無くなっていれば最初のタブへ戻す。
// ペインを閉じて、フォーカスのあった元の client のポップアップが戻っていれば、そのポップアップへ戻す。
// closeFloat が、Editor.float から f を外した（戻すポップアップがあれば戻した）後に呼ぶ。
func (e *Editor) leaveClosedFloat(f *floatState) {
	if !f.focused {
		return
	}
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

// closeFloatBuffers は、閉じる部品 f のバッファを片付ける。:popup で縮めたタブはタブの並びへ戻し、部品のために作ったバッファ
// （ファインダーの一覧、組の出力、プレビュー、切り替えの部品の見えていない子のものを含む）は閉じる。
// バッファのほかに、プレビューのタイマーを止め、一覧のキーの集計を記録に書き（closePreview）、答えを待っている補完の問い合わせを
// 取り消す（cancelCompletion）。
// closeFloat が、フォーカスを外した（leaveClosedFloat）後に呼ぶ。
func (e *Editor) closeFloatBuffers(f *floatState) {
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
}

// firstTab は、読み込んでいる client の最初のタブを返す。タブが無ければ nil である。
func (e *Editor) firstTab() *bufferState {
	if len(e.view.tabs) == 0 {
		return nil
	}
	return e.view.tabs[0]
}

// closeFloatsOf は、すべての client のポップアップのうち、バッファ bs を出しているか、bs のタブの上に開いたものを閉じる。
// バッファを閉じる前に呼ぶ（closeBufferState）。
func (e *Editor) closeFloatsOf(bs *bufferState) {
	for _, c := range slices.Clone(e.clients) {
		if c.detached {
			continue
		}
		if f := e.viewOf(c).float; f != nil && (f.base == bs || f.hasBuffer(bs)) {
			e.withView(c, func(e session) { e.closeFloat(true) })
		}
		for _, p := range slices.Clone(e.viewOf(c).panes) {
			if p.hasBuffer(bs) {
				e.withView(c, func(e session) { e.closePane(p, true) })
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
			e.withView(c, func(e session) { e.closeFloat(false) })
		}
		for _, p := range slices.Clone(e.viewOf(c).panes) {
			if p.ext == extID {
				e.withView(c, func(e session) { e.closePane(p, false) })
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
