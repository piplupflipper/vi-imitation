package editor

import (
	"strings"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/command"
)

// keyTimeoutStep は、typeSteps の steps の中で、キーの列の代わりに、キーの時間切れを起こすことを表す。
const keyTimeoutStep = "時間切れ"

// typeSteps は、steps のキーの列を順に送る。keyTimeoutStep では、キーのタイマーを待たずに、時間切れの知らせをイベントループへ送る。
func (h *harness) typeSteps(steps ...string) {
	h.t.Helper()
	for _, s := range steps {
		if s != keyTimeoutStep {
			h.keys(s)
			continue
		}
		h.settle()
		var f keyFire
		h.e.do(func() { f = keyFire{c: h.e.op, gen: h.e.op.keyGen} })
		h.e.keyFireCh <- f
		h.e.do(func() {}) // 周回の終わりに確定させるのを待つ。先に次のキーが列に届くと、続けて打ったキーとして扱う（flushLate）
	}
	h.settle()
}

// startPopupKeymap は、ノーマルモードのキーマップ normal（右辺はキーの列）と actions（右辺は操作の ID）で起動し、
// open を打ってカーソルの近くのフォーカスの無いポップアップを出す。出したポップアップの番号を返す。
// 時間切れは typeSteps の keyTimeoutStep だけで起きる。
func startPopupKeymap(t *testing.T, normal, actions map[string]string, open string) (*harness, uint64) {
	t.Helper()
	dir := writeFiles(t, map[string]string{"a.provft": "abc\ndef\nghi\n"})
	h := start(t, Config{
		WorkDir: dir, Extensions: providerSpecs(t), FileTypes: map[string]string{".provft": "provft"},
		Keymap:        map[string]map[string]string{"normal": normal},
		KeymapActions: map[string]map[string]string{"normal": actions},
		KeyTimeout:    time.Hour,
	}, "a.provft")
	h.keys(open)
	var id uint64
	h.eventually(open+" のポップアップ", func() bool {
		if h.floatInLoop() == nil {
			return false
		}
		id = h.floatInLoop().id
		return true
	})
	return h, id
}

// <C-w> で始まる割り当てがノーマルモードのキーマップにあって、<C-w> が展開の層に溜まっている間も、
// ポップアップへフォーカスを入れる列（<C-w>w と、popup-focus か <C-w>w を割り当てた列）では、カーソルの近くのポップアップを閉じない。
// ほかの働きになる列では、その働きの前に閉じる。
//
// req: FR-68
func TestPopupFocusWithCtrlWKeymap(t *testing.T) {
	const (
		focused = "フォーカスあり"
		waiting = "フォーカスなしで残る"
		closed  = "閉じる"
	)
	sub := map[string]string{"<C-w>v": ":s/a/A/<CR>"}
	with := func(lhs, rhs string) map[string]string { return map[string]string{"<C-w>v": ":s/a/A/<CR>", lhs: rhs} }
	const plain, replaced = "abc\ndef\nghi", "Abc\ndef\nghi"
	for _, tt := range []struct {
		name            string
		normal, actions map[string]string
		steps           []string
		want, text      string
	}{
		{"割り当てなしの <C-w>w", nil, nil, []string{"<C-w>w"}, focused, plain},
		{"<C-w>w", sub, nil, []string{"<C-w>w"}, focused, plain},
		{"w にも割り当てのある <C-w>w", with("w", "x"), nil, []string{"<C-w>w"}, focused, plain},
		{"w で始まる割り当てのある <C-w>w", with("ww", "x"), nil, []string{"<C-w>w"}, focused, plain},
		{"<C-w> の後の待ち", sub, nil, []string{"<C-w>"}, waiting, plain},
		{"時間切れの後の w", sub, nil, []string{"<C-w>", keyTimeoutStep, "w"}, focused, plain},

		{"<C-w><C-w> に <C-w>w", with("<C-w><C-w>", "<C-w>w"), nil, []string{"<C-w><C-w>"}, focused, plain},
		{"<C-w>p に <C-w>w", with("<C-w>p", "<C-w>w"), nil, []string{"<C-w>p"}, focused, plain},
		{"<C-w>p に popup-focus", sub, map[string]string{"<C-w>p": "popup-focus"}, []string{"<C-w>p"}, focused, plain},
		{"<C-w><C-w> に popup-focus", sub, map[string]string{"<C-w><C-w>": "popup-focus"}, []string{"<C-w><C-w>"}, focused, plain},
		{"3 個のキーの列に <C-w>w", with("<C-w>ab", "<C-w>w"), nil, []string{"<C-w>a", "b"}, focused, plain},
		// 3 個目のキー（c）にも割り当てがあっても、<C-w>ac の途中のキーなので展開しない（#1027）。
		{"3 個のキーの列に popup-focus", map[string]string{"<C-w>ab": "x", "c": "x"}, map[string]string{"<C-w>ac": "popup-focus"}, []string{"<C-w>ac"}, focused, plain},
		{"3 個のキーの列の途中の時間切れ", map[string]string{"<C-w>ab": "x", "c": "x"}, map[string]string{"<C-w>ac": "popup-focus"}, []string{"<C-w>a", keyTimeoutStep, "c"}, focused, plain},
		{"長い列のある <C-w>p の時間切れ", map[string]string{"<C-w>p": "<C-w>w", "<C-w>pp": "x"}, nil, []string{"<C-w>p", keyTimeoutStep}, focused, plain},

		{"<C-w>v", sub, nil, []string{"<C-w>v"}, closed, replaced},
		{"長い列のある <C-w>v の時間切れ", with("<C-w>vv", "x"), nil, []string{"<C-w>v", keyTimeoutStep}, closed, replaced},
		{"<C-w><C-w> にほかの働き", with("<C-w><C-w>", ":s/b/B/<CR>"), nil, []string{"<C-w><C-w>"}, closed, "aBc\ndef\nghi"},
		{"<C-w>w にほかの働き", with("<C-w>w", ":s/b/B/<CR>"), nil, []string{"<C-w>w"}, closed, "aBc\ndef\nghi"},
		{"オペレーターで止まる列", with("<C-w>d", "d"), nil, []string{"<C-w>d"}, closed, plain},
		{"ほかの操作の ID の <C-w>u", sub, map[string]string{"<C-w>u": "undo"}, []string{"<C-w>u"}, closed, plain},
		{"割り当ての無い <C-w>x", sub, nil, []string{"<C-w>x"}, closed, plain},

		{"<C-w> で始まらない接頭辞", map[string]string{"<C-w>v": "x", "gz": "x"}, nil, []string{"g"}, closed, plain},
		{"<C-w> で始まらない接頭辞と続くキー", map[string]string{"<C-w>v": "x", "gz": "x"}, nil, []string{"gw"}, closed, plain},
		{"接頭辞でないキー", sub, nil, []string{"j"}, closed, plain},
	} {
		// ホバーと、「ポップアップで見る」の抜粋（State が次のキーを解釈しただけでは閉じない）の両方で確かめる。
		for _, open := range []string{"K", "<Space>ld"} {
			t.Run(tt.name+"/"+open, func(t *testing.T) {
				h, id := startPopupKeymap(t, tt.normal, tt.actions, open)
				h.typeSteps(tt.steps...)
				got := closed
				if fi, ok := h.float(); ok {
					got = waiting
					if fi.focused {
						got = focused
					}
				}
				var now uint64
				var text string
				h.e.do(func() {
					text = h.e.tab().buf.Text()
					if h.floatInLoop() != nil {
						now = h.floatInLoop().id
					}
				})
				if got != tt.want || (now != id && got != closed) {
					t.Errorf("%q の後のポップアップ = %s（番号 %d、開いたとき %d）, want %s。message %q", tt.steps, got, now, id, tt.want, h.message())
				}
				if text != tt.text {
					t.Errorf("%q の後の本文 = %q, want %q", tt.steps, text, tt.text)
				}
			})
		}
	}
}

