package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
)

// shopText は、ホバーの対象を定義するファイルの全文である。中身は Python の形で、名前は shop.go にする（fakels は go のファイルを受け持つ）。
// 位置の変換を確かめるために、名前より前に UTF-16 とバイトで長さの違う文字のある行を置く。
const shopText = `"""店の説明 ERR。"""

# 古いコメント

# URL の長さの上限に
# 収まる数にする
MAX_IDS = 100  # 1 回に指定できる ID の数

LIMITS = {
    1: 1,
    2: 2,
    3: 3,
    4: 4,
    5: 5,
    6: 6,
    7: 7,
    8: 8,
    9: 9,
    10: 10,
}


class Shop:
    """店。"""

    # 棚の数
    shelves: int = 3  # 固定

    def __init__(self, owner):
        # 店主の名前
        self.owner = owner  # 店主

    def find(self, name):
        𝄞, found = 1, name  # 結果

        def inner(x):
            return x

        return inner(found)


def total(items):
    return sum(items)
`

// hoverMain は、使う側のファイル main.go の全文である。1 行に 1 つ、カーソルを置く識別子を書く。
const hoverMain = "Shop\ntotal\nMAX_IDS\nLIMITS\nowner\nshelves\nfound\ninner\nshop"

// hoverWant は、fakels の -hover のファイル（testdata/fakels/hover.go の hoverAnswers）である。
type hoverWant struct {
	Definition any                         `json:"definition"`
	Symbols    map[string][]map[string]any `json:"symbols"`
	Hover      map[string]any              `json:"hover"`
	Wait       map[string]string           `json:"wait,omitempty"`
	Fail       []string                    `json:"fail,omitempty"`
	Without    []string                    `json:"without,omitempty"`
}

// spanOf は、text に最初に現れる word の範囲を、UTF-16 の LSP の範囲で返す。
func spanOf(text, word string) lspRange {
	ls := lines(strings.Split(text, "\n"))
	s := positionOf(text, word, 0)
	nl := strings.Count(word, "\n")
	e := pos(s.Line+nl, len(word)-strings.LastIndex(word, "\n")-1)
	if nl == 0 {
		e.Byte = s.Byte + len(word)
	}
	return lspRange{Start: ls.toLSP(s, encUTF16), End: ls.toLSP(e, encUTF16)}
}

// sym は、DocumentSymbol を作る。
func sym(name string, kind int, whole, sel lspRange, children ...map[string]any) map[string]any {
	return map[string]any{"name": name, "kind": kind, "range": whole, "selectionRange": sel, "children": children}
}

// between は、shopText の中の、from の始まりから to の終わりまでの範囲を返す。
func between(from, to string) lspRange {
	return lspRange{Start: spanOf(shopText, from).Start, End: spanOf(shopText, to).End}
}

// shopSymbols は、shopText のシンボルの一覧である。ty 0.0.39 と同じく、インスタンス変数、ローカル変数、関数の中の関数は入れない。
func shopSymbols() []map[string]any {
	limits := between("LIMITS", "10: 10,\n}")
	return []map[string]any{
		sym("MAX_IDS", 14, spanOf(shopText, "MAX_IDS = 100"), spanOf(shopText, "MAX_IDS")),
		sym("LIMITS", 14, limits, spanOf(shopText, "LIMITS")),
		sym("Shop", 5, between("class Shop", "return inner(found)"), spanOf(shopText, "Shop"),
			sym("shelves", 8, spanOf(shopText, "shelves: int = 3"), spanOf(shopText, "shelves")),
			sym("__init__", 9, between("def __init__", "self.owner = owner"), spanOf(shopText, "__init__")),
			sym("find", 6, between("def find", "return inner(found)"), spanOf(shopText, "find")),
		),
		sym("total", 12, between("def total", "sum(items)"), spanOf(shopText, "total")),
	}
}

// markdown は、言語サーバーの説明の答えを作る。
func markdown(text string) map[string]any {
	return map[string]any{"contents": map[string]string{"kind": "markdown", "value": text}}
}

// code は、python の囲みに入れた説明の答えを作る。
func code(text string) map[string]any { return markdown("```python\n" + text + "\n```") }

// hoverHost は、fakels を -hover で動かし、main.go（hoverMain）をバッファ 1 で開く。
// shop.go は書くだけで、本体の役は開かない。answers は、shop.go のパスを受け取って最初の答えを作る。
type hoverHost struct {
	*host
	shop string
}

func startHover(t *testing.T, o hostOptions, w hoverWant) *hoverHost {
	t.Helper()
	o.maxRestarts = max(o.maxRestarts, 1)
	o.args = append(o.args, "-hover", "hover.json")
	h := &hoverHost{host: startHost(t, o)}
	// 定義の場所を、作業ディレクトリからの相対パスで出させる。
	t.Chdir(h.dir)
	h.shop = filepath.Join(h.dir, "shop.go")
	if err := os.WriteFile(h.shop, []byte(shopText), 0o600); err != nil {
		t.Fatal(err)
	}
	h.answer(w)
	h.open(1, "main.go", hoverMain)
	h.diagnosticsAt(1, 1)
	return h
}

