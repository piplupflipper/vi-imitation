//go:build linux

package main

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// この節は、式の評価とウォッチ式への追加（expression.go、evaluate.go、debug.evaluate、debug.watch。FR-481〜FR-483）のテストである。

// TestExprAt は、カーソルの位置から、識別子を . と ?. でつないだ範囲を取り出し、つなぎの手前が識別子でなければ断ることを確かめる。
// 入力の | の後の文字がカーソルの位置である。
//
// req: FR-481
func TestExprAt(t *testing.T) {
	for _, tc := range []struct {
		in, want string
		err      error
	}{
		{"|user.profile.name", "user", nil},
		{"user.pro|file.name", "user.profile", nil},
		{"\tx := user.profile.nam|e + 1", "user.profile.name", nil},
		{"a?.b?.|c", "a?.b?.c", nil},
		{"f(|x)", "x", nil},
		{"|f(x)", "f", nil},
		{"$scope._id|1", "$scope._id1", nil},
		{"利用者.名|前 = 1", "利用者.名前", nil},
		{"x = か\u3099|く.名", "か\u3099く", nil},
		{"f(...arg|s)", "args", nil},
		{"for i in 0..|n", "n", nil},
		{"a[|i]", "i", nil},
		{"a[::|step]", "step", nil},
		{"<-|ch", "ch", nil},
		{"foo().|bar", "", errPartialExpression},
		{"a[0].b.|c", "", errPartialExpression},
		{"  .|bar", "", errPartialExpression},
		{"a .|b", "", errPartialExpression},
		{"t.0.|name", "", errPartialExpression},
		{"p->|x", "", errPartialExpression},
		{"std::|x", "", errPartialExpression},
		{"this.#|x", "", errPartialExpression},
		{"a |+ b", "", errNoExpression},
		{"user|.name", "", errNoExpression},
		{"x = 1|23", "", errNoExpression},
		{"x = 0x|ff", "", errNoExpression},
		{"x = 1.|5", "", errNoExpression},
		{"|", "", errNoExpression},
		{"abc|", "", errNoExpression},
		{"\t|\tabc", "", errNoExpression},
	} {
		at := strings.Index(tc.in, "|")
		got, _, err := exprAt(tc.in[:at]+tc.in[at+1:], at)
		if got != tc.want || !errors.Is(err, tc.err) {
			t.Errorf("exprAt(%q) = %q, %v, want %q, %v", tc.in, got, err, tc.want, tc.err)
		}
	}
}

// TestContinued は、コメントを除いてコードの残る最初の前の行がつなぎで終わるときだけ、次の行の頭の名前へ式が続くとみなし、
// ピリオドで終わるコメントなどは続かないとみなすことを確かめる。
//
// req: FR-481
func TestContinued(t *testing.T) {
	for prev, want := range map[string]bool{
		"\tfmt.Println(val, b.next.": true, "user.": true, "user.  ": true, "foo().": true, "a[0].": true, "user?.": true, "p->": true, "std::": true,
		"t.0.": true, "this.#priv.": true, "利用者.": true, "\"abc\".": true,

		"": false, "\t": false, "x := 1": false, "f(a,": false,
		"// Set the value.": false, "\t// Set the value.": false, "# Set the value.": false, "x := 1 // the total.": false, "x = 1  # the total.": false,
		"* text.": false, " * text.": false, "/* text.": false, "// see std::": false,
		"f(args...": false, "for i in 0..": false, "x = 1.": false, "x ->": false,
		// 見分けられない形。文字列の中の「//」は、評価する側に倒す。印の無い文は断る側になる。
		"get(\"http://x\").": false, "Set the value.": true,
		// 間にコメントと空の行が挟まる形。つなぎのある行まで、コードの残らない行を飛ばす。
		"fmt.Println(b.next. // 次の箱": true, "user.next. // c": true, "user. /* c */": true, "user.next.  # c": true, "user./* a */ /* b": true,
		"b.next.\n\t// 値": true, "b.next.\n\t# 値": true, "b.next.\n": true, "b.next.\n\n \t\n// Set the value.\n": true,
		"b.next.\n/*\n Set the value.\n*/": true, "b.next. /* a\n b */": true, "/* a.\n b */ user.": true, "b.next.\n/**\n * a\n *\n */": true,
		"x := 1\n// Set the value.": false, "b.next.val\n\n": false, "\n\n": false, "f() // user.\n": false,
		"/*\nSet the value.\n*/": false, "/**\n * Set the value.\n */": false, "/** Set the value. */": false, "/* a. */ // b.": false,
		"x := 1 /* a.\n b.\n*/\n": false, "Set the value.\n*/": false, " * see http://x. */": false,
		"\"\"\"\nSet the value.\n\"\"\"": false, "\"\"\"Set the value.\"\"\"": false, "f(args... // c": false, "x = 1. # c": false, "x -> // c": false,
		// 文字列の中の「*/」は、行の終わりでなければコメントの終わりとみなさない。
		"cron(\"*/5\").": true, "glob(\"**/*.ts\")": false,
		// 掛け算で始まる行は、コメントの途中の行と見分けられない。
		"a\n* b.": false,
	} {
		lines := strings.Split(prev, "\n")
		if got := continued(func(i int) string { return lines[i] }, len(lines)); got != want {
			t.Errorf("continued(%q) = %v, want %v", prev, got, want)
		}
	}
	if continued(func(int) string { t.Error("a line before the first was read"); return "" }, 0) {
		t.Error("continued at the first line = true")
	}
}

