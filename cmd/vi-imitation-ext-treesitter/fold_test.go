package main

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math/rand/v2"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/rpc"
)

// foldTexts は、範囲を、確かめやすいように「最初の行の中身..最後の行の中身」（字下げを除く）で返す。
func foldTexts(d *document, ranges []ext.FoldRange) []string {
	var out []string
	for _, r := range ranges {
		out = append(out, strings.TrimSpace(string(d.line(r.StartLine)))+".."+strings.TrimSpace(string(d.line(r.EndLine-1))))
	}
	return out
}

// allFolds は、d の折りたためる範囲を、誤りを含むものも含めて返す。
func allFolds(t *testing.T, d *document) []ext.FoldRange {
	t.Helper()
	set, ok := d.folds()
	if !ok {
		t.Fatal("folds が途中でやめた")
	}
	return set.ranges
}

const foldGoSource = `package p

import (
	"fmt"
)

type T struct {
	a int
}

func one() { fmt.Println() }

func f(x int) (n int) {
	if x > 0 {
		n = 1
	} else if x < 0 {
		n = 2
	} else {
		n = 3
	}
	for range 3 {
		n++
	}
	return n
}

func long(
	a int,
) { return }

var table = []struct{ a, b int }{
	{
		a: 1,
	}, {
		a: 2,
	},
	{a: 3, b: 4},
}

func g() {
	run(func() {
		x()
	}, func() {
		y()
	})
}`

// TestFolds は、折りたためる範囲が、2 行以上のまとまりの全体であること、if と else が 1 つの範囲になること、
// 1 つの行から始まる範囲が 1 つだけであること、1 つの行を分け合う範囲の前のほうが手前の行で終わることを確かめる。
//
// req: FR-470
func TestFolds(t *testing.T) {
	h := newTestHighlighter(t)
	for _, tt := range []struct {
		name, fileType, src string
		want                []string
	}{
		{"go", "go", foldGoSource, []string{
			"import (..)",
			"type T struct {..}",
			"func f(x int) (n int) {..}",
			"if x > 0 {..}",
			"for range 3 {..}",
			"func long(..) { return }",
			"var table = []struct{ a, b int }{..}",
			"{..a: 1,",
			"}, {..},",
			"func g() {..}",
			// 1 つ目の関数リテラルのまとまりは、呼び出しの全体へ広がる（an と同じ）。
			"run(func() {..})",
			"}, func() {..})",
		}},
		{"json", "json", "{\n  \"a\": {\n    \"b\": [\n      1\n    ],\n    \"c\": [2]\n  },\n  \"d\": [{\n    \"e\": 1\n  }, {\n    \"e\": 2\n  }]\n}", []string{
			"{..}", `"a": {..},`, `"b": [..],`, `"d": [{..}]`, "}, {..}]",
		}},
		{"1 行だけ", "go", "package p\n\nfunc f() { g() }", nil},
		{"空", "json", "", nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			d := parse(t, h, tt.fileType, tt.src)
			if got := foldTexts(d, allFolds(t, d)); !slices.Equal(got, tt.want) {
				t.Errorf("範囲 =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(tt.want, "\n"))
			}
		})
	}
}

