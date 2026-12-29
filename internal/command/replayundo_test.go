package command

import (
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/editcmd"
)

// 再生が u で再生の前の変更を取り消した後に、外部のコマンドで止まったら、続きの変更を、残った前の変更の単位へつながない。
// つなぐと、1 回の u で、再生の前に打った変更まで戻る。期待値は、2026-12-29 に Vim 9.1 で確かめた。
//
// req: FR-07, FR-81
func TestReplayUndoKeepsEarlierUnit(t *testing.T) {
	for _, tt := range []struct {
		macro string
		// want は、再生の後と、u を 1 回ずつ打った後の本文である。
		want []string
	}{
		{"u:.!cat<CR>x", []string{"cdef", "bcdef", "abcdef"}},
		// 再生が作った単位でも、u と <C-r> の後の変更はつながない。
		{"xu<C-r>:.!cat<CR>x", []string{"ef", "def", "cdef", "bcdef"}},
	} {
		s := setup(t, "|abcdef")
		feedKeys(s, "xx")
		keys := editcmd.MustParseKeys(tt.macro)
		s.registers.named[0] = Register{Text: rawText(keys), keys: keys, filled: true}
		res := feedKeys(s, "@a")
		last := res[len(res)-1]
		for steps := 0; last.Shell != nil && steps < 5; steps++ {
			out, status, err := shCommand(last.Shell.Cmd, last.Shell.Input)
			if fin := s.FinishShell(last.Shell, out, status, err); fin.Err != nil {
				t.Fatalf("FinishShell: %v", fin.Err)
			}
			last = s.ContinueReplay(last.Remaining)
		}
		for i, want := range tt.want {
			if i > 0 {
				feedKeys(s, "u")
			}
			if got := s.buf.Text(); got != want {
				t.Fatalf("%s の後に u を %d 回 = %q, want %q", tt.macro, i, got, want)
			}
		}
	}
}
