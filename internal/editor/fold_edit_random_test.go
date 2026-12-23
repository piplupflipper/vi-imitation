package editor

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command"
)

// foldBlock は、画面に 1 行で出す行のまとまりの、最初と最後の行（0 から数え、両端を含む）である。閉じた範囲でない行は、first と last が同じである。
type foldBlock struct{ first, last int }

// blocks は、c の見えている行のまとまりを上から並べる。本体の fold.Table を使わずに、範囲の一覧だけから求める。
func (c foldCase) blocks() []foldBlock {
	var out []foldBlock
	for l := 0; l < len(c.lines); {
		b := foldBlock{l, l}
		for _, i := range c.closed {
			if f := c.folds[i]; f.StartLine == l && f.EndLine-1 > b.last {
				b.last = f.EndLine - 1
			}
		}
		out = append(out, b)
		l = b.last + 1
	}
	return out
}

// open は、c の範囲を無くした状態を返す。
func (c foldCase) open() foldCase {
	c.folds, c.closed = nil, nil
	return c
}

func (c foldCase) String() string {
	var closed []ext.FoldRange
	for _, i := range c.closed {
		closed = append(closed, c.folds[i])
	}
	return fmt.Sprintf("行 %q 範囲 %v 閉じた範囲 %v カーソル %+v マクロ %q", c.lines, c.folds, closed, c.cursor, c.macro)
}

// randomFoldCase は、無作為な行と、入れ子を含む範囲を作り、範囲の多くを閉じる。カーソルは、見えている行の無作為な文字に置く。
// 空の行、字下げのある行、括弧のある行を混ぜる。
func randomFoldCase(rng *rand.Rand) foldCase {
	pick := func(s ...string) string { return s[rng.IntN(len(s))] }
	var c foldCase
	n := 6 + rng.IntN(12)
	for i := range n {
		if rng.IntN(7) == 0 {
			c.lines = append(c.lines, "")
			continue
		}
		w := []string{fmt.Sprintf("n%d", i)}
		for range rng.IntN(4) {
			w = append(w, pick("ab", "Cd", "foo", "x(y)", "{", "}", "日本"))
		}
		c.lines = append(c.lines, pick("", "", "  ", "\t")+strings.Join(w, " "))
	}
	add := func(start, end int, shut bool) {
		c.folds = append(c.folds, ext.FoldRange{StartLine: start, EndLine: end})
		if shut {
			c.closed = append([]int{len(c.folds) - 1}, c.closed...) // 内側（後に足したもの）から閉じる
		}
	}
	for l := rng.IntN(3); l+2 <= n; {
		end := min(l+2+rng.IntN(6), n)
		add(l, end, rng.IntN(5) != 0)
		if end-l >= 4 && rng.IntN(2) == 0 {
			start := l + 1 + rng.IntN(end-l-3)
			add(start, start+2+rng.IntN(end-start-2), rng.IntN(3) != 0)
		}
		l = end + rng.IntN(4)
	}
	bs := c.blocks()
	c.cursor.Line = bs[rng.IntN(len(bs))].first
	if s := []rune(c.lines[c.cursor.Line]); len(s) > 0 {
		c.cursor.Byte = len(string(s[:rng.IntN(len(s))]))
	}
	return c
}

