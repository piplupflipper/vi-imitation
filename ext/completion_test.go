package ext

import (
	"fmt"
	"strings"
	"testing"
)

// 補完の照合（FR-422）。大文字と小文字を区別せず、最初の文字が同じで、残りの文字が後ろに同じ順で現れれば合う。
// 前方一致かどうかも返す。
func TestMatchCompletion(t *testing.T) {
	tests := []struct {
		typed, filter string
		match, prefix bool
	}{
		{"", "anything", true, true},
		{"", "", true, true},
		{"fmt", "fmt", true, true},
		{"fm", "fmt", true, true},
		{"FM", "fmt", true, true},
		{"fm", "FMT", true, true},
		{"prl", "Println", true, false},
		{"pn", "Println", true, false},
		{"pln", "Println", true, false},
		{"pln", "Printf", false, false},
		// 最初の文字が違えば合わない（途中に現れても合わない）。
		{"rint", "Println", false, false},
		{"l", "Println", false, false},
		// 順が違えば合わない。
		{"pnr", "Println", false, false},
		{"ptr", "Println", false, false},
		// 打った語が絞り込みの文字列より長ければ合わない。
		{"fmtx", "fmt", false, false},
		{"x", "", false, false},
		// 前方一致が途中で切れても、その先で残りが順に現れれば合う。
		{"prinln", "Println", true, false},
		{"stst", "strings.Struct", true, false},
		// 多バイト文字。
		{"あい", "あいうえお", true, true},
		{"あう", "あいうえお", true, false},
		{"いう", "あいうえお", false, false},
		{"変数", "変換した数", true, false},
		// 大文字と小文字は Unicode の簡単な畳み込みで比べる（É と é、ケルビンの記号 U+212A と k、Σ と σ と ς）。
		{"éc", "Éclair", true, true},
		{"ÉCL", "éclair", true, true},
		{"k", "Kelvin", true, true},
		{"K", "kelvin", true, true},
		{"σς", "ΣΣ", true, true},
		// 結合文字は前の文字と別の 1 文字として比べる（e と U+0301 の é は、1 文字の é と合わない）。
		{"é", "éclair", true, true},
		{"é", "éclair", false, false},
		{"ec", "éclair", true, false},
		// 記号と数字も 1 文字として比べる。
		{"_m", "__main__", true, false},
		{"__m", "__main__", true, true},
		{"m_", "my_func", true, false},
		{"a1", "arg_1", true, false},
	}
	for _, tt := range tests {
		match, prefix := MatchCompletion(tt.typed, tt.filter)
		if match != tt.match || prefix != tt.prefix {
			t.Errorf("MatchCompletion(%q, %q) = (%v, %v), want (%v, %v)", tt.typed, tt.filter, match, prefix, tt.match, tt.prefix)
		}
	}
}

// 補完の候補の検査。範囲はカーソルの行の中の文字の境目にあってカーソルを含み、空白とタブ文字を含まない。
func TestCompletionItemValidate(t *testing.T) {
	const line = "\tx := あい.b" // \t(0) x(1) ' '(2) :(3) =(4) ' '(5) あ(6-9) い(9-12) .(12) b(13)
	tests := []struct {
		name   string
		it     CompletionItem
		cursor int
		want   string
	}{
		{"カーソルの前の語", CompletionItem{Label: "bar", Start: 13, End: 14}, 14, ""},
		{"空の範囲", CompletionItem{Label: "x", Start: 14, End: 14}, 14, ""},
		{"カーソルの後ろまで", CompletionItem{Label: "bar", Start: 13, End: 14}, 13, ""},
		{"多バイト文字の境目", CompletionItem{Label: "あいう", Start: 6, End: 12}, 9, ""},
		{"補足と解決", CompletionItem{ID: "1", Label: "rand", LabelDetail: "()", Description: "math/rand", Kind: "module", Resolve: true, Start: 13, End: 14}, 14, ""},
		{"文字の途中", CompletionItem{Label: "x", Start: 7, End: 12}, 12, "文字の途中"},
		{"終わりが文字の途中", CompletionItem{Label: "x", Start: 6, End: 10}, 6, "文字の途中"},
		{"外", CompletionItem{Label: "x", Start: 13, End: 15}, 14, "外を指す"},
		{"負", CompletionItem{Label: "x", Start: -1, End: 0}, 0, "外を指す"},
		{"逆", CompletionItem{Label: "x", Start: 13, End: 12}, 13, "外を指す"},
		{"カーソルより後ろで始まる", CompletionItem{Label: "x", Start: 13, End: 14}, 12, "カーソル"},
		{"カーソルより前で終わる", CompletionItem{Label: "x", Start: 12, End: 13}, 14, "カーソル"},
		{"空白を含む", CompletionItem{Label: "x", Start: 5, End: 9}, 9, "空白"},
		{"タブ文字を含む", CompletionItem{Label: "x", Start: 0, End: 2}, 2, "空白"},
		{"名前の改行", CompletionItem{Label: "a\nb", Start: 14, End: 14}, 14, "label が改行"},
		{"補足の改行", CompletionItem{Label: "a", LabelDetail: "(\n)", Start: 14, End: 14}, 14, "labelDetail が改行"},
		{"補足の欄の改行", CompletionItem{Label: "a", Description: "x\r", Start: 14, End: 14}, 14, "description が改行"},
		{"種類の改行", CompletionItem{Label: "a", Kind: "f\r", Start: 14, End: 14}, 14, "kind が改行"},
		{"解決の ID が空", CompletionItem{Label: "a", Resolve: true, Start: 14, End: 14}, 14, "id が空"},
	}
	for _, tt := range tests {
		err := tt.it.Validate(line, tt.cursor)
		switch {
		case tt.want == "" && err != nil:
			t.Errorf("%s: %v", tt.name, err)
		case tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)):
			t.Errorf("%s: err = %v, want %q", tt.name, err, tt.want)
		}
	}
	// 入れる文字列は改行を含んでよい（本体がそのまま入れる）。
	if err := (&CompletionItem{Label: "f", Text: "f(\n)", Start: 14, End: 14}).Validate(line, 14); err != nil {
		t.Errorf("改行を含む入れる文字列: %v", err)
	}
}

