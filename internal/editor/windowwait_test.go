package editor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/ext/server"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
)

// 窓の待ち（windowwait.go）の隅のテストである。キーと、窓と問いのどちらが先に届いたかで結果が変わるので、時間の長さに頼らず、
// 偽の拡張機能を門のファイルで止めて順序を固定する。:help に固有の動きは helpwait_test.go にある。

// 偽の拡張機能（runHelpFinder）の、門のファイルを使う動き方の名前の始まりである。後に門のパスを続ける。
const (
	// helpFinderGate は、門が開いてから一覧を開く finder.help である。再生中（sync）でなければ、標準のファインダーと同じく、
	// 開く前に応答する。何もせずに応答するコマンド gate.noop と、すぐ応答し、引数を門のパスの後に付けた門が開いてから、引数を見出しにした
	// ファインダーを開くコマンド gate.open も持つ。
	helpFinderGate = "gate:"
	// helpFinderAsk は、コマンド gate.ask にすぐ応答し、門が開いてから 1 行の入力の問いを出す拡張機能である。
	// 受けた答えは、門のパスに .answer を付けたファイルに書く。取り消されたら <cancelled> と書く。
	helpFinderAsk = "ask:"
)

const (
	gateAskCommand  = "gate.ask"
	gateNoopCommand = "gate.noop"
	gateOpenCommand = "gate.open"
)

// gateMode は、門のファイルの中身で選ぶ、finder.help の動き方である。空なら、番号札を付けて窓を開いてから応答する。
type gateMode string

const (
	gateRefuse  gateMode = "refuse"  // 窓を開かずに失敗する
	gateSkip    gateMode = "skip"    // 窓を開かずに成功する
	gateUntoken gateMode = "untoken" // 番号札を付けずに窓を開いてから応答する
	gateAnswer  gateMode = "answer"  // 応答してから、番号札を付けて窓を開く
	gateNear    gateMode = "near"    // 番号札を付けて、フォーカスを取らない窓をカーソルの近くに開いてから応答する

	gatePanePlain gateMode = "pane-plain" // 番号札を付けずに、フォーカスを移して分割するペインを頼んでから応答する
	gatePaneBack  gateMode = "pane-back"  // 番号札を付けて、フォーカスを移さずに分割するペインを頼んでから応答する
	gatePaneClose gateMode = "pane-close" // 番号札を付けて分割するペインを頼み、すぐに閉じてから応答する
)

// waitGate は、門のファイル paths のどれかができるまで待ち、その中身を返す。
func waitGate(paths ...string) (gateMode, error) {
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(2 * time.Millisecond) {
		for _, path := range paths {
			b, err := os.ReadFile(path) //nolint:gosec // G304: テストが渡した一時ディレクトリの中のパスである
			if err == nil {
				return gateMode(b), nil
			}
		}
	}
	return "", errors.New("the gate did not open")
}

