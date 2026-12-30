package editor

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/ext/server"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
)

// 偽のファインダー（fakeHelpFinder）の、finder.help の一覧の開き方。
const (
	helpFinderFast        = "fast"        // すぐ開いてから応答する
	helpFinderSlow        = "slow"        // 頼まれてから少し遅れて開き、開いてから応答する
	helpFinderSlowStart   = "slowstart"   // 起動が遅い
	helpFinderAnswerSlow  = "answerslow"  // すぐ応答し、少し遅れて開く
	helpFinderCrash       = "crash"       // 本体の一覧を受けたところで異常終了する
	helpFinderAnswerCrash = "answercrash" // 応答した後、開く前に異常終了する
	helpFinderRefuse      = "refuse"      // 開けないと答える
	helpFinderHang        = "hang"        // 応答しない
	helpFinderLate        = "late"        // 待つ上限を過ぎてから開く
	helpFinderOpenHang    = "openhang"    // すぐ開き、応答しない
	helpFinderEdit        = "edit"        // 窓を開かずに、編集を応答する
	// helpFinderPlain は、開き方の前に付けると、標準のファインダーと違う見出しの一覧を開く。
	helpFinderPlain = "plain:"
)

// runHelpFinder は、偽のファインダーを、一覧の開き方 how で動かす。
func runHelpFinder(how string) int {
	s := server.New()
	s.OnView(func(context.Context, *server.ViewEvent) {})
	gate, gated := strings.CutPrefix(how, helpFinderGate)
	askGate, asks := strings.CutPrefix(how, helpFinderAsk)
	switch {
	case gated:
		registerGateFinder(s, gate)
	case asks:
		registerGateAsk(s, askGate)
	case strings.HasPrefix(how, helpFinderList):
		registerGateList(s, strings.TrimPrefix(how, helpFinderList))
	default:
		registerHelpFinder(s, how)
	}
	if how == helpFinderSlowStart {
		time.Sleep(500 * time.Millisecond)
	}
	if err := s.Run(context.Background()); err != nil {
		return 1
	}
	return 0
}

// registerHelpFinder は、一覧を how のとおりに開く finder.help を s に登録する。
func registerHelpFinder(s *server.Server, how string) {
	title := helpListTitle
	how, plain := strings.CutPrefix(how, helpFinderPlain)
	if plain {
		title = "Help"
	}
	s.CommandAsync(finderHelpCommand, func(ctx context.Context, _ *server.Buffer, p *ext.CommandExecuteParams, reply func(ext.CommandExecuteResult, error)) {
		var args struct{ Text string }
		_ = json.Unmarshal(p.Args, &args)
		token := p.WindowToken // :help では空である
		open := func(after time.Duration) {
			time.Sleep(after)
			_, _ = s.OpenPopup(context.Background(), ext.PopupOpenParams{Placement: ext.PopupCenter, WindowToken: token, Component: ext.ViewComponent{
				Kind: ext.ViewFinder, Title: title + "  1/1", Text: args.Text, Items: []ext.ViewItem{{ID: "0", Label: "dd 行を消す"}},
			}})
		}
		ok := ext.CommandExecuteResult{OK: true}
		go func() { //nolint:gosec // 応答した後も続けるので、問い合わせの ctx でなく、終わらない ctx を使う
			switch how {
			case helpFinderSlow:
				open(300 * time.Millisecond)
				reply(ok, nil)
			case helpFinderFast, helpFinderSlowStart:
				open(0)
				reply(ok, nil)
			case helpFinderAnswerSlow:
				reply(ok, nil)
				open(300 * time.Millisecond)
			case helpFinderCrash:
				_, _ = s.ListEditor(context.Background(), ext.ListHelp)
				os.Exit(1)
			case helpFinderAnswerCrash:
				reply(ok, nil)
				time.Sleep(100 * time.Millisecond)
				os.Exit(1)
			case helpFinderRefuse:
				reply(ext.CommandExecuteResult{}, nil)
			case helpFinderEdit:
				reply(ext.CommandExecuteResult{OK: true, Transaction: &ext.Transaction{BaseVersion: p.Version, Edits: []ext.Edit{{Text: "編集"}}}}, nil)
			case helpFinderHang:
				<-ctx.Done()
			case helpFinderOpenHang:
				open(0)
				<-ctx.Done()
			case helpFinderLate:
				open(windowWaitTimeout + 500*time.Millisecond)
				reply(ok, nil)
			}
		}()
	})
}

