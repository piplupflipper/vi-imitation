package editor

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/extmgr"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// 利用者のキーから始まらない知らせを、操作中の client でなく、頼んだ client に出すこと（#979）のテストである。
// どのテストも、頼んだ後に別の client でキーを打ってから、知らせを届かせる。

// noticePair は、client を 2 つ繋いだエディタである。client 1 は a.txt、client 2 は b.txt のタブを持つ。
type noticePair struct {
	*harness
	dir string
	// first と second は、client 1 と client 2 である。
	first, second *clientView
	// b は、client 2 の端末である。
	b *peer
}

// startNoticePair は、cfg のエディタに client を 2 つ繋ぐ。cfg.WorkDir は、a.txt と b.txt のあるディレクトリに替える。
func startNoticePair(t *testing.T, cfg Config) *noticePair {
	t.Helper()
	dir := writeFiles(t, map[string]string{"a.txt": "aaa\n", "b.txt": "bbb\n"})
	cfg.WorkDir = dir
	p := &noticePair{harness: start(t, cfg, "a.txt"), dir: dir}
	p.b = p.attach(ClientInfo{ID: 2, Files: []string{filepath.Join(dir, "b.txt")}})
	p.e.do(func() { p.first, p.second = p.clients()[0], p.clients()[1] })
	return p
}

// operateFirst は、client 1 でキーを打ち、操作中の client にする。client 1 のメッセージの行は空になる。
func (p *noticePair) operateFirst() {
	p.t.Helper()
	p.keys("l")
	p.settle()
	p.e.do(func() {
		if p.e.op != p.first || p.e.viewOf(p.first).message.Text != "" {
			p.t.Errorf("client 1 を操作中にできない（message = %q）", p.e.viewOf(p.first).message.Text)
		}
	})
}

// waitNotice は、client c のメッセージの行が want を含むまで待ち、もう一方の client のメッセージの行とポップアップが空であることを確かめる。
// もう一方の client が終わっていれば、確かめない。
func (p *noticePair) waitNotice(c *clientView, want string) {
	p.t.Helper()
	other := p.first
	if c == p.first {
		other = p.second
	}
	p.eventually(want, func() bool { return strings.Contains(p.e.viewOf(c).message.Text, want) })
	p.e.do(func() {
		if v := p.e.viewOf(other); other.attached() && (v.message.Text != "" || v.float != nil) {
			p.t.Errorf("%q を頼んでいない client: message = %q, ポップアップ = %v", want, v.message.Text, v.float != nil)
		}
	})
}

// inHistory は、text を含むメッセージが、メッセージの履歴に何件あるかを返す。
func (p *noticePair) inHistory(text string) (n int) {
	p.e.do(func() {
		n = len(slices.DeleteFunc(slices.Clone(p.e.msgHistory), func(m ui.Message) bool { return !strings.Contains(m.Text, text) }))
	})
	return n
}

// hiddenScenes は、メッセージの行に知らせを出せない場面である。enter で場面に入り、leave で抜ける。
var hiddenScenes = []struct{ name, enter, leave string }{
	{"一覧", ":ls<CR>", "<CR>"},
	{"コマンドライン", ":abc", "<Esc>"},
	{"検索", "/abc", "<Esc>"},
}

// checkHeld は、want を含む知らせが、どの client の画面にもまだ出ていないことを確かめてから、client 2 で leave を打ち、
// client 2 の画面に出ること、履歴には 1 件だけあること、次のキーで消えることを確かめる。
func (p *noticePair) checkHeld(leave, want string) {
	p.t.Helper()
	head := string([]rune(want)[:min(len([]rune(want)), 12)]) // 長い知らせは、画面の幅で切れる
	p.e.do(func() {
		for i, term := range []*fakeTerm{p.term, p.b.term.fakeTerm} {
			// 内訳のポップアップを出していれば、その中に同じ文がある。
			if s := term.screen(); strings.Contains(s, head) && p.e.viewOf(p.clients()[i]).float == nil {
				p.t.Errorf("client %d の画面に、出せない間の %q が出た:\n%s", i+1, want, s)
			}
		}
	})
	p.b.keys(leave)
	p.settle()
	if got := p.clientMessage(2); !strings.Contains(got, want) {
		p.t.Fatalf("%s の後の client 2 の message = %q, want %q", leave, got, want)
	}
	p.eventually("client 2 の画面の "+want, func() bool { return strings.Contains(p.b.term.screen(), head) })
	p.e.do(func() {
		if got := p.e.viewOf(p.first).message.Text; got != "" {
			p.t.Errorf("client 1 の message = %q", got)
		}
	})
	if n := p.inHistory(want); n != 1 {
		p.t.Errorf("履歴の %q = %d 件, want 1 件", want, n)
	}
	p.b.keys("l")
	p.settle()
	if got := p.clientMessage(2); got != "" {
		p.t.Errorf("次のキーの後の client 2 の message = %q", got)
	}
}

