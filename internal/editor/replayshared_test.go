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
// 結果を変えない。続きは、止めたときの値で続ける。再生が終わった後の、. だけのマクロ（@d）は、待つ間に始まった B の dd を繰り返す。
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
		// open は、ポップアップを開いてから応答を待たせるコマンドの後に、ポップアップを閉じる。待った後のキーは、ポップアップで始まり、元のタブに続く。
		open = ":steps.do popup=list hold\r\x1b"
		do   = "steps.do" // open が待つ操作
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
		{"キーの待ち、再生の後の、. だけのマクロ", "hold", zt, "x" + key, "dd", "@d", "abcabc\nabcabc", "<none>"},
		{"項目の選択の待ち、.", "hold", vs, "x" + sel + ".", "dd", "", "cabc\nabcabc\nabcabc", "<none>"},
		{"ポップアップを閉じるコマンドの待ち、.", "hold close", run, "x" + gone + ".", "dd", "", "cabc\nabcabc\nabcabc", "<none>"},
		{"別のファイルを開くコマンドの待ち、.", "open=c.txt hold", run, "x r.", "dd", "", "bcabc\nabcabc\nabcabc", "bcabc\nabcabc\nabcabc"},
		{"ポップアップを開くコマンドの待ち、.", "", do, "x" + open + ".", "dd", "", "cabc\nabcabc\nabcabc", "<none>"},
		{"ポップアップを開くコマンドの待ち、B のマクロの後の .", "", do, "x" + open + ".", "@b", "", "cabc\nabcabc\nabcabc", "<none>"},
		{"ポップアップを開くコマンドの待ち、@@", "", do, "@c" + open + "@@", "@b", "", "ABcabc\nabcabc\nabcabc", "<none>"},
		{"ポップアップを開くコマンドの待ち、;", "", do, "fb" + open + ";x", "fc", "", "abcac\nabcabc\nabcabc", "<none>"},
		{"ポップアップを開くコマンドの待ち、n", "", do, "/b\r" + open + "nx", "/c<CR>", "", "abcac\nabcabc\nabcabc", "<none>"},
		{"ポップアップの中で終わる再生の後の、. だけのマクロ", "", do, "x:steps.do popup=list hold\r", "dd", "<Esc>@d", "abcabc\nabcabc", "<none>"},
		{"待つ間に開いて閉じるコマンドの待ち、.", "", do, "x:steps.do popup=list close hold\r.", "dd", "", "cabc\nabcabc\nabcabc", "<none>"},
		{"ポップアップの中からポップアップを開くコマンドの待ち、.", "", do, "x:steps.do popup=list\r" + open + "\x1b.", "dd", "", "cabc\nabcabc\nabcabc", "<none>"},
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
			if tt.wait == do {
				// マクロの中の最後のポップアップが開く（close があれば閉じる）まで待つ。応答は、その後の hold で止まっている。
				closes := strings.Contains(tt.macro, "close")
				var n uint64
				for range strings.Count(tt.macro, "popup=") {
					n++
				}
				h.eventually("待つ間のポップアップ", func() bool {
					f := h.e.viewOf(h.clients()[0]).float
					return h.e.floatSeq == n && (f == nil) == closes && h.e.replayPending()
				})
			}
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

// 分割したペインの中で始めたコマンドの待ちでも、待つ間に別の client が始めた操作の値は、再生が終わった後に残る。
// 元のタブで打つ ; と、. だけのマクロは、再生の前の A の fb と x でなく、B の fc と dd を繰り返す。
//
// req: FR-19, FR-58
func TestReplayPaneWaitKeepsSharedState(t *testing.T) {
	const text = "abcabc\nabcabc\nabcabc"
	dir := writeFiles(t, map[string]string{"a.txt": text + "\n", "b.txt": text + "\n"})
	var calls muxCalls
	cfg := Config{WorkDir: dir, Extensions: []exthost.Spec{fakeStepsSpec(t)}, ReplayTimeout: 30 * time.Second}
	calls.config(&cfg)
	h := start(t, cfg)
	a := h.attach(ClientInfo{ID: 2, Pane: "%9", Files: []string{filepath.Join(dir, "a.txt")}})
	b := h.attach(ClientInfo{ID: 3, Files: []string{filepath.Join(dir, "b.txt")}})
	a.keys("fbx:steps.do pane=list<CR>")
	h.eventually("OpenPane", func() bool { _, ok := calls.last(true); return ok })
	call, _ := calls.last(true)
	comp := h.attachComponent(call.view, true)
	comp.waitScreen("first")
	h.e.do(func() {
		regs := h.e.shared.Registers()
		regs.Set('a', command.Register{Text: ":steps.do hold\r;"})
		regs.Set('d', command.Register{Text: "."})
	})
	comp.keys("0@a")
	h.waitHeldReplay(1, "steps.do", "")
	b.keys("fcdd")
	h.waitKeysDone()
	releaseSteps(t)
	h.waitReplayStopped(t)
	// ペインの 1 行目は first で、直前の f の b が無いので、; は失敗して動かない。B の f の c でも動かないので、値はタブの側で確かめる。
	a.keys("@d0;x")
	h.settle()
	if got, want := h.bufferText("a.txt"), "ababc\nabcabc"; got != want {
		t.Errorf("a.txt = %q, want %q（. は dd を繰り返し、; は c へ移る。message %q）", got, want, h.message())
	}
}

