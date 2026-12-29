package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/rpc"
)

// rng は、0 から数えた行とバイトの範囲を作る。
func rng(l1, b1, l2, b2 int) ext.Range {
	return ext.Range{Start: ext.Position{Line: l1, Byte: b1}, End: ext.Position{Line: l2, Byte: b2}}
}

// askHost は、中身が text の /work/a.go を開き、1 行目を選んだ本体の役を返す。
func askHost(t *testing.T, s settings, text string) *host {
	t.Helper()
	h := newHost(t, s, nil)
	h.open(1, "/work/a.go", text)
	first, _, _ := strings.Cut(text, "\n")
	h.selectRange(ext.ModeVisualLine, rng(0, 0, 0, len(first)))
	return h
}

// echoed は、fakeagent の echo の操作が返した、エージェントに届いた本文を out から読む。n は何件目かである。
func echoed(t *testing.T, out, n string) string {
	t.Helper()
	_, rest, ok := strings.Cut(out, "echo "+n+"=")
	if !ok {
		t.Fatalf("echo %s not found in %q", n, out)
	}
	line, _, _ := strings.Cut(rest, "\n")
	var s string
	if err := json.Unmarshal([]byte(line), &s); err != nil {
		t.Fatalf("%v: %q", err, line)
	}
	return s
}

// TestAskSelection は、選んだ範囲のテキスト（保存していない変更を含む）、パス、行の範囲が、質問と一緒に送られることを、
// 選び方ごとに確かめる。ペインには、質問と、何について訊いたかだけを書く。
//
// req: FR-497
func TestAskSelection(t *testing.T) {
	const path = "/work/a.go"
	const text = "日本語 one\ntwo\n\nfour ``` x"
	for _, tc := range []struct {
		name string
		path string
		mode ext.Mode
		rs   []ext.Range
		// cursor は、カーソルの位置である。選択の端のどちらかにある。
		cursor ext.Position
		// where は、ペインに書く範囲、body は、囲みを含む選んだテキストである。
		where, body string
	}{
		{"文字単位、多バイト", path, ext.ModeVisual, []ext.Range{rng(0, 3, 1, 2)}, ext.Position{Line: 1, Byte: 1}, "/work/a.go:1-2", "```go\n本語 one\ntw\n```\n"},
		{"文字単位、行末の改行まで", path, ext.ModeVisual, []ext.Range{rng(0, 10, 1, 0)}, ext.Position{Line: 0, Byte: 10}, "/work/a.go:1", "```go\none\n```\n"},
		{"文字単位、空の行で終わる", path, ext.ModeVisual, []ext.Range{rng(1, 0, 3, 0)}, ext.Position{Line: 2}, "/work/a.go:2-3", "```go\ntwo\n\n```\n"},
		{"行単位", path, ext.ModeVisualLine, []ext.Range{rng(0, 0, 1, 3)}, ext.Position{Line: 1}, "/work/a.go:1-2", "```go\n日本語 one\ntwo\n```\n"},
		{"行単位、空の行で終わる", path, ext.ModeVisualLine, []ext.Range{rng(1, 0, 2, 0)}, ext.Position{Line: 1}, "/work/a.go:2-3", "```go\ntwo\n\n```\n"},
		{"矩形", path, ext.ModeVisualBlock, []ext.Range{rng(0, 0, 0, 6), rng(1, 0, 1, 2)}, ext.Position{Line: 1}, "/work/a.go:1-2", "```go\n日本\ntw\n```\n"},
		{"囲みの記号を含む", path, ext.ModeVisualLine, []ext.Range{rng(3, 0, 3, 10)}, ext.Position{Line: 3}, "/work/a.go:4", "````go\nfour ``` x\n````\n"},
		{"名前の無いバッファ", "", ext.ModeVisualLine, []ext.Range{rng(1, 0, 1, 3)}, ext.Position{Line: 1}, "（名前の無いバッファ）:2", "```go\ntwo\n```\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHost(t, fakeSettings(), nil)
			h.open(1, tc.path, "on disk")
			h.change(1, text)
			h.selectRange(tc.mode, tc.rs...)
			h.mu.Lock()
			h.state.Cursor = tc.cursor
			h.mu.Unlock()
			h.question(map[string]any{"op": "echo"})
			out := h.waitOutput("[end_turn]")
			if want := "> {\"op\":\"echo\"}\n  " + tc.where + "\necho 1="; !strings.HasPrefix(out, want) {
				t.Errorf("output = %q, want prefix %q", out, want)
			}
			got := echoed(t, out, "1")
			file := tc.path
			if file == "" {
				file = "（ファイルに対応しないバッファ）"
			}
			lines := tc.where[strings.LastIndexByte(tc.where, ':')+1:]
			want := "{\"op\":\"echo\"}\n\nファイル: " + file + "\n行: " + lines +
				"\nこのバッファには、ファイルに保存していない変更がある。下のテキストは、変更を含むバッファの内容である。\n選んだテキスト:\n\n" + tc.body
			if got != want {
				t.Errorf("prompt =\n%s\nwant\n%s", got, want)
			}
		})
	}
}

