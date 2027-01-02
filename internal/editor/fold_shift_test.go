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
	"github.com/piplupflipper/vi-imitation/internal/fold"
	"github.com/piplupflipper/vi-imitation/internal/input"
)

// naiveFoldSpan は、範囲 [start, end) に、変更 chs の編集を 1 つずつ当ててずらす。#778 で速くする前の本体の実装で、
// 規則（fold.Table の ShiftEdits の doc）をそのまま書いたものである。速くした実装と結果を比べる基準にするので、合わせて書き換えない。
func naiveFoldSpan(start, end int, chs ...buffer.Change) (int, int) {
	s, e, lost := buffer.Position{Line: start}, buffer.Position{Line: end}, false
	for _, ch := range chs {
		for i, ed := range ch.Edits {
			appended := ed.Range.Start == ed.Range.End && ch.AtLineEnd(i) && e.Byte == 0 && ed.Range.Start.Line == e.Line-1
			if !appended {
				e = shiftEnd(e, ed)
			}
			if ed.Range.Start.Less(s) && s.Less(ed.Range.End) {
				if s.Line == ed.Range.End.Line {
					s = ed.Range.End
				} else {
					lost = true
				}
			}
			s = shiftPos(s, ed)
		}
	}
	if e.Byte > 0 {
		e.Line++
	}
	if lost {
		e.Line = s.Line
	}
	return s.Line, max(e.Line, s.Line)
}

// foldRace は、同じバッファの折りたたみを、本体の実装（bs.folds）と素直な実装（naive）の両方で持つ。
type foldRace struct {
	t     *testing.T
	rng   *rand.Rand
	e     *Editor
	bs    *bufferState
	naive *fold.Table
	log   []string
}

func newFoldRace(t *testing.T, rng *rand.Rand) *foldRace {
	var text strings.Builder
	for range 5 + rng.IntN(40) {
		text.WriteString(strings.Repeat("x", rng.IntN(4)) + "\n")
	}
	bs := &bufferState{id: 1, buf: buffer.New(text.String())}
	bs.state = command.New(bs.buf, input.NewParser(input.DefaultKeymap(Operations())), commandOperations())
	r := &foldRace{t: t, rng: rng, e: &Editor{bufs: []*bufferState{bs}}, bs: bs, naive: &fold.Table{}}
	r.set("a", 0)
	return r
}

func (r *foldRace) note(format string, args ...any) {
	r.log = append(r.log, fmt.Sprintf(format, args...))
}

// set は、拡張機能 id の無作為な一覧を、back 個前の変更の後の版のものとして送る。
func (r *foldRace) set(id string, back int) {
	back = min(back, len(r.bs.history))
	chs := r.bs.history[len(r.bs.history)-back:]
	v := r.bs.buf.Version()
	if back > 0 {
		v = chs[0].Before
	}
	n := r.bs.buf.LineCount()
	p := ext.FoldSetParams{Buffer: r.bs.id, Version: ext.Version(v)}
	var spans []fold.Span
	for range 1 + r.rng.IntN(12) {
		s := r.rng.IntN(n)
		end := s + r.rng.IntN(2+r.rng.IntN(12))
		p.Folds = append(p.Folds, ext.FoldRange{StartLine: s, EndLine: end})
		s, end = naiveFoldSpan(s, end, chs...)
		spans = append(spans, fold.Span{Start: s, End: end})
	}
	r.note("set %s 版 %d %+v", id, v, p.Folds)
	line := r.bs.state.Cursor().Line
	_, hidden := r.naive.ClosedAt(line)
	r.naive.Set(id, spans, n)
	if !hidden {
		r.naive.Reveal(line)
	}
	r.e.setFolds(id, p)
}

// commit は、適用した変更 ch で両方の範囲をずらす。
func (r *foldRace) commit(ch buffer.Change) {
	r.note("%+v 行末 %v", ch.Edits, ch.EndsLine)
	r.bs.shiftAllFolds(ch)
	r.naive.Shift(func(s, e int) (int, int) { return naiveFoldSpan(s, e, ch) })
	r.bs.history = append(r.bs.history, ch)
}

