package editor

import (
	"fmt"
	"testing"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
)

// tailOld と tailNew は、差分の塊の置き方で、右の Parse の途中に、左の Parse の終わりがそろう組である（PR #1004 のレビュー）。
// 右で Parse を閉じると、9 行目から後ろの Parse の残りが見えたままになる。
const (
	tailOld = `package svc

import "strings"

// Parse は、行を項目に分ける。
func Parse(line string) []string {
	return split(line)
}

func split(line string) []string {
	parts := strings.Split(line, ",")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts
}
`
	tailNew = `package svc

import "strings"

// Parse は、行を項目に分ける。
func Parse(line string) []string {
	if line == "" {
		return nil
	}
	var out []string
	for _, p := range strings.Split(line, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
`
	// crossOld と crossNew は、右の for の途中に、左の Parse の終わりがそろう組である。
	crossOld = "func Parse() {\n  return split\n}\n\nfunc split() {\n  x\n}\n"
	crossNew = "func Parse() {\n  var out\n  for {\n    a\n    b\n  }\n  return out\n}\n"
	// nestOld と nestNew は、右の if の終わりも、左の if の終わりに合わせて上のほうにそろう組である。右の関数を閉じると、if の最初の行が隠れ、
	// if の閉じ括弧が見えたまま残る。
	nestOld = "func f() {\n  if a {\n    p\n  }\n}\n\nfunc g() {\n  if b {\n    z\n  }\n}\n"
	nestNew = "func f() {\n  if a {\n    x\n    y\n    z\n  }\n}\n"
)

// 閉じた関数の、隠さずに残した末尾の中でも、for などを za と zc で開閉できる。範囲の無い行と、for や if の最初の行が隠れているときの za は、
// その関数を開く。選択の zc は、関数だけを閉じる。右の側でキーを打つ。
//
// req: FR-507
func TestDiffFoldShownTail(t *testing.T) {
	const (
		open  = "................."
		parse = ".....#--........."
		both  = ".....#--..#----.."
		cross = "#--....."
	)
	for _, tc := range []struct {
		name, old, new, keys, want string
	}{
		{"関数だけを閉じる", tailOld, tailNew, "6Gzc", parse},
		{"for の行の za", tailOld, tailNew, "6Gzc11Gza", both},
		{"続けて za で開く", tailOld, tailNew, "6Gzc11Gzaza", parse},
		{"もう一度 za で閉じる", tailOld, tailNew, "6Gzc11Gzazaza", both},
		{"for の行の zc", tailOld, tailNew, "6Gzc11Gzc", both},
		// zM の後は、左だけにある split が for を隠しているので、1 つ目の za は split を、2 つ目は for を開く。3 つ目で for を閉じる。
		{"zM の後に開いた for", tailOld, tailNew, "zM11Gza11Gza", ".....#--...#--..."},
		{"zM の後に開いた for を閉じる", tailOld, tailNew, "zM11Gza11Gzaza", both},
		{"for の外の行の za は関数を開く", tailOld, tailNew, "6Gzc16Gza", open},
		{"for の外の行の zc は何も変えない", tailOld, tailNew, "6Gzc16Gzc", parse},
		{"関数の全体を選んだ zc", tailOld, tailNew, "6GV17Gzc", parse},
		{"最初の行が隠れた for の za は、関数を開くだけである", crossOld, crossNew, "ggzc5Gza", "........"},
		{"続けて za を打つと for を閉じる", crossOld, crossNew, "ggzc5Gzaza", "..#---.."},
		{"最初の行が隠れた for の zc は、何も変えない", crossOld, crossNew, "ggzc5Gzc", cross},
		{"関数の中に入った if の前", nestOld, nestNew, "ggzc", "#---..."},
		{"関数の中に入った if の閉じ括弧の za は、関数を開くだけである", nestOld, nestNew, "ggzc6Gza", "......."},
		{"関数の中に入った if の閉じ括弧の zc は、何も変えない", nestOld, nestNew, "ggzc6Gzc", "#---..."},
		{"またぐ for のある関数の全体を選んだ zc", crossOld, crossNew, "ggVGzc", cross},
		{"またぐ for までを選んだ zc", crossOld, crossNew, "ggV6Gzc", cross},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, p := diffFoldPair(t, tc.old, tc.new)
			p.keys(tc.keys)
			h.settle()
			h.e.do(func() {
				h.e.render()
				if got := h.e.diffMask(1); got != tc.want {
					t.Errorf("右の見え方 = %s, want %s", got, tc.want)
				}
				r := &diffFoldRun{e: h.e, terms: [2]*fakeTerm{h.term, p.term.fakeTerm}, seen: map[string]int{}}
				if msg := r.check(); msg != "" {
					t.Error(msg)
				}
			})
		})
	}
}

