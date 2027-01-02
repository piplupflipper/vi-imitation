package editor

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/extmgr"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// 利用者のキーから始まらない知らせを、頼んだ client に出し、誤りと警告は操作中の client にも出すこと（#979）のテストである。
// どのテストも、client 2 で頼んだ後に client 1 でキーを打ち、client 1 を操作中の client にしてから、知らせを届かせる。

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

// waitMessages は、client 1 と client 2 のメッセージの行が、それぞれ first と second を含むまで待つ。
// 空の指定は、もう一方に文が出た時点で、その client のメッセージの行が空であることを表す。操作中の client が client 1 のままなことも確かめる。
func (p *noticePair) waitMessages(first, second string) {
	p.t.Helper()
	p.eventually(fmt.Sprintf("client 1 に %q、client 2 に %q", first, second), func() bool {
		return strings.Contains(p.e.viewOf(p.first).message.Text, first) && strings.Contains(p.e.viewOf(p.second).message.Text, second)
	})
	p.e.do(func() {
		if got := p.e.viewOf(p.first).message.Text; first == "" && got != "" {
			p.t.Errorf("client 1 の message = %q, want 空", got)
		}
		if got := p.e.viewOf(p.second).message.Text; second == "" && got != "" {
			p.t.Errorf("client 2 の message = %q, want 空", got)
		}
		if p.e.op != p.first || p.e.view != p.first {
			p.t.Error("操作中の client が替わった")
		}
	})
}

// clientMessage は、n 番目に繋いだ client（1 か 2）のメッセージの行の本文を返す。client 1 は番号を持たないので、番号で探す harness のものは使えない。
func (p *noticePair) clientMessage(n int) (s string) {
	c := p.first
	if n == 2 {
		c = p.second
	}
	p.e.do(func() { s = p.e.viewOf(c).message.Text })
	return s
}

// inHistory は、text を含むメッセージが、メッセージの履歴に何件あるかを返す。
func (p *noticePair) inHistory(text string) (n int) {
	p.e.do(func() { n = p.inHistoryInLoop(text) })
	return n
}

// inHistoryInLoop は、inHistory の、イベントループの上で呼ぶ形である。
func (p *noticePair) inHistoryInLoop(text string) int {
	return len(slices.DeleteFunc(slices.Clone(p.e.msgHistory), func(m ui.Message) bool { return !strings.Contains(m.Text, text) }))
}

// hiddenScenes は、メッセージの行に知らせを出せない場面である。enter で場面に入り、leave で抜ける。
var hiddenScenes = []struct{ name, enter, leave string }{
	{"一覧", ":ls<CR>", "<CR>"},
	{"コマンドライン", ":abc", "<Esc>"},
	{"検索", "/abc", "<Esc>"},
}

// inputState は、client 2 のメッセージの行、打っている途中の文字列、モード、ポップアップの有無を、1 つの文字列で返す。
func (p *noticePair) inputState() (s string) {
	p.e.do(func() {
		v := p.e.viewOf(p.second)
		st := v.cur.state
		s = fmt.Sprintf("%q %q %v float=%v", v.message.Text, st.CommandLine(), st.Mode(), v.float != nil)
	})
	return s
}

