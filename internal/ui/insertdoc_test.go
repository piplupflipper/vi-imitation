package ui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
)

// renderInsertDoc は、r の画面に、行 lines のバッファをカーソル cur のインサートモードで描き、一覧 m と説明 d を重ねる。
func renderInsertDoc(r *Renderer, lines string, cur buffer.Position, m *CompletionMenu, d *CompletionDoc) Screen {
	return r.Render(&Frame{Text: buffer.New(lines), Mode: ModeInsert, Cursor: cur, InsertCompletion: m, InsertCompletionDoc: d})
}

// docRenderer は、width 列 height 行の、枠線の記号 border の Renderer を作る。
func docRenderer(width, height int, border string) *Renderer {
	return &Renderer{Width: width, Height: height, Theme: completionTheme, Symbols: Symbols{SymbolPopupBorder: border}}
}

// docMenu は、カーソルの行のバイトの位置 start から並べる、名前 items の一覧（最初の項目を選んでいる）である。
func docMenu(start int, items ...string) *CompletionMenu {
	return &CompletionMenu{ID: 1, Items: items, Selected: 0, Start: start}
}

// 説明の窓は、一覧と同じカーソルの行の側（下）に、一覧の右に置く。縦は一覧の上端から下へ伸ばす。Markdown のコードの囲みの行は除き、
// 窓の幅で空白の位置で折り返す。窓の中は popup、枠線は popup.border で描く（FR-427）。
//
// req: FR-427
func TestRenderInsertDocRight(t *testing.T) {
	r := docRenderer(60, 12, "┌─┐│┘─└│")
	d := &CompletionDoc{ID: 1, Markdown: true, Text: "```go\nfunc foo(x int)\n```\n\nfoo は x を返す。"}
	s := renderInsertDoc(r, "a\nfo\n", buffer.Position{Line: 1, Byte: 2}, docMenu(0, "foobar", "fooqux"), d)
	got := rowTexts(s, 12)
	// カーソルは 2 行目。一覧は 3 行目から、説明の窓の枠線の上の辺も 3 行目から始まる。一覧の幅は 15 列（Vim の pumwidth の既定）。
	if !strings.HasPrefix(got[2], "foobar         ┌") || !strings.HasPrefix(got[3], "fooqux         │ func foo(x int)") {
		t.Fatalf("右に置いた窓 = %q", got)
	}
	if strings.Contains(strings.Join(got, "\n"), "```") {
		t.Errorf("コードの囲みの行を除いていない: %q", got)
	}
	if !strings.Contains(got[5], "│ foo は x を返す。") {
		t.Errorf("本文の 3 行目（空行の後） = %q", got[5])
	}
	if got[1] != "fo" {
		t.Errorf("カーソルの行に重ねた: %q", got[1])
	}
	col := strings.Index(got[3], "func") // バイトの位置。行の前の部分は 1 列 1 バイトの文字だけ
	if a := s.Grid.At(3, col).Attr; a != completionTheme[StylePopup] {
		t.Errorf("本文の色 = %+v", a)
	}
	if _, h, total, ok := r.CompletionDocView(); !ok || h != 3 || total != 3 {
		t.Errorf("CompletionDocView = %d, %d, %v", h, total, ok)
	}
}

