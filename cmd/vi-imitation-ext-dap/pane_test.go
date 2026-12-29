//go:build linux

package main

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/piplupflipper/vi-imitation/ext"
)

// この節は、デバッグの情報のペイン（pane.go、paneviews.go。FR-108、FR-277〜FR-278、FR-289〜FR-291、FR-295、FR-302〜FR-306）のテストである。

// paneHost は、テスト用のアダプター（args を付けて起動する）と、ファイルの種類 go の構成 1 つ（fake の項目が fake）と、
// 設定の ui（nil なら書かない）で拡張機能を初期化し、srcPath を開いて、2 行目と 5 行目にブレークポイントを置いた本体の役を返す。
func paneHost(t *testing.T, args []string, fake, ui map[string]any) *host {
	t.Helper()
	if fake == nil {
		fake = map[string]any{}
	}
	s := map[string]any{
		"adapters":       map[string]any{"fake": fakeDef(transportStdio, args...)},
		"configurations": map[string]any{"go": []any{map[string]any{"name": "parent", "type": "fake", "request": "launch", "fake": fake}}},
	}
	if ui != nil {
		s["ui"] = ui
	}
	h := newHost(t, mustJSON(t, s))
	h.openFT(srcPath, "go")
	h.mustExec(cmdToggleBreakpoint, 2)
	h.mustExec(cmdToggleBreakpoint, 5)
	h.waitSigns(bp5Signs...)
	return h
}

// toggleUI は、debug.toggleUI を呼ぶ。
func (h *host) toggleUI() {
	h.t.Helper()
	h.mustExec(ext.OpDebugToggleUI, 0)
}

// waitUpdate は、子 child を指す view/update のうち、部品が ok を満たすものが届くまで待ち、その部品を返す。途中のものは seen に足す。
func (h *host) waitUpdate(child string, ok func(ext.ViewComponent) bool, seen *[]ext.ViewComponent) ext.ViewComponent {
	h.t.Helper()
	deadline := time.After(testTimeout)
	var last ext.ViewComponent
	for {
		select {
		case u := <-h.updates:
			if u.Child != child {
				continue
			}
			if seen != nil {
				*seen = append(*seen, u.Component)
			}
			last = u.Component
			if ok(u.Component) {
				return u.Component
			}
		case <-deadline:
			h.t.Fatalf("view/update of %s did not arrive; last = %s", child, labels(last.Items))
			return ext.ViewComponent{}
		}
	}
}

// waitLabel は、子 child の木か一覧に、label を含む項目が出る view/update まで待つ。
func (h *host) waitLabel(child, label string) ext.ViewComponent {
	h.t.Helper()
	return h.waitUpdate(child, func(c ext.ViewComponent) bool { return strings.Contains(labels(c.Items), label) }, nil)
}

// labels は、項目の木を、深さを空白 2 つの字下げで表した行にする（開いていない項目の子は出さない）。
func labels(items []ext.ViewItem) string {
	var b strings.Builder
	var walk func([]ext.ViewItem, int)
	walk = func(items []ext.ViewItem, depth int) {
		for _, it := range items {
			b.WriteString(strings.Repeat("  ", depth) + it.Label + "\n")
			if it.Expanded == nil || *it.Expanded {
				walk(it.Children, depth+1)
			}
		}
	}
	walk(items, 0)
	return b.String()
}

// find は、木か一覧から ID が id の項目を探す。
func find(items []ext.ViewItem, id string) *ext.ViewItem {
	for i := range items {
		if items[i].ID == id {
			return &items[i]
		}
		if it := find(items[i].Children, id); it != nil {
			return it
		}
	}
	return nil
}

// childOf は、切り替えの部品 c の子 id の部品を返す。
func childOf(t *testing.T, c ext.ViewComponent, id string) ext.ViewComponent {
	t.Helper()
	i := c.ChildIndex(id)
	if i < 0 {
		t.Fatalf("no child %q", id)
	}
	return c.Children[i].Component
}

// notifyView は、本体が送る部品の知らせ method を送る。
func (h *host) notifyView(method string, params any) {
	h.t.Helper()
	if err := h.conn.Notify(method, params); err != nil {
		h.t.Fatalf("%s: %v", method, err)
	}
}

// key は、ペイン view の子 child のカーソルの項目 item で、popupKeys の id のキーを打ったことを知らせる。
func (h *host) key(view ext.ViewID, child, id, item string) {
	h.notifyView(ext.MethodViewKey, ext.ViewKeyParams{View: view, ID: id, Item: item, Child: child})
}