// TestAskLastEmptyLine は、最後の行が空のバッファで、文字単位の範囲の終わりが (最後の行, 0) のときの行の範囲を確かめる。
// この終わりは、空の最後の行を選んだときと、その前の行の改行までを選んだときの両方で同じになる。
//
// req: FR-497
func TestAskLastEmptyLine(t *testing.T) {
	for _, tc := range []struct {
		name   string
		text   string
		sel    ext.Range
		cursor ext.Position
		want   string
	}{
		{"空の最後の行から上へ", "one\ntwo\n", rng(0, 0, 2, 0), ext.Position{}, "1-3"},
		{"空の最後の行まで下へ", "one\ntwo\n", rng(0, 0, 2, 0), ext.Position{Line: 2}, "1-3"},
		{"全体を選び、カーソルは途中", "one\ntwo\nx\n", rng(0, 0, 3, 0), ext.Position{Line: 1}, "1-4"},
		{"前の行の改行まで下へ", "one\ntwo\n", rng(0, 0, 2, 0), ext.Position{Line: 1, Byte: 2}, "1-2"},
		{"前の行だけを改行まで", "one\ntwo\n", rng(1, 0, 2, 0), ext.Position{Line: 1, Byte: 2}, "2"},
		{"最後の行が空でなく、上へ", "one\ntwo\nx", rng(0, 0, 2, 0), ext.Position{}, "1-2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := askHost(t, fakeSettings(), tc.text)
			h.selectRange(ext.ModeVisual, tc.sel)
			h.mu.Lock()
			h.state.Cursor = tc.cursor
			h.mu.Unlock()
			h.question(map[string]any{"op": "echo"})
			if got := echoed(t, h.waitOutput("[end_turn]"), "1"); !strings.Contains(got, "行: "+tc.want+"\n") {
				t.Errorf("prompt = %q, want the lines %s", got, tc.want)
			}
		})
	}
}

// TestAskSnapshot は、送るテキストが、入力の行を出している間の編集と選び直しに依らず、呼んだときのものであることと、
// 選択範囲を問い合わせてから読むまでにバッファが変わったら、問い合わせ直すことを確かめる。
//
// req: FR-497
func TestAskSnapshot(t *testing.T) {
	h := askHost(t, fakeSettings(), "o\nnext")
	h.mu.Lock()
	h.stateHook = func() {
		h.change(1, "old\nnext")
		h.selectRange(ext.ModeVisualLine, rng(0, 0, 0, 3))
	}
	h.mu.Unlock()
	h.ask()
	h.change(1, "new")
	h.selectRange(ext.ModeNormal)
	h.inputAnswers <- ext.InputAskResult{Value: `{"op":"echo"}`}
	got := echoed(t, h.waitOutput("[end_turn]"), "1")
	if !strings.Contains(got, "```go\nold\n```") || !strings.Contains(got, "行: 1\n") {
		t.Errorf("prompt = %q, want the text at the time of the call", got)
	}
}

