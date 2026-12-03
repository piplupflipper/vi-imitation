package client

import "testing"

// stripPasteMarks は、貼り付けの括弧の印を外す。<Esc> の単独、ESC [ と ESC [ 20 で終わる塊（F9 の途中）は保留せずにそのまま返す
// （PR #518 の再レビューの推奨 1）。
// pasteModeTracker は、ESC [ ? 2004 h と l を、番号をまとめた形（ESC [ ? 1049 ; 2004 h、ESC [ ? 2004 ; 1049 l）と、
// 塊の境目で切れた形でも読み、2004 を含まない列では変えない（PR #518 の再レビューの推奨 3）。
//
// req: FR-356
func TestRelayPaste(t *testing.T) {
	for in, want := range map[string]string{
		"a\x1b[200~bc\x1b[201~d": "abcd",
		"\x1b":                   "\x1b",
		"\x1b[":                  "\x1b[",
		"\x1b[20":                "\x1b[20",
		"\x1b[A\x1b[2~\x1b[20~":  "\x1b[A\x1b[2~\x1b[20~",
	} {
		if got := string(stripPasteMarks([]byte(in))); got != want {
			t.Errorf("stripPasteMarks(%q) = %q, want %q", in, got, want)
		}
	}

	steps := []struct {
		out  string
		want bool
	}{
		{"x\x1b[?20", false},
		{"04hy", true},
		{"zzz\x1b[?25l\x1b[?1049h", true},
		{"\x1b[?2004l", false},
		{"\x1b[?1049;2004h", true},
		{"\x1b[?1;20041l", true},
		{"\x1b[?2004;1049l", false},
		{"\x1b[?1049;2", false},
		{"004h", true},
	}
	var tr pasteModeTracker
	for _, s := range steps {
		if got := tr.observe([]byte(s.out)); got != s.want {
			t.Errorf("observe(%q) = %v, want %v", s.out, got, s.want)
		}
	}
}