// registerGateFinder は、helpFinderGate の finder.help、gate.noop、gate.open を s に登録する。
func registerGateFinder(s *server.Server, gate string) {
	s.Command(gateOpenCommand, func(_ context.Context, _ *server.Buffer, p *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
		var args struct{ Text string }
		_ = json.Unmarshal(p.Args, &args)
		go func() { //nolint:gosec // 応答した後に開くので、問い合わせの ctx でなく、終わらない ctx を使う
			if _, err := waitGate(gate + "." + args.Text); err == nil {
				_, _ = s.OpenPopup(context.Background(), ext.PopupOpenParams{Placement: ext.PopupCenter, Component: ext.ViewComponent{
					Kind: ext.ViewFinder, Title: args.Text + "  1/1",
				}})
			}
		}()
		return ext.CommandExecuteResult{OK: true}, nil
	})
	s.Command(gateNoopCommand, func(context.Context, *server.Buffer, *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
		return ext.CommandExecuteResult{OK: true}, nil
	})
	calls := map[string]int{} // 引数ごとの、呼ばれた回数
	s.CommandAsync(finderHelpCommand, func(_ context.Context, _ *server.Buffer, p *ext.CommandExecuteParams, reply func(ext.CommandExecuteResult, error)) {
		var args struct{ Text string }
		_ = json.Unmarshal(p.Args, &args)
		calls[args.Text]++
		nth := fmt.Sprintf("#%d", calls[args.Text])
		wait, token := p.Sync, p.WindowToken
		if !wait {
			reply(ext.CommandExecuteResult{OK: true}, nil)
		}
		go func() { //nolint:gosec // 応答した後も続けるので、問い合わせの ctx でなく、終わらない ctx を使う
			own := gate
			if args.Text != "" {
				own += "." + args.Text // 引数を付けて呼んだものは、引数ごとの門で止める
			}
			_ = os.WriteFile(own+nth+".asked", nil, 0o600) //nolint:gosec // G703: テストが渡した一時ディレクトリの中のパスである
			mode, err := waitGate(own, own+nth)            // own+"#2" は、同じ引数の 2 回目の呼び出しだけを通す
			popup := ext.PopupOpenParams{Placement: ext.PopupCenter, WindowToken: token, Component: ext.ViewComponent{
				Kind: ext.ViewFinder, Title: helpListTitle + "  1/1", Text: args.Text, Items: []ext.ViewItem{{ID: "0", Label: "dd 行を消す"}},
			}}
			open := err == nil
			switch mode {
			case gateRefuse, gateSkip:
				open = false
			case gateAnswer:
				reply(ext.CommandExecuteResult{OK: true}, nil)
				wait = false
				time.Sleep(20 * time.Millisecond) // 本体が応答を処理するのを待つ
			case gateUntoken:
				popup.WindowToken = ""
			case gateNear:
				popup.Placement, popup.Component = ext.PopupAtCursor, ext.ViewComponent{Kind: ext.ViewText, Text: "近く"}
			case gatePanePlain, gatePaneBack, gatePaneClose:
				open = false
				pane := ext.PaneOpenParams{Focus: mode != gatePaneBack, WindowToken: token, Component: ext.ViewComponent{
					Kind: ext.ViewList, Items: []ext.ViewItem{{ID: "0", Label: "p0"}, {ID: "1", Label: "p1"}},
				}}
				if mode == gatePanePlain {
					pane.WindowToken = ""
				}
				var r ext.PaneOpenResult
				if r, err = s.OpenPane(context.Background(), pane); err == nil && mode == gatePaneClose {
					_ = s.CloseView(r.View)
					err = s.Settle(context.Background())
				}
			}
			if open {
				_, err = s.OpenPopup(context.Background(), popup)
			}
			if wait {
				reply(ext.CommandExecuteResult{OK: err == nil && mode != gateRefuse}, nil)
			}
		}()
	})
}

// registerGateAsk は、helpFinderAsk の gate.ask を s に登録する。番号札を受け取ったら、問いに付け、本体が問いを受け取ってから応答する。
// 引数を付けて呼ぶと、門に引数を続けた別の門（gate.引数）で止まる。
func registerGateAsk(s *server.Server, base string) {
	s.CommandAsync(gateAskCommand, func(_ context.Context, _ *server.Buffer, p *ext.CommandExecuteParams, reply func(ext.CommandExecuteResult, error)) {
		var args struct{ Text string }
		_ = json.Unmarshal(p.Args, &args)
		token, gate := p.WindowToken, base
		if args.Text != "" {
			gate += "." + args.Text
		}
		if token == "" {
			reply(ext.CommandExecuteResult{OK: true}, nil)
			reply = func(ext.CommandExecuteResult, error) {}
		}
		go func() { //nolint:gosec // 応答した後も続けるので、問い合わせの ctx でなく、終わらない ctx を使う
			_ = os.WriteFile(gate+".asked", nil, 0o600) //nolint:gosec // G703: テストが渡した一時ディレクトリの中のパスである
			mode, err := waitGate(gate)
			if mode == gateRefuse {
				_ = s.ShowMessage(ext.MessageWarning, "問えない")
			}
			if mode == gateUntoken {
				token = ""
			}
			if err != nil || mode == gateRefuse {
				reply(ext.CommandExecuteResult{}, nil)
				return
			}
			q, err := s.StartInput(context.Background(), ext.InputAskParams{Title: "名前: ", WindowToken: token})
			reply(ext.CommandExecuteResult{OK: err == nil}, nil)
			if err != nil {
				return
			}
			res, err := q.Answer(context.Background())
			if err != nil {
				return
			}
			answer := res.Value
			if res.Cancelled {
				answer = "<cancelled>"
			}
			_ = os.WriteFile(gate+".answer", []byte(answer), 0o600) //nolint:gosec // G703: テストが渡した一時ディレクトリの中のパスである
		}()
	})
}

