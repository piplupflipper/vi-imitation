package command

import (
	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command/target"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/fold"
)

// 閉じた範囲の上の移動（FR-468）と編集（FR-469）の規則である。基本設計 6.7 の「閉じた範囲の上の移動と編集」に対応する。
//
// カーソルは、隠した行（閉じた範囲の 2 行目から）に置いたままにしない。操作の後に隠した行にあれば、範囲を開くか、残る行へ移す（settleFold）。
//
//   - 範囲を開くのは、検索、%、横の移動、単語と段落の移動、ジャンプリスト、アンドゥとリドゥ、拡張機能による移動（JumpTo）と、
//     インサートモードである。j、k、gj、gk、gg、G とスクロールでは開かない（Neovim 0.12.5 の 'foldopen' の既定と同じ分け方）
//   - Neovim は、マクロの再生の中の移動では開かない。ここでは再生でも開く。打ったときに開いて 1 行を消した dd が、再生では範囲の全体を消すことを避けるためである
//
// 編集は、行単位なら閉じた範囲の全体を対象にし、文字単位なら範囲を開いてから、カーソルの文字から行う。
//
//   - 行単位の対象（dd、dj、dG、dip、行単位のビジュアルモードなど）は、両端を閉じた範囲の端まで広げる（wholeSpan、wholeFolds）。
//     > と < と gc は行に働くので、文字単位の対象（gcw など）でも行の範囲を同じく広げる（foldLineOperators）
//   - 文字単位の対象（dw、di{、d/pat など）は、閉じた範囲が無いときと同じ範囲に働き、一部だけが掛かる閉じた範囲を開く（openPartial）。
//     全体が掛かる範囲は、見えている行ごと消えるか変わるので、開かない
//
// Neovim は、文字単位の対象も閉じた範囲の全体に広げる（閉じた関数の上の x が関数を消す）。ほかに変えた所は docs/vim-differences.md にある。
// 変えたのは、Neovim の動きでは、見えていない行だけか、色の付いた行と違う行が書き換わる所である。

// foldKeepMotions は、着いた先の閉じた範囲を開かない本体のモーションである。
var foldKeepMotions = map[string]bool{
	"down": true, "up": true, "display-down": true, "display-up": true, "file-start": true, "file-end": true,
}

// foldOpenActions は、カーソルのある閉じた範囲を開く、対象を取らない本体の操作である。
// インサートモードへ移る操作はモードで（settleFold）、1 文字の編集（x など）は編集の前に（openCursorFold）開くので、ここには無い。
var foldOpenActions = map[string]bool{
	"undo": true, "redo": true, "jump-older": true, "jump-newer": true,
}

// foldLineOperators は、対象の行の全体に働く本体のオペレーターである。文字単位の対象でも、閉じた範囲の全体に広げる。
var foldLineOperators = map[string]bool{
	"indent": true, "dedent": true, "comment": true, "join": true, "join-keep-spaces": true,
}

// lineOperator は、cmd のオペレーターが foldLineOperators のどれかを返す。
func lineOperator(cmd editcmd.Command) bool {
	return cmd.Operator.Builtin() && foldLineOperators[cmd.Operator.ID]
}

// opensFold は、成り立った操作 cmd が、カーソルのある閉じた範囲を開くかを返す。before は、操作の前のカーソルである。
// % は、Neovim と同じく、別の行へ移ったときだけ開く。
//
// req: FR-468
func (s *State) opensFold(cmd editcmd.Command, before buffer.Position) bool {
	switch cmd.Kind {
	case editcmd.KindMotion:
		switch t := cmd.Target; {
		case t.Kind != editcmd.TargetMotion:
			return false
		case !t.Ref.Builtin():
			return true
		case t.Ref.ID == "match-pair":
			return s.cursor.Line != before.Line
		default:
			return !foldKeepMotions[t.Ref.ID]
		}
	case editcmd.KindAction:
		return cmd.Action.Builtin() && foldOpenActions[cmd.Action.ID]
	case editcmd.KindOperator, editcmd.KindRecordStart, editcmd.KindRecordStop, editcmd.KindPlay, editcmd.KindRepeat:
	}
	return false
}

