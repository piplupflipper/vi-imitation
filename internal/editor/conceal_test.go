package editor

import (
	"testing"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
)

// concealRange は、行 line のバイトの範囲 [a, b) を隠す範囲である。
func concealRange(line, a, b int) ext.Conceal {
	return ext.Conceal{Range: ext.Range{Start: ext.Position{Line: line, Byte: a}, End: ext.Position{Line: line, Byte: b}}}
}

// setConceal は、カーソルのあるバッファの今の版で、拡張機能 x の隠す範囲を cs にする。
func (h *harness) setConceal(cs ...ext.Conceal) {
	h.e.do(func() {
		bs := h.cur()
		h.e.setConceals("x", ext.ConcealSetParams{Buffer: bs.id, Version: ext.Version(bs.buf.Version()), Conceals: cs})
	})
}

// 試験用の拡張機能が範囲を隠すと、その範囲が画面に出ず、後ろの本文が詰まる。[hoge](fuga/piyo.html) の [ と ](fuga/piyo.html) を
// 隠した行で、w は hoge に 1 回だけ止まる（受入条件。オーナーの nvim の markdown/motions.lua のコメントの例）。
// オペレーターの後の w は隠した文字も数えるので、dw は hoge だけを消す。空の一覧で素の表示に戻る。
//
// req: FR-367, FR-368, FR-371, FR-372
func TestConcealScreenAndMotion(t *testing.T) {
	h := start(t, Config{})
	h.keys("ix [hoge](fuga/piyo.html) y<CR>next<Esc>gg0")
	h.settle()
	h.setConceal(concealRange(0, 2, 3), concealRange(0, 7, 24))
	h.screenHas("隠す", "x hoge y\nnext")
	h.keys("w")
	h.settle()
	if got := h.cursor(); got != (buffer.Position{Line: 0, Byte: 3}) {
		t.Errorf("w = %+v, want 0,3（hoge）", got)
	}
	h.term.mu.Lock()
	c := h.term.last.Cursor
	h.term.mu.Unlock()
	if c.Col != 2 {
		t.Errorf("画面のカーソルの列 = %d, want 2", c.Col)
	}
	h.keys("w")
	h.settle()
	if got := h.cursor(); got != (buffer.Position{Line: 0, Byte: 25}) {
		t.Errorf("w w = %+v, want 0,25（y）", got)
	}
	h.keys("bdw")
	h.settle()
	h.screenHas("dw は hoge だけを消す", "x  y\nnext")
	h.e.do(func() {
		if got := h.cur().buf.Line(0); got != "x [](fuga/piyo.html) y" {
			t.Errorf("dw = %q", got)
		}
	})
	// 編集で範囲がずれる（[ は 2 のまま、](fuga/piyo.html) は 3 から）。
	h.setConceal()
	h.keys("<Esc>")
	h.screenHas("空の一覧で素に戻る", "x [](fuga/piyo.html) y")
}

// 編集のコマンドの後にカーソルが隠した文字の上にあれば、拡張機能が一覧を送り直す前でも、編集でずらした範囲で確かめて見える文字へ移す。
// 次のキーは画面に描いたカーソルの文字に働く（PR #526 の再レビューの必須 1）。
//
// req: FR-370
func TestConcealAfterEditEditor(t *testing.T) {
	h := start(t, Config{})
	h.keys("ix [hoge](fuga) y<Esc>0")
	h.settle()
	h.setConceal(concealRange(0, 2, 3), concealRange(0, 7, 14))
	// e で x を打つと、隠した ] に着くので、後ろの見える空白へ移す。続く rQ は空白を書き換える。
	h.keys("fex")
	h.settle()
	if got := h.cursor(); got != (buffer.Position{Line: 0, Byte: 13}) {
		t.Errorf("x の後のカーソル = %+v, want 0,13（隠した ](fuga) の後ろの空白）", got)
	}
	h.keys("rQ")
	h.settle()
	h.e.do(func() {
		if got := h.cur().buf.Line(0); got != "x [hog](fuga)Qy" {
			t.Errorf("rQ = %q", got)
		}
	})
	// u で戻した位置は隠した ] の上なので、後ろの見える文字へ移す。
	h.keys("u")
	h.settle()
	if got := h.cursor(); got != (buffer.Position{Line: 0, Byte: 13}) {
		t.Errorf("u の後のカーソル = %+v, want 0,13", got)
	}
}

