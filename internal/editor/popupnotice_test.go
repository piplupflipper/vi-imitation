package editor

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// noticeHarness は、開けない知らせ（showPopupNotice）を届ける時点をテストが決めるエディタである。
type noticeHarness struct {
	*harness
	peer *peer
	// notice は、開けない知らせの全文、release は、それを届けさせる関数である。
	notice  string
	release func()
}

// startNotice は、中央のポップアップ kind（fakePopup）を開き、端末多重化ソフトのポップアップの結果を待たせたエディタを始める。
// silent が false なら、結果は開けない誤りである。true なら、開けたと答えたのに部品の client が繋がない（herdr app）。
func startNotice(t *testing.T, kind string, silent bool) *noticeHarness {
	t.Helper()
	gate := make(chan struct{})
	n := &noticeHarness{
		notice:  "端末多重化ソフトのポップアップを開けないので、この画面の中に出します: no popup",
		release: sync.OnceFunc(func() { close(gate) }),
	}
	result := errors.New("no popup")
	if silent {
		n.notice, result = "端末多重化ソフトのポップアップに部品が出ないので、この画面の中に出します", nil
	}
	n.harness = start(t, Config{
		Extensions: fakeSpecs(t), PopupAwaitRemote: silent, PopupAwaitTimeout: time.Millisecond,
		OpenPopup: func(string, uint64, string, PopupOptions) error {
			<-gate
			return result
		},
	})
	t.Cleanup(n.release)
	n.peer = n.attach(ClientInfo{ID: 2, Pane: "%9"})
	n.peer.keys(":fake.popup " + kind + "<CR>")
	var view uint64
	n.eventually("ポップアップ", func() bool {
		f := n.view().float
		if f != nil {
			view = f.id
		}
		return f != nil
	})
	n.waitPopupOpened(view)
	return n
}

// view は、ポップアップを開いた client の状態を返す。イベントループの goroutine で呼ぶ。
func (n *noticeHarness) view() *viewFields { return n.e.viewOf(n.clientOf(n.peer.term)) }

// step は、出来事 s を 1 つ起こす。
//
//   - 選ぶ、開閉、キー: 利用者の操作（項目を選ぶ、木を開閉する、popupKeys のキーを打つ）
//   - 開けない: 開けない知らせが届く
//   - 本体の誤り: 本体の誤りが出る
//   - 移動: 拡張機能へ知らせないキーを打つ
//   - ほか: ほかの拡張機能の message/show が届く
//   - そのほか: ポップアップを開いた拡張機能の、文が s の message/show が届く
func (n *noticeHarness) step(s string) {
	n.t.Helper()
	show := func(id, text string) {
		n.e.do(func() {
			n.e.handleEvent(&exthost.MessageShow{Extension: id, Params: ext.MessageShowParams{Level: ext.MessageWarning, Text: text}})
		})
	}
	switch s {
	case "選ぶ":
		n.peer.keys("G<CR>")
		n.settle()
	case "開閉":
		n.peer.keys("gg<CR>")
		n.settle()
	case "キー":
		n.peer.keys("Gzy")
		n.settle()
	case "移動":
		n.peer.keys("gg")
		n.settle()
	case "開けない":
		n.release()
		n.waitShown(n.notice)
	case "本体の誤り":
		n.e.do(func() { n.e.withView(n.clientOf(n.peer.term), func(e session) { e.showError(errors.New(s)) }) })
	case "ほか":
		show("other", s)
	default:
		show("fake", s)
	}
}

