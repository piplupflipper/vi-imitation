package fold

import (
	"math/rand/v2"
	"slices"
	"testing"
)

// spansOf は、使っている範囲を始まりの行の順に返す。
func spansOf(t *Table) []Span {
	var out []Span
	for _, it := range t.items {
		out = append(out, it.Span)
	}
	return out
}

// 契約に合わない範囲（1 行の範囲、始まりの行が同じ 2 つ目、前の範囲と入れ子にならずに行を分け合う範囲）を捨て、バッファの外の行を切る。
//
// req: FR-464
func TestSetDropsInvalid(t *testing.T) {
	tb := &Table{}
	tb.Set("x", []Span{{0, 10}, {3, 4}, {2, 6}, {2, 5}, {4, 8}, {6, 10}, {9, 12}, {10, 14}, {18, 40}, {30, 40}}, 20)
	want := []Span{{0, 10}, {2, 6}, {6, 10}, {10, 14}, {18, 20}}
	if got := spansOf(tb); !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	// 別の拡張機能の範囲も同じ決まりで、始まりの行が同じなら ID の順で前のものを使う。
	tb.Set("a", []Span{{0, 12}, {15, 17}}, 20)
	want = []Span{{0, 12}, {2, 6}, {6, 10}, {15, 17}, {18, 20}}
	if got := spansOf(tb); !slices.Equal(got, want) {
		t.Errorf("2 つの拡張機能: got %v, want %v", got, want)
	}
	tb.Remove("a")
	want = []Span{{0, 10}, {2, 6}, {6, 10}, {10, 14}, {18, 20}}
	if got := spansOf(tb); !slices.Equal(got, want) {
		t.Errorf("消した後: got %v, want %v", got, want)
	}
}

// 新しい一覧は、始まりの行が同じ範囲に開閉の状態を引き継ぐ。閉じた範囲が一覧に無ければ、入れ子になるか重ならない間は閉じたまま残し、
// 開いた後の次の一覧で消す。空の一覧は、閉じた範囲も消す。
//
// req: FR-464
func TestSetInheritsClosed(t *testing.T) {
	tb := &Table{}
	tb.Set("x", []Span{{0, 4}, {5, 9}, {10, 14}}, 20)
	tb.Close(0, 1)
	tb.Close(10, 1)
	tb.Set("x", []Span{{0, 5}, {5, 9}, {10, 14}}, 20)
	if got, want := mask(tb, 20), "#----.....#---......"; got != want {
		t.Errorf("引き継ぎ: got %s, want %s", got, want)
	}
	// 10 行目からの範囲が一覧に無い。外側の範囲と入れ子になる。
	tb.Set("x", []Span{{0, 5}, {8, 18}, {11, 13}}, 20)
	if got, want := mask(tb, 20), "#----.....#---......"; got != want {
		t.Errorf("一覧に無い閉じた範囲: got %s, want %s", got, want)
	}
	// 新しい一覧の範囲と行を分け合えば、開く。
	tb.Set("x", []Span{{0, 5}, {12, 16}}, 20)
	if got, want := mask(tb, 20), "#----..............."; got != want {
		t.Errorf("重なる閉じた範囲: got %s, want %s", got, want)
	}
	// 一覧に無い範囲も、開いた後に閉じ直せる。開いているうちに次の一覧が届けば消える。
	tb.Set("x", []Span{{8, 12}}, 20)
	tb.Open(0, 1)
	if !tb.Close(0, 1) {
		t.Error("開いた範囲を閉じ直せない")
	}
	tb.Open(0, 1)
	tb.Set("x", []Span{{8, 12}}, 20)
	if tb.Close(0, 1) {
		t.Error("開いた範囲が、次の一覧の後も残っている")
	}
	tb.Close(8, 1)
	tb.Set("x", nil, 20)
	if !tb.Empty() || tb.Folded() {
		t.Error("空の一覧で消えない")
	}
}

