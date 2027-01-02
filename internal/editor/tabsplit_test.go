package editor

import (
	"bytes"
	"errors"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// lockedLog は、エディタのログを、複数の goroutine から書けるように溜める。
type lockedLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *lockedLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *lockedLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

// 分割の関数が戻る前に新しい client が繋いでタブを引き取り、その後に分割の関数が誤りを返したとき
// （herdr app で mod の返事が期限を過ぎた場合など）は、タブは移っているので、元の client に「切り出せません」を出さず、ログにだけ書く。
//
// req: FR-410
func TestTabSplitLateSplitError(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "A\n", "b.txt": "B\n"})
	calls := make(chan splitCall, 1)
	release := make(chan error)
	logs := &lockedLog{}
	h := start(t, Config{
		WorkDir: dir, Extensions: fakeSpecs(t), Logger: slog.New(slog.NewTextHandler(logs, nil)),
		SplitPane: func(from, file, _, token string, opts SplitOptions) error {
			calls <- splitCall{from: from, file: file, token: token, opts: opts}
			return <-release
		},
	}, "a.txt", "b.txt")
	h.e.do(func() { h.clients()[0].info = ClientInfo{ID: 1, Pane: "%1", WorkDir: dir} })
	h.keys(":tab.split<CR>")
	h.settle()
	call := waitSplitCall(t, calls)
	h.attachSplit(call, 2, "%2")
	h.settle()
	if a, b := clientTabs(h, 0), clientTabs(h, 1); a != "[a.txt]" || b != "[b.txt]" {
		t.Fatalf("引き取った後のタブ: A = %s、新しい client = %s", a, b)
	}
	release <- errors.New("mod timed out")
	h.eventually("分割の誤りのログ", func() bool { return strings.Contains(logs.String(), "mod timed out") })
	// ログの後に、誤りの扱いがイベントループへ渡る。渡り終える間を置いてから見る。
	time.Sleep(200 * time.Millisecond)
	h.settle()
	if msg := clientMessage(h, 0); strings.Contains(msg, "切り出せません") {
		t.Errorf("引き取った後の A のメッセージ = %q, want 切り出せません を出さない", msg)
	}
	if a, b := clientTabs(h, 0), clientTabs(h, 1); a != "[a.txt]" || b != "[b.txt]" {
		t.Errorf("遅れた誤りの後のタブ: A = %s、新しい client = %s", a, b)
	}
}

// 新しい client が繋いだ時点で、元の client が切り出すタブでインサートモードの途中なら、引き取らせずに待ちを捨て、
// その client を断る。タブは元の client に残り、理由を出す。
//
// req: FR-410
func TestTabSplitSourceBusy(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "A\n", "b.txt": "B\n"})
	calls := make(chan splitCall, 1)
	h := startTabSplit(t, dir, calls, nil, "a.txt", "b.txt")
	h.keys(":tab.split<CR>ifoo")
	h.settle()
	call := waitSplitCall(t, calls)
	h.attachSplitCanceled(call)
	if got := clientTabs(h, 0); got != "a.txt [b.txt]" {
		t.Errorf("A のタブ = %s", got)
	}
	if msg := clientMessage(h, 0); !strings.Contains(msg, "b.txt の切り出しをやめました（この client がそのタブで入力の途中です）") {
		t.Errorf("A のメッセージ = %q", msg)
	}
	h.keys("<Esc>")
	h.settle()
	if got := h.bufferText("b.txt"); got != "fooB" {
		t.Errorf("b.txt = %q, want 打った foo が元の client のタブに入る", got)
	}
}

// 期限（tabSplitTimeout）までに新しい client が繋がなければ、待ちを捨て、タブを元の client に残して誤りを出す。
// 遅れて繋いだ client は断る。
//
// req: FR-410
func TestTabSplitTimeout(t *testing.T) {
	prev := tabSplitTimeout
	tabSplitTimeout = 200 * time.Millisecond
	t.Cleanup(func() { tabSplitTimeout = prev })
	dir := writeFiles(t, map[string]string{"a.txt": "A\n", "b.txt": "B\n"})
	calls := make(chan splitCall, 1)
	h := startTabSplit(t, dir, calls, nil, "a.txt", "b.txt")
	h.keys(":tab.split<CR>")
	h.settle()
	call := waitSplitCall(t, calls)
	h.eventually("期限切れ", func() bool {
		return h.e.splitTab.pending == nil && strings.Contains(h.messageInLoop().Text, "新しいペインの client が繋がなかったので、b.txt の切り出しをやめました")
	})
	if got := clientTabs(h, 0); got != "a.txt [b.txt]" {
		t.Errorf("A のタブ = %s", got)
	}
	h.attachSplitCanceled(call)
	if got := clientTabs(h, 0); got != "a.txt [b.txt]" {
		t.Errorf("断った後の A のタブ = %s", got)
	}
}

// splitCall は、:tab.split が Config.SplitPane に渡した引数である。
type splitCall struct {
	from, file, token string
	opts              SplitOptions
}

