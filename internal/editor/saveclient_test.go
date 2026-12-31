package editor

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/exthost"
)

// heldSave は、テストが合図するまで進まない拡張機能の buffer/save を、client 2 で頼めるエディタである。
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

// release は、止めている fake.save に、buffer/save を送らせる。
func (s *heldSave) release() {
	s.t.Helper()
	if err := os.WriteFile(s.gate, []byte("go\n"), 0o600); err != nil {
		s.t.Fatal(err)
	}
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

// 拡張機能の buffer/save の誤りと、整形を省いた知らせは、操作中の client でなく、その拡張機能へ最後に問い合わせを始めた client に出す。
// その client が先に終わっていれば、操作中の client に出す（message/show と同じ）。
//
// req: FR-506
func TestBufferSaveNoticeClient(t *testing.T) {
	const refused = `警告: 読み込んだ後にファイル "b.txt" が変更されているので、拡張機能の保存を断りました`
	t.Run("外で変わったファイル", func(t *testing.T) {
		s := startHeldSave(t, Config{})
		s.b.keys("x")
		s.ask("")
		writeExternal(t, filepath.Join(s.dir, "b.txt"), "new\n")
		s.operateFirst()
		s.release()
		s.waitNotice(s.second, refused)
		s.waitShown("saved=false err=<nil>")
		s.waitNotice(s.second, refused) // 拡張機能の message/show は、本体の誤りを上書きしない
		s.e.do(func() {
			if s.e.op != s.first || s.e.view != s.first {
				t.Error("操作中の client が替わった")
			}
		})
		if n := s.inHistory(refused); n != 1 {
			t.Errorf("履歴の誤り = %d 件, want 1 件", n)
		}
		s.keys("l")
		s.settle()
		s.waitNotice(s.second, refused) // 誤りは、出した client の次のキーで消える。ほかの client のキーでは消えない
		s.b.keys("l")
		s.settle()
		if got := s.clientMessage(2); got != "" {
			t.Errorf("client 2 の次のキーの後の message = %q", got)
		}
	})
	t.Run("書けないファイル", func(t *testing.T) {
		s := startHeldSave(t, Config{})
		s.b.keys("x")
		s.ask("")
		s.breakDir()
		s.operateFirst()
		s.release()
		s.waitNotice(s.second, "E212: ")
	})
	t.Run("頼んだ client の終わり", func(t *testing.T) {
		s := startHeldSave(t, Config{})
		s.b.keys("x")
		s.ask("")
		writeExternal(t, filepath.Join(s.dir, "b.txt"), "new\n")
		s.b.term.closeInput() // 未保存の変更があるので、b.txt のバッファは残る
		s.eventually("client 2 の終わり", func() bool { return len(s.clients()) == 1 })
		s.operateFirst()
		s.release()
		s.waitNotice(s.first, refused)
	})
	t.Run("整形を省いた知らせ", func(t *testing.T) {
		specs, g := saveFormatterSpecs(t)
		s := startHeldSave(t, Config{Host: never, FileTypes: map[string]string{".txt": "provft"}}, specs[0])
		s.waitState("fmta", exthost.StateRunning)
		g.crash()
		s.waitState("fmta", exthost.StateRestartWait)
		s.ask("-hooks ")
		s.operateFirst()
		s.release()
		s.waitShown(skippedText(filepath.Join(s.dir, "b.txt")))
		s.waitShown("saved=true err=<nil>")
		s.waitNotice(s.second, "saved=true")
	})
	t.Run("保存の前の処理を待つ保存", func(t *testing.T) {
		s := startHeldSave(t, Config{})
		s.b.keys("ifmt<Esc>")
		s.ask("-hooks ") // fake の buffer/willSave は、fmt を FMT に替える
		s.operateFirst()
		s.release()
		s.waitNotice(s.second, "saved=true")
		if got := readFile(t, filepath.Join(s.dir, "b.txt")); got != "FMTbbb\n" {
			t.Errorf("b.txt = %q", got)
		}
	})
}

// 頼んだ client が hit-enter の問いで一覧を出していれば、保存の知らせは一覧を上書きせず、履歴に残る（message/show と同じ）。
func TestBufferSaveNoticeKeepsListing(t *testing.T) {
	for _, tt := range []struct {
		name, external, want string
	}{
		{"誤り", "new\n", "拡張機能の保存を断りました"},
		{"書き込み", "", "を書き込みました"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := startHeldSave(t, Config{})
			s.b.keys("x")
			s.ask("")
			if tt.external != "" {
				writeExternal(t, filepath.Join(s.dir, "b.txt"), tt.external)
			}
			s.b.keys(":ls<CR>")
			s.settle()
			listing := s.clientMessage(2)
			s.operateFirst()
			s.release()
			s.eventually("fake の知らせ", func() bool { return strings.HasPrefix(s.e.msgHistory[len(s.e.msgHistory)-1].Text, "saved=") })
			if got := s.clientMessage(2); got != listing || !strings.Contains(listing, "\n") {
				t.Errorf("一覧が替わった: %q, want %q", got, listing)
			}
			if n := s.inHistory(tt.want); n != 1 {
				t.Errorf("履歴の知らせ = %d 件, want 1 件", n)
			}
			s.checkHeld("<CR>", tt.want)
		})
	}
}

