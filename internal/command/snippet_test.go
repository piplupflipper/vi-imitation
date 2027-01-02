package command

import (
	"reflect"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command/target"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
)

// snippetHook は、インサートモードの <C-t> で edits を先頭から 1 つずつ行う KeyHook を付ける。
func snippetHook(s *State, edits ...SnippetEdit) {
	trigger := editcmd.MustParseKeys("<C-t>")[0]
	s.KeyHook = func(k editcmd.Key, insert bool) (bool, []editcmd.Key, error) {
		if !insert || s.Replaying() || k != trigger || len(edits) == 0 {
			return false, nil, nil
		}
		s.SubstituteSnippet(edits[0])
		edits = edits[1:]
		return true, nil, nil
	}
}

// 本文の挿入と入力位置の移動は、打った文字と 1 つのアンドゥの単位と 1 つのドットリピートの記録に入り、マクロ、書き直して取り込み直した
// マクロ、ドットリピートのどれも、自動インデントの設定に依らずに同じ本文を作る。
//
// req: FR-494, FR-495
func TestSnippetEditReplay(t *testing.T) {
	const body = "<b>\n    \tx é\n  </b>"
	edits := []SnippetEdit{
		{Before: 2, Text: body, Move: -7},   // x é の後ろ
		{After: 1, Move: 0},                 // 改行を消す（既定の文字列を消すのと同じ）
		{Move: -3},                          // x の前
		{Before: 0, Text: "z", Move: 4 + 1}, // 行をまたがずに後ろへ
	}
	s := setup(t, "  |one")
	snippetHook(s, edits...)
	feedKeys(s, "qaafo<C-t>S<C-t>T<C-t>U<C-t>V<Esc>q")
	const inserted = "<b>\n    \tx UzéST  V</b>"
	if got := s.buf.Text(); got != "  o"+inserted+"ne" {
		t.Fatalf("text = %q", got)
	}
	reg, _ := s.registers.Get('a')
	if got := editcmd.KeysString(keysFromText(reg.Text)); got != "afo<V-BS><V-BS><lt>b><V-CR><Space><Space><Space><Space><V-Tab>x<Space>é<V-CR><Space><Space><lt>/b>"+
		"<V-Left><V-Left><V-Left><V-Left><V-Left><V-Left><V-Left>S<V-Del>T<V-Left><V-Left><V-Left>Uz<V-Right><V-Right><V-Right><V-Right><V-Right>V<Esc>" {
		t.Errorf("記録 = %s", got)
	}
	feedKeys(s, "u")
	if got := s.buf.Text(); got != "  one" {
		t.Errorf("u の後 = %q", got)
	}

	// 別の行で、ドットリピート、マクロ、テキストから読んだマクロ、マクロの中のドットリピート。
	for name, play := range map[string]func(s *State){
		".":  func(s *State) { feedKeys(s, ".") },
		"@a": func(s *State) { feedKeys(s, "@a") },
		"テキストから": func(s *State) {
			r, _ := s.registers.Get('a')
			s.registers.Set('b', Register{Text: r.Text})
			feedKeys(s, "@b")
		},
		"マクロの中の .": func(s *State) {
			r, _ := s.registers.Get('a')
			s.registers.Set('b', Register{Text: r.Text + "uFo."})
			feedKeys(s, "@b")
		},
	} {
		s2 := setup(t, "\t\t|one")
		s2.Attach(s.Shared)
		play(s2)
		if got := s2.buf.Text(); got != "\t\to"+inserted+"ne" {
			t.Errorf("%s = %q, want %q", name, got, "\t\to"+inserted+"ne")
		}
	}
}

// カーソルキーで入力を区切った後の入力位置の移動は、新しい入力を始めない（続けて打った文字だけが . の対象になる）。
//
// req: FR-495
func TestSnippetMoveAfterArrow(t *testing.T) {
	s := setup(t, "|")
	snippetHook(s, SnippetEdit{Text: "a\nbc", Move: -4}, SnippetEdit{Move: 3})
	feedKeys(s, "i<C-t>x<Left><C-t>Y<Esc>")
	if got := s.buf.Text(); got != "xa\nYbc" {
		t.Fatalf("text = %q", got)
	}
	feedKeys(s, ".")
	if got := s.buf.Text(); got != "xa\nYYbc" {
		t.Errorf(". の後 = %q", got)
	}
}

// バッファの端では動かない。同時の入力（FR-141）の間に動いたら、同時の入力を終える。
//
// req: FR-495
func TestSnippetMoveEdges(t *testing.T) {
	s := setup(t, "|ab")
	feedKeys(s, "i<V-Left><V-Right><V-Right><V-Right>c<Esc>")
	if got := s.buf.Text(); got != "abc" {
		t.Errorf("text = %q", got)
	}
}

