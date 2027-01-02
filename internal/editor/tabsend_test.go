package editor

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command/ex"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
)

// clientTabs は、h のエディタの i 番目の client のタブの並びを、カーソルのあるタブを [] で囲んで返す。
func clientTabs(h *harness, i int) string {
	var names []string
	h.e.do(func() {
		if i >= len(h.clients()) {
			names = []string{"<gone>"}
			return
		}
		v := h.clients()[i]
		cur := h.e.viewOf(v).cur
		for _, bs := range v.tabs {
			n := filepath.Base(bs.path)
			if bs == cur {
				n = "[" + n + "]"
			}
			names = append(names, n)
		}
	})
	return strings.Join(names, " ")
}

// clientMessage は、h のエディタの i 番目の client のメッセージの行を返す。
func clientMessage(h *harness, i int) string {
	var s string
	h.e.do(func() { s = h.e.viewOf(h.clients()[i]).message.Text })
	return s
}

// paneFocus は、Config.FocusPane で頼まれたフォーカスの移動である。
type paneFocus struct{ from, to string }

// startTabSend は、client 1（ペイン %1）で files を開いたエディタを、フォーカスの移動を focused へ記録する形で起動する。
func startTabSend(t *testing.T, dir string, focused chan paneFocus, files ...string) *harness {
	t.Helper()
	h := start(t, Config{WorkDir: dir, Extensions: fakeSpecs(t), FocusPane: func(from, to string) error {
		focused <- paneFocus{from, to}
		return nil
	}}, files...)
	h.e.do(func() { h.clients()[0].info = ClientInfo{ID: 1, Pane: "%1", WorkDir: dir} })
	return h
}

