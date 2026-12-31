package editor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// notice は、client c に、利用者のキーから始まらない知らせを届かせる。
func (p *noticePair) notice(c *clientView, ms ...ui.Message) {
	p.t.Helper()
	p.e.do(func() {
		p.e.withView(c, func() {
			for _, m := range ms {
				p.e.showNotice(heldNotice{msg: m})
			}
		})
	})
}

var badNotice = ui.Message{Text: "E212: bad", Level: ui.MessageError}

// 一覧、コマンドライン、検索の間に届いた知らせは、抜けたキーの動作を変えずに、抜けた後のメッセージの行に、決まった順で出る。
// client 1 だけで打つので、client が 1 つのときも同じである。
func TestHeldNoticeOrder(t *testing.T) {
	bad, worse, info, written := badNotice, warnMessage("E211: worse"), infoMessage("読み直しました"), infoMessage("書き込みました")
	errorLines := ui.Message{Text: "E212: 1 行目\n2 行目\n", Level: ui.MessageError}
	for _, tt := range []struct {
		name, enter string
		held        []ui.Message
		leave, want string
		text        string // a.txt の本文。空なら aaa のまま
	}{
		{"一覧を <CR> で閉じる", ":ls<CR>", []ui.Message{bad}, "<CR>", "E212: bad", ""},
		{"一覧をほかのキーで閉じる", ":ls<CR>", []ui.Message{bad}, "x", "E212: bad", "aa"},
		{"コマンドラインの <Esc>", ":abc", []ui.Message{bad}, "<Esc>", "E212: bad", ""},
		{"ふつうの知らせだけ", ":abc", []ui.Message{written, info}, "<Esc>", "読み直しました（ほか 1 件。:messages）", ""},
		{"誤りを優先する", ":abc", []ui.Message{bad, written}, "<Esc>", "E212: bad（ほか 1 件。:messages）", ""},
		{"最後に届いた誤り", ":abc", []ui.Message{bad, worse, written}, "<Esc>", "E211: worse（ほか 2 件。:messages）", ""},
		{"同じ誤りがもう一度届く", ":abc", []ui.Message{bad, worse, bad}, "<Esc>", "E212: bad（ほか 1 件。:messages）", ""},
		{"改行のある誤り", ":abc", []ui.Message{errorLines}, "<Esc>", "E212: 1 行目 2 行目", ""},
		{"コマンドのふつうの知らせより誤りを出す", ":w", []ui.Message{bad}, "<CR>", "E212: bad", ""},
		{"コマンドの知らせを、ふつうの知らせより優先する", ":w", []ui.Message{info}, "<CR>", `"/a.txt" を書き込みました`, ""},
		{"コマンドの誤りを件数に足す", ":nosuch", []ui.Message{bad}, "<CR>", "E212: bad（ほか 1 件。:messages）", ""},
		{"見つからない検索の誤りを件数に足す", "/nosuch", []ui.Message{bad, info}, "<CR>", "E212: bad（ほか 2 件。:messages）", ""},
		{"コマンドの誤りを、ふつうの知らせより優先する", ":nosuch", []ui.Message{info}, "<CR>", "E492: エディタのコマンドではありません: nosuch", ""},
		{"見つかる検索", "/a", []ui.Message{bad}, "<CR>", "E212: bad", ""},
		{"コマンドの一覧を閉じるまで待つ", ":ls", []ui.Message{bad}, "<CR><CR>", "E212: bad", ""},
		{"続けて打ったコマンドラインを抜けるまで待つ", ":ls<CR>", []ui.Message{bad}, ":abc<Esc>", "E212: bad", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := startNoticePair(t, Config{})
			p.keys(tt.enter)
			p.settle()
			var before string
			p.e.do(func() { before = p.e.viewOf(p.first).message.Text })
			p.notice(p.first, tt.held...)
			p.e.do(func() {
				if got := p.e.viewOf(p.first).message.Text; got != before {
					t.Errorf("出せない間の message = %q, want %q", got, before)
				}
			})
			p.keys(tt.leave)
			p.settle()
			if got := strings.ReplaceAll(p.message(), p.dir, ""); got != tt.want {
				t.Errorf("message = %q, want %q", got, tt.want)
			}
			want := tt.text
			if want == "" {
				want = "aaa"
			}
			if got := p.text(); got != want {
				t.Errorf("a.txt = %q, want %q", got, want)
			}
			for _, m := range tt.held {
				if n := p.inHistory(m.Text); n < 1 {
					t.Errorf("履歴に %q が無い", m.Text)
				}
			}
			p.keys("l")
			p.settle()
			if got := p.message(); got != "" {
				t.Errorf("次のキーの後の message = %q", got)
			}
		})
	}
}

