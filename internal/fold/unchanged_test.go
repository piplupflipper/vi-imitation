package fold

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

// unchangedOf は、変更のある画面の行 changed から、前後の context 行を除いた、2 行以上の並びを、1 行ずつ数えて返す。
// 変更が無ければ nil を返す。
func unchangedOf(changed []bool, context int) []Span {
	if !slices.Contains(changed, true) {
		return nil
	}
	var out []Span
	start := -1
	for row := 0; row <= len(changed); row++ {
		keep := row == len(changed) || slices.Contains(changed[max(row-context, 0):min(row+context+1, len(changed))], true)
		switch {
		case !keep && start < 0:
			start = row
		case keep && start >= 0:
			if row-start >= 2 {
				out = append(out, Span{start, row})
			}
			start = -1
		}
	}
	return out
}

// newUnchangedTest は、画面の行 a、b（fakeDiff の形）と両側の範囲 sa、sb の組を作り、変更の前後の context 行を残す未変更の範囲を渡す。
func newUnchangedTest(t *testing.T, a, b string, sa, sb []Span, context int) *pairTest {
	t.Helper()
	p := newPairTest(t, a, b, sa, sb)
	p.setDiff(a, b, context)
	return p
}

// setDiff は、画面の行の対応と未変更の範囲を、a と b のものに替える。
func (p *pairTest) setDiff(a, b string, context int) {
	ra, rb := fakeDiff(a, b)
	p.SetRows(ra, rb, unchangedOf(ra.changed, context)...)
}

// shown は、画面に 1 行で出す閉じた範囲を、1 から数えた画面の行で書いて返す。"~" は、未変更の範囲を閉じたものである。
func (p *pairTest) shown() string {
	var out []string
	for i, g := range p.groups {
		s := fmt.Sprintf("%d-%d", g.Start+1, g.End)
		if p.plain[i] {
			s = "~" + s
		}
		out = append(out, s)
	}
	return strings.Join(out, " ")
}

// crossesShut は、side の側の行 line を含む開いた構文の範囲に、閉じた並びの途中から始まって外へ出るものがあるかを返す。
// 閉じた構文の範囲に最初の行が隠れているものは除く。
func (p *pairTest) crossesShut(side, line int) bool {
	return slices.ContainsFunc(p.chain(side, line), func(i int) bool {
		j := &p.joints[i]
		g := spanAt(p.groups, j.Start)
		return !j.closed() && g >= 0 && p.plain[g] && p.groups[g].Start < j.Start && p.groups[g].End < j.End && p.hider(i) < 0
	})
}

// nested は、side の側の行 line の開閉に関わる構文の範囲が、画面の行の範囲として入れ子になっていて、最初の行が、閉じた構文の範囲に
// 隠れていないかを返す。両側の範囲が違うと、構文の範囲どうしが一部だけ重なり、zc では閉じず、zC では閉じることがある（FR-507）。
func (p *pairTest) nested(side, line int) bool {
	chain := p.chain(side, line)
	for k, i := range chain {
		if p.hider(i) >= 0 || k > 0 && p.joints[i].End > p.joints[chain[k-1]].End {
			return false
		}
	}
	return true
}

// syntax は、画面に 1 行で出す閉じた構文の範囲を返す。
func (p *pairTest) syntax() (out []Span) {
	for i, g := range p.groups {
		if !p.plain[i] {
			out = append(out, g)
		}
	}
	return out
}

// changedAt は、n 行のうち、rows（1 から数える）の行だけが違う画面の行を、両側の分を返す。
func changedAt(n int, rows ...int) (a, b string) {
	la, lb := []byte(strings.Repeat("=", n)), []byte(strings.Repeat("=", n))
	for _, r := range rows {
		la[r-1], lb[r-1] = 'x', 'y'
	}
	return string(la), string(lb)
}

