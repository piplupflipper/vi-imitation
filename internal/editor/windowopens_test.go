package editor

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
)

// 宣言ファイルの opens に window を書いたコマンドのテストである（windowopens.go。FR-518、FR-519）。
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

// unanswered は、窓を開くと宣言したコマンドのうち、応答がまだ届いていないものの数である。イベントループの goroutine で呼ぶ。
func (h *harness) unanswered() (n int) {
	for _, w := range h.e.windowWaiting.tokens {
		if !w.answered {
			n++
		}
	}
	return n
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

// 窓を開くと宣言したコマンドの直後に打ったキーは、窓が出たら窓に入り、元のバッファを変えない。起動と応答が遅くても、窓を開いた後に
// 応答しなくても同じである。
//
// req: FR-518
func TestOpensHoldsKeys(t *testing.T) {
	for _, how := range []string{helpFinderFast, helpFinderSlow, helpFinderSlowStart, helpFinderOpenHang} {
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
			h.e.do(func() { h.e.extAsk.withdrawWindow = time.Minute })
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
	h.e.do(func() { h.e.extAsk.withdrawWindow = time.Minute })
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
	h.e.do(func() {
		if len(h.e.windowWaiting.tokens) != 0 {
			t.Errorf("止まった拡張機能の番号札が残った: %d", len(h.e.windowWaiting.tokens))
		}
	})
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
	return ft.last(t, windowWaitTimeout)
}

// last は、長さ d の、最後に掛けたタイマーの番号を返す。
func (ft *fakeTimers) last(t *testing.T, d time.Duration) int {
	t.Helper()
	ft.mu.Lock()
	defer ft.mu.Unlock()
	for i := len(ft.ds) - 1; i >= 0; i-- {
		if ft.ds[i] == d {
			return i
		}
	}
	t.Fatalf("%v のタイマーを掛けていない: %v", d, ft.ds)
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

// 番号札は、頼むたびに違う値で、使い回さない。
//
// req: FR-518
func TestWindowTokenUnique(t *testing.T) {
	h, _, _ := startOpensGate(t)
	for range 3 {
		h.keys(":finder.help a<CR>")
		h.eventually("待ち", func() bool { return h.e.view.windowWait != nil })
		h.keys("<Esc>")
		h.eventually("やめた後", func() bool { return h.e.view.windowWait == nil })
	}
	h.e.do(func() {
		if len(h.e.windowWaiting.tokens) != 3 {
			t.Errorf("番号札の数 = %d, want 3", len(h.e.windowWaiting.tokens))
		}
		for token := range h.e.windowWaiting.tokens {
			if h.e.askedWindow("filer", token, &ext.ViewComponent{Kind: ext.ViewTree}) != nil {
				t.Error("別の拡張機能の番号札で、待ちを引けた")
			}
		}
		h.e.windowExtensionStopped("finder")
		old := h.e.newWindowToken()
		if h.e.askedWindow("finder", old, &ext.ViewComponent{Kind: ext.ViewFinder}) != nil {
			t.Error("止まった拡張機能の番号札で、待ちを引けた")
		}
		if next := h.e.newWindowToken(); next == old {
			t.Errorf("番号札 %q を 2 度作った", next)
		}
	})
}

// 応答が届いて 1 分が過ぎた番号札は、次に頼むときに忘れる。応答がまだのものと、待っている途中のものは残す。
func TestWindowTokenForget(t *testing.T) {
	h, _, _ := startOpensGate(t)
	h.e.do(func() {
		c := h.e.view
		old := time.Now().Add(-2 * windowWaitForget)
		waiting := &windowWait{c: c, token: "waiting", at: old, answered: true}
		c.windowWait = waiting
		for _, w := range []*windowWait{waiting, {c: c, token: "unanswered", at: old}, {c: c, token: "new", at: time.Now(), answered: true}, {c: c, token: "old", at: old, answered: true}} {
			h.e.windowWaiting.tokens[w.token] = w
		}
		h.e.keepWindowToken(&windowWait{c: c, token: "next"})
		c.windowWait = nil
		for token, want := range map[string]bool{"waiting": true, "unanswered": true, "new": true, "next": true, "old": false} {
			if _, ok := h.e.windowWaiting.tokens[token]; ok != want {
				t.Errorf("番号札 %s が残っている = %v, want %v", token, ok, want)
			}
		}
	})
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

// 上限を過ぎたコマンドの後に、別のコマンドを頼み直すと、窓がどちらの順で届いても、残したキーは頼み直した窓に入る。
//
// req: FR-519
func TestOpensAfterLimit(t *testing.T) {
	for _, first := range []bool{false, true} { // 上限を過ぎたコマンドの窓が、先に届くか
		t.Run(fmt.Sprintf("上限を過ぎた窓が先=%v", first), func(t *testing.T) {
			h, g, ft := startOpensGate(t)
			h.keys(":finder.help a<CR>")
			h.eventually("待ち", func() bool { return h.e.view.windowWait != nil })
			ft.fire(ft.limit(t))
			h.eventually("上限", func() bool { return h.e.view.windowWait == nil })
			h.keys(":finder.help b<CR>dd")
			h.eventually("頼み直した待ち", func() bool { return h.e.view.windowWait != nil })
			h.arrived()
			if first {
				g.open("list.a")
				h.eventually("上限を過ぎた窓", func() bool { s, ok := h.finderInput(h.e.view); return ok && s == "a" && h.unanswered() == 1 })
			}
			g.open("list.b")
			h.waitFinderInput("bdd")
			h.checkText()
		})
	}
}

// 待つ間の <Esc> と <C-c> は、それまでのキーを捨てて待ちをやめる。後のキーは元のバッファで働き、遅れて届いた窓は出ない。
// すぐに同じコマンドを頼み直すと、頼み直した窓が出て、続けて打ったキーを受ける。やめたコマンドの窓は、先に届いても後に届いても出ない。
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
			h.eventually("遅れて届いた窓", func() bool { return h.unanswered() == 0 })
			h.checkFinder("やめた後", nil, "", "")
		})
		for _, order := range [][2]string{{"list#1", "list#2"}, {"list#2", "list#1"}} {
			t.Run(key+"、頼み直し、"+order[0], func(t *testing.T) {
				h, g, _ := startOpensGate(t)
				h.keys(":finder.help<CR>")
				h.eventually("待ち", func() bool { return h.e.view.windowWait != nil })
				g.asked("list#1")
				h.keys(key + ":finder.help<CR>xy")
				h.eventually("頼み直した待ち", func() bool { return h.e.view.windowWait != nil && h.unanswered() == 2 })
				h.arrived()
				g.open(order[0])
				h.eventually("先の応答", func() bool { return h.unanswered() == 1 })
				g.open(order[1])
				h.eventually("両方の応答", func() bool { return h.unanswered() == 0 })
				h.waitFinderInput("xy")
				h.checkText()
			})
		}
	}
}

