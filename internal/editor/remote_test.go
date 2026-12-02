package editor

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
)

// cursorOf は、ファイル名が name のバッファのカーソルの位置を返す。
func (h *harness) cursorOf(name string) buffer.Position {
	var pos buffer.Position
	h.e.do(func() {
		for _, bs := range h.e.bufs {
			if filepath.Base(bs.path) == name {
				pos = bs.state.Cursor()
			}
		}
	})
	return pos
}

// curName は、識別子 id の client のカーソルのあるタブのファイル名を返す。
func (h *harness) curName(id ClientID) string {
	var name string
	h.e.do(func() {
		if cur := h.e.viewOf(h.e.findClient(id)).cur; cur != nil {
			name = filepath.Base(cur.path)
		}
	})
	return name
}

// -remote の編集の client（FR-342）が開こうとしたファイルがすべて別の client のタブなら、Attach は client を繋がずに ErrHandedOver を返し、
// そのタブの client のカーソルのあるタブを最初のファイルにする（+{行番号} があれば、その行の最初の空白でない文字へ。FR-344）。
// -remote の client のペインがその client と同じ（ポップアップの中）なら Config.CloseRunPopup でそのペインのポップアップを閉じ、
// 違えば FR-63 と同じくそのペインへフォーカスを移す。
// その client が入力の途中なら、タブもカーソルも替えずにメッセージで知らせる。
// 開いていないファイルを含むか、ファイルを渡していなければ、-remote でない client と同じく繋ぐ。
//
// req: FR-342, FR-344
func TestRemoteHandOver(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "a\n", "b.txt": "one\n  two\nthree\n", "c.txt": "c\n"})
	closed := make(chan string, 4)
	type focus struct{ from, to string }
	focused := make(chan focus, 4)
	h := start(t, Config{
		WorkDir:       dir,
		CloseRunPopup: func(from string) error { closed <- from; return nil },
		FocusPane:     func(from, to string) error { focused <- focus{from, to}; return nil },
	}, "a.txt")
	h.e.do(func() { h.e.clients[0].info = ClientInfo{ID: 1, Pane: "%1"} })
	h.keys(":e b.txt<CR>:e a.txt<CR>")
	h.settle()
	if got := h.curName(1); got != "a.txt" {
		t.Fatalf("client 1 のタブ = %s", got)
	}
	clients := func() int {
		var n int
		h.e.do(func() { n = len(h.e.clients) })
		return n
	}

	// 同じペイン（ポップアップの中）からの -remote +2 b.txt: 繋がずに、client 1 のタブを b.txt の 2 行目にし、ポップアップを閉じる。
	term := &exitTerm{fakeTerm: newFakeTerm()}
	err := h.e.Attach(term, ClientInfo{ID: 2, Pane: "%1", WorkDir: dir, Files: []string{filepath.Join(dir, "b.txt")}, Line: 2, Remote: true})
	if !errors.Is(err, ErrHandedOver) {
		t.Fatalf("Attach = %v, want ErrHandedOver", err)
	}
	if n := clients(); n != 1 {
		t.Errorf("client の数 = %d, want 1（繋がない）", n)
	}
	if got := h.curName(1); got != "b.txt" {
		t.Errorf("client 1 のタブ = %s, want b.txt", got)
	}
	if got := h.cursorOf("b.txt"); got != (buffer.Position{Line: 1, Byte: 2}) {
		t.Errorf("b.txt のカーソル = %+v, want 2 行目の最初の空白でない文字", got)
	}
	if msg := h.clientMessage(1); !strings.Contains(msg, "-remote で b.txt を開きました") {
		t.Errorf("client 1 のメッセージ = %q", msg)
	}
	select {
	case p := <-closed:
		if p != "%1" {
			t.Errorf("閉じたポップアップのペイン = %q, want %%1", p)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ポップアップを閉じない")
	}

	// 別のペインからの -remote a.txt: 繋がずに、client 1 のタブを a.txt にし、client 1 のペインへフォーカスを移す。ポップアップは閉じない。
	err = h.e.Attach(&exitTerm{fakeTerm: newFakeTerm()}, ClientInfo{ID: 3, Pane: "%2", WorkDir: dir, Files: []string{filepath.Join(dir, "a.txt")}, Remote: true})
	if !errors.Is(err, ErrHandedOver) {
		t.Fatalf("別のペインからの Attach = %v, want ErrHandedOver", err)
	}
	if got := h.curName(1); got != "a.txt" {
		t.Errorf("client 1 のタブ = %s, want a.txt", got)
	}
	select {
	case f := <-focused:
		if f != (focus{"%2", "%1"}) {
			t.Errorf("フォーカスの移動 = %+v", f)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("フォーカスを移さない")
	}
	select {
	case p := <-closed:
		t.Errorf("別のペインからなのにポップアップを閉じた: %q", p)
	default:
	}

	// client 1 が入力の途中なら、タブもカーソルも替えずに知らせる。
	h.keys("i")
	h.settle()
	err = h.e.Attach(&exitTerm{fakeTerm: newFakeTerm()}, ClientInfo{ID: 4, Pane: "%1", WorkDir: dir, Files: []string{filepath.Join(dir, "b.txt")}, Line: 3, Remote: true})
	if !errors.Is(err, ErrHandedOver) {
		t.Fatalf("入力の途中の Attach = %v, want ErrHandedOver", err)
	}
	if got := h.curName(1); got != "a.txt" {
		t.Errorf("入力の途中の client 1 のタブ = %s, want a.txt のまま", got)
	}
	if got := h.cursorOf("b.txt"); got != (buffer.Position{Line: 1, Byte: 2}) {
		t.Errorf("入力の途中の b.txt のカーソル = %+v, want 動かさない", got)
	}
	if msg := h.clientMessage(1); !strings.Contains(msg, "入力の途中なのでタブは替えません") {
		t.Errorf("入力の途中の client 1 のメッセージ = %q", msg)
	}
	h.keys("<Esc>")
	h.settle()
	<-closed

	// 開いていないファイル（c.txt）を含めば、-remote でない client と同じく繋ぎ、c.txt をその client のタブにして +{行番号} を当てる。
	// client 1 のタブの a.txt は開かずに飛ばす（FR-62）。
	p := h.attach(ClientInfo{ID: 5, Pane: "%1", WorkDir: dir, Files: []string{filepath.Join(dir, "a.txt"), filepath.Join(dir, "c.txt")}, Line: 9, Remote: true})
	h.settle()
	if n := clients(); n != 2 {
		t.Errorf("client の数 = %d, want 2", n)
	}
	if got := h.curName(5); got != "c.txt" {
		t.Errorf("client 5 のタブ = %s, want c.txt", got)
	}
	if got := h.cursorOf("c.txt"); got != (buffer.Position{Line: 0, Byte: 0}) {
		t.Errorf("c.txt のカーソル = %+v, want 最後の行", got)
	}
	if got := p.term.exits(); len(got) != 0 {
		t.Errorf("繋いだ client が終わった: %q", got)
	}
	select {
	case p := <-closed:
		t.Errorf("繋いだのにポップアップを閉じた: %q", p)
	default:
	}
}

// -remote でない編集の client（FR-344）と待つだけの client（FR-83）も、+{行番号} で最初のタブのカーソルをその行に置く。
//
// req: FR-344
func TestStartLineAttachAndWait(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "a\n", "b.txt": "one\n\ttwo\nthree\n", "c.txt": "x\ny\n z\n"})
	h := start(t, Config{WorkDir: dir}, "a.txt")
	h.attach(ClientInfo{ID: 2, WorkDir: dir, Files: []string{filepath.Join(dir, "b.txt")}, Line: 2})
	h.settle()
	if got := h.cursorOf("b.txt"); got != (buffer.Position{Line: 1, Byte: 1}) {
		t.Errorf("b.txt のカーソル = %+v, want 2 行目の最初の空白でない文字", got)
	}
	cancel, err := h.e.Wait(t.Context(), WaitInfo{Files: []string{filepath.Join(dir, "c.txt")}, Parent: 1, Line: 3, Done: func(string) {}})
	if err != nil {
		t.Fatal(err)
	}
	defer cancel()
	if got := h.cursorOf("c.txt"); got != (buffer.Position{Line: 2, Byte: 1}) {
		t.Errorf("c.txt のカーソル = %+v, want 3 行目の最初の空白でない文字", got)
	}
}
