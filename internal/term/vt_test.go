package term

import (
	"bytes"
	"strconv"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// vt は、テストのための小さな端末の模型である。Painter と Terminal が書く制御シーケンス
// （CUP、ED 2、EL 0、ECH、SGR、DECTCEM、DECSCUSR、DECSET と DECRST のいくつか）と文字を解釈し、画面のセルを持つ。
//
// 全角文字の片側を上書きすると、残りの半分を空白にする（xterm と VTE の動き）。
// 行末での折り返しは止めた前提（DECRST 7）で、右端の後に書いた文字は右端のセルを上書きする。
// EL と ECH は、今の属性の背景の色で消す（back color erase）。
//
// tmux を true にすると、tmux の中で動かし、外側の端末が全角文字の片側の上書きで残りの半分を消さない組を写す（#297）。
// 全角文字の片側を上書きすると、残りの半分は、tmux の画面では既定の空白になり、外側の端末には前の文字の半分が残る（stale）。
// 残った半分の列に既定の属性の空白を書くと、tmux は自分の画面と同じなので外側へ送らず、カーソルを進めるだけにする。
// 残った半分は、文字を書くか（既定の空白を除く）、EL か ECH で消すか、ED 2 で消すまで残り、check はそれを誤りにする。
//
// emoji は、本体と幅の違う絵文字の描き方である（#849）。ゼロ値なら、本体の数えた幅で描く。
type vt struct {
	emoji         emojiMode
	w, h          int
	cells         []vtCell
	row, col      int
	attr          ui.Attr
	cursorVisible bool
	shape         int
	// modes は、DECSET で有効にしたモードの番号である。
	modes map[int]bool
	tmux  bool
}

// emojiMode は、端末の模型が絵文字の並びを描く幅の決め方である。
type emojiMode int

const (
	// emojiAsUI は、本体の数えた幅（ui.StringWidth）で描く。
	emojiAsUI emojiMode = iota
	// emojiNarrow は、U+FE0F を無視し、East Asian Width が W でない絵文字を 1 列で描く。
	emojiNarrow
	// emojiWide は、emojiNarrow の幅から、U+FE0F の付いた文字をどれも 2 列に広げ、肌の色の指定と国旗の 2 文字目を前の文字にまとめる。
	// 上書きと消去は、ほかの描き方と同じく、全角文字の片側だけに掛かっても、残りの半分を消す。
	emojiWide
	// emojiTmux35 は、tmux 3.5a の画面の動きである（putTmux）。
	emojiTmux35
	// emojiTmux34 は、tmux 3.4 の画面の動きである。emojiTmux35 と違い、2 列に広げた文字の右の半分の印を、1 列右のセルに付ける。
	emojiTmux34
)

// neutralEmoji は、模型が 1 列で描く、East Asian Width が W でない絵文字である。
const neutralEmoji = "🛡🌡🖥⏭"

type vtCell struct {
	text  string
	cont  bool // 全角文字の右の半分
	attr  ui.Attr
	stale bool // 外側の端末に前の全角文字の半分が残っている（tmux のとき）
	wide  bool // 文字の幅が 2 列である（emojiTmux34 と emojiTmux35 だけが使う）
}

func newVT(w, h int) *vt {
	v := &vt{w: w, h: h, cursorVisible: true, modes: map[int]bool{7: true}}
	v.clear()
	return v
}

func (v *vt) clear() {
	v.cells = make([]vtCell, v.w*v.h)
	for i := range v.cells {
		v.cells[i] = vtCell{text: " ", attr: v.attr}
	}
}

func (v *vt) at(r, c int) *vtCell { return &v.cells[r*v.w+c] }

// write は、端末へ書かれたバイト列を解釈する。
func (v *vt) write(t *testing.T, s string) {
	t.Helper()
	for len(s) > 0 {
		if s[0] == 0x1b {
			n := v.escape(t, s)
			s = s[n:]
			continue
		}
		if s[0] < 0x20 {
			t.Fatalf("知らない制御文字 %q", s[0])
		}
		r, size := utf8.DecodeRuneInString(s)
		v.put(string(r))
		s = s[size:]
	}
}

func (v *vt) put(ch string) {
	w := ui.StringWidth(ch, 8)
	if v.emoji != emojiAsUI {
		if strings.Contains(neutralEmoji, ch) {
			w = 1
		}
		if v.tmuxGrid() {
			v.putTmux(ch, w)
			return
		}
		if v.combineEmoji(ch) {
			return
		}
	}
	if r, _ := utf8.DecodeRuneInString(ch); unicode.In(r, unicode.Mn, unicode.Me) {
		// 結合文字は、直前のセルに足す。
		c := v.col - 1
		if c >= 0 && c < v.w {
			if v.at(v.row, c).cont && c > 0 {
				c--
			}
			v.at(v.row, c).text += ch
		}
		return
	}
	if v.col >= v.w {
		v.col = v.w - 1
	}
	if v.tmux && ch == " " && v.attr == (ui.Attr{}) && v.at(v.row, v.col).stale {
		// tmux の画面では既に既定の空白なので、外側へは送らずにカーソルを進める。
		v.col++
		return
	}
	v.breakWide(v.row, v.col)
	if w == 2 && v.col+1 < v.w {
		v.breakWide(v.row, v.col+1)
	}
	*v.at(v.row, v.col) = vtCell{text: ch, attr: v.attr}
	if w == 2 && v.col+1 < v.w {
		*v.at(v.row, v.col+1) = vtCell{cont: true, attr: v.attr}
	}
	v.col += w
}

// regional は、s が国旗を作る文字（U+1F1E6〜U+1F1FF）の 1 つだけかどうかである。
func regional(s string) bool {
	r, n := utf8.DecodeRuneInString(s)
	return n == len(s) && r >= 0x1f1e6 && r <= 0x1f1ff
}

// skinTone は、s が肌の色の指定（U+1F3FB〜U+1F3FF）で始まるかどうかである。
func skinTone(s string) bool {
	r, _ := utf8.DecodeRuneInString(s)
	return r >= 0x1f3fb && r <= 0x1f3ff
}

// combineEmoji は、emojiWide で、ch を直前のセルの文字にまとめたら true を返す。
// まとめるのは、U+FE0F と、ASCII でない文字の後の肌の色の指定と、国旗を作る文字の 2 つ目である。直前の文字が 1 列なら、2 列に広げる。
func (v *vt) combineEmoji(ch string) bool {
	if v.emoji != emojiWide || v.col == 0 || v.col > v.w {
		return false
	}
	c, width := v.col-1, 1
	if c > 0 && v.at(v.row, c).cont {
		c, width = c-1, 2
	}
	cell := v.at(v.row, c)
	switch {
	case ch == "\ufe0f" && cell.text != "":
	case skinTone(ch) && len(cell.text) > 1:
	case regional(ch) && regional(cell.text):
	default:
		return false
	}
	cell.text += ch
	if width == 1 && c+1 < v.w {
		attr := cell.attr
		v.breakWide(v.row, c+1)
		*v.at(v.row, c+1) = vtCell{cont: true, attr: attr}
		v.col = c + 2
	}
	return true
}

// tmuxGrid は、tmux の画面の動き（putTmux と、文字の片側だけを消す erase）を使うかどうかである。
func (v *vt) tmuxGrid() bool { return v.emoji == emojiTmux34 || v.emoji == emojiTmux35 }

// putTmux は、幅 w の文字 ch を、tmux 3.4 と 3.5a の screen-write.c と同じ動きで書く。
//
// 行末での折り返しを止めたペインでは、tmux は ASCII の文字も 1 文字ずつ screen_write_cell で書く。
//
//   - screen_write_combine: 幅 0 の文字と、ASCII でない文字の後の肌の色の指定と国旗を作る文字を、直前の文字にまとめる。
//     U+FE0F、肌の色の指定、国旗を作る文字は、1 列の文字を 2 列に広げる。tmux 3.4 は、右の半分の印を、1 列右のセルに付ける
//   - screen_write_overwrite: 印のあるセルに書くと、左へ印をたどった先の文字を消す。
//     書く文字か上書きされる文字が 2 列か、上書きされるセルが印のときだけ、右に続く印も消す
func (v *vt) putTmux(ch string, w int) {
	r, _ := utf8.DecodeRuneInString(ch)
	zero := unicode.In(r, unicode.Mn, unicode.Me)
	joins := skinTone(ch) || regional(ch)
	if v.col > 0 && v.col <= v.w && (zero || joins) {
		c, n := v.col-1, 1
		if c > 0 && v.at(v.row, c).cont {
			c, n = c-1, 2
		}
		last := v.at(v.row, c)
		if !last.cont && last.wide == (n == 2) && (zero || len(last.text) > 1) {
			last.text += ch
			if !last.wide && (joins || ch == "\ufe0f") {
				last.wide = true
				v.col++
				pad := c + 1
				if v.emoji == emojiTmux34 {
					pad++
				}
				if pad < v.w {
					*v.at(v.row, pad) = vtCell{cont: true}
				}
			}
			return
		}
	}
	if zero {
		return
	}
	v.col = min(v.col, v.w-w)
	now := *v.at(v.row, v.col)
	blank := vtCell{text: " "}
	if now.cont {
		c := v.col
		for ; c > 0 && v.at(v.row, c).cont; c-- {
			*v.at(v.row, c) = blank
		}
		*v.at(v.row, c) = blank
	}
	if w != 1 || now.wide || now.cont {
		for c := v.col + w; c < v.w && v.at(v.row, c).cont; c++ {
			*v.at(v.row, c) = blank
		}
	}
	*v.at(v.row, v.col) = vtCell{text: ch, attr: v.attr, wide: w == 2}
	if w == 2 {
		*v.at(v.row, v.col+1) = vtCell{cont: true}
	}
	v.col += w
}

// breakWide は、(r, c) のセルを上書きする前に、そこに掛かる全角文字の残りの半分を空白にする。
// tmux のときは、残りの半分を、外側の端末に残った既定の空白にする。
func (v *vt) breakWide(r, c int) {
	broken := func(old vtCell) vtCell {
		if v.tmux {
			return vtCell{text: " ", stale: true}
		}
		return vtCell{text: " ", attr: old.attr}
	}
	cell := v.at(r, c)
	if cell.cont && c > 0 {
		*v.at(r, c-1) = broken(*v.at(r, c-1))
	}
	if !cell.cont && c+1 < v.w && v.at(r, c+1).cont {
		*v.at(r, c+1) = broken(*v.at(r, c+1))
	}
}

// erase は、カーソルの行の、カーソルの列から n 個のセルを、今の属性の背景の色の空白にする（EL と ECH）。
// 消す範囲の両端に掛かる全角文字は、文字ごと消す。カーソルは動かさない。
// tmux の画面では、範囲の外のセルを変えない（grid_clear）。
func (v *vt) erase(n int) {
	c0 := min(v.col, v.w-1)
	c1 := min(c0+n, v.w)
	if !v.tmuxGrid() {
		if v.at(v.row, c0).cont && c0 > 0 {
			c0--
		}
		if c1 < v.w && v.at(v.row, c1).cont {
			c1++
		}
	}
	for c := c0; c < c1; c++ {
		*v.at(v.row, c) = vtCell{text: " ", attr: ui.Attr{Bg: v.attr.Bg}}
	}
}

// escape は、ESC で始まる s の先頭の列を解釈し、そのバイト数を返す。
func (v *vt) escape(t *testing.T, s string) int {
	t.Helper()
	if len(s) < 2 || s[1] != '[' {
		t.Fatalf("知らない列 %q", s[:min(len(s), 8)])
	}
	i := 2
	for i < len(s) && (s[i] >= 0x30 && s[i] <= 0x3f || s[i] == ' ') {
		i++
	}
	if i >= len(s) {
		t.Fatalf("途中で切れた列 %q", s)
	}
	params, final := s[2:i], s[i]
	switch {
	case final == 'H':
		r, c := 1, 1
		if params != "" {
			a, b, _ := strings.Cut(params, ";")
			r, _ = strconv.Atoi(a)
			c, _ = strconv.Atoi(b)
		}
		v.row, v.col = r-1, c-1
	case final == 'J' && params == "2":
		v.clear()
	case final == 'K' && (params == "" || params == "0"):
		v.erase(v.w)
	case final == 'X':
		n := 1
		if params != "" {
			n, _ = strconv.Atoi(params)
		}
		v.erase(max(n, 1))
	case final == 'm':
		v.sgr(t, params)
	case final == 'q' && strings.HasSuffix(params, " "):
		v.shape, _ = strconv.Atoi(strings.TrimSuffix(params, " "))
	case (final == 'h' || final == 'l') && strings.HasPrefix(params, "?"):
		for p := range strings.SplitSeq(params[1:], ";") {
			n, _ := strconv.Atoi(p)
			if n == 25 {
				v.cursorVisible = final == 'h'
			}
			v.modes[n] = final == 'h'
		}
	default:
		t.Fatalf("知らない列 %q", s[:i+1])
	}
	return i + 1
}

func (v *vt) sgr(t *testing.T, params string) {
	t.Helper()
	ps := strings.Split(params, ";")
	u8 := func(s string) uint8 {
		n, err := strconv.ParseUint(s, 10, 8)
		if err != nil {
			t.Fatalf("色の成分 %q: %v", s, err)
		}
		return uint8(n)
	}
	color := func(j *int) ui.Color {
		switch ps[*j+1] {
		case "5":
			n := u8(ps[*j+2])
			*j += 2
			return ui.Indexed(n)
		case "2":
			r, g, b := u8(ps[*j+2]), u8(ps[*j+3]), u8(ps[*j+4])
			*j += 4
			return ui.RGB(r, g, b)
		}
		t.Fatalf("知らない色 %q", params)
		return 0
	}
	for j := 0; j < len(ps); j++ {
		p := ps[j]
		n, _ := strconv.Atoi(p)
		switch {
		case p == "" || p == "0":
			v.attr = ui.Attr{}
		case p == "1":
			v.attr.Bold = true
		case p == "3":
			v.attr.Italic = true
		case p == "4":
			v.attr.Underline = true
		case p == "4:3":
			v.attr.Undercurl = true
		case p == "7":
			v.attr.Reverse = true
		case strings.HasPrefix(p, "58:5:"):
			v.attr.Sp = ui.Indexed(u8(strings.TrimPrefix(p, "58:5:")))
		case strings.HasPrefix(p, "58:2::"):
			c := strings.Split(strings.TrimPrefix(p, "58:2::"), ":")
			if len(c) != 3 {
				t.Fatalf("下線の色 %q", p)
			}
			v.attr.Sp = ui.RGB(u8(c[0]), u8(c[1]), u8(c[2]))
		case n >= 30 && n <= 37:
			v.attr.Fg = ui.Indexed(uint8(n - 30))
		case n >= 90 && n <= 97:
			v.attr.Fg = ui.Indexed(uint8(n - 90 + 8))
		case n >= 40 && n <= 47:
			v.attr.Bg = ui.Indexed(uint8(n - 40))
		case n >= 100 && n <= 107:
			v.attr.Bg = ui.Indexed(uint8(n - 100 + 8))
		case n == 38:
			v.attr.Fg = color(&j)
		case n == 48:
			v.attr.Bg = color(&j)
		default:
			t.Fatalf("知らない SGR %q", params)
		}
	}
}

// check は、模型の画面が s と一致することを確かめる。
func (v *vt) check(t *testing.T, s ui.Screen) {
	t.Helper()
	g := s.Grid
	for r := range g.Height() {
		for c, want := range g.Row(r) {
			got := v.at(r, c)
			if got.stale {
				t.Fatalf("(%d,%d) に前の全角文字の半分が残っている\n模型:\n%s\n格子:\n%s", r, c, v.String(), g.String())
			}
			if want.Width == 0 {
				if !got.cont || got.attr != want.Attr {
					t.Fatalf("(%d,%d) は全角文字の右の半分のはず: 模型 %+v, 格子 %+v\n模型:\n%s\n格子:\n%s", r, c, *got, want, v.String(), g.String())
				}
				continue
			}
			if got.cont || got.text != want.Text || got.attr != want.Attr {
				t.Fatalf("(%d,%d) が違う: 模型 %+v, 格子 %+v\n模型:\n%s\n格子:\n%s", r, c, *got, want, v.String(), g.String())
			}
		}
	}
	if v.cursorVisible != s.Cursor.Visible {
		t.Fatalf("カーソルの表示 = %v, want %v", v.cursorVisible, s.Cursor.Visible)
	}
	if s.Cursor.Visible {
		if v.row != s.Cursor.Row || v.col != s.Cursor.Col {
			t.Fatalf("カーソルの位置 = (%d,%d), want (%d,%d)", v.row, v.col, s.Cursor.Row, s.Cursor.Col)
		}
		if want := decscusr(s.Cursor.Shape); v.shape != want {
			t.Fatalf("カーソルの形 = %d, want %d", v.shape, want)
		}
	}
}

// visible は、行の文字列 s から、空白と、囲みの U+20E3 と、見えない U+FE0F を除いたものを返す。
// tmux 3.4 は、U+FE0F で広げた文字に続く結合文字（1️⃣ の U+20E3 など）を右のセルの空白に付けるので、
// 次の文字がそのセルに入ると、結合文字だけが消える。
func visible(s string) string {
	return strings.NewReplacer(" ", "", "\u20e3", "", "\ufe0f", "").Replace(s)
}

// checkEmoji は、差分を続けて描いた模型の画面が、同じ描き方の新しい模型に s の全体を描いた画面と一致することを確かめる。
// 前の描画の文字が残っていれば、ここで違いが出る。
//
// さらに、空白を除いた行の文字が格子と同じことと、幅の違う文字（ui.Cell.WidthVaries）のほかの文字が、格子と同じ列にあることを確かめる。
// 幅の違う文字の右の 2 列までの空白は、端末がその文字の右の半分を描くか、印を付けることがあるので、空白でなくてもよい。
func (v *vt) checkEmoji(t *testing.T, s ui.Screen) {
	t.Helper()
	full := newVT(v.w, v.h)
	full.emoji, full.tmux = v.emoji, v.tmux
	var p Painter
	var buf bytes.Buffer
	p.Paint(&buf, s)
	full.write(t, buf.String())
	g := s.Grid
	shown := strings.Split(v.String(), "\n")
	for r := range g.Height() {
		row := g.Row(r)
		// emojiWide では、1 列と数えた文字を端末が 2 列で描くと、その文字が次の文字の上書きで消える。ほかの描き方では、どの文字も消えない。
		if got, want := visible(shown[r]), visible(g.RowText(r)); v.emoji != emojiWide && got != want {
			t.Fatalf("%d 行目の文字が違う: 模型 %q, 格子 %q", r, got, want)
		}
		loose := -1 // 幅の違う文字の右の 2 列の終わり
		for c, want := range row {
			got, all := *v.at(r, c), *full.at(r, c)
			if got != all {
				t.Fatalf("(%d,%d) が全体の描き直しと違う: 差分 %+v, 全体 %+v\n差分:\n%s\n全体:\n%s", r, c, got, all, v.String(), full.String())
			}
			if want.WidthVaries() {
				loose = c + 2
				continue
			}
			if want.Width == 0 || want.Text == " " && c <= loose {
				continue
			}
			if next := c + want.Width; next < len(row) && joinsLeft(row[next].Text) && strings.HasPrefix(got.text, want.Text) {
				got.text = want.Text // 端末が、後ろの肌の色の指定か国旗の 1 文字目をこの文字にまとめた
			}
			if got.cont || got.text != want.Text || got.attr != want.Attr {
				t.Fatalf("(%d,%d) が違う: 模型 %+v, 格子 %+v\n模型:\n%s\n格子:\n%s", r, c, got, want, v.String(), g.String())
			}
		}
	}
	if s.Cursor.Visible && (v.row != s.Cursor.Row || v.col != s.Cursor.Col) {
		t.Fatalf("カーソルの位置 = (%d,%d), want (%d,%d)", v.row, v.col, s.Cursor.Row, s.Cursor.Col)
	}
}

func (v *vt) String() string {
	var b strings.Builder
	for r := range v.h {
		for c := range v.w {
			if !v.at(r, c).cont {
				b.WriteString(v.at(r, c).text)
			}
		}
		b.WriteByte('\n')
	}
	return b.String()
}
