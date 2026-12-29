package editor

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
)

// 宣言ファイルの opens に window を書いたコマンドのテストである（windowwait.go の windowAction。FR-518、FR-519）。
// 偽の拡張機能は、helpwait_test.go と windowwait_test.go の finder.help を、opens を書いた宣言で、:finder.help から呼ぶ
// （:help の待ちは通らない）。

const opensText = "one\ntwo\nthree"

// opensSpecs は、偽のファインダー（helpFinderSpecs）の宣言に、opens を書いたものを返す。
func opensSpecs(t *testing.T, how string) []exthost.Spec {
	t.Helper()
	specs := helpFinderSpecs(t, how)
	specs[0].Manifest.Contributes.Commands[0].Opens = ext.OpensWindow
	return specs
}

// startOpens は、opensSpecs の拡張機能を持つエディタを、a.txt を開いて起動する。
func startOpens(t *testing.T, how string, cfg Config) *harness {
	t.Helper()
	cfg.WorkDir = writeFiles(t, map[string]string{"a.txt": opensText + "\n"})
	cfg.Extensions = append(cfg.Extensions, opensSpecs(t, how)...)
	return start(t, cfg, "a.txt")
}

// waitInput は、読み込んでいる client のファインダーの入力が want になり、残したキーが無くなるまで待つ。
func (h *harness) waitFinderInput(want string) {
	h.t.Helper()
	h.eventually(fmt.Sprintf("窓の入力 %q", want), func() bool {
		s, ok := h.finderInput(h.e.view)
		return ok && s == want && h.e.keys.empty() && h.e.view.windowWait == nil
	})
}

// checkText は、a.txt の中身が変わっていないことを確かめる。
func (h *harness) checkText() {
	h.t.Helper()
	if got := h.bufferText("a.txt"); got != opensText {
		h.t.Errorf("元のバッファ = %q（message %q）", got, h.message())
	}
}

// 窓を開くと宣言したコマンドの直後に打ったキーは、窓が出たら窓に入り、元のバッファを変えない。起動と応答が遅くても同じである。
//
// req: FR-518
func TestOpensHoldsKeys(t *testing.T) {
	for _, how := range []string{helpFinderFast, helpFinderSlow, helpFinderSlowStart} {
		for _, typed := range []string{"dd", "abc"} {
			t.Run(how+"、"+typed, func(t *testing.T) {
				t.Parallel()
				h := startOpens(t, how, Config{StartSyncTimeout: time.Minute})
				h.keys(":finder.help<CR>" + typed)
				h.waitFinderInput(typed)
				h.checkText()
			})
		}
	}
}

// 窓が出ないと決まったら（応答の前か後の異常終了、断られた、編集を応答した、起動に失敗した後）、残したキーと、続けて打つキーを捨てて
// 知らせ、元のバッファを変えない。<Esc> の後のキーは働く。
//
// req: FR-519
func TestOpensFailedDropsKeys(t *testing.T) {
	for how, want := range map[string]string{
		helpFinderCrash: "", helpFinderAnswerCrash: "", helpFinderRefuse: "窓が出ませんでした", helpFinderEdit: "transaction",
	} {
		t.Run(how, func(t *testing.T) {
			t.Parallel()
			h := startOpens(t, how, Config{StartSyncTimeout: time.Minute})
			h.e.do(func() { h.e.withdrawWindow = time.Minute })
			h.keys(":finder.help<CR>dd")
			h.eventually("待ちの終わり", func() bool { return h.e.view.windowWait == nil && h.e.view.withdrawn != nil })
			h.keys("dd")
			h.settle()
			h.checkText()
			if msg := h.message(); !strings.Contains(msg, "捨てます") || !strings.Contains(msg, want) {
				t.Errorf("message = %q", msg)
			}
			h.keys("<Esc>dd")
			h.settle()
			if got := h.bufferText("a.txt"); got != "two\nthree" {
				t.Errorf("<Esc> の後の dd = %q", got)
			}
		})
	}
}

// 拡張機能が動いていないときに呼んでも、続けて打ったキーを捨てて知らせ、元のバッファを変えない。
//
// req: FR-519
func TestOpensUnavailable(t *testing.T) {
	h := startOpens(t, helpFinderAnswerCrash, Config{})
	h.e.do(func() { h.e.withdrawWindow = time.Minute })
	h.keys(":finder.help<CR>")
	h.eventually("異常終了", func() bool { st, _ := h.e.host.State("finder"); return st == exthost.StateRestartWait })
	h.keys("<Esc>")
	h.settle()
	h.keys(":finder.help<CR>dd")
	h.settle()
	h.checkText()
	if msg := h.message(); !strings.Contains(msg, "動いていません") || !strings.Contains(msg, "捨てます") {
		t.Errorf("message = %q", msg)
	}
}

// 窓を開かず応答もしない拡張機能を待つ上限は 2 秒である。上限を過ぎたら、残したキーを捨てて知らせ、その後のキーは元のバッファで働く。
//
// req: FR-519
func TestOpensLimit(t *testing.T) {
	h := startOpens(t, helpFinderHang, Config{})
	ft := &fakeTimers{}
	h.e.do(func() { h.e.afterFunc = ft.after })
	h.keys(":finder.help<CR>dd")
	h.eventually("待ち", func() bool { return h.e.view.windowWait != nil })
	h.arrived()
	limit := ft.limit(t)
	ft.fire(limit)
	h.settle()
	h.checkText()
	if msg := h.message(); !strings.Contains(msg, "2s 待っても出ませんでした") || !strings.Contains(msg, "捨てました") {
		t.Errorf("message = %q", msg)
	}
	h.keys("dd")
	h.settle()
	if got := h.bufferText("a.txt"); got != "two\nthree" {
		t.Errorf("上限の後の dd = %q", got)
	}
}

