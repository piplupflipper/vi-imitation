package editor

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
)

// replayFilerDir は、ファイラの再生のテストのディレクトリを作る。loop は自分を指すリンクで、選んでも開けない。
func replayFilerDir(t *testing.T) string {
	t.Helper()
	dir := writeFiles(t, map[string]string{"a.txt": "one\ntwo\n", "z.txt": "zed\n", "sub/b.txt": "b\n"})
	if err := os.Symlink("loop", filepath.Join(dir, "loop")); err != nil {
		t.Fatal(err)
	}
	return dir
}

// 再生中にファイラの木で項目を選んだら、拡張機能がファイルを開き終えるまで、続くキーを待たせる。待たないと、続く x が、
// 開く前のタブの本文を消す。<CR> と、action が select のキー（l）のどちらでも待つ。
// ディレクトリの開閉と、開けないファイル（自分を指すリンク）では、再生が止まったままにならず、記録のときと同じ先で続く。
//
// req: FR-19, FR-105
func TestFilerSelectReplayPopup(t *testing.T) {
	spec := buildStdExt(t, "vi-imitation-ext-filer")
	for _, tt := range []struct {
		name, macro, file, a, z string
	}{
		{"ファイルを <CR> で選ぶ", " e/z\\.t\r\rx", "z.txt", "one\ntwo", "ed"},
		{"ファイルを l で選ぶ", " e/z\\.t\rlx", "z.txt", "one\ntwo", "ed"},
		{"ディレクトリを開閉する", " e/sub\r\r\x1bx", "a.txt", "ne\ntwo", ""},
		{"開けないファイルを選ぶ", " e/loop\r\rx", "a.txt", "ne\ntwo", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := replayFilerDir(t)
			h := start(t, Config{WorkDir: dir, Extensions: []exthost.Spec{spec}, Options: noIcons, ReplayTimeout: 30 * time.Second}, filepath.Join(dir, "a.txt"))
			h.setMacro(tt.macro)
			h.keys("@a")
			h.waitReplayStopped(t)
			h.e.do(func() {
				if got := h.cur().path; got != filepath.Join(dir, tt.file) {
					t.Errorf("カーソルのあるファイル = %q, want %s", got, tt.file)
				}
				if h.floatInLoop() != nil {
					t.Error("ポップアップが開いたまま残った")
				}
			})
			if got := h.bufferText("a.txt"); got != tt.a {
				t.Errorf("a.txt = %q, want %q（message %q）", got, tt.a, h.message())
			}
			if tt.z != "" {
				if got := h.bufferText("z.txt"); got != tt.z {
					t.Errorf("z.txt = %q, want %q（message %q）", got, tt.z, h.message())
				}
			}
		})
	}
}

// ファイラの選択の待ちを挟む再帰のマクロは、待ちを挟まない再帰と同じく入れ子の上限（maxPlayDepth）で止まり、<C-c> でも止まる。
//
// req: FR-05, FR-19, FR-105
func TestFilerSelectRecursiveMacroStops(t *testing.T) {
	spec := buildStdExt(t, "vi-imitation-ext-filer")
	dir := replayFilerDir(t)
	h := start(t, Config{WorkDir: dir, Extensions: []exthost.Spec{spec}, Options: noIcons, ReplayTimeout: 30 * time.Second}, filepath.Join(dir, "a.txt"))
	h.setMacro(" e/z\\.t\r\r@a")
	seq := func() (n uint64) {
		h.e.do(func() { n = h.e.floatSeq })
		return n
	}
	before := seq()
	h.keys("@a")
	h.waitReplayStopped(t)
	after := seq()
	if n := after - before; n < 90 || n > 101 {
		t.Errorf("上限: ファイラを %d 回開いた（約 100 回で止まるはず）", n)
	}
	h.keys("@a")
	h.eventually("再生の待ち", func() bool { return h.e.replayPending() })
	h.keys("<C-c>")
	h.waitReplayStopped(t)
	if n := seq() - after; n >= 90 {
		t.Errorf("<C-c>: ファイラを %d 回開いた（中断で止まらなかった）", n)
	}
}

