package command

import (
	"fmt"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command/target"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/fold"
	"github.com/piplupflipper/vi-imitation/internal/input"
)

// spanExt は、オペレーターへ渡した範囲を記録し、対象を取らない操作には決まった編集を返す拡張機能である。ほかの答えは fakeExt と同じである。
type spanExt struct {
	fakeExt
	spans []target.Span
	edits []buffer.Edit
}

func (f *spanExt) Operator(ref editcmd.Ref, b *buffer.Buffer, q OperatorQuery, info QueryInfo) (buffer.Transaction, error) {
	f.spans = append(f.spans, q.Span)
	return f.fakeExt.Operator(ref, b, q, info)
}

func (f *spanExt) Action(_ editcmd.Ref, b *buffer.Buffer, _ ActionQuery, _ QueryInfo) (buffer.Transaction, error) {
	return buffer.Transaction{BaseVersion: b.Version(), Edits: f.edits}, nil
}

// foldExtState は、foldState と同じバッファに、拡張機能の操作を割り当て、すべての範囲を閉じ、カーソルを 3 行目（閉じた範囲の残る行）に置く。
func foldExtState(t *testing.T) (*State, *fold.Table, *spanExt) {
	t.Helper()
	s, tb := foldState()
	s.parser = input.NewParser(extKeymap(t))
	f := &spanExt{}
	s.Extensions = f
	feedKeys(s, "zM3G")
	return s, tb, f
}

// 拡張機能のオペレーターへは、行単位の対象なら閉じた範囲の全体を渡し、文字単位の対象なら範囲を開いてから、開いたバッファと同じ範囲を渡す。
//
// req: FR-469
func TestFoldExtOperatorSpan(t *testing.T) {
	for _, tc := range []struct{ keys, want, view string }{
		{"ysj)", "3,0-13,0 linewise", "..#---------.#--.. 3,0 normal"},
		{"ysk)", "2,0-12,0 linewise", "..#---------.#--.. 2,0 normal"},
		{"ysiw)", "3,0-3,2 inclusive", "...#--.#--...#--.. 3,0 normal"},
		{"ysgx)", "", "..#---------.#--.. 3,0 normal"}, // 行に x が無く、モーションが失敗する
		{"ysil)", "3,0-3,14 exclusive", "...#--.#--...#--.. 3,0 normal"},
		{"Vys)", "3,0-12,14 linewise", "..#---------.#--.. 3,0 normal"},
		{"2Gvjys)", "2,0-3,1 exclusive", "...#--.#--...#--.. 2,0 normal"},
	} {
		s, tb, f := foldExtState(t)
		feedKeys(s, tc.keys)
		got := ""
		if len(f.spans) > 0 {
			sp := f.spans[0]
			got = fmt.Sprintf("%d,%d-%d,%d %v", sp.Start.Line+1, sp.Start.Byte, sp.End.Line+1, sp.End.Byte, sp.Kind)
		}
		if view := foldView(s, tb); got != tc.want || view != tc.view {
			t.Errorf("%s = %s（%s）, want %s（%s）", tc.keys, got, view, tc.want, tc.view)
		}
	}
}

// 拡張機能の操作が返した編集は、カーソルのある閉じた範囲の一部だけを変えるなら、範囲を開いてから当てる。範囲の全体を置き換える編集と、
// 範囲の外と、ほかの閉じた範囲の編集では開かない。
//
// req: FR-469
func TestFoldExtActionEdits(t *testing.T) {
	const closed, opened = "..#---------", "...#--.#--.."
	at := func(l1, b1, l2, b2 int, text string) buffer.Edit {
		return buffer.Edit{Range: buffer.Range{Start: pos(l1-1, b1), End: pos(l2-1, b2)}, Text: text}
	}
	for _, tc := range []struct {
		name  string
		edits []buffer.Edit
		want  string
	}{
		{"編集なし", nil, closed},
		{"隠した行を変える", []buffer.Edit{at(5, 0, 5, 1, "X")}, opened},
		{"残る行を変える", []buffer.Edit{at(3, 0, 3, 1, "X")}, opened},
		{"範囲の全体を置き換える", []buffer.Edit{at(3, 0, 13, 0, strings.Repeat("X\n", 10))}, closed},
		{"範囲の外を変える", []buffer.Edit{at(1, 0, 1, 1, "X"), at(13, 0, 13, 1, "X")}, closed},
		{"ほかの閉じた範囲を変える", []buffer.Edit{at(15, 0, 15, 1, "X")}, closed},
		// 前の編集で 2 行増えた後の位置で数える。15 行目は、もとの 13 行目（範囲の外）である。
		{"上に行を足してから、範囲の外を変える", []buffer.Edit{at(1, 0, 1, 0, "a\nb\n"), at(15, 0, 15, 1, "X")}, closed},
		{"上に行を足してから、範囲の最後の行を変える", []buffer.Edit{at(1, 0, 1, 0, "a\nb\n"), at(14, 0, 14, 1, "X")}, opened},
	} {
		s, tb, f := foldExtState(t)
		f.edits = tc.edits
		if err := errOf(feedKeys(s, "gD")); err != nil {
			t.Errorf("%s: %v", tc.name, err)
		}
		if got := foldView(s, tb)[:12]; got != tc.want {
			t.Errorf("%s: %s, want %s", tc.name, got, tc.want)
		}
	}
}

