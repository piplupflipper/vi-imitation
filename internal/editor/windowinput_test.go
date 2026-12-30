package editor

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/ext/server"
	"github.com/piplupflipper/vi-imitation/internal/config"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
)

// 入力の行を開くと宣言したコマンドと、一覧を開く本体の操作のテストである（windowinput.go。FR-529、FR-530）。

// helpFinderList は、門が開いてから、本体の操作 references に応答する拡張機能である。後に門のパスを続ける。
// コマンドラインから付けた引数で、応答を選ぶ（registerGateList）。
const helpFinderList = "references:"

// registerGateList は、helpFinderList の references を s に登録する。引数が many なら番号札を付けて一覧を開き、one ならバッファの
// 3 行目への移動を応答し、open:<パス> ならそのファイルへの移動を応答し、edit なら編集を応答し、none なら知らせて失敗する。
func registerGateList(s *server.Server, gate string) {
	s.ProviderAsync(ext.OpReferences, func(_ context.Context, _ *server.Buffer, p *ext.ProviderInvokeParams, reply func(ext.ProviderInvokeResult, error)) {
		var args ext.ProviderArgs
		_ = json.Unmarshal(p.Args, &args)
		sync, token, buf, version := p.Sync, p.WindowToken, p.Buffer, p.Version
		go func() { //nolint:gosec // 応答した後も続けるので、問い合わせの ctx でなく、終わらない ctx を使う
			if _, err := waitGate(gate); err != nil {
				reply(ext.ProviderInvokeResult{}, err)
				return
			}
			path, other := strings.CutPrefix(args.Text, "open:")
			if other {
				reply(ext.ProviderInvokeResult{OK: true, Open: &ext.EditorOpenParams{Path: path, Focus: true}}, nil)
				return
			}
			switch args.Text {
			case "many":
				_, err := s.OpenPopup(context.Background(), ext.PopupOpenParams{Placement: ext.PopupCenter, WindowToken: token, Component: ext.ViewComponent{
					Kind: ext.ViewFinder, Title: "参照", Items: []ext.ViewItem{{ID: "0", Label: "a"}},
				}})
				reply(ext.ProviderInvokeResult{OK: err == nil && sync}, nil)
			case "one":
				reply(ext.ProviderInvokeResult{OK: true, Open: &ext.EditorOpenParams{Buffer: &buf, Position: &ext.Position{Line: 2}, Focus: true}}, nil)
			case "edit":
				reply(ext.ProviderInvokeResult{OK: true, Transaction: &ext.Transaction{BaseVersion: version, Edits: []ext.Edit{{Text: "x"}}}}, nil)
			default:
				_ = s.ShowMessage(ext.MessageInfo, "参照が見つからない")
				reply(ext.ProviderInvokeResult{}, nil)
			}
		}()
	})
}

// startInputGate は、門 ask が開いてから問いを出す、opens に input を書いた gate.ask を持つエディタを、a.txt を開いて起動し、
// タイマーを偽物に差し替える。
func startInputGate(t *testing.T, keymap map[string]map[string]string) (*harness, gates, *fakeTimers) {
	t.Helper()
	g := gates{t: t, dir: t.TempDir()}
	spec := helpFinderSpecs(t, helpFinderAsk+g.path("ask"))[0]
	spec.Manifest.ID = "gate"
	spec.Manifest.Activation = []ext.Activation{{On: ext.ActivationCommand, ID: gateAskCommand}}
	spec.Manifest.Contributes = ext.Contributes{Commands: []ext.Contribution{{ID: gateAskCommand, Opens: ext.OpensInput}}}
	dir := writeFiles(t, map[string]string{"a.txt": opensText + "\n"})
	h := start(t, Config{WorkDir: dir, Keymap: keymap, Extensions: []exthost.Spec{spec}}, "a.txt")
	ft := &fakeTimers{}
	h.e.do(func() { h.e.afterFunc = ft.after })
	return h, g, ft
}

