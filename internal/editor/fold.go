package editor

import (
	"slices"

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
// 閉じている範囲は、新しい一覧で最後の行が下へ動くと広がる。カーソルの行が閉じた範囲に入るときは、一覧の前の状態で分ける。
//
//   - 閉じた範囲に入っていなかったなら、カーソルの行から始まる範囲も含めて開く。入力の途中で構文木が崩れて範囲が広がっても、打っている行と
//     その後ろの行を隠さないためである。閉じた関数を cc で 1 行に書き直すと、表には閉じた印だけが残る。閉じ括弧の無い関数の範囲が
//     ファイルの最後まで伸びた一覧が届くと、利用者が閉じていない後ろの行まで、印を引き継いで閉じてしまう
//   - 閉じた範囲に入っていたなら、見えるまで外側から 1 段ずつ開き、カーソルの行から始まる範囲は閉じたまま残す（command.State の
//     ShowCursorLine）
//
// req: FR-464, FR-468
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
		spans = append(spans, fold.Span{Start: r.StartLine, End: r.EndLine})
	}
	line := bs.state.Cursor().Line
	_, closed := bs.folds.ClosedAt(line)
	bs.folds.Set(extID, fold.ShiftSpans(spans, foldEdits(chs...)), bs.buf.LineCount())
	if !closed {
		bs.folds.Reveal(line)
	}
	bs.state.ShowCursorLine()
}

// foldEdits は、変更 chs の編集を、折りたためる範囲をずらす形（fold.Edit）に直して、適用した順に並べる。
func foldEdits(chs ...buffer.Change) []fold.Edit {
	var out []fold.Edit
	for _, ch := range chs {
		out = slices.Grow(out, len(ch.Edits))
		for i, ed := range ch.Edits {
			s, end := ed.Range.Start, ed.Range.End
			// 編集の終わりの位置は、置き換えた後のテキストの終わりへ動く。
			n := shiftPos(end, ed)
			out = append(out, fold.Edit{
				Start: fold.Pos{Line: s.Line, Byte: s.Byte}, End: fold.Pos{Line: end.Line, Byte: end.Byte},
				NewEnd: fold.Pos{Line: n.Line, Byte: n.Byte}, AtLineEnd: ch.AtLineEnd(i),
			})
		}
	}
	return out
}

// shiftAllFolds は、バッファ bs の折りたためる範囲を、適用した変更 ch の編集に合わせてずらす（ずらす規則は fold.Table の ShiftEdits）。
// ずらし終えたバージョン番号（foldVersion）より前の変更は、もうずらしてあるので何もしない（隠した範囲の shiftAllConceals と同じ。
// State は、処理中のキーの列が変えたテキストの上で、commitChange より先に行を数える。stateFolds）。
//
// req: FR-464
func (bs *bufferState) shiftAllFolds(ch buffer.Change) {
	if ch.After <= bs.foldVersion {
		return
	}
	bs.foldVersion = ch.After
	if bs.folds != nil {
		bs.folds.ShiftEdits(foldEdits(ch))
	}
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
// 使える範囲が 1 つも無い（Empty）間もずらす。編集で 2 行に満たなくなった閉じた範囲は、続く編集で行が増えると、閉じたまま戻るためである。
func (e *Editor) stateFolds(bs *bufferState, st *command.State) func() *fold.Table {
	return func() *fold.Table {
		if bs.folds == nil || !onScreen(st) {
			return nil
		}
		// マクロの再生はキーのたびにここを呼ぶ。ずらし終えた変更を先頭から見直すと、変更の数の 2 乗の時間がかかるので、後ろから探す。
		chs := st.PendingChanges()
		i := len(chs)
		for i > 0 && chs[i-1].After > bs.foldVersion {
			i--
		}
		for _, ch := range chs[i:] {
			bs.shiftAllFolds(ch)
		}
		return e.shownFolds(bs)
	}
}
