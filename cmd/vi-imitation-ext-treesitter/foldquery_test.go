package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"log"
	"math/rand/v2"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	sitter "github.com/tree-sitter/go-tree-sitter"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/rpc"
	"github.com/piplupflipper/vi-imitation/internal/tsparser"
)

// checkFoldTexts は、d の折りたためる範囲（foldTexts の形）が want と一致し、fold/set の決まりに合うことを確かめる。
func checkFoldTexts(t *testing.T, d *document, want []string) {
	t.Helper()
	folds := allFolds(t, d)
	if got := foldTexts(d, folds); !slices.Equal(got, want) {
		t.Errorf("範囲 =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	checkFoldRules(t, folds)
}

// jsxFoldSource と jsxFolds は、JSX の要素を含むソースと、その範囲である。tsx と javascript の両方で使う。
const jsxFoldSource = `const A = () => <div>
  x
</div>;
export function App() {
  return (
    <div style={{
      a: 1,
    }}>
      <>
        <b>1</b>
      </>
      <Foo
        a={1}
        b={() => {
          x();
        }}
      />
      {ok ? (
        <a>
          1
        </a>
      ) : (
        <b>
          2
        </b>
      )}
    </div>
  );
}`

var jsxFolds = []string{
	"const A = () => <div>..</div>;", "export function App() {..}", "return (..);", "<div style={{..</div>", "<>..</>", "<Foo../>", "b={() => {..}}",
	"{ok ? (..)}", "<a>..</a>", "<b>..</b>",
}

// TestFoldQueries は、括弧で閉じない書き方が、同梱の折りたたみのクエリで、言語ごとに折りたためる範囲になることを確かめる。
//
// req: FR-511
func TestFoldQueries(t *testing.T) {
	for _, tt := range []struct {
		name, lang, src string
		want            []string
	}{
		{"入れ子の対と並び", "yaml", "services:\n  web:\n    image: a\n    ports:\n      - \"80\"\n      - \"81\"\n  db:\n    cmd: |\n      a\n\n      b\n    env: [1,\n      2]\n    list:\n      - name: x\n        path: y\n      - z\n---\na: 1", []string{
			"services:..- z", "web:..- \"81\"", "ports:..- \"81\"", "db:..- z", "cmd: |..b", "env: [1,..2]", "list:..- z", "- name: x..path: y",
		}},
		{"テーブルと複数行の配列", "toml", "title = \"x\"\n\n[server]\na = 1\nb = 2\n\n[client]\nc = 3\nd = [\n  1,\n  2,\n]\n\n[[items]]\nn = 1\n[empty]", []string{
			"[server]..b = 2", "[client]..]", "d = [..]", "[[items]]..n = 1",
		}},
		{"要素", "html", "<html>\n  <head>\n    <style>\n      a { b: c }\n    </style>\n    <script>\n      f();\n    </script>\n    <meta\n      a=\"1\">\n  </head>\n  <body>\n    <ul>\n      <li>1</li>\n    </ul>\n    <img\n      src=\"a\"\n    />\n  </body>\n</html>", []string{
			"<html>..</html>", "<head>..</head>", "<style>..</style>", "<script>..</script>", "<meta..a=\"1\">", "<body>..</body>", "<ul>..</ul>", "<img../>",
		}},
		// 閉じのタグを省いた <p> は、次の <p> か </body> の手前の行までで、その行を含まない。
		{"閉じのタグの無い要素", "html", "<body>\n  <p>a\n    b\n  <p>c\n    d\n\n</body>", []string{"<body>..</body>", "<p>a..b", "<p>c..d"}},
		{"1 行を分け合う要素", "html", "<b>\n1\n\n</b><i>\n2\n</i>", []string{"<b>..1", "</b><i>..</i>"}},
		{"JSX", "tsx", jsxFoldSource, jsxFolds},
		{"JSX", "javascript", jsxFoldSource, jsxFolds},
		{"節", "ini", "g = 1\n\n[a]\nx = 1\ny = 2\n\n; c\n[b]\nz = 3\n[c]\n[d]\nw = 4", []string{"[a]..y = 2", "[b]..z = 3", "[d]..w = 4"}},
		{"ルールと define", "make", "ifeq ($(X),1)\nY := 1\nendif\n\nall: a \\\n  b\n\techo 1\n\techo 2\n\n# c\nb:\n\techo 3\n\ndefine Z\na\nendef", []string{
			"ifeq ($(X),1)..endif", "all: a \\..echo 2", "b:..echo 3", "define Z..endef",
		}},
		// 文法は、ルールの後の ifeq を、間に空行があっても、ルールのレシピの中に入れる。
		{"ルールの後の ifeq", "make", "b:\n\techo 3\n\nifeq ($(X),1)\nY := 1\nendif\n\nZ := 1", []string{"b:..endif", "ifeq ($(X),1)..endif"}},
		{"複数行の命令", "dockerfile", "FROM a AS x\nRUN a && \\\n  # c\n  b\n\nENV A=1 \\\n    B=2\nRUN <<EOF\na\nEOF\nCMD [\"a\", \\\n  \"b\"]\nFROM b\nCOPY a b", []string{
			"RUN a && \\..b", "ENV A=1 \\..B=2", "RUN <<EOF..EOF", "CMD [\"a\", \\..\"b\"]",
		}},
	} {
		t.Run(tt.lang+"/"+tt.name, func(t *testing.T) {
			checkFoldTexts(t, parseWith(t, tt.lang, tt.src), tt.want)
		})
	}
}

// TestFoldQueryEnds は、範囲の終わりの空行と、範囲の最初の行より深く字下げしていないコメント（次のまとまりの説明）を範囲に含めないことを確かめる。
// 深く字下げしたコメントと、文字列の中の # の行は、範囲の中身である。
//
// req: FR-511
func TestFoldQueryEnds(t *testing.T) {
	for _, tt := range []struct {
		name, lang, src string
		want            []string
	}{
		{"対の後の空行とコメント", "yaml", "a:\n  b:\n    - 1\n    - 2\n    # 2 の後\n\n  # c の説明\n  # 2 行目\n\n  c:\n    d: 1\n# 終わり\n", []string{
			"a:..d: 1", "b:..# 2 の後", "c:..d: 1",
		}},
		{"複数行の文字列の中の #", "yaml", "a:\n  b: |\n   x\n   # y\n", []string{"a:..# y", "b: |..# y"}},
		{"テーブルの後のコメントと、文字列の中の #", "toml", "[a]\nb = 1 # x\n# c = 2\n\n# d の説明\n[d]\ne = '''\n# f\n#'''\n\n# 終わり", []string{"[a]..b = 1 # x", "[d]..#'''"}},
		// 鍵の無いテーブルは、見出しの括弧のためにまとまりにもなる。その範囲は次のテーブルの説明を含むので、使わない。
		{"中身の無いテーブルの後のコメント", "toml", "[a]\n# b の説明\n[b]\nx = 1\n\n# c の説明\n[c]\n\n# d1\n# d2\n[d]\ny = 1", []string{"[b]..x = 1", "[d]..y = 1"}},
		{"同じ行から始まる配列は別のまとまり", "toml", "x = [\n  1,\n]\n# a の説明\n[a]\ny = [\n  1,\n]", []string{"x = [..]", "[a]..]", "y = [..]"}},
		{"空白だけの行", "make", "a:\n\tb\n\t\n  \nc:\n\td\n\te", []string{"a:..b", "c:..e"}},
	} {
		t.Run(tt.lang+"/"+tt.name, func(t *testing.T) {
			checkFoldTexts(t, parseWith(t, tt.lang, tt.src), tt.want)
		})
	}
}

// TestBundledFolds は、折りたたみのクエリを同梱する言語が、FR-511 に並べたものだけであることを確かめる。
// ほかの言語（Go、JSON、Python、bash など）はクエリを持たないので、範囲は構文木の形だけで決まる（TestFolds、TestFoldsLanguages、TestFoldsMatchBlockObject）。
//
// req: FR-511
func TestBundledFolds(t *testing.T) {
	files, err := fs.Glob(queryFS, "queries/*/folds.scm")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range files {
		got = append(got, filepath.Base(filepath.Dir(f)))
	}
	if want := []string{"dockerfile", "html", "ini", "javascript", "make", "toml", "tsx", "yaml"}; !slices.Equal(got, want) {
		t.Errorf("折りたたみのクエリを同梱する言語 = %v, want %v", got, want)
	}
	for name, l := range newTestHighlighter(t).langs {
		if l.folds != nil {
			t.Errorf("同梱の言語 %s が折りたたみのクエリを持つ", name)
		}
	}
	for _, name := range []string{"python", "bash", "typescript"} {
		if parseWith(t, name, "").lang.folds != nil {
			t.Errorf("%s が折りたたみのクエリを持つ", name)
		}
	}
}

// withFoldQuery は、同梱の JSON の文法に折りたたみのクエリ query を付けて text を解析した document を返す。
func withFoldQuery(t *testing.T, query, text string) *document {
	t.Helper()
	d := parse(t, newTestHighlighter(t), "json", text)
	q, err := newFoldQuery(d.lang.grammar, []byte(query))
	if err != nil {
		t.Fatal(err)
	}
	d.lang.folds = q
	return d
}

// TestFoldQueryPatterns は、利用者が書くクエリの、複数のノードをつなぐパターン、述語、範囲どうしが食い違うパターンの扱いを確かめる。
//
// req: FR-511
func TestFoldQueryPatterns(t *testing.T) {
	const src = "// a\n// b\n// c\n{\n  \"x\": {\n    \"p\": 1\n  },\n  \"y\": 2,\n  \"z\": [\n    3,\n    4\n  ],\n  \"w\": 5\n}"
	shape := []string{"{..}", "\"x\": {..},", "\"z\": [..],"}
	for _, tt := range []struct {
		name, query string
		want        []string
	}{
		{"複数のノードを 1 つの範囲にする", "(comment)+ @fold", append([]string{"// a..// c"}, shape...)},
		{"ほかの名前のキャプチャは範囲にしない", "(object) @other (comment) @fold", shape},
		{"述語に合うものだけ", "((pair key: (string) @_k) @fold (#eq? @_k \"\\\"x\\\"\"))", shape},
		// x から z までと、y から w までの範囲が食い違う。始まりの行が前の x からの範囲を残す。x からのまとまりは、外側の範囲に入る。
		{"食い違う範囲は、後ろのものを捨てる", "(object (pair) @fold . (pair) @fold . (pair) @fold)", []string{"{..}", "\"x\": {..],", "\"z\": [..],"}},
		{"同じ範囲を重ねない", "(document (object) @fold) (object (pair) @fold)", shape},
	} {
		t.Run(tt.name, func(t *testing.T) {
			checkFoldTexts(t, withFoldQuery(t, tt.query, src), tt.want)
		})
	}
}

// TestNestedFolds は、まとまりの範囲と、無作為なクエリの範囲を合わせても、まとまりの範囲がすべて残り、
// 残った範囲のどの 2 つも、入れ子になるか、1 つの行だけを分け合うか、重ならないことを確かめる。
//
// req: FR-511
func TestNestedFolds(t *testing.T) {
	r := rand.New(rand.NewPCG(997, 1)) //nolint:gosec // 再現できる無作為な範囲を作るためで、暗号の用途ではない
	crosses := func(a, b ext.FoldRange) bool {
		if a.StartLine > b.StartLine {
			a, b = b, a
		}
		return a.StartLine < b.StartLine && b.StartLine+1 < a.EndLine && a.EndLine < b.EndLine
	}
	dropped := 0
	for range 2000 {
		var cands []foldCandidate
		var blocks []ext.FoldRange
		for range 2 + r.IntN(8) {
			start := r.IntN(20)
			c := foldCandidate{FoldRange: ext.FoldRange{StartLine: start, EndLine: start + 2 + r.IntN(12)}, query: r.IntN(2) == 0}
			if !c.query {
				// まとまりの範囲どうしは食い違わない。
				if slices.ContainsFunc(blocks, func(b ext.FoldRange) bool { return crosses(b, c.FoldRange) }) {
					continue
				}
				blocks = append(blocks, c.FoldRange)
			}
			cands = append(cands, c)
		}
		all := slices.Clone(cands)
		got := nestedFolds(cands)
		for _, b := range blocks {
			if !slices.Contains(got, b) {
				t.Fatalf("%v から %v を求め、まとまりの範囲 %v を失った", all, got, b)
			}
		}
		for i, a := range got {
			for _, b := range got[i+1:] {
				if crosses(a, b) {
					t.Fatalf("%v から %v を求め、%v と %v が食い違う", all, got, a, b)
				}
			}
		}
		dropped += len(all) - len(got)
	}
	if dropped == 0 {
		t.Error("食い違う範囲が 1 つも無い。確かめになっていない")
	}
}

// TestNewFoldQueryErrors は、誤ったクエリを、理由を付けて断ることを確かめる。
//
// req: FR-511
func TestNewFoldQueryErrors(t *testing.T) {
	grammar := newTestHighlighter(t).langs["json"].grammar
	for _, tt := range []struct{ query, want string }{
		{"(block_mapping_pair) @fold", "block_mapping_pair"},
		{"(object @fold", "Invalid syntax"},
		{"(object) @folds", "@fold のキャプチャが無い"},
		{"", "@fold のキャプチャが無い"},
		{"((string) @fold (#match? @fold \"(\"))", "Invalid regex"},
	} {
		if q, err := newFoldQuery(grammar, []byte(tt.query)); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("newFoldQuery(%q) = %v, %v, want %q を含む誤り", tt.query, q, err, tt.want)
		}
	}
}

// TestFoldQueryTyping は、括弧で閉じない言語で、正しいコードを 1 文字ずつ打つ間に、上と下にある、打った行を含まない範囲が変わらないことを確かめる。
//
// req: FR-511
func TestFoldQueryTyping(t *testing.T) {
	// 要素を 1 つ打つ間の崩れた木では、下の <Foo の途中から、最後の </div> までが 1 つの要素になることがある。
	const jsx = "export function A() {\n  return (\n    <main>\n      <ul>\n        <li>1</li>\n        <li>2</li>\n      </ul>\n\n      <Foo\n        a={1}\n        b=\"c\"\n      />\n" +
		"      <ol>\n        <li>3</li>\n      </ol>\n      <div className=\"a\">\n        <p>\n          a\n        </p>\n      </div>\n    </main>\n  );\n}"
	jsxHeads := []string{"      <ul>", "      <Foo", "      <ol>", "      <div className=\"a\">"}
	const jsxTyped = "      <Bar a={b} c=\"d\">\n        {x.map((y) => (\n          <i key={y}>{y}</i>\n        ))}\n      </Bar>\n"
	for _, tt := range []struct {
		lang, src string
		line      int
		text      string
		heads     []string
	}{
		{"yaml", "s:\n  a:\n    b: \"1\"\n    c: 2\n\n  d:\n    - \"3\"\n    - 4", 4, "  n:\n    k: \"v\"\n    l: |\n      x\n    m: {a: 1}\n", []string{"  a:", "  d:"}},
		{"toml", "[a]\nb = \"1\"\nc = 2\n\n[d]\ne = [\n  1,\n]", 3, "[[n]]\nk = \"v\"\nl = [\n  1,\n]\n", []string{"[a]", "[d]", "e = ["}},
		{"html", "<body>\n<ul>\n  <li>1</li>\n</ul>\n\n<div>\n  <b>2</b>\n</div>\n</body>", 4, "<section class=\"a\">\n  <p>x</p>\n  <img src='a'>\n</section>\n", []string{"<ul>", "<div>"}},
		{"tsx", jsx, 7, jsxTyped, jsxHeads},
		{"javascript", jsx, 7, jsxTyped, jsxHeads},
		{"ini", "[a]\nb = 1\nc = 2\n\n[d]\ne = 3\nf = 4", 3, "[n]\nk = \"v\"\n; c\n", []string{"[a]", "[d]"}},
		{"make", "a:\n\tb\n\tc\n\nd:\n\te\n\tf", 3, "n: a \\\n  b\n\t@echo \"$(X)\"\n", []string{"a:", "d:"}},
		{"dockerfile", "FROM a\nRUN b \\\n  c\n\nRUN d \\\n  e", 3, "COPY --from=x a b\nRUN f \\\n  g\n", []string{"RUN b \\", "RUN d \\"}},
	} {
		t.Run(tt.lang, func(t *testing.T) {
			f := newFoldDriverIn(t, tt.lang, tt.src)
			f.typing(tt.line, tt.text, tt.heads...)
			if f.h.docs[1].broken() {
				t.Errorf("打ち終えたコードに誤りがある。確かめになっていない\n%s", f.text)
			}
		})
	}
}

// TestFoldQueryGrows は、閉じの行を持たない範囲の最後に行を足すと、範囲が広がることを確かめる。INI、Make、Dockerfile の文法は最後の行の改行を求めるので、
// 末尾の改行を含まない全文の構文木は、正しいファイルでも誤りを持つ。それを誤りとみなすと、広がった範囲を送らない（document.broken）。
//
// req: FR-511
func TestFoldQueryGrows(t *testing.T) {
	for _, tt := range []struct{ lang, src, marker, text, before, after string }{
		{"ini", "[a]\nb = 1\n\n[c]\nd = 2", "b = 1", "\ne = 3", "[1-2 4-5]", "[1-3 5-6]"},
		{"make", "a:\n\tb\n\nc:\n\td\n\te", "\tb", "\n\tf", "[1-2 4-6]", "[1-3 5-7]"},
		{"dockerfile", "RUN a \\\n  b\n\nRUN c \\\n  d", "  b", " \\\n  e", "[1-2 4-5]", "[1-3 5-6]"},
		{"toml", "[a]\nb = 1\n\n[c]\nd = 2", "b = 1", "\ne = 3", "[1-2 4-5]", "[1-3 5-6]"},
		{"yaml", "a:\n  b: 1\n\nc:\n  d: 2", "b: 1", "\n  e: 3", "[1-2 4-5]", "[1-3 5-6]"},
	} {
		t.Run(tt.lang, func(t *testing.T) {
			f := newFoldDriverIn(t, tt.lang, tt.src)
			f.want("開いた直後", tt.before)
			f.insert(tt.marker, tt.text)
			f.want("最後に行を足した", tt.after)
		})
	}
}

// TestFoldQueryBroken は、全文の終わりの改行が足りないだけの構文木を誤りが無いとみなし、ほかの誤りは誤りとみなすことを確かめる。
//
// req: FR-511
func TestFoldQueryBroken(t *testing.T) {
	for _, tt := range []struct {
		lang, src string
		want      bool
	}{
		{"ini", "[a]\nb = 1", false},
		{"ini", "[a\nb = 1", true},
		{"make", "a:\n\tb\n\tc", false},
		{"make", "a:\n\tb\n\nifeq (a,b)\nc := 1", true},
		{"dockerfile", "FROM a\nRUN b", false},
		{"dockerfile", "FROM\nRUN c", true},
		{"tsx", "function f() {\n  a();", true},
		{"html", "<a>\n</b", true},
		{"yaml", "a: [1", true},
		{"yaml", "a: 1", false},
	} {
		if d := parseWith(t, tt.lang, tt.src); d.broken() != tt.want {
			t.Errorf("%s %q: broken = %v, want %v\n%s", tt.lang, tt.src, d.broken(), tt.want, d.tree.RootNode().ToSexp())
		}
	}
}

// TestFoldQueryLong は、大きいファイルと深い入れ子で、クエリの範囲を含めた列挙の時間が大きさにほぼ比例することを、大きさを 8 倍にしたときの時間の比で
// 確かめる。範囲ごとに構文木の全体か、並びの全体を見ると、比が 64 倍以上になる。取り消すと、途中でやめることも確かめる。
//
// req: FR-511
func TestFoldQueryLong(t *testing.T) {
	const small, times = 100, 8
	for _, tt := range []struct {
		name, lang string
		src        func(n int) string
	}{
		{"並び", "yaml", func(n int) string { return strings.Repeat("- a: 1\n  b:\n    - 2\n  # c\n", 5*n) }},
		{"コメントの付いたテーブル", "toml", func(n int) string { return strings.Repeat("[[a]]\nb = 1\n\n# c\n# d\n", 5*n) }},
		{"深い入れ子", "html", func(n int) string { return strings.Repeat("<div>\n", n) + strings.Repeat("</div>\n", n) }},
	} {
		t.Run(tt.lang+"/"+tt.name, func(t *testing.T) {
			best := func(n int) time.Duration {
				d := parseWith(t, tt.lang, tt.src(n))
				shortest := time.Hour
				for range 5 {
					start := time.Now()
					if folds := allFolds(t, d); len(folds) < n {
						t.Fatalf("範囲が %d 個しか無い", len(folds))
					}
					shortest = min(shortest, time.Since(start))
				}
				d.cancel = func() bool { return true }
				if _, _, ok := d.withQueryFolds(nil); ok && n > cancelCheckEvery {
					t.Error("取り消しても、最後まで列挙した")
				}
				return shortest
			}
			if a, b := best(small), best(times*small); b > 4*times*a {
				t.Errorf("大きさを %d 倍にすると、時間が %v から %v になった", times, a, b)
			}
		})
	}
}

// TestFoldQueryLimit は、離れた 2 つのノードの組をすべて挙げるクエリでも、一致の数が並びの長さの 2 乗にならずに終わり、
// 構文木の形で決めた範囲が届き、上限を超えたことをログに 1 回だけ書くことを確かめる。隣のノードだけをつなぐクエリは、上限を超えない。
//
// req: FR-511
func TestFoldQueryLimit(t *testing.T) {
	const pairs = 1000
	text := "{\n" + strings.Repeat("\"a\": [\n1\n],\n", pairs) + "\"b\": 1\n}"
	for _, tt := range []struct {
		name, query string
		logs        int
	}{
		{"組をすべて挙げる", "(object (pair) @fold (pair) @fold)", 1},
		{"隣だけをつなぐ", "(object (pair) @fold . (pair) @fold)", 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			d := withFoldQuery(t, tt.query, text)
			qc := sitter.NewQueryCursor()
			defer qc.Close()
			qc.SetMatchLimit(foldMatchLimit)
			matches, n := qc.Matches(d.lang.folds.query, d.tree.RootNode(), d.src), 0
			for matches.Next() != nil {
				n++
			}
			if n > 2*foldMatchLimit*pairs {
				t.Errorf("一致が %d 個ある。鍵の数の 2 乗に近い", n)
			}
			f := newFoldDriver(t, "package p")
			var logs bytes.Buffer
			f.h.folds.log = log.New(&logs, "", 0)
			f.lang = d.lang
			for range 2 {
				f.sent = nil
				f.open(text)
				starts := map[int]bool{}
				for _, r := range f.sent[0].Folds {
					starts[r.StartLine] = true
				}
				for i := range pairs {
					if !starts[1+3*i] {
						t.Fatalf("%d 個目の配列の行から始まる範囲が無い", i+1)
					}
				}
			}
			if got := strings.Count(logs.String(), "折りたたみのクエリの一致が多すぎる"); got != tt.logs {
				t.Errorf("上限のログ = %d 回, want %d\n%s", got, tt.logs, logs.String())
			}
		})
	}
}

