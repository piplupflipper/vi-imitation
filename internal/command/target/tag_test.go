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

// tagTree は、入れ子の正しい本文を作り、正しい組と、読み取れない開始タグの位置を覚える。
type tagTree struct {
	r      *rand.Rand
	sb     strings.Builder
	pairs  []treePair
	broken []treeName
	// templates は、読み取れる開始タグに <?…?> と <%…%> の形を使うかである。使わない本文では、閉じていない形を混ぜる
	// （両方を混ぜると、後ろの閉じと対になって読めてしまう）。
	templates bool
	quoted    bool // 閉じていない引用符を使ったか。2 つ目は 1 つ目の閉じになるので、1 つの本文で 1 回だけ使う
}

// treePair は正しい組の始まり、終了タグの始まり、終わり、treeName は読み取れない < の位置と名前である。
type treePair struct {
	name                string
	start, closing, end int
	readable            bool
}

type treeName struct {
	name string
	at   int
}

// inside は、位置 at が、i 番目の読み取れない < の要素の中にあると読めるかを返す。その < が at より前にあって、at までに閉じておらず、
// at より後ろの、対応する開始タグの無い終了タグが、組を決められる開始タグ（at より前の最後の読み取れない < より後ろのもの）の数より多い
// ことである。< ごとに、同じ名前の開始タグと終了タグを数え直す。
func (d *tagTree) inside(i, at int) bool {
	b := d.broken[i]
	if b.at > at {
		return false
	}
	last := b.at
	type mark struct{ at, step int }
	var before, after []mark
	for _, n := range d.broken {
		if n.name == b.name && b.at <= n.at && n.at <= at {
			last = max(last, n.at)
			before = append(before, mark{n.at, 1})
		}
	}
	paired := 0
	for _, p := range d.pairs {
		if p.name != b.name {
			continue
		}
		if p.readable && p.start > b.at {
			if p.start <= at {
				before = append(before, mark{p.start, 1})
			} else {
				after = append(after, mark{p.start, 1})
			}
		}
		switch {
		case p.end > at:
			after = append(after, mark{p.closing, -1}) // at の上の終了タグも、at より後ろとして数える
			if p.readable && last < p.start && p.start <= at {
				paired++
			}
		case p.closing > b.at:
			before = append(before, mark{p.closing, -1})
		}
	}
	byPlace := func(x, y mark) int { return x.at - y.at }
	slices.SortFunc(before, byPlace)
	slices.SortFunc(after, byPlace)
	level, rest := 0, 0
	for _, m := range before {
		if level += m.step; level == 0 {
			return false // at までに閉じている
		}
	}
	level = 0
	for _, m := range after {
		if level += m.step; level < 0 {
			level = 0
			rest++
		}
	}
	return rest > paired
}

func (d *tagTree) pick(s ...string) string { return s[d.r.IntN(len(s))] }

// text は、本文の 1 片を書く。タグでない「<名前 && …」を混ぜる。
func (d *tagTree) text() {
	switch d.r.IntN(6) {
	case 0:
		name := d.pick("div", "p", "b")
		d.broken = append(d.broken, treeName{name, d.sb.Len()})
		d.sb.WriteString("<" + name + d.pick(" && x ", " \n&& ", "\n"))
	case 1:
		d.sb.WriteString(d.pick("<br>", "<i x='1'/>", "<b,c>", "a<b)", "<!-- <p> </div> <b x -->"))
	default:
		d.sb.WriteString(d.pick("a", " b ", "\n", "é"))
	}
}

func (d *tagTree) node(depth int) {
	d.text()
	if depth == 0 {
		return
	}
	for range 1 + d.r.IntN(2) {
		p := treePair{name: d.pick("div", "p", "b"), start: d.sb.Len(), readable: d.r.IntN(4) > 0}
		form := d.pick(">", " x>", "\n x='<p>'>", " a={b > {c}}>")
		if d.templates && d.r.IntN(2) == 0 {
			form = d.pick(" <?php f('<b>')\n?>>", " c=<%= d > e %>>")
		}
		if !p.readable {
			d.broken = append(d.broken, treeName{p.name, p.start})
			form = d.pick(" {a>", " x <i>")
			switch {
			case !d.quoted && d.r.IntN(3) == 0:
				form, d.quoted = " q=\"a>", true
			case !d.templates:
				form = d.pick(form, " <? a>", " <% a>")
			}
		}
		d.sb.WriteString("<" + p.name + form)
		d.node(depth - 1)
		p.closing = d.sb.Len()
		d.sb.WriteString("</" + p.name + d.pick(">", " >", "\n>"))
		p.end = d.sb.Len()
		d.pairs = append(d.pairs, p)
		d.text()
	}
}

