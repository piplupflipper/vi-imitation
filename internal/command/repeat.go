package command

import (
	"github.com/piplupflipper/vi-imitation/internal/command/ex"
	"github.com/piplupflipper/vi-imitation/internal/command/target"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
)

// この節は、直前の操作を繰り返すための値（.、;、n、&、@@、囲みの文字の I が読む値）を、確定した値と、処理の途中の値に分ける（FR-58、#1269）。
//
// 確定した値（Repeat）は Shared が 1 つ持つ。State の入口（Feed、Execute など）は、処理を始めるときに確定した値を複製し（repeatWork）、
// 処理の間はその複製だけを読み書きする。書いた項目は、その場で確定する（confirm）。
// 拡張機能の結果か外部のコマンドを待つために止めた処理は、自分の repeatWork を Deferred と ReplaySegment に持たせる。
// 続きは、どの State で実行しても、止めたときの値を使う。待つ間に別の client が確定した値は、止めた処理に混ざらない。
//
// 止めた処理が後から書いた値は、待つ間に確定した新しい値を上書きしない。処理には、利用者が始めた順の番号（repeatWork.order）を付け、
// 番号が今の値より古くないときだけ確定する。番号は、操作を確定させたキー（dw なら w、入力なら <Esc>）を受けたときに付ける。
//
// マクロの再生の途中の変更は、再生の中の . だけが読む途中の値なので、確定しない。再生が終わるか止まったときに、再生した値（@a）を確定する
// （endReplay）。検索、f、:s などは、再生の中で書いても、その場で確定する。

// repeatValues は、直前の操作を繰り返すための値の組である。指している先の値は、作った後に書き換えないので、組は代入で複製できる。
type repeatValues struct {
	// last は、直前の検索のパターン、一致の色を消した状態、直前の :s である。State.Ex.Last がこれを指す。
	last ex.Last
	// searchBackward は、直前の検索（/、?、*、#）が後ろ向きだったかである。n と N の向きを決める。
	searchBackward bool
	lastFind       target.Find

	// ドットリピート（FR-06）。
	dot *editcmd.Command
	// lastChange は、再生（@a）ではない直前の変更である。マクロの再生の置き場の初期値にする（FR-57）。
	// dot が再生ではない値の間は、dot より古いことがある（再生の始まりと終わりの noteChange で追いつく）。
	lastChange *editcmd.Command
	dotVisual  visualExtent
	// dotLines は、インサートモードの入力の記録をドットリピートの対象にしたときの、入力の位置を置いた行の範囲の大きさである（FR-141）。
	dotLines dotLines

	lastPlayed rune // @@ が再生するレジスター
	// lastSurrounds は、直前に入力欄で入力した囲みである（囲みの文字の I。FR-488）。
	lastSurrounds lastSurrounds
}

// repeatItem は、repeatValues のうち、一緒に確定する値の組である。
type repeatItem int

const (
	itemChange     repeatItem = iota // dot、lastChange、dotVisual、dotLines
	itemSearch                       // last.Pattern、searchBackward
	itemCleared                      // last.Cleared
	itemSubstitute                   // last.Substitute
	itemFind                         // lastFind
	itemPlayed                       // lastPlayed
	itemAdded                        // lastSurrounds.added
	itemSearched                     // lastSurrounds.searched

	repeatItems = int(itemSearched) + 1
)

// copyItem は、from の項目 item を v に入れる。
func (v *repeatValues) copyItem(item repeatItem, from *repeatValues) {
	switch item {
	case itemChange:
		v.dot, v.lastChange, v.dotVisual, v.dotLines = from.dot, from.lastChange, from.dotVisual, from.dotLines
	case itemSearch:
		v.last.Pattern, v.searchBackward = from.last.Pattern, from.searchBackward
	case itemCleared:
		v.last.Cleared = from.last.Cleared
	case itemSubstitute:
		v.last.Substitute = from.last.Substitute
	case itemFind:
		v.lastFind = from.lastFind
	case itemPlayed:
		v.lastPlayed = from.lastPlayed
	case itemAdded:
		v.lastSurrounds.added = from.lastSurrounds.added
	case itemSearched:
		v.lastSurrounds.searched = from.lastSurrounds.searched
	}
}

// Repeat は、確定した、直前の操作を繰り返すための値である。Shared が 1 つ持つ。
type Repeat struct {
	repeatValues
	// order は、項目ごとの、値を書いた処理の番号（repeatWork.order）である。
	order [repeatItems]uint64
	// issued は、最後に付けた番号である。
	issued uint64
	// running は、実行中の処理の値である。処理の外では nil である（begin）。
	running *repeatWork
}

