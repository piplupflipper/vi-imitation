package editor

import (
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/fold"
)

// diffFoldA と diffFoldB は、見比べの間の折りたたみを試すテキストである。Load は両側にあり、中に違う行と、B だけの行がある。
// gone は A だけに、added は B だけにある。
const (
	diffFoldA = "package a\n\nfunc Load() {\n  one\n  two\n}\n// 1\nfunc gone() {\n  g\n}\n\nfunc keep() {\n  k1\n  k2\n}\n// 2\nfunc last() {\n}\n"
	diffFoldB = "package a\n\nfunc Load() {\n  one\n  TWO\n  extra\n}\n// 1\nfunc keep() {\n  k1\n  k2\n}\n// 2\nfunc added() {\n  a\n}\n\nfunc last() {\n}\n"
)

// 両側の行ごとの見え方である（foldMask と同じ形）。open は全部を開いたとき、load は Load だけを閉じたとき、all は全部を閉じたとき、
// rest は Load のほかを閉じたときである。
const (
	openA, openB = "..................", "..................."
	loadA, loadB = "..#---............", "..#----............"
	allA, allB   = "..#---.#--.#---.#-", "..#----.#---.#--.#-"
	restA, restB = ".......#--.#---.#-", "........#---.#--.#-"
)

// diffFoldPair は、a と b を見比べ、両側の括弧の範囲を送った harness と、b の側の client を返す。
func diffFoldPair(t *testing.T, a, b string) (*harness, *peer) {
	t.Helper()
	term := newFakeTerm()
	term.w, term.h = 60, 24
	h, p, _, _ := startDiffPairTerm(t, term, map[string]string{"a.txt": a, "b.txt": b})
	p.term.in <- TermEvent{Resize: true, Width: 60, Height: 24}
	h.eventually("大きさの変更", func() bool { return h.e.viewOf(h.clients()[1]).renderer.Height == 24 })
	h.sendBraces()
	return h, p
}

// sendBraces は、見比べている両側へ、今のテキストの括弧の範囲を送る。
func (h *harness) sendBraces() {
	h.e.do(func() {
		r := &diffFoldRun{e: h.e, braces: true}
		r.send(0)
		r.send(1)
	})
}

// diffMask は、見比べの側 side の行ごとの見え方（foldMask と同じ形）を返す。イベントループの中で呼ぶ。
func (e *Editor) diffMask(side int) string {
	s := e.diff.sessions[0]
	var b strings.Builder
	for l := range s.bs[side].buf.LineCount() {
		b.WriteString(maskChar(s.folds.Table(side), l))
	}
	return b.String()
}

// maskChar は、表 t の行 l の見え方を返す（"." は見える行、"#" は閉じた範囲の残る行、"-" は隠した行）。
func maskChar(t *fold.Table, l int) string {
	switch s, ok := t.ClosedAt(l); {
	case !ok:
		return "."
	case s.Start == l:
		return "#"
	}
	return "-"
}

// checkDiffMask は、イベントループの中で、両側の見え方が a と b かを確かめる。
func (h *harness) checkDiffMask(what, a, b string) {
	h.t.Helper()
	if ga, gb := h.e.diffMask(0), h.e.diffMask(1); ga != a || gb != b {
		h.t.Errorf("%s: 見え方 = %s と %s, want %s と %s", what, ga, gb, a, b)
	}
}