// waitAnswer は、問いの入力が want になり、残したキーが無くなるまで待つ。
func (h *harness) waitAnswer(want string) {
	h.t.Helper()
	h.eventually(fmt.Sprintf("問いの入力 %q", want), func() bool {
		q := h.e.activeChoice()
		return q != nil && q.text == want && h.e.keys.empty() && h.e.view.windowWait == nil
	})
}

// 入力の行を開くと宣言したコマンドの直後に打ったキー、貼り付け、割り当ての右辺の続きは、問いの答えになり、元のバッファを変えない。
//
// req: FR-529
func TestOpensInputHoldsKeys(t *testing.T) {
	h, g, _ := startInputGate(t, map[string]map[string]string{"normal": {"<F2>": ":" + gateAskCommand + "<CR>ab", "<F2>xq": "dd"}})
	h.keys("<F2>xdead")
	h.paste(" code?")
	h.eventually("待ち", func() bool { return h.e.view.windowWait != nil })
	h.arrived()
	h.checkText()
	g.open("ask")
	h.waitAnswer("abxdead code?")
	// 拡張機能は、本体が問いを受け取ってから、答えを待たずに応答する。
	h.eventually("応答", func() bool { return h.unanswered() == 0 })
	h.keys("!<CR>")
	h.eventually("答え", func() bool { return g.answer() == "abxdead code?!" })
	h.checkText()
}

// 待つ間の <Esc> と <C-c> は、それまでのキーを捨てて待ちをやめる。後のキーは元のバッファで働き、遅れて届いた問いは、出さずに取り消す。
//
// req: FR-529
func TestOpensInputCancel(t *testing.T) {
	for _, key := range []string{"<Esc>", "<C-c>"} {
		t.Run(key, func(t *testing.T) {
			h, g, _ := startInputGate(t, nil)
			h.keys(":" + gateAskCommand + "<CR>")
			h.eventually("待ち", func() bool { return h.e.view.windowWait != nil })
			h.keys("dd" + key + "j")
			h.eventually("やめた後の j", func() bool { return h.e.view.windowWait == nil && h.cur().state.Cursor().Line == 1 })
			g.open("ask")
			h.eventually("取り消しの答え", func() bool { return g.answer() == "<cancelled>" })
			h.e.do(func() {
				if h.e.activeChoice() != nil {
					t.Error("やめたコマンドの問いを出した")
				}
			})
			h.checkText()
		})
	}
}

// やめたコマンドの直後に頼み直すと、問いがどちらの順で届いても、頼み直した問いだけを出し、残したキーは、その答えになる。
//
// req: FR-529
func TestOpensInputAskAgain(t *testing.T) {
	for _, first := range []string{"a", "b"} {
		t.Run("先に届く問い="+first, func(t *testing.T) {
			h, g, _ := startInputGate(t, nil)
			h.keys(":" + gateAskCommand + " a<CR>")
			h.eventually("待ち", func() bool { return h.e.view.windowWait != nil })
			h.keys("<Esc>:" + gateAskCommand + " b<CR>dd")
			h.eventually("頼み直した待ち", func() bool { return h.e.view.windowWait != nil && len(h.e.windowWaiting.tokens) == 2 })
			h.arrived()
			cancelled := func() {
				g.open("ask.a")
				h.eventually("やめた問いの応答", func() bool { return h.unanswered() <= 1 })
			}
			if first == "a" {
				cancelled()
			}
			g.open("ask.b")
			h.waitAnswer("dd")
			if first == "b" {
				cancelled()
			}
			h.e.do(func() {
				if n := len(h.e.extAsk.choices); n != 1 {
					t.Errorf("問いの数 = %d, want 1", n)
				}
			})
			h.checkText()
		})
	}
}

