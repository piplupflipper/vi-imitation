package editor

import (
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
)

// 窓を待つ間に受けた入力の行き先のテストである（windowdest.go）。

// 行き先は、受けた端末と、キーかマウスかで決まる。
//
// req: FR-518, FR-531
func TestWindowWaitDest(t *testing.T) {
	c, from, other, opened := &clientView{}, &component{}, &component{}, &component{}
	page := &helpPage{}
	w := &windowWait{
		c: c, comp: from, page: page, float: &floatState{remote: opened},
		from: &floatState{floatContent: &floatContent{}, help: &helpState{page: page}},
	}
	key, mouse := editcmd.Rune('j'), editcmd.Special(editcmd.CodeLeftMouse)
	check := func(name string, in keyInput, want inputDest) {
		t.Helper()
		if in.c == nil {
			in.c = c
		}
		if got := w.dest(in); got != want {
			t.Errorf("%s = %d, want %d", name, got, want)
		}
	}
	check("元の端末のキー", keyInput{key: key}, destWindow)
	check("元の端末の貼り付け", keyInput{paste: "x"}, destWindow)
	check("元の端末のマウス", keyInput{key: mouse}, destDrop)
	check("コマンドを打った部品のキー", keyInput{comp: from, key: key}, destWindow)
	check("コマンドを打った部品のマウス", keyInput{comp: from, key: mouse}, destStay)
	check("ほかの部品のキー", keyInput{comp: other, key: key}, destStay)
	check("ほかの部品の貼り付け", keyInput{comp: other, paste: "x"}, destStay)
	check("ほかの部品のマウス", keyInput{comp: other, key: mouse}, destStay)
	check("出た窓のキー", keyInput{comp: opened, key: key}, destWindow)
	check("出た窓のマウス", keyInput{comp: opened, key: mouse}, destStay)
	check("ほかの client のキー", keyInput{c: &clientView{}, key: key}, destStay)
	w.from.help.page = &helpPage{}
	check("中身を差し替えた部品のマウス", keyInput{comp: from, key: mouse}, destDrop)
	check("中身を差し替えた部品のキー", keyInput{comp: from, key: key}, destWindow)
	w.page, w.from.help, w.from.next = nil, nil, &floatState{}
	check("別の窓に替わった部品のマウス", keyInput{comp: from, key: mouse}, destDrop)
}

// moveTo は、窓に渡す入力の宛先を部品の client に替え、部品の client の受けた入力より前に置く。ほかの client の入力の位置と、
// 別の部品の client で受けた入力の宛先は変えない。dropEscape は、窓に渡す入力だけを <Esc> まで捨てる。
//
// req: FR-531
func TestKeyQueueWindowDest(t *testing.T) {
	a, b, comp, other := &clientView{}, &clientView{}, &component{}, &component{}
	w := &windowWait{c: a}
	push := func(q *keyQueue) {
		for _, in := range []struct {
			c    *clientView
			comp *component
			key  rune
		}{{a, nil, '1'}, {b, nil, 'x'}, {a, comp, '3'}, {a, other, 'o'}, {a, nil, '2'}, {b, nil, 'y'}, {a, comp, '4'}} {
			q.push(keyInput{c: in.c, comp: in.comp, key: editcmd.Rune(in.key)})
		}
	}
	text := func(q *keyQueue) (s string) {
		for _, k := range q.items {
			s += string(k.key.Rune)
		}
		return s
	}
	q := newKeyQueue()
	push(q)
	q.moveTo(w, comp)
	if got := text(q); got != "1xo23y4" {
		t.Errorf("順 = %q, want 1xo23y4", got)
	}
	for _, k := range q.items {
		want := map[rune]*component{'x': nil, 'y': nil, 'o': other}
		if to, ok := want[k.key.Rune]; ok && k.comp != to || !ok && k.comp != comp {
			t.Errorf("%c の宛先が違う", k.key.Rune)
		}
	}
	q = newKeyQueue()
	push(q)
	q.push(keyInput{c: a, comp: other, key: editcmd.Esc})
	if q.dropEscape(w) || len(q.items) != 8 {
		t.Errorf("別の部品の client の <Esc> でやめた: %q", text(q))
	}
	q.push(keyInput{c: a, key: editcmd.Esc})
	q.push(keyInput{c: a, key: editcmd.Rune('5')})
	if !q.dropEscape(w) || text(q) != "x3oy4\x005" {
		t.Errorf("<Esc> の後の列 = %q", text(q))
	}
}