// gates は、門のファイルの置き場である。
type gates struct {
	t   *testing.T
	dir string
}

func (g gates) path(name string) string { return filepath.Join(g.dir, name) }

// open は、門 name を開く。
func (g gates) open(name string) { g.t.Helper(); g.openWith(name, "") }

// openWith は、門 name を開き、待っている finder.help を mode のとおりに動かす。書きかけを読まれないように、別の名前で書いてから
// 名前を変える。
func (g gates) openWith(name string, mode gateMode) {
	g.t.Helper()
	tmp := g.path("." + name)
	if err := os.WriteFile(tmp, []byte(mode), 0o600); err != nil {
		g.t.Fatal(err)
	}
	if err := os.Rename(tmp, g.path(name)); err != nil {
		g.t.Fatal(err)
	}
}

// asked は、門 name（"list#1" など、何回目かを付けたもの）で止まる finder.help が、拡張機能に届くまで待つ。
// 続けて頼んだ 2 つのコマンドは、拡張機能に届く順が替わることがあるので、順を決めるテストは、間で呼ぶ。
func (g gates) asked(name string) {
	g.t.Helper()
	if _, err := waitGate(g.path(name) + ".asked"); err != nil {
		g.t.Fatalf("%s: %v", name, err)
	}
}

// answer は、門 ask の問いが受けた答えである。まだ無ければ空である。
func (g gates) answer() string {
	b, _ := os.ReadFile(g.path("ask") + ".answer")
	return string(b)
}

// startGates は、門 list で一覧を開くファインダーと、門 ask で問いを出す拡張機能を持つエディタを、a.txt を開いて起動する。
func startGates(t *testing.T) (*harness, gates) {
	t.Helper()
	g := gates{t: t, dir: t.TempDir()}
	specs := helpFinderSpecs(t, helpFinderGate+g.path("list"))
	specs[0].Manifest.Contributes.Commands = append(specs[0].Manifest.Contributes.Commands, ext.Contribution{ID: gateNoopCommand}, ext.Contribution{ID: gateOpenCommand})
	ask := helpFinderSpecs(t, helpFinderAsk+g.path("ask"))[0]
	ask.Manifest.ID = "gate"
	ask.Manifest.Activation = []ext.Activation{{On: ext.ActivationCommand, ID: gateAskCommand}}
	ask.Manifest.Contributes = ext.Contributes{Commands: []ext.Contribution{{ID: gateAskCommand}}}
	dir := writeFiles(t, map[string]string{"a.txt": "one\ntwo\nthree\n"})
	// 待つ上限は、起動の期限のほうが長ければそちらになる。負荷で遅れても、門を開く前に待ちが終わらないように長くしておく。
	return start(t, Config{WorkDir: dir, Extensions: append(specs, ask), StartSyncTimeout: time.Minute}, "a.txt"), g
}

// arrived は、端末から送ったキーが、すべてイベントループの列に届くまで待つ。処理し終えるまでは待たない。
func (h *harness) arrived() {
	h.t.Helper()
	h.eventually("キーが列に届くこと", func() bool { return h.e.forwarded.Load() == h.sent })
}

// asked は、拡張機能の問いを出しているかを返す。イベントループの goroutine で呼ぶ。
func (h *harness) asked() bool { return h.e.activeChoice() != nil }

// finderInput は、client c が出しているファインダーの入力の中身を返す。出していなければ ok が偽である。イベントループの goroutine で呼ぶ。
func (h *harness) finderInput(c *clientView) (text string, ok bool) {
	f := h.e.viewOf(c).float
	if f == nil || f.kind != floatFinder {
		return "", false
	}
	return f.bs.buf.Text(), true
}