// foldLineOps は、行単位の操作である。keys は閉じた範囲のあるバッファで打つキーで、%d には回数を入れる。explicit は、同じ操作を、範囲の無い
// バッファで、行 first の上から行 last までの範囲を明示して行うキーである。
var foldLineOps = []struct {
	keys     []string
	explicit func(first, last int) string
}{
	{[]string{"%ddd", "V%dd", "V%dD", "V%dx"}, func(_, last int) string { return fmt.Sprintf("d%dG", last+1) }},
	{[]string{"%dyy", "V%dy", "V%dY"}, func(_, last int) string { return fmt.Sprintf("y%dG", last+1) }},
	{[]string{"%dgUU", "V%dU"}, func(_, last int) string { return fmt.Sprintf("gU%dG", last+1) }},
	{[]string{"%dgcc", "V%dgc"}, func(_, last int) string { return fmt.Sprintf("gc%dG", last+1) }},
	{[]string{"%dccX<Esc>", "%dSX<Esc>", "V%dcX<Esc>", "V%dSX<Esc>"}, func(_, last int) string { return fmt.Sprintf("c%dGX<Esc>", last+1) }},
	{[]string{"%d>", "V%d><Esc>"}, func(first, last int) string { return fmt.Sprintf("%d>", last-first+1) }},
	{[]string{"%d<lt>", "V%d<lt><Esc>"}, func(first, last int) string { return fmt.Sprintf("%d<lt>", last-first+1) }},
	{[]string{"V%d:d<CR>"}, func(first, last int) string { return fmt.Sprintf(":%d,%dd<CR>", first+1, last+1) }},
	{[]string{"V%d:s/a/Z/e<CR>"}, func(first, last int) string { return fmt.Sprintf(":%d,%ds/a/Z/e<CR>", first+1, last+1) }},
	{[]string{"V%dAx<Esc>"}, func(_, last int) string { return fmt.Sprintf("V%dGAx<Esc>", last+1) }},
	{[]string{"V%dIx<Esc>"}, func(_, last int) string { return fmt.Sprintf("V%dGIx<Esc>", last+1) }},
	{[]string{"V%d2<C-a>"}, func(_, last int) string { return fmt.Sprintf("V%dG2<C-a>", last+1) }},
	{[]string{"V%dg<C-x>"}, func(_, last int) string { return fmt.Sprintf("V%dGg<C-x>", last+1) }},
}

// lineKeys は、キーの形 form を、カーソルのまとまりから n 個のまとまりに働くキーにする。V で始まるものは、下（up なら上）へ動いて選ぶ。
func lineKeys(form string, n int, up bool) string {
	if !strings.HasPrefix(form, "V") {
		return fmt.Sprintf(form, n)
	}
	move := ""
	if n > 1 {
		move = fmt.Sprintf("%dj", n-1)
		if up {
			move = fmt.Sprintf("%dk", n-1)
		}
	}
	return strings.Replace(form, "%d", move, 1)
}

// checkFoldLineOps は、閉じた範囲のあるバッファの行単位の操作の結果（テキスト、レジスター、カーソルの行）が、範囲の無いバッファで、
// 閉じた範囲の全体を行の範囲として明示した同じ操作の結果と同じかを、種 seed で count 回確かめる。
// 回数、上下どちらへの選択、ドットリピート、マクロの再生も混ぜる。
func checkFoldLineOps(t *testing.T, seed uint64, count int) {
	t.Helper()
	h := startFoldRun(t)
	rng := rand.New(rand.NewPCG(seed, 764)) //nolint:gosec // テストの入力を作るだけで、暗号には使わない
	for range count {
		c := randomFoldCase(rng)
		op := foldLineOps[rng.IntN(len(foldLineOps))]
		form := op.keys[rng.IntN(len(op.keys))]
		bs := c.blocks()
		at := slices.IndexFunc(bs, func(b foldBlock) bool { return b.first == c.cursor.Line })
		n := 1 + rng.IntN(min(3, len(bs)-at))
		up := strings.HasPrefix(form, "V") && rng.IntN(3) == 0
		first, last := at, at+n-1
		if up {
			n = 1 + rng.IntN(min(3, at+1))
			first, last = at-n+1, at
		}
		keys := lineKeys(form, n, up)
		if rng.IntN(3) == 0 {
			c.macro, keys = keys, "@a"
		}
		plain := c.open()
		plain.cursor = buffer.Position{Line: bs[first].first}
		got := h.foldRun(c, keys, nil)
		want := h.foldRun(plain, op.explicit(bs[first].first, bs[last].last), nil)
		gotLine, wantLine := got.cursor.Line, want.cursor.Line
		if strings.HasPrefix(form, "V") {
			wantLine = gotLine // 選択の後のカーソルは、選び方（上下）と操作で違うので、ここでは比べない
		}
		// 消した後のカーソルの行が閉じた範囲の最後の行なら、残る行に置く。
		if m := got.mask; wantLine < len(m) && m[wantLine] == '-' {
			wantLine = strings.LastIndexByte(m[:wantLine], '#')
		}
		if got.text != want.text || got.reg.Text != want.reg.Text || got.reg.Linewise != want.reg.Linewise || gotLine != wantLine {
			t.Fatalf("%s\nキー %s\n got %v\nwant %v", c, keys, got, want)
		}
	}
}

