package editor

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/ext/server"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
)

// 窓の待ち（windowwait.go）の隅のテストである。キーと、窓と問いのどちらが先に届いたかで結果が変わるので、時間の長さに頼らず、
// 偽の拡張機能を門のファイルで止めて順序を固定する。:help に固有の動きは helpwait_test.go にある。

// 偽の拡張機能（runHelpFinder）の、門のファイルを使う動き方の名前の始まりである。後に門のパスを続ける。
const (
	// helpFinderGate は、門が開いてから一覧を開く finder.help である。再生中（sync）でなければ、標準のファインダーと同じく、
	// 開く前に応答する。何もせずに応答するコマンド gate.noop も持つ。
	helpFinderGate = "gate:"
	// helpFinderAsk は、コマンド gate.ask にすぐ応答し、門が開いてから 1 行の入力の問いを出す拡張機能である。
	// 受けた答えは、門のパスに .answer を付けたファイルに書く。取り消されたら <cancelled> と書く。
	helpFinderAsk = "ask:"
)

const (
	gateAskCommand  = "gate.ask"
	gateNoopCommand = "gate.noop"
)

// waitGate は、門のファイル path ができるまで待つ。
func waitGate(path string) error {
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(2 * time.Millisecond) {
		if _, err := os.Stat(path); err == nil { //nolint:gosec // G703: テストが渡した一時ディレクトリの中のパスである
			return nil
		}
	}
	return errors.New("the gate did not open")
}

// registerGateFinder は、helpFinderGate の finder.help と gate.noop を s に登録する。
func registerGateFinder(s *server.Server, gate string) {
	s.Command(gateNoopCommand, func(context.Context, *server.Buffer, *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
		return ext.CommandExecuteResult{OK: true}, nil
	})
	s.CommandAsync(finderHelpCommand, func(_ context.Context, _ *server.Buffer, p *ext.CommandExecuteParams, reply func(ext.CommandExecuteResult, error)) {
		var args struct{ Text string }
		_ = json.Unmarshal(p.Args, &args)
		wait := p.Sync
		if !wait {
			reply(ext.CommandExecuteResult{OK: true}, nil)
		}
		go func() { //nolint:gosec // 応答した後も続けるので、問い合わせの ctx でなく、終わらない ctx を使う
			err := waitGate(gate)
			if err == nil {
				_, err = s.OpenPopup(context.Background(), ext.PopupOpenParams{Placement: ext.PopupCenter, Component: ext.ViewComponent{
					Kind: ext.ViewFinder, Title: helpListTitle + "  1/1", Text: args.Text, Items: []ext.ViewItem{{ID: "0", Label: "dd 行を消す"}},
				}})
			}
			if wait {
				reply(ext.CommandExecuteResult{OK: err == nil}, nil)
			}
		}()
	})
}

// registerGateAsk は、helpFinderAsk の gate.ask を s に登録する。
func registerGateAsk(s *server.Server, gate string) {
	s.Command(gateAskCommand, func(context.Context, *server.Buffer, *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
		go func() { //nolint:gosec // 応答した後に問いを出すので、問い合わせの ctx でなく、終わらない ctx を使う
			if waitGate(gate) != nil {
				return
			}
			res, err := s.AskInput(context.Background(), ext.InputAskParams{Title: "名前: "})
			if err != nil {
				return
			}
			answer := res.Value
			if res.Cancelled {
				answer = "<cancelled>"
			}
			_ = os.WriteFile(gate+".answer", []byte(answer), 0o600) //nolint:gosec // G703: テストが渡した一時ディレクトリの中のパスである
		}()
		return ext.CommandExecuteResult{OK: true}, nil
	})
}

// gates は、門のファイルの置き場である。
type gates struct {
	t   *testing.T
	dir string
}

func (g gates) path(name string) string { return filepath.Join(g.dir, name) }

// open は、門 name を開く。
func (g gates) open(name string) {
	g.t.Helper()
	if err := os.WriteFile(g.path(name), nil, 0o600); err != nil {
		g.t.Fatal(err)
	}
}

// answer は、門 name の問いが受けた答えである。まだ無ければ空である。
func (g gates) answer(name string) string {
	b, _ := os.ReadFile(g.path(name) + ".answer")
	return string(b)
}

// startGates は、門 list で一覧を開くファインダーと、門 ask で問いを出す拡張機能を持つエディタを、a.txt を開いて起動する。
func startGates(t *testing.T) (*harness, gates) {
	t.Helper()
	g := gates{t: t, dir: t.TempDir()}
	specs := helpFinderSpecs(t, helpFinderGate+g.path("list"))
	specs[0].Manifest.Contributes.Commands = append(specs[0].Manifest.Contributes.Commands, ext.Contribution{ID: gateNoopCommand})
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
	h.eventually("一覧が出る前の答え", func() bool { return g.answer("ask") != "" })
	if got := g.answer("ask"); got != "ok" {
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
			h.eventually("取り消しの答え", func() bool { return g.answer("ask") == "<cancelled>" })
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
			h.keys("dd")
			h.paste("dd")
			h.settle()
			if got := h.text(); got != text {
				t.Errorf("待ちが終わった後のキーで編集した: %q", got)
			}
			if msg := h.message(); !strings.HasPrefix(msg, "E149") || !strings.Contains(msg, "捨てます") {
				t.Errorf("message = %q", msg)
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