// 入れる文字列は Text、空なら Label で、絞り込みの文字列は Filter、空なら Label である。
func TestCompletionItemDefaults(t *testing.T) {
	it := CompletionItem{Label: "a"}
	if it.Insert() != "a" || it.FilterText() != "a" {
		t.Errorf("Insert = %q, FilterText = %q", it.Insert(), it.FilterText())
	}
	it = CompletionItem{Label: "a", Text: "b", Filter: "c"}
	if it.Insert() != "b" || it.FilterText() != "c" {
		t.Errorf("Insert = %q, FilterText = %q", it.Insert(), it.FilterText())
	}
}

// 解決の答えの形式は、空か plaintext か markdown である。
func TestCompletionResolveResultValidate(t *testing.T) {
	for _, f := range []PopupFormat{"", PopupPlainText, PopupMarkdown} {
		if err := (&CompletionResolveResult{OK: true, Documentation: "d", Format: f}).Validate(); err != nil {
			t.Errorf("%q: %v", f, err)
		}
	}
	if err := (&CompletionResolveResult{OK: true, Documentation: "d", Format: "html"}).Validate(); err == nil {
		t.Error("html: err = nil")
	}
}

// シグネチャの答えの検査。引数の範囲は名前の中の文字の境目を指し、番号は数の中にある。
func TestSignatureHelpResultValidate(t *testing.T) {
	const label = "f(あ int, b string)" // f(0) ((1) あ(2-5)
	tests := []struct {
		name string
		r    SignatureHelpResult
		want string
	}{
		{"引数なし", SignatureHelpResult{OK: true, Label: label}, ""},
		{"空", SignatureHelpResult{OK: true}, ""},
		{"引数", SignatureHelpResult{OK: true, Label: label, Active: &SignatureParameter{Start: 2, End: 9}}, ""},
		{"複数", SignatureHelpResult{OK: true, Label: label, Count: 3, Index: 2}, ""},
		{"改行", SignatureHelpResult{OK: true, Label: "f(\n)"}, "改行"},
		{"文字の途中", SignatureHelpResult{OK: true, Label: label, Active: &SignatureParameter{Start: 3, End: 9}}, "文字の途中"},
		{"外", SignatureHelpResult{OK: true, Label: label, Active: &SignatureParameter{Start: 2, End: 100}}, "外を指す"},
		{"逆", SignatureHelpResult{OK: true, Label: label, Active: &SignatureParameter{Start: 5, End: 2}}, "外を指す"},
		{"番号が数の外", SignatureHelpResult{OK: true, Label: label, Count: 2, Index: 2}, "index"},
		{"負の番号", SignatureHelpResult{OK: true, Label: label, Index: -1}, "index"},
	}
	for _, tt := range tests {
		err := tt.r.Validate()
		switch {
		case tt.want == "" && err != nil:
			t.Errorf("%s: %v", tt.name, err)
		case tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)):
			t.Errorf("%s: err = %v, want %q", tt.name, err, tt.want)
		}
	}
}

