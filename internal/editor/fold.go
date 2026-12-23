package editor

import (
	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/fold"
)

// 折りたたみ（fold/set と、za などの開閉。基本設計 6.7 の「折りたたみ」。FR-464、FR-465、FR-467）。
//
// 範囲と開閉の状態は、バッファごとに 1 つの表（bufferState.folds。fold.Table）に持つ。拡張機能ごとの一覧の重ね方、開閉の引き継ぎ、
// 隠した行を除いた行の数え方は、internal/fold が受け持つ。ここでは、届いた一覧を版の番号でずらすか捨て、編集に合わせてずらし、
// 描画（ui.Frame.Folds）と操作（command.State.Folds）へ同じ表を渡す。
//
//   - 版の番号の扱いと、消す契機（拡張機能が止まった、バッファを拡張機能へ送らなくなった、名前の無い空のバッファを使い回した）は、
//     折り返さない塊（nowrap.go）と同じである
//   - 使うのは、client の画面のバッファの表示領域だけである。見比べの間と、ポップアップとプレビューの中のバッファでは、表を渡さない
//     （すべて開いているものとして描く。shownFolds、stateFolds）。見比べを終えると、始める前の開閉の状態に戻る

// setFolds は、fold/set の一覧を、diagnostic/set と同じ規則で、バージョン番号に応じてずらすか捨てて持つ（displayEdits）。
// 空の一覧はその組の範囲を消す。拡張機能へ送っていないバッファの一覧は捨てる（withheldBuffer）。
//
// 閉じている範囲は、新しい一覧で最後の行が下へ動くと広がる。見えていたカーソルの行がそれで隠れるときは、その範囲を開く
// （入力の途中で構文木が崩れて範囲が広がっても、打っている行を隠さないため）。
//
// req: FR-464
func (e *Editor) setFolds(extID string, p ext.FoldSetParams) {
	bs := e.findBuffer(p.Buffer)
	if bs == nil || e.withheldBuffer(p.Buffer) {
		return
	}
	if _, ok := bs.displayEdits(p.Version, len(p.Folds) == 0); !ok {
		return
	}
	// 空の一覧は、覚えている変更より古くても受けるので、変更が引けなくてよい。
	chs, _ := bs.changesSince(uint64(p.Version))
	if bs.folds == nil {
		if len(p.Folds) == 0 {
			return
		}
		bs.folds = &fold.Table{}
	}
	spans := make([]fold.Span, 0, len(p.Folds))
	for _, r := range p.Folds {
		start, end := shiftFoldSpan(r.StartLine, r.EndLine, chs...)
		spans = append(spans, fold.Span{Start: start, End: end})
	}
	line := bs.state.Cursor().Line
	_, hidden := bs.folds.ClosedAt(line)
	bs.folds.Set(extID, spans, bs.buf.LineCount())
	if !hidden {
		bs.folds.Reveal(line)
	}
}

// shiftFoldSpan は、折りたためる行の範囲 [start, end) を、変更 chs の編集で順にずらした範囲を返す。
// 折り返さない塊（shiftLineSpan）と同じ規則に、折りたたみだけの次の 2 つを足す。
//
//   - 範囲の最後の行の行末への挿入（最後の行の上の o、最後の行の下への貼り付け、アンドゥでの行の戻し）で足した行は、範囲に入れない。
//     Neovim 0.12.5 の折りたたみと同じである。中の行の行末と、最後の行の途中への挿入では、範囲が広がる
//   - 範囲の最初の行が、その前から始まる編集で行ごと置き換わったら、範囲は空にする（残る行が無いため）。範囲の終わりが編集の後ろに
//     残ると、編集の始まりの行から始まる別の範囲になり、置き換えた部分の全体を隠してしまうためである（整形で複数の関数をまとめて置き換えたとき）。
//     最初の行の途中で終わる編集なら、残った部分の行を最初の行にする
//
// req: FR-464
func shiftFoldSpan(start, end int, chs ...buffer.Change) (int, int) {
	s, e, lost := buffer.Position{Line: start}, buffer.Position{Line: end}, false
	for _, ch := range chs {
		for i, ed := range ch.Edits {
			appended := ed.Range.Start == ed.Range.End && ch.AtLineEnd(i) && e.Byte == 0 && ed.Range.Start.Line == e.Line-1
			if !appended {
				e = shiftEnd(e, ed)
			}
			if ed.Range.Start.Less(s) && s.Less(ed.Range.End) {
				if s.Line == ed.Range.End.Line {
					s = ed.Range.End
				} else {
					lost = true
				}
			}
			s = shiftPos(s, ed)
		}
	}
	if e.Byte > 0 {
		e.Line++
	}
	if lost {
		e.Line = s.Line
	}
	return s.Line, max(e.Line, s.Line)
}

// shiftAllFolds は、バッファ bs の折りたためる範囲を、適用した変更 ch の編集に合わせてずらす（shiftFoldSpan）。
// ずらし終えたバージョン番号（foldVersion）より前の変更は、もうずらしてあるので何もしない（隠した範囲の shiftAllConceals と同じ。
// State は、処理中のキーの列が変えたテキストの上で、commitChange より先に行を数える。stateFolds）。
//
// req: FR-464
func (bs *bufferState) shiftAllFolds(ch buffer.Change) {
	if ch.After <= bs.foldVersion {
		return
	}
	bs.foldVersion = ch.After
	bs.folds.Shift(func(start, end int) (int, int) { return shiftFoldSpan(start, end, ch) })
}

// removeFolds は、拡張機能 extID の折りたためる範囲を消す。隠していた行は見えるようになる。
//
// req: FR-464
func (bs *bufferState) removeFolds(extID string) {
	if bs.folds != nil {
		bs.folds.Remove(extID)
	}
}

// clearFolds は、バッファ bs のすべての折りたためる範囲を消す。
func (bs *bufferState) clearFolds() {
	bs.folds = nil
	bs.foldVersion = 0
}

// shownFolds は、バッファ bs を client の画面の表示領域に描くときの、折りたたみの表を返す。範囲が無いか、見比べの間なら nil である。
//
// req: FR-465
func (e *Editor) shownFolds(bs *bufferState) *fold.Table {
	if bs.folds.Empty() {
		return nil
	}
	if s, _ := e.diffOf(bs); s != nil {
		return nil
	}
	return bs.folds
}

// stateFolds は、State st のバッファ bs の折りたたみの表を返す口（command.State.Folds）を返す。
// 表示領域が client の画面のバッファでない State（ポップアップとプレビューの中）では nil を返す。
// 処理中の Feed がバッファへ適用した変更（State.PendingChanges）で、範囲を先にずらしてから返す（shiftAllFolds）。
func (e *Editor) stateFolds(bs *bufferState, st *command.State) func() *fold.Table {
	return func() *fold.Table {
		if bs.folds.Empty() || !onScreen(st) {
			return nil
		}
		for _, ch := range st.PendingChanges() {
			bs.shiftAllFolds(ch)
		}
		return e.shownFolds(bs)
	}
}
