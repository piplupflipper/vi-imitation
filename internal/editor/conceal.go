package editor

import (
	"math"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// 拡張機能が隠した範囲（conceal/set。基本設計 6.1 の「隠した範囲」。FR-367〜FR-373）。
//
// 持ち方は仮想テキスト（virtualtext.go）と同じく、拡張機能とバッファの組ごとに ui.ConcealLayer で持ち（bufferState.conceals。displayLayers）、
// バッファの全体の並び（その view。ui.Conceals）を、描画と列の数え方（lineLayout）と、カーソルを隠した文字に置かない規則
// （command.State.Conceal。concealQuery）に渡す。
//
//   - 一覧が届いたら、その拡張機能の ConcealLayer だけを作り直す。版の番号の扱いは診断と同じで、古い版の一覧は今の版へずらす（displayEdits）
//   - 編集のたびに、どの ConcealLayer も、編集の範囲の行だけをずらし、後ろの行は行の番号を足す（commitChange の shiftAllConceals）
//   - 拡張機能が止まったとき（clearExtension）、バッファを拡張機能へ送らなくなったとき（clearWithheld）、名前の無い空のバッファを
//     使い回したとき（replaceBuffer）は消す。仮想テキストと同じ契機である

// setConceals は、conceal/set の一覧を、diagnostic/set と同じ規則で、変更 chs でずらして持つ（receiveDisplay）。
// 空の一覧はその組の一覧を消す。
//
// req: FR-367
func (bs *bufferState) setConceals(extID string, p ext.ConcealSetParams, chs []buffer.Change) {
	if len(p.Conceals) == 0 {
		bs.removeConceals(extID)
		return
	}
	eds := changeEdits(chs)
	// 古い版の位置は、ずらす前は今の行の数より後ろの行を指しうるので、行の数で切るのはずらした後にする。
	lines := bs.buf.LineCount()
	if len(eds) > 0 {
		lines = math.MaxInt
	}
	rs := make([]buffer.Range, len(p.Conceals))
	for i, c := range p.Conceals {
		rs[i] = fromExtRange(c.Range)
	}
	l := ui.NewConcealLayer(rs, lines)
	for _, ed := range eds {
		l.ApplyEdit(ed)
	}
	l.Clip(bs.buf.LineCount())
	bs.concealVersion = bs.buf.Version()
	bs.conceals.put(extID, l, hidesInInsert(p.HideModes))
	bs.concealArrived()
}

// concealArrived は、バッファ bs の隠した範囲の一覧が届いた後に、そのバッファの State のカーソルが隠した文字の上にあれば、見える文字へ移す
// （command.State.ConcealChanged。FR-374）。バッファをタブに持つ client は 1 つで（FR-62）、カーソルは表示の State の 1 つなので、
// それを移せば、そのバッファを見ている client のカーソルを移したことになる。
// 表示が無ければ、届いたことだけを覚え、表示を作ったときに移す（newView）。
//
// req: FR-374
func (bs *bufferState) concealArrived() {
	switch {
	case bs.view == nil:
		bs.concealLater = true
	case bs.conceals.view != nil:
		bs.view.state.ConcealChanged()
	}
}

// shiftAllConceals は、バッファ bs のすべての拡張機能の隠した範囲を、適用した変更 ch の編集に合わせてずらす。
//
// req: FR-367
//
// 範囲をずらし終えたバージョン番号（concealVersion）より前の変更は、もうずらしてあるので何もしない。commitChange は Feed が戻った後に
// 呼ばれるが、State はキーを解釈し終えた時点（Feed の中）で隠した文字を引く（concealQuery）ので、そこで先にずらすためである。
func (bs *bufferState) shiftAllConceals(ch buffer.Change) {
	if ch.After <= bs.concealVersion {
		return
	}
	bs.concealVersion = ch.After
	if len(bs.conceals.layers) == 0 {
		return
	}
	changed := false
	for _, l := range bs.conceals.layers {
		for _, ed := range ch.Edits {
			if l.ApplyEdit(ed) {
				changed = true
			}
		}
	}
	if changed {
		bs.conceals.changed()
	}
}

// removeConceals は、拡張機能 extID の隠した範囲を消す。消すものが無ければ何もしない。
func (bs *bufferState) removeConceals(extID string) { bs.conceals.remove(extID) }

// clearConceals は、バッファ bs のすべての隠した範囲を消す。
func (bs *bufferState) clearConceals() {
	bs.conceals.clear()
	bs.concealVersion = 0
}

// concealQuery は、表示 bs の State st の隠した文字の問い合わせ（command.State.Conceal）を、隠した範囲の表につなぐ口である。
// 隠すのは client の画面のバッファの表示領域だけ（lineLayout）なので、ポップアップとプレビューの中の State では何も隠さない。
// インサートモードの State では、インサートモードの窓で使わない一覧を除いた表（shownConceals）を引く（FR-382）。
// モードは引くたびに見るので、1 回の Feed の中で <Esc> でインサートモードを抜けた後のキー（マクロの続き、まとめて届いたキー）は、
// 除いていた一覧も使う。
type concealQuery struct {
	bs *bufView
	st *command.State
}

// view は、st のモードで使う隠した範囲の表を返す。無ければ nil である。
func (q concealQuery) view() *ui.Conceals {
	return q.bs.shownConceals(q.st.Mode() == command.ModeInsert)
}

// Active は、隠した文字が 1 つでもありうるかを返す。
func (q concealQuery) Active() bool {
	return q.view() != nil && q.bs.onScreen()
}

// Hidden は、n 行目（テキスト line）の byteOff の文字を隠しているかを返す。
// 処理中の Feed がバッファへ適用した変更（State.PendingChanges）で、範囲を先にずらしてから引く（shiftAllConceals）。
// State は編集のコマンドの後のカーソルを Feed の中で確かめる（FR-370）が、commitChange は Feed が戻った後に呼ばれるので、
// ずらさずに引くと、編集の前の範囲を編集の後のテキストに当ててしまう（PR #526 の再レビューの必須 1 の直しを、実物で確かめて見つけた）。
func (q concealQuery) Hidden(n int, line string, byteOff int) bool {
	if !q.Active() {
		return false
	}
	for _, ch := range q.st.PendingChanges() {
		q.bs.shiftAllConceals(ch)
	}
	c := q.view()
	return c != nil && c.Hidden(n, line, byteOff)
}
