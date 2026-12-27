package fold

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

// fakeRows は、テストの RowMap である。画面の行ごとの行の番号（詰め物なら -1）と、塊に入るかを、1 行ずつ持つ。
type fakeRows struct {
	line    []int
	changed []bool
}

func (r fakeRows) Row(line int) int {
	if i := slices.Index(r.line, line); i >= 0 {
		return i
	}
	return len(r.line) + line
}

func (r fakeRows) LinesIn(first, end int) (start, stop int) {
	for _, l := range r.line[:first] {
		if l >= 0 {
			start = l + 1
		}
	}
	stop = start
	for _, l := range r.line[first:min(end, len(r.line))] {
		if l >= 0 {
			stop = l + 1
		}
	}
	return start, stop
}

func (r fakeRows) Changed(first, end int) int {
	n := 0
	for _, c := range r.changed[first:min(end, len(r.changed))] {
		if c {
			n++
		}
	}
	return n
}

// fakeDiff は、両側の画面の行を、1 行ずつ 1 文字で書いた a と b から、両側の RowMap を作る。"-" は詰め物、"=" は両側で同じ行、
// ほかの文字は違う行である。
func fakeDiff(a, b string) (ra, rb fakeRows) {
	side := func(s string) fakeRows {
		r, n := fakeRows{}, 0
		for i := range len(s) {
			l := -1
			if s[i] != '-' {
				l = n
				n++
			}
			r.line = append(r.line, l)
			r.changed = append(r.changed, a[i] != '=' || b[i] != '=')
		}
		return r
	}
	return side(a), side(b)
}

// pairTest は、両側の画面の行と範囲から作った、見比べの間の表の組である。
type pairTest struct {
	t *testing.T
	*Pair
	n [2]int // 両側の行の数
}

// newPairTest は、画面の行 a、b と、両側の範囲 sa、sb の組を作る。
func newPairTest(t *testing.T, a, b string, sa, sb []Span) *pairTest {
	t.Helper()
	ta, tb := &Table{}, &Table{}
	na, nb := len(a)-strings.Count(a, "-"), len(b)-strings.Count(b, "-")
	ta.Set("x", sa, na)
	tb.Set("x", sb, nb)
	p := NewPair(ta, tb, nil)
	ra, rb := fakeDiff(a, b)
	p.SetRows(ra, rb)
	return &pairTest{t: t, Pair: p, n: [2]int{na, nb}}
}

// check は、両側の行ごとの見え方（mask）が a と b で、閉じた範囲が隠した変更の行の数が両側で changed かを確かめる。
func (p *pairTest) check(what, a, b string, changed ...int) {
	p.t.Helper()
	if ga, gb := mask(p.Table(0), p.n[0]), mask(p.Table(1), p.n[1]); ga != a || gb != b {
		p.t.Errorf("%s: %s と %s, want %s と %s", what, ga, gb, a, b)
	}
	for side := range 2 {
		for _, h := range p.Table(side).heads {
			g, _ := p.GroupAt(p.maps[side].Row(h.Start))
			if i := slices.Index(p.Groups(), g); i < len(changed) && p.Table(side).Changed(h.Start) != changed[i] {
				p.t.Errorf("%s: 側 %d の %v の変更の行 = %d, want %d", what, side, h.Span, p.Table(side).Changed(h.Start), changed[i])
			}
		}
	}
}