// TestPaneToggle は、debug.toggleUI で、7 つの区画を子にした切り替えの部品を、元のペインの下に 25% で開き（nvim-dap-view の既定）、
// 区画の名前とキーが nvim-dap-view と同じで、最初はウォッチ式を選び、もう一度で閉じることを確かめる。
// 設定の ui で、区画の並び、最初の区画、向き、大きさを変えられ、誤りは initialize を失敗させることも確かめる。
//
// req: FR-108, FR-277, FR-278
func TestPaneToggle(t *testing.T) {
	h := newHost(t, "")
	h.open(1, srcPath, srcText)
	h.toggleUI()
	p := h.waitPane()
	c := p.params.Component
	if c.Kind != ext.ViewSwitcher || c.Selected != secWatches || p.params.Direction != ext.PaneDown || p.params.Size != 25 || p.params.Focus {
		t.Errorf("pane/open = %+v", p.params)
	}
	var got []string
	for _, ch := range c.Children {
		got = append(got, ch.ID+":"+ch.Title+":"+ch.Key)
	}
	want := []string{"watches:Watches:W", "scopes:Scopes:S", "exceptions:Exceptions:E", "breakpoints:Breakpoints:B", "threads:Threads:T", "repl:REPL:R", "console:Console:C"}
	if !slices.Equal(got, want) {
		t.Errorf("children = %v, want %v", got, want)
	}
	if err := p.params.Validate(); err != nil {
		t.Errorf("Validate = %v", err)
	}
	// 見えていないスレッドの区画は読まず、選んだときに作る（#424 の裁定）。
	if l := labels(childOf(t, c, secThreads).Items); !strings.Contains(l, "区画を選ぶと読みます") {
		t.Errorf("threads = %q", l)
	}
	h.notifyView(ext.MethodViewChildSelect, ext.ViewChildSelectParams{View: p.id, Child: secThreads})
	h.waitLabel(secThreads, "デバッグしていない")
	h.toggleUI()
	select {
	case id := <-h.closes:
		if id != p.id {
			t.Errorf("view/close %d, want %d", id, p.id)
		}
	case <-time.After(testTimeout):
		t.Fatal("view/close did not arrive")
	}
	// 閉じた後のもう一度で、閉じたときの区画を選んで開き直す。
	h.toggleUI()
	if p2 := h.waitPane(); p2.params.Component.Selected != secThreads {
		t.Errorf("reopened selected = %q", p2.params.Component.Selected)
	}

	h2 := newHost(t, `{"ui": {"sections": ["console", "scopes"], "defaultSection": "scopes", "direction": "right", "size": 40}}`)
	h2.open(1, srcPath, srcText)
	h2.toggleUI()
	p = h2.waitPane()
	c = p.params.Component
	if len(c.Children) != 2 || c.Children[0].ID != secConsole || c.Selected != secScopes || p.params.Direction != ext.PaneRight || p.params.Size != 40 {
		t.Errorf("pane/open with ui = %+v", p.params)
	}
}

// TestParseUISettings は、設定の ui の誤りを確かめる。
//
// req: FR-278
func TestParseUISettings(t *testing.T) {
	for _, bad := range []string{
		`{"ui": {"sections": ["scopes", "nope"]}}`,
		`{"ui": {"sections": ["scopes", "scopes"]}}`,
		`{"ui": {"sections": []}}`,
		`{"ui": {"sections": ["scopes"], "defaultSection": "threads"}}`,
		`{"ui": {"direction": "up"}}`,
		`{"ui": {"size": 100}}`,
		`{"ui": {"autoOpen": "yes"}}`,
		`{"ui": {"unknown": 1}}`,
	} {
		if _, err := parseSettings([]byte(bad)); err == nil {
			t.Errorf("%s: nil error", bad)
		}
	}
	s, err := parseSettings([]byte(`{"ui": {"sections": ["threads", "console"], "autoOpen": true, "autoClose": true}}`))
	if err != nil {
		t.Fatal(err)
	}
	if s.ui.defaultSection != secThreads || !s.ui.autoOpen || !s.ui.autoClose {
		t.Errorf("ui = %+v", s.ui)
	}
}

// TestPaneScopes は、スコープの区画が、止まったフレームのスコープを最上位にし、expensive でないスコープを開いて変数を
// 「名前: 型 = 値」で出し、子を持つ変数は開いたときに読み（3000 の要素の列は 100 ずつ読み、残りを more の項目にする）、
// 続けている間は前の木を残して先頭に動いていることを示し（同じ項目の ID を保つ）、止まり直すと新しい値を出すことを確かめる。
//
// req: FR-289, FR-302, FR-305
func TestPaneScopes(t *testing.T) {
	h := paneHost(t, nil, map[string]any{"stopDelayMs": 600}, map[string]any{"defaultSection": "scopes"})
	h.toggleUI()
	p := h.waitPane()
	h.mustExec(cmdStart, 0)
	c := h.waitLabel(secScopes, "x: int = 1")
	if l := labels(c.Items); !strings.Contains(l, "Locals\n") || !strings.Contains(l, "Globals\n") || strings.Contains(l, "g: int") || !strings.Contains(l, "big: []int = []int len: 3000") {
		t.Errorf("scopes = %q", l)
	}
	if g := find(c.Items, "Globals"); g == nil || !g.HasChildren || g.Expanded == nil || *g.Expanded {
		t.Errorf("Globals = %+v, want a closed expensive scope", g)
	}
	if s := find(c.Items, "Locals\x1fs"); s == nil || len([]rune(s.Label)) > maxLabelRunes+20 {
		t.Errorf("long string label = %v", s)
	}
	// 子を持つ変数を開くと、その子を読む。
	h.notifyView(ext.MethodViewExpand, ext.ViewExpandParams{View: p.id, Item: "Locals\x1fbig", Expanded: true, Child: secScopes})
	c = h.waitUpdate(secScopes, func(c ext.ViewComponent) bool {
		b := find(c.Items, "Locals\x1fbig")
		return b != nil && len(b.Children) == 101
	}, nil)
	h.waitOutput("variables 3 indexed 0 100")
	more := find(c.Items, "Locals\x1fbig\x1f!more100")
	if b := find(c.Items, "Locals\x1fbig"); b.Children[99].Label != "[99]: int = 99" || more == nil || more.Label != "more: 残り 2900 個" || !more.HasChildren {
		t.Errorf("big = %q", labels(b.Children[98:]))
	}
	h.notifyView(ext.MethodViewExpand, ext.ViewExpandParams{View: p.id, Item: "Locals\x1fbig\x1f!more100", Expanded: true, Child: secScopes})
	// more を開くと、続きの 100 個と次の more を、同じ深さに並べる（more の項目を置き換える。字下げが深くならない）。
	c = h.waitUpdate(secScopes, func(c ext.ViewComponent) bool {
		b := find(c.Items, "Locals\x1fbig")
		return b != nil && len(b.Children) == 201
	}, nil)
	if b := find(c.Items, "Locals\x1fbig"); b.Children[100].ID != "Locals\x1fbig\x1f[100]" || b.Children[200].Label != "more: 残り 2800 個" ||
		find(c.Items, "Locals\x1fbig\x1f!more100") != nil {
		t.Errorf("big after opening more = %q", labels(b.Children[99:]))
	}
	// [[ で、カーソルを親の項目へ移す（最後に作った木を cursor 付きで送り直す）。
	h.key(p.id, secScopes, keyScopesParent, "Locals\x1fbig\x1f[150]")
	h.waitUpdate(secScopes, func(c ext.ViewComponent) bool { return c.Cursor == "Locals\x1fbig" }, nil)
	// ステップ実行で動いている間は前の木を残して先頭に印を足し（同じ項目の ID なので、本体はカーソルを保つ）、止まり直すと新しい値を出す。
	// 開いた変数は開いたまま読み直す。
	h.mustExec(cmdNext, 0)
	c = h.waitLabel(secScopes, runningLabel)
	if c.Items[0].ID != runningID || find(c.Items, "Locals\x1fx") == nil || find(c.Items, "Locals\x1fbig\x1f[150]") == nil {
		t.Errorf("scopes while running = %q", labels(c.Items))
	}
	// 動いている間に変数を開くと、読めないことを知らせる（止まったら開く）。
	h.notifyView(ext.MethodViewExpand, ext.ViewExpandParams{View: p.id, Item: "Locals\x1fnested", Expanded: true, Child: secScopes})
	h.waitMessage("動いている間は変数を読めない。止まったら開く")
	c = h.waitUpdate(secScopes, func(c ext.ViewComponent) bool {
		return strings.Contains(labels(c.Items), "x: int = 2") && find(c.Items, "Locals\x1fnested\x1fnext") != nil
	}, nil)
	if b := find(c.Items, "Locals\x1fbig"); b == nil || len(b.Children) != 201 || find(c.Items, runningID) != nil {
		t.Error("the expanded variable was not read again after the stop")
	}
	h.stopAndWait()
	h.waitLabel(secScopes, "デバッグは終わった")
}

