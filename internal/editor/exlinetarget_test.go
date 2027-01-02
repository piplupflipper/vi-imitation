package editor

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/command/ex"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// "|" で区切った行の続きを、動作の結果が返したバッファで実行し、待つ間に画面が替わったら実行しないことのテストである（#1294）。

// showClient2 は、client 2 のカーソルのあるタブが name になるように、client 1 で :b を打つ（別の client の操作で、client 2 のタブを替える）。
func (h *harness) showClient2(name string) {
	h.t.Helper()
	h.keys(":b " + name + "<CR>")
	h.eventually(name+" へ替わる", func() bool {
		return filepath.Base(h.e.viewOf(h.e.findClient(2)).cur.path) == name
	})
}

// slashed は、path の中身を、改行を / に替えて返す。
func slashed(t *testing.T, path string) string {
	t.Helper()
	return strings.ReplaceAll(readFile(t, path), "\n", "/")
}

// 権限を上げた書き出しを待つ間に、別の client が、行を打った client のタブを替えたら、行の残りを実行せずに知らせる。替えた先が、
// 行の :b や :e の移る先と同じでも止める。替わらないか、元へ戻っていれば続け、:b の右は、移った先のバッファで実行する。
// 行を打ったバッファを閉じるだけの :q は、替わっていても行う。
//
// client 1 のタブは z.txt、client 2 のタブは a.txt（書けない。1 行目を new に変えた）と d.txt である。
//
// req: FR-08, FR-79
func TestExLineTargetAfterElevatedSave(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root は権限の不足にならない")
	}
	const moved = "a.txt から画面が替わったので、残りを実行していません"
	for _, tt := range []struct {
		line   string
		during []string // 待つ間に、client 1 が順に client 2 に出させるタブ
		tabs   string
		a, d   string // 終わった後のファイルの中身（改行は /）
		msg    string
	}{
		{"w|b d.txt|1d|w", []string{"d.txt"}, "a.txt *d.txt", "new/a2/", "d1/d2/", moved + ": b d.txt|1d|w"},
		{"w|e d.txt|1d|w", []string{"d.txt"}, "a.txt *d.txt", "new/a2/", "d1/d2/", moved + ": e d.txt|1d|w"},
		{"wa|b d.txt|1d|w", []string{"d.txt"}, "a.txt *d.txt", "new/a2/", "d1/d2/", moved + ": b d.txt|1d|w"},
		{"w|b d.txt|q", []string{"d.txt"}, "a.txt *d.txt", "new/a2/", "d1/d2/", moved + ": b d.txt|q"},
		{"w|1d|w", []string{"d.txt"}, "a.txt *d.txt", "new/a2/", "d1/d2/", moved + ": 1d|w"},
		{"w|w|q", []string{"d.txt"}, "a.txt *d.txt", "new/a2/", "d1/d2/", moved + ": w|q"},
		{"w|qa", []string{"d.txt"}, "a.txt *d.txt", "new/a2/", "d1/d2/", moved + ": qa"},
		{"w|q foo", []string{"d.txt"}, "a.txt *d.txt", "new/a2/", "d1/d2/", ""},

		{"w|q!|1d|w", []string{"d.txt"}, "*d.txt", "new/a2/", "d1/d2/", "a.txt を閉じたので、残りを実行していません: 1d|w"},
		{"wq", []string{"d.txt"}, "*d.txt", "new/a2/", "d1/d2/", ""},
		{"w|b d.txt|1d|w", nil, "a.txt *d.txt", "new/a2/", "d2/", ""},
		{"w|b d.txt|1d|w", []string{"d.txt", "a.txt"}, "a.txt *d.txt", "new/a2/", "d2/", ""},
		{"w|1d|w", []string{"d.txt", "a.txt"}, "*a.txt d.txt", "a2/", "d1/d2/", ""},
	} {
		for _, macro := range []bool{false, true} {
			name := "キー :" + tt.line + " " + strings.Join(tt.during, ",")
			if macro {
				name = "マクロ :" + tt.line + " " + strings.Join(tt.during, ",")
			}
			t.Run(name, func(t *testing.T) {
				dir := writeFiles(t, map[string]string{"z.txt": "z\n", "d.txt": "d1\nd2\n", "ro/a.txt": "a1\na2\n"})
				path, other := filepath.Join(dir, "ro", "a.txt"), filepath.Join(dir, "d.txt")
				lockFile(t, path)
				h := start(t, Config{WorkDir: dir, CheckInterval: -1, ElevateCommand: []string{"/fake/doas"}}, filepath.Join(dir, "z.txt"))
				p := h.attachStop(dir, path, other)
				p.keys("ccnew<Esc>")
				h.settle()
				if macro {
					h.setMacro(":" + tt.line + "\r")
					p.keys("@a")
				} else {
					p.keys(":" + tt.line + "<CR>")
				}
				h.eventually("権限を上げる問い", func() bool { return h.e.confirming.prompt != nil })
				p.keys("y")
				j := p.job()
				for _, name := range tt.during {
					h.showClient2(name)
				}
				p.finishJob(j, path)
				h.settle()
				if got := h.clientTabs(); got != tt.tabs {
					t.Errorf("タブ = %q, want %q", got, tt.tabs)
				}
				if a, d := slashed(t, path), slashed(t, other); a != tt.a || d != tt.d {
					t.Errorf("a.txt = %q, d.txt = %q, want %q, %q", a, d, tt.a, tt.d)
				}
				if tt.msg != "" {
					h.checkNotice(tt.msg)
				} else if got := h.clientMessage(2); strings.Contains(got, "残りを実行していません") {
					t.Errorf("message = %q", got)
				}
			})
		}
	}
}

