package editor

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
)

// この節は、期限 0 の問い合わせ（FR-18）と、再生を止める待ち（FR-19、FR-81）の間に、別の client か別のバッファで打ったキーが、
// エディタ全体に 1 つの値を替えたときの、止めていた処理と、その後に打つキーの結果を確かめる（#1256）。
// 拡張機能は、replayclose_test.go の fakeSteps である。以下の A と B は、別のファイルを開いた 2 つの編集の client である。

// startDeferred は、期限 0 の設定で、a.txt（中身は a）を開いた A と、b.txt（中身は b）を開いた B を始める。
func startDeferred(t *testing.T, a, b string) (*harness, *peer) {
	t.Helper()
	dir := writeFiles(t, map[string]string{"a.txt": a + "\n", "b.txt": b + "\n", "c.txt": "c1c1\n"})
	h := start(t, Config{WorkDir: dir, Extensions: []exthost.Spec{fakeStepsSpec(t)}, SyncTimeout: durationPtr(0)}, "a.txt")
	return h, h.attach(ClientInfo{ID: 2, Files: []string{filepath.Join(dir, "b.txt")}})
}

// releaseDeferred は、fakeSteps の iz に答えさせ、保留した操作を適用するまで待つ。
func (h *harness) releaseDeferred() {
	h.t.Helper()
	releaseSteps(h.t)
	h.eventually("保留した操作の適用", func() bool { return h.e.deferred == nil })
}

// 期限 0 の結果が、別の client がキーを打った後に届いても、問い合わせた client がそのバッファに居れば、
// 消した文字列はレジスターの履歴に残り、どちらの client の p でも貼れる。クリップボードへも送る。
//
// req: FR-18, FR-51, FR-56, FR-58
func TestDeferredAfterOtherClientKeepsRegister(t *testing.T) {
	h, b := startDeferred(t, "aaa", "bbb")
	h.keys("diz")
	h.settle()
	b.keys("yy")
	h.settle()
	h.releaseDeferred()
	if got := h.term.clipboard(); len(got) != 1 || got[0] != "aaa" {
		t.Errorf("A の端末のクリップボード = %q, want %q", got, "aaa")
	}
	h.keys("p")
	h.settle()
	b.keys("P")
	h.settle()
	if a, b := h.bufferText("a.txt"), h.bufferText("b.txt"); a != "aaa" || b != "aaabbb" {
		t.Errorf("p の後の a.txt = %q、P の後の b.txt = %q, want %q, %q", a, b, "aaa", "aaabbb")
	}
}

// 期限 0 で保留した、直前に入力した囲みで囲む操作（saizI）は、結果を待つ間に別の囲みを入力しても、打った時点の囲みで囲む。
// 結果が届いた後の I は、後から入力した囲みである。
//
// req: FR-18, FR-58, FR-488
func TestDeferredKeepsLastSurround(t *testing.T) {
	for _, tt := range []struct {
		name string
		// during は、結果を待つ間に別の囲み（[ と ]）を入力する。
		during func(h *harness, b *peer)
		// file と after は、結果が届いた後に A で saiwI を打つファイルと、打った後の中身である。
		file, after string
	}{
		{"別の client が入力する", func(_ *harness, b *peer) { b.keys("saiwi[<CR>]<CR>") }, "a.txt", "<[a1a1]>"},
		{"同じ client が別のバッファで入力する", func(h *harness, _ *peer) { h.keys(":e c.txt<CR>saiwi[<CR>]<CR>") }, "c.txt", "[[c1c1]]"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h, b := startDeferred(t, "a1a1", "b1b1")
			h.keys("saiwi<lt><CR>><CR>u")
			h.settle()
			if got := h.bufferText("a.txt"); got != "a1a1" {
				t.Fatalf("u の後の a.txt = %q", got)
			}
			h.keys("saizI")
			h.settle()
			tt.during(h, b)
			h.settle()
			h.releaseDeferred()
			if got, want := h.bufferText("a.txt"), "<a1a1>"; got != want {
				t.Errorf("a.txt = %q, want %q（message %q）", got, want, h.message())
			}
			h.keys("0lsaiwI")
			h.settle()
			if got := h.bufferText(tt.file); got != tt.after {
				t.Errorf("続く saiwI の後の %s = %q, want %q（message %q）", tt.file, got, tt.after, h.message())
			}
		})
	}
}