// TestAskPrompt は、入力の行の初めの中身が定型文で、設定の ask.prompt で変わることを確かめる。
//
// req: FR-498
func TestAskPrompt(t *testing.T) {
	custom, empty := "この型の役割は？", ""
	for _, tc := range []struct {
		name   string
		prompt *string
		want   string
	}{{"既定", nil, "これは何をしている？"}, {"設定", &custom, custom}, {"空", &empty, ""}} {
		t.Run(tc.name, func(t *testing.T) {
			s := fakeSettings()
			s.Ask.Prompt = tc.prompt
			h := askHost(t, s, "x")
			if p := h.ask(); p.Default != tc.want {
				t.Errorf("default = %q, want %q", p.Default, tc.want)
			}
			h.inputAnswers <- ext.InputAskResult{Cancelled: true}
			h.waitIdle()
		})
	}
}

// TestAskSendsNothing は、入力の行を取り消したときと、質問が空のときに、何も送らずペインも開かないことを確かめる。
//
// req: FR-497
func TestAskSendsNothing(t *testing.T) {
	for _, tc := range []struct {
		name    string
		answer  ext.InputAskResult
		message string
	}{
		{"取り消し", ext.InputAskResult{Cancelled: true}, ""},
		{"空", ext.InputAskResult{Value: "  "}, "質問が空なので送らなかった"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := askHost(t, fakeSettings(), "x")
			h.ask()
			h.inputAnswers <- tc.answer
			h.waitIdle()
			if tc.message != "" {
				h.waitMessage(tc.message)
			}
			h.c.mu.Lock()
			defer h.c.mu.Unlock()
			if h.c.question.used || h.c.question.agent != nil || h.paneCount() != 0 {
				t.Error("something was sent")
			}
		})
	}
}

// TestAskRefused は、送れないときに、入力の行を出さずに理由を知らせることを確かめる。
//
// req: FR-497
func TestAskRefused(t *testing.T) {
	check := func(t *testing.T, h *host, want string) {
		t.Helper()
		if res := h.exec(cmdAsk, nil); res.OK {
			t.Error("ok = true, want false when no input/ask follows")
		}
		h.waitMessage(want)
		h.waitIdle()
		if len(h.inputs) != 0 {
			t.Error("input/ask was sent")
		}
	}
	t.Run("エージェントの設定が無い", func(t *testing.T) {
		check(t, askHost(t, settings{}, "x"), "設定の agent.command に書く")
	})
	t.Run("選んでいない", func(t *testing.T) {
		h := askHost(t, fakeSettings(), "x")
		h.selectRange(ext.ModeNormal)
		check(t, h, "ビジュアルモードで範囲を選んでから呼ぶ")
	})
	t.Run("選択範囲のあるバッファと違う所で呼んだ", func(t *testing.T) {
		h := askHost(t, fakeSettings(), "x")
		h.open(2, "", "a reply")
		h.called = func(p *ext.CommandExecuteParams) { p.Buffer = 2 }
		check(t, h, "ペインの入力の行から続けて訊ける")
		// コードの側で選んでいなくても、同じ理由を知らせる。
		h.selectRange(ext.ModeNormal)
		h.mu.Lock()
		h.msgs = nil
		h.mu.Unlock()
		check(t, h, "ペインの入力の行から続けて訊ける")
	})
	t.Run("呼んだ後にカーソルが動いた", func(t *testing.T) {
		h := askHost(t, fakeSettings(), "x\ny")
		h.called = func(p *ext.CommandExecuteParams) { p.Cursor = ext.Position{Line: 1} }
		check(t, h, "呼んだ直後にカーソルが動いた")
	})
	t.Run("空の範囲", func(t *testing.T) {
		check(t, askHost(t, fakeSettings(), ""), "選んだ範囲が空である")
	})
	t.Run("前の質問を処理している", func(t *testing.T) {
		h := askHost(t, fakeSettings(), "x")
		h.question(map[string]any{"op": "hang"})
		waitSessionOf(t, h, h.c.question)
		if res := h.exec(cmdAsk, nil); res.OK {
			t.Error("ok = true while busy")
		}
		h.waitMessage("前の質問を処理している（acp.cancel で取り消せる）")
	})
	t.Run("マクロの再生", func(t *testing.T) {
		h := askHost(t, fakeSettings(), "x")
		var res ext.CommandExecuteResult
		p := ext.CommandExecuteParams{Buffer: 1, Version: 1, ID: cmdAsk, Sync: true}
		if err := h.conn.Call(h.ctx(), ext.MethodCommandExecute, p, &res); err != nil || res.OK {
			t.Errorf("res = %+v, %v, want ok = false", res, err)
		}
		h.waitMessage("マクロの再生の中では使えない")
	})
}

