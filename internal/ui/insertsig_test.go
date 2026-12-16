package ui

import (
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
)

// renderSig は、r の画面に、行 lines のバッファをカーソル cur のインサートモードで描き、一覧 m、説明 d、シグネチャ sig を重ねる。
func renderSig(r *Renderer, lines string, cur buffer.Position, m *CompletionMenu, d *CompletionDoc, sig *Signature) Screen {
	return r.Render(&Frame{
		Text: buffer.New(lines), Mode: ModeInsert, Cursor: cur, InsertCompletion: m, InsertCompletionDoc: d, Signature: sig,
	})
}

// fooSig は、foo(a int, b string) の、b を打っているシグネチャである。
func fooSig() *Signature {
	l := "foo(a int, b string)"
	i := strings.Index(l, "b string")
	return &Signature{Label: l, Active: true, ActiveStart: i, ActiveEnd: i + len("b string")}
}

// sigRows は、画面の行のうち、s を含む行の番号を返す。
func sigRows(rows []string, s string) []int {
	var out []int
	for i, r := range rows {
		if strings.Contains(r, s) {
			out = append(out, i)
		}
	}
	return out
}

// 一覧を出していなければ、シグネチャの窓をカーソルの行の上に、窓の左の端をカーソルの列に合わせて置き、上に 1 行も取れなければ下に置く。
// いまの引数に popup.match を重ね、ほかは popup で描く。シグネチャが複数なら番号と数を添える（FR-428）。
//
// req: FR-428
func TestRenderSignatureNoMenu(t *testing.T) {
	r := docRenderer(60, 12, "")
	s := renderSig(r, "a\nb\nfoo(x, \n", buffer.Position{Line: 2, Byte: 7}, nil, nil, fooSig())
	got := rowTexts(s, 12)
	// カーソルは 3 行目の 7 列目。窓は 2 行目の 7 列目から、余白の 1 列を置いて本文を出す。
	if got[1] != "b       foo(a int, b string)" || got[2] != "foo(x," {
		t.Fatalf("上に置いた窓 = %q", got)
	}
	col := strings.Index(got[1], "b string")
	if a := s.Grid.At(1, col).Attr; a != completionTheme[StylePopup].Over(completionTheme[StylePopupMatch]) {
		t.Errorf("いまの引数の色 = %+v", a)
	}
	if a := s.Grid.At(1, col-2).Attr; a != completionTheme[StylePopup] {
		t.Errorf("ほかの部分の色 = %+v", a)
	}
	// カーソルが最初の行なら、下に置く。
	sig := fooSig()
	sig.Count, sig.Index = 3, 1
	s = renderSig(r, "foo(x, \nb\n", buffer.Position{Line: 0, Byte: 7}, nil, nil, sig)
	got = rowTexts(s, 12)
	if got[1] != "b       foo(a int, b string) (2/3)" {
		t.Errorf("下に置いた窓 = %q", got)
	}
	// カーソルの行を折り返しているときは、カーソルのある見た目の行でなく、その行の最初の見た目の行の上に置く。
	long := strings.Repeat("x", 70) + "foo(x, "
	s = r.Render(&Frame{
		Text: buffer.New("a\nb\n" + long + "\n"), Mode: ModeInsert, Cursor: buffer.Position{Line: 2, Byte: len(long)}, Wrap: true,
		Signature: fooSig(),
	})
	got = rowTexts(s, 12)
	if !strings.Contains(got[1], "foo(a int, b string)") || got[2] != strings.Repeat("x", 60) || got[3] != "xxxxxxxxxxfoo(x," {
		t.Errorf("折り返したカーソルの行の上の窓 = %q", got)
	}
	// 枠線があるときは、上に枠線と本文の 3 行が取れなければ下に置く。
	r = docRenderer(60, 12, "┌─┐│┘─└│")
	s = renderSig(r, "a\nfoo(x, \n", buffer.Position{Line: 1, Byte: 7}, nil, nil, fooSig())
	got = rowTexts(s, 12)
	if got[0] != "a" || got[1] != "foo(x," || !strings.Contains(got[3], "│ foo(a int, b string) │") {
		t.Errorf("枠線のある窓 = %q", got)
	}
}