// startTreePane は、分割したペインに木を出し、門 list、refs、ask で止まる、窓、一覧の操作、入力の行の拡張機能を持つエディタを起動する。
func startTreePane(t *testing.T) (*splitMux, *compPeer, gates) {
	t.Helper()
	g := gates{t: t, dir: t.TempDir()}
	refs := helpFinderSpecs(t, helpFinderList+g.path("refs"))[0]
	refs.Manifest.ID, refs.Manifest.Provides = "refs", []ext.Operation{ext.OpReferences}
	refs.Manifest.Activation, refs.Manifest.Contributes = nil, ext.Contributes{}
	ask := helpFinderSpecs(t, helpFinderAsk+g.path("ask"))[0]
	ask.Manifest.ID, ask.Manifest.Activation = "gate", []ext.Activation{{On: ext.ActivationCommand, ID: gateAskCommand}}
	ask.Manifest.Contributes = ext.Contributes{Commands: []ext.Contribution{{ID: gateAskCommand, Opens: ext.OpensInput}}}
	m := startSplit(t, nil, append(opensSpecs(t, helpFinderGate+g.path("list")), refs, ask, buildStdExt(t, "vi-imitation-ext-filer"))...)
	m.peer.keys("<Space>E")
	tree := m.split()
	tree.waitScreen("c.txt")
	m.waitTree("a.txt")
	return m, tree, g
}

// 窓を待つ間に、別のペインで打ったキーとマウスの操作は、窓が出ても、入力の行が出ても、出せなくても、移っても、そのペインが受ける。
// 元の端末で打ったキーは、窓か入力の行が受けるか、捨てる。
//
// req: FR-518, FR-519, FR-529, FR-530, FR-185
func TestOpensOtherPane(t *testing.T) {
	input := func(m *splitMux) string { s, _ := m.h.finderInput(m.c); return s }
	answer := func(m *splitMux) string {
		if q := m.h.e.activeChoice(); q != nil {
			return q.text
		}
		return ""
	}
	message := func(want string) func(*splitMux) string {
		return func(m *splitMux) string {
			if strings.Contains(m.h.e.viewOf(m.c).message.Text, want) || m.c.withdrawn != nil {
				return "dd"
			}
			return ""
		}
	}
	for _, tt := range []struct {
		name, command, gate string
		mode                gateMode
		got                 func(*splitMux) string // 元の端末で打った dd を受けたか、捨てていれば、dd を返す
		line                int                    // 元のカーソルの行
	}{
		{"窓", ":finder.help<CR>", "list", "", input, 0},
		{"出せない窓", ":finder.help<CR>", "list", gateRefuse, message("捨て"), 0},
		{"入力の行", ":" + gateAskCommand + "<CR>", "ask", "", answer, 0},
		{"入力の行を出せない", ":" + gateAskCommand + "<CR>", "ask", gateRefuse, message("捨て"), 0},
		{"一覧の操作", ":references many<CR>", "refs", "", input, 0},
		{"候補が 1 つ", ":references one<CR>", "refs", "", message("移りました"), 2},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m, tree, g := startTreePane(t)
			m.peer.keys(tt.command + "d")
			m.waiting()
			tree.keys("<Esc>") // 木に向けた <Esc> なので、待ちをやめない
			m.click(tree.term, 3)
			m.click(m.peer.term, 1)
			tree.keys("k")
			m.peer.keys("d")
			m.h.arrived()
			m.h.e.do(func() {
				if m.c.windowWait == nil || m.tree() != "a.txt" {
					t.Fatalf("待ち = %v、木のカーソル %s", m.c.windowWait != nil, m.tree())
				}
			})
			g.openWith(tt.gate, tt.mode)
			m.h.eventually("木のカーソルと、元の端末のキー", func() bool {
				return m.c.windowWait == nil && m.h.e.keys.empty() && m.tree() == "b.txt" && tt.got(m) == "dd"
			})
			m.checkOrigin(tt.line)
		})
	}
}

// 分割したペインに開く木を待つ間に、別のペインで打ったキーと <CR> も、新しい木へ移さない。
//
// req: FR-531, FR-185
func TestOpensPaneOtherPane(t *testing.T) {
	gate := gates{t: t, dir: t.TempDir()}
	m := startSplit(t, nil, append(opensSpecs(t, helpFinderGate+gate.path("list")), buildStdExt(t, "vi-imitation-ext-filer"))...)
	gate.openWith("list", gatePanePlain)
	m.peer.keys(":finder.help<CR>")
	other := m.split()
	other.waitScreen("p1")
	m.h.eventually("応答", func() bool { return m.h.unanswered() == 0 && m.c.windowWait == nil })
	m.peer.keys("<Space>Ej")
	m.waiting()
	m.click(other.term, 1) // p1
	other.keys("k<CR>")
	m.peer.keys("j")
	m.h.arrived()
	tree := m.split()
	tree.waitScreen("c.txt")
	m.h.eventually("待ちの終わり", func() bool { return m.c.windowWait == nil && m.h.e.keys.empty() })
	m.h.e.do(func() {
		v := m.h.e.viewOf(m.c)
		if line := v.panes[0].bs.state.Cursor().Line; line != 0 || !m.c.mouse.ok {
			t.Errorf("別のペインのカーソル = %d 行目, want 0。マウス = %+v", line, m.c.mouse)
		}
		if name := v.cur.path; !strings.HasSuffix(name, "a.txt") {
			t.Errorf("元のタブ = %q, want a.txt", name)
		}
		if _, item := filerTree(v.panes[1]); !strings.HasSuffix(item, "c.txt") {
			t.Errorf("木のカーソル = %q, want c.txt", item)
		}
	})
	m.checkOrigin(0)
}