// 閉じた範囲のあるバッファの行単位の操作は、範囲の全体を明示した同じ操作と同じ結果になる。
//
// req: FR-469
func TestFoldLineOpsMatchExplicitRange(t *testing.T) {
	checkFoldLineOps(t, 1, 1500)
}

// foldCharOps は、文字単位の編集と、その続きのキー（アンドゥ、ドットリピート）である。
var (
	foldCharOps = []string{
		"x", "3x", "X", "D", "2D", "CX<Esc>", "rZ", "2rZ", "~", "3~", "dw", "d2w", "de", "db", "d2b", "dW", "d$", "d0", "dfo", "dta",
		"diw", "daw", "di(", "da{", "d%", "cwX<Esc>", "ciwX<Esc>", "yw", "yiw", "Y", "ylp", "ylP", "ywP", "gUw", "g~iw", "saiw)", "sd{", "sr{(",
		"d/foo<CR>", "d?ab<CR>", "y/n<CR>", "c/Cd<CR>X<Esc>", "ix<Esc>", "ax<Esc>", "Ix<Esc>", "Ax<Esc>", "3ix<Esc>", "i<BS>x<Esc>", "A<Del>x<Esc>",
		"i<Up>x<Esc>", "i<Down>x<Esc>", "ix<CR>y<Esc>", "vd", "vly", "vled", "vlhcX<Esc>", "vU", "v$d", "v0d", "J", "3J", "gJ",
		"<C-a>", "3<C-x>", "v$<C-a>", "vjg<C-a>",
	}
	foldCharNext = []string{"", "", "", "u", "u<C-r>", ".", "w.", "u.", "xu"}
)

// checkFoldCharOps は、閉じた範囲のあるバッファの文字単位の編集の結果（テキスト、レジスター、カーソル）が、範囲の無いバッファで同じキーを
// 打った結果と同じかを、種 seed で count 回確かめる。編集の後に閉じている範囲は、編集の前にもあった閉じた範囲と同じ中身である
// （見えない行だけが変わった結果にならない）ことも確かめる。
func checkFoldCharOps(t *testing.T, seed uint64, count int) {
	t.Helper()
	h := startFoldRun(t)
	rng := rand.New(rand.NewPCG(seed, 765)) //nolint:gosec // テストの入力を作るだけで、暗号には使わない
	for range count {
		c := randomFoldCase(rng)
		op, next := foldCharOps[rng.IntN(len(foldCharOps))], foldCharNext[rng.IntN(len(foldCharNext))]
		got, want := h.foldRun(c, op, nil), h.foldRun(c.open(), op, nil)
		if want.failed || got.mask[got.cursor.Line] == '#' {
			next = "" // 失敗した操作と、空の行の x のように何もしない操作は、範囲を開かない。続く . と w は、開いたバッファとは違ってよい
		} else if next != "" {
			got, want = h.foldRun(c, op+next, nil), h.foldRun(c.open(), op+next, nil)
		}
		if m := got.mask; want.cursor.Line < len(m) && m[want.cursor.Line] == '-' && got.cursor.Line == strings.LastIndexByte(m[:want.cursor.Line], '#') {
			want.cursor = got.cursor // 最後の行まで消して（2D など）、上の閉じた範囲の最後の行へ移るときは、残る行に置く
		}
		if got.text != want.text || got.reg.Text != want.reg.Text || got.reg.Linewise != want.reg.Linewise || got.cursor != want.cursor || got.failed != want.failed {
			t.Fatalf("%s\nキー %s\n got %v\nwant %v", c, op+next, got, want)
		}
		// 範囲の最後の空の行は、比べる前に除く。範囲のすぐ下の行をつなぐか消すと、編集に合わせたずらし方が、最後の空の行だけを範囲から外すことがある。
		var before []string
		for _, i := range c.closed {
			before = append(before, strings.TrimRight(strings.Join(c.lines[c.folds[i].StartLine:c.folds[i].EndLine], "\n"), "\n"))
		}
		lines := strings.Split(got.text, "\n")
		for l := 0; l < len(got.mask); l++ {
			if got.mask[l] != '#' {
				continue
			}
			end := l + 1
			for end < len(got.mask) && got.mask[end] == '-' {
				end++
			}
			if block := strings.TrimRight(strings.Join(lines[l:end], "\n"), "\n"); !slices.Contains(before, block) {
				t.Fatalf("%s\nキー %s\n 閉じた範囲の中が変わっている: %q\n got %v", c, op+next, block, got)
			}
		}
	}
}

