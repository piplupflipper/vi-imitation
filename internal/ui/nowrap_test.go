package ui

import (
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
)

// nowrapText は、折り返さない塊の確かめに使うテキストである。1 行目と 5 行目は塊の外の長い行、2〜4 行目が塊（テーブルの行）である。
//
//	0: 30 文字の行（20 列なら 2 行に折り返す）
//	1: "|" から始まる 30 列の行
//	2: "|" から始まる 30 列の行
//	3: "+" から始まる 30 列の罫線の行
//	4: 30 文字の行
func nowrapText() *buffer.Buffer {
	return buffer.New(strings.Join([]string{
		"abcdefghijklmnopqrstuvwxyz0123",
		"| aaaa | bbbb | cccc | dddd  |",
		"| 1111 | 2222 | 3333 | 4444  |",
		"+------+------+------+------+-",
		"ABCDEFGHIJKLMNOPQRSTUVWXYZ0123",
	}, "\n") + "\n")
}

// nowraps は、行の範囲 [start, end) の塊を 1 つ持つ表を返す。
func nowraps(blocks ...[2]int) *NoWraps {
	var l []*NoWrapBlock
	for _, b := range blocks {
		l = append(l, NewNoWrapBlock(b[0], b[1]))
	}
	v := &NoWraps{}
	v.SetLayers([][]*NoWrapBlock{l})
	return v
}

// 行を折り返す窓で、塊の行は折り返さずに右の端で切り、塊の外の行は折り返す。カーソルを塊の長い行の右へ動かすと、塊の行がそろって左へずれ、
// 塊の外の行は動かない。カーソルが塊を出ても、塊の位置は保つ。
//
// req: FR-388, FR-389
func TestNoWrapRender(t *testing.T) {
	b := nowrapText()
	nw := nowraps([2]int{1, 4})
	r := newRenderer(20, 10)
	frame := func(line, byteOff int) *Frame {
		return &Frame{Text: b, Cursor: pos(line, byteOff), Wrap: true, LineLayout: LineLayout{NoWrap: nw}}
	}
	s := r.Render(frame(1, 0))
	want := []string{
		"abcdefghijklmnopqrst",
		"uvwxyz0123",
		"| aaaa | bbbb | cccc",
		"| 1111 | 2222 | 3333",
		"+------+------+-----",
		"ABCDEFGHIJKLMNOPQRST",
		"UVWXYZ0123",
	}
	if got := rowTexts(s, 7); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("塊の行を折り返さない画面:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	// 2 行目の 26 列目（"d"）へ動くと、右の端を越えるので、カーソルを幅の半分の位置（10 列目）に置くように、塊の行がそろって 15 列ずれる。
	s = r.Render(frame(1, 25))
	want = []string{
		"abcdefghijklmnopqrst",
		"uvwxyz0123",
		" cccc | dddd  |",
		" 3333 | 4444  |",
		"------+------+-",
		"ABCDEFGHIJKLMNOPQRST",
		"UVWXYZ0123",
	}
	if got := rowTexts(s, 7); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("塊を横にずらした画面:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if s.Cursor.Row != 2 || s.Cursor.Col != 10 {
		t.Errorf("カーソル = %d,%d, want 2,10", s.Cursor.Row, s.Cursor.Col)
	}
	// 塊の外の行へ出ても、塊の位置は保つ。
	s = r.Render(frame(4, 3))
	if got := rowTexts(s, 7); got[2] != " cccc | dddd  |" || got[5] != "ABCDEFGHIJKLMNOPQRST" {
		t.Errorf("塊を出た後の画面 = %q", got)
	}
	if s.Cursor.Row != 5 || s.Cursor.Col != 3 {
		t.Errorf("塊の外のカーソル = %d,%d, want 5,3", s.Cursor.Row, s.Cursor.Col)
	}
	// 塊の行へ戻っても、カーソルが余白を残して見えていれば動かさない（3 行目の 16 列目は 1 列目に見えている）。
	s = r.Render(frame(2, 16))
	if got := rowTexts(s, 7); got[3] != " 3333 | 4444  |" || s.Cursor.Col != 1 {
		t.Errorf("塊へ戻った画面 = %q、カーソルの列 %d", got, s.Cursor.Col)
	}
}

// 行を折り返さない窓では、塊の一覧があっても今までと同じに描く（窓の全体が横にスクロールする）。
//
// req: FR-388
func TestNoWrapIgnoredWithoutWrap(t *testing.T) {
	b := nowrapText()
	nw := nowraps([2]int{1, 4})
	with := newRenderer(20, 10).Render(&Frame{Text: b, Cursor: pos(1, 25), LineLayout: LineLayout{NoWrap: nw}})
	without := newRenderer(20, 10).Render(&Frame{Text: b, Cursor: pos(1, 25)})
	if got, want := rowTexts(with, 6), rowTexts(without, 6); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("折り返さない窓の画面 = %q, want %q", got, want)
	}
	if with.Cursor != without.Cursor {
		t.Errorf("カーソル = %+v, want %+v", with.Cursor, without.Cursor)
	}
	if nw.groups[0].left() != 0 {
		t.Errorf("折り返さない窓で塊の位置を動かした: %d", nw.groups[0].left())
	}
}

