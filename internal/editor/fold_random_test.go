package editor

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/option"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// foldPair は、同じキーを受ける 2 つのエディタである。folded は閉じた範囲を含むバッファ、plain は、その範囲の隠した行を除いたバッファを開いている。
type foldPair struct {
	t             *testing.T
	folded, plain *harness
	// lines は、plain の行ごとの、folded の行の番号である。heads は、folded の閉じた範囲の残る行である。
	lines []int
	heads map[int]bool
}

// newFoldPair は、無作為な行と範囲で foldPair を作る。閉じた範囲は、表示領域の行数より多くし、入れ子の範囲と開いた範囲を混ぜる。
// 閉じた範囲の残る行は、折り返さず、横にスクロールもしない長さにする（閉じた行は折り返さず、横にも動かないので、長いと plain と違う）。
func newFoldPair(t *testing.T, rng *rand.Rand, wrap bool, margin, height int) *foldPair {
	t.Helper()
	p := &foldPair{t: t, heads: map[int]bool{}}
	var all, shown []string
	var folds []ext.FoldRange
	var closed []int // 閉じる範囲の残る行。内側の範囲を先に閉じる
	line := func(short bool) string {
		n := rng.IntN(30)
		if wrap && !short && rng.IntN(4) == 0 {
			n = rng.IntN(38 * (height + 3)) // 表示領域より高い行も作る
		}
		return fmt.Sprintf("%d:", len(all)) + strings.Repeat("abcdefg hij", n/11+1)[:n]
	}
	keep := func(s string) {
		p.lines = append(p.lines, len(all))
		all, shown = append(all, s), append(shown, s)
	}
	for range 40 + rng.IntN(60) {
		switch rng.IntN(5) {
		case 0, 1: // 閉じた範囲
			start, n := len(all), 2+rng.IntN(12)
			p.heads[start] = true
			keep(line(true))
			for len(all) < start+n {
				all = append(all, line(false))
			}
			folds = append(folds, ext.FoldRange{StartLine: start, EndLine: start + n})
			if n > 4 && rng.IntN(2) == 0 {
				folds = append(folds, ext.FoldRange{StartLine: start + 1, EndLine: start + 3})
				if rng.IntN(2) == 0 {
					closed = append(closed, start+1)
				}
			}
			closed = append(closed, start)
		case 2: // 開いた範囲
			folds = append(folds, ext.FoldRange{StartLine: len(all), EndLine: len(all) + 2})
			keep(line(false))
			keep(line(false))
		default:
			keep(line(false))
		}
	}
	opts := map[string]option.Value{
		option.LineWrapEnabled: option.BoolValue(wrap),
		option.ScrollMargin:    option.IntValue(margin),
		option.ScrollbarShow:   option.BoolValue(true),
	}
	open := func(lines []string) *harness {
		return mouseStart(t, Config{Options: opts}, map[string]string{"a.txt": strings.Join(lines, "\n") + "\n"}, "a.txt")
	}
	p.folded, p.plain = open(all), open(shown)
	p.folded.setFold(p.folded.version(), folds...)
	p.folded.e.do(func() {
		for _, l := range closed {
			p.folded.e.cur.folds.Close(l, 1)
		}
	})
	p.resize(height + 3)
	return p
}

// each は、2 つのエディタのそれぞれに f を行う。
func (p *foldPair) each(f func(h *harness)) {
	p.t.Helper()
	f(p.folded)
	f(p.plain)
}

// send は、キー s を、画面の row 行目の col 列目のマウスの位置を付けて h へ 1 つずつ送る。1 つ送るたびに、処理し終えて描くまで待つ。
// 続けて届いたキーは、間を描かずに処理されることがある。i<Down><Down><Up><Esc> のように行って戻るキーは、間を描いたかどうかで
// 最初の行が変わる（折りたたみが無くても変わる）ので、2 つのエディタで描く回数をそろえる。
func (p *foldPair) send(h *harness, s string, row, col int) {
	p.t.Helper()
	for _, k := range editcmd.MustParseKeys(s) {
		h.term.in <- TermEvent{Key: k, MouseRow: row, MouseCol: col}
		h.sent++
		h.settle()
		h.e.do(func() { h.e.render() })
	}
}

