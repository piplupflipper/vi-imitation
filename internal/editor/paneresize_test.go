package editor

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// resizeCalls は、Config.ResizePanes の偽物の呼び出しの記録である（#736）。
type resizeCalls struct {
	mu    sync.Mutex
	calls [][]PaneResize
	// fail が nil でなければ、呼び出しはこの誤りを返す。
	fail error
}

func (r *resizeCalls) config(cfg *Config) {
	cfg.ResizePanes = func(panes []PaneResize) ([]int, error) {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.calls = append(r.calls, slices.Clone(panes))
		if r.fail != nil {
			return nil, r.fail
		}
		cells := make([]int, len(panes))
		for i := range cells {
			cells[i] = 10 * (i + 1)
		}
		return cells, nil
	}
}

func (r *resizeCalls) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.calls)
}

func (r *resizeCalls) last() []PaneResize {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.calls) == 0 {
		return nil
	}
	return r.calls[len(r.calls)-1]
}

// 拡張機能が pane/resize で、pane/open で開いた部品（木）と、バッファ（版とファイル）を左から並べて渡すと、Config.ResizePanes に
// 部品のペイン（部品の client の Hello の Pane）と、バッファをタブに持つ client のペインを、幅の指定と一緒に同じ順で渡し、
// 戻った桁数を応答する（#736）。
// 知らない部品、どの client のタブでもないバッファ、同じペインを 2 回指したものは、Config.ResizePanes を呼ばずに Invalid params で断る。
// Config.ResizePanes が ErrResizeUnsupported を返せば ext.ErrorCodePaneUnsupported（-32002）、ErrResizeLayout を返せば
// Invalid params（-32602）、ほかの誤りは内部の誤り（-32603）で断る。
//
// req: FR-451
func TestPaneResize(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "one\n", "b.txt": "two\n", "c.txt": "three\n"})
	var calls muxCalls
	var resizes resizeCalls
	cfg := Config{WorkDir: dir, Extensions: fakeSpecs(t)}
	calls.config(&cfg)
	resizes.config(&cfg)
	h := start(t, cfg, "a.txt")
	var version, file, other ext.BufferID
	h.e.do(func() {
		h.e.clients[0].info = ClientInfo{ID: 1, Pane: "%1", WorkDir: dir}
		version = h.e.clients[0].tabs[0].id
	})
	peer := h.attach(ClientInfo{ID: 2, Pane: "%9", WorkDir: dir, Files: []string{filepath.Join(dir, "b.txt"), filepath.Join(dir, "c.txt")}})
	h.e.do(func() {
		tabs := h.clientOf(peer.term).tabs
		file, other = tabs[0].id, tabs[1].id
	})

	peer.keys(fmt.Sprintf(":fake.pane at %d left tree<CR>", version))
	h.eventually("OpenPane", func() bool { _, ok := calls.last(true); return ok })
	call, _ := calls.last(true)
	h.waitPaneOpened(call.view)

	// 部品の client がまだ繋いでいないペインは指せない。
	peer.keys(fmt.Sprintf(":fake.resize v%d:p30 b%d b%d<CR>", call.view, version, file))
	h.waitResizeError(-32602, fmt.Sprintf("the pane client of view %d has not connected yet", call.view))

	h.attachComponent(call.view, true)
	peer.keys(fmt.Sprintf(":fake.resize v%d:p30 b%d b%d:c40<CR>", call.view, version, file))
	h.waitShown("resize cells=[10 20 30] code=0 err=<nil>")
	want := []PaneResize{{Pane: fmt.Sprintf("%%p%d", call.view), Percent: 30}, {Pane: "%1"}, {Pane: "%9", Cells: 40}}
	if got := resizes.last(); !slices.Equal(got, want) {
		t.Errorf("ResizePanes = %+v, want %+v", got, want)
	}

	n := resizes.count()
	peer.keys(fmt.Sprintf(":fake.resize v999 b%d<CR>", file))
	h.waitResizeError(-32602, "view 999 is not open")
	peer.keys(fmt.Sprintf(":fake.resize b999 b%d<CR>", file))
	h.waitResizeError(-32602, "buffer 999 is not a tab of any client")
	peer.keys(fmt.Sprintf(":fake.resize b%d b%d<CR>", file, other))
	h.waitResizeError(-32602, "panes[0] and panes[1] are the same pane")
	if got := resizes.count(); got != n {
		t.Errorf("断った pane/resize で ResizePanes を呼んだ（%d → %d）", n, got)
	}

	for _, tc := range []struct {
		fail error
		code int64
	}{
		{fmt.Errorf("x1: %w", ErrResizeUnsupported), -32002},
		{fmt.Errorf("x2: %w", ErrResizeLayout), -32602},
		{errors.New("x3: tmux failed"), -32603},
	} {
		resizes.mu.Lock()
		resizes.fail = tc.fail
		resizes.mu.Unlock()
		peer.keys(fmt.Sprintf(":fake.resize b%d b%d<CR>", version, file))
		h.waitResizeError(tc.code, tc.fail.Error())
	}
}

