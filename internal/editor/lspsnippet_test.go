package editor

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/ext/server"
	"github.com/piplupflipper/vi-imitation/internal/config"
)

// lspSnipCand は、偽の補完の提供者（fakeCompletion）が返す、スニペットの書式の候補（ext.CompletionItem.Snippet）である。
type lspSnipCand struct {
	label, body string
	// resolve は、解決の答え方である。空なら解決のできない候補、ほかは lspSnipResolve の doc にある。
	resolve string
	// edits は、一覧の候補の追加の編集を、カーソルの行 line の置き換える範囲 [start, end) から作る。nil なら無い。
	edits func(line, start, end int) []ext.Edit
}

// lspSnipBody は、解決を待つ候補と待たない候補に共通の本文である。
const lspSnipBody = "<w a=\"${1:sum mary}\"\n\tb=\"$2\">$0</w>"

// importEdit は、ファイルの先頭に import の行を足す追加の編集である。
func importEdit(int, int, int) []ext.Edit { return []ext.Edit{{Text: "import w\n"}} }

// lspSnipCands は、スニペットの書式の候補である。打った語が sn_ を含めば、語（" から始まる文字列の中なら、" から閉じの " まで）に
// 合うものを返す。sn_1 から sn_4 は、本文と追加の編集が同じで、解決だけが違う。
var lspSnipCands = []lspSnipCand{
	{label: "sn_1", body: lspSnipBody, edits: importEdit},
	{label: "sn_2", body: lspSnipBody, resolve: "wait"},
	{label: "sn_3", body: lspSnipBody, resolve: "line"},
	{label: "sn_4", body: lspSnipBody, resolve: "slow"},
	{label: "sn_inside", body: lspSnipBody, resolve: "inside"},
	{label: "sn_typed", body: lspSnipBody, resolve: "typed"},
	{label: "sn_failed", body: lspSnipBody, resolve: "failed"},
	{label: "sn_var", body: "$TM_FILENAME"},
	{label: "sn_open", body: "${1:x"},
	{label: "sn_huge", body: hugeSnippet()},
	{label: `"sn_ key"`, body: `"sn_ key": $1,`},
	{label: "sn_around", body: "${1:foo}($2)", edits: aroundEdits},
	{label: "sn_plain", body: "ab", edits: aroundEdits},
	{label: "sn_final", body: "foo($1)$0", edits: aroundEdits},
	// vscode-css-language-server 4.10.0 が、SCSS の @mixin foo($a, $b) に返す本文の形である。
	{label: "sn_mixin", body: "foo(${1:$a}, ${2:$b})"},
	{label: "sn_named", body: "$x[$1] ${y:z}"},
}

// aroundEdits は、置き換える範囲のすぐ前へ &、すぐ後ろへ ;、ファイルの先頭へ import の行を入れる追加の編集である。
func aroundEdits(line, start, end int) []ext.Edit {
	at := func(b int) ext.Range {
		return ext.Range{Start: ext.Position{Line: line, Byte: b}, End: ext.Position{Line: line, Byte: b}}
	}
	return []ext.Edit{{Range: at(end), Text: ";"}, {Range: at(start), Text: "&"}, {Text: "import w\n"}}
}

// hugeSnippet は、1 段ごとに写しが 2 倍になり、展開の上限を超える本文である。
func hugeSnippet() string {
	var b strings.Builder
	for i := 1; i < 40; i++ {
		fmt.Fprintf(&b, "${%d:$%d$%d}", i, i+1, i+1)
	}
	return b.String() + "${40:x}"
}

// lspSnipAnswer は、カーソル pos の行 line の、スニペットの書式の候補を返す。
func lspSnipAnswer(line string, pos ext.Position) []ext.CompletionItem {
	start, end := strings.LastIndex(line[:pos.Byte], "sn_"), pos.Byte
	if start > 0 && line[start-1] == '"' {
		start--
		end += strings.IndexByte(line[end:], '"') + 1
	}
	var items []ext.CompletionItem
	for i, c := range lspSnipCands {
		if ok, _ := ext.MatchCompletion(line[start:pos.Byte], c.label); !ok || (line[start] == '"') != (c.label[0] == '"') {
			continue
		}
		it := ext.CompletionItem{
			ID: fmt.Sprintf("s%d", i), Label: c.label, Text: c.body, Snippet: true, Start: start, End: end, Kind: "property", Resolve: c.resolve != "",
		}
		if c.edits != nil {
			it.Edits = c.edits(pos.Line, start, end)
		}
		items = append(items, it)
	}
	return items
}