// waitFocus は、フォーカスの移動を 1 つ待ち、want と比べる。
func waitFocus(t *testing.T, focused chan paneFocus, want paneFocus) {
	t.Helper()
	select {
	case f := <-focused:
		if f != want {
			t.Errorf("フォーカスの移動 = %+v, want %+v", f, want)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("フォーカスを移さない")
	}
}

// :tab.send N は、カーソルのあるタブを client N のタブにする。中身、アンドゥの履歴、未保存の変更、カーソルの位置は変わらず、
// 拡張機能へは buffer/close も buffer/open も送り直さない。送り先ではカーソルのあるタブの右に置いて表示し、そのペインへフォーカスを移す。
// 送る元の client は裏のタブへ移り、裏のタブとジャンプリストから送ったバッファを除く。
//
// req: FR-408
func TestTabSendMovesTab(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "alpha\n", "b.txt": "beta\nbeta2\n", "c.txt": "gamma\n"})
	focused := make(chan paneFocus, 4)
	h := startTabSend(t, dir, focused, "a.txt", "b.txt")
	b := h.attach(ClientInfo{ID: 2, Pane: "%2", WorkDir: dir, Files: []string{filepath.Join(dir, "c.txt")}})
	h.keys(`\b`)
	h.eventually("拡張機能の起動", func() bool { return strings.HasPrefix(h.messageInLoop().Text, "bufs:") })

	// A の b.txt を変え（2 行目の先頭の 1 文字を消す）、G の前の位置をジャンプリストに残してから送る。
	h.keys("ggGx:tab.send 2<CR>")
	h.settle()
	if got := clientTabs(h, 0); got != "[a.txt]" {
		t.Errorf("A のタブ = %s", got)
	}
	if got := clientTabs(h, 1); got != "c.txt [b.txt]" {
		t.Errorf("B のタブ = %s", got)
	}
	waitFocus(t, focused, paneFocus{"%1", "%2"})
	if msg := clientMessage(h, 0); msg != "b.txt を client 2 へ送りました" {
		t.Errorf("A のメッセージ = %q", msg)
	}
	if msg := clientMessage(h, 1); msg != "client 1 から b.txt が届きました" {
		t.Errorf("B のメッセージ = %q", msg)
	}
	h.e.do(func() {
		v := h.e.viewOf(h.clients()[0])
		if v.alt != nil {
			t.Errorf("A の裏のタブ = %s, want なし", v.alt.path)
		}
		for _, j := range v.jumps {
			if bs := h.e.findBuffer(j.buf); bs != nil && filepath.Base(bs.path) == "b.txt" {
				t.Errorf("A のジャンプリストに b.txt が残った: %+v", v.jumps)
			}
		}
		bs := h.e.viewOf(h.clients()[1]).cur
		if !bs.buf.Modified() || bs.state.Cursor().Line != 1 {
			t.Errorf("送った b.txt: modified = %v, cursor = %+v", bs.buf.Modified(), bs.state.Cursor())
		}
	})
	b.keys("<C-l>")
	h.settle()
	if s := b.term.screen(); !strings.Contains(s, "b.txt [+]") {
		t.Errorf("B のタブの行に未保存の印が無い:\n%s", s)
	}
	// 送り先で u を打つと、送る前の変更が戻る。
	b.keys("u")
	h.settle()
	if got := h.bufferText("b.txt"); got != "beta\nbeta2" {
		t.Errorf("B の u の後の b.txt = %q", got)
	}
	// 送った後も、拡張機能へ buffer/close と buffer/open を送り直していない。
	b.keys(`\b`)
	h.eventually("送った後の記録", func() bool {
		return strings.HasPrefix(h.e.viewOf(h.clients()[1]).message.Text, "bufs:")
	})
	if got := clientMessage(h, 1); got != "bufs: open 1 a.txt, open 2 b.txt, open 3 c.txt" {
		t.Errorf("buffer/open と buffer/close の記録 = %q", got)
	}
	// A の :ls では、b.txt は client 2 のタブとして出る。
	h.e.do(func() {
		var list string
		h.e.withView(h.clients()[0], func(e session) { list = e.bufferList() })
		if !strings.Contains(list, `"b.txt"                        line 2 [client 2]`) {
			t.Errorf("A の :ls:\n%s", list)
		}
	})

	// 最後のタブを送ると、その client は終わる（FR-114）。
	h.keys(":tab.send<CR>")
	h.settle()
	h.eventually("A の終わり", func() bool { return len(h.clients()) == 1 })
	if got := clientTabs(h, 0); got != "c.txt b.txt [a.txt]" {
		t.Errorf("A の最後のタブを送った後の B のタブ = %s", got)
	}
}

// :tab.sendall N は、client のすべてのタブを、並びの順のまま client N のカーソルのあるタブの右へ送り、送る元の client を終える。
// 送り先では、送る元のカーソルのあるタブを表示する。送り先を省けば、ほかの編集の client が 1 つならそれへ送る。
//
// req: FR-409
func TestTabSendAll(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "A\n", "b.txt": "B\n", "c.txt": "C\n", "d.txt": "D\n", "e.txt": "E\n"})
	focused := make(chan paneFocus, 4)
	h := startTabSend(t, dir, focused, "a.txt", "b.txt", "c.txt")
	b := h.attach(ClientInfo{ID: 2, Pane: "%2", WorkDir: dir, Files: []string{filepath.Join(dir, "d.txt"), filepath.Join(dir, "e.txt")}})
	h.keys("<S-Tab>yy")
	h.settle()
	if got := clientTabs(h, 0); got != "a.txt [b.txt] c.txt" {
		t.Fatalf("A のタブ = %s", got)
	}
	h.keys(":tab.sendall<CR>")
	h.settle()
	h.eventually("A の終わり", func() bool { return len(h.clients()) == 1 })
	if got := clientTabs(h, 0); got != "d.txt a.txt [b.txt] c.txt e.txt" {
		t.Errorf("B のタブ = %s", got)
	}
	waitFocus(t, focused, paneFocus{"%1", "%2"})
	if msg := clientMessage(h, 0); msg != "client 1 から 3 個のタブ a.txt、b.txt、c.txt が届きました" {
		t.Errorf("B のメッセージ = %q", msg)
	}
	// A の最後の yy のレジスターを、送り先で貼れる（共有する状態を失わない）。
	b.keys("p")
	h.settle()
	if got := h.bufferText("b.txt"); got != "B\nB" {
		t.Errorf("B の p の後の b.txt = %q", got)
	}
}

