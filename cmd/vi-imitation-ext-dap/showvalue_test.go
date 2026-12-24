//go:build linux

package main

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
)

// この節は、値の全文を出す K（showValue、showSectionValue、valuePopup.showFull。FR-501）と、スコープの区画の c（copyValue。FR-502）の
// テストである。

// waitText は、値の全文の popup/open が届くまで待ち、その部品を返す。中央に出すテキストの部品であることを確かめる。
func (h *host) waitText() ext.ViewComponent {
	h.t.Helper()
	select {
	case p := <-h.popups:
		if p.Placement != ext.PopupCenter || p.Component.Kind != ext.ViewText {
			h.t.Errorf("popup/open = %+v, want a text in the center", p)
		}
		return p.Component
	case <-time.After(testTimeout):
		h.t.Fatal("popup/open of the full text did not arrive")
		return ext.ViewComponent{}
	}
}

// noValue は、少し待っても、popup/open と register/set が届かないことを確かめる。
func (h *host) noValue(what string) {
	h.t.Helper()
	select {
	case p := <-h.popups:
		h.t.Errorf("%s: popup/open %q was sent", what, p.Component.Text)
	case r := <-h.registers:
		h.t.Errorf("%s: register/set %+v was sent", what, r)
	case <-time.After(100 * time.Millisecond):
	}
}

// keySync は、再生中のキー（view/keySync）を送り、その結果を返す。
func (h *host) keySync(p ext.ViewKeyParams) ext.ViewKeyResult {
	h.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
	defer cancel()
	var res ext.ViewKeyResult
	if err := h.conn.Call(ctx, ext.MethodViewKeySync, p, &res); err != nil {
		h.t.Fatalf("view/keySync %s: %v", p.ID, err)
	}
	return res
}

// TestScopesValue は、スコープの区画の K が、カーソルの変数の値の全文（500 文字を超える値、改行を含む値、多バイト文字）を中央のポップアップに
// 出し、c が同じ文字列をレジスターへ入れることを、clipboard の評価に対応するアダプターとしないアダプターで確かめる。
// 値の無い項目、スコープの見出し、more の項目では、評価せずに知らせる。再生中の c は中身を応答で返し、K は開いてから応答する。
//
// req: FR-501, FR-502
func TestScopesValue(t *testing.T) {
	for _, tc := range []struct {
		name   string
		args   []string
		prefix string // clipboard の評価の結果に、代役のアダプターが付ける文字列
	}{{"clipboard", []string{"-clipboard"}, "clip:"}, {"displayed", nil, ""}} {
		t.Run(tc.name, func(t *testing.T) {
			h := paneHost(t, tc.args, map[string]any{"valueVariables": true}, map[string]any{"defaultSection": secScopes})
			h.toggleUI()
			p := h.waitPane()
			for _, key := range []string{keyShowValue, keyScopesCopy} {
				h.key(p.id, secScopes, key, "none")
				h.waitMessage("デバッグしていないので、値を読めない")
			}
			h.mustExec(cmdStart, 0)
			h.waitLabel(secScopes, "multi: string = 値1 値2")
			for _, v := range []struct{ item, want, hint string }{
				{"Locals\x1fs", strings.Repeat("long ", 400), "s（0y$"}, // evaluateName が無いので、表示している値の切る前のもの
				{"Locals\x1fx", tc.prefix + "1", "x（0y$"},
				{"Locals\x1fmulti", tc.prefix + "値1\n値2\n", "multi（ggyG"},
			} {
				h.key(p.id, secScopes, keyShowValue, v.item)
				if c := h.waitText(); c.Text != v.want || !strings.HasPrefix(c.Title, v.hint) {
					t.Errorf("K on %q = %q %q, want %q", v.item, c.Title, c.Text, v.want)
				}
				linewise := strings.HasSuffix(v.want, "\n")
				h.key(p.id, secScopes, keyScopesCopy, v.item)
				h.waitRegister(ext.RegisterSetParams{Text: v.want, Linewise: linewise})
				h.keyRegister(p.id, secScopes, keyScopesCopy, v.item, "a")
				h.waitRegister(ext.RegisterSetParams{Register: "a", Text: v.want, Linewise: linewise})
			}
			for _, item := range []string{"Locals", "Locals\x1fempty", "Locals\x1fbig\x1f!more100", runningID} {
				h.key(p.id, secScopes, keyShowValue, item)
				h.waitMessage("全文を出す値が無い")
				h.key(p.id, secScopes, keyScopesCopy, item)
				h.waitMessage("コピーする値が無い")
			}
			h.noValue("an item without a value")

			res := h.keySync(ext.ViewKeyParams{View: p.id, ID: keyScopesCopy, Item: "Locals\x1fmulti", Child: secScopes, Register: "c"})
			want := ext.RegisterSetParams{Register: "c", Text: tc.prefix + "値1\n値2\n", Linewise: true}
			if res.Register == nil || *res.Register != want {
				t.Errorf("c in a replay = %+v, want %+v", res.Register, want)
			}
			if res := h.keySync(ext.ViewKeyParams{View: p.id, ID: keyScopesCopy, Item: "Locals", Child: secScopes}); res.Register != nil {
				t.Errorf("c on a scope in a replay = %+v", res.Register)
			}
			h.noValue("c in a replay")
			// K は、ポップアップを開いた応答を受けてから応答する。値が無ければ、すぐ応答する。
			h.keySync(ext.ViewKeyParams{View: p.id, ID: keyShowValue, Item: "Locals\x1fx", Child: secScopes})
			select {
			case <-h.popups:
			default:
				t.Error("K in a replay was answered before popup/open")
			}
			h.keySync(ext.ViewKeyParams{View: p.id, ID: keyShowValue, Item: "Locals", Child: secScopes})

			h.mustExec(cmdNext, 0)
			if all := h.outputsUntil("stopped 2"); strings.Contains(all, "clipboard empty") {
				t.Errorf("an item without a value was evaluated: %q", all)
			}
			h.stopAndWait()
		})
	}
}

