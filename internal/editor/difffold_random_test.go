package editor

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/diff"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/fold"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// 見比べの間の折りたたみを、無作為なテキスト、範囲、開閉、編集で確かめる。画面の行の並びは、差分の塊から 1 行ずつ数える素直な実装で作り、
// 表（fold.Table）、詰め物（ui.Diff.Fill）、描いた画面と比べる。

// diffFoldRun は、見比べている 2 つの client である。処理はイベントループの中で直に行い、誤りは文字列で返す。
type diffFoldRun struct {
	e     *Editor
	terms [2]*fakeTerm
	rng   *rand.Rand
	// braces は、範囲をテキストの括弧から作るか（構文の拡張機能の代わり）である。false なら無作為な範囲を送る。
	braces bool
	// margin は、カーソルの上下に余白（scroll.margin）を残すかである。
	margin bool
	// more は、step の操作に足すキーの列である。
	more []string
	// seen は、試した状態の数である。どれも 0 のまま終わったら、入力の作り方が悪い。
	seen map[string]int
}

func (r *diffFoldRun) session() *diffSession { return r.e.diff.sessions[0] }

// bracesOf は、テキストの "{" で終わる行から、対応する "}" で始まる行までを、範囲の一覧にする。
func bracesOf(lines []string) []ext.FoldRange {
	var out []ext.FoldRange
	var open []int
	for i, l := range lines {
		switch t := strings.TrimSpace(l); {
		case strings.HasSuffix(t, "{"):
			open = append(open, i)
		case strings.HasPrefix(t, "}") && len(open) > 0:
			out = append(out, ext.FoldRange{StartLine: open[len(open)-1], EndLine: i + 1})
			open = open[:len(open)-1]
		}
	}
	return out
}

// send は、側 i のバッファの今のテキストから作った範囲を送る。
func (r *diffFoldRun) send(i int) {
	bs := r.session().bs[i]
	n := bs.buf.LineCount()
	var rs []ext.FoldRange
	if r.braces {
		lines := make([]string, n)
		for l := range lines {
			lines[l] = bs.buf.Line(l)
		}
		rs = bracesOf(lines)
	} else {
		for range rng1(r.rng, 8) {
			s := r.rng.IntN(n)
			rs = append(rs, ext.FoldRange{StartLine: s, EndLine: min(s+2+r.rng.IntN(9), n)})
		}
	}
	r.e.setFolds("x", ext.FoldSetParams{Buffer: bs.id, Version: ext.Version(bs.buf.Version()), Folds: rs})
}

// rng1 は、1 以上 n 以下の無作為な数を返す。
func rng1(rng *rand.Rand, n int) int { return 1 + rng.IntN(n) }

// randomPair は、関数の並びのテキストと、関数を足す、消す、見出しを変える、中や末尾の行を変えるか足すかした相手のテキストを作る。
func randomPair(rng *rand.Rand) (a, b string) {
	var la, lb []string
	id := 0
	word := func() string { id++; return fmt.Sprintf("w%d", id) }
	both := func(l string) { la, lb = append(la, l), append(lb, l) }
	body := func(indent string) {
		for range rng1(rng, 4) {
			l := indent + word()
			switch rng.IntN(8) {
			case 0:
				la, lb = append(la, l), append(lb, l+"!")
			case 1:
				la = append(la, l)
			case 2:
				lb = append(lb, l)
			default:
				both(l)
			}
		}
	}
	for range rng1(rng, 7) {
		head := "f" + word() + " {"
		switch rng.IntN(6) {
		case 0: // A だけにある関数
			la = append(la, head, "  "+word(), "  "+word(), "}")
		case 1: // B だけにある関数
			lb = append(lb, head, "  "+word(), "}")
		case 2: // 見出しと末尾が違う関数
			la, lb = append(la, head), append(lb, "g"+head)
			body("  ")
			la, lb = append(la, "}"), append(lb, "  "+word(), "} // "+word())
		default:
			both(head)
			body("  ")
			if rng.IntN(2) == 0 {
				both("  if " + word() + " {")
				body("    ")
				both("  }")
			}
			body("  ")
			both("}")
		}
		if rng.IntN(2) == 0 {
			both("")
		}
	}
	return strings.Join(la, "\n") + "\n", strings.Join(lb, "\n") + "\n"
}

// shownEntry は、両側で並ぶ画面の行の 1 つである。line は描く行（詰め物なら -1）、fold は閉じた行か、hidden と changed は隠した行と変更の数である。
type shownEntry struct {
	line, hidden, changed int
	fold                  bool
}

