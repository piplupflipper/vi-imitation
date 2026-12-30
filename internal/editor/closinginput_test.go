package editor

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
)

// この節は、閉じかけの部品の client が受けた入力の扱い（closinginput.go。#1143）を確かめる。

// closingMux は、端末多重化ソフトの中の client peer と、その中央のポップアップの部品の client comp である。
type closingMux struct {
	h    *harness
	peer *peer
	c    *clientView
	comp *compPeer
	ft   *fakeTimers
}

// startClosing は、a.txt（opensText）を開いた client で、fakeSteps の拡張機能のポップアップ（fakePopup の list）を開き、部品の client を繋ぐ。
func startClosing(t *testing.T) *closingMux {
	t.Helper()
	dir := writeFiles(t, map[string]string{"a.txt": opensText + "\n"})
	var calls muxCalls
	cfg := Config{WorkDir: dir, Extensions: []exthost.Spec{fakeStepsSpec(t)}}
	calls.config(&cfg)
	m := &closingMux{h: start(t, cfg), ft: &fakeTimers{}}
	m.h.e.do(func() { m.h.e.afterFunc, m.h.e.withdrawWindow = m.ft.after, time.Minute })
	m.peer = m.h.attach(ClientInfo{ID: 2, Pane: "%9", Files: []string{filepath.Join(dir, "a.txt")}})
	_, m.c = m.h.clientPair(m.peer)
	m.peer.keys(":steps.do popup=list<CR>")
	m.h.eventually("OpenPopup", func() bool { _, ok := calls.last(false); return ok })
	call, _ := calls.last(false)
	m.comp = m.h.attachComponent(call.view, false)
	m.comp.waitScreen("close me")
	return m
}

// closed は、ポップアップが閉じるまで待つ。
func (m *closingMux) closed() {
	m.h.t.Helper()
	m.h.eventually("閉じたポップアップ", func() bool { return m.h.e.viewOf(m.c).float == nil })
}

// wantText は、送ったキーがすべて処理され、a.txt の中身が want になるまで待つ。
func (m *closingMux) wantText(what, want string) {
	m.h.t.Helper()
	m.h.arrived()
	m.h.eventually(what, func() bool { return m.h.e.keys.empty() && m.h.bufferTextInLoop("a.txt") == want })
}

func (m *closingMux) message() (s string) {
	m.h.e.do(func() { s = m.h.e.viewOf(m.c).message.Text })
	return s
}

// 利用者のキーでポップアップを閉じたら、部品の client が続けて受けたキーを、元のタブで働かせる。閉じる前に列に入ったものも、
// 閉じた後に届くものも同じである。マウスは捨てる。
//
// req: FR-67
func TestClosingPopupPassesKeys(t *testing.T) {
	for _, tt := range []struct{ name, keys string }{
		{"<Esc>", "<Esc>"}, {":q", ":q<CR>"}, {"もう一度打つと閉じるコマンド", ":steps.do close<CR>"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := startClosing(t)
			m.comp.keys(tt.keys + "x")
			m.closed()
			m.wantText("続けて送った x", "ne\ntwo\nthree")
			for _, k := range editcmd.MustParseKeys("<LeftMouse>") {
				m.comp.term.in <- TermEvent{Key: k, MouseRow: 3, MouseCol: 2}
				m.h.sent++
			}
			m.comp.keys("jx")
			m.wantText("閉じた後に届いた jx", "ne\nwo\nthree")
			if got := m.comp.term.exits(); len(got) != 1 || got[0] != "" {
				t.Errorf("部品の client の終わり = %q", got)
			}
			if msg := m.message(); strings.Contains(msg, "捨てました") {
				t.Errorf("message = %q", msg)
			}
		})
	}
}

// 閉じかけの部品の client の接続が終わるまで、元の client の端末で打ったキーを後に並べる。先に届いても、打った順になる。
// <C-c> は待たせない。接続が終わらなければ、上限で待つのをやめ、その後に届いたキーは捨てて知らせる。
//
// req: FR-67
func TestClosingPopupKeepsOrder(t *testing.T) {
	// begin は、ポップアップを閉じ、元の client の端末で x を打つ。x は、まだ働かない。
	begin := func(t *testing.T) *closingMux {
		m := startClosing(t)
		m.comp.keys("<Esc>")
		m.closed()
		m.peer.keys("x")
		m.h.arrived()
		m.h.checkText()
		return m
	}
	t.Run("接続の終わり", func(t *testing.T) {
		m := begin(t)
		m.comp.keys("dd")
		m.h.eventually("dd", func() bool { return m.h.bufferTextInLoop("a.txt") == "two\nthree" })
		m.comp.term.closeInput()
		m.wantText("dd の後の x", "wo\nthree")
	})
	t.Run("<C-c>", func(t *testing.T) {
		m := begin(t)
		m.peer.keys("<C-c>")
		m.wantText("<C-c> の前の x", "ne\ntwo\nthree")
		m.comp.keys("dd") // <C-c> より前に打って、遅れて届いたもの
		m.wantText("遅れた dd", "ne\ntwo\nthree")
		m.peer.keys("x")
		m.wantText("<C-c> の後の x", "e\ntwo\nthree")
	})
	t.Run("上限", func(t *testing.T) {
		m := begin(t)
		m.ft.fire(m.ft.last(t, closingLimit))
		m.wantText("上限の後の x", "ne\ntwo\nthree")
		m.comp.keys("dd")
		m.h.eventually("捨てた知らせ", func() bool { return strings.Contains(m.h.e.viewOf(m.c).message.Text, windowDiscards) })
		m.wantText("遅れた dd", "ne\ntwo\nthree")
	})
}

