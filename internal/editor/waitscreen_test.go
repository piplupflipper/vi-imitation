package editor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
)

// この節は、外部のコマンドの実行と、再生中の拡張機能の問い合わせの間に、カーソルのある画面かバッファが替わったときの、残りのキー
// （マクロの残り、キーマップの右辺の残り、待つ間に打ったキー）の扱いを確かめる（waitscreen.go。#1158）。

// waitTexts は、a.txt と b.txt の中身である。
const waitTextA, waitTextB = "a1\na2\na3", "b1\nb2\nb3"

// change は、読み込んでいる client の画面かバッファを、利用者のキーを使わずに、how のとおりに替える。イベントループの goroutine で呼ぶ。
func (h *harness) change(t *testing.T, how, dir string) {
	t.Helper()
	e := h.e
	open := func(name string) *bufView { return e.findPath(filepath.Join(dir, name)).view }
	switch how {
	case "":
	case "タブ":
		e.enter(open("b.txt").bufferState)
	case "タブが替わる": // 戻すのは、次の周回の「タブが戻る」
		e.enter(open("b.txt").bufferState)
	case "タブが戻る":
		e.enter(open("a.txt").bufferState)
	case "窓":
		e.openTextFloat("ほかの窓", "w1\nw2", true)
	case "編集":
		if _, err := e.applyExternal(open("a.txt").bufferState, buffer.Transaction{
			BaseVersion: open("a.txt").buf.Version(), Edits: []buffer.Edit{{Text: "new\n"}},
		}); err != nil {
			t.Error(err)
		}
	case "閉じる":
		e.closeBufferState(open("a.txt").bufferState)
	case "カーソル":
		open("a.txt").state.SetCursor(buffer.Position{Line: 2})
	default:
		t.Fatalf("知らない替え方 %q", how)
	}
}

// 外部のコマンドの実行中に画面かバッファが替わったら、残りのキーを働かせずに、止めて知らせる。出力は、a.txt が変わるか閉じていなければ
// 入れる。替わらないか、替わってから戻れば、残りを続ける。替わった後に打ったキーは、:r ! では替わった画面で働き、端末を渡している :! では、
// 替わった画面が見えていないので捨てる。
//
// req: FR-80, FR-81
func TestShellScreenChanged(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	const wait = "touch started; while [ ! -e go ]; do sleep 0.01; done; echo OUT"
	const read, out = "a1\nOUT\na2\na3", "出力と"
	for _, tt := range []struct {
		how string
		// shell と read は、:! と :r ! の後の a.txt である。b は、替わった後に打った x の後の b.txt である。
		shell, read, b string
		// reason は、止めた理由である。空なら続ける。lost は、出力を捨てることを表す。
		reason string
		lost   bool
	}{
		{"", "1\na2\na3", "a1\nUT\na2\na3", waitTextB, "", false},
		{"タブが替わるとタブが戻る", "1\na2\na3", "a1\nUT\na2\na3", waitTextB, "", false},
		{"タブ", waitTextA, read, "1\nb2\nb3", "カーソルのある画面が替わった", false},
		{"窓", waitTextA, read, waitTextB, "カーソルのある画面が替わった", false},
		{"編集", "new\n" + waitTextA, "new\n" + waitTextA, waitTextB, "バッファが変わった", true},
		{"閉じる", "<none>", "<none>", "1\nb2\nb3", "バッファが閉じた", true},
		{"カーソル", waitTextA, "a1\nUT\na2\na3", waitTextB, "カーソルが動いた", false}, // :r ! は、カーソルの位置を自分で決めるので続ける
	} {
		for _, terminal := range []bool{true, false} {
			for _, by := range []string{"先に打ったキー", "マクロ", "キーマップ", "後に打ったキー"} {
				if by == "後に打ったキー" && tt.how != "タブ" && tt.how != "閉じる" {
					continue
				}
				cmd, name := ":r !"+wait, tt.how+"、:r !、"+by
				if terminal {
					cmd, name = ":!true", tt.how+"、:!、"+by
				}
				t.Run(name, func(t *testing.T) {
					dir := writeFiles(t, map[string]string{"a.txt": waitTextA + "\n", "b.txt": waitTextB + "\n"})
					h := start(t, Config{WorkDir: dir, Keymap: map[string]map[string]string{"normal": {"Q": cmd + "<CR>x"}}})
					p := h.attachHandover(dir, filepath.Join(dir, "a.txt"), filepath.Join(dir, "b.txt"))
					inClient := func(f func()) { h.e.do(func() { h.e.withView(h.e.findClient(2), func(session) { f() }) }) }
					switch by {
					case "マクロ":
						h.e.do(func() { h.e.shared.Registers().Set('a', command.Register{Text: cmd + "\rx"}) })
						p.keys("@a")
					case "キーマップ":
						p.keys("Q")
					case "先に打ったキー":
						p.keys(cmd + "<CR>x")
					default:
						p.keys(cmd + "<CR>")
					}
					var id uint64
					if terminal {
						id = p.job().ID
					} else {
						waitFile(t, filepath.Join(dir, "started"))
					}
					h.arrived()
					for how := range strings.SplitSeq(tt.how, "と") {
						inClient(func() { h.change(t, how, dir) })
						h.e.do(func() {}) // 替わったことを記録する、次の周回を待つ（noteWaits）
					}
					b := waitTextB
					if by == "後に打ったキー" {
						p.keys("x")
						h.arrived()
						if !terminal { // 端末を渡している間は、替わった画面が見えていないので、後に打ったキーも捨てる
							b = tt.b
						}
					}
					if terminal {
						p.reply(TerminalResult{ID: id})
					} else if err := os.WriteFile(filepath.Join(dir, "go"), nil, 0o600); err != nil {
						t.Fatal(err)
					}
					h.waitShell()
					want := tt.read
					if terminal {
						want = tt.shell
					}
					var msg string
					inClient(func() { msg = h.e.message.Text })
					if got, gotB := h.bufferText("a.txt"), h.bufferText("b.txt"); got != want || gotB != b {
						t.Errorf("a.txt = %q, want %q。b.txt = %q, want %q（message %q）", got, want, gotB, b, msg)
					}
					if by == "後に打ったキー" && !terminal {
						return // 続きのキーが知らせを消す
					}
					wantMsg := ""
					if tt.reason != "" && (terminal || tt.how != "カーソル") {
						wantMsg = "E319: 外部のコマンドの実行中に、" + tt.reason + "ので、" + out + "続きのキーを捨てました"
						if terminal || !tt.lost {
							wantMsg = strings.Replace(wantMsg, out, "", 1)
						}
					}
					if msg != wantMsg {
						t.Errorf("message = %q, want %q", msg, wantMsg)
					}
				})
			}
		}
	}
}