// どちらの側のキーでも、開閉、移動、差分の取り込み、編集が、見比べの両側で同時に働く。
// カーソルは、打つ前にどちらも 0 行目にある。
//
// req: FR-507, FR-508
func TestDiffFoldKeys(t *testing.T) {
	for _, tc := range []struct {
		name string
		// keys は、"A:" か "B:" で始まる、その側で打つキーの列である。
		keys []string
		// maskA と maskB は、終わりの行ごとの見え方、line は、最後にキーを打った側と、もう片側のカーソルの行である。
		maskA, maskB string
		line         [2]int
		// a と b は、テキストが変わるときの、変わった後のテキストである。空なら変わらない。
		a, b string
	}{
		{name: "A の za で閉じる", keys: []string{"A:4Gza"}, maskA: loadA, maskB: loadB, line: [2]int{2, 2}},
		{name: "B の za で閉じる", keys: []string{"B:6Gza"}, maskA: loadA, maskB: loadB, line: [2]int{2, 2}},
		{name: "A の zc を、B の zo で開く", keys: []string{"A:4Gzc", "B:zo"}, maskA: openA, maskB: openB, line: [2]int{2, 2}},
		{name: "B の zC を、A の zO で開く", keys: []string{"B:4GzC", "A:zO"}, maskA: openA, maskB: openB, line: [2]int{2, 2}},
		{name: "zM", keys: []string{"A:zM"}, maskA: allA, maskB: allB},
		{name: "A の zM を、B の zR で開く", keys: []string{"A:zM", "B:zR"}, maskA: openA, maskB: openB},
		{
			// B で選んだ行に、A だけにある gone の行は無いので、gone は閉じたままになる。
			name: "選択の zo と zc", keys: []string{"B:zM3GVGzo", "A:3GVjjjzc"},
			maskA: "..#---.#--........", maskB: loadB, line: [2]int{2, 2},
		},
		{name: "閉じた範囲を 1 行として動く j", keys: []string{"A:zMjjj"}, maskA: allA, maskB: allB, line: [2]int{6, 7}},
		{
			name: "B だけにある関数を閉じて、A で動く", keys: []string{"B:14Gzc", "A:G"},
			maskA: openA, maskB: ".............#--...", line: [2]int{17, 18},
		},
		{name: "]c は、隠れた差分が見えるまで開く", keys: []string{"A:zM]c"}, maskA: restA, maskB: restB, line: [2]int{4, 4}},
		{name: "B の ]c", keys: []string{"B:zM]c"}, maskA: restA, maskB: restB, line: [2]int{4, 4}},
		{name: "残る行にある差分へは、開かずに移る", keys: []string{"A:zM2]c"}, maskA: allA, maskB: allB, line: [2]int{7, 8}},
		{name: "[c も開く", keys: []string{"A:zMG3[c"}, maskA: restA, maskB: restB, line: [2]int{4, 4}},
		{name: "検索は、着いた行が見えるまで開く", keys: []string{"B:zM/extra<CR>"}, maskA: restA, maskB: restB, line: [2]int{5, 4}},
		{name: "閉じた行の do は、隠れた塊を変えない", keys: []string{"A:4Gzcdo"}, maskA: loadA, maskB: loadB, line: [2]int{2, 2}},
		{name: "閉じた行の dp は、隠れた塊を変えない", keys: []string{"B:4Gzcdp"}, maskA: loadA, maskB: loadB, line: [2]int{2, 2}},
		{
			name: "残る行にある塊は、dp で送る", keys: []string{"A:8Gzcdp"},
			maskA: ".......#--........", maskB: "........#--............", line: [2]int{7, 8},
			b: strings.Replace(diffFoldB, "func keep", "func gone() {\n  g\n}\n\nfunc keep", 1),
		},
		{
			name: "残る行にある塊は、do で取り込む", keys: []string{"B:14Gzcdo"},
			maskA: openA, maskB: "...............", line: [2]int{13, 16},
			b: strings.Replace(diffFoldB, "func added() {\n  a\n}\n\n", "", 1), // A に無い関数なので、取り込むと消える
		},
		{
			name: "閉じた行の dd は、その側の範囲の全体を消す", keys: []string{"B:4Gzcdd"},
			maskA: loadA, maskB: "..............", line: [2]int{2, 2},
			b: strings.Replace(diffFoldB, "func Load() {\n  one\n  TWO\n  extra\n}\n", "", 1),
		},
		{
			name: "閉じた行の x は、開いてから 1 文字を消す", keys: []string{"A:3Gzcx"},
			maskA: openA, maskB: openB, line: [2]int{2, 2},
			a: strings.Replace(diffFoldA, "func Load", "unc Load", 1),
		},
		{name: "u は、戻した行を見せる", keys: []string{"A:4Gzcddu"}, maskA: openA, maskB: openB, line: [2]int{2, 2}},
		// ここからは、上のキーを、もう片側で打つ。
		{name: "B の zc を、A の zo で開く", keys: []string{"B:4Gzc", "A:zo"}, maskA: openA, maskB: openB, line: [2]int{2, 2}},
		{name: "A の zC を、B の zO で開く", keys: []string{"A:4GzC", "B:zO"}, maskA: openA, maskB: openB, line: [2]int{2, 2}},
		{name: "B の zM を、A の zR で開く", keys: []string{"B:zM", "A:zR"}, maskA: openA, maskB: openB},
		{name: "B の [c", keys: []string{"B:zMG3[c"}, maskA: restA, maskB: restB, line: [2]int{4, 4}},
		{name: "A の検索", keys: []string{"A:zM/two<CR>"}, maskA: restA, maskB: restB, line: [2]int{4, 4}},
		{
			name: "A の閉じた行の dd", keys: []string{"A:4Gzcdd"},
			maskA: "..............", maskB: loadB, line: [2]int{2, 2},
			a: strings.Replace(diffFoldA, "func Load() {\n  one\n  two\n}\n", "", 1),
		},
		{
			name: "B の閉じた行の x", keys: []string{"B:3Gzcx"},
			maskA: openA, maskB: openB, line: [2]int{2, 2},
			b: strings.Replace(diffFoldB, "func Load", "unc Load", 1),
		},
		{name: "B の u", keys: []string{"B:4Gzcddu"}, maskA: openA, maskB: openB, line: [2]int{2, 2}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, p := diffFoldPair(t, diffFoldA, diffFoldB)
			last := 0
			for _, k := range tc.keys {
				side, ks, _ := strings.Cut(k, ":")
				if side == "A" {
					last = 0
					h.keys(ks)
				} else {
					last = 1
					p.keys(ks)
				}
				h.settle()
			}
			h.eventually("差分の計算", func() bool { return !h.e.diff.sessions[0].stale() })
			h.e.do(func() {
				h.e.render()
				s := h.e.diff.sessions[0]
				h.checkDiffMask("キーの後", tc.maskA, tc.maskB)
				if got := [2]int{s.bs[last].view.state.Cursor().Line, s.bs[1-last].view.state.Cursor().Line}; got != tc.line {
					t.Errorf("カーソルの行 = %v, want %v", got, tc.line)
				}
				for i, want := range []string{tc.a, tc.b} {
					if want == "" {
						want = []string{diffFoldA, diffFoldB}[i]
					}
					if got := s.bs[i].buf.Text() + "\n"; got != want {
						t.Errorf("側 %d のテキスト = %q, want %q", i, got, want)
					}
				}
				r := &diffFoldRun{e: h.e, terms: [2]*fakeTerm{h.term, p.term.fakeTerm}, seen: map[string]int{}}
				if msg := r.check(); msg != "" {
					t.Error(msg)
				}
			})
		})
	}
}

