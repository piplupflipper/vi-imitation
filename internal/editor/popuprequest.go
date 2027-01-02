package editor

import (
	"errors"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// この節は、ポップアップについての拡張機能のリクエストと通知（popup/open、view/update、view/close、popup/show）の受け口である。

// selectCanceled は、一覧が届く前に打った <CR> で選ぶのをやめたことの知らせである（finderUpdate）。
const selectCanceled = "<CR> の後に入力が変わったので、選ぶのをやめました"

// finderUpdate は、ファインダー f への view/update を処理する（FR-106）。
// p.Seq が最後に送った input/change の番号より小さければ、古い入力への一覧なので捨てる（基本設計 6.9）。
// 前の一覧より新しい入力への一覧なら一覧のカーソルを先頭へ置き、同じ入力への一覧（候補を読みながらの送り直し）なら項目の ID で保つ。
// 入力の行の中身は替えない（利用者が打ち続けているため）。
// 一覧が届く前に打った <CR>（finderKey の pendingSelect）は、その後に入力が変わっていなければ、届いた一覧の先頭の項目を選ぶ。
// 変わっていれば、<CR> を打ったときと違う項目を選ぶので、選ばずに知らせる（#1243）。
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
	if f.pendingSelect && f.pendingSeq != f.inputSeq {
		// 番号は、入力が変わるたびに進み、元の文字列に戻しても戻らない。再生中は、<CR> の後のキーを処理しない（keyAllowed）ので、変わらない。
		// 知らせるのを、変えたキーの処理の中でなく、一覧が届いた時にするのは、続けて打った次のキーで知らせが消えるためである。
		f.pendingSelect = false
		// 行に本体の誤りが出ていれば、上書きせずに履歴に残す。<CR> は利用者の操作なので、後から届く、ポップアップを開けない知らせ
		// （showPopupNotice）が、この知らせも本体の誤りも上書きしないように、操作したことを先に記録する。
		e.noteActed(f)
		if m := warnMessage(selectCanceled); e.showsEditorError() {
			e.noteMessage(m)
		} else {
			e.showLaterMessage(m)
		}
	}
	// 空の一覧では選ばずに待ち続ける。拡張機能が候補を読みながら同じ番号の一覧を送り直す（ファイルの読み込み中）ので、
	// 読み終える前の空の一覧で選ぶと、記録したときと違って何も選ばないためである。
	// ただし再生中の <CR>（finderreplay.go）は、拡張機能が足し終えた（Loading が偽の）一覧で選び、空なら空の項目で選ぶ。
	// 記録のときの空の一覧の <CR> と同じく、閉じるかどうかは拡張機能が決める（#676）。足している途中の一覧では、空でなくても選ばない。
	ready := len(f.rows) > 0
	if e.here().selectWaitOf(f) != nil {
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
			e.withView(c, func(e session) { e.childUpdate(f, ev.Params.Child, ev.Params.Component, ev.Params.Seq) })
		case ev.Params.Component.Kind == ext.ViewSwitcher:
			e.withView(c, func(e session) { e.switcherUpdate(f, ev.Params.Component, ev.Params.Seq) })
		}
		return
	}
	if ev.Params.Component.Kind == ext.ViewSwitcher || componentKind(ev.Params.Component.Kind) != f.kind {
		return
	}
	if f.kind == floatFinder {
		e.withView(c, func(e session) { e.finderUpdate(f, ev.Params) })
		return
	}
	e.withView(c, func(e session) {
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
	e.withView(c, func(e session) { e.closeAnyFloat(f, false) })
	e.paneClosed(f, c)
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
	if bs == nil || bs.view.owner == nil || uint64(p.Version) != bs.buf.Version() || bs.view.state.Cursor() != fromExtPos(p.Position) {
		return
	}
	e.withView(bs.view.owner, func(e session) {
		if e.cur.bufferOrNil() != bs {
			return
		}
		if m := e.popupMark; m.state == bs.view.state && m.keys != bs.view.state.KeysFed() {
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
			f.keys, f.trackKeys = bs.view.state.KeysFed(), true
		}
	})
}
