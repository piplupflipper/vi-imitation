package editor

import (
	"slices"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
)

// この節は、ポップアップの項目の選択と、選択、キー、入力の行の変更の拡張機能への通知である。

// floatItem は、一覧、木、ファインダーのポップアップ f のカーソルの行の項目の ID を返す。項目が無ければ空である。
func floatItem(f *floatState) string {
	if row := f.itemBuf().state.Cursor().Line; row < len(f.rows) {
		return f.rows[row].id
	}
	return ""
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
		if w := e.here().selectWaitOf(f); w != nil {
			// 再生中の <CR>（finderKey）。view/selectSync を送り、応答を待ってから再生を続ける（finderreplay.go。#676）。
			e.here().sendSelectReplay(w, f, p)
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
		f.onSelect(e.here(), row)
		return
	}
	p := ext.ViewSelectParams{View: ext.ViewID(f.id), Item: r.id, Selection: e.selectionFor(f), Child: f.child}
	if f.ext != "" && !f.replyPending && f.bs.state.Replaying() {
		// 再生中は、ファインダーと同じく view/selectSync を送り、応答を待ってから再生を続ける（finderreplay.go。#697）。
		f.keyErr = e.here().startSelectReplay(f)
		e.here().sendSelectReplay(e.view.replay, f, p)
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
	n := e.here().grantExecute(f.ext)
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
	case method == ext.MethodViewSelect && !f.kind.traits().staysOnSelect:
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
	if f == nil || (f.kind != floatInput && f.kind != floatFinder && f.kind != floatConsole) || !slices.Contains(e.bufs, f.bs.bufferState) {
		return
	}
	if f.con != nil && f.bs.buf.LineCount() > 1 {
		// 書き足すテキストと入力の行の組は、2 行目から後ろを捨てずに、行の間を空白にした 1 行へ戻す（console.go。PR #415 のレビューの必須 1）。
		e.joinConsoleInput(f)
	}
	if f.bs.buf.LineCount() > 1 {
		// 入力の行は 1 行だけにする（o や行単位の p で増えた行を捨てる。PR #242 のレビューの推奨 3）。
		// カーソルは 1 行目の末尾に置く（o の後に打った文字は、1 行目の末尾に入る）。
		e.reload(f.bs.bufferState, buffer.New(f.bs.buf.Line(0)))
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