// TestPaneStaleVariables は、variables の応答を待つ間にステップ実行して止まり直したら、遅れて届いた前の停止の応答を表示に使わないことを確かめる。
//
// req: FR-305
func TestPaneStaleVariables(t *testing.T) {
	h := paneHost(t, nil, map[string]any{"variablesDelayMs": 500}, map[string]any{"defaultSection": "scopes"})
	h.toggleUI()
	h.waitPane()
	h.mustExec(cmdStart, 0)
	h.waitOutput("variables requested")
	h.mustExec(cmdNext, 0)
	var seen []ext.ViewComponent
	h.waitUpdate(secScopes, func(c ext.ViewComponent) bool { return strings.Contains(labels(c.Items), "x: int = 2") }, &seen)
	for _, c := range seen {
		if strings.Contains(labels(c.Items), "x: int = 1") {
			t.Errorf("the stale variables were shown: %q", labels(c.Items))
		}
	}
	h.stopAndWait()
}

// TestPaneSetVariable は、スコープの区画の s で、今の値を初めの中身にして値を聞き、setVariable（evaluateName のある変数で、
// アダプターが setExpression に対応すれば setExpression）で書き換えて出し直すこと、どちらにも対応しないアダプターでは
// request を送らずに知らせることを確かめる。
//
// req: FR-289, FR-304
func TestPaneSetVariable(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		fake map[string]any
		want string
	}{
		{"setVariable", nil, nil, "setVariable x=42 ref=1"},
		{"setExpression", []string{"-set-expression"}, nil, "setExpression x=42 ref=0"},
		// 書き換えた直後の variables が前の値を返しても（vscode-js-debug）、応答の値を出す。
		{"stale", []string{"-set-expression"}, map[string]any{"staleAfterSet": true}, "setExpression x=42 ref=0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := paneHost(t, tc.args, tc.fake, map[string]any{"defaultSection": "scopes"})
			h.toggleUI()
			p := h.waitPane()
			h.mustExec(cmdStart, 0)
			h.waitLabel(secScopes, "x: int = 1")
			h.key(p.id, secScopes, keyScopesSetValue, "Locals\x1fx")
			ask := <-h.inputAsks
			if ask.Title != "x = " || ask.Default != "1" {
				t.Errorf("input/ask = %+v", ask)
			}
			h.inputAnswers <- ext.InputAskResult{Value: "42"}
			h.waitOutput(tc.want)
			h.waitLabel(secScopes, "x: int = 42")
			h.stopAndWait()
		})
	}
	h := paneHost(t, []string{"-no-set-variable"}, nil, map[string]any{"defaultSection": "scopes"})
	h.toggleUI()
	p := h.waitPane()
	h.mustExec(cmdStart, 0)
	h.waitLabel(secScopes, "x: int = 1")
	h.key(p.id, secScopes, keyScopesSetValue, "Locals\x1fx")
	h.waitMessage("変数の値の書き換えに対応していない")
	select {
	case a := <-h.inputAsks:
		t.Errorf("input/ask %+v was sent", a)
	case <-time.After(100 * time.Millisecond):
	}
	h.stopAndWait()
}

