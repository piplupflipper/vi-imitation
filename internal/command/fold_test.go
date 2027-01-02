package command

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/fold"
	"github.com/piplupflipper/vi-imitation/internal/input"
)

// foldState は、18 行（"l01 abcdefghij" から）のバッファに、範囲 3-12、4-6、8-10、14-16（1 から数えた行。両端を含む）を持つ State を返す。
func foldState() (*State, *fold.Table) {
	var lines []string
	for i := 1; i <= 18; i++ {
		lines = append(lines, fmt.Sprintf("l%02d abcdefghij", i))
	}
	s := New(newBuffer(strings.Join(lines, "\n")), input.NewParser(defaultKeymap()), testOperations)
	t := &fold.Table{}
	t.Set("x", []fold.Span{{Start: 2, End: 12}, {Start: 3, End: 6}, {Start: 7, End: 10}, {Start: 13, End: 16}}, 18)
	s.Folds = func() *fold.Table { return t }
	return s, t
}

// foldView は、行ごとの見え方とカーソルとモードを "..#-- 3,6 normal" の形（行は 1 から、列は 0 から数える）で返す。
func foldView(s *State, t *fold.Table) string {
	var b strings.Builder
	for l := range s.buf.LineCount() {
		sp, ok := t.ClosedAt(l)
		switch {
		case !ok:
			b.WriteByte('.')
		case sp.Start == l:
			b.WriteByte('#')
		default:
			b.WriteByte('-')
		}
	}
	return fmt.Sprintf("%s %d,%d %v", b.String(), s.cursor.Line+1, s.cursor.Byte, s.mode)
}

// 折りたたみのキーの開閉の結果は Neovim 0.12.5 と同じで、閉じて隠れた行のカーソルは残る行へ移す（Neovim は隠れた行のままにする）。
// 期待値の見え方は、2026-12-23 に Neovim 0.12.5（foldmethod=manual、foldminlines=0）で取った。どのケースも、すべて開いた状態の
// 5 行目の 6 列目から始める。
//
// req: FR-467
func TestFoldKeysVim(t *testing.T) {
	for _, tc := range []struct{ keys, want string }{
		{"zc", "...#--............ 4,6 normal"},
		{"2zc", "..#---------...... 3,6 normal"},
		{"zczc", "..#---------...... 3,6 normal"},
		{"za", "...#--............ 4,6 normal"},
		{"zaza", ".................. 4,6 normal"},
		{"zC", "..#---------...... 3,6 normal"},
		{"zM", "..#---------.#--.. 3,6 normal"},
		{"zMzo", "...#--.#--...#--.. 3,6 normal"},
		{"zMzO", ".............#--.. 3,6 normal"},
		{"zMzR", ".................. 3,6 normal"},
		// 5G は、隠した行でなく残る行へ移る（FR-468）。Neovim のカーソルは 5 行目のままで、2zo は 5 行目を含む内側の範囲まで開く。
		{"zMzo5Gzo", ".......#--...#--.. 4,0 normal"},
		{"zM5G2zo", "...#--.#--...#--.. 3,0 normal"},
		{"Vjjzc", "..#---------...... 3,0 normal"},
		{"vjjzc", "..#---------...... 3,6 normal"},
		{"VGzc", "..#---------.#--.. 3,0 normal"},
		{"Vkkzc", "..#---------...... 3,6 normal"},
		{"zMggVGzo", "...#--.#--........ 1,0 normal"},
		{"zMggVGzO", ".................. 1,0 normal"},
		{"ggVG2zc", "..#---------.#--.. 1,0 normal"},
		{"vlza", "...#--............ 4,7 visual"},
		{"ggVGzM", "..#---------.#--.. 18,0 visual line"},
	} {
		s, tb := foldState()
		feedKeys(s, "4jll4l")
		for _, r := range feedKeys(s, tc.keys) {
			if r.Err != nil {
				t.Errorf("%s: %v", tc.keys, r.Err)
			}
		}
		if got := foldView(s, tb); got != tc.want {
			t.Errorf("%s = %s, want %s", tc.keys, got, tc.want)
		}
	}
}

