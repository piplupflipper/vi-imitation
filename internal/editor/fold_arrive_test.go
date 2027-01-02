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
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/option"
)

// indentFolds は、字下げから折りたためる範囲を求める（tree-sitter の拡張機能の代わり）。より深い行が続く行から、その最後の空でない行までである。
// 続く行が同じ深さの "}" なら、それも含める。
func indentFolds(lines []string) []ext.FoldRange {
	depth := func(l string) int { return len(l) - len(strings.TrimLeft(l, " ")) }
	var out []ext.FoldRange
	for i, head := range lines {
		if strings.TrimSpace(head) == "" {
			continue
		}
		end := i + 1
		for j := i + 1; j < len(lines); j++ {
			if strings.TrimSpace(lines[j]) == "" {
				continue
			}
			if depth(lines[j]) <= depth(head) {
				if end > i+1 && j == end && depth(lines[j]) == depth(head) && strings.TrimSpace(lines[j]) == "}" {
					end = j + 1
				}
				break
			}
			end = j + 1
		}
		if end > i+1 {
			out = append(out, ext.FoldRange{StartLine: i, EndLine: end})
		}
	}
	return out
}

// bufLines は、バッファ b の行を返す。
func bufLines(b *buffer.Buffer) []string {
	out := make([]string, b.LineCount())
	for l := range out {
		out[l] = b.Line(l)
	}
	return out
}

// startFoldArrive は、字下げを 4 個のスペースで作るエディタを始める。
func startFoldArrive(t *testing.T, text string) *harness {
	t.Helper()
	opts := map[string]option.Value{option.IndentUseSpaces: option.BoolValue(true), option.IndentWidth: option.IntValue(4)}
	return mouseStart(t, Config{Options: opts}, map[string]string{"a.txt": text}, "a.txt")
}

// 閉じた範囲の上の編集の後に届いた一覧で、外側の閉じた範囲がカーソルの行を隠すときは、外側だけを開き、カーソルの行から始まる範囲は
// 閉じたまま残す。続く行単位の操作は、色の付いた（閉じた 1 行に見えている）範囲の全体に働く。
//
// req: FR-468, FR-469
func TestFoldArriveHidesClosedFold(t *testing.T) {
	const text = "def a():\n    x = 1\n    return x\n\ndef b():\n    y = 2\n    return y\n\nprint(a())\n"
	for _, tc := range []struct{ keys, want string }{
		{"d", "def a():|    x = 1|    return x|||print(a())"},
		{">", "def a():|    x = 1|    return x||        def b():|            y = 2|            return y||print(a())"},
		{"<Esc>dd", "def a():|    x = 1|    return x|||print(a())"},
	} {
		h := startFoldArrive(t, text)
		h.setFold(h.version(), ext.FoldRange{StartLine: 0, EndLine: 3}, ext.FoldRange{StartLine: 4, EndLine: 7})
		h.keys("zM5GV>")
		h.checkFold("一覧の前", "#--.#--..")
		// b が 1 段深くなって a の中に入り、閉じた a が b を隠す。
		h.setFold(h.version(), ext.FoldRange{StartLine: 0, EndLine: 7}, ext.FoldRange{StartLine: 4, EndLine: 7})
		h.checkFold("一覧の後", "....#--..")
		h.keys(tc.keys)
		h.settle()
		if got := strings.ReplaceAll(h.text(), "\n", "|"); got != tc.want {
			t.Errorf("V> の後の %s = %s, want %s", tc.keys, got, tc.want)
		}
	}
}

// 閉じた範囲を cc で 1 行に書き直した後に、閉じ括弧の無い範囲がファイルの最後の "}" まで伸びた一覧だけが届いても、利用者が閉じていない後ろの
// 行は閉じない。続く操作は、書き直した 1 行に働く。
//
// req: FR-468, FR-469
func TestFoldArriveAfterRewrite(t *testing.T) {
	const text = "a\nfunc f() {\n1\n2\n}\nm\nfunc g() {\n3\n}\ne\n"
	for _, tc := range []struct{ typed, keys, want string }{
		{"ccfunc f() {<Esc>", "o9<Esc>", "a|func f() {|9|m|func g() {|3|}|e"},
		{"ccfunc f() {<Esc>", "dd", "a|m|func g() {|3|}|e"},
		{"ccfunc f() {", "9", "a|func f() {9|m|func g() {|3|}|e"}, // インサートモードの途中に届く
	} {
		h := startFoldArrive(t, text)
		h.setFold(h.version(), ext.FoldRange{StartLine: 1, EndLine: 5}, ext.FoldRange{StartLine: 6, EndLine: 9})
		h.keys("zM2G")
		h.checkFold("閉じた後", ".#---.#--.")
		h.keys(tc.typed)
		h.checkFold("書き直した後", "...#--.")
		h.setFold(h.version(), ext.FoldRange{StartLine: 1, EndLine: 6}, ext.FoldRange{StartLine: 3, EndLine: 6})
		h.checkFold("一覧の後", "...#--.")
		h.keys(tc.keys)
		h.settle()
		if got := strings.ReplaceAll(h.text(), "\n", "|"); got != tc.want {
			t.Errorf("%s の後の %s = %s, want %s", tc.typed, tc.keys, got, tc.want)
		}
	}
}

