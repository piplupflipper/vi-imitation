package term

import (
	"bytes"
	"math/rand/v2"
	"regexp"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// lines は、ui.Text を満たす行の列である。
type lines []string

func (l lines) LineCount() int { return max(len(l), 1) }
func (l lines) Line(i int) string {
	if i < len(l) {
		return l[i]
	}
	return ""
}

// paintTheme は、16 色、256 色、24 ビット色、下線の色と飾りのすべてを使うテーマである。
func paintTheme() ui.Theme {
	return ui.Theme{
		ui.StyleKeyword:           {Fg: ui.Indexed(3), Bold: true},
		ui.StyleString:            {Fg: ui.Indexed(13), Italic: true},
		ui.StyleComment:           {Fg: ui.Indexed(244)},
		ui.StyleFunction:          {Fg: ui.RGB(0x12, 0x34, 0x56), Bg: ui.RGB(1, 2, 3)},
		ui.StyleType:              {Bg: ui.Indexed(4)},
		ui.StyleNumber:            {Bg: ui.Indexed(12)},
		ui.StyleConstant:          {Bg: ui.Indexed(200)},
		ui.StyleVisual:            {Reverse: true},
		ui.StyleStatusLine:        {Reverse: true, Bold: true},
		ui.StyleNonText:           {Fg: ui.Indexed(12)},
		ui.StyleSpecialKey:        {Fg: ui.Indexed(12)},
		ui.StyleMessageError:      {Fg: ui.Indexed(15), Bg: ui.Indexed(1)},
		ui.StyleDiagnosticError:   {Undercurl: true, Sp: ui.Indexed(9)},
		ui.StyleDiagnosticWarning: {Underline: true, Sp: ui.RGB(9, 8, 7)},
	}
}

var pieces = []string{"a", "b", "あ", "い", "\t", "é", " ", "🍣", "\x01", "xyz", "日本語"}

var styles = []string{
	ui.StyleKeyword, ui.StyleString, ui.StyleComment, ui.StyleFunction, ui.StyleType, ui.StyleNumber, ui.StyleConstant,
}

// randomFrame は、全角文字、タブ、結合文字、制御文字、色、選択、診断を混ぜた画面の入力を作る。
func randomFrame(rnd *rand.Rand) *ui.Frame {
	n := 1 + rnd.IntN(12)
	ls := make(lines, n)
	// bounds は、各行の文字の境界のバイト位置である。
	bounds := make([][]int, n)
	for i := range ls {
		var b strings.Builder
		bounds[i] = []int{0}
		for range rnd.IntN(16) {
			b.WriteString(pieces[rnd.IntN(len(pieces))])
			bounds[i] = append(bounds[i], b.Len())
		}
		ls[i] = b.String()
	}
	pos := func() buffer.Position {
		l := rnd.IntN(n)
		return buffer.Position{Line: l, Byte: bounds[l][rnd.IntN(len(bounds[l]))]}
	}
	var hs []ui.Highlight
	for range rnd.IntN(6) {
		hs = append(hs, ui.Highlight{Range: buffer.Range{Start: pos(), End: pos()}, Style: styles[rnd.IntN(len(styles))]})
	}
	f := &ui.Frame{
		Text:        ls,
		Name:        []string{"", "a.go", "日本語.txt"}[rnd.IntN(3)],
		Modified:    rnd.IntN(2) == 0,
		Mode:        ui.Mode(rnd.IntN(5)),
		Cursor:      pos(),
		Decorations: ui.NewDecorations(hs, n),
	}
	if f.Mode == ui.ModeVisual || f.Mode == ui.ModeVisualLine {
		f.Selection = ui.Selection{Active: true, Start: pos(), End: f.Cursor, Linewise: f.Mode == ui.ModeVisualLine}
	}
	if f.Mode == ui.ModeCommandLine {
		f.CommandLine = "s/あ/b/"
	}
	switch rnd.IntN(3) {
	case 0:
		f.Message = ui.Message{Text: "E37: 保存していない", Level: ui.MessageError}
	case 1:
		f.OperatorPending = f.Mode == ui.ModeNormal
	}
	if rnd.IntN(2) == 0 {
		f.Diagnostics = []ui.Diagnostic{{Range: buffer.Range{Start: pos(), End: pos()}, Severity: ui.SeverityError}}
	}
	return f
}

// TestPaintMatchesGrid は、続けて描いた画面の差分を端末の模型へ流し、模型の画面が毎回の格子と一致することを確かめる。
// 全角文字の片側だけを上書きしたときの崩れ、属性の切り替えの漏れ、大きさの変化による全体の書き直しを、乱数の画面で揺さぶる。
// 模型は、端末を直接使うときと、tmux の中で動かすとき（全角文字の右の半分を残す組。#297）の 2 つで確かめる。
func TestPaintMatchesGrid(t *testing.T) {
	for _, tmux := range []bool{false, true} {
		t.Run(map[bool]string{false: "direct", true: "tmux"}[tmux], func(t *testing.T) {
			for seed := range uint64(40) {
				rnd := rand.New(rand.NewPCG(seed, 104)) //nolint:gosec // 再現できる無作為な画面の列を作るためで、暗号の用途ではない
				w, h := 20, 8
				r := &ui.Renderer{Width: w, Height: h, Theme: paintTheme()}
				v := newVT(w, h)
				v.tmux = tmux
				var p Painter
				var buf bytes.Buffer
				for step := range 60 {
					if rnd.IntN(15) == 0 {
						w, h = 5+rnd.IntN(30), 3+rnd.IntN(10)
						r.Width, r.Height = w, h
						v = newVT(w, h)
						v.tmux = tmux
					}
					s := r.Render(randomFrame(rnd))
					buf.Reset()
					p.Paint(&buf, s)
					v.write(t, buf.String())
					if t.Failed() {
						return
					}
					func() {
						defer func() {
							if t.Failed() {
								t.Logf("seed %d, step %d", seed, step)
							}
						}()
						v.check(t, s)
					}()
				}
			}
		})
	}
}

// emojiPieces は、端末によって幅の違う絵文字の並びと、その隣に置く文字である。
var emojiPieces = []string{
	"\U0001F6E1\uFE0F", "\u2764\uFE0F", "1\uFE0F\u20E3", "\U0001F321", "\U0001F5A5\uFE0F", "\u23ED", "\u26A1\uFE0E",
	"\U0001F44D\U0001F3FD", "\u270A\U0001F3FD", "\U0001F1EF\U0001F1F5", "\U0001F363",
	"a", "xyz", "`int`", " ", " ", "  ", "あ", "日本", "e\u0301", "\u2764",
	"\uFE0F", "1\uFE0F\u20E3First", "→\U0001F1EF\U0001F1F5", "│\U0001F1EF\U0001F1F5", "é\U0001F3FD",
}

// extraStyle は、1 文字に付いた 2 つ目より後の U+FE0F に一致する。
var extraStyle = regexp.MustCompile(`(\x{FE0F}\x{20E3}?)\x{FE0F}+`)

// TestPaintEmoji は、端末が本体と違う幅で描く絵文字の並びを含む画面を続けて描き、差分だけを書いた画面が、
// 全体を描き直した画面と毎回一致することと、絵文字の後ろの文字の列がずれないことを確かめる（#849）。
// 画面の列は、1 つの部品の置き換え、スクロール、色の付け替え、全体の入れ替えを無作為に混ぜる。
func TestPaintEmoji(t *testing.T) {
	for _, tc := range []struct {
		name string
		mode emojiMode
		tmux bool // 外側の端末に全角文字の右の半分が残る組（#297）
	}{
		{"asUI", emojiAsUI, false},
		{"narrow", emojiNarrow, false},
		{"narrow in tmux", emojiNarrow, true},
		{"wide", emojiWide, false},
		{"wide in tmux", emojiWide, true},
		{"tmux 3.5a", emojiTmux35, false},
		{"tmux 3.4", emojiTmux34, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for seed := range uint64(60) {
				rnd := rand.New(rand.NewPCG(seed, 849)) //nolint:gosec // 再現できる無作為な画面の列を作るためで、暗号の用途ではない
				piece := func() string { return emojiPieces[rnd.IntN(len(emojiPieces))] }
				text := make([][]string, 12)
				refill := func() {
					for i := range text {
						text[i] = make([]string, rnd.IntN(12))
						for j := range text[i] {
							text[i][j] = piece()
						}
					}
				}
				refill()
				const w, h = 24, 8
				r := &ui.Renderer{Width: w, Height: h, Theme: paintTheme()}
				v := newVT(w, h)
				v.emoji, v.tmux = tc.mode, tc.tmux
				var p Painter
				var buf bytes.Buffer
				var hs []ui.Highlight
				top := 0
				for step := range 60 {
					switch rnd.IntN(8) {
					case 0:
						refill()
					case 1:
						top = rnd.IntN(len(text) - h + 3)
					case 2:
						l := rnd.IntN(len(text))
						n := len(strings.Join(text[l], ""))
						hs = []ui.Highlight{{
							Range: buffer.Range{Start: buffer.Position{Line: l}, End: buffer.Position{Line: l, Byte: n}},
							Style: styles[rnd.IntN(len(styles))],
						}}
					default:
						if l := text[rnd.IntN(len(text))]; len(l) > 0 {
							l[rnd.IntN(len(l))] = piece()
						}
					}
					ls := make(lines, len(text))
					for i, l := range text {
						// 1 文字に U+FE0F が 2 つ付く並びは、tmux 3.4 の印がさらに右へずれるので除く。
						ls[i] = extraStyle.ReplaceAllString(strings.Join(l, ""), "$1")
					}
					r.SetScroll(top, 0)
					s := r.Render(&ui.Frame{Text: ls, Cursor: buffer.Position{Line: top}, Decorations: ui.NewDecorations(hs, len(ls))})
					buf.Reset()
					p.Paint(&buf, s)
					v.write(t, buf.String())
					func() {
						defer func() {
							if t.Failed() {
								t.Logf("seed %d, step %d, %q", seed, step, buf.String())
							}
						}()
						v.checkEmoji(t, s)
					}()
				}
			}
		})
	}
}

