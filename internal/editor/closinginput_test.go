package editor

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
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
	return startClosingArmed(t, "popup=list", "")
}

// startClosingArmed は、startClosing と同じで、ポップアップを steps.do の操作 open で開き、項目の選択、zt、<Space>r の後の操作を arm にする。
// arm の「b.txt」は、opensText と同じ中身の b.txt のパスに替える。<Space>r は、窓を開くと宣言したコマンドである。
func startClosingArmed(t *testing.T, open, arm string) *closingMux {
	t.Helper()
	dir := writeFiles(t, map[string]string{"a.txt": opensText + "\n", "b.txt": opensText + "\n"})
	var calls muxCalls
	spec := fakeStepsSpec(t)
	spec.Manifest.Contributes.Commands[2].Opens = ext.OpensWindow
	cfg := Config{WorkDir: dir, Extensions: []exthost.Spec{spec}}
	calls.config(&cfg)
	m := &closingMux{h: start(t, cfg), ft: &fakeTimers{}}
	m.h.e.do(func() { m.h.e.afterFunc, m.h.e.extAsk.withdrawWindow = m.ft.after, time.Minute })
	m.peer = m.h.attach(ClientInfo{ID: 2, Pane: "%9", Files: []string{filepath.Join(dir, "a.txt")}})
	_, m.c = m.h.clientPair(m.peer)
	if arm != "" {
		m.peer.keys(":steps.arm " + strings.ReplaceAll(arm, "b.txt", filepath.Join(dir, "b.txt")) + "<CR>")
	}
	m.peer.keys(":steps.do " + open + "<CR>")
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
	for _, tt := range []struct{ name, arm, keys, macro string }{
		{name: "<Esc>", keys: "<Esc>"},
		{name: ":q", keys: ":q<CR>"},
		{name: "もう一度打つと閉じるコマンド", arm: "close", keys: "<Space>r"},
		{name: "前に操作した窓の <Esc>", arm: "fail", keys: "<CR>zt<Esc>"},
		{name: "マクロの再生の <Esc>", keys: "@a", macro: "\x1b"},
		{name: "マクロの再生の待ちの後の <Esc>", arm: "fail", keys: "@a", macro: "zt\x1b"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := startClosingArmed(t, "popup=list", tt.arm)
			m.h.setMacro(tt.macro)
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

// 利用者が前に操作した窓を、拡張機能が後から自分で閉じたら、窓に向けて打ったキーは元のタブで働かせない（PR #1171 のレビューの必須 1）。
// 窓を開くと宣言していないコマンドの処理で閉じたときも、利用者が閉じたのかを見分けられないので、同じである。
//
// req: FR-67
func TestClosingPopupByExtensionDropsKeys(t *testing.T) {
	for _, tt := range []struct{ name, arm, keys, macro string }{
		{name: "項目を選んだ", arm: "hold close", keys: "<CR>"},
		{name: "popupKeys のキーを打った", arm: "hold close", keys: "zt"},
		{name: "宣言していないコマンドを打った", keys: ":steps.do hold close<CR>"},
		{name: "マクロの再生で項目を選んだ", arm: "hold close", keys: "@a", macro: "\r"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := startClosingArmed(t, "popup=list", tt.arm)
			m.h.setMacro(tt.macro)
			m.comp.keys(tt.keys)
			m.h.arrived()
			releaseSteps(t)
			m.closed()
			m.comp.keys("ddx")
			m.wantText("閉じた後の ddx", opensText)
			m.h.eventually("捨てた知らせ", func() bool { return strings.Contains(m.h.e.viewOf(m.c).message.Text, windowDiscards) })
			m.peer.keys("<Esc>x")
			m.wantText("<Esc> の後の x", "ne\ntwo\nthree")
		})
	}
}

// 項目を選んで閉じたら、本体が閉じても、拡張機能が閉じても、選んだファイルが開くまでに打ったキーは、元のファイルで働かせない
// （PR #1171 のレビューの必須 2）。ファイルが開いた後に元の client の端末で打ったキーは、捨てずに、開いたファイルで働く。
// その後に、閉じた部品の client から遅れて届いたキーは捨て、元の client のキーは捨てない。
//
// req: FR-67, FR-147
func TestClosingPopupSelectDropsKeys(t *testing.T) {
	for _, tt := range []struct{ name, open, arm string }{
		{"本体が閉じる", "center=list", "hold open=b.txt"},
		{"拡張機能が閉じる", "popup=list", "close hold open=b.txt"},
	} {
		// typed は、開く前にキーを打つことを表す。打たなければ、開いた後に初めて届く。
		for _, typed := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s、開く前に打つ=%v", tt.name, typed), func(t *testing.T) {
				m := startClosingArmed(t, tt.open, tt.arm)
				m.comp.keys("<CR>")
				m.closed()
				if typed {
					m.comp.keys("dd")
					m.h.eventually("捨てた知らせ", func() bool { return strings.Contains(m.h.e.viewOf(m.c).message.Text, windowDiscards) })
					m.peer.keys("dd")
					m.wantText("開く前の dd", opensText)
				}
				releaseSteps(t)
				m.h.eventually("b.txt", func() bool { return filepath.Base(m.h.e.viewOf(m.c).cur.path) == "b.txt" })
				if !typed {
					m.comp.keys("dd")
					m.h.eventually("捨てた知らせ", func() bool { return strings.Contains(m.h.e.viewOf(m.c).message.Text, "捨てました") })
				}
				m.peer.keys("x")
				m.h.eventually("開いた後の x", func() bool { return m.h.bufferTextInLoop("b.txt") == "ne\ntwo\nthree" })
				m.wantText("元のファイル", opensText)
			})
		}
	}
}

