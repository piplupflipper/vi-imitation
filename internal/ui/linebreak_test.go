package ui

import (
	"math/rand/v2"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
)

// lbWrapper は、幅 width、続きの行の記号の列数 sbw で、単語の切れ目で切る wrapper を返す。
func lbWrapper(width, sbw int) wrapper {
	return wrapper{width: width, sbw: sbw, rule: lineRule{wordBreak: true}}
}

// lbRows は、s を w で折り返した見た目の行ごとの本文の文字列を返す（wrapper.span で切り出す）。
func lbRows(w wrapper, s string) []string {
	n := w.rows(0, s)
	out := make([]string, n)
	for k := range n {
		from, to := w.span(0, s, k, k+1)
		out[k] = s[from:to]
	}
	return out
}

// lbPlaced は、lbLayout が置いた 1 文字である。gap は、その文字の前で単語の切れ目で送ったか（fit が隙間を作ったか）である。
type lbPlaced struct {
	gl    glyph
	first wrapPos
	last  wrapPos // 文字の最後のセルの次の位置（place の後の p）
	gap   bool
	from  wrapPos // gap のときの隙間の始まり
}

// lbLayout は、n 行目（テキスト s）を、描画と同じ手順（next、fit、place）で並べた結果を返す。
func lbLayout(w wrapper, n int, s string) []lbPlaced {
	var out []lbPlaced
	p := wrapPos{}
	wk := w.rule.walk(n, s)
	lb := w.breaker(n, s)
	for wk.more() {
		gl := w.next(&wk, p)
		var from wrapPos
		gap := false
		if w.rule.wordBreak {
			from, gap = lb.fit(w, &p, gl, &wk)
		}
		first, _, _ := w.place(&p, gl)
		out = append(out, lbPlaced{gl: gl, first: first, last: p, gap: gap, from: from})
	}
	return out
}

// 隣り合う 2 文字の間を切れ目の候補にするかである（linebreak.go の doc の規則）。
//
// req: FR-385
func TestLineBreakAllow(t *testing.T) {
	tests := []struct {
		pair string // 2 文字
		want bool
	}{
		{"ab", false}, // 欧文の単語の途中
		{"a ", false}, // 空白の前
		{"  ", false}, // 空白の並びの途中
		{" a", true},  // 空白の後
		{"\ta", true}, // タブ文字の後
		{"-a", true},  // breakat の記号の後
		{"/a", true},  //
		{"a-", false}, // 記号の前
		{"--", false}, // 記号が続く
		{"//", false}, //
		{"-(", true},  // ( の後ろでは切らないが、前は切れる
		{" (", true},  //
		{"(a", false}, // 行末に置かない文字の後
		{"a)", false}, //
		{"a.", false}, //
		{"日本", true},  // 和文は文字ごと
		{"語a", true},  // 和文と欧文の境目
		{"a日", true},  //
		{"本。", false}, // 行頭に置かない文字
		{"本、", false}, //
		{"本」", false}, //
		{"「本", false}, // 行末に置かない文字
		{"（本", false}, //
		{"本（", true},  //
		{"」本", true},  //
		{"本ー", false}, // 長音
		{"本っ", false}, // 小書きの仮名
		{"本ッ", false}, //
		{"本々", false}, //
		{"本…", false}, //
		{"本ゝ", false}, // 足した繰り返しの記号
		{"本ヶ", false}, // 足した小書きの仮名
		{"a]", false}, //
		{"[a", false}, //
		{"本“", true},  // 開きの引用符の前は切れる
		{"“本", false}, // 足した開きの引用符
		{"本”", false}, // 足した閉じの引用符
		{"é本", true},  // 幅 1 の欧文の文字と和文
		{"éa", false}, // 幅 1 の欧文の文字どうし（ASCII でなくても単語の途中）
		{"a😀", true},  // 絵文字は幅 2
		{" a", false}, // ノーブレークスペースは単語の文字
	}
	for _, tt := range tests {
		var b lineBreaker
		b.s = tt.pair
		first := nextGlyph(tt.pair, 0, 0, DefaultTabStop)
		second := nextGlyph(tt.pair, first.size, first.width, DefaultTabStop)
		pi := 0
		if got := b.allow(b.char(first), b.char(second), &pi); got != tt.want {
			t.Errorf("%q: allow = %v, want %v", tt.pair, got, tt.want)
		}
	}
}