// 問いが上限までに届かなければ、残したキーを捨てて知らせ、その後のキーは元のバッファで働く。後から届いた問いは、頼んだ client に出す。
//
// req: FR-529
func TestOpensInputLimit(t *testing.T) {
	h, g, ft := startInputGate(t, nil)
	h.keys(":" + gateAskCommand + "<CR>dd")
	h.eventually("待ち", func() bool { return h.e.view.windowWait != nil })
	h.arrived()
	g.asked("ask") // 起動中に下の x でバッファが変わると、起動の後に届くコマンドは、古いバージョンなので断られる
	ft.fire(ft.limit(t))
	h.settle()
	h.checkText()
	if msg := h.message(); !strings.Contains(msg, "入力の行が、2s 待っても出ませんでした") || !strings.Contains(msg, "捨てました") {
		t.Errorf("message = %q", msg)
	}
	h.keys("x")
	h.settle()
	if got := h.bufferText("a.txt"); got != "ne\ntwo\nthree" {
		t.Errorf("上限の後の x = %q", got)
	}
	g.open("ask")
	h.waitAnswer("")
}

// 問いを出さずに失敗を応答したら、残したキーと、続けて打つキーを捨てて、拡張機能の理由と一緒に知らせる。
//
// req: FR-529
func TestOpensInputRefused(t *testing.T) {
	h, g, _ := startInputGate(t, nil)
	h.e.do(func() { h.e.extAsk.withdrawWindow = time.Minute })
	h.keys(":" + gateAskCommand + "<CR>dd")
	h.eventually("待ち", func() bool { return h.e.view.windowWait != nil })
	h.arrived()
	g.openWith("ask", gateRefuse)
	h.eventually("待ちの終わり", func() bool { return h.e.view.windowWait == nil && h.e.view.withdrawn != nil })
	h.keys("dd")
	h.settle()
	h.checkText()
	if msg := h.message(); !strings.Contains(msg, "問えない") || !strings.Contains(msg, "捨てます") {
		t.Errorf("message = %q", msg)
	}
}

// 番号札を付けない問いは、頼んだ問いとみなさない。問いは出し、残したキーは捨てて知らせる。その後のキーは、問いの答えになる。
//
// req: FR-529
func TestOpensInputWithoutToken(t *testing.T) {
	h, g, _ := startInputGate(t, nil)
	h.keys(":" + gateAskCommand + "<CR>dd")
	h.eventually("待ち", func() bool { return h.e.view.windowWait != nil })
	h.arrived()
	g.openWith("ask", gateUntoken)
	h.waitAnswer("")
	h.keys("ab")
	h.waitAnswer("ab")
	h.checkText()
}

// 待つ間に、ほかの拡張機能の問いか、同じ拡張機能の選択肢の問いが届いたら、それまでのキーを捨てる。答えた後に打ったキーは、待っていた問いの
// 答えになる。
//
// req: FR-529
func TestOpensInputOtherQuestion(t *testing.T) {
	for _, tt := range []struct {
		name, ext string
		q         func() *extQuestion
	}{
		{"ほかの拡張機能", "other", func() *extQuestion { return &extQuestion{input: &exthost.InputAskRequest{}} }},
		{"選択肢", "gate", func() *extQuestion { return &extQuestion{choice: &exthost.ChoiceAskRequest{}} }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h, g, _ := startInputGate(t, nil)
			h.keys(":" + gateAskCommand + "<CR>12")
			h.eventually("待ち", func() bool { return h.e.view.windowWait != nil })
			h.arrived()
			h.e.do(func() {
				h.e.enqueueQuestion(tt.ext, tt.q())
				if !h.e.keys.empty() || h.e.view.windowWait == nil || !strings.Contains(h.e.message.Text, "捨てました") {
					t.Errorf("残したキー = %v、待ち = %v、message = %q", !h.e.keys.empty(), h.e.view.windowWait != nil, h.e.message.Text)
				}
				h.e.extAsk.choices, h.e.asker = nil, nil // 答えたことにする
			})
			h.keys("ab")
			h.arrived()
			g.open("ask")
			h.waitAnswer("ab")
			h.checkText()
		})
	}
}

