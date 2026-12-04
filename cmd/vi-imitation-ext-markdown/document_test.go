package main

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"

	sitter "github.com/tree-sitter/go-tree-sitter"

	"github.com/piplupflipper/vi-imitation/ext"
)

// randomEdit は、text の中のでたらめな位置に、Markdown の記号を含む文字列を差し込むか、でたらめな範囲を消す編集を返す。
func randomEdit(rng *rand.Rand, d *document) ext.Edit {
	pos := func() ext.Position {
		line := rng.IntN(d.lineCount())
		l := d.line(line)
		// 文字の境目を選ぶ。
		var bounds []int
		for i := range len(l) + 1 {
			if i == len(l) || l[i]&0xC0 != 0x80 {
				bounds = append(bounds, i)
			}
		}
		return ext.Position{Line: line, Byte: bounds[rng.IntN(len(bounds))]}
	}
	inserts := []string{"# ", "- ", "  - ", "[ ] ", "**", "*", "`", "```\n", "> ", "|", "| a | b |\n|---|---|\n", "\n", "---\n", "全角", "x"}
	a := pos()
	if rng.IntN(3) == 0 {
		b := pos()
		if b.Line < a.Line || (b.Line == a.Line && b.Byte < a.Byte) {
			a, b = b, a
		}
		return ext.Edit{Range: ext.Range{Start: a, End: b}}
	}
	return ext.Edit{Range: ext.Range{Start: a, End: a}, Text: inserts[rng.IntN(len(inserts))]}
}

// TestIncrementalMatchesFull は、編集を構文木に知らせて増分で解析し直した結果の描画が、
// 同じ全文を初めから解析した結果の描画と同じになることを、でたらめな編集の列で確かめる。
// 増分で解析していること自体は TestIncrementalReuse が確かめる。
func TestIncrementalMatchesFull(t *testing.T) {
	rng := rand.New(rand.NewPCG(522, 1)) //nolint:gosec // 再現できる無作為な編集の列を作るためで、暗号の用途ではない
	d := newTestDocument(t, sample)
	r := newTestRenderer(t, defaultConfig(true))
	for i := range 300 {
		// 1 回の buffer/change に 1 つから 3 つの編集が入ることがある。解析の goroutine が前の解析をしている間や、古い本体のインサートモードの間のように、解析し直す前に何回か編集が溜まることもある。
		for range 1 + rng.IntN(3) {
			if err := d.applyEdits([]ext.Edit{randomEdit(rng, d)}); err != nil {
				t.Fatal(err)
			}
		}
		if !slices.Equal(d.lineStarts, lineStartsOf(d.text())) {
			t.Fatalf("編集 %d 回目の後の行の頭の表が、全文から数えたものと違う", i)
		}
		d.parse()
		got := r.render(d, wideView(60))
		full := newTestDocument(t, string(d.text()))
		want := r.render(full, wideView(60))
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("編集 %d 回目の後の描画が、初めから解析したものと違う。全文:\n%s", i, d.text())
		}
	}
}

// bigMarkdown は、sample を n 回つないだ Markdown を返す。
func bigMarkdown(n int) string {
	parts := make([]string, n)
	for i := range parts {
		parts[i] = sample
	}
	return strings.Join(parts, "\n\n")
}

// BenchmarkEditAndRender は、約 1 万行の文書の 1 文字の編集から、解析し直して窓の周りを描くまでの時間を測る（解析の goroutine の 1 回分）。
// 文書の先頭（top）と中ほど（middle）の行、5000 行のテーブル 1 つの文書（table）の先頭の行で測る。
// 時間の大半は増分の解析（document.parse）で、編集の位置より後ろの木を作り直す量で変わる（基本設計 6.13）。
func BenchmarkEditAndRender(b *testing.B) {
	var table strings.Builder
	table.WriteString("| 名前 | 値 |\n|---|---|")
	for i := range 5000 {
		fmt.Fprintf(&table, "\n| 項目 %d | %d |", i, i)
	}
	// sections は、PR #527 のレビューの計測の文書と同じ形（## の見出しで始まる 50 行の節の繰り返し）の約 1 万行の文書である。
	// 先頭の見出しの行の編集は、後ろの節の木を作り直すので遅い。
	var sections strings.Builder
	para := "日本語の文章が続く。全角の文字と**強調**と`code`と[リンク](https://example.com/x)がある。"
	for i := range 200 {
		fmt.Fprintf(&sections, "## 節 %d の見出し\n\n%s%s\n\n- 項目 0 **太字** `c`\n  - 項目 1 **太字** `c`\n    - 項目 2 **太字** `c`\n- [ ] タスク\n- [x] 済み\n\n> 引用 %s\n\n```go\n\tfmt.Println(\"x\")\n\tfmt.Println(\"x\")\n\tfmt.Println(\"x\")\n```\n\n| 列A | 列B | 列C |\n|:--|:-:|--:|\n| あ0 |  | 0 |\n| あ1 | x | 111 |\n| あ2 | xx | 222 |\n| あ3 | xxx | 333 |\n\n---\n\n", i+1, para, para, para)
	}
	for _, c := range []struct {
		name string
		text string
		line int
	}{
		{"top", bigMarkdown(260), 0},
		{"middle", bigMarkdown(260), 5000},
		{"sections-top", sections.String(), 0},
		{"sections-middle", sections.String(), 5000},
		{"table", table.String(), 2},
	} {
		b.Run(c.name, func(b *testing.B) { benchmarkEditAndRender(b, c.text, c.line) })
	}
}