// TestScopesValueRunning は、動いている間の K と c が、アダプターへ何も送らずに知らせることを確かめる。
//
// req: FR-501, FR-502
func TestScopesValueRunning(t *testing.T) {
	h := paneHost(t, []string{"-clipboard"}, map[string]any{"stopDelayMs": 1000}, map[string]any{"defaultSection": secScopes})
	h.toggleUI()
	p := h.waitPane()
	h.mustExec(cmdStart, 0)
	h.waitLabel(secScopes, "x: int = 1")
	h.mustExec(cmdNext, 0)
	h.waitLabel(secScopes, runningLabel)
	h.key(p.id, secScopes, keyShowValue, "Locals\x1fx")
	h.waitMessage("動いている間は、値を読めない")
	h.key(p.id, secScopes, keyScopesCopy, "Locals\x1fx")
	h.waitMessage("動いている間は、値を読めない")
	h.noValue("while running")
	if all := h.outputsUntil("stopped 2"); strings.Contains(all, "evaluate") {
		t.Errorf("evaluate was sent while running: %q", all)
	}
	h.stopAndWait()
}

// TestScopesValueStale は、K と c の clipboard の評価の応答を待つ間にステップ実行したら、遅れて届いた値を出さず、レジスターへも入れずに、
// 知らせることを確かめる。
//
// req: FR-501, FR-502
func TestScopesValueStale(t *testing.T) {
	h := paneHost(t, []string{"-clipboard"}, map[string]any{"clipboardDelayMs": 400}, map[string]any{"defaultSection": secScopes})
	h.toggleUI()
	p := h.waitPane()
	h.mustExec(cmdStart, 0)
	for i, key := range []string{keyShowValue, keyScopesCopy} {
		h.waitLabel(secScopes, "x: int = "+string(rune('1'+i)))
		h.key(p.id, secScopes, key, "Locals\x1fx")
		h.waitOutput("evaluate requested")
		h.mustExec(cmdNext, 0)
		h.waitMessage("止まった状態が変わったので、値を出さない")
		h.noValue(key)
	}
	h.stopAndWait()
}