// 待つ間に別の client が同じ拡張機能を呼んでも、問いはコマンドを実行した client に出て、残したキーを受ける。別の client が問いに答えている
// 途中に届いたら、問いはその client に出るので、残したキーは捨てて知らせる。
//
// req: FR-529
func TestOpensInputOtherClient(t *testing.T) {
	for _, busy := range []bool{false, true} {
		t.Run(fmt.Sprintf("問いに答えている=%v", busy), func(t *testing.T) {
			h, g, _ := startInputGate(t, nil)
			a, b := h.clientPair(h.attach(ClientInfo{ID: 2, Pane: "%9"}))
			h.keys(":" + gateAskCommand + "<CR>dd")
			h.eventually("待ち", func() bool { return a.windowWait != nil })
			h.arrived()
			h.e.do(func() {
				h.e.extClient["gate"] = b
				if busy {
					h.e.extClient["other"] = b
					h.e.enqueueQuestion("other", &extQuestion{input: &exthost.InputAskRequest{}})
				}
			})
			g.open("ask")
			h.eventually("問い", func() bool { return a.windowWait == nil && len(h.e.extAsk.choices) > 0 })
			h.e.do(func() {
				if !busy {
					return
				}
				if h.e.asker != b || h.e.keys.has(a) || !strings.Contains(h.e.viewOf(a).message.Text, "別の画面で問いに答えている") {
					t.Errorf("message = %q、残したキー = %v", h.e.viewOf(a).message.Text, h.e.keys.has(a))
				}
				h.e.extAsk.choices, h.e.asker = nil, nil
			})
			if !busy {
				h.eventually("問いの入力", func() bool { return h.e.asker == a && h.e.activeChoice().text == "dd" })
			}
			h.checkText()
		})
	}
}

// 実物の acp.ask では、選んだ範囲で <Leader>k と質問を続けて打っても、質問が入力の行に入り、選んだ範囲を変えない。エージェントは起動しない。
//
// req: FR-529, FR-497
func TestOpensStandardAsk(t *testing.T) {
	spec := buildACP(t, "x")
	var s map[string]any
	if err := json.Unmarshal(spec.Settings, &s); err != nil {
		t.Fatal(err)
	}
	s["ask"] = map[string]any{"prompt": ""}
	spec.Settings, _ = json.Marshal(s)
	dir := writeFiles(t, map[string]string{"a.txt": opensText + "\n"})
	h := start(t, Config{WorkDir: dir, StartSyncTimeout: time.Minute, Extensions: []exthost.Spec{spec}}, "a.txt")
	for range 2 { // 1 回目は拡張機能の起動を含む
		h.keys("ggVj<Space>kdead code?")
		h.waitAnswer("dead code?")
		h.checkText()
		h.keys("<Esc>")
		h.eventually("取り消し", func() bool { return h.e.activeChoice() == nil })
		h.keys("<Esc>")
		h.settle()
	}
	// 入力の行が出る前にやめて頼み直すと、前の問いを断った後に、頼み直した方の入力の行を出す。
	for range 5 {
		h.keys("ggVj<Space>kold<Esc><Space>kwhy?")
		h.waitAnswer("why?")
		h.checkText()
		h.keys("<Esc>")
		h.eventually("取り消し", func() bool { return h.e.activeChoice() == nil })
		h.keys("<Esc>")
		h.settle()
	}
	// 範囲を選ばずに呼ぶと、入力の行を出さずに断り、続けて打ったキーを捨てる。
	h.keys(":acp.ask<CR>dd")
	h.eventually("断り", func() bool {
		return h.e.view.windowWait == nil && strings.Contains(h.messageInLoop().Text, "範囲を選んでから")
	})
	h.settle()
	h.checkText()
}

