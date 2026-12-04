package ui

import (
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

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

// どんな編集の列でも、DecoLayer の各行の色は、範囲を丸ごと持って 1 つずつ素直にずらした参照（refApply）と同じである（PR #542 のレビューの推奨 4）。
// 実在のテキスト（全角の文字を含む）の上で、1 つの変更に複数の編集（接したものを含む）、行をまたぐ削除と挿入、行の数の変わらない複数行の置き換え、
// 1 行の中の置き換え、J の形、アンドゥとリドゥ（buffer が作る逆の編集の列）を混ぜる。
// 比べるのは、各バイトに掛かる色の種類の集まりと、一番上の範囲である（描画は、間の行の部分を色の種類ごとにまとめるが、見え方は変わらない）。
//
// req: FR-383
func TestDecoLayerSameAsReference(t *testing.T) {
	names := []string{StyleKeyword, StyleString, StyleComment}
	lines := []string{"abc def", "あいう x", "", "  foo(bar)", "/* c */ z", "xyzzy", "é ü"}
	texts := []string{"", "x", "YZ", "あ", "\n", "p\nq", "\n\n", " ", "long text"}
	rnd := rand.New(rand.NewPCG(5, 542)) //nolint:gosec // テストの入力を作るだけで、暗号には使わない
	for trial := range 3000 {
		var sb strings.Builder
		for range 1 + rnd.IntN(7) {
			sb.WriteString(lines[rnd.IntN(len(lines))])
			sb.WriteByte('\n')
		}
		b := buffer.New(sb.String())
		randPos := func(t *buffer.Buffer) buffer.Position {
			n := rnd.IntN(t.LineCount())
			return pos(n, randBoundary(rnd, t.Line(n)))
		}
		ordered := func(t *buffer.Buffer) (buffer.Position, buffer.Position) {
			x, y := randPos(t), randPos(t)
			if y.Less(x) {
				x, y = y, x
			}
			return x, y
		}
		hs := make([]Highlight, rnd.IntN(12))
		ref := make([]refRange, len(hs))
		for i := range hs {
			x, y := ordered(b)
			if rnd.IntN(2) == 0 {
				y = pos(x.Line, max(x.Byte, randBoundary(rnd, b.Line(x.Line))))
			}
			hs[i] = Highlight{Range: buffer.Range{Start: x, End: y}, Style: names[rnd.IntN(len(names))]}
			ref[i] = refRange{s: x, e: y, style: hs[i].Style, order: i}
		}
		l := NewDecoLayerSeq(slices.Values(hs), b.LineCount())
		d := NewDecorationLayers([]*DecoLayer{l})
		var log []string
		for step := range 10 {
			var ch buffer.Change
			switch k := rnd.IntN(10); {
			case k == 0 && b.CanUndo():
				ch, _ = b.Undo()
			case k == 1 && b.CanRedo():
				ch, _ = b.Redo()
			default:
				// 1〜3 の編集を、逐次の座標で作る（写し g に 1 つずつ当てて数える）。次の編集を前の編集の終わりに接して置くこともある。
				g := buffer.New(b.Text() + "\n")
				var eds []buffer.Edit
				for i := range 1 + rnd.IntN(3) {
					var ed buffer.Edit
					switch rnd.IntN(5) {
					case 0: // 行の数の変わらない複数行の置き換え
						x, y := ordered(g)
						ed = buffer.Edit{Range: buffer.Range{Start: x, End: y}, Text: "r" + strings.Repeat("\n", y.Line-x.Line) + "s"}
					case 1: // 1 行の中の置き換え
						x := randPos(g)
						y := pos(x.Line, max(x.Byte, randBoundary(rnd, g.Line(x.Line))))
						ed = buffer.Edit{Range: buffer.Range{Start: x, End: y}, Text: texts[1+rnd.IntN(3)]}
					case 2: // J の形（行末から次の行の頭まで）
						n := rnd.IntN(g.LineCount())
						end := pos(n, len(g.Line(n)))
						if n+1 < g.LineCount() {
							end = pos(n+1, randBoundary(rnd, g.Line(n+1)))
						}
						ed = buffer.Edit{Range: buffer.Range{Start: pos(n, len(g.Line(n))), End: end}, Text: " "}
					default:
						x, y := ordered(g)
						ed = buffer.Edit{Range: buffer.Range{Start: x, End: y}, Text: texts[rnd.IntN(len(texts))]}
					}
					if i > 0 && rnd.IntN(2) == 0 {
						p := editEnd(eds[i-1])
						ed.Range = buffer.Range{Start: p, End: p}
						if rnd.IntN(2) == 0 {
							ed.Range.End = pos(p.Line, max(p.Byte, randBoundary(rnd, g.Line(p.Line))))
						}
					}
					if _, err := g.Apply(buffer.Transaction{BaseVersion: g.Version(), Edits: []buffer.Edit{ed}}); err != nil {
						t.Fatalf("trial %d: 編集 %+v を作れない: %v", trial, ed, err)
					}
					eds = append(eds, ed)
				}
				var err error
				if ch, err = b.Apply(buffer.Transaction{BaseVersion: b.Version(), Edits: eds}); err != nil {
					t.Fatalf("trial %d: %v", trial, err)
				}
			}
			if len(ch.Edits) == 0 {
				continue
			}
			log = append(log, fmt.Sprintf("%+v", ch.Edits))
			l.ApplyEdits(ch.Edits)
			for _, ed := range ch.Edits {
				refApply(ref, ed)
			}
			for n := range b.LineCount() {
				line := b.Line(n)
				var spans []decoSpan
				spans = d.appendLine(spans, n)
				got := coverage(line, func(x int) []refRange {
					var out []refRange
					for _, sp := range spans {
						if sp.start <= x && x < sp.end {
							out = append(out, refRange{style: d.style(sp), order: sp.order & (1<<priorityShift - 1)})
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
					t.Fatalf("trial %d step %d: text %q\nline %d %q\n got %q\nwant %q\nedits %q\nranges %+v",
						trial, step, b.Text(), n, line, got, want, log, hs)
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
		if len(dl.reps) > maxReps {
			t.Fatalf("line %d に置き換えが %d 個溜まった", dl.line, len(dl.reps))
		}
	}
	// 600 回の置き換えの後の範囲は、1 回ずつ置き換えの規則で当てたものと同じである（行末で終わる最後の範囲は、行の全体の置き換えで
	// 入れたテキストの終わりへ移るので、20 バイトの行に戻すと行末まで伸びる）。
	if got, want := rawOf(l, 7), []string{"0-3 keyword", "5-8 keyword", "10-13 keyword", "15-20 keyword"}; !slices.Equal(got, want) {
		t.Errorf("line 7 = %q, want %q", got, want)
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