// TestValueLabel は、型が長いときは型を切って値を見えるところに出し、収まるときは今のまま出すことと、切った型に、型の種類が分かる頭
// （*、[]、map[…]、func(…)）が残ることと、値の無い項目も型を切って幅に収め、値が無いことを添えることと、名前が長くて収まらないときは
// 全文の項目を付けることを確かめる。
//
// req: FR-481
func TestValueLabel(t *testing.T) {
	const (
		longType = "github.com/piplupflipper/vi-imitation/internal/configuration.BindingKind"
		options  = "github.com/piplupflipper/vi-imitation/internal/configuration.Options"
	)
	width := textWidth(valueRootID)
	item := func(v variable) ext.ViewItem {
		t.Helper()
		it, err := (*pane)(nil).variableItem(&varTree{fullText: true, info: map[string]varInfo{}}, sessionSnap{}, valueRootID, v, true)
		if err != nil {
			t.Fatal(err)
		}
		return it
	}
	for _, tc := range []struct {
		v    variable
		want string // 項目の表示。~ は切った型の残りで、中身は問わない
		full string // 全文の項目をつないだもの。空なら付けない
	}{
		{variable{Name: "x", Type: "int", Value: "42"}, "x: int = 42", ""},
		{variable{Name: "mode", Type: longType, Value: "42"}, "mode: …~configuration.BindingKind = 42", ""},
		{variable{Name: "mode", Type: longType, Value: "\"production\""}, "mode: …~configuration.BindingKind = \"production\"", ""},
		{variable{Name: "モード", Type: strings.Repeat("型", 60), Value: "値"}, "モード: …~型 = 値", ""},
		{variable{Name: "x", Type: strings.Repeat("T", 100000), Value: "42"}, "x: …~T = 42", ""},
		{variable{Name: strings.Repeat("n", 90), Type: "int", Value: "42"}, strings.Repeat("n", 90) + ": int = 42", "42"},
		{variable{Name: "x", Type: longType, Value: strings.Repeat("v", 90)}, "x: …~BindingKind = " + strings.Repeat("v", 19) + "…", strings.Repeat("v", 90)},
		{variable{Name: "x", Type: "string", Value: "a\xffb"}, "x: string = a\ufffdb", ""},
		// 型の種類が分かる頭を残す。関数の値は、戻り値の型の値に読めない。
		{variable{Name: "p", Type: "*" + options, Value: "*configuration.Options {Mode: 42}"}, "p: *…~.Options = *configuration.Opti…", "*configuration.Options {Mode: 42}"},
		{variable{Name: "l", Type: "[]" + options, Value: "[]"}, "l: []…~configuration.Options = []", ""},
		{variable{Name: "a", Type: "[4]*" + options, Value: "[4]"}, "a: [4]*…~configuration.Options = [4]", ""},
		{variable{Name: "m", Type: "map[string]*" + options, Value: "nil"}, "m: map[string]*…~configuration.Options = nil", ""},
		{variable{Name: "m", Type: "map[" + options + "][]string", Value: "nil"}, "m: map[…][]string = nil", ""},
		{variable{Name: "c", Type: "<-chan " + options, Value: "1/4"}, "c: <-chan …~configuration.Options = 1/4", ""},
		{variable{Name: "fn", Type: "func(" + options + ") " + longType, Value: "main.f"}, "fn: func(…) …~configuration.BindingKind = main.f", ""},
		{variable{Name: "fn", Type: "func(" + options + ")", Value: "main.f"}, "fn: func(…) = main.f", ""},
		{variable{Name: "fn", Type: "[]func(int) (" + options + ", error)", Value: "[]"}, "fn: []func(int) …~.Options, error) = []", ""},
		{variable{Name: "s", Type: "struct { Mode " + longType + " }", Value: "{}"}, "s: struct {…~.BindingKind } = {}", ""},
		{variable{Name: "x", Type: strings.Repeat("map[string]", 9) + "int", Value: "nil"}, "x: map[string]map[~… = nil", ""},
		{variable{Name: "x", Type: "map[" + strings.Repeat("T", 90), Value: "1"}, "x: …~TTT = 1", ""}, // 括弧の閉じていない型
		// 値の無い項目も型を切り、値が無いことを添える。収まる型には添えない。
		{variable{Name: "option", Type: "*" + options}, "option: *…~configuration.Options（値が無い）", ""},
		{variable{Name: "fn", Type: "func(" + options + ") " + longType}, "fn: func(…) …~.BindingKind（値が無い）", ""},
		{variable{Name: "o", Type: "string"}, "o: string", ""},
		{variable{Name: "まとめ"}, "まとめ", ""},
		// 名前が長くても、印を幅の中に出す。ちょうど収まる名前は切らない。
		{variable{Name: strings.Repeat("n", 70), Type: "*" + options}, "nn~n…: *….Options（値が無い）", ""},
		{variable{Name: strings.Repeat("名", 45), Type: "int"}, "名~名…: int（値が無い）", ""},
		{variable{Name: strings.Repeat("n", 90)}, "nn~n…（値が無い）", ""},
		{variable{Name: strings.Repeat("n", width-len(": int")), Type: "int"}, strings.Repeat("n", width-len(": int")) + ": int", ""},
	} {
		it := item(tc.v)
		before, after, cut := strings.Cut(tc.want, "~")
		ok := it.Label == tc.want
		if cut {
			ok = strings.HasPrefix(it.Label, before) && strings.HasSuffix(it.Label, after)
		}
		if !ok || (tc.v.Value == "" || len([]rune(tc.v.Name)) < 90) && ui.StringWidth(it.Label, 0) > width {
			t.Errorf("label of %.40q = %q (%d columns), want %q in %d columns", tc.v.Type, it.Label, ui.StringWidth(it.Label, 0), tc.want, width)
		}
		var full strings.Builder
		for _, l := range it.Children {
			full.WriteString(l.Label)
		}
		if full.String() != tc.full {
			t.Errorf("%.40q: the full text = %q, want %q", tc.v.Name, full.String(), tc.full)
		}
		for _, s := range it.Highlights {
			if s.Start < 0 || s.End > len(it.Label) || !utf8.ValidString(it.Label[s.Start:s.End]) {
				t.Errorf("%q: highlight %+v", it.Label, s)
			}
		}
	}
}

