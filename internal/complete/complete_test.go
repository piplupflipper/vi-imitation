package complete

import (
	"slices"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/editcmd"
)

// key は、Vim の表記の 1 つのキーである。
func key(s string) editcmd.Key { return editcmd.MustParseKeys(s)[0] }

// labels は、出している一覧の名前を , でつないだものである。
func labels(s *State) string {
	var out []string
	for _, it := range s.Menu().Items {
		out = append(out, it.Label)
	}
	return strings.Join(out, ",")
}

// ask は、text の末尾をカーソルにして問い合わせ、その答え items（範囲は start からカーソルまで）を当てる。
func ask(t *testing.T, s *State, text string, start int, incomplete bool, words ...string) {
	t.Helper()
	s.Request(text, len(text), func(uint64) (func(), bool) { return nil, true })
	if !s.Settle(s.Seq()) || !s.Asked(text, len(text)) {
		t.Fatalf("答えを受けない: seq %d", s.Seq())
	}
	var items []Item
	for _, w := range words {
		items = append(items, Item{Label: w, Start: start, End: len(text)})
	}
	s.Apply(text, len(text), items, incomplete)
}

// Choice の選び方は、端の先で補い始めたときの語（-1）へ戻り、その次はもう一方の端へ回る。Page は高さから 2 行を残して送る。
//
// req: FR-198
func TestChoice(t *testing.T) {
	c := &Choice{Items: []string{"a", "b", "c"}, Orig: "x", Selected: -1}
	var got []int
	for range 5 {
		c.Selected = c.Step(1)
		got = append(got, c.Selected)
	}
	if want := []int{0, 1, 2, -1, 0}; !slices.Equal(got, want) {
		t.Errorf("Step(1) = %v, want %v", got, want)
	}
	c.Selected = -1
	if i := c.Step(-1); i != 2 {
		t.Errorf("-1 からの Step(-1) = %d", i)
	}
	if c.Text(-1) != "x" || c.Text(1) != "b" {
		t.Errorf("Text = %q, %q", c.Text(-1), c.Text(1))
	}
	c = &Choice{Items: make([]string, 20), Selected: -1}
	for _, tt := range []struct {
		sel  int
		down bool
		want int
	}{{-1, true, 0}, {0, true, 8}, {19, true, -1}, {-1, false, 19}, {0, false, -1}, {10, false, 2}} {
		c.Selected = tt.sel
		if got := c.Page(tt.down, 10); got != tt.want {
			t.Errorf("Page(%v) from %d = %d, want %d", tt.down, tt.sel, got, tt.want)
		}
	}
}

// 1 符号位置の単位（バッファのインサートモード）では、記録する列とその場で解釈させる列が同じになる。結合文字の語を置き換えた記録は、
// 結合文字を含めた符号位置の数だけ <BS> を持ち、再生で前の空白を消さない（基本設計 6.3 の「アンドゥの単位と記録」の x é の例）。
// バッファの側だけの振る舞いなので、FR-297（REPL の補完）の注釈は付けない。
func TestReplaceKeysCodePoints(t *testing.T) {
	ea := "e" + string(rune(0x301))
	text := "x " + ea
	record, keys := ReplaceKeys(text, 2, len(text), len(text), ea+"clair", Units{})
	want := "<BS><BS>" + ea + "clair"
	if got := editcmd.KeysString(record); got != want {
		t.Errorf("record = %q, want %q", got, want)
	}
	if got := editcmd.KeysString(keys); got != want {
		t.Errorf("keys = %q, want %q", got, want)
	}
	record, keys = ReplaceKeys("abcd", 1, 2, 4, "Z", Units{})
	if got := editcmd.KeysString(record); got != "<BS><Del><Del>Z" || editcmd.KeysString(keys) != got {
		t.Errorf("後ろも消す: record %q, keys %q", got, editcmd.KeysString(keys))
	}
}