// askAgain は、番号札 token の acp.ask を送り、応答を待たずに戻る。
func (h *host) askAgain(token string) *rpc.Future {
	h.t.Helper()
	f, err := h.conn.Go(ext.MethodCommandExecute, ext.CommandExecuteParams{Buffer: 1, Version: 1, ID: cmdAsk, WindowToken: token})
	if err != nil {
		h.t.Fatal(err)
	}
	return f
}

// waitOK は、acp.ask の応答 f を待ち、ok が want であることを確かめる。
func (h *host) waitOK(f *rpc.Future, want bool) {
	h.t.Helper()
	var res ext.CommandExecuteResult
	if err := f.Wait(h.ctx(), &res); err != nil || res.OK != want {
		h.t.Fatalf("res = %+v, %v, want ok = %v; messages = %v", res, err, want, h.messages())
	}
}

// TestAskAgainBeforeInput は、入力の行が出る前にやめてすぐ頼み直した acp.ask を、断らないことを確かめる。2 回目は、本体が 1 回目の問いに
// 取り消しを応答するより先に届く。送れなかった質問があれば、出なかった 1 回目でなく、2 回目の入力の行に入れる。
//
// req: FR-529, FR-500
func TestAskAgainBeforeInput(t *testing.T) {
	h := askHost(t, fakeSettings(), "x")
	h.c.unsent = "typed before"
	shown := make(chan ext.InputAskParams, 1)
	h.asked = func(p ext.InputAskParams, reply rpc.Replier) {
		if p.WindowToken != "w2" { // 利用者がやめた
			_ = reply(ext.InputAskResult{Cancelled: true}, nil)
			return
		}
		shown <- p
		_ = reply(ext.InputAskResult{Cancelled: true}, nil)
	}
	second := make(chan *rpc.Future, 1)
	h.mu.Lock()
	h.stateHook = func() { second <- h.askAgain("w2") } // 1 回目が対象を問い合わせている間に届く
	h.mu.Unlock()
	h.askAgain("w1")
	h.waitOK(<-second, true)
	if p := <-shown; p.Default != "typed before" {
		t.Errorf("default = %q, want the unsent question", p.Default)
	}
	h.waitIdle()
	if msgs := h.messages(); len(msgs) != 0 {
		t.Errorf("messages = %v", msgs)
	}
}

// TestUnsentAnsweredEarly は、送れなかった質問を入れた入力の行に、<CR> をすぐ答えて送ったら、その質問を次の入力の行に残さないことを
// 確かめる。続けて打った <Space>k<CR> では、StartInput が戻る前に答えが届く。その後の <Space>knew?<CR> は、new? だけを送る。
//
// req: FR-500, FR-529
func TestUnsentAnsweredEarly(t *testing.T) {
	s := fakeSettings()
	s.Ask.Prompt = new(string) // 定型文は空
	h := askHost(t, s, "x")
	h.c.unsent = `{"op":"echo"}`
	typed := map[string]string{"w1": "", "w2": "new?"}
	h.asked = func(p ext.InputAskParams, reply rpc.Replier) {
		_ = reply(ext.InputAskResult{Value: p.Default + typed[p.WindowToken]}, nil)
	}
	h.waitOK(h.askAgain("w1"), true)
	h.waitOutput(`> {"op":"echo"}`)
	h.waitIdle()
	h.waitOK(h.askAgain("w2"), true)
	h.waitOutput("new?")
	h.waitIdle()
	if out := h.outputText(); !strings.Contains(out, "> new?") {
		t.Errorf("sent = %q, want only %q", out, "new?")
	}
}

