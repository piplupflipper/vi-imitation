package editor

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
)

// この節は、再生の待ちの間に、別の client が、client の間で共有する値（ドットリピートの値、@@ のレジスター、直前の f、直前の検索）を
// 替えたときの、再生の続きを確かめる（FR-19、FR-58。#1209）。拡張機能は、replayclose_test.go の fakeSteps である。

// waitHeldReplay は、client c の再生が操作 id の応答を待って止まるまで待つ。path が空でなければ、c のカーソルがそのファイルへ移るまでも待つ。
func (h *harness) waitHeldReplay(c int, id, path string) {
	h.t.Helper()
	h.eventually("再生の待ち", func() bool {
		v := h.clients()[c]
		w := v.replay
		return w != nil && w.held && w.ref.ID == id && (path == "" || h.e.viewOf(v).cur.path == path)
	})
}

// waitKeysDone は、送ったキーがすべて処理されるまで待つ。settle と違い、再生の待ちが残っていても戻る。
func (h *harness) waitKeysDone() {
	h.t.Helper()
	h.eventually("待つ間のキーの処理", func() bool { return h.e.forwarded.Load() == h.sent && h.e.keys.empty() })
}

// 部品のキーと項目の選択の応答を待つ間と、待つ間にバッファを離れて残りだけを続けるときに、別の client が打ったキーは、再生の続きの
// 結果を変えない。続きは、止めたときの値で続ける。
//
// req: FR-19, FR-58
func TestReplayWaitKeepsSharedState(t *testing.T) {
	const (
		text = "abcabc\nabcabc\nabcabc"
		key  = ":steps.do popup=list\rzt\x1b" // Sync の popupKeys のキー（view/keySync）を打って閉じる
		sel  = ":steps.do popup=list\r\r\x1b" // 項目を選んで（view/selectSync）閉じる
		gone = ":steps.do popup=list\r r"     // ポップアップの中のコマンドが、ポップアップを閉じる
		zt   = "steps.key"                    // key が待つ操作
		vs   = "view/selectSync"              // sel が待つ操作
		run  = "steps.run"                    // <Space>r が待つ操作
	)
	for _, tt := range []struct {
		// steps は、待つ操作が行うことである。wait は、再生が応答を待つ操作である。
		name, steps, wait string
		// macro は A で再生するレジスター a、other は待つ間に B で打つキー、after は再生が終わった後に A で打つキーである。
		macro, other, after string
		a, c                string
	}{
		{"キーの待ち、.", "hold", zt, "x" + key + ".", "dd", "", "cabc\nabcabc\nabcabc", "<none>"},
		{"キーの待ち、B のマクロの後の .", "hold", zt, "x" + key + ".", "@b", "", "cabc\nabcabc\nabcabc", "<none>"},
		{"キーの待ち、@@", "hold", zt, "@c" + key + "@@", "@b", "", "ABcabc\nabcabc\nabcabc", "<none>"},
		{"キーの待ち、;", "hold", zt, "fb" + key + ";x", "fc", "", "abcac\nabcabc\nabcabc", "<none>"},
		{"キーの待ち、n", "hold", zt, "/b\r" + key + "nx", "/c<CR>", "", "abcac\nabcabc\nabcabc", "<none>"},
		{"キーの待ち、再生の後の、. だけのマクロ", "hold", zt, "x" + key, "dd", "@d", "cabc\nabcabc\nabcabc", "<none>"},
		{"項目の選択の待ち、.", "hold", vs, "x" + sel + ".", "dd", "", "cabc\nabcabc\nabcabc", "<none>"},
		{"ポップアップを閉じるコマンドの待ち、.", "hold close", run, "x" + gone + ".", "dd", "", "cabc\nabcabc\nabcabc", "<none>"},
		{"別のファイルを開くコマンドの待ち、.", "open=c.txt hold", run, "x r.", "dd", "", "bcabc\nabcabc\nabcabc", "bcabc\nabcabc\nabcabc"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := writeFiles(t, map[string]string{"a.txt": text + "\n", "b.txt": text + "\n", "c.txt": text + "\n"})
			opened := filepath.Join(dir, "c.txt")
			h := start(t, Config{WorkDir: dir, Extensions: []exthost.Spec{fakeStepsSpec(t)}, ReplayTimeout: 30 * time.Second}, "a.txt")
			b := h.attach(ClientInfo{ID: 2, Files: []string{filepath.Join(dir, "b.txt")}})
			h.keys(":steps.arm " + strings.ReplaceAll(tt.steps, "c.txt", opened) + "<CR>")
			h.settle()
			h.e.do(func() {
				regs := h.cur().state.Registers()
				for name, keys := range map[rune]string{'a': tt.macro, 'b': "dd", 'c': "~", 'd': "."} {
					regs.Set(name, command.Register{Text: keys})
				}
			})
			h.keys("@a")
			if !strings.Contains(tt.steps, "open=") {
				opened = ""
			}
			h.waitHeldReplay(0, tt.wait, opened)
			b.keys(tt.other)
			h.waitKeysDone()
			releaseSteps(t)
			h.waitReplayStopped(t)
			h.keys(tt.after)
			h.settle()
			if a, c := h.bufferText("a.txt"), h.bufferText("c.txt"); a != tt.a || c != tt.c {
				t.Errorf("a.txt = %q, c.txt = %q, want %q, %q（message %q）", a, c, tt.a, tt.c, h.message())
			}
		})
	}
}