// 応答してから窓を開いても、やめたコマンドの窓は出ない。
//
// req: FR-519
func TestOpensCancelAnswerFirst(t *testing.T) {
	h, g, _ := startOpensGate(t)
	h.keys(":finder.help<CR>")
	h.eventually("待ち", func() bool { return h.e.view.windowWait != nil })
	h.keys("<Esc>")
	h.eventually("やめた後", func() bool { return h.e.view.windowWait == nil })
	before := uint64(0)
	h.e.do(func() { before = h.e.floatSeq })
	g.openWith("list", gateAnswer)
	h.eventually("断った窓", func() bool { return h.e.floatSeq > before })
	h.checkFinder("やめた後", nil, "", "")
}

// 2 つの client が待っている間に、窓と応答がどの順で届いても、窓は頼んだ client に出て、その client のキーを受ける。
//
// req: FR-518
func TestOpensTwoClients(t *testing.T) {
	for _, tt := range []struct {
		name  string
		args  [2]string // 2 つの client が付ける引数
		gates [2]string // 2 つの client のコマンドが止まる門
		want  [2]string // 2 つの client の窓の入力
	}{
		{"同じコマンド", [2]string{"", ""}, [2]string{"list#1", "list#2"}, [2]string{"dd", "xx"}},
		{"違うコマンド", [2]string{" a", " b"}, [2]string{"list.a#1", "list.b#1"}, [2]string{"add", "bxx"}},
	} {
		for _, reverse := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s、後から頼んだ窓が先=%v", tt.name, reverse), func(t *testing.T) {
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
				first, second := 0, 1
				if reverse {
					first, second = 1, 0
				}
				cs := []*clientView{a, b}
				g.open(tt.gates[first])
				h.eventually("先の窓", func() bool { _, ok := h.finderInput(cs[first]); return ok && h.unanswered() == 1 })
				h.e.do(func() {
					if cs[first].windowWait != nil || cs[second].windowWait == nil {
						t.Error("先の窓の後に、出た client が待ち続けているか、もう片方が待っていない")
					}
				})
				g.open(tt.gates[second])
				h.eventually("後の窓", func() bool { _, ok := h.finderInput(cs[second]); return ok && h.unanswered() == 0 })
				h.settle()
				h.checkText()
				h.checkFinder("1 つ目の client", a, helpListTitle, tt.want[0])
				h.checkFinder("2 つ目の client", b, helpListTitle, tt.want[1])
			})
		}
	}
}