// 見比べを始めると、すべて開いた状態になる。見比べの間の開閉は、始める前の状態を変えず、終えると戻る。
// 終えたときにカーソルの行を隠す範囲は、どちらの側でも開く。
//
// req: FR-507, FR-468
func TestDiffFoldRestoresState(t *testing.T) {
	term := newFakeTerm()
	term.w, term.h = 40, 12
	h, p, _, _ := startDiffPairTerm(t, term, map[string]string{"a.txt": "a\nf {\n1\n}\nb\n", "b.txt": "a\nf {\n1\n}\nc\n"})
	h.keys(":diffoff<CR>j")
	h.settle()
	h.setFold(h.version(), ext.FoldRange{StartLine: 1, EndLine: 4})
	h.keys("zc")
	h.screenHas("見比べの前", "a\nf { ⋯ 2 行 }\nb\n~")
	var a, b *bufView
	h.e.do(func() {
		a, b = h.e.viewOf(h.clients()[0]).cur, h.e.viewOf(h.clients()[1]).cur
		h.e.startDiff(a.bufferState, b.bufferState)
	})
	h.keys("j")
	h.screenHas("見比べの初め", "a\nf {\n1\n}\nb\n~")
	h.settle()
	if got := h.cursor(); got.Line != 2 {
		t.Errorf("見比べの初めの j = %+v, want 2 行目", got)
	}
	h.keys("za")
	h.screenHas("見比べの間の za", "a\nf { ⋯ 2 行 }\nb\n~")
	h.settle()
	h.e.do(func() { h.checkDiffMask("見比べの間の za", ".#--.", ".#--.") })

	// ended は、キーを処理し終えた後の、見比べを終えた状態を確かめる。見比べの間の画面は、終えた後の画面と同じことがあるので、
	// 画面を待つ前に状態を見る。
	ended := func(what, mask string, line int) {
		t.Helper()
		h.settle()
		h.e.do(func() {
			if got := maskOf(a.bufferState); len(h.e.diff.sessions) != 0 || got != mask || a.state.Cursor().Line != line {
				t.Errorf("%s = %s %+v（組は %d）, want %s と %d 行目", what, got, a.state.Cursor(), len(h.e.diff.sessions), mask, line)
			}
		})
	}
	h.keys("zak:diffoff<CR>")
	ended("見比べの後", ".#--.", 0)
	h.screenHas("見比べの後", "a\nf { ⋯ 2 行 }\nb\n~")
	h.e.do(func() { h.e.startDiff(a.bufferState, b.bufferState) })
	h.keys("2j:diffoff<CR>")
	ended("隠れる行にカーソルを置いて終えた後", ".....", 2)
	h.screenHas("隠れる行にカーソルを置いて終えた後", "a\nf {\n1\n}\nb\n~")

	// 相手の client が終えたときも、こちらの隠れる行のカーソルを見せる。
	h.e.do(func() {
		a.folds.CloseAll()
		h.e.startDiff(a.bufferState, b.bufferState)
	})
	// 両側のカーソルは、操作している client の側にそろう（FR-100）。そろう前に相手のキーが届くと、こちらが相手の行へ動くので、待つ。
	h.keys("gg2j")
	h.settle()
	h.eventually("相手のカーソルがそろう", func() bool { return a.state.Cursor().Line == 2 && b.state.Cursor().Line == 2 })
	p.keys(":diffoff<CR>")
	h.settle()
	h.e.do(func() {
		if got := maskOf(a.bufferState); got != "....." || a.state.Cursor().Line != 2 {
			t.Errorf("相手が見比べを終えた後 = %s %+v, want 開いた範囲の 2 行目", got, a.state.Cursor())
		}
		if a.diffFolds != nil || b.diffFolds != nil {
			t.Error("見比べを終えても、見比べの表が残っている")
		}
	})
}