// 見比べ（:diffsplit）の片側で :r ! と :{範囲}! を待つ間に、相手の側でカーソルを動かすと、待っている側のカーソルも動く。
// 出力を入れた後のカーソルの位置はコマンドが決めるので、残りのキーを続ける。
//
// req: FR-81
func TestShellDiffCursor(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	const wait = "touch started; while [ ! -e go ]; do sleep 0.01; done; echo OUT"
	const text = "l0\nl1\nl2\nl3\nl4\nl5"
	for _, tt := range []struct{ cmd, want string }{
		{":r !" + wait, text},                          // 入れた OUT を消す
		{":%!cat; " + wait, "l1\nl2\nl3\nl4\nl5\nOUT"}, // 最初の行を消す
	} {
		for _, macro := range []bool{false, true} {
			for _, move := range []string{"j", "G", "<C-e><C-e>"} {
				t.Run(tt.cmd[:3]+"、"+move, func(t *testing.T) {
					h, p, dir, _ := startDiffPair(t, map[string]string{"a.txt": text + "\n", "b.txt": text + "\n"})
					h.keys("2G")
					h.settle()
					if macro {
						h.setMacro(tt.cmd + "\rdd")
						h.keys("@a")
					} else {
						h.keys(tt.cmd + "<CR>dd")
					}
					waitFile(t, filepath.Join(dir, "started"))
					h.arrived()
					line := h.clientLine(1)
					p.keys(move)
					h.eventually("相手のカーソル", func() bool { return h.e.viewOf(h.clients()[1]).cur.state.Cursor().Line != line })
					h.e.do(func() {})
					if h.clientLine(0) == 1 {
						t.Fatal("待っている側のカーソルが動かない（確かめたい場面にならない）")
					}
					if err := os.WriteFile(filepath.Join(dir, "go"), nil, 0o600); err != nil {
						t.Fatal(err)
					}
					h.waitShell()
					if got, msg := h.bufferText("a.txt"), h.message(); got != tt.want || strings.Contains(msg, "E319") {
						t.Errorf("a.txt = %q, want %q（message %q）", got, tt.want, msg)
					}
				})
			}
		}
	}
}

