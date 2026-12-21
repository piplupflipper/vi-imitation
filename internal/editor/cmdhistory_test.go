package editor

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/option"
	"github.com/piplupflipper/vi-imitation/internal/persist"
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

// expectHistory は、: か / か ? の後に keys を 1 つずつ打ち、それぞれの後のコマンドラインの行が want になることを確かめ、<Esc> で抜ける。
func (h *harness) expectHistory(start string, steps ...[2]string) {
	h.t.Helper()
	h.keys(start)
	h.settle()
	for _, s := range steps {
		h.keys(s[0])
		h.settle()
		if got := h.cmdline(); got != s[1] {
			h.t.Errorf("%s の後の %s = %q, want %q", start, s[0], got, s[1])
		}
	}
	h.keys("<Esc>")
	h.settle()
}

// historyConfig は、状態の置き場を stateDir にし、入力の履歴を残すか（persist）を決めた設定を返す。
func historyConfig(dir, stateDir string, persist bool) Config {
	return Config{WorkDir: dir, StateDir: stateDir, Options: map[string]option.Value{
		option.CommandLineHistoryPersist: option.BoolValue(persist),
	}}
}

// server を終えて起動し直した後も、: と / で前の履歴をたどれる（既定で残す）。
//
// req: FR-449
func TestCmdlineHistoryPersist(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "one\ntwo\n"})
	stateDir := filepath.Join(t.TempDir(), "vi-imitation")
	t.Run("1 回目", func(t *testing.T) {
		h := start(t, Config{WorkDir: dir, StateDir: stateDir}, "a.txt")
		h.keys(":s/one/ONE/<CR>/two<CR>?tw<Esc>:echo 1<Esc>")
		h.settle()
	})
	fi, err := os.Stat(filepath.Join(stateDir, persist.StateFileName))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("state.json = %v, %v", fi, err)
	}
	t.Run("2 回目", func(t *testing.T) {
		h := start(t, Config{WorkDir: dir, StateDir: stateDir}, "a.txt")
		h.expectHistory(":", [2]string{"<Up>", "echo 1"}, [2]string{"<Up>", "s/one/ONE/"}, [2]string{"<Down>", "echo 1"})
		h.expectHistory("/", [2]string{"<Up>", "tw"}, [2]string{"<Up>", "two"})
		h.keys(":s<Up><CR>")
		h.settle()
		if got := h.text(); got != "ONE\ntwo" {
			t.Errorf(":s<Up><CR> の後 = %q", got)
		}
	})
}

// tmux の window ごとの 2 つの server が、同じ state.json に交互に終えても、両方の履歴が残る。
// 1 回目は A が先に起動して B が先に終え、2 回目は B が先に起動して A が先に終える。
//
// req: FR-449
func TestCmdlineHistoryPersistTwoServers(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "one\n", "b.txt": "beta\n"})
	stateDir := filepath.Join(t.TempDir(), "vi-imitation")
	cfg := Config{WorkDir: dir, StateDir: stateDir}
	t.Run("1 回目", func(t *testing.T) {
		a := start(t, cfg, "a.txt")
		a.keys(":echo A1<Esc>/alpha<Esc>")
		a.settle()
		t.Run("B", func(t *testing.T) {
			b := start(t, cfg, "b.txt")
			b.keys(":echo B1<Esc>")
			b.settle()
		}) // B が終える
		a.keys(":echo A2<Esc>")
		a.settle()
	}) // A が終える
	t.Run("2 回目", func(t *testing.T) {
		b := start(t, cfg, "b.txt")
		b.expectHistory(":", [2]string{"<Up>", "echo A2"}, [2]string{"<Up>", "echo B1"}, [2]string{"<Up>", "echo A1"})
		b.keys(":echo B2<Esc>")
		b.settle()
		t.Run("A", func(t *testing.T) {
			a := start(t, cfg, "a.txt")
			// A は B1 を積み直す。
			a.keys(":echo A3<Esc>:echo B1<Esc>")
			a.settle()
		}) // A が先に終える
	}) // B が後で終える。B が起動のときに読んだ古い echo B1 は残らず、A が積み直した時刻（最も新しい）で残る。
	t.Run("3 回目", func(t *testing.T) {
		h := start(t, cfg, "a.txt")
		// 2 回目の B の expectHistory は、呼び出した echo A1 を <Esc> で積み直した（Vim と同じ）ので、echo A1 は echo B2 の前にある。
		h.expectHistory(":",
			[2]string{"<Up>", "echo B1"}, [2]string{"<Up>", "echo A3"}, [2]string{"<Up>", "echo B2"},
			[2]string{"<Up>", "echo A1"}, [2]string{"<Up>", "echo A2"}, [2]string{"<Up>", "echo A2"})
		h.expectHistory("/", [2]string{"<Up>", "alpha"})
	})
}

// 設定 commandLine.historyPersist が偽なら、残した履歴を読まず、終えても状態のファイルを書かない。
//
// req: FR-449
func TestCmdlineHistoryPersistDisabled(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "one\n"})
	stateDir := filepath.Join(t.TempDir(), "vi-imitation")
	t.Run("置き場を作らない", func(t *testing.T) {
		h := start(t, historyConfig(dir, stateDir, false), "a.txt")
		h.keys(":echo 1<Esc>")
		h.settle()
	})
	if _, err := os.Stat(stateDir); !os.IsNotExist(err) {
		t.Fatalf("設定が偽なのに置き場がある: %v", err)
	}
	t.Run("残す", func(t *testing.T) {
		h := start(t, historyConfig(dir, stateDir, true), "a.txt")
		h.keys(":echo 2<Esc>")
		h.settle()
	})
	path := filepath.Join(stateDir, persist.StateFileName)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Run("読まない", func(t *testing.T) {
		h := start(t, historyConfig(dir, stateDir, false), "a.txt")
		h.expectHistory(":", [2]string{"<Up>", ""})
		h.keys(":echo 3<Esc>")
		h.settle()
	})
	if after, err := os.ReadFile(path); err != nil || string(after) != string(before) {
		t.Errorf("設定が偽なのに書いた: %s, %v", after, err)
	}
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
