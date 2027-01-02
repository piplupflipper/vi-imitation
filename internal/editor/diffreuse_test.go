package editor

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
)

// diff/start で分割したペインの使い回し（FR-509。diffstart.go の reusableDiffPane、diffReuse、showDiffTab）のテスト。
//
// どのテストも、ファイルを開いた client 1（右のペイン）と、diff/start が左に分割したペインの版の client（左のペイン）で始める。

// newVersion は、拡張機能 fake が buffer/create で作ったのと同じ、名前が title の編集を禁止したバッファを作り、番号を返す。
func (h *harness) newVersion(title string) (id ext.BufferID) {
	h.e.do(func() {
		bs := h.e.newBuffer(buffer.New("one\nTWO"), "", "")
		bs.title, bs.creator = title, "fake"
		bs.buf.SetReadOnly(true)
		id = bs.id
	})
	return id
}

// startDiffOf は、版 version を左、ファイル名が file のバッファを右にした diff/start を処理させ、結果を返す。
func (h *harness) startDiffOf(version ext.BufferID, file string) ext.DiffStartResult {
	h.t.Helper()
	var res ext.DiffStartResult
	h.e.do(func() {
		i := slices.IndexFunc(h.e.bufs, func(bs *bufferState) bool { return filepath.Base(bs.path) == file })
		var err error
		if res, err = h.e.diffStart("fake", ext.DiffStartParams{A: version, B: h.e.bufs[i].id}, nil); err != nil {
			h.t.Errorf("diffStart = %v", err)
		}
	})
	return res
}

// tabsOf は、client p のタブの名前を並びの順に返す。カーソルのあるタブには * を、名前の無いタブには中身を括弧に入れて付ける。
func (h *harness) tabsOf(p *peer) string {
	var names []string
	h.e.do(func() {
		c := h.clientOf(p.term)
		if c == nil {
			return
		}
		for _, bs := range c.tabs {
			name := bs.title
			switch {
			case bs.path != "":
				name = filepath.Base(bs.path)
			case name == "":
				name = "(" + bs.buf.Text() + ")"
			}
			if h.e.viewOf(c).cur == bs {
				name = "*" + name
			}
			names = append(names, name)
		}
	})
	return strings.Join(names, " ")
}

// noSplit は、SplitPane が呼ばれておらず、client が n 個であることを確かめる。
func (h *harness) noSplit(calls <-chan diffCall, n int) {
	h.t.Helper()
	h.e.do(func() {
		if len(calls) != 0 || h.e.diff.pending != nil || len(h.clients()) != n {
			h.t.Errorf("分割 = %d 回、待ち = %v、client = %d; want 0、false、%d", len(calls), h.e.diff.pending != nil, len(h.clients()), n)
		}
	})
}

// 左のペインに名前の無いタブがあると、版を閉じて次のファイルの diff/start を送っても、ペインを割らずに左の client のタブに次の版を足し、
// カーソルのあるタブにする。名前の無いタブは、未保存の本文も、アンドゥの履歴も、何も書いていない空のままでも残る。
// Wait を付けていても、その場で split を false にして応答し、editor/state は版でなくファイルのバッファを返す（#1008）。
//
// req: FR-509
func TestDiffStartReusesPane(t *testing.T) {
	for _, memo := range []string{"memo", ""} {
		t.Run("memo="+memo, func(t *testing.T) {
			h, calls, _, dir := startDerived(t, map[string]string{"a.txt": "one\ntwo\n", "b.txt": "one\nbee\n"})
			left, version := h.splitVersion(calls, dir, 2, "%2")
			left.keys(":tab.new<CR>")
			if memo != "" {
				left.keys("i" + memo + "<Esc>")
			}
			h.settle()
			if got, want := h.tabsOf(left), "HEAD:x *("+memo+")"; got != want {
				t.Fatalf("左のタブ = %q, want %q", got, want)
			}

			for _, file := range []string{"b.txt", "a.txt", "b.txt"} {
				h.keys(fmt.Sprintf(":fake.headdiff dispose %d<CR>", version))
				h.waitMessage("headdiff dispose err=<nil>")
				h.keys(fmt.Sprintf(":e %s<CR>:fake.headdiff wait base<CR>", filepath.Join(dir, file)))
				h.waitMessage("headdiff buf=")
				if msg := h.message(); !strings.Contains(msg, "split=false err=<nil>") {
					t.Fatalf("message = %q", msg)
				}
				h.noSplit(calls, 2)
				if got, want := h.tabsOf(left), "("+memo+") *HEAD:x"; got != want {
					t.Errorf("%s の後の左のタブ = %q, want %q", file, got, want)
				}
				h.e.do(func() {
					if len(h.e.diff.sessions) != 1 {
						t.Fatalf("見比べの組 = %d, want 1", len(h.e.diff.sessions))
					}
					s := h.e.diff.sessions[0]
					if s.bs[0].title != "HEAD:x" || filepath.Base(s.bs[1].path) != file {
						t.Errorf("組 = %q と %q, want HEAD:x と %s", s.bs[0].title, s.bs[1].path, file)
					}
					if got := h.e.editorState().Buffer; got != s.bs[1].id {
						t.Errorf("editor/state の buffer = %d, want %s の %d", got, file, s.bs[1].id)
					}
					version = s.bs[0].id
				})
			}

			left.keys(":bp<CR>")
			h.settle()
			if got, want := h.tabsOf(left), "*("+memo+") HEAD:x"; got != want {
				t.Fatalf("戻った後の左のタブ = %q, want %q", got, want)
			}
			if memo != "" {
				h.e.do(func() {
					if !h.cur().buf.Modified() {
						t.Error("メモの未保存の印が消えた")
					}
				})
				left.keys("u")
				h.settle()
				if got, want := h.tabsOf(left), "*() HEAD:x"; got != want {
					t.Errorf("u の後の左のタブ = %q, want %q", got, want)
				}
			}
		})
	}
}

