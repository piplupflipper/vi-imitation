package ui

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
)

// crng は、行 line のバイトの範囲 [a, b) である。
func crng(line, a, b int) buffer.Range {
	return buffer.Range{Start: pos(line, a), End: pos(line, b)}
}

// 隠す範囲は、行のテキストの文字の境界に丸め、重なりと隣り合いをまとめて読む。
// 端が文字の途中なら、仮想テキストの位置と同じくその文字の位置にする（始まりはその文字から隠し、終わりはその文字を隠さない）。
// 結合文字を含む 1 文字の中だけを指す範囲は、何も隠さない。行の長さより後ろは切る。
//
// req: FR-368
func TestConcealSpans(t *testing.T) {
	tests := []struct {
		name string
		text string
		rs   []buffer.Range
		want []byteSpan
	}{
		{"そのまま", "[hoge](url)", []buffer.Range{crng(0, 0, 1), crng(0, 5, 11)}, []byteSpan{{0, 1}, {5, 11}}},
		{"全角の途中から全角の途中まで", "aあいb", []buffer.Range{crng(0, 2, 5)}, []byteSpan{{1, 4}}},
		{"結合文字の中だけ", "éx", []buffer.Range{crng(0, 1, 2)}, nil},
		{"結合文字を含む文字の途中から", "aéx", []buffer.Range{crng(0, 2, 4)}, []byteSpan{{1, 4}}},
		{"隣り合う範囲と重なる範囲をまとめる", "abcdefgh", []buffer.Range{crng(0, 1, 3), crng(0, 3, 4), crng(0, 6, 8), crng(0, 5, 7)}, []byteSpan{{1, 4}, {5, 8}}},
		{"行の長さより後ろを切る", "abc", []buffer.Range{crng(0, 2, 10), crng(0, 5, 9)}, []byteSpan{{2, 3}}},
	}
	for _, tt := range tests {
		c := NewConceals(tt.rs, 1)
		if got := c.spans(0, tt.text); !slices.Equal(got, tt.want) {
			t.Errorf("%s: spans = %v, want %v", tt.name, got, tt.want)
		}
	}
	// 拡張機能ごとの範囲を合わせて読む。範囲の無い行は nil である。
	c := &Conceals{}
	c.SetLayers([]*ConcealLayer{NewConcealLayer([]buffer.Range{crng(0, 0, 1)}, 2), NewConcealLayer([]buffer.Range{crng(0, 1, 2), crng(1, 2, 3)}, 2)})
	if got := c.spans(0, "abc"); !slices.Equal(got, []byteSpan{{0, 2}}) {
		t.Errorf("2 つの拡張機能の範囲 = %v", got)
	}
	if got := c.spans(5, "abc"); got != nil {
		t.Errorf("範囲の無い行 = %v", got)
	}
	// 同じ行でも、テキストが変われば丸め直す（覚えたテキストと比べる）。
	if got := c.spans(1, "aあ"); got != nil {
		t.Errorf("全角の中だけの範囲 = %v", got)
	}
	if got := c.spans(1, "abcd"); !slices.Equal(got, []byteSpan{{2, 3}}) {
		t.Errorf("テキストを変えた後 = %v", got)
	}
	for b, want := range []bool{false, false, true, false} {
		if got := c.Hidden(1, "abcd", b); got != want {
			t.Errorf("Hidden(%d) = %v, want %v", b, got, want)
		}
	}
	var none *Conceals
	if none.Hidden(0, "abc", 0) || !none.Empty() || none.Gen() != 0 {
		t.Error("nil の Conceals が範囲を持つ")
	}
}

// concealText は、オーナーの nvim の markdown/motions.lua のコメントの例（リンクの記法）と、折り返し、全角、タブ文字の行である。
func concealText() (*buffer.Buffer, *Conceals) {
	b := buffer.New("x [hoge](fuga/piyo.html) y\naaaaaaaaaa[bbbbbbbbbb]cccccccccc\n全角[隠す]の後\n[ab]\tx\ntail[hidden]\n")
	c := NewConceals([]buffer.Range{
		crng(0, 2, 3), crng(0, 7, 24),
		crng(1, 10, 22),
		crng(2, 6, 14),
		crng(3, 0, 1), crng(3, 3, 4),
		crng(4, 4, 12),
	}, b.LineCount())
	return b, c
}