// TestPaintEmojiTmux34 は、tmux 3.4 の画面で、書き換えた行の文字が消えないことを確かめる（PR #1062）。文字が消えうるのは、次の組である。
//
//   - 1 列と数えた文字のすぐ後ろの半角文字は、ずれた印のある次の列へ続きを書くと消える
//   - 記号のすぐ後ろの国旗は、記号とまとまって印を残し、書き換えた後の行の文字を消す
func TestPaintEmojiTmux34(t *testing.T) {
	flags := []string{"→\U0001F1EF\U0001F1F5 日本 abc", "“\U0001F1EF\U0001F1F5” の設定", "│\U0001F1EF\U0001F1F5 日本│", "é\U0001F1EF\U0001F1F5x", "abcdefghijklmnop"}
	pairs := [][2]string{
		{"", "1\uFE0F\u20E3First step"},
		{"abcdefghij", "(1\uFE0F\u20E3) 開く"},
		{"", "手順1\uFE0F\u20E3: abc"},
		{"", "1\uFE0F\u20E3A 2\uFE0F\u20E3B 3\uFE0F\u20E3C"},
		{"", "\uFE0Fxyz"},
		{"1\uFE0F\u20E3 \U0001F1EF\U0001F1F5", "1\uFE0F\u20E3 \u2764x"},
	}
	for _, from := range flags {
		for _, to := range flags {
			pairs = append(pairs, [2]string{from, to})
		}
	}
	for _, pair := range pairs {
		for _, colored := range []bool{false, true} {
			r := &ui.Renderer{Width: 24, Height: 3, Theme: paintTheme()}
			v := newVT(24, 3)
			v.emoji = emojiTmux34
			var p Painter
			for _, text := range pair {
				f := &ui.Frame{Text: lines{text}}
				if colored {
					hs := []ui.Highlight{{Range: buffer.Range{End: buffer.Position{Byte: len(text)}}, Style: ui.StyleType}}
					f.Decorations = ui.NewDecorations(hs, 1)
				}
				s := r.Render(f)
				var buf bytes.Buffer
				p.Paint(&buf, s)
				v.write(t, buf.String())
				row := strings.SplitN(v.String(), "\n", 2)[0]
				if got, want := visible(row), visible(s.Grid.RowText(0)); got != want {
					t.Errorf("%q（色 %v）: 画面 %q, want %q", pair, colored, got, want)
				}
			}
		}
	}
}

