package editor

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
)

// 頼んだ client に前から出ていた、ほかの警告と誤りを、後から届いた知らせで上書きしないこと（PR #1242 のレビュー）と、
// バッファの失敗を、そのバッファを書き終えたか読み直したときに替えることのテストである。

// extMessage は、client c で使っている拡張機能の message/show を届かせる。
func (p *noticePair) extMessage(c *clientView, level ext.MessageLevel, text string) {
	p.t.Helper()
	p.e.do(func() {
		if p.e.extClient == nil {
			p.e.extClient = map[string]*clientView{}
		}
		p.e.extClient["agent"] = c
		p.e.handleEvent(&exthost.MessageShow{Extension: "agent", Params: ext.MessageShowParams{Level: level, Text: text}})
	})
}

// 読み直した知らせは、頼んだ client に出ていた、期限を過ぎた問い合わせの結果を破棄した警告を上書きせず、履歴に残る。
//
// req: FR-08
func TestNoticeKeepsOtherWarning(t *testing.T) {
	const discarded = "結果を破棄しました"
	p := startNoticePair(t, Config{CheckInterval: -1, Extensions: fakeSpecs(t), SyncTimeout: durationPtr(0)})
	p.b.keys("dizl") // 応答を待たずに、カーソルを動かす
	p.settle()
	p.operateFirst()
	p.eventually("破棄の警告", func() bool { return strings.Contains(p.e.viewOf(p.second).message.Text, discarded) })
	rewriteB(p)
	p.checkFiles()
	p.waitMessages("", discarded)
	if n := p.inHistory("読み直しました"); n != 1 {
		t.Errorf("履歴の読み直した知らせ = %d 件, want 1 件", n)
	}
}

// 頼んだ client に出ていた拡張機能の誤りと警告は、ふつうの知らせでも、足して出す誤りと警告でも、上書きしない。
// 拡張機能のふつうの知らせは、上書きする。
//
// req: FR-08
func TestNoticeKeepsExtMessage(t *testing.T) {
	const text = "agent: テストが失敗しました"
	for _, tt := range []struct {
		name  string
		level ext.MessageLevel
		keeps bool
	}{
		{"誤り", ext.MessageError, true},
		{"警告", ext.MessageWarning, true},
		{"ふつうの知らせ", ext.MessageInfo, false},
	} {
		want := func(notice string) string {
			if tt.keeps {
				return text
			}
			return notice
		}
		t.Run(tt.name+"の後の読み直し", func(t *testing.T) {
			p := startNoticePair(t, Config{CheckInterval: -1})
			p.operateFirst()
			p.extMessage(p.second, tt.level, text)
			rewriteB(p)
			p.checkFiles()
			p.waitMessages("", want("読み直しました"))
		})
		t.Run(tt.name+"の後の、消えたファイルの警告", func(t *testing.T) {
			p := startNoticePair(t, Config{CheckInterval: -1})
			p.operateFirst()
			p.extMessage(p.second, tt.level, text)
			p.remove("b.txt")
			p.checkFiles()
			p.waitMessages("E211", want("E211"))
			if n := p.inHistory("E211"); n != 1 {
				t.Errorf("履歴の警告 = %d 件, want 1 件", n)
			}
		})
	}
}

// nextGate は、次に頼む保存を止める FIFO を作り、前の FIFO のパスを返す。
func (s *heldSave) nextGate() (prev string) {
	s.t.Helper()
	prev = s.gate
	s.gate = filepath.Join(s.t.TempDir(), "gate")
	if err := syscall.Mkfifo(s.gate, 0o600); err != nil {
		s.t.Fatal(err)
	}
	return prev
}

// failSave は、gate で止めた保存を、ファイルのディレクトリが無い間に進めて失敗させ、ディレクトリを戻す。
func (s *heldSave) failSave(gate string) {
	s.t.Helper()
	moved := s.dir + ".moved"
	if err := os.Rename(s.dir, moved); err != nil {
		s.t.Fatal(err)
	}
	if err := os.WriteFile(s.dir, nil, 0o600); err != nil {
		s.t.Fatal(err)
	}
	s.pass(gate)
	s.eventually("保存の失敗", func() bool { return s.inHistoryInLoop("を書けません") > 0 })
	if err := os.Remove(s.dir); err != nil {
		s.t.Fatal(err)
	}
	if err := os.Rename(moved, s.dir); err != nil {
		s.t.Fatal(err)
	}
}

// pass は、gate で止めた保存を進める。
func (s *heldSave) pass(gate string) {
	s.t.Helper()
	if err := os.WriteFile(gate, []byte("go\n"), 0o600); err != nil {
		s.t.Fatal(err)
	}
}

