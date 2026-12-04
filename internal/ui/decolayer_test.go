package ui

import (
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
)

// rawOf は、l の n 行目の範囲を、[start-end style] の文字列にする。前の行から続く始まりは ^、次の行へ続く終わりは $ にする。
func rawOf(l *DecoLayer, n int) []string {
	var out []string
	for _, sp := range l.appendRaw(nil, n, false) {
		start, end := fmt.Sprint(sp.start), fmt.Sprint(sp.end)
		if sp.start == contStart {
			start = "^"
		}
		if sp.end == math.MaxInt {
			end = "$"
		}
		out = append(out, fmt.Sprintf("%s-%s %s", start, end, l.base.styles[sp.style].name))
	}
	return out
}

func edit(sl, sb, el, eb int, text string) buffer.Edit {
	return buffer.Edit{Range: rng(sl, sb, el, eb), Text: text}
}

// 範囲の色は、編集に合わせて、Neovim 0.12.5 の extmark の既定と同じ向きにずらす（始まりへの挿入は範囲の前、終わりへの挿入は範囲の後ろ、
// 内側への挿入は範囲を広げる）。行をまたぐ範囲の行頭と行末は範囲の内側として扱い、1 行の中の置き換えは列を保つ。
//
// req: FR-383
func TestDecoLayerApplyEdit(t *testing.T) {
	tests := []struct {
		name  string
		hs    []Highlight
		lines int
		eds   []buffer.Edit
		want  [][]string // 0 行目からの各行
	}{
		{
			// #529 の再現。見出しの上の行を dd で消すと、見出しの色が新しい行へ移る。
			name: "上の行を消す", lines: 3,
			hs:   []Highlight{{Range: rng(1, 0, 1, 4), Style: "title"}, {Range: rng(2, 0, 2, 1), Style: "x"}},
			eds:  []buffer.Edit{edit(0, 0, 1, 0, "")},
			want: [][]string{{"0-4 title"}, {"0-1 x"}, nil},
		},
		{
			name: "上に行を足す", lines: 2,
			hs:   []Highlight{{Range: rng(0, 0, 0, 4), Style: "title"}},
			eds:  []buffer.Edit{edit(0, 0, 0, 0, "new\n")},
			want: [][]string{nil, {"0-4 title"}},
		},
		{
			name: "前に打つ", lines: 1,
			hs:   []Highlight{{Range: rng(0, 2, 0, 5), Style: "k"}},
			eds:  []buffer.Edit{edit(0, 0, 0, 0, "ab")},
			want: [][]string{{"4-7 k"}},
		},
		{
			name: "始まりと終わりに打つ", lines: 1,
			hs:   []Highlight{{Range: rng(0, 2, 0, 5), Style: "k"}},
			eds:  []buffer.Edit{edit(0, 5, 0, 5, "x"), edit(0, 2, 0, 2, "y")},
			want: [][]string{{"3-6 k"}},
		},
		{
			name: "内側に打つ", lines: 1,
			hs:   []Highlight{{Range: rng(0, 2, 0, 5), Style: "k"}},
			eds:  []buffer.Edit{edit(0, 3, 0, 3, "xy")},
			want: [][]string{{"2-7 k"}},
		},
		{
			name: "範囲を消す", lines: 1,
			hs:   []Highlight{{Range: rng(0, 2, 0, 5), Style: "k"}, {Range: rng(0, 6, 0, 8), Style: "s"}},
			eds:  []buffer.Edit{edit(0, 1, 0, 5, "")},
			want: [][]string{{"2-4 s"}},
		},
		{
			// r で語の最初の文字を替えても、語の範囲は同じ列のまま残る。
			name: "最初の文字の置き換え", lines: 1,
			hs:   []Highlight{{Range: rng(0, 0, 0, 4), Style: "k"}, {Range: rng(0, 5, 0, 8), Style: "f"}},
			eds:  []buffer.Edit{edit(0, 0, 0, 1, "F")},
			want: [][]string{{"0-4 k", "5-8 f"}},
		},
		{
			// :s/var/const/ で語の全体を替えると、入れた語が語の範囲になり、後ろの範囲は増えた分だけ右へ動く。
			name: "語の置き換え", lines: 1,
			hs:   []Highlight{{Range: rng(0, 0, 0, 3), Style: "k"}, {Range: rng(0, 4, 0, 5), Style: "v"}},
			eds:  []buffer.Edit{edit(0, 0, 0, 3, "const")},
			want: [][]string{{"0-5 k", "6-7 v"}},
		},
		{
			name: "短い語への置き換え", lines: 1,
			hs:   []Highlight{{Range: rng(0, 0, 0, 1), Style: "a"}, {Range: rng(0, 1, 0, 4), Style: "b"}, {Range: rng(0, 4, 0, 5), Style: "c"}},
			eds:  []buffer.Edit{edit(0, 0, 0, 4, "xy")},
			want: [][]string{{"0-1 a", "1-2 b", "2-3 c"}},
		},
		{
			// 位置が int32 に収まらない置き換えは、覚えずにその場で当てる（decoLine.reps は int32 で持つ）。
			name: "長い行の置き換え", lines: 1,
			hs:   []Highlight{{Range: rng(0, 1, 0, 3), Style: "a"}, {Range: rng(0, 1<<32+5, 0, 1<<32+8), Style: "b"}},
			eds:  []buffer.Edit{edit(0, 0, 0, 2, "xyz"), edit(0, 1<<32, 0, 1<<32+1, "uv")},
			want: [][]string{{"1-4 a", fmt.Sprintf("%d-%d b", 1<<32+7, 1<<32+10)}},
		},
		{
			// J。次の行の行頭の空白を空白 1 つにして行をつなぐ。
			name: "行をつなぐ", lines: 2,
			hs:   []Highlight{{Range: rng(0, 0, 0, 3), Style: "a"}, {Range: rng(1, 2, 1, 5), Style: "b"}},
			eds:  []buffer.Edit{edit(0, 3, 1, 2, " ")},
			want: [][]string{{"0-3 a", "4-7 b"}, nil},
		},
		{
			// 行をまたぐ範囲（ブロックのコメント）の途中の行の行頭に行を足すと、足した行も範囲に入る。
			name: "行をまたぐ範囲の中に行を足す", lines: 4,
			hs:   []Highlight{{Range: rng(0, 2, 2, 2), Style: "c"}},
			eds:  []buffer.Edit{edit(1, 0, 1, 0, "x\ny\n")},
			want: [][]string{{"2-$ c"}, {"^-$ c"}, {"^-$ c"}, {"^-$ c"}, {"^-2 c"}, nil},
		},
		{
			// 範囲の始まりが消えたので、続きの部分の行頭は範囲の始まりになる。後で行頭に打った文字は範囲の外（PR #542 のレビューの必須 3）。
			name: "行をまたぐ範囲の始まりの行を消す", lines: 4,
			hs:   []Highlight{{Range: rng(1, 2, 3, 2), Style: "c"}},
			eds:  []buffer.Edit{edit(1, 0, 2, 0, ""), edit(1, 0, 1, 0, "Z")},
			want: [][]string{nil, {"1-$ c"}, {"^-2 c"}, nil},
		},
		{
			// `/* a`、`b */` で ggdd の後に iZ（PR #542 のレビューの必須 3。Neovim 0.12.5 は Z を範囲に入れない）。
			name: "行をまたぐ範囲の始まりの行を消して行頭に打つ", lines: 3,
			hs:   []Highlight{{Range: rng(0, 0, 1, 4), Style: "c"}},
			eds:  []buffer.Edit{edit(0, 0, 1, 0, ""), edit(0, 0, 0, 0, "Z")},
			want: [][]string{{"1-5 c"}, nil},
		},
		{
			// 3 行にまたがる編集で行の数が変わらず、始まりと終わりの行に範囲が無いときも、間の行の範囲は消える（:1,3! の形。必須 1）。
			name: "間の行だけの範囲を消す", lines: 3,
			hs:   []Highlight{{Range: rng(1, 0, 1, 4), Style: "k"}},
			eds:  []buffer.Edit{edit(0, 0, 2, 0, "a\nzzzzzzzzzz\n")},
			want: [][]string{nil, nil, nil},
		},
		{
			// `abcX def` で cl で打った YZ のアンドゥ。接した編集の列は並べ直さず、1 つずつ当てる（必須 2。Neovim 0.12.5 と同じ）。
			name: "接した編集のアンドゥ", lines: 1,
			hs:   []Highlight{{Range: rng(0, 0, 0, 5), Style: "k"}},
			eds:  []buffer.Edit{edit(0, 3, 0, 5, ""), edit(0, 3, 0, 3, "X")},
			want: [][]string{{"0-3 k"}},
		},
		{
			name: "行をまたぐ範囲の途中の行を消す", lines: 4,
			hs:   []Highlight{{Range: rng(0, 2, 3, 2), Style: "c"}},
			eds:  []buffer.Edit{edit(1, 0, 2, 0, "")},
			want: [][]string{{"2-$ c"}, {"^-$ c"}, {"^-2 c"}, nil},
		},
		{
			// 行をまたぐ範囲の始まりの行の改行を消してつなぐと、2 つの行の部分が 1 つになる。
			name: "行をまたぐ範囲の行をつなぐ", lines: 3,
			hs:   []Highlight{{Range: rng(0, 2, 2, 1), Style: "c"}},
			eds:  []buffer.Edit{edit(0, 4, 1, 0, "")},
			want: [][]string{{"2-$ c"}, {"^-1 c"}, nil},
		},
		{
			// 行をまたぐ範囲の中で改行を打つ（行の途中の <CR>）。
			name: "行をまたぐ範囲の中で行を分ける", lines: 2,
			hs:   []Highlight{{Range: rng(0, 2, 1, 3), Style: "c"}},
			eds:  []buffer.Edit{edit(0, 5, 0, 5, "\n")},
			want: [][]string{{"2-$ c"}, {"^-$ c"}, {"^-3 c"}},
		},
		{
			name: "1 行の範囲の中で行を分ける", lines: 1,
			hs:   []Highlight{{Range: rng(0, 2, 0, 8), Style: "s"}},
			eds:  []buffer.Edit{edit(0, 5, 0, 5, "\n  ")},
			want: [][]string{{"2-$ s"}, {"^-5 s"}},
		},
		{
			// 後ろから前へ並んだ編集の列（:%s の後の u）も、前から後ろへ当てたのと同じ位置になる。
			name: "後ろから前への列", lines: 3,
			hs:   []Highlight{{Range: rng(0, 0, 0, 2), Style: "a"}, {Range: rng(1, 1, 1, 3), Style: "b"}, {Range: rng(2, 0, 2, 2), Style: "c"}},
			eds:  []buffer.Edit{edit(2, 3, 2, 3, "zz"), edit(1, 0, 1, 1, "\n\n"), edit(0, 0, 0, 1, "")},
			want: [][]string{{"0-1 a"}, nil, nil, {"0-2 b"}, {"0-2 c"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := NewDecoLayerSeq(slices.Values(tt.hs), tt.lines)
			l.ApplyEdits(tt.eds)
			for n, w := range tt.want {
				if got := rawOf(l, n); !slices.Equal(got, w) {
					t.Errorf("line %d = %q, want %q", n, got, w)
				}
			}
		})
	}
}

// refRange は、範囲を丸ごと持ち、1 つずつずらす参照の実装の 1 つの範囲である（TestDecoLayerSameAsReference）。
type refRange struct {
	s, e  buffer.Position
	style string
	order int
}

// refApply は、範囲を 1 つずつ、編集 ed で素直にずらす。始まりは right gravity（shiftVirtual）、終わりは left gravity（shiftLeft）で、
// 1 行の中の改行を含まない置き換えだけは、置き換えの規則（lineRepl.pos）で始まりと終わりをずらす（decolayer.go の doc）。
func refApply(rs []refRange, ed buffer.Edit) {
	s, e := ed.Range.Start, ed.Range.End
	newEnd := editEnd(ed)
	repl := s.Line == e.Line && s.Byte < e.Byte && ed.Text != "" && !strings.Contains(ed.Text, "\n")
	r := lineRepl{start: s.Byte, end: e.Byte, n: len(ed.Text)}
	for i := range rs {
		if repl {
			if rs[i].s.Line == s.Line {
				rs[i].s.Byte = r.pos(rs[i].s.Byte)
			}
			if rs[i].e.Line == s.Line {
				rs[i].e.Byte = r.pos(rs[i].e.Byte)
			}
			continue
		}
		rs[i].s = shiftVirtual(rs[i].s, ed, newEnd)
		rs[i].e = shiftLeft(rs[i].e, ed, newEnd)
	}
}

// coverage は、n 行目（テキスト line）の各バイトに掛かる範囲の色の種類の集まりと、一番上（order の最も大きい）の範囲の番号を、
// 比べられる文字列にする。top は、範囲の order から一覧の中の位置を返す。
func coverage(line string, covers func(b int) []refRange) []string {
	out := make([]string, len(line))
	for b := range len(line) {
		var styles []string
		top := -1
		for _, r := range covers(b) {
			if !slices.Contains(styles, r.style) {
				styles = append(styles, r.style)
			}
			top = max(top, r.order)
		}
		slices.Sort(styles)
		out[b] = fmt.Sprintf("%d:%v", top, styles)
	}
	return out
}

// randBoundary は、行 s の文字の境界のバイトを 1 つ選ぶ（行末を含む）。
func randBoundary(rnd *rand.Rand, s string) int {
	var bs []int
	for i := range s {
		bs = append(bs, i)
	}
	bs = append(bs, len(s))
	return bs[rnd.IntN(len(bs))]
}

// refTrials は、参照と比べる無作為なテストの試行の数と乱数の種を返す。環境変数 VI_DECO_REF_TRIALS と VI_DECO_REF_SEED で変えられる
// （層の作りを変えたときに、数万の試行を流して確かめるため）。
func refTrials(t *testing.T, trials uint64, seed uint64) (int, uint64) {
	t.Helper()
	for _, v := range []struct {
		name string
		p    *uint64
	}{{"VI_DECO_REF_TRIALS", &trials}, {"VI_DECO_REF_SEED", &seed}} {
		if s := os.Getenv(v.name); s != "" {
			n, err := strconv.ParseUint(s, 10, 64)
			if err != nil {
				t.Fatalf("%s=%q: %v", v.name, s, err)
			}
			*v.p = n
		}
	}
	return int(trials), seed //nolint:gosec // 試行の数は小さい
}

// refGen は、参照と比べる無作為なテストの文書、範囲の一覧、変更を作るものである。
type refGen struct{ rnd *rand.Rand }

// doc は、全角の文字と空の行を含む 1〜7 行の文書を作る。
func (r refGen) doc() *buffer.Buffer {
	lines := []string{"abc def", "あいう x", "", "  foo(bar)", "/* c */ z", "xyzzy", "é ü"}
	var sb strings.Builder
	for range 1 + r.rnd.IntN(7) {
		sb.WriteString(lines[r.rnd.IntN(len(lines))])
		sb.WriteByte('\n')
	}
	return buffer.New(sb.String())
}

func (r refGen) pos(t *buffer.Buffer) buffer.Position {
	n := r.rnd.IntN(t.LineCount())
	return pos(n, randBoundary(r.rnd, t.Line(n)))
}

func (r refGen) ordered(t *buffer.Buffer) (buffer.Position, buffer.Position) {
	x, y := r.pos(t), r.pos(t)
	if y.Less(x) {
		x, y = y, x
	}
	return x, y
}

// highlights は、b の上の範囲（半分は 1 行の中、半分は行をまたぎうるもの）を n 個作る。priorities から重ねる順を選ぶ。
func (r refGen) highlights(b *buffer.Buffer, n int, priorities []int) []Highlight {
	names := []string{StyleKeyword, StyleString, StyleComment}
	hs := make([]Highlight, n)
	for i := range hs {
		x, y := r.ordered(b)
		if r.rnd.IntN(2) == 0 {
			y = pos(x.Line, max(x.Byte, randBoundary(r.rnd, b.Line(x.Line))))
		}
		hs[i] = Highlight{Range: buffer.Range{Start: x, End: y}, Style: names[r.rnd.IntN(len(names))], Priority: priorities[r.rnd.IntN(len(priorities))]}
	}
	return hs
}

// change は、b にアンドゥ、リドゥ、または 1〜3 の編集の変更を当て、その変更を返す。
// 編集は、逐次の座標で作る（写し g に 1 つずつ当てて数える）。次の編集を前の編集の終わりに接して置くこともある。
func (r refGen) change(t *testing.T, b *buffer.Buffer) buffer.Change {
	t.Helper()
	texts := []string{"", "x", "YZ", "あ", "\n", "p\nq", "\n\n", " ", "long text"}
	switch k := r.rnd.IntN(10); {
	case k == 0 && b.CanUndo():
		ch, _ := b.Undo()
		return ch
	case k == 1 && b.CanRedo():
		ch, _ := b.Redo()
		return ch
	}
	var eds []buffer.Edit
	if r.rnd.IntN(8) == 0 {
		// :%s の形。前から後ろへ、およそ半分の行で、行の中の 1 つの区間を長さの違いうるテキストで置き換える（1 行に 2 つのこともある）。
		// 改行を含まないので、行の番号は動かない。同じ行の 2 つ目の置き換えは、1 つ目で変わった長さ off だけずらす（逐次の座標）。
		for n := range b.LineCount() {
			line, from, off := b.Line(n), 0, 0
			for range r.rnd.IntN(3) {
				x := randBoundary(r.rnd, line[from:]) + from
				y := randBoundary(r.rnd, line[x:]) + x
				if x == y {
					y = len(line)
				}
				if x == y {
					break
				}
				text := texts[1+r.rnd.IntN(3)]
				eds = append(eds, buffer.Edit{Range: buffer.Range{Start: pos(n, x+off), End: pos(n, y+off)}, Text: text})
				off += len(text) - (y - x)
				if y == len(line) {
					break
				}
				from = y + 1
				for from < len(line) && !utf8.RuneStart(line[from]) {
					from++
				}
			}
		}
		if len(eds) > 0 {
			ch, err := b.Apply(buffer.Transaction{BaseVersion: b.Version(), Edits: eds})
			if err != nil {
				t.Fatal(err)
			}
			return ch
		}
	}
	g := buffer.New(b.Text() + "\n")
	for i := range 1 + r.rnd.IntN(3) {
		var ed buffer.Edit
		switch r.rnd.IntN(5) {
		case 0: // 行の数の変わらない複数行の置き換え
			x, y := r.ordered(g)
			ed = buffer.Edit{Range: buffer.Range{Start: x, End: y}, Text: "r" + strings.Repeat("\n", y.Line-x.Line) + "s"}
		case 1: // 1 行の中の置き換え
			x := r.pos(g)
			y := pos(x.Line, max(x.Byte, randBoundary(r.rnd, g.Line(x.Line))))
			ed = buffer.Edit{Range: buffer.Range{Start: x, End: y}, Text: texts[1+r.rnd.IntN(3)]}
		case 2: // J の形（行末から次の行の頭まで）
			n := r.rnd.IntN(g.LineCount())
			end := pos(n, len(g.Line(n)))
			if n+1 < g.LineCount() {
				end = pos(n+1, randBoundary(r.rnd, g.Line(n+1)))
			}
			ed = buffer.Edit{Range: buffer.Range{Start: pos(n, len(g.Line(n))), End: end}, Text: " "}
		default:
			x, y := r.ordered(g)
			ed = buffer.Edit{Range: buffer.Range{Start: x, End: y}, Text: texts[r.rnd.IntN(len(texts))]}
		}
		if i > 0 && r.rnd.IntN(2) == 0 {
			p := editEnd(eds[i-1])
			ed.Range = buffer.Range{Start: p, End: p}
			if r.rnd.IntN(2) == 0 {
				ed.Range.End = pos(p.Line, max(p.Byte, randBoundary(r.rnd, g.Line(p.Line))))
			}
		}
		if _, err := g.Apply(buffer.Transaction{BaseVersion: g.Version(), Edits: []buffer.Edit{ed}}); err != nil {
			t.Fatalf("編集 %+v を作れない: %v", ed, err)
		}
		eds = append(eds, ed)
	}
	ch, err := b.Apply(buffer.Transaction{BaseVersion: b.Version(), Edits: eds})
	if err != nil {
		t.Fatal(err)
	}
	return ch
}

// refOf は、一覧 hs の参照の範囲を作る。order は、一覧の位置 i に base を足し、重ねる順を上のビットに置いたもの（decoOrder）にする。
func refOf(hs []Highlight, base int) []refRange {
	ref := make([]refRange, len(hs))
	for i, h := range hs {
		ref[i] = refRange{s: h.Range.Start, e: h.Range.End, style: h.Style, order: decoOrder(h.Priority, base+i)}
	}
	return ref
}

// diffRef は、d の各行の色と、参照の範囲 ref の各行の色を比べ、違う行があればその説明を返す。
// 比べるのは、各バイトに掛かる色の種類の集まりと、一番上の範囲の重ねる順である（描画は、間の行の部分を色の種類ごとにまとめるが、見え方は変わらない）。
func diffRef(d *Decorations, b *buffer.Buffer, ref []refRange) string {
	var spans []decoSpan
	for n := range b.LineCount() {
		line := b.Line(n)
		spans = d.appendLine(spans[:0], n)
		got := coverage(line, func(x int) []refRange {
			var out []refRange
			for _, sp := range spans {
				if sp.start <= x && x < sp.end {
					out = append(out, refRange{style: d.style(sp), order: sp.order})
				}
			}
			return out
		})
		want := coverage(line, func(x int) []refRange {
			var out []refRange
			p := pos(n, x)
			for _, r := range ref {
				if !p.Less(r.s) && p.Less(r.e) {
					out = append(out, r)
				}
			}
			return out
		})
		if !slices.Equal(got, want) {
			return fmt.Sprintf("line %d %q\n got %q\nwant %q", n, line, got, want)
		}
	}
	return ""
}

// どんな編集の列でも、DecoLayer の各行の色は、範囲を丸ごと持って 1 つずつ素直にずらした参照（refApply）と同じである（PR #542 のレビューの推奨 4）。
// 実在のテキスト（全角の文字を含む）の上で、1 つの変更に複数の編集（接したものを含む）、行をまたぐ削除と挿入、行の数の変わらない複数行の置き換え、
// 1 行の中の置き換え、J の形、アンドゥとリドゥ（buffer が作る逆の編集の列）を混ぜる。
//
// req: FR-383
func TestDecoLayerSameAsReference(t *testing.T) {
	trials, seed := refTrials(t, 3000, 5)
	gen := refGen{rnd: rand.New(rand.NewPCG(seed, 542))} //nolint:gosec // テストの入力を作るだけで、暗号には使わない
	for trial := range trials {
		b := gen.doc()
		hs := gen.highlights(b, gen.rnd.IntN(12), []int{0})
		ref := refOf(hs, 0)
		l := NewDecoLayerSeq(slices.Values(hs), b.LineCount())
		d := NewDecorationLayers([]*DecoLayer{l})
		var log []string
		for step := range 10 {
			ch := gen.change(t, b)
			if len(ch.Edits) == 0 {
				continue
			}
			log = append(log, fmt.Sprintf("%+v", ch.Edits))
			l.ApplyEdits(ch.Edits)
			for _, ed := range ch.Edits {
				refApply(ref, ed)
			}
			if diff := diffRef(d, b, ref); diff != "" {
				t.Fatalf("trial %d step %d: text %q\n%s\nedits %q\nranges %+v", trial, step, b.Text(), diff, log, hs)
			}
		}
	}
}

// refLayer は、TestDecoLayersSameAsReference の 1 つの拡張機能の一覧と、その層と参照である。
type refLayer struct {
	hs    []Highlight // 一覧（重ねる順の数え方に、一覧の長さを使う）
	ref   []refRange  // 一覧の範囲を素直にずらしたもの。order は一覧の位置 i（層を並べたときの位置は足さない）
	hide  bool        // インサートモードの窓では描かない一覧か（FR-382）
	layer *DecoLayer
}

// refSnap は、ある変更の後の、拡張機能ごとの参照の範囲と行の数である（届くのが遅れた一覧を、その版の位置で作るのに使う）。
type refSnap struct {
	refs  [][]refRange
	lines int
	// after は、この版より後の変更の編集の列である。
	after [][]buffer.Edit
}

// 複数の拡張機能の一覧を並べたときも、どの表の各行の色も、一覧ごとに範囲を 1 つずつ素直にずらした参照と同じである（#543）。
// 一覧ごとの重ねる順（Highlight.Priority）を混ぜ、層の順と一覧の順で上下の決まる重なり方を比べる。
// インサートモードの窓では描かない指定（hideModes）の有無が混ざる一覧では、すべての層を並べた表（decoView）と、指定の付いた層を除いた表
// （decoInsert）の 2 つを、同じ層から作る（editor の composeDecorations と同じ）。層をずらすのは 1 回だけにし、2 つの表の両方を比べる。
// 途中で、ある拡張機能が一覧を送り直す（数個前の版の位置で作り、その版から今までの変更でずらしてから差し替える。editor の decorationsBuilt と同じ）。
// 送り直しでは、描かない指定を付け替えることもある。
// 描かない層を除く処理そのもの（FR-382）は、このテストの compose が行うので、ここでは検証しない（editor の composeDecorations のテストが検証する）。
// このテストが確かめるのは、層を除いて並べ直しても、ずらし方と重ねる順が保たれることである。
//
// req: FR-383
func TestDecoLayersSameAsReference(t *testing.T) {
	trials, seed := refTrials(t, 1500, 7)
	gen := refGen{rnd: rand.New(rand.NewPCG(seed, 543))} //nolint:gosec // テストの入力を作るだけで、暗号には使わない
	priorities := []int{0, 50, 100}
	for trial := range trials {
		b := gen.doc()
		ls := make([]*refLayer, 2+gen.rnd.IntN(3))
		for k := range ls {
			hs := gen.highlights(b, gen.rnd.IntN(8), priorities)
			ls[k] = &refLayer{hs: hs, ref: refOf(hs, 0), hide: gen.rnd.IntN(2) == 0, layer: NewDecoLayerSeq(slices.Values(hs), b.LineCount())}
		}
		// compose は、ls の層のうち shown の通るものを並べた表と、その参照（order に、表の中の一覧の位置を足したもの）を返す。
		compose := func(shown func(*refLayer) bool) (*Decorations, []refRange) {
			var layers []*DecoLayer
			var ref []refRange
			base := 0
			for _, rl := range ls {
				if !shown(rl) {
					continue
				}
				layers = append(layers, rl.layer)
				for _, r := range rl.ref {
					r.order += base
					ref = append(ref, r)
				}
				base += len(rl.hs)
			}
			if len(layers) == 0 {
				return nil, nil
			}
			return NewDecorationLayers(layers), ref
		}
		snap := func() refSnap {
			s := refSnap{lines: b.LineCount()}
			for _, rl := range ls {
				s.refs = append(s.refs, slices.Clone(rl.ref))
			}
			return s
		}
		snaps := []refSnap{snap()}
		var log []string
		for step := range 12 {
			ch := gen.change(t, b)
			if len(ch.Edits) > 0 {
				log = append(log, fmt.Sprintf("%+v", ch.Edits))
				for _, rl := range ls {
					rl.layer.ApplyEdits(ch.Edits)
					for _, ed := range ch.Edits {
						refApply(rl.ref, ed)
					}
				}
				for i := range snaps {
					snaps[i].after = append(snaps[i].after, ch.Edits)
				}
				snaps = append(snaps, snap())
				if len(snaps) > 4 {
					snaps = snaps[1:]
				}
			}
			if gen.rnd.IntN(4) == 0 {
				// k 番目の拡張機能が、数個前の版の一覧を送り直す。一覧の範囲は、その版の参照の範囲にする（順と重ねる順は同じ）。
				// 参照は、その版から素直にずらすと今の参照と同じになるので、変えない。
				k, s := gen.rnd.IntN(len(ls)), snaps[gen.rnd.IntN(len(snaps))]
				rl := ls[k]
				hs := make([]Highlight, len(rl.hs))
				for i, r := range s.refs[k] {
					hs[i] = Highlight{Range: buffer.Range{Start: r.s, End: r.e}, Style: r.style, Priority: rl.hs[i].Priority}
					if !r.s.Less(r.e) {
						hs[i].Range.End = r.s // 空になった範囲（始まりが終わりより後ろのものを含む）は空のまま送る
					}
				}
				rl.layer = NewDecoLayerSeq(slices.Values(hs), s.lines)
				for _, eds := range s.after {
					rl.layer.ApplyEdits(eds)
				}
				if gen.rnd.IntN(3) == 0 {
					rl.hide = !rl.hide
				}
				log = append(log, fmt.Sprintf("resend %d hide=%v at %d changes before", k, rl.hide, len(s.after)))
			}
			all, allRef := compose(func(*refLayer) bool { return true })
			if diff := diffRef(all, b, allRef); diff != "" {
				t.Fatalf("trial %d step %d（すべての層）: text %q\n%s\nlog %q", trial, step, b.Text(), diff, log)
			}
			if ins, insRef := compose(func(rl *refLayer) bool { return !rl.hide }); ins != nil {
				if diff := diffRef(ins, b, insRef); diff != "" {
					t.Fatalf("trial %d step %d（描かない層を除く）: text %q\n%s\nlog %q", trial, step, b.Text(), diff, log)
				}
			}
		}
	}
}

// 一覧を送り直さない間に、描かない行の 1 行の中の置き換え（:%s と u）を繰り返しても、行ごとに覚えておく置き換えは maxReps までで、
// 持つものは一覧の大きさに対して頭打ちになる（PR #542 のレビューの必須 4。前は置き換えの数だけ増え続けた）。
//
// req: FR-383
func TestDecoLayerRepsBounded(t *testing.T) {
	const lines = 200
	hs := make([]Highlight, 0, lines*4)
	for n := range lines {
		for i := range 4 {
			hs = append(hs, Highlight{Range: rng(n, i*5, n, i*5+3), Style: StyleKeyword})
		}
	}
	l := NewDecoLayerSeq(slices.Values(hs), lines)
	sub, undo := make([]buffer.Edit, lines), make([]buffer.Edit, lines)
	for n := range lines {
		sub[n] = edit(n, 0, n, 20, strings.Repeat("y", 18))
		undo[lines-1-n] = edit(n, 0, n, 18, strings.Repeat("x", 20))
	}
	for range 300 {
		l.ApplyEdits(sub)
		l.ApplyEdits(undo)
	}
	if len(l.over) != lines {
		t.Fatalf("over = %d 行, want %d", len(l.over), lines)
	}
	for _, dl := range l.over {
		if dl.nreps > maxReps {
			t.Fatalf("line %d に置き換えが %d 個溜まった", dl.line, dl.nreps)
		}
	}
	// 600 回の置き換えの後の範囲は、1 回ずつ置き換えの規則で当てたものと同じである（行末で終わる最後の範囲は、行の全体の置き換えで
	// 入れたテキストの終わりへ移るので、20 バイトの行に戻すと行末まで伸びる）。
	if got, want := rawOf(l, 7), []string{"0-3 keyword", "5-8 keyword", "10-13 keyword", "15-20 keyword"}; !slices.Equal(got, want) {
		t.Errorf("line 7 = %q, want %q", got, want)
	}
}

// 描かない行に、覚えておける数（maxReps）を超える長さの違う置き換えを当てても、1 つずつ素直にずらした参照と同じ色になる（#543 の PR のレビューの推奨 1）。
// 1 つの変更に同じ行の置き換えが 9 個ある形と、1 個ずつの変更を 9 回、間で描かずに当てる形の両方を比べる。
//
// req: FR-383
func TestDecoLayerManyReplacesOnUndrawnLine(t *testing.T) {
	const text = "abcdefghijklmnopqrstuvwxyz0123456789\nABCDEFGHIJKLMNOPQRSTUVWXYZ\nzz\n"
	hs := []Highlight{
		{Range: rng(0, 1, 0, 4), Style: StyleKeyword},
		{Range: rng(0, 6, 0, 13), Style: StyleString},
		{Range: rng(0, 15, 0, 16), Style: StyleComment},
		{Range: rng(0, 20, 0, 33), Style: StyleKeyword},
		{Range: rng(0, 34, 1, 3), Style: StyleString},
		{Range: rng(1, 5, 1, 9), Style: StyleComment},
	}
	// どれも 2 バイトと長さが違い、空でない（同じ長さの置き換えと削除は、覚えておく置き換えにならない）。
	texts := []string{"x", "あい", "q", "long", "Z", "uvw", "y", "pqrs", "k"}
	for _, oneChange := range []bool{true, false} {
		t.Run(fmt.Sprintf("1 つの変更 %v", oneChange), func(t *testing.T) {
			b := buffer.New(text)
			l := NewDecoLayerSeq(slices.Values(hs), b.LineCount())
			ref := refOf(hs, 0)
			// 0 行目の 1、5、9、… バイト目から 2 バイトずつを、長さの違うテキストで置き換える（逐次の座標）。
			var eds []buffer.Edit
			off := 0
			for i, s := range texts {
				x := 1 + i*4 + off
				eds = append(eds, edit(0, x, 0, x+2, s))
				off += len(s) - 2
			}
			changes := [][]buffer.Edit{eds}
			if !oneChange {
				changes = nil
				for _, ed := range eds {
					changes = append(changes, []buffer.Edit{ed})
				}
			}
			for _, ch := range changes {
				if _, err := b.Apply(buffer.Transaction{BaseVersion: b.Version(), Edits: ch}); err != nil {
					t.Fatal(err)
				}
				l.ApplyEdits(ch)
				for _, ed := range ch {
					refApply(ref, ed)
				}
			}
			if diff := diffRef(NewDecorationLayers([]*DecoLayer{l}), b, ref); diff != "" {
				t.Fatalf("text %q\n%s", b.Text(), diff)
			}
		})
	}
}

// ascendingEdits で前から後ろへの列に直したアンドゥの編集は、元の列と同じテキストになる。
// :%s のような前から後ろへの置き換えの列（隣り合うものと改行を含むものを混ぜる）を当ててからアンドゥし、その変更の列で確かめる。
func TestAscendingEdits(t *testing.T) {
	rnd := rand.New(rand.NewPCG(7, 529)) //nolint:gosec // テストの入力を作るだけで、暗号には使わない
	texts := []string{"", "x", "yz", "\n", "a\nb", "\n\n"}
	for trial := range 300 {
		const orig = "abcdef\nghij\n\nklmnop\nqr\n"
		b, g := buffer.New(orig), buffer.New(orig) // g は、逐次の座標を数えるために 1 つずつ当てる写し
		var eds []buffer.Edit
		p := pos(0, 0)
		for p.Line < g.LineCount() && len(eds) < 6 {
			n := len(g.Line(p.Line))
			s := pos(p.Line, min(p.Byte+rnd.IntN(3), n))
			e := pos(s.Line, min(s.Byte+rnd.IntN(3), n))
			if rnd.IntN(4) == 0 && s.Line+1 < g.LineCount() {
				e = pos(s.Line+1, 0)
			}
			ed := buffer.Edit{Range: buffer.Range{Start: s, End: e}, Text: texts[rnd.IntN(len(texts))]}
			if _, err := g.Apply(buffer.Transaction{BaseVersion: g.Version(), Edits: []buffer.Edit{ed}}); err != nil {
				t.Fatalf("trial %d: %v", trial, err)
			}
			eds = append(eds, ed)
			p = editEnd(ed)
			if rnd.IntN(2) == 0 {
				p = pos(p.Line+1, 0)
			}
		}
		if _, err := b.Apply(buffer.Transaction{BaseVersion: b.Version(), Edits: eds}); err != nil {
			t.Fatalf("trial %d: %v", trial, err)
		}
		before := b.Text() + "\n" // 行の並びを同じにする（New は末尾の改行 1 つを行の終わりとして読む）
		ch, ok := b.Undo()
		if !ok {
			t.Fatalf("trial %d: アンドゥできない", trial)
		}
		c := buffer.New(before)
		if _, err := c.Apply(buffer.Transaction{BaseVersion: c.Version(), Edits: ascendingEdits(ch.Edits)}); err != nil {
			t.Fatalf("trial %d: 列 %+v を直した列 %+v: %v", trial, ch.Edits, ascendingEdits(ch.Edits), err)
		}
		if got, want := c.Text(), b.Text(); got != want {
			t.Fatalf("trial %d: 直した列 %+v のテキスト %q, want %q", trial, ascendingEdits(ch.Edits), got, want)
		}
	}
}

// 複数の層を並べた Decorations は、前に全部の一覧を 1 つの表にしていたときと同じ順（重ねる順、層の順、一覧の順）で重ねる。
//
// req: FR-352
func TestDecorationLayersOrder(t *testing.T) {
	a := []Highlight{{Range: rng(0, 0, 0, 4), Style: StyleString}, {Range: rng(0, 1, 2, 2), Style: StyleComment}}
	b := []Highlight{{Range: rng(0, 2, 0, 3), Style: StyleKeyword, Priority: 50}, {Range: rng(1, 0, 1, 1), Style: StyleType}}
	one := NewDecorations(append(slices.Clone(a), b...), 3)
	two := NewDecorationLayers([]*DecoLayer{NewDecoLayerSeq(slices.Values(a), 3), NewDecoLayerSeq(slices.Values(b), 3)})
	for n := range 3 {
		got, want := spansOf(two, n), spansOf(one, n)
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("line %d = %q, want %q", n, got, want)
		}
	}
}
