package editor

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// この節は、ポップアップの部品の種類ごとに違う性質（floatKind.traits）を、画面、拡張機能への知らせ、記録に出る形で確かめる。

// popupColors は、ポップアップの窓と、選んでいる項目の行を、背景の色で見分けるための色である。
var popupColors = map[string]ui.Attr{ui.StylePopup: {Bg: ui.RGB(1, 2, 3)}, ui.StylePopupSelected: {Bg: ui.RGB(4, 5, 6)}}

// popupBox は、偽の端末 f の最後の画面の、ポップアップの窓の幅（枠線を除く）と、選んでいる項目の色で描いた行の文字列を返す。
// 窓を描いていなければ、幅は 0 である。
func (f *fakeTerm) popupBox() (width int, selected []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	g := f.last.Grid
	if g == nil {
		return 0, nil
	}
	for row := range f.h {
		n, sel := 0, ""
		for col := range f.w {
			cell := g.At(row, col)
			chosen := cell.Attr.Bg == popupColors[ui.StylePopupSelected].Bg
			if chosen {
				sel += cell.Text
			}
			if chosen || cell.Attr.Bg == popupColors[ui.StylePopup].Bg {
				n++
			}
		}
		width = max(width, n)
		if sel != "" {
			selected = append(selected, strings.TrimSpace(sel))
		}
	}
	return width, selected
}

// 一覧と木の窓は、カーソルの行を選んでいる項目の色で描く。テキストと入力の行の窓では、その色を使わない。
// 入力の行の窓は、長く打っても先頭が横に隠れないように上限の幅にし、テキスト、一覧、木の窓は、中身の幅に合わせる。
func TestPopupWindowByKind(t *testing.T) {
	term := newFakeTerm()
	term.w, term.h = 100, 24
	h := startTerm(t, term, Config{Extensions: fakeSpecs(t), Colors: popupColors, Options: noIcons})
	width := map[string]int{}
	for _, tt := range []struct{ kind, shown, selected string }{
		{"wtext", "end", ""},
		{"list", "close me", "first"},
		{"tree", "lazy", "▸ dir"},
		{"input", "old", ""},
	} {
		h.keys(":fake.popup " + tt.kind + "<CR>")
		h.eventually(tt.kind+" の窓", func() bool {
			w, _ := term.popupBox()
			return h.floatInLoop() != nil && w > 0 && strings.Contains(term.screen(), tt.shown)
		})
		w, selected := term.popupBox()
		width[tt.kind] = w
		if got := strings.Join(selected, ","); got != tt.selected {
			t.Errorf("%s: 選んでいる項目の色の行 = %q, want %q", tt.kind, got, tt.selected)
		}
		h.keys("<Esc>")
		h.eventually(tt.kind+" の窓を消す", func() bool { w, _ := term.popupBox(); return h.floatInLoop() == nil && w == 0 })
	}
	// 中身は、どれも入力の行の窓の幅の半分より短い。
	for _, kind := range []string{"wtext", "list", "tree"} {
		if width[kind] > width["input"]/2 {
			t.Errorf("%s の窓の幅 = %d（入力の行の窓は %d）。中身の幅に合わせるはず", kind, width[kind], width["input"])
		}
	}
}

// 一覧、木、入力の行、ファインダー、組のポップアップは、:tabopen でタブへ広げられない。断って、ポップアップを開いたままにする。
//
// req: FR-70
func TestTabopenRefusesParts(t *testing.T) {
	const refused = "一覧、木、入力の行、出力と入力の行の組、切り替えの部品のポップアップはタブへ広げられません"
	for _, tt := range []struct {
		// open は、部品を開くコマンド、opened は、開いた後に fake が出す知らせの始まりである。
		kind, open, opened string
		// normal は、ノーマルモードにするキーである。
		normal string
	}{
		{"list", ":fake.popup list<CR>", "opened ", ""},
		{"tree", ":fake.popup tree<CR>", "opened ", ""},
		{"input", ":fake.popup input<CR>", "opened ", ""},
		// popup/open で開いたファインダーは、インサートモードで始まり、<Esc> で閉じる。pane/open の center なら、ノーマルモードで始まる。
		{"finder", ":fake.pane center finder<CR>", "pane ", ""},
		{"console", ":fake.popup console<CR>", "opened ", "<Esc>"},
	} {
		t.Run(tt.kind, func(t *testing.T) {
			h := start(t, Config{Extensions: fakeSpecs(t)})
			h.keys(tt.open)
			h.eventually("ポップアップ", func() bool { return h.floatInLoop() != nil })
			var view uint64
			h.e.do(func() { view = h.floatInLoop().id })
			h.waitShown(fmt.Sprintf("%s%d err=<nil>", tt.opened, view))
			h.keys(tt.normal + ":tabopen<CR>")
			h.settle()
			h.eventually("断った知らせ", func() bool { return h.messageInLoop().Text == refused })
			h.e.do(func() {
				if f := h.floatInLoop(); f == nil || f.id != view || !f.focused {
					t.Errorf("ポップアップが閉じたか、フォーカスを失った")
				}
				if n := len(h.clients()[0].tabs); n != 1 {
					t.Errorf("タブ = %d 個, want 1", n)
				}
			})
		})
	}
}

