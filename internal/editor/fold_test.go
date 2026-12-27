package editor

import (
	"os"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
	"github.com/piplupflipper/vi-imitation/internal/fold"
	"github.com/piplupflipper/vi-imitation/internal/option"
)

// setFold は、カーソルのあるバッファの版 v で、拡張機能 x の折りたためる範囲を rs にする。
func (h *harness) setFold(v ext.Version, rs ...ext.FoldRange) {
	h.e.do(func() { h.e.setFolds("x", ext.FoldSetParams{Buffer: h.e.cur.id, Version: v, Folds: rs}) })
}

// foldMask は、カーソルのあるバッファの行ごとの見え方を返す（"." は見える行、"#" は閉じた範囲の残る行、"-" は隠した行）。
func (h *harness) foldMask() string {
	var b strings.Builder
	h.e.do(func() {
		for l := range h.e.cur.buf.LineCount() {
			s, ok := h.e.cur.folds.ClosedAt(l)
			switch {
			case !ok:
				b.WriteByte('.')
			case s.Start == l:
				b.WriteByte('#')
			default:
				b.WriteByte('-')
			}
		}
	})
	return b.String()
}

// checkFold は、行ごとの見え方が want になったかを確かめる。
func (h *harness) checkFold(what, want string) {
	h.t.Helper()
	h.settle()
	if got := h.foldMask(); got != want {
		h.t.Errorf("%s: %s, want %s", what, got, want)
	}
}

const foldGo = `package a

func Load(path string) error {
	if path == "" {
		return nil
	}
	return open(path)
}

func open(p string) error {
	return nil
}
`

var foldGoRanges = []ext.FoldRange{{StartLine: 2, EndLine: 8}, {StartLine: 3, EndLine: 6}, {StartLine: 9, EndLine: 12}}

// 拡張機能が範囲を渡すと、zc で関数を 1 行に閉じ、j と k が 1 行として動く。zM の後に zo で開くと、中の if は閉じたままである。
// 閉じると、カーソルは残る行へ移る。範囲の無い位置では E490 を出す。
//
// req: FR-464, FR-465, FR-467
func TestFoldEditor(t *testing.T) {
	h := mouseStart(t, Config{}, map[string]string{"a.go": foldGo}, "a.go")
	h.keys("zc")
	h.settle()
	if m := h.message(); !strings.Contains(m, "E490") {
		t.Errorf("範囲が無いときの zc = %q, want E490", m)
	}
	h.setFold(h.version(), foldGoRanges...)
	h.checkFold("届いた直後", "............")
	h.keys("6jzc") // 7 行目（return open(path)）
	h.screenHas("関数を閉じる", "package a\n\nfunc Load(path string) error { ⋯ 5 行 }\n\nfunc open(p string) error {")
	if got := h.cursor(); got != (buffer.Position{Line: 2}) {
		t.Errorf("閉じた後のカーソル = %+v, want 2:0", got)
	}
	h.keys("jj")
	h.settle()
	if got := h.cursor(); got.Line != 9 {
		t.Errorf("jj = %+v, want 9 行目", got)
	}
	h.keys("zMkk")
	h.screenHas("すべて閉じる", "package a\n\nfunc Load(path string) error { ⋯ 5 行 }\n\nfunc open(p string) error { ⋯ 2 行 }\n~")
	h.keys("zo")
	h.screenHas("外側だけを開く", "func Load(path string) error {\n        if path == \"\" { ⋯ 2 行 }\n        return open(path)\n}\n\nfunc open(p string) error { ⋯ 2 行 }")
	h.keys("zR")
	h.checkFold("zR", "............")
	h.keys("ggzc")
	h.settle()
	if m := h.message(); !strings.Contains(m, "E490") {
		t.Errorf("範囲の外の zc = %q, want E490", m)
	}
}