// TestPaintEmojiSequence は、端末によって幅の違う文字の書き方を確かめる（#849）。
func TestPaintEmojiSequence(t *testing.T) {
	cases := []struct {
		name     string
		from, to string
		want     string // 1 行目を書く制御シーケンス
	}{
		// 書き直す並び（絵文字と次の文字）を消してから書き、次の文字の前で、tmux 3.4 の印を消して位置を指定する。
		{"2 列の絵文字", "abcdef", "a\u2764\uFE0Fdef", "\x1b[1;2H\x1b[0m\x1b[3X\u2764\uFE0F\x1b[1;4H\x1b[1Xd"},
		// 1 列と数える文字の次の空白は、文字の後に書かない。端末が文字を 2 列で描くと、右の半分が消えるためである。
		{"1 列と数える文字の次の空白", "abcdef", "1\uFE0F\u20E3 cdef", "\x1b[1;1H\x1b[0m\x1b[3X1\uFE0F\u20E3\x1b[1;3H\x1b[1Xc"},
		// 次の文字が空白でなければ、文字の右の 2 列を消してから書く。
		{"1 列と数える文字の次の文字", "abcdef", "1\uFE0F\u20E3bcdef", "\x1b[1;1H\x1b[0m\x1b[3X1\uFE0F\u20E3\x1b[1;2H\x1b[2Xbc"},
		// 絵文字の次の文字だけが変わっても、絵文字から書き直す。
		{"絵文字の次の文字の変更", "\u2764\uFE0Fxyz", "\u2764\uFE0Fayz", "\x1b[1;1H\x1b[0m\x1b[3X\u2764\uFE0F\x1b[1;3H\x1b[1Xa"},
		// 書き直す並びの後ろがどれも既定の空白なら、行末まで消す。
		{"並びの後ろの空白", "🔧abcdef", "🔧ab", "\x1b[1;5H\x1b[0m\x1b[K"},
		// U+FE0F の無い絵文字の後は、位置だけを指定する。
		{"U+FE0F の無い絵文字", "abcdef", "🔧cdef", "\x1b[1;1H\x1b[0m\x1b[3X🔧\x1b[1;3Hc"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := &ui.Renderer{Width: 12, Height: 3}
			var p Painter
			var buf bytes.Buffer
			p.Paint(&buf, r.Render(&ui.Frame{Text: lines{tc.from}}))
			buf.Reset()
			p.Paint(&buf, r.Render(&ui.Frame{Text: lines{tc.to}}))
			if out := buf.String(); !strings.Contains(out, tc.want+"\x1b[") {
				t.Errorf("Paint = %q, want 1 行目が %q", out, tc.want)
			}
		})
	}
}