// unchangedKey は、開閉のキーか、"<Leader>z"（internal/editor の foldUnchanged と同じ切り替え）を、1 から数えた行 line で打つ。
func (p *pairTest) unchangedKey(side int, key string, line int) (found bool) {
	if key != "<Leader>z" {
		return runKey(p.Table(side), key, line-1, -1, 1)
	}
	if p.HidesUnchanged() {
		p.OpenUnchanged()
		return true
	}
	return p.CloseUnchanged()
}

// 60 行のファイルの 30 行目だけが違い、関数 Load が 10 行目から 50 行目、if が 24 行目から 26 行目、for が 40 行目から 42 行目にあるときの、
// 未変更の範囲と構文の範囲の開閉である。
//
// req: FR-533, FR-534
func TestUnchangedKeys(t *testing.T) {
	a, b := changedAt(60, 30)
	spans := []Span{{9, 50}, {23, 26}, {39, 42}}
	type step struct {
		key  string
		line int
		want string
	}
	for _, tt := range []struct {
		name  string
		steps []step
	}{
		{"切り替え", []step{{"<Leader>z", 1, "~1-23 ~37-60"}, {"<Leader>z", 1, ""}, {"<Leader>z", 1, "~1-23 ~37-60"}}},
		{"切り替えていなければ、構文の範囲だけを開閉する", []step{{"za", 1, ""}, {"zM", 1, "10-50"}, {"zR", 1, ""}}},
		{"最初の行の za", []step{{"<Leader>z", 1, "~1-23 ~37-60"}, {"za", 1, "~37-60"}, {"za", 1, "~1-23 ~37-60"}}},
		{"ほかの行の za は構文の範囲を選ぶ", []step{{"<Leader>z", 1, "~1-23 ~37-60"}, {"za", 24, "~1-23 24-26 ~37-60"}, {"za", 24, "~1-23 ~37-60"}}},
		{"関数の最初の行が隠れている", []step{
			{"<Leader>z", 1, "~1-23 ~37-60"}, {"za", 30, "~37-60"}, {"za", 30, "10-50 ~51-60"}, {"za", 10, "~37-60"},
		}},
		{"関数の無い所の za", []step{{"<Leader>z", 1, "~1-23 ~37-60"}, {"za", 1, "~37-60"}, {"za", 5, "~1-23 ~37-60"}}},
		{"1 つ開いた後の切り替えは、残りも開く", []step{{"<Leader>z", 1, "~1-23 ~37-60"}, {"za", 1, "~37-60"}, {"<Leader>z", 1, ""}}},
		{"zR の後の切り替えは閉じる", []step{{"<Leader>z", 1, "~1-23 ~37-60"}, {"zR", 1, ""}, {"za", 1, "~1-23"}, {"zR", 1, ""}, {"<Leader>z", 1, "~1-23 ~37-60"}}},
		{"zM", []step{{"<Leader>z", 1, "~1-23 ~37-60"}, {"zR", 1, ""}, {"zM", 1, "~1-9 10-50 ~51-60"}, {"zo", 10, "~1-9 24-26 ~37-60"}}},
		{"zo と zc", []step{{"<Leader>z", 1, "~1-23 ~37-60"}, {"zo", 37, "~1-23"}, {"zc", 55, "~1-23 ~37-60"}, {"zo", 37, "~1-23"}, {"zc", 41, "~1-23 40-42"}}},
		{"zO は中の範囲も開く", []step{{"zc", 40, "40-42"}, {"<Leader>z", 1, "~1-23 ~37-60"}, {"zO", 37, "~1-23"}}},
		{"zo は中の範囲を閉じたまま残す", []step{{"zc", 40, "40-42"}, {"<Leader>z", 1, "~1-23 ~37-60"}, {"zo", 37, "~1-23 40-42"}}},
		{"変更を隠す範囲は開く", []step{{"zM", 1, "10-50"}, {"<Leader>z", 1, "~1-23 ~37-60"}, {"<Leader>z", 1, "40-42"}}},
		{"zC は、関数の下の残りを閉じたままにする", []step{{"<Leader>z", 1, "~1-23 ~37-60"}, {"zo", 1, "~37-60"}, {"zC", 30, "10-50 ~51-60"}}},
		{"隠れた最初の行から始まる関数の zC", []step{{"<Leader>z", 1, "~1-23 ~37-60"}, {"zC", 30, "~1-9 10-50 ~51-60"}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := newUnchangedTest(t, a, b, spans, spans, 6)
			for _, s := range tt.steps {
				p.unchangedKey(0, s.key, s.line)
				if got := p.shown(); got != s.want {
					t.Fatalf("%s（%d 行目）の後 = %q, want %q", s.key, s.line, got, s.want)
				}
			}
		})
	}
}