// <C-w> で始まる列に、コマンドラインを打ちかけて止まる列を割り当てると、ポップアップを閉じて、打ちかけのコマンドラインを出す。
func TestPopupCtrlWKeymapCommandLine(t *testing.T) {
	h, _ := startPopupKeymap(t, map[string]string{"<C-w>m": ":tab.send "}, nil, "K")
	h.typeSteps("<C-w>m")
	if fi, ok := h.float(); ok {
		t.Errorf("<C-w>m の後もポップアップが残る: %+v", fi)
	}
	h.e.do(func() {
		if st := h.cur().state; st.Mode() != command.ModeCommandLine || st.CommandLine() != "tab.send " {
			t.Errorf("<C-w>m の後: mode = %v, コマンドライン %q", st.Mode(), st.CommandLine())
		}
	})
}

// <C-w> が展開の層に溜まっている間の貼り付けは、<C-w> に続くキーではないので、ポップアップを閉じる。
func TestPopupCtrlWKeymapPaste(t *testing.T) {
	h, _ := startPopupKeymap(t, map[string]string{"<C-w>v": "x"}, nil, "K")
	h.typeSteps("<C-w>")
	h.term.in <- TermEvent{Paste: "z"}
	h.sent++
	h.settle()
	if fi, ok := h.float(); ok {
		t.Errorf("貼り付けの後もポップアップが残る: %+v", fi)
	}
}

// <C-w> で始まる列に割り当てた働きが新しいポップアップを開いたら、元のポップアップだけを閉じ、新しい方は残す。
func TestPopupCtrlWKeymapOpensPopup(t *testing.T) {
	for _, tt := range []struct {
		name, rhs string
		focused   bool
		text      string
	}{
		{"ホバー", "K", false, hoverText},
		{"抜粋", "<Space>ld", false, "abc\ndef\nghi"},
		{"ヘルプ", ":help<CR>", true, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h, id := startPopupKeymap(t, map[string]string{"<C-w>n": tt.rhs}, nil, "K")
			h.typeSteps("<C-w>n")
			h.eventually("新しいポップアップ", func() bool { return h.floatInLoop() != nil && h.floatInLoop().id != id })
			if fi, ok := h.float(); !ok || fi.focused != tt.focused || !strings.Contains(fi.text, tt.text) {
				t.Errorf("<C-w>n の後: %+v %v, want フォーカス %v, 本文 %q", fi, ok, tt.focused, tt.text)
			}
		})
	}
}
