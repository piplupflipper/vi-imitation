package editor

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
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
// 移ったら Config.CloseRunPopup で -remote の client のペインの上のポップアップを閉じ、その client が別のペインならそのペインへフォーカスを移す。
// その client が入力の途中でも移り、どちらのタブもノーマルモードにする。問いに答えている途中なら、移らず、閉じずに、理由の誤りで断る。
// ファイルは実体で比べる（symlink のディレクトリの下のパスでも移る）。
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
	// 別のペインへ移るときも、-remote の client のペインの上のポップアップを閉じてから、フォーカスを移す
	// （tmux のポップアップは画面全体を覆う。PR #505 のレビューの必須 4）。
	select {
	case p := <-closed:
		if p != "%2" {
			t.Errorf("閉じたポップアップのペイン = %q, want %%2（-remote の client のペイン）", p)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("別のペインへ移るときにポップアップを閉じない")
	}
	select {
	case f := <-focused:
		if f != (focus{"%2", "%1"}) {
			t.Errorf("フォーカスの移動 = %+v", f)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("フォーカスを移さない")
	}

	// client 1 がインサートモードでも、待つだけの client のファイルと同じく移り、どちらのタブもノーマルモードにする
	// （PR #505 のレビューの必須 3）。
	h.keys("ix")
	h.settle()
	err = h.e.Attach(&exitTerm{fakeTerm: newFakeTerm()}, ClientInfo{ID: 4, Pane: "%1", WorkDir: dir, Files: []string{filepath.Join(dir, "b.txt")}, Line: 3, Remote: true})
	if !errors.Is(err, ErrHandedOver) {
		t.Fatalf("入力の途中の Attach = %v, want ErrHandedOver", err)
	}
	if got := h.curName(1); got != "b.txt" {
		t.Errorf("入力の途中の client 1 のタブ = %s, want b.txt", got)
	}
	if got := h.cursorOf("b.txt"); got != (buffer.Position{Line: 2, Byte: 0}) {
		t.Errorf("入力の途中の b.txt のカーソル = %+v, want 3 行目", got)
	}
	h.e.do(func() {
		for _, name := range []string{"a.txt", "b.txt"} {
			if m := h.e.findPath(filepath.Join(dir, name)).state.Mode(); m != command.ModeNormal {
				t.Errorf("%s のモード = %v, want ノーマルモード", name, m)
			}
		}
	})
	if got := h.bufferText("a.txt"); got != "xa" {
		t.Errorf("a.txt = %q, want 入力の途中の x を残す", got)
	}
	<-closed

	// client 1 が問いに答えている途中なら移れないので、ポップアップを閉じずに、理由の誤りで断る。
	h.e.do(func() { h.e.prompt = &prompt{text: "q", answer: func(editcmd.Key) bool { return true }} })
	err = h.e.Attach(&exitTerm{fakeTerm: newFakeTerm()}, ClientInfo{ID: 6, Pane: "%1", WorkDir: dir, Files: []string{filepath.Join(dir, "a.txt")}, Remote: true})
	if err == nil || errors.Is(err, ErrHandedOver) || !strings.Contains(err.Error(), "移れません") {
		t.Errorf("問いの途中の Attach = %v, want 移れない理由の誤り", err)
	}
	if got := h.curName(1); got != "b.txt" {
		t.Errorf("問いの途中の client 1 のタブ = %s, want b.txt のまま", got)
	}
	select {
	case p := <-closed:
		t.Errorf("移れないのにポップアップを閉じた: %q", p)
	case <-time.After(200 * time.Millisecond):
	}
	h.e.do(func() { h.e.prompt = nil })

	// symlink のディレクトリの下のパス（lazygit が渡す、symlink をたどった先の形の逆）でも、同じファイルのタブへ移る
	// （実体で比べる。PR #505 のレビューの必須 2）。
	link := filepath.Join(t.TempDir(), "link")
	if err = os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	err = h.e.Attach(&exitTerm{fakeTerm: newFakeTerm()}, ClientInfo{ID: 7, Pane: "%1", WorkDir: link, Files: []string{filepath.Join(link, "a.txt")}, Remote: true})
	if !errors.Is(err, ErrHandedOver) {
		t.Fatalf("symlink のパスの Attach = %v, want ErrHandedOver", err)
	}
	if got := h.curName(1); got != "a.txt" {
		t.Errorf("symlink のパスの後の client 1 のタブ = %s, want a.txt", got)
	}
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

// 1 つのファイルは 1 つのバッファで開く（FR-64）。symlink（ファイルの symlink と、symlink のディレクトリの下のパス）で開いても、
// 実体が同じファイルのバッファへ移り、2 つ目のバッファを作らない（Vim 9.1 と同じ）。別の client のタブなら、起動の引数でも開かずに飛ばす。
//
// req: FR-64
func TestSymlinkSameBuffer(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n"})
	if err := os.Symlink("a.txt", filepath.Join(dir, "link.txt")); err != nil {
		t.Fatal(err)
	}
	linkDir := filepath.Join(t.TempDir(), "d")
	if err := os.Symlink(dir, linkDir); err != nil {
		t.Fatal(err)
	}
	h := start(t, Config{WorkDir: dir}, "a.txt")
	h.e.do(func() { h.e.clients[0].info = ClientInfo{ID: 1} })
	nbufs := func() int {
		var n int
		h.e.do(func() { n = len(h.e.bufs) })
		return n
	}
	h.keys(":e b.txt<CR>:e link.txt<CR>")
	h.settle()
	if got, n := h.curName(1), nbufs(); got != "a.txt" || n != 2 {
		t.Errorf(":e link.txt の後のタブ = %s、バッファの数 = %d, want a.txt と 2", got, n)
	}
	h.keys(":e " + filepath.Join(linkDir, "b.txt") + "<CR>")
	h.settle()
	if got, n := h.curName(1), nbufs(); got != "b.txt" || n != 2 {
		t.Errorf("symlink のディレクトリの下の :e の後のタブ = %s、バッファの数 = %d, want b.txt と 2", got, n)
	}
	h.attach(ClientInfo{ID: 2, WorkDir: dir, Files: []string{filepath.Join(dir, "link.txt"), filepath.Join(linkDir, "b.txt")}})
	h.settle()
	if n := nbufs(); n != 3 {
		t.Errorf("別の client の起動の引数の後のバッファの数 = %d, want 3（2 つとも飛ばして空のタブ）", n)
	}
}