// 一覧の窓を待つ間に、ほかの拡張機能が問いを出したら、それまでに打ったキーは捨て、問いの答えにしない。
// 問いが出た後のキーは問いの答えになり、答えた後のキーは、また一覧へ渡すために残す。
//
// req: FR-461
func TestWindowWaitOtherQuestion(t *testing.T) {
	h, g := startGates(t)
	h.keys(":" + gateAskCommand + "<CR>")
	h.settle()
	h.keys(":help<CR>")
	h.eventually("待ち", func() bool { return h.e.view.windowWait != nil })
	h.keys("dd")
	h.arrived()
	g.open("ask")
	h.eventually("問い", h.asked)
	if msg := h.message(); !strings.Contains(msg, "捨てました") {
		t.Errorf("捨てた知らせ = %q", msg)
	}
	h.keys("ok<CR>")
	h.eventually("一覧が出る前の答え", func() bool { return g.answer() != "" })
	if got := g.answer(); got != "ok" {
		t.Errorf("問いの答え = %q", got)
	}
	h.keys("abc")
	h.arrived()
	h.e.do(func() {
		if h.e.view.windowWait == nil {
			t.Error("問いに答えたら、一覧の待ちが終わった")
		}
	})
	g.open("list")
	h.eventually("一覧の入力", func() bool { s, ok := h.finderInput(h.e.view); return ok && s == "abc" && h.e.keys.empty() })
	if got := h.bufferText("a.txt"); got != "one\ntwo\nthree" {
		t.Errorf("元のバッファ = %q", got)
	}
}

// 一覧の窓を待つ間に出た問いへの <Esc> と <C-c> は、問いだけを取り消し、一覧の待ちは続ける。
//
// req: FR-461, FR-275
func TestWindowWaitQuestionCancel(t *testing.T) {
	for _, key := range []string{"<Esc>", "<C-c>"} {
		t.Run(key, func(t *testing.T) {
			h, g := startGates(t)
			h.keys(":" + gateAskCommand + "<CR>")
			h.settle()
			h.keys(":help<CR>")
			h.eventually("待ち", func() bool { return h.e.view.windowWait != nil })
			g.open("ask")
			h.eventually("問い", h.asked)
			h.keys(key)
			h.eventually("取り消しの答え", func() bool { return g.answer() == "<cancelled>" })
			h.keys("x")
			g.open("list")
			h.eventually("一覧の入力", func() bool { s, ok := h.finderInput(h.e.view); return ok && s == "x" })
		})
	}
}

// 一覧の窓を待つ間に、別の client が同じ拡張機能を呼んでも、一覧は :help を実行した client に出て、残したキーを受ける。
//
// req: FR-461
func TestWindowWaitOtherClient(t *testing.T) {
	h, g := startGates(t)
	b := h.attach(ClientInfo{ID: 2, Pane: "%9"})
	h.keys(":help<CR>dd")
	h.eventually("待ち", func() bool { return h.clients()[0].windowWait != nil })
	h.arrived()
	b.keys(":" + gateNoopCommand + "<CR>")
	h.eventually("別の client が呼んだこと", func() bool { return h.e.extClient["finder"] == h.clientOf(b.term) })
	g.open("list")
	h.eventually("一覧の入力", func() bool { s, ok := h.finderInput(h.clients()[0]); return ok && s == "dd" })
	h.e.do(func() {
		if _, ok := h.finderInput(h.clientOf(b.term)); ok {
			t.Error("一覧が、別の client に出た")
		}
	})
	if got := h.bufferText("a.txt"); got != "one\ntwo\nthree" {
		t.Errorf("元のバッファ = %q", got)
	}
}

// 一覧も代わりのものも出せずに待ちを終えたら（E149）、続けて打ったキーも、<Esc> か <CR> まで捨てて知らせる。その後のキーは働く。
// 捨てる間を過ぎてから打ったキーは捨てない。
//
// req: FR-461
func TestWindowWaitFailedDiscards(t *testing.T) {
	const text = "one\ntwo\nthree"
	for _, end := range []string{"<CR>", "<Esc>"} {
		t.Run(end, func(t *testing.T) {
			dir := writeFiles(t, map[string]string{"a.txt": text + "\n"})
			h := start(t, Config{WorkDir: dir, Extensions: helpFinderSpecs(t, helpFinderRefuse)}, "a.txt")
			// 負荷で遅れても捨てる間が切れないように、捨てる間を長くしておく。
			h.e.do(func() { h.e.withdrawWindow = time.Minute })
			h.keys(":help 置換<CR>")
			h.eventually("E149", func() bool { return h.e.view.windowWait == nil && strings.HasPrefix(h.messageInLoop().Text, "E149") })
			for what, send := range map[string]func(string){"キー": h.keys, "貼り付け": h.paste} {
				h.e.do(func() { h.setMessageInLoop(noMessage) })
				send("dd")
				h.settle()
				if got := h.text(); got != text {
					t.Errorf("待ちが終わった後の%sで編集した: %q", what, got)
				}
				if msg := h.message(); !strings.HasPrefix(msg, "E149") || !strings.HasSuffix(msg, windowDiscards) {
					t.Errorf("%sの後の message = %q", what, msg)
				}
			}
			h.keys(end)
			h.settle()
			if msg := h.message(); !strings.Contains(msg, "捨てました") {
				t.Errorf("%s の後の message = %q", end, msg)
			}
			h.keys("dd")
			h.settle()
			if got := h.text(); got != "two\nthree" {
				t.Errorf("捨て終えた後の dd = %q", got)
			}
		})
	}
	t.Run("間を過ぎた後", func(t *testing.T) {
		dir := writeFiles(t, map[string]string{"a.txt": text + "\n"})
		h := start(t, Config{WorkDir: dir, Extensions: helpFinderSpecs(t, helpFinderRefuse)}, "a.txt")
		h.e.do(func() { h.e.withdrawWindow = time.Nanosecond })
		h.keys(":help 置換<CR>")
		h.eventually("E149", func() bool { return h.e.view.windowWait == nil && strings.HasPrefix(h.messageInLoop().Text, "E149") })
		h.keys("dd")
		h.settle()
		if got := h.text(); got != "two\nthree" {
			t.Errorf("間を過ぎた後の dd = %q", got)
		}
	})
}