// <V-BS> は、字下げの設定に依らず、いつもカーソルの前の 1 符号位置だけを消す。その場の挿入、マクロ、ドットリピートのどれでも、
// 置き換える範囲の外の文字を消さない。
//
// req: FR-494
func TestVerbatimBackspace(t *testing.T) {
	for _, tt := range []struct {
		name, text string
		before     int
		want       string
	}{
		{"字下げの中", "top\n    |.", 1, "top\n   [x]."},
		{"字下げと文字", "top\n    ab|.", 4, "top\n  [x]."},
		{"タブ文字の字下げ", "top\n\t\t|.", 1, "top\n\t[x]."},
		{"文字の間の空白", "a b    c|d", 3, "a b  [x]d"},
		{"多バイト文字と結合文字", "あe\u0301い|.", 2, "あe[x]."},
		{"全角の空白", "　　|.", 1, "　[x]."},
		{"行頭では改行", "ab\n|cd", 1, "ab[x]cd"},
		{"バッファの先頭", "|ab", 2, "[x]ab"},
	} {
		for cfg := range indentConfigs {
			t.Run(tt.name+"/"+cfg, func(t *testing.T) {
				ed := SnippetEdit{Before: tt.before, Text: "[x]"}
				live := setupIndent(t, cfg, true, tt.text)
				snippetHook(live, ed)
				feedKeys(live, "i<C-t><Esc>")
				if got := live.buf.Text(); got != tt.want {
					t.Errorf("その場 = %q, want %q", got, tt.want)
				}
				keys := setupIndent(t, cfg, true, tt.text)
				feedKeys(keys, "i"+editcmd.KeysString(SnippetKeys(ed))+"<Esc>")
				if got := keys.buf.Text(); got != tt.want {
					t.Errorf("記録のキー = %q, want %q", got, tt.want)
				}
				dot := setupIndent(t, cfg, true, tt.text)
				at := dot.Cursor()
				dot.Attach(live.Shared)
				dot.SetCursor(at)
				feedKeys(dot, ".")
				if got := dot.buf.Text(); got != tt.want {
					t.Errorf(". = %q, want %q", got, tt.want)
				}
			})
		}
	}
}

// countColumns は、表示の列を数えた回数を数える Columns である。
type countColumns struct {
	target.Columns
	n *int
}

func (c countColumns) Column(l int, line string, b int) int {
	*c.n++
	return c.Columns.Column(l, line, b)
}

// 望みの列は、動く文字の数に依らず、動き終えてから 1 回だけ数える。移動の後の <Up> と <Down>、抜けた後の j と k の列は、
// 1 文字ずつ動いたとき（マクロに記録したキー）と同じである。
//
// req: FR-495
func TestSnippetMoveWant(t *testing.T) {
	count := func(size int) int {
		n := 0
		s := setup(t, "|")
		s.Columns = countColumns{Columns: s.columns(), n: &n}
		snippetHook(s, SnippetEdit{Text: strings.Repeat("a", size), Move: -size}, SnippetEdit{Move: size})
		feedKeys(s, "i<C-t>")
		n = 0
		feedKeys(s, "<C-t>")
		return n
	}
	if a, b := count(10), count(2000); a != b || a == 0 {
		t.Errorf("列を数えた回数が、動く文字の数で変わる: %d と %d", a, b)
	}

	const text = "0123456789\nab\n0\t23456789\n|"
	for _, arrow := range []string{"", "<Left>"} { // カーソルキーで入力を区切った後の移動も同じ
		for _, move := range []int{-1, -3, -8, -12, -14, -20} {
			for _, after := range []string{"<Up>Z", "<Down>Z", "<Up><Up>Z", "<Esc>kiZ", "<Esc>jiZ", "<Esc>kkiZ"} {
				live := setup(t, text)
				snippetHook(live, SnippetEdit{Text: "xy", Move: 0}, SnippetEdit{Move: move})
				feedKeys(live, "i<C-t>"+arrow+"<C-t>"+after)
				one := setup(t, text)
				feedKeys(one, "ixy"+arrow+editcmd.KeysString(SnippetKeys(SnippetEdit{Move: move}))+after)
				if a, b := live.buf.Text(), one.buf.Text(); a != b || live.Cursor() != one.Cursor() {
					t.Errorf("%s %d %s: まとめて動く %q、1 文字ずつ %q", arrow, move, after, a, b)
				}
			}
		}
	}
}

// CharsBetween は、改行も 1 文字に数え、前へは負で返す。
//
// req: FR-495
func TestCharsBetween(t *testing.T) {
	s := New(newBuffer("aé\n\nあい"), nil, testOperations)
	a, b := buffer.Position{Line: 0, Byte: 1}, buffer.Position{Line: 2, Byte: 3}
	if got := s.CharsBetween(a, b); got != 4 {
		t.Errorf("CharsBetween = %d", got)
	}
	if got := s.CharsBetween(b, a); got != -4 {
		t.Errorf("CharsBetween（逆） = %d", got)
	}
}

// ModVerbatim のキーは、レジスターのテキストと往復する。
//
// req: FR-350, FR-494
func TestVerbatimKeysRoundTrip(t *testing.T) {
	keys := editcmd.MustParseKeys("a<V-CR><V-Tab><V-BS><V-Del><V-Left><V-Right>b<CR><C-Left>")
	if got := keysFromText(rawText(keys)); !reflect.DeepEqual(got, keys) {
		t.Errorf("往復 = %s", editcmd.KeysString(got))
	}
	// 付けられないキーの前のビットは読み飛ばす。
	if got := keysFromText("\x80\xfc\x01x"); !reflect.DeepEqual(got, editcmd.MustParseKeys("x")) {
		t.Errorf("付けられないキー = %s", editcmd.KeysString(got))
	}
}