// startOperation は、門 list が開いてから references に応答する拡張機能を持つエディタを、a.txt を開いて起動し、タイマーを偽物に差し替える。
func startOperation(t *testing.T) (*harness, gates, *fakeTimers) {
	t.Helper()
	g := gates{t: t, dir: t.TempDir()}
	spec := helpFinderSpecs(t, helpFinderList+g.path("list"))[0]
	spec.Manifest.ID, spec.Manifest.Provides = "refs", []ext.Operation{ext.OpReferences}
	spec.Manifest.Activation, spec.Manifest.Contributes = nil, ext.Contributes{}
	h := start(t, Config{WorkDir: writeFiles(t, map[string]string{"a.txt": opensText + "\n"}), Extensions: []exthost.Spec{spec}}, "a.txt")
	ft := &fakeTimers{}
	h.e.do(func() { h.e.afterFunc, h.e.extAsk.withdrawWindow = ft.after, time.Minute })
	return h, g, ft
}

// 一覧を開く本体の操作の直後に打ったキーは、出た一覧に入る。候補が 1 つなら移り、残したキーと、続けて打つキーを捨てて知らせる。
// 候補が無ければ、窓を開かずに終わったコマンドと同じに扱う。どれも、元のバッファを変えない。
//
// req: FR-530, FR-419
func TestOpensOperation(t *testing.T) {
	begin := func(t *testing.T, how, typed string) (*harness, gates, *fakeTimers) {
		h, g, ft := startOperation(t)
		h.keys(":references " + how + "<CR>" + typed)
		h.eventually("待ち", func() bool { return h.e.view.windowWait != nil })
		h.arrived()
		return h, g, ft
	}
	moved := func(h *harness) func() bool {
		return func() bool { return h.cur().state.Cursor().Line == 2 && h.e.view.windowWait == nil }
	}
	t.Run("一覧", func(t *testing.T) {
		h, g, _ := begin(t, "many", "dd")
		g.open("list")
		h.waitFinderInput("dd")
		h.checkText()
	})
	t.Run("一覧が、上限の後", func(t *testing.T) {
		h, g, ft := begin(t, "many", "dd")
		ft.fire(ft.limit(t))
		h.eventually("上限", func() bool { return h.e.view.windowWait == nil && h.e.keys.empty() })
		if msg := h.message(); !strings.Contains(msg, "待っても出ませんでした") || !strings.Contains(msg, "捨てました") {
			t.Errorf("message = %q", msg)
		}
		g.open("list")
		h.waitFinderInput("")
		h.checkText()
	})
	t.Run("一覧が、やめた後", func(t *testing.T) {
		h, g, _ := begin(t, "many", "dd")
		h.keys("<Esc>")
		h.eventually("やめた後", func() bool { return h.e.view.windowWait == nil })
		g.open("list")
		h.eventually("応答", func() bool { return h.unanswered() == 0 })
		h.checkFinder("やめた後", nil, "", "")
		h.checkText()
	})
	t.Run("候補が 1 つ", func(t *testing.T) {
		h, g, _ := begin(t, "one", "dd")
		g.open("list")
		h.eventually("移動", moved(h))
		h.keys("dd")
		h.settle()
		h.checkText()
		if msg := h.message(); !strings.Contains(msg, "候補へ移りました") || !strings.Contains(msg, "捨てます") {
			t.Errorf("message = %q", msg)
		}
		h.keys("<Esc><C-o>")
		h.settle()
		if got := h.cursor().Line; got != 0 {
			t.Errorf("<C-o> の後 = %d 行目", got)
		}
	})
	t.Run("候補が 1 つで、続けて打っていない", func(t *testing.T) {
		h, g, _ := begin(t, "one", "")
		g.open("list")
		h.eventually("移動", moved(h))
		h.keys("dd")
		h.settle()
		if got := h.bufferText("a.txt"); got != "one\ntwo" {
			t.Errorf("移った後の dd = %q", got)
		}
	})
	for _, typed := range []string{"dd", ""} {
		t.Run("候補が 1 つで、移れない、"+typed, func(t *testing.T) {
			h, g, _ := begin(t, "open:"+t.TempDir(), typed) // ディレクトリは、ファイルとして開けない
			g.open("list")
			h.eventually("待ちの終わり", func() bool { return h.e.view.windowWait == nil && h.e.keys.empty() })
			if msg := h.message(); !strings.Contains(msg, "を開けない") || strings.Contains(msg, "移りました") || strings.Contains(msg, "捨てます") != (typed != "") {
				t.Errorf("message = %q", msg)
			}
			h.keys("dd")
			h.settle()
			h.checkText()
		})
	}
	t.Run("候補が 1 つで、上限の後", func(t *testing.T) {
		h, g, ft := begin(t, "one", "dd")
		ft.fire(ft.limit(t))
		h.eventually("上限", func() bool { return h.e.view.windowWait == nil })
		g.open("list")
		h.eventually("移動", moved(h))
		h.checkText()
	})
	t.Run("候補が 1 つで、やめた後", func(t *testing.T) {
		h, g, _ := begin(t, "one", "dd")
		h.keys("<Esc>")
		h.eventually("やめた後", func() bool { return h.e.view.windowWait == nil })
		g.open("list")
		h.eventually("応答", func() bool { return h.unanswered() == 0 })
		h.settle()
		if got := h.cursor().Line; got != 0 {
			t.Errorf("やめた後に移った: %d 行目", got)
		}
		h.checkText()
	})
	for how, want := range map[string]string{"none": "参照が見つからない", "edit": "transaction と open は使えません"} {
		t.Run("窓も移動も無い、"+how, func(t *testing.T) {
			h, g, _ := begin(t, how, "dd")
			g.open("list")
			h.eventually("待ちの終わり", func() bool { return h.e.view.windowWait == nil && h.e.keys.empty() })
			h.checkText()
			if msg := h.message(); !strings.Contains(msg, want) || !strings.Contains(msg, "捨てます") {
				t.Errorf("message = %q", msg)
			}
		})
	}
}