// limit は、最後に掛けた、窓を待つ上限（windowWaitTimeout）のタイマーの番号を返す。
func (ft *fakeTimers) limit(t *testing.T) int {
	t.Helper()
	ft.mu.Lock()
	defer ft.mu.Unlock()
	for i := len(ft.ds) - 1; i >= 0; i-- {
		if ft.ds[i] == windowWaitTimeout {
			return i
		}
	}
	t.Fatalf("上限のタイマーを掛けていない: %v", ft.ds)
	return 0
}

// startOpensGate は、門が開いてから窓を開く、opens を書いた finder.help と、opens を書いていない gate.open を持つエディタを起動し、
// タイマーを偽物に差し替える。
func startOpensGate(t *testing.T) (*harness, gates, *fakeTimers) {
	t.Helper()
	return startOpensGateWith(t, nil)
}

// startOpensGateWith は、startOpensGate と同じエディタを、利用者のキーマップ keymap を付けて起動する。
func startOpensGateWith(t *testing.T, keymap map[string]map[string]string) (*harness, gates, *fakeTimers) {
	t.Helper()
	g := gates{t: t, dir: t.TempDir()}
	specs := opensSpecs(t, helpFinderGate+g.path("list"))
	specs[0].Manifest.Contributes.Commands = append(specs[0].Manifest.Contributes.Commands, ext.Contribution{ID: gateOpenCommand})
	dir := writeFiles(t, map[string]string{"a.txt": opensText + "\n"})
	h := start(t, Config{WorkDir: dir, Extensions: specs, Keymap: keymap}, "a.txt")
	ft := &fakeTimers{}
	h.e.do(func() { h.e.afterFunc = ft.after })
	return h, g, ft
}

// 上限を過ぎた後に届いた窓は出す。残したキーは渡さず、出た後のキーは窓が受ける。
//
// req: FR-519
func TestOpensLateWindow(t *testing.T) {
	h, g, ft := startOpensGate(t)
	h.keys(":finder.help<CR>dd")
	h.eventually("待ち", func() bool { return h.e.view.windowWait != nil })
	h.arrived()
	ft.fire(ft.limit(t))
	h.settle()
	g.open("list")
	h.waitFinderInput("")
	h.keys("x")
	h.waitFinderInput("x")
	h.checkText()
}

// 応答しないまま上限を過ぎたコマンドの後に、別のコマンドを頼み直すと、頼み直した窓が先に届いても、残したキーはその窓に入る。
// 届いた時点では前のコマンドの窓とみなすが、応答が届いたときに、頼み直したものの窓だと分かる。
//
// req: FR-519
func TestOpensAfterLimit(t *testing.T) {
	h, g, ft := startOpensGate(t)
	h.keys(":finder.help a<CR>")
	h.eventually("待ち", func() bool { return h.e.view.windowWait != nil })
	ft.fire(ft.limit(t))
	h.eventually("上限", func() bool { return h.e.view.windowWait == nil })
	h.keys(":finder.help b<CR>dd")
	h.eventually("頼み直した待ち", func() bool { return h.e.view.windowWait != nil })
	h.arrived()
	g.open("list.b")
	h.waitFinderInput("bdd")
	h.checkText()
}

// 上限を過ぎた前のコマンドの窓が、頼み直したコマンドを待つ間に届き、応答も届いたら、その窓は前のコマンドのものと分かる。
// 頼み直したコマンドの窓とはみなさず、残したキーは、後から出た窓に渡す。
//
// req: FR-519
func TestOpensAfterLimitBoth(t *testing.T) {
	h, g, ft := startOpensGate(t)
	h.keys(":finder.help a<CR>")
	h.eventually("待ち", func() bool { return h.e.view.windowWait != nil })
	ft.fire(ft.limit(t))
	h.eventually("上限", func() bool { return h.e.view.windowWait == nil })
	h.keys(":finder.help b<CR>dd")
	h.eventually("頼み直した待ち", func() bool { return h.e.view.windowWait != nil })
	h.arrived()
	g.open("list.a")
	h.eventually("前のコマンドの窓と応答", func() bool {
		s, ok := h.finderInput(h.e.view)
		return ok && s == "a" && len(h.e.windowWaits) == 1
	})
	h.e.do(func() {
		if w := h.e.view.windowWait; w == nil || w.float != nil {
			t.Errorf("前のコマンドの窓を、頼み直したコマンドの窓とみなした: %+v", w)
		}
	})
	g.open("list.b")
	h.waitFinderInput("bdd")
	h.checkText()
}