// wantRows は、差分の塊 hunks と閉じた範囲 groups から、側 side の画面の行を 1 行ずつ数える。
func wantRows(res *diff.Result, groups []fold.Span, side diff.Side) []shownEntry {
	// rows は、画面の行ごとの行の番号、changed は、塊に入るかである。
	var rows []int
	var changed []bool
	n, at := len(res.Text(side).Lines), 0
	add := func(count, filled int, hunk bool) {
		for i := range count {
			if i < filled {
				rows = append(rows, at)
				at++
			} else {
				rows = append(rows, -1)
			}
			changed = append(changed, hunk)
		}
	}
	for _, h := range res.Hunks {
		s, o := h.Span(side), h.Span(side.Other())
		add(s.Start-at, s.Start-at, false)
		own := s.Len()
		if n == 0 {
			own = 1 // 空のファイルの側にも、空の行が 1 つ出る
		}
		add(max(s.Len(), o.Len()), own, true)
	}
	add(max(n, 1)-at, max(n, 1)-at, false)

	var out []shownEntry
	for r := 0; r < len(rows); r++ {
		i := slices.IndexFunc(groups, func(g fold.Span) bool { return g.Start == r })
		if i < 0 {
			out = append(out, shownEntry{line: rows[r]})
			continue
		}
		en := shownEntry{line: -1}
		for k := r; k < groups[i].End; k++ {
			if k > r && changed[k] {
				en.changed++
			}
			switch {
			case rows[k] < 0:
			case !en.fold:
				en.line, en.fold = rows[k], true
			default:
				en.hidden++
			}
		}
		if !en.fold {
			en.changed = 0
		}
		out = append(out, en)
		r = groups[i].End - 1
	}
	return out
}

// check は、両側の画面の行の並び、隠した行、カーソル、描いた画面が、素直に数えた結果と合うかを確かめる。合わなければ、違いを返す。
func (r *diffFoldRun) check() string {
	s := r.session()
	var want [2][]shownEntry
	for i, bs := range s.bs {
		want[i] = wantRows(s.res, s.folds.Groups(), diff.Side(i))
		t := s.folds.Table(i)
		view := r.e.uiDiff(bs.bufferState)
		var got []shownEntry
		seen := 0
		for line := 0; ; line = t.Next(line) {
			for range view.Fill[line] {
				got = append(got, shownEntry{line: -1})
			}
			if line >= bs.buf.LineCount() {
				break
			}
			en := shownEntry{line: line, changed: t.Changed(line)}
			if g, ok := t.ClosedAt(line); ok {
				en.fold, en.hidden = true, g.End-g.Start-1
				seen += en.hidden
			}
			seen++
			got = append(got, en)
		}
		if !slices.Equal(got, want[i]) {
			return fmt.Sprintf("側 %d の画面の行 = %v, want %v（閉じた範囲 %v）", i, got, want[i], s.folds.Groups())
		}
		if seen != bs.buf.LineCount() {
			return fmt.Sprintf("側 %d の %d 行のうち、見えているか隠した行は %d 行", i, bs.buf.LineCount(), seen)
		}
		for _, n := range view.Fill {
			if n <= 0 {
				return fmt.Sprintf("側 %d の詰め物 = %v", i, view.Fill)
			}
		}
		if c := bs.state.Cursor().Line; t.Head(c) != c {
			return fmt.Sprintf("側 %d のカーソルが、隠した行 %d にある", i, c)
		}
	}
	if len(want[0]) != len(want[1]) {
		return fmt.Sprintf("画面の行の数が違う: %d と %d", len(want[0]), len(want[1]))
	}
	if msg := r.checkUnchanged(); msg != "" {
		return msg
	}
	for k, a := range want[0] {
		b := want[1][k]
		switch {
		case a.line < 0 && b.line < 0:
			return fmt.Sprintf("%d 番目の画面の行が、両側で詰め物である", k)
		case a.fold && b.fold && a.changed != b.changed:
			return fmt.Sprintf("%d 番目の画面の行の、変更の行の数が違う: %d と %d", k, a.changed, b.changed)
		case a.fold != b.fold:
			r.seen["片側だけが閉じた行"]++
		case a.fold && a.changed > 0:
			r.seen["変更を隠した行"]++
		}
	}
	return r.checkScreens(want)
}

