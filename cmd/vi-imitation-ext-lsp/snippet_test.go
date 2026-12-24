package main

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/ext"
)

// htmlText は、completion-html.json を得た HTML のファイルである。補完は 2 行目の hr の後ろで求めた。答えは、2026-12-24 に、
// この拡張機能と同じ能力（snippetSupport は true）を名乗って vscode-html-language-server（vscode-langservers-extracted 4.10.0）から得たものを
// 写し、候補を減らして、説明を短くしたものである。
const htmlText = "<p>日本𝄞</p>\n<p>日本𝄞</p><a hr"

// startHTMLHost は、fakels に completion-html.json で答えさせる本体の役を、言語サーバーの設定 extra を足して起動し、htmlText を開く。
func startHTMLHost(t *testing.T, apiVersion string, extra map[string]any) *host {
	t.Helper()
	file, err := filepath.Abs(filepath.Join("testdata", "completion-html.json"))
	if err != nil {
		t.Fatal(err)
	}
	h := startHost(t, hostOptions{args: []string{"-completion", file}, extra: extra, maxRestarts: -1, apiVersion: apiVersion})
	h.open(1, "a.go", htmlText)
	h.diagnosticsAt(1, 1)
	return h
}

// sentCapabilities は、言語サーバーが initialize で受け取った能力の JSON を返す。
func (h *host) sentCapabilities() json.RawMessage {
	h.t.Helper()
	e := h.waitLog("initialize", func(e logEntry) bool { return e.Kind == "initialize" })
	var p struct {
		Capabilities json.RawMessage `json:"capabilities"`
	}
	if err := json.Unmarshal(e.Value, &p); err != nil {
		h.t.Fatal(err)
	}
	return p.Capabilities
}

// compactJSON は、JSON の空白を除く。
func compactJSON(t *testing.T, raw []byte) string {
	t.Helper()
	var b bytes.Buffer
	if err := json.Compact(&b, raw); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// TestSnippetSupport は、言語サーバーの設定の snippetSupport が真のときだけ、言語サーバーへ snippetSupport を true と名乗り（ほかの能力は
// 変えない）、スニペットの書式の候補を Snippet を真にして本体へ渡すことを確かめる。省いたときと false のときは、名乗る能力は
// clientCapabilities のままで、スニペットの書式の候補を捨てる。
//
// req: FR-496
func TestSnippetSupport(t *testing.T) {
	at := pos(1, len("<p>日本𝄞</p><a hr"))
	for _, extra := range []map[string]any{nil, {"snippetSupport": false}} {
		h := startHTMLHost(t, "", extra)
		if got := compactJSON(t, h.sentCapabilities()); got != compactJSON(t, []byte(clientCapabilities)) {
			t.Errorf("%v: capabilities = %s", extra, got)
		}
		if res := h.complete(at, 1, ext.CompletionTrigger{Kind: ext.CompletionInvoked}); !res.OK || len(res.Items) != 0 {
			t.Errorf("%v: result = %+v, want no items", extra, res)
		}
	}

	h := startHTMLHost(t, "", map[string]any{"snippetSupport": true})
	var got, want map[string]any
	if err := json.Unmarshal(h.sentCapabilities(), &got); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(clientCapabilities), &want); err != nil {
		t.Fatal(err)
	}
	item := want["textDocument"].(map[string]any)["completion"].(map[string]any)["completionItem"].(map[string]any)
	item["snippetSupport"] = true
	if !reflect.DeepEqual(got, want) {
		t.Errorf("capabilities = %v, want %v", got, want)
	}
	res := h.complete(at, 1, ext.CompletionTrigger{Kind: ext.CompletionInvoked})
	start := at.Byte - len("hr")
	if !res.OK || res.Incomplete || !reflect.DeepEqual(res.Items, []ext.CompletionItem{
		{ID: "0", Label: "href", Text: `href="$1"`, Snippet: true, Start: start, End: at.Byte, Kind: "value", Resolve: true},
		{ID: "1", Label: "hreflang", Text: `hreflang="$1"`, Snippet: true, Start: start, End: at.Byte, Kind: "value", Resolve: true},
	}) {
		t.Errorf("result = %+v", res)
	}
	if r := h.resolve(1, "0"); !r.OK || !strings.HasPrefix(r.Documentation, "Contains a URL") || r.Edits != nil {
		t.Errorf("resolve = %+v", r)
	}
}

