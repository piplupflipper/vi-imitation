package ui

import (
	"fmt"
	"maps"
	"math"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
)

// rawOf は、l の n 行目の範囲を、[start-end style] の文字列にする。前の行から続く始まりは ^、次の行へ続く終わりは $ にする。
func rawOf(l *DecoLayer, n int) []string {
	var out []string
	for _, sp := range l.appendRaw(nil, n) {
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
			name: "行をまたぐ範囲の始まりの行を消す", lines: 4,
			hs:   []Highlight{{Range: rng(1, 2, 3, 2), Style: "c"}},
			eds:  []buffer.Edit{edit(1, 0, 2, 0, "")},
			want: [][]string{nil, {"^-$ c"}, {"^-2 c"}, nil},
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

// flatLayer は、DecoLayer と同じずらし方を、すべての行の範囲を行ごとに持つ形で当てる、試験のための写しである。
// DecoLayer の segs と over の帳簿づけ（区間の分け方、行の番号の足し方、後ろから前への列の直し方）を、これと比べて確かめる。
type flatLayer map[int][]decoSpan

func (f flatLayer) apply(ed buffer.Edit) {
	s, e := ed.Range.Start, ed.Range.End
	sh := decoShift{ed: ed, newEnd: editEnd(ed)}
	sh.repl = s.Line == e.Line && s.Byte < e.Byte && ed.Text != "" && !containsNewline(ed.Text)
	delta := sh.newEnd.Line - e.Line
	pieces := sh.shiftLine(nil, s.Line, f[s.Line])
	if e.Line != s.Line {
		pieces = sh.shiftLine(pieces, e.Line, f[e.Line])
	}
	next := flatLayer{}
	for n, spans := range f {
		switch {
		case n < s.Line:
			next[n] = spans
		case n > e.Line:
			next[n+delta] = spans
		}
	}
	for _, dl := range groupPieces(nil, pieces) {
		next[dl.line] = dl.spans
	}
	clear(f)
	maps.Copy(f, next)
}

func containsNewline(s string) bool {
	return slices.Contains([]byte(s), '\n')
}

// 何度ずらしても、DecoLayer の各行の範囲は、すべての行を持つ写し（flatLayer）に同じ編集を当てたものと同じである。
// 編集の列は、前から後ろ、後ろから前（アンドゥの形）、ばらばらの順を混ぜる。
//
// req: FR-383
func TestDecoLayerSameAsFlat(t *testing.T) {
	names := []string{StyleKeyword, StyleString, StyleComment}
	const lines, width = 12, 8
	rnd := rand.New(rand.NewPCG(5, 29)) //nolint:gosec // テストの入力を作るだけで、暗号には使わない
	randPos := func(n int) buffer.Position { return pos(rnd.IntN(n), rnd.IntN(width)) }
	randText := func() string {
		return []string{"", "", "x", "xyz", "\n", "a\nb", "\n\n\n", "long text"}[rnd.IntN(8)]
	}
	for trial := range 400 {
		hs := make([]Highlight, rnd.IntN(30))
		for i := range hs {
			a, b := randPos(lines), randPos(lines)
			if b.Less(a) {
				a, b = b, a
			}
			if rnd.IntN(2) == 0 {
				b = pos(a.Line, a.Byte+rnd.IntN(4))
			}
			hs[i] = Highlight{Range: buffer.Range{Start: a, End: b}, Style: names[rnd.IntN(len(names))]}
		}
		l := NewDecoLayerSeq(slices.Values(hs), lines)
		flat := flatLayer{}
		for n := range lines {
			if spans := l.base.appendLine(nil, n); len(spans) > 0 {
				flat[n] = spans
			}
		}
		n := lines
		for range 8 {
			var eds []buffer.Edit
			switch rnd.IntN(3) {
			case 0: // ばらばら
				for range 1 + rnd.IntN(3) {
					a, b := randPos(n+1), randPos(n+1)
					if b.Less(a) {
						a, b = b, a
					}
					eds = append(eds, buffer.Edit{Range: buffer.Range{Start: a, End: b}, Text: randText()})
				}
			case 1: // 後ろから前（重ならない）
				p := pos(n+1, 0)
				for range 1 + rnd.IntN(4) {
					end := pos(rnd.IntN(p.Line+1), rnd.IntN(width))
					if p.Less(end) {
						end = p
					}
					if len(eds) > 0 && !end.Less(p) {
						break
					}
					start := pos(rnd.IntN(end.Line+1), rnd.IntN(width))
					if end.Less(start) {
						start = end
					}
					eds = append(eds, buffer.Edit{Range: buffer.Range{Start: start, End: end}, Text: randText()})
					p = start
				}
			default: // 1 行の中
				a := randPos(n + 1)
				eds = append(eds, buffer.Edit{Range: buffer.Range{Start: a, End: pos(a.Line, a.Byte+rnd.IntN(3))}, Text: randText()})
			}
			l.ApplyEdits(eds)
			// 後ろから前への列を直すのは DecoLayer も写しも同じ（ascendingEdits）。直した列が元の列と同じテキストになることは
			// TestAscendingEdits が確かめる。
			for _, ed := range ascendingEdits(eds) {
				flat.apply(ed)
				n += editEnd(ed).Line - ed.Range.End.Line
			}
			n = max(n, 1)
			for m := range n + 4 {
				if !slices.IsSortedFunc(l.appendRaw(nil, m), compareStart) {
					t.Fatalf("trial %d: line %d が開始の順でない: %q", trial, m, rawOf(l, m))
				}
				// 同じ開始の範囲の並びは決めていない（描画は order で重ねる）ので、並べてから比べる。
				got, want := rawOf(l, m), rawOfSpans(l, flat[m])
				slices.Sort(got)
				slices.Sort(want)
				if !slices.Equal(got, want) {
					t.Fatalf("trial %d: edits %+v: line %d = %q, want %q", trial, eds, m, got, want)
				}
			}
		}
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

// rawOfSpans は、rawOf と同じ形で spans を文字列にする。
func rawOfSpans(l *DecoLayer, spans []decoSpan) []string {
	tmp := &DecoLayer{base: l.base, over: []decoLine{{line: 0, spans: spans}}}
	return rawOf(tmp, 0)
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