// 隠した範囲の文字は描かず、後ろの本文を左へ詰める。折り返しは隠した後の見た目で数える（Neovim 0.12.5 は隠した文字も幅に数え、
// 20 列の画面で 1 行目を "x hoge" と " y" の 2 行に、2 行目を "aaaaaaaaaa" と "cccccccccc" の 2 行に分けた。2026-12-03 に tmux で確かめた）。
// タブ文字の幅は、隠した後の列から決める。
//
// req: FR-368, FR-369
func TestConcealRender(t *testing.T) {
	b, c := concealText()
	want := []string{"x hoge y", "aaaaaaaaaacccccccccc", "全角の後", "ab  x", "tail", "~"}
	for _, wrap := range []bool{false, true} {
		r := newRenderer(20, 8)
		checkRows(t, "隠す", r.Render(&Frame{Text: b, LineLayout: LineLayout{Conceal: c, TabStop: 4}, Wrap: wrap}), want)
	}
	r := newRenderer(20, 8)
	checkRows(t, "隠さない", r.Render(&Frame{Text: b, LineLayout: LineLayout{TabStop: 4}, Wrap: true}), []string{
		"x [hoge](fuga/piyo.h", "tml) y", "aaaaaaaaaa[bbbbbbbbb", "b]cccccccccc",
	})
	// 隠した後の幅で折り返す。
	r = newRenderer(12, 8)
	checkRows(t, "12 列で折り返す", r.Render(&Frame{Text: b, LineLayout: LineLayout{Conceal: c, TabStop: 4}, Wrap: true}), []string{
		"x hoge y", "aaaaaaaaaacc", "cccccccc", "全角の後",
	})
	// 隠した範囲の始まりの inline の仮想テキストは、範囲の代わりの文字列として出る。範囲の中の位置の inline も隠さない。
	v := NewVirtualTexts([]VirtualText{vt(0, 7, VirtualInline, "↗"), vt(4, 6, VirtualInline, "!")}, b.LineCount())
	r = newRenderer(20, 8)
	checkRows(t, "仮想テキスト", r.Render(&Frame{Text: b, LineLayout: LineLayout{Conceal: c, Virtual: v}}), []string{"x hoge↗ y", "aaaaaaaaaacccccccccc", "全角の後", "ab      x", "tail!"})
}

// 隠した文字の上のカーソル（インサートモードと、拡張機能が範囲を送り直した直後）は、次の見える文字の列に描く（Neovim 0.12.5 と同じ）。
// 行末まで隠していれば、行末の位置に描く。
//
// req: FR-369
func TestConcealCursor(t *testing.T) {
	b, c := concealText()
	tests := []struct {
		cur      buffer.Position
		row, col int
	}{
		{pos(0, 3), 0, 2},  // h
		{pos(0, 2), 0, 2},  // 隠した [ は h の列
		{pos(0, 10), 0, 6}, // 隠した URL の途中は、後ろの空白の列
		{pos(0, 25), 0, 7}, // y
		{pos(4, 6), 4, 4},  // 行末まで隠していれば行末の位置
		{pos(2, 14), 2, 4}, // 全角の後の「の」
	}
	for _, wrap := range []bool{false, true} {
		for _, tt := range tests {
			r := newRenderer(20, 8)
			s := r.Render(&Frame{Text: b, LineLayout: LineLayout{Conceal: c}, Wrap: wrap, Cursor: tt.cur})
			if s.Cursor.Row != tt.row || s.Cursor.Col != tt.col {
				t.Errorf("wrap %v, %v: cursor = %d,%d, want %d,%d", wrap, tt.cur, s.Cursor.Row, s.Cursor.Col, tt.row, tt.col)
			}
		}
	}
}

