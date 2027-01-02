package editor

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
)

// 部品（ポップアップ）の待ちを挟んだ再生の後の、u と <C-r> の結果の表である。部品へ移る前と戻った後の変更は、1 回の u で戻り、1 回の
// <C-r> でやり直せる（Vim 9.1 の、:sleep を挟んだマクロと同じ）。タブを移って戻った後の変更は、別の単位になる（Vim 9.1 の :bn と :bp と同じ）。
//
// マクロの中の :fake.syncfinder は、項目が apple から始まるファインダーを、tree は木を開く。どちらも、項目を選んでも開いたまま残る。
// 木では G で項目 top を選ぶ（dir は開閉になる）。zy は Sync の popupKeys のキー（view/keySync）である。
//
// req: FR-07, FR-19
func TestReplayUndoAcrossComponents(t *testing.T) {
	const (
		text   = "abcdefgh"
		find   = ":fake.syncfinder\r\r\x1b"       // ファインダーの項目を選んで（view/selectSync）閉じる
		tree   = ":fake.syncfinder tree\rG\r\x1b" // 木の項目を選んで（view/selectSync）閉じる
		yank   = ":fake.syncfinder tree\rzy\x1b"  // Sync のキー（view/keySync）を打って閉じる
		closes = ":fake.syncfinder\r\x1b"         // 開いて閉じるだけ
	)
	for _, tt := range []struct {
		name string
		// before は、再生の前に打つキー、a と b はマクロ、keys は再生を始めるキーである。
		before, a, b, keys string
		after              string
		// undo は u を 1 回ずつ打った後の、redo はその後に <C-r> を 1 回ずつ打った後の本文である。
		undo, redo []string
	}{
		{"ファインダーの選択", "", "x" + find + "x", "", "@a", "cdefgh", []string{text}, []string{"cdefgh"}},
		{"木の選択", "", "x" + tree + "x", "", "@a", "cdefgh", []string{text}, []string{"cdefgh"}},
		{"Sync のキー", "", "x" + yank + "x", "", "@a", "cdefgh", []string{text}, []string{"cdefgh"}},
		{"開いて閉じるだけ", "", "x" + closes + "x", "", "@a", "cdefgh", []string{text}, []string{"cdefgh"}},
		{"待ちを 3 回挟む", "", "x" + find + "x" + tree + "x" + yank + "x", "", "@a", "efgh", []string{text}, []string{"efgh"}},
		{"拡張機能の結果の待ちも挟む", "", "x" + find + "x\\ux", "", "@a", "DEFGH", []string{text}, []string{"DEFGH"}},
		{"待ちの前だけの変更", "", "x" + find, "", "@a", "bcdefgh", []string{text}, []string{"bcdefgh"}},
		{"待ちの後だけの変更", "", find + "x", "", "@a", "bcdefgh", []string{text}, []string{"bcdefgh"}},
		{"再生の前の変更", "x", "x" + find + "x", "", "@a", "defgh", []string{"bcdefgh", text}, []string{"bcdefgh", "defgh"}},
		{"待ちの後だけの変更と、再生の前の変更", "x", find + "x", "", "@a", "cdefgh", []string{"bcdefgh", text}, []string{"bcdefgh", "cdefgh"}},
		{"再生の中の u の後の待ち", "xx", "u" + find + "x", "", "@a", "cdefgh", []string{"bcdefgh", text}, []string{"bcdefgh", "cdefgh"}},
		{"再生の中の u と <C-r> の後の待ち", "xx", "xu\x12" + find + "x", "", "@a", "efgh", []string{"defgh", "cdefgh", "bcdefgh", text}, []string{"bcdefgh", "cdefgh", "defgh", "efgh"}},
		{"u と <C-r> の後の変更と待ち", "xx", "xu\x12x" + find + "x", "", "@a", "fgh", []string{"defgh", "cdefgh"}, []string{"defgh", "fgh"}},
		{"回数付きの再生", "", "x" + find + "x", "", "2@a", "efgh", []string{text}, []string{"efgh"}},
		{"入れ子のマクロ", "", "x@bx", "x" + find + "x", "@a", "efgh", []string{text}, []string{"efgh"}},
		{"2 回の再生", "", "x" + find + "x", "", "@a@a", "efgh", []string{"cdefgh", text}, []string{"cdefgh", "efgh"}},
		{"ドットリピート", "", "x" + find + "x", "", "@a.", "efgh", []string{"cdefgh", text}, []string{"cdefgh", "efgh"}},
		{"タブを移って戻る", "", "x:bn\r:bp\rx", "", "@a", "cdefgh", []string{"bcdefgh", text}, []string{"bcdefgh", "cdefgh"}},
		{"部品の後にタブを移って戻る", "", "x" + find + ":bn\r:bp\rx", "", "@a", "cdefgh", []string{"bcdefgh", text}, []string{"bcdefgh", "cdefgh"}},
		{"タブを移って戻った後の部品", "", "x:bn\r:bp\rx" + find + "x", "", "@a", "defgh", []string{"bcdefgh", text}, []string{"bcdefgh", "defgh"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := writeFiles(t, map[string]string{"a.txt": text + "\n", "b.txt": "other\n"})
			h := start(t, Config{WorkDir: dir, Extensions: fakeSpecs(t), ReplayTimeout: 30 * time.Second}, "b.txt", "a.txt")
			h.e.do(func() {
				if got := filepath.Base(h.cur().path); got != "a.txt" {
					t.Errorf("カーソルのあるファイル = %s", got)
				}
			})
			h.keys(tt.before)
			h.settle()
			h.e.do(func() {
				h.cur().state.Registers().Set('a', command.Register{Text: tt.a})
				h.cur().state.Registers().Set('b', command.Register{Text: tt.b})
			})
			h.keys(tt.keys)
			h.waitReplayStopped(t)
			h.e.do(func() {
				if h.floatInLoop() != nil {
					t.Error("ポップアップが開いたまま残った")
				}
			})
			if got := h.bufferText("a.txt"); got != tt.after {
				t.Fatalf("再生の後 = %q, want %q（message %q）", got, tt.after, h.message())
			}
			for i, want := range tt.undo {
				h.keys("u")
				h.settle()
				if got := h.bufferText("a.txt"); got != want {
					t.Fatalf("%d 回目の u の後 = %q, want %q", i+1, got, want)
				}
			}
			for i, want := range tt.redo {
				h.keys("<C-r>")
				h.settle()
				if got := h.bufferText("a.txt"); got != want {
					t.Fatalf("%d 回目の <C-r> の後 = %q, want %q", i+1, got, want)
				}
			}
			if got := h.bufferText("b.txt"); got != "other" {
				t.Errorf("b.txt = %q（変わらないはず）", got)
			}
		})
	}
}

