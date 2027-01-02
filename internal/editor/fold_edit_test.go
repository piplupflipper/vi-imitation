package editor

import (
	"fmt"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/option"
)

// foldCase は、範囲のあるバッファの 1 つの状態である。closed は、閉じる範囲（folds の添字）を、内側から並べたものである。
type foldCase struct {
	lines  []string
	folds  []ext.FoldRange
	closed []int
	cursor buffer.Position
	macro  string // 空でなければ、先に a に記録しておくキーの列
}

// foldResult は、キーを打った後の状態である。mask は foldMask と同じ形の、行ごとの見え方である。
type foldResult struct {
	text, mask string
	cursor     buffer.Position
	reg        command.Register
	mode       command.Mode
	failed     bool // どれかのキーの操作が失敗したか
}

// foldRun は、カーソルのあるバッファを c の状態に作り直し、キーの列 keys を打った後の状態を返す。レジスターは空から始める。
// 端末を通さずにイベントループの中で打つので、多くの組を短い時間で試せる。check が nil でなければ、キーを 1 つ打つたびに呼ぶ。
func (h *harness) foldRun(c foldCase, keys string, check func(bs *bufView)) (r foldResult) {
	h.t.Helper()
	h.e.do(func() {
		e, bs := h.e, h.cur()
		if c.macro != "" {
			for _, k := range editcmd.MustParseKeys("qa" + c.macro + "q") {
				e.feedKey(k)
			}
		}
		e.replaceBuffer(bs.bufferState, buffer.New(strings.Join(c.lines, "\n")+"\n"))
		regs := bs.state.Registers()
		macro, _ := regs.Get('a')
		cfg := regs.Config()
		*regs = command.Registers{}
		regs.SetConfig(cfg)
		if c.macro != "" {
			regs.Set('a', macro)
		}
		before, _ := regs.Get(0)
		e.setFolds("x", ext.FoldSetParams{Buffer: bs.id, Version: ext.Version(bs.buf.Version()), Folds: c.folds})
		for _, i := range c.closed {
			bs.folds.Close(c.folds[i].StartLine, 1)
		}
		bs.state.SetCursor(c.cursor)
		for _, k := range editcmd.MustParseKeys(keys) {
			if !e.feedKey(k) {
				r.failed = true
			}
			if check != nil {
				check(bs)
			}
		}
		lines := make([]string, bs.buf.LineCount())
		for l := range lines {
			lines[l] = bs.buf.Line(l)
		}
		r.text, r.mask = strings.Join(lines, "\n"), maskOf(bs.bufferState)
		r.cursor, r.mode = bs.state.Cursor(), bs.state.Mode()
		if reg, _ := bs.state.Registers().Get(0); reg.Text != before.Text || reg.Linewise != before.Linewise {
			r.reg = reg
		}
	})
	return r
}

// maskOf は、バッファ bs の行ごとの見え方を返す（foldMask の doc）。
func maskOf(bs *bufferState) string {
	var b strings.Builder
	for l := range bs.buf.LineCount() {
		s, ok := bs.folds.ClosedAt(l)
		switch {
		case !ok:
			b.WriteByte('.')
		case s.Start == l:
			b.WriteByte('#')
		default:
			b.WriteByte('-')
		}
	}
	return b.String()
}

// startFoldRun は、foldRun のためのエディタを始める。コメントの形は "# %s" にする。
func startFoldRun(t *testing.T) *harness {
	t.Helper()
	opts := map[string]option.Value{option.CommentString: option.StringValue("# %s")}
	return mouseStart(t, Config{Options: opts}, map[string]string{"a.txt": "a\n"}, "a.txt")
}

// foldEditCase は、2 つの関数 f（2〜5 行目）と g（7〜9 行目）を閉じたバッファである。カーソルは、1 から数えた行の、byteOff バイト目に置く。
func foldEditCase(line, byteOff int) foldCase {
	return foldCase{
		lines:  strings.Split("t|f {|1 a|2 b|}|m|g {|3|}|e", "|"),
		folds:  []ext.FoldRange{{StartLine: 1, EndLine: 5}, {StartLine: 6, EndLine: 9}},
		closed: []int{0, 1},
		cursor: buffer.Position{Line: line - 1, Byte: byteOff},
	}
}