// 隠した文字の上のカーソルは、後ろの見える文字のセル（無ければ行末）に描き、ルーラーのバイトの列には実際の位置を出す
// （PR #526 のレビューの推奨 1）。表示の列は描いた列である。Neovim 0.12.5 のルーラーは、行末の隠した * の上で 1,13、
// 行の全部を隠した行の先頭で 2,1 だった（Neovim は表示の列に隠した文字も数えるので、1 つ目は表示の列を付けない）。
//
// req: FR-369
func TestConcealRuler(t *testing.T) {
	b := buffer.New("text **bold**\nALL: whole line hidden\n")
	c := NewConceals([]buffer.Range{crng(0, 5, 7), crng(0, 11, 13), crng(1, 0, 22)}, 2)
	for _, tt := range []struct {
		cur      buffer.Position
		ruler    string
		row, col int
	}{
		{pos(0, 12), "1,13-10", 0, 9},
		{pos(1, 0), "2,1", 1, 0},
		{pos(0, 10), "1,11-9", 0, 8},
	} {
		r := &Renderer{Width: 30, Height: 4, StatusLine: &StatusLine{Right: []string{"ruler"}}}
		s := r.Render(&Frame{Text: b, LineLayout: LineLayout{Conceal: c}, Cursor: tt.cur})
		if got := s.Grid.RowText(2); !strings.HasSuffix(strings.TrimRight(got, " "), tt.ruler) {
			t.Errorf("%v のルーラー: %q, want %q", tt.cur, got, tt.ruler)
		}
		if s.Cursor.Row != tt.row || s.Cursor.Col != tt.col {
			t.Errorf("%v の画面のカーソル = %d,%d, want %d,%d", tt.cur, s.Cursor.Row, s.Cursor.Col, tt.row, tt.col)
		}
	}
}

// 望みの列、ルーラーの列、見た目の行の数、マウスで押した位置は、隠した後の見た目で数える。列から文字を引くと、隠した文字は返らない。
//
// req: FR-369
func TestConcealColumns(t *testing.T) {
	b, c := concealText()
	l := LineLayout{Conceal: c, TabStop: 4}
	r := newRenderer(12, 8)
	r.Render(&Frame{Text: b, LineLayout: l, Wrap: true})
	counts := []struct {
		name string
		col  interface {
			Column(n int, line string, byteOff int) int
			ByteAt(n int, line string, col int) int
		}
	}{
		{"Columns", Columns{LineLayout: l}},
		{"WrapLines", r.WrapLines(l)},
	}
	line := b.Line(0)
	for _, cc := range counts {
		for _, tt := range []struct{ off, col int }{{0, 0}, {2, 2}, {3, 2}, {6, 5}, {7, 6}, {24, 6}, {25, 7}, {26, 8}} {
			if got := cc.col.Column(0, line, tt.off); got != tt.col {
				t.Errorf("%s.Column(%d) = %d, want %d", cc.name, tt.off, got, tt.col)
			}
		}
		for _, tt := range []struct{ col, off int }{{0, 0}, {1, 1}, {2, 3}, {5, 6}, {6, 24}, {7, 25}, {99, 25}} {
			if got := cc.col.ByteAt(0, line, tt.col); got != tt.off {
				t.Errorf("%s.ByteAt(%d) = %d, want %d", cc.name, tt.col, got, tt.off)
			}
		}
		// タブ文字の幅は隠した後の列から決める（"ab" の後のタブは 2 列で、x は 4 列目）。
		if got := cc.col.Column(3, b.Line(3), 5); got != 4 {
			t.Errorf("%s.Column(タブの後の x) = %d, want 4", cc.name, got)
		}
		// すべての文字を隠した行の後ろを引くと、最後の見える文字の位置を返す。
		if got := cc.col.ByteAt(4, b.Line(4), 10); got != 3 {
			t.Errorf("%s.ByteAt(tail の後ろ) = %d, want 3", cc.name, got)
		}
	}
	w := r.WrapLines(l)
	for _, tt := range []struct{ line, rows int }{{0, 1}, {1, 2}, {4, 1}} {
		if got := w.Rows(tt.line, b.Line(tt.line)); got != tt.rows {
			t.Errorf("Rows(%d) = %d, want %d", tt.line, got, tt.rows)
		}
	}
	// マウスで押した列は、隠した後の見た目の文字に当たる（"x hoge y" の 7 列目は y）。
	for _, wrap := range []bool{false, true} {
		r := newRenderer(20, 8)
		r.Render(&Frame{Text: b, LineLayout: l, Wrap: wrap})
		h := r.HitTest(0, 7, HitNone)
		var got int
		if wrap {
			got = r.WrapLines(l).ByteAt(h.Line, line, h.Col)
		} else {
			got = Columns{LineLayout: l}.ByteAt(h.Line, line, h.Col)
		}
		if got != 25 {
			t.Errorf("wrap %v: click at col 7 = byte %d, want 25", wrap, got)
		}
	}
}