func (p *foldPair) keys(s string) {
	p.t.Helper()
	p.each(func(h *harness) { p.send(h, s, 0, 0) })
}

// resize は、端末の行数を rows にして、描くまで待つ。
func (p *foldPair) resize(rows int) {
	p.t.Helper()
	rows = max(rows, 4)
	p.each(func(h *harness) {
		h.term.in <- TermEvent{Resize: true, Width: 40, Height: rows}
		h.eventually("大きさの変更", func() bool { return h.e.renderer.Height == rows })
		h.e.do(func() { h.e.render() })
	})
}

// mouse は、画面の row 行目の col 列目のマウスの出来事を送る。
func (p *foldPair) mouse(key string, row, col int) {
	p.t.Helper()
	p.each(func(h *harness) { p.send(h, key, row, col) })
}

// foldView は、比べる画面の状態である。行の番号は plain のものに直す。
type foldView struct {
	top, skip, bot, line, byte int
	cursor                     ui.Cursor
	thumb                      string
}

// view は、h の画面の状態と、表示領域の行ごとの文字列を返す。index は、バッファの行の番号を plain の行の番号に直す関数である。
func (p *foldPair) view(h *harness, index func(int) int, onHead func(int) bool) (v foldView, rows []string) {
	h.e.do(func() {
		r, c := h.e.renderer, h.e.cur.state.Cursor()
		v = foldView{top: index(r.Top()), skip: r.Skip(), bot: index(r.Botline()), line: index(c.Line), byte: c.Byte}
		for i := range r.TextRows() {
			hit := r.HitTest(i+1, r.Width-1, ui.HitNone)
			if hit.Area == ui.HitScrollbar && hit.Thumb {
				v.thumb += fmt.Sprintf("%d:%d-%d ", i, index(hit.Line), index(hit.LineEnd))
			}
		}
		if onHead(c.Line) {
			c.Byte = -1
		}
		h.term.mu.Lock()
		defer h.term.mu.Unlock()
		v.cursor = h.term.last.Cursor
		if c.Byte < 0 {
			v.cursor.Col = 0 // 閉じた範囲のカーソルは、本文の 0 列目に描く
		}
		rows = strings.Split(h.term.last.Grid.String(), "\n")[1 : r.TextRows()+1]
	})
	return v, rows
}

// compare は、2 つのエディタの表示の位置、カーソル、つまみ、本文が、隠した行を除いて同じかを確かめる。
func (p *foldPair) compare(what string) {
	p.t.Helper()
	toPlain := map[int]int{}
	for i, l := range p.lines {
		toPlain[l] = i
	}
	index := func(l int) int {
		if i, ok := toPlain[l]; ok {
			return i
		}
		// 最後の行の次の行のほかは、隠した行に着いてはならない。
		if l > p.lines[len(p.lines)-1] {
			return len(p.lines)
		}
		return -l
	}
	got, gotRows := p.view(p.folded, index, func(l int) bool { return p.heads[l] })
	want, wantRows := p.view(p.plain, func(l int) int { return l }, func(l int) bool { return l < len(p.lines) && p.heads[p.lines[l]] })
	if got != want {
		p.t.Fatalf("%s:\n got %+v\nwant %+v\n got:\n%s\nwant:\n%s", what, got, want, strings.Join(gotRows, "\n"), strings.Join(wantRows, "\n"))
	}
	for i := range wantRows {
		g, _, _ := strings.Cut(gotRows[i], " ⋯")
		if g = strings.TrimRight(g, " "); g != strings.TrimRight(wantRows[i], " ") {
			p.t.Fatalf("%s: %d 行目 = %q, want %q", what, i, gotRows[i], wantRows[i])
		}
	}
}