// ファイルを開かない項目を選んだときも、拡張機能が選んだ項目への結果を伝えたら、その後に元の client の端末で打ったキーは捨てない
// （PR #1171 の再レビューの必須 1）。結果の前に打ったキーは捨てる。結果の後に、閉じた部品の client から遅れて届いたキーだけを捨てたときも、
// 元の client のキーは捨てない。
//
// 選んだ後、結果の前に次のキーを打つと、本体は editor/execute を断る（revokeExecute）。断ったことを知らせるので、これも結果とみなす。
//
// req: FR-67, FR-147
func TestClosingPopupSelectResult(t *testing.T) {
	for _, tt := range []struct {
		name, arm string
		// a は、結果の後の a.txt、after は、その後に打った x の後の a.txt、notice は、結果の前にキーを打ったときの、結果の知らせである。
		a, after, notice string
	}{
		{"コマンドを実行する", "close hold exec=nohlsearch message=done", opensText, "ne\ntwo\nthree", errExecuteNotSelected.Error()},
		{"本文を編集する", "close hold paste=Z", "Zone\ntwo\nthree", "Zne\ntwo\nthree", ""},
	} {
		for _, typed := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s、結果の前に打つ=%v", tt.name, typed), func(t *testing.T) {
				m := startClosingArmed(t, "popup=list", tt.arm)
				dropped := func(want string) {
					t.Helper()
					m.comp.keys("j")
					m.h.eventually("捨てた知らせ", func() bool { return strings.Contains(m.h.e.viewOf(m.c).message.Text, want) })
				}
				m.comp.keys("<CR>")
				m.closed()
				notice := "done"
				if typed {
					notice = tt.notice
					dropped(windowDiscards)
					m.peer.keys("x")
					m.wantText("結果の前の x", opensText)
				}
				releaseSteps(t)
				m.wantText("結果", tt.a)
				if strings.Contains(tt.arm, "exec=") {
					m.h.eventually("実行の知らせ", func() bool { return strings.Contains(m.h.e.viewOf(m.c).message.Text, notice) })
				}
				if !typed {
					dropped("捨てました")
				}
				m.peer.keys("x")
				m.wantText("結果の後の x", tt.after)
			})
		}
	}
}

// 知らせ（message/show）が、選んだファイルが開く前に届いても、それまでに打ったキーは、元のファイルで働かせない。知らせは、選んだ項目と
// 関係が無いことがある（LSP の拡張機能は、言語サーバーの window/showMessage をそのまま流す）。
//
// req: FR-67
func TestClosingPopupMessageBeforeOpen(t *testing.T) {
	m := startClosingArmed(t, "popup=list", "close message=done hold open=b.txt")
	m.comp.keys("<CR>")
	m.closed()
	m.h.eventually("知らせ", func() bool { return m.h.e.viewOf(m.c).message.Text == "done" })
	m.comp.keys("d")
	m.h.arrived()
	m.peer.keys("dd")
	m.wantText("開く前の dd", opensText)
	releaseSteps(t)
	m.h.eventually("b.txt", func() bool { return filepath.Base(m.h.e.viewOf(m.c).cur.path) == "b.txt" })
	m.peer.keys("x")
	m.h.eventually("開いた後の x", func() bool { return m.h.bufferTextInLoop("b.txt") == "ne\ntwo\nthree" })
}

// 項目を選んで閉じても、キーを捨てていなければ、知らせず、元の client の端末で打つキーも捨てない。
func TestClosingPopupSelectQuiet(t *testing.T) {
	m := startClosingArmed(t, "center=list", "fail")
	m.comp.keys("<CR>")
	m.closed()
	m.peer.keys("x")
	m.wantText("選んだ後の x", "ne\ntwo\nthree")
	if msg := m.message(); strings.Contains(msg, "捨て") {
		t.Errorf("message = %q", msg)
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

// 閉じかけの部品の client の接続が終わるまで取っておいたキーも、外部のコマンドの実行中に画面が替わったら、替わる前に受け取ったものだけを
// 捨てる（waitscreen.go。#1158）。接続が終わるのは、実行が終わった後である。元の client のものにした、部品の client のキー（取っておかずに
// 列に入るもの）も同じである。
//
// req: FR-67, FR-81
func TestClosingPopupKeptScreenChanged(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	for _, by := range []string{"元の client", "部品の client"} {
		t.Run(by, func(t *testing.T) {
			m := startClosing(t)
			dir := m.h.e.cfg.WorkDir
			typed := m.peer.keys
			if by == "部品の client" {
				typed = m.comp.keys
			}
			m.comp.keys("<Esc>:r !touch started; while [ ! -e go ]; do sleep 0.01; done<CR>")
			waitFile(t, filepath.Join(dir, "started"))
			typed("dd")
			m.h.arrived()
			m.h.e.do(func() {
				m.h.e.withView(m.c, func(e session) {
					if _, _, err := e.editorOpen(ext.EditorOpenParams{Path: filepath.Join(dir, "b.txt"), Focus: true}); err != nil {
						t.Error(err)
					}
				})
			})
			m.h.e.do(func() {}) // 替わったことを記録する、次の周回を待つ（noteWaits）
			typed("x")
			m.h.arrived()
			if err := os.WriteFile(filepath.Join(dir, "go"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			m.h.eventually("外部のコマンドの終わり", func() bool { return m.h.e.shell == nil })
			m.comp.term.closeInput()
			m.h.eventually("替わった後の x", func() bool { return m.h.e.keys.empty() && m.h.bufferTextInLoop("b.txt") == "ne\ntwo\nthree" })
			m.wantText("元のファイル", opensText)
		})
	}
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
