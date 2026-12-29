package editor

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
)

// フォーカスの移る分割したペインを開くコマンドのテストである（windowpane.go。FR-531）。
// 端末多重化ソフトの代わりに、分割の終わりと、部品の client が繋ぐ時を、テストが決める。元の client の端末は peer、
// ペインの中の端末は compPeer である。

// splitMux は、分割を、テストが split を呼ぶまで終えない、偽の端末多重化ソフトである。
type splitMux struct {
	h     *harness
	peer  *peer
	c     *clientView
	ft    *fakeTimers
	views chan uint64
	done  chan error
	// events は、端末多重化ソフトが、中のペインへフォーカスの通知を送る設定かである。
	events atomic.Bool

	mu      sync.Mutex
	focused int
}

// startSplit は、拡張機能 specs を持つエディタを起動し、端末多重化ソフトの中で a.txt を開いた client を繋ぐ。
// 端末多重化ソフトは、events を真にしなければ、フォーカスの通知を送らない設定である。
func startSplit(t *testing.T, keymap map[string]map[string]string, specs ...exthost.Spec) *splitMux {
	t.Helper()
	m := &splitMux{views: make(chan uint64, 4), done: make(chan error, 4), ft: &fakeTimers{}}
	dir := writeFiles(t, map[string]string{"a.txt": opensText + "\n", "b.txt": "b\n", "c.txt": "c\n"})
	cfg := Config{WorkDir: dir, Extensions: specs, Options: noIcons, Keymap: keymap}
	cfg.OpenPane = func(_ string, view uint64, _ string, _ PaneOptions) error {
		m.views <- view
		return <-m.done
	}
	cfg.FocusPane = func(string, string) error {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.focused++
		return nil
	}
	cfg.PaneFocused = func(string) (bool, error) { return true, nil }
	cfg.PaneFocusEvents = m.events.Load
	m.h = start(t, cfg)
	t.Cleanup(func() { close(m.done) })
	m.h.e.do(func() { m.h.e.afterFunc, m.h.e.withdrawWindow = m.ft.after, time.Minute })
	m.peer = m.h.attach(ClientInfo{ID: 2, Pane: "%9", Files: []string{filepath.Join(dir, "a.txt")}})
	m.h.settle()
	_, m.c = m.h.clientPair(m.peer)
	return m
}

func startFilerSplit(t *testing.T, keymap map[string]map[string]string) *splitMux {
	t.Helper()
	return startSplit(t, keymap, buildStdExt(t, "vi-imitation-ext-filer"))
}

// view は、分割を頼まれるのを待ち、部品の ID を返す。
func (m *splitMux) view() uint64 {
	m.h.t.Helper()
	select {
	case v := <-m.views:
		return v
	case <-time.After(10 * time.Second):
		m.h.t.Fatal("分割を頼まれない")
	}
	return 0
}

// split は、分割を終え、部品の client を繋ぐ。
func (m *splitMux) split() *compPeer {
	m.h.t.Helper()
	view := m.view()
	m.done <- nil
	return m.h.attachComponent(view, true)
}

// tree は、開いている木のカーソルの行のファイルの名前を返す。木が無ければ空である。イベントループの goroutine で呼ぶ。
func (m *splitMux) tree() string {
	v := m.h.e.viewOf(m.c)
	f := v.float
	if len(v.panes) > 0 {
		f = v.panes[0]
	}
	if _, item := filerTree(f); item != "" {
		return filepath.Base(item)
	}
	return ""
}

// waitTree は、待ちが終わって残したキーが無くなり、木のカーソルが want に来るまで待つ。元のバッファが変わっていないことも確かめる。
func (m *splitMux) waitTree(want string) {
	m.h.t.Helper()
	m.h.eventually("木のカーソル "+want, func() bool {
		return m.c.windowWait == nil && m.h.e.keys.empty() && m.tree() == want
	})
	m.checkOrigin(0)
}