// checkUnchanged は、未変更の範囲を閉じた行が、差分の塊と、その前後の 6 行を含まず、両側で同じ数の行を隠すかを確かめる。
func (r *diffFoldRun) checkUnchanged() string {
	s := r.session()
	plain, syntax := false, false
	for _, g := range s.folds.Groups() {
		var hidden [2]int
		for i := range hidden {
			start, stop := s.layout[i].LinesIn(g.Start, g.End)
			hidden[i] = stop - start
			if !s.folds.Table(i).Unchanged(start) {
				syntax = true
				hidden[i] = -1
			}
		}
		if hidden[0] != hidden[1] {
			return fmt.Sprintf("画面の行 %v を閉じた行が、両側で違う: %v", g, hidden)
		}
		if hidden[0] < 0 {
			continue
		}
		plain = true
		for i := range s.res.Hunks {
			if h := s.layout[0].HunkRows(i); g.Start < h.End+6 && h.Start-6 < g.End {
				return fmt.Sprintf("未変更の範囲 %v が、塊 %v か、その前後の 6 行を含む", g, h)
			}
		}
	}
	if plain {
		r.seen["未変更の範囲を閉じた行"]++
	}
	if plain && syntax {
		r.seen["両方の閉じた行"]++
	}
	return ""
}

// checkScreens は、両側の画面が、同じ画面の行から始まり、want のとおりに描かれているかを確かめる。
func (r *diffFoldRun) checkScreens(want [2][]shownEntry) string {
	s := r.session()
	var top [2]int
	for i, bs := range s.bs {
		rd := r.e.viewOf(bs.tabOwner()).renderer
		line, fill := rd.DiffTop()
		top[i] = s.shownRow(i, line, fill)
		r.terms[i].mu.Lock()
		rows := strings.Split(r.terms[i].last.Grid.String(), "\n")[1 : rd.TextRows()+1]
		r.terms[i].mu.Unlock()
		for k, got := range rows {
			got = strings.TrimRight(got, " ")
			text := "~"
			if at := top[i] + k; at < len(want[i]) {
				switch en := want[i][at]; {
				case en.line < 0:
					text = strings.Repeat("-", rd.Width)
				case !en.fold:
					text = bs.buf.Line(en.line)
				default:
					text = fmt.Sprintf("%s ⋯ %d 行", bs.buf.Line(en.line), en.hidden)
					if en.changed > 0 {
						text += fmt.Sprintf("（変更 %d 行）", en.changed)
					}
					// 未変更の範囲を閉じた行には、最後の行をつながない（FR-533）。
					tail := en.hidden > 0 && !s.folds.Table(i).Unchanged(en.line)
					if last := strings.TrimSpace(bs.buf.Line(en.line + en.hidden)); tail && strings.HasSuffix(got, " "+last) {
						text += " " + last // 閉じの部分をつなぐかは、internal/ui のテストで確かめる
					}
				}
			}
			for tab := strings.IndexByte(text, '\t'); tab >= 0; tab = strings.IndexByte(text, '\t') {
				text = text[:tab] + strings.Repeat(" ", 8-tab%8) + text[tab+1:] // タブより前は、幅が 1 の文字だけである
			}
			if ui.StringWidth(text, ui.DefaultTabStop) > rd.Width {
				continue // 字下げを重ねて、右の端で切れた行
			}
			if text = strings.TrimRight(text, " "); got != text {
				return fmt.Sprintf("側 %d の画面の %d 行目 = %q, want %q", i, k, got, text)
			}
		}
	}
	// 最後の行の下の詰め物からは始められないので、そのときだけは、最後の行から始める（diff.Layout の LineAtRow）。
	// 余白（scroll.margin）があると、そろえた側が余白のために送るので、折りたたみが無くてもずれる。
	if r.margin {
		return ""
	}
	low := 0
	if top[1] < top[0] {
		low = 1
	}
	bs := s.bs[low]
	if line, _ := r.e.viewOf(bs.tabOwner()).renderer.DiffTop(); top[0] != top[1] && line != s.folds.Table(low).Head(bs.buf.LineCount()-1) {
		return fmt.Sprintf("最初の画面の行が違う: %d と %d", top[0], top[1])
	}
	return ""
}

// step は、無作為な側で無作為な操作を 1 つ行い、その説明を返す。
func (r *diffFoldRun) step() string {
	keys := []string{
		"za", "za", "zc", "zc", "zo", "zC", "zO", "zM", "zR", "2zc", "3zo", "Vjzc", "V6jzc", "VGzc", "Vjjzo", "Vjza<Esc>",
		"j", "k", "3j", "4k", "G", "gg", "<C-d>", "<C-u>", "<C-f>", "<C-b>", "<C-e>", "<C-y>", "zt", "zb", "zz",
		"]c", "[c", "3]c", "do", "dp", "do", "dp", "/w1<CR>", "?w2<CR>", "n",
		"x", "dd", "2dd", "u", "u", "<C-r>", "onew<Esc>", "Onew {<CR>  y<CR>}<Esc>", "yyp", "J", "Vjd", ">>", "ddzc", "jddkzc", "ix<Esc>zM",
	}
	keys = append(keys, r.more...)
	i, k := r.rng.IntN(2), keys[r.rng.IntN(len(keys))]
	r.e.useClient(r.session().bs[i].tabOwner())
	for _, key := range editcmd.MustParseKeys(k) {
		r.e.handleKey(key)
		if r.rng.IntN(4) == 0 {
			r.e.render() // 差分を計算し直す前の画面も描く
		}
	}
	if strings.HasPrefix(k, "zR<Space>z") && strings.HasSuffix(k, "zc") && r.trimmed() {
		r.seen["zc で縮めた並び"]++
	}
	return fmt.Sprintf("%d:%s", i, k)
}

