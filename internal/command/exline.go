package command

import (
	"errors"
	"strings"

	"github.com/piplupflipper/vi-imitation/internal/command/ex"
)

// この節は、"|" で区切った Ex コマンドの行を、左から 1 件ずつ実行する（FR-08）。
//
// 保存、終了、ファイルを開くといった動作（ex.Action）は、呼び出し側（internal/editor）が行う。動作を求めるコマンドを 1 件実行したら、
// 右のコマンドは、動作が成り立った後に、その時点のカーソルのあるバッファの State で実行する。続け方は 2 つある。
//
//   - 再生の外: 動作と行（Result.Line）を返して戻る。呼び出し側が、動作の後に ContinueLine で続ける
//   - マクロの再生の途中: 動作を Navigator.RunActions でその場で行い、そのまま続ける。別のバッファへ移ったら、行の残りを、再生の残りの
//     先頭の区切り（ReplaySegment.Line）にして止まり、移った先の State の ContinueReplay が続ける
//
// 動作が失敗したか、コマンドが誤りになったら、右のコマンドは実行しない（Vim と同じ）。

// ExLine は、実行の途中の Ex コマンドの行である。続きを実行する State に引き継ぐ値を、行（ex.Line）に足したものである。
type ExLine struct {
	*ex.Line
	// work は、行の実行に使うドットリピートの値、直前の検索などである（repeat.go）。権限を上げた書き出しを待つ間に、別の client の操作で
	// 替わっていても、続きは止めたときの値を使う。
	work *repeatWork
	// undo は、この行が最後に編集したバッファに作ったアンドゥの単位である。続きの編集を同じ単位へつなぎ、1 回の u で戻す
	// （Vim 9.1 の :s/a/b/|w|s/c/d/ と同じ）。
	undo replayUndo
	// pushed は、この行の削除を、レジスターの履歴に積んだかである。2 回目からは、積む代わりに履歴の先頭を置き換える（基本設計 4.5）。
	pushed bool
}

// newExLine は、コマンドラインの文字列 cmdline を実行する行を返す。
func newExLine(cmdline string) *ExLine { return &ExLine{Line: ex.NewLine(cmdline)} }

// runCommandLine は、コマンドラインで確定した文字列 line を Ex コマンドとして実行し、結果をカーソルとレジスターと Result に反映する。
func (s *State) runCommandLine(line string) {
	if strings.TrimLeft(line, ": \t") == "" {
		return
	}
	s.runLine(newExLine(line))
}

// ContinueLine は、Result.Line で返した行 l の残りを、この State のバッファで続ける。
// 呼び出し側は、Result.Actions の動作がすべて成り立った後に、カーソルのあるバッファの State で呼ぶ。動作が失敗したら呼ばない。
//
// req: FR-08
func (s *State) ContinueLine(l *ExLine) Result {
	s.begin(l.work)
	s.runLine(l)
	return s.take()
}

// runLine は、行 l のコマンドを左から順に実行する。次のどれかで戻る。
//
//   - 行が終わったか、コマンドか動作が失敗した
//   - 呼び出し側の動作を待つ（Result.Line に l を入れる）
//   - 別のバッファへ移った（ErrBufferSwitched。再生の途中なら Result.Remaining に、ほかのときは Result.Line に l を入れる）
//
// 行の編集（後に置いた拡張機能のコマンドの編集を含む。:s/a/X/|dup.line）は、アンドゥの 1 単位にまとめる
// （Vim 9.1 で :s/a/X/|Dup y の後の u 1 回で両方が戻るのと同じ）。動作を挟んでも、間にほかの編集（保存の前の整形など）が入らなければ、
// 同じ単位へつなぐ。期限 0 で保留した拡張機能のコマンドの結果は、届いたときに別の単位で適用する。
//
// req: FR-07, FR-08
func (s *State) runLine(l *ExLine) {
	start := s.buf.UndoSeq()
	if l.undo.buf != s.buf {
		s.buf.BeginUndoGroup()
	} else if s.buf.JoinUndoGroup(l.undo.join.tip) { // つなげなくても、新しいグループを開く
		start = l.undo.join.start
	}
	defer func() {
		s.buf.EndUndoGroup()
		l.work, l.undo = s.work, replayUndo{}
		if tip := s.buf.UndoTip(); tip > start {
			l.undo = replayUndo{buf: s.buf, join: undoJoin{tip: tip, start: start}}
		}
	}()
	for {
		res, err := ex.Execute(s.buf, &s.Ex, s.cursor.Line, l.Line)
		s.applyExResult(l, res, err)
		switch {
		case errors.Is(s.res.Err, ErrBufferSwitched) && l.More():
			if s.playDepth > 0 {
				s.res.Remaining = append(s.res.Remaining, ReplaySegment{Line: l, Depth: s.playDepth, undo: s.playUndo, work: s.work})
			} else {
				s.res.Line = l
			}
			return
		case s.res.Err != nil:
			return
		case len(s.res.Actions) > 0 && (s.playDepth == 0 || s.Navigator != nil):
			s.res.Line = l
			return
		case !l.More():
			return
		}
	}
}