// 動作の結果は、カーソルのあるバッファが動作の前後で替わらなくても、移った先を返す。行を打ったバッファ a.txt から d.txt へ移る動作を、
// カーソルが既に d.txt にあるときに行っても、続きのバッファは d.txt である。カーソルの無い a.txt を閉じる動作は、移った先を返さない。
//
// req: FR-08
func TestOutcomeNext(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "a\n", "d.txt": "d\n"})
	a, d := filepath.Join(dir, "a.txt"), filepath.Join(dir, "d.txt")
	h := start(t, Config{WorkDir: dir, CheckInterval: -1}, a, d)
	h.e.do(func() {
		from, to := h.e.findPath(a), h.e.findPath(d)
		h.e.enter(to)
		for _, tt := range []struct {
			act  ex.Action
			next *bufferState
		}{
			{ex.Action{Kind: ex.ActionBuffer, Buffer: ex.BufferGo, Text: "d.txt"}, to},
			{ex.Action{Kind: ex.ActionEdit, File: d}, to},
			{ex.Action{Kind: ex.ActionWrite}, nil},
			{ex.Action{Kind: ex.ActionQuit}, nil},
		} {
			out, err := h.e.doAction(from.view, tt.act)
			if err != nil || out.next.bufferOrNil() != tt.next {
				t.Errorf("%+v: next = %v, err = %v, want %v", tt.act, out.next, err, tt.next)
			}
		}
		if h.cur().bufferState != to || h.e.findPath(a) != nil {
			t.Error("a.txt だけを閉じていない")
		}
	})
}