// 未変更の範囲と、同じ行から始まるか終わる構文の範囲の開閉である。閉じた行の za は、見える行を必ず変え、zc は、隠れた中の範囲を飛ばして
// 1 つ外を閉じる。
//
// req: FR-534
func TestUnchangedSameRows(t *testing.T) {
	a, b := changedAt(60, 30)
	for _, tt := range []struct {
		name  string
		spans []Span
		keys  []string // 37 行目で打つキー
		want  string
	}{
		{"同じ行を閉じる構文の範囲も、za で一緒に開く", []Span{{36, 60}}, []string{"zc", "<Leader>z", "za"}, "~1-23"},
		{"同じ行の zM の後の za", []Span{{36, 60}}, []string{"<Leader>z", "zM", "za"}, "~1-23"},
		{"中の範囲は、za の後も閉じている", []Span{{36, 42}}, []string{"zc", "<Leader>z", "za"}, "~1-23 37-42"},
		{"zc は、中の範囲でなく外側を閉じる", []Span{{0, 60}, {36, 42}}, []string{"<Leader>z", "zc"}, "1-60"},
		{"zc の後の zo は、並びを閉じたまま残す", []Span{{0, 60}, {36, 42}}, []string{"<Leader>z", "zc", "zo"}, "~1-23 ~37-60"},
		{"下まで続く構文の範囲は、残りを出す", []Span{{29, 50}}, []string{"<Leader>z", "zM", "zo"}, "~1-23 ~37-60"},
	} {
		p := newUnchangedTest(t, a, b, tt.spans, nil, 6)
		for _, k := range tt.keys {
			p.unchangedKey(0, k, 37)
		}
		if got := p.shown(); got != tt.want {
			t.Errorf("%s: %v の後 = %q, want %q", tt.name, tt.keys, got, tt.want)
		}
	}
}

// 最初の行が閉じた並びに隠れた範囲の zc は、zC と同じく、並びをその手前までに縮めて閉じる。zC との違いは、閉じる段の数だけである。
// 変更は 30 行目にあり、範囲は、5 行目から 55 行目、10 行目から 50 行目、20 行目から 40 行目、28 行目から 32 行目が入れ子になっている。
//
// req: FR-534
func TestUnchangedCloseHiddenStart(t *testing.T) {
	a, b := changedAt(60, 30)
	spans := []Span{{4, 55}, {9, 50}, {19, 40}, {27, 32}}
	for _, tt := range []struct {
		name  string
		first int // 選択の始まり。1 から数える
		last  int // 選択の終わり。0 ならノーマルモードで打つ
		count int
		keys  []string
		want  string
	}{
		{"最初の行が見えている範囲を先に閉じる", 30, 0, 1, []string{"zc"}, "~1-23 28-32 ~37-60"},
		{"2 回目は、隠れた行から始まる範囲を閉じる", 30, 0, 1, []string{"zc", "zc"}, "~1-19 20-40 ~41-60"},
		{"回数", 30, 0, 3, []string{"zc"}, "~1-9 10-50 ~51-60"},
		{"段の数を超える回数は、zC と同じになる", 30, 0, 9, []string{"zc"}, "~1-4 5-55 ~56-60"},
		{"zC", 30, 0, 1, []string{"zC"}, "~1-4 5-55 ~56-60"},
		{"zo で開くと、並びは縮んだままである", 30, 0, 1, []string{"zc", "zc", "zo"}, "~1-19 28-32 ~37-60"},
		{"選択", 33, 35, 1, []string{"zc"}, "~1-19 20-40 ~41-60"},
		{"閉じた並びから始まる選択", 1, 35, 1, []string{"zc"}, "~1-19 20-40 ~41-60"},
		{"閉じた並びの上では、隠れた中から始まる範囲を閉じない", 1, 0, 1, []string{"zc"}, "~1-23 ~37-60"},
		{"za は、先に並びを開く", 33, 0, 1, []string{"za"}, "~37-60"},
		{"回数の付いた za も、隠れた行から始まる範囲を閉じない", 30, 0, 2, []string{"za"}, "~1-23 28-32 ~37-60"},
	} {
		p := newUnchangedTest(t, a, b, spans, spans, 6)
		p.CloseUnchanged()
		for _, k := range tt.keys {
			if !runKey(p.Table(0), k, tt.first-1, tt.last-1, tt.count) {
				t.Errorf("%s: %s が、範囲を見つけない", tt.name, k)
			}
		}
		if got := p.shown(); got != tt.want {
			t.Errorf("%s: %v の後 = %q, want %q", tt.name, tt.keys, got, tt.want)
		}
	}
}