// 編集に合わせて範囲をずらし、開閉の状態を保つ。範囲の前、中、後、境目の編集と、そのアンドゥで確かめる。
// 範囲の中の行の編集は、範囲を開いてから行う（opened。閉じたままの編集の対象は fold_edit_test.go で確かめる）。どの場合も、最後に zM で
// 閉じて、ずらした範囲を見る。
//
// req: FR-464
func TestFoldShiftsWithEdits(t *testing.T) {
	const text = "a\nb\nf {\n1\n2\n}\nc\nd\n"
	const closed, opened = false, true
	for _, tc := range []struct {
		name, keys, want, undo string
		opened                 bool
	}{
		{"前に行を足す", "ggOx<Esc>", "...#---..", "..#---..", closed},
		{"前の行を消す", "ggdd", ".#---..", "..#---..", closed},
		{"すぐ上に行を足す", "2Gox<Esc>", "...#---..", "..#---..", closed},
		{"残る行の上に行を足す", "3GOx<Esc>", "...#---..", "..#---..", closed},
		{"残る行に文字を足す", "3GAx<Esc>", "..#---..", "..#---..", opened},
		{"中に行を足す", ":4s/1/1\\r1/<CR>", "..#----..", "..#---..", closed},
		{"中の行を消す", "zR:4d<CR>", "..#--..", "..#---..", opened},
		// 範囲の終わりへの挿入では広げないので、範囲の終わりまで消した行を戻しても、次の一覧が届くまで範囲は戻らない（折り返さない塊と同じ）。
		{"中の行をすべて消す", "zR:4,6d<CR>", ".....", "", opened},
		{"最後の行を消す", "zR:6d<CR>", "..#--..", "", opened},
		{"すぐ下に行を足す", "7GOx<Esc>", "..#---...", "..#---..", closed},
		{"最後の行の行末から行を足す", "6Gox<Esc>", "..#---...", "..#---..", closed},
		{"最後の行の下に貼る", "6Gp", "..#---...", "..#---..", closed},
		{"最後の行の途中で行を分ける", "zR6Gi<CR><Esc>", "..#----..", "..#---..", opened},
		{"最後の行の前の行の行末から行を足す", "zR5Gox<Esc>", "..#----..", "..#---..", opened},
		{"後の行を消す", "7Gdd", "..#---.", "..#---..", closed},
		{"範囲の全体を消す", ":3,6d<CR>", "....", "", closed},
		{"範囲を含む行を消す", ":2,7d<CR>", "..", "", closed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := mouseStart(t, Config{}, map[string]string{"a.txt": text}, "a.txt")
			h.keys("yy")
			h.settle()
			h.setFold(h.version(), ext.FoldRange{StartLine: 2, EndLine: 6})
			h.keys("3Gzcgg")
			h.checkFold("閉じた後", "..#---..")
			h.keys(tc.keys)
			if tc.opened {
				h.checkFold("編集の直後", strings.Repeat(".", len(tc.want)))
				h.keys("zM")
			}
			h.checkFold("編集の後", tc.want)
			h.keys("uzM")
			h.settle()
			if got := h.foldMask(); tc.undo != "" && got != tc.undo {
				t.Errorf("アンドゥの後: %s, want %s", got, tc.undo)
			}
		})
	}
}

// 1 回のキーの列（マクロの再生）の中の編集の後も、j は編集に合わせてずらした範囲で動く。
//
// req: FR-464, FR-465
func TestFoldShiftsInMacro(t *testing.T) {
	h := mouseStart(t, Config{}, map[string]string{"a.txt": "a\nb\nc\nf {\n1\n2\n}\nd\ne\n"}, "a.txt")
	h.setFold(h.version(), ext.FoldRange{StartLine: 3, EndLine: 7})
	h.keys("4Gzcggqaddjjjqu")
	h.checkFold("閉じた後", "...#---..")
	h.keys("gg@a")
	h.settle()
	if got := h.cursor(); got != (buffer.Position{Line: 6}) {
		t.Errorf("カーソル = %+v, want 6:0", got)
	}
	h.checkFold("マクロの後", "..#---..")
}

