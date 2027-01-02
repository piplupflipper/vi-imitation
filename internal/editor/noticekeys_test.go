package editor

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

var badNotice = ui.Message{Text: "E212: 1 行目\n2 行目\n", Level: ui.MessageError}

// deliver は、client 2 が頼んだ知らせを、操作中の client 1 を読み込んだまま届かせる。誤りと警告は両方に、ふつうの知らせは client 2 に出す。
func (p *noticePair) deliver(ms ...ui.Message) {
	p.t.Helper()
	p.e.do(func() {
		for _, m := range ms {
			if m.Level == ui.MessageInfo {
				p.e.tellAsker(p.second, func(session) ui.Message { return m })
			} else {
				p.e.showBoth(p.second, shownNotice{}, func(session) ui.Message { return m })
			}
		}
	})
}

// 頼んだ client に知らせを出しても、その client で続けて打ったキーは、知らせが無いときと同じ動作をする。
// 複数行で出して hit-enter の問いにすると、次の <CR> か <Space> が捨てられ、編集の結果が変わる（PR #1214 の再レビュー）。
func TestNoticeKeepsKeys(t *testing.T) {
	// result は、client 2 が enter まで打ち、client 1 へ移った後に held を届かせ、client 2 で keys を 1 個ずつ、
	// 処理を待ちながら打った後の状態を返す。
	result := func(t *testing.T, enter string, held []ui.Message, keys []string) (state string) {
		t.Helper()
		p := startNoticePair(t, Config{Keymap: map[string]map[string]string{"normal": {"<Space>x": "ihit<Esc>"}}, KeyTimeout: time.Hour})
		p.b.keys("yypAbc a<Esc>gg" + enter)
		p.settle()
		p.operateFirst()
		p.deliver(held...)
		for _, k := range keys {
			p.b.keys(k)
			p.settle()
		}
		p.e.do(func() {
			v := p.e.viewOf(p.second)
			st := v.cur.state
			state = fmt.Sprintf("%q %v %v pending=%v %q", v.cur.buf.Text(), st.Cursor(), st.Mode(), st.Pending(), st.CommandLine())
		})
		return state
	}
	for _, scene := range []struct{ enter, leave string }{
		{"", ""},
		{"i", ""},
		{"v", ""},
		{"d", ""},
		{":ls<CR>", "<CR>"},
		{":ls<CR>", "<Space>"},
		{":ls<CR>", "A"},
		{":ls<CR>", "o"},
		{":ls<CR>", "x"},
		{":abc", "<Esc>"},
		{"/abc", "<Esc>"},
		{":nosuch", "<CR>"},
		{"/bc", "<CR>"},
		{":ls", "<CR>"},
	} {
		for _, next := range [][]string{{"<CR>", "x"}, {"<Space>", "x"}, {"<Space>", "z"}, {"d", "d"}} {
			t.Run(scene.enter+scene.leave+strings.Join(next, ""), func(t *testing.T) {
				keys := next
				if scene.leave != "" {
					keys = append([]string{scene.leave}, next...)
				}
				want := result(t, scene.enter, nil, keys)
				for _, held := range [][]ui.Message{{badNotice}, {infoMessage("読み直しました\n2 行目"), badNotice}, {infoMessage("読み直しました\n2 行目")}} {
					if got := result(t, scene.enter, held, keys); got != want {
						t.Errorf("知らせ %d 件: %s, want 知らせが無いときと同じ %s", len(held), got, want)
					}
				}
			})
		}
	}
}

// 頼んだ client には、改行のある知らせも 1 行で出し、その client に出ていた本体の誤りは上書きしない（message/show と同じ）。
// インサートモードの間は、メッセージの行を描くので、出す。
func TestNoticeShownToAsker(t *testing.T) {
	for _, tt := range []struct {
		name, keys string
		held       ui.Message
		want       string
		history    int
	}{
		{"誤り", "l", badNotice, "E212: 1 行目 2 行目", 1},
		{"ふつうの知らせ", "l", infoMessage("読み直しました"), "読み直しました", 0},
		{"インサートモード", "i", badNotice, "E212: 1 行目 2 行目", 1},
		{"出ている誤り", ":nosuch<CR>", badNotice, "E492: エディタのコマンドではありません: nosuch", 1},
		{"出ている誤りと、ふつうの知らせ", ":nosuch<CR>", infoMessage("読み直しました"), "E492: エディタのコマンドではありません: nosuch", 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := startNoticePair(t, Config{})
			p.b.keys(tt.keys)
			p.settle()
			p.operateFirst()
			p.deliver(tt.held)
			if got := p.clientMessage(2); got != tt.want {
				t.Errorf("client 2 の message = %q, want %q", got, tt.want)
			}
			want := ""
			if tt.held.Level == ui.MessageError {
				want = tt.held.Text
			}
			if got := p.clientMessage(1); got != want {
				t.Errorf("client 1 の message = %q, want %q", got, want)
			}
			if n := p.inHistory(tt.held.Text); n != tt.history {
				t.Errorf("履歴 = %d 件, want %d 件", n, tt.history)
			}
		})
	}
}

// 頼んだ client のマクロの再生が拡張機能の応答を待つ間、キーマップの途中のキーの時間切れを待つ間、問いを出している間に届いた知らせは、
// その client には出さない。続きの処理は、知らせが無いときと同じである。
func TestNoticeWhileWaiting(t *testing.T) {
	undelivered := func(t *testing.T, p *noticePair) {
		t.Helper()
		p.deliver(badNotice, infoMessage("読み直しました"))
		if got := p.clientMessage(2); strings.Contains(got, "E212") || strings.Contains(got, "読み直しました") {
			t.Errorf("client 2 の message = %q", got)
		}
		if got := p.clientMessage(1); got != badNotice.Text {
			t.Errorf("client 1 の message = %q", got)
		}
		if n := p.inHistory("読み直しました"); n != 1 {
			t.Errorf("履歴のふつうの知らせ = %d 件, want 1 件", n)
		}
	}
	t.Run("再生", func(t *testing.T) {
		p := startNoticePair(t, Config{Extensions: fakeSpecs(t), ReplayTimeout: time.Second})
		p.e.do(func() { p.e.shared.Registers().Set('q', command.Register{Text: "dihj"}) })
		p.b.keys("@q")
		p.eventually("再生の待ち", func() bool { return p.second.replay != nil })
		p.keys("l")
		p.eventually("client 1 のキー", func() bool { return p.e.op == p.first && p.e.keys.empty() })
		undelivered(t, p)
		p.eventually("期限", func() bool { return p.second.replay == nil })
	})
	t.Run("キーマップの途中のキー", func(t *testing.T) {
		p := startNoticePair(t, Config{Keymap: map[string]map[string]string{"normal": {",w": "x", ",wx": "dd"}}, KeyTimeout: time.Hour})
		p.b.keys(",w")
		p.settle()
		p.operateFirst()
		undelivered(t, p)
		p.b.keys("x")
		p.settle()
		if got := p.bufferText("b.txt"); got != "" {
			t.Errorf(",wx の後の b.txt = %q", got)
		}
	})
	t.Run("選択肢の問い", func(t *testing.T) {
		p := startNoticePair(t, Config{Extensions: fakeSpecs(t)})
		p.b.keys(":fake.ask<CR>")
		p.eventually("問い", func() bool { return p.e.activeChoice() != nil })
		// 問いの間は client 1 のキーを処理しないので、操作中の client を直に替える。
		p.e.do(func() { p.e.useClient(p.first) })
		undelivered(t, p)
		p.b.keys("1")
		p.waitShown("selected=a cancelled=false err=<nil>")
	})
}