// 分割したペイン（別の client）の木で再生したときは、選んだファイルを開いてフォーカスが元の client へ戻ったら、続きを元の client のタブで、
// 開けずにフォーカスがペインに残ったら、続きをペインで再生する。記録のときに、続けて打ったキーを受けた先と同じである。
//
// req: FR-19, FR-105, FR-115
func TestFilerSelectReplayPane(t *testing.T) {
	spec := buildStdExt(t, "vi-imitation-ext-filer")
	dir := replayFilerDir(t)
	p := func(rel string) string { return filepath.Join(dir, rel) }
	var calls muxCalls
	cfg := Config{WorkDir: dir, Extensions: []exthost.Spec{spec}, Options: noIcons, ReplayTimeout: 30 * time.Second}
	calls.config(&cfg)
	var mu sync.Mutex
	focused := 0
	cfg.FocusPane = func(string, string) error {
		mu.Lock()
		defer mu.Unlock()
		focused++
		return nil
	}
	cfg.PaneFocused = func(string) (bool, error) { return true, nil }
	h := start(t, cfg)
	h.e.do(func() { h.e.paneFocus = time.Hour })
	peer := h.attach(ClientInfo{ID: 2, Pane: "%9", Files: []string{p("a.txt")}})
	peer.keys(" E")
	h.eventually("OpenPane", func() bool { _, ok := calls.last(true); return ok })
	call, _ := calls.last(true)
	comp := h.attachComponent(call.view, true)
	comp.waitScreen("a.txt") // 偽の端末は 6 行なので、z.txt は窓の外にある

	// loop は開けないので、続く /z\.t はペインの木で働き、z.txt を選んだ後の x は元の client のタブで働く。
	h.setMacro("/loop\r\r/z\\.t\r\rx")
	comp.keys("@a")
	h.waitReplayStopped(t)
	h.e.do(func() {
		v := h.e.viewOf(h.clientOf(peer.term))
		if v.cur.path != p("z.txt") {
			t.Errorf("元の client のタブ = %q, want z.txt", v.cur.path)
		}
		if len(v.panes) != 1 {
			t.Errorf("ペインの数 = %d, want 1", len(v.panes))
		} else if _, item := filerTree(v.panes[0]); item != p("z.txt") {
			t.Errorf("ペインの木のカーソル = %q, want z.txt", item)
		}
	})
	if got := h.bufferText("z.txt"); got != "ed" {
		t.Errorf("z.txt = %q, want %q（message %q）", got, "ed", h.message())
	}
	if got := h.bufferText("a.txt"); got != "one\ntwo" {
		t.Errorf("a.txt = %q（変わらないはず）", got)
	}
	h.eventually("フォーカスの移動", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return focused == 1
	})
}

// 応答を待つ間にペインが閉じ、ファイルも開かなかったら、再生を止めて知らせる。続くキーを元のタブで働かせると、ペインへのつもりの x が
// 本文を消す（PR #1100 のレビューの必須 2）。選択（view/selectSync）と Sync のキー（view/keySync）のどちらの待ちでも同じである。
//
// req: FR-19, FR-105, FR-115
func TestPaneClosedDuringReplayWait(t *testing.T) {
	// 選んだ late は、自分を指すリンクを開こうとして失敗する。どちらの項目も、テストがファイルを作るまで応答しない。
	opened := fakeOpenedPath(os.Getpid())
	if err := os.Symlink(filepath.Base(opened), opened); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(opened) })
	for _, tt := range []struct{ name, kind, item, macro string }{
		{"選択", "files", "late", "G\rx"}, {"Sync のキー", "tree", "lazy", "/lazy\rzyx"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			release := fakeReleasePath(os.Getpid(), tt.item)
			t.Cleanup(func() { _ = os.Remove(release) })
			dir := writeFiles(t, map[string]string{"a.txt": "one\n"})
			var calls muxCalls
			cfg := Config{WorkDir: dir, Extensions: fakeSpecs(t), ReplayTimeout: 30 * time.Second}
			calls.config(&cfg)
			h := start(t, cfg)
			a := h.attach(ClientInfo{ID: 2, Pane: "%9", Files: []string{filepath.Join(dir, "a.txt")}})
			a.keys(":fake.pane " + tt.kind + "<CR>")
			h.eventually("OpenPane", func() bool { _, ok := calls.last(true); return ok })
			call, _ := calls.last(true)
			comp := h.attachComponent(call.view, true)
			comp.waitScreen(tt.item)
			h.setMacro(tt.macro)
			comp.keys("@a")
			h.eventually("応答の待ち", func() bool { return h.e.replayPending() })
			// 端末多重化ソフトでペインを閉じて、部品の client が終わる。
			h.e.do(func() {
				c := h.clientOf(a.term)
				h.e.componentGone(c, c.replay.float.remote)
			})
			if err := os.WriteFile(release, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			h.waitReplayStopped(t)
			if got := h.bufferText("a.txt"); got != "one" {
				t.Errorf("a.txt = %q（変わらないはず）", got)
			}
			// 履歴に積むのは描くときなので、待つ。
			h.eventually("止めた知らせ", func() bool {
				return h.shownPrefix("拡張機能 fake の処理を待つ間にペインが閉じたので、再生を止めました")
			})
		})
	}
}