// 違いが無いときと、残す行のほかに 2 行以上の並びが無いときは、閉じずに false を返す。1 行だけの並びは閉じない。
//
// req: FR-533
func TestCloseUnchangedNothing(t *testing.T) {
	for _, tt := range []struct {
		n    int
		rows []int
		want string
	}{{20, nil, ""}, {13, []int{7}, ""}, {14, []int{8}, ""}, {15, []int{9}, "~1-2"}, {20, []int{9}, "~1-2 ~16-20"}} {
		a, b := changedAt(tt.n, tt.rows...)
		p := newUnchangedTest(t, a, b, nil, nil, 6)
		if ok := p.CloseUnchanged(); ok != (tt.want != "") || p.shown() != tt.want {
			t.Errorf("%d 行の %v が違う: %v %q, want %q", tt.n, tt.rows, ok, p.shown(), tt.want)
		}
		if tt.want == "" && !p.Table(0).Empty() {
			t.Errorf("%d 行の %v が違う: 閉じられる範囲が無いのに Empty でない", tt.n, tt.rows)
		}
	}
}

// 片側だけに行がある変更の近くでも、両側で同じ数の行を隠す。右の 61 行目から 3 行を足し、左の 90 行目からの 2 行を消した組である。
//
// req: FR-533
func TestUnchangedBothSides(t *testing.T) {
	a := strings.Repeat("=", 60) + "---" + strings.Repeat("=", 29) + "xx" + strings.Repeat("=", 9)
	b := strings.Repeat("=", 60) + "yyy" + strings.Repeat("=", 29) + "--" + strings.Repeat("=", 9)
	p := newUnchangedTest(t, a, b, nil, nil, 6)
	p.CloseUnchanged()
	var got [2]string
	for side := range got {
		for _, h := range p.Table(side).heads {
			got[side] += fmt.Sprintf(" %d-%d", h.Start+1, h.End)
			if !p.Table(side).Unchanged(h.Start) || p.Table(side).Changed(h.Start) != 0 {
				t.Errorf("側 %d の %v: 未変更の範囲と扱われていない", side, h.Span)
			}
		}
	}
	// Neovim 0.12.5 の foldmethod=diff と同じ範囲である（2026-12-30 に確かめた）。
	if want := [2]string{" 1-54 67-83 98-100", " 1-54 70-86 99-101"}; got != want {
		t.Errorf("閉じた行 = %q, want %q", got, want)
	}
}

