package editor

import (
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// この節は、"|" で区切った Ex コマンドを、左から 1 件ずつ、前のコマンドの後のバッファとカーソルで実行することのテストである（#1288）。

// clientTabs は、client 2 のタブを「*<カーソルのあるタブ> <ほかのタブ>」の形で並びの順に返す。未保存の変更があれば名前に + を付ける。
// client が終わっていれば "終了" を返す。
func (h *harness) clientTabs() string {
	h.t.Helper()
	out := "終了"
	h.e.do(func() {
		c := h.e.findClient(2)
		if c == nil {
			return
		}
		v := h.e.viewOf(c)
		tabs := make([]string, len(c.tabs))
		for i, bs := range c.tabs {
			if bs.path != "" {
				tabs[i] = filepath.Base(bs.path)
			}
			if bs == v.cur {
				tabs[i] = "*" + tabs[i]
			}
			if bs.buf.Modified() {
				tabs[i] += "+"
			}
		}
		out = strings.Join(tabs, " ")
	})
	return out
}

// 右のコマンドは、左のコマンドが行を終えた後のバッファで動く。左が失敗したら動かない。キーの入力、キーマップの右辺、マクロの再生で同じ結果になる。
//
// client 2 のタブは a.txt、b.txt、d.txt で、a.txt の 1 行目を NEW に変えて（未保存）から行を打つ。
// ファイルの中身、残るタブ、未保存の変更、誤りの期待値は、タブを 3 つ開いた Vim 9.1 で、同じ行を実行した結果から決めた（2027-01-02。
// :b は、開いているタブへ移る :sb で、:tab.new は :tabnew で確かめた）。タブを閉じた後に移る先と、:g の中の :w は、この本体の規則による。
//
// req: FR-05, FR-08
func TestExLineSteps(t *testing.T) {
	const a, b, d = "NEW/bbb/ccc/", "b2/bbb/", "d1/d2/"
	for _, tt := range []struct {
		line, tabs string
		a, b, d    string // 終わった後のファイルの中身（改行は /）
		msg        string // メッセージの行が含む文
	}{
		{"w|q", "*b.txt d.txt", a, b, d, ""},
		{"w|bd", "*b.txt d.txt", a, b, d, ""},
		{"wa|q", "*b.txt d.txt", a, b, d, ""},
		{"w|b d.txt|q", "*a.txt b.txt", a, b, d, ""},
		{"b d.txt|q", "*a.txt+ b.txt", "aaa/bbb/ccc/", b, d, ""},
		{"w|e", "*a.txt b.txt d.txt", a, b, d, ""},
		{"e!|q", "*b.txt d.txt", "aaa/bbb/ccc/", b, d, ""},
		{"w a.txt|q", "*b.txt d.txt", a, b, d, ""},
		{"w c.txt|q", "*a.txt+ b.txt d.txt", "aaa/bbb/ccc/", b, d, "E37"},
		{"w|s/NEW/X/", "*a.txt+ b.txt d.txt", a, b, d, "書き込みました"},
		{"w|2d|q", "*a.txt+ b.txt d.txt", a, b, d, "E37"},
		{"s/NEW/X/|w", "*a.txt b.txt d.txt", "X/bbb/ccc/", b, d, "書き込みました"},
		{"g/bbb/d|w", "*a.txt+ b.txt d.txt", "aaa/bbb/ccc/", b, d, "E319"},
		{"w|foo|q", "*a.txt b.txt d.txt", a, b, d, "E492"},
		{"w|s/zzz/x/|q", "*a.txt b.txt d.txt", a, b, d, "E486"},
		{"q|w", "*a.txt+ b.txt d.txt", "aaa/bbb/ccc/", b, d, "E37"},
		{"b d.txt|1d|w", "a.txt+ b.txt *d.txt", "aaa/bbb/ccc/", b, "d2/", "書き込みました"},
		{"w|q|q", "*d.txt", a, b, d, ""},
		{"w|q|1d|w", "*b.txt d.txt", a, "bbb/", d, "書き込みました"},
		{"w|tab.new|q", "*a.txt b.txt d.txt", a, b, d, ""},
		{"q!|w", "*b.txt d.txt", "aaa/bbb/ccc/", b, d, "b.txt\" を書き込みました"},
		{"q!|q!", "*d.txt", "aaa/bbb/ccc/", b, d, ""},
		{"tab.new|w", "a.txt+ * b.txt d.txt", "aaa/bbb/ccc/", b, d, "E32"},
		{"w|x", "*b.txt d.txt", a, b, d, ""},
		{"w|qa|w", "終了", a, b, d, ""},
		{"bd b.txt|bd d.txt|q!|w", "終了", "aaa/bbb/ccc/", b, d, ""},
		{"w|3,1d", "*a.txt b.txt d.txt", a, b, d, ""},
	} {
		for _, how := range []string{"キー", "キーマップ", "マクロ"} {
			t.Run(how+" :"+tt.line, func(t *testing.T) {
				dir := writeFiles(t, map[string]string{"z.txt": "", "a.txt": "aaa\nbbb\nccc\n", "b.txt": "b2\nbbb\n", "d.txt": "d1\nd2\n"})
				cfg := Config{WorkDir: dir, CheckInterval: -1, Keymap: normalKeys("Q", ":"+tt.line+"<CR>")}
				h := start(t, cfg, filepath.Join(dir, "z.txt"))
				p := h.attachHandover(dir, filepath.Join(dir, "a.txt"), filepath.Join(dir, "b.txt"), filepath.Join(dir, "d.txt"))
				p.keys("ccNEW<Esc>")
				switch how {
				case "キー":
					p.keys(":" + tt.line + "<CR>")
				case "キーマップ":
					p.keys("Q")
				case "マクロ":
					h.settle()
					h.setMacro(":" + tt.line + "\r")
					p.keys("@a")
				}
				h.settle()
				if got := h.clientTabs(); got != tt.tabs {
					t.Errorf("タブ = %q, want %q", got, tt.tabs)
				}
				for name, want := range map[string]string{"a.txt": tt.a, "b.txt": tt.b, "d.txt": tt.d} {
					if got := strings.ReplaceAll(readFile(t, filepath.Join(dir, name)), "\n", "/"); got != want {
						t.Errorf("%s = %q, want %q", name, got, want)
					}
				}
				if tt.msg != "" {
					if got := h.clientMessage(2); !strings.Contains(got, tt.msg) {
						t.Errorf("message = %q, want %q", got, tt.msg)
					}
				}
			})
		}
	}
}

// "|" で区切った行の結果は、コマンドを 1 つずつ別の行で打ち、失敗したところで止めた結果と同じである。
// 無作為に作った行を、両方の打ち方と、マクロの再生で実行し、タブ、本文、カーソル、ファイルの中身を比べる。
//
// req: FR-08
func TestExLineMatchesSeparateLines(t *testing.T) {
	cmds := []string{
		"w", "w", "wa", "w c.txt", "w! b.txt", "q", "q!", "bd", "bd!", "bd b.txt", "x", "wq", "e", "e!", "e c.txt", "tab.new", "qa",
		"b a.txt", "b b.txt", "b z.txt", "bn", "bp", "1d", "$d", "s/^/X/", "%s/b/Y/g", "s/none/x/", "2", "tabm 0", "popup", "readonly", "ls", "foo",
	}
	lines, seed := 60, uint64(1288)
	if v := os.Getenv("EXLINE_LINES"); v != "" { // 数を増やして試すとき
		lines, _ = strconv.Atoi(v)
		seed = uint64(time.Now().UnixNano())
	}
	t.Logf("seed = %d", seed)
	rnd := rand.New(rand.NewPCG(seed, 0))
	for range lines {
		line := make([]string, 2+rnd.IntN(4))
		for i := range line {
			line[i] = cmds[rnd.IntN(len(cmds))]
		}
		joined := strings.Join(line, "|")
		run := func(send func(h *harness, p *handoverPeer)) string {
			dir := writeFiles(t, map[string]string{"z.txt": "zzz\n", "a.txt": "aaa\nbbb\nccc\n", "b.txt": "b2\nbbb\n", "d.txt": "d1\nd2\n"})
			h := start(t, Config{WorkDir: dir, CheckInterval: -1}, filepath.Join(dir, "z.txt"))
			p := h.attachHandover(dir, filepath.Join(dir, "a.txt"), filepath.Join(dir, "b.txt"), filepath.Join(dir, "d.txt"))
			p.keys("ccNEW<Esc>")
			h.settle()
			send(h, p)
			h.settle()
			out := h.clientTabs()
			h.e.do(func() {
				if c := h.e.findClient(2); c != nil {
					cur := h.e.viewOf(c).cur
					out += fmt.Sprintf(" %q %v", cur.buf.Text(), cur.state.Cursor())
				}
				for _, bs := range h.e.bufs {
					out += fmt.Sprintf(" %s=%q", filepath.Base(bs.path), bs.buf.Text())
				}
			})
			for _, name := range []string{"a.txt", "b.txt", "c.txt", "d.txt", "z.txt"} {
				text, _ := os.ReadFile(filepath.Join(dir, name))
				out += fmt.Sprintf(" [%s] %q", name, text)
			}
			return out
		}
		want := run(func(h *harness, p *handoverPeer) {
			for _, c := range line {
				p.keys(":" + c + "<CR>")
				h.settle()
				stop := false
				h.e.do(func() {
					c := h.e.findClient(2)
					stop = c == nil || h.e.viewOf(c).message.Level == ui.MessageError
				})
				if stop {
					return
				}
			}
		})
		if got := run(func(_ *harness, p *handoverPeer) { p.keys(":" + joined + "<CR>") }); got != want {
			t.Errorf(":%s\n  1 行で打つ:     %s\n  別の行で打つ: %s", joined, got, want)
		}
		if got := run(func(h *harness, p *handoverPeer) { h.setMacro(":" + joined + "\r"); p.keys("@a") }); got != want {
			t.Errorf("マクロの :%s\n  1 行で打つ:     %s\n  別の行で打つ: %s", joined, got, want)
		}
	}
}

// 起動したときの名前の無い空のバッファで :e すると、同じ番号のまま State を作り直す。行の残りは、作り直した State で実行する。
//
// req: FR-08
func TestExLineReplacedBuffer(t *testing.T) {
	for _, macro := range []bool{false, true} {
		dir := writeFiles(t, map[string]string{"a.txt": "a1\na2\n"})
		h := start(t, Config{WorkDir: dir, CheckInterval: -1})
		line := ":e a.txt|1d|w"
		if macro {
			h.setMacro(line + "\rx")
			h.keys("@a")
		} else {
			h.keys(line + "<CR>x")
		}
		h.settle()
		if got := readFile(t, filepath.Join(dir, "a.txt")); got != "a2\n" {
			t.Errorf("マクロ = %v: a.txt = %q", macro, got)
		}
		if got := h.text(); got != "2" {
			t.Errorf("マクロ = %v: 本文 = %q", macro, got)
		}
	}
}

// 書き込むかの問いに y と答えたら、行の残り（逆順の範囲の問いと、右の書き出しを含む）も続ける。n なら続けない。マクロの再生でも同じである。
//
// req: FR-08
func TestExLineAfterWritePrompt(t *testing.T) {
	for _, tt := range []struct {
		keys, file, text string
	}{
		{"y", "new\n2\n3\n", "new\n2"},
		{"n", "外\n", "new\n2\n3"},
	} {
		for _, macro := range []bool{false, true} {
			dir := writeFiles(t, map[string]string{"z.txt": "", "a.txt": "1\n2\n3\n"})
			path := filepath.Join(dir, "a.txt")
			h := start(t, Config{WorkDir: dir, CheckInterval: -1}, path)
			h.keys("ccnew<Esc>")
			h.settle()
			writeExternal(t, path, "外\n")
			if macro {
				h.setMacro(":w|3d\r")
				h.keys("@a")
			} else {
				h.keys(":w|3d<CR>")
			}
			h.eventually("書き込むかの問い", func() bool { return h.e.confirming.prompt != nil })
			h.keys(tt.keys)
			h.settle()
			if got := readFile(t, path); got != tt.file {
				t.Errorf("答え %s、マクロ = %v: a.txt = %q, want %q", tt.keys, macro, got, tt.file)
			}
			if got := h.text(); got != tt.text {
				t.Errorf("答え %s、マクロ = %v: 本文 = %q, want %q", tt.keys, macro, got, tt.text)
			}
		}
	}
}

// 権限を上げた書き出しを待つ間にカーソルが別のタブへ移っても、行の残りは、行を打ったバッファで実行し、移った先のタブを閉じない。
//
// req: FR-79
func TestExLineAfterElevatedSave(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root は権限の不足にならない")
	}
	for _, macro := range []bool{false, true} {
		dir := writeFiles(t, map[string]string{"a.txt": "", "d.txt": "ddd\n", "ro/b.txt": "b1\nb2\n"})
		path, other := filepath.Join(dir, "ro", "b.txt"), filepath.Join(dir, "d.txt")
		setMode(t, path, 0o400)
		setMode(t, filepath.Dir(path), 0o500)
		t.Cleanup(func() { _ = os.Chmod(filepath.Dir(path), 0o700) }) //nolint:gosec // 一時ディレクトリを消せるように書き込みを戻すだけである
		h := start(t, Config{WorkDir: dir, CheckInterval: -1, ElevateCommand: []string{"/fake/doas"}}, "a.txt")
		p := h.attachHandover(dir, path, other)
		p.keys("ccnew<Esc>")
		if macro {
			h.settle()
			h.setMacro(":w|q\r")
			p.keys("@a")
		} else {
			p.keys(":w|q<CR>")
		}
		h.eventually("権限を上げる問い", func() bool { return h.e.confirming.prompt != nil })
		p.keys("y")
		j := p.job()
		h.e.do(func() { h.e.withView(h.e.findClient(2), func(session) { h.e.enter(h.e.findPath(other)) }) })
		setMode(t, filepath.Dir(path), 0o700)
		_ = os.Remove(path)
		if err := os.WriteFile(path, j.Commands[0].Input, 0o600); err != nil {
			t.Fatal(err)
		}
		p.reply(TerminalResult{ID: j.ID})
		h.eventually("b.txt のタブを閉じる", func() bool { return h.e.findPath(path) == nil })
		if got := h.clientTabs(); got != "*d.txt" {
			t.Errorf("マクロ = %v: タブ = %q, want d.txt だけ", macro, got)
		}
		if got := readFile(t, path); got != "new\nb2\n" {
			t.Errorf("マクロ = %v: b.txt = %q", macro, got)
		}
	}
}

