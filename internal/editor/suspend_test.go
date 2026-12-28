package editor

import (
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

// suspendTerm は、シェルの背面へ移せる client の端末（TerminalSuspender）を真似る偽の端末である。
// 頼まれた ID を記録するだけで、続いた知らせはテストが送る（reply）。
type suspendTerm struct {
	*exitTerm
	old bool // 宣言しない（版の違う）client を真似る
	smu sync.Mutex
	ids []uint64
}

func (s *suspendTerm) SuspendsTerminal() bool { return !s.old }

func (s *suspendTerm) SuspendTerminal(id uint64) {
	s.smu.Lock()
	defer s.smu.Unlock()
	s.ids = append(s.ids, id)
}

func (s *suspendTerm) asked() []uint64 {
	s.smu.Lock()
	defer s.smu.Unlock()
	return slices.Clone(s.ids)
}

func (s *suspendTerm) reply(id uint64, err string) {
	s.in <- TermEvent{Terminal: &TerminalResult{ID: id, Suspended: true, Err: err}}
}

// attachSuspend は、背面へ移せる client を info で h のエディタに足す。
func (h *harness) attachSuspend(info ClientInfo, old bool) (*peer, *suspendTerm) {
	h.t.Helper()
	st := &suspendTerm{exitTerm: &exitTerm{fakeTerm: newFakeTerm()}, old: old}
	h.peers = append(h.peers, st.fakeTerm)
	if err := h.e.Attach(st, info); err != nil {
		h.t.Fatalf("Attach = %v", err)
	}
	return &peer{h: h, term: st.exitTerm}, st
}

// waitAsked は、背面へ移る頼みが n 回になるのを待ち、最後の ID を返す。
func (h *harness) waitAsked(st *suspendTerm, n int) uint64 {
	h.t.Helper()
	h.eventually("背面へ移る頼み", func() bool { return len(st.asked()) == n })
	return st.asked()[n-1]
}

// <C-z>、:suspend、:stop は、打った client に背面へ移るよう頼む。返事が届くまでは次を頼まず、止まれなかった理由は打った client に出す。
//
// req: FR-453, FR-454
func TestSuspendClient(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n"})
	h := start(t, Config{WorkDir: dir}, "a.txt")
	b, st := h.attachSuspend(ClientInfo{ID: 2, WorkDir: dir, Files: []string{filepath.Join(dir, "b.txt")}}, false)

	b.keys("<C-z><C-z>")
	h.settle()
	id := h.waitAsked(st, 1)
	if id == 0 {
		t.Error("ID が 0 である")
	}
	// 知らない ID の返事は捨てる
	st.reply(id+100, "知らない")
	st.reply(id, "")
	for i, keys := range []string{":suspend<CR>", ":stop!<CR>", "v<C-z>"} {
		h.eventually("続いた", func() bool { return h.e.findClient(2).suspendID == 0 })
		b.keys(keys)
		st.reply(h.waitAsked(st, i+2), "")
	}
	if msg := h.clientMessage(2); msg != "" {
		t.Errorf("続いた後のメッセージ = %q", msg)
	}
	h.eventually("続いた", func() bool { return h.e.findClient(2).suspendID == 0 })
	b.keys("<C-z>")
	st.reply(h.waitAsked(st, 5), "シェルがありません")
	h.eventually("止まれなかった理由", func() bool { return h.clientMessageInLoop(2) == "シェルがありません" })
	var other string
	h.e.do(func() { other = h.e.viewOf(h.clients()[0]).message.Text })
	if strings.Contains(other, "シェル") {
		t.Errorf("別の client に理由が出た: %q", other)
	}

	// 宣言しない client と、server を通さない端末では、頼まずに誤りにする
	old, ost := h.attachSuspend(ClientInfo{ID: 3, WorkDir: dir}, true)
	old.keys("<C-z>")
	h.eventually("扱えない client の誤り", func() bool { return h.clientMessageInLoop(3) == errSuspendUnsupported.Error() })
	if got := ost.asked(); len(got) != 0 {
		t.Errorf("宣言しない client に頼んだ: %v", got)
	}
	h.keys(":suspend<CR>")
	h.eventually("扱えない端末の誤り", func() bool { return h.messageInLoop().Text == errSuspendUnsupported.Error() })
}

// 部品の client（中央のポップアップの窓）で打った <C-z> は、元の client を止めずに誤りにする。
//
// req: FR-453
func TestSuspendInComponent(t *testing.T) {
	var calls muxCalls
	cfg := Config{Extensions: fakeSpecs(t)}
	calls.config(&cfg)
	h := start(t, cfg)
	b, st := h.attachSuspend(ClientInfo{ID: 2, Pane: "%9"}, false)
	b.keys(":fake.popup list<CR>")
	h.eventually("OpenPopup", func() bool { _, ok := calls.last(false); return ok })
	call, _ := calls.last(false)
	comp := h.attachComponent(call.view, false)
	comp.waitScreen("close me")
	comp.keys("<C-z>")
	h.eventually("部品の誤り", func() bool { return h.clientMessageInLoop(2) == errSuspendInComponent.Error() })
	if got := st.asked(); len(got) != 0 {
		t.Errorf("元の client に頼んだ: %v", got)
	}
}

// 止まっている client のタブのファイルを別の client で開こうとすると、開かずに、止まっていて fg で戻れることを知らせる。
// 続いた後は、止まる前と同じ文に戻る。止まっている間も、別の client は編集できる。
//
// req: FR-455
func TestSuspendedOwnerMessage(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n", "c.txt": "c\n"})
	h := start(t, Config{WorkDir: dir, FocusPane: func(string, string) error { return nil }}, "a.txt")
	h.e.do(func() { h.clients()[0].info = ClientInfo{ID: 1, WorkDir: dir} })
	pathB := filepath.Join(dir, "b.txt")
	b, st := h.attachSuspend(ClientInfo{ID: 2, Pane: "%2", WorkDir: dir, Files: []string{pathB}}, false)

	const note = "。シェルの背面で止まっています（fg で戻れます）"
	next := ClientID(3)
	check := func(step, note string) {
		t.Helper()
		// :e（ペインを知らない client と、知っている client）
		for _, pane := range []string{"", "%1"} {
			want := "b.txt は client 2 のタブです" + note
			if pane != "" {
				want = "b.txt は client 2 のタブです（そのペインへ移ります）" + note
			}
			h.e.do(func() { h.clients()[0].info.Pane = pane })
			h.keys(":e b.txt<CR>")
			h.settle()
			if got := h.clientMessage(1); got != want {
				t.Errorf("%s: :e の知らせ = %q, want %q", step, got, want)
			}
		}
		// 起動の引数
		h.attach(ClientInfo{ID: next, WorkDir: dir, Files: []string{pathB}})
		if got, want := h.clientMessage(next), "b.txt は client 2 のタブなので、このタブには開きません"+note; got != want {
			t.Errorf("%s: 起動の引数の知らせ = %q, want %q", step, got, want)
		}
		next++
	}
	check("止める前", "")
	b.keys("<C-z>")
	id := h.waitAsked(st, 1)
	check("止まっている間", note)
	h.keys("ix<Esc>")
	h.settle()
	if got := h.bufferText("a.txt"); got != "xa" {
		t.Errorf("止まっている間の別の client の編集 = %q", got)
	}
	st.reply(id, "")
	h.eventually("続いた", func() bool { return h.e.findClient(2).suspendID == 0 })
	check("続いた後", "")
}