// heldSync は、テストが合図するまで進まない :ext sync を、client 2 で実行できるエディタである。
type heldSync struct {
	*noticePair
	conf string
	git  *os.File
}

// startHeldSync は、設定ファイルと、git の代わりのスクリプトが読むファイルを FIFO にして、heldSync を作る。
func startHeldSync(t *testing.T) *heldSync {
	t.Helper()
	dir := t.TempDir()
	s := &heldSync{conf: filepath.Join(dir, "config.jsonc")}
	gate, script := filepath.Join(dir, "gate"), filepath.Join(dir, "git")
	for _, path := range []string{s.conf, gate} {
		if err := syscall.Mkfifo(path, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(script, fmt.Appendf(nil, "#!/bin/sh\nread x <'%s'\nexit 1\n", gate), 0o700); err != nil { //nolint:gosec // G306: 実行するスクリプト
		t.Fatal(err)
	}
	// O_RDWR なら、読み手がいなくても待たされない。
	var err error
	if s.git, err = os.OpenFile(gate, os.O_RDWR, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.git.Close() })
	s.noticePair = startNoticePair(t, Config{ExtManager: ExtManagerConfig{
		ConfigPath: s.conf, ExtensionDirs: []string{filepath.Join(dir, "extensions")}, Git: script, Env: extSyncEnv(t),
	}})
	return s
}

// begin は、client 2 で :ext sync を実行し、設定ファイルを読むところで止める。
func (s *heldSync) begin() {
	s.t.Helper()
	s.b.keys(":ext sync<CR>")
	s.waitNotice(s.second, "拡張機能を取得しています")
}

// readConfig は、:ext sync に、設定ファイルの中身として text を読ませる。
func (s *heldSync) readConfig(text string) {
	s.t.Helper()
	if err := os.WriteFile(s.conf, []byte(text), 0o600); err != nil {
		s.t.Fatal(err)
	}
}

// failGit は、止めている git を失敗で終わらせる。git を何度呼んでも足りるように、余分に合図する。
func (s *heldSync) failGit() {
	s.t.Helper()
	if _, err := s.git.WriteString(strings.Repeat("\n", 64)); err != nil {
		s.t.Fatal(err)
	}
}

const (
	// oneInstall は、git で止まる拡張機能を 1 つ並べた設定である。
	oneInstall = `{"extensions": {"install": [{"name": "x", "repo": "/nonexistent", "version": "v1"}]}}`
	// syncedNone は、何も並べていない設定の :ext sync の結果である。内訳のポップアップは出ない。
	syncedNone = "拡張機能: 追加 0、更新 0、削除 0、変更なし 0、失敗 0"
)

// :ext sync の進み具合と結果は、メッセージの行も内訳のポップアップも、実行した client に出す。
// その client が先に終わっていれば、操作中の client に出す。
//
// req: FR-102
func TestExtSyncClient(t *testing.T) {
	const failed = "拡張機能: 追加 0、更新 0、削除 0、変更なし 0、失敗 1"
	t.Run("実行した client", func(t *testing.T) {
		s := startHeldSync(t)
		s.begin()
		s.operateFirst()
		s.readConfig(oneInstall)
		s.waitNotice(s.second, "[1/1] x: 取得")
		s.failGit()
		s.waitNotice(s.second, failed)
		s.e.do(func() {
			if f := s.e.viewOf(s.second).float; f == nil || !f.focused || !strings.Contains(f.bs.buf.Text(), "x: 失敗") {
				t.Error("実行した client に、内訳のポップアップを出さない")
			}
			if s.e.op != s.first || s.e.view != s.first {
				t.Error("操作中の client が替わった")
			}
		})
		if n := s.inHistory(failed); n != 1 {
			t.Errorf("履歴の結果 = %d 件, want 1 件", n)
		}
		// 続けて打ったキーは、別の client に開いたポップアップに入らない。
		s.keys("x")
		s.settle()
		if got := s.bufferText("a.txt"); got != "aa" {
			t.Errorf("client 1 の x の後の a.txt = %q", got)
		}
		s.b.keys("<Esc>x")
		s.settle()
		if got := s.bufferText("b.txt"); got != "bb" {
			t.Errorf("client 2 でポップアップを閉じて x を打った後の b.txt = %q", got)
		}
	})
	t.Run("実行した client の終わり", func(t *testing.T) {
		s := startHeldSync(t)
		s.begin()
		s.b.term.closeInput()
		s.eventually("client 2 の終わり", func() bool { return len(s.clients()) == 1 })
		s.operateFirst()
		s.readConfig(oneInstall)
		s.waitNotice(s.first, "[1/1] x: 取得")
		s.failGit()
		s.waitNotice(s.first, failed)
		s.e.do(func() {
			if s.e.viewOf(s.first).float == nil {
				t.Error("内訳のポップアップを、どの client にも出さない")
			}
		})
	})
}

// 内訳の無い全体の失敗（ポップアップを開かない）が、実行した client の一覧かコマンドラインの間に届いたら、閉じた後にメッセージの行に出す。
//
// req: FR-102
func TestExtSyncClientFailedHeld(t *testing.T) {
	for _, sc := range hiddenScenes {
		t.Run(sc.name, func(t *testing.T) {
			s := startHeldSync(t)
			lock := filepath.Join(filepath.Dir(s.conf), extmgr.LockFileName)
			if err := os.WriteFile(lock, []byte("{"), 0o600); err != nil {
				t.Fatal(err)
			}
			s.begin()
			s.b.keys(sc.enter)
			s.settle()
			s.operateFirst()
			s.readConfig(oneInstall)
			s.eventually("結果", func() bool { return s.e.extManage.sync == nil })
			s.checkHeld(sc.leave, "拡張機能の取得に失敗しました: ")
		})
	}
}

// 実行した client が、結果の届いた時点で、hit-enter の問いで一覧を出しているか、コマンドラインを打っている途中なら、それを壊さない。
// 結果は、履歴に残し、一覧を閉じるかコマンドラインを抜けた後に出す。
//
// req: FR-102
func TestExtSyncClientBusy(t *testing.T) {
	t.Run("一覧", func(t *testing.T) {
		s := startHeldSync(t)
		s.begin()
		s.b.keys(":ls<CR>")
		s.settle()
		listing := s.clientMessage(2)
		if !strings.Contains(listing, "\n") {
			t.Fatalf(":ls = %q", listing)
		}
		s.operateFirst()
		s.readConfig(oneInstall)
		s.failGit()
		s.eventually("結果", func() bool { return s.e.extManage.sync == nil })
		if got := s.clientMessage(2); got != listing {
			t.Errorf("一覧が替わった: %q", got)
		}
		if n := s.inHistory("失敗 1"); n != 1 {
			t.Errorf("履歴の結果 = %d 件, want 1 件", n)
		}
		if n := s.inHistory("[1/1]"); n != 0 {
			t.Errorf("履歴の進み具合 = %d 件, want 残さない", n)
		}
		s.checkHeld("<Esc>", "失敗 1") // 内訳のポップアップと一覧を閉じる
	})
	t.Run("一覧。失敗の無い結果", func(t *testing.T) {
		s := startHeldSync(t)
		s.begin()
		s.b.keys(":ls<CR>")
		s.settle()
		listing := s.clientMessage(2)
		s.operateFirst()
		s.readConfig("{}")
		s.eventually("結果", func() bool { return s.e.extManage.sync == nil })
		if got := s.clientMessage(2); got != listing {
			t.Errorf("一覧が替わった: %q", got)
		}
		if n := s.inHistory(syncedNone); n != 1 {
			t.Errorf("履歴の結果 = %d 件, want 1 件", n)
		}
		s.checkHeld("<CR>", syncedNone)
	})
	t.Run("コマンドライン", func(t *testing.T) {
		s := startHeldSync(t)
		typing := func(when string) {
			t.Helper()
			s.e.do(func() {
				st := s.e.viewOf(s.second).cur.state
				if st.Mode() != command.ModeCommandLine || st.CommandLine() != "abc" {
					t.Errorf("%sの、打っている途中のコマンドライン: mode = %v, %q", when, st.Mode(), st.CommandLine())
				}
			})
		}
		s.begin()
		s.b.keys(":abc")
		s.settle()
		s.operateFirst()
		s.readConfig("{}")
		s.eventually("結果", func() bool { return s.e.extManage.sync == nil })
		typing("結果の後")
		s.checkHeld("<Esc>", syncedNone)

		s.begin()
		s.b.keys(":abc")
		s.settle()
		s.operateFirst()
		s.readConfig(oneInstall)
		s.failGit()
		s.waitNotice(s.second, "失敗 1")
		s.b.keys("<Esc>") // 内訳のポップアップを閉じる
		s.settle()
		typing("内訳のポップアップを閉じた後")
	})
}
