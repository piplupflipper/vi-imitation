package command

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/input"
)

// historyTexts は、履歴のテキストを新しい順に並べる。
func historyTexts(r *Registers) []string {
	out := []string{}
	for _, reg := range r.History() {
		out = append(out, reg.Text)
	}
	return out
}

// 名前は a〜z（A〜Z は追記）、_、名前の省略だけで、それ以外の名前は読み書きできない。
//
// req: FR-04, FR-50
func TestRegistersSetGet(t *testing.T) {
	var r Registers
	if !r.Set('a', Register{Text: "x"}) || !r.Set('A', Register{Text: "y"}) {
		t.Fatal("a と A に書けない")
	}
	if got, _ := r.Get('a'); got.Text != "xy" || got.Linewise {
		t.Errorf("a = %+v", got)
	}
	if got, _ := r.Get(0); got.Text != "xy" {
		t.Errorf("無名 = %+v（追記した後の内容全体が履歴の先頭）", got)
	}
	r.Set('A', Register{Text: "z", Linewise: true})
	if got, _ := r.Get('A'); got.Text != "xy\nz" || !got.Linewise {
		t.Errorf("行単位の追記 = %+v", got)
	}
	if !r.Set('_', Register{Text: "gone"}) {
		t.Error("_ に書けない")
	}
	if got, _ := r.Get('_'); !got.empty() {
		t.Errorf("_ = %+v", got)
	}
	for _, name := range []rune{'"', '0', '1', '9', '-', '.', ':', '+', '*', '%', '/', '#', '='} {
		if r.Set(name, Register{Text: "x"}) {
			t.Errorf("%q に書けた", name)
		}
		if _, ok := r.Get(name); ok {
			t.Errorf("%q を読めた", name)
		}
	}
	if got := historyTexts(&r); !slices.Equal(got, []string{"xy\nz", "xy", "x"}) {
		t.Errorf("履歴 = %q", got)
	}
}

// 無い名前を指定した操作は失敗し、ErrFailed を包まない誤り（画面に出すメッセージ）を返す。バッファもレジスターも変えない。
//
// req: FR-50
func TestInvalidRegisterName(t *testing.T) {
	for _, keys := range []string{`"0p`, `"1p`, `"-p`, `".p`, `":p`, `""p`, `"+yy`, `"0dd`, `"-x`, `"=cw`, "q0", `q"`, "q_", "@0", `@"`, "@-", "@_", "@:"} {
		t.Run(keys, func(t *testing.T) {
			s := setup(t, "|abc\ndef")
			s.registers.history = []Register{{Text: "U", filled: true}}
			var err error
			for _, r := range feedKeys(s, keys) {
				if r.Err != nil && err == nil {
					err = r.Err
				}
			}
			var ie *InvalidRegisterError
			if !errors.As(err, &ie) || errors.Is(err, ErrFailed) {
				t.Fatalf("err = %v, want *InvalidRegisterError", err)
			}
			if !strings.HasPrefix(err.Error(), "E354: ") {
				t.Errorf("message = %q", err.Error())
			}
			if got := s.buf.Text(); got != "abc\ndef" {
				t.Errorf("text = %q", got)
			}
			if got := historyTexts(&s.registers); !slices.Equal(got, []string{"U"}) {
				t.Errorf("履歴 = %q", got)
			}
			if s.Recording() != 0 {
				t.Errorf("記録している: %q", s.Recording())
			}
		})
	}
}

