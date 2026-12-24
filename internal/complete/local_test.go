package complete

import (
	"strings"
	"testing"
)

// localOptions は、カーソルの前の語を打った語として、words のうち前方一致のものを Options.Local の候補にする規則である。
// 補完のキーで求めたときは、打った語が無くても全部返す。
func localOptions(words ...string) Options {
	return Options{FilterOnAnswer: true, Local: func(text string, at int, invoked bool) []Item {
		start := strings.LastIndexByte(text[:at], ' ') + 1
		if start == at && !invoked {
			return nil
		}
		var items []Item
		for i, w := range words {
			items = append(items, Item{Label: w, Start: start, End: at, Index: i})
		}
		return items
	}}
}

// Options.Local の候補は、答えを待たずに出し、答えの候補と 1 つの一覧にまとめて、その後ろに並べる。選んだ候補は答えが届いた後も
// 選んだままで、確定の範囲は今の中身の位置である。答えが失敗しても、Local の候補は残る。
//
// req: FR-492
func TestLocalItems(t *testing.T) {
	s := New(localOptions("alpha", "abc", "beta"), "", 0)
	if f, _ := s.AfterKey("a", 1, true); f != FollowRequest || labels(&s) != "alpha,abc" || !s.Shown("a", 1) || !s.Open() {
		t.Fatalf("打った後: %v, %q", f, labels(&s))
	}
	first := s.Menu().ID
	s.Key(key("<Tab>"), true)
	s.Key(key("<Tab>"), true)
	ask(t, &s, "a", 0, false, "ab", "axe")
	if m := s.Menu(); labels(&s) != "ab,axe,alpha,abc" || m.Selected != 3 || !m.Items[3].Local || m.Items[0].Local || m.ID == first {
		t.Fatalf("答えの後: %q, %+v", labels(&s), m)
	}
	// 「候補はすべて」の答えの後は、打ち足しても問い合わせず、両方を絞り込む。
	if f, _ := s.AfterKey("ab", 2, true); f != FollowFiltered || labels(&s) != "ab,abc" || s.Menu().Selected != 1 {
		t.Fatalf("打ち足した後: %v, %q", f, labels(&s))
	}
	if p := s.Accept(); !p.Item.Local || p.Item.Index != 1 || p.Start != 0 || p.At != 2 || p.End != 2 {
		t.Fatalf("Accept = %+v", p)
	}
	if s.Open() {
		t.Error("確定の後も開いている")
	}
	s.Seen("abc", 3)
	if f, _ := s.AfterKey("abc", 3, true); f != FollowNone || labels(&s) != "" {
		t.Errorf("入れた直後の中身で出した: %v, %q", f, labels(&s))
	}

	s = New(localOptions("alpha"), "", 0)
	s.AfterKey("a", 1, true)
	second := s.Menu().ID
	s.Request("a", 1, func(uint64) (func(), bool) { return nil, true })
	s.Key(key("<Tab>"), true)
	s.Settle(s.Seq())
	s.DropAnswer()
	if m := s.Menu(); labels(&s) != "alpha" || m.Selected != 0 {
		t.Errorf("答えが失敗した後: %q, %+v", labels(&s), m)
	}
	// 閉じてから出直した一覧は、番号で見分けられる。
	s.AfterKey("a ", 2, true)
	if labels(&s) != "" || s.Open() {
		t.Errorf("空白の後: %q", labels(&s))
	}
	s.AfterKey("a a", 3, true)
	if m := s.Menu(); labels(&s) != "alpha" || m.ID == second || m.Start != 2 {
		t.Errorf("出直した一覧: %q, %+v", labels(&s), m)
	}
	if f, _ := s.AfterKey("a a", 3, false); f != FollowClosed || s.Open() {
		t.Errorf("補完を受けなくなった後: %v", f)
	}
}

// 補完のキーで求めたときは、打った語が無くても Options.Local の候補を出し、答えが届いた後も残す。中身が変わったら、ふつうの判定に戻る。
// Options.Local が無ければ Invoke は何もせず、DropAnswer は一覧を閉じる。
//
// req: FR-492
func TestLocalInvoke(t *testing.T) {
	s := New(localOptions("alpha", "beta"), "", 0)
	s.Invoke("", 0)
	if labels(&s) != "alpha,beta" {
		t.Fatalf("求めた後: %q", labels(&s))
	}
	ask(t, &s, "", 0, true, "x")
	if labels(&s) != "x,alpha,beta" {
		t.Fatalf("答えの後: %q", labels(&s))
	}
	s.AfterKey("b", 1, true)
	if labels(&s) != "beta" {
		t.Errorf("打った後: %q", labels(&s))
	}

	s = New(Options{}, "", 0)
	s.Invoke("a", 1)
	if s.Open() {
		t.Error("Local が無いのに開いた")
	}
	ask(t, &s, "a", 0, false, "ab")
	s.DropAnswer()
	if s.Open() || labels(&s) != "" {
		t.Error("DropAnswer が閉じない")
	}
}