// カーソルが、外側の閉じた範囲の残る行にあるときは、新しい一覧で範囲が広がっても開かない。何段も隠れるときは、見えるまで開く。
//
// req: FR-468
func TestFoldArriveKeepsHead(t *testing.T) {
	h := startFoldArrive(t, "a\nb\nc\nd\ne\nf\n")
	f := func(start, end int) ext.FoldRange { return ext.FoldRange{StartLine: start, EndLine: end} }
	h.setFold(h.version(), f(1, 3))
	h.keys("zMj")
	h.checkFold("閉じた後", ".#-...")
	h.setFold(h.version(), f(1, 5))
	h.checkFold("残る行にいるまま広がる", ".#---.")
	h.setFold(h.version(), f(0, 6), f(1, 5), f(3, 5))
	h.keys("zM")
	h.checkFold("すべて閉じる", "#-----")
	h.keys("zRjjj")
	h.settle()
	h.e.do(func() { // 開いた範囲の中の行にカーソルを置いたまま、すべて閉じた状態から一覧が届く
		h.cur().folds.CloseAll()
		h.e.setFolds("x", ext.FoldSetParams{Buffer: h.cur().id, Version: ext.Version(h.cur().buf.Version()), Folds: []ext.FoldRange{f(0, 6), f(1, 5), f(3, 5)}})
	})
	h.checkFold("2 段の中の行", "...#-.")
	if got := h.cursor(); got.Line != 3 {
		t.Errorf("カーソル = %+v, want 3 行目", got)
	}
}

// lineEdit は、行単位の操作が、範囲を明示して働いたときの、行の列の変え方である。
type lineEdit func(ls []string) []string

func eachLine(f func(l string) string) lineEdit {
	return func(ls []string) []string {
		out := make([]string, len(ls))
		for i, l := range ls {
			out[i] = f(l)
		}
		return out
	}
}

var (
	lineDelete = lineEdit(func([]string) []string { return nil })
	lineKeep   = lineEdit(slices.Clone[[]string])
	lineUpper  = eachLine(strings.ToUpper)
	lineAppend = eachLine(func(l string) string { return l + "x" })
	lineInsert = eachLine(func(l string) string {
		body := strings.TrimLeft(l, " ")
		return l[:len(l)-len(body)] + "x" + body
	})
	lineIndent = eachLine(func(l string) string {
		if l == "" {
			return l
		}
		return "    " + l
	})
	lineDedent = eachLine(func(l string) string { return l[min(4, len(l)-len(strings.TrimLeft(l, " "))):] })
)

// arriveOp は、行単位の操作のキーと、その変え方である。dot は . で繰り返せるか、reg はレジスターへ入れるかである。
type arriveOp struct {
	keys     string
	edit     lineEdit
	dot, reg bool
}

var (
	arriveNormal = []arriveOp{
		{"dd", lineDelete, true, true},
		{"yy", lineKeep, false, true},
		{"gUU", lineUpper, true, false},
		{">", lineIndent, true, false},
		{"<lt>", lineDedent, true, false},
		{":d<CR>", lineDelete, false, true},
		{":s/$/x/<CR>", lineAppend, false, false},
	}
	arriveVisual = []arriveOp{
		{"d", lineDelete, true, true},
		{"y", lineKeep, false, true},
		{"U", lineUpper, true, false},
		{">", lineIndent, true, false},
		{"<lt>", lineDedent, true, false},
		{"Ax<Esc>", lineAppend, true, false},
		{"Ix<Esc>", lineInsert, true, false},
	}
)

// foldArrival は、編集のたびに拡張機能が範囲の一覧を作り、キーの間に届ける場面である。
type foldArrival struct {
	t    *testing.T
	e    *Editor
	bs   *bufView
	rng  *rand.Rand
	late int // 一覧が届くまでのキーの数の上限
	lose int // 0 でなければ、一覧は lose 回に 1 回届かない
	n    int // 打ったキーの数
	log  []string

	due  []int
	sent []ext.FoldSetParams
}