// 閉じた行に、隠した変更の行の数を出す。もう片側にだけある関数を閉じると、詰め物は 1 行になる。
//
// req: FR-507, FR-508
func TestDiffFoldScreen(t *testing.T) {
	h, p := diffFoldPair(t, diffFoldA, diffFoldB)
	h.keys("zM")
	filler := strings.Repeat("-", 60)
	h.screenHas("A", "package a\n\nfunc Load() { ⋯ 3 行（変更 2 行） }\n// 1\nfunc gone() { ⋯ 2 行（変更 2 行） }\n\nfunc keep() { ⋯ 3 行 }\n// 2\n"+
		filler+"\n"+filler+"\nfunc last() { ⋯ 1 行 }\n~")
	b := &harness{t: t, e: h.e, term: p.term.fakeTerm}
	b.screenHas("B", "package a\n\nfunc Load() { ⋯ 4 行（変更 2 行） }\n// 1\n"+filler+"\n"+filler+"\nfunc keep() { ⋯ 3 行 }\n// 2\n"+
		"func added() { ⋯ 2 行（変更 2 行） }\n\nfunc last() { ⋯ 1 行 }\n~")
}

// 差分の塊の置き方で、B の Load の "}" が、A の次の関数 gone の "}" とそろっても、A で Load を閉じて、gone を一緒に隠さない。
// 閉じた Load の上の dd も、Load だけを消す。
//
// req: FR-507
func TestDiffFoldKeepsNextFunction(t *testing.T) {
	const a = "func Load() {\n  one\n  two\n}\n\nfunc gone() {\n  g\n}\n\nfunc keep() {\n}\n"
	h, _ := diffFoldPair(t, a, "func Load() {\n  one\n  TWO\n  extra\n}\n\nfunc keep() {\n}\n")
	h.e.do(func() {
		s := h.e.diff.sessions[0]
		if ra, rb := s.layout[0].Row(7), s.layout[1].Row(4); ra != rb {
			t.Fatalf("試したい置き方になっていない: gone の終わり %d、B の Load の終わり %d", ra, rb)
		}
	})
	h.keys("zc")
	h.settle()
	h.e.do(func() { h.checkDiffMask("zc", "#---.......", "#---....") })
	h.keys("dd")
	h.settle()
	if got, want := h.bufferText("a.txt")+"\n", strings.Replace(a, "func Load() {\n  one\n  two\n}\n", "", 1); got != want {
		t.Errorf("dd の後 = %q, want %q", got, want)
	}
}