// TestPaneThreads は、スレッドの区画が、止まったスレッドを開いてフレームを出し、subtle のフレームを t で出し、f の絞り込みと o の反転で
// フレームを絞り、フレームを選ぶと、そのフレームを選んで位置を開き、スコープの区画がそのフレームで出し直すことを確かめる。
//
// req: FR-290
func TestPaneThreads(t *testing.T) {
	callerPath := filepath.Join(t.TempDir(), "caller.go")
	writeFile(t, callerPath, "a\nb\nc\n")
	h := paneHost(t, nil, map[string]any{"callerPath": callerPath}, map[string]any{"defaultSection": "threads"})
	h.toggleUI()
	p := h.waitPane()
	h.mustExec(cmdStart, 0)
	c := h.waitLabel(secThreads, "main.caller")
	l := labels(c.Items)
	// 関数の名前、ファイルの名前と行、ディレクトリの順に出す（狭いペインでも行番号が見える）。
	if !strings.Contains(l, "main（止まっている）\n  main.main  main.go:3  /src/app\n  main.caller  caller.go:3  ") || strings.Contains(l, "runtime.main") {
		t.Errorf("threads = %q", l)
	}
	// srcPath は手元に無いファイルなので、プレビューを付けない。
	if f := find(c.Items, "t1/1/#0"); f == nil || f.Highlights[0].Style != "search" || f.Preview != nil {
		t.Errorf("the selected frame = %+v", f)
	}
	h.key(p.id, secThreads, keyThreadsSubtle, "")
	h.waitLabel(secThreads, "runtime.main")
	h.key(p.id, secThreads, keyThreadsFilter, "")
	if ask := <-h.inputAsks; ask.Default != "" {
		t.Errorf("filter ask = %+v", ask)
	}
	h.inputAnswers <- ext.InputAskResult{Value: "caller"}
	c = h.waitLabel(secThreads, "絞り込み: caller")
	if l := labels(c.Items); strings.Contains(l, "main.main") || !strings.Contains(l, "main.caller") {
		t.Errorf("filtered = %q", l)
	}
	h.key(p.id, secThreads, keyThreadsInvert, "")
	c = h.waitLabel(secThreads, "絞り込み（含まないもの）: caller")
	if l := labels(c.Items); !strings.Contains(l, "main.main") || strings.Contains(l, "main.caller") {
		t.Errorf("inverted = %q", l)
	}
	// srcPath は手元に無いファイルなので、フレームを選ぶと、移らずに知らせ、スコープの区画の対象だけを替える。
	h.notifyView(ext.MethodViewSelect, ext.ViewSelectParams{View: p.id, Item: "t1/1/#1", Child: secThreads})
	h.waitMessage("ソースのファイルが無い（/src/app/main.go）ので、移らない")
	if sel := h.d.currentSelection(); !sel.hasFrame || sel.frame != 1001 {
		t.Errorf("selection = %+v", sel)
	}
	// 絞り込みを外す（空の答え）。
	h.key(p.id, secThreads, keyThreadsFilter, "")
	if ask := <-h.inputAsks; ask.Default != "caller" {
		t.Errorf("filter ask = %+v", ask)
	}
	h.inputAnswers <- ext.InputAskResult{Value: ""}
	h.waitUpdate(secThreads, func(c ext.ViewComponent) bool { return !strings.Contains(labels(c.Items), "絞り込み") }, nil)
	// 手元にあるファイルのフレーム（呼んだ側のフレームを callerPath にした）なら、その位置を開く。
	h.drainOpens()
	h.notifyView(ext.MethodViewSelect, ext.ViewSelectParams{View: p.id, Item: "t1/1/#2", Child: secThreads})
	if o := h.waitOpen(); o.Path != callerPath || o.Position.Line != 2 {
		t.Errorf("editor/open = %+v", o)
	}
	if sel := h.d.currentSelection(); sel.frame != 1002 {
		t.Errorf("selection = %+v", sel)
	}
	h.notifyView(ext.MethodViewSelect, ext.ViewSelectParams{View: p.id, Item: "t1/1/#1", Child: secThreads})
	h.waitUpdate(secThreads, func(c ext.ViewComponent) bool {
		f := find(c.Items, "t1/1/#1")
		return f != nil && f.Highlights[0].Style == "search"
	}, nil)
	// スコープの区画は、見えていない間は作らず、選んだときに選んだフレームで作る。
	h.notifyView(ext.MethodViewChildSelect, ext.ViewChildSelectParams{View: p.id, Child: secScopes})
	h.waitOutput("scopes 1001")
	h.stopAndWait()
}

// TestPaneSessions は、セッションが 2 つあるとき、スレッドの区画がセッションの項目を出し、開閉では今のセッションを替えず、
// s でセッションかスレッドを選ぶとそのセッションを今のセッションにし（FR-303）、出力の区画の ]s で出すセッションを替えられることを確かめる。
//
// req: FR-290, FR-291, FR-303
func TestPaneSessions(t *testing.T) {
	h := connectFromChild(t, map[string]any{"runForever": true}, map[string]any{"runForever": true})
	h.toggleUI()
	p := h.waitPane()
	h.mustExec(cmdStart, 0)
	ss := h.waitSessions(2)
	h.waitHalted(ss[0])
	h.waitHalted(ss[1])
	h.notifyView(ext.MethodViewChildSelect, ext.ViewChildSelectParams{View: p.id, Child: secThreads})
	h.waitUpdate(secThreads, func(c ext.ViewComponent) bool {
		l := labels(c.Items)
		return strings.Contains(l, "parent（止まっている）") && strings.Contains(l, "Subprocess 1（止まっている）")
	}, nil)
	other := ss[0]
	if h.current() == ss[0] {
		other = ss[1]
	}
	// 開閉は覗くだけで、今のセッションを替えない。
	first := h.current()
	h.notifyView(ext.MethodViewExpand, ext.ViewExpandParams{View: p.id, Item: sessionItemID(other), Expanded: false, Child: secThreads})
	h.notifyView(ext.MethodViewExpand, ext.ViewExpandParams{View: p.id, Item: sessionItemID(other), Expanded: true, Child: secThreads})
	h.waitUpdate(secThreads, func(ext.ViewComponent) bool { return true }, nil)
	if h.current() != first {
		t.Error("opening a session item changed the current session")
	}
	// s で選ぶと、そのセッションを今のセッションにする。スレッドの項目なら、そのスレッドとその先頭のフレームを選ぶ。
	h.key(p.id, secThreads, keyThreadsSelect, sessionItemID(other))
	h.waitCurrent(other)
	back := ss[0]
	if other == ss[0] {
		back = ss[1]
	}
	h.key(p.id, secThreads, keyThreadsSelect, threadItemID(back, 1))
	h.waitCurrent(back)
	h.waitMessage("送り先を " + back.label())
	if sel := h.d.currentSelection(); !sel.hasThread || sel.thread != 1 || !sel.hasFrame || sel.frame != 1000 {
		t.Errorf("selection after selecting the thread = %+v", sel)
	}
	h.key(p.id, secConsole, keyConsoleNext, "")
	h.waitMessage("出力の区画: ")
	h.stopAndWait()
}