// saved は、名前が name のバッファを、変更の無い状態にするまで待つ。同じ名前のものは、パスの終わりで選ぶ。
func (s *heldSave) saved(name string) {
	s.t.Helper()
	s.eventually(name+" の保存", func() bool {
		bs := s.e.findPath(filepath.Join(s.dir, name))
		return bs != nil && !bs.buf.Modified()
	})
}

const (
	writtenB = `b.txt" を書き込みました`
	failedB  = "/b.txt を書けません"
)

// 保存に失敗した後に、拡張機能が同じバッファを書けたら、操作中の client の失敗は、書き込んだ知らせに替わる。
// client 1 の行だけを見る。知らせが操作中の client に出ていたときと、同じ結果になる。
func TestSaveRetriedFirst(t *testing.T) {
	first := func(t *testing.T, s *heldSave, want string) {
		t.Helper()
		if got := s.clientMessage(1); !strings.Contains(got, want) {
			t.Errorf("client 1 の message = %q, want %q", got, want)
		}
	}
	t.Run("書けないファイル", func(t *testing.T) {
		s := startHeldSave(t, Config{})
		s.b.keys("x")
		s.ask("-quiet ")
		gate := s.nextGate()
		s.ask("-quiet ")
		s.operateFirst()
		s.failSave(gate)
		first(t, s, failedB)
		s.release()
		s.saved("b.txt")
		first(t, s, writtenB)
	})
	t.Run("断った保存", func(t *testing.T) {
		s := startHeldSave(t, Config{})
		s.b.keys("x")
		s.ask("-quiet ")
		gate := s.nextGate()
		s.ask("-quiet ")
		s.operateFirst()
		s.change("b.txt")
		s.pass(gate)
		s.eventually("断った誤り", func() bool { return s.inHistoryInLoop(refused("b.txt")) == 1 })
		first(t, s, refused("b.txt"))
		s.remove("b.txt") // 消えたファイルへは、確かめずに書き出す
		s.release()
		s.saved("b.txt")
		first(t, s, writtenB)
	})
	t.Run("消えたファイルの警告の後の保存", func(t *testing.T) {
		s := startHeldSave(t, Config{})
		s.b.keys("x")
		s.ask("-quiet ")
		s.operateFirst()
		s.remove("b.txt")
		s.checkFiles()
		first(t, s, "E211")
		s.release()
		s.saved("b.txt")
		first(t, s, writtenB)
	})
	t.Run("消えたファイルの読み直し", func(t *testing.T) {
		p := startNoticePair(t, Config{CheckInterval: -1})
		p.operateFirst()
		p.remove("b.txt")
		p.checkFiles()
		if got := p.clientMessage(1); !strings.HasPrefix(got, "E211") {
			t.Fatalf("client 1 の message = %q", got)
		}
		rewriteB(p)
		p.checkFiles()
		if got, want := p.clientMessage(1), `"b.txt" は外で変更されたので読み直しました`; got != want {
			t.Errorf("client 1 の message = %q, want %q", got, want)
		}
	})
}

// 同じバッファを書き終えたか読み直したら、頼んだ client に足して出した失敗も替わる。替えた知らせは、履歴に残さない。
func TestSaveRetriedBoth(t *testing.T) {
	t.Run("拡張機能の保存", func(t *testing.T) {
		s := startHeldSave(t, Config{})
		s.b.keys("x")
		s.ask("-quiet ")
		gate := s.nextGate()
		s.ask("-quiet ")
		s.operateFirst()
		s.failSave(gate)
		s.waitMessages(failedB, failedB)
		s.release()
		s.waitMessages(writtenB, writtenB)
		if n := s.inHistory(writtenB); n != 0 {
			t.Errorf("履歴の書き込んだ知らせ = %d 件", n)
		}
	})
	t.Run("利用者の :w", func(t *testing.T) {
		s := startHeldSave(t, Config{})
		gate := s.gate
		s.askFirst()
		s.operateFirst()
		s.failSave(gate)
		s.waitMessages("/a.txt を書けません", "/a.txt を書けません")
		s.keys(":w<CR>")
		s.settle()
		s.waitMessages(`a.txt" を書き込みました`, `a.txt" を書き込みました`)
	})
	t.Run("読み直し", func(t *testing.T) {
		p := startNoticePair(t, Config{CheckInterval: -1})
		p.operateFirst()
		p.remove("b.txt")
		p.checkFiles()
		p.waitMessages("E211", "E211")
		rewriteB(p)
		p.checkFiles()
		p.waitMessages("読み直しました", "読み直しました")
		if n := p.inHistory("読み直しました"); n != 0 {
			t.Errorf("履歴の読み直した知らせ = %d 件", n)
		}
	})
	t.Run(":checktime が見つけた変更", func(t *testing.T) {
		p := startNoticePair(t, Config{CheckInterval: -1})
		p.b.keys("x")
		p.settle()
		p.operateFirst()
		p.remove("b.txt")
		p.checkFiles()
		p.waitMessages("E211", "E211")
		rewriteB(p)
		p.keys(":checktime<CR>")
		p.eventually("問い", func() bool { return p.e.confirming.prompt != nil })
		if got := p.clientMessage(2); !strings.HasPrefix(got, "W12") {
			t.Errorf("client 2 の message = %q, want W12", got)
		}
	})
}