// 閉じた範囲の端にある差分で、do、dp、]c と、もう片側のカーソルの行を確かめる。keys は A で打つ。
// 溜まったキーを処理し終えてから 1 回だけ描く場合（続けて打つ）と、キーの間でも描く場合（間を空けて打つ）で、結果は同じになる。
//
// req: FR-507, FR-508
func TestDiffFoldEdges(t *testing.T) {
	const f = "f {\n  1\n  2\n}\n"
	// fillA の 2 行目の "f {" は、fillB では詰め物なので、開いていれば 1 行目の "y"、閉じていれば残る行の 2 行目に対応する。
	const fillA, fillB = "n\nx\nf {\n  1\n  same\n}\n", "n\ny\n  same\n}\n"
	for _, tc := range []struct {
		name, a, b, keys string
		// ends は、閉じ括弧の無い関数の、両側の範囲（0 行目から始まる）の終わりである。無ければ、括弧の範囲を使う。
		ends []int
		// maskA は、キーの後の A の見え方、line は、A と B のカーソルの行である。
		maskA string
		line  [2]int
		wantA string // 空なら変わらない
	}{
		{
			// 開いていれば、差分の次の行の do は、差分を取り込む（Vim と同じ）。
			name: "開いた範囲の最後の行の差分を、次の行の do で取り込む", a: f + "n\n", b: "f {\n  1\n  2\n} // b\nn\n", keys: "Gdo",
			maskA: ".....", line: [2]int{4, 4}, wantA: "f {\n  1\n  2\n} // b\nn\n",
		},
		{
			name: "隠れた最後の行の差分は、次の行の do で変えない", a: f + "n\n", b: "f {\n  1\n  2\n} // b\nn\n", keys: "zcGdo",
			maskA: "#---.", line: [2]int{4, 4},
		},
		{
			name: "隠れた詰め物の差分は、次の行の do で変えない", a: "f {\n  1\nn\n", b: "f {\n  1\n  2\nn\n", keys: "zcGdo",
			ends: []int{2, 3}, maskA: "#-.", line: [2]int{2, 3},
		},
		{
			name: "隠れた詰め物の差分への ]c は開く", a: "f {\n  1\nn\n", b: "f {\n  1\n  2\nn\n", keys: "zc]c",
			ends: []int{2, 3}, maskA: "...", line: [2]int{2, 3},
		},
		{
			name: "見えている末尾の詰め物への ]c は、カーソルを置く最後の行が見えるまで開く", a: "n\n" + f, b: "n\n" + f + "x\ny\n", keys: "Gzcgg]c",
			maskA: ".....", line: [2]int{4, 4},
		},
		{
			name: "残る行が B で詰め物なら、B のカーソルは、B の残る行へ移る", a: fillA, b: fillB, keys: "3Gzc",
			maskA: "..#---", line: [2]int{2, 2},
		},
		{name: "残る行が B で詰め物のときの za", a: fillA, b: fillB, keys: "3Gza", maskA: "..#---", line: [2]int{2, 2}},
		{name: "残る行が B で詰め物のときの zM", a: fillA, b: fillB, keys: "3GzM", maskA: "..#---", line: [2]int{2, 2}},
		{name: "zo で開くと、B のカーソルは、開いた対応の行へ戻る", a: fillA, b: fillB, keys: "3Gzczo", maskA: "......", line: [2]int{2, 1}},
		{name: "za で開くと、B のカーソルは、開いた対応の行へ戻る", a: fillA, b: fillB, keys: "3Gzaza", maskA: "......", line: [2]int{2, 1}},
		{name: "zR で開くと、B のカーソルは、開いた対応の行へ戻る", a: fillA, b: fillB, keys: "3GzMzR", maskA: "......", line: [2]int{2, 1}},
	} {
		keys := editcmd.MustParseKeys(tc.keys)
		for _, pace := range []struct {
			name string
			draw func(i int) bool // i 番目のキーの後に描くか
		}{
			{"続けて打つ", func(int) bool { return false }},
			{"間を空けて打つ", func(int) bool { return true }},
			{"最後の操作（2 キー）の前だけ空けて打つ", func(i int) bool { return i == len(keys)-3 }},
		} {
			t.Run(tc.name+"（"+pace.name+"）", func(t *testing.T) {
				h, p := diffFoldPair(t, tc.a, tc.b)
				h.e.do(func() {
					for i, end := range tc.ends {
						bs := h.e.diff.sessions[0].bs[i]
						h.e.setFolds("x", ext.FoldSetParams{Buffer: bs.id, Folds: []ext.FoldRange{{StartLine: 0, EndLine: end}}})
					}
					h.e.useClient(h.clients()[0])
					for i, k := range keys {
						h.e.handleKey(k)
						if pace.draw(i) {
							h.e.render()
						}
					}
				})
				want := tc.wantA
				if want == "" {
					want = tc.a
				}
				if got := h.bufferText("a.txt") + "\n"; got != want {
					t.Errorf("A のテキスト = %q, want %q", got, want)
				}
				h.e.do(func() {
					h.e.freshDiff(h.e.diff.sessions[0])
					h.e.render()
					if got := h.e.diffMask(0); got != tc.maskA {
						t.Errorf("A の見え方 = %s, want %s", got, tc.maskA)
					}
					r := &diffFoldRun{e: h.e, terms: [2]*fakeTerm{h.term, p.term.fakeTerm}, seen: map[string]int{}}
					if msg := r.check(); msg != "" {
						t.Error(msg)
					}
				})
				if got := [2]int{h.clientLine(0), h.clientLine(1)}; got != tc.line {
					t.Errorf("カーソルの行 = %v, want %v", got, tc.line)
				}
			})
		}
	}
}