// 片側で閉じるか開くと、もう片側の対応する行も同時に閉じるか開く。両側の範囲の終わりが違えば、下のほうまでを隠す。
// もう片側に行が無ければ隠すものは無く、残る画面の行が詰め物なら、隠した中の最初の行が残る。
//
// req: FR-507, FR-508
func TestPairToggle(t *testing.T) {
	type op struct {
		side      int
		key       string
		line, cnt int
	}
	for _, tc := range []struct {
		name    string
		a, b    string
		sa, sb  []Span
		ops     []op
		ma, mb  string
		changed []int
	}{
		{
			name: "両側にある範囲を A で閉じる", a: "======", b: "======", sa: []Span{{1, 4}}, sb: []Span{{1, 4}},
			ops: []op{{0, "zc", 2, 1}}, ma: ".#--..", mb: ".#--..", changed: []int{0},
		},
		{
			name: "A で閉じて B で開く", a: "======", b: "======", sa: []Span{{1, 4}}, sb: []Span{{1, 4}},
			ops: []op{{0, "za", 2, 1}, {1, "za", 1, 1}}, ma: "......", mb: "......",
		},
		{
			name: "末尾に行を足した関数", a: "=x==--==", b: "=y==++==", sa: []Span{{0, 4}}, sb: []Span{{0, 6}},
			ops: []op{{0, "zc", 0, 1}}, ma: "#---..", mb: "#-----..", changed: []int{3},
		},
		{
			name: "A だけにある関数", a: "=+++=", b: "=---=", sa: []Span{{1, 4}},
			ops: []op{{0, "zc", 1, 1}}, ma: ".#--.", mb: "..", changed: []int{2},
		},
		{
			name: "残る行が B で詰め物", a: "=++==", b: "=--==", sa: []Span{{1, 5}},
			ops: []op{{0, "zc", 1, 1}}, ma: ".#---", mb: ".#-", changed: []int{1},
		},
		{
			name: "B に残る行だけがある", a: "=++=", b: "=--=", sa: []Span{{1, 4}},
			ops: []op{{0, "zc", 1, 1}}, ma: ".#--", mb: ".#", changed: []int{1},
		},
		{
			name: "B の残る行から、A だけの範囲を開く", a: "=++=", b: "=--=", sa: []Span{{1, 4}},
			ops: []op{{0, "zc", 1, 1}, {1, "zo", 1, 1}}, ma: "....", mb: "..",
		},
		{
			name: "交わる範囲を閉じると、先に閉じていたほうを開く", a: "======", b: "======", sa: []Span{{0, 4}}, sb: []Span{{2, 6}},
			ops: []op{{0, "zc", 0, 1}, {1, "zc", 5, 1}}, ma: "..#---", mb: "..#---",
		},
		{
			name: "逆の順に閉じる", a: "======", b: "======", sa: []Span{{0, 4}}, sb: []Span{{2, 6}},
			ops: []op{{1, "zc", 5, 1}, {0, "zc", 0, 1}}, ma: "#---..", mb: "#---..",
		},
		{
			name: "交わる範囲の zM は、上から始まるほうを閉じる", a: "======", b: "======", sa: []Span{{0, 4}}, sb: []Span{{2, 6}},
			ops: []op{{1, "zM", 0, 1}}, ma: "#---..", mb: "#---..",
		},
		{
			name: "zR", a: "======", b: "======", sa: []Span{{0, 4}}, sb: []Span{{4, 6}},
			ops: []op{{1, "zM", 0, 1}, {0, "zR", 0, 1}}, ma: "......", mb: "......",
		},
		{
			// A の次の関数が、B の関数の末尾と同じ画面の行にある。下のほうまでを隠すと、A の次の関数も隠れる。
			name: "先に終わる側の、範囲の次の行は隠さない", a: "=xxxx=", b: "=yyyy=", sa: []Span{{0, 3}, {3, 6}}, sb: []Span{{0, 5}},
			ops: []op{{0, "zM", 0, 1}}, ma: "#--#--", mb: "#--#--", changed: []int{2, 1},
		},
		{
			name: "隠さずに残した末尾の行の za は開く", a: "=xxxx=", b: "=yyyy=", sa: []Span{{0, 3}, {3, 6}}, sb: []Span{{0, 6}, {1, 5}},
			ops: []op{{0, "zc", 0, 1}, {1, "za", 5, 1}}, ma: "......", mb: "......",
		},
		{
			name: "範囲の次の行の手前の詰め物は隠す", a: "=x--x=", b: "=yyyy=", sa: []Span{{0, 2}, {2, 4}}, sb: []Span{{0, 5}},
			ops: []op{{1, "zc", 0, 1}}, ma: "#-..", mb: "#---..", changed: []int{3},
		},
		{
			name: "ファイルの最後の関数の末尾に足した行", a: "=x--", b: "=yyy", sa: []Span{{0, 2}}, sb: []Span{{0, 4}},
			ops: []op{{0, "zc", 0, 1}}, ma: "#-", mb: "#---", changed: []int{3},
		},
		{
			name: "閉じた行の zc は、1 つ外を閉じる", a: "======", b: "======", sa: []Span{{0, 6}, {1, 4}}, sb: []Span{{1, 4}},
			ops: []op{{1, "zc", 2, 1}, {0, "zc", 1, 1}}, ma: "#-----", mb: "#-----",
		},
		{
			name: "zC と zO", a: "=======", b: "=======", sa: []Span{{0, 7}, {1, 5}, {2, 4}}, sb: []Span{{1, 5}},
			ops: []op{{0, "zC", 3, 1}, {1, "zo", 0, 1}}, ma: ".#---..", mb: ".#---..",
		},
		{
			name: "zO は中もすべて開く", a: "=======", b: "=======", sa: []Span{{0, 7}, {1, 5}, {2, 4}}, sb: []Span{{1, 5}},
			ops: []op{{0, "zC", 3, 1}, {1, "zO", 0, 1}, {0, "zc", 0, 1}, {0, "zo", 0, 1}}, ma: ".......", mb: ".......",
		},
		{
			name: "回数", a: "=======", b: "=======", sa: []Span{{0, 7}, {1, 5}, {2, 4}},
			ops: []op{{0, "zc", 2, 2}}, ma: ".#---..", mb: ".#---..",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newPairTest(t, tc.a, tc.b, tc.sa, tc.sb)
			for _, o := range tc.ops {
				if !runKey(p.Table(o.side), o.key, o.line, -1, o.cnt) && o.key != "zM" && o.key != "zR" {
					t.Errorf("%+v: 範囲が無い", o)
				}
			}
			p.check("操作の後", tc.ma, tc.mb, tc.changed...)
		})
	}
}