// 取っておいた知らせを出しても、続けて打ったキーは、知らせが無いときと同じ動作をする。
// 複数行にして hit-enter の問いにすると、次の <CR> か <Space> が飲み込まれ、編集の結果が変わる（PR #1214 の再レビュー）。
func TestHeldNoticeKeepsKeys(t *testing.T) {
	many := []ui.Message{infoMessage("読み直しました")}
	for i := range 30 {
		many = append(many, ui.Message{Text: fmt.Sprintf("E212: %d", i), Level: ui.MessageError})
	}
	// result は、場面 enter に入り、held を届かせ、keys を 1 個ずつ、処理と描画を待ちながら打った後の状態を返す。
	result := func(t *testing.T, enter string, held []ui.Message, keys []string) (state string) {
		t.Helper()
		p := startNoticePair(t, Config{Keymap: map[string]map[string]string{"normal": {"<Space>x": "ihit<Esc>"}}, KeyTimeout: time.Hour})
		p.keys("yypAbc a<Esc>gg" + enter)
		p.settle()
		p.notice(p.first, held...)
		for _, k := range keys {
			p.keys(k)
			p.settle()
			p.e.do(func() {
				if m := p.messageInLoop().Text; strings.Contains(m, "E212") && strings.Contains(m, "\n") {
					t.Errorf("%s の後に、知らせを複数行で出した: %q", k, m)
				}
			})
		}
		p.e.do(func() {
			st := p.cur().state
			state = fmt.Sprintf("%q %v %v pending=%v %q", p.cur().buf.Text(), st.Cursor(), st.Mode(), st.Pending(), st.CommandLine())
		})
		if len(held) > 0 {
			for _, m := range held {
				if p.inHistory(m.Text) == 0 {
					t.Errorf("履歴に %q が無い", m.Text)
				}
			}
		}
		return state
	}
	for _, exit := range []struct{ enter, leave string }{
		{":ls<CR>", "<CR>"},
		{":ls<CR>", "<Space>"},
		{":ls<CR>", "<Esc>"},
		{":ls<CR>", "q"},
		{":ls<CR>", "A"},
		{":ls<CR>", "o"},
		{":ls<CR>", "x"},
		{":abc", "<Esc>"},
		{"/abc", "<Esc>"},
		{":w", "<CR>"},
		{":nosuch", "<CR>"},
		{"/nomatch", "<CR>"},
		{"/bc", "<CR>"},
		{":ls", "<CR>"},
	} {
		for _, next := range [][]string{{"<CR>", "x"}, {"<Space>", "x"}, {"<Space>", "z"}, {"d", "d"}} {
			t.Run(exit.enter+exit.leave+strings.Join(next, ""), func(t *testing.T) {
				keys := append([]string{exit.leave}, next...)
				want := result(t, exit.enter, nil, keys)
				for _, held := range [][]ui.Message{{badNotice}, {infoMessage("読み直しました"), badNotice}, {infoMessage("読み直しました")}, many} {
					if got := result(t, exit.enter, held, keys); got != want {
						t.Errorf("知らせ %d 件: %s, want 知らせが無いときと同じ %s", len(held), got, want)
					}
				}
			})
		}
	}
}