// TestMarkLooseVisits は、絵文字で埋まった行の末尾の 1 文字が変わり、書き直しが行の先頭まで広がるときも、
// markLoose が各セルを 1 回だけ調べることを確かめる。広がるたびに行の全体を調べ直すと、手間は行の長さの 2 乗になる。
func TestMarkLooseVisits(t *testing.T) {
	for _, emoji := range []string{"🔧", "❤\uFE0F", "1\uFE0F\u20E3"} {
		const w = 300
		n := (w - 2) / ui.StringWidth(emoji, 8)
		row := func(last string) []ui.Cell {
			r := &ui.Renderer{Width: w, Height: 3}
			return r.Render(&ui.Frame{Text: lines{strings.Repeat(emoji, n) + last}}).Grid.Row(0)
		}
		cur, prev := row("a"), row("b")
		changed := make([]bool, w)
		if !markChanged(changed, cur, prev) {
			t.Fatal("行が変わっていない")
		}
		visits := map[int]int{}
		for _, c := range markLoose(nil, changed, cur, prev) {
			visits[c]++
		}
		for c := range changed {
			want := 0
			if changed[c] {
				want = 1
			}
			if visits[c] != want {
				t.Fatalf("%s: %d 列目を %d 回調べた, want %d", emoji, c, visits[c], want)
			}
		}
		if !changed[0] {
			t.Errorf("%s: 書き直しが行の先頭まで広がらない", emoji)
		}
	}
}

