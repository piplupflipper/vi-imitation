package editor

import (
	"os"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command"
)

// startFoldMove は、foldEditCase と同じ 10 行（閉じた範囲は 2〜5 行目と 7〜9 行目）の a.txt を開き、先頭にカーソルを置く。b.txt は開かない。
func startFoldMove(t *testing.T) *harness {
	t.Helper()
	c := foldEditCase(1, 0)
	h := mouseStart(t, Config{}, map[string]string{"a.txt": strings.Join(c.lines, "\n") + "\n", "b.txt": "b\n"}, "a.txt")
	h.setFold(h.version(), c.folds...)
	h.keys("zM")
	h.checkFold("閉じた後", ".#---.#--.")
	return h
}

// 拡張機能による移動（editor/open）、診断への移動、別のバッファからのジャンプは、着いた行の閉じた範囲を開く。
//
// req: FR-468
func TestFoldOpensOnExtensionMove(t *testing.T) {
	at := &ext.Position{Line: 3, Byte: 2}
	for _, tc := range []struct {
		name string
		move func(h *harness)
	}{
		{"editor/open", func(h *harness) {
			h.e.do(func() { h.e.moveCursor(h.cur().bufferState, ext.EditorOpenParams{Position: at, Focus: true}, true) })
		}},
		{"次の診断", func(h *harness) {
			h.e.do(func() {
				bs := h.cur()
				h.e.setDiagnostics("lsp", ext.DiagnosticSetParams{Buffer: bs.id, Version: ext.Version(bs.buf.Version()), Diagnostics: []ext.Diagnostic{
					{Range: ext.Range{Start: *at, End: ext.Position{Line: 3, Byte: 3}}, Message: "x"},
				}})
			})
			h.keys("<Space>lj")
		}},
		{"起動の引数の +{行番号}", func(h *harness) {
			h.e.do(func() { startLine(h.cur().bufferState, 4) })
			h.keys("ll")
		}},
		{"別のバッファからの <C-o>", func(h *harness) {
			h.keys("/2 b<CR>ll")
			h.settle()
			var a *bufferState
			h.e.do(func() { a = h.cur().bufferState })
			b := strings.Replace(a.path, "a.txt", "b.txt", 1)
			h.keys(":e " + b + "<CR>")
			h.settle()
			h.e.do(func() { a.folds.CloseAll() })
			h.keys("<C-o>")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := startFoldMove(t)
			tc.move(h)
			h.checkFold("移動の後", "......#--.")
			if got := h.cursor(); got != (buffer.Position{Line: 3, Byte: 2}) {
				t.Errorf("カーソル = %+v, want 3:2", got)
			}
		})
	}
}

// :popup で縮めたタブの中では、閉じた範囲もすべて見せる。タブへ戻して（:tabopen で広げるか、<Esc> で閉じる）カーソルの行が隠れるときは、
// 見えるまで開く。残る行にあれば閉じたままである。
//
// req: FR-468
func TestFoldBackFromPopup(t *testing.T) {
	for _, tc := range []struct{ move, back, want string }{
		{"4G", ":tabopen<CR>", "......#--."},
		{"4G", "<Esc>", "......#--."},
		{"2G", ":tabopen<CR>", ".#---.#--."},
		{"2G", "<Esc>", ".#---.#--."},
	} {
		h := startFoldMove(t)
		h.settle()
		var a *bufferState
		h.e.do(func() { a = h.cur().bufferState })
		h.keys(":e " + strings.Replace(a.path, "a.txt", "b.txt", 1) + "<CR><C-^>:popup<CR>" + tc.move + tc.back)
		h.settle()
		h.e.do(func() {
			if h.floatInLoop() != nil {
				t.Errorf("%s%s: ポップアップが残っている", tc.move, tc.back)
			}
			if got := maskOf(a); got != tc.want {
				t.Errorf("%s%s: %s, want %s", tc.move, tc.back, got, tc.want)
			}
		})
	}
}