// 頼んだ client が一覧、コマンドライン、検索の間に届いた保存の誤りと知らせは、抜けた後に、その client のメッセージの行に出す。
func TestBufferSaveNoticeHeld(t *testing.T) {
	for _, kind := range []struct {
		name string
		// spoil は、保存を失敗させる。
		spoil func(t *testing.T, s *heldSave)
		want  string
	}{
		{"断った誤り", func(t *testing.T, s *heldSave) {
			t.Helper()
			writeExternal(t, filepath.Join(s.dir, "b.txt"), "new\n")
		}, `ファイル "b.txt" が変更されているので、拡張機能の保存を断りました (:w! で上書きします)`},
		{"書けないファイル", func(t *testing.T, s *heldSave) { t.Helper(); s.breakDir() }, "/b.txt を書けません"},
		{"書き込み", func(*testing.T, *heldSave) {}, `b.txt" を書き込みました`},
	} {
		for _, sc := range hiddenScenes {
			t.Run(kind.name+"/"+sc.name, func(t *testing.T) {
				s := startHeldSave(t, Config{})
				s.b.keys("x")
				s.ask("")
				kind.spoil(t, s)
				s.b.keys(sc.enter)
				s.settle()
				s.operateFirst()
				s.release()
				s.eventually("fake の知らせ", func() bool { return strings.HasPrefix(s.e.msgHistory[len(s.e.msgHistory)-1].Text, "saved=") })
				s.checkHeld(sc.leave, kind.want)
			})
		}
	}
}

// 画面に出さないバッファの、変えたファイルの一覧も、一覧とコマンドラインの間に届いたら、抜けた後に出す。
//
// req: FR-109
func TestBufferSaveOffscreenHeld(t *testing.T) {
	for _, sc := range hiddenScenes {
		t.Run(sc.name, func(t *testing.T) {
			s := startHeldSave(t, Config{})
			s.b.keys(":e c.txt<CR>ix<Esc>")
			s.ask("")
			s.e.do(func() {
				// 頼んだ後に、c.txt を画面に出さないバッファにする。
				s.e.withView(s.second, func() {
					bs := s.e.cur
					s.e.removeTab(bs)
					bs.offscreen = true
				})
			})
			s.b.keys(sc.enter)
			s.settle()
			s.operateFirst()
			s.release()
			s.waitShown("saved=true err=<nil>")
			s.checkHeld(sc.leave, "拡張機能 fake が 1 個のファイルを変えました: c.txt")
		})
	}
}