// TestUnsentInputFailed は、入力の行を出せなかった acp.ask が、送れなかった質問を失わせないことを確かめる。
//
// req: FR-500
func TestUnsentInputFailed(t *testing.T) {
	h := askHost(t, fakeSettings(), "x")
	h.c.unsent = "typed before"
	h.asked = func(_ ext.InputAskParams, reply rpc.Replier) {
		_ = reply(nil, &rpc.Error{Code: rpc.CodeInvalidParams, Message: "refused"})
	}
	h.waitOK(h.askAgain("w1"), false)
	h.waitIdle()
	h.asked = nil
	if p := h.ask(); p.Default != "typed before" {
		t.Errorf("default = %q, want the unsent question", p.Default)
	}
	h.inputAnswers <- ext.InputAskResult{Cancelled: true}
	h.waitIdle()
}

// TestAskAgainAfterInput は、入力の行が出た後に続けて頼まれた acp.ask を、前の問いの答えで決めることを確かめる。取り消した直後なら受け付け、
// 答えた直後なら、その質問を処理しているので断り、答えが届いていなければ断る。断った後も、次の acp.ask を受け付ける。
// 番号札の空な古い本体でも同じである。
//
// req: FR-529, FR-497
func TestAskAgainAfterInput(t *testing.T) {
	for _, token := range []string{"w", ""} {
		t.Run("番号札="+token, func(t *testing.T) {
			h := askHost(t, fakeSettings(), "x")
			replies := make(chan rpc.Replier, 1)
			h.asked = func(_ ext.InputAskParams, reply rpc.Replier) { replies <- reply }
			ask := func() rpc.Replier {
				t.Helper()
				h.waitOK(h.askAgain(token), true)
				if token == "" { // 受け付けた時点の応答なので、問いを本体が受け取るまで待つ
					h.waitFor(func() bool {
						h.c.mu.Lock()
						defer h.c.mu.Unlock()
						return h.c.asking.question != nil
					})
				}
				return <-replies
			}
			for range 50 { // 取り消しの直後
				_ = ask()(ext.InputAskResult{Cancelled: true}, nil)
			}
			reply := ask()
			h.waitOK(h.askAgain(token), false)
			h.waitMessage("質問の入力を待っている")
			_ = reply(ext.InputAskResult{Value: `{"op":"hang"}`}, nil)
			h.waitOK(h.askAgain(token), false)
			h.waitMessage("前の質問を処理している（acp.cancel で取り消せる）")
			h.waitFor(func() bool { return h.exec(cmdCancel, nil).OK })
			h.waitIdle()
			_ = ask()(ext.InputAskResult{Cancelled: true}, nil)
			h.waitIdle()
		})
	}
}