// repeatWork は、実行中か、待つために止めた処理 1 つが持つ、直前の操作を繰り返すための値である。
type repeatWork struct {
	repeatValues
	// order は、利用者が処理を始めた順の番号である。止めて続けても変わらない。
	order uint64
	// replaying は、マクロの再生の途中であることを表す。itemChange を確定しない。
	replaying bool
	// rereading は、回数の無い . が、再生でない変更を繰り返している途中であることを表す。対象を読んで同じ変更を行うだけで、
	// 新しく決めてはいないので、itemChange を確定しない。
	rereading bool
}

// newWork は、確定した値の複製から、新しい番号の処理の値を作る。
func (r *Repeat) newWork() *repeatWork {
	r.issued++
	return &repeatWork{repeatValues: r.repeatValues, order: r.issued}
}

// clone は、w の複製を返す。期限 0 で保留した操作は、同じキーの列の続きの操作が w を書き換えても、保留したときの値で実行し直す。
func (w *repeatWork) clone() *repeatWork {
	c := *w
	return &c
}

// begin は、処理を始める。State の入口で呼び、take で終える。
// w は、止めた処理を続けるときの、その処理の値である。nil なら、新しい処理として始める。
//
// ほかの State の処理の中で呼ばれた（キーの一覧で選んだキーを、ポップアップの State の KeyHook から元のタブの State へ渡すとき。
// internal/editor の feedRow）なら、同じ利用者の操作の一部なので、外側の処理の値を一緒に使う。
func (s *State) begin(w *repeatWork) {
	r := &s.confirmed
	if w == nil {
		if w = r.running; w == nil {
			w = r.newWork()
		}
	}
	s.res = Result{}
	s.work, s.outerWork, r.running = w, r.running, w
	s.useValues(&w.repeatValues)
}

// end は、処理を終える。take が呼ぶ。
func (s *State) end() {
	s.confirmed.running = s.outerWork
	s.work, s.outerWork = nil, nil
	s.useValues(&s.confirmed.repeatValues)
}

// useValues は、この State が読み書きする値を v にする。処理の間は repeatWork、ほかのときは確定した値である。
func (s *State) useValues(v *repeatValues) {
	s.repeatValues = v
	s.Ex.Last = &v.last
}

// confirm は、書いたばかりの項目 item を、ほかの処理が書いた値より新しければ確定する。再生の途中の変更（itemChange）は確定しない。
// 呼ぶのは、値を新しく決めた項目だけである。前の値を読むだけの操作（n、N、;、,、回数の無い .、@@）が、読んだ項目を確定すると、
// 止まっている処理が後から決める値を、読んだだけの古い値が退ける。
//
// req: FR-58
func (s *State) confirm(item repeatItem) {
	r, w := &s.confirmed, s.work
	switch {
	case w == nil: // 入口の外から書いた（SetLastSearch）。確定した値に直に書いてある。
		r.issued++
		r.order[item] = r.issued
	case item == itemChange && (w.replaying || w.rereading):
	case w.order >= r.order[item]:
		r.order[item] = w.order
		r.copyItem(item, &w.repeatValues)
	}
}

// confirmLast は、Ex コマンドが書いた項目 item を確定する（ex.State.Recorded）。
func (s *State) confirmLast(item ex.LastItem) {
	switch item {
	case ex.LastPattern:
		s.confirm(itemSearch)
	case ex.LastCleared:
		s.confirm(itemCleared)
	case ex.LastSubstitute:
		s.confirm(itemSubstitute)
	}
}

// endReplay は、いちばん外側の再生が終わるか、失敗で止まったときに呼び、ドットリピートの対象を確定する。
// 待つためか別のバッファへ移るために止めた（suspendsReplay）なら、再生は続くので何もしない。
//
// req: FR-57, FR-58
func (s *State) endReplay() {
	if !s.work.replaying || suspendsReplay(s.res.Err) {
		return
	}
	s.work.replaying, s.work.rereading = false, false
	s.confirm(itemChange)
}

// segmentsWork は、再生の残り segs が運ぶ、止めた処理の値を返す。無ければ nil を返す。
// 呼び出し側（internal/editor の selectedReplayRest）が先頭に足した区切りは値を持たないので、持っている最初のものを返す。
func segmentsWork(segs []ReplaySegment) *repeatWork {
	for _, seg := range segs {
		if seg.work != nil {
			return seg.work
		}
	}
	return nil
}
