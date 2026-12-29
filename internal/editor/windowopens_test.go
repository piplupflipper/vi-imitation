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

// startOpensGate は、門が開いてから窓を開く、opens を書いた finder.help を持つエディタを起動し、タイマーを偽物に差し替える。
func startOpensGate(t *testing.T) (*harness, gates, *fakeTimers) {
	t.Helper()
	g := gates{t: t, dir: t.TempDir()}
	h := startOpens(t, helpFinderGate+g.path("list"), Config{})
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
		w := h.e.view.windowWait
		if h.e.adoptWindow(w); w.float != nil {
			t.Error("前のコマンドの窓を、頼み直したコマンドの窓とみなした")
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

// 2 つの client が同じコマンドを続けて呼ぶと、窓はそれぞれの client に出る。client が違えば中身が違いうる（作業ディレクトリなど）ので、
// どちらの窓か決められない間に出た窓には、残したキーを渡さない。渡すときも、その client のキーだけである。
//
// req: FR-518, FR-519
func TestOpensTwoClients(t *testing.T) {
	h, g, _ := startOpensGate(t)
	b := h.attach(ClientInfo{ID: 2, Pane: "%9"})
	h.keys(":finder.help<CR>dd")
	h.eventually("1 つ目の待ち", func() bool { return h.clients()[0].windowWait != nil })
	b.keys(":finder.help<CR>xx")
	h.eventually("2 つ目の待ち", func() bool { return h.clientOf(b.term).windowWait != nil })
	h.arrived()
	g.open("list")
	h.eventually("両方の窓", func() bool {
		_, ok1 := h.finderInput(h.clients()[0])
		_, ok2 := h.finderInput(h.clientOf(b.term))
		return ok1 && ok2 && len(h.e.windowWaits) == 0
	})
	h.settle()
	h.e.do(func() {
		mine, _ := h.finderInput(h.clients()[0])
		other, _ := h.finderInput(h.clientOf(b.term))
		if mine != "" || other != "" && other != "xx" {
			t.Errorf("窓の入力 = %q、%q", mine, other)
		}
	})
	h.checkText()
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

// 違うコマンドの待ちが同じ拡張機能に重なると、届いた窓がどちらのものか決められない。窓は出すが、残したキーは渡さずに捨てて知らせる。
//
// req: FR-519
func TestOpensOverlapDropsKeys(t *testing.T) {
	for _, order := range []string{"ab", "ba"} { // 窓の開く順。頼む順は、いつも a、b である
		t.Run(order, func(t *testing.T) {
			h, g, _ := startOpensGate(t)
			b := h.attach(ClientInfo{ID: 2, Pane: "%9"})
			h.keys(":finder.help a<CR>dd")
			h.eventually("1 つ目の待ち", func() bool { return h.clients()[0].windowWait != nil })
			b.keys(":finder.help b<CR>xx")
			h.eventually("2 つ目の待ち", func() bool { return h.clientOf(b.term).windowWait != nil })
			h.arrived()
			g.open("list." + order[:1])
			h.eventually("先の窓とその応答", func() bool {
				_, ok := h.finderInput(h.clients()[0])
				return ok && len(h.e.windowWaits) == 1
			})
			g.open("list." + order[1:])
			h.eventually("後の窓とその応答", func() bool {
				_, ok := h.finderInput(h.clientOf(b.term))
				return ok && len(h.e.windowWaits) == 0
			})
			h.settle()
			h.checkText()
			// 頼んだ順に開けば、2 つ目の窓が届いた時点では 1 つ目の応答が済んでいて、2 つ目の窓だと決まるので、キーを渡す。
			want := map[string][]string{"ab": {"a", "bxx"}, "ba": {"b", "a"}}[order]
			h.e.do(func() {
				for i, c := range h.clients() {
					if s, _ := h.finderInput(c); s != want[i] {
						t.Errorf("client %d の窓の入力 = %q, want %q", i+1, s, want[i])
					}
				}
				if msg := h.e.viewOf(h.clients()[0]).message.Text; !strings.Contains(msg, "どちらに向けたキーか決められない") {
					t.Errorf("message = %q", msg)
				}
			})
		})
	}
}

// 待つのをやめてから、違うコマンドを頼み直したとき、窓の開く順が替わっても、残したキーは元のバッファにも違う窓にも入らない。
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
			want := map[string]string{"ab": "bdd", "ba": "a"}[order]
			h.e.do(func() {
				if s, ok := h.finderInput(h.e.view); !ok || s != want {
					t.Errorf("窓の入力 = %q（%v）, want %q", s, ok, want)
				}
			})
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
