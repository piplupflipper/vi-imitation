package editor

import (
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/option"
)

// setFold は、カーソルのあるバッファの版 v で、拡張機能 x の折りたためる範囲を rs にする。
func (h *harness) setFold(v ext.Version, rs ...ext.FoldRange) {
	h.e.do(func() { h.e.setFolds("x", ext.FoldSetParams{Buffer: h.e.cur.id, Version: v, Folds: rs}) })
}

// foldMask は、カーソルのあるバッファの行ごとの見え方を返す（"." は見える行、"#" は閉じた範囲の残る行、"-" は隠した行）。
func (h *harness) foldMask() string {
	var b strings.Builder
	h.e.do(func() {
		for l := range h.e.cur.buf.LineCount() {
			s, ok := h.e.cur.folds.ClosedAt(l)
			switch {
			case !ok:
				b.WriteByte('.')
			case s.Start == l:
				b.WriteByte('#')
			default:
				b.WriteByte('-')
			}
		}
	})
	return b.String()
}

// checkFold は、行ごとの見え方が want になったかを確かめる。
func (h *harness) checkFold(what, want string) {
	h.t.Helper()
	h.settle()
	if got := h.foldMask(); got != want {
		h.t.Errorf("%s: %s, want %s", what, got, want)
	}
}

const foldGo = `package a

func Load(path string) error {
	if path == "" {
		return nil
	}
	return open(path)
}

func open(p string) error {
	return nil
}
`

var foldGoRanges = []ext.FoldRange{{StartLine: 2, EndLine: 8}, {StartLine: 3, EndLine: 6}, {StartLine: 9, EndLine: 12}}

// 拡張機能が範囲を渡すと、zc で関数を 1 行に閉じ、j と k が 1 行として動く。zM の後に zo で開くと、中の if は閉じたままである。
// 閉じると、カーソルは残る行へ移る。範囲の無い位置では E490 を出す。
//
// req: FR-464, FR-465, FR-467
func TestFoldEditor(t *testing.T) {
	h := mouseStart(t, Config{}, map[string]string{"a.go": foldGo}, "a.go")
	h.keys("zc")
	h.settle()
	if m := h.message(); !strings.Contains(m, "E490") {
		t.Errorf("範囲が無いときの zc = %q, want E490", m)
	}
	h.setFold(h.version(), foldGoRanges...)
	h.checkFold("届いた直後", "............")
	h.keys("6jzc") // 7 行目（return open(path)）
	h.screenHas("関数を閉じる", "package a\n\nfunc Load(path string) error { ⋯ 5 行 }\n\nfunc open(p string) error {")
	if got := h.cursor(); got != (buffer.Position{Line: 2}) {
		t.Errorf("閉じた後のカーソル = %+v, want 2:0", got)
	}
	h.keys("jj")
	h.settle()
	if got := h.cursor(); got.Line != 9 {
		t.Errorf("jj = %+v, want 9 行目", got)
	}
	h.keys("zMkk")
	h.screenHas("すべて閉じる", "package a\n\nfunc Load(path string) error { ⋯ 5 行 }\n\nfunc open(p string) error { ⋯ 2 行 }\n~")
	h.keys("zo")
	h.screenHas("外側だけを開く", "func Load(path string) error {\n        if path == \"\" { ⋯ 2 行 }\n        return open(path)\n}\n\nfunc open(p string) error { ⋯ 2 行 }")
	h.keys("zR")
	h.checkFold("zR", "............")
	h.keys("ggzc")
	h.settle()
	if m := h.message(); !strings.Contains(m, "E490") {
		t.Errorf("範囲の外の zc = %q, want E490", m)
	}
}

