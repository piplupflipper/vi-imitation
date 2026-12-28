package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/rpc"
)

// 補完とシグネチャの答えのテストデータ（testdata/completion-*.json。fakels の -completion）は、2026-12-16 に、この拡張機能と同じ能力を
// 名乗って実物の言語サーバー（gopls v0.25.0、pyright 1.1.410、vtsls 0.3.0）から得た答えを写し、候補を減らしたものである。
// 問い合わせた文書の中身は、次の *Text である。手元のパスは /work に替えた。

// goplsText は、completion-gopls.json を得た Go のファイルである。補完は 7 行目の ran の後ろ、シグネチャは 9 行目の ( の後ろで求めた。
const goplsText = "package main\n\nimport \"fmt\"\n\nfunc main() {\n\tx := \"𝄞日\"; fmt.Pr\n\tran\n\tstrin\n\tfmt.Println(\n}"

// pyrightText は、completion-pyright.json を得た Python のファイルである。補完は 6 行目の defaultd の後ろ、シグネチャは 8 行目の ( の後ろで求めた。
const pyrightText = "import os\n\n\ndef f():\n    os.pa\n    defaultd\n    my_fun\n    print(\n    s = \"日本\"; os.pa"

// vtslsText は、completion-vtsls.json を得た TypeScript のファイルである。補完は 2 行目の helperF の後ろ、シグネチャは 3 行目の ( の後ろで求めた。
const vtslsText = "const s = \"日本𝄞\";\nhelperF\nMath.max(1, \ndocument.\nexport {};"

// pyrightPriText は、completion-pyright-pri.json を得た Python のファイルである。補完は 5 行目の pri の後ろで求めた。
// os を import してあるので、PRIO_PGRP の候補は os.PRIO_PGRP を入れ、追加の編集は空の配列である。
const pyrightPriText = "import os\n\n\ndef f():\n    pri"

