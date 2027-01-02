package editor

import (
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// 見比べの間に、変更の無い行の並びをまとめて閉じる切り替え（<Leader>z。FR-533、FR-534）を、キーと画面で確かめる。
// 閉じる範囲の決め方と、構文の範囲との重なりは、internal/fold の TestUnchangedKeys と TestUnchangedInvariants にある。

// unchangedText は、60 行のテキストを返す。10 行目から 50 行目が関数 Load、24 行目から 26 行目が if で、30 行目は line30 である。
func unchangedText(line30 string) string {
	lines := make([]string, 60)
	for i := range lines {
		lines[i] = fmt.Sprintf("  l%d", i+1)
	}
	lines[0], lines[9], lines[23], lines[25] = "package a", "func Load() {", "  if x {", "  }"
	lines[29], lines[49], lines[59] = line30, "}", "}"
	return strings.Join(lines, "\n") + "\n"
}

// closedLines は、見比べの側 side の閉じた行を、1 から数えた行の番号で書いて返す。イベントループの中で呼ぶ。
func (e *Editor) closedLines(side int) string {
	s := e.diff.sessions[0]
	t := s.folds.Table(side)
	var out []string
	for l := 0; l < s.bs[side].buf.LineCount(); l = t.Next(l) {
		if g, ok := t.ClosedAt(l); ok {
			out = append(out, fmt.Sprintf("%d-%d", g.Start+1, g.End))
		}
	}
	return strings.Join(out, " ")
}

// checkClosed は、差分の計算を待ち、両側の閉じた行が a と b で、画面の行が両側で並んでいるかを確かめる。
func (h *harness) checkClosed(p *peer, what, a, b string) {
	h.t.Helper()
	h.settle()
	h.eventually("差分の計算", func() bool { return !h.e.diff.sessions[0].stale() })
	h.e.do(func() {
		h.e.render()
		if ga, gb := h.e.closedLines(0), h.e.closedLines(1); ga != a || gb != b {
			h.t.Errorf("%s: 閉じた行 = %q と %q, want %q と %q", what, ga, gb, a, b)
		}
		r := &diffFoldRun{e: h.e, terms: [2]*fakeTerm{h.term, p.term.fakeTerm}, seen: map[string]int{}}
		if msg := r.check(); msg != "" {
			h.t.Errorf("%s: %s", what, msg)
		}
	})
}

// どちらの側で打っても、両側の同じ範囲が閉じ、もう一度打つと開く。カーソルは残る行へ移る。]c では何も開かず、検索では着いた行の範囲だけが開く。
//
// req: FR-533, FR-468
func TestDiffFoldUnchanged(t *testing.T) {
	const both = "1-23 37-60"
	h, p := diffFoldPair(t, unchangedText("  old"), unchangedText("  new"))
	line := func(what string, want ...int) {
		t.Helper()
		if got := []int{h.clientLine(0) + 1, h.clientLine(1) + 1}; !slices.Equal(got, want) {
			t.Errorf("%s: カーソルの行 = %v, want %v", what, got, want)
		}
	}
	h.keys("45G<Space>z")
	h.checkClosed(p, "A で閉じる", both, both)
	line("A で閉じる", 37, 37)
	if got := h.message(); got != "変更の無い行を閉じました" {
		t.Errorf("message = %q", got)
	}
	h.keys("gg]c")
	h.checkClosed(p, "]c", both, both)
	line("]c", 30, 30)
	h.keys("/l45<CR>")
	h.checkClosed(p, "検索", "1-23", "1-23")
	line("検索", 45, 45)
	p.keys("<Space>z")
	h.checkClosed(p, "B で残りを開く", "", "")
	p.keys("<Space>z")
	h.checkClosed(p, "B で閉じる", both, both)
	p.keys("ggza")
	h.checkClosed(p, "最初の行の za", "37-60", "37-60")
	p.keys("za")
	h.checkClosed(p, "もう一度 za", both, both)
	h.keys("30Gza")
	h.checkClosed(p, "関数の中の za", "37-60", "37-60")
	h.keys("za")
	h.checkClosed(p, "関数を閉じる", "10-50 51-60", "10-50 51-60")
	h.keys("zR")
	h.checkClosed(p, "zR", "", "")
	h.keys("10Gza<Space>z")
	h.checkClosed(p, "関数だけが閉じているとき", both, both)
	h.keys("30Gzc")
	h.checkClosed(p, "最初の行が隠れた関数の zc", "1-9 10-50 51-60", "1-9 10-50 51-60")
	line("最初の行が隠れた関数の zc", 10, 10)
	h.keys("<Space>z<Space>z30GVjzc")
	h.checkClosed(p, "選択の zc", "1-9 10-50 51-60", "1-9 10-50 51-60")
	h.keys("zRzM")
	h.checkClosed(p, "zM", "1-9 10-50 51-60", "1-9 10-50 51-60")

	// マクロの再生でも切り替える。
	h.keys("zRqa<Space>zq")
	h.checkClosed(p, "マクロの記録", both, both)
	h.keys("@a")
	h.checkClosed(p, "マクロの再生", "", "")
}

// 閉じた行は「最初の行 ⋯ N 行」と描き、最後の行が閉じの記号でもつながない。構文の範囲を閉じた行にはつなぐ。
//
// req: FR-533
func TestDiffFoldUnchangedScreen(t *testing.T) {
	h, p := diffFoldPair(t, unchangedText("  old"), unchangedText("  new"))
	h.keys("<Space>z")
	h.checkClosed(p, "閉じた後", "1-23 37-60", "1-23 37-60")
	rows := func(i int) string {
		var out []string
		h.e.do(func() {
			h.e.render()
			term := []*fakeTerm{h.term, p.term.fakeTerm}[i]
			term.mu.Lock()
			defer term.mu.Unlock()
			for _, l := range strings.Split(term.last.Grid.String(), "\n") {
				if strings.Contains(l, "⋯") {
					out = append(out, strings.TrimRight(l, " "))
				}
			}
		})
		return strings.Join(out, "|")
	}
	for i := range 2 {
		if got, want := rows(i), "package a ⋯ 22 行|  l37 ⋯ 23 行"; got != want {
			t.Errorf("側 %d の閉じた行 = %q, want %q", i, got, want)
		}
	}
	h.keys("zR10Gza")
	h.checkClosed(p, "Load を閉じる", "10-50", "10-50")
	if got, want := rows(0), "func Load() { ⋯ 40 行（変更 1 行） }"; got != want {
		t.Errorf("Load の閉じた行 = %q, want %q", got, want)
	}
}

// 差分が変わると、新しい変更とその前後を見せる。変更が消えても、見えている行は隠さず、閉じ直すと新しい差分で範囲を決める。
//
// req: FR-534
func TestDiffFoldUnchangedEdits(t *testing.T) {
	const both = "1-23 37-60"
	h, p := diffFoldPair(t, unchangedText("  old"), unchangedText("  new"))
	h.keys("<Space>z")
	h.checkClosed(p, "閉じる", both, both)

	// ファイルを外で書き換えて読み直す。45 行目が変わり、5 行目の前に 1 行が増える。
	var path string
	h.e.do(func() { path = h.e.diff.sessions[0].bs[1].path })
	text := strings.Replace(strings.Replace(unchangedText("  new"), "  l45\n", "  L45\n", 1), "  l5\n", "  added\n  l5\n", 1)
	if err := os.WriteFile(filepath.Clean(path), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	p.keys(":e!<CR>")
	h.checkClosed(p, "読み直し", "11-23 37-38 52-60", "12-24 38-39 53-61")
	p.keys("u")
	h.checkClosed(p, "読み直しのアンドゥ", "11-23 37-38 52-60", "11-23 37-38 52-60")
	p.keys("<Space>z<Space>z")
	h.checkClosed(p, "閉じ直し", both, both)

	// 開いた範囲で編集しても、ほかの範囲は閉じたままで、編集した行の周りは見えたままである。
	h.keys("ggza5Gonew<Esc>")
	h.checkClosed(p, "開いた範囲の編集", "38-61", "37-60")
	h.keys("u")
	h.checkClosed(p, "編集のアンドゥ", "37-60", "37-60")
	h.keys("30Gdo")
	h.checkClosed(p, "do で違いが無くなった後", "", "")
	h.keys("<Space>z")
	h.settle()
	if got := h.message(); got != "違いが無いので、変更の無い行を閉じません" {
		t.Errorf("message = %q", got)
	}
}

// 閉じた行の dd は、隠した行を含む範囲の全体を消す。x は、範囲を開いてから 1 文字を消す。
//
// req: FR-469, FR-533
func TestDiffFoldUnchangedLineEdit(t *testing.T) {
	h, p := diffFoldPair(t, unchangedText("  old"), unchangedText("  new"))
	h.keys("<Space>zGx")
	h.checkClosed(p, "x", "1-23", "1-23")
	h.keys("u<Space>z<Space>zggdd")
	h.settle()
	h.e.do(func() {
		if got := h.e.diff.sessions[0].bs[0].buf; got.LineCount() != 37 || got.Line(0) != "  if x {" {
			t.Errorf("dd の後 = %d 行、最初の行 %q", got.LineCount(), got.Line(0))
		}
	})
}

// 構文の範囲が無いファイルでも使える。見比べていないタブでは E99 にし、違いが少なくて閉じる範囲が無ければ知らせる。
//
// req: FR-533
func TestDiffFoldUnchangedMessages(t *testing.T) {
	text := strings.Repeat("x\n", 7)
	h, p, _, _ := startDiffPairTerm(t, newFakeTerm(), map[string]string{"a.txt": text, "b.txt": text + "y\n"})
	h.keys("<Space>z")
	h.settle()
	if got := h.message(); got != "閉じる行がありません（変更の前後 6 行は残します）" {
		t.Errorf("範囲が無いとき = %q", got)
	}
	h.keys("za")
	h.settle()
	if got := h.message(); !strings.HasPrefix(got, "E490") {
		t.Errorf("範囲が無いときの za = %q", got)
	}
	// 両側の先頭に、同じ 10 行を足す。
	h.keys("gg10Ox<Esc>")
	p.keys("gg10Ox<Esc>")
	h.settle()
	h.keys("<Space>z")
	h.checkClosed(p, "構文の範囲が無いとき", "1-11", "1-11")
	h.keys("ggzaza")
	h.checkClosed(p, "構文の範囲が無いときの za", "1-11", "1-11")
	h.keys("zo")
	h.checkClosed(p, "zo", "", "")
	h.keys("5Gzc")
	h.checkClosed(p, "開いた範囲の中の zc", "1-11", "1-11")
	h.keys(":diffoff<CR><Space>z")
	h.settle()
	if got := h.message(); got != "E99: このタブは見比べていません" {
		t.Errorf("見比べていないとき = %q", got)
	}
}

// 見比べを終えると、始める前の開閉に戻る。始め直すと、すべて開いた状態で始まる。
//
// req: FR-507, FR-533
func TestDiffFoldUnchangedRestores(t *testing.T) {
	h, p := diffFoldPair(t, unchangedText("  old"), unchangedText("  new"))
	h.keys(":diffoff<CR>24Gzcgg")
	h.settle()
	masks := func() (out [2]string) {
		h.e.do(func() {
			for i, c := range h.clients() {
				bs := h.e.viewOf(c).cur
				for l := range bs.buf.LineCount() {
					out[i] += maskChar(h.e.shownFolds(bs.bufferState), l)
				}
			}
		})
		return out
	}
	before := masks()
	if strings.Count(before[0], "#") != 1 || strings.Contains(before[1], "#") {
		t.Fatalf("見比べる前 = %q", before)
	}
	h.keys(":diffthis<CR>")
	h.settle()
	p.keys(":diffthis<CR>")
	h.checkClosed(p, "始めた直後", "", "")
	h.keys("<Space>z")
	h.checkClosed(p, "閉じる", "1-23 37-60", "1-23 37-60")
	h.keys(":diffoff<CR>")
	h.settle()
	if got := masks(); got != before {
		t.Errorf("終えた後 = %q, want %q", got, before)
	}
	h.keys(":diffthis<CR>")
	h.settle()
	p.keys(":diffthis<CR>")
	h.checkClosed(p, "始め直した直後", "", "")
}

// 無作為なテキスト、範囲、開閉、移動、編集で、画面の行が両側で並ぶことと、未変更の範囲を閉じた行が、変更のある行とその前後 6 行を
// 含まないことを確かめる。
//
// req: FR-533, FR-534
func TestDiffFoldUnchangedRandom(t *testing.T) {
	seen := map[string]int{}
	for seed := range uint64(30) {
		t.Run(fmt.Sprintf("seed=%d", seed), func(t *testing.T) {
			rng := rand.New(rand.NewPCG(1056, seed)) //nolint:gosec // テストの入力を作るだけで、暗号には使わない
			var a, b strings.Builder
			for i := range 2 + rng.IntN(4) {
				// 違いのある所の間に、違いの無い関数を並べる。
				x, y := randomPair(rng)
				a.WriteString(x)
				b.WriteString(y)
				for k := range rng.IntN(5) {
					same := fmt.Sprintf("s%d_%d {\n  p%d\n  q%d\n  r\n}\n\n", i, k, i, k)
					a.WriteString(same)
					b.WriteString(same)
				}
				if rng.IntN(2) == 0 {
					// 最初の行が、変更の 7 行以上前にある関数。閉じた並びに、関数の最初の行が隠れる。
					head := fmt.Sprintf("l%d {\n%s", i, strings.Repeat("  a\n", 7+rng.IntN(4)))
					tail := strings.Repeat("  b\n", rng.IntN(12)) + "}\n\n"
					a.WriteString(head + "  mid1\n" + tail)
					b.WriteString(head + "  mid2\n" + tail)
				}
			}
			h, r := startDiffFoldRun(t, rng, a.String(), b.String(), 8+rng.IntN(20))
			r.more = []string{
				"<Space>z", "<Space>z", "<Space>z", "<Space>z", "za", "za", "zaza", "zRzM", "u",
				"zR<Space>z/mid<CR>zc", "zR<Space>z/mid<CR>2zc", "zR<Space>z/mid<CR>Vjzc", "zR<Space>z]czC",
			}
			r.run(t, h, seed, 60, seen)
		})
	}
	for _, k := range []string{"未変更の範囲を閉じた行", "両方の閉じた行", "zc で縮めた並び"} {
		if seen[k] == 0 {
			t.Errorf("試していない状態がある: %s", k)
		}
	}
}
