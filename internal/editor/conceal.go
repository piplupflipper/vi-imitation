package editor

import (
	"maps"
	"math"
	"slices"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// 拡張機能が隠した範囲（conceal/set。基本設計 6.1 の「隠した範囲」。FR-367〜FR-373）。
//
// 持ち方は仮想テキスト（virtualtext.go）と同じく、拡張機能とバッファの組ごとに ui.ConcealLayer で持ち（bufferState.concealLayers）、
// バッファの全体の並び（bufferState.concealView。ui.Conceals）を、描画と列の数え方（lineLayout）と、カーソルを隠した文字に置かない規則
// （command.State.Conceal。concealQuery）に渡す。
//
//   - 一覧が届いたら、その拡張機能の ConcealLayer だけを作り直す。版の番号の扱いは診断と同じで、古い版の一覧は今の版へずらす（displayEdits）
//   - 編集のたびに、どの ConcealLayer も、編集の範囲の行だけをずらし、後ろの行は行の番号を足す（commitChange の shiftAllConceals）
//   - 拡張機能が止まったとき（clearExtension）、バッファを拡張機能へ送らなくなったとき（clearWithheld）、名前の無い空のバッファを
//     使い回したとき（replaceBuffer）は消す。仮想テキストと同じ契機である

// setConceals は、conceal/set の一覧を、diagnostic/set と同じ規則で、バージョン番号に応じてずらすか捨てて持つ（displayEdits）。
// 空の一覧はその組の一覧を消す。持ったかを返す。拡張機能へ送っていないバッファの一覧は捨てる（withheldBuffer）。
//
// req: FR-367
func (e *Editor) setConceals(extID string, p ext.ConcealSetParams) bool {
	bs := e.findBuffer(p.Buffer)
	if bs == nil || e.withheldBuffer(p.Buffer) {
		return false
	}
	eds, ok := bs.displayEdits(p.Version, len(p.Conceals) == 0)
	if !ok {
		return false
	}
	if len(p.Conceals) == 0 {
		bs.removeConceals(extID)
		return true
	}
	bs.concealHide = markHide(bs.concealHide, extID, hidesInInsert(p.HideModes))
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
	if bs.concealLayers == nil {
		bs.concealLayers = map[string]*ui.ConcealLayer{}
	}
	bs.concealLayers[extID] = l
	bs.concealVersion = bs.buf.Version()
	bs.setConcealLayers()
	bs.concealArrived()
	return true
}

// concealArrived は、バッファ bs の隠した範囲の一覧が届いた後に、そのバッファの State のカーソルが隠した文字の上にあれば、見える文字へ移す
// （command.State.ConcealChanged。FR-374）。バッファをタブに持つ client は 1 つで（FR-62）、カーソルは bs.state の 1 つなので、
// それを移せば、そのバッファを見ている client のカーソルを移したことになる。
//
// req: FR-374
func (bs *bufferState) concealArrived() {
	if bs.state != nil && bs.concealView != nil {
		bs.state.ConcealChanged()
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
	if len(bs.concealLayers) == 0 {
		return
	}
	changed := false
	for _, l := range bs.concealLayers {
		for _, ed := range ch.Edits {
			if l.ApplyEdit(ed) {
				changed = true
			}
		}
	}
	if changed {
		bs.concealView.Changed()
		if bs.concealInsert != nil {
			bs.concealInsert.Changed()
		}
	}
}

// removeConceals は、拡張機能 extID の隠した範囲を消す。消すものが無ければ何もしない。
func (bs *bufferState) removeConceals(extID string) {
	if _, ok := bs.concealLayers[extID]; !ok {
		return
	}
	delete(bs.concealLayers, extID)
	delete(bs.concealHide, extID)
	bs.setConcealLayers()
}

// clearConceals は、バッファ bs のすべての隠した範囲を消す。
func (bs *bufferState) clearConceals() {
	bs.concealLayers = nil
	bs.concealView = nil
	bs.concealHide = nil
	bs.concealInsert = nil
	bs.concealVersion = 0
}

// setConcealLayers は、拡張機能ごとの ConcealLayer を、拡張機能の ID の順に並べて concealView にする。
// 隠した範囲が無くなれば concealView を nil にする（隠した範囲の無いバッファの描画と移動は、今までと同じ道を通る）。
// インサートモードの窓では使わない一覧（concealHide）があれば、それを除いた並びを concealInsert にする（hidemode.go。FR-382）。
// 2 つの表は同じ ConcealLayer を指すので、編集でずらすのは 1 回で済む（shiftAllConceals）。
func (bs *bufferState) setConcealLayers() {
	layers := make([]*ui.ConcealLayer, 0, len(bs.concealLayers))
	var shown []*ui.ConcealLayer
	for _, id := range slices.Sorted(maps.Keys(bs.concealLayers)) {
		layers = append(layers, bs.concealLayers[id])
		if !bs.concealHide[id] {
			shown = append(shown, bs.concealLayers[id])
		}
	}
	bs.concealView = setConcealView(bs.concealView, layers)
	if len(bs.concealHide) > 0 {
		bs.concealInsert = setConcealView(bs.concealInsert, shown)
	} else {
		bs.concealInsert = nil
	}
}

// setConcealView は、c（nil なら新しく作る）の並びを layers にして返す。隠した範囲が無ければ nil を返す。
func setConcealView(c *ui.Conceals, layers []*ui.ConcealLayer) *ui.Conceals {
	if c == nil {
		c = &ui.Conceals{}
	}
	c.SetLayers(layers)
	if c.Empty() {
		return nil
	}
	return c
}

// concealQuery は、State st のバッファ bs の隠した文字の問い合わせ（command.State.Conceal）を、隠した範囲の表につなぐ口である。
// 隠すのは client の画面のバッファの表示領域だけ（lineLayout）なので、ポップアップとプレビューの中の State では何も隠さない。
// インサートモードの State では、インサートモードの窓で使わない一覧を除いた表（shownConceals）を引く（FR-382）。
// モードは引くたびに見るので、1 回の Feed の中で <Esc> でインサートモードを抜けた後のキー（マクロの続き、まとめて届いたキー）は、
// 除いていた一覧も使う。
type concealQuery struct {
	bs *bufferState
	st *command.State
}

// view は、st のモードで使う隠した範囲の表を返す。無ければ nil である。
func (q concealQuery) view() *ui.Conceals {
	return q.bs.shownConceals(q.st.Mode() == command.ModeInsert)
}

// Active は、隠した文字が 1 つでもありうるかを返す。
func (q concealQuery) Active() bool {
	return q.view() != nil && onScreen(q.st)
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
