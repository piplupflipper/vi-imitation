package editor

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// "|" で区切った行の残りを、左の動作が別の所へ頼んだだけで戻ったときと、途中で止めたときに、実行せずに知らせることのテストである（#1290）。

// stopTerm は、端末を子プロセスへ渡すことと、シェルの背面へ移すことの両方を扱える client の端末を真似る。
// 背面へ移る頼みには返事をしない（頼んだだけで、まだ止まっていない時点を作る）。
type stopTerm struct{ *handoverTerm }

func (stopTerm) SuspendsTerminal() bool { return true }

func (stopTerm) SuspendTerminal(uint64) {}

// attachStop は、client 2（ペイン %2、作業ディレクトリ dir、ファイル files）を、端末 stopTerm で h のエディタに足す。
func (h *harness) attachStop(dir string, files ...string) *handoverPeer {
	h.t.Helper()
	st := stopTerm{&handoverTerm{exitTerm: &exitTerm{fakeTerm: newFakeTerm()}}}
	h.peers = append(h.peers, st.fakeTerm)
	if err := h.e.Attach(st, ClientInfo{ID: 2, Pane: "%2", WorkDir: dir, Files: files}); err != nil {
		h.t.Fatalf("Attach = %v", err)
	}
	return &handoverPeer{peer: &peer{h: h, term: st.exitTerm}, ho: st.handoverTerm}
}

// checkNotice は、client 2 のメッセージの行が want で、80 桁に収まることを確かめる。
func (h *harness) checkNotice(want string) {
	h.t.Helper()
	if h.clientTabs() == "終了" {
		h.t.Errorf("client 2 が終わった, want message %q", want)
		return
	}
	got := h.clientMessage(2)
	if got != want {
		h.t.Errorf("message = %q, want %q", got, want)
	}
	if w := ui.StringWidth(got, 8); w > 80 {
		h.t.Errorf("message %q の幅 = %d, want 80 以下", got, w)
	}
}