// TestPaneBreakpoints は、ブレークポイントの区画が、すべてのブレークポイントをパスと行で出し、選ぶとその位置を開き、d で消すことを確かめる。
//
// req: FR-295
func TestPaneBreakpoints(t *testing.T) {
	h := paneHost(t, nil, map[string]any{"unverified": []int{6}}, map[string]any{"defaultSection": "breakpoints"})
	h.mustExec(cmdToggleBreakpoint, 7)
	h.invoke(1, ext.OpBreakpointConditional, 7, `{"text":"i > 3"}`)
	h.toggleUI()
	p := h.waitPane()
	c := childOf(t, p.params.Component, secBreakpoints)
	if l := labels(c.Items); l != "main.go:3  /src/app\nmain.go:6  /src/app\nmain.go:8  if i > 3  /src/app\n" {
		t.Errorf("breakpoints = %q", l)
	}
	if it := c.Items[0]; it.File == nil || it.File.Path != srcPath || it.Preview == nil || *it.Preview.Line != 2 {
		t.Errorf("item = %+v", it)
	}
	h.mustExec(cmdStart, 0)
	h.waitOpen() // 止まった位置へ移るもの
	h.waitLabel(secBreakpoints, "main.go:6  （確かめられていない）")
	h.drainOpens()
	h.notifyView(ext.MethodViewSelect, ext.ViewSelectParams{View: p.id, Item: c.Items[1].ID, Child: secBreakpoints})
	if o := h.waitOpen(); o.Position.Line != 5 {
		t.Errorf("editor/open = %+v", o)
	}
	h.key(p.id, secBreakpoints, keyBreakpointsDel, c.Items[0].ID)
	h.waitUpdate(secBreakpoints, func(c ext.ViewComponent) bool { return !strings.Contains(labels(c.Items), "main.go:3\n") }, nil)
	h.waitOutput("setBreakpoints main.go [6 8]")
	h.stopAndWait()
}

// TestPaneOutput は、出力の区画が、ペインを閉じている間の出力と停止も含めて、開き直したときに最新を出し（写しの中身）、
// \r\n と \r を \n にし、stderr に色を付け、important をメッセージの行にも出し、telemetry を出さず、
// デバッグが終わった後も、次に始めるまで読めることを確かめる。
//
// req: FR-108, FR-291
func TestPaneOutput(t *testing.T) {
	h := paneHost(t, nil, map[string]any{"extraOutput": true, "ansi": true}, map[string]any{"defaultSection": "scopes"})
	h.toggleUI()
	p := h.waitPane()
	// 利用者がペインを閉じた。
	h.notifyView(ext.MethodViewClosed, ext.ViewClosedParams{View: p.id})
	h.mustExec(cmdStart, 0)
	h.waitMessage("important note")
	h.waitOutput("important note")
	h.waitSigns(bp2, bp5, exec2)
	h.toggleUI()
	p = h.waitPane()
	console := childOf(t, p.params.Component, secConsole)
	const want = "hello from debuggee\nerr line\nsplit\nprogress 1\nprogress 2\nimportant note\n"
	if !strings.Contains(console.Text, want) || strings.Contains(console.Text, "telemetry") || strings.Contains(console.Text, "\r") {
		t.Errorf("console = %q, want %q", console.Text, want)
	}
	// 端末の制御の並び（色、題名）は、塊の境目で途切れても取り除く。
	if !strings.Contains(console.Text, "red plain green end\n") || strings.Contains(console.Text, "\x1b") {
		t.Errorf("console = %q, want the escapes stripped", console.Text)
	}
	hasErr := false
	for _, d := range console.Highlights {
		hasErr = hasErr || d.Style == "diagnostic.error"
	}
	if !hasErr || !console.Tail {
		t.Errorf("console highlights = %+v, tail = %v", console.Highlights, console.Tail)
	}
	// 閉じている間の停止も、開き直したら出す（選んでいた scopes を作る）。
	if l := labels(childOf(t, p.params.Component, secScopes).Items); !strings.Contains(l, "x: int = 1") {
		t.Errorf("scopes after reopening = %q", l)
	}
	h.stopAndWait()
	h.notifyView(ext.MethodViewClosed, ext.ViewClosedParams{View: p.id})
	h.toggleUI()
	p = h.waitPane()
	if console := childOf(t, p.params.Component, secConsole); !strings.Contains(console.Text, want) {
		t.Errorf("console after the end = %q", console.Text)
	}
	h.notifyView(ext.MethodViewChildSelect, ext.ViewChildSelectParams{View: p.id, Child: secThreads})
	h.waitLabel(secThreads, "デバッグは終わった")
}

// TestPaneAutoOpenClose は、ui.autoOpen と ui.autoClose で、デバッグを始めたときにペインを開き、すべてのセッションが終わったら閉じることを確かめる。
//
// req: FR-277
func TestPaneAutoOpenClose(t *testing.T) {
	h := paneHost(t, nil, nil, map[string]any{"autoOpen": true, "autoClose": true})
	h.mustExec(cmdStart, 0)
	p := h.waitPane()
	h.waitSigns(bp2, bp5, exec2)
	h.stopAndWait()
	select {
	case id := <-h.closes:
		if id != p.id {
			t.Errorf("view/close %d, want %d", id, p.id)
		}
	case <-time.After(testTimeout):
		t.Fatal("view/close did not arrive")
	}
}