// 出せない間に、画面に出さないバッファを続けて保存したら、最後の 1 つの一覧に、ほかの件数を添える。一覧はどれも履歴に残る。
//
// req: FR-109
func TestBufferSaveOffscreenHeldTwice(t *testing.T) {
	s := startHeldSave(t, Config{})
	var gates []string
	for i, name := range []string{"c.txt", "d.txt"} {
		s.gate = filepath.Join(t.TempDir(), "gate")
		if err := syscall.Mkfifo(s.gate, 0o600); err != nil {
			t.Fatal(err)
		}
		gates = append(gates, s.gate)
		s.b.keys(":e " + name + "<CR>ix<Esc>")
		s.ask("")
		s.e.do(func() {
			s.e.withView(s.second, func() {
				bs := s.e.cur
				s.e.removeTab(bs)
				bs.offscreen = true
			})
		})
		if got := s.bufferText(name); got != "x" {
			t.Fatalf("%d 個目の %s = %q", i+1, name, got)
		}
	}
	s.b.keys(":abc")
	s.settle()
	s.operateFirst()
	for i, name := range []string{"c.txt", "d.txt"} {
		s.gate = gates[i]
		s.release()
		s.waitShown("拡張機能 fake が 1 個のファイルを変えました: " + name)
		// 保存の応答の後に fake が出す知らせは、コマンドラインを抜けた後に届くと、一覧を上書きする。届くまで待つ。
		s.eventually("fake の知らせ", func() bool {
			n := 0
			for _, m := range s.e.msgHistory {
				if m.Text == "saved=true err=<nil>" {
					n++
				}
			}
			return n == i+1
		})
	}
	s.b.keys("<Esc>")
	s.settle()
	if got, want := s.clientMessage(2), "拡張機能 fake が 1 個のファイルを変えました: d.txt（ほか 1 件。:messages）"; got != want {
		t.Errorf("message = %q, want %q", got, want)
	}
}

// 取っておいた保存の誤りは、出すまでの間に、そのバッファを書き終えたか閉じたら、済んだ誤りなので出さない。
// 書き終えたと言えないとき（別のバッファか別のファイルへ書いた、問いに n と答えた、読み直しただけ）は、出す。
func TestBufferSaveErrorSettled(t *testing.T) {
	const refused = "拡張機能の保存を断りました"
	for _, tt := range []struct {
		name string
		// before は、保存を頼んだ後に打つキー、enter は、誤りが届くまでに打つキー、leave は、届いた後に打つキーである。
		before, enter, leave string
		want                 string // client 2 のメッセージの行に含まれる文。空なら、メッセージが無い
		settled              bool
	}{
		{"書き込み", "", ":w!", "<CR>", `b.txt" を書き込みました`, true},
		{"問いに y", "", ":w", "<CR>y", `b.txt" を書き込みました`, true},
		{"閉じる", ":e c.txt<CR>:b b.txt<CR>", ":bd!", "<CR>", "", true},
		{"問いに n", "", ":w", "<CR>n", refused, false},
		{"別のファイルへの書き込み", "", ":w other.txt", "<CR>", refused, false},
		{"別のバッファの書き込み", ":e c.txt<CR>ix<Esc>", ":w", "<CR>", refused, false},
		{"同じ名前の別のバッファの書き込み", ":e sub/b.txt<CR>ix<Esc>", ":w", "<CR>", refused, false},
		{"読み直し", "", ":e!", "<CR>", refused, false},
		{"何もしない", "", ":abc", "<Esc>", refused, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := startHeldSave(t, Config{})
			s.b.keys("x")
			s.ask("")
			s.b.keys(tt.before + tt.enter)
			s.settle()
			writeExternal(t, filepath.Join(s.dir, "b.txt"), "new\n")
			s.operateFirst()
			s.release()
			s.waitShown("saved=false err=<nil>")
			s.b.keys(tt.leave)
			s.settle()
			if got := s.clientMessage(2); !strings.Contains(got, tt.want) || strings.Contains(got, refused) == tt.settled {
				t.Errorf("message = %q, want %q", got, tt.want)
			}
			if n := s.inHistory(refused); n != 1 {
				t.Errorf("履歴の誤り = %d 件, want 1 件", n)
			}
		})
	}
	t.Run("書けないファイルを書き終える", func(t *testing.T) {
		s := startHeldSave(t, Config{})
		s.b.keys("x")
		s.ask("")
		s.breakDir()
		s.b.keys(":w")
		s.settle()
		s.operateFirst()
		s.release()
		s.waitShown("saved=false err=<nil>")
		if err := os.Remove(s.dir); err != nil {
			t.Fatal(err)
		}
		s.b.keys("<CR>")
		s.settle()
		if got := s.clientMessage(2); strings.Contains(got, "E212") || !strings.Contains(got, "を書き込みました") {
			t.Errorf("message = %q", got)
		}
	})
}