// 一覧がカーソルを置いた後に届いたとき、カーソルが隠した文字の上にあれば、見える文字へ移す。次の x は画面に描いたカーソルの文字に働く
// （#532。PR #531 のレビューの、行頭がリンクの行での x と、dd と u の後の x）。
// インサートモードを抜けた直後に届いた一覧では動かさず、a は強調の後ろに入る（PR #526 のレビューの必須 1 の再現）。
//
// req: FR-374
func TestConcealArrivesLaterEditor(t *testing.T) {
	h := start(t, Config{})
	h.keys("i[doc](url) z<CR>**bold** y<Esc>gg0")
	h.settle()
	h.setConceal(concealRange(0, 0, 1), concealRange(0, 4, 10), concealRange(1, 0, 2), concealRange(1, 6, 8))
	if got := h.cursor(); got != (buffer.Position{Line: 0, Byte: 1}) {
		t.Errorf("一覧が届いた後のカーソル = %+v, want 0,1（d）", got)
	}
	h.term.mu.Lock()
	c := h.term.last.Cursor
	h.term.mu.Unlock()
	if c.Col != 0 {
		t.Errorf("画面のカーソルの列 = %d, want 0", c.Col)
	}
	h.keys("x")
	h.settle()
	h.e.do(func() {
		if got := h.cur().buf.Line(0); got != "[oc](url) z" {
			t.Errorf("x = %q, want %q（隠した [ を消さない）", got, "[oc](url) z")
		}
	})
	// dd で 2 行目の範囲は消えず（1 行目へずれる）、u で戻した行には範囲が無い。拡張機能が送り直した一覧で移す。
	h.keys("jddu")
	h.settle()
	if got := h.cursor(); got != (buffer.Position{Line: 1, Byte: 0}) {
		t.Fatalf("dd u の後のカーソル = %+v, want 1,0", got)
	}
	h.setConceal(concealRange(0, 0, 1), concealRange(0, 3, 9), concealRange(1, 0, 2), concealRange(1, 6, 8))
	if got := h.cursor(); got != (buffer.Position{Line: 1, Byte: 2}) {
		t.Errorf("送り直した一覧が届いた後のカーソル = %+v, want 1,2（b）", got)
	}
	// インサートモードを抜けた位置（隠れる閉じの *）は、その後に届いた一覧では動かさない。
	h.setConceal()
	h.keys("A **c**<Esc>")
	h.settle()
	h.setConceal(concealRange(1, 0, 2), concealRange(1, 6, 8), concealRange(1, 11, 13), concealRange(1, 14, 16))
	if got := h.cursor(); got != (buffer.Position{Line: 1, Byte: 15}) {
		t.Errorf("<Esc> の後に届いた一覧でのカーソル = %+v, want 1,15（動かさない）", got)
	}
	h.keys("aX<Esc>")
	h.settle()
	h.e.do(func() {
		if got := h.cur().buf.Line(1); got != "**bold** y **c**X" {
			t.Errorf("aX = %q, want %q", got, "**bold** y **c**X")
		}
	})
}

// <Esc> の後に zz を挟んでから届いた一覧でも、インサートモードを抜けた位置のカーソルを動かさない（PR #534 のレビューの必須 1）。
// <C-o> でまだ隠していない [ に戻った後に届いた一覧では移す。
//
// req: FR-374
func TestConcealArrivesHoldEditor(t *testing.T) {
	h := start(t, Config{})
	h.keys("ix<CR>[doc](url) z<CR>text **b**<Esc>zz")
	h.settle()
	h.setConceal(concealRange(1, 0, 1), concealRange(1, 4, 10), concealRange(2, 5, 7), concealRange(2, 8, 10))
	if got := h.cursor(); got != (buffer.Position{Line: 2, Byte: 9}) {
		t.Errorf("zz の後に届いた一覧でのカーソル = %+v, want 2,9（動かさない）", got)
	}
	h.keys("aX<Esc>")
	h.settle()
	h.e.do(func() {
		if got := h.cur().buf.Line(2); got != "text **b**X" {
			t.Errorf("aX = %q, want %q", got, "text **b**X")
		}
	})
	h.setConceal()
	h.keys("k0gg<C-o>")
	h.settle()
	if got := h.cursor(); got != (buffer.Position{Line: 1, Byte: 0}) {
		t.Fatalf("<C-o> の後のカーソル = %+v, want 1,0", got)
	}
	h.setConceal(concealRange(1, 0, 1), concealRange(1, 4, 10))
	if got := h.cursor(); got != (buffer.Position{Line: 1, Byte: 1}) {
		t.Errorf("<C-o> の後に届いた一覧でのカーソル = %+v, want 1,1（d）", got)
	}
}