// 期限 0 の結果を待つ間に、別の client が変更でないキーだけを打ったら、結果が届いた後の . は、どちらの client でも保留した操作を繰り返す。
// 別の client が決めた直前の f は、その client の値のままである。
//
// req: FR-06, FR-18, FR-58
func TestDeferredDotAfterOtherClientMotion(t *testing.T) {
	h, b := startDeferred(t, "1a1\n2a2", "1c1\n2c2")
	h.keys("fadiz")
	h.settle()
	b.keys("fc")
	h.settle()
	h.releaseDeferred()
	h.keys("u.") // . は、期限 0 の設定でも結果を待つ（FR-19）
	h.waitHeldReplay(0, "steps.line", "")
	releaseSteps(t)
	h.settle()
	if got := h.bufferText("a.txt"); got != "\n2a2" {
		t.Errorf("A の u と . の後の a.txt = %q, want %q（diz を繰り返す）", got, "\n2a2")
	}
	b.keys(".")
	h.waitHeldReplay(1, "steps.line", "")
	releaseSteps(t)
	h.settle()
	if got := h.bufferText("b.txt"); got != "\n2c2" {
		t.Errorf("B の . の後の b.txt = %q, want %q（diz を繰り返す）", got, "\n2c2")
	}
	b.keys("j0;x")
	h.settle()
	h.keys("j.")
	h.settle()
	if a, b := h.bufferText("a.txt"), h.bufferText("b.txt"); a != "\na2" || b != "\n22" {
		t.Errorf("a.txt = %q, b.txt = %q, want %q, %q（; は fc、A の . は B の x を繰り返す）", a, b, "\na2", "\n22")
	}
}

// 期限 0 の結果を待つ間に別の client が変更したら、結果が届いた後の . は、どちらの client でも、その変更を繰り返す。
// 保留した操作は、後から適用されても、別の client の . の対象にならない。
//
// req: FR-06, FR-18
func TestDeferredKeepsOtherClientDot(t *testing.T) {
	h, b := startDeferred(t, "1a1\n2a2", "1c1")
	h.keys("diz")
	h.settle()
	b.keys("x")
	h.settle()
	h.releaseDeferred()
	if got := h.bufferText("a.txt"); got != "\n2a2" {
		t.Errorf("適用した後の a.txt = %q, want %q", got, "\n2a2")
	}
	b.keys(".")
	h.settle()
	if got := h.bufferText("b.txt"); got != "1" {
		t.Errorf("B の . の後の b.txt = %q, want %q（x を繰り返す）", got, "1")
	}
	h.keys("j.")
	h.settle()
	if got := h.bufferText("a.txt"); got != "\na2" {
		t.Errorf("A の . の後の a.txt = %q, want %q（x を繰り返す）", got, "\na2")
	}
}