// 別の client、シェル、新しいペインへ頼んだだけで戻る動作の右は、実行せずに知らせる。右が無ければ、動作の知らせのままにする。
// 同じ client の中で済む動作の右は、続ける。キーの入力、キーマップの右辺、マクロの再生で同じ結果になる。
//
// client 1 のタブは z.txt、client 2 のタブは a.txt と b.txt で、a.txt の 1 行目を NEW に変えて（未保存）から、client 2 で行を打つ。
//
// req: FR-05, FR-08, FR-63, FR-408, FR-410, FR-453
func TestExLineHandedOff(t *testing.T) {
	const a, b, z = "aaa/bbb/", "b1/b2/", "z1/z2/"
	for _, tt := range []struct {
		line, tabs string
		a, b, z    string // 終わった後のファイルの中身（改行は /）
		msg        string
	}{
		{"b z.txt|1d|w", "*a.txt+ b.txt", a, b, z, "z.txt は client 1 のタブなので、残りを実行していません: 1d|w"},
		{"e z.txt|1d|w", "*a.txt+ b.txt", a, b, z, "z.txt は client 1 のタブなので、残りを実行していません: 1d|w"},
		{"tab.new z.txt|1d|w", "*a.txt+ b.txt", a, b, z, "z.txt は client 1 のタブなので、残りを実行していません: 1d|w"},
		{"w|b z.txt|q", "*a.txt b.txt", "NEW/bbb/", b, z, "z.txt は client 1 のタブなので、残りを実行していません: q"},
		{"b b.txt|b z.txt|1d|w", "a.txt+ *b.txt", a, b, z, "z.txt は client 1 のタブなので、残りを実行していません: 1d|w"},
		{"tab.send 1|1d|w", "*b.txt", a, b, z, "a.txt を client 1 へ送ったので、残りを実行していません: 1d|w"},
		{"tab.split|1d|w", "*a.txt+ b.txt", a, b, z, "a.txt を新しいペインへ切り出すので、残りを実行していません: 1d|w"},
		{"diffsplit c.txt|1d|w", "*a.txt+ b.txt", a, b, z, "c.txt を別のペインで開くので、残りを実行していません: 1d|w"},
		{"suspend|1d|w", "*a.txt+ b.txt", a, b, z, "シェルの背面へ移るので、残りを実行していません: 1d|w"},
		{"stop | : 1d | w", "*a.txt+ b.txt", a, b, z, "シェルの背面へ移るので、残りを実行していません: 1d | w"},

		{"b z.txt", "*a.txt+ b.txt", a, b, z, "z.txt は client 1 のタブです（そのペインへ移ります）"},
		{"b z.txt|", "*a.txt+ b.txt", a, b, z, "z.txt は client 1 のタブです（そのペインへ移ります）"},
		{`b z.txt| : "注釈`, "*a.txt+ b.txt", a, b, z, "z.txt は client 1 のタブです（そのペインへ移ります）"},
		{"suspend", "*a.txt+ b.txt", a, b, z, ""},
		{"diffsplit z.txt|2d|w", "*a.txt b.txt", "NEW/", b, z, ""},
		{"b b.txt|1d|w", "a.txt+ *b.txt", a, "b2/", z, ""},
	} {
		for _, how := range []string{"キー", "キーマップ", "マクロ"} {
			t.Run(how+" :"+tt.line, func(t *testing.T) {
				dir := writeFiles(t, map[string]string{"z.txt": "z1\nz2\n", "a.txt": "aaa\nbbb\n", "b.txt": "b1\nb2\n", "c.txt": "c\n"})
				h := start(t, Config{
					WorkDir: dir, CheckInterval: -1, Keymap: normalKeys("Q", ":"+tt.line+"<CR>"),
					FocusPane: func(string, string) error { return nil },
					SplitPane: func(string, string, string, string, SplitOptions) error { return nil },
				}, filepath.Join(dir, "z.txt"))
				h.e.do(func() { h.clients()[0].info = ClientInfo{ID: 1, Pane: "%1", WorkDir: dir} })
				p := h.attachStop(dir, "a.txt", "b.txt")
				p.keys("ccNEW<Esc>")
				h.settle()
				switch how {
				case "キー":
					p.keys(":" + tt.line + "<CR>")
				case "キーマップ":
					p.keys("Q")
				case "マクロ":
					h.setMacro(":" + tt.line + "\r")
					p.keys("@a")
				}
				h.settle()
				if got := h.clientTabs(); got != tt.tabs {
					t.Errorf("タブ = %q, want %q", got, tt.tabs)
				}
				for name, want := range map[string]string{"a.txt": tt.a, "b.txt": tt.b, "z.txt": tt.z} {
					if got := strings.ReplaceAll(readFile(t, filepath.Join(dir, name)), "\n", "/"); got != want {
						t.Errorf("%s = %q, want %q", name, got, want)
					}
				}
				if tt.a == a {
					if got := h.bufferText("a.txt"); got != "NEW\nbbb" {
						t.Errorf("a.txt の本文 = %q", got)
					}
				}
				if tt.msg != "" || tt.line == "suspend" {
					h.checkNotice(tt.msg)
				}
			})
		}
	}
}

// マクロの再生の途中で、別の client のタブへ移る動作をしたら、行の残りが無くても、マクロの残りのキーを元のバッファで動かさない。
// 入れ子の再生と、回数を付けた再生でも同じである。残りのキーが無ければ、再生は成り立つ。
//
// req: FR-05, FR-63
func TestReplayHandedOff(t *testing.T) {
	const stopped = "z.txt は client 1 のタブなので、残りを実行していません"
	for _, tt := range []struct{ name, a, b, keys, text, msg string }{
		{"残りのキー", ":b z.txt\rx", "", "@a", "aaa", stopped},
		{"入れ子の外側の残り", "@bx", ":b z.txt\r", "@a", "aaa", stopped},
		{"回数の残り", "x:b z.txt\r", "", "3@a", "aa", stopped},
		{"残りが無い", "x:b z.txt\r", "", "@a", "aa", "z.txt は client 1 のタブです"},
		{"別のバッファを経た残り", ":b b.txt|b a.txt|b z.txt\rx", "", "@a", "aaa", stopped},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := writeFiles(t, map[string]string{"z.txt": "z1\n", "a.txt": "aaa\n", "b.txt": "b1\n"})
			h := start(t, Config{WorkDir: dir, CheckInterval: -1}, filepath.Join(dir, "z.txt"))
			h.e.do(func() { h.clients()[0].info = ClientInfo{ID: 1, WorkDir: dir} })
			p := h.attachStop(dir, "a.txt", "b.txt")
			if tt.b != "" {
				h.setMacro(tt.b)
				h.e.do(func() {
					regs := h.cur().state.Registers()
					reg, _ := regs.Get('a')
					regs.Set('b', reg)
				})
			}
			h.setMacro(tt.a)
			p.keys(tt.keys)
			h.settle()
			if got := h.bufferText("a.txt"); got != tt.text {
				t.Errorf("a.txt の本文 = %q, want %q", got, tt.text)
			}
			h.checkNotice(tt.msg)
			if got := h.bufferText("z.txt"); got != "z1" {
				t.Errorf("z.txt の本文 = %q", got)
			}
		})
	}
}