// 待つ間の <Esc> と <C-c> は、それまでのキーを捨てて待ちをやめる。後のキーは元のバッファで働き、遅れて届いた窓は出ない。
// すぐに同じコマンドを頼み直すと、頼み直した窓が出て、続けて打ったキーを受ける。
//
// req: FR-519
func TestOpensCancel(t *testing.T) {
	for _, key := range []string{"<Esc>", "<C-c>"} {
		t.Run(key, func(t *testing.T) {
			h, g, _ := startOpensGate(t)
			h.keys(":finder.help<CR>")
			h.eventually("待ち", func() bool { return h.e.view.windowWait != nil })
			h.keys("dd" + key + "j")
			h.eventually("やめた後", func() bool { return h.e.view.windowWait == nil && h.e.keys.empty() })
			h.settle()
			h.checkText()
			if got := h.cursor().Line; got != 1 {
				t.Errorf("やめた後の j: %d 行目", got)
			}
			g.open("list")
			h.eventually("遅れて届いた窓", func() bool { return len(h.e.windowWaits) == 0 })
			if fi, ok := h.float(); ok {
				t.Errorf("やめた窓が出た: %+v", fi)
			}

			h, g, _ = startOpensGate(t)
			h.keys(":finder.help<CR>")
			h.eventually("待ち", func() bool { return h.e.view.windowWait != nil })
			h.keys(key + ":finder.help<CR>xy")
			h.eventually("頼み直した待ち", func() bool { return h.e.view.windowWait != nil && len(h.e.windowWaits) == 2 })
			h.arrived()
			g.open("list")
			h.waitFinderInput("xy")
			h.eventually("両方の応答", func() bool { return len(h.e.windowWaits) == 0 })
			h.checkText()
		})
	}
}

// clientPair は、初めの client と、Attach で足した peer の client を返す。
func (h *harness) clientPair(p *peer) (first, second *clientView) {
	h.t.Helper()
	h.e.do(func() { first, second = h.clients()[0], h.clientOf(p.term) })
	return first, second
}

// checkFinder は、client c がファインダーを出していて、見出しが title で始まり、入力が text であることを確かめる。title が空なら、
// ファインダーを出していないことを確かめる。c が nil なら、初めの client を見る。
func (h *harness) checkFinder(what string, c *clientView, title, text string) {
	h.t.Helper()
	h.e.do(func() {
		if c == nil {
			c = h.clients()[0]
		}
		s, ok := h.finderInput(c)
		if title == "" {
			if ok {
				h.t.Errorf("%s: 窓 %q が出た", what, h.e.viewOf(c).float.title)
			}
			return
		}
		if !ok || s != text || !strings.HasPrefix(h.e.viewOf(c).float.title, title) {
			h.t.Errorf("%s: 窓の入力 = %q（%v）, want %q の %q（message %q）", what, s, ok, title, text, h.e.viewOf(c).message.Text)
		}
	})
}

// opensUnsure は、どの窓に向けたキーか決められずに捨てたことの知らせの一部である。
const opensUnsure = "どちらに向けたキーか決められない"

// 2 つの client が待っている間に届いた窓は、先に頼んだ client に出し、残したキーは、成功の応答でその client の窓だと決まってから渡す。
// 後から頼んだほうの窓が先に開いたら、窓は入れ替わって出る。client が違えば、同じコマンドでも中身が違いうる（作業ディレクトリなど）ので、
// 残したキーは渡さずに捨てて知らせる。後から頼んだ client は、残りの窓が届くまで待ち続ける。
//
// req: FR-518, FR-519
func TestOpensTwoClients(t *testing.T) {
	for _, tt := range []struct {
		name    string
		args    [2]string // 2 つの client が付ける引数
		gates   [2]string // 2 つの client のコマンドが止まる門
		swapped bool      // 2 つ目の client の窓を先に開くか
		want    [2]string // 2 つの client の窓の入力
	}{
		{"同じコマンドを頼んだ順", [2]string{"", ""}, [2]string{"list#1", "list#2"}, false, [2]string{"dd", "xx"}},
		{"同じコマンドを逆の順", [2]string{"", ""}, [2]string{"list#1", "list#2"}, true, [2]string{"", ""}},
		{"違うコマンドを頼んだ順", [2]string{" a", " b"}, [2]string{"list.a#1", "list.b#1"}, false, [2]string{"add", "bxx"}},
		{"違うコマンドを逆の順", [2]string{" a", " b"}, [2]string{"list.a#1", "list.b#1"}, true, [2]string{"b", "a"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h, g, _ := startOpensGate(t)
			peer := h.attach(ClientInfo{ID: 2, Pane: "%9"})
			a, b := h.clientPair(peer)
			h.keys(":finder.help" + tt.args[0] + "<CR>dd")
			h.eventually("1 つ目の待ち", func() bool { return a.windowWait != nil })
			g.asked(tt.gates[0])
			peer.keys(":finder.help" + tt.args[1] + "<CR>xx")
			h.eventually("2 つ目の待ち", func() bool { return b.windowWait != nil })
			g.asked(tt.gates[1])
			h.arrived()
			order := tt.gates
			if tt.swapped {
				order[0], order[1] = order[1], order[0]
			}
			g.open(order[0])
			h.eventually("先の窓とその応答", func() bool {
				_, ok := h.finderInput(a)
				return ok && len(h.e.windowWaits) == 1
			})
			h.e.do(func() {
				if a.windowWait != nil || b.windowWait == nil {
					t.Error("先の窓の後に、1 つ目の client が待ち続けているか、2 つ目の client が待っていない")
				}
				if msg := h.e.viewOf(a).message.Text; strings.Contains(msg, opensUnsure) != tt.swapped {
					t.Errorf("1 つ目の client の message = %q", msg)
				}
			})
			g.open(order[1])
			h.eventually("後の窓とその応答", func() bool {
				_, ok := h.finderInput(b)
				return ok && len(h.e.windowWaits) == 0
			})
			h.settle()
			h.checkText()
			h.checkFinder("1 つ目の client", a, helpListTitle, tt.want[0])
			h.checkFinder("2 つ目の client", b, helpListTitle, tt.want[1])
			h.e.do(func() {
				if msg := h.e.viewOf(b).message.Text; strings.Contains(msg, opensUnsure) != tt.swapped {
					t.Errorf("2 つ目の client の message = %q", msg)
				}
			})
		})
	}
}