// step は、無作為な操作を 1 つ行い、その説明を返す。行の番号を打つ操作（G と z）は、それぞれの行の番号で打つ。
func (p *foldPair) step(rng *rand.Rand, height int) string {
	p.t.Helper()
	count := ""
	if rng.IntN(3) == 0 {
		count = fmt.Sprint(1 + rng.IntN(12))
	}
	pick := func(ks ...string) string { return ks[rng.IntN(len(ks))] }
	switch rng.IntN(12) {
	case 0, 1, 2:
		k := count + pick("j", "k", "gj", "gk")
		p.keys(k)
		return k
	case 3, 4, 5:
		k := count + pick("<C-e>", "<C-y>", "<C-d>", "<C-u>")
		p.keys(k)
		return k
	case 6:
		// $ は閉じた範囲を開く（FR-468）ので、閉じた範囲の上では打たない。
		k := pick("<C-f>", "<C-b>", "2<C-f>", "zt", "zz", "zb", "z<CR>", "z.", "z-", "Vj<Esc>", "$")
		if k == "$" && p.heads[p.folded.cursor().Line] {
			k = "j"
		}
		p.keys(k)
		return k
	case 7:
		i, k := rng.IntN(len(p.lines)), pick("G", "zt", "zz", "zb", "G$")
		if p.heads[p.lines[i]] {
			k = strings.TrimSuffix(k, "$")
		}
		p.send(p.folded, fmt.Sprint(p.lines[i]+1)+k, 0, 0)
		p.send(p.plain, fmt.Sprint(i+1)+k, 0, 0)
		return fmt.Sprintf("%d%s", i+1, k)
	case 8:
		rows := height + 3 - rng.IntN(5)
		p.resize(rows)
		return fmt.Sprintf("端末を %d 行にする", rows)
	case 9:
		row, col := 1+rng.IntN(height), rng.IntN(39)
		k := pick("<ScrollWheelDown>", "<ScrollWheelUp>", "<LeftMouse><LeftRelease>")
		p.mouse(k, row, col)
		return fmt.Sprintf("%s (%d,%d)", k, row, col)
	case 10:
		// スクロールバーのつまみを掴んで動かす。
		from := -1
		p.plain.e.do(func() {
			for i := range p.plain.e.renderer.TextRows() {
				if h := p.plain.e.renderer.HitTest(i+1, 39, ui.HitNone); h.Thumb {
					from = i + 1
				}
			}
		})
		if from < 0 {
			return "つまみが無い"
		}
		to := 1 + rng.IntN(height)
		p.mouse("<LeftMouse>", from, 39)
		p.mouse("<LeftDrag>", to, 39)
		p.mouse("<LeftRelease>", to, 39)
		return fmt.Sprintf("つまみを %d 行目から %d 行目へ", from, to)
	default:
		// 表示領域の外へドラッグして送り、選択を終える。
		row := pick("0", "20")
		p.mouse("<LeftMouse>", 2, 1)
		if row == "0" {
			p.mouse("<LeftDrag>", 0, 1)
		} else {
			p.mouse("<LeftDrag>", height+2, 1)
		}
		p.mouse("<LeftRelease>", 2, 1)
		p.keys("<Esc>")
		return "表示領域の外へドラッグ " + row
	}
}

// checkFoldPairs は、行を折り返すか、余白、表示領域の行数の組ごとに、種 seed で無作為な操作を steps 回行って比べる。
func checkFoldPairs(t *testing.T, seed uint64, steps int) {
	t.Helper()
	for i, tc := range []struct {
		wrap           bool
		margin, height int
	}{{false, 0, 9}, {false, 3, 9}, {true, 0, 9}, {true, 2, 9}, {true, 5, 7}, {false, 99, 8}, {true, 3, 2}} {
		t.Run(fmt.Sprintf("seed=%d,wrap=%v,margin=%d", seed, tc.wrap, tc.margin), func(t *testing.T) {
			t.Parallel()
			rng := rand.New(rand.NewPCG(seed, uint64(i))) //nolint:gosec // テストの入力を作るだけで、暗号には使わない
			p := newFoldPair(t, rng, tc.wrap, tc.margin, tc.height)
			p.compare("初め")
			var done []string
			for range steps {
				done = append(done, p.step(rng, tc.height))
				p.compare(strings.Join(done, " | "))
			}
		})
	}
}

// 閉じた範囲を含むバッファの、スクロール、上下の移動、マウス、スクロールバーのつまみは、範囲の隠した行を除いたバッファと同じになる。
// 余白、行の折り返しの有無、表示領域の行数より多い範囲、入れ子の範囲を、無作為な操作で確かめる。
//
// req: FR-465
func TestFoldMatchesRemovedLines(t *testing.T) {
	checkFoldPairs(t, 763, 60)
}