// 版が左の client の裏のタブに残っていれば（buffer/update で差し替える拡張機能）、diff/start は版のタブを表に出す。
// diff/start で分割したペインの client のものでないタブ（利用者が起動した client）は、表に出さない。
//
// req: FR-509
func TestDiffStartShowsTab(t *testing.T) {
	h, calls, _, dir := startDerived(t, map[string]string{"a.txt": "one\ntwo\n", "b.txt": "one\nbee\n", "c.txt": "c\n"})
	left, version := h.splitVersion(calls, dir, 2, "%2")
	left.keys(":tab.new<CR>imemo<Esc>")
	h.keys(fmt.Sprintf(":e %s<CR>", filepath.Join(dir, "b.txt")))
	h.settle()
	if res := h.startDiffOf(version, "b.txt"); res.Split {
		t.Error("ペインを割った")
	}
	h.noSplit(calls, 2)
	if got, want := h.tabsOf(left), "*HEAD:x (memo)"; got != want {
		t.Errorf("左のタブ = %q, want %q", got, want)
	}

	user := h.attach(ClientInfo{ID: 3, Pane: "%3", WorkDir: dir, Files: []string{filepath.Join(dir, "c.txt")}})
	other := h.newVersion("HEAD:y")
	h.e.do(func() {
		h.e.withView(h.clientOf(user.term), func(e session) { e.addTab(e.findBuffer(other).view) })
	})
	h.startDiffOf(other, "b.txt")
	if got, want := h.tabsOf(user), "*c.txt HEAD:y"; got != want {
		t.Errorf("利用者が起動した client のタブ = %q, want %q", got, want)
	}
}