// インサートモードのキーに割り当てた一覧の操作で、候補が 1 つで別のファイルへ移ったら、利用者のキーで呼んだほかのコマンドと同じく、
// 移った先でインサートモードを続ける。
//
// req: FR-530, FR-154
func TestOpensOperationInsert(t *testing.T) {
	g := gates{t: t, dir: t.TempDir()}
	spec := helpFinderSpecs(t, helpFinderList+g.path("list"))[0]
	spec.Manifest.ID, spec.Manifest.Provides = "refs", []ext.Operation{ext.OpReferences}
	spec.Manifest.Activation, spec.Manifest.Contributes = nil, ext.Contributes{}
	dir := writeFiles(t, map[string]string{"a.txt": opensText + "\n", "b.txt": "b\n"})
	h := start(t, Config{
		WorkDir: dir, Extensions: []exthost.Spec{spec}, StartSyncTimeout: time.Minute,
		KeymapCommands: map[string]map[string]config.KeymapCommand{"insert": {"<F5>": {Name: "references", Args: "open:" + filepath.Join(dir, "b.txt")}}},
	}, "a.txt")
	g.open("list")
	h.keys("i<F5>")
	h.eventually("移動", func() bool { return filepath.Base(h.cur().path) == "b.txt" && h.e.view.windowWait == nil })
	h.keys("x")
	h.settle()
	h.checkText()
	if got := h.bufferText("b.txt"); got != "xb" {
		t.Errorf("移った先 = %q, want %q", got, "xb")
	}
}