// 編集に合わせて範囲をずらし、開閉の状態を保つ。範囲の前、中、後、境目の編集と、そのアンドゥで確かめる。
//
// req: FR-464
func TestFoldShiftsWithEdits(t *testing.T) {
	const text = "a\nb\nf {\n1\n2\n}\nc\nd\n"
	for _, tc := range []struct{ name, keys, want, undo string }{
		{"前に行を足す", "ggOx<Esc>", "...#---..", "..#---.."},
		{"前の行を消す", "ggdd", ".#---..", "..#---.."},
		{"すぐ上に行を足す", "2Gox<Esc>", "...#---..", "..#---.."},
		{"残る行の上に行を足す", "3GOx<Esc>", "...#---..", "..#---.."},
		{"残る行に文字を足す", "3GAx<Esc>", "..#---..", "..#---.."},
		{"中に行を足す", ":4s/1/1\\r1/<CR>", "..#----..", "..#---.."},
		{"中の行を消す", ":4d<CR>", "..#--..", "..#---.."},
		// 範囲の終わりへの挿入では広げないので、範囲の終わりまで消した行を戻しても、次の一覧が届くまで範囲は戻らない（折り返さない塊と同じ）。
		{"中の行をすべて消す", ":4,6d<CR>", ".....", ""},
		{"最後の行を消す", ":6d<CR>", "..#--..", ""},
		{"すぐ下に行を足す", "7GOx<Esc>", "..#---...", "..#---.."},
		{"後の行を消す", "7Gdd", "..#---.", "..#---.."},
		{"範囲の全体を消す", ":3,6d<CR>", "....", ""},
		{"範囲を含む行を消す", ":2,7d<CR>", "..", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := mouseStart(t, Config{}, map[string]string{"a.txt": text}, "a.txt")
			h.keys("yy")
			h.settle()
			h.setFold(h.version(), ext.FoldRange{StartLine: 2, EndLine: 6})
			h.keys("3Gzcgg")
			h.checkFold("閉じた後", "..#---..")
			h.keys(tc.keys)
			h.checkFold("編集の後", tc.want)
			h.keys("u")
			h.settle()
			if got := h.foldMask(); tc.undo != "" && got != tc.undo {
				t.Errorf("アンドゥの後: %s, want %s", got, tc.undo)
			}
		})
	}
}

// 1 回のキーの列（マクロの再生）の中の編集の後も、j は編集に合わせてずらした範囲で動く。
//
// req: FR-464, FR-465
func TestFoldShiftsInMacro(t *testing.T) {
	h := mouseStart(t, Config{}, map[string]string{"a.txt": "a\nb\nc\nf {\n1\n2\n}\nd\ne\n"}, "a.txt")
	h.setFold(h.version(), ext.FoldRange{StartLine: 3, EndLine: 7})
	h.keys("4Gzcggqaddjjjqu")
	h.checkFold("閉じた後", "...#---..")
	h.keys("gg@a")
	h.settle()
	if got := h.cursor(); got != (buffer.Position{Line: 6}) {
		t.Errorf("カーソル = %+v, want 6:0", got)
	}
}

// 新しい一覧は、版の番号に応じてずらして使い、始まりの行が同じ範囲の開閉を引き継ぐ。一覧に無い閉じた範囲は、開くまで残す。
// 拡張機能が止まると範囲を消して、隠した行を見せる。
//
// req: FR-464
func TestFoldSetReplacesList(t *testing.T) {
	h := mouseStart(t, Config{}, map[string]string{"a.go": foldGo}, "a.go")
	old := h.version()
	h.setFold(old, foldGoRanges...)
	h.keys("zMggOx<Esc>")
	h.checkFold("閉じて上に 1 行足す", "...#-----.#--")
	// 前の版で作った一覧は、足した行の分だけずらす。open の範囲が無いが、閉じているので残る。
	h.setFold(old, foldGoRanges[:2]...)
	h.checkFold("前の版の一覧", "...#-----.#--")
	h.setFold(h.version()+1, ext.FoldRange{StartLine: 0, EndLine: 5})
	h.checkFold("新しすぎる版の一覧は捨てる", "...#-----.#--")
	h.keys("Gzo")
	h.settle()
	h.setFold(h.version(), ext.FoldRange{StartLine: 3, EndLine: 9})
	h.checkFold("開いた範囲は次の一覧で消える", "...#-----....")
	h.keys("zc")
	h.settle()
	if m := h.message(); !strings.Contains(m, "E490") {
		t.Errorf("消えた範囲の zc = %q, want E490", m)
	}
	h.e.do(func() { h.e.clearExtension("x") })
	h.checkFold("拡張機能が止まった", ".............")
}

// 補完の候補の追加の編集が、表示領域の中の閉じた範囲の隠した行に当たるときも、見えていない行の編集として知らせる。
//
// req: FR-436, FR-465
func TestFoldOffscreenEdits(t *testing.T) {
	h := mouseStart(t, Config{}, map[string]string{"a.txt": "f {\n1\n}\na\n"}, "a.txt")
	h.setFold(h.version(), ext.FoldRange{StartLine: 0, EndLine: 3})
	h.keys("zc")
	h.screenHas("閉じる", "f { ⋯ 2 行 }")
	h.settle()
	h.e.do(func() {
		at := func(l int) []buffer.Edit {
			p := buffer.Position{Line: l}
			return []buffer.Edit{{Range: buffer.Range{Start: p, End: p}, Text: "x\n"}}
		}
		if got := h.e.offscreenEdits(at(1)); got != "候補の追加の編集: 2 行目に 1 行足した" {
			t.Errorf("隠した行 = %q", got)
		}
		if got := h.e.offscreenEdits(at(0)) + h.e.offscreenEdits(at(3)); got != "" {
			t.Errorf("見えている行 = %q", got)
		}
	})
}