// A で開閉しても、B のカーソルを合わせ直さない場合と、利用者が A で開閉したのではないので、B のカーソルを合わせ直さない場合である。
//
//   - B でカーソルを動かした後に、A で開閉したとき
//   - A が入力の途中か、別のタブを出している間に、B で開閉したとき（A へ戻ったときに、B のカーソルを動かさない）
//   - B で開閉したとき
//   - 範囲の一覧が届いたとき、拡張機能が止まって範囲が消えたとき、何も開閉しない zR を打ったとき。A の dd の後は、行の対応が変わっても、
//     B のカーソルは動かない（Vim 9.1 と同じ）ので、合わせ直すと B のカーソルの行が変わる
//
// req: FR-507
func TestDiffFoldKeepsOtherCursor(t *testing.T) {
	// 2 行目の "f {" に対応する B の行は、開いていれば 1 行目、閉じていれば 2 行目である。
	const fillA, fillB = "n\nx\nf {\n  1\n  same\n}\n", "n\ny\n  same\n}\n"
	for _, tc := range []struct {
		name, a, b string
		// steps は、順に行う操作である。"A:" か "B:" で始まるものは、その側で打つキーの列で、キーごとに描く。
		// "braces" は範囲の一覧が届くこと、"clear" は範囲を送った拡張機能が止まることである。
		steps []string
		line  [2]int
	}{
		{name: "B で移った後の A の zM", steps: []string{"B:15G", "A:zM"}, line: [2]int{15, 13}}, // 隠れたので、残る行へは移る
		{name: "A の i の間の B の移動と za", steps: []string{"A:8Gi", "B:15Gza", "A:<Esc>"}, line: [2]int{7, 13}},
		{name: "A の V の間の B の移動と za", steps: []string{"A:8GV", "B:15Gza", "A:<Esc>"}, line: [2]int{7, 13}},
		{name: "A の回数の間の B の移動と za", steps: []string{"A:8G3", "B:15Gza", "A:<Esc>"}, line: [2]int{7, 13}},
		{name: "A のコマンドラインの間の B の移動と za", steps: []string{"A:8G:", "B:15Gza", "A:<Esc>"}, line: [2]int{7, 13}},
		{name: "A の V の間の B の移動の後の、A の zc", steps: []string{"A:8GV", "B:15G", "A:zc"}, line: [2]int{7, 14}},
		{name: "A の別のタブの間の B の移動と za", steps: []string{"A:8G:e c.txt<CR>", "B:15Gza", "A::b a.txt<CR>"}, line: [2]int{7, 13}},
		{name: "A の V の間の B の zM", a: fillA, b: fillB, steps: []string{"A:3GV", "B:zM", "A:<Esc>"}, line: [2]int{2, 1}},
		{name: "A の別のタブの間の B の zM", a: fillA, b: fillB, steps: []string{"A:3G:e c.txt<CR>", "B:zM", "A::b a.txt<CR>"}, line: [2]int{2, 1}},
		{name: "B の zM", a: fillA, b: fillB, steps: []string{"A:3G", "B:zM", "A:l"}, line: [2]int{2, 1}},
		{name: "A の dd の後に届いた範囲", steps: []string{"A:13Gdd", "braces"}, line: [2]int{12, 9}},
		{name: "A の dd の後の、何も開閉しない zR", steps: []string{"A:13Gdd", "A:zR"}, line: [2]int{12, 9}},
		{name: "A の dd の後に止まった拡張機能", steps: []string{"A:13Gdd", "clear"}, line: [2]int{12, 9}},
		{name: "閉じた後に止まった拡張機能", a: fillA, b: fillB, steps: []string{"A:3Gzc", "clear"}, line: [2]int{2, 2}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.a == "" {
				tc.a, tc.b = diffFoldA, diffFoldB
			}
			h, _ := diffFoldPair(t, tc.a, tc.b)
			for _, step := range tc.steps {
				switch side, keys, _ := strings.Cut(step, ":"); side {
				case "braces":
					h.sendBraces()
				case "clear":
					h.e.do(func() { h.e.clearExtension("x") })
				default:
					h.e.do(func() {
						h.e.useClient(h.clients()[strings.Index("AB", side)])
						for _, k := range editcmd.MustParseKeys(keys) {
							h.e.handleKey(k)
							h.e.render()
						}
					})
				}
				h.eventually("差分の計算", func() bool { return !h.e.diff.sessions[0].stale() })
			}
			h.e.do(func() { h.e.render() })
			if got := [2]int{h.clientLine(0), h.clientLine(1)}; got != tc.line {
				t.Errorf("カーソルの行 = %v, want %v", got, tc.line)
			}
		})
	}
}

