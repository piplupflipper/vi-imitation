package editor

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
)

// heldSave は、テストが合図するまで進まない拡張機能の buffer/save を頼めるエディタである。
type heldSave struct {
	*noticePair
	gate string
}

// startHeldSave は、拡張機能 fake を稼働中にした heldSave を作る。specs は、fake のほかに使う拡張機能である。
func startHeldSave(t *testing.T, cfg Config, specs ...exthost.Spec) *heldSave {
	t.Helper()
	cfg.CheckInterval = -1
	cfg.Extensions = slices.Concat(fakeSpecs(t)[:1], specs)
	s := &heldSave{noticePair: startNoticePair(t, cfg), gate: filepath.Join(t.TempDir(), "gate")}
	if err := syscall.Mkfifo(s.gate, 0o600); err != nil {
		t.Fatal(err)
	}
	s.runFake()
	return s
}

// ask は、client 2 のカーソルのあるバッファの保存を、fake.save に頼む。flags は、fake.save の引数の先頭に置く。
func (s *heldSave) ask(flags string) {
	s.t.Helper()
	s.b.keys(":fake.save " + flags + s.gate + "<CR>")
	s.settle()
}

// askFirst は、client 1 の a.txt の保存を頼んだ後に、client 2 で同じ拡張機能を呼ぶ。最後に問い合わせた client は client 2 になり、
// 保存するバッファは、操作中の client 1 のタブになる。
func (s *heldSave) askFirst() {
	s.t.Helper()
	s.keys("x:fake.save -quiet " + s.gate + "<CR>")
	s.settle()
	s.b.keys("x:fake.echo y<CR>")
	s.settle()
	s.waitShown(`args={"text":"y"}`)
	s.b.keys("l")
	s.settle()
}

// release は、止めている fake.save に、buffer/save を送らせる。
func (s *heldSave) release() {
	s.t.Helper()
	if err := os.WriteFile(s.gate, []byte("go\n"), 0o600); err != nil {
		s.t.Fatal(err)
	}
}

// change は、ファイル name を外から書き換える。
func (s *heldSave) change(name string) {
	s.t.Helper()
	writeExternal(s.t, filepath.Join(s.dir, name), "new\n")
}

// breakDir は、a.txt と b.txt の親のディレクトリをファイルに替える。外での変更としては見つからず、書き出しだけが失敗する。
func (s *heldSave) breakDir() {
	s.t.Helper()
	if err := os.RemoveAll(s.dir); err != nil {
		s.t.Fatal(err)
	}
	if err := os.WriteFile(s.dir, nil, 0o600); err != nil {
		s.t.Fatal(err)
	}
}

// refused は、外で変わったファイル name への保存を断った誤りの、案内の無い文である。
func refused(name string) string {
	return `警告: 読み込んだ後にファイル "` + name + `" が変更されているので、拡張機能の保存を断りました`
}

// overwriteHint は、保存を断った誤りに付ける、上書きの案内である。
const overwriteHint = " (:w! で上書きします)"