// 応答しないコマンドをやめたか、上限を過ぎた後に、同じ拡張機能の別のコマンドを実行すると、その窓は、実行した client に出る。
// やめたか上限を過ぎたコマンドの窓とはみなさない。opens を書いていないコマンドでも、別の client が実行しても同じである。
// opens を書いたコマンドでは、残したキーも窓に入る。
//
// req: FR-518, FR-519
func TestOpensStaleThenOther(t *testing.T) {
	for _, end := range []string{"<Esc>", "上限"} {
		for _, other := range []bool{false, true} {
			for _, opens := range []bool{true, false} {
				t.Run(fmt.Sprintf("%s、別の client=%v、opens=%v", end, other, opens), func(t *testing.T) {
					h, g, ft := startOpensGate(t)
					peer := h.attach(ClientInfo{ID: 2, Pane: "%9"})
					a, b := h.clientPair(peer)
					h.keys(":finder.help slow<CR>")
					h.eventually("待ち", func() bool { return a.windowWait != nil })
					if end == "上限" {
						ft.fire(ft.limit(t))
					} else {
						h.keys(end)
					}
					h.eventually("待ちの終わり", func() bool { return a.windowWait == nil })
					send, asker, idle := h.keys, a, b
					if other {
						send, asker, idle = peer.keys, b, a
					}
					title, text := "pick", ""
					if opens {
						send(":finder.help pick<CR>dd")
						h.eventually("頼み直した待ち", func() bool { return asker.windowWait != nil })
						title, text = helpListTitle, "pickdd"
					} else {
						send(":" + gateOpenCommand + " pick<CR>")
						h.settle()
					}
					h.arrived()
					g.open("list.pick")
					h.eventually("頼んだ窓", func() bool {
						s, ok := h.finderInput(asker)
						return ok && s == text && asker.windowWait == nil
					})
					h.checkFinder("頼んだ client", asker, title, text)
					h.checkFinder("頼んでいない client", idle, "", "")
					h.checkText()

					// 応答しなかったコマンドの遅れた窓は、opens を書いたコマンドの窓が出た後なら、どの頼みのものかが決まる。
					// 上限を過ぎたものは頼んだ client に出し、やめたものは出さない。
					g.open("list.slow")
					h.eventually("遅れた窓と応答", func() bool { return len(h.e.windowWaits) == 0 })
					switch {
					case !opens:
						// 決まらないので、最後に頼んだ client に出す。
						h.checkFinder("最後に頼んだ client", asker, helpListTitle, "slow")
						h.checkFinder("頼んでいない client", idle, "", "")
					case end == "<Esc>":
						h.checkFinder("頼んだ client", asker, title, text)
						h.checkFinder("頼んでいない client", idle, "", "")
					default:
						h.checkFinder("上限を過ぎた client", a, helpListTitle, "slow")
					}
					h.checkText()
				})
			}
		}
	}
}

// 応答しないコマンドが残っている間に、別の client が opens の無いコマンドを実行した後、元の client が自分の窓に文字を打っても、
// 窓は最後にコマンドを実行した client に出る。
//
// req: FR-519
func TestOpensStaleAskerNotTyper(t *testing.T) {
	h, g, _ := startOpensGate(t)
	peer := h.attach(ClientInfo{ID: 2, Pane: "%9"})
	a, b := h.clientPair(peer)
	peer.keys(":finder.help slow<CR>")
	h.eventually("B の待ち", func() bool { return b.windowWait != nil })
	peer.keys("<Esc>")
	h.eventually("B がやめた後", func() bool { return b.windowWait == nil })
	h.keys(":finder.help a<CR>")
	h.eventually("A の待ち", func() bool { return a.windowWait != nil })
	g.open("list.a")
	h.eventually("A の窓", func() bool { s, ok := h.finderInput(a); return ok && s == "a" && a.windowWait == nil })
	peer.keys(":" + gateOpenCommand + " x<CR>")
	h.settle()
	h.keys("y")
	h.eventually("届け先が A に戻ること", func() bool { return h.e.extClient["finder"] == a })
	g.open("list.x")
	h.eventually("B の窓", func() bool { _, ok := h.finderInput(b); return ok })
	h.checkFinder("A", a, helpListTitle, "ay")
	h.checkFinder("B", b, "x", "")
}

// 2 つのコマンドの窓がまだ届いていない間に 1 つが届いたら、後から頼んだ client に出す。後から頼んだほうも上限を過ぎていて、
// 先に届いたのがやめたコマンドの窓でも、頼んだ窓は後から出る。
//
// req: FR-519
func TestOpensStaleTwice(t *testing.T) {
	h, g, ft := startOpensGate(t)
	peer := h.attach(ClientInfo{ID: 2, Pane: "%9"})
	a, b := h.clientPair(peer)
	h.keys(":finder.help slow<CR>")
	h.eventually("A の待ち", func() bool { return a.windowWait != nil })
	h.keys("<Esc>")
	h.eventually("A がやめた後", func() bool { return a.windowWait == nil })
	peer.keys(":finder.help pick<CR>")
	h.eventually("B の待ち", func() bool { return b.windowWait != nil })
	ft.fire(ft.limit(t))
	h.eventually("B の上限", func() bool { return b.windowWait == nil })
	g.open("list.slow")
	h.eventually("やめたコマンドの窓", func() bool { _, ok := h.finderInput(b); return ok && len(h.e.windowWaits) == 1 })
	g.open("list.pick")
	h.eventually("頼んだ窓", func() bool { s, ok := h.finderInput(b); return ok && s == "pick" })
	h.checkFinder("A", a, "", "")
	h.checkText()
}