// checkOrigin は、元のバッファの本文が変わらず、カーソルが line 行目（0 から）にあり、打ちかけのキーが無いことを確かめる。
func (m *splitMux) checkOrigin(line int) {
	m.h.t.Helper()
	m.h.checkText()
	m.h.e.do(func() {
		for _, bs := range m.h.e.bufs {
			if filepath.Base(bs.path) == "a.txt" && (bs.state.Cursor().Line != line || bs.state.Pending()) {
				m.h.t.Errorf("元のカーソル = %d 行目、打ちかけ = %v, want %d 行目", bs.state.Cursor().Line, bs.state.Pending(), line)
			}
		}
	})
}

// waiting は、窓を待っていて、送ったキーが列に届くまで待つ。
func (m *splitMux) waiting() {
	m.h.t.Helper()
	m.h.eventually("待ち", func() bool { return m.c.windowWait != nil })
	m.h.arrived()
}

func (m *splitMux) focus(term *exitTerm, in bool) { term.in <- TermEvent{Focus: true, Focused: in} }

// 分割したペインを開くコマンドの直後に打ったキーは、部品の client が繋ぐまで残し、割り当ての右辺の続き、元の端末で打ったもの、
// ペインで打ったものの順に、木が受ける。<CR> で選ぶと、元の client のタブに開き、フォーカスを戻す。
//
// req: FR-531, FR-105
func TestOpensPaneHoldsKeys(t *testing.T) {
	m := startFilerSplit(t, map[string]map[string]string{"normal": {"<F2>": ":filer.pane<CR>j"}})
	m.peer.keys("<F2>j")
	m.waiting()
	view := m.view()
	m.peer.keys("dd")
	m.h.arrived()
	m.checkOrigin(0)
	m.done <- nil
	m.h.e.do(func() {
		if m.c.windowWait == nil {
			t.Error("部品の client が繋ぐ前に、待ちを終えた")
		}
	})
	comp := m.h.attachComponent(view, true)
	m.waitTree("c.txt")
	comp.keys("k<CR>")
	m.h.eventually("選んだファイル", func() bool { return filepath.Base(m.h.e.viewOf(m.c).cur.path) == "b.txt" })
	m.h.eventually("フォーカスの移動", func() bool { m.mu.Lock(); defer m.mu.Unlock(); return m.focused == 1 })
	m.checkOrigin(0)
}

// 残したキーの <CR> で選んでも、部品の client が繋いだ後なので、フォーカスを元の client へ戻す。
//
// req: FR-531, FR-105
func TestOpensPaneSelect(t *testing.T) {
	m := startFilerSplit(t, nil)
	m.peer.keys("<Space>Ejj<CR>")
	m.waiting()
	m.split()
	m.h.eventually("選んだファイル", func() bool { return filepath.Base(m.h.e.viewOf(m.c).cur.path) == "c.txt" })
	m.h.eventually("フォーカスの移動", func() bool { m.mu.Lock(); defer m.mu.Unlock(); return m.focused == 1 })
	m.checkOrigin(0)
}

// 元の端末がフォーカスの通知を送るなら、失った通知が届くまで待つ。分割の前に打ったキーが、部品の client の受けたキーより後に届いても、
// 打った順に木が受ける。通知が届かなければ、上限で終える。待つ間に、ペインで打った <Esc> は、待ちをやめない。
//
// 起動してからペインを移っていない client は、まだ通知を受けていない。端末多重化ソフトが通知を送る設定なら、同じく待つ。
//
// req: FR-531, FR-415
func TestOpensPaneFocusOrder(t *testing.T) {
	for _, tt := range []struct {
		name     string
		notified bool          // 通知を受けたことがあるか
		limit    time.Duration // 待ちを終える上限。0 なら、失った通知が届く
	}{
		{"通知が届く", true, 0},
		{"上限", true, paneFocusWait},
		{"窓を待つ上限が先", true, windowWaitTimeout},
		{"初めての通知が届く", false, 0},
		{"通知を受けずに上限", false, paneFocusWait},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := startFilerSplit(t, nil)
			m.events.Store(true)
			if tt.notified {
				m.focus(m.peer.term, true)
				m.h.eventually("フォーカス", func() bool { return m.c.focus.v.Load() == focusIn })
			}
			m.peer.keys("<Space>E")
			m.waiting()
			comp := m.split()
			comp.keys("<Esc>k")
			m.peer.keys("jj") // 分割の前に打ったキーが、遅れて届いた
			m.h.arrived()
			m.h.e.do(func() {
				if m.c.windowWait == nil {
					t.Fatal("フォーカスを失う前に、待ちを終えた")
				}
			})
			if tt.limit == 0 {
				m.focus(m.peer.term, false)
			} else {
				m.ft.fire(m.ft.last(t, tt.limit))
			}
			m.waitTree("b.txt") // jj の後に k
		})
	}
}