// TestPaneThreadSelect は、「止まっている」の印が止まったスレッド（stopped の threadId）に付き、ほかのスレッドを開いても、
// そのスレッドのフレームを <CR> で選んでも、ステップ実行の送り先は止まったスレッドのままで（nvim-dap と同じ）、s で選んだときだけ
// 送り先が替わり、そのスレッドに「送り先」の印が付くことを確かめる（PR #423 のレビューの必須 3 と裁定要 1）。
// ソースのファイルが無いフレーム（<node_internals> の代役）を選ぶと、移らずに知らせることも確かめる。
//
// req: FR-290, FR-303
func TestPaneThreadSelect(t *testing.T) {
	h := paneHost(t, nil, map[string]any{"twoThreads": true}, map[string]any{"defaultSection": "threads"})
	h.toggleUI()
	p := h.waitPane()
	h.mustExec(cmdStart, 0)
	c := h.waitLabel(secThreads, "main.caller")
	if l := labels(c.Items); !strings.HasPrefix(l, "main（止まっている）\n") || !strings.Contains(l, "\nworker\n") {
		t.Errorf("threads = %q", l)
	}
	// worker を開いて覗く。印も送り先も替わらない。
	h.notifyView(ext.MethodViewExpand, ext.ViewExpandParams{View: p.id, Item: "t1/2", Expanded: true, Child: secThreads})
	c = h.waitLabel(secThreads, "worker.run  <node_internals>/loader:1")
	if l := labels(c.Items); !strings.HasPrefix(l, "main（止まっている）\n") || !strings.Contains(l, "\nworker\n") {
		t.Errorf("threads after opening worker = %q", l)
	}
	// worker のフレームを選ぶ。スコープの対象は替わるが、送り先は替わらない。ソースのファイルが無いので移らない。
	h.notifyView(ext.MethodViewSelect, ext.ViewSelectParams{View: p.id, Item: "t1/2/#0", Child: secThreads})
	h.waitMessage("ソースのファイルが無い（<node_internals>/loader）")
	if sel := h.d.currentSelection(); sel.thread != 1 || sel.frame != 2000 {
		t.Errorf("selection after selecting the frame = %+v", sel)
	}
	h.mustExec(cmdNext, 0)
	h.waitOutput("next thread=1")
	// ステップ実行の後の停止は、1 行進んだ先頭のフレームで待つ。「main（止まっている）」は、ステップ実行より前の更新
	// （worker のフレームを選んだときのもの）にもある。それに一致すると、止まる前に下の s を打ち、後から届いた stopped が
	// 送り先を止まったスレッドに戻す（session の thread の doc。#1033）。
	c = h.waitLabel(secThreads, "main.main  main.go:4")
	if l := labels(c.Items); !strings.HasPrefix(l, "main（止まっている）\n") || !strings.Contains(l, "\nworker\n") {
		t.Errorf("threads after the step = %q", l)
	}
	// s で worker を選ぶと、送り先が替わり、印が付く。
	h.key(p.id, secThreads, keyThreadsSelect, "t1/2")
	h.waitMessage("送り先を parent のスレッド worker にした")
	h.waitLabel(secThreads, "worker（送り先）")
	if sel := h.d.currentSelection(); sel.thread != 2 || sel.frame != 2000 {
		t.Errorf("selection after s = %+v", sel)
	}
	h.stopAndWait()
}

// TestPaneRunning は、止まらずに動き続けるセッションでも、開始が成り立ったら、スレッドの区画に、動いていることとスレッドを出し、
// その後は threads を読み直さずに、thread の event でスレッドを足し引きすることを確かめる（PR #423 の再レビューの必須 1）。
//
// req: FR-290
func TestPaneRunning(t *testing.T) {
	h := paneHost(t, nil, map[string]any{"idle": true, "threadEvents": true}, map[string]any{"defaultSection": "threads"})
	h.toggleUI()
	h.waitPane()
	h.mustExec(cmdStart, 0)
	c := h.waitLabel(secThreads, "スレッド 7")
	if l := labels(c.Items); !strings.HasPrefix(l, runningLabel+"\nmain\n") {
		t.Errorf("threads while running = %q", l)
	}
	c = h.waitUpdate(secThreads, func(c ext.ViewComponent) bool { return !strings.Contains(labels(c.Items), "スレッド 7") }, nil)
	if l := labels(c.Items); l != runningLabel+"\nmain\n" {
		t.Errorf("threads after the thread exited = %q", l)
	}
	if all := h.outputsUntil("hello from debuggee"); strings.Count(all, "\nthreads\n") > 1 {
		t.Errorf("threads was read more than once while running: %q", all)
	}
	h.stopAndWait()
}

// TestPaneSubtleSelected は、選んでいるフレーム（止まった先頭のフレーム）が subtle でも、スレッドの区画で隠さないことを確かめる
// （PR #423 の再レビューの推奨 2。スコープの区画が出しているフレームが、スレッドの区画に見えないことが無いように）。
//
// req: FR-290
func TestPaneSubtleSelected(t *testing.T) {
	h := paneHost(t, nil, map[string]any{"topSubtle": true}, map[string]any{"defaultSection": "threads"})
	h.toggleUI()
	h.waitPane()
	h.mustExec(cmdStart, 0)
	c := h.waitLabel(secThreads, "main.caller")
	if f := find(c.Items, "t1/1/#0"); f == nil || !strings.HasPrefix(f.Label, "main.main") || f.Highlights[0].Style != "search" {
		t.Errorf("the selected subtle frame = %+v; threads = %q", f, labels(c.Items))
	}
	if strings.Contains(labels(c.Items), "runtime.main") {
		t.Errorf("an unselected subtle frame is shown: %q", labels(c.Items))
	}
	h.stopAndWait()
}