// 「ポップアップで見る」の抜粋の本物が別の client のタブなら、:tabopen の右を実行しない。別の client がシェルの背面で止まっていれば、
// 知らせに、戻れることも添える。最後のタブを送って client が終わるときは、知らせずに終わる。
//
// req: FR-08, FR-63, FR-110, FR-408, FR-455
func TestExLineHandedOffOthers(t *testing.T) {
	for _, tt := range []struct {
		name, keys, tabs, msg string
		before                func(e session, z string)
	}{
		{"抜粋を広げる", "<C-w>w:tabopen|1d|w", "*a.txt", "z.txt は client 1 のタブなので、残りを実行していません: 1d|w", func(e session, z string) {
			if _, _, err := e.editorOpen(ext.EditorOpenParams{Path: z, Position: &ext.Position{}, Peek: true}); err != nil {
				t.Error(err)
			}
		}},
		{"止まっている client のタブ", ":b z.txt|1d|w", "*a.txt", "z.txt は client 1 のタブ（fg で戻れます）なので、残りを実行していません: 1d|w", func(e session, _ string) {
			e.findClient(1).suspendID = 1
		}},
		{"最後のタブを送る", ":tab.send 1|1d|w", "終了", "", func(session, string) {}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := writeFiles(t, map[string]string{"z.txt": "z1\nz2\n", "a.txt": "a1\na2\n"})
			z := filepath.Join(dir, "z.txt")
			h := start(t, Config{WorkDir: dir, CheckInterval: -1}, z)
			h.e.do(func() { h.clients()[0].info = ClientInfo{ID: 1, WorkDir: dir} })
			p := h.attachStop(dir, "a.txt")
			h.e.do(func() { h.e.withView(h.e.findClient(2), func(e session) { tt.before(e, z) }) })
			p.keys(tt.keys + "<CR>")
			h.settle()
			h.eventually("タブ", func() bool { return h.e.findClient(2) == nil || tt.tabs != "終了" })
			if got := h.clientTabs(); got != tt.tabs {
				t.Errorf("タブ = %q, want %q", got, tt.tabs)
			}
			if tt.msg != "" {
				h.checkNotice(tt.msg)
			}
			h.e.do(func() {
				noted := slices.ContainsFunc(h.e.msgHistory, func(m ui.Message) bool { return strings.Contains(m.Text, "残りを実行していません") })
				if noted != (tt.msg != "") {
					t.Errorf("履歴に残りの知らせがある = %v, want %v", noted, tt.msg != "")
				}
			})
			if got := readFile(t, z) + readFile(t, filepath.Join(dir, "a.txt")); got != "z1\nz2\na1\na2\n" {
				t.Errorf("ファイル = %q", got)
			}
			if a, b := h.bufferText("a.txt"), h.bufferText("z.txt"); a != "a1\na2" || b != "z1\nz2" {
				t.Errorf("本文 = %q, %q", a, b)
			}
		})
	}
}