// evalText は、式の評価のテストで開くバッファ（番号 2）の中身である。
const evalText = "x big bad y\nholder.x text\nlocals\n利用者.名前 = items[0] + 1\nitems[0] +\n  1\nf().x 12\nuser.\n  profile.x\n// the value.\nx\n\n  big\nuser. // c\n\n  // d\n  x\n"

// evalHost は、paneHost に、evalText のバッファを足したものを返す。
func evalHost(t *testing.T, args []string, fake map[string]any) *host {
	t.Helper()
	h := paneHost(t, args, fake, nil)
	h.open(2, "/src/app/expr.go", evalText)
	return h
}

// evalCall は、式を取り出す操作の呼び出しである。text があればコマンドラインから、rg があればビジュアルモードから呼んだことにする。
type evalCall struct {
	op           ext.Operation
	line, column int
	rg           *ext.Range
	text         string
	sync         bool
	// state は、nil でなければ、editor/state で返す位置である（再生中のオペレーターでは、本体は操作の前の位置を返す）。
	state *ext.Position
}

// evaluate は、操作 c を buffer 2 で呼び、結果を返す。editor/state のカーソルは、呼んだ位置にする。
func (h *host) evaluate(ctx context.Context, c evalCall) (ext.ProviderInvokeResult, error) {
	h.t.Helper()
	p := ext.ProviderInvokeParams{
		Operation: c.op, Buffer: 2, Version: 1, Cursor: ext.Position{Line: c.line, Byte: c.column}, Range: c.rg, Sync: c.sync,
	}
	at := p.Cursor
	if c.rg != nil {
		at = c.rg.Start
	}
	if c.state != nil {
		at = *c.state
	}
	if c.text != "" {
		p.Args = json.RawMessage(mustJSON(h.t, ext.ProviderArgs{Text: c.text}))
	}
	h.setState(2, at)
	var res ext.ProviderInvokeResult
	err := h.conn.Call(ctx, ext.MethodProviderInvoke, p, &res)
	return res, err
}

// setState は、editor/state で返す、カーソルのあるバッファと位置を決める。
func (h *host) setState(buf ext.BufferID, at ext.Position) {
	h.mu.Lock()
	h.stateBuffer, h.stateCursor = buf, at
	h.mu.Unlock()
}

// mustEvaluate は、evaluate の結果の ok が want であることを確かめる。
func (h *host) mustEvaluate(c evalCall, want bool) {
	h.t.Helper()
	res, err := h.evaluate(h.ctx(), c)
	if err != nil || res.OK != want {
		h.t.Fatalf("%s %+v = %+v, %v, want ok = %v", c.op, c, res, err, want)
	}
}

// waitPopup は、popup/open が届くまで待ち、その部品の ID と中身を返す。カーソルの近くに、フォーカスを入れずに出すことを確かめる。
func (h *host) waitPopup() (ext.ViewID, ext.ViewComponent) {
	h.t.Helper()
	select {
	case p := <-h.popups:
		if p.Placement != ext.PopupAtCursor || p.Focus || p.Component.Kind != ext.ViewTree {
			h.t.Errorf("popup/open = %+v", p)
		}
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.nextView, p.Component
	case <-time.After(testTimeout):
		h.t.Fatal("popup/open did not arrive")
		return 0, ext.ViewComponent{}
	}
}