// TestFoldsLanguages は、設定で足す言語の範囲を確かめる。Python のデコレータの付いた関数は、def の行から始まり、
// 閉じたときに関数名の行が残る。bash と Lua は、閉じの予約語の行まで含む。
//
// req: FR-470
func TestFoldsLanguages(t *testing.T) {
	for _, tt := range []struct {
		lang, src string
		want      []string
	}{
		{"python", "@app.get(\n    \"/\",\n)\n@cache\ndef index(a):\n    if a:\n        return 1\n    else:\n        return 2\n\n\nclass C:\n    @property\n    def x(self):\n        return 1\n", []string{
			"def index(a):..return 2", "if a:..return 2", "class C:..return 1", "def x(self):..return 1",
		}},
		{"typescript", "function f() {\n  try {\n    a();\n  } catch (e) {\n    b();\n  } finally {\n    c();\n  }\n}\n", []string{
			// finally の節は try の全体のまとまりに入る（an と同じ）ので、catch の範囲は "} finally {" の行まで続く。
			"function f() {..}", "try {..}", "} catch (e) {..} finally {",
		}},
		{"typescript", "f({\n  a: 1,\n}, {\n  b: 2,\n});\na.then((x) => {\n  x();\n}).catch((e) => {\n  e();\n});\n", []string{
			// つないだ呼び出しの 2 つ目の関数のまとまりは、つなぎの全体へ広がる（an と同じ）。
			"f({..});", "}, {..});", "a.then((x) => {..});",
		}},
		{"bash", "f() {\n  if a; then\n    b\n  else\n    c\n  fi\n}\n", []string{"f() {..}", "if a; then..fi"}},
		{"lua", "local function f(a)\n  for i = 1, 3 do\n    print(i)\n  end\nend\n", []string{"local function f(a)..end", "for i = 1, 3 do..end"}},
	} {
		t.Run(tt.lang, func(t *testing.T) {
			d := parseWith(t, tt.lang, tt.src)
			got := foldTexts(d, allFolds(t, d))
			if tt.lang == "python" {
				// デコレータの複数行の引数の範囲は、関数の範囲と別である。
				got = slices.DeleteFunc(got, func(s string) bool { return strings.HasPrefix(s, "@") })
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("範囲 =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(tt.want, "\n"))
			}
		})
	}
}

// foldsByObject は、行 lines のどれかの字句の上で、テキストオブジェクトの an を、選べなくなるまで回数を増やして繰り返して得た範囲から、
// 送るべき範囲を素直に作って返す。an が足す前の区切り（", {" の ","）は除く。
func foldsByObject(t *testing.T, d *document) []ext.FoldRange {
	t.Helper()
	longest := map[int]int{} // 始まりの行から、いちばん外の範囲の終わりの次の行
	for off := range d.src {
		// 範囲はどれも字句の最初の文字から始まるので、字句の途中と空白では繰り返さない。
		if isSpaceByte(d.src[off]) || off > 0 && isWordByte(d.src[off]) && isWordByte(d.src[off-1]) {
			continue
		}
		for count := 1; ; count++ {
			r, _, ok, err := d.blockObject(true, d.position(off), nil, count)
			if err != nil {
				t.Fatal(err)
			}
			if !ok {
				break
			}
			start, err := d.offset(r.Start)
			if err != nil {
				t.Fatal(err)
			}
			lead := start
			for isSpaceByte(d.src[lead]) {
				lead++
			}
			if d.src[lead] == ',' {
				lead++
				for isSpaceByte(d.src[lead]) {
					lead++
				}
			}
			if first := d.position(lead).Line; first < r.End.Line {
				longest[first] = max(longest[first], r.End.Line+1)
			}
		}
	}
	var out []ext.FoldRange
	for first := range d.lineStarts {
		end, ok := longest[first]
		if _, shared := longest[end-1]; ok && shared {
			end--
		}
		if ok && end-first >= 2 {
			out = append(out, ext.FoldRange{StartLine: first, EndLine: end})
		}
	}
	return out
}

func isWordByte(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}

// checkFoldsMatchObject は、d の折りたためる範囲が、an を繰り返して得た範囲と一致し、fold/set の範囲の決まりに合うことを確かめる。
func checkFoldsMatchObject(t *testing.T, d *document) {
	t.Helper()
	got, want := allFolds(t, d), foldsByObject(t, d)
	if !slices.Equal(got, want) {
		t.Fatalf("範囲 = %v\nan を繰り返した範囲 = %v\n%s", got, want, d.src)
	}
	checkFoldRules(t, got)
}

// checkFoldRules は、範囲が fold/set の決まり（2 行以上、始まりの行は 1 つずつ、入れ子になるか重ならない）に合うことを確かめる。
func checkFoldRules(t *testing.T, folds []ext.FoldRange) {
	t.Helper()
	for i, a := range folds {
		if !foldable(a) {
			t.Fatalf("2 行に満たない範囲 %v", a)
		}
		for _, b := range folds[i+1:] {
			if b.StartLine <= a.StartLine || b.StartLine < a.EndLine && b.EndLine > a.EndLine {
				t.Fatalf("範囲 %v と %v が決まりに合わない", a, b)
			}
		}
	}
}

// foldSnippets は、無作為なソースを作る部品である。%s には、入れ子にする部品を字下げして入れる。
var foldSnippets = map[string][]string{
	"go": {
		"x := 1", "// コメント", "f(a, b)", "if a {\n%s\n}", "if a {\n%s\n} else if b {\n%s\n} else {\n%s\n}", "for i := range 3 {\n%s\n}",
		"switch a {\ncase 1:\n%s\ndefault:\n%s\n}", "f(func() {\n%s\n})", "f(func() {\n%s\n}, func() {\n%s\n})", "defer func() {\n%s\n}()",
		"t := []T{\n\t{a: 1},\n\t{\n\t\ta: 2,\n\t}, {\n\t\ta: 3,\n\t}}", "g(\n\ta,\n\tb,\n)", "h := func(\n\ta int,\n) { return }", "select {\ncase <-c:\n%s\n}",
		"f(T{\n\ta: 1}, T{\n\ta: 2})", "s := `a\n{\nb`", "if a { b() } else {\n%s\n}",
	},
	"json": {
		"1", "\"a\"", "[]", "{}", "[\n%s\n]", "[%s, 2]", "[\n%s,\n%s\n]", "{\n\"a\": %s\n}", "{\"a\": %s, \"b\": %s}", "[{\n\"a\": %s\n}, {\n\"b\": %s\n}]", "{\n\"a\": 1,\n\"b\": %s,\n\"c\": [\n%s\n]\n}",
	},
	"python": {
		"x = 1", "# コメント", "f(a, b)", "if a:\n%s", "if a:\n%s\nelif b:\n%s\nelse:\n%s", "for i in x:\n%s", "while a:\n%s\nelse:\n%s", "try:\n%s\nexcept E as e:\n%s\nfinally:\n%s",
		"def f(a):\n%s", "@d\n@e(1)\ndef f(\n    a,\n    b,\n):\n%s", "class C:\n%s", "with a as b:\n%s", "x = {\n    \"a\": 1,\n    \"b\": [\n        2,\n    ],\n}", "f({\n    \"a\": 1,\n}, {\n    \"b\": 2,\n})", "s = \"\"\"a\n{\n\"\"\"",
	},
	"typescript": {
		"x = 1;", "// コメント", "f(a, b);", "if (a) {\n%s\n}", "if (a) {\n%s\n} else if (b) {\n%s\n} else {\n%s\n}", "for (const x of y) {\n%s\n}", "try {\n%s\n} catch (e) {\n%s\n} finally {\n%s\n}",
		"function f(a: number) {\n%s\n}", "const g = (a: T) => {\n%s\n};", "f(() => {\n%s\n}, {\n  a: 1,\n});", "const o = {\n  a: 1,\n  b: {\n    c: [\n      1,\n    ],\n  },\n};", "class C {\n  m() {\n    return 1;\n  }\n}",
		"switch (a) {\n  case 1:\n%s\n}", "interface I {\n  a: string;\n}", "a.then((x) => {\n%s\n}).catch((e) => {\n%s\n});",
	},
}

// foldIndent は、言語ごとの字下げである。
var foldIndent = map[string]string{"go": "\t", "json": "  ", "python": "    ", "typescript": "  "}

// randomSource は、lang の部品を無作為に入れ子にして並べたソースを作る。
func randomSource(r *rand.Rand, lang string) string {
	var build func(depth int) string
	build = func(depth int) string {
		parts := foldSnippets[lang]
		s := parts[r.IntN(len(parts))]
		if depth == 0 {
			s = parts[r.IntN(3)]
		}
		for strings.Contains(s, "%s") {
			inner := build(depth - 1)
			if i := strings.Index(s, "%s"); i == 0 || s[i-1] == '\n' {
				inner = foldIndent[lang] + strings.ReplaceAll(inner, "\n", "\n"+foldIndent[lang])
			}
			s = strings.Replace(s, "%s", inner, 1)
		}
		return s
	}
	switch lang {
	case "json":
		return build(5)
	case "go":
		var b strings.Builder
		b.WriteString("package p\n")
		for range 2 {
			fmt.Fprintf(&b, "\nfunc f(\n\ta int,\n) {\n\t%s\n\t%s\n}\n", strings.ReplaceAll(build(3), "\n", "\n\t"), strings.ReplaceAll(build(2), "\n", "\n\t"))
		}
		return strings.TrimSuffix(b.String(), "\n")
	}
	return strings.Join([]string{build(3), build(3), build(2)}, "\n")
}

// TestFoldsMatchBlockObject は、折りたためる範囲が、文書のすべての字句の上で an を繰り返して得た範囲と一致することを、
// 無作為に作ったソースと、1 文字を消すか足して崩したソースで確かめる。
//
// req: FR-470
func TestFoldsMatchBlockObject(t *testing.T) {
	const sources = 30
	for _, lang := range []string{"go", "json", "python", "typescript"} {
		t.Run(lang, func(t *testing.T) {
			r := rand.New(rand.NewPCG(766, 1)) //nolint:gosec // 再現できる無作為なソースを作るためで、暗号の用途ではない
			h := newTestHighlighter(t)
			d := parse(t, h, "go", "")
			if lang == "json" {
				d = parse(t, h, "json", "")
			} else if lang != "go" {
				d = parseWith(t, lang, "")
			}
			folds := 0
			for i := range sources {
				src := randomSource(r, lang)
				if i%4 == 3 {
					// 構文木が崩れていても、同じ規則で決める。
					off := r.IntN(len(src))
					for src[off] >= 0x80 {
						off--
					}
					src = src[:off] + []string{"", "{", "\"", ")"}[r.IntN(4)] + src[off+1:]
				}
				if err := d.reset(src); err != nil {
					t.Fatal(err)
				}
				checkFoldsMatchObject(t, d)
				folds += len(allFolds(t, d))
			}
			if folds < sources {
				t.Errorf("範囲が %d 個しか無い。無作為なソースが確かめになっていない", folds)
			}
		})
	}
}

// TestFoldsMatchBlockObjectRealFile は、この拡張機能のソースで、範囲が an を繰り返して得た範囲と一致することを確かめる。
//
// req: FR-470
func TestFoldsMatchBlockObjectRealFile(t *testing.T) {
	h := newTestHighlighter(t)
	b, err := os.ReadFile("parsers.go")
	if err != nil {
		t.Fatal(err)
	}
	checkFoldsMatchObject(t, parse(t, h, "go", strings.TrimSuffix(string(b), "\n")))
}

// TestFoldsLongLists は、1 つの並びに多くの要素があるソースと、深い入れ子のソースで、列挙の時間が大きさにほぼ比例することを、
// 大きさを 8 倍にしたときの時間の比で確かめる。親を根からたどり直すか、要素ごとに並びの全体を見ると、比が 64 倍以上になる。
//
// req: FR-470
func TestFoldsLongLists(t *testing.T) {
	const small, times = 100, 8
	h := newTestHighlighter(t)
	for _, tt := range []struct {
		name, lang string
		src        func(n int) string
	}{
		{"引数の並び", "go", func(n int) string {
			return "package p\nvar x = f(\n" + strings.Repeat("\tT{\n\t\t1,\n\t},\n", 5*n) + ")"
		}},
		{"JSON の並び", "json", func(n int) string { return "[" + strings.Repeat("{\n\"a\": 1\n},\n", 5*n) + "1]" }},
		{"深い入れ子", "go", func(n int) string {
			return "package p\nvar x = " + strings.Repeat("f(func() {\n", n) + strings.Repeat("})", n)
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			best := func(n int) time.Duration {
				d := parse(t, h, tt.lang, tt.src(n))
				shortest := time.Hour
				for range 5 {
					start := time.Now()
					if folds := allFolds(t, d); len(folds) < n {
						t.Fatalf("範囲が %d 個しか無い", len(folds))
					}
					shortest = min(shortest, time.Since(start))
				}
				return shortest
			}
			if a, b := best(small), best(times*small); b > 4*times*a {
				t.Errorf("大きさを %d 倍にすると、時間が %v から %v になった", times, a, b)
			}
		})
	}
}

// foldDriver は、解析の goroutine と範囲を求める goroutine の仕事を、テストの goroutine で順に行い、送った fold/set を記録する。
type foldDriver struct {
	t       *testing.T
	h       *highlighter
	lang    *language
	text    string
	version ext.Version
	sent    []ext.FoldSetParams
}

// newFoldDriver は、バッファ 1 に Go の text を開いた foldDriver を返す。
func newFoldDriver(t *testing.T, text string) *foldDriver {
	t.Helper()
	return newFoldDriverIn(t, "go", text)
}

// newFoldDriverIn は、バッファ 1 に言語 name の text を開いた foldDriver を返す。
func newFoldDriverIn(t *testing.T, name, text string) *foldDriver {
	t.Helper()
	var lang *language
	if name != "go" {
		lang = parseWith(t, name, "").lang
	}
	f := &foldDriver{t: t, h: newTestHighlighter(t), lang: lang}
	if lang == nil {
		f.lang = f.h.langs[name]
	}
	f.h.log = log.New(io.Discard, "", 0)
	f.h.send = func(ext.DecorationSetParams) error { return nil }
	f.h.folds.send = func(p ext.FoldSetParams) error {
		if err := p.Validate(); err != nil {
			t.Errorf("fold/set: %v", err)
		}
		checkFoldRules(t, p.Folds)
		f.sent = append(f.sent, p)
		return nil
	}
	f.open(text)
	return f
}

// open は、全文 text を解析し直させる。server.Buffer はテストから作れないので、process の全文からの解析の代わりに、同じ知らせを自分で送る
// （process を通る経路は TestServeFolds が確かめる）。
func (f *foldDriver) open(text string) {
	f.version++
	f.text = text
	if d, ok := f.h.docs[1]; ok {
		d.close()
	}
	d := newDocument(f.lang, text, nil)
	f.h.docs[1] = d
	f.h.trees.put(1, f.version, d)
	f.h.folds.parsed(1, f.version, nil, true)
	f.h.folds.update(1)
}

func (f *foldDriver) run(j *job) {
	f.h.process(1, j)
	f.h.folds.update(1)
}

// edit は、編集を 1 つの job で適用する。version は編集ごとに 1 つ進む。
func (f *foldDriver) edit(edits ...ext.Edit) {
	f.t.Helper()
	f.text = applyText(f.text, edits)
	f.version += ext.Version(len(edits))
	f.run(&job{edits: edits, version: f.version})
}

// at は、本文の中で最初に marker が現れる位置から delta バイトの位置を返す。
func (f *foldDriver) at(marker string, delta int) ext.Position {
	f.t.Helper()
	off := strings.Index(f.text, marker)
	if off < 0 {
		f.t.Fatalf("%q が無い", marker)
	}
	head := f.text[:off+delta]
	line := strings.Count(head, "\n")
	return ext.Position{Line: line, Byte: len(head) - strings.LastIndex(head, "\n") - 1}
}

// insert は、marker の直後に text を足す。
func (f *foldDriver) insert(marker, text string) {
	f.t.Helper()
	p := f.at(marker, len(marker))
	f.edit(ext.Edit{Range: ext.Range{Start: p, End: p}, Text: text})
}

// remove は、最初の marker を消す。
func (f *foldDriver) remove(marker string) {
	f.t.Helper()
	f.edit(ext.Edit{Range: ext.Range{Start: f.at(marker, 0), End: f.at(marker, len(marker))}})
}

// typing は、行 line の前に text を 1 文字ずつ打ち、1 文字ごとに解析と一覧を通す。| で囲んだ部分（1 か所まで）は、まとめて打つ。その間に送った一覧が、最初の行の中身が heads の
// どれかである範囲（打つ前の行の数で数える）と食い違わないことを確かめる。食い違う範囲を送ると、閉じてあったその範囲が、開くか、縮むか、広がる。
func (f *foldDriver) typing(line int, text string, heads ...string) {
	f.t.Helper()
	rows := map[string]int{} // 最初の行の中身から、範囲の行の数
	lines := strings.Split(f.text, "\n")
	for _, r := range f.sent[len(f.sent)-1].Folds {
		rows[lines[r.StartLine]] = r.EndLine - r.StartLine
	}
	f.sent = nil
	p := ext.Position{Line: line}
	chars := strings.Split(text, "")
	if parts := strings.Split(text, "|"); len(parts) == 3 {
		chars = slices.Concat(strings.Split(parts[0], ""), parts[1:2], strings.Split(parts[2], ""))
	}
	typed := ""
	for _, c := range chars {
		f.edit(ext.Edit{Range: ext.Range{Start: p, End: p}, Text: c})
		p = endPosition(p, c)
		typed += c
		lines = strings.Split(f.text, "\n")
		for _, s := range f.sent {
			for _, head := range heads {
				start := slices.Index(lines, head)
				if rows[head] == 0 || start < 0 {
					f.t.Fatalf("%q から始まる範囲が無い", head)
				}
				want := ext.FoldRange{StartLine: start, EndLine: start + rows[head]}
				for _, r := range s.Folds {
					if conflictingFolds(want, r) {
						f.t.Errorf("%q まで打つと、%q の範囲 %v と食い違う %v を送った", typed, head, want, r)
					}
				}
			}
		}
		f.sent = nil
	}
}

// take は、前の take の後に送った一覧の、範囲の行（1 から数える「最初-最後」）を返す。送っていなければ「送らない」である。
func (f *foldDriver) take() string {
	f.t.Helper()
	if len(f.sent) > 1 {
		f.t.Errorf("fold/set が %d 回届いた", len(f.sent))
	}
	if len(f.sent) == 0 {
		return "送らない"
	}
	p := f.sent[len(f.sent)-1]
	f.sent = nil
	if p.Version != f.version {
		f.t.Errorf("version = %d, want %d", p.Version, f.version)
	}
	var out []string
	for _, r := range p.Folds {
		out = append(out, fmt.Sprintf("%d-%d", r.StartLine+1, r.EndLine))
	}
	return "[" + strings.Join(out, " ") + "]"
}

func (f *foldDriver) want(why, want string) {
	f.t.Helper()
	if got := f.take(); got != want {
		f.t.Errorf("%s: 送った範囲 = %s, want %s\n%s", why, got, want, f.text)
	}
}

const foldEditSource = "package p\n\nfunc a() {\n\tx()\n}\n\nfunc b() {\n\ty()\n}\n\nfunc c() {\n\tz()\n}"

// TestFoldUpdates は、行の中の入力では同じ一覧を送り直さず、行の数が変わる編集の後は同じ一覧でも送り直し、
// 同じ一覧でも foldResendVersions の版が進んだら送り直すことを確かめる。
//
// req: FR-470
func TestFoldUpdates(t *testing.T) {
	f := newFoldDriver(t, foldEditSource)
	f.want("開いた直後", "[3-5 7-9 11-13]")
	f.insert("x(", "1")
	f.want("行の中の入力", "送らない")
	f.insert("x(1)", "\n\tw()")
	f.want("行を足した", "[3-6 8-10 12-14]")
	// 最初の行を行ごと消して戻すと、一覧は同じだが、本体はその範囲を使わなくなっている。
	p := ext.Position{Line: 2}
	f.edit(ext.Edit{Range: ext.Range{Start: p, End: ext.Position{Line: 3}}}, ext.Edit{Range: ext.Range{Start: p, End: p}, Text: "func a() {\n"})
	f.want("最初の行を消して戻した", "[3-6 8-10 12-14]")
	for range foldResendVersions - 1 {
		f.insert("w(", "1")
	}
	f.want("版が少し進んだ", "送らない")
	f.insert("w(", "1")
	f.want("本体が一覧を捨てうる版だけ進んだ", "[3-6 8-10 12-14]")
	f.open(f.text)
	f.want("全文を受け取り直した", "[3-6 8-10 12-14]")
}

// TestFoldTyping は、正しいコードを 1 文字ずつ打つ間に、上と下にある、打った行を含まない範囲が変わらないことを確かめる
// （PR #806 のレビューの必須 1 の再現 1〜3 と、引用符が下の関数を飲み込む例）。
//
// req: FR-470
func TestFoldTyping(t *testing.T) {
	const card = "export function Card({\n  a,\n  b,\n}: Props) {\n  const c = a + b;\n  use(c);\n  return c;\n}"
	const load = "def load(\n    a,\n    b,\n) -> str:\n    x = a\n    y = b\n    return x + y"
	const loop = "for f in a b; do\n  [ -z \"$f\" ] && continue\n  echo \"$f\"\n  echo 1\ndone"
	for _, tt := range []struct {
		name, lang, src string
		line            int
		text            string
		heads           []string
	}{
		{"複数行の引数の上", "typescript", "import { x } from \"y\";\n\n" + card, 1, "function f(a: string) {\n  return { a: [1] };\n}\n", []string{"export function Card({"}},
		{"複数行の引数の下", "typescript", card + "\n\n" + strings.ReplaceAll(card, "Card", "Last"), 8, "function f(a: string) {\n  return { a: [1] };\n}\n", []string{"export function Card({", "export function Last({"}},
		{"python の関数の上", "python", "import os\n\n\n" + load, 1, "def new(a):\n    return a\n", []string{"def load("}},
		{"python の引用符が下の関数を飲み込む", "python", "def a():\n    x()\n    return 1\n\n\n" + load + "\n\n\n@dec\ndef z():\n    y()\n    return 'b'\n", 3, "Z = f'{a!r}'\n", []string{"def a():", "def load(", "def z():"}},
		{"bash の関数の上", "bash", "x=1\n\n" + loop, 1, "f() {\n  if [ -n \"$1\" ]; then\n    echo 'a'\n  fi\n}\n", []string{"for f in a b; do"}},
		// "cat <" までの木は、次の行の for を読み込み先のファイルの名前とみて、誤りを持たない。このときは範囲が本当に変わるので、
		// << を 1 文字ずつ打つと、for の範囲が変わる（docs/usage.md に書いた残る場面）。
		{"bash のヒアドキュメントの上", "bash", "x=1\n\n" + loop, 1, "cat |<<|EOF\na\nEOF\n", []string{"for f in a b; do"}},
		{"go", "go", foldEditSource, 1, "func n(a int) error {\n\tif a > 0 {\n\t\treturn nil\n\t}\n\treturn e(\"a\")\n}\n", []string{"func a() {", "func b() {", "func c() {"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFoldDriverIn(t, tt.lang, tt.src)
			f.typing(tt.line, tt.text, tt.heads...)
			if f.h.docs[1].tree.RootNode().HasError() {
				t.Errorf("打ち終えたコードに誤りがある。確かめになっていない\n%s", f.text)
			}
		})
	}
}

// TestFoldGuesses は、構文木に誤りがある間に求めた範囲を、予想と比べて送るかを決める規則を確かめる。
// 段ごとに、求めた範囲（1 から数える「最初-最後」。前に ok を書いた段は構文木に誤りが無く、new を書いた段と最初の段は全文を受け取った直後である）と、その前の編集の行（1 から数える。0 は編集なし）を与える。
//
// req: FR-470
func TestFoldGuesses(t *testing.T) {
	type step struct {
		edited     int
		found, out string
	}
	for _, tt := range []struct {
		name  string
		steps []step
	}{
		{"同じ範囲と、食い違わない新しい範囲は送る", []step{{0, "5-20", "5-20"}, {30, "5-20 7-9 22-25", "5-20 7-9 22-25"}}},
		{"縮んだ範囲を送らない", []step{{0, "5-20", "5-20"}, {30, "5-8", ""}, {30, "5-20", "5-20"}}},
		{"広がった範囲を送らない", []step{{0, "5-20", "5-20"}, {30, "5-60", ""}}},
		{"入れ子にならずに重なる範囲を送らない", []step{{0, "5-20", "5-20"}, {30, "3-10", ""}, {30, "10-25", ""}, {30, "3-25", "3-25"}}},
		// 消えていた範囲の予想を残さないと、2 段目の後の、縮んだ範囲を送ってしまう。
		{"消えた範囲の予想を残す", []step{{0, "5-20 30-40", "5-20 30-40"}, {50, "30-40", "30-40"}, {50, "5-8 30-40", "30-40"}, {50, "5-20 30-40", "5-20 30-40"}}},
		{"送らなかった範囲の予想を残す", []step{{0, "5-20", "5-20"}, {30, "5-8", ""}, {30, "5-9", ""}}},
		{"範囲の中を編集したら、新しい終わりを送る", []step{{0, "5-20", "5-20"}, {6, "5-12", "5-12"}}},
		// 見出しの行を打ち直す間に現れた断片（7-25）は、何回続けて現れても、戻った範囲を止めない。
		{"誤りのある木で初めて現れた範囲は、ほかの範囲を止めない", []step{{0, "30-40", "30-40"}, {5, "7-25 30-40", "7-25 30-40"}, {5, "7-25 30-40", "7-25 30-40"}, {5, "5-20 30-35", "5-20"}}},
		{"誤りの無い木では、触れていない予想と食い違う範囲も送り、予想を替える", []step{{0, "5-20", "5-20"}, {30, "ok 5-8", "5-8"}, {30, "5-20", ""}}},
		{"誤りの無い木に現れない範囲の予想を残す", []step{{0, "5-20", "5-20"}, {30, "ok 30-40", "30-40"}, {30, "5-20 30-40", "5-20 30-40"}, {30, "5-8 30-40", "30-40"}}},
		{"全文を受け取り直したら、前の予想を捨て、すべて送る", []step{{0, "5-20", "5-20"}, {0, "new 5-8 30-40", "5-8 30-40"}, {50, "5-8 30-35", "5-8"}, {0, "new 50-60", "50-60"}, {50, "30-45", "30-45"}}},
		{"見出しの行の編集も、範囲に触れる", []step{{0, "5-20", "5-20"}, {5, "5-12", "5-12"}}},
		{"最後の行の編集も、範囲に触れる", []step{{0, "5-20", "5-20"}, {20, "5-30", "5-30"}}},
		{"すぐ下の行の編集は、範囲に触れない", []step{{0, "5-20", "5-20"}, {21, "5-30", ""}}},
		{"確かめた後は、前の編集を忘れる", []step{{0, "5-20", "5-20"}, {6, "5-20", "5-20"}, {30, "5-12", ""}}},
		{"触れたことは、確かめるまで忘れない", []step{{0, "5-20", "5-20"}, {6, "", ""}, {30, "5-12", "5-12"}}},
		{"触れた外側の範囲は変え、触れていない中の範囲は残す", []step{{0, "2-40 5-20 25-30", "2-40 5-20 25-30"}, {22, "2-60 5-8 25-30", "2-60 25-30"}, {22, "2-60 5-20 25-30", "2-60 5-20 25-30"}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			b := &foldBuffer{}
			for i, s := range tt.steps {
				found, clean := strings.CutPrefix(s.found, "ok ")
				found, fresh := strings.CutPrefix(found, "new ")
				set := foldSet{broken: !clean}
				for _, x := range strings.Fields(found) {
					var r ext.FoldRange
					if _, err := fmt.Sscanf(x, "%d-%d", &r.StartLine, &r.EndLine); err != nil {
						t.Fatal(err)
					}
					r.StartLine--
					set.ranges = append(set.ranges, r)
				}
				var edits []lineEdit
				if s.edited > 0 {
					p := ext.Position{Line: s.edited - 1, Byte: 1}
					edits = append(edits, lineEdit{start: p, end: p, newEnd: ext.Position{Line: p.Line, Byte: 2}})
				}
				var got []string
				for _, r := range b.accept(set, edits, i == 0 || fresh) {
					got = append(got, fmt.Sprintf("%d-%d", r.StartLine+1, r.EndLine))
				}
				if out := strings.Join(got, " "); out != s.out {
					t.Errorf("%d 段目: 送る範囲 = %q, want %q", i+1, out, s.out)
				}
			}
			if list := b.accept(foldSet{ranges: []ext.FoldRange{{StartLine: 4, EndLine: 7}}}, nil, false); len(list) != 1 {
				t.Errorf("構文木に誤りが無いのに、範囲を送らない: %v", list)
			}
		})
	}
}

// TestFoldBroken は、入力の途中で構文木が崩れたときに、ほかの関数の範囲を変えず、範囲の無い空の一覧を送らず、直ったら送ることを確かめる。
//
// req: FR-470
func TestFoldBroken(t *testing.T) {
	t.Run("閉じていない関数を足す", func(t *testing.T) {
		f := newFoldDriver(t, foldEditSource)
		f.typing(1, "func n() {\n", "func a() {", "func b() {", "func c() {")
		f.insert("func n() {", "\n}")
		f.want("閉じた", "[2-3 5-7 9-11 13-15]")
	})
	t.Run("範囲が 1 つも取れない", func(t *testing.T) {
		f := newFoldDriver(t, foldEditSource)
		f.take()
		f.insert("package p\n", "/*")
		f.want("閉じていないコメント", "送らない")
		f.insert("z()\n}", "\n// */")
		f.want("後ろの */ と組になったコメント", "送らない")
	})
	t.Run("範囲が無いのが確か", func(t *testing.T) {
		f := newFoldDriver(t, "package p\n\nfunc a() {\n\tx()\n}")
		f.take()
		f.edit(ext.Edit{Range: ext.Range{Start: ext.Position{Line: 2}, End: ext.Position{Line: 4, Byte: 1}}})
		f.want("関数を消した", "[]")
		f.insert("package p", "q")
		f.want("空のまま", "送らない")
	})
	t.Run("開いたときから誤りのある範囲", func(t *testing.T) {
		f := newFoldDriver(t, "package p\n\nfunc a() {\n\tx(]\n\ty()\n}\n\nfunc b() {\n\ty()\n}")
		f.want("開いた直後は送る", "[3-6 8-10]")
		f.insert("package p\n", "\n")
		f.want("上に行を足した", "[4-7 9-11]")
		f.insert("x(]", "\n\tw()")
		f.want("中に行を足した", "[4-8 10-12]")
		f.insert("w()\n\ty()\n}", "\n// c")
		f.want("最後の行の下に行を足した", "[4-8 11-13]")
		f.insert("y()", "\n}\n\nfunc n() {")
		f.want("中に閉じ括弧を足した", "[4-8 10-11 14-16]")
	})
	t.Run("誤りのある範囲を消して戻す", func(t *testing.T) {
		const fn = "func a() {\n\tx(]\n\ty()\n}\n"
		f := newFoldDriver(t, "package p\n\n"+fn+"\nfunc b() {\n\ty()\n}")
		f.want("開いた直後", "[3-6 8-10]")
		for _, text := range []string{fn, "func a() {\n"} {
			f.remove(text)
			f.sent = nil
			f.insert("package p\n\n", text)
			f.want("消して戻した", "[3-6 8-10]")
		}
	})
}

// TestFoldDrop は、文法を持たない種類に変わったら空の一覧を送り、閉じたバッファには送らないことを確かめる。
//
// req: FR-470
func TestFoldDrop(t *testing.T) {
	f := newFoldDriver(t, foldEditSource)
	f.take()
	f.version++
	f.run(&job{drop: true, clear: true, version: f.version})
	f.want("種類が変わった", "[]")
	f.open(foldEditSource)
	f.want("戻した", "[3-5 7-9 11-13]")
	f.run(&job{drop: true})
	f.want("閉じた", "送らない")
	if n := len(f.h.folds.bufs); n != 0 {
		t.Errorf("閉じたバッファの状態が %d 個残った", n)
	}
}

// connectFolds は、highlighter の Server を動かし、受け取った fold/set の通り道と一緒に返す。
func connectFolds(t *testing.T) (*rpc.Conn, <-chan ext.FoldSetParams) {
	t.Helper()
	folds := make(chan ext.FoldSetParams, 1024)
	conn, _, _, _ := connectWithProgress(t, func(h *highlighter) { h.log = log.New(io.Discard, "", 0) }, nil, func(n *rpc.Notification) {
		if n.Method != ext.MethodFoldSet {
			return
		}
		var p ext.FoldSetParams
		if err := json.Unmarshal(n.Params, &p); err != nil {
			t.Errorf("fold/set: %v", err)
		}
		folds <- p
	})
	return conn, folds
}

// receiveFolds は、version の fold/set が届くまで待って返す。
func receiveFolds(t *testing.T, folds <-chan ext.FoldSetParams, version ext.Version, timeout time.Duration) ext.FoldSetParams {
	t.Helper()
	deadline := time.After(timeout)
	for {
		select {
		case p := <-folds:
			if p.Version == version {
				return p
			}
		case <-deadline:
			t.Fatalf("version %d の fold/set が届かない", version)
		}
	}
}

// TestServeFolds は、本体の役から buffer/open、buffer/change を送ると fold/set が届き、文法を持たない種類で開き直すと空の一覧が届くことを確かめる。
//
// req: FR-470
func TestServeFolds(t *testing.T) {
	conn, folds := connectFolds(t)
	notify := func(method string, params any) {
		t.Helper()
		if err := conn.Notify(method, params); err != nil {
			t.Fatal(err)
		}
	}
	notify(ext.MethodBufferOpen, ext.BufferOpenParams{Buffer: 1, Version: 1, FileType: "go", Text: foldEditSource})
	want := []ext.FoldRange{{StartLine: 2, EndLine: 5}, {StartLine: 6, EndLine: 9}, {StartLine: 10, EndLine: 13}}
	if p := receiveFolds(t, folds, 1, testTimeout); p.Buffer != 1 || !slices.Equal(p.Folds, want) {
		t.Errorf("開いた後 = %+v, want %v", p, want)
	}
	at := ext.Position{Line: 3, Byte: 4}
	notify(ext.MethodBufferChange, ext.BufferChangeParams{Buffer: 1, FromVersion: 1, ToVersion: 2, Edits: []ext.Edit{{Range: ext.Range{Start: at, End: at}, Text: "\n\ty()"}}})
	want = []ext.FoldRange{{StartLine: 2, EndLine: 6}, {StartLine: 7, EndLine: 10}, {StartLine: 11, EndLine: 14}}
	if p := receiveFolds(t, folds, 2, testTimeout); !slices.Equal(p.Folds, want) {
		t.Errorf("行を足した後 = %+v, want %v", p, want)
	}
	notify(ext.MethodBufferOpen, ext.BufferOpenParams{Buffer: 1, Version: 3, FileType: "text", Text: "a"})
	if p := receiveFolds(t, folds, 3, testTimeout); p.Folds == nil || len(p.Folds) != 0 {
		t.Errorf("種類が変わった後 = %+v, want 空の一覧", p)
	}
}

// TestServeFoldsLarge は、大きい JSON で範囲を求めている間も ping に応え、入力が続いた後に、最後のバージョンの一覧が届くことを確かめる。
//
// req: FR-470
func TestServeFoldsLarge(t *testing.T) {
	conn, folds := connectFolds(t)
	text := "[\n" + strings.Repeat("{\n\"a\": 1\n},\n", 20000) + "1\n]"
	if err := conn.Notify(ext.MethodBufferOpen, ext.BufferOpenParams{Buffer: 1, Version: 1, FileType: "json", Text: text}); err != nil {
		t.Fatal(err)
	}
	var longest time.Duration
	v := ext.Version(1)
	for range 20 {
		p := ext.Position{Line: 1}
		if err := conn.Notify(ext.MethodBufferChange, ext.BufferChangeParams{Buffer: 1, FromVersion: v, ToVersion: v + 1, Edits: []ext.Edit{{Range: ext.Range{Start: p, End: p}, Text: "1,\n"}}}); err != nil {
			t.Fatal(err)
		}
		v++
		longest = max(longest, ping(t, conn))
		time.Sleep(20 * time.Millisecond)
	}
	if p := receiveFolds(t, folds, v, bigTimeout); len(p.Folds) != 20001 || p.Folds[1].StartLine != 21 {
		t.Errorf("最後の一覧の範囲 = %d 個, 2 つ目 = %+v", len(p.Folds), p.Folds[min(1, len(p.Folds)-1)])
	}
	t.Logf("ping の最大 = %v", longest)
}

// TestLineEditShift は、範囲を編集に合わせてずらす規則を確かめる。
func TestLineEditShift(t *testing.T) {
	pos := func(line, b int) ext.Position { return ext.Position{Line: line, Byte: b} }
	r := ext.FoldRange{StartLine: 5, EndLine: 9}
	for _, tt := range []struct {
		name string
		e    lineEdit
		want string
	}{
		{"上に足す", lineEdit{pos(2, 0), pos(2, 0), pos(4, 0), false}, "7-11"},
		{"最初の行の前に足す", lineEdit{pos(5, 0), pos(5, 0), pos(6, 0), false}, "6-10"},
		{"直前の行の行末に足す", lineEdit{pos(4, 3), pos(4, 3), pos(5, 2), true}, "6-10"},
		{"最初の行の中で分ける", lineEdit{pos(5, 3), pos(5, 3), pos(6, 0), false}, "5-10"},
		{"中に足す", lineEdit{pos(6, 0), pos(6, 0), pos(9, 0), false}, "5-12"},
		{"中の行を消す", lineEdit{pos(6, 0), pos(8, 0), pos(6, 0), false}, "5-7"},
		{"最後の行の行末に足す", lineEdit{pos(8, 1), pos(8, 1), pos(9, 4), true}, "5-9"},
		{"最後の行の途中に足す", lineEdit{pos(8, 1), pos(8, 1), pos(9, 0), false}, "5-10"},
		{"下に足す", lineEdit{pos(9, 0), pos(9, 0), pos(10, 0), false}, "5-9"},
		{"最初の行を行ごと消す", lineEdit{pos(5, 0), pos(6, 0), pos(5, 0), false}, "5-8"},
		{"上から最初の行の途中まで消す", lineEdit{pos(3, 1), pos(5, 0), pos(3, 1), false}, "3-7"},
		{"上から最初の行を越えて消す", lineEdit{pos(3, 0), pos(6, 0), pos(3, 0), false}, "無し"},
		{"全体を消す", lineEdit{pos(5, 0), pos(9, 0), pos(5, 0), false}, "無し"},
		{"後ろの半分から下を消す", lineEdit{pos(7, 0), pos(12, 0), pos(7, 0), false}, "5-7"},
		{"後ろの行の途中から下を消す", lineEdit{pos(7, 2), pos(12, 0), pos(7, 2), false}, "5-8"},
	} {
		got := "無し"
		if s, ok := tt.e.shift(r); ok {
			got = fmt.Sprintf("%d-%d", s.StartLine, s.EndLine)
		}
		if got != tt.want {
			t.Errorf("%s: %s, want %s", tt.name, got, tt.want)
		}
	}
}

// TestLineEditTouches は、編集が範囲の行に触れたとみなす規則を確かめる。範囲の前への挿入と、最後の行の下へ行を足す挿入は、触れたとしない。
func TestLineEditTouches(t *testing.T) {
	pos := func(line, b int) ext.Position { return ext.Position{Line: line, Byte: b} }
	r := ext.FoldRange{StartLine: 5, EndLine: 9}
	for _, tt := range []struct {
		name string
		e    lineEdit
		want bool
	}{
		{"上の行の中", lineEdit{pos(4, 0), pos(4, 3), pos(4, 1), true}, false},
		{"最初の行の前に行を足す", lineEdit{pos(5, 0), pos(5, 0), pos(6, 0), false}, false},
		{"最初の行の行頭に字を足す", lineEdit{pos(5, 0), pos(5, 0), pos(5, 4), false}, true},
		{"最初の行の中", lineEdit{pos(5, 2), pos(5, 3), pos(5, 2), false}, true},
		{"中の行", lineEdit{pos(7, 0), pos(7, 0), pos(7, 1), false}, true},
		{"最後の行の行末に字を足す", lineEdit{pos(8, 1), pos(8, 1), pos(8, 2), true}, true},
		{"最後の行の行末に行を足す", lineEdit{pos(8, 1), pos(8, 1), pos(9, 4), true}, false},
		{"最後の行の途中で行を分ける", lineEdit{pos(8, 1), pos(8, 1), pos(9, 0), false}, true},
		{"下の行の行頭", lineEdit{pos(9, 0), pos(9, 0), pos(9, 1), false}, false},
		{"上から範囲の中まで消す", lineEdit{pos(3, 0), pos(7, 0), pos(3, 0), false}, true},
		{"上の行だけを消す", lineEdit{pos(3, 0), pos(5, 0), pos(3, 0), false}, false},
	} {
		if got := tt.e.touches(r); got != tt.want {
			t.Errorf("%s: touches = %v, want %v", tt.name, got, tt.want)
		}
	}
}