// 窓を開く前に応答する（取り決めを守らない）コマンドの窓も、その前にやめたコマンドのものとはみなさずに出す。
//
// req: FR-519
func TestOpensStaleThenAnswerFirst(t *testing.T) {
	h, g, _ := startOpensGate(t)
	h.keys(":finder.help slow<CR>")
	h.eventually("待ち", func() bool { return h.e.view.windowWait != nil })
	h.keys("<Esc>")
	h.eventually("やめた後", func() bool { return h.e.view.windowWait == nil })
	h.keys(":finder.help pick<CR>dd")
	h.eventually("頼み直した待ち", func() bool { return h.e.view.windowWait != nil })
	h.arrived()
	g.skip("list.pick")
	h.eventually("待ちの終わり", func() bool { return h.e.view.windowWait == nil && len(h.e.windowWaits) == 1 })
	g.open("list.slow") // 応答した後に届く窓の代わりである。本体からは見分けられない
	h.eventually("後から届いた窓", func() bool { _, ok := h.finderInput(h.e.view); return ok })
	h.checkText()
}

// 拡張機能の窓で項目を選ぶことも、窓を開きうる頼みに数える。選んだ後に届いた窓を、前にやめたコマンドのものとはみなさずに出す。
//
// req: FR-519
func TestOpensStaleThenSelect(t *testing.T) {
	h, g, _ := startOpensGate(t)
	peer := h.attach(ClientInfo{ID: 2, Pane: "%9"})
	a, b := h.clientPair(peer)
	h.keys(":finder.help a<CR>")
	h.eventually("A の待ち", func() bool { return a.windowWait != nil })
	g.open("list.a")
	h.eventually("A の窓", func() bool { _, ok := h.finderInput(a); return ok && a.windowWait == nil })
	peer.keys(":finder.help slow<CR>")
	h.eventually("B の待ち", func() bool { return b.windowWait != nil })
	peer.keys("<Esc>")
	h.eventually("B がやめた後", func() bool { return b.windowWait == nil })
	h.e.do(func() { h.e.withView(a, func() { h.e.noteViewClient(h.e.float, viewActSelect) }) })
	g.open("list.slow") // 選んだ結果の窓の代わりである。本体からは見分けられない
	h.eventually("選んだ client の窓", func() bool { s, ok := h.finderInput(a); return ok && s == "slow" })
	h.checkFinder("B", b, "", "")
}

// やめたコマンドの窓とみなすのは、その後に頼んだものの窓が、どれも届いたと決まっているときだけである。頼み直した待ちの窓として 1 つ出していても、
// 応答が届くまでは、次に届いた窓を、やめたコマンドのものとはみなさない。
//
// req: FR-519
func TestWindowForStale(t *testing.T) {
	h, _, _ := startOpensGate(t)
	h.keys(":finder.help slow<CR>")
	h.eventually("待ち", func() bool { return h.e.view.windowWait != nil })
	h.keys("<Esc>:finder.help pick<CR>")
	h.eventually("頼み直した待ち", func() bool { return h.e.view.windowWait != nil && len(h.e.windowWaits) == 2 })
	h.e.do(func() {
		c := &ext.ViewComponent{Kind: ext.ViewFinder, Title: "x"}
		stale, w := h.e.windowWaits[0], h.e.windowWaits[1]
		if got := h.e.windowFor("finder", c); got != w {
			t.Errorf("1 つ目の窓 = %+v, want 頼み直した待ち", got)
		}
		w.float = &floatState{}
		if got := h.e.windowFor("finder", c); got != nil {
			t.Errorf("応答が届く前の 2 つ目の窓 = %+v, want nil", got)
		}
		w.claimed = true
		if got := h.e.windowFor("finder", c); got != stale {
			t.Errorf("頼み直した窓が決まった後の窓 = %+v, want やめた待ち", got)
		}
	})
}

// 分割したペインに開く部品は、待っている窓とはみなさず、頼んだ client に出す。
//
// req: FR-518, FR-115
func TestOpensIgnoresSplitPane(t *testing.T) {
	var calls muxCalls
	cfg := Config{Extensions: fakeSpecs(t)}
	calls.config(&cfg)
	h := start(t, cfg)
	peer := h.attach(ClientInfo{ID: 2, Pane: "%9"})
	a, b := h.clientPair(peer)
	h.e.do(func() {
		// 応答しないまま待っている、同じ拡張機能の窓である。
		w := &windowWait{c: a, ext: "fake", command: "fake.window", seq: h.e.noteAsk("fake", false), stop: func() {}}
		a.windowWait, h.e.windowWaits = w, append(h.e.windowWaits, w)
	})
	peer.keys(":fake.pane list<CR>")
	h.eventually("OpenPane", func() bool { _, ok := calls.last(true); return ok })
	h.e.do(func() {
		if n, m := len(h.e.viewOf(a).panes), len(h.e.viewOf(b).panes); n != 0 || m != 1 {
			t.Errorf("ペインの数 = %d、%d", n, m)
		}
		if a.windowWait == nil || a.windowWait.float != nil {
			t.Errorf("分割したペインを、待っている窓とみなした: %+v", a.windowWait)
		}
	})
}

