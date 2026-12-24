package main

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/ext"
)

// compLine は、補完の位置の直しのテストのカーソルの行である。
// バイトの位置: a=0、空白=1、𝄞=2〜5、日=6〜8、f=9、o=10、行末=11。
// UTF-16 の位置: a=0、空白=1、𝄞=2〜3（サロゲートペア）、日=4、f=5、o=6、行末=7。
const compLine = "a 𝄞日fo"

// compRequest は、compLine を 2 行目（行の番号 1）に持つ文書の問い合わせである。
func compRequest(enc encoding) *request {
	return &request{enc: enc, lines: lines{"import x", compLine, "next"}, finalNewline: true, version: 3, languageID: "go"}
}

// compCursor は、compLine の行末のカーソルである。
var compCursor = ext.Position{Line: 1, Byte: len(compLine)}

// runCompletion は、items（CompletionItem の JSON の列）と、一覧の残りの項目 extra（"isIncomplete" など。空なら省く）で
// completionResult を呼ぶ。
func runCompletion(t *testing.T, enc encoding, extra string, items ...string) (ext.CompletionRequestResult, []keptItem) {
	t.Helper()
	raw := `{"items": [` + strings.Join(items, ",") + `]`
	if extra != "" {
		raw += "," + extra
	}
	raw += "}"
	return completionResult(json.RawMessage(raw), compRequest(enc), compCursor, false, false, func(string, ...any) {})
}

// TestCompletionPrefixOnly は、語の途中（"a 𝄞日f|o" の f の後ろ）の候補の置き換える範囲の終わりを、カーソルに切り詰めることを確かめる
// （カーソルの後ろの文字を消さない。#683 のレビューの裁定要 2 への決め）。ふつうの TextEdit でカーソルの後ろまで返した候補（gopls）も、
// InsertReplaceEdit の replace がカーソルの後ろまでの候補（insert を使う）も、カーソルまでになる。
//
// req: FR-431
func TestCompletionPrefixOnly(t *testing.T) {
	cursor := ext.Position{Line: 1, Byte: 10}
	for _, item := range []string{
		textEditItem("foo", 5, 7, "foo"),
		`{"label": "foo", "textEdit": {"newText": "foo", "insert": {"start": {"line": 1, "character": 5}, "end": {"line": 1, "character": 6}}, "replace": {"start": {"line": 1, "character": 5}, "end": {"line": 1, "character": 7}}}}`,
	} {
		raw := json.RawMessage(`{"items": [` + item + `]}`)
		res, _ := completionResult(raw, compRequest(encUTF16), cursor, false, false, func(string, ...any) {})
		if len(res.Items) != 1 || res.Items[0].Start != 9 || res.Items[0].End != 10 {
			t.Errorf("%s: items = %+v, want [9, 10)", item, res.Items)
		}
	}
}