// 単語の切れ目で折り返した見た目の行である。
//
// 欧文だけの行の期待値は、2026-12-04 に Neovim 0.12.5 を nvim --clean -u NONE --headless で :set columns=20 linebreak にし、
// 文字ごとの screenpos() から組み立てた見た目の行と同じである（"long word" の行を除く。Neovim は、次の見た目の行にも収まらない語も
// 見た目の行の頭へ送るが、本体は送らずに今の位置から文字の切れ目で切る）。和文の行は本体の決め（Neovim は和文を空白まで 1 語にする）である。
//
// req: FR-385
func TestLineBreakRows(t *testing.T) {
	tests := []struct {
		name       string
		width, sbw int
		s          string
		want       []string
	}{
		{
			"語の切れ目", 20, 0, "the quick brown fox jumps over the lazy dog",
			[]string{"the quick brown fox ", "jumps over the lazy ", "dog"},
		},
		{
			"ちょうど収まる語と空白", 20, 0, "abcdefghij abcdefghi abcdefgh",
			[]string{"abcdefghij ", "abcdefghi abcdefgh"},
		},
		{
			"breakat の記号の後", 20, 0, "foo-bar-baz-qux,quux.corge/grault?garply!x",
			[]string{"foo-bar-baz-qux,", "quux.corge/grault?", "garply!x"},
		},
		{
			"URL", 20, 0, "https://example.com/path/to/a/very/long/url/that/does/not/fit",
			[]string{"https://example.com/", "path/to/a/very/long/", "url/that/does/not/", "fit"},
		},
		{"空白が続く", 20, 0, "wordwordw     next word", []string{"wordwordw     next ", "word"}},
		{"空白の前で切らない", 12, 0, "abc def-ghi xyz", []string{"abc def-ghi ", "xyz"}},
		{
			"long word", 20, 0, "abcdefghi abcdefghijklmnopqrstuvwxyz0123 end",
			[]string{"abcdefghi abcdefghij", "klmnopqrstuvwxyz0123", " end"},
		},
		{"語の後ろの空白が収まらなければ語と一緒に送る", 10, 0, "abc defghi jk", []string{"abc ", "defghi jk"}},
		{
			"語の後ろの空白が収まらなければ語と一緒に送る（Neovim と同じ）", 20, 0, "abcdefghijklmno abcd efg",
			[]string{"abcdefghijklmno ", "abcd efg"},
		},
		{"行頭から続く空白と記号の後では切らない", 20, 0, " @ ababcdefghabcdefgh", []string{" @ ababcdefghabcdefg", "h"}},
		{
			"空白まで入れると収まらない語も送る", 33, 0, "longer   ++abcdefghlongerabcabcdefghlonger   ",
			[]string{"longer   ++", "abcdefghlongerabcabcdefghlonger  ", " "},
		},
		{
			"和文は文字ごと", 20, 0, "日本語の文章が続きます。これはテストの行です。and English words mixed here.",
			[]string{"日本語の文章が続きま", "す。これはテストの行", "です。and English ", "words mixed here."},
		},
		{"行頭に置かない文字は前の文字と送る", 10, 0, "あいうえお。かきくけこ", []string{"あいうえ", "お。かきく", "けこ"}},
		{"行末に置かない文字は後の文字と送る", 10, 0, "あいうえ「おかき", []string{"あいうえ", "「おかき"}},
		{"収まれば括弧の中でも切る", 10, 0, "あいう「えお」かき", []string{"あいう「え", "お」かき"}},
		{"和文と欧文の境目", 10, 0, "日本語とEnglishの混在", []string{"日本語と", "Englishの", "混在"}},
		{"続きの行の記号", 10, 2, "aaa bbb ccc ddd e", []string{"aaa bbb ", "ccc ddd ", "e"}},
		{"続きの行に収まらない語は送らない", 10, 2, "a bbbbbbbbb c", []string{"a bbbbbbbb", "b c"}},
		{"幅 1", 1, 0, "ab c", []string{"a", "b", " ", "c"}},
		{"禁則の文字だけの長い並び", 4, 0, "あーーーー", []string{"あー", "ーー", "ー"}},
		// Neovim は和文を 1 語にして "abc " / "日本語の文章が続きま" / … と送る。
		{
			"欧文の後の和文", 20, 0, "abc 日本語の文章が続きます。これはテストの行です。",
			[]string{"abc 日本語の文章が続", "きます。これはテスト", "の行です。"},
		},
		// Neovim は記号の前の空白の後では切らず、"abcdefghijklmnopqr -" / "-bcd" にする。
		{"記号の前の空白の後", 20, 0, "abcdefghijklmnopqr --bcd", []string{"abcdefghijklmnopqr ", "--bcd"}},
	}
	for _, tt := range tests {
		if got := lbRows(lbWrapper(tt.width, tt.sbw), tt.s); !slices.Equal(got, tt.want) {
			t.Errorf("%s: %q, want %q", tt.name, got, tt.want)
		}
	}
}