// settleFold は、カーソルが閉じた範囲にあるときに、範囲を開くか、カーソルを残る行へ移す。操作を 1 つ終えるたびに呼ぶ。
//
//   - open が true か、インサートモードなら、カーソルの行が見えるまで開く（残る行にあっても開く。Vim の zv）
//   - 文字単位のビジュアルモードで隠した行にあれば、選択の端を動かさないように開く。コマンドラインモードの間も、打ち終えた後に働く位置を
//     動かさないように開く
//   - それ以外で隠した行にあれば、残る行の望みの列へ移す
//
// req: FR-468
func (s *State) settleFold(open bool) {
	t := s.folds()
	f, ok := t.ClosedAt(s.cursor.Line)
	if !ok {
		return
	}
	hidden := s.cursor.Line != f.Start
	switch {
	case open || s.mode == ModeInsert || hidden && (s.mode == ModeVisual || s.mode == ModeCommandLine):
		t.Reveal(s.cursor.Line)
	case hidden:
		s.cursorToLine(f.Start)
	}
}

// ShowCursorLine は、カーソルが隠した行にあれば、その行が見えるまで、範囲を外側から 1 段ずつ開く。残る行にあれば何もしない。
// 操作によらずに範囲がカーソルの行を隠したとき（新しい一覧や外からの編集で範囲が広がった、見比べを終えて閉じた範囲が戻った）に使う。
//
// カーソルの行から始まる範囲は、閉じたまま残す。閉じた 1 行と見て打っている行単位の操作（V> の後の d など）が、開いた範囲の最初の行だけに
// 働くのを避けるためである。
//
// req: FR-468, FR-469
func (s *State) ShowCursorLine() {
	for t := s.folds(); t.Head(s.cursor.Line) != s.cursor.Line; {
		t.Open(s.cursor.Line, 1)
	}
}

// openCursorFold は、カーソルの行の閉じた範囲を開く。カーソルの文字から働く編集（x、X、r、~、文字単位の p など）が、編集の前に呼ぶ。
//
// req: FR-469
func (s *State) openCursorFold() { s.folds().Reveal(s.cursor.Line) }

// openPartial は、これから編集する範囲 r の一部だけが掛かる閉じた範囲を、掛かる行が見えるまで 1 段ずつ開く。全体が掛かる範囲は開かない。
// linewise なら、r を始まりの行から終わりの行までの行の全体とみなす。
// joins は、r を消すと、r の終わりの後のテキストが始まりの行につながる操作（d、c など）かである。文字単位の r が行の先頭で終わるとき、
// つながるならその行の範囲も開き、つながらないなら（y、gu など。行の先頭から消すときも）前の行までとみなす。
//
// req: FR-469
func (s *State) openPartial(r buffer.Range, linewise, joins bool) {
	t := s.folds()
	if !t.Folded() {
		return
	}
	end := r.End
	if !linewise && end.Byte == 0 && end.Line > r.Start.Line && (r.Start.Byte == 0 || !joins) {
		end = s.lineEnd(end.Line - 1)
	}
	covers := func(f fold.Span) bool {
		first, last := f.Start, min(f.End-1, s.lastLine())
		if linewise {
			return r.Start.Line <= first && last <= end.Line
		}
		return !pos(first, 0).Less(r.Start) && !end.Less(s.lineEnd(last))
	}
	for _, l := range []int{r.Start.Line, end.Line} {
		for {
			f, ok := t.ClosedAt(l)
			if !ok || covers(f) {
				break
			}
			t.Open(l, 1)
		}
	}
}