// 待っているか、やめたか、上限を過ぎたコマンドが残っている間に、同じ拡張機能の、opens を書いていないコマンドを実行すると、その窓は、
// 待ちが無いときと同じく、最後に実行した client に出る。前に実行したものの窓が後から届いても、断らない。残したキーは渡さない。
//
// req: FR-518, FR-519
func TestOpensUndeclaredWindow(t *testing.T) {
	for _, state := range []string{"待ち", "<Esc>", "上限"} {
		for _, before := range []bool{false, true} { // opens を書いていないコマンドを、先に実行するか
			t.Run(fmt.Sprintf("%s、先に実行=%v", state, before), func(t *testing.T) {
				h, g, ft := startOpensGate(t)
				peer := h.attach(ClientInfo{ID: 2, Pane: "%9"})
				a, b := h.clientPair(peer)
				if before {
					peer.keys(":" + gateOpenCommand + " x<CR>")
					h.settle()
				}
				h.keys(":finder.help slow<CR>dd")
				h.eventually("待ち", func() bool { return a.windowWait != nil })
				h.arrived()
				switch state {
				case "<Esc>":
					h.keys("<Esc>")
				case "上限":
					ft.fire(ft.limit(t))
				}
				h.eventually("待ちの状態", func() bool { return (a.windowWait != nil) == (state == "待ち") })
				if !before {
					peer.keys(":" + gateOpenCommand + " x<CR>")
					h.eventually("B が実行したこと", func() bool { return h.e.extClient["finder"] == b })
				}
				last, other := b, a // 最後に実行した client と、もう片方
				if before {
					last, other = a, b
				}
				g.open("list.x")
				h.eventually("宣言していないコマンドの窓", func() bool { _, ok := h.finderInput(last); return ok })
				h.checkFinder("最後に実行した client", last, "x", "")
				h.checkFinder("もう片方の client", other, "", "")
				h.checkText()

				g.open("list.slow")
				h.eventually("宣言したコマンドの応答", func() bool { return h.unanswered() == 0 && a.windowWait == nil && h.e.keys.empty() })
				switch state {
				case "待ち":
					h.checkFinder("待っていた client", a, helpListTitle, "slowdd")
				case "上限":
					h.checkFinder("上限を過ぎた client", a, helpListTitle, "slow")
				default:
					if before {
						h.checkFinder("やめた client", a, "x", "")
					} else {
						h.checkFinder("やめた client", a, "", "")
					}
				}
				h.checkText()
			})
		}
	}
}

// 番号札を付けない拡張機能の窓は出すが、頼んだ窓かを決められないので、残したキーは捨てて知らせる。続けて打つキーは、出た窓が受ける。
// 何も打っていなければ、何も知らせない。
//
// req: FR-519
func TestOpensWithoutToken(t *testing.T) {
	for _, typed := range []string{"dd", ""} {
		t.Run("続けて打ったキー="+typed, func(t *testing.T) {
			h, g, _ := startOpensGate(t)
			h.keys(":finder.help<CR>" + typed)
			h.eventually("待ち", func() bool { return h.e.view.windowWait != nil })
			h.arrived()
			g.openWith("list", gateUntoken)
			h.eventually("窓", func() bool { _, ok := h.finderInput(h.e.view); return ok && h.e.view.windowWait == nil })
			h.checkFinder("待ちの後", nil, helpListTitle, "")
			h.checkText()
			if msg := h.message(); strings.Contains(msg, "頼んだものか分からないので、窓が出る前に打ったキーを捨てました") != (typed != "") {
				t.Errorf("message = %q", msg)
			}
			h.keys("x")
			h.waitFinderInput("x")
			h.checkText()
		})
	}
}

