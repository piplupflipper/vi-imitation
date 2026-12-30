package editor

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
)

// remoteTabHarness は、client 1（ペイン %1）が a.txt と b.txt をタブに持つエディタを起動し、閉じたポップアップのペインを受ける列を返す。
func remoteTabHarness(t *testing.T) (*harness, string, chan string) {
	t.Helper()
	dir := writeFiles(t, map[string]string{"a.txt": "a1\na2\n", "b.txt": "b1\n", "c.txt": "c1\n  c2\nc3\n", "e.txt": "e1\n"})
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	closed := make(chan string, 8)
	h := start(t, Config{WorkDir: dir, CloseRunPopup: func(from string) error { closed <- from; return nil }}, "a.txt")
	h.e.do(func() { h.clients()[0].info = ClientInfo{ID: 1, Pane: "%1"} })
	h.keys(":e b.txt<CR>:e a.txt<CR>")
	h.settle()
	return h, dir, closed
}

// remoteTabInfo は、ペイン pane の :terminal.popup のポップアップの中（inPopup）から、-remote-tab（tab が false なら -remote）で
// files を開かせる client の情報を返す。
func remoteTabInfo(dir, pane string, inPopup, tab bool, line int, files ...string) ClientInfo {
	abs := make([]string, len(files))
	for i, f := range files {
		abs[i] = filepath.Join(dir, f)
	}
	return ClientInfo{ID: 9, Pane: pane, WorkDir: dir, Files: abs, Line: line, Remote: true, RemoteTab: tab, InPopup: inPopup}
}

// firstTabs は、最初の client（client 1）のタブのファイル名を、並びの順に返す。
func (h *harness) firstTabs() []string {
	return strings.Fields(h.tabNames(0))
}