// 文字単位の編集は、閉じた範囲が無いときと同じ結果になり、一部だけが変わる範囲を開く。
//
// req: FR-469
func TestFoldCharOpsMatchOpen(t *testing.T) {
	checkFoldCharOps(t, 1, 1500)
}

// checkFoldCursor は、無作為なキーの列を打つ間、カーソルが隠した行に残らず、インサートモードではカーソルの行の範囲が開いていることを確かめる。
func checkFoldCursor(t *testing.T, seed uint64, count int) {
	t.Helper()
	h := startFoldRun(t)
	rng := rand.New(rand.NewPCG(seed, 766)) //nolint:gosec // テストの入力を作るだけで、暗号には使わない
	moves := []string{
		"j", "k", "3j", "2k", "gj", "gk", "G", "gg", "5G", "9G", "w", "b", "e", "3w", "0", "$", "3$", "l", "h", "fo", "%", "}", "{", "/foo<CR>", "?ab<CR>", "n", "N",
		"<C-o>", "<C-d>", "<C-u>", "<C-e>", "<C-y>", "<C-f>", "<C-b>", "5zt", "zz", "zM", "zR", "za", "zc", "zo", "zO", "zC", ":4<CR>", ":/a/<CR>",
	}
	edits := []string{
		"dd", "2dd", "dj", "dk", "x", "p", "P", "yy", "yj", "yw", "J", "o<Esc>", "Oab<CR>c<Esc>", "ccX<Esc>", ">", "<lt>", "u", "<C-r>", ".", "3.", "dw", "D", "dG", "dgg",
		"dip", "di{", "d}", "d/a<CR>", ":d<CR>", ":s/a/Z/e<CR>", ":%s/$/x/<CR>", ":g/o/d<CR>", ":1,3d<CR>", "gcc", "gUU", "sd{",
		"v", "V", "Vj", "vj", "Vd", "Vjy", "vjd", "V>", "VjJ", "gv", "o", "d", "y", "<Esc>", "<Esc>", "<Space>a", "afo<CR>o<Esc>",
		"ix<Esc>", "i<Up><Up><Esc>", "i<Down><BS><Esc>", "A<Del><Del><Esc>", "VjIx<Esc>", "qajddq", "@a", "@@",
	}
	for range count {
		c := randomFoldCase(rng)
		var keys strings.Builder
		for range 12 {
			if rng.IntN(2) == 0 {
				keys.WriteString(moves[rng.IntN(len(moves))])
			} else {
				keys.WriteString(edits[rng.IntN(len(edits))])
			}
		}
		n := 0
		h.foldRun(c, keys.String(), func(bs *bufferState) {
			n++
			st := bs.state
			s, ok := bs.folds.ClosedAt(st.Cursor().Line)
			if !ok || st.Mode() == command.ModeCommandLine {
				return
			}
			if st.Mode() == command.ModeInsert || st.Cursor().Line != s.Start {
				t.Errorf("%s\nキー %s の %d 個目の後、%v でカーソル %+v が閉じた範囲 %+v にある", c, keys.String(), n, st.Mode(), st.Cursor(), s)
			}
			if start, end, linewise, ok := st.Selection(); ok && linewise {
				if a, b := bs.folds.Head(start.Line), bs.folds.Next(end.Line); a != start.Line || b != end.Line+1 {
					t.Errorf("%s\nキー %s の %d 個目の後、行単位の選択 %d〜%d が閉じた範囲の途中で切れている", c, keys.String(), n, start.Line, end.Line)
				}
			}
		})
		if t.Failed() {
			return
		}
	}
}

// どの操作の後も、カーソルは見えている行にあり、行単位の選択は閉じた範囲の全体を含む。
//
// req: FR-468, FR-469
func TestFoldCursorStaysVisible(t *testing.T) {
	checkFoldCursor(t, 1, 600)
}