// キーを捨てている間は client ごとに持つ。A の :help が E149 で終わっても、B が取り下げられた問いに向けて打つキーを捨て続け、
// B がキーを打っても、A が続けて打つキーを捨て続ける。
//
// req: FR-461, FR-275
func TestDiscardPerClient(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "a1\na2\n", "b.txt": "b1\nb2\n"})
	h := start(t, Config{WorkDir: dir, Extensions: append(fakeSpecs(t), helpFinderSpecs(t, helpFinderRefuse)...)}, "a.txt")
	b := h.attach(ClientInfo{ID: 2, Files: []string{filepath.Join(dir, "b.txt")}})
	h.e.do(func() { h.e.withdrawWindow = time.Minute })

	b.keys(":fake.inputcancel<CR>")
	h.eventually("B の問い", h.asked)
	b.keys("le")
	h.eventually("B の問いの取り下げ", func() bool { return !h.asked() && h.clientOf(b.term).withdrawn != nil })
	h.keys(":help 置換<CR>")
	h.eventually("A の E149", func() bool { c := h.clients()[0]; return c.windowWait == nil && c.withdrawn != nil })
	b.keys("ddx")
	h.settle()
	if got := h.bufferText("b.txt"); got != "b1\nb2" {
		t.Errorf("A の E149 の後の、B の取り下げられた問いへのキー: b.txt = %q", got)
	}
	h.keys("dd")
	h.settle()
	if got := h.bufferText("a.txt"); got != "a1\na2" {
		t.Errorf("B がキーを打った後の、A の一覧へのキー: a.txt = %q", got)
	}
	// 片方を <Esc> で終えても、もう片方は続く。
	b.keys("<Esc>x")
	h.settle()
	h.keys("dd")
	h.settle()
	if a, b := h.bufferText("a.txt"), h.bufferText("b.txt"); a != "a1\na2" || b != "1\nb2" {
		t.Errorf("B だけを終えた後: a.txt = %q, b.txt = %q", a, b)
	}
}

// E149 の後のホイールは処理するが、続けて打つキーを捨てるのは終えない。
//
// req: FR-461
func TestDiscardAfterWheel(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "one\ntwo\n"})
	h := start(t, Config{WorkDir: dir, Extensions: helpFinderSpecs(t, helpFinderRefuse)}, "a.txt")
	h.e.do(func() { h.e.withdrawWindow = time.Minute })
	h.keys(":help 置換<CR>")
	h.eventually("E149", func() bool { return h.e.view.windowWait == nil && h.e.view.withdrawn != nil })
	h.mouse("<ScrollWheelDown>", 2, 1)
	h.keys("dd")
	h.settle()
	if got := h.text(); got != "one\ntwo" {
		t.Errorf("ホイールの後の dd = %q", got)
	}
}