// 端末多重化ソフトのポップアップを開けない知らせは、利用者の操作への答えを、どの順に届いても隠さない（#1133）。
// 操作の前に届いた知らせは、ほかの本体の誤りと同じく、拡張機能の知らせに上書きさせない。どの知らせも履歴に残る。
//
// req: FR-67
func TestPopupNoticeOrder(t *testing.T) {
	for _, tt := range []struct{ steps, want string }{
		{"選ぶ 開けない 答え", "答え"},
		{"選ぶ 答え 開けない", "答え"},
		{"選ぶ 開けない 答え 答え2", "答え2"},
		{"選ぶ 答え 答え2 開けない", "答え2"},
		{"選ぶ 答え 開けない 答え2", "答え2"},
		{"開閉 開けない 答え", "答え"},
		{"開閉 答え 開けない", "答え"},
		{"キー 開けない 答え", "答え"},
		{"キー 答え 開けない", "答え"},
		// 操作の後に別のキーを打ってから届いた答えも、隠さない。
		{"選ぶ 移動 答え 開けない", "答え"},
		{"選ぶ 答え 選ぶ 答え 開けない", "答え"},
		// 行に何も無ければ、開けない知らせを出す。
		{"選ぶ 開けない", "開けない"},
		{"選ぶ 答え 移動 開けない", "開けない"},
		{"選ぶ 開けない 移動 答え", "答え"},
		// ほかの拡張機能の知らせは、行の開けない知らせを上書きしない。先に出ていれば、答えかを見分けられないので残す。
		{"選ぶ 開けない ほか", "開けない"},
		{"選ぶ ほか 開けない", "ほか"},
		{"選ぶ ほか 開けない 答え", "答え"},
		// 本体の誤りは、どちらの知らせでも消えない。
		{"選ぶ 本体の誤り 開けない", "本体の誤り"},
		{"選ぶ 本体の誤り 開けない 答え", "本体の誤り"},
		{"選ぶ 開けない 本体の誤り 答え", "本体の誤り"},
		// 操作の前。
		{"開けない 答え", "開けない"},
		{"答え 開けない", "開けない"},
		{"移動 開けない 答え", "開けない"},
		{"開けない 選ぶ 答え", "答え"},
	} {
		for _, silent := range []bool{false, true} {
			name := tt.steps
			if silent {
				name += "（部品の client が繋がない）"
			}
			t.Run(name, func(t *testing.T) {
				n := startNotice(t, "quiet", silent)
				steps := strings.Fields(tt.steps)
				for _, s := range steps {
					n.step(s)
				}
				want := tt.want
				if want == "開けない" {
					want = n.notice
				}
				n.e.do(func() {
					if got := n.view().message.Text; got != want {
						t.Errorf("メッセージの行 = %q, want %q", got, want)
					}
					for _, s := range steps {
						switch s {
						case "選ぶ", "開閉", "キー", "移動":
							continue
						case "開けない":
							s = n.notice
						}
						if !n.shownPrefix(s) {
							t.Errorf("%q が履歴に無い: %v", s, n.e.msgHistory)
						}
					}
				})
			})
		}
	}
}

// 一覧が届くのを待っている <CR> の後の順である。<CR> の後、一覧が届いて選ぶ前に出たほかの拡張機能の知らせは、操作の前からの知らせ
// なので、開けない知らせを行に出す。一覧を待っている間に開けない知らせが届いても、後から届く答えに譲る。
//
// req: FR-67, FR-106
func TestPopupNoticePendingSelect(t *testing.T) {
	list := func(n *noticeHarness) {
		n.e.do(func() {
			f := n.view().float
			n.e.handleEvent(&exthost.ViewUpdate{Extension: "fake", Params: ext.ViewUpdateParams{
				View: ext.ViewID(f.id), Seq: f.inputSeq,
				Component: ext.ViewComponent{Kind: ext.ViewFinder, Items: []ext.ViewItem{{ID: "quiet-leaf", Label: "leaf"}}},
			}})
			if !f.acted {
				n.t.Error("届いた一覧で選んでいない")
			}
		})
	}
	for _, tt := range []struct{ steps, want string }{
		{"ほか 一覧 開けない 答え", "答え"},
		{"ほか 一覧 開けない", "開けない"},
		{"ほか 一覧 ほか2 開けない", "ほか2"},
		{"ほか 一覧 ほか 答え 開けない", "答え"},
		{"開けない 一覧 答え", "答え"},
		{"一覧 答え 開けない", "答え"},
	} {
		t.Run(tt.steps, func(t *testing.T) {
			n := startNotice(t, "finder", false)
			// fake は、入力 f:hold に一覧を返さないので、<CR> は一覧を待つ。f:hold には何も知らせないので、その前の入力 f:hol を受けた
			// 知らせが届けば、fake が後から出すものは無い。
			n.peer.keys("hold")
			n.eventually("fake の最後の知らせ", func() bool {
				return slices.ContainsFunc(n.e.msgHistory, func(m ui.Message) bool { return strings.Contains(m.Text, "item=f:hol ") })
			})
			n.peer.keys("<CR>")
			n.eventually("一覧の待ち", func() bool { return n.view().float.pendingSelect })
			for s := range strings.FieldsSeq(tt.steps) {
				if s == "一覧" {
					list(n)
					continue
				}
				n.step(s)
			}
			want := tt.want
			if want == "開けない" {
				want = n.notice
			}
			n.e.do(func() {
				if got := n.view().message.Text; got != want {
					t.Errorf("メッセージの行 = %q, want %q", got, want)
				}
			})
		})
	}
}

