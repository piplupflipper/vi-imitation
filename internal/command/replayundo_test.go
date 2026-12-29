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
	s := setup(t, "|abcdef")
	feedKeys(s, "xx")
	s.registers.named[0] = Register{Text: "u:.!cat\rx", keys: editcmd.MustParseKeys("u:.!cat<CR>x"), filled: true}
	res := feedKeys(s, "@a")
	last := res[len(res)-1]
	for steps := 0; last.Shell != nil && steps < 5; steps++ {
		out, status, err := shCommand(last.Shell.Cmd, last.Shell.Input)
		if fin := s.FinishShell(last.Shell, out, status, err); fin.Err != nil {
			t.Fatalf("FinishShell: %v", fin.Err)
		}
		last = s.ContinueReplay(last.Remaining)
	}
	for _, step := range []struct{ key, want string }{{"", "cdef"}, {"u", "bcdef"}, {"u", "abcdef"}} {
		feedKeys(s, step.key)
		if got := s.buf.Text(); got != step.want {
			t.Fatalf("%q の後 = %q, want %q", step.key, got, step.want)
		}
	}
}
