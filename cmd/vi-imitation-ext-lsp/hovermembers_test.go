package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
)

// membersText は、メンバーを出すクラスを定義するファイルの全文である。
const membersText = `class Reader:
    # 件数の上限
    limit: int = 1  # 件
    plain = 2
    _hidden = 3
    a, b = 4, 5

    def __init__(self, store: Store, limit: int) -> None:
        self.store = store

    def read(
        self,
        report_id: UUID,
        *,
        start: datetime,
    ) -> Report:
        return load(report_id)

    @property
    @cached
    def total(self) -> int:  # 合計
        return 0

    def parse(self, text): return text

    def _secret(self): ...

    def __len__(self): ...

    class Inner: ...
`

// memberSymbols は、membersText のシンボルの一覧である。クラスの子のほかに、メソッドの引数を孫として入れる（pyright 1.1.410 と同じ）。
func memberSymbols() map[string][]map[string]any {
	span := func(word string) lspRange { return spanOf(membersText, word) }
	// name は、宣言 decl の中の名前 word の範囲である。
	name := func(decl, word string) lspRange {
		r := span(decl)
		r.Start.Character += strings.Index(decl, word)
		r.End = lspPosition{Line: r.Start.Line, Character: r.Start.Character + len(word)}
		return r
	}
	field := func(kind int, decl, word string) map[string]any { return sym(word, kind, span(decl), name(decl, word)) }
	method := func(kind int, first, decl, word, last string, children ...map[string]any) map[string]any {
		return sym(word, kind, lspRange{Start: span(first).Start, End: span(last).End}, name(decl, word), children...)
	}
	return map[string][]map[string]any{"shop.go": {sym("Reader", 5, lspRange{End: span("class Inner: ...").End}, span("Reader"),
		// 言語サーバーが、ファイルの中の順と違う順に返しても、ファイルの中の順に出す。
		method(6, "def read", "def read", "read", "load(report_id)", field(13, "report_id: UUID", "report_id")),
		field(8, "limit: int = 1", "limit"), field(13, "plain = 2", "plain"), field(8, "_hidden = 3", "_hidden"),
		field(8, "a, b = 4, 5", "a"), field(8, "b = 4, 5", "b"),
		method(9, "def __init__", "def __init__", "__init__", "self.store = store"),
		method(6, "@property", "def total", "total", "return 0"),
		method(6, "def parse", "def parse", "parse", "return text"),
		method(6, "def _secret", "def _secret", "_secret", "def _secret(self): ..."),
		method(6, "def __len__", "def __len__", "__len__", "def __len__(self): ..."),
		field(5, "class Inner: ...", "Inner"),
	)}}
}

// memberKey は、membersText の宣言 decl の中の名前 word の、-hover のファイルの Hover の鍵を返す。
func memberKey(decl, word string) string {
	p := spanOf(membersText, decl).Start
	return fmt.Sprintf("shop.go:%d:%d", p.Line, p.Character+strings.Index(decl, word))
}

// memberHover は、ty 0.0.39 の形の、メソッドの説明の答えである。total のプロパティには、型が無い。
func memberHover() map[string]any {
	return map[string]any{
		memberKey("def __init__", "__init__"): code("def __init__(\n    self,\n    store: Store,\n    limit: int\n) -> None"),
		memberKey("def read", "read"):         markdown("```python\n(method) def read(\n    self: Self@Reader,\n    report_id: UUID,\n    *,\n    start: datetime,\n) -> Report\n```\n---\n読む。\n\n    read(1)"),
		memberKey("def total", "total"):       code("property"),
		memberKey("def parse", "parse"):       code("def parse(self, text: str) -> int\ndef parse(\n    self,\n    text: bytes\n) -> str"),
	}
}