// 左の client が入力の途中なら、版をタブに足して見比べを始めるだけで、カーソルのあるタブは替えない。続けて打ったキーはメモに入る。
// 版が裏のタブにあるときも同じである。入力を終えた後の diff/start では、版を表に出す。
//
// req: FR-509
func TestDiffStartKeepsTabWhileTyping(t *testing.T) {
	for _, tt := range []struct {
		name, before, after, memo string
	}{
		{"insert", "A more", " text<Esc>", "memo more text"},
		{"command line", ":s/memo", "/note/<CR>", "note"},
		{"visual", "0v", "ld", "mo"},
		{"operator", "0d", "l", "emo"},
		{"register", `"`, "ayyp", "memo\nmemo"},
	} {
		for _, hidden := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s hidden=%v", tt.name, hidden), func(t *testing.T) {
				h, calls, _, dir := startDerived(t, map[string]string{"a.txt": "one\ntwo\n"})
				left, version := h.splitVersion(calls, dir, 2, "%2")
				left.keys(":tab.new<CR>imemo<Esc>")
				h.settle()
				want := "HEAD:x *(memo)"
				if !hidden {
					h.keys(fmt.Sprintf(":fake.headdiff dispose %d<CR>", version))
					h.waitMessage("headdiff dispose err=<nil>")
					version = h.newVersion("HEAD:y")
					want = "*(memo) HEAD:y"
				}
				left.keys(tt.before)
				h.settle()
				if tt.name == "insert" {
					want = strings.Replace(want, "(memo)", "(memo more)", 1)
				}
				h.startDiffOf(version, "a.txt")
				h.noSplit(calls, 2)
				if got := h.tabsOf(left); got != want {
					t.Errorf("左のタブ = %q, want %q", got, want)
				}
				if n := h.diffSessions(); n != 1 {
					t.Errorf("見比べの組 = %d, want 1", n)
				}
				if !hidden {
					// 最後にキーを受けたのが左の client でも、割ったときと同じく、editor/state は右のファイルのバッファを返す。
					h.e.do(func() {
						if got, want := h.e.editorState().Buffer, h.clients()[0].tabs[0].id; got != want {
							t.Errorf("editor/state の buffer = %d, want a.txt の %d", got, want)
						}
					})
				}
				left.keys(tt.after)
				h.settle()
				h.e.do(func() {
					c := h.clientOf(left.term)
					if got := h.e.viewOf(c).cur.buf.Text(); got != tt.memo {
						t.Errorf("続けて打った後のメモ = %q, want %q", got, tt.memo)
					}
					if got := h.e.findBuffer(version).buf.Text(); got != "one\nTWO" {
						t.Errorf("版 = %q", got)
					}
				})
				h.startDiffOf(version, "a.txt")
				h.e.do(func() {
					if cur := h.e.viewOf(h.clientOf(left.term)).cur; cur.id != version {
						t.Errorf("入力を終えた後の左のタブ = %q, want 版", h.e.bufferName(cur.bufferState))
					}
				})
			})
		}
	}
}

// 左の client に、届いてまだ処理していないキーがあるか、キーの処理を止めて待っている間は、カーソルのあるタブを替えず、キーはメモに入る。
//
// req: FR-509
func TestDiffStartKeepsTabWhileWaiting(t *testing.T) {
	h, calls, _, dir := startDerived(t, map[string]string{"a.txt": "one\ntwo\n"})
	left, version := h.splitVersion(calls, dir, 2, "%2")
	left.keys(":tab.new<CR>imemo<Esc>")
	h.settle()
	h.e.do(func() {
		c := h.clientOf(left.term)
		for _, k := range editcmd.MustParseKeys("A!<Esc>") {
			h.e.keys.push(keyInput{c: c, key: k})
		}
		if _, err := h.e.diffStart("fake", ext.DiffStartParams{A: version, B: h.clients()[0].tabs[0].id}, nil); err != nil {
			t.Errorf("diffStart = %v", err)
		}
	})
	h.settle()
	if got, want := h.tabsOf(left), "HEAD:x *(memo!)"; got != want {
		t.Errorf("左のタブ = %q, want %q", got, want)
	}

	// 外部のコマンド（:r !{cmd} など）の終わりを待っている間も替えない。出力はメモに入るためである。
	h.e.do(func() {
		h.e.shell = &shellJob{client: h.clientOf(left.term), cancel: func() {}}
		if _, err := h.e.diffStart("fake", ext.DiffStartParams{A: version, B: h.clients()[0].tabs[0].id}, nil); err != nil {
			t.Errorf("diffStart = %v", err)
		}
		h.e.shell = nil
	})
	if got, want := h.tabsOf(left), "HEAD:x *(memo!)"; got != want {
		t.Errorf("外部のコマンドを待つ間の左のタブ = %q, want %q", got, want)
	}
}

// leaveMemo は、版の client p に名前の無い空のタブを開いてから、版 version を閉じ、空のタブだけを残す。
func (h *harness) leaveMemo(p *peer, version ext.BufferID) {
	h.t.Helper()
	p.keys(":tab.new<CR>")
	h.settle()
	h.e.do(func() { h.e.closeBufferState(h.e.findBuffer(version)) })
}

