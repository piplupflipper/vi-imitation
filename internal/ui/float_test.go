package ui

import (
	"slices"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
)

// textFloat は、s をテキストのバッファにした、フォーカスの無いカーソルの近くのポップアップである。
func textFloat(s string) *Float {
	return &Float{View: &Content{Text: buffer.New(s)}}
}

// ポップアップは、カーソルの下（収まらなければ上）に浮かべて描き、フォーカスが無ければ、収まらない行は最後の行に残りの行数を書く。
// 全角文字の半分に掛かる窓の端は、その文字を空白にする。
//
// req: FR-68
func TestGoldenPopup(t *testing.T) {
	b := buffer.New("あいうえおかきくけこ\nline1\nline2\nline3\nline4\nline5\nline6\n")
	theme := testTheme()
	theme[StylePopup] = Attr{Reverse: true}
	theme[StylePopupSelected] = Attr{Underline: true}
	r := &Renderer{Width: 16, Height: 8, Theme: theme}
	seven := buffer.New("1\n2\n3\n4\n5\n6\n7\n")
	golden(t, "popup", renderSteps(r, []step{
		{"下に置く", Frame{Text: b, Cursor: pos(0, 3), Float: textFloat("func f()\n\nlong line\n")}},
		{"下に収まらなければ上に置く", Frame{Text: b, Cursor: pos(5, 2), Float: textFloat("a\nb\nc\nd")}},
		{"行が収まらなければ残りの行数", Frame{Text: b, Cursor: pos(1, 0), Float: textFloat("1\n2\n3\n4\n5\n6\n7")}},
		{"右の端で左へ寄せる", Frame{Text: b, Cursor: pos(2, 4), Float: textFloat("abcdefghij")}},
		{"全角文字の半分に掛かる端", Frame{Text: buffer.New("xyz\nあいうえ\n"), Cursor: pos(0, 1), Float: textFloat("q")}},
		// フォーカスを入れると、端末のカーソルを窓の中に置き、カーソルの行が見えるまでスクロールする。残りの行数は書かない（FR-68）。
		{"フォーカスを入れてスクロールする", Frame{Text: b, Cursor: pos(1, 0), Float: &Float{
			ID: 1, View: &Content{Text: seven, Cursor: pos(5, 0)}, Focused: true,
		}}},
		// 見出しは、枠線が無ければ窓の最初の行に描く。一覧はカーソルの行を選んでいる項目の色で描く。
		{"見出しと一覧", Frame{Text: b, Cursor: pos(0, 0), Float: &Float{
			ID: 2, View: &Content{Text: buffer.New("one\ntwo\n"), Cursor: pos(1, 0)}, Title: "list", CursorLine: true,
		}}},
	}))
}

// 残りの行数は画面に描くが、その行へのクリックを本文にも背後のバッファにも渡さない。
func TestPopupNoteHit(t *testing.T) {
	r := &Renderer{Width: 24, Height: 6}
	fl := textFloat("one\ntwo\nthree\nfour\nfive\nsix")
	fl.Title, fl.Fill = "items", true
	s := r.Render(&Frame{Text: buffer.New(strings.Repeat("background\n", 6)), Float: fl})
	rows := strings.Split(s.Grid.String(), "\n")
	for row, want := range []struct {
		text string
		area HitArea
	}{
		{"items", HitNone},
		{"one", HitFloat},
		{"two", HitFloat},
		{"（残り 4 行）", HitNone},
	} {
		if got := strings.TrimSpace(rows[row]); got != want.text {
			t.Errorf("row %d = %q, want %q", row, got, want.text)
		}
		if got := r.HitTest(row, 1, HitNone); got.Area != want.area {
			t.Errorf("HitTest(%d, 1) = %+v, want area %v", row, got, want.area)
		}
	}
}

// Center なら、カーソルの位置に依らず、バッファの表示領域の縦と横の中央に置く（中央のポップアップ。FR-67 の client が無いとき）。
//
// req: FR-68
func TestPopupCenter(t *testing.T) {
	b := buffer.New("aaaaaaaaaaaaaaaaaaaa\nb\nc\nd\ne\nf\ng\n")
	r := &Renderer{Width: 20, Height: 8, Theme: testTheme()}
	fl := textFloat("xy\nzw")
	fl.Center = true
	s := r.Render(&Frame{Text: b, Cursor: pos(0, 0), Float: fl})
	rows := strings.Split(s.Grid.String(), "\n")
	// 表示領域は 7 行（ステータス行を除き、コマンドラインの行は無い）なので、2 行の窓は 2 行目と 3 行目（0 から数える）。
	// 窓の幅は本文の 2 列と余白の 2 列で 4 列なので、左の端は (20-4)/2 = 8 列目。
	for i, want := range map[int]string{2: " xy ", 3: " zw "} {
		if got := rows[i][8:12]; got != want {
			t.Errorf("行 %d の 8〜11 列 = %q, want %q（画面:\n%s）", i, got, want, s.Grid.String())
		}
	}
	if !strings.HasPrefix(rows[0], "aaaaaaaaaaaaaaaaaaaa") {
		t.Errorf("カーソルの下に出した:\n%s", s.Grid.String())
	}
}