// マクロの中で、上下の移動を挟まずに編集が 2 つ続いた後の j も、両方の編集でずらした範囲で動く。
//
// req: FR-464, FR-465
func TestFoldShiftsTwiceInMacro(t *testing.T) {
	h := mouseStart(t, Config{}, map[string]string{"a.txt": "a\nb\nc\nf {\n1\n2\n}\nd\ne\n"}, "a.txt")
	h.setFold(h.version(), ext.FoldRange{StartLine: 3, EndLine: 7})
	h.keys("4GzcggyyqappjjjjquuG")
	h.checkFold("閉じた後", "...#---..")
	h.keys("gg@a")
	h.settle()
	if got := h.cursor(); got != (buffer.Position{Line: 9}) {
		t.Errorf("カーソル = %+v, want 9:0", got)
	}
	h.checkFold("マクロの後", ".....#---..")
}

// foldFuncs は、閉じた範囲を消したときの引き継ぎを確かめるテキストである。f、g、h の 3 つの関数が並ぶ。
const foldFuncs = "top\n\nf {\n1\n2\n}\n\ng {\n3\n4\n}\n\nh {\n5\n6\n}\nend\n"

// foldBraces は、カーソルのあるバッファの "{" で終わる行から "}" の行までの範囲を、今の版の一覧にして送る。
func (h *harness) foldBraces() {
	h.settle()
	h.e.do(func() {
		b := h.e.cur.buf
		var rs []ext.FoldRange
		for l, start := 0, 0; l < b.LineCount(); l++ {
			if strings.HasSuffix(b.Line(l), "{") {
				start = l
			} else if b.Line(l) == "}" {
				rs = append(rs, ext.FoldRange{StartLine: start, EndLine: l + 1})
			}
		}
		h.e.setFolds("x", ext.FoldSetParams{Buffer: h.e.cur.id, Version: ext.Version(b.Version()), Folds: rs})
	})
}

// edit は、カーソルのあるバッファの start から end までを、利用者の操作でない 1 つの編集で text に置き換える。
func (h *harness) edit(start, end buffer.Position, text string) {
	h.t.Helper()
	h.settle()
	h.e.do(func() {
		bs := h.e.cur
		ed := buffer.Edit{Range: buffer.Range{Start: start, End: end}, Text: text}
		ch, err := bs.buf.Apply(buffer.Transaction{BaseVersion: bs.buf.Version(), Edits: []buffer.Edit{ed}})
		if err != nil {
			h.t.Fatal(err)
		}
		h.e.commitChange(bs, ch)
	})
}