// edit は、b のテキストへの無作為な編集を 1 つ作る。near が負でなければ、その行の近くを編集する。
func (r *foldRace) edit(b *buffer.Buffer, near int) buffer.Edit {
	pick := func(ss ...string) string { return ss[r.rng.IntN(len(ss))] }
	last := b.LineCount() - 1
	line := r.rng.IntN(last + 1)
	if near >= 0 && r.rng.IntN(3) > 0 {
		line = min(max(near+r.rng.IntN(3)-1, 0), last)
	}
	at := func(l int) buffer.Position {
		switch n := len(b.Line(l)); r.rng.IntN(3) {
		case 0:
			return buffer.Position{Line: l}
		case 1:
			return buffer.Position{Line: l, Byte: n}
		default:
			return buffer.Position{Line: l, Byte: r.rng.IntN(n + 1)}
		}
	}
	s := at(line)
	end := s
	text := pick("", "z", "\n", "\nnew", "a\nb", "new\n", "\n\n\n", "p\nq\nr\n")
	switch r.rng.IntN(5) {
	case 0: // 挿入
	case 1: // 行末への挿入（o）
		s.Byte = len(b.Line(line))
		end, text = s, pick("\n", "\nnew", "\na\nb")
	case 2: // 行ごとの削除（dd）
		s.Byte = 0
		end, text = buffer.Position{Line: min(line+1+r.rng.IntN(3), last)}, ""
	default: // 範囲の最初の行をまたぐ削除と、複数の範囲をまとめて置き換える編集
		end = at(min(line+r.rng.IntN(1+r.rng.IntN(20)), last))
	}
	if end.Less(s) {
		s, end = end, s
	}
	return buffer.Edit{Range: buffer.Range{Start: s, End: end}, Text: text}
}

// apply は、1 つか複数の無作為な編集を、1 つの変更として適用する。
func (r *foldRace) apply() {
	n := 1
	if r.rng.IntN(3) == 0 {
		n += r.rng.IntN(6)
	}
	// 編集の位置は、前の編集を適用した後のテキストの上で決めるので、写しに 1 つずつ適用しながら作る。
	b := buffer.New(r.bs.buf.Text())
	near := -1
	var eds []buffer.Edit
	for range n {
		ed := r.edit(b, near)
		if _, err := b.Apply(buffer.Transaction{BaseVersion: b.Version(), Edits: []buffer.Edit{ed}}); err != nil {
			r.t.Fatal(err)
		}
		near = ed.Range.Start.Line + strings.Count(ed.Text, "\n")
		eds = append(eds, ed)
	}
	ch, err := r.bs.buf.Apply(buffer.Transaction{BaseVersion: r.bs.buf.Version(), Edits: eds})
	if err != nil {
		r.t.Fatal(err)
	}
	r.commit(ch)
}

// toggle は、同じ開閉の操作を両方に行う。
func (r *foldRace) toggle() {
	line, last, count := r.rng.IntN(r.bs.buf.LineCount()), r.rng.IntN(r.bs.buf.LineCount()), 1+r.rng.IntN(3)
	op := r.rng.IntN(9)
	r.note("開閉 %d 行 %d-%d 回数 %d", op, line, last, count)
	var found [2]bool
	for i, t := range []*fold.Table{r.bs.folds, r.naive} {
		switch op {
		case 0, 1:
			found[i] = t.Close(line, count)
		case 2:
			found[i] = t.Open(line, count)
		case 3:
			found[i] = t.Toggle(line, count)
		case 4:
			found[i] = t.CloseRecursive(line)
		case 5:
			found[i] = t.OpenRecursive(line)
		case 6:
			found[i] = t.Range(min(line, last), max(line, last), count == 1, count == 2)
		case 7:
			found[i] = t.Reveal(line)
		default:
			if count == 1 {
				t.CloseAll()
			} else {
				t.OpenAll()
			}
		}
	}
	if found[0] != found[1] {
		r.t.Fatalf("開閉の答え = %v, want %v\n%s", found[0], found[1], strings.Join(r.log, "\n"))
	}
}