// helpFinderSpecs は、偽のファインダーを、一覧の開き方 how で動かす宣言を返す。how が空なら、ファインダーは無い。
func helpFinderSpecs(t *testing.T, how string) []exthost.Spec {
	t.Helper()
	if how == "" {
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return []exthost.Spec{{Dir: t.TempDir(), Manifest: ext.Manifest{
		ID: "finder", Command: exe, Args: []string{fakeExtFlag, fakeHelpFinder + how},
		Activation:  []ext.Activation{{On: ext.ActivationCommand, ID: finderHelpCommand}},
		Contributes: ext.Contributes{Commands: []ext.Contribution{{ID: finderHelpCommand}}},
	}}}
}

// :help<CR> の直後に打ったキーは、元のバッファに渡さず、出た窓（一覧の入力か目次）へ順に渡す。
// 拡張機能の起動が遅い、応答の前と後に落ちる、応答しない、拡張機能が無い、のどれでも同じである。
//
// req: FR-461
func TestHelpHoldsKeys(t *testing.T) {
	const text = "one\ntwo\nthree\n"
	for how, list := range map[string]bool{
		"": false, helpFinderSlow: true, helpFinderSlowStart: true, helpFinderAnswerSlow: true,
		helpFinderCrash: false, helpFinderAnswerCrash: false, helpFinderRefuse: false, helpFinderHang: false,
	} {
		t.Run("ファインダー="+how, func(t *testing.T) {
			t.Parallel()
			dir := writeFiles(t, map[string]string{"a.txt": text})
			h := start(t, Config{WorkDir: dir, Extensions: helpFinderSpecs(t, how)}, "a.txt")
			h.keys(":help<CR>dd")
			h.eventually("窓", func() bool { return h.floatInLoop() != nil && h.e.keys.empty() && h.e.view.windowWait == nil })
			h.settle()
			h.e.do(func() {
				f := h.floatInLoop()
				switch {
				case list && (f.kind != floatFinder || f.bs.buf.Text() != "dd"):
					t.Errorf("一覧の入力 = %q（%q）", f.bs.buf.Text(), f.title)
				case !list && f.title != "ヘルプ: 目次":
					t.Errorf("窓 = %q", f.title)
				}
				if got := f.base.buf.Text(); got != strings.TrimSuffix(text, "\n") || f.base.buf.Modified() {
					t.Errorf("元のバッファ = %q", got)
				}
			})
			h.keys("<Esc>j")
			h.settle()
			if got := h.cursor().Line; got != 1 {
				t.Errorf("閉じた後の j: %d 行目", got)
			}
		})
	}
}

// 端末多重化ソフトのポップアップの部品の client で :help を打つと、一覧は別のポップアップに出る。続けて打ったキーは、どの間隔で打っても、
// ファインダーが速くても遅くても、出た一覧の入力へ順に渡す。一覧が出た後に元のポップアップの client から届いたキーも同じである。
//
// req: FR-461, FR-67
func TestHelpHoldsKeysInComponent(t *testing.T) {
	const typed = "xyzdd"
	for _, how := range []string{helpFinderFast, helpFinderSlow, helpFinderAnswerSlow} {
		for _, gap := range []time.Duration{0, 20 * time.Millisecond, 50 * time.Millisecond} {
			for _, word := range []string{"", "保存"} {
				t.Run(how+"、"+gap.String()+"、"+word, func(t *testing.T) {
					t.Parallel()
					var calls muxCalls
					cfg := Config{Extensions: helpFinderSpecs(t, how)}
					calls.config(&cfg)
					h := start(t, cfg)
					peer := h.attach(ClientInfo{ID: 2, Pane: "%9"})
					peer.keys(":help dd<CR>")
					h.eventually("ヘルプのポップアップ", func() bool { _, ok := calls.last(false); return ok })
					call, _ := calls.last(false)
					comp := h.attachComponent(call.view, false)
					comp.waitScreen("ヘルプ: dd")
					comp.keys(strings.TrimSuffix(":help "+word, " ") + "<CR>")
					for _, k := range typed {
						time.Sleep(gap)
						comp.keys(string(k))
					}
					h.eventually("一覧の入力", func() bool {
						v := h.e.viewOf(h.clientOf(peer.term))
						return v.float != nil && v.float.kind == floatFinder && v.float.bs.buf.Text() == word+typed
					})
					h.eventually("元のポップアップの client の終わり", func() bool { return len(comp.term.exits()) == 1 })
					// 出た一覧の client のキーは、続きに入る。
					h.eventually("一覧のポップアップ", func() bool { c, _ := calls.last(false); return c.view != call.view })
					call, _ = calls.last(false)
					next := h.attachComponent(call.view, false)
					next.keys("w")
					next.waitScreen(word + typed + "w")
				})
			}
		}
	}
}

// 部品の client で打った :help で一覧を開けないときも、続けて打ったキーは、代わりに出た目次に渡す。
// ポップアップがヘルプなら同じ窓の中身を差し替え、ほかの部品なら閉じて新しく開く。
//
// req: FR-461, FR-67
func TestHelpFallbackInComponent(t *testing.T) {
	for _, open := range []string{":help dd<CR>", ":fake.popup list<CR>"} {
		t.Run(open, func(t *testing.T) {
			var calls muxCalls
			cfg := Config{Extensions: append(fakeSpecs(t), helpFinderSpecs(t, helpFinderCrash)...)}
			calls.config(&cfg)
			h := start(t, cfg)
			peer := h.attach(ClientInfo{ID: 2, Pane: "%9"})
			peer.keys(open)
			h.eventually("ポップアップ", func() bool { _, ok := calls.last(false); return ok })
			call, _ := calls.last(false)
			comp := h.attachComponent(call.view, false)
			comp.keys(":help<CR>jjj")
			h.eventually("目次", func() bool {
				f := h.e.viewOf(h.clientOf(peer.term)).float
				return f != nil && f.title == "ヘルプ: 目次" && f.bs.state.Cursor().Line == 3
			})
		})
	}
}

// 分割したペインの部品の client で打った :help では、続けて打ったキーは出た一覧に渡し、ペインの部品には渡さない。
// 一覧が出た後にペインで打ったキーは、ペインが受ける。
//
// req: FR-461, FR-115
func TestHelpHoldsKeysInPane(t *testing.T) {
	var calls muxCalls
	cfg := Config{Extensions: append(fakeSpecs(t), helpFinderSpecs(t, helpFinderSlow)...)}
	calls.config(&cfg)
	h := start(t, cfg)
	peer := h.attach(ClientInfo{ID: 2, Pane: "%9"})
	peer.keys(":fake.pane list<CR>")
	h.eventually("OpenPane", func() bool { _, ok := calls.last(true); return ok })
	call, _ := calls.last(true)
	h.waitPaneOpened(call.view)
	comp := h.attachComponent(call.view, true)
	line := func() int { return h.e.viewOf(h.clientOf(peer.term)).panes[0].bs.state.Cursor().Line }
	comp.keys(":help<CR>jj")
	h.eventually("一覧の入力", func() bool {
		f := h.e.viewOf(h.clientOf(peer.term)).float
		return f != nil && f.kind == floatFinder && f.bs.buf.Text() == "jj"
	})
	h.e.do(func() {
		if n := line(); n != 0 {
			t.Errorf("待つ間のキーがペインに渡った: %d 行目", n)
		}
	})
	comp.keys("j")
	h.eventually("ペインの j", func() bool { return line() == 1 })
}

// 語を付けた :help で一覧を開けず、出すものも無ければ（E149）、待つ間に打ったキーを捨てる。
//
// req: FR-461
func TestHelpDropsKeysOnError(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "one\ntwo\n"})
	h := start(t, Config{WorkDir: dir, Extensions: helpFinderSpecs(t, helpFinderCrash)}, "a.txt")
	h.keys(":help 置換<CR>dd")
	h.eventually("キーの後", func() bool { return h.e.view.windowWait == nil && h.e.keys.empty() && h.messageInLoop().Text != "" })
	h.settle()
	if got := h.text(); got != "one\ntwo" {
		t.Errorf("元のバッファ = %q（message %q）", got, h.message())
	}
	h.e.do(func() {
		// 後から届く異常終了の知らせは、メッセージの行を上書きするので、捨てている間の状態の側で確かめる。
		if w := h.e.view.withdrawn; w == nil || !strings.HasPrefix(w.notice, "E149") || !strings.HasSuffix(w.notice, windowDiscards) {
			t.Errorf("捨てている知らせ = %+v", w)
		}
	})
}