// 片側に残した末尾の中でも、内側の範囲を za と zc で開閉できる。内側に範囲が無い行の za は、閉じた関数を開く。
// 選択の zc は、閉じた関数の残った末尾を数え終えたものとし、中の範囲を続けて閉じない。
//
// B の関数は 0 行目から 7 行目までで、A の関数は 2 行目で終わり、3 行目が次の行なので、B の 3 行目から後ろが残る。中の for は、inside では残った
// 末尾の中に、crossing では関数の終わりをまたいで置く。
//
// req: FR-507
func TestPairShownTail(t *testing.T) {
	const a, b = "=xxxxxx=", "=yyyyyy="
	sa, inside, crossing := []Span{{0, 3}}, []Span{{0, 8}, {4, 7}}, []Span{{0, 8}, {2, 6}}
	type op struct {
		key           string
		line, to, cnt int
	}
	for _, tc := range []struct {
		name string
		sb   []Span
		ops  []op
		want string // B の見え方
	}{
		{"関数だけを閉じる", inside, []op{{"zc", 0, -1, 1}}, "#--....."},
		{"末尾の中の for を za で閉じる", inside, []op{{"zc", 0, -1, 1}, {"za", 5, -1, 1}}, "#--.#--."},
		{"続けて za で開く", inside, []op{{"zc", 0, -1, 1}, {"za", 5, -1, 1}, {"za", 4, -1, 1}}, "#--....."},
		{"もう一度 za で閉じる", inside, []op{{"zc", 0, -1, 1}, {"za", 5, -1, 1}, {"za", 4, -1, 1}, {"za", 4, -1, 1}}, "#--.#--."},
		{"末尾の中の for を zc で閉じる", inside, []op{{"zc", 0, -1, 1}, {"zc", 6, -1, 1}}, "#--.#--."},
		{"zM の後に開いた for を閉じる", inside, []op{{"zM", 0, -1, 1}, {"za", 4, -1, 1}, {"za", 4, -1, 1}}, "#--.#--."},
		{"for の外の行の za は関数を開く", inside, []op{{"zc", 0, -1, 1}, {"za", 7, -1, 1}}, "........"},
		{"for の外の行の zc は何も変えない", inside, []op{{"zc", 0, -1, 1}, {"zc", 7, -1, 1}}, "#--....."},
		{"選択の zc は関数だけを閉じる", inside, []op{{"zc", 0, 7, 1}}, "#--....."},
		{"末尾だけの選択の zc も、1 つの範囲だけを閉じる", inside, []op{{"zc", 3, 7, 1}}, "#--....."},
		{"またぐ for を za で閉じると、関数を開く", crossing, []op{{"zc", 0, -1, 1}, {"za", 4, -1, 1}}, "..#---.."},
		{"またぐ for を zc で閉じると、関数を開く", crossing, []op{{"zc", 0, -1, 1}, {"zc", 4, -1, 1}}, "..#---.."},
		{"またぐ for があっても、選択の zc は関数だけを閉じる", crossing, []op{{"zc", 0, 7, 1}}, "#--....."},
		{"またぐ for までの選択の zc も、関数だけを閉じる", crossing, []op{{"zc", 0, 5, 1}}, "#--....."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newPairTest(t, a, b, sa, tc.sb)
			for _, o := range tc.ops {
				if !runKey(p.Table(1), o.key, o.line, o.to, o.cnt) {
					t.Errorf("%+v: 範囲が無い", o)
				}
			}
			if got := mask(p.Table(1), 8); got != tc.want {
				t.Errorf("got %s, want %s", got, tc.want)
			}
		})
	}
}