// 閉じた範囲を消すと、同じ行へ来た下の範囲には開閉を引き継がない。全体を置き換えて空になった範囲は、次の一覧で同じ行から始まれば引き継ぐ。
// 1 つの編集で開いた範囲と閉じた範囲をまとめて置き換えたときは、どれにも引き継がずに開く。
//
// req: FR-464
func TestFoldInheritsOnlySameRange(t *testing.T) {
	at := func(l, b int) buffer.Position { return buffer.Position{Line: l, Byte: b} }
	// reload は、ファイルの old を text に外から書き換えて読み直す。
	reload := func(old, text string) func(h *harness) {
		return func(h *harness) {
			h.t.Helper()
			var path string
			h.e.do(func() { path = h.e.cur.path })
			if err := os.WriteFile(path, []byte(strings.Replace(foldFuncs, old, text, 1)), 0o600); err != nil {
				h.t.Fatal(err)
			}
			h.keys(":e!<CR>")
		}
	}
	for _, tc := range []struct {
		name, closeKeys string
		change          func(h *harness)
		before, after   string // 次の一覧が届く前と後の見え方
	}{
		{"閉じた関数を外から消して読み直す", "3Gzc", reload("f {\n1\n2\n}\n\n", ""), "............", "............"},
		{"閉じた関数を外から消し、次の関数も変えて読み直す", "3Gzc", reload("f {\n1\n2\n}\n\ng {\n3", "g {\n9"), "............", "............"},
		// 読み直しの差分は、入れ替えた関数の片方（ここでは f）を変わっていない行として残し、もう片方を消して足す（#808）。
		{
			"隣り合う関数を外で入れ替えて読み直す", "3Gzc",
			reload("f {\n1\n2\n}\n\ng {\n3\n4\n}", "g {\n3\n4\n}\n\nf {\n1\n2\n}"), ".......#---......", ".......#---......",
		},
		{
			"隣り合う関数を外で入れ替えて読み直す（下を閉じる）", "8Gzc",
			reload("f {\n1\n2\n}\n\ng {\n3\n4\n}", "g {\n3\n4\n}\n\nf {\n1\n2\n}"), ".................", ".................",
		},
		// 違う行の始めから終わりまでを 1 つの編集で置き換えると、f も g も空になって同じ行に集まる（PR #774 の再レビューの再現）。
		{
			"閉じた関数を消し、次の関数も変える 1 つの編集", "3Gzc",
			func(h *harness) { h.edit(at(2, 0), at(8, 1), "g {\n9") }, "............", "............",
		},
		{
			"隣り合う関数を入れ替える 1 つの編集", "3Gzc",
			func(h *harness) { h.edit(at(2, 0), at(10, 1), "g {\n3\n4\n}\n\nf {\n1\n2\n}") }, ".................", ".................",
		},
		{
			"隣り合う関数を入れ替える 1 つの編集（下を閉じる）", "8Gzc",
			func(h *harness) { h.edit(at(2, 0), at(10, 1), "g {\n3\n4\n}\n\nf {\n1\n2\n}") }, ".................", ".................",
		},
		{"閉じた関数を消して戻す", "3Gzc", func(h *harness) { h.keys(":3,7d<CR>uG") }, ".................", "................."},
		{"閉じた関数を消す", "3Gzc", func(h *harness) { h.keys(":3,7d<CR>G") }, "............", "............"},
		{
			"閉じた関数の前の行から消す", "3Gzc",
			func(h *harness) { h.edit(at(1, 0), at(7, 0), "\n") }, "............", "............",
		},
		{
			"閉じた関数の本体から次の関数の最初の行の途中までを消す", "3Gzc",
			func(h *harness) { h.edit(at(2, 3), at(7, 3), "") }, "............", "............",
		},
		{
			// 最初の行の途中で終わる編集では、残った部分の行（入れたテキストの最後の行）を、範囲の最初の行にする。
			"閉じた関数の前の行から最初の行の途中までを置き換える", "8Gzc",
			func(h *harness) { h.edit(at(1, 0), at(7, 1), "new\nx\nG") }, "...#---......", "...#---......",
		},
		{
			"本体を置き換える", "3Gzc",
			func(h *harness) { h.edit(at(2, 3), at(5, 1), "\n9\n}") }, "..#--...........", "..#--...........",
		},
		{
			"関数と次の空行をまとめて置き換え、範囲が空になる", "3Gzc",
			func(h *harness) { h.edit(at(2, 0), at(7, 0), "f {\n8\n9\n}\n\n") }, ".................", "..#---...........",
		},
		{
			"f から末尾までを置き換える", "13Gzc",
			func(h *harness) {
				h.edit(at(2, 0), at(16, 3), strings.Replace(foldFuncs[5:len(foldFuncs)-1], "1", "9", 1))
			},
			".................", ".................",
		},
		{
			"f の途中から末尾までを置き換える", "13Gzc",
			func(h *harness) {
				h.edit(at(2, 1), at(16, 3), strings.Replace(foldFuncs[6:len(foldFuncs)-1], "1", "9", 1))
			},
			".................", ".................",
		},
		{
			"f の前から h の最後の行までを置き換える", "13Gzc",
			func(h *harness) {
				h.edit(at(0, 0), at(15, 1), strings.Replace(foldFuncs[:len(foldFuncs)-5], "1", "9", 1))
			},
			".................", ".................",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := mouseStart(t, Config{}, map[string]string{"a.txt": foldFuncs}, "a.txt")
			h.foldBraces()
			h.keys(tc.closeKeys + "G")
			h.settle()
			if !strings.Contains(h.foldMask(), "#---") {
				t.Fatalf("閉じていない: %s", h.foldMask())
			}
			tc.change(h)
			h.checkFold("一覧が届く前", tc.before)
			h.foldBraces()
			h.checkFold("一覧が届いた後", tc.after)
		})
	}
	// 空行を挟まずに並ぶ関数で、閉じた関数を消してすぐに戻す（PR #774 のレビューの再現）。
	h := mouseStart(t, Config{}, map[string]string{"a.txt": "a\nb\nf {\n1\n2\n}\ng {\n3\n4\n}\nc\n"}, "a.txt")
	h.foldBraces()
	h.keys("3GzcG:3,6d<CR>uG")
	h.foldBraces()
	h.checkFold(":3,6d<CR>u", "...........")
}