// 中央の窓の中身を折り返して描く（View.Wrap）なら、窓の高さは、窓の幅で折り返した見た目の行の数にし、長い行を端まで描く。
// 画面に収まらなければ、収まるだけの高さにし、カーソルの見た目の行が入るように送る。画面の全体の窓（Fill）も同じく折り返す。
//
// req: FR-501
func TestPopupWrap(t *testing.T) {
	border := Symbols{SymbolPopupBorder: "┌─┐│┘─└│"}
	long := strings.Repeat("0123456789", 2) + "あい"
	for _, tt := range []struct {
		name   string
		text   string
		cursor int // カーソルのバイトの位置
		fill   bool
		height int
		want   []string // 画面の行（右の端の空白を除く）
	}{
		{"枠線", long + "\nend", 0, false, 10, []string{
			"┌────────────┐", "│ 0123456789 │", "│ 0123456789 │", "│ あい       │", "│ end        │", "└────────────┘",
		}},
		{"高さが足りない", long + "\nend", len(long) - 3, false, 6, []string{
			"┌────────────┐", "│ <<<3456789 │", "│ あい       │", "└────────────┘",
		}},
		{"全体", long + "\nend", 0, true, 7, []string{" 012345678901", " 23456789あい", " end", " ~"}},
	} {
		fl := textFloat(tt.text)
		fl.View.Wrap, fl.View.Cursor = true, pos(0, tt.cursor)
		fl.Center, fl.Fill, fl.Focused = true, tt.fill, true
		r := &Renderer{Width: 14, Height: tt.height, Theme: testTheme(), Symbols: border}
		s := r.Render(&Frame{Text: buffer.New(""), Float: fl})
		got := strings.Split(s.Grid.String(), "\n")
		first := slices.IndexFunc(got, func(l string) bool { return strings.TrimRight(l, " ") == tt.want[0] })
		if first < 0 || first+len(tt.want) > len(got) {
			t.Errorf("%s: 窓が無い:\n%s", tt.name, s.Grid.String())
			continue
		}
		for i, want := range tt.want {
			if l := strings.TrimRight(got[first+i], " "); l != want {
				t.Errorf("%s: 行 %d = %q, want %q（画面:\n%s）", tt.name, i, l, want, s.Grid.String())
			}
		}
	}
}

// 案内（Footer）は、枠線があれば下の枠線の右に重ね、無ければ窓の最後の行に描く。収まらなければ右を切る。
func TestPopupFooter(t *testing.T) {
	border := Symbols{SymbolPopupBorder: "┌─┐│┘─└│"}
	for _, tt := range []struct {
		name    string
		symbols Symbols
		fill    bool
		width   int
		want    []string
	}{
		{"枠線", border, false, 16, []string{"┌─t────────────┐", "│ xy           │", "│ zw           │", "└─────────q 閉─┘"}},
		{"枠線なし", nil, false, 16, []string{" t", " xy", " zw", "           q 閉"}},
		{"全体", border, true, 16, []string{" t", " xy", " zw", " ~", " ~", "           q 閉"}},
		{"狭い", border, false, 6, []string{"┌─t──┐", "│ xy │", "│ zw │", "└─q ─┘"}},
	} {
		fl := textFloat("xy\nzw")
		fl.Title, fl.Footer, fl.Center, fl.Wide, fl.Fill, fl.Focused = "t", "q 閉", true, true, tt.fill, true
		height := len(tt.want) + 2
		r := &Renderer{Width: tt.width, Height: height, Theme: testTheme(), Symbols: tt.symbols}
		s := r.Render(&Frame{Text: buffer.New("a\n"), Float: fl})
		got := strings.Split(s.Grid.String(), "\n")
		for i, want := range tt.want {
			if strings.TrimRight(got[i], " ") != want {
				t.Errorf("%s: 行 %d = %q, want %q", tt.name, i, got[i], want)
			}
		}
	}
}