// 問いに答えている途中で待ちが E149 で終わっても、答えのキーと、答えた後のキーは捨てない。
//
// req: FR-461, FR-275
func TestWindowWaitFailsDuringQuestion(t *testing.T) {
	h, g := startGates(t)
	h.keys(":" + gateAskCommand + "<CR>")
	h.settle()
	h.keys(":help 置換<CR>")
	h.eventually("待ち", func() bool { return h.e.view.windowWait != nil })
	g.open("ask")
	h.eventually("問い", h.asked)
	h.keys("ab")
	h.settle()
	h.e.do(func() {
		c := h.e.view
		for _, k := range editcmd.MustParseKeys("cd") {
			h.e.keys.push(keyInput{c: c, key: k})
		}
		h.e.failWindowWait(c.windowWait, exthost.ErrTimeout)
	})
	h.keys("e<CR>")
	h.eventually("答え", func() bool { return g.answer() != "" })
	if got := g.answer(); got != "abcde" {
		t.Errorf("問いの答え = %q", got)
	}
	h.keys("dd")
	h.settle()
	if got := h.bufferText("a.txt"); got != "two\nthree" {
		t.Errorf("答えた後の dd = %q", got)
	}
}

// 問いが届いた時点で、列にまだ処理していない <Esc> か <C-c> があれば、キーを捨てるだけでなく、待ちもやめる。
//
// req: FR-461
func TestWindowWaitCancelledBeforeQuestion(t *testing.T) {
	for _, interrupt := range []bool{false, true} {
		h, g := startGates(t)
		h.keys(":help<CR>")
		h.eventually("待ち", func() bool { return h.e.view.windowWait != nil })
		h.e.do(func() {
			// キーと問いが同時に届いた場合を、イベントループの 1 回の処理の中で作る。
			c := h.e.view
			if interrupt {
				h.e.keys.pushInterrupt(keyInput{c: c, key: interruptKey}, &h.e.interrupt, &c.intr)
			} else {
				h.e.keys.push(keyInput{c: c, key: editcmd.Esc})
			}
			h.e.enqueueQuestion("gate", &extQuestion{input: &exthost.InputAskRequest{}})
			if c.windowWait != nil {
				t.Errorf("<C-c>=%v: 待ちをやめていない", interrupt)
			}
			if h.e.interrupt.Load() || c.intr.Load() {
				t.Errorf("<C-c>=%v: 中断の印が残った", interrupt)
			}
		})
		g.open("list")
		h.eventually("遅れて届いた一覧", func() bool { return len(h.e.windowWaits) == 0 })
		if fi, ok := h.float(); ok {
			t.Errorf("<C-c>=%v: やめた一覧が出た: %+v", interrupt, fi)
		}
	}
}

// 前の問いに答えた後に、次の問いのために取っておいたキー（FR-308）は、窓を待つ間でも、同じ拡張機能の次の問いの入力になる。
//
// req: FR-308
func TestWindowWaitKeepsAskGap(t *testing.T) {
	h, _ := startGates(t)
	h.keys(":help<CR>")
	h.eventually("待ち", func() bool { return h.e.view.windowWait != nil })
	h.e.do(func() {
		h.e.useClient(h.e.view)
		for _, k := range editcmd.MustParseKeys("xy") {
			h.e.keys.push(keyInput{c: h.e.view, key: k})
		}
		h.e.askGapWindow = time.Minute
		h.e.startAskGap("gate")
		h.e.enqueueQuestion("gate", &extQuestion{input: &exthost.InputAskRequest{}})
	})
	h.eventually("次の問いの入力", func() bool { q := h.e.activeChoice(); return q != nil && q.text == "xy" })
}

// 待ちを何も出せずに終えるときに、列にまだ処理していない <C-c> があれば、捨てるだけでなく印も下ろす。印が残ると、次の拡張機能の
// 問い合わせが、利用者の打っていない <C-c> で中断する。
//
// req: FR-461
func TestWindowWaitFailedClearsInterrupt(t *testing.T) {
	h, _ := startGates(t)
	h.keys(":help 置換<CR>")
	h.eventually("待ち", func() bool { return h.e.view.windowWait != nil })
	h.e.do(func() {
		c := h.e.view
		h.e.keys.pushInterrupt(keyInput{c: c, key: interruptKey}, &h.e.interrupt, &c.intr)
		h.e.failWindowWait(c.windowWait, exthost.ErrTimeout)
		if h.e.interrupt.Load() || c.intr.Load() || !h.e.keys.empty() {
			t.Errorf("中断の印 = %v、%v、残ったキーの有無 = %v", h.e.interrupt.Load(), c.intr.Load(), !h.e.keys.empty())
		}
	})
}