// 編集より前の版で作った一覧も、範囲の最後の行の行末から足した行を範囲に入れない。折り返さない塊のずらし方は変えない。
//
// req: FR-464, FR-388
func TestFoldOldListAfterAppend(t *testing.T) {
	h := mouseStart(t, Config{}, map[string]string{"a.txt": "a\nf {\n1\n}\nz\n"}, "a.txt")
	old := h.version()
	h.setNoWrap(old, nil, ext.NoWrapRegion{StartLine: 1, EndLine: 4})
	h.keys("4Gonew<Esc>gg")
	h.settle()
	h.setFold(old, ext.FoldRange{StartLine: 1, EndLine: 4})
	h.keys("zM")
	h.checkFold("前の版の一覧", ".#--..")
	h.e.do(func() {
		if b := h.e.cur.noWrapLayers["x"][0]; b.Start != 1 || b.End != 5 {
			t.Errorf("折り返さない塊 = [%d, %d), want [1, 5)", b.Start, b.End)
		}
	})
}

// カーソルの行もテキストも変わらなくても、開閉で行の高さが変われば、カーソルが表示領域に入るように最初の行を決め直す。
//
// req: FR-465
func TestFoldOpenKeepsCursorVisible(t *testing.T) {
	h := mouseStart(t, Config{}, map[string]string{"a.txt": strings.Repeat("x\n", 40)}, "a.txt")
	h.setFold(h.version(), ext.FoldRange{StartLine: 0, EndLine: 30})
	h.keys("zM5j")
	h.settle()
	h.e.do(h.e.render) // 閉じたままの画面を、カーソルが動いた後に 1 回は描く
	h.keys("zR")
	h.settle()
	h.e.do(func() {
		r, l := h.e.renderer, h.e.cur.state.Cursor().Line
		if l != 34 || l < r.Top() || l >= r.Botline() {
			t.Errorf("カーソルの行 %d が表示領域 [%d, %d) の外にある", l, r.Top(), r.Botline())
		}
	})
}

// 拡張機能へ送らなくなったバッファ（不正な UTF-8 を入れた）と、名前の無い空のバッファを :e で使い回したバッファでは、範囲を消す。
// 送っていない間に届いた一覧は捨てる。
//
// req: FR-464
func TestFoldWithheldAndReplaced(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "a\nb\nc\nd\n"})
	empty := func(h *harness, what string) {
		t.Helper()
		h.e.do(func() {
			if !h.e.cur.folds.Empty() {
				t.Errorf("%s: 範囲が残っている", what)
			}
		})
	}
	h := start(t, Config{WorkDir: dir, Extensions: fakeSpecs(t)}, "a.txt")
	h.settle()
	h.setFold(h.version(), ext.FoldRange{StartLine: 0, EndLine: 3})
	h.keys("zc")
	h.checkFold("閉じた後", "#--.")
	setLinewiseRegister(h, 'a', "\xff")
	h.keys(`G"ap`)
	h.settle()
	empty(h, "送らなくなった後")
	h.setFold(h.version(), ext.FoldRange{StartLine: 0, EndLine: 3})
	empty(h, "送っていない間に届いた一覧")

	r := start(t, Config{WorkDir: dir})
	r.settle()
	var id ext.BufferID
	r.e.do(func() {
		id = r.e.cur.id
		r.e.cur.folds = &fold.Table{}
		r.e.cur.folds.Set("x", []fold.Span{{Start: 0, End: 3}}, 4)
	})
	r.keys(":e a.txt<CR>")
	r.settle()
	r.e.do(func() {
		if r.e.cur.id != id {
			t.Fatalf("空のバッファを使い回していない（%d から %d）", id, r.e.cur.id)
		}
	})
	empty(r, ":e で読み込んだ後")
}