// BenchmarkPaint は、本文の全部の行が違う 2 つの画面を 1 回ずつ描く時間と、出力のバイト数を測る。
func BenchmarkPaint(b *testing.B) {
	for name, texts := range map[string][2]string{
		"ascii": {"func (p *Painter) Paint(buf *bytes.Buffer, s ui.Screen) {", "	for i, line := range strings.Split(text, sep) { return x"},
		"wide":  {"画面の全体を書き直すときの時間を測るための、全角の文字の行である。", "前回に書いた格子を保持し、変わったセルだけを端末へ書き出す処理。"},
		"emoji": {"✅ 完了 ⚠️ 注意 ❤️ 🔧 `int` 🛡️ x", "🌡 温度 1️⃣ 最初 🛡️ `string` ⚠️ 🔧 abc"},
		// 末尾の 1 文字の違いで、行の全体を書き直す。
		"emojiTail": {strings.Repeat("🔧", 58) + "a", strings.Repeat("🔧", 58) + "b"},
	} {
		b.Run(name, func(b *testing.B) {
			r := &ui.Renderer{Width: 120, Height: 40}
			var screens [2]ui.Screen
			for i, s := range texts {
				ls := make(lines, 38)
				for j := range ls {
					ls[j] = s
				}
				screens[i] = r.Render(&ui.Frame{Text: ls})
			}
			var p Painter
			var buf bytes.Buffer
			p.Paint(&buf, screens[1])
			n := 0
			for b.Loop() {
				n = 0
				for _, s := range screens {
					buf.Reset()
					p.Paint(&buf, s)
					n += buf.Len()
				}
			}
			b.ReportMetric(float64(n), "bytes/op")
		})
	}
}

// TestPaintNoChange は、同じ画面をもう一度描くと何も書かないことを確かめる。
func TestPaintNoChange(t *testing.T) {
	r := &ui.Renderer{Width: 20, Height: 5}
	f := &ui.Frame{Text: lines{"hello", "あいう"}}
	var p Painter
	var buf bytes.Buffer
	p.Paint(&buf, r.Render(f))
	buf.Reset()
	p.Paint(&buf, r.Render(f))
	if buf.Len() != 0 {
		t.Errorf("同じ画面で %q を書いた", buf.String())
	}
}

// TestPaintMinimal は、1 文字の変更で、変わったセル（足した文字と、ステータス行の列の番号）と、
// カーソルを置き直す分だけを書くことを確かめる。
func TestPaintMinimal(t *testing.T) {
	r := &ui.Renderer{Width: 20, Height: 5}
	var p Painter
	var buf bytes.Buffer
	p.Paint(&buf, r.Render(&ui.Frame{Text: lines{"hello"}, Mode: ui.ModeInsert, Cursor: buffer.Position{Byte: 5}}))
	buf.Reset()
	// ステータス行の [+] の表示を変えないように Modified を保ったまま、1 文字足す。
	p.Paint(&buf, r.Render(&ui.Frame{Text: lines{"hello!"}, Mode: ui.ModeInsert, Cursor: buffer.Position{Byte: 6}}))
	want := "\x1b[?25l\x1b[1;6H\x1b[0m!\x1b[4;14H\x1b[0;1;7m7\x1b[1;7H\x1b[?25h"
	if got := buf.String(); got != want {
		t.Errorf("Paint = %q, want %q", got, want)
	}
}

