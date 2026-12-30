package editor

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
)

// waitIdle は、送ったキーを処理し終え、外部のコマンド、再生、補完、ヘルプの一覧のどの待ちも終わるまで待つ。
func (h *harness) waitIdle() {
	h.t.Helper()
	h.eventually("キーと待ちの終わり", func() bool {
		return h.e.forwarded.Load() == h.sent && h.e.keys.empty() && h.e.suspension() == nil && !h.e.replayPending()
	})
}

// keyState は、キーを処理した後の、利用者から見える状態である。
type keyState struct {
	text, cmdline, float, message string
	line, col                     int
	mode                          command.Mode
	question, pending             bool
}

func (h *harness) keyState() (s keyState) {
	h.e.do(func() {
		st := h.cur().state
		c := st.Cursor()
		s = keyState{
			text: h.cur().buf.Text(), message: h.messageInLoop().Text, line: c.Line, col: c.Byte,
			mode: st.Mode(), question: h.e.questionOpen(), pending: st.Pending() || h.e.remap.pendingKeys(),
		}
		if st.Mode() == command.ModeCommandLine {
			s.cmdline = st.CommandLine()
		}
		if f := h.floatInLoop(); f != nil {
			s.float = f.title
		}
	})
	return s
}

// 割り当て（Q）の後のキーが、Q で始まる長い割り当ての途中まで一致して外れたとき、残りのキーを受ける相手は、Q を実行した後の状態で決まる。
// 相手が変わりうる場面のどれでも、長い割り当てが無いときに続けて打った結果と同じになり、元の本文を編集しない。
//
// 場面は、キーを受ける相手を決める handleKeys（keyAllowed、popupHold）と handleKey の分岐から選んだ。
//
// req: FR-41
func TestKeymapPutBackScenes(t *testing.T) {
	const text = "one two\nthree\nfour\nfive\nsix\nseven"
	for _, tt := range []struct {
		name, rhs, rest string
		cfg             func(t *testing.T, cfg *Config)
		prepare         func(t *testing.T, h *harness, dir string)
		want            string // 終わった後に、カーソルのあるバッファの本文
	}{
		{name: "確認の問い", rhs: ":3,1d<CR>", rest: "dd", want: text},
		{name: "確認の問いに y", rhs: ":3,1d<CR>", rest: "yx", want: "ive\nsix\nseven"},
		{
			name: "本体の問い", rhs: ":w<CR>", rest: "nx", want: "ne two\nthree\nfour\nfive\nsix\nseven",
			cfg: func(_ *testing.T, cfg *Config) { cfg.CheckInterval = -1 },
			prepare: func(t *testing.T, h *harness, dir string) {
				h.keys("rZ")
				h.settle()
				writeExternal(t, filepath.Join(dir, "a.txt"), "outside\n")
			},
		},
		{name: "続けるためのキーの待ち", rhs: ":ls<CR>", rest: "<CR>x", want: "ne two\nthree\nfour\nfive\nsix\nseven"},
		{name: "レジスターの一覧", rhs: "yy:registers<CR>", rest: "jd<Esc>x", want: "ne two\nthree\nfour\nfive\nsix\nseven"},
		{name: "キーの一覧", rhs: ":keys g<CR>", rest: "jj", want: ""},
		{name: "ヘルプ", rhs: ":help dd<CR>", rest: "jqx", want: "ne two\nthree\nfour\nfive\nsix\nseven"},
		{name: "コマンドライン", rhs: ":", rest: "2d<CR>", want: "one two\nfour\nfive\nsix\nseven"},
		{name: "インサートモード", rhs: "i", rest: "dd<Esc>", want: "ddone two\nthree\nfour\nfive\nsix\nseven"},
		{name: "外部のコマンド", rhs: ":r !sleep 0.05; echo new<CR>", rest: "dd", want: text},
		{
			name: "再生中の拡張機能の結果の待ち", rhs: "@a", rest: "dd",
			cfg: func(t *testing.T, cfg *Config) { cfg.Extensions = fakeSpecs(t) },
			prepare: func(_ *testing.T, h *harness, _ string) {
				h.e.do(func() { h.cur().state.Registers().Set('a', command.Register{Text: "jdizjx"}) })
			},
			want: "one two\n\nfive\nsix\nseven",
		},
		{name: "コマンドラインの補完", rhs: ":e b.t<Tab>", rest: "<CR>dd", want: "b2"},
		{
			name: "ヘルプの一覧の窓の待ち", rhs: ":help<CR>", rest: "dd", want: "dd",
			cfg: func(t *testing.T, cfg *Config) { cfg.Extensions = helpFinderSpecs(t, helpFinderSlow) },
		},
		{name: "バッファの切り替え", rhs: ":buffer b.txt<CR>", rest: "dd", want: "b2"},
		{name: "タブを閉じる", rhs: ":q<CR>", rest: "dd", want: "b2"},
		{name: "起動の案内", rhs: ":intro<CR>", rest: "xxx", want: "e two\nthree\nfour\nfive\nsix\nseven"},
		{name: "失敗したコマンド", rhs: ":nosuch<CR>", rest: "dd", want: "three\nfour\nfive\nsix\nseven"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			run := func(keymap map[string]map[string]string) keyState {
				dir := writeFiles(t, map[string]string{"a.txt": text + "\n", "b.txt": "b1\nb2\n"})
				cfg := Config{WorkDir: dir, Keymap: keymap, KeyTimeout: time.Hour}
				if tt.cfg != nil {
					tt.cfg(t, &cfg)
				}
				h := start(t, cfg, "a.txt", "b.txt")
				h.keys(":buffer a.txt<CR>gg0")
				h.waitIdle()
				if tt.prepare != nil {
					tt.prepare(t, h, dir)
				}
				h.keysQueued("Q" + tt.rest)
				h.waitIdle()
				return h.keyState()
			}
			first := editcmd.KeysString(editcmd.MustParseKeys(tt.rest)[:1])
			want := run(normalKeys("Q", tt.rhs))
			got := run(normalKeys("Q", tt.rhs, "Q"+first+"<F9>", "x"))
			if got != want {
				t.Errorf("長い割り当てのあるときの Q%s = %+v\n無いとき = %+v", tt.rest, got, want)
			}
			if tt.want != "" && got.text != tt.want {
				t.Errorf("Q%s の後の本文 = %q, want %q（message %q）", tt.rest, got.text, tt.want, got.message)
			}
		})
	}
}