// 部品で選んだ項目が別のファイルを開いたら、それぞれのバッファで、自分の変更だけを 1 回の u で戻す。
//
// req: FR-07, FR-19
func TestReplayUndoOpensOtherBuffer(t *testing.T) {
	opened := fakeOpenedPath(os.Getpid())
	if err := os.WriteFile(opened, []byte("12345\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(opened) })
	dir := writeFiles(t, map[string]string{"a.txt": "abcdefgh\n"})
	h := start(t, Config{WorkDir: dir, Extensions: fakeSpecs(t), ReplayTimeout: 30 * time.Second}, "a.txt")
	// banana を選ぶと、fake が opened を開いてから応答する。pane/open で開いたファインダーは、入力の行がノーマルモードで始まる。
	h.setMacro("xx:fake.syncfinder pane\rAban\rxx")
	h.keys("@a")
	h.waitReplayStopped(t)
	if got := h.text(); got != "345" {
		t.Fatalf("開いたファイル = %q, want %q（message %q）", got, "345", h.message())
	}
	h.keys("u")
	h.settle()
	if a, o := h.bufferText("a.txt"), h.text(); a != "cdefgh" || o != "12345" {
		t.Errorf("開いたファイルの u の後: a.txt = %q、開いたファイル = %q", a, o)
	}
	h.keys(":bp<CR>u")
	h.settle()
	if got := h.bufferText("a.txt"); got != "abcdefgh" {
		t.Errorf("a.txt の u の後 = %q", got)
	}
}

// 部品の待ちの間に、拡張機能が同じバッファを編集したら、続きの変更をその編集にも前の変更にもつながない。u は、続きの変更、
// 拡張機能の編集、待つ前の変更の順に、1 つずつ戻す。
//
// req: FR-07, FR-19
func TestReplayUndoExternalEdit(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "abcdefgh\n"})
	h := start(t, Config{WorkDir: dir, Extensions: fakeSpecs(t), ReplayTimeout: 30 * time.Second}, "a.txt")
	// fake は、入力 f:hold に一覧を返さない。テストが一覧を届けるまで、再生は待つ。
	h.setMacro("x:fake.syncfinder\rhold\r\x1bx")
	h.keys("@a")
	h.eventually("一覧の待ち", func() bool { f := h.floatInLoop(); return h.e.replayPending() && f != nil && f.pendingSelect })
	h.e.do(func() {
		f := h.floatInLoop()
		tx := buffer.Transaction{BaseVersion: f.base.buf.Version(), Edits: []buffer.Edit{{Range: buffer.Range{
			Start: buffer.Position{Byte: 7}, End: buffer.Position{Byte: 7},
		}, Text: "!"}}}
		if _, err := h.e.applyExternal(f.base.bufferState, tx); err != nil {
			t.Error(err)
		}
		h.e.viewUpdate(&exthost.ViewUpdate{Extension: "fake", Params: ext.ViewUpdateParams{
			View: ext.ViewID(f.id), Seq: f.inputSeq, Component: ext.ViewComponent{Kind: ext.ViewFinder, Items: []ext.ViewItem{{ID: "a", Label: "apple"}}},
		}})
	})
	h.waitReplayStopped(t)
	if got := h.text(); got != "cdefgh!" {
		t.Fatalf("再生の後 = %q（message %q）", got, h.message())
	}
	for _, step := range []struct{ key, want string }{
		{"u", "bcdefgh!"}, {"u", "bcdefgh"}, {"u", "abcdefgh"}, {"<C-r>", "bcdefgh"}, {"<C-r>", "bcdefgh!"}, {"<C-r>", "cdefgh!"},
	} {
		h.keys(step.key)
		h.settle()
		if got := h.text(); got != step.want {
			t.Fatalf("%s の後 = %q, want %q", step.key, got, step.want)
		}
	}
}

