package command

import (
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/editcmd"
)

// 前の値を読むだけの操作（n、@@ など）は、読んだ値を確定しない。先に始まって止まっていた処理が後から決める値が残る。
// 値を新しく決めた操作（/、@d）と、新しい変更である . の値は、止まっていた処理の値より優先する。
//
// req: FR-58
func TestRereadDoesNotConfirm(t *testing.T) {
	for _, tt := range []struct {
		// first は共有する値を決めるキー、other は処理が止まっている間に b で打つキー、held は止まっていた処理の続きのキーである。
		name, first, other, held string
		got                      func(s *State) string
		want                     string
	}{
		{"n", "/b<CR>", "n", "/c<CR>", func(s *State) string { return s.LastSearch().Pattern }, "c"},
		{"/", "/b<CR>", "/a<CR>", "/c<CR>", func(s *State) string { return s.LastSearch().Pattern }, "a"},
		{":s の空のパターン", "/b<CR>", ":s//X/<CR>", "/c<CR>", func(s *State) string { return s.LastSearch().Pattern }, "c"},
		{";", "fb", "0;", "fc", func(s *State) string { return string(s.LastFind().Char) }, "c"},
		{"@@", "@d", "@@", "@e", func(s *State) string { return string(s.lastPlayed) }, "e"},
		{"@d", "@d", "@d", "@e", func(s *State) string { return string(s.lastPlayed) }, "d"},
		{".", "x", ".", "~", func(s *State) string { return s.dot.Action.ID }, "delete-char"},
		{"入力の .", "iQ<Esc>", ".", "x", func(s *State) string { return s.dot.Action.ID }, "insert"},
		{"選択の .", "vld", ".", "x", func(s *State) string { return s.dot.Operator.ID }, "delete"},
		{"2.", "x", "2.", "~", func(s *State) string { return s.dot.Action.ID }, "delete-char"},
	} {
		a, b := setup(t, "|abcabc abcabc"), setup(t, "|abcabc abcabc")
		b.Attach(a.Shared)
		a.registers.Set('d', Register{Text: "l"})
		a.registers.Set('e', Register{Text: "l"})
		feedKeys(a, tt.first)
		held := a.confirmed.newWork()
		feedKeys(b, tt.other)
		a.begin(held)
		for _, k := range editcmd.MustParseKeys(tt.held) {
			a.feed(k)
		}
		if r := a.take(); r.Err != nil {
			t.Errorf("%s: 続きの err = %v", tt.name, r.Err)
		}
		if got := tt.got(b); got != tt.want {
			t.Errorf("%s: 後の値 = %q, want %q", tt.name, got, tt.want)
		}
	}
}