// String は、結果を "テキスト 見え方 カーソル レジスター" の形で返す。改行は "|" にし、行単位のレジスターは最後に "|" を付ける。
// カーソルの行は 1 から、列は 0 から数える。
func (r foldResult) String() string {
	reg := strings.ReplaceAll(r.reg.Text, "\n", "|")
	if r.reg.Linewise {
		reg += "|"
	}
	return fmt.Sprintf("%s %s %d,%d %q", strings.ReplaceAll(r.text, "\n", "|"), r.mask, r.cursor.Line+1, r.cursor.Byte, reg)
}

// foldEditTests は、閉じた範囲の上（f の 2 行目）、手前（1 行目）、直後（6 行目）で打ったキーと、その結果である。
// 行単位の操作の結果のテキストとレジスターは、2026-12-23 に Neovim 0.12.5 と同じになることを確かめた（違うものは、行に書いた）。
// 文字単位の編集は、Neovim では範囲の全体を対象にする。
var foldEditTests = []struct {
	line int
	keys string
	want string
}{
	// 閉じた範囲の上の、行単位の操作。隠した行も対象とレジスターに入る。
	{2, "dd", `t|m|g {|3|}|e ..#--. 2,0 "f {|1 a|2 b|}|"`},
	{2, "2dd", `t|g {|3|}|e .#--. 2,0 "f {|1 a|2 b|}|m|"`},
	{2, "3dd", `t|e .. 2,0 "f {|1 a|2 b|}|m|g {|3|}|"`},
	{2, "dj", `t|g {|3|}|e .#--. 2,0 "f {|1 a|2 b|}|m|"`},
	{2, "dk", `m|g {|3|}|e .#--. 1,0 "t|f {|1 a|2 b|}|"`},
	{2, "yy", `t|f {|1 a|2 b|}|m|g {|3|}|e .#---.#--. 2,0 "f {|1 a|2 b|}|"`},
	{2, "yj", `t|f {|1 a|2 b|}|m|g {|3|}|e .#---.#--. 2,0 "f {|1 a|2 b|}|m|"`},
	{2, "ccX<Esc>", `t|X|m|g {|3|}|e ...#--. 2,0 "f {|1 a|2 b|}|"`},
	{2, "SX<Esc>", `t|X|m|g {|3|}|e ...#--. 2,0 "f {|1 a|2 b|}|"`},
	{2, ">", "t|\tf {|\t1 a|\t2 b|\t}|m|g {|3|}|e ......#--. 2,1 \"\""}, // ノーマルモードの > と < だけは、範囲を開く
	{2, "2>", "t|\tf {|\t1 a|\t2 b|\t}|\tm|g {|3|}|e ......#--. 2,1 \"\""},
	{2, "gUU", `t|F {|1 A|2 B|}|m|g {|3|}|e .#---.#--. 2,0 ""`},
	{2, "gUj", `t|F {|1 A|2 B|}|M|g {|3|}|e .#---.#--. 2,0 ""`},
	{2, "gcc", `t|# f {|# 1 a|# 2 b|# }|m|g {|3|}|e .#---.#--. 2,0 ""`},
	{2, "gcw", `t|# f {|# 1 a|# 2 b|# }|m|g {|3|}|e .#---.#--. 2,0 ""`}, // 行に働くオペレーターは、文字単位の対象でも範囲の全体
	{2, "d}", `t . 1,0 "f {|1 a|2 b|}|m|g {|3|}|e|"`},
	{2, "saj)", `t|(|f {|1 a|2 b|}|m|)|g {|3|}|e ..#---..#--. 3,0 ""`},
	// 行単位のビジュアルモード。
	{2, "Vd", `t|m|g {|3|}|e ..#--. 2,0 "f {|1 a|2 b|}|"`},
	{2, "Vy", `t|f {|1 a|2 b|}|m|g {|3|}|e .#---.#--. 2,0 "f {|1 a|2 b|}|"`},
	{2, "Vjd", `t|g {|3|}|e .#--. 2,0 "f {|1 a|2 b|}|m|"`},
	{2, "V>><Esc>", "t|\t\tf {|\t\t1 a|\t\t2 b|\t\t}|m|g {|3|}|e .#---.#--. 2,0 \"\""},
	{2, "VJ", `t|f { 1 a 2 b }|m|g {|3|}|e ...#--. 2,11 ""`},
	{2, "VjAx<Esc>", `t|f {x|1 ax|2 bx|}x|mx|g {|3|}|e ......#--. 2,3 ""`},
	{2, "V<Esc>zRgvd", `t|m|g {|3|}|e ...... 2,0 "f {|1 a|2 b|}|"`},
	// 行を足す操作は、範囲の外に足して、範囲は閉じたままにする。
	{2, "onew<Esc>", `t|f {|1 a|2 b|}|new|m|g {|3|}|e .#---..#--. 6,2 ""`},
	{2, "Onew<Esc>", `t|new|f {|1 a|2 b|}|m|g {|3|}|e ..#---.#--. 2,2 ""`},
	{2, "yyp", `t|f {|1 a|2 b|}|f {|1 a|2 b|}|m|g {|3|}|e .#---.....#--. 6,0 "f {|1 a|2 b|}|"`},
	{2, "yyP", `t|f {|1 a|2 b|}|f {|1 a|2 b|}|m|g {|3|}|e .....#---.#--. 2,0 "f {|1 a|2 b|}|"`},
	// J は、残る行と隠れた次の行をつなぐ（Neovim と同じ）。範囲は開く。
	{2, "J", `t|f { 1 a|2 b|}|m|g {|3|}|e .....#--. 2,3 ""`},
	{2, "3J", `t|f { 1 a 2 b|}|m|g {|3|}|e ....#--. 2,7 ""`},
	// 文字単位の編集は、範囲を開いて、カーソルの文字から行う。
	{2, "x", `t| {|1 a|2 b|}|m|g {|3|}|e ......#--. 2,0 "f"`},
	{2, "D", `t||1 a|2 b|}|m|g {|3|}|e ......#--. 2,0 "f {"`},
	{2, "dw", `t|{|1 a|2 b|}|m|g {|3|}|e ......#--. 2,0 "f "`},
	{2, "dl", `t| {|1 a|2 b|}|m|g {|3|}|e ......#--. 2,0 "f"`},
	{2, "CX<Esc>", `t|X|1 a|2 b|}|m|g {|3|}|e ......#--. 2,0 "f {"`},
	{2, "cwX<Esc>", `t|X {|1 a|2 b|}|m|g {|3|}|e ......#--. 2,0 "f"`},
	{2, "rZ", `t|Z {|1 a|2 b|}|m|g {|3|}|e ......#--. 2,0 ""`},
	{2, "~", `t|F {|1 a|2 b|}|m|g {|3|}|e ......#--. 2,1 ""`},
	{2, "gUw", `t|F {|1 a|2 b|}|m|g {|3|}|e ......#--. 2,0 ""`},
	{2, "saiw)", `t|(f) {|1 a|2 b|}|m|g {|3|}|e ......#--. 2,1 ""`},
	{2, "yw", `t|f {|1 a|2 b|}|m|g {|3|}|e ......#--. 2,0 "f "`},
	{2, "ylp", `t|ff {|1 a|2 b|}|m|g {|3|}|e ......#--. 2,1 "f"`},
	{2, "vd", `t| {|1 a|2 b|}|m|g {|3|}|e ......#--. 2,0 "f"`},
	{2, "ix<Esc>", `t|xf {|1 a|2 b|}|m|g {|3|}|e ......#--. 2,0 ""`},
	// Ex コマンドの行の範囲。
	{2, ":d<CR>", `t|m|g {|3|}|e ..#--. 2,0 "f {|1 a|2 b|}|"`},
	{2, ":s/$/Z/<CR>", `t|f {Z|1 aZ|2 bZ|}Z|m|g {|3|}|e .#---.#--. 2,0 ""`},
	{2, ":.,.+1d<CR>", `t|g {|3|}|e .#--. 2,0 "f {|1 a|2 b|}|m|"`},
	{2, ":d|d<CR>", `t|g {|3|}|e .#--. 2,0 "m|"`},
	{2, "V:d<CR>", `t|m|g {|3|}|e ..#--. 2,0 "f {|1 a|2 b|}|"`},
	{2, ":%s/a/Z/<CR>", `t|f {|1 Z|2 b|}|m|g {|3|}|e .#---.#--. 2,0 ""`},
	{2, ":s/b/Z/<CR>dd", `t|m|g {|3|}|e ..#--. 2,0 "f {|1 a|2 Z|}|"`},
	{2, ":4<CR>", `t|f {|1 a|2 b|}|m|g {|3|}|e .#---.#--. 2,0 ""`}, // 隠した行へは移らず、残る行に置く
	{2, ":g/a/d<CR>", `t|f {|2 b|}|m|g {|3|}|e .#--.#--. 2,0 "1 a|"`},
	// 次の 4 つは、隠した行だけか、書いた範囲より後ろの行が消えるのを避けて、Neovim と変えた。Neovim は順に、f も消す、5 行目だけを消す、
	// 5 行目と 6 行目を消す、3〜6 行目を消す。
	{2, ":1,.-1d<CR>", `f {|1 a|2 b|}|m|g {|3|}|e #---.#--. 1,0 "t|"`},
	{2, ":d<Space>1<CR>", `t|m|g {|3|}|e ..#--. 2,0 "f {|1 a|2 b|}|"`},
	{2, ":d<Space>2<CR>", `t|g {|3|}|e .#--. 2,0 "f {|1 a|2 b|}|m|"`},
	{2, ":g/1/.,.+1d<CR>", `t|f {|}|m|g {|3|}|e .#-.#--. 2,0 "1 a|2 b|"`},
	// アンドゥは範囲を開く。消して戻した範囲は、拡張機能の次の一覧が届くまで無い。
	{2, "ddu", `t|f {|1 a|2 b|}|m|g {|3|}|e ......#--. 2,0 "f {|1 a|2 b|}|"`},
	{2, ">u", `t|f {|1 a|2 b|}|m|g {|3|}|e ......#--. 2,0 ""`},
	{2, "onew<Esc>u", `t|f {|1 a|2 b|}|m|g {|3|}|e ......#--. 5,0 ""`},
	{2, "yypu", `t|f {|1 a|2 b|}|m|g {|3|}|e ......#--. 5,0 "f {|1 a|2 b|}|"`}, // Neovim のカーソルは 2 行目
	{2, "yypu<C-r>", `t|f {|1 a|2 b|}|f {|1 a|2 b|}|m|g {|3|}|e ..........#--. 5,0 "f {|1 a|2 b|}|"`},
	// 閉じた範囲の手前。V の後の移動で入った閉じた範囲（Vj の 5 つ）は、Neovim では残る行だけが対象になる。
	{1, "dd", `f {|1 a|2 b|}|m|g {|3|}|e #---.#--. 1,0 "t|"`},
	{1, "2dd", `m|g {|3|}|e .#--. 1,0 "t|f {|1 a|2 b|}|"`},
	{1, "dj", `m|g {|3|}|e .#--. 1,0 "t|f {|1 a|2 b|}|"`},
	{1, "Vjd", `m|g {|3|}|e .#--. 1,0 "t|f {|1 a|2 b|}|"`},
	{1, "Vjy", `t|f {|1 a|2 b|}|m|g {|3|}|e .#---.#--. 2,0 "t|f {|1 a|2 b|}|"`},
	{1, "Vj><Esc>", "\tt|\tf {|\t1 a|\t2 b|\t}|m|g {|3|}|e .#---.#--. 2,0 \"\""},
	{1, "vj><Esc>", "\tt|\tf {|\t1 a|\t2 b|\t}|m|g {|3|}|e .#---.#--. 2,0 \"\""},
	{1, "VjJ", `t f { 1 a 2 b }|m|g {|3|}|e ..#--. 1,13 ""`},
	{1, "Vj:d<CR>", `m|g {|3|}|e .#--. 1,0 "t|f {|1 a|2 b|}|"`},
	// 文字単位の選択と対象は、一部だけ掛かる範囲を開く。通り越せば、隠した行も対象に入る。
	{1, "vjd", ` {|1 a|2 b|}|m|g {|3|}|e .....#--. 1,0 "t|f"`},
	{1, "vjjd", `|g {|3|}|e .#--. 1,0 "t|f {|1 a|2 b|}|m"`},
	{1, "v$d", `f {|1 a|2 b|}|m|g {|3|}|e #---.#--. 1,0 "t|"`},
	{1, "v$y", `t|f {|1 a|2 b|}|m|g {|3|}|e .#---.#--. 1,0 "t|"`},
	{1, "d/2<CR>", `2 b|}|m|g {|3|}|e ...#--. 1,0 "t|f {|1 a|"`},
	{1, "d2w", `{|1 a|2 b|}|m|g {|3|}|e .....#--. 1,0 "t|f "`},
	{1, "J", `t f {|1 a|2 b|}|m|g {|3|}|e .....#--. 1,1 ""`},
	{1, "yyjp", `t|f {|1 a|2 b|}|t|m|g {|3|}|e .#---..#--. 6,0 "t|"`},
	{1, "yyjP", `t|t|f {|1 a|2 b|}|m|g {|3|}|e ..#---.#--. 2,0 "t|"`},
	{1, "onew<Esc>", `t|new|f {|1 a|2 b|}|m|g {|3|}|e ..#---.#--. 2,2 ""`},
	{1, "A<Del><Esc>", `tf {|1 a|2 b|}|m|g {|3|}|e .....#--. 1,0 ""`},
	{1, "i<Down>x<Esc>", `t|xf {|1 a|2 b|}|m|g {|3|}|e ......#--. 2,0 ""`},
	{1, ":1,2d<CR>", `m|g {|3|}|e .#--. 1,0 "t|f {|1 a|2 b|}|"`},
	{1, ":1,3s/$/Z/<CR>", `tZ|f {Z|1 aZ|2 bZ|}Z|m|g {|3|}|e .#---.#--. 2,0 ""`},
	{1, "dG", ` . 1,0 "t|f {|1 a|2 b|}|m|g {|3|}|e|"`},
	{1, "d3G", `m|g {|3|}|e .#--. 1,0 "t|f {|1 a|2 b|}|"`},
	// 閉じた範囲の直後。
	{6, "dd", `t|f {|1 a|2 b|}|g {|3|}|e .#---#--. 6,0 "m|"`},
	{6, "dk", `t|g {|3|}|e .#--. 2,0 "f {|1 a|2 b|}|m|"`},
	{6, "2dk", `g {|3|}|e #--. 1,0 "t|f {|1 a|2 b|}|m|"`},
	{6, "Vkd", `t|g {|3|}|e .#--. 2,0 "f {|1 a|2 b|}|m|"`},
	{6, "Vky", `t|f {|1 a|2 b|}|m|g {|3|}|e .#---.#--. 2,0 "f {|1 a|2 b|}|m|"`},
	{6, "vkd", `t||g {|3|}|e ..#--. 2,0 "f {|1 a|2 b|}|m"`},
	{6, "dgg", `g {|3|}|e #--. 1,0 "t|f {|1 a|2 b|}|m|"`},
	{6, "Onew<Esc>", `t|f {|1 a|2 b|}|new|m|g {|3|}|e .#---..#--. 6,2 ""`},
	{6, "yykP", `t|m|f {|1 a|2 b|}|m|g {|3|}|e ..#---.#--. 2,0 "m|"`},
	{6, "i<BS><Esc>", `t|f {|1 a|2 b|}m|g {|3|}|e .....#--. 5,0 ""`},
	{6, "i<Up>x<Esc>", `t|f {|1 a|2 b|x}|m|g {|3|}|e ......#--. 5,0 ""`},
	{6, "d?2<CR>", `t|f {|1 a|m|g {|3|}|e ....#--. 4,0 "2 b|}|"`},
	{6, "kx", `t| {|1 a|2 b|}|m|g {|3|}|e ......#--. 2,0 "f"`},
	// ドットリピート。行単位の操作は、繰り返す先の閉じた範囲の全体に働く。
	{1, "dd.", `m|g {|3|}|e .#--. 1,0 "f {|1 a|2 b|}|"`},
	{1, ">j.", "\tt|\tf {|\t1 a|\t2 b|\t}|m|g {|3|}|e ......#--. 2,1 \"\""},
	{1, "V><Esc>j.", "\tt|\tf {|\t1 a|\t2 b|\t}|m|g {|3|}|e ......#--. 2,1 \"\""},
	// 行単位のビジュアルモードの操作は、見えている行の数で繰り返す（Neovim は、残る行から隠した行も数えるので、Vd. は残る行だけを消す）。
	{1, "Vd.", `m|g {|3|}|e .#--. 1,0 "f {|1 a|2 b|}|"`},
	{1, "Vjd.", `e . 1,0 "m|g {|3|}|"`},
	{2, "Vdj.", `t|m|e ... 3,0 "g {|3|}|"`},
	// 行ごとに入力する I と A も同じである。行の数の違う閉じた範囲でも、範囲の全体に入れる。
	{7, "VAx<Esc>kk.", `t|f {x|1 ax|2 bx|}x|m|g {x|3x|}x|e .......... 2,3 ""`},
	{7, "VIx<Esc>kk.", `t|xf {|x1 a|x2 b|x}|m|xg {|x3|x}|e .......... 2,0 ""`},
	{6, "VAx<Esc>k.", `t|f {x|1 ax|2 bx|}x|mx|g {|3|}|e ......#--. 2,3 ""`},
	{6, "VjAx<Esc>kk.", `tx|f {x|1 ax|2 bx|}x|mx|g {x|3x|}x|e .......... 1,1 ""`},
	{6, "vkAx<Esc>jj.", `t|f {x|1 ax|2 bxx|}xx|mxx|g {x|3x|}|e .......... 4,4 ""`}, // 文字単位の選択は、開いて、隠した行も数える
	{6, "VAx<Esc>j3.", `t|f {|1 a|2 b|}|mx|g {xxx|3xxx|}xxx|e .#---..... 7,5 ""`},
	{6, "VAx<Esc>ggj.u", `t|f {|1 a|2 b|}|mx|g {|3|}|e ......#--. 2,2 ""`},
	{1, "xj.", `| {|1 a|2 b|}|m|g {|3|}|e ......#--. 2,0 "f"`},
	{1, "dwj.", `|{|1 a|2 b|}|m|g {|3|}|e ......#--. 2,0 "f "`},
	{1, "rZj.", `Z|Z {|1 a|2 b|}|m|g {|3|}|e ......#--. 2,0 ""`},
	{1, "Ax<Esc>j.", `tx|f {x|1 a|2 b|}|m|g {|3|}|e ......#--. 2,3 ""`},
	{1, "onew<Esc>j.", `t|new|f {|1 a|2 b|}|new|m|g {|3|}|e ..#---..#--. 7,2 ""`},
	{10, "i<BS>x<Esc>6G.", `t|f {|1 a|2 b|}xm|g {|3|}xe ........ 5,1 ""`}, // 入力の途中で、上の閉じた範囲に入る
	{1, "Jj.", `t f {|1 a 2 b|}|m|g {|3|}|e ....#--. 2,3 ""`},
	// マクロの再生は、打ったときと同じく範囲を開く（Neovim は開かないので、記録では 1 行を消した dd が、再生では f の全体を消す）。
	{1, "qaj/2<CR>ddquzMgg@a", `t|f {|1 a|}|m|g {|3|}|e .....#--. 4,0 "2 b|"`},
	{1, "qajlxquzMgg@a", `t|f{|1 a|2 b|}|m|g {|3|}|e ......#--. 2,1 " "`},
	{1, "qaj>quzMgg@a", "t|\tf {|\t1 a|\t2 b|\t}|m|g {|3|}|e ......#--. 2,1 \"\""},
	{1, "qajgUUquzMgg@a", `t|F {|1 A|2 B|}|m|g {|3|}|e .#---.#--. 2,0 ""`},
}