// 頼んだ窓でない窓が、待つ間に同じ client に出ているとき、頼んだ窓が開かなければ、残したキーだけを捨て、続けて打つキーは、出ている窓に
// 渡す。待つ間の <Esc> は、出ている窓を閉じる。
//
// req: FR-519
func TestOpensFailedWithOtherWindow(t *testing.T) {
	for _, end := range []string{"失敗", "上限", "<Esc>"} {
		t.Run(end, func(t *testing.T) {
			h, g, ft := startOpensGate(t)
			h.keys(":" + gateOpenCommand + " x<CR>")
			h.settle()
			h.keys(":finder.help b<CR>dd")
			h.eventually("待ち", func() bool { return h.e.view.windowWait != nil })
			h.arrived()
			g.open("list.x")
			h.eventually("ほかのコマンドの窓", func() bool { _, ok := h.finderInput(h.e.view); return ok })
			h.e.do(func() {
				if h.e.view.windowWait == nil {
					t.Error("ほかのコマンドの窓で、待ちを終えた")
				}
			})
			switch end {
			case "失敗":
				g.openWith("list.b", gateRefuse)
			case "上限":
				ft.fire(ft.limit(t))
			default:
				h.keys(end)
				h.eventually("閉じた窓", func() bool { return h.floatInLoop() == nil && h.e.view.windowWait == nil })
				h.checkText()
				return
			}
			h.eventually("待ちの終わり", func() bool { return h.e.view.windowWait == nil && h.e.keys.empty() })
			h.checkFinder("待ちの後", nil, "x", "")
			if msg := h.message(); !strings.Contains(msg, "捨てました") || strings.Contains(msg, "分からない") {
				t.Errorf("message = %q", msg)
			}
			h.keys("y")
			h.waitFinderInput("y")
			h.checkText()
		})
	}
}

// フォーカスを取らない窓は、番号札が合っても、キーを受けられない。残したキーは、元のバッファに渡さずに捨てる。
//
// req: FR-519
func TestOpensUnfocusedWindow(t *testing.T) {
	h, g, _ := startOpensGate(t)
	h.keys(":finder.help<CR>dd")
	h.eventually("待ち", func() bool { return h.e.view.windowWait != nil })
	h.arrived()
	g.openWith("list", gateNear)
	h.eventually("待ちの終わり", func() bool { return h.unanswered() == 0 && h.e.view.windowWait == nil && h.e.keys.empty() })
	h.checkText()
	if msg := h.message(); !strings.Contains(msg, "捨て") {
		t.Errorf("message = %q", msg)
	}
}

// 拡張機能の自分の窓の中から頼んだコマンドを <Esc> でやめても、頼む前から出ていた窓は閉じない。
//
// req: FR-519
func TestOpensCancelKeepsOldWindow(t *testing.T) {
	h, g, _ := startOpensGate(t)
	h.keys(":" + gateOpenCommand + " x<CR>")
	h.arrived()
	g.open("list.x")
	h.waitFinderInput("")
	h.e.do(func() {
		x := &extQuery{e: h.e, bs: h.e.cur}
		if done, err := x.windowAction(editcmd.Ref{Extension: "finder", ID: "finder.help"}, h.e.cur.buf, command.ActionQuery{Text: "b"}); !done || err != nil {
			t.Fatalf("windowAction = %v, %v", done, err)
		}
	})
	h.keys("<Esc>")
	h.eventually("やめた後", func() bool { return h.e.view.windowWait == nil && h.e.keys.empty() })
	h.checkFinder("やめた後", nil, "x", "")
}

