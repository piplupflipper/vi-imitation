package ui

import (
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
)

// renderInsertMenu は、width 列 10 行の画面に、行 lines のバッファをカーソル cur のインサートモードで描き、一覧 m を重ねる。
func renderInsertMenu(width int, lines string, cur buffer.Position, m *CompletionMenu) Screen {
	const height = 10
	theme := Theme{}
	for k, v := range completionTheme {
		theme[k] = v
	}
	theme[StylePopupDetail] = Attr{Fg: Indexed(5)}
	r := &Renderer{Width: width, Height: height, Theme: theme}
	return r.Render(&Frame{Text: buffer.New(lines), Mode: ModeInsert, Cursor: cur, InsertCompletion: m})
}

// 一覧は、カーソルの行の下に、置き換える範囲の始まりの文字の列から並べる。下に入らなければ、上と下の取れる行の多い方に置く。
// 1 行には、名前、すぐ後ろの補足（popup.detail）、1 列空けた補足の欄（popup.detail）、1 列空けた種類を並べ、
// 選んでいる項目の左に > を置く（FR-420、FR-423。基本設計 6.3 の 2/2 の「窓の置き場所」）。
//
// req: FR-420
func TestRenderInsertMenu(t *testing.T) {
	m := &CompletionMenu{
		ID: 1, Items: []string{"rand", "rand"}, LabelDetails: []string{"(n)", ""}, Details: []string{"math/rand", "crypto/rand"},
		Kinds: []string{"module", "module"}, Selected: 1, Start: 4, Match: "ran",
	}
	// 10 行の画面の本文は 8 行（ステータス行とコマンドラインを除く）。カーソルは 2 行目の "x = ran" の末尾。
	s := renderInsertMenu(60, "a\nx = ran\nb\n", buffer.Position{Line: 1, Byte: 7}, m)
	got := rowTexts(s, 10)
	// 左の 1 列目は、下の本文（b と ~）のままである。
	if want := "b   rand(n) math/rand   module"; !strings.HasPrefix(got[2], want) {
		t.Errorf("1 行目 = %q, want %q", got[2], want)
	}
	if want := "~  >rand    crypto/rand module"; !strings.HasPrefix(got[3], want) {
		t.Errorf("2 行目 = %q, want %q", got[3], want)
	}
	normal, sel := completionTheme[StylePopup], completionTheme[StylePopupSelected]
	detail := normal.Over(Attr{Fg: Indexed(5)})
	for _, tt := range []struct {
		row, col int
		want     Attr
	}{
		{2, 4, normal.Over(Attr{Bold: true})}, // 打った語に当たる r
		{2, 7, normal},                        // d
		{2, 8, detail},                        // (n)
		{2, 12, detail},                       // math/rand
		{2, 24, normal},                       // module
		{3, 3, sel},                           // > の印
		{3, 12, sel},                          // 選んでいる項目の補足は選んだ色のまま
	} {
		if a := s.Grid.At(tt.row, tt.col).Attr; a != tt.want {
			t.Errorf("(%d, %d) の色 = %+v, want %+v", tt.row, tt.col, a, tt.want)
		}
	}

	// 下に 2 行が入らない（カーソルが本文の最後の行）なら、上に置く。
	text := strings.Repeat("l\n", 7) + "x = ran\n"
	s = renderInsertMenu(60, text, buffer.Position{Line: 7, Byte: 7}, m)
	got = rowTexts(s, 10)
	if !strings.HasPrefix(got[5], "l   rand(n)") || !strings.HasPrefix(got[6], "l  >rand") || got[7] != "x = ran" {
		t.Errorf("上に置いた画面 = %q", got)
	}

	// 狭い画面では、種類の欄、補足の欄の順に省く。
	s = renderInsertMenu(24, "a\nx = ran\n", buffer.Position{Line: 1, Byte: 7}, m)
	if got := s.Grid.RowText(2); strings.Contains(got, "module") || !strings.Contains(got, "math/rand") {
		t.Errorf("種類を省いた行 = %q", got)
	}
	s = renderInsertMenu(16, "a\nx = ran\n", buffer.Position{Line: 1, Byte: 7}, m)
	if got := s.Grid.RowText(2); strings.Contains(got, "math") || !strings.Contains(got, "rand(n)") {
		t.Errorf("補足の欄も省いた行 = %q", got)
	}
}