// タブでない版が右の側（B）のときも、右に割ったペインを使い回す。見比べの左右は、ファイルが左、版が右のままである。
//
// req: FR-509
func TestDiffStartReusesRightPane(t *testing.T) {
	h, calls, _, dir := startDerived(t, map[string]string{"a.txt": "one\ntwo\n"})
	h.keys(":fake.headdiff<CR>")
	call := waitSplit(t, calls)
	if call.left {
		t.Fatalf("SplitPane = %+v, want 右に開く", call)
	}
	right := h.attach(ClientInfo{ID: 2, Pane: "%2", WorkDir: dir, Env: call.env()})
	var version ext.BufferID
	h.e.do(func() { version = h.clientOf(right.term).tabs[0].id })
	h.leaveMemo(right, version)

	h.keys("<Esc>:fake.headdiff<CR>")
	h.eventually("使い回した見比べ", func() bool { return len(h.e.diff.sessions) == 1 })
	h.noSplit(calls, 2)
	if got, want := h.tabsOf(right), "() *HEAD:x"; got != want {
		t.Errorf("右のタブ = %q, want %q", got, want)
	}
	h.e.do(func() {
		s := h.e.diff.sessions[0]
		if filepath.Base(s.bs[0].path) != "a.txt" || s.bs[1].title != "HEAD:x" {
			t.Errorf("組 = %q と %q, want a.txt と HEAD:x", h.e.bufferName(s.bs[0].bufferState), h.e.bufferName(s.bs[1].bufferState))
		}
		if got := h.e.editorState().Buffer; got != s.bs[0].id {
			t.Errorf("editor/state の buffer = %d, want a.txt の %d", got, s.bs[0].id)
		}
	})
}

// 使い回せる client が無ければ、今までどおりペインを割る。
//
//   - 左のペインに版のほかのタブが無ければ、版を閉じるとペインも閉じる
//   - 見比べの側が、分割したときと違う
//   - 左の client のタブが、まだ見比べの組に入っている
//   - 左の client がシェルの背面で止まっている
//   - 利用者が :diffsplit で開いた client は、同じ側にあっても使い回さない
//
// req: FR-509
func TestDiffStartSplitsWithoutReusablePane(t *testing.T) {
	files := map[string]string{"a.txt": "one\ntwo\n", "b.txt": "bee\n"}
	t.Run("no other tab", func(t *testing.T) {
		h, calls, _, dir := startDerived(t, files)
		left, version := h.splitVersion(calls, dir, 2, "%2")
		h.keys(fmt.Sprintf(":fake.headdiff dispose %d<CR>", version))
		h.eventually("左の client の終わり", func() bool { return len(left.term.exits()) == 1 })
		h.waitMessage("headdiff dispose err=<nil>")
		h.splitVersion(calls, dir, 3, "%3")
	})
	t.Run("other side", func(t *testing.T) {
		h, calls, _, dir := startDerived(t, files)
		left, version := h.splitVersion(calls, dir, 2, "%2")
		h.leaveMemo(left, version)
		h.keys("<Esc>:fake.headdiff<CR>") // タブでない版を右の側（B）にする
		if call := waitSplit(t, calls); call.from != "%1" || call.left {
			t.Errorf("SplitPane = %+v, want %%1 の右", call)
		}
		if got, want := h.tabsOf(left), "*()"; got != want {
			t.Errorf("左のタブ = %q, want %q", got, want)
		}
	})
	t.Run("suspended", func(t *testing.T) {
		h, calls, _, dir := startDerived(t, files)
		left, version := h.splitVersion(calls, dir, 2, "%2")
		h.leaveMemo(left, version)
		h.e.do(func() { h.clientOf(left.term).suspendID = 1 })
		version = h.newVersion("HEAD:y")
		if res := h.startDiffOf(version, "a.txt"); !res.Split {
			t.Error("止まっている client を使い回した")
		}
		call := waitSplit(t, calls)
		// 止まっていた client が続くと、候補が 2 つになる。最後に割ったペインの client を使う。
		last := h.attach(ClientInfo{ID: 3, Pane: "%3", WorkDir: dir, Env: call.env()})
		h.leaveMemo(last, version)
		h.e.do(func() { h.clientOf(left.term).suspendID = 0 })
		if res := h.startDiffOf(h.newVersion("HEAD:z"), "a.txt"); res.Split {
			t.Error("ペインを割った")
		}
		if got, want := h.tabsOf(last), "() *HEAD:z"; got != want {
			t.Errorf("最後に割ったペインのタブ = %q, want %q", got, want)
		}
		if got, want := h.tabsOf(left), "*()"; got != want {
			t.Errorf("先に割ったペインのタブ = %q, want %q", got, want)
		}
	})
	// 左のペインの版がまだ見比べの組に入っていれば（git.diffHead を続けて打った）、メモのタブがあっても無くても割る。
	for _, memo := range []bool{false, true} {
		t.Run(fmt.Sprintf("still in diff memo=%v", memo), func(t *testing.T) {
			h, calls, _, dir := startDerived(t, files)
			left, _ := h.splitVersion(calls, dir, 2, "%2")
			want := "*HEAD:x"
			if memo {
				left.keys(":tab.new<CR>")
				want = "HEAD:x *()"
			}
			h.keys(fmt.Sprintf(":e %s<CR>", filepath.Join(dir, "b.txt")))
			h.settle()
			if res := h.startDiffOf(h.newVersion("HEAD:y"), "b.txt"); !res.Split {
				t.Error("a.txt と見比べている client を使い回した")
			}
			call := waitSplit(t, calls)
			if call.from != "%1" || !call.left {
				t.Errorf("SplitPane = %+v, want %%1 の左", call)
			}
			second := h.attach(ClientInfo{ID: 3, Pane: "%3", WorkDir: dir, Env: call.env()})
			if got := h.tabsOf(left); got != want {
				t.Errorf("先に割ったペインのタブ = %q, want %q", got, want)
			}
			if got, want := h.tabsOf(second), "*HEAD:y"; got != want {
				t.Errorf("後に割ったペインのタブ = %q, want %q", got, want)
			}
			if n := h.diffSessions(); n != 2 {
				t.Errorf("見比べの組 = %d, want 2", n)
			}
		})
	}
	t.Run("diffsplit", func(t *testing.T) {
		h, calls, _, dir := startDerived(t, files)
		h.keys(":diffsplit b.txt<CR>")
		call := waitSplit(t, calls)
		user := h.attach(ClientInfo{ID: 2, Pane: "%2", WorkDir: dir, Files: []string{call.file}, Env: call.env()})
		h.settle()
		h.keys("<Esc>:diffoff<CR>:fake.headdiff<CR>") // 見比べを終え、:diffsplit のペインと同じ右の側に出す
		if call := waitSplit(t, calls); call.from != "%1" || call.left {
			t.Errorf("SplitPane = %+v, want %%1 の右", call)
		}
		if got, want := h.tabsOf(user), "*b.txt"; got != want {
			t.Errorf(":diffsplit の client のタブ = %q, want %q", got, want)
		}
	})
}