// 整形を待つ間に編集が届いた :w|b a2.txt|q は、移った先の a2.txt を閉じ、編集の残る b.txt は閉じない。元へ戻ってからの :q は断る。
// カーソルのあるバッファが未保存の :wa|q は、編集も書き出してから閉じる。
//
// req: FR-08
func TestExLineKeepsEditOfLeftBuffer(t *testing.T) {
	for _, tt := range []struct{ line, tabs, msg, file string }{
		{":w|b a2.txt|q", "*b.txt+", "", "new\n"},
		{":w|b a2.txt|b b.txt|q", "*b.txt+ a2.txt", "E37: b.txt は書き込みの間に編集されたので閉じません", "new\n"},
		{":w|e c.txt|q", "*b.txt+ a2.txt", "", "new\n"},
		{":w|s/new/X/|q", "*b.txt+ a2.txt", "E37: 最後の変更が保存されていません", "new\n"},
		{":w|w|q", "*b.txt+ a2.txt", "E37: b.txt は書き込みの間に編集されたので閉じません", "new\n"},
		{":wa|q", "*a2.txt", "", "EXT\nnew\n"},
	} {
		dir := writeFiles(t, map[string]string{"a.txt": "aaa\n", "a2.txt": "aaa\n", "b.txt": "bbb\n"})
		h, b := startSaveEdit(t, "edit=b.txt", dir, false)
		b.keys("ccnew<Esc>" + tt.line + "<CR>")
		h.settle()
		reply, text := "applied=true err=<nil>", "EXT\nnew"
		if strings.Contains(tt.line, "s/new/X/") {
			reply, text = "applied=false err=<nil>", "X" // 行の編集が先に版を進めるので、拡張機能が編集し直す
		}
		if got := h.editReply(); got != reply {
			t.Errorf("%s: buffer/edit の応答 = %q, want %q", tt.line, got, reply)
		}
		if got := h.clientTabs(); got != tt.tabs {
			t.Errorf("%s: タブ = %q, want %q", tt.line, got, tt.tabs)
		}
		if got := readFile(t, filepath.Join(dir, "b.txt")); got != tt.file {
			t.Errorf("%s: b.txt = %q, want %q", tt.line, got, tt.file)
		}
		if strings.Contains(tt.tabs, "b.txt") {
			if got := h.bufferText("b.txt"); got != text {
				t.Errorf("%s: b.txt の本文 = %q, want %q", tt.line, got, text)
			}
		}
		if got := h.clientMessage(2); !strings.Contains(got, tt.msg) {
			t.Errorf("%s: message = %q, want %q", tt.line, got, tt.msg)
		}
	}
}

// :w の後に置いた拡張機能のコマンドは、書き出した後に呼ぶ。拡張機能の編集は、書き出した中身に入らない。
//
// req: FR-08, FR-11
func TestExLineExtCommandAfterWrite(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "abc\n"})
	h := start(t, Config{WorkDir: dir, CheckInterval: -1, Extensions: fakeSpecs(t)[:1]}, filepath.Join(dir, "a.txt"))
	h.runFake()
	h.keys("x:buffer.saveWithoutFormat|fake.upper<CR>")
	h.settle()
	if got := readFile(t, filepath.Join(dir, "a.txt")); got != "bc\n" {
		t.Errorf("a.txt = %q", got)
	}
	if got := h.text(); got != "BC" {
		t.Errorf("本文 = %q", got)
	}
}