// 上限を過ぎた後に client が終わったら、その遅れた窓は、残った client に出さない。残った client が、その後に同じ拡張機能の別のコマンドを
// 実行していれば、その窓は出る。
//
// req: FR-519
func TestOpensLateAfterClientGone(t *testing.T) {
	for _, asked := range []bool{false, true} {
		t.Run(fmt.Sprintf("残った client が実行した=%v", asked), func(t *testing.T) {
			h, g, ft := startOpensGate(t)
			peer := h.attach(ClientInfo{ID: 2, Pane: "%9"})
			a, b := h.clientPair(peer)
			peer.keys(":finder.help slow<CR>")
			h.eventually("待ち", func() bool { return b.windowWait != nil })
			ft.fire(ft.limit(t))
			h.eventually("上限", func() bool { return b.windowWait == nil })
			peer.term.closeInput()
			h.eventually("client の終わり", func() bool { return len(h.clients()) == 1 })
			if asked {
				h.keys(":" + gateOpenCommand + " x<CR>")
				h.settle()
				g.open("list.x")
				h.eventually("残った client の窓", func() bool { _, ok := h.finderInput(a); return ok })
				h.checkFinder("残った client", a, "x", "")
				return
			}
			g.open("list.slow")
			h.eventually("遅れた窓と応答", func() bool { return len(h.e.windowWaits) == 0 })
			h.checkFinder("残った client", a, "", "")
			h.checkText()
		})
	}
}

// opens を書いていないコマンドの窓は、応答の後のいつでも届く。その後に opens を書いたコマンドを待つ間に窓が届いたら、出すだけにして、
// 残したキーは、成功の応答で頼んだ窓だと決まってから渡す。応答までに 2 つの窓が届くか、窓が出たまま上限を過ぎたら、捨てて知らせる。
// 出ている窓は、待つ間の <Esc> で閉じる。
//
// req: FR-519
func TestOpensAfterUndeclared(t *testing.T) {
	begin := func(t *testing.T) (*harness, gates, *fakeTimers) {
		h, g, ft := startOpensGate(t)
		h.keys(":" + gateOpenCommand + " x<CR>")
		h.settle()
		h.keys(":finder.help b<CR>dd")
		h.eventually("待ち", func() bool { return h.e.view.windowWait != nil })
		h.arrived()
		return h, g, ft
	}
	other := func(h *harness, g gates) {
		g.open("list.x")
		h.eventually("宣言していないコマンドの窓", func() bool { _, ok := h.finderInput(h.e.view); return ok })
		h.checkFinder("待つ間", nil, "x", "")
		h.e.do(func() {
			if h.e.view.windowWait == nil {
				t.Error("宣言していないコマンドの窓で、待ちを終えた")
			}
		})
	}
	unsure := func(t *testing.T, h *harness, title, text string) {
		t.Helper()
		h.eventually("待ちの終わり", func() bool { return h.e.view.windowWait == nil && h.e.keys.empty() })
		h.checkFinder("待ちの後", nil, title, text)
		if msg := h.message(); !strings.Contains(msg, opensUnsure) {
			t.Errorf("message = %q", msg)
		}
		h.checkText()
	}
	t.Run("頼んだ窓だけ", func(t *testing.T) {
		h, g, _ := begin(t)
		g.open("list.b")
		h.waitFinderInput("bdd")
		h.checkText()
	})
	t.Run("両方", func(t *testing.T) {
		h, g, _ := begin(t)
		other(h, g)
		g.open("list.b")
		unsure(t, h, helpListTitle, "b")
	})
	t.Run("上限", func(t *testing.T) {
		h, g, ft := begin(t)
		other(h, g)
		ft.fire(ft.limit(t))
		unsure(t, h, "x", "")
	})
	t.Run("失敗", func(t *testing.T) {
		h, g, _ := begin(t)
		other(h, g)
		g.refuse("list.b")
		h.eventually("待ちの終わり", func() bool { return h.e.view.windowWait == nil && h.e.keys.empty() })
		h.checkFinder("失敗の後", nil, "x", "")
		h.keys("y") // 続けて打つキーは、出ている窓が受ける
		h.waitFinderInput("y")
		h.checkText()
	})
	// 頼んだ後に開いた窓を拡張機能が閉じても、もう一度打つと閉じるコマンドの結果（FR-519）とはみなさない。
	t.Run("閉じた", func(t *testing.T) {
		h, g, _ := begin(t)
		other(h, g)
		h.e.do(func() {
			h.e.withdrawWindow = time.Minute
			h.e.handleEvent(&exthost.ViewClose{Extension: "finder", Params: ext.ViewCloseParams{View: ext.ViewID(h.floatInLoop().id)}})
		})
		g.skip("list.b")
		h.eventually("待ちの終わり", func() bool { return h.e.view.windowWait == nil && h.floatInLoop() == nil })
		h.keys("dd")
		h.settle()
		h.checkText()
		if msg := h.message(); !strings.Contains(msg, "窓が出ませんでした") || !strings.Contains(msg, "捨てます") {
			t.Errorf("message = %q", msg)
		}
	})
	t.Run("Esc", func(t *testing.T) {
		h, g, _ := begin(t)
		other(h, g)
		h.keys("<Esc>")
		h.eventually("閉じた窓", func() bool { return h.floatInLoop() == nil && h.e.view.windowWait == nil })
		h.checkText()
	})
}