// TestAskReadOnly は、質問の会話でエージェントに書き込みをさせないことを確かめる。書き込みの能力と MCP サーバーを渡さず、
// ツールを絞り、書き込みと権限の確認が届いても、利用者に問わずに断る。エージェントが自分の Bash のツールで書く役
// （fakeagent の own-bash）も、ツールを絞られるので書けない。
//
// req: FR-499
func TestAskReadOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.go")
	const content = "package a\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	s := fakeSettings()
	s.MCPBridge = "/opt/bridge"
	h := newHost(t, s, func(k string) string {
		if k == envMCPSocket {
			return "/run/vi-imitation/test.sock"
		}
		return ""
	})
	h.open(1, path, "package a")
	h.selectRange(ext.ModeVisualLine, rng(0, 0, 0, 9))
	ask := func(o map[string]any, want string) string {
		t.Helper()
		h.question(o)
		out := h.waitOutput(want)
		h.waitIdle()
		return out
	}
	out := ask(map[string]any{"op": "session"}, "[end_turn]")
	line, _, _ := strings.Cut(out[strings.Index(out, "session=")+len("session="):], "\n")
	for _, want := range []string{
		`"mcpServers":[]`, `"readTextFile":true,"writeTextFile":false`, `"terminal":false`,
		`"_meta":{"claudeCode":{"options":{"tools":["Read","Grep","Glob"],"strictMcpConfig":true,"allowDangerouslySkipPermissions":false,` +
			`"settingSources":["user"],"settings":{"disableAllHooks":true}}}}`,
	} {
		if !strings.Contains(line, want) {
			t.Errorf("session = %s, want %s", line, want)
		}
	}
	ask(map[string]any{"op": "write", "path": path, "content": "broken"}, "writeerr=")
	ask(map[string]any{"op": "permission"}, `permission={"outcome":{"outcome":"selected","optionId":"reject-once"}}`)
	// 今回だけ断る選択肢が無ければ、cancelled で答える。
	ask(map[string]any{"op": "bare-permission"}, `permission={"outcome":{"outcome":"cancelled"}}`)
	ask(map[string]any{"op": "own-bash", "path": path, "content": "broken"}, "own-bash=refused")
	assertFile(t, path, content)
	h.mu.Lock()
	if len(h.asks) != 0 || len(h.edits) != 0 || len(h.saves) != 0 || len(h.opens) != 0 {
		t.Errorf("asks = %d, edits = %v, saves = %v, opens = %v, want none", len(h.asks), h.edits, h.saves, h.opens)
	}
	h.mu.Unlock()

	// acp.prompt の会話は別で、書き込みの能力を持ち、ツールを絞らない。
	h.prompt(map[string]any{"op": "session"})
	p := h.pane(1)
	h.waitFor(func() bool { p = h.pane(1); return strings.Contains(p.text, "[end_turn]") })
	if strings.Contains(p.text, "_meta") || !strings.Contains(p.text, `"writeTextFile":true`) || !strings.Contains(p.text, "/opt/bridge") {
		t.Errorf("acp.prompt session = %q, want the write capability and the MCP server without _meta", p.text)
	}
}

// TestAskContinues は、2 回目の質問と、ペインの入力の行から送った質問が、同じペインと同じ会話に続くことと、閉じたペインを
// acp.show で開くと、閉じている間の返答を含む中身と入力の履歴が出ることを確かめる。
//
// req: FR-111, FR-500
func TestAskContinues(t *testing.T) {
	h := askHost(t, fakeSettings(), "x")
	if res := h.exec(cmdShow, nil); res.OK {
		t.Error("acp.show before the first question: ok = true")
	}
	h.question(map[string]any{"op": "echo"})
	h.waitOutput("echo 1=")
	h.waitIdle()
	h.question(map[string]any{"op": "echo"})
	h.waitOutput("echo 2=")
	h.waitIdle()
	h.submit("")
	h.submit(`{"op":"echo"}`)
	out := h.waitOutput("echo 3=")
	h.waitIdle()
	if got := echoed(t, out, "3"); got != `{"op":"echo"}` {
		t.Errorf("prompt from the pane = %q, want the text only", got)
	}
	if n := h.paneCount(); n != 1 {
		t.Fatalf("panes = %d, want 1", n)
	}
	if p := h.pane(0).params; p.Focus || p.Component.Prompt != "質問> " {
		t.Errorf("pane/open = %+v, want no focus", p)
	}
	if res := h.exec(cmdShow, nil); res.OK {
		t.Error("acp.show while the pane is open: ok = true")
	}

	// 処理中に閉じ、閉じている間に終わらせる。
	h.submit(`{"op":"hang"}`)
	h.waitOutput(`> {"op":"hang"}`)
	h.closePane(0)
	h.waitFor(func() bool {
		h.c.mu.Lock()
		defer h.c.mu.Unlock()
		return h.c.question.view == 0
	})
	if res := h.exec(cmdCancel, nil); !res.OK {
		t.Error("acp.cancel: ok = false")
	}
	h.waitIdle()
	if res := h.exec(cmdShow, nil); !res.OK {
		t.Fatalf("acp.show: ok = false; messages = %v", h.messages())
	}
	c := h.pane(1).params.Component
	for _, want := range []string{"echo 1=", "echo 2=", "echo 3=", `> {"op":"hang"}`, "[cancelled]"} {
		if !strings.Contains(c.Text, want) {
			t.Errorf("reopened text = %q, want %q", c.Text, want)
		}
	}
	if want := []string{`{"op":"echo"}`, `{"op":"hang"}`}; !slices.Equal(c.History, want) {
		t.Errorf("history = %q, want %q", c.History, want)
	}
}