// 開始タグのいくつかを読み取れない形に替え、タグでない「<名前 && …」を混ぜても、選ぶ組は、作ったときの正しい組だけである。
// 位置が、読み取れない形に替えた要素の中にあれば、その要素の内側の組だけを選ぶ（外側の別の要素を選ばない）。
// 間に同じ名前の読み取れない開始タグが無く、読み取れない要素の外側でもない組は、すべて選べる。
//
// req: FR-491
func TestEnclosingTagsBroken(t *testing.T) {
	r := rand.New(rand.NewPCG(819, 2)) //nolint:gosec // 再現できる乱数でよい
	found, refused := 0, 0
	for range 4000 {
		d := &tagTree{r: r, templates: r.IntN(2) == 0}
		d.node(1 + r.IntN(3))
		text := d.sb.String()
		b := buffer.New(text + "\n")
		starts := []int{0}
		for i := range text {
			if text[i] == '\n' {
				starts = append(starts, i+1)
			}
		}
		for at := range len(text) {
			l := len(starts) - 1
			for starts[l] > at {
				l--
			}
			var got, want [][2]int
			for p := range enclosingTags(b, buffer.Position{Line: l, Byte: at - starts[l]}, allLines(b).whole(b)) {
				o, c := p.open.whole.Start, p.closing.whole.End
				got = append(got, [2]int{starts[o.Line] + o.Byte, starts[c.Line] + c.Byte})
			}
			from := -1 // これより前に始まる組は、読み取れない要素の外側なので選ばない
			for i, n := range d.broken {
				if d.inside(i, at) {
					from = max(from, n.at)
				}
			}
			for _, p := range d.pairs {
				if at < p.start || p.end <= at {
					continue
				}
				if !p.readable && slices.ContainsFunc(got, func(g [2]int) bool { return g[0] < p.start }) {
					t.Fatalf("%q の %d: 読み取れない %d の要素の外側の組 %v を選んだ", text, at, p.start, got)
				}
				if p.start < from || !p.readable || slices.ContainsFunc(d.broken, func(n treeName) bool { return n.name == p.name && p.start < n.at && n.at < p.end }) {
					refused++
					continue
				}
				want = append(want, [2]int{p.start, p.end})
			}
			slices.SortFunc(want, func(x, y [2]int) int { return y[0] - x[0] })
			if !slices.Equal(got, want) {
				t.Fatalf("%q の %d = %v, want %v", text, at, got, want)
			}
			found += len(want)
		}
	}
	if found == 0 || refused == 0 {
		t.Errorf("選べる組 %d, 選ばない組 %d", found, refused)
	}
}

// 属性の {…} の中に要素を書いた本文では、位置を含む要素を、属性の中のものから、内側から順に全部選ぶ。
//
// req: FR-491
func TestEnclosingTagsInAttributes(t *testing.T) {
	r := rand.New(rand.NewPCG(819, 4)) //nolint:gosec // 再現できる乱数でよい
	pick := func(s ...string) string { return s[r.IntN(len(s))] }
	inner := 0
	for range 1500 {
		var sb strings.Builder
		var pairs [][2]int
		attr := 0 // 属性の {…} の深さ
		var node func(depth int)
		node = func(depth int) {
			sb.WriteString(pick("a", " b ", "\n", "x > y ", "'}' ", "{c} ", "<br/>", "() => "))
			for range r.IntN(3) {
				if depth == 0 {
					return
				}
				start, name := sb.Len(), pick("p", "b", "Foo")
				sb.WriteString("<" + name + pick("", " x='>'", " y={a > b}"))
				if r.IntN(3) == 0 {
					sb.WriteString(" z={")
					attr++
					node(depth - 1)
					attr--
					sb.WriteString("}")
				}
				if r.IntN(5) == 0 {
					sb.WriteString(" />")
					continue
				}
				sb.WriteString(">")
				node(depth - 1)
				sb.WriteString("</" + name + ">")
				pairs = append(pairs, [2]int{start, sb.Len()})
				if attr > 0 {
					inner++
				}
			}
		}
		node(4)
		text := sb.String()
		b := buffer.New(text + "\n")
		pos, offset := buffer.Position{}, map[buffer.Position]int{}
		at := make([]buffer.Position, len(text)+1)
		for i := range len(text) + 1 {
			at[i], offset[pos] = pos, i
			if pos.Byte++; i < len(text) && text[i] == '\n' {
				pos = buffer.Position{Line: pos.Line + 1}
			}
		}
		for i := range text {
			var got, want [][2]int
			for p := range enclosingTags(b, at[i], allLines(b).whole(b)) {
				got = append(got, [2]int{offset[p.open.whole.Start], offset[p.closing.whole.End]})
			}
			for _, p := range pairs {
				if p[0] <= i && i < p[1] {
					want = append(want, p)
				}
			}
			slices.SortFunc(want, func(x, y [2]int) int { return y[0] - x[0] })
			if !slices.Equal(got, want) {
				t.Fatalf("%q の %d = %v, want %v", text, i, got, want)
			}
		}
	}
	if inner == 0 {
		t.Error("属性の中の要素が無い")
	}
}

// tornTree は、入れ子の正しい本文を作り、1 つの開始タグから、引用符か { か } を 1 文字だけ欠かせる。
type tornTree struct {
	r     *rand.Rand
	sb    strings.Builder
	pairs []tornPair
	torn  bool
}