// 本体がメッセージの行を描かないか、利用者のキーを待たずに消すか替える間に届いた誤りは、その間が終わった後に出る。
// どの場面も、終わりはキーでなく、コマンドの終わりや期限などで起きる。
func TestHeldNoticeStates(t *testing.T) {
	// shown は、client c のメッセージの行に、誤りが先頭に出ていて、続けて消えないことを確かめる。
	shown := func(p *noticePair, c *clientView) {
		p.t.Helper()
		p.eventually("終わった後の誤り", func() bool { return strings.HasPrefix(p.e.viewOf(c).message.Text, badNotice.Text) })
	}
	t.Run("外部のコマンドの出力", func(t *testing.T) {
		t.Setenv("SHELL", "/bin/sh")
		fifo := filepath.Join(t.TempDir(), "fifo")
		if err := syscall.Mkfifo(fifo, 0o600); err != nil {
			t.Fatal(err)
		}
		p := startNoticePair(t, Config{})
		p.b.keys(":r !cat " + fifo + "<CR>")
		p.eventually("実行の始まり", func() bool { return p.e.shell != nil })
		p.keys("l")
		p.eventually("client 1 のキー", func() bool { return p.e.op == p.first })
		p.notice(p.second, badNotice)
		if err := os.WriteFile(fifo, []byte("out\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		p.eventually("実行の終わり", func() bool { return p.e.shell == nil })
		shown(p, p.second)
		if got := p.bufferText("b.txt"); got != "bbb\nout" {
			t.Errorf("b.txt = %q", got)
		}
	})
	t.Run("再生の待ちの期限", func(t *testing.T) {
		p := startNoticePair(t, Config{Extensions: fakeSpecs(t), ReplayTimeout: time.Second})
		p.e.do(func() { p.e.shared.Registers().Set('q', command.Register{Text: "dihj"}) })
		p.b.keys("@q")
		p.eventually("再生の待ち", func() bool { return p.second.replay != nil })
		p.notice(p.second, badNotice)
		p.eventually("期限", func() bool { return p.second.replay == nil })
		shown(p, p.second)
		if n := p.inHistory("再生を止めました"); n != 1 {
			t.Errorf("再生を止めた誤りの履歴 = %d 件", n)
		}
	})
	t.Run("再生の待ちの後のコマンド", func(t *testing.T) {
		p := startNoticePair(t, Config{Extensions: fakeSpecs(t)})
		p.e.do(func() { p.e.shared.Registers().Set('q', command.Register{Text: "diz:w\r"}) })
		p.b.keys("@q")
		p.eventually("再生の待ち", func() bool { return p.second.replay != nil })
		p.notice(p.second, badNotice)
		p.eventually("再生の終わり", func() bool { return p.second.replay == nil })
		shown(p, p.second)
	})
	t.Run("選択肢の問い", func(t *testing.T) {
		p := startNoticePair(t, Config{Extensions: fakeSpecs(t)})
		p.b.keys(":fake.ask<CR>")
		p.eventually("問い", func() bool { return p.e.activeChoice() != nil })
		p.notice(p.second, badNotice)
		p.b.keys("1")
		p.settle()
		shown(p, p.second)
	})
	t.Run("キーマップの時間切れ", func(t *testing.T) {
		p := startNoticePair(t, Config{
			Keymap: map[string]map[string]string{"normal": {",w": ":nosuch<CR>", ",wx": "x"}}, KeyTimeout: 300 * time.Millisecond,
		})
		p.b.keys(",w")
		p.settle()
		p.notice(p.second, badNotice)
		p.eventually("時間切れ", func() bool {
			return slices.ContainsFunc(p.e.msgHistory, func(m ui.Message) bool { return strings.HasPrefix(m.Text, "E492") })
		})
		shown(p, p.second)
	})
	t.Run("端末多重化ソフトのポップアップ", func(t *testing.T) {
		p := startNoticePair(t, Config{})
		p.e.do(func() { p.e.startPopupHold(p.second, 1) })
		p.notice(p.second, badNotice)
		p.b.keys("x") // 捨てるキー。案内を出し直す
		p.settle()
		p.e.do(func() { p.e.releasePopupHold(p.second, 1) })
		shown(p, p.second)
	})
	t.Run("別の client からの -remote", func(t *testing.T) {
		p := startNoticePair(t, Config{})
		p.notice(p.second, badNotice)
		if err := p.remoteTo(p.dir, 0, "b.txt"); !errors.Is(err, ErrHandedOver) {
			t.Fatalf("Attach = %v", err)
		}
		shown(p, p.second)
		if n := p.inHistory("-remote で b.txt を開きました"); n != 1 {
			t.Errorf("-remote の知らせの履歴 = %d 件", n)
		}
	})
}

// シェルの背面で止まっている間に届いた誤りは、後から届いたふつうの知らせで消えず、続いた後に出る。
func TestHeldNoticeSuspended(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n"})
	h := start(t, Config{WorkDir: dir}, "a.txt")
	b, st := h.attachSuspend(ClientInfo{ID: 2, WorkDir: dir, Files: []string{filepath.Join(dir, "b.txt")}}, false)
	b.keys("<C-z>")
	id := h.waitAsked(st, 1)
	h.e.do(func() {
		h.e.withView(h.e.findClient(2), func() {
			h.e.showNotice(heldNotice{msg: badNotice})
			h.e.showNotice(heldNotice{msg: infoMessage("読み直しました")})
		})
	})
	st.reply(id, "")
	h.eventually("続いた後の誤り", func() bool { return h.clientMessageInLoop(2) == badNotice.Text+"（ほか 1 件。:messages）" })
}

// :! の子孫が起動した待つだけの client のタブを編集している間に出した誤りは、コマンドが終わっても消えない。
func TestHeldNoticeReclaimed(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "abc\n", "MSG": "# comment\n"})
	h := start(t, Config{WorkDir: dir}, "a.txt")
	b := h.attachHandover(dir)
	b.keys(":!git commit<CR>")
	j := b.job()
	if _, err := h.e.Wait(context.Background(), WaitInfo{Files: []string{filepath.Join(dir, "MSG")}, Parent: 2, Done: func(string) {}}); err != nil {
		t.Fatal(err)
	}
	h.eventually("端末を取り戻す頼み", func() bool { return slices.Contains(b.ho.log(), "reclaim") })
	h.e.do(func() {
		h.e.withView(h.e.findClient(2), func() { h.e.showNotice(heldNotice{msg: badNotice}) })
	})
	if got := h.clientMessage(2); got != badNotice.Text {
		t.Errorf("編集している間の message = %q", got)
	}
	b.reply(TerminalResult{ID: j.ID})
	h.eventually("コマンドの終わり", func() bool { return h.e.shell == nil })
	if got := h.clientMessage(2); got != badNotice.Text {
		t.Errorf("コマンドが終わった後の message = %q", got)
	}
}