// フォーカスの通知を送らない端末と、部品の client が繋ぐ前にフォーカスを失った端末では、繋いだ時に待ちを終える。
//
// req: FR-531, FR-416
func TestOpensPaneNoFocusWait(t *testing.T) {
	for _, lost := range []bool{true, false} {
		m := startFilerSplit(t, nil)
		if lost {
			m.focus(m.peer.term, true)
		}
		m.peer.keys("<Space>Ej")
		if lost {
			m.focus(m.peer.term, false)
			m.h.eventually("フォーカス", func() bool { return m.c.focus.lost() })
		}
		m.waiting()
		m.split()
		m.waitTree("b.txt")
	}
}

// 分割に失敗したら、中央のポップアップに代わった時に、残したキーをポップアップに渡す。
//
// req: FR-531, FR-123
func TestOpensPaneFails(t *testing.T) {
	m := startFilerSplit(t, nil)
	m.peer.keys("<Space>Ejj")
	m.waiting()
	m.view()
	m.done <- errors.New("no space for new pane")
	m.waitTree("c.txt")
	m.h.e.do(func() {
		if f := m.h.e.viewOf(m.c).float; f == nil || !f.focused {
			t.Error("中央のポップアップに出ていない")
		}
	})
	m.peer.keys("k")
	m.waitTree("b.txt")
}

// 部品の client が繋ぐ前の <Esc> と <C-c> は、それまでのキーを捨て、開きかけのペインを閉じる。後のキーは元のタブで働く。
// 遅れて繋ごうとした部品の client は断る。もう一度打つと、新しい木を開く。
//
// req: FR-531, FR-519
func TestOpensPaneCancel(t *testing.T) {
	for _, key := range []string{"<Esc>", "<C-c>"} {
		t.Run(key, func(t *testing.T) {
			m := startFilerSplit(t, nil)
			m.peer.keys("<Space>Edd")
			m.waiting()
			view := m.view()
			m.peer.keys(key + "j")
			m.h.eventually("やめた後の j", func() bool {
				v := m.h.e.viewOf(m.c)
				return m.c.windowWait == nil && m.h.e.keys.empty() && len(v.panes) == 0 && v.cur.state.Cursor().Line == 1
			})
			m.done <- nil
			if err := m.h.e.AttachComponent(newFakeTerm(), ComponentInfo{View: view, Pane: true}); !errors.Is(err, ErrUnknownView) {
				t.Errorf("やめた部品への AttachComponent = %v", err)
			}
			m.checkOrigin(1)
			m.peer.keys("k<Space>Ej")
			m.waiting()
			m.split()
			m.waitTree("b.txt")
		})
	}
}

// 上限までに部品の client が繋がなければ、残したキーを捨てて知らせ、その後のキーは元のタブで働く。後から繋いだペインは使える。
//
// req: FR-531, FR-519
func TestOpensPaneLimit(t *testing.T) {
	m := startFilerSplit(t, nil)
	m.peer.keys("<Space>Edd")
	m.waiting()
	view := m.view()
	m.ft.fire(m.ft.limit(t))
	m.h.eventually("上限", func() bool { return m.c.windowWait == nil && m.h.e.keys.empty() })
	m.h.e.do(func() {
		if msg := m.h.e.viewOf(m.c).message.Text; !strings.Contains(msg, "待っても出ませんでした") || !strings.Contains(msg, "捨てました") {
			t.Errorf("message = %q", msg)
		}
	})
	m.peer.keys("j")
	m.h.settle()
	m.checkOrigin(1)
	m.done <- nil
	comp := m.h.attachComponent(view, true)
	comp.keys("j")
	m.h.eventually("木のカーソル", func() bool { return m.tree() == "b.txt" })
	m.checkOrigin(1)
}