// REPL の規則（Options の既定と CancelWhilePending）: 答えの全部を出し、打ち足した文字で大文字と小文字を区別せずに絞り込み、
// 選んだ候補を添字が変わっても保つ。<C-e> は答えを待つ間も取り消す。入れる候補の範囲は打ち足した分だけ終わりを延ばす。
//
// req: FR-297
func TestStateREPL(t *testing.T) {
	s := New(Options{CancelWhilePending: true}, "", 0)
	if f, _ := s.AfterKey("", 0, true); f != FollowNone {
		t.Fatalf("変わらない中身: %v", f)
	}
	if f, tr := s.AfterKey("(", 1, true); f != FollowRequest || tr.Kind != TriggerCharacter || tr.Char != '(' {
		t.Fatalf("( の後: %v %+v", f, tr)
	}
	ask(t, &s, "(", 1, true, "alpha", "alps", "beta")
	if got := labels(&s); got != "alpha,alps,beta" || !s.Shown("(", 1) {
		t.Fatalf("答えの後: %q", got)
	}
	first := s.Key(key("<C-n>"), true)
	if second := s.Key(key("<C-n>"), true); first != ActionHandled || second != ActionHandled || s.Menu().Selected != 1 {
		t.Fatalf("<C-n><C-n>: %d", s.Menu().Selected)
	}
	// 答えを待つ間に打ち足す: 前の答えを絞り込み、alps を選んだまま（添字は 1 のまま）。
	if f, tr := s.AfterKey("(AL", 3, true); f != FollowRequest || tr.Kind != TriggerIncomplete {
		t.Fatalf("AL の後: %v %+v", f, tr)
	}
	if got := labels(&s); got != "alpha,alps" || s.Menu().Selected != 1 || s.Menu().Typed != "AL" {
		t.Fatalf("絞り込んだ後: %q, %d, %q", got, s.Menu().Selected, s.Menu().Typed)
	}
	// 待っている間の <C-e> は、一覧を出していればそれを閉じる。出していなければ問い合わせを取り消す。
	s.Request("(AL", 3, func(uint64) (func(), bool) { return func() {}, true })
	if s.Key(key("<C-e>"), false) != ActionHandled || s.Pending() != 0 {
		t.Fatalf("待つ間の <C-e>: pending %d", s.Pending())
	}
	if s.Key(key("<Tab>"), false) != ActionPass || s.Key(key("<C-@>"), false) != ActionRequest {
		t.Fatal("一覧の無いキー")
	}

	// 入れる: 打ち足した分だけ範囲の終わりを延ばす。
	s = New(Options{CancelWhilePending: true}, "", 0)
	ask(t, &s, "x.al", 2, true, "alpha", "alps")
	s.AfterKey("x.alpZZ", 5, true) // 中身の後ろを変えた（打ち足しただけではない）ので閉じる
	if labels(&s) != "" {
		t.Fatalf("打ち足しでない変化: %q", labels(&s))
	}
	s = New(Options{CancelWhilePending: true}, "", 0)
	ask(t, &s, "x.al", 2, true, "alpha", "alps")
	s.AfterKey("x.alp", 5, true)
	s.Key(key("<C-p>"), true)
	if s.Key(key("<CR>"), true) != ActionAccept {
		t.Fatal("<CR> で入れない")
	}
	p := s.Accept()
	if p.Item.Label != "alps" || p.Start != 2 || p.At != 5 || p.End != 5 || labels(&s) != "" {
		t.Errorf("Accept = %+v", p)
	}
	// 選んでいない <CR> は閉じて元のキーへ、<C-y> は閉じて消費する。
	ask(t, &s, "al", 0, true, "alpha")
	if s.Key(key("<CR>"), true) != ActionPass || labels(&s) != "" {
		t.Error("選んでいない <CR>")
	}
	ask(t, &s, "al", 0, true, "alpha")
	if s.Key(key("<C-y>"), true) != ActionHandled || labels(&s) != "" {
		t.Error("選んでいない <C-y>")
	}
	// カーソルの前が空白なら閉じる。カーソルだけが動いたら閉じる。
	ask(t, &s, "al", 0, true, "alpha")
	if f, _ := s.AfterKey("al ", 3, true); f != FollowClosed {
		t.Errorf("空白の後: %v", f)
	}
	s.Seen("al", 2)
	ask(t, &s, "al", 0, true, "alpha")
	if f, _ := s.AfterKey("al", 1, true); f != FollowClosed {
		t.Errorf("カーソルだけ: %v", f)
	}
	// 古い答えは受けない。
	s.Request("a", 1, func(uint64) (func(), bool) { return nil, true })
	if s.Settle(s.Seq() - 1) {
		t.Error("古い答えを受けた")
	}
}