// 木、入力の行、ファインダーへの view/append は、書き足す部品ではないので捨てる。中身は変わらない。
//
// req: FR-272
func TestViewAppendToOtherParts(t *testing.T) {
	h := start(t, Config{Extensions: fakeSpecs(t), Options: noIcons})
	for _, tt := range []struct {
		// kind の部品で keys を打つと、fake が say hello を選んだものとして view/append を送り返す。
		kind, keys string
		// next は、書き足しの後に fake が知らせを返すキー、noted は、その知らせの種類である。fake は知らせを受けた順に送るので、
		// この知らせが届いた時点で、本体は view/append を処理し終えている。
		next, noted string
		// want は、その時点の、部品のバッファの中身（ファインダーは入力の行と一覧）である。
		want string
	}{
		{"saytree", "<CR>", "x", "kind=3 ", "  item"},
		{"input", "ccsay hello<CR><Esc>", "x", "kind=3 ", "say hello"},
		{"sayfinder", "<CR>", "q", "kind=2 ", "q|item"},
	} {
		h.keys(":fake.popup " + tt.kind + "<CR>")
		h.eventually(tt.kind+" のポップアップ", func() bool { return h.floatInLoop() != nil })
		var view uint64
		h.e.do(func() { view = h.floatInLoop().id })
		h.waitPopupOpened(view)
		// noted は、fake がこの部品について出した、始まりが text の知らせが届くまで待つ。
		noted := func(text string) {
			t.Helper()
			head := fmt.Sprintf("view %d %s", view, text)
			h.eventually(head, func() bool { return h.shownPrefix(head) })
		}
		h.keys(tt.keys)
		noted("kind=1 item=say hello ")
		h.keys(tt.next)
		noted(tt.noted)
		var parts []string
		h.e.do(func() {
			for _, bs := range h.floatInLoop().buffers() {
				parts = append(parts, bs.buf.Text())
			}
		})
		if got := strings.Join(parts, "|"); got != tt.want {
			t.Errorf("%s: 書き足しの後の中身 = %q, want %q", tt.kind, got, tt.want)
		}
		h.keys("<Esc>")
		h.eventually(tt.kind+" を閉じる", func() bool { return h.floatInLoop() == nil })
	}
}

