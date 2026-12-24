package command

import (
	"strings"
	"unicode/utf8"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/snippet"
)

// スニペット（internal/editor の snippet.go。FR-494、FR-495。基本設計 6.3 の 2/2 の「#820 のスニペット」）が、インサートモードの入力に、
// 本文と入力位置の移動を足すための口である。
//
// どちらも、今の入力（insertState.text）の続きとして、ModVerbatim のキーと同じ意味の入力の記録（editcmd.InsertInput）で行う。
// カーソルキーと違って入力を区切らないので、打った文字、本文、入力位置の移動が、1 つのアンドゥの単位と 1 つのドットリピートの記録に入る。
// マクロには、同じ結果になる ModVerbatim のキーの列（SnippetKeys）を記録する。

// verbatimInput は、ModVerbatim の付いたキー k を、入力の記録の 1 件にする。付いていなければ ok が偽である。
func verbatimInput(k editcmd.Key) (in editcmd.InsertInput, ok bool) {
	if k.Mod != editcmd.ModVerbatim {
		return editcmd.InsertInput{}, false
	}
	switch k {
	case editcmd.Verbatim(editcmd.CodeEnter):
		return editcmd.InsertInput{Op: editcmd.InsertRune, Rune: '\n'}, true
	case editcmd.Verbatim(editcmd.CodeTab):
		return editcmd.InsertInput{Op: editcmd.InsertRune, Rune: '\t'}, true
	case editcmd.Verbatim(editcmd.CodeBackspace):
		return editcmd.InsertInput{Op: editcmd.InsertEraseBack}, true
	case editcmd.Verbatim(editcmd.CodeDelete):
		return editcmd.InsertInput{Op: editcmd.InsertDeleteChar}, true
	case editcmd.Verbatim(editcmd.CodeLeft):
		return editcmd.InsertInput{Op: editcmd.InsertBack}, true
	case editcmd.Verbatim(editcmd.CodeRight):
		return editcmd.InsertInput{Op: editcmd.InsertForward}, true
	}
	return editcmd.InsertInput{}, false
}

// SnippetEdit は、スニペットがインサートモードの入力に足す 1 回分の変更である。カーソルの前の Before 文字と後ろの After 文字を消し、
// Text を入れてから、カーソルを Move 文字だけ動かす（負なら前へ。改行も 1 文字に数える）。文字は 1 符号位置で数える。
// 消す範囲は空白を含んでよい。字下げの幅で消す <BS> と違い、いつも数えた文字だけを消す。
type SnippetEdit struct {
	Before, After int
	Text          string
	Move          int
}

// SnippetKeys は、変更 ed を、マクロに記録するキーの列にする。改行とタブ文字は <V-CR> と <V-Tab> にするので、再生でも自動インデントと
// 字下げの設定を当てずに、同じ本文になる（editcmd.ModVerbatim）。
//
// req: FR-494, FR-495
func SnippetKeys(ed SnippetEdit) []editcmd.Key {
	var keys []editcmd.Key
	add := func(k editcmd.Key, n int) {
		for range n {
			keys = append(keys, k)
		}
	}
	add(editcmd.Verbatim(editcmd.CodeBackspace), ed.Before)
	add(editcmd.Verbatim(editcmd.CodeDelete), ed.After)
	for _, r := range ed.Text {
		switch r {
		case '\n':
			add(editcmd.Verbatim(editcmd.CodeEnter), 1)
		case '\t':
			add(editcmd.Verbatim(editcmd.CodeTab), 1)
		default:
			add(editcmd.Rune(r), 1)
		}
	}
	add(editcmd.Verbatim(editcmd.CodeLeft), -ed.Move)
	add(editcmd.Verbatim(editcmd.CodeRight), ed.Move)
	return keys
}

// inputs は、変更 ed を、入力の記録の列にする。
func (ed SnippetEdit) inputs() []editcmd.InsertInput {
	in := make([]editcmd.InsertInput, 0, ed.Before+ed.After+len(ed.Text)+max(ed.Move, -ed.Move))
	add := func(op editcmd.InsertOp, n int) {
		for range n {
			in = append(in, editcmd.InsertInput{Op: op})
		}
	}
	add(editcmd.InsertEraseBack, ed.Before)
	add(editcmd.InsertDeleteChar, ed.After)
	for _, r := range ed.Text {
		in = append(in, editcmd.InsertInput{Op: editcmd.InsertRune, Rune: r})
	}
	add(editcmd.InsertBack, -ed.Move)
	add(editcmd.InsertForward, ed.Move)
	return in
}

// SubstituteSnippet は、KeyHook の中から呼び、KeyHook が受けているキーの代わりに変更 ed を行う（SubstituteKey と同じ使い方）。
// 受けているキーをマクロに記録していれば、その記録を SnippetKeys の列と after に置き換える。after は、呼び出し側が続けて通常のキーとして
// 解釈させる（KeyHook が done を偽で返す）キーである。インサートモードでなければ何もしない。
//
// req: FR-494, FR-495
func (s *State) SubstituteSnippet(ed SnippetEdit, after ...editcmd.Key) {
	if s.mode != ModeInsert {
		return
	}
	s.SubstituteKey(append(SnippetKeys(ed), after...), nil)
	s.insertInputs(ed.inputs())
	s.settleFold(false)
}