// 送り先の client が入力の途中なら、タブは足すが、表示するタブは替えず、送られたことをその client のメッセージの行に出す（FR-63 と同じ）。
//
// req: FR-408
func TestTabSendBusyTarget(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "A\n", "b.txt": "B\n", "c.txt": "C\n"})
	focused := make(chan paneFocus, 4)
	h := startTabSend(t, dir, focused, "a.txt", "b.txt")
	b := h.attach(ClientInfo{ID: 2, Pane: "%2", WorkDir: dir, Files: []string{filepath.Join(dir, "c.txt")}})
	b.keys("ixy")
	h.settle()
	h.keys(":tab.send 2<CR>")
	h.settle()
	if got := clientTabs(h, 1); got != "[c.txt] b.txt" {
		t.Errorf("B のタブ = %s", got)
	}
	if msg := clientMessage(h, 1); !strings.Contains(msg, "入力の途中なのでタブは替えません") {
		t.Errorf("B のメッセージ = %q", msg)
	}
	waitFocus(t, focused, paneFocus{"%1", "%2"})
	b.keys("z<Esc>")
	h.settle()
	if got := h.bufferText("c.txt"); got != "xyzC" {
		t.Errorf("c.txt = %q, want 入力の続き", got)
	}
}

// 見比べ中のタブは、見比べの相手の client へ送るときだけ、見比べを終えてから送る。相手以外の client へ送るときは続ける。
//
// req: FR-408
func TestTabSendDiff(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "A\n", "b.txt": "B\n", "c.txt": "C\n", "d.txt": "D\n"})
	focused := make(chan paneFocus, 8)
	h := startTabSend(t, dir, focused, "c.txt", "a.txt")
	b := h.attach(ClientInfo{ID: 2, Pane: "%2", WorkDir: dir, Files: []string{filepath.Join(dir, "b.txt")}})
	c := h.attach(ClientInfo{ID: 3, Pane: "%3", WorkDir: dir, Files: []string{filepath.Join(dir, "d.txt")}})
	inDiff := func(name string) bool {
		var ok bool
		h.e.do(func() {
			for _, bs := range h.e.bufs {
				if filepath.Base(bs.path) == name {
					s, _ := h.e.diffOf(bs)
					ok = s != nil
				}
			}
		})
		return ok
	}
	h.keys(":diffthis<CR>")
	h.settle()
	b.keys(":diffthis<CR>")
	h.settle()
	if !inDiff("a.txt") {
		t.Fatal("a.txt と b.txt の見比べが始まらない")
	}
	// 相手（client 2）でない client 3 へ送ると、見比べは続く。
	h.keys(":tab.send 3<CR>")
	h.settle()
	if got := clientTabs(h, 2); got != "d.txt [a.txt]" {
		t.Errorf("C のタブ = %s", got)
	}
	if !inDiff("a.txt") {
		t.Error("client 3 へ送った後に見比べが終わった")
	}
	// 相手（client 2）へ送ると、見比べを終えてから送る。
	c.keys(":tab.send 2<CR>")
	h.settle()
	if got := clientTabs(h, 1); got != "b.txt [a.txt]" {
		t.Errorf("B のタブ = %s", got)
	}
	if inDiff("a.txt") || inDiff("b.txt") {
		t.Error("見比べの相手の client へ送った後も見比べが続く")
	}
}

