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
				pos = bs.view.state.Cursor()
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
	h.e.do(func() { h.clients()[0].info = ClientInfo{ID: 1, Pane: "%1"} })
	h.keys(":e b.txt<CR>:e a.txt<CR>")
	h.settle()
	if got := h.curName(1); got != "a.txt" {
		t.Fatalf("client 1 のタブ = %s", got)
	}
	clients := func() int {
		var n int
		h.e.do(func() { n = len(h.clients()) })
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
			if m := h.e.findPath(filepath.Join(dir, name)).view.state.Mode(); m != command.ModeNormal {
				t.Errorf("%s のモード = %v, want ノーマルモード", name, m)
			}
		}
	})
	if got := h.bufferText("a.txt"); got != "xa" {
		t.Errorf("a.txt = %q, want 入力の途中の x を残す", got)
	}
	<-closed

	// client 1 が問いに答えている途中なら移れないので、ポップアップを閉じずに、理由の誤りで断る。
	h.e.do(func() { h.e.confirming.prompt = &prompt{text: "q", answer: func(editcmd.Key) bool { return true }} })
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
	h.e.do(func() { h.e.confirming.prompt = nil })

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

// remoteHarness は、client 1（ペイン %1）が a.txt と b.txt をタブに持つエディタを起動する。
func remoteHarness(t *testing.T) (*harness, string) {
	t.Helper()
	dir := writeFiles(t, map[string]string{"a.txt": "one\ntwo\nthree\nfour\n", "b.txt": "b1\nb2\nb3\n", "c.txt": "c1\nc2\n"})
	h := start(t, Config{WorkDir: dir, CloseRunPopup: func(string) error { return nil }}, "a.txt")
	h.e.do(func() { h.clients()[0].info = ClientInfo{ID: 1, Pane: "%1"} })
	h.keys(":e b.txt<CR>:e a.txt<CR>")
	h.settle()
	return h, dir
}

// remoteTo は、ペイン %1 のポップアップの中から -remote で files を開かせる。
func (h *harness) remoteTo(dir string, line int, files ...string) error {
	abs := make([]string, len(files))
	for i, f := range files {
		abs[i] = filepath.Join(dir, f)
	}
	return h.e.Attach(&exitTerm{fakeTerm: newFakeTerm()}, ClientInfo{ID: 9, Pane: "%1", WorkDir: dir, Files: abs, Line: line, Remote: true})
}

// modeOf は、ファイル名が name のバッファのモードと、キーの列の途中かを返す。
func (h *harness) modeOf(name string) (command.Mode, bool) {
	var m command.Mode
	var pending bool
	h.e.do(func() {
		for _, bs := range h.e.bufs {
			if filepath.Base(bs.path) == name {
				m, pending = bs.view.state.Mode(), bs.view.state.Pending()
			}
		}
	})
	return m, pending
}

// -remote で移る（FR-342）ときは、移る先の client の、元のタブと移った先のタブの両方の入力の途中の状態を、<Esc> を打ったのと同じく捨てる
// （打ちかけのオペレーター、回数、コマンドライン、インサートモード）。捨てないと、移った後の最初のキーで見ていない位置を書き換える
// （PR #505 の再レビューの必須 1）。
//
// req: FR-342
func TestRemoteHandOverEscapesInput(t *testing.T) {
	for _, tt := range []struct {
		name    string
		keys    string // client 1 で、移る前に打つキー
		to      string // -remote で開くファイル
		line    int
		after   string // 移った後に client 1 で打つキー
		file    string // 確かめるファイル
		want    string
		wantCur buffer.Position
	}{
		{"同じタブの 2d", "2d", "a.txt", 3, "j", "a.txt", "one\ntwo\nthree\nfour", buffer.Position{Line: 3}},
		{"同じタブの回数 5", "5", "a.txt", 1, "x", "a.txt", "ne\ntwo\nthree\nfour", buffer.Position{}},
		{"同じタブのコマンドライン", ":s/one/Q/", "a.txt", 3, "<CR>", "a.txt", "one\ntwo\nthree\nfour", buffer.Position{Line: 2}},
		{"同じタブのインサートモード", "AXY", "a.txt", 0, "", "a.txt", "oneXY\ntwo\nthree\nfour", buffer.Position{Byte: 4}},
		{"別のタブの 2d", "<Tab>2d", "a.txt", 0, "<Tab>j", "b.txt", "b1\nb2\nb3", buffer.Position{Line: 1}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h, dir := remoteHarness(t)
			h.keys(tt.keys)
			h.settle()
			if err := h.remoteTo(dir, tt.line, tt.to); !errors.Is(err, ErrHandedOver) {
				t.Fatalf("Attach = %v, want ErrHandedOver", err)
			}
			for _, name := range []string{"a.txt", "b.txt"} {
				if m, pending := h.modeOf(name); m != command.ModeNormal || pending {
					t.Errorf("移った後の %s のモード = %v、キーの列の途中 = %v, want ノーマルモードで途中でない", name, m, pending)
				}
			}
			h.keys(tt.after)
			h.settle()
			if got := h.bufferText(tt.file); got != tt.want {
				t.Errorf("%s = %q, want %q", tt.file, got, tt.want)
			}
			if got := h.cursorOf(tt.file); got != tt.wantCur {
				t.Errorf("%s のカーソル = %+v, want %+v", tt.file, got, tt.wantCur)
			}
		})
	}
}