// 補完とシグネチャの操作は、知っている操作だが、provider/invoke で呼ぶ操作ではない（コマンドラインの操作の名前に足さない）。
func TestOperationInvokable(t *testing.T) {
	for _, op := range []Operation{OpCompletion, OpSignatureHelp} {
		if !op.Known() || op.Invokable() {
			t.Errorf("%s: Known = %v, Invokable = %v, want true, false", op, op.Known(), op.Invokable())
		}
	}
	for _, op := range []Operation{OpHover, OpRename, OpDebugToggleUI} {
		if !op.Invokable() {
			t.Errorf("%s: Invokable = false", op)
		}
	}
	if Operation("nope").Invokable() {
		t.Error("未知の操作の Invokable = true")
	}
}

// 補完のメッセージの JSON の形（基本設計 5.3 の「#671 のインサートモードの補完のメッセージ」）。
func TestCompletionMessagesJSON(t *testing.T) {
	roundTrip(t, CompletionRequestParams{
		Buffer: 1, Version: 7, Position: Position{Line: 2, Byte: 5}, Seq: 3,
		Trigger: CompletionTrigger{Kind: CompletionTriggerCharacter, Character: "."},
	}, `{"buffer":1,"version":7,"position":{"line":2,"byte":5},"seq":3,"trigger":{"kind":"character","character":"."}}`)
	roundTrip(t, CompletionRequestResult{OK: true, Incomplete: true, Items: []CompletionItem{{
		ID: "4", Label: "rand", LabelDetail: "()", Description: "math/rand", Filter: "rand", Text: "rand", Start: 1, End: 4,
		Kind: "module", Resolve: true,
		Edits: []Edit{{Range: Range{Start: Position{Line: 1, Byte: 0}, End: Position{Line: 1, Byte: 0}}, Text: "import \"math/rand\"\n"}},
	}}}, `{"ok":true,"incomplete":true,"items":[{"id":"4","label":"rand","labelDetail":"()","description":"math/rand","filter":"rand",`+
		`"text":"rand","start":1,"end":4,"kind":"module","resolve":true,`+
		`"edits":[{"range":{"start":{"line":1,"byte":0},"end":{"line":1,"byte":0}},"text":"import \"math/rand\"\n"}]}]}`)
	roundTrip(t, CompletionRequestResult{}, `{"ok":false}`)
	roundTrip(t, CompletionItem{Label: "x", Start: 0, End: 0}, `{"label":"x","start":0,"end":0}`)
	roundTrip(t, CompletionResolveParams{Buffer: 1, Version: 8, Seq: 3, ID: "4"}, `{"buffer":1,"version":8,"seq":3,"id":"4"}`)
	roundTrip(t, CompletionResolveResult{OK: true, Documentation: "# rand", Format: PopupMarkdown},
		`{"ok":true,"documentation":"# rand","format":"markdown"}`)
	roundTrip(t, SignatureHelpParams{
		Buffer: 1, Version: 9, Position: Position{Line: 0, Byte: 12}, Seq: 1,
		Trigger: SignatureHelpTrigger{Kind: SignatureHelpRetrigger, Character: ","},
	}, `{"buffer":1,"version":9,"position":{"line":0,"byte":12},"seq":1,"trigger":{"kind":"retrigger","character":","}}`)
	roundTrip(t, SignatureHelpResult{OK: true, Label: "f(a, b)", Active: &SignatureParameter{Start: 5, End: 6}, Count: 2, Index: 1},
		`{"ok":true,"label":"f(a, b)","active":{"start":5,"end":6},"count":2,"index":1}`)
	roundTrip(t, SignatureHelpResult{OK: true}, `{"ok":true}`)
}

// BenchmarkMatchCompletion は、5000 個の候補を 1 回絞り込む時間を測る（基本設計 6.3 の 2/2 の「絞り込みとキーの応答」）。
// 候補の名前は、識別子に似た 8〜20 バイトの文字列である。
func BenchmarkMatchCompletion(b *testing.B) {
	words := []string{"get", "set", "new", "string", "buffer", "value", "handler", "request", "parse", "format", "Print", "read"}
	filters := make([]string, 5000)
	for i := range filters {
		filters[i] = fmt.Sprintf("%s%s%d", words[i%len(words)], words[(i/len(words))%len(words)], i)
	}
	for _, typed := range []string{"s", "str", "sv"} {
		b.Run(typed, func(b *testing.B) {
			for b.Loop() {
				n := 0
				for _, f := range filters {
					if ok, _ := MatchCompletion(typed, f); ok {
						n++
					}
				}
				if n == 0 {
					b.Fatal("no match")
				}
			}
		})
	}
}