// 閉じた範囲の上、手前、直後での操作の結果を、ドットリピートとマクロの再生を含めて確かめる。
//
// req: FR-468, FR-469
func TestFoldEdit(t *testing.T) {
	h := startFoldRun(t)
	for _, tc := range foldEditTests {
		r := h.foldRun(foldEditCase(tc.line, 0), tc.keys, nil)
		if got := r.String(); got != tc.want {
			t.Errorf("%d 行目で %s:\n got %s\nwant %s", tc.line, tc.keys, got, tc.want)
		}
	}
	// カーソルが行の途中にあるとき。
	for _, tc := range []struct{ keys, want string }{
		{"X", `t|f{|1 a|2 b|}|m|g {|3|}|e ......#--. 2,1 " "`},
		{"sd{", `t|f |1 a|2 b||m|g {|3|}|e ......#--. 2,1 ""`},
		{"sr{(", `t|f (|1 a|2 b|)|m|g {|3|}|e ......#--. 3,0 ""`},
		{"d%", `t|f |m|g {|3|}|e ...#--. 2,1 "{|1 a|2 b|}"`},
		{"da{", `t|f |m|g {|3|}|e ...#--. 2,1 "{|1 a|2 b|}"`},
		{"d}", `t|f  .. 2,1 "{|1 a|2 b|}|m|g {|3|}|e"`},
		{"yy", `t|f {|1 a|2 b|}|m|g {|3|}|e .#---.#--. 2,0 "f {|1 a|2 b|}|"`},
	} {
		r := h.foldRun(foldEditCase(2, 2), tc.keys, nil)
		if got := r.String(); got != tc.want {
			t.Errorf("2 行目の { の上で %s:\n got %s\nwant %s", tc.keys, got, tc.want)
		}
	}
}