// startCompletionHost は、fakels にテストデータ name（testdata の completion-<name>.json）で答えさせる本体の役を起動し、
// text をバッファ 1 として開いて、言語サーバーが文書を受け取るまで待つ。
func startCompletionHost(t *testing.T, name, text string, args ...string) *host {
	t.Helper()
	file, err := filepath.Abs(filepath.Join("testdata", "completion-"+name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	h := startHost(t, hostOptions{args: append([]string{"-completion", file}, args...), maxRestarts: -1})
	h.open(1, "a.go", text)
	h.diagnosticsAt(1, 1)
	return h
}

// call は、本体の役からリクエストを送り、結果を out に読む。
func (h *host) call(method string, params, out any) {
	h.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
	defer cancel()
	if err := h.conn.Call(ctx, method, params, out); err != nil {
		h.t.Fatalf("%s: %v", method, err)
	}
}

// complete は、バッファ 1 の版 1 の位置 at で completion/request を送る。
func (h *host) complete(at ext.Position, seq uint64, trigger ext.CompletionTrigger) ext.CompletionRequestResult {
	h.t.Helper()
	var res ext.CompletionRequestResult
	h.call(ext.MethodCompletionRequest, ext.CompletionRequestParams{Buffer: 1, Version: 1, Position: at, Seq: seq, Trigger: trigger}, &res)
	return res
}

// resolve は、バッファ 1 の版 1 で completion/resolve を送る。
func (h *host) resolve(seq uint64, id string) ext.CompletionResolveResult {
	h.t.Helper()
	var res ext.CompletionResolveResult
	h.call(ext.MethodCompletionResolve, ext.CompletionResolveParams{Buffer: 1, Version: 1, Seq: seq, ID: id}, &res)
	return res
}

// signature は、バッファ 1 の版 1 の位置 at で signatureHelp/request を送る。
func (h *host) signature(at ext.Position, trigger ext.SignatureHelpTrigger) ext.SignatureHelpResult {
	h.t.Helper()
	var res ext.SignatureHelpResult
	h.call(ext.MethodSignatureHelpRequest, ext.SignatureHelpParams{Buffer: 1, Version: 1, Position: at, Seq: 1, Trigger: trigger}, &res)
	return res
}

// lspRequests は、fakels が受け取った method のリクエストの params を、受け取った順に返す。
func (h *host) lspRequests(method string) []json.RawMessage {
	var out []json.RawMessage
	for _, e := range h.readLog() {
		if e.Kind == method {
			out = append(out, e.Value)
		}
	}
	return out
}

// TestCompletionCapabilities は、言語サーバーへ、補完とシグネチャの能力を基本設計のとおりに名乗ることを確かめる（snippetSupport は偽）。
//
// req: FR-430
func TestCompletionCapabilities(t *testing.T) {
	h := startCompletionHost(t, "gopls", goplsText)
	e := h.waitLog("initialize", func(e logEntry) bool { return e.Kind == "initialize" })
	var p struct {
		Capabilities struct {
			TextDocument struct {
				Completion struct {
					ContextSupport bool `json:"contextSupport"`
					CompletionItem struct {
						SnippetSupport       *bool    `json:"snippetSupport"`
						InsertReplaceSupport *bool    `json:"insertReplaceSupport"`
						LabelDetailsSupport  bool     `json:"labelDetailsSupport"`
						DocumentationFormat  []string `json:"documentationFormat"`
						ResolveSupport       struct {
							Properties []string `json:"properties"`
						} `json:"resolveSupport"`
						InsertTextModeSupport struct {
							ValueSet []int `json:"valueSet"`
						} `json:"insertTextModeSupport"`
					} `json:"completionItem"`
					CompletionList struct {
						ItemDefaults []string `json:"itemDefaults"`
					} `json:"completionList"`
				} `json:"completion"`
				SignatureHelp struct {
					ContextSupport       bool `json:"contextSupport"`
					SignatureInformation struct {
						ParameterInformation struct {
							LabelOffsetSupport bool `json:"labelOffsetSupport"`
						} `json:"parameterInformation"`
						ActiveParameterSupport bool `json:"activeParameterSupport"`
					} `json:"signatureInformation"`
				} `json:"signatureHelp"`
			} `json:"textDocument"`
		} `json:"capabilities"`
	}
	if err := json.Unmarshal(e.Value, &p); err != nil {
		t.Fatal(err)
	}
	c := p.Capabilities.TextDocument.Completion
	ci := c.CompletionItem
	if ci.SnippetSupport == nil || *ci.SnippetSupport || ci.InsertReplaceSupport == nil || !*ci.InsertReplaceSupport || !ci.LabelDetailsSupport ||
		!c.ContextSupport || !slices.Equal(ci.ResolveSupport.Properties, []string{"documentation", "detail", "additionalTextEdits"}) ||
		!slices.Equal(ci.InsertTextModeSupport.ValueSet, []int{1}) || !slices.Equal(ci.DocumentationFormat, []string{"markdown", "plaintext"}) ||
		!slices.Equal(c.CompletionList.ItemDefaults, []string{"editRange", "insertTextFormat", "data"}) {
		t.Errorf("completion capabilities = %+v", c)
	}
	s := p.Capabilities.TextDocument.SignatureHelp
	if !s.ContextSupport || !s.SignatureInformation.ParameterInformation.LabelOffsetSupport || !s.SignatureInformation.ActiveParameterSupport {
		t.Errorf("signatureHelp capabilities = %+v", s)
	}
}

// TestCompletionGopls は、gopls の答え（import していないパッケージの候補 2 つ。追加の編集は昇順）を、本体の候補の形にして答えることと、
// 契機の種類を言語サーバーへ伝えることを確かめる。言語サーバーの triggerCharacters に無い文字の後は、言語サーバーへ送らずに
// 候補 0 件で答える。gopls は解決を持たないので、解決は言語サーバーへ送らずに一覧の候補の detail で答える。
//
// req: FR-430, FR-431, FR-432
func TestCompletionGopls(t *testing.T) {
	h := startCompletionHost(t, "gopls", goplsText)
	at := pos(6, 4)
	res := h.complete(at, 1, ext.CompletionTrigger{Kind: ext.CompletionInvoked})
	want := []ext.CompletionItem{
		{
			ID: "0", Label: "rand", Description: "crypto/rand", Filter: "rand", Start: 1, End: 4, Kind: "module", Resolve: true,
			Edits: []ext.Edit{
				{Range: ext.Range{Start: pos(2, 12), End: pos(2, 12)}, Text: "\n)"},
				{Range: ext.Range{Start: pos(2, 7), End: pos(2, 7)}, Text: "(\n\t\"crypto/rand\"\n\t"},
			},
		},
		{
			ID: "1", Label: "rand", Description: "math/rand", Filter: "rand", Start: 1, End: 4, Kind: "module", Resolve: true,
			Edits: []ext.Edit{
				{Range: ext.Range{Start: pos(3, 0), End: pos(3, 0)}, Text: "\t\"math/rand\"\n)\n"},
				{Range: ext.Range{Start: pos(2, 7), End: pos(2, 7)}, Text: "(\n\t"},
			},
		},
	}
	if !res.OK || !res.Incomplete || len(res.Items) != len(want) {
		t.Fatalf("result = %+v", res)
	}
	lines := strings.Split(goplsText, "\n")
	for i, it := range res.Items {
		if it.ID != want[i].ID || it.Label != want[i].Label || it.Description != want[i].Description || it.Start != want[i].Start ||
			it.End != want[i].End || it.Kind != want[i].Kind || it.Resolve != want[i].Resolve || !slices.Equal(it.Edits, want[i].Edits) {
			t.Errorf("item %d = %+v, want %+v", i, it, want[i])
		}
		if err := it.Validate(lines[at.Line], at); err != nil {
			t.Errorf("item %d: Validate: %v", i, err)
		}
		// 追加の編集を当てると、import の宣言が括弧の形になる。
		got := applyEdits(goplsText, it.Edits)
		if !strings.Contains(got, "import (\n\t\""+it.Description+"\"\n\t\"fmt\"\n)") &&
			!strings.Contains(got, "import (\n\t\"fmt\"\n\t\""+it.Description+"\"\n)") {
			t.Errorf("item %d: text after the edits = %q", i, got)
		}
	}
	type sentContext struct {
		Position lspPosition       `json:"position"`
		Context  completionContext `json:"context"`
	}
	sent := h.lspRequests(lspCompletion)
	if len(sent) != 1 {
		t.Fatalf("textDocument/completion sent %d times", len(sent))
	}
	if c := decode[sentContext](t, sent[0]); c.Position != (lspPosition{Line: 6, Character: 4}) || c.Context != (completionContext{TriggerKind: 1}) {
		t.Errorf("sent = %+v", c)
	}
	// "." は triggerCharacters にある。"(" は無いので送らない。
	if res := h.complete(at, 2, ext.CompletionTrigger{Kind: ext.CompletionTriggerCharacter, Character: "."}); !res.OK {
		t.Errorf("trigger character: %+v", res)
	}
	if res := h.complete(at, 3, ext.CompletionTrigger{Kind: ext.CompletionTriggerCharacter, Character: "("}); !res.OK || len(res.Items) != 0 {
		t.Errorf("non-trigger character: %+v", res)
	}
	if res := h.complete(at, 4, ext.CompletionTrigger{Kind: ext.CompletionTriggerIncomplete}); !res.OK {
		t.Errorf("incomplete: %+v", res)
	}
	sent = h.lspRequests(lspCompletion)
	var kinds []completionContext
	for _, s := range sent {
		kinds = append(kinds, decode[sentContext](t, s).Context)
	}
	wantKinds := []completionContext{{TriggerKind: 1}, {TriggerKind: 2, TriggerCharacter: "."}, {TriggerKind: 3}}
	if !slices.Equal(kinds, wantKinds) {
		t.Errorf("contexts = %+v, want %+v", kinds, wantKinds)
	}
	// 解決を持たない言語サーバーでは、一覧の detail で説明を作り、追加の編集は省く（一覧の候補のまま）。
	r := h.resolve(1, "1")
	if !r.OK || r.Documentation != "```go\n\"math/rand\"\n```" || r.Format != ext.PopupMarkdown || r.Edits != nil {
		t.Errorf("resolve = %+v", r)
	}
	if n := len(h.lspRequests(lspCompletionResolve)); n != 0 {
		t.Errorf("completionItem/resolve sent %d times", n)
	}
	// 覚えていない Seq と ID。
	if r := h.resolve(99, "0"); r.OK {
		t.Errorf("resolve of an unknown seq = %+v", r)
	}
	if r := h.resolve(1, "7"); r.OK {
		t.Errorf("resolve of an unknown id = %+v", r)
	}
}

// TestCompletionPyright は、pyright の答え（自動の import の追加の編集が一覧の候補に入る）を本体の候補にし、解決で
// completionItem/resolve を送って、その答えの説明と追加の編集を答えることを確かめる。
//
// req: FR-431, FR-432
func TestCompletionPyright(t *testing.T) {
	h := startCompletionHost(t, "pyright", pyrightText)
	res := h.complete(pos(5, 12), 1, ext.CompletionTrigger{Kind: ext.CompletionInvoked})
	if !res.OK || !res.Incomplete || len(res.Items) != 2 {
		t.Fatalf("result = %+v", res)
	}
	importEdit := func(module string) []ext.Edit {
		return []ext.Edit{{Range: ext.Range{Start: pos(0, 9), End: pos(0, 9)}, Text: "\nfrom " + module + " import DefaultDict"}}
	}
	for i, module := range []string{"typing", "typing_extensions"} {
		it := res.Items[i]
		if it.Label != "DefaultDict" || it.Description != module || it.Start != 4 || it.End != 12 || it.Kind != "variable" ||
			!it.Resolve || !slices.Equal(it.Edits, importEdit(module)) {
			t.Errorf("item %d = %+v", i, it)
		}
	}
	r := h.resolve(1, "0")
	if !r.OK || r.Edits == nil || !slices.Equal(*r.Edits, importEdit("typing")) || r.Format != ext.PopupMarkdown ||
		r.Documentation != "```go\nAuto-import\n```\n\n```\nfrom typing import DefaultDict\n```" {
		t.Errorf("resolve = %+v", r)
	}
	sent := h.lspRequests(lspCompletionResolve)
	if len(sent) != 1 {
		t.Fatalf("completionItem/resolve sent %d times", len(sent))
	}
	// 一覧の候補をそのまま返す（data を含む）。
	var item struct {
		Label string `json:"label"`
		Data  struct {
			SymbolLabel string `json:"symbolLabel"`
		} `json:"data"`
		SortText string `json:"sortText"`
	}
	if err := json.Unmarshal(sent[0], &item); err != nil || item.Label != "DefaultDict" || item.Data.SymbolLabel != "DefaultDict" ||
		item.SortText != "12.9999.DefaultDict.06.typing" {
		t.Errorf("resolve request = %s", sent[0])
	}
}

// TestCompletionVtsls は、vtsls の答え（自動の import の追加の編集が一覧に無く、解決の答えにだけ入る）で、打った語に合わない候補を
// 除いて答えることと、解決の答えの追加の編集と説明を答えることを確かめる。
//
// req: FR-431, FR-432
func TestCompletionVtsls(t *testing.T) {
	h := startCompletionHost(t, "vtsls", vtslsText)
	res := h.complete(pos(1, 7), 1, ext.CompletionTrigger{Kind: ext.CompletionInvoked})
	// HTMLAllCollection は helperF に合わないので除く。
	if !res.OK || res.Incomplete || len(res.Items) != 1 {
		t.Fatalf("result = %+v", res)
	}
	it := res.Items[0]
	if it.ID != "0" || it.Label != "helperFunc" || it.Description != "./util" || it.Start != 0 || it.End != 7 || it.Kind != "function" ||
		!it.Resolve || it.Edits != nil {
		t.Errorf("item = %+v", it)
	}
	r := h.resolve(1, "0")
	wantEdits := []ext.Edit{{Range: ext.Range{Start: pos(0, 0), End: pos(0, 0)}, Text: "import { helperFunc } from \"./util\";\n\n"}}
	wantDoc := "```go\nAdd import from \"./util\"\n\nfunction helperFunc(a: number, b: string): number\n```\n\nDoubles a."
	if !r.OK || r.Edits == nil || !slices.Equal(*r.Edits, wantEdits) || r.Documentation != wantDoc || r.Format != ext.PopupMarkdown {
		t.Errorf("resolve = %+v", r)
	}
	var item struct {
		Data struct {
			Index int `json:"index"`
		} `json:"data"`
	}
	if sent := h.lspRequests(lspCompletionResolve); len(sent) != 1 || json.Unmarshal(sent[0], &item) != nil || item.Data.Index != 959 {
		t.Errorf("resolve requests = %s", sent)
	}
}

// TestSignatureHelpServe は、シグネチャの問い合わせに、言語サーバーの答えの有効なシグネチャと引数の範囲で答えることと、
// 契機を言語サーバーの triggerCharacters と retriggerCharacters で振り分けることを確かめる。
//
// req: FR-433
func TestSignatureHelpServe(t *testing.T) {
	h := startCompletionHost(t, "gopls", goplsText)
	at := pos(8, 13)
	s := h.signature(at, ext.SignatureHelpTrigger{Kind: ext.SignatureHelpTriggerCharacter, Character: "("})
	if !s.OK || s.Label != "Println(a ...any) (n int, err error)" || s.Active == nil || *s.Active != (ext.SignatureParameter{Start: 8, End: 16}) ||
		s.Count != 0 {
		t.Errorf("signature = %+v (active %+v)", s, s.Active)
	}
	// "a" は triggerCharacters に無いので、送らずに無いと答える。
	if none := h.signature(at, ext.SignatureHelpTrigger{Kind: ext.SignatureHelpTriggerCharacter, Character: "a"}); !none.OK || none.Label != "" {
		t.Errorf("non-trigger character = %+v", none)
	}
	h.signature(at, ext.SignatureHelpTrigger{Kind: ext.SignatureHelpRetrigger, Character: ")"})
	h.signature(at, ext.SignatureHelpTrigger{Kind: ext.SignatureHelpRetrigger, Character: "x"})
	var got []signatureHelpContext
	for _, raw := range h.lspRequests(lspSignatureHelp) {
		got = append(got, decode[struct {
			Context signatureHelpContext `json:"context"`
		}](t, raw).Context)
	}
	want := []signatureHelpContext{
		{TriggerKind: 2, TriggerCharacter: "("},
		{TriggerKind: 2, TriggerCharacter: ")", IsRetrigger: true},
		{TriggerKind: 3, IsRetrigger: true},
	}
	if !slices.Equal(got, want) {
		t.Errorf("contexts = %+v, want %+v", got, want)
	}

	// pyright の print( は、シグネチャが 2 つで、activeParameter が引数の数の外（5）。
	hp := startCompletionHost(t, "pyright", pyrightText)
	s = hp.signature(pos(7, 10), ext.SignatureHelpTrigger{Kind: ext.SignatureHelpTriggerCharacter, Character: "("})
	if !s.OK || !strings.HasPrefix(s.Label, "(*values: object, sep: str | None = \" \", end: str | None = \"\\n\", file: SupportsWrite[str]") ||
		s.Active != nil || s.Count != 2 || s.Index != 0 {
		t.Errorf("pyright signature = %+v (active %+v)", s, s.Active)
	}
	// vtsls の Math.max( は、引数の範囲を UTF-16 のオフセットで返す。
	hv := startCompletionHost(t, "vtsls", vtslsText)
	s = hv.signature(pos(2, 9), ext.SignatureHelpTrigger{Kind: ext.SignatureHelpTriggerCharacter, Character: "("})
	if !s.OK || s.Label != "max(...values: number[]): number" || s.Active == nil || *s.Active != (ext.SignatureParameter{Start: 4, End: 23}) {
		t.Errorf("vtsls signature = %+v (active %+v)", s, s.Active)
	}
}

// reopenAs は、バッファ 1 を、パス path、ファイルの種類 fileType、中身 goplsText で開き直す（buffer/open の送り直し）。
func (h *host) reopenAs(path, fileType string) {
	h.t.Helper()
	if err := h.conn.Notify(ext.MethodBufferOpen, ext.BufferOpenParams{Buffer: 1, Path: path, FileType: fileType, Version: 1, Text: goplsText}); err != nil {
		h.t.Fatal(err)
	}
}

// TestCompletionForget は、バッファを閉じたときと、同期する client から外したとき（言語サーバーの無いファイルの種類に変えたとき）に、
// 覚えた答えを捨てることを確かめる。どちらも、同じ client へ戻した後の解決が ok を偽で答える。
//
// req: FR-432
func TestCompletionForget(t *testing.T) {
	h := startCompletionHost(t, "gopls", goplsText)
	path := filepath.Join(h.dir, "a.go")
	h.complete(pos(6, 4), 1, ext.CompletionTrigger{Kind: ext.CompletionInvoked})
	if r := h.resolve(1, "1"); !r.OK {
		t.Fatalf("resolve before forgetting = %+v", r)
	}
	// 閉じて、同じ番号で開き直す。
	if err := h.conn.Notify(ext.MethodBufferClose, ext.BufferCloseParams{Buffer: 1}); err != nil {
		t.Fatal(err)
	}
	h.reopenAs(path, "go")
	if r := h.resolve(1, "1"); r.OK {
		t.Errorf("resolve after closing = %+v", r)
	}
	// 言語サーバーの無いファイルの種類に変えてから、go に戻す（同じ client へ戻る）。
	h.complete(pos(6, 4), 2, ext.CompletionTrigger{Kind: ext.CompletionInvoked})
	if r := h.resolve(2, "1"); !r.OK {
		t.Fatalf("resolve before changing the file type = %+v", r)
	}
	h.reopenAs(path, "text")
	h.reopenAs(path, "go")
	if r := h.resolve(2, "1"); r.OK {
		t.Errorf("resolve after changing the client = %+v", r)
	}
}

// TestCompletionClosedWhileWaiting は、答えを待つ間にバッファを閉じると、閉じた後に届いた答えを覚えないことを確かめる（PR #684 のレビュー）。
//
// req: FR-432
func TestCompletionClosedWhileWaiting(t *testing.T) {
	h := startCompletionHost(t, "gopls", goplsText, "-completion-delay", "500ms")
	f, err := h.conn.Go(ext.MethodCompletionRequest, ext.CompletionRequestParams{
		Buffer: 1, Version: 1, Position: pos(6, 4), Seq: 7, Trigger: ext.CompletionTrigger{Kind: ext.CompletionInvoked},
	})
	if err != nil {
		t.Fatal(err)
	}
	h.waitLog("textDocument/completion", func(e logEntry) bool { return e.Kind == lspCompletion })
	if err := h.conn.Notify(ext.MethodBufferClose, ext.BufferCloseParams{Buffer: 1}); err != nil {
		t.Fatal(err)
	}
	h.reopenAs(filepath.Join(h.dir, "a.go"), "go")
	var res ext.CompletionRequestResult
	select {
	case <-f.Ready():
	case <-time.After(testTimeout):
		t.Fatal("no answer")
	}
	if err := f.Result(&res); err != nil || len(res.Items) != 2 {
		t.Fatalf("answer = %+v, %v", res, err)
	}
	if r := h.resolve(7, "1"); r.OK {
		t.Errorf("resolve of an answer delivered after closing = %+v", r)
	}
}

// TestCompletionDefaultData は、解決で言語サーバーへ送り返す候補に、一覧の既定（itemDefaults）の data を補い、
// 解決の答えを変えない項目（command、commitCharacters）だけを除くことを確かめる。
//
// req: FR-432
func TestCompletionDefaultData(t *testing.T) {
	file := filepath.Join(t.TempDir(), "answers.json")
	answers := `{"completionProvider": {"resolveProvider": true}, "completion": {"isIncomplete": false, "itemDefaults": {"data": {"cache": 9}},
		"items": [{"label": "rand", "command": {"command": "x"}, "commitCharacters": ["."], "documentation": "d", "kind": 3},
		{"label": "range", "data": {"own": 1}}]}}`
	if err := os.WriteFile(file, []byte(answers), 0o600); err != nil {
		t.Fatal(err)
	}
	h := startHost(t, hostOptions{args: []string{"-completion", file}, maxRestarts: -1})
	h.open(1, "a.go", goplsText)
	h.diagnosticsAt(1, 1)
	res := h.complete(pos(6, 4), 1, ext.CompletionTrigger{Kind: ext.CompletionInvoked})
	if len(res.Items) != 2 {
		t.Fatalf("result = %+v", res)
	}
	h.resolve(1, "0")
	h.resolve(1, "1")
	sent := h.lspRequests(lspCompletionResolve)
	want := []string{`{"data":{"cache":9},"documentation":"d","kind":3,"label":"rand"}`, `{"data":{"own":1},"label":"range"}`}
	if len(sent) != 2 {
		t.Fatalf("resolve requests = %s", sent)
	}
	for i, raw := range sent {
		var got, w any
		if json.Unmarshal(raw, &got) != nil || json.Unmarshal([]byte(want[i]), &w) != nil || !reflect.DeepEqual(got, w) {
			t.Errorf("resolve request %d = %s, want %s", i, raw, want[i])
		}
	}
}

// TestCompletionResolveAfterRestart は、言語サーバーが終わって再起動した後に、前のプロセスの候補の解決を求められたら、
// 言語サーバーへ送らずに答えることを確かめる（PR #684 のレビュー）。自動の import が解決の答えにだけある vtsls の候補は、editsDropped を
// 立てて答え、本体に「追加の編集を当てられなかった」を知らせさせる。一覧の候補が import を持つ pyright の候補と、追加の編集の要らない
// pyright の print は、ok を真にして edits を省き、知らせさせない。#913 の回帰を守るのは、この pyright の 2 行である。
// gopls は解決を持たないので staleResolve を通らず、#913 の直しの前から同じ答えになる。この行は、その答えが変わらないことを見る。
//
// req: FR-432
func TestCompletionResolveAfterRestart(t *testing.T) {
	for _, tc := range []struct {
		name, data, text string
		at               ext.Position
		label            string
		listEdits        bool
		dropped          bool
	}{
		{"vtsls", "vtsls", vtslsText, pos(1, 7), "helperFunc", false, true},
		{"pyright auto import", "pyright", pyrightText, pos(5, 12), "DefaultDict", true, false},
		{"pyright print", "pyright-pri", pyrightPriText, pos(4, 7), "print", false, false},
		{"gopls", "gopls", goplsText, pos(6, 4), "rand", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := startCompletionHost(t, tc.data, tc.text)
			res := h.complete(tc.at, 1, ext.CompletionTrigger{Kind: ext.CompletionInvoked})
			if len(res.Items) == 0 || res.Items[0].Label != tc.label || (len(res.Items[0].Edits) > 0) != tc.listEdits {
				t.Fatalf("result = %+v", res)
			}
			first := h.waitLog("start", func(e logEntry) bool { return e.Kind == "start" }).Pid
			// fakels は CRASH を含む文書で終わる。再起動して文書を受け取るまで待つ。
			h.change(1, edit(4, 0, 4, 0, "CRASH "))
			h.waitLog("restarted didOpen", func(e logEntry) bool { return e.Kind == lspDidOpen && e.Pid != first })
			var r ext.CompletionResolveResult
			h.call(ext.MethodCompletionResolve, ext.CompletionResolveParams{Buffer: 1, Version: 2, Seq: 1, ID: res.Items[0].ID}, &r)
			checkUnsentResolve(t, r, tc.dropped)
			if n := len(h.lspRequests(lspCompletionResolve)); n != 0 {
				t.Errorf("completionItem/resolve sent %d times", n)
			}
		})
	}
}

// TestCompletionResolveExitWhileWaiting は、解決の答えを待つ間に言語サーバーが終わったときも、再起動の後と同じ規則で答えることを
// 確かめる（#913）。fakels を SIGSTOP で止めて解決を送り、答えが届かないうちに SIGKILL で終わらせる。
//
// req: FR-432
func TestCompletionResolveExitWhileWaiting(t *testing.T) {
	for _, tc := range []struct {
		name, data, text string
		at               ext.Position
		dropped          bool
	}{
		{"vtsls", "vtsls", vtslsText, pos(1, 7), true},
		{"pyright print", "pyright-pri", pyrightPriText, pos(4, 7), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := startCompletionHost(t, tc.data, tc.text)
			if res := h.complete(tc.at, 1, ext.CompletionTrigger{Kind: ext.CompletionInvoked}); len(res.Items) == 0 {
				t.Fatalf("result = %+v", res)
			}
			checkUnsentResolve(t, h.resolveWhileExiting(1, "0"), tc.dropped)
		})
	}
}