// 取っておくイベントが上限を超えたら、fold/set も古いものから捨てる。
//
// req: FR-464
func TestFoldHoldLimit(t *testing.T) {
	h := start(t, Config{Host: exthost.Config{MaxQueuedEvents: 2}})
	h.e.do(func() {
		for v := range ext.Version(4) {
			h.e.hold(&exthost.FoldSet{Extension: "x", Params: ext.FoldSetParams{Version: v}})
		}
		if len(h.e.held.events) != 2 || h.e.held.events[0].(*exthost.FoldSet).Params.Version != 2 {
			t.Errorf("取っておいたイベント = %d 件, want 版 2 と 3 の 2 件", len(h.e.held.events))
		}
		h.e.held.events = nil
	})
}

// 行を折り返さない窓の横のホイールは、見えている行のうち閉じた行を除いた最も長い行までしか送らず、閉じた範囲より下の見えている行も数える。
//
// req: FR-465
func TestFoldWheelHorizontal(t *testing.T) {
	left := func(h *harness) (l int) {
		h.e.do(func() { l = h.e.renderer.Left() })
		return l
	}
	// 残る行が最も長い。1 行目（20 文字）の最後の列までしか送らない。
	h := mouseStart(t, Config{}, map[string]string{"a.txt": strings.Repeat("a", 20) + "\n" + strings.Repeat("f", 90) + "\n1\n}\n"}, "a.txt")
	h.setFold(h.version(), ext.FoldRange{StartLine: 1, EndLine: 4})
	h.keys("zM")
	h.settle()
	for range 20 {
		h.mouse("<ScrollWheelRight>", 1, 3)
	}
	if got := left(h); got != 19 {
		t.Errorf("閉じた行が最も長いときの左の端 = %d, want 19", got)
	}
	// 隠した 50 行の下の長い行（画面では 3 行目）まで数える。
	h = mouseStart(t, Config{}, map[string]string{"a.txt": "a\nf {\n" + strings.Repeat("1\n", 50) + "}\n" + strings.Repeat("b", 60) + "\n"}, "a.txt")
	h.setFold(h.version(), ext.FoldRange{StartLine: 1, EndLine: 53})
	h.keys("zM")
	h.settle()
	h.mouse("<ScrollWheelRight>", 3, 3)
	if got := left(h); got != 6 {
		t.Errorf("閉じた範囲の下の長い行を見た左の端 = %d, want 6", got)
	}
}