// コマンドを打ったペインがそのまま残るなら、待つ間にその中でしたマウスの操作は、窓が出た後に、そのペインが受ける。キーは窓が受ける。
//
// req: FR-518, FR-185
func TestOpensFromPaneMouse(t *testing.T) {
	m, tree, g := startTreePane(t)
	tree.keys(":finder.help<CR>d")
	m.waiting()
	m.click(tree.term, 3)
	tree.keys("d")
	m.h.arrived()
	g.open("list")
	m.h.eventually("一覧の入力と、木のカーソル", func() bool {
		s, _ := m.h.finderInput(m.c)
		return s == "dd" && m.h.e.keys.empty() && m.tree() == "c.txt"
	})
	m.checkOrigin(0)
}

// ポップアップの中のヘルプで打った :help が、同じポップアップの中身を別の説明に差し替えたら、待つ間にしたマウスの操作は捨てる。
// 位置が、差し替わる前の中身のものだからである。続けて打ったキーは、差し替わった説明が受ける。
//
// req: FR-461, FR-185
func TestHelpFallbackDropsMouseInComponent(t *testing.T) {
	gate := gates{t: t, dir: t.TempDir()}
	var calls muxCalls
	cfg := Config{Extensions: []exthost.Spec{opensSpecs(t, helpFinderGate+gate.path("list"))[0]}}
	calls.config(&cfg)
	h := start(t, cfg)
	peer := h.attach(ClientInfo{ID: 2, Pane: "%9"})
	peer.keys(":option.set mouse.enabled true<CR>:help dd<CR>")
	h.eventually("ポップアップ", func() bool { _, ok := calls.last(false); return ok })
	call, _ := calls.last(false)
	comp := h.attachComponent(call.view, false)
	comp.waitScreen("ヘルプ: dd")
	_, c := h.clientPair(peer)
	comp.keys(":help 保存<CR>")
	h.eventually("待ち", func() bool { return c.windowWait != nil })
	(&splitMux{h: h}).click(comp.term, 2) // 説明の 2 行目
	comp.keys("j")
	h.arrived()
	for _, name := range []string{"list", "list.保存"} {
		gate.openWith(name, gateRefuse)
	}
	h.eventually("差し替わった説明", func() bool {
		f := h.e.viewOf(c).float
		return c.windowWait == nil && h.e.keys.empty() && f != nil && f.title != "ヘルプ: dd"
	})
	h.e.do(func() {
		if got := h.e.viewOf(c).float.bs.state.Cursor().Line; got != 1 || c.mouse.ok {
			t.Errorf("カーソル = %d 行目, want 1（j の分だけ）。マウス = %+v", got, c.mouse)
		}
	})
	// 差し替わった後のクリックは働く。画面の 1 行目は、説明の最初の行である。
	(&splitMux{h: h}).click(comp.term, 1)
	h.eventually("後のクリック", func() bool { return c.mouse.ok && h.e.viewOf(c).float.bs.state.Cursor().Line == 0 })
}

// 別のペインで打ったキーが、問いの前の処理で別の窓を頼んだら、先に待っていた問いは、残したキーを受けずに出る。
// 元のバッファは変わらない。
//
// req: FR-529
func TestOpensInputOtherPaneAsks(t *testing.T) {
	m, tree, g := startTreePane(t)
	m.peer.keys(":" + gateAskCommand + "<CR>dd")
	m.waiting()
	tree.keys(":finder.help<CR>")
	m.h.arrived()
	g.open("ask")
	m.h.eventually("問い", func() bool {
		q := m.h.e.activeChoice()
		return q != nil && q.text == "" && m.h.e.keys.empty() && m.c.windowWait != nil
	})
	m.peer.keys("ab<CR>")
	m.h.eventually("答え", func() bool { return m.h.e.activeChoice() == nil })
	g.open("list")
	m.h.eventually("一覧", func() bool { _, ok := m.h.finderInput(m.c); return ok && m.c.windowWait == nil })
	m.checkOrigin(0)
}