// resolveWhileExiting は、fakels を SIGSTOP で止めて completion/resolve を送り、答えが届かないうちに SIGKILL で終わらせて、答えを返す。
func (h *host) resolveWhileExiting(seq uint64, id string) ext.CompletionResolveResult {
	h.t.Helper()
	pid := h.waitLog("start", func(e logEntry) bool { return e.Kind == "start" }).Pid
	if err := syscall.Kill(pid, syscall.SIGSTOP); err != nil {
		h.t.Fatal(err)
	}
	h.waitStopped(pid)
	f, err := h.conn.Go(ext.MethodCompletionResolve, ext.CompletionResolveParams{Buffer: 1, Version: 1, Seq: seq, ID: id})
	if err != nil {
		h.t.Fatal(err)
	}
	// ping の答えは、解決を言語サーバーへ送った後に届く（メッセージは届いた順に処理する）。
	h.ping(testTimeout)
	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
		h.t.Fatal(err)
	}
	select {
	case <-f.Ready():
	case <-time.After(testTimeout):
		h.t.Fatal("no answer")
	}
	var r ext.CompletionResolveResult
	if err := f.Result(&r); err != nil {
		h.t.Fatal(err)
	}
	return r
}

// waitStopped は、SIGSTOP を送った fakels（このテストのプロセスの子）のすべてのスレッドが止まるまで待つ。
// kill が戻った時点では、シグナルを受け取っていないスレッドがまだ動き、届いたリクエストに答えることがある（#1032）。
// 終わる前に止まることを前提にする。終わっていれば、終了の状態を cmd.Wait の代わりに回収してしまうので、テストを失敗にする。
func (h *host) waitStopped(pid int) {
	h.t.Helper()
	var ws syscall.WaitStatus
	for {
		_, err := syscall.Wait4(pid, &ws, syscall.WUNTRACED, nil)
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if err != nil || !ws.Stopped() {
			h.t.Fatalf("wait for fakels (pid %d) to stop: status %#x, %v", pid, ws, err)
		}
		return
	}
}