// startMembers は、shop.go を membersText にして、Shop の位置のホバーがそのクラスを指すようにした hoverHost を返す。
func startMembers(t *testing.T, o hostOptions) *hoverHost {
	t.Helper()
	if o.comment == nil {
		o.comment = map[ext.BufferID]string{1: "# %s", 2: "# %s"}
	}
	h := startHover(t, o, hoverWant{})
	if err := os.WriteFile(h.shop, []byte(membersText), 0o600); err != nil {
		t.Fatal(err)
	}
	h.answerMembers(hoverWant{})
	return h
}

// answerMembers は、w の空の項目を、membersText のクラスの答えで埋めて、fakels の答えにする。
func (h *hoverHost) answerMembers(w hoverWant) {
	h.t.Helper()
	sel := spanOf(membersText, "Reader")
	w.Definition = link(h.shop, sel, sel)
	if w.Symbols == nil {
		w.Symbols = memberSymbols()
	}
	if w.Hover == nil {
		w.Hover = memberHover()
	}
	if _, key := at("Shop"); w.Hover[key] == nil {
		w.Hover[key] = code("<class 'Shop'>")
	}
	h.answer(w)
}

// classPopup は、メンバーの行 members を足した、クラスのホバーの本文である。
func classPopup(members string) string {
	return "```python\n<class 'Shop'>\n```\n---\n```" + members + "\n```\n---\n```\nshop.go:1\n```"
}

const (
	memberFields = "\n# 件数の上限\nlimit: int = 1  # 件\nplain = 2\na, b = 4, 5"
	memberInit   = "\ndef __init__(self, store: Store, limit: int) -> None"
	memberTotal  = "\n@property\n@cached\ndef total(self) -> int"
)

// クラスのホバーには、公開のメソッドの引数と戻り値の型と、公開のフィールドの定義の行を、ファイルの中の順に足す。
// 型の分からないメソッド（プロパティ）には、ファイルの中の宣言を、"@" の行と一緒に使う。
// Python では、"_" で始まる名前を除き、__init__ は含める。ほかの言語では、すべてを出す。入れ子のクラスは出さない。
//
// req: FR-516
func TestHoverMembers(t *testing.T) {
	const typed = memberTotal + "\ndef parse(self, text: str) -> int\ndef parse(self, text: bytes) -> str"
	const read = "\ndef read(self: Self@Reader, report_id: UUID, *, start: datetime) -> Report"
	for _, tt := range []struct{ languageID, want string }{
		{"python", "python" + memberFields + memberInit + read + typed},
		{"go", "go\n# 件数の上限\nlimit: int = 1  # 件\nplain = 2\n_hidden = 3\na, b = 4, 5" + memberInit + read + typed + "\ndef _secret(self): ...\ndef __len__(self): ..."},
	} {
		t.Run(tt.languageID, func(t *testing.T) {
			h := startMembers(t, hostOptions{extra: map[string]any{"languageId": tt.languageID}})
			for _, sync := range []bool{false, true} {
				p, _ := at("Shop")
				if res := h.command(1, cmdHover, p, sync); !res.OK {
					t.Fatal("hover: ok = false")
				}
				if got := h.popup(); got.Text != classPopup(tt.want) || got.Format != ext.PopupMarkdown {
					t.Errorf("sync=%v: popup =\n%s\nwant\n%s", sync, got.Text, classPopup(tt.want))
				}
			}
			h.checkShopLog("open:-1", "close", "open:-1", "close")
			if len(h.msgs) != 0 {
				t.Errorf("message = %+v, want none", <-h.msgs)
			}
		})
	}
}