// B の窓を待つ間に、A が先に出た自分の窓に文字を打っても、B の窓は B に出て、A の窓と打った文字は残る。A が打つと、入力の知らせで
// 拡張機能の届け先（extClient）が A に戻るので、待ちの無いコマンドの窓は、このとき A に出る（noteViewClient）。
//
// req: FR-518
func TestOpensAfterOtherClientTypes(t *testing.T) {
	h, g, _ := startOpensGate(t)
	b := h.attach(ClientInfo{ID: 2, Pane: "%9"})
	h.keys(":finder.help a<CR>")
	h.eventually("A の待ち", func() bool { return h.clients()[0].windowWait != nil })
	b.keys(":finder.help b<CR>")
	h.eventually("B の待ち", func() bool { return h.clientOf(b.term).windowWait != nil })
	g.open("list.a")
	h.eventually("A の窓", func() bool { s, ok := h.finderInput(h.clients()[0]); return ok && s == "a" })
	h.keys("dd")
	h.eventually("届け先が A に戻ること", func() bool { return h.e.extClient["finder"] == h.clients()[0] })
	b.keys("x")
	h.arrived()
	g.open("list.b")
	h.eventually("B の窓", func() bool { s, ok := h.finderInput(h.clientOf(b.term)); return ok && s == "bx" })
	h.e.do(func() {
		if s, ok := h.finderInput(h.clients()[0]); !ok || s != "add" {
			t.Errorf("A の窓の入力 = %q（%v）", s, ok)
		}
	})
}

// 待つのをやめてから、違うコマンドを頼み直したとき、窓がどちらの順で開いても、残したキーは頼み直した窓に入り、最後に出ているのも
// その窓である。
//
// req: FR-519
func TestOpensCancelThenOther(t *testing.T) {
	for _, order := range []string{"ab", "ba"} {
		t.Run(order, func(t *testing.T) {
			h, g, _ := startOpensGate(t)
			h.keys(":finder.help a<CR>")
			h.eventually("待ち", func() bool { return h.e.view.windowWait != nil })
			h.keys("<Esc>:finder.help b<CR>dd")
			h.eventually("頼み直した待ち", func() bool { return h.e.view.windowWait != nil && len(h.e.windowWaits) == 2 })
			h.arrived()
			g.open("list." + order[:1])
			h.eventually("先の応答", func() bool { return len(h.e.windowWaits) == 1 })
			g.open("list." + order[1:])
			h.eventually("後の応答", func() bool { return len(h.e.windowWaits) == 0 && h.e.view.windowWait == nil })
			h.settle()
			h.checkText()
			h.checkFinder("後の応答の後", nil, helpListTitle, "bdd")
		})
	}
}

// 応答してから窓を開く（取り決めを守らない）拡張機能でも、元のバッファを変えない。開いた後のキーは、窓が受ける。
//
// req: FR-519
func TestOpensAnswerFirst(t *testing.T) {
	h := startOpens(t, helpFinderAnswerSlow, Config{StartSyncTimeout: time.Minute})
	h.e.do(func() { h.e.withdrawWindow = time.Minute })
	h.keys(":finder.help<CR>dd")
	h.waitFinderInput("")
	h.keys("x")
	h.waitFinderInput("x")
	h.checkText()
}

// opens を書いていないコマンドは、窓を待たない。値を知らない opens も同じである。
//
// req: FR-518
func TestOpensUndeclared(t *testing.T) {
	for _, opens := range []ext.OpensKind{"", "input"} {
		specs := helpFinderSpecs(t, helpFinderAnswerSlow)
		specs[0].Manifest.Contributes.Commands[0].Opens = opens
		if got := windowCommands(specs); len(got) != 0 {
			t.Errorf("opens %q: %v", opens, got)
		}
		h := start(t, Config{Extensions: specs, StartSyncTimeout: time.Minute})
		h.keys(":finder.help<CR>iab<Esc>")
		h.settle()
		h.e.do(func() {
			if h.e.view.windowWait != nil || len(h.e.windowWaits) != 0 {
				t.Errorf("opens %q で窓を待った", opens)
			}
		})
	}
}

// 標準のファインダーと中央のファイラでは、窓が出る前に続けて打ったキーが窓に入る。右辺に続きのある割り当て、貼り付け、マクロの記録でも
// 同じで、マクロの再生は記録したときと同じ結果になる。
//
// req: FR-518, FR-106, FR-05
func TestOpensStandardFinder(t *testing.T) {
	spec := buildFinder(t)
	open := func(t *testing.T, cfg Config) *harness {
		cfg.WorkDir = writeFiles(t, map[string]string{"a.txt": opensText + "\n"})
		cfg.Extensions = []exthost.Spec{spec}
		return start(t, cfg, "a.txt")
	}
	for _, keys := range []string{"<Space>ff", "<Space>fh", "<Space>fl", "<Space>fb", ":finder.files<CR>"} {
		t.Run(keys, func(t *testing.T) {
			h := open(t, Config{})
			for range 2 { // 1 回目は拡張機能の起動を含む
				h.keys(keys + "abc")
				h.waitFinderInput("abc")
				h.checkText()
				h.keys("<Esc>")
				h.eventually("閉じた窓", func() bool { return h.floatInLoop() == nil })
			}
		})
	}
	t.Run("割り当ての続きと貼り付け", func(t *testing.T) {
		h := open(t, Config{Keymap: map[string]map[string]string{"normal": {"<F2>": ":finder.files<CR>dd"}}})
		h.keys("<F2>")
		h.paste("ab")
		h.waitFinderInput("ddab")
		h.checkText()
	})
	t.Run("マクロ", func(t *testing.T) {
		h := open(t, Config{})
		h.keys("qa<Space>ffdd")
		h.waitFinderInput("dd")
		h.keys("<Esc>jq")
		h.settle()
		if got := h.cursor().Line; got != 1 {
			t.Errorf("記録の後 = %d 行目", got)
		}
		h.keys("gg@a")
		h.settle()
		h.eventually("再生の後", func() bool { return h.floatInLoop() == nil && h.cur().state.Cursor().Line == 1 })
		h.checkText()
	})
}

