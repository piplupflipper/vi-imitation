package editor

import (
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/snippet"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// スニペットの本文の挿入と、入力位置の移動（FR-494、FR-495。基本設計 6.3 の 2/2 の「#820 のスニペット」）。
//
// 本文がどこから来たかは知らない（planSnippet が、読んだ本文 snippet.Snippet と置き換える範囲だけを受け取る）。設定の JSON ファイルの
// スニペット（snippet.go）は insertSnippet で確定のキーの中で入れ、提供者の返すスニペットの候補（FR-496）は、解決の待ちと追加の編集を
// 挟むので、insertCandidate（insertcomplete.go）が同じ部品（planSnippet、startSnippet）で入れる。
//
// 入力位置は、バッファごとの移動の状態（snippetSession）の積み重ね（bufferState.snips）に持つ。スニペットの中で別のスニペットを確定すると
// 上に積み、内側の移動が終わると、外側の次の入力位置へ移れる。
//
//   - 位置のずらし方: バッファに入ったすべての編集（この client のキー、拡張機能の編集、整形）を、適用した順に commitChange から受けて
//     ずらす（shiftSnippets）。版と編集の履歴（editsSince）で後からずらす形は、履歴の上限（maxHistory）を超える編集で位置を失うので採らない。
//     ずらせない（置き換えた範囲の内側にあった）なら、移動を終える
//   - 終える条件: ほかに、利用者が本文の外を編集したとき（shift）と、カーソルを本文の範囲の外へ動かしたとき（settleSnippets）に終える
//   - 選んだ状態: 既定の文字列のある入力位置へ移ると、カーソルをその始まりに置き、文字列を選択の色で描く（snippetHighlights）。
//     モードはインサートモードのままで、文字を打つと、先に文字列を消してから入れる（snippetKey）。カーソルを動かすと解ける
//   - 記録: 挿入、既定の文字列の削除、移動は、command.State.SubstituteSnippet で今の入力の続きとして行う。アンドゥの単位とドットリピートの
//     記録は 1 つのままで、マクロには同じ結果になるキーの列を記録する。再生は、この状態を使わない

// maxSnippetNest は、積み重ねる移動の状態の数の上限である。超えたら、最も外側のものから捨てる。
const maxSnippetNest = 20

// snippetSession は、1 つのスニペットの入力位置の移動の状態である。
type snippetSession struct {
	// version は、位置が指すバッファの版である。
	version uint64
	// start と end は、入れた本文の範囲である。
	start, end buffer.Position
	// stops は、入力位置を移る順に並べたものである。cur は、いまの入力位置の添字である。
	stops []snippetStop
	cur   int
	// selected は、いまの入力位置の文字列を選んだ状態にしていることである（積み重ねの一番上だけ）。
	selected bool
	// done は、最後の入力位置へ移ったので、移動を終えたことである。最後の入力位置の文字列を選んだ状態の間だけ残る。
	done bool
	// lost は、位置をずらせなくなったか、利用者が本文の外を編集したので、移動を終えることである。次の settleSnippets が捨てる。
	lost bool
}

// snippetStop は、1 つの入力位置の範囲である。
type snippetStop struct {
	start, end buffer.Position
	// parent は、この入力位置を既定の文字列の中に持つ入力位置の添字で、無ければ -1 である。order は、本文に現れた順である。
	parent, order int
	// gone は、外側の入力位置の文字列を置き換えたか、端を含む範囲が書き換えられたので、無くなったことである。
	// 無くなった後の start と end はずらさないので、使わない。
	gone bool
}

// within は、i 番目の入力位置が、j 番目の入力位置の既定の文字列の中にある（同じものを含まない）かを返す。
func (s *snippetSession) within(i, j int) bool {
	for p := s.stops[i].parent; p >= 0; p = s.stops[p].parent {
		if p == j {
			return true
		}
	}
	return false
}

// next は、いまの入力位置から、dir が正なら次の、負なら前の入力位置の添字を返す。無ければ -1 である。
func (s *snippetSession) next(dir int) int {
	for i := s.cur + dir; i >= 0 && i < len(s.stops); i += dir {
		if !s.stops[i].gone {
			return i
		}
	}
	return -1
}

// shift は、適用した変更 ch で、位置をずらす（FR-495）。
//
// 位置のちょうど上に文字が入ったときは、いまの入力位置とそれを含む範囲（外側の入力位置、本文の全体）が入った文字を含み、
// 本文の中でいまの入力位置より前のものは前に、後ろのものは後ろに残す。隣り合う入力位置（$1$2）で打っても、入れ替わらない。
//
// foreign は、利用者のキーでない変更（拡張機能とほかの client の編集、補完の追加の編集）であることである。利用者の変更が、本文の範囲の外の
// 文字を書き換えたか、外に文字を入れたら、移動を終える（本文の端へ入れた文字は、本文の中とみなす）。カーソルの位置では見ない。
// 本文の先頭での <BS> は、外の文字を消した後も、カーソルが本文の先頭にあるためである。
//
// req: FR-495
func (s *snippetSession) shift(ch buffer.Change, foreign bool) {
	if s.lost || ch.After <= s.version {
		return
	}
	if ch.Before != s.version {
		s.lost = true
		return
	}
	s.version = ch.After
	stay := func(p *buffer.Position, ed buffer.Edit) { // ちょうど上に入った文字の前に残る
		if ed.Range.Start != ed.Range.End || ed.Range.Start != *p {
			*p = shiftPos(*p, ed)
		}
	}
	push := func(p *buffer.Position, ed buffer.Edit) { *p = shiftPos(*p, ed) } // 後ろへずれる
	for _, ed := range ch.Edits {
		inside := func(p buffer.Position) bool { return ed.Range.Start.Less(p) && p.Less(ed.Range.End) }
		outside := ed.Range.Start.Less(s.start) || s.end.Less(ed.Range.End)
		if inside(s.start) || inside(s.end) || (outside && !foreign) {
			s.lost = true
			return
		}
		stay(&s.start, ed)
		push(&s.end, ed)
		for i := range s.stops {
			t := &s.stops[i]
			if t.gone {
				continue
			}
			if inside(t.start) || inside(t.end) {
				if t.parent < 0 {
					s.lost = true
					return
				}
				t.gone = true
				if i == s.cur {
					s.selected = false // 範囲をもうずらさないので、選んだ状態を残すと、次に打った文字が別の文字を消す
				}
				continue
			}
			switch {
			case i == s.cur || s.within(s.cur, i):
				stay(&t.start, ed)
				push(&t.end, ed)
			case t.order < s.stops[s.cur].order:
				stay(&t.start, ed)
				stay(&t.end, ed)
			default:
				push(&t.start, ed)
				push(&t.end, ed)
			}
		}
	}
}

// shiftSnippets は、バッファ bs に適用した変更 ch で、入力位置をずらす。commitChange が、すべての変更について 1 回ずつ呼ぶ。
func (bs *bufferState) shiftSnippets(ch buffer.Change) {
	for _, s := range bs.snips {
		s.shift(ch, ch.After == bs.foreignEdit)
	}
}

// settleSnippets は、終わった移動を捨てる（FR-495）。キーを解釈する前（KeyHook）と、キーの処理の後（afterKey）に呼ぶ。
// インサートモードを抜けた、位置をずらせなかったか利用者が本文の外を編集した（shift）、カーソルが本文の範囲の外にある、
// 最後の入力位置へ移って選んだ状態も解けた、のどれかで終わる。
//
// カーソルが本文の始まりと終わりの位置ちょうどにあれば、中とみなす。範囲の外へ出たら終えるのは、Neovim 0.12.5 の
// runtime/lua/vim/snippet.lua の CursorMoved と CursorMovedI の処理と同じで、離れた行で打った <Tab> が入力位置へ戻らないようにする。
// Neovim は、本文の中で入力位置の外へ動いたときも終えるが、ここでは終えない。
// 利用者のキーでない編集（applyExternal）は、カーソルと本文の両端を同じ規則でずらすので、カーソルを範囲の外へ出さない。
//
// req: FR-495
func (bs *bufferState) settleSnippets() {
	if bs.snips == nil {
		return
	}
	if bs.state.Mode() != command.ModeInsert {
		bs.snips = nil
		return
	}
	cur, v := bs.state.Cursor(), bs.buf.Version()
	bs.snips = slices.DeleteFunc(bs.snips, func(s *snippetSession) bool {
		if s.selected && s.stops[s.cur].start != cur {
			s.selected = false
		}
		return s.lost || s.version != v || cur.Less(s.start) || s.end.Less(cur) || (s.done && !s.selected)
	})
	if len(bs.snips) == 0 {
		bs.snips = nil
	}
}

// topSnippet は、積み重ねの一番上の移動の状態を返す。無ければ nil である。
func (bs *bufferState) topSnippet() *snippetSession {
	if n := len(bs.snips); n > 0 {
		return bs.snips[n-1]
	}
	return nil
}

// insertSnippet は、インサートモードのカーソルの行の範囲 [start, end)（カーソルを含む）を、スニペットの本文 body で置き換え、
// 最初の入力位置へカーソルを置く（FR-494）。確定のキーの KeyHook の中で呼ぶ。範囲は空白を含んでよく、範囲の外の文字は消さない。
// 次の入力位置があれば、移動を始める。
//
// req: FR-494, FR-495
func (e *Editor) insertSnippet(bs *bufferState, body *snippet.Snippet, start, end int) {
	cur := bs.state.Cursor()
	p := planSnippet(bs.state, body, bs.buf.Line(cur.Line), start, cur.Byte, end)
	base := buffer.Position{Line: cur.Line, Byte: start}
	before := bs.buf.Version()
	bs.state.SubstituteSnippet(p.edit)
	if p.placed(bs, base, before) {
		bs.startSnippet(p, base)
	}
}

// snippetPlan は、1 行の範囲をスニペットの本文で置き換える変更である。解決を待ってから入れる候補（FR-425）は、待つ前に作って記録し、
// 待った後に同じものを入れる。
type snippetPlan struct {
	snippet.Expansion
	// edit は、範囲を消して本文を入れ、カーソルを最初の入力位置へ動かす変更である。
	edit command.SnippetEdit
}

// planSnippet は、行の中身 line の範囲 [start, end)（カーソル at を含む）を、本文 body で置き換える変更を作る。
func planSnippet(st *command.State, body *snippet.Snippet, line string, start, at, end int) *snippetPlan {
	x := body.Expand(st.SnippetLayout(line[:start]))
	return &snippetPlan{Expansion: x, edit: command.SnippetEdit{
		Before: utf8.RuneCountInString(line[start:at]),
		After:  utf8.RuneCountInString(line[at:end]),
		Text:   x.Text,
		Move:   -utf8.RuneCountInString(x.Text[x.Stops[0].Start:]),
	}}
}

// at は、本文の始まりを base に置いたときの、本文のバイトの位置 off のバッファの位置を返す。
func (p *snippetPlan) at(base buffer.Position, off int) buffer.Position {
	nl := strings.LastIndexByte(p.Text[:off], '\n')
	if nl < 0 {
		return buffer.Position{Line: base.Line, Byte: base.Byte + off}
	}
	return buffer.Position{Line: base.Line + strings.Count(p.Text[:off], "\n"), Byte: off - nl - 1}
}

// placed は、版 before のバッファ bs へ変更 p を行った直後に、本文が base に入り、カーソルが最初の入力位置にあるかを返す。
// 入れられなかったときの失敗は、State の結果が知らせる。
func (p *snippetPlan) placed(bs *bufferState, base buffer.Position, before uint64) bool {
	return bs.state.Cursor() == p.at(base, p.Stops[0].Start) && (bs.buf.Version() != before || p.Text == "")
}

// startSnippet は、バッファ bs の base から始まる、入れた本文 p の入力位置の移動を始める。カーソルは最初の入力位置にある。
// 次の入力位置も選ぶ文字列も無ければ、始めない。
//
// req: FR-494, FR-495
func (bs *bufferState) startSnippet(p *snippetPlan, base buffer.Position) {
	first := p.Stops[0]
	s := &snippetSession{
		version: bs.buf.Version(), start: base, end: p.at(base, len(p.Text)), selected: first.Start != first.End, done: len(p.Stops) == 1,
	}
	for _, t := range p.Stops {
		s.stops = append(s.stops, snippetStop{start: p.at(base, t.Start), end: p.at(base, t.End), parent: t.Parent, order: t.Order})
	}
	for _, o := range bs.snips {
		o.selected = false
	}
	if s.done && !s.selected {
		return
	}
	bs.snips = append(bs.snips, s)
	if n := len(bs.snips) - maxSnippetNest; n > 0 {
		bs.snips = slices.Delete(bs.snips, 0, n)
	}
}

// スニペットの入力位置を移るキー。
var (
	snippetNextKey = editcmd.Special(editcmd.CodeTab)
	snippetPrevKey = editcmd.Key{Code: editcmd.CodeTab, Mod: editcmd.ModShift}
)

// snippetKey は、バッファ bs の KeyHook で、補完の一覧が扱わなかったインサートモードのキー k を、入力位置の移動（FR-495）か、
// 既定の文字列を選んだ状態のキー（FR-494）として扱えれば扱い、true を返す。マクロとドットリピートの再生中は扱わない
// （記録に、扱った結果のキーの列が入っているため）。
//
//   - 次の入力位置が残っていれば、<Tab> で次の、<S-Tab> で前の入力位置へ移る。前が無い <S-Tab> は、元のキーとして働く
//   - 選んだ状態では、文字、<CR>、（移る先の無い）<Tab> は、選んだ文字列を消してから、元のキーとして入れる（false を返す）。
//     文字を消すキー（<BS>、<Del>、<C-w> など）は、選んだ文字列だけを消す
//
// req: FR-494, FR-495
func (e *Editor) snippetKey(bs *bufferState, k editcmd.Key) bool {
	st := bs.state
	if bs.snips == nil || st.Replaying() {
		return false
	}
	switch {
	case k == snippetNextKey && bs.jumpSnippet(1), k == snippetPrevKey && bs.jumpSnippet(-1):
		return true
	case st.DeletesInInsert(k):
		return bs.clearSnippetText()
	case k.Mod == 0 && (k.Code == editcmd.CodeRune || k.Code == editcmd.CodeEnter || k.Code == editcmd.CodeTab):
		if bs.clearSnippetText(k) && e.icomp != nil && e.icomp.bs == bs {
			// 補完には、消した後の中身から打ったものとして見せる（既定の文字列と同じ文字を打っても、候補を出すため）。
			cur := st.Cursor()
			e.icomp.comp.Seen(bs.buf.Line(cur.Line), cur.Byte)
		}
	}
	return false
}

// jumpSnippet は、dir が正なら次の、負なら前の入力位置へカーソルを移し、true を返す。移る先が無ければ何もせずに false を返す。
// 内側のスニペットの移動が終わっていれば、外側のものを移る。移った先に文字列があれば、選んだ状態にする（戻ったときは、打った文字列）。
// 最後の入力位置へ移ったら、移動を終える。
//
// req: FR-495
func (bs *bufferState) jumpSnippet(dir int) bool {
	st := bs.state
	for i, s := range slices.Backward(bs.snips) {
		to := s.next(dir)
		if s.done || (to < 0 && dir > 0) {
			continue
		}
		if to < 0 {
			return false
		}
		t := s.stops[to]
		st.SubstituteSnippet(command.SnippetEdit{Move: st.CharsBetween(st.Cursor(), t.start)})
		bs.snips = bs.snips[:i+1]
		s.cur, s.selected = to, t.start != t.end
		s.done = s.next(1) < 0
		return true
	}
	return false
}

// clearSnippetText は、いまの入力位置の文字列を選んだ状態なら、その文字列を消し、選んだ状態を解いて true を返す。
// after は、呼び出し側が続けて元のキーとして解釈させるキーで、マクロの記録の、消すキーの列の後ろに残す。
//
// req: FR-494
func (bs *bufferState) clearSnippetText(after ...editcmd.Key) bool {
	ed, ok := bs.takeSnippetText()
	if ok {
		bs.state.SubstituteSnippet(ed, after...)
	}
	return ok
}

// takeSnippetText は、いまの入力位置の文字列を選んだ状態なら、選んだ状態を解き、その文字列を消す変更を返す。
func (bs *bufferState) takeSnippetText() (command.SnippetEdit, bool) {
	s := bs.topSnippet()
	if s == nil || !s.selected || s.lost || s.version != bs.buf.Version() || s.stops[s.cur].start != bs.state.Cursor() {
		return command.SnippetEdit{}, false
	}
	s.selected = false
	for i := range s.stops {
		if s.within(i, s.cur) {
			s.stops[i].gone = true
		}
	}
	t := s.stops[s.cur]
	return command.SnippetEdit{After: bs.state.CharsBetween(t.start, t.end)}, true
}

// snippetPaste は、端末からの貼り付けを入れる前に、いまの入力位置の文字列を選んだ状態なら消す（打った文字と同じく置き換える）。
//
// req: FR-494
func (e *Editor) snippetPaste(bs *bufferState) {
	bs.settleSnippets()
	if ed, ok := bs.takeSnippetText(); ok {
		_ = e.handleResult(bs, bs.state.InsertSnippet(ed)) // 失敗は handleResult が知らせる
	}
}

// snippetHighlights は、バッファ bs の、選んだ状態の既定の文字列に付ける色（ビジュアルモードの選択と同じ色）を返す。無ければ nil である。
//
// req: FR-494
func (bs *bufferState) snippetHighlights() []ui.Highlight {
	s := bs.topSnippet()
	if s == nil || !s.selected || s.lost || s.version != bs.buf.Version() || s.stops[s.cur].start != bs.state.Cursor() ||
		bs.state.Mode() != command.ModeInsert {
		return nil // 打っても置き換わらない文字列（takeSnippetText）には、色を付けない
	}
	t := s.stops[s.cur]
	return []ui.Highlight{{Range: buffer.Range{Start: t.start, End: t.end}, Style: ui.StyleVisual}}
}