// メソッドの型を得られないときは、ファイルの中の宣言を使う。型は、上限の時間を過ぎたら待たずに、残りの問い合わせを取り消す。
// 途中で利用者がファイルを開いたときと、言語サーバーが終了したときも、一時的な文書を正しく終える。
//
// req: FR-516
func TestHoverMembersPartial(t *testing.T) {
	const sources = "python" + memberFields + memberInit +
		"\ndef read(self, report_id: UUID, *, start: datetime) -> Report" + memberTotal + "\ndef parse(self, text)"
	python := map[string]any{"languageId": "python"}
	start := func(t *testing.T, extra time.Duration) (*hoverHost, string) {
		h := startMembers(t, hostOptions{extra: python, hoverExtra: extra})
		gate := filepath.Join(h.dir, "gate")
		h.answerMembers(hoverWant{Wait: map[string]string{lspHover + " shop.go": gate}})
		h.hoverOn("Shop")
		return h, gate
	}
	check := func(t *testing.T, h *hoverHost, want string) {
		t.Helper()
		if got := h.popup().Text; got != classPopup(want) {
			t.Errorf("popup =\n%s\nwant\n%s", got, classPopup(want))
		}
		if len(h.msgs) != 0 {
			t.Errorf("message = %+v, want none", <-h.msgs)
		}
	}
	t.Run("上限の時間", func(t *testing.T) {
		h, _ := start(t, time.Second)
		check(t, h, sources)
		h.waitCount(lspHover+" cancelled", 4)
		h.checkShopLog("open:-1", "close")
	})
	t.Run("途中で利用者が開く", func(t *testing.T) {
		h, gate := start(t, 0)
		h.waitCount(lspHover, 5)
		h.open(2, "shop.go", strings.TrimSuffix(membersText, "\n"))
		h.checkShopLog("open:-1", "close", "open:1")
		if err := os.WriteFile(gate, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if got := h.popup().Text; !strings.Contains(got, "def parse(self, text: bytes) -> str") {
			t.Errorf("popup =\n%s", got)
		}
		h.checkShopLog("open:-1", "close", "open:1")
	})
	t.Run("途中で言語サーバーが終了する", func(t *testing.T) {
		h, _ := start(t, 0)
		h.waitCount(lspHover, 5)
		h.change(1, edit(8, 0, 8, 0, "CRASH"))
		if got := h.popup().Text; got != classPopup(sources) {
			t.Errorf("popup =\n%s\nwant\n%s", got, classPopup(sources))
		}
		h.change(1, edit(8, 0, 8, 5, ""))
		h.waitCount("start", 2)
		h.waitText(3)
		h.checkShopLog("open:-1")
	})
}

// メンバーは 50 個までとし、超えた分は数だけを出す。型を問い合わせるのも、先頭の 50 個のうちのメソッドだけにする。
//
// req: FR-516
func TestHoverMembersLimit(t *testing.T) {
	for _, tt := range []struct {
		n int
		// copies は、同じ名前のメソッドの宣言の数である（オーバーロード）。
		copies int
		rest   string
	}{{maxHoverMembers, 1, ""}, {maxHoverMembers + 3, 1, "\n（ほか 3 個）"}, {maxHoverMembers, 2, ""}, {maxHoverMembers + 3, 2, "\n（ほか 3 個）"}} {
		h := startMembers(t, hostOptions{})
		var text, want strings.Builder
		text.WriteString("class Reader:\n")
		var children []map[string]any
		for i := range tt.n * tt.copies {
			method := fmt.Sprintf("m%02d", i/tt.copies)
			line := "    def " + method + "(self): ..."
			text.WriteString(line + "\n")
			whole := lspRange{Start: lspPosition{Line: i + 1, Character: 4}, End: lspPosition{Line: i + 1, Character: len(line)}}
			name := lspRange{Start: lspPosition{Line: i + 1, Character: 8}, End: lspPosition{Line: i + 1, Character: 11}}
			children = append(children, sym(method, 6, whole, name))
			if i < maxHoverMembers*tt.copies && i%tt.copies == 0 {
				want.WriteString("\n" + strings.TrimSpace(line))
			}
		}
		if err := os.WriteFile(h.shop, []byte(text.String()), 0o600); err != nil {
			t.Fatal(err)
		}
		h.answerMembers(hoverWant{Hover: map[string]any{}, Symbols: map[string][]map[string]any{
			"shop.go": {sym("Reader", 23, lspRange{End: lspPosition{Line: tt.n*tt.copies + 1}}, spanOf(membersText, "Reader"), children...)},
		}})
		h.hoverOn("Shop")
		if got, want := h.popup().Text, classPopup("go"+want.String()+tt.rest); got != want {
			t.Errorf("%d 個: popup =\n%s\nwant\n%s", tt.n, got, want)
		}
		asked := 0
		for _, e := range h.readLog() {
			if e.Kind == lspHover && strings.Contains(string(e.Value), "/shop.go") {
				asked++
			}
		}
		if want := maxHoverMembers * tt.copies; asked != want {
			t.Errorf("%d 個: メンバーの hover の数 = %d, want %d", tt.n, asked, want)
		}
	}
}

// オーバーロードのシンボルが宣言ごとに分かれ、どのシンボルの説明にも複数の宣言が入る言語サーバーで、同じ型の行を繰り返さない。
// 説明の形は、ty 0.0.39 の応答のもので、n 番目の宣言に、1 番目から n 番目までの型が入る（2026-12-29 に確認）。
//
// req: FR-516
func TestHoverMembersOverloads(t *testing.T) {
	const text = `class Reader:
    @overload
    def get(self, key: int) -> str: ...
    @overload
    def get(self, key: str, sep: str = "(") -> int: ...
    def get(self, key, sep="("):
        return 0

    def put(self) -> None: ...
`
	const a, b = "def get(self, key: int) -> str", "def get(self, key: str, sep: str = \"(\") -> int"
	h := startMembers(t, hostOptions{extra: map[string]any{"languageId": "python"}})
	if err := os.WriteFile(h.shop, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	hovers := map[string]any{}
	var children []map[string]any
	for _, m := range []struct {
		// first は、定義の全体の最初の行（デコレーターがあればその行）、line は、名前のある行である。
		first, line int
		name, code  string
	}{{1, 2, "get", a}, {3, 4, "get", a + "\n" + b}, {5, 5, "get", a + "\n" + b}, {8, 8, "put", "def put(self) -> None"}} {
		name := lspRange{Start: lspPosition{Line: m.line, Character: 8}, End: lspPosition{Line: m.line, Character: 11}}
		children = append(children, sym(m.name, 6, lspRange{Start: lspPosition{Line: m.first, Character: 4}, End: name.End}, name))
		hovers[fmt.Sprintf("shop.go:%d:8", m.line)] = code(m.code)
	}
	h.answerMembers(hoverWant{Hover: hovers, Symbols: map[string][]map[string]any{
		"shop.go": {sym("Reader", 5, lspRange{End: lspPosition{Line: 9}}, spanOf(text, "Reader"), children...)},
	}})
	h.hoverOn("Shop")
	if got, want := h.popup().Text, classPopup("python\n"+a+"\n"+b+"\ndef put(self) -> None"); got != want {
		t.Errorf("popup =\n%s\nwant\n%s", got, want)
	}
}

// 言語サーバーの説明に既にあるメンバーは足さない。説明に無いコメントのあるフィールドは足す。
// __init__ は、クラスの呼び出しの形が説明にあり、引数が同じなら足さない。
//
// req: FR-516
func TestMemberLines(t *testing.T) {
	field := func(name string, text ...string) member { return member{name: name, text: text} }
	method := func(name, source string, text ...string) member {
		return member{name: name, method: true, source: source, text: text}
	}
	// 2 つのプロパティは、同じデコレーターの行を持つ。デコレーターの行は、重複として除かない。
	property := func(name string) member {
		return member{name: name, method: true, decorators: []string{"@property"}, text: []string{"def " + name + "(self) -> int"}}
	}
	owner := field("Owner", "// Owner は店主である。", "Owner string `json:\"o\"`")
	find := method("Find", "Find(name string) (string, error)", "func (Finder) Find(name string) (string, error)")
	init := method("__init__", "def __init__(", "def __init__(self: Self@Shop, owner: str, limit: int = f(1, 2)) -> None")
	const call = "```python\nclass Shop(\n    owner: str,\n    limit: int = f(1, 2)\n)\n```\n---\n店。"
	for _, tt := range []struct {
		name, text string
		members    []member
		want       []string
	}{
		{"gopls の構造体", "```go\ntype Shop struct {\n\t// Owner は店主である。\n\tOwner   string `json:\"o\"`\n\tlimit int // 上限\n}\n```", []member{owner, field("limit", "limit int // 上限")}, nil},
		{"コメントが説明に無い", "```go\ntype Shop struct {\n\tOwner string `json:\"o\"`\n}\n```", []member{owner}, owner.text},
		{"gopls のインターフェース", "```go\ntype Finder interface {\n\tFind(name string) (string, error)\n}\n```", []member{find}, nil},
		{"説明に無いメソッド", "```go\ntype Finder interface{}\n```", []member{find}, find.text},
		{"同じ引数の __init__", call, []member{init, field("x", "x = 1")}, []string{"x = 1"}},
		{"違う引数の __init__", strings.Replace(call, "owner", "name", 1), []member{init}, init.text},
		{"型の無い説明の __init__", "```xml\n<class 'Shop'>\n```", []member{init}, init.text},
		{"引数の無い __init__", "```python\nclass Shop()\n```", []member{method("__init__", "", "def __init__(self) -> None")}, nil},
		{
			"データクラス", "```python\nclass Shop(\n    name: str,\n    price: int = 0\n)\n```",
			[]member{field("name", "name: str  # 空にしない"), field("price", "price: int = 0")},
			[]string{"name: str  # 空にしない"},
		},
		{"説明が空", "", []member{owner}, owner.text},
		{
			"プロパティ", "",
			[]member{property("a"), property("b")},
			[]string{"@property", "def a(self) -> int", "@property", "def b(self) -> int"},
		},
		{
			"オーバーロードの __init__", call,
			[]member{method("__init__", "", init.text[0]), method("__init__", "", init.text[0], "def __init__(self) -> None")},
			[]string{"def __init__(self) -> None"},
		},
		{"同じ行のフィールド", "", []member{field("a", "x: int"), field("b", "x: int")}, []string{"x: int", "x: int"}},
	} {
		if got := memberLines(tt.members, tt.text, "Shop"); !slices.Equal(got, tt.want) {
			t.Errorf("%s: %q, want %q", tt.name, got, tt.want)
		}
	}
}

// メソッドの型は、言語サーバーの説明のコードを、宣言ごとに 1 行につないで作る。実物の言語サーバーの説明の形で確かめる。
//
// req: FR-516
func TestSignatures(t *testing.T) {
	for _, tt := range []struct {
		name, code, method string
		want               []string
	}{
		{"ty", "def find(\n    self,\n    name: str,\n    *,\n    exact: bool = False\n) -> Item | None", "find", []string{"def find(self, name: str, *, exact: bool = False) -> Item | None"}},
		{"1 行", "def find(self) -> None", "find", []string{"def find(self) -> None"}},
		{"pyright", "(method) async def load(\n    self: Self@Shop,\n    n: Unknown\n) -> Unknown", "load", []string{"async def load(self: Self@Shop, n: Unknown) -> Unknown"}},
		{"pyright のプロパティ", "(property) total: (self: Self@Shop) -> int", "total", nil},
		{"ty のプロパティ", "property", "total", nil},
		{"gopls", "func (s *Shop) Find(name string) (string, error)", "Find", []string{"func (s *Shop) Find(name string) (string, error)"}},
		{"vtsls", "(method) Shop.find(name: string, exact?: boolean): string | undefined", "find", []string{"Shop.find(name: string, exact?: boolean): string | undefined"}},
		{"lua-language-server", "(method) Shop:find(name: string)\n  -> string", "find", []string{"Shop:find(name: string) -> string"}},
		{"入れ子の括弧", "def f(\n    x: tuple[\n        int,\n        str,\n    ],\n) -> None", "f", []string{"def f(x: tuple[int, str]) -> None"}},
		{"オーバーロード", "def f(x: int) -> int\ndef f(\n    x: str\n) -> str", "f", []string{"def f(x: int) -> int", "def f(x: str) -> str"}},
		{"ほかの名前", "def g(f: int) -> int", "f", nil},
		{"空", "", "f", nil},
		{"名前が空", "def f()", "", nil},
	} {
		if got := signatures(tt.code, tt.method); !slices.Equal(got, tt.want) {
			t.Errorf("%s: %q, want %q", tt.name, got, tt.want)
		}
	}
}

// ファイルの中の宣言は、括弧が閉じる行までをつなぎ、本体の始まりの記号を除く。閉じなければ、名前のある行だけにする。
//
// req: FR-516
func TestDeclaration(t *testing.T) {
	hash, slash := [2]string{"#", ""}, [2]string{"//", ""}
	for _, tt := range []struct {
		name, text, method string
		comment            [2]string
		decorators         []string
		want               string
	}{
		{"1 行", "def f(self) -> int:\n    return 0", "f", hash, nil, "def f(self) -> int"},
		{"複数の行", "def f(\n    self,\n\n    x: int,\n) -> int:\n    return 0", "f", hash, nil, "def f(self, x: int) -> int"},
		{"複数の行の中のコメント", "def f(\n    self,  # (\n    # 数\n    x: int,\n) -> int:", "f", hash, nil, "def f(self, x: int) -> int"},
		{"デコレーター", "@a\n@b(\n    1)\ndef f(self): ...", "f", hash, []string{"@a", "@b("}, "def f(self)"},
		{"スタブの本体とコメント", "def f(self, tabsize: SupportsIndex = 8) -> str: ...  # type: ignore[misc]", "f", [2]string{}, nil, "def f(self, tabsize: SupportsIndex = 8) -> str"},
		{"1 行の本体", "def f(self, x): return {1: x}", "f", hash, nil, "def f(self, x)"},
		{"文字列の中の記号", "def f(self, a=\"):#\", b='(') -> Literal[\"a:b\", ':']: ...", "f", hash, nil, "def f(self, a=\"):#\", b='(') -> Literal[\"a:b\", ':']"},
		{"文字列の型", "def f(self) -> \"Shop\": ...", "f", hash, nil, "def f(self) -> \"Shop\""},
		{"波括弧", "constructor(public owner: string) {}", "constructor", slash, nil, "constructor(public owner: string)"},
		{"波括弧の始まり", "find(name: string): string { // 探す\n  return name;\n}", "find", slash, nil, "find(name: string): string"},
		{"1 行の波括弧の本体", "find(name: string): string { return name; }", "find", slash, nil, "find(name: string): string"},
		{"オブジェクトの型", "find(): { a: number } | { b: string } { return x; }", "find", slash, nil, "find(): { a: number } | { b: string }"},
		{"Go の空のインターフェース", "find(x int) interface{} { return x }", "find", slash, nil, "find(x int) interface{}"},
		{"セミコロン", "find(): string; // 探す", "find", slash, nil, "find(): string"},
		{"文字列の中の括弧", "def f(self, sep=\"(\"):\n" + strings.Repeat("    pass\n", 20), "f", hash, nil, "def f(self, sep=\"(\")"},
		{"閉じない括弧", "def f(self, x: tuple[\n" + strings.Repeat("    int,\n", 20), "f", hash, nil, "def f(self, x: tuple["},
		{"ファイルの終わり", "def f(", "f", hash, nil, "def f("},
	} {
		name := spanOf(tt.text, tt.method)
		if tt.method == "f" {
			name = spanOf(tt.text, "def f")
			name.Start.Character += len("def ")
		}
		h := &heldDoc{lines: strings.Split(tt.text, "\n")}
		decorators, got, _ := declaration(h, &documentSymbol{Range: &lspRange{End: name.End}, SelectionRange: &name}, tt.comment, tt.method == "f")
		if got != tt.want || !slices.Equal(decorators, tt.decorators) {
			t.Errorf("%s: %q, %q, want %q, %q", tt.name, decorators, got, tt.decorators, tt.want)
		}
	}
}
