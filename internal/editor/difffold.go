package editor

import (
	"fmt"
	"slices"

	"github.com/piplupflipper/vi-imitation/internal/diff"
	"github.com/piplupflipper/vi-imitation/internal/fold"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// 見比べの間の折りたたみ（FR-507、FR-508。基本設計 6.8 の「見比べの間の折りたたみ」）。
//
// 見比べの組（diffSession）は、両側の折りたたみの表の組（fold.Pair）を持つ。どの行を隠すかは internal/fold の pair.go が決める。
// ここでは、次のことを行う。
//
//   - 差分を計算するたびに、両側の行と画面の行の対応（diff.Layout）を渡す（setFoldRows）
//   - 閉じた範囲を 1 行に詰めた画面の行の並び（diff.Layout.Fold）を作り、詰め物の数（ui.Diff.Fill）と、両側のそろえ（syncSession）に使う
//   - 片側の開閉でもう片側のカーソルが隠れたら、残る行へ移す（settleDiffCursors）
//   - 変更の無い行の並びをまとめて開閉する（foldUnchanged。FR-533）。状態は fold.Pair が持つので、組を作り直すと、すべて開いた状態に戻る
//
// 行の数を変える編集の後、差分を計算し直すまでは、両側の対応が古い。その間は、隠した行を編集に合わせてずらした表と、前の詰め物で描く。
// 途中の版の差分が届いても、閉じた範囲があれば使わない。今の行と対応しないので、隠す行を決められないためである（diffBuilt）。

// startFolds は、組 s の折りたたみを、すべて開いた状態で始める。
//
// req: FR-507
func (e *Editor) startFolds(s *diffSession) {
	s.shiftPendingFolds()
	s.folds = fold.NewPair(s.bs[0].folds, s.bs[1].folds, func() { e.freshDiff(s) })
	for i, bs := range s.bs {
		bs.diffFolds = s.folds.Table(i)
	}
}

// shiftPendingFolds は、両側の範囲を、処理中の Feed がバッファへ適用した変更で、先にずらす（bufferState の shiftPendingFolds）。
// 表示の無いバッファには、処理中の Feed が無い。
func (s *diffSession) shiftPendingFolds() {
	for _, bs := range s.bs {
		if v := bs.view; v != nil {
			bs.shiftPendingFolds(v.state)
		}
	}
}

// setFoldRows は、今のテキストで計算した差分の、両側の行の対応を、折りたたみに渡す。
func (s *diffSession) setFoldRows() {
	s.shiftPendingFolds()
	var unchanged []fold.Span
	for _, u := range s.layout[0].Unchanged(diffFoldContext) {
		unchanged = append(unchanged, fold.Span(u))
	}
	s.keepCursors(func() { s.folds.SetRows(s.layout[0], s.layout[1], unchanged...) })
}

// diffFoldContext は、変更の無い行の並びをまとめて閉じるときに、変更のある行の前後に残す行の数である。
// Vim と Neovim の foldmethod=diff の既定（'diffopt' の context を書かないとき）と同じ 6 行にする。
const diffFoldContext = 6

// foldUnchanged は、組 s の変更の無い行の並びを、両側でまとめて閉じる。閉じた並びが画面に 1 つでもあれば、代わりにすべて開く。
// 結果を、読み込んでいる client のメッセージの行に出す。隠れた行にあるカーソルは、打った側は command.State が、もう片側は
// settleDiffCursors が、残る行へ移す。
//
// req: FR-533
func (e *Editor) foldUnchanged(s *diffSession) {
	text := "変更の無い行を閉じました"
	switch {
	case s.folds.HidesUnchanged():
		s.folds.OpenUnchanged()
		text = "変更の無い行を開きました"
	case len(s.res.Hunks) == 0:
		text = "違いが無いので、変更の無い行を閉じません"
	case !s.folds.CloseUnchanged():
		text = fmt.Sprintf("閉じる行がありません（変更の前後 %d 行は残します）", diffFoldContext)
	}
	e.message = infoMessage(text)
}

// keepCursors は、利用者の開閉でなく範囲が変わる処理 f を行い、f が両側のカーソルの行を隠したら、範囲を開く。規則は setFolds と同じである。
// f の前から隠れていたカーソルは、もう片側の開閉で隠れたものなので、開かない（settleDiffCursors が残る行へ移す）。
// f による範囲の変化だけでは、もう片側のカーソルを合わせ直さない（syncSession）。
//
// req: FR-468, FR-507
func (s *diffSession) keepCursors(f func()) {
	if !s.toggled() {
		defer s.noteFolds()
	}
	var closed, hidden [2]bool
	for i, bs := range s.bs {
		line := bs.cursor().Line
		var g fold.Span
		g, closed[i] = s.folds.Table(i).ClosedAt(line)
		hidden[i] = closed[i] && g.Start != line
	}
	f()
	for i, bs := range s.bs {
		t, line := s.folds.Table(i), bs.cursor().Line
		switch {
		case !closed[i]:
			t.Reveal(line)
		case !hidden[i]:
			t.Show(line)
		}
	}
}

// toggled は、閉じた範囲の並びが、最後に noteFolds を呼んだときから変わったかを返す。何も開閉しない zR では変わらない。
func (s *diffSession) toggled() bool {
	return s.lastFold != s.folds.Gen() && !slices.Equal(s.lastGroups, s.folds.Groups())
}

// noteFolds は、今の閉じた範囲の並びを、toggled が比べる相手にする。
func (s *diffSession) noteFolds() {
	if s.lastFold != s.folds.Gen() {
		s.lastFold, s.lastGroups = s.folds.Gen(), append(s.lastGroups[:0], s.folds.Groups()...)
	}
}

// settleSide は、もう片側のカーソルを合わせ直さない開閉を、toggled から除く。op は操作中の client である。隠れたカーソルを移す前に呼ぶ。
//
// 合わせ直すのは、もう片側のカーソルが前に合わせた行にあり、合わせた側で利用者が開閉したときだけである。もう片側で移動した後に合わせ直すと、
// 利用者が選んだ行から動く。syncSession は、片側が入力の途中か別のタブを出している間は途中で戻るので、ここで描くたびに確かめる。
//
// req: FR-507
func (s *diffSession) settleSide(op *clientView) {
	d := s.lastSide
	if d >= 0 && s.bs[1-d].cursor().Line != s.lastCur[1-d] {
		d = -1
	}
	s.lastSide = d
	if d < 0 || s.bs[d].tabOwner() != op {
		s.noteFolds()
	}
}

// settleDiffCursors は、閉じた範囲の隠した行にあるカーソルを、残る行へ移す。片側の開閉で、もう片側のカーソルが隠れたときに働く。描く前に呼ぶ。
// もう片側の client が入力の途中（viewIdle が false）なら移さない。インサートモードなどで打っていた位置を変えないためで、
// 次のキーを処理した後に、その側の State が範囲を開くか残る行へ移す（command.State の settleFold）。
//
// req: FR-507
func (e *Editor) settleDiffCursors() {
	for _, s := range e.diff.sessions {
		s.settleSide(e.op)
		if !s.folds.Folded() {
			continue
		}
		for _, bs := range s.bs {
			idle := true
			if c := bs.tabOwner(); c != nil && c.attached() {
				e.withView(c, func(e session) { idle = e.cur != bs.view || e.viewIdle() })
			}
			if idle {
				bs.leaveHidden()
			}
		}
	}
}

// shown は、side の側の、閉じた範囲を 1 行に詰めた画面の行の並びと、描画に渡す色と詰め物を返す。並びの行の番号は、見えている行の番号
// （fold.Table の Index）である。閉じた範囲が無ければ、差分の計算の結果のままである。
//
// req: FR-507
func (s *diffSession) shown(side int) (diff.Layout, *ui.Diff) {
	if !s.folds.Folded() {
		return s.layout[side], s.view[side]
	}
	// Groups は s.layout の画面の行で決めたものである。対応が古い間も、次の結果を入れるまでは、どちらも前のままである。
	if s.foldedGen != s.folds.Gen() {
		s.foldedGen = s.folds.Gen()
		closed := make([]diff.Span, len(s.folds.Groups()))
		for i, g := range s.folds.Groups() {
			closed[i] = diff.Span(g)
		}
		for i := range s.folded {
			l, fills := s.layout[i].Fold(closed)
			s.folded[i], s.foldedView[i] = l, &ui.Diff{Lines: s.view[i].Lines, Fill: fills}
		}
	}
	return s.folded[side], s.foldedView[side]
}

// shownRow は、side の側の表示の最初の行 top と、その上に見せている詰め物の数 fill から、最初の画面の行の番号（隠した行を除く）を返す。
func (s *diffSession) shownRow(side, top, fill int) int {
	l, _ := s.shown(side)
	return l.Row(min(s.folds.Table(side).Index(top), l.Lines-1)) - fill
}

// shownLine は、shownRow の逆で、画面の行 row に出る行と、その上の詰め物の数を返す（diff.Layout の LineAtRow）。
func (s *diffSession) shownLine(side, row int) (line, fill int) {
	l, _ := s.shown(side)
	line, fill = l.LineAtRow(row)
	return s.folds.Table(side).Line(line), fill
}

// mapCursor は、from の側のカーソルの行 line に対応する、もう片側の行を返す。line が閉じた範囲にあれば、もう片側のその範囲の残る行である。
//
// req: FR-507
func (s *diffSession) mapCursor(from diff.Side, line int) int {
	to := from.Other()
	if s.folds.Valid() {
		if g, ok := s.folds.GroupAt(s.layout[from].Row(line)); ok {
			if start, stop := s.layout[to].LinesIn(g.Start, g.End); start < stop {
				return start
			}
		}
	}
	return s.folds.Table(int(to)).Head(s.res.MapLine(from, line))
}

// showHunk は、i 番目の塊の始まりの画面の行と、side の側でカーソルを置く行 line が見えるまで、閉じた範囲を開く（]c と [c）。
//
// req: FR-508
func (s *diffSession) showHunk(i int, side diff.Side, line int) {
	s.folds.ShowRow(s.layout[side].HunkRows(i).Start)
	s.folds.Table(int(side)).Show(line)
}

// hidesHunk は、i 番目の塊の全体が隠れているかを返す。do と dp は、隠れた塊を対象にしない。
//
// 閉じた行の上の do と dp（diff.Result の HunkAt）が選ぶのは、残る行に掛かる塊か、そのすぐ上の塊だけである。残る行に掛かる塊は、
// 隠した行へ続いていても対象にする（Neovim 0.12.5 と同じ）。ここで除くのは、閉じた範囲のすぐ下の行の上で選ばれる、範囲の末尾の塊である。
//
// req: FR-507
func (s *diffSession) hidesHunk(i int) bool {
	h := s.layout[0].HunkRows(i)
	g, ok := s.folds.GroupAt(h.Start)
	return ok && h.Start > g.Start && h.End <= g.End
}