// 隙間の列は前の文字の列として数える（gj、gk、g$、マウス）。隙間の後ろの文字の列、カーソルの位置、見た目の行の数がそろう。
//
// req: FR-385
func TestLineBreakGapColumns(t *testing.T) {
	w := lbWrapper(10, 0)
	s := "abc defghi jk" // "abc " / "defghi jk"
	for col, want := range map[int]int{0: 0, 3: 3, 4: 3, 9: 3, 10: 4, 15: 9, 19: 12, 30: 12} {
		if got := w.byteAtWB(0, s, col); got != want {
			t.Errorf("byteAt(%d) = %d, want %d", col, got, want)
		}
	}
	if got := w.columnWB(0, s, 4); got != 10 {
		t.Errorf("column(4) = %d, want 10", got)
	}
	if got := w.columnWB(0, s, len(s)); got != 19 {
		t.Errorf("column(行末) = %d, want 19", got)
	}
	if _, c, rows := w.cursorRows(0, s, 4, true); c != (wrapPos{row: 1, x: 0}) || rows != 2 {
		t.Errorf("cursorRows(4) = %v %d", c, rows)
	}
	// 隙間の前が仮想テキストなら、後ろの文字の列として数える（仮想テキストの列と同じ）。
	b := buffer.New(s + "\n")
	w.rule.virt = NewVirtualTexts([]VirtualText{vt(0, 4, VirtualInline, "<")}, b.LineCount())
	// "abc " / "<defghi jk"（"<" の後ろは候補でないので、"<" と "defghi " が 1 つの塊になる）
	if got := lbRows(w, s); !slices.Equal(got, []string{"abc ", "defghi jk"}) {
		t.Fatalf("仮想テキストのある行 = %q", got)
	}
	if got := w.byteAtWB(0, s, 8); got != 3 {
		t.Errorf("隙間の byteAt = %d, want 3", got)
	}
	if got := w.byteAtWB(0, s, 10); got != 4 {
		t.Errorf("仮想テキストの列の byteAt = %d, want 4", got)
	}
	w.rule.virt = NewVirtualTexts([]VirtualText{vt(0, 4, VirtualInline, "■ ")}, b.LineCount())
	// "abc ■ " / "defghi jk"（隙間の前は仮想テキストの空白）
	if got := lbRows(w, s); !slices.Equal(got, []string{"abc ", "defghi jk"}) {
		t.Fatalf("仮想テキストのある行 = %q", got)
	}
	if got := w.byteAtWB(0, s, 7); got != 4 {
		t.Errorf("仮想テキストの後の隙間の byteAt = %d, want 4", got)
	}
}

// 和文の文字どうしの間の切れ目の候補を求める差し込み口（phraseBreaker）に返した位置でだけ、和文の文字の間で切る。
// 欧文の単語の切れ目と禁則は、差し込み口によらず効く。
//
// req: FR-385
func TestLineBreakPhrase(t *testing.T) {
	s := "今日は天気です。abc def"
	w := lbWrapper(10, 0)
	// 「今日は」「天気です。」の文節の切れ目だけを返す。
	phraseSource = fakePhrase{len("今日は")}
	got := lbRows(w, s)
	phraseSource = nil
	if !slices.Equal(got, []string{"今日は", "天気です。", "abc def"}) {
		t.Errorf("文節で切る = %q", got)
	}
	if got := lbRows(w, s); !slices.Equal(got, []string{"今日は天気", "です。abc ", "def"}) {
		t.Errorf("文字で切る = %q", got)
	}
}

// fakePhrase は、決めた位置だけを返す phraseBreaker である。
type fakePhrase []int

func (f fakePhrase) breaks(int, string) []int { return f }

// lbPieces は、無作為な行を作る部品である。欧文の単語、空白、breakat の記号、括弧、和文、禁則の文字、絵文字、ASCII でない幅 1 の文字、タブ文字を含む。
var lbPieces = []string{
	"a", "b", "xyz", "Z", "0", "é", " ", " ", "  ", "-", ".", "/", ",", "(", ")", "[", "]",
	"日", "本", "語", "あ", "い", "カ", "。", "、", "「", "」", "（", "）", "ー", "っ", "…", "😀", "\t",
}

