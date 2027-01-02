package target

import (
	"slices"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
)

// Motion は、モーション 1 つの、操作の宣言と、解決する関数の組である。internal/command が操作の表に登録する（#1282）。
type Motion struct {
	editcmd.Operation
	// Func は、Request を確かめてからモーションを解決する。正しくない Request には ErrInvalidRequest を返す。
	Func MotionFunc
}

// TextObject は、テキストオブジェクト 1 つの、操作の宣言と、解決する関数の組である。
type TextObject struct {
	editcmd.Operation
	// Func は、Request を確かめてからテキストオブジェクトを解決する。正しくない Request には ErrInvalidRequest を返す。
	Func TextObjectFunc
}

// Motions は、すべてのモーションを、操作の ID の一覧に出す順に返す。1 つのモーションを 1 つの関数にし、増減は motions の行で行う。
func Motions() []Motion { return slices.Clone(motions) }

// TextObjects は、すべてのテキストオブジェクトを、操作の ID の一覧に出す順に返す。増減は textObjects の行で行う。
func TextObjects() []TextObject { return slices.Clone(textObjects) }

// LookupMotion は、ID が id のモーションを解決する関数（Motion.Func）を返す。
// 操作の表を通さずに、決まったモーションと同じ動きを使う処理（<C-w> で消す範囲の word-prev など）のためのものである。
func LookupMotion(id string) (MotionFunc, bool) {
	i := slices.IndexFunc(motions, func(m Motion) bool { return m.ID == id })
	if i < 0 {
		return nil, false
	}
	return motions[i].Func, true
}

// motionRow は、motions の 1 行である。種類とモードは、どのモーションでも同じなので、書かない。
type motionRow struct {
	id, desc string
	f        MotionFunc
	args     editcmd.CharArgs
	// fold は、着いた先の閉じた範囲を開くかである。
	fold editcmd.FoldRule
	// jumps は、移る前の位置をジャンプリストに残すかである（Vim 9.1 の jump-motions のうち、実装しているもの）。
	jumps bool
}

// motions は、モーションの表である。コメントは既定のキーで、割り当ては internal/input が持つ。
//
// 矢印キーの h、j、k、l などの別名は、キーの側で同じ ID に割り当てる。
// 検索の / と ? は、実行の側（internal/command）がコマンドラインでパターンを受け取ってから移る（引数の editcmd.PatternArg）。
// n と N は直前の検索を繰り返す。* と # は移らないので、モーションでなく、対象を取らない操作である。
//
// req: FR-03
var motions = func() []Motion {
	const keep, open, lineChange = editcmd.FoldKeep, editcmd.FoldOpen, editcmd.FoldOpenOnLineChange
	char := editcmd.OneChar()
	rows := []motionRow{
		{id: "left", desc: "左へ", f: left, fold: open},   // h
		{id: "down", desc: "下の行へ", f: down, fold: keep}, // j
		{id: "up", desc: "上の行へ", f: up, fold: keep},     // k
		{id: "right", desc: "右へ", f: right, fold: open}, // l
		{id: "display-down", desc: "見た目の行で 1 行下へ（行を折り返さないときは j と同じ）", f: displayVertical(true), fold: keep},                     // gj
		{id: "display-up", desc: "見た目の行で 1 行上へ（行を折り返さないときは k と同じ）", f: displayVertical(false), fold: keep},                      // gk
		{id: "word-next", desc: "次の単語の先頭へ", f: wordForward(false), fold: open},                                                  // w
		{id: "word-prev", desc: "前の単語の先頭へ", f: wordBackward(false), fold: open},                                                 // b
		{id: "word-end", desc: "単語の末尾へ", f: wordEnd(false), fold: open},                                                         // e
		{id: "bigword-next", desc: "次の空白区切りの単語の先頭へ", f: wordForward(true), fold: open},                                          // W
		{id: "bigword-prev", desc: "前の空白区切りの単語の先頭へ", f: wordBackward(true), fold: open},                                         // B
		{id: "bigword-end", desc: "空白区切りの単語の末尾へ", f: wordEnd(true), fold: open},                                                 // E
		{id: "line-start", desc: "行の先頭へ", f: lineStart, fold: open},                                                             // 0
		{id: "line-first-nonblank", desc: "行の最初の空白でない文字へ", f: firstNonBlank, fold: open},                                        // ^
		{id: "line-end", desc: "行の末尾へ", f: lineEnd, fold: open},                                                                 // $
		{id: "file-start", desc: "最初の行へ（回数があればその行へ）", f: gotoLine(false), fold: keep, jumps: true},                              // gg
		{id: "file-end", desc: "最後の行へ（回数があればその行へ）", f: gotoLine(true), fold: keep, jumps: true},                                 // G
		{id: "find-forward", desc: "行の中で右の {文字} へ", f: findChar(false, false), args: char, fold: open},                          // f
		{id: "find-backward", desc: "行の中で左の {文字} へ", f: findChar(true, false), args: char, fold: open},                          // F
		{id: "till-forward", desc: "行の中で右の {文字} の手前へ", f: findChar(false, true), args: char, fold: open},                        // t
		{id: "till-backward", desc: "行の中で左の {文字} の手前へ", f: findChar(true, true), args: char, fold: open},                        // T
		{id: "find-repeat", desc: "直前の f、F、t、T を繰り返す", f: repeatFind(false), fold: open},                                        // ;
		{id: "find-repeat-reverse", desc: "直前の f、F、t、T を逆向きに繰り返す", f: repeatFind(true), fold: open},                             // ,
		{id: "match-pair", desc: "対応する括弧へ", f: percent, fold: lineChange, jumps: true},                                          // %
		{id: "paragraph-prev", desc: "前の段落へ", f: paragraph(false), fold: open, jumps: true},                                     // {
		{id: "paragraph-next", desc: "次の段落へ", f: paragraph(true), fold: open, jumps: true},                                      // }
		{id: "search-forward", desc: "前方へ検索する", f: searchMotion(false), args: editcmd.PatternArg('/'), fold: open, jumps: true}, // /
		{id: "search-backward", desc: "後方へ検索する", f: searchMotion(true), args: editcmd.PatternArg('?'), fold: open, jumps: true}, // ?
		{id: "search-next", desc: "直前の検索を同じ向きに繰り返す", f: searchRepeat(false), fold: open, jumps: true},                           // n
		{id: "search-prev", desc: "直前の検索を逆向きに繰り返す", f: searchRepeat(true), fold: open, jumps: true},                             // N
	}
	out := make([]Motion, len(rows))
	for i, r := range rows {
		out[i] = Motion{
			Operation: editcmd.Operation{
				ID: r.id, Kind: editcmd.OpMotion, Modes: editcmd.AllowedModes(editcmd.OpMotion), Description: r.desc, Args: r.args,
				Traits: editcmd.Traits{Edits: editcmd.EditsNone, Jumps: r.jumps, Fold: r.fold},
			},
			Func: func(b *buffer.Buffer, req Request) (Result, error) {
				if err := validate(b, req); err != nil {
					return Result{}, err
				}
				return r.f(b, req)
			},
		}
	}
	return out
}()