// もう一度打つと閉じる。閉じるときに続けて打ったキーは、元のタブで打っても、ペインの中で打っても、元のタブが受ける。
//
// req: FR-531, FR-519, FR-105
func TestOpensPaneToggle(t *testing.T) {
	for _, inside := range []bool{false, true} {
		m := startFilerSplit(t, nil)
		m.peer.keys("<Space>E")
		comp := m.split()
		m.waitTree("a.txt")
		keys := m.peer.keys
		if inside {
			keys = comp.keys
		}
		keys("<Space>Ej")
		m.h.eventually("閉じた後の j", func() bool {
			v := m.h.e.viewOf(m.c)
			return len(v.panes) == 0 && m.c.windowWait == nil && m.h.e.keys.empty() && v.cur.state.Cursor().Line == 1
		})
		m.checkOrigin(1)
	}
}

// 開きかけのペインを、拡張機能が閉じるか、フォーカスの通知を待つ間に利用者が閉じたら、窓が出なかったものとして、残したキーを捨てる。
//
// req: FR-531, FR-519
func TestOpensPaneClosed(t *testing.T) {
	t.Run("拡張機能", func(t *testing.T) {
		gate := gates{t: t, dir: t.TempDir()}
		m := startSplit(t, nil, opensSpecs(t, helpFinderGate+gate.path("list"))...)
		m.peer.keys(":finder.help<CR>dd")
		m.waiting()
		gate.openWith("list", gatePaneClose)
		m.h.eventually("待ちの終わり", func() bool { return m.c.windowWait == nil && m.c.withdrawn != nil && m.h.e.keys.empty() })
		m.checkOrigin(0)
	})
	t.Run("利用者", func(t *testing.T) {
		m := startFilerSplit(t, nil)
		m.focus(m.peer.term, true)
		m.h.eventually("フォーカス", func() bool { return m.c.focus.v.Load() == focusIn })
		m.peer.keys("<Space>Edd")
		m.waiting()
		comp := m.split()
		m.h.eventually("応答", func() bool { return m.h.unanswered() == 0 })
		comp.term.closeInput()
		m.h.eventually("待ちの終わり", func() bool { return m.c.windowWait == nil && m.c.withdrawn != nil && m.h.e.keys.empty() })
		m.checkOrigin(0)
	})
}

// 番号札の無いペインは、頼んだ窓かを決められないので、残したキーだけを捨てて知らせる。続けて打つキーは、ペインが受ける。
// フォーカスを移さないペインは、窓とみなさず、続けて打つキーも捨てる。
//
// req: FR-531, FR-519
func TestOpensPaneNotAsked(t *testing.T) {
	for mode, want := range map[gateMode]string{gatePanePlain: "頼んだものか分からない", gatePaneBack: "窓が出ませんでした"} {
		t.Run(string(mode), func(t *testing.T) {
			gate := gates{t: t, dir: t.TempDir()}
			m := startSplit(t, nil, opensSpecs(t, helpFinderGate+gate.path("list"))...)
			m.peer.keys(":finder.help<CR>dd")
			m.waiting()
			gate.openWith("list", mode)
			m.h.eventually("待ちの終わり", func() bool { return m.c.windowWait == nil && m.h.e.keys.empty() && m.h.unanswered() == 0 })
			m.h.e.do(func() {
				if msg := m.h.e.viewOf(m.c).message.Text; !strings.Contains(msg, want) {
					t.Errorf("message = %q, want %q", msg, want)
				}
				if got := m.c.withdrawn != nil; got != (mode == gatePaneBack) {
					t.Errorf("続けて打つキーを捨てる = %v", got)
				}
			})
			comp := m.split()
			comp.keys("j")
			line := 1
			if mode == gatePaneBack {
				line = 0
			}
			m.h.settle()
			m.h.e.do(func() {
				if got := m.h.e.viewOf(m.c).panes[0].bs.state.Cursor().Line; got != line {
					t.Errorf("ペインのカーソル = %d 行目, want %d", got, line)
				}
			})
			m.checkOrigin(0)
		})
	}
}