// lbRandomLine は、r で lbPieces を n 個つないだ行を返す。tab が偽なら、タブ文字を使わない。
func lbRandomLine(r *rand.Rand, n int, tab bool) string {
	var b strings.Builder
	for range n {
		p := lbPieces[r.IntN(len(lbPieces))]
		if p == "\t" && !tab {
			p = " "
		}
		b.WriteString(p)
	}
	return b.String()
}

// 無作為な行と幅で、単語の切れ目で折り返した見た目の行の性質を調べる。
//
//   - どの文字も見た目の行の右の端を越えない（幅 1 の見た目の行の全角文字を除く）。見た目の行の番号は文字の順に増える
//   - 隙間を作った切れ目は、切れ目の候補である
//   - 行頭に置かない文字を見た目の行の頭に、行末に置かない文字を見た目の行の末に置くのは、その文字を含む塊（候補から候補まで）が
//     続きの見た目の行の幅より長く、文字の切れ目で切ったときだけである
//   - どの文字の位置でも、column と cursorRows と byteAt と rows がそろう。隙間の列は前の文字を返す。span は描く文字を含む
//
// req: FR-385
func TestLineBreakProperties(t *testing.T) {
	r := rand.New(rand.NewPCG(524, 1)) //nolint:gosec // テストの入力を作るだけで、暗号には使わない
	for iter := range 3000 {
		s := lbRandomLine(r, r.IntN(60), iter%3 == 0)
		width := 1 + r.IntN(24)
		if iter%10 == 0 {
			width = 41 + r.IntN(40)
		}
		sbw := 0
		if width >= 4 && iter%4 == 1 {
			sbw = 1 + r.IntN(width-3)
		}
		w := lbWrapper(width, sbw)
		w.rule.tabStop = 1 + r.IntN(8)
		checkLineBreak(t, w, s)
	}
}

// 仮想テキストと隠した範囲のある行でも、同じ性質を調べる（隠した後の見た目と、仮想テキストの文字で数える）。
//
// req: FR-385
func TestLineBreakPropertiesDecorated(t *testing.T) {
	r := rand.New(rand.NewPCG(524, 2)) //nolint:gosec // テストの入力を作るだけで、暗号には使わない
	for range 2000 {
		s := lbRandomLine(r, 1+r.IntN(50), false)
		b := buffer.New(s + "\n")
		bounds := charStarts(s)
		var vts []VirtualText
		for range r.IntN(4) {
			text := []string{"󰌹 ", "<>", "■", " "}[r.IntN(4)]
			vts = append(vts, vt(0, bounds[r.IntN(len(bounds))], VirtualInline, text))
		}
		var rs []buffer.Range
		for range r.IntN(3) {
			a := bounds[r.IntN(len(bounds))]
			e := bounds[r.IntN(len(bounds))]
			if a > e {
				a, e = e, a
			}
			rs = append(rs, crng(0, a, e))
		}
		w := lbWrapper(2+r.IntN(20), 0)
		w.rule.virt = NewVirtualTexts(vts, b.LineCount())
		w.rule.conceal = NewConceals(rs, b.LineCount())
		checkLineBreak(t, w, s)
	}
}

// charStarts は、s の文字の始まりのバイトと、行の長さを返す。
func charStarts(s string) []int {
	var out []int
	for i := range s {
		out = append(out, i)
	}
	return append(out, len(s))
}