// 再生の待ちの間に、別の client がビジュアルモードの c の入力を始め、再生が終わった後に入力を終えても、その client の . は、
// c で選んだ 1 文字を置き換える。再生が戻す範囲の大きさ（Vjd の 2 行）は使わない（#1212 と #1209 の両方の変更が要る）。
//
// req: FR-06, FR-19, FR-58
func TestReplayWaitOtherClientVisualChange(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "abc\nabc\nabc\nabc\n", "b.txt": "abc\nabc\nabc\nabc\n"})
	h := start(t, Config{WorkDir: dir, Extensions: []exthost.Spec{fakeStepsSpec(t)}, ReplayTimeout: 30 * time.Second}, "a.txt")
	b := h.attach(ClientInfo{ID: 2, Files: []string{filepath.Join(dir, "b.txt")}})
	h.keys("Vjd:steps.arm hold<CR>")
	h.settle()
	h.setMacro("~:steps.do popup=list\rzt\x1b")
	h.keys("@a")
	h.waitHeldReplay(0, "steps.key", "")
	b.keys("vcX")
	h.waitKeysDone()
	releaseSteps(t)
	h.waitReplayStopped(t)
	b.keys("<Esc>j0.")
	h.settle()
	if got, want := h.bufferText("b.txt"), "Xbc\nXbc\nabc\nabc"; got != want {
		t.Errorf("b.txt = %q, want %q", got, want)
	}
}

// マクロを使わない . の繰り返しの待ちでも、待つ間に別のファイルへ移って再生が終わった後の . は、後から始めた操作を繰り返す。
// 待つ間に別の client が dd を打てば dd、ほかのキーだけなら、繰り返した操作（steps.run）である。2 回目の steps.run は、覚えた操作が
// 無いので何もしない。
//
// req: FR-19, FR-58
func TestReplayWaitKeepsRepeatedDot(t *testing.T) {
	for _, tt := range []struct{ other, b, c string }{
		{"dd", "b2", "c2"},
		{"j", "b1\nb2", "c1\nc2"},
	} {
		dir := writeFiles(t, map[string]string{"a.txt": "a1\na2\n", "b.txt": "b1\nb2\n", "c.txt": "c1\nc2\n"})
		opened := filepath.Join(dir, "c.txt")
		h := start(t, Config{WorkDir: dir, Extensions: []exthost.Spec{fakeStepsSpec(t)}, ReplayTimeout: 30 * time.Second}, "a.txt")
		b := h.attach(ClientInfo{ID: 2, Files: []string{filepath.Join(dir, "b.txt")}})
		h.keys("<Space>r:steps.arm open=" + opened + " hold<CR>")
		h.settle()
		h.keys(".")
		h.waitHeldReplay(0, "steps.run", opened)
		b.keys(tt.other)
		h.waitKeysDone()
		releaseSteps(t)
		h.waitReplayStopped(t)
		h.keys(".")
		h.settle()
		if a, b, c := h.bufferText("a.txt"), h.bufferText("b.txt"), h.bufferText("c.txt"); a != "a1\na2" || b != tt.b || c != tt.c {
			t.Errorf("%s: a.txt = %q, b.txt = %q, c.txt = %q, want %q, %q, %q", tt.other, a, b, c, "a1\na2", tt.b, tt.c)
		}
	}
}

// 部品のキーの待ちを <C-c> で止めたときも、共有する値は、後から始めた操作のものになる。再生ではない直前の変更は、止めた再生の x でなく、
// 待つ間に別の client が打った dd である（. だけのマクロ @d が繰り返す。FR-57）。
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
	if a, b := h.bufferText("a.txt"), h.bufferText("b.txt"); a != "abc" || b != "b2" {
		t.Errorf("a.txt = %q, b.txt = %q, want %q, %q（message %q）", a, b, "abc", "b2", h.message())
	}
	releaseSteps(t)
}