// 送れない場合は、どのタブも送らずに誤りを出す。送り先を省いてほかの client が 2 つ以上ある、番号の client がいない、自分自身、
// ポップアップの中の client、拡張機能の diff/start が分割したペインの client、待つだけの client が開かせたタブ（:tab.sendall はそれを含めば
// 1 つも送らない）である。補完は送れる client の番号を出す。
//
// req: FR-408, FR-409
func TestTabSendRefused(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "A\n", "b.txt": "B\n", "c.txt": "C\n", "d.txt": "D\n", "w.txt": "W\n"})
	focused := make(chan paneFocus, 8)
	h := startTabSend(t, dir, focused, "a.txt")
	h.attach(ClientInfo{ID: 2, Pane: "%2", WorkDir: dir, Files: []string{filepath.Join(dir, "b.txt")}})
	h.attach(ClientInfo{ID: 3, Pane: "%3", WorkDir: dir, Files: []string{filepath.Join(dir, "c.txt")}})
	h.attach(ClientInfo{ID: 4, Pane: "%2", WorkDir: dir, InPopup: true, Files: []string{filepath.Join(dir, "d.txt")}})

	for _, tt := range []struct{ cmd, want string }{
		{":tab.send<CR>", "送り先の client が 2 つあるので、番号を書きます（2、3）"},
		{":tab.send 9<CR>", "編集の client 9 はありません"},
		{":tab.send 1<CR>", "client 1 はこの client なので、送れません"},
		{":tab.send 4<CR>", "client 4 はポップアップの中の client なので、タブを送れません"},
		{":tab.sendall x<CR>", "E475: 無効な引数です: x"},
	} {
		h.keys(tt.cmd)
		h.settle()
		if msg := clientMessage(h, 0); !strings.Contains(msg, tt.want) {
			t.Errorf("%s: メッセージ = %q, want %q を含む", tt.cmd, msg, tt.want)
		}
		if got := clientTabs(h, 0); got != "[a.txt]" {
			t.Errorf("%s: A のタブ = %s", tt.cmd, got)
		}
	}

	// 補完は、送れるほかの client の番号（ポップアップの中の client 4 を除く）を出す。
	h.keys(":tab.send <Tab>")
	h.settle()
	h.e.do(func() {
		w := h.e.viewOf(h.clients()[0]).wild
		if w == nil || !slices.Equal(w.Items, []string{"2", "3"}) {
			t.Errorf("補完の候補 = %+v, want 2 と 3", w)
		}
	})
	h.keys("<C-u><Esc>")
	h.settle()

	// 拡張機能の diff/start が分割したペインの client へは送らない。
	h.e.do(func() { h.clients()[2].origin = h.clients()[1] })
	h.keys(":tab.send 3<CR>")
	h.settle()
	if msg := clientMessage(h, 0); !strings.Contains(msg, "client 3 は拡張機能が見比べのために開いたペインの client なので") {
		t.Errorf(":tab.send 3（origin あり）: メッセージ = %q", msg)
	}
	h.e.do(func() { h.clients()[2].origin = nil })

	// 送る元の client が問いに答えている途中なら送らない（キーでは打てないので、問いを出した状態で直に呼ぶ）。
	h.e.do(func() {
		h.e.withView(h.clients()[0], func(e session) {
			e.confirming.prompt = &prompt{text: "?", answer: func(editcmd.Key) bool { return true }}
			_, err := e.tabSend(e.tab(), ex.Action{Kind: ex.ActionTabSend, Count: 2})
			e.confirming.prompt = nil
			if err == nil || !strings.Contains(err.Error(), "問いに答えている途中なので") {
				t.Errorf("問いの途中の :tab.send 2: err = %v", err)
			}
		})
	})

	// 待つだけの client（git commit など）が開かせたタブは送らない。:tab.sendall は、それを含めば 1 つも送らない。
	if _, err := h.e.Wait(t.Context(), WaitInfo{Files: []string{filepath.Join(dir, "w.txt")}, Parent: 1, Done: func(string) {}}); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if got := clientTabs(h, 0); got != "a.txt [w.txt]" {
		t.Fatalf("待つだけの client の後の A のタブ = %s", got)
	}
	for _, cmd := range []string{":tab.send 2<CR>", ":tab.sendall 2<CR>"} {
		h.keys(cmd)
		h.settle()
		if msg := clientMessage(h, 0); !strings.Contains(msg, "w.txt は外のコマンド（git commit など）が閉じるのを待っているタブなので") {
			t.Errorf("%s: メッセージ = %q", cmd, msg)
		}
		if got := clientTabs(h, 0); got != "a.txt [w.txt]" {
			t.Errorf("%s: A のタブ = %s", cmd, got)
		}
		if got := clientTabs(h, 1); got != "[b.txt]" {
			t.Errorf("%s: B のタブ = %s", cmd, got)
		}
	}
	// 待つだけの client のタブでなければ送れる。
	h.keys("<S-Tab>:tab.send 2<CR>")
	h.settle()
	if got := clientTabs(h, 1); got != "b.txt [a.txt]" {
		t.Errorf("a.txt を送った後の B のタブ = %s", got)
	}
}

