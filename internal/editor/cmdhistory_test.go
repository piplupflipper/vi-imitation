package editor

import (
	"path/filepath"
	"testing"
)

// コマンドラインの履歴は、server に 1 つで client の間で共有する（FR-58 のレジスターと同じ）。A で打った行を、B の <Up> で呼び出せる。
// 設定の keymap の展開だけでできた : の行は積まず、展開の後に打った <CR> のある行は積む（Vim 9.1 と Neovim 0.12.5 の
// nnoremap X :echo 5<CR> と nnoremap Y :echo 6 の後の <CR>。2026-12-21 に確かめた）。
//
// req: FR-446, FR-447
func TestCmdlineHistoryClientsAndKeymap(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "one\n", "b.txt": "beta\n"})
	h := start(t, Config{WorkDir: dir, Keymap: map[string]map[string]string{
		"normal": {"Q": ":s/^/1/<CR>", "W": ":s/^/2/"},
	}}, "a.txt")
	b := h.attach(ClientInfo{ID: 2, Files: []string{filepath.Join(dir, "b.txt")}})

	h.keys(":s/$/!/<CR>")
	h.settle()
	b.keys(":<Up><CR>")
	h.settle()
	if got := h.bufferText("b.txt"); got != "beta!" {
		t.Errorf("B の :<Up><CR>: b.txt = %q", got)
	}

	// Q の展開の :s/^/1/ は積まないので、続く :<Up><CR> は A で打った :s/$/!/ を実行する。
	h.keys("Q")
	h.settle()
	h.keys(":<Up><CR>")
	h.settle()
	if got := h.bufferText("a.txt"); got != "1one!!" {
		t.Errorf("Q の後の :<Up><CR>: a.txt = %q", got)
	}
	// W の展開の後に打った <CR> の行は積む。
	h.keys("W<CR>")
	h.settle()
	h.keys(":<Up>")
	h.settle()
	if got := h.cmdline(); got != "s/^/2/" {
		t.Errorf("W<CR> の後の :<Up> = %q", got)
	}
	h.keys("<Esc>")
	h.settle()
}

// A が : を開いている間に B が積んだ行も、A の <Up> で最も新しい行としてたどれる（PR #738 のレビューの必須 1 の再現の手順）。
// A がたどっている途中（<Up> を 1 回打った後）に B が積んだ行も、<Down> でたどれる。
//
// req: FR-447
func TestCmdlineHistoryClientsWhileOpen(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "one\n", "b.txt": "beta\n"})
	h := start(t, Config{WorkDir: dir}, "a.txt")
	b := h.attach(ClientInfo{ID: 2, Files: []string{filepath.Join(dir, "b.txt")}})

	h.keys(":echo 1<CR>:")
	h.settle()
	b.keys(":echo 2<CR>")
	h.settle()
	for _, tt := range []struct{ keys, want string }{
		{"<Up>", "echo 2"},
		{"<Up>", "echo 1"},
		{"<Down>", "echo 2"},
		{"<Down>", ""},
	} {
		h.keys(tt.keys)
		h.settle()
		if got := h.cmdline(); got != tt.want {
			t.Errorf("A の %s = %q, want %q", tt.keys, got, tt.want)
		}
	}
	h.keys("<Up>")
	h.settle()
	b.keys(":echo 3<CR>")
	h.settle()
	for _, tt := range []struct{ keys, want string }{
		{"<Down>", "echo 3"},
		{"<Up>", "echo 2"},
		{"<Up>", "echo 1"},
	} {
		h.keys(tt.keys)
		h.settle()
		if got := h.cmdline(); got != tt.want {
			t.Errorf("たどっている途中に B が積んだ後の A の %s = %q, want %q", tt.keys, got, tt.want)
		}
	}
	h.keys("<Esc>")
	h.settle()
}

// 補完の候補の一覧を出している間の <Up> と <Down> は、今までどおり候補を選ぶ（FR-198）。
// 一覧を閉じた後の <Up> は、入力の履歴をたどる（FR-447）。
//
// req: FR-198, FR-447
func TestCmdlineHistoryAndCompletionMenu(t *testing.T) {
	h := startCompletion(t, completionFiles, nil)
	h.keys(":e alpine.md<Esc>:e al<Tab>")
	h.waitCmdline(":e al<Tab>", "e alpha2.go", "[alpha2.go] alpine.md")
	for _, tt := range []struct{ keys, line, menu string }{
		{"<Down>", "e alpine.md", "alpha2.go [alpine.md]"},
		{"<Up>", "e alpha2.go", "[alpha2.go] alpine.md"},
		{"<Up>", "e al", "alpha2.go alpine.md"},
		{"<C-e>", "e al", ""},
		{"<Up>", "e alpine.md", ""},
		{"<Down>", "e al", ""},
	} {
		h.keys(tt.keys)
		h.waitCmdline(tt.keys, tt.line, tt.menu)
	}
	h.keys("<Esc>")
	h.settle()
}