// マクロの再生の中の一覧の操作は、ほかの操作と同じ再生の待ちを使う。続く記録のキーは、捨てずに、移った先で働く。
//
// req: FR-530, FR-19
func TestOpensOperationReplay(t *testing.T) {
	h, g, _ := startOperation(t)
	g.open("list")
	h.keys("qa:references one<CR>")
	h.eventually("記録のときの移動", func() bool { return h.cur().state.Cursor().Line == 2 && h.e.view.windowWait == nil })
	h.keys("xqugg@a")
	h.eventually("再生の後", func() bool { return h.cur().buf.Text() == "one\ntwo\nhree" && h.e.keys.empty() })
}

// 番号札は、渡した拡張機能の問いだけに合う。別の拡張機能が同じ値を付けても、頼んだ問いとみなさない。
//
// req: FR-529
func TestOpensInputOtherExtension(t *testing.T) {
	h, _, _ := startInputGate(t, nil)
	h.keys(":" + gateAskCommand + "<CR>")
	h.eventually("待ち", func() bool { return h.e.view.windowWait != nil })
	h.e.do(func() {
		q := &extQuestion{input: &exthost.InputAskRequest{Params: ext.InputAskParams{WindowToken: h.e.view.windowWait.token}}}
		if h.e.askedQuestion("gate", q) != h.e.view.windowWait || h.e.askedQuestion("other", q) != nil {
			t.Error("番号札の待ちを、拡張機能で見分けていない")
		}
	})
}

// 標準の git の一覧とメモリの使用量の内訳でも、窓が出る前に続けて打ったキーは、元のバッファを変えない。差分が無ければ、知らせて捨てる。
//
// req: FR-518, FR-519, FR-250, FR-442, FR-228
func TestOpensStandardLists(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "zero\n", "b.txt": "b\n"})
	git := func(args ...string) {
		t.Helper()
		args = append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil { //nolint:gosec // テストの一時ディレクトリで git を実行する
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q", "-b", "main")
	git("add", ".")
	git("commit", "-qm", "1")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte(opensText+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := Config{
		WorkDir: dir, StartSyncTimeout: time.Minute, // 遅い機械で、待つ上限（既定は 2 秒）を過ぎないようにする
		Extensions: []exthost.Spec{buildStdExt(t, "vi-imitation-ext-git"), buildStdExt(t, "vi-imitation-ext-memusage")},
	}
	var calls muxCalls
	calls.config(&cfg)
	cfg.SplitPane = func(string, string, string, string, SplitOptions) error { return nil } // 見比べられる所でだけ、一覧を出す
	h := start(t, cfg)
	p := h.attach(ClientInfo{ID: 2, Pane: "%9", Files: []string{filepath.Join(dir, "a.txt")}})
	_, c := h.clientPair(p)
	for range 2 { // 1 回目は拡張機能の起動を含む
		for _, open := range []string{"<Space>gv", "<Space>gV", "<Space>gh"} {
			p.keys(open + "dd")
			h.eventually(open, func() bool {
				s, ok := h.finderInput(c)
				return ok && s == "dd" && c.windowWait == nil && h.e.keys.empty()
			})
			h.checkText()
			p.keys("<Esc><Esc>")
			h.eventually("閉じた窓", func() bool { return h.e.viewOf(c).float == nil && h.e.keys.empty() })
		}
		p.keys(":memusage.show<CR>dd")
		h.eventually("内訳", func() bool {
			f := h.e.viewOf(c).float
			return f != nil && strings.HasPrefix(f.title, "メモリの使用量") && c.windowWait == nil && h.e.keys.empty()
		})
		h.checkText()
		p.keys("<Esc>")
		h.eventually("閉じた内訳", func() bool { return h.e.viewOf(c).float == nil && h.e.keys.empty() })
	}
	h.e.do(func() { h.e.extAsk.withdrawWindow = time.Minute })
	git("commit", "-qam", "2")
	p.keys("<Space>gvdd")
	h.eventually("差分が無い知らせ", func() bool {
		return c.windowWait == nil && strings.Contains(h.e.viewOf(c).message.Text, "差分はありません（続けて打ったキー")
	})
	h.settle()
	h.checkText()
}
