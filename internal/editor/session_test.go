package editor

import (
	"path/filepath"
	"testing"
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