// answer は、fakels の答えを w に替える。symbols が nil なら shopSymbols にする。
func (h *hoverHost) answer(w hoverWant) {
	h.t.Helper()
	if w.Symbols == nil {
		w.Symbols = map[string][]map[string]any{"shop.go": shopSymbols()}
	}
	data, err := json.Marshal(w)
	if err != nil {
		h.t.Fatal(err)
	}
	// fakels が書きかけを読まないように、別の名前で書いてから置き換える。
	path := filepath.Join(h.dir, "hover.json")
	if err := os.WriteFile(path+".tmp", data, 0o600); err != nil {
		h.t.Fatal(err)
	}
	if err := os.Rename(path+".tmp", path); err != nil {
		h.t.Fatal(err)
	}
}

// link は、path の文書の、名前の範囲 sel、全体の範囲 whole の LocationLink を返す。
func link(path string, whole, sel lspRange) any {
	return []map[string]any{{"targetUri": pathToURI(path), "targetRange": whole, "targetSelectionRange": sel}}
}

// maxIDs は、MAX_IDS の定義の答えである。
func (h *hoverHost) maxIDs() any {
	return link(h.shop, spanOf(shopText, "MAX_IDS = 100"), spanOf(shopText, "MAX_IDS"))
}

// at は、hoverMain の中の word の位置と、-hover のファイルの Hover の鍵を返す。
func at(word string) (ext.Position, string) {
	p := positionOf(hoverMain, word, 0)
	return p, fmt.Sprintf("main.go:%d:%d", p.Line, p.Byte)
}

// hoverOn は、word で hover を呼ぶ。
func (h *hoverHost) hoverOn(word string) {
	h.t.Helper()
	p, _ := at(word)
	if res := h.command(1, cmdHover, p, false); !res.OK {
		h.t.Fatalf("hover %s: ok = false", word)
	}
}

// popup は、次の popup/show を待つ。
func (h *hoverHost) popup() ext.PopupShowParams {
	h.t.Helper()
	return receive(h.t, h.popups, "popup/show")
}

// shopLog は、fakels のログのうち、shop.go の didOpen（"open:版"）と didClose（"close"）と、取り決めの誤りを、順に返す。
func (h *hoverHost) shopLog() []string {
	var out []string
	for _, e := range h.readLog() {
		var p struct {
			TextDocument struct {
				URI     string `json:"uri"`
				Version int64  `json:"version"`
			} `json:"textDocument"`
		}
		_ = json.Unmarshal(e.Value, &p)
		switch {
		case e.Kind == "protocol error":
			out = append(out, string(e.Value))
		case !strings.HasSuffix(p.TextDocument.URI, "/shop.go"):
		case e.Kind == lspDidOpen:
			out = append(out, fmt.Sprintf("open:%d", p.TextDocument.Version))
		case e.Kind == lspDidClose:
			out = append(out, "close")
		}
	}
	return out
}

// checkShopLog は、shop.go の didOpen と didClose が want の列になるまで待つ。ほかの列で落ち着けば失敗にする。
func (h *hoverHost) checkShopLog(want ...string) {
	h.t.Helper()
	deadline := time.Now().Add(testTimeout)
	for time.Now().Before(deadline) && len(h.shopLog()) < len(want) {
		time.Sleep(5 * time.Millisecond)
	}
	// 余分な通知が後から届かないことを、同じ接続で後から送ったメッセージが届くことで確かめる。
	h.settle()
	if got := h.shopLog(); !slices.Equal(got, want) {
		h.t.Errorf("shop.go の didOpen と didClose = %q, want %q", got, want)
	}
}

// settle は、拡張機能がそれまでに言語サーバーへ送った通知が、すべて fakels のログに書かれるまで待つ。
// main.go を編集し、その didChange がログに現れるのを待つ。
func (h *hoverHost) settle() {
	h.t.Helper()
	h.change(1, edit(0, 0, 0, 0, ""))
	h.waitText(h.vers[1])
}

// noPopup は、popup/show が届いていないことを確かめる。拡張機能が ping に答えることも確かめる。
func (h *hoverHost) noPopup() {
	h.t.Helper()
	h.ping(testTimeout)
	if n := len(h.popups); n != 0 {
		h.t.Fatalf("popup/show が %d 個、先に届いた", n)
	}
}