// 名前の欄に上限（MaxItemWidth）を置くと、長い名前（gopls の rand.Int の引数の形）が 1 つあっても、名前の末尾を … で切って、
// どの行にも補足と種類の欄を出す（100 列）。40 列でも、3 つの rand の import 先を見分けられる（#683 のレビューの裁定要 1）。
//
// req: FR-420
func TestRenderInsertMenuLongName(t *testing.T) {
	long := "(rand io.Reader, max *big.Int) (n *big.Int, err error)"
	m := &CompletionMenu{
		ID: 1, Items: []string{"rand.Int", "rand", "rand", "rand"}, LabelDetails: []string{long, "", "", ""},
		Details: []string{"crypto/rand", "math/rand", "crypto/rand", "math/rand/v2"}, Kinds: []string{"function", "module", "module", "module"},
		Selected: -1, Start: 4, Match: "ran", MaxItemWidth: 40,
	}
	s := renderInsertMenu(100, "a\nx = ran\n", buffer.Position{Line: 1, Byte: 7}, m)
	got := rowTexts(s, 10)
	if !strings.Contains(got[2], "rand.Int(rand io.Reader, max *big.Int) …") || !strings.Contains(got[2], "crypto/rand") || !strings.Contains(got[2], "function") {
		t.Errorf("長い名前の行 = %q", got[2])
	}
	for i, want := range []string{"math/rand", "crypto/rand", "math/rand/v2"} {
		if row := got[3+i]; !strings.Contains(row, want) || !strings.Contains(row, "module") {
			t.Errorf("%d 行目 = %q, want %s と module", 3+i, row, want)
		}
	}
	s = renderInsertMenu(40, "a\nx = ran\n", buffer.Position{Line: 1, Byte: 7}, m)
	got = rowTexts(s, 10)
	for i, want := range []string{"math/rand ", "crypto/rand ", "math/rand/v2 "} {
		if row := got[3+i]; !strings.Contains(row, want) {
			t.Errorf("40 列の %d 行目 = %q, want %q", 3+i, row, want)
		}
	}
	if !strings.Contains(got[2], "…") {
		t.Errorf("40 列の長い名前の行 = %q", got[2])
	}
}

// cellCol は、画面の row 行目で、s で始まるセルの列を返す。無ければ -1 である。
func cellCol(sc Screen, row int, s string) int {
	for c := range sc.Grid.width {
		var b strings.Builder
		for k := c; k < sc.Grid.width && b.Len() < len(s); k++ {
			if cl := sc.Grid.At(row, k); cl.Width > 0 {
				b.WriteString(cl.Text)
			}
		}
		if strings.HasPrefix(b.String(), s) && sc.Grid.At(row, c).Width > 0 {
			return c
		}
	}
	return -1
}