// TestPaintAttrSwitches は、同じ属性のセルが続く間は SGR を出し直さないことを確かめる。
func TestPaintAttrSwitches(t *testing.T) {
	r := &ui.Renderer{Width: 30, Height: 3, Theme: paintTheme()}
	hs := []ui.Highlight{
		{Range: buffer.Range{Start: buffer.Position{Byte: 0}, End: buffer.Position{Byte: 6}}, Style: ui.StyleKeyword},
		{Range: buffer.Range{Start: buffer.Position{Byte: 7}, End: buffer.Position{Byte: 13}}, Style: ui.StyleFunction},
	}
	f := &ui.Frame{Text: lines{"return result"}, Decorations: ui.NewDecorations(hs, 1)}
	var p Painter
	var buf bytes.Buffer
	p.Paint(&buf, r.Render(f))
	out := buf.String()
	// 1 行目: keyword と function の 2 回（間の空白は消した画面と同じなので書かない）。ステータス行: statusline の 1 回。
	// コマンドラインの行は空白なので書かない。最初の画面の消去の \x1b[0m を足して 4 回。
	if n := len(regexp.MustCompile(`\x1b\[[0-9;:]*m`).FindAllString(out, -1)); n != 4 {
		t.Errorf("SGR が %d 回（want 4）: %q", n, out)
	}
	if !strings.Contains(out, "\x1b[0;1;33mreturn\x1b[1;8H\x1b[0;38;2;18;52;86;48;2;1;2;3mresult") {
		t.Errorf("1 行目の書き方が違う: %q", out)
	}
}

// TestPaintWideOverwrite は、全角文字の片側だけが変わったときに、端末に残りの半分が崩れて残らないことを確かめる。
// 端末を直接使うときと、tmux の中で動かすとき（#297）の両方の模型で確かめる。
func TestPaintWideOverwrite(t *testing.T) {
	for _, tmux := range []bool{false, true} {
		r := &ui.Renderer{Width: 10, Height: 3}
		v := newVT(10, 3)
		v.tmux = tmux
		var p Painter
		var buf bytes.Buffer
		for _, text := range []string{"あいう", "aいう", "あいう", "xあいう", "あいう", "a\tb", "あいう", "", "あいう", "a い", "あいう", "いう"} {
			s := r.Render(&ui.Frame{Text: lines{text}})
			buf.Reset()
			p.Paint(&buf, s)
			v.write(t, buf.String())
			v.check(t, s)
		}
	}
}

// TestPaintWideClear は、全角文字のあった列を既定の空白にするときの書き方を確かめる（#297）。
// 行末までが既定の空白なら EL で消し、行の途中で前回の全角文字の右の半分の列を含むなら ECH で消す。
// どちらも空白の文字を並べない（tmux が右の半分の列の空白を外側へ送らず、カーソルを進めるだけにするため）。
func TestPaintWideClear(t *testing.T) {
	cases := []struct {
		name     string
		from, to string
		want     string // 1 行目を書く制御シーケンス（前の画面のステータス行の属性を戻す SGR を含む）
	}{
		// select-all の後の D（issue の再現の手順）。
		{"行の全体を消す", "あいうえお", "", "\x1b[1;1H\x1b[0m\x1b[K"},
		{"行の途中から行末まで消す", "abあいう", "ab", "\x1b[1;3H\x1b[0m\x1b[K"},
		// r で全角文字を半角文字に置き換えると、後ろの文字が 1 列ずつ左へ寄り、行末に既定の空白が 1 列残る。
		{"全角文字を半角文字に置き換える", "あいう", "xいう", "\x1b[1;1H\x1b[0mxいう\x1b[K"},
		{"行の途中の全角文字を消す", "あいxyz", "    xyz", "\x1b[1;1H\x1b[0m\x1b[4X"},
		{"全角文字の右の半分だけが空白になる", "あいxyz", "a   xyz", "\x1b[1;1H\x1b[0ma\x1b[3X"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := &ui.Renderer{Width: 12, Height: 3}
			v := newVT(12, 3)
			v.tmux = true
			var p Painter
			var buf bytes.Buffer
			p.Paint(&buf, r.Render(&ui.Frame{Text: lines{tc.from}}))
			v.write(t, buf.String())
			buf.Reset()
			s := r.Render(&ui.Frame{Text: lines{tc.to}})
			p.Paint(&buf, s)
			v.write(t, buf.String())
			v.check(t, s)
			// 1 行目の分の後は、次の行へ移る CUP か、カーソルを置く CUP である。
			if out := buf.String(); !strings.Contains(out, tc.want+"\x1b[") {
				t.Errorf("Paint = %q, want 1 行目が %q", out, tc.want)
			}
		})
	}
}