// 一覧の窓を待つ間の <Esc> と <C-c> は、それまでに打ったキーを捨てて待ちをやめる。その後のキーは元のバッファで働き、
// 遅れて届いた一覧は画面に出ない。やめた後に頼み直した一覧は開く。
//
// req: FR-461
func TestHelpWaitCancel(t *testing.T) {
	for _, key := range []string{"<Esc>", "<C-c>"} {
		t.Run(key, func(t *testing.T) {
			dir := writeFiles(t, map[string]string{"a.txt": "one\ntwo\nthree\n"})
			h := start(t, Config{WorkDir: dir, Extensions: helpFinderSpecs(t, helpFinderSlow)}, "a.txt")
			h.keys(":help<CR>")
			h.eventually("待ち", func() bool { return h.e.view.windowWait != nil })
			h.keys("dd" + key + "j")
			h.eventually("やめた後", func() bool { return h.e.view.windowWait == nil && h.e.keys.empty() })
			h.settle()
			if got := h.cursor().Line; got != 1 || h.text() != "one\ntwo\nthree" {
				t.Errorf("やめた後: %d 行目、%q", got, h.text())
			}
			h.eventually("遅れて届いた一覧", func() bool { return len(h.e.windowWaiting.waits) == 0 })
			h.e.do(func() {
				if h.floatInLoop() != nil {
					t.Errorf("遅れて届いた一覧が出た: %q", h.floatInLoop().title)
				}
			})
			h.keys(":help<CR>x")
			h.eventually("頼み直した一覧", func() bool {
				return h.floatInLoop() != nil && h.floatInLoop().kind == floatFinder && h.floatInLoop().bs.buf.Text() == "x"
			})
		})
	}
}