// 差分が変わると、新しい変更とその前後を見せ、ほかは閉じたままにする。変更が消えても、見えている行は隠さない。
//
// req: FR-534
func TestUnchangedNewDiff(t *testing.T) {
	a, b := changedAt(60, 30)
	p := newUnchangedTest(t, a, b, nil, nil, 6)
	set := func(what, want string, rows ...int) {
		t.Helper()
		na, nb := changedAt(p.n[0], rows...)
		p.setDiff(na, nb, 6)
		if got := p.shown(); got != want {
			t.Errorf("%s = %q, want %q", what, got, want)
		}
	}
	p.CloseUnchanged()
	set("45 行目が変わった後", "~1-23 ~37-38 ~52-60", 30, 45)
	set("45 行目が戻った後", "~1-23 ~37-38 ~52-60", 30)
	set("30 行目も戻って、違いが無くなった後", "")
	set("30 行目がまた変わった後", "", 30)
	p.CloseUnchanged()
	p.unchangedKey(0, "za", 1)
	set("開いた所の 5 行目が変わった後", "~37-60", 5, 30)
	p.unchangedKey(0, "<Leader>z", 1)
	p.unchangedKey(0, "<Leader>z", 1)
	if got, want := p.shown(), "~12-23 ~37-60"; got != want {
		t.Errorf("閉じ直した後 = %q, want %q", got, want)
	}

	// 行の数を変える編集では、次の対応が届くまで、隠した行を編集に合わせてずらす。両側の先頭に 2 行ずつ足す。
	for side := range 2 {
		p.Table(side).ShiftEdits([]Edit{{Start: Pos{0, 0}, End: Pos{0, 0}, NewEnd: Pos{2, 0}}})
		p.n[side] += 2
	}
	if s, ok := p.Table(0).ClosedAt(20); !ok || s != (Span{13, 25}) || !p.Table(0).Unchanged(13) {
		t.Errorf("ずらした後の閉じた範囲 = %v, %v", s, ok)
	}
	set("先頭に足した後", "~14-25 ~39-62", 7, 32)
	// 片側の閉じた範囲の中へ行を足すと、足した行と前後を見せる。
	p.Table(1).ShiftEdits([]Edit{{Start: Pos{49, 0}, End: Pos{49, 0}, NewEnd: Pos{50, 0}}})
	p.n[1]++
	a = strings.Repeat("=", 6) + "x" + strings.Repeat("=", 24) + "x" + strings.Repeat("=", 17) + "-" + strings.Repeat("=", 13)
	b = strings.ReplaceAll(strings.ReplaceAll(a, "x", "y"), "-", "z")
	p.setDiff(a, b, 6)
	if got, want := p.shown(), "~14-25 ~39-43 ~57-63"; got != want {
		t.Errorf("片側に足した後 = %q, want %q", got, want)
	}
	p.Table(1).Clear()
	p.setDiff(a, b, 6)
	if got := p.shown(); got != "" {
		t.Errorf("中身を替えた後 = %q", got)
	}
}