// 新しい一覧は、版の番号に応じてずらして使い、始まりの行が同じ範囲の開閉を引き継ぐ。一覧に無い閉じた範囲は、開くまで残す。
// 拡張機能が止まると範囲を消して、隠した行を見せる。
//
// req: FR-464
func TestFoldSetReplacesList(t *testing.T) {
	h := mouseStart(t, Config{}, map[string]string{"a.go": foldGo}, "a.go")
	old := h.version()
	h.setFold(old, foldGoRanges...)
	h.keys("zMggOx<Esc>")
	h.checkFold("閉じて上に 1 行足す", "...#-----.#--")
	// 前の版で作った一覧は、足した行の分だけずらす。open の範囲が無いが、閉じているので残る。
	h.setFold(old, foldGoRanges[:2]...)
	h.checkFold("前の版の一覧", "...#-----.#--")
	h.setFold(h.version()+1, ext.FoldRange{StartLine: 0, EndLine: 5})
	h.checkFold("新しすぎる版の一覧は捨てる", "...#-----.#--")
	h.keys("Gzo")
	h.settle()
	h.setFold(h.version(), ext.FoldRange{StartLine: 3, EndLine: 9})
	h.checkFold("開いた範囲は次の一覧で消える", "...#-----....")
	h.keys("zc")
	h.settle()
	if m := h.message(); !strings.Contains(m, "E490") {
		t.Errorf("消えた範囲の zc = %q, want E490", m)
	}
	h.e.do(func() { h.e.clearExtension("x") })
	h.checkFold("拡張機能が止まった", ".............")
}

// 補完の候補の追加の編集が、表示領域の中の閉じた範囲の隠した行に当たるときも、見えていない行の編集として知らせる。
//
// req: FR-436, FR-465
func TestFoldOffscreenEdits(t *testing.T) {
	h := mouseStart(t, Config{}, map[string]string{"a.txt": "f {\n1\n}\na\n"}, "a.txt")
	h.setFold(h.version(), ext.FoldRange{StartLine: 0, EndLine: 3})
	h.keys("zc")
	h.screenHas("閉じる", "f { ⋯ 2 行 }")
	h.settle()
	h.e.do(func() {
		at := func(l int) []buffer.Edit {
			p := buffer.Position{Line: l}
			return []buffer.Edit{{Range: buffer.Range{Start: p, End: p}, Text: "x\n"}}
		}
		if got := h.e.offscreenEdits(at(1)); got != "候補の追加の編集: 2 行目に 1 行足した" {
			t.Errorf("隠した行 = %q", got)
		}
		if got := h.e.offscreenEdits(at(0)) + h.e.offscreenEdits(at(3)); got != "" {
			t.Errorf("見えている行 = %q", got)
		}
	})
}

// 閉じた範囲が新しい一覧で下へ広がって、カーソルの行を隠すことになるときは、開く。
//
// req: FR-464
func TestFoldGrowsOverCursor(t *testing.T) {
	h := mouseStart(t, Config{}, map[string]string{"a.txt": "f {\n1\n}\na\nb\nc\n"}, "a.txt")
	h.setFold(h.version(), ext.FoldRange{StartLine: 0, EndLine: 3})
	h.keys("zcjj")
	h.checkFold("閉じた後", "#--...")
	h.setFold(h.version(), ext.FoldRange{StartLine: 0, EndLine: 4})
	h.checkFold("カーソルより上まで広がる", "#---..")
	h.setFold(h.version(), ext.FoldRange{StartLine: 0, EndLine: 6})
	h.checkFold("カーソルの行まで広がる", "......")
}

// 行を折り返さない窓が横にスクロールしていても、閉じた行は行の先頭から描き、閉じた行へ移っても横の位置を動かさない。カーソルは本文の
// 0 列目に描く。行を折り返す窓では、長い残る行も折り返さず、右の端で切る。
//
// req: FR-465
func TestFoldHorizontal(t *testing.T) {
	long := strings.Repeat("0123456789", 6)
	text := long + "\nf(" + long + "\n1\n)\n" + long + "\n"
	h := mouseStart(t, Config{}, map[string]string{"a.txt": text}, "a.txt")
	h.setFold(h.version(), ext.FoldRange{StartLine: 1, EndLine: 4})
	h.keys("jzck$")
	h.screenHas("横にスクロールする", long[39:]+"\nf("+long[:38]+"\n"+long[39:])
	h.keys("j")
	h.settle()
	var left int
	h.e.do(func() { left = h.e.renderer.Left() })
	h.term.mu.Lock()
	cur := h.term.last.Cursor
	h.term.mu.Unlock()
	if left != 39 || cur.Row != 2 || cur.Col != 0 {
		t.Errorf("閉じた行へ移った後: 横の位置 %d カーソル %d,%d, want 39, 2,0", left, cur.Row, cur.Col)
	}
	h.keys("0zc:set wrap<CR>") // 0 は範囲を開く（FR-468）
	h.screenHas("折り返す窓", long[:40]+"\n"+long[40:]+"\nf("+long[:38]+"\n"+long[:40]+"\n"+long[40:])
}