// Fill の窓（部品の client の画面）は、枠線の記号があっても枠線を描かず、見出しを最初の行に描き、
// 中身が短くても表示領域の全体を窓の色で埋める（バッファの行の後ろは、バッファの表示領域と同じく ~ の行）。
func TestPopupFill(t *testing.T) {
	theme := testTheme()
	theme[StylePopup] = Attr{Underline: true}
	r := &Renderer{Width: 12, Height: 6, Theme: theme, Symbols: Symbols{SymbolPopupBorder: "┌─┐│┘─└│"}}
	fl := textFloat("xy\nzw")
	fl.Title, fl.Fill, fl.Focused = "t", true, true
	s := r.Render(&Frame{Float: fl})
	rows := strings.Split(s.Grid.String(), "\n")
	for i, want := range []string{" t", " xy", " zw", " ~"} {
		if got := strings.TrimRight(rows[i], " "); got != want {
			t.Errorf("行 %d = %q, want %q（画面:\n%s）", i, got, want, s.Grid.String())
		}
	}
	if strings.Contains(s.Grid.String(), "┌") {
		t.Errorf("枠線を描いた:\n%s", s.Grid.String())
	}
	for i := range 4 {
		if a := s.Grid.At(i, 11).Attr; !a.Underline {
			t.Errorf("行 %d の右の端が窓の色でない: %+v", i, a)
		}
	}
	if !s.Cursor.Visible || s.Cursor.Row != 1 || s.Cursor.Col != 1 {
		t.Errorf("cursor = %+v, want row 1 col 1", s.Cursor)
	}
}

// 選択の一覧（:registers）は、表示領域の上の端の横の中央に浮かべ、選んでいる項目の行を別の色で描いてカーソルを置く。
// 項目が収まらなければ、選んでいる項目が見えるまでずらす。長い項目は右の端で切る。
//
// req: FR-54
func TestGoldenList(t *testing.T) {
	b := buffer.New("line1\nline2\nline3\nline4\nline5\nline6\n")
	theme := testTheme()
	theme[StylePopup] = Attr{Underline: true}
	theme[StylePopupSelected] = Attr{Reverse: true}
	r := &Renderer{Width: 20, Height: 7, Theme: theme}
	items := []string{" 1  c  abc", " 2  l  あいう（他 2 行）", `"a  c  x`, `"b  c  a very long register text`, `"c  c  last`}
	golden(t, "list", renderSteps(r, []step{
		{"最初の項目", Frame{Text: b, Cursor: pos(0, 0), List: &List{Title: "reg", Items: items[:2]}}},
		{"選んだ項目", Frame{Text: b, Cursor: pos(0, 0), List: &List{Title: "reg", Items: items[:3], Selected: 1}}},
		{"収まらなければずらす", Frame{Text: b, Cursor: pos(0, 0), List: &List{Title: "reg", Items: items, Selected: 4}}},
		{"ポップアップより一覧を出す", Frame{Text: b, Cursor: pos(0, 0), Float: textFloat("hover"), List: &List{Title: "reg", Items: items[:1]}}},
	}))
}

// wrapWords は、空白の位置で折り返す。空白の無い長い単語と日本語の文は幅で切る。行末からはみ出す空白は次の行へ送らない（#155）。
func TestWrapWords(t *testing.T) {
	tests := []struct {
		s     string
		width int
		want  []string
	}{
		{"", 5, []string{""}},
		{"abc def", 7, []string{"abc def"}},
		{"writes to standard output", 14, []string{"writes to ", "standard ", "output"}},
		{"ab cd", 2, []string{"ab", "cd"}},
		{"ab   cd", 3, []string{"ab ", "cd"}},
		{"abcdefgh ij", 3, []string{"abc", "def", "gh ", "ij"}},
		{"a abcdefgh", 4, []string{"a ", "abcd", "efgh"}},
		{"あいうえお", 4, []string{"あい", "うえ", "お"}},
		{"ab\tcd ef", 10, []string{"ab\tcd", "ef"}},
		{"ab\tcd ef", 4, []string{"ab", "cd ", "ef"}},
		{"ab ", 2, []string{"ab"}},
	}
	for _, tt := range tests {
		var got []string
		for _, row := range wrapWords(tt.s, tt.width, 8) {
			got = append(got, tt.s[row.start:row.end])
		}
		if strings.Join(got, "|") != strings.Join(tt.want, "|") {
			t.Errorf("wrapWords(%q, %d) = %q, want %q", tt.s, tt.width, got, tt.want)
		}
	}
}