// lspSnipResolve は、スニペットの書式の候補の解決に、import の行を足す追加の編集で答える。
//
//   - wait: fakeResolveDelay の後に答える（確定のときに答えを待つことになる）
//   - line: 答える前に、ファイルの先頭へ "# added" の行を buffer/edit で足す
//   - slow: resolveTimeout を過ぎてから答える
//   - inside: 答える前に、カーソルの行の打った語の内側へ QQ を buffer/edit で入れる
//   - typed: 答える前に、カーソルの行の最後の 1 文字を é に置き換える
//   - failed: OK を偽で答える
func lspSnipResolve(s *server.Server, b *server.Buffer, p *ext.CompletionResolveParams, reply func(ext.CompletionResolveResult, error)) {
	var i int
	_, _ = fmt.Sscanf(p.ID, "s%d", &i)
	edits := importEdit(0, 0, 0)
	res := ext.CompletionResolveResult{OK: true, Edits: &edits}
	id, version := b.ID(), b.Version()
	line, text := 0, ""
	for l := range b.LineCount() {
		if strings.Contains(b.Line(l), "sn_") {
			line, text = l, b.Line(l)
		}
	}
	edit := func(l, from, to int, text string) {
		_, _ = s.Edit(context.Background(), ext.BufferEditParams{Buffer: id, Transaction: ext.Transaction{BaseVersion: version, Edits: []ext.Edit{
			{Range: ext.Range{Start: ext.Position{Line: l, Byte: from}, End: ext.Position{Line: l, Byte: to}}, Text: text},
		}}})
	}
	go func() {
		switch lspSnipCands[i].resolve {
		case "wait":
			time.Sleep(fakeResolveDelay)
		case "slow":
			time.Sleep(4 * resolveTimeout)
		case "line":
			edit(0, 0, 0, "# added\n")
		case "inside":
			at := strings.Index(text, "sn_") + 2
			edit(line, at, at, "QQ")
		case "typed":
			edit(line, len(text)-2, len(text), "é")
		case "failed":
			res = ext.CompletionResolveResult{}
		}
		reply(res, nil)
	}()
}

// acceptSnip は、インサートモードで name を打ち、一覧の最初の候補を確定し、続けて keys を打つ。確定の後を待たないので、解決を待つ候補では、
// keys は待つ間に届く。
func (h *harness) acceptSnip(name, keys string) {
	h.t.Helper()
	h.keys(name)
	h.waitIMenu(name)
	h.keys("<Tab><CR>" + keys)
	h.settleInsert()
}

// 追加の編集が本文のすぐ前と後ろに入っても、選んだ状態の既定の文字列と入力位置は、入れた文字を含まない。
//
// req: FR-424, FR-495, FR-496
func TestLSPSnippetEditsAround(t *testing.T) {
	h := startInsertComplete(t, "\n", Config{})
	h.keys("ix ")
	h.acceptSnip("sn_around", "")
	h.steps(
		sessionStep{"", "import w\nx &[foo]();"},
		sessionStep{"a", "import w\nx &a|();"},
		sessionStep{"<Tab>b", "import w\nx &a(b|);"},
		sessionStep{"<S-Tab>", "import w\nx &[a](b);"},
		sessionStep{"<Tab><Tab>.", "import w\nx &a(b).|;"},
	)
	// 本文の終わりにある入力位置は、すぐ後ろに入った文字の前に残る。
	h = startInsertComplete(t, "\n", Config{})
	h.keys("ix ")
	h.acceptSnip("sn_plain", "")
	h.steps(sessionStep{"", "import w\nx &ab|;"}, sessionStep{"c", "import w\nx &abc|;"})
	h = startInsertComplete(t, "\n", Config{})
	h.keys("ix ")
	h.acceptSnip("sn_final", "")
	h.steps(sessionStep{"", "import w\nx &foo(|);"}, sessionStep{"1<Tab>c", "import w\nx &foo(1)c|;"})
}

// 言語サーバーの本文の、知らない名前の変数は、名前を入れる。入力位置の既定の文字列の中では入力位置を増やさず、外では、番号のある入力位置の
// 後に移る入力位置にする。
//
// req: FR-496
func TestLSPSnippetVariables(t *testing.T) {
	h := startInsertComplete(t, "\n", Config{})
	h.keys("i")
	h.acceptSnip("sn_mixin", "")
	h.steps(
		sessionStep{"", "foo([a], b)"},
		sessionStep{"<Tab>", "foo(a, [b])"},
		sessionStep{"2<Tab>;", "foo(a, 2);|"},
	)
	h.keys("<Esc>o")
	h.acceptSnip("sn_named", "")
	h.steps(
		sessionStep{"", "foo(a, 2);\nx[|] z"},
		sessionStep{"<Tab>", "foo(a, 2);\n[x][] z"},
		sessionStep{"<Tab>", "foo(a, 2);\nx[] [z]"},
		sessionStep{"<Tab>.", "foo(a, 2);\nx[] z.|"},
	)
}