// 一覧を出していれば、シグネチャの窓は一覧と反対の側に置き、一覧と説明の窓とカーソルの行に重ねない。反対の側に 1 行も取れなければ
// 出さない（画面の上端と下端。FR-428。基本設計 6.3 の 2/2 の「窓の置き場所」の場面ごとの表）。
//
// req: FR-428
func TestRenderSignatureWithMenu(t *testing.T) {
	d := &CompletionDoc{ID: 1, Text: "doc text"}
	menu := func() *CompletionMenu { return docMenu(7, "dqfast", "dqslow") }
	// 中ほど: 一覧は下、説明の窓は一覧の右、シグネチャは上。
	r := docRenderer(60, 12, "")
	s := renderSig(r, "a\nb\nfoo(x, dq\n", buffer.Position{Line: 2, Byte: 9}, menu(), d, fooSig())
	got := rowTexts(s, 12)
	if sig, m, doc := sigRows(got, "foo(a int"), sigRows(got, "dqslow"), sigRows(got, "doc text"); len(sig) != 1 || sig[0] != 1 ||
		len(m) != 1 || m[0] != 4 || len(doc) != 1 || doc[0] != 3 {
		t.Fatalf("中ほどの窓 = %q", got)
	}
	if got[2] != "foo(x, dq" {
		t.Errorf("カーソルの行に重ねた: %q", got[2])
	}
	// 上端: 一覧は下で、上に行が無いのでシグネチャは出さない。
	s = renderSig(r, "foo(x, dq\nb\n", buffer.Position{Line: 0, Byte: 9}, menu(), d, fooSig())
	got = rowTexts(s, 12)
	if rows := sigRows(got, "foo(a int"); len(rows) != 0 || len(sigRows(got, "dqslow")) != 1 {
		t.Errorf("上端の窓 = %q", got)
	}
	// 下から 2 行目（本文の 10 行のうち 9 行目）: 一覧は下に入らないので上、シグネチャは下の 1 行、説明の窓は一覧の側（上）。
	text := strings.Repeat("l\n", 8) + "foo(x, dq\nz\n"
	s = renderSig(r, text, buffer.Position{Line: 8, Byte: 9}, menu(), d, fooSig())
	got = rowTexts(s, 12)
	if sig, m, doc := sigRows(got, "foo(a int"), sigRows(got, "dqslow"), sigRows(got, "doc text"); len(sig) != 1 || sig[0] != 9 ||
		len(m) != 1 || m[0] != 7 || len(doc) != 1 || doc[0] != 7 {
		t.Fatalf("下から 2 行目の窓 = %q", got)
	}
	// 下端（本文の最後の行）: 一覧は上で、下に行が無いのでシグネチャは出さない。
	text = strings.Repeat("l\n", 9) + "foo(x, dq\n"
	s = renderSig(r, text, buffer.Position{Line: 9, Byte: 9}, menu(), d, fooSig())
	got = rowTexts(s, 12)
	if rows := sigRows(got, "foo(a int"); len(rows) != 0 || len(sigRows(got, "dqslow")) != 1 || len(sigRows(got, "doc text")) != 1 {
		t.Errorf("下端の窓 = %q", got)
	}
}

// 狭いペインでは、窓の幅を画面の幅に詰め、長いシグネチャを空白の位置で折り返す。全角の文字を半分に切らない。窓は 10 行までで、
// 低いペインでは取れる行で切り、いまの引数の行が入らなければ、その行が見えるように送る（FR-428）。
//
// req: FR-428
func TestRenderSignatureNarrowAndLow(t *testing.T) {
	label := "long(一番目の引数はとても長い名前 int, 二番目の引数もとても長い名前 string, third_argument_with_a_long_name map[string][]int, fourth float64) (結果 string, err error)"
	act := "fourth float64"
	i := strings.Index(label, act)
	sig := &Signature{Label: label, Active: true, ActiveStart: i, ActiveEnd: i + len(act)}
	r := docRenderer(30, 20, "")
	text := strings.Repeat("ああああああああああああああ\n", 14) + "long(\n"
	s := renderSig(r, text, buffer.Position{Line: 14, Byte: 5}, nil, nil, sig)
	got := rowTexts(s, 20)
	rows := []int{}
	for row := range 14 {
		if s.Grid.At(row, 29).Attr == completionTheme[StylePopup] || s.Grid.At(row, 1).Attr == completionTheme[StylePopup] {
			rows = append(rows, row)
		}
	}
	if len(rows) < 5 || len(rows) > sigMaxRows || rows[len(rows)-1] != 13 {
		t.Fatalf("窓の行 = %v\n%s", rows, strings.Join(got, "\n"))
	}
	joined := ""
	for _, row := range rows {
		if w := StringWidth(got[row], 8); w > 30 {
			t.Errorf("%d 行目が画面の幅を超えた: %q", row, got[row])
		}
		for c := range r.Width {
			if cell := s.Grid.At(row, c); cell.Width == 0 && (c == 0 || s.Grid.At(row, c-1).Width != 2) {
				t.Fatalf("(%d, %d) に全角の文字の右半分だけが残った: %q", row, c, got[row])
			}
		}
		joined += strings.TrimSpace(got[row]) + " "
	}
	if !strings.Contains(joined, "long(一番目の引数") || !strings.Contains(joined, "fourth float64)") {
		t.Errorf("折り返した窓 = %q", joined)
	}

	// 低いペイン（本文 3 行）で、カーソルが 2 行目: 上の 1 行だけが取れるので、いまの引数の行を出す。
	r = docRenderer(30, 5, "")
	s = renderSig(r, "a\nlong(\n", buffer.Position{Line: 1, Byte: 5}, nil, nil, sig)
	got = rowTexts(s, 5)
	if !strings.Contains(got[0], "fourth") {
		t.Errorf("低いペインの窓 = %q", got)
	}
	col := strings.Index(got[0], "fourth")
	if a := s.Grid.At(0, col).Attr; a != completionTheme[StylePopup].Over(completionTheme[StylePopupMatch]) {
		t.Errorf("低いペインのいまの引数の色 = %+v", a)
	}
}