// startTabSplit は、client 1（ペイン %1）で files を開いたエディタを、ペインの分割の頼みを calls へ記録する形で起動する。
// 分割は splitErr を返す（nil なら分割できた扱い。新しい client はテストが繋ぐ）。
func startTabSplit(t *testing.T, dir string, calls chan splitCall, splitErr error, files ...string) *harness {
	t.Helper()
	h := start(t, Config{WorkDir: dir, Extensions: fakeSpecs(t), SplitPane: func(from, file, _, token string, opts SplitOptions) error {
		calls <- splitCall{from: from, file: file, token: token, opts: opts}
		return splitErr
	}}, files...)
	h.e.do(func() { h.clients()[0].info = ClientInfo{ID: 1, Pane: "%1", WorkDir: dir} })
	return h
}

// waitSplitCall は、ペインの分割の頼みを 1 つ待って返す。
func waitSplitCall(t *testing.T, calls chan splitCall) splitCall {
	t.Helper()
	select {
	case c := <-calls:
		return c
	case <-time.After(5 * time.Second):
		t.Fatal(":tab.split がペインを分割しない")
	}
	return splitCall{}
}

// attachSplit は、分割したペインで起動した新しい client（印 call.token を Hello で知らせる）を繋ぐ。
func (h *harness) attachSplit(call splitCall, id ClientID, pane string) *peer {
	h.t.Helper()
	return h.attach(ClientInfo{ID: id, Pane: pane, Env: []string{EnvSplit + "=" + call.token}})
}

// attachSplitCanceled は、分割したペイン（%2）で起動した新しい client 2 を繋ぎ、断られる（ErrSplitCanceled）ことを確かめる。
// 断られた client は足されないので、client の数は変わらない。
func (h *harness) attachSplitCanceled(call splitCall) {
	id, pane := ClientID(2), "%2"
	h.t.Helper()
	var before int
	h.e.do(func() { before = len(h.clients()) })
	term := &exitTerm{fakeTerm: newFakeTerm()}
	h.peers = append(h.peers, term.fakeTerm)
	if err := h.e.Attach(term, ClientInfo{ID: id, Pane: pane, Env: []string{EnvSplit + "=" + call.token}}); !errors.Is(err, ErrSplitCanceled) {
		h.t.Fatalf("Attach = %v, want ErrSplitCanceled", err)
	}
	var after int
	var pending bool
	h.e.do(func() { after, pending = len(h.clients()), h.e.splitTab.pending != nil })
	if after != before || pending {
		h.t.Errorf("断った後の client の数 = %d（前は %d）、待ち = %v; want 変わらない、false（空のタブの client を残さない）", after, before, pending)
	}
}

// noDetachedOwner は、外した client を持ち主にするバッファが無いことを確かめる。
func (h *harness) noDetachedOwner() {
	h.t.Helper()
	h.e.do(func() {
		for _, bs := range h.e.bufs {
			if bs.view.owner != nil && (bs.view.owner.detached || !slices.Contains(h.clients(), bs.view.owner)) {
				h.t.Errorf("%s の持ち主が外した client %d のまま", h.e.bufferName(bs), bs.view.owner.info.ID)
			}
		}
	})
}