// 改行を含むメッセージは、コマンドラインの行から上へ広げて描き、画面の半分を超える行は省いたことを書く。
func TestGoldenMessageLines(t *testing.T) {
	b := buffer.New("x\n")
	r := &Renderer{Width: 16, Height: 6, Theme: testTheme()}
	golden(t, "messagelines", renderSteps(r, []step{
		{"2 行", Frame{Text: b, Message: Message{Text: "first\nsecond\n", Level: MessageWarning}}},
		{"画面の半分を超える", Frame{Text: b, Message: Message{Text: strings.Repeat("m\n", 5)}}},
	}))
}

// 選択肢の問いは、問いの文と選択肢を 1 つずつ行に分けて下から上へ広げ、最後の行の選び方の案内の末尾にカーソルを置く。
// 長い行は折り返す。画面の半分を超えても広げ、収まらなければ問いの文を先に減らし、それでも収まらなければ選択肢を減らす。
// コマンドラインモードとメッセージより先に出す（#144）。
func TestGoldenChoice(t *testing.T) {
	b := buffer.New("x\n")
	r := &Renderer{Width: 40, Height: 8, Theme: testTheme()}
	two := []string{"Allow once", "Reject"}
	golden(t, "choice", renderSteps(r, []step{
		{"2 つの選択肢", Frame{Text: b, Choice: &Choice{Title: "エージェントが権限を求めている: Edit main.go", Labels: two}}},
		{"画面の半分を超える", Frame{Text: b, Choice: &Choice{Title: "どれ?", Labels: []string{"a", "b", "c", "d", "e"}}}},
		{"問いの文を減らす", Frame{Text: b, Choice: &Choice{Title: "1\n2\n3\n4\n5", Labels: []string{"a", "b", "c", "d"}}}},
		{"選択肢を減らす", Frame{Text: b, Choice: &Choice{Title: "t", Labels: []string{"a", "b", "c", "d", "e", "f", "g", "h", "i"}, Omitted: 3}}},
		{"ラベルの改行と長いラベル", Frame{Text: b, Choice: &Choice{Title: "t", Labels: []string{"two\nlines", strings.Repeat("long ", 10)}}}},
		{"コマンドラインモードとメッセージより先に出す", Frame{Text: b, Mode: ModeCommandLine, CommandLine: "w", Message: Message{Text: "m"}, Choice: &Choice{Title: "t", Labels: []string{"only"}}}},
		{"選択肢が無い", Frame{Text: b, Choice: &Choice{Title: "t"}}},
		// 続けて届いた問いは、案内の前に何件目かを出し、知らせの行を問いの文の上に出す（#151）。
		{"続けて届いた問いと知らせ", Frame{Text: b, Choice: &Choice{Title: "t", Labels: two, Index: 2, Note: "問い 1 に「Allow once」と答えました"}}},
		{"知らせの行も問いの文と一緒に減らす", Frame{Text: b, Choice: &Choice{Title: "1\n2", Labels: []string{"a", "b", "c", "d"}, Note: "n1\nn2"}}},
	}))
	narrow := &Renderer{Width: 20, Height: 1, Theme: testTheme()}
	golden(t, "choice-narrow", renderSteps(narrow, []step{
		{"案内の行だけ", Frame{Text: b, Choice: &Choice{Title: "t", Labels: two}}},
	}))
}

// HitEnter なら、改行を含むメッセージの下の最後の行に hit-enter の問いを出し、カーソルを問いの末尾に置く。
// 問いの行は画面の半分に数えない。1 行のメッセージには問いを出さない。幅に収まらない問いは右の端で切り、カーソルは最後の列に置く（#135）。
func TestGoldenHitEnter(t *testing.T) {
	b := buffer.New("x\n")
	r := &Renderer{Width: 56, Height: 6, Theme: testTheme()}
	golden(t, "hitenter", renderSteps(r, []step{
		{"2 行", Frame{Text: b, HitEnter: true, Message: Message{Text: "first\nsecond\n", Level: MessageError}}},
		{"画面の半分を超える", Frame{Text: b, HitEnter: true, Message: Message{Text: strings.Repeat("m\n", 5)}}},
		{"1 行には出さない", Frame{Text: b, HitEnter: true, Message: Message{Text: "one\n"}}},
	}))
	narrow := &Renderer{Width: 16, Height: 2, Theme: testTheme()}
	golden(t, "hitenter-narrow", renderSteps(narrow, []step{
		{"幅と高さに収まらない", Frame{Text: b, HitEnter: true, Message: Message{Text: "first\nsecond\n"}}},
	}))
}