// 待つ上限を過ぎたら目次を出し、その後に届いた一覧は、目次を押しのけない。
//
// req: FR-461
func TestHelpWaitLate(t *testing.T) {
	h := start(t, Config{Extensions: helpFinderSpecs(t, helpFinderLate)})
	h.keys(":help<CR>")
	h.eventually("待っている知らせ", func() bool { return h.messageInLoop().Text == helpOpening })
	h.eventually("目次", func() bool { return h.floatInLoop() != nil && h.floatInLoop().title == "ヘルプ: 目次" })
	if msg := h.message(); !strings.Contains(msg, "目次を出しました") {
		t.Errorf("message = %q", msg)
	}
	h.eventually("遅れて届いた一覧", func() bool { return len(h.e.windowWaiting.waits) == 0 })
	h.e.do(func() {
		if h.floatInLoop() == nil || h.floatInLoop().title != "ヘルプ: 目次" {
			t.Errorf("窓 = %+v", h.floatInLoop())
		}
	})
}

// 一覧を開けない :help を記録したマクロは、再生でも目次を出し、続くキーを目次に渡す。
//
// req: FR-461, FR-19
func TestHelpFallbackInMacro(t *testing.T) {
	h := start(t, Config{Extensions: helpFinderSpecs(t, helpFinderRefuse)})
	h.keys("qa:help<CR>")
	h.eventually("目次", func() bool { return h.floatInLoop() != nil && h.floatInLoop().title == "ヘルプ: 目次" })
	h.keys("jj<Esc>ix<Esc>q")
	h.settle()
	h.keys("@a")
	h.settle()
	h.eventually("再生の後", func() bool { return h.floatInLoop() == nil && h.cur().buf.Text() == "xx" })
}

// 待つ間に <Esc> でやめたことも、マクロに記録し、再生では一覧を閉じる。
//
// req: FR-461, FR-05
func TestHelpWaitCancelInMacro(t *testing.T) {
	h := start(t, Config{Extensions: helpFinderSpecs(t, helpFinderSlow)})
	h.keys("qa:help<CR><Esc>ix<Esc>q")
	h.eventually("記録の後", func() bool {
		return h.e.keys.empty() && h.cur().state.Recording() == 0 && len(h.e.windowWaiting.waits) == 0
	})
	h.keys("@a")
	h.settle()
	h.eventually("再生の後", func() bool { return h.floatInLoop() == nil && h.cur().buf.Text() == "xx" })
}

// ヘルプの中で :help を打って一覧から選んだ説明からは、<C-o> で前の説明へ戻れる。
//
// req: FR-460, FR-461
func TestHelpListKeepsTrail(t *testing.T) {
	h := start(t, Config{Extensions: []exthost.Spec{buildFinder(t)}})
	h.keys(":help dd<CR><Tab><CR>")
	if title, _, _ := h.helpAt(); title != "d" {
		t.Fatalf("title = %q", title)
	}
	h.keys(":help<CR>元に戻す")
	h.eventuallyHelpList("元に戻す", "u")
	h.keys("<CR>")
	h.eventually(":help u", func() bool { return h.floatInLoop() != nil && h.floatInLoop().title == "ヘルプ: u" })
	h.keys("<C-o>")
	if title, _, _ := h.helpAt(); title != "d" {
		t.Errorf("1 回目の <C-o>: %q（message %q）", title, h.message())
	}
	h.keys("<C-o>")
	if title, _, _ := h.helpAt(); title != "dd" {
		t.Errorf("2 回目の <C-o>: %q", title)
	}
}