// 標準のファイラで、読めないディレクトリを開いた答えを、後から届いた開けない知らせが隠さない（PR #1138 のレビューの必須 1）。
//
// req: FR-67, FR-105
func TestPopupNoticeKeepsFilerAnswer(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root は、権限の無いディレクトリも読める")
	}
	dir := writeFiles(t, map[string]string{"a.txt": "a\n", "secret/x.txt": "x\n"})
	secret := filepath.Join(dir, "secret")
	if err := os.Chmod(secret, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(secret, 0o700) }) //nolint:gosec // 一時ディレクトリを消せるように戻す
	gate := make(chan struct{})
	release := sync.OnceFunc(func() { close(gate) })
	h := start(t, Config{
		WorkDir: dir, Extensions: []exthost.Spec{buildStdExt(t, "vi-imitation-ext-filer")}, Options: noIcons,
		OpenPopup: func(string, uint64, string, PopupOptions) error {
			<-gate
			return errors.New("no popup")
		},
	})
	t.Cleanup(release)
	peer := h.attach(ClientInfo{ID: 2, Pane: "%9", Files: []string{filepath.Join(dir, "a.txt")}})
	view := func() *viewFields { return h.e.viewOf(h.clientOf(peer.term)) }
	peer.keys(" e")
	h.eventually("ファイラ", func() bool { text, _ := filerTree(view().float); return strings.Contains(text, "secret") })
	peer.keys("/secret<CR><CR>")
	answered := func() bool { return strings.Contains(view().message.Text, "を読めません") }
	h.eventually("読めない知らせ", answered)
	release()
	h.waitShown("端末多重化ソフトのポップアップを開けないので、この画面の中に出します: no popup")
	h.e.do(func() {
		if !answered() {
			t.Errorf("メッセージの行 = %q", view().message.Text)
		}
	})
}

// 操作の前から出ていた知らせと同じ文の答えが届いても、操作の前からの知らせとみなさない。
//
// req: FR-67
func TestPopupNoticeSameTextAnswer(t *testing.T) {
	n := startNotice(t, "quiet", false)
	n.e.do(func() {
		n.e.withView(n.clientOf(n.peer.term), func(e session) {
			// 再生中の操作は、キーを打ったときと違って、前の知らせを消さない。その形を直に作る。
			e.message, e.extMessage = ui.Message{Text: "答え", Level: ui.MessageWarning}, ui.Message{Text: "答え", Level: ui.MessageWarning}
			e.noteActed(e.float)
		})
	})
	n.step("答え")
	n.step("開けない")
	n.e.do(func() {
		if got := n.view().message.Text; got != "答え" {
			t.Errorf("メッセージの行 = %q", got)
		}
	})
}