// 長い割り当ての途中で外れて、入力の列へ戻したキー（keyQueue.putBack）も、窓が出るまで残す。出た窓には、右辺の続き、戻したキー、
// 後から打ったキーの順に渡す。戻したキーの中の <Esc> は、待ちをやめる。
//
// req: FR-518, FR-41
func TestOpensPutBackKeys(t *testing.T) {
	for _, tt := range []struct{ rhs, typed, want string }{
		{":finder.help<CR>", "xdd", "xdd"},
		{":finder.help<CR>ab", "xdd", "abxdd"},
		{":finder.help<CR>ab", "x<Esc>j", ""},
	} {
		t.Run(tt.rhs+"、"+tt.typed, func(t *testing.T) {
			h, g, _ := startOpensGateWith(t, map[string]map[string]string{"normal": {"<F2>": tt.rhs, "<F2>xq": "dd"}})
			h.keys("<F2>" + tt.typed)
			if tt.want != "" {
				h.eventually("待ち", func() bool { return h.e.view.windowWait != nil })
				h.arrived()
				g.open("list")
				h.waitFinderInput(tt.want)
				h.checkText()
				return
			}
			h.eventually("やめた後の j", func() bool {
				return h.e.view.windowWait == nil && h.e.keys.empty() && h.cur().state.Cursor().Line == 1
			})
			g.open("list")
			h.eventually("遅れて届いた窓", func() bool { return len(h.e.windowWaits) == 0 })
			h.checkFinder("やめた後", nil, "", "")
			h.checkText()
		})
	}
}

// 標準の中央のファイラは、もう一度打つと閉じる。閉じるときに続けて打ったキーは、捨てずに元のタブに渡す。
//
// req: FR-518, FR-105
func TestOpensStandardFiler(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": opensText + "\n", "b.txt": "b\n"})
	h := start(t, Config{WorkDir: dir, Extensions: []exthost.Spec{buildStdExt(t, "vi-imitation-ext-filer")}, Options: noIcons}, "a.txt")
	h.keys("<Space>ej")
	h.eventually("木の中の j", func() bool {
		text, item := filerTree(h.floatInLoop())
		return text != "" && strings.HasSuffix(item, "b.txt")
	})
	h.checkText()
	h.keys("<Space>ej")
	h.eventually("閉じた後の j", func() bool { return h.floatInLoop() == nil && h.cur().state.Cursor().Line == 1 })
	h.checkText()
	// 木が出る前に <Esc> でやめ、すぐに開き直して打ったキーは、木が出ても出なくても、元のバッファを変えない。
	for range 5 {
		h.keys("<Space>e<Esc><Space>edd")
		h.eventually("両方の応答", func() bool { return len(h.e.windowWaits) == 0 && h.e.view.windowWait == nil })
		h.settle()
		h.checkText()
		h.keys("<Esc><Esc>")
		h.eventually("閉じた木", func() bool { return h.floatInLoop() == nil && h.e.keys.empty() })
	}
}

// 端末多重化ソフトのポップアップの部品の client で窓を開くコマンドを打っても、続けて打ったキーは、出た窓の入力へ順に渡す。
//
// req: FR-518, FR-67
func TestOpensHoldsKeysInComponent(t *testing.T) {
	for _, how := range []string{helpFinderFast, helpFinderSlow} {
		for _, gap := range []time.Duration{0, 20 * time.Millisecond} {
			t.Run(how+"、"+gap.String(), func(t *testing.T) {
				t.Parallel()
				var calls muxCalls
				cfg := Config{Extensions: append(fakeSpecs(t), opensSpecs(t, how)...), StartSyncTimeout: time.Minute}
				calls.config(&cfg)
				h := start(t, cfg)
				peer := h.attach(ClientInfo{ID: 2, Pane: "%9"})
				peer.keys(":fake.popup list<CR>")
				h.eventually("ポップアップ", func() bool { _, ok := calls.last(false); return ok })
				call, _ := calls.last(false)
				comp := h.attachComponent(call.view, false)
				comp.waitScreen("first")
				comp.keys(":finder.help<CR>")
				for _, k := range "abc" {
					time.Sleep(gap)
					comp.keys(string(k))
				}
				h.eventually("窓の入力", func() bool { s, ok := h.finderInput(h.clientOf(peer.term)); return ok && s == "abc" })
			})
		}
	}
}

// 待つ間のマウスの出来事は窓に渡さない。続くキーは渡す（:help と同じ。TestWindowWaitDropsMouse）。
//
// req: FR-518
func TestOpensDropsMouse(t *testing.T) {
	h, g, _ := startOpensGate(t)
	h.keys(":finder.help<CR>")
	h.eventually("待ち", func() bool { return h.e.view.windowWait != nil })
	for _, k := range editcmd.MustParseKeys("<LeftMouse><LeftRelease>") {
		h.term.in <- TermEvent{Key: k, MouseRow: 3, MouseCol: 2}
		h.sent++
	}
	h.keys("b")
	h.arrived()
	g.open("list")
	h.waitFinderInput("b")
	h.e.do(func() {
		if h.e.view.mouse.ok {
			t.Errorf("待つ間のマウスの出来事を処理した: %+v", h.e.view.mouse)
		}
	})
}
