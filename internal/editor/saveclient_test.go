package editor

import (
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
		// 親のディレクトリをファイルに替えると、外での変更としては見つからず、書き出しだけが失敗する。
		if err := os.RemoveAll(s.dir); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(s.dir, nil, 0o600); err != nil {
			t.Fatal(err)
		}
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
		})
	}
}