// 折りたためる範囲の無い位置では、E490 の誤りにしてマクロを止める。zM と zR は、範囲が無くても失敗しない。
//
// req: FR-467
func TestFoldKeysNoFold(t *testing.T) {
	for _, keys := range []string{"zc", "zo", "za", "zC", "zO", "2zc", "Vjzc", "ggVjzo", "zMGza"} {
		s, _ := foldState()
		rs := feedKeys(s, keys)
		var nf *NoFoldError
		if err := rs[len(rs)-1].Err; !errors.As(err, &nf) || errors.Is(err, ErrFailed) || !strings.HasPrefix(err.Error(), "E490") {
			t.Errorf("%s = %v, want E490", keys, err)
		}
		if s.mode != ModeNormal {
			t.Errorf("%s の後のモード = %v", keys, s.mode)
		}
	}
	s := New(newBuffer("a\nb"), input.NewParser(defaultKeymap()), testOperations)
	for _, r := range feedKeys(s, "zMzR") {
		if r.Err != nil {
			t.Errorf("範囲の無いバッファの zM と zR = %v", r.Err)
		}
	}
	var nf *NoFoldError
	if rs := feedKeys(s, "zo"); !errors.As(rs[1].Err, &nf) {
		t.Errorf("範囲の無いバッファの zo = %v, want E490", rs[1].Err)
	}
}

// 編集を禁止したバッファでも開閉でき、直前の変更のドットリピートの対象を変えない。
//
// req: FR-467
func TestFoldKeysKeepText(t *testing.T) {
	s, tb := foldState()
	feedKeys(s, "xzMzR.")
	if got := s.line(0); got != "1 abcdefghij" {
		t.Errorf("x の後の zMzR. = %q", got)
	}
	s.buf.SetReadOnly(true)
	feedKeys(s, "zM")
	if !tb.Folded() {
		t.Error("編集を禁止したバッファで閉じられない")
	}
}

// 上下の移動は、閉じた範囲を 1 行として数える。5G は、隠した行も数えた行の番号で、隠した行なら残る行へ移る。
// インサートモードの <Up> と <Down> は、隣の行へ 1 行だけ動いて、入った範囲を開く。
// 期待値の行は、2026-12-23 に Neovim 0.12.5 で取った。5G は、Neovim のカーソル（5 行目のまま）を画面に描く行である。
// インサートモードの 2 つ目からの <Up> と <Down> は、Neovim では範囲を飛び越える（文字を打つまで開かない）ので、違う。
//
// req: FR-465, FR-468
func TestFoldVertical(t *testing.T) {
	for _, tc := range []struct {
		keys string
		line int
	}{
		{"j", 2},
		{"jj", 3},
		{"jjj", 13},
		{"2j", 3},
		{"3j", 13},
		{"9j", 18},
		{"3gj", 13},
		{"4gj", 14},
		{"Gk", 17},
		{"Gkk", 14},
		{"G3k", 13},
		{"G9k", 1},
		{"G4gk", 3},
		{"5G", 3},
		{"5Gj", 13},
		{"5Gk", 2},
		{"10Gj", 13},
		{"3$", 3},
		{"4$", 13},
		{"i<Down><Down><Down><Esc>", 4},
		{"13Gi<Up><Esc>", 12},
		{"13Gi<Up><Up><Esc>", 11},
	} {
		s, _ := foldState()
		feedKeys(s, "zMgg")
		for _, r := range feedKeys(s, tc.keys) {
			if r.Err != nil {
				t.Errorf("%s: %v", tc.keys, r.Err)
			}
		}
		if got := s.cursor.Line + 1; got != tc.line {
			t.Errorf("%s = %d 行目, want %d", tc.keys, got, tc.line)
		}
	}
	// 最後の行が閉じた範囲の中にあれば、残る行が一番下である。
	s := New(newBuffer("a\nb\nc\nd"), input.NewParser(defaultKeymap()), testOperations)
	tb := &fold.Table{}
	tb.Set("x", []fold.Span{{Start: 1, End: 4}}, 4)
	tb.CloseAll()
	s.Folds = func() *fold.Table { return tb }
	feedKeys(s, "5j")
	if s.cursor != (buffer.Position{Line: 1}) {
		t.Errorf("5j = %+v, want 1:0", s.cursor)
	}
	if rs := feedKeys(s, "j"); !errors.Is(rs[0].Err, ErrFailed) {
		t.Errorf("一番下の j = %v, want 失敗", rs[0].Err)
	}
}