// 整形を <C-c> でやめた :wa が、続けて書き込むかの問いを出しても、y と答えた後に行の残りを実行しない。
//
// req: FR-08, FR-58
func TestExLineInterruptedThenPrompt(t *testing.T) {
	dir := writeFiles(t, map[string]string{"z.txt": "z\n", "a.txt": "aaa\n", "b.txt": "b1\n"})
	h := startSlowSave(t, dir)
	p := h.attachStop(dir, "a.txt", "b.txt")
	p.keys("ccslow<Esc>:b b.txt<CR>ccnew<Esc>")
	h.settle()
	writeExternal(t, filepath.Join(dir, "b.txt"), "外の変更\n")
	p.keys(":wa|q<CR>")
	h.eventuallyOff("整形の待ち", func() bool { return h.e.forwarded.Load() == h.sent && h.e.keys.empty() })
	h.stillWaiting("整形の待ち")
	p.keys("<C-c>")
	h.eventually("書き込むかの問い", func() bool { return h.e.confirming.prompt != nil })
	h.noInterruptLeft()
	p.keys("y")
	h.settle()
	if got := h.clientTabs(); got != "a.txt *b.txt" {
		t.Errorf("タブ = %q", got)
	}
	h.checkNotice("整形を中断して保存したので、残りを実行していません: q")
	if got := readFile(t, filepath.Join(dir, "a.txt")) + readFile(t, filepath.Join(dir, "b.txt")); got != "slow\nnew\n" {
		t.Errorf("ファイル = %q", got)
	}
}

// startSlowSave は、1 行目が slow のバッファの保存の前の整形に、取り消されるまで答えない拡張機能を稼働中にする。client 1 のタブは z.txt である。
func startSlowSave(t *testing.T, dir string) *harness {
	t.Helper()
	spec := providerSpecs(t)[0]
	spec.Manifest.SaveHook, spec.Manifest.Provides = true, []ext.Operation{ext.OpFormat}
	spec.Manifest.Activation = []ext.Activation{{On: ext.ActivationStartup}}
	h := start(t, Config{
		WorkDir: dir, CheckInterval: -1, Extensions: []exthost.Spec{spec}, ElevateCommand: []string{"/fake/doas"},
		Host: exthost.Config{WillSaveTimeout: time.Minute, InitTimeout: 30 * time.Second},
	}, filepath.Join(dir, "z.txt"))
	h.waitState("lspx", exthost.StateRunning)
	return h
}

// 保存の前の整形を待つ間に、打った client が <C-c> を打つと、整形をやめて保存し、行の残りと :wq の :q を実行せずに知らせる。
//
// req: FR-08, FR-58
func TestExLineInterruptedFormat(t *testing.T) {
	const notice = "整形を中断して保存したので、残りを実行していません"
	for _, tt := range []struct {
		line, tabs, msg string
	}{
		{"w|b b.txt|1d|w", "*a.txt b.txt", notice + ": b b.txt|1d|w"},
		{"w|q", "*a.txt b.txt", notice + ": q"},
		{"wq", "*a.txt b.txt", notice},
		{"wa|q", "*a.txt b.txt", notice + ": q"},
		{"wqa", "*a.txt b.txt", notice},
		{"w", "*a.txt b.txt", ""},
	} {
		for _, macro := range []bool{false, true} {
			name := "キー :"
			if macro {
				name = "マクロ :"
			}
			t.Run(name+tt.line, func(t *testing.T) {
				dir := writeFiles(t, map[string]string{"z.txt": "z\n", "a.txt": "aaa\n", "b.txt": "b1\nb2\n"})
				h := startSlowSave(t, dir)
				p := h.attachStop(dir, "a.txt", "b.txt")
				p.keys("ccslow<Esc>")
				h.settle()
				if macro {
					h.setMacro(":" + tt.line + "\r")
					p.keys("@a")
				} else {
					p.keys(":" + tt.line + "<CR>")
				}
				h.eventuallyOff("整形の待ち", func() bool { return h.e.forwarded.Load() == h.sent && h.e.keys.empty() })
				h.stillWaiting("整形の待ち")
				p.keys("<C-c>")
				h.noInterruptLeft()
				if got := h.clientTabs(); got != tt.tabs {
					t.Errorf("タブ = %q, want %q", got, tt.tabs)
				}
				for name, want := range map[string]string{"a.txt": "slow\n", "b.txt": "b1\nb2\n"} {
					if got := readFile(t, filepath.Join(dir, name)); got != want {
						t.Errorf("%s = %q, want %q", name, got, want)
					}
				}
				if tt.msg != "" {
					h.checkNotice(tt.msg)
				} else if got := h.clientMessage(2); strings.Contains(got, "残りを実行") {
					t.Errorf("残りが無いのに知らせた: %q", got)
				}
			})
		}
	}
}