// 待つ間に、画面が何度も替わるか、裏の a.txt が変わるときも、捨てるのは、見えている画面が最後に替わる前に打ったキーだけである。
// 外部のコマンドと、再生中の拡張機能の問い合わせのどちらでも同じである。端末を渡している :! では、替わった後のキーも捨てる。
//
// req: FR-19, FR-80, FR-81
func TestWaitScreenChangeOrder(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	const edited = "new\n" + waitTextA
	for _, tt := range []struct {
		// steps は、起きる順の並びである。x は、x を打つことを表す。
		steps string
		a, b  string
		// blindA は、:! の後の a.txt である。打った x はどれも働かないので、b.txt は変わらない。
		blindA string
	}{
		{"タブ x 編集", edited, "1\nb2\nb3", edited},
		{"タブ x カーソル", waitTextA, "1\nb2\nb3", waitTextA},
		{"タブ x 閉じる", "<none>", "1\nb2\nb3", "<none>"},
		{"x タブ x 編集 x", edited, "\nb2\nb3", edited},
		{"タブ x 編集 タブが戻る x", "new\n1\na2\na3", waitTextB, edited},
		{"x タブ x タブが戻る x タブ x", waitTextA, "1\nb2\nb3", waitTextA},
		{"タブ x タブが戻る x 編集 x", "new\n1\na2\na3", waitTextB, edited},
		{"窓 x 編集", edited, waitTextB, edited},
	} {
		for _, kind := range []string{":r !", ":!", "拡張機能"} {
			t.Run(tt.steps+"、"+kind, func(t *testing.T) {
				dir := writeFiles(t, map[string]string{"a.txt": waitTextA + "\n", "b.txt": waitTextB + "\n"})
				h := start(t, Config{WorkDir: dir, Extensions: []exthost.Spec{fakeStepsSpec(t)}, ReplayTimeout: 30 * time.Second})
				p := h.attachHandover(dir, filepath.Join(dir, "a.txt"), filepath.Join(dir, "b.txt"))
				var id uint64
				switch kind {
				case ":!":
					p.keys(":!true<CR>")
					id = p.job().ID
				case ":r !":
					p.keys(":r !touch started; while [ ! -e go ]; do sleep 0.01; done; echo OUT<CR>")
					waitFile(t, filepath.Join(dir, "started"))
				default:
					p.keys(":steps.arm hold<CR>")
					h.settle()
					h.e.do(func() { h.e.shared.Registers().Set('a', command.Register{Text: " rx"}) })
					p.keys("@a")
					h.eventually("待ち", func() bool { return h.e.replayPending() })
				}
				for step := range strings.FieldsSeq(tt.steps) {
					if step == "x" {
						p.keys("x")
						h.arrived()
						continue
					}
					h.e.do(func() { h.e.withView(h.e.findClient(2), func(session) { h.change(t, step, dir) }) })
					h.e.do(func() {})
				}
				switch kind {
				case ":!":
					p.reply(TerminalResult{ID: id})
					h.waitShell()
				case ":r !":
					if err := os.WriteFile(filepath.Join(dir, "go"), nil, 0o600); err != nil {
						t.Fatal(err)
					}
					h.waitShell()
				default:
					releaseSteps(t)
					h.waitReplayStopped(t)
				}
				h.settle()
				a, b := tt.a, tt.b
				if kind == ":!" {
					a, b = tt.blindA, waitTextB
				}
				gotA, gotB := h.bufferText("a.txt"), h.bufferText("b.txt")
				if kind == ":r !" {
					gotA = strings.Replace(gotA, "a1\nOUT\n", "a1\n", 1) // 出力は、a.txt の本文が変わっていなければ入る
				}
				if gotA != a || gotB != b {
					t.Errorf("a.txt = %q, want %q。b.txt = %q, want %q（message %q）", gotA, a, gotB, b, h.clientMessage(2))
				}
			})
		}
	}
}