// TestSnippetSupportOldHost は、スニペットの書式の候補を展開できない古い本体（拡張機能 API 0.50.0）には、設定の snippetSupport が真でも、
// 言語サーバーへ名乗らず、候補も渡さず、そのことを知らせることを確かめる。
//
// req: FR-496
func TestSnippetSupportOldHost(t *testing.T) {
	h := startHTMLHost(t, "0.50.0", map[string]any{"snippetSupport": true})
	if m := receive(t, h.msgs, "message/show"); m.Level != ext.MessageWarning ||
		m.Text != "本体の拡張機能 API の版が 0.51.0 より古いので、言語サーバー fakels の snippetSupport を使わない" {
		t.Errorf("message = %+v", m)
	}
	if got := compactJSON(t, h.sentCapabilities()); got != compactJSON(t, []byte(clientCapabilities)) {
		t.Errorf("capabilities = %s", got)
	}
	if res := h.complete(pos(1, len("<p>日本𝄞</p><a hr")), 1, ext.CompletionTrigger{Kind: ext.CompletionInvoked}); len(res.Items) != 0 {
		t.Errorf("result = %+v, want no items", res)
	}
}

// TestSnippetItems は、スニペットの書式の候補の形ごとに、入れる文字列、範囲、Snippet を確かめる。範囲は空白を含んでよく、
// InsertReplaceEdit は insert の範囲を使い、書式は一覧の既定（itemDefaults）でも決まる。書式の無い候補の扱いは、snippetSupport が偽のときと
// 同じである。
//
// req: FR-431, FR-496
func TestSnippetItems(t *testing.T) {
	const line = `  "my k" x` // カーソルは k の後ろ（7）
	edit := func(rng string) string {
		return `"insertTextFormat": 2, "filterText": "\"my key\"", "textEdit": {"newText": "\"my key\": $1", ` + rng + `}}`
	}
	whole, before := `{"start": {"line": 0, "character": 2}, "end": {"line": 0, "character": 8}}`, `{"start": {"line": 0, "character": 2}, "end": {"line": 0, "character": 7}}`
	for _, tc := range []struct {
		name, item, extra string
		want              []ext.CompletionItem
	}{
		{
			name: "空白を含む範囲（vscode-json-language-server のキー）", item: `{"label": "my key", ` + edit(`"range": `+whole),
			want: []ext.CompletionItem{{ID: "0", Label: "my key", Text: `"my key": $1`, Filter: `"my key"`, Snippet: true, Start: 2, End: 8}},
		},
		{
			name: "InsertReplaceEdit", item: `{"label": "my key", ` + edit(`"insert": `+before+`, "replace": `+whole),
			want: []ext.CompletionItem{{ID: "0", Label: "my key", Text: `"my key": $1`, Filter: `"my key"`, Snippet: true, Start: 2, End: 7}},
		},
		{
			name: "一覧の既定の書式", item: `{"label": "key", "insertText": "key($0)"}, {"label": "kex", "insertTextFormat": 1}`, extra: `, "itemDefaults": {"insertTextFormat": 2}`,
			want: []ext.CompletionItem{
				{ID: "0", Label: "kex", Start: 6, End: 7},
				{ID: "1", Label: "key", Text: "key($0)", Snippet: true, Start: 6, End: 7},
			},
		},
		{
			name: "名前と同じ本文", item: `{"label": "key", "insertTextFormat": 2}`,
			want: []ext.CompletionItem{{ID: "0", Label: "key", Snippet: true, Start: 6, End: 7}},
		},
		{
			name: "書式の無い候補の、空白を含む範囲", item: `{"label": "my key", "filterText": "\"my key\"", "textEdit": {"newText": "x", "range": ` + whole + `}}`,
			want: []ext.CompletionItem{},
		},
	} {
		r := &request{enc: encUTF16, lines: lines{line}, version: 1, languageID: "json"}
		res, _ := completionResult(json.RawMessage(`{"items": [`+tc.item+`]`+tc.extra+`}`), r, ext.Position{Byte: 7}, false, true, t.Logf)
		if !reflect.DeepEqual(res.Items, tc.want) {
			t.Errorf("%s: items = %+v, want %+v", tc.name, res.Items, tc.want)
		}
		for _, it := range res.Items {
			if err := it.Validate(line, ext.Position{Byte: 7}); err != nil {
				t.Errorf("%s: Validate: %v", tc.name, err)
			}
		}
	}
}
