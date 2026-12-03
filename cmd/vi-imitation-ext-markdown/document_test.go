package main

import (
	"errors"
	"math/rand/v2"
	"reflect"
	"strings"
	"testing"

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
//
// req: FR-358
func TestIncrementalMatchesFull(t *testing.T) {
	rng := rand.New(rand.NewPCG(522, 1)) //nolint:gosec // 再現できる無作為な編集の列を作るためで、暗号の用途ではない
	d := newTestDocument(t, sample)
	r := newTestRenderer(t, defaultConfig())
	for i := range 300 {
		// 1 回の buffer/change に 1 つから 3 つの編集が入ることがある。インサートモードの間のように、解析し直す前に何回か編集が溜まることもある。
		for range 1 + rng.IntN(3) {
			if err := d.applyEdits([]ext.Edit{randomEdit(rng, d)}); err != nil {
				t.Fatal(err)
			}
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
func BenchmarkEditAndRender(b *testing.B) {
	d := newTestDocument(b, bigMarkdown(260))
	r := newTestRenderer(b, defaultConfig())
	v := wideView(100)
	v.from, v.to = 4900, 5200
	r.render(d, v)
	at := ext.Position{Line: 5000, Byte: 0}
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
	r := newTestRenderer(t, defaultConfig())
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