// 基本設計 4.5 の表のとおり、操作ごとに名前付きのレジスターと履歴が変わる。
//
// req: FR-51
func TestRegistersHistoryTable(t *testing.T) {
	cases := []struct {
		name, keys string
		history    []string // 新しい順
		a          string
	}{
		{"名前を省略したヤンクは積む", "ywwyw", []string{"two ", "one ", "U"}, "A"},
		{"名前を省略した削除と変更は積む", "dwcwX<Esc>", []string{"two", "one ", "U"}, "A"},
		{"名前を省略した x は積む", "x", []string{"o", "U"}, "A"},
		{"名前を指定したヤンクは a に書いて積む", `"ayw`, []string{"one ", "U"}, "one "},
		{"名前を指定した削除は a に書いて積む", `"adw`, []string{"one ", "U"}, "one "},
		{"大文字での追記は追記した後の全体を積む", `"Ayw`, []string{"Aone ", "U"}, "Aone "},
		{"_ は何も変えない", `"_dw"_yw`, []string{"U"}, "A"},
		{"マクロの記録は積まない", "qawq", []string{"U"}, "w"},
		{"マクロの記録の追記も積まない", "qAwq", []string{"U"}, "Aw"},
		{"貼り付けは履歴の順を変えない", `yw"apP`, []string{"one ", "U"}, "A"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := setup(t, "|one two three")
			s.registers.history = []Register{{Text: "U", filled: true}}
			s.registers.named[0] = Register{Text: "A", filled: true}
			feedKeys(s, tc.keys)
			if got := historyTexts(&s.registers); !slices.Equal(got, tc.history) {
				t.Errorf("履歴 = %q, want %q", got, tc.history)
			}
			if got, _ := s.registers.Get('a'); got.Text != tc.a {
				t.Errorf("a = %q, want %q", got.Text, tc.a)
			}
			if got, _ := s.registers.Get(0); got.Text != tc.history[0] {
				t.Errorf("無名 = %q, want 履歴の先頭 %q", got.Text, tc.history[0])
			}
		})
	}
}

// :d も名前を省略すれば履歴に積み、名前を指定すればそのレジスターに書いて積む。
//
// req: FR-51
func TestRegistersHistoryExDelete(t *testing.T) {
	s := setup(t, "|a\nb\nc")
	feedKeys(s, ":d<CR>:d b<CR>")
	if got := historyTexts(&s.registers); !slices.Equal(got, []string{"b", "a"}) {
		t.Errorf("履歴 = %q", got)
	}
	if got, _ := s.registers.Get('b'); got.Text != "b" || !got.Linewise {
		t.Errorf("b = %+v", got)
	}
}

// deleteToHistory が偽なら、名前を省略した削除と変更は履歴も無名のレジスターも変えない。
// 名前を指定した削除は、deleteToHistory によらず積む。
//
// req: FR-52
func TestRegistersDeleteToHistoryOff(t *testing.T) {
	s := setup(t, "|one two three\nfour")
	s.registers.SetConfig(RegisterConfig{DeleteToHistory: new(false)})
	feedKeys(s, "yw")
	feedKeys(s, "dwxcwX<Esc>")
	feedKeys(s, "j:d<CR>")
	if got := historyTexts(&s.registers); !slices.Equal(got, []string{"one "}) {
		t.Errorf("削除の後の履歴 = %q", got)
	}
	if got, _ := s.registers.Get(0); got.Text != "one " {
		t.Errorf("無名 = %q, want 直前のヤンク", got.Text)
	}
	feedKeys(s, `gg0"cdw`)
	if got := historyTexts(&s.registers); !slices.Equal(got, []string{"X ", "one "}) {
		t.Errorf("名前を指定した削除の後の履歴 = %q", got)
	}
	if got, _ := s.registers.Get('c'); got.Text != "X " {
		t.Errorf("c = %q", got.Text)
	}
}

// 履歴は historySize 件までで、超えたら最も古いものから捨てる。
//
// req: FR-53
func TestRegistersHistorySize(t *testing.T) {
	var r Registers
	r.SetConfig(RegisterConfig{HistorySize: 3})
	for _, s := range []string{"1", "2", "3", "4", "5"} {
		r.Set(0, Register{Text: s})
	}
	if got := historyTexts(&r); !slices.Equal(got, []string{"5", "4", "3"}) {
		t.Errorf("履歴 = %q", got)
	}
	r.SetConfig(RegisterConfig{HistorySize: 2})
	if got := historyTexts(&r); !slices.Equal(got, []string{"5", "4"}) {
		t.Errorf("件数を減らした後の履歴 = %q", got)
	}
	var d Registers
	for i := range DefaultHistorySize + 5 {
		d.Set(0, Register{Text: fmt.Sprint(i)})
	}
	if got := len(d.History()); got != DefaultHistorySize {
		t.Errorf("既定の件数 = %d", got)
	}
	var big Registers
	big.SetConfig(RegisterConfig{HistorySize: MaxHistorySize + 5})
	for i := range MaxHistorySize + 3 {
		big.Set(0, Register{Text: fmt.Sprint(i)})
	}
	if h := big.History(); len(h) != MaxHistorySize || h[0].Text != fmt.Sprint(MaxHistorySize+2) {
		t.Errorf("上限を超えた設定の件数 = %d, 先頭 = %q", len(h), h[0].Text)
	}
}