// compare は、両方の、画面に出す閉じた範囲と行の数え方が同じかを確かめる。
func (r *foldRace) compare() {
	r.t.Helper()
	got, want := r.bs.folds, r.naive
	n := r.bs.buf.LineCount()
	same := got.Empty() == want.Empty() && got.Folded() == want.Folded() && got.Gen() == want.Gen() && got.Count(n) == want.Count(n)
	for l := 0; same && l <= n; l++ {
		s, ok := got.ClosedAt(l)
		s2, ok2 := want.ClosedAt(l)
		same = s == s2 && ok == ok2 && got.Index(l) == want.Index(l) && got.Line(l) == want.Line(l)
	}
	if !same {
		r.t.Fatalf("got Empty %v Gen %d %v\nwant Empty %v Gen %d %v\n%s", got.Empty(), got.Gen(), closedSpans(got, n),
			want.Empty(), want.Gen(), closedSpans(want, n), strings.Join(r.log, "\n"))
	}
}

// closedSpans は、画面に 1 行で出す閉じた範囲を上から並べる。
func closedSpans(t *fold.Table, lines int) (out []fold.Span) {
	for l := 0; l < lines; l = t.Next(l) {
		if s, ok := t.ClosedAt(l); ok {
			out = append(out, s)
		}
	}
	return out
}

// allSpans は、使っている範囲を、中の範囲も含めてすべて並べる。すべて閉じてから 1 段ずつ開くので、開閉の状態は変わる。
func allSpans(t *fold.Table, lines int) (out []fold.Span) {
	t.CloseAll()
	for l := range lines {
		for {
			s, ok := t.ClosedAt(l)
			if !ok {
				break
			}
			out = append(out, s)
			t.Open(l, 1)
		}
	}
	return out
}

// checkFoldRaces は、種 from から to の前までで、無作為な操作を 40 回ずつ行って比べる。
func checkFoldRaces(t *testing.T, from, to uint64) {
	t.Helper()
	for seed := from; seed < to; seed++ {
		r := newFoldRace(t, rand.New(rand.NewPCG(778, seed))) //nolint:gosec // テストの入力を作るだけで、暗号には使わない
		// 開いた範囲だけの組と、閉じた範囲の多い組を作る。並べ直しを後回しにするのは、前のほうだけである。
		toggles := r.rng.IntN(5)
		for range 40 {
			switch k := r.rng.IntN(20); {
			case k < 11:
				r.apply()
			case k < 13:
				if ch, ok := r.bs.buf.Undo(); ok {
					r.commit(ch)
				}
			case k < 14:
				if ch, ok := r.bs.buf.Redo(); ok {
					r.commit(ch)
				}
			case k < 14+toggles:
				r.toggle()
			case k == 18:
				r.set([]string{"a", "b"}[r.rng.IntN(2)], r.rng.IntN(5))
			case k == 19 && r.rng.IntN(5) == 0:
				r.note("b を消す")
				r.bs.removeFolds("b")
				r.naive.Remove("b")
			}
			r.compare()
		}
		n := r.bs.buf.LineCount()
		if got, want := allSpans(r.bs.folds, n), allSpans(r.naive, n); !slices.Equal(got, want) {
			t.Fatalf("seed %d: すべての範囲 = %v, want %v\n%s", seed, got, want, strings.Join(r.log, "\n"))
		}
		r.compare()
	}
}

// 無作為な編集、アンドゥ、リドゥ、開閉、一覧の送り直し（前の版のものを含む）を続けても、範囲と開閉と世代の番号は、
// 編集を 1 つずつ当てて、そのたびに並べ直す素直な実装と同じになる。
//
// req: FR-464, FR-465
func TestFoldShiftMatchesNaive(t *testing.T) {
	checkFoldRaces(t, 0, 1500)
}