// :tab.split down は、いまのペインを下に分割し、新しいペインへフォーカスを移すよう頼み、ファイルを渡さずに新しい client を起動させる。
// 新しい client が繋ぐまでは、タブは元の client に残す。繋いだら、カーソルのあるタブをその client のタブにする。
// 中身、アンドゥの履歴、未保存の変更、カーソルの位置は変わらず、拡張機能へは buffer/close も buffer/open も送り直さない。
// 元の client は裏のタブへ移る。新しい client は、名前の無い空のタブを作らない。
//
// req: FR-410
func TestTabSplitMovesTab(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "alpha\n", "b.txt": "beta\nbeta2\n"})
	calls := make(chan splitCall, 1)
	h := startTabSplit(t, dir, calls, nil, "a.txt", "b.txt")
	h.keys(`\b`)
	h.eventually("拡張機能の起動", func() bool { return strings.HasPrefix(h.messageInLoop().Text, "bufs:") })

	h.keys("ggGx:tab.split down<CR>")
	h.settle()
	call := waitSplitCall(t, calls)
	if want := (splitCall{from: "%1", token: call.token, opts: SplitOptions{Direction: SplitDown, Focus: true}}); call != want {
		t.Errorf("SplitPane = %+v, want %+v", call, want)
	}
	if !strings.HasPrefix(call.token, "tab") {
		t.Errorf("印 = %q, want tab で始まる（見比べの印と重ねない）", call.token)
	}
	// 新しい client が繋ぐまでは、タブは元の client に残る。
	if got := clientTabs(h, 0); got != "a.txt [b.txt]" {
		t.Errorf("繋ぐ前の A のタブ = %s", got)
	}
	if msg := clientMessage(h, 0); msg != "b.txt を新しいペインへ切り出します" {
		t.Errorf("繋ぐ前の A のメッセージ = %q", msg)
	}

	b := h.attachSplit(call, 2, "%2")
	h.settle()
	if got := clientTabs(h, 0); got != "[a.txt]" {
		t.Errorf("A のタブ = %s", got)
	}
	if got := clientTabs(h, 1); got != "[b.txt]" {
		t.Errorf("新しい client のタブ = %s（空のタブを作らない）", got)
	}
	if msg := clientMessage(h, 0); msg != "b.txt を新しいペインの client 2 へ切り出しました" {
		t.Errorf("A のメッセージ = %q", msg)
	}
	if msg := clientMessage(h, 1); msg != "client 1 から b.txt を切り出しました" {
		t.Errorf("新しい client のメッセージ = %q", msg)
	}
	h.e.do(func() {
		if n := len(h.e.bufs); n != 2 {
			t.Errorf("バッファの数 = %d, want 2（名前の無い空のバッファを作らない）", n)
		}
		v := h.e.viewOf(h.clients()[0])
		if v.alt != nil {
			t.Errorf("A の裏のタブ = %s, want なし", v.alt.path)
		}
		bs := h.e.viewOf(h.clients()[1]).cur
		if !bs.buf.Modified() || bs.state.Cursor().Line != 1 {
			t.Errorf("切り出した b.txt: modified = %v, cursor = %+v", bs.buf.Modified(), bs.state.Cursor())
		}
		if h.e.op != h.clients()[1] {
			t.Errorf("操作中の client = %d, want 2（フォーカスは新しいペイン）", h.e.op.info.ID)
		}
	})
	b.keys("<C-l>")
	h.settle()
	if s := b.term.screen(); !strings.Contains(s, "b.txt [+]") {
		t.Errorf("新しい client のタブの行に未保存の印が無い:\n%s", s)
	}
	// 新しい client で u を打つと、切り出す前の変更が戻る。
	b.keys("u")
	h.settle()
	if got := h.bufferText("b.txt"); got != "beta\nbeta2" {
		t.Errorf("u の後の b.txt = %q", got)
	}
	b.keys(`\b`)
	h.eventually("切り出した後の記録", func() bool {
		return strings.HasPrefix(h.e.viewOf(h.clients()[1]).message.Text, "bufs:")
	})
	if got := clientMessage(h, 1); got != "bufs: open 1 a.txt, open 2 b.txt" {
		t.Errorf("buffer/open と buffer/close の記録 = %q", got)
	}
}

// :tab.split の向きは、省けば右、right、left、down で、どの向きでも新しいペインへフォーカスを移す（見比べの左と違い、元のペインに残さない）。
// 新しいペインは開いたまま使うので、閉じては開き直すペイン（Transient）にしない。
//
// req: FR-410
func TestTabSplitDirections(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "A\n", "b.txt": "B\n", "c.txt": "C\n", "d.txt": "D\n"})
	calls := make(chan splitCall, 1)
	h := startTabSplit(t, dir, calls, nil, "a.txt", "b.txt", "c.txt", "d.txt")
	for i, tt := range []struct {
		cmd  string
		want SplitDirection
	}{
		{":tab.split<CR>", SplitRight},
		{":tab.split right<CR>", SplitRight},
		{":tab.split left<CR>", SplitLeft},
	} {
		h.keys(tt.cmd)
		h.settle()
		call := waitSplitCall(t, calls)
		if want := (SplitOptions{Direction: tt.want, Focus: true}); call.opts != want {
			t.Errorf("%s: SplitPane の指定 = %+v, want %+v", tt.cmd, call.opts, want)
		}
		id := ClientID(i + 2)
		h.attachSplit(call, id, "%"+string(rune('2'+i)))
		h.settle()
	}
	if got := clientTabs(h, 0); got != "[a.txt]" {
		t.Errorf("A のタブ = %s", got)
	}
	for i, want := range []string{"[d.txt]", "[c.txt]", "[b.txt]"} {
		if got := clientTabs(h, i+1); got != want {
			t.Errorf("client %d のタブ = %s, want %s", i+2, got, want)
		}
	}
}

// checkKeptSource は、最後のタブ moved を切り出した後の元の client（0 番目）が終わらずに残り、:tab.new と同じ名前の無い空のタブ 1 つだけを
// 持つこと、その裏のタブとジャンプリストに moved が残らないことを確かめる（#650）。
func checkKeptSource(t *testing.T, h *harness, moved string) {
	t.Helper()
	h.e.do(func() {
		if len(h.clients()) < 2 || h.clients()[0].info.ID != 1 {
			t.Fatalf("元の client 1 が残っていない（client の数 %d）", len(h.clients()))
		}
		a := h.clients()[0]
		v := h.e.viewOf(a)
		if v.quit || len(a.tabs) != 1 || v.cur != a.tabs[0] || !reusable(v.cur.bufferState) {
			t.Fatalf("元の client: quit = %v、タブ = %d、空の名前の無いタブ = %v", v.quit, len(a.tabs), len(a.tabs) == 1 && reusable(a.tabs[0].bufferState))
		}
		if v.alt != nil {
			t.Errorf("元の client の裏のタブ = %s, want なし（切り出したタブを残さない）", h.e.bufferName(v.alt.bufferState))
		}
		for _, j := range v.jumps {
			if bs := h.e.findBuffer(j.buf); bs == nil || bs.view.owner != a {
				t.Errorf("元の client のジャンプリストに、そのタブでないバッファ %d が残った（%s を切り出した）", j.buf, moved)
			}
		}
	})
}

