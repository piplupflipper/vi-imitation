package editor

import (
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/command"
)

// コマンドラインの補完の一覧を出している間の <C-w> と <C-u> は、入れている候補のまま一覧を閉じてから、文字を消す
// （Vim 9.1 の wildmenu と同じ。2026-12-29 に確かめた）。続く <Tab> は、消した後の語を補い直す。
//
// req: FR-527, FR-198
func TestCmdlineDeleteKeysCompletionMenu(t *testing.T) {
	h := startCompletion(t, completionFiles, nil)
	h.keys(":e al<Tab>")
	h.waitCmdline(":e al<Tab>", "e alpha2.go", "[alpha2.go] alpine.md")
	h.keys("<C-w>")
	h.waitCmdline("一覧の間の <C-w>", "e alpha2.", "")
	h.keys("<C-w><C-w>al<Tab><Tab>")
	h.waitCmdline("補い直す", "e alpine.md", "alpha2.go [alpine.md]")
	h.keys("<C-u>")
	h.waitCmdline("一覧の間の <C-u>", "", "")
	h.e.do(func() {
		if m := h.cur().state.Mode(); m != command.ModeCommandLine {
			t.Errorf("<C-u> の後のモード = %v", m)
		}
	})
	h.keys("<Esc>")
	h.settle()
}

// 検索の入力の <C-w> と <C-u> の後は、消した後のパターンで打つたびの検索を行う。空にすると、一致を消して打つ前の画面に戻す。
//
// req: FR-527, FR-153
func TestCmdlineDeleteKeysIncSearch(t *testing.T) {
	h := startInc(t, incText, nil)
	h.keys("/foo zzz")
	h.settle()
	h.eventually("一致の無いパターン", func() bool { return h.topLine() == 0 && h.marks(incAttr) == "||||" })
	h.keys("<C-w><BS>")
	h.eventually("<C-w> の後のパターンの一致", func() bool {
		return h.cur().state.CommandLine() == "foo" && h.topLine() == 12 && h.marks(incAttr) == "||    ^^^||"
	})
	h.keys("<C-u>")
	h.eventually("<C-u> で一致を消す", func() bool {
		return h.cur().state.CommandLine() == "" && h.topLine() == 0 && h.marks(incAttr) == "||||"
	})
	h.keys("<Esc>")
	h.settle()
}

// ファインダーと 1 行の入力の部品の入力の行では、設定の keymap に割り当てが無くても、インサートモードの <C-w> と <C-u> で、
// 前の単語とカーソルの前のすべてを消す。消した後の中身は、拡張機能へ知らせる。
//
// req: FR-527
func TestInputLineDeleteKeys(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "abc\n"})
	for _, tt := range []struct {
		kind  string
		steps [][2]string // 打つキーと、打った後の入力の行の中身
	}{
		{"finder", [][2]string{{" foo bar", "f: foo bar"}, {"<C-w>", "f: foo "}, {"<Left><Left><C-w>", "f: o "}, {"<C-u>", "o "}, {"<End><C-u>", ""}, {"<C-w>", ""}}},
		{"input", [][2]string{{" foo bar", "old foo bar"}, {"<C-w>", "old foo "}, {"<C-u>", ""}, {"<C-u>x", "x"}}},
	} {
		t.Run(tt.kind, func(t *testing.T) {
			h := start(t, Config{WorkDir: dir, Extensions: fakeSpecs(t)}, "a.txt")
			h.keys(":fake.popup " + tt.kind + "<CR>")
			h.eventually("部品", func() bool { f := h.floatInLoop(); return f != nil && f.focused })
			if tt.kind == "input" {
				h.keys("A")
			}
			for _, st := range tt.steps {
				h.keys(st[0])
				h.settle()
				h.e.do(func() {
					f := h.floatInLoop()
					if got := f.bs.buf.Text(); got != st[1]+"\n" && got != st[1] {
						t.Errorf("%s の後 = %q, want %q", st[0], got, st[1])
					}
					if f.input != st[1] {
						t.Errorf("%s の後に知らせた中身 = %q, want %q", st[0], f.input, st[1])
					}
				})
			}
		})
	}
}

// ファインダーの入力の行の <C-w> と <C-u> に、設定の keymap で別の操作を割り当てていれば、割り当てた操作を使う。
//
// req: FR-527
func TestInputLineDeleteKeysKeymap(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "abc\n"})
	h := start(t, Config{
		WorkDir: dir, Extensions: fakeSpecs(t),
		KeymapActions: map[string]map[string]string{"insert": {"<C-w>": "insert.line-start", "<C-u>": "insert.delete-prev-char"}},
	}, "a.txt")
	h.keys(":fake.popup finder<CR>")
	h.eventually("ファインダー", func() bool { f := h.floatInLoop(); return f != nil && f.focused })
	h.keys(" foo<C-u><C-w>x")
	h.settle()
	h.e.do(func() {
		if got := h.floatInLoop().input; got != "xf: fo" {
			t.Errorf("入力の行 = %q", got)
		}
	})
}