// 右に 20 列が取れなければ左に置き、どちらにも取れなければ出さない（狭いペイン）。一覧が上にあるときは、一覧の下端から上へ伸ばし、
// カーソルの行を越えない（FR-427。基本設計 6.3 の 2/2 の「窓の置き場所」の表）。
//
// req: FR-427
func TestRenderInsertDocPlacement(t *testing.T) {
	d := &CompletionDoc{ID: 1, Text: "doc text"}
	// カーソルが右の端の近く（"x" を 40 列並べた後）。一覧は 40 列目から始まり（左の空白は 39 列目）、右には 20 列が残らないので
	// 左に置く。枠線の無い窓は、左右に 1 列ずつ余白を置く。
	line := strings.Repeat("x", 40) + "fo"
	r := docRenderer(60, 12, "")
	s := renderInsertDoc(r, line+"\n", buffer.Position{Line: 0, Byte: len(line)}, docMenu(40, "foobar"), d)
	got := rowTexts(s, 12)
	// 窓は 29 列目から 10 列（余白、doc text、余白）で、その右の 39 列目が一覧の選んだ印 > である。
	if strings.Index(got[1], "doc text") != 30 || !strings.HasSuffix(got[1], " doc text >foobar") {
		t.Errorf("左に置いた窓 = %q", got[1])
	}

	// 30 列の狭いペインで、一覧が 10 列目から始まると、右にも左にも 20 列が取れないので出さない。
	r = docRenderer(30, 12, "")
	s = renderInsertDoc(r, "abcdefghifo\n", buffer.Position{Line: 0, Byte: 11}, docMenu(9, "foobar"), d)
	if rows := rowTexts(s, 12); strings.Contains(strings.Join(rows, "\n"), "doc text") {
		t.Errorf("狭いペインで出した: %q", rows)
	}
	if _, _, _, ok := r.CompletionDocView(); ok {
		t.Error("出していないのに CompletionDocView が ok")
	}

	// カーソルが本文の最後の行なら、一覧は上で、説明の窓は一覧の下端から上へ伸ばす。
	r = docRenderer(60, 8, "┌─┐│┘─└│")
	long := &CompletionDoc{ID: 2, Text: strings.Repeat("word ", 40)}
	text := strings.Repeat("l\n", 5) + "fo\n"
	s = renderInsertDoc(r, text, buffer.Position{Line: 5, Byte: 2}, docMenu(0, "foobar", "fooqux"), long)
	got = rowTexts(s, 8)
	// 本文は 6 行（8 行からステータス行とコマンドライン）。一覧は 4、5 行目（添字 3、4）、窓の下の枠線は 5 行目、上の枠線は 1 行目、
	// 本文は 2〜4 行目。
	if !strings.HasPrefix(got[4], "fooqux         └") || !strings.HasPrefix(got[0], "l              ┌") ||
		!strings.HasPrefix(got[3], "foobar         │ word") {
		t.Errorf("上に置いた窓 = %q", got)
	}
	if got[5] != "fo" {
		t.Errorf("カーソルの行に重ねた: %q", got[5])
	}
	if _, h, total, ok := r.CompletionDocView(); !ok || h != 3 || total <= h {
		t.Errorf("上の窓の CompletionDocView = %d, %d, %v", h, total, ok)
	}
}

// 全角の文字を含む説明は、表示の幅で折り返し、窓の左右で全角の文字を半分に切らない。収まらない本文は Scroll の位置から出し、
// 右の余白の列にスクロールバーを描く。Scroll は収まる範囲に詰める（FR-427）。
//
// req: FR-427
func TestRenderInsertDocWideAndScroll(t *testing.T) {
	var b strings.Builder
	for i := range 30 {
		fmt.Fprintf(&b, "行%02d の説明。日本語の説明が続く\n", i)
	}
	d := &CompletionDoc{ID: 1, Text: b.String(), Scroll: 4}
	r := docRenderer(50, 12, "┌─┐│┘─└│")
	// 下の本文の行に全角の文字を置き、窓の左の枠線がその右半分に当たるようにする。
	body := "a\nfo\n" + strings.Repeat("ああああああああああああ\n", 8)
	s := renderInsertDoc(r, body, buffer.Position{Line: 1, Byte: 2}, docMenu(0, "foobar"), d)
	got := rowTexts(s, 12)
	if !strings.Contains(got[3], "行04 の説明") {
		t.Errorf("Scroll 4 の最初の行 = %q", got[3])
	}
	for row := 2; row < 10; row++ {
		for c := range r.Width {
			cell := s.Grid.At(row, c)
			if cell.Width == 0 && (c == 0 || s.Grid.At(row, c-1).Width != 2) {
				t.Fatalf("(%d, %d) に全角の文字の右半分だけが残った: %q", row, c, got[row])
			}
		}
	}
	// 本文は 10 行で、カーソルは 2 行目なので、窓は 3〜10 行目の 8 行（枠線の 2 行を除いて本文は 6 行）である。
	_, h, total, _ := r.CompletionDocView()
	if total != 30 || h != 6 {
		t.Fatalf("CompletionDocView = %d, %d", h, total)
	}
	thumb := 0
	for row := 3; row < 3+h; row++ {
		for c := range r.Width {
			if s.Grid.At(row, c).Attr == completionTheme[StylePopupThumb] {
				thumb++
			}
		}
	}
	if thumb == 0 {
		t.Error("スクロールバーのつまみを描いていない")
	}
	// 収まる範囲より先の Scroll は、最後の行が窓の最後に来るように詰める。
	d = &CompletionDoc{ID: 1, Text: b.String(), Scroll: 100}
	s = renderInsertDoc(r, body, buffer.Position{Line: 1, Byte: 2}, docMenu(0, "foobar"), d)
	if got := s.Grid.RowText(3 + h - 1); !strings.Contains(got, "行29") {
		t.Errorf("詰めた最後の行 = %q", got)
	}
}