// TestPaneStopOrder は、ペインを開いていても、止まったときに、止まった位置を出すための stackTrace（levels 1）が、
// ペインの読み込み（threads、区画の stackTrace、scopes、variables）より先にアダプターへ届き、止まった位置へのカーソルの移動を
// 待たせないことを確かめる（PR #423 のレビューの必須 1）。続けている間（ステップ実行の応答から止まるまで）には、ペインは request を送らない。
//
// req: FR-108
func TestPaneStopOrder(t *testing.T) {
	h := paneHost(t, nil, map[string]any{"stopDelayMs": 300}, map[string]any{"defaultSection": "scopes"})
	h.toggleUI()
	h.waitPane()
	h.mustExec(cmdStart, 0)
	h.waitLabel(secScopes, "x: int = 1")
	h.mustExec(cmdNext, 0)
	all := h.outputsUntil("next thread=1", "stopped 2", "variables 1")
	_, after, _ := strings.Cut(all, "next thread=1")
	all = "next thread=1" + after
	lines := strings.Split(all, "\n")
	stop := slices.Index(lines, "stopped 2")
	if stop < 0 {
		t.Fatalf("outputs = %q", all)
	}
	// ステップ実行の送信から止まるまでに、ペインは何も送らない。
	for _, l := range lines[1:stop] {
		if strings.HasPrefix(l, "threads") || strings.HasPrefix(l, "stackTrace") || strings.HasPrefix(l, "scopes") || strings.HasPrefix(l, "variables") {
			t.Errorf("the pane sent %q while running: %q", l, all)
		}
	}
	// 止まった後の最初の request は、止まった位置の stackTrace（levels 1）である。
	for _, l := range lines[stop+1:] {
		if strings.HasPrefix(l, "threads") || strings.HasPrefix(l, "stackTrace") || strings.HasPrefix(l, "scopes") || strings.HasPrefix(l, "variables") {
			if l != "stackTrace thread=1 levels=1" {
				t.Errorf("first request after the stop = %q, want the stackTrace for the stop: %q", l, all)
			}
			break
		}
	}
	h.stopAndWait()
}

// TestPaneEndedBeforeCleanup は、デバッグ対象が終わった（exited と terminated を受けた）か、debug.terminate で終わらせ始めたら、
// アダプターの終わりを待つ後始末（timeouts.stop まで）を待たずに、スコープ、スレッド、ウォッチ式の区画を「デバッグは終わった」に
// 作り直すことを確かめる（#668。debugpy のアダプターは disconnect に応答した後も自分では終わらない）。
// 待っている間に REPL に打った式は、終わりかけのセッションへ送らない。後始末はアダプターを残さずに終える。
//
// req: FR-289, FR-290, FR-292
func TestPaneEndedBeforeCleanup(t *testing.T) {
	cases := []struct {
		name, sec, halted, ended string
		terminate                bool
	}{
		{"scopes", secScopes, "x: int = 1", "デバッグは終わった", false},
		{"threads", secThreads, "main（止まっている）", "デバッグは終わった", false},
		{"watches", secWatches, "x = 1", "x  （デバッグは終わった）", false},
		{"terminate", secScopes, "x: int = 1", "デバッグは終わった", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := paneHost(t, nil, map[string]any{"lingerAfterDisconnect": true}, map[string]any{"defaultSection": tc.sec})
			// 2 行目だけで止まり、続けると終わる。
			h.mustExec(cmdToggleBreakpoint, 5)
			h.waitSigns(bp2)
			h.toggleUI()
			p := h.waitPane()
			if tc.sec == secWatches {
				h.addWatch(p.id, keyWatchesAppend, "none", "x")
			}
			h.mustExec(cmdStart, 0)
			adapter := int(argsLines(t, h.outputsUntil(`"_pid"`), "launch")["parent"]["_pid"].(float64))
			h.waitLabel(tc.sec, tc.halted)
			if tc.terminate {
				h.mustExec(cmdStop, 0)
			} else {
				h.mustExec(cmdContinue, 0)
				h.waitMessage("デバッグ対象が終了した（終了コード 0）")
			}
			var seen []ext.ViewComponent
			h.waitUpdate(tc.sec, func(c ext.ViewComponent) bool { return strings.Contains(labels(c.Items), tc.ended) }, &seen)
			h.d.mu.Lock()
			n := len(h.d.sessions)
			h.d.mu.Unlock()
			if n != 1 {
				t.Errorf("the section showed the end after the cleanup (sessions = %d); want it before the adapter ends", n)
			}
			if tc.terminate {
				// 打ち切ったときも、終わりを出すまでに前の停止の中身を「動いている」の印と一緒に出さない。
				for _, c := range seen {
					if find(c.Items, runningID) != nil {
						t.Errorf("the section showed running after debug.terminate: %q", labels(c.Items))
					}
				}
			} else {
				// 後始末を待つ間に REPL に打った式は、終わりかけのセッションへ送らない。
				h.submit(p.id, "x")
				h.waitRepl("デバッグしていない")
			}
			h.waitEnded()
			waitGone(t, "adapter", adapter)
		})
	}
}