// SetCursor は閉じた範囲を開かずに残る行へ置き、JumpTo は開く。インサートモードと文字単位のビジュアルモードでは、位置を動かさないように、
// SetCursor でも開く。
//
// req: FR-468
func TestFoldSetCursor(t *testing.T) {
	const opened = ".......#--...#--.."
	for _, tc := range []struct {
		keys string
		jump bool
		want string
	}{
		{"", false, "..#---------.#--.. 3,4 normal"},
		{"", true, opened + " 5,4 normal"},
		{"V", false, "..#---------.#--.. 3,4 visual line"},
		{"v", false, opened + " 5,4 visual"},
		{"i", false, opened + " 5,4 insert"},
		{":", false, opened + " 5,4 command line"},
	} {
		s, tb := foldState()
		feedKeys(s, "zMgg"+tc.keys)
		if tc.jump {
			s.JumpTo(pos(4, 4))
		} else {
			s.SetCursor(pos(4, 4))
		}
		if got := foldView(s, tb); got != tc.want {
			t.Errorf("%q jump=%v: %s, want %s", tc.keys, tc.jump, got, tc.want)
		}
	}
}

// スクロールバーの印と上端の帯のクリックは、着いた行の閉じた範囲を開く。
//
// req: FR-468
func TestFoldMouseJump(t *testing.T) {
	const opened = ".......#--...#--.. 5,0 normal"
	for _, tc := range []struct {
		name string
		jump func(s *State)
	}{
		{"印", func(s *State) { s.mouseMarkJump([]int{4}) }},
		{"帯", func(s *State) { s.mouseBandJump(4) }},
	} {
		s, tb := foldState()
		feedKeys(s, "zMgg")
		tc.jump(s)
		if got := foldView(s, tb); got != opened {
			t.Errorf("%s: %s, want %s", tc.name, got, opened)
		}
	}
}

// 打つたびの検索は、<CR> で決めたときと同じ位置から探す。閉じた範囲の行からは範囲の外から、オペレーターの後（文字単位の対象）では
// カーソルから探す。
//
// req: FR-153, FR-468
func TestFoldIncSearchFrom(t *testing.T) {
	for _, tc := range []struct {
		keys string
		from buffer.Position
		line int // <CR> の後のカーソルの行（1 から数える）
	}{
		{"/l", pos(11, 14), 13},
		{"?l", pos(2, 0), 2},
		{"d/l", pos(2, 3), 3},
		{"V/l", pos(11, 14), 13},
	} {
		s, _ := foldState()
		feedKeys(s, "zM3G3l")
		s.Folds().CloseAll() // 3l が開いた範囲を閉じ直す
		feedKeys(s, tc.keys)
		q, ok := s.IncSearch()
		if !ok || q.From != tc.from {
			t.Errorf("%s: From = %+v, want %+v", tc.keys, q.From, tc.from)
		}
		m, err := target.FindMatch(t.Context(), s.buf, q.From, q.Search, q.Count, q.Steps)
		if err != nil {
			t.Fatal(err)
		}
		feedKeys(s, "<CR>")
		if s.cursor.Line+1 != tc.line || tc.keys[0] != 'd' && m.Range.Start.Line != s.cursor.Line {
			t.Errorf("%s<CR> = %d 行目, want %d（打っている間の一致は %+v）", tc.keys, s.cursor.Line+1, tc.line, m.Range.Start)
		}
	}
}