// TestAskReopensPane は、ペインを閉じた後に質問すると、acp.show を呼ばなくても、前の中身を保って開くことを確かめる。
//
// req: FR-500
func TestAskReopensPane(t *testing.T) {
	h := askHost(t, fakeSettings(), "x")
	h.question(map[string]any{"op": "echo"})
	h.waitOutput("echo 1=")
	h.waitIdle()
	h.closePane(0)
	h.question(map[string]any{"op": "echo"})
	h.waitFor(func() bool { return strings.Contains(h.pane(1).text, "echo 2=") })
	if !strings.Contains(h.pane(1).params.Component.Text, "echo 1=") {
		t.Errorf("reopened text = %q, want the previous reply", h.pane(1).params.Component.Text)
	}
}

// TestQuestionNotLost は、処理中に送って断られた質問が失われないことを確かめる。ペインの入力の行で打ったものは履歴に残り、
// 入力の行を待つ間に別の質問が始まった acp.ask のものは、次の acp.ask の入力の行に入る。
//
// req: FR-500
func TestQuestionNotLost(t *testing.T) {
	h := askHost(t, fakeSettings(), "x")
	h.question(map[string]any{"op": "echo"})
	h.waitOutput("echo 1=")
	h.waitIdle()

	h.ask()
	h.submit(`{"op":"hang"}`)
	h.waitOutput(`> {"op":"hang"}`)
	h.inputAnswers <- ext.InputAskResult{Value: "typed in the input line"}
	h.waitMessage("打った質問は、次の acp.ask の入力の行に入れる")
	h.submit("typed in the pane")
	h.waitMessage("入力の行の <Up> で呼び戻せる")
	h.c.mu.Lock()
	history := slices.Clone(h.c.question.history)
	h.c.mu.Unlock()
	if want := []string{`{"op":"hang"}`, "typed in the pane"}; !slices.Equal(history, want) {
		t.Errorf("history = %q, want %q", history, want)
	}
	h.waitFor(func() bool { return h.exec(cmdCancel, nil).OK })
	h.waitIdle()
	if p := h.ask(); p.Default != "typed in the input line" {
		t.Errorf("default = %q, want the unsent question", p.Default)
	}
	h.inputAnswers <- ext.InputAskResult{Cancelled: true}
	h.waitIdle()
	if p := h.ask(); p.Default != defaultQuestion {
		t.Errorf("default after the cancel = %q, want %q", p.Default, defaultQuestion)
	}
	h.inputAnswers <- ext.InputAskResult{Cancelled: true}
	h.waitIdle()
}