// 拡張機能が選んだ項目に応答しなければ、再生の期限（Config.ReplayTimeout）か <C-c> で再生を止め、続くキーを働かせない。
//
// req: FR-19, FR-105
func TestListSelectReplayNoAnswer(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "one\ntwo\n"})
	h := start(t, Config{WorkDir: dir, Extensions: fakeSpecs(t), ReplayTimeout: time.Second}, "a.txt")
	t.Cleanup(func() { _ = os.Remove(fakeReleasePath(os.Getpid(), "late")) })
	h.keys(":fake.popup files<CR>")
	h.eventually("一覧", func() bool { f := h.floatInLoop(); return f != nil && f.kind == floatList })
	// late は、テストがファイルを作るまで応答しない。再生が続けば、<Esc> で一覧を閉じ、x で本文を消す。
	h.setMacro("G\r\x1bx")
	open := func(what string) {
		t.Helper()
		h.e.do(func() {
			if h.floatInLoop() == nil {
				t.Errorf("%s: 続きの <Esc> が働いて、一覧が閉じた", what)
			}
		})
		if got := h.bufferText("a.txt"); got != "one\ntwo" {
			t.Errorf("%s: a.txt = %q（変わらないはず）", what, got)
		}
	}
	h.keys("@a")
	h.waitReplayStopped(t)
	h.e.do(func() {
		if !h.shownPrefix("再生の途中で拡張機能 fake の view/selectSync の結果を 1s 待ったので、再生を止めました") {
			t.Errorf("期限で止めた知らせが無い")
		}
	})
	open("期限")

	h.e.do(func() { h.e.cfg.ReplayTimeout = time.Minute })
	h.keys("@a")
	// fake が 2 回目の選択を受けた知らせを待つ。待たないと、<C-c> の後に届いて「中断しました」を上書きしうる。
	h.eventually("応答の待ち", func() bool {
		n := 0
		for _, m := range h.e.msgHistory {
			if strings.HasSuffix(m.Text, "item=late key=") {
				n++
			}
		}
		return h.e.replayPending() && n == 2
	})
	h.keys("<C-c>")
	h.waitReplayStopped(t)
	if msg := h.message(); msg != "中断しました" {
		t.Errorf("<C-c> の後: message = %q", msg)
	}
	open("<C-c>")
}

// Wait の pane/open の応答を返す前の部品（拡張機能は部品の ID をまだ知らない）では、再生中の選択でも view/select を溜め、待たずに続ける。
//
// req: FR-19, FR-392
func TestListSelectReplayBeforeOpenReply(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "one\ntwo\n"})
	h := start(t, Config{WorkDir: dir, Extensions: fakeSpecs(t), ReplayTimeout: 30 * time.Second}, "a.txt")
	h.keys(":fake.popup list<CR>")
	h.eventually("一覧", func() bool { f := h.floatInLoop(); return f != nil && f.kind == floatList })
	h.e.do(func() { h.floatInLoop().replyPending = true })
	h.setMacro("\rj")
	h.keys("gg@a")
	h.settle()
	h.e.do(func() {
		f := h.floatInLoop()
		if len(f.held) != 1 || f.held[0].method != ext.MethodViewSelect {
			t.Errorf("溜めた知らせ = %+v, want view/select 1 つ", f.held)
		}
		if line := f.bs.state.Cursor().Line; line != 1 {
			t.Errorf("続きの j の後の行 = %d, want 2", line+1)
		}
	})
}

// 分割したペインで再生した Sync のキー（view/keySync）でも、応答の前の editor/open が LeavePane でフォーカスを元の client へ戻したら、
// 続きを元の client のタブで再生する。
//
// req: FR-19, FR-413
func TestPaneKeyReplayLeavesPane(t *testing.T) {
	var calls muxCalls
	cfg := Config{Extensions: fakeSpecs(t), ReplayTimeout: 30 * time.Second}
	opened := fakeOpenedPath(os.Getpid())
	if err := os.WriteFile(opened, []byte("abc\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(opened) })
	calls.config(&cfg)
	cfg.FocusPane = func(string, string) error { return nil }
	cfg.PaneFocused = func(string) (bool, error) { return true, nil }
	h := start(t, cfg)
	h.e.do(func() { h.e.paneFocus = time.Hour })
	a := h.attach(ClientInfo{ID: 2, Pane: "%9"})
	a.keys(":fake.pane files<CR>")
	h.eventually("OpenPane", func() bool { _, ok := calls.last(true); return ok })
	call, _ := calls.last(true)
	comp := h.attachComponent(call.view, true)
	comp.waitScreen("opened.txt")

	h.setMacro("zlx")
	comp.keys("gg@a")
	h.waitReplayStopped(t)
	if got := h.bufferText(filepath.Base(opened)); got != "bc" {
		t.Errorf("開いたファイル = %q, want %q（message %q）", got, "bc", h.message())
	}
}