// バッファの側の差し替えの口: 答えを当てたときにも打った語で絞り込み、照合の関数の前方一致を先にし、同じ候補を補足で見分ける。
// 答えを待つ間の <C-e> は元のキーにし、一覧の <C-@> は説明のキーにする。「候補はすべて」の答えの後に語の文字を打ち足しただけなら
// 問い合わせない。ただし、答えを待っている問い合わせがあれば問い合わせ直す（待っている答えは中身が変わったので捨てられるため）。
// バッファの側だけの振る舞いなので、FR-297（REPL の補完）の注釈は付けない。
func TestStateBufferOptions(t *testing.T) {
	opts := Options{
		DocKey:         true,
		FilterOnAnswer: true,
		Match: func(it *Item, typed string) (bool, bool) {
			f := strings.ToLower(it.FilterText())
			typed = strings.ToLower(typed)
			if strings.HasPrefix(f, typed) {
				return true, true
			}
			return typed != "" && f[0] == typed[0] && strings.Contains(f, typed[1:]), false
		},
		Same: func(a, b *Item) bool {
			return a.Label == b.Label && a.LabelDetail == b.LabelDetail && a.Description == b.Description && a.InsertText() == b.InsertText()
		},
	}
	s := New(opts, "", 0)
	// rxa は前方一致でないので後ろへ回し、xray は最初の文字が違うので出さない。
	ask(t, &s, "ra", 0, false, "rxa", "rand", "xray", "rax")
	if got := labels(&s); got != "rand,rax,rxa" {
		t.Fatalf("答えの絞り込み: %q", got)
	}

	// 名前と入れる文字列が同じで、補足だけが違う 2 つの候補（gopls の math/rand と crypto/rand）。
	s = New(opts, "", 0)
	s.Request("ran", 3, func(uint64) (func(), bool) { return nil, true })
	s.Settle(s.Seq())
	rands := []Item{
		{Label: "rand", Description: "math/rand", Start: 0, End: 3},
		{Label: "rand", Description: "crypto/rand", Start: 0, End: 3},
	}
	s.Apply("ran", 3, rands, false)
	s.Key(key("<Tab>"), true)
	s.Key(key("<Tab>"), true)
	if f, _ := s.AfterKey("rand", 4, true); f != FollowFiltered {
		t.Fatalf("候補はすべての後の打ち足し: %v", f)
	}
	if m := s.Menu(); m.Selected != 1 || m.Items[m.Selected].Description != "crypto/rand" {
		t.Fatalf("選んだ crypto/rand を保たない: %+v", m)
	}
	if f, tr := s.AfterKey("rand.", 5, true); f != FollowRequest || tr.Kind != TriggerCharacter || tr.Char != '.' {
		t.Errorf(". の後: %v %+v", f, tr)
	}

	// 「候補はすべて」の後でも、答えを待っている問い合わせ（<C-@> などで送ったもの）があれば、語の文字の打ち足しで問い合わせ直す。
	s = New(opts, "", 0)
	ask(t, &s, "ra", 0, false, "rand")
	if f, _ := s.AfterKey("ran", 3, true); f != FollowFiltered {
		t.Fatalf("待っていないときの打ち足し: %v", f)
	}
	s.Request("ran", 3, func(uint64) (func(), bool) { return nil, true })
	if f, tr := s.AfterKey("rand", 4, true); f != FollowRequest || tr.Kind != TriggerInvoked {
		t.Errorf("待っているときの打ち足し: %v %+v", f, tr)
	}

	// 一覧の <C-@> は説明。待つ間の <C-e> は元のキー。
	s = New(opts, "", 0)
	ask(t, &s, "ra", 0, true, "rand")
	if s.Key(key("<C-@>"), true) != ActionDoc {
		t.Error("一覧の <C-@>")
	}
	if f, tr := s.AfterKey("ran", 3, true); f != FollowRequest || tr.Kind != TriggerIncomplete {
		t.Errorf("途中までの答えの後の打ち足し: %v %+v", f, tr)
	}
	cancelled := false
	s.Request("ran", 3, func(uint64) (func(), bool) { return func() { cancelled = true }, true })
	if s.Key(key("<C-e>"), false) != ActionPass || s.Pending() == 0 {
		t.Error("待つ間の <C-e> を扱った")
	}
	if f, _ := s.AfterKey("ran", 3, false); f != FollowClosed || s.Pending() != 0 || !cancelled {
		t.Errorf("受けていない入力の先: %v, pending %d, 取り消し %v", f, s.Pending(), cancelled)
	}
}

// 候補の Index は、絞り込みと選び直しの後も、Menu、Selected、Accept でそのまま返る（PR #681 のレビューの推奨 2）。
// 「候補はすべて」で 0 個の答えの後は、語の文字を打ち足しても問い合わせ直す（同 推奨 4 への決め）。
func TestItemIndexAndEmptyComplete(t *testing.T) {
	s := New(Options{FilterOnAnswer: true}, "", 0)
	s.Request("a", 1, func(uint64) (func(), bool) { return nil, true })
	s.Settle(s.Seq())
	s.Apply("a", 1, []Item{{Label: "ab", End: 1, Index: 7}, {Label: "ac", End: 1, Index: 9}}, false)
	s.AfterKey("a", 1, true)
	s.Key(key("<Tab>"), true)
	s.Key(key("<Tab>"), true)
	if it, ok := s.Selected(); !ok || it.Index != 9 {
		t.Fatalf("Selected = %+v, %v", it, ok)
	}
	if f, _ := s.AfterKey("ac", 2, true); f != FollowFiltered {
		t.Fatalf("打ち足した後: %v", f)
	}
	if m := s.Menu(); len(m.Items) != 1 || m.Items[0].Index != 9 || m.Selected != 0 {
		t.Fatalf("絞り込んだ後: %+v", m)
	}
	if p := s.Accept(); p.Item.Index != 9 || p.Start != 0 || p.End != 2 {
		t.Fatalf("Accept = %+v", p)
	}
	if _, ok := s.Selected(); ok {
		t.Error("確定の後も選んでいる")
	}

	s = New(Options{FilterOnAnswer: true}, "", 0)
	s.Request("z", 1, func(uint64) (func(), bool) { return nil, true })
	s.Settle(s.Seq())
	s.Apply("z", 1, nil, false)
	s.AfterKey("z", 1, true)
	if f, tr := s.AfterKey("zz", 2, true); f != FollowRequest || tr.Kind != TriggerInvoked {
		t.Errorf("0 個の答えの後の打ち足し: %v, %+v", f, tr)
	}
	if !TypedAfter("ab", 1, "axb", 2) || TypedAfter("ab", 1, "ab", 1) || TypedAfter("ab", 1, "xab", 2) {
		t.Error("TypedAfter")
	}
}
