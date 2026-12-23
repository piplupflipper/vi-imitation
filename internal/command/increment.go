package command

import (
	"unicode/utf8"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command/target"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
)

// 数値、日付、語の増減（<C-a> と <C-x>。FR-477〜FR-480）。対象の選び方と増減の規則は target.FindIncrement と target.IncTarget にある。

// defaultIncWords は、設定 increment.words が無いときに切り替える語の組である（FR-478）。
var defaultIncWords = target.NewIncWords([][]string{{"true", "false"}})

// incWords は、切り替える語の組を返す。
func (s *State) incWords() *target.IncWords {
	if s.IncWords == nil {
		return defaultIncWords
	}
	return s.IncWords
}

// actIncrement は、ノーマルモードの <C-a>（dir が 1）と <C-x>（dir が -1）である。
// カーソルの下の対象、無ければ行の右側で最も近い対象を、回数だけ増減する。
// カーソルは、数値と語では最後の文字へ、日付では変えた部分（年、月、日）の最後の文字へ移すので、続けて打った <C-a> と . は同じ部分を増減する。
// 空でない行に対象が無いか、増減できない（日付の年が 4 桁に収まらない）なら失敗し、マクロの再生を止める。
// 空の行では、何もせずに成り立つ。行ごとに増やすマクロは空の行を越えて進み、続く . は <C-a> を繰り返す
// （どちらも、2026-12-24 に Vim 9.1 の CTRL-A で確かめた。止まるかどうかは Neovim 0.12.5 も同じである）。
// 0x0 の <C-x> のように結果が変わらないときは失敗にせず、カーソルだけを動かす。
//
// 閉じた範囲の残る行では、範囲を開いてから変える（x などと同じ）。
//
// req: FR-477, FR-469
func actIncrement(dir int64) actionFunc {
	return func(s *State, cmd editcmd.Command) error {
		l := s.cursor.Line
		line := s.line(l)
		if line == "" {
			return nil
		}
		t, ok := target.FindIncrement(target.IncRange{Line: line, To: len(line), Cursor: s.cursor.Byte}, s.incWords())
		if !ok {
			return failf("no number, date or word to change")
		}
		text, focus, ok := t.Add(dir * int64(max(cmd.Count, 1)))
		if !ok {
			return failf("date out of range")
		}
		s.openCursorFold()
		if err := s.apply(incEdit(l, t, line, text)...); err != nil {
			return err
		}
		s.setCursorNormal(pos(l, t.Start+lastCharStart(text[:focus])))
		return nil
	}
}

// opIncrement は、ビジュアルモードの <C-a>（dir が 1）と <C-x>（dir が -1）と、serial が true なら g<C-a> と g<C-x> である。
// 選んだ各行の、選んだ範囲の中の最初の対象を、回数だけ増減する。serial が true なら、k 番目の対象のある行を、回数の k 倍だけ増減する
// （対象の無い行は数えない）。カーソルは、選択の始まり（行単位では行の先頭）へ移す。
//
// 対象が 1 つも無くても失敗にせず、何も変えずにノーマルモードへ戻る。マクロの再生は進み、続く . は同じ操作を繰り返す
// （2026-12-24 に Vim 9.1 で確かめた。止まらないことは Neovim 0.12.5 も同じである）。
//
// 日付は日を増減する。年が 4 桁に収まらない日付の行は変えないが、serial の行には数える。
// 対象がそのような日付だけで、1 行も増減できなければ、ノーマルモードと同じく失敗にする。
//
// 行単位の選択は、閉じた範囲の全体を対象にする（Selection）。隠した行を変えるなら、範囲を先に開く。
// 対象の無い行があるので、残る行を変えずに隠した行だけを変えることがあり、閉じたままでは何を変えたかが見えないためである。
//
// req: FR-480, FR-469
func opIncrement(dir int64, serial bool) operatorFunc {
	return func(s *State, _ editcmd.Command, rg region, o opOptions) error {
		var edits []buffer.Edit
		step := dir * int64(max(o.times, 1))
		n := step
		done, outOfRange := false, false
		t := s.folds()
		for l := rg.r.Start.Line; l <= rg.r.End.Line; l++ {
			line := s.line(l)
			r := target.IncRange{Line: line, To: len(line), Cursor: -1}
			if l == rg.r.Start.Line {
				r.From = rg.r.Start.Byte
			}
			if l == rg.r.End.Line {
				r.To = rg.r.End.Byte
			}
			found, ok := target.FindIncrement(r, s.incWords())
			if !ok {
				continue
			}
			text, _, ok := found.Add(n)
			if serial {
				n += step
			}
			if !ok {
				outOfRange = true
				continue
			}
			done = true
			eds := incEdit(l, found, line, text)
			if f, closed := t.ClosedAt(l); closed && len(eds) > 0 && f.Start != l {
				t.Reveal(l)
			}
			edits = append(edits, eds...)
		}
		if err := s.apply(edits...); err != nil {
			return err
		}
		s.setCursorNormal(rg.r.Start) // 対象が無くても移す（Vim 9.1 と同じ）
		if outOfRange && !done {
			return failf("date out of range")
		}
		return nil
	}
}

// incEdit は、行 l（テキストは line）の対象 t を text に置き換える編集を返す。何も変わらなければ空である。
// 編集は、前後の同じ文字を除いた部分だけにする。範囲の中の拡張機能の仮想テキスト、診断、印の位置が端へ寄るのを抑えるためである（caseEdits の doc）。
func incEdit(l int, t target.IncTarget, line, text string) []buffer.Edit {
	old := line[t.Start:t.End]
	if old == text {
		return nil
	}
	head := 0
	for head < len(old) && head < len(text) {
		r, size := utf8.DecodeRuneInString(old[head:])
		if r2, _ := utf8.DecodeRuneInString(text[head:]); r2 != r {
			break
		}
		head += size
	}
	tail := 0
	for tail < len(old)-head && tail < len(text)-head {
		r, size := utf8.DecodeLastRuneInString(old[head : len(old)-tail])
		if r2, _ := utf8.DecodeLastRuneInString(text[head : len(text)-tail]); r2 != r {
			break
		}
		tail += size
	}
	return []buffer.Edit{{
		Range: buffer.Range{Start: pos(l, t.Start+head), End: pos(l, t.End-tail)},
		Text:  text[head : len(text)-tail],
	}}
}