// 使い回した client も、ファイルの client が終わると、未保存のメモがあれば閉じずに知らせ、変更が無ければ閉じる。
//
// req: FR-400, FR-509
func TestDiffStartReusedPaneClosesWithOrigin(t *testing.T) {
	for _, memo := range []string{"memo", ""} {
		t.Run("memo="+memo, func(t *testing.T) {
			h, calls, _, dir := startDerived(t, map[string]string{"a.txt": "one\ntwo\n"})
			h.attach(ClientInfo{ID: 9, Pane: "%9", WorkDir: dir}) // server を終わらせないための、関係の無い client
			left, version := h.splitVersion(calls, dir, 2, "%2")
			left.keys(":tab.new<CR>")
			if memo != "" {
				left.keys("i" + memo + "<Esc>")
			}
			h.settle()
			h.keys(fmt.Sprintf(":fake.headdiff dispose %d<CR>", version))
			h.waitMessage("headdiff dispose err=<nil>")
			h.startDiffOf(h.newVersion("HEAD:y"), "a.txt")
			h.noSplit(calls, 3)

			h.keys(":q<CR>")
			h.eventually("ファイルの client の終わり", func() bool { return h.e.findClient(1) == nil })
			if memo == "" {
				h.eventually("左の client の終わり", func() bool { return len(left.term.exits()) == 1 })
				return
			}
			h.e.do(func() {
				c := h.clientOf(left.term)
				if c == nil {
					t.Fatal("未保存のメモのある左の client が終わった")
				}
				if msg := h.e.viewOf(c).message.Text; !strings.Contains(msg, "未保存の変更があるので閉じません") {
					t.Errorf("左の client のメッセージ = %q", msg)
				}
			})
			if got, want := h.tabsOf(left), "(memo) *HEAD:y"; got != want {
				t.Errorf("左のタブ = %q, want %q", got, want)
			}
		})
	}
}