// 整形を <C-c> でやめた後に、権限を上げて書いても、行の残りは実行しない。
//
// req: FR-58, FR-79
func TestExLineInterruptedElevatedSave(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root は権限の不足にならない")
	}
	for _, line := range []string{"w|q", "wa|q"} {
		t.Run(line, func(t *testing.T) {
			dir := writeFiles(t, map[string]string{"z.txt": "z\n", "b.txt": "b\n", "ro/a.txt": "slow\n"})
			path := filepath.Join(dir, "ro", "a.txt")
			lockFile(t, path)
			h := startSlowSave(t, dir)
			p := h.attachStop(dir, path, "b.txt")
			p.keys("onew<Esc>:" + line + "<CR>")
			h.eventuallyOff("整形の待ち", func() bool { return h.e.forwarded.Load() == h.sent && h.e.keys.empty() })
			h.stillWaiting("整形の待ち")
			p.keys("<C-c>")
			h.eventually("権限を上げる問い", func() bool { return h.e.confirming.prompt != nil })
			h.noInterruptLeft()
			p.keys("y")
			p.writeJob(path)
			h.settle()
			if got := h.clientTabs(); got != "*a.txt b.txt" {
				t.Errorf("タブ = %q", got)
			}
			h.checkNotice("整形を中断して保存したので、残りを実行していません: q")
		})
	}
}

// lockFile は、path のファイルとディレクトリを書けなくする。テストの終わりに、消せるように戻す。
func lockFile(t *testing.T, path string) {
	t.Helper()
	setMode(t, path, 0o400)
	setMode(t, filepath.Dir(path), 0o500)
	t.Cleanup(func() { _ = os.Chmod(filepath.Dir(path), 0o700) }) //nolint:gosec // 一時ディレクトリを消せるように書き込みを戻すだけである
}

// writeJob は、権限を上げた書き出しの頼みを待ち、tee の代わりに path へ書いて、成功の結果を送る。終わったら、path は書けるファイルになる。
func (p *handoverPeer) writeJob(path string) {
	p.h.t.Helper()
	p.finishJob(p.job(), path)
}

// finishJob は、書き出しの頼み j の中身を path へ書いて、成功の結果を送り、本体が受け終えるまで待つ。
func (p *handoverPeer) finishJob(j TerminalJob, path string) {
	p.h.t.Helper()
	setMode(p.h.t, filepath.Dir(path), 0o700)
	_ = os.Remove(path)
	if err := os.WriteFile(path, j.Commands[0].Input, 0o600); err != nil {
		p.h.t.Fatal(err)
	}
	p.reply(TerminalResult{ID: j.ID})
	p.h.eventually("権限を上げた保存の終わり", func() bool { return p.h.e.shell == nil })
}

// 表示のコマンド :messages と :intro は引数を取らないので、"|" の右を黙って捨てずに、E488 で知らせる。
//
// req: FR-08
func TestShowCommandsKeepBar(t *testing.T) {
	for _, line := range []string{"messages|w c.txt", "mes |w c.txt", "messages x", "intro|w c.txt"} {
		dir := writeFiles(t, map[string]string{"a.txt": "aaa\n"})
		h := start(t, Config{WorkDir: dir, CheckInterval: -1}, filepath.Join(dir, "a.txt"))
		h.keys(":" + line + "<CR>")
		h.settle()
		_, arg, _ := strings.Cut(strings.Replace(line, "|", " |", 1), " ")
		if got, want := h.message(), "E488: 余分な文字があります: "+strings.TrimSpace(arg); got != want {
			t.Errorf(":%s: message = %q, want %q", line, got, want)
		}
		if _, err := os.Stat(filepath.Join(dir, "c.txt")); err == nil {
			t.Errorf(":%s: c.txt を書いた", line)
		}
	}
}