// TestParseSettingsFolds は、folds の書き方が queries と同じこと、省いた folds と空の folds を区別すること、
// 誤りのある folds のパーサだけを、項目の名前を付けた理由と一緒に使わないことを確かめる。
//
// req: FR-511
func TestParseSettingsFolds(t *testing.T) {
	s, problems := parseSettings(json.RawMessage(`{
  "parsers": {
    "base": { "repo": "/r", "version": "v1", "fileTypes": ["a"] },
    "null": { "repo": "/r", "version": "v1", "fileTypes": ["b"], "folds": null },
    "empty": { "repo": "/r", "version": "v1", "fileTypes": ["c"], "folds": [] },
    "files": { "repo": "/r", "version": "v1", "fileTypes": ["d"], "folds": ["f.scm", { "parser": "base", "file": "g.scm" }] },
    "abs": { "repo": "/r", "version": "v1", "fileTypes": ["e"], "folds": ["/etc/passwd"] },
    "nobase": { "repo": "/r", "version": "v1", "fileTypes": ["f"], "folds": [{ "parser": "none", "file": "g.scm" }] },
    "string": { "repo": "/r", "version": "v1", "fileTypes": ["g"], "folds": "f.scm" }
  }
}`))
	got := map[string]string{}
	for _, p := range s.parsers {
		got[p.name] = fmt.Sprintf("%v %v", p.folds == nil, p.folds)
	}
	want := map[string]string{"base": "true []", "null": "true []", "empty": "false []", "files": "false [f.scm base:g.scm]"}
	for name, w := range want {
		if got[name] != w {
			t.Errorf("%s の folds = %q, want %q", name, got[name], w)
		}
	}
	if len(got) != len(want) {
		t.Errorf("使うパーサ = %v", got)
	}
	texts := []string{
		`パーサ abs を使わない: folds の "/etc/passwd" はリポジトリの中の相対パスにする`,
		"パーサ string を使わない: 読めない",
		"パーサ nobase を使わない: folds の継ぐパーサ none が、parsers に誤り無く書かれていない",
	}
	if len(problems) != len(texts) {
		t.Fatalf("problems = %q", problems)
	}
	for i, w := range texts {
		if !strings.Contains(problems[i], w) {
			t.Errorf("problems[%d] = %q, want it to contain %q", i, problems[i], w)
		}
	}
	// folds が変われば、ビルドしたものの鍵が変わる。省いたものと空は、クエリのファイルを読まないので同じ鍵である。
	key := func(folds []querySource) string {
		return buildKey(parserSpec{name: "a", path: ".", folds: folds}, strings.Repeat("a", 40), nil)
	}
	if key(nil) != key([]querySource{}) || key(nil) == key([]querySource{{file: "f.scm"}}) {
		t.Errorf("鍵 = %s %s %s", key(nil), key([]querySource{}), key([]querySource{{file: "f.scm"}}))
	}
}