// 違いの無い 2 つのテキストでは、どちらの側で開閉しても、見比べていないときの表と同じになる。範囲が片側だけにあっても、その側で開閉すれば
// 同じである。
//
// req: FR-507
func TestPairMatchesTable(t *testing.T) {
	const lines = 24
	rng := rand.New(rand.NewPCG(996, 2)) //nolint:gosec // テストの入力を作るだけで、暗号には使わない
	keys := []string{"za", "zc", "zo", "zC", "zO", "za", "zc", "zo", "zM", "zR"}
	for range 400 {
		var spans []Span
		for range 1 + rng.IntN(12) {
			s := rng.IntN(lines)
			spans = append(spans, Span{Start: s, End: min(s+2+rng.IntN(12), lines)})
		}
		plain := &Table{}
		plain.Set("x", spans, lines)
		both := rng.IntN(2) == 0
		other := spans
		if !both {
			other = nil
		}
		p := newPairTest(t, strings.Repeat("=", lines), strings.Repeat("=", lines), spans, other)
		var done []string
		for range 12 {
			side, key, line, to, count := 0, keys[rng.IntN(len(keys))], rng.IntN(lines), -1, 1+rng.IntN(3)
			if both {
				side = rng.IntN(2)
			}
			if key[1] != 'a' && key[1] != 'M' && key[1] != 'R' && rng.IntN(4) == 0 {
				to = min(line+rng.IntN(8), lines-1)
			}
			if rng.IntN(8) == 0 {
				key = "Reveal"
				plain.Reveal(line)
				p.Table(side).Reveal(line)
			} else if want, got := runKey(plain, key, line, to, count), runKey(p.Table(side), key, line, to, count); got != want {
				t.Fatalf("%v: %v の後の %s: found = %v, want %v", spans, done, key, got, want)
			}
			done = append(done, fmt.Sprintf("%d:%s(%d,%d,%d)", side, key, line, to, count))
			want := mask(plain, lines)
			if a, b := mask(p.Table(0), lines), mask(p.Table(1), lines); a != want || b != want {
				t.Fatalf("%v: %v:\n%s\n%s\nwant\n%s", spans, done, a, b, want)
			}
		}
	}
}