// conceal/set は diagnostic/set と同じく、古い版の一覧を今の版へずらし、新しい版の一覧を捨てる。拡張機能が異常で終わったら消える。
// 隠すのは client の画面のバッファの表示領域だけで、ポップアップとプレビューの並べ方と、その中の State の問い合わせには渡さない。
//
// req: FR-367
func TestConcealVersions(t *testing.T) {
	h := start(t, Config{})
	h.keys("iabcdef<Esc>")
	h.settle()
	var old ext.Version
	h.e.do(func() { old = ext.Version(h.cur().buf.Version()) })
	h.keys("0iZZ<Esc>")
	h.settle()
	h.e.do(func() {
		e, bs := h.e, h.cur()
		if !e.setConceals("x", ext.ConcealSetParams{Buffer: bs.id, Version: old, Conceals: []ext.Conceal{concealRange(0, 1, 3)}}) {
			t.Fatal("覚えている古い版の一覧を持たない")
		}
		if e.setConceals("y", ext.ConcealSetParams{Buffer: bs.id, Version: old + 100, Conceals: []ext.Conceal{concealRange(0, 0, 1)}}) {
			t.Error("新しい版の一覧を持った")
		}
		if l := e.lineLayout(bs, false); l.Conceal != nil {
			t.Error("ポップアップとプレビューの並べ方に隠した範囲がある")
		}
		if l := e.lineLayout(bs, true); l.Conceal == nil {
			t.Error("client の画面の並べ方に隠した範囲が無い")
		}
		if !bs.state.Conceal.Active() || !bs.state.Conceal.Hidden(0, bs.buf.Line(0), 3) {
			t.Error("client の画面の State が隠した文字を知らない")
		}
	})
	h.screenHas("ずらした位置", "ZZadef")
	h.e.do(func() { h.e.clearExtension("x") })
	h.keys("<Esc>")
	h.screenHas("拡張機能が終わって消える", "ZZabcdef")
	h.e.do(func() {
		if h.cur().conceals.view != nil || h.cur().state.Conceal.Active() {
			t.Error("消した後も隠した範囲が残る")
		}
	})
}

// 隠した範囲のある行で、折り返しの位置、gj と gk、$ が見た目と合う（受入条件）。
// 20 列の画面の "x [hoge](fuga/piyo.html) y z" は、隠した後の "x hoge y z" で 1 行に収まる（Neovim 0.12.5 は隠した文字も数えて 2 行にする）。
//
// req: FR-369, FR-370
func TestConcealWrap(t *testing.T) {
	term := newFakeTerm()
	term.w, term.h = 20, 8
	h := startTerm(t, term, Config{})
	h.keys(":set wrap<CR>")
	h.keys("iaaaaaaaaaa[bbbbbbbbbbbbbbbbbbbb]cccccccccccccccccc<CR>x [hoge](fuga/piyo.html) y<Esc>gg0")
	h.settle()
	h.setConceal(concealRange(0, 10, 32), concealRange(1, 2, 3), concealRange(1, 7, 24))
	h.screenHas("隠した後の幅で折り返す", "aaaaaaaaaacccccccccc\ncccccccc\nx hoge y")
	h.keys("gj")
	h.settle()
	if got := h.cursor(); got != (buffer.Position{Line: 0, Byte: 42}) {
		t.Errorf("gj = %+v, want 0,42（2 つ目の見た目の行の先頭の c）", got)
	}
	h.keys("gk$")
	h.settle()
	if got := h.cursor(); got != (buffer.Position{Line: 0, Byte: 49}) {
		t.Errorf("$ = %+v, want 0,49", got)
	}
}