// 窓は、頼んだ順に、待っている client に出す。client の繋いだ順ではない。頼んだものと違う見出しの窓は、待ちの窓とみなさない。
//
// req: FR-461
func TestWindowForOrder(t *testing.T) {
	h, _ := startGates(t)
	b := h.attach(ClientInfo{ID: 2, Pane: "%9"})
	b.keys(":help<CR>")
	h.eventually("2 つ目の client の待ち", func() bool { return h.clientOf(b.term).windowWait != nil })
	h.keys(":help<CR>")
	h.eventually("1 つ目の client の待ち", func() bool { return h.clients()[0].windowWait != nil })
	h.e.do(func() {
		list := ext.ViewComponent{Kind: ext.ViewFinder, Title: helpListTitle + "  1/1"}
		w := h.e.windowFor("finder", &list)
		if w == nil || w.c != h.clientOf(b.term) || h.e.windowClient("finder", w) != w.c {
			t.Errorf("一覧の宛先が、先に頼んだ client でない: %+v", w)
		}
		files := ext.ViewComponent{Kind: ext.ViewFinder, Title: "ファイル  1/1"}
		if w := h.e.windowFor("finder", &files); w != nil {
			t.Errorf("ほかのファインダーを、待っている一覧とみなした: %+v", w)
		}
	})
}

// 標準のファインダーに代わる拡張機能が、違う見出しの一覧を出しても、:help の直後に打ったキーはその一覧に入る。窓を開いてから応答しても、
// 応答してから開いても、開いて応答しなくても（期限で待ちを終える）同じである。
//
// req: FR-461
func TestHelpOtherFinderTitle(t *testing.T) {
	for _, how := range []string{helpFinderFast, helpFinderSlow, helpFinderAnswerSlow, helpFinderOpenHang} {
		for _, word := range []string{"", "置換"} {
			t.Run(how+"、"+word, func(t *testing.T) {
				t.Parallel()
				dir := writeFiles(t, map[string]string{"a.txt": "one\ntwo\n"})
				cfg := Config{WorkDir: dir, Extensions: helpFinderSpecs(t, helpFinderPlain+how)}
				if how != helpFinderOpenHang {
					cfg.StartSyncTimeout = time.Minute // 期限で終わったものを、応答で終わったものと取り違えない
				}
				h := start(t, cfg, "a.txt")
				h.keys(strings.TrimSuffix(":help "+word, " ") + "<CR>ddabc")
				h.eventually("一覧の入力", func() bool {
					s, ok := h.finderInput(h.e.view)
					return ok && s == word+"ddabc" && h.e.view.windowWait == nil
				})
				if got := h.bufferText("a.txt"); got != "one\ntwo" {
					t.Errorf("元のバッファ = %q", got)
				}
			})
		}
	}
}

// 違う見出しの一覧が出た後、応答を待つ間の <Esc> は、その一覧を閉じる。
//
// req: FR-461
func TestHelpOtherFinderTitleCancel(t *testing.T) {
	h := start(t, Config{Extensions: helpFinderSpecs(t, helpFinderPlain+helpFinderOpenHang), StartSyncTimeout: time.Minute})
	h.keys(":help<CR>")
	h.eventually("一覧", func() bool { _, ok := h.finderInput(h.e.view); return ok && h.e.view.windowWait != nil })
	h.keys("<Esc>")
	h.eventually("閉じた一覧", func() bool { return h.floatInLoop() == nil && h.e.view.windowWait == nil })
}