// 一覧の左の端は、置き換える範囲の始まり（CompletionMenu.Start）の文字を描いた画面の列に合わせる。範囲の中か前にインレイヒント
// （inline の仮想テキスト）、隠した範囲（Markdown の強調の記号）、タブ文字があっても、全角文字があっても、横にスクロールしていても、
// その文字の列から並べる（#691。基本設計 6.3 の 2/2 の「窓の置き場所」）。シグネチャの窓の左の端は、カーソルの列のままである。
//
// req: FR-420, FR-428
func TestRenderInsertMenuStartColumn(t *testing.T) {
	for _, tt := range []struct {
		name    string
		line    string
		start   int
		virt    []VirtualText // 1 行目（カーソルの行）の inline の仮想テキスト
		conceal []buffer.Range
		width   int
		want    int // 左の端からの列（横のスクロールの分を引く前）
	}{
		// 範囲の中のインレイヒントは数えない位置（a の列）から並べる。main は ヒントの幅だけ右へずれた。
		{name: "範囲の中のインレイヒント", line: "x @ab%cd", start: 3, virt: []VirtualText{vt(1, 5, VirtualInline, "H: ")}, want: 3},
		// 範囲の始まりの文字の前のインレイヒント（gopls の引数の名前）は、ヒントの後の文字の列。
		{name: "始まりの前のインレイヒント", line: "two(a: 1, str", start: 10, virt: []VirtualText{vt(1, 10, VirtualInline, "b: ")}, want: 13},
		// 範囲の中の隠した文字（**）は数えない。
		{name: "範囲の中の隠した範囲", line: "x @**ab**cd", start: 3, conceal: []buffer.Range{
			{Start: buffer.Position{Line: 1, Byte: 3}, End: buffer.Position{Line: 1, Byte: 5}},
			{Start: buffer.Position{Line: 1, Byte: 7}, End: buffer.Position{Line: 1, Byte: 9}},
		}, want: 3},
		{name: "全角文字", line: "あい @あい", start: len("あい @"), want: 6},
		// タブ文字の幅は、行の中の位置で決まる（x のタブは 7 列、a のタブは 6 列）。
		{name: "範囲の中のタブ文字", line: "x\t@a\tb", start: 3, want: 9},
		{name: "横のスクロールとインレイヒント", line: strings.Repeat("w", 40) + " @ab%cd", start: 42, virt: []VirtualText{vt(1, 44, VirtualInline, "H: ")}, width: 30, want: 42},
	} {
		t.Run(tt.name, func(t *testing.T) {
			b := buffer.New("a\n" + tt.line + "\nb\n")
			width := tt.width
			if width == 0 {
				width = 60
			}
			r := docRenderer(width, 10, "")
			f := &Frame{
				Text: b, Mode: ModeInsert, Cursor: buffer.Position{Line: 1, Byte: len(tt.line)},
				LineLayout:       LineLayout{TabStop: 8, Virtual: NewVirtualTexts(tt.virt, b.LineCount()), Conceal: NewConceals(tt.conceal, b.LineCount())},
				InsertCompletion: docMenu(tt.start, "ab_alpha", "ab_beta"), Signature: fooSig(),
			}
			s := r.Render(f)
			want := tt.want - r.left
			if got := cellCol(s, 2, "ab_alpha"); got != want {
				t.Errorf("一覧の左の端 = %d, want %d（画面 %q）", got, want, rowTexts(s, 10))
			}
			// シグネチャの窓（上の行）は、余白の 1 列を置いてカーソルの列から本文を出す（画面の右の端を越えるなら左へずらす）。
			wantSig := min(s.Cursor.Col, width-len("foo(a int, b string)")-2) + 1
			if got := cellCol(s, 0, "foo(a int"); got != wantSig {
				t.Errorf("シグネチャの窓の本文の列 = %d, want %d（画面 %q）", got, wantSig, rowTexts(s, 10))
			}
		})
	}
}

