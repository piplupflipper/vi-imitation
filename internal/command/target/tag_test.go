package target

import (
	"math/rand/v2"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
)

// simpleTag は、属性に > と < の無いタグを、行をまたいで取り出す。enclosingTags を確かめる素直な実装が使う。
var simpleTag = regexp.MustCompile(`<(/?)([a-z]+)(?:\s[^<>]*)?(/?)>`)

// slowEnclosing は、オフセット at を含むタグの組を、開始タグごとに本文の終わりまで対応を数えて探す。組の始まりと終わりを、内側から順に返す。
func slowEnclosing(text string, at int) [][2]int {
	all := simpleTag.FindAllStringSubmatchIndex(text, -1)
	var out [][2]int
	for i, open := range slices.Backward(all) {
		if open[0] > at || text[open[2]:open[3]] == "/" || strings.HasSuffix(text[open[0]:open[1]], "/>") {
			continue
		}
		name, depth := text[open[4]:open[5]], 0
		for _, t := range all[i+1:] {
			if text[t[4]:t[5]] != name || strings.HasSuffix(text[t[0]:t[1]], "/>") {
				continue
			}
			if text[t[2]:t[3]] != "/" {
				depth++
			} else if depth--; depth < 0 {
				if at < t[1] {
					out = append(out, [2]int{open[0], t[1]})
				}
				break
			}
		}
	}
	return out
}

// タグの組の探し方が、開始タグごとに対応を数える素直な実装と、無作為な本文のどの位置でも一致する。
//
// req: FR-491
func TestEnclosingTagsMatchesSlow(t *testing.T) {
	pieces := []string{"<p>", "</p>", "<p>", "</p>", "<b>", "</b>", "<b x='1'>", "<b\n y>", "<br>", "<br/>", "<p />", "</p\n>", "a", " ", "\n", "< ", "é"}
	r := rand.New(rand.NewPCG(819, 1)) //nolint:gosec // 再現できる乱数でよい
	found := 0
	for range 3000 {
		var sb strings.Builder
		for range 1 + r.IntN(16) {
			sb.WriteString(pieces[r.IntN(len(pieces))])
		}
		text := sb.String()
		b := buffer.New(text + "\n")
		offset := func(p buffer.Position) int {
			n := p.Byte
			for l := range p.Line {
				n += len(b.Line(l)) + 1
			}
			return n
		}
		for l := range b.LineCount() {
			for i := range b.Line(l) + "$" {
				at := buffer.Position{Line: l, Byte: i}
				var got [][2]int
				for p := range enclosingTags(b, at, allLines(b).whole(b)) {
					got = append(got, [2]int{offset(p.open.whole.Start), offset(p.closing.whole.End)})
				}
				want := slowEnclosing(text, offset(at))
				if !slices.Equal(got, want) {
					t.Fatalf("%q の %v = %v, want %v", text, at, got, want)
				}
				found += len(want)
			}
		}
	}
	if found == 0 {
		t.Error("組のある本文が無い")
	}
}

// 相手の無いタグや、閉じていない引用符、{、コメントが並ぶ本文でも、タグの中として読む量は、本文の大きさに比例する。
//
// req: FR-491
func TestTagScanIsLinear(t *testing.T) {
	const size, waste = 1 << 16, 1 << 12
	for _, piece := range []string{"<a ", "<a>", "</a>", "<a {", "<a x={ ", `<a x="`, `<a x='"`, `<a x="' `, "<!--", "<a x='<b y=\" {", "</a ", "<a\n", "<a {\n", "{<a x=\"}"} {
		b := buffer.New(strings.Repeat(piece, size/len(piece)) + "\n")
		s := newTagScanner(b, allLines(b).whole(b))
		s.waste = waste // 本来の上限（maxTagWaste）は本文より大きいので、上限を超えた後の読み方を小さい本文で確かめる
		for ok := true; ok; {
			_, ok = s.next()
		}
		if limit := waste + 4*size; s.read > limit {
			t.Errorf("%q を並べた %d バイトで、%d バイトを読んだ（上限 %d）", piece, size, s.read, limit)
		}
	}
}