// ペインに出した入力の行かファインダーで選んだ後の editor/open は、一覧と同じく、端末多重化ソフトのフォーカスを元の client のペインへ戻す。
// 組で入力を送った後の editor/open は、続けて打つので、フォーカスをペインに残す。
//
// req: FR-115
func TestPaneFocusAfterSelectByKind(t *testing.T) {
	opened := fakeOpenedPath(os.Getpid())
	if err := os.WriteFile(opened, []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(opened) })
	for _, tt := range []struct {
		kind, keys string
		// returns は、選んだ後にフォーカスを戻すことを表す。
		returns bool
	}{
		{"input", "ccopen<Esc><CR>", true},
		{"openfinder", "<CR>", true},
		{"console", "slow<CR><CR>", false},
	} {
		t.Run(tt.kind, func(t *testing.T) {
			var calls muxCalls
			cfg := Config{Extensions: fakeSpecs(t)}
			calls.config(&cfg)
			var mu sync.Mutex
			var asked int
			focused := make(chan struct{}, 8)
			cfg.PaneFocused = func(string) (bool, error) {
				mu.Lock()
				defer mu.Unlock()
				asked++
				return true, nil
			}
			cfg.FocusPane = func(string, string) error { focused <- struct{}{}; return nil }
			h := start(t, cfg)
			h.e.do(func() { h.e.paneFocus = time.Hour }) // 選んでから届くまでの上限を、負荷に依らなくする
			a := h.attach(ClientInfo{ID: 2, Pane: "%9"})
			a.keys(":fake.pane " + tt.kind + "<CR>")
			h.eventually("OpenPane", func() bool { _, ok := calls.last(true); return ok })
			call, _ := calls.last(true)
			comp := h.attachComponent(call.view, true)
			h.waitPaneOpened(call.view)
			// wait は、フォーカスを戻すのを待つ。
			wait := func(what string) {
				t.Helper()
				select {
				case <-focused:
				case <-time.After(30 * time.Second):
					t.Fatalf("%s: フォーカスを戻さない", what)
				}
			}
			comp.keys(tt.keys)
			if tt.returns {
				h.waitShown("picked open")
				wait("選んだ後")
				return
			}
			// fake は、slow を受けた後、release のファイルができるまで editor/open を送らない。その間に空の行を送る。空でない行では、送った後に
			// 入力の行が空になった知らせ（input/change）も届き、それだけでフォーカスを戻さなくなるので、空の行で確かめる。
			for _, item := range []string{"slow", ""} {
				head := fmt.Sprintf("view %d kind=1 item=%s key=", call.view, item)
				h.eventually("送った入力の知らせ "+item, func() bool { return h.shownPrefix(head) })
			}
			// フォーカスを戻す問い合わせは別の goroutine がするので、来ないことは、その前の、戻す印が立っていないことでも確かめる。
			h.e.do(func() {
				if _, marked := h.e.extFromPane["fake"]; marked {
					t.Error("入力を送った後に、続く editor/open でフォーカスを戻す印が立っている")
				}
			})
			release := fakeReleasePath(os.Getpid(), "slow")
			t.Cleanup(func() { _ = os.Remove(release) })
			if err := os.WriteFile(release, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			h.waitShown("picked slow")
			wantAsked := func(what string, n int) {
				t.Helper()
				mu.Lock()
				defer mu.Unlock()
				if asked != n {
					t.Errorf("%s: フォーカスを戻す問い合わせ = %d 回, want %d", what, asked, n)
				}
			}
			wantAsked("入力を送った後", 0)
			// 同じペインで、LeavePane を付けた editor/open を送るキー（zl）を打つと、フォーカスを戻す。
			comp.keys("<Esc>zl")
			wait("zl の後")
			wantAsked("zl の後", 1)
		})
	}
}

// プレビュー付きの一覧のキーの集計は、記録の kind に、部品の種類を書く（#491）。
func TestListKeyStatsKind(t *testing.T) {
	for _, tt := range []struct {
		kind      ext.ViewKind
		down      string
		wantsKind string
	}{
		{ext.ViewTree, "j", "tree"},
		{ext.ViewFinder, "<C-n>", "finder"},
	} {
		t.Run(tt.wantsKind, func(t *testing.T) {
			dir, state := previewDir(t), t.TempDir()
			term := newFakeTerm()
			term.w, term.h = 200, 12
			h := startTerm(t, term, Config{WorkDir: dir, StateDir: state})
			var items []ext.ViewItem
			for _, name := range []string{"x1.txt", "x2.txt"} {
				items = append(items, ext.ViewItem{ID: name, Label: name, Preview: pvOf(filepath.Join(dir, name))})
			}
			f := openPreviewFloat(h, tt.kind, items)
			h.eventually("集計", func() bool { return f.stats != nil })
			h.keys(tt.down + "<Esc>")
			h.eventually("閉じる", func() bool { return h.floatInLoop() == nil })
			lines, raw := readListStats(t, state)
			if len(lines) != 1 || lines[0].Kind != tt.wantsKind || lines[0].Keys != 1 {
				t.Errorf("記録 = %s, want kind が %q で keys が 1 の 1 行", raw, tt.wantsKind)
			}
		})
	}
}

// プレビューの欄は、一覧、木、ファインダーだけが持つ。テキストと入力の行の部品が preview を付けても、付けないときと同じ画面を描く。
//
// req: FR-149
func TestPreviewIgnoredByOtherParts(t *testing.T) {
	for _, c := range []ext.ViewComponent{
		{Kind: ext.ViewText, Title: "title", Text: "body"},
		{Kind: ext.ViewInput, Title: "title", Text: "body"},
	} {
		t.Run(string(c.Kind), func(t *testing.T) {
			screen := func(preview bool) string {
				term := newFakeTerm()
				term.w, term.h = 200, 12
				h := startTerm(t, term, Config{})
				c := c
				c.Preview = preview
				h.e.do(func() {
					f := h.e.newComponentFloat(c, "")
					f.center, f.focused = true, true
					h.e.openFloat(f)
				})
				h.eventually("窓", func() bool { return strings.Contains(term.screen(), "body") })
				return term.screen()
			}
			if without, with := screen(false), screen(true); with != without {
				t.Errorf("preview を付けた画面:\n%s\n付けない画面:\n%s", with, without)
			}
		})
	}
}
