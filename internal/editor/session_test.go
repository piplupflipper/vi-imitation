package editor

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
)

// withView が渡す session と、読み込んでいる client は、同じ client を対象にする。終わると、読み込んでいる client だけが元へ戻り、
// session の対象は替わらない。on は、読み込んでいる client を替えない。
func TestSessionKeepsItsClient(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "A\n", "b.txt": "B\n"})
	h := start(t, Config{WorkDir: dir}, "a.txt")
	h.attach(ClientInfo{ID: 2, Files: []string{filepath.Join(dir, "b.txt")}})
	h.e.do(func() {
		a, b := h.clients()[0], h.clients()[1]
		h.e.useClient(a)
		var kept session
		h.e.withView(b, func(e session) {
			if e.view != b || e.Editor.view != b {
				t.Errorf("withView(B) の中の対象 = client %d、読み込んでいる client = %d, want 2", e.view.info.ID, e.Editor.view.info.ID)
			}
			if s := e.on(a); s.view != a || s.tab() != a.v.cur || e.Editor.view != b {
				t.Error("on(A) の対象が A でないか、読み込んでいる client が替わった")
			}
			e.withView(nil, func(e session) {
				if e.view != b {
					t.Errorf("withView(nil) の中の対象 = client %d, want 2", e.view.info.ID)
				}
			})
			kept = e
		})
		kept.message = infoMessage("B")
		if h.e.view != a || h.messageInLoop().Text == "B" || b.v.message.Text != "B" {
			t.Errorf("withView の後: A のメッセージ = %q, B のメッセージ = %q", h.messageInLoop().Text, b.v.message.Text)
		}
	})
}

// A を読み込んだまま、B を対象にしてファイルの引数を補い始めても、候補は B の作業ディレクトリと環境変数で集める。
//
// req: FR-195, FR-199, FR-200
func TestSessionCompletesFilesOfItsClient(t *testing.T) {
	dirA := writeFiles(t, map[string]string{"a.txt": "A\n", "ina/x-in-a": "", "inb/x-wrong-env": ""})
	dirB := writeFiles(t, map[string]string{"b.txt": "B\n", "ina/x-wrong-dir": "", "inb/x-in-b": ""})
	h := start(t, Config{WorkDir: dirA}, "a.txt")
	p := h.attach(ClientInfo{ID: 2, WorkDir: dirB, Env: []string{"SESSION_TEST_SUB=inb"}, Files: []string{filepath.Join(dirB, "b.txt")}})
	p.keys(":e $SESSION_TEST_SUB/x-")
	h.settle()
	h.e.do(func() {
		a, b := h.clients()[0], h.clients()[1]
		a.info.Env = []string{"SESSION_TEST_SUB=ina"}
		h.e.useClient(a)
		if !h.e.on(b).wildStart(false) {
			t.Error("補い始めない")
		}
		if h.e.view != a {
			t.Error("読み込んでいる client が替わった")
		}
	})
	line := func() (s string) {
		b := h.clients()[1]
		if b.completionJob != nil {
			return "集めている途中"
		}
		return b.v.cur.state.CommandLine()
	}
	h.eventually("B の候補", func() bool { return line() != "集めている途中" })
	h.e.do(func() {
		if got := line(); got != "e inb/x-in-b" {
			t.Errorf("B のコマンドライン = %q", got)
		}
	})
}

// A を読み込んだまま、B を対象にして補うと、バッファの名前は B の作業ディレクトリからの相対パスになり、タブの送り先は B のほかの client になる。
//
// req: FR-195
func TestSessionCompletesNamesOfItsClient(t *testing.T) {
	dirA, dirB := writeFiles(t, map[string]string{"a.txt": "A\n"}), writeFiles(t, map[string]string{"b.txt": "B\n"})
	h := start(t, Config{WorkDir: dirA}, "a.txt")
	h.attach(ClientInfo{ID: 2, WorkDir: dirB, Files: []string{filepath.Join(dirB, "b.txt")}})
	h.e.do(func() {
		a, b := h.clients()[0], h.clients()[1]
		a.info.ID = 1
		h.e.useClient(a)
		if got := h.e.on(b).completionBuffers("b"); !slices.Equal(got, []string{"b.txt"}) {
			t.Errorf("バッファの名前 = %q", got)
		}
		if got := h.e.on(b).sendTargets(); !slices.Equal(got, []string{"1"}) {
			t.Errorf("タブの送り先 = %q", got)
		}
	})
}