// checkLineBreak は、TestLineBreakProperties の性質を、w で s を並べて調べる。
func checkLineBreak(t *testing.T, w wrapper, s string) {
	t.Helper()
	placed := lbLayout(w, 0, s)
	cont := w.width - w.sbw
	lb := w.breaker(0, s)
	chars := make([]breakChar, len(placed))
	for i, pl := range placed {
		chars[i] = lb.char(pl.gl)
	}
	// 塊の始まり（i の文字の前が候補か）を、置き方によらずに決める。
	starts := make([]bool, len(placed))
	pi := 0
	seen := false
	for i := 1; i < len(placed); i++ {
		if c := chars[i-1].cls; c == breakWord || c == breakWide {
			seen = true
		}
		starts[i] = seen && lb.allow(chars[i-1], chars[i], &pi)
	}
	chunkWidth := func(i int) int {
		a, e := i, i+1
		for a > 0 && !starts[a] {
			a--
		}
		for e < len(placed) && !starts[e] {
			e++
		}
		n := 0
		for _, pl := range placed[a:e] {
			if chars[i].r == '\t' || pl.gl.kind == glyphTab || pl.gl.kind == glyphWhitespace {
				// タブ文字の幅は置く列で変わり、fit は送る前の列で数える（linebreak.go の fit の doc）。調べない。
				return -1
			}
			n += pl.gl.width
		}
		return n
	}
	for i, pl := range placed {
		fail := func(format string, args ...any) {
			t.Helper()
			t.Errorf("width=%d sbw=%d tab=%d %q の %d 文字目 %q: "+format,
				append([]any{w.width, w.sbw, w.rule.tabStop, s, i, s[pl.gl.off : pl.gl.off+pl.gl.size]}, args...)...)
		}
		if pl.gl.kind == glyphText && w.width > 1 && pl.first.x+pl.gl.width > w.width {
			fail("右の端を越える %v", pl.first)
		}
		if i == 0 {
			continue
		}
		prev := placed[i-1]
		if pl.first.row < prev.first.row {
			fail("見た目の行が戻る")
		}
		if pl.gap && !starts[i] {
			fail("候補でない位置で送った")
		}
		if pl.first.row == prev.last.row || pl.first.row == prev.first.row {
			continue
		}
		// i の文字が見た目の行の頭にある。
		bad := chars[i].cls == breakSpace || noBreakBefore(chars[i].r) || noBreakAfter(chars[i-1].r)
		if cw := chunkWidth(i); bad && (pl.gap || cw >= 0 && cw <= cont) {
			fail("禁則か空白を見た目の行の頭に置いた（塊の幅 %d）", chunkWidth(i))
		}
	}
	// どの文字の位置でも、数え方がそろう。
	rows := w.rows(0, s)
	if _, _, r2 := w.cursorRows(0, s, len(s), true); r2 != rows {
		t.Errorf("%q: rows = %d, cursorRows = %d", s, rows, r2)
	}
	lastBody := -1
	for i, pl := range placed {
		if pl.gl.virt != 0 {
			continue
		}
		b := pl.gl.off
		col := w.columnWB(0, s, b)
		at, c := w.cursorAt(0, s, b, true)
		if at != b || w.vcol(c) != col {
			t.Errorf("%q の %d: column = %d, cursor = %d %v", s, b, col, at, c)
		}
		if pl.gl.kind != glyphTab && pl.first != c && placed[max(i-1, 0)].gl.virt == 0 {
			t.Errorf("%q の %d: 置いた位置 %v、カーソル %v", s, b, pl.first, c)
		}
		// 幅 1 の見た目の行の全角文字は、右の端からはみ出して置くので、その文字と後ろの文字は列から文字へ戻せない
		// （単語の切れ目で切らないときも同じ。wrapper.place）。幅 1 では調べない。
		if got := w.byteAtWB(0, s, col); got != b && w.width > 1 {
			t.Errorf("width=%d %q: byteAt(column(%d) = %d) = %d", w.width, s, b, col, got)
		}
		if pl.gap && lastBody >= 0 && placed[i-1].gl.virt == 0 {
			for x := pl.from.x; x < w.width; x++ {
				if got := w.byteAtWB(0, s, pl.from.row*w.width+x); got != lastBody {
					t.Errorf("%q: 隙間 %d,%d の byteAt = %d, want %d", s, pl.from.row, x, got, lastBody)
				}
			}
		}
		k := pl.first.row
		if from, to := w.span(0, s, k, k+1); b < from || b >= to {
			t.Errorf("%q: span(%d) = [%d, %d) が %d を含まない", s, k, from, to, b)
		}
		lastBody = b
	}
}