// 利用者の操作でない編集（buffer/edit、外での変更の読み直し）は、閉じた範囲を開かない。編集でカーソルの行が範囲に入って隠れるときだけ開く。
//
// req: FR-468, FR-469
func TestFoldExternalEditKeepsClosed(t *testing.T) {
	external := func(h *harness, l1, b1, l2, b2 int, text string) {
		h.t.Helper()
		h.settle()
		var err error
		h.e.do(func() {
			bs := h.cur()
			r := buffer.Range{Start: buffer.Position{Line: l1, Byte: b1}, End: buffer.Position{Line: l2, Byte: b2}}
			_, err = h.e.applyExternal(bs.bufferState, buffer.Transaction{BaseVersion: bs.buf.Version(), Edits: []buffer.Edit{{Range: r, Text: text}}})
		})
		if err != nil {
			h.t.Fatal(err)
		}
	}
	h := startFoldMove(t)
	h.keys("j")
	external(h, 3, 0, 3, 1, "9")
	h.checkFold("カーソルのある閉じた範囲の中の編集", ".#---.#--.")

	h = startFoldMove(t)
	h.keys("jj")
	external(h, 4, 1, 5, 0, "") // 6 行目（カーソルの行）を、閉じた範囲の最後の行につなぐ
	h.checkFold("カーソルの行が閉じた範囲に入る編集", ".....#--.")
	if got := h.cursor(); got != (buffer.Position{Line: 4, Byte: 1}) {
		t.Errorf("カーソル = %+v, want 4:1", got)
	}

	h = startFoldMove(t)
	h.keys("jj")
	h.settle()
	var path string
	h.e.do(func() { path = h.cur().path })
	if err := os.WriteFile(path, []byte("t\nn\nf {\n1 a\n2 b\n}\nm\ng {\n3\n}\ne\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	h.keys(":e!<CR>")
	h.checkFold("読み直し", "..#---.#--.")
	if got := h.cursor(); got.Line != 2 {
		t.Errorf("読み直した後のカーソル = %+v, want 2 行目（隠した 5 行目でなく、残る行）", got)
	}
}

// 端末からの貼り付けは、文字単位の編集と同じく、範囲を開いてから入れる。行単位の選択は、閉じた範囲の全体を置き換える。
//
// req: FR-469
func TestFoldPaste(t *testing.T) {
	for _, tc := range []struct{ keys, want, mask string }{
		{"j", "t|Zf {|1 a|2 b|}|m|g {|3|}|e", "......#--."},
		{"jl", "t|f Z{|1 a|2 b|}|m|g {|3|}|e", "......#--."},
		{"jV", "t|Zm|g {|3|}|e", "..#--."},
		{"Vj", "Zm|g {|3|}|e", ".#--."},
		{"jv", "t|Z {|1 a|2 b|}|m|g {|3|}|e", "......#--."},
	} {
		h := startFoldMove(t)
		h.keys(tc.keys)
		h.settle()
		h.e.do(func() { _ = h.e.handleResult(h.cur(), h.cur().state.Paste("Z")) })
		h.checkFold(tc.keys+" の後の貼り付け", tc.mask)
		if got := strings.ReplaceAll(strings.TrimSuffix(h.text(), "\n"), "\n", "|"); got != tc.want {
			t.Errorf("%s の後の貼り付け = %s, want %s", tc.keys, got, tc.want)
		}
	}
}

// 行単位の選択は、色の付く行、拡張機能へ答える選択（editor/state）、オペレーターの範囲が、どれも閉じた範囲の全体になる。
//
// req: FR-469
func TestFoldSelectionCoversFold(t *testing.T) {
	for _, tc := range []struct {
		keys        string
		first, last int
		linewise    bool
	}{
		{"jV", 1, 4, true},
		{"Vj", 0, 4, true},
		{"jjVk", 1, 5, true},
		{"jjVj", 5, 8, true},
		{"vj", 0, 1, false}, // 文字単位の選択は、残る行のカーソルの文字まで
	} {
		h := startFoldMove(t)
		h.keys(tc.keys)
		h.settle()
		h.e.do(func() {
			start, end, linewise, _ := h.cur().state.Selection()
			f := h.e.frame().Selection
			st := h.e.editorState().Selections[0]
			if start.Line != tc.first || end.Line != tc.last || linewise != tc.linewise {
				t.Errorf("%s: 選択 = %d〜%d %v, want %d〜%d %v", tc.keys, start.Line, end.Line, linewise, tc.first, tc.last, tc.linewise)
			}
			if f.Start.Line != tc.first || f.End.Line != tc.last {
				t.Errorf("%s: 描く選択 = %d〜%d, want %d〜%d", tc.keys, f.Start.Line, f.End.Line, tc.first, tc.last)
			}
			if st.Start.Line != tc.first || st.End.Line != tc.last {
				t.Errorf("%s: editor/state の選択 = %+v, want %d〜%d", tc.keys, st, tc.first, tc.last)
			}
			if m := h.cur().state.Mode(); m != command.ModeVisual && m != command.ModeVisualLine {
				t.Errorf("%s: モード = %v", tc.keys, m)
			}
		})
		h.checkFold(tc.keys, ".#---.#--.")
	}
}