// 最後のタブを送って送る元の client が終わるときは、フォーカスの移動の頼みが戻るまで、送る元の client を外さない
// （tmux は送る元のペインから tmux の client を引くので、先にペインが閉じると移せない。PR #644 のレビューの必須 1）。
// 送る元にタブが残る :tab.send では、待たずに続ける。
//
// req: FR-408, FR-409
func TestTabSendFocusBeforeQuit(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "A\n", "b.txt": "B\n", "c.txt": "C\n"})
	type call struct {
		from, to  string
		fromAlive bool
	}
	calls := make(chan call, 4)
	var h *harness
	h = start(t, Config{WorkDir: dir, FocusPane: func(from, to string) error {
		// 偽の端末多重化ソフト: from のペインの client が既に外れていたら、tmux と同じく移せない。
		alive := false
		h.e.do(func() {
			for _, c := range h.clients() {
				if c.info.Pane == from {
					alive = true
				}
			}
		})
		// 頼みに時間がかかっても、送る元の client は外さずに待つ。
		time.Sleep(100 * time.Millisecond)
		calls <- call{from, to, alive}
		if !alive {
			return errors.New("no client is attached to the session of pane " + from)
		}
		return nil
	}}, "a.txt", "b.txt")
	h.e.do(func() { h.clients()[0].info = ClientInfo{ID: 1, Pane: "%1", WorkDir: dir} })
	h.attach(ClientInfo{ID: 2, Pane: "%2", WorkDir: dir, Files: []string{filepath.Join(dir, "c.txt")}})

	// タブの残る :tab.send は、送る元を終えない。
	h.keys(":tab.send<CR>")
	h.settle()
	if c := <-calls; c != (call{"%1", "%2", true}) {
		t.Errorf(":tab.send のフォーカスの頼み = %+v", c)
	}
	// 最後のタブの :tab.sendall は、頼みが戻るまで送る元の client（ペイン）を残す。
	h.keys(":tab.sendall<CR>")
	h.settle()
	var held bool
	h.e.do(func() { held = len(h.clients()) == 2 && h.clients()[0].focusHold == 1 })
	if !held {
		t.Error("フォーカスの頼みが戻る前に、送る元の client を外した")
	}
	if c := <-calls; c != (call{"%1", "%2", true}) {
		t.Errorf(":tab.sendall のフォーカスの頼み = %+v, want 送る元の client が残っている間", c)
	}
	h.eventually("送る元の終わり", func() bool { return len(h.clients()) == 1 })
	if got := clientTabs(h, 0); got != "c.txt b.txt [a.txt]" {
		t.Errorf("B のタブ = %s", got)
	}
}