// マクロの再生が外部のコマンドを待つ間に、B がキーを打ち、A のタブが替わって再生が止まっても、
// その後のキーは、B が決めた値（. の対象、直前の f、直前の検索）を使う。止めた再生の値は混ざらない。
//
// req: FR-58, FR-81
func TestShellMovedKeepsOtherClientValues(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	const wait = ":.!touch started; while [ ! -e go ]; do sleep 0.01; done; echo OUT\rj"
	for _, tt := range []struct {
		name, macro, during string
		keys                string // 止まった後に打つキー
		byB                 bool   // keys を B で打つ
		b, c                string // 打った後の、B の b.txt と、A が移った先の c.txt
	}{
		{name: "B の .", macro: "x" + wait, during: "dd", keys: ".", byB: true, b: "b3", c: "xaxbx\n3\n3"},
		{name: "A の ;", macro: "fa" + wait, during: "fb", keys: "0;x", b: "b1\nb2\nb3", c: "xaxx\n3\n3"},
		{name: "A の n", macro: "/a\r" + wait, during: "?3<CR>", keys: "ggnx", b: "b1\nb2\nb3", c: "xaxbx\n3\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := writeFiles(t, map[string]string{"a.txt": "abca\nabca\n", "b.txt": "b1\nb2\nb3\n", "c.txt": "xaxbx\n3\n3\n"})
			h := start(t, Config{WorkDir: dir}, "c.txt", "a.txt")
			h.setMacro(tt.macro)
			b := h.attach(ClientInfo{ID: 2, Files: []string{filepath.Join(dir, "b.txt")}})
			h.keys("@a")
			waitFile(t, filepath.Join(dir, "started"))
			b.keys(tt.during)
			h.waitKeysDone()
			h.moveTab("c.txt")
			if err := os.WriteFile(filepath.Join(dir, "go"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			h.waitShell()
			if tt.byB {
				b.keys(tt.keys)
			} else {
				h.keys(tt.keys)
			}
			h.waitShell()
			if b, c := h.bufferText("b.txt"), h.bufferText("c.txt"); b != tt.b || c != tt.c {
				t.Errorf("b.txt = %q, c.txt = %q, want %q, %q", b, c, tt.b, tt.c)
			}
		})
	}
}

// moveTab は、最初の client の画面で、カーソルのあるタブを、開いている name へ替える。
func (h *harness) moveTab(name string) {
	h.t.Helper()
	h.e.do(func() {
		h.e.withView(h.clients()[0], func(e session) {
			for _, bs := range e.bufs {
				if filepath.Base(bs.path) == name {
					e.enter(bs.view)
				}
			}
		})
	})
	h.e.do(func() {}) // 替わったことを記録する、次の周回を待つ（noteWaits）
}

// マクロの再生の待ちの間にタブが替わって再生が止まった後の . は、どちらの待ちでも、マクロの全体（@a）を繰り返す（#1230）。
// . の対象は、止まった後にレジスター a を ~ に置き換えて見分ける。
//
// req: FR-19, FR-57, FR-81
func TestReplayMovedDot(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	for _, tt := range []struct {
		name, macro string
		shell       bool
	}{
		{"外部のコマンドの待ち", "x:.!touch started; while [ ! -e go ]; do sleep 0.01; done; echo OUT\rj", true},
		{"拡張機能の応答の待ち", "x rj", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := writeFiles(t, map[string]string{"a.txt": "abc\nabc\n", "c.txt": "cdef\n"})
			h := start(t, Config{WorkDir: dir, Extensions: []exthost.Spec{fakeStepsSpec(t)}, ReplayTimeout: 30 * time.Second}, "c.txt", "a.txt")
			h.keys(":steps.arm hold<CR>")
			h.settle()
			h.setMacro(tt.macro)
			h.keys("@a")
			if tt.shell {
				waitFile(t, filepath.Join(dir, "started"))
			} else {
				h.waitHeldReplay(0, "steps.run", "")
			}
			h.moveTab("c.txt")
			if tt.shell {
				if err := os.WriteFile(filepath.Join(dir, "go"), nil, 0o600); err != nil {
					t.Fatal(err)
				}
				h.waitShell()
			} else {
				releaseSteps(t)
				h.waitReplayStopped(t)
			}
			h.e.do(func() { h.cur().state.Registers().Set('a', command.Register{Text: "~"}) })
			h.keys(".")
			h.settle()
			if got, want := h.bufferText("c.txt"), "Cdef"; got != want {
				t.Errorf("c.txt = %q, want %q（message %q）", got, want, h.message())
			}
		})
	}
}
