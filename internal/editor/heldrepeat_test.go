package editor

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
)

// この節は、待つために止めた処理と、待つ間に別の client が始めた操作のうち、どちらの値を .、;、n などが後で繰り返すかを確かめる（#1269）。
// 規則は、項目ごとに、利用者が後から始めた操作の値が残ることである（command.State の confirm）。
// 以下の A と B は、別のファイルを開いた 2 つの編集の client である。

// heldText は、heldScene の a.txt、b.txt、c.txt の中身（最後の改行を除く）である。
const heldText = "abcabc\nabcabc\nabcabc"

// heldScene は、A の再生（@a）が待つ間に B がキーを打つ場面である。
type heldScene struct {
	name string
	// before は再生の前に A で打つキー、macro は A で再生するキーの列（WAIT は待ちに置き換える）、other は待つ間に B で打つキーである。
	before, macro, other string
	// stop は、待ちの終わり方である。空なら続きを再生する。"中断" は <C-c>、"移動" はカーソルのあるタブが c.txt に替わる、
	// "切断" は A の端末が閉じる。
	stop string
	// afterA と afterB は、止まるか終わった後に、A と B でこの順に打つキーである。その前に、レジスター a を ~ に置き換える
	// （. の対象が @a なら、1 文字の大文字と小文字が替わる）。レジスター b は dd である。
	afterA, afterB string
	// a、b、c は、最後の a.txt、b.txt、c.txt である。空なら heldText のままである。
	a, b, c string
}

// run は、場面 sc を、外部のコマンドの待ち（shell）か、拡張機能の応答の待ちで動かす。
func (sc heldScene) run(t *testing.T, shell bool) {
	dir := writeFiles(t, map[string]string{"a.txt": heldText + "\n", "b.txt": heldText + "\n", "c.txt": heldText + "\n"})
	h := start(t, Config{WorkDir: dir, Extensions: []exthost.Spec{fakeStepsSpec(t)}, ReplayTimeout: 30 * time.Second}, "c.txt", "a.txt")
	b := h.attach(ClientInfo{ID: 2, Files: []string{filepath.Join(dir, "b.txt")}})
	// 外部のコマンドは、行を変えずに返す。拡張機能のコマンドは、何も変えない。どちらも、続きの前に行の先頭へ移す。
	wait := ":.!touch started; while [ ! -e go ]; do sleep 0.01; done; cat\r0"
	if !shell {
		wait = " r0"
		h.keys(":steps.arm hold<CR>")
	}
	h.keys(sc.before)
	h.settle()
	set := func(name rune, keys string) {
		h.e.do(func() { h.e.shared.Registers().Set(name, command.Register{Text: keys}) })
	}
	set('a', strings.ReplaceAll(sc.macro, "WAIT", wait))
	set('b', "dd")
	h.keys("@a")
	if shell {
		waitFile(t, filepath.Join(dir, "started"))
	} else {
		h.waitHeldReplay(0, "steps.run", "")
	}
	b.keys(sc.other)
	h.waitKeysDone()
	switch sc.stop {
	case "中断":
		h.keys("<C-c>")
	case "移動":
		h.moveTab("c.txt")
	case "切断":
		h.term.closeInput()
		h.eventually("A を外す", func() bool { return len(h.clients()) == 1 })
	}
	release := func() {
		releaseSteps(t)
		if err := os.WriteFile(filepath.Join(dir, "go"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if sc.stop != "中断" {
		release()
	}
	h.waitShell()
	h.waitReplayStopped(t)
	release()
	set('a', "~")
	h.keys(sc.afterA)
	h.settle()
	b.keys(sc.afterB)
	h.settle()
	for _, f := range []struct{ name, want string }{{"a.txt", sc.a}, {"b.txt", sc.b}, {"c.txt", sc.c}} {
		want := f.want
		if want == "" {
			want = heldText
		}
		if got := h.bufferText(f.name); got != want {
			t.Errorf("%s = %q, want %q（message %q）", f.name, got, want, h.message())
		}
	}
}

// A の再生（@a）が待つ間に B が . か @@ で変更したら、A の再生が終わるか止まった後の、B の . と @@ は、B の変更を繰り返す。
// A のマクロは、B のファイルで動かない。レジスター a は置き換えずに、A の外部のコマンドの出力（FROM_A）で見分ける。
//
// req: FR-06, FR-19, FR-57, FR-58, FR-81
func TestHeldReplayStaysOutOfOtherFile(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	for _, tt := range []struct {
		name string
		// before は A の再生の前、other は待つ間、after は終わるか止まった後に、B で打つキーである。レジスター b は x である。
		before, other, after string
		interrupt            bool
		want                 string // 最後の b.txt
	}{
		{"x の後の .", "x", ".", ".", false, "def"},
		{"x の後の ..", "x", "..", ".", false, "ef"},
		{"x の後の .、中断", "x", ".", ".", true, "def"},
		{"@b の後の .", "@b", ".", ".", false, "def"},
		{"待つ間の @b と @@、.", "", "@b@@", ".", false, "def"},
		{"待つ間の @b と @@、@@", "", "@b@@", "@@", false, "def"},
		{"待つ間の @b と @@、中断、@@", "", "@b@@", "@@", true, "def"},
	} {
		for _, shell := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/外部のコマンドの待ち=%v", tt.name, shell), func(t *testing.T) {
				dir := writeFiles(t, map[string]string{"a.txt": "a1\na2\n", "b.txt": "abcdef\n"})
				h := start(t, Config{WorkDir: dir, Extensions: []exthost.Spec{fakeStepsSpec(t)}, ReplayTimeout: 30 * time.Second}, "a.txt")
				b := h.attach(ClientInfo{ID: 2, Files: []string{filepath.Join(dir, "b.txt")}})
				macro := ":.!touch started; while [ ! -e go ]; do sleep 0.01; done; echo FROM_A\r"
				if !shell {
					macro = " r:.!echo FROM_A\r"
					h.keys(":steps.arm hold<CR>")
				}
				h.e.do(func() {
					h.e.shared.Registers().Set('a', command.Register{Text: macro})
					h.e.shared.Registers().Set('b', command.Register{Text: "x"})
				})
				b.keys(tt.before)
				h.settle()
				h.keys("@a")
				if shell {
					waitFile(t, filepath.Join(dir, "started"))
				} else {
					h.waitHeldReplay(0, "steps.run", "")
				}
				b.keys(tt.other)
				h.waitKeysDone()
				if tt.interrupt {
					h.keys("<C-c>")
					h.waitShell()
					h.waitReplayStopped(t)
				}
				releaseSteps(t)
				if err := os.WriteFile(filepath.Join(dir, "go"), nil, 0o600); err != nil {
					t.Fatal(err)
				}
				h.waitShell()
				h.waitReplayStopped(t)
				h.waitShell() // 拡張機能の応答の後に始まる、マクロの外部のコマンドも終わってから打つ
				b.keys(tt.after)
				h.settle()
				h.waitShell()
				if got := h.bufferText("b.txt"); got != tt.want {
					t.Errorf("b.txt = %q, want %q（message %q）", got, tt.want, h.message())
				}
			})
		}
	}
}

