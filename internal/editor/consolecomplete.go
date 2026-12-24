package editor

import (
	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/complete"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
	"github.com/piplupflipper/vi-imitation/internal/option"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// 書き足すテキストと入力の行の組（ext.ViewConsole）の入力の行の補完（FR-297。基本設計 1.4 の「入力の行の補完」）。
//
// 補完の状態と規則（問い合わせるか閉じるか、答えの当て方と捨て方、絞り込み、選んだ候補を保つこと、キーの振り分け、候補を入れる
// キーの列）は internal/complete にあり、ここは入力の先（組の入力の行）と問い合わせの先（持ち主の拡張機能の console/complete）を
// 当てる（基本設計 6.3 の「補完の処理の分担」）。
//
// 部品を開くときに ext.ViewComponent.Complete を真にした組（consoleState.complete）では、インサートモードで入力の行の中身が
// 利用者のキーで変わるたびと、補完のキー（一覧を出していないときの <C-@>。端末の Ctrl-Space）で、持ち主の拡張機能へ
// console/complete を問い合わせる（requestCompletion）。問い合わせは exthost.Host.Send で送り、答えを待たずにキーの処理を続ける
// （ファインダーの一覧と同じく、FR-17 の期限で待たない）。答えは exthost.QueryResult のイベントで届き（consoleCompleted）、
// 最後に送った問い合わせの答えで、送ったときと入力の行の中身とカーソルが同じなら、補完の候補の一覧（ui.CompletionMenu）に出す。
// 次の問い合わせを送るときと、一覧を閉じるときは、答えを待っている前の問い合わせを取り消す（$/cancel）。
//
// 一覧の出し方とキーは、オーナーの nvim の blink.cmp の設定（~/.config/nvim/lua/plugins/blink.lua。preset の enter、preselect と
// auto_insert を切る）に合わせた（complete.State.Key）。
//
//   - 一覧は、打つたびに自動で出す。カーソルの前が空白か、入力の行の先頭なら出さない（閉じる）
//   - 候補を前もって選ばない。選ぶまで入力の行の中身を変えない
//   - <C-n>、<Tab>、<Down> で次の、<C-p>、<S-Tab>、<Up> で前の候補を選ぶ（端の先は選んでいない状態へ戻る）。一覧が無ければ扱わない
//   - <CR> と <C-y> は、選んだ候補を入れる。選んでいなければ一覧を閉じ、<CR> は今までどおり入力の行の中身を送る
//   - <C-e> は一覧を閉じ、答えを待っている問い合わせを取り消す。<Esc> は一覧を閉じてノーマルモードへ戻る
//   - <C-@>（端末の Ctrl-Space）は、一覧が無ければ問い合わせる
//
// 答えが届くまでに打ち足した文字は、前の答えの候補を、置き換える範囲の始まりからカーソルまでの文字で絞り込んで出し続け
// （打つたびに一覧が消えて出直さないため）、次の答えで置き換える。選んでいた候補は、絞り込んだ後も次の答えの後も、同じ候補
// （表示の文字列と入れる文字列が同じもの）があれば選んだままにする（blink.cmp と同じ。答えの届く時機で <CR> の結果が変わらないため。
// PR #428 のレビューの必須 2）。
//
// マクロとドットリピートには、補完のキーを記録せず、候補を入れたことを入れた文字列（<BS>、<Del>、文字のキーの列）として記録する
// （command.State.SubstituteKey）。再生では問い合わせず、一覧も出さず、記録した文字列を入れる。

// consoleCompleteOptions は、組の入力の行の補完の規則である（基本設計 6.3 の「補完の処理の分担」の、REPL とバッファで違う点の表の REPL の列）。
// 答えを待つ間の <C-e> は問い合わせを取り消し（PR #428 のレビューの推奨 2）、答えを当てたときは絞り込まずに全部を出し、
// 照合は入れる文字列の前方一致、同じ候補の判定は表示の文字列と入れる文字列である（complete.Options の既定）。
var consoleCompleteOptions = complete.Options{CancelWhilePending: true}

// consoleCompleteUnits は、組の入力の行のマクロの記録の <BS> と <Del> の単位である。再生では組の入力の行の KeyHook（consoleKey）を
// 通り、<BS> と <Del> の 1 つで、結合文字を前の文字と一緒にした 1 文字（prevCharStart、nextCharEnd の単位）を消す。
var consoleCompleteUnits = complete.Units{Prev: prevCharStart, Next: nextCharEnd}

// consoleCompletion は、書き足すテキストと入力の行の組の補完の状態である（consoleState.comp）。
type consoleCompletion = complete.State

// newConsoleCompletion は、入力の行の中身 input で開いた組の補完の状態を作る。
func newConsoleCompletion(input string) consoleCompletion {
	return complete.New(consoleCompleteOptions, input, len(input))
}

// consoleLine は、組 f の入力の行の中身とカーソル（中身の長さまでに詰めたもの）を返す。
func consoleLine(bs *bufferState) (string, int) {
	text := bs.buf.Line(0)
	return text, min(bs.state.Cursor().Byte, len(text))
}

// completeKey は、補完を引き受けた組 f の入力の行のインサートモードのキー k を、補完の操作として扱えれば扱い、true を返す（FR-297）。
// キーの振り分けは complete.State.Key である。選んでいないときの <CR> は、一覧を閉じて false を返す（呼び出し側が中身を送る）。
//
// 扱ったキーは、マクロの記録から外す（command.State.SubstituteKey）。候補を入れたキーは、入れた文字列のキーの列に置き換える
// （acceptCompletion）。マクロの再生とドットリピートは、一覧の有無と答えの届く時機に依らず、記録した文字列を入れる
// （PR #428 のレビューの裁定要 1 へのオーケストレータの決め）。再生の中では扱わない（記録に補完のキーが残っていないため）。
//
// req: FR-297
func (e *Editor) completeKey(f *floatState, k editcmd.Key) bool {
	st := f.bs.state
	if st.Replaying() {
		return false
	}
	switch f.con.comp.Key(k, e.consoleMenuShown(f)) {
	case complete.ActionPass:
		return false
	case complete.ActionAccept:
		e.acceptCompletion(f)
		return true
	case complete.ActionRequest:
		e.requestCompletion(f)
	case complete.ActionHandled, complete.ActionDoc:
	}
	st.SubstituteKey(nil, nil)
	return true
}

// requestCompletion は、組 f の入力の行の今の中身とカーソルで、持ち主の拡張機能へ console/complete を問い合わせる（FR-297）。
// 答えを待っている前の問い合わせは取り消す。出している一覧は、答えが届くまで出し続ける（打ち足した文字で絞り込む）。
//
// req: FR-297
func (e *Editor) requestCompletion(f *floatState) {
	con := f.con
	if f.ext == "" {
		con.comp.DropPending()
		return
	}
	text, at := consoleLine(f.bs)
	con.comp.Request(text, at, func(seq uint64) (func(), bool) {
		p := ext.ConsoleCompleteParams{View: ext.ViewID(f.id), Child: f.child, Text: text, Cursor: at, Seq: seq}
		q, err := e.host.Send(f.ext, ext.MethodConsoleComplete, p, exthost.SendOptions{Tag: completeTag{con: con, seq: seq}})
		if err != nil {
			e.log.Warn("console/complete を送れない", "extension", f.ext, "err", err)
			return nil, false
		}
		return q.Cancel, true
	})
}

// completeTag は、console/complete の問い合わせの exthost.SendOptions.Tag である。
type completeTag struct {
	con *consoleState
	seq uint64
}

// cancelCompletion は、組の補完の一覧を閉じ、答えを待っている問い合わせを取り消す。
func (e *Editor) cancelCompletion(con *consoleState) {
	con.comp.Close()
}

// consoleCompleted は、console/complete の答え r を、問い合わせた組（t.con）に当てる（FR-297）。
// その組がもう無いか、最後に送った問い合わせの答えでなければ捨てる。失敗した答え（誤り、OK が false）なら一覧を閉じる。
// 送った後に入力の行の中身かカーソルが変わっていれば捨てる（変わるたびに次を送っているので、その答えを待つ）。
// ext.ConsoleCompletionItem.Validate を通らない候補は、ログに残して捨てる。
// console/complete の答えには「候補は途中まで」の印が無いので、いつも途中までとして当てる（中身が変わるたびに問い合わせ直す）。
//
// req: FR-297
func (e *Editor) consoleCompleted(t completeTag, r *exthost.QueryResult) {
	f := e.findConsole(t.con)
	if f == nil {
		return
	}
	c := &t.con.comp
	if !c.Settle(t.seq) {
		return
	}
	var res ext.ConsoleCompleteResult
	if err := r.Decode(&res); err != nil || !res.OK {
		if err != nil {
			e.log.Warn("console/complete が失敗した", "extension", f.ext, "err", err)
		}
		c.Close()
		return
	}
	text, at := consoleLine(f.contentOf(t.con).bs)
	if !c.Asked(text, at) {
		return
	}
	items := make([]complete.Item, 0, len(res.Items))
	for _, it := range res.Items {
		if err := it.Validate(text, at); err != nil {
			e.log.Warn("console/complete の候補を捨てた", "extension", f.ext, "label", it.Label, "err", err)
			continue
		}
		items = append(items, complete.Item{Label: it.Label, Text: it.Text, Start: it.Start, End: it.End, Kind: it.Kind})
	}
	c.Apply(text, at, items, true)
}

// findConsole は、組の状態 con を中身に持つ部品（ポップアップかペイン。切り替えの部品の見えていない子を含む）を返す。無ければ nil である。
func (e *Editor) findConsole(con *consoleState) *floatState {
	for _, cv := range e.clients {
		if cv.detached {
			continue
		}
		v := e.viewOf(cv)
		for _, f := range append([]*floatState{v.float}, v.panes...) {
			if f != nil && f.contentOf(con) != nil {
				return f
			}
		}
	}
	return nil
}

// contentOf は、部品 f の中身のうち、組の状態が con のものを返す。無ければ nil である。
func (f *floatState) contentOf(con *consoleState) *floatContent {
	for _, ct := range f.contents() {
		if ct.con == con {
			return ct
		}
	}
	return nil
}

// consoleMenuShown は、組 f の入力の行の補完の一覧を出しているかを返す。フォーカスが入力の行にあり、インサートモードで、
// 絞り込んだ候補が 1 つ以上あり、それが今の入力の行の中身とカーソルに合わせたものであるときだけ出す。
func (e *Editor) consoleMenuShown(f *floatState) bool {
	con := f.con
	if con == nil || !con.complete || !f.focused || con.outFocus {
		return false
	}
	st := f.bs.state
	if st.Mode() != command.ModeInsert || st.Replaying() {
		return false
	}
	return con.comp.Shown(f.bs.buf.Line(0), st.Cursor().Byte)
}

// acceptCompletion は、組 f の補完の一覧で選んでいる候補を入力の行に入れ、一覧を閉じる（FR-297）。
// 候補の範囲（答えを求めたときの中身の中の位置）を今の中身の位置へ移し（complete.State.Accept）、その範囲を候補の入れる文字列で
// 置き換えて、カーソルを入れた文字列の後ろに置く。入れる文字列の改行は空白に替える（consoleInputText）。
// 入れた後の中身では問い合わせない（入れたことで一覧が出直さないため。blink.cmp と同じ）。
//
// req: FR-297
func (e *Editor) acceptCompletion(f *floatState) {
	c := &f.con.comp
	p := c.Accept()
	// 置き換えを、カーソルの前を消す <BS>、カーソルの後ろを消す <Del>、入れる文字の列のキーとして State に解釈させ、受けたキー
	// （<CR> か <C-y>）の記録をそのキーの列に置き換える（command.State.SubstituteKey）。マクロの再生とドットリピートは、答えを待たずに
	// 入れた文字列をそのまま入れる（PR #428 のレビューの裁定要 1 へのオーケストレータの決め。blink.cmp の dot_repeat に近い）。
	record, keys := complete.ReplaceKeys(p.Text, p.Start, p.At, p.End, consoleInputText(p.Item.InsertText()), consoleCompleteUnits)
	f.bs.state.SubstituteKey(record, keys)
	c.Seen(f.bs.buf.Line(0), f.bs.state.Cursor().Byte)
}

// completeAfterKey は、補完を引き受けた組 f で、キーの処理の後に、入力の行の中身かカーソルが変わっていれば補完を決め直す（FR-297）。
// インサートモードでなくなったら一覧を閉じる。インサートモードで、中身が変わり、カーソルの前が空白でも入力の行の先頭でもなければ
// 問い合わせる。中身が変わらずにカーソルだけが動いたときと、カーソルの前が空白か先頭なら、一覧を閉じる（complete.State.AfterKey）。
// 再生中は問い合わせない（completeKey）。履歴をたどった中身と、送った後の空の中身では問い合わせない（setConsoleInput が覚える）。
//
// req: FR-297
func (e *Editor) completeAfterKey(f *floatState) {
	con := f.con
	if con == nil || !con.complete {
		return
	}
	st := f.bs.state
	text, at := consoleLine(f.bs)
	active := st.Mode() == command.ModeInsert && !con.outFocus && !st.Replaying()
	if next, _ := con.comp.AfterKey(text, at, active); next == complete.FollowRequest {
		e.requestCompletion(f)
	}
}

// noteConsoleInput は、本体が組の入力の行の中身を替えた（履歴をたどった、送って空にした）ことを補完に知らせる。
// 一覧を閉じ、その中身を最後に見た中身として覚えて、次のキーの処理の後に問い合わせないようにする。
func (e *Editor) noteConsoleInput(con *consoleState, text string) {
	if !con.complete {
		return
	}
	con.comp.Reset(text, len(text))
}

// uiConsoleMenu は、組 f の入力の行の補完の一覧の描画の入力を作る。出していなければ nil である。
func (e *Editor) uiConsoleMenu(f *floatState) *ui.CompletionMenu {
	if !e.consoleMenuShown(f) {
		return nil
	}
	cm := f.con.comp.Menu()
	m := &ui.CompletionMenu{
		ID:        f.id<<32 | cm.ID,
		Selected:  cm.Selected,
		Start:     cm.Start,
		MaxHeight: e.options.Get(option.CompletionMenuHeight).Int(),
		// 打った語は、最初の候補の置き換える範囲の始まりからカーソルまでの文字である（その先頭の候補の文字を色で示す）。
		Match: cm.Typed,
	}
	hasKind := false
	for _, it := range cm.Items {
		m.Items = append(m.Items, it.Label)
		m.Kinds = append(m.Kinds, it.Kind)
		hasKind = hasKind || it.Kind != ""
	}
	if !hasKind {
		m.Kinds = nil
	}
	return m
}