// TestCompletionResolveRustAnalyzer は、一覧の候補に import でない追加の編集を入れ、use の行は解決でだけ返す言語サーバーの候補を
// 解決できないとき、本体に「追加の編集を当てられなかった」を知らせさせる形で答えることを確かめる（PR #915 のレビュー）。
// 答えの形は、rust-analyzer 0.3.3162 のものである（2026-12-25 に確かめた）。& の挿入は、式が 1 行ならカーソルの行に、
// 複数の行にわたれば別の行に入る。use の要る helper_method は editsDropped を立て、& を持つ候補は ok を偽で答える
// （本体は & を当てたうえで知らせる）。
//
// req: FR-432
func TestCompletionResolveRustAnalyzer(t *testing.T) {
	const text = "\n\nfn f(sval: S) {\n    takes(\n        sval\n            .hel\n    );\n}"
	at := pos(5, 16)
	after := map[string]func(*host, string) ext.CompletionResolveResult{
		"after a restart": func(h *host, id string) ext.CompletionResolveResult {
			first := h.waitLog("start", func(e logEntry) bool { return e.Kind == "start" }).Pid
			h.change(1, edit(0, 0, 0, 0, "CRASH "))
			h.waitLog("restarted didOpen", func(e logEntry) bool { return e.Kind == lspDidOpen && e.Pid != first })
			var r ext.CompletionResolveResult
			h.call(ext.MethodCompletionResolve, ext.CompletionResolveParams{Buffer: 1, Version: 2, Seq: 1, ID: id}, &r)
			return r
		},
		"exit while waiting": func(h *host, id string) ext.CompletionResolveResult { return h.resolveWhileExiting(1, id) },
		"pushed out": func(h *host, id string) ext.CompletionResolveResult {
			for seq := uint64(2); seq <= maxAnswersPerAnchor+1; seq++ {
				h.complete(at, seq, ext.CompletionTrigger{Kind: ext.CompletionInvoked})
			}
			return h.resolve(1, id)
		},
	}
	for place, start := range map[string]string{
		"cursor line":  `{"line": 5, "character": 12}`,
		"another line": `{"line": 4, "character": 8}`,
	} {
		answers := `{"completionProvider": {"resolveProvider": true}, "completion": {"isIncomplete": true, "items": [
			{"label": "&helper_method", "filterText": "helper_method", "additionalTextEdits": [{"range": {"start": ` + start + `, "end": ` + start + `}, "newText": "&"}]},
			{"label": "helper_method"}]},
			"resolve": {"label": "helper_method", "additionalTextEdits": [
				{"range": {"start": {"line": 0, "character": 0}, "end": {"line": 0, "character": 0}}, "newText": "use crate::other::HelperTrait;\n\n"}]}}`
		for scene, resolve := range after {
			for id, name := range []string{"reference", "import"} {
				t.Run(place+"/"+scene+"/"+name, func(t *testing.T) {
					file := filepath.Join(t.TempDir(), "answers.json")
					if err := os.WriteFile(file, []byte(answers), 0o600); err != nil {
						t.Fatal(err)
					}
					h := startHost(t, hostOptions{args: []string{"-completion", file}, maxRestarts: -1})
					h.open(1, "a.go", text)
					h.diagnosticsAt(1, 1)
					res := h.complete(at, 1, ext.CompletionTrigger{Kind: ext.CompletionInvoked})
					if len(res.Items) != 2 || len(res.Items[0].Edits) != 1 || res.Items[1].Edits != nil {
						t.Fatalf("result = %+v", res)
					}
					r := resolve(h, strconv.Itoa(id))
					if name == "import" {
						checkUnsentResolve(t, r, true)
					} else if r.OK {
						t.Errorf("resolve = %+v, want ok false", r)
					}
				})
			}
		}
	}
}