// tornPair は、作ったときの正しい組の、開始タグ（欠かせた後）と終了タグの位置である。
type tornPair struct{ open, openEnd, closing, closingEnd int }

func (d *tornTree) pick(s ...string) string { return s[d.r.IntN(len(s))] }

func (d *tornTree) node(depth int) {
	text := func() {
		for range d.r.IntN(3) {
			d.sb.WriteString(d.pick("a", " b ", "\n", "a > b ", "a => b\n", "\"q\" ", "it's ", "{x} ", "<br>", "<?php $a > 1 ?>"))
		}
	}
	text()
	if depth == 0 {
		return
	}
	for range 1 + d.r.IntN(2) {
		name := d.pick("div", "p")
		open := "<" + name
		for range d.r.IntN(3) {
			open += d.pick(` a="b"`, ` a='b c'`, ` a=""`, ` a="b > c"`, "\na=\"b\"", ` a="b <?= "c > d" ?>"`, ` <?= $b ?>`, ` a=b`,
				` a={b}`, ` a={"b{"}`, ` a={() => b}`, ` {...p}`, ` a={{b: '}'}}`,
				` a="/b"`, ` a = "/b"`, ` a=" b"`, "\na=\n' b'", ` a="{b}"`, ` a="<?= "b" ?>"`, ` a='<% b %>'`, ` a="?b="`)
		}
		open += ">"
		if i := d.r.IntN(len(open)); !d.torn && strings.IndexByte("\"'{}", open[i]) >= 0 {
			open, d.torn = open[:i]+open[i+1:], true
		}
		p := tornPair{open: d.sb.Len()}
		d.sb.WriteString(open)
		p.openEnd = d.sb.Len()
		d.node(depth - 1)
		p.closing = d.sb.Len()
		d.sb.WriteString("</" + name + ">")
		p.closingEnd = d.sb.Len()
		d.pairs = append(d.pairs, p)
		text()
	}
}

// 開始タグの引用符か { か } が 1 つ欠けた書きかけの本文でも、選ぶ組は、作ったときの正しい組だけで、消す範囲は、その開始タグと終了タグの
// 中に収まる（欠けた文字のために、開始タグの途中の > までになることはある）。離れた > までを開始タグと読んで、間の本文を消さない。
//
// 欠けた } が、後ろの余った } と対になる形は、既知の制限なので、この本文には入れていない（基本設計 4.8 の「タグ」）。
//
// req: FR-491
func TestEnclosingTagsTorn(t *testing.T) {
	r := rand.New(rand.NewPCG(819, 3)) //nolint:gosec // 再現できる乱数でよい
	torn, found := 0, 0
	for range 20000 {
		d := &tornTree{r: r}
		d.node(1 + r.IntN(3))
		if !d.torn {
			continue
		}
		torn++
		text := d.sb.String()
		b := buffer.New(text + "\n")
		starts := []int{0}
		for i := range text {
			if text[i] == '\n' {
				starts = append(starts, i+1)
			}
		}
		offset := func(p buffer.Position) int { return starts[p.Line] + p.Byte }
		l := 0
		for at := range len(text) {
			for l+1 < len(starts) && starts[l+1] <= at {
				l++
			}
			for p := range enclosingTags(b, buffer.Position{Line: l, Byte: at - starts[l]}, allLines(b).whole(b)) {
				found++
				open, closing := p.open.whole, p.closing.whole
				if !slices.ContainsFunc(d.pairs, func(w tornPair) bool {
					return w.open == offset(open.Start) && offset(open.End) <= w.openEnd && w.closing == offset(closing.Start) && w.closingEnd == offset(closing.End)
				}) {
					t.Fatalf("%q の %d: %q と %q を組にした", text, at, text[offset(open.Start):offset(open.End)], text[offset(closing.Start):offset(closing.End)])
				}
			}
		}
	}
	if torn < 1000 || found == 0 {
		t.Errorf("欠けた本文 %d, 組 %d", torn, found)
	}
}

// 相手の無いタグや、閉じていない引用符、{、コメントが並ぶ本文でも、タグの中として読む量は、本文の大きさに比例する。
//
// req: FR-491
func TestTagScanIsLinear(t *testing.T) {
	const size, waste = 1 << 16, 1 << 12
	for _, piece := range []string{
		"<a ", "<a>", "</a>", "<a {", "<a x={ ", `<a x="`, `<a x='"`, `<a x="' `, "<!--", "<a x='<b y=\" {", "</a ", "<a\n", "<a {\n", "{<a x=\"}", "<a <? ", "<a x=<% ", "<a <?a?> ", "<a x=\"{{ ", "<a x=\"{%\"> ", "<a x=\"{{ {%\">\n",
		`<a x="<? `, `<a x="<?"> `, `<a x="<% <?" y='<%'> `, "<a x=\"<?\">\n", `<a {" `, `<a {'"`, `<a {\"}> `, `<a {\'\"}>`, "<a {\\`\\\"}>\n", `<a {"\"'} `, "{\"'`",
	} {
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