// checkHidden は、client 2 が場面 enter にいる間に、deliver が want を含む知らせを届かせても、client 2 の入力の途中のものが変わらず、
// 場面を抜けた後にも出ないことを確かめる。履歴には 1 件だけ残る。
// urgent なら、操作中の client 1 のメッセージの行に出て、場面を抜けた後も残る。そうでなければ、client 1 には出ない。
func (p *noticePair) checkHidden(enter, leave, want string, urgent bool, deliver func()) {
	p.t.Helper()
	p.b.keys(enter)
	p.settle()
	before := p.inputState()
	p.operateFirst()
	deliver()
	p.eventually(want, func() bool { return p.inHistoryInLoop(want) > 0 })
	if got := p.inputState(); got != before {
		p.t.Errorf("知らせの後の client 2 = %s, want %s", got, before)
	}
	check := func(when string) {
		p.t.Helper()
		if got := p.clientMessage(1); strings.Contains(got, want) != urgent || !urgent && got != "" {
			p.t.Errorf("%sの client 1 の message = %q（誤りか警告 = %v）", when, got, urgent)
		}
	}
	check("届いた後")
	p.b.keys(leave)
	p.settle()
	if got := p.clientMessage(2); got != "" {
		p.t.Errorf("%s の後の client 2 の message = %q", leave, got)
	}
	check("抜けた後")
	if n := p.inHistory(want); n != 1 {
		p.t.Errorf("履歴の %q = %d 件, want 1 件", want, n)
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
	s.eventually("取得の始まり", func() bool {
		return strings.Contains(s.e.viewOf(s.second).message.Text, "拡張機能を取得しています")
	})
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

// breakLock は、:ext sync の全体を失敗させる。内訳が無いので、ポップアップは出ない。
func (s *heldSync) breakLock() {
	s.t.Helper()
	if err := os.WriteFile(filepath.Join(filepath.Dir(s.conf), extmgr.LockFileName), []byte("{"), 0o600); err != nil {
		s.t.Fatal(err)
	}
}

const (
	// oneInstall は、git で止まる拡張機能を 1 つ並べた設定である。
	oneInstall = `{"extensions": {"install": [{"name": "x", "repo": "/nonexistent", "version": "v1"}]}}`
	// syncedNone は、何も並べていない設定の :ext sync の結果である。内訳のポップアップは出ない。
	syncedNone = "拡張機能: 追加 0、更新 0、削除 0、変更なし 0、失敗 0"
	// syncedFailed は、oneInstall の取得に失敗した :ext sync の結果である。内訳のポップアップが出る。
	syncedFailed = "拡張機能: 追加 0、更新 0、削除 0、変更なし 0、失敗 1"
	// syncBroken は、全体が失敗した :ext sync の結果の始まりである。
	syncBroken = "拡張機能の取得に失敗しました: "
)

// :ext sync の進み具合、件数、内訳のポップアップは、実行した client に出す。失敗は、操作中の client のメッセージの行にも出す。
// 実行した client が先に終わっていれば、どれも操作中の client に出す。
//
// req: FR-102
func TestExtSyncClient(t *testing.T) {
	t.Run("実行した client", func(t *testing.T) {
		s := startHeldSync(t)
		s.begin()
		s.operateFirst()
		s.readConfig(oneInstall)
		s.waitMessages("", "[1/1] x: 取得")
		s.failGit()
		s.waitMessages(syncedFailed, syncedFailed)
		s.e.do(func() {
			if f := s.e.viewOf(s.second).float; f == nil || !f.focused || !strings.Contains(f.bs.buf.Text(), "x: 失敗") {
				t.Error("実行した client に、内訳のポップアップを出さない")
			}
			if s.e.viewOf(s.first).float != nil {
				t.Error("操作中の client に、内訳のポップアップを出した")
			}
		})
		if n := s.inHistory(syncedFailed); n != 1 {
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
	t.Run("失敗の無い結果", func(t *testing.T) {
		s := startHeldSync(t)
		s.begin()
		s.operateFirst()
		s.readConfig("{}")
		s.waitMessages("", syncedNone)
	})
	t.Run("全体の失敗", func(t *testing.T) {
		s := startHeldSync(t)
		s.breakLock()
		s.begin()
		s.operateFirst()
		s.readConfig(oneInstall)
		s.waitMessages(syncBroken, syncBroken)
		if n := s.inHistory(syncBroken); n != 1 {
			t.Errorf("履歴の結果 = %d 件, want 1 件", n)
		}
	})
	t.Run("実行した client の終わり", func(t *testing.T) {
		s := startHeldSync(t)
		s.begin()
		s.b.term.closeInput()
		s.eventually("client 2 の終わり", func() bool { return len(s.clients()) == 1 })
		s.operateFirst()
		s.readConfig(oneInstall)
		s.eventually("進み具合", func() bool { return strings.Contains(s.messageInLoop().Text, "[1/1] x: 取得") })
		s.failGit()
		s.eventually("結果", func() bool { return strings.Contains(s.messageInLoop().Text, syncedFailed) && s.floatInLoop() != nil })
	})
}

// 実行した client が、一覧、コマンドライン、検索の途中なら、結果はそれを壊さない。失敗は操作中の client に出し、件数は履歴だけに残す。
//
// req: FR-102
func TestExtSyncClientHidden(t *testing.T) {
	for _, sc := range hiddenScenes {
		t.Run("全体の失敗/"+sc.name, func(t *testing.T) {
			s := startHeldSync(t)
			s.breakLock()
			s.begin()
			s.checkHidden(sc.enter, sc.leave, syncBroken, true, func() { s.readConfig(oneInstall) })
		})
		t.Run("内訳のある失敗/"+sc.name, func(t *testing.T) {
			s := startHeldSync(t)
			s.begin()
			s.checkHidden(sc.enter, sc.leave, syncedFailed, true, func() { s.readConfig(oneInstall); s.failGit() })
			if n := s.inHistory("x: 失敗: "); n != 1 {
				t.Errorf("履歴の内訳 = %d 件, want 1 件", n)
			}
			if n := s.inHistory("[1/1]"); n != 0 {
				t.Errorf("履歴の進み具合 = %d 件, want 残さない", n)
			}
		})
		t.Run("件数/"+sc.name, func(t *testing.T) {
			s := startHeldSync(t)
			s.begin()
			s.checkHidden(sc.enter, sc.leave, syncedNone, false, func() { s.readConfig("{}") })
		})
	}
	t.Run("失敗の無い内訳", func(t *testing.T) {
		s := startHeldSync(t)
		s.begin()
		s.checkHidden(":abc", "<Esc>", "拡張機能: 追加 1", false, func() {
			// 設定ファイルを読むところで止めたまま、入れたことにした結果を届かせる。
			s.e.do(func() {
				s.e.extSyncFinished(extSyncResult{outcomes: []extmgr.Outcome{{Name: "x", ID: "x", Action: extmgr.ActionInstalled}}})
			})
		})
		if n := s.inHistory("x: 入れた。本体を起動し直すと使える"); n != 1 {
			t.Errorf("履歴の内訳 = %d 件, want 1 件", n)
		}
		// 止めている本物の同期を進め、終わるまで待つ。待たないと、同期がファイルを作る間に、一時ディレクトリの片付けが走る。
		s.readConfig("{}")
		s.eventually("止めていた同期の終わり", func() bool { return strings.Contains(s.messageInLoop().Text, syncedNone) })
	})
}

// 実行した client がフォーカスのあるポップアップを出していれば、内訳のポップアップで置き換えず、内訳を履歴に残す。
//
// req: FR-102
func TestExtSyncClientKeepsPopup(t *testing.T) {
	s := startHeldSync(t)
	s.begin()
	var f *floatState
	s.e.do(func() { s.e.withView(s.second, func(e session) { f = e.openTextFloat("mine", "text", true) }) })
	s.operateFirst()
	s.readConfig(oneInstall)
	s.failGit()
	s.waitMessages(syncedFailed, syncedFailed)
	s.e.do(func() {
		if s.e.viewOf(s.second).float != f {
			t.Error("フォーカスのあるポップアップを置き換えた")
		}
	})
	if n := s.inHistory("x: 失敗: "); n != 1 {
		t.Errorf("履歴の内訳 = %d 件, want 1 件", n)
	}
}