// 編集でずらした後も開閉の状態を保ち、2 行に満たなくなった範囲は使わず、行が戻れば使う。
//
// req: FR-464
func TestShiftKeepsState(t *testing.T) {
	tb := &Table{}
	tb.Set("x", []Span{{2, 6}, {8, 12}}, 20)
	tb.Close(2, 1)
	gen := tb.Gen()
	tb.Shift(func(s, e int) (int, int) { return s, e })
	if tb.Gen() != gen {
		t.Error("変わらないずらしで世代が進んだ")
	}
	tb.Shift(func(s, e int) (int, int) { return s + 1, e + 1 })
	if got, want := mask(tb, 14), "...#---......."; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	tb.Shift(func(s, e int) (int, int) { return s, min(e, 4) })
	if tb.Folded() {
		t.Error("1 行になった範囲が閉じている")
	}
	tb.Shift(func(s, e int) (int, int) { return s, e + 3 })
	if s, ok := tb.ClosedAt(4); !ok || s != (Span{3, 7}) {
		t.Errorf("行が戻った範囲 = %v, %v", s, ok)
	}
	// 1 行になっている間に、中の行を置き換えた後の一覧が届いても、閉じたままにする。
	tb.Shift(func(s, e int) (int, int) { return s, min(e, 4) })
	tb.Set("x", []Span{{3, 9}}, 20)
	if s, ok := tb.ClosedAt(4); !ok || s != (Span{3, 9}) {
		t.Errorf("中の行を置き換えた後の範囲 = %v, %v", s, ok)
	}
}

// 編集で始まりの行が重なった範囲のうち、2 行以上の範囲があればその状態を引き継ぐ。無ければ、すべて閉じていたときだけ閉じる。
//
// req: FR-464
func TestSetSharedStart(t *testing.T) {
	spans := []Span{{0, 4}, {5, 9}, {10, 14}}
	for _, tc := range []struct {
		name   string
		closed []int
		to     map[int]Span // 始まりの行ごとの、ずらした後の範囲
		want   string
	}{
		{"上の閉じた範囲が空で、下の開いた範囲が来た", []int{0}, map[int]Span{0: {0, 0}, 5: {0, 4}, 10: {5, 9}}, "...................."},
		{"上の開いた範囲が空で、下の閉じた範囲が来た", []int{5}, map[int]Span{0: {0, 0}, 5: {0, 4}, 10: {5, 9}}, "#---................"},
		{"すべて空で、上だけが閉じていた", []int{0}, map[int]Span{0: {0, 1}, 5: {0, 0}, 10: {0, 0}}, "...................."},
		{"すべて空で、下だけが閉じていた", []int{5, 10}, map[int]Span{0: {0, 1}, 5: {0, 0}, 10: {0, 0}}, "...................."},
		{"すべて空で、間だけが開いていた", []int{0, 10}, map[int]Span{0: {0, 1}, 5: {0, 0}, 10: {0, 0}}, "...................."},
		{"すべて空で、すべて閉じていた", []int{0, 5, 10}, map[int]Span{0: {0, 1}, 5: {0, 0}, 10: {0, 0}}, "#---................"},
		{"1 つだけが空で、閉じていた", []int{0}, map[int]Span{0: {0, 1}, 5: {5, 9}, 10: {10, 14}}, "#---................"},
		{"上の 2 つが空で状態が違い、下の閉じた範囲が来た", []int{0, 10}, map[int]Span{0: {0, 1}, 5: {0, 0}, 10: {0, 4}}, "#---................"},
	} {
		tb := &Table{}
		tb.Set("x", spans, 20)
		for _, l := range tc.closed {
			tb.Close(l, 1)
		}
		tb.Shift(func(s, _ int) (int, int) { return tc.to[s].Start, tc.to[s].End })
		tb.Set("x", []Span{{0, 4}, {5, 9}}, 20)
		if got := mask(tb, 20); got != tc.want {
			t.Errorf("%s: got %s, want %s", tc.name, got, tc.want)
		}
	}
}

// 世代の番号は、画面に 1 行で出す閉じた範囲の並びが変わったときだけ変わる。閉じた範囲が無ければ、範囲の無い表と同じ 0 である。
//
// req: FR-465
func TestGenFollowsClosedLines(t *testing.T) {
	tb := &Table{}
	spans := []Span{{0, 10}, {2, 6}, {12, 16}}
	tb.Set("x", spans, 20)
	tb.Set("x", spans[:2], 20)
	if tb.Gen() != 0 {
		t.Errorf("開いた範囲だけの Gen = %d, want 0", tb.Gen())
	}
	tb.Close(0, 1)
	gen := tb.Gen()
	if gen == 0 {
		t.Error("閉じた後の Gen = 0")
	}
	tb.Set("x", spans, 20)
	tb.CloseRecursive(2)
	if tb.Gen() != gen {
		t.Error("開いた範囲と、閉じた範囲の中の範囲を変えただけで Gen が変わった")
	}
	tb.Close(12, 1)
	if tb.Gen() == gen {
		t.Error("別の範囲を閉じても Gen が変わらない")
	}
	// 同じ描画の間に開いて別の範囲を閉じても、前の並びと見分ける。
	gen = tb.Gen()
	tb.OpenAll()
	if tb.Gen() != 0 {
		t.Errorf("すべて開いた後の Gen = %d, want 0", tb.Gen())
	}
	tb.Close(12, 1)
	if tb.Gen() == gen || tb.Gen() == 0 {
		t.Error("違う並びの Gen が同じ")
	}
}