// 知らせを取っておいた client が終わったら、誤りは操作中の client に出し、ふつうの知らせは履歴だけに残す。
func TestHeldNoticeClientGone(t *testing.T) {
	for _, tt := range []struct {
		name string
		held []ui.Message
		want string
	}{
		{"誤り", []ui.Message{infoMessage("読み直しました"), badNotice}, "E212: bad"},
		{"ふつうの知らせ", []ui.Message{infoMessage("読み直しました")}, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := startNoticePair(t, Config{})
			p.b.keys(":abc")
			p.settle()
			p.operateFirst()
			p.notice(p.second, tt.held...)
			p.b.term.closeInput()
			p.eventually("client 2 の終わり", func() bool { return len(p.clients()) == 1 })
			if got := p.message(); got != tt.want {
				t.Errorf("client 1 の message = %q, want %q", got, tt.want)
			}
			for _, m := range tt.held {
				if n := p.inHistory(m.Text); n != 1 {
					t.Errorf("履歴の %q = %d 件, want 1 件", m.Text, n)
				}
			}
		})
	}
}

// コマンドラインを抜けたキーのコマンドが問い（外で変わったファイルへの :w）を出したら、取っておいた知らせは、問いに答えてから出す。
func TestHeldNoticeQuestion(t *testing.T) {
	p := startNoticePair(t, Config{CheckInterval: -1})
	writeExternal(t, filepath.Join(p.dir, "a.txt"), "new\n")
	p.keys("x:w")
	p.settle()
	p.notice(p.first, badNotice)
	p.keys("<CR>")
	p.settle()
	if q := p.promptText(); !strings.HasPrefix(q, "警告: 読み込んだ後にファイルが変更されています") {
		t.Errorf("問い = %q", q)
	}
	if got := p.message(); got != "" {
		t.Errorf("問いの間の message = %q", got)
	}
	p.keys("n")
	p.settle()
	if got := p.message(); got != "E212: bad" {
		t.Errorf("問いに答えた後の message = %q", got)
	}
}