// list は、今のバッファの一覧を作り、届く時機を決める。
func (a *foldArrival) list() {
	if a.lose > 0 && a.rng.IntN(a.lose) == 0 {
		return
	}
	due := a.n + a.rng.IntN(a.late+1)
	if n := len(a.due); n > 0 {
		due = max(due, a.due[n-1])
	}
	a.due = append(a.due, due)
	a.sent = append(a.sent, ext.FoldSetParams{Buffer: a.bs.id, Version: ext.Version(a.bs.buf.Version()), Folds: indentFolds(bufLines(a.bs.buf))})
}

// key は、キー k を打ち、テキストが変わったら一覧を作り、時機の来た一覧を届ける。
func (a *foldArrival) key(k editcmd.Key) {
	v := a.bs.buf.Version()
	a.e.feedKey(k)
	a.n++
	a.log = append(a.log, k.String())
	if a.bs.buf.Version() != v {
		a.list()
	}
	for len(a.due) > 0 && a.due[0] <= a.n {
		a.e.setFolds("x", a.sent[0])
		a.log = append(a.log, fmt.Sprintf("[一覧 %d → %s]", a.sent[0].Version, maskOf(a.bs.bufferState)))
		a.due, a.sent = a.due[1:], a.sent[1:]
	}
	st := a.bs.state
	if s, ok := a.bs.folds.ClosedAt(st.Cursor().Line); ok && s.Start != st.Cursor().Line && st.Mode() != command.ModeCommandLine {
		a.fail("カーソル %+v が閉じた範囲 %+v に隠れている", st.Cursor(), s)
	}
}

func (a *foldArrival) keys(s string) {
	for _, k := range editcmd.MustParseKeys(s) {
		a.key(k)
	}
}

func (a *foldArrival) fail(format string, args ...any) {
	a.t.Fatalf("%s\nキー %s\n今の行 %q %s", fmt.Sprintf(format, args...), strings.Join(a.log, " "), bufLines(a.bs.buf), maskOf(a.bs.bufferState))
}

// block は、行 line から n 個の、画面に 1 行で出すまとまり（foldBlock）の、最初の行と最後の行を返す。まとまりが足りなければ ok が false である。
func (a *foldArrival) block(line, n int) (b foldBlock, ok bool) {
	mask := maskOf(a.bs.bufferState)
	for line > 0 && mask[line] == '-' {
		line--
	}
	b.first = line
	for range n {
		if line >= len(mask) {
			return b, false
		}
		line++
		for line < len(mask) && mask[line] == '-' {
			line++
		}
	}
	b.last = line - 1
	return b, true
}

// op は、行単位の操作 o のキーを打ち、最後に範囲を決めるキーの直前に画面に見えていた範囲（ビジュアルモードなら色の付いた行）だけが、
// その全体にわたって変わったかを確かめる。rows は、ノーマルモードの操作の行の数（見えている行）である。
// 操作の範囲の行の数（見えている行）を返す。
func (a *foldArrival) op(prefix string, o arriveOp, rows int) int {
	st := a.bs.state
	ks := editcmd.MustParseKeys(prefix + o.keys)
	last := len(ks) - 1
	if i := strings.Index(o.keys, "x<Esc>"); i == 1 {
		last = 0 // I と A は、入力の位置を置くキーで範囲が決まる
	}
	for _, k := range ks[:last] {
		a.key(k)
	}
	var b foldBlock
	if start, end, linewise, ok := st.Selection(); ok {
		if !linewise {
			a.fail("選択が行単位でない")
		}
		b = foldBlock{start.Line, end.Line}
		first, _ := a.block(b.first, 1)
		end, _ := a.block(b.last, 1)
		if first.first != b.first || end.last != b.last {
			a.fail("選択 %+v が閉じた範囲の途中で切れている", b)
		}
		rows = 0
		for l := b.first; l <= b.last; rows++ {
			f, _ := a.block(l, 1)
			l = f.last + 1
		}
	} else if b, ok = a.block(st.Cursor().Line, rows); !ok {
		a.fail("行が足りない")
	}
	lines := bufLines(a.bs.buf)
	picked := lines[b.first : b.last+1]
	want := slices.Concat(lines[:b.first], o.edit(picked), lines[b.last+1:])
	if len(want) == 0 {
		want = []string{""}
	}
	for _, k := range ks[last:] {
		a.key(k)
	}
	if got := bufLines(a.bs.buf); !slices.Equal(got, want) {
		a.fail("%s の範囲 %+v の結果が違う\nwant %q", prefix+o.keys, b, want)
	}
	if reg, _ := st.Registers().Get(0); o.reg && (reg.Text != strings.Join(picked, "\n") || !reg.Linewise) {
		a.fail("%s のレジスター = %q, want %q", prefix+o.keys, reg.Text, picked)
	}
	return rows
}