// noPopup は、少し待っても popup/open が届かないことを確かめる。
func (h *host) noPopup(what string) {
	h.t.Helper()
	select {
	case p := <-h.popups:
		h.t.Errorf("%s: popup/open %q was sent", what, labels(p.Component.Items))
	case <-time.After(100 * time.Millisecond):
	}
}

// waitTree は、ポップアップ id への view/update が届くまで待ち、その中身を返す。
func (h *host) waitTree(id ext.ViewID) ext.ViewComponent {
	h.t.Helper()
	deadline := time.After(testTimeout)
	for {
		select {
		case u := <-h.updates:
			if u.View == id {
				return u.Component
			}
		case <-deadline:
			h.t.Fatal("view/update of the popup did not arrive")
			return ext.ViewComponent{}
		}
	}
}

// expand は、ポップアップ id の項目 item を開いたことを知らせる。
func (h *host) expand(id ext.ViewID, item string) {
	h.t.Helper()
	h.notifyView(ext.MethodViewExpand, ext.ViewExpandParams{View: id, Item: item, Expanded: true})
}

// startStopped は、デバッグを始め、最初の停止の位置を出し終えるまで待つ。
func (h *host) startStopped() {
	h.t.Helper()
	h.mustExec(cmdStart, 0)
	h.waitStopped(1)
}