// checkUnsentResolve は、言語サーバーの答えを使わずに答えた解決 r を確かめる。dropped なら、edits が空の配列で editsDropped が真であること、
// そうでなければ、ok が真で edits を省いていること（本体が一覧の候補の edits を使い、知らせを出さない形）を見る。
func checkUnsentResolve(t *testing.T, r ext.CompletionResolveResult, dropped bool) {
	t.Helper()
	switch {
	case dropped:
		if !r.OK || !r.EditsDropped || r.Edits == nil || len(*r.Edits) != 0 {
			t.Errorf("resolve = %+v, want editsDropped", r)
		}
	case !r.OK || r.EditsDropped || r.Edits != nil:
		t.Errorf("resolve = %+v, want ok with the edits omitted", r)
	}
}

// TestCompletionResolveSendsItem は、解決で言語サーバーへ送り返す候補が、一覧の候補から command と commitCharacters だけを
// 除いたものであることを、実物の答えのテストデータで確かめる（PR #684 の再レビューの必須）。
// pyright 1.1.410 は、送られた候補の additionalTextEdits から解決の答えの追加の編集を作り、欄が無いと label から作り直す
// （typing_extensions の DefaultDict に from typing import DefaultDict を返した）。このため、typing_extensions の DefaultDict と、
// 追加の編集が空の配列の PRIO_PGRP が、additionalTextEdits を持ったまま送られることを見る。
//
// req: FR-432
func TestCompletionResolveSendsItem(t *testing.T) {
	for _, tc := range []struct {
		name, data, text string
		at               ext.Position
		id, label        string
	}{
		{"pyright typing_extensions", "pyright", pyrightText, pos(5, 12), "1", "DefaultDict"},
		{"pyright PRIO_PGRP", "pyright-pri", pyrightPriText, pos(4, 7), "1", "PRIO_PGRP"},
		{"vtsls", "vtsls", vtslsText, pos(1, 7), "0", "helperFunc"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := startCompletionHost(t, tc.data, tc.text)
			h.complete(tc.at, 1, ext.CompletionTrigger{Kind: ext.CompletionInvoked})
			h.resolve(1, tc.id)
			sent := h.lspRequests(lspCompletionResolve)
			if len(sent) != 1 {
				t.Fatalf("resolve requests = %s", sent)
			}
			// テストデータの一覧の候補のうち、ID の候補（並べた後の添字）を探して、送った候補と比べる。
			raw, err := os.ReadFile(filepath.Join("testdata", "completion-"+tc.data+".json"))
			if err != nil {
				t.Fatal(err)
			}
			var file struct {
				Completion struct {
					Items []map[string]any `json:"items"`
				} `json:"completion"`
			}
			if err := json.Unmarshal(raw, &file); err != nil {
				t.Fatal(err)
			}
			var got map[string]any
			if err := json.Unmarshal(sent[0], &got); err != nil {
				t.Fatal(err)
			}
			if got["label"] != tc.label {
				t.Fatalf("sent label %v, want %s", got["label"], tc.label)
			}
			var want map[string]any
			for _, it := range file.Completion.Items {
				if it["label"] == tc.label && reflect.DeepEqual(it["labelDetails"], got["labelDetails"]) {
					want = it
				}
			}
			delete(want, "command")
			delete(want, "commitCharacters")
			if !reflect.DeepEqual(got, want) {
				t.Errorf("sent %s,\nwant %v", sent[0], want)
			}
			if tc.data != "vtsls" {
				if _, ok := got["additionalTextEdits"]; !ok {
					t.Error("additionalTextEdits was not sent back")
				}
			}
		})
	}
}