// 拡張機能の buffer/save の誤りと警告は、操作中の client と、その拡張機能へ最後に問い合わせを始めた client の両方に出す。
// 書き込んだ知らせと、整形を省いた知らせは、後者だけに出す。後者が終わっていれば、どれも操作中の client に出す。
//
// req: FR-506
func TestBufferSaveNoticeClient(t *testing.T) {
	t.Run("外で変わったファイル", func(t *testing.T) {
		s := startHeldSave(t, Config{})
		s.b.keys("x")
		s.ask("")
		s.change("b.txt")
		s.operateFirst()
		s.release()
		s.waitMessages(refused("b.txt"), refused("b.txt"))
		s.waitShown("saved=false err=<nil>")
		s.waitMessages(refused("b.txt"), refused("b.txt")) // 拡張機能の message/show は、本体の誤りを上書きしない
		if n := s.inHistory(refused("b.txt")); n != 1 {
			t.Errorf("履歴の誤り = %d 件, want 1 件", n)
		}
		s.keys("l")
		s.settle()
		s.waitMessages("", refused("b.txt")) // 誤りは、その client の次のキーで消える
	})
	t.Run("書けないファイル", func(t *testing.T) {
		s := startHeldSave(t, Config{})
		s.b.keys("x")
		s.ask("")
		s.breakDir()
		s.operateFirst()
		s.release()
		s.waitMessages("E212: ", "E212: ")
		if n := s.inHistory("E212: "); n != 1 {
			t.Errorf("履歴の誤り = %d 件, want 1 件", n)
		}
	})
	t.Run("保存の前の処理の失敗", func(t *testing.T) {
		const failed = "拡張機能 fake の保存の前の処理が失敗しました"
		s := startHeldSave(t, Config{})
		s.b.keys("iwillSaveFail<Esc>")
		s.ask("-hooks -quiet ")
		s.operateFirst()
		s.release()
		s.waitMessages(failed, failed)
		if n := s.inHistory(failed); n != 1 {
			t.Errorf("履歴の警告 = %d 件, want 1 件", n)
		}
	})
	t.Run("頼んだ client の終わり", func(t *testing.T) {
		s := startHeldSave(t, Config{})
		s.b.keys("x")
		s.ask("")
		s.change("b.txt")
		s.b.term.closeInput() // 未保存の変更があるので、b.txt のバッファは残る
		s.eventually("client 2 の終わり", func() bool { return len(s.clients()) == 1 })
		s.operateFirst()
		s.release()
		s.eventually("誤り", func() bool { return s.messageInLoop().Text == refused("b.txt") })
	})
	t.Run("書き込んだ知らせ", func(t *testing.T) {
		s := startHeldSave(t, Config{})
		s.b.keys("ifmt<Esc>")
		s.ask("-hooks -quiet ") // fake の buffer/willSave は、fmt を FMT に替える
		s.operateFirst()
		s.release()
		s.waitMessages("", `b.txt" を書き込みました`)
		if got := readFile(t, filepath.Join(s.dir, "b.txt")); got != "FMTbbb\n" {
			t.Errorf("b.txt = %q", got)
		}
	})
	t.Run("整形を省いた知らせ", func(t *testing.T) {
		specs, g := saveFormatterSpecs(t)
		s := startHeldSave(t, Config{Host: never, FileTypes: map[string]string{".txt": "provft"}}, specs[0])
		s.waitState("fmta", exthost.StateRunning)
		g.crash()
		s.waitState("fmta", exthost.StateRestartWait)
		s.ask("-hooks -quiet ")
		s.operateFirst()
		s.release()
		text := skippedText(filepath.Join(s.dir, "b.txt"))
		s.waitMessages("", text)
		if n := s.inHistory(text); n != 1 {
			t.Errorf("履歴の知らせ = %d 件, want 1 件", n)
		}
	})
}

// 頼んだ client が、一覧、コマンドライン、検索の途中なら、保存の知らせはそれを壊さない。
// 誤りは操作中の client に出し、書き込んだ知らせは履歴だけに残す。
func TestBufferSaveNoticeHidden(t *testing.T) {
	for _, kind := range []struct {
		name  string
		spoil func(s *heldSave) // 保存を失敗させる
		want  string
		bad   bool
	}{
		{"断った誤り", func(s *heldSave) { s.change("b.txt") }, refused("b.txt"), true},
		{"書けないファイル", (*heldSave).breakDir, "/b.txt を書けません", true},
		{"書き込み", func(*heldSave) {}, `b.txt" を書き込みました`, false},
	} {
		for _, sc := range hiddenScenes {
			t.Run(kind.name+"/"+sc.name, func(t *testing.T) {
				s := startHeldSave(t, Config{})
				s.b.keys("x")
				s.ask("-quiet ")
				kind.spoil(s)
				s.checkHidden(sc.enter, sc.leave, kind.want, kind.bad, s.release)
			})
		}
	}
}