// 選択と検索の一致と範囲の色は、隠した文字のセルに付かない（セルが無い）。前後の見える文字には付く。
//
// req: FR-368
func TestConcealHighlight(t *testing.T) {
	b, c := concealText()
	r := &Renderer{Width: 20, Height: 8, Theme: highlightTheme}
	// 選択は隠した [ から y の前の空白まで。隠した文字を飛ばして、hoge と空白に付く。
	// カーソルのセルは選択の色で塗らないので、カーソルは選択の外に置く。
	s := r.Render(&Frame{
		Text: b, LineLayout: LineLayout{Conceal: c}, Mode: ModeVisual, Cursor: pos(1, 0),
		Selection: Selection{Active: true, Start: pos(0, 2), End: pos(0, 24)},
	})
	checkRows(t, "選択", s, []string{"x hoge y"})
	if got, want := marks(s, 0, highlightTheme[StyleVisual]), "  ^^^^^"; got != want {
		t.Errorf("選択の色 = %q, want %q", got, want)
	}
	// 隠した URL の中の一致には色が付かず、見える hoge の一致には付く。
	s = r.Render(&Frame{Text: b, LineLayout: LineLayout{Conceal: c}, Search: regexp.MustCompile("hoge|fuga")})
	if got, want := marks(s, 0, highlightTheme[StyleSearch]), "  ^^^^"; got != want {
		t.Errorf("一致の色 = %q, want %q", got, want)
	}
}

// ConcealLayer.ApplyEdit は、Neovim 0.12.5 の extmark の既定と同じく、範囲の始まりへの挿入を範囲の前に、終わりへの挿入を範囲の後ろに入れ、
// 内側への挿入は範囲を広げる。空になった範囲と、改行で 2 行に分かれた範囲は捨てる。後ろの行は行の番号を足す。
//
// req: FR-367
func TestConcealLayerApplyEdit(t *testing.T) {
	ins := func(line, b int, text string) buffer.Edit {
		return buffer.Edit{Range: buffer.Range{Start: pos(line, b), End: pos(line, b)}, Text: text}
	}
	tests := []struct {
		name string
		ed   buffer.Edit
		want map[int][]byteSpan
	}{
		{"始まりへの挿入", ins(0, 2, "XX"), map[int][]byteSpan{0: {{4, 7}}, 2: {{0, 1}}}},
		{"終わりへの挿入", ins(0, 5, "XX"), map[int][]byteSpan{0: {{2, 5}}, 2: {{0, 1}}}},
		{"内側への挿入", ins(0, 3, "XX"), map[int][]byteSpan{0: {{2, 7}}, 2: {{0, 1}}}},
		{"範囲を消す", buffer.Edit{Range: crng(0, 1, 6)}, map[int][]byteSpan{2: {{0, 1}}}},
		{"範囲の一部を消す", buffer.Edit{Range: crng(0, 4, 6)}, map[int][]byteSpan{0: {{2, 4}}, 2: {{0, 1}}}},
		{"範囲の中の改行", ins(0, 3, "\n"), map[int][]byteSpan{3: {{0, 1}}}},
		{"前に行を足す", ins(0, 0, "new\n"), map[int][]byteSpan{1: {{2, 5}}, 3: {{0, 1}}}},
		{"行をつなぐ", buffer.Edit{Range: buffer.Range{Start: pos(1, 3), End: pos(2, 0)}, Text: " "}, map[int][]byteSpan{0: {{2, 5}}, 1: {{4, 5}}}},
	}
	for _, tt := range tests {
		l := NewConcealLayer([]buffer.Range{crng(0, 2, 5), crng(2, 0, 1)}, 3)
		l.ApplyEdit(tt.ed)
		got := map[int][]byteSpan{}
		for _, cl := range l.lines {
			got[cl.line] = cl.spans
		}
		if len(got) != len(tt.want) {
			t.Errorf("%s: %v, want %v", tt.name, got, tt.want)
			continue
		}
		for n, w := range tt.want {
			if !slices.Equal(got[n], w) {
				t.Errorf("%s: %d 行目 = %v, want %v", tt.name, n, got[n], w)
			}
		}
	}
	// 範囲の無い行の中身だけを変える編集では、何も変えない。
	l := NewConcealLayer([]buffer.Range{crng(0, 2, 5)}, 3)
	if l.ApplyEdit(ins(1, 0, "z")) {
		t.Error("範囲の無い行の編集で変えた")
	}
	// 2 行にまたがる範囲と空の範囲と負の位置は、受け取らない。
	if l := NewConcealLayer([]buffer.Range{{Start: pos(0, 1), End: pos(1, 0)}, crng(0, 2, 2), crng(0, -1, 2)}, 3); !l.Empty() {
		t.Errorf("受け取らない範囲を持った: %v", l.lines)
	}
}