// 閉じた範囲が新しい一覧で下へ広がって、カーソルの行を隠すことになるときは、開く。
//
// req: FR-464
func TestFoldGrowsOverCursor(t *testing.T) {
	h := mouseStart(t, Config{}, map[string]string{"a.txt": "f {\n1\n}\na\nb\nc\n"}, "a.txt")
	h.setFold(h.version(), ext.FoldRange{StartLine: 0, EndLine: 3})
	h.keys("zcjj")
	h.checkFold("閉じた後", "#--...")
	h.setFold(h.version(), ext.FoldRange{StartLine: 0, EndLine: 4})
	h.checkFold("カーソルより上まで広がる", "#---..")
	h.setFold(h.version(), ext.FoldRange{StartLine: 0, EndLine: 6})
	h.checkFold("カーソルの行まで広がる", "......")
}

// 行を折り返さない窓が横にスクロールしていても、閉じた行は行の先頭から描き、閉じた行へ移っても横の位置を動かさない。カーソルは本文の
// 0 列目に描く。行を折り返す窓では、長い残る行も折り返さず、右の端で切る。
//
// req: FR-465
func TestFoldHorizontal(t *testing.T) {
	long := strings.Repeat("0123456789", 6)
	text := long + "\nf(" + long + "\n1\n)\n" + long + "\n"
	h := mouseStart(t, Config{}, map[string]string{"a.txt": text}, "a.txt")
	h.setFold(h.version(), ext.FoldRange{StartLine: 1, EndLine: 4})
	h.keys("jzck$")
	h.screenHas("横にスクロールする", long[39:]+"\nf("+long[:38]+"\n"+long[39:])
	h.keys("j")
	h.settle()
	var left int
	h.e.do(func() { left = h.e.renderer.Left() })
	h.term.mu.Lock()
	cur := h.term.last.Cursor
	h.term.mu.Unlock()
	if left != 39 || cur.Row != 2 || cur.Col != 0 {
		t.Errorf("閉じた行へ移った後: 横の位置 %d カーソル %d,%d, want 39, 2,0", left, cur.Row, cur.Col)
	}
	h.keys("0:set wrap<CR>")
	h.screenHas("折り返す窓", long[:40]+"\n"+long[40:]+"\nf("+long[:38]+"\n"+long[:40]+"\n"+long[40:])
}

// 見比べの間は、閉じた範囲もすべて開いているものとして描き、上下の移動も 1 行ずつ数える。zc は E490 になる。
// 見比べを終えると、閉じた範囲に戻る。
//
// req: FR-465
func TestFoldNotInDiff(t *testing.T) {
	term := newFakeTerm()
	term.w, term.h = 40, 12
	h, _, _, _ := startDiffPairTerm(t, term, map[string]string{"a.txt": "a\nf {\n1\n}\nb\n", "b.txt": "a\nf {\n1\n}\nc\n"})
	h.keys(":diffoff<CR>j")
	h.settle()
	h.setFold(h.version(), ext.FoldRange{StartLine: 1, EndLine: 4})
	h.keys("zc")
	h.screenHas("見比べの前", "a\nf { ⋯ 2 行 }\nb\n~")
	var a, b *bufferState
	h.e.do(func() {
		a, b = h.e.viewOf(h.e.clients[0]).cur, h.e.viewOf(h.e.clients[1]).cur
		h.e.startDiff(a, b)
	})
	h.keys("jzc")
	h.screenHas("見比べの間", "a\nf {\n1\n}\nb\n~")
	h.settle()
	if got := h.cursor(); got.Line != 2 {
		t.Errorf("見比べの間の j = %+v, want 2 行目", got)
	}
	if m := h.message(); !strings.Contains(m, "E490") {
		t.Errorf("見比べの間の zc = %q, want E490", m)
	}
	h.keys(":diffoff<CR>")
	h.screenHas("見比べの後", "a\nf { ⋯ 2 行 }\nb\n~")
}

// フォーカスを入れたプレビューの中のバッファは、閉じた範囲も開いているものとして描く。
//
// req: FR-465
func TestFoldNotInPreview(t *testing.T) {
	h := mouseStart(t, Config{Options: map[string]option.Value{}}, map[string]string{"a.go": foldGo}, "a.go")
	h.setFold(h.version(), foldGoRanges...)
	h.keys("zM")
	h.settle()
	h.e.do(func() {
		st := h.e.cur.state
		vp := st.Viewport
		st.Viewport = previewViewport{}
		if st.Folds() != nil {
			t.Error("プレビューの State に、折りたたみの表を渡している")
		}
		st.Viewport = floatViewport{}
		if st.Folds() != nil {
			t.Error("ポップアップの State に、折りたたみの表を渡している")
		}
		st.Viewport = vp
		if h.e.frame().Folds != nil {
			t.Error("ポップアップの元になる Frame に、折りたたみの表を入れている")
		}
	})
}