// Promote は、選んだ項目を先頭へ移し、同じ項目を 2 件にしない。先頭が変わったときだけ Pushes を増やす。
//
// req: FR-51
func TestRegistersPromote(t *testing.T) {
	s := setup(t, "|one two three")
	feedKeys(s, "ywwywwyw")
	r := &s.registers
	pushes := r.Pushes()
	if !r.Promote(2) {
		t.Fatal("Promote(2) が失敗した")
	}
	if got := historyTexts(r); !slices.Equal(got, []string{"one ", "three", "two "}) {
		t.Errorf("履歴 = %q", got)
	}
	if got, _ := r.Get(0); got.Text != "one " || r.Pushes() != pushes+1 {
		t.Errorf("無名 = %q, Pushes = %d", got.Text, r.Pushes())
	}
	if !r.Promote(0) || r.Pushes() != pushes+1 {
		t.Errorf("Promote(0) で Pushes が変わった: %d", r.Pushes())
	}
	if r.Promote(3) || r.Promote(-1) {
		t.Error("範囲の外の Promote が成功した")
	}
	feedKeys(s, "0p")
	if got := s.buf.Text(); got != "oone ne two three" {
		t.Errorf("移した後の p: text = %q", got)
	}
}

// 1 回の Ex コマンドの行の中の削除（:g/pat/d、:d|d）は履歴の 1 件として扱い、先頭は最後に消した行になる。
// 名前を指定したときも、そのレジスターは最後に消した行（大文字なら追記した全体）で、履歴は 1 件だけ増える。
//
// req: FR-51
func TestRegistersHistoryExGlobal(t *testing.T) {
	cases := []struct {
		cmd     string
		history []string
		a       string
	}{
		{":g/x/d<CR>", []string{"x3", "keep"}, "A"},
		{":3d|3d<CR>", []string{"x2", "keep"}, "A"},
		{":g/x/d a<CR>", []string{"x3", "keep"}, "x3"},
		{":g/x/d A<CR>", []string{"A\nx0\nx1\nx2\nx3", "keep"}, "A\nx0\nx1\nx2\nx3"},
		{":g/x/d _<CR>", []string{"keep"}, "A"},
	}
	for _, tc := range cases {
		t.Run(tc.cmd, func(t *testing.T) {
			s := setup(t, "x0\nkeep\nx1\nx2\nx3")
			s.registers.named[0] = Register{Text: "A", filled: true}
			feedKeys(s, "jyy")
			feedKeys(s, tc.cmd)
			if got := historyTexts(&s.registers); !slices.Equal(got, tc.history) {
				t.Errorf("履歴 = %q, want %q", got, tc.history)
			}
			if got, _ := s.registers.Get('a'); got.Text != tc.a {
				t.Errorf("a = %q, want %q", got.Text, tc.a)
			}
		})
	}
}

// maxEntryBytes を超えたテキストは履歴に積まずに無名のレジスターにだけ置き、積まなかったことを知らせる。
// 名前付きのレジスターには大きさによらず書く。次に履歴に積むと、上限を超えた無名のレジスターは捨てる。
//
// req: FR-53
func TestRegistersMaxEntryBytes(t *testing.T) {
	s := setup(t, "|abcdef gh")
	s.registers.SetConfig(RegisterConfig{MaxEntryBytes: 4})
	feedKeys(s, "yl")
	pushes := s.registers.Pushes()
	res := feedKeys(s, "yw")
	if msg := res[len(res)-1].Message; !msg.Warning || !strings.Contains(msg.Text, "積みませんでした") {
		t.Errorf("message = %+v", msg)
	}
	if got := historyTexts(&s.registers); !slices.Equal(got, []string{"a"}) {
		t.Errorf("履歴 = %q", got)
	}
	if s.registers.Pushes() != pushes {
		t.Errorf("上限を超えたテキストで履歴の先頭が変わった")
	}
	feedKeys(s, "$p")
	if got := s.buf.Text(); got != "abcdef ghabcdef " {
		t.Errorf("p は上限を超えた無名のレジスターを貼る: text = %q", got)
	}
	feedKeys(s, `0"ayw`)
	if got, _ := s.registers.Get('a'); got.Text != "abcdef " {
		t.Errorf("a = %q（名前付きのレジスターには書く）", got.Text)
	}
	feedKeys(s, "yl")
	if got, _ := s.registers.Get(0); got.Text != "a" {
		t.Errorf("積んだ後の無名 = %q（上限を超えた無名のレジスターは捨てる）", got.Text)
	}
	if s.registers.Pushes() != pushes+1 {
		t.Errorf("Pushes = %d, want %d", s.registers.Pushes(), pushes+1)
	}
}