// 言語サーバーの説明の後に、定義の場所と、対象が定数、変数、フィールドなら定義の行を足す。
// 開いていないファイルは、対象ごとに didOpen と didClose を 1 回ずつ送って問い合わせる。
//
// req: FR-515
func TestHoverDefinition(t *testing.T) {
	h := startHover(t, hostOptions{comment: map[ext.BufferID]string{1: "# %s"}}, hoverWant{})
	class := between("class Shop", "return inner(found)")
	limits := between("LIMITS", "10: 10,\n}")
	py := func(s string) string { return "```python\n" + s + "\n```" }
	where := func(line int) string { return fmt.Sprintf("\n---\n```\nshop.go:%d\n```", line) }
	maxIDs := "# URL の長さの上限に\n# 収まる数にする\nMAX_IDS = 100  # 1 回に指定できる ID の数"
	const md, plain = ext.PopupMarkdown, ext.PopupPlainText
	for _, tt := range []struct {
		name       string
		word       string
		hover      any
		definition any
		want       string
		format     ext.PopupFormat
	}{
		{"クラス", "Shop", code("<class 'Shop'>"), link(h.shop, class, spanOf(shopText, "Shop")), py("<class 'Shop'>") + where(23), md},
		{
			"関数", "total", code("def total(items) -> int"),
			link(h.shop, between("def total", "sum(items)"), spanOf(shopText, "total")),
			py("def total(items) -> int") + where(42), md,
		},
		{"定数", "MAX_IDS", code("Literal[100]"), h.maxIDs(), py("Literal[100]") + "\n---\n```go\n" + maxIDs + "\n```" + where(7), md},
		{
			"名前だけの Location の定数", "MAX_IDS", code("(constant) MAX_IDS: int"),
			map[string]any{"uri": pathToURI(h.shop), "range": spanOf(shopText, "MAX_IDS")},
			py("(constant) MAX_IDS: int") + "\n---\n```go\n" + maxIDs + "\n```" + where(7), md,
		},
		{
			"10 行を超える定数", "LIMITS", code("dict[int, int]"), link(h.shop, limits, spanOf(shopText, "LIMITS")),
			py("dict[int, int]") + "\n---\n```go\nLIMITS = {\n    1: 1,\n    2: 2,\n    3: 3,\n    4: 4,\n    5: 5,\n    6: 6,\n    7: 7,\n    8: 8,\n    9: 9,\n…\n```" + where(9), md,
		},
		{
			"フィールド", "shelves", code("int"), link(h.shop, spanOf(shopText, "shelves: int = 3"), spanOf(shopText, "shelves")),
			py("int") + "\n---\n```go\n# 棚の数\nshelves: int = 3  # 固定\n```" + where(27), md,
		},
		{
			"一覧に無いインスタンス変数", "owner", code("str"), link(h.shop, spanOf(shopText, "self.owner = owner"), spanOf(shopText, "self.owner")),
			py("str") + "\n---\n```go\n# 店主の名前\nself.owner = owner  # 店主\n```" + where(31), md,
		},
		{
			"一覧に無いローカル変数", "found", code("str"), link(h.shop, spanOf(shopText, "𝄞, found = 1, name"), spanOf(shopText, "found")),
			py("str") + "\n---\n```go\n𝄞, found = 1, name  # 結果\n```" + where(34), md,
		},
		{
			"一覧に無い関数の中の関数", "inner", code("def inner(x) -> int"),
			link(h.shop, between("def inner", "return x"), spanOf(shopText, "inner")),
			py("def inner(x) -> int") + where(36), md,
		},
		{"モジュール", "shop", code("<module 'shop'>"), link(h.shop, lspRange{}, lspRange{}), py("<module 'shop'>") + where(1), md},
		{
			"定義の位置に識別子が無い", "shop", code("int"), link(h.shop, lspRange{}, lspRange{}),
			py("int") + where(1), md,
		},
		{"説明が空", "MAX_IDS", nil, h.maxIDs(), maxIDs + "\n---\nshop.go:7", plain},
		{"説明が空白だけ", "MAX_IDS", markdown(" \n"), h.maxIDs(), maxIDs + "\n---\nshop.go:7", plain},
		{
			"plaintext の説明", "MAX_IDS",
			map[string]any{"contents": map[string]string{"kind": "plaintext", "value": "MAX_IDS: int\n"}},
			h.maxIDs(), "MAX_IDS: int\n---\n" + maxIDs + "\n---\nshop.go:7", plain,
		},
		{"定義が無い", "MAX_IDS", code("Literal[100]"), nil, py("Literal[100]"), md},
		{
			"ファイルでない定義", "MAX_IDS", code("Literal[100]"),
			[]map[string]any{{"uri": "vendored://x/y.pyi", "range": lspRange{}}},
			py("Literal[100]"), md,
		},
	} {
		for _, sync := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s sync=%v", tt.name, sync), func(t *testing.T) {
				p, key := at(tt.word)
				h.answer(hoverWant{Definition: tt.definition, Hover: map[string]any{key: tt.hover}})
				if res := h.command(1, cmdHover, p, sync); !res.OK {
					t.Fatal("hover: ok = false")
				}
				if sync && len(h.popups) == 0 {
					t.Error("再生中のホバーが、popup/show より先に応答した")
				}
				got := h.popup()
				if got.Text != tt.want || got.Format != tt.format {
					t.Errorf("popup = (%s)\n%s\nwant (%s)\n%s", got.Format, got.Text, tt.format, tt.want)
				}
				if got.Buffer != 1 || got.Version != h.vers[1] || got.Position != p {
					t.Errorf("popup = %+v, want buffer 1, version %d, position %+v", got, h.vers[1], p)
				}
			})
		}
	}
	// 定義の無い 2 組と、説明が先に届いて関数だと分かる 2 組のほかは、どれも 1 回ずつ開いて閉じる。
	var want []string
	for range 12 * 2 {
		want = append(want, "open:-1", "close")
	}
	h.checkShopLog(want...)
	// 一時的に開いた文書の診断（shopText の ERR）は、本体へ送らない。
	for len(h.diags) > 0 {
		if d := <-h.diags; d.Buffer != 1 || len(d.Diagnostics) != 0 {
			t.Errorf("diagnostic/set = %+v, want none for shop.go", d)
		}
	}

	// 説明も定義も無ければ、そのことを知らせる。
	h.answer(hoverWant{})
	h.hoverOn("MAX_IDS")
	if m := receive(t, h.msgs, "message/show"); m.Level != ext.MessageInfo || m.Text != "ホバーの情報が無い" {
		t.Errorf("message = %+v", m)
	}
}