// waitStopped は、n 回目の停止の位置を出し終える（フレームが決まる）まで待つ。
func (h *host) waitStopped(n int) {
	h.t.Helper()
	h.waitOutput("stopped " + strconv.Itoa(n))
	deadline := time.Now().Add(testTimeout)
	for time.Now().Before(deadline) {
		ss, cur, _ := h.d.snapshot()
		if x, ok := current(ss, cur); ok && x.halted && !x.stopping && x.hasFrame {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	h.t.Fatal("the debuggee did not stop")
}

// TestEvaluate は、止まっている間に、カーソルの位置の式を選んでいるフレームで評価し（context は hover）、値をポップアップに木で出し、
// 構造を持つ値を開いて子を読めることと、デバッグしていないとき、式が無いとき、評価に失敗したときに知らせることを確かめる。
//
// req: FR-481
func TestEvaluate(t *testing.T) {
	h := evalHost(t, []string{"-hover"}, nil)
	h.mustEvaluate(evalCall{op: ext.OpDebugEvaluate}, false)
	h.waitMessage("デバッグしていない")
	h.startStopped()

	h.mustEvaluate(evalCall{op: ext.OpDebugEvaluate}, true)
	id, c := h.waitPopup()
	if l := labels(c.Items); l != "x: int = 1\n" || c.Items[0].HasChildren {
		t.Errorf("x = %q, %+v", l, c.Items[0])
	}
	h.waitOutput("evaluate hover x frame=1000")
	h.notifyView(ext.MethodViewClosed, ext.ViewClosedParams{View: id})

	// 式が無いときと、式を決められないときは、評価せずに知らせる。
	h.mustEvaluate(evalCall{op: ext.OpDebugEvaluate, column: 1}, false)
	h.waitMessage(errNoExpression.Error())
	h.mustEvaluate(evalCall{op: ext.OpDebugEvaluate, line: 6, column: 6}, false)
	h.waitMessage(errNoExpression.Error())
	h.mustEvaluate(evalCall{op: ext.OpDebugEvaluate, line: 6, column: 4}, false)
	h.waitMessage(errPartialExpression.Error())
	h.mustEvaluate(evalCall{op: ext.OpDebugEvaluate, line: 99}, false)
	h.waitMessage(errNoExpression.Error())
	// 前の行の終わりのつなぎから続く名前は、評価せず、ウォッチ式にも足さない。
	for _, op := range []ext.Operation{ext.OpDebugEvaluate, ext.OpDebugWatch} {
		for _, column := range []int{2, len("  profile.")} {
			h.mustEvaluate(evalCall{op: op, line: 8, column: column}, false)
			h.waitMessage(errPartialExpression.Error())
		}
		// 間にコメントと空の行があっても同じである。
		h.mustEvaluate(evalCall{op: op, line: 16, column: 2}, false)
		h.waitMessage(errPartialExpression.Error())
	}
	// ピリオドで終わるコメントの次の行と、空の行の次の行は評価する。
	for _, c := range []evalCall{{line: 10}, {line: 12, column: 2}} {
		c.op = ext.OpDebugEvaluate
		h.mustEvaluate(c, true)
		h.waitPopup()
	}

	// 評価の誤りは、受け付けた後に知らせる。
	h.mustEvaluate(evalCall{op: ext.OpDebugEvaluate, column: 6}, true)
	if m := h.waitMessage("式 bad を評価できない: could not evaluate bad"); m.Level != ext.MessageError {
		t.Errorf("the level of the error = %q", m.Level)
	}
	h.noPopup("a failed evaluation")

	// 子は 100 個ずつ読む。開いた続きは、そのポップアップへの view/update で届く。
	h.mustEvaluate(evalCall{op: ext.OpDebugEvaluate, column: 2}, true)
	id, c = h.waitPopup()
	if l := labels(c.Items); !strings.HasPrefix(l, "big: []int = []int len: 3000\n  [0]: int = 0\n") || !strings.HasSuffix(l, "  more: 残り 2900 個\n") {
		t.Errorf("big = %q", l)
	}
	h.expand(id, valueRootID+"\x1f!more100")
	if l := labels(h.waitTree(id).Items); !strings.HasSuffix(l, "  [199]: int = 199\n  more: 残り 2800 個\n") {
		t.Errorf("big after more = %q", l)
	}

	// 開いているポップアップは、止まった状態が変わったら閉じる（フォーカスを入れたポップアップの中からのステップ実行）。
	h.mustExec(cmdNext, 0)
	h.waitClose(id)
	h.waitStopped(2)

	// 選び直したフレームで評価する（y は呼んだ側のフレームでだけ評価できる）。
	h.mustEvaluate(evalCall{op: ext.OpDebugEvaluate, column: 10}, true)
	h.waitMessage("式 y を評価できない")
	if !h.d.selectFrame(h.current(), 1002) {
		t.Fatal("selectFrame failed")
	}
	h.mustEvaluate(evalCall{op: ext.OpDebugEvaluate, column: 10}, true)
	if _, c = h.waitPopup(); labels(c.Items) != "y = 7\n" {
		t.Errorf("y = %q", labels(c.Items))
	}
	h.waitOutput("evaluate hover y frame=1002")
	h.stopAndWait()
	h.mustEvaluate(evalCall{op: ext.OpDebugEvaluate}, false)
	h.waitMessage("デバッグしていない")
}

// TestEvaluateSelection は、選んだ範囲の文字列（多バイト文字、複数の行）とコマンドラインの引数を式にすることと、
// 空白だけの選択を断ることと、アダプターが supportsEvaluateForHovers を示さなければ context を repl にすることを確かめる。
//
// req: FR-482
func TestEvaluateSelection(t *testing.T) {
	h := evalHost(t, nil, nil)
	h.startStopped()
	name := "利用者.名前"
	for _, tc := range []struct {
		call evalCall
		expr string
	}{
		{evalCall{line: 3, column: len("利用者.")}, name},
		{evalCall{rg: &ext.Range{Start: ext.Position{Line: 3}, End: ext.Position{Line: 3, Byte: len(name) + 1}}}, name},
		{evalCall{rg: &ext.Range{Start: ext.Position{Line: 3, Byte: len(name) + 3}, End: ext.Position{Line: 4}}}, "items[0] + 1"},
		{evalCall{rg: &ext.Range{Start: ext.Position{Line: 0}, End: ext.Position{Line: 0, Byte: 1}}}, "x"},
		{evalCall{text: "  items[0] + 1 "}, "items[0] + 1"},
	} {
		tc.call.op = ext.OpDebugEvaluate
		h.mustEvaluate(tc.call, true)
		_, c := h.waitPopup()
		if l := labels(c.Items); !strings.HasPrefix(l, tc.expr+": ") {
			t.Errorf("%+v = %q, want the value of %q", tc.call, l, tc.expr)
		}
		h.waitOutput("evaluate repl " + tc.expr + " frame=1000")
	}
	// 改行は空白にする（"items[0] +\n  1"）。
	h.mustEvaluate(evalCall{op: ext.OpDebugEvaluate, rg: &ext.Range{Start: ext.Position{Line: 4}, End: ext.Position{Line: 6}}}, true)
	h.waitMessage("式 items[0] +   1 を評価できない")
	h.mustEvaluate(evalCall{op: ext.OpDebugEvaluate, rg: &ext.Range{Start: ext.Position{Line: 5}, End: ext.Position{Line: 5, Byte: 2}}}, false)
	h.waitMessage(errEmptySelection.Error())
	h.stopAndWait()
}

// TestEvaluateFullText は、1 行に出し切れない値と、改行を含む値の全文を、項目の下に折り返して出すことと、子を持つ変数では、
// 子の前の「値の全文」の項目を開いて読めることを確かめる。
//
// req: FR-481
func TestEvaluateFullText(t *testing.T) {
	h := evalHost(t, nil, nil)
	h.startStopped()
	h.mustEvaluate(evalCall{op: ext.OpDebugEvaluate, line: 1, column: 10}, true)
	_, c := h.waitPopup()
	root := c.Items[0]
	if !strings.HasPrefix(root.Label, "text: string = あいうえお") || !strings.HasSuffix(root.Label, "…") {
		t.Errorf("the root label = %q", root.Label)
	}
	// 長い行は、幅で折り返してつなぐと元に戻り、空の行と最後の行も残る。
	var lines []string
	for _, it := range root.Children {
		lines = append(lines, it.Label)
	}
	n := len(lines)
	if n < 4 || strings.Join(lines[:n-2], "") != strings.Repeat("あいうえお", 20) || lines[n-2] != "" || lines[n-1] != "end" {
		t.Errorf("the full text = %q", lines)
	}

	// 子を持つ変数の長い値は、閉じた「値の全文」の項目に出す。
	h.mustEvaluate(evalCall{op: ext.OpDebugEvaluate, line: 2}, true)
	id, c := h.waitPopup()
	if l := labels(c.Items); !strings.Contains(l, "…\n  値の全文\n  x: int = 1\n") {
		t.Errorf("locals = %q", l)
	}
	h.expand(id, valueRootID+textID)
	c = h.waitTree(id)
	var b strings.Builder
	for _, it := range find(c.Items, valueRootID+textID).Children {
		b.WriteString(it.Label)
	}
	if want := "main.Locals {" + strings.Repeat("field: 値, ", 20) + "}"; b.String() != want {
		t.Errorf("the full text of locals = %q, want %q", b.String(), want)
	}
	// 子の長い値も、開くと全文を読める。
	h.expand(id, valueRootID+"\x1fs")
	b.Reset()
	for _, it := range find(h.waitTree(id).Items, valueRootID+"\x1fs").Children {
		b.WriteString(it.Label)
	}
	if b.String() != strings.Repeat("long ", 400) {
		t.Errorf("the full text of s = %q", b.String())
	}

	// 行の多い値は、続きを開いて最後まで読める。
	h.mustEvaluate(evalCall{op: ext.OpDebugEvaluate, text: "lines"}, true)
	id, c = h.waitPopup()
	for range 2 {
		children := c.Items[0].Children
		more := children[len(children)-1]
		if !more.HasChildren {
			t.Fatalf("the last item = %+v, want more", more)
		}
		h.expand(id, more.ID)
		c = h.waitTree(id)
	}
	if n := len(c.Items[0].Children); n != 2500 {
		t.Errorf("lines = %d, want 2500", n)
	}
	h.stopAndWait()
}

// TestEvaluateRunning は、動いている間は evaluate を送らずに知らせることを確かめる。
//
// req: FR-481
func TestEvaluateRunning(t *testing.T) {
	h := evalHost(t, []string{"-hover"}, map[string]any{"idle": true})
	h.mustExec(cmdStart, 0)
	h.waitOutput("hello from debuggee")
	h.mustEvaluate(evalCall{op: ext.OpDebugEvaluate}, false)
	h.waitMessage("動いている間は、式を評価できない")
	h.mustEvaluate(evalCall{op: ext.OpDebugEvaluate, text: "x"}, false)
	h.waitMessage("動いている間は、式を評価できない")
	h.mustExec(cmdStop, 0)
	for {
		select {
		case s := <-h.outputs:
			if strings.Contains(s, "evaluate") {
				t.Errorf("evaluate was sent while running: %q", s)
			}
			continue
		default:
		}
		break
	}
	h.waitEnded()
}

// TestEvaluateStale は、応答を待つ間にステップ実行したら、遅れて届いた前の停止の値を出さず、止まり直した後の評価は新しい値を出すことを
// 確かめる。待つ間も、本体からの ping と、ステップ実行の操作には応答する。
//
// req: FR-481
func TestEvaluateStale(t *testing.T) {
	h := evalHost(t, []string{"-hover"}, map[string]any{"evaluateDelayMs": 500})
	h.startStopped()
	h.mustEvaluate(evalCall{op: ext.OpDebugEvaluate}, true)
	h.waitOutput("evaluate requested")
	if err := h.conn.Call(h.ctx(), ext.MethodPing, struct{}{}, nil); err != nil {
		t.Fatalf("ping: %v", err)
	}
	h.mustExec(cmdNext, 0)
	h.waitStopped(2)
	h.waitOutput("evaluate responded")
	h.noPopup("the value of the previous stop")
	// 値を出さないことは知らせない（止まった位置の知らせを上書きしないため）。
	for done := false; !done; {
		select {
		case m := <-h.msgs:
			if strings.Contains(m.Text, "評価") {
				t.Errorf("a stale evaluation was reported: %q", m.Text)
			}
		default:
			done = true
		}
	}
	h.mustEvaluate(evalCall{op: ext.OpDebugEvaluate}, true)
	if _, c := h.waitPopup(); labels(c.Items) != "x: int = 2\n" {
		t.Errorf("x after the step = %q", labels(c.Items))
	}
	h.stopAndWait()
}

// TestEvaluateStopping は、止まった位置を読んでいる途中（選んでいるフレームが決まる前）は、評価を断って知らせることを確かめる。
//
// req: FR-481
func TestEvaluateStopping(t *testing.T) {
	h := evalHost(t, []string{"-hover"}, map[string]any{"stackTraceDelayMs": 1000})
	h.mustExec(cmdStart, 0)
	// stackTrace の応答を待つ間は、次の event（出力）を処理しないので、出力でなく状態を見て待つ。
	for deadline := time.Now().Add(testTimeout); !h.d.stoppingAny(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the debuggee did not stop")
		}
	}
	h.mustEvaluate(evalCall{op: ext.OpDebugEvaluate}, false)
	h.waitMessage("止まった位置を読んでいる途中")
	h.stopAndWait()
}

// TestEvaluateReclosed は、開いた項目の子の応答を待つ間に閉じ直したら、応答の後も閉じたままにすることを確かめる。
//
// req: FR-481
func TestEvaluateReclosed(t *testing.T) {
	h := evalHost(t, []string{"-hover"}, map[string]any{"variablesDelayMs": 300})
	h.startStopped()
	h.mustEvaluate(evalCall{op: ext.OpDebugEvaluate, line: 1}, true)
	id, _ := h.waitPopup()
	item := valueRootID + "\x1flocals"
	toggle := func(open bool) {
		h.notifyView(ext.MethodViewExpand, ext.ViewExpandParams{View: id, Item: item, Expanded: open})
	}
	closed := func(what string) {
		t.Helper()
		if it := find(h.waitTree(id).Items, item); it == nil || it.Expanded == nil || *it.Expanded {
			t.Errorf("%s: the item = %+v, want closed", what, it)
		}
	}
	toggle(true)
	h.waitOutput("variables requested")
	toggle(false)
	h.waitOutput("variables responded")
	closed("closed while reading")
	// 送った木と行き違いに閉じても、閉じた木を送り直す。
	toggle(true)
	if it := find(h.waitTree(id).Items, item); it == nil || len(it.Children) == 0 {
		t.Errorf("reopened item = %+v", it)
	}
	toggle(false)
	closed("closed after reading")
	h.stopAndWait()
}

// TestEvaluateNeverAnswered は、アダプターが evaluate に応答しなくても、ステップ実行と次の評価が進むことと、次の評価の後に、
// 前の評価を待ち続けないことを確かめる。
//
// req: FR-481
func TestEvaluateNeverAnswered(t *testing.T) {
	h := evalHost(t, []string{"-hover"}, map[string]any{"evaluateDelayMs": 3600000})
	h.startStopped()
	h.mustEvaluate(evalCall{op: ext.OpDebugEvaluate}, true)
	h.waitOutput("evaluate requested")
	h.d.eval.mu.Lock()
	first := h.d.eval.pending
	h.d.eval.mu.Unlock()
	h.mustEvaluate(evalCall{op: ext.OpDebugEvaluate, column: 2}, true)
	if _, c := h.waitPopup(); !strings.HasPrefix(labels(c.Items), "big") {
		t.Errorf("the popup = %q", labels(c.Items))
	}
	if first == nil || first.ctx.Err() == nil {
		t.Error("the first evaluation is still waiting")
	}
	h.mustExec(cmdNext, 0)
	h.waitStopped(2)
	h.stopAndWait()
}

// TestEvaluateMoved は、応答を待つ間にカーソルを動かしたら、ホバーと同じく値を出さないことを確かめる。
//
// req: FR-481
func TestEvaluateMoved(t *testing.T) {
	h := evalHost(t, []string{"-hover"}, map[string]any{"evaluateDelayMs": 200})
	h.startStopped()
	h.mustEvaluate(evalCall{op: ext.OpDebugEvaluate}, true)
	h.waitOutput("evaluate requested")
	h.setState(2, ext.Position{Line: 1})
	h.waitOutput("evaluate responded")
	h.noPopup("a moved cursor")
	h.stopAndWait()
}

// TestEvaluateClosed は、子の応答を待つ間にポップアップを閉じたら、後から届いた子を送らないことと、ポップアップの開閉が、
// ペインの区画の開いた変数とカーソルを変えないことを確かめる。
//
// req: FR-481
func TestEvaluateClosed(t *testing.T) {
	h := evalHost(t, []string{"-hover"}, map[string]any{"variablesDelayMs": 300})
	h.toggleUI()
	pane := h.waitPane()
	h.addWatch(pane.id, keyWatchesAppend, "none", "nested")
	h.waitLabel(secWatches, "nested  （デバッグしていない）")
	h.startStopped()
	h.waitLabel(secWatches, "next = depth 1")
	h.notifyView(ext.MethodViewExpand, ext.ViewExpandParams{View: pane.id, Item: "w1\x1fnext", Expanded: true, Child: secWatches})
	h.waitLabel(secWatches, "next = depth 2")
	expanded := func() map[string]bool {
		ch := make(chan map[string]bool, 1)
		h.d.pane.post(func() { ch <- maps.Clone(h.d.pane.watches.expanded) })
		return <-ch
	}
	before := expanded()

	h.mustEvaluate(evalCall{op: ext.OpDebugEvaluate, line: 1}, true)
	id, c := h.waitPopup()
	if l := labels(c.Items); l != "holder: Holder = {...}\n  locals: Locals = {...}\n" {
		t.Fatalf("holder = %q", l)
	}
	h.expand(id, valueRootID+"\x1flocals")
	h.waitOutput("variables requested")
	h.notifyView(ext.MethodViewClosed, ext.ViewClosedParams{View: id})
	h.waitOutput("variables responded")
	deadline := time.After(100 * time.Millisecond)
	for done := false; !done; {
		select {
		case u := <-h.updates:
			t.Errorf("view/update %d %s was sent after the popup closed", u.View, u.Child)
		case v := <-h.closes:
			t.Errorf("view/close %d was sent for the closed popup", v)
		case <-deadline:
			done = true
		}
	}
	if after := expanded(); !maps.Equal(before, after) {
		t.Errorf("expanded items of the pane = %v, want %v", after, before)
	}
	h.stopAndWait()
}

// TestEvaluateReplay は、再生中（sync）は、ポップアップを開いてから応答し、評価に失敗したら ok を false で返すことと、
// 本体が待つのをやめたら、後から届いた値を出さないことを確かめる。
//
// req: FR-481, FR-19
func TestEvaluateReplay(t *testing.T) {
	h := evalHost(t, []string{"-hover"}, nil)
	h.startStopped()
	h.mustEvaluate(evalCall{op: ext.OpDebugEvaluate, sync: true}, true)
	select {
	case <-h.popups:
	default:
		t.Error("the replayed evaluation replied before opening the popup")
	}
	// 下から上へ選んだ範囲では、editor/state は範囲の始まりと違う行を返すが、値を出す。
	h.mustEvaluate(evalCall{
		op: ext.OpDebugEvaluate, rg: &ext.Range{Start: ext.Position{}, End: ext.Position{Byte: 1}}, state: &ext.Position{Line: 3}, sync: true,
	}, true)
	h.waitPopup()
	// 応答した後も、ポップアップの子を読める。
	h.mustEvaluate(evalCall{op: ext.OpDebugEvaluate, line: 1, sync: true}, true)
	id, _ := h.waitPopup()
	h.expand(id, valueRootID+"\x1flocals")
	if l := labels(h.waitTree(id).Items); !strings.Contains(l, "x: int = 1") {
		t.Errorf("holder after expanding = %q", l)
	}
	h.mustEvaluate(evalCall{op: ext.OpDebugEvaluate, column: 6, sync: true}, false)
	h.waitMessage("式 bad を評価できない")
	h.stopAndWait()

	h = evalHost(t, []string{"-hover"}, map[string]any{"evaluateDelayMs": 200})
	h.startStopped()
	ctx, cancel := context.WithCancel(h.ctx())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := h.evaluate(ctx, evalCall{op: ext.OpDebugEvaluate, sync: true})
		done <- err
	}()
	h.waitOutput("evaluate requested")
	cancel()
	if err := <-done; err == nil {
		t.Error("the cancelled replay returned no error")
	}
	h.waitOutput("evaluate responded")
	h.noPopup("a cancelled replay")
	h.stopAndWait()
}