// 閉じかけの部品の client で受けた <C-c> を、元の client の端末で受けたことにしても、中断の印は列とそろう（#1152 と同じ。印だけが残ると、
// 次の問い合わせが、利用者の打っていない <C-c> で中断する）。閉じる前に列に入ったものも、後から届くものも、列から取り出すか捨てれば下りる。
func TestClosingInputInterruptFlag(t *testing.T) {
	c, comp := &clientView{}, &component{}
	q := newKeyQueue()
	key := func(k string, comp *component) keyInput {
		return keyInput{c: c, key: editcmd.MustParseKeys(k)[0], comp: comp}
	}
	check := func(what string, intr bool, want string) {
		t.Helper()
		var got []editcmd.Key
		for _, in := range q.items {
			got = append(got, in.key)
			if in.comp != nil {
				t.Errorf("%s: %v が部品の client のもののままである", what, in.key)
			}
		}
		if s := editcmd.KeysString(got); s != want || q.interrupted(c) != intr {
			t.Errorf("%s: 列 = %q, 中断の印 = %v; want %q, %v", what, s, q.interrupted(c), want, intr)
		}
	}
	q.push(key("a", comp))
	q.push(key("<LeftMouse>", comp))
	q.pushInterrupt(key("<C-c>", comp))
	q.passFrom(c, comp)
	check("閉じる前に列に入った <C-c>", true, "a<C-c>")
	q.dropThrough(interruptKey, c)
	check("捨てた後", false, "")
	q.push(key("x", nil))
	check("取っておいた x", false, "")
	q.pushInterrupt(key("<C-c>", comp))
	check("閉じた後に届いた <C-c>", true, "<C-c>")
	if _, ok := q.pop(func(keyInput) bool { return true }); !ok {
		t.Fatal("取り出せない")
	}
	q.syncInterrupt(c)
	check("取り出した後", false, "")
	q.pushInterrupt(key("<C-c>", nil))
	check("元の client の <C-c>", true, "x<C-c>")
	q.drop(c)
	check("すべて捨てた後", false, "")
}

// 拡張機能が止まってポップアップが閉じたら、窓に向けて打ったキーを捨てて知らせ、元の client の端末で続けて打つキーも、<Esc> まで捨てる。
// 続きのキーだけが元のタブに届いて、本文を書き換えないためである。
//
// req: FR-67
func TestClosingPopupLostDropsKeys(t *testing.T) {
	m := startClosing(t)
	m.h.e.do(func() { m.h.e.closeExtensionFloats("steps") })
	m.closed()
	m.comp.keys("d")
	m.h.eventually("捨てた知らせ", func() bool { return strings.Contains(m.h.e.viewOf(m.c).message.Text, windowDiscards) })
	m.peer.keys("dd")
	m.wantText("続けて打った dd", opensText)
	m.peer.keys("<Esc>x")
	m.wantText("<Esc> の後の x", "ne\ntwo\nthree")
}

// 部品の client が繋ぐ前にペインをやめてすぐに頼み直すと、やめたペインで打ったキーは、次の木が、次のペインで打ったキーより先に受ける。
// 次のペインの部品の client が先に繋いでも同じである。やめたペインの部品の client が繋がなければ、上限で待つのをやめる。
//
// req: FR-531, FR-519
func TestClosingPaneReopen(t *testing.T) {
	for _, late := range []bool{false, true} {
		m := startFilerSplit(t, nil)
		m.peer.keys("<Space>E")
		m.waiting()
		first := m.view()
		m.peer.keys("<Esc><Space>E")
		m.waiting()
		m.done <- nil
		second := m.split()
		second.keys("k")
		m.h.arrived()
		m.h.e.do(func() {
			if m.c.windowWait == nil {
				t.Error("やめたペインの部品の client を待たずに、待ちを終えた")
			}
		})
		if late {
			m.ft.fire(m.ft.last(t, closingLimit))
			m.waitTree("a.txt")
			continue
		}
		term := &exitTerm{fakeTerm: newFakeTerm()}
		m.h.peers = append(m.h.peers, term.fakeTerm)
		if err := m.h.e.AttachComponent(term, ComponentInfo{View: first, Pane: true, Shown: true}); err != nil {
			t.Fatalf("やめたペインの部品の client = %v", err)
		}
		(&compPeer{h: m.h, term: term}).keys("jj")
		m.h.arrived()
		term.closeInput()
		m.waitTree("b.txt") // a.txt から jj で c.txt、k で b.txt
		if got := term.exits(); len(got) != 1 {
			t.Errorf("やめたペインの部品の client の終わり = %q", got)
		}
	}
}