// 画面に出さないバッファの保存をやり直して書けたら、頼んだ client には、変えたファイルの一覧が出る。
// 操作中の client の失敗は、知らせを操作中の client だけに出していたときと同じく、そのまま残る。
//
// req: FR-109
func TestSaveRetriedOffscreen(t *testing.T) {
	s := startHeldSave(t, Config{})
	s.b.keys(":e c.txt<CR>ix<Esc>")
	s.ask("-quiet ")
	gate := s.nextGate()
	s.ask("-quiet ")
	s.e.do(func() {
		// 頼んだ後に、c.txt を画面に出さないバッファにする。
		s.e.withView(s.second, func() {
			bs := s.e.cur
			s.e.removeTab(bs)
			bs.offscreen = true
		})
	})
	s.operateFirst()
	s.failSave(gate)
	s.release()
	s.waitMessages("/c.txt を書けません", "拡張機能 fake が 1 個のファイルを変えました: c.txt")
}

// 別のバッファを書き終えたか読み直したときと、利用者のキーの後に別の知らせが出ているときは、替えない。
func TestSaveRetriedOther(t *testing.T) {
	for _, name := range []string{"c.txt", "sub/b.txt"} {
		t.Run("別のバッファの保存/"+name, func(t *testing.T) {
			s := startHeldSave(t, Config{})
			s.b.keys("x")
			s.ask("-quiet ")
			gate := s.nextGate()
			s.b.keys(":e " + name + "<CR>ix<Esc>")
			s.ask("-quiet ")
			s.operateFirst()
			s.failSave(gate)
			s.waitMessages(failedB, failedB)
			s.release()
			s.saved(name)
			s.waitMessages(failedB, failedB)
			if n := s.inHistory("を書き込みました"); n != 1 {
				t.Errorf("履歴の書き込んだ知らせ = %d 件, want 1 件", n)
			}
		})
	}
	t.Run("別のバッファの読み直し", func(t *testing.T) {
		p := startNoticePair(t, Config{CheckInterval: -1})
		if err := os.WriteFile(filepath.Join(p.dir, "c.txt"), []byte("ccc\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		p.b.keys(":e c.txt<CR>")
		p.settle()
		p.operateFirst()
		p.remove("b.txt")
		p.checkFiles()
		writeExternal(t, filepath.Join(p.dir, "c.txt"), "new\n")
		p.checkFiles()
		p.waitMessages("E211", "E211")
		if n := p.inHistory(`"c.txt" は外で変更されたので読み直しました`); n != 1 {
			t.Errorf("履歴の読み直した知らせ = %d 件, want 1 件", n)
		}
	})
	t.Run("利用者のキーの後の別の誤り", func(t *testing.T) {
		s := startHeldSave(t, Config{})
		s.b.keys("x")
		s.ask("-quiet ")
		gate := s.nextGate()
		s.ask("-quiet ")
		s.operateFirst()
		s.failSave(gate)
		s.keys(":nosuch<CR>")
		s.settle()
		s.waitMessages("E492", failedB)
		s.release()
		s.saved("b.txt")
		s.waitMessages("E492", writtenB)
	})
	t.Run("利用者の :w の、同じ文の誤り", func(t *testing.T) {
		s := startHeldSave(t, Config{})
		s.keys("x:fake.save -quiet " + s.gate + "<CR>")
		s.settle()
		gate := s.nextGate()
		s.askFirst()
		s.operateFirst()
		s.failSave(gate)
		const failedA = "/a.txt を書けません"
		s.waitMessages(failedA, failedA)
		// 利用者が :w を打って、同じ文の誤りが出た状態にする。
		s.e.do(func() {
			text := s.messageInLoop().Text
			s.clearMessageTextInLoop()
			s.e.showError(errors.New(text))
		})
		s.release()
		s.saved("a.txt")
		s.waitMessages(failedA, `a.txt" を書き込みました`)
	})
}