// 描いた画面が、単語の切れ目で折り返した位置と合う。見た目の行をつなぐと元の行に戻り、カーソルは画面のその文字の上に出る。
// 空白は記号（·）で描き、隙間（描かない列）と分ける。
//
// req: FR-385
func TestLineBreakRender(t *testing.T) {
	r := rand.New(rand.NewPCG(524, 3)) //nolint:gosec // テストの入力を作るだけで、暗号には使わない
	for iter := range 400 {
		s := lbRandomLine(r, 1+r.IntN(80), false)
		width := 2 + r.IntN(30)
		rd := newRenderer(width, 2)
		rd.Symbols = Symbols{SymbolWhitespaceSpace: "·", SymbolWhitespaceLead: "·", SymbolWhitespaceTrail: "·", SymbolWhitespaceEOL: ""}
		w := wrapper{width: width, rule: lineRule{wordBreak: true}}
		rows := w.rows(0, s)
		rd.Height = rows + 2
		b := buffer.New(s + "\n")
		bounds := charStarts(s)
		cur := bounds[r.IntN(len(bounds)-1)]
		scr := rd.Render(&Frame{Text: b, Wrap: true, Cursor: pos(0, cur), LineLayout: LineLayout{Whitespace: true, WordBreak: true}})
		var got strings.Builder
		for row := range rows {
			got.WriteString(strings.ReplaceAll(strings.TrimRight(scr.Grid.RowText(row), " "), "·", " "))
		}
		// 全角文字を送った ">" は除く（行に ">" は無い）。
		if g := strings.ReplaceAll(got.String(), ">", ""); g != s {
			t.Fatalf("iter %d width %d: 描いた行をつなぐと %q, want %q", iter, width, g, s)
		}
		_, c := w.cursorAt(0, s, cur, true)
		if scr.Cursor.Row != c.row || scr.Cursor.Col != c.x {
			t.Errorf("iter %d %q の %d: カーソル %d,%d, want %v", iter, s, cur, scr.Cursor.Row, scr.Cursor.Col, c)
		}
		want := s[cur:]
		if cell := scr.Grid.At(c.row, c.x); !strings.HasPrefix(want, strings.ReplaceAll(cell.Text, "·", " ")) {
			t.Errorf("iter %d %q: カーソルのセル %q, want %q の頭", iter, s, cell.Text, want)
		}
	}
}

// 単語の切れ目で折り返した行の描き方である。空白の記号、続きの行の記号、選択の色、検索の一致の色、仮想テキスト、隠した範囲、
// 表示領域の最後に収まりきらない行を、同じ位置で描く。
//
//   - 1 行目: 和文と欧文の混ざる行。禁則で送った後の隙間は空ける
//   - 2 行目: 仮想テキスト（󰌹 の後に空白）と隠した範囲（リンクの記号と URL）。隠した後の見た目で切る
//   - 3 行目: 長い URL。次の見た目の行にも収まらない塊は、今の位置から文字の切れ目で切る
//   - 最後の行は表示領域に収まりきらない（検索の一致は、描いた見た目の行に掛かるものも描く）
//
// req: FR-385
func TestGoldenLineBreak(t *testing.T) {
	lines := []string{
		"本体の折り返しは、単語の切れ目（Vim の 'linebreak'）と禁則で切る。English words are kept.",
		"see [the docs](https://example.com/very/long/path) and [more](x) for 詳細。",
		"https://example.com/a/very/long/url/without/spaces/at/all/abcdefghijklmnopqrstuvwxyz end",
		"last line with match match match match match match match match",
	}
	b := buffer.New(strings.Join(lines, "\n") + "\n")
	l2 := lines[1]
	open := strings.Index(l2, "[the")
	mid := strings.Index(l2, "](")
	cls := strings.Index(l2, ") and")
	v := NewVirtualTexts([]VirtualText{vt(1, open, VirtualInline, "󰌹 ")}, b.LineCount())
	c := NewConceals([]buffer.Range{crng(1, open, open+1), crng(1, mid, cls+1)}, b.LineCount())
	r := newRenderer(24, 14)
	r.Theme[StyleSearch] = Attr{Underline: true}
	r.Symbols = Symbols{SymbolShowBreak: "+", SymbolWhitespaceSpace: "·"}
	layout := LineLayout{WordBreak: true, Whitespace: true, Virtual: v, Conceal: c}
	frame := func(line, byteOff int, visual bool) Frame {
		f := Frame{Text: b, Cursor: pos(line, byteOff), Wrap: true, LineLayout: layout, Search: regexp.MustCompile("match|English")}
		if visual {
			f.Mode = ModeVisual
			f.Selection = Selection{Active: true, Start: pos(0, 0), End: pos(line, byteOff+1)}
		}
		return f
	}
	golden(t, "linebreak", renderSteps(r, []step{
		{"1 行目の先頭", frame(0, 0, false)},
		{"1 行目の English の e を選ぶ", frame(0, strings.Index(lines[0], "English"), true)},
		{"2 行目の詳細", frame(1, strings.Index(l2, "詳細"), false)},
		{"3 行目の end", frame(2, strings.Index(lines[2], "end"), false)},
	}))
}