// 窓を開かずに成功を応答したら（一覧の中身が無い、もう一度打つと閉じるコマンドが、やめたコマンドの木を閉じた）、残したキーと、続けて打つ
// キーを捨てる。応答が、窓を閉じる通知より先に処理されても、後でも、元のバッファを変えない。
//
// 上限を過ぎた a の窓が出ている間に、b がそれを閉じて終わる場面である。やめた a の窓は出ないので、閉じる通知は届いても捨てる。
//
// req: FR-519
func TestOpensClosedNewWindow(t *testing.T) {
	for _, order := range []string{"応答が先", "通知が先"} {
		for _, cancel := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s、a をやめた=%v", order, cancel), func(t *testing.T) {
				h, g, ft := startOpensGate(t)
				h.e.do(func() { h.e.extAsk.withdrawWindow = time.Minute })
				h.keys(":finder.help a<CR>")
				h.eventually("a の待ち", func() bool { return h.e.view.windowWait != nil })
				if cancel {
					h.keys("<Esc>")
				} else {
					ft.fire(ft.limit(t))
				}
				h.eventually("a の終わり", func() bool { return h.e.view.windowWait == nil })
				h.keys(":finder.help b<CR>dd")
				h.eventually("b の待ち", func() bool { return h.e.view.windowWait != nil })
				h.arrived()
				g.open("list.a")
				h.eventually("a の応答", func() bool { return h.unanswered() == 1 })
				closeView := func() {
					id := ext.ViewID(h.e.floatSeq) // やめた a の窓にも、番号は振ってある
					h.e.handleEvent(&exthost.ViewClose{Extension: "finder", Params: ext.ViewCloseParams{View: id}})
				}
				if order == "通知が先" {
					h.e.do(closeView)
				}
				g.openWith("list.b", gateSkip)
				h.eventually("b の応答", func() bool { return h.unanswered() == 0 && h.e.view.windowWait == nil && h.e.keys.empty() })
				if order == "応答が先" {
					h.e.do(closeView)
				}
				h.settle()
				h.checkText()
				h.checkFinder("閉じた後", nil, "", "")
				if msg := h.message(); !strings.Contains(msg, "捨て") {
					t.Errorf("message = %q", msg)
				}
			})
		}
	}
}

// 上限を過ぎた後に client が終わったら、その遅れた窓は、残った client に出さない。
//
// req: FR-519
func TestOpensLateAfterClientGone(t *testing.T) {
	h, g, ft := startOpensGate(t)
	peer := h.attach(ClientInfo{ID: 2, Pane: "%9"})
	a, b := h.clientPair(peer)
	peer.keys(":finder.help slow<CR>")
	h.eventually("待ち", func() bool { return b.windowWait != nil })
	ft.fire(ft.limit(t))
	h.eventually("上限", func() bool { return b.windowWait == nil })
	peer.term.closeInput()
	h.eventually("client の終わり", func() bool { return len(h.clients()) == 1 })
	g.open("list.slow")
	h.eventually("遅れた窓と応答", func() bool { return h.unanswered() == 0 })
	h.checkFinder("残った client", a, "", "")
	h.checkText()
}

// B の窓を待つ間に、A が先に出た自分の窓に文字を打っても、B の窓は B に出て、A の窓と打った文字は残る。A が打つと、入力の知らせで
// 拡張機能の届け先（extClient）が A に戻るので、番号札の無い窓は、このとき A に出る（noteViewClient）。
//
// req: FR-518
func TestOpensAfterOtherClientTypes(t *testing.T) {
	h, g, _ := startOpensGate(t)
	peer := h.attach(ClientInfo{ID: 2, Pane: "%9"})
	a, b := h.clientPair(peer)
	h.keys(":finder.help a<CR>")
	h.eventually("A の待ち", func() bool { return a.windowWait != nil })
	peer.keys(":finder.help b<CR>")
	h.eventually("B の待ち", func() bool { return b.windowWait != nil })
	g.open("list.a")
	h.eventually("A の窓", func() bool { s, ok := h.finderInput(a); return ok && s == "a" })
	h.keys("dd")
	h.eventually("届け先が A に戻ること", func() bool { return h.e.extClient["finder"] == a })
	peer.keys("x")
	h.arrived()
	g.open("list.b")
	h.eventually("B の窓", func() bool { s, ok := h.finderInput(b); return ok && s == "bx" })
	h.checkFinder("A", a, helpListTitle, "add")
}

