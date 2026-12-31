package editor

import (
	"path/filepath"
	"strings"
	"testing"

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
	for _, tt := range []struct {
		name, enter string
		held        []ui.Message
		leave, want string
		text        string // a.txt の本文。空なら aaa のまま
	}{
		{"一覧を <CR> で閉じる", ":ls<CR>", []ui.Message{bad}, "<CR>", "E212: bad", ""},
		{"一覧をほかのキーで閉じる", ":ls<CR>", []ui.Message{bad}, "x", "E212: bad", "aa"},
		{"コマンドラインの <Esc>", ":abc", []ui.Message{bad}, "<Esc>", "E212: bad", ""},
		{"ふつうの知らせだけ", ":abc", []ui.Message{written, info}, "<Esc>", "読み直しました", ""},
		{"誤りを優先する", ":abc", []ui.Message{bad, written}, "<Esc>", "E212: bad", ""},
		{"誤りが 2 件", ":abc", []ui.Message{bad, written, worse, bad}, "<Esc>", "E212: bad\nE211: worse", ""},
		{"コマンドのふつうの知らせより誤りを出す", ":w", []ui.Message{bad}, "<CR>", "E212: bad", ""},
		{"コマンドの知らせを、ふつうの知らせより優先する", ":w", []ui.Message{info}, "<CR>", `"/a.txt" を書き込みました`, ""},
		{"コマンドの誤りの後に続ける", ":nosuch", []ui.Message{bad}, "<CR>", "E492: エディタのコマンドではありません: nosuch\nE212: bad", ""},
		{"見つからない検索の後に続ける", "/nosuch", []ui.Message{bad}, "<CR>", "E486: パターンが見つかりません: nosuch\nE212: bad", ""},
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
