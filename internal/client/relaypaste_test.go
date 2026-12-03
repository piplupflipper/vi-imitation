package client

import "testing"

// pasteFilter は、貼り付けの括弧の印を外し、塊の境目で切れた印も外す。印の途中と見て保留したバイトは、flush でそのまま返す。
// pasteModeTracker は、塊の境目で切れた ESC [ ? 2004 h と l も読む（PR #518 のレビューの推奨 1）。
//
// req: FR-356
func TestRelayPaste(t *testing.T) {
	var f pasteFilter
	got := string(f.strip([]byte("a\x1b[20"))) + string(f.strip([]byte("0~bc\x1b[201"))) + string(f.strip([]byte("~d\x1b")))
	if got != "abcd" {
		t.Errorf("strip = %q, want abcd", got)
	}
	if p := string(f.flush()); p != "\x1b" {
		t.Errorf("flush = %q, want 保留した ESC", p)
	}
	if got := string(f.strip([]byte("\x1b[A\x1b[2~"))); got != "\x1b[A\x1b[2~" {
		t.Errorf("strip = %q, want 括弧でない列はそのまま", got)
	}

	var tr pasteModeTracker
	if tr.observe([]byte("x\x1b[?20")) || !tr.observe([]byte("04hy")) {
		t.Error("切れた ESC [ ? 2004 h を読まない")
	}
	if !tr.observe([]byte("zzz")) || tr.observe([]byte("\x1b[?2004l")) {
		t.Error("ESC [ ? 2004 l で止めない")
	}
}