// 足す情報の一部を得られなければ、得られた分だけを出し、誤りを知らせない。
//
// req: FR-515
func TestHoverPartial(t *testing.T) {
	const literal = "```python\nLiteral[100]\n```"
	const line, where = "\n---\n```go\nMAX_IDS = 100  # 1 回に指定できる ID の数\n```", "\n---\n```\nshop.go:7\n```"
	comments := "\n---\n```go\n# URL の長さの上限に\n# 収まる数にする\nMAX_IDS = 100  # 1 回に指定できる ID の数\n```"
	for _, tt := range []struct {
		name    string
		comment map[ext.BufferID]string
		edit    func(h *hoverHost, w *hoverWant)
		want    string
	}{
		{"そろったとき", map[ext.BufferID]string{1: "# %s"}, nil, literal + comments + where},
		{"コメントの形が空", map[ext.BufferID]string{1: ""}, nil, literal + line + where},
		{"コメントの形を得られない", nil, nil, literal + line + where},
		{"後ろの記号の無いコメント", map[ext.BufferID]string{1: "# %s #"}, nil, literal + line + where},
		{"definition が誤り", nil, func(_ *hoverHost, w *hoverWant) { w.Fail = []string{lspDefinition} }, literal},
		{"documentSymbol が誤り", nil, func(_ *hoverHost, w *hoverWant) { w.Fail = []string{lspDocumentSymbol} }, literal + where},
		{"documentSymbol が null", nil, func(_ *hoverHost, w *hoverWant) { w.Symbols = map[string][]map[string]any{} }, literal + where},
		{"definition に対応しない", nil, func(_ *hoverHost, w *hoverWant) { w.Without = []string{"definitionProvider"} }, literal},
		{"documentSymbol に対応しない", nil, func(_ *hoverHost, w *hoverWant) { w.Without = []string{"documentSymbolProvider"} }, literal + where},
		{"読めないファイル", nil, func(h *hoverHost, _ *hoverWant) { _ = os.Remove(h.shop) }, literal + where},
		{"大きすぎるファイル", nil, func(h *hoverHost, _ *hoverWant) {
			_ = os.WriteFile(h.shop, []byte(shopText+strings.Repeat("#", maxTempDocBytes)), 0o600)
		}, literal + where},
		{"UTF-8 でないファイル", nil, func(h *hoverHost, _ *hoverWant) { _ = os.WriteFile(h.shop, []byte(shopText+"\xff"), 0o600) }, literal + where},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, key := at("MAX_IDS")
			w := hoverWant{Hover: map[string]any{key: code("Literal[100]")}}
			// 能力は initialize で答えるので、main.go を開く前に決める。
			if tt.edit != nil {
				tt.edit(&hoverHost{}, &w)
			}
			h := startHover(t, hostOptions{comment: tt.comment}, w)
			w.Definition = h.maxIDs()
			if tt.edit != nil {
				tt.edit(h, &w)
			}
			h.answer(w)
			h.hoverOn("MAX_IDS")
			if got := h.popup().Text; got != tt.want {
				t.Errorf("popup =\n%s\nwant\n%s", got, tt.want)
			}
			if len(h.msgs) != 0 {
				t.Errorf("message = %+v, want none", <-h.msgs)
			}
		})
	}
}