// 再生の途中でキーの一覧から選んだキー（x）は、一覧のポップアップの State の処理の中で、元のタブの State が実行する（feedRow）。
// 選んだキーの変更も再生の途中の値なので、再生の中の . はその x を、再生が終わった後の . は @a を繰り返す。
//
// req: FR-57, FR-90
func TestReplayKeyListDot(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "abcdef\n"})
	h := start(t, Config{WorkDir: dir}, "a.txt")
	h.setMacro("~:keys\r/^  x \r\r.")
	h.keys("@a")
	h.settle()
	if got, want := h.bufferText("a.txt"), "Adef"; got != want {
		t.Fatalf("再生の後 = %q, want %q（message %q）", got, want, h.message())
	}
	h.setMacro("~")
	h.keys(".")
	h.settle()
	if got, want := h.bufferText("a.txt"), "ADef"; got != want {
		t.Errorf(". の後 = %q, want %q（message %q）", got, want, h.message())
	}
}

// 再生の途中の外部のコマンドを始められなければ、再生はそこで止まり、. の対象は、その再生（@e）になる。再生の前の dd ではない。
// 始められないのは、ほかの外部のコマンドの実行中（E319）と、端末を子プロセスへ渡せない client の :! である。
//
// req: FR-57, FR-58, FR-80, FR-81
func TestRefusedShellReplayDot(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	const dd1 = "abcabc\nabcabc"
	set := func(h *harness, name rune, keys string) {
		h.e.do(func() { h.e.shared.Registers().Set(name, command.Register{Text: keys}) })
	}
	for _, during := range []bool{true, false} { // . を、A が待つ間に打つか、A の再生が終わった後に打つか
		dir := writeFiles(t, map[string]string{"a.txt": heldText + "\n", "b.txt": heldText + "\n"})
		h := start(t, Config{WorkDir: dir}, "a.txt")
		b := h.attach(ClientInfo{ID: 2, Files: []string{filepath.Join(dir, "b.txt")}})
		set(h, 'a', "x:.!touch started; while [ ! -e go ]; do sleep 0.01; done; cat\rj")
		set(h, 'e', "x:.!cat\rj")
		h.keys("@a")
		waitFile(t, filepath.Join(dir, "started"))
		b.keys("dd@e")
		h.waitKeysDone()
		set(h, 'e', "~")
		if during {
			b.keys(".")
			h.waitKeysDone()
		}
		if err := os.WriteFile(filepath.Join(dir, "go"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		h.waitShell()
		if !during {
			b.keys(".")
			h.settle()
		}
		if got, want := h.bufferText("b.txt"), "Bcabc\nabcabc"; got != want {
			t.Errorf("待つ間 %v: b.txt = %q, want %q（. は @e を繰り返す）", during, got, want)
		}
	}

	h := start(t, Config{WorkDir: writeFiles(t, map[string]string{"a.txt": heldText + "\n"})}, "a.txt")
	set(h, 'e', "x:!true\rj")
	h.keys("dd@e")
	h.settle()
	if got, want := h.bufferText("a.txt"), strings.TrimPrefix(dd1, "a"); got != want || !strings.Contains(h.message(), "E319") {
		t.Fatalf("断られた後の a.txt = %q, message = %q", got, h.message())
	}
	set(h, 'e', "~")
	h.keys(".")
	h.settle()
	if got, want := h.bufferText("a.txt"), "Bcabc\nabcabc"; got != want {
		t.Errorf(":! を断られた後の . の後の a.txt = %q, want %q（. は @e を繰り返す）", got, want)
	}
}

// 分割したペインの中で始めた再生が、拡張機能の応答を待ってから終わるか <C-c> で止まった後、元のタブの .、;、@@ は、再生が決めた値を使う
// （#1235）。待つ間に別の client が変更していれば、. はその変更である。
//
// req: FR-19, FR-57, FR-58
func TestPaneReplayRepeatsInTab(t *testing.T) {
	for _, tt := range []struct {
		name, macro, other string
		interrupt          bool
		after, want        string // 元のタブで打つキーと、その後の a.txt
	}{
		{"待ちの無い再生、.", "j", "", false, ".", "Brabr"},
		{"待つ再生、.", ":steps.do hold\rj", "", false, ".", "Brabr"},
		{"中断した再生、.", ":steps.do hold\rj", "", true, ".", "Brabr"},
		{"待つ再生、@@", ":steps.do hold\rj", "", false, "@@", "Brabr"},
		{"待つ前の f、;", "fr:steps.do hold\rj", "", false, "0;x", "babr"},
		{"待った後の f、;", ":steps.do hold\rgg0fr", "", false, "0;x", "babr"},
		{"B の dd、.", ":steps.do hold\rj", "dd", false, ".", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := writeFiles(t, map[string]string{"a.txt": "abrabr\n", "b.txt": heldText + "\n"})
			var calls muxCalls
			cfg := Config{WorkDir: dir, Extensions: []exthost.Spec{fakeStepsSpec(t)}, ReplayTimeout: 30 * time.Second}
			calls.config(&cfg)
			h := start(t, cfg)
			a := h.attach(ClientInfo{ID: 2, Pane: "%9", Files: []string{filepath.Join(dir, "a.txt")}})
			b := h.attach(ClientInfo{ID: 3, Files: []string{filepath.Join(dir, "b.txt")}})
			a.keys("x:steps.do pane=list<CR>")
			h.eventually("OpenPane", func() bool { _, ok := calls.last(true); return ok })
			call, _ := calls.last(true)
			comp := h.attachComponent(call.view, true)
			comp.waitScreen("first")
			h.e.do(func() { h.e.shared.Registers().Set('a', command.Register{Text: tt.macro}) })
			comp.keys("@a")
			if strings.Contains(tt.macro, "hold") {
				h.waitHeldReplay(1, "steps.do", "")
				b.keys(tt.other)
				h.waitKeysDone()
			}
			if tt.interrupt {
				comp.keys("<C-c>")
				h.waitReplayStopped(t)
			}
			releaseSteps(t)
			h.waitReplayStopped(t)
			h.e.do(func() { h.e.shared.Registers().Set('a', command.Register{Text: "~"}) })
			a.keys(tt.after)
			h.settle()
			if got := h.bufferText("a.txt"); got != tt.want {
				t.Errorf("a.txt = %q, want %q（message %q）", got, tt.want, h.message())
			}
		})
	}
}

// 検索の一致の色は、再生が書いた検索を、待つ間も出す。待つ間に B が検索するか :noh で色を消せば、再生が終わった後も、そのままである。
//
// req: FR-58, FR-137, FR-138
func TestHeldReplayHighlight(t *testing.T) {
	for _, tt := range []struct{ other, during, after string }{
		{"j", "b", "b"},
		{"/c<CR>", "c", "c"},
		{":noh<CR>", "", ""},
	} {
		dir := writeFiles(t, map[string]string{"a.txt": heldText + "\n", "b.txt": heldText + "\n"})
		h := start(t, Config{WorkDir: dir, Extensions: []exthost.Spec{fakeStepsSpec(t)}, ReplayTimeout: 30 * time.Second}, "a.txt")
		b := h.attach(ClientInfo{ID: 2, Files: []string{filepath.Join(dir, "b.txt")}})
		h.keys(":set hlsearch<CR>:steps.arm hold<CR>")
		h.settle()
		h.e.do(func() { h.e.shared.Registers().Set('a', command.Register{Text: "/b\r r0"}) })
		h.keys("@a")
		h.waitHeldReplay(0, "steps.run", "")
		shown := func() (pat string) {
			h.e.do(func() {
				if re := h.e.uiSearch(); re != nil {
					pat = re.String()
				}
			})
			return pat
		}
		b.keys(tt.other)
		h.waitKeysDone()
		during := shown()
		releaseSteps(t)
		h.waitReplayStopped(t)
		if after := shown(); during != tt.during || after != tt.after {
			t.Errorf("B の %s: 待つ間の色 = %q、終わった後の色 = %q, want %q, %q", tt.other, during, after, tt.during, tt.after)
		}
	}
}

// 再生の待ちが終わるか止まった後の .、;、n、囲みの I、@@、直前の :s の文字列は、待つ間に B が始めた操作があれば B の値、
// 無ければ再生の値を使う。項目ごとに決めるので、B が f だけを打てば、. は @a のままである。
//
// req: FR-06, FR-19, FR-57, FR-58, FR-81
func TestHeldReplayRepeats(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	const (
		x1   = "bcabc\nabcabc\nabcabc"  // 1 行目の 1 文字を消した
		x2   = "cabc\nabcabc\nabcabc"   // 1 行目の 2 文字を消した
		tog  = "Abcabc\nabcabc\nabcabc" // 1 行目の 1 文字を大文字にした
		dd1  = "abcabc\nabcabc"         // 1 行を消した
		dd2  = "abcabc"
		xtog = "Bcabc\nabcabc\nabcabc" // x の後に ~
	)
	for _, sc := range []heldScene{
		// 待つ間に、だれも何もしない。. は、どの client でも @a の全体である。
		{name: "終わる、.", macro: "xWAIT", afterA: ".", afterB: ".", a: xtog, b: tog},
		{name: "中断、.", macro: "xWAITx", stop: "中断", afterA: "0.", afterB: ".", a: xtog, b: tog},
		{name: "移動、.", macro: "xWAITx", stop: "移動", afterA: ".", afterB: ".", a: x1, b: tog, c: tog},
		{name: "切断、.", macro: "xWAITx", stop: "切断", afterB: ".", a: x1, b: tog, c: "<none>"},

		// 待つ間に B が dd を打つ。. は、どの client でも dd である。
		{name: "B の dd、終わる、.", macro: "xWAIT", other: "dd", afterA: ".", afterB: ".", a: dd1, b: dd2},
		{name: "B の dd、中断、.", macro: "xWAITx", other: "dd", stop: "中断", afterA: ".", afterB: ".", a: dd1, b: dd2},
		{name: "B の dd、移動、.", macro: "xWAITx", other: "dd", stop: "移動", afterA: ".", afterB: ".", a: x1, b: dd2, c: dd1},
		{name: "B の dd、切断、.", macro: "xWAITx", other: "dd", stop: "切断", afterB: ".", a: x1, b: dd2, c: "<none>"},
		{name: "B の @b、終わる、.", macro: "xWAIT", other: "@b", afterA: ".", a: dd1, b: dd1},
		{name: "B の入力、終わる、.", macro: "xWAIT", other: "iZ<Esc>", afterA: "0.", a: "Zbcabc\nabcabc\nabcabc", b: "Zabcabc\nabcabc\nabcabc"},

		// 待つ間の B の . は、再生の前の変更（x）を繰り返す。再生の途中の変更（~）は使わない。
		// B の . は、後から始めた変更なので、再生が終わるか止まった後の . の対象は、その x である。再生の続きの . は、再生の途中の ~ を使う。
		{name: "B の .、終わる、.", before: "x", macro: "~WAIT", other: ".", afterA: ".", afterB: ".", a: x2, b: x2},
		{name: "B の .、中断、.", before: "x", macro: "~WAITx", other: ".", stop: "中断", afterA: "0.", afterB: ".", a: x2, b: x2},
		{name: "B の .、続きの .", before: "x", macro: "~WAIT.", other: ".", afterA: "0.", a: x2, b: x1},
		{name: "B の 2.", before: "x", macro: "~WAIT", other: "2.", afterA: ".", a: "abc\nabcabc\nabcabc", b: "cabc\nabcabc\nabcabc"},
		// n と、:s の空のパターンも、前の検索（c）を読むだけである。再生の続きが後から決めた検索（b）が残る。
		{name: "B の n、続きの /", before: "/c<CR>", macro: "WAIT/b\r", other: "n", afterA: "gg0nx", a: "acabc\nabcabc\nabcabc"},
		{name: "B の N、続きの ?", before: "/c<CR>", macro: "WAIT?b\r", other: "N", afterA: "gg0nx", a: "abcabc\nabcabc\nabcac"},
		{name: "B の :s の空のパターン、続きの /", before: "/c<CR>", macro: "WAIT/b\r", other: ":s//X/<CR>", afterA: "gg0nx", a: "acabc\nabcabc\nabcabc", b: "abXabc\nabcabc\nabcabc"},
		// 変更でないキーは、. の対象を替えない。
		{name: "B の j、終わる、.", macro: "xWAIT", other: "j", afterA: ".", afterB: "0.", a: xtog, b: "abcabc\nAbcabc\nabcabc"},

		// 続きは、止めたときの値を使う。終わった後は、B の値を使う。
		{name: "B の f、;", macro: "faWAIT;x", other: "fb", afterA: "0;x", afterB: "0;x", a: "acbc\nabcabc\nabcabc", b: "acabc\nabcabc\nabcabc"},
		{name: "B の f、.", macro: "xWAIT", other: "fb", afterA: ".", a: xtog},
		{name: "続きの f と B の f、;", macro: "xWAITfcx", other: "fb", afterA: "0;x", a: "bac\nabcabc\nabcabc"},
		{name: "続きの f、;", macro: "xWAITfcx", other: "j", afterA: "0;x", a: "bab\nabcabc\nabcabc"},
		{name: "B の ?、n", macro: "/b\rWAITnx", other: "?c<CR>", afterA: "gg0nx", a: "acabc\nabcabc\nabcab"},
		{name: "B の /、:s の空のパターン", macro: "/b\rWAIT", other: "/c<CR>", afterA: ":s//X/<CR>", a: "abXabc\nabcabc\nabcabc"},
		{name: "B の :s、置換の ~", macro: ":s/a/Y/\rWAIT:s/b/~/\r", other: ":s/a/Q/<CR>", afterA: ":s/c/~/<CR>", a: "YYQabc\nabcabc\nabcabc", b: "Qbcabc\nabcabc\nabcabc"},
		{name: "B の囲み、I", macro: "saiwi<\r>\rWAITsaiwI", other: "saiwi[<CR>]<CR>", afterA: "jsaiwI", a: "<<>abcabc>\n[abcabc]\nabcabc", b: "[abcabc]\nabcabc\nabcabc"},
		{name: "B の @b、@@", macro: "xWAIT", other: "@b", afterA: "@@", a: dd1, b: dd1},
		{name: "再生の後の @@", macro: "xWAIT", other: "j", afterA: "@@", a: xtog},
	} {
		t.Run(sc.name+"/外部のコマンドの待ち", func(t *testing.T) { sc.run(t, true) })
		t.Run(sc.name+"/拡張機能の応答の待ち", func(t *testing.T) { sc.run(t, false) })
	}
}