// TestPaintEraseAttr は、既定でない属性の空白を EL と ECH で消さず、消す前に属性を既定に戻すことを確かめる。
// EL と ECH は今の属性の背景の色で消すので、属性が残っていると、消したセルに背景の色が付く。
func TestPaintEraseAttr(t *testing.T) {
	r := &ui.Renderer{Width: 12, Height: 3, Theme: paintTheme()}
	v := newVT(12, 3)
	v.tmux = true
	var p Painter
	var buf bytes.Buffer
	// colored は、1 行目の n バイトに背景の色を付けた画面の入力である。
	colored := func(text string, n int) *ui.Frame {
		hs := []ui.Highlight{{Range: buffer.Range{End: buffer.Position{Byte: n}}, Style: ui.StyleType}}
		return &ui.Frame{Text: lines{text}, Decorations: ui.NewDecorations(hs, 1)}
	}
	for i, tc := range []struct {
		f    *ui.Frame
		want string // 1 行目を書く制御シーケンスに含まれるもの
	}{
		{colored("あいう", 9), ""},
		// 背景の色の付いた x の後の行末を、属性を戻してから EL で消す。
		{colored("x", 1), "x\x1b[0m\x1b[K"},
		{colored("あいう", 9), ""},
		// 背景の色の付いた a の後の、前回の全角文字の列を、属性を戻してから ECH で消す。
		{colored("a   z", 1), "a\x1b[0m\x1b[3X"},
		// 背景の色の付いた空白は、EL でも ECH でも消さず、空白の文字で書く。
		{colored("あいう", 9), ""},
		{colored("         ", 9), "\x1b[1;1H         "},
	} {
		s := r.Render(tc.f)
		buf.Reset()
		p.Paint(&buf, s)
		v.write(t, buf.String())
		v.check(t, s)
		if !strings.Contains(buf.String(), tc.want) {
			t.Errorf("%d 回目: %q に %q が無い", i, buf.String(), tc.want)
		}
	}
}

// TestPaintMouse は、画面のマウスの報告（ui.Screen.Mouse）が変わったときだけ、報告を求める列と止める列を書き、
// Invalidate の後（端末を戻す列で止めた後）は求め直すことを確かめる（FR-180）。
//
// req: FR-180
func TestPaintMouse(t *testing.T) {
	r := &ui.Renderer{Width: 10, Height: 3}
	f := &ui.Frame{Text: lines{"abc"}}
	var p Painter
	var buf bytes.Buffer
	paint := func(mouse bool) string {
		s := r.Render(f)
		s.Mouse = mouse
		buf.Reset()
		p.Paint(&buf, s)
		return buf.String()
	}
	if o := paint(false); strings.Contains(o, "1002") || strings.Contains(o, "1006") {
		t.Errorf("求めていないのにマウスの列を書いた: %q", o)
	}
	if o := paint(true); !strings.HasPrefix(o, seqMouseOn) {
		t.Errorf("求める列が無い: %q", o)
	}
	if o := paint(true); o != "" {
		t.Errorf("同じ画面で書いた: %q", o)
	}
	p.Invalidate()
	if o := paint(true); !strings.HasPrefix(o, seqMouseOn) {
		t.Errorf("Invalidate の後に求め直さない: %q", o)
	}
	if o := paint(false); o != seqMouseOff {
		t.Errorf("止める列 = %q, want %q", o, seqMouseOff)
	}
	if !strings.Contains(seqLeave, seqMouseOff) {
		t.Errorf("端末を戻す列にマウスの報告を止める列が無い: %q", seqLeave)
	}
}

// TestPaintInvalidate は、Invalidate の後は画面の全体を書き直すことを確かめる。
func TestPaintInvalidate(t *testing.T) {
	r := &ui.Renderer{Width: 10, Height: 3}
	f := &ui.Frame{Text: lines{"abc"}}
	var p Painter
	var buf bytes.Buffer
	p.Paint(&buf, r.Render(f))
	p.Invalidate()
	buf.Reset()
	p.Paint(&buf, r.Render(f))
	v := newVT(10, 3)
	v.write(t, "XXXXXXXXXX") // 端末に別のものが書かれた
	v.write(t, buf.String())
	v.check(t, r.Render(f))
}
