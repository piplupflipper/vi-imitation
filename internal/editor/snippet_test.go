package editor

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/config"
	"github.com/piplupflipper/vi-imitation/internal/option"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// 試験のスニペット。HTML のタグと Markdown の記法は、よく使われるスニペット集と同じ名前と形だが、本文はこの試験のために書いた。
const (
	htmlSnippets = `{
  "doc": { "prefix": ["!", "page"], "body": ["<!DOCTYPE html>", "<html lang=\"${1:ja}\">", "\t$0", "</html>"] },
  "anchor": { "prefix": "a", "body": "<a href=\"$1\">$2</a>", "description": "Link" },
  "details": { "prefix": "details", "body": ["<details>", "\t<summary>$1</summary>", "\t$0", "</details>"], "description": "Folded" },
  "div": { "prefix": "div", "body": "<div>$1</div>" },
  "div class": { "prefix": "div.", "body": "<div class=\"$1\">$2</div>" },
  "div id": { "prefix": "div#", "body": "<div id=\"$1\">$2</div>" },
  "class": { "prefix": "class", "body": "class=\"$1\"" }
}`
	mdSnippets = `{
  "bold": { "prefix": "bold", "body": "**${1}** $0" },
  "table": { "prefix": "table", "body": ["| ${1:A} | ${2:B} |", "| --- | --- |", "$0"], "description": "Table" },
  "task": { "prefix": "task", "body": "- [${1| ,x|}] ${2:text}\n$0" }
}`
)

// snippetConfig は、html と markdown のスニペットを使う設定を作る。issue #820 の設定の案と同じ形である。
func snippetConfig(t *testing.T) Config {
	t.Helper()
	dir := writeFiles(t, map[string]string{"html.json": htmlSnippets, "markdown.json": mdSnippets})
	html, md := filepath.Join(dir, "html.json"), filepath.Join(dir, "markdown.json")
	return Config{Snippets: []config.SnippetSource{
		{Path: html, FileTypes: []string{"html"}},
		{Path: html, FileTypes: []string{"markdown"}, RequireAngleBracket: true},
		{Path: md, FileTypes: []string{"markdown"}},
	}}
}

// startSnippets は、中身 text の name を開いたエディタを、スニペットを読み終えた状態で起動する。
func startSnippets(t *testing.T, name, text string, cfg Config) *harness {
	t.Helper()
	cfg.WorkDir = writeFiles(t, map[string]string{name: text})
	cfg.FileTypes = map[string]string{".html": "html"} // 既定の対応表には無い（同梱の設定の例が足す）
	term := newFakeTerm()
	term.w, term.h = 80, 24
	h := startTerm(t, term, cfg, name)
	h.eventually("スニペットの読み込み", func() bool { return h.e.insertComplete.snippets != nil })
	return h
}