// 問いを待つ間に、待つだけの client が開いたファイルへタブが替わったら、答えた動作だけを行い、行の残りを実行せずに知らせる。
// 逆順の範囲の問いでは、答えが y でも、その行を実行しない。
//
// req: FR-08, FR-83
func TestExLineTargetAfterPrompt(t *testing.T) {
	for _, tt := range []struct{ line, file, text, msg string }{
		{"w|1d|w", "new/a2/", "new\na2", "a.txt から画面が替わったので、残りを実行していません: 1d|w"},
		{"w|b d.txt|1d|w", "new/a2/", "new\na2", "a.txt から画面が替わったので、残りを実行していません: b d.txt|1d|w"},
		{"2,1d|w!", "外/", "new\na2", "a.txt から画面が替わったので、実行していません: 2,1d|w!"},
	} {
		t.Run(tt.line, func(t *testing.T) {
			dir := writeFiles(t, map[string]string{"z.txt": "z\n", "a.txt": "a1\na2\n", "d.txt": "d1\nd2\n"})
			path, other := filepath.Join(dir, "a.txt"), filepath.Join(dir, "d.txt")
			h := start(t, Config{WorkDir: dir, CheckInterval: -1}, filepath.Join(dir, "z.txt"))
			p := h.attachStop(dir, path)
			p.keys("ccnew<Esc>")
			h.settle()
			writeExternal(t, path, "外\n")
			p.keys(":" + tt.line + "<CR>")
			h.eventually("問い", func() bool { return h.e.asking() })
			if _, err := h.e.Wait(context.Background(), WaitInfo{Files: []string{other}, Parent: 2}); err != nil {
				t.Fatal(err)
			}
			p.keys("y")
			h.settle()
			if got := h.clientTabs(); !strings.HasSuffix(got, " *d.txt") {
				t.Errorf("タブ = %q", got)
			}
			if got := h.bufferText("a.txt"); got != tt.text {
				t.Errorf("a.txt の本文 = %q, want %q", got, tt.text)
			}
			if a, d := slashed(t, path), slashed(t, other); a != tt.file || d != "d1/d2/" {
				t.Errorf("a.txt = %q, d.txt = %q, want %q", a, d, tt.file)
			}
			h.checkNotice(tt.msg)
		})
	}
}

// 行を打った名前の無い空のバッファが、待つ間に別のファイルに使い直されたら、番号が同じでも、行の残りをそのファイルで実行しない。
//
// req: FR-08, FR-79
func TestExLineTargetReusedBuffer(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root は権限の不足にならない")
	}
	for _, rest := range []string{"1d|w", "q"} {
		dir := writeFiles(t, map[string]string{"z.txt": "z\n", "d.txt": "d1\nd2\n", "ro/a.txt": "a1\n"})
		path, other := filepath.Join(dir, "ro", "a.txt"), filepath.Join(dir, "d.txt")
		lockFile(t, path)
		h := start(t, Config{WorkDir: dir, CheckInterval: -1, ElevateCommand: []string{"/fake/doas"}}, filepath.Join(dir, "z.txt"))
		p := h.attachStop(dir)
		p.keys(":e ro/a.txt<CR>")
		h.settle()
		p.keys("ccnew<Esc>:tab.new<CR>:wa|" + rest + "<CR>")
		h.eventually("権限を上げる問い", func() bool { return h.e.confirming.prompt != nil })
		p.keys("y")
		j := p.job()
		h.e.do(func() {
			h.e.withView(h.e.findClient(2), func(session) {
				if _, err := h.e.openFile(other, true); err != nil {
					t.Error(err)
				}
			})
		})
		p.finishJob(j, path)
		h.settle()
		if got := h.clientTabs(); got != "a.txt *d.txt" {
			t.Errorf("%s: タブ = %q", rest, got)
		}
		if got := slashed(t, other); got != "d1/d2/" {
			t.Errorf("%s: d.txt = %q", rest, got)
		}
		h.checkNotice("[No Name] から画面が替わったので、残りを実行していません: " + rest)
	}
}