// joinsLines は、cmd のオペレーターを文字単位の範囲に働かせると、範囲の終わりの後のテキストが始まりの行につながりうるかを返す（openPartial）。
// 拡張機能のオペレーターは、何をするかが分からないので true にする。
func joinsLines(cmd editcmd.Command) bool {
	if !cmd.Operator.Builtin() {
		return true
	}
	switch cmd.Operator.ID {
	case "yank", "toggle-case", "lowercase", "uppercase":
		return false
	}
	return true
}

// wholeFolds は、行 first から last まで（両端を含む）を、両端の行を含む閉じた範囲の全体まで広げて返す。
//
// req: FR-469
func (s *State) wholeFolds(first, last int) (int, int) {
	t := s.folds()
	if f, ok := t.ClosedAt(first); ok {
		first = f.Start
	}
	if f, ok := t.ClosedAt(last); ok {
		last = min(f.End-1, s.lastLine())
	}
	return first, last
}

// wholeSpan は、行単位の対象 sp の両端を、閉じた範囲の全体まで広げて返す。始まりが閉じた範囲の行なら、始まりは範囲の最初の行の先頭にする
// （yy の後のカーソルと、アンドゥの後のカーソルが行の先頭になる。Neovim 0.12.5 と同じ）。
//
// req: FR-469
func (s *State) wholeSpan(sp target.Span) target.Span {
	if _, ok := s.folds().ClosedAt(sp.Start.Line); ok {
		sp.Start.Byte = 0
	}
	sp.Start.Line, sp.End.Line = s.wholeFolds(sp.Start.Line, sp.End.Line)
	sp.End.Byte = min(sp.End.Byte, len(s.line(sp.End.Line)))
	return sp
}

// foldSpan は、行単位でないモーションかテキストオブジェクトから求めた対象 sp に、閉じた範囲の規則を当てる。
// 行に働くオペレーター（foldLineOperators）で、行の範囲が閉じた範囲に掛かれば、範囲の全体の行単位の対象にして返す。
// それ以外は、一部だけが掛かる閉じた範囲を開き、対象は変えない。排他的な対象が行単位になったもの（d} や d/pat。`:help exclusive`）も、
// 広げると移動先より後ろの行まで消すので、広げずに開く。
//
// req: FR-469
func (s *State) foldSpan(cmd editcmd.Command, sp target.Span) target.Span {
	r := sp.Range(s.buf)
	if !lineOperator(cmd) {
		s.openPartial(r, sp.Kind == target.Linewise, joinsLines(cmd))
		return sp
	}
	first, last := r.Start.Line, lastTouched(r, sp.Kind == target.Linewise)
	if f, l := s.wholeFolds(first, last); f != first || l != last {
		return s.wholeSpan(target.Span{Start: sp.Start, End: pos(l, 0), Kind: target.Linewise})
	}
	return sp
}

// lastTouched は、範囲 r を行で数えたときの最後の行を返す。文字単位の r が次の行の先頭で終わるなら、その行は数えない（opShift と同じ）。
func lastTouched(r buffer.Range, linewise bool) int {
	if !linewise && r.End.Byte == 0 && r.End.Line > r.Start.Line {
		return r.End.Line - 1
	}
	return r.End.Line
}

// foldRegion は、ビジュアルモードの選択（とそのドットリピート）の範囲 rg に、foldSpan と同じ規則を当てる。
// 行単位の rg は、作るとき（visualRegion、regionFromExtent）に広げてある。
//
// req: FR-469
func (s *State) foldRegion(cmd editcmd.Command, rg region) region {
	switch {
	case rg.linewise:
	case !lineOperator(cmd):
		s.openPartial(rg.r, false, joinsLines(cmd))
	default:
		if f, l := s.wholeFolds(rg.r.Start.Line, rg.endLine); f != rg.r.Start.Line || l != rg.endLine {
			rg.r = buffer.Range{Start: pos(f, 0), End: s.lineEnd(l)}
			rg.linewise, rg.endLine = true, l
			if rg.start.Line != f {
				rg.start = rg.r.Start
			}
		}
	}
	return rg
}