// カーソルの行を折り返しているときは、一覧をその行の見た目の行のどれにも重ねない。カーソルが見た目の 1 行目、途中の行、最後の行の
// どこにあっても、下に入れば最後の見た目の行の下に、入らなければ最初の見た目の行の上に置く（シグネチャの窓と同じ。#691）。
// 左の端は、置き換える範囲の始まりの文字の、その見た目の行の中の列である。
//
// req: FR-420
func TestRenderInsertMenuWrappedLine(t *testing.T) {
	x20, y20 := strings.Repeat("x", 20), strings.Repeat("y", 20)
	for _, tt := range []struct {
		name     string
		text     string
		cur      buffer.Position
		start    int
		top, col int // 一覧の最初の項目の行と列
		lineRows []int
		virt     []VirtualText
	}{
		{name: "最後の見た目の行", text: "a\n" + x20 + "x@zz\n", cur: buffer.Position{Line: 1, Byte: 24}, start: 22, top: 3, col: 2, lineRows: []int{1, 2}},
		{name: "最初の見た目の行", text: "a\n@zz" + x20 + "xxxxxxxxxx\n", cur: buffer.Position{Line: 1, Byte: 3}, start: 1, top: 3, col: 1, lineRows: []int{1, 2}},
		{name: "途中の見た目の行", text: "a\n" + x20 + "@zz" + y20 + "yyyyyyy\n", cur: buffer.Position{Line: 1, Byte: 23}, start: 21, top: 4, col: 1, lineRows: []int{1, 2, 3}},
		// インレイヒントで折り返した行（gopls の fmt.Printf の引数の名前）。
		{
			name: "インレイヒントで折り返した行", text: "a\n" + x20[:15] + "(str\n", cur: buffer.Position{Line: 1, Byte: 19}, start: 16, top: 3, col: 4,
			lineRows: []int{1, 2}, virt: []VirtualText{vt(1, 16, VirtualInline, "format: ")},
		},
		// 画面の下の端で下に入らなければ、最初の見た目の行の上に置く。
		{name: "下の端で上に置く", text: strings.Repeat("l\n", 6) + x20 + "x@zz\n", cur: buffer.Position{Line: 6, Byte: 24}, start: 22, top: 4, col: 2, lineRows: []int{6, 7}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			b := buffer.New(tt.text)
			r := docRenderer(20, 10, "")
			s := r.Render(&Frame{
				Text: b, Mode: ModeInsert, Cursor: tt.cur, Wrap: true, LineLayout: LineLayout{Virtual: NewVirtualTexts(tt.virt, b.LineCount())},
				InsertCompletion: docMenu(tt.start, "zz_alpha", "zz_beta"),
			})
			got := rowTexts(s, 10)
			if c := cellCol(s, tt.top, "zz_alpha"); c != tt.col {
				t.Errorf("一覧の最初の項目の列 = %d, want %d（画面 %q）", c, tt.col, got)
			}
			if c := cellCol(s, tt.top+1, "zz_beta"); c != tt.col {
				t.Errorf("一覧の 2 つ目の項目の列 = %d, want %d（画面 %q）", c, tt.col, got)
			}
			for _, row := range tt.lineRows {
				if strings.Contains(got[row], "zz_") {
					t.Errorf("一覧がカーソルの行の見た目の %d 行目に重なった（画面 %q）", row, got)
				}
			}
		})
	}
}

// 上にも下にも 1 行しか取れず、候補が 2 つ以上なら出さない。候補が 1 つなら 1 行で出す。
//
// req: FR-420
func TestPlaceInsertMenuSmall(t *testing.T) {
	r := &Renderer{Width: 40, Height: 5}
	m := &CompletionMenu{Items: []string{"a", "b"}}
	if _, ok := r.placeInsertMenu(m, 1, 1, 0, 3); ok {
		t.Error("1 行ずつしか取れないのに出した")
	}
	m.Items = []string{"a"}
	if p, ok := r.placeInsertMenu(m, 1, 1, 0, 3); !ok || p.top != 2 || p.height != 1 {
		t.Errorf("1 つの候補 = %+v, %v", p, ok)
	}
	m.Items = []string{"a", "b", "c", "d"}
	m.MaxHeight = 2
	if p, ok := r.placeInsertMenu(m, 0, 0, 0, 3); !ok || p.top != 1 || p.height != 2 || !p.scrollbar {
		t.Errorf("上限で切った候補 = %+v, %v", p, ok)
	}
}