// TestSetFoldsMismatch は、同梱のクエリがパーサの文法と合わないときに、ログに理由を残し、利用者には知らせず、構文木の形で決めた範囲だけを使うことを確かめる。
//
// req: FR-511
func TestSetFoldsMismatch(t *testing.T) {
	d := parse(t, newTestHighlighter(t), "json", "{\n  \"a\": [\n    1\n  ]\n}")
	var logged []string
	p := &preparer{
		logf: func(format string, args ...any) { logged = append(logged, fmt.Sprintf(format, args...)) },
		warn: func(text string) { t.Errorf("利用者に知らせた: %s", text) },
	}
	// JSON の文法に、YAML のクエリを付けようとする。
	p.setFolds(d.lang, parserSpec{name: "y"}, tsparser.Built{Name: "yaml"})
	if len(logged) != 1 || !strings.Contains(logged[0], "parser y: 折りたたみのクエリを使わない: ") || !strings.Contains(logged[0], "block_mapping_pair") {
		t.Errorf("ログ = %q", logged)
	}
	checkFoldTexts(t, d, []string{"{..}", "\"a\": [..]"})
}

// TestUserParserFolds は、設定の folds のクエリの範囲が fold/set で届くこと、誤ったクエリと読めないファイルと取得できない継ぐパーサでは、
// 理由を利用者に知らせ、パーサを使い続けて、構文木の形で決めた範囲を送ることを確かめる。2 回目の起動は、git と C コンパイラを使わずに同じ結果になる。
//
// req: FR-511
func TestUserParserFolds(t *testing.T) {
	repo := newGrammarRepo(t, ".", map[string]string{"queries/folds.scm": "(comment)+ @fold\n", "queries/bad.scm": "(comment) @fold\n(no_such_node) @fold\n"})
	base := newGrammarRepo(t, ".", map[string]string{"f/folds.scm": "(comment)+ @fold\n"})
	const text = "// a\n// b\n[\n  1\n]"
	comments, array := ext.FoldRange{StartLine: 0, EndLine: 2}, ext.FoldRange{StartLine: 2, EndLine: 5}
	parser := func(folds any) map[string]any {
		return map[string]any{"repo": repo.dir, "version": "v1", "fileTypes": []string{"x"}, "folds": folds}
	}
	baseFile := []any{map[string]string{"parser": "base", "file": "f/folds.scm"}}
	for _, tt := range []struct {
		name     string
		folds    any
		baseRepo string
		want     []ext.FoldRange
		message  string // 利用者への知らせに含まれる文字列。空なら知らせない
		refetch  bool   // 2 回目の起動でも取得し直す
	}{
		{name: "自身のファイル", folds: []string{"queries/folds.scm"}, want: []ext.FoldRange{comments, array}},
		{name: "継ぐパーサのファイル", folds: baseFile, baseRepo: base.dir, want: []ext.FoldRange{comments, array}},
		{name: "使わない", folds: []string{}, want: []ext.FoldRange{array}},
		{name: "誤ったクエリ", folds: []string{"queries/bad.scm"}, want: []ext.FoldRange{array}, message: "no_such_node"},
		{name: "無いファイル", folds: []string{"queries/none.scm"}, want: []ext.FoldRange{array}, message: "queries/none.scm"},
		{name: "取得できない継ぐパーサ", folds: baseFile, baseRepo: filepath.Join(t.TempDir(), "none"), want: []ext.FoldRange{array}, message: "base:f/folds.scm", refetch: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			env := testParserEnv(t)
			parsers := map[string]map[string]any{"x": parser(tt.folds)}
			if tt.baseRepo != "" {
				parsers["base"] = map[string]any{"repo": tt.baseRepo, "version": "v1", "fileTypes": []string{"base"}}
			}
			for _, compiler := range []string{"", "no-such-cc-for-test"} {
				if compiler != "" && !tt.refetch {
					env.git = "no-such-git-for-test"
				}
				var logs bytes.Buffer
				folds := make(chan ext.FoldSetParams, 16)
				conn, _, msgs, _ := connectWithProgress(t, func(h *highlighter) { h.env, h.log = env, log.New(&logs, "", 0) }, settingsJSON(t, compiler, parsers), func(n *rpc.Notification) {
					var p ext.FoldSetParams
					if n.Method == ext.MethodFoldSet && json.Unmarshal(n.Params, &p) == nil {
						folds <- p
					}
				})
				openBuffer(t, conn, 1, "x", text)
				if p := receiveFolds(t, folds, 1, buildWait); !slices.Equal(p.Folds, tt.want) {
					t.Errorf("fold/set = %v, want %v", p.Folds, tt.want)
				}
				ms := drainMessages(msgs)
				if tt.message == "" && len(ms) != 0 {
					t.Errorf("message/show = %+v, want none", ms)
				}
				if tt.message != "" && (len(ms) != 1 || ms[0].Level != ext.MessageWarning || !strings.Contains(ms[0].Text, "パーサ x の折りたたみのクエリ（folds）を使わない") || !strings.Contains(ms[0].Text, tt.message)) {
					t.Errorf("message/show = %+v, want %q を含む警告", ms, tt.message)
				}
			}
			if _, ok := readLockFile(t, env.lockPath).Parsers["x"]; !ok {
				t.Error("ロックファイルにパーサの記録が無い")
			}
		})
	}
}