// 保存の誤りを出した後に、別の client の -remote がこの client のタブを開いても、誤りは消えない。
func TestBufferSaveErrorKeptByRemote(t *testing.T) {
	s := startHeldSave(t, Config{})
	s.b.keys("x")
	s.ask("")
	writeExternal(t, filepath.Join(s.dir, "b.txt"), "new\n")
	s.operateFirst()
	s.release()
	s.waitShown("saved=false err=<nil>")
	if err := s.remoteTo(s.dir, 0, "b.txt"); !errors.Is(err, ErrHandedOver) {
		t.Fatalf("Attach = %v", err)
	}
	if got := s.clientMessage(2); !strings.Contains(got, "拡張機能の保存を断りました") {
		t.Errorf("message = %q", got)
	}
}

// 上書きの案内（:w!）は、断ったバッファが、誤りを出す client のカーソルのあるタブのときだけ付ける。
// そうでないときに案内のとおり :w! を打つと、カーソルのある別のバッファを書くためである。
//
// req: FR-08
func TestBufferSaveRefusedHint(t *testing.T) {
	const plain = `警告: 読み込んだ後にファイル "b.txt" が変更されているので、拡張機能の保存を断りました`
	const hint = " (:w! で上書きします)"
	change := func(t *testing.T, s *heldSave, name string) {
		t.Helper()
		writeExternal(t, filepath.Join(s.dir, name), "new\n")
	}
	check := func(t *testing.T, s *heldSave, c *clientView, want string) {
		t.Helper()
		s.waitNotice(c, "断りました")
		s.e.do(func() {
			if got := s.e.viewOf(c).message.Text; got != want {
				t.Errorf("message = %q, want %q", got, want)
			}
		})
	}
	t.Run("カーソルのあるタブ", func(t *testing.T) {
		s := startHeldSave(t, Config{})
		s.b.keys("x")
		s.ask("")
		change(t, s, "b.txt")
		s.operateFirst()
		s.release()
		check(t, s, s.second, plain+hint)
	})
	t.Run("同じ client のほかのタブ", func(t *testing.T) {
		s := startHeldSave(t, Config{})
		s.b.keys("x")
		s.ask("")
		change(t, s, "b.txt")
		s.b.keys(":e c.txt<CR>")
		s.settle()
		s.operateFirst()
		s.release()
		check(t, s, s.second, plain)
	})
	t.Run("別の client のタブ", func(t *testing.T) {
		// client 1 が a.txt の保存を頼んだ後に、client 2 が同じ拡張機能を呼ぶ。
		s := startHeldSave(t, Config{})
		s.keys("x:fake.save " + s.gate + "<CR>")
		s.settle()
		s.b.keys("x:fake.echo y<CR>")
		s.settle()
		s.b.keys("l")
		s.settle()
		change(t, s, "a.txt")
		change(t, s, "b.txt")
		s.operateFirst()
		s.release()
		check(t, s, s.second, strings.ReplaceAll(plain, "b.txt", "a.txt"))
	})
	t.Run("出すまでの間に移ったタブ", func(t *testing.T) {
		s := startHeldSave(t, Config{})
		s.b.keys("x")
		s.ask("")
		change(t, s, "b.txt")
		s.b.keys(":e c.txt")
		s.settle()
		s.operateFirst()
		s.release()
		s.waitShown("saved=false err=<nil>")
		s.b.keys("<CR>")
		s.settle()
		check(t, s, s.second, plain)
	})
	t.Run("後から作られたファイル", func(t *testing.T) {
		s := startHeldSave(t, Config{})
		s.b.keys(":e c.txt<CR>ix<Esc>")
		s.ask("")
		change(t, s, "c.txt")
		s.operateFirst()
		s.release()
		s.waitNotice(s.second, "E13: ファイルが存在します (! を付けると上書きします)")

		s.ask("")
		s.b.keys("<Tab>")
		s.settle()
		s.operateFirst()
		s.release()
		s.waitNotice(s.second, "E13: ファイルが存在します: c.txt")
	})
}