// A を読み込んだまま、B を対象にして拡張機能に渡す一覧を作ると、タブの Own と名前、ジャンプリストは B のものになる。
//
// req: FR-107
func TestSessionListsItsClient(t *testing.T) {
	dirA, dirB := writeFiles(t, map[string]string{"a.txt": "A\n"}), writeFiles(t, map[string]string{"b.txt": "B\nb\n"})
	h := start(t, Config{WorkDir: dirA}, "a.txt")
	h.attach(ClientInfo{ID: 2, WorkDir: dirB, Files: []string{filepath.Join(dirB, "b.txt")}})
	h.e.do(func() {
		a, b := h.clients()[0], h.clients()[1]
		a.info.ID = 1
		h.e.useClient(a)
		at := func(c *clientView, line, col int) jumpEntry {
			return jumpEntry{buf: c.v.cur.id, pos: buffer.Position{Line: line, Byte: col}}
		}
		// 同じ行の古い項目は、一覧を作る前に除く。A の並びは変えない。
		a.v.jumps, a.v.jumpIdx = []jumpEntry{at(a, 0, 0), at(a, 0, 1)}, 2
		b.v.jumps, b.v.jumpIdx = []jumpEntry{at(b, 1, 0), at(b, 0, 0), at(b, 1, 1)}, 3
		var tabs []string
		for _, l := range h.e.on(b).editorList(ext.ListTabs).Tabs {
			if l.Own {
				tabs = append(tabs, l.Name)
			}
		}
		if !slices.Equal(tabs, []string{"b.txt"}) {
			t.Errorf("B のタブ = %q", tabs)
		}
		var jumps []string
		for _, j := range h.e.on(b).editorList(ext.ListJumps).Jumps {
			jumps = append(jumps, j.Name+":"+j.Text)
		}
		if !slices.Equal(jumps, []string{"b.txt:B", "b.txt:b"}) {
			t.Errorf("B のジャンプリスト = %q", jumps)
		}
		if len(a.v.jumps) != 2 || h.e.view != a {
			t.Error("A のジャンプリストか、読み込んでいる client が替わった")
		}
	})
}

// 語の説明の材料は 1 回だけ作るが、設定の今の値は、材料を作った client でなく、対象の client のタブのものである。
// A を読み込んだまま、B を対象にしても同じである。
//
// req: FR-459
func TestSessionHelpsItsClient(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "A\n", "b.txt": "B\n"})
	h := start(t, Config{WorkDir: dir}, "a.txt")
	p := h.attach(ClientInfo{ID: 2, Files: []string{filepath.Join(dir, "b.txt")}})
	h.keys(":option.set tab.width 3<CR>")
	p.keys(":option.set tab.width 5<CR>")
	h.settle()
	h.e.do(func() {
		a, b := h.clients()[0], h.clients()[1]
		h.e.useClient(a)
		now := func(e session) string {
			for _, en := range e.helpEntries("tab.width") {
				if v := fieldText(en, "今の値"); v != "" {
					return v
				}
			}
			return "無い"
		}
		if got := []string{now(h.e.here()), now(h.e.on(b)), now(h.e.on(a))}; !slices.Equal(got, []string{"3", "5", "3"}) {
			t.Errorf("A、B、A の順に求めた今の値 = %q", got)
		}
	})
}

// フォーカスのあるポップアップの間、tab は選んでいるタブを、keyView はポップアップのバッファを返す。無い間は、どちらも選んでいるタブである。
func TestSessionTabAndKeyView(t *testing.T) {
	h := start(t, Config{WorkDir: writeFiles(t, map[string]string{"a.txt": "A\n"})}, "a.txt")
	h.e.do(func() {
		e := h.e.here()
		tab := h.cur()
		if e.tab() != tab || e.keyView() != tab {
			t.Error("ポップアップが無いのに、tab か keyView が選んでいるタブでない")
		}
		f := e.openTextFloat("窓", "w", true)
		if e.tab() != tab || e.keyView() != f.bs {
			t.Error("フォーカスのあるポップアップの間、tab がタブでないか、keyView がポップアップのバッファでない")
		}
		e.closeFloat(true)
		if e.tab() != tab || e.keyView() != tab {
			t.Error("ポップアップを閉じた後、tab か keyView が選んでいるタブでない")
		}
	})
}