// waitResizeError は、fake.resize が、code の誤りの応答で、誤りの文に substr を含む結果を出すまで待つ。
func (h *harness) waitResizeError(code int64, substr string) {
	h.t.Helper()
	prefix := fmt.Sprintf("resize cells=[] code=%d err=", code)
	h.eventually(prefix+substr, func() bool {
		return slices.ContainsFunc(h.e.msgHistory, func(m ui.Message) bool {
			return strings.HasPrefix(m.Text, prefix) && strings.Contains(m.Text, substr)
		})
	})
}

// Config.ResizePanes が戻らない（herdr app の mod が境目を動かしている）間も、イベントループは止まらず、キーを処理して画面を描く
// （#736。PR #743 のレビューの推奨 4）。Config.ResizePanes が戻ったら応答する。
//
// req: FR-451
func TestPaneResizeDoesNotBlock(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "one\n", "b.txt": "two\n"})
	release := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	// 落ちたときも、止まった偽物を戻してから後片付けする。
	t.Cleanup(unblock)
	called := make(chan struct{}, 1)
	cfg := Config{WorkDir: dir, Extensions: fakeSpecs(t)}
	cfg.ResizePanes = func([]PaneResize) ([]int, error) {
		called <- struct{}{}
		<-release
		return []int{30, 30}, nil
	}
	h := start(t, cfg, "a.txt")
	var a, b ext.BufferID
	h.e.do(func() {
		h.e.clients[0].info = ClientInfo{ID: 1, Pane: "%1", WorkDir: dir}
		a = h.e.clients[0].tabs[0].id
	})
	peer := h.attach(ClientInfo{ID: 2, Pane: "%9", WorkDir: dir, Files: []string{filepath.Join(dir, "b.txt")}})
	h.e.do(func() { b = h.clientOf(peer.term).tabs[0].id })
	peer.keys(fmt.Sprintf(":fake.resize b%d b%d<CR>", a, b))
	select {
	case <-called:
	case <-time.After(time.Minute):
		t.Fatal("ResizePanes が呼ばれない")
	}
	// ResizePanes が戻らない間に打ったキーが、編集されて画面に出る。
	peer.keys("Iwhile resizing <Esc>")
	// イベントループを通さずに画面を見る（止まっていたら、待ちきれずに落ちる）。
	h.eventuallyOff("ResizePanes の間の編集", func() bool { return strings.Contains(peer.term.screen(), "while resizing two") })
	unblock()
	h.waitShown("resize cells=[30 30] code=0 err=<nil>")
}

// 端末多重化ソフトの外（どの client もペインを知らせていない）と、Config.ResizePanes が無いときは、pane/resize を
// ext.ErrorCodePaneUnsupported（-32002）で断る（#736）。
//
// req: FR-451
func TestPaneResizeUnsupported(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "one\n", "b.txt": "two\n"})
	for _, withFunc := range []bool{true, false} {
		var resizes resizeCalls
		cfg := Config{WorkDir: dir, Extensions: fakeSpecs(t)}
		if withFunc {
			resizes.config(&cfg)
		}
		h := start(t, cfg, "a.txt")
		var a, b ext.BufferID
		h.e.do(func() { a = h.e.clients[0].tabs[0].id })
		peer := h.attach(ClientInfo{ID: 2, WorkDir: dir, Files: []string{filepath.Join(dir, "b.txt")}})
		h.e.do(func() { b = h.clientOf(peer.term).tabs[0].id })
		peer.keys(fmt.Sprintf(":fake.resize b%d b%d<CR>", a, b))
		h.eventually("断った応答", func() bool { return h.shownPrefix("resize cells=[] code=-32002 ") })
		if resizes.count() != 0 {
			t.Errorf("withFunc=%v: 端末多重化ソフトの外で ResizePanes を呼んだ", withFunc)
		}
	}
}