// 最後のタブを切り出しても、元の client は終わらずに、:tab.new と同じ名前の無い空のタブを持って残る（#650）。どの向きでも同じである。
// 切り出したタブの未保存の変更、アンドゥの履歴、カーソルの位置は新しい client へそのまま移り、フォーカスは新しいペインへ移る。
// 元の client の裏のタブとジャンプリストに、切り出したタブは残らない。
//
// req: FR-410
func TestTabSplitLastTabKeepsClient(t *testing.T) {
	for _, tt := range []struct {
		cmd  string
		want SplitDirection
	}{
		{":tab.split<CR>", SplitRight},
		{":tab.split down<CR>", SplitDown},
		{":tab.split left<CR>", SplitLeft},
	} {
		t.Run(tt.cmd, func(t *testing.T) {
			dir := writeFiles(t, map[string]string{"a.txt": "alpha\nbeta\n"})
			calls := make(chan splitCall, 1)
			h := startTabSplit(t, dir, calls, nil, "a.txt")
			// ジャンプリストに a.txt の位置を積んでから（G）、変更を入れて切り出す。
			h.keys("Gggjx" + tt.cmd)
			h.settle()
			call := waitSplitCall(t, calls)
			if call.opts.Direction != tt.want {
				t.Errorf("SplitPane の向き = %v, want %v", call.opts.Direction, tt.want)
			}
			b := h.attachSplit(call, 2, "%2")
			h.settle()
			checkKeptSource(t, h, "a.txt")
			if got := clientTabs(h, 1); got != "[a.txt]" {
				t.Errorf("新しい client のタブ = %s", got)
			}
			if msg := clientMessage(h, 0); msg != "a.txt を新しいペインの client 2 へ切り出しました" {
				t.Errorf("元の client のメッセージ = %q", msg)
			}
			h.e.do(func() {
				bs := h.e.viewOf(h.clients()[1]).cur
				if !bs.buf.Modified() || bs.state.Cursor().Line != 1 {
					t.Errorf("切り出した a.txt: modified = %v, cursor = %+v", bs.buf.Modified(), bs.state.Cursor())
				}
				if h.e.op != h.clients()[1] {
					t.Errorf("操作中の client = %d, want 2（フォーカスは新しいペイン）", h.e.op.info.ID)
				}
				if n := len(h.e.bufs); n != 2 {
					t.Errorf("バッファの数 = %d, want 2（切り出した a.txt と、元の client の空のタブ）", n)
				}
			})
			b.keys("u")
			h.settle()
			if got := h.bufferText("a.txt"); got != "alpha\nbeta" {
				t.Errorf("u の後の a.txt = %q", got)
			}
			// 元の client で <C-^> と <C-o> を打っても、切り出した a.txt へは移らない（新しい client のタブのまま）。
			h.keys("<C-^><C-o>")
			h.settle()
			if got := clientTabs(h, 1); got != "[a.txt]" {
				t.Errorf("<C-^><C-o> の後の新しい client のタブ = %s", got)
			}
			checkKeptSource(t, h, "a.txt")
			h.noDetachedOwner()
		})
	}
}

// 名前の無いバッファ（[No Name]）の最後のタブも、未保存の変更を持ったまま切り出せ、元の client は新しい空のタブを持って残る（#650）。
// 元の client に残った空のタブで、続けて :e ファイル と :tab.split が今までどおり使える。
//
// req: FR-410
func TestTabSplitLastUnnamedTab(t *testing.T) {
	dir := writeFiles(t, map[string]string{"b.txt": "B\n"})
	calls := make(chan splitCall, 1)
	h := startTabSplit(t, dir, calls, nil)
	h.keys("ihello<Esc>:tab.split<CR>")
	h.settle()
	call := waitSplitCall(t, calls)
	b := h.attachSplit(call, 2, "%2")
	h.settle()
	checkKeptSource(t, h, "[No Name]")
	h.e.do(func() {
		bs := h.e.viewOf(h.clients()[1]).cur
		if bs.path != "" || bs.buf.Text() != "hello" || !bs.buf.Modified() {
			t.Errorf("切り出したバッファ: path = %q, text = %q, modified = %v", bs.path, bs.buf.Text(), bs.buf.Modified())
		}
	})
	b.keys("<C-l>")
	h.settle()
	if s := b.term.screen(); !strings.Contains(s, "[No Name] [+]") {
		t.Errorf("新しい client の画面に [No Name] [+] が無い:\n%s", s)
	}
	b.keys("u")
	h.settle()
	h.e.do(func() {
		if got := h.e.viewOf(h.clients()[1]).cur.buf.Text(); got != "" {
			t.Errorf("u の後のバッファ = %q, want 空", got)
		}
	})

	// 元の client に残った空のタブで、:e b.txt と :tab.split を続けて打つ。
	h.keys(":e b.txt<CR>:tab.split down<CR>")
	h.settle()
	call = waitSplitCall(t, calls)
	h.attachSplit(call, 3, "%3")
	h.settle()
	checkKeptSource(t, h, "b.txt")
	if got := clientTabs(h, 2); got != "[b.txt]" {
		t.Errorf("3 つ目の client のタブ = %s", got)
	}
	h.noDetachedOwner()
}