// WrapLines は、塊の行の高さを 1 とし、列を塊の左の端から数える。Column は、文字を見せるように塊の位置を動かした後の位置から数える。
// 塊の外の行は今までどおり折り返して数える。マウスで押した位置（HitTest）も、塊の行では塊の左の端からの列である。
//
// req: FR-388, FR-389
func TestNoWrapWrapLines(t *testing.T) {
	b := nowrapText()
	nw := nowraps([2]int{1, 4})
	r := newRenderer(20, 10)
	r.Render(&Frame{Text: b, Cursor: pos(1, 25), Wrap: true, LineLayout: LineLayout{NoWrap: nw}})
	left := nw.groups[0].left() // 15
	if left != 15 {
		t.Fatalf("塊の位置 = %d, want 15", left)
	}
	wl := r.WrapLines(LineLayout{NoWrap: nw})
	if got := wl.Rows(1, b.Line(1)); got != 1 {
		t.Errorf("塊の行の Rows = %d, want 1", got)
	}
	if got := wl.Rows(0, b.Line(0)); got != 2 {
		t.Errorf("塊の外の行の Rows = %d, want 2", got)
	}
	// 見えている文字は、今の左の端からの列である。
	if got := wl.Column(2, b.Line(2), 20); got != 5 {
		t.Errorf("Column(20) = %d, want 5", got)
	}
	if got := wl.ByteAt(2, b.Line(2), 5); got != 20 {
		t.Errorf("ByteAt(5) = %d, want 20", got)
	}
	// 画面の外の文字は、その文字を幅の半分の位置に置くように動かした後の左の端（2 列目なら 0 列目）からの列である。
	if got := wl.Column(2, b.Line(2), 2); got != 2 {
		t.Errorf("Column(2) = %d, want 2", got)
	}
	if got := wl.ByteAt(2, b.Line(2), 2); got != 17 {
		t.Errorf("ByteAt(2) = %d, want 17（今の左の端から数える）", got)
	}
	// 行末の位置も、画面の幅の中の列になる（gj と gk が塊の行を 1 つの見た目の行として数える）。
	if got := wl.Column(2, b.Line(2), len(b.Line(2))); got >= wl.Width() {
		t.Errorf("Column(行末) = %d, want < %d", got, wl.Width())
	}
	// 塊の外の行は、折り返すときの列（見た目の行の番号 × 幅 + 列）である。
	if got := wl.Column(0, b.Line(0), 25); got != 25 {
		t.Errorf("塊の外の Column(25) = %d, want 25", got)
	}
	// 画面の 4 行目（バッファの 3 行目）の 4 列目は、塊の左の端から 4 列目（行の 19 バイト目）である。
	h := r.HitTest(3, 4, HitNone)
	if h.Area != HitText || h.Line != 2 || h.Col != 4 || wl.ByteAt(2, b.Line(2), h.Col) != 19 {
		t.Errorf("塊の行の HitTest = %+v（ByteAt %d）, want 2 行目の 4 列目（19 バイト目）", h, wl.ByteAt(2, b.Line(2), h.Col))
	}
}

// 重なる塊はつないで 1 つの塊にし、同じ位置から描く。隣り合うだけの塊は別の塊である。
// 新しい一覧の塊は、前の一覧の重なる塊の位置を引き継ぐ。
//
// req: FR-388, FR-389
func TestNoWrapGroups(t *testing.T) {
	a, c, d := NewNoWrapBlock(1, 3), NewNoWrapBlock(2, 5), NewNoWrapBlock(5, 6)
	a.left, c.left, d.left = 4, 9, 7
	v := &NoWraps{}
	v.SetLayers([][]*NoWrapBlock{{a, d}, {c, NewNoWrapBlock(8, 8)}})
	if len(v.groups) != 2 || v.groups[0].start != 1 || v.groups[0].end != 5 || v.groups[1].start != 5 {
		t.Fatalf("groups = %+v", v.groups)
	}
	if a.left != 4 || c.left != 4 || d.left != 7 {
		t.Errorf("つないだ塊の位置 = %d, %d, %d, want 4, 4, 7", a.left, c.left, d.left)
	}
	if v.group(0) != nil || v.group(4).start != 1 || v.group(5).start != 5 || v.group(6) != nil || v.group(8) != nil {
		t.Error("group が行の塊を引けない")
	}
	n1, n2 := NewNoWrapBlock(3, 7), NewNoWrapBlock(9, 10)
	InheritNoWrapLeft([]*NoWrapBlock{d, a}, []*NoWrapBlock{n1, n2})
	if n1.left != 7 || n2.left != 0 {
		t.Errorf("引き継いだ位置 = %d, %d, want 7, 0", n1.left, n2.left)
	}
}

// 塊の行の上の横のホイール（SetNoWrapLeft）は、その塊の位置だけを送る。カーソルが塊の外なら、次の描画でも位置を保つ。
//
// req: FR-389
func TestNoWrapSetLeft(t *testing.T) {
	b := nowrapText()
	nw := nowraps([2]int{1, 4})
	r := newRenderer(20, 10)
	f := &Frame{Text: b, Cursor: pos(0, 0), Wrap: true, LineLayout: LineLayout{NoWrap: nw}}
	r.Render(f)
	if start, end, left, ok := r.NoWrapBlock(2); !ok || start != 1 || end != 4 || left != 0 {
		t.Fatalf("NoWrapBlock(2) = %d, %d, %d, %v", start, end, left, ok)
	}
	if _, _, _, ok := r.NoWrapBlock(0); ok {
		t.Error("塊の外の行で NoWrapBlock が ok")
	}
	r.SetNoWrapLeft(3, 6)
	s := r.Render(f)
	if got := rowTexts(s, 5); got[2] != " | bbbb | cccc | ddd" || got[3] != " | 2222 | 3333 | 444" || got[0] != "abcdefghijklmnopqrst" {
		t.Errorf("送った後の画面 = %q", got)
	}
	if got := r.NoWrapColumn(1, b.Line(1), 9); got != 9 {
		t.Errorf("NoWrapColumn = %d, want 9", got)
	}
	if got := r.NoWrapByteAt(1, b.Line(1), 9); got != 9 {
		t.Errorf("NoWrapByteAt = %d, want 9", got)
	}
}
