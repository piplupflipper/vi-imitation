package editor

import (
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
)

// nowrapRows は、折り返さない塊の確かめに使う 46 列のテーブルの行である（2 行の中身と罫線の行）。
var nowrapRows = []string{
	"| a1 | b1 | c1 | d1 | e1 | f1 | g1 | h1 | i1 |",
	"| a2 | b2 | c2 | d2 | e2 | f2 | g2 | h2 | i2 |",
	"+----+----+----+----+----+----+----+----+----+",
}

// head40 は、40 列の画面に s の先頭を描いた行（右の空白を除く）である。
func head40(s string) string { return strings.TrimRight(s[:40], " ") }

// setNoWrap は、カーソルのあるバッファの版 v で、拡張機能 x の折り返さない塊を rs にする。
func (h *harness) setNoWrap(v ext.Version, hide []ext.Mode, rs ...ext.NoWrapRegion) {
	h.e.do(func() {
		bs := h.cur()
		h.e.setNoWraps("x", ext.NoWrapSetParams{Buffer: bs.id, Version: v, Regions: rs, HideModes: hide})
	})
}

// version は、カーソルのあるバッファの今の版である。
func (h *harness) version() ext.Version {
	var v ext.Version
	h.e.do(func() { v = ext.Version(h.cur().buf.Version()) })
	return v
}

// blockLeft は、直前の描画で行 line を含む折り返さない塊の横の位置を返す。塊の行でなければ -1 である。
func (h *harness) blockLeft(line int) int {
	left := -1
	h.e.do(func() {
		if _, _, l, ok := h.e.renderer.NoWrapBlock(line); ok {
			left = l
		}
	})
	return left
}

// 行を折り返す窓で、試験用の拡張機能が指定した塊（テーブルの行）は折り返さず、右の端で切る。塊の外の長い行は折り返す。
// カーソルを塊の長い行の右へ動かすと、塊の行がそろって左へずれ、塊の外の行は動かない。塊の行の上の j は、塊の左の端から数えた
// 同じ列へ動き、塊を出ても塊の位置は保つ。gk で塊へ戻ると、画面の同じ列に着く。塊の行の上の横のホイールは、その塊の位置だけを送る。
//
// req: FR-388, FR-389
func TestNoWrapEditor(t *testing.T) {
	long := strings.Repeat("x", 50)
	text := "intro\n" + strings.Join(nowrapRows, "\n") + "\n" + long + "\n"
	h := mouseStart(t, Config{}, map[string]string{"a.md": text}, "a.md")
	h.keys(":set wrap<CR>")
	h.settle()
	h.setNoWrap(h.version(), nil, ext.NoWrapRegion{StartLine: 1, EndLine: 4})
	h.keys("<Esc>")
	// 画面の 1 行目はタブの行なので、バッファの n 行目は画面の n+1 行目である。
	h.screenHas("塊を折り返さない", "intro\n"+head40(nowrapRows[0])+"\n"+head40(nowrapRows[1])+"\n"+head40(nowrapRows[2])+"\n"+long[:40]+"\n"+long[40:])

	// 46 列目（行末の |）へ動くと、カーソルを幅の半分の位置に置くように、塊の行がそろって 25 列ずれる。
	h.keys("j$")
	h.screenHas("塊を横にずらす", "intro\n"+nowrapRows[0][25:]+"\n"+nowrapRows[1][25:]+"\n"+nowrapRows[2][25:]+"\n"+long[:40])
	if l := h.blockLeft(1); l != 25 {
		t.Errorf("塊の位置 = %d, want 25", l)
	}
	// h の後の j は、塊の左の端から数えた同じ列（行の 44 バイト目）へ動く。
	h.keys("hj")
	h.settle()
	if got := h.cursor(); got != (buffer.Position{Line: 2, Byte: 44}) {
		t.Errorf("hj = %+v, want 2:44", got)
	}
	// 塊を出ても、塊の位置は保つ。望みの列は塊の左の端から数えた 19 列である。
	h.keys("jj")
	h.settle()
	if got := h.cursor(); got != (buffer.Position{Line: 4, Byte: 19}) {
		t.Errorf("jj = %+v, want 4:19", got)
	}
	h.screenHas("塊を出た後も位置を保つ", nowrapRows[2][25:]+"\n"+long[:40])
	// gk で塊へ戻ると、画面の同じ列（塊の左の端から 19 列。行の 44 バイト目）に着く。
	h.keys("gk")
	h.settle()
	if got := h.cursor(); got != (buffer.Position{Line: 3, Byte: 44}) {
		t.Errorf("gk = %+v, want 3:44", got)
	}
	// 塊の行（画面の 3 行目。バッファの 1 行目）の上の左へのホイールは、塊を 6 列送る。カーソルは余白を残して見えているので動かさない。
	h.mouse("<ScrollWheelLeft>", 2, 3)
	if l, cur := h.blockLeft(1), h.cursor(); l != 19 || cur != (buffer.Position{Line: 3, Byte: 44}) {
		t.Errorf("ホイールの後 = 位置 %d、カーソル %+v, want 19、3:44", l, cur)
	}
	h.screenHas("ホイールで送る", nowrapRows[0][19:]+"\n")
	// カーソルが塊の外にあれば、カーソルを動かさずに塊だけを送る。塊の外の行の上のホイールは何もしない。
	h.keys("j")
	h.settle()
	h.mouse("<ScrollWheelLeft>", 3, 3)
	if l, cur := h.blockLeft(1), h.cursor(); l != 13 || cur.Line != 4 {
		t.Errorf("塊の外のカーソルでのホイールの後 = 位置 %d、カーソル %+v, want 13、4 行目", l, cur)
	}
	h.mouse("<ScrollWheelLeft>", 5, 3)
	if l := h.blockLeft(1); l != 13 {
		t.Errorf("塊の外の行の上のホイールの後の位置 = %d, want 13", l)
	}
}