// 名前の無い空のタブ（変更の無い [No Name]）1 つだけの client でも、:tab.split は断らずに分割する（#650。Vim の <C-w>v が
// 空のバッファの窓も割るのと同じ）。空のタブが新しいペインへ移り、元の client には新しい空のタブが残る。
// 分割で開いたペインの空の client からも、続けて分割できる。
// 端末多重化ソフトの外では、空のタブだけの client でも今までどおり端末多重化ソフトの外の誤りになる。
//
// req: FR-410
func TestTabSplitEmptyOnlyTab(t *testing.T) {
	dir := t.TempDir()
	calls := make(chan splitCall, 1)
	h := startTabSplit(t, dir, calls, nil)
	emptyOnly := func(i int) {
		t.Helper()
		h.e.do(func() {
			c := h.clients()[i]
			if len(c.tabs) != 1 || !reusable(c.tabs[0].bufferState) || h.e.viewOf(c).cur != c.tabs[0] {
				t.Errorf("client %d: タブ = %d、空のタブ 1 つ = %v", c.info.ID, len(c.tabs), len(c.tabs) == 1 && reusable(c.tabs[0].bufferState))
			}
		})
	}

	h.keys(":tab.split<CR>")
	h.settle()
	call := waitSplitCall(t, calls)
	b := h.attachSplit(call, 2, "%2")
	h.settle()
	checkKeptSource(t, h, "[No Name]")
	emptyOnly(1)
	var moved *bufferState
	h.e.do(func() { moved = h.clients()[1].tabs[0].bufferState })

	// 分割で開いたペインの空の client から、続けて分割する。
	b.keys(":tab.split down<CR>")
	h.settle()
	call = waitSplitCall(t, calls)
	if call.from != "%2" || call.opts.Direction != SplitDown {
		t.Errorf("2 回目の SplitPane = %+v, want %%2 から下へ", call)
	}
	h.attachSplit(call, 3, "%3")
	h.settle()
	emptyOnly(1)
	emptyOnly(2)
	h.e.do(func() {
		if h.clients()[2].tabs[0].bufferState != moved {
			t.Error("2 回目に切り出したタブが、client 2 の空のタブでない")
		}
		if n := len(h.e.bufs); n != 3 {
			t.Errorf("バッファの数 = %d, want 3（client ごとに空のタブ 1 つ）", n)
		}
	})
	h.noDetachedOwner()

	// 端末多重化ソフトの外では、空のタブだけの client でも端末多重化ソフトの外の誤りにする。
	h.e.do(func() { h.clients()[0].info.Pane = "" })
	h.keys(":tab.split<CR>")
	h.settle()
	if msg := clientMessage(h, 0); msg != errTabSplitOutsideMux.Error() {
		t.Errorf("端末多重化ソフトの外: メッセージ = %q, want %q", msg, errTabSplitOutsideMux.Error())
	}
	select {
	case c := <-calls:
		t.Fatalf("端末多重化ソフトの外で SplitPane を呼んだ: %+v", c)
	default:
	}
}

// 分割に失敗したら、タブを動かさずに、元の client のメッセージの行に誤りを出す。後から同じ印で繋いだ client は断る。
//
// req: FR-410
func TestTabSplitFails(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "A\n", "b.txt": "B\n"})
	calls := make(chan splitCall, 1)
	h := startTabSplit(t, dir, calls, errors.New("split failed"), "a.txt", "b.txt")
	h.keys(":tab.split<CR>")
	call := waitSplitCall(t, calls)
	h.eventually("分割の誤り", func() bool {
		return strings.Contains(h.messageInLoop().Text, "タブを新しいペインへ切り出せません: split failed") && h.e.splitTab.pending == nil
	})
	if got := clientTabs(h, 0); got != "a.txt [b.txt]" {
		t.Errorf("A のタブ = %s", got)
	}
	h.attachSplitCanceled(call)
	if got := clientTabs(h, 0); got != "a.txt [b.txt]" {
		t.Errorf("断った後の A のタブ = %s", got)
	}
	// 待ちが無くなったので、次の :tab.split は頼める。
	h.keys(":tab.split<CR>")
	waitSplitCall(t, calls)
}