// zR と zM は、編集で 2 行に満たなくなって使っていない範囲の状態も変える。アンドゥで行が戻ったときに、閉じ直したり開いたりしない。
//
// req: FR-464, FR-467
func TestSetAllUnusedRange(t *testing.T) {
	tb := &Table{}
	tb.Set("x", []Span{{0, 4}, {8, 12}}, 20)
	tb.Close(0, 1)
	shrink := func(s, e int) (int, int) { return s, min(e, 1+s) }
	grow := func(s, e int) (int, int) { return s, e + 3 }
	tb.Shift(shrink)
	tb.OpenAll()
	tb.Shift(grow)
	if got, want := mask(tb, 20), "...................."; got != want {
		t.Errorf("zR の後に戻した範囲: %s, want %s", got, want)
	}
	tb.Shift(shrink)
	tb.CloseAll()
	tb.Shift(grow)
	if got, want := mask(tb, 20), "#---....#---........"; got != want {
		t.Errorf("zM の後に戻した範囲: %s, want %s", got, want)
	}
}

// 見えている行の番号（Index、Line、Count、Next、Prev）が、隠した行を 1 行ずつ数えた結果と同じになる。
//
// req: FR-465
func TestIndexMatchesCounting(t *testing.T) {
	rng := rand.New(rand.NewPCG(763, 1)) //nolint:gosec // テストの入力を作るだけで、暗号には使わない
	for range 300 {
		lines := 1 + rng.IntN(60)
		var spans []Span
		for range rng.IntN(20) {
			s := rng.IntN(lines)
			spans = append(spans, Span{s, s + 2 + rng.IntN(12)})
		}
		tb := &Table{}
		tb.Set("x", spans, lines)
		for range rng.IntN(20) {
			tb.Close(rng.IntN(lines), 1+rng.IntN(2))
		}
		m := mask(tb, lines)
		var visible []int // 見えている行
		for l, c := range m {
			if c != '-' {
				visible = append(visible, l)
			}
		}
		if got := tb.Count(lines); got != len(visible) {
			t.Fatalf("%s: Count = %d, want %d", m, got, len(visible))
		}
		at := -1
		for l, c := range m {
			if c != '-' {
				at++
			}
			next, prev := lines, -1
			if at+1 < len(visible) {
				next = visible[at+1]
			}
			if at > 0 {
				prev = visible[at-1]
			}
			if tb.Index(l) != at || tb.Head(l) != visible[at] || tb.Next(l) != next || tb.Prev(l) != prev {
				t.Fatalf("%s 行 %d: Index %d Head %d Next %d Prev %d, want %d %d %d %d",
					m, l, tb.Index(l), tb.Head(l), tb.Next(l), tb.Prev(l), at, visible[at], next, prev)
			}
		}
		for i, l := range visible {
			if tb.Line(i) != l {
				t.Fatalf("%s: Line(%d) = %d, want %d", m, i, tb.Line(i), l)
			}
		}
		if tb.Line(len(visible)) != lines || tb.Index(lines) != len(visible) {
			t.Fatalf("%s: 行の数の先 Line = %d Index = %d", m, tb.Line(len(visible)), tb.Index(lines))
		}
	}
}

// nil の表は、範囲の無い表として働く。
func TestNilTable(t *testing.T) {
	var tb *Table
	if !tb.Empty() || tb.Folded() || tb.Index(3) != 3 || tb.Line(3) != 3 || tb.Count(5) != 5 || tb.Next(2) != 3 || tb.Prev(2) != 1 ||
		tb.Head(4) != 4 || tb.Gen() != 0 || tb.Close(0, 1) || tb.Open(0, 1) || tb.Toggle(0, 1) || tb.Range(0, 3, true, false) || tb.Reveal(1) {
		t.Error("nil の表の答えが違う")
	}
	tb.CloseAll()
	tb.OpenAll()
	tb.Shift(func(s, e int) (int, int) { return s, e })
}