// 権限を上げた書き出しの間に、別の client がタブを替えるか、行を打ったバッファが閉じて、行の残りを続けるバッファが無くなったら、
// 残りを別のバッファで実行せずに知らせる。
//
// req: FR-79
func TestExLineLostBuffer(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root は権限の不足にならない")
	}
	for _, tt := range []struct {
		name, line, msg string
		file            string                           // 書けないファイル
		during          func(h *harness, path, d string) // 書き出しの間にイベントループで行うこと
	}{
		{"タブが替わり、:q で閉じた", "w|q|1d|w", "a.txt を閉じたので、残りを実行していません: 1d|w", "a.txt", func(h *harness, _, d string) {
			h.e.withView(h.e.findClient(2), func(session) { h.e.enter(h.e.findPath(d).view) })
		}},
		{"書き出すバッファが閉じた", "w|1d|w", "a.txt を閉じたので、残りを実行していません: 1d|w", "a.txt", func(h *harness, path, _ string) {
			h.e.closeBufferState(h.e.findPath(path))
		}},
		{"別のファイルへの書き出しの間に、打ったバッファが閉じた", "w ro/c.txt|1d|w", "a.txt を閉じたので、残りを実行していません: 1d|w", "c.txt", func(h *harness, path, _ string) {
			h.e.closeBufferState(h.e.findPath(path))
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := writeFiles(t, map[string]string{"z.txt": "z\n", "d.txt": "d1\nd2\n", "ro/a.txt": "a1\na2\n"})
			path, out, other := filepath.Join(dir, "ro", "a.txt"), filepath.Join(dir, "ro", tt.file), filepath.Join(dir, "d.txt")
			lockFile(t, path)
			h := start(t, Config{WorkDir: dir, CheckInterval: -1, ElevateCommand: []string{"/fake/doas"}}, filepath.Join(dir, "z.txt"))
			p := h.attachStop(dir, path, other)
			p.keys("ccnew<Esc>:" + tt.line + "<CR>")
			h.eventually("権限を上げる問い", func() bool { return h.e.confirming.prompt != nil })
			p.keys("y")
			j := p.job()
			h.e.do(func() { tt.during(h, path, other) })
			p.finishJob(j, out)
			h.settle()
			if got := h.clientTabs(); got != "*d.txt" {
				t.Errorf("タブ = %q, want d.txt だけ", got)
			}
			if got := readFile(t, other) + h.bufferText("d.txt"); got != "d1\nd2\nd1\nd2" {
				t.Errorf("d.txt = %q", got)
			}
			h.checkNotice(tt.msg)
		})
	}
}