// 頼んだ client が、外部のコマンドの終わりを待つ間に届いた誤りは、コマンドが終わった後も、操作中の client に残る。
func TestBufferSaveErrorDuringShell(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	s := startHeldSave(t, Config{})
	fifo := filepath.Join(t.TempDir(), "fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	s.b.keys("x")
	s.ask("-quiet ")
	s.change("b.txt")
	s.b.keys(":r !cat " + fifo + "<CR>")
	s.eventually("実行の始まり", func() bool { return s.e.shell != nil })
	s.operateFirst()
	s.release()
	s.waitMessages(refused("b.txt"), "外部のコマンドを実行しています")
	if err := os.WriteFile(fifo, []byte("out\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s.eventually("実行の終わり", func() bool { return s.e.shell == nil })
	if got := s.clientMessage(1); got != refused("b.txt") {
		t.Errorf("コマンドが終わった後の client 1 の message = %q", got)
	}
	if got := s.bufferText("b.txt"); got != "bb\nout" {
		t.Errorf("b.txt = %q", got)
	}
}

// 両方の client に出した誤りは、頼んだ client で、拡張機能の問い、message/show、別の知らせに替わっても、操作中の client に残る。
func TestBufferSaveErrorStays(t *testing.T) {
	stays := func(t *testing.T, s *heldSave) {
		t.Helper()
		if got := s.clientMessage(1); got != refused("b.txt") {
			t.Errorf("client 1 の message = %q, want %q", got, refused("b.txt"))
		}
	}
	begin := func(t *testing.T, flags string) *heldSave {
		t.Helper()
		s := startHeldSave(t, Config{})
		s.b.keys("x")
		s.ask(flags)
		s.change("b.txt")
		s.operateFirst()
		s.release()
		return s
	}
	t.Run("拡張機能の問い", func(t *testing.T) {
		s := begin(t, "-ask ")
		s.eventually("問い", func() bool { return s.e.activeChoice() != nil })
		stays(t, s)
		s.b.keys("1")
		s.waitShown("saved=false err=<nil>")
		stays(t, s)
		s.eventually("client 1 の画面の誤り", func() bool { return strings.Contains(s.term.screen(), "警告: 読み込んだ後に") })
	})
	t.Run("message/show と別の知らせ", func(t *testing.T) {
		s := begin(t, "-quiet ")
		s.waitMessages(refused("b.txt"), refused("b.txt"))
		s.e.do(func() {
			s.e.handleEvent(&exthost.MessageShow{Extension: "fake", Params: ext.MessageShowParams{Text: "作業中"}})
		})
		stays(t, s)
		s.b.keys("l")
		s.settle()
		s.e.do(func() {
			s.e.handleEvent(&exthost.MessageShow{Extension: "fake", Params: ext.MessageShowParams{Text: "作業中"}})
		})
		stays(t, s)
		if got := s.clientMessage(2); got != "作業中" {
			t.Errorf("client 2 の message = %q", got)
		}
	})
}

// noHintInHistory は、上書きの案内が履歴に残っていないことを確かめる。履歴は後から読むので、案内に従うと、そのときのカーソルのあるタブを書く。
func (s *heldSave) noHintInHistory() {
	s.t.Helper()
	for _, hint := range []string{overwriteHint, "! を付けると"} {
		if n := s.inHistory(hint); n != 0 {
			s.t.Errorf("案内 %q のある履歴 = %d 件", hint, n)
		}
	}
}

// 上書きの案内（:w!）は、操作中の client に出す誤りだけに、断ったバッファがその client のカーソルのあるタブのときだけ付ける。
// そうでないときに案内のとおり :w! を打つと、カーソルのある別のバッファを書くためである。
//
// req: FR-08
func TestBufferSaveRefusedHint(t *testing.T) {
	check := func(t *testing.T, s *heldSave, first, second string) {
		t.Helper()
		s.eventually("誤り", func() bool { return s.e.viewOf(s.first).message.Text != "" && s.e.viewOf(s.second).message.Text != "" })
		if got := s.clientMessage(1); got != first {
			t.Errorf("client 1 の message = %q, want %q", got, first)
		}
		if got := s.clientMessage(2); got != second {
			t.Errorf("client 2 の message = %q, want %q", got, second)
		}
		s.noHintInHistory()
	}
	t.Run("操作中の client のカーソルのあるタブ", func(t *testing.T) {
		s := startHeldSave(t, Config{})
		s.askFirst()
		s.change("a.txt")
		s.change("b.txt")
		s.operateFirst()
		s.release()
		check(t, s, refused("a.txt")+overwriteHint, refused("a.txt"))
		s.keys(":w!<CR>")
		s.settle()
		if a, b := readFile(t, filepath.Join(s.dir, "a.txt")), readFile(t, filepath.Join(s.dir, "b.txt")); a != "aa\n" || b != "new\n" {
			t.Errorf(":w! の後の a.txt = %q, b.txt = %q", a, b)
		}
	})
	t.Run("操作中の client のほかのタブ", func(t *testing.T) {
		s := startHeldSave(t, Config{})
		s.askFirst()
		s.change("a.txt")
		s.keys(":e c.txt<CR>")
		s.settle()
		s.operateFirst()
		s.release()
		check(t, s, refused("a.txt"), refused("a.txt"))
	})
	t.Run("頼んだ client のカーソルのあるタブ", func(t *testing.T) {
		s := startHeldSave(t, Config{})
		s.b.keys("x")
		s.ask("")
		s.change("b.txt")
		s.operateFirst()
		s.release()
		check(t, s, refused("b.txt"), refused("b.txt"))
	})
	t.Run("後から作られたファイル", func(t *testing.T) {
		s := startHeldSave(t, Config{})
		s.keys(":e c.txt<CR>i")
		s.keys("y<Esc>")
		s.askFirst()
		s.change("c.txt")
		s.operateFirst()
		s.release()
		check(t, s, "E13: ファイルが存在します (! を付けると上書きします)", "E13: ファイルが存在します: c.txt")
	})
	t.Run("後から作られた、ほかの client のファイル", func(t *testing.T) {
		s := startHeldSave(t, Config{})
		s.b.keys(":e c.txt<CR>ix<Esc>")
		s.ask("")
		s.change("c.txt")
		s.operateFirst()
		s.release()
		check(t, s, "E13: ファイルが存在します: c.txt", "E13: ファイルが存在します: c.txt")
	})
	t.Run("client が 1 つ", func(t *testing.T) {
		s := startHeldSave(t, Config{})
		s.b.term.closeInput()
		s.eventually("client 2 の終わり", func() bool { return len(s.clients()) == 1 })
		for _, tt := range []struct{ before, want string }{
			{"x", refused("a.txt") + overwriteHint},
			{":e c.txt<CR>", refused("a.txt")},
		} {
			s.keys(":b a.txt<CR>:fake.save -quiet " + s.gate + "<CR>")
			s.settle()
			s.change("a.txt")
			s.keys(tt.before + "l")
			s.settle()
			s.release()
			s.eventually(tt.want, func() bool { return s.messageInLoop().Text == tt.want })
		}
		if got := s.inHistory(refused("a.txt")); got != 2 {
			t.Errorf("履歴の誤り = %d 件, want 2 件", got)
		}
		s.noHintInHistory()
	})
}

// 案内を付けた誤りを出した後に、その client のキーによらずにカーソルのあるタブが替わったら、案内だけを外す。
// 残すと、案内のとおりに打った :w! が、替わった後のタブのファイルを上書きする。
//
// req: FR-08
func TestBufferSaveRefusedHintTabSwitched(t *testing.T) {
	s := startHeldSave(t, Config{})
	s.keys(":e c.txt<CR>:b a.txt<CR>")
	s.askFirst()
	s.change("a.txt")
	s.operateFirst()
	s.release()
	s.eventually("案内のある誤り", func() bool { return s.e.viewOf(s.first).message.Text == refused("a.txt")+overwriteHint })
	s.b.keys(":e c.txt<CR>") // client 1 のタブなので、client 1 のカーソルのあるタブを c.txt にする
	s.settle()
	s.eventually("案内の無い誤り", func() bool { return s.e.viewOf(s.first).message.Text == refused("a.txt") })
	s.e.do(func() {
		if got := filepath.Base(s.e.viewOf(s.first).cur.path); got != "c.txt" {
			t.Errorf("client 1 のカーソルのあるタブ = %s", got)
		}
	})
}