// 部品の待ちを <C-c> で止めたら、止める前の変更を 1 回の u で戻す。止めた後に打った変更は、別の単位になる。
//
// req: FR-07, FR-19
func TestReplayUndoInterrupted(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "abcdefgh\n"})
	h := start(t, Config{WorkDir: dir, Extensions: fakeSpecs(t), ReplayTimeout: time.Minute}, "a.txt")
	h.setMacro("x:fake.syncfinder\r\r\x1bx:fake.syncfinder\rhold\r\x1bx")
	h.keys("@a")
	h.eventually("2 つ目のファインダーの一覧の待ち", func() bool { f := h.floatInLoop(); return h.e.replayPending() && f != nil && f.pendingSelect })
	h.keys("<C-c>")
	h.waitReplayStopped(t)
	h.keys("<Esc>")
	h.eventually("閉じたファインダー", func() bool { return h.floatInLoop() == nil })
	if got := h.text(); got != "cdefgh" {
		t.Fatalf("<C-c> の後 = %q（message %q）", got, h.message())
	}
	for _, step := range []struct{ key, want string }{
		{"x", "defgh"}, {"u", "cdefgh"}, {"u", "abcdefgh"}, {"<C-r>", "cdefgh"}, {"<C-r>", "defgh"},
	} {
		h.keys(step.key)
		h.settle()
		if got := h.text(); got != step.want {
			t.Fatalf("%s の後 = %q, want %q", step.key, got, step.want)
		}
	}
}