// expectClosed は、ポップアップを閉じた（want が空でなければそのペインの）ことを確かめる。want が空なら閉じないことを確かめる。
func expectClosed(t *testing.T, closed chan string, want string) {
	t.Helper()
	if want == "" {
		select {
		case p := <-closed:
			t.Errorf("ポップアップを閉じた: %q", p)
		case <-time.After(200 * time.Millisecond):
		}
		return
	}
	select {
	case p := <-closed:
		if p != want {
			t.Errorf("閉じたポップアップのペイン = %q, want %q", p, want)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ポップアップを閉じない")
	}
}

// -remote-tab（FR-355）の編集の client が :terminal.popup のポップアップの中で、下の client（同じペインのポップアップの外の client）が
// 開いていないファイルを開かせると、Attach は client を繋がずに ErrHandedOver を返し、そのファイルを下の client のタブに開いて
// カーソルのあるタブにし（+{行番号} があればその行へ）、ポップアップを閉じる。無いファイルは新しいファイルのタブにする。
// 複数のファイルは渡した順に下の client のタブに開き、最初のファイルを見せる。下の client が開いているファイルは -remote と同じく移る。
//
// req: FR-355
func TestRemoteTabOpensBelow(t *testing.T) {
	h, dir, closed := remoteTabHarness(t)
	clients := func() int {
		var n int
		h.e.do(func() { n = len(h.clients()) })
		return n
	}

	err := h.e.Attach(&exitTerm{fakeTerm: newFakeTerm()}, remoteTabInfo(dir, "%1", true, true, 2, "c.txt"))
	if !errors.Is(err, ErrHandedOver) {
		t.Fatalf("Attach = %v, want ErrHandedOver", err)
	}
	if n := clients(); n != 1 {
		t.Errorf("client の数 = %d, want 1（繋がない）", n)
	}
	if got := h.curName(1); got != "c.txt" {
		t.Errorf("client 1 のタブ = %s, want c.txt", got)
	}
	if got := h.firstTabs(); !slices.Contains(got, "c.txt") {
		t.Errorf("client 1 のタブの並び = %q, want c.txt を含む", got)
	}
	if got := h.cursorOf("c.txt"); got != (buffer.Position{Line: 1, Byte: 2}) {
		t.Errorf("c.txt のカーソル = %+v, want 2 行目の最初の空白でない文字", got)
	}
	if msg := h.clientMessage(1); !strings.Contains(msg, "-remote-tab で c.txt を開きました") {
		t.Errorf("client 1 のメッセージ = %q", msg)
	}
	expectClosed(t, closed, "%1")

	// 無いファイルと、下の client が開いていないファイルの組: 渡した順にタブに開き、最初のファイルを見せる。
	err = h.e.Attach(&exitTerm{fakeTerm: newFakeTerm()}, remoteTabInfo(dir, "%1", true, true, 0, "new.txt", "e.txt", "a.txt"))
	if !errors.Is(err, ErrHandedOver) {
		t.Fatalf("複数のファイルの Attach = %v, want ErrHandedOver", err)
	}
	if got := h.curName(1); got != "new.txt" {
		t.Errorf("複数のファイルの後の client 1 のタブ = %s, want new.txt", got)
	}
	if got := h.firstTabs(); !slices.Contains(got, "new.txt") || !slices.Contains(got, "e.txt") {
		t.Errorf("client 1 のタブの並び = %q, want new.txt と e.txt を含む", got)
	}
	if got := h.bufferText("new.txt"); got != "" {
		t.Errorf("new.txt = %q, want 空", got)
	}
	expectClosed(t, closed, "%1")

	// 下の client が開いているファイルは、-remote と同じく移る。
	if err = h.e.Attach(&exitTerm{fakeTerm: newFakeTerm()}, remoteTabInfo(dir, "%1", true, true, 0, "b.txt")); !errors.Is(err, ErrHandedOver) {
		t.Fatalf("開いているファイルの Attach = %v, want ErrHandedOver", err)
	}
	if got := h.curName(1); got != "b.txt" {
		t.Errorf("client 1 のタブ = %s, want b.txt", got)
	}
	expectClosed(t, closed, "%1")
	if n := clients(); n != 1 {
		t.Errorf("client の数 = %d, want 1", n)
	}
}

// -remote-tab（FR-355）で、下の client が問いに答えている途中なら、-remote で移れないときと同じく、何も開かず、ポップアップも閉じずに、
// 理由の誤りで断る。開けないファイル（ディレクトリ）を含むときも、何も開かずに断る。
//
// req: FR-355
func TestRemoteTabBlocked(t *testing.T) {
	h, dir, closed := remoteTabHarness(t)
	nbufs := func() int {
		var n int
		h.e.do(func() { n = len(h.e.bufs) })
		return n
	}
	before := nbufs()

	h.e.do(func() { h.e.confirming.prompt = &prompt{text: "q", answer: func(editcmd.Key) bool { return true }} })
	err := h.e.Attach(&exitTerm{fakeTerm: newFakeTerm()}, remoteTabInfo(dir, "%1", true, true, 0, "c.txt"))
	if err == nil || errors.Is(err, ErrHandedOver) || !strings.Contains(err.Error(), "問いに答えている途中なので開けません") {
		t.Errorf("問いの途中の Attach = %v, want 開けない理由の誤り", err)
	}
	if got := h.curName(1); got != "a.txt" {
		t.Errorf("問いの途中の client 1 のタブ = %s, want a.txt のまま", got)
	}
	if n := nbufs(); n != before {
		t.Errorf("問いの途中のバッファの数 = %d, want %d（開かない）", n, before)
	}
	expectClosed(t, closed, "")
	h.e.do(func() { h.e.confirming.prompt = nil })

	err = h.e.Attach(&exitTerm{fakeTerm: newFakeTerm()}, remoteTabInfo(dir, "%1", true, true, 0, "c.txt", "sub"))
	if err == nil || errors.Is(err, ErrHandedOver) || !strings.Contains(err.Error(), "sub を開けません: ディレクトリです") {
		t.Errorf("ディレクトリの Attach = %v, want 開けない理由の誤り", err)
	}
	if n := nbufs(); n != before {
		t.Errorf("ディレクトリの後のバッファの数 = %d, want %d（c.txt も開かない）", n, before)
	}
	expectClosed(t, closed, "")

	// 読む権限の無いファイルを含むときも、前のファイル（c.txt）を開かずに断る（PR #516 のレビューの必須）。
	if os.Geteuid() == 0 {
		t.Skip("root ではファイルのモードで読みを禁止できない")
	}
	secret := filepath.Join(dir, "secret.txt")
	if err = os.WriteFile(secret, []byte("s\n"), 0o000); err != nil {
		t.Fatal(err)
	}
	err = h.e.Attach(&exitTerm{fakeTerm: newFakeTerm()}, remoteTabInfo(dir, "%1", true, true, 0, "c.txt", "secret.txt"))
	if err == nil || errors.Is(err, ErrHandedOver) || !strings.Contains(err.Error(), "secret.txt を開けません") {
		t.Errorf("読めないファイルの Attach = %v, want 開けない理由の誤り", err)
	}
	if err != nil && strings.Count(err.Error(), "開け") != 1 {
		t.Errorf("誤りの文 = %q, want 「開けません」が 1 回", err)
	}
	if n := nbufs(); n != before {
		t.Errorf("読めないファイルの後のバッファの数 = %d, want %d（c.txt も開かない）", n, before)
	}
	if got := h.curName(1); got != "a.txt" {
		t.Errorf("読めないファイルの後の client 1 のタブ = %s, want a.txt のまま", got)
	}
	expectClosed(t, closed, "")
}

// -remote-tab（FR-355）で、最初のファイルが別のペインの client のタブで、ほかに誰のタブでもないファイルがあるときは、
// 誰のタブでもないファイルを下の client（ポップアップのペインの client）のタブに開き、最初のファイルをその別のペインの client に見せる。
// ポップアップを閉じてから、そのペインへフォーカスを移す（PR #516 のレビューの推奨 2）。
//
// req: FR-355
func TestRemoteTabFirstInOtherPane(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "a\n", "c.txt": "c\n", "o.txt": "o1\n  o2\n"})
	closed := make(chan string, 4)
	type focus struct{ from, to string }
	focused := make(chan focus, 4)
	h := start(t, Config{
		WorkDir:       dir,
		CloseRunPopup: func(from string) error { closed <- from; return nil },
		FocusPane:     func(from, to string) error { focused <- focus{from, to}; return nil },
	}, "a.txt")
	h.e.do(func() { h.clients()[0].info = ClientInfo{ID: 1, Pane: "%1"} })
	h.attach(ClientInfo{ID: 2, Pane: "%2", WorkDir: dir, Files: []string{filepath.Join(dir, "o.txt")}})
	h.settle()

	err := h.e.Attach(&exitTerm{fakeTerm: newFakeTerm()}, remoteTabInfo(dir, "%1", true, true, 2, "o.txt", "c.txt"))
	if !errors.Is(err, ErrHandedOver) {
		t.Fatalf("Attach = %v, want ErrHandedOver", err)
	}
	if got := h.curName(2); got != "o.txt" {
		t.Errorf("client 2 のタブ = %s, want o.txt", got)
	}
	if got := h.cursorOf("o.txt"); got != (buffer.Position{Line: 1, Byte: 2}) {
		t.Errorf("o.txt のカーソル = %+v, want 2 行目の最初の空白でない文字", got)
	}
	if got := h.firstTabs(); !slices.Contains(got, "c.txt") {
		t.Errorf("client 1 のタブの並び = %q, want c.txt を含む（下の client に開く）", got)
	}
	if got := strings.Fields(h.tabNames(1)); slices.Contains(got, "c.txt") {
		t.Errorf("client 2 のタブの並び = %q, want c.txt を含まない", got)
	}
	expectClosed(t, closed, "%1")
	select {
	case f := <-focused:
		if f != (focus{"%1", "%2"}) {
			t.Errorf("フォーカスの移動 = %+v, want %%1 から %%2", f)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("フォーカスを移さない")
	}
}