// 権限を上げた書き出しの間に、フォーカスを取るポップアップが開いたら、行の残りを実行せずに知らせる。
// ポップアップの中で打った :e の右は、開いたタブで実行する。:tabmove の右は、ポップアップを閉じた後の、下のタブで実行する。
//
// req: FR-08, FR-68, FR-79
func TestExLineTargetPopup(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root は権限の不足にならない")
	}
	dir := writeFiles(t, map[string]string{"z.txt": "z\n", "b.txt": "b1\n", "d.txt": "d1\nd2\n", "ro/a.txt": "a1\na2\n"})
	path := filepath.Join(dir, "ro", "a.txt")
	lockFile(t, path)
	h := start(t, Config{WorkDir: dir, CheckInterval: -1, ElevateCommand: []string{"/fake/doas"}}, filepath.Join(dir, "z.txt"))
	p := h.attachStop(dir, path, filepath.Join(dir, "b.txt"))
	p.keys("ccnew<Esc>:w|1d|w<CR>")
	h.eventually("権限を上げる問い", func() bool { return h.e.confirming.prompt != nil })
	p.keys("y")
	j := p.job()
	h.e.do(func() {
		h.e.withView(h.e.findClient(2), func(session) {
			f := &floatContent{kind: floatText, bs: h.e.newView(h.e.newUnnamedBuffer("窓\n"), h.e.view, atFloat)}
			h.e.openFloat(&floatState{floatContent: f, title: "窓", center: true, focused: true})
		})
	})
	p.finishJob(j, path)
	h.settle()
	h.checkNotice("a.txt から画面が替わったので、残りを実行していません: 1d|w")
	if got := slashed(t, path); got != "new/a2/" {
		t.Errorf("a.txt = %q", got)
	}

	for _, macro := range []bool{false, true} {
		p.keys("<Esc>:b b.txt<CR>:popup<CR>")
		h.settle()
		if macro {
			h.setMacro(":tabm 0|s/b/X/\r")
			p.keys("@a")
		} else {
			p.keys(":e d.txt|1d|w<CR>")
		}
		h.settle()
		if got := slashed(t, filepath.Join(dir, "d.txt")); got != "d2/" {
			t.Errorf("マクロ = %v: d.txt = %q", macro, got)
		}
		if got := h.bufferText("b.txt"); got != "b1" {
			t.Errorf("マクロ = %v: b.txt の本文 = %q", macro, got)
		}
	}
}

// :w の書き出しの間に編集が入った :w|wa|q で、:wa がほかのバッファの問いを挟んでも、どちらも書けた後なら閉じる。
//
// req: FR-08, FR-79
func TestExLineSavedEditThenPrompt(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root は権限の不足にならない")
	}
	for _, other := range []string{"外での変更", "権限の不足"} {
		t.Run(other, func(t *testing.T) {
			dir := writeFiles(t, map[string]string{"z.txt": "z\n", "ro/a.txt": "aaa\n", "ro2/b.txt": "bbb\n"})
			path, second := filepath.Join(dir, "ro", "a.txt"), filepath.Join(dir, "ro2", "b.txt")
			lockFile(t, path)
			h := start(t, Config{
				WorkDir: dir, CheckInterval: -1, Extensions: fakeSpecs(t)[:1], ElevateCommand: []string{"/fake/doas"},
			}, filepath.Join(dir, "z.txt"))
			h.runFake()
			p := h.attachStop(dir, path, second)
			p.keys("<Tab>ccnb<Esc><Tab>ccnew<Esc>")
			h.settle()
			if other == "権限の不足" {
				lockFile(t, second)
			} else {
				writeExternal(t, second, "外\n")
			}
			p.keys(":w|wa|q<CR>")
			h.eventually("権限を上げる問い", func() bool { return h.e.confirming.prompt != nil })
			p.keys("y")
			j := p.job()
			h.keys(":fake.write " + path + "<CR>")
			h.waitWrite()
			p.finishJob(j, path)
			h.eventually("b.txt の問い", func() bool { return h.e.confirming.prompt != nil })
			p.keys("y")
			if other == "権限の不足" {
				h.eventually("2 回目の頼み", func() bool { j2, _ := p.ho.lastJob(); return j2.ID != j.ID })
				j, _ = p.ho.lastJob()
				p.finishJob(j, second)
			}
			h.settle()
			if got := h.clientTabs(); got != "*b.txt" {
				t.Errorf("タブ = %q（message = %q）", got, h.clientMessage(2))
			}
			if a, b := slashed(t, path), slashed(t, second); a != "written a.txt/" || b != "nb/" {
				t.Errorf("a.txt = %q, b.txt = %q", a, b)
			}
		})
	}
}