// フォーカスの移動を待つ間（送る元の client を外さずに残している間）に、拡張機能の editor/open などが送る元の client にタブを開いても、
// 送る元の client を外した後に、外した client を持ち主にするバッファを残さない。端末の入力が閉じた client と同じく、
// 未保存の変更の無いものは閉じ（残った client で :e で開ける）、あるものはどのタブでもないバッファとして残す（PR #644 の再レビュー）。
//
// req: FR-409
func TestTabSendOpenDuringFocusWait(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "A\n", "b.txt": "B\n", "slow.txt": "S\n", "mod.txt": "M\n"})
	release := make(chan struct{})
	h := start(t, Config{WorkDir: dir, FocusPane: func(string, string) error {
		<-release
		return nil
	}}, "a.txt")
	h.e.do(func() { h.clients()[0].info = ClientInfo{ID: 1, Pane: "%1", WorkDir: dir} })
	b := h.attach(ClientInfo{ID: 2, Pane: "%2", WorkDir: dir, Files: []string{filepath.Join(dir, "b.txt")}})
	h.keys(":tab.sendall<CR>")
	h.settle()
	// 待ちの間に、拡張機能の editor/open（focus が true）が、終わりかけの送る元の client に 2 つのファイルを開く（extView が選ぶ）。
	h.e.do(func() {
		src := h.clients()[0]
		if src.focusHold != 1 {
			t.Fatalf("フォーカスの移動を待っていない: focusHold = %d", src.focusHold)
		}
		h.e.withView(src, func(e session) {
			if _, err := e.openFile(filepath.Join(dir, "slow.txt"), true); err != nil {
				t.Fatal(err)
			}
			bs, err := e.openFile(filepath.Join(dir, "mod.txt"), true)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := bs.buf.Apply(buffer.Transaction{BaseVersion: bs.buf.Version(), Edits: []buffer.Edit{{Text: "x"}}}); err != nil {
				t.Fatal(err)
			}
		})
	})
	close(release)
	h.eventually("送る元の終わり", func() bool { return len(h.clients()) == 1 })
	h.e.do(func() {
		for _, bs := range h.e.bufs {
			if bs.view.owner != nil && bs.view.owner.detached {
				t.Errorf("%s の持ち主が外した client %d のまま残った", filepath.Base(bs.path), bs.view.owner.info.ID)
			}
			if filepath.Base(bs.path) == "slow.txt" {
				t.Errorf("未保存の変更の無い slow.txt が閉じずに残った（タブである: %v）", bs.view.owner != nil)
			}
			if filepath.Base(bs.path) == "mod.txt" && bs.view.owner != nil {
				t.Errorf("未保存の mod.txt がどのタブでもないバッファにならない（owner = client %d）", bs.view.owner.info.ID)
			}
		}
	})
	// 残った client で、待ちの間に開かれたファイルを :e で開ける。
	b.keys(":e slow.txt<CR>")
	h.settle()
	if got := clientTabs(h, 0); got != "b.txt a.txt [slow.txt]" {
		t.Errorf("B のタブ = %s", got)
	}
}