// foldScreenLines は、行を 40 列で折り返す、見た目の行の数え方の偽物である（半角の文字だけを扱う）。
type foldScreenLines struct{}

func (foldScreenLines) Wrap() bool               { return true }
func (foldScreenLines) Width() int               { return 40 }
func (foldScreenLines) BreakWidth() int          { return 0 }
func (foldScreenLines) Rows(_ int, l string) int { return max((len(l)+39)/40, 1) }

// 行を折り返すとき、閉じた範囲の残る行が長くても、gj と gk は 1 行として動く。望みの列の数え方は Neovim 0.12.5 と同じである
// （2026-12-23 に 40 列の窓で取った値。残る行は 102 文字、ほかの行は 14 文字）。
//
// req: FR-465
func TestFoldDisplayLines(t *testing.T) {
	for _, tc := range []struct {
		line, byte int
		keys       string
		want       string
	}{
		{3, 60, "gj", "13,13 20"},
		{13, 5, "gk", "3,85 85"},
		{13, 5, "gkgk", "2,13 85"},
		{1, 8, "2gj", "3,8 8"},
	} {
		s, tb := foldState()
		s.ScreenLines = foldScreenLines{}
		edit := buffer.Edit{Range: buffer.Range{Start: pos(2, 14), End: pos(2, 14)}, Text: strings.Repeat(" 0123456789", 8)}
		if _, err := s.buf.Apply(buffer.Transaction{BaseVersion: s.buf.Version(), Edits: []buffer.Edit{edit}}); err != nil {
			t.Fatal(err)
		}
		tb.CloseAll()
		s.SetCursor(pos(tc.line-1, tc.byte))
		feedKeys(s, tc.keys)
		if got := fmt.Sprintf("%d,%d %d", s.cursor.Line+1, s.cursor.Byte, s.want); got != tc.want {
			t.Errorf("%d,%d から %s = %s, want %s", tc.line, tc.byte, tc.keys, got, tc.want)
		}
	}
}

// 1 万行に 1,000 個の範囲がある大きいファイルの j と k を、範囲が無いとき、すべて開いているとき、すべて閉じているときで測る。
func BenchmarkFoldDown(b *testing.B) {
	var spans []fold.Span
	for i := range 1000 {
		spans = append(spans, fold.Span{Start: i * 10, End: i*10 + 9})
	}
	text := strings.Repeat("\tfunc example() string { return \"abc\" } // comment\n", 10000)
	for _, name := range []string{"none", "open", "closed"} {
		b.Run(name, func(b *testing.B) {
			s := New(buffer.New(text), input.NewParser(defaultKeymap()), testOperations)
			if name != "none" {
				t := &fold.Table{}
				t.Set("x", spans, 10000)
				if name == "closed" {
					t.CloseAll()
				}
				s.Folds = func() *fold.Table { return t }
			}
			feedKeys(s, "1000G")
			down, up := editcmd.MustParseKeys("50j"), editcmd.MustParseKeys("50k")
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				for _, k := range down {
					s.Feed(k)
				}
				for _, k := range up {
					s.Feed(k)
				}
			}
		})
	}
}