// motionFolds は、cmd のモーションの解決に渡す折りたたみの表（target.Request.Folds）を返す。
//
// 移動だけのとき、行単位のモーション（j、G など）と、行に働くオペレーターの対象では、表をそのまま渡す（Neovim と同じ動き）。
// 文字単位のオペレーターの対象（dw、d/pat など）では nil を渡し、閉じた範囲が無いときと同じ範囲にする。
// ただし { と } は、カーソルが行の最初の空白でない文字かそれより前にあれば行の範囲になる（`:help exclusive`）ので、表を渡す。
// 閉じた関数の上の d} は、関数の中の空の行で止まらずに、関数の全体と、その後の段落の終わりまでを消す。
//
// req: FR-469
func (s *State) motionFolds(cmd editcmd.Command) *fold.Table {
	if cmd.Kind != editcmd.KindOperator || lineOperator(cmd) {
		return s.folds()
	}
	switch cmd.Target.Ref.ID {
	case "down", "up", "file-start", "file-end":
		return s.folds()
	case "display-down", "display-up":
		if s.ScreenLines == nil || !s.ScreenLines.Wrap() {
			return s.folds() // j と k と同じ、行単位のモーションである
		}
	case "paragraph-prev", "paragraph-next":
		if s.cursor.Byte <= leadingBlanks(s.line(s.cursor.Line)) {
			return s.folds()
		}
	}
	return nil
}

// belowFold は、カーソルの行 l の下に行を足す操作（o と、行単位の p）が、すぐ下に足す行を返す。l が閉じた範囲の行なら範囲の最後の行、
// そうでなければ l である。範囲の最後の行にするときは、アンドゥの後のカーソルもその行へ戻す（Neovim 0.12.5 の o と同じ）。
//
// req: FR-469
func (s *State) belowFold(l int) int {
	_, last := s.wholeFolds(l, l)
	if last != l {
		// 呼び出し側は、足した後に clearUndoCursor を呼ぶ。
		s.markUndoCursor(s.clampPos(pos(last, s.cursor.Byte)))
	}
	return last
}

// closedFoldInEx は、Ex コマンドの範囲を閉じた範囲の端まで広げるための口（ex.State.ClosedFold）である。
// pending は、同じコマンドラインの前のコマンドが適用した変更（:d|d の 1 つ目の :d など）で、範囲の表をずらしてから引くために使う。
//
// req: FR-469
func (s *State) closedFoldInEx(line int, pending []buffer.Change) (first, last int, ok bool) {
	s.exChanges = pending
	defer func() { s.exChanges = nil }()
	f, ok := s.folds().ClosedAt(line)
	return f.Start, min(f.End-1, s.lastLine()), ok
}

// editsCursorFold は、編集の列 eds（前から順に当てる）が、カーソルのある閉じた範囲の一部だけを変えるかを返す。
// 範囲の行の番号を、編集ごとに増えた行の数だけずらしながら見る。
func (s *State) editsCursorFold(eds []buffer.Edit) bool {
	f, ok := s.folds().ClosedAt(s.cursor.Line)
	if !ok {
		return false
	}
	first, last := f.Start, f.End-1
	touched := false
	for _, ed := range eds {
		r := ed.Range
		switch before := r.End.Line < first || r.End == pos(first, 0); {
		case r.Start.Line > last:
		case before:
			n := textEnd(r.Start, ed.Text).Line - r.End.Line
			first, last = first+n, last+n
		case r.Start.Line <= first && r.Start.Byte == 0 && r.End.Line > last:
			return false // 範囲の全体を置き換える
		default:
			touched = true
			last += textEnd(r.Start, ed.Text).Line - r.End.Line
		}
	}
	return touched
}