// 割り当ての途中のキーを溜めている間の貼り付けも、溜めたキーを実行した後の相手が受ける。確認の問いが出たら、貼り付けは捨てる。
//
// req: FR-41, FR-08
func TestKeymapPutBackPasteQuestion(t *testing.T) {
	const text = "one\ntwo\nthree\nfour"
	dir := writeFiles(t, map[string]string{"a.txt": text + "\n"})
	h := start(t, Config{WorkDir: dir, Keymap: normalKeys("Q", ":3,1d<CR>", "Qixx", "x"), KeyTimeout: time.Hour}, "a.txt")
	h.keys("Q")
	h.paste("Z")
	h.waitIdle()
	if s := h.keyState(); !s.question || s.text != text || s.mode != command.ModeNormal {
		t.Fatalf("Q と貼り付けの後 = %+v", s)
	}
	h.keys("y")
	h.waitIdle()
	if s := h.keyState(); s.question || s.text != "four" || s.mode != command.ModeNormal {
		t.Errorf("y の後 = %+v", s)
	}
}

// 溜めたキーが外部のコマンドを始めたら、貼り付けは、コマンドの出力と展開の残りの後に入れる。
//
// req: FR-41, FR-81
func TestKeymapPutBackPasteShell(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "one\ntwo\n"})
	h := start(t, Config{WorkDir: dir, Keymap: normalKeys("Q", ":r !sleep 0.05; echo new<CR>rN", "Qd<F9>", "x"), KeyTimeout: time.Hour}, "a.txt")
	h.keysQueued("Q")
	h.paste("Z")
	h.keys("$x")
	h.waitIdle()
	if got, want := h.text(), "one\nZNe\ntwo"; got != want {
		t.Errorf("Q、貼り付け、$x の後の本文 = %q, want %q", got, want)
	}
}

// キーの一覧の <CR> が別の割り当ての途中まで一致しても、選んだ行のキーを先に実行し、続けて打ったキーはその後に実行する。
// マクロの記録と再生でも同じである。
//
// req: FR-41, FR-90
func TestKeymapPutBackKeyList(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "one\ntwo\nthree\nfour\nfive\nsix\n"})
	h := start(t, Config{WorkDir: dir, Keymap: normalKeys("Qj", "dd", "<CR>z", "x"), KeyTimeout: time.Hour}, "a.txt")
	h.keysQueued("qaQ?<CR>jq")
	h.waitIdle()
	if s := h.keyState(); s.text != "two\nthree\nfour\nfive\nsix" || s.line != 1 {
		t.Fatalf("Q? の一覧の <CR>j の後 = %+v", s)
	}
	h.keys("gg@a")
	h.waitIdle()
	if s := h.keyState(); s.text != "three\nfour\nfive\nsix" || s.line != 1 {
		t.Errorf("@a の後 = %+v", s)
	}
}