// 候補の出し方の表（issue #820）。打った文字ごとに、出す候補と、確定した後の本文と、カーソルを確かめる。
//
// req: FR-492, FR-493, FR-494
func TestSnippetCandidates(t *testing.T) {
	const details = "<details>\n\t<summary></summary>\n\t\n</details>"
	for _, tt := range []struct {
		name, file, before, typed string
		items                     string
		pick, text                string // pick を選んで確定した後の本文
	}{
		{"HTML の名前", "a.html", "", "details", "details", "details", details},
		{"HTML の < から", "a.html", "", "<details", "details", "details", details},
		{"HTML の途中まで", "a.html", "", "<det", "details", "details", details},
		{"HTML の順に現れる文字", "a.html", "", "dts", "details", "details", details},
		{"HTML の !", "a.html", "", "!", "!", "!", "<!DOCTYPE html>\n<html lang=\"ja\">\n\t\n</html>"},
		{"HTML の <!", "a.html", "", "<!", "!", "!", "<!DOCTYPE html>\n<html lang=\"ja\">\n\t\n</html>"},
		{"HTML の div.", "a.html", "", "div.", "div.", "div.", `<div class=""></div>`},
		{"HTML の div#", "a.html", "", "x>div#", "div#", "div#", `x><div id=""></div>`},
		{"HTML の本文が < で始まらないもの", "a.html", "<p ", "cla", "class", "class", `<p class=""`},
		{"HTML の < の後には、本文が < で始まるものだけ", "a.html", "", "<cla", "", "", ""},
		{"HTML の終了タグ", "a.html", "<div>", "</div", "", "", ""},
		{"Markdown の < から", "a.md", "", "<details", "details", "details", details},
		{"Markdown の日本語の後の < から", "a.md", "", "これは<details", "details", "details", "これは" + details},
		{"Markdown の全角の記号の後の < から", "a.md", "", "（<a", "a", "a", `（<a href=""></a>`},
		{"Markdown の行頭", "a.md", "", "table", "table", "table", "| A | B |\n| --- | --- |\n"},
		{"Markdown の空白の後", "a.md", "x ", "table", "table", "table", "x | A | B |\n| --- | --- |\n"},
		{"Markdown の全角の空白の後", "a.md", "　", "table", "table", "table", "　| A | B |\n| --- | --- |\n"},
		{"Markdown の < の無い HTML のタグ", "a.md", "", "details", "", "", ""},
		{"Markdown の < の無い、< で始まらない HTML のスニペット", "a.md", "", "class", "", "", ""},
		{"Markdown の < の後の Markdown の記法", "a.md", "", "<table", "", "", ""},
		{"Markdown の語の途中", "a.md", "", "これはtable", "", "", ""},
		{"カーソルの前が空白", "a.md", "", "table ", "", "", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := startSnippets(t, tt.file, "\n", snippetConfig(t))
			h.keys("i")
			if tt.before != "" {
				h.paste(tt.before)
			}
			h.keys(strings.ReplaceAll(tt.typed, "<", "<lt>"))
			h.waitIMenu(tt.items)
			if mi := h.imenu(); mi.selected != -1 {
				t.Errorf("前もって選んだ: %+v", mi)
			}
			if tt.items == "" {
				return
			}
			i := slices.Index(strings.Split(tt.items, ","), tt.pick)
			h.keys(strings.Repeat("<Tab>", i+1) + "<CR>")
			h.settle()
			if got := h.text(); got != tt.text {
				t.Errorf("確定の後 = %q, want %q", got, tt.text)
			}
			if mi := h.imenu(); mi.items != "" || mi.mode != command.ModeInsert {
				t.Errorf("確定の後の一覧: %+v", mi)
			}
		})
	}
}

// 1 つの文字が複数の名前に合えば、設定とファイルに書いた順で、前方一致のものを先に出す。選んでいない <CR> は改行を入れ、
// <C-e> は一覧を閉じる。選んだ候補は、打ち足した後も選んだままにする。
//
// req: FR-492
func TestSnippetMenuKeys(t *testing.T) {
	h := startSnippets(t, "a.html", "\n", snippetConfig(t))
	h.keys("id")
	h.waitIMenu("details,div,div.,div#")
	if scr := h.term.screen(); !strings.Contains(scr, "div# ") || !strings.Contains(scr, "snippet") {
		t.Errorf("画面:\n%s", scr)
	}
	h.keys("<Tab><Tab><Tab>i")
	if mi := h.imenu(); mi.items != "div,div.,div#,details" || mi.selected != 1 {
		t.Errorf("i を打ち足した後: %+v", mi)
	}
	h.keys("<S-Tab><S-Tab>")
	h.keys("<CR>")
	h.settle()
	if got := h.text(); got != "di\n" {
		t.Errorf("選んでいない <CR> の後 = %q", got)
	}
	h.keys("di")
	h.waitIMenu("div,div.,div#,details")
	h.keys("<C-e>")
	if mi := h.imenu(); mi.items != "" || mi.line != "di" {
		t.Errorf("<C-e> の後: %+v", mi)
	}
	// < を打っただけで、本文が < で始まるものを全部出す。
	h.keys("<Esc>o<lt>")
	h.waitIMenu("!,page,a,details,div,div.,div#")
	if n := h.completeSentCount(); n != 0 {
		t.Errorf("提供者が無いのに問い合わせた: %d", n)
	}
}