// TestPaneChildEndedBeforeCleanup は、子のセッションのデバッグ対象が終わったら、子の後始末を待たずに、スコープの区画を
// 残った親のセッションの中身に替え、親のセッションは止まったまま変えないことを確かめる（#668）。
//
// req: FR-289, FR-285
func TestPaneChildEndedBeforeCleanup(t *testing.T) {
	fake := map[string]any{
		"startDebugging": true, "parentRuns": true,
		"childConfig": map[string]any{"name": "child", "type": "fake", "fake": map[string]any{"lingerAfterDisconnect": true}},
	}
	h := paneHost(t, nil, fake, map[string]any{"defaultSection": "scopes"})
	// 今のセッションの変わり目の知らせ（出力と例外の区画に作り直しの印を付ける）を、元の処理に加えて記録する。
	sels := make(chan *session, 64)
	h.d.mu.Lock()
	orig := h.d.onSelect
	h.d.onSelect = func(sel selection) {
		orig(sel)
		select {
		case sels <- sel.session:
		default:
		}
	}
	h.d.mu.Unlock()
	h.toggleUI()
	h.waitPane()
	h.mustExec(cmdStart, 0)
	ss := h.waitSessions(2)
	root, child := ss[0], ss[1]
	h.waitHalted(root)
	h.waitHalted(child)
	h.d.selectSession(child)
	h.waitCurrent(child)
	// 子を 5 行目まで続けてから（x は 2）、最後まで続ける。
	h.mustExec(cmdContinue, 0)
	h.waitLabel(secScopes, "x: int = 2")
	// ここまでの知らせ（始めたときに親が今のセッションになった知らせを含む）は捨てる。
	for len(sels) > 0 {
		<-sels
	}
	h.mustExec(cmdContinue, 0)
	h.waitMessage("デバッグ対象が終了した（child、終了コード 0）")
	c := h.waitLabel(secScopes, "x: int = 1")
	h.d.mu.Lock()
	n, halted, cur := len(h.d.sessions), root.stopState.halted, h.d.cur
	h.d.mu.Unlock()
	if n != 2 {
		t.Errorf("the scopes showed the parent after the child's cleanup (sessions = %d); want it before the child's adapter ends", n)
	}
	if !halted || find(c.Items, runningID) != nil {
		t.Errorf("the parent session changed: halted = %v, scopes = %q", halted, labels(c.Items))
	}
	// 区画が出すセッションと、続行とステップ実行の送り先（今のセッション）を分けない（PR #673 のレビューの推奨 1）。
	if cur != root {
		t.Errorf("the current session while the child is ending is not the parent the pane shows (child = %v)", cur == child)
	}
	// 今のセッションが親に替わったことを知らせ、出力と例外の区画も作り直させる。
	deadline := time.After(testTimeout)
	for got := false; !got; {
		select {
		case s := <-sels:
			got = s == root
		case <-deadline:
			t.Fatal("the change of the current session to the parent was not notified")
		}
	}
	// 親を出している画面でステップ実行すると、送り先を替えた知らせを出さずに親へ送る。
	h.mustExec(cmdNext, 0)
	for seen := []string{}; ; {
		select {
		case m := <-h.msgs:
			seen = append(seen, m.Text)
			if strings.Contains(m.Text, "今のセッションが動いているので") {
				t.Errorf("the step was redirected: %q", seen)
			}
			if !strings.HasPrefix(m.Text, "停止した") {
				continue
			}
		case <-deadline:
			t.Fatalf("the parent did not stop after the step: %q", seen)
		}
		break
	}
	h.d.mu.Lock()
	n = len(h.d.sessions)
	h.d.mu.Unlock()
	if n != 2 {
		t.Errorf("the step was checked after the child's cleanup (sessions = %d)", n)
	}
	h.waitSessions(1)
	h.stopAndWait()
}

// TestPaneEndingClearedOnRestart は、restart の後に exited を受けて終わりかけになっても、始め直したデバッグ対象が止まったら
// 終わりかけの印を下ろし、スコープの区画に変数を出し直すことを確かめる（clearEnding。PR #673 のレビューの推奨 2）。
//
// req: FR-289
func TestPaneEndingClearedOnRestart(t *testing.T) {
	h := paneHost(t, []string{"-restart"}, map[string]any{"exitedOnRestart": true}, map[string]any{"defaultSection": "scopes"})
	h.toggleUI()
	h.waitPane()
	h.mustExec(cmdStart, 0)
	s := h.waitSessions(1)[0]
	h.waitLabel(secScopes, "x: int = 1")
	h.mustExec(ext.OpDebugRestart, 0)
	h.waitMessage("デバッグ対象が終了した（終了コード 0）")
	h.waitSigns(bp2, bp5, exec2)
	h.waitHalted(s)
	deadline := time.Now().Add(testTimeout)
	for s.ending.Load() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if s.ending.Load() {
		t.Fatal("the session stayed ending after it was restarted and stopped")
	}
	h.waitUpdate(secScopes, func(c ext.ViewComponent) bool {
		l := labels(c.Items)
		// x は止まった回数なので、始め直した後の停止では 2 である。
		return strings.Contains(l, "x: int = 2") && !strings.Contains(l, "デバッグは終わった")
	}, nil)
	h.stopAndWait()
}

// TestStripEscapeSeqs は、出力から端末の制御の並びを取り除き、末尾で途切れた並びを残りとして返すことを確かめる。
//
// req: FR-291
func TestStripEscapeSeqs(t *testing.T) {
	for _, tc := range []struct{ in, out, rest string }{
		{"a\x1b[31mred\x1b[0m b", "ared b", ""},
		{"\x1b]0;title\x07x", "x", ""},
		{"\x1b]8;;http://x\x1b\\link", "link", ""},
		{"x\x1b[1;3", "x", "\x1b[1;3"},
		{"x\x1b", "x", "\x1b"},
		{"\x1b=y", "y", ""},
		{"日本語\x1b[2K", "日本語", ""},
		// tput sgr0 の文字集合の指定（nF の 3 バイトの並び）と SGR の戻し
		{"a\x1b(B\x1b[mb", "ab", ""},
		{"\x1b)0\x1b$Bx", "x", ""},
		{"x\x1b(", "x", "\x1b("},
		// ESC の後が多バイト文字なら、ESC だけを捨てて、文字を壊さない
		{"a\x1b日本", "a日本", ""},
		// 終わりのバイトの無い CSI は、多バイト文字の前で打ち切り、本文を食べない
		{"\x1b[日本語のテキストX末尾", "日本語のテキストX末尾", ""},
		{"\x1b[31\nnext", "\nnext", ""},
		// 終わらない OSC は、行をまたいで待たない
		{"x\x1b]0;title\nnext", "x\nnext", ""},
		{"x\x1b]0;title", "x", "\x1b]0;title"},
		// DCS などの制御文字列は ST まで
		{"\x1bP1$r0m\x1b\\z", "z", ""},
		{"\x1b_apc\x07z", "z", ""},
		// Fp（ESC 7 の位置の保存）と Fe（ESC M）
		{"\x1b7a\x1bMb", "ab", ""},
		// ESC の後の制御文字は、ESC だけを捨てる
		{"a\x1b\nb", "a\nb", ""},
	} {
		out, rest := stripEscapeSeqs(tc.in)
		if out != tc.out || rest != tc.rest {
			t.Errorf("stripEscapeSeqs(%q) = %q, %q; want %q, %q", tc.in, out, rest, tc.out, tc.rest)
		}
		if !utf8.ValidString(out) {
			t.Errorf("stripEscapeSeqs(%q) = %q is not valid UTF-8", tc.in, out)
		}
	}
}