// TestDebugWatch は、カーソルの位置と選んだ範囲とコマンドラインの引数の式を、デバッグしていない間とペインを閉じている間も
// ウォッチ式の末尾に足し、同じ式は足さずに知らせ、ペインの区画のカーソルを動かさないことを確かめる。
//
// req: FR-483
func TestDebugWatch(t *testing.T) {
	h := evalHost(t, nil, nil)
	h.mustEvaluate(evalCall{op: ext.OpDebugWatch}, true)
	h.waitMessage("ウォッチ式に足した: x")
	h.mustEvaluate(evalCall{op: ext.OpDebugWatch, line: 3, column: len("利用者.")}, true)
	h.waitMessage("ウォッチ式に足した: 利用者.名前")
	h.mustEvaluate(evalCall{op: ext.OpDebugWatch, text: "x"}, true)
	h.waitMessage("式 x は既にある")
	h.mustEvaluate(evalCall{op: ext.OpDebugWatch, column: 1}, false)
	h.waitMessage(errNoExpression.Error())
	select {
	case p := <-h.panes:
		t.Errorf("the pane was opened: %+v", p)
	default:
	}

	h.toggleUI()
	p := h.waitPane()
	c := childOf(t, p.params.Component, secWatches)
	if l := labels(c.Items); l != "x  （デバッグしていない）\n利用者.名前  （デバッグしていない）\n" || c.Cursor != "" {
		t.Errorf("watches = %q, cursor = %q", l, c.Cursor)
	}
	h.startStopped()
	h.waitLabel(secWatches, "x = 1")
	h.mustEvaluate(evalCall{op: ext.OpDebugWatch, rg: &ext.Range{Start: ext.Position{Line: 0, Byte: 2}, End: ext.Position{Line: 0, Byte: 5}}}, true)
	h.waitMessage("ウォッチ式に足した: big")
	if c := h.waitLabel(secWatches, "big = []int len: 3000"); c.Cursor != "" {
		t.Errorf("cursor after adding = %q, want unchanged", c.Cursor)
	}
	h.stopAndWait()
}