// 無作為な対応、範囲、開閉、差分の変化で、次を確かめる。
//
//   - <Leader>z で閉じた直後に画面に 1 行で出す範囲は、素直に数えた未変更の範囲と同じである
//   - 画面に 1 行で出す範囲は、重ならず、上から並ぶ。未変更の範囲を閉じたものは、どれか 1 つの未変更の範囲に入る
//   - 閉じた構文の範囲の最初の行は、画面に 1 行で出す範囲のどれかに入る
//   - za は、行を含む範囲があれば、画面を必ず変える。前後の閉じた範囲に挟まれて 1 行だけ見えている行では、変えないことがある
//   - 未変更の範囲の全体を閉じた行の za を 2 回打つと、元に戻る
//   - 閉じた並びの途中から始まって外へ出る開いた範囲の中では、zc は画面を必ず変える。段が無くなるまで打つと、zC と同じ範囲が閉じる
//   - Reveal の後、行は閉じた範囲に入らず、Show の後、行は隠れない。zR の後は、すべて見える
//   - 差分だけが変わったとき、見えていた行は隠れず、変更のある行とその前後は、未変更の範囲を閉じた行に入らない
//   - 両側の表の見え方は、画面の行の範囲と合う
//
// req: FR-533, FR-534
func TestUnchangedInvariants(t *testing.T) {
	rng := rand.New(rand.NewPCG(1056, 1)) //nolint:gosec // テストの入力を作るだけで、暗号には使わない
	seen := map[string]int{}
	for range 4000 {
		context := rng.IntN(3)
		var la, lb []byte
		for range 4 + rng.IntN(8) {
			for range rng.IntN(9) {
				la, lb = append(la, '='), append(lb, '=')
			}
			c := []string{"+-", "-+", "xy", "=="}[rng.IntN(4)]
			la, lb = append(la, c[0]), append(lb, c[1])
		}
		rows := len(la)
		n := [2]int{rows - strings.Count(string(la), "-"), rows - strings.Count(string(lb), "-")}
		if n[0] == 0 || n[1] == 0 {
			continue
		}
		var spans [2][]Span
		for i := range spans {
			for range rng.IntN(7) {
				s := rng.IntN(n[i])
				spans[i] = append(spans[i], Span{s, s + 2 + rng.IntN(12)})
			}
		}
		if rng.IntN(2) == 0 {
			spans[1] = spans[0]
		}
		p := newUnchangedTest(t, string(la), string(lb), spans[0], spans[1], context)
		var done []string
		fail := func(format string, args ...any) {
			t.Helper()
			t.Fatalf("%s\n%s\n残す行 %d、%v: %v の後 %q: %s", la, lb, context, spans, done, p.shown(), fmt.Sprintf(format, args...))
		}
		hidden := func() []bool {
			out := make([]bool, len(la))
			for _, g := range p.groups {
				for r := g.Start + 1; r < g.End; r++ {
					out[r] = true
				}
			}
			return out
		}
		for range 14 {
			side := rng.IntN(2)
			tb, line := p.Table(side), rng.IntN(n[side])
			row := p.maps[side].Row(line)
			ops := []string{"<Leader>z", "<Leader>z", "za", "za", "za", "za", "zc", "zc", "zo", "zO", "zC", "zM", "zR", "Reveal", "Show", "差分", "差分", "一覧", "zazc", "zc の繰り返し"}
			op := ops[rng.IntN(len(ops))]
			before, blocks, was := p.shown(), p.blocks, hidden()
			if op != "差分" {
				done = append(done, fmt.Sprintf("%d:%s(%d)", side, op, line))
			}
			switch op {
			case "<Leader>z":
				closing := !p.HidesUnchanged()
				if ok := p.unchangedKey(side, op, 1); closing && ok {
					seen["閉じる"]++
					if !slices.Equal(p.groups, p.unchanged) || slices.Contains(p.plain, false) {
						fail("閉じた範囲が、未変更の範囲 %v と違う", p.unchanged)
					}
				} else if p.HidesUnchanged() {
					fail("開いていない")
				}
			case "za":
				g := spanAt(p.groups, row)
				whole := g >= 0 && p.plain[g] && slices.Contains(p.unchanged, p.groups[g]) && p.groups[g].Start == row
				found := runKey(tb, op, line, -1, 1)
				// 同じ行を、別の種類の範囲として閉じたままにするのも、変わらないとする。
				rows := func(shown string) string { return strings.ReplaceAll(shown, "~", "") }
				if found && rows(p.shown()) == rows(before) {
					if _, ok := p.openBlock(row); ok || !p.inBlock(row) || len(p.chain(side, line)) > 0 {
						fail("za で画面が変わらない")
					}
				} else if !found && blocks && p.inBlock(row) {
					fail("未変更の範囲の行の za が、範囲を見つけない")
				}
				if whole && !slices.ContainsFunc(p.joints, func(j joint) bool { return j.closed() && j.Start == row }) {
					seen["2 回の za"]++
					if runKey(tb, op, line, -1, 1); p.shown() != before {
						done = append(done, op)
						fail("2 回の za で %q に戻らない", before)
					}
				}
			case "zc":
				crossing := p.crossesShut(side, line)
				runKey(tb, op, line, -1, 1)
				if crossing {
					seen["隠れた行から始まる範囲の zc"]++
					if p.shown() == before {
						fail("zc で画面が変わらない")
					}
				}
			case "zc の繰り返し":
				// 段が無くなるまで zc を打つと、zC と同じ構文の範囲が閉じる。
				crossing, nested := p.crossesShut(side, line), p.nested(side, line)
				runKey(tb, "zc", line, -1, 30)
				got := p.syntax()
				if runKey(tb, "zC", line, -1, 1); nested && !slices.Equal(got, p.syntax()) {
					fail("zc の繰り返しで閉じた構文の範囲 %v が、zC の %v と違う", got, p.syntax())
				}
				if crossing && nested {
					seen["zC と比べた zc"]++
				}
			case "zazc":
				runKey(tb, "za", line, line, 1)
				runKey(tb, "zc", line, min(line+rng.IntN(8), n[side]-1), 1)
			case "Reveal":
				tb.Reveal(line)
				if _, ok := tb.ClosedAt(line); ok {
					fail("開いていない")
				}
			case "Show":
				tb.Show(line)
				if tb.Head(line) != line {
					fail("隠れたままである")
				}
			case "差分":
				// 行の数を変えずに、両側にある行の違いだけを変える。
				for range 1 + rng.IntN(3) {
					if r := rng.IntN(rows); la[r] != '-' && lb[r] != '-' {
						la[r], lb[r] = '=', '='
						if rng.IntN(2) == 0 {
							la[r], lb[r] = 'x', 'y'
						}
					}
				}
				done = append(done, fmt.Sprintf("差分 %s %s", la, lb))
				p.setDiff(string(la), string(lb), context)
				for r, h := range hidden() {
					if h && !was[r] {
						fail("見えていた画面の行 %d が隠れた", r)
					}
				}
			case "一覧":
				s := rng.IntN(n[side])
				tb.Set("x", append(slices.Clone(spans[side]), Span{s, s + 2 + rng.IntN(8)}), n[side])
			default:
				runKey(tb, op, line, -1, 1)
				if op == "zR" && p.shown() != "" {
					fail("すべて開いていない")
				}
			}
			for i, g := range p.groups {
				if g.End-g.Start < 2 || i > 0 && g.Start < p.groups[i-1].End {
					fail("範囲の並びが正しくない")
				}
				if u, ok := p.unchangedAt(g.Start); p.plain[i] && (!ok || u.End < g.End || !p.blocks) {
					fail("%v が、未変更の範囲 %v に入っていない", g, p.unchanged)
				}
			}
			if op == "zM" && p.blocks {
				seen["zM"]++
				for r := range rows {
					if p.inBlock(r) && spanAt(p.groups, r) < 0 {
						if _, ok := p.openBlock(r); ok {
							fail("zM の後に、画面の行 %d を含む未変更の範囲が開いている", r)
						}
					}
				}
			}
			for i := range p.joints {
				if j := &p.joints[i]; j.closed() && spanAt(p.groups, j.Start) < 0 {
					fail("閉じた範囲 %v の最初の行が、見えている", j.Span)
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
			if slices.Contains(p.plain, true) && slices.Contains(p.plain, false) {
				seen["両方が閉じている"]++
			}
			if slices.ContainsFunc(p.shuts, func(s shut) bool { return !slices.Contains(p.unchanged, s.Span) }) {
				seen["縮めた"]++
			}
		}
	}
	for _, k := range []string{"閉じる", "2 回の za", "zM", "両方が閉じている", "縮めた", "隠れた行から始まる範囲の zc", "zC と比べた zc"} {
		if seen[k] < 10 {
			t.Errorf("試した数が少ない: %s（%v）", k, seen)
		}
	}
}