// randomIndentLines は、字下げで入れ子にした無作為な行を作る。
func randomIndentLines(rng *rand.Rand) []string {
	var out []string
	depth := 0
	for i := range 6 + rng.IntN(14) {
		if rng.IntN(8) == 0 {
			out = append(out, "")
			continue
		}
		out = append(out, fmt.Sprintf("%*sn%d", depth*4, "", i))
		switch rng.IntN(5) {
		case 0, 1:
			depth = min(depth+1, 3)
		case 2:
			if depth > 0 {
				depth--
				out = append(out, strings.Repeat(" ", depth*4)+"}")
			}
		case 3:
			depth = rng.IntN(depth + 1)
		}
	}
	return out
}

// checkFoldArrive は、一覧がキーの間に届く場面で、行単位の操作が、打つ直前に見えていた範囲の全体を明示した同じ操作と同じ結果になるかを、
// 種 seed で count 列確かめ、比べた操作の数を返す。一覧は、すぐ届く、数キー遅れる、大きく遅れる、ときどき届かない、のどれかにする。
func checkFoldArrive(t *testing.T, seed uint64, count int) (compared int) {
	t.Helper()
	h := startFoldArrive(t, "a\n")
	rng := rand.New(rand.NewPCG(seed, 767)) //nolint:gosec // テストの入力を作るだけで、暗号には使わない
	others := []string{"j", "k", "2j", "G", "gg", "zM", "zM", "zR", "za", "zc", "zo", "zC", "u", "u", "<C-r>", "w", "}", "/n1<CR>", ":%s/}/x/<CR>", ":2<CR>"}
	edits := []string{"p", "P", "x", "o    y<Esc>", "Oz<Esc>", "J", "ix<CR>y<Esc>", "A<BS><Esc>"}
	h.e.do(func() {
		for range count {
			e, bs := h.e, h.cur()
			e.replaceBuffer(bs.bufferState, buffer.New(strings.Join(randomIndentLines(rng), "\n")+"\n"))
			a := &foldArrival{t: t, e: e, bs: bs, rng: rng}
			a.late = []int{0, 0, 5, 11}[rng.IntN(4)]
			if rng.IntN(3) == 0 {
				a.lose = 2 + rng.IntN(3)
			}
			a.log = append(a.log, fmt.Sprintf("%q", bufLines(bs.buf)))
			e.setFolds("x", ext.FoldSetParams{Buffer: bs.id, Version: ext.Version(bs.buf.Version()), Folds: indentFolds(bufLines(bs.buf))})
			a.keys("zM")
			var dot lineEdit // . で繰り返す変え方。nil なら比べない
			dotRows, dotReg := 0, false
			for range 14 {
				st := bs.state
				// 空白だけの行の > と I、空のバッファの dd は、変え方の決まりが別なので、作られたらこの列を終える。
				if bs.buf.Text() == "" || slices.ContainsFunc(bufLines(bs.buf), func(l string) bool { return l != "" && strings.TrimSpace(l) == "" }) {
					break
				}
				visual := st.Mode() == command.ModeVisualLine
				switch r := rng.IntN(10); {
				case visual && r < 3:
					a.keys([]string{"j", "k", "o"}[rng.IntN(3)])
				case visual && r < 4:
					a.keys("<Esc>")
				case visual:
					o := arriveVisual[rng.IntN(len(arriveVisual))]
					n := a.op("", o, 0)
					compared++
					if o.dot {
						dot, dotRows, dotReg = o.edit, n, o.reg
					}
				case r < 2:
					a.keys("V")
				case r < 5:
					o := arriveNormal[rng.IntN(len(arriveNormal))]
					n, prefix := 1, ""
					if _, ok := a.block(st.Cursor().Line, 2); ok && o.keys[0] != ':' && a.late == 0 && rng.IntN(3) == 0 {
						n, prefix = 2, "2" // 遅れて届く一覧で行が減ると、2 行に足りなくなることがあるので、すぐ届くときだけ
					}
					a.op(prefix, o, n)
					compared++
					if o.dot {
						dot, dotRows, dotReg = o.edit, n, o.reg
					}
				case r < 7 && dot != nil:
					if _, ok := a.block(st.Cursor().Line, dotRows); !ok {
						a.keys("gg")
						continue
					}
					a.op("", arriveOp{keys: ".", edit: dot, reg: dotReg}, dotRows)
					compared++
				case r < 8:
					a.keys(edits[rng.IntN(len(edits))])
					dot = nil
				default:
					a.keys(others[rng.IntN(len(others))])
				}
			}
			a.keys("<Esc><Esc>")
		}
	})
	return compared
}

// 新しい一覧がキーの間に届いても、行単位の操作は、打つ直前に見えていた範囲の全体に働き、カーソルは隠れない。
//
// req: FR-468, FR-469
func TestFoldArriveMatchesVisible(t *testing.T) {
	if n := checkFoldArrive(t, 1, 1500); n < 5000 {
		t.Errorf("比べた操作 = %d, want 5000 以上", n)
	}
}