// 低い画面で、詰め物のためにカーソルの行が下へ出ると、閉じた範囲は 1 行として送る。
//
// req: FR-507
func TestDiffFoldScrollsWholeFold(t *testing.T) {
	a := "f {\n  1\n  2\n}\ng {\n  1\n  2\n}\na\nb\nc\nd\n"
	h, p := diffFoldPair(t, a, strings.Replace(a, "b\n", "b\nx1\nx2\nx3\nx4\n", 1))
	h.term.in <- TermEvent{Resize: true, Width: 60, Height: 9}
	p.term.in <- TermEvent{Resize: true, Width: 60, Height: 9}
	h.eventually("大きさの変更", func() bool {
		return h.e.viewOf(h.clients()[0]).renderer.Height == 9 && h.e.viewOf(h.clients()[1]).renderer.Height == 9
	})
	h.keys("zMjjjjj")
	h.settle()
	h.e.do(func() {
		h.e.render()
		if line, _ := h.e.viewOf(h.clients()[0]).renderer.DiffTop(); line == 0 || h.e.diff.sessions[0].folds.Table(0).Head(line) != line {
			t.Errorf("最初の行 = %d, want 0 より後の見えている行", line)
		}
		r := &diffFoldRun{e: h.e, terms: [2]*fakeTerm{h.term, p.term.fakeTerm}, seen: map[string]int{}}
		if msg := r.check(); msg != "" {
			t.Error(msg)
		}
	})
}