// 下の client が分からないとき（ポップアップの外で呼んだ、下のペインに client がいない）の -remote-tab（FR-355）と、
// ポップアップの中の -remote（GIT_EDITOR。FR-342）は、開いていないファイルを今までどおりその場で開く（client を繋ぐ）。
//
// req: FR-342, FR-355
func TestRemoteTabFallback(t *testing.T) {
	for _, tt := range []struct {
		name    string
		pane    string
		inPopup bool
		tab     bool
	}{
		{"ポップアップの外の -remote-tab", "%1", false, true},
		{"下の client のいないポップアップの -remote-tab", "%7", true, true},
		{"ポップアップの中の -remote", "%1", true, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h, dir, closed := remoteTabHarness(t)
			info := remoteTabInfo(dir, tt.pane, tt.inPopup, tt.tab, 0, "c.txt")
			p := h.attach(info)
			h.settle()
			if got := h.curName(9); got != "c.txt" {
				t.Errorf("繋いだ client のタブ = %s, want c.txt", got)
			}
			if got := h.firstTabs(); slices.Contains(got, "c.txt") {
				t.Errorf("client 1 のタブの並び = %q, want c.txt を含まない", got)
			}
			if got := p.term.exits(); len(got) != 0 {
				t.Errorf("繋いだ client が終わった: %q", got)
			}
			expectClosed(t, closed, "")
		})
	}
}