// 応答してから窓を開く（取り決めを守らない）拡張機能でも、元のバッファを変えない。開いた後のキーは、窓が受ける。
//
// req: FR-519
func TestOpensAnswerFirst(t *testing.T) {
	h := startOpens(t, helpFinderAnswerSlow, Config{StartSyncTimeout: time.Minute})
	h.e.do(func() { h.e.extAsk.withdrawWindow = time.Minute })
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
	for _, opens := range []ext.OpensKind{"", "panel"} {
		specs := helpFinderSpecs(t, helpFinderAnswerSlow)
		specs[0].Manifest.Contributes.Commands[0].Opens = opens
		if got := windowCommands(specs); len(got) != 0 {
			t.Errorf("opens %q: %v", opens, got)
		}
		h := start(t, Config{Extensions: specs, StartSyncTimeout: time.Minute})
		h.keys(":finder.help<CR>iab<Esc>")
		h.settle()
		h.e.do(func() {
			if h.e.view.windowWait != nil || len(h.e.windowWaiting.tokens) != 0 {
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
			h.eventually("遅れて届いた窓", func() bool { return h.unanswered() == 0 })
			h.checkFinder("やめた後", nil, "", "")
			h.checkText()
		})
	}
}

// 窓を待つ間に、割り当ての途中のキー（xq の x）が時間切れになっても、待ちがどう終わっても、x は元のバッファで働かない。窓が出れば、
// 窓が受ける。待ちの後まで残って、後から働くこともない。
//
// 待ちの前に打った <F2> が、時間切れで確定して待ちを始める場面では、続く x は列へ戻したキーである。
//
// req: FR-518, FR-519, FR-41
func TestOpensKeyGap(t *testing.T) {
	keymap := map[string]map[string]string{"normal": {"<F2>": ":finder.help<CR>", "<F2>xz": "dd", "xq": "dd"}}
	for _, begin := range []string{":finder.help<CR> x ~", ":finder.help<CR> x ~ q", ":finder.help<CR> x q ~", "<F2> x ~", "<F2> x ~ q", "<F2> x ~ ~ q ~"} {
		for _, end := range []string{"窓", "番号札の無い窓", "失敗", "窓を開かない成功", "上限", "<Esc>", "<C-c>", "異常終了"} {
			t.Run(begin+"、"+end, func(t *testing.T) {
				gate := gates{t: t, dir: t.TempDir()}
				g := startGap(t, Config{
					WorkDir:    writeFiles(t, map[string]string{"a.txt": opensText + "\n"}),
					Extensions: opensSpecs(t, helpFinderGate+gate.path("list")), Keymap: keymap,
				}, "a.txt")
				ft := &fakeTimers{}
				g.e.do(func() { g.e.afterFunc, g.e.extAsk.withdrawWindow = ft.after, time.Minute })
				for _, s := range strings.Fields(begin) {
					g.step(s)
				}
				g.eventually("待ち", func() bool { return g.a.windowWait != nil })
				g.arrived()
				gate.asked("list#1")
				g.checkText()
				switch end {
				case "窓":
					gate.open("list")
					want := "x"
					if strings.Contains(begin, "q") {
						want = "xq"
					}
					g.waitFinderInput(want)
				case "番号札の無い窓":
					gate.openWith("list", gateUntoken)
				case "失敗":
					gate.openWith("list", gateRefuse)
				case "窓を開かない成功":
					gate.openWith("list", gateSkip)
				case "上限":
					ft.fire(ft.limit(t))
				case "異常終了":
					g.e.do(func() { g.e.windowExtensionStopped("finder") })
				default:
					g.keys(end)
				}
				g.eventually("待ちの終わり", func() bool { return g.a.windowWait == nil && g.e.keys.empty() })
				g.step("~")
				g.checkText()
				g.e.do(func() {
					if g.e.viewOf(g.a).remap.pendingKeys() {
						t.Error("途中のキーが残った")
					}
				})
			})
		}
	}
}

// 標準の中央のファイラは、もう一度打つと閉じる。閉じるときに続けて打ったキーは、捨てずに元のタブに渡す。
//
// req: FR-518, FR-105
func TestOpensStandardFiler(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": opensText + "\n", "b.txt": "b\n"})
	h := start(t, Config{WorkDir: dir, Extensions: []exthost.Spec{buildStdExt(t, "vi-imitation-ext-filer")}, Options: noIcons}, "a.txt")
	for range 5 {
		h.keys("gg<Space>ej")
		h.eventually("木の中の j", func() bool {
			text, item := filerTree(h.floatInLoop())
			return text != "" && strings.HasSuffix(item, "b.txt")
		})
		h.checkText()
		h.keys("<Space>ej")
		h.eventually("閉じた後の j", func() bool { return h.floatInLoop() == nil && h.cur().state.Cursor().Line == 1 })
		h.checkText()
	}
	// 木が出る前に <Esc> でやめ、すぐに開き直して打ったキーは、木が出ても出なくても、元のバッファを変えない。
	for range 5 {
		h.keys("<Space>e<Esc><Space>edd")
		h.eventually("両方の応答", func() bool { return h.unanswered() == 0 && h.e.view.windowWait == nil })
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