// 閉じた範囲があるときは、計算の後にバッファが変わった古い差分を使わない。無ければ、今までどおり使う。
//
// req: FR-507
func TestDiffFoldDropsOldResult(t *testing.T) {
	h, _ := diffFoldPair(t, diffFoldA, diffFoldB)
	for _, closed := range []bool{false, true} {
		h.e.do(func() {
			s := h.e.diff.sessions[0]
			if closed {
				s.folds.Table(0).CloseAll()
			}
			texts, bufs, vers := s.snapshot()
			res, layouts, views := computeDiff(texts)
			h.e.useClient(h.clients()[0])
			for _, k := range editcmd.MustParseKeys("Onew<Esc>") {
				h.e.handleKey(k)
			}
			before := s.res
			h.e.diffBuilt(diffBuilt{s: s, gen: s.gen, res: res, layout: layouts, view: views, buf: bufs, ver: vers})
			if used := s.res != before; used == closed {
				t.Errorf("閉じた範囲が %v のとき、古い差分を使ったか = %v", closed, used)
			}
			if s.folds.Valid() {
				t.Error("古い差分の対応を、今のものとして扱っている")
			}
			h.e.freshDiff(s)
		})
	}
}

// 行番号の列の印（FR-466）を押すと、見比べの間も両側で範囲を開く。1 行になった詰め物を押すと、下の行へ移る。
//
// req: FR-507
func TestDiffFoldMouse(t *testing.T) {
	h, p := diffFoldPair(t, diffFoldA, diffFoldB)
	h.keys(":set number<CR>zM")
	h.settle()
	click := func(row, col int) {
		for _, k := range editcmd.MustParseKeys("<LeftMouse><LeftRelease>") {
			p.term.in <- TermEvent{Key: k, MouseRow: row, MouseCol: col}
			h.sent++
		}
		h.settle()
	}
	click(5, 10) // B では、A だけにある関数の詰め物
	if got := h.clientLine(1); got != 8 {
		t.Errorf("詰め物を押した後の行 = %d, want 8", got)
	}
	click(3, 3)
	h.e.do(func() { h.checkDiffMask("B の印を押した後", restA, restB) })
	if got := h.clientLine(1); got != 8 {
		t.Errorf("印を押した後の行 = %d, want 8", got)
	}
}

// 編集で差分が古い間に続けて開閉しても、今のテキストの対応で閉じる。もう片側が入力の途中なら、そのカーソルは動かさず、打ち続けると開く。
//
// req: FR-507
func TestDiffFoldAfterEdit(t *testing.T) {
	h, p := diffFoldPair(t, diffFoldA, diffFoldB)
	// 上に 2 行を足し、描く前に閉じる。
	h.e.do(func() {
		h.e.useClient(h.clients()[0])
		for _, k := range editcmd.MustParseKeys("OA<CR>B<Esc>6Gzc") {
			h.e.handleKey(k)
		}
		h.checkDiffMask("編集のすぐ後の zc", ".."+loadA, loadB)
	})
	h.keys("zo")
	h.settle()
	p.keys("5GA+")
	h.settle()
	h.keys("6Gzc")
	h.settle()
	h.e.do(func() {
		h.checkDiffMask("B の入力の途中の zc", ".."+loadA, loadB)
		if got := h.e.diff.sessions[0].bs[1].view.state.Cursor().Line; got != 4 {
			t.Errorf("入力の途中のカーソルの行 = %d, want 4", got)
		}
	})
	p.keys("+")
	h.settle()
	h.e.do(func() {
		h.checkDiffMask("打ち続けた後", ".."+openA, openB)
		if got := h.e.diff.sessions[0].bs[1].buf.Line(4); got != "  TWO++" {
			t.Errorf("打った行 = %q", got)
		}
	})
}

// 拡張機能の新しい一覧でも、見比べの間の開閉の状態が続く。範囲を消すと、両側の行が見える。
//
// req: FR-507, FR-464
func TestDiffFoldNewList(t *testing.T) {
	h, p := diffFoldPair(t, diffFoldA, diffFoldB)
	p.keys("5Goin<Esc>gg")
	h.settle()
	h.keys("4Gzcgg")
	h.settle()
	h.sendBraces()
	h.e.do(func() {
		h.checkDiffMask("一覧の後", loadA, "..#-----............")
		h.e.clearExtension("x")
		h.checkDiffMask("拡張機能が止まった後", openA, "."+openB)
	})
	h.keys("4Gzc")
	h.settle()
	if m := h.message(); !strings.Contains(m, "E490") {
		t.Errorf("範囲が無いときの zc = %q, want E490", m)
	}
}