// $ の直後の j と k は、塊の行どうしでも、塊の外から塊へでも、行末へ移り、塊の位置を左の端へ戻さない（PR #566 のレビューの必須 1。
// 望みの列 WantEOL に塊の位置を足してあふれ、行の先頭へ移っていた）。
// 塊の中の空の行（#565 の罫線を重ねる行）にカーソルが入っても、塊の位置は動かさず、カーソルを本文の 0 列目に描く。
//
// req: FR-389
func TestNoWrapEOLAndBlankLine(t *testing.T) {
	long := strings.Repeat("x", 50)
	text := "intro\n\n" + strings.Join(nowrapRows, "\n") + "\n\n" + long + "\n"
	h := mouseStart(t, Config{}, map[string]string{"a.md": text}, "a.md")
	h.keys(":set wrap<CR>")
	h.settle()
	h.setNoWrap(h.version(), nil, ext.NoWrapRegion{StartLine: 1, EndLine: 6})
	screenCol := func() int {
		h.term.mu.Lock()
		defer h.term.mu.Unlock()
		return h.term.last.Cursor.Col
	}
	check := func(what string, keys string, want buffer.Position, left int) {
		t.Helper()
		h.keys(keys)
		h.settle()
		if cur, l := h.cursor(), h.blockLeft(2); cur != want || l != left {
			t.Errorf("%s（%s）= カーソル %+v、塊の位置 %d, want %+v、%d", what, keys, cur, l, want, left)
		}
	}
	check("塊の行の行末", "jj$", buffer.Position{Line: 2, Byte: 45}, 25)
	check("$ の後の j", "j", buffer.Position{Line: 3, Byte: 45}, 25)
	check("$ の後の k", "k", buffer.Position{Line: 2, Byte: 45}, 25)
	// 塊の外の行の行末から、空の行を通って塊の行へ k で入る。
	check("塊の外の行末", "G$", buffer.Position{Line: 6, Byte: 49}, 25)
	check("空の行へ k", "k", buffer.Position{Line: 5, Byte: 0}, 25)
	h.screenHas("空の行で塊の位置を保つ", nowrapRows[2][25:]+"\n\n"+long[:40])
	if c := screenCol(); c != 0 {
		t.Errorf("空の行のカーソルの画面の列 = %d, want 0", c)
	}
	check("空の行から $ の後の k", "k", buffer.Position{Line: 4, Byte: 45}, 25)
	// 上の空の行へ j で入っても位置を保ち、続く j は塊の左の端から数えた列（0 列。行の 25 バイト目）へ移る。
	check("塊の外の行", "gg", buffer.Position{Line: 0, Byte: 0}, 25)
	check("上の空の行へ j", "j", buffer.Position{Line: 1, Byte: 0}, 25)
	if c := screenCol(); c != 0 {
		t.Errorf("上の空の行のカーソルの画面の列 = %d, want 0", c)
	}
	check("空の行から j", "j", buffer.Position{Line: 2, Byte: 25}, 25)
	// 空でない行の、塊の左の端より左の文字へ移れば、位置は動く。
	check("0 で行頭", "0", buffer.Position{Line: 2, Byte: 0}, 0)
}