// 前に頼んだほかのファインダー（<Space>ff）の窓が、:help の一覧より先に届いても、残したキーは渡さず、後から出た一覧に渡す。
// 見出しで見分けられない一覧でも、先に開いた窓とは取り違えない。
//
// req: FR-461
func TestWindowWaitEarlierFinder(t *testing.T) {
	// waitTitle は、見出しが title で始まるファインダーが出るまで待ち、待ちが続いているかを返す。
	waitTitle := func(h *harness, title string) (waiting bool) {
		t.Helper()
		h.eventually("見出し "+title, func() bool {
			waiting = h.e.view.windowWait != nil
			_, ok := h.finderInput(h.e.view)
			return ok && strings.HasPrefix(h.floatInLoop().title, title)
		})
		return waiting
	}
	input := func(h *harness) (s string) {
		h.e.do(func() { s, _ = h.finderInput(h.e.view) })
		return s
	}

	h, g := startGates(t)
	h.keys(":" + gateOpenCommand + " Files<CR>")
	h.settle()
	h.keys(":help<CR>dd")
	h.eventually("待ち", func() bool { return h.e.view.windowWait != nil })
	h.arrived()
	g.open("list.Files")
	if waiting, s := waitTitle(h, "Files"), input(h); !waiting || s != "" {
		t.Errorf("先に届いた窓: 待ち = %v、入力 = %q", waiting, s)
	}
	g.open("list")
	waitTitle(h, helpListTitle)
	h.eventually("一覧の入力", func() bool { s, _ := h.finderInput(h.e.view); return s == "dd" })

	h, g = startGates(t)
	h.keys(":" + gateOpenCommand + " Files<CR>:" + gateOpenCommand + " Help<CR>")
	h.settle()
	h.keys(":help<CR>dd")
	h.eventually("待ち", func() bool { return h.e.view.windowWait != nil })
	h.arrived()
	for _, title := range []string{"Files", "Help"} {
		g.open("list." + title)
		if waiting, s := waitTitle(h, title), input(h); !waiting || s != "" {
			t.Errorf("応答の前の窓 %s: 待ち = %v、入力 = %q", title, waiting, s)
		}
	}
	h.e.do(func() {
		// 見出しの違う一覧（Help）を開いた後に、成功の応答が届いたことにする。
		w := h.e.view.windowWait
		w.answered = true
		h.e.settleWindow(w)
	})
	h.eventually("後に開いた一覧の入力", func() bool {
		s, ok := h.finderInput(h.e.view)
		return ok && s == "dd" && strings.HasPrefix(h.floatInLoop().title, "Help") && h.e.view.windowWait == nil
	})
}

// 待っている client が終わったら、遅れて届いた一覧を、残った client に出さない。
//
// req: FR-461
func TestWindowWaitClientGone(t *testing.T) {
	h, g := startGates(t)
	b := h.attach(ClientInfo{ID: 2, Pane: "%9"})
	b.keys(":help<CR>")
	h.eventually("待ち", func() bool { return h.clientOf(b.term).windowWait != nil })
	b.term.closeInput()
	h.eventually("client の終わり", func() bool { return len(h.clients()) == 1 })
	g.open("list")
	h.eventually("遅れて届いた一覧", func() bool { return len(h.e.windowWaits) == 0 })
	if fi, ok := h.float(); ok {
		t.Errorf("終わった client の一覧が出た: %+v", fi)
	}
}

// 一覧の代わりに目次を出すときも、待つ間のマウスの出来事は捨てる。
//
// req: FR-461
func TestWindowWaitFallbackDropsMouse(t *testing.T) {
	h, _ := startGates(t)
	h.keys(":help<CR>")
	h.eventually("待ち", func() bool { return h.e.view.windowWait != nil })
	h.e.do(func() {
		c := h.e.view
		h.e.keys.push(keyInput{c: c, key: editcmd.MustParseKeys("<LeftMouse>")[0], mouseRow: 3, mouseCol: 2})
		h.e.keys.push(keyInput{c: c, key: editcmd.Rune('j')})
		h.e.failWindowWait(c.windowWait, exthost.ErrTimeout)
	})
	h.eventually("目次の中の j", func() bool {
		f := h.floatInLoop()
		return f != nil && f.title == "ヘルプ: 目次" && f.bs.state.Cursor().Line == 1
	})
	h.e.do(func() {
		if h.e.view.mouse.ok {
			t.Errorf("待つ間のマウスの出来事を処理した: %+v", h.e.view.mouse)
		}
	})
}

// 一覧の窓を待つ間のマウスの出来事は、一覧が出たときに捨てる。位置が、一覧が出る前の画面のものだからである。
//
// req: FR-461
func TestWindowWaitDropsMouse(t *testing.T) {
	h, g := startGates(t)
	h.keys(":help<CR>a")
	h.eventually("待ち", func() bool { return h.e.view.windowWait != nil })
	for _, k := range editcmd.MustParseKeys("<LeftMouse><LeftRelease>") {
		h.term.in <- TermEvent{Key: k, MouseRow: 3, MouseCol: 2}
		h.sent++
	}
	h.keys("b")
	h.arrived()
	g.open("list")
	h.eventually("一覧の入力", func() bool { s, ok := h.finderInput(h.e.view); return ok && s == "ab" && h.e.keys.empty() })
	h.e.do(func() {
		if h.e.view.mouse.ok {
			t.Errorf("待つ間のマウスの出来事を処理した: %+v", h.e.view.mouse)
		}
	})
}