// 端末を :! に渡している間に届いた知らせは、コマンドが終わって画面を描き直すときに出す。
func TestHeldNoticeTerminalShell(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "aaa\n", "b.txt": "bbb\n"})
	h := start(t, Config{WorkDir: dir}, "a.txt")
	b := h.attachHandover(dir, filepath.Join(dir, "b.txt"))
	b.keys(":!true<CR>")
	j := b.job()
	h.e.do(func() {
		h.e.withView(h.e.findClient(2), func() { h.e.showNotice(heldNotice{msg: badNotice}) })
	})
	if got := h.clientMessage(2); got != "" {
		t.Errorf("端末を渡している間の message = %q", got)
	}
	b.reply(TerminalResult{ID: j.ID})
	h.eventually("終わった後の知らせ", func() bool { return h.clientMessageInLoop(2) == "E212: bad" })
}

// インサートモードの間に届いた知らせは、取っておかずにすぐ出す。
func TestHeldNoticeInsert(t *testing.T) {
	p := startNoticePair(t, Config{})
	p.b.keys("i")
	p.settle()
	p.notice(p.second, badNotice)
	if got := p.clientMessage(2); got != "E212: bad" {
		t.Errorf("message = %q", got)
	}
}

// マクロの再生が拡張機能の応答を待つ間は、取っておいた知らせを出さず、再生が終わってから出す。
func TestHeldNoticeReplay(t *testing.T) {
	p := startNoticePair(t, Config{Extensions: fakeSpecs(t)})
	p.runFake()
	p.keys(":ls<CR>")
	p.settle()
	p.notice(p.first, badNotice)
	p.e.do(func() { p.cur().state.Registers().Set('q', command.Register{Text: ":fake.upper\rA!\x1b"}) })
	p.keys("@q")
	p.settle()
	if got := p.text(); got != "AAA!" {
		t.Errorf("再生の後の a.txt = %q", got)
	}
	if got := p.message(); got != "E212: bad" {
		t.Errorf("再生の後の message = %q", got)
	}
}

// 拡張機能の message/show は、取っておかない。一覧の間は履歴だけに残し、コマンドラインの間に届いたものは次のキーで消える。
func TestHeldNoticeNotForExtMessage(t *testing.T) {
	for _, sc := range hiddenScenes {
		t.Run(sc.name, func(t *testing.T) {
			p := startNoticePair(t, Config{})
			p.keys(sc.enter)
			p.settle()
			p.e.do(func() {
				p.e.handleEvent(&exthost.MessageShow{Extension: "x", Params: ext.MessageShowParams{Level: ext.MessageError, Text: "from ext"}})
			})
			p.keys(sc.leave)
			p.settle()
			if got := p.message(); got != "" {
				t.Errorf("message = %q", got)
			}
			if n := p.inHistory("from ext"); n != 1 {
				t.Errorf("履歴 = %d 件, want 1 件", n)
			}
		})
	}
}