// 見比べの間に、本体の似た関数を外で入れ替えて読み直しても、閉じた印は、利用者が閉じていない関数へ移らない。
// もう片側の、一緒に閉じた範囲も開く。
//
// req: FR-464, FR-507
func TestDiffFoldReload(t *testing.T) {
	fn := func(name string, n int) string { return fmt.Sprintf("func %s() {\n  p(%d)\n  return\n}\n\n", name, n) }
	a, b := fn("fa", 1), fn("fb", 2)
	const head = "package a\n\n"
	h, _ := diffFoldPair(t, head+a+b, head+a+b)
	h.keys("3Gzcgg")
	h.settle()
	h.e.do(func() {
		h.checkDiffMask("読み直す前", "..#---......", "..#---......")
		h.e.reloadFromDisk(h.e.diff.sessions[0].bs[0], buffer.New(head+b+a))
		h.e.render()
	})
	h.sendBraces()
	h.e.do(func() {
		h.e.freshDiff(h.e.diff.sessions[0])
		h.checkDiffMask("入れ替えて読み直した後", "............", "............")
	})
}

// 見比べの間にバッファを拡張機能へ送らなくなるか、別の内容に置き換わると、見比べの表の範囲も消える。
//
// req: FR-464, FR-507
func TestDiffFoldClear(t *testing.T) {
	h, _ := diffFoldPair(t, diffFoldA, diffFoldB)
	h.keys("8Gzcgg") // A だけにある関数
	h.settle()
	h.e.do(func() {
		s := h.e.diff.sessions[0]
		h.checkDiffMask("消す前", ".......#--........", openB)
		h.e.clearWithheld(s.bs[0].bufferState)
		if got := h.e.diffMask(0); got != openA {
			t.Errorf("消した直後 = %s, want %s", got, openA)
		}
		h.e.freshDiff(s)
		h.checkDiffMask("消した後", openA, openB)
	})
}

// 閉じた範囲の残る行にカーソルがあるときに、新しい一覧の外側の範囲がその行を隠したら、外側だけを開き、カーソルの行から始まる範囲は閉じた
// まま残す（command.State の ShowCursorLine と同じ規則）。
//
// req: FR-468, FR-507
func TestDiffFoldKeepsCursorHead(t *testing.T) {
	const text = "o {\na\ni {\nb\n}\n}\nc\n"
	h, _ := diffFoldPair(t, text, text)
	set := func(rs ...ext.FoldRange) {
		s := h.e.diff.sessions[0]
		for i := range s.bs {
			h.e.setFolds("x", ext.FoldSetParams{Buffer: s.bs[i].id, Folds: rs})
		}
	}
	inner := ext.FoldRange{StartLine: 2, EndLine: 5}
	h.e.do(func() { set(ext.FoldRange{StartLine: 0, EndLine: 2}, inner) })
	h.keys("ggzc3Gzc")
	h.settle()
	h.e.do(func() {
		h.checkDiffMask("一覧の前", "#-#--..", "#-#--..")
		set(ext.FoldRange{StartLine: 0, EndLine: 6}, inner)
		h.checkDiffMask("外側が広がった後", "..#--..", "..#--..")
		if c := h.e.diff.sessions[0].bs[0].state.Cursor().Line; c != 2 {
			t.Errorf("カーソルの行 = %d, want 2", c)
		}
	})
}