// 無作為な対応、範囲、開閉で、次を確かめる。
//
//   - 閉じた範囲どうしは、入れ子になるか重ならない。閉じた範囲の全体が、画面に 1 行で出す範囲（Groups）のどれか 1 つに入る
//   - 見えている行の zc と za は、その側の、行を含む最も内側の範囲が開いていれば、それを閉じる。外側に、行を隠していない閉じた範囲が
//     あっても同じである。最も内側の範囲が閉じていれば（隠さずに残した末尾）、za は、行を含む閉じた範囲を開く
//   - zc の後、行を含む範囲があれば、行は閉じた範囲に入るか、行を隠していない閉じた範囲の末尾にある。Reveal の後は、閉じた範囲に入らない
//   - Show の後、行は残る行か、閉じていない行である
//   - 残る行と隠した行は、Groups の画面の行に出る行と同じである
//
// req: FR-507
func TestPairInvariants(t *testing.T) {
	rng := rand.New(rand.NewPCG(996, 3)) //nolint:gosec // テストの入力を作るだけで、暗号には使わない
	// crossed は、交わる範囲の組の数、inTail は、残した末尾の中の開いた範囲を閉じるキーの数である。
	crossed, inTail := 0, 0
	for range 1500 {
		var a, b strings.Builder
		for range 4 + rng.IntN(20) {
			c := []string{"==", "==", "==", "+-", "-+", "xy"}[rng.IntN(6)]
			a.WriteByte(c[0])
			b.WriteByte(c[1])
		}
		n := [2]int{len(a.String()) - strings.Count(a.String(), "-"), len(b.String()) - strings.Count(b.String(), "-")}
		var spans [2][]Span
		for i := range spans {
			for range rng.IntN(8) {
				s := rng.IntN(n[i] + 1)
				spans[i] = append(spans[i], Span{Start: s, End: s + 2 + rng.IntN(8)})
			}
		}
		if n[0] == 0 || n[1] == 0 {
			continue
		}
		if rng.IntN(2) == 0 && n[1] > 4 {
			// 同じ行から始まり、A では早く終わる範囲。B では、末尾が残り、その中に範囲があることが多い。
			spans[0] = append([]Span{{0, 2 + rng.IntN(2)}}, spans[0]...)
			spans[1] = append([]Span{{0, n[1]}, {2 + rng.IntN(n[1]-3), n[1] - rng.IntN(2)}}, spans[1]...)
		}
		p := newPairTest(t, a.String(), b.String(), spans[0], spans[1])
		for i, j := range p.joints {
			for _, k := range p.joints[i+1:] {
				if k.Start < j.End && j.End < k.End {
					crossed++
				}
			}
		}
		var done []string
		for range 10 {
			side := rng.IntN(2)
			tb, line := p.Table(side), rng.IntN(n[side])
			op := []string{"zc", "zC", "zo", "zO", "za", "zM", "zR", "Reveal", "Show"}[rng.IntN(9)]
			// own は、見えている行 line を含むその側の範囲を、外側から並べたものである。
			var own []*item
			if _, closed := tb.ClosedAt(line); !closed {
				for _, it := range tb.items {
					if it.Start <= line && line < it.End {
						own = append(own, it)
					}
				}
			}
			closes := len(own) > 0 && !own[len(own)-1].closed
			opened := slices.IndexFunc(own, func(it *item) bool { return it.closed }) // 行を隠していない閉じた範囲
			found := true
			switch op {
			case "Reveal":
				tb.Reveal(line)
			case "Show":
				tb.Show(line)
			default:
				found = runKey(tb, op, line, -1, 1)
			}
			done = append(done, fmt.Sprintf("%d:%s(%d)", side, op, line))
			fail := func(format string, args ...any) {
				t.Helper()
				t.Fatalf("%s\n%s\n%v: %v: %s", a.String(), b.String(), spans, done, fmt.Sprintf(format, args...))
			}
			_, closed := tb.ClosedAt(line)
			tail := slices.ContainsFunc(tb.items, func(it *item) bool { return it.Start <= line && line < it.End && it.closed })
			if closes && opened >= 0 && (op == "zc" || op == "za") {
				inTail++
			}
			switch {
			case found && (op == "zc" || op == "zC") && !closed && !tail:
				fail("閉じていない")
			case closes && (op == "zc" || op == "za") && !own[len(own)-1].closed:
				fail("見えている最も内側の範囲を閉じていない")
			case !closes && opened >= 0 && op == "za" && own[opened].closed:
				fail("残した末尾の za で開いていない")
			case op == "Reveal" && closed:
				fail("開いていない")
			case op == "Show" && tb.Head(line) != line:
				fail("隠れたままである")
			}
			for i, j := range p.joints {
				if j.items[0] != nil && j.items[1] != nil && j.items[0].closed != j.items[1].closed {
					fail("両側の範囲 %v の状態が違う", j.Span)
				}
				if !j.closed() {
					continue
				}
				if !slices.ContainsFunc(p.groups, func(g Span) bool { return g.Start <= j.Start && j.End <= g.End }) {
					fail("閉じた範囲 %v が、%v のどれにも入っていない", j.Span, p.groups)
				}
				for _, k := range p.joints[i+1:] {
					if k.closed() && k.Start < j.End && j.End < k.End {
						fail("閉じた範囲 %v と %v が交わる", j.Span, k.Span)
					}
				}
			}
			for side, tb := range p.tables {
				want := []byte(strings.Repeat(".", n[side]))
				for _, g := range p.groups {
					c := byte('#')
					for _, l := range p.maps[side].(fakeRows).line[g.Start:g.End] {
						if l >= 0 {
							want[l], c = c, '-'
						}
					}
				}
				if got := mask(tb, n[side]); got != string(want) {
					fail("側 %d = %s, want %s", side, got, want)
				}
			}
		}
	}
	if crossed == 0 || inTail < 20 {
		t.Errorf("試した数が少ない: 交わる範囲 %d、残した末尾の中の範囲 %d", crossed, inTail)
	}
}

// 範囲の無い側の、閉じていない行の上では、もう片側だけにある範囲を閉じない（E490 にする）。
//
// req: FR-507
func TestPairClosesOwnFolds(t *testing.T) {
	p := newPairTest(t, "=====", "=====", []Span{{1, 4}}, nil)
	for _, key := range []string{"za", "zc", "zC", "zo", "zO"} {
		if runKey(p.Table(1), key, 2, -1, 1) {
			t.Errorf("%s: 範囲が見つかった", key)
		}
	}
	p.check("B での操作の後", ".....", ".....")
	if p.Table(1).Empty() {
		t.Error("もう片側に範囲があるのに Empty")
	}
}