// TestCompletionResolveEvicted は、同じ起点で maxAnswersPerAnchor を超えて押し出された答えの候補の解決に、言語サーバーへ送らず、
// 再起動の後と同じ規則で答えることを確かめる。一覧の候補が追加の編集を持たない vtsls の候補は editsDropped を立て、
// 持つ pyright の候補と、解決を持たない gopls の候補は、ok を真にして edits を省く（本体は一覧の候補の edits のまま入れ、知らせない。#913）。
// pyright の、一覧が追加の編集を持たない候補（print と、追加の編集が [] の PRIO_PGRP）も、pyright は自動の import を一覧に入れる
// 言語サーバーなので edits を省き、「追加の編集を当てられなかった」を知らせさせない（PR #684 の再レビューの推奨）。
//
// req: FR-432
func TestCompletionResolveEvicted(t *testing.T) {
	for _, tc := range []struct {
		name, data, text string
		at               ext.Position
		id               string
		dropped          bool
	}{
		{"vtsls", "vtsls", vtslsText, pos(1, 7), "0", true},
		{"pyright", "pyright", pyrightText, pos(5, 12), "0", false},
		{"pyright print", "pyright-pri", pyrightPriText, pos(4, 7), "0", false},
		{"pyright PRIO_PGRP", "pyright-pri", pyrightPriText, pos(4, 7), "1", false},
		{"gopls", "gopls", goplsText, pos(6, 4), "0", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := startCompletionHost(t, tc.data, tc.text)
			for seq := uint64(1); seq <= maxAnswersPerAnchor+1; seq++ {
				if res := h.complete(tc.at, seq, ext.CompletionTrigger{Kind: ext.CompletionInvoked}); len(res.Items) == 0 {
					t.Fatalf("seq %d: no items", seq)
				}
			}
			checkUnsentResolve(t, h.resolve(1, tc.id), tc.dropped)
			if n := len(h.lspRequests(lspCompletionResolve)); n != 0 {
				t.Errorf("completionItem/resolve sent %d times", n)
			}
			// 押し出されていない答えは、ふつうに解決する。
			if r := h.resolve(maxAnswersPerAnchor+1, "0"); !r.OK || r.EditsDropped {
				t.Errorf("resolve of the latest answer = %+v", r)
			}
		})
	}
}