// 権限を上げた書き出しが失敗したら、書き出しの間にバッファが閉じていても、書けなかったことを知らせる。残りは実行しない。
//
// req: FR-79
func TestExLineElevatedSaveFailsAfterClose(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root は権限の不足にならない")
	}
	for _, line := range []string{"w|1d|w", "w"} {
		dir := writeFiles(t, map[string]string{"z.txt": "z\n", "d.txt": "d1\nd2\n", "ro/a.txt": "a1\n"})
		path, other := filepath.Join(dir, "ro", "a.txt"), filepath.Join(dir, "d.txt")
		lockFile(t, path)
		h := start(t, Config{WorkDir: dir, CheckInterval: -1, ElevateCommand: []string{"/fake/doas"}}, filepath.Join(dir, "z.txt"))
		p := h.attachStop(dir, path, other)
		p.keys("ccnew<Esc>:" + line + "<CR>")
		h.eventually("権限を上げる問い", func() bool { return h.e.confirming.prompt != nil })
		p.keys("y")
		j := p.job()
		h.e.do(func() { h.e.closeBufferState(h.e.findPath(path)) })
		p.reply(TerminalResult{ID: j.ID, Status: 1})
		h.eventually("権限を上げた保存の終わり", func() bool { return h.e.shell == nil })
		h.settle()
		if got, want := h.clientMessage(2), "E212: "+path+" を書けません: /fake/doas が 1 を返しました"; got != want {
			t.Errorf(":%s: message = %q, want %q", line, got, want)
		}
		if a, d := slashed(t, path), slashed(t, other); a != "a1/" || d != "d1/d2/" {
			t.Errorf(":%s: a.txt = %q, d.txt = %q", line, a, d)
		}
	}
}

// 残りを実行しなかった知らせは、ファイルの名前が長くても、80 桁までに、場所と、残りを実行していないことを出す。名前は後ろを切って縮める。
//
// req: FR-08
func TestExLineNoticeLongName(t *testing.T) {
	long := strings.Repeat("長い名前_", 9) + "z.txt"
	dir := writeFiles(t, map[string]string{long: "z\n", "a.txt": "a1\na2\n"})
	h := start(t, Config{WorkDir: dir, CheckInterval: -1}, filepath.Join(dir, long))
	h.e.do(func() { h.clients()[0].info = ClientInfo{ID: 1, WorkDir: dir} })
	p := h.attachStop(dir, "a.txt")
	for _, suspended := range []bool{false, true} {
		where := "client 1 のタブなので、"
		if suspended {
			h.e.do(func() { h.e.findClient(1).suspendID = 1 })
			where = "client 1 のタブ（fg で戻れます）なので、"
		}
		p.keys(":b " + long + "|1d|w<CR>")
		h.settle()
		got := h.clientMessage(2)
		head, rest, ok := strings.Cut(got, "残りを実行していません")
		if !ok || rest != ": 1d|w" || !strings.HasPrefix(head, "長い") || !strings.HasSuffix(head, "… は "+where) {
			t.Errorf("message = %q", got)
		}
		if w := ui.StringWidth(head+"残りを実行していません", 8); w > 80 {
			t.Errorf("message %q の、残りを実行していないことまでの幅 = %d, want 80 以下", got, w)
		}
	}
	if got := h.bufferText("a.txt"); got != "a1\na2" {
		t.Errorf("a.txt の本文 = %q", got)
	}
}
