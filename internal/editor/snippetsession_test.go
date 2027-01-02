package editor

import (
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/config"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/option"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// startSession は、名前 name で本文 body のスニペット（s1、s2、…の順）を持つ、ファイルの種類 markdown のバッファを、中身 text で開く。
func startSession(t *testing.T, text string, cfg Config, bodies ...string) *harness {
	t.Helper()
	var b strings.Builder
	b.WriteString("{")
	for i, body := range bodies {
		fmt.Fprintf(&b, "\"%d\": { \"prefix\": \"s%d\", \"body\": %q },", i, i+1, body)
	}
	b.WriteString("}")
	dir := writeFiles(t, map[string]string{"s.json": b.String()})
	cfg.Snippets = []config.SnippetSource{{Path: filepath.Join(dir, "s.json"), FileTypes: []string{"markdown"}}}
	return startSnippets(t, "a.md", text, cfg)
}

// expand は、インサートモードで n 番のスニペットの名前を打って確定する。
func (h *harness) expand(n int) {
	h.t.Helper()
	name := fmt.Sprintf("s%d", n)
	h.keys(name)
	h.waitIMenu(name)
	h.keys("<Tab><CR>")
	h.settle()
}

// shown は、本文の、カーソルの位置に | を、選んだ状態の文字列を [ ] で囲んで足したものを返す。
func (h *harness) shown() string {
	h.t.Helper()
	h.settleInsert()
	var out string
	h.e.do(func() {
		bs := h.cur()
		text := bs.buf.Text()
		off := func(p buffer.Position) int {
			n := p.Byte
			for l := range p.Line {
				n += len(bs.buf.Line(l)) + 1
			}
			return n
		}
		c := off(bs.state.Cursor())
		if hl := bs.snippetHighlights(); len(hl) == 1 {
			s, e := off(hl[0].Range.Start), off(hl[0].Range.End)
			if s != c {
				h.t.Errorf("選んだ状態の始まり %d がカーソル %d でない", s, c)
			}
			out = text[:s] + "[" + text[s:e] + "]" + text[e:]
			return
		}
		out = text[:c] + "|" + text[c:]
	})
	return out
}

// sessionStep は、キーを打った後の shown の結果である。
type sessionStep struct{ keys, want string }

func (h *harness) steps(ss ...sessionStep) {
	h.t.Helper()
	for _, s := range ss {
		h.keys(s.keys)
		if got := h.shown(); got != s.want {
			h.t.Fatalf("%s の後 = %q, want %q", s.keys, got, s.want)
		}
	}
}

// 確定すると最初の入力位置へ移り、<Tab> で次の、<S-Tab> で前の入力位置へ移る。既定の文字列は選んだ状態になり、打つと置き換わり、
// 打たずに移ると残る。戻ると、打った文字列を選んだ状態にする。最後の入力位置へ移った後の <Tab> は、元のキーとして働く。
//
// req: FR-494, FR-495
func TestSnippetSession(t *testing.T) {
	h := startSession(t, "\n", Config{}, "[${1:text}](${2:url}) $3.$0")
	h.keys("i")
	h.expand(1)
	h.steps(
		sessionStep{"", "[[text]](url) ."},
		sessionStep{"<S-Tab>", "[[text]](url) ."}, // 前が無い
		sessionStep{"é全", "[é全|](url) ."},
		sessionStep{"<Tab>", "[é全]([url]) ."},
		sessionStep{"<S-Tab>", "[[é全]](url) ."},
		sessionStep{"<Tab><Tab>", "[é全](url) |."},
		sessionStep{"x<S-Tab>", "[é全]([url]) x."},
		sessionStep{"<Tab><Tab>", "[é全](url) x.|"},
		sessionStep{"<Tab>", "[é全](url) x.\t|"},
		sessionStep{"<Esc>u", "|"},
	)
}

// 選んだ状態の文字列は、文字、改行、貼り付け、<BS>、<Del>、<C-w> で消え、カーソルキーと <Esc> では残る。画面では選択の色で描く。
//
// req: FR-494
func TestSnippetSelected(t *testing.T) {
	cfg := Config{KeymapActions: map[string]map[string]string{"insert": {"<C-w>": "insert.delete-prev-word"}}}
	for _, tt := range []struct{ keys, want string }{
		{"x", "(x|)"},
		{"<Space>", "( |)"},
		{"<CR>x", "(\nx|)"},
		{"<BS>x", "(x|)"},
		{"<Del>x", "(x|)"},
		{"<C-w>x", "(x|)"},
		{"<Right>x", "(ax| b)"},
		{"<Right><Left>x", "(x|a b)"},
		{"<Esc>", "|(a b)"},
	} {
		t.Run(tt.keys, func(t *testing.T) {
			h := startSession(t, "\n", cfg, "(${1:a b})")
			h.keys("i")
			h.expand(1)
			h.steps(sessionStep{"", "([a b])"}, sessionStep{tt.keys, tt.want})
		})
	}
	h := startSession(t, "\n", cfg, "(${1:a b})")
	h.keys("i")
	h.expand(1)
	h.steps(sessionStep{"", "([a b])"})
	h.waitScreen("選択の色", func(string) bool {
		c := h.cell("(a b)", 1)
		return c.Text == "a" && c.Attr.Reverse && !h.cell("(a b)", 0).Attr.Reverse
	})
	h.paste("P\nQ")
	h.steps(sessionStep{"", "(P\nQ|)"}, sessionStep{"<Tab>", "(P\nQ)|"})
}

// 最後の入力位置に既定の文字列があれば選んだ状態にするが、移動は終わっているので、<Tab> は元のキーとして文字列を置き換える。
//
// req: FR-494, FR-495
func TestSnippetFinalDefault(t *testing.T) {
	h := startSession(t, "\n", Config{}, "$1(${0:a})")
	h.keys("i")
	h.expand(1)
	h.steps(sessionStep{"x<Tab>", "x([a])"}, sessionStep{"<Tab>", "x(\t|)"}, sessionStep{"<S-Tab>", "x(\t|)"})
}

// 隣り合う入力位置と、入れ子の入力位置。外側を置き換えたら、中の入力位置は飛ばす。
//
// req: FR-495
func TestSnippetAdjacentAndNested(t *testing.T) {
	h := startSession(t, "\n", Config{}, "$2$1$3|", "${1:a ${2:b} c}-$3")
	h.keys("i")
	h.expand(1)
	h.steps(
		sessionStep{"x<Tab>", "|x|"}, // 2 番は 1 番の前
		sessionStep{"y<Tab>", "yx||"},
		sessionStep{"z<S-Tab><S-Tab>", "y[x]z|"},
		sessionStep{"X<Tab>", "[y]Xz|"},
	)
	h = startSession(t, "\n", Config{}, "", "${1:a ${2:b} c}-$3")
	h.keys("i")
	h.expand(2)
	h.steps(sessionStep{"", "[a b c]-"}, sessionStep{"<Tab>", "a [b] c-"}, sessionStep{"B<Tab>", "a B c-|"})
	h.keys("<Esc>o")
	h.expand(2)
	h.steps(sessionStep{"new<Tab>", "a B c-\nnew-|"})
}

// 2 行目以降を確定した行の字下げに合わせ、本文のタブ文字を字下げの設定に合わせる。行の途中で確定しても、後ろの文字は残る。
//
// req: FR-494
func TestSnippetIndent(t *testing.T) {
	spaces := map[string]option.Value{
		option.IndentUseSpaces: option.BoolValue(true), option.IndentWidth: option.IntValue(2), option.IndentAuto: option.BoolValue(true),
	}
	const body = "<p>\n\t$1\n\n</p>"
	h := startSession(t, "    é tail\n", Config{Options: spaces}, body)
	h.keys("$bi")
	h.expand(1)
	h.steps(sessionStep{"", "    é <p>\n      |\n\n    </p>tail"}, sessionStep{"a<CR>b", "    é <p>\n      a\n      b|\n\n    </p>tail"},
		sessionStep{"<Tab>", "    é <p>\n      a\n      b\n\n    </p>|tail"})
	h = startSession(t, "\t\n", Config{}, body)
	h.keys("A")
	h.expand(1)
	h.steps(sessionStep{"", "\t<p>\n\t\t|\n\n\t</p>"})
}

// 移動は、インサートモードを抜けるか、カーソルを本文の外へ動かすと終わる（編集しなくても終わり、戻っても続かない）。
// 本文の中の編集と、本文の中（始まりと終わりの位置ちょうどを含む）でカーソルを動かすだけでは終わらない。
//
// req: FR-495
func TestSnippetSessionEnds(t *testing.T) {
	for _, steps := range [][]sessionStep{
		{{"x<Esc>", "-(|x)()b"}, {"a<Tab>", "-(x\t|)()b"}},
		{{"x<Home>", "|-(x)()b"}, {"<Tab>", "\t|-(x)()b"}},
		{{"x<Home><Right><Right>", "-(|x)()b"}, {"<Tab>", "-(\t|x)()b"}},
		{{"x<Home>", "|-(x)()b"}, {"<S-Tab>", "|-(x)()b"}},
		{{"<End>", "-()()b|"}, {"<Tab>", "-()()b\t|"}},
		{{"<Home>y", "y|-()()b"}, {"<Tab>", "y\t|-()()b"}},
		{{"<Left>", "-|()()b"}, {"<Tab>", "-()(|)b"}},                         // 本文の始まり
		{{"<Right><Right><Right>", "-()()|b"}, {"<S-Tab><Tab>", "-()(|)b"}},   // 本文の終わり。前の入力位置は無い
		{{"<Right><Right><Right><Right>", "-()()b|"}, {"<Tab>", "-()()b\t|"}}, // 終わりの 1 つ後ろ
		{{"<Right>z", "-()z|()b"}, {"<Tab>", "-()z(|)b"}},                     // 本文の中
		{{"<Right><Right>", "-()(|)b"}, {"<Left><Left><Tab>", "-()(|)b"}},     // 入力位置の外を矢印で動いただけ
		{{"x<Left><Left><Left>", "|-(x)()b"}, {"<Right><Tab>", "-\t|(x)()b"}}, // 本文の始まりの 1 つ前
	} {
		h := startSession(t, "-b\n", Config{}, "($1)($2)")
		h.keys("a") // - と b の間
		h.expand(1)
		h.steps(steps...)
	}
}

// スニペットの中で別のスニペットを確定すると、内側の移動が終わった後の <Tab> は、外側の次の入力位置へ移る。
//
// req: FR-495
func TestSnippetNestedSession(t *testing.T) {
	h := startSession(t, "\n", Config{}, "($1;$2)", "{$1:$2}", "**")
	h.keys("i")
	h.expand(1)
	h.expand(2)
	h.steps(
		sessionStep{"", "({|:};)"},
		sessionStep{"a<Tab>b<Tab>", "({a:b}|;)"},
		sessionStep{"<Tab>", "({a:b};|)"},
	)
	h.expand(3)
	h.steps(sessionStep{"<S-Tab>", "([{a:b}];**)"}, sessionStep{"<Tab><Tab>", "({a:b};**)|"}, sessionStep{"<Tab>", "({a:b};**)\t|"})
}

// 入力位置は、拡張機能の編集に合わせてずれる。本文の外の編集では移動を終えず、入力位置のある範囲を書き換える編集では終える
// （本文は変えない）。履歴の上限（maxHistory）を超える数の編集の後でもずれる。
//
// req: FR-495
func TestSnippetExternalEdits(t *testing.T) {
	apply := func(h *harness, ed buffer.Edit) {
		h.t.Helper()
		h.settle()
		h.e.do(func() {
			bs := h.cur()
			if _, err := h.e.applyExternal(bs.bufferState, buffer.Transaction{BaseVersion: bs.buf.Version(), Edits: []buffer.Edit{ed}}); err != nil {
				h.t.Fatal(err)
			}
		})
	}
	pos := func(l, b int) buffer.Position { return buffer.Position{Line: l, Byte: b} }
	h := startSession(t, "top\n\n", Config{}, "(${1:a})\n(${2:b})\n($3)")
	h.keys("ji")
	h.expand(1)
	for range maxHistory + 10 {
		apply(h, buffer.Edit{Text: "n\n"})
	}
	apply(h, buffer.Edit{Range: buffer.Range{End: pos(maxHistory+9, 0)}})
	h.steps(sessionStep{"", "n\ntop\n([a])\n(b)\n()"})
	apply(h, buffer.Edit{Range: buffer.Range{Start: pos(3, 0), End: pos(3, 0)}, Text: "  é"}) // 2 番の行の字下げ
	h.steps(sessionStep{"A<Tab>", "n\ntop\n(A)\n  é([b])\n()"})
	apply(h, buffer.Edit{Range: buffer.Range{Start: pos(3, 6), End: pos(3, 6)}, Text: "B"}) // 選んだ文字列の終わり
	h.steps(sessionStep{"", "n\ntop\n(A)\n  é([bB])\n()"})
	apply(h, buffer.Edit{Range: buffer.Range{Start: pos(2, 0), End: pos(4, 2)}, Text: "x"}) // 3 番を含む範囲を書き換える
	h.steps(sessionStep{"", "n\ntop\n|x"}, sessionStep{"<Tab>", "n\ntop\n\t|x"})
}

// 確定、既定の文字列の置き換え、移動を挟んだ入力は、1 つのアンドゥの単位になる。マクロ、テキストから読み直したマクロ、
// ドットリピートは、問い合わせず、一覧を出さず、同じ本文を作る。
//
// req: FR-426, FR-494, FR-495
func TestSnippetReplay(t *testing.T) {
	const want = "  p <d>\n\t  SU\n  mm\n\t  ab\n  y</d>.\t!"
	h := startSession(t, "  p \n", Config{}, "<d>\n\t${1:sum mary}\n${2:x y}\n\t$4${3:z}\ny</d>$0")
	h.keys("qaA")
	h.expand(1)
	h.steps(
		sessionStep{"SU<Tab>", "  p <d>\n\t  SU\n  [x y]\n\t  z\n  y</d>"},
		sessionStep{"mm<Tab>b<Tab>", "  p <d>\n\t  SU\n  mm\n\t  |b\n  y</d>"},
		sessionStep{"a<S-Tab><S-Tab><Tab><Tab><Tab>.<Tab>!<Esc>q", "  p <d>\n\t  SU\n  mm\n\t  ab\n  y</d>.\t|!"},
	)
	var a command.Register
	h.e.do(func() { a, _ = h.cur().state.Registers().Get('a') })
	h.steps(sessionStep{"u", "  p| "})
	for _, play := range []string{"@a", "A<Esc>u@a", "."} {
		h.keys(play)
		h.settle()
		if got := h.text(); got != want {
			t.Errorf("%s = %q, want %q", play, got, want)
		}
		h.keys("u")
	}
	// レジスターのテキストから読み直しても同じである。
	h.e.do(func() { h.cur().state.Registers().Set('b', command.Register{Text: a.Text}) })
	h.keys("@b")
	h.settle()
	if got := h.text(); got != want {
		t.Errorf("@b = %q, want %q", got, want)
	}
	h.e.do(func() {
		if h.cur().snips != nil || h.e.insertComplete.sent != 0 {
			t.Errorf("再生が移動の状態を作ったか、問い合わせた")
		}
	})
	// 字下げの違う行でも、記録したときの本文をそのまま入れる。
	h.keys("Go<Esc>@a")
	h.settle()
	if got := h.text(); got != want+"\n"+want[len("  p "):] {
		t.Errorf("別の行の @a = %q", got)
	}
}

// 確定した行の末尾の改行の形（CRLF）と、行の途中。CR は、ほかの入力と同じく行の中の 1 文字として残る（基本設計 4.1）。
//
// req: FR-494
func TestSnippetCRLF(t *testing.T) {
	h := startSession(t, "-b\r\ncd\r\n", Config{}, "<$1>\r\n$2")
	h.keys("a")
	h.expand(1)
	h.steps(sessionStep{"x<Tab>y", "-<x>\ny|b\r\ncd\r"})
}

// 候補の無いスニペットや入力位置の無い本文。確定しても移動は始まらず、<Tab> は元のキーとして働く。補完の一覧が出ている間の <Tab> は、
// 入力位置が残っていても候補を選ぶ。選んだ状態の <C-@> は、文字列を消してから候補を出す。
//
// req: FR-495, FR-423
func TestSnippetTabKeys(t *testing.T) {
	h := startSession(t, "\n", Config{}, "plain", "(${1:s})$2")
	h.keys("i")
	h.expand(1)
	h.steps(sessionStep{"<Tab>", "plain\t|"})
	h.expand(2)
	h.keys("s")
	h.waitIMenu("s1,s2")
	h.keys("<Tab>")
	if mi := h.imenu(); mi.selected != 0 || mi.line != "plain\t(s)" {
		t.Fatalf("一覧が出ている間の <Tab>: %+v", mi)
	}
	h.steps(sessionStep{"<C-e><Tab>", "plain\t(s)|"})
	h.keys("<Esc>o")
	h.expand(2)
	h.keys("<C-@>")
	h.waitIMenu("s1,s2")
	h.steps(sessionStep{"<Tab><CR>", "plain\t(s)\n(plain|)"}, sessionStep{"<Tab>", "plain\t(s)\n(plain)|"})
}

// 位置のずらし方を、無作為の編集で確かめる。入力位置に置いた印の文字が、ずらした位置にあり続けることを見る。
//
// req: FR-495
func TestSnippetShiftRandom(t *testing.T) {
	r := rand.New(rand.NewPCG(820, 1)) //nolint:gosec // テストの入力を作るだけで、暗号には使わない
	for range 300 {
		// 印の文字 1〜4 のある本文。印そのものは入力位置の範囲（1 文字）である。
		b := buffer.New("aa\n1 é2\n\n3全4\nzz\n")
		find := func(m string) buffer.Position {
			for l := range b.LineCount() {
				if i := strings.Index(b.Line(l), m); i >= 0 {
					return buffer.Position{Line: l, Byte: i}
				}
			}
			t.Fatalf("印 %s が無い: %q", m, b.Text())
			return buffer.Position{}
		}
		next := func(p buffer.Position) buffer.Position { return buffer.Position{Line: p.Line, Byte: p.Byte + 1} }
		s := &snippetSession{version: b.Version(), start: find("1"), end: next(find("4")), cur: r.IntN(4)}
		for i, m := range []string{"1", "2", "3", "4"} {
			s.stops = append(s.stops, snippetStop{start: find(m), end: next(find(m)), parent: -1, order: i})
		}
		for range 20 {
			// 印を含まない範囲を、文字列で置き換える。
			l := r.IntN(b.LineCount())
			line := b.Line(l)
			from := r.IntN(len(line) + 1)
			to := from
			if n := strings.IndexAny(line[from:], "1234"); n > 0 {
				to = from + r.IntN(n+1)
			}
			text := []string{"", "x", "\n", "y\nzz", "é"}[r.IntN(5)]
			rg := buffer.Range{Start: buffer.Position{Line: l, Byte: from}, End: buffer.Position{Line: l, Byte: to}}
			lost := false // 入力位置の端が、置き換える範囲の内側にある
			for _, st := range s.stops {
				for _, p := range []buffer.Position{st.start, st.end} {
					lost = lost || (rg.Start.Less(p) && p.Less(rg.End))
				}
			}
			ch, err := b.Apply(buffer.Transaction{BaseVersion: b.Version(), Edits: []buffer.Edit{{Range: rg, Text: text}}})
			if err != nil {
				continue // 文字の途中
			}
			s.shift(ch, true)
			if s.lost != lost {
				t.Fatalf("lost = %v, want %v（編集 %v %q）", s.lost, lost, rg, text)
			}
			if lost {
				break
			}
			for i, m := range []string{"1", "2", "3", "4"} {
				if p, st := find(m), s.stops[i]; p.Less(st.start) || st.end.Less(next(p)) {
					t.Fatalf("印 %s は %v、入力位置は %v〜%v（編集 %v %q）\n%q", m, p, st.start, st.end, rg, text, b.Text())
				}
			}
			if s.stops[0].start.Less(s.start) || s.end.Less(s.stops[3].end) {
				t.Fatalf("本文の範囲 %v〜%v が入力位置を含まない", s.start, s.end)
			}
		}
	}
}

// 移るキーは、マクロには入力を区切らない移動のキーの列として残り、<Tab> と選ぶキーは残らない。
//
// req: FR-426, FR-495
func TestSnippetRecord(t *testing.T) {
	h := startSession(t, "\n", Config{}, "(${1:ab})\n$2.")
	h.keys("qai")
	h.expand(1)
	h.keys("x<Tab>y<S-Tab><Esc>q")
	h.settle()
	var keys string
	h.e.do(func() {
		reg, _ := h.cur().state.Registers().Get('a')
		keys = reg.Text
	})
	v := func(s string) string { return "\x80\xfc\x01" + s }
	left, right := v("\x80kl"), v("\x80kr")
	want := "is1" + strings.Repeat(v("\x80kb"), 2) + "(ab)" + v("\r") + "." + strings.Repeat(left, 5) +
		strings.Repeat(v("\x80kD"), 2) + "x" + strings.Repeat(right, 2) + "y" + strings.Repeat(left, 4) + "\x1b"
	if keys != want {
		t.Errorf("記録 = %q, want %q", keys, want)
	}
	if got := h.shown(); got != "|(x)\ny." {
		t.Errorf("本文 = %q", got)
	}
}

// 選んだ状態の色は、ビジュアルモードの選択と同じ名前で付ける。
//
// req: FR-494
func TestSnippetHighlightStyle(t *testing.T) {
	h := startSession(t, "\n", Config{}, "${1:a}")
	h.keys("i")
	h.expand(1)
	h.e.do(func() {
		if hl := h.e.bufferFrame().Highlights; len(hl) != 1 || hl[0].Style != ui.StyleVisual {
			t.Errorf("Highlights = %+v", hl)
		}
	})
	h.keys(editcmd.Esc.String())
	h.settle()
	h.e.do(func() {
		if hl := h.e.bufferFrame().Highlights; len(hl) != 0 {
			t.Errorf("抜けた後の Highlights = %+v", hl)
		}
	})
}