// TestWatchesShowValue は、ウォッチ式の区画の K が、式と、その子の変数の値の全文と、評価の誤りの全文を出すことと、値を持たない区画の K が、
// そのことを知らせることを確かめる。
//
// req: FR-501
func TestWatchesShowValue(t *testing.T) {
	h := paneHost(t, []string{"-clipboard"}, nil, nil)
	h.toggleUI()
	p := h.waitPane()
	for _, expr := range []string{"crlf", "bad", "locals"} {
		h.addWatch(p.id, keyWatchesAppend, "none", expr)
		h.waitLabel(secWatches, expr+"  （デバッグしていない）")
	}
	h.mustExec(cmdStart, 0)
	h.waitLabel(secWatches, "x: int = 1")
	for _, v := range []struct{ item, title, want string }{
		{"w1", "crlf（ggyG", "clip:値1\n値2\n"},
		{"w2", "bad の評価の誤り（0y$", "could not evaluate bad"},
		{"w3", "locals（0y$", "clip:main.Locals {" + strings.Repeat("field: 値, ", 20) + "}"},
		{"w3\x1fs", "s（0y$", strings.Repeat("long ", 400)},
	} {
		h.key(p.id, secWatches, keyShowValue, v.item)
		if c := h.waitText(); c.Text != v.want || !strings.HasPrefix(c.Title, v.title) {
			t.Errorf("K on %q = %q %q, want %q %q", v.item, c.Title, c.Text, v.title, v.want)
		}
	}
	h.key(p.id, secWatches, keyShowValue, "w3\x1fbig\x1f!more100")
	h.waitMessage("全文を出す値が無い")
	h.key(p.id, secThreads, keyShowValue, "t1/1")
	h.waitMessage("この区画の項目に、全文を出す値は無い")
	h.keySync(ext.ViewKeyParams{View: p.id, ID: keyShowValue, Item: "t1/1", Child: secThreads})
	h.noValue("an item without a value")
	h.stopAndWait()
}

// TestIsNamePath は、識別子を . と ?. でつないだだけの式と、それ以外の式を見分けることを確かめる。
//
// req: FR-501
func TestIsNamePath(t *testing.T) {
	for expr, want := range map[string]bool{
		"long": true, "user.profile.name": true, "user?.name": true, "a?.b?.c": true, "$scope._id1": true, "利用者.名前": true, "か\u3099く": true,
		"": false, ".a": false, "a.": false, "a..b": false, "...a": false, "a??.b": false, "a ? b : c": false, "a?.[0]": false, "a?.()": false,
		"items[0]": false, "f()": false, "user.tags.push(\"c\")": false, "a + b": false, "x = 1": false, "x++": false, "-x": false, "*p": false,
		"a. b": false, "a b": false, "42": false, "1.5": false, "t.0": false, "p->x": false, "std::x": false, "this.#x": false, "a;b": false,
		"a.b\n": false, "`a`": false, "a!.b": false, "a.f().b": false,
	} {
		if got := isNamePath(expr); got != want {
			t.Errorf("isNamePath(%q) = %v, want %v", expr, got, want)
		}
	}
}

// TestEvaluateShowValueOnce は、値のポップアップの K が、識別子を . と ?. でつないだだけの式なら clipboard で評価し直し、それ以外の式なら、
// 式の項目も子の項目も evaluate を 1 回も送らずに、持っている値の全文を出すことを、アダプターに届いた evaluate を数えて確かめる。
// 選んだ式も、形が同じなら同じに扱う。
//
// req: FR-501
func TestEvaluateShowValueOnce(t *testing.T) {
	const selected = "holder.x" // evalText の 2 行目の頭
	names := []string{"long", "user.profile.name", "user?.name", selected}
	others := []string{"user.tags.push(\"c\")", "items[0]", "f()", "a + b", "x = 1", "x++"}
	h := evalHost(t, []string{"-hover", "-clipboard"}, map[string]any{"valueExpressions": append(slices.Clone(names), others...)})
	h.startStopped()
	held := strings.Repeat("value ", 100)
	for i, expr := range append(slices.Clone(names), others...) {
		call := evalCall{op: ext.OpDebugEvaluate, text: expr}
		if expr == selected {
			call = evalCall{op: ext.OpDebugEvaluate, rg: &ext.Range{Start: ext.Position{Line: 1}, End: ext.Position{Line: 1, Byte: len(selected)}}}
		}
		h.mustEvaluate(call, true)
		id, _ := h.waitPopup()
		prefix, again := "", 0
		if i < len(names) {
			prefix, again = "clip:", 2
		}
		// 子の x は evaluateName を持ち、評価し直してよい木では clipboard で評価する。
		for _, v := range []struct{ item, want string }{{valueRootID, prefix + held}, {valueRootID + "\x1fx", prefix + "1"}} {
			h.key(id, "", keyShowValue, v.item)
			if c := h.waitText(); c.Text != v.want {
				t.Errorf("%s: K on %q = %q, want %q", expr, v.item, c.Text, v.want)
			}
		}
		// 評価できない式を最後に評価し、それが届くまでの evaluate を数える（ポップアップを出したときの 1 回と、この 1 回を除く）。
		h.mustEvaluate(evalCall{op: ext.OpDebugEvaluate, text: "marker"}, true)
		all := h.outputsUntil("evaluate hover marker")
		if n := strings.Count(all, "evaluate ") - 2; n != again || strings.Count(all, "evaluate clipboard ") != again {
			t.Errorf("%s: %d evaluate requests after K, want %d: %q", expr, n, again, all)
		}
		h.waitMessage("式 marker を評価できない")
	}
	h.stopAndWait()
}

