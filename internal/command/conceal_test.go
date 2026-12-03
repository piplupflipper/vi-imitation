package command

import (
	"regexp"
	"strings"
	"testing"
)

// linkConceal は、行の中の markdown のリンク [text](url) の [ と ](url) を隠す、試験用の Conceal である（markdown の描画の拡張機能が
// 隠す範囲と同じ形）。バッファのテキストから毎回求めるので、編集の後も今のテキストの範囲を返す。
type linkConceal struct{}

var linkPattern = regexp.MustCompile(`\[[^\]]*\]\([^)]*\)`)

func (linkConceal) Active() bool { return true }

func (linkConceal) Hidden(_ int, line string, b int) bool {
	for _, m := range linkPattern.FindAllStringIndex(line, -1) {
		bracket := m[0] + strings.IndexByte(line[m[0]:m[1]], ']')
		if b == m[0] || b >= bracket && b < m[1] {
			return true
		}
	}
	return false
}

// setupConceal は、setup と同じ State に linkConceal を差し込む。
func setupConceal(t *testing.T, text string) *State {
	t.Helper()
	s := setup(t, text)
	s.Conceal = linkConceal{}
	return s
}

// ノーマルモードの w、e、b、h、l は、回数の 1 回ずつ、着地点が隠した文字なら同じ動作を繰り返す（オーナーの nvim の markdown/motions.lua と同じ）。
// [hoge](fuga/piyo.html) の [ と ](fuga/piyo.html) を隠した行で、w は hoge に 1 回だけ止まる（Neovim 0.12.5 の素の w は 9 回止まる）。
//
// req: FR-371
func TestConcealWordMotions(t *testing.T) {
	const text = "x [hoge](fuga/piyo.html) y"
	tests := []struct {
		name  string
		start int
		keys  []string
		want  []int
	}{
		{"w", 0, []string{"w"}, []int{3}},
		{"w を続けて", 0, []string{"w", "w"}, []int{3, 25}},
		{"回数の 1 回ずつ飛ばす", 0, []string{"2w"}, []int{25}},
		// W はリンクの全体を 1 語にするので、隠した [ に着いた後、次の y へ進む。
		{"W", 0, []string{"W"}, []int{25}},
		{"e", 0, []string{"e"}, []int{6}},
		{"e を続けて", 0, []string{"e", "e"}, []int{6, 25}},
		{"b", 25, []string{"b"}, []int{3}},
		{"B", 25, []string{"B"}, []int{0}},
		{"l", 6, []string{"l"}, []int{24}},
		{"h", 24, []string{"h"}, []int{6}},
		{"h で [ を飛ばす", 3, []string{"h"}, []int{1}},
	}
	for _, tt := range tests {
		s := setupConceal(t, text)
		s.SetCursor(pos(0, tt.start))
		for i, k := range tt.keys {
			feedKeys(s, k)
			if got := s.Cursor().Byte; got != tt.want[i] {
				t.Errorf("%s: %s の後 = %d, want %d", tt.name, k, got, tt.want[i])
			}
		}
	}
	// 隠していない State では、今までどおり隠した文字にも止まる。
	s := setup(t, text)
	feedKeys(s, "w")
	if got := s.Cursor().Byte; got != 2 {
		t.Errorf("隠さない w = %d, want 2", got)
	}
}

// 隠した文字から出られない l（行の最後の見える文字の後ろがすべて隠れている）は、Vim の行末の l と同じく失敗し、カーソルを動かさない。
//
// req: FR-371
func TestConcealRightAtEnd(t *testing.T) {
	s := setupConceal(t, "tail[](u)")
	s.SetCursor(pos(0, 3))
	res := feedKeys(s, "l")
	if res[0].Err == nil || s.Cursor().Byte != 3 {
		t.Errorf("l = %v, cursor %d, want a failure at 3", res[0].Err, s.Cursor().Byte)
	}
	// 隠した文字の後に見える文字があれば移る。
	s = setupConceal(t, "tail[x](u)z")
	s.SetCursor(pos(0, 3))
	feedKeys(s, "l")
	if got := s.Cursor().Byte; got != 5 {
		t.Errorf("l = %d, want 5（x）", got)
	}
}

// オペレーターの後の移動は、隠した文字も本文の文字として数える（dw は hoge だけを消す）。オペレーターの後のカーソルが隠した文字の上なら、
// 後ろの見える文字へ移す。
//
// req: FR-372, FR-370
func TestConcealOperator(t *testing.T) {
	s := setupConceal(t, "x [hoge](url) y")
	s.SetCursor(pos(0, 3))
	feedKeys(s, "dw")
	if got := s.buf.Line(0); got != "x [](url) y" {
		t.Errorf("dw = %q", got)
	}
	if got := s.Cursor().Byte; got != 9 {
		t.Errorf("dw の後のカーソル = %d, want 9（隠した ](url) の後ろの空白）", got)
	}
	s = setupConceal(t, "x [hoge](url) y")
	s.SetCursor(pos(0, 3))
	feedKeys(s, "cwab<Esc>")
	if got := s.buf.Line(0); got != "x [ab](url) y" {
		t.Errorf("cw = %q", got)
	}
	if got := s.Cursor().Byte; got != 4 {
		t.Errorf("cw の後のカーソル = %d, want 4（b）", got)
	}
}