// click は、端末 term の画面の row 行目を押して離したことを送る。
func (m *splitMux) click(term *exitTerm, row int) {
	for _, k := range editcmd.MustParseKeys("<LeftMouse><LeftRelease>") {
		term.in <- TermEvent{Key: k, MouseRow: row, MouseCol: 5}
		m.h.sent++
	}
}

// フォーカスの通知を待つ間に、木の画面でしたマウスの操作は、キーと同じ順で木が受ける。元の端末でしたものは、窓が出る前の画面の
// 位置なので捨てる。
//
// req: FR-531, FR-185
func TestOpensPaneMouse(t *testing.T) {
	m := startFilerSplit(t, nil)
	m.focus(m.peer.term, true)
	m.h.eventually("フォーカス", func() bool { return m.c.focus.v.Load() == focusIn })
	m.peer.keys("<Space>E")
	m.waiting()
	comp := m.split()
	comp.waitScreen("c.txt")
	comp.keys("j")
	m.click(comp.term, 3) // c.txt。0 行目はディレクトリである
	comp.keys("k")
	m.click(m.peer.term, 1) // 元の画面の 2 行目
	m.h.arrived()
	m.h.e.do(func() {
		if m.c.windowWait == nil || m.tree() != "a.txt" {
			t.Fatalf("待つ間に処理した: 木のカーソル %s", m.tree())
		}
	})
	m.focus(m.peer.term, false)
	m.waitTree("b.txt") // クリックが失われると a.txt、k より後に働くと c.txt になる
}

// ほかの窓を待つ間に、出ているペインの画面でしたマウスの操作も、窓が出た後に、そのペインが受ける。
//
// req: FR-518, FR-185
func TestOpensPaneMouseOtherWindow(t *testing.T) {
	gate := gates{t: t, dir: t.TempDir()}
	m := startSplit(t, nil, append(opensSpecs(t, helpFinderGate+gate.path("list")), buildStdExt(t, "vi-imitation-ext-filer"))...)
	m.peer.keys("<Space>E")
	comp := m.split()
	comp.waitScreen("c.txt")
	m.waitTree("a.txt")
	m.peer.keys(":finder.help<CR>dd")
	m.waiting()
	m.click(comp.term, 3)
	m.click(m.peer.term, 1)
	m.h.arrived()
	gate.open("list")
	m.h.eventually("一覧の入力と、木のカーソル", func() bool {
		s, ok := m.h.finderInput(m.c)
		return ok && s == "dd" && m.h.e.keys.empty() && m.tree() == "c.txt"
	})
	m.checkOrigin(0)
}

// moveTo は、ほかで受けた入力を、部品の client の受けた入力より前に置き、ほかの client の入力の位置を変えない。
// 別の部品の client で受けたマウスの出来事は、宛先を変えない。
//
// req: FR-531
func TestKeyQueueMoveTo(t *testing.T) {
	a, b, comp := &clientView{}, &clientView{}, &component{}
	q := newKeyQueue()
	for _, in := range []struct {
		c    *clientView
		comp *component
		key  rune
	}{{a, nil, '1'}, {b, nil, 'x'}, {a, comp, '3'}, {a, nil, '2'}, {b, nil, 'y'}, {a, comp, '4'}} {
		q.push(keyInput{c: in.c, comp: in.comp, key: editcmd.Rune(in.key)})
	}
	q.moveTo(a, comp)
	got := ""
	for _, k := range q.items {
		got += string(k.key.Rune)
		if (k.comp == comp) != (k.c == a) {
			t.Errorf("%c の宛先が違う", k.key.Rune)
		}
	}
	if got != "1x23y4" {
		t.Errorf("順 = %q, want 1x23y4", got)
	}
	other := &component{}
	q.push(keyInput{c: a, comp: other, key: editcmd.Special(editcmd.CodeLeftMouse)})
	q.moveTo(a, comp)
	if i := slices.IndexFunc(q.items, func(k keyInput) bool { return k.key.IsMouse() }); q.items[i].comp != other {
		t.Error("別の部品の client のマウスの宛先を変えた")
	}
}