// 本体に無い分割のコマンド（:vsplit など）は、:tab.split を使える場所では、E492 の文の後ろに :tab.split の案内を付ける。
// 文は 1 行で、引数が無ければ 80 桁に収まる。マクロの再生は、ほかの E492 と同じくそこで止まる。
// :tab.split を断る場所で案内を付けないことは、TestTabSplitRefused が確かめる。
//
// req: FR-521
func TestMissingSplitCommandHint(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "one\ntwo\nthree\n", "w.txt": "W\n"})
	calls := make(chan splitCall, 1)
	h := startTabSplit(t, dir, calls, nil, "a.txt")
	for name, dir := range map[string]string{"split": "down", "vsplit": "right", "new": "down", "vnew": "right"} {
		h.keys(":" + name + "<CR>")
		h.settle()
		want := "E492: エディタのコマンドではありません: " + name + "（:tab.split " + dir + " でタブを移す）"
		if msg := h.message(); msg != want || ui.StringWidth(msg, 8) > 80 {
			t.Errorf(":%s: message = %q（%d 桁）, want %q（80 桁まで）", name, msg, ui.StringWidth(msg, 8), want)
		}
	}
	// 再生は E492 で止まり、続く j は働かない。
	h.keys("qa:sp<CR>jq")
	h.settle()
	h.keys("gg@a")
	h.settle()
	if line := h.cursor().Line; line != 0 || !strings.HasPrefix(h.message(), "E492") {
		t.Errorf("@a（:sp と j）の後: 行 %d、message %q（E492 で止まり 1 行目のはず）", line+1, h.message())
	}
	select {
	case c := <-calls:
		t.Errorf("案内だけのはずが、ペインを分割した: %+v", c)
	default:
	}
	// 待つだけの client（git commit など）が閉じるのを待っているタブは、:tab.split が断るので、案内を付けない。
	if _, err := h.e.Wait(t.Context(), WaitInfo{Files: []string{filepath.Join(dir, "w.txt")}, Parent: 1, Done: func(string) {}}); err != nil {
		t.Fatal(err)
	}
	h.settle()
	h.keys(":vs<CR>")
	h.settle()
	if msg := h.message(); clientTabs(h, 0) != "a.txt [w.txt]" || msg != "E492: エディタのコマンドではありません: vs" {
		t.Errorf("待っているタブの :vs: タブ = %s、message = %q", clientTabs(h, 0), msg)
	}
}

// 本体に無い分割のコマンドの名前と省略形は、:help で、:tab.split を説明する節を開く。
//
// req: FR-459, FR-521
func TestMissingSplitCommandHelp(t *testing.T) {
	h := start(t, Config{})
	for _, word := range []string{":split", ":sp", ":vsplit", ":vs", ":new", ":vnew", ":vne"} {
		h.e.do(func() {
			p, ok := h.e.here().helpPage(word)
			if !ok {
				t.Errorf(":help %s のページが無い", word)
				return
			}
			if text := pageText(p, 80); !strings.HasPrefix(text, "同じ window の複数の client") || !strings.Contains(text, "エディタの中で画面を分割する機能は無い") {
				t.Errorf(":help %s のページ:\n%.200s", word, text)
			}
		})
	}
}

// 案内の付いた E492 の直後に続けて打ったキーは、案内の無い E492（知らないコマンド）の直後と同じ結果になる。
// 続けるためのキーを待つ問いを出さないので、<Space> と <CR> を消費しない。
//
// req: FR-521
func TestMissingSplitCommandTypeahead(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "foo one\nfoo two\nfoo three\n"})
	type result struct {
		text   string
		cursor buffer.Position
		mode   command.Mode
	}
	run := func(cmd, keys string) result {
		h := startTabSplit(t, dir, make(chan splitCall, 1), nil, "a.txt")
		h.keys("w" + cmd + "<CR>" + keys)
		h.settle()
		var mode command.Mode
		h.e.do(func() { mode = h.cur().state.Mode() })
		return result{h.text(), h.cursor(), mode}
	}
	for _, keys := range []string{"dd", "<Space>dd", "<Space>x", "<Space>db", "<CR>dd", "<CR>x", "jx", "ihello", ":2d<CR>"} {
		want := run(":nosuch", keys)
		for _, cmd := range []string{":vs", ":split"} {
			if got := run(cmd, keys); got != want {
				t.Errorf("%s<CR>%s = %+v, want %+v（:nosuch の後と同じ）", cmd, keys, got, want)
			}
		}
	}
}