// ビジュアルモードの zc と zo は、選んだ行のそれぞれに働く。
//
// req: FR-507
func TestPairRange(t *testing.T) {
	p := newPairTest(t, "=======", "=======", []Span{{0, 3}, {3, 5}, {5, 7}}, []Span{{0, 3}})
	runKey(p.Table(0), "zc", 1, 6, 1)
	p.check("zc", "#--#-#-", "#--#-#-")
	runKey(p.Table(1), "zo", 2, 4, 1)
	p.check("zo", ".....#-", ".....#-")
}

// Reveal は、行を含む閉じた範囲をすべて開き、Show は、行が残る行になるまで外側から開く。ShowRow は、詰め物の行でも開く。
//
// req: FR-507, FR-508
func TestPairReveal(t *testing.T) {
	sa := []Span{{0, 6}, {1, 5}}
	p := newPairTest(t, "=====+=", "=====-=", sa, nil)
	p.Table(0).CloseAll()
	p.Table(1).Show(1)
	p.check("Show", ".#---..", ".#---.")
	p.Table(1).Reveal(1)
	p.check("Reveal", ".......", "......")
	p.Table(0).CloseAll()
	p.ShowRow(5) // B では詰め物の行
	p.check("ShowRow", ".#---..", ".#---.")
}

// 対応が変わると、閉じている範囲を決め直す。編集の後、次の対応が届くまでは、隠した行を編集に合わせてずらす。
//
// req: FR-507
func TestPairSetRows(t *testing.T) {
	p := newPairTest(t, "=+++=", "=---=", []Span{{1, 4}}, nil)
	p.Table(0).Close(1, 1)
	// A だけの関数を B へ送る。一覧が届く前も、届いた後も、両側で閉じている。
	p.Table(1).ShiftEdits([]Edit{{Start: Pos{1, 0}, End: Pos{1, 0}, NewEnd: Pos{4, 0}}})
	if p.Valid() {
		t.Error("行の数を変える編集の後も、対応が新しいことになっている")
	}
	p.n[1] = 5
	p.SetRows(fakeDiff("=====", "====="))
	p.check("送った直後", ".#--.", ".#--.", 0)
	p.Table(1).Set("x", []Span{{1, 4}}, 5)
	p.check("一覧が届いた後", ".#--.", ".#--.", 0)
	p.Table(1).Open(1, 1)
	p.check("B で開く", ".....", ".....")

	// 前に行を足すと、その側だけがずれる。
	p.Table(0).Close(2, 1)
	p.Table(0).ShiftEdits([]Edit{{Start: Pos{0, 0}, End: Pos{0, 0}, NewEnd: Pos{2, 0}}})
	p.n[0] = 7
	p.check("ずらした後", "...#--.", ".#--.")
	p.SetRows(fakeDiff("++=====", "--====="))
	p.check("対応が届いた後", "...#--.", ".#--.")

	// 対応が変わって交わったら、下から始まるほうを開く。
	p = newPairTest(t, "======", "======", []Span{{0, 3}}, []Span{{3, 6}})
	p.Table(0).CloseAll()
	p.check("交わる前", "#--#--", "#--#--")
	p.SetRows(fakeDiff("--======", "======--"))
	p.check("交わった後", "#--...", "..#--.")
}

// 見比べの表は、バッファの表を写して、すべて開いた状態で始める。開閉しても、バッファの表は変わらない。範囲を消すと、見えるようになる。
//
// req: FR-507
func TestPairKeepsBufferTables(t *testing.T) {
	a := &Table{}
	a.Set("x", []Span{{0, 3}, {4, 6}}, 6)
	a.Close(0, 1)
	p := NewPair(a, nil, nil)
	ra, rb := fakeDiff("======", "======")
	p.SetRows(ra, rb)
	if got := mask(p.Table(0), 6); got != "......" {
		t.Errorf("始めた直後 = %s", got)
	}
	p.Table(0).Close(4, 1)
	if got, want := fmt.Sprint(mask(a, 6), mask(p.Table(0), 6), mask(p.Table(1), 6)), fmt.Sprint("#--...", "....#-", "....#-"); got != want {
		t.Errorf("閉じた後 = %s, want %s", got, want)
	}
	p.Table(0).Remove("x")
	if p.Folded() || p.Table(1).Folded() || !p.Table(1).Empty() {
		t.Error("範囲を消しても、閉じたままになっている")
	}
}