// TestCompletionCancel は、言語サーバーの答えを待つ間も ping に答えることと、本体の $/cancel を言語サーバーへの $/cancelRequest に
// 伝えること、取り消した問い合わせに RequestCancelled（-32800）で答えることを確かめる。
//
// req: FR-430
func TestCompletionCancel(t *testing.T) {
	h := startCompletionHost(t, "gopls", goplsText, "-completion-delay", "1m")
	f, err := h.conn.Go(ext.MethodCompletionRequest, ext.CompletionRequestParams{
		Buffer: 1, Version: 1, Position: pos(6, 4), Seq: 1, Trigger: ext.CompletionTrigger{Kind: ext.CompletionInvoked},
	})
	if err != nil {
		t.Fatal(err)
	}
	h.waitLog("textDocument/completion", func(e logEntry) bool { return e.Kind == lspCompletion })
	// 言語サーバーの答えを待つ間も、ping に 500 ms で答える（応答を待つ処理が、メッセージを処理する goroutine を塞がない）。
	for range 3 {
		h.ping(500 * time.Millisecond)
	}
	// Future.Cancel は答えを待つのをやめるので、$/cancel を直に送り、答えを受け取る。
	if err := h.conn.Notify(rpc.CancelMethod, rpc.CancelParams{ID: f.ID()}); err != nil {
		t.Fatal(err)
	}
	h.waitLog("completion cancelled", func(e logEntry) bool { return e.Kind == "completion cancelled" })
	select {
	case <-f.Ready():
	case <-time.After(testTimeout):
		t.Fatal("no answer to the cancelled request")
	}
	var rerr *rpc.Error
	if err := f.Result(nil); !errors.As(err, &rerr) || rerr.Code != -32800 {
		t.Errorf("answer to the cancelled request = %v, want RequestCancelled", err)
	}
	h.ping(time.Second)
}