// <C-@> は、打った文字が無くても候補を全部出す（< から打つと決めたものを除く）。completion.auto が偽なら <C-@> でだけ出し、
// 出した後は打つたびに絞り込む。completion.enabled が偽なら出さない。
//
// req: FR-492, FR-429
func TestSnippetInvoke(t *testing.T) {
	cfg := snippetConfig(t)
	cfg.Options = map[string]option.Value{option.CompletionAuto: option.BoolValue(false)}
	h := startSnippets(t, "a.md", "\n", cfg)
	h.keys("it")
	if mi := h.imenu(); mi.items != "" {
		t.Fatalf("completion.auto が偽なのに出した: %+v", mi)
	}
	h.keys("<C-@>")
	h.waitIMenu("table,task")
	h.keys("as")
	h.waitIMenu("task")
	h.keys("<C-e><BS><BS><BS><C-@>")
	h.waitIMenu("bold,table,task")
	h.keys("b")
	h.waitIMenu("bold")

	cfg = snippetConfig(t)
	cfg.Options = map[string]option.Value{option.CompletionEnabled: option.BoolValue(false)}
	h = startSnippets(t, "a.md", "\n", cfg)
	h.keys("it<C-@>")
	if mi := h.imenu(); mi.items != "" {
		t.Errorf("completion.enabled が偽なのに出した: %+v", mi)
	}
}

// 選んだ候補の説明の窓に、スニペットの説明と、既定の文字列を入れた本文を出す。
//
// req: FR-492, FR-427
func TestSnippetDoc(t *testing.T) {
	h := startSnippets(t, "a.md", "\n", snippetConfig(t))
	h.keys("itable<Tab>")
	h.waitIDoc("Table\n\n| A | B |\n| --- | --- |")
	h.waitScreen("説明の窓", func(scr string) bool { return strings.Contains(scr, "| A | B |") })
	h.keys("<C-u>")
	h.keys("<BS><BS><BS><BS><BS>task<Tab>")
	h.waitIDoc("- [ ] text")
}

// 提供者の候補とスニペットを 1 つの一覧にまとめる。前方一致のものを先に、それぞれの中では提供者の候補を先に出す。
// 選んだスニペットは、提供者の答えが届いた後も選んだままで、提供者の候補も今までどおり確定できる。
//
// req: FR-492, FR-422
func TestSnippetWithProvider(t *testing.T) {
	dir := writeFiles(t, map[string]string{"s.json": `{
  "f": { "prefix": "fob", "body": "for $1 {\n\t$0\n}" }, "q": { "prefix": "fabo", "body": "x" }, "slow": { "prefix": "slope", "body": "s($1)" }
}`})
	cfg := Config{Snippets: []config.SnippetSource{{Path: filepath.Join(dir, "s.json"), FileTypes: []string{"compft"}}}}
	h := startInsertComplete(t, "\n", cfg)
	h.eventually("スニペットの読み込み", func() bool { return h.e.insertComplete.snippets != nil })
	h.keys("ifo")
	h.waitIMenu("foobar,fooqux,fob,fabo")
	h.keys("<Tab><CR>")
	h.settleInsert()
	if got := h.text(); got != "foobar" {
		t.Fatalf("提供者の候補の確定 = %q", got)
	}
	h.keys(" fo")
	h.waitIMenu("foobar,fooqux,fob,fabo")
	h.keys("<S-Tab><S-Tab><CR>")
	h.settleInsert()
	if got := h.text(); got != "foobar for  {\n\t\n}" {
		t.Fatalf("スニペットの確定 = %q", got)
	}
	// 答えを待つ間もスニペットを出し、選んだまま答えを受ける。
	h.keys("<Esc>Goslo")
	h.waitIMenu("slope")
	h.keys("<Tab>")
	h.eventually("答え", func() bool { return h.e.icomp.comp.Pending() == 0 })
	if mi := h.imenu(); mi.items != "slope" || mi.selected != 0 {
		t.Errorf("答えが届いた後: %+v", mi)
	}
}

// スニペットを設定していないファイルの種類では、提供者が無ければ補完を受けず、<Tab>、<S-Tab>、<C-@> は元のキーとして働く。
//
// req: FR-492, FR-495
func TestSnippetOtherFileType(t *testing.T) {
	h := startSnippets(t, "a.txt", "\n", snippetConfig(t))
	h.keys("itable<Tab>x<S-Tab><C-@><lt>a<Esc>")
	h.settle()
	if got := h.text(); got != "table\tx<a" {
		t.Errorf("text = %q", got)
	}
	h.e.do(func() {
		if h.e.icomp != nil {
			t.Error("補完の状態を作った")
		}
	})
}