// 新しい client が繋ぐ前に、切り出すタブが閉じられた、別の client へ送られた、元の client が終わった（最後のタブを送った、端末が失われた）ら、
// 待ちを捨て、後から繋いだ client は空のタブで始めずに断る。外した client を持ち主にするバッファも残さない。
//
// req: FR-410
func TestTabSplitStale(t *testing.T) {
	t.Run("タブを閉じた", func(t *testing.T) {
		dir := writeFiles(t, map[string]string{"a.txt": "A\n", "b.txt": "B\n"})
		calls := make(chan splitCall, 1)
		h := startTabSplit(t, dir, calls, nil, "a.txt", "b.txt")
		h.keys(":tab.split<CR>:q<CR>")
		h.settle()
		call := waitSplitCall(t, calls)
		h.attachSplitCanceled(call)
		if got := clientTabs(h, 0); got != "[a.txt]" {
			t.Errorf("A のタブ = %s", got)
		}
		if msg := clientMessage(h, 0); !strings.Contains(msg, "の切り出しをやめました（タブが閉じられました）") {
			t.Errorf("A のメッセージ = %q", msg)
		}
		h.noDetachedOwner()
	})
	t.Run("別の client へ送った", func(t *testing.T) {
		dir := writeFiles(t, map[string]string{"a.txt": "A\n", "b.txt": "B\n", "c.txt": "C\n"})
		calls := make(chan splitCall, 1)
		h := startTabSplit(t, dir, calls, nil, "a.txt", "b.txt")
		h.attach(ClientInfo{ID: 3, Pane: "%3", WorkDir: dir, Files: []string{filepath.Join(dir, "c.txt")}})
		h.keys(":tab.split<CR>:tab.send 3<CR>")
		h.settle()
		call := waitSplitCall(t, calls)
		h.attachSplitCanceled(call)
		if got := clientTabs(h, 1); got != "c.txt [b.txt]" {
			t.Errorf("client 3 のタブ = %s", got)
		}
		if msg := clientMessage(h, 0); !strings.Contains(msg, "b.txt の切り出しをやめました（タブが別の client へ移りました）") {
			t.Errorf("A のメッセージ = %q", msg)
		}
		h.noDetachedOwner()
	})
	t.Run("最後のタブを送って終わった", func(t *testing.T) {
		dir := writeFiles(t, map[string]string{"a.txt": "A\n", "c.txt": "C\n"})
		calls := make(chan splitCall, 1)
		h := startTabSplit(t, dir, calls, nil, "a.txt")
		h.attach(ClientInfo{ID: 3, Pane: "%3", WorkDir: dir, Files: []string{filepath.Join(dir, "c.txt")}})
		h.keys(":tab.split<CR>:tab.sendall 3<CR>")
		h.eventually("A の終わり", func() bool { return len(h.clients()) == 1 })
		call := waitSplitCall(t, calls)
		h.attachSplitCanceled(call)
		if got := clientTabs(h, 0); got != "c.txt [a.txt]" {
			t.Errorf("client 3 のタブ = %s", got)
		}
		h.noDetachedOwner()
	})
	t.Run("端末が失われた", func(t *testing.T) {
		dir := writeFiles(t, map[string]string{"a.txt": "A\n", "b.txt": "B\n", "c.txt": "C\n"})
		calls := make(chan splitCall, 1)
		h := startTabSplit(t, dir, calls, nil, "a.txt")
		h.attach(ClientInfo{ID: 3, Pane: "%3", WorkDir: dir, Files: []string{filepath.Join(dir, "c.txt")}})
		// 元の client の b.txt に未保存の変更を入れてから切り出しを頼み、繋ぐ前に元の client の端末を失わせる。
		h.keys(":e b.txt<CR>x:tab.split<CR>")
		h.settle()
		call := waitSplitCall(t, calls)
		h.term.closeInput()
		h.eventually("A の終わり", func() bool { return len(h.clients()) == 1 })
		h.attachSplitCanceled(call)
		h.noDetachedOwner()
		h.e.do(func() {
			// 未保存の b.txt は、端末が失われた client と同じく、どのタブでもないバッファとして残る（loseClient）。
			bs := h.e.findPath(filepath.Join(dir, "b.txt"))
			if bs == nil || bs.view.owner != nil || !bs.buf.Modified() {
				t.Errorf("b.txt = %+v, want どのタブでもない未保存のバッファ", bs)
			}
		})
	})
}