// 拡張子が違う開いていないファイルには、コメントの形が分からないので、直前のコメントの行を足さない。
// 開いているバッファの定義には、そのバッファの形を使う。
//
// req: FR-515
func TestHoverCommentSource(t *testing.T) {
	_, key := at("MAX_IDS")
	h := startHover(t, hostOptions{comment: map[ext.BufferID]string{1: "# %s", 2: "// %s"}}, hoverWant{})
	const text = "# a\n// b\nMAX_IDS = 1"
	// 直前の行は、カーソルのあるバッファ 1 の形のコメントである。その形を使えば、行を足してしまう。
	stub := filepath.Join(h.dir, "stub.gox")
	if err := os.WriteFile(stub, []byte("// b\n# a\nMAX_IDS = 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	h.open(2, "opened.go", text)
	h.diagnosticsAt(2, 1)
	for path, want := range map[string]string{
		stub:                              "MAX_IDS = 1\n---\nstub.gox:3",
		filepath.Join(h.dir, "opened.go"): "// b\nMAX_IDS = 1\n---\nopened.go:3",
	} {
		sel := spanOf(text, "MAX_IDS")
		h.answer(hoverWant{
			Definition: link(path, sel, sel), Hover: map[string]any{key: nil},
			Symbols: map[string][]map[string]any{filepath.Base(path): {sym("MAX_IDS", 14, sel, sel)}},
		})
		h.hoverOn("MAX_IDS")
		if got := h.popup().Text; got != want {
			t.Errorf("%s: popup =\n%s\nwant\n%s", filepath.Base(path), got, want)
		}
	}
}

// 続けて 2 回ホバーを呼んでも、開いていないファイルの didOpen は重ならず、最後の問い合わせが終わってから 1 回だけ閉じる。
//
// req: FR-515
func TestHoverConcurrent(t *testing.T) {
	_, key := at("MAX_IDS")
	h := startHover(t, hostOptions{comment: map[ext.BufferID]string{1: "# %s"}}, hoverWant{})
	gate := filepath.Join(h.dir, "gate")
	h.answer(hoverWant{Definition: h.maxIDs(), Hover: map[string]any{key: code("int")}, Wait: map[string]string{lspDocumentSymbol: gate}})
	h.hoverOn("MAX_IDS")
	h.hoverOn("MAX_IDS")
	h.waitCount(lspDocumentSymbol, 2)
	h.noPopup()
	if err := os.WriteFile(gate, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if a, b := h.popup(), h.popup(); a != b || !strings.Contains(a.Text, "MAX_IDS = 100") {
		t.Errorf("popups = %+v, %+v", a, b)
	}
	h.checkShopLog("open:-1", "close")
}

// waitCount は、fakels がメソッド method を n 回受け取るまで待つ。
func (h *hoverHost) waitCount(method string, n int) {
	h.t.Helper()
	deadline := time.Now().Add(testTimeout)
	for time.Now().Before(deadline) {
		c := 0
		for _, e := range h.readLog() {
			if e.Kind == method {
				c++
			}
		}
		if c >= n {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	h.t.Fatalf("%s が %d 回届かない", method, n)
}

// 問い合わせの途中で利用者が同じファイルを開いたら、一時的な文書を閉じてから利用者の文書を開き、問い合わせの後に閉じない。
// 一時的に開いていた間の診断が遅れて届いても（fakels の -publish-on-close）、利用者のバッファの診断にしない。
// 利用者が先に開いていれば、一時的に開かない。途中で利用者が閉じたら、didClose は利用者の分の 1 回だけになる。
//
// req: FR-515
func TestHoverUserDocument(t *testing.T) {
	_, key := at("MAX_IDS")
	start := func(t *testing.T) (*hoverHost, func()) {
		h := startHover(t, hostOptions{args: []string{"-publish-on-close"}, comment: map[ext.BufferID]string{1: "# %s", 2: "# %s"}}, hoverWant{})
		gate := filepath.Join(h.dir, "gate")
		h.answer(hoverWant{Definition: h.maxIDs(), Hover: map[string]any{key: code("int")}, Wait: map[string]string{lspDocumentSymbol: gate}})
		return h, func() {
			t.Helper()
			if err := os.WriteFile(gate, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			if p := h.popup(); !strings.Contains(p.Text, "# 収まる数にする\nMAX_IDS = 100") {
				t.Errorf("popup =\n%s", p.Text)
			}
		}
	}
	closeShop := func(h *hoverHost) {
		if err := h.conn.Notify(ext.MethodBufferClose, ext.BufferCloseParams{Buffer: 2}); err != nil {
			h.t.Fatal(err)
		}
	}
	t.Run("途中で開く", func(t *testing.T) {
		h, release := start(t)
		h.hoverOn("MAX_IDS")
		h.waitCount(lspDocumentSymbol, 1)
		// 利用者のバッファの全文は、ディスクの内容（shopText。ERR が 1 つ）と違い、ERR を含まない。
		h.open(2, "shop.go", strings.ReplaceAll(strings.TrimSuffix(shopText, "\n"), "ERR", "err"))
		checkDiagnostics(t, h.diagnosticsAt(2, 1), "")
		h.checkShopLog("open:-1", "close", "open:1")
		release()
		h.checkShopLog("open:-1", "close", "open:1")
		for len(h.diags) > 0 {
			if d := <-h.diags; len(d.Diagnostics) != 0 {
				t.Errorf("一時的に開いた文書の診断が、利用者のバッファに届いた: %+v", d)
			}
		}
		// 利用者が開いた後のホバーは、利用者の文書をそのまま使う。閉じれば、次のホバーは一時的に開く。
		h.hoverOn("MAX_IDS")
		h.popup()
		h.checkShopLog("open:-1", "close", "open:1")
		closeShop(h)
		h.hoverOn("MAX_IDS")
		h.popup()
		h.checkShopLog("open:-1", "close", "open:1", "close", "open:-1", "close")
	})
	t.Run("途中で開いて閉じる", func(t *testing.T) {
		h, release := start(t)
		h.hoverOn("MAX_IDS")
		h.waitCount(lspDocumentSymbol, 1)
		h.open(2, "shop.go", strings.TrimSuffix(shopText, "\n"))
		closeShop(h)
		release()
		h.checkShopLog("open:-1", "close", "open:1", "close")
	})
	t.Run("途中で閉じる", func(t *testing.T) {
		h, release := start(t)
		h.open(2, "shop.go", strings.TrimSuffix(shopText, "\n"))
		h.diagnosticsAt(2, 1)
		h.hoverOn("MAX_IDS")
		h.waitCount(lspDocumentSymbol, 1)
		closeShop(h)
		h.checkShopLog("open:1", "close")
		// comment.string は、本体が閉じたバッファにも答える（本体の役は、閉じたかを見ない）。
		release()
		h.checkShopLog("open:1", "close")
	})
	t.Run("定義の後に編集する", func(t *testing.T) {
		h, _ := start(t)
		h.open(2, "shop.go", strings.TrimSuffix(shopText, "\n"))
		h.diagnosticsAt(2, 1)
		gate := filepath.Join(h.dir, "definition")
		h.answer(hoverWant{Definition: h.maxIDs(), Hover: map[string]any{key: code("int")}, Wait: map[string]string{lspDefinition: gate}})
		h.hoverOn("MAX_IDS")
		h.waitCount(lspDefinition, 1)
		h.change(2, edit(0, 0, 0, 0, "x\n"))
		h.waitText(2)
		if err := os.WriteFile(gate, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		// 定義の位置が、編集の前の版のものなので、行は出さない。
		if got, want := h.popup().Text, "```python\nint\n```\n---\n```\nshop.go:7\n```"; got != want {
			t.Errorf("popup =\n%s\nwant\n%s", got, want)
		}
	})
}

// 問い合わせの途中で言語サーバーが終了したら、そろった分だけを出し、再起動した言語サーバーに、一時的な文書を開き直さず、閉じもしない。
//
// req: FR-515
func TestHoverServerExit(t *testing.T) {
	_, key := at("MAX_IDS")
	h := startHover(t, hostOptions{comment: map[ext.BufferID]string{1: "# %s"}}, hoverWant{})
	w := hoverWant{Definition: h.maxIDs(), Hover: map[string]any{key: code("int")}, Wait: map[string]string{lspDocumentSymbol: filepath.Join(h.dir, "gate")}}
	h.answer(w)
	h.hoverOn("MAX_IDS")
	h.waitCount(lspDocumentSymbol, 1)
	h.change(1, edit(8, 0, 8, 0, "CRASH"))
	if got, want := h.popup(), "```python\nint\n```\n---\n```\nshop.go:7\n```"; got.Text != want || got.Version != 1 {
		t.Errorf("popup = %+v, want version 1 and\n%s", got, want)
	}
	h.change(1, edit(8, 0, 8, 5, ""))
	h.waitCount("start", 2)
	h.waitText(3)
	h.checkShopLog("open:-1")
	w.Wait = nil
	h.answer(w)
	h.hoverOn("MAX_IDS")
	if p := h.popup(); !strings.Contains(p.Text, "MAX_IDS = 100") {
		t.Errorf("再起動の後の popup =\n%s", p.Text)
	}
	h.checkShopLog("open:-1", "open:-1", "close")
}

// 一時的な文書への参照は、数が 0 になったときだけ文書を閉じ、外された後の参照は、同じパスの新しい文書を閉じず、問い合わせも送らない。
// 言語サーバーが終了したら、再起動した言語サーバーへ開き直す。
//
// req: FR-515
func TestTempDocReferences(t *testing.T) {
	h := startHover(t, hostOptions{}, hoverWant{})
	h.x.mu.Lock()
	var c *client
	for _, v := range h.x.clients {
		c = v
	}
	h.x.mu.Unlock()
	hold := func() *heldDoc {
		t.Helper()
		_, p, ok := c.readyCaps()
		if !ok {
			t.Fatal("言語サーバーが稼働していない")
		}
		d, err := c.hold(p, h.shop, "go")
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	send := func(d *heldDoc) error {
		_, err := d.send(lspDocumentSymbol, func(*serverCapabilities) bool { return true }, documentSymbolParams{TextDocument: textDocumentIdentifier{URI: d.uri}})
		return err
	}
	a, b := hold(), hold()
	a.release()
	h.checkShopLog("open:-1")
	if err := send(b); err != nil {
		t.Errorf("片方を終えた後の send = %v", err)
	}
	// 利用者が開いて閉じた後に、新しい参照を作る。外された b は、新しい文書に触れない。
	h.open(2, "shop.go", "x")
	h.diagnosticsAt(2, 1)
	if err := send(b); !errors.Is(err, errDocChanged) {
		t.Errorf("外された参照の send = %v, want errDocChanged", err)
	}
	if err := h.conn.Notify(ext.MethodBufferClose, ext.BufferCloseParams{Buffer: 2}); err != nil {
		t.Fatal(err)
	}
	h.settle()
	d := hold()
	b.release()
	h.checkShopLog("open:-1", "close", "open:1", "close", "open:-1")
	if err := send(d); err != nil {
		t.Errorf("新しい参照の send = %v", err)
	}
	// 終了した言語サーバーの文書を、再起動した言語サーバーで使わない。
	h.change(1, edit(8, 0, 8, 0, "CRASH"))
	h.waitCount("start", 2)
	h.change(1, edit(8, 0, 8, 5, ""))
	h.waitText(h.vers[1])
	if err := send(d); !errors.Is(err, errNotReady) {
		t.Errorf("終了した言語サーバーへの send = %v, want errNotReady", err)
	}
	e := hold()
	d.release()
	if err := send(e); err != nil {
		t.Errorf("再起動の後の send = %v", err)
	}
	e.release()
	h.checkShopLog("open:-1", "close", "open:1", "close", "open:-1", "open:-1", "close")
}

// 上限の時間を過ぎたら、そろった分だけを出し、残りの問い合わせを取り消して、一時的な文書を閉じる。
// 言語サーバーの説明が上限の時間より遅ければ、説明が届いた時点で出す。
// 待つ間も、拡張機能は ping に答え、編集を言語サーバーへ送る。ポップアップには、問い合わせたときの版の番号と位置を付ける。
//
// req: FR-515
func TestHoverTimeout(t *testing.T) {
	const literal, where = "```python\nint\n```", "\n---\n```\nshop.go:7\n```"
	_, key := at("MAX_IDS")
	for _, tt := range []struct {
		method string
		want   string
		log    []string
	}{
		{lspDefinition, literal, nil},
		{lspDocumentSymbol, literal + where, []string{"open:-1", "close"}},
	} {
		t.Run(tt.method, func(t *testing.T) {
			h := startHover(t, hostOptions{hoverExtra: 50 * time.Millisecond}, hoverWant{})
			h.answer(hoverWant{Definition: h.maxIDs(), Hover: map[string]any{key: code("int")}, Wait: map[string]string{tt.method: filepath.Join(h.dir, "never")}})
			h.hoverOn("MAX_IDS")
			if got := h.popup().Text; got != tt.want {
				t.Errorf("popup =\n%s\nwant\n%s", got, tt.want)
			}
			h.waitLog("取り消し", func(e logEntry) bool { return e.Kind == tt.method+" cancelled" })
			h.checkShopLog(tt.log...)
			if len(h.msgs) != 0 {
				t.Errorf("message = %+v, want none", <-h.msgs)
			}
		})
	}
	t.Run("説明が遅い", func(t *testing.T) {
		h := startHover(t, hostOptions{comment: map[ext.BufferID]string{1: "# %s"}}, hoverWant{})
		gate := filepath.Join(h.dir, "gate")
		h.answer(hoverWant{Definition: h.maxIDs(), Hover: map[string]any{key: code("int")}, Wait: map[string]string{lspHover: gate}})
		h.hoverOn("MAX_IDS")
		// 足す情報はそろった（一時的な文書を閉じた）が、説明を待つ。
		h.waitLog("didClose", func(e logEntry) bool { return e.Kind == lspDidClose })
		h.noPopup()
		h.change(1, edit(0, 0, 0, 0, "x"))
		if got := h.waitText(2); !strings.HasPrefix(got, "xShop") {
			t.Errorf("待つ間の編集 = %q", got)
		}
		if err := os.WriteFile(gate, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		p, _ := at("MAX_IDS")
		if got := h.popup(); got.Version != 1 || got.Position != p || !strings.Contains(got.Text, "MAX_IDS = 100") || !strings.HasSuffix(got.Text, where) {
			t.Errorf("popup = %+v", got)
		}
	})
	// 説明が定義より遅ければ、関数かが分からないので、シンボルの一覧を問い合わせる。一覧に無い関数も、変数とみなさない。
	for word, line := range map[string]int{"total": 42, "inner": 36} {
		t.Run("説明が遅い関数 "+word, func(t *testing.T) {
			h := startHover(t, hostOptions{}, hoverWant{})
			gate := filepath.Join(h.dir, "gate")
			_, key := at(word)
			sel := spanOf(shopText, word)
			h.answer(hoverWant{Definition: link(h.shop, sel, sel), Hover: map[string]any{key: code("def " + word + "(x)")}, Wait: map[string]string{lspHover: gate}})
			h.hoverOn(word)
			h.waitLog("didClose", func(e logEntry) bool { return e.Kind == lspDidClose })
			if err := os.WriteFile(gate, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			if got, want := h.popup().Text, fmt.Sprintf("```python\ndef %s(x)\n```\n---\n```\nshop.go:%d\n```", word, line); got != want {
				t.Errorf("popup =\n%s\nwant\n%s", got, want)
			}
		})
	}
}

// 言語サーバーの説明のコードが、名前を関数か、型かモジュールとして宣言しているかの判定を、実物の言語サーバーの説明の形で確かめる。
//
// req: FR-515
func TestDeclares(t *testing.T) {
	const function, typ, none = "関数", "型", ""
	for _, tt := range []struct{ code, name, want string }{
		{"def inner(x) -> int", "inner", function},
		{"def inner[T](x: T) -> T", "inner", function},
		{"bound method Shop.find(\n    name: str\n) -> Item", "find", function},
		{"(method) Shop.find(name: string): string", "find", function},
		{"func fmt.Println(a ...any) (n int, err error)", "Println", function},
		{"def f(type: str, name: int)", "f", function},
		{"def 合計(x)", "合計", function},
		{"<class 'Local'>", "Local", typ},
		{"class Shop(\n    owner: str\n)", "Shop", typ},
		{"(alias) new Shop(owner: string): Shop\nimport Shop", "Shop", typ},
		{"type Local struct {\n\tx int\n}", "Local", typ},
		{"type[Shop]", "Shop", typ},
		{"<module 'shop'>", "shop", typ},
		{"var local int", "local", none},
		{"var f func(x int) int", "f", none},
		{"const local: (x: number) => void", "local", none},
		{"int", "count", none},
		{"def total(items) -> int", "alias", none},
		{"type[Shop]", "cls", none},
		{"def 小合計(x)", "合計", none},
		{"def total(items) -> int", "", none},
	} {
		got := none
		switch f, ty := declaresFunction(tt.code, tt.name), declaresType(tt.code, tt.name); {
		case f && ty:
			got = "両方"
		case f:
			got = function
		case ty:
			got = typ
		}
		if got != tt.want {
			t.Errorf("%q の %q = %q, want %q", tt.code, tt.name, got, tt.want)
		}
	}
}

// 定義の行の範囲、コメントの行、字下げの扱いを確かめる。
//
// req: FR-515
func TestDefinitionLines(t *testing.T) {
	hash, block := [2]string{"#", ""}, [2]string{"/*", "*/"}
	for _, tt := range []struct {
		name    string
		text    string
		rg      ext.Range
		comment [2]string
		want    string
	}{
		{"直前に続くコメントだけ", "# a\n\n# b\n#c\nx = 1", ext.Range{Start: pos(4, 0), End: pos(4, 5)}, hash, "# b\n#c\nx = 1"},
		{"先頭の行", "x = 1", ext.Range{End: pos(0, 5)}, hash, "x = 1"},
		{"行末のコメントのある前の行は足さない", "y = 1  # a\nx = 1", ext.Range{Start: pos(1, 0), End: pos(1, 5)}, hash, "x = 1"},
		{"前と後ろで囲むコメント", "/* a */\n/* b\nint x;", ext.Range{Start: pos(2, 0), End: pos(2, 6)}, block, "int x;"},
		{"前と後ろで囲むコメントの行", "/*/\n/* a */\nint x;", ext.Range{Start: pos(2, 0), End: pos(2, 6)}, block, "/* a */\nint x;"},
		{"次の行の先頭で終わる範囲", "x = [\n]\ny = 1", ext.Range{End: pos(2, 0)}, hash, "x = [\n]"},
		{"共通の字下げ", "\t# a\n\tx = [\n\n\t\t1,\r\n\t]", ext.Range{Start: pos(1, 1), End: pos(4, 2)}, hash, "# a\nx = [\n\n\t1,\n]"},
		{"字下げの種類が違う", "  # a\n\tx = 1", ext.Range{Start: pos(1, 1), End: pos(1, 6)}, hash, "  # a\n\tx = 1"},
		{"ちょうど 10 行", "a\n1\n2\n3\n4\n5\n6\n7\n8\n9", ext.Range{End: pos(9, 1)}, hash, "a\n1\n2\n3\n4\n5\n6\n7\n8\n9"},
		{"11 行とコメント", "# c\na\n1\n2\n3\n4\n5\n6\n7\n8\n9\n10", ext.Range{Start: pos(1, 0), End: pos(11, 1)}, hash, "# c\na\n1\n2\n3\n4\n5\n6\n7\n8\n9\n…"},
	} {
		if got := strings.Join(definitionLines(strings.Split(tt.text, "\n"), tt.rg, tt.comment), "\n"); got != tt.want {
			t.Errorf("%s: %q, want %q", tt.name, got, tt.want)
		}
	}
}

// 定義の場所のパスは、作業ディレクトリの中なら相対パス、外なら絶対パスにする。
//
// req: FR-515
func TestWorkPath(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	for path, want := range map[string]string{
		filepath.Join(dir, "src", "a.py"): "src/a.py",
		filepath.Join(dir, "..b", "a.py"): "..b/a.py",
		filepath.Dir(dir) + "/a.py":       filepath.Dir(dir) + "/a.py",
		dir + "x/a.py":                    dir + "x/a.py",
	} {
		if got := workPath(path); got != want {
			t.Errorf("workPath(%q) = %q, want %q", path, got, want)
		}
	}
}

// markdown の本文には囲みに入れて足し、囲みは、足す行の中の ` の並びより長くする。
//
// req: FR-515
func TestHoverBodyAdd(t *testing.T) {
	b := hoverBody{text: "説明\n", format: "markdown"}
	b.add("go", []string{"x := ````a````"})
	b.add("", nil)
	b.add("", []string{"__init__.py:1"})
	if want := "説明\n---\n`````go\nx := ````a````\n`````\n---\n```\n__init__.py:1\n```"; b.text != want || b.format != "markdown" {
		t.Errorf("body = %+v, want\n%s", b, want)
	}
}