// TestCancelBoth は、acp.cancel が、処理中のプロンプトと質問の両方を取り消すことと、2 つの会話のペインを acp.show で
// 1 つずつ開き直せることを確かめる。
//
// req: FR-34, FR-500
func TestCancelBoth(t *testing.T) {
	h := askHost(t, fakeSettings(), "x")
	h.prompt(map[string]any{"op": "hang"})
	waitSession(t, h)
	h.question(map[string]any{"op": "hang"})
	waitSessionOf(t, h, h.c.question)
	h.pane(1)
	if res := h.exec(cmdCancel, nil); !res.OK {
		t.Fatal("acp.cancel: ok = false")
	}
	h.waitIdle()
	for i := range 2 {
		h.waitFor(func() bool { return strings.HasSuffix(h.pane(i).text, "[cancelled]\n") })
	}
	h.closePane(0)
	h.closePane(1)
	for i, want := range []string{"質問> ", "> "} {
		if res := h.exec(cmdShow, nil); !res.OK {
			t.Fatalf("acp.show %d: ok = false; messages = %v", i, h.messages())
		}
		if got := h.pane(2 + i).params.Component.Prompt; got != want {
			t.Errorf("acp.show %d opened the pane %q, want %q", i, got, want)
		}
	}
}

// TestShowOpensLastFirst は、2 つのペインを両方閉じていれば、acp.show が最後に送った会話のものを先に開くことを確かめる。
// TestCancelBoth は質問を、ここではプロンプトを最後に送る。
//
// req: FR-500
func TestShowOpensLastFirst(t *testing.T) {
	h := askHost(t, fakeSettings(), "x")
	h.question(map[string]any{"op": "echo"})
	h.waitOutput("echo 1=")
	h.waitIdle()
	h.prompt(map[string]any{"op": "hello"})
	h.pane(1)
	h.waitIdle()
	h.closePane(0)
	h.closePane(1)
	for i, want := range []string{"> ", "質問> "} {
		if res := h.exec(cmdShow, nil); !res.OK {
			t.Fatalf("acp.show %d: ok = false; messages = %v", i, h.messages())
		}
		if got := h.pane(2 + i).params.Component.Prompt; got != want {
			t.Errorf("acp.show %d opened the pane %q, want %q", i, got, want)
		}
	}
}

// TestAskWorkDir は、質問の会話の session/new の cwd が、操作中の client の作業ディレクトリであることを確かめる。
// acp.prompt の会話の cwd は、本体の作業ディレクトリのままである（TestSessionSetup）。
//
// req: FR-497
func TestAskWorkDir(t *testing.T) {
	h := askHost(t, fakeSettings(), "x")
	h.mu.Lock()
	h.state.WorkDir = "/work"
	h.mu.Unlock()
	h.question(map[string]any{"op": "session"})
	out := h.waitOutput("[end_turn]")
	if !strings.Contains(out, `"cwd":"/work"`) || !strings.Contains(out, "\n  a.go:1\n") {
		t.Errorf("output = %q, want the working directory of the client", out)
	}
}

// TestAskFirst は、opens の input を扱わない本体では、editor/state の応答を待たずに、受け付けた時点で応答することを確かめる。
// 古い本体は、command/execute の応答を待つ間に editor/state を処理しない。
func TestAskFirst(t *testing.T) {
	h := askHost(t, fakeSettings(), "x")
	h.called = func(p *ext.CommandExecuteParams) { p.WindowToken = "" }
	answered := make(chan struct{})
	h.mu.Lock()
	h.stateHook = func() { <-answered }
	h.mu.Unlock()
	if res := h.exec(cmdAsk, nil); !res.OK {
		t.Errorf("ok = false; messages = %v", h.messages())
	}
	close(answered)
	<-h.inputs
	h.inputAnswers <- ext.InputAskResult{Cancelled: true}
	h.waitIdle()
}

// TestOldHost は、返答のペインの部品を持たない古い本体では、送らずに、要る版を知らせることを確かめる。
func TestOldHost(t *testing.T) {
	h := askHost(t, fakeSettings(), "x")
	h.c.oldHost = "0.21.0"
	for _, id := range []string{cmdPrompt, cmdAsk, cmdShow} {
		if res := h.exec(id, promptArgs{Text: "hi"}); res.OK {
			t.Errorf("%s: ok = true", id)
		}
	}
	h.waitMessage("本体の拡張機能 API 0.22.0 以上が要ります（この本体は 0.21.0）")
}