// 読めないファイルと形の合わないスニペットを、設定の誤りと同じ形で知らせ、残りは使う。変数を使うものは知らせない。
//
// req: FR-492
func TestSnippetProblems(t *testing.T) {
	dir := writeFiles(t, map[string]string{"s.json": `{
  "ok": { "prefix": "ok", "body": "OK" },
  "bad": { "prefix": "bad", "body": "${1" },
  "var": { "prefix": "var", "body": "$TM_FILENAME" }
}`})
	cfg := Config{Snippets: []config.SnippetSource{
		{Path: filepath.Join(dir, "none.json"), FileTypes: []string{"html"}},
		{Path: filepath.Join(dir, "s.json"), FileTypes: []string{"html"}},
	}}
	h := startSnippets(t, "a.html", "\n", cfg)
	if m := h.message(); !strings.HasPrefix(m, "設定の誤り 2 件（:messages）: none.json: ") {
		t.Errorf("message = %q", m)
	}
	h.e.do(func() {
		if n := len(h.e.msgHistory); n < 2 || !strings.HasPrefix(h.e.msgHistory[n-1].Text, "s.json:3:37: スニペット bad の body を読めない") ||
			h.e.msgHistory[n-1].Level != ui.MessageError {
			t.Errorf("履歴 = %+v", h.e.msgHistory)
		}
	})
	h.keys("iok")
	h.waitIMenu("ok")
	h.keys("<C-e><Esc>ova")
	if mi := h.imenu(); mi.items != "" {
		t.Errorf("変数を使うスニペットを出した: %+v", mi)
	}
}

// 編集を禁止したバッファと、行ごとの同時の入力（FR-141）の間は、スニペットを出さない。
//
// req: FR-492, FR-421
func TestSnippetSites(t *testing.T) {
	h := startSnippets(t, "a.html", "x\ny\n", snippetConfig(t))
	h.keys("VjIdiv")
	if mi := h.imenu(); mi.items != "" {
		t.Errorf("同時の入力の間に出した: %+v", mi)
	}
	h.keys("<Tab><Esc>")
	h.settle()
	if got := h.text(); got != "div\tx\ndiv\ty" {
		t.Errorf("text = %q", got)
	}
}

// 候補の絞り込みは、行の長さに依らず、カーソルの前の、名前の最大の長さまでの文字だけを見る。長い行でも、見る文字の数と
// 割り当ての数が変わらないことを確かめる。
//
// req: FR-492
func TestSnippetMatchBounded(t *testing.T) {
	var sns []config.Snippet
	dir := writeFiles(t, map[string]string{"html.json": htmlSnippets})
	files, problems, _ := config.LoadSnippets([]config.SnippetSource{{Path: filepath.Join(dir, "html.json"), FileTypes: []string{"html"}}})
	if len(problems) > 0 {
		t.Fatal(problems)
	}
	for i := range 200 {
		for _, sn := range files[0].Snippets {
			sn.Prefixes = []string{fmt.Sprintf("%s%d", sn.Prefixes[0], i)}
			sns = append(sns, sn)
		}
	}
	files[0].Snippets = sns
	table := buildSnippetTables(files)["html"]
	count := func(line string) (items int, allocs float64) {
		return len(table.match(line, len(line), false)), testing.AllocsPerRun(5, func() { table.match(line, len(line), false) })
	}
	n1, a1 := count(strings.Repeat("a.", 5) + "div1")
	n2, a2 := count(strings.Repeat("a.", 500_000) + "div1")
	if n1 == 0 || n1 != n2 || a2 > a1*2 {
		t.Errorf("短い行 %d 個 %.0f 回、長い行 %d 個 %.0f 回", n1, a1, n2, a2)
	}
	starts, _ := table.starts(strings.Repeat("a.", 500_000), 1_000_000)
	if len(starts) > table.longest+1 {
		t.Errorf("始まりの候補が %d 個ある", len(starts))
	}
}

// BenchmarkSnippetMatch は、1400 個の名前（friendly-snippets の html と markdown の約 190 個の 7 倍）から、1 打鍵の候補を選ぶ時間を測る。
func BenchmarkSnippetMatch(b *testing.B) {
	t := &snippetTable{longest: 16}
	for i := range 1400 {
		t.entries = append(t.entries, snippetEntry{label: fmt.Sprintf("name%d.x", i), angle: i%2 == 0, text: "<x>"})
	}
	line := strings.Repeat("x.", 50) + "<na"
	for b.Loop() {
		t.match(line, len(line), false)
	}
}