// 残りのキーが無ければ、画面が替わっても知らせない。出力を入れられなければ、出力を捨てたことだけを知らせる。どちらでも、
// 「実行しています」の表示は消える。
//
// req: FR-80, FR-81
func TestShellScreenChangedWithoutKeys(t *testing.T) {
	for _, how := range []string{"タブ", "閉じる", "編集"} {
		dir := writeFiles(t, map[string]string{"a.txt": waitTextA + "\n", "b.txt": waitTextB + "\n"})
		h := start(t, Config{WorkDir: dir})
		p := h.attachHandover(dir, filepath.Join(dir, "a.txt"), filepath.Join(dir, "b.txt"))
		p.keys(":!true<CR>")
		id := p.job().ID
		h.e.do(func() { h.e.withView(h.e.findClient(2), func(session) { h.change(t, how, dir) }) })
		p.reply(TerminalResult{ID: id})
		h.waitShell()
		if msg := h.clientMessage(2); msg != "" {
			t.Errorf("%s: message = %q, want empty", how, msg)
		}
	}
	t.Setenv("SHELL", "/bin/sh")
	dir := writeFiles(t, map[string]string{"a.txt": waitTextA + "\n", "b.txt": waitTextB + "\n"})
	h := start(t, Config{WorkDir: dir})
	p := h.attachHandover(dir, filepath.Join(dir, "a.txt"), filepath.Join(dir, "b.txt"))
	p.keys(":r !touch started; while [ ! -e go ]; do sleep 0.01; done; echo OUT<CR>")
	waitFile(t, filepath.Join(dir, "started"))
	h.e.do(func() { h.e.withView(h.e.findClient(2), func(session) { h.change(t, "閉じる", dir) }) })
	if err := os.WriteFile(filepath.Join(dir, "go"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	h.waitShell()
	if msg, want := h.clientMessage(2), "E319: 外部のコマンドの実行中に、バッファが閉じたので、出力を捨てました"; msg != want {
		t.Errorf("message = %q, want %q", msg, want)
	}
}

// ポップアップの中で打った :! の間に、そのポップアップが閉じたら、残りのキーを下のタブで続ける。閉じて、タブも替わっていれば止める。
//
// req: FR-80, FR-81
func TestShellPopupClosed(t *testing.T) {
	for _, moved := range []bool{false, true} {
		for _, by := range []string{"先に打ったキー", "マクロ", "キーマップ"} {
			t.Run(map[bool]string{false: "下のタブ", true: "ほかのタブ"}[moved]+"、"+by, func(t *testing.T) {
				dir := writeFiles(t, map[string]string{"a.txt": waitTextA + "\n", "b.txt": waitTextB + "\n"})
				h := start(t, Config{WorkDir: dir, Keymap: map[string]map[string]string{"normal": {"Q": ":!true<CR>x"}}})
				p := h.attachHandover(dir, filepath.Join(dir, "a.txt"), filepath.Join(dir, "b.txt"))
				inClient := func(f func()) { h.e.do(func() { h.e.withView(h.e.findClient(2), func(session) { f() }) }) }
				inClient(func() { h.e.openTextFloat("窓", "w1\nw2", true) })
				h.e.do(func() { h.e.shared.Registers().Set('a', command.Register{Text: ":!true\rx"}) })
				p.keys(map[string]string{"先に打ったキー": ":!true<CR>x", "マクロ": "@a", "キーマップ": "Q"}[by])
				id := p.job().ID
				h.arrived()
				inClient(func() {
					h.e.closeFloat(true)
					if moved {
						h.change(t, "タブ", dir)
					}
				})
				p.reply(TerminalResult{ID: id})
				h.waitShell()
				a, msg := "1\na2\na3", ""
				if moved {
					a, msg = waitTextA, "E319: 外部のコマンドの実行中に、カーソルのある画面が替わったので、続きのキーを捨てました"
				}
				if got, b := h.bufferText("a.txt"), h.bufferText("b.txt"); got != a || b != waitTextB {
					t.Errorf("a.txt = %q, want %q。b.txt = %q", got, a, b)
				}
				if got := h.clientMessage(2); got != msg {
					t.Errorf("message = %q, want %q", got, msg)
				}
			})
		}
	}
}

// 分割したペインの中で打った :! の残りのキーは、そのペインで続ける。待つ間に元のタブが替わっても同じである。ペインが閉じたら、
// 元のタブで働かせずに止めて知らせる。
//
// req: FR-80, FR-81, FR-115
func TestShellInPane(t *testing.T) {
	for _, how := range []string{"", "タブ", "ペインが閉じる"} {
		for _, by := range []string{"先に打ったキー", "マクロ", "キーマップ"} {
			t.Run(how+"、"+by, func(t *testing.T) {
				dir := writeFiles(t, map[string]string{"a.txt": waitTextA + "\n", "b.txt": waitTextB + "\n"})
				var calls muxCalls
				cfg := Config{WorkDir: dir, Extensions: fakeSpecs(t), Keymap: map[string]map[string]string{"normal": {"Q": ":!true<CR>jx"}}}
				calls.config(&cfg)
				h := start(t, cfg)
				p := h.attachHandoverInfo(ClientInfo{ID: 2, Pane: "%9", WorkDir: dir, Files: []string{filepath.Join(dir, "a.txt"), filepath.Join(dir, "b.txt")}})
				p.keys(":fake.pane list<CR>")
				h.eventually("OpenPane", func() bool { _, ok := calls.last(true); return ok })
				call, _ := calls.last(true)
				h.waitPaneOpened(call.view)
				comp := h.attachComponent(call.view, true)
				h.e.do(func() { h.e.shared.Registers().Set('a', command.Register{Text: ":!true\rjx"}) })
				comp.keys(map[string]string{"先に打ったキー": ":!true<CR>jx", "マクロ": "@a", "キーマップ": "Q"}[by])
				id := p.job().ID
				h.arrived()
				h.e.do(func() {
					h.e.withView(h.e.findClient(2), func(e session) {
						if how == "ペインが閉じる" {
							e.closeAnyFloat(e.panes[0], true)
							return
						}
						h.change(t, how, dir)
					})
				})
				p.reply(TerminalResult{ID: id})
				h.waitShell()
				if a, b := h.bufferText("a.txt"), h.bufferText("b.txt"); a != waitTextA || b != waitTextB {
					t.Errorf("a.txt = %q、b.txt = %q（どちらも変わらないはず）", a, b)
				}
				h.e.do(func() {
					v := h.e.viewOf(h.e.findClient(2))
					if how == "ペインが閉じる" {
						if want := "ペインが閉じたので、続きのキーを捨てました"; !strings.Contains(v.message.Text, want) {
							t.Errorf("message = %q, want %q", v.message.Text, want)
						}
						return
					}
					if got := v.panes[0].bs.state.Cursor().Line; got != 1 {
						t.Errorf("ペインのカーソル = %d 行目, want 1", got)
					}
				})
			})
		}
	}
}

// :! の中から起動した待つだけの client が、タブを開いて閉じて戻ったら、残りのキーを元のタブで続ける。端末を渡し直した後に打ったキーも
// 捨てない。
//
// req: FR-80, FR-117
func TestShellContinuesAfterWaiter(t *testing.T) {
	for _, by := range []string{"後に打ったキー", "マクロ", "キーマップ"} {
		t.Run(by, func(t *testing.T) {
			dir := writeFiles(t, map[string]string{"a.txt": waitTextA + "\n", "MSG": "# comment\n"})
			h := start(t, Config{WorkDir: dir, Keymap: map[string]map[string]string{"normal": {"Q": ":!git commit<CR>x"}}})
			p := h.attachHandover(dir, filepath.Join(dir, "a.txt"))
			h.e.do(func() { h.e.shared.Registers().Set('a', command.Register{Text: ":!git commit\rx"}) })
			p.keys(map[string]string{"後に打ったキー": ":!git commit<CR>", "マクロ": "@a", "キーマップ": "Q"}[by])
			id := p.job().ID
			if _, err := h.e.Wait(t.Context(), WaitInfo{Files: []string{filepath.Join(dir, "MSG")}, Parent: 2, Done: func(string) {}}); err != nil {
				t.Fatal(err)
			}
			p.keys("Ofix<Esc>:wq<CR>")
			h.eventually("MSG が閉じること", func() bool { return h.e.findPath(filepath.Join(dir, "MSG")) == nil })
			p.reply(TerminalResult{ID: id, Released: true})
			if by == "後に打ったキー" {
				p.keys("x")
				h.arrived()
			}
			p.reply(TerminalResult{ID: id})
			h.waitShell()
			if got := h.bufferText("a.txt"); got != "1\na2\na3" {
				t.Errorf("a.txt = %q, want %q（message %q）", got, "1\na2\na3", h.clientMessage(2))
			}
		})
	}
}

// 待つだけの client のタブを開いている間に、利用者が元のファイルを編集してから戻ったら、マクロの残りは止めて知らせる。
// タブを閉じるキーに続けて打ったキーは、編集した後の元のファイルを見て打ったものなので、捨てない。
//
// req: FR-80, FR-117
func TestShellWaiterEditsOrigin(t *testing.T) {
	for _, macro := range []bool{false, true} {
		dir := writeFiles(t, map[string]string{"a.txt": waitTextA + "\n", "MSG": "# comment\n"})
		h := start(t, Config{WorkDir: dir})
		p := h.attachHandover(dir, filepath.Join(dir, "a.txt"))
		h.e.do(func() { h.e.shared.Registers().Set('a', command.Register{Text: ":!git commit\rdd"}) })
		p.keys(map[bool]string{false: ":!git commit<CR>", true: "@a"}[macro])
		id := p.job().ID
		if _, err := h.e.Wait(t.Context(), WaitInfo{Files: []string{filepath.Join(dir, "MSG")}, Parent: 2, Done: func(string) {}}); err != nil {
			t.Fatal(err)
		}
		typed, want := ":b a.txt<CR>x:b MSG<CR>:q<CR>x", "\na2\na3"
		if macro {
			typed, want = strings.TrimSuffix(typed, "x"), "1\na2\na3"
		}
		p.keys(typed)
		h.eventually("MSG が閉じること", func() bool { return h.e.findPath(filepath.Join(dir, "MSG")) == nil })
		h.arrived()
		p.reply(TerminalResult{ID: id, Released: true})
		p.reply(TerminalResult{ID: id})
		h.waitShell()
		msg := h.clientMessage(2)
		if got := h.bufferText("a.txt"); got != want {
			t.Errorf("マクロ = %v: a.txt = %q, want %q（message %q）", macro, got, want, msg)
		}
		if got := strings.Contains(msg, "バッファが変わったので、続きのキーを捨てました"); got != macro {
			t.Errorf("マクロ = %v: message = %q", macro, msg)
		}
	}
}

// 待つだけの client のタブを開いている間は、画面が利用者に見えている。その前に画面が替わっていても、その間に打ったキーは捨てない。
// 端末を渡し直した後に画面が替わったら、替わる前と後のどちらに打ったキーも捨てて知らせる。
//
// req: FR-80, FR-117
func TestShellWaiterScreenChanged(t *testing.T) {
	for _, tt := range []struct {
		when, b string
		dropped bool
	}{
		{"タブを開く前", "1\nb2\nb3", false},
		{"端末を渡し直した後", waitTextB, true},
	} {
		t.Run(tt.when, func(t *testing.T) {
			dir := writeFiles(t, map[string]string{"a.txt": waitTextA + "\n", "b.txt": waitTextB + "\n", "MSG": "# comment\n"})
			h := start(t, Config{WorkDir: dir})
			p := h.attachHandover(dir, filepath.Join(dir, "a.txt"), filepath.Join(dir, "b.txt"))
			change := func(when string) {
				if when != tt.when {
					return
				}
				h.e.do(func() { h.e.withView(h.e.findClient(2), func(session) { h.change(t, "タブ", dir) }) })
				h.e.do(func() {})
			}
			p.keys(":!git commit<CR>")
			id := p.job().ID
			change("タブを開く前")
			if _, err := h.e.Wait(t.Context(), WaitInfo{Files: []string{filepath.Join(dir, "MSG")}, Parent: 2, Done: func(string) {}}); err != nil {
				t.Fatal(err)
			}
			keys := ":b b.txt<CR>:bd MSG<CR>x" // x は、b.txt を見て打つ
			if tt.dropped {
				keys = ":q<CR>"
			}
			p.keys(keys)
			h.eventually("MSG が閉じること", func() bool { return h.e.findPath(filepath.Join(dir, "MSG")) == nil })
			p.reply(TerminalResult{ID: id, Released: true})
			if tt.dropped {
				p.keys("x")
				h.arrived()
			}
			change("端末を渡し直した後")
			if tt.dropped {
				p.keys("x")
			}
			h.arrived()
			p.reply(TerminalResult{ID: id})
			h.waitShell()
			msg := h.clientMessage(2)
			if a, b := h.bufferText("a.txt"), h.bufferText("b.txt"); a != waitTextA || b != tt.b {
				t.Errorf("a.txt = %q, want %q。b.txt = %q, want %q（message %q）", a, waitTextA, b, tt.b, msg)
			}
			if got := strings.Contains(msg, "カーソルのある画面が替わったので、続きのキーを捨てました"); got != tt.dropped {
				t.Errorf("message = %q", msg)
			}
		})
	}
}

// 捨てるキーの中に <C-c> があれば、中断の印も下ろす。残すと、次の問い合わせが、利用者の打っていない <C-c> で中断する。
//
// req: FR-81
func TestSettleTypedInterrupt(t *testing.T) {
	h := start(t, Config{})
	h.e.do(func() {
		c := h.e.view
		s := h.e.waitScreen()
		h.e.keys.push(keyInput{c: c, key: interruptKey, passed: true})
		c.intr.Store(true)
		if !h.e.settleTyped(c, &s, true, false) || !h.e.keys.empty() || c.intr.Load() {
			t.Errorf("列が空 = %v、中断の印 = %v", h.e.keys.empty(), c.intr.Load())
		}
	})
}

// 再生中の拡張機能の問い合わせの間に、画面かバッファが替わって再生を止めたら、替わる前に打ったキーも捨てて知らせる。替わった後に打った
// キーは、替わった画面で働く。問い合わせた拡張機能が移ったのなら、続けて打ったキーも移った先で働く。
//
// req: FR-19
func TestReplayScreenChangedTypedAhead(t *testing.T) {
	for _, tt := range []struct {
		how, steps    string
		before, after string
		a, b          string
		stopped       bool
	}{
		{"", "hold", "x", "", "2\na2\na3", waitTextB, false},
		{"", "open=b.txt hold", "x", "", waitTextA, "2\nb2\nb3", false},
		{"タブ", "hold", "x", "", waitTextA, waitTextB, true},
		{"タブ", "hold", "x", "x", waitTextA, "1\nb2\nb3", true},
		{"編集", "hold", "x", "", "new\n" + waitTextA, waitTextB, true},
		{"窓", "hold", "x", "", waitTextA, waitTextB, true},
		{"閉じる", "hold", "x", "", "<none>", waitTextB, true},
		{"カーソル", "hold", "x", "", waitTextA, waitTextB, true},
	} {
		t.Run(tt.how+"、"+tt.steps+"、"+tt.after, func(t *testing.T) {
			dir := writeFiles(t, map[string]string{"a.txt": waitTextA + "\n", "b.txt": waitTextB + "\n"})
			h := start(t, Config{WorkDir: dir, Extensions: []exthost.Spec{fakeStepsSpec(t)}, ReplayTimeout: 30 * time.Second})
			p := h.attach(ClientInfo{ID: 2, WorkDir: dir, Files: []string{filepath.Join(dir, "a.txt"), filepath.Join(dir, "b.txt")}})
			p.keys(":steps.arm " + strings.ReplaceAll(tt.steps, "=", "="+dir+"/") + "<CR>")
			h.settle()
			h.e.do(func() { h.e.shared.Registers().Set('a', command.Register{Text: " rx"}) }) // 残りは x
			p.keys("@a")
			h.eventually("待ち", func() bool {
				return h.e.replayPending() && (tt.steps == "hold" || filepath.Base(h.e.viewOf(h.e.findClient(2)).cur.path) == "b.txt")
			})
			p.keys(tt.before)
			h.arrived()
			h.e.do(func() { h.e.withView(h.e.findClient(2), func(session) { h.change(t, tt.how, dir) }) })
			h.e.do(func() {})
			p.keys(tt.after)
			h.arrived()
			releaseSteps(t)
			h.waitReplayStopped(t)
			h.settle()
			// 続けたときは、残りの x と、続けて打った x の 2 文字が消える。
			a, b := tt.a, tt.b
			if !tt.stopped {
				a, b = strings.TrimPrefix(a, "2"), strings.TrimPrefix(b, "2")
			}
			if gotA, gotB := h.bufferText("a.txt"), h.bufferText("b.txt"); gotA != a || gotB != b {
				t.Errorf("a.txt = %q, want %q。b.txt = %q, want %q（message %q）", gotA, a, gotB, b, h.clientMessage(2))
			}
			if tt.after != "" {
				return // 続きのキーが知らせを消す
			}
			msg := h.clientMessage(2)
			if got := strings.Contains(msg, "再生を止めました") && strings.Contains(msg, "その前に打ったキーを捨てました"); got != tt.stopped {
				t.Errorf("message = %q、止めて捨てた知らせ = %v, want %v", msg, got, tt.stopped)
			}
		})
	}
}