// 次の場合は分割せずに誤りを出す。端末多重化ソフトの外、ポップアップの中の client、拡張機能の diff/start が分割したペインの client、
// 前の :tab.split の待ちがある、フォーカスのあるポップアップの中で打った。
// 同じ場合に、本体に無い :vs の誤りは、:tab.split の案内を付けない（FR-521）。
//
// req: FR-410, FR-521
func TestTabSplitRefused(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "A\n", "b.txt": "B\n"})
	calls := make(chan splitCall, 4)
	h := startTabSplit(t, dir, calls, nil, "a.txt", "b.txt")
	check := func(what, want string) {
		t.Helper()
		h.settle()
		if msg := clientMessage(h, 0); !strings.Contains(msg, want) {
			t.Errorf("%s: メッセージ = %q, want %q を含む", what, msg, want)
		}
		if got := clientTabs(h, 0); got != "a.txt [b.txt]" {
			t.Errorf("%s: A のタブ = %s", what, got)
		}
	}
	noHint := func(what string) {
		t.Helper()
		h.keys(":vs<CR>")
		h.settle()
		if msg := clientMessage(h, 0); msg != "E492: エディタのコマンドではありません: vs" {
			t.Errorf("%s: :vs のメッセージ = %q, want 案内の無い E492", what, msg)
		}
	}

	h.keys(":tab.split up<CR>")
	check("知らない向き", "E475: 無効な引数です: up")

	h.e.do(func() { h.clients()[0].info.Pane = "" })
	h.keys(":tab.split<CR>")
	check("端末多重化ソフトの外", "端末多重化ソフト（tmux、herdr）の外では、タブを新しいペインへ切り出せません")
	noHint("端末多重化ソフトの外")

	h.e.do(func() { h.clients()[0].info = ClientInfo{ID: 1, Pane: "%1", WorkDir: dir, InPopup: true} })
	h.keys(":tab.split<CR>")
	check("ポップアップの中の client", "この client はポップアップの中の client なので、タブを切り出せません")
	noHint("ポップアップの中の client")

	h.e.do(func() {
		h.clients()[0].info = ClientInfo{ID: 1, Pane: "%1", WorkDir: dir}
		h.clients()[0].origin = &clientView{}
	})
	h.keys(":tab.split<CR>")
	check("diff/start のペインの client", "この client は拡張機能が見比べのために開いたペインの client なので、タブを切り出せません")
	noHint("diff/start のペインの client")
	h.e.do(func() { h.clients()[0].origin = nil })

	// :popup で縮めたタブの中で打った。
	h.keys(":popup<CR>:tab.split<CR>")
	h.settle()
	if msg := clientMessage(h, 0); !strings.Contains(msg, "ポップアップの中ではタブを切り出せません") {
		t.Errorf("ポップアップの中: メッセージ = %q", msg)
	}
	noHint("ポップアップの中")
	h.keys(":tabopen<CR>")
	h.settle()
	select {
	case c := <-calls:
		t.Fatalf("断る場合に SplitPane を呼んだ: %+v", c)
	default:
	}

	// 前の :tab.split の待ちがあれば断る。
	h.keys(":tab.split<CR>")
	h.settle()
	call := waitSplitCall(t, calls)
	h.keys("<C-^>:tab.split<CR>")
	h.settle()
	if msg := clientMessage(h, 0); !strings.Contains(msg, "前に切り出したタブのペインの client が繋ぐのを待っています") {
		t.Errorf("待ちの間の :tab.split: メッセージ = %q", msg)
	}
	noHint("前の :tab.split の待ちの間")
	select {
	case c := <-calls:
		t.Fatalf("待ちの間に SplitPane を呼んだ: %+v", c)
	default:
	}
	h.attachSplit(call, 2, "%2")
	h.settle()
	// 待っていたのは、最初に打ったときのタブ（b.txt）である。
	if a, b := clientTabs(h, 0), clientTabs(h, 1); a != "[a.txt]" || b != "[b.txt]" {
		t.Errorf("繋いだ後のタブ: A = %s、新しい client = %s", a, b)
	}
}

// :tab.split の待ちは、:diffsplit の見比べの待ちと別に持ち、同時に待てる。印は重ならず、それぞれの client がそれぞれを引き取る。
//
// req: FR-410
func TestTabSplitWithDiffPending(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "A\n", "b.txt": "B\n", "c.txt": "C\n"})
	calls := make(chan splitCall, 2)
	h := startTabSplit(t, dir, calls, nil, "a.txt", "b.txt")
	h.keys(":diffsplit c.txt<CR>")
	h.settle()
	diffCall := waitSplitCall(t, calls)
	h.keys(":tab.split<CR>")
	h.settle()
	tabCall := waitSplitCall(t, calls)
	if diffCall.token == tabCall.token {
		t.Fatalf("印が重なった: %q", diffCall.token)
	}
	h.attachSplit(tabCall, 2, "%2")
	h.attach(ClientInfo{ID: 3, Pane: "%3", WorkDir: dir, Files: []string{diffCall.file}, Env: []string{EnvSplit + "=" + diffCall.token}})
	h.settle()
	if got := clientTabs(h, 1); got != "[b.txt]" {
		t.Errorf("client 2 のタブ = %s", got)
	}
	if got := clientTabs(h, 2); got != "[c.txt]" {
		t.Errorf("client 3 のタブ = %s", got)
	}
	// :diffsplit は b.txt（打ったときのタブ）を見比べの片側にしている。b.txt を client 2 へ切り出しても、見比べは続く。
	if n := h.diffSessions(); n != 1 {
		t.Errorf("見比べの組の数 = %d, want 1", n)
	}
}