// textObjectRow は、textObjects の 1 行である。種類とモードは、どのテキストオブジェクトでも同じなので、書かない。
type textObjectRow struct {
	id, desc string
	f        TextObjectFunc
	args     editcmd.CharArgs
}

// textObjects は、テキストオブジェクトの表である。コメントは既定のキーで、割り当ては internal/input が持つ。
// Vim の別名（iB、aB、i)、a] など）は、キーの側で同じ ID に割り当てる。
//
// req: FR-03
var textObjects = func() []TextObject {
	surround := editcmd.Surrounds(1)
	rows := []textObjectRow{
		{id: "inner-word", desc: "単語", f: word(false, false)},             // iw
		{id: "a-word", desc: "単語と後ろの空白", f: word(true, false)},            // aw
		{id: "inner-bigword", desc: "空白区切りの単語", f: word(false, true)},     // iW
		{id: "a-bigword", desc: "空白区切りの単語と後ろの空白", f: word(true, true)},    // aW
		{id: "inner-double-quote", desc: `"…" の中`, f: quote(false, '"')},  // i"
		{id: "a-double-quote", desc: `"…" の全体`, f: quote(true, '"')},      // a"
		{id: "inner-single-quote", desc: "'…' の中", f: quote(false, '\'')}, // i'
		{id: "a-single-quote", desc: "'…' の全体", f: quote(true, '\'')},     // a'
		{id: "inner-paren", desc: "(…) の中", f: block(false, '(', ')')},    // i( i)
		{id: "a-paren", desc: "(…) の全体", f: block(true, '(', ')')},        // a( a)
		{id: "inner-bracket", desc: "[…] の中", f: block(false, '[', ']')},  // i[ i]
		{id: "a-bracket", desc: "[…] の全体", f: block(true, '[', ']')},      // a[ a]
		{id: "inner-brace", desc: "{…} の中", f: block(false, '{', '}')},    // i{ i} iB
		{id: "a-brace", desc: "{…} の全体", f: block(true, '{', '}')},        // a{ a} aB
		// 囲み（surround.go。FR-486）。ビジュアルモードでは、選択を外へ広げるので、実行の側が SurroundObject を直に呼ぶ。
		{id: "inner-surround-auto", desc: "最も近い囲み（括弧、引用符、タグ）の中", f: surroundObject(false, true)},    // ib
		{id: "a-surround-auto", desc: "最も近い囲み（括弧、引用符、タグ）の全体", f: surroundObject(true, true)},        // ab
		{id: "inner-surround", desc: "{文字} の囲みの中", f: surroundObject(false, false), args: surround}, // is
		{id: "a-surround", desc: "{文字} の囲みの全体", f: surroundObject(true, false), args: surround},     // as
		{id: "inner-paragraph", desc: "段落", f: paragraphObject(false)},                              // ip
		{id: "a-paragraph", desc: "段落と後ろの空行", f: paragraphObject(true)},                             // ap
		// カーソルの行を含む、続くコメントの行（Neovim 0.12.5 のオペレーターの後の gc。FR-169）。
		{id: "commented-lines", desc: "続くコメントの行", f: commentedLines}, // オペレーターの後の gc
	}
	out := make([]TextObject, len(rows))
	for i, r := range rows {
		out[i] = TextObject{
			Operation: editcmd.Operation{
				ID: r.id, Kind: editcmd.OpTextObject, Modes: editcmd.AllowedModes(editcmd.OpTextObject), Description: r.desc, Args: r.args,
				Traits: editcmd.Traits{Edits: editcmd.EditsNone},
			},
			Func: func(b *buffer.Buffer, req Request) (Span, error) {
				if err := validate(b, req); err != nil {
					return Span{}, err
				}
				return r.f(b, req)
			},
		}
	}
	return out
}()