// ペインの部品（pane/open。ファイラなど）の中で打った :tab.send は、送らずに、ペインの部品向けの案内の誤りにする。
// 誤りはほかの誤りと同じく、部品を開いた元の client のメッセージの行に出る（部品の画面にはメッセージの行が無い）。
//
// req: FR-408
func TestTabSendInPane(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "A\n", "b.txt": "B\n"})
	var calls muxCalls
	cfg := Config{WorkDir: dir, Extensions: fakeSpecs(t)}
	calls.config(&cfg)
	h := start(t, cfg, "a.txt")
	h.e.do(func() { h.clients()[0].info = ClientInfo{ID: 1, Pane: "%1", WorkDir: dir} })
	peer := h.attach(ClientInfo{ID: 2, Pane: "%2", WorkDir: dir, Files: []string{filepath.Join(dir, "b.txt")}})
	peer.keys(":fake.pane tree<CR>")
	h.eventually("OpenPane", func() bool { _, ok := calls.last(true); return ok })
	call, _ := calls.last(true)
	h.waitPaneOpened(call.view)
	comp := h.attachComponent(call.view, true)
	comp.waitScreen("▸ dir")
	comp.keys(":tab.send 1<CR>")
	h.settle()
	if msg := clientMessage(h, 1); msg != errTabSendInPane.Error() {
		t.Errorf("元の client のメッセージ = %q", msg)
	}
	if got := clientTabs(h, 0); got != "[a.txt]" {
		t.Errorf("client 1 のタブ = %s", got)
	}
	if got := clientTabs(h, 1); got != "[b.txt]" {
		t.Errorf("client 2 のタブ = %s", got)
	}
	h.e.do(func() {
		if len(h.e.viewOf(h.clients()[1]).panes) != 1 {
			t.Error("断った後にペインの部品が閉じた")
		}
	})
}

// フォーカスのあるポップアップ（:popup で縮めたタブなど）の中では、:tab.send と :tab.sendall を送らずに誤りにする。
// 送るのは開いたときのタブなので、利用者が見ているポップアップのバッファと違うものが動くためである（PR #644 のレビューの必須 2）。
//
// req: FR-408, FR-409
func TestTabSendInPopup(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "A\n", "b.txt": "B\n", "c.txt": "C\n"})
	focused := make(chan paneFocus, 4)
	h := startTabSend(t, dir, focused, "a.txt", "b.txt")
	h.attach(ClientInfo{ID: 2, Pane: "%2", WorkDir: dir, Files: []string{filepath.Join(dir, "c.txt")}})
	h.keys(":popup<CR>")
	h.settle()
	if fi, ok := h.float(); !ok || !fi.focused {
		t.Fatalf(":popup: %+v %v", fi, ok)
	}
	for _, cmd := range []string{":tab.send 2<CR>", ":tab.sendall 2<CR>"} {
		h.keys(cmd)
		h.settle()
		if msg := clientMessage(h, 0); msg != errTabSendInPopup.Error() {
			t.Errorf("%s: メッセージ = %q", cmd, msg)
		}
		if got := clientTabs(h, 1); got != "[c.txt]" {
			t.Errorf("%s: B のタブ = %s", cmd, got)
		}
	}
	if fi, ok := h.float(); !ok || !fi.focused {
		t.Errorf("断った後にポップアップが閉じた: %+v %v", fi, ok)
	}
}

// 送る元の client のポップアップのうち、送ったタブの上に開いたもの（ホバー）は閉じる。
//
// req: FR-408
func TestTabSendClosesSourcePopup(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "A\n", "b.txt": "B\n", "c.txt": "C\n"})
	focused := make(chan paneFocus, 4)
	h := startTabSend(t, dir, focused, "a.txt", "b.txt")
	h.attach(ClientInfo{ID: 2, Pane: "%2", WorkDir: dir, Files: []string{filepath.Join(dir, "c.txt")}})
	h.e.do(func() {
		a := h.clients()[0]
		h.e.useClient(a)
		bs := h.cur()
		h.e.showPopup(ext.PopupShowParams{Buffer: bs.id, Version: ext.Version(bs.buf.Version()), Text: "hover of b"})
		if f := h.e.viewOf(a).float; f == nil || f.base != bs {
			t.Fatalf("ホバーが出ない: %+v", f)
		}
		if _, err := h.e.tabSend(bs, ex.Action{Kind: ex.ActionTabSend, Count: 2}); err != nil {
			t.Fatal(err)
		}
		if f := h.e.viewOf(a).float; f != nil {
			t.Errorf("送ったタブの上のホバーが残った: %+v", f)
		}
	})
	if got := clientTabs(h, 1); got != "c.txt [b.txt]" {
		t.Errorf("B のタブ = %s", got)
	}
}