// newOpenPair は、同じテキストを開いた 2 つのエディタを作る。folded だけに、resend で開いた範囲を送る。
func newOpenPair(t *testing.T, rng *rand.Rand, wrap bool, margin, height int) (p *foldPair, resend func()) {
	t.Helper()
	p = &foldPair{t: t, heads: map[int]bool{}}
	var lines []string
	for i := range 50 {
		n := rng.IntN(35)
		if wrap && rng.IntN(4) == 0 {
			n = rng.IntN(300)
		}
		lines = append(lines, fmt.Sprintf("%d:", i)+strings.Repeat("x", n))
		p.lines = append(p.lines, i)
	}
	opts := map[string]option.Value{
		option.LineWrapEnabled: option.BoolValue(wrap),
		option.ScrollMargin:    option.IntValue(margin),
		option.ScrollbarShow:   option.BoolValue(true),
	}
	open := func() *harness {
		return mouseStart(t, Config{Options: opts}, map[string]string{"a.txt": strings.Join(lines, "\n") + "\n"}, "a.txt")
	}
	p.folded, p.plain = open(), open()
	p.resize(height + 3)
	return p, func() {
		// 描いた後に一覧が届き、もう一度描くところまでを、範囲の無い側も同じ回数だけ描いて比べる。
		n := rng.IntN(10)
		for i, h := range []*harness{p.folded, p.plain} {
			h.e.do(func() {
				var rs []ext.FoldRange
				for l := 0; l+4 < h.e.cur.buf.LineCount() && n > 0; l += 4 + n%3 {
					rs = append(rs, ext.FoldRange{StartLine: l, EndLine: l + 3})
				}
				if i == 0 {
					h.e.setFolds("x", ext.FoldSetParams{Buffer: h.e.cur.id, Version: ext.Version(h.e.cur.buf.Version()), Folds: rs})
				}
				h.e.render()
			})
		}
	}
}

// checkOpenPairs は、すべて開いた範囲を操作のたびに送り直しても、範囲の無いバッファと画面が同じになるかを、種 seed で無作為に確かめる。
func checkOpenPairs(t *testing.T, seed uint64, steps int) {
	t.Helper()
	for i, tc := range []struct {
		wrap           bool
		margin, height int
	}{{false, 0, 9}, {false, 3, 10}, {true, 0, 9}, {true, 3, 10}, {true, 1, 6}} {
		t.Run(fmt.Sprintf("seed=%d,wrap=%v,margin=%d", seed, tc.wrap, tc.margin), func(t *testing.T) {
			t.Parallel()
			rng := rand.New(rand.NewPCG(seed, 100+uint64(i))) //nolint:gosec // テストの入力を作るだけで、暗号には使わない
			p, resend := newOpenPair(t, rng, tc.wrap, tc.margin, tc.height)
			var done []string
			for range steps {
				if rng.IntN(5) == 0 {
					k := []string{"x", "ox<Esc>", "dd", "u", "zR"}[rng.IntN(5)]
					p.keys(k)
					done = append(done, k)
				} else {
					done = append(done, p.step(rng, tc.height))
				}
				resend()
				// ステータス行のファイルの名前は、テストの一時ディレクトリの番号だけが違う。
				got, want := p.folded.term.screen(), strings.Replace(p.plain.term.screen(), "/002/a.txt", "/001/a.txt", 1)
				if got != want || p.folded.cursor() != p.plain.cursor() || p.folded.viewTop() != p.plain.viewTop() {
					t.Fatalf("%s:\n got 最初の行 %d カーソル %+v\n%s\nwant 最初の行 %d カーソル %+v\n%s", strings.Join(done, " | "),
						p.folded.viewTop(), p.folded.cursor(), got, p.plain.viewTop(), p.plain.cursor(), want)
				}
			}
		})
	}
}

// すべて開いた範囲の一覧が、操作のたびに届き直しても、範囲の無いバッファと画面もカーソルも変わらない。空の一覧も混ぜる。
//
// req: FR-464, FR-465
func TestOpenFoldsKeepScreen(t *testing.T) {
	checkOpenPairs(t, 774, 80)
}
