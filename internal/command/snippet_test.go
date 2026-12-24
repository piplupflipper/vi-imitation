package command

import (
	"reflect"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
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
		s2.TakeOver(s)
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

// CharsBetween は、改行も 1 文字に数え、前へは負で返す。
//
// req: FR-495
func TestCharsBetween(t *testing.T) {
	s := New(newBuffer("aé\n\nあい"), nil)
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