// マクロを使わない . の繰り返しの待ちでも、待つ間に別のファイルへ移って再生が終わった後の . は、別の client の変更でなく、
// 繰り返した操作（steps.run）を実行する。2 回目の steps.run は、覚えた操作が無いので何もしない。
//
// req: FR-19, FR-58
func TestReplayWaitKeepsRepeatedDot(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "a1\na2\n", "b.txt": "b1\nb2\n", "c.txt": "c1\nc2\n"})
	opened := filepath.Join(dir, "c.txt")
	h := start(t, Config{WorkDir: dir, Extensions: []exthost.Spec{fakeStepsSpec(t)}, ReplayTimeout: 30 * time.Second}, "a.txt")
	b := h.attach(ClientInfo{ID: 2, Files: []string{filepath.Join(dir, "b.txt")}})
	h.keys("<Space>r:steps.arm open=" + opened + " hold<CR>")
	h.settle()
	h.keys(".")
	h.waitHeldReplay(0, "steps.run", opened)
	b.keys("dd")
	h.waitKeysDone()
	releaseSteps(t)
	h.waitReplayStopped(t)
	h.keys(".")
	h.settle()
	if a, b, c := h.bufferText("a.txt"), h.bufferText("b.txt"), h.bufferText("c.txt"); a != "a1\na2" || b != "b2" || c != "c1\nc2" {
		t.Errorf("a.txt = %q, b.txt = %q, c.txt = %q（変わるのは b.txt だけのはず）", a, b, c)
	}
}

// 部品のキーの待ちを <C-c> で止めたときも、共有する値は止めたときのものに戻る。再生ではない直前の変更は、別の client の dd でなく、
// 止めた再生の x である（. だけのマクロ @d が繰り返す。FR-57）。
//
// req: FR-19, FR-57, FR-58
func TestReplayInterruptKeepsSharedState(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "abc\nabc\n", "b.txt": "b1\nb2\n"})
	h := start(t, Config{WorkDir: dir, Extensions: []exthost.Spec{fakeStepsSpec(t)}, ReplayTimeout: 30 * time.Second}, "a.txt")
	b := h.attach(ClientInfo{ID: 2, Files: []string{filepath.Join(dir, "b.txt")}})
	h.keys(":steps.arm hold<CR>")
	h.settle()
	h.setMacro("x:steps.do popup=list\rzt\x1b.")
	h.e.do(func() { h.cur().state.Registers().Set('d', command.Register{Text: "."}) })
	h.keys("@a")
	h.waitHeldReplay(0, "steps.key", "")
	b.keys("dd")
	h.waitKeysDone()
	h.keys("<C-c>")
	h.waitReplayStopped(t)
	h.keys("<Esc>@d")
	h.settle()
	if a, b := h.bufferText("a.txt"), h.bufferText("b.txt"); a != "c\nabc" || b != "b2" {
		t.Errorf("a.txt = %q, b.txt = %q, want %q, %q（message %q）", a, b, "c\nabc", "b2", h.message())
	}
	releaseSteps(t)
}