// trimmed は、未変更の範囲を閉じた行に、今の差分の未変更の範囲より手前で終わるものがあるかを返す。
func (r *diffFoldRun) trimmed() bool {
	s := r.session()
	r.e.freshDiff(s)
	all := s.layout[0].Unchanged(diffFoldContext)
	return slices.ContainsFunc(s.folds.Groups(), func(g fold.Span) bool {
		start, _ := s.layout[0].LinesIn(g.Start, g.End)
		return s.folds.Table(0).Unchanged(start) && !slices.ContainsFunc(all, func(u diff.Span) bool { return u.End == g.End })
	})
}

// startDiffFoldRun は、a と b を見比べている diffFoldRun を作る。
func startDiffFoldRun(t *testing.T, rng *rand.Rand, a, b string, height int) (*harness, *diffFoldRun) {
	t.Helper()
	term := newFakeTerm()
	const width = 100
	term.w, term.h = width, height
	h, p, _, _ := startDiffPairTerm(t, term, map[string]string{"a.txt": a, "b.txt": b})
	p.term.in <- TermEvent{Resize: true, Width: width, Height: height}
	h.eventually("大きさの変更", func() bool { return h.e.viewOf(h.clients()[1]).renderer.Height == height })
	return h, &diffFoldRun{e: h.e, terms: [2]*fakeTerm{h.term, p.term.fakeTerm}, rng: rng, seen: map[string]int{}}
}

// 見比べの間に、無作為に開閉、移動、編集、取り込みをしても、見えている画面の行は両側で並び、どのテキストの行も、見えているか、
// 閉じた行に隠れているかのどちらかである。描いた画面と、変更の行の数も確かめる。
//
// req: FR-507, FR-508
func TestDiffFoldRandom(t *testing.T) {
	const texts, steps = 40, 60
	seen := map[string]int{}
	for seed := range uint64(texts) {
		t.Run(fmt.Sprintf("seed=%d", seed), func(t *testing.T) { checkDiffFolds(t, seed, steps, seen) })
	}
	for _, k := range []string{"片側だけが閉じた行", "変更を隠した行"} {
		if seen[k] == 0 {
			t.Errorf("試していない状態がある: %s", k)
		}
	}
}

// checkDiffFolds は、種 seed で作ったテキストで、無作為な操作を steps 回行い、そのたびに確かめる（diffFoldRun の run）。
func checkDiffFolds(t *testing.T, seed uint64, steps int, seen map[string]int) {
	t.Helper()
	rng := rand.New(rand.NewPCG(996, seed)) //nolint:gosec // テストの入力を作るだけで、暗号には使わない
	a, b := randomPair(rng)
	h, r := startDiffFoldRun(t, rng, a, b, 8+rng.IntN(20))
	r.run(t, h, seed, steps, seen)
}

// run は、無作為な操作を steps 回行い、そのたびに check で確かめる。行を折り返すかと余白を、種 seed で変える。
func (r *diffFoldRun) run(t *testing.T, h *harness, seed uint64, steps int, seen map[string]int) {
	t.Helper()
	if seed%2 == 1 {
		h.keys(":set wrap<CR>")
	}
	if r.margin = seed%4 > 1; r.margin {
		h.keys(":set scrolloff=3<CR>")
	}
	h.settle()
	r.braces, r.seen = seed%3 != 0, seen
	var failed string
	h.e.do(func() {
		r.send(0)
		r.send(1)
		var done []string
		for range steps {
			done = append(done, r.step())
			if r.rng.IntN(2) == 0 {
				i := r.rng.IntN(2)
				r.send(i)
				done = append(done, fmt.Sprintf("%d:一覧", i))
			}
			r.e.freshDiff(r.session())
			r.e.render()
			if msg := r.check(); msg != "" {
				failed = fmt.Sprintf("%s:\n%s\nA:\n%s\nB:\n%s", strings.Join(done, " | "), msg, r.session().bs[0].buf.Text(), r.session().bs[1].buf.Text())
				return
			}
		}
	})
	if failed != "" {
		t.Fatal(failed)
	}
}
