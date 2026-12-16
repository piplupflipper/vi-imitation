package command

import (
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
)

// ApplyInInsert は、インサートモードの今の入力と同じアンドゥの単位に編集を足す。入力の記録（. の対象）とマクロの記録には入れない。
// インサートモードを抜けた後の u 1 回で、打った文字と足した編集が一緒に戻る（FR-426）。
//
// req: FR-424, FR-426
func TestApplyInInsertJoinsUndo(t *testing.T) {
	s := setup(t, "one\n|")
	feedKeys(s, "qaifoo")
	ch, ok, err := s.ApplyInInsert([]buffer.Edit{{Range: buffer.Range{}, Text: "import\n"}})
	if err != nil || !ok || ch.After != s.buf.Version() {
		t.Fatalf("ApplyInInsert = %+v, %v, %v", ch, ok, err)
	}
	if got := s.PendingChanges(); len(got) != 1 || got[0].After != ch.After {
		t.Errorf("PendingChanges = %+v", got)
	}
	s.ShiftPositions(func(p buffer.Position) (buffer.Position, bool) {
		return buffer.Position{Line: p.Line + 1, Byte: p.Byte}, false
	})
	feedKeys(s, "bar<Esc>q")
	if got := s.buf.Text(); got != "import\none\nfoobar" {
		t.Fatalf("text = %q", got)
	}
	reg, _ := s.registers.Get('a')
	if want := "ifoobar\x1b"; reg.Text != want {
		t.Errorf("a = %q, want %q", reg.Text, want)
	}
	feedKeys(s, "u")
	if got := s.buf.Text(); got != "one\n" {
		t.Errorf("u の後 = %q", got)
	}
	// . は打った文字だけを入れ、足した編集は繰り返さない。
	feedKeys(s, ".")
	if got := s.buf.Text(); got != "one\nfoobar" {
		t.Errorf(". の後 = %q", got)
	}
	// ノーマルモードでは何もしない。
	if _, ok, _ := s.ApplyInInsert([]buffer.Edit{{Text: "x"}}); ok {
		t.Error("ノーマルモードで当てた")
	}
}

// InsertKeysUnrecorded は、Feed の外からキーをインサートモードのキーとして解釈し、マクロには記録せず、. の対象には入れる。
// DropRecordedTail は、記録の末尾が渡した列のときだけ取り除く（FR-425、FR-426）。
//
// req: FR-425, FR-426
func TestInsertKeysUnrecorded(t *testing.T) {
	s := setup(t, "|")
	cr := editcmd.Special(editcmd.CodeEnter)
	record := editcmd.MustParseKeys("<BS><BS>foobar")
	s.KeyHook = func(k editcmd.Key, insert bool) (bool, []editcmd.Key, error) {
		if insert && !s.Replaying() && k == cr {
			s.SubstituteKey(record, nil)
			return true, nil, nil
		}
		return false, nil, nil
	}
	feedKeys(s, "qaifo<CR>")
	if got := s.buf.Text(); got != "fo" {
		t.Fatalf("確定のキーの後 = %q", got)
	}
	res := s.InsertKeysUnrecorded(record)
	if len(res.Changes) == 0 || res.Err != nil {
		t.Fatalf("InsertKeysUnrecorded = %+v", res)
	}
	feedKeys(s, "x<Esc>q")
	if got := s.buf.Text(); got != "foobarx" {
		t.Fatalf("text = %q", got)
	}
	reg, _ := s.registers.Get('a')
	if want := "ifo\b\bfoobarx\x1b"; reg.Text != want {
		t.Errorf("a = %q, want %q", reg.Text, want)
	}
	// . は、カーソル（x の上）の前に、置き換えた後の文字列を入れる。
	feedKeys(s, ".")
	if got := s.buf.Text(); got != "foobarfoobarxx" {
		t.Errorf(". の後 = %q", got)
	}

	// 確定をやめたときは、置き換えた列を記録から取り除く。末尾が違えば取り除かない。
	s2 := setup(t, "|")
	s2.KeyHook = func(k editcmd.Key, insert bool) (bool, []editcmd.Key, error) {
		if insert && !s2.Replaying() && k == cr {
			s2.SubstituteKey(record, nil)
			return true, nil, nil
		}
		return false, nil, nil
	}
	feedKeys(s2, "qbifo<CR>")
	if s2.DropRecordedTail(editcmd.MustParseKeys("xyz")) {
		t.Error("末尾の違う列を取り除いた")
	}
	if !s2.DropRecordedTail(record) {
		t.Fatal("置き換えた列を取り除けない")
	}
	feedKeys(s2, "<Esc>q")
	reg, _ = s2.registers.Get('b')
	if want := "ifo\x1b"; reg.Text != want {
		t.Errorf("b = %q, want %q", reg.Text, want)
	}
	if s2.DropRecordedTail(record) {
		t.Error("記録していないのに取り除いた")
	}
}

// 行ごとの同時の入力（FR-141）の間は InsertingAtSites が真である。
func TestInsertingAtSites(t *testing.T) {
	s := setup(t, "|ab\ncd")
	feedKeys(s, "i")
	if s.InsertingAtSites() {
		t.Error("ふつうのインサートモードで真")
	}
	feedKeys(s, "<Esc>VjI")
	if !s.InsertingAtSites() {
		t.Error("ビジュアルモードの I の後で偽")
	}
}