// マクロとして記録したキーは、Vim と同じ生のテキストでレジスターに入り、キーの列へ戻せる。
//
// req: FR-04, FR-05
func TestRawText(t *testing.T) {
	keys := editcmd.MustParseKeys("ix<Tab><CR><BS><Esc><C-r>")
	text := rawText(keys)
	if text != "ix\t\r\x08\x1b\x12" {
		t.Errorf("rawText = %q", text)
	}
	if got := keysFromText(text); !reflect.DeepEqual(got, keys) {
		t.Errorf("keysFromText = %v, want %v", got, keys)
	}
	// 生の文字にできないキーは、Vim と同じ 0x80 で始まる内部の列で書き、テキストからも読み戻せる（FR-350）。
	up := editcmd.MustParseKeys("<Up>")
	if got := rawText(up); got != "\x80ku" {
		t.Errorf("rawText(<Up>) = %q", got)
	}
	if got := (Register{Text: "\x80ku"}).macroKeys(); !reflect.DeepEqual(got, up) {
		t.Errorf("macroKeys = %v", got)
	}
	// 行単位のレジスターを再生すると、最後に <CR> が付く。
	if got := (Register{Text: "x", Linewise: true}).macroKeys(); !reflect.DeepEqual(got, editcmd.MustParseKeys("x<CR>")) {
		t.Errorf("行単位の macroKeys = %v", got)
	}
}

// 特殊キーを含むマクロは、"ap で貼って "ay$ で取り込み直しても、記録した直後の @a と同じに再生する（#259）。
// 期待値は Vim 9.1（vim -Nu NONE -n --not-a-term）で同じキーを打って確かめた（2026-12-02）。
//
// req: FR-350
func TestMacroSpecialKeysThroughRegister(t *testing.T) {
	cases := []struct {
		name, rec, want string
	}{
		// issue の再現。記録した直後も取り込み直した後も、2 行目の b を x に替える。
		{"Del", "li<Del>x<Esc>", "axc def ghi"},
		{"Left と Right", "i<Right><Right>X<Left><Left>Y<Esc>", "aYbXc def ghi"},
		{"Home と End", "i<End>E<Home>H<Esc>", "Habc def ghiE"},
		// 設定の keymap でしか出ないキーと、修飾キーの付いたキー。Vim では <C-Left> を b、<F13> を w、<M-x> を x に割り当てて確かめた。
		{"修飾キーと F13", "$<C-Left>i[<Esc>0<F13><M-x>", "abc ef [ghi"},
	}
	km := defaultKeymap()
	for keys, id := range map[string]string{"<C-Left>": "word-prev", "<F13>": "word-next", "<M-x>": "delete-char"} {
		b, err := input.UserBinding(operationTable(), input.MapNormal, editcmd.MustParseKeys(keys), id)
		if err != nil {
			t.Fatal(err)
		}
		if err := km.Bind(b); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := setupKeymap(t, "|abc def ghi\nabc def ghi\nabc def ghi", km)
			feedKeys(s, "qa"+c.rec+"q")
			if got := s.line(0); got != c.want {
				t.Fatalf("記録した行 = %q, want %q", got, c.want)
			}
			feedKeys(s, "j0@a")
			if got := s.line(1); got != c.want {
				t.Errorf("記録した直後の @a = %q, want %q", got, c.want)
			}
			// 貼って、取り込み直して、貼った行を消す。
			feedKeys(s, `Go<Esc>"ap0"ay$dd`)
			feedKeys(s, "2j0@a")
			if got := s.line(2); got != c.want {
				t.Errorf("取り込み直した後の @a = %q, want %q", got, c.want)
			}
		})
	}
}