// InsertSnippet は、Feed の外から変更 ed を行い、その結果を返す（貼り付けの前に既定の文字列を消すとき）。記録中のマクロには SnippetKeys の
// 列を足す。インサートモードでなければ何もしない。
//
// req: FR-494
func (s *State) InsertSnippet(ed SnippetEdit) Result {
	if s.mode == ModeInsert {
		s.record(SnippetKeys(ed)...)
	}
	return s.InsertSnippetUnrecorded(ed)
}

// InsertSnippetUnrecorded は、InsertSnippet と同じく変更 ed を行うが、記録中のマクロに記録しない（解決を待ってから入れるスニペットの候補。
// FR-425、FR-496）。記録は、確定のキーの KeyHook の中で SubstituteKey(SnippetKeys(ed), nil) が置き換え済みである。
// ドットリピートの記録とアンドゥの単位は SubstituteSnippet と同じである。
//
// req: FR-425, FR-496
func (s *State) InsertSnippetUnrecorded(ed SnippetEdit) Result {
	s.res = Result{}
	if s.mode != ModeInsert {
		return s.take()
	}
	s.insertInputs(ed.inputs())
	s.settleFold(false)
	return s.take()
}

// insertInputs は、入力の記録の列 in を、今の入力の続きとして記録し、バッファに行う。続けて並んだ文字は 1 つの編集で入れる（typeRepeated）。
// カーソルキーで入力を区切った後（insertState.moved）の、先頭に並ぶ動く操作は、カーソルだけを動かし、新しい入力を始めない
// （新しい入力は、カーソルを動かした先で文字を打ったときに始まる）。
//
// req: FR-494, FR-495
func (s *State) insertInputs(in []editcmd.InsertInput) {
	n := 0
	for s.insert.moved && n < len(in) && (in[n].Op == editcmd.InsertBack || in[n].Op == editcmd.InsertForward) {
		s.shiftInput(in[n].Op)
		n++
	}
	if n > 0 {
		s.updateWant()
	}
	in = in[n:]
	if len(in) == 0 {
		return
	}
	s.resumeInsert()
	s.insert.text = append(s.insert.text, in...)
	if err := s.typeRepeated(in, 1, false); err != nil {
		s.fail(err)
	}
}

// shiftInput は、カーソルを、行をまたいで 1 文字前（editcmd.InsertBack）か後ろ（editcmd.InsertForward）へ動かす。改行も 1 文字に数える。
// バッファの端では動かない。同時の入力（FR-141）は、カーソルキーで動いたときと同じく終える。
// 望みの列は数え直さない。呼び出し側が、動き終えてから updateWant を 1 回呼ぶ（続けて動くたびに数えると、長い行で遅い）。
//
// req: FR-495
func (s *State) shiftInput(op editcmd.InsertOp) {
	p, line := s.cursor, s.line(s.cursor.Line)
	switch {
	case op == editcmd.InsertBack && p.Byte > 0:
		p.Byte = prevChar(line, p.Byte)
	case op == editcmd.InsertBack && p.Line > 0:
		p = s.lineEnd(p.Line - 1)
	case op == editcmd.InsertForward && p.Byte < len(line):
		p.Byte = nextChar(line, p.Byte)
	case op == editcmd.InsertForward && p.Line < s.lastLine():
		p = pos(p.Line+1, 0)
	default:
		return
	}
	s.endSites()
	s.cursor = p
	s.insert.autoIndent = false
}

// SnippetLayout は、行の中身 line の字下げと、バッファの字下げの設定から、スニペットを展開する字下げを作る（FR-494）。
// 字下げの作り方は、<CR> の自動インデント（lineBreakEdit）と同じである。設定 indent.auto には依らない。
//
// req: FR-494
func (s *State) SnippetLayout(line string) snippet.Layout {
	c := s.indentConfig()
	l := snippet.Layout{
		Base: s.textWidth(line[:leadingBlanks(line)], c.tabWidth), Width: c.width, Indent: c.makeIndent, Tab: "\t",
	}
	if c.useSpaces {
		l.Tab = strings.Repeat(" ", c.width)
	}
	return l
}

// CharsBetween は、位置 a から b までの文字の数を、SnippetEdit.Move の数え方（1 符号位置、改行も 1 文字）で返す。b が a より前なら負である。
func (s *State) CharsBetween(a, b buffer.Position) int {
	if b.Less(a) {
		return -s.CharsBetween(b, a)
	}
	if a.Line == b.Line {
		return utf8.RuneCountInString(s.line(a.Line)[a.Byte:b.Byte])
	}
	n := utf8.RuneCountInString(s.line(a.Line)[a.Byte:]) + 1 + utf8.RuneCountInString(s.line(b.Line)[:b.Byte])
	for l := a.Line + 1; l < b.Line; l++ {
		n += utf8.RuneCountInString(s.line(l)) + 1
	}
	return n
}

// DeletesInInsert は、インサートモードのキー k が、文字を消す操作（<BS>、<Del> と、insert.delete- で始まる操作を割り当てたキー）かを返す。
// 既定の文字列を選んだ状態で打ったときに、選んだ文字列だけを消すのに使う（FR-494）。
func (s *State) DeletesInInsert(k editcmd.Key) bool {
	ref, ok := s.parser.InsertAction(k)
	return ok && ref.Builtin() && strings.HasPrefix(ref.ID, "insert.delete-")
}