// マクロの記録中に -remote で移ると、捨てた入力の <Esc> も記録に入り、記録は実際の編集と同じになる（PR #505 の再レビューの推奨 1）。
// マクロの再生が外部のコマンドを待っている途中は移らず（理由の誤りで断る）、待ちが終わった後に再生の残りが続く。
//
// req: FR-342
func TestRemoteHandOverMacro(t *testing.T) {
	h, dir := remoteHarness(t)
	h.keys("qaiZ")
	h.settle()
	if err := h.remoteTo(dir, 0, "a.txt"); !errors.Is(err, ErrHandedOver) {
		t.Fatalf("Attach = %v, want ErrHandedOver", err)
	}
	h.keys("AW<Esc>q")
	h.settle()
	h.e.do(func() {
		if r, _ := h.cur().state.Registers().Get('a'); r.Text != "iZ\x1bAW\x1b" {
			t.Errorf("\"a = %q, want iZ<Esc>AW<Esc>", r.Text)
		}
	})
	if got := h.bufferText("a.txt"); got != "ZoneW\ntwo\nthree\nfour" {
		t.Errorf("a.txt = %q", got)
	}

	// 再生の途中で外部のコマンドを待つ。
	h.e.do(func() {
		h.cur().state.Registers().Set('q', command.Register{Text: ":r !touch started; while [ ! -e go ]; do sleep 0.01; done\rx"})
	})
	h.keys("gg@q")
	h.eventually("外部のコマンドの起動", func() bool {
		_, err := os.Stat(filepath.Join(dir, "started"))
		return err == nil
	})
	err := h.remoteTo(dir, 0, "b.txt")
	if err == nil || errors.Is(err, ErrHandedOver) || !strings.Contains(err.Error(), "移れません") {
		t.Errorf("再生の待ちの途中の Attach = %v, want 移れない理由の誤り", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "go"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	// 再生の残りの x が 1 文字消す。
	before := len("ZoneW\ntwo\nthree\nfour")
	h.eventually("再生の残り", func() bool { return len(h.e.findPath(filepath.Join(dir, "a.txt")).buf.Text()) == before-1 })
	if got := h.curName(1); got != "a.txt" {
		t.Errorf("再生の後のタブ = %s, want a.txt（移っていない）", got)
	}
}

// 待つだけの client（FR-83）のファイルへ移るときも、元のタブと開いたファイルの入力の途中の状態を捨てる（main からあった穴。PR #505 の再レビュー）。
//
// req: FR-83
func TestWaitEscapesInput(t *testing.T) {
	h, dir := remoteHarness(t)
	h.keys("2d")
	h.settle()
	cancel, err := h.e.Wait(t.Context(), WaitInfo{Files: []string{filepath.Join(dir, "c.txt")}, Parent: 1, Done: func(string) {}})
	if err != nil {
		t.Fatal(err)
	}
	defer cancel()
	h.keys("<S-Tab>j")
	h.settle()
	if got := h.bufferText("a.txt"); got != "one\ntwo\nthree\nfour" {
		t.Errorf("a.txt = %q, want 2d を捨てたので変わらない", got)
	}
}

// -remote（FR-342）は、symlink をたどった先のパスの文字列で比べる。下の client が symlink のディレクトリの下のパスで開いたファイルを、
// たどった先のパス（lazygit が渡す形）で開かせると、そのタブへ移る（PR #505 のレビューの必須 2）。
// inode では比べないので、置き換えられたファイルの inode を使い回した別のファイルと、ハードリンクは、同じファイルとして扱わず、
// ふつうに開く経路（:e）も -remote も、main と同じく別のバッファで開く（PR #505 の 2 回目の再レビュー）。
//
// req: FR-342
func TestRemoteResolvedPath(t *testing.T) {
	h, dir := remoteHarness(t)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	// 下の client は symlink のディレクトリの下のパスで c.txt を開く。
	h.keys(":e " + filepath.Join(link, "c.txt") + "<CR>:e a.txt<CR>")
	h.settle()
	if err := h.remoteTo(dir, 2, "c.txt"); !errors.Is(err, ErrHandedOver) {
		t.Fatalf("たどった先のパスの Attach = %v, want ErrHandedOver", err)
	}
	if got := h.curName(1); got != "c.txt" {
		t.Errorf("たどった先のパスの後の client 1 のタブ = %s, want c.txt", got)
	}

	// ハードリンクは別のファイル: :e は新しいバッファで開き、-remote は渡さずに繋ぐ。
	if err := os.Link(filepath.Join(dir, "b.txt"), filepath.Join(dir, "hard.txt")); err != nil {
		t.Fatal(err)
	}
	nbufs := func() int {
		var n int
		h.e.do(func() { n = len(h.e.bufs) })
		return n
	}
	before := nbufs()
	if err := h.remoteTo(dir, 0, "hard.txt"); err != nil {
		t.Fatalf("ハードリンクの Attach = %v, want 繋ぐ", err)
	}
	h.settle()
	if n := nbufs(); n != before+1 {
		t.Errorf("ハードリンクの -remote の後のバッファの数 = %d, want %d（別のバッファ）", n, before+1)
	}

	// 未保存のバッファのファイルを外で置き換えた（新しいファイルを書いて rename）後に作ったファイルは、
	// 古い inode を使い回しても、そのファイルとして開く。
	h.keys(":e a.txt<CR>Aedit<Esc>")
	h.settle()
	tmp := filepath.Join(dir, "t")
	if err := os.WriteFile(tmp, []byte("one\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, filepath.Join(dir, "a.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "n1.txt"), []byte("NEW\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	h.keys(":e n1.txt<CR>")
	h.settle()
	if got := h.curName(1); got != "n1.txt" {
		t.Errorf(":e n1.txt の後のタブ = %s, want n1.txt", got)
	}
	if got := h.bufferText("n1.txt"); got != "NEW" {
		t.Errorf("n1.txt = %q, want NEW", got)
	}
}

// 移るときの入力の捨て方は、利用者の keymap を通さない（PR #505 の 2 回目の再レビュー）。insert の <Esc> に <Esc>:w<CR> を割り当てていても、
// 打ちかけの中身を書き出さない。jk の j のような keymap の並びの途中のキーは捨てる（使い方に書いた）。
//
// req: FR-342
func TestRemoteHandOverIgnoresKeymap(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "one\ntwo\n"})
	h := start(t, Config{
		WorkDir: dir, CloseRunPopup: func(string) error { return nil },
		Keymap: map[string]map[string]string{"insert": {"<Esc>": "<Esc>:w<CR>"}},
	}, "a.txt")
	h.e.do(func() { h.clients()[0].info = ClientInfo{ID: 1, Pane: "%1"} })
	h.keys("AXY")
	h.settle()
	if err := h.remoteTo(dir, 2, "a.txt"); !errors.Is(err, ErrHandedOver) {
		t.Fatalf("Attach = %v, want ErrHandedOver", err)
	}
	if m, pending := h.modeOf("a.txt"); m != command.ModeNormal || pending {
		t.Errorf("移った後のモード = %v、途中 = %v, want ノーマルモード", m, pending)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "a.txt")); err != nil || string(b) != "one\ntwo\n" {
		t.Errorf("ディスクの a.txt = %q, %v, want 書き出さない", b, err)
	}
	if got := h.bufferText("a.txt"); got != "oneXY\ntwo" {
		t.Errorf("a.txt のバッファ = %q", got)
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