// 置き換える範囲は、空白と、カーソルの後ろの文字を含んでよい（vscode-json-language-server のキーは、引用符から引用符までである）。
// @a と . も同じ結果になる。
//
// req: FR-424, FR-426, FR-496
func TestLSPSnippetRangeWithSpaces(t *testing.T) {
	h := startInsertComplete(t, "  \"sn_ \" z\n  \"sn_ \" z\n  \"sn_ \" z\n", Config{})
	h.keys("qa0f\";ik") // 閉じの引用符の前へ k を打つ
	h.waitIMenu(`"sn_ key"`)
	h.keys("<Tab><CR>1<Esc>qj@aj0f\";.")
	h.settleInsert()
	const line = `  "sn_ key": 1, z`
	if got := h.text(); got != line+"\n"+line+"\n"+line {
		t.Errorf("確定、@a、. の後 = %q", got)
	}
}

// 解決を待つ間に、範囲の内側か打った文字が書き換わったら、何も入れず、入力位置の移動も始めず、記録からも候補の列を除く。
// 解決は <Tab> で送るので、書き換えは <CR> の処理より先に入ることもあるが、結果は同じである（順序を固定した場合は
// TestInsertCompleteChangedBeforeAccept。#992）。
// 解決が失敗したか期限を過ぎたら、候補だけを入れて知らせる。
//
// req: FR-424, FR-425, FR-426, FR-496
func TestLSPSnippetResolveChanged(t *testing.T) {
	const aborted = "候補を求めた後に行が変わったので、候補を入れなかった"
	for _, tt := range []struct{ name, text, record, message string }{
		{"sn_inside", "x snQQ_inside!", "ix sn_inside!\x1b", aborted},
		{"sn_typed", "x sn_typé!", "ix sn_typed!\x1b", aborted},
	} {
		h := startInsertComplete(t, "\n", Config{})
		// sn_ への答えを受けてから打ち足す（答えを求めた後に打った文字も確かめるため）。
		h.keys("qaix sn_")
		h.eventually("補完の一覧", func() bool { return imenuOf(h.e).items != "" })
		h.keys(strings.TrimPrefix(tt.name, "sn_"))
		h.waitIMenu(tt.name)
		h.keys("<Tab><CR>")
		h.settleInsert()
		if got := h.message(); got != tt.message {
			t.Errorf("%s: 知らせ = %q, want %q", tt.name, got, tt.message)
		}
		h.keys("!<Esc>q")
		h.settle()
		if got := h.text(); got != tt.text {
			t.Errorf("%s: 本文 = %q, want %q", tt.name, got, tt.text)
		}
		if got := h.regOf('a').Text; got != tt.record {
			t.Errorf("%s: 記録 = %q, want %q", tt.name, got, tt.record)
		}
	}
	for name, message := range map[string]string{
		"sn_failed": "候補の追加の編集（import など）を当てられなかった",
		"sn_4":      "候補の追加の編集を待たずに入れた（import などが足りないことがある）",
	} {
		h := startInsertComplete(t, "\n", Config{})
		h.keys("i")
		h.acceptSnip(name, "")
		if got := h.message(); got != message {
			t.Errorf("%s: 知らせ = %q, want %q", name, got, message)
		}
		h.steps(sessionStep{"", "<w a=\"[sum mary]\"\n\tb=\"\"></w>"}, sessionStep{"<Tab>", "<w a=\"sum mary\"\n\tb=\"|\"></w>"})
	}
}

