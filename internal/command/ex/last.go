package ex

import "github.com/piplupflipper/vi-imitation/internal/pattern"

// Last は、Execute の呼び出しをまたいで残る、直前に使ったパターンと直前の :s である。Vim ではエディタ全体に 1 つの値である。
// 呼び出し側（internal/command）が持ち、State.Last で指させる。Execute は、この中身を Vim と同じ時機に更新する。
// 書き換えるのは State の UsePattern などで、書き換えるたびに State.Recorded を呼ぶ。
type Last struct {
	// Pattern は、直前に使った検索のパターン（Go の regexp の文法）である。
	// :s、:g、"/pat/" のアドレスで使ったものを記録し、空のパターン（:s//x/）はこれを使う。ノーマルモードの / と n と共有する。
	// コンパイルに失敗したパターンは記録しない。
	// * と # が決めたパターンであること（pattern.Pattern.Word）も一緒に持つので、写すときは値のまま写す（FR-476）。
	Pattern pattern.Pattern
	// Cleared は、:search.clearHighlight（別名 :nohlsearch）で一致の色を消した状態である（FR-138）。
	// nil なら消していない。パターンを使う操作（UsePattern）が nil に戻す。値は作った後に書き換えない。
	// 値は、消したときの設定の search.highlight の回数で、設定し直せば回数が変わって消した状態が効かなくなる（HighlightPattern）。
	// 設定の値ではないので、消しても search.highlight の値は変わらない。
	Cleared *ClearedHighlight
	// Substitute は、直前の :s のパターン、置換の文字列、フラグである。:s を一度も実行していなければ nil である。値は作った後に書き換えない。
	// 置換の文字列の ~ はこの Replacement に置き換わる。& と :&& は未実装だが、この値を使う想定である。
	Substitute *Substitution
}

// LastItem は、Last の項目である（State.Recorded の引数）。
type LastItem int

// Last の項目。
const (
	LastPattern    LastItem = iota // Last.Pattern
	LastCleared                    // Last.Cleared
	LastSubstitute                 // Last.Substitute
)

// last は、State.Last を返す。nil なら空の値を作る。
func (st *State) last() *Last {
	if st.Last == nil {
		st.Last = &Last{}
	}
	return st.Last
}

// recorded は、Last の項目 item を書き換えたことを、State.Recorded で呼び出し側へ知らせる。
func (st *State) recorded(item LastItem) {
	if st.Recorded != nil {
		st.Recorded(item)
	}
}