func benchmarkEditAndRender(b *testing.B, text string, line int) {
	d := newTestDocument(b, text)
	r := newTestRenderer(b, defaultConfig(true))
	v := wideView(100)
	v.from, v.to = max(line-100, 0), line+200
	r.render(d, v)
	at := ext.Position{Line: line, Byte: 0}
	b.ResetTimer()
	for i := range b.N {
		text := "x"
		if i%2 == 1 {
			text = ""
		}
		e := ext.Edit{Range: ext.Range{Start: at, End: at}, Text: text}
		if i%2 == 1 {
			e.Range.End.Byte = 1
		}
		if err := d.applyEdits([]ext.Edit{e}); err != nil {
			b.Fatal(err)
		}
		d.parse()
		r.render(d, v)
	}
}

// blankLineDeletes は、d の空行をすべて消す編集の列を、逐次の数え方で返す（:g/^$/d が 1 回の buffer/change で送るもの）。
func blankLineDeletes(d *document) []ext.Edit {
	var edits []ext.Edit
	removed := 0
	for row := 0; row < d.lineCount()-1; row++ {
		if d.lineLen(row) == 0 {
			r := row - removed
			edits = append(edits, ext.Edit{Range: ext.Range{Start: ext.Position{Line: r}, End: ext.Position{Line: r + 1}}})
			removed++
		}
	}
	return edits
}

// TestIncrementalReuse は、編集の後の解析が、前の構文木を渡した増分の解析であることを確かめる。
// 約 1 万行の文書の中ほどの 1 文字の編集の後、tree-sitter のログで、前の木のノードを使い回し（reuse_node）、
// 字句を読み直した数（lexed_lookahead）が全文の解析の 1 割に満たないことを見る。前の木を渡さずに全文から解析すると落ちる。
//
// req: FR-358
func TestIncrementalReuse(t *testing.T) {
	d := newTestDocument(t, bigMarkdown(260))
	var reused, lexed int
	d.parser.SetLogger(func(_ sitter.LogType, msg string) {
		switch {
		case strings.HasPrefix(msg, "reuse_node"):
			reused++
		case strings.HasPrefix(msg, "lexed_lookahead"):
			lexed++
		}
	})
	defer d.parser.SetLogger(nil)
	d.reset(string(d.text()))
	full := lexed
	reused, lexed = 0, 0
	at := ext.Position{Line: 5000, Byte: 0}
	if err := d.applyEdits([]ext.Edit{{Range: ext.Range{Start: at, End: at}, Text: "x"}}); err != nil {
		t.Fatal(err)
	}
	d.parse()
	if reused == 0 || lexed*10 >= full {
		t.Errorf("編集の後の解析: 使い回したノード %d、読み直した字句 %d（全文の解析は %d）, want 使い回しがあり、読み直しが全文の 1 割未満", reused, lexed, full)
	}
}

// TestManyEdits は、1 回の buffer/change の多数の編集（:g/^$/d）を、全文と行の頭の表に正しく適用することを確かめる。
//
// req: FR-358
func TestManyEdits(t *testing.T) {
	text := bigMarkdown(3)
	d := newTestDocument(t, text)
	if err := d.applyEdits(blankLineDeletes(d)); err != nil {
		t.Fatal(err)
	}
	var want []string
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		if l != "" || i == len(lines)-1 {
			want = append(want, l)
		}
	}
	if got := string(d.text()); got != strings.Join(want, "\n") {
		t.Errorf("空行を消した全文が違う:\n%s", got)
	}
	if !slices.Equal(d.lineStarts, lineStartsOf(d.text())) {
		t.Errorf("行の頭の表が、全文から数えたものと違う")
	}
}

// BenchmarkManyEdits は、約 1 万行の文書の空行（約 2600 行）を 1 回の buffer/change で消す編集の適用の時間を測る（解析し直しは含めない）。
func BenchmarkManyEdits(b *testing.B) {
	text := bigMarkdown(260)
	base := newTestDocument(b, text)
	edits := blankLineDeletes(base)
	b.ResetTimer()
	for range b.N {
		b.StopTimer()
		d := newTestDocument(b, text)
		b.StartTimer()
		if err := d.applyEdits(edits); err != nil {
			b.Fatal(err)
		}
	}
}

// TestApplyEditsOutOfRange は、全文の外を指す編集を誤りにすることを確かめる。
func TestApplyEditsOutOfRange(t *testing.T) {
	d := newTestDocument(t, "# a\nb")
	err := d.applyEdits([]ext.Edit{{Range: ext.Range{Start: ext.Position{Line: 5}, End: ext.Position{Line: 5}}, Text: "x"}})
	if !errors.Is(err, errEditOutOfRange) {
		t.Errorf("err = %v, want errEditOutOfRange", err)
	}
}

// TestInlineCache は、描き直すときに、変わっていない inline ノードをインライン用の文法で解析し直さないことを確かめる。
//
// req: FR-358, FR-364
func TestInlineCache(t *testing.T) {
	var b strings.Builder
	for i := range 100 {
		b.WriteString("段落 **")
		b.WriteString(strings.Repeat("x", i))
		b.WriteString("** と `code`\n\n")
	}
	d := newTestDocument(t, strings.TrimSuffix(b.String(), "\n"))
	r := newTestRenderer(t, defaultConfig(true))
	r.render(d, wideView(80))
	if r.inl.parsed != 100 {
		t.Fatalf("初めの描画で解析した数 = %d, want 100", r.inl.parsed)
	}
	if err := d.applyEdits([]ext.Edit{{Range: ext.Range{Start: ext.Position{Line: 10, Byte: 0}, End: ext.Position{Line: 10, Byte: 0}}, Text: "新しい"}}); err != nil {
		t.Fatal(err)
	}
	d.parse()
	r.render(d, wideView(80))
	if got := r.inl.parsed - 100; got != 1 {
		t.Errorf("1 行の編集の後に解析した数 = %d, want 1", got)
	}
}