// TestEvaluateShowValue は、値のポップアップの K が、式、子の変数、折り返して出した全文の行、「値の全文」の項目のどれでも、その変数の値の
// 全文を出すことと、子の続きを読む項目では知らせることを確かめる。
//
// req: FR-501
func TestEvaluateShowValue(t *testing.T) {
	h := evalHost(t, []string{"-hover", "-clipboard"}, map[string]any{"clipboardDelayMs": 200})
	h.startStopped()
	h.mustEvaluate(evalCall{op: ext.OpDebugEvaluate, line: 2}, true)
	id, _ := h.waitPopup()
	h.expand(id, valueRootID+"\x1fs")
	h.waitTree(id)
	h.expand(id, valueRootID+textID)
	h.waitTree(id)
	h.expand(id, valueRootID+"\x1fbig")
	h.waitTree(id)
	locals, long := "clip:main.Locals {"+strings.Repeat("field: 値, ", 20)+"}", strings.Repeat("long ", 400)
	for _, v := range []struct{ item, want string }{
		{valueRootID, locals},
		{valueRootID + textID, locals},
		{valueRootID + textID + "\x1f0", locals},
		{valueRootID + "\x1fs", long},
		{valueRootID + "\x1fs\x1f0", long},
		{valueRootID + "\x1fbig\x1f[3]", "3"},
	} {
		h.key(id, "", keyShowValue, v.item)
		if c := h.waitText(); c.Text != v.want {
			t.Errorf("K on %q = %q, want %q", v.item, c.Text, v.want)
		}
	}
	h.key(id, "", keyShowValue, valueRootID+"\x1fbig\x1f!more100")
	h.waitMessage("全文を出す値が無い")
	h.keySync(ext.ViewKeyParams{View: id, ID: keyShowValue, Item: valueRootID})
	select {
	case <-h.popups:
	default:
		t.Error("K in a replay was answered before popup/open")
	}
	// 値のポップアップが使わないキーにも、すぐ応答する（応答しないと、本体の再生が期限まで待つ）。
	h.keySync(ext.ViewKeyParams{View: id, ID: keyScopesCopy, Item: valueRootID})
	h.stopAndWait()
}

// TestEvaluateShowValueClosed は、K の clipboard の評価の応答を待つ間に値のポップアップが閉じたら、全文を出さず、知らせもせずに、
// その K と、まだ処理していなかった K に応答することを確かめる。
//
// req: FR-501
func TestEvaluateShowValueClosed(t *testing.T) {
	h := evalHost(t, []string{"-hover", "-clipboard"}, map[string]any{"clipboardDelayMs": 500})
	h.startStopped()
	h.mustEvaluate(evalCall{op: ext.OpDebugEvaluate}, true)
	id, _ := h.waitPopup()
	deadline := time.Now().Add(testTimeout)
	var v *valuePopup
	for v == nil { // 拡張機能が popup/open の応答を受けて ID を覚えるまで待つ
		if time.Now().After(deadline) {
			t.Fatalf("the popup %d is not open", id)
		}
		time.Sleep(time.Millisecond)
		h.d.eval.mu.Lock()
		v = h.d.eval.open[id]
		h.d.eval.mu.Unlock()
	}
	done := make(chan struct{}, 2)
	press := func() {
		defer func() { done <- struct{}{} }() // 応答が無くて keySync が止めたときも、待ち続けない
		h.keySync(ext.ViewKeyParams{View: id, ID: keyShowValue, Item: valueRootID})
	}
	go press()
	h.waitOutput("evaluate requested") // このテストで最初の clipboard の評価なので、上の K のものである
	go press()
	for queued := 0; queued == 0; {
		if time.Now().After(deadline) {
			t.Fatal("the second K was not queued")
		}
		time.Sleep(time.Millisecond)
		v.mu.Lock()
		queued = len(v.events)
		v.mu.Unlock()
	}
	h.notifyView(ext.MethodViewClosed, ext.ViewClosedParams{View: id})
	<-done
	<-done
	h.waitOutput("evaluate responded")
	h.noValue("K in the closed popup")
	for {
		select {
		case m := <-h.msgs:
			if strings.Contains(m.Text, "値") {
				t.Errorf("K in the closed popup reported %q", m.Text)
			}
			continue
		default:
		}
		break
	}
	h.stopAndWait()
}