// 権限を上げた書き出しの間に編集が入っても、その後に :wa が編集も書き出すか、:e! が編集を捨てたら、続きの :q は閉じる。
//
// req: FR-79
func TestExLineSavedEditMeanwhile(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root は権限の不足にならない")
	}
	const refused = "E37: a.txt は書き込みの間に編集されたので閉じません（:w で保存）"
	for _, tt := range []struct {
		line, edit string // edit は、書き出しの間に client 1 で打つ拡張機能のコマンド
		again      bool   // :wa の書き出しも、権限を上げて行う
		tabs, disk string
		msg        string
	}{
		{line: "w|wa|q", edit: "fake.write", tabs: "*b.txt", disk: "written a.txt\n"},
		{line: "w|wa|q", edit: "fake.write", again: true, tabs: "*b.txt", disk: "written a.txt\n"},
		{line: "w|e!|q", edit: "fake.write", tabs: "*b.txt", disk: "new\n"},
		{line: "w|q", edit: "fake.write", tabs: "*a.txt+ b.txt", disk: "new\n", msg: refused},
		// アンドゥで読み込んだときの中身へ戻ると、未保存の変更は無いことになるが、ファイルの中身とは違う。:wa は書かないので、閉じない。
		{line: "w|wa|q", edit: "undo", tabs: "*a.txt b.txt", disk: "new\n", msg: refused},
	} {
		name := tt.line + " " + tt.edit
		if tt.again {
			name += " 2 回目も権限を上げる"
		}
		t.Run(name, func(t *testing.T) {
			dir := writeFiles(t, map[string]string{"z.txt": "z\n", "b.txt": "b\n", "ro/a.txt": "aaa\n"})
			path := filepath.Join(dir, "ro", "a.txt")
			lockFile(t, path)
			h := start(t, Config{
				WorkDir: dir, CheckInterval: -1, Extensions: fakeSpecs(t)[:1], ElevateCommand: []string{"/fake/doas"},
			}, filepath.Join(dir, "z.txt"))
			h.runFake()
			p := h.attachStop(dir, path, "b.txt")
			p.keys("ccnew<Esc>:" + tt.line + "<CR>")
			h.eventually("権限を上げる問い", func() bool { return h.e.confirming.prompt != nil })
			p.keys("y")
			j := p.job()
			if tt.edit == "undo" {
				h.e.do(func() {
					bs := h.e.findPath(path)
					ch, _ := bs.buf.Undo()
					h.e.commitChange(bs, ch)
					if bs.buf.Modified() {
						t.Error("アンドゥの後も未保存の変更がある")
					}
				})
			} else {
				h.keys(":" + tt.edit + " " + path + "<CR>")
				h.waitWrite()
			}
			if tt.again {
				// 1 回目の書き出しの後も、書けないままにする。
				setMode(t, filepath.Dir(path), 0o700)
				_ = os.Remove(path)
				if err := os.WriteFile(path, j.Commands[0].Input, 0o400); err != nil {
					t.Fatal(err)
				}
				setMode(t, filepath.Dir(path), 0o500)
				p.reply(TerminalResult{ID: j.ID})
				h.eventually("2 回目の問い", func() bool { return h.e.confirming.prompt != nil })
				p.keys("y")
				h.eventually("2 回目の頼み", func() bool { j2, _ := p.ho.lastJob(); return j2.ID != j.ID })
				j, _ = p.ho.lastJob()
			}
			p.finishJob(j, path)
			h.settle()
			if got := h.clientTabs(); got != tt.tabs {
				t.Errorf("タブ = %q, want %q", got, tt.tabs)
			}
			if got := readFile(t, path); got != tt.disk {
				t.Errorf("a.txt = %q, want %q", got, tt.disk)
			}
			if tt.msg != "" {
				h.checkNotice(tt.msg)
			}
		})
	}
}

// 書き込むかの問いと、逆順の範囲を入れ替えるかの問いに n と答えたら、行の残りを実行せずに知らせる。残りの無い :w では知らせない。
//
// req: FR-08
func TestExLineRefusedPrompt(t *testing.T) {
	for _, tt := range []struct{ line, msg string }{
		{"w|1d|w", "書き込まなかったので、残りを実行していません: 1d|w"},
		{"wq", "書き込まなかったので、残りを実行していません"},
		{"w", ""},
		{"2,1d|w", "範囲を入れ替えなかったので、実行していません: 2,1d|w"},
	} {
		dir := writeFiles(t, map[string]string{"z.txt": "z\n", "a.txt": "a1\na2\n"})
		path := filepath.Join(dir, "a.txt")
		h := start(t, Config{WorkDir: dir, CheckInterval: -1}, filepath.Join(dir, "z.txt"))
		p := h.attachStop(dir, path)
		p.keys("ccnew<Esc>")
		h.settle()
		writeExternal(t, path, "外の変更\n")
		p.keys(":" + tt.line + "<CR>")
		h.eventually("問い", func() bool { return h.e.confirming.prompt != nil || h.e.confirming.ex != nil })
		p.keys("n")
		h.settle()
		h.checkNotice(tt.msg)
		if got := h.bufferText("a.txt"); got != "new\na2" {
			t.Errorf(":%s: 本文 = %q", tt.line, got)
		}
		if got := readFile(t, path); got != "外の変更\n" {
			t.Errorf(":%s: a.txt = %q", tt.line, got)
		}
	}
}