// TestCompletionTrimAfterCursor は、ふつうの範囲のうちカーソルより後ろの部分が語の文字だけのときに限って終わりをカーソルに切り詰め、
// 語の文字でない文字（閉じの引用符など）を含むときは言語サーバーの範囲のまま使うことを確かめる（#683 の再レビューの必須への決め）。
// InsertReplaceEdit の insert と、一覧の既定の { insert, replace } は insert のまま使う。
//
// req: FR-431
func TestCompletionTrimAfterCursor(t *testing.T) {
	edit := func(s, e int, text string) string {
		return fmt.Sprintf(`{"label": %q, "textEdit": {"range": {"start": {"line": 0, "character": %d}, "end": {"line": 0, "character": %d}}, "newText": %q}}`, text, s, e, text)
	}
	for _, tc := range []struct {
		name, line  string
		cursor      int
		item, extra string
		start, end  int
	}{
		// os.pa|getcwd() の path: 後ろの getcwd は語の文字だけなので切る。
		{name: "word after the cursor", line: "os.pagetcwd()", cursor: 5, item: edit(3, 11, "path"), start: 3, end: 5},
		// d["ke|"] の "keyname": 後ろは閉じの引用符なので範囲のまま（切ると引用符が二重になる）。
		{name: "closing quote", line: `d["ke"]`, cursor: 5, item: edit(2, 6, `"keyname"`), start: 2, end: 6},
		// d["k|e"] の "keyname": 後ろは e と引用符の混ざりなので範囲のまま。
		{name: "word and quote", line: `d["ke"]`, cursor: 4, item: edit(2, 6, `"keyname"`), start: 2, end: 6},
		{
			name: "InsertReplaceEdit", line: "fmt.SpPrintln", cursor: 6, start: 4, end: 6,
			item: `{"label": "Sprint", "textEdit": {"newText": "Sprint", "insert": {"start": {"line": 0, "character": 4}, "end": {"line": 0, "character": 6}}, "replace": {"start": {"line": 0, "character": 4}, "end": {"line": 0, "character": 13}}}}`,
		},
		{
			name: "default insert and replace", line: `d["ke"]`, cursor: 5, start: 2, end: 5, item: `{"label": "\"keyname\""}`,
			extra: `, "itemDefaults": {"editRange": {"insert": {"start": {"line": 0, "character": 2}, "end": {"line": 0, "character": 5}}, "replace": {"start": {"line": 0, "character": 2}, "end": {"line": 0, "character": 6}}}}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &request{enc: encUTF16, lines: lines{tc.line}, version: 1, languageID: "python"}
			raw := json.RawMessage(`{"items": [` + tc.item + `]` + tc.extra + `}`)
			res, _ := completionResult(raw, r, ext.Position{Byte: tc.cursor}, false, false, func(string, ...any) {})
			if len(res.Items) != 1 || res.Items[0].Start != tc.start || res.Items[0].End != tc.end {
				t.Errorf("items = %+v, want [%d, %d)", res.Items, tc.start, tc.end)
			}
		})
	}
}

// textEditItem は、範囲を 1 行目の文字の位置 [s, e) にした textEdit を持つ候補の JSON を返す。
func textEditItem(label string, s, e int, newText string) string {
	return fmt.Sprintf(`{"label": %q, "textEdit": {"range": {"start": {"line": 1, "character": %d}, "end": {"line": 1, "character": %d}}, "newText": %q}}`,
		label, s, e, newText)
}

// TestCompletionRanges は、候補の置き換える範囲を、UTF-16（と UTF-8）の文字の位置からカーソルの行のバイトの位置に直すことと、
// 使えない範囲の候補を捨てることを確かめる。
// 多バイト文字とサロゲートペアの後ろ、サロゲートペアの間を指す位置（文字の先頭へ寄せる）、行末より後ろ（行末へ寄せる）、
// 行をまたぐ範囲（捨てる）、別の行の範囲、カーソルを含まない範囲、空白を含む範囲を見る。
//
// req: FR-431
func TestCompletionRanges(t *testing.T) {
	for _, tc := range []struct {
		name       string
		enc        encoding
		item       string
		start, end int
		text       string
		dropped    bool
	}{
		{name: "after a surrogate pair", item: textEditItem("foo", 5, 7, "foo"), start: 9, end: 11},
		{name: "utf-8", enc: encUTF8, item: textEditItem("foo", 9, 11, "foo"), start: 9, end: 11},
		{name: "utf-32", enc: encUTF32, item: textEditItem("foo", 4, 6, "foo"), start: 9, end: 11},
		{name: "end beyond the line end", item: textEditItem("foo", 5, 99, "foo"), start: 9, end: 11},
		{name: "empty at the line end", item: textEditItem("bar", 7, 7, "bar"), start: 11, end: 11},
		{name: "start between a surrogate pair", item: textEditItem("𝄞日foo", 3, 7, "𝄞日foo"), start: 2, end: 11},
		{name: "newText differs from label", item: textEditItem("foo", 5, 7, "foo()"), start: 9, end: 11, text: "foo()"},
		{
			// 終わりの文字の位置（7）はカーソルの行に直すとカーソルを含むので、行の検査だけが捨てる（PR #684 のレビューの必須 1）。
			name:    "spans lines",
			item:    `{"label": "foo", "textEdit": {"range": {"start": {"line": 1, "character": 5}, "end": {"line": 2, "character": 7}}, "newText": "foo"}}`,
			dropped: true,
		},
		{
			name:    "on another line",
			item:    `{"label": "foo", "textEdit": {"range": {"start": {"line": 2, "character": 0}, "end": {"line": 2, "character": 2}}, "newText": "foo"}}`,
			dropped: true,
		},
		{name: "does not contain the cursor", item: textEditItem("a", 0, 1, "a"), dropped: true},
		{
			// filterText は打った語 " 𝄞日fo" に合うので、空白の検査だけが捨てる（PR #684 のレビューの必須 1）。
			name:    "contains a space",
			item:    `{"label": "x", "filterText": " 𝄞日foo", "textEdit": {"range": {"start": {"line": 1, "character": 1}, "end": {"line": 1, "character": 7}}, "newText": "x"}}`,
			dropped: true,
		},
		{name: "empty newText", item: textEditItem("foo", 5, 7, ""), dropped: true},
		{name: "snippet", item: `{"label": "foo", "insertTextFormat": 2, "insertText": "foo($1)"}`, dropped: true},
		{name: "no range: the word before the cursor", item: `{"label": "日foo"}`, start: 6, end: 11},
		{name: "insertText", item: `{"label": "日foo", "insertText": "日foo(x)"}`, start: 6, end: 11, text: "日foo(x)"},
		{
			name:  "InsertReplaceEdit uses insert",
			item:  `{"label": "foo", "textEdit": {"newText": "foo", "insert": {"start": {"line": 1, "character": 5}, "end": {"line": 1, "character": 7}}, "replace": {"start": {"line": 1, "character": 5}, "end": {"line": 1, "character": 7}}}}`,
			start: 9, end: 11,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, kept := runCompletion(t, tc.enc, "", tc.item)
			if !res.OK {
				t.Fatal("ok = false")
			}
			if tc.dropped {
				if len(res.Items) != 0 {
					t.Errorf("items = %+v, want dropped", res.Items)
				}
				return
			}
			if len(res.Items) != 1 || len(kept) != 1 {
				t.Fatalf("items = %+v", res.Items)
			}
			it := res.Items[0]
			if it.Start != tc.start || it.End != tc.end || it.Text != tc.text || it.ID != "0" {
				t.Errorf("item = %+v, want [%d, %d) text %q", it, tc.start, tc.end, tc.text)
			}
			if err := it.Validate(compLine, ext.Position{Line: 1, Byte: compCursor.Byte}); err != nil {
				t.Errorf("Validate: %v", err)
			}
		})
	}
}

// TestCompletionDefaults は、一覧の既定（itemDefaults）の editRange（Range と { insert, replace }）と insertTextFormat を使うことを確かめる。
//
// req: FR-431
func TestCompletionDefaults(t *testing.T) {
	res, _ := runCompletion(t, encUTF16, `"itemDefaults": {"editRange": {"start": {"line": 1, "character": 5}, "end": {"line": 1, "character": 7}}}`,
		`{"label": "foo"}`, textEditItem("ox", 6, 7, "ox"))
	if len(res.Items) != 2 || res.Items[0].Start != 9 || res.Items[1].Start != 10 {
		t.Errorf("editRange Range: items = %+v", res.Items)
	}
	res, _ = runCompletion(t, encUTF16, `"itemDefaults": {"editRange": {"insert": {"start": {"line": 1, "character": 5}, "end": {"line": 1, "character": 7}}, "replace": {"start": {"line": 1, "character": 1}, "end": {"line": 1, "character": 7}}}}`,
		`{"label": "foo"}`)
	if len(res.Items) != 1 || res.Items[0].Start != 9 || res.Items[0].End != 11 {
		t.Errorf("editRange insert/replace: items = %+v", res.Items)
	}
	res, _ = runCompletion(t, encUTF16, `"itemDefaults": {"insertTextFormat": 2}`,
		`{"label": "日foo"}`, `{"label": "日fob", "insertTextFormat": 1}`)
	if len(res.Items) != 1 || res.Items[0].Label != "日fob" {
		t.Errorf("insertTextFormat: items = %+v", res.Items)
	}
}

// TestCompletionFields は、名前、補足、絞り込みの文字列、種類、並び、絞り込み、解決のできるかを確かめる。
//
// req: FR-431
func TestCompletionFields(t *testing.T) {
	long := strings.Repeat("あ", 45)
	res, kept := runCompletion(t, encUTF16, `"isIncomplete": true`,
		`{"label": "foo", "sortText": "b", "kind": 3, "labelDetails": {"detail": "(a int)", "description": "pkg/foo"}, "textEdit": {"range": {"start": {"line": 1, "character": 5}, "end": {"line": 1, "character": 7}}, "newText": "foo"}}`,
		`{"label": "fob\nx", "sortText": "a", "kind": 20, "detail": "first line\nsecond", "textEdit": {"range": {"start": {"line": 1, "character": 5}, "end": {"line": 1, "character": 7}}, "newText": "fob"}}`,
		`{"label": "zzz", "filterText": "fozz", "kind": 99, "detail": "`+long+`", "textEdit": {"range": {"start": {"line": 1, "character": 5}, "end": {"line": 1, "character": 7}}, "newText": "zzz"}, "documentation": "doc"}`,
		`{"label": "bar", "textEdit": {"range": {"start": {"line": 1, "character": 5}, "end": {"line": 1, "character": 7}}, "newText": "bar"}}`,
	)
	if !res.OK || !res.Incomplete {
		t.Errorf("ok %v incomplete %v", res.OK, res.Incomplete)
	}
	want := []ext.CompletionItem{
		{ID: "0", Label: "fob x", Description: "first line", Text: "fob", Start: 9, End: 11, Kind: "enumMember", Resolve: true},
		{ID: "1", Label: "foo", LabelDetail: "(a int)", Description: "pkg/foo", Start: 9, End: 11, Kind: "function"},
		{ID: "2", Label: "zzz", Filter: "fozz", Description: strings.Repeat("あ", 39) + "…", Start: 9, End: 11, Resolve: true},
	}
	if !slices.EqualFunc(res.Items, want, func(a, b ext.CompletionItem) bool { return fmt.Sprint(a) == fmt.Sprint(b) }) {
		t.Errorf("items =\n%+v\nwant\n%+v", res.Items, want)
	}
	if len(kept) != 3 || kept[0].detail != "first line\nsecond" || string(kept[2].documentation) != `"doc"` {
		t.Errorf("kept = %+v", kept)
	}
}

// TestCompletionFilterAfterDot は、vtsls の "." の直後の形（置き換える範囲が "." を含み、filterText が "." で始まる）の候補を、
// "." を除いた残りで照合して絞り込むことを確かめる。"document.bo" で、ATTRIBUTE_NODE を答えに残さない（#686）。
//
// req: FR-431
func TestCompletionFilterAfterDot(t *testing.T) {
	const line = "document.bo"
	r := &request{enc: encUTF16, lines: lines{"x", line}, finalNewline: true, version: 1, languageID: "typescript"}
	var items []string
	for _, name := range []string{"activeElement", "ATTRIBUTE_NODE", "body", "bgColor"} {
		items = append(items, fmt.Sprintf(`{"label": %q, "filterText": ".%s", "sortText": "11", "textEdit": {"range": {"start": {"line": 1, "character": 8}, "end": {"line": 1, "character": 11}}, "newText": ".%s"}}`,
			name, name, name))
	}
	raw := json.RawMessage(`{"items": [` + strings.Join(items, ",") + `]}`)
	res, _ := completionResult(raw, r, ext.Position{Line: 1, Byte: len(line)}, false, false, func(string, ...any) {})
	var got []string
	for _, it := range res.Items {
		got = append(got, it.Label)
	}
	if want := []string{"body", "bgColor"}; !slices.Equal(got, want) {
		t.Errorf("items = %v, want %v", got, want)
	}
}

// TestCompletionLimit は、絞り込んだ後の候補が ext.MaxCompletionItems を超えたら、並べた後の先頭のそれだけを「候補は途中まで」として
// 答えることを確かめる。
//
// req: FR-431
func TestCompletionLimit(t *testing.T) {
	items := make([]string, 0, ext.MaxCompletionItems+2)
	for i := ext.MaxCompletionItems + 1; i >= 0; i-- {
		label := fmt.Sprintf("fo%05d", i)
		items = append(items, textEditItem(label, 5, 7, label))
	}
	res, kept := runCompletion(t, encUTF16, "", items...)
	if !res.Incomplete || len(res.Items) != ext.MaxCompletionItems || len(kept) != ext.MaxCompletionItems {
		t.Fatalf("incomplete %v, %d items", res.Incomplete, len(res.Items))
	}
	if res.Items[0].Label != "fo00000" || res.Items[len(res.Items)-1].Label != fmt.Sprintf("fo%05d", ext.MaxCompletionItems-1) {
		t.Errorf("first %q, last %q", res.Items[0].Label, res.Items[len(res.Items)-1].Label)
	}
}

// TestCompletionEdits は、追加の編集を問い合わせた版の位置にし、開始の位置の降順に並べ直すことと、検査を通らない追加の編集を
// 捨てて editsDropped を立てることを確かめる。
//
// req: FR-431
func TestCompletionEdits(t *testing.T) {
	withEdits := func(label string, s, e int, edits string) string {
		return fmt.Sprintf(`{"label": %q, "textEdit": {"range": {"start": {"line": 1, "character": %d}, "end": {"line": 1, "character": %d}}, "newText": %q}, "additionalTextEdits": %s}`,
			label, s, e, label, edits)
	}
	res, _ := runCompletion(t, encUTF16, "",
		// gopls の答えと同じく昇順。1 行目（𝄞 の後ろ）と、文書の末尾の改行の後ろ（仮想の行）への挿入を含む。
		withEdits("foa", 5, 7, `[{"range": {"start": {"line": 0, "character": 0}, "end": {"line": 0, "character": 0}}, "newText": "// a\n"},
			{"range": {"start": {"line": 1, "character": 4}, "end": {"line": 1, "character": 4}}, "newText": "+"},
			{"range": {"start": {"line": 3, "character": 0}, "end": {"line": 3, "character": 0}}, "newText": "tail\n"}]`),
		// 互いに重なる。
		withEdits("fob", 5, 7, `[{"range": {"start": {"line": 0, "character": 0}, "end": {"line": 0, "character": 3}}, "newText": "x"},
			{"range": {"start": {"line": 0, "character": 2}, "end": {"line": 0, "character": 5}}, "newText": "y"}]`),
		// 置き換える範囲と重なる。
		withEdits("foc", 5, 7, `[{"range": {"start": {"line": 1, "character": 6}, "end": {"line": 1, "character": 7}}, "newText": "z"}]`),
		// 置き換える範囲が空で、同じ位置への挿入。
		withEdits("fod", 7, 7, `[{"range": {"start": {"line": 1, "character": 7}, "end": {"line": 1, "character": 7}}, "newText": "z"}]`),
		// 空の配列は追加の編集なし。
		withEdits("foe", 5, 7, `[]`),
	)
	if len(res.Items) != 5 {
		t.Fatalf("items = %+v", res.Items)
	}
	wantA := []ext.Edit{
		{Range: ext.Range{Start: pos(2, 4), End: pos(2, 4)}, Text: "\ntail"},
		{Range: ext.Range{Start: pos(1, 6), End: pos(1, 6)}, Text: "+"},
		{Range: ext.Range{Start: pos(0, 0), End: pos(0, 0)}, Text: "// a\n"},
	}
	if a := res.Items[0]; !slices.Equal(a.Edits, wantA) || a.EditsDropped {
		t.Errorf("edits = %+v, want %+v", a.Edits, wantA)
	}
	for _, it := range res.Items[1:4] {
		if it.Edits != nil || !it.EditsDropped {
			t.Errorf("%s: edits %+v dropped %v, want dropped", it.Label, it.Edits, it.EditsDropped)
		}
	}
	if e := res.Items[4]; e.Edits != nil || e.EditsDropped {
		t.Errorf("foe: edits %+v dropped %v", e.Edits, e.EditsDropped)
	}
	for _, it := range res.Items {
		if err := it.Validate(compLine, compCursor); err != nil {
			t.Errorf("%s: Validate: %v", it.Label, err)
		}
	}
}

// TestCompletionNull は、null の答えと配列の答えを読めることを確かめる。
//
// req: FR-430
func TestCompletionNull(t *testing.T) {
	res, kept := completionResult(json.RawMessage(`null`), compRequest(encUTF16), compCursor, false, false, func(string, ...any) {})
	if !res.OK || len(res.Items) != 0 || len(kept) != 0 {
		t.Errorf("null: %+v", res)
	}
	res, _ = completionResult(json.RawMessage(`[{"label": "日foo"}]`), compRequest(encUTF16), compCursor, true, false, func(string, ...any) {})
	if !res.OK || res.Incomplete || len(res.Items) != 1 || !res.Items[0].Resolve {
		t.Errorf("array: %+v", res)
	}
	res, _ = completionResult(json.RawMessage(`{"items": 1}`), compRequest(encUTF16), compCursor, true, false, func(string, ...any) {})
	if res.OK {
		t.Errorf("invalid: %+v", res)
	}
}

// TestResolveItem は、解決に送る候補から command と commitCharacters だけを除き（additionalTextEdits、documentation、知らない項目は残す）、
// 一覧の既定の data を補うことを確かめる。
func TestResolveItem(t *testing.T) {
	got := string(resolveItem(json.RawMessage(`{"label":"a","command":{"command":"x"},"commitCharacters":["."],"documentation":"d",`+
		`"additionalTextEdits":[],"x":1}`), json.RawMessage(`{"k":1}`)))
	if got != `{"additionalTextEdits":[],"data":{"k":1},"documentation":"d","label":"a","x":1}` {
		t.Errorf("filled = %s", got)
	}
	if got := string(resolveItem(json.RawMessage(`{"label":"a","data":2,"kind":3}`), json.RawMessage(`{"k":1}`))); got != `{"data":2,"kind":3,"label":"a"}` {
		t.Errorf("kept = %s", got)
	}
	if got := string(resolveItem(json.RawMessage(`{"label":"a"}`), nil)); got != `{"label":"a"}` {
		t.Errorf("no default = %s", got)
	}
}

// TestStaleResolve は、解決できない候補（言語サーバーのプロセスが終わった後か、押し出した答え）の答え方を確かめる。
// 自動の import を一覧に入れ、解決で足したことの無い言語サーバー（pyright）のときだけ、ok を真にして edits を省く
// （本体は一覧の edits のまま入れ、知らせない。#913）。それ以外（vtsls、rust-analyzer、まだ何も見ていない言語サーバー）は、本体に
// 「追加の編集を当てられなかった」を知らせさせる。一覧の候補が追加の編集を持てば、ok を偽にし（本体は一覧の edits を当てる）、
// 持たなければ、edits を空にして editsDropped を立てる。
//
// req: FR-432
func TestStaleResolve(t *testing.T) {
	const doc = "```ts\nd\n```"
	omitted := ext.CompletionResolveResult{OK: true, Documentation: doc, Format: ext.PopupMarkdown}
	dropped := omitted
	dropped.Edits, dropped.EditsDropped = ext.NoCompletionEdits(), true
	for _, tc := range []struct {
		name                  string
		hasEdits, lists, adds bool
		want                  ext.CompletionResolveResult
	}{
		{"list edits, pyright-like", true, true, false, omitted},
		{"list edits, imports not seen in the list", true, false, false, ext.CompletionResolveResult{}},
		{"list edits, both seen", true, true, true, ext.CompletionResolveResult{}},
		{"no list edits, pyright-like", false, true, false, omitted},
		{"no list edits, vtsls-like", false, false, true, dropped},
		{"no list edits, both seen", false, true, true, dropped},
		{"no list edits, nothing seen yet", false, false, false, dropped},
	} {
		r := staleResolve("ts", keptItem{hasEdits: tc.hasEdits, detail: "d"}, tc.lists, tc.adds)
		if !reflect.DeepEqual(r, tc.want) {
			t.Errorf("%s: %+v, want %+v", tc.name, r, tc.want)
		}
		if err := r.Validate(); err != nil {
			t.Error(err)
		}
	}
}

// TestListsImport は、一覧の候補の追加の編集のうち、カーソルと別の行への、改行を含む挿入だけを import の行の追加とみなすことを確かめる。
// & と ( の挿入は、rust-analyzer 0.3.3162 が一覧の候補に入れるものである（複数の行にわたる式では、カーソルと別の行になる）。
//
// req: FR-432
func TestListsImport(t *testing.T) {
	const cursorLine = 5
	at := func(line, from, to int, text string) ext.Edit {
		return ext.Edit{Range: ext.Range{Start: pos(line, from), End: pos(line, to)}, Text: text}
	}
	for _, tc := range []struct {
		name  string
		edits []ext.Edit
		want  bool
	}{
		{"none", nil, false},
		{"pyright import", []ext.Edit{at(0, 9, 9, "\nfrom typing import Dict")}, true},
		{"second edit", []ext.Edit{at(4, 0, 0, "&"), at(0, 0, 0, "import os\n")}, true},
		{"name in an existing import", []ext.Edit{at(1, 19, 19, "Dict, ")}, false},
		{"reference on the cursor line", []ext.Edit{at(5, 10, 10, "&")}, false},
		{"reference on another line", []ext.Edit{at(4, 8, 8, "&")}, false},
		{"call of a field on another line", []ext.Edit{at(4, 8, 8, "(")}, false},
		{"newline on the cursor line", []ext.Edit{at(5, 0, 0, "x\n")}, false},
		{"replacement", []ext.Edit{at(0, 0, 3, "import os\n")}, false},
	} {
		if got := listsImport(tc.edits, cursorLine); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

// TestResolveAdds は、解決の答えに、一覧の候補に無い追加の編集があるかの判定を確かめる。
//
// req: FR-432
func TestResolveAdds(t *testing.T) {
	const amp = `{"range": {"start": {"line": 1, "character": 4}, "end": {"line": 1, "character": 4}}, "newText": "&"}`
	const moved = `{"range": {"start": {"line": 1, "character": 5}, "end": {"line": 1, "character": 5}}, "newText": "&"}`
	const use = `{"range": {"start": {"line": 0, "character": 0}, "end": {"line": 0, "character": 0}}, "newText": "use a::B;\n"}`
	for _, tc := range []struct {
		name, list, res string
		want            bool
	}{
		{"both absent", `null`, `null`, false},
		{"both empty", `[]`, `[]`, false},
		{"same", `[` + amp + `]`, `[` + moved + `]`, false},
		{"added to none", `null`, `[` + use + `]`, true},
		{"added to the list edits", `[` + amp + `]`, `[` + amp + `,` + use + `]`, true},
		{"replaced the list edits", `[` + amp + `]`, `[` + use + `]`, true},
	} {
		it := keptItem{raw: json.RawMessage(`{"label": "x", "additionalTextEdits": ` + tc.list + `}`)}
		if got := resolveAdds(it, &lspCompletionItem{AdditionalTextEdits: json.RawMessage(tc.res)}); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

// TestResolveResult は、解決の答えの追加の編集の「欄が無い」「null」「[]」「編集あり」「検査を通らない」の読み方と、説明の作り方を確かめる。
//
// req: FR-432
func TestResolveResult(t *testing.T) {
	r := compRequest(encUTF16)
	it := keptItem{detail: "list detail", documentation: json.RawMessage(`"list doc"`)}
	for _, tc := range []struct {
		name    string
		res     string
		edits   *[]ext.Edit
		dropped bool
		doc     string
		format  ext.PopupFormat
	}{
		{name: "absent", res: `{"label": "x"}`, doc: "list detail\n\nlist doc", format: ext.PopupPlainText},
		{name: "null", res: `{"label": "x", "additionalTextEdits": null, "detail": "func()"}`, doc: "func()\n\nlist doc", format: ext.PopupPlainText},
		{
			name: "empty", res: `{"label": "x", "additionalTextEdits": [], "documentation": {"kind": "markdown", "value": "**md**"}}`,
			edits: ext.NoCompletionEdits(), doc: "```go\nlist detail\n```\n\n**md**", format: ext.PopupMarkdown,
		},
		{
			name: "edits",
			res: `{"label": "x", "detail": "d", "documentation": {"kind": "plaintext", "value": "p"}, "additionalTextEdits": [
				{"range": {"start": {"line": 0, "character": 0}, "end": {"line": 0, "character": 0}}, "newText": "a"},
				{"range": {"start": {"line": 1, "character": 4}, "end": {"line": 1, "character": 5}}, "newText": "b"}]}`,
			edits: &[]ext.Edit{
				{Range: ext.Range{Start: pos(1, 6), End: pos(1, 9)}, Text: "b"},
				{Range: ext.Range{Start: pos(0, 0), End: pos(0, 0)}, Text: "a"},
			},
			doc: "d\n\np", format: ext.PopupPlainText,
		},
		{
			name: "overlapping",
			res: `{"label": "x", "additionalTextEdits": [
				{"range": {"start": {"line": 0, "character": 0}, "end": {"line": 0, "character": 0}}, "newText": "a"},
				{"range": {"start": {"line": 0, "character": 0}, "end": {"line": 0, "character": 0}}, "newText": "b"}]}`,
			edits: ext.NoCompletionEdits(), dropped: true, doc: "list detail\n\nlist doc", format: ext.PopupPlainText,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var res lspCompletionItem
			if err := json.Unmarshal([]byte(tc.res), &res); err != nil {
				t.Fatal(err)
			}
			got := resolveResult(r, "go", it, &res, func(string, ...any) {})
			if !got.OK || got.Documentation != tc.doc || got.Format != tc.format || got.EditsDropped != tc.dropped {
				t.Errorf("result = %+v, want doc %q format %q dropped %v", got, tc.doc, tc.format, tc.dropped)
			}
			switch {
			case tc.edits == nil && got.Edits != nil:
				t.Errorf("edits = %+v, want absent", *got.Edits)
			case tc.edits != nil && (got.Edits == nil || !slices.Equal(*got.Edits, *tc.edits)):
				t.Errorf("edits = %v, want %+v", got.Edits, *tc.edits)
			}
			if err := got.Validate(); err != nil {
				t.Errorf("Validate: %v", err)
			}
			// 空の配列は JSON の [] になり、欄なしと区別される。
			data, _ := json.Marshal(got)
			if tc.edits != nil && len(*tc.edits) == 0 && !strings.Contains(string(data), `"edits":[]`) {
				t.Errorf("json = %s", data)
			}
		})
	}
}

// TestResolveDocumentation は、detail と documentation からの説明の作り方を確かめる。
//
// req: FR-432
func TestResolveDocumentation(t *testing.T) {
	for _, tc := range []struct {
		detail, doc string
		want        string
		format      ext.PopupFormat
	}{
		{"", "", "", ""},
		{"", `null`, "", ""},
		{"func()", "", "```python\nfunc()\n```", ext.PopupMarkdown},
		{"", `"plain"`, "plain", ext.PopupPlainText},
		{"", `{"kind": "markdown", "value": "*m*"}`, "*m*", ext.PopupMarkdown},
		{"func()", `{"kind": "markdown", "value": "*m*"}`, "```python\nfunc()\n```\n\n*m*", ext.PopupMarkdown},
		{"func()", `{"kind": "plaintext", "value": "p"}`, "func()\n\np", ext.PopupPlainText},
		// vscode-html-language-server の説明の形。data: の URL の画像だけを除く。
		{
			"", `{"kind": "markdown", "value": "a\n\n![Baseline icon](data:image/svg+xml;base64,PHN2+/==) _Widely available_\n\n![x](https://example.com/x.png)"}`,
			"a\n\n_Widely available_\n\n![x](https://example.com/x.png)", ext.PopupMarkdown,
		},
		// 画像でない ![ から後ろの段落と、閉じていない ( から後ろの文を消さない。
		{
			"", "{\"kind\": \"markdown\", \"value\": \"`![` は画像の始まり。\\n\\n長い説明\\n\\n![Baseline icon](data:image/svg+xml;base64,AA) _Widely_\"}",
			"`![` は画像の始まり。\n\n長い説明\n\n_Widely_", ext.PopupMarkdown,
		},
		{
			"", `{"kind": "markdown", "value": "![x](data:abc \n\n 閉じていない。\n続く文 (補足) 残り"}`,
			"![x](data:abc \n\n 閉じていない。\n続く文 (補足) 残り", ext.PopupMarkdown,
		},
	} {
		text, format := resolveDocumentation("python", tc.detail, json.RawMessage(tc.doc))
		if text != tc.want || format != tc.format {
			t.Errorf("detail %q doc %s: %q (%q), want %q (%q)", tc.detail, tc.doc, text, format, tc.want, tc.format)
		}
	}
}

// TestCompletionStore は、解決のために覚える答えを、起点ごとに直近の maxAnswersPerAnchor 個、起点を maxAnchors 個まで持ち、
// 2 つの起点（2 つの client が同じバッファの別の所で打つとき）が互いの答えを押し出さないことを確かめる。
func TestCompletionStore(t *testing.T) {
	var s completionStore
	a, b := ext.Position{Line: 1, Byte: 4}, ext.Position{Line: 9, Byte: 0}
	answer := func(seq uint64) *completionAnswer {
		return &completionAnswer{seq: seq, items: []keptItem{{detail: fmt.Sprint(seq)}}}
	}
	// has は、Seq の答えを（押し出した控えでなく）そのまま覚えているかを返す。
	has := func(seq uint64, id string) bool {
		_, _, stale, ok := s.lookup(1, seq, id)
		return ok && !stale
	}
	// evicted は、Seq の答えを押し出した控えとして覚えているかを返す。
	evicted := func(seq uint64) bool {
		_, _, stale, ok := s.lookup(1, seq, "0")
		return ok && stale
	}
	// client A の起点 a に 1 つ答えた後、client B が起点 b で 20 回打った。
	s.put(1, 0, a, answer(1))
	for seq := uint64(2); seq < 22; seq++ {
		s.put(1, 0, b, answer(seq))
	}
	if _, it, _, ok := s.lookup(1, 1, "0"); !ok || it.detail != "1" {
		t.Error("the answer at anchor a was pushed out by anchor b")
	}
	// 起点 b の 20 個のうち、直近の maxAnswersPerAnchor（4）個をそのまま、残りの 16 個を控えとして覚える。
	for seq := uint64(2); seq < 22; seq++ {
		if want := seq >= 22-maxAnswersPerAnchor; has(seq, "0") != want || evicted(seq) == want {
			t.Errorf("seq %d: kept %v evicted %v, want kept %v", seq, has(seq, "0"), evicted(seq), want)
		}
	}
	if _, it, _, _ := s.lookup(1, 2, "0"); it.detail != "" {
		t.Errorf("an evicted answer kept its detail %q", it.detail)
	}
	// 応答が送った順に届かなくても、Seq の大きいものを残す。
	s.put(1, 0, b, answer(5))
	if has(5, "0") {
		t.Error("an older answer delivered late pushed out a newer one")
	}
	for seq := uint64(22 - maxAnswersPerAnchor); seq < 22; seq++ {
		if !has(seq, "0") {
			t.Errorf("seq %d was pushed out by a late older answer", seq)
		}
	}
	if has(1, "1") || has(1, "x") {
		t.Error("lookup of an unknown or non-numeric id succeeded")
	}
	// 控えは起点ごとに maxEvictedPerAnchor 個まで。
	for seq := uint64(22); seq < 22+maxEvictedPerAnchor; seq++ {
		s.put(1, 0, b, answer(seq))
	}
	if evicted(3) {
		t.Error("an evicted answer was kept beyond maxEvictedPerAnchor")
	}
	// 起点は直近の maxAnchors 個まで。
	for i := range maxAnchors {
		s.put(1, 0, ext.Position{Line: 100 + i}, answer(uint64(100+i)))
	}
	if has(1, "0") {
		t.Error("anchor a was kept beyond maxAnchors")
	}
	if !has(100, "0") {
		t.Error("a recent anchor was dropped")
	}
	// forget は答えを捨て、世代を進める。前の世代で送った問い合わせの答え（閉じる前に送ったもの）は覚えない。
	if s.gen(1) != 0 {
		t.Fatalf("gen = %d", s.gen(1))
	}
	s.forget(1)
	if has(100, "0") {
		t.Error("forget did not drop the answers")
	}
	if s.put(1, 0, a, answer(200)) || has(200, "0") {
		t.Error("an answer to a query sent before forget was kept")
	}
	if !s.put(1, s.gen(1), a, answer(201)) || !has(201, "0") {
		t.Error("an answer to a query sent after forget was not kept")
	}
}

// TestCompletionStoreDropProc は、言語サーバーのプロセスが終わったときに、そのプロセスの答えだけを古いものにし、
// 送り返す候補を捨てることを確かめる。
func TestCompletionStoreDropProc(t *testing.T) {
	var s completionStore
	p1, p2 := &proc{}, &proc{}
	s.put(1, 0, ext.Position{}, &completionAnswer{seq: 1, p: p1, items: []keptItem{{raw: json.RawMessage(`{}`), detail: "d"}}})
	s.put(1, 0, ext.Position{Line: 1}, &completionAnswer{seq: 2, p: p2, items: []keptItem{{raw: json.RawMessage(`{}`)}}})
	s.dropProc(p1)
	if _, it, stale, ok := s.lookup(1, 1, "0"); !ok || !stale || it.raw != nil || it.detail != "d" {
		t.Errorf("answer of the exited process: stale %v raw %s detail %q", stale, it.raw, it.detail)
	}
	if _, it, stale, ok := s.lookup(1, 2, "0"); !ok || stale || it.raw == nil {
		t.Errorf("answer of the running process: stale %v raw %s", stale, it.raw)
	}
}

// TestResolveOtherClient は、答えた client と、解決の時点でバッファを同期している client が違えば、解決に ok を偽で答えることを確かめる。
//
// req: FR-432
func TestResolveOtherClient(t *testing.T) {
	c1, c2 := &client{}, &client{}
	x := &extension{byBuffer: map[ext.BufferID]*client{1: c2}}
	x.completions.put(1, 0, ext.Position{}, &completionAnswer{seq: 1, c: c1, items: []keptItem{{detail: "d"}}})
	var got ext.CompletionResolveResult
	x.completionResolve(context.Background(), nil, &ext.CompletionResolveParams{Buffer: 1, Version: 1, Seq: 1, ID: "0"},
		func(r ext.CompletionResolveResult, _ error) { got = r })
	if got.OK {
		t.Errorf("resolve with another client = %+v", got)
	}
	// 同じ client なら（解決を持たない言語サーバーとして）一覧の detail で答える。
	x.byBuffer[1] = c1
	x.completionResolve(context.Background(), nil, &ext.CompletionResolveParams{Buffer: 1, Version: 1, Seq: 1, ID: "0"},
		func(r ext.CompletionResolveResult, _ error) { got = r })
	if !got.OK || got.Documentation != "```\nd\n```" {
		t.Errorf("resolve with the same client = %+v", got)
	}
}

// TestSignatureResult は、シグネチャの答えを、有効なシグネチャの label と、有効な引数のバイトの範囲にすることを確かめる。
// 引数の label が文字列の場合、UTF-16 のオフセットの場合（サロゲートペアの後ろ）、番号が無いか外の場合、シグネチャが複数の場合を見る。
//
// req: FR-433
func TestSignatureResult(t *testing.T) {
	for _, tc := range []struct {
		name string
		res  string
		enc  encoding
		want ext.SignatureHelpResult
	}{
		{name: "null", res: `null`, want: ext.SignatureHelpResult{OK: true}},
		{name: "empty", res: `{"signatures": []}`, want: ext.SignatureHelpResult{OK: true}},
		{
			name: "string label",
			res:  `{"signatures": [{"label": "Println(a ...any) (n int, err error)", "parameters": [{"label": "a ...any"}], "activeParameter": 0}]}`,
			want: ext.SignatureHelpResult{OK: true, Label: "Println(a ...any) (n int, err error)", Active: &ext.SignatureParameter{Start: 8, End: 16}},
		},
		{
			name: "utf-16 offsets after a surrogate pair",
			res:  `{"signatures": [{"label": "f(𝄞: int, 日: str)", "parameters": [{"label": [2, 8]}, {"label": [11, 17]}]}], "activeParameter": 1}`,
			want: ext.SignatureHelpResult{OK: true, Label: "f(𝄞: int, 日: str)", Active: &ext.SignatureParameter{Start: 13, End: 21}},
		},
		{
			name: "utf-8 offsets", enc: encUTF8,
			res:  `{"signatures": [{"label": "f(日: str)", "parameters": [{"label": [2, 10]}]}], "activeParameter": 0}`,
			want: ext.SignatureHelpResult{OK: true, Label: "f(日: str)", Active: &ext.SignatureParameter{Start: 2, End: 10}},
		},
		{
			name: "no active parameter",
			res:  `{"signatures": [{"label": "f(a)", "parameters": [{"label": "a"}]}]}`,
			want: ext.SignatureHelpResult{OK: true, Label: "f(a)"},
		},
		{
			name: "active parameter out of range (pyright's print)",
			res:  `{"signatures": [{"label": "f(a)", "parameters": [{"label": [2, 3]}]}], "activeParameter": 5}`,
			want: ext.SignatureHelpResult{OK: true, Label: "f(a)"},
		},
		{
			name: "signature's own activeParameter wins",
			res:  `{"signatures": [{"label": "f(a, b)", "parameters": [{"label": "a"}, {"label": "b"}], "activeParameter": 1}], "activeParameter": 0}`,
			want: ext.SignatureHelpResult{OK: true, Label: "f(a, b)", Active: &ext.SignatureParameter{Start: 5, End: 6}},
		},
		{
			name: "several signatures and a newline",
			res:  `{"signatures": [{"label": "f()"}, {"label": "f(a,\nb)", "parameters": [{"label": "b"}]}], "activeSignature": 1, "activeParameter": 0}`,
			want: ext.SignatureHelpResult{OK: true, Label: "f(a, b)", Active: &ext.SignatureParameter{Start: 5, End: 6}, Count: 2, Index: 1},
		},
		{
			name: "activeSignature out of range",
			res:  `{"signatures": [{"label": "f()"}, {"label": "g()"}], "activeSignature": 7}`,
			want: ext.SignatureHelpResult{OK: true, Label: "f()", Count: 2},
		},
		{
			name: "parameter label not found",
			res:  `{"signatures": [{"label": "f(a)", "parameters": [{"label": "zz"}]}], "activeParameter": 0}`,
			want: ext.SignatureHelpResult{OK: true, Label: "f(a)"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var res *signatureHelpResult
			if err := json.Unmarshal([]byte(tc.res), &res); err != nil {
				t.Fatal(err)
			}
			got := signatureResult(res, tc.enc)
			show := func(r ext.SignatureHelpResult) string {
				active := r.Active
				r.Active = nil
				if active == nil {
					return fmt.Sprintf("%+v active <nil>", r)
				}
				return fmt.Sprintf("%+v active %+v", r, *active)
			}
			if show(got) != show(tc.want) {
				t.Errorf("got %s, want %s", show(got), show(tc.want))
			}
			if err := got.Validate(); err != nil {
				t.Errorf("Validate: %v", err)
			}
		})
	}
}

// TestSignatureContext は、本体の契機を、言語サーバーへ送る SignatureHelpContext にすることを確かめる。
//
// req: FR-433
func TestSignatureContext(t *testing.T) {
	opts := signatureHelpOptions{TriggerCharacters: []string{"(", ","}, RetriggerCharacters: []string{")"}}
	for _, tc := range []struct {
		trigger ext.SignatureHelpTrigger
		want    signatureHelpContext
		send    bool
	}{
		{ext.SignatureHelpTrigger{Kind: ext.SignatureHelpTriggerCharacter, Character: "("}, signatureHelpContext{TriggerKind: 2, TriggerCharacter: "("}, true},
		{ext.SignatureHelpTrigger{Kind: ext.SignatureHelpTriggerCharacter, Character: ")"}, signatureHelpContext{}, false},
		{ext.SignatureHelpTrigger{Kind: ext.SignatureHelpRetrigger, Character: ")"}, signatureHelpContext{TriggerKind: 2, TriggerCharacter: ")", IsRetrigger: true}, true},
		{ext.SignatureHelpTrigger{Kind: ext.SignatureHelpRetrigger, Character: ","}, signatureHelpContext{TriggerKind: 2, TriggerCharacter: ",", IsRetrigger: true}, true},
		{ext.SignatureHelpTrigger{Kind: ext.SignatureHelpRetrigger, Character: "x"}, signatureHelpContext{TriggerKind: 3, IsRetrigger: true}, true},
		{ext.SignatureHelpTrigger{Kind: ext.SignatureHelpRetrigger}, signatureHelpContext{TriggerKind: 3, IsRetrigger: true}, true},
		{ext.SignatureHelpTrigger{Kind: ext.SignatureHelpInvoked}, signatureHelpContext{TriggerKind: 1}, true},
		{ext.SignatureHelpTrigger{Kind: "future"}, signatureHelpContext{TriggerKind: 1}, true},
	} {
		got, send := signatureContext(opts, tc.trigger)
		if got != tc.want || send != tc.send {
			t.Errorf("%+v: %+v %v, want %+v %v", tc.trigger, got, send, tc.want, tc.send)
		}
	}
}