// 本体の読めない本文（変数、閉じていない ${、展開の上限を超えるもの）の候補を確定したら、何も入れずに、理由をメッセージの行に出す。
// 打った文字とインサートモードはそのままで、確定のキーは記録しない。
//
// req: FR-496
func TestLSPSnippetUnreadable(t *testing.T) {
	for name, reason := range map[string]string{
		"sn_var": "変数 $TM_FILENAME", "sn_open": "${ が閉じていない", "sn_huge": "展開すると大きすぎる",
	} {
		h := startInsertComplete(t, "\n", Config{})
		h.keys("qai")
		h.acceptSnip(name, "")
		if got := h.message(); !strings.HasPrefix(got, "候補のスニペットを読めないので、候補を入れなかった: ") || !strings.Contains(got, reason) {
			t.Errorf("%s: 知らせ = %q, want %q", name, got, reason)
		}
		h.keys("!<Esc>q")
		h.settle()
		if got := h.text(); got != name+"!" {
			t.Errorf("%s: 本文 = %q", name, got)
		}
		if got := h.regOf('a').Text; got != "i"+name+"!\x1b" {
			t.Errorf("%s: 記録 = %q", name, got)
		}
		// 次のキーで消えた後も、:messages で読める。
		h.keys(":messages<CR>")
		h.settle()
		if got := h.message(); !strings.Contains(got, reason) {
			t.Errorf("%s: :messages = %q, want %q", name, got, reason)
		}
	}
}

// 提供者のスニペットの候補と、設定のスニペットの候補は、1 つの一覧に出る。設定のスニペットの入力位置の中で提供者のスニペットを確定すると、
// 内側の移動の後に、外側の次の入力位置へ移れる。
//
// req: FR-492, FR-495, FR-496
func TestLSPSnippetWithConfigured(t *testing.T) {
	dir := writeFiles(t, map[string]string{"s.json": `{ "s": { "prefix": "sn_aroundx", "body": "{$1|$2}" } }`})
	h := startInsertComplete(t, "\n", Config{Snippets: []config.SnippetSource{{Path: filepath.Join(dir, "s.json"), FileTypes: []string{"compft"}}}})
	h.eventually("スニペットの読み込み", func() bool { return h.e.insertComplete.snippets != nil })
	h.keys("ix sn_around")
	h.waitIMenu("sn_around,sn_aroundx")
	h.keys("<Tab><Tab><CR>")
	h.steps(sessionStep{"", "x {||}"})
	h.acceptSnip("sn_2", "")
	h.steps(
		sessionStep{"", "import w\nx {<w a=\"[sum mary]\"\n\tb=\"\"></w>|}"},
		sessionStep{"<Tab>y<Tab>z<Tab>!", "import w\nx {<w a=\"sum mary\"\n\tb=\"y\">z</w>|!|}"},
	)
}

// 提供者が返したスニペットの書式の候補を、設定のスニペットと同じく展開し、入力位置を移れる。追加の編集を一緒に当て、入力位置はそれに合わせて
// ずらす。解決を待ってから入れる候補（待つ間に続きを打ったときと、上に行が足されたときを含む）でも、本文、u で戻る範囲、マクロの記録、
// @a と . の結果は、待たない候補と同じになる。追加の編集は記録しない。
//
// req: FR-424, FR-425, FR-426, FR-494, FR-495, FR-496
func TestLSPSnippet(t *testing.T) {
	const orig, body = "\tx \n\ty \n\tz ", "<w a=\"SU\"\n\t\tb=\"b\">c</w>"
	var record string
	for _, tt := range []struct{ name, above string }{
		{"sn_1", "import w\n"},
		{"sn_2", "import w\n"},
		{"sn_3", "# added\nimport w\n"},
		{"sn_4", ""}, // 期限を過ぎたので、追加の編集は入らない
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := startInsertComplete(t, orig+"\n", Config{})
			h.keys("qaA")
			h.acceptSnip(tt.name, "SU<Tab>b<Tab>c<Esc>q")
			want := tt.above + "\tx " + body + "\n\ty \n\tz "
			if got := h.text(); got != want {
				t.Fatalf("確定の後 = %q, want %q", got, want)
			}
			got := strings.Replace(h.regOf('a').Text, tt.name, "sn_1", 1)
			if record == "" {
				record = got
			}
			if got != record || strings.Contains(got, "import") {
				t.Errorf("記録 = %q, want %q", got, record)
			}
			sent := h.completeSentCount()
			h.keys("G.?y $<CR>@a")
			h.settleInsert()
			want = tt.above + "\tx " + body + "\n\ty " + body + "\n\tz " + body
			if got := h.text(); got != want {
				t.Errorf(". と @a の後 = %q, want %q", got, want)
			}
			// 3 回の入力が 1 つずつの単位で戻る。追加の編集（と、待つ間に入った行）は、最初の入力の単位に入っている。
			h.keys("uuu")
			h.settle()
			if got := h.text(); got != orig {
				t.Errorf("u の後 = %q, want %q", got, orig)
			}
			if n := h.completeSentCount(); n != sent {
				t.Errorf("再生で問い合わせた: %d → %d", sent, n)
			}
		})
	}
}