// 塊の行の番号は、編集に合わせてずれ、ずれた塊は位置を保つ。古い版の一覧は今の版へずらす。拡張機能が送り直した一覧は、重なる前の塊の位置を
// 引き継ぐ。hideModes に insert を書いた一覧は、インサートモードの窓では使わない。拡張機能が止まったら消す。
// 行を折り返さない窓では、一覧があっても今までどおり窓の全体が横にスクロールする。
//
// req: FR-388, FR-389
func TestNoWrapShiftAndModes(t *testing.T) {
	text := "intro\n" + strings.Join(nowrapRows, "\n") + "\nlast\n"
	h := mouseStart(t, Config{}, map[string]string{"a.md": text}, "a.md")
	h.keys(":set wrap<CR>")
	h.settle()
	v0 := h.version()
	h.setNoWrap(v0, []ext.Mode{ext.ModeInsert}, ext.NoWrapRegion{StartLine: 1, EndLine: 4})
	h.keys("j$")
	h.settle()
	if l := h.blockLeft(1); l != 25 {
		t.Fatalf("塊の位置 = %d, want 25", l)
	}
	// 上に行を足すと、塊は 1 行下へずれ、位置を保つ。
	h.keys("ggOnew<Esc>")
	h.settle()
	if l0, l1, l4 := h.blockLeft(1), h.blockLeft(2), h.blockLeft(4); l0 != -1 || l1 != 25 || l4 != 25 {
		t.Errorf("ずらした後の位置 = %d, %d, %d, want -1, 25, 25", l0, l1, l4)
	}
	// 足す前の版の一覧は、今の版へずらして持つ。重なる前の塊の位置を引き継ぐ。
	h.setNoWrap(v0, []ext.Mode{ext.ModeInsert}, ext.NoWrapRegion{StartLine: 1, EndLine: 4})
	h.keys("<Esc>")
	h.settle()
	if l1, l4, l5 := h.blockLeft(1), h.blockLeft(2), h.blockLeft(5); l1 != -1 || l4 != 25 || l5 != -1 {
		t.Errorf("古い版の一覧 = %d, %d, %d, want -1, 25, -1", l1, l4, l5)
	}
	// インサートモードの窓では使わない。抜けると、持っている一覧で描く。
	h.keys("3Gi")
	h.settle()
	h.e.do(func() {
		if l := h.e.lineLayout(h.cur(), true); l.NoWrap != nil {
			t.Error("インサートモードの窓で塊を使った")
		}
	})
	h.screenHas("インサートモードでは折り返す", head40(nowrapRows[0])+"\n"+nowrapRows[0][40:])
	h.keys("<Esc>")
	h.settle()
	h.e.do(func() {
		if l := h.e.lineLayout(h.cur(), true); l.NoWrap == nil {
			t.Error("インサートモードを抜けた窓で塊を使わない")
		}
	})
	// 行を折り返さない窓では、塊の位置を使わず、窓の全体が横にスクロールする。
	h.keys(":set nowrap<CR>$")
	h.settle()
	h.e.do(func() {
		if l := h.e.renderer.Left(); l != 25 {
			t.Errorf("折り返さない窓の左の端 = %d, want 25", l)
		}
	})
	h.screenHas("折り返さない窓", "\n"+nowrapRows[1][25:]+"\n")
	h.keys(":set wrap<CR>")
	h.settle()
	h.e.do(func() {
		h.e.clearExtension("x")
		if h.cur().noWraps.view != nil || len(h.cur().noWraps.layers) > 0 {
			t.Error("拡張機能が止まった後に塊が残る")
		}
	})
}