// j と k で隠した文字に着いたら、後ろの見える文字へ移し、望みの列は保つ。$ で行末の文字が隠れていれば、前の見える文字へ移す。
// 0 と ^ で行頭の文字が隠れていれば、後ろの見える文字へ移す。
//
// req: FR-370
func TestConcealVertical(t *testing.T) {
	s := setupConceal(t, "abcdefghijk\n[a](bcdefghi) z\nabcdefghijk")
	s.SetCursor(pos(0, 6))
	feedKeys(s, "j")
	if got := s.Cursor(); got != pos(1, 13) {
		t.Errorf("j = %v, want 1:13（隠した URL の後ろの空白）", got)
	}
	feedKeys(s, "j")
	if got := s.Cursor(); got != pos(2, 6) {
		t.Errorf("j j = %v, want 2:6（望みの列を保つ）", got)
	}
	feedKeys(s, "k0")
	if got := s.Cursor(); got != pos(1, 1) {
		t.Errorf("0 = %v, want 1:1", got)
	}
	s = setupConceal(t, "tail[x](u)")
	feedKeys(s, "$")
	if got := s.Cursor(); got != pos(0, 5) {
		t.Errorf("$ = %v, want 0:5（x）", got)
	}
	s = setupConceal(t, "tail[](u)")
	feedKeys(s, "$")
	if got := s.Cursor(); got != pos(0, 3) {
		t.Errorf("$ = %v, want 0:3（l）", got)
	}
}

// 検索で隠した文字に着いたら、向きによらず後ろの見える文字へ移す（一致の始まりが隠れていても、一致の中の見える文字に置く）。
//
// req: FR-370
func TestConcealSearch(t *testing.T) {
	s := setupConceal(t, "abc [hoge](fuga) def [hoge](x)")
	feedKeys(s, "/\\[ho<CR>")
	if got := s.Cursor().Byte; got != 5 {
		t.Errorf("/ = %d, want 5（h）", got)
	}
	feedKeys(s, "n")
	if got := s.Cursor().Byte; got != 22 {
		t.Errorf("n = %d, want 22", got)
	}
	feedKeys(s, "N")
	if got := s.Cursor().Byte; got != 5 {
		t.Errorf("N = %d, want 5", got)
	}
	feedKeys(s, "/fuga<CR>")
	if got := s.Cursor().Byte; got != 16 {
		t.Errorf("/fuga = %d, want 16（隠した URL の後ろの空白）", got)
	}
}

// ビジュアルモードでも、選択の動く側の端（カーソル）を隠した文字の上に置かない。
//
// req: FR-370, FR-371
func TestConcealVisual(t *testing.T) {
	s := setupConceal(t, "x [hoge](url) y")
	feedKeys(s, "vw")
	if got := s.Cursor().Byte; got != 3 {
		t.Errorf("vw = %d, want 3", got)
	}
	feedKeys(s, "e")
	if got := s.Cursor().Byte; got != 6 {
		t.Errorf("vwe = %d, want 6", got)
	}
	feedKeys(s, "l")
	if got := s.Cursor().Byte; got != 13 {
		t.Errorf("vwel = %d, want 13", got)
	}
	feedKeys(s, "d")
	if got := s.buf.Line(0); got != "y" {
		t.Errorf("vweld = %q, want %q", got, "y")
	}
}

// インサートモードでは移さない。隠した文字の位置にもカーソルを置け、<Esc> の後に隠した文字の上なら移す。
// 拡張機能が範囲を送り直して、ノーマルモードのカーソルが隠した文字の上に残ったら、次のキーを解釈する前に後ろの見える文字へ移す
// （x は隠した文字を消さない）。
//
// req: FR-373, FR-370
func TestConcealInsert(t *testing.T) {
	s := setupConceal(t, "x [hoge](url) y")
	s.SetCursor(pos(0, 6))
	feedKeys(s, "a")
	if got := s.Cursor().Byte; got != 7 {
		t.Errorf("a = %d, want 7（隠した ] の前）", got)
	}
	feedKeys(s, "<Right>")
	if got := s.Cursor().Byte; got != 8 {
		t.Errorf("a<Right> = %d, want 8", got)
	}
	feedKeys(s, "<Esc>")
	if got := s.Cursor().Byte; got != 6 {
		t.Errorf("<Esc> = %d, want 6（隠した ] を避けて前の e）", got)
	}
	s = setupConceal(t, "x [hoge](url) y")
	s.SetCursor(pos(0, 8))
	feedKeys(s, "x")
	if got := s.buf.Line(0); got != "x [hoge](url)y" {
		t.Errorf("x = %q（隠した文字を消した）", got)
	}
}