// 列へ戻したキーは、1 回だけ打ったキーとして記録し、拡張機能の問いにも 1 回だけ渡す。
//
// req: FR-41, FR-05, FR-308
func TestKeymapPutBackOnce(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "abc\ndef\nghi\n"})
	h := start(t, Config{
		WorkDir: dir, Extensions: fakeSpecs(t), KeyTimeout: time.Hour,
		Keymap: normalKeys("Q", "x", "Qd<F9>", "x", "<CR>a<F9>", "x"),
	}, "a.txt")
	h.e.do(func() { h.e.extAsk.gapWindow = time.Minute })
	h.keys("qaQddq")
	h.waitIdle()
	var reg string
	h.e.do(func() { r, _ := h.cur().state.Registers().Get('a'); reg = r.Text })
	if s := h.keyState(); reg != "xdd" || s.text != "def\nghi" {
		t.Errorf("記録 = %q、本文 = %q", reg, s.text)
	}
	h.keys(":fake.popup asklist<CR>")
	h.eventually("問いを続ける一覧", func() bool { return h.floatInLoop() != nil && h.floatInLoop().ext == "fake" })
	h.keysQueued("<CR>a b<CR>")
	h.eventually("一覧の後の問いの答え", func() bool { return h.outputOf("seq") == "args value=\"a b\" cancelled=false err=<nil>\n" })
	h.settle()
	if got := h.bufferText("a.txt"); got != "def\nghi" {
		t.Errorf("一覧で選んだ後のキーで編集した: %q", got)
	}
}

// 列へ戻したキーは、<C-c> より前に打ったほかのキーと同じく、中断で捨てる。
//
// req: FR-41
func TestKeymapPutBackInterrupt(t *testing.T) {
	for name, rhs := range map[string]string{"再生": "999999999@a", "外部のコマンド": ":r !sleep 30<CR>"} {
		t.Run(name, func(t *testing.T) {
			dir := writeFiles(t, map[string]string{"a.txt": "abc\ndef\n"})
			h := start(t, Config{WorkDir: dir, Keymap: normalKeys("Q", rhs, "Qd<F9>", "x"), KeyTimeout: time.Hour}, "a.txt")
			h.e.do(func() { h.cur().state.Registers().Set('a', command.Register{Text: "lh"}) })
			h.keysQueued("Qdd")
			time.Sleep(50 * time.Millisecond) // 右辺の実行が始まるのを待つ。始まる前に届いても、結果は同じである
			h.keys("<C-c>")
			h.waitIdle()
			if s := h.keyState(); s.text != "abc\ndef" || s.pending {
				t.Errorf("Qdd<C-c> の後 = %+v", s)
			}
		})
	}
}

// 列へ戻したキーが、外部のコマンドが終わった後に別の割り当ての途中になったら、続くキーが来なくても、時間切れで確定させる。
//
// req: FR-41, FR-81
func TestKeymapPutBackTimeout(t *testing.T) {
	const text = "one\ntwo\nthree"
	dir := writeFiles(t, map[string]string{"a.txt": text + "\n"})
	h := start(t, Config{
		WorkDir: dir, KeyTimeout: 20 * time.Millisecond,
		Keymap: normalKeys("Q", ":r !sleep 0.1; echo new<CR>", "Qj<F9>", "x", "j", "dd", "jk", "x"),
	}, "a.txt")
	h.keysQueued("Qj")
	h.eventually("j の dd", func() bool { return h.e.shell == nil && len(h.cur().state.Registers().History()) > 0 })
	if got := h.text(); got != text {
		t.Errorf("Qj の後の本文 = %q, want %q（足した new を消す）", got, text)
	}
}

// 列へ戻したキーは、右辺で client が終わったら捨て、ほかの client のタブを編集しない。
//
// req: FR-41
func TestKeymapPutBackClientEnd(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "a1\na2\n", "b.txt": "b1\nb2\n"})
	h := start(t, Config{WorkDir: dir, Keymap: normalKeys("Q", ":q<CR>", "Qd<F9>", "x"), KeyTimeout: time.Hour}, "a.txt")
	b := h.attach(ClientInfo{ID: 2, Files: []string{filepath.Join(dir, "b.txt")}})
	b.keys("Qdd")
	h.eventually("B の終わり", func() bool { return len(h.clients()) == 1 && h.e.keys.empty() })
	h.keys("j")
	h.waitIdle()
	if s := h.keyState(); s.text != "a1\na2" || s.line != 1 || s.pending {
		t.Errorf("B の Qdd の後の A = %+v", s)
	}
}
