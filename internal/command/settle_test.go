package command

import (
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/input"
)

// 入力を始める操作（i）で始まる長い登録（iab）の途中まで打って外れたら、操作を実行した後の残りのキー（a）と続くキーを、
// インサートモードのキーとして解釈する。マクロの再生と時間切れでも同じである（PR #1074 のレビューの必須 3）。
//
// 期待値は、2026-12-29 に Vim 9.1 で、同じ左辺を nnoremap で割り当てて確かめた。
//
// req: FR-02
func TestLongerBindingInsertRest(t *testing.T) {
	const rest = "\nnext line\nthird one"
	for _, tt := range []struct{ lhs, keys, text, cursor string }{
		{"iab", "ia<BS><Esc>", "bad idea" + rest, "0:0"},
		{"iab", "iax<Esc>", "axbad idea" + rest, "0:1"},
		{"iab", "ia<Esc>", "abad idea" + rest, "0:0"},
		{"iab", "iaab<Esc>", "aabbad idea" + rest, "0:2"},
		{"iab", "qqiax<Esc>q@q", "aaxxbad idea" + rest, "0:2"},
		{"Aab", "Aa<BS><Esc>", "bad idea" + rest, "0:7"},
		{"Aab", "Aax<Esc>", "bad ideaax" + rest, "0:9"},
		{"Aab", "qqAax<Esc>q@q", "bad ideaaxax" + rest, "0:11"},
		{"Iab", "Ia<BS><Esc>", "bad idea" + rest, "0:0"},
		{"Iab", "Iax<Esc>", "axbad idea" + rest, "0:1"},
		{"Iab", "qqIax<Esc>q@q", "axaxbad idea" + rest, "0:1"},
		{"oab", "oa<BS><Esc>", "bad idea\n" + rest, "1:0"},
		{"oab", "oax<Esc>", "bad idea\nax" + rest, "1:1"},
		{"oab", "qqoax<Esc>q@q", "bad idea\nax\nax" + rest, "2:1"},
		{"Oab", "Oa<BS><Esc>", "\nbad idea" + rest, "0:0"},
		{"Oab", "Oax<Esc>", "ax\nbad idea" + rest, "0:1"},
		{"aab", "aa<BS><Esc>", "bad idea" + rest, "0:0"},
		{"aab", "aax<Esc>", "baxad idea" + rest, "0:2"},
		{"aab", "qqaax<Esc>q@q", "baxaxad idea" + rest, "0:4"},
		{"cwab", "cwa<BS><Esc>", " idea" + rest, "0:0"},
		{"cwab", "cwax<Esc>", "ax idea" + rest, "0:1"},
		{"cwab", "qqcwax<Esc>q@q", "aax idea" + rest, "0:2"},
		{"Cab", "Ca<BS><Esc>", rest, "0:0"},
		{"Cab", "Cax<Esc>", "ax" + rest, "0:1"},
		{"Cab", "qqCax<Esc>q@q", "aax" + rest, "0:2"},
		{"Sab", "Sa<BS><Esc>", rest, "0:0"},
		{"Sab", "Sax<Esc>", "ax" + rest, "0:1"},
		{"Sab", "qqSax<Esc>q@q", "ax" + rest, "0:1"},
	} {
		km := input.DefaultKeymap()
		if err := km.Bind(input.Binding{Kind: input.BindAction, Keys: editcmd.MustParseKeys(tt.lhs), Ref: editcmd.Ref{ID: "undo"}}); err != nil {
			t.Fatal(err)
		}
		s := setupKeymap(t, "|bad idea"+rest, km)
		feedKeys(s, tt.keys)
		if got := s.buf.Text(); got != tt.text || s.Cursor().String() != tt.cursor || s.Mode() != ModeNormal {
			t.Errorf("%s を登録した %s: 本文 %q、カーソル %s、モード %v, want %q、%s", tt.lhs, tt.keys, got, s.Cursor(), s.Mode(), tt.text, tt.cursor)
		}
	}

	// 時間切れ（Flush）でも、残りの a は append でなく文字になる。
	km := input.DefaultKeymap()
	if err := km.Bind(input.Binding{Kind: input.BindAction, Keys: editcmd.MustParseKeys("iab"), Ref: editcmd.Ref{ID: "undo"}}); err != nil {
		t.Fatal(err)
	}
	s := setupKeymap(t, "|bad idea", km)
	feedKeys(s, "ia")
	s.Flush()
	if got := s.buf.Text(); got != "abad idea" || s.Mode() != ModeInsert {
		t.Errorf("ia の時間切れの後: 本文 %q、モード %v", got, s.Mode())
	}
}