// 見比べの間は、閉じた範囲もすべて開いているものとして描き、上下の移動も 1 行ずつ数える。zc は E490 になる。
// 見比べを終えると、閉じた範囲に戻る。カーソルが隠れる行にあれば、その範囲は開く。
//
// req: FR-465, FR-468
func TestFoldNotInDiff(t *testing.T) {
	term := newFakeTerm()
	term.w, term.h = 40, 12
	h, p, _, _ := startDiffPairTerm(t, term, map[string]string{"a.txt": "a\nf {\n1\n}\nb\n", "b.txt": "a\nf {\n1\n}\nc\n"})
	h.keys(":diffoff<CR>j")
	h.settle()
	h.setFold(h.version(), ext.FoldRange{StartLine: 1, EndLine: 4})
	h.keys("zc")
	h.screenHas("見比べの前", "a\nf { ⋯ 2 行 }\nb\n~")
	var a, b *bufferState
	h.e.do(func() {
		a, b = h.e.viewOf(h.e.clients[0]).cur, h.e.viewOf(h.e.clients[1]).cur
		h.e.startDiff(a, b)
	})
	h.keys("jzc")
	h.screenHas("見比べの間", "a\nf {\n1\n}\nb\n~")
	h.settle()
	if got := h.cursor(); got.Line != 2 {
		t.Errorf("見比べの間の j = %+v, want 2 行目", got)
	}
	if m := h.message(); !strings.Contains(m, "E490") {
		t.Errorf("見比べの間の zc = %q, want E490", m)
	}
	h.keys("k:diffoff<CR>")
	h.screenHas("見比べの後", "a\nf { ⋯ 2 行 }\nb\n~")
	h.settle()
	h.e.do(func() { h.e.startDiff(a, b) })
	h.keys("j:diffoff<CR>")
	h.screenHas("隠れる行にカーソルを置いて終えた後", "a\nf {\n1\n}\nb\n~")

	// 相手の client が終えたときも、こちらの隠れる行のカーソルを見せる。
	h.settle()
	h.e.do(func() {
		a.folds.CloseAll()
		h.e.startDiff(a, b)
		a.state.SetCursor(buffer.Position{Line: 2})
	})
	p.keys(":diffoff<CR>")
	h.settle()
	h.e.do(func() {
		if got := maskOf(a); got != "....." || a.state.Cursor().Line != 2 {
			t.Errorf("相手が見比べを終えた後 = %s %+v, want 開いた範囲の 2 行目", got, a.state.Cursor())
		}
	})
}

// フォーカスを入れたプレビューの中のバッファは、閉じた範囲も開いているものとして描く。
//
// req: FR-465
func TestFoldNotInPreview(t *testing.T) {
	h := mouseStart(t, Config{Options: map[string]option.Value{}}, map[string]string{"a.go": foldGo}, "a.go")
	h.setFold(h.version(), foldGoRanges...)
	h.keys("zM")
	h.settle()
	h.e.do(func() {
		st := h.e.cur.state
		vp := st.Viewport
		st.Viewport = previewViewport{}
		if st.Folds() != nil {
			t.Error("プレビューの State に、折りたたみの表を渡している")
		}
		st.Viewport = floatViewport{}
		if st.Folds() != nil {
			t.Error("ポップアップの State に、折りたたみの表を渡している")
		}
		st.Viewport = vp
		if h.e.frame().Folds != nil {
			t.Error("ポップアップの元になる Frame に、折りたたみの表を入れている")
		}
	})
}