// 移動の後に、範囲を開くか、閉じたまま残る行に置くか。カーソルは 1 行目から始める。
// 期待値の見え方とカーソルの行は、2026-12-23 に Neovim 0.12.5 と同じになることを確かめた（行は、Neovim が画面に出す行）。
//
// req: FR-468
func TestFoldOpensOnMove(t *testing.T) {
	h := startFoldRun(t)
	for _, tc := range []struct{ keys, want string }{
		// 開かない移動。
		{"j", ".#---.#--. 2,0"},
		{"jj", ".#---.#--. 6,0"},
		{"4G", ".#---.#--. 2,0"},
		{"G", ".#---.#--. 10,0"},
		{"Gk", ".#---.#--. 7,0"},
		{"Ggg", ".#---.#--. 1,0"},
		{"4zt", ".#---.#--. 2,0"},
		{"<C-d>", ".#---.#--. 10,0"},
		{"jh", ".#---.#--. 2,0"},       // 動けない h
		{"j/zz<CR>", ".#---.#--. 2,0"}, // 見つからない検索
		// 開く移動。
		{"j%", "......#--. 5,0"},
		{"jl", "......#--. 2,1"},
		{"j0", "......#--. 2,0"},
		{"j$", "......#--. 2,2"},
		{"jfx", ".#---.#--. 2,0"}, // 見つからない f
		{"jf{", "......#--. 2,2"},
		{"w", "......#--. 2,0"},
		{"jw", ".#---.#--. 6,0"}, // 閉じた行の w は、範囲を飛ばす
		{"jb", ".#---.#--. 1,0"},
		{"/2<CR>", "......#--. 4,0"},
		{"?3<CR>", ".#---..... 8,0"},
		{"j/a<CR>", "......#--. 3,2"}, // 範囲の中の一致しか無ければ、折り返して入る
		{"j/m<CR>", ".#---.#--. 6,0"},
		{"/2<CR>ggzcG<C-o><C-o>", "......#--. 4,0"},
		{"}", ".#---.#--. 10,0"},
	} {
		r := h.foldRun(foldEditCase(1, 0), tc.keys, nil)
		if got := fmt.Sprintf("%s %d,%d", r.mask, r.cursor.Line+1, r.cursor.Byte); got != tc.want {
			t.Errorf("%s = %s, want %s", tc.keys, got, tc.want)
		}
	}
	// % は、別の行へ移ったときだけ開く。
	for _, tc := range []struct {
		byteOff int
		want    string
	}{
		{1, "#-- 1,3"}, // ( から同じ行の ) へ
		{5, "... 3,0"}, // { から隠れた } へ
	} {
		c := foldCase{lines: []string{"f(a) {", "1", "}"}, folds: []ext.FoldRange{{StartLine: 0, EndLine: 3}}, closed: []int{0}, cursor: buffer.Position{Byte: tc.byteOff}}
		r := h.foldRun(c, "%", nil)
		if got := fmt.Sprintf("%s %d,%d", r.mask, r.cursor.Line+1, r.cursor.Byte); got != tc.want {
			t.Errorf("%d バイト目の %% = %s, want %s", tc.byteOff, got, tc.want)
		}
	}
}

// 閉じた範囲が編集で 1 行に減り、使える範囲が 1 つも無くなった後に、入力で行が増えて範囲が戻るときも、打っている行を隠さない。
//
// req: FR-468
func TestFoldRegrowsWhileTyping(t *testing.T) {
	h := startFoldRun(t)
	c := foldCase{lines: []string{"t", "fg", "1", "e"}, folds: []ext.FoldRange{{StartLine: 1, EndLine: 3}}, closed: []int{0}, cursor: buffer.Position{Line: 1}}
	// :g の cmd の中では範囲の全体に広げないので、隠した行だけを消せる。
	if r := h.foldRun(c, ":g/1/d<CR>", nil); r.text != "t\nfg\ne" || r.mask != "..." {
		t.Fatalf(":g/1/d = %v", r)
	}
	r := h.foldRun(c, ":g/1/d<CR>2G0a<CR>", nil)
	if r.text != "t\nf\ng\ne" || r.mask != "...." || r.cursor != (buffer.Position{Line: 2}) || r.mode != command.ModeInsert {
		t.Errorf("a<CR> の後 = %v %v, want 開いた範囲の 3 行目のインサートモード", r, r.mode)
	}
}
